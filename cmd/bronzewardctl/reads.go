package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// listing is a list command's paging (client-contracts.md §2 pagination): one page of --limit
// items from --cursor, or with --all every page.
type listing struct {
	limit  int
	cursor string
	all    bool
}

func (l *listing) flags(fs *flag.FlagSet) {
	fs.IntVar(&l.limit, "limit", 0, "")
	fs.StringVar(&l.cursor, "cursor", "", "")
	fs.BoolVar(&l.all, "all", false, "")
}

// read reads the resource show names under path, or the list at path with q as l asks. It
// returns what -o prints (the resource or page unchanged, or {"items": [...]} with --all), the
// items and the next page's cursor.
func (l listing) read(c *client.Client, path string, q url.Values, show []string) ([]byte, []json.RawMessage, string, error) {
	if l.limit != 0 {
		q.Set("limit", strconv.Itoa(l.limit))
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var items []json.RawMessage
	var raw []byte
	var err error
	switch {
	case len(show) == 1:
		var r *client.Response
		if r, err = c.Get(path + "/" + url.PathEscape(show[0])); err == nil {
			raw, items = r.Body, []json.RawMessage{r.Body}
		}
	case !l.all:
		var p *client.Page
		if p, err = c.Page(path, l.cursor); err == nil {
			return p.Body, p.Items, p.Next, nil
		}
	default:
		if items, err = c.List(path); err == nil {
			raw, err = json.Marshal(map[string]any{"items": items})
		}
	}
	return raw, items, "", err
}

// more names the next page under a table.
func more(w *tabwriter.Writer, next string) {
	if next != "" {
		tf(w, "Next page: --cursor %s, or --all for every page.\n", next)
	}
}

// decode reads each raw item as a T. A number in an untyped member keeps its digits, as a
// json.Number: float64 would round 9007199254740993.
func decode[T any](c *client.Client, raw ...json.RawMessage) ([]T, error) {
	out := make([]T, len(raw))
	for i, r := range raw {
		dec := json.NewDecoder(bytes.NewReader(r))
		dec.UseNumber()
		err := dec.Decode(&out[i])
		if err == nil { // as json.Unmarshal does, refuse anything but space after the value
			if _, err = dec.Token(); err == io.EOF {
				err = nil
			} else if err == nil {
				err = errors.New("unexpected data after the JSON value")
			}
		}
		if err != nil {
			return nil, ef("%s: %w", c.Context.Where(), err)
		}
	}
	return out, nil
}

// session opens the selected context, reads GET /server, which checks the server's revision
// (§7 item 3), and runs do; the epoch and start mode are kept even when do fails.
func (e *env) session(do func(*client.Client, *client.Response, *apitypes.ServerBody) error) (err error) {
	c, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, c.Save()) }()
	r, srv, err := c.Server()
	if err != nil {
		return err
	}
	return do(c, r, srv)
}

// noun reads a noun's verb, list or show, and its arguments; list's paging and extra flags.
func (e *env) noun(name string, args []string, l *listing, extra func(*flag.FlagSet), showExtra ...func(*flag.FlagSet)) (string, []string, error) {
	args, err := e.parse(name, args, -1, nil)
	if err != nil {
		return "", nil, err
	}
	if len(args) == 0 || args[0] != "list" && args[0] != "show" {
		return "", nil, usageError{fmt.Errorf("%s needs list or show <id>", name)}
	}
	if args[0] == "show" {
		var fs func(*flag.FlagSet)
		if len(showExtra) > 0 {
			fs = showExtra[0]
		}
		pos, err := e.parse(name+" show", args[1:], 1, fs)
		return "show", pos, err
	}
	_, err = e.paged(name+" list", args[1:], 0, l, extra)
	return "list", nil, err
}

// paged parses a paged read's arguments: n positional ones, the paging flags and extra's.
func (e *env) paged(name string, args []string, n int, l *listing, extra func(*flag.FlagSet)) ([]string, error) {
	pos, err := e.parse(name, args, n, func(fs *flag.FlagSet) {
		l.flags(fs)
		if extra != nil {
			extra(fs)
		}
	})
	if err == nil && l.all && l.cursor != "" {
		err = usageError{errors.New("give --cursor or --all, not both")}
	}
	return pos, err
}

