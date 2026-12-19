package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/dbtest"
	"github.com/ginsys/bronzeward/internal/id"
)

// T5k (persistence-api.md §5, §9.2, choice §17.84; ginsys/bronzeward#1509): POST /approvals approves the plans it
// names, of one cluster or several, in one transaction and one act that records one approval per plan, or
// approves none. The two clusters of one database are the test's: cluster A and cluster B, each with a machine.

// togetherBody is the answer: the act and one approval per plan, in plan identifier order.
type togetherBody struct {
	Act       string         `json:"act"`
	At        time.Time      `json:"at"`
	Approvals []approvalBody `json:"approvals"`
}

type manyEnv struct{ a, b *planEnv }

func newManyEnv(t *testing.T) *manyEnv {
	t.Helper()
	const worker, control = "machine:\n  type: worker\n  token: <redacted:schema>\n", "machine:\n  type: controlplane\n  token: <redacted:schema>\n"
	a := newPlanEnv(t)
	return &manyEnv{a, newPlanEnvOn(newDraftEnvOn(a.env, "b-"), "b-", worker, control)}
}

// newPlan makes a plan of p's machine that nobody approved, created by the test robot.
func (p *planEnv) newPlan(t *testing.T, k string) string {
	t.Helper()
	return decode[planBody](t, p.plan(p.robot, k, applyBody(p.target.rel, p.machine, "")), http.StatusCreated).ID
}

func (e *env) approveTogether(token, k string, plans ...string) *httptest.ResponseRecorder {
	b, err := json.Marshal(map[string]any{"plans": plans})
	if err != nil {
		e.t.Fatal(err)
	}
	return e.do(e.api, call{method: "POST", path: prefix + "/approvals", token: token, key: k, body: string(b)})
}

// failures reads the refusal's plans member as plan -> "reason/state" (state empty where the refusal names none).
func failures(t *testing.T, doc map[string]any) map[string]string {
	t.Helper()
	list, _ := doc["plans"].([]any)
	out := map[string]string{}
	for _, v := range list {
		f, _ := v.(map[string]any)
		plan, _ := f["plan"].(string)
		reason, _ := f["reason"].(string)
		state, _ := f["state"].(string)
		if plan == "" || reason == "" {
			t.Fatalf("a refused plan names no plan or reason: %v", f)
		}
		out[plan] = reason + "/" + state
	}
	if len(out) != len(list) {
		t.Fatalf("a plan is named twice in %v", list)
	}
	return out
}

// wantNothingWritten fails when any approval or plan-approval act exists beyond n approvals.
func (m *manyEnv) wantNothingWritten(t *testing.T, approvals int) {
	t.Helper()
	if n := count(t, m.a.db, `SELECT count(*) FROM approval`); n != approvals {
		t.Fatalf("%d approvals, want %d", n, approvals)
	}
	if n := count(t, m.a.db, `SELECT count(*) FROM act WHERE action = 'plan.approve-many'`); n != 0 {
		t.Fatalf("%d approve-many acts after a refusal", n)
	}
}

