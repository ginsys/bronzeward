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
// comparison says what the places decide for the edited texts and what Talos would write differently.
// Both are read here with no help from the comparison.
func TestComparisonNested(t *testing.T) {
	const at, child = "/machine/kubelet/extraConfig/X", "/machine/kubelet/extraConfig/X/child"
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
		{"set", child, "{grand: new}"}, {"unset", child, ""}, {"leave-out", child, ""}}

	base := shapeBase(t, "v1.14", machine.TypeWorker)
	var mu sync.Mutex
	var counted, refusedByWrite, undecidedToday, decidedKeys, talosKeys, unplaced int
	faults := map[string][]string{}
	count := func(n *int, by int) {
		mu.Lock()
		defer mu.Unlock()
		*n += by
	}
	type pair struct{ own, fragment int }
	pairs := make(chan pair)
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for p := range pairs {
				var shape storedShape
				shape.extra = text(stands[p.own])
				if f := text(stands[p.fragment]); f != "" {
					shape.fragments = []shapeText{{"cluster", f}}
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
					name := fmt.Sprintf("own %q fragment %q all %v machine %v", stands[p.own], stands[p.fragment], all, mine)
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
					if len(read.by) > 0 {
						count(&undecidedToday, 1)
						continue
					}
					b := comparisonBody{Settings: []comparisonSetting{}, Blocked: []comparisonBlocked{}, Compared: new(bool)}
					if err := b.compare(m, "v1.14", waits, noReferences); err != nil {
						t.Error(name, err)
						continue
					}
					// The texts with the rows in them, edited here.
					plain := []places.Text{texts[0].Text}
					for _, f := range texts[1:] {
						plain = append(plain, f.Text)
					}
					noPlace := false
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
							plain[0].Body = body
						case len(body.Documents()) > 0:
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
					if !*b.Compared {
						fault("not compared", "%s %s", b.Reason, b.Unreadable)
						continue
					}
					decided, err := places.Decide(machineAt, nil, plain)
					if err != nil {
						panic(fmt.Sprint(name, ": ", err))
					}
					decided = decided.Lift()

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
					for _, x := range b.Blocked {
						if x.Change == "" {
							fault("blocked without a row", "%v", x.Settings)
						}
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
					for _, pointer := range []string{at, child} {
						if blocked(pointer) {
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
					for _, pointer := range []string{at, child} {
						a, b := was, is
						if pointer == child {
							a, b = inside(was), inside(is)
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
	for own := range stands {
		for fragment := range stands {
			pairs <- pair{own, fragment}
		}
	}
	close(pairs)
	wg.Wait()

	t.Logf("compared %d, refused by the write or not storable %d, decided by today's order %d, with a row that has no place %d; %d settings against the places, %d against Talos",
		counted, refusedByWrite, undecidedToday, unplaced, decidedKeys, talosKeys)
	if counted < 900 || decidedKeys < 1500 || talosKeys < 1200 {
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

func inside(v any) any {
	m, _ := v.(map[string]any)
	return m["child"]
}
