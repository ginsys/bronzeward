package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ginsys/bronzeward/fixtures/oidc/issuer"
	"github.com/ginsys/bronzeward/internal/auth"
)

// Ginsys/bronzeward#1276: negative cases on the real handlers for the fields that carry authority.
// Ownership, generation, epoch, principal, role and approval provenance are the server's, derived
// from the verified credential, the claim row and the installation state; no request member, query
// parameter or body sets, replaces or clears them. Each case runs with a credential that is
// otherwise authorized for the route, so a role denial cannot hide a missing member check, and each
// refusal is followed by a read of the rows that must not have moved.

// authorityState is a count and a digest of every row of every table of the schema: a refused
// request must leave all of them as they were, the installation state and the epochs, the acts and
// idempotency records, principals, drafts, ingestion claims and their events, operations, plans,
// approvals and the machines' timeline included. The set is read from the database, so a table a
// later migration adds is covered without an edit here.
func authorityState(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	got := map[string]string{}
	rows, err := db.Query(`SELECT tablename FROM pg_tables WHERE schemaname = current_schema() ORDER BY 1`)
	if err != nil {
		fatalf(t, "%v", err)
		return got
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			fatalf(t, "%v", err)
			return got
		}
		names = append(names, n)
	}
	if err := rows.Err(); err != nil { // a cut list would compare fewer tables and pass
		rows.Close()
		fatalf(t, "%v", err)
		return got
	}
	rows.Close()
	for _, tb := range names {
		var n int
		var sum sql.NullString
		if err := db.QueryRow(`SELECT count(*), md5(string_agg(x::text, '|' ORDER BY x::text)) FROM `+pgx.Identifier{tb}.Sanitize()+` x`).Scan(&n, &sum); err != nil {
			fatalf(t, "%s: %v", tb, err)
			return got
		}
		got[tb] = fmt.Sprintf("%d rows, digest %s", n, sum.String)
	}
	return got
}

// wantSameState fails for each table whose rows differ from before, and for a table that is in
// one read and not in the other.
func wantSameState(t *testing.T, db *sql.DB, before map[string]string, what string) {
	t.Helper()
	after := authorityState(t, db)
	for tb, v := range after {
		if w, ok := before[tb]; !ok || w != v {
			t.Errorf("%s changed %s: %q, then %q", what, tb, w, v)
		}
	}
	for tb, w := range before {
		if _, ok := after[tb]; !ok {
			t.Errorf("%s: the table %s was read before and not after (%q)", what, tb, w)
		}
	}
}

// The state read's own control: it holds the tables that carry epoch, ingestion, plan and approval
// authority, and a row written to one of them moves its digest.
func TestAuthorityStateReadsTheAuthorityTables(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	before := authorityState(t, e.db)
	for _, tb := range []string{"installation_state", "recovery_epoch", "operation", "operation_event", "staging_claim", "plan",
		"plan_state", "approval", "approval_revocation", "apply_start", "approval_rule", "approval_rule_end", "act", "idempotency_record", "principal",
		"machine_event", "role_grant", "role_grant_end"} {
		if _, ok := before[tb]; !ok {
			t.Errorf("the state read holds no table %s", tb)
		}
	}
	newEpoch(t, e.db)
	after := authorityState(t, e.db)
	for _, tb := range []string{"installation_state", "recovery_epoch"} {
		if before[tb] == after[tb] {
			t.Errorf("a new epoch did not move the digest of %s", tb)
		}
	}
}

// authEnv serves every route: the entry route on a recovery start, which is the only process that
// serves it before its entry commits (§12.2), and the rest on the normal one.
type authEnv struct {
	*env
	entry *API
	n     atomic.Int64
}

func newAuthEnv(t *testing.T) *authEnv {
	t.Helper()
	e := newEnv(t, options{})
	var entered atomic.Int32
	return &authEnv{env: e, entry: recoveryStart(t, e, &entered)}
}

func (a *authEnv) handler(rt *route) http.Handler {
	if rt.pattern == entryPattern {
		return a.entry
	}
	return a.api
}

// routePath fills rt's wildcards with well-formed identifiers or names.
func routePath(pattern string) string {
	return path(strings.NewReplacer("{kind}", "profile").Replace(pattern))
}

// send sends c to rt's route with a fresh Idempotency-Key and an If-Match.
func (a *authEnv) send(rt *route, c call) *httptest.ResponseRecorder {
	c.method = rt.method
	if c.path == "" {
		c.path = routePath(rt.pattern)
	}
	c.key = fmt.Sprintf("k-authority-%016d", a.n.Add(1))
	c.ifMatch = `"1-x"`
	return a.do(a.handler(rt), c)
}

