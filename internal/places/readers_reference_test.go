package places

import (
	"cmp"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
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
// and the one as it was, about every key: the sides, whether the result speaks, and whether it gives what
// another holds. The texts hold own groups, several texts at one place, deletes, embedded documents and
// documents twice.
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
	}
	t.Log(runs, "runs", met)
	for _, what := range []string{"embedded", "group", "one place, two texts", "document twice", "sides: several",
		"sides: a delete", "speaks: true false", "speaks: false false", "speaks: true true", "gives: true",
		"gives: false"} {
		if met[what] < runs/10 {
			t.Errorf("%q was met %d times, want %d at least: the texts no longer try it", what, met[what], runs/10)
		}
	}
}
