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

// The changes that wait (persistence-api.md §3.7): config set, unset and leave-out write one of a setting, config attach
// and detach one of a fragment (attach.go), changes show lists them with what each machine would get (comparison.go),
// and changes undo takes one away. The words are those of the page Changes of a cluster. Nothing is sent to a machine
// by any of these.

// The API revisions that serve the list with set and undo, and unset with leave-out.
const (
	changesRevision   = 55
	changeActRevision = 58
)

const savesLater = "Nothing is sent to a machine. Saving comes later."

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
	}
	if err := checkPlace(name, place, machine); err != nil {
		return err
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
	where, err := e.writePlace(c, &in, place, machine, cluster, &at)
	if err != nil {
		return err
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
			"Undo it: "+undoLine(c, cluster, b.Id, b.Revision)), nil
	})
	return e.writeRefused(c, err, cluster, act, file, machine.set)
}

// checkPlace refuses flags that name no one place of a write.
func checkPlace(name string, place, machine given) error {
	switch {
	case place.set == machine.set:
		return refusedArgs("%s takes --place or --machine, one of the two", name)
	case machine.set && machine.v == "":
		return refusedArgs("--machine needs a machine's name or its ID")
	case place.set && place.v != "all" && place.v != "controlplane" && place.v != "worker":
		return refusedArgs("--place is all, controlplane or worker, not %s", place.v)
	}
	return nil
}

