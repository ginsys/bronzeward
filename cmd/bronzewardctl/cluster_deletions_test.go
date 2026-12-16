package main

import (
	"strings"
	"testing"
)

// cluster deletions and cluster deletion <id> (persistence-api.md §3.6, ginsys/bronzeward#1419) read the record the server keeps of a deleted
// cluster, and the act table names a deleted cluster or machine by the name that record kept: no table prints an identifier for a deleted record.

const (
	pastRecord = `{"id":"cdl_BWSYNTH","cluster":"cl_BWSYNTH","name":"orchard","endpoint":"https://k.example:6443","talosClusterId":"BWSYNTH-tcid",` +
		`"machines":[{"id":"mch_BWSYNTH","name":"ash"},{"id":"mch_BWSYNTH2","name":null}],"records":[{"kind":"fragment-revision","count":4},{"kind":"machine","count":2},{"kind":"cluster","count":1}],` +
		`"left":["` + deleteGenPath + `","` + deleteCAPath + `"],"by":"idn_k2pq3rstuvwxyz234567abcdea","role":"admin","epoch":"ep_BWSYNTH","at":"2026-12-16T15:00:00Z"}`
	pastRecord2 = `{"id":"cdl_BWSYNTH2","cluster":"cl_BWSYNTH2","name":"vineyard","endpoint":"https://v.example:6443","talosClusterId":"BWSYNTH-tcid2",` +
		`"machines":[],"records":[{"kind":"cluster","count":1}],"left":[],"by":"idn_k2pq3rstuvwxyz234567abcdea","role":"admin","epoch":"ep_BWSYNTH","at":"2026-12-16T18:30:00Z"}`
	pastPrincipals = `{"items":[{"id":"idn_k2pq3rstuvwxyz234567abcdea","kind":"human","display":"Ada Lovelace","subject":"s","issuer":"https://idp.example"}]}`
)

func pastAnswers() map[string]string {
	return map[string]string{
		"GET /api/v1/cluster-deletions":             `{"items":[` + pastRecord + `,` + pastRecord2 + `]}`,
		"GET /api/v1/cluster-deletions/cdl_BWSYNTH": pastRecord,
		"GET /api/v1/principals":                    pastPrincipals,
	}
}

func TestClusterDeletionsList(t *testing.T) {
	setServerFacts(t, 36, nil)
	recoveryServer(t, pastAnswers(), "")
	code, out, errOut := runCtl(t, "cluster", "deletions")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	// In the order the server recorded them, with who and when in words, and no identifier of the cluster.
	for _, want := range []string{"DELETION", "NAME", "orchard", "vineyard", "Ada Lovelace (admin)", "2026-12-16", "cdl_BWSYNTH", "cdl_BWSYNTH2"} {
		if !strings.Contains(out, want) {
			t.Errorf("the table does not show %q:\n%s", want, out)
		}
	}
	for _, not := range []string{"cl_BWSYNTH", "mch_BWSYNTH", "idn_k2pq3rstuvwxyz234567abcdea", "BWSYNTH-tcid"} {
		if strings.Contains(out, not) {
			t.Errorf("the table shows %q:\n%s", not, out)
		}
	}
	if strings.Index(out, "orchard") > strings.Index(out, "vineyard") {
		t.Errorf("the rows are not in the order the server recorded them:\n%s", out)
	}
}

func TestClusterDeletionsJSONIsTheServersBody(t *testing.T) {
	setServerFacts(t, 36, nil)
	seen := recoveryServer(t, pastAnswers(), "")
	code, out, errOut := runCtl(t, "cluster", "deletions", "-o", "json")
	if code != 0 || !strings.Contains(out, `"cl_BWSYNTH"`) || !strings.Contains(out, `"idn_k2pq3rstuvwxyz234567abcdea"`) {
		t.Errorf("exit %d: -o json keeps the identifiers\n%s%s", code, out, errOut)
	}
	if n := sentTimes(seen(), "GET /api/v1/principals"); n != 0 {
		t.Errorf("-o json read %d principals; it reads nothing more", n)
	}
}

