package api

import (
	"bytes"
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
)

const hideReason = "BWSYNTH-hide-reason: a token stood unmarked"

func hideCall(tok, k, rev, reason string) call {
	return call{method: "POST", path: prefix + "/import-base-revisions/" + rev + "/hides", token: tok, key: k,
		body: `{"reason":"` + reason + `"}`}
}

// hide is h-approver's (a warden's) hide of rev, which must succeed.
func (e *env) hide(rev string) {
	e.t.Helper()
	rec := e.do(e.api, hideCall(e.human("h-approver"), "k-hide-"+rev[4:20], rev, "found a value"))
	if rec.Code != http.StatusCreated {
		e.t.Fatalf("hide %s: %d %s", rev, rec.Code, rec.Body)
	}
}

// PA §3.2.1, §16 "the act": a warden and an admin hide a revision, one act and one record, the
// reason in neither the act nor a log line; every other caller is refused; a blank reason and one
// over the limit are refused; a second hide answers already-hidden; a retry replays; the record
// refuses an update and a delete.
func TestHideCopyAct(t *testing.T) {
	t.Parallel()
	p := newPlanEnv(t)
	warden := p.human("h-approver")
	rec := p.do(p.api, hideCall(warden, "k-hide-first-0123456", p.applied.ibr, hideReason))
	b := decode[map[string]any](t, rec, http.StatusCreated)
	act, _ := b["act"].(string)
	if b["revision"] != p.applied.ibr || b["reason"] != hideReason || b["role"] != "warden" || b["principalKind"] != "human" ||
		b["epoch"] != epoch(t, p.db) || id.MustHave(act, id.Act) != nil || b["at"] == nil || b["principal"] == nil {
		t.Fatalf("hide %s", rec.Body)
	}
	if n := count(t, p.db, `SELECT count(*) FROM import_copy_hide h JOIN act a ON a.id = h.act WHERE h.revision = $1
		AND h.reason = $2 AND h.role = 'warden' AND h.principal_kind = 'human' AND h.principal = a.principal
		AND a.action = 'import-base.hide' AND a.role = 'warden' AND a.subjects = ARRAY[$1, $3]`, p.applied.ibr, hideReason, p.machine); n != 1 {
		t.Fatalf("%d records with their act", n)
	}
	if n := count(t, p.db, `SELECT count(*) FROM act WHERE row_to_json(act)::text LIKE '%BWSYNTH-hide-reason%'`); n != 0 || p.logged("BWSYNTH-hide-reason") {
		t.Fatalf("the reason is in %d acts or a log line", n)
	}
	again := p.do(p.api, hideCall(warden, "k-hide-first-0123456", p.applied.ibr, hideReason))
	if again.Code != http.StatusCreated || again.Body.String() != rec.Body.String() || count(t, p.db, `SELECT count(*) FROM import_copy_hide`) != 1 {
		t.Fatalf("replay %d %s", again.Code, again.Body)
	}
	second := p.do(p.api, hideCall(p.human("h-recovery"), "k-hide-second-012345", p.applied.ibr, "again"))
	if pr := wantProblem(t, second, http.StatusConflict, "conflict"); pr["rule"] != "already-hidden" {
		t.Fatalf("second hide %s", second.Body)
	}
	if r := decode[map[string]any](t, p.do(p.api, hideCall(p.human("h-recovery"), "k-hide-admin-0123456", p.target.ibr, "found")),
		http.StatusCreated); r["role"] != "warden" {
		t.Fatalf("an admin's hide %v", r)
	}
	other := p.applied.machine2
	var third string
	if err := p.db.QueryRow(`SELECT id FROM import_base_revision WHERE machine = $1`, other).Scan(&third); err != nil {
		t.Fatal(err)
	}
	for name, tok := range map[string]string{"viewer": p.human("h-viewer"), "author": p.human("h-author"),
		"publisher": p.human("h-publisher"), "service": p.robot} {
		wantProblem(t, p.do(p.api, hideCall(tok, "k-hide-no-"+name+"-012345", third, "found")), http.StatusForbidden, "forbidden")
	}
	for i, reason := range []string{"", "   ", strings.Repeat("x", 1025)} {
		wantProblem(t, p.do(p.api, hideCall(warden, "k-hide-bad-012345678"+string(rune('a'+i)), third, reason)),
			http.StatusBadRequest, "invalid-request")
	}
	wantProblem(t, p.do(p.api, hideCall(warden, "k-hide-unknown-01234", id.New(id.ImportBase), "found")), http.StatusNotFound, "not-found")
	if n := count(t, p.db, `SELECT count(*) FROM import_copy_hide`); n != 2 {
		t.Fatalf("%d records after the refusals", n)
	}
	for _, q := range []string{`UPDATE import_copy_hide SET reason = 'other'`, `DELETE FROM import_copy_hide`} {
		if _, err := p.db.Exec(q); err == nil {
			t.Errorf("%s was accepted", q)
		}
	}

	// The later of two racing hides is refused as the second one is.
	var wg sync.WaitGroup
	codes := make([]*httptest.ResponseRecorder, 2)
	for i := range codes {
		c := hideCall(warden, "k-hide-race-01234567"+string(rune('a'+i)), third, "found")
		wg.Add(1)
		go func() { defer wg.Done(); codes[i] = p.do(p.api, c) }()
	}
	wg.Wait()
	if codes[0].Code+codes[1].Code != http.StatusCreated+http.StatusConflict {
		t.Fatalf("racing hides: %d %s, %d %s", codes[0].Code, codes[0].Body, codes[1].Code, codes[1].Body)
	}
}

