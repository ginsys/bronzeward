package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
)

// The Talos version a shared (library) fragment is made for (persistence-api.md §3.1.1, §9.3): the
// revision's `contract`, required with the first revision of a name, kept by the revisions after it,
// and never sent for a cluster's own fragment. The cases speak HTTP and SQL alone.

const contractDoc = "machine:\n  nodeLabels:\n    tier: edge\n"

// libraryBody is a shared fragment PUT body; contract "" leaves the member out, and base "" too.
func libraryBody(t *testing.T, scope, contract, base string) string {
	t.Helper()
	m := map[string]any{"scope": scope, "layer": "cluster", "document": contractDoc, "marks": []string{}}
	if contract != "" {
		m["contract"] = contract
	}
	if base != "" {
		m["baseRevision"] = base
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// revisionRead is GET /fragment-revisions/{id} as the author.
func (ie *ingestEnv) revisionRead(frv string) *httptest.ResponseRecorder {
	return ie.do(ie.api, call{method: "GET", path: prefix + "/fragment-revisions/" + frv, token: ie.human("h-author")})
}

// A shared fragment written with a version stores it on its revision, and the revision and its head
// answer it; a cluster's own fragment answers null.
func TestLibraryFragmentCarriesItsContract(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	e := updated(t, &ie.etag, ie.putFragment("made-for", libraryBody(t, "library", "v1.14", ""), ie.etag, "k-contract-lib-0001"))
	frv, _ := e["revision"].(string)
	if n := count(t, ie.db, `SELECT count(*) FROM fragment_revision WHERE id = $1 AND cluster IS NULL AND contract = 'v1.14'`, frv); n != 1 {
		t.Fatalf("the shared revision %s does not hold contract v1.14", frv)
	}
	if got := decode[map[string]any](t, ie.revisionRead(frv), http.StatusOK)["contract"]; got != "v1.14" {
		t.Fatalf("the revision answers contract %v; want v1.14", got)
	}

	own := updated(t, &ie.etag, ie.putFragment("own", fragmentPut(t, "cluster", contractDoc, []string{}, nil), ie.etag, "k-contract-own-0001"))
	body := decode[map[string]any](t, ie.revisionRead(own["revision"].(string)), http.StatusOK)
	if got, present := body["contract"]; !present || got != nil {
		t.Fatalf("a cluster revision answers contract %v (present %t); want null", got, present)
	}
}

// A shared fragment's first revision needs a version this server compiles; a cluster's own fragment
// takes none. Each refusal writes no revision and no entry and leaves the draft as it was.
func TestLibraryFragmentContractRefusals(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	for i, c := range []struct{ name, body, rule string }{
		{"no version", libraryBody(t, "library", "", ""), "library-contract"},
		{"an unsupported version", libraryBody(t, "library", "v1.13", ""), "library-contract"},
		{"a malformed version", libraryBody(t, "library", "1.14", ""), "library-contract"},
		{"a version at cluster scope", libraryBody(t, "cluster", "v1.14", ""), "cluster-contract"},
		{"an empty version", `{"scope":"library","contract":"","layer":"cluster","document":"machine: {}\n","marks":[]}`, "library-contract"},
		{"an empty version at cluster scope", `{"contract":"","layer":"cluster","document":"machine: {}\n","marks":[]}`, "cluster-contract"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := wantProblem(t, ie.putFragment("refused", c.body, ie.etag, "k-contract-refused-"+string(rune('a'+i))),
				http.StatusUnprocessableEntity, "validation-failed")
			if p["rule"] != c.rule || p["path"] != "contract" {
				t.Fatalf("problem %v; want rule %s at path contract", p, c.rule)
			}
			if n := count(t, ie.db, `SELECT (SELECT count(*) FROM fragment_revision WHERE name = 'refused')
				+ (SELECT count(*) FROM draft_source_entry WHERE draft = $1 AND name = 'refused')`, ie.draft); n != 0 {
				t.Fatalf("the refused write left %d rows", n)
			}
			if ie.currentETag(t) != ie.etag {
				t.Fatal("the refused write moved the draft")
			}
		})
	}
}

// A null contract is no contract and no absence: it is refused where the body is read, at either scope
// and over a name that already has a version, and nothing is written.
func TestLibraryFragmentContractNullIsRefused(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	seedShared(t, ie, "kept", "v1.14", false, false)
	for i, c := range []struct{ name, body string }{
		{"a first shared revision", `{"scope":"library","contract":null,"layer":"cluster","document":"machine: {}\n","marks":[]}`},
		{"a cluster revision", `{"contract":null,"layer":"cluster","document":"machine: {}\n","marks":[]}`},
	} {
		wantProblem(t, ie.putFragment("nulled", c.body, ie.etag, "k-contract-null-"+string(rune('a'+i))), http.StatusBadRequest, "invalid-request")
	}
	wantProblem(t, ie.putFragment("kept", `{"scope":"library","contract":null,"layer":"cluster","document":"machine: {}\n","marks":[]}`, ie.etag, "k-contract-null-c"),
		http.StatusBadRequest, "invalid-request")
	if n := count(t, ie.db, `SELECT count(*) FROM fragment_revision WHERE name IN ('nulled', 'kept')`); n != 1 {
		t.Fatalf("%d revisions of the two names; want only the seeded one", n)
	}
}

// A write waits for the revision another draft has inserted for the same new name and not yet
// committed, and then inherits its version: the lookup runs under the name's lock, as the revision
// number does. Read before the lock, it would see no revision and refuse the missing contract.
func TestLibraryFragmentContractWaitsForTheNamesLock(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := id.New(id.Principal)
	mustExec(t, ie.db, `INSERT INTO principal (id, kind, iss, sub, created_at) VALUES ($1, 'human', 'https://idp.test', 'seed-racy', now())`, author)
	other, err := ie.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer other.Rollback()
	if _, err := other.Exec(`INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at, contract)
		VALUES ($1, NULL, 'racy', 'cluster', 'machine: {}', $2, '[]', now(), 'v1.14')`, id.New(id.FragmentRevision), author); err != nil {
		t.Fatal(err)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- ie.putFragment("racy", libraryBody(t, "library", "", ""), ie.etag, "k-contract-lock-0001")
	}()
	// Commit only once PostgreSQL shows a session of this database waiting for the advisory lock the open
	// transaction holds: the write is then blocked by it, not merely slow to start. pg_locks spans every
	// database of the server, so a waiter of a parallel test must not count.
	var holder int
	if err := other.QueryRow(`SELECT pg_backend_pid()`).Scan(&holder); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); count(t, ie.db, `SELECT count(*) FROM pg_locks w
		JOIN pg_locks h ON h.locktype = 'advisory' AND h.granted AND h.pid = $1 AND h.database = w.database
			AND h.classid = w.classid AND h.objid = w.objid AND h.objsubid = w.objsubid
		WHERE w.locktype = 'advisory' AND NOT w.granted AND w.database = (SELECT oid FROM pg_database WHERE datname = current_database())`, holder) == 0; {
		select {
		case rec := <-done:
			t.Fatalf("the write did not wait for the name's lock: %d %s", rec.Code, rec.Body.String())
		case <-time.After(50 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("no session waited for the name's lock within 20 s")
		}
	}
	if err := other.Commit(); err != nil {
		t.Fatal(err)
	}
	rec := <-done
	e := updated(t, &ie.etag, rec)
	if n := count(t, ie.db, `SELECT count(*) FROM fragment_revision WHERE id = $1 AND contract = 'v1.14'`, e["revision"]); n != 1 {
		t.Fatalf("the revision %v did not inherit v1.14 from the one it waited for", e["revision"])
	}
}

// The database holds the same two rules the route does: a contract has the cluster's shape, and a
// revision of a cluster has none.
func TestFragmentRevisionContractConstraint(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	author := id.New(id.Principal)
	mustExec(t, ie.db, `INSERT INTO principal (id, kind, iss, sub, created_at) VALUES ($1, 'human', 'https://idp.test', 'seed', now())`, author)
	insert := func(cluster any, contract string) error {
		_, err := ie.db.Exec(`INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at, contract)
			VALUES ($1, $2, 'n', 'cluster', 'machine: {}', $3, '[]', now(), NULLIF($4, ''))`, id.New(id.FragmentRevision), cluster, author, contract)
		return err
	}
	for _, c := range []struct {
		name     string
		cluster  any
		contract string
		ok       bool
	}{
		{"a shared revision made for v1.14", nil, "v1.14", true},
		{"a shared revision with none", nil, "", true},
		{"a malformed version", nil, "1.14", false},
		{"a cluster revision with none", ie.cluster, "", true},
		{"a cluster revision with a version", ie.cluster, "v1.14", false},
	} {
		if err := insert(c.cluster, c.contract); (err == nil) != c.ok {
			t.Errorf("%s: error %v; want ok %t", c.name, err, c.ok)
		}
	}
}

// seedShared seeds a shared revision of name made for contract, and with head a shared head: at the
// revision, or removed. A v1.13 revision stands for a name made for a version the server no longer compiles.
func seedShared(t *testing.T, ie *ingestEnv, name, contract string, head, removed bool) (frv, frg string) {
	t.Helper()
	author := id.New(id.Principal)
	mustExec(t, ie.db, `INSERT INTO principal (id, kind, iss, sub, created_at) VALUES ($1, 'human', 'https://idp.test', $2, now())`, author, "seed-"+name)
	frv = id.New(id.FragmentRevision)
	mustExec(t, ie.db, `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at, contract)
		VALUES ($1, NULL, $2, 'cluster', 'machine: {}', $3, '[]', now(), $4)`, frv, name, author, contract)
	if !head {
		return frv, ""
	}
	frg = id.New(id.Fragment)
	var rev any = frv
	if removed {
		rev = nil
	}
	mustExec(t, ie.db, `INSERT INTO fragment (id, cluster, scope, name, layer, head_revision_id, head_revision, etag_token, created_at)
		VALUES ($1, NULL, 'library', $2, 'cluster', $3, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, frg, name, rev)
	return frv, frg
}

// A revision after the first keeps its name's version: another version is refused, an empty one too,
// and none is the version it was made for, whether the name's head holds the revision, is removed, or
// does not exist because the revision is another draft's or this one's own.
func TestLibraryFragmentContractIsFixed(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	frv, frg := seedShared(t, ie, "kept", "v1.13", true, false)
	for i, contract := range []string{"v1.14", ""} {
		body := libraryBody(t, "library", "v1.14", frv)
		if contract == "" {
			body = `{"scope":"library","contract":"","baseRevision":"` + frv + `","layer":"cluster","document":"machine: {}\n","marks":[]}`
		}
		p := wantProblem(t, ie.putFragment("kept", body, ie.etag, "k-contract-fixed-000"+string(rune('1'+i))),
			http.StatusUnprocessableEntity, "validation-failed")
		if p["rule"] != "library-contract-fixed" || p["path"] != "contract" {
			t.Fatalf("contract %q: problem %v; want rule library-contract-fixed at path contract", contract, p)
		}
	}
	e := updated(t, &ie.etag, ie.putFragment("kept", libraryBody(t, "library", "", frv), ie.etag, "k-contract-fixed-0003"))
	if n := count(t, ie.db, `SELECT count(*) FROM fragment_revision WHERE id = $1 AND contract = 'v1.13'`, e["revision"]); n != 1 {
		t.Fatalf("the later revision %v does not keep v1.13", e["revision"])
	}

	// The head answers the revision's contract: v1.13 here, and null once the head is removed.
	if got := decode[map[string]any](t, ie.do(ie.api, call{method: "GET", path: prefix + "/fragments/" + frg, token: ie.human("h-author")}),
		http.StatusOK)["contract"]; got != "v1.13" {
		t.Fatalf("the head answers contract %v; want v1.13", got)
	}
	_, gone := seedShared(t, ie, "gone", "v1.13", true, true)
	body := decode[map[string]any](t, ie.do(ie.api, call{method: "GET", path: prefix + "/fragments/" + gone, token: ie.human("h-author")}), http.StatusOK)
	if got, present := body["contract"]; !present || got != nil {
		t.Fatalf("a removed head answers contract %v (present %t); want null", got, present)
	}

	// A removed head still holds the name: the revision after it keeps the contract.
	e = updated(t, &ie.etag, ie.putFragment("gone", libraryBody(t, "library", "", ""), ie.etag, "k-contract-fixed-0004"))
	if n := count(t, ie.db, `SELECT count(*) FROM fragment_revision WHERE id = $1 AND contract = 'v1.13'`, e["revision"]); n != 1 {
		t.Fatalf("the revision after a removed head %v does not keep v1.13", e["revision"])
	}
	// A name no head holds yet, with a revision of another draft: the same.
	seedShared(t, ie, "unpublished", "v1.13", false, false)
	e = updated(t, &ie.etag, ie.putFragment("unpublished", libraryBody(t, "library", "", ""), ie.etag, "k-contract-fixed-0005"))
	if n := count(t, ie.db, `SELECT count(*) FROM fragment_revision WHERE id = $1 AND contract = 'v1.13'`, e["revision"]); n != 1 {
		t.Fatalf("the revision after an unpublished one %v does not keep v1.13", e["revision"])
	}
	// This draft's own first revision, written again with none.
	updated(t, &ie.etag, ie.putFragment("fresh", libraryBody(t, "library", "v1.14", ""), ie.etag, "k-contract-fixed-0006"))
	e = updated(t, &ie.etag, ie.putFragment("fresh", libraryBody(t, "library", "", ""), ie.etag, "k-contract-fixed-0007"))
	if n := count(t, ie.db, `SELECT count(*) FROM fragment_revision WHERE id = $1 AND contract = 'v1.14'`, e["revision"]); n != 1 {
		t.Fatalf("the second revision of a fresh name %v does not keep v1.14", e["revision"])
	}
}