func TestClusterDeletionReadsOne(t *testing.T) {
	setServerFacts(t, 36, nil)
	recoveryServer(t, pastAnswers(), "")
	code, out, errOut := runCtl(t, "cluster", "deletion", "cdl_BWSYNTH")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	for _, want := range []string{"Cluster orchard was deleted, with 7 records.", "Ada Lovelace (admin)", "2026-12-16", "ash", "a machine with no name",
		"fragment revision", deleteGenPath, deleteCAPath, "can still sign an administrator's certificate"} {
		if !strings.Contains(out, want) {
			t.Errorf("the record does not show %q:\n%s", want, out)
		}
	}
	// The two places left name the cluster by the identifier the secret store keeps; nothing else does.
	rest := strings.ReplaceAll(strings.ReplaceAll(out, deleteGenPath, ""), deleteCAPath, "")
	for _, not := range []string{"cl_BWSYNTH", "mch_BWSYNTH", "idn_k2pq3rstuvwxyz234567abcdea"} {
		if strings.Contains(rest, not) {
			t.Errorf("the record shows %q:\n%s", not, out)
		}
	}
}

func TestClusterDeletionNotFound(t *testing.T) {
	setServerFacts(t, 36, nil)
	recoveryServer(t, pastAnswers(), "")
	if code, _, errOut := runCtl(t, "cluster", "deletion", "cdl_NOSUCH"); code == 0 || !strings.Contains(errOut, "404") {
		t.Errorf("exit %d; want a failure that says 404\n%s", code, errOut)
	}
}

// The new commands need revision 36; the client's own minimum stays 33, so every other command still works against an older server.
func TestClusterDeletionsNeedRevision36(t *testing.T) {
	setServerFacts(t, 35, nil)
	seen := recoveryServer(t, pastAnswers(), "")
	for _, args := range [][]string{{"cluster", "deletions"}, {"cluster", "deletion", "cdl_BWSYNTH"}} {
		code, _, errOut := runCtl(t, args...)
		if code == 0 || !strings.Contains(errOut, "API revision 35") || !strings.Contains(errOut, "revision 36") {
			t.Errorf("%v: exit %d; want a refusal naming both revisions\n%s", args, code, errOut)
		}
	}
	for _, s := range seen() {
		if strings.Contains(s, "cluster-deletions") {
			t.Errorf("sent %s to a server that does not serve it", s)
		}
	}
}

