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

// config attach and config detach (ginsys/bronzeward#1731) write a change that waits for a whole fragment or, with
// --profile, a whole profile (persistence-api.md §3.7). A person types a name; the server takes identifiers. This turns
// the one into the other, refuses where the name means two of them, and says what the server answered. The server
// decides what may be attached and what goes.

// attachRevision is the API revision that attaches and detaches a fragment, attachProfileRevision a profile.
const (
	attachRevision        = 65
	attachProfileRevision = 69
)

// namedLimit is how many fragments of a profile a line names.
const namedLimit = 10

func (e *env) configItem(act string, args []string) (err error) {
	name := "config " + act
	var place, machine, base, from, version, profile given
	var rf repeatFlags
	pos, err := e.parse(name, args, anyArgs, func(fs *flag.FlagSet) {
		fs.Var(&place, "place", "")
		fs.Var(&machine, "machine", "")
		fs.Var(&from, "from", "")
		fs.Var(&base, "base", "")
		fs.Var(&profile, "profile", "")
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
	kind, needs, words := fragmentKind, attachRevision, 2
	if profile.set {
		kind, needs, words = profileKind, attachProfileRevision, 1
	}
	if len(pos) != words {
		return refusedArgs("%s takes a cluster and a fragment, or a cluster and --profile, got %d argument(s)", name, len(pos))
	}
	if err := checkPlace(name, place, machine); err != nil {
		return err
	}
	ref, item := pos[0], profile.v
	if !profile.set {
		item = pos[1]
	}
	in := apitypes.ChangeInput{Act: apitypes.ChangeInputAct(act)}
	if base.set {
		n, err := revisionNumber(base.v)
		if err != nil {
			return refusedArgs("--base is the revision that changes show prints for the waiting change")
		}
		in.BaseRevision = &n
	}
	number := 0 // the version that --version names, 0 for the one the head holds
	if version.set {
		if number, err = revisionNumber(version.v); err != nil {
			return refusedArgs("--version is the number of a version of the %s", kind.name)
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
	// A repeat is the request that was sent: the name may mean another head now, and the head another version.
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
		if srv.ApiRevision < needs {
			return refusedArgs("the server serves API revision %d; %sing a %s needs revision %d or later", srv.ApiRevision, act, kind.name, needs)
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
		NeedsRevision: needs, Check: "changes show " + client.ShellWord(cluster)}
	if at.epoch != "" {
		w.ReadsAt(at.epoch, at.moves)
	}
	var head sourceHead
	prep := func(c *client.Client) (err error) {
		var heads []sourceHead
		if at.epoch == "" {
			heads, err = boundHeads(c, w, kind)
		} else {
			heads, _, err = readHeads(c, kind)
		}
		if err != nil {
			return err
		}
		if head, err = headByName(c, kind, heads, act, cluster, item, from.v, number > 0); err != nil {
			return err
		}
		if kind == profileKind {
			in.Profile = &head.Id
		} else {
			in.Fragment = &head.Id
		}
		e.typed.set("from", map[bool]string{true: "library", false: "cluster"}[head.Cluster == nil])
		if act == "attach" {
			revision, n := deref(head.Revision), head.RevisionNumber
			if number > 0 {
				if revision, err = versionOf(c, kind, head, number); err != nil {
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
		what := kindWords(kind, head.Cluster == nil, head.Name)
		from := "each of these machines"
		if machine.set {
			from = "this machine"
		}
		var lines []string
		if act == "attach" {
			if b.ItemRevisionNumber != nil {
				what += sf(", version %d,", *b.ItemRevisionNumber)
			}
			lines = []string{sf("Attaches %s at %s.", what, where)}
			if kind == profileKind && e.output == "table" { // -o json and yaml print the answer alone: read nothing
				lines = append(lines, brings(c, deref(in.Revision))...)
			}
			lines = append(lines, sf("Every other version of %s goes from %s, wherever it stood.", head.Name, from))
		} else {
			goes := sf("It goes from %s, wherever it stood.", from)
			if kind == profileKind {
				goes = sf("It goes from %s, wherever it stood, with the fragments that only it brings.", from)
			}
			lines = []string{sf("Detaches %s at %s.", what, where), goes}
		}
		one := "<machine>"
		if machine.set {
			one = client.ShellWord(machine.v)
		}
		lines = append(lines, "It waits; no machine gets it yet.", "Undo it: "+undoLine(c, cluster, b.Id, b.Revision))
		compare := c.Context.Command("changes show " + client.ShellWord(cluster) + " --machine " + one)
		// Where fragments go, the command says in general what can stay: the comparison of one machine says exactly what.
		stays := "A fragment that is also attached by itself, or that another profile brings, stays."
		if kind == fragmentKind {
			if act == "attach" {
				return append(lines, "See what one machine would get: "+compare), nil
			}
			stays = "A version that a profile brings stays."
		}
		return append(lines, stays, "What one machine would get: "+compare), nil
	})
	err = e.writeRefused(c, err, cluster, act, given{}, machine.set)
	return e.itemRefused(c, err, cluster, kind, head, in)
}

// brings says which fragments a profile version pins, the first ten by name. A read that fails takes the names, never
// the write.
func brings(c *client.Client, revision string) []string {
	show := c.Context.Command("profile show " + client.ShellWord(revision))
	unread := []string{"What it brings: " + show}
	var p apitypes.ProfileRevisionBody
	if getInto(c, "/profile-revisions/"+url.PathEscape(revision), &p) != nil {
		return unread
	}
	var names []string
	for _, id := range p.Fragments[:min(len(p.Fragments), namedLimit)] {
		var f apitypes.FragmentRevisionBody
		if getInto(c, "/fragment-revisions/"+url.PathEscape(id), &f) != nil {
			return unread
		}
		names = append(names, sf("%s version %d", client.Printable(f.Name), f.Number))
	}
	more := len(p.Fragments) - len(names)
	if more > 0 {
		names = append(names, sf("%d more", more))
	}
	lines := []string{sf("It brings %s.", joined(names))}
	if more > 0 {
		lines = append(lines, "All of them: "+show)
	}
	return lines
}

func getInto(c *client.Client, path string, into any) error {
	r, err := c.Get(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(r.Body, into)
}

// refusedArgs is a command refused before it wrote anything: exit 2.
func refusedArgs(format string, args ...any) error {
	return usageError{ef(format+"; nothing was sent", args...)}
}

// kindWords names a fragment or profile by which of the two owners' it is.
func kindWords(k sharedKind, library bool, name string) string {
	if library {
		return "library " + k.name + " " + name
	}
	return "this cluster's " + k.name + " " + name
}

func fragmentWords(library bool, name string) string {
	return kindWords(fragmentKind, library, name)
}

// headByName is the fragment or profile that name and --from mean in the cluster: its own, or the library's. A detach
// takes a removed one too, whose stored versions can still stand on machines.
func headByName(c *client.Client, k sharedKind, heads []sourceHead, act, cluster, name, from string, versioned bool) (sourceHead, error) {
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
			return sourceHead{}, refusedArgs("the library has no %s named %s", k.name, name)
		case "cluster":
			return sourceHead{}, refusedArgs("this cluster has no %s of its own named %s", k.name, name)
		}
		return sourceHead{}, withLines(refusedArgs("no %s named %s in this cluster or in the library", k.name, name),
			[]string{"The library's: " + c.Context.Command(k.name+" list")})
	}
	// A removed head still holds its name, so it counts here: the other of the two is not taken in silence.
	if len(found) > 1 {
		return sourceHead{}, refusedArgs("This cluster and the library both have a %s named %s. Add --from cluster or --from library", k.name, name)
	}
	// With a version named the server says whether it can be attached: a repeat of a write asks for one that may have
	// been removed since.
	h := found[0]
	if act == "attach" && !versioned && h.Revision == nil {
		return sourceHead{}, withLines(refusedArgs("%s was removed and holds no version to attach", kindWords(k, h.Cluster == nil, name)),
			[]string{versionsLine(c, k, h.Id)})
	}
	return h, nil
}

// versionsLine is the command that lists a head's versions.
func versionsLine(c *client.Client, k sharedKind, head string) string {
	return "Its versions: " + c.Context.Command(k.name+" history "+client.ShellWord(head))
}

// versionOf is the revision of the head that has the number, from every page of its revisions.
func versionOf(c *client.Client, k sharedKind, head sourceHead, number int) (string, error) {
	items, err := c.List("/" + k.plural + "/" + url.PathEscape(head.Id) + "/revisions?limit=500")
	if err != nil {
		return "", err
	}
	revisions, err := decode[struct {
		Id     string
		Number int
	}](c, items...)
	if err != nil {
		return "", err
	}
	for _, r := range revisions {
		if r.Number == number {
			return r.Id, nil
		}
	}
	return "", withLines(refusedArgs("%s has no version %d", kindWords(k, head.Cluster == nil, head.Name), number),
		[]string{versionsLine(c, k, head.Id)})
}

// itemRefused adds to a refusal of an attach or detach what writeRefused does not: the contract's sentence where it
// has one, and the command that goes on from there.
func (e *env) itemRefused(c *client.Client, err error, cluster string, k sharedKind, head sourceHead, in apitypes.ChangeInput) error {
	var u *client.Unknown
	var p *client.Problem
	if errors.As(err, &u) || !errors.As(err, &p) {
		return err
	}
	switch rule, _ := p.Doc["rule"].(string); rule {
	case "":
		// A version that no adoption could take, one of another layer than its name, has no rule.
		if _, ok := p.Doc["revision"].(string); ok {
			return withLines(err, []string{versionsLine(c, k, head.Id)})
		}
	case "comes-with-profile":
		return withLines(err, broughtBy(c, p, cluster, in))
	case "list-full":
		return withLines(err, []string{"Undo a change first.", "See what waits: " + c.Context.Command("changes show "+client.ShellWord(cluster))})
	case "revision-not-current":
		// Of the cluster's own profile the server refuses the current version too, where what it pins moved on.
		if head.Revision != nil && (k == fragmentKind || deref(in.Revision) != *head.Revision) {
			return withLines(err, []string{"To attach the version it holds now, run it again without --version: " +
				e.retyped(c, func(cmd *command) { cmd.drop("version") })})
		}
		fallthrough // a removed head holds none to run it again for
	case "library-removed", "library-reference":
		return withLines(err, []string{"See the " + k.name + ": " + c.Context.Command(k.name+" show "+client.ShellWord(head.Id))})
	}
	return err
}

// broughtBy is what goes on from a fragment that a profile brings: attach the profile anew, or detach it.
func broughtBy(c *client.Client, p *client.Problem, cluster string, in apitypes.ChangeInput) []string {
	profile, _ := p.Doc["profile"].(map[string]any)
	id, _ := profile["id"].(string)
	name, _ := profile["name"].(string)
	shown := client.Printable(name)
	lines := []string{sf("%s brings it. Attach a newer %s or detach it.", shown, shown)}
	// A server before attachProfileRevision takes no write of a profile.
	if _, srv, err := c.Server(); err != nil || srv.ApiRevision < attachProfileRevision {
		return append(lines, "See the profile: "+c.Context.Command("profile show "+client.ShellWord(id)))
	}
	at := ""
	switch {
	case in.Machine != nil:
		at = " --machine " + client.ShellWord(*in.Machine)
	case in.Place != nil:
		at = " --place " + string(*in.Place)
	}
	// Which of the two owners' it is narrows the name; a list that cannot be read leaves it to the command to ask.
	owner, removed := "", false
	if heads, _, err := readHeads(c, profileKind); err == nil {
		for _, h := range heads {
			if h.Id == id {
				owner, removed = " --from "+map[bool]string{true: "library", false: "cluster"}[h.Cluster == nil], h.Revision == nil
			}
		}
	}
	tail := " " + client.ShellWord(cluster) + " --profile " + client.ShellWord(name) + owner + at
	// A removed profile holds no version to attach, and the version that another holds can still bring the other one.
	if !removed {
		lines = append(lines, "Where the version it holds now brings no other one, attach that: "+c.Context.Command("config attach"+tail))
	}
	return append(lines, "Detach it: "+c.Context.Command("config detach"+tail))
}
