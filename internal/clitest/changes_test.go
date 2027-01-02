package clitest

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestConfigAttachProfile attaches and detaches a published profile by its name against a server, and detaches a
// fragment that the profile brings.
func TestConfigAttachProfile(t *testing.T) {
	e := newWatchEnv(t) // its machine is adopted and has the profile workers, which brings the fragment labels
	f := e.f
	author := func(args ...string) result {
		t.Helper()
		r := e.ctl(append([]string{"--context", "human"}, args...)...)
		t.Logf("bronzewardctl %s (exit %d)\n%s%s", strings.Join(args, " "), r.code, r.out, r.err) // -v shows what a person reads
		return r
	}

	written := func(r result) []string {
		t.Helper()
		undo := regexp.MustCompile(`changes undo '[^']*' '(chg_[^']+)' --base (\d+)`).FindStringSubmatch(r.out)
		if undo == nil {
			t.Fatalf("no line that undoes it in\n%s\n%s", r.out, r.err)
		}
		return []string{"changes", "undo", "lab-a", undo[1], "--base", undo[2]}
	}

	// A detach of a fragment that the profile brings is taken, and the machine keeps it.
	r := author("config", "detach", "lab-a", "labels", "--machine", e.s.machine)
	f.want(r, 0, "A version that a profile brings stays.", "What one machine would get: ")
	f.want(author("changes", "show", "lab-a", "--machine", e.s.machine), 0, "Nothing changes")
	f.want(author(written(r)...), 0, "Undone: ")

	// The flags are those of the commands that a comes-with-profile refusal prints.
	r = author("config", "attach", "lab-a", "--profile", "workers", "--from", "cluster", "--machine", e.s.machine)
	f.want(r, 0, "this cluster's profile workers, version 1,", "It brings labels version 1.",
		"also attached by itself", "What one machine would get: ")
	f.want(author(written(r)...), 0, "Undone: ")

	f.want(author("config", "detach", "lab-a", "--profile", "workers", "--from", "cluster", "--machine", e.s.machine), 0,
		"Detaches this cluster's profile workers at ", "with the fragments that only it brings.", "What one machine would get: ")
	f.scanFiles()
}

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
