package api

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/id"
)

// ruledEnv is a matchEnv with an apply plan its rule approved at creation.
type ruledEnv struct {
	*matchEnv
	rule ruleSeen
	b    planBody
}

func newRuled(t *testing.T) *ruledEnv {
	t.Helper()
	m := newMatchEnv(t, true)
	r := &ruledEnv{matchEnv: m, rule: m.applyRule(t)}
	r.b = m.apply(t)
	m.wantRuled(t, r.b, r.rule.ID)
	return r
}

// The ends of a rule, as a test brings them about. Each answers the API that sees the end: the
// environment's own, except for a listing, which is deployment configuration.
func (r *ruledEnv) revokeIt(t *testing.T) http.Handler {
	t.Helper()
	decode[ruleRevocationBody](t, r.rules.revokeRule(r.api, r.human("h-approver"), r.key(), r.rule.ID),
		http.StatusCreated)
	return r.api
}

func (r *ruledEnv) expireIt(t *testing.T) http.Handler {
	t.Helper()
	r.alter(t, "approval_rule", `UPDATE approval_rule SET at = clock_timestamp() - interval '2 hours',
		expires_at = clock_timestamp() - interval '1 millisecond' WHERE id = $1`, r.rule.ID)
	return r.api
}

func (r *ruledEnv) loseRole(t *testing.T) http.Handler {
	t.Helper()
	demoted := r.rules.roleless(options{})
	decode[map[string]any](t, r.do(demoted, call{method: "GET", path: prefix + "/identity", token: r.human("h-approver")}),
		http.StatusOK)
	return r.api
}

// revokeGrant revokes a stored warden grant of the rule's author, whom the mapping still makes a
// warden.
func (r *ruledEnv) revokeGrant(t *testing.T) http.Handler {
	t.Helper()
	g := r.grant("h-approver", auth.Warden)
	decode[grantRevocationSeen](t, r.do(r.api, revokeGrantCall(r.human("h-recovery"), r.key(), g)), http.StatusCreated)
	return r.api
}

func (r *ruledEnv) revokeAuthor(t *testing.T) http.Handler {
	t.Helper()
	revocationOf(t, revoke(r.env, r.human("h-recovery"), r.key(),
		`{"identity":"`+r.rule.Author+`","reason":"left"}`))
	return r.api
}

func (r *ruledEnv) listAuthor(t *testing.T) http.Handler {
	t.Helper()
	r.cfg.DeniedSubjects = []config.DeniedSubject{{Iss: r.iss.URL, Sub: "h-approver"}}
	r.api = r.build(options{})
	return r.api
}

