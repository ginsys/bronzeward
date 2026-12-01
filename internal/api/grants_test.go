package api

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/id"
)

// Stored grants (persistence-api.md §10.6). No route writes one yet, so these tests write the rows.

// toolAct writes the act a grant or its end references, as the server's tool records one.
func (e *env) toolAct(principal, action string) string {
	e.t.Helper()
	act := id.New(id.Act)
	mustExec(e.t, e.db, `INSERT INTO act (id, principal, principal_kind, via, action, subjects, epoch, at)
		SELECT $1, $2, 'human', 'tool', $3, '{}', epoch, now() FROM installation_state`, act, principal, action)
	return act
}

// grant writes a grant of role to the human sub, installation-wide or for clusters, of the current
// epoch, and returns it.
func (e *env) grant(sub string, role auth.Role, clusters ...string) string {
	e.t.Helper()
	subject, by := e.principalOf(sub), e.principalOf("h-recovery")
	var list any
	if len(clusters) > 0 {
		list = clusters
	}
	g := id.New(id.Grant)
	mustExec(e.t, e.db, `INSERT INTO role_grant (id, subject, role, installation, clusters, reason, granted_by, granted_role,
			epoch, at, act)
		SELECT $1, $2, $3, $4::text[] IS NULL, $4, 'synthetic', $5, 'admin', epoch, now(), $6 FROM installation_state`,
		g, subject, string(role), list, by, e.toolAct(by, "grant.create"))
	return g
}

const insertGrantEnd = `INSERT INTO role_grant_end (role_grant, revoked_by, role, reason, act, epoch, at)
	SELECT $1, $2, 'admin', 'synthetic', $3, epoch, now() FROM installation_state`

// endGrant revokes g.
func (e *env) endGrant(g string) {
	e.t.Helper()
	by := e.principalOf("h-recovery")
	mustExec(e.t, e.db, insertGrantEnd, g, by, e.toolAct(by, "grant.revoke"))
}

var (
	viewerRoles    = []auth.Role{auth.Viewer}
	authorRoles    = []auth.Role{auth.Viewer, auth.Author}
	publisherRoles = []auth.Role{auth.Viewer, auth.Author, auth.Publisher}
)

