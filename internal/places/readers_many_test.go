package places

import (
	"testing"
	"time"
)

// TestReadersOfManySettings: asking about every setting takes time that grows with the number of
// settings, not with its square. The limit is far above what that takes, on a loaded runner or with the
// race detector, and far below what walking all settings for each took.
func TestReadersOfManySettings(t *testing.T) {
	const n, limit = 33460, 12 * time.Second
	all := Place{Kind: All}
	a, b := numbered("machine:\n  env:\n", "    K%05d: aa\n", n), numbered("machine:\n  env:\n", "    K%05d: bb\n", n)
	decided := func(t *testing.T, texts []Text, given ...string) Result {
		for i, s := range given {
			texts[i].Body, _ = body(t, s)
		}
		res, err := Decide(Machine{Name: "walnut", Role: "worker"}, nil, texts)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	differ := decided(t, []Text{{At: all}, {At: all}}, a, b)
	one := decided(t, []Text{{At: all}}, a)
	start := time.Now()
	sides, speaks, gives := differ.Sides(), differ.Speaks(), differ.Gives(one)
	for _, s := range one.Settings {
		says, refused := speaks(s.Key)
		if len(sides(s.Key)) != 2 || !says || !refused || !gives(s.Key) {
			t.Fatalf("%v: %d sides, %v %v", s.Key, len(sides(s.Key)), says, refused)
		}
	}
	took := time.Since(start)
	t.Log(took.Round(10 * time.Millisecond))
	if took > limit {
		t.Errorf("took %v, want %v at most", took, limit)
	}
}