func (r *ruledEnv) candidates(t *testing.T) []dispatchCandidate {
	t.Helper()
	cs, err := observer(t, r.env, &fakeExecutor{}, options{}).dispatchCandidates(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func (r *ruledEnv) stored(t *testing.T) (state, reason string) {
	t.Helper()
	var why sql.NullString
	if err := r.db.QueryRow(`SELECT state, reason FROM plan_state WHERE plan = $1`, r.b.ID).Scan(&state, &why); err != nil {
		t.Fatal(err)
	}
	return state, why.String
}

// listed are the plans a viewer's list with the state filter answers through h.
func (r *ruledEnv) listed(t *testing.T, h http.Handler, state string) []string {
	t.Helper()
	l := decode[listPage[planBody]](t, r.do(h, call{method: "GET", path: prefix + "/plans?state=" + state,
		token: r.human("h-viewer")}), http.StatusOK)
	var out []string
	for _, p := range l.Items {
		out = append(out, p.ID)
	}
	return out
}

// §10.3.3 "Ending a rule, and what the end reaches": an end reaches the uncommitted plan, which
// reads revoked, by id, in the list and to the position read and the controller, before any
// transaction wrote it; the commitment refuses it with the end's cause; and the next transaction
// that writes its state, a revocation of the approval, writes the end's reason.
func TestRuleEndsReachUncommittedPlans(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name          string
		end           func(*ruledEnv, *testing.T) http.Handler
		reason, cause string
	}{
		{"revocation", (*ruledEnv).revokeIt, "rule-revoked", "the approval rule is revoked"},
		{"expiry", (*ruledEnv).expireIt, "rule-expired", "the approval rule has expired"},
		{"lost role", (*ruledEnv).loseRole, "author-role-lost", "the approval rule's author no longer holds warden"},
		{"revoked grant", (*ruledEnv).revokeGrant, "author-grant-revoked", "a grant of the approval rule's author was revoked"},
		{"identity revocation", (*ruledEnv).revokeAuthor, "identity-revoked", "the approver's identity is revoked"},
		{"listed author", (*ruledEnv).listAuthor, "identity-revoked", "the approver's identity is revoked"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRuled(t)
			if cs := r.candidates(t); len(cs) != 1 || cs[0].plan != r.b.ID {
				t.Fatalf("candidates before the end %+v", cs)
			}
			h := c.end(r, t)
			if got := r.get(t, h, r.b.ID); got.State != "revoked" {
				t.Fatalf("plan reads %q", got.State)
			}
			if !slices.Contains(r.listed(t, h, "revoked"), r.b.ID) || slices.Contains(r.listed(t, h, "approved"), r.b.ID) {
				t.Fatal("the list's state filter does not read the plan revoked")
			}
			pos := decode[positionBody](t, r.do(h, call{method: "GET", path: prefix + "/machines/" + r.machine + "/position",
				token: r.human("h-viewer")}), http.StatusOK)
			if pos.Plan != nil {
				t.Fatalf("the position names the plan %+v", pos.Plan)
			}
			if cs := r.candidates(t); len(cs) != 0 {
				t.Fatalf("candidates after the end %+v", cs)
			}
			if state, reason := r.stored(t); state != "approved" || reason != "" {
				t.Fatalf("stored %s %s before any writer", state, reason)
			}
			ce, err := r.commit(t, r.b)
			ce.wantRefused(t, err, "1", c.cause, "")
			decode[approvalRevocationBody](t, r.do(h, call{method: "POST", path: prefix + "/approvals/" + *r.b.Approval + "/revocations",
				token: r.human("h-recovery"), key: r.key(), body: `{"reason":"ended"}`}), http.StatusCreated)
			if state, reason := r.stored(t); state != "revoked" || reason != c.reason {
				t.Fatalf("stored %s %q, want revoked %q", state, reason, c.reason)
			}
		})
	}
}

// Of two ends the earlier gives the reason, an author's identity revocation before the plan's
// expiry before either; an end after the plan's expiry leaves it expired.
func TestRuleEndOrder(t *testing.T) {
	t.Parallel()
	revokeApproval := func(r *ruledEnv, t *testing.T) {
		t.Helper()
		decode[approvalRevocationBody](t, r.revokeApproval(r.human("h-recovery"), r.key(), *r.b.Approval,
			`{"reason":"ended"}`), http.StatusCreated)
	}
	for _, c := range []struct {
		name, state, reason string
		setup               func(*ruledEnv, *testing.T)
	}{
		{"expired, then revoked", "revoked", "rule-expired", func(r *ruledEnv, t *testing.T) { r.expireIt(t); r.revokeIt(t) }},
		{"revoked, then its author", "revoked", "identity-revoked", func(r *ruledEnv, t *testing.T) { r.revokeIt(t); r.revokeAuthor(t) }},
		{"revoked after the plan expired", "expired", "expired", func(r *ruledEnv, t *testing.T) {
			r.expirePlan(t, r.b.ID, 0)
			r.revokeIt(t)
		}},
		{"expired after the plan expired", "expired", "expired", func(r *ruledEnv, t *testing.T) {
			r.expirePlan(t, r.b.ID, 0)
			// The rule ends 1 µs after the plan's stored end: two clock reads would leave the order to
			// the time between them.
			r.alter(t, "approval_rule", `UPDATE approval_rule SET at = clock_timestamp() - interval '2 hours',
				expires_at = (SELECT expires_at FROM plan WHERE id = $2) + interval '1 microsecond' WHERE id = $1`,
				r.rule.ID, r.b.ID)
		}},
		{"no end", "revoked", "approval-revoked", func(*ruledEnv, *testing.T) {}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r := newRuled(t)
			c.setup(r, t)
			revokeApproval(r, t)
			if state, reason := r.stored(t); state != c.state || reason != c.reason {
				t.Fatalf("stored %s %q, want %s %q", state, reason, c.state, c.reason)
			}
		})
	}
}