// One person's one press: two plans of two clusters, given in an order that is not the identifier order, are
// approved by one act that names both plans, both approvals and both machines; each plan reads approved under its own
// approval, every approval has the one time, and the same key answers the same body.
func TestApproveTogether(t *testing.T) {
	t.Parallel()
	m := newManyEnv(t)
	planA, planB := m.a.newPlan(t, "k-plan-a-0123456789abc"), m.b.newPlan(t, "k-plan-b-0123456789abc")
	approver := m.a.human("h-approver")
	rec := m.a.approveTogether(approver, "k-together-0123456789a", planB, planA)
	got := decode[togetherBody](t, rec, http.StatusCreated)
	if id.MustHave(got.Act, id.Act) != nil || len(got.Approvals) != 2 {
		t.Fatalf("answer %+v", got)
	}
	who, ep := m.a.principalOf("h-approver"), epoch(t, m.a.db)
	byPlan := map[string]approvalBody{}
	for _, b := range got.Approvals {
		byPlan[b.Plan] = b
		want := approvalBody{ID: b.ID, Plan: b.Plan, Approver: &approvalBy{Principal: who, Role: "warden"}, Epoch: ep,
			SelfApproval: selfApproval{Reasons: []string{}}}
		if !reflect.DeepEqual(b, want) {
			t.Fatalf("approval %+v, want %+v", b, want)
		}
	}
	if len(byPlan) != 2 || byPlan[planA].ID == "" || byPlan[planB].ID == "" {
		t.Fatalf("approvals %+v do not name the plans %s and %s", got.Approvals, planA, planB)
	}
	if got.Approvals[0].Plan > got.Approvals[1].Plan {
		t.Fatalf("approvals are not in plan identifier order: %+v", got.Approvals)
	}
	if n := count(t, m.a.db, `SELECT count(*) FROM approval WHERE act = $1 AND at = $2 AND approver = $3`, got.Act, got.At, who); n != 2 {
		t.Fatalf("%d approvals under the act with its time and approver, want 2", n)
	}
	// One act, naming each approval, plan and machine once: the audit trail reads them as given together.
	if n := count(t, m.a.db, `SELECT count(*) FROM act WHERE id = $1 AND action = 'plan.approve-many' AND principal = $2
		AND role = 'warden' AND cardinality(subjects) = 6 AND subjects @> ARRAY[$3, $4, $5, $6, $7, $8]::text[]`, got.Act, who,
		byPlan[planA].ID, byPlan[planB].ID, planA, planB, m.a.machine, m.b.machine); n != 1 {
		t.Fatalf("the act does not name the two approvals, plans and machines")
	}
	if n := count(t, m.a.db, `SELECT count(*) FROM act`); n != 1+count(t, m.a.db, `SELECT count(*) FROM act WHERE action <> 'plan.approve-many'`) {
		t.Fatal("more than one act approved the plans")
	}
	for plan, b := range byPlan {
		read := decode[planBody](t, m.a.do(m.a.api, call{method: "GET", path: prefix + "/plans/" + plan, token: m.a.human("h-viewer")}),
			http.StatusOK)
		if read.State != "approved" || read.Approval == nil || *read.Approval != b.ID || read.Revision != 2 {
			t.Fatalf("plan %s: state %q, approval %v, revision %d", plan, read.State, read.Approval, read.Revision)
		}
		if n := count(t, m.a.db, `SELECT count(*) FROM approval a JOIN machine_event e ON e.machine = a.machine AND e.revision = a.revision
			WHERE a.id = $1 AND e.kind = 'approval' AND e.at = a.at AND e.entry->>'approval' = $1`, b.ID); n != 1 {
			t.Fatalf("approval %s has no timeline entry of its own", b.ID)
		}
	}
	again := decode[togetherBody](t, m.a.approveTogether(approver, "k-together-0123456789a", planB, planA), http.StatusCreated)
	if !reflect.DeepEqual(again, got) {
		t.Fatalf("replay %+v, want %+v", again, got)
	}
}

// A person approves one plan of one cluster through the same route: the set may be one plan.
func TestApproveTogetherOnePlan(t *testing.T) {
	t.Parallel()
	m := newManyEnv(t)
	plan := m.a.newPlan(t, "k-plan-one-0123456789ab")
	got := decode[togetherBody](t, m.a.approveTogether(m.a.human("h-approver"), "k-together-one-01234567", plan), http.StatusCreated)
	if len(got.Approvals) != 1 || got.Approvals[0].Plan != plan {
		t.Fatalf("answer %+v", got)
	}
}

// The contract's answer to "does the rest go through": it does not. Every plan that cannot be approved is named
// with its reason, the plans that could be approved stay proposed, and nothing is written. The status is the most
// specific one: forbidden over not found over conflict.
func TestApproveTogetherAllOrNothing(t *testing.T) {
	t.Parallel()
	m := newManyEnv(t)
	good := m.a.newPlan(t, "k-plan-good-0123456789a")
	cancelled, expired, done := m.b.newPlan(t, "k-plan-canc-0123456789a"), m.a.newPlan(t, "k-plan-expd-0123456789a"),
		m.b.newPlan(t, "k-plan-done-0123456789a")
	mustExec(t, m.a.db, `UPDATE plan_state SET state = 'cancelled', reason = 'cancelled', revision = 2 WHERE plan = $1`, cancelled)
	m.a.expirePlan(t, expired, 0)
	m.b.approveAs(t, done, m.b.principalOf("h-approver-other"))
	approver := m.a.human("h-approver")

	doc := wantProblem(t, m.a.approveTogether(approver, "k-together-conf-012345", good, cancelled, expired, done), http.StatusConflict, "conflict")
	want := map[string]string{cancelled: "conflict/cancelled", expired: "conflict/expired", done: "conflict/approved"}
	if got := failures(t, doc); !reflect.DeepEqual(got, want) {
		t.Fatalf("refused plans %v, want %v", got, want)
	}
	m.wantNothingWritten(t, 1)
	m.a.wantUnapproved(t, good, "proposed")

	unknown := id.New(id.Plan)
	doc = wantProblem(t, m.a.approveTogether(approver, "k-together-miss-012345", good, cancelled, unknown), http.StatusNotFound, "not-found")
	want = map[string]string{cancelled: "conflict/cancelled", unknown: "not-found/"}
	if got := failures(t, doc); !reflect.DeepEqual(got, want) {
		t.Fatalf("refused plans %v, want %v", got, want)
	}
	m.wantNothingWritten(t, 1)
	m.a.wantUnapproved(t, good, "proposed")
}

