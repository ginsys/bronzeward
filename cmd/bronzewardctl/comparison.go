package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// changes show (ginsys/bronzeward#1731) is the page Changes of a cluster in a terminal: the changes that wait, then one
// line for each machine of what it would get, and with --machine each setting of that machine. The server decides who
// wins, what changes and why something cannot be compared or saved (persistence-api.md §3.7 "The comparison"); this only
// says it, with the page's sentences, and judges whether an answer is of the same changes as the list printed above it.

// comparisonRevision is the API revision that compares a machine.
const comparisonRevision = 62

const (
	movedWords   = "The changes that wait moved since this list was read."
	noRoleWords  = "This machine's role is not recorded: changes at Control planes and Workers do not reach it."
	notCompared  = "This server serves API revision %d; comparing needs revision %d."
	todayWords   = "“Today” is what the published texts give. A machine can still run an older release. Changes made on the machine outside Bronzeward are not in this."
	withheldSays = "You may not read this machine's own settings, so it is not compared for you."
	// How the server ends its message for a change that does not fit where it gives no reason of its own.
	noReason = ": this change does not fit what the cluster holds now."
)

var errMoved = errors.New("the changes that wait moved since this list was read; run the command again")

func (e *env) changesShow(args []string) error {
	var machine given
	pos, err := e.parse("changes show", args, 1, func(fs *flag.FlagSet) { fs.Var(&machine, "machine", "") })
	if err != nil {
		return err
	}
	if machine.set && machine.v == "" {
		return usageError{errors.New("--machine needs a machine's name or its ID; nothing was sent")}
	}
	return e.session(func(c *client.Client, _ *client.Response, srv *apitypes.ServerBody) error {
		need := changesRevision
		if machine.set {
			need = comparisonRevision
		}
		if srv.ApiRevision < need {
			return usageError{fmt.Errorf("the server serves API revision %d; this needs revision %d or later; nothing was sent", srv.ApiRevision, need)}
		}
		cl, _, err := clusterByRef(c, pos[0])
		if err != nil {
			return err
		}
		one := ""
		if machine.set {
			within := cl.Id
			if isMachineID(machine.v) {
				within = ""
			}
			if one, _, err = machineByName(c, machine.v, within); err != nil {
				return err
			}
		}
		rows, items, err := readChanges(c, cl.Id)
		if err != nil {
			return err
		}
		compares := srv.ApiRevision >= comparisonRevision
		var machines []apitypes.MachineBody
		var unread error // the list of changes stands where the machines cannot be read
		if (len(rows) > 0 || one != "") && (compares || e.output == "table") {
			machines, unread = machineList(c, cl.Id)
		}
		if errors.As(unread, new(*client.Interrupted)) || unread != nil && compares && e.output != "table" {
			return unread
		}
		show := changesView{e: e, c: c, cluster: cl.Id, rows: rows, names: map[string]string{}}
		if e.output == "table" {
			show.heads = itemHeads(c, rows...)
		}
		for _, m := range machines {
			show.names[m.Id] = m.Id
			if m.Name != nil && *m.Name != "" {
				show.names[m.Id] = *m.Name
			}
		}
		reach := asked(rows, machines)
		if one != "" {
			reach = []string{one}
		}
		slices.SortStableFunc(reach, func(a, b string) int { return strings.Compare(show.name(a), show.name(b)) })
		if e.output != "table" {
			return show.structured(items, reach, one != "", srv.ApiRevision)
		}
		if unread != nil && compares {
			if err := e.changesTable(c, cl.Id, rows, show.names, show.heads); err != nil {
				return err
			}
			if err := tf(e.out, "\nThe machines could not be read, so none is compared.\n"); err != nil {
				return err
			}
			return unread
		}
		return show.table(reach, one != "", srv.ApiRevision)
	})
}

type changesView struct {
	e       *env
	c       *client.Client
	cluster string
	rows    []apitypes.ChangeBody
	names   map[string]string // by machine
	heads   []sourceHead      // that word the rows of fragments
}

func (v changesView) name(machine string) string { return cmp.Or(v.names[machine], machine) }

// asked are the machines that are compared: every one where a change stands at a wider place, and every one that a
// change names, also where the list of machines does not hold it. A machine's role is not judged here: the server does
// that.
func asked(rows []apitypes.ChangeBody, machines []apitypes.MachineBody) []string {
	var out []string
	if slices.ContainsFunc(rows, func(r apitypes.ChangeBody) bool { return r.Machine == nil }) {
		for _, m := range machines {
			out = append(out, m.Id)
		}
	}
	for _, r := range rows {
		if r.Machine != nil && !slices.Contains(out, *r.Machine) {
			out = append(out, *r.Machine)
		}
	}
	return out
}

