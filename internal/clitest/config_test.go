package clitest

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestConfigShow runs config show against a server: an author reads a setting of the machine's own
// settings with its value, and a viewer reads neither that value nor its length, in a table or in json.
func TestConfigShow(t *testing.T) {
	e := newWatchEnv(t) // its machine is adopted, so its import base is the one in force
	f := e.f
	file := filepath.Join(f.home, "viewer.json")
	f.store(file, f.mint("h-viewer", ""), "")
	f.want(f.ctl(nil, "", "context", "add", "viewer", "--server", e.in.URL, "--certificate-authority", e.in.ca, "--issuer", f.iss.URL,
		"--client-id", "BWSYNTH-cli", "--audience", "bronzeward", "--oidc-token-file", file), 0)
	const setting = "/clusterName"
	row := regexp.MustCompile(`(?m)^KubeClusterConfig +` + setting + ` +(.*)$`)
	cells := func(out string) []string {
		m := row.FindStringSubmatch(out)
		if m == nil {
			t.Fatalf("no row of %s in\n%s", setting, out)
		}
		return regexp.MustCompile(` {2,}`).Split(strings.TrimSpace(m[1]), -1)
	}
	show := []string{"config", "show", "lab-a", "--machine", e.s.machine}

	r := e.ctl(append([]string{"--context", "human"}, show...)...)
	f.want(r, 0, "Configuration of machine "+e.s.machine, "secret, kept in OpenBao")
	mine := cells(r.out)
	const value = "bwsynth" // the name in the stand-in's configuration
	if strings.Join(mine, "|") != value+"|its own settings|-" {
		t.Errorf("the author reads %q; want %q from its own settings", mine, value)
	}

	r = e.ctl(append([]string{"--context", "viewer"}, show...)...)
	f.want(r, 0, "You may not read this machine's own settings.", "They can give more settings than are named below")
	if got := strings.Join(cells(r.out), "|"); got != "not shown to you|its own settings|-" || strings.Contains(r.out, value) {
		t.Errorf("the viewer reads %q in\n%s", got, r.out)
	}
	r = e.ctl(append([]string{"--context", "viewer", "-o", "json"}, show...)...)
	f.want(r, 0)
	var b struct{ Settings []map[string]json.RawMessage }
	if err := json.Unmarshal([]byte(r.out), &b); err != nil || strings.Contains(r.out, value) {
		t.Fatalf("%v, or the value is in the answer", err)
	}
	seen := false
	for _, s := range b.Settings {
		if string(s["pointer"]) != `"`+setting+`"` {
			continue
		}
		seen = true
		var sides []map[string]json.RawMessage
		if err := json.Unmarshal(s["sides"], &sides); err != nil || len(sides) != 1 || string(sides[0]["withheld"]) != "true" {
			t.Fatalf("sides %s, %v", s["sides"], err)
		}
		for _, name := range []string{"document", "pointer", "decidedBy", "sides"} {
			delete(s, name)
		}
		for _, name := range []string{"place", "own", "revision", "document", "pointer", "withheld"} {
			delete(sides[0], name)
		}
		if len(s) > 0 || len(sides[0]) > 0 {
			t.Errorf("the answer also says %s and %s", s, sides[0])
		}
	}
	if !seen {
		t.Errorf("the answer names no %s", setting)
	}

	// A place reads no machine's own settings, for any caller.
	r = e.ctl("--context", "human", "config", "show", "lab-a")
	f.want(r, 0, "Configuration of all machines of cluster lab-a", "A machine's own settings are not read here")
	if strings.Contains(r.out, value) {
		t.Errorf("a place shows the machine's own value:\n%s", r.out)
	}
	f.scanFiles()
}
