package api

import (
	"net/http"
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