// refusedOne reports the server's refusal of one read: it says nothing of the next.
func refusedOne(err error) bool {
	var p *client.Problem
	return errors.As(err, &p) && p.Status < http.StatusInternalServerError && p.Status != http.StatusUnauthorized
}

// compare reads one machine. An answer of other changes than the list holds is errMoved; raw is the answer wherever
// one came.
func (v changesView) compare(machine string) (a apitypes.Comparison, raw []byte, err error) {
	path := "/clusters/" + url.PathEscape(v.cluster) + "/changes/comparison?" + url.Values{"machine": {machine}}.Encode()
	r, err := v.c.Get(path)
	if err != nil {
		return a, nil, err
	}
	if err := json.Unmarshal(r.Body, &a); err != nil {
		return a, r.Body, ef("%s: GET /api/v1%s cannot be read: %w", v.c.Context.Where(), path, err)
	}
	if outdated(a, v.rows) {
		return a, r.Body, errMoved
	}
	return a, r.Body, nil
}

// outdated reports an answer of other changes than the list holds. The answer lists the changes of All machines, of the
// machine, and of its role; where it records no role, of both roles.
func outdated(a apitypes.Comparison, rows []apitypes.ChangeBody) bool {
	said := map[string]int{}
	for _, x := range a.Changes {
		said[x.Id] = x.Revision
	}
	mine := 0
	for _, r := range rows {
		if r.Machine != nil && *r.Machine != a.Machine.Id ||
			r.Machine == nil && r.Place != "all" && a.Machine.Role != nil && string(r.Place) != *a.Machine.Role {
			continue
		}
		if n, ok := said[r.Id]; !ok || n != r.Revision {
			return true
		}
		mine++
	}
	return mine != len(said)
}

// structured prints what the server answered, unchanged: with --machine that answer, else the rows and each machine's
// answer. It prints nothing where a read failed or an answer is of other changes. Where the server does not compare,
// there is no "machines", and standard error says so.
func (v changesView) structured(items []json.RawMessage, reach []string, one bool, revision int) error {
	whole := map[string]any{"changes": append([]json.RawMessage{}, items...)}
	if revision < comparisonRevision {
		fmt.Fprintf(v.e.err, notCompared+"\n", revision, comparisonRevision)
		return v.e.printComposite(whole)
	}
	answers := []json.RawMessage{}
	for _, m := range reach {
		_, raw, err := v.compare(m)
		if err != nil {
			return err
		}
		if one {
			return v.e.emit(raw, nil)
		}
		answers = append(answers, raw)
	}
	whole["machines"] = answers
	return v.e.printComposite(whole)
}

func (v changesView) table(reach []string, one bool, revision int) error {
	out := v.e.out
	if err := v.e.changesTable(v.c, v.cluster, v.rows, v.names, v.heads); err != nil {
		return err
	}
	if revision < comparisonRevision {
		return tf(out, "\n"+notCompared+"\n", revision, comparisonRevision)
	}
	if len(reach) == 0 {
		return nil
	}
	if err := tf(out, "\nWhat each machine would get\n%s\n", todayWords); err != nil {
		return err
	}
	var failed, moved error
	for i, m := range reach {
		a, raw, err := v.compare(m)
		var line string
		switch {
		case errors.Is(err, errMoved):
			line, moved = movedWords, errMoved
		case errors.As(err, new(*client.Interrupted)):
			return err
		case err != nil:
			line, failed = "Could not be read.", cmp.Or(failed, err)
		default:
			line = comparisonLine(a)
		}
		if err := tf(out, "%s: %s\n", v.name(m), line); err != nil {
			return err
		}
		if one && err == nil {
			if err := v.detail(a); err != nil {
				return err
			}
		}
		// Where the failure is not about this one machine, the next read would fail the same way.
		if rest := len(reach) - i - 1; rest > 0 && err != nil && raw == nil && !refusedOne(err) {
			left := sf("%d more machines were not read", rest)
			if rest == 1 {
				left = "1 more machine was not read"
			}
			if err := tf(out, "%s.\n", left); err != nil {
				return err
			}
			break
		}
	}
	if !one && !slices.ContainsFunc(v.rows, func(r apitypes.ChangeBody) bool { return r.Machine == nil }) {
		if err := tf(out, "Only the machines that a change above names are shown.\n"); err != nil {
			return err
		}
	}
	return errors.Join(failed, moved)
}

