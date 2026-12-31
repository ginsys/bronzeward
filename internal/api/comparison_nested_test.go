package api

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/config/machine"
	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
)

// nestedItem is what one item row does to a stored fragment: its text, at the position old among the
// stored ones, goes, and x, "" for a detach, is attached at the row's place.
type nestedItem struct {
	old      int
	x, place string
}

// nestedStored is a stored shape of the table: the own value of X, and the fragments' values.
type nestedStored struct {
	own       string
	fragments []shapeText // the values of X, not yet texts
}

type nestedChange struct{ act, pointer, text string }

// nestedSetting is the setting X on which the table runs, the shapes and typed rows that it runs there,
// and what it counts: at least enough cases of each kind, and exactly emptyApart and notCompared.
//
// The full tables take about 25 minutes, more than the package's time bound leaves. So a normal run
// takes one case in every part cases, spread over all shapes, and only looks for a wrong answer.
// `mise run go-tables` runs all cases and checks the counts too: run it when internal/places or the
// comparison changes. part shares no factor with the number of rows, so that no row drops out.
type nestedSetting struct {
	part                    int
	document, at            string
	kind                    machine.Type
	text                    func(x string) string // a stored text with x at X, "" for none
	shapes                  []nestedStored
	rows                    []nestedChange
	enough                  [6]int
	emptyApart, notCompared map[string]int
	without                 [3]int
}

// TestComparisonNested: whatever stands at a setting and inside it, in the texts, in the rows and in what
// an item row attaches and takes away, the comparison says what the places decide where a change wins and
// what today's order gives everywhere else, and a refusal names the first row that takes part. All that is
// read here with places.Decide and the composition alone, with no help from the comparison.
func TestComparisonNested(t *testing.T) {
	const at = "/machine/kubelet/extraConfig/X"
	// Nothing, a value, a list, an empty block, a block with content, a leave-out.
	stands := []string{"", "old", "[old]", "{}", "{child: old}", "{$patch: delete}",
		"{child: [old]}", "{child: {}}", "{child: {$patch: delete}}"}
	var shapes []nestedStored
	for _, own := range stands {
		for _, f := range stands {
			shapes = append(shapes, nestedStored{own, []shapeText{{"cluster", f}}})
		}
	}
	// Two fragments at one place that can differ, over nothing or over something weaker.
	for _, own := range []string{"", "old", "{child: old}", "{$patch: delete}"} {
		for _, weaker := range []string{"", "{}", "{child: old}", "{child: {grand: old}}"} {
			for _, two := range [][2]string{{"old", "other"}, {"[old]", "[other]"}, {"{$patch: delete}", "other"},
				{"{child: old}", "{child: other}"}, {"{child: [old]}", "{child: [other]}"}, {"{}", "{$patch: delete}"},
				{"{child: old}", "{child: {$patch: delete}}"}, {"{child: old}", "{$patch: delete}"}, {"old", "{child: old}"}} {
				shapes = append(shapes, nestedStored{own, []shapeText{{"cluster", weaker}, {"role", two[0]}, {"role", two[1]}}})
			}
		}
	}
	comparisonNested(t, nestedSetting{part: 5, at: at, kind: machine.TypeWorker, shapes: shapes, rows: nestedRows(at),
		text: func(x string) string {
			if x == "" {
				return ""
			}
			return "version: v1alpha1\nmachine:\n  kubelet: {extraConfig: {X: " + x + "}}\n"
		},
		enough: [6]int{2000, 900, 1000, 1500, 1200, 100},
		emptyApart: map[string]int{
			"would <nil>, composed map[string]interface {}{}, a change writes {}: false": 10,
			"would <nil>, composed map[string]interface {}{}, a change writes {}: true":  30,
			"would map[string]interface {}{}, composed <nil>, a change writes {}: false": 22,
		},
		without: [3]int{5250, 1917, 6},
		// Counted by which of the three compositions fails.
		notCompared: map[string]int{
			"not-composed changes: after the item false, with the own rows false, with all false": 3152,
			"not-composed changes: after the item false, with the own rows true, with all false":  94,
			"not-composed changes: after the item false, with the own rows true, with all true":   545,
			"not-composed changes: after the item true, with the own rows false, with all false":  21,
			"todays-order": 6794,
		}})
}

// TestComparisonNestedValue is the table over a block against a value: an own block with a child and a
// value of a fragment at the same place, both ways round, and a weaker fragment of either. Talos merges
// the two in an audit policy, and in no setting of the machine configuration that TestComparisonNested
// uses, where such a shape cannot be stored.
func TestComparisonNestedValue(t *testing.T) {
	const at = "/configuration/X"
	var shapes []nestedStored
	for _, own := range []string{"", "old", "{child: old}"} {
		for _, f := range []string{"", "old", "[old]", "{child: old}"} {
			for _, weaker := range []string{"", "old", "{child: old}"} {
				shapes = append(shapes, nestedStored{own, []shapeText{{"cluster", weaker}, {"machine", f}}})
			}
		}
	}
	comparisonNested(t, nestedSetting{part: 5, document: "KubeAuditPolicyConfig", at: at, kind: machine.TypeControlPlane,
		shapes: shapes,
		rows: append(nestedRows(at), nestedChange{"unset", at + "/other", ""},
			nestedChange{"leave-out", at + "/other", ""}),
		text: func(x string) string {
			if x == "" {
				return ""
			}
			return yamlDoc("KubeAuditPolicyConfig", "configuration: {X: "+x+"}\n")
		},
		enough:  [6]int{3000, 150, 1400, 9000, 8500, 600},
		without: [3]int{294, 1700, 17},
		notCompared: map[string]int{
			"not-composed changes: after the item false, with the own rows false, with all false": 11,
			"not-composed changes: after the item false, with the own rows true, with all true":   110,
			"todays-order": 4898,
		}})
}