func (e *env) clusterCmd(args []string) error {
	if v, rest, err := e.verb("cluster", args, verbsOf("cluster")...); err != nil {
		return err
	} else if v == "add" {
		return e.clusterAdd(rest)
	} else if v == "first-key" {
		return e.clusterFirstKey(rest)
	} else if v == "discover" {
		return e.clusterDiscover(rest)
	} else if v == "onboard" {
		return e.clusterOnboard(rest)
	} else if v == "talosconfig" {
		return e.handout(talosconfigHandout, rest)
	} else if v == "kubeconfig" {
		return e.handout(kubeconfigHandout, rest)
	} else if v == "delete" {
		return e.clusterDelete(rest)
	} else if v == "deletions" {
		return e.clusterDeletions(rest)
	} else if v == "deletion" {
		return e.clusterDeletion(rest)
	}
	var l listing
	_, pos, err := e.noun("cluster", args, &l, nil)
	if err != nil {
		return err
	}
	return e.session(func(c *client.Client, _ *client.Response, _ *apitypes.ServerBody) error {
		if len(pos) == 1 {
			cluster, err := clusterID(c, pos[0])
			if err != nil {
				return err
			}
			pos = []string{cluster}
		}
		var raw []byte
		var items []json.RawMessage
		var next string
		// cluster show's table says which versions the machines run: a second read, of all of them. It is compared
		// with the epoch the cluster answer came with, so that answer is kept whole here.
		table := len(pos) == 1 && e.output != "json" && e.output != "yaml"
		moves := 0
		if table {
			var r *client.Response
			if r, err = c.Get("/clusters/" + url.PathEscape(pos[0])); err == nil {
				raw, items, moves = r.Body, []json.RawMessage{r.Body}, r.Moves
			}
		} else {
			raw, items, next, err = l.read(c, "/clusters", url.Values{}, pos)
		}
		if err != nil {
			return err
		}
		cs, err := decode[apitypes.ClusterBody](c, items...)
		if err != nil {
			return err
		}
		running := ""
		if table {
			machines, err := c.List("/machines?" + url.Values{"cluster": {pos[0]}, "limit": {"500"}}.Encode())
			if err != nil {
				return err
			}
			ms, err := decode[apitypes.MachineBody](c, machines...)
			if err != nil {
				return err
			}
			if c.EpochMoves() != moves {
				return fmt.Errorf("the epoch moved while the cluster was read; nothing is shown. Read it again with: %s",
					c.Context.Command("cluster show "+client.ShellWord(pos[0])))
			}
			running = talosLine(cs[0].Contract, machines, ms)
		}
		err = e.emit(raw, func(w *tabwriter.Writer) {
			fmt.Fprintln(w, "CLUSTER\tNAME\tENDPOINT\tCONTRACT\tTALOS CLUSTER ID")
			for _, x := range cs {
				tf(w, "%s\t%s\t%s\t%s\t%s\n", x.Id, x.Name, x.Endpoint, x.Contract, x.TalosClusterId)
			}
			more(w, next)
			if running != "" {
				fmt.Fprintln(w, running)
			}
		})
		if err != nil || len(pos) != 1 {
			return err
		}
		return e.unnamedImages(c, pos[0], moves)
	})
}

func (e *env) machineCmd(args []string) error {
	if v, rest, err := e.verb("machine", args, verbsOf("machine")...); err != nil {
		return err
	} else if v == "rename" {
		return e.machineRename(rest)
	} else if v == "timeline" {
		return e.machineTimeline(rest)
	} else if v == "observations" {
		return e.machineObservations(rest)
	} else if v == "freeze" || v == "unfreeze" {
		return e.machineFreeze(v, rest)
	} else if v == "add" {
		return e.machineAdd(rest)
	} else if v == "set-endpoint" {
		return e.machineSetEndpoint(rest)
	}
	var l listing
	var cluster string
	clusterFlag := func(fs *flag.FlagSet) { fs.StringVar(&cluster, "cluster", "", "") }
	verb, pos, err := e.noun("machine", args, &l, clusterFlag, clusterFlag)
	if err != nil {
		return err
	}
	return e.session(func(c *client.Client, _ *client.Response, _ *apitypes.ServerBody) error {
		if verb == "show" {
			id, _, err := machineByName(c, pos[0], cluster)
			if err != nil {
				return err
			}
			return e.machineShow(c, id)
		}
		q := url.Values{}
		if cluster != "" {
			id, err := clusterID(c, cluster)
			if err != nil {
				return err
			}
			q.Set("cluster", id)
		}
		raw, items, next, err := l.read(c, "/machines", q, nil)
		if err != nil {
			return err
		}
		ms, err := decode[apitypes.MachineBody](c, items...)
		if err != nil {
			return err
		}
		return e.emit(raw, func(w *tabwriter.Writer) {
			fmt.Fprintln(w, "MACHINE\tENDPOINT\tTALOS\tDESIRED\tAPPLIED (SOURCE)\tOBSERVED\tSTATE")
			for i, m := range ms {
				applied := "none"
				if m.Applied != nil {
					applied = m.Applied.Release + " (" + m.Applied.Source + ")"
				}
				tf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", machineLabel(m.Id, m.Name), m.TalosEndpoint, talosCell(items[i], m.RunningTalos), deref(m.Desired), applied, observedCell(m), stateCell(m))
			}
			more(w, next)
			fmt.Fprintln(w, "Health is not checked in this installation.")
		})
	})
}