// comparisonLine is the one line of a machine, with the number of its warnings.
func comparisonLine(a apitypes.Comparison) string {
	switch n := len(listed(a.Warnings)); n {
	case 0:
		return changesLine(a)
	case 1:
		return strings.TrimSuffix(changesLine(a), ".") + ". 1 warning."
	default:
		return strings.TrimSuffix(changesLine(a), ".") + fmt.Sprintf(". %d warnings.", n)
	}
}

// changesLine says what the changes do to a machine. It reads "Nothing changes" only where the answer compared and
// found no difference.
func changesLine(a apitypes.Comparison) string {
	const noneReaches, noRole = "No waiting change reaches it.", "Its role is not recorded"
	withheld := a.Withheld != nil && *a.Withheld
	unread := ""
	if !withheld && (a.Compared == nil || !*a.Compared) {
		why := "the server gives no reason"
		var side apitypes.ComparisonUnreadable
		if a.Unreadable != nil {
			side = *a.Unreadable
		}
		if a.Reason != nil {
			why = comparisonReason(string(*a.Reason), side == "changes")
		}
		if side == "changes" {
			why = "with the waiting changes, " + why
		}
		unread = "Not compared: " + why
	}
	cannot := ""
	if b := listed(a.Blocked); len(b) > 0 {
		cannot = "Cannot be saved: " + blockedWords(b[0].Kind)
	} else if len(listed(a.Refused)) > 0 {
		cannot = "Cannot be saved: a publication would refuse a fragment or profile"
	}
	reached, whole := false, true
	for _, c := range a.Changes {
		reached, whole = reached || c.Reaches, whole && c.Reaches
	}
	join := func(parts ...string) string {
		return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), ". ")
	}
	if !reached {
		unrecorded := ""
		if a.Machine.Role == nil || *a.Machine.Role == "" {
			unrecorded = noRole
		}
		return strings.TrimRight(noneReaches+" "+join(unrecorded, unread, cannot), " ")
	}
	if withheld {
		return "Not compared for you"
	}
	// Nothing is composed at a setting that the place rules refuse: the server says it changed, and no value is known.
	changed := 0
	for _, s := range a.Settings {
		if s.Changed != nil && *s.Changed && (s.Would == nil || s.Would.DecidedBy != "undecided") {
			changed++
		}
	}
	count := ""
	if changed == 1 {
		count = "1 setting changes"
	} else if changed > 1 {
		count = fmt.Sprintf("%d settings change", changed)
	}
	said := join(count, unread, cannot)
	if said == "" && whole {
		said = "Nothing changes"
	} else if said == "" {
		said = "The changes that reach it change nothing"
	}
	if !whole {
		said += ". " + noRole
	}
	return said
}

func comparisonReason(reason string, withChanges bool) string {
	switch {
	case reason == "differs" && withChanges:
		return "the texts put together do not give the values they say"
	case reason == "too-large":
		return "the texts are too large to compare: undo some of the waiting changes"
	case reason == "todays-order":
		return "the order of the texts today, not their place, decides a setting that a change touches"
	}
	return unreadWords(&reason)
}

func blockedWords(kind apitypes.ComparisonBlockedKind) string {
	switch kind {
	case "does-not-fit":
		return "a change does not fit what the cluster holds now"
	case "place":
		return "the rules of places do not allow it"
	}
	return string(kind)
}