// A machine whose scope is pre-restore unaccounted refuses its plan as the single route does, and the act with it.
func TestApproveTogetherRecoveryMode(t *testing.T) {
	t.Parallel()
	m := newManyEnv(t)
	planA, planB := m.a.newPlan(t, "k-plan-a-0123456789abc"), m.b.newPlan(t, "k-plan-b-0123456789abc")
	mustExec(t, m.a.db, `UPDATE machine SET scope_state = 'pre-restore-unaccounted' WHERE id = $1`, m.b.machine)
	doc := wantProblem(t, m.a.approveTogether(m.a.human("h-approver"), "k-together-scope-01234", planA, planB), http.StatusConflict, "conflict")
	if got, want := failures(t, doc), map[string]string{planB: "recovery-mode-active/"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("refused plans %v, want %v", got, want)
	}
	m.wantNothingWritten(t, 0)
}

// §10.6: the role is judged on each plan's cluster. A warden of cluster A only is refused the whole act where a plan
// of B is named, with that plan named; granted B too, the same act goes through. A person with no warden anywhere is
// refused by the route's own check, and names nothing.
func TestApproveTogetherRoles(t *testing.T) {
	t.Parallel()
	m := newManyEnv(t)
	planA, planB := m.a.newPlan(t, "k-plan-a-0123456789abc"), m.b.newPlan(t, "k-plan-b-0123456789abc")
	viewer := m.a.human("h-viewer")
	wantProblem(t, m.a.approveTogether(viewer, "k-together-none-01234", planA), http.StatusForbidden, "forbidden")

	grantA := m.a.grant("h-viewer", auth.Warden, m.a.cluster)
	doc := wantProblem(t, m.a.approveTogether(viewer, "k-together-mixed-0123", planA, planB), http.StatusForbidden, "forbidden")
	if got, want := failures(t, doc), map[string]string{planB: "forbidden/"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("refused plans %v, want %v", got, want)
	}
	if list, _ := doc["plans"].([]any); len(list) != 1 || list[0].(map[string]any)["cluster"] != m.b.cluster {
		t.Fatalf("the refusal does not name the cluster of the plan: %v", doc["plans"])
	}
	m.wantNothingWritten(t, 0)

	got := decode[togetherBody](t, m.a.approveTogether(viewer, "k-together-onlya-0123", planA), http.StatusCreated)
	if len(got.Approvals) != 1 || got.Approvals[0].Plan != planA {
		t.Fatalf("answer %+v", got)
	}
	m.a.grant("h-viewer", auth.Warden, m.b.cluster)
	got = decode[togetherBody](t, m.a.approveTogether(viewer, "k-together-onlyb-0123", planB), http.StatusCreated)
	if len(got.Approvals) != 1 || got.Approvals[0].Plan != planB {
		t.Fatalf("answer %+v", got)
	}
	m.a.endGrant(grantA)
	wantProblem(t, m.a.approveTogether(viewer, "k-together-lost-01234", planA), http.StatusForbidden, "forbidden")
}

