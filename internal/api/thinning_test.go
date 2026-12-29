package api

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
)

// seededBase is the import base d.release writes for d.machine in place of 'machine: {}': its document,
// its embedded declarations (JSON) and its reference names; with parent set, a thinned revision of that
// parent and no baseline of its own.
type seededBase struct {
	document, embedded string
	references         []string
	parent             string
}

// thinRoot is the import base of the machine's Applied release in these tests: two documents; two
// references, one of them held by a container an alias also stands for; an anchor a kept alias uses; a
// list; and an embedded document.
const thinRoot = `machine:
  type: worker
  token: !bwref registry/pass
  network:
    hostname: w1
  files:
    - path: /a
cluster:
  id: abc
  holder: &holder
    secret: !bwref registry/pass2
  second: *holder
extra: &keepme
  a: b
use: *keepme
BWSYNTH-removable:
  x: 1
---
kind: ExtraConfig
blob: "a: 1\n"
`

const thinEmbedded = `[{"path":"doc[1]/blob","format":"yaml"}]`

// thinEnv is a plan environment whose Applied import base is thinRoot, authored by the warden h-approver,
// with a second, open draft to thin it in.
type thinEnv struct {
	*planEnv
	warden, wardenID string
	open, etag       string
}

func newThinEnv(t *testing.T) *thinEnv {
	t.Helper()
	return newThinEnvOn(t, seededBase{document: thinRoot, embedded: thinEmbedded, references: []string{"registry/pass", "registry/pass2"}})
}

// newThinEnvOn is newThinEnv with the given import base as the Applied one.
func newThinEnvOn(t *testing.T, base seededBase) *thinEnv {
	t.Helper()
	var wardenID string
	p := newPlanEnv(t, func(d *draftEnv) {
		wardenID = d.principalOf("h-approver")
		d.importedBy = wardenID
		d.base = &base
	})
	p.base = nil
	e := &thinEnv{planEnv: p, wardenID: wardenID, warden: p.human("h-approver")}
	rec := p.do(p.api, call{method: "POST", path: prefix + "/drafts", token: p.human("h-author"), key: "k-thin-draft-0123456789",
		body: `{"cluster":"` + p.cluster + `","title":"thin"}`})
	e.open, e.etag = decode[draftBody](t, rec, http.StatusCreated).ID, rec.Header().Get("ETag")
	return e
}

// readable records that the Applied import base was read from the machine itself, so that an author
// reads its document (the document read's rule).
func (e *thinEnv) readable() {
	e.t.Helper()
	claim, op := id.New(id.Ingestion), id.New(id.Operation)
	mustExec(e.t, e.db, `INSERT INTO staging_claim (id, mode, state, owner, owner_gen, owner_epoch, lease_until, expires_at,
		principal, idempotency_key, cluster, machine, kind, source, created_at)
		SELECT $1, 'transient', 'held', 'run/1/start', 1, epoch, now() + interval '1 minute', now() + interval '1 hour',
		$4, 'k-' || $1, $2, $3, 'import', 'machine', now() FROM installation_state`, claim, e.cluster, e.machine, e.seed)
	mustExec(e.t, e.db, `INSERT INTO operation (id, kind, state, epoch, owner, owner_gen, owner_epoch, lease_until, last_event,
		draft, draft_revision, ingestion, result, created_by, created_by_kind, created_role, created_at)
		SELECT $1, 'ingest', 'succeeded', epoch, 'run/1/start', 1, epoch, now() + interval '1 minute', 2, $2, 1, $3,
		jsonb_build_object('importBaseRevision', $4::text), $5, 'human', 'warden', now()
		FROM installation_state`, op, e.draft, claim, e.applied.ibr, e.seed)
}

func (e *thinEnv) thin(token, key string, remove ...string) *httptest.ResponseRecorder {
	e.t.Helper()
	b, err := json.Marshal(map[string][]string{"remove": remove})
	if err != nil {
		e.t.Fatal(err)
	}
	return e.do(e.api, call{method: "PUT", path: prefix + "/drafts/" + e.open + "/import-bases/" + e.machine, token: token, key: key,
		ifMatch: e.etag, body: string(b)})
}

type thinBody struct {
	Draft string `json:"draft"`
	Entry struct {
		Kind, Machine, Revision string
	} `json:"entry"`
}

// thinned makes the warden's thinning and holds the answer to a 200, moving the held ETag.
func (e *thinEnv) thinned(key string, remove ...string) thinBody {
	e.t.Helper()
	rec := e.thin(e.warden, key, remove...)
	b := decode[thinBody](e.t, rec, http.StatusOK)
	e.etag = rec.Header().Get("ETag")
	return b
}

func (e *thinEnv) document(token, rev string) *httptest.ResponseRecorder {
	return e.do(e.api, call{method: "GET", path: prefix + "/import-base-revisions/" + rev + "/document", token: token})
}

// docs decodes a multi-document stream, aliases read as the nodes they stand for.
func docs(t *testing.T, text string) []any {
	t.Helper()
	var out []any
	dec := yaml.NewDecoder(strings.NewReader(text))
	for {
		var v any
		if err := dec.Decode(&v); err != nil {
			break
		}
		out = append(out, v)
	}
	return out
}

