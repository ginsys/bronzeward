package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/id"
)

// Ginsys/bronzeward#1224: an automation renews its own token (persistence-api.md §10.3.1, choice
// §17.54). Every case runs on the real route, handler and database; a refused renewal leaves the
// caller's token, every token row, the acts and the idempotency records where they were.

const renewalPath = prefix + "/identity/token-renewals"

var bearerShape = regexp.MustCompile(`^bwt_tok_[a-z2-7]{26}\.[A-Za-z0-9_-]{43}$`)

// renewalBody is the 201 body.
type renewalBody struct {
	Identity    string    `json:"identity"`
	TokenID     string    `json:"tokenId"`
	Token       string    `json:"token"`
	Roles       []string  `json:"roles"`
	Permissions []string  `json:"permissions"`
	ExpiresAt   time.Time `json:"expiresAt"`
	Replaces    string    `json:"replaces"`
	Act         string    `json:"act"`
	Epoch       string    `json:"epoch"`
}

func renewCall(tok, key string) call {
	return call{method: http.MethodPost, path: renewalPath, token: tok, key: key}
}

// issueService issues a service identity with a token of the given grant and lifetime.
func (e *env) issueService(name string, roles []auth.Role, permissions []auth.Permission, expiry time.Duration) auth.Issued {
	e.t.Helper()
	is, err := auth.NewStore(e.db, e.cfg).Issue(e.t.Context(), name, roles, permissions, expiry, "h-all", "h-all")
	if err != nil {
		e.t.Fatal(err)
	}
	return is
}

// afterAuthn runs after the real verifier accepted a credential and before the route runs: a test's
// moment between a request's authentication and its commit.
type afterAuthn struct {
	inner Authenticator
	after func(auth.Principal)
}

func (a afterAuthn) Authenticate(ctx context.Context, h string) (auth.Principal, error) {
	p, err := a.inner.Authenticate(ctx, h)
	if err == nil && a.after != nil {
		a.after(p)
	}
	return p, err
}

// apiWith builds the API over e's database with auth configuration cfg, where authn sees the
// credentials: the real verifier of verifierCfg, then after.
func (e *env) apiWith(cfg, verifierCfg config.Auth, after func(auth.Principal)) *API {
	v := auth.NewVerifier(verifierCfg, e.db, auth.Discover(verifierCfg.OIDC))
	return newAPI(e.db, afterAuthn{inner: v, after: after}, cfg, deps{exec: testExecution()}, options{logf: e.logf})
}

func (e *env) renewals(rec *httptest.ResponseRecorder) renewalBody {
	e.t.Helper()
	if rec.Code != http.StatusCreated {
		fatalf(e.t, "got %d %s; want 201", rec.Code, rec.Body)
	}
	var b renewalBody
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		fatalf(e.t, "%v", err)
	}
	return b
}

func (e *env) unrevoked(identity string) []string {
	e.t.Helper()
	rows, err := e.db.Query(`SELECT id FROM automation_token WHERE owner = $1 AND revoked_at IS NULL ORDER BY seq`, identity)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			e.t.Fatal(err)
		}
		ids = append(ids, s)
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return ids
}

// nothingRenewed fails unless identity holds exactly the token tok, unrevoked, and no renewal act and
// no idempotency record for key exists.
func (e *env) nothingRenewed(identity, tok, key string) {
	e.t.Helper()
	if got := e.unrevoked(identity); len(got) != 1 || got[0] != tok {
		fatalf(e.t, "unrevoked tokens %v; want only %s", got, tok)
	}
	if n := count(e.t, e.db, `SELECT count(*) FROM act WHERE action = 'token.renew'`); n != 0 {
		fatalf(e.t, "%d renewal acts", n)
	}
	if n := count(e.t, e.db, `SELECT count(*) FROM idempotency_record WHERE key = $1`, key); n != 0 {
		fatalf(e.t, "%d idempotency records", n)
	}
}

func roleNames(rs []auth.Role) string {
	s := make([]string, len(rs))
	for i, r := range rs {
		s[i] = string(r)
	}
	return strings.Join(s, ",")
}