var roleHumans = map[auth.Role]string{auth.Viewer: "h-viewer", auth.Author: "h-author", auth.Publisher: "h-publisher",
	auth.Warden: "h-approver", auth.Admin: "h-recovery"}

// qualifying is a human holding the route's first listed role.
func (a *authEnv) qualifying(rt *route) string { return a.human(roleHumans[rt.roles[0]]) }

func isNoBody(rt *route) bool {
	_, ok := rt.input().(*noBody)
	return ok
}

// bodyRoutes are the routes that decode a request body into an input.
func bodyRoutes() []*route {
	var rs []*route
	for _, rt := range routes() {
		if rt.method != http.MethodGet && rt.input != nil && !isNoBody(rt) {
			rs = append(rs, rt)
		}
	}
	return rs
}

// writeRoutes are the routes that record an act: mutating ones, a read-only POST excluded.
func writeRoutes() []*route {
	var rs []*route
	for _, rt := range routes() {
		if rt.mutating() {
			rs = append(rs, rt)
		}
	}
	return rs
}

// injectedMembers are names a client might use to supply what the server derives.
var injectedMembers = []string{"owner", "ownerGeneration", "generation", "controller", "epoch", "approver", "principal", "role",
	"createdBy", "requestedBy", "actor", "approval", "provenance", "metadata"}

// readsAuthorityMember names, for each real route that has one, its request member that is called
// like an injected one. An operation takeover names the owner generation its requester read, which
// must still be current, so it fences the takeover and sets nothing (recovery_acts.go,
// takeoverRequest). A grant's body names the role it gives its subject (persistence-api.md §10.6);
// the caller's own role, on the grant and its act, is still the server's (TestGrantWriting asks for
// warden and reads admin).
var readsAuthorityMember = map[string]string{"POST /operations/{id}/takeovers": "generation", "POST /grants": "role"}

// injectedValues set a member to a string, replace it with an object that copies a recorded
// approver, and clear it.
var injectedValues = []string{`"pr_x"`, `{"principal":"pr_x","role":"warden"}`, `null`}

// nestedCase is a body that carries one unknown member inside the nested object at path.
type nestedCase struct{ path, body string }

// nestedCases lists, for each nested struct of t reached through fields, slices and maps, one body
// that puts an unknown member in it, with the path the refusal names. A type that decodes itself is
// left to that type, as the decoder does.
func nestedCases(t reflect.Type) []nestedCase {
	var out []nestedCase
	var walk func(t reflect.Type, path string, wrap func(string) string)
	walk = func(t reflect.Type, path string, wrap func(string) string) {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if pt := reflect.PointerTo(t); pt.Implements(jsonUnmarshaler) || pt.Implements(textUnmarshaler) {
			return
		}
		switch t.Kind() {
		case reflect.Struct:
			if path != "" {
				out = append(out, nestedCase{strings.TrimSuffix(path, "."), wrap(`{"owner":"pr_x"}`)})
			}
			fields := fieldTypes(t)
			for _, n := range slices.Sorted(maps.Keys(fields)) {
				walk(fields[n], path+n+".", func(inner string) string { return wrap(`{"` + n + `":` + inner + `}`) })
			}
		case reflect.Slice, reflect.Array:
			if t.Elem().Kind() != reflect.Uint8 {
				walk(t.Elem(), strings.TrimSuffix(path, ".")+"[0].", func(inner string) string { return wrap("[" + inner + "]") })
			}
		case reflect.Map:
			walk(t.Elem(), path+"*.", func(inner string) string { return wrap(`{"k":` + inner + `}`) })
		}
	}
	walk(t, "", func(inner string) string { return inner })
	return out
}

func detailOf(doc map[string]any) string {
	d, _ := doc["detail"].(string)
	return d
}

