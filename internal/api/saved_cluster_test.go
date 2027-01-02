package api

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
)

// The cluster a later release saved (persistence-api.md §11.1). Nothing in this release sets the mark,
// so each test sets it.

func markSaved(t *testing.T, db execer, cluster string) {
	t.Helper()
	mustExec(t, db, `UPDATE cluster SET saved = true WHERE id = $1`, cluster)
}

func wantSavedCluster(t *testing.T, ref *refusal) {
	t.Helper()
	if ref == nil || ref.extra["rule"] != "saved-cluster" {
		t.Fatalf("refusal %v; want rule saved-cluster", ref)
	}
}

func TestSavedClusterPublicationRequest(t *testing.T) {
	t.Parallel()
	d := newDraftEnv(t)
	h := d.publisher(options{})
	markSaved(t, d.db, d.cluster)
	rec := d.publish(h, d.etag, d.key(), `{}`)
	wantProblem(t, rec, http.StatusConflict, "conflict")
	if !strings.Contains(rec.Body.String(), `"rule":"saved-cluster"`) {
		t.Fatalf("answer %s", rec.Body)
	}
	if n := count(t, d.db, `SELECT count(*) FROM operation WHERE kind = 'publish'`); n != 0 {
		t.Fatalf("%d publish operations queued", n)
	}
	mustExec(t, d.db, `UPDATE cluster SET saved = false WHERE id = $1`, d.cluster)
	decode[operationBody](t, d.publish(h, d.etag, d.key(), `{}`), http.StatusAccepted)
}

func TestSavedClusterPublishCommit(t *testing.T) {
	t.Parallel()
	p := newPublishEnv(t)
	markSaved(t, p.db, p.cluster)
	wantSavedCluster(t, p.refused(http.StatusConflict, "conflict"))
}

// A release that was committed before the mark is still answered to a retry of its commit (§6.2).
func TestSavedClusterPublishRetry(t *testing.T) {
	t.Parallel()
	p := newPublishEnv(t)
	rel, ref := p.commit()
	if ref != nil {
		t.Fatalf("refused: %v", ref)
	}
	markSaved(t, p.db, p.cluster)
	if again, ref := p.commit(); ref != nil || again != rel {
		t.Fatalf("retry %s %v; want %s", again, ref, rel)
	}
}

// The mark set while the commit waits for the machine states is seen by it.
func TestSavedClusterPublishCommitRace(t *testing.T) {
	t.Parallel()
	p := newPublishEnv(t)
	p.hold(`SELECT 1 FROM machine_state WHERE machine = $1 FOR UPDATE`, p.machine)
	markSaved(t, p.held, p.cluster)
	wantSavedCluster(t, p.refused(http.StatusConflict, "conflict"))
}

// A claimed job of a saved cluster ends failed before anything is read for its compilation.
func TestSavedClusterPublishWorker(t *testing.T) {
	t.Parallel()
	b := newBuildEnv(t)
	mustExec(t, b.db, `DELETE FROM operation WHERE id = $1`, b.job.op)
	a := b.workerWith("run-1/1/a", t.Context(), idle, options{})
	b.a = a
	kv, _ := b.publicationReader()
	op := b.queuePublish(1)
	j, ok := b.claim(a)
	if !ok || j.op != op {
		t.Fatalf("claim %+v %v; want %s", j, ok, op)
	}
	markSaved(t, b.db, b.cluster)
	a.runPublish(t.Context(), j)
	if state, _, _ := b.ended(op); state != "failed" {
		t.Fatalf("operation %s", state)
	}
	if n := count(t, b.db, `SELECT count(*) FROM operation WHERE id = $1 AND error->>'rule' = 'saved-cluster'`, op); n != 1 {
		t.Fatal("the operation does not end with the saved-cluster problem")
	}
	if reads := kv.readVersions(); len(reads) != 0 || count(t, b.db, `SELECT count(*) FROM observation_start`) != 0 {
		t.Fatalf("the job was compiled: %d key reads", len(reads))
	}
}