// PA §5 rule 2: a warden revoked while the hide waits is refused, and no hide is recorded.
func TestHideCopyRevokedInWait(t *testing.T) {
	t.Parallel()
	p := newPlanEnv(t)
	warden, recovery := p.human("h-approver"), p.human("h-recovery")
	who := p.principalOf("h-approver")
	lock, err := p.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback() }()
	if _, err := lock.Exec(`SELECT 1 FROM machine WHERE id = $1 FOR UPDATE`, p.machine); err != nil {
		t.Fatal(err)
	}
	// The revocation takes the installation state and waits for the machine; the hide waits behind it.
	revoked := make(chan *httptest.ResponseRecorder, 1)
	go func() { revoked <- revoke(p.env, recovery, key, `{"identity":"`+who+`","reason":"left"}`) }()
	waitForLockWaits(t, p.db, 1)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- p.do(p.api, hideCall(warden, "k-hide-revoked-01234", p.applied.ibr, "found")) }()
	waitForLockWaits(t, p.db, 2)
	if err := lock.Rollback(); err != nil {
		t.Fatal(err)
	}
	revocationOf(t, <-revoked)
	wantProblem(t, <-done, http.StatusForbidden, "identity-revoked")
	if n := count(t, p.db, `SELECT count(*) FROM import_copy_hide`); n != 0 {
		t.Fatalf("%d hides recorded", n)
	}
}

// PA §3.2.1: recovery mode accepts a hide after entry, as the acts that only remove authority.
func TestHideCopyInRecoveryMode(t *testing.T) {
	t.Parallel()
	p := newPlanEnv(t)
	var entered atomic.Int32
	r := recoveryStart(t, p.env, &entered)
	wantProblem(t, p.do(r, hideCall(p.human("h-approver"), "k-hide-early-0123456", p.applied.ibr, "found")),
		http.StatusConflict, "recovery-mode-active")
	if rec := p.enter(r, "hide", entryBodyText); rec.Code != http.StatusCreated {
		t.Fatalf("entry %d %s", rec.Code, rec.Body)
	}
	if rec := p.do(r, hideCall(p.human("h-approver"), "k-hide-after-0123456", p.applied.ibr, "found")); rec.Code != http.StatusCreated {
		t.Fatalf("after entry %d %s", rec.Code, rec.Body)
	}
}

