package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// An apply start may carry a window (ginsys/bronzeward#1514): the controller sends the plan only
// inside it, and a start without one means now.

// dbNow is the database's clock, the one a window is judged against.
func dbNow(t *testing.T, db *sql.DB) time.Time {
	t.Helper()
	var now time.Time
	if err := db.QueryRow(`SELECT clock_timestamp()`).Scan(&now); err != nil {
		t.Fatal(err)
	}
	return now
}

// windowBody is a start request whose window runs from from to until.
func windowBody(from, until time.Time) string {
	return `{"window":{"from":"` + from.UTC().Format(time.RFC3339Nano) + `","until":"` + until.UTC().Format(time.RFC3339Nano) + `"}}`
}

func (p *planEnv) startApplyWith(token, k, plan, body string) *httptest.ResponseRecorder {
	return p.do(p.api, call{method: "POST", path: prefix + "/plans/" + plan + "/apply-starts", token: token, key: k, body: body})
}

// readPlan is GET /plans/{id} as a viewer, decoded loosely so that a case names only what it checks.
func (ce *commitEnv) readPlan(t *testing.T, plan string) map[string]any {
	t.Helper()
	return decode[map[string]any](t, ce.do(ce.api, call{method: "GET", path: prefix + "/plans/" + plan, token: ce.human("h-viewer")}),
		http.StatusOK)
}

// windowOf is the window member of a started plan's applyStart, or of a start's answer; nil when it has none.
func windowOf(t *testing.T, doc map[string]any) map[string]any {
	t.Helper()
	if s, ok := doc["applyStart"].(map[string]any); ok {
		doc = s
	}
	w, present := doc["window"]
	if !present {
		t.Fatalf("no window member in %v", doc)
	}
	if w == nil {
		return nil
	}
	return w.(map[string]any)
}

func wantTime(t *testing.T, got any, want time.Time) {
	t.Helper()
	s, _ := got.(string)
	g, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || !g.Equal(want) {
		t.Fatalf("time %v (%v), want %s", got, err, want.UTC().Format(time.RFC3339Nano))
	}
}

// A plan started with a window that opens later is no candidate and is not committed before it, with
// nothing recorded; inside it, it is both.
func TestApplyWindowOpensLater(t *testing.T) {
	t.Parallel()
	ce := newCommitEnv(t, "")
	ce.approveOnly(t)
	from := dbNow(t, ce.db).Add(3 * time.Second)
	until := from.Add(10 * time.Minute)
	start := decode[map[string]any](t, ce.startApplyWith(ce.human("h-approver"), ce.key(), ce.pid, windowBody(from, until)), http.StatusCreated)
	w := windowOf(t, start)
	if w == nil {
		t.Fatal("the start's answer has no window")
	}
	wantTime(t, w["from"], from)
	wantTime(t, w["until"], until)

	const records = `SELECT (SELECT count(*) FROM operation) + (SELECT count(*) FROM machine_event WHERE kind = 'refusal')`
	before := count(t, ce.db, records)
	if n := ce.candidates(t); n != 0 {
		t.Errorf("%d candidates before the window opens", n)
	}
	if _, err := ce.a.commitPlan(context.Background(), ce.pid); !errors.Is(err, errApplyOutsideWindow) {
		t.Fatalf("commitment before the window: %v", err)
	}
	if n := count(t, ce.db, records) - before; n != 0 {
		t.Fatalf("%d operations and refusal entries before the window opens", n)
	}
	if got := windowOf(t, ce.readPlan(t, ce.pid)); got == nil || got["state"] != "before" {
		t.Fatalf("the plan reads its window as %v, want state before", got)
	}
	ce.wantStep(t, ce.machine, "awaiting-window", ce.pid, "")

	time.Sleep(time.Until(from.Add(100 * time.Millisecond)))
	ce.evidence(t, ce.pid, nil)
	if n := ce.candidates(t); n != 1 {
		t.Fatalf("%d candidates inside the window", n)
	}
	if _, err := ce.a.commitPlan(context.Background(), ce.pid); err != nil {
		t.Fatalf("commitment inside the window: %v", err)
	}
}