// A release from before the first save reads as it always did: its places are its records (§3.8).
func TestSavedClusterRuleApprovesPublished(t *testing.T) {
	t.Parallel()
	m := newMatchEnv(t, true)
	rule := m.applyRule(t)
	markSaved(t, m.db, m.cluster)
	m.wantRuled(t, m.apply(t), rule.ID)
}

// The mark set while a plan's creation waits for the machine state is seen by it.
func TestSavedClusterPlanMarkRace(t *testing.T) {
	t.Parallel()
	p := newPlanEnv(t)
	publisher := p.human("h-publisher")
	tx, err := p.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	mustExec(t, tx, `SELECT 1 FROM machine_state WHERE machine = $1 FOR UPDATE`, p.machine)
	markSaved(t, tx, p.cluster)
	var holder int
	if err := tx.QueryRow(`SELECT pg_backend_pid()`).Scan(&holder); err != nil {
		t.Fatal(err)
	}
	body := adoptBody(p.applied.rel, p.machine, "")
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- p.plan(publisher, "k-plan-mark-race0000", body) }()
	waitBlockedBy(t, p.db, holder)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if doc := wantProblem(t, <-done, http.StatusConflict, "conflict"); doc["rule"] != "not-desired" {
		t.Fatalf("rule %v", doc["rule"])
	}
}

// A release reads a secret whose source or whose override is an own text it was compiled from
// (§11.1), of a saved cluster and of an unsaved one: without the row, the same record is refused.
func TestSavedClusterReleaseReadsOwnText(t *testing.T) {
	t.Parallel()
	d := newDraftEnv(t)
	own := id.New(id.OwnText)
	record := func(source, outcome string) string {
		return `[{"reference":"registry/example-pass","version":3,"source":{"revision":"` + source + `","digest":"` + hexB +
			`","path":"doc[0]/machine/registries","occurrence":0},` + outcome + `}]`
	}
	output := `"output":"doc[0]/machine/registries"`
	override := `"overriddenBy":{"revision":"` + own + `","digest":"` + hexB + `"}`
	cases := []struct {
		name, stored string
		listed       bool
		overridden   bool // the own text stands as the override, else as the source
		status       int
	}{
		{"a source at an own text", record(own, output), true, false, http.StatusOK},
		{"an override by an own text", record("{ibr}", override), true, true, http.StatusOK},
		{"a source at an own text of no release", record(own, output), false, false, http.StatusInternalServerError},
		{"an override by an own text of no release", record("{ibr}", override), false, true, http.StatusInternalServerError},
	}
	mustExec(t, d.db, `INSERT INTO own_text (id, cluster, document, embedded) VALUES ($1, $2, '', '[]')`, own, d.cluster)
	var reviews []string
	for i, c := range cases {
		draft := d.draft
		if i > 0 {
			rec := d.do(d.api, call{method: "POST", path: prefix + "/drafts", token: d.human("h-author"),
				key: "k-draft-own-text-0000" + string(rune('0'+i)), body: `{"cluster":"` + d.cluster + `","title":"own text"}`})
			draft = decode[draftBody](t, rec, http.StatusCreated).ID
		}
		d.releaseRows = nil
		if c.listed {
			d.releaseRows = func(tx *sql.Tx, rel string) {
				mustExec(t, tx, `INSERT INTO release_own_text (release, cluster, own_text) VALUES ($1, $2, $3)`, rel, d.cluster, own)
			}
		}
		reviews = append(reviews, "/releases/"+d.release(draft, 1, c.stored).rel+"/machines/"+d.machine+"/review")
	}
	for _, saved := range []bool{false, true} {
		if saved {
			markSaved(t, d.db, d.cluster)
		}
		for i, c := range cases {
			rec := d.get(reviews[i])
			if rec.Code != c.status {
				t.Errorf("saved %v, %s: %d %s; want %d", saved, c.name, rec.Code, rec.Body, c.status)
				continue
			}
			if c.status != http.StatusOK {
				continue
			}
			p := decode[reviewBody](t, rec, http.StatusOK).Provenance
			if len(p) != 1 || (p[0].Source.Revision == own) == c.overridden ||
				(p[0].OverriddenBy != nil && p[0].OverriddenBy.Revision == own) != c.overridden {
				t.Errorf("saved %v, %s: %s", saved, c.name, rec.Body)
			}
		}
	}
}

