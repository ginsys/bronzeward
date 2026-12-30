package api

import (
	"fmt"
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

// TestComparisonNested: whatever stands at a setting and inside it, in the texts and in the rows, the
// comparison says what the places decide for the edited texts and what Talos would write differently, and
// a refusal names the first row that takes part. Where a row meets a setting that today's order decides,
// nothing is compared. All are read here with no help from the comparison.
func TestComparisonNested(t *testing.T) {
	const at, child, other = "/machine/kubelet/extraConfig/X", "/machine/kubelet/extraConfig/X/child", "/machine/kubelet/extraConfig/X/other"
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

	base := shapeBase(t, "v1.14", machine.TypeWorker)
	var mu sync.Mutex
	var counted, refusedByWrite, todaysOrder, besideIt, decidedKeys, talosKeys, unplaced, refusals int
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
		for _, weaker := range []string{"", "{child: old}", "{child: {grand: old}}"} {
			for _, two := range [][2]string{{"old", "other"}, {"[old]", "[other]"}, {"{$patch: delete}", "other"},
				{"{child: old}", "{child: other}"}, {"{child: [old]}", "{child: [other]}"}, {"{}", "{$patch: delete}"},
				{"{child: old}", "{child: {$patch: delete}}"}, {"{child: old}", "{$patch: delete}"}, {"old", "{child: old}"}} {
				shapes = append(shapes, stored{own, []shapeText{{"cluster", weaker}, {"role", two[0]}, {"role", two[1]}}})
			}
		}
	}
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
				read, err := readAsPlaces(machineAt, texts)
				if err != nil || read.unread != "" {
					count(&refusedByWrite, len(rows)*len(rows)) // texts that cannot be stored
					continue
				}
				// Each stored refusal is a setting that today's order decides.
				for _, f := range read.decided.Lift().Refusals {
					if _, ok := read.by[f.Key]; !ok {
						t.Errorf("own %q fragments %v: the refusal at %s is not decided by today's order", p.own, p.fragments, f.Key.Pointer)
					}
				}
				// What the read of the stored machine answers by today's order, not by the rules of places.
				answered := placedAnswer{texts: texts}
				if !answered.mark(0) {
					t.Error("the own text cannot be read")
					continue
				}
				settings, err := answered.settings(read)
				if err != nil {
					t.Error(err)
					continue
				}
				var byToday []places.Key
				for _, s := range settings {
					if s.DecidedBy != byPlace {
						byToday = append(byToday, places.Key(s.configurationKey))
					}
				}
				for n := range len(rows) * len(rows) {
					all, mine := rows[n/len(rows)], rows[n%len(rows)]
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
					fault := func(kind, format string, args ...any) {
						mu.Lock()
						defer mu.Unlock()
						faults[kind] = append(faults[kind], name+": "+fmt.Sprintf(format, args...))
					}
					// The write's own checks say which rows there can be.
					changes, taken := []places.Change{}, true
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
							taken = false
							break
						}
						if c.Act == places.ActSet {
							c.Value = typed.Text
						}
						changes = append(changes, c)
					}
					if !taken {
						count(&refusedByWrite, 1)
						continue
					}
					b := comparisonBody{Settings: []comparisonSetting{}, Blocked: []comparisonBlocked{}, Compared: new(bool)}
					if err := b.compare(m, "v1.14", waits, waitingItems{}, noReferences); err != nil {
						t.Error(name, err)
						continue
					}
					// Where a row meets a setting that today's order decides, that is all the answer says.
					var open []places.Key
					for _, k := range byToday {
						if slices.ContainsFunc(waits, func(w waitingRow) bool { return w.key.Meets(k) }) {
							open = append(open, k)
						}
					}
					if len(open) > 0 {
						count(&todaysOrder, 1)
						listed := func(k places.Key) bool {
							return slices.ContainsFunc(b.Settings, func(s comparisonSetting) bool { return s.configurationKey == configurationKey(k) })
						}
						// Each open setting of the stored answer that a row meets is listed, and beside them only a key at
						// which the read found today's order.
						if *b.Compared || b.Reason != unreadTodaysOrder || len(b.Blocked) != 0 ||
							slices.ContainsFunc(open, func(k places.Key) bool { return !listed(k) }) ||
							slices.ContainsFunc(b.Settings, func(s comparisonSetting) bool {
								k := places.Key(s.configurationKey)
								_, found := read.by[k]
								return !found && !slices.Contains(open, k) || len(s.Changes) == 0 || s.Would != nil || s.Changed != nil
							}) {
							fault("today's order", "compared %v, reason %q, settings %+v", *b.Compared, b.Reason, b.Settings)
						}
						continue
					}
					// The texts with the rows in them, edited here, and where each row's text stands.
					plain := []places.Text{texts[0].Text}
					for _, f := range texts[1:] {
						plain = append(plain, f.Text)
					}
					in, noPlace := map[string]int{}, false
					for i, w := range waits {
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
					// A row that the write takes can still have no place in the stored text.
					if slices.ContainsFunc(b.Blocked, func(x comparisonBlocked) bool { return x.Kind == blockedDoesNotFit }) != noPlace {
						fault("does not fit", "an edit has no place: %v, blocked %v", noPlace, b.Blocked)
						continue
					}
					if noPlace {
						count(&unplaced, 1)
						continue
					}
					count(&counted, 1)
					if len(byToday) > 0 {
						count(&besideIt, 1)
					}
					if !*b.Compared {
						fault("not compared", "%s %s", b.Reason, b.Unreadable)
						continue
					}
					decided, err := places.Decide(machineAt, nil, plain)
					if err != nil {
						panic(fmt.Sprint(name, ": ", err))
					}
					decided = decided.Lift()

					// A refusal names the first row whose value or leave-out takes part, else none.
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
						want := ""
						for _, deletes := range []bool{false, true} {
							for _, w := range waits { // "all" before "mine", the order of the answer
								n, holds := in[w.id]
								if want == "" && holds && w.act != string(places.ActUnset) && slices.ContainsFunc(decided.Refusals[i].Sides, func(s places.Side) bool {
									return s.Text == n && s.Deletes() == deletes && within(s.Key, w.key)
								}) {
									want = w.id
								}
							}
						}
						if x.Change != want {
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
					// A leave-out that wins, with nothing staying inside its setting, is listed as one.
					for _, s := range decided.Settings {
						k := s.Key
						stays := slices.ContainsFunc(decided.Settings, func(o places.Setting) bool {
							return o.Key.Document == "" && strings.HasPrefix(o.Key.Pointer, k.Pointer+"/") && !o.Winner.Deletes()
						})
						if k.Document != "" || !s.Winner.Deletes() || stays || blocked(k.Pointer) ||
							!slices.ContainsFunc(waits, func(w waitingRow) bool { return w.key == k && w.act == string(places.ActLeaveOut) }) {
							continue
						}
						if l, ok := listed[k.Pointer]; !ok || l.Would == nil || !l.Would.Deleted {
							fault("left out", "%s is not listed as left out", k.Pointer)
						}
					}

					// a. would says at each setting what the places give, or the setting is blocked.
					want := map[string]any{}
					for _, s := range decided.Settings {
						k := s.Key
						if k.Document != "" || k.Pointer != at && !strings.HasPrefix(k.Pointer, at+"/") || s.Winner.Deletes() {
							continue
						}
						y, err := s.Winner.YAML()
						if err != nil {
							panic(fmt.Sprint(name, ": ", err))
						}
						want[k.Pointer] = decodedYAML(t, y)
					}
					// Each refusal that the rows bring is in the answer, blocked and undecided.
					for _, f := range decided.Refusals {
						if slices.ContainsFunc(read.decided.Lift().Refusals, func(o places.Refusal) bool { return o.Key == f.Key }) {
							continue
						}
						blockedThere := slices.ContainsFunc(b.Blocked, func(x comparisonBlocked) bool {
							return x.Kind == blockedPlace && x.Settings[0] == configurationKey(f.Key)
						})
						if !blockedThere || !slices.ContainsFunc(b.Settings, func(s comparisonSetting) bool {
							return s.configurationKey == configurationKey(f.Key) && s.Would != nil && s.Would.DecidedBy == byUndecided && *s.Changed
						}) {
							fault("left unsaid", "the refusal at %s is not in the answer", f.Key.Pointer)
						}
					}

					// A setting that today's order decides, which no row meets here, stays as it is stored.
					open = byToday
					stays := func(pointer string) bool {
						return slices.ContainsFunc(open, func(k places.Key) bool { return k.Meets(places.Key{Pointer: pointer}) })
					}
					for _, s := range b.Settings {
						if slices.Contains(open, places.Key{Document: s.Document, Pointer: s.Pointer}) && s.Changed != nil && *s.Changed {
							fault("stays", "%s is changed with no row at it", s.Pointer)
						}
					}
					for _, pointer := range []string{at, child, other} {
						if blocked(pointer) || stays(pointer) {
							continue
						}
						var got any
						if s, ok := listed[pointer]; ok && s.Would != nil && s.Would.Value != nil {
							got = decodedYAML(t, *s.Would.Value)
						}
						given := want[pointer]
						// An empty block or list is nothing, unless a row names its setting.
						named := slices.ContainsFunc(waits, func(w waitingRow) bool { return w.key.Pointer == pointer })
						if !named && emptyValue(given) && emptyValue(got) || want[child] != nil && pointer == at && emptyValue(given) && emptyValue(got) {
							given, got = nil, nil
						}
						count(&decidedKeys, 1)
						if !reflect.DeepEqual(got, given) {
							fault("would", "%s would be %#v, the places give %#v", pointer, got, given)
						}
					}

					// b. changed is true exactly where what Talos writes differs.
					if len(b.Blocked) > 0 || len(decided.Refusals) > 0 {
						continue
					}
					written, keys, err := decided.WriteOut()
					if err != nil {
						panic(fmt.Sprint(name, ": ", err))
					}
					var preview compile.Preview
					after, err := preview.Compose([]compile.Part{{Text: written, Keys: keys}})
					if err != nil {
						fault("not composed", "%v", err)
						continue
					}
					was, is := extraX(t, read.composed.Text), extraX(t, after.Text)
					for _, pointer := range []string{at, child, other} {
						if stays(pointer) {
							continue
						}
						a, b := was, is
						switch pointer {
						case child:
							a, b = inside(was, "child"), inside(is, "child")
						case other:
							a, b = inside(was, "other"), inside(is, "other")
						}
						// A block with content on either side and no value is told by the settings inside it.
						block := func(v any) bool { m, ok := v.(map[string]any); return ok && len(m) > 0 }
						if pointer == at && (block(a) && (block(b) || emptyValue(b)) || block(b) && emptyValue(a)) {
							continue
						}
						if emptyValue(a) {
							a = nil
						}
						if emptyValue(b) {
							b = nil
						}
						differs := !reflect.DeepEqual(a, b)
						s, ok := listed[pointer]
						said := ok && s.Changed != nil && *s.Changed
						count(&talosKeys, 1)
						if said != differs {
							fault("changed", "%s changed %v, Talos writes %#v then %#v", pointer, said, a, b)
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

	t.Logf("compared %d, of those beside a setting that today's order decides %d; not compared for that reason %d, refused by the write or not storable %d, with a row that has no place %d; %d settings against the places, %d against Talos, %d refusals",
		counted, besideIt, todaysOrder, refusedByWrite, unplaced, decidedKeys, talosKeys, refusals)
	if counted < 900 || todaysOrder < 900 || besideIt < 40 || decidedKeys < 1500 || talosKeys < 1200 || refusals < 100 {
		t.Errorf("too few cases: the table runs nearly empty")
	}
	for kind, all := range faults {
		slices.Sort(all)
		t.Errorf("%s: %d cases, the first:\n%s", kind, len(all), strings.Join(all[:min(3, len(all))], "\n"))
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
