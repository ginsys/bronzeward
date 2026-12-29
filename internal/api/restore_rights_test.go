package api

import (
	"fmt"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/config"
)

// leftRecovery is one recovery from entry to exit on m: every scope released by hand, so the
// entry's and the exit's effects on rights are what is left to read. between runs in recovery mode,
// with the scopes released. m serves a process started after the exit.
func (m *matchEnv) leftRecovery(t *testing.T, between func()) {
	t.Helper()
	var entered atomic.Int32
	r := recoveryStart(t, m.env, &entered)
	decode[entryBody](t, m.enter(r, "1", entryBodyText), http.StatusCreated)
	mustExec(t, m.db, `UPDATE machine SET scope_state = 'released'`)
	if between != nil {
		between()
	}
	decode[exitBody](t, m.exit(r, "1"), http.StatusCreated)
	m.api = m.build(options{})
}

// A backup restores as it was (persistence-api.md §10.6 "Recovery mode and restore"): a grant, a
// token and a standing rule from before a recovery entry work after it. The rule approves nothing
// while recovery mode lasts.
func TestRestoreKeepsRights(t *testing.T) {
	t.Parallel()
	m := newMatchEnv(t, true)
	grant := m.grant("h-viewer", auth.Author)
	rule := m.applyRule(t)
	held := func(when string) {
		t.Helper()
		if b, raw := m.identity(m.human("h-viewer")); !slices.Contains(b.Roles, auth.Author) {
			t.Errorf("%s: the grant gives no role: %s", when, raw)
		}
		g := decode[grantSeen](t, m.env.get(m.api, m.human("h-recovery"), "/grants/"+grant), http.StatusOK)
		if g.State != "active" {
			t.Errorf("%s: the grant reads %s", when, g.State)
		}
		if s := m.rules.state(rule.ID); s != "active" {
			t.Errorf("%s: the rule reads %s", when, s)
		}
	}
	m.leftRecovery(t, func() {
		held("in recovery mode")
		// The restored token works, and no rule approves what it makes.
		m.wantProposed(t, m.apply(t))
	})
	held("after the exit")
	m.wantRuled(t, m.apply(t), rule.ID)
}

// A rule written after the entry waits for the exit as a restored one does.
func TestRecoveryModeRuleWaits(t *testing.T) {
	t.Parallel()
	m := newMatchEnv(t, true)
	var rule ruleSeen
	m.leftRecovery(t, func() {
		rule = m.applyRule(t)
		m.wantProposed(t, m.apply(t))
	})
	m.wantRuled(t, m.apply(t), rule.ID)
}