// roleWords is a machine's role in a person's words: the API's "controlplane" is two words, and a value
// this client does not know is shown as the server sent it (the text is remote and escaped when printed).
func roleWords(r apitypes.MachineBodyRole) string {
	if r == apitypes.MachineBodyRoleControlplane {
		return "control plane"
	}
	return string(r)
}

// machineLabel is a machine as every command names it: its identifier, with its name beside it when it
// has one, as a cluster's is (client contracts A9). A machine with no name, and one a server older than
// API revision 10 serves with no member, is the identifier alone. The text is remote: it is escaped when
// it is printed, by tf and sf like every other string.
func machineLabel(id string, name *string) string {
	if name == nil || *name == "" {
		return id
	}
	return id + " (" + *name + ")"
}

func ago(t time.Time) string { return time.Since(t).Round(time.Second).String() + " ago" }

// servesRunningTalos says whether a machine answer holds runningTalos, null included. A server below
// API revision 74 leaves it out, and then nothing is said about the version.
func servesRunningTalos(machine []byte) bool {
	var held map[string]json.RawMessage
	return json.Unmarshal(machine, &held) == nil && held["runningTalos"] != nil
}

func talosCell(machine []byte, r *apitypes.RunningTalos) string {
	switch {
	case r != nil:
		return r.Version + ", " + ago(r.At)
	case servesRunningTalos(machine):
		return "not read"
	}
	return "-"
}

// talosLine is a cluster's line of Talos versions: which one its configuration is written for, and how
// many of its machines run which minor version, newest first. answers are ms as the server sent them.
func talosLine(contract string, answers []json.RawMessage, ms []apitypes.MachineBody) string {
	line := sf("Configuration written for Talos %s.", contract)
	type minor struct{ major, minor int }
	count, unread := map[minor]int{}, 0
	for i, m := range ms {
		switch r := m.RunningTalos; {
		case r != nil:
			var v minor
			_, _ = fmt.Sscanf(r.Version, "v%d.%d", &v.major, &v.minor) // the server records no other form
			count[v]++
		case servesRunningTalos(answers[i]):
			unread++
		default:
			return line
		}
	}
	if len(count) == 0 {
		if unread > 0 {
			line += " No Talos version read from its machines yet."
		}
		return line
	}
	var run []string
	for _, v := range slices.SortedFunc(maps.Keys(count), func(a, b minor) int { return cmp.Or(b.major-a.major, b.minor-a.minor) }) {
		run = append(run, sf("v%d.%d (%d)", v.major, v.minor, count[v]))
	}
	all := run[len(run)-1]
	if len(run) > 1 {
		all = strings.Join(run[:len(run)-1], ", ") + " and " + all
	}
	line += " Machines run " + all + "."
	if unread > 0 {
		line += sf(" Not read: %d.", unread)
	}
	return line
}

// observedCell compares the last configuration read with Applied and Desired, as the machine
// read attributes it (operator-experience.md §2.4); it is not a health result.
func observedCell(m apitypes.MachineBody) string {
	switch o := m.Observed; {
	case o == nil:
		return "none"
	case o.Release != nil && m.Applied != nil && *o.Release == m.Applied.Release:
		return "=applied, " + ago(o.At)
	case o.Release != nil && m.Desired != nil && *o.Release == *m.Desired:
		return "=desired, " + ago(o.At)
	case m.Applied != nil:
		return "differs from applied, " + ago(o.At)
	case m.Desired != nil:
		return "differs from desired, " + ago(o.At)
	default:
		return "-, " + ago(o.At)
	}
}

