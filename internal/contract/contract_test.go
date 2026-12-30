package contract

import (
	"slices"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/compatibility/talos114"
	"github.com/siderolabs/talos/pkg/machinery/compatibility/talos115"
)

// A listed contract is supported when the library is not older than it (compilation.md §10.2): a
// newer one would be rendered silently as the library's own (E3 §4.1), an older one is rendered as
// itself. The list here holds entries the real one does not, so that each side of the comparison is
// exercised.
func TestListed(t *testing.T) {
	l := List{{Contract: "v1.9"}, {Contract: "v1.14"}, {Contract: "v1.15"}, {Contract: "v1.100"}}
	for name, c := range map[string]struct {
		contract, library string
		want              bool
	}{
		"the library's own minor":              {"v1.14", "v1.14.5", true},
		"a library one minor newer":            {"v1.14", "v1.15.0", true},
		"a prerelease of a newer minor":        {"v1.14", "v1.15.0-beta.1", true},
		"a prerelease of the listed minor":     {"v1.15", "v1.15.0-beta.1", true},
		"a listed contract newer than library": {"v1.15", "v1.14.5", false},
		"a numerically larger minor":           {"v1.100", "v1.14.5", false},
		"a numerically smaller minor":          {"v1.9", "v1.14.5", true},
		"a contract no entry names":            {"v1.13", "v1.14.5", false},
		"a contract of no form":                {"1.14", "v1.14.5", false},
		"a contract with a patch":              {"v1.14.5", "v1.14.5", false},
		"an empty contract":                    {"", "v1.14.5", false},
		"a leading zero":                       {"v1.014", "v1.14.5", false},
		"an empty library":                     {"v1.14", "", false},
		"a library minor only":                 {"v1.14", "v1.14", false},
		"a development library":                {"v1.14", "devel", false},
		"a library with a leading zero":        {"v1.14", "v1.014.5", false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := l.Listed(c.contract, c.library); got != c.want {
				t.Errorf("Listed(%q, %q) = %v, want %v", c.contract, c.library, got, c.want)
			}
		})
	}
}

// Contracts lists the entries a library of that version can render, in the list's order.
func TestContracts(t *testing.T) {
	l := List{{Contract: "v1.13"}, {Contract: "v1.14"}, {Contract: "v1.15"}}
	for library, want := range map[string][]string{
		"v1.14.5":        {"v1.13", "v1.14"},
		"v1.15.0-beta.1": {"v1.13", "v1.14", "v1.15"},
		"v1.12.12":       nil,
		"devel":          nil,
	} {
		if got := l.Contracts(library); !slices.Equal(got, want) {
			t.Errorf("Contracts(%q) = %v, want %v", library, got, want)
		}
	}
}

// Each window is the contract's own, whatever the library: the machinery's constants of that minor
// (compilation.md §10.2). The default of v1.15 is the version a v1.15.0 node runs with no kubelet
// image set (ginsys/bronzeward#1212).
func TestWindow(t *testing.T) {
	v := func(major, minor, patch uint64) [3]uint64 { return [3]uint64{major, minor, patch} }
	min114, max114 := talos114.MinimumKubernetesVersion, talos114.MaximumKubernetesVersion
	min115, max115 := talos115.MinimumKubernetesVersion, talos115.MaximumKubernetesVersion
	for c, want := range map[string]struct{ min, max, def [3]uint64 }{
		"v1.14": {v(min114.Major, min114.Minor, min114.Patch), v(max114.Major, max114.Minor, max114.Patch), v(1, 37, 1)},
		"v1.15": {v(min115.Major, min115.Minor, min115.Patch), v(max115.Major, max115.Minor, max115.Patch), v(1, 38, 0)},
	} {
		min, max, ok := Supported.Window(c)
		if !ok || min != want.min || max != want.max {
			t.Errorf("Window(%s) = %v %v %v, want %v %v", c, min, max, ok, want.min, want.max)
		}
		if def, ok := Supported.Default(c); !ok || def != want.def {
			t.Errorf("Default(%s) = %v %v, want %v", c, def, ok, want.def)
		}
	}
	if _, _, ok := Supported.Window("v1.16"); ok {
		t.Error("a contract no entry names has a window")
	}
}

// The list holds v1.14 and v1.15, and no contract joins it by being linkable: each has its own
// evidence (ginsys/bronzeward#1213, ginsys/bronzeward#1212). A library of v1.14 renders v1.14 alone.
func TestSupportedHoldsV114AndV115(t *testing.T) {
	for library, want := range map[string][]string{"v1.99.0": {"v1.14", "v1.15"}, "v1.14.5": {"v1.14"}} {
		if got := Supported.Contracts(library); !slices.Equal(got, want) {
			t.Errorf("the list holds %v for %s, want %v", got, library, want)
		}
	}
}

func TestMinor(t *testing.T) {
	for in, want := range map[string]string{
		"v1.14.5": "v1.14", "v1.15.0-beta.1": "v1.15", "v2.0.0": "v2.0",
		"": "", "v1.14": "", "1.14.5": "", "v1.014.5": "", "devel": "",
	} {
		got, ok := Minor(in)
		if got != want || ok != (want != "") {
			t.Errorf("Minor(%q) = %q, %v, want %q", in, got, ok, want)
		}
	}
}
