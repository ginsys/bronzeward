package places

import (
	"slices"
	"strings"
	"testing"
)

// TestDecideDeleteWithMembers: a delete says delete, whatever else its mapping holds, so a text that
// states it in several ways gives what each of them says. What stands beside it is not read: a reference
// there whose secret is not given does not fail the read.
func TestDecideDeleteWithMembers(t *testing.T) {
	decided := func(s string) Result {
		b, _ := body(t, s)
		r, err := Decide(Machine{Name: "walnut", Role: "worker"}, nil, []Text{{At: Place{Kind: All}, Body: b}})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := decided("x: {$patch: delete, y: 1}\n---\nx: v\n---\nx: {$patch: delete, y: 2}\n")
	for _, last := range []string{"x: {$patch: delete, y: 1}\n", "x: {$patch: delete, y: 2}\n", "x: {$patch: delete}\n"} {
		if !r.Gives(Key{Pointer: "/x"}, decided(last)) {
			t.Errorf("not given: %q", last)
		}
	}
	if d := Differ(decided("x: {$patch: delete, y: !bwref second}\n"), decided("x: {$patch: delete}\n")); len(d) != 0 {
		t.Errorf("two deletes differ at %v", d)
	}
}

// TestDecideEachDeleteOnce:a text whose documents delete one block again states that delete once, in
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