// A person who may not read cluster B is not told its name, or whether a plan of it exists: the plan reads
// forbidden, as the single route's 403 reads, and an unknown one the same.
func TestApproveTogetherNamesNoUnreadableCluster(t *testing.T) {
	t.Parallel()
	m := newManyEnv(t)
	planA, planB := m.a.newPlan(t, "k-plan-a-0123456789abc"), m.b.newPlan(t, "k-plan-b-0123456789abc")
	// h-viewer minted without the group that maps to viewer holds only what a grant gives it.
	tok, err := m.a.iss.MintWithoutGroup("h-viewer", "bw-viewers", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	m.a.grant("h-viewer", auth.Warden, m.a.cluster)
	unknown := id.New(id.Plan)
	doc := wantProblem(t, m.a.approveTogether(tok, "k-together-hidden-0123", planA, planB, unknown), http.StatusForbidden, "forbidden")
	if got, want := failures(t, doc), map[string]string{planB: "forbidden/", unknown: "forbidden/"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("refused plans %v, want %v", got, want)
	}
	for _, v := range doc["plans"].([]any) {
		if f := v.(map[string]any); f["cluster"] != nil || f["machine"] != nil {
			t.Fatalf("a plan of a cluster the person may not read names it: %v", f)
		}
	}
	m.wantNothingWritten(t, 0)
}

// Each approval of the act carries what T5a computes for its own plan: the self-approval reasons and the unseen
// overwrite of a revert, in the body and in the plan's timeline entry.
func TestApproveTogetherPerPlanMarks(t *testing.T) {
	t.Parallel()
	m := newManyEnv(t)
	openDriftOn(t, m.a.db, m.a.machine)
	all := m.a.human("h-all")
	planA := decode[planBody](t, m.a.plan(m.a.human("h-all"), "k-plan-a-0123456789abc", applyBody(m.a.target.rel, m.a.machine, "")),
		http.StatusCreated).ID
	planB := m.b.newPlan(t, "k-plan-b-0123456789abc")
	got := decode[togetherBody](t, m.a.approveTogether(all, "k-together-marks-0123", planA, planB), http.StatusCreated)
	byPlan := map[string]approvalBody{}
	for _, b := range got.Approvals {
		byPlan[b.Plan] = b
	}
	if a := byPlan[planA]; !a.UnseenOverwrite || !reflect.DeepEqual(a.SelfApproval, selfApproval{Marked: true, Reasons: []string{"created-plan"}}) {
		t.Fatalf("the revert's approval %+v", a)
	}
	if b := byPlan[planB]; b.UnseenOverwrite || !reflect.DeepEqual(b.SelfApproval, selfApproval{Marked: true, Reasons: []string{"owned-automation"}}) {
		t.Fatalf("the ordinary plan's approval %+v", b)
	}
	for plan, want := range map[string]string{planA: "true", planB: "false"} {
		if n := count(t, m.a.db, `SELECT count(*) FROM machine_event WHERE kind = 'approval' AND entry->>'plan' = $1
			AND entry->'unseenOverwrite' = $2::jsonb`, plan, want); n != 1 {
			t.Fatalf("the timeline entry of %s does not record unseenOverwrite %s", plan, want)
		}
	}
}

// An approval of an earlier epoch is void: a set that names such a plan approves it again, at the next revision, next to
// a plan nobody approved.
func TestApproveTogetherAfterEpochChange(t *testing.T) {
	t.Parallel()
	m := newManyEnv(t)
	planA, planB := m.a.newPlan(t, "k-plan-a-0123456789abc"), m.b.newPlan(t, "k-plan-b-0123456789abc")
	approver := m.a.human("h-approver")
	before := decode[approvalBody](t, m.a.approve(approver, "k-approve-before-01234", planA), http.StatusCreated)
	ep := newEpoch(t, m.a.db)
	got := decode[togetherBody](t, m.a.approveTogether(approver, "k-together-epoch-0123", planA, planB), http.StatusCreated)
	for _, b := range got.Approvals {
		if b.Epoch != ep || b.ID == before.ID {
			t.Fatalf("approval %+v after %+v", b, before)
		}
	}
	read := decode[planBody](t, m.a.do(m.a.api, call{method: "GET", path: prefix + "/plans/" + planA, token: m.a.human("h-viewer")}), http.StatusOK)
	if read.State != "approved" || read.Revision != 3 {
		t.Fatalf("plan after re-approval: state %q, revision %d", read.State, read.Revision)
	}
}

// The body's shape: a set of one to 200 distinct, well-formed plan identifiers, and nothing else.
func TestApproveTogetherBody(t *testing.T) {
	t.Parallel()
	m := newManyEnv(t)
	plan := m.a.newPlan(t, "k-plan-a-0123456789abc")
	tok := m.a.human("h-approver")
	many := make([]string, 201)
	for i := range many {
		many[i] = id.New(id.Plan)
	}
	for name, body := range map[string]string{
		"empty":        `{"plans":[]}`,
		"absent":       `{}`,
		"duplicate":    `{"plans":["` + plan + `","` + plan + `"]}`,
		"malformed":    `{"plans":["pln_x"]}`,
		"another kind": `{"plans":["` + m.a.machine + `"]}`,
		"too many":     `{"plans":["` + strings.Join(many, `","`) + `"]}`,
		"extra member": `{"plans":["` + plan + `"],"cluster":"` + m.a.cluster + `"}`,
		"not a list":   `{"plans":"` + plan + `"}`,
	} {
		wantProblem(t, m.a.do(m.a.api, call{method: "POST", path: prefix + "/approvals", token: tok, key: key, body: body}),
			http.StatusBadRequest, "invalid-request")
		if n := count(t, m.a.db, `SELECT count(*) FROM approval`); n != 0 {
			t.Fatalf("%s: an approval was written", name)
		}
	}
}

// Rule 5: the act takes the machines of its plans in ascending identifier order, whatever order the request lists them
// in, so it never holds a higher machine while it waits for a lower one. The probe is a NOWAIT lock on the higher
// machine while the lower one is held by the test; its control is the same probe on the lower one, which must fail.
func TestApproveTogetherLocksMachinesInOrder(t *testing.T) {
	t.Parallel()
	m := newManyEnv(t)
	lowPlan, highPlan := m.a.newPlan(t, "k-plan-a-0123456789abc"), m.b.newPlan(t, "k-plan-b-0123456789abc")
	low, high := m.a.machine, m.b.machine
	if low > high {
		low, high, lowPlan, highPlan = high, low, highPlan, lowPlan
	}
	lock, err := m.a.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback() }()
	if _, err := lock.Exec(`SELECT 1 FROM machine WHERE id = $1 FOR UPDATE`, low); err != nil {
		t.Fatal(err)
	}
	probe := func(machine string) error {
		tx, err := m.a.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		_, err = tx.Exec(`SELECT 1 FROM machine WHERE id = $1 FOR UPDATE NOWAIT`, machine)
		return err
	}
	if err := probe(low); err == nil {
		t.Fatal("the control probe took a machine the test holds")
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- m.a.approveTogether(m.a.human("h-approver"), "k-together-order-01234", highPlan, lowPlan)
	}()
	waitForLockWaits(t, m.a.db, 1)
	if err := probe(high); err != nil {
		t.Fatalf("the act holds the higher machine while it waits for the lower one: %v", err)
	}
	if err := lock.Rollback(); err != nil {
		t.Fatal(err)
	}
	decode[togetherBody](t, <-done, http.StatusCreated)
}

