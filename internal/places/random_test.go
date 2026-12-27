package places

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// randomBlock is a small block of settings that often meets another one.
func randomBlock(r *rand.Rand, depth int) string {
	n := r.Intn(15)
	if depth > 0 && n < 6 {
		var parts []string
		for _, k := range []string{"p", "q"} {
			if r.Intn(3) > 0 {
				parts = append(parts, k+": "+randomBlock(r, depth-1))
			}
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return []string{"a", "b", "[a]", "[b]", "{}", gone, gone, gone}[n%8]
}

// TestDecideRandom looks, in random texts, for what no single case shows: a setting with two outcomes,
// a narrower text that lost, a text that is named nowhere, a refusal without its reason, and a result that
// depends on the order.
func TestDecideRandom(t *testing.T) {
	r := rand.New(rand.NewSource(1730))
	at := []Place{{Kind: Base}, {Kind: All}, {Kind: Role, Name: "controlplane"}, {Kind: InGroup, Name: "g"}, {Kind: InGroup, Name: "h"}, {Kind: One, Name: "m"}}
	groups := []Group{{"g", []string{"m"}}, {"h", []string{"m"}}}
	m := Machine{Name: "m", Role: "controlplane"}
	refused := map[Rule]int{}
	for range 20000 {
		texts := make([]Text, 1+r.Intn(4))
		given := make([]string, len(texts))
		for i := range texts {
			texts[i] = Text{At: at[r.Intn(len(at))], Own: r.Intn(2) == 0}
			x := randomBlock(r, 2)
			texts[i].Body, _ = body(t, "kind: A\nx: "+x+"\n")
			given[i] = fmt.Sprintf("%d %v own=%v: %s\n", i, texts[i].At, texts[i].Own, x)
		}
		res, err := Decide(m, groups, texts)
		if err != nil {
			t.Fatal(err)
		}
		fail := func(what string) { t.Fatalf("%s\n%v\n%v", what, given, written(res, asGiven)) }
		keys, named := map[Key]bool{}, map[string]bool{}
		id := func(s Side) string { return fmt.Sprint(s.Text, s.Key) }
		outcome := func(k Key, sides []Side) {
			if keys[k] {
				fail("two outcomes")
			}
			keys[k] = true
			for _, s := range sides {
				named[id(s)] = true
			}
		}
		for _, s := range res.Settings {
			outcome(s.Key, slices.Concat([]Side{s.Winner}, s.Beats, s.Same))
			if slices.ContainsFunc(s.Beats, func(b Side) bool { return texts[b.Text].At.Kind > texts[s.Winner.Text].At.Kind }) {
				fail("a narrower text lost")
			}
		}
		for _, f := range res.Refusals {
			refused[f.Rule]++
			outcome(f.Key, slices.Concat(f.Sides, f.Beside))
			if !reason(f, texts) {
				fail("a refusal without a reason")
			}
		}
		for i, x := range texts {
			said, err := read(i, x, breaks{})
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range said.sides {
				if !named[id(s)] {
					fail("a text named nowhere")
				}
			}
		}
		turned := slices.Clone(texts)
		slices.Reverse(turned)
		back, err := Decide(m, groups, turned)
		if err != nil {
			t.Fatal(err)
		}
		if untied(res, asGiven) != untied(back, func(i int) int { return len(texts) - 1 - i }) {
			fail("the order counts")
		}
	}
	for _, rule := range []Rule{RuleDiffers, RuleListsDiffer, RuleDeletedAndSet, RuleValueAndBlock} {
		if refused[rule] == 0 {
			t.Errorf("no text of the search is refused for %s: it shows nothing of that rule", rule)
		}
	}
}

// reason reports whether two sides of a refusal are what its rule refuses.
func reason(f Refusal, texts []Text) bool {
	return slices.ContainsFunc(f.Sides, func(a Side) bool {
		return slices.ContainsFunc(f.Sides, func(b Side) bool {
			p, q := texts[a.Text].At, texts[b.Text].At
			switch f.Rule {
			case RuleDiffers:
				return p.Kind == q.Kind && !a.absent && !b.absent && a.value != b.value
			case RuleListsDiffer:
				return p != q && a.value != b.value
			case RuleDeletedAndSet:
				return p.Kind == q.Kind && a.absent && !b.absent
			case RuleValueAndBlock:
				return a.Key == f.Key && a.Node.Kind != yaml.MappingNode && b.Key.inside(f.Key) && !b.absent
			}
			return false
		})
	})
}

// untied is a result without which of the texts that say the same is the winner: the order picks it.
func untied(res Result, number func(int) int) string {
	values := map[Key]string{}
	same := Result{Refusals: res.Refusals}
	for _, s := range res.Settings {
		if values[s.Key] = "absent"; !s.Winner.absent {
			values[s.Key] = s.Winner.value
		}
		same.Refusals = append(same.Refusals, Refusal{Key: s.Key, Sides: append(slices.Clone(s.Same), s.Winner), Beside: s.Beats})
	}
	slices.SortStableFunc(same.Refusals, func(a, b Refusal) int { return a.Key.compare(b.Key) })
	return fmt.Sprint(values, written(same, number))
}
