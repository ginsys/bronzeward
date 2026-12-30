package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// The changes that wait (persistence-api.md §3.7): config set, unset and leave-out write one, changes show lists them,
// and changes undo takes one away. The words are those of the page Changes of a cluster. Nothing is sent to a machine by
// any of these.

// The API revisions that serve the list with set and undo, and unset with leave-out.
const (
	changesRevision   = 55
	changeActRevision = 58
)

const (
	savesLater = "Nothing is sent to a machine. Saving comes later."
	// seeEffect stands where nothing is said of what a machine would get, so that nobody takes the list for a comparison.
	seeEffect = "What each machine would get is on the page Changes of the web console."
)

// configWrite is config set, unset and leave-out.
func (e *env) configWrite(act string, args []string) (err error) {
	name := "config " + act
	var place, machine, document, base, file given
	var rf repeatFlags
	pos, err := e.parse(name, args, anyArgs, func(fs *flag.FlagSet) {
		fs.Var(&place, "place", "")
		fs.Var(&machine, "machine", "")
		fs.Var(&document, "document", "")
		fs.Var(&base, "base", "")
		if act == "set" {
			fs.Var(&file, "file", "")
		}
		rf.flags(fs)
	})
	if err != nil {
		return err
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return err
	}
	want, takes := 2, "a cluster and a setting"
	if act == "set" && !file.set {
		want, takes = 3, "a cluster, a setting and a value, or --file in place of the value"
	}
	refused := func(format string, args ...any) error {
		return usageError{ef(format+"; nothing was sent", args...)}
	}
	switch {
	case len(pos) != want:
		return refused("%s takes %s, got %d argument(s)", name, takes, len(pos))
	case len(stdinUsers(file.v, "", false)) > 0 && e.tokenFromStdin():
		return refused("--file and the token read standard input, which only one of them can: give the token in a file")
	case slices.ContainsFunc(append([]string{document.v, machine.v}, pos[1:]...), func(s string) bool { return !utf8.ValidString(s) }):
		return refused("the setting, the value, the document or the machine is not UTF-8 text")
	case place.set == machine.set:
		return refused("%s takes --place or --machine, one of the two", name)
	case machine.set && machine.v == "":
		return refused("--machine needs a machine's name or its ID")
	case place.set && place.v != "all" && place.v != "controlplane" && place.v != "worker":
		return refused("--place is all, controlplane or worker, not %s", place.v)
	}
	in := apitypes.ChangeInput{Act: apitypes.ChangeInputAct(act), Pointer: &pos[1]}
	if base.set {
		n, err := revisionNumber(base.v)
		if err != nil {
			return refused("--base is the revision that changes show prints for the waiting change")
		}
		in.BaseRevision = &n
	}
	if document.v != "" && document.v != "v1alpha1" { // what the DOCUMENT column of config show calls the main document
		in.Document = &document.v
	}
	if act == "set" {
		var value string
		if file.set {
			if value, err = valueFile(file.v); err != nil {
				return err
			}
		} else if value = pos[2]; client.Unprintable(value) {
			// The line that repeats a write could not hold it as it is.
			return refused("a value of several lines, or one with a control or direction character, is given with --file")
		}
		in.Value = &value
	}

	ref := pos[0]
	if err := repeatByClusterID(ref, rp); err != nil {
		return err
	}
	if machine.set {
		if err := repeatByID(machine.v, rp); err != nil {
			return err
		}
	}
	c, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = joinStoredSave(err, c.Save()) }()
	if !isClusterID(ref) || machine.set && !isMachineID(machine.v) {
		if err := serverRead(c); err != nil {
			return err
		}
	}
	var at epochBind
	cluster := ref
	if !isClusterID(ref) {
		cl, read, err := clusterByRef(c, ref)
		if err != nil {
			return err
		}
		cluster, at = cl.Id, read
		e.typed.positional(ref, cluster)
	}
	where := map[string]string{"all": "all machines", "controlplane": "the control planes", "worker": "the workers"}[place.v]
	if place.set {
		p := apitypes.ChangeInputPlace(place.v)
		in.Place = &p
	} else {
		id := machine.v
		if !isMachineID(id) {
			within, read, err := machineByName(c, machine.v, cluster)
			if err != nil {
				return err
			}
			id = within
			if at.epoch == "" {
				at = read
			}
			e.typed.set("machine", id)
		}
		in.Machine, where = &id, "machine "+machine.v
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	path := "/clusters/" + url.PathEscape(cluster) + "/changes"
	needs := changesRevision
	if act != "set" {
		needs = changeActRevision
	}
	w := &client.Write{Method: http.MethodPost, Path: path, Body: body, Repeat: rp, NeedsRevision: needs, Check: "changes show " + client.ShellWord(cluster)}
	if at.epoch != "" {
		w.ReadsAt(at.epoch, at.moves)
	}
	err = e.writeWith(c, nil, w, func(c *client.Client, r *client.Response) ([]string, error) {
		var b apitypes.ChangeBody
		if err := json.Unmarshal(r.Body, &b); err != nil {
			return nil, err
		}
		setting := settingWords(deref(b.Document), deref(b.Pointer))
		head := sf("Waits at %s: %s, ", where, setting)
		var lines []string
		switch {
		case b.Act != "set":
			lines = []string{head + lowerFirst(changeWords(b, machine.set)) + "."}
		case b.Value == nil:
			lines = []string{head + "set to a value not shown to you."}
		case strings.Contains(strings.TrimRight(*b.Value, "\n"), "\n"):
			lines = []string{head + "set to:"}
			for _, l := range strings.Split(strings.TrimRight(*b.Value, "\n"), "\n") {
				lines = append(lines, sf("  %s", l))
			}
		default:
			lines = []string{head + sf("set to %s.", strings.TrimRight(*b.Value, "\n"))}
		}
		return append(lines, savesLater,
			"See what waits: "+c.Context.Command("changes show "+client.ShellWord(cluster)),
			seeEffect,
			"Undo it: "+undoLine(c, cluster, b.Id, b.Revision)), nil
	})
	return e.writeRefused(c, err, cluster, act, file, machine.set)
}