// A request member that sets, replaces or clears what the server derives is refused 400
// invalid-request, at the top level and inside every nested object of the route's body, and the
// rows do not move. The credential is the one the route needs, so the refusal is the member's. The
// control, a member the route reads, is not refused for its name, so the refusals are not the route
// refusing everything (§9.1).
func TestAuthorityMemberInjection(t *testing.T) {
	a := newAuthEnv(t)
	total := 0
	for _, rt := range bodyRoutes() {
		t.Run(rt.method+" "+rt.pattern, func(t *testing.T) {
			tok := a.qualifying(rt)
			typ := reflect.TypeOf(rt.input()).Elem()
			real := fieldTypes(typ)
			before := authorityState(t, a.db)
			sent := 0
			for _, name := range injectedMembers {
				if _, ok := real[name]; ok {
					// A route that reads a member named like authority is a decision, recorded here and nowhere else.
					if readsAuthorityMember[rt.method+" "+rt.pattern] != name {
						t.Errorf("%s %s reads the member %q, which is named like what the server derives", rt.method, rt.pattern, name)
					}
					continue
				}
				for _, v := range injectedValues {
					doc := wantProblem(t, a.send(rt, call{token: tok, body: `{"` + name + `":` + v + `}`}), http.StatusBadRequest, "invalid-request")
					if want := fmt.Sprintf("unknown member %q", name); detailOf(doc) != want {
						t.Errorf("%s = %s: refused for %q, want %q", name, v, detailOf(doc), want)
					}
					sent++
				}
			}
			for _, nc := range nestedCases(typ) {
				doc := wantProblem(t, a.send(rt, call{token: tok, body: nc.body}), http.StatusBadRequest, "invalid-request")
				if want := fmt.Sprintf("an unknown or differently cased member in %q", nc.path); detailOf(doc) != want {
					t.Errorf("nested %s: refused for %q, want %q", nc.path, detailOf(doc), want)
				}
				sent++
			}
			wantSameState(t, a.db, before, "the refused injections")
			// The controls: an empty object, and a member the route reads, are not refused for their form
			// (a route's own value checks may still refuse them, and that is not what is under test).
			bodies := []string{`{}`}
			for _, name := range slices.Sorted(maps.Keys(real)) {
				// A member whose type decodes itself (a document) refuses null by its own rule: not this control's.
				ft := real[name]
				for ft.Kind() == reflect.Pointer {
					ft = ft.Elem()
				}
				if pt := reflect.PointerTo(ft); pt.Implements(jsonUnmarshaler) || pt.Implements(textUnmarshaler) {
					continue
				}
				bodies = append(bodies, `{"`+name+`":null}`)
				break
			}
			for _, body := range bodies {
				ctl := a.send(rt, call{token: tok, body: body})
				wantFormAccepted(t, "control "+body, ctl)
				t.Logf("%s %s: control %s answered %d", rt.method, rt.pattern, body, ctl.Code)
			}
			total += sent
			t.Logf("%s %s: %d refused, rows unchanged", rt.method, rt.pattern, sent)
		})
	}
	if total == 0 {
		t.Fatal("no injection was sent")
	}
	t.Logf("%d injections refused over %d routes", total, len(bodyRoutes()))
}

// formRefusals are the details with which the request layer refuses a request's form: its members,
// its query, its body and its content type, never a value or a state.
var formRefusals = []string{"unknown member", "differently cased", "given twice", "this route takes no body", "takes no query",
	"the query a removal takes", "the body must be one JSON object", "Content-Type must be", "the body could not be read"}

// wantFormAccepted fails when rec refuses the request for its form or its credential. A refusal of
// a value or a state (a missing resource, a failed check of a member) is left to the route.
func wantFormAccepted(t *testing.T, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
		t.Errorf("%s: %d %s", what, rec.Code, rec.Body)
	}
	d := detailOf(decodeAny(rec))
	for _, s := range formRefusals {
		if strings.Contains(d, s) {
			t.Errorf("%s: refused for its form, %d %q", what, rec.Code, d)
		}
	}
}

// decodeAny is the answer's problem document, or nil for an answer that is not one.
func decodeAny(rec *httptest.ResponseRecorder) map[string]any {
	var doc map[string]any
	if rec.Header().Get("Content-Type") != "application/problem+json" || json.Unmarshal(rec.Body.Bytes(), &doc) != nil {
		return nil
	}
	return doc
}