func stateCell(m apitypes.MachineBody) string {
	var s []string
	// An adopted machine's release does not wait to be applied (web/src/adoption.ts), and a changed
	// machine says neither: the change is decided first.
	pending := "release not applied yet"
	if m.Applied != nil && m.Applied.Source == "adoption" && m.Desired != nil && m.Applied.Release == *m.Desired {
		pending = "adopted"
	}
	if m.FormOnly {
		pending += " (differs in form only)"
	}
	for _, x := range []struct {
		on   bool
		text string
	}{{m.OpenDrift != nil, "changed on the machine"}, {m.PendingConvergence && m.OpenDrift == nil, pending}, {m.Frozen, "frozen"}, {m.ScopeState != "normal", "scope " + m.ScopeState}} {
		if x.on {
			s = append(s, x.text)
		}
	}
	if len(s) == 0 && strings.HasPrefix(observedCell(m), "=applied") {
		return "last read matched what was applied"
	}
	if len(s) == 0 {
		return "-"
	}
	return strings.Join(s, ", ")
}

// machineShow prints the machine and the status sentences of operator-experience.md §2.4,
// which also need its observations: every page is read, since the API serves them oldest first.
func (e *env) machineShow(c *client.Client, id string) error {
	r, err := c.Get("/machines/" + url.PathEscape(id))
	if err != nil {
		return err
	}
	ms, err := decode[apitypes.MachineBody](c, r.Body)
	if err != nil {
		return err
	}
	if e.output == "json" || e.output == "yaml" { // the resource alone; the sentences are the table's
		return e.emit(r.Body, nil)
	}
	// The epoch of the machine answer itself: Get may have refreshed LastEpoch past it already.
	first := r.Header.Get("Bronzeward-Epoch")
	items, err := c.List("/machines/" + url.PathEscape(id) + "/observations")
	if err != nil {
		return err
	}
	obs, err := decode[apitypes.ObservationBody](c, items...)
	if err != nil {
		return err
	}
	// The count of moves tells a move that came back from none: the epoch of the last answer cannot.
	// A move that came with the machine answer is not counted after it (§8.5, §8.6 item 3).
	if c.EpochMoves() != r.Moves {
		// A later answer showed a new epoch: the machine above and the observations come from
		// different snapshots, and the sentences could describe a state that never existed.
		now := c.Context.LastEpoch
		if now == first {
			return fmt.Errorf("the epoch moved and came back to %s while the machine was read; nothing is shown. Read it again with: %s",
				client.ShellWord(first), c.Context.Command("machine show "+client.ShellWord(id)))
		}
		return fmt.Errorf("the epoch changed from %s to %s while the machine was read; nothing is shown. Read it again with: %s",
			client.ShellWord(first), client.ShellWord(now), c.Context.Command("machine show "+client.ShellWord(id)))
	}
	m := ms[0]
	return e.emit(r.Body, func(w *tabwriter.Writer) {
		tf(w, "Machine\t%s\tcluster %s\n", machineLabel(m.Id, m.Name), m.Cluster)
		tf(w, "Endpoint\t%s\tplatform %s\n", m.TalosEndpoint, m.Platform)
		if m.Role != nil { // a machine imported before the role was stored shows none (choice §17.49)
			tf(w, "Role\t%s\n", roleWords(*m.Role))
		}
		tf(w, "Hardware\tnode ID %s\tSMBIOS UUID %s\n", deref(m.Hardware.TalosNodeId), deref(m.Hardware.SmbiosUuid))
		tf(w, "Scope\t%s\n", m.ScopeState)
		// A server without the numbers leaves them out of its answer: "none" would be false. The answer
		// itself says which server gave it, not the revision: two versions can serve side by side.
		var held struct {
			RunsAsImported *bool `json:"runsAsImported"`
		}
		if json.Unmarshal(r.Body, &held) == nil && held.RunsAsImported != nil {
			should, runs := versionLines(m)
			tf(w, "Versions\tshould run %s, runs %s\n", should, runs)
		}
		if t := m.RunningTalos; t != nil {
			fmt.Fprintln(w, sf("Runs Talos %s, read at %s.", t.Version, t.At.Format("2006-01-02 15:04:05 MST")))
		} else if servesRunningTalos(r.Body) {
			fmt.Fprintln(w, "No read of its Talos version recorded.")
		}
		for _, s := range sentences(m, obs) {
			fmt.Fprintln(w, s)
		}
	})
}

