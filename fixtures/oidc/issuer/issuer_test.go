package issuer

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/config"
)

func testIssuer(t *testing.T) (*Issuer, jose.JSONWebKey) {
	t.Helper()
	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	iss, err := New("http://issuer.test", "bronzeward", key)
	if err != nil {
		t.Fatal(err)
	}
	return iss, key
}

func TestDiscoveryAndJWKS(t *testing.T) {
	iss, key := testIssuer(t)
	rec := httptest.NewRecorder()
	iss.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/.well-known/openid-configuration", nil))
	var doc struct {
		Issuer string `json:"issuer"`
		JWKS   string `json:"jwks_uri"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil || doc.Issuer != "http://issuer.test" || doc.JWKS != "http://issuer.test/jwks" {
		t.Fatalf("discovery: %+v, %v", doc, err)
	}
	rec = httptest.NewRecorder()
	iss.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/jwks", nil))
	if strings.Contains(rec.Body.String(), `"d"`) {
		t.Fatal("the JWKS publishes the private key")
	}
	var set jose.JSONWebKeySet
	if err := json.Unmarshal(rec.Body.Bytes(), &set); err != nil || len(set.Keys) != 1 || !set.Keys[0].IsPublic() || set.Keys[0].KeyID != key.KeyID {
		t.Fatalf("jwks: %+v, %v", set, err)
	}
}

func TestMintValid(t *testing.T) {
	iss, key := testIssuer(t)
	now := time.Now()
	for human, groups := range Humans {
		tok, err := iss.Mint(human, "", now)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := jwt.ParseSigned(tok, []jose.SignatureAlgorithm{jose.ES256})
		if err != nil {
			t.Fatal(err)
		}
		var c jwt.Claims
		var extra struct {
			Groups []string `json:"groups"`
		}
		if err := parsed.Claims(key.Public(), &c, &extra); err != nil {
			t.Fatal(err)
		}
		if c.Subject != human || c.Issuer != iss.URL || !c.Audience.Contains("bronzeward") ||
			c.Expiry.Time().Sub(c.IssuedAt.Time()) != Lifetime || !slices.Equal(extra.Groups, groups) {
			t.Errorf("%s: %+v %v", human, c, extra.Groups)
		}
	}
}

// A group removed at the issuer: the token is valid and its groups claim lacks only that group,
// an empty array (not a missing claim) when it was the human's only one.
func TestMintWithoutGroup(t *testing.T) {
	iss, key := testIssuer(t)
	now := time.Now()
	for _, c := range []struct {
		human, group string
		want         []string
	}{
		{"h-approver", "bw-approvers", []string{}},
		{"h-all", "bw-approvers", []string{"bw-authors", "bw-publishers"}},
	} {
		tok, err := iss.MintWithoutGroup(c.human, c.group, now)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := jwt.ParseSigned(tok, []jose.SignatureAlgorithm{jose.ES256})
		if err != nil {
			t.Fatal(err)
		}
		var claims jwt.Claims
		var extra struct {
			Groups *[]string `json:"groups"`
		}
		if err := parsed.Claims(key.Public(), &claims, &extra); err != nil {
			t.Fatal(err)
		}
		if claims.Subject != c.human || extra.Groups == nil || !slices.Equal(*extra.Groups, c.want) {
			t.Errorf("%s without %s: sub %s, groups %v", c.human, c.group, claims.Subject, extra.Groups)
		}
	}
	if !slices.Equal(Humans["h-approver"], []string{"bw-approvers"}) {
		t.Error("MintWithoutGroup changed Humans")
	}
	if _, err := iss.MintWithoutGroup("h-viewer", "bw-approvers", now); err == nil {
		t.Error("a group the human is not in accepted")
	}
	if _, err := iss.MintWithoutGroup("h-nobody", "bw-approvers", now); err == nil {
		t.Error("unknown human accepted")
	}
}

// The device sign-in is off unless DeviceHuman names a human, and then it approves at once and
// answers a token Mint would make for that human (the clean-install run, ginsys/bronzeward#405).
func TestDeviceSignIn(t *testing.T) {
	iss, key := testIssuer(t)
	do := func(h http.Handler, method, path string, form url.Values) *httptest.ResponseRecorder {
		q := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		if form != nil {
			q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, q)
		return rec
	}
	off := iss.Handler()
	if body := do(off, "GET", "/.well-known/openid-configuration", nil).Body.String(); strings.Contains(body, "device_authorization_endpoint") || strings.Contains(body, "token_endpoint") {
		t.Fatalf("the device sign-in is offered without a human: %s", body)
	}
	for _, path := range []string{"/device", "/token"} {
		if rec := do(off, "POST", path, url.Values{"client_id": {"c"}}); rec.Code != http.StatusNotFound {
			t.Errorf("POST %s without a device human: %d, want 404", path, rec.Code)
		}
	}

	iss.DeviceHuman = "h-viewer"
	h := iss.Handler()
	var doc struct {
		Device string `json:"device_authorization_endpoint"`
		Token  string `json:"token_endpoint"`
	}
	if err := json.Unmarshal(do(h, "GET", "/.well-known/openid-configuration", nil).Body.Bytes(), &doc); err != nil ||
		doc.Device != "http://issuer.test/device" || doc.Token != "http://issuer.test/token" {
		t.Fatalf("discovery: %+v, %v", doc, err)
	}
	var auth struct {
		DeviceCode      string `json:"device_code"`
		UserCode        string `json:"user_code"`
		VerificationURI string `json:"verification_uri"`
		ExpiresIn       int    `json:"expires_in"`
		Interval        int    `json:"interval"`
	}
	if err := json.Unmarshal(do(h, "POST", "/device", url.Values{"client_id": {"c"}}).Body.Bytes(), &auth); err != nil ||
		auth.DeviceCode == "" || auth.UserCode == "" || auth.VerificationURI == "" || auth.ExpiresIn <= 0 || auth.Interval != 1 {
		t.Fatalf("device authorization: %+v, %v", auth, err)
	}
	grant := "urn:ietf:params:oauth:grant-type:device_code"
	for name, form := range map[string]url.Values{
		"another device code": {"grant_type": {grant}, "device_code": {"BWSYNTH-other"}},
		"another grant":       {"grant_type": {"password"}, "device_code": {auth.DeviceCode}},
	} {
		if rec := do(h, "POST", "/token", form); rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "access_token") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	var answer struct {
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
		ExpiresIn   int    `json:"expires_in"`
	}
	rec := do(h, "POST", "/token", url.Values{"grant_type": {grant}, "device_code": {auth.DeviceCode}})
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil || rec.Code != http.StatusOK ||
		answer.TokenType != "Bearer" || answer.ExpiresIn != int(Lifetime.Seconds()) {
		t.Fatalf("token: %d %s, %v", rec.Code, rec.Body, err)
	}
	tok, err := jwt.ParseSigned(answer.AccessToken, []jose.SignatureAlgorithm{jose.ES256})
	if err != nil {
		t.Fatal(err)
	}
	var claims jwt.Claims
	if err := tok.Claims(key.Public(), &claims); err != nil || claims.Subject != "h-viewer" || !claims.Audience.Contains("bronzeward") {
		t.Fatalf("claims: %+v, %v", claims, err)
	}
}

// The client's own device sign-in completes against the issuer: the two sides agree on the protocol.
func TestDeviceSignInWithClient(t *testing.T) {
	var h http.Handler
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	defer srv.Close()
	key, err := NewKey()
	if err != nil {
		t.Fatal(err)
	}
	iss, err := New(srv.URL, "bronzeward", key)
	if err != nil {
		t.Fatal(err)
	}
	iss.DeviceHuman = "h-viewer"
	h = iss.Handler()
	got, err := client.Login(&client.Context{Name: "docs", Server: srv.URL, Credential: "oidc",
		OIDC: &client.OIDC{Issuer: srv.URL, ClientID: "bw-docs", Scopes: client.DefaultScopes(), Audience: "bronzeward"}}, true, io.Discard, nil)
	if err != nil || got.AccessToken == "" || got.RefreshToken != "" {
		t.Fatalf("login: %v", err)
	}
}

func TestDefects(t *testing.T) {
	// persistence-api.md §10.1 and §16 name these; the list may grow, never lose one.
	for _, d := range []string{"malformed", "alg-none", "alg-hs256", "unknown-kid", "wrong-key", "bad-signature",
		"wrong-issuer", "wrong-audience", "expired", "not-yet-valid", "no-exp", "no-iat", "future-iat",
		"over-lifetime", "no-sub", "empty-sub", "numeric-sub", "id-token-nonce", "id-token-at-hash", "no-jti"} {
		if !slices.Contains(Defects, d) {
			t.Errorf("Defects lacks %s", d)
		}
	}
	iss, key := testIssuer(t)
	now := time.Now()
	for human := range Humans {
		valid, err := iss.Mint(human, "", now)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range Defects {
			if tok, err := iss.Mint(human, d, now); err != nil || tok == valid {
				t.Errorf("%s %s: %v", human, d, err)
			}
		}
		// bad-signature must fail verification for every human, including the subject it swaps in.
		tok, err := iss.Mint(human, "bad-signature", now)
		if err != nil {
			t.Fatal(err)
		}
		jws, err := jose.ParseSigned(tok, []jose.SignatureAlgorithm{jose.ES256})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := jws.Verify(key.Public()); err == nil {
			t.Errorf("%s: bad-signature verifies", human)
		}
	}
	if _, err := iss.Mint("h-all", "no-such-defect", now); err == nil {
		t.Error("unknown defect accepted")
	}
	if _, err := iss.Mint("h-nobody", "", now); err == nil {
		t.Error("unknown human accepted")
	}
}

// Every synthetic human's groups must grant a role in the committed example configuration.
func TestExampleConfigMapsEveryGroup(t *testing.T) {
	f, err := os.Open("../../../examples/bronzeward.yaml")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	c, err := config.Load(f)
	if err != nil {
		t.Fatal(err)
	}
	r := c.Auth.Roles
	mapped := slices.Concat(r.Viewer, r.Author, r.Publisher, r.Warden, r.Admin)
	for human, groups := range Humans {
		for _, g := range groups {
			if !slices.ContainsFunc(mapped, func(e config.RoleEntry) bool { return e.Group == g }) {
				t.Errorf("%s's group %s grants no role in the example", human, g)
			}
		}
	}
}

func TestKeyFile(t *testing.T) {
	_, key := testIssuer(t)
	p := filepath.Join(t.TempDir(), "key.json")
	if err := WriteKey(p, key); err != nil {
		t.Fatal(err)
	}
	if err := WriteKey(p, key); err == nil {
		t.Fatal("WriteKey overwrote an existing file")
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, want 0600", fi.Mode())
	}
	got, err := ReadKey(p)
	if err != nil || got.KeyID != key.KeyID || got.IsPublic() {
		t.Fatalf("ReadKey: %+v, %v", got, err)
	}
}