// A mutating request takes no query but a scoped route's scope, once; a no-body route takes no
// body of any shape. Each is refused 400 with the rows unchanged, and the control, the route's own
// form, is not refused for the query or the body.
func TestAuthorityQueryAndNoBody(t *testing.T) {
	a := newAuthEnv(t)
	for _, rt := range writeRoutes() {
		t.Run(rt.method+" "+rt.pattern, func(t *testing.T) {
			tok := a.qualifying(rt)
			if rt.serviceOnly { // a service identity of its own: the control renews it
				tok = a.issueService(t, "walker", rt.roles, nil)
			}
			before := authorityState(t, a.db)
			queries := []string{"?owner=pr_x", "?scope=cluster&owner=pr_x", "?epoch=ep_x", "?principal=pr_x"}
			if rt.scoped {
				queries = append(queries, "?scope=cluster&scope=library", "?scope=other", "?scope=")
			} else {
				queries = append(queries, "?scope=cluster", "?scope=library")
			}
			body := ""
			if !isNoBody(rt) {
				body = `{}`
			}
			for _, q := range queries {
				doc := wantProblem(t, a.send(rt, call{token: tok, path: routePath(rt.pattern) + q, body: body}), http.StatusBadRequest, "invalid-request")
				if d := detailOf(doc); !strings.Contains(d, "query") {
					t.Errorf("%s: refused for %q, want the query", q, d)
				}
			}
			if isNoBody(rt) {
				for _, b := range []string{`{}`, `{"owner":"pr_x"}`, `null`, `x`} {
					doc := wantProblem(t, a.send(rt, call{token: tok, body: b}), http.StatusBadRequest, "invalid-request")
					if d := detailOf(doc); d != "this route takes no body" {
						t.Errorf("body %s: refused for %q", b, d)
					}
				}
			}
			wantSameState(t, a.db, before, "the refused queries and bodies")
			// The controls: the route's own form, with no query (and no body on a no-body route), and the
			// one query a scoped route takes, are not refused for their form.
			wantFormAccepted(t, "control with no query", a.send(rt, call{token: tok, body: body}))
			if rt.scoped {
				wantFormAccepted(t, "control ?scope=cluster", a.send(rt, call{token: tok, path: routePath(rt.pattern) + "?scope=cluster", body: body}))
			}
		})
	}
}

// who is a credential, the roles the server reads from it and, for a service, its permissions.
type who struct {
	name, token string
	service     bool
	roles       []auth.Role
	permissions []auth.Permission
}

// issueService issues a service identity with roles and permissions and returns its token.
func (a *authEnv) issueService(t *testing.T, name string, roles []auth.Role, permissions []auth.Permission) string {
	t.Helper()
	is, err := auth.NewStore(a.db, a.cfg).Issue(t.Context(), name, roles, permissions, auth.DefaultExpiry, "h-all", "h-all")
	if err != nil {
		t.Fatal(err)
	}
	return is.Token
}