// A window that closed before the plan was sent leaves it unsent, recording nothing; the plan stays
// approved and says why.
func TestApplyWindowClosedIsNeverSent(t *testing.T) {
	t.Parallel()
	ce := newCommitEnv(t, "")
	ce.approveOnly(t)
	now := dbNow(t, ce.db)
	until := now.Add(2 * time.Second)
	decode[map[string]any](t, ce.startApplyWith(ce.human("h-approver"), ce.key(), ce.pid, windowBody(now, until)), http.StatusCreated)
	time.Sleep(time.Until(until.Add(100 * time.Millisecond)))
	ce.evidence(t, ce.pid, nil)

	const records = `SELECT (SELECT count(*) FROM operation) + (SELECT count(*) FROM machine_event WHERE kind = 'refusal')`
	before := count(t, ce.db, records)
	if n := ce.candidates(t); n != 0 {
		t.Errorf("%d candidates after the window closed", n)
	}
	if _, err := ce.a.commitPlan(context.Background(), ce.pid); !errors.Is(err, errApplyOutsideWindow) {
		t.Fatalf("commitment after the window: %v", err)
	}
	if n := count(t, ce.db, records) - before; n != 0 {
		t.Fatalf("%d operations and refusal entries after the window closed", n)
	}
	ce.wantState(t, "approved")
	doc := ce.readPlan(t, ce.pid)
	if got := windowOf(t, doc); got == nil || got["state"] != "closed" {
		t.Fatalf("the plan reads its window as %v, want state closed", got)
	}
	if doc["state"] != "approved" || doc["awaitsApplyStart"] != false {
		t.Fatalf("plan state %v, awaitsApplyStart %v", doc["state"], doc["awaitsApplyStart"])
	}
	ce.wantStep(t, ce.machine, "window-closed", ce.pid, "")
}

// A start's window is refused when it is not a window, ends in the past or ends after the plan expires;
// nothing is recorded.
func TestApplyWindowRefusals(t *testing.T) {
	t.Parallel()
	ce := newCommitEnv(t, "")
	ce.approveOnly(t)
	now := dbNow(t, ce.db)
	stamp := func(x time.Time) string { return `"` + x.UTC().Format(time.RFC3339Nano) + `"` }
	for _, tc := range []struct {
		name, body string
		status     int
		code       string
	}{
		{"no until", `{"window":{"from":` + stamp(now) + `}}`, http.StatusBadRequest, "invalid-request"},
		{"no from", `{"window":{"until":` + stamp(now.Add(time.Hour)) + `}}`, http.StatusBadRequest, "invalid-request"},
		{"empty", `{"window":{}}`, http.StatusBadRequest, "invalid-request"},
		{"not a time", `{"window":{"from":"tomorrow","until":"later"}}`, http.StatusBadRequest, "invalid-request"},
		{"ends before it starts", windowBody(now.Add(2*time.Hour), now.Add(time.Hour)), http.StatusBadRequest, "invalid-request"},
		{"ends when it starts", windowBody(now.Add(time.Hour), now.Add(time.Hour)), http.StatusBadRequest, "invalid-request"},
		{"ends in the past", windowBody(now.Add(-2*time.Hour), now.Add(-time.Hour)), http.StatusConflict, "conflict"},
		{"ends after the plan expires", windowBody(now, ce.expires.Add(time.Hour)), http.StatusConflict, "conflict"},
	} {
		doc := wantProblem(t, ce.startApplyWith(ce.human("h-approver"), ce.key(), ce.pid, tc.body), tc.status, tc.code)
		if tc.status == http.StatusConflict && doc["state"] != "approved" {
			t.Errorf("%s: refused with %v", tc.name, doc)
		}
		if n := count(t, ce.db, `SELECT count(*) FROM apply_start`); n != 0 {
			t.Fatalf("%s: %d starts", tc.name, n)
		}
	}
	// The plan is still startable, and a window ending at its expiry is the last one admitted.
	decode[map[string]any](t, ce.startApplyWith(ce.human("h-approver"), ce.key(), ce.pid, windowBody(now, ce.expires)), http.StatusCreated)
}

// A window's ends are kept to the microsecond the database stores: two ends within one microsecond are
// one instant and refused, and the answer and the plan read give the stored instants.
func TestApplyWindowKeepsMicroseconds(t *testing.T) {
	t.Parallel()
	ce := newCommitEnv(t, "")
	ce.approveOnly(t)
	from := dbNow(t, ce.db).Add(time.Hour).Truncate(time.Microsecond).Add(100 * time.Nanosecond)
	wantProblem(t, ce.startApplyWith(ce.human("h-approver"), ce.key(), ce.pid, windowBody(from, from.Add(300*time.Nanosecond))),
		http.StatusBadRequest, "invalid-request")
	until := from.Add(time.Minute + 900*time.Nanosecond)
	start := decode[map[string]any](t, ce.startApplyWith(ce.human("h-approver"), ce.key(), ce.pid, windowBody(from, until)), http.StatusCreated)
	for _, doc := range []map[string]any{start, ce.readPlan(t, ce.pid)} {
		w := windowOf(t, doc)
		wantTime(t, w["from"], from.Truncate(time.Microsecond))
		wantTime(t, w["until"], until.Truncate(time.Microsecond))
	}
}

