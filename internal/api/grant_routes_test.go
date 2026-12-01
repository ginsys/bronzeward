package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/id"
)

// The grant routes (persistence-api.md §10.6 "Routes").

// grantCall is POST /grants by tok under key.
func grantCall(tok, key, body string) call {
	return call{method: "POST", path: prefix + "/grants", token: tok, key: key, body: body}
}

// grantFor is a grant's body naming the configured issuer's subject sub; rest is the members after
// the subject.
func (e *env) grantFor(sub, rest string) string {
	return `{"subject":{"issuer":"` + e.iss.URL + `","subject":"` + sub + `"},` + rest + `}`
}

// §10.6 "Routes" and T5h: an admin writes a grant to a person who never signed in, the person holds
// the role at the next request, a repeat answers the stored grant, and each grant is its own.
func TestGrantWriting(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	admin := e.human("h-recovery")
	subjectRows := func(sub string) int {
		return count(t, e.db, `SELECT count(*) FROM principal WHERE iss = $1 AND sub = $2`, e.iss.URL, sub)
	}
	if subjectRows("h-publisher") != 0 {
		t.Fatal("the subject already has a row")
	}
	body := e.grantFor("h-publisher", `"role":"warden","installation":true,"reason":"stands in for a colleague"`)
	rec := e.do(e.api, grantCall(admin, "k-grant-write-012345", body))
	g := decode[grantSeen](t, rec, http.StatusCreated)
	subject, by := e.principalOf("h-publisher"), e.principalOf("h-recovery")
	if g.Principal != subject || g.Role != "warden" || !g.Installation || g.Clusters != nil ||
		g.Reason != "stands in for a colleague" || g.GrantedBy != by || g.GrantedRole == nil || *g.GrantedRole != "admin" ||
		g.Epoch != epoch(t, e.db) || g.At.IsZero() || g.State != "active" || g.End != nil ||
		rec.Header().Get("Location") != prefix+"/grants/"+g.ID {
		t.Fatalf("answered %+v, Location %q", g, rec.Header().Get("Location"))
	}
	if n := count(t, e.db, `SELECT count(*) FROM role_grant r JOIN act a ON a.id = r.act WHERE r.id = $1 AND r.subject = $2
			AND r.granted_by = $3 AND r.granted_role = 'admin' AND a.id = $4 AND a.action = 'grant.create' AND a.role = 'admin'
			AND a.via = 'api' AND a.principal = $3 AND a.subjects = $5`, g.ID, subject, by, g.Act, []string{g.ID, subject}); n != 1 {
		t.Fatal("no grant with its act")
	}
	if got := decode[grantSeen](t, e.get(e.api, admin, "/grants/"+g.ID), http.StatusOK); got.State != "active" || !got.At.Equal(g.At) {
		t.Fatalf("read back %+v", got)
	}
	if b, raw := e.identity(e.human("h-publisher")); !slices.Contains(b.Roles, auth.Warden) {
		t.Fatalf("the subject's roles: %s", raw)
	}

	replay := e.do(e.api, grantCall(admin, "k-grant-write-012345", body))
	if r := decode[grantSeen](t, replay, http.StatusCreated); r.ID != g.ID || replay.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("replay %+v", r)
	}
	// Two grants may hold the same subject, role and scope.
	if again := decode[grantSeen](t, e.do(e.api, grantCall(admin, "k-grant-twice-012345", body)), http.StatusCreated); again.ID == g.ID {
		t.Fatal("the second grant is the first")
	}
	// An admin may grant to themself: their one principal row is the actor's and the subject's.
	self := decode[grantSeen](t, e.do(e.api, grantCall(admin, "k-grant-self-0123456",
		e.grantFor("h-recovery", `"role":"admin","installation":true,"reason":"keeps it without the group"`))), http.StatusCreated)
	if self.Principal != by || self.GrantedBy != by {
		t.Fatalf("self grant %+v", self)
	}
	stale := grantCall(admin, "k-grant-stale-012345", body)
	stale.expected = id.New(id.Epoch)
	wantProblem(t, e.do(e.api, stale), http.StatusPreconditionFailed, "epoch-mismatch")
}

