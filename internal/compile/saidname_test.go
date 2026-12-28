package compile

import (
	"testing"

	"github.com/ginsys/bronzeward/internal/provider"
)

// SaidName gives a name as a refusal's message does (ginsys/bronzeward#1703).
func TestSaidName(t *testing.T) {
	of := func(s string) provider.Value {
		v, err := provider.NewValue(provider.KindString, s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	held := func(v provider.Value) []Source { return []Source{{Values: map[string]provider.Value{"r": v}}} }
	long := Input{Fragments: held(of("bwsynth-qxz7"))}
	short := Input{Fragments: held(of("qz7"))}
	for _, c := range []struct {
		name, n, want string
		in            Input
	}{
		{"a value", "bwsynth-qxz7", redactedToken, long},
		{"holds a value", "x-bwsynth-qxz7-y", redactedToken, long},
		{"a value of the base", "bwsynth-qxz7", redactedToken, Input{Base: held(of("bwsynth-qxz7"))[0]}},
		{"a short value", "qz7", redactedToken, short},
		{"holds a short value", "x-qz7-y", "x-qz7-y", short},
		{"no value", "registries", "registries", long},
		{"a value that does not decode", "registries", redactedToken, Input{Fragments: held(provider.Value{})}},
	} {
		if got := SaidName(c.in, c.n); got != c.want {
			t.Errorf("%s: %q said as %q, want %q", c.name, c.n, got, c.want)
		}
	}
}
