package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// config show (operator-experience.md §5.12) prints what one machine gets, or what stands at one place of a
// cluster: each setting, the text that gives it and what that text beats (persistence-api.md §3.1.2). The
// client decides nothing. What the answer does not say stands above the table, so an empty table is not
// read as "nothing".

// The API revisions that serve the two reads.
const (
	configMachineRevision = 54
	configPlaceRevision   = 56
)

// valueWidth is how much of a value the table shows, in characters.
const valueWidth = 48

func (e *env) configCmd(args []string) error {
	_, rest, err := e.verb("config", args, verbsOf("config")...)
	if err != nil {
		return err
	}
	return e.configShow(rest)
}

func (e *env) configShow(args []string) error {
	var place, machine given
	pos, err := e.parse("config show", args, 1, func(fs *flag.FlagSet) {
		fs.Var(&place, "place", "")
		fs.Var(&machine, "machine", "")
	})
	if err != nil {
		return err
	}
	switch {
	case place.set && machine.set:
		return usageError{fmt.Errorf("config show takes --place or --machine, not both; nothing was sent")}
	case machine.set && machine.v == "":
		return usageError{fmt.Errorf("--machine needs a machine's name or its ID; nothing was sent")}
	case !place.set:
		place.v = "all"
	case !slices.Contains([]string{"all", "controlplane", "worker"}, place.v):
		return usageError{fmt.Errorf("--place is all, controlplane or worker, not %q; nothing was sent", client.Printable(place.v))}
	}
	flags, needs := "--place", configPlaceRevision
	if machine.set {
		flags, needs = "--machine", configMachineRevision
	}
	return e.session(func(c *client.Client, _ *client.Response, srv *apitypes.ServerBody) error {
		if srv.ApiRevision < needs {
			return usageError{fmt.Errorf("the server serves API revision %d; reading a configuration by %s needs revision %d or later; nothing was sent", srv.ApiRevision, flags, needs)}
		}
		cluster, _, err := clusterByRef(c, pos[0])
		if err != nil {
			return err
		}
		query := url.Values{"place": {place.v}}
		again := e.next("-o yaml config show " + client.ShellWord(cluster.Id) + " --place " + place.v)
		if machine.set {
			within := cluster.Id
			if isMachineID(machine.v) {
				within = ""
			}
			id, _, err := machineByName(c, machine.v, within)
			if err != nil {
				return err
			}
			query = url.Values{"machine": {id}}
			again = e.next("-o yaml config show " + client.ShellWord(cluster.Id) + " --machine " + client.ShellWord(id))
		}
		path := "/clusters/" + url.PathEscape(cluster.Id) + "/configuration"
		r, err := c.Get(path + "?" + query.Encode())
		if err != nil {
			return err
		}
		if e.output == "json" || e.output == "yaml" {
			return e.emit(r.Body, nil)
		}
		var t configTable
		if machine.set {
			var b apitypes.ConfigurationBody
			if err = json.Unmarshal(r.Body, &b); err == nil {
				t = machineConfig(cluster.Name, b)
			}
		} else {
			var b apitypes.ConfigurationPlaceBody
			if err = json.Unmarshal(r.Body, &b); err == nil {
				t = placeConfig(cluster.Name, b)
			}
		}
		if err != nil {
			return ef("%s: GET /api/v1%s cannot be read: %w", c.Context.Where(), path, err)
		}
		return e.emit(r.Body, func(w *tabwriter.Writer) { t.write(w, again) })
	})
}

// configTable is the text of an answer: the sentences above the table, then its rows.
type configTable struct {
	lines []string
	head  []string
	rows  [][]string
	cut   bool // a value is cut, or names are only counted
}

func (t *configTable) say(format string, args ...any) { t.lines = append(t.lines, sf(format, args...)) }

func (t *configTable) write(w *tabwriter.Writer, whole string) {
	for _, l := range t.lines {
		fmt.Fprintln(w, l)
	}
	if t.cut {
		fmt.Fprintln(w, sf("A long value is cut (...), and many names are only counted. The whole answer: %s", whole))
	}
	if len(t.rows) == 0 {
		return
	}
	fmt.Fprintln(w, "\n"+strings.Join(t.head, "\t"))
	for _, r := range t.rows {
		for i, c := range r {
			r[i] = client.Printable(c)
		}
		fmt.Fprintln(w, strings.Join(r, "\t"))
	}
}