// §10.6 "Routes": what a grant's body and caller may not be. Nothing is written by any of them.
func TestGrantWritingRefusals(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	admin := e.human("h-recovery")
	cl := `"cl_aaaaaaaaaaaaaaaaaaaaaaaaaa"`
	ok := `"role":"viewer","installation":true,"reason":"reads"`
	good := e.grantFor("h-viewer", ok)
	n := 0
	send := func(token, body string) *httptest.ResponseRecorder {
		n++
		return e.do(e.api, grantCall(token, fmt.Sprintf("k-grant-refused-%04d", n), body))
	}
	for name, body := range map[string]string{
		"another issuer":         `{"subject":{"issuer":"https://elsewhere.invalid","subject":"h-viewer"},` + ok + `}`,
		"no subject":             `{` + ok + `}`,
		"an empty subject":       e.grantFor("", ok),
		"an unknown role":        e.grantFor("h-viewer", `"role":"owner","installation":true,"reason":"r"`),
		"no role":                e.grantFor("h-viewer", `"installation":true,"reason":"r"`),
		"no scope":               e.grantFor("h-viewer", `"role":"viewer","reason":"r"`),
		"installation false":     e.grantFor("h-viewer", `"role":"viewer","installation":false,"reason":"r"`),
		"both scopes":            e.grantFor("h-viewer", `"role":"viewer","installation":true,"clusters":[`+cl+`],"reason":"r"`),
		"clusters, not yet":      e.grantFor("h-viewer", `"role":"viewer","clusters":[`+cl+`],"reason":"r"`),
		"no cluster in clusters": e.grantFor("h-viewer", `"role":"viewer","clusters":[],"reason":"r"`),
		"admin of clusters":      e.grantFor("h-viewer", `"role":"admin","clusters":[`+cl+`],"reason":"r"`),
	} {
		if rec := send(admin, body); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		} else {
			wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed")
		}
	}
	for _, body := range []string{
		e.grantFor("h-viewer", `"role":"viewer","installation":true,"reason":"  "`),
		e.grantFor("h-viewer", `"role":"viewer","installation":true,"reason":"`+strings.Repeat("r", 1025)+`"`),
		e.grantFor("h-viewer", ok+`,"expiresAt":"2027-01-01T00:00:00Z"`),
		`{"subject":"h-viewer",` + ok + `}`,
	} {
		wantProblem(t, send(admin, body), http.StatusBadRequest, "invalid-request")
	}
	for _, who := range []string{"h-viewer", "h-publisher", "h-approver"} {
		wantProblem(t, send(e.human(who), good), http.StatusForbidden, "forbidden")
	}
	if doc := wantProblem(t, send(e.robot, good), http.StatusForbidden, "forbidden"); doc["humanOnly"] != true {
		t.Errorf("a service: %v", doc)
	}
	wantProblem(t, e.do(e.api, grantCall(admin, "", good)), http.StatusPreconditionRequired, "idempotency-key-required")

	// A subject that is revoked, or listed, is refused; a listed one gets no principal row.
	mustExec(t, e.db, `UPDATE principal SET revoked = true WHERE id = $1`, e.principalOf("h-importer"))
	cfg := e.cfg
	cfg.DeniedSubjects = []config.DeniedSubject{{Iss: e.iss.URL, Sub: "h-author"}}
	denied := newAPI(e.db, auth.NewVerifier(cfg, e.db, auth.Discover(cfg.OIDC)), cfg, deps{}, options{logf: e.logf})
	for _, c := range []struct {
		api *API
		sub string
	}{{e.api, "h-importer"}, {denied, "h-author"}} {
		rec := e.do(c.api, grantCall(admin, "k-grant-denied-"+c.sub, e.grantFor(c.sub, ok)))
		if doc := wantProblem(t, rec, http.StatusConflict, "conflict"); doc["rule"] != "subject-revoked" {
			t.Errorf("%s: %v", c.sub, doc)
		}
	}
	if count(t, e.db, `SELECT count(*) FROM principal WHERE sub = 'h-author'`) != 0 {
		t.Error("a listed subject got a principal row")
	}
	if grants, acts := count(t, e.db, `SELECT count(*) FROM role_grant`), count(t, e.db,
		`SELECT count(*) FROM act WHERE action = 'grant.create'`); grants != 0 || acts != 0 {
		t.Fatalf("refused requests wrote %d grants and %d acts", grants, acts)
	}
}