// causeWords is the cause of a value that was not read. One code does not say what to do; the console says
// the same (web/src/machine.tsx).
func causeWords(cause string) string {
	if cause == "machine-config-undecodable" {
		return "the machine answered, but this server's Talos library cannot load its configuration; repair it with talosctl, or run a Bronzeward release whose Talos library loads it"
	}
	return cause
}

// sentences are operator-experience.md §2.4's status sentences, derived only from the machine
// read and its observations.
func sentences(m apitypes.MachineBody, obs []apitypes.ObservationBody) []string {
	var s []string
	add := func(f string, a ...any) { s = append(s, sf(f, a...)) }
	at := func(t time.Time) string { return t.Format("2006-01-02 15:04:05 MST") }
	basis, latest := -1, (*apitypes.ObservationBody)(nil)
	for i, o := range obs {
		if m.Observed != nil && o.Id == m.Observed.Observation {
			basis = o.Basis
		}
		if len(o.Unread) > 0 && (latest == nil || o.Basis > latest.Basis) {
			latest = &obs[i]
		}
	}
	applied := "none"
	if m.Applied != nil {
		applied = m.Applied.Release
	}
	switch o := m.Observed; {
	case o == nil:
		add("No configuration read recorded.")
	case m.OpenDrift != nil:
		since := m.OpenDrift.Observation
		if i := slices.IndexFunc(obs, func(x apitypes.ObservationBody) bool { return x.Id == since }); i >= 0 {
			since = at(obs[i].At)
		}
		add("Changed on the machine since %s: a read differed from what Bronzeward last verified (%s).", since, applied)
		if o.Release != nil && m.Desired != nil && *o.Release == *m.Desired {
			add("It equals the selected release; that does not close the drift.")
		}
	case o.Release == nil:
		add("The configuration read at %s matched neither Applied nor Desired, and no drift is open; an operation may hold the machine. See the timeline.", at(o.At))
	case *o.Release == applied:
		add("The configuration read at %s is attributed to %s, which is the Applied release (by %s).", at(o.At), applied, m.Applied.Source)
		if m.Applied.Source == "adoption" {
			add("Adopted from the node's own bytes; the release's compiled configuration may differ. The adopt plan's evidence says whether it does (release not applied yet); a later apply-config plan withholds its diff when it does, unless it differs in form only.")
			if deref(m.Desired) == applied {
				add("The read may match the adopted bytes or this release's compiled configuration; the API does not say which.")
			}
		}
	default:
		add("The configuration read at %s is attributed to the selected release %s, not the Applied one, and no drift is open; an operation may hold the machine. See the timeline.", at(o.At), *o.Release)
	}
	if m.Applied == nil {
		add("Not applied or adopted by Bronzeward.")
	}
	switch {
	case m.Desired == nil:
		add("No release selected.")
	case m.PendingConvergence && m.Applied == nil:
		add("Release not applied yet: the selected release %s has not been applied to this machine.", *m.Desired)
	case m.OpenDrift != nil:
		// Drift is the sentence above; a release not applied yet and drift are different (§2.4).
	case m.FormOnly:
		add("Differs in form only (comments and encoding): the selected release %s for this machine. The release has the same documents, keys and values as the configuration Bronzeward adopted from the machine. The first apply sends the release's text, without the comments of the adopted configuration.", *m.Desired)
	case m.PendingConvergence:
		add("Release not applied yet: the configuration of the selected release %s for this machine differs from what Bronzeward applied.", *m.Desired)
	case m.ContentEqual:
		add("The selected release %s holds the same settings as the configuration Bronzeward applied and is written differently (quoting, say). Nothing needs applying.", *m.Desired)
	case m.Applied != nil && *m.Desired != m.Applied.Release:
		add("The selected release %s carries this machine's applied configuration unchanged.", *m.Desired)
	}
	if latest != nil && latest.Basis > basis {
		var causes []string
		for _, k := range slices.Sorted(maps.Keys(latest.Unread)) {
			causes = append(causes, k+": "+causeWords(latest.Unread[k].Cause))
		}
		add("The latest read at %s could not read: %s.", at(latest.At), strings.Join(causes, "; "))
	}
	if m.Frozen {
		add(freezeSentence)
	}
	return append(s, "Health: not checked.")
}