// The plan's state is read under the machine locks: a plan cancelled while the act waited for its machine is named
// cancelled and nothing is approved.
func TestApproveTogetherPlanCancelledInWait(t *testing.T) {
	t.Parallel()
	m := newManyEnv(t)
	planA, planB := m.a.newPlan(t, "k-plan-a-0123456789abc"), m.b.newPlan(t, "k-plan-b-0123456789abc")
	lock, err := m.a.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback() }()
	if _, err := lock.Exec(`SELECT 1 FROM machine WHERE id = $1 FOR UPDATE`, m.b.machine); err != nil {
		t.Fatal(err)
	}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- m.a.approveTogether(m.a.human("h-approver"), "k-together-cancel-0123", planA, planB) }()
	waitForLockWaits(t, m.a.db, 1)
	if _, err := lock.Exec(`UPDATE plan_state SET state = 'cancelled', reason = 'cancelled', revision = 2 WHERE plan = $1`, planB); err != nil {
		t.Fatal(err)
	}
	if err := lock.Commit(); err != nil {
		t.Fatal(err)
	}
	doc := wantProblem(t, <-done, http.StatusConflict, "conflict")
	if got, want := failures(t, doc), map[string]string{planB: "conflict/cancelled"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("refused plans %v, want %v", got, want)
	}
	m.wantNothingWritten(t, 0)
	m.a.wantUnapproved(t, planA, "proposed")
}

