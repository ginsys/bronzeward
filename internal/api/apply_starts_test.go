package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func (p *planEnv) startApply(token, k, plan string) *httptest.ResponseRecorder {
	return p.do(p.api, call{method: "POST", path: prefix + "/plans/" + plan + "/apply-starts", token: token, key: k, body: `{}`})
}

// approveOnly approves the commitment environment's plan and leaves its apply unstarted.
func (ce *commitEnv) approveOnly(t *testing.T) {
	t.Helper()
	ce.approval = decode[approvalBody](t, ce.approve(ce.human("h-approver"), ce.key(), ce.pid), http.StatusCreated).ID
}

func (ce *commitEnv) candidates(t *testing.T) int {
	t.Helper()
	cs, err := ce.a.dispatchCandidates(context.Background(), ce.pid)
	if err != nil {
		t.Fatal(err)
	}
	return len(cs)
}

// A plan a person approved is not sent until its apply is started: it is no candidate, and the
// commitment itself refuses it, recording nothing. Once started it is both.
func TestUnstartedApplyIsNotSent(t *testing.T) {
	t.Parallel()
	ce := newCommitEnv(t, "")
	ce.approveOnly(t)
	ce.evidence(t, ce.pid, nil)
	if n := ce.candidates(t); n != 0 {
		t.Errorf("%d candidates of an unstarted plan", n)
	}
	// The environment already holds records of its own, so what the refusal adds is what counts.
	const records = `SELECT (SELECT count(*) FROM operation) + (SELECT count(*) FROM machine_event WHERE kind = 'refusal')`
	before := count(t, ce.db, records)
	if _, err := ce.a.commitPlan(context.Background(), ce.pid); !errors.Is(err, errApplyNotStarted) {
		t.Fatalf("commitment of an unstarted plan: %v", err)
	}
	if n := count(t, ce.db, records) - before; n != 0 {
		t.Fatalf("%d operations and refusal entries of an unstarted plan", n)
	}
	ce.wantState(t, "approved")

	decode[applyStartBody](t, ce.startApply(ce.human("h-approver"), ce.key(), ce.pid), http.StatusCreated)
	if n := ce.candidates(t); n != 1 {
		t.Fatalf("%d candidates of a started plan", n)
	}
	if _, err := ce.a.commitPlan(context.Background(), ce.pid); err != nil {
		t.Fatal(err)
	}
}

// A client's cleanup cancels with onlyUnapproved, so that it never takes back a plan somebody approved
// meanwhile: an approved and a committed plan are refused with nothing recorded, a proposed one is
// cancelled. Without the field an approved plan is cancelled as before, and no other route takes it.
func TestCancellationOnlyUnapproved(t *testing.T) {
	t.Parallel()
	const only = `{"reason":"cleanup","onlyUnapproved":true}`
	cancels := func(ce *commitEnv) int {
		return count(t, ce.db, `SELECT count(*) FROM plan_cancellation WHERE plan = $1`, ce.pid)
	}

	proposed := newCommitEnv(t, "")
	decode[cancellationBody](t, proposed.cancel(proposed.human("h-warden"), proposed.key(), proposed.pid, only), http.StatusOK)
	proposed.wantState(t, "cancelled")

	approved := newCommitEnv(t, "")
	approved.approveOnly(t)
	warden := approved.human("h-warden")
	rec := approved.cancel(warden, approved.key(), approved.pid, only)
	if rec.Code != http.StatusConflict || cancels(approved) != 0 {
		t.Fatalf("an approved plan: %d %s, %d cancellations", rec.Code, rec.Body, cancels(approved))
	}
	approved.wantState(t, "approved")
	rec = approved.cancel(warden, approved.key(), approved.pid, `{"reason":"cleanup","onlyUnapproved":null}`)
	if rec.Code != http.StatusBadRequest || cancels(approved) != 0 {
		t.Fatalf("a null field: %d %s, %d cancellations", rec.Code, rec.Body, cancels(approved))
	}
	rec = approved.do(approved.api, call{method: "POST", path: prefix + "/approvals/" + approved.approval + "/revocations",
		token: warden, key: approved.key(), body: only})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("the field on an approval revocation: %d %s", rec.Code, rec.Body)
	}
	decode[cancellationBody](t, approved.cancel(warden, approved.key(), approved.pid, `{"reason":"cleanup"}`), http.StatusOK)
	approved.wantState(t, "cancelled")

	committed := newCommitEnv(t, "")
	committed.approveOnly(t)
	committed.evidence(t, committed.pid, nil)
	decode[applyStartBody](t, committed.startApply(committed.human("h-approver"), committed.key(), committed.pid), http.StatusCreated)
	if _, err := committed.a.commitPlan(context.Background(), committed.pid); err != nil {
		t.Fatal(err)
	}
	rec = committed.cancel(committed.human("h-warden"), committed.key(), committed.pid, only)
	if rec.Code != http.StatusConflict || cancels(committed) != 0 {
		t.Fatalf("a committed plan: %d %s, %d cancellations", rec.Code, rec.Body, cancels(committed))
	}
}

