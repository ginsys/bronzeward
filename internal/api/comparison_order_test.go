package api

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/config/machine"

	"github.com/ginsys/bronzeward/internal/places"
)

// A value against a block is a text, number or boolean, or a list with something in it. Nothing, an empty
// list or block and a delete are no value: many texts hold one.
func TestClashesValue(t *testing.T) {
	const x = "/machine/kubelet/extraConfig/X"
	for value, want := range map[string]bool{"a": true, "0": true, "false": true, "[a]": true,
		"[]": false, "null": false, "{}": false, "{$patch: delete}": false} {
		var texts []placedText
		for _, v := range []string{"{child: b}", value} {
			text, err := revisionText(v, storedSource{name: v, layer: "cluster",
				document: "version: v1alpha1\nmachine:\n  kubelet: {extraConfig: {X: " + v + "}}\n"})
			if err != nil {
				t.Fatal(err)
			}
			texts = append(texts, text)
		}
		row := waitingRow{id: "r", place: "machine", act: "set", key: places.Key{Pointer: x}, text: "x"}
		got, err := clashes(texts, func(places.Key) bool { return true }, []waitingRow{row})
		if err != nil || (len(got) > 0) != want {
			t.Errorf("%s beside a block: %v %v, want %v", value, got, err, want)
		}
	}
}

// A place gives a value and today's order leaves the setting absent: the answer is today's, and it
// carries the value that waits.
func TestComparisonValueTodaysOrderLeavesOut(t *testing.T) {
	gives := web("image: reg.example.test/web:1\nsecurity:\n  machinedAccess: true\n")
	restates := web("image: reg.example.test/web:2\nsecurity:\n  profile: restricted\n")
	key := places.Key{Document: "ContainerConfig/web", Pointer: "/security/machinedAccess"}
	base := shapeBase(t, "v1.14", machine.TypeWorker)
	for _, c := range []struct {
		name, layer, newer, typed, waiting string
	}{
		{name: "a new version that says it still", layer: "cluster", newer: gives, waiting: "true"},
		{name: "a typed value that does not win", layer: "role", typed: "false", waiting: "false"},
	} {
		t.Run(c.name, func(t *testing.T) {
			shape := storedShape{fragments: []shapeText{{c.layer, gives}, {"role", restates}}}
			if c.layer == "role" {
				shape.fragments[1].layer = "override"
			}
			m := shape.build(t, base)
			items := waitingItems{heads: map[string]itemHead{}, attach: map[string][]placedText{}, gone: map[string]bool{}}
			var waits []waitingRow
			if c.typed != "" {
				waits = []waitingRow{{id: "typed", place: "all", act: "set", key: key, text: c.typed}}
			} else {
				_, texts, err := storedTexts(m)
				if err != nil {
					t.Fatal(err)
				}
				id := m.fragments[0]
				s := m.sources[id]
				s.name = "f"
				m.sources[id] = s
				r := waitingRow{id: "item", place: "all", act: "attach", fragment: "f", itemRevision: "new"}
				r.keys = namesOf(texts[1])
				items.gone[id] = true
				items.composed = slices.Clone(m.fragments)
				items.composed[0] = "new" // the new version stands where the old one of its name does
				n, err := revisionText("new", storedSource{name: "f", layer: "cluster", document: c.newer})
				if err != nil {
					t.Fatal(err)
				}
				n.At = placeOfRow("all", "m")
				r.keys = append(r.keys, namesOf(n)...)
				items.attach[r.id] = []placedText{n}
				r.index()
				waits = []waitingRow{r}
				items.rows = []*waitingRow{&waits[0]}
			}
			b := comparisonBody{Settings: []comparisonSetting{}, Blocked: []comparisonBlocked{}, Compared: new(bool)}
			if err := b.compare(m, "v1.14", waits, items, noReferences); err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.configurationKey == configurationKey(key) })
			if !*b.Compared || i < 0 {
				t.Fatalf("compared %v %q, settings %+v", *b.Compared, b.Reason, b.Settings)
			}
			s := b.Settings[i]
			if s.Would == nil || !s.Would.Deleted || s.Changed == nil || *s.Changed {
				t.Fatalf("would %+v, changed %v; want it left out, as it is stored", s.Would, s.Changed)
			}
			if !slices.ContainsFunc(slices.Concat(s.Would.Beats, s.Would.Sides, s.Would.Same), func(x configurationSide) bool {
				return x.Waiting && x.Value != nil && *x.Value == c.waiting
			}) {
				t.Errorf("no waiting %q in %+v", c.waiting, s.Would)
			}
		})
	}
}