// PA §3.2.1, §16 "the stored copy": a non-permitted author is refused copy-hidden without the text
// being selected, a permitted reader reads it, and another revision reads as before. The summary
// shows hidden, with the reason for a permitted reader alone.
func TestHideCopyDocument(t *testing.T) {
	me := newMachineEnv(t)
	hidden, _ := me.machineBase(t, nil)
	sibling, _ := me.machineBase(t, nil)
	author, warden := me.human("h-author"), me.human("h-approver")
	summary := func(tok, rev string) map[string]any {
		return decode[map[string]any](t, me.do(me.api, importBaseCall(tok, rev)), http.StatusOK)
	}
	if s := summary(author, hidden); s["hidden"] != nil {
		t.Fatalf("before the hide %v", s)
	} else if _, ok := s["hidden"]; !ok {
		t.Fatalf("no hidden member: %v", s)
	}
	me.hide(hidden)
	rec := me.refused(importBaseDocumentCall(author, hidden))
	if p := wantProblem(t, rec, http.StatusForbidden, "forbidden"); p["rule"] != "copy-hidden" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("author: %v %s", rec.Header(), rec.Body)
	}
	for name, tok := range map[string]string{"warden": warden, "admin": me.human("h-recovery")} {
		if rec := me.do(me.api, importBaseDocumentCall(tok, hidden)); rec.Code != http.StatusOK {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if rec := me.do(me.api, importBaseDocumentCall(author, sibling)); rec.Code != http.StatusOK {
		t.Errorf("another revision: %d %s", rec.Code, rec.Body)
	}
	// The select the route answers from reads no row, so no text, for a refused caller.
	for _, c := range []struct {
		permitted bool
		rows      int
	}{{false, 0}, {true, 1}} {
		if n := count(t, me.db, `SELECT count(*) FROM (`+selectImportBaseDocument+`) d`, hidden, c.permitted); n != c.rows {
			t.Errorf("permitted %v: the text select reads %d rows", c.permitted, n)
		}
	}
	by, _ := summary(author, hidden)["hidden"].(map[string]any)
	if len(by) != 2 || by["by"] == nil || by["at"] == nil {
		t.Errorf("an author's summary: %v", by)
	}
	by, _ = summary(warden, hidden)["hidden"].(map[string]any)
	if len(by) != 3 || by["reason"] != "found a value" {
		t.Errorf("a warden's summary: %v", by)
	}
	if s := summary(author, sibling); s["hidden"] != nil {
		t.Errorf("the other revision's summary: %v", s)
	}
}

// PA §3.2.1, choice §17.41: the hide only adds a refusal. A warden who did not import a hidden
// file copy is still refused as not its importer.
func TestHideCopyFileImportKeepsItsReader(t *testing.T) {
	ie := newIngestEnv(t, options{})
	ibr, _ := ie.reviewedBase(t, "h-importer")
	ie.hide(ibr)
	rec := ie.refused(importBaseDocumentCall(ie.human("h-approver"), ibr))
	if p := wantProblem(t, rec, http.StatusForbidden, "forbidden"); p["rule"] != "not-the-importer" {
		t.Fatalf("%s", rec.Body)
	}
	if rec := ie.do(ie.api, importBaseDocumentCall(ie.human("h-importer"), ibr)); rec.Code != http.StatusOK {
		t.Fatalf("the importer, a warden: %d %s", rec.Code, rec.Body)
	}
}

// PA §3.2.1, §16 "review": a viewer and a service get no configuration and no provenance for the
// hidden base, a release published after the hide included, and the other machine reads as before; a
// permitted reader gets it as before.
func TestHideCopyReview(t *testing.T) {
	t.Parallel()
	p := newPlanEnv(t)
	review := func(tok string, rel, machine string) *httptest.ResponseRecorder {
		return p.do(p.api, call{method: "GET", path: prefix + "/releases/" + rel + "/machines/" + machine + "/review", token: tok})
	}
	viewer, warden := p.human("h-viewer"), p.human("h-approver")
	before := review(warden, p.target.rel, p.machine).Body.String()
	sibling := review(viewer, p.target.rel, p.target.machine2).Body.String()
	p.hide(p.target.ibr)
	for name, tok := range map[string]string{"viewer": viewer, "author": p.human("h-author"), "service": p.robot} {
		rec := review(tok, p.target.rel, p.machine)
		b := decode[map[string]any](t, rec, http.StatusOK)
		prov, _ := b["provenance"].([]any)
		if b["configuration"] != nil || b["notice"] != hiddenNotice || b["hidden"] != true || prov == nil || len(prov) != 0 ||
			b["hostname"] == nil || b["mode"] == nil || strings.Contains(rec.Body.String(), "token:") {
			t.Errorf("%s: %s", name, rec.Body)
		}
	}
	if got := review(warden, p.target.rel, p.machine).Body.String(); got != before || strings.Contains(got, `"hidden"`) {
		t.Errorf("a warden's review changed: %s", got)
	}
	if got := review(viewer, p.target.rel, p.target.machine2).Body.String(); got != sibling {
		t.Errorf("the other machine's review changed: %s", got)
	}
}

// PA §3.2.1, §16: publication goes through on a hidden base, and the release published after the
// hide, compiled on it, is withheld as an earlier one.
func TestHideCopyPublication(t *testing.T) {
	t.Parallel()
	p := newPublishEnv(t)
	var ibr string
	if err := p.db.QueryRow(`SELECT import_base_revision FROM draft_entry WHERE draft = $1 AND machine = $2`,
		p.draft, p.machine).Scan(&ibr); err != nil {
		t.Fatal(err)
	}
	p.hide(ibr)
	rel := p.published()
	rec := p.do(p.api, call{method: "GET", path: prefix + "/releases/" + rel + "/machines/" + p.machine + "/review",
		token: p.human("h-viewer")})
	if b := decode[map[string]any](t, rec, http.StatusOK); b["hidden"] != true || b["configuration"] != nil {
		t.Errorf("a release published after the hide: %s", rec.Body)
	}
}

// PA §3.2.1, §16: approval by a standing rule and the commitment go through on a hidden base.
func TestHideCopyLeavesRuleApproval(t *testing.T) {
	t.Parallel()
	m := newMatchEnv(t, true)
	rule := m.applyRule(t)
	m.hide(m.applied.ibr)
	m.hide(m.target.ibr)
	b := m.apply(t)
	m.wantRuled(t, b, rule.ID)
	if _, err := m.commit(t, b); err != nil {
		t.Fatal(err)
	}
}

// PA §3.2.1, §16: an adoption of a release compiled from a hidden base is approved and recorded.
func TestHideCopyLeavesAdoption(t *testing.T) {
	t.Parallel()
	ae := newAdoptEnv(t, "", func(p *planEnv) { p.hide(p.target.ibr) })
	ae.approveIt(t)
	ae.observed(t, nil)
	if _, err := ae.a.commitAdoption(context.Background(), ae.pid); err != nil {
		t.Fatal(err)
	}
}

// PA §3.2.1, §16 "diff": the diff is withheld when only its from side or only its to side has the
// hidden base, on the item, the list, the answer of POST /plans and the replay of a plan made before
// the hide; a permitted reader gets each as before, and the stored evidence is unchanged.
func TestHideCopyPlanDiff(t *testing.T) {
	t.Parallel()
	for _, side := range []string{"from", "to"} {
		t.Run(side, func(t *testing.T) {
			t.Parallel()
			p := newPlanEnv(t)
			publisher, warden, viewer := p.human("h-publisher"), p.human("h-approver"), p.human("h-viewer")
			body := applyBody(p.target.rel, p.machine, "")
			made := decode[planBody](t, p.plan(publisher, "k-plan-before-012345", body), http.StatusCreated)
			if made.Evidence.Diff.Unified == "" {
				t.Fatal("control: the plan has no diff to withhold")
			}
			item := call{method: "GET", path: prefix + "/plans/" + made.ID, token: warden}
			wardenBefore := p.do(p.api, item).Body.String()
			p.hide(map[string]string{"from": p.applied.ibr, "to": p.target.ibr}[side])
			withheld := func(name string, d any) {
				t.Helper()
				m, _ := d.(map[string]any)
				if m["withheld"] != true || m["hidden"] != true || m["withheldReason"] != "hidden" || m["unified"] != "" || m["fromFormOnly"] != false {
					t.Errorf("%s: diff %v", name, m)
				}
			}
			diffOf := func(b map[string]any) any { ev, _ := b["evidence"].(map[string]any); return ev["diff"] }
			item.token = viewer
			withheld("item", diffOf(decode[map[string]any](t, p.do(p.api, item), http.StatusOK)))
			list := decode[map[string]any](t, p.do(p.api, call{method: "GET", path: prefix + "/plans", token: viewer}), http.StatusOK)
			for _, i := range list["items"].([]any) {
				withheld("list", diffOf(i.(map[string]any)))
			}
			replay := p.plan(publisher, "k-plan-before-012345", body)
			if replay.Header().Get("Idempotent-Replayed") != "true" {
				t.Fatalf("control: not a replay: %v", replay.Header())
			}
			withheld("replay", diffOf(decode[map[string]any](t, replay, http.StatusCreated)))
			withheld("201", diffOf(decode[map[string]any](t, p.plan(publisher, "k-plan-after-0123456", body), http.StatusCreated)))
			item.token = warden
			if got := p.do(p.api, item).Body.String(); got != wardenBefore {
				t.Errorf("a warden's item changed: %s", got)
			}
			if rec := p.plan(warden, "k-plan-warden-012345", body); !strings.Contains(rec.Body.String(), `"unified":"@@`) {
				t.Errorf("a warden's 201: %d %s", rec.Code, rec.Body)
			}
			if n := count(t, p.db, `SELECT count(*) FROM plan WHERE evidence -> 'diff' ->> 'unified' <> ''
				AND evidence -> 'diff' -> 'hidden' IS NULL`); n != 3 {
				t.Errorf("%d plans store their diff", n)
			}
		})
	}
}

// PA §3.2.1, §3.2.3: a hide outranks a reason the plan stored. A plan withheld for pending convergence reads
// `hidden` to a caller who may not read the hidden copy, and its stored reason to one who may.
func TestHideCopyOutranksStoredWithheldReason(t *testing.T) {
	t.Parallel()
	p := newPlanEnv(t)
	publisher, warden, viewer := p.human("h-publisher"), p.human("h-approver"), p.human("h-viewer")
	mustExec(t, p.db, `UPDATE machine_state SET applied_digest = $2 WHERE machine = $1`, p.machine, bytes.Repeat([]byte{5}, 32))
	made := decode[planBody](t, p.plan(publisher, "k-plan-before-012345", applyBody(p.target.rel, p.machine, "")), http.StatusCreated)
	if d := made.Evidence.Diff; d == nil || !d.Withheld || d.WithheldReason != "pending-convergence" || d.Hidden {
		t.Fatalf("control: the plan before the hide: %+v", d)
	}
	p.hide(p.applied.ibr)
	read := func(token string) *planDiff {
		return decode[planBody](t, p.do(p.api, call{method: "GET", path: prefix + "/plans/" + made.ID, token: token}), http.StatusOK).Evidence.Diff
	}
	if d := read(viewer); !d.Hidden || d.WithheldReason != "hidden" {
		t.Errorf("a viewer: %+v", d)
	}
	if d := read(warden); d.Hidden || d.WithheldReason != "pending-convergence" {
		t.Errorf("a warden: %+v", d)
	}
}

// countingQuerier counts the statements asked of db.
type countingQuerier struct {
	db querier
	n  int
}

func (c *countingQuerier) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	c.n++
	return c.db.QueryRowContext(ctx, query, args...)
}

