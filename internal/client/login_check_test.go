package client

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// Client contracts §9.2 item 6: a 401 refuses the login whatever body it has, and a request that
// cannot be made says nothing of the token.
func TestCheckSignInStatus(t *testing.T) {
	bare := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer bare.Close()
	const could = "Whether the server accepts this sign-in could not be checked: "

	x := &Context{Name: "lab", Server: bare.URL, Credential: "oidc", OIDC: &OIDC{}}
	notice, err := CheckSignIn(x, &Tokens{AccessToken: "BWSYNTH-token"}, io.Discard, nil)
	if err == nil || notice != "" || !strings.Contains(err.Error(), "401") {
		t.Errorf("a bare 401: notice %q, error %v; want the 401 as the error", notice, err)
	}

	x = &Context{Name: "lab", Server: "https://bronzeward.example.invalid", Credential: "oidc", OIDC: &OIDC{},
		CertificateAuthority: filepath.Join(t.TempDir(), "absent.pem")}
	notice, err = CheckSignIn(x, &Tokens{AccessToken: "BWSYNTH-token"}, io.Discard, nil)
	if err != nil || !strings.HasPrefix(notice, could) || !strings.Contains(notice, "absent.pem") {
		t.Errorf("an unreadable CA: notice %q, error %v; want a notice naming the file", notice, err)
	}
}
