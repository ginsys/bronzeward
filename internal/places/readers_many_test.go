package places

import (
	"testing"
	"time"
)

// TestReadersOfManySettings: asking about every setting, taking each one and writing the text take time
// that grows with the number of settings, not with its square. The limit is far above what that takes,
// on a loaded runner or with the race detector, and far below what walking all settings for each took.
func TestReadersOfManySettings(t *testing.T) {
	const n, limit = 33460, 12 * time.Second
	all, worker := Place{Kind: All}, Place{Kind: Role, Name: "worker"}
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
	written := func(res Result) func(*testing.T) {
		return func(t *testing.T) {
			if _, _, err := res.WriteOut(); err != nil {
				t.Fatal(err)
			}
		}
	}
	differ := decided(t, []Text{{At: all}, {At: all}}, a, b)
	one := decided(t, []Text{{At: all}}, a)
	keys := make([]Key, len(one.Settings))
	for i, s := range one.Settings {
		keys[i] = s.Key
	}
	for _, c := range []struct {
		name string
		run  func(*testing.T)
	}{
		{"each key asked", func(t *testing.T) {
			sides, speaks, gives := differ.Sides(), differ.Speaks(), differ.Gives(one)
			for _, k := range keys {
				says, refused := speaks(k)
				if len(sides(k)) != 2 || !says || !refused || !gives(k) {
					t.Fatalf("%v: %d sides, %v %v", k, len(sides(k)), says, refused)
				}
			}
		}},
		{"each key taken", func(t *testing.T) {
			takes := make([]Taking, len(keys))
			for i, k := range keys {
				takes[i] = Taking{k, &one}
			}
			if got := differ.TakeEach(takes); len(got.Settings) != n || len(got.Refusals) != 0 {
				t.Fatal(len(got.Settings), len(got.Refusals))
			}
		}},
		{"one delete over all of it written", written(decided(t, []Text{{At: all}, {At: worker}}, a, "machine:\n  env:\n    $patch: delete\n"))},
	} {
		t.Run(c.name, func(t *testing.T) {
			start := time.Now()
			c.run(t)
			took := time.Since(start)
			t.Log(took.Round(10 * time.Millisecond))
			if took > limit {
				t.Errorf("took %v, want %v at most", took, limit)
			}
		})
	}
}
