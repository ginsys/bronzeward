package clitest

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestChanges runs the commands of the changes that wait against a server: an author writes, reads and undoes them,
// the server's refusals reach the person with their words, and a viewer reads no machine's own value.
func TestChanges(t *testing.T) {
	e := newWatchEnv(t) // its machine is adopted, so a comparison has an imported configuration
	f := e.f
	file := filepath.Join(f.home, "viewer.json")
	f.store(file, f.mint("h-viewer", ""), "")
	f.want(f.ctl(nil, "", "context", "add", "viewer", "--server", e.in.URL, "--certificate-authority", e.in.ca, "--issuer", f.iss.URL,
		"--client-id", "BWSYNTH-cli", "--audience", "bronzeward", "--oidc-token-file", file), 0)
	as := func(who string, args ...string) result {
		t.Helper()
		r := e.ctl(append([]string{"--context", who}, args...)...)
		t.Logf("as %s: bronzewardctl %s (exit %d)\n%s%s", who, strings.Join(args, " "), r.code, r.out, r.err) // -v shows what a person reads
		return r
	}
	author := func(args ...string) result { return as("human", args...) }
	undo := regexp.MustCompile(`changes undo '[^']*' '(chg_[^']+)' --base (\d+)`)
	written := func(r result) (string, string) {
		t.Helper()
		m := undo.FindStringSubmatch(r.out)
		if m == nil {
			t.Fatalf("no line that undoes it in\n%s\n%s", r.out, r.err)
		}
		return m[1], m[2]
	}

	const setting, own = "/machine/nodeLabels/rack", "/machine/nodeLabels/shelf"
	f.want(author("changes", "show", "lab-a"), 0, "No change waits in this cluster.")

	r := author("config", "set", "lab-a", setting, "BWSYNTH-r1", "--place", "all")
	f.want(r, 0, "Waits at all machines: v1alpha1 "+setting+", set to BWSYNTH-r1.", "Nothing is sent to a machine. Saving comes later.")
	chg, base := written(r)

	r = author("changes", "show", "lab-a")
	f.want(r, 0, chg, "All machines", "Set to BWSYNTH-r1", "1 setting changes")
	r = author("changes", "show", "lab-a", "--machine", e.s.machine)
	f.want(r, 0, setting, "With the changes: BWSYNTH-r1")

	r = author("config", "set", "lab-a", setting, "BWSYNTH-r2", "--place", "all")
	f.want(r, 1, "changed this at", "Set to BWSYNTH-r1", "To replace it:", "--base '"+base+"'")
	f.want(author("config", "set", "lab-a", "/machine/nodeLabels", "{}", "--place", "all"), 1,
		"A change that waits holds this setting or is inside it.", chg)
	f.want(author("config", "unset", "lab-a", own, "--place", "all"), 1, "To leave it out here instead:")
	r = author("config", "set", "lab-a", setting, "BWSYNTH-r2", "--place", "all", "--base", base)
	f.want(r, 0, "set to BWSYNTH-r2.")
	_, moved := written(r)

	const secret = "BWSYNTH-mine"
	f.want(author("config", "set", "lab-a", own, secret, "--machine", e.s.machine), 0, "set to "+secret+".")
	r = as("viewer", "changes", "show", "lab-a")
	f.want(r, 0, "Set to a value not shown to you", "Not compared for you")
	if strings.Contains(r.out+r.err, secret) {
		t.Errorf("the viewer reads the machine's own value:\n%s", r.out)
	}
	r = as("viewer", "-o", "json", "changes", "show", "lab-a")
	f.want(r, 0)
	var b struct{ Changes, Machines []json.RawMessage }
	if err := json.Unmarshal([]byte(r.out), &b); err != nil || len(b.Changes) != 2 || len(b.Machines) != 1 || strings.Contains(r.out, secret) {
		t.Errorf("%v, %d changes, %d machines:\n%s", err, len(b.Changes), len(b.Machines), r.out)
	}
	f.want(as("viewer", "config", "set", "lab-a", setting, "x", "--place", "all"), 1, "403")

	f.want(author("changes", "undo", "lab-a", chg, "--base", base), 1, "Nothing was undone:", "It is now: Set to BWSYNTH-r2.", "--base "+moved)
	f.want(author("changes", "undo", "lab-a", chg, "--base", moved), 0, "Undone: v1alpha1 "+setting+", All machines.")
	f.want(author("changes", "undo", "lab-a", chg, "--base", moved), 1, "Nothing was undone. This was gone already: "+chg+".")

	r = author("config", "leave-out", "lab-a", "/cluster/network/dnsDomain", "--place", "controlplane")
	f.want(r, 0, "Waits at the control planes", "left out here")
	f.scanFiles()
}