// tokenFromStdin reports that the automation token is read from what standard input is: --token-stdin, or a token file,
// named where client.TokenInput is read from, that is the same file.
func (e *env) tokenFromStdin() bool {
	if e.tokenStdin {
		return true
	}
	src := e.tokenFile
	if x, err := e.selected(); src == "" && err == nil && x.Automation != nil {
		src = x.Automation.TokenFile
	}
	src = cmp.Or(src, os.Getenv("BRONZEWARD_TOKEN_FILE"))
	return src != "" && isStdin(src)
}

// writeRefused adds to a refusal of a write what the page says below it, and the command that goes on from there. It
// reads the list for that, and looks up no revision to send by itself. file is --file as given.
func (e *env) writeRefused(c *client.Client, err error, cluster, act string, file given, atMachine bool) error {
	var u *client.Unknown
	var p *client.Problem
	if errors.As(err, &u) || !errors.As(err, &p) {
		return err
	}
	rule, _ := p.Doc["rule"].(string)
	id, _ := p.Doc["change"].(string)
	// again is the command as typed, with --base in place of what was given, or without it.
	again := func(base int) string {
		cmd := *e.typed
		cmd.words = append([]word(nil), cmd.words...)
		cmd.drop("base")
		if base > 0 {
			cmd.set("base", strconv.Itoa(base))
		}
		line := cmd.args(c.Context.Name)
		if client.Unprintable(line...) {
			return "No command line can be printed: a value holds a control or direction character."
		}
		return client.CommandLine(line)
	}
	// readAgain stands below a line that writes again: it holds where the value comes from, not the value.
	readAgain := func() []string {
		switch {
		case !file.set:
			return nil
		case file.v == "-" || isStdin(file.v):
			return []string{"It asks for input again: give " + strings.Join(e.again(nil), " and ") + " again."}
		}
		return []string{sf("The value is read again from %s when you run it.", file.v)}
	}
	var more []string
	switch rule {
	case "stale-base":
		row, unread := e.waiting(c, cluster, id)
		switch {
		case id == "":
			more = append([]string{"Not changed: nothing waits here now. Run it again without --base: " + again(0)}, readAgain()...)
		case unread != nil:
			more = []string{"A change waits here, and it could not be read. See what waits: " + c.Context.Command("changes show "+client.ShellWord(cluster))}
		case row == nil:
			more = append([]string{"Not changed: the change that was there is gone. Run it again without --base: " + again(0)}, readAgain()...)
		default:
			more = []string{sf("%s changed this at %s: ", e.who(row.Author), row.At.Format(time.RFC3339)) + client.Printable(changeWords(*row, atMachine)) + ".",
				"To replace it: " + again(row.Revision)}
			more = append(more, readAgain()...)
		}
	case "overlaps":
		row, unread := e.waiting(c, cluster, id)
		switch {
		case id == "":
		case unread != nil:
			more = []string{"A change that waits is in the way, and it could not be read. See what waits: " + c.Context.Command("changes show "+client.ShellWord(cluster))}
		case row == nil:
			more = append([]string{"Not changed: the change that was in the way is gone. Run it again: " + again(0)}, readAgain()...)
		default:
			more = []string{sf("A change that waits holds this setting or is inside it. Waiting at %s: ", settingWords(deref(row.Document), deref(row.Pointer))) +
				client.Printable(changeWords(*row, atMachine)) + ". Undo it first.",
				"To undo it: " + undoLine(c, cluster, row.Id, row.Revision)}
		}
	case "nothing-here":
		if act == "unset" {
			cmd := *e.typed
			cmd.name = []string{"config", "leave-out"}
			if line := cmd.args(c.Context.Name); !client.Unprintable(line...) {
				more = []string{"To leave it out here instead: " + client.CommandLine(line)}
			}
		}
	}
	return withLines(err, more)
}