// §10.6 "A request's roles" and the states of "Records": a human's effective roles are the mapped
// ones and those of its active installation-wide grants, read on each request.
func TestStoredGrantRoles(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	roles := func(name, token string, want []auth.Role) {
		t.Helper()
		if b, body := e.identity(token); !slices.Equal(b.Roles, want) {
			t.Errorf("%s: %s; want roles %v", name, body, want)
		}
	}
	roles("a subject with no row", e.human("h-viewer"), viewerRoles)

	higher := e.grant("h-viewer", auth.Publisher)
	roles("a stored role above the mapped one", e.human("h-viewer"), publisherRoles)
	e.grant("h-publisher", auth.Viewer)
	roles("a mapped role above the stored one", e.human("h-publisher"), publisherRoles)
	e.grant("h-author", auth.Admin)
	roles("a stored admin", e.human("h-author"), anyRole)
	roleless, err := e.iss.MintWithoutGroup("h-viewer", "bw-viewers", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	roles("a stored role and no mapped one", roleless, publisherRoles)

	e.endGrant(higher)
	roles("a revoked grant", e.human("h-viewer"), viewerRoles)
	e.grant("h-viewer", auth.Warden, id.New(id.Cluster))
	roles("a grant of clusters, installation-wide", e.human("h-viewer"), viewerRoles)
	two, again := e.grant("h-viewer", auth.Author), e.grant("h-viewer", auth.Author)
	e.endGrant(two)
	roles("one of two like grants revoked", e.human("h-viewer"), authorRoles)
	e.endGrant(again)
	roles("both revoked", e.human("h-viewer"), viewerRoles)

	// A revoked or denied subject is refused before its grants give anything.
	e.grant("h-importer", auth.Admin)
	mustExec(t, e.db, `UPDATE principal SET revoked = true WHERE id = $1`, e.principalOf("h-importer"))
	wantProblem(t, e.do(e.api, call{method: "GET", path: prefix + "/identity", token: e.human("h-importer")}),
		http.StatusForbidden, "identity-revoked")
	cfg := e.cfg
	cfg.DeniedSubjects = []config.DeniedSubject{{Iss: e.iss.URL, Sub: "h-author"}}
	denied := newAPI(e.db, auth.NewVerifier(cfg, e.db, auth.Discover(cfg.OIDC)), cfg, deps{}, options{logf: e.logf})
	wantProblem(t, e.do(denied, call{method: "GET", path: prefix + "/identity", token: e.human("h-author")}),
		http.StatusForbidden, "identity-revoked")

	// A grant of an earlier epoch gives nothing.
	roles("before the entry", e.human("h-author"), anyRole)
	newEpoch(t, e.db)
	roles("a grant of an earlier epoch", e.human("h-author"), authorRoles)
}

// A stored role admits a route as a mapped one does, and the act records the lowest role that
// admits it.
func TestStoredGrantAdmits(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	token := r.human("h-viewer")
	wantProblem(t, r.write(r.api, token, r.key(), r.body(nil)), http.StatusForbidden, "forbidden")
	r.grant("h-viewer", auth.Admin)
	rule := decode[ruleSeen](t, r.write(r.api, token, r.key(), r.body(nil)), http.StatusCreated)
	if rule.Role != "warden" || count(t, r.db, `SELECT count(*) FROM act WHERE id = $1 AND role = 'warden'`, rule.Act) != 1 {
		t.Fatalf("recorded under %s", rule.Role)
	}
}

// §10.3.3 "A lost role": a stored warden keeps the author's rules whatever the token maps to, and
// the first request after its end, with no mapped warden, ends them.
func TestStoredWardenKeepsRules(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	rule := r.rule("h-approver", nil)
	g := r.grant("h-approver", auth.Warden)
	var taken atomic.Int64
	lost := r.roleless(options{beforeLostRole: func() error { taken.Add(1); return nil }})
	r.read(lost, r.human("h-approver"), rule.ID)
	if s := r.state(rule.ID); s != "active" || taken.Load() != 0 {
		t.Fatalf("with a stored warden the rule reads %s after %d locking transactions", s, taken.Load())
	}
	r.endGrant(g)
	r.read(lost, r.human("h-approver"), rule.ID)
	if r.ends(rule.ID, "author-role-lost") != 1 {
		t.Fatal("the request after the grant's end recorded no lost role")
	}
}

// raced sends request while a revocation of grant g of the human sub commits, locking as §10.6's T5i
// will: the subject FOR NO KEY UPDATE, then the end. The request, which read the grant as active when
// it started, waits on that lock; the revocation commits, and the request answers.
func (e *env) raced(sub, g string, request func() *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	e.t.Helper()
	subject, by := e.principalOf(sub), e.principalOf("h-recovery")
	act := e.toolAct(by, "grant.revoke")
	tx, err := e.db.Begin()
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	mustExec(e.t, tx, `SELECT 1 FROM principal WHERE id = $1 FOR NO KEY UPDATE`, subject)
	mustExec(e.t, tx, insertGrantEnd, g, by, act)
	answered := make(chan *httptest.ResponseRecorder, 1)
	go func() { answered <- request() }()
	waitForLockWaits(e.t, e.db, 1)
	if err := tx.Commit(); err != nil {
		e.t.Fatal(err)
	}
	return <-answered
}

// §10.6 "One lock covers a principal's grants": each transaction that holds its actor's principal
// reads the actor's grants again after that lock, so a revocation committed meanwhile refuses the
// request. In each case h-viewer's role comes from a stored admin grant alone. The control, the same
// request with no revocation, succeeds and records the lowest role that admits it.
func TestStoredGrantReadAgain(t *testing.T) {
	t.Parallel()
	type send func() *httptest.ResponseRecorder
	// actor is the environment, the grant that gives h-viewer its role, and two requests of the
	// route by h-viewer, one for the control and one to race.
	type actor struct {
		e              *env
		grant          string
		control, raced send
	}
	// plans is a plan environment with two proposed plans that creator, a token of it, made.
	plans := func(t *testing.T, creator func(*planEnv) string) (*planEnv, [2]string) {
		p := newPlanEnv(t)
		var ids [2]string
		for i, k := range []string{"k-grant-plan-a-01234", "k-grant-plan-b-01234"} {
			ids[i] = decode[planBody](t, p.plan(creator(p), k, applyBody(p.target.rel, p.machine, "")), http.StatusCreated).ID
		}
		return p, ids
	}
	robot := func(p *planEnv) string { return p.robot }
	const a, b = "k-grant-control-0123", "k-grant-raced-012345"
	for _, c := range []struct {
		name, role string
		build      func(t *testing.T) actor
	}{
		{"an approval", "warden", func(t *testing.T) actor {
			p, ids := plans(t, robot)
			g, token := p.grant("h-viewer", auth.Admin), p.human("h-viewer")
			return actor{p.env, g, func() *httptest.ResponseRecorder { return p.approve(token, a, ids[0]) },
				func() *httptest.ResponseRecorder { return p.approve(token, b, ids[1]) }}
		}},
		{"an approval's revocation", "warden", func(t *testing.T) actor {
			p, ids := plans(t, robot)
			approver := p.human("h-approver")
			var approvals [2]string
			for i, k := range []string{"k-grant-apr-a-012345", "k-grant-apr-b-012345"} {
				approvals[i] = decode[approvalBody](t, p.approve(approver, k, ids[i]), http.StatusCreated).ID
			}
			g, token := p.grant("h-viewer", auth.Admin), p.human("h-viewer")
			revoke := func(k, approval string) send {
				return func() *httptest.ResponseRecorder { return p.revokeApproval(token, k, approval, `{"reason":"wrong"}`) }
			}
			return actor{p.env, g, revoke(a, approvals[0]), revoke(b, approvals[1])}
		}},
		{"a cancellation as warden", "warden", func(t *testing.T) actor {
			p, ids := plans(t, robot)
			g, token := p.grant("h-viewer", auth.Admin), p.human("h-viewer")
			cancel := func(k, plan string) send {
				return func() *httptest.ResponseRecorder { return p.cancel(token, k, plan, `{"reason":"superseded"}`) }
			}
			return actor{p.env, g, cancel(a, ids[0]), cancel(b, ids[1])}
		}},
		{"a cancellation by the creator", "publisher", func(t *testing.T) actor {
			var g, token string
			p, ids := plans(t, func(p *planEnv) string {
				if g == "" {
					g, token = p.grant("h-viewer", auth.Admin), p.human("h-viewer")
				}
				return token
			})
			cancel := func(k, plan string) send {
				return func() *httptest.ResponseRecorder { return p.cancel(token, k, plan, `{"reason":"superseded"}`) }
			}
			return actor{p.env, g, cancel(a, ids[0]), cancel(b, ids[1])}
		}},
		{"a rule's writing", "warden", func(t *testing.T) actor {
			r := newRuleEnv(t)
			g, token := r.grant("h-viewer", auth.Admin), r.human("h-viewer")
			body := r.body(nil)
			return actor{r.env, g, func() *httptest.ResponseRecorder { return r.write(r.api, token, a, body) },
				func() *httptest.ResponseRecorder { return r.write(r.api, token, b, body) }}
		}},
		{"a rule's revocation", "warden", func(t *testing.T) actor {
			r := newRuleEnv(t)
			first, second := r.rule("h-approver", nil), r.rule("h-approver", nil)
			g, token := r.grant("h-viewer", auth.Admin), r.human("h-viewer")
			return actor{r.env, g, func() *httptest.ResponseRecorder { return r.revokeRule(r.api, token, a, first.ID) },
				func() *httptest.ResponseRecorder { return r.revokeRule(r.api, token, b, second.ID) }}
		}},
		{"a hide", "warden", func(t *testing.T) actor {
			p := newPlanEnv(t)
			g, token := p.grant("h-viewer", auth.Admin), p.human("h-viewer")
			hide := func(k, rev string) send {
				return func() *httptest.ResponseRecorder { return p.do(p.api, hideCall(token, k, rev, "found a value")) }
			}
			return actor{p.env, g, hide(a, p.applied.ibr), hide(b, p.target.ibr)}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			x := c.build(t)
			who := x.e.principalOf("h-viewer")
			if rec := x.control(); rec.Code/100 != 2 {
				t.Fatalf("control: %d %s", rec.Code, rec.Body)
			}
			var role string
			if err := x.e.db.QueryRow(`SELECT role FROM act WHERE principal = $1 AND via = 'api' ORDER BY seq DESC LIMIT 1`,
				who).Scan(&role); err != nil || role != c.role {
				t.Fatalf("the control's act records %q, %v; want %s", role, err, c.role)
			}
			acts := func() int {
				return count(t, x.e.db, `SELECT count(*) FROM act WHERE principal = $1 AND via = 'api'`, who)
			}
			before := acts()
			wantProblem(t, x.e.raced("h-viewer", x.grant, x.raced), http.StatusForbidden, "forbidden")
			if n := acts(); n != before {
				t.Fatalf("%d acts after the refusal", n-before)
			}
		})
	}
}

// §10.6 "Recovery mode and restore": a grant gives its role only in the epoch it was written in. An
// entry that commits after the request read the grants and before it reads the epoch under the
// installation state's lock leaves the request without them. The token maps to no role, so h-viewer's
// role is the stored one alone.
func TestStoredGrantEntryInRequest(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	cl := e.createCluster(e.api, e.human("h-importer"), "k-cluster-0123456789")
	token, err := e.iss.MintWithoutGroup("h-viewer", "bw-viewers", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// entering sends c while an entry holds the installation state, and commits the entry once the
	// request waits for it.
	entering := func(role auth.Role, c call) (*httptest.ResponseRecorder, string) {
		t.Helper()
		e.grant("h-viewer", role)
		ep := id.New(id.Epoch)
		tx, err := e.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		mustExec(t, tx, "INSERT INTO recovery_epoch (epoch, entered_at) VALUES ($1, now())", ep)
		mustExec(t, tx, "UPDATE installation_state SET epoch = $1", ep)
		answered := make(chan *httptest.ResponseRecorder, 1)
		go func() { answered <- e.do(e.api, c) }()
		waitForLockWaits(t, e.db, 1)
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		return <-answered, ep
	}
	for _, path := range []string{prefix + "/clusters", prefix + "/acts"} {
		rec, _ := entering(auth.Viewer, call{method: "GET", path: path, token: token})
		wantProblem(t, rec, http.StatusForbidden, "forbidden")
	}
	rec, ep := entering(auth.Viewer, call{method: "GET", path: prefix + "/identity", token: token})
	if b := decode[identityBody](t, rec, http.StatusOK); len(b.Roles) != 0 || b.Epoch != ep {
		t.Fatalf("identity after the entry: %s", rec.Body)
	}
	// A mutation that names no expected epoch is not refused for the epoch, so its role must be.
	rec, _ = entering(auth.Author, call{method: "POST", path: prefix + "/drafts", token: token, key: key,
		body: `{"cluster":"` + cl + `","title":"after the entry"}`})
	wantProblem(t, rec, http.StatusForbidden, "forbidden")
	if n := count(t, e.db, `SELECT count(*) FROM act WHERE action = 'draft.create'`); n != 0 {
		t.Fatalf("%d drafts", n)
	}
}

// §10.6 "Recovery mode and restore": before entry, a stored admin of the current epoch can make the
// entry, and the entry moves the grant to an earlier epoch, so it gives nothing after it.
func TestStoredAdminEntersRecovery(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	var entered atomic.Int32
	rec := recoveryStart(t, e, &entered)
	token := e.human("h-viewer")
	enter := func(key string) int {
		return e.do(rec, call{method: "POST", path: path(entryPattern), token: token, key: key, body: entryBodyText}).Code
	}
	if code := enter("k-entry-none-0123456789"); code != http.StatusForbidden {
		t.Fatalf("without a grant: %d", code)
	}
	e.grant("h-viewer", auth.Admin)
	if code := enter("k-entry-grant-0123456789"); code != http.StatusCreated || entered.Load() != 1 {
		t.Fatalf("with a stored admin: %d, %d entries", code, entered.Load())
	}
	identity := e.do(rec, call{method: "GET", path: prefix + "/identity", token: token})
	if b := decode[identityBody](t, identity, http.StatusOK); !slices.Equal(b.Roles, viewerRoles) {
		t.Fatalf("after the entry: roles %v", b.Roles)
	}
	wantProblem(t, e.do(rec, call{method: "POST", path: prefix + "/recovery/exits", token: token, key: key,
		body: `{"reason":"done"}`}), http.StatusForbidden, "forbidden")
}
