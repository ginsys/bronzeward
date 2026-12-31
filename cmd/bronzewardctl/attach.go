package main

import (
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"net/url"
	"strconv"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// config attach and config detach (ginsys/bronzeward#1731) write a change that waits for a whole fragment
// (persistence-api.md §3.7). A person types a name; the server takes identifiers. This turns the one into the other,
// refuses where the name means two fragments, and says what the server answered. The server decides what may be
// attached and what goes.

// attachRevision is the API revision that attaches and detaches a fragment.
const attachRevision = 65

func (e *env) configItem(act string, args []string) (err error) {
	name := "config " + act
	var place, machine, base, from, version given
	var rf repeatFlags
	pos, err := e.parse(name, args, anyArgs, func(fs *flag.FlagSet) {
		fs.Var(&place, "place", "")
		fs.Var(&machine, "machine", "")
		fs.Var(&from, "from", "")
		fs.Var(&base, "base", "")
		if act == "attach" {
			fs.Var(&version, "version", "")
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
	if len(pos) != 2 {
		return refusedArgs("%s takes a cluster and a fragment, got %d argument(s)", name, len(pos))
	}
	if err := checkPlace(name, place, machine); err != nil {
		return err
	}
	ref, fragment := pos[0], pos[1]
	in := apitypes.ChangeInput{Act: apitypes.ChangeInputAct(act)}
	if base.set {
		n, err := revisionNumber(base.v)
		if err != nil {
			return refusedArgs("--base is the revision that changes show prints for the waiting change")
		}
		in.BaseRevision = &n
	}
	number := 0 // the version that --version names, 0 for the one the fragment holds
	if version.set {
		if number, err = revisionNumber(version.v); err != nil {
			return refusedArgs("--version is the number of a version, as fragment history lists it")
		}
	}
	if from.set && from.v != "cluster" && from.v != "library" {
		return refusedArgs("--from is cluster or library, not %s", from.v)
	}
	if err := repeatByClusterID(ref, rp); err != nil {
		return err
	}
	if machine.set {
		if err := repeatByID(machine.v, rp); err != nil {
			return err
		}
	}
	// A repeat is the request that was sent: the name may mean another fragment now, and the fragment another version.
	if rp != nil && (!from.set || act == "attach" && !version.set) {
		flags, them := "--from", "it"
		if act == "attach" {
			flags, them = "--from and --version", "them"
		}
		return refusedArgs("a repeat of %s gives %s as the outcome-unknown block printed %s", name, flags, them)
	}

	c, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = joinStoredSave(err, c.Save()) }()
	if rp == nil {
		_, srv, err := c.Server()
		if err != nil {
			return err
		}
		if srv.ApiRevision < attachRevision {
			return refusedArgs("the server serves API revision %d; %sing a fragment needs revision %d or later", srv.ApiRevision, act, attachRevision)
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
	where, err := e.writePlace(c, &in, place, machine, cluster, &at)
	if err != nil {
		return err
	}
	w := &client.Write{Method: http.MethodPost, Path: "/clusters/" + url.PathEscape(cluster) + "/changes", Repeat: rp,
		NeedsRevision: attachRevision, Check: "changes show " + client.ShellWord(cluster)}
	if at.epoch != "" {
		w.ReadsAt(at.epoch, at.moves)
	}
	var head sourceHead
	prep := func(c *client.Client) (err error) {
		var heads []sourceHead
		if at.epoch == "" {
			heads, err = boundHeads(c, w, fragmentKind)
		} else {
			heads, _, err = readHeads(c, fragmentKind)
		}
		if err != nil {
			return err
		}
		if head, err = fragmentByName(c, heads, act, cluster, fragment, from.v, number > 0); err != nil {
			return err
		}
		in.Fragment = &head.Id
		e.typed.set("from", map[bool]string{true: "library", false: "cluster"}[head.Cluster == nil])
		if act == "attach" {
			revision, n := deref(head.Revision), head.RevisionNumber
			if number > 0 {
				if revision, err = versionOf(c, head, number); err != nil {
					return err
				}
				n = &number
			}
			in.Revision = &revision
			if n != nil {
				e.typed.set("version", strconv.Itoa(*n))
			}
		}
		w.Body, err = json.Marshal(in)
		return err
	}
	err = e.writeWith(c, prep, w, func(c *client.Client, r *client.Response) ([]string, error) {
		var b apitypes.ChangeBody
		if err := json.Unmarshal(r.Body, &b); err != nil {
			return nil, err
		}
		what := fragmentWords(head.Cluster == nil, head.Name)
		from := "each of these machines"
		if machine.set {
			from = "this machine"
		}
		var lines []string
		if act == "attach" {
			if b.ItemRevisionNumber != nil {
				what += sf(", version %d,", *b.ItemRevisionNumber)
			}
			lines = []string{sf("Attaches %s at %s.", what, where), sf("Every other version of %s goes from %s, wherever it stood.", head.Name, from)}
		} else {
			lines = []string{sf("Detaches %s at %s.", what, where), sf("It goes from %s, wherever it stood.", from),
				"A version that a profile brings stays."}
		}
		one := "<machine>"
		if machine.set {
			one = client.ShellWord(machine.v)
		}
		return append(lines, "It waits; no machine gets it yet.",
			"Undo it: "+undoLine(c, cluster, b.Id, b.Revision),
			"See what one machine would get: "+c.Context.Command("changes show "+client.ShellWord(cluster)+" --machine "+one)), nil
	})
	err = e.writeRefused(c, err, cluster, act, given{}, machine.set)
	return e.itemRefused(c, err, cluster, head)
}

// refusedArgs is a command refused before it wrote anything: exit 2.
func refusedArgs(format string, args ...any) error {
	return usageError{ef(format+"; nothing was sent", args...)}
}

// fragmentWords names a fragment by which of the two it is.
func fragmentWords(library bool, name string) string {
	if library {
		return "library fragment " + name
	}
	return "this cluster's fragment " + name
}

// fragmentByName is the fragment that name and --from mean in the cluster: its own, or the library's. A detach takes a
// removed one too, whose stored versions can still stand on machines.
func fragmentByName(c *client.Client, heads []sourceHead, act, cluster, name, from string, versioned bool) (sourceHead, error) {
	var found []sourceHead
	for _, h := range heads {
		library := h.Cluster == nil
		if h.Name == name && (library || *h.Cluster == cluster) && (from == "" || library == (from == "library")) {
			found = append(found, h)
		}
	}
	if len(found) == 0 {
		switch from {
		case "library":
			return sourceHead{}, refusedArgs("the library has no fragment named %s", name)
		case "cluster":
			return sourceHead{}, refusedArgs("this cluster has no fragment of its own named %s", name)
		}
		return sourceHead{}, withLines(refusedArgs("no fragment named %s in this cluster or in the library", name),
			[]string{"The library's: " + c.Context.Command("fragment list")})
	}
	// A removed fragment still holds its name, so it counts here: the other of the two is not taken in silence.
	if len(found) > 1 {
		return sourceHead{}, refusedArgs("This cluster and the library both have a fragment named %s. Add --from cluster or --from library", name)
	}
	// With a version named the server says whether it can be attached: a repeat of a write asks for one that may have
	// been removed since.
	h := found[0]
	if act == "attach" && !versioned && h.Revision == nil {
		return sourceHead{}, withLines(refusedArgs("%s was removed and holds no version to attach", fragmentWords(h.Cluster == nil, name)),
			[]string{versionsLine(c, h.Id)})
	}
	return h, nil
}

// versionsLine is the command that lists a fragment's versions.
func versionsLine(c *client.Client, head string) string {
	return "Its versions: " + c.Context.Command("fragment history "+client.ShellWord(head))
}

// versionOf is the revision of the head that has the number, from every page of its revisions.
func versionOf(c *client.Client, head sourceHead, number int) (string, error) {
	items, err := c.List("/fragments/" + url.PathEscape(head.Id) + "/revisions?limit=500")
	if err != nil {
		return "", err
	}
	revisions, err := decode[apitypes.FragmentRevisionBody](c, items...)
	if err != nil {
		return "", err
	}
	for _, r := range revisions {
		if r.Number == number {
			return r.Id, nil
		}
	}
	return "", withLines(refusedArgs("%s has no version %d", fragmentWords(head.Cluster == nil, head.Name), number),
		[]string{versionsLine(c, head.Id)})
}

// itemRefused adds to a refusal of an attach or detach what writeRefused does not: the contract's sentence where it
// has one, and the command that goes on from there.
func (e *env) itemRefused(c *client.Client, err error, cluster string, head sourceHead) error {
	var u *client.Unknown
	var p *client.Problem
	if errors.As(err, &u) || !errors.As(err, &p) {
		return err
	}
	switch rule, _ := p.Doc["rule"].(string); rule {
	case "":
		// A version that no adoption could take, one of another layer than its name, has no rule.
		if _, ok := p.Doc["revision"].(string); ok {
			return withLines(err, []string{versionsLine(c, head.Id)})
		}
	case "comes-with-profile":
		profile, _ := p.Doc["profile"].(map[string]any)
		id, _ := profile["id"].(string)
		name, _ := profile["name"].(string)
		return withLines(err, []string{
			sf("%s brings it. Attach a newer %s or detach it.", client.Printable(name), client.Printable(name)),
			"(attaching a profile is not built yet) See the profile: " + c.Context.Command("profile show "+client.ShellWord(id))})
	case "list-full":
		return withLines(err, []string{"Undo a change first.", "See what waits: " + c.Context.Command("changes show "+client.ShellWord(cluster))})
	case "revision-not-current":
		if head.Revision != nil {
			return withLines(err, []string{"To attach the version it holds now, run it again without --version: " +
				e.retyped(c, func(cmd *command) { cmd.drop("version") })})
		}
		fallthrough // a removed fragment holds none to run it again for
	case "library-removed", "library-reference":
		return withLines(err, []string{"See the fragment: " + c.Context.Command("fragment show "+client.ShellWord(head.Id))})
	}
	return err
}