// machineConfig is what one machine gets.
func machineConfig(cluster string, b apitypes.ConfigurationBody) configTable {
	t := configTable{head: []string{"DOCUMENT", "SETTING", "VALUE", "FROM", "BEATS"}}
	at := func(k apitypes.ConfigurationKey) string { return settingWords(k.Document, k.Pointer) }
	role := "no role recorded"
	if b.Machine.Role != nil {
		role = roleWords(apitypes.MachineBodyRole(*b.Machine.Role))
	}
	t.say("Configuration of machine %s, %s, in cluster %s.", machineLabel(b.Machine.Id, b.Machine.Name), role, cluster)
	switch {
	case b.Release == nil:
		t.say("No release is applied to this machine yet.")
	case !b.Release.SameTexts:
		t.say("This machine runs release %s, which was made from other revisions than these. It may run something else than the table shows.", b.Release.Id)
	}
	if b.Readable != nil && !*b.Readable {
		t.say("This machine cannot be read setting by setting: %s.", unreadWords(b.Reason))
		if b.At != nil && len(*b.At) > 0 {
			t.say("This is about: %s.", strings.Join(each(*b.At, at), ", "))
		}
	}
	if b.OwnText != nil {
		switch *b.OwnText {
		case apitypes.ConfigurationBodyOwnTextRead:
		case apitypes.ConfigurationBodyOwnTextKeys:
			t.say("You may not read this machine's own settings. Only those that its release shows are named below.")
		case apitypes.ConfigurationBodyOwnTextHidden:
			t.say("You may not read this machine's own settings: a warden hid them. None is named below.")
		default:
			t.say("You may not read this machine's own settings, and none is named below.")
		}
	}
	if b.OwnTextNotRead {
		t.say("They can give more settings than are named below, and other values than the fragments give.")
	}
	if b.Readable == nil {
		t.say("Not checked, since that needs its own settings: whether these texts give what the machine gets.")
	}
	refusedLines(&t, each(b.Refused, func(f apitypes.ConfigurationFault) refusedPart {
		return refusedPart{string(f.Cause), f.Fragment, f.Layer, f.Profile, ""}
	}))
	by := map[apitypes.ConfigurationSettingDecidedBy][]string{}
	for _, s := range b.Settings {
		by[s.DecidedBy] = append(by[s.DecidedBy], settingWords(s.Document, s.Pointer))
		o := decision{string(s.DecidedBy), valueOf(s.Value, s.Deleted, s.Secret), s.From, s.Beats, s.Sides}
		t.rows = append(t.rows, append([]string{configDocument(s.Document), s.Pointer}, t.cells(o, s.Document, s.Pointer, deref(b.Machine.Role))...))
	}
	if l := by[apitypes.ConfigurationSettingDecidedByOrder]; len(l) > 0 {
		t.say("Decided by the order in which the texts are put together today, not by their place: %s.", strings.Join(l, ", "))
	}
	if l := by[apitypes.ConfigurationSettingDecidedByTogether]; len(l) > 0 {
		t.say("Put together by Talos from more than one text: %s.", strings.Join(l, ", "))
	}
	if b.TwoForms != nil {
		for _, f := range *b.TwoForms {
			text := func(x apitypes.ConfigurationText) string {
				return textWords(string(x.Place), x.Own, x.Fragment, x.Profile, deref(b.Machine.Role))
			}
			t.say("%s stands in two forms: the old field, in %s, and the document %s, in %s.", f.Old,
				strings.Join(each(f.OldIn, text), " and "), f.Kind, strings.Join(each(f.NewerIn, text), " and "))
		}
	}
	if b.Hostname != nil {
		t.say("No text gives a host name. A release made now fills in the machine's name: %s.", *b.Hostname)
	}
	if len(t.rows) == 0 && (b.Readable == nil || *b.Readable) {
		t.say("No setting is named.")
	}
	return t
}