// Rule 4: the expiry is judged after the act-order wait, for every plan of the act. One plan that lapsed in the wait
// refuses the act, names it expired, and the plan that was still in time is not approved either.
func TestApproveTogetherAfterActOrderWait(t *testing.T) {
	t.Parallel()
	m := newManyEnv(t)
	late, timely := m.a.newPlan(t, "k-plan-late-0123456789ab"), m.b.newPlan(t, "k-plan-timely-0123456789")
	expires := m.a.expirePlan(t, late, 3*time.Second)
	lock := holdActOrder(t, m.a.db)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- m.a.approveTogether(m.a.human("h-approver"), "k-together-late-012345", late, timely) }()
	dbtest.WaitForLockWait(t, m.a.db)
	time.Sleep(time.Until(expires.Add(200 * time.Millisecond)))
	if err := lock.Rollback(); err != nil {
		t.Fatal(err)
	}
	doc := wantProblem(t, <-done, http.StatusConflict, "conflict")
	if got, want := failures(t, doc), map[string]string{late: "conflict/expired"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("refused plans %v, want %v", got, want)
	}
	m.wantNothingWritten(t, 0)
	m.a.wantUnapproved(t, late, "proposed")
	m.b.wantUnapproved(t, timely, "proposed")
}

// Rule 2: an approver revoked while the act waits on a machine's lock is refused once the act holds its principal,
// and nothing is written.
func TestApproveTogetherApproverRevokedInWait(t *testing.T) {
	t.Parallel()
	m := newManyEnv(t)
	planA, planB := m.a.newPlan(t, "k-plan-a-0123456789abc"), m.b.newPlan(t, "k-plan-b-0123456789abc")
	approver, recovery, who := m.a.human("h-approver"), m.a.human("h-recovery"), m.a.principalOf("h-approver")
	lock, err := m.a.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback() }()
	if _, err := lock.Exec(`SELECT 1 FROM machine WHERE id = $1 FOR UPDATE`, m.a.machine); err != nil {
		t.Fatal(err)
	}
	// T5c locks every machine row too, so the revocation queues on the row first and the act behind it.
	revoked := make(chan *httptest.ResponseRecorder, 1)
	go func() { revoked <- revoke(m.a.env, recovery, key, `{"identity":"`+who+`","reason":"left"}`) }()
	waitForLockWaits(t, m.a.db, 1)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- m.a.approveTogether(approver, "k-together-revoked-012", planA, planB) }()
	waitForLockWaits(t, m.a.db, 2)
	if err := lock.Rollback(); err != nil {
		t.Fatal(err)
	}
	revocationOf(t, <-revoked)
	wantProblem(t, <-done, http.StatusForbidden, "identity-revoked")
	m.wantNothingWritten(t, 0)
}

// Two acts over the same plans in opposite orders both finish: one approves and the other finds the plans
// approved, and none ends as a server error.
func TestApproveTogetherOppositeOrders(t *testing.T) {
	t.Parallel()
	m := newManyEnv(t)
	planA, planB := m.a.newPlan(t, "k-plan-a-0123456789abc"), m.b.newPlan(t, "k-plan-b-0123456789abc")
	one, two := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	go func() { one <- m.a.approveTogether(m.a.human("h-approver"), "k-together-one-0123456789", planA, planB) }()
	go func() { two <- m.a.approveTogether(m.a.human("h-all"), "k-together-two-0123456789", planB, planA) }()
	codes := []int{(<-one).Code, (<-two).Code}
	slices.Sort(codes)
	if !reflect.DeepEqual(codes, []int{http.StatusCreated, http.StatusConflict}) {
		t.Fatalf("answers %v, want one 201 and one 409", codes)
	}
	if n := count(t, m.a.db, `SELECT count(*) FROM approval`); n != 2 {
		t.Fatalf("%d approvals, want 2", n)
	}
}