// detail is what the page says of a machine that stands open.
func (v changesView) detail(a apitypes.Comparison) error {
	var t configTable
	role := deref(a.Machine.Role)
	releaseSaid(&t, a.Release)
	if a.Machine.Role == nil {
		for _, c := range a.Changes {
			if !c.Reaches {
				t.say("%s", noRoleWords)
				break
			}
		}
	}
	if a.Withheld != nil && *a.Withheld {
		t.say("%s", withheldSays)
	}
	for _, w := range listed(a.Warnings) {
		t.say("Warning: %s", w.Message)
	}
	row := func(id string) *apitypes.ChangeBody {
		if i := slices.IndexFunc(v.rows, func(r apitypes.ChangeBody) bool { return r.Id == id }); i >= 0 {
			return &v.rows[i]
		}
		return nil
	}
	for _, b := range listed(a.Blocked) {
		var named *apitypes.ChangeBody
		if b.Change != nil {
			named = row(*b.Change)
		}
		var at []string
		for _, s := range listed(b.Settings) {
			at = append(at, settingWords(s.Document, s.Pointer))
		}
		if b.Kind == "does-not-fit" && named != nil {
			label := rowLabel(*named, v.name(deref(named.Machine)), v.heads...)
			t.say("Cannot be saved: %s: %s.", blockedWords(b.Kind), label)
			if !strings.HasSuffix(b.Message, noReason) {
				t.say("%s", b.Message)
			}
		} else {
			said := sf("Cannot be saved: %s. %s", blockedWords(b.Kind), b.Message)
			if len(at) > 0 {
				said += sf(" At: %s.", strings.Join(at, ", "))
			}
			t.lines = append(t.lines, said)
		}
		if named != nil {
			t.lines = append(t.lines, "To undo it: "+undoLine(v.c, v.cluster, named.Id, named.Revision))
		}
	}
	refusedLines(&t, each(listed(a.Refused), func(f apitypes.ConfigurationFault) refusedPart {
		return refusedPart{string(f.Cause), f.Fragment, f.Layer, f.Profile, f.Revision, f.Sources, ""}
	}))
	// Each place of the changes that touch a setting, once.
	touches := func(ids []string) {
		var said []string
		for _, id := range ids {
			if r := row(id); r != nil {
				where := "for this machine"
				if r.Machine == nil {
					where = "at " + placeTitle(*r, "")
				}
				if !slices.Contains(said, where) {
					said = append(said, where)
					t.say("  A change %s touches it.", where)
				}
			}
		}
	}
	// Where the stored texts cannot be read, the server can still say what the machine would get, with none
	// of it set beside today: what no change touches is counted.
	gets := slices.ContainsFunc(a.Settings, func(s apitypes.ComparisonSetting) bool {
		return s.Changed == nil && s.Stored == nil && s.Would != nil
	})
	if gets {
		t.say("Bronzeward cannot show what changes on this machine, because it cannot compare it with today. This is what the machine gets with the changes:")
	}
	cut, others := false, 0
	for _, s := range a.Settings {
		changed := s.Changed != nil && *s.Changed
		if !changed && len(s.Changes) == 0 {
			others++
			continue
		}
		cut = true
		t.say("%s", settingWords(s.Document, s.Pointer))
		side := func(label string, x *apitypes.ComparisonValue) { sideBlock(&t, label, x, s, role) }
		stays := s.Changed != nil && !changed && s.Would != nil && s.Stored != nil && sameValue(*s.Stored, *s.Would)
		moves := s.Changed != nil && !changed && !stays
		switch {
		case changed:
			side("Today", s.Stored)
			side("With the changes", s.Would)
		case stays:
			side("Stays", s.Would)
		case s.Changed == nil && s.Stored != nil:
			side("Today", s.Stored)
		case s.Changed == nil && s.Would != nil:
			side("", s.Would)
		// A block can have settings without a value of its own: it is not said to hold nothing.
		case gets && !slices.ContainsFunc(a.Settings, func(x apitypes.ComparisonSetting) bool {
			return x.Would != nil && x.Document == s.Document && strings.HasPrefix(x.Pointer, s.Pointer+"/")
		}):
			t.say("  Nothing is written here.")
		case moves:
			if s.Stored != nil {
				side("Today", s.Stored)
			}
			if s.Would != nil {
				side("With the changes", s.Would)
			} else if s.Stored != nil {
				gone := "written here"
				if s.Stored.Deleted != nil && *s.Stored.Deleted {
					gone = "left out"
				}
				t.say("  With the changes: no longer %s", gone)
			}
		}
		if keepsOwn(s) {
			t.say("  This machine keeps its own.")
		}
		unnamed := s.Would != nil && s.Would.DecidedBy == "undecided" && !slices.ContainsFunc(listed(a.Blocked), func(b comparisonBlocked) bool {
			return b.Change != nil && slices.ContainsFunc(listed(b.Settings), func(x comparisonSettingKey) bool { return x.Document == s.Document && x.Pointer == s.Pointer })
		})
		if s.Changed == nil || unnamed || moves && s.Would == nil && s.Stored == nil {
			touches(s.Changes)
		}
	}
	switch {
	case gets && others == 1:
		t.say("The other setting: the same command with -o yaml.")
	case gets && others > 1:
		t.say("The other %d settings: the same command with -o yaml.", others)
	}
	if cut {
		t.say("A long value is cut (...). The whole answer: the same command with -o yaml.")
	}
	_, err := io.WriteString(v.e.out, strings.Join(t.lines, "\n")+"\n")
	return err
}