func nestedRows(at string) []nestedChange {
	child, other := at+"/child", at+"/other"
	return []nestedChange{{}, {"set", at, "new"}, {"set", at, "[new]"}, {"set", at, "{}"}, {"set", at, "{child: new}"},
		{"unset", at, ""}, {"leave-out", at, ""}, {"set", child, "new"}, {"set", child, "[new]"}, {"set", child, "{}"},
		{"set", child, "{grand: new}"}, {"unset", child, ""}, {"leave-out", child, ""}, {"set", other, "new"}}
}

// nestedTakenAway is what the places give at k, and whether another answer has taken k's place, so that
// it may have no would although a text writes at it. decided is what the places give with the changes, b
// what the comparison answers.
func nestedTakenAway(k places.Key, decided places.Result, b comparisonBody) (string, bool) {
	inside := func(document, pointer string) bool {
		return document == k.Document && strings.HasPrefix(pointer, k.Pointer+"/")
	}
	atOrAbove := func(o places.Key) bool {
		for block := range k.Blocks() {
			if o == block {
				return true
			}
		}
		return o == k
	}
	place, above, within, beaten := "nothing", false, false, false
	for _, o := range decided.Settings {
		switch {
		case o.Key == k && o.Winner.Deletes():
			place = "a delete"
		case o.Key == k:
			place = "a value"
		case atOrAbove(o.Key):
			above = true
		case !inside(o.Key.Document, o.Key.Pointer):
		case !o.Winner.Deletes():
			within = true
		case slices.ContainsFunc(o.Beats, func(s places.Side) bool { return s.Key == k }):
			beaten = true // a leave-out inside takes what is written at k
		}
	}
	// A change that is refused at k or above: the block answers, undecided.
	refused := slices.ContainsFunc(b.Settings, func(o comparisonSetting) bool {
		return atOrAbove(places.Key(o.configurationKey)) && o.Would != nil && o.Would.DecidedBy == byUndecided &&
			slices.ContainsFunc(b.Blocked, func(x comparisonBlocked) bool { return slices.Contains(o.Changes, x.Change) })
	})
	// A value that stays inside by today's order alone, which the places do not decide.
	ordered := slices.ContainsFunc(b.Settings, func(o comparisonSetting) bool {
		return inside(o.Document, o.Pointer) && o.Would != nil && !o.Would.Deleted &&
			(o.Would.DecidedBy == byOrder || o.Would.DecidedBy == byTogether)
	})
	switch place {
	case "nothing":
		return place, refused || above || within || beaten
	case "a delete":
		return place, refused || within || ordered
	}
	return place, refused
}

// Each condition of nestedTakenAway is as narrow as its reason: it takes its first case, which no other
// condition takes, and the case beside it is still reported.
func TestNestedTakenAway(t *testing.T) {
	const at = "/machine/kubelet/extraConfig/X"
	key := func(pointer string) places.Key { return places.Key{Pointer: at + pointer} }
	text, err := revisionText("x", storedSource{name: "x", layer: "cluster",
		document: "version: v1alpha1\nmachine:\n  kubelet: {extraConfig: {X: {$patch: delete}}}\n"})
	if err != nil {
		t.Fatal(err)
	}
	leftOut, err := places.Written(text.Text)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(leftOut, places.Side.Deletes)
	if i < 0 {
		t.Fatalf("no delete in %+v", leftOut)
	}
	gone := leftOut[i]
	answer := func(pointer, by string, deleted bool) comparisonSetting {
		var s comparisonSetting
		s.configurationKey = configurationKey(key(pointer))
		s.Would = &comparedValue{}
		s.Would.DecidedBy, s.Would.Deleted, s.Changes = by, deleted, []string{"m"}
		return s
	}
	refusal := []comparisonBlocked{{Change: "m"}}
	beats := func(pointer string) []places.Setting {
		return []places.Setting{{Key: key("/child/inner"), Winner: gone, Beats: []places.Side{{Key: key(pointer)}}}}
	}
	for name, c := range map[string]struct {
		decided []places.Setting
		b       comparisonBody
		want    bool
	}{
		"refused at the block above": {b: comparisonBody{Settings: []comparisonSetting{answer("", byUndecided, false)}, Blocked: refusal}, want: true},
		"refused beside":             {b: comparisonBody{Settings: []comparisonSetting{answer("/other", byUndecided, false)}, Blocked: refusal}},
		"undecided, no change named": {b: comparisonBody{Settings: []comparisonSetting{answer("", byUndecided, false)}}},
		"a value stays by order": {decided: []places.Setting{{Key: key("/child"), Winner: gone}},
			b: comparisonBody{Settings: []comparisonSetting{answer("/child/inner", byOrder, false)}}, want: true},
		"nothing stays by order": {decided: []places.Setting{{Key: key("/child"), Winner: gone}},
			b: comparisonBody{Settings: []comparisonSetting{answer("/child/inner", byOrder, true)}}},
		"a leave-out inside beats the block": {decided: beats("/child"), want: true},
		"a leave-out inside beats nothing":   {decided: beats("/other")},
	} {
		if _, got := nestedTakenAway(key("/child"), places.Result{Settings: c.decided}, c.b); got != c.want {
			t.Errorf("%s: taken away %v, want %v", name, got, c.want)
		}
	}
}