// A waiting change whose text holds a reference, which only a later release writes, does not fit and
// can be undone.
func TestSavedClusterWaitingChangeWithReference(t *testing.T) {
	t.Parallel()
	e := newComparisonEnv(t, comparisonImport(t, "a"), comparisonFragment(), "")
	author := e.human("h-author")
	change := e.row("all", "set", "", "/machine/env/BW_OTHER", "v")
	if raw, b := e.compare(author); len(b.Blocked) != 0 {
		t.Fatalf("the control: %s", raw)
	}
	mustExec(t, e.db, `UPDATE waiting_change SET text = '!bwref registry/x' WHERE id = $1`, change)
	mustExec(t, e.db, `INSERT INTO waiting_change_reference (change, name, kind, version, encoding, generation)
		VALUES ($1, 'registry/x', 'string', 1, NULL, $2)`, change,
		"gen/"+e.cluster+"/"+id.New(id.Ingestion)+"/"+strings.Repeat("a", 8))
	markSaved(t, e.db, e.cluster)
	raw, b := e.compare(author)
	if len(b.Blocked) != 1 || b.Blocked[0].Kind != blockedDoesNotFit || b.Blocked[0].Change != change {
		t.Fatalf("%s", raw)
	}
	var rev int
	if err := e.db.QueryRow(`SELECT revision FROM waiting_change WHERE id = $1`, change).Scan(&rev); err != nil {
		t.Fatal(err)
	}
	rec := e.do(e.api, call{method: "DELETE", path: prefix + "/clusters/" + e.cluster + "/changes/" + change +
		"?baseRevision=" + strconv.Itoa(rev), token: author, key: "k-undo-reference-0001"})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("undo: %d %s", rec.Code, rec.Body)
	}
	if n := count(t, e.db, `SELECT (SELECT count(*) FROM waiting_change WHERE id = $1)
		+ (SELECT count(*) FROM waiting_change_reference WHERE change = $1)`, change); n != 0 {
		t.Fatalf("%d rows of the undone change are left", n)
	}
}

// A write over a waiting change puts a new text in its row, so the references of the old one go.
func TestSavedClusterReplacedChangeDropsReferences(t *testing.T) {
	t.Parallel()
	c := newChangeEnv(t, nil)
	c.imported("machine", "h-importer")
	author := c.human("h-author")
	replaced := decode[map[string]any](t, c.post(author, set("all", "", "/machine/env/BW_X", "one")), http.StatusCreated)
	kept := decode[map[string]any](t, c.post(author, set("all", "", "/machine/env/BW_Y", "one")), http.StatusCreated)
	for _, row := range []map[string]any{replaced, kept} {
		mustExec(t, c.db, `INSERT INTO waiting_change_reference (change, name, kind, version, encoding, generation)
			VALUES ($1, 'registry/x', 'string', 1, NULL, $2)`, row["id"],
			"gen/"+c.cluster+"/"+id.New(id.Ingestion)+"/"+strings.Repeat("a", 8))
	}
	decode[map[string]any](t, c.post(author, set("all", "", "/machine/env/BW_X", "two", replaced["revision"].(float64))), http.StatusOK)
	rows := func(change any) int {
		return count(t, c.db, `SELECT count(*) FROM waiting_change_reference WHERE change = $1`, change)
	}
	if rows(replaced["id"]) != 0 || rows(kept["id"]) != 1 {
		t.Fatalf("%d references of the replaced change, %d of the other", rows(replaced["id"]), rows(kept["id"]))
	}
}