// The body's role is the role given to the subject and never the caller's: POST /grants is the one
// route that reads a member of that name (TestAuthorityMemberInjection). A caller below admin that
// asks for any role, for itself, is refused and holds what it held; an admin that asks for a lower
// role is checked and recorded as admin, and loses nothing.
func TestGrantBodyRoleIsNotTheCallers(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	roles := func(token string) []auth.Role {
		t.Helper()
		b, _ := e.identity(token)
		return b.Roles
	}
	n := 0
	ask := func(token, subject, role string) *httptest.ResponseRecorder {
		n++
		return e.do(e.api, grantCall(token, fmt.Sprintf("k-grant-bodyrole-%04d", n),
			e.grantFor(subject, `"role":"`+role+`","installation":true,"reason":"asks"`)))
	}
	for _, who := range []string{"h-viewer", "h-author", "h-publisher", "h-approver"} {
		token := e.human(who)
		held := roles(token)
		for _, role := range anyRole {
			wantProblem(t, ask(token, who, string(role)), http.StatusForbidden, "forbidden")
		}
		if now := roles(token); !slices.Equal(now, held) {
			t.Errorf("%s held %v and now holds %v", who, held, now)
		}
	}
	if grants, acts := count(t, e.db, `SELECT count(*) FROM role_grant`), count(t, e.db,
		`SELECT count(*) FROM act WHERE action = 'grant.create'`); grants != 0 || acts != 0 {
		t.Fatalf("refused requests wrote %d grants and %d acts", grants, acts)
	}

	admin := e.human("h-recovery")
	held := roles(admin)
	g := decode[grantSeen](t, ask(admin, "h-recovery", "viewer"), http.StatusCreated)
	if g.Role != "viewer" || g.GrantedRole == nil || *g.GrantedRole != "admin" ||
		count(t, e.db, `SELECT count(*) FROM act WHERE id = $1 AND role = 'admin'`, g.Act) != 1 {
		t.Fatalf("an admin asking for viewer: %+v", g)
	}
	if now := roles(admin); !slices.Equal(now, held) {
		t.Errorf("the admin held %v and now holds %v", held, now)
	}
}

// T5h: the subject's principal is checked under its lock, so a revocation of the subject committed
// while the grant waits refuses it.
func TestGrantWritingSubjectRevokedMeanwhile(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	admin, subject := e.human("h-recovery"), ""
	subject = e.principalOf("h-viewer")
	tx, err := e.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	mustExec(t, tx, `UPDATE principal SET revoked = true WHERE id = $1`, subject)
	answered := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		answered <- e.do(e.api, grantCall(admin, "k-grant-meanwhile-01",
			e.grantFor("h-viewer", `"role":"author","installation":true,"reason":"r"`)))
	}()
	waitForLockWaits(t, e.db, 1)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if doc := wantProblem(t, <-answered, http.StatusConflict, "conflict"); doc["rule"] != "subject-revoked" {
		t.Fatalf("%v", doc)
	}
	if n := count(t, e.db, `SELECT count(*) FROM role_grant`); n != 0 {
		t.Fatalf("%d grants", n)
	}
}

// grantSeen is a grant as a client reads it.
type grantSeen struct {
	ID           string    `json:"id"`
	Principal    string    `json:"principal"`
	Role         string    `json:"role"`
	Installation bool      `json:"installation"`
	Clusters     []string  `json:"clusters"`
	Reason       string    `json:"reason"`
	GrantedBy    string    `json:"grantedBy"`
	GrantedRole  *string   `json:"grantedRole"`
	Epoch        string    `json:"epoch"`
	At           time.Time `json:"at"`
	Act          string    `json:"act"`
	State        string    `json:"state"`
	End          *struct {
		RevokedBy string    `json:"revokedBy"`
		Role      string    `json:"role"`
		Reason    string    `json:"reason"`
		Act       string    `json:"act"`
		Epoch     string    `json:"epoch"`
		At        time.Time `json:"at"`
	} `json:"end"`
}

type grantPage struct {
	Items []grantSeen `json:"items"`
	Next  string      `json:"next"`
}

func (e *env) get(a *API, token, p string) *httptest.ResponseRecorder {
	return e.do(a, call{method: "GET", path: prefix + p, token: token})
}

