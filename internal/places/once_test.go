package places

import (
	"slices"
	"strings"
	"testing"
)

// TestDecideEachDeleteOnce: a text whose documents delete one block again states that delete once, in
// every list of sides.
func TestDecideEachDeleteOnce(t *testing.T) {
	const del = "machine:\n  env:\n    $patch: delete\n---\n"
	const set = "machine:\n  env:\n    a: v\n    b: v\n"
	deletes := strings.Repeat(del, 3)
	for name, texts := range map[string][]struct {
		at   Place
		text string
	}{
		"in the text that sets":           {{Place{Kind: All}, deletes + set}},
		"between empty blocks at its key": {{Place{Kind: All}, strings.Repeat(del+"machine:\n  env: {}\n---\n", 3) + set}},
		"beside a narrower text":          {{Place{Kind: All}, deletes}, {Place{Kind: Role, Name: "worker"}, set}},
		"beside an equal text":            {{Place{Kind: All}, deletes}, {Place{Kind: All}, set}},
		"beside a wider text":             {{Place{Kind: Base}, set}, {Place{Kind: All}, deletes}},
	} {
		t.Run(name, func(t *testing.T) {
			given := make([]Text, len(texts))
			for i, x := range texts {
				given[i] = Text{At: x.at}
				given[i].Body, _ = body(t, x.text)
			}
			res, err := Decide(Machine{Name: "walnut", Role: "worker"}, nil, given)
			if err != nil {
				t.Fatal(err)
			}
			var lists [][]Side
			for _, s := range res.Settings {
				lists = append(lists, s.Beats, s.Same)
			}
			for _, f := range res.Refusals {
				lists = append(lists, f.Sides, f.Beside)
			}
			stated := 0
			for _, sides := range lists {
				var seen []named
				for _, s := range sides {
					if !s.absent {
						continue
					}
					stated++
					if slices.Contains(seen, s.named()) {
						t.Fatalf("a delete stands twice in %+v", sides)
					}
					seen = append(seen, s.named())
				}
			}
			for _, s := range res.Settings {
				if s.Winner.absent {
					stated++
				}
			}
			if stated == 0 {
				t.Fatal("no list holds the delete")
			}
		})
	}
}
