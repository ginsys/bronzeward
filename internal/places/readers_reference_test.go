package places

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// The readers as they were: each walks all settings for each key that it is asked. The readers of today
// build a lookup once and are held to these.

func (r Result) sidesBefore(k Key) []Side {
	var out []Side
	take := func(sides ...Side) {
		for _, s := range sides {
			if s.about(k) && !slices.ContainsFunc(out, func(o Side) bool { return o.Text == s.Text && o.Key == s.Key && o.Says(s) }) {
				out = append(out, s)
			}
		}
	}
	for _, s := range r.Settings {
		take(s.Winner)
		take(s.Beats...)
		take(s.Same...)
	}
	for _, f := range r.Refusals {
		take(f.Sides...)
		take(f.Beside...)
	}
	slices.SortStableFunc(out, func(a, b Side) int { return cmp.Or(cmp.Compare(a.Text, b.Text), a.Key.compare(b.Key)) })
	return out
}

func (r Result) speaksBefore(k Key) (says, refused bool) {
	refused = slices.ContainsFunc(r.Refusals, func(f Refusal) bool { return k.meets(f.Key) })
	return refused || slices.ContainsFunc(r.Settings, func(s Setting) bool { return s.Winner.about(k) }), refused
}

func (r Result) givesBefore(k Key, whole Result) bool {
	var given []Side
	for _, s := range r.Settings {
		given = append(given, s.Winner)
	}
	for _, f := range r.Refusals {
		given = append(given, f.Sides...)
	}
	return !slices.ContainsFunc(whole.Settings, func(s Setting) bool {
		return k.meets(s.Key) && !slices.ContainsFunc(given, func(g Side) bool { return g.Key == s.Key && g.value == s.Winner.value })
	})
}

func (r Result) takeAllBefore(keys []Key, other Result) Result {
	taken, around := map[Key]bool{}, map[Key]bool{}
	for _, k := range keys {
		taken[k] = true
		for b := range k.blocks() {
			around[b] = true
		}
	}
	meets := func(k Key) bool {
		if taken[k] || around[k] {
			return true
		}
		for b := range k.blocks() {
			if taken[b] {
				return true
			}
		}
		return false
	}
	out := Result{texts: slices.Concat(r.texts, other.texts), heads: slices.Concat(r.heads, other.heads), embedded: maps.Clone(r.embedded)}
	maps.Copy(out.embedded, other.embedded)
	for _, s := range r.Settings {
		if !meets(s.Key) {
			out.Settings = append(out.Settings, s)
		}
	}
	for _, f := range r.Refusals {
		if !meets(f.Key) {
			out.Refusals = append(out.Refusals, f)
		}
	}
	for _, s := range other.Settings {
		if meets(s.Key) {
			s.Winner.Text += len(r.texts)
			for _, sides := range []*[]Side{&s.Beats, &s.Same} {
				*sides = slices.Clone(*sides)
				for i := range *sides {
					(*sides)[i].Text += len(r.texts)
				}
			}
			out.Settings = append(out.Settings, s)
		}
	}
	slices.SortFunc(out.Settings, func(a, b Setting) int { return a.Key.compare(b.Key) })
	return out
}

func (r Result) writeOutBefore() (ingest.Sanitized, map[string]string, error) {
	if len(r.Refusals) > 0 {
		return ingest.Sanitized{}, nil, fmt.Errorf("places: %d settings are refused", len(r.Refusals))
	}
	w := &writer{texts: r.texts, embedded: r.embedded, index: map[string]int{}, secrets: map[string]target{}}
	w.decl.References = map[string]ingest.Reference{}
	written := map[string]bool{}
	for _, s := range r.Settings {
		if len(r.keptBefore(s)) > 0 {
			written[s.Key.Document] = true
		}
	}
	for _, h := range r.heads {
		if written[h.document] {
			w.head(h)
		}
	}
	for _, s := range r.Settings {
		for _, at := range r.keptBefore(s) {
			if err := w.putBefore(s, at); err != nil {
				return ingest.Sanitized{}, nil, err
			}
		}
	}
	var b bytes.Buffer
	e := yaml.NewEncoder(&b)
	e.SetIndent(2)
	for _, d := range w.docs {
		spell(d, false)
		if err := e.Encode(d); err != nil {
			return ingest.Sanitized{}, nil, errors.New("places: the finished text does not encode")
		}
	}
	out, err := ingest.Rebuilt(b.String(), w.decl)
	if err != nil {
		return ingest.Sanitized{}, nil, fmt.Errorf("places: the finished text: %w", err)
	}
	keys := map[string]string{}
	for name, s := range w.secrets {
		keys[name] = s.key
	}
	return out, keys, nil
}