// PA §3.2.2 "The route", "The thinned revision", "The draft's slot", §16 "the route": a warden thins the
// Applied import base: the revision has the Applied one as its parent, the warden as author, the document
// less the removed nodes only, every reference row, the declarations of what remains, and no baseline;
// the draft's slot holds it; the later write replaces it, its paths read against the root again; no
// operation, claim or generation is made; a replay answers the same.
func TestThinningDerivesTheRevision(t *testing.T) {
	t.Parallel()
	e := newThinEnv(t)
	e.readable()
	ops := count(t, e.db, `SELECT (SELECT count(*) FROM operation) + (SELECT count(*) FROM staging_claim)`)
	if ops == 0 {
		t.Fatal("control: the seeded operations and claims are not counted")
	}
	generations := func() int {
		return count(t, e.db, `SELECT count(DISTINCT generation) FROM import_base_reference`)
	}
	was := generations()
	rec := e.thin(e.warden, "k-thin-first-0123456789", "doc[0]/machine/network", "doc[1]", "doc[0]/BWSYNTH-removable", "doc[0]/extra", "doc[0]/use")
	b := decode[thinBody](t, rec, http.StatusOK)
	etag := rec.Header().Get("ETag")
	if b.Draft != e.open || b.Entry.Kind != "import-base" || b.Entry.Machine != e.machine || id.MustHave(b.Entry.Revision, id.ImportBase) != nil ||
		etag == "" || etag == e.etag {
		t.Fatalf("answer %s, ETag %q was %q", rec.Body, etag, e.etag)
	}
	rev := b.Entry.Revision
	var parent, author, document, role string
	var embedded []byte
	if err := e.db.QueryRow(`SELECT parent, author, document, embedded, coalesce(machine_role, '') FROM import_base_revision WHERE id = $1`, rev).
		Scan(&parent, &author, &document, &embedded, &role); err != nil {
		t.Fatal(err)
	}
	if parent != e.applied.ibr || author != e.wardenID {
		t.Fatalf("parent %s (want %s), author %s (want %s)", parent, e.applied.ibr, author, e.wardenID)
	}
	if n := count(t, e.db, `SELECT count(*) FROM import_base_revision WHERE id = $1 AND baseline_ciphertext IS NULL AND baseline_digest IS NULL
		AND baseline_digest_key IS NULL AND configuration_digest IS NULL AND filled_hostname IS NULL AND filled_hostname_equal IS NULL`, rev); n != 1 {
		t.Fatal("the thinned revision holds a baseline, a digest or a removed-hostname record")
	}
	// The derived document differs from the root by the removed nodes only: the root decoded, with
	// those nodes deleted by hand, is the derived one.
	want := docs(t, thinRoot)
	machine := want[0].(map[string]any)["machine"].(map[string]any)
	delete(machine, "network")
	for _, k := range []string{"BWSYNTH-removable", "extra", "use"} {
		delete(want[0].(map[string]any), k)
	}
	want = want[:1]
	if got := docs(t, document); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("derived document\n%s\nwant %v", document, want)
	}
	// The declarations of what remains: the second document went, with its embedded document.
	if string(embedded) != `[]` {
		t.Fatalf("embedded %s", embedded)
	}
	if n := count(t, e.db, `SELECT count(*) FROM import_base_reference c JOIN import_base_reference p ON p.name = c.name AND p.revision = $2
		WHERE c.revision = $1 AND p.kind = c.kind AND p.version = c.version AND p.generation = c.generation`, rev, parent); n != 2 ||
		count(t, e.db, `SELECT count(*) FROM import_base_reference WHERE revision = $1`, rev) != 2 {
		t.Fatalf("%d of the parent's 2 reference rows copied", n)
	}
	if n := count(t, e.db, `SELECT count(*) FROM draft_entry WHERE draft = $1 AND machine = $2 AND kind = 'import-base' AND import_base_revision = $3`,
		e.open, e.machine, rev); n != 1 {
		t.Fatalf("%d slots", n)
	}
	if after := count(t, e.db, `SELECT (SELECT count(*) FROM operation) + (SELECT count(*) FROM staging_claim)`); after != ops || generations() != was {
		t.Fatalf("operations and claims %d (was %d), generations %d (was %d)", after, ops, generations(), was)
	}
	if again := e.thin(e.warden, "k-thin-first-0123456789", "doc[0]/machine/network", "doc[1]", "doc[0]/BWSYNTH-removable", "doc[0]/extra", "doc[0]/use"); again.Code != http.StatusOK ||
		again.Body.String() != rec.Body.String() {
		t.Fatalf("replay %d %s", again.Code, again.Body)
	}
	if n := count(t, e.db, `SELECT count(*) FROM import_base_revision WHERE parent = $1`, parent); n != 1 {
		t.Fatalf("%d thinned revisions after the replay", n)
	}
	// A later write replaces the slot: its paths are read against the root again, not against the
	// revision it replaces, so a path the first removed is still there to remove.
	e.etag = etag
	second := e.thinned("k-thin-second-012345678", "doc[0]/machine/network")
	if second.Entry.Revision == rev || count(t, e.db, `SELECT count(*) FROM draft_entry WHERE draft = $1 AND machine = $2 AND import_base_revision = $3`,
		e.open, e.machine, second.Entry.Revision) != 1 || count(t, e.db, `SELECT count(*) FROM draft_entry WHERE draft = $1`, e.open) != 1 {
		t.Fatalf("the slot after the second write: %+v", second)
	}
	// The summary names the parent to a caller who reads it, and the root names none.
	sum := decode[map[string]any](t, e.do(e.api, call{method: "GET", path: prefix + "/import-base-revisions/" + second.Entry.Revision, token: e.warden}),
		http.StatusOK)
	root := decode[map[string]any](t, e.do(e.api, call{method: "GET", path: prefix + "/import-base-revisions/" + parent, token: e.warden}), http.StatusOK)
	if sum["parent"] != parent {
		t.Fatalf("summary parent %v, want %s", sum["parent"], parent)
	}
	if v, ok := root["parent"]; !ok || v != nil {
		t.Fatalf("an ingested revision's parent: %v, present %v", v, ok)
	}
}