// A window says what the position waits for only while the approval stands in this epoch: an approval
// of an earlier epoch needs a new one, whatever its start's window reads.
func TestPositionStepWindowNeedsCurrentApproval(t *testing.T) {
	t.Parallel()
	yes, no := true, false
	for _, tc := range []struct {
		name    string
		state   string
		current *bool
		window  string
		want    string
	}{
		{"before", "approved", &yes, "before", "awaiting-window"},
		{"closed", "approved", &yes, "closed", "window-closed"},
		{"open", "approved", &yes, "open", "awaiting-dispatch"},
		{"earlier epoch, before", "approved", &no, "before", "awaiting-approval"},
		{"earlier epoch, closed", "approved", &no, "closed", "awaiting-approval"},
		{"revoked, before", "revoked", &yes, "before", "awaiting-approval"},
	} {
		b := &positionBody{Plan: &positionPlan{State: tc.state, ApprovalCurrent: tc.current,
			ApplyWindow: &planApplyWindow{State: tc.window}}}
		if got := positionStep(b); got != tc.want {
			t.Errorf("%s: step %s, want %s", tc.name, got, tc.want)
		}
	}
}

// A start with no window, or a null one, means now, as before: the answer and the plan read say none,
// and the plan is a candidate at once.
func TestApplyWindowAbsentMeansNow(t *testing.T) {
	t.Parallel()
	for _, body := range []string{`{}`, `{"window":null}`} {
		t.Run(body, func(t *testing.T) {
			t.Parallel()
			ce := newCommitEnv(t, "")
			ce.approveOnly(t)
			start := decode[map[string]any](t, ce.startApplyWith(ce.human("h-approver"), ce.key(), ce.pid, body), http.StatusCreated)
			if windowOf(t, start) != nil || windowOf(t, ce.readPlan(t, ce.pid)) != nil {
				t.Fatal("a start with no window reads one")
			}
			if n := count(t, ce.db, `SELECT count(*) FROM apply_start WHERE window_from IS NULL AND window_until IS NULL`); n != 1 {
				t.Fatalf("%d starts with no window", n)
			}
			if n := ce.candidates(t); n != 1 {
				t.Fatalf("%d candidates of a plan started with no window", n)
			}
		})
	}
}

// The database keeps a window whole: both ends or neither, the end after the start. The table is
// immutable and its rows need a timeline entry and an act, so the checks are read from the catalogue.
func TestApplyWindowColumnsAreChecked(t *testing.T) {
	t.Parallel()
	ce := newCommitEnv(t, "")
	for _, want := range []string{"window_from IS NULL", "window_until > window_from"} {
		if n := count(t, ce.db, `SELECT count(*) FROM pg_constraint WHERE conrelid = 'apply_start'::regclass AND contype = 'c'
			AND pg_get_constraintdef(oid) LIKE '%' || $1 || '%'`, want); n != 1 {
			t.Errorf("%d checks on apply_start naming %q", n, want)
		}
	}
}

// If the old plan of a window that was meant to change is not revoked, and a new plan of the same
// release is approved and started, both stand: the new one is sent first, and the old one, whose
// window opens later, is refused its commitment while the new one's operation holds the machine.
func TestApplyWindowOldPlanStandsBesideTheNewOne(t *testing.T) {
	t.Parallel()
	ce := newCommitEnv(t, "")
	ce.approveOnly(t)
	from := dbNow(t, ce.db).Add(3 * time.Second)
	decode[map[string]any](t, ce.startApplyWith(ce.human("h-approver"), ce.key(), ce.pid, windowBody(from, from.Add(10*time.Minute))), http.StatusCreated)

	second := decode[planBody](t, ce.plan(ce.robot, "k-apply-second-0123456", applyBody(ce.target.rel, ce.machine, "")), http.StatusCreated)
	ce.approveAndStart(t, second.ID)
	ce.evidence(t, second.ID, nil)
	if _, err := ce.a.commitPlan(context.Background(), second.ID); err != nil {
		t.Fatalf("the new plan: %v", err)
	}

	time.Sleep(time.Until(from.Add(100 * time.Millisecond)))
	ce.evidence(t, ce.pid, nil)
	if n := ce.candidates(t); n != 0 {
		t.Errorf("%d candidates while the new plan's operation holds the machine", n)
	}
	_, err := ce.a.commitPlan(context.Background(), ce.pid)
	var refused *commitRefused
	if !errors.As(err, &refused) || refused.Comparison != "4" {
		t.Fatalf("the old plan inside its window: %v, want comparison 4 (an operation holds the machine scope)", err)
	}
	if n := count(t, ce.db, `SELECT count(*) FROM operation WHERE plan = $1`, ce.pid); n != 0 {
		t.Fatalf("%d operations of the old plan", n)
	}
}