// withLines is err with more lines below it, each on a line of its own.
func withLines(err error, more []string) error {
	all := []error{err}
	for _, l := range more {
		all = append(all, errors.New(l))
	}
	return errors.Join(all...)
}

// waiting is the row of the cluster's list with the identifier, nil where there is none. An error says the list could
// not be read. It only words a message.
func (e *env) waiting(c *client.Client, cluster, id string) (*apitypes.ChangeBody, error) {
	if id == "" {
		return nil, nil
	}
	rows, _, err := readChanges(c, cluster)
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if rows[i].Id == id {
			e.preload(c, rows[i].Author)
			return &rows[i], nil
		}
	}
	return nil, nil
}

// readChanges is the whole list of the cluster's waiting changes, oldest first, with each row as served.
func readChanges(c *client.Client, cluster string) ([]apitypes.ChangeBody, []json.RawMessage, error) {
	items, err := c.List("/clusters/" + url.PathEscape(cluster) + "/changes?limit=500")
	if err != nil {
		return nil, nil, err
	}
	rows, err := decode[apitypes.ChangeBody](c, items...)
	if err != nil {
		return nil, nil, err
	}
	// A change written again between two pages is read twice; the later page holds what it says now.
	last := map[string]int{}
	for i, r := range rows {
		last[r.Id] = i
	}
	kept, raw := []apitypes.ChangeBody{}, []json.RawMessage{}
	for i, r := range rows {
		if last[r.Id] == i {
			kept, raw = append(kept, r), append(raw, items[i])
		}
	}
	return kept, raw, nil
}

// changeWords is what happens to the setting, on one line, as the page Changes says it.
func changeWords(b apitypes.ChangeBody, atMachine bool) string {
	taken := "a profile"
	if b.Fragment != nil {
		taken = "a fragment"
	}
	switch b.Act {
	case "set":
		if b.Value == nil {
			return "Set to a value not shown to you"
		}
		return "Set to " + short(*b.Value)
	case "unset":
		if atMachine {
			return "Removes this machine's setting"
		}
		return "Removes this place's own setting"
	case "leave-out":
		return "Left out here"
	case "attach":
		return "Attaches " + taken
	case "detach":
		return "Detaches " + taken
	}
	return string(b.Act)
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

func undoLine(c *client.Client, cluster, change string, revision int) string {
	return c.Context.Command(fmt.Sprintf("changes undo %s %s --base %d", client.ShellWord(cluster), client.ShellWord(change), revision))
}

// revisionNumber is a change's revision as typed.
func revisionNumber(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err == nil && n < 1 {
		err = errors.New("not a revision")
	}
	return n, err
}

// valueFile is the value that --file names, "-" for standard input.
func valueFile(path string) (string, error) {
	src := stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return "", ef("--file: %w; nothing was sent", err)
		}
		defer f.Close()
		src = f
	}
	b, err := readInput(src, "the value")
	if err != nil {
		return "", ef("--file: %w; nothing was sent", err)
	}
	return string(b), nil
}