// PA §3.2.2 "The paths": each refusal is 422 validation-failed, rule import-base, naming the path;
// nothing is written. The controls are the paths of TestThinningDerivesTheRevision, and the
// refusals' alias cases of the ingest package's own tests, which read aliases as plain nodes.
func TestThinningRefusesPaths(t *testing.T) {
	t.Parallel()
	e := newThinEnv(t)
	e.readable()
	was := count(t, e.db, `SELECT count(*) FROM import_base_revision`)
	n := 0
	for name, paths := range map[string][]string{
		"a node that is not there":                      {"doc[0]/nope"},
		"a document that is not there":                  {"doc[9]"},
		"an element of a list":                          {"doc[0]/machine/files/0"},
		"inside an identified embedded document":        {"doc[1]/blob|yaml/a"},
		"a node that holds a reference":                 {"doc[0]/machine/token"},
		"a container that holds one":                    {"doc[0]/cluster/holder"},
		"an alias of a container that holds one":        {"doc[0]/cluster/second"},
		"a whole document that holds one":               {"doc[0]"},
		"an anchor a kept alias uses":                   {"doc[0]/extra"},
		"a path through an alias":                       {"doc[0]/use/a"},
		"a path that is not one":                        {"machine"},
		"a path holding another of the request's paths": {"doc[0]/extra", "doc[0]/extra/a"},
	} {
		n++
		doc := wantProblem(t, e.thin(e.warden, fmt.Sprintf("k-thin-refused-%02d-0123456789", n), paths...), http.StatusUnprocessableEntity,
			"validation-failed")
		if doc["rule"] != "import-base" || doc["path"] == nil || doc["path"] == "" {
			t.Errorf("%s: %v", name, doc)
		}
	}
	if count(t, e.db, `SELECT count(*) FROM import_base_revision`) != was || count(t, e.db, `SELECT count(*) FROM draft_entry WHERE draft = $1`, e.open) != 0 {
		t.Fatal("a refusal wrote a revision or an entry")
	}
	wantProblem(t, e.thin(e.warden, "k-thin-none-012345678901"), http.StatusBadRequest, "invalid-request")
	many := make([]string, 257)
	for i := range many {
		many[i] = fmt.Sprintf("doc[0]/k%d", i)
	}
	wantProblem(t, e.thin(e.warden, "k-thin-many-012345678901", many...), http.StatusBadRequest, "invalid-request")
}

// PA §3.2.2 "The thinned revision": what the route stores reads back, each declaration on its document,
// also where the root holds documents with no content; a removal that leaves only such documents is
// refused and stores nothing (ginsys/bronzeward#1780).
func TestThinningStoresWhatReadsBack(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		root, remove string
		embedded     []string          // the declared paths of root
		want         map[string]string // the text that each declared path of the revision names; none: refused
	}{
		"an empty document behind the removed one": {"a: 1\n---\n---\ndata: \"k: x\"\n", "doc[0]",
			[]string{"doc[2]/data"}, map[string]string{"doc[0]/data": "k: x"}},
		"one that stands first in the root": {"---\n---\ndata: \"k: x\"\nb: 1\n", "doc[1]/b",
			[]string{"doc[1]/data"}, map[string]string{"doc[0]/data": "k: x"}},
		"one at the end": {"a: 1\n---\ndata: \"k: x\"\n---\n", "doc[0]",
			[]string{"doc[1]/data"}, map[string]string{"doc[0]/data": "k: x"}},
		"two in a row": {"a: 1\n---\n---\n---\ndata: \"k: x\"\n", "doc[0]",
			[]string{"doc[3]/data"}, map[string]string{"doc[0]/data": "k: x"}},
		"one in front and one in the middle": {"a: 1\n---\n---\ndata: \"k: x\"\n---\n---\ndata: \"k: y\"\n", "doc[0]",
			[]string{"doc[2]/data", "doc[4]/data"}, map[string]string{"doc[0]/data": "k: x", "doc[2]/data": "k: y"}},
		"only a comment is left": {"a: 1\n---\n# only\n", "doc[0]", nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			declared := []ingest.Embedded{} // the column holds a list, an empty one too
			for _, p := range c.embedded {
				declared = append(declared, ingest.Embedded{Path: p, Format: "yaml"})
			}
			b, err := json.Marshal(declared)
			if err != nil {
				t.Fatal(err)
			}
			e := newThinEnvOn(t, seededBase{document: c.root, embedded: string(b)})
			e.readable()
			rec := e.thin(e.warden, "k-thin-reads-0123456789", c.remove)
			if c.want == nil {
				if doc := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed"); doc["rule"] != "import-base" {
					t.Errorf("%v", doc)
				}
				if count(t, e.db, `SELECT count(*) FROM import_base_revision WHERE parent = $1`, e.applied.ibr) != 0 ||
					count(t, e.db, `SELECT count(*) FROM draft_entry WHERE draft = $1`, e.open) != 0 {
					t.Error("a refusal wrote a revision or an entry")
				}
				return
			}
			rev := decode[thinBody](t, rec, http.StatusOK).Entry.Revision
			var document string
			var embedded []byte
			if err := e.db.QueryRow(`SELECT document, embedded FROM import_base_revision WHERE id = $1`, rev).Scan(&document, &embedded); err != nil {
				t.Fatal(err)
			}
			var got []ingest.Embedded
			if err := json.Unmarshal(embedded, &got); err != nil {
				t.Fatal(err)
			}
			if _, err := ingest.Stored(document, ingest.Declarations{Embedded: got}); err != nil {
				t.Fatalf("%q with %s does not read back: %v", document, embedded, err)
			}
			decoded := docs(t, document)
			named := map[string]string{}
			for _, d := range got {
				p, err := ingest.ParsePath(d.Path)
				if err != nil {
					t.Fatal(err)
				}
				named[d.Path], _ = decoded[p.Doc].(map[string]any)["data"].(string)
			}
			if !maps.Equal(named, c.want) {
				t.Errorf("declared %q in %q; want %q", named, document, c.want)
			}
		})
	}
}