// The element types of the answer's blocked list, which the generated types leave unnamed.
type (
	comparisonSettingKey = struct {
		Document string `json:"document"`
		Pointer  string `json:"pointer"`
	}
	comparisonBlocked = struct {
		Change   *string                        `json:"change,omitempty"`
		Kind     apitypes.ComparisonBlockedKind `json:"kind"`
		Message  string                         `json:"message"`
		Settings *[]comparisonSettingKey        `json:"settings,omitempty"`
	}
)

func configSide(x apitypes.ComparisonSide) apitypes.ConfigurationSide {
	return apitypes.ConfigurationSide{Document: x.Document, Pointer: x.Pointer, Fragment: x.Fragment, Profile: x.Profile, Own: x.Own,
		Place: apitypes.ConfigurationSidePlace(x.Place), Value: x.Value, Deleted: x.Deleted, Secret: x.Secret}
}

// sourceWords names the text of a side, a change that waits by its place.
func sourceWords(x apitypes.ComparisonSide, s apitypes.ComparisonSetting, role string) string {
	if x.Waiting == nil || !*x.Waiting {
		return whoWords(configSide(x), s.Document, s.Pointer, role)
	}
	who := "a change that waits for this machine"
	if x.Place != "machine" {
		place := apitypes.ChangeBodyPlace("all")
		if x.Place != "all" { // a role's text: the machine's own role
			place = apitypes.ChangeBodyPlace(role)
		}
		who = "a change that waits at " + placeTitle(apitypes.ChangeBody{Place: place}, "")
	}
	if x.Document != s.Document || x.Pointer != s.Pointer {
		who += " at " + settingWords(x.Document, x.Pointer)
	}
	return who
}

func sideValue(x apitypes.ComparisonSide) string { return short(valueOf(x.Value, x.Deleted, x.Secret)) }

// sideBlock is one side of a setting: its value and the text that gives it, with what that text beats.
func sideBlock(t *configTable, label string, x *apitypes.ComparisonValue, s apitypes.ComparisonSetting, role string) {
	if x == nil {
		t.say("  %s: not set", label)
		return
	}
	value := "not decided here"
	if x.DecidedBy != "undecided" {
		value = short(valueOf(x.Value, x.Deleted, x.Secret))
	}
	line := sf("  %s: %s", label, value)
	if label == "" { // the only side there is
		line = "  " + value
	}
	if x.From != nil {
		from := sourceWords(*x.From, s, role)
		for _, o := range listed(x.Same) {
			from += "; the same in " + sourceWords(o, s, role)
		}
		line += sf(" (%s)", from)
	}
	t.lines = append(t.lines, line)
	for _, b := range listed(x.Beats) {
		t.say("    beats %s of %s", sideValue(b), sourceWords(b, s, role))
	}
	switch x.DecidedBy {
	case "order":
		t.say("    Decided by the order in which the texts are put together today, not by their place.")
	case "together":
		t.say("    Put together by Talos, so no single text is named as the one that gives it.")
	case "undecided":
		t.say("    Not decided here. Texts that speak of it:")
	}
	for _, o := range listed(x.Sides) {
		t.say("    %s: %s", sourceWords(o, s, role), sideValue(o))
	}
}

// sameValue reports that both sides read the same and the same text gives them. Nothing, a delete and an empty list or
// block are the same to the server, so only then does a setting "stay".
func sameValue(a, b apitypes.ComparisonValue) bool {
	gives := func(v apitypes.ComparisonValue) string {
		raw, _ := json.Marshal(v.From)
		return string(raw)
	}
	eq := func(x, y *bool) bool { return x == nil && y == nil || x != nil && y != nil && *x == *y }
	return eq(a.Deleted, b.Deleted) && (a.Value == nil) == (b.Value == nil) && deref(a.Value) == deref(b.Value) && gives(a) == gives(b)
}

// keepsOwn reports a machine's own setting that stays while a waiting change at a wider place says otherwise. Own also
// marks what the roles and All machines typed: only a text at the machine's own place is its own.
func keepsOwn(s apitypes.ComparisonSetting) bool {
	if s.Changed == nil || *s.Changed || s.Would == nil || s.Would.From == nil {
		return false
	}
	from := s.Would.From
	return from.Place == "machine" && from.Own && (from.Waiting == nil || !*from.Waiting) &&
		slices.ContainsFunc(listed(s.Would.Beats), func(b apitypes.ComparisonSide) bool { return b.Waiting != nil && *b.Waiting })
}