// positional puts the identifier where the name stood as a positional argument.
func (c *command) positional(ref, id string) {
	for i, w := range c.words {
		if w.flag == "" && w.value() == ref {
			c.words[i] = argWord(id)
			return
		}
	}
}

func (e *env) changesCmd(args []string) error {
	v, rest, err := e.verb("changes", args, verbsOf("changes")...)
	if err != nil {
		return err
	}
	if v == "show" {
		return e.changesShow(rest)
	}
	return e.changesUndo(rest)
}

// changesShow lists the changes that wait; -o json and -o yaml print {changes}, each row as served.
func (e *env) changesShow(args []string) error {
	pos, err := e.parse("changes show", args, 1, nil)
	if err != nil {
		return err
	}
	return e.session(func(c *client.Client, _ *client.Response, srv *apitypes.ServerBody) error {
		if srv.ApiRevision < changesRevision {
			return usageError{fmt.Errorf("the server serves API revision %d; this needs revision %d or later; nothing was sent", srv.ApiRevision, changesRevision)}
		}
		cl, _, err := clusterByRef(c, pos[0])
		if err != nil {
			return err
		}
		rows, items, err := readChanges(c, cl.Id)
		if err != nil {
			return err
		}
		if e.output != "table" {
			return e.printComposite(map[string]any{"changes": append([]json.RawMessage{}, items...)})
		}
		return e.changesTable(c, cl.Id, rows)
	})
}

// changesTable prints the changes that wait, the wider places first.
func (e *env) changesTable(c *client.Client, cluster string, rows []apitypes.ChangeBody) error {
	if len(rows) == 0 {
		return tf(e.out, "No change waits in this cluster.\nWhat you change in a draft is not listed here.\n")
	}
	var names map[string]string
	if slices.ContainsFunc(rows, func(r apitypes.ChangeBody) bool { return r.Machine != nil }) {
		names, _ = machineNames(c, cluster) // identifiers stand where the read fails
	}
	name := func(machine *string) string {
		if machine == nil {
			return ""
		}
		return cmp.Or(names[*machine], *machine)
	}
	order := []string{"all", "controlplane", "worker", "machine"}
	rows = slices.Clone(rows)
	slices.SortStableFunc(rows, func(a, b apitypes.ChangeBody) int {
		return cmp.Or(cmp.Compare(slices.Index(order, string(a.Place)), slices.Index(order, string(b.Place))),
			strings.Compare(name(a.Machine), name(b.Machine)),
			strings.Compare(settingWords(deref(a.Document), deref(a.Pointer)), settingWords(deref(b.Document), deref(b.Pointer))))
	})
	authors := make([]string, len(rows))
	for i, r := range rows {
		authors[i] = r.Author
	}
	e.preload(c, authors...)
	w, flush := e.newTable()
	fmt.Fprintln(w, "CHANGE\tREVISION\tPLACE\tDOCUMENT\tSETTING\tWHAT\tWHO\tWHEN")
	for _, r := range rows {
		tf(w, "%s\t%d\t%s\t%s\t%s\t%s\t%s\t%s\n", r.Id, r.Revision, placeTitle(r, name(r.Machine)),
			configDocument(deref(r.Document)), orDash(deref(r.Pointer)), changeWords(r, r.Machine != nil), e.who(r.Author), r.At.Format(time.RFC3339))
	}
	if err := flush(); err != nil {
		return err
	}
	return tf(e.out, "%s\nWhat you change in a draft is not listed here.\n%s\nTo undo one: %s\n", savesLater, seeEffect,
		c.Context.Command("changes undo "+client.ShellWord(cluster)+" <CHANGE> --base <REVISION>"))
}