// PA §3.2.2 "The route": a person who holds warden, and nobody else; a machine with no Applied, a closed
// draft, a stale ETag and a machine of another cluster are refused as the sibling routes refuse them.
func TestThinningRoute(t *testing.T) {
	t.Parallel()
	e := newThinEnv(t)
	e.readable()
	for name, tok := range map[string]string{"viewer": e.human("h-viewer"), "author": e.human("h-author"), "publisher": e.human("h-publisher"),
		"service": e.robot} {
		wantProblem(t, e.thin(tok, "k-thin-no-"+name+"-0123456789", "doc[0]/extra", "doc[0]/use"), http.StatusForbidden, "forbidden")
	}
	if count(t, e.db, `SELECT count(*) FROM draft_entry WHERE draft = $1`, e.open) != 0 {
		t.Fatal("a refused caller wrote an entry")
	}
	// A machine of the cluster with no Applied release.
	put := func(draft, machine, etag, key string) *httptest.ResponseRecorder {
		return e.do(e.api, call{method: "PUT", path: prefix + "/drafts/" + draft + "/import-bases/" + machine, token: e.warden, key: key,
			ifMatch: etag, body: `{"remove":["doc[0]/extra","doc[0]/use"]}`})
	}
	if doc := wantProblem(t, put(e.open, e.applied.machine2, e.etag, "k-thin-noapplied-012345"), http.StatusConflict, "conflict"); doc["rule"] != "no-applied" {
		t.Fatalf("no Applied: %v", doc)
	}
	wantProblem(t, put(e.open, e.machine, `"0-stale"`, "k-thin-stale-0123456789"), http.StatusPreconditionFailed, "precondition-failed")
	wantProblem(t, put(e.draft, e.machine, e.etag, "k-thin-closed-012345678"), http.StatusConflict, "conflict")
	wantProblem(t, put(e.open, id.New(id.Machine), e.etag, "k-thin-nomachine-01234"), http.StatusNotFound, "not-found")
	if count(t, e.db, `SELECT count(*) FROM draft_entry WHERE draft = $1`, e.open) != 0 {
		t.Fatal("a refused request wrote an entry")
	}
	// An admin holds warden too, and is a person.
	if rec := e.thin(e.human("h-recovery"), "k-thin-admin-0123456789", "doc[0]/extra", "doc[0]/use"); rec.Code != http.StatusOK {
		t.Fatalf("an admin: %d %s", rec.Code, rec.Body)
	}
}

// PA §3.2.2 "Reading rule", §16 "the route": a warden who may not read the root's document gets the
// document read's refusal, whether the path exists, is missing or holds a reference, before any path
// is looked at. The control is the same three paths on a readable root, whose answers differ.
func TestThinningReadsTheRootFirst(t *testing.T) {
	t.Parallel()
	e := newThinEnv(t)
	paths := []string{"doc[0]/BWSYNTH-removable", "doc[0]/nope", "doc[0]/machine/token"}
	var first map[string]any
	for i, path := range paths {
		rec := e.thin(e.warden, fmt.Sprintf("k-thin-unread-%d-012345678", i), path)
		doc := wantProblem(t, rec, http.StatusConflict, "conflict")
		if doc["rule"] != "import-not-reviewed" {
			t.Fatalf("path %s: %v", path, doc)
		}
		delete(doc, "instance")
		if first == nil {
			first = doc
		} else if fmt.Sprint(first) != fmt.Sprint(doc) {
			t.Fatalf("the refusal for %s differs from the first's: %v, %v", path, doc, first)
		}
	}
	// The control: with the root readable, the same paths are told apart.
	e.readable()
	codes := map[int]bool{}
	for i, path := range paths {
		rec := e.thin(e.warden, fmt.Sprintf("k-thin-read-%d-0123456789", i), path)
		codes[rec.Code] = true
		if rec.Code == http.StatusOK {
			e.etag = rec.Header().Get("ETag")
		}
	}
	if !codes[http.StatusOK] || !codes[http.StatusUnprocessableEntity] {
		t.Fatalf("control: a readable root answered %v, so the paths are not told apart", codes)
	}
}