func (r Result) keptBefore(s Setting) [][]string {
	if !s.Winner.absent {
		return [][]string{s.Winner.at.Pointer}
	}
	var out [][]string
	for _, given := range s.Beats {
		var widest *ingest.Path
		for _, d := range append([]Side{s.Winner}, slices.Concat(s.Same, s.Beats)...) {
			covers := d.absent && (d.Key == given.Key || given.Key.inside(d.Key))
			a, b := r.texts[given.Text], r.texts[d.Text]
			if covers && a.At.Kind <= b.At.Kind && !hides(a, b, breaks{}) && (widest == nil || len(d.at.Pointer) < len(widest.Pointer)) {
				widest = &d.at
			}
		}
		if !given.absent && widest != nil && len(widest.Pointer) > 0 {
			out = append(out, widest.Pointer[:len(widest.Pointer)-1])
		}
	}
	return out
}

func (w *writer) putBefore(s Setting, at []string) error {
	i := w.index[s.Key.Document]
	m := w.docs[i]
	block := s.Winner.absent || s.Winner.Node.Kind == yaml.MappingNode
	for n, token := range at {
		if m.Kind != yaml.MappingNode && s.Winner.absent {
			return nil
		} else if m.Kind != yaml.MappingNode {
			return fmt.Errorf("places: no place for %v", s.Key)
		}
		child := member(m, token)
		if child == nil {
			child = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			if n == len(at)-1 && !block {
				var err error
				if child, err = w.copy(s.Winner.Node, s.Winner.Text, ingest.Path{Doc: i, Pointer: at}); err != nil {
					return err
				}
			}
			m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: token}, child)
		}
		m = child
	}
	return nil
}

// answered is what a result says, without the numbers of its texts: each side by what it says and where
// its text stands. Taking numbers the texts in another order.
func answered(res Result) string {
	var b strings.Builder
	side := func(s Side) {
		at := res.texts[s.Text]
		fmt.Fprint(&b, " [", at.At, at.Own, s.Key, s.value, s.absent, "]")
	}
	for _, s := range res.Settings {
		fmt.Fprint(&b, "\n", s.Key)
		side(s.Winner)
		b.WriteString(" beats")
		for _, o := range s.Beats {
			side(o)
		}
		b.WriteString(" same")
		for _, o := range s.Same {
			side(o)
		}
	}
	for _, f := range res.Refusals {
		fmt.Fprint(&b, "\nrefused ", f.Key, f.Rule)
		for _, o := range slices.Concat(f.Sides, f.Beside) {
			side(o)
		}
	}
	var documents []string
	for _, h := range res.heads {
		if !slices.Contains(documents, h.document) {
			documents = append(documents, h.document)
		}
	}
	fmt.Fprint(&b, "\n", documents)
	return b.String()
}

// TestTakeAllOfNothing: with no key, what stands is written as before, with a header that only the
// other result gives.
func TestTakeAllOfNothing(t *testing.T) {
	one := func(x string) Result {
		b, _ := body(t, x)
		r, err := decide(Machine{Name: "m", Role: "controlplane"}, nil, []Text{{At: Place{Kind: All}, Body: b}}, breaks{})
		if err != nil {
			t.Fatal(err)
		}
		return r.Lift()
	}
	r, other := one("machine:\n  type: worker\n"), one("version: v1alpha1\nmachine:\n  env:\n    A: v\n")
	got, _, err := r.TakeAll(nil, other).WriteOut()
	want, _, wasErr := r.takeAllBefore(nil, other).writeOutBefore()
	if err != nil || wasErr != nil || string(got.Documents()) != string(want.Documents()) {
		t.Fatalf("%v %v\nnow %s\nwas %s", err, wasErr, got.Documents(), want.Documents())
	}
}

// readerText is a random text; one in five also holds a document with an embedded one.
func readerText(r *rand.Rand, k kindred) string {
	x := keyedText(r, k)
	if r.Intn(5) > 0 {
		return x
	}
	inner := []string{"a: v", "a: w", "a: v\n  b: w", "b: {c: v}"}[r.Intn(4)]
	return "kind: E\nmanifest: |\n  " + inner + "\n---\n" + x
}