// Once the new plan has been applied, the machine's baseline has moved, so the old plan, whose window
// opens afterwards, is refused by comparison 2 and never sent: both do not run.
func TestApplyWindowOldPlanRefusedAfterTheNewOneApplied(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	old := decode[planBody](t, xe.plan(xe.robot, "k-apply-old-0123456789", applyBody(xe.target.rel, xe.machine, "")), http.StatusCreated)
	decode[approvalBody](t, xe.approve(xe.human("h-approver"), xe.key(), old.ID), http.StatusCreated)
	from := dbNow(t, xe.db).Add(4 * time.Second)
	decode[map[string]any](t, xe.startApplyWith(xe.human("h-approver"), xe.key(), old.ID, windowBody(from, from.Add(10*time.Minute))),
		http.StatusCreated)

	life, stop := context.WithCancel(t.Context())
	idle := make(chan struct{})
	a := xe.executor(t, life, idle, options{})
	a.startExecutor()
	defer stopping(a, stop)
	waitIdle(t, idle, 1)
	xe.approveThrough(t, a)
	until(t, a, idle, "the new plan completes", func() bool { return xe.opState(t) == "completed" })

	time.Sleep(time.Until(from.Add(100 * time.Millisecond)))
	xe.evidence(t, old.ID, nil)
	var err error
	_, err = xe.a.commitPlan(context.Background(), old.ID)
	var refused *commitRefused
	if !errors.As(err, &refused) || refused.Comparison != "2" {
		t.Fatalf("the old plan inside its window after the new one applied: %v, want comparison 2", err)
	}
	if n := count(t, xe.db, `SELECT count(*) FROM operation WHERE plan = $1`, old.ID); n != 0 {
		t.Fatalf("%d operations of the old plan", n)
	}
}

// A running controller sends a plan when its window opens, with no restart and no new request: the
// heartbeat's pass finds it a candidate, and not before.
func TestApplyWindowOpensWhileTheExecutorRuns(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	life, stop := context.WithCancel(t.Context())
	idle := make(chan struct{})
	a := xe.executor(t, life, idle, options{logf: t.Logf})
	a.d.timers.Heartbeat = 200 * time.Millisecond
	a.startExecutor()
	defer stopping(a, stop)
	waitIdle(t, idle, 1)
	xe.approval = decode[approvalBody](t, xe.do(a, call{method: "POST", path: prefix + "/plans/" + xe.pid + "/approvals",
		token: xe.human("h-approver"), key: xe.key(), body: `{}`}), http.StatusCreated).ID
	from := dbNow(t, xe.db).Add(3 * time.Second)
	decode[map[string]any](t, xe.do(a, call{method: "POST", path: prefix + "/plans/" + xe.pid + "/apply-starts",
		token: xe.human("h-approver"), key: xe.key(), body: windowBody(from, from.Add(10*time.Minute))}), http.StatusCreated)
	for time.Now().Before(from.Add(-500 * time.Millisecond)) {
		waitIdle(t, idle, 1)
		if s := xe.opState(t); s != "" {
			t.Fatalf("an operation in %s before the window opened", s)
		}
	}
	// Only the heartbeat wakes the loop from here on: the window opening is no event of its own.
	for end := time.Now().Add(20 * time.Second); xe.opState(t) != "completed"; {
		if time.Now().After(end) {
			t.Fatalf("no completed operation 20 s on, operation in state %q", xe.opState(t))
		}
		select { // the loop blocks at the end of a pass until its idle signal is taken
		case <-idle:
		case <-time.After(50 * time.Millisecond):
		}
	}
	if now := dbNow(t, xe.db); now.Before(from) {
		t.Fatalf("the plan was sent at %s, before its window opened at %s", now, from)
	}
}