// PA §3.2.2 "Reading rule", §16 "no path in any table or log line, with a control that logs one": a path
// is in the answer of a refusal and nowhere else, whether the request is refused or not.
func TestThinningStoresAndLogsNoPath(t *testing.T) {
	t.Parallel()
	e := newThinEnv(t)
	e.readable()
	const refused, removed = "doc[0]/BWSYNTH-refused-path", "doc[0]/BWSYNTH-removable"
	rec := e.thin(e.warden, "k-thin-log-refused-0123", refused)
	if doc := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed"); doc["path"] != refused {
		t.Fatalf("the refusal names %v", doc["path"])
	}
	e.thinned("k-thin-log-removed-0123", removed)
	found := func(sub string) string {
		var tables []string
		rows, err := e.db.Query(`SELECT quote_ident(tablename) FROM pg_tables WHERE schemaname = current_schema()`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatal(err)
			}
			tables = append(tables, name)
		}
		if len(tables) == 0 {
			t.Fatal("no tables read")
		}
		for _, name := range tables {
			if n := count(t, e.db, `SELECT count(*) FROM `+name+` t WHERE t::text LIKE '%' || $1 || '%'`, sub); n != 0 {
				return name
			}
		}
		return ""
	}
	for _, p := range []string{refused, removed} {
		if table := found(p); table != "" || e.logged(p) {
			t.Fatalf("the path %s is in table %q or a log line", p, table)
		}
	}
	// The controls: the same two reads find a path where one is written.
	e.logf("%s", removed)
	mustExec(t, e.db, `INSERT INTO import_copy_hide (revision, reason, principal, principal_kind, role, act, epoch, at)
		SELECT $1, $2, p.id, 'human', 'warden', a.id, (SELECT epoch FROM installation_state), now()
		FROM principal p, act a WHERE p.id = $3 AND a.id = (SELECT min(id) FROM act)`, e.target.ibr, refused, e.wardenID)
	if !e.logged(removed) || found(refused) != "import_copy_hide" {
		t.Fatalf("control: the log holds the path %v, the table read finds %q", e.logged(removed), found(refused))
	}
}

