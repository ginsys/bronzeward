package main

import (
	"strings"
	"testing"
)

// ginsys/bronzeward#1212, step A: machine show says the Talos version the machine ran when it was last
// read, says that none was read, and says nothing to a server that does not serve the member.
func TestMachineShowRunningTalos(t *testing.T) {
	for _, c := range []struct{ name, members, want string }{
		{"read", `,"runningTalos":{"version":"v1.15.0","at":"2026-01-02T03:04:05Z"}`, "Runs Talos v1.15.0, read at 2026-01-02 03:04:05 UTC.\n"},
		{"never read", `,"runningTalos":null`, "No read of its Talos version recorded.\n"},
		{"not served", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			recoveryServer(t, machineAnswers(c.members), "")
			code, out, errOut := runDrift(t, "machine", "show", "mch_a")
			if code != 0 || !strings.Contains(out, c.want) || c.want == "" && strings.Contains(out, "Talos") {
				t.Errorf("exit %d, out %q, stderr %q; want %q", code, out, errOut, c.want)
			}
		})
	}
}

// listedMachine is one machine of a list with the members that follow its fixed ones.
func listedMachine(id, members string) string {
	return `{"id":"` + id + `","cluster":"` + clusterA + `","name":null,"role":null,"platform":"metal","talosEndpoint":"10.0.0.1",` +
		`"hardware":{"talosNodeId":"n1"},"scopeState":"normal","frozen":false,"pendingConvergence":false,"applied":null,"desired":null,` +
		`"observed":null,"openDrift":null` + members + `}`
}

func ran(id, version string) string {
	return listedMachine(id, `,"runningTalos":{"version":"`+version+`","at":"2026-01-02T03:04:05Z"}`)
}

// machine list shows each machine's version with the age of the read.
func TestMachineListRunningTalos(t *testing.T) {
	recoveryServer(t, map[string]string{"GET /api/v1/machines": `{"items":[` + ran("mch_a", "v1.15.0") + "," +
		listedMachine("mch_b", `,"runningTalos":null`) + "," + listedMachine("mch_c", "") + `]}`}, "")
	code, out, errOut := runDrift(t, "machine", "list")
	rows := map[string][]string{}
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) > 2 {
			rows[f[0]] = f
		}
	}
	if code != 0 || len(rows["MACHINE"]) < 3 || rows["MACHINE"][2] != "TALOS" {
		t.Fatalf("exit %d, out %q, stderr %q; want the column TALOS", code, out, errOut)
	}
	for id, want := range map[string]string{"mch_a": "v1.15.0,", "mch_b": "not read", "mch_c": "- "} {
		if got := strings.Join(rows[id][2:], " ") + " "; !strings.HasPrefix(got, want) {
			t.Errorf("%s: %q, want %q after the endpoint", id, got, want)
		}
	}
}

// cluster show says for which version the configuration is written and how many machines run which.
func TestClusterShowRunningTalos(t *testing.T) {
	const written = "Configuration written for Talos v1.14."
	for _, c := range []struct {
		name     string
		machines []string
		want     string
	}{
		{"one version", []string{ran("mch_a", "v1.14.7"), ran("mch_b", "v1.14.5")}, written + " Machines run v1.14 (2)."},
		{"two", []string{ran("mch_a", "v1.14.7"), ran("mch_b", "v1.15.0"), ran("mch_c", "v1.14.7")}, written + " Machines run v1.15 (1) and v1.14 (2)."},
		{"three, newest first by number", []string{ran("mch_a", "v1.9.0"), ran("mch_b", "v1.15.0-rc.1"), ran("mch_c", "v1.14.7")},
			written + " Machines run v1.15 (1), v1.14 (1) and v1.9 (1)."},
		{"a minor written with a zero", []string{ran("mch_a", "v1.09.1"), ran("mch_b", "v1.9.2")}, written + " Machines run v1.9 (2)."},
		{"some not read", []string{ran("mch_a", "v1.14.7"), listedMachine("mch_b", `,"runningTalos":null`)}, written + " Machines run v1.14 (1). Not read: 1."},
		{"none read", []string{listedMachine("mch_a", `,"runningTalos":null`)}, written + " No Talos version read from its machines yet."},
		{"no machines", nil, written},
		{"not served", []string{listedMachine("mch_a", "")}, written},
	} {
		t.Run(c.name, func(t *testing.T) {
			answers := clusterAnswers()
			answers["GET /api/v1/machines"] = `{"items":[` + strings.Join(c.machines, ",") + `]}`
			recoveryServer(t, answers, "")
			resetPosted()
			code, out, errOut := runDrift(t, "cluster", "show", clusterA)
			if code != 0 || !strings.HasSuffix(out, "\n"+c.want+"\n") {
				t.Errorf("exit %d, out %q, stderr %q; want the last line %q", code, out, errOut, c.want)
			}
			if sent := strings.Join(uris(), "\n"); !strings.Contains(sent, "GET /api/v1/machines?cluster="+clusterA) {
				t.Errorf("sent %q; want the machines of the cluster", sent)
			}
		})
	}
}

