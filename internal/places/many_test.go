package places

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// numbered is head and then n lines of format, each with its number.
func numbered(head, format string, n int) string {
	var b strings.Builder
	b.WriteString(head)
	for i := range n {
		fmt.Fprintf(&b, format, i)
	}
	return b.String()
}

// manySettings is the text of ginsys/bronzeward#1774: one block of 33,460 short settings, filled up to
// 512 KiB with a comment.
func manySettings() string {
	s := numbered("machine:\n  env:\n", "    K%05d: vv\n", 33460)
	return s + "#" + strings.Repeat("-", 512<<10-len(s)-2) + "\n"
}

// TestDecideManySettings: the time of the rules grows with the size of the texts, not with its square.
// The limit is far above what they take, so that a loaded runner and the race detector stay under it,
// and far below what comparing each setting, or each document's side of a setting, with every other one
// took. The six cases took 213 s, 264 s, 56 s, 56 s, over 900 s and 433 s then, and take 0.2 to 0.3 s
// each now, up to 2.1 s with the race detector (Xeon W-1290, under load).
func TestDecideManySettings(t *testing.T) {
	const limit = 12 * time.Second
	all, role := Place{Kind: All}, Place{Kind: Role, Name: "worker"}
	for _, c := range []struct {
		name              string
		texts             []Text
		given             []string
		settings, refused int
	}{
		{"one text", []Text{{At: all}}, []string{manySettings()}, 33460, 0},
		{"own text over a library value", []Text{{At: all}, {At: all, Own: true}},
			[]string{"machine:\n  env: v\n", manySettings()}, 33460, 0},
		{"one delete over all of it", []Text{{At: all}, {At: role}},
			[]string{manySettings(), "machine:\n  env:\n    $patch: delete\n"}, 1, 0},
		{"one setting in very many documents", []Text{{At: all}},
			[]string{strings.Repeat("kind: A\nx: v\n---\n", 30000)}, 1, 1},
		{"very many documents under own settings", []Text{{At: all}, {At: all, Own: true}},
			[]string{strings.Repeat("kind: A\nx: v\n---\nkind: A\nx: w\n---\n", 10000),
				numbered("kind: A\nx:\n", "  k%05d: 1\n", 20000)}, 20000, 2},
		{"very many keys at the top of a document", []Text{{At: all}}, []string{numbered("", "k%05d: v\n", 40000)}, 40000, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			for i, given := range c.given {
				c.texts[i].Body, _ = body(t, given)
			}
			start := time.Now()
			res, err := Decide(Machine{Name: "walnut", Role: "worker"}, nil, c.texts)
			took := time.Since(start)
			if err != nil {
				t.Fatal(err)
			}
			t.Log(took.Round(10 * time.Millisecond))
			if len(res.Settings) != c.settings || len(res.Refusals) != c.refused {
				t.Errorf("%d settings and %d refusals, want %d and %d", len(res.Settings), len(res.Refusals), c.settings, c.refused)
			}
			if took > limit {
				t.Errorf("decided in %v, want %v at most", took, limit)
			}
		})
	}
}