// PA §3.2.1, §3.2.2, §16 "readers": a thinned revision is read as its parent is: a hide of the parent
// recorded before it was thinned and one recorded after both hide it, and hiding it leaves the parent;
// the summary leaves `parent` out for a caller who may not read the parent's document.
func TestThinnedRevisionReaders(t *testing.T) {
	t.Parallel()
	author := func(e *thinEnv) string { return e.human("h-author") }
	for name, before := range map[string]bool{"the parent hidden before": true, "the parent hidden after": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newThinEnv(t)
			e.readable()
			if before {
				e.hide(e.applied.ibr)
			}
			rev := e.thinned("k-thin-readers-0123456789", "doc[0]/extra", "doc[0]/use").Entry.Revision
			if !before {
				// The control: before the hide, an author reads the thinned document.
				if rec := e.document(author(e), rev); rec.Code != http.StatusOK {
					t.Fatalf("control: an author's read of an unhidden thinned revision: %d %s", rec.Code, rec.Body)
				}
				e.hide(e.applied.ibr)
			}
			if doc := wantProblem(t, e.document(author(e), rev), http.StatusForbidden, "forbidden"); doc["rule"] != "copy-hidden" {
				t.Fatalf("a hidden parent's thinned revision: %v", doc)
			}
			if rec := e.document(e.warden, rev); rec.Code != http.StatusOK {
				t.Fatalf("a warden's read: %d %s", rec.Code, rec.Body)
			}
			// The summary: a caller who may not read the parent is not told which it is.
			sum := decode[map[string]any](t, e.do(e.api, call{method: "GET", path: prefix + "/import-base-revisions/" + rev, token: author(e)}),
				http.StatusOK)
			if _, ok := sum["parent"]; ok || sum["hidden"] == nil {
				t.Fatalf("an author's summary of the thinned revision: %v", sum)
			}
			if sum = decode[map[string]any](t, e.do(e.api, call{method: "GET", path: prefix + "/import-base-revisions/" + rev, token: e.warden}),
				http.StatusOK); sum["parent"] != e.applied.ibr {
				t.Fatalf("a warden's summary: %v", sum)
			}
		})
	}
	t.Run("a hide of a thinned revision whose parent is hidden answers already-hidden", func(t *testing.T) {
		t.Parallel()
		e := newThinEnv(t)
		e.readable()
		rev := e.thinned("k-thin-rehide-0123456789", "doc[0]/extra", "doc[0]/use").Entry.Revision
		// The control: before the parent is hidden, the thinned revision takes its own hide.
		other := e.thinned("k-thin-rehide-2-01234567", "doc[0]/BWSYNTH-removable").Entry.Revision
		e.hide(other)
		e.hide(e.applied.ibr)
		rec := e.do(e.api, hideCall(e.warden, "k-hide-again-0123456789", rev, "again"))
		if doc := wantProblem(t, rec, http.StatusConflict, "conflict"); doc["rule"] != "already-hidden" {
			t.Fatalf("a second hide through the parent: %v", doc)
		}
	})
	t.Run("a hide of the child waits for a hide of the parent that is committing", func(t *testing.T) {
		t.Parallel()
		e := newThinEnv(t)
		e.readable()
		rev := e.thinned("k-thin-race-hide-012345", "doc[0]/extra", "doc[0]/use").Entry.Revision
		// The parent's hide, as its route runs it: the machine's row first, then the record, not yet committed.
		tx, err := e.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback() //nolint:errcheck // a rolled-back transaction after Commit is the no-op
		mustExec(t, tx, `SELECT 1 FROM machine WHERE id = $1 FOR NO KEY UPDATE`, e.machine)
		mustExec(t, tx, `INSERT INTO import_copy_hide (revision, reason, principal, principal_kind, role, act, epoch, at)
			SELECT $1, 'racing', p.id, 'human', 'warden', a.id, (SELECT epoch FROM installation_state), now()
			FROM principal p, act a WHERE p.id = $2 AND a.id = (SELECT min(id) FROM act)`, e.applied.ibr, e.wardenID)
		answered := make(chan *httptest.ResponseRecorder, 1)
		go func() { answered <- e.do(e.api, hideCall(e.warden, "k-hide-race-0123456789", rev, "child")) }()
		// The child's request waits on the machine's row, held by the parent's transaction.
		if err := queryWaits(e.db, `SELECT 1 FROM machine WHERE id = $1 FOR NO KEY UPDATE`); err != nil {
			t.Fatal(err)
		}
		select {
		case rec := <-answered:
			t.Fatalf("the child's hide answered %d before the parent's hide committed: %s", rec.Code, rec.Body)
		default:
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		rec := <-answered
		if doc := wantProblem(t, rec, http.StatusConflict, "conflict"); doc["rule"] != "already-hidden" {
			t.Fatalf("the child's hide after the parent's: %v", doc)
		}
	})
	t.Run("hiding the thinned revision leaves the parent", func(t *testing.T) {
		t.Parallel()
		e := newThinEnv(t)
		e.readable()
		rev := e.thinned("k-thin-hide-child-012345", "doc[0]/extra", "doc[0]/use").Entry.Revision
		e.hide(rev)
		wantProblem(t, e.document(author(e), rev), http.StatusForbidden, "forbidden")
		if rec := e.document(author(e), e.applied.ibr); rec.Code != http.StatusOK {
			t.Fatalf("the parent after its child was hidden: %d %s", rec.Code, rec.Body)
		}
	})
}

// PA §3.2.2 "Publication", §16 "publication and after": a thinned entry holds only while its parent is
// the machine's Applied import base, at the snapshot and again in T3; otherwise 409 stale-input naming
// the machine, the parent and the root now. The control is the same entry with Applied unmoved.
func TestThinnedEntryIsStaleWhenAppliedMoved(t *testing.T) {
	t.Parallel()
	e := newThinEnv(t)
	e.readable()
	rev := e.thinned("k-thin-stale-pub-01234567", "doc[0]/extra", "doc[0]/use").Entry.Revision
	var draftRev int
	if err := e.db.QueryRow(`SELECT revision FROM draft WHERE id = $1`, e.open).Scan(&draftRev); err != nil {
		t.Fatal(err)
	}
	job := publishJob{draft: e.open, cluster: e.cluster, draftRev: draftRev}
	// The snapshot with Applied unmoved is not refused as stale.
	if _, ref, err := e.api.readSnapshot(t.Context(), job); err != nil || ref != nil && ref.code == "stale-input" {
		t.Fatalf("control: the snapshot with Applied unmoved: %v %v", ref, err)
	}
	// Applied moves to the other release, whose import base is not the entry's parent.
	mustExec(t, e.db, `UPDATE machine_state SET applied_release = $2 WHERE machine = $1`, e.machine, e.target.rel)
	_, ref, err := e.api.readSnapshot(t.Context(), job)
	if err != nil || ref == nil || ref.status != http.StatusConflict || ref.code != "stale-input" {
		t.Fatalf("the snapshot after Applied moved: %v %v", ref, err)
	}
	want := []map[string]any{{"machine": e.machine, "parent": e.applied.ibr, "root": e.target.ibr}}
	if fmt.Sprint(ref.extra["conflicts"]) != fmt.Sprint(want) {
		t.Fatalf("conflicts %v, want %v", ref.extra["conflicts"], want)
	}
	if n := count(t, e.db, `SELECT count(*) FROM draft WHERE id = $1 AND state = 'open'`, e.open); n != 1 || rev == "" {
		t.Fatal("the draft is not open")
	}
}

