// Package contract is the list of Talos contracts Bronzeward supports, apart from the version of the
// Talos library it is built with (compilation.md §10.2, choice §16.33). Adding a cluster, publishing
// and discovery all read it, so they agree on which contracts they accept.
package contract

import (
	"regexp"
	"slices"
	"strconv"

	"github.com/siderolabs/talos/pkg/machinery/compatibility/talos114"
	"github.com/siderolabs/talos/pkg/machinery/compatibility/talos115"
)

// Entry is one supported contract and the Kubernetes versions it runs: from Min, inclusive, to Max,
// exclusive, compared on major, minor and patch (compatibility.KubernetesVersion.SupportedWith).
// Default is the version judged and recorded where a configuration sets no kubelet image.
type Entry struct {
	Contract string
	Min, Max [3]uint64
	Default  [3]uint64
}

// List is a list of supported contracts.
type List []Entry

// Supported is the list every place reads. It holds v1.14 and v1.15: a contract joins it with evidence
// for it and with the checks compilation.md §10.2 names, never by being linkable. Each window is the
// machinery's own constants for that minor, which stay in the module after the library moves on.
var Supported = List{{
	Contract: "v1.14",
	Min:      [3]uint64{talos114.MinimumKubernetesVersion.Major, talos114.MinimumKubernetesVersion.Minor, talos114.MinimumKubernetesVersion.Patch},
	Max:      [3]uint64{talos114.MaximumKubernetesVersion.Major, talos114.MaximumKubernetesVersion.Minor, talos114.MaximumKubernetesVersion.Patch},
	Default:  [3]uint64{1, 37, 1},
}, {
	Contract: "v1.15",
	Min:      [3]uint64{talos115.MinimumKubernetesVersion.Major, talos115.MinimumKubernetesVersion.Minor, talos115.MinimumKubernetesVersion.Patch},
	Max:      [3]uint64{talos115.MaximumKubernetesVersion.Major, talos115.MaximumKubernetesVersion.Minor, talos115.MaximumKubernetesVersion.Patch},
	Default:  [3]uint64{1, 38, 0},
}}

var (
	// moduleVersion is a canonical Go module version, as the release's column holds it.
	moduleVersion = regexp.MustCompile(`^v(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,3})` +
		`(-(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)(\.(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*))*)?$`)
	contractRe = regexp.MustCompile(`^v(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]{0,3})$`)
)

// Minor is the Talos contract minor of a machinery module version, "v1.14" for "v1.14.5"; false when
// the version is not a canonical module version.
func Minor(version string) (string, bool) {
	m := moduleVersion.FindStringSubmatch(version)
	if m == nil {
		return "", false
	}
	return "v" + m[1] + "." + m[2], true
}

// Listed reports whether contract is on the list and the library, a machinery module version, is not
// older than it. A contract newer than the library is refused because the library renders its own
// contract silently instead (E3 §4.1); an older one is rendered as itself.
func (l List) Listed(contract, library string) bool {
	for _, e := range l {
		if e.Contract == contract {
			return e.within(library)
		}
	}
	return false
}

// Contracts are the listed contracts the library can render, in the list's order.
func (l List) Contracts(library string) []string {
	var out []string
	for _, e := range l {
		if e.within(library) {
			out = append(out, e.Contract)
		}
	}
	return out
}

// Window is the Kubernetes window of a listed contract, whatever the library: from min, inclusive,
// to max, exclusive.
func (l List) Window(contract string) (min, max [3]uint64, ok bool) {
	for _, e := range l {
		if e.Contract == contract {
			return e.Min, e.Max, true
		}
	}
	return min, max, false
}

// Default is the Kubernetes version of a listed contract where a configuration sets no kubelet
// image, whatever the library.
func (l List) Default(contract string) ([3]uint64, bool) {
	for _, e := range l {
		if e.Contract == contract {
			return e.Default, true
		}
	}
	return [3]uint64{}, false
}

// Reason is why a machine's running minor does not take a release, "" when it does.
type Reason string

const (
	Unread     Reason = "unread"     // the running minor does not read
	Older      Reason = "older"      // below the release's contract
	Unlisted   Reason = "unlisted"   // above it, and not on the list
	Unnamed    Reason = "unnamed"    // newer, and the release leaves an image to Talos's default
	Kubernetes Reason = "kubernetes" // newer, and its window does not hold the release's Kubernetes version
)

// Judge says whether a machine running the minor running takes a release of the contract release: its
// own minor does, and a newer listed one does when the release names every Kubernetes image (unnamed
// is false) and that minor's window holds its Kubernetes version. An image left unnamed would change
// version with the machine's Talos, unasked. An empty kubernetes, a version not yet compiled, is not
// judged.
func (l List) Judge(running, release, kubernetes string, unnamed bool) Reason {
	have, want := contractRe.FindStringSubmatch(running), contractRe.FindStringSubmatch(release)
	if have == nil || want == nil {
		return Unread
	}
	if running == release {
		return ""
	}
	if number(have[1]) < number(want[1]) || have[1] == want[1] && number(have[2]) < number(want[2]) {
		return Older
	}
	min, max, ok := l.Window(running)
	switch {
	case !ok:
		return Unlisted
	case unnamed:
		return Unnamed
	case kubernetes == "":
		return ""
	}
	m := moduleVersion.FindStringSubmatch(kubernetes)
	if m == nil {
		return Kubernetes
	}
	v := [3]uint64{number(m[1]), number(m[2]), number(m[3])}
	if slices.Compare(v[:], min[:]) < 0 || slices.Compare(v[:], max[:]) >= 0 {
		return Kubernetes
	}
	return ""
}

// Takes are the running minors that take a release: its contract and, of the list, each that Judge
// lets take it.
func (l List) Takes(release, kubernetes string, unnamed bool) []string {
	out := []string{release}
	for _, e := range l {
		if e.Contract != release && l.Judge(e.Contract, release, kubernetes, unnamed) == "" {
			out = append(out, e.Contract)
		}
	}
	return out
}

// Newer reports whether library, a machinery module version, is a minor above contract; false where
// either does not read.
func Newer(library, contract string) bool {
	want := contractRe.FindStringSubmatch(contract)
	have := moduleVersion.FindStringSubmatch(library)
	if want == nil || have == nil {
		return false
	}
	for i := 1; i <= 2; i++ {
		if w, h := number(want[i]), number(have[i]); w != h {
			return w < h
		}
	}
	return false
}

// within reports whether the entry is well formed and no newer than the library's minor.
func (e Entry) within(library string) bool {
	want := contractRe.FindStringSubmatch(e.Contract)
	have := moduleVersion.FindStringSubmatch(library)
	if want == nil || have == nil {
		return false
	}
	for i := 1; i <= 2; i++ {
		if w, h := number(want[i]), number(have[i]); w != h {
			return w < h
		}
	}
	return true
}

// number is a numeric part the patterns matched: at most four digits, so it parses.
func number(s string) uint64 {
	n, _ := strconv.ParseUint(s, 10, 64)
	return n
}