// writePlace puts the place of a write into in, a machine by its identifier, and says the place in words. A machine
// given by name is looked up; at keeps the first read the write is built from.
func (e *env) writePlace(c *client.Client, in *apitypes.ChangeInput, place, machine given, cluster string, at *epochBind) (string, error) {
	if place.set {
		p := apitypes.ChangeInputPlace(place.v)
		in.Place = &p
		return map[string]string{"all": "all machines", "controlplane": "the control planes", "worker": "the workers"}[place.v], nil
	}
	id := machine.v
	if !isMachineID(id) {
		within, read, err := machineByName(c, machine.v, cluster)
		if err != nil {
			return "", err
		}
		id = within
		if at.epoch == "" {
			*at = read
		}
		e.typed.set("machine", id)
	}
	in.Machine = &id
	return "machine " + machine.v, nil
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
// reads the list for that, and looks up no revision to send by itself. file is --file as given. card is given by a
// card's write and names the card and its note, which takes the place of every command line (cardSaid).
func (e *env) writeRefused(c *client.Client, err error, cluster, act string, file given, atMachine bool, card ...func() (string, string)) error {
	var u *client.Unknown
	var p *client.Problem
	if errors.As(err, &u) || !errors.As(err, &p) {
		return err
	}
	rule, _ := p.Doc["rule"].(string)
	id, _ := p.Doc["change"].(string)
	// again is the command as typed, with --base in place of what was given, or without it.
	again := func(base int) string {
		return e.retyped(c, func(cmd *command) {
			cmd.drop("base")
			if base > 0 {
				cmd.set("base", strconv.Itoa(base))
			}
		})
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
	name, note := "", ""
	if len(card) > 0 && (rule == "stale-base" || rule == "overlaps") {
		name, note = card[0]()
	}
	// offer is a command line with what leads to it, and nothing for a card with a note.
	offer := func(lead, line string) string {
		if note != "" {
			return ""
		}
		return lead + line
	}
	var more []string
	switch rule {
	case "stale-base":
		// The write of a card that names it was refused for what the texts give the card, not for a change that waits.
		if card, _ := p.Doc["card"].(string); card != "" {
			more = []string{sf("Not changed: %s has changed since it was read.", card)}
			if now, ok := p.Doc["now"].(map[string]any); ok {
				more[0] += " It now has: " + client.Printable(cardNowWords(now)) + "."
			}
			more = append(more, offer("To run it again against what the card has now: ", again(0)))
			break
		}
		row, unread := e.waiting(c, cluster, id)
		switch {
		case id == "":
			more = append([]string{"Not changed: nothing waits here now." + offer(" Run it again without --base: ", again(0))}, readAgain()...)
		case unread != nil:
			more = []string{"A change waits here, and it could not be read." + offer(" See what waits: ", c.Context.Command("changes show "+client.ShellWord(cluster)))}
		case row == nil:
			more = append([]string{"Not changed: the change that was there is gone." + offer(" Run it again without --base: ", again(0))}, readAgain()...)
		case isItem(*row):
			more = []string{sf("%s changed this at %s. Read it again.", e.who(row.Author), row.At.Format(time.RFC3339)),
				"It is now: " + client.Printable(changeWords(*row, atMachine, itemHeads(c, *row)...)) + ".",
				"To replace it: " + again(row.Revision)}
		default:
			more = []string{sf("%s changed this at %s: ", e.who(row.Author), row.At.Format(time.RFC3339)) + client.Printable(changeWords(*row, atMachine)) + ".",
				offer("To replace it: ", again(row.Revision))}
			more = append(more, readAgain()...)
		}
	case "overlaps":
		row, unread := e.waiting(c, cluster, id)
		switch {
		case id == "":
		case unread != nil:
			more = []string{"A change that waits is in the way, and it could not be read." + offer(" See what waits: ", c.Context.Command("changes show "+client.ShellWord(cluster)))}
		case row == nil:
			// The server judges the base first, so the command as typed is the one to run.
			more = append([]string{"Not changed: the change that was in the way is gone." + offer(" Run it again: ", e.retyped(c, func(*command) {}))}, readAgain()...)
		case isItem(*row):
			// The row in the way can stand at another place than the one typed, so its place is named.
			where := placeTitle(*row, "")
			if row.Machine != nil {
				names, _ := machineNames(c, cluster) // it only words a message
				where = cmp.Or(names[*row.Machine], *row.Machine)
			}
			words := strconv.Quote(changeWords(*row, row.Machine != nil, itemHeads(c, *row)...))
			more = []string{sf("Undo the change %s (%s) first.", words, client.Printable(where)),
				"To undo it: " + undoLine(c, cluster, row.Id, row.Revision)}
		default:
			more = []string{sf("A change that waits holds this setting or is inside it. Waiting at %s: ", rowWords(*row)) +
				client.Printable(changeWords(*row, atMachine)) + ". Undo it first.",
				offer("To undo it: ", undoLine(c, cluster, row.Id, row.Revision))}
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
	if note != "" { // offer left an empty line where a command stood alone
		more = append(slices.DeleteFunc(more, func(l string) bool { return l == "" }), cardSaid(name, note)...)
	}
	return withLines(err, more)
}

// retyped is the command as typed with edit made to it, as one line.
func (e *env) retyped(c *client.Client, edit func(*command)) string {
	cmd := *e.typed
	cmd.words = append([]word(nil), cmd.words...)
	edit(&cmd)
	line := cmd.args(c.Context.Name)
	if client.Unprintable(line...) {
		return "No command line can be printed: a value holds a control or direction character."
	}
	return client.CommandLine(line)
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

// isItem reports a row that attaches or detaches a fragment or a profile.
func isItem(b apitypes.ChangeBody) bool { return b.Fragment != nil || b.Profile != nil }

// itemHeads are the heads that tell whether a row's fragment is the library's or the cluster's own, read where a row
// names a fragment. They word a row only: a failed read leaves them out.
func itemHeads(c *client.Client, rows ...apitypes.ChangeBody) []sourceHead {
	if !slices.ContainsFunc(rows, func(r apitypes.ChangeBody) bool { return r.Fragment != nil }) {
		return nil
	}
	heads, _, err := readHeads(c, fragmentKind)
	if err != nil {
		return nil
	}
	return heads
}

// itemWords names what a row attaches or detaches, with its version, and which of the two fragments of a name it is
// where heads tell that.
func itemWords(b apitypes.ChangeBody, heads []sourceHead) string {
	switch {
	case b.ItemName == nil && b.Fragment != nil:
		return "a fragment"
	case b.ItemName == nil:
		return "a profile"
	}
	what := "profile " + *b.ItemName
	if b.Fragment != nil {
		what = "fragment " + *b.ItemName
		if i := slices.IndexFunc(heads, func(h sourceHead) bool { return h.Id == *b.Fragment }); i >= 0 {
			what = fragmentWords(heads[i].Cluster == nil, *b.ItemName)
		}
	}
	if b.ItemRevisionNumber != nil {
		what += sf(", version %d", *b.ItemRevisionNumber)
	}
	return what
}

// changeWords is what happens to the setting, on one line, as the page Changes says it. A row of a fragment or profile
// names it, with heads from itemHeads.
func changeWords(b apitypes.ChangeBody, atMachine bool, heads ...sourceHead) string {
	switch b.Act {
	case "set":
		if b.Card != nil && b.Addresses != nil && b.Dhcp != nil {
			return "Set to " + strings.Join(cardSets(b), ", ")
		}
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
		return "Attaches " + itemWords(b, heads)
	case "detach":
		return "Detaches " + itemWords(b, heads)
	}
	return string(b.Act)
}

// cardSets is what a card's row sets, each address by itself: a long list is no reason to cut it.
func cardSets(b apitypes.ChangeBody) []string {
	sets := slices.Clone(listed(b.Addresses))
	if len(sets) == 0 {
		sets = []string{"no fixed address"}
	}
	for _, g := range listed(b.Gateways) {
		sets = append(sets, "gateway "+g)
	}
	if *b.Dhcp {
		return append(sets, "DHCP on")
	}
	return append(sets, "DHCP off")
}

// rowSetting names what a row changes: a setting of a document, or a network card, which types no one setting. A row
// of a fragment or profile changes it whole, and its words name it.
func rowSetting(b apitypes.ChangeBody) (document, setting string) {
	switch {
	case b.Card != nil:
		return "Network card", *b.Card
	case isItem(b):
		return "-", "-"
	}
	return configDocument(deref(b.Document)), orDash(deref(b.Pointer))
}

// rowWords is what a row changes on one line; rows of one place are listed in its order.
func rowWords(b apitypes.ChangeBody) string {
	switch {
	case b.Card != nil:
		return "Network card " + *b.Card
	case isItem(b):
		return deref(b.ItemName)
	}
	return settingWords(deref(b.Document), deref(b.Pointer))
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

// changesTable prints the changes that wait, the wider places first.
func (e *env) changesTable(c *client.Client, cluster string, rows []apitypes.ChangeBody, names map[string]string, heads []sourceHead) error {
	if len(rows) == 0 {
		return tf(e.out, "No change waits in this cluster.\nWhat you change in a draft is not listed here.\n")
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
			strings.Compare(rowWords(a), rowWords(b)))
	})
	authors := make([]string, len(rows))
	for i, r := range rows {
		authors[i] = r.Author
	}
	e.preload(c, authors...)
	w, flush := e.newTable()
	fmt.Fprintln(w, "CHANGE\tREVISION\tPLACE\tDOCUMENT\tSETTING\tWHAT\tWHO\tWHEN")
	for _, r := range rows {
		document, setting := rowSetting(r)
		tf(w, "%s\t%d\t%s\t%s\t%s\t%s\t%s\t%s\n", r.Id, r.Revision, placeTitle(r, name(r.Machine)),
			document, setting, changeWords(r, r.Machine != nil, heads...), e.who(r.Author), r.At.Format(time.RFC3339))
	}
	if err := flush(); err != nil {
		return err
	}
	return tf(e.out, "%s\nWhat you change in a draft is not listed here.\nTo undo one: %s\n", savesLater,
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
			sf("It is now: %s.", changeWords(*row, row.Machine != nil, itemHeads(c, *row)...)),
			"To undo it as it is now: " + undoLine(c, cluster, row.Id, row.Revision)})
	}
	return err
}

func machineList(c *client.Client, cluster string) ([]apitypes.MachineBody, error) {
	raw, err := c.List("/machines?" + url.Values{"cluster": {cluster}, "limit": {"500"}}.Encode())
	if err != nil {
		return nil, err
	}
	return decode[apitypes.MachineBody](c, raw...)
}

// machineNames are the names of the cluster's machines, by identifier.
func machineNames(c *client.Client, cluster string) (map[string]string, error) {
	machines, err := machineList(c, cluster)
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
	heads := itemHeads(c, b)
	if b.Machine == nil {
		return rowLabel(b, "", heads...)
	}
	names, _ := machineNames(c, cluster) // it only words a message
	return rowLabel(b, cmp.Or(names[*b.Machine], *b.Machine), heads...)
}

// rowLabel names a row: its setting, then its place. machine is what a row at a machine calls it.
func rowLabel(b apitypes.ChangeBody, machine string, heads ...sourceHead) string {
	what := rowWords(b)
	if b.Pointer == nil && b.Card == nil {
		what = "the change " + strconv.Quote(changeWords(b, b.Machine != nil, heads...))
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