// placeConfig is what stands at one place.
func placeConfig(cluster string, b apitypes.ConfigurationPlaceBody) configTable {
	t := configTable{head: []string{"DOCUMENT", "SETTING", "VALUE", "FROM", "BEATS"}}
	names, roles := map[string]string{}, map[string]string{}
	for _, m := range slices.Concat(b.Machines, b.WithoutRole) {
		names[m.Id], roles[m.Id] = m.Id, deref(m.Role)
		if m.Name != nil && *m.Name != "" {
			names[m.Id] = *m.Name
		}
	}
	ids := func(ms []apitypes.ConfigurationMachine) []string {
		return each(ms, func(m apitypes.ConfigurationMachine) string { return m.Id })
	}
	called := func(ids []string) string {
		if len(ids) > 4 {
			t.cut = true
			return machinesWords(len(ids))
		}
		return strings.Join(each(ids, func(id string) string { return names[id] }), ", ")
	}
	role := ""
	if b.Place != apitypes.ConfigurationPlaceBodyPlaceAll {
		role = string(b.Place)
	}
	t.say("Configuration of %s of cluster %s: %s.", map[bool]string{true: "all machines", false: "the " + standsAt("role", role)}[role == ""], cluster, machinesWords(len(b.Machines)))
	if len(b.WithoutRole) > 0 {
		t.say("Left out, since no role is recorded for them: %s.", called(ids(b.WithoutRole)))
	}
	t.say("A machine's own settings are not read here, and can give another value. What one machine gets: --machine <machine>.")
	if !b.Readable {
		t.say("What stands here cannot be read setting by setting: %s.", unreadWords(b.Reason))
	}
	for _, n := range b.NotRead {
		var fs []string
		for _, f := range n.Fragments {
			fs = append(fs, fmt.Sprintf("%s (layer %s, %s)", f.Fragment, f.Layer, f.Revision))
		}
		if len(fs) == 1 {
			t.say("Not to be read: fragment %s, at %s.", fs[0], called(n.Machines))
		} else {
			t.say("Not to be read together: fragments %s, at %s.", strings.Join(fs, " and "), called(n.Machines))
		}
	}
	refusedLines(&t, each(b.Refused, func(f apitypes.ConfigurationPlaceFault) refusedPart {
		return refusedPart{string(f.Cause), f.Fragment, f.Layer, f.Profile, called(f.Machines)}
	}))
	if b.Readable && len(b.Settings) == 0 {
		t.say("No fragment gives a setting here.")
	}
	differ := slices.ContainsFunc(b.Settings, func(s apitypes.ConfigurationPlaceSetting) bool { return len(s.Machines) < len(b.Machines) })
	over := slices.ContainsFunc(b.Settings, func(s apitypes.ConfigurationPlaceSetting) bool { return len(s.OverriddenBy) > 0 })
	if differ {
		t.head = append(t.head, "MACHINES")
	}
	if over {
		t.head = append(t.head, "SET OTHERWISE BY")
	}
	for _, s := range b.Settings {
		o := decision{string(s.DecidedBy), valueOf(s.Value, s.Deleted, s.Secret), s.From, s.Beats, s.Sides}
		row := append([]string{configDocument(s.Document), s.Pointer}, t.cells(o, s.Document, s.Pointer, role)...)
		if differ {
			row = append(row, called(s.Machines))
		}
		if over {
			var says []string
			for _, x := range s.OverriddenBy {
				var has []string // the roles of its machines
				for _, id := range x.Machines {
					has = append(has, roles[id])
				}
				slices.Sort(has)
				r := strings.Join(slices.Compact(has), " ")
				side := apitypes.ConfigurationSide{Document: x.Document, Pointer: x.Pointer, Fragment: x.Fragment, Profile: x.Profile,
					Place: apitypes.ConfigurationSidePlace(x.Place), Value: x.Value, Deleted: x.Deleted, Secret: x.Secret}
				says = append(says, t.side(side, s.Document, s.Pointer, r)+" ("+called(x.Machines)+")")
			}
			cell := strings.Join(says, "; ")
			if len(says) > 4 {
				cell, t.cut = fmt.Sprintf("%d fragments", len(says)), true
			}
			row = append(row, orDash(cell))
		}
		t.rows = append(t.rows, row)
	}
	return t
}

// decision is what both answers say of one setting.
type decision struct {
	by    string
	value string
	from  *apitypes.ConfigurationSide
	beats *[]apitypes.ConfigurationSide
	sides *[]apitypes.ConfigurationSide
}

// cells is VALUE, FROM and BEATS. Where the answer names no winner, FROM lists every text that speaks of the setting.
func (t *configTable) cells(o decision, document, pointer, role string) []string {
	list := func(sides *[]apitypes.ConfigurationSide) string {
		if sides == nil {
			return "-"
		}
		return orDash(strings.Join(each(*sides, func(s apitypes.ConfigurationSide) string { return t.side(s, document, pointer, role) }), "; "))
	}
	switch o.by {
	case "undecided":
		return []string{"not decided here", list(o.sides), "-"}
	case "withheld":
		return []string{"not shown to you", list(o.sides), "-"}
	}
	from := list(o.sides)
	if o.from != nil {
		from = textWords(string(o.from.Place), o.from.Own, o.from.Fragment, o.from.Profile, role)
		if o.from.Document != document || o.from.Pointer != pointer {
			from += " at " + settingWords(o.from.Document, o.from.Pointer)
		}
	}
	return []string{t.short(o.value), from, list(o.beats)}
}