func comparisonNested(t *testing.T, setting nestedSetting) {
	at, doc, text, rows := setting.at, setting.document, setting.text, setting.rows
	child, grand, other := at+"/child", at+"/child/grand", at+"/other"
	pointers := []string{at, child, grand, other} // each before what is inside it
	key := func(pointer string) places.Key { return places.Key{Document: doc, Pointer: pointer} }
	// What an item row attaches.
	attached := []string{"new", "[new]", "{child: new}", "{$patch: delete}"}

	base := shapeBase(t, "v1.14", setting.kind)
	var mu sync.Mutex
	var counted, ordered, structural, refusedByWrite, unplaced, decidedKeys, changedKeys, refusals int
	var without [3]int // compared only for the lack of the value against the block, of the order, of the row
	emptyApart := map[string]int{}
	notCompared := map[string]int{}
	untold := map[string]int{}
	faults := map[string][]string{}
	count := func(n *int, by int) {
		mu.Lock()
		defer mu.Unlock()
		*n += by
	}
	// against is whether one of texts gives a value at pointer and another a block: a map, which is also
	// what holds a setting inside it. A "$patch: delete" gives neither, a map that only deletes is no
	// block, and nothing or an empty list is no value.
	against := func(texts []places.Text, pointer string) bool {
		var value, block bool
		for _, x := range texts {
			v, ok := readX(t, x.Body, doc), true
			if pointer != at {
				for _, name := range strings.Split(pointer[len(at)+1:], "/") {
					m, _ := v.(map[string]any)
					v, ok = m[name]
					if !ok {
						break
					}
				}
			}
			switch m, is := v.(map[string]any); {
			case is:
				block = block || setsInside(m)
			case ok && !emptyValue(v):
				value = true
			}
		}
		return value && block
	}
	// what a text, finished or one setting of a decision, holds at a pointer: nil for nothing and for a
	// block with content, which the settings inside it tell.
	leaf := func(v any) any {
		if m, ok := v.(map[string]any); ok && len(m) > 0 {
			return nil
		}
		return v
	}
	composedAt := func(x any, pointer string) any {
		if pointer != at {
			for _, name := range strings.Split(pointer[len(at)+1:], "/") {
				x = inside(x, name)
			}
		}
		return leaf(x)
	}
	placeAt := func(r places.Result, pointer string) (places.Setting, any) {
		i := slices.IndexFunc(r.Settings, func(s places.Setting) bool { return s.Key == key(pointer) })
		if i < 0 {
			return places.Setting{}, nil
		}
		s := r.Settings[i]
		if s.Winner.Deletes() {
			return s, nil
		}
		y, err := s.Winner.YAML()
		if err != nil {
			panic(err)
		}
		return s, leaf(decodedYAML(t, y))
	}
	compose := func(texts []places.Text) (any, bool) {
		parts := make([]compile.Part, len(texts))
		for i, x := range texts {
			parts[i] = compile.Part{Text: x.Body, Keys: x.Keys}
		}
		var preview compile.Preview
		c, err := preview.Compose(parts)
		if err != nil {
			return nil, false
		}
		return readX(t, c.Text, doc), true
	}
	same := func(a, b any) bool { return emptyValue(a) && emptyValue(b) || reflect.DeepEqual(a, b) }

	whole := os.Getenv("BW_FULL_TABLES") == "1"
	var cases, taken int
	queue := make(chan int)
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for index := range queue {
				p, next := setting.shapes[index], index
				var shape storedShape
				shape.extra = text(p.own)
				for _, f := range p.fragments {
					if f.text != "" {
						shape.fragments = append(shape.fragments, shapeText{f.layer, text(f.text)})
					}
				}
				// Some of the shapes are no configuration that an import could store.
				parts := []compile.Part{{Text: storedAs(t, base)}}
				if shape.extra != "" {
					parts = append(parts, compile.Part{Text: storedAs(t, shape.extra)})
				}
				var imported compile.Preview
				if _, err := imported.Compose(parts); err != nil {
					count(&refusedByWrite, len(rows)*len(rows))
					continue
				}
				m := shape.build(t, base)
				machineAt, texts, err := storedTexts(m)
				if err != nil {
					t.Error(err)
					continue
				}
				storedPlain := make([]places.Text, len(texts))
				for i, f := range texts {
					storedPlain[i] = f.Text
				}
				storedToday, ok := compose(storedPlain)
				if !ok {
					count(&refusedByWrite, len(rows)*len(rows)) // texts that cannot be stored
					continue
				}
				storedDecided, err := places.Decide(machineAt, nil, storedPlain)
				if err != nil {
					t.Error(err)
					continue
				}
				storedDecided = storedDecided.Lift()
				refusedAround := func(r places.Result, pointer string) (places.Refusal, bool) {
					i := slices.IndexFunc(r.Refusals, func(f places.Refusal) bool {
						return f.Key.Document == doc && (pointer == f.Key.Pointer || strings.HasPrefix(pointer, f.Key.Pointer+"/"))
					})
					if i < 0 {
						return places.Refusal{}, false
					}
					return r.Refusals[i], true
				}
				// byOrder is whether today's order decides the stored setting at, around or inside k.
				byOrder := func(k places.Key) bool {
					return slices.ContainsFunc(storedDecided.Refusals, func(f places.Refusal) bool { return f.Key.Meets(k) }) ||
						slices.ContainsFunc(pointers, func(pointer string) bool {
							_, v := placeAt(storedDecided, pointer)
							return k.Meets(key(pointer)) && !same(v, composedAt(storedToday, pointer))
						})
				}

				// For a clash, where today's order decides is what the configuration read says of the
				// stored cluster (decidedBy order), not the comparison's own reckoning.
				stood, err := readAsPlaces(machineAt, texts)
				if err != nil {
					panic(err)
				}
				orderedAt := stood.opened()

				run := func(all, mine nestedChange, item *nestedItem) {
					next++
					count(&cases, 1)
					if !whole && next%setting.part != 0 {
						return
					}
					count(&taken, 1)
					var waits []waitingRow
					for _, r := range []struct {
						id, place string
						c         nestedChange
					}{{"all", "all", all}, {"mine", "machine", mine}} {
						if r.c.act != "" {
							waits = append(waits, waitingRow{id: r.id, place: r.place, act: r.c.act, key: key(r.c.pointer), text: r.c.text})
						}
					}
					name := fmt.Sprintf("own %q fragments %v all %v machine %v", p.own, p.fragments, all, mine)
					if item != nil {
						name += fmt.Sprintf(" item %+v", *item)
					}
					fault := func(kind, format string, args ...any) {
						mu.Lock()
						defer mu.Unlock()
						faults[kind] = append(faults[kind], name+": "+fmt.Sprintf(format, args...))
					}
					// The write's own checks say which rows there can be.
					changes, admits := []places.Change{}, true
					for _, w := range waits {
						c := places.Change{Act: places.Act(w.act), Key: w.key}
						var value ingest.Unresolved
						if c.Act == places.ActSet {
							if value, err = ingest.Read(strings.NewReader(w.text), ingest.MaxDocument); err != nil {
								panic(fmt.Sprint(name, ": ", err))
							}
						}
						own := &texts[0].Body
						if w.place != "machine" {
							own = nil
						}
						typed, err := admit(w.act, value, "v1.14", w.key, func() ([]places.Key, error) { return nil, nil },
							func() error { return saysHere(own, w.key) })
						if err != nil {
							admits = false
							break
						}
						if c.Act == places.ActSet {
							c.Value = typed.Text
						}
						changes = append(changes, c)
					}
					if !admits {
						count(&refusedByWrite, 1)
						return
					}
					typedRows := len(waits)

					// The fragments after the item: list in today's order, with a new text of the same
					// place in the old one's position, and added what goes on top of them.
					var list, added []places.Text
					for _, f := range texts[1:] {
						list = append(list, f.Text)
					}
					items := waitingItems{heads: map[string]itemHead{}, attach: map[string][]placedText{}, gone: map[string]bool{}}
					for _, f := range texts[1:] {
						items.composed = append(items.composed, f.revision)
					}
					var newText *places.Text // what the item attaches, where it stands
					if item != nil {
						old := texts[item.old]
						r := waitingRow{id: "item", place: item.place, act: "detach", fragment: "f"}
						r.keys = namesOf(old)
						items.gone[old.revision] = true
						if item.x != "" {
							n, err := revisionText("new", storedSource{name: old.name, layer: old.layer, document: text(item.x)})
							if err != nil {
								panic(fmt.Sprint(name, ": ", err))
							}
							n.At = placeOfRow(item.place, "m")
							r.act, r.itemRevision = "attach", "new"
							r.keys = append(r.keys, namesOf(n)...)
							items.attach[r.id] = []placedText{n}
							newText = &n.Text
							items.composed[item.old-1] = "new" // where the version that it replaces stood
						}
						switch {
						case newText != nil && newText.At == old.At:
							list[item.old-1] = *newText
						default:
							list = slices.Delete(list, item.old-1, item.old)
							if newText != nil {
								added = append(added, *newText)
							}
						}
						r.index()
						waits = append(waits, r)
						items.rows = []*waitingRow{&waits[len(waits)-1]}
					}
					b := comparisonBody{Settings: []comparisonSetting{}, Blocked: []comparisonBlocked{}, Compared: new(bool)}
					if err := b.compare(m, "v1.14", waits, items, noReferences); err != nil {
						t.Error(name, err)
						return
					}

					// The texts with the rows in them, edited here, and where each row's text stands.
					baseTexts := append([]places.Text{storedPlain[0]}, list...)
					plain := append(slices.Clone(baseTexts), added...)
					in, noPlace := map[string]int{}, false
					if newText != nil {
						in["item"] = slices.IndexFunc(plain, func(x places.Text) bool { return reflect.DeepEqual(x, *newText) })
					}
					for i, w := range waits[:typedRows] {
						var from ingest.Sanitized
						if w.place == "machine" {
							from = plain[0].Body
						}
						body, unfit, err := places.Edit(from, []places.Change{changes[i]})
						if err != nil {
							panic(fmt.Sprint(name, ": ", err))
						}
						noPlace = noPlace || len(unfit) > 0
						switch {
						case w.place == "machine":
							plain[0].Body, in[w.id] = body, 0
						case len(body.Documents()) > 0:
							in[w.id] = len(plain)
							plain = append(plain, places.Text{At: places.Place{Kind: places.All}, Own: true, Body: body, Keys: map[string]string{}})
						}
					}
					// What today's order gives: of the stored texts after the item, and with the rows too.
					baseToday, baseOK := compose(baseTexts)
					edited, editedOK := compose(append([]places.Text{plain[0]}, list...))
					// Texts that do not compose with the item are not compared, whatever the rows do.
					if !*b.Compared && b.Reason == "not-composed" && b.Unreadable == unreadableChanges {
						_, all := compose(plain)
						if baseOK && editedOK && all {
							fault("not compared", "not-composed, and the texts compose")
							return
						}
						mu.Lock()
						defer mu.Unlock()
						notCompared[fmt.Sprintf("%s %s: after the item %v, with the own rows %v, with all %v",
							b.Reason, b.Unreadable, baseOK, editedOK, all)]++
						return
					}
					// A row that the write takes can still have no place in the stored text.
					if slices.ContainsFunc(b.Blocked, func(x comparisonBlocked) bool { return x.Kind == blockedDoesNotFit }) != noPlace {
						fault("does not fit", "an edit has no place: %v, blocked %v, reason %q", noPlace, b.Blocked, b.Reason)
						return
					}
					if noPlace {
						count(&unplaced, 1)
						return
					}
					// A value against a block at one setting, at or inside which or around which today's order
					// decides and a row stands, is not compared. The first and the third condition are read
					// here from the texts themselves. Where today's order decides, in the stored texts or in
					// what the item leaves of them, is read from the code (readAsPlaces): it is what the
					// configuration read says. alone counts the cases that one condition alone keeps
					// compared.
					var clash bool
					var alone [3]bool
					var afterAt func(places.Key) (int, bool)
					if item != nil {
						after := make([]placedText, len(baseTexts))
						for i, x := range baseTexts {
							after[i] = placedText{Text: x}
						}
						based, err := readAsPlaces(machineAt, after)
						if err != nil {
							panic(fmt.Sprint(name, ": ", err))
						}
						afterAt = based.opened()
					}
					for _, pointer := range pointers {
						_, byToday := orderedAt(key(pointer))
						if !byToday && item != nil {
							_, byToday = afterAt(key(pointer))
						}
						is := [3]bool{against(append(slices.Clone(storedPlain), plain...), pointer), byToday,
							slices.ContainsFunc(waits, func(w waitingRow) bool {
								if w.isItem() {
									return slices.ContainsFunc(w.keys, key(pointer).Meets)
								}
								return w.key.Meets(key(pointer))
							})}
						clash = clash || is[0] && is[1] && is[2]
						for i := range is {
							alone[i] = alone[i] || !is[i] && is[(i+1)%3] && is[(i+2)%3]
						}
					}
					if clash != (b.Reason == "todays-order") {
						fault("clash", "a value against a block %v, compared %v, %q", clash, *b.Compared, b.Reason)
						return
					}
					if clash {
						if b.Unreadable != "" || len(b.Settings) == 0 || slices.ContainsFunc(b.Settings, func(s comparisonSetting) bool { return s.Would != nil || s.Changed != nil }) {
							fault("answered", "%q, %+v", b.Unreadable, b.Settings)
						}
						mu.Lock()
						defer mu.Unlock()
						notCompared[b.Reason]++
						return
					}
					touchesOrder := slices.ContainsFunc(waits, func(w waitingRow) bool {
						keys := []places.Key{w.key}
						if w.isItem() {
							keys = w.keys
						}
						return slices.ContainsFunc(keys, byOrder)
					})
					if !*b.Compared {
						// Where neither an item nor today's order is in the way, an answer is owed. Texts that do
						// not compose are the branch above: not-composed here is a claim that nothing bears out.
						if !touchesOrder && item == nil || b.Reason == "not-composed" {
							fault("not compared", "%s %s", b.Reason, b.Unreadable)
							return
						}
						mu.Lock()
						defer mu.Unlock()
						notCompared[b.Reason+" "+b.Unreadable]++
						return
					}
					count(&counted, 1)
					// Compared for the lack of one condition: a case that is not compared does not count.
					for i := range alone {
						if alone[i] {
							count(&without[i], 1)
						}
					}
					if touchesOrder {
						count(&ordered, 1)
					}
					if item != nil {
						count(&structural, 1)
					}
					decided, err := places.Decide(machineAt, nil, plain)
					if err != nil {
						panic(fmt.Sprint(name, ": ", err))
					}
					decided = decided.Lift()
					// would is absent only where no text says anything at that setting with the changes, and
					// where the machine gets nothing either way, would carries the waiting value.
					written := make([][]places.Side, len(plain))
					for i, x := range plain {
						if written[i], err = places.Written(x); err != nil {
							panic(fmt.Sprint(name, ": ", err))
						}
					}
					acts := []string{}
					for _, w := range waits {
						acts = append(acts, w.act)
					}
					slices.Sort(acts)
					told := func(v *comparedValue) string {
						switch {
						case v == nil:
							return "absent"
						case v.Deleted:
							return "deleted by " + v.DecidedBy
						case v.Value != nil:
							return "a value by " + v.DecidedBy
						}
						return "no value by " + v.DecidedBy
					}
					for _, s := range b.Settings {
						k := places.Key(s.configurationKey)
						var texts []string
						waitingSays := false
						for i, sides := range written {
							for _, side := range sides {
								if side.Key != k || side.Deletes() {
									continue
								}
								form := "a value"
								switch {
								case side.Node.Kind == yaml.MappingNode && !side.Empty():
									continue // a block with content is told by the settings inside it
								case side.Empty():
									form = "an empty one"
								case side.Node.Tag == "!!null":
									form = "a null"
								}
								from := "stored"
								for _, w := range waits {
									if n, holds := in[w.id]; holds && n == i && (w.isItem() || w.act == string(places.ActSet) && within(k, w.key)) {
										from, waitingSays = "waiting", true
									}
								}
								texts = append(texts, from+" "+form)
							}
						}
						slices.Sort(texts)
						texts = slices.Compact(texts)
						place, takenAway := nestedTakenAway(k, decided, b)
						kind := ""
						neither := s.Changed != nil && !*s.Changed && (s.Stored == nil || s.Stored.Deleted)
						carries := s.Would != nil && (s.Would.From != nil && s.Would.From.Waiting ||
							slices.ContainsFunc(slices.Concat(s.Would.Beats, s.Would.Sides, s.Would.Same), func(x configurationSide) bool { return x.Waiting }))
						switch {
						case s.Would == nil && len(texts) > 0 && !takenAway:
							kind = "absent although written"
						case neither && waitingSays && !carries:
							kind = "a waiting value not carried"
						default:
							continue
						}
						form := fmt.Sprintf("%s: at %q, stored %s, would %s, texts %v, places give %s, changes %v",
							kind, strings.TrimPrefix(k.Pointer, at), told(s.Stored), told(s.Would), texts, place, acts)
						mu.Lock()
						if untold[form]++; untold[form] == 1 {
							t.Logf("first of %s: %s", form, name)
						}
						mu.Unlock()
					}
					baseDecided, err := places.Decide(machineAt, nil, baseTexts)
					if err != nil {
						panic(fmt.Sprint(name, ": ", err))
					}
					baseDecided = baseDecided.Lift()

					// The rows that take part in a refusal, in the order of the list.
					sideOf := func(f places.Refusal) string {
						for _, deletes := range []bool{false, true} {
							// The list is by place.
							listOrder := slices.SortedStableFunc(slices.Values(waits), func(a, b waitingRow) int { return strings.Compare(a.place, b.place) })
							for _, w := range listOrder {
								n, holds := in[w.id]
								if holds && w.act != string(places.ActUnset) && slices.ContainsFunc(f.Sides, func(s places.Side) bool {
									return s.Text == n && s.Deletes() == deletes && (w.isItem() || within(s.Key, w.key))
								}) {
									return w.id
								}
							}
						}
						return ""
					}
					// A refusal that the stored places did not have blocks where a row takes part, and
					// where today's order did not decide before. Every other one is that order's.
					blocks := func(f places.Refusal) bool {
						return !slices.ContainsFunc(storedDecided.Refusals, func(o places.Refusal) bool { return o.Key == f.Key && o.Rule == f.Rule }) &&
							(sideOf(f) != "" || !byOrder(f.Key))
					}
					for _, f := range decided.Refusals {
						isBlocked := slices.ContainsFunc(b.Blocked, func(x comparisonBlocked) bool {
							return x.Kind == blockedPlace && x.Settings[0] == configurationKey(f.Key)
						})
						if isBlocked != blocks(f) {
							fault("blocked", "the refusal at %s: blocked %v, want %v", f.Key.Pointer, isBlocked, blocks(f))
							continue
						}
						if isBlocked && !slices.ContainsFunc(b.Settings, func(s comparisonSetting) bool {
							return s.configurationKey == configurationKey(f.Key) && s.Would != nil && s.Would.DecidedBy == byUndecided && *s.Changed
						}) {
							fault("left unsaid", "the refusal at %s is not in the answer", f.Key.Pointer)
						}
					}
					for _, x := range b.Blocked {
						if x.Kind != blockedPlace {
							continue
						}
						count(&refusals, 1)
						i := slices.IndexFunc(decided.Refusals, func(f places.Refusal) bool {
							return f.Key == places.Key(x.Settings[0]) && strings.HasSuffix(x.Message, refusedBy[f.Rule])
						})
						if i < 0 {
							fault("refused", "the places do not refuse %v: %s", x.Settings, x.Message)
							continue
						}
						if want := sideOf(decided.Refusals[i]); x.Change != want {
							fault("blamed", "%v names %q; want %q", x.Settings, x.Change, want)
						}
						if !slices.ContainsFunc(b.Settings, func(s comparisonSetting) bool {
							return s.configurationKey == x.Settings[0] && len(s.Changes) > 0
						}) {
							fault("blocked without a row", "%v", x.Settings)
						}
					}

					listed := map[string]comparisonSetting{}
					for _, s := range b.Settings {
						if s.Document == doc && (s.Pointer == at || strings.HasPrefix(s.Pointer, at+"/")) {
							listed[s.Pointer] = s
						}
					}
					blocked := func(pointer string) bool {
						return slices.ContainsFunc(b.Blocked, func(x comparisonBlocked) bool {
							return slices.ContainsFunc(x.Settings, func(k configurationKey) bool {
								return places.Key(k).Meets(key(pointer))
							})
						})
					}

					today := baseToday
					if !baseOK {
						fault("compared", "the texts after the item do not compose")
						return
					}

					// a. would says what the places give where a change wins, else what today's order gives.
					want, wins := map[string]any{}, map[string]bool{}
					for _, pointer := range pointers {
						if f, ok := refusedAround(decided, pointer); ok {
							if blocks(f) {
								continue
							}
							// Today's order stays; an unset takes its value out of it.
							if !slices.ContainsFunc(waits[:typedRows], func(w waitingRow) bool {
								return w.place == "machine" && w.act == string(places.ActUnset) && w.key.Meets(f.Key)
							}) {
								want[pointer] = composedAt(today, pointer)
								continue
							}
							if !editedOK {
								fault("compared", "the texts with the unset do not compose")
								return
							}
							want[pointer] = composedAt(edited, pointer)
							continue
						}
						s, v := placeAt(decided, pointer)
						was, before := placeAt(baseDecided, pointer)
						typed := slices.ContainsFunc(waits[:typedRows], func(w waitingRow) bool {
							n, holds := in[w.id]
							return holds && s.Winner.Text == n && s.Winner.Node != nil && within(s.Winner.Key, w.key)
						})
						appended := len(added) > 0 && s.Winner.Node != nil && s.Winner.Text == in["item"]
						ownIn := func(s places.Setting) bool {
							own := func(x places.Side) bool { return x.Node != nil && x.Text == 0 }
							return own(s.Winner) || slices.ContainsFunc(s.Beats, own) || slices.ContainsFunc(s.Same, own)
						}
						// A typed leave-out or a newly attached delete that wins takes all that is at and inside
						// its setting.
						left := v == nil && slices.ContainsFunc(decided.Settings, func(o places.Setting) bool {
							k := o.Key.Pointer
							return o.Key.Document == doc && (pointer == k || strings.HasPrefix(pointer, k+"/")) && o.Winner.Deletes() &&
								slices.ContainsFunc(waits, func(w waitingRow) bool {
									n, holds := in[w.id]
									return holds && o.Winner.Text == n && (w.isItem() && len(added) > 0 ||
										w.act == string(places.ActLeaveOut) && within(o.Winner.Key, w.key))
								})
						})
						wins[pointer] = typed || appended || left || !reflect.DeepEqual(v, before) || ownIn(was) && !ownIn(s)
						if wins[pointer] {
							want[pointer] = v
						} else {
							want[pointer] = composedAt(today, pointer)
						}
					}
					// A value that wins takes what is inside it, and one that wins inside makes a block.
					for i, pointer := range pointers {
						for _, in := range pointers[i+1:] {
							if !strings.HasPrefix(in, pointer+"/") {
								continue
							}
							if wins[pointer] && !emptyValue(want[pointer]) {
								want[in] = nil
							}
							if wins[in] && want[in] != nil {
								want[pointer] = nil
							}
						}
					}

					// A leave-out that wins, with nothing staying inside its setting, is listed as one.
					for _, s := range decided.Settings {
						k := s.Key
						stays := slices.ContainsFunc(decided.Settings, func(o places.Setting) bool {
							return o.Key.Document == doc && strings.HasPrefix(o.Key.Pointer, k.Pointer+"/") && !o.Winner.Deletes()
						})
						if k.Document != doc || !s.Winner.Deletes() || stays || blocked(k.Pointer) || byOrder(k) ||
							!slices.ContainsFunc(waits, func(w waitingRow) bool { return w.key == k && w.act == string(places.ActLeaveOut) }) {
							continue
						}
						if l, ok := listed[k.Pointer]; !ok || l.Would == nil || !l.Would.Deleted {
							fault("left out", "%s is not listed as left out", k.Pointer)
						}
					}

					for _, pointer := range pointers {
						if blocked(pointer) {
							continue
						}
						var got any
						s, ok := listed[pointer]
						if ok && s.Would != nil && s.Would.Value != nil {
							got = leaf(decodedYAML(t, *s.Would.Value))
						}
						given := want[pointer]
						// A setting that no row meets is not listed, and then there is nothing to read.
						met := ok || slices.ContainsFunc(waits, func(w waitingRow) bool {
							k := key(pointer)
							if w.isItem() {
								return slices.ContainsFunc(w.keys, k.Meets)
							}
							return w.key.Meets(k)
						})
						if !met {
							if !same(given, composedAt(storedToday, pointer)) {
								fault("unlisted", "%s is not listed, and changes to %#v", pointer, given)
							}
							continue
						}
						// Nothing and an empty block or list are read as one value here, though Talos does not always
						// take them as equal: at an empty block `would` can say nothing where the composition of the
						// texts holds one, and the other way round, and a save writes what `would` says. The cases at
						// a setting that a row names are counted, and their number is asserted.
						if emptyValue(given) && emptyValue(got) {
							// A block with a value inside it has none of its own here, and is not counted.
							holds := slices.ContainsFunc(pointers, func(in string) bool { return strings.HasPrefix(in, pointer+"/") && want[in] != nil })
							if !holds && !reflect.DeepEqual(got, given) && slices.ContainsFunc(waits, func(w waitingRow) bool { return w.key.Pointer == pointer }) {
								writes := item != nil && strings.Contains(item.x, "{}") ||
									slices.ContainsFunc(waits, func(w waitingRow) bool { return strings.Contains(w.text, "{}") })
								kind := fmt.Sprintf("would %#v, composed %#v, a change writes {}: %v", got, given, writes)
								mu.Lock()
								if emptyApart[kind]++; emptyApart[kind] == 1 {
									t.Logf("first of %s: %s at %s", kind, name, pointer)
								}
								mu.Unlock()
							}
							given, got = nil, nil
						}
						count(&decidedKeys, 1)
						if !reflect.DeepEqual(got, given) {
							fault("would", "%s would be %#v, want %#v", pointer, got, given)
							continue
						}
						// b. changed is true exactly where what the machine gets differs.
						if len(b.Blocked) > 0 {
							continue
						}
						was := composedAt(storedToday, pointer)
						a, z := was, given
						if emptyValue(a) {
							a = nil
						}
						if emptyValue(z) {
							z = nil
						}
						// A block with content on either side and no value is told by the settings inside it.
						full := func(x any) bool {
							v := x
							if pointer != at {
								for _, name := range strings.Split(pointer[len(at)+1:], "/") {
									v = inside(v, name)
								}
							}
							m, ok := v.(map[string]any)
							return ok && len(m) > 0
						}
						if full(storedToday) && z == nil {
							continue
						}
						differs := !reflect.DeepEqual(a, z)
						said := ok && s.Changed != nil && *s.Changed
						count(&changedKeys, 1)
						if said != differs {
							fault("changed", "%s changed %v, the machine gets %#v then %#v", pointer, said, a, z)
						}
					}
				}

				for n := range len(rows) * len(rows) {
					run(rows[n/len(rows)], rows[n%len(rows)], nil)
				}
				// The item rows: a new text of the name at the old one's place, one at another place, and
				// a detach, each alone and beside one typed row.
				for old := 1; old < len(texts); old++ {
					here := map[places.Kind]string{places.All: "all", places.Role: "worker", places.One: "machine"}[texts[old].At.Kind]
					there := map[string]string{"all": "machine", "worker": "all", "machine": "all"}[here]
					cases := []nestedItem{{old: old}}
					for _, x := range attached {
						cases = append(cases, nestedItem{old, x, here}, nestedItem{old, x, there})
					}
					for _, c := range cases {
						for _, mine := range rows {
							run(nestedChange{}, mine, &c)
						}
					}
				}
			}
		})
	}
	for i := range setting.shapes {
		queue <- i
	}
	close(queue)
	wg.Wait()
	t.Logf("ran %d of %d cases; compared for the lack of one condition: %v", taken, cases, without)
	total := 0
	for _, form := range slices.Sorted(maps.Keys(untold)) {
		total += untold[form]
		t.Logf("UNTOLD %d x %s", untold[form], form)
	}
	if total > 0 {
		t.Errorf("untold: %d settings in %d forms", total, len(untold))
	}
	for kind, all := range faults {
		slices.Sort(all)
		t.Errorf("%s: %d cases, the first:\n%s", kind, len(all), strings.Join(all[:min(5, len(all))], "\n"))
	}
	if !whole {
		if counted == 0 || ordered == 0 || structural == 0 {
			t.Errorf("the part compares nothing of a kind: %d, %d at today's order, %d with an item row", counted, ordered, structural)
		}
		// A change of the shapes or rows moves the part: it can then miss a condition of a clash.
		if slices.Contains(without[:], 0) {
			t.Errorf("the part compares nothing for the lack of one condition: %v", without)
		}
		for reason, n := range notCompared {
			if _, known := setting.notCompared[reason]; !known {
				t.Errorf("not compared, %s: %d cases, a reason that the table does not know", reason, n)
			}
		}
		return
	}

	t.Logf("compared %d, of those %d at a setting that today's order decides and %d with an item row; refused by the write or not storable %d, with a row that has no place %d; %d settings for would, %d for changed, %d refusals",
		counted, ordered, structural, refusedByWrite, unplaced, decidedKeys, changedKeys, refusals)
	for _, reason := range slices.Sorted(maps.Keys(notCompared)) {
		t.Logf("not compared, %s: %d", reason, notCompared[reason])
	}
	for i, n := range []int{counted, ordered, structural, decidedKeys, changedKeys, refusals} {
		if n < setting.enough[i] {
			t.Errorf("too few cases, count %d: %d", i, n)
		}
	}
	// Each of the three conditions of a clash keeps cases compared.
	if without != setting.without {
		t.Errorf("compared for the lack of one condition: %v, want %v", without, setting.without)
	}
	if !maps.Equal(emptyApart, setting.emptyApart) {
		t.Errorf("nothing against an empty block at a setting that a row names: %#v, want %#v", emptyApart, setting.emptyApart)
	}
	// Every reason that the table accepts, with how often.
	if !maps.Equal(notCompared, setting.notCompared) {
		t.Errorf("not compared: %#v, want %#v", notCompared, setting.notCompared)
	}
}

