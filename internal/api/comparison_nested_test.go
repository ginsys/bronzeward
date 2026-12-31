package api

import (
	"fmt"
	"maps"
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

// TestComparisonNested: whatever stands at a setting and inside it, in the texts, in the rows and in what
// an item row attaches and takes away, the comparison says what the places decide where a change wins and
// what today's order gives everywhere else, and a refusal names the first row that takes part. All that is
// read here with places.Decide and the composition alone, with no help from the comparison.
func TestComparisonNested(t *testing.T) {
	const at = "/machine/kubelet/extraConfig/X"
	const child, grand, other = at + "/child", at + "/child/grand", at + "/other"
	pointers := []string{at, child, grand, other} // each before what is inside it
	text := func(x string) string {
		if x == "" {
			return ""
		}
		return "version: v1alpha1\nmachine:\n  kubelet: {extraConfig: {X: " + x + "}}\n"
	}
	// Nothing, a value, a list, an empty block, a block with content, a leave-out.
	stands := []string{"", "old", "[old]", "{}", "{child: old}", "{$patch: delete}",
		"{child: [old]}", "{child: {}}", "{child: {$patch: delete}}"}
	type change struct{ act, pointer, text string }
	rows := []change{{}, {"set", at, "new"}, {"set", at, "[new]"}, {"set", at, "{}"}, {"set", at, "{child: new}"},
		{"unset", at, ""}, {"leave-out", at, ""}, {"set", child, "new"}, {"set", child, "[new]"}, {"set", child, "{}"},
		{"set", child, "{grand: new}"}, {"unset", child, ""}, {"leave-out", child, ""}, {"set", other, "new"}}
	// What an item row attaches.
	attached := []string{"new", "[new]", "{child: new}", "{$patch: delete}"}

	base := shapeBase(t, "v1.14", machine.TypeWorker)
	var mu sync.Mutex
	var counted, ordered, structural, refusedByWrite, unplaced, decidedKeys, changedKeys, refusals int
	emptyApart := map[string]int{}
	notCompared := map[string]int{}
	faults := map[string][]string{}
	count := func(n *int, by int) {
		mu.Lock()
		defer mu.Unlock()
		*n += by
	}
	type stored struct {
		own       string
		fragments []shapeText // the values of X, not yet texts
	}
	var shapes []stored
	for _, own := range stands {
		for _, f := range stands {
			shapes = append(shapes, stored{own, []shapeText{{"cluster", f}}})
		}
	}
	// Two fragments at one place that can differ, over nothing or over something weaker.
	for _, own := range []string{"", "old", "{child: old}", "{$patch: delete}"} {
		for _, weaker := range []string{"", "{}", "{child: old}", "{child: {grand: old}}"} {
			for _, two := range [][2]string{{"old", "other"}, {"[old]", "[other]"}, {"{$patch: delete}", "other"},
				{"{child: old}", "{child: other}"}, {"{child: [old]}", "{child: [other]}"}, {"{}", "{$patch: delete}"},
				{"{child: old}", "{child: {$patch: delete}}"}, {"{child: old}", "{$patch: delete}"}, {"old", "{child: old}"}} {
				shapes = append(shapes, stored{own, []shapeText{{"cluster", weaker}, {"role", two[0]}, {"role", two[1]}}})
			}
		}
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
		i := slices.IndexFunc(r.Settings, func(s places.Setting) bool { return s.Key == places.Key{Pointer: pointer} })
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
		return extraX(t, c.Text), true
	}
	same := func(a, b any) bool { return emptyValue(a) && emptyValue(b) || reflect.DeepEqual(a, b) }

	queue := make(chan stored)
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for p := range queue {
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
						return f.Key.Document == "" && (pointer == f.Key.Pointer || strings.HasPrefix(pointer, f.Key.Pointer+"/"))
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
							return k.Meets(places.Key{Pointer: pointer}) && !same(v, composedAt(storedToday, pointer))
						})
				}

				run := func(all, mine change, item *nestedItem) {
					var waits []waitingRow
					for _, r := range []struct {
						id, place string
						c         change
					}{{"all", "all", all}, {"mine", "machine", mine}} {
						if r.c.act != "" {
							waits = append(waits, waitingRow{id: r.id, place: r.place, act: r.c.act, key: places.Key{Pointer: r.c.pointer}, text: r.c.text})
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
					items := waitingItems{heads: map[string]itemHead{}, attach: map[string]placedText{}, gone: map[string]bool{}}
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
							items.attach[r.id] = n
							newText = &n.Text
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
						if _, all := compose(plain); baseOK && editedOK && all {
							fault("not compared", "not-composed, and the texts compose")
							return
						}
						mu.Lock()
						defer mu.Unlock()
						notCompared[b.Reason+" "+b.Unreadable]++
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
						if s.Document == "" && (s.Pointer == at || strings.HasPrefix(s.Pointer, at+"/")) {
							listed[s.Pointer] = s
						}
					}
					blocked := func(pointer string) bool {
						return slices.ContainsFunc(b.Blocked, func(x comparisonBlocked) bool {
							return slices.ContainsFunc(x.Settings, func(k configurationKey) bool {
								return places.Key(k).Meets(places.Key{Pointer: pointer})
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
							return o.Key.Document == "" && (pointer == k || strings.HasPrefix(pointer, k+"/")) && o.Winner.Deletes() &&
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
							return o.Key.Document == "" && strings.HasPrefix(o.Key.Pointer, k.Pointer+"/") && !o.Winner.Deletes()
						})
						if k.Document != "" || !s.Winner.Deletes() || stays || blocked(k.Pointer) || byOrder(k) ||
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
							k := places.Key{Pointer: pointer}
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
					here := map[places.Kind]string{places.All: "all", places.Role: "worker"}[texts[old].At.Kind]
					there := map[string]string{"all": "machine", "worker": "all"}[here]
					cases := []nestedItem{{old: old}}
					for _, x := range attached {
						cases = append(cases, nestedItem{old, x, here}, nestedItem{old, x, there})
					}
					for _, c := range cases {
						for _, mine := range rows {
							run(change{}, mine, &c)
						}
					}
				}
			}
		})
	}
	for _, s := range shapes {
		queue <- s
	}
	close(queue)
	wg.Wait()

	t.Logf("compared %d, of those %d at a setting that today's order decides and %d with an item row; refused by the write or not storable %d, with a row that has no place %d; %d settings for would, %d for changed, %d refusals",
		counted, ordered, structural, refusedByWrite, unplaced, decidedKeys, changedKeys, refusals)
	for _, reason := range slices.Sorted(maps.Keys(notCompared)) {
		t.Logf("not compared, %s: %d", reason, notCompared[reason])
	}
	if counted < 2000 || ordered < 900 || structural < 1000 || decidedKeys < 1500 || changedKeys < 1200 || refusals < 100 {
		t.Errorf("too few cases: the table runs nearly empty")
	}
	want := map[string]int{
		"would <nil>, composed map[string]interface {}{}, a change writes {}: false": 10,
		"would <nil>, composed map[string]interface {}{}, a change writes {}: true":  43,
		"would map[string]interface {}{}, composed <nil>, a change writes {}: false": 26,
	}
	if !maps.Equal(emptyApart, want) {
		t.Errorf("nothing against an empty block at a setting that a row names: %#v, want %#v", emptyApart, want)
	}
	// Every reason that the table accepts, with how often.
	reasons := map[string]int{"not-composed changes": 3845}
	if !maps.Equal(notCompared, reasons) {
		t.Errorf("not compared: %#v, want %#v", notCompared, reasons)
	}
	for kind, all := range faults {
		slices.Sort(all)
		t.Errorf("%s: %d cases, the first:\n%s", kind, len(all), strings.Join(all[:min(5, len(all))], "\n"))
	}
}

func decodedYAML(t *testing.T, text string) (out any) {
	if err := yaml.Unmarshal([]byte(text), &out); err != nil {
		t.Error(err)
	}
	return out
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

// extraX is what a machine configuration holds at the setting of TestComparisonNested.
func extraX(t *testing.T, s ingest.Sanitized) any {
	var doc struct {
		Machine struct {
			Kubelet struct {
				ExtraConfig map[string]any `yaml:"extraConfig"`
			} `yaml:"kubelet"`
		} `yaml:"machine"`
	}
	if err := yaml.NewDecoder(strings.NewReader(string(s.Documents()))).Decode(&doc); err != nil {
		t.Error(err)
	}
	return doc.Machine.Kubelet.ExtraConfig["X"]
}

func inside(v any, name string) any {
	m, _ := v.(map[string]any)
	return m[name]
}
