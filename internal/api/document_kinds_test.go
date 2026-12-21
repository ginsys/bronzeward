package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
)

func documentKindsCall(tok, cluster string) call {
	return call{method: "GET", path: prefix + "/clusters/" + cluster + "/document-kinds", token: tok}
}

// wantKinds reads the kinds of cluster as a viewer and requires exactly body, and no text of any
// document a test imported.
func wantKinds(t *testing.T, e *env, cluster, body string) {
	t.Helper()
	rec := e.do(e.api, documentKindsCall(e.human("h-viewer"), cluster))
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != body {
		t.Fatalf("kinds of %s: %d %s; want %s", cluster, rec.Code, rec.Body, body)
	}
	for _, text := range []string{runToken, runLabel, importBaseSentinel, "bw-synthetic", "workers", "installer"} {
		if strings.Contains(rec.Body.String(), text) {
			t.Errorf("the kinds read holds document text %q: %s", text, rec.Body)
		}
	}
}

// ginsys/bronzeward#1543, persistence-api.md §3.2: GET /clusters/{id}/document-kinds answers the
// kinds the cluster's machines already set, from what each import base recorded when it was written,
// and no text. It answers for an import nobody reviewed, whose document read is refused, since a
// kind's name is not the document. Control: that read is refused, and another cluster's kinds read
// does not hold it.
func TestClusterDocumentKinds(t *testing.T) {
	ie := newIngestEnv(t, options{})
	importer := ie.human("h-importer")
	wantKinds(t, ie.env, ie.cluster, `{"kinds":[],"legacy":false}`)

	// The machine whose import nobody reviewed: the legacy document.
	plain := ie.importedBase(t)
	if p := wantProblem(t, ie.refused(importBaseDocumentCall(importer, plain)), http.StatusConflict, "conflict"); p["rule"] != "import-not-reviewed" {
		t.Fatalf("control: %v", p)
	}
	wantKinds(t, ie.env, ie.cluster, `{"kinds":[],"legacy":true}`)

	// A second machine of the cluster, whose import sets two kinds and no legacy document.
	second := decode[machineBody](t, ie.do(ie.api, machineCall(importer, "k-machine-two-0123456", ie.cluster, "1c6b7d2f-3e4a-4f60-9b0c-1d2e3f4a5b6c")),
		http.StatusCreated).ID
	op, j := ie.startJob(t, map[string]any{"machine": second, "document": "apiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels:\n  node.example.test/pool: " +
		importBaseSentinel + "\n---\napiVersion: v1alpha1\nkind: UnattendedInstallConfig\ninstaller: {}\n"})
	ie.runWith(t, options{}, j)
	if r := readOp(t, ie.db, op); r.state != "succeeded" {
		t.Fatalf("operation %+v", r)
	}
	acts := count(t, ie.db, "SELECT count(*) FROM act")
	wantKinds(t, ie.env, ie.cluster, `{"kinds":["KubeNodeConfig","UnattendedInstallConfig"],"legacy":true}`)
	if n := count(t, ie.db, "SELECT count(*) FROM act"); n != acts {
		t.Fatalf("the reads wrote %d act rows", n-acts)
	}

	// Another cluster's machines are none of this cluster's.
	var lab string
	if err := ie.db.QueryRow(`SELECT cluster FROM machine WHERE id = $1`, ie.otherMachine).Scan(&lab); err != nil {
		t.Fatal(err)
	}
	wantKinds(t, ie.env, lab, `{"kinds":[],"legacy":false}`)
}

// ginsys/bronzeward#1543, decision D3: a copy a warden hid still counts, because the read names kinds
// and not text. Control: an author's read of that copy is refused copy-hidden.
func TestClusterDocumentKindsOfAHiddenCopy(t *testing.T) {
	me := newMachineEnv(t)
	me.node.SetMachineConfig(t, []byte(standInConfig+
		"---\napiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels:\n  node.example.test/pool: workers\n"+
		"---\napiVersion: v1alpha1\nkind: UnattendedInstallConfig\ninstaller: {}\n"))
	hidden, _ := me.machineBase(t, nil)
	me.hide(hidden)
	if p := wantProblem(t, me.refused(importBaseDocumentCall(me.human("h-author"), hidden)), http.StatusForbidden, "forbidden"); p["rule"] != "copy-hidden" {
		t.Fatalf("control: %v", p)
	}
	wantKinds(t, me.env, me.cluster, `{"kinds":["KubeNodeConfig","UnattendedInstallConfig"],"legacy":true}`)
}

// copyBase writes another revision of machine from the base revision from, which it copies the
// baseline of, with the recorded kinds (nil for none) and a creation time shifted by the interval.
func copyBase(t *testing.T, e *env, from, machine string, kinds any, shift string) {
	t.Helper()
	copyBaseAs(t, e, id.New(id.ImportBase), from, machine, kinds, shift)
}

// copyBaseAs is copyBase writing the revision under the identifier rev.
func copyBaseAs(t *testing.T, e *env, rev, from, machine string, kinds any, shift string) {
	t.Helper()
	if _, err := e.db.Exec(`INSERT INTO import_base_revision (id, machine, document, embedded, baseline_ciphertext, baseline_digest,
		baseline_digest_key, configuration_digest, document_kinds, created_at, author)
		SELECT $1, $3, 'kind: Copy' || chr(10), '[]', baseline_ciphertext, baseline_digest, baseline_digest_key, configuration_digest,
		$4::jsonb, created_at + $5::interval, author FROM import_base_revision WHERE id = $2`,
		rev, from, machine, kinds, shift); err != nil {
		t.Fatal(err)
	}
}