func decodedYAML(t *testing.T, text string) (out any) {
	if err := yaml.Unmarshal([]byte(text), &out); err != nil {
		t.Error(err)
	}
	return out
}

// setsInside is whether a map is a block that gives something: empty, or with more than deletes in it.
func setsInside(m map[string]any) bool {
	if m["$patch"] != nil {
		return false
	}
	for _, v := range m {
		if inner, ok := v.(map[string]any); !ok || setsInside(inner) {
			return true
		}
	}
	return len(m) == 0
}

// emptyValue is nothing, or a block or a list with nothing in it.
func emptyValue(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case map[string]any:
		return len(v) == 0
	case []any:
		return len(v) == 0
	}
	return false
}

// readX is what a finished text holds at X of TestComparisonNested: in the document of the kind, "" for
// the machine configuration.
func readX(t *testing.T, s ingest.Sanitized, kind string) any {
	for in := yaml.NewDecoder(strings.NewReader(string(s.Documents()))); ; {
		var doc struct {
			Kind          string
			Configuration map[string]any
			Machine       struct {
				Kubelet struct {
					ExtraConfig map[string]any `yaml:"extraConfig"`
				} `yaml:"kubelet"`
			} `yaml:"machine"`
		}
		if err := in.Decode(&doc); err != nil {
			if !errors.Is(err, io.EOF) {
				t.Error(err)
			}
			return nil
		}
		if doc.Kind != kind {
			continue
		}
		if kind == "" {
			return doc.Machine.Kubelet.ExtraConfig["X"]
		}
		return doc.Configuration["X"]
	}
}

func inside(v any, name string) any {
	m, _ := v.(map[string]any)
	return m[name]
}