func (ce *commitEnv) wantState(t *testing.T, want string) {
	t.Helper()
	var got string
	if err := ce.db.QueryRow(`SELECT state FROM plan_state WHERE plan = $1`, ce.pid).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("plan state %s, want %s", got, want)
	}
}

// The start is one immutable record naming the plan and its approval, one apply-start entry on the
// machine's timeline and one act; its key replays it, and a second key is a conflict.
func TestApplyStart(t *testing.T) {
	t.Parallel()
	ce := newCommitEnv(t, "")
	ce.approveOnly(t)
	bearer := ce.human("h-warden")
	rec := ce.startApply(bearer, "k-start-0123456789", ce.pid)
	b := decode[applyStartBody](t, rec, http.StatusCreated)
	starter := ce.principalOf("h-warden")
	want := applyStartBody{Plan: ce.pid, Approval: ce.approval, StartedBy: approvalBy{Principal: starter, Role: "warden"},
		Epoch: epoch(t, ce.db), At: b.At}
	if !reflect.DeepEqual(b, want) {
		t.Fatalf("start %+v, want %+v", b, want)
	}
	if n := count(t, ce.db, `SELECT count(*) FROM apply_start s
			JOIN machine_event e ON e.machine = s.machine AND e.revision = s.revision AND e.kind = 'apply-start'
			JOIN act c ON c.id = s.act AND c.action = 'plan.start-apply'
		WHERE s.approval = $1 AND s.plan = $2 AND s.machine = $3 AND s.started_by = $4 AND s.role = 'warden' AND s.epoch = $5
			AND s.at = e.at AND e.entry = jsonb_build_object('plan', $2::text, 'approval', $1::text, 'principal', $4::text,
				'role', 'warden')
			AND $1 = ANY (c.subjects) AND $2 = ANY (c.subjects) AND $3 = ANY (c.subjects)`,
		ce.approval, ce.pid, ce.machine, starter, want.Epoch); n != 1 {
		t.Fatal("no start record, entry and act")
	}
	if again := ce.startApply(bearer, "k-start-0123456789", ce.pid); again.Code != http.StatusCreated || again.Body.String() != rec.Body.String() {
		t.Fatalf("replay: %d %s", again.Code, again.Body)
	}
	wantProblem(t, ce.startApply(ce.human("h-all"), "k-start-second-01234", ce.pid), http.StatusConflict, "conflict")
	if n := count(t, ce.db, `SELECT count(*) FROM apply_start`); n != 1 {
		t.Fatalf("%d starts", n)
	}
}