// The same condition in T3, which reads it under its locks (checkInputs): the control is the same unit
// with nothing moved.
func TestThinnedEntryIsStaleInT3(t *testing.T) {
	t.Parallel()
	j := publishJob{draft: drf, cluster: "cl"}
	u := releaseUnit{machines: []unitMachine{{machine: mch, importBase: "ibr_thin"}}}
	bases := map[string]string{mch: "ibr_thin"}
	if ref, err := checkInputs(j, u, "open", 0, nil, nil, bases, nil, nil, nil, map[string]string{mch: ""}, nil, false); ref != nil || err != nil {
		t.Fatalf("control: %v %v", ref, err)
	}
	moved := map[string][2]string{mch: {"ibr_parent", "ibr_root"}}
	ref, err := checkInputs(j, u, "open", 0, nil, nil, bases, moved, nil, nil, map[string]string{mch: ""}, nil, false)
	if err != nil || ref == nil || ref.status != http.StatusConflict || ref.code != "stale-input" {
		t.Fatalf("T3 with Applied moved: %v %v", ref, err)
	}
	want := []map[string]any{{"machine": mch, "parent": "ibr_parent", "root": "ibr_root"}}
	if fmt.Sprint(ref.extra["conflicts"]) != fmt.Sprint(want) {
		t.Fatalf("conflicts %v, want %v", ref.extra["conflicts"], want)
	}
}

// The commit itself (T3) refuses a thinned entry whose parent is not the machine's Applied import base,
// naming the machine, the parent and the root now; it makes no release and leaves the draft open. The
// control is the same entry on the Applied import base, which commits.
func TestPublishCommitThinnedEntry(t *testing.T) {
	t.Parallel()
	thin := func(t *testing.T, parent string, applied *publishEnv) string {
		rev := id.New(id.ImportBase)
		tx, err := applied.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, tx, `INSERT INTO import_base_revision (id, machine, parent, document, embedded, machine_role, created_at, author)
			SELECT $1, machine, id, document, embedded, machine_role, now(), author FROM import_base_revision WHERE id = $2`, rev, parent)
		mustExec(t, tx, `INSERT INTO import_base_reference (revision, name, kind, version, encoding, generation)
			SELECT $1, name, kind, version, encoding, generation FROM import_base_reference WHERE revision = $2`, rev, parent)
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		mustExec(t, applied.db, `DELETE FROM draft_entry WHERE draft = $1 AND machine = $2`, applied.job.draft, applied.machine)
		mustExec(t, applied.db, `INSERT INTO draft_entry (draft, cluster, kind, machine, import_base_revision)
			VALUES ($1, $2, 'import-base', $3, $4)`, applied.job.draft, applied.cluster, applied.machine, rev)
		applied.unit.machines[0].importBase = rev
		m := &applied.unit.machines[0]
		for i := range m.reproduction {
			m.reproduction[i].source = rev
		}
		for i := range m.provenance {
			if m.provenance[i].Source.Revision == parent {
				m.provenance[i].Source.Revision = rev
			}
		}
		return rev
	}
	t.Run("the parent is the Applied import base", func(t *testing.T) {
		t.Parallel()
		p := newPublishEnv(t)
		p.nextDraft()
		thin(t, p.ibr, p)
		if rel, ref := p.commit(); ref != nil || rel == "" {
			t.Fatalf("control: %s %v", rel, ref)
		}
	})
	t.Run("the parent is another import base", func(t *testing.T) {
		t.Parallel()
		p := newPublishEnv(t)
		p.nextDraft()
		other := id.New(id.ImportBase)
		mustExec(t, p.db, `INSERT INTO import_base_revision (id, machine, document, embedded, baseline_ciphertext, baseline_digest,
			baseline_digest_key, configuration_digest, created_at, author) VALUES ($1, $2, 'machine: {}', '[]', '\x01', $3, 'transit/baseline-digest:1', $3, now(),
			(SELECT min(id) FROM principal))`, other, p.machine, make([]byte, 32))
		thin(t, other, p)
		wantConflicts(t, p.refused(409, "stale-input"), map[string]any{"machine": p.machine, "parent": other, "root": p.ibr})
		if n := p.count(`SELECT count(*) FROM draft WHERE id = $1 AND state = 'open'`, p.job.draft); n != 1 {
			t.Fatal("the draft is not open")
		}
	})
}

// thinnedDesired seeds a release of the machine whose import base is a thinned revision of Applied's,
// with the Applied artifact's digest, and makes it Desired.
func (e *thinEnv) thinnedDesired(draftKey string) releaseSeed {
	e.t.Helper()
	e.base = &seededBase{document: "machine: {}", parent: e.applied.ibr}
	e.artifact = e.appliedDigest
	s := e.release(e.secondDraft(draftKey), 1, releaseProvenance)
	e.base, e.artifact = nil, nil
	mustExec(e.t, e.db, `UPDATE machine_state SET desired = $2 WHERE machine = $1`, e.machine, s.rel)
	return s
}