// An act names the identifiers it named when it was recorded, and they no longer resolve once their cluster is deleted. The table says a deleted
// cluster or machine by the name its deletion kept, and any other missing record as a deleted record; it reads the deletions only for those.
func TestActListNamesDeletedSubjects(t *testing.T) {
	setServerFacts(t, 36, nil)
	answers := pastAnswers()
	answers["GET /api/v1/acts"] = `{"items":[{"id":"act_BWSYNTH","principal":"idn_k2pq3rstuvwxyz234567abcdea","principalKind":"human","via":"api","role":"admin","action":"cluster.delete",` +
		`"subjects":["cl_BWSYNTH","mch_BWSYNTH","mch_BWSYNTH2","drf_BWSYNTH","apr_BWSYNTH","rel_BWSYNTH"],"requestId":"req_BWSYNTH","epoch":"ep_BWSYNTH","at":"2026-12-16T15:00:00Z"}]}`
	// The server answers 404 for the records that left with the cluster, and a failure for the release it could not read.
	notFound := "404 " + problemHead + `not-found","title":"Not found","status":404` + problemTail
	for _, route := range []string{"drafts/drf_BWSYNTH", "machines/mch_BWSYNTH2", "approvals/apr_BWSYNTH"} {
		answers["GET /api/v1/"+route] = notFound
	}
	answers["GET /api/v1/releases/rel_BWSYNTH"] = "500 " + problemHead + `internal-error","title":"Internal error","status":500` + problemTail
	recoveryServer(t, answers, "")
	code, out, errOut := runCtl(t, "act", "list")
	if code != 0 {
		t.Fatalf("exit %d\n%s%s", code, out, errOut)
	}
	for _, want := range []string{"orchard (deleted)", "ash (deleted)", "a deleted record"} {
		if !strings.Contains(out, want) {
			t.Errorf("the table does not show %q:\n%s", want, out)
		}
	}
	for _, not := range []string{"cl_BWSYNTH", "mch_BWSYNTH", "drf_BWSYNTH", "apr_BWSYNTH"} {
		if strings.Contains(out, not) {
			t.Errorf("the table shows %q:\n%s", not, out)
		}
	}
	// A read that failed for another reason is not a deleted record: the identifier stays as it was before.
	if !strings.Contains(out, "rel_BWSYNTH") {
		t.Errorf("a release whose read failed is not a deleted record:\n%s", out)
	}
	// -o json prints what the server answered, the identifiers included.
	if _, js, _ := runCtl(t, "act", "list", "-o", "json"); !strings.Contains(js, "cl_BWSYNTH") || strings.Contains(js, "(deleted)") {
		t.Errorf("-o json changed:\n%s", js)
	}
}

// With no deletion recorded, and against a server older than the route, an identifier that did not resolve is printed as before.
func TestActListKeepsItsWordsWhileNoDeletionWasRecorded(t *testing.T) {
	for name, deletions := range map[string]string{"none recorded": `{"items":[]}`, "route missing": ""} {
		t.Run(name, func(t *testing.T) {
			setServerFacts(t, 36, nil)
			answers := pastAnswers()
			if deletions == "" {
				delete(answers, "GET /api/v1/cluster-deletions")
			} else {
				answers["GET /api/v1/cluster-deletions"] = deletions
			}
			answers["GET /api/v1/acts"] = `{"items":[{"id":"act_BWSYNTH","principal":"idn_k2pq3rstuvwxyz234567abcdea","principalKind":"human","via":"api","role":"admin","action":"draft.publish",` +
				`"subjects":["drf_BWSYNTH"],"requestId":"req_BWSYNTH","epoch":"ep_BWSYNTH","at":"2026-12-16T15:00:00Z"}]}`
			recoveryServer(t, answers, "")
			code, out, errOut := runCtl(t, "act", "list")
			if code != 0 || !strings.Contains(out, "drf_BWSYNTH") || strings.Contains(out, "deleted") {
				t.Errorf("exit %d\n%s%s", code, out, errOut)
			}
		})
	}
}

// A deletion on a later page names its cluster as well as one on the first.
func TestActListFollowsTheDeletionPages(t *testing.T) {
	setServerFacts(t, 36, nil)
	answers := pastAnswers()
	answers["GET /api/v1/cluster-deletions"] = `{"items":[` + pastRecord2 + `],"next":"page2"}`
	answers["GET /api/v1/cluster-deletions?cursor=page2"] = `{"items":[` + pastRecord + `]}`
	answers["GET /api/v1/acts"] = `{"items":[{"id":"act_BWSYNTH","principal":"idn_k2pq3rstuvwxyz234567abcdea","principalKind":"human","via":"api","role":"admin","action":"cluster.delete",` +
		`"subjects":["cl_BWSYNTH"],"requestId":"req_BWSYNTH","epoch":"ep_BWSYNTH","at":"2026-12-16T15:00:00Z"}]}`
	recoveryServer(t, answers, "")
	code, out, errOut := runCtl(t, "act", "list")
	if code != 0 || !strings.Contains(out, "orchard (deleted)") || strings.Contains(out, "cl_BWSYNTH") {
		t.Errorf("exit %d\n%s%s", code, out, errOut)
	}
}