// TestReadersAsBefore runs random texts through the rules and asks every reader of the result, today's
// and the one as it was, about every key: the sides, whether the result speaks, whether it gives what
// another holds, what stands after taking, and the written text. The texts hold own groups, several
// texts at one place, deletes, embedded documents and documents twice.
func TestReadersAsBefore(t *testing.T) {
	r := rand.New(rand.NewSource(1774))
	m := Machine{Name: "m", Role: "controlplane"}
	groups := []Group{{"storage", []string{"m"}}, {"rack", []string{"m", "oak"}}, {"other", []string{"oak"}}}
	at := []Place{{Kind: Base}, {Kind: All}, {Kind: Role, Name: "controlplane"}, {Kind: InGroup, Name: "storage"},
		{Kind: InGroup, Name: "rack"}, {Kind: InGroup, Name: "other"}, {Kind: One, Name: "m"}}
	const runs = 5000
	met := map[string]int{}
	for i := range runs {
		texts := make([]Text, 1+r.Intn(5))
		var given []string
		places := map[Place]int{}
		for n := range texts {
			k := kinds[i%len(kinds)]
			x := readerText(r, k)
			texts[n] = Text{At: at[r.Intn(len(at))], Own: r.Intn(2) == 0}
			texts[n].Body, _ = body(t, x)
			places[texts[n].At]++
			if strings.Contains(x, "manifest") {
				met["embedded"]++
			}
			if texts[n].At.Kind == InGroup && texts[n].At.Name != "other" {
				met["group"]++
			}
			given = append(given, fmt.Sprintf("%v own=%v:\n%s", texts[n].At, texts[n].Own, x))
		}
		if len(places) < len(texts) {
			met["one place, two texts"]++
		}
		same := func(what string, got, want any) {
			if g, w := fmt.Sprintf("%+v", got), fmt.Sprintf("%+v", want); g != w {
				t.Fatalf("%s differs\n%s\nnow  %s\nwas  %s", what, strings.Join(given, "---- text\n"), g, w)
			}
		}
		now, err := decide(m, groups, texts, breaks{})
		if err != nil {
			met["refused to decide"]++
			continue
		}
		one, err := decide(m, groups, texts[:1], breaks{})
		if err != nil {
			t.Fatal(err)
		}
		results := []Result{now, now.Lift(), one, one.Lift()}
		var keys []Key
		for _, res := range results {
			for _, s := range res.Settings {
				keys = append(keys, s.Key)
			}
			for _, f := range res.Refusals {
				keys = append(keys, f.Key)
				if f.Rule == RuleDocumentTwice {
					met["document twice"]++
				}
			}
		}
		for _, k := range slices.Clone(keys) {
			for b := range k.blocks() {
				keys = append(keys, b)
			}
			keys = append(keys, Key{k.Document, k.Pointer + "/a"})
			if k.Pointer != "" { // beside k, sorting between it and what is inside it
				keys = append(keys, Key{k.Document, k.Pointer + "-b"})
			}
		}
		slices.SortFunc(keys, Key.compare)
		keys = slices.Compact(keys)

		for _, res := range results {
			sides, speaks := res.Sides(), res.Speaks()
			for _, k := range keys {
				got := sides(k)
				same("the sides of "+fmt.Sprint(k), got, res.sidesBefore(k))
				if len(got) > 1 {
					met["sides: several"]++
				}
				if slices.ContainsFunc(got, Side.Deletes) {
					met["sides: a delete"]++
				}
				says, refused := speaks(k)
				wasSays, wasRefused := res.speaksBefore(k)
				same("speaks "+fmt.Sprint(k), [2]bool{says, refused}, [2]bool{wasSays, wasRefused})
				met[fmt.Sprint("speaks: ", says, refused)]++
			}
			for _, whole := range results {
				gives := res.Gives(whole)
				for _, k := range keys {
					got := gives(k)
					same("gives "+fmt.Sprint(k), got, res.givesBefore(k, whole))
					met[fmt.Sprint("gives: ", got)]++
				}
			}
		}

		var takes []Taking
		var taken []Key
		lifted := now.Lift()
		step, empty := lifted, lifted.Only(map[Key]bool{})
		for _, k := range keys {
			if r.Intn(4) > 0 {
				continue
			}
			from := []*Result{&results[3], &lifted, &empty}[r.Intn(3)]
			if slices.ContainsFunc(taken, k.meets) {
				met["take: over an earlier one"]++
			}
			takes, taken = append(takes, Taking{k, from}), append(taken, k)
			step = step.takeAllBefore([]Key{k}, *from)
		}
		each := now.Lift().TakeEach(takes)
		same("take after take", answered(each), answered(step))
		all, was := now.TakeAll(taken, results[3]), now.takeAllBefore(taken, results[3])
		same("take all", answered(all), answered(was))
		for _, res := range []Result{now, all, each} {
			s, k, err := res.WriteOut()
			s2, k2, wasErr := res.writeOutBefore()
			same("the writing's error", fmt.Sprint(err), fmt.Sprint(wasErr))
			same("the written text", fmt.Sprint(string(s.Documents()), k, s.Declarations()), fmt.Sprint(string(s2.Documents()), k2, s2.Declarations()))
			if err == nil {
				met["written"]++
			}
		}
	}
	t.Log(runs, "runs", met)
	for _, what := range []string{"embedded", "group", "one place, two texts", "document twice", "sides: several",
		"sides: a delete", "speaks: true false", "speaks: false false", "speaks: true true", "gives: true",
		"gives: false", "take: over an earlier one", "written"} {
		if met[what] < runs/10 {
			t.Errorf("%q was met %d times, want %d at least: the texts no longer try it", what, met[what], runs/10)
		}
	}
}
