package clitest

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/fixtures/oidc/issuer"
)

// login asks the server once whether it accepts the token it just got (client-contracts.md §9.2,
// §9.6, ginsys/bronzeward#1652).
func TestLoginAsksTheServer(t *testing.T) {
	f := start(t, "viewer")
	in := newInjector(t, f.base)
	file := filepath.Join(f.home, "check.json")
	f.want(f.ctl(nil, "", "context", "add", "check", "--server", in.URL, "--certificate-authority", in.ca, "--issuer", f.iss.URL, "--client-id", "BWSYNTH-cli",
		"--audience", "bronzeward", "--oidc-token-file", file), 0, "credential oidc")
	login := func(token string) result {
		f.idp.login(nil, "")
		f.idp.mu.Lock()
		f.idp.exchanged = func() (int, any) { return issued(token, "BWSYNTH-rt-1") }
		f.idp.mu.Unlock()
		return f.interact(nil, func(line string) {
			if strings.Contains(line, "enter the code") {
				f.idp.approved.Store(true)
			}
		}, "--context", "check", "login", "--device")
	}
	const long = "Not accepted: this sign-in token lives 24 hours, and this server accepts at most 15 minutes. " +
		"Have the identity provider's access-token lifetime shortened to 15 minutes or less, or have the server's auth.oidc.maxTokenLifetime raised."
	const unchecked = "Whether the server accepts this sign-in could not be checked: "
	now := time.Now()
	roleless, err := f.iss.Sign(map[string]any{"iss": f.iss.URL, "aud": "bronzeward", "sub": "h-nobody",
		"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "jti": issuer.JTI()})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, token string
		hook        func(http.ResponseWriter, *http.Request) bool
		edit        func(*http.Response)
		code        int
		says, never []string
	}{
		{name: "accepted", token: f.mint("h-viewer", ""), says: []string{"Signed in to check"}, never: []string{unchecked}},
		{name: "no role", token: roleless, says: []string{"Signed in to check"}, never: []string{unchecked}},
		{name: "over-lifetime", token: f.mint("h-viewer", "over-lifetime"), code: 1,
			says: []string{"answered 401", long}, never: []string{"Signed in to", "sign in again", "own reading"}},
		// A token that is no JWT: the client names it, and asks for no new sign-in (ginsys/bronzeward#1673).
		{name: "opaque", token: "BWSYNTH-opaque", code: 1,
			says:  []string{"answered 401", "The access token is not a signed JWT;", "signing in again does not help."},
			never: []string{"Signed in to", "sign in again", "BWSYNTH-opaque"}},
		// A server without the member: what an earlier client printed, at the first request.
		{name: "no member", token: f.mint("h-viewer", "over-lifetime"), code: 1,
			edit:  func(r *http.Response) { rewrite(r, "maxTokenLifetimeSeconds", "x") },
			says:  []string{"Not accepted by check (" + in.URL + "): sign in again."},
			never: []string{"Signed in to"}},
		{name: "no answer to the question", token: f.mint("h-viewer", ""),
			hook: func(w http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path != "/api/v1/identity" {
					return false
				}
				w.WriteHeader(http.StatusBadGateway)
				return true
			},
			says: []string{"Signed in to check", unchecked, "502"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := *f
			f.t = t
			in.set(c.hook, c.edit)
			r := login(c.token)
			f.want(r, c.code, c.says...)
			for _, p := range c.never {
				if strings.Contains(r.out+r.err, p) {
					t.Errorf("output holds %q\nstdout: %s\nstderr: %s", p, r.out, r.err)
				}
			}
			if seen := in.requests(); len(seen) != 1 || seen[0] != "GET /api/v1/identity" {
				t.Errorf("the server saw %v, want GET /api/v1/identity once", seen)
			}
			if s := f.stored(file); s.AccessToken != c.token {
				t.Error("the sign-in is not kept")
			}
		})
	}
	t.Run("revoked", func(t *testing.T) {
		f.revoke("h-author")
		in.set(nil, nil)
		f.want(login(f.mint("h-author", "")), 1, "(identity-revoked)", "The stored sign-in was cleared")
	})
}