// statusCmd combines GET /server, GET /recovery, the machines with open drift and the unresolved
// operations (#254 contracts); every page of both lists is read, since the drift filter is the
// client's own.
func (e *env) statusCmd(args []string) error {
	if _, err := e.parse("status", args, 0, nil); err != nil {
		return err
	}
	return e.session(func(c *client.Client, sr *client.Response, srv *apitypes.ServerBody) error {
		first, moves := c.Context.LastEpoch, c.EpochMoves() // the epoch of the GET /server above, and the moves so far
		// GET /recovery needs viewer on the whole installation: a person with roles on some clusters
		// only is refused it, and status shows the rest without it (persistence and API §10.6).
		var rec *apitypes.RecoveryBody
		recBody := json.RawMessage("null")
		r, err := c.Get("/recovery")
		var refusal *client.Problem
		if errors.As(err, &refusal) && refusal.Status == http.StatusForbidden && refusal.Code() == "forbidden" {
			err = nil
		} else if err != nil {
			return err
		} else {
			recs, err := decode[apitypes.RecoveryBody](c, r.Body)
			if err != nil {
				return err
			}
			rec, recBody = &recs[0], r.Body
		}
		items, err := c.List("/machines")
		if err != nil {
			return err
		}
		ms, err := decode[apitypes.MachineBody](c, items...)
		if err != nil {
			return err
		}
		drifted, ids := []json.RawMessage{}, []string{}
		for i, m := range ms {
			if m.OpenDrift != nil {
				drifted, ids = append(drifted, items[i]), append(ids, m.Id)
			}
		}
		ops, err := c.List("/operations?state=unresolved")
		if err != nil {
			return err
		}
		unresolved, err := decode[apitypes.OperationBody](c, ops...)
		if err != nil {
			return err
		}
		// The count of moves tells a move that came back from none: the epoch of the last answer cannot (§8.5, §8.6 item 3).
		if c.EpochMoves() != moves {
			// A later read showed a new epoch: the server answer above, with its revision and start mode,
			// is stale, and so is every other part of this snapshot.
			now := c.Context.LastEpoch
			if now == first {
				return fmt.Errorf("the epoch moved and came back to %s while the status was read; nothing is shown. Read it again with: %s",
					client.ShellWord(first), c.Context.Command("status"))
			}
			return fmt.Errorf("the epoch changed from %s to %s while the status was read; nothing is shown. Read it again with: %s",
				client.ShellWord(first), client.ShellWord(now), c.Context.Command("status"))
		}
		snapshot := map[string]any{"server": json.RawMessage(sr.Body), "recovery": recBody,
			"driftedMachines": drifted, "unresolvedOperations": ops}
		if rec == nil {
			// Beside the null recovery member, the facts the table shows from the answers' headers (§9.1).
			snapshot["epoch"], snapshot["recoveryMode"] = c.Context.LastEpoch, c.RecoveryMode()
		}
		raw, err := json.Marshal(snapshot)
		if err != nil {
			return err
		}
		return e.emit(raw, func(w *tabwriter.Writer) {
			tf(w, "Context\t%s\n", c.Context.Where())
			tf(w, "Server\t%s, API revision %d, start mode %s\n", client.Printable(srv.Version), srv.ApiRevision, client.ShownStartMode(string(srv.StartMode)))
			epoch, mode := c.Context.LastEpoch, "off"
			if rec == nil {
				// The epoch and the mode are those of the answers read above, which carry both (§9.1).
				if c.RecoveryMode() {
					mode = "on"
				}
				mode += " (its entry and scopes need the viewer role on the whole installation, and are not shown)"
			} else {
				epoch = rec.Epoch
				if rec.RecoveryMode {
					mode = "on"
					if rec.Entry != nil {
						mode += " since " + rec.Entry.EnteredAt.Format("2006-01-02 15:04:05 MST")
					}
					var scopes []string
					for _, s := range rec.Scopes {
						if s.State != "normal" {
							scopes = append(scopes, s.Machine+" "+s.State)
						}
					}
					mode += ". Scopes: " + count(scopes)
				}
			}
			tf(w, "Epoch\t%s\n", client.Printable(epoch))
			tf(w, "Recovery mode\t%s\n", mode)
			tf(w, "Open drift\t%s\n", count(ids))
			var opIDs []string
			for _, o := range unresolved {
				opIDs = append(opIDs, o.Id+" ("+o.Kind+")")
			}
			tf(w, "Unresolved operations\t%s\n", count(opIDs))
			fmt.Fprintln(w, "Health\tnot checked")
		})
	})
}

func count(ids []string) string {
	if len(ids) == 0 {
		return "none"
	}
	return fmt.Sprintf("%d: %s", len(ids), strings.Join(ids, ", "))
}