// Two approvals of one act: the schema lets approvals share an act, and still requires one for a person's approval and
// none for a rule's.
func TestApprovalsMayShareAnAct(t *testing.T) {
	t.Parallel()
	m := newManyEnv(t)
	planA, planB := m.a.newPlan(t, "k-plan-a-0123456789abc"), m.b.newPlan(t, "k-plan-b-0123456789abc")
	got := decode[togetherBody](t, m.a.approveTogether(m.a.human("h-approver"), "k-together-share-0123", planA, planB), http.StatusCreated)
	if n := count(t, m.a.db, `SELECT count(*) FROM approval WHERE act = $1`, got.Act); n != 2 {
		t.Fatalf("%d approvals share the act", n)
	}
	var constraint string
	if err := m.a.db.QueryRow(`SELECT pg_get_constraintdef(oid) FROM pg_constraint WHERE conname = 'approval_by_person_or_rule'`).Scan(&constraint); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(constraint, "act IS NOT NULL") {
		t.Fatalf("approval_by_person_or_rule no longer ties act to the approver: %s", constraint)
	}
}

// A replay of an act by a person who lost `warden` on one of its clusters is refused, not answered the stored 201
// (§10.6): the check before the idempotency lookup admits a role on any cluster, so the per-plan role is judged for a
// replay too. A person who still holds the role on every plan the act approved gets the stored answer.
func TestApproveTogetherReplayAfterRoleLost(t *testing.T) {
	t.Parallel()
	m := newManyEnv(t)
	planA, planB := m.a.newPlan(t, "k-plan-a-0123456789abc"), m.b.newPlan(t, "k-plan-b-0123456789abc")
	person := m.a.human("h-viewer")
	m.a.grant("h-viewer", auth.Warden, m.a.cluster)
	grantB := m.a.grant("h-viewer", auth.Warden, m.b.cluster)
	first := decode[togetherBody](t, m.a.approveTogether(person, "k-together-replay-012", planA, planB), http.StatusCreated)

	again := decode[togetherBody](t, m.a.approveTogether(person, "k-together-replay-012", planA, planB), http.StatusCreated)
	if !reflect.DeepEqual(first, again) {
		t.Fatalf("a replay by a person who holds both roles answered %+v, want %+v", again, first)
	}
	m.a.endGrant(grantB)
	doc := wantProblem(t, m.a.approveTogether(person, "k-together-replay-012", planA, planB), http.StatusForbidden, "forbidden")
	if got, want := failures(t, doc), map[string]string{planB: "forbidden/"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("refused plans %v, want %v", got, want)
	}
	if detail, _ := doc["detail"].(string); strings.Contains(detail, "none was approved") || !strings.Contains(detail, "no longer") {
		t.Fatalf("a refused replay says %q: it must not claim what the original request approved", detail)
	}
	if a, n := count(t, m.a.db, `SELECT count(*) FROM approval`), count(t, m.a.db, `SELECT count(*) FROM act WHERE action = 'plan.approve-many'`); a != 2 || n != 1 {
		t.Fatalf("%d approvals and %d approve-many acts after the refused replay, want 2 and 1", a, n)
	}
}

// The act, every approval, every machine entry and the answer carry one time, read after the act-order wait: the audit
// trail's `at` is not the start of a transaction that waited for the lock.
func TestApproveTogetherOneTimeAfterActOrderWait(t *testing.T) {
	t.Parallel()
	m := newManyEnv(t)
	planA, planB := m.a.newPlan(t, "k-plan-a-0123456789abc"), m.b.newPlan(t, "k-plan-b-0123456789abc")
	lock := holdActOrder(t, m.a.db)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- m.a.approveTogether(m.a.human("h-approver"), "k-together-time-012345", planA, planB) }()
	dbtest.WaitForLockWait(t, m.a.db)
	time.Sleep(1500 * time.Millisecond)
	if err := lock.Rollback(); err != nil {
		t.Fatal(err)
	}
	got := decode[togetherBody](t, <-done, http.StatusCreated)
	if n := count(t, m.a.db, `SELECT count(*) FROM act WHERE id = $1 AND at = $2`, got.Act, got.At); n != 1 {
		t.Errorf("%d acts at the answer's time, want 1", n)
	}
	if n := count(t, m.a.db, `SELECT count(*) FROM approval WHERE act = $1 AND at = $2`, got.Act, got.At); n != 2 {
		t.Errorf("%d approvals at the answer's time, want 2", n)
	}
	if n := count(t, m.a.db, `SELECT count(*) FROM machine_event WHERE kind = 'approval' AND at = $1`, got.At); n != 2 {
		t.Errorf("%d machine entries at the answer's time, want 2", n)
	}
}