// side is what one text says: who says it, and its value.
func (t *configTable) side(s apitypes.ConfigurationSide, document, pointer, role string) string {
	who := textWords(string(s.Place), s.Own, s.Fragment, s.Profile, role)
	if s.Document != document || s.Pointer != pointer {
		who += " at " + settingWords(s.Document, s.Pointer)
	}
	if s.Withheld != nil && *s.Withheld {
		return who
	}
	if s.Deleted != nil && *s.Deleted {
		return who + " leaves it out"
	}
	return who + ": " + t.short(valueOf(s.Value, s.Deleted, s.Secret))
}

// short is a value on one line. A YAML text block starts with a line of its marks alone, so its first line of text is shown.
func (t *configTable) short(v string) string {
	line, rest, _ := strings.Cut(strings.TrimRight(v, "\n"), "\n")
	if rest != "" && strings.Trim(line, "|>+-0123456789") == "" {
		line, _, _ = strings.Cut(strings.TrimSpace(rest), "\n")
	}
	r := []rune(line)
	if rest == "" && len(r) <= valueWidth {
		return line
	}
	t.cut = true
	return strings.TrimRight(string(r[:min(len(r), valueWidth)]), " ") + "..."
}

func valueOf(value *string, deleted, secret *bool) string {
	switch {
	case secret != nil && *secret:
		return "secret, kept in OpenBao"
	case deleted != nil && *deleted:
		return "left out here"
	case value == nil:
		return "not told"
	}
	return *value
}

// textWords names a text by its place.
func textWords(place string, own bool, fragment, profile *string, role string) string {
	if own {
		return "its own settings"
	}
	s := standsAt(place, role) + ", fragment " + deref(fragment)
	if profile != nil {
		s += " of profile " + *profile
	}
	return s
}

func standsAt(place, role string) string {
	switch {
	case place == "all":
		return "all machines"
	case place == "machine":
		return "one machine"
	case role == "controlplane":
		return "control planes"
	case role == "worker":
		return "workers"
	}
	return "the machine's role"
}

// configDocument names a document. The one without a kind is the machine configuration in its old form.
func configDocument(document string) string {
	if document == "" {
		return "v1alpha1"
	}
	return document
}

func settingWords(document, pointer string) string { return configDocument(document) + " " + pointer }

// unreadWords is a reason of compilation.md §6.4.
func unreadWords[T ~string](reason *T) string {
	if reason == nil {
		return "the server gives no reason"
	}
	switch string(*reason) {
	case "no-import-base":
		return "its configuration was not imported yet"
	case "not-settings":
		return "a text cannot be read as settings"
	case "secret-not-text":
		return "a text names a secret that is not plain text, so what it does is not known without its value"
	case "not-composed":
		return "its texts cannot be put together in this read"
	case "differs":
		return "read by place, its texts would give another configuration than today"
	}
	return string(*reason)
}

// refusedPart is what a publication would refuse, as both answers name it.
type refusedPart struct {
	cause                    string
	fragment, layer, profile *string
	machines                 string
}

func refusedLines(t *configTable, all []refusedPart) {
	for _, f := range all {
		what := "fragment " + deref(f.fragment)
		if f.fragment == nil {
			what = "profile " + deref(f.profile)
		}
		why := map[string]string{
			"no-revision":   "is selected and has no revision",
			"other-layer":   "no longer stands in the layer that it is selected in, " + deref(f.layer),
			"pin-moved":     "has a newer revision than the one in profile " + deref(f.profile),
			"two-revisions": "is there in two revisions",
		}[f.cause]
		if why == "" {
			why = "is refused: " + f.cause
		}
		if f.machines != "" {
			why += " (" + f.machines + ")"
		}
		t.say("Not complete, and a publication would refuse it: %s %s.", what, why)
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func each[A, B any](all []A, f func(A) B) []B {
	out := make([]B, 0, len(all))
	for _, a := range all {
		out = append(out, f(a))
	}
	return out
}