// TestComparisonOrderRules: each rule for a setting that today's order still decides
// (persistence-api.md), with a change at it, around it and inside it. Every answer is written by hand.
//
// X is one setting. The import base is the narrowest place and the first in today's order, so where it
// says X beside a fragment, the fragment wins today and the machine's own text wins by place.
func TestComparisonOrderRules(t *testing.T) {
	const at = "/machine/kubelet/extraConfig/X"
	const child, other = at + "/child", at + "/other"
	text := func(body string) string {
		return "version: v1alpha1\nmachine:\n  kubelet: {extraConfig: {" + body + "}}\n"
	}
	x := func(v string) string { return text("X: " + v) }
	type fragment struct{ name, layer, x string }
	type row struct{ id, place, act, pointer, text string }
	// An item's row: the fragments at gone go, and text, "" for a detach, is attached at place under name.
	type item struct {
		gone             []int
		name, place, set string
	}
	set := func(id, place, pointer, v string) row { return row{id, place, "set", pointer, v} }
	mine := func(v string) row { return set("mine", "machine", at, v) }
	one := []fragment{{"f", "cluster", "lib"}}
	two := []fragment{{"a", "role", "a"}, {"b", "role", "b"}}
	// The text of the first fragment in gone, attached again where it stands: nothing goes and nothing is new.
	const again = "again"
	under := []fragment{{"x", "cluster", "{}"}, {"a", "role", "{child: a}"}, {"b", "role", "{child: b}"}}
	deleted := []fragment{{"a", "cluster", "{$patch: delete}"}, {"b", "cluster", "{child: b}"}}
	version := func(gone int, name, place, v string) *item { return &item{[]int{gone}, name, place, x(v)} }
	detach := func(gone int, name string) *item { return &item{gone: []int{gone}, name: name, place: "all"} }

	base := shapeBase(t, "v1.14", machine.TypeWorker)
	for _, c := range []struct {
		name      string
		own       string // what the import base says of X, "" for nothing
		fragments []fragment
		item      *item
		itemFirst bool
		rows      []row
		want      map[string]string // by pointer: what decides, what the machine gets, and whether it differs
		blocked   string            // the row that the one refusal names, "-" where it names none, "" for no refusal
		listed    string            // a waiting value that the setting X lists among those that do not win
		// notCompared is why nothing is compared, "" where the machine is compared
		notCompared string
	}{
		{name: "a typed value wins by place", own: "mine", fragments: one, rows: []row{mine("new")},
			want: map[string]string{at: "place new true"}},
		{name: "a typed value that the own text says already", own: "mine", fragments: one, rows: []row{mine("mine")},
			want: map[string]string{at: "place mine true"}},
		{name: "a typed value that the order gives already", own: "mine", fragments: one, rows: []row{mine("lib")},
			want: map[string]string{at: "place lib false"}},
		{name: "left out at the machine", own: "mine", fragments: one, rows: []row{{"mine", "machine", "leave-out", at, ""}},
			want: map[string]string{at: "place (deleted) true"}},
		{name: "a wider typed value does not win", own: "mine", fragments: one, rows: []row{set("all", "all", at, "wide")},
			want: map[string]string{at: "order lib false"}, listed: "wide"},
		{name: "the own value unset", own: "mine", fragments: one, rows: []row{{"mine", "machine", "unset", at, ""}},
			want: map[string]string{at: "place lib false"}},
		{name: "two rows, the places decide", own: "mine", fragments: one, rows: []row{set("all", "all", at, "wide"), mine("new")},
			want: map[string]string{at: "place new true"}},

		{name: "a new version takes the old one's place in the order", own: "mine", fragments: one, item: version(0, "f", "all", "lib2"),
			want: map[string]string{at: "order lib2 true"}},
		{name: "a new version that says the same", fragments: two, item: version(1, "b", "worker", "b"),
			want: map[string]string{at: "order b false"}},
		{name: "a new version of the earlier of two", fragments: two, item: version(0, "a", "worker", "z"),
			want: map[string]string{at: "order b false"}},
		{name: "another item of the name at the same place", fragments: two, item: version(1, "b", "worker", "c"),
			want: map[string]string{at: "order c true"}},
		{name: "another item of the name at a narrower place", fragments: two, item: version(1, "b", "machine", "c"),
			want: map[string]string{at: "place c true"}},
		{name: "another item of the name at a wider place", fragments: two, item: version(1, "b", "all", "c"),
			want: map[string]string{at: "place a true"}},
		{name: "the old one at two places, the one at the row's place gives the position",
			fragments: []fragment{{"b", "cluster", "a"}, {"d", "role", "d"}, {"b", "role", "b"}},
			item:      &item{[]int{0, 2}, "b", "worker", x("c")},
			want:      map[string]string{at: "order c true"}},
		{name: "a new version that no longer names it", own: "mine", fragments: one, item: &item{[]int{0}, "f", "all", text("Y: v")},
			want: map[string]string{at: "place mine true"}},

		{name: "a detach gives what the rest says", own: "mine", fragments: one, item: detach(0, "f"),
			want: map[string]string{at: "place mine true"}},
		{name: "a detach and a typed value", own: "mine", fragments: one, item: detach(0, "f"), rows: []row{mine("new")},
			want: map[string]string{at: "place new true"}},
		{name: "a detach that leaves a disagreement behind what it won", fragments: []fragment{{"a", "role", "a"}, {"b", "role", "b"}, {"c", "role", "c"}},
			item: detach(2, "c"), want: map[string]string{at: "order b true"}},

		{name: "an unset that uncovers a disagreement, at a setting that the order decided", own: "mine",
			fragments: []fragment{{"a", "cluster", "a"}, {"b", "cluster", "b"}}, rows: []row{{"mine", "machine", "unset", at, ""}},
			want: map[string]string{at: "order b false"}},
		{name: "an unset that uncovers a disagreement, at a setting that the places decided", own: "b",
			fragments: []fragment{{"a", "cluster", "a"}, {"b", "cluster", "b"}}, rows: []row{{"mine", "machine", "unset", at, ""}},
			want: map[string]string{at: "undecided - true"}, blocked: "-"},
		{name: "an unset of a list that the order joins", own: "[mine]",
			fragments: []fragment{{"a", "cluster", "[a]"}, {"b", "cluster", "[b]"}}, rows: []row{{"mine", "machine", "unset", at, ""}},
			want: map[string]string{at: "together [a b] true"}},
		{name: "an unset inside, which uncovers a disagreement", own: "{child: mine}",
			fragments: []fragment{{"a", "cluster", "{child: a}"}, {"b", "cluster", "{child: b}"}},
			rows:      []row{{"mine", "machine", "unset", child, ""}},
			want:      map[string]string{child: "order b false"}},
		{name: "a typed value beside a list that the order joins", own: "[mine]",
			fragments: []fragment{{"a", "cluster", "[a]"}, {"b", "cluster", "[b]"}}, rows: []row{set("all", "all", at, "[c]")},
			want: map[string]string{at: "together [mine a b] false"}, listed: "[c]"},

		{name: "a value around what the order decides", fragments: []fragment{{"a", "role", "{child: a}"}, {"b", "role", "{child: b}"}},
			rows: []row{mine("new")}, notCompared: "todays-order"},
		{name: "a wider value inside, at a setting that the order decides", fragments: []fragment{{"a", "role", "{child: a}"}, {"b", "role", "{child: b}"}},
			rows: []row{set("all", "all", child, "c")}, want: map[string]string{child: "order b false"}},
		{name: "an empty block around what the order decides takes nothing", fragments: []fragment{{"a", "role", "{child: a}"}, {"b", "role", "{child: b}"}},
			rows: []row{mine("{}")}, want: map[string]string{child: "order b false"}},
		{name: "an empty block over what the order leaves out is written", fragments: []fragment{{"a", "role", "{child: a}"}, {"b", "role", "{$patch: delete}"}},
			rows: []row{mine("{}")}, want: map[string]string{at: "place map[] false"}},
		{name: "a list over a block that today's order decides is not compared",
			fragments: []fragment{{"a", "cluster", "{child: old}"}, {"b", "role", "{}"}, {"c", "role", "{$patch: delete}"}},
			item:      detach(2, "c"), rows: []row{mine("[new]")}, notCompared: "todays-order"},
		{name: "a refusal of another kind than the stored one blocks", fragments: []fragment{{"a", "role", "[a]"}, {"b", "role", "[b]"}},
			rows: []row{mine("[c]")}, want: map[string]string{at: "undecided - true"}, blocked: "mine"},
		{name: "a setting beside, in the block around what the order decides", fragments: []fragment{{"a", "role", "{child: a}"}, {"b", "role", "{child: b}"}},
			rows: []row{set("mine", "machine", other, "new")}, want: map[string]string{child: "order b false", other: "place new true"}},

		{name: "an unset beside a set at the machine", own: "{child: mine}",
			fragments: []fragment{{"a", "cluster", "{child: a}"}, {"b", "cluster", "{child: b}"}},
			rows:      []row{{"mine", "machine", "unset", child, ""}, set("new", "machine", other, "new")},
			want:      map[string]string{child: "order b false", other: "place new true"}},
		// Without the value that is unset, today's order deletes a block that nothing gives: the texts that an
		// unset leaves there do not compose, alone or beside another row.
		{name: "an unset beside a set, under a delete and a block", own: "{child: mine}", fragments: deleted,
			rows: []row{{"mine", "machine", "unset", child, ""}, set("new", "machine", other, "new")}, notCompared: "not-composed"},
		{name: "the unset alone, under a delete and a block", own: "{child: mine}", fragments: deleted,
			rows: []row{{"mine", "machine", "unset", child, ""}}, notCompared: "not-composed"},
		{name: "what the rules refuse is listed also where nothing is compared", own: "{child: mine}",
			fragments: []fragment{{"a", "cluster", "{$patch: delete}"}, {"b", "cluster", "{child: b, other: [lib]}"}},
			rows:      []row{{"mine", "machine", "unset", child, ""}, set("new", "machine", other, "[typed]")},
			blocked:   "new", notCompared: "not-composed"},

		{name: "a leave-out at all around what the order decides takes nothing", fragments: under,
			rows: []row{{"mine", "all", "leave-out", at, ""}}, want: map[string]string{at: "not listed", child: "order b false"}},
		{name: "a leave-out at all over what differs weaker than it", fragments: []fragment{{"x", "cluster", "{}"}, {"c", "cluster", "{weak: c}"}, {"d", "cluster", "{weak: d}"}},
			rows: []row{{"mine", "all", "leave-out", at, ""}}, want: map[string]string{at + "/weak": "not listed"}},
		{name: "a leave-out at all takes what is weaker than it beside what stays",
			fragments: append([]fragment{{"c", "cluster", "{weak: c}"}, {"d", "cluster", "{weak: d}"}}, under...),
			rows:      []row{{"mine", "all", "leave-out", at, ""}},
			want:      map[string]string{child: "order b false", at + "/weak": "place (deleted) true"}},
		{name: "an unset that leaves the order's text takes the source from it", own: "[mine]", fragments: []fragment{{"a", "cluster", "[]"}, {"b", "cluster", "[a]"}},
			rows: []row{{"mine", "machine", "unset", at, ""}}, want: map[string]string{at: "order [a] true"}},
		{name: "a leave-out at the role wins over what the role attaches", fragments: under,
			rows: []row{{"mine", "worker", "leave-out", at, ""}},
			want: map[string]string{at: "place (deleted) false", child: "not listed"}},
		{name: "a newly attached delete around what the order decides takes nothing", fragments: under[1:],
			item: &item{name: "d", place: "all", set: x("{$patch: delete}")}, want: map[string]string{child: "order b false"}},
		{name: "an attach of what stands takes no part", own: "mine", fragments: []fragment{{"a", "cluster", "a"}, {"b", "cluster", "b"}},
			item: &item{gone: []int{0}, name: "a", place: "all", set: again},
			rows: []row{{"mine", "machine", "unset", at, ""}}, want: map[string]string{at: "order b false"}},

		{name: "a refusal names the first row of the list, an attach too", itemFirst: true, fragments: one,
			item: version(0, "f", "all", "[i]"), rows: []row{set("role", "worker", child, "w")},
			want: map[string]string{at: "undecided - true"}, blocked: "item"},
	} {
		t.Run(c.name, func(t *testing.T) {
			shape := storedShape{}
			if c.own != "" {
				shape.extra = x(c.own)
			}
			for _, f := range c.fragments {
				shape.fragments = append(shape.fragments, shapeText{f.layer, x(f.x)})
			}
			m := shape.build(t, base)
			for i, f := range c.fragments {
				id := m.fragments[i]
				s := m.sources[id]
				s.name = f.name
				m.sources[id] = s
			}
			var waits []waitingRow
			for _, r := range c.rows {
				waits = append(waits, waitingRow{id: r.id, place: r.place, act: r.act, key: places.Key{Pointer: r.pointer}, text: r.text})
			}
			items := waitingItems{heads: map[string]itemHead{}, attach: map[string][]placedText{}, gone: map[string]bool{}, composed: m.fragments}
			if c.item != nil {
				_, texts, err := storedTexts(m)
				if err != nil {
					t.Fatal(err)
				}
				r := waitingRow{id: "item", place: c.item.place, act: "detach", fragment: "f"}
				for _, i := range c.item.gone {
					r.keys = append(r.keys, namesOf(texts[i+1])...)
					items.gone[m.fragments[i]] = c.item.set != again
				}
				if c.item.set == again {
					n := texts[c.item.gone[0]+1]
					r.act, r.itemRevision = "attach", n.revision
					items.attach[r.id] = []placedText{n}
				} else if c.item.set != "" {
					n, err := revisionText("new", storedSource{name: c.item.name, layer: "cluster", document: c.item.set})
					if err != nil {
						t.Fatal(err)
					}
					n.At = placeOfRow(c.item.place, "m")
					// A version of a name stands in the composition where the one that it replaces did.
					items.composed = slices.Clone(m.fragments)
					for _, i := range c.item.gone {
						if texts[i+1].At == n.At {
							items.composed[i] = "new"
						}
					}
					r.act, r.itemRevision = "attach", "new"
					r.keys = append(r.keys, namesOf(n)...)
					items.attach[r.id] = []placedText{n}
				}
				r.index()
				n := len(waits)
				if c.itemFirst {
					waits, n = append([]waitingRow{r}, waits...), 0
				} else {
					waits = append(waits, r)
				}
				items.rows = []*waitingRow{&waits[n]}
			}
			b := comparisonBody{Settings: []comparisonSetting{}, Blocked: []comparisonBlocked{}, Compared: new(bool)}
			if err := b.compare(m, "v1.14", waits, items, noReferences); err != nil {
				t.Fatal(err)
			}
			if b.Reason != c.notCompared {
				t.Fatalf("not compared: got %q %s, want %q, blocked %+v", b.Reason, b.Unreadable, c.notCompared, b.Blocked)
			}
			if b.Reason == "todays-order" && len(b.Settings) == 0 {
				t.Errorf("no setting is listed")
			}
			find := func(pointer string) (comparisonSetting, bool) {
				i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Document == "" && s.Pointer == pointer })
				if i < 0 {
					return comparisonSetting{}, false
				}
				return b.Settings[i], true
			}
			value := func(v configurationValue) string {
				if v.Value != nil {
					return fmt.Sprint(decodedYAML(t, *v.Value))
				}
				return outcome(v)
			}
			for pointer, want := range c.want {
				got := "not listed"
				if s, ok := find(pointer); ok && s.Would != nil && s.Changed != nil {
					got = fmt.Sprintf("%s %s %v", s.Would.DecidedBy, value(s.Would.configurationValue), *s.Changed)
				}
				if got != want {
					t.Errorf("%s: got %q, want %q; blocked %+v", pointer, got, want, b.Blocked)
				}
			}
			named := ""
			for _, x := range b.Blocked {
				named += x.Change
				if x.Change == "" {
					named += "-"
				}
			}
			if named != c.blocked {
				t.Errorf("blocked %q, want %q: %+v", named, c.blocked, b.Blocked)
			}
			if c.listed != "" {
				var found []string
				if s, ok := find(at); ok && s.Would != nil {
					for _, side := range slices.Concat(s.Would.Beats, s.Would.Sides) {
						if side.Waiting {
							found = append(found, value(side.configurationValue))
						}
					}
				}
				want := fmt.Sprint(decodedYAML(t, c.listed))
				if !slices.Contains(found, want) {
					t.Errorf("waiting values that do not win %v, want %s among them", strings.Join(found, ", "), want)
				}
			}
		})
	}
}
