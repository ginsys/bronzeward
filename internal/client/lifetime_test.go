package client

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"
)

// Client contracts §9.6: with the server's maxTokenLifetimeSeconds the client says the cause as the
// server's; from a remembered maximum it says the same as its own reading.
func TestOverLifetimeRefusal(t *testing.T) {
	var file struct {
		Cases []struct {
			Lives, Max float64
			Says       string
		}
	}
	b, err := os.ReadFile("../../web/src/lifetime-cases.json")
	if err == nil {
		err = json.Unmarshal(b, &file)
	}
	if err != nil || len(file.Cases) == 0 {
		t.Fatalf("the shared cases: %v", err)
	}
	token := func(lives float64) string {
		now := float64(time.Now().Unix())
		payload, err := json.Marshal(map[string]any{"iss": "https://idp.invalid", "sub": "s", "jti": "j", "iat": now, "exp": now + lives})
		if err != nil {
			t.Fatal(err)
		}
		e := base64.RawURLEncoding.EncodeToString
		return e([]byte(`{"alg":"ES256"}`)) + "." + e(payload) + "." + e([]byte("signature"))
	}
	const own = "bronzewardctl's own reading of the token, not the server's reason: "
	for _, c := range file.Cases {
		client := &Client{Context: &Context{OIDC: &OIDC{Issuer: "https://idp.invalid"}}, token: token(c.Lives), signIn: &signIn{}}
		p := &Problem{Status: http.StatusUnauthorized, Doc: map[string]any{"maxTokenLifetimeSeconds": c.Max}}
		client.signedIn(p)
		if p.Reading != c.Says {
			t.Errorf("named by the server:\n got %q\nwant %q", p.Reading, c.Says)
		}
		client.Context.MaxTokenLifetimeSeconds = int(c.Max)
		p = &Problem{Status: http.StatusUnauthorized, Doc: map[string]any{}}
		client.signedIn(p)
		if p.Reading != own+c.Says {
			t.Errorf("remembered:\n got %q\nwant %q", p.Reading, own+c.Says)
		}
	}
}
