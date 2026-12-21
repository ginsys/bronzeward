package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

// A revision after the first keeps its name's version: another version is refused, and none is
// the version it was made for. A seeded v1.13 revision stands for a name made for a version the
// server no longer compiles.
func TestLibraryFragmentContractIsFixed(t *testing.T) {
	ie := newFragmentEnv(t, options{})
	d := &draftEnv{env: ie.env, cluster: ie.cluster, machine: ie.machine, draft: ie.draft, seed: id.New(id.Principal)}
	mustExec(t, ie.db, `INSERT INTO principal (id, kind, iss, sub, created_at) VALUES ($1, 'human', 'https://idp.test', 'seed', now())`, d.seed)
	frv := id.New(id.FragmentRevision)
	mustExec(t, ie.db, `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at, contract)
		VALUES ($1, NULL, 'kept', 'cluster', 'machine: {}', $2, '[]', now(), 'v1.13')`, frv, d.seed)
	mustExec(t, ie.db, `INSERT INTO fragment (id, cluster, scope, name, layer, head_revision_id, head_revision, etag_token, created_at)
		VALUES ($1, NULL, 'library', 'kept', 'cluster', $2, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, id.New(id.Fragment), frv)

	p := wantProblem(t, ie.putFragment("kept", libraryBody(t, "library", "v1.14", frv), ie.etag, "k-contract-fixed-0001"),
		http.StatusUnprocessableEntity, "validation-failed")
	if p["rule"] != "library-contract-fixed" || p["path"] != "contract" {
		t.Fatalf("problem %v; want rule library-contract-fixed at path contract", p)
	}
	e := updated(t, &ie.etag, ie.putFragment("kept", libraryBody(t, "library", "", frv), ie.etag, "k-contract-fixed-0002"))
	if n := count(t, ie.db, `SELECT count(*) FROM fragment_revision WHERE id = $1 AND contract = 'v1.13'`, e["revision"]); n != 1 {
		t.Fatalf("the later revision %v does not keep v1.13", e["revision"])
	}
	if !strings.HasPrefix(e["revision"].(string), "frv_") {
		t.Fatalf("entry %v", e)
	}
}