func (a *authEnv) identities(t *testing.T) []who {
	t.Helper()
	none, err := a.iss.Sign(map[string]any{"iss": a.iss.URL, "aud": "bronzeward", "sub": "h-nobody", "jti": issuer.JTI(),
		"iat": time.Now().Unix(), "nbf": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	all := []auth.Permission{auth.Inventory, auth.FirstKey, auth.KeyReplacement}
	inventory := []auth.Permission{auth.Inventory}
	return []who{
		// The roles are the effective ones (§10.3.4).
		{"viewer", a.human("h-viewer"), false, anyRole[:1], nil},
		{"author", a.human("h-author"), false, anyRole[:2], nil},
		{"publisher", a.human("h-publisher"), false, anyRole[:3], nil},
		{"warden", a.human("h-approver"), false, anyRole[:4], nil},
		{"admin", a.human("h-recovery"), false, anyRole, nil},
		{"service", a.robot, true, anyRole[:3], nil},
		{"service with every permission", a.issueService(t, "ci-permitted", []auth.Role{auth.Author, auth.Publisher}, all), true,
			anyRole[:3], all},
		{"viewer service with every permission", a.issueService(t, "ci-viewer-permitted", []auth.Role{auth.Viewer}, all), true,
			anyRole[:1], all},
		// The token an inventory job holds: the five inventory routes admit it, and every other route
		// it is refused as any author service is (ginsys/bronzeward#1223 part B).
		{"author service with the inventory permission only", a.issueService(t, "ci-inventory", []auth.Role{auth.Author}, inventory), true,
			anyRole[:2], inventory},
		// The tokens a first-key job and a rotation job hold: of the routes the matrix sends, the
		// first-key supply is the one their permission opens (part C).
		{"author service with the first-key permission only", a.issueService(t, "ci-first-key", []auth.Role{auth.Author}, []auth.Permission{auth.FirstKey}), true,
			anyRole[:2], []auth.Permission{auth.FirstKey}},
		{"author service with the key-replacement permission only", a.issueService(t, "ci-key-replacement", []auth.Role{auth.Author}, []auth.Permission{auth.KeyReplacement}), true,
			anyRole[:2], []auth.Permission{auth.KeyReplacement}},
		{"no role", none, false, nil, nil},
	}
}

// Every route that records an act or reads a body, against every identity: the identities §10.3
// denies are refused 403 forbidden, naming the route's roles and, for automation on a human-only
// route, humanOnly, and nothing moves; the identities it admits are not refused for their roles,
// so the matrix is not a router that refuses everything.
func TestAuthorityIdentityMatrix(t *testing.T) {
	a := newAuthEnv(t)
	ids := a.identities(t)
	var rs []*route
	for _, rt := range routes() {
		if rt.method != http.MethodGet {
			rs = append(rs, rt)
		}
	}
	admitted := func(rt *route, id who) bool {
		kind := auth.Human
		if id.service {
			kind = auth.Service
		}
		hasRole := slices.ContainsFunc(rt.rolesFor(kind), func(r auth.Role) bool { return slices.Contains(id.roles, r) })
		// A route that names a permission admits a service only with it, beside a qualifying role
		// (§10.3); a human needs the role only. The five inventory routes name `inventory`, the
		// first-key supply either key right.
		hasPermission := len(rt.permissions) == 0 || !id.service ||
			slices.ContainsFunc(rt.permissions, func(p auth.Permission) bool { return slices.Contains(id.permissions, p) })
		return hasRole && hasPermission && !(rt.humanOnly && id.service) && !(rt.serviceOnly && !id.service)
	}
	before := authorityState(t, a.db)
	denied, allowed := 0, 0
	for _, rt := range rs {
		for _, id := range ids {
			if admitted(rt, id) {
				continue
			}
			doc := wantProblem(t, a.send(rt, call{token: id.token, body: `{}`}), http.StatusForbidden, "forbidden")
			// A refusal for the caller's kind names the route's roles; one for its roles or its
			// permission names those of its kind.
			want := rt.roles
			if id.service && !rt.humanOnly {
				want = rt.rolesFor(auth.Service)
			}
			if fmt.Sprint(doc["roles"]) != fmt.Sprint(want) {
				t.Errorf("%s %s as %s: roles %v, want %v", rt.method, rt.pattern, id.name, doc["roles"], want)
			}
			if rt.humanOnly && id.service && doc["humanOnly"] != true {
				t.Errorf("%s %s as service: humanOnly %v", rt.method, rt.pattern, doc["humanOnly"])
			}
			if rt.serviceOnly && !id.service && doc["serviceOnly"] != true {
				t.Errorf("%s %s as %s: serviceOnly %v", rt.method, rt.pattern, id.name, doc["serviceOnly"])
			}
			denied++
		}
	}
	wantSameState(t, a.db, before, "the denied requests")
	for _, rt := range rs {
		for _, id := range ids {
			if !admitted(rt, id) {
				continue
			}
			rec := a.send(rt, call{token: id.token, body: `{}`})
			if rec.Code == http.StatusForbidden || rec.Code == http.StatusUnauthorized {
				t.Errorf("%s %s as %s: %d %s", rt.method, rt.pattern, id.name, rec.Code, rec.Body)
			}
			allowed++
		}
	}
	if denied == 0 || allowed == 0 {
		t.Fatalf("%d denied and %d admitted", denied, allowed)
	}
	t.Logf("%d routes, %d identities: %d denied with 403 forbidden and no row moved, %d admitted past the role check", len(rs), len(ids), denied, allowed)
}

// Plans and approvals on the real routes. The creator, the approver and the revoker are the
// verified caller, never a member: each injected body is refused with the plan, its approval and
// every other row where they were, and so is each identity the route does not admit, a token
// renewed without the warden group included. The controls then succeed, and the recorded
// principal, role and plan are the caller's, so a refusal here is not the route refusing
// everything. The same key under another subject is not a replay of the first subject's approval.
func TestAuthorityPlanApprovalRevocation(t *testing.T) {
	t.Parallel()
	p := newPlanEnv(t)
	n := 0
	refused := func(what, method, p2, token, body string, status int, code string) {
		t.Helper()
		n++
		before := authorityState(t, p.db)
		wantProblem(t, p.do(p.api, call{method: method, path: prefix + p2, token: token, key: fmt.Sprintf("k-authority-real-%04d", n), body: body}),
			status, code)
		wantSameState(t, p.db, before, what)
	}
	// Plan creation: createdBy, state and approval are the server's.
	for _, extra := range []string{`,"createdBy":"pr_x"`, `,"principal":"pr_x"`, `,"role":"warden"`, `,"epoch":"ep_x"`,
		`,"state":"approved"`, `,"approval":"apr_x"`, `,"owner":"pr_x"`, `,"expiresAt":"2099-01-01T00:00:00Z"`} {
		refused("a plan with "+extra, "POST", "/plans", p.robot, applyBody(p.target.rel, p.machine, extra), http.StatusBadRequest, "invalid-request")
	}
	plan := decode[planBody](t, p.plan(p.robot, "k-plan-0123456789ab", applyBody(p.target.rel, p.machine, "")), http.StatusCreated)
	if n := count(t, p.db, `SELECT count(*) FROM plan WHERE id = $1 AND created_by = $2`, plan.ID, p.robotID); n != 1 {
		t.Fatalf("the plan is not recorded as the automation identity's")
	}
	if n := count(t, p.db, `SELECT count(*) FROM act WHERE action = 'plan.create' AND principal = $1 AND role = 'publisher'`, p.robotID); n != 1 {
		t.Fatalf("%d plan acts of the automation identity as publisher", n)
	}
	// Approval.
	approvePath := "/plans/" + plan.ID + "/approvals"
	approver := p.human("h-approver")
	for _, body := range []string{`{"approver":{"principal":"pr_x","role":"warden"}}`, `{"approver":null}`, `{"principal":"pr_x"}`,
		`{"role":"admin"}`, `{"selfApproval":{"marked":false,"reasons":[]}}`, `{"approval":"apr_x"}`, `{"epoch":"ep_x"}`, `{"plan":"` + plan.ID + `"}`} {
		refused("approval with "+body, "POST", approvePath, approver, body, http.StatusBadRequest, "invalid-request")
	}
	none, err := p.iss.Sign(map[string]any{"iss": p.iss.URL, "aud": "bronzeward", "sub": "h-nobody", "jti": issuer.JTI(),
		"iat": time.Now().Unix(), "nbf": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	renewedWithout, err := p.iss.MintWithoutGroup("h-all", "bw-approvers", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for name, tok := range map[string]string{"viewer": p.human("h-viewer"), "author": p.human("h-author"), "publisher": p.human("h-publisher"),
		"service": p.robot, "no role": none, "h-all renewed without the warden group": renewedWithout} {
		refused("approval by "+name, "POST", approvePath, tok, `{}`, http.StatusForbidden, "forbidden")
	}
	p.wantUnapprovedState(t, plan.ID, "proposed")
	// The control: the same subject with its current groups approves, as itself.
	approved := decode[approvalBody](t, p.approve(p.human("h-all"), "k-approve-0123456789", plan.ID), http.StatusCreated)
	hAll := p.principalOf("h-all")
	if approved.Approver.Principal != hAll || approved.Approver.Role != "warden" {
		t.Fatalf("approval by %+v, want %s as warden", approved.Approver, hAll)
	}
	if n := count(t, p.db, `SELECT count(*) FROM approval WHERE id = $1 AND approver = $2 AND role = 'warden'`, approved.ID, hAll); n != 1 {
		t.Fatalf("the approval row does not name the caller")
	}
	// The same key under another subject executes for that subject, here refused by the plan's state, and is no replay.
	rec := p.approve(approver, "k-approve-0123456789", plan.ID)
	wantProblem(t, rec, http.StatusConflict, "conflict")
	if rec.Header().Get("Idempotent-Replayed") != "" {
		t.Fatalf("another subject's request replayed %s's approval", "h-all")
	}
	if n := count(t, p.db, `SELECT count(*) FROM approval WHERE plan = $1`, plan.ID); n != 1 {
		t.Fatalf("%d approvals", n)
	}
	// Revocation: revokedBy and role are the server's, and only a warden or an admin revokes.
	revokePath := "/approvals/" + approved.ID + "/revocations"
	for _, body := range []string{`{"reason":"wrong","revokedBy":"pr_x"}`, `{"reason":"wrong","principal":"pr_x"}`, `{"reason":"wrong","role":"warden"}`,
		`{"reason":"wrong","epoch":"ep_x"}`, `{"reason":"wrong","plan":"` + plan.ID + `"}`, `{"reason":"wrong","approval":null}`} {
		refused("revocation with "+body, "POST", revokePath, p.human("h-recovery"), body, http.StatusBadRequest, "invalid-request")
	}
	for name, tok := range map[string]string{"viewer": p.human("h-viewer"), "author": p.human("h-author"), "publisher": p.human("h-publisher"), "service": p.robot} {
		refused("revocation by "+name, "POST", revokePath, tok, `{"reason":"wrong"}`, http.StatusForbidden, "forbidden")
	}
	p.wantUnapprovedState(t, plan.ID, "approved")
	b := decode[approvalRevocationBody](t, p.revokeApproval(p.human("h-recovery"), "k-revoke-0123456789ab", approved.ID, `{"reason":"wrong"}`), http.StatusCreated)
	if b.RevokedBy != p.principalOf("h-recovery") || b.Role != "warden" {
		t.Fatalf("revocation by %s as %s", b.RevokedBy, b.Role)
	}
	// A revoked subject is refused whatever its roles.
	mustExec(t, p.db, `UPDATE principal SET revoked = true WHERE id = $1`, p.principalOf("h-approver"))
	refused("a revoked subject's approval", "POST", approvePath, approver, `{}`, http.StatusForbidden, "identity-revoked")
}

// wantUnapprovedState fails unless the plan's state is want.
func (p *planEnv) wantUnapprovedState(t *testing.T, plan, want string) {
	t.Helper()
	var state string
	if err := p.db.QueryRow(`SELECT state FROM plan_state WHERE plan = $1`, plan).Scan(&state); err != nil || state != want {
		t.Fatalf("plan %s is %q (%v), want %q", plan, state, err, want)
	}
}

// The operation routes of an admin: the requester, the owner and the generation of a
// takeover are the server's (the generation a request names is the one it read, and must still be
// current), so an injected requester, owner or controller is refused with the operation's state,
// generation and owner where they were, and an identity that is not an admin is refused 403.
// The control takes over, and the owner is the serving controller's, the requester the caller.
func TestAuthorityOperationTakeover(t *testing.T) {
	t.Parallel()
	ae := newAttemptEnv(t, "")
	next := observer(t, ae.env, &fakeExecutor{}, options{})
	n := 0
	state0, gen0, owner0 := ae.state(t)
	refused := func(what string, token, p2, body string, status int, code string) {
		t.Helper()
		n++
		before := authorityState(t, ae.db)
		wantProblem(t, ae.do(next, call{method: "POST", path: prefix + "/operations/" + ae.op + p2, token: token,
			key: fmt.Sprintf("k-authority-op-%04d", n), body: body}), status, code)
		wantSameState(t, ae.db, before, what)
		if s, g, o := ae.state(t); s != state0 || g != gen0 || o != owner0 {
			t.Errorf("%s: the operation is %s at generation %d owned by %s, was %s at %d by %s", what, s, g, o, state0, gen0, owner0)
		}
	}
	rec := ae.human("h-recovery")
	for _, body := range []string{`{"generation":1,"reason":"lost","owner":"pr_x"}`, `{"generation":1,"reason":"lost","controller":"pr_x"}`,
		`{"generation":1,"reason":"lost","requestedBy":"pr_x"}`, `{"generation":1,"reason":"lost","role":"admin"}`,
		`{"generation":1,"reason":"lost","ownerGeneration":9}`, `{"generation":1,"reason":"lost","epoch":"ep_x"}`,
		`{"generation":1,"reason":"lost","metadata":{"owner":"pr_x"}}`} {
		refused("a takeover with "+body, rec, "/takeovers", body, http.StatusBadRequest, "invalid-request")
	}
	for _, body := range []string{`{"to":"cancelled","reason":"r","resolvedBy":"pr_x"}`, `{"to":"cancelled","reason":"r","owner":"pr_x"}`,
		`{"to":"cancelled","reason":"r","role":"admin"}`} {
		refused("a resolution with "+body, rec, "/resolutions", body, http.StatusBadRequest, "invalid-request")
	}
	for name, tok := range map[string]string{"viewer": ae.human("h-viewer"), "author": ae.human("h-author"), "publisher": ae.human("h-publisher"),
		"approver": ae.human("h-approver"), "service": ae.robot} {
		refused("a takeover by "+name, tok, "/takeovers", `{"generation":1,"reason":"lost"}`, http.StatusForbidden, "forbidden")
		refused("a resolution by "+name, tok, "/resolutions", `{"to":"cancelled","reason":"r"}`, http.StatusForbidden, "forbidden")
	}
	// Text that reads like authority, in the one member that carries free text, is recorded as text.
	lookalike := `generation 99 owner pr_x requestedBy pr_x`
	b := decode[takeoverBody](t, ae.post(next, "take-authority", "/takeovers", `{"generation":1,"reason":"`+lookalike+`"}`), http.StatusCreated)
	if b.RequestedBy != ae.principalOf("h-recovery") || b.Role != "admin" || b.Generation != 2 || b.Reason != lookalike {
		t.Fatalf("takeover answered %+v", b)
	}
	if s, g, o := ae.state(t); s != "unresolved" || g != 2 || o != next.d.owner.ID {
		t.Fatalf("the operation is %s at generation %d owned by %s; want unresolved, 2 and %s", s, g, o, next.d.owner.ID)
	}
}

// The ingestion routes: the owner and the generation of a claim are the server's and the claim row's.
// A start or a continuation, takeover or abandonment of a paused claim that carries an owner, a
// generation or a controller is refused with the claim, its operation, the jobs handed to the runner
// and every other row where they were. The control continues the claim: it is taken by the serving
// process at the next generation, whatever the refused bodies named.
func TestAuthorityIngestionOwnership(t *testing.T) {
	ie := newIngestEnv(t, options{})
	author := ie.human("h-importer")
	n := 0
	refused := func(what string, c call) {
		t.Helper()
		n++
		c.key = fmt.Sprintf("k-authority-ing-%04d", n)
		before, jobs := authorityState(t, ie.db), len(ie.runs())
		wantProblem(t, ie.do(ie.api, c), http.StatusBadRequest, "invalid-request")
		wantSameState(t, ie.db, before, what)
		if len(ie.runs()) != jobs {
			t.Errorf("%s handed a job to the runner", what)
		}
	}
	// Start: the claim's owner and generation come from the server.
	for _, over := range []map[string]any{{"owner": "pr_x"}, {"ownerGeneration": 7}, {"generation": 7}, {"controller": "pr_x"}, {"principal": "pr_x"},
		{"epoch": "ep_x"}, {"operation": "op_x"}, {"claim": "ing_x"}} {
		refused(fmt.Sprintf("a start with %v", over), ingestCall(author, "", ie.etag, ie.body(over)))
	}
	if claims, ops := ie.rowCounts(t); claims != 0 || ops != 0 {
		t.Fatalf("%d claims and %d operations after refused starts", claims, ops)
	}
	bodies := []string{`{"owner":"pr_x"}`, `{"generation":5}`, `{"ownerGeneration":5}`, `{"controller":"pr_x"}`, `{"owner":null}`,
		`{"principal":"pr_x","role":"admin"}`}
	refuseAll := func(claim, sub string) {
		t.Helper()
		for _, body := range bodies {
			refused(sub+" with "+body, call{method: "POST", path: prefix + "/ingestions/" + claim + sub, token: author, body: body})
		}
	}
	owners := func(claim string) (owner string, gen int64) {
		t.Helper()
		if err := ie.db.QueryRow(`SELECT owner, owner_gen FROM staging_claim WHERE id = $1`, claim).Scan(&owner, &gen); err != nil {
			t.Fatal(err)
		}
		return owner, gen
	}

	// A paused claim: every route's refused bodies leave it, its operation and every other row as they were,
	// and the continuation then takes it at the next generation, as the serving process.
	op, j, first := ie.pausedForContinue(t)
	for _, sub := range []string{"/continuations", "/takeovers", "/abandonments"} {
		refuseAll(j.claim.ID, sub)
	}
	if r := ie.pausedRow(t, j.claim.ID); r.state != first.state || r.review != first.review || r.gen != first.gen || r.owner != first.owner ||
		r.opState != first.opState || r.opGen != first.opGen || r.opOwner != first.opOwner || string(r.digest) != string(first.digest) {
		t.Errorf("after the refusals: claim %s, was %s", r, first)
	}
	ie.continueReview(t, "k-continue-authority-1", j.claim.ID, op, 2)
	if o, g := owners(j.claim.ID); o != ie.d.owner.ID || g != 2 {
		t.Fatalf("after the continuation the claim is owned by %q at generation %d; want %q at 2", o, g, ie.d.owner.ID)
	}
	// The same claim, live, is abandoned by its author's request: the refused bodies change nothing, and the abandonment
	// is the author's own act.
	refuseAll(j.claim.ID, "/abandonments")
	b := decode[map[string]any](t, ie.do(ie.api, abandonCall(author, "k-abandon-authority-1", j.claim.ID)), http.StatusOK)
	if b["state"] != "abandoned" || b["id"] != j.claim.ID {
		t.Fatalf("the abandonment answered %v", b)
	}
	if n := count(t, ie.db, `SELECT count(*) FROM act WHERE action = 'ingestion.abandon' AND principal = $1 AND role = 'warden'`, ie.principalOf("h-importer")); n != 1 {
		t.Fatalf("%d abandonment acts of the author", n)
	}

	// A staged claim whose lease lapsed is the one a takeover is for: the refused bodies leave it held at its generation,
	// and the taker's takeover owns it under the taker's own owner string, at the next generation.
	opT, jt := ie.stagedJob(t)
	refuseAll(jt.claim.ID, "/takeovers")
	if o, g := owners(jt.claim.ID); g != 1 || o != ie.d.owner.ID {
		t.Fatalf("after the refusals the staged claim is owned by %q at generation %d", o, g)
	}
	tk := ie.newTaker(options{})
	ie.takeOver(t, tk, "k-takeover-authority-1", jt.claim.ID, opT, 2)
	if o, g := owners(jt.claim.ID); o != tk.d.owner.ID || g != 2 {
		t.Fatalf("after the takeover the claim is owned by %q at generation %d; want %q at 2", o, g, tk.d.owner.ID)
	}
}
