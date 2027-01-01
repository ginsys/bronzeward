package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// The fragments that a read of a configuration says a machine has attached by itself (persistence-api.md
// §3.1.2), beside what the comparison shows when a profile that brings one of them is detached.

// attachedNames is the member of the read that query asks for, as "name=revision" in its order, each of
// the machine alone.
func (e *itemEnv) attachedNames(query string) string {
	e.t.Helper()
	rec := e.do(e.api, call{method: "GET", path: prefix + "/clusters/" + e.cluster + "/configuration?" + query, token: e.human("h-viewer")})
	var b struct {
		Attached []struct {
			Fragment, Revision string
			Machines           []string
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil || rec.Code != http.StatusOK {
		e.t.Fatalf("%d %v %s", rec.Code, err, rec.Body)
	}
	if b.Attached == nil {
		return "no member"
	}
	var out []string
	for _, a := range b.Attached {
		if !slices.Equal(a.Machines, []string{e.machine}) {
			e.t.Errorf("%s at %v", a.Fragment, a.Machines)
		}
		out = append(out, a.Fragment+"="+a.Revision)
	}
	return strings.Join(out, " ")
}

// attachedNtp is the revision of ntp that the read of the machine names there, "" for none.
func (e *itemEnv) attachedNtp() string {
	e.t.Helper()
	for _, a := range strings.Fields(e.attachedNames("machine=" + e.machine)) {
		if revision, ok := strings.CutPrefix(a, "ntp="); ok {
			return revision
		}
	}
	return ""
}

func TestConfigurationAttached(t *testing.T) {
	e := newItemEnv(t)
	ntp := e.item(true, "ntp", "cluster", labels("ntp", "l1"))
	logs := e.item(true, "logs", "site", labels("logs", "g1"))
	base := e.sharedProfile("base", ntp.revision, logs.revision)
	e.adopt("fragment", "ntp", ntp.head, ntp.revision, 1)

	// Brought by the profile only: the read names it under the profile, not here.
	e.assign([]string{"base"})
	if got := e.attachedNtp(); got != "" {
		t.Errorf("by the profile only: attached %q", got)
	}

	// Attached by itself and brought by the profile: the read names it, and it stays at a detach.
	e.assign([]string{"base"}, "cluster/ntp")
	if got := e.attachedNtp(); got != ntp.revision {
		t.Errorf("by itself and by the profile: attached %q, want %s", got, ntp.revision)
	}
	whole := e.attachedNames("machine=" + e.machine)
	if !strings.HasPrefix(whole, "network=") || !strings.Contains(whole, " storage=") {
		t.Errorf("by name: %q", whole)
	}
	if got := e.attachedNames("place=all"); got != whole {
		t.Errorf("the place %q; the machine %q", got, whole)
	}
	for name, want := range map[string]string{"ntp": "l1 l1", "logs": "g1 -"} {
		if got := e.labelWith(name, detachesProfile("all", base)); got != want {
			t.Errorf("%s without the profile: %q; want %q", name, got, want)
		}
	}

	// The cluster's own fragment of that name attached by itself, the library's brought by the profile.
	own := e.item(false, "ntp", "cluster", labels("ntp", "o1"))
	e.assign([]string{"base"}, "cluster/ntp")
	if got := e.attachedNtp(); got != own.revision {
		t.Errorf("the cluster's own: attached %q, want %s", got, own.revision)
	}
	// The machine composes both before: the library's ntp goes with the profile, the cluster's own stays.
	e.empty()
	if got := e.waiting().line("", nodeLabel("ntp")); !strings.Contains(got, "beats all l1") {
		t.Errorf("the profile's ntp is not composed: %q", got)
	}
	if got := e.labelWith("ntp", detachesProfile("all", base)); got != "o1 o1" {
		t.Errorf("ntp without the profile: %q", got)
	}
	if got := e.waiting().line("", nodeLabel("ntp")); !strings.HasSuffix(got, "=> place o1; from all o1 | false 1") {
		t.Errorf("after the detach: %q", got)
	}
}
