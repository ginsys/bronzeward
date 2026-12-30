package places

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// manySettings is the text of ginsys/bronzeward#1774: 512 KiB, one block of 33,460 short settings.
func manySettings() string {
	var b strings.Builder
	b.WriteString("machine:\n  env:\n")
	for i := range 33460 {
		fmt.Fprintf(&b, "    K%05d: vv\n", i)
	}
	return b.String()
}

// TestDecideManySettings: the time of the rules grows with the number of settings, not with its square.
// The limit is far above what they take, so that a loaded runner and the race detector stay under it,
// and far below what comparing each setting with every other one took: the three cases took 213 s, 264 s
// and 56 s then, and take 0.2 s each now, 1.2 s with the race detector (Xeon W-1290, under load).
func TestDecideManySettings(t *testing.T) {
	const limit = 12 * time.Second
	all, role := Place{Kind: All}, Place{Kind: Role, Name: "worker"}
	for _, c := range []struct {
		name  string
		texts []Text
		given []string
	}{
		{"one text", []Text{{At: all}}, []string{manySettings()}},
		{"own text over a library value", []Text{{At: all}, {At: all, Own: true}},
			[]string{"machine:\n  env: v\n", manySettings()}},
		{"one delete over all of it", []Text{{At: all}, {At: role}},
			[]string{manySettings(), "machine:\n  env:\n    $patch: delete\n"}},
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
			if len(res.Refusals) != 0 || len(res.Settings) == 0 {
				t.Errorf("%d settings and %d refusals", len(res.Settings), len(res.Refusals))
			}
			if took > limit {
				t.Errorf("decided in %v, want %v at most", took, limit)
			}
		})
	}
}
