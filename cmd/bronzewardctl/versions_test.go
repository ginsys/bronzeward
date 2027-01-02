package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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

// versionDetail is one version with a shared fragment of a profile at all machines, one that only one of
// the two control planes gets, and machines in each of the three words of their own text. The server
// gives walnut its text, which no output of the CLI may hold.
const versionDetail = `{"release":"rel_bbbbbbbbbbbbbbbbbbbbbbbbba","number":2,"publishedBy":{"principal":"prn_a","role":"publisher"},` +
	`"publishedAt":"2026-01-02T03:04:05Z","madeBy":"publication","places":[` +
	`{"place":"all","items":[{"fragment":"ntp","revision":"frv_a","revisionNumber":2,"profile":"base","machines":["mch_a","mch_b","mch_c"]}]},` +
	`{"place":"controlplane","items":[{"fragment":"labels","revision":"frv_b","revisionNumber":1,"profile":null,"machines":["mch_a"]}]},` +
	`{"place":"worker","items":[]}],"machines":[` +
	`{"machine":"mch_a","name":"walnut","role":"controlplane","importBase":"ibr_a","ownText":"read","document":"BWSYNTH-own-text",` +
	`"attached":[{"fragment":"data-disks","revision":"frv_c","revisionNumber":3,"profile":null}]},` +
	`{"machine":"mch_b","name":null,"role":"controlplane","importBase":null,"ownText":"hidden","document":null,"attached":[]},` +
	`{"machine":"mch_c","name":"hazel","role":null,"importBase":null,"ownText":"not-read","document":null,"attached":[]}]}`

// versionServer serves cluster alpha, whose version list has two pages, and its version 2.
func versionServer(t *testing.T) func() []string {
	t.Helper()
	setServerFacts(t, 72, nil)
	versions := "GET /api/v1/clusters/" + clusterA + "/versions"
	answers := clusterAnswers()
	answers[versions] = `{"items":[{"release":"rel_ccccccccccccccccccccccccca","number":3}],"next":"c2"}`
	answers[versions+"?cursor=c2"] = `{"items":[{"release":"rel_bbbbbbbbbbbbbbbbbbbbbbbbba","number":2}]}`
	answers[versions+"/rel_bbbbbbbbbbbbbbbbbbbbbbbbba"] = versionDetail
	return recoveryServer(t, answers, "")
}

// version show prints the places and the machines, by the version's number as by its release.
func TestVersionShow(t *testing.T) {
	for _, ref := range []string{"2", "rel_bbbbbbbbbbbbbbbbbbbbbbbbba"} {
		t.Run(ref, func(t *testing.T) {
			versionServer(t)
			code, out, errOut := runDrift(t, "version", "show", ref, "--cluster", "alpha")
			got := strings.Join(strings.Fields(out), " ")
			for _, want := range []string{
				"Version 2 rel_bbbbbbbbbbbbbbbbbbbbbbbbba", "by prn_a (publisher), publication",
				"All machines ntp v2 (profile base)", "Control plane labels v1 (only walnut)", "Workers nothing",
				"Machine walnut controlplane Of its own data-disks v3 Own text you may read it: bronzewardctl --context 'lab' import-base document 'ibr_a'",
				"Machine mch_b controlplane Of its own nothing Own text a warden hid the stored copy",
				"Machine hazel role not recorded Of its own nothing Own text you may not read this machine's own text",
			} {
				if code != 0 || !strings.Contains(got, want) {
					t.Fatalf("exit %d, out %q, stderr %q; want %q", code, out, errOut, want)
				}
			}
		})
	}
}

// No form of version show prints a machine's own text.
func TestVersionShowPrintsNoOwnText(t *testing.T) {
	for _, form := range []string{"table", "json", "yaml"} {
		t.Run(form, func(t *testing.T) {
			versionServer(t)
			code, out, errOut := runDrift(t, "version", "show", "2", "--cluster", "alpha", "-o", form)
			if code != 0 || !strings.Contains(out, "walnut") || strings.Contains(out, "BWSYNTH") {
				t.Errorf("exit %d, out %q, stderr %q; want walnut and no own text", code, out, errOut)
			}
		})
	}
}

// A cursor that the server refuses, as after a restore, sends a number's lookup back to the first page,
// as every paged read does.
func TestVersionShowReadsTheListAgainAfterARefusedCursor(t *testing.T) {
	var firstPages atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Bronzeward-Epoch", "ep_1")
		w.Header().Set("Content-Type", "application/json")
		versions := "/api/v1/clusters/" + clusterA + "/versions"
		switch cursor := r.URL.Query().Get("cursor"); {
		case r.URL.Path == "/api/v1/server":
			fmt.Fprint(w, `{"version":"v","apiRevision":72,"startMode":"normal"}`)
		case r.URL.Path == versions && cursor == "":
			// Each read of the first page gives a cursor of its own, and the first one never answers.
			fmt.Fprintf(w, `{"items":[{"release":"rel_ccccccccccccccccccccccccca","number":3}],"next":"c%d"}`, firstPages.Add(1))
		case r.URL.Path == versions && cursor == "c2":
			fmt.Fprint(w, `{"items":[{"release":"rel_bbbbbbbbbbbbbbbbbbbbbbbbba","number":2}]}`)
		case r.URL.Path == versions:
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"type":"urn:bronzeward:problem:cursor-invalid","title":"The cursor is not valid here","status":400}`)
		case r.URL.Path == versions+"/rel_bbbbbbbbbbbbbbbbbbbbbbbbba":
			fmt.Fprint(w, versionDetail)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	automationContext(t, srv.URL)
	code, out, errOut := runDrift(t, "version", "show", "2", "--cluster", clusterA)
	if code != 0 || !strings.Contains(out, "walnut") {
		t.Errorf("exit %d, out %q, stderr %q; want version 2", code, out, errOut)
	}
}

// A version the cluster does not have, a reference that is neither form, and a server below the
// route's revision are each said plainly, the last before any lookup.
func TestVersionShowRefusals(t *testing.T) {
	for _, c := range []struct{ ref, want string }{
		{"9", "no version 9; bronzewardctl --context 'lab' version list --cluster 'alpha' shows those it has"},
		{"latest", "a version's number or its release"},
		{"0", "a version's number or its release"},
	} {
		versionServer(t)
		if code, out, errOut := runDrift(t, "version", "show", c.ref, "--cluster", "alpha"); code != 2 || out != "" || !strings.Contains(errOut, c.want) {
			t.Errorf("%s: exit %d, out %q, stderr %q; want %q", c.ref, code, out, errOut, c.want)
		}
	}
	setServerFacts(t, 70, nil)
	seen := recoveryServer(t, clusterAnswers(), "")
	if code, _, errOut := runDrift(t, "version", "show", "2", "--cluster", "alpha"); code != 2 || !strings.Contains(errOut, "needs revision 72 or later") {
		t.Errorf("revision 70: exit %d, stderr %q", code, errOut)
	}
	for _, r := range seen() {
		if strings.Contains(r, "/clusters") {
			t.Errorf("version show looked a cluster up: %s", r)
		}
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
