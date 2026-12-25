package client

import (
	"net/http"
	"strings"
	"testing"
)

// Client contracts §9.6: a refused token without a signed JWT's three parts is named as such, and no
// new sign-in is asked for; one that has them and does not decode keeps the general text.
func TestOpaqueTokenReading(t *testing.T) {
	const own = "bronzewardctl's own reading of the token, not the server's reason: "
	const opaque = own + "The access token is not a signed JWT; the identity provider must issue JWT access tokens to this client, and signing in again does not help."
	x := &Context{Name: "c", Server: "https://bronzeward.invalid", OIDC: &OIDC{Issuer: "https://idp.invalid"}}
	general := own + "Not accepted by " + x.Where() + ": sign in again."
	for _, c := range []struct{ name, token, want string }{
		{"one part", "BWSYNTH-opaque", opaque},
		{"two parts", "BWSYNTH.opaque", opaque},
		{"five parts, an encrypted token", "a.b.c.d.e", opaque},
		{"three parts that do not decode", "BWSYNTH.not-claims.x", general},
		{"the automation prefix, which the server checks another way", "bwt_BWSYNTH", general},
	} {
		client := &Client{Context: x, token: c.token, signIn: &signIn{}}
		p := &Problem{Status: http.StatusUnauthorized, Doc: map[string]any{}}
		client.signedIn(p)
		if p.Reading != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, p.Reading, c.want)
		}
		if strings.Contains(p.Reading, "BWSYNTH") {
			t.Errorf("%s: the reading shows the token: %q", c.name, p.Reading)
		}
	}
	// An automation credential has no sign-in, so it gets no reading of its token.
	p := &Problem{Status: http.StatusUnauthorized, Doc: map[string]any{}}
	(&Client{Context: x, token: "BWSYNTH-automation"}).signedIn(p)
	if p.Reading != "" {
		t.Errorf("automation: %q", p.Reading)
	}
}
