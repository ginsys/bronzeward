package client

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// Client contracts §9.5 and §9.6: the notice for a refresh token that did not rotate gives no
// instruction to sign in again, which a refusal of the renewed token in the same command would
// contradict.
func TestUnrotatedNoticeAsksForNoSignIn(t *testing.T) {
	// The override wins over the context's token file, and may name the operator's own.
	t.Setenv("BRONZEWARD_TOKEN_FILE", "")
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{"issuer": srv.URL, "authorization_endpoint": srv.URL + "/auth", "token_endpoint": srv.URL + "/token", "jwks_uri": srv.URL + "/keys"})
		case "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "BWSYNTH.new.x", "refresh_token": "BWSYNTH-rt", "token_type": "Bearer"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "tokens.json")
	x := &Context{Name: "c", Server: "https://bronzeward.invalid", OIDC: &OIDC{Issuer: srv.URL, ClientID: "bronzewardctl", TokenFile: file}}
	old := &Tokens{AccessToken: "BWSYNTH.old.x", RefreshToken: "BWSYNTH-rt"}
	if err := WriteTokens(file, old); err != nil {
		t.Fatal(err)
	}
	var notices strings.Builder
	client := &Client{Context: x, Notices: &notices, token: old.AccessToken, signIn: &signIn{store: openStore(x, true), tokens: old}}
	if err := client.renew(); err != nil {
		t.Fatal(err)
	}
	const kept = "did not rotate the refresh token, so none is kept"
	if got := notices.String(); !strings.Contains(got, kept) || strings.Contains(got, "sign in again") {
		t.Errorf("notices:\n%s", got)
	}
}