func permissionNames(ps []auth.Permission) string {
	s := make([]string, len(ps))
	for i, p := range ps {
		s[i] = string(p)
	}
	return strings.Join(s, ",")
}

// Success: the new token holds the caller's roles and permissions and lives as long as the one it
// replaces; one token is valid after; the old one is refused; the act is the service identity's own.
// The grants include a viewer-only token (the route admits every automation role) and a token that
// holds permissions, so the copy is read, not assumed.
func TestRenewalSuccess(t *testing.T) {
	all := []auth.Permission{auth.Inventory, auth.FirstKey, auth.KeyReplacement}
	for _, c := range []struct {
		name        string
		roles       []auth.Role
		permissions []auth.Permission
		expiry      time.Duration
		actRole     string // the first qualifying role in the route's order
	}{
		{"author and publisher, one permission, 7 days", []auth.Role{auth.Author, auth.Publisher}, []auth.Permission{auth.Inventory}, 7 * 24 * time.Hour, "author"},
		{"viewer only, none, 30 days", []auth.Role{auth.Viewer}, nil, auth.DefaultExpiry, "viewer"},
		{"publisher only, every permission, 90 days", []auth.Role{auth.Publisher}, all, auth.MaxExpiry, "publisher"},
		{"viewer and publisher, 1 hour", []auth.Role{auth.Viewer, auth.Publisher}, []auth.Permission{auth.KeyReplacement, auth.FirstKey}, time.Hour, "viewer"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, options{})
			old := e.issueService("renewing", c.roles, c.permissions, c.expiry)
			key := "k-renew-success-0123456789"
			rec := e.do(e.api, renewCall(old.Token, key))
			b := e.renewals(rec)
			if !bearerShape.MatchString(b.Token) || b.Identity != old.Identity || b.Replaces != old.TokenID || b.TokenID == old.TokenID ||
				!strings.HasPrefix(b.Token, "bwt_"+b.TokenID+".") {
				t.Fatalf("body %+v", b)
			}
			if strings.Join(b.Roles, ",") != roleNames(c.roles) || strings.Join(b.Permissions, ",") != permissionNames(c.permissions) {
				t.Errorf("body roles %v, permissions %v; want %s and %s", b.Roles, b.Permissions, roleNames(c.roles), permissionNames(c.permissions))
			}
			var roles, permissions string
			var same, newLive, oldRevoked, current bool
			var expires time.Time
			if err := e.db.QueryRow(`SELECT array_to_string(n.roles, ','), array_to_string(n.permissions, ','),
					n.expires_at - n.issued_at = o.expires_at - o.issued_at, n.revoked_at IS NULL, o.revoked_at IS NOT NULL, n.epoch = i.epoch, n.expires_at
				FROM automation_token n, automation_token o, installation_state i WHERE n.id = $1 AND o.id = $2`, b.TokenID, old.TokenID).
				Scan(&roles, &permissions, &same, &newLive, &oldRevoked, &current, &expires); err != nil {
				t.Fatal(err)
			}
			if roles != roleNames(c.roles) || permissions != permissionNames(c.permissions) {
				t.Errorf("stored roles %q, permissions %q", roles, permissions)
			}
			if !same || !newLive || !oldRevoked || !current || !expires.Equal(b.ExpiresAt) {
				t.Errorf("same lifetime %v, new token live %v, old revoked %v, current epoch %v, expiresAt %v vs %v", same, newLive, oldRevoked, current, expires, b.ExpiresAt)
			}
			if got := e.unrevoked(old.Identity); len(got) != 1 || got[0] != b.TokenID {
				t.Errorf("unrevoked %v; want only %s", got, b.TokenID)
			}
			var principal, kind, via, role, action, subjects, idemKey string
			var requested bool
			if err := e.db.QueryRow(`SELECT principal, principal_kind, via, role, action, array_to_string(subjects, ','), idempotency_key, request_id IS NOT NULL
				FROM act WHERE id = $1`, b.Act).Scan(&principal, &kind, &via, &role, &action, &subjects, &idemKey, &requested); err != nil {
				t.Fatal(err)
			}
			if principal != old.Identity || kind != "service" || via != "api" || role != c.actRole || action != "token.renew" ||
				subjects != old.Identity+","+b.TokenID+","+old.TokenID || idemKey != key || !requested {
				t.Errorf("act: %s %s %s %s %s %s %s %v", principal, kind, via, role, action, subjects, idemKey, requested)
			}
			wantProblem(t, e.do(e.api, call{method: "GET", path: prefix + "/identity", token: old.Token}), http.StatusUnauthorized, "unauthenticated")
			got := e.do(e.api, call{method: "GET", path: prefix + "/identity", token: b.Token})
			if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"service":"renewing"`) {
				t.Errorf("the new token: %d %s", got.Code, got.Body)
			}
		})
	}
}

// A renewal gives the new token the lifetime the replaced one was issued with, never what is left of
// it and never more than 90 days: a token near its end renews to its full original lifetime, and a
// 90-day token stays at 90 days.
func TestRenewalLifetimeIsTheReplacedTokens(t *testing.T) {
	for _, c := range []struct {
		name      string
		lifetime  time.Duration
		remaining time.Duration
	}{
		{"30 days with an hour left", auth.DefaultExpiry, time.Hour},
		{"7 days with a minute left", 7 * 24 * time.Hour, time.Minute},
		{"90 days with a minute left", auth.MaxExpiry, time.Minute},
		{"90 days new", auth.MaxExpiry, auth.MaxExpiry},
		{"2 hours half spent", 2 * time.Hour, time.Hour},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, options{})
			old := e.issueService("aging", []auth.Role{auth.Author}, nil, c.lifetime)
			mustExec(t, e.db, `UPDATE automation_token SET expires_at = now() + $2::bigint * interval '1 second',
				issued_at = now() + $2::bigint * interval '1 second' - $3::bigint * interval '1 second' WHERE id = $1`,
				old.TokenID, int64(c.remaining.Seconds()), int64(c.lifetime.Seconds()))
			b := e.renewals(e.do(e.api, renewCall(old.Token, "k-renew-lifetime-0123456789")))
			var exact, withinMax bool
			if err := e.db.QueryRow(`SELECT expires_at - issued_at = $2::bigint * interval '1 second', expires_at - issued_at <= interval '2160 hours'
				FROM automation_token WHERE id = $1`, b.TokenID, int64(c.lifetime.Seconds())).Scan(&exact, &withinMax); err != nil {
				t.Fatal(err)
			}
			if !exact || !withinMax {
				t.Errorf("the new token's lifetime is %v the replaced one's (%s) and %v within 90 days", exact, c.lifetime, withinMax)
			}
		})
	}
}

// Tokens that authentication refuses cannot renew, each with its own refusal, and nothing moves.
func TestRenewalRefusedAtAuthentication(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		code   string
		setup  func(e *env, is auth.Issued, cfg *config.Auth)
	}{
		{"expired", http.StatusUnauthorized, "unauthenticated", func(e *env, is auth.Issued, _ *config.Auth) {
			mustExec(t, e.db, `UPDATE automation_token SET issued_at = now() - interval '2 hours', expires_at = now() - interval '1 hour' WHERE id = $1`, is.TokenID)
		}},
		{"revoked", http.StatusUnauthorized, "unauthenticated", func(e *env, is auth.Issued, _ *config.Auth) {
			mustExec(t, e.db, `UPDATE automation_token SET revoked_at = now() WHERE id = $1`, is.TokenID)
		}},
		{"from an earlier epoch", http.StatusUnauthorized, "unauthenticated", func(e *env, _ auth.Issued, _ *config.Auth) {
			newEpoch(t, e.db)
		}},
		{"identity revoked", http.StatusForbidden, "identity-revoked", func(e *env, is auth.Issued, _ *config.Auth) {
			mustExec(t, e.db, `UPDATE principal SET revoked = true WHERE id = $1`, is.Identity)
		}},
		{"identity in deniedSubjects by identifier", http.StatusForbidden, "identity-revoked", func(_ *env, is auth.Issued, cfg *config.Auth) {
			cfg.DeniedSubjects = []config.DeniedSubject{{Identity: is.Identity, Name: "another-name"}}
		}},
		{"identity in deniedSubjects by name", http.StatusForbidden, "identity-revoked", func(_ *env, _ auth.Issued, cfg *config.Auth) {
			cfg.DeniedSubjects = []config.DeniedSubject{{Identity: id.New(id.Principal), Name: "refused"}}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, options{})
			is := e.issueService("refused", []auth.Role{auth.Author, auth.Publisher}, []auth.Permission{auth.Inventory}, auth.DefaultExpiry)
			cfg := e.cfg
			c.setup(e, is, &cfg)
			a := e.apiWith(cfg, cfg, nil)
			before := authorityState(t, e.db)
			wantProblem(t, e.do(a, renewCall(is.Token, "k-renew-refused-0123456789")), c.status, c.code)
			wantSameState(t, e.db, before, "the refused renewal")
		})
	}
}

// Between a request's authentication and its commit the world can move: the transaction reads the
// identity and the caller's own token again under the principal lock. Nothing is written, and the
// token the operator holds stays.
func TestRenewalRefusedBetweenAuthenticationAndCommit(t *testing.T) {
	const key = "k-renew-between-0123456789"
	roles := []auth.Role{auth.Author, auth.Publisher}
	for _, c := range []struct {
		name    string
		status  int
		code    string
		denied  func(is auth.Issued) []config.DeniedSubject // the API's deniedSubjects, which the verifier does not see
		between func(e *env, is auth.Issued)                // what happens after authentication
		want    func(e *env, is auth.Issued, current *string)
	}{
		{name: "identity revoked", status: http.StatusForbidden, code: "identity-revoked",
			between: func(e *env, is auth.Issued) {
				mustExec(t, e.db, `UPDATE principal SET revoked = true WHERE id = $1`, is.Identity)
			}},
		{name: "identity in deniedSubjects by identifier", status: http.StatusForbidden, code: "identity-revoked",
			denied: func(is auth.Issued) []config.DeniedSubject {
				return []config.DeniedSubject{{Identity: is.Identity, Name: "another-name"}}
			}},
		{name: "identity in deniedSubjects by name", status: http.StatusForbidden, code: "identity-revoked",
			denied: func(auth.Issued) []config.DeniedSubject {
				return []config.DeniedSubject{{Identity: id.New(id.Principal), Name: "between"}}
			}},
		{name: "the token revoked by the tool", status: http.StatusUnauthorized, code: "unauthenticated",
			between: func(e *env, is auth.Issued) {
				if _, err := auth.NewStore(e.db, e.cfg).Revoke(t.Context(), is.Identity, "h-operator"); err != nil {
					t.Error(err)
				}
			}},
		{name: "the token replaced by the tool's rotation", status: http.StatusUnauthorized, code: "unauthenticated",
			between: func(e *env, is auth.Issued) {
				if _, err := auth.NewStore(e.db, e.cfg).Rotate(t.Context(), is.Identity, nil, nil, auth.DefaultExpiry, "h-operator"); err != nil {
					t.Error(err)
				}
			}},
		{name: "a new recovery epoch", status: http.StatusUnauthorized, code: "unauthenticated",
			between: func(e *env, _ auth.Issued) { newEpoch(t, e.db) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, options{})
			is := e.issueService("between", roles, []auth.Permission{auth.Inventory}, auth.DefaultExpiry)
			cfg := e.cfg
			if c.denied != nil {
				cfg.DeniedSubjects = c.denied(is)
			}
			// The verifier never sees deniedSubjects here, so the refusal can only come from the transaction.
			a := e.apiWith(cfg, e.cfg, func(auth.Principal) {
				if c.between != nil {
					c.between(e, is)
				}
			})
			rec := e.do(a, renewCall(is.Token, key))
			wantProblem(t, rec, c.status, c.code)
			if n := count(t, e.db, `SELECT count(*) FROM act WHERE action = 'token.renew'`); n != 0 {
				t.Errorf("%d renewal acts", n)
			}
			if n := count(t, e.db, `SELECT count(*) FROM idempotency_record WHERE key = $1`, key); n != 0 {
				t.Errorf("%d idempotency records", n)
			}
			switch c.name {
			case "the token replaced by the tool's rotation":
				// The operator's new token is the one valid token, and the refused request did not replace it.
				var newest string
				if err := e.db.QueryRow(`SELECT id FROM automation_token WHERE owner = $1 ORDER BY seq DESC LIMIT 1`, is.Identity).Scan(&newest); err != nil {
					t.Fatal(err)
				}
				if got := e.unrevoked(is.Identity); len(got) != 1 || got[0] != newest || newest == is.TokenID {
					t.Errorf("unrevoked %v; want only the rotation's token %s", got, newest)
				}
				if n := count(t, e.db, `SELECT count(*) FROM automation_token WHERE owner = $1`, is.Identity); n != 2 {
					t.Errorf("%d tokens; the refused renewal issued one", n)
				}
			case "the token revoked by the tool":
				if got := e.unrevoked(is.Identity); len(got) != 0 {
					t.Errorf("unrevoked %v; the refused renewal issued a token", got)
				}
				if n := count(t, e.db, `SELECT count(*) FROM automation_token WHERE owner = $1`, is.Identity); n != 1 {
					t.Errorf("%d tokens", n)
				}
			default:
				if got := e.unrevoked(is.Identity); len(got) != 1 || got[0] != is.TokenID {
					t.Errorf("unrevoked %v; want the caller's token %s intact", got, is.TokenID)
				}
				if n := count(t, e.db, `SELECT count(*) FROM automation_token WHERE owner = $1`, is.Identity); n != 1 {
					t.Errorf("%d tokens; the refused renewal issued one", n)
				}
			}
		})
	}
}

// A human of any role is refused by the service-only mark, naming it, and nothing moves.
func TestRenewalHumansAreRefused(t *testing.T) {
	e := newEnv(t, options{})
	before := authorityState(t, e.db)
	for _, h := range []string{"h-viewer", "h-author", "h-publisher", "h-approver", "h-recovery", "h-all"} {
		doc := wantProblem(t, e.do(e.api, renewCall(e.human(h), "k-renew-human-0123456789")), http.StatusForbidden, "forbidden")
		if doc["serviceOnly"] != true || doc["humanOnly"] != nil || jsonText(doc["roles"]) != `["viewer","author","publisher"]` {
			t.Errorf("%s: %v", h, doc)
		}
	}
	wantSameState(t, e.db, before, "the refused humans")
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// The route takes no body, no query and an Idempotency-Key like every mutating route.
func TestRenewalRequestShape(t *testing.T) {
	e := newEnv(t, options{})
	is := e.issueService("shape", []auth.Role{auth.Author}, nil, auth.DefaultExpiry)
	before := authorityState(t, e.db)
	const key = "k-renew-shape-0123456789"
	c := renewCall(is.Token, key)
	c.body = `{}`
	wantProblem(t, e.do(e.api, c), http.StatusBadRequest, "invalid-request")
	c = renewCall(is.Token, key)
	c.path += "?scope=cluster"
	wantProblem(t, e.do(e.api, c), http.StatusBadRequest, "invalid-request")
	wantProblem(t, e.do(e.api, renewCall(is.Token, "")), http.StatusPreconditionRequired, "idempotency-key-required")
	wantSameState(t, e.db, before, "the malformed requests")
	e.nothingRenewed(is.Identity, is.TokenID, key)
}

// The idempotency record holds no secret and answers a repeat 409 "renewed; shown once"; the act
// holds no secret either. A repeat by the old token is refused by authentication, as any token that
// was replaced. The searches have positive controls: the record does hold its own words, and the act
// does hold the new token's identifier.
func TestRenewalRepeatAndNoSecretStored(t *testing.T) {
	e := newEnv(t, options{})
	is := e.issueService("repeat", []auth.Role{auth.Author, auth.Publisher}, []auth.Permission{auth.Inventory}, auth.DefaultExpiry)
	const key = "k-renew-repeat-0123456789"
	b := e.renewals(e.do(e.api, renewCall(is.Token, key)))
	_, secret, _ := strings.Cut(b.Token, ".")
	if len(secret) != 43 {
		t.Fatalf("secret %q", secret)
	}
	found := func(q, needle string) int { return count(t, e.db, q, needle) }
	record := `SELECT count(*) FROM idempotency_record WHERE strpos(convert_from(body, 'UTF8'), $1) > 0`
	act := `SELECT count(*) FROM act a WHERE strpos(a::text, $1) > 0`
	for _, needle := range []string{secret, b.Token} {
		if n := found(record, needle); n != 0 {
			t.Errorf("the idempotency record holds the secret (%d)", n)
		}
		if n := found(act, needle); n != 0 {
			t.Errorf("an act holds the secret (%d)", n)
		}
		if e.logged(needle) {
			t.Error("the log holds the secret")
		}
	}
	if found(record, "renewed; shown once") != 1 || found(act, b.TokenID) != 1 {
		t.Fatalf("controls: the record holds its words %d times, the act the token identifier %d times", found(record, "renewed; shown once"), found(act, b.TokenID))
	}
	var status int
	var stored string
	if err := e.db.QueryRow(`SELECT status, convert_from(body, 'UTF8') FROM idempotency_record WHERE key = $1`, key).Scan(&status, &stored); err != nil {
		t.Fatal(err)
	}
	if status != http.StatusConflict || !strings.Contains(stored, `"urn:bronzeward:problem:conflict"`) {
		t.Errorf("stored %d %s", status, stored)
	}
	// The same request again, by the new token (the old one is refused before the key is read).
	rec := e.do(e.api, renewCall(b.Token, key))
	doc := wantProblem(t, rec, http.StatusConflict, "conflict")
	if doc["detail"] != "renewed; shown once" || rec.Header().Get("Idempotent-Replayed") != "true" || strings.Contains(rec.Body.String(), secret) {
		t.Errorf("repeat: %v, replayed %q", doc, rec.Header().Get("Idempotent-Replayed"))
	}
	wantProblem(t, e.do(e.api, renewCall(is.Token, key)), http.StatusUnauthorized, "unauthenticated")
	if got := e.unrevoked(is.Identity); len(got) != 1 || got[0] != b.TokenID {
		t.Errorf("unrevoked %v; want only %s", got, b.TokenID)
	}
	// Another key renews again: a chain of renewals is not bounded by age (owner choice, 2026-11-28).
	next := e.renewals(e.do(e.api, renewCall(b.Token, "k-renew-repeat-next-0123456789")))
	if got := e.unrevoked(is.Identity); len(got) != 1 || got[0] != next.TokenID {
		t.Errorf("unrevoked %v; want only %s", got, next.TokenID)
	}
}

// Two requests with one key and one token, both past authentication before either starts: one
// renews, the other waits on the key and answers the stored 409; one new token exists.
func TestRenewalConcurrentDuplicate(t *testing.T) {
	e := newEnv(t, options{})
	is := e.issueService("duplicate", []auth.Role{auth.Author}, nil, auth.DefaultExpiry)
	var barrier sync.WaitGroup
	barrier.Add(2)
	a := e.apiWith(e.cfg, e.cfg, func(auth.Principal) { barrier.Done(); barrier.Wait() })
	recs := make([]*httptest.ResponseRecorder, 2)
	var wg sync.WaitGroup
	for i := range recs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			recs[i] = e.do(a, renewCall(is.Token, "k-renew-duplicate-0123456789"))
		}()
	}
	wg.Wait()
	created, conflicts := 0, 0
	var b renewalBody
	for _, r := range recs {
		switch r.Code {
		case http.StatusCreated:
			created++
			b = e.renewals(r)
		case http.StatusConflict:
			conflicts++
			if doc := wantProblem(t, r, http.StatusConflict, "conflict"); doc["detail"] != "renewed; shown once" {
				t.Errorf("detail %v", doc["detail"])
			}
		default:
			t.Errorf("%d %s", r.Code, r.Body)
		}
	}
	if created != 1 || conflicts != 1 {
		t.Fatalf("%d created, %d conflicts", created, conflicts)
	}
	if got := e.unrevoked(is.Identity); len(got) != 1 || got[0] != b.TokenID {
		t.Errorf("unrevoked %v; want only %s", got, b.TokenID)
	}
}

// Two renewals with different keys by one token race: the principal lock serializes them, the second
// finds its own token replaced and is refused, and one token is valid.
func TestRenewalRaceOfTwoKeys(t *testing.T) {
	e := newEnv(t, options{})
	is := e.issueService("racing", []auth.Role{auth.Author}, nil, auth.DefaultExpiry)
	var barrier sync.WaitGroup
	barrier.Add(2)
	a := e.apiWith(e.cfg, e.cfg, func(auth.Principal) { barrier.Done(); barrier.Wait() })
	recs := make([]*httptest.ResponseRecorder, 2)
	var wg sync.WaitGroup
	for i := range recs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			recs[i] = e.do(a, renewCall(is.Token, []string{"k-renew-racing-a-0123456789", "k-renew-racing-b-0123456789"}[i]))
		}()
	}
	wg.Wait()
	created, refused := 0, 0
	var b renewalBody
	for _, r := range recs {
		switch r.Code {
		case http.StatusCreated:
			created++
			b = e.renewals(r)
		case http.StatusUnauthorized:
			refused++
			wantProblem(t, r, http.StatusUnauthorized, "unauthenticated")
		default:
			t.Errorf("%d %s", r.Code, r.Body)
		}
	}
	if created != 1 || refused != 1 {
		t.Fatalf("%d created, %d refused", created, refused)
	}
	if got := e.unrevoked(is.Identity); len(got) != 1 || got[0] != b.TokenID {
		t.Errorf("unrevoked %v; want only %s", got, b.TokenID)
	}
	if n := count(t, e.db, `SELECT count(*) FROM automation_token WHERE owner = $1`, is.Identity); n != 2 {
		t.Errorf("%d tokens", n)
	}
}

// A COMMIT whose reply is lost, after the server committed: the request reads its record back and
// answers the 201 with the token, which nothing else holds.
func TestRenewalLostCommitReplyStillDeliversTheToken(t *testing.T) {
	e := newEnv(t, options{})
	is := e.issueService("lost", []auth.Role{auth.Author}, nil, auth.DefaultExpiry)
	a := e.build(options{commit: func(tx *sql.Tx) error {
		if err := tx.Commit(); err != nil {
			return err
		}
		return driver.ErrBadConn
	}})
	b := e.renewals(e.do(a, renewCall(is.Token, "k-renew-lost-0123456789")))
	if got := e.do(e.api, call{method: "GET", path: prefix + "/identity", token: b.Token}); got.Code != http.StatusOK {
		t.Errorf("the delivered token: %d %s", got.Code, got.Body)
	}
	if got := e.unrevoked(is.Identity); len(got) != 1 || got[0] != b.TokenID {
		t.Errorf("unrevoked %v; want only %s", got, b.TokenID)
	}
}

// The renewal's stored answer differs from its first answer; no other route's does. A record that a
// route stores is its answer to the byte, status, headers and body, whatever the route.
func TestStoredRecordIsTheAnswerOnOtherRoutes(t *testing.T) {
	e := newEnv(t, options{})
	for _, c := range []struct {
		name, key string
		c         call
	}{
		{"draft creation", "k-stored-draft-0123456789", post(e.human("h-author"), "k-stored-draft-0123456789", `{"note":"a"}`)},
		{"identity revocation", "k-stored-revoke-0123456789", call{method: "POST", path: prefix + "/identity-revocations", token: e.human("h-recovery"),
			key: "k-stored-revoke-0123456789", body: `{"identity":"` + e.robotID + `","reason":"stored record"}`}},
	} {
		rec := e.do(e.api, c.c)
		if rec.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", c.name, rec.Code, rec.Body)
		}
		var status int
		var body string
		var location, etag *string
		if err := e.db.QueryRow(`SELECT status, convert_from(body, 'UTF8'), location, etag FROM idempotency_record WHERE key = $1`, c.key).
			Scan(&status, &body, &location, &etag); err != nil {
			t.Fatal(err)
		}
		hdr := func(p *string) string {
			if p == nil {
				return ""
			}
			return *p
		}
		if status != rec.Code || body+"\n" != rec.Body.String() || hdr(location) != rec.Header().Get("Location") || hdr(etag) != rec.Header().Get("ETag") {
			t.Errorf("%s: stored %d %q %q %q, answered %d %q %q %q", c.name, status, body, hdr(location), hdr(etag), rec.Code, rec.Body, rec.Header().Get("Location"), rec.Header().Get("ETag"))
		}
	}
}