// PA §3.2.2 "Taking effect", §9.3, §16 "publication and after": a machine's pendingConvergence is true for a
// thinned Desired whose artifact is the Applied one, and unchanged for an ordinary adoption and
// re-import; formOnly stays false; an adopt plan of the thinned release is refused.
func TestThinnedDesiredIsPending(t *testing.T) {
	t.Parallel()
	e := newThinEnv(t)
	machine := func() machineBody {
		return decode[machineBody](t, e.do(e.api, call{method: "GET", path: prefix + "/machines/" + e.machine, token: e.human("h-viewer")}),
			http.StatusOK)
	}
	// The controls: a Desired release of the Applied artifact's own digest on an ordinary import base
	// (a re-import) is not pending.
	e.artifact = e.appliedDigest
	same := e.release(e.secondDraft("k-draft3-0123456789ab"), 1, releaseProvenance)
	e.artifact = nil
	mustExec(t, e.db, `UPDATE machine_state SET desired = $2 WHERE machine = $1`, e.machine, same.rel)
	if m := machine(); m.PendingConvergence {
		t.Fatalf("control: a re-import with the Applied digest is pending: %+v", m)
	}
	thin := e.thinnedDesired("k-draft4-0123456789ab")
	if m := machine(); !m.PendingConvergence || m.FormOnly {
		t.Fatalf("a thinned Desired with the Applied digest: pendingConvergence %v, formOnly %v", m.PendingConvergence, m.FormOnly)
	}
	// The adopt plan of the thinned release is refused; the same plan of the ordinary one is refused for
	// another reason.
	doc := wantProblem(t, e.plan(e.robot, "k-plan-thin-adopt-0123", adoptBody(thin.rel, e.machine, "")), http.StatusConflict, "conflict")
	if doc["rule"] != "thinned-import-base" {
		t.Fatalf("the adopt plan of a thinned release: %v", doc)
	}
	doc = wantProblem(t, e.plan(e.robot, "k-plan-ord-adopt-01234", adoptBody(same.rel, e.machine, "")), http.StatusConflict, "conflict")
	if doc["rule"] == "thinned-import-base" {
		t.Fatalf("control: the adopt plan of an ordinary release is refused as thinned: %v", doc)
	}
	if n := count(t, e.db, `SELECT count(*) FROM plan`); n != 0 {
		t.Fatalf("%d plans written by the refusals", n)
	}
}

// PA §3.2.2 "Taking effect", §10.3.3, §16 "no standing rule approves the first apply": an apply-config
// plan of a thinned release is made proposed though a rule fits the same plan of an ordinary one.
func TestStandingRuleDoesNotApproveThinnedBase(t *testing.T) {
	t.Parallel()
	m := newMatchEnv(t, true)
	rule := m.applyRule(t)
	m.wantRuled(t, m.apply(t), rule.ID) // the control: the rule fits before the base is thinned
	thin := id.New(id.ImportBase)
	mustExec(t, m.db, `INSERT INTO import_base_revision (id, machine, parent, document, embedded, machine_role, created_at, author)
		VALUES ($1, $2, $3, 'machine: {}', '[]', 'worker', now(), $4)`, thin, m.machine, m.target.ibr, m.seed)
	m.alter(t, "release_machine", `UPDATE release_machine SET import_base_revision = $1 WHERE release = $2 AND machine = $3`,
		thin, m.target.rel, m.machine)
	m.wantProposed(t, m.apply(t))
}

// PA §3.2.2 "The thinned revision": a release compiled on a thinned import base records form only false,
// though its remaining configuration is the compiled one's in form. The control is the release of the
// same document on the import base it was thinned from, which records true.
func TestReleaseOnAThinnedBaseIsNotFormOnly(t *testing.T) {
	t.Parallel()
	b := newBuildEnv(t)
	b.emptyAssignment()
	ordinary, digest := b.published()
	b.adopted(ordinary, digest)
	thinned := b.republish("k-formonly-thinned-0123", func() {
		rev := id.New(id.ImportBase)
		tx, err := b.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, tx, `INSERT INTO import_base_revision (id, machine, parent, document, embedded, machine_role, created_at, author)
			SELECT $1, machine, id, document, embedded, machine_role, now(), author FROM import_base_revision WHERE id = $2`, rev, b.ibr)
		mustExec(t, tx, `INSERT INTO import_base_reference (revision, name, kind, version, encoding, generation)
			SELECT $1, name, kind, version, encoding, generation FROM import_base_reference WHERE revision = $2`, rev, b.ibr)
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		mustExec(t, b.db, `DELETE FROM draft_entry WHERE draft = $1 AND machine = $2`, b.draft, b.machine)
		mustExec(t, b.db, `INSERT INTO draft_entry (draft, cluster, kind, machine, import_base_revision)
			VALUES ($1, $2, 'import-base', $3, $4)`, b.draft, b.cluster, b.machine, rev)
	})
	formOnly := func(release string) bool {
		var v bool
		if err := b.db.QueryRow(`SELECT form_only FROM release_machine WHERE release = $1 AND machine = $2`, release, b.machine).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if !formOnly(ordinary) || formOnly(thinned) {
		t.Fatalf("form_only: the ordinary release %v (want true), the thinned release %v (want false)", formOnly(ordinary), formOnly(thinned))
	}
	// Once the thinned release is Applied, a draft that holds no import-base entry compiles on it again:
	// that release is not form only either.
	mustExec(t, b.db, `UPDATE machine_state SET applied_release = $2 WHERE machine = $1`, b.machine, thinned)
	if again := b.republish("k-formonly-thinned-again-1", func() {}); formOnly(again) {
		t.Fatal("a release compiled on the Applied thinned base, with no entry in its draft, records form_only true")
	}
}