// In recovery mode a restored token does what it did before the entry, and no more: every route
// that needs a person still refuses it.
func TestRestoredTokenInRecoveryMode(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	token := e.issueService("restored", []auth.Role{auth.Author, auth.Publisher},
		[]auth.Permission{auth.Inventory, auth.FirstKey, auth.KeyReplacement}, auth.DefaultExpiry).Token
	var entered atomic.Int32
	decode[entryBody](t, e.enter(recoveryStart(t, e, &entered), "1", entryBodyText), http.StatusCreated)

	const renewal = "POST /identity/token-renewals"
	drafts := "/drafts/{id}"
	allowed := []string{
		"POST /clusters", "POST /machines", "POST /machines/{id}/talos-endpoints", "POST /machines/{id}/names",
		"POST /clusters/{id}/first-keys", "POST /discoveries", "GET /clusters/{id}/talos-access", "POST /drafts",
		"PUT " + drafts + "/fragments/{name}", "DELETE " + drafts + "/fragments/{name}",
		"PUT " + drafts + "/profiles/{name}", "DELETE " + drafts + "/profiles/{name}",
		"PUT " + drafts + "/assignments/{machine}", "DELETE " + drafts + "/assignments/{machine}",
		"PUT " + drafts + "/adoptions/{kind}/{name}", "DELETE " + drafts + "/adoptions/{kind}/{name}",
		"POST " + drafts + "/adoptions/{kind}/{name}/detachments", "POST " + drafts + "/discard",
		"POST " + drafts + "/publications", "POST /plans", "POST /plans/{id}/cancellations",
		"POST /machines/{id}/freezes", "POST /clusters/{id}/changes", "DELETE /clusters/{id}/changes/{change}",
		"PUT /library/fragments/{name}", "DELETE /library/fragments/{name}",
		"PUT /library/profiles/{name}", "DELETE /library/profiles/{name}", renewal,
	}
	var walked []*route
	for _, rt := range routes() {
		if rt.method != http.MethodGet || rt.pattern == "/clusters/{id}/talos-access" {
			// The entry is served by a recovery start alone, and is refused by its caller below.
			walked = append(walked, rt)
		}
	}
	// The renewal ends the token it is made with, so it goes last.
	slices.SortStableFunc(walked, func(a, b *route) int {
		if a.pattern == "/identity/token-renewals" {
			return 1
		}
		if b.pattern == "/identity/token-renewals" {
			return -1
		}
		return 0
	})
	reached := 0
	for i, rt := range walked {
		name := rt.method + " " + rt.pattern
		c := call{method: rt.method, path: routePath(rt.pattern), token: token}
		if rt.method != http.MethodGet {
			c.key, c.ifMatch, c.body = fmt.Sprintf("k-restored-%016d", i), `"1-x"`, `{}`
		}
		rec := e.do(e.api, c)
		if slices.Contains(allowed, name) {
			reached++
			if rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden {
				t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
			}
		} else if rec.Code != http.StatusForbidden && !(rt.pattern == entryPattern && rec.Code == http.StatusConflict) {
			t.Errorf("%s: %d %s; want forbidden", name, rec.Code, rec.Body)
		}
	}
	if reached != len(allowed) {
		t.Errorf("%d of the %d allowed routes exist", reached, len(allowed))
	}
}

// deniedSubjects is what keeps out an author or a service revoked after the backup: a restored rule
// of a listed author approves nothing, and a listed service's restored token is refused.
func TestRestoreKeepsDeniedOut(t *testing.T) {
	t.Parallel()
	m := newMatchEnv(t, true)
	m.applyRule(t)
	m.leftRecovery(t, nil)
	m.cfg.DeniedSubjects = []config.DeniedSubject{{Iss: m.iss.URL, Sub: "h-approver"}}
	m.wantProposed(t, m.create(t, m.build(options{}), "apply-config", ""))

	service, err := auth.NewStore(m.db, m.cfg).Issue(t.Context(), "restored-service", []auth.Role{auth.Viewer}, nil,
		auth.DefaultExpiry, "h-all", "h-all")
	if err != nil {
		t.Fatal(err)
	}
	m.cfg.DeniedSubjects = []config.DeniedSubject{{Identity: service.Identity, Name: "restored-service"}}
	wantProblem(t, m.env.get(m.build(options{}), service.Token, "/clusters"), http.StatusForbidden, "identity-revoked")
}

// An end of a restored rule is recorded in the epoch it happens in, not the rule's: by the
// revocation of the grant, and by the lost role.
func TestRestoreEndsCarryTheCurrentEpoch(t *testing.T) {
	t.Parallel()
	r := newRuleEnv(t)
	grant := r.grant("h-approver", auth.Warden)
	byGrant := r.rule("h-approver", nil)
	byRole := r.rule("h-all", nil)
	now := newEpoch(t, r.db)
	ended := func(rule, cause string) {
		t.Helper()
		if n := count(t, r.db, `SELECT count(*) FROM approval_rule_end WHERE rule = $1 AND cause = $2 AND epoch = $3`,
			rule, cause, now); n != 1 {
			t.Errorf("%d ends by %s in the current epoch", n, cause)
		}
	}
	decode[grantRevocationSeen](t, r.do(r.api, revokeGrantCall(r.human("h-recovery"), "k-restore-end-0123456", grant)),
		http.StatusCreated)
	ended(byGrant.ID, "author-grant-revoked")

	r.do(r.roleless(options{}), call{method: "GET", path: prefix + "/acts", token: r.human("h-all")})
	ended(byRole.ID, "author-role-lost")
}