func (e *env) changesUndo(args []string) (err error) {
	var base given
	var rf repeatFlags
	pos, err := e.parse("changes undo", args, 2, func(fs *flag.FlagSet) {
		fs.Var(&base, "base", "")
		rf.flags(fs)
	})
	if err != nil {
		return err
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return err
	}
	n, err := revisionNumber(base.v)
	if err != nil {
		return usageError{errors.New("changes undo takes --base, the revision that changes show prints for the change; nothing was sent")}
	}
	ref, change := pos[0], pos[1]
	if err := repeatByClusterID(ref, rp); err != nil {
		return err
	}
	c, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = joinStoredSave(err, c.Save()) }()
	var at epochBind
	cluster := ref
	if !isClusterID(ref) {
		if err := serverRead(c); err != nil {
			return err
		}
		cl, read, err := clusterByRef(c, ref)
		if err != nil {
			return err
		}
		cluster, at = cl.Id, read
		e.typed.positional(ref, cluster)
	}
	path := "/clusters/" + url.PathEscape(cluster) + "/changes/" + url.PathEscape(change) + "?baseRevision=" + strconv.Itoa(n)
	w := &client.Write{Method: http.MethodDelete, Path: path, Repeat: rp, NeedsRevision: changesRevision, Check: "changes show " + client.ShellWord(cluster)}
	if at.epoch != "" {
		w.ReadsAt(at.epoch, at.moves)
	}
	label := change
	var prep func(*client.Client) error
	if e.output == "table" && rp == nil {
		// The row is read before it goes, to name it afterwards; a failed read leaves the identifier.
		prep = func(c *client.Client) error {
			if row, _ := e.waiting(c, cluster, change); row != nil {
				label = namedLabel(c, cluster, *row)
			}
			return nil
		}
	}
	err = e.writeWith(c, prep, w, func(*client.Client, *client.Response) ([]string, error) {
		return []string{sf("Undone: %s.", label)}, nil
	})
	var u *client.Unknown
	var p *client.Problem
	if errors.As(err, &u) || !errors.As(err, &p) {
		return err
	}
	switch rule, _ := p.Doc["rule"].(string); {
	case p.Code() == "not-found" && p.Doc["detail"] == "no such change":
		return withLines(err, []string{sf("Nothing was undone. This was gone already: %s.", label)})
	case rule == "stale-base":
		row, unread := e.waiting(c, cluster, change)
		switch {
		case unread != nil:
			return withLines(err, []string{sf("Nothing was undone: somebody changed %s, and what it is now could not be read. See what waits: ", label) +
				c.Context.Command("changes show "+client.ShellWord(cluster))})
		case row == nil:
			return withLines(err, []string{sf("Nothing was undone. This was gone already: %s.", label)})
		}
		return withLines(err, []string{
			sf("Nothing was undone: %s changed %s at %s.", e.who(row.Author), namedLabel(c, cluster, *row), row.At.Format(time.RFC3339)),
			sf("It is now: %s.", changeWords(*row, row.Machine != nil)),
			"To undo it as it is now: " + undoLine(c, cluster, row.Id, row.Revision)})
	}
	return err
}

// machineNames are the names of the cluster's machines, by identifier.
func machineNames(c *client.Client, cluster string) (map[string]string, error) {
	raw, err := c.List("/machines?" + url.Values{"cluster": {cluster}, "limit": {"500"}}.Encode())
	if err != nil {
		return nil, err
	}
	machines, err := decode[apitypes.MachineBody](c, raw...)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, m := range machines {
		if m.Name != nil {
			names[m.Id] = *m.Name
		}
	}
	return names, nil
}

// namedLabel is rowLabel with a machine by its name, or by its identifier where the read fails or it has none.
func namedLabel(c *client.Client, cluster string, b apitypes.ChangeBody) string {
	if b.Machine == nil {
		return rowLabel(b, "")
	}
	names, _ := machineNames(c, cluster) // it only words a message
	return rowLabel(b, cmp.Or(names[*b.Machine], *b.Machine))
}

// rowLabel names a row: its setting, then its place. machine is what a row at a machine calls it.
func rowLabel(b apitypes.ChangeBody, machine string) string {
	what := settingWords(deref(b.Document), deref(b.Pointer))
	if b.Pointer == nil {
		what = "the change " + strconv.Quote(changeWords(b, b.Machine != nil))
	}
	return what + ", " + placeTitle(b, machine)
}

func placeTitle(b apitypes.ChangeBody, machine string) string {
	switch b.Place {
	case "all":
		return "All machines"
	case "controlplane":
		return "Control planes"
	case "worker":
		return "Workers"
	}
	return machine
}
