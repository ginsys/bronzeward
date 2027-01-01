package contract_test

import (
	"slices"
	"testing"

	"github.com/ginsys/bronzeward/internal/contract"
)

// A machine takes a release of its own minor, and of an older one only when the release names every
// image and the machine's minor takes the release's Kubernetes version (compilation.md §10.2).
func TestJudge(t *testing.T) {
	l := contract.List{
		{Contract: "v1.14", Min: [3]uint64{1, 31, 0}, Max: [3]uint64{1, 38, 0}},
		{Contract: "v1.15", Min: [3]uint64{1, 33, 0}, Max: [3]uint64{1, 39, 0}},
	}
	for _, c := range []struct {
		name, running, release, kubernetes string
		unnamed                            bool
		want                               contract.Reason
	}{
		{"same", "v1.14", "v1.14", "v1.37.1", false, ""},
		{"same, unnamed", "v1.14", "v1.14", "v1.37.1", true, ""},
		{"older", "v1.13", "v1.14", "v1.37.1", false, contract.Older},
		{"older than a v1.15 release", "v1.14", "v1.15", "v1.37.1", false, contract.Older},
		{"newer listed", "v1.15", "v1.14", "v1.37.1", false, ""},
		{"newer, unnamed", "v1.15", "v1.14", "v1.37.1", true, contract.Unnamed},
		{"newer, Kubernetes below its window", "v1.15", "v1.14", "v1.32.4", false, contract.Kubernetes},
		{"newer, unnamed before Kubernetes", "v1.15", "v1.14", "v1.32.4", true, contract.Unnamed},
		{"newer, Kubernetes not yet known", "v1.15", "v1.14", "", false, ""},
		{"newer, Kubernetes unreadable", "v1.15", "v1.14", "latest", false, contract.Kubernetes},
		{"newer unlisted", "v1.16", "v1.14", "v1.37.1", false, contract.Unlisted},
		{"a newer major", "v2.0", "v1.14", "v1.37.1", false, contract.Unlisted},
		{"unread", "", "v1.14", "v1.37.1", false, contract.Unread},
		{"not a minor", "v1.14.5", "v1.14", "v1.37.1", false, contract.Unread},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := l.Judge(c.running, c.release, c.kubernetes, c.unnamed); got != c.want {
				t.Fatalf("Judge = %q, want %q", got, c.want)
			}
		})
	}
	for _, c := range []struct {
		name    string
		unnamed bool
		want    []string
	}{{"named", false, []string{"v1.14", "v1.15"}}, {"unnamed", true, []string{"v1.14"}}} {
		if got := l.Takes("v1.14", "v1.37.1", c.unnamed); !slices.Equal(got, c.want) {
			t.Errorf("Takes, %s = %v, want %v", c.name, got, c.want)
		}
	}
}