// A rule's revocation, expiry or lost role does not reach a committed operation: comparison 1 of an
// attempt reads the author's principal and the approval only. The author's identity revocation
// does.
func TestRuleEndsAndCommittedOperations(t *testing.T) {
	t.Parallel()
	r := newRuled(t)
	if _, err := r.commit(t, r.b); err != nil {
		t.Fatal(err)
	}
	cause := func() string {
		t.Helper()
		tx, err := r.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		got, err := finalPlanCause(context.Background(), tx, r.b.ID, epoch(t, r.db), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	r.loseRole(t)
	r.expireIt(t)
	if got := cause(); got != "" {
		t.Fatalf("after the rule ended: %q", got)
	}
	if got := r.get(t, r.api, r.b.ID); got.State != "committed" {
		t.Fatalf("plan reads %q", got.State)
	}
	r.revokeAuthor(t)
	if got := cause(); got != "the approver's identity is revoked" {
		t.Fatalf("after the identity revocation: %q", got)
	}
}

// An approval by rule of an earlier epoch is not reached by an end: the plan stays approved, authorizes
// nothing, and a warden may approve it again (§8.1).
func TestRuleApprovalOfEarlierEpoch(t *testing.T) {
	t.Parallel()
	r := newRuled(t)
	r.revokeIt(t)
	newEpoch(t, r.db)
	if got := r.get(t, r.api, r.b.ID); got.State != "approved" {
		t.Fatalf("plan reads %q", got.State)
	}
	decode[approvalBody](t, r.approve(r.human("h-all"), r.key(), r.b.ID), http.StatusCreated)
}

// An identity revocation of a rule's author treats a plan the rule approved as one the identity
// approved (T5c): its machine's timeline takes the identity-revocation entry naming the plan.
func TestRuleAuthorRevocationEntry(t *testing.T) {
	t.Parallel()
	r := newRuled(t)
	r.revokeAuthor(t)
	if n := count(t, r.db, `SELECT count(*) FROM machine_event WHERE machine = $1 AND kind = 'identity-revocation'
		AND entry->>'identity' = $2 AND entry->'plans' = jsonb_build_array($3::text)`, r.machine, r.rule.Author, r.b.ID); n != 1 {
		t.Fatalf("%d identity revocation entries", n)
	}
}

// The approval table refuses a row that is both a person's and a rule's or neither, and a rule's row
// naming another author or epoch than the rule's.
func TestApprovalByRuleSchema(t *testing.T) {
	t.Parallel()
	r := newRuled(t)
	other, earlier := r.principalOf("h-all"), id.New(id.Epoch)
	mustExec(t, r.db, `INSERT INTO recovery_epoch (epoch, entered_at) VALUES ($1, now())`, earlier)
	for name, set := range map[string]string{
		"both":           `approver = rule_author, role = 'warden', act = (SELECT min(id) FROM act)`,
		"neither":        `rule = NULL, rule_author = NULL`,
		"an act":         `act = (SELECT min(id) FROM act)`,
		"a role":         `role = 'warden'`,
		"another author": `rule_author = '` + other + `'`,
		"another epoch":  `epoch = '` + earlier + `'`,
	} {
		tx, err := r.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		mustExec(t, tx, `ALTER TABLE approval DISABLE TRIGGER immutable_rows`)
		if _, err := tx.Exec(`UPDATE approval SET `+set+` WHERE id = $1`, *r.b.Approval); err == nil {
			t.Errorf("%s: the table accepted the row", name)
		}
		_ = tx.Rollback()
	}
}

// T4 holds the candidate authors' principals and the candidate rules until it commits (§10.3.3
// "Locks and checks"): a revocation of a candidate rule waits for the creation at the rule's row,
// and so does its author's lost role, which then ends a rule that has approved the plan.
func TestRuleCreationLocks(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		end  func(*matchEnv, *testing.T, ruleSeen) func() *httptest.ResponseRecorder
	}{
		{"revocation", func(m *matchEnv, _ *testing.T, rule ruleSeen) func() *httptest.ResponseRecorder {
			tok, k := m.human("h-all"), m.key()
			return func() *httptest.ResponseRecorder {
				return m.rules.revokeRule(m.api, tok, k, rule.ID)
			}
		}},
		{"lost role", func(m *matchEnv, _ *testing.T, _ ruleSeen) func() *httptest.ResponseRecorder {
			demoted, tok := m.rules.roleless(options{}), m.human("h-approver")
			return func() *httptest.ResponseRecorder {
				return m.do(demoted, call{method: "GET", path: prefix + "/identity", token: tok})
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m := newMatchEnv(t, true)
			rule := m.applyRule(t)
			end := c.end(m, t, rule)
			lock := holdActOrder(t, m.db)
			created, planKey := make(chan *httptest.ResponseRecorder, 1), m.key()
			go func() {
				created <- m.plan(m.robot, planKey, applyBody(m.target.rel, m.machine, ""))
			}()
			waitForLockWaits(t, m.db, 1)
			ended := make(chan *httptest.ResponseRecorder, 1)
			go func() { ended <- end() }()
			waitForLockWaits(t, m.db, 2)
			// Only the creation waits for the act-order lock: the end waits for a row the creation holds.
			if n := count(t, m.db, `SELECT count(*) FROM pg_stat_activity
				WHERE datname = current_database() AND wait_event = 'advisory'`); n != 1 {
				t.Fatalf("%d sessions wait on an advisory lock; want the creation alone", n)
			}
			select {
			case rec := <-ended:
				t.Fatalf("the end did not wait for the creation: %d %s", rec.Code, rec.Body)
			default:
			}
			if err := lock.Rollback(); err != nil {
				t.Fatal(err)
			}
			b := decode[planBody](t, <-created, http.StatusCreated)
			m.wantRuled(t, b, rule.ID)
			if rec := <-ended; rec.Code >= 300 {
				t.Fatalf("the end: %d %s", rec.Code, rec.Body)
			}
			if n := count(t, m.db, `SELECT count(*) FROM approval_rule_end e JOIN plan p ON p.id = $2
				WHERE e.rule = $1 AND e.at > p.created_at`, rule.ID, b.ID); n != 1 {
				t.Fatal("the rule's end is not after the plan's creation")
			}
			if got := m.get(t, m.api, b.ID); got.State != "revoked" {
				t.Fatalf("plan reads %q", got.State)
			}
		})
	}
}

// A commitment and an adoption record hold an approval's rule until they commit (§10.3.3 "Locks and
// checks"): a revocation of the rule, or its author's lost role, waits for them and finds the plan
// committed.
func TestRuleCommitmentLocks(t *testing.T) {
	t.Parallel()
	for _, operation := range []string{"apply-config", "adopt"} {
		for _, end := range []string{"revocation", "lost role"} {
			t.Run(operation+", "+end, func(t *testing.T) {
				t.Parallel()
				m := newMatchEnv(t, true)
				if operation == "adopt" {
					m.adoptable(t)
				}
				rule := m.rule(t, "h-approver", operation, m.content, nil)
				b := m.create(t, m.api, operation, "")
				m.wantRuled(t, b, rule.ID)
				var do func() *httptest.ResponseRecorder
				if end == "revocation" {
					tok, k := m.human("h-all"), m.key()
					do = func() *httptest.ResponseRecorder {
						return m.rules.revokeRule(m.api, tok, k, rule.ID)
					}
				} else {
					demoted, tok := m.rules.roleless(options{}), m.human("h-approver")
					do = func() *httptest.ResponseRecorder {
						return m.do(demoted, call{method: "GET", path: prefix + "/identity", token: tok})
					}
				}
				done := make(chan *httptest.ResponseRecorder, 1)
				held := options{commit: func(tx *sql.Tx) error {
					go func() { done <- do() }()
					waitForLockWaits(t, m.db, 1)
					return tx.Commit()
				}}
				if operation == "adopt" {
					if _, err := m.observed(t, b, held).commitAdoption(context.Background(), b.ID); err != nil {
						t.Fatal(err)
					}
				} else {
					a := observer(t, m.env, &fakeExecutor{}, held)
					ce := &commitEnv{planEnv: m.planEnv, pid: b.ID, a: a}
					ce.evidence(t, b.ID, nil)
					if _, err := a.commitPlan(context.Background(), b.ID); err != nil {
						t.Fatal(err)
					}
				}
				if rec := <-done; rec.Code >= 300 {
					t.Fatalf("the end: %d %s", rec.Code, rec.Body)
				}
				if n := count(t, m.db, `SELECT count(*) FROM approval_rule_end e JOIN operation o ON o.plan = $2
					WHERE e.rule = $1 AND e.at > o.created_at`, rule.ID, b.ID); n != 1 {
					t.Fatal("the rule's end is not after the commitment")
				}
				if got := m.get(t, m.api, b.ID); got.State != "committed" {
					t.Fatalf("plan reads %q", got.State)
				}
			})
		}
	}
}