// -o json prints the cluster alone and reads no machine; the table, which is built from two reads, shows
// nothing where the epoch moved between them (client contracts §4).
func TestClusterShowReads(t *testing.T) {
	answers := clusterAnswers()
	answers["GET /api/v1/machines"] = `{"items":[` + ran("mch_a", "v1.14.7") + `]}`
	seen := recoveryServer(t, answers, "")
	code, out, errOut := runDrift(t, "cluster", "show", clusterA, "-o", "json")
	if code != 0 || sentCount(seen(), "GET /api/v1/machines") != 0 || strings.Contains(out, "Configuration written") {
		t.Errorf("json: exit %d, out %q, stderr %q, sent %v; want the cluster alone", code, out, errOut, seen())
	}
	setServerFacts(t, 44, map[string]string{"/api/v1/machines": "ep_BWSYNTH-2"})
	recoveryServer(t, answers, "")
	code, out, errOut = runDrift(t, "cluster", "show", clusterA)
	if code == 0 || out != "" || !strings.Contains(errOut, "epoch") {
		t.Errorf("moved epoch: exit %d, out %q, stderr %q; want nothing shown", code, out, errOut)
	}
	// A failed read is reported as itself, not as the move that came with it.
	answers["GET /api/v1/machines"] = `{"items":[` + listedMachine("mch_a", `,"runningTalos":{"version":"v1.14.7","at":"no time"}`) + `]}`
	recoveryServer(t, answers, "")
	code, out, errOut = runDrift(t, "cluster", "show", clusterA)
	if code == 0 || out != "" || strings.Contains(errOut, "epoch") {
		t.Errorf("moved epoch and a bad answer: exit %d, out %q, stderr %q; want the answer's own error", code, out, errOut)
	}
}

// The epoch the cluster answer came with is what the machines are compared with: the GET /server that a new
// epoch calls for can move it again before the machines are read (client contracts §4).
func TestClusterShowEpochMovesAfterTheCluster(t *testing.T) {
	for _, c := range []struct {
		name, refreshed string
		shown           bool
	}{
		{"the cluster and the machines share the new epoch", "", true},
		{"the refresh shows a third epoch", "ep_BWSYNTH-3", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			answers := clusterAnswers()
			answers["GET /api/v1/machines"] = `{"items":[` + ran("mch_a", "v1.14.7") + `]}`
			setServerFacts(t, 44, map[string]string{"/api/v1/clusters/" + clusterA: "ep_BWSYNTH-2"})
			recoveryRefreshEpoch = c.refreshed
			recoveryServer(t, answers, "")
			code, out, errOut := runDrift(t, "cluster", "show", clusterA)
			if (code == 0) != c.shown || (out != "") != c.shown || !c.shown && !strings.Contains(errOut, "epoch") {
				t.Errorf("exit %d, out %q, stderr %q; want shown %v", code, out, errOut, c.shown)
			}
		})
	}
}