// ginsys/bronzeward#1543: the read counts the newest revision of each machine, as the machine's role
// does, so a machine whose newest import dropped a kind no longer sets it, and a newest revision that
// recorded none sets none even where an older one recorded a kind.
func TestClusterDocumentKindsNewestRevisionOfEachMachine(t *testing.T) {
	ie := newIngestEnv(t, options{})
	ibr := ie.importedBase(t)
	// An older revision of the same machine that set a kind the newest does not.
	copyBase(t, ie.env, ibr, ie.machine, `{"kinds":["Older"],"legacy":false}`, "-1 hour")
	wantKinds(t, ie.env, ie.cluster, `{"kinds":[],"legacy":true}`)
	// A newer revision that recorded no kinds: the machine now sets none, and the older ones do not return.
	copyBase(t, ie.env, ibr, ie.machine, nil, "1 hour")
	wantKinds(t, ie.env, ie.cluster, `{"kinds":[],"legacy":false}`)
	// Two revisions written at the same instant: the higher identifier is the newest, as for the role.
	low, high := id.New(id.ImportBase), id.New(id.ImportBase)
	if low > high {
		low, high = high, low
	}
	copyBaseAs(t, ie.env, low, ibr, ie.machine, `{"kinds":["Lower"],"legacy":false}`, "2 hours")
	copyBaseAs(t, ie.env, high, ibr, ie.machine, `{"kinds":["Higher"],"legacy":false}`, "2 hours")
	wantKinds(t, ie.env, ie.cluster, `{"kinds":["Higher"],"legacy":false}`)
}

// ginsys/bronzeward#1543: the union over machines is sorted and names each kind once.
func TestClusterDocumentKindsUnionIsSortedOnce(t *testing.T) {
	ie := newIngestEnv(t, options{})
	ibr := ie.importedBase(t)
	second := decode[machineBody](t, ie.do(ie.api, machineCall(ie.human("h-importer"), "k-machine-two-0123456", ie.cluster,
		"1c6b7d2f-3e4a-4f60-9b0c-1d2e3f4a5b6c")), http.StatusCreated).ID
	copyBase(t, ie.env, ibr, ie.machine, `{"kinds":["Alpha","Zeta"],"legacy":false}`, "1 hour")
	copyBase(t, ie.env, ibr, second, `{"kinds":["Alpha","Mid"],"legacy":false}`, "1 hour")
	wantKinds(t, ie.env, ie.cluster, `{"kinds":["Alpha","Mid","Zeta"],"legacy":false}`)
}

// ginsys/bronzeward#1543: an unknown cluster and a malformed identifier are 404, a query is 400, and
// a request with no credential is 401.
func TestClusterDocumentKindsRefusals(t *testing.T) {
	ie := newIngestEnv(t, options{})
	viewer := ie.human("h-viewer")
	for _, cluster := range []string{id.New(id.Cluster), ie.machine, "not-an-id"} {
		wantProblem(t, ie.do(ie.api, documentKindsCall(viewer, cluster)), http.StatusNotFound, "not-found")
	}
	q := documentKindsCall(viewer, ie.cluster)
	q.path += "?x=1"
	wantProblem(t, ie.do(ie.api, q), http.StatusBadRequest, "invalid-request")
	wantProblem(t, ie.do(ie.api, documentKindsCall("", ie.cluster)), http.StatusUnauthorized, "unauthenticated")
}

// ginsys/bronzeward#1543: a thinned revision records the kinds of its own document, not its parent's,
// so a thinning that removes a whole document removes that kind. The kinds read counts the newest
// revision written for the machine, thinned or not, as the machine's role does.
func TestThinnedRevisionRecordsItsOwnKinds(t *testing.T) {
	t.Parallel()
	e := newThinEnv(t)
	e.readable()
	kindsOf := func(rev string) string {
		t.Helper()
		var kinds string
		if err := e.db.QueryRow(`SELECT coalesce(document_kinds::text, 'null') FROM import_base_revision WHERE id = $1`, rev).Scan(&kinds); err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(kinds, " ", "")
	}
	// Control: the seeded root was written with no record of its kinds, so it sets none.
	if got := kindsOf(e.applied.ibr); got != "null" {
		t.Fatalf("control: the root's kinds %s", got)
	}
	whole := e.thinned("k-thin-whole-0123456789", "doc[0]/BWSYNTH-removable")
	if got := kindsOf(whole.Entry.Revision); got != `{"kinds":["ExtraConfig"],"legacy":true}` {
		t.Fatalf("kinds of the thinned revision with both documents: %s", got)
	}
	wantKinds(t, e.env, e.cluster, `{"kinds":["ExtraConfig"],"legacy":true}`)
	smaller := e.thinned("k-thin-small-01234567890", "doc[1]")
	if got := kindsOf(smaller.Entry.Revision); got != `{"kinds":[],"legacy":true}` {
		t.Fatalf("kinds of the thinned revision without the second document: %s", got)
	}
	wantKinds(t, e.env, e.cluster, `{"kinds":[],"legacy":true}`)
}
