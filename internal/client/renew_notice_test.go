package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// Client contracts §9.5 and §9.6: the notice for a refresh token that did not rotate asks for a new
// sign-in at expiry, except where the renewed access token is one that signing in again cannot help.
func TestUnrotatedNoticeForOpaqueToken(t *testing.T) {
	const kept = "did not rotate the refresh token, so none is kept"
	const hint = "sign in again when this access token expires"
	for _, c := range []struct {
		name, token string
		hint        bool
	}{
		{"a signed JWT's three parts", "BWSYNTH.a.b", true},
		{"an opaque token", "BWSYNTH-opaque", false},
	} {
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/.well-known/openid-configuration":
				_ = json.NewEncoder(w).Encode(map[string]any{"issuer": srv.URL, "authorization_endpoint": srv.URL + "/auth", "token_endpoint": srv.URL + "/token", "jwks_uri": srv.URL + "/keys"})
			case "/token":
				_ = json.NewEncoder(w).Encode(map[string]any{"access_token": c.token, "refresh_token": "BWSYNTH-rt", "token_type": "Bearer"})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		file := filepath.Join(t.TempDir(), "tokens.json")
		x := &Context{Name: "c", Server: "https://bronzeward.invalid", OIDC: &OIDC{Issuer: srv.URL, ClientID: "bronzewardctl", TokenFile: file}}
		old := &Tokens{AccessToken: "BWSYNTH.old.x", RefreshToken: "BWSYNTH-rt"}
		if err := WriteTokens(file, old); err != nil {
			t.Fatal(err)
		}
		var notices strings.Builder
		client := &Client{Context: x, Notices: &notices, token: old.AccessToken, signIn: &signIn{store: openStore(x, true), tokens: old}}
		err := client.renew()
		srv.Close()
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !strings.Contains(notices.String(), kept) || strings.Contains(notices.String(), hint) != c.hint {
			t.Errorf("%s: notices:\n%s", c.name, notices.String())
		}
	}
}
