package main

import (
	"strings"
	"testing"
)

// machineAnswers is a machine read and its observations, with the members of the answer that follow
// its fixed ones.
func machineAnswers(members string) map[string]string {
	return map[string]string{
		"GET /api/v1/machines/mch_a": `{"id":"mch_a","cluster":"c1","name":null,"role":null,"platform":"metal","talosEndpoint":"10.0.0.1",` +
			`"hardware":{"talosNodeId":"n1"},"scopeState":"normal","frozen":false,"pendingConvergence":false,"applied":null,"desired":"rel_b",` +
			`"observed":null,"openDrift":null` + members + `}`,
		"GET /api/v1/machines/mch_a/observations": `{"items":[]}`,
	}
}

// machine show says the two version numbers of persistence-api.md §3.8, each in the words of its case.
func TestMachineShowVersions(t *testing.T) {
	for _, c := range []struct{ name, members, want string }{
		{"both", `,"shouldRunVersion":2,"runsVersion":1,"runsAsImported":false`, "Versions  should run version 2, runs version 1\n"},
		{"as imported", `,"shouldRunVersion":2,"runsVersion":null,"runsAsImported":true`, "Versions  should run version 2, runs as imported\n"},
		{"nothing applied", `,"shouldRunVersion":2,"runsVersion":null,"runsAsImported":false`, "Versions  should run version 2, runs not known\n"},
		{"nothing published", `,"shouldRunVersion":null,"runsVersion":null,"runsAsImported":false`, "Versions  should run none, runs not known\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			setServerFacts(t, 70, nil)
			recoveryServer(t, machineAnswers(c.members), "")
			if code, out, errOut := runDrift(t, "machine", "show", "mch_a"); code != 0 || !strings.Contains(out, c.want) {
				t.Errorf("exit %d, out %q, stderr %q; want %q", code, out, errOut, c.want)
			}
		})
	}
}

// A server below the versions' revision says nothing of them: machine show has no line, not one that
// says the machine should run nothing, and version list is refused before any lookup, so that a route
// the server lacks does not read as a cluster that does not exist (client-contracts.md §7 item 1).
func TestVersionsNeedTheirRevision(t *testing.T) {
	setServerFacts(t, 67, nil)
	seen := recoveryServer(t, machineAnswers(""), "")
	if code, out, errOut := runDrift(t, "machine", "show", "mch_a"); code != 0 || strings.Contains(out, "Versions") {
		t.Errorf("machine show: exit %d, out %q, stderr %q; want no line of versions", code, out, errOut)
	}
	code, out, errOut := runDrift(t, "version", "list", "--cluster", "alpha")
	if code != 2 || out != "" || !strings.Contains(errOut, "needs revision 70 or later") {
		t.Errorf("version list: exit %d, out %q, stderr %q; want the refusal of the revision", code, out, errOut)
	}
	for _, r := range seen() {
		if strings.Contains(r, "/clusters") {
			t.Errorf("version list looked a cluster up: %s", r)
		}
	}
}

// While two server versions serve side by side, GET /server can name revision 70 and the machine still
// come from the older one, whose answer holds none of the three members: no line then either.
func TestMachineShowOlderAnswerHasNoVersions(t *testing.T) {
	setServerFacts(t, 70, nil)
	recoveryServer(t, machineAnswers(""), "")
	if code, out, errOut := runDrift(t, "machine", "show", "mch_a"); code != 0 || strings.Contains(out, "Versions") {
		t.Errorf("exit %d, out %q, stderr %q; want no line of versions", code, out, errOut)
	}
}

// version list prints each version's number, release, time, author and what made it.
func TestVersionList(t *testing.T) {
	setServerFacts(t, 70, nil)
	answers := clusterAnswers()
	answers["GET /api/v1/clusters/"+clusterA+"/versions"] = `{"items":[{"release":"rel_b","number":2,"publishedBy":{"principal":"prn_a","role":"publisher"},` +
		`"publishedAt":"2026-01-02T03:04:05Z","madeBy":"publication"}]}`
	recoveryServer(t, answers, "")
	code, out, errOut := runDrift(t, "version", "list", "--cluster", "alpha")
	for _, want := range []string{"NUMBER", "MADE BY", "rel_b", "prn_a", "(publisher)", "publication", "2026-01-02"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Fatalf("exit %d, out %q, stderr %q; want %q", code, out, errOut, want)
		}
	}
}