// §10.6 "Records" and "Reading grants": a grant reads the first of revoked, subject-revoked,
// earlier-epoch and active that holds, the list takes the filters principal and state and is paged,
// and reading needs viewer installation-wide, a service's included.
func TestGrantReads(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	// Written in the epoch that newEpoch ends.
	oldRevoked, oldSubject := e.grant("h-viewer", auth.Author), e.grant("h-importer", auth.Author)
	old := e.grant("h-publisher", auth.Viewer)
	e.endGrant(oldRevoked)
	newEpoch(t, e.db)
	cl := id.New(id.Cluster)
	active := e.grant("h-viewer", auth.Warden, cl)
	listed := e.grant("h-author", auth.Admin)
	mustExec(t, e.db, `UPDATE principal SET revoked = true WHERE id = $1`, e.principalOf("h-importer"))
	cfg := e.cfg
	cfg.DeniedSubjects = []config.DeniedSubject{{Iss: e.iss.URL, Sub: "h-author"}}
	denied := newAPI(e.db, auth.NewVerifier(cfg, e.db, auth.Discover(cfg.OIDC)), cfg, deps{}, options{logf: e.logf})
	viewer := e.human("h-viewer")

	want := map[string]string{
		oldRevoked: "revoked", oldSubject: "subject-revoked", old: "earlier-epoch", active: "active", listed: "subject-revoked",
	}
	all := decode[grantPage](t, e.get(denied, viewer, "/grants"), http.StatusOK)
	got := map[string]string{}
	for _, g := range all.Items {
		got[g.ID] = g.State
	}
	if len(got) != len(want) {
		t.Fatalf("listed %v", got)
	}
	for g, state := range want {
		if got[g] != state {
			t.Errorf("%s reads %q; want %q", g, got[g], state)
		}
		one := decode[grantSeen](t, e.get(denied, viewer, "/grants/"+g), http.StatusOK)
		if one.State != state {
			t.Errorf("item %s reads %q; want %q", g, one.State, state)
		}
	}
	// Without the listing, h-author's grant is active again.
	if g := decode[grantSeen](t, e.get(e.api, viewer, "/grants/"+listed), http.StatusOK); g.State != "active" {
		t.Errorf("unlisted: %q", g.State)
	}

	scoped := decode[grantSeen](t, e.get(e.api, viewer, "/grants/"+active), http.StatusOK)
	if scoped.Principal != e.principalOf("h-viewer") || scoped.Role != "warden" || scoped.Installation ||
		!slices.Equal(scoped.Clusters, []string{cl}) || scoped.Reason != "synthetic" || scoped.GrantedBy != e.principalOf("h-recovery") ||
		scoped.GrantedRole == nil || *scoped.GrantedRole != "admin" || scoped.Epoch != epoch(t, e.db) || scoped.At.IsZero() ||
		id.MustHave(scoped.Act, id.Act) != nil || scoped.End != nil {
		t.Fatalf("grant %+v", scoped)
	}
	ended := decode[grantSeen](t, e.get(e.api, viewer, "/grants/"+oldRevoked), http.StatusOK)
	if ended.End == nil || ended.End.RevokedBy != e.principalOf("h-recovery") || ended.End.Role != "admin" ||
		ended.End.Reason != "synthetic" || ended.End.At.IsZero() || id.MustHave(ended.End.Act, id.Act) != nil ||
		!ended.Installation || ended.Clusters != nil {
		t.Fatalf("ended grant %+v with end %+v", ended, ended.End)
	}

	only := func(query string, ids ...string) {
		t.Helper()
		var seen []string
		for _, g := range decode[grantPage](t, e.get(e.api, viewer, "/grants?"+query), http.StatusOK).Items {
			seen = append(seen, g.ID)
		}
		slices.Sort(ids)
		if !slices.Equal(seen, ids) {
			t.Errorf("%s: listed %v; want %v", query, seen, ids)
		}
	}
	only("principal="+e.principalOf("h-viewer"), oldRevoked, active)
	only("state=earlier-epoch", old)
	only("state=revoked&principal="+e.principalOf("h-viewer"), oldRevoked)
	only("state=active", active, listed)

	// Pages are filled from the matching grants, in identifier order.
	first := decode[grantPage](t, e.get(e.api, viewer, "/grants?state=active&limit=1"), http.StatusOK)
	if len(first.Items) != 1 || first.Next == "" {
		t.Fatalf("first page %+v", first)
	}
	second := decode[grantPage](t, e.get(e.api, viewer, "/grants?state=active&limit=1&cursor="+first.Next), http.StatusOK)
	if len(second.Items) != 1 || second.Next != "" || second.Items[0].ID <= first.Items[0].ID {
		t.Fatalf("second page %+v", second)
	}

	for _, query := range []string{"state=ended", "principal=nobody", "principal=" + id.New(id.Machine), "cluster=" + cl} {
		wantProblem(t, e.get(e.api, viewer, "/grants?"+query), http.StatusBadRequest, "invalid-request")
	}
	for _, missing := range []string{id.New(id.Grant), "grt_nothing", id.New(id.Machine)} {
		wantProblem(t, e.get(e.api, viewer, "/grants/"+missing), http.StatusNotFound, "not-found")
	}
	roleless, err := e.iss.MintWithoutGroup("h-publisher", "bw-publishers", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	wantProblem(t, e.get(e.api, roleless, "/grants"), http.StatusForbidden, "forbidden")
}