// PA §3.2.1: a page of plans asks the hide records once, whatever its length, and withholds exactly
// the plans whose machine has the hidden base in either release, or is gone.
func TestHideCopyPlanPageAsksOnce(t *testing.T) {
	t.Parallel()
	p := newPlanEnv(t)
	p.hide(p.target.ibr)
	plan := func(machine, from, to string) *planBody {
		return &planBody{Machine: machine, Evidence: planEvidence{Diff: &planDiff{From: from, To: to, Unified: "@@"}}}
	}
	page := []*planBody{
		plan(p.target.machine2, p.applied.rel, p.target.rel), // a machine with no hidden base
		plan(p.machine, p.applied.rel, p.target.rel),
		{Machine: p.machine}, // an adopt plan: no diff
		plan(p.machine, p.applied.rel, p.applied.rel),
		plan(p.machine, p.target.rel, p.applied.rel),
		plan("mch_deleted", p.applied.rel, p.target.rel), // a machine a cluster deletion removed (§3.6)
	}
	db := &countingQuerier{db: p.db}
	if err := withholdHiddenDiffs(context.Background(), db, &request{}, page); err != nil {
		t.Fatal(err)
	}
	var hidden []int
	for i, b := range page {
		if d := b.Evidence.Diff; d != nil && d.Hidden && d.Withheld && d.Unified == "" {
			hidden = append(hidden, i)
		}
	}
	if db.n != 1 || !slices.Equal(hidden, []int{1, 4, 5}) {
		t.Fatalf("%d statements, withheld %v", db.n, hidden)
	}
}