// Only a human warden, or an admin, starts an apply.
func TestApplyStartRoles(t *testing.T) {
	t.Parallel()
	ce := newCommitEnv(t, "")
	ce.approveOnly(t)
	for name, tok := range map[string]string{"automation": ce.robot, "h-viewer": ce.human("h-viewer"),
		"h-author": ce.human("h-author"), "h-publisher": ce.human("h-publisher")} {
		if rec := ce.startApply(tok, "k-start-"+name+"-0123456789", ce.pid); rec.Code != http.StatusForbidden {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	if n := count(t, ce.db, `SELECT count(*) FROM apply_start`); n != 0 {
		t.Fatalf("%d starts", n)
	}
}

// An apply is started only for a plan a person approved in this epoch, that reads approved.
func TestApplyStartRefusals(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, state string
		setup       func(*testing.T, *commitEnv)
	}{
		{"proposed", "proposed", func(*testing.T, *commitEnv) {}},
		{"cancelled", "cancelled", func(t *testing.T, ce *commitEnv) {
			ce.approveOnly(t)
			if rec := ce.cancel(ce.human("h-approver"), ce.key(), ce.pid, `{"reason":"wrong"}`); rec.Code != http.StatusOK {
				t.Fatalf("cancel: %d %s", rec.Code, rec.Body)
			}
		}},
		{"revoked", "revoked", func(t *testing.T, ce *commitEnv) {
			ce.approveOnly(t)
			if rec := ce.revokeApproval(ce.human("h-recovery"), ce.key(), ce.approval, `{"reason":"wrong"}`); rec.Code != http.StatusCreated {
				t.Fatalf("revocation: %d %s", rec.Code, rec.Body)
			}
		}},
		{"expired", "expired", func(t *testing.T, ce *commitEnv) {
			ce.approveOnly(t)
			ce.expireIn(t, time.Second)
			time.Sleep(time.Until(ce.expires.Add(100 * time.Millisecond)))
		}},
		{"earlier epoch", "approved", func(t *testing.T, ce *commitEnv) {
			ce.approveOnly(t)
			newEpoch(t, ce.db)
		}},
		{"pre-restore unaccounted", "", func(t *testing.T, ce *commitEnv) {
			ce.approveOnly(t)
			mustExec(t, ce.db, `UPDATE machine SET scope_state = 'pre-restore-unaccounted' WHERE id = $1`, ce.machine)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ce := newCommitEnv(t, "")
			tc.setup(t, ce)
			code := "conflict"
			if tc.state == "" {
				code = "recovery-mode-active"
			}
			doc := wantProblem(t, ce.startApply(ce.human("h-approver"), "k-start-0123456789", ce.pid), http.StatusConflict, code)
			if tc.state != "" && doc["state"] != tc.state {
				t.Fatalf("refused with %v, want state %s", doc, tc.state)
			}
			if n := count(t, ce.db, `SELECT count(*) FROM apply_start`); n != 0 {
				t.Fatalf("%d starts", n)
			}
		})
	}
}

// A rule's approval means apply now, and an adoption sends nothing: neither takes a start.
func TestApplyStartNotNeeded(t *testing.T) {
	t.Parallel()
	t.Run("approved by a rule", func(t *testing.T) {
		t.Parallel()
		m := newMatchEnv(t, true)
		m.applyRule(t)
		b := m.apply(t)
		wantProblem(t, m.startApply(m.human("h-approver"), m.key(), b.ID), http.StatusConflict, "conflict")
		if _, err := m.commit(t, b); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("adoption", func(t *testing.T) {
		t.Parallel()
		ae := newAdoptEnv(t, "")
		ae.approveIt(t)
		wantProblem(t, ae.startApply(ae.human("h-approver"), ae.key(), ae.pid), http.StatusConflict, "conflict")
	})
}

// A revocation that races a start comes out as one of the two orders: first, it refuses the start;
// second, it ends the started plan before any commitment.
func TestApplyStartRacesRevocation(t *testing.T) {
	t.Parallel()
	for _, revokeFirst := range []bool{true, false} {
		name := "start first"
		if revokeFirst {
			name = "revocation first"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ce := newCommitEnv(t, "")
			ce.approveOnly(t)
			ce.evidence(t, ce.pid, nil)
			warden, recovery := ce.human("h-approver"), ce.human("h-recovery")
			startKey, revokeKey := ce.key(), ce.key()
			start := func() *httptest.ResponseRecorder { return ce.startApply(warden, startKey, ce.pid) }
			revocation := func() *httptest.ResponseRecorder {
				return ce.revokeApproval(recovery, revokeKey, ce.approval, `{"reason":"wrong"}`)
			}
			order := []func() *httptest.ResponseRecorder{start, revocation}
			if revokeFirst {
				order = []func() *httptest.ResponseRecorder{revocation, start}
			}
			lock := holdActOrder(t, ce.db)
			done := []chan *httptest.ResponseRecorder{make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)}
			for i, f := range order {
				go func() { done[i] <- f() }()
				waitForLockWaits(t, ce.db, i+1)
			}
			if err := lock.Rollback(); err != nil {
				t.Fatal(err)
			}
			first, second := <-done[0], <-done[1]
			if first.Code != http.StatusCreated {
				t.Fatalf("first: %d %s", first.Code, first.Body)
			}
			if revokeFirst {
				if doc := wantProblem(t, second, http.StatusConflict, "conflict"); doc["state"] != "revoked" {
					t.Fatalf("start after the revocation refused with %v", doc)
				}
			} else if second.Code != http.StatusCreated {
				t.Fatalf("revocation after the start: %d %s", second.Code, second.Body)
			}
			ce.wantState(t, "revoked")
			if n := ce.candidates(t); n != 0 {
				t.Fatalf("%d candidates of a revoked plan", n)
			}
			if _, err := ce.a.commitPlan(context.Background(), ce.pid); err == nil {
				t.Fatal("a revoked plan committed")
			}
		})
	}
}

// Revoking the identity that only started an apply does not stop the plan: the approval is the
// authority the commitment checks.
func TestApplyStartSurvivesStarterRevocation(t *testing.T) {
	t.Parallel()
	ce := newCommitEnv(t, "")
	ce.approveOnly(t)
	decode[applyStartBody](t, ce.startApply(ce.human("h-warden"), ce.key(), ce.pid), http.StatusCreated)
	starter := ce.principalOf("h-warden")
	revocationOf(t, revoke(ce.env, ce.human("h-recovery"), ce.key(), `{"identity":"`+starter+`","reason":"left"}`))
	ce.wantState(t, "approved")
	ce.evidence(t, ce.pid, nil)
	if _, err := ce.a.commitPlan(context.Background(), ce.pid); err != nil {
		t.Fatal(err)
	}
}

// The start wakes the controller's loops: with a heartbeat far longer than the test, a started plan
// gets its operation without one.
func TestApplyStartWakesTheExecutor(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	life, stop := context.WithCancel(t.Context())
	idle := make(chan struct{})
	a := xe.executor(t, life, idle, options{})
	a.startExecutor()
	defer stopping(a, stop)
	waitIdle(t, idle, 1)
	xe.approval = decode[approvalBody](t, xe.do(a, call{method: "POST", path: prefix + "/plans/" + xe.pid + "/approvals",
		token: xe.human("h-approver"), key: xe.key(), body: `{}`}), http.StatusCreated).ID
	waitIdle(t, idle, 1) // the approval's own wake finds no candidate
	if s := xe.opState(t); s != "" {
		t.Fatalf("an unstarted plan has an operation in %s", s)
	}
	decode[applyStartBody](t, xe.do(a, call{method: "POST", path: prefix + "/plans/" + xe.pid + "/apply-starts",
		token: xe.human("h-approver"), key: xe.key(), body: `{}`}), http.StatusCreated)
	waitIdle(t, idle, 1)
	if s := xe.opState(t); s == "" {
		t.Fatal("the started plan has no operation after the start's wake")
	}
}