// PA §3.2.1: a replay whose hide check cannot run answers 500, which clients read as an outcome to
// repeat, never as nothing committed; it carries no stored diff and is not marked replayed.
func TestHideCopyReplayCheckFails(t *testing.T) {
	t.Parallel()
	p := newPlanEnv(t)
	publisher := p.human("h-publisher")
	body := applyBody(p.target.rel, p.machine, "")
	decode[planBody](t, p.plan(publisher, "k-plan-broken-012345", body), http.StatusCreated)
	mustExec(t, p.db, `ALTER TABLE import_copy_hide RENAME TO import_copy_hide_away`)
	rec := p.plan(publisher, "k-plan-broken-012345", body)
	pr := wantProblem(t, rec, http.StatusInternalServerError, "internal-error")
	if detail, _ := pr["detail"].(string); !strings.Contains(detail, "committed") || strings.Contains(rec.Body.String(), "@@") {
		t.Fatalf("%s", rec.Body)
	}
	if pr["request"] == nil || rec.Header().Get("Idempotent-Replayed") != "" {
		t.Fatalf("%v %s", rec.Header(), rec.Body)
	}
}

// PA §3.2.1, §16 "unchanged work": planning and approval by a person go through on a hidden base.
func TestHideCopyLeavesPlanningAndApproval(t *testing.T) {
	t.Parallel()
	p := newPlanEnv(t)
	for _, ibr := range []string{p.applied.ibr, p.target.ibr} {
		p.hide(ibr)
	}
	b := decode[planBody](t, p.plan(p.human("h-publisher"), "k-plan-work-01234567", applyBody(p.target.rel, p.machine, "")), http.StatusCreated)
	if rec := p.approve(p.human("h-approver"), "k-approve-work-01234", b.ID); rec.Code != http.StatusCreated {
		t.Fatalf("approval %d %s", rec.Code, rec.Body)
	}
}
