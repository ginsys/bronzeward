package clitest

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unicode"

	"github.com/ginsys/bronzeward/fixtures/oidc/issuer"
	"github.com/ginsys/bronzeward/internal/client"
)

// jwtPattern finds a JWT; refreshPattern the synthetic refresh tokens these tests store.
var jwtPattern, refreshPattern = regexp.MustCompile(`eyJ[\w-]+\.eyJ[\w-]+\.`), regexp.MustCompile(`BWSYNTH-rt-\d`)

// signedIn runs bronzewardctl as f.ctl does and also fails on any JWT or refresh token in its
// output (§9.2 item 4).
func (f *fixture) signedIn(args ...string) result {
	f.t.Helper()
	return f.scan(f.exec(nil, "", args...), args)
}

// mint is a fixture human's token, f.Fatal on an error.
func (f *fixture) mint(human, defect string) string {
	f.t.Helper()
	tok, err := f.iss.Mint(human, defect, time.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	return tok
}

// viewerToken is a viewer's token for sub, issued age ago and valid for left.
func (f *fixture) viewerToken(sub string, age, left time.Duration) string {
	f.t.Helper()
	now := time.Now()
	tok, err := f.iss.Sign(map[string]any{"iss": f.iss.URL, "aud": "bronzeward", "sub": sub, "groups": []string{"bw-viewers"},
		"iat": now.Add(-age).Unix(), "nbf": now.Add(-age).Unix(), "exp": now.Add(left).Unix(), "jti": issuer.JTI()})
	if err != nil {
		f.t.Fatal(err)
	}
	return tok
}

// store writes a token file as bronzewardctl would.
func (f *fixture) store(path, at, rt string) {
	f.t.Helper()
	b, _ := json.Marshal(client.Tokens{AccessToken: at, RefreshToken: rt})
	if err := os.WriteFile(path, b, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

// hold takes the renewal lock at path as bronzewardctl does, until the returned func or the end of
// the test, so that a failed wait leaves no lock behind for the next case.
func hold(t *testing.T, path string) func() {
	t.Helper()
	l, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	unlock := sync.OnceFunc(func() { l.Close() })
	t.Cleanup(unlock)
	if err := syscall.Flock(int(l.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	return unlock
}

// unheld reports whether no process holds the renewal lock at path.
func unheld(path string) bool {
	l, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		return false
	}
	defer l.Close()
	return syscall.Flock(int(l.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil
}

// revocationAccepted is a revocation endpoint's success (RFC 7009).
func revocationAccepted() (int, any) { return http.StatusOK, map[string]any{} }

// notRevoked is the notice of a dropped refresh token that was not revoked.
const notRevoked = "the dropped refresh token is not revoked, so it stays usable until the identity provider expires it"

func (f *fixture) stored(path string) *client.Tokens {
	f.t.Helper()
	t, err := client.ReadTokens(path)
	if err != nil {
		f.t.Fatal(err)
	}
	return t
}

// revoke records the identity revocation of human, as h-recovery.
func (f *fixture) revoke(human string) {
	f.t.Helper()
	body := `{"iss":"` + f.iss.URL + `","sub":"` + human + `","reason":"BWSYNTH revoked for the sign-in cases"}`
	q, _ := http.NewRequest(http.MethodPost, f.base+"/api/v1/identity-revocations", strings.NewReader(body))
	q.Header.Set("Authorization", "Bearer "+f.mint("h-recovery", ""))
	q.Header.Set("Content-Type", "application/json")
	q.Header.Set("Idempotency-Key", "k-revoke-"+human+"-0123456")
	f.do(q, http.StatusCreated)
}

// humanFile is the token file of the shared cases' oidc context "human".
func (f *fixture) humanFile() string { return filepath.Join(f.home, "human.json") }

func init() {
	reading := "bronzewardctl's own reading of the token, not the server's reason: "
	idToken := "The identity provider sent an ID token, or an access token without jti; the client or the provider's configuration is at fault."
	sharedCases["AUTH-02"] = func(t *testing.T, f *fixture, in *injector) {
		in.set(nil, nil)
		// A first accepted read keeps the server's maximum lifetime for the over-lifetime reading.
		f.store(f.humanFile(), f.mint("h-viewer", ""), "")
		f.want(f.signedIn("--context", "human", "whoami"), 0, "Roles", "viewer",
			"Token (bronzewardctl's reading)", "subject h-viewer, issuer "+f.iss.URL)
		for defect, says := range map[string]string{
			"expired":        "Your sign-in expired: sign in again.",
			"wrong-issuer":   "The token is from " + f.iss.URL + "/other; this context expects " + f.iss.URL + ".",
			"wrong-audience": "The token is not issued for bronzeward; the identity provider needs an audience mapping.",
			// The server names this cause, so it is not the client's reading.
			"over-lifetime":    "Not accepted: this sign-in token lives 24 hours, and this server accepts at most 15 minutes.",
			"alg-none":         "Not accepted by human (" + in.URL + "): sign in again.",
			"groups-not-array": "Not accepted by human (" + in.URL + "): sign in again.",
			"id-token-nonce":   idToken,
			"id-token-at-hash": idToken,
			"no-jti":           idToken,
		} {
			f.store(f.humanFile(), f.mint("h-viewer", defect), "")
			in.set(nil, nil)
			if defect != "over-lifetime" {
				says = reading + says
			}
			f.want(f.signedIn("--context", "human", "whoami"), 1, "answered 401", "(unauthenticated)", says)
			if seen := in.requests(); len(seen) != 1 {
				t.Errorf("%s: the injector saw %v, want GET /server once and no renewal", defect, seen)
			}
		}
		// A later call with a token that is no JWT names it too (ginsys/bronzeward#1673).
		f.store(f.humanFile(), "BWSYNTH-opaque", "")
		in.set(nil, nil)
		r0 := f.signedIn("--context", "human", "whoami")
		f.want(r0, 1, "answered 401", reading+"The access token is not a signed JWT;")
		for _, never := range []string{"sign in again", "BWSYNTH-opaque"} {
			if strings.Contains(r0.out+r0.err, never) {
				t.Errorf("opaque: the output holds %q\nstdout: %s\nstderr: %s", never, r0.out, r0.err)
			}
		}
		// The token's subject and issuer are the provider's text, shown escaped (#383): whoami's
		// reading of an accepted token, and the 401 reading of a token from another issuer.
		f.store(f.humanFile(), f.viewerToken("h-viewer\x1b]0;t\a", 0, 5*time.Minute), "")
		in.set(nil, nil)
		r := f.signedIn("--context", "human", "whoami")
		f.want(r, 0, `subject h-viewer\x1b]0;t\x07, issuer `+f.iss.URL)
		now := time.Now()
		tok, err := f.iss.Sign(map[string]any{"iss": f.iss.URL + "/\x1b[2J", "aud": "bronzeward", "sub": "h-viewer", "groups": []string{"bw-viewers"},
			"iat": now.Unix(), "nbf": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(), "jti": issuer.JTI()})
		if err != nil {
			t.Fatal(err)
		}
		f.store(f.humanFile(), tok, "")
		in.set(nil, nil)
		r2 := f.signedIn("--context", "human", "whoami")
		f.want(r2, 1, reading+"The token is from "+f.iss.URL+`/\x1b[2J; this context expects `+f.iss.URL+".")
		for _, x := range []result{r, r2} {
			if controlShown(x.out + x.err) {
				t.Errorf("whoami showed the token's text raw:\n%q", x.out+x.err)
			}
		}
	}
	sharedCases["AUTH-03"] = func(t *testing.T, f *fixture, in *injector) {
		in.set(nil, nil)
		tok, err := f.iss.MintWithoutGroup("h-viewer", "bw-viewers", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		f.store(f.humanFile(), tok, "")
		f.want(f.signedIn("--context", "human", "whoami"), 1, "answered 403", "(forbidden)", "Needs one of the roles [viewer",
			"You are signed in as h-viewer.")
	}
	// revoked runs AUTH-05 and AUTH-10: the stored sign-in is cleared and no new one is tried.
	revoked := func(t *testing.T, f *fixture, in *injector, tok string) {
		f.store(f.humanFile(), tok, "")
		in.set(nil, nil)
		f.want(f.signedIn("--context", "human", "whoami"), 1, "(identity-revoked)", "contact an admin",
			"The stored sign-in was cleared; signing in again does not restore access.")
		if _, err := os.Stat(f.humanFile()); !os.IsNotExist(err) {
			t.Errorf("the token file is still there: %v", err)
		}
		in.set(nil, nil)
		f.want(f.signedIn("--context", "human", "whoami"), 1, "not signed in", "nothing is stored")
		if seen := in.requests(); len(seen) != 0 {
			t.Errorf("the injector saw %v after the sign-in was cleared", seen)
		}
	}
	sharedCases["AUTH-05"] = func(t *testing.T, f *fixture, in *injector) { revoked(t, f, in, f.mint("h-author", "")) }
	// AUTH-07's sign-in half: a renewal that returns another subject is shown as a new sign-in.
	sharedCases["AUTH-07"] = func(t *testing.T, f *fixture, in *injector) {
		in.set(nil, nil)
		f.store(f.humanFile(), f.viewerToken("h-viewer", 270*time.Second, 30*time.Second), "BWSYNTH-rt-7")
		f.idp.set(func(string) (int, any) { return issued(f.viewerToken("h-other", 0, issuer.Lifetime), "BWSYNTH-rt-8") })
		t.Cleanup(func() { f.idp.set(nil) })
		notice := "a new sign-in: the renewed token is for h-other at " + f.iss.URL + ", not h-viewer at " + f.iss.URL
		r := f.signedIn("--context", "human", "whoami")
		f.want(r, 0, notice, "subject h-other")
		if !strings.Contains(r.err, notice) || !strings.Contains(r.out, "subject h-other") {
			t.Errorf("want the notice on stderr and the result on stdout:\nstdout %q\nstderr %q", r.out, r.err)
		}
		if n := f.idp.calls.Load(); n != 1 {
			t.Errorf("%d renewals, want 1", n)
		}
		// The renewal goes to the provider, not through the injector, which sees the reads only.
		if seen := in.requests(); !slices.Equal(seen, []string{"GET /api/v1/server", "GET /api/v1/identity"}) {
			t.Errorf("the injector saw %v, want GET /api/v1/server, then GET /api/v1/identity", seen)
		}
	}
	sharedCases["AUTH-10"] = func(t *testing.T, f *fixture, in *injector) {
		revoked(t, f, in, f.viewerToken("h-denied", 0, issuer.Lifetime))
	}
}

// TestSignIn checks an oidc context's token file, renewal (§9.5, decision T6 of #254) and logout.
func TestSignIn(t *testing.T) {
	f := start(t, "viewer")
	file := filepath.Join(f.home, "signin.json")
	f.want(f.ctl(nil, "", "context", "add", "human", "--server", f.base, "--issuer", f.iss.URL, "--client-id", "BWSYNTH-cli",
		"--audience", "bronzeward", "--oidc-token-file", file), 0, "credential oidc")
	f.want(f.ctl(nil, "", "context", "add", "lab", "--server", f.base, "--automation-token-file", f.tokenFile), 0)
	whoami := func() result { return f.signedIn("--context", "human", "whoami") }

	t.Run("token file", func(t *testing.T) {
		f.want(whoami(), 1, "not signed in: nothing is stored in the token file "+file)
		f.store(file, f.mint("h-viewer", ""), "")
		f.want(f.signedIn("--context", "human", "--token-file", f.tokenFile, "whoami"), 1, "this context signs in")
		os.Chmod(file, 0o644)
		f.want(whoami(), 1, "make it owner-only")
		os.Chmod(file, 0o600)
		f.want(whoami(), 0, "subject h-viewer")
		// An automation token in the file is the operator's: never used, replaced or removed.
		os.WriteFile(file, []byte(f.token+"\n"), 0o600)
		f.want(whoami(), 1, "holds an automation token")
		f.want(f.signedIn("--context", "human", "logout"), 1, "holds an automation token")
		if b, _ := os.ReadFile(file); string(b) != f.token+"\n" {
			t.Error("the automation token file was changed")
		}
	})

	t.Run("renewal before expiry", func(t *testing.T) {
		f.idp.revoking(revocationAccepted)
		defer f.idp.revoking(nil)
		// A rotated token is the one kept: nothing is revoked.
		defer func() {
			if seen := f.idp.revocations(); len(seen) != 0 {
				t.Errorf("a rotated renewal sent %d revocations", len(seen))
			}
		}()
		f.store(file, f.viewerToken("h-viewer", 270*time.Second, 30*time.Second), "BWSYNTH-rt-1")
		fresh := f.mint("h-viewer", "")
		f.idp.set(func(rt string) (int, any) {
			if rt != "BWSYNTH-rt-1" {
				return http.StatusBadRequest, map[string]string{"error": "invalid_grant"}
			}
			return issued(fresh, "BWSYNTH-rt-2")
		})
		f.want(whoami(), 0, "subject h-viewer")
		if s := f.stored(file); f.idp.calls.Load() != 1 || s.AccessToken != fresh || s.RefreshToken != "BWSYNTH-rt-2" {
			t.Errorf("%d redemptions; the file holds the renewed pair: %v", f.idp.calls.Load(), s.AccessToken == fresh && s.RefreshToken == "BWSYNTH-rt-2")
		}
	})

	t.Run("renewal once after a 401", func(t *testing.T) {
		f.store(file, f.mint("h-viewer", "unknown-kid"), "BWSYNTH-rt-3")
		f.idp.set(func(string) (int, any) { return issued(f.mint("h-viewer", ""), "BWSYNTH-rt-4") })
		f.want(whoami(), 0, "subject h-viewer")
		if n := f.idp.calls.Load(); n != 1 {
			t.Errorf("%d redemptions, want 1", n)
		}
		f.store(file, f.mint("h-viewer", "unknown-kid"), "BWSYNTH-rt-3")
		f.idp.set(func(string) (int, any) { return issued(f.mint("h-viewer", "unknown-kid"), "BWSYNTH-rt-4") })
		f.want(whoami(), 1, "answered 401", "Not accepted by human")
		if n := f.idp.calls.Load(); n != 1 {
			t.Errorf("%d redemptions after a renewed token was refused too, want 1", n)
		}
	})

	t.Run("renewal refused", func(t *testing.T) {
		expired := f.mint("h-viewer", "expired")
		f.store(file, expired, "BWSYNTH-rt-5")
		f.idp.set(func(string) (int, any) { return http.StatusBadRequest, map[string]string{"error": "invalid_grant"} })
		f.want(whoami(), 1, "refused the renewal: 400 Bad Request invalid_grant", "the current token stays in use until the server refuses it",
			"answered 401", "Your sign-in expired: sign in again.")
		if s := f.stored(file); f.idp.calls.Load() != 1 || s.AccessToken != expired || s.RefreshToken != "BWSYNTH-rt-5" {
			t.Errorf("%d redemptions, want 1; the stored sign-in changed", f.idp.calls.Load())
		}
		// Only an RFC 6749 error code is shown, not control characters.
		f.idp.set(func(string) (int, any) {
			return http.StatusBadRequest, map[string]string{"error": "\x1b[2Jinvalid_grant"}
		})
		r := whoami()
		f.want(r, 1, "refused the renewal: 400 Bad Request;")
		if strings.ContainsRune(r.out+r.err, '\x1b') {
			t.Errorf("the renewal refusal showed a control character from the provider:\n%s%s", r.out, r.err)
		}
		// An answer oauth2 cannot read is not shown: its error quotes the answer's values.
		f.idp.set(func(string) (int, any) { return unreadable() })
		r = whoami()
		f.want(r, 1, "renewing at the identity provider "+f.iss.URL+": its answer could not be read")
		if strings.Contains(r.out+r.err, "BWSYNTH-rt-77") || strings.Contains(r.out+r.err, "BWSYNTH-at-77") {
			t.Errorf("the renewal showed a token from an answer it could not read:\n%s%s", r.out, r.err)
		}
	})

	// A refresh token the provider did not rotate is dropped and then revoked, once the new access
	// token is stored and the renewal lock is free (ginsys/bronzeward#1247). An answer without a
	// refresh token reads the same: oauth2 keeps the redeemed one.
	t.Run("refresh token not rotated", func(t *testing.T) {
		defer f.idp.revoking(nil)
		fresh := f.mint("h-viewer", "")
		for _, c := range []struct {
			name   string
			answer func(rt string) (int, any)
		}{
			{"the same one", func(rt string) (int, any) { return issued(fresh, rt) }},
			{"none", func(string) (int, any) {
				return http.StatusOK, map[string]any{"access_token": fresh, "token_type": "Bearer", "expires_in": 300}
			}},
		} {
			// What the revocation endpoint found when it was asked.
			var saved, free atomic.Bool
			f.idp.revoking(func() (int, any) {
				s, err := client.ReadTokens(file)
				saved.Store(err == nil && s != nil && *s == client.Tokens{AccessToken: fresh})
				free.Store(unheld(file + ".lock"))
				return revocationAccepted()
			})
			f.store(file, f.viewerToken("h-viewer", 270*time.Second, 30*time.Second), "BWSYNTH-rt-6")
			f.idp.set(c.answer)
			r := whoami()
			f.want(r, 0, "did not rotate the refresh token, so none is kept")
			if strings.Contains(r.err, "not revoked") {
				t.Errorf("%s: a revocation that succeeded is reported as failed:\n%s", c.name, r.err)
			}
			if s := f.stored(file); *s != (client.Tokens{AccessToken: fresh}) {
				t.Errorf("%s: the file does not hold the new access token alone", c.name)
			}
			want := url.Values{"token": {"BWSYNTH-rt-6"}, "token_type_hint": {"refresh_token"}, "client_id": {"BWSYNTH-cli"}}
			if seen := f.idp.revocations(); len(seen) != 1 || seen[0].Encode() != want.Encode() {
				t.Errorf("%s: the revocation endpoint was sent %d forms, want one with the dropped token, its hint and the client ID", c.name, len(seen))
			} else if !saved.Load() || !free.Load() {
				t.Errorf("%s: at the revocation the new pair was stored: %v, and the renewal lock free: %v; want both", c.name, saved.Load(), free.Load())
			}
		}
	})

	// A revocation that fails or cannot be made is reported, and the renewal stands.
	t.Run("unrotated token not revoked", func(t *testing.T) {
		defer f.idp.revoking(nil)
		for _, c := range []struct {
			name       string
			revocation func() (int, any)
			says       string
		}{
			{"refused", func() (int, any) {
				return http.StatusBadRequest, map[string]string{"error": "unsupported_token_type"}
			}, "refused the revocation: 400 Bad Request unsupported_token_type"},
			{"no endpoint", nil, "the identity provider offers no revocation endpoint"},
		} {
			f.idp.revoking(c.revocation)
			fresh := f.mint("h-viewer", "")
			f.store(file, f.viewerToken("h-viewer", 270*time.Second, 30*time.Second), "BWSYNTH-rt-6")
			f.idp.set(func(rt string) (int, any) { return issued(fresh, rt) })
			f.want(whoami(), 0, "subject h-viewer", notRevoked, c.says)
			if s := f.stored(file); *s != (client.Tokens{AccessToken: fresh}) {
				t.Errorf("%s: the file does not hold the new access token alone", c.name)
			}
		}
	})

	// The command waits 10 s at most for the revocation, its discovery included. Here that
	// discovery answers after 6 s and the revocation never, so a limit on each would take 16 s.
	t.Run("unrotated token revocation unanswered", func(t *testing.T) {
		release := make(chan struct{})
		defer close(release) // before the provider's server closes, which waits for its handlers
		f.idp.revoking(func() (int, any) { <-release; return revocationAccepted() })
		defer f.idp.revoking(nil)
		defer f.idp.delaying(0)
		fresh := f.mint("h-viewer", "")
		f.store(file, f.viewerToken("h-viewer", 270*time.Second, 30*time.Second), "BWSYNTH-rt-6")
		redeemed := make(chan time.Time, 1)
		f.idp.set(func(rt string) (int, any) {
			f.idp.delaying(6 * time.Second) // the revocation's discovery, not the renewal's
			redeemed <- time.Now()
			return issued(fresh, rt)
		})
		r := whoami()
		ended := time.Now()
		f.want(r, 0, "subject h-viewer", notRevoked, "revoking at the identity provider "+f.iss.URL)
		select {
		case began := <-redeemed:
			if took := ended.Sub(began); took < 9*time.Second || took > 14*time.Second {
				t.Errorf("the command ended %s after the redemption, want the 10 s limit", took)
			}
		default:
			t.Error("the token was not redeemed")
		}
		if s := f.stored(file); *s != (client.Tokens{AccessToken: fresh}) {
			t.Error("the file does not hold the new access token alone")
		}
	})

	// A renewal whose pair cannot be stored leaves the old one in the store, so it is not revoked.
	t.Run("unrotated renewal not stored", func(t *testing.T) {
		f.idp.revoking(revocationAccepted)
		defer f.idp.revoking(nil)
		defer os.RemoveAll(file)
		f.store(file, f.viewerToken("h-viewer", 270*time.Second, 30*time.Second), "BWSYNTH-rt-6")
		fresh := f.mint("h-viewer", "")
		// A directory in the file's place, set while the token is redeemed, fails the write.
		f.idp.set(func(rt string) (int, any) {
			if err := errors.Join(os.Remove(file), os.Mkdir(file, 0o700)); err != nil {
				t.Error(err)
			}
			return issued(fresh, rt)
		})
		f.want(whoami(), 0, "the current token stays in use until the server refuses it")
		if n, seen := f.idp.calls.Load(), f.idp.revocations(); n != 1 || len(seen) != 0 {
			t.Errorf("%d redemptions and %d revocations, want 1 and none", n, len(seen))
		}
	})

	// -v names the proxy a request to the identity provider goes through (§6 item 7,
	// ginsys/bronzeward#1247). Go proxies no loopback host, so this issuer is a name that resolves
	// nowhere, and nothing listens at the proxy: the line comes before the dial.
	t.Run("proxy to the identity provider", func(t *testing.T) {
		tokens := filepath.Join(f.home, "proxied.json")
		add := []string{"--server", f.base, "--issuer", "https://idp.example.invalid", "--client-id", "BWSYNTH-cli", "--audience", "bronzeward"}
		f.want(f.ctl(nil, "", append([]string{"context", "add", "proxied", "--oidc-token-file", tokens}, add...)...), 0, "credential oidc")
		// No token file and no credential store: each command signs in for itself.
		f.want(f.ctl(nil, "", append([]string{"context", "add", "unkept"}, add...)...), 0, "credential oidc")
		run := func(args ...string) result {
			return f.scan(f.exec([]string{"HTTPS_PROXY=http://127.0.0.1:1"}, "", args...), args)
		}
		const line = "idp.example.invalid: through the proxy http://127.0.0.1:1"
		f.want(run("-v", "--context", "proxied", "login"), 1, line)
		f.store(tokens, f.viewerToken("h-viewer", 270*time.Second, 30*time.Second), "BWSYNTH-rt-6")
		f.want(run("-v", "--context", "proxied", "whoami"), 0, line)
		f.want(run("-v", "--context", "proxied", "logout"), 1, line)
		f.want(run("-v", "--context", "unkept", "whoami"), 1, line)
		if r := run("--context", "proxied", "login"); r.code != 1 || strings.Contains(r.out+r.err, "through the proxy") {
			t.Errorf("without -v, exit %d:\n%s%s", r.code, r.out, r.err)
		}
	})

	// The renewed token's subject is the provider's text, shown escaped (#383).
	t.Run("new subject escaped", func(t *testing.T) {
		f.store(file, f.viewerToken("h-viewer", 270*time.Second, 30*time.Second), "BWSYNTH-rt-9")
		f.idp.set(func(string) (int, any) {
			return issued(f.viewerToken("h-other\x1b[2J", 0, issuer.Lifetime), "BWSYNTH-rt-10")
		})
		r := whoami()
		if !strings.Contains(r.err, `a new sign-in: the renewed token is for h-other\x1b[2J at `+f.iss.URL+", not h-viewer") || controlShown(r.err) {
			t.Errorf("the renewal notice did not show the subject escaped:\n%q", r.err)
		}
	})

	// T6: two processes renewing together redeem the refresh token once; the second uses the
	// pair the first stored. The test holds the renewal lock until both have read the expiring
	// token, so without the lock or the re-read under it both would redeem.
	t.Run("concurrent renewal", func(t *testing.T) {
		f.store(file, f.viewerToken("h-viewer", 270*time.Second, 30*time.Second), "BWSYNTH-rt-9")
		var used atomic.Bool
		f.idp.set(func(rt string) (int, any) {
			if rt != "BWSYNTH-rt-9" || used.Swap(true) {
				return http.StatusBadRequest, map[string]string{"error": "invalid_grant"}
			}
			time.Sleep(500 * time.Millisecond)
			return issued(f.mint("h-viewer", ""), "BWSYNTH-rt-0")
		})
		unlock := hold(t, file+".lock")
		var wg sync.WaitGroup
		results := make([]result, 2)
		for i := range results {
			wg.Go(func() { results[i] = whoami() })
		}
		waiting(t, file+".lock", 2)
		unlock()
		wg.Wait()
		for _, r := range results {
			f.want(r, 0, "subject h-viewer")
		}
		if n := f.idp.calls.Load(); n != 1 {
			t.Errorf("%d redemptions, want 1", n)
		}
	})

	// A logout while another process renews waits for the renewal, then removes the renewed file
	// and states the renewed token's validity.
	// The token endpoint answers only once the logout blocks on the renewal lock, which the
	// renewal holds while it redeems.
	t.Run("logout during a renewal", func(t *testing.T) {
		old := f.viewerToken("h-viewer", 270*time.Second, 30*time.Second)
		f.store(file, old, "BWSYNTH-rt-10")
		fresh := f.mint("h-viewer", "")
		release, redeeming := make(chan struct{}), make(chan struct{}, 1)
		// Released on every path, so that a failed wait cannot leave the token endpoint blocked.
		answer := sync.OnceFunc(func() { close(release) })
		t.Cleanup(answer)
		f.idp.set(func(string) (int, any) {
			redeeming <- struct{}{}
			<-release
			return issued(fresh, "BWSYNTH-rt-11")
		})
		var wg sync.WaitGroup
		var renewing, out result
		wg.Go(func() { renewing = whoami() })
		select {
		case <-redeeming:
		case <-time.After(10 * time.Second):
			t.Fatal("the renewal did not reach the token endpoint within 10 s")
		}
		wg.Go(func() { out = f.signedIn("--context", "human", "logout") })
		waiting(t, file+".lock", 1)
		answer()
		wg.Wait()
		format := func(tok string) string {
			return client.ReadClaims(tok).ExpiresAt().UTC().Format("2006-01-02 15:04:05 MST")
		}
		f.want(out, 0, "Signed out of human", "stays valid at the server until "+format(fresh))
		if strings.Contains(out.out, format(old)) {
			t.Errorf("logout states the replaced token's expiry %s: %s", format(old), out.out)
		}
		f.want(renewing, 0, "subject h-viewer")
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Errorf("the token file is back after the logout: %v", err)
		}
	})

	// A renewal that finds the file removed while it waited for the lock refuses: it redeems
	// nothing and writes nothing back.
	t.Run("removed while a renewal waits", func(t *testing.T) {
		f.store(file, f.viewerToken("h-viewer", 270*time.Second, 30*time.Second), "BWSYNTH-rt-12")
		f.idp.set(func(string) (int, any) { return issued(f.mint("h-viewer", ""), "BWSYNTH-rt-13") })
		unlock := hold(t, file+".lock")
		var wg sync.WaitGroup
		var renewing result
		wg.Go(func() { renewing = whoami() })
		waiting(t, file+".lock", 1)
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
		unlock()
		wg.Wait()
		f.want(renewing, 0, "subject h-viewer", "the stored sign-in was removed meanwhile")
		if n := f.idp.calls.Load(); n != 0 {
			t.Errorf("%d redemptions, want 0", n)
		}
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Errorf("the renewal wrote the removed token file back: %v", err)
		}
	})

	// H2: a pair stored meanwhile with the same access token but another refresh token is adopted,
	// not redeemed again.
	t.Run("refresh token replaced while a renewal waits", func(t *testing.T) {
		at := f.viewerToken("h-viewer", 270*time.Second, 30*time.Second)
		f.store(file, at, "BWSYNTH-rt-14")
		f.idp.set(func(string) (int, any) { return http.StatusBadRequest, map[string]string{"error": "invalid_grant"} })
		unlock := hold(t, file+".lock")
		var wg sync.WaitGroup
		var renewing result
		wg.Go(func() { renewing = whoami() })
		waiting(t, file+".lock", 1)
		rt := "BWSYNTH-rt-15"
		meanwhile := client.Tokens{AccessToken: at, RefreshToken: rt}
		f.store(file, meanwhile.AccessToken, meanwhile.RefreshToken)
		unlock()
		wg.Wait()
		f.want(renewing, 0, "subject h-viewer")
		if s := f.stored(file); f.idp.calls.Load() != 0 || *s != meanwhile {
			t.Errorf("%d redemptions, want 0; the file keeps the pair stored meanwhile: %v", f.idp.calls.Load(), *s == meanwhile)
		}
	})

	// H3: a token endpoint with a query is redeemed at, the query kept.
	t.Run("token endpoint with a query", func(t *testing.T) {
		f.idp.mu.Lock()
		f.idp.query = "?tenant=lab"
		f.idp.mu.Unlock()
		defer func() { f.idp.mu.Lock(); f.idp.query = ""; f.idp.mu.Unlock() }()
		f.store(file, f.viewerToken("h-viewer", 270*time.Second, 30*time.Second), "BWSYNTH-rt-16")
		rt := "BWSYNTH-rt-17"
		renewed := client.Tokens{AccessToken: f.mint("h-viewer", ""), RefreshToken: rt}
		f.idp.set(func(string) (int, any) { return issued(renewed.AccessToken, renewed.RefreshToken) })
		f.want(whoami(), 0, "subject h-viewer")
		f.idp.mu.Lock()
		seen := f.idp.seen
		f.idp.mu.Unlock()
		if s := f.stored(file); f.idp.calls.Load() != 1 || seen != "tenant=lab" || *s != renewed {
			t.Errorf("%d redemptions with the query %q, want 1 with tenant=lab; renewed: %v", f.idp.calls.Load(), seen, *s == renewed)
		}
	})

	// H1: an identity-revoked answer clears only the refused identity's sign-in. bronzewardctl
	// cannot sign in yet, so the other subject's sign-in is a synthetic token file, stored while
	// the refused whoami waits for the lock to clear.
	t.Run("another sign-in stored before an identity-revoked clear", func(t *testing.T) {
		f.store(file, f.viewerToken("h-denied", 0, issuer.Lifetime), "")
		other := f.viewerToken("h-viewer", 0, issuer.Lifetime)
		unlock := hold(t, file+".lock")
		var wg sync.WaitGroup
		var refused result
		wg.Go(func() { refused = whoami() })
		waiting(t, file+".lock", 1)
		f.store(file, other, "BWSYNTH-rt-18")
		unlock()
		wg.Wait()
		f.want(refused, 1, "(identity-revoked)", "The stored sign-in is now for h-viewer at "+f.iss.URL+", not the refused identity, and is kept.")
		if s := f.stored(file); s.AccessToken != other || s.RefreshToken != "BWSYNTH-rt-18" {
			t.Error("the other subject's sign-in was not kept as it was")
		}
	})

	// H3 of #381: a document without an access token, stored while the refused whoami waits, names no
	// identity, so it is not known to be the refused one and is kept.
	t.Run("a refresh-only document stored before an identity-revoked clear", func(t *testing.T) {
		f.store(file, f.viewerToken("h-denied", 0, issuer.Lifetime), "")
		unlock := hold(t, file+".lock")
		var wg sync.WaitGroup
		var refused result
		wg.Go(func() { refused = whoami() })
		waiting(t, file+".lock", 1)
		f.store(file, "", "BWSYNTH-rt-19")
		unlock()
		wg.Wait()
		f.want(refused, 1, "(identity-revoked)", "The stored sign-in now holds no readable identity, so it is not known to be the refused one, and is kept.")
		if s, err := client.ReadTokens(file); !errors.Is(err, client.ErrNotTokenFile) || s.RefreshToken != "BWSYNTH-rt-19" {
			t.Errorf("the refresh-only document was not kept as it was: %v", err)
		}
	})

	// F4: logout revokes the refresh token where discovery names a revocation endpoint (RFC 7009).
	t.Run("logout", func(t *testing.T) {
		defer f.idp.revoking(nil)
		f.idp.revoking(func() (int, any) { return http.StatusOK, map[string]any{} })
		tok := f.mint("h-viewer", "")
		f.store(file, tok, "BWSYNTH-rt-1")
		until := client.ReadClaims(tok).ExpiresAt().UTC().Format("2006-01-02 15:04:05 MST")
		f.want(f.signedIn("--context", "human", "logout"), 0, "Signed out of human", "the token file "+file+" is removed",
			"The access token already issued stays valid at the server until "+until+", plus the server's 60 s leeway.",
			"The refresh token is revoked at the identity provider.")
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Errorf("the token file is still there: %v", err)
		}
		want := url.Values{"token": {"BWSYNTH-rt-1"}, "token_type_hint": {"refresh_token"}, "client_id": {"BWSYNTH-cli"}}
		if seen := f.idp.revocations(); len(seen) != 1 || seen[0].Encode() != want.Encode() {
			t.Errorf("the revocation endpoint was sent %d forms, want one with the refresh token, its hint and the client ID", len(seen))
		}
		// C1: a document without an access token still has its refresh token revoked, and no
		// access token's validity is claimed.
		os.WriteFile(file, []byte(`{"refreshToken":"BWSYNTH-rt-2"}`), 0o600)
		f.idp.revoking(func() (int, any) { return http.StatusOK, map[string]any{} })
		f.want(f.signedIn("--context", "human", "logout"), 0, "the token file "+file+" held no access token and is removed",
			"An access token issued earlier with this sign-in may stay valid at the server until it expires",
			"The refresh token is revoked at the identity provider.")
		if seen := f.idp.revocations(); len(seen) != 1 || seen[0].Get("token") != "BWSYNTH-rt-2" {
			t.Errorf("the refresh-only document's token was not revoked: %d revocations", len(seen))
		}
		f.idp.revoking(func() (int, any) { return http.StatusBadRequest, map[string]string{"error": "unsupported_token_type"} })
		f.store(file, tok, "BWSYNTH-rt-3")
		f.want(f.signedIn("--context", "human", "logout"), 1, "the token file "+file+" is removed",
			"The refresh token is not revoked, so it stays usable until the identity provider expires it.",
			"refused the revocation: 400 Bad Request unsupported_token_type")
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Errorf("a refused revocation kept the token file: %v", err)
		}
		// A redirect is not followed, so a 200 at its target is no revocation; and only an RFC 6749
		// error code is shown, not control characters or the provider's reason phrase.
		f.idp.revoking(func() (int, any) { return http.StatusFound, nil })
		f.store(file, tok, "BWSYNTH-rt-5")
		f.want(f.signedIn("--context", "human", "logout"), 1, "The refresh token is not revoked", "refused the revocation: 302 Found")
		f.idp.revoking(func() (int, any) { return http.StatusBadRequest, map[string]string{"error": "\x1b[2Jinvalid"} })
		f.store(file, tok, "BWSYNTH-rt-6")
		if r := f.signedIn("--context", "human", "logout"); r.code != 1 || strings.ContainsRune(r.out+r.err, '\x1b') {
			t.Errorf("logout showed a control character from the provider, or exit %d:\n%s%s", r.code, r.out, r.err)
		}
		f.idp.mu.Lock()
		f.idp.endpoint = 7
		f.idp.mu.Unlock()
		f.store(file, tok, "BWSYNTH-rt-7")
		f.want(f.signedIn("--context", "human", "logout"), 1, "The refresh token is not revoked", "revocation_endpoint")
		f.idp.mu.Lock()
		f.idp.endpoint = nil
		f.idp.mu.Unlock()
		f.idp.revoking(nil)
		f.store(file, tok, "BWSYNTH-rt-4")
		f.want(f.signedIn("--context", "human", "logout"), 0, "the token file "+file+" is removed",
			"The refresh token is not revoked: the identity provider offers no revocation endpoint")
		if seen := f.idp.revocations(); len(seen) != 0 {
			t.Errorf("%d revocations sent where discovery names no endpoint", len(seen))
		}
		// An issuer edited by hand to plain http off loopback is refused before discovery, so no
		// on-path host can name the revocation endpoint; the tokens are still deleted.
		path := filepath.Join(f.home, "bronzeward", "config.yaml")
		cfg, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(cfg), "issuer: "+f.iss.URL+"\n") {
			t.Fatalf("contexts file: %v, or it does not name the issuer", err)
		}
		os.WriteFile(path, []byte(strings.Replace(string(cfg), "issuer: "+f.iss.URL+"\n", "issuer: http://idp.example.invalid\n", 1)), 0o600)
		f.store(file, tok, "BWSYNTH-rt-9")
		plain := f.signedIn("--context", "human", "logout")
		os.WriteFile(path, cfg, 0o600)
		f.want(plain, 1, "the token file "+file+" is removed", "The refresh token is not revoked", "must be https")
		// A provider that cannot be reached is named with the cause by its type (ginsys/bronzeward#395).
		os.WriteFile(path, []byte(strings.Replace(string(cfg), "issuer: "+f.iss.URL+"\n", "issuer: http://127.0.0.1:1\n", 1)), 0o600)
		f.store(file, tok, "BWSYNTH-rt-10")
		gone := f.signedIn("--context", "human", "logout")
		os.WriteFile(path, cfg, 0o600)
		f.want(gone, 1, "The refresh token is not revoked", "cannot reach the identity provider http://127.0.0.1:1: the connection was refused")
		// A failed discovery shows the status of a refusal, but neither the provider's reason
		// phrase nor its body nor the issuer it names; a refused redirect is named once, as such,
		// including one to an empty fragment, which Go drops from the target, and its target is shown
		// by its scheme and host alone.
		moved := "it redirected to http://idp.example.invalid, which bronzewardctl does not follow"
		for mode, want := range map[string]string{
			"down":     "refused its discovery: 503 Service Unavailable",
			"bare":     "refused its discovery: 503 Service Unavailable",
			"phrase":   "refused its discovery: 503 Service Unavailable",
			"garbage":  "its discovery document could not be read",
			"moved":    "the identity provider " + f.iss.URL + ": " + moved,
			"fragment": "the identity provider " + f.iss.URL + ": it redirected to " + f.iss.URL + ", which bronzewardctl does not follow",
			"escape":   "the identity provider " + f.iss.URL + ": it redirected to " + f.iss.URL + ", which bronzewardctl does not follow",
			"c1path":   "the identity provider " + f.iss.URL + ": it redirected to " + f.iss.URL + ", which bronzewardctl does not follow",
			// Not fix-dependent: Go's URL parser refuses an ASCII control in the Location before the
			// redirect check runs, so this redirect is refused as a failed request.
			"escpath": "cannot reach the identity provider " + f.iss.URL + ": the request failed",
			"other":   "its discovery document names another issuer",
		} {
			f.idp.mu.Lock()
			f.idp.discovery = mode
			f.idp.mu.Unlock()
			f.store(file, tok, "BWSYNTH-rt-8")
			r := f.signedIn("--context", "human", "logout")
			f.idp.mu.Lock()
			f.idp.discovery = ""
			f.idp.mu.Unlock()
			f.want(r, 1, "The refresh token is not revoked", want)
			shown := r.out + r.err
			if strings.ContainsFunc(shown, func(r rune) bool { return unicode.IsControl(r) && r != '\n' }) || strings.Contains(shown, "down") || strings.Contains(shown, "BWSYNTH-body") ||
				strings.Contains(shown, "BWSYNTH-phrase") || mode == "other" && strings.Contains(shown, "idp.example.invalid") ||
				mode != "escpath" && strings.Contains(shown, "cannot reach") || strings.Count(shown, "redirected to") > 1 {
				t.Errorf("logout in discovery mode %s showed what the failed discovery sent:\n%s", mode, shown)
			}
		}
		f.store(file, f.mint("h-viewer", "expired"), "")
		r := f.signedIn("--context", "human", "logout")
		f.want(r, 0, "already issued expired at ", "the server accepts it for at most 60 s after that")
		if strings.Contains(r.out, "refresh token") {
			t.Errorf("logout names a refresh token none was stored for:\n%s", r.out)
		}
		os.WriteFile(file, []byte("{}"), 0o600)
		f.want(f.signedIn("--context", "human", "logout"), 0, "the token file "+file+" held no access token and is removed")
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Errorf("the document without an access token is still there: %v", err)
		}
		os.WriteFile(file, []byte("-----BEGIN OPENSSH PRIVATE KEY-----\n"), 0o600)
		f.want(f.signedIn("--context", "human", "logout"), 1, "holds neither bronzewardctl's tokens nor an automation token")
		if _, err := os.Stat(file); err != nil {
			t.Errorf("logout removed a file that is not bronzewardctl's: %v", err)
		}
		for _, foreign := range []string{`{"type":"service_account","private_key":"BWSYNTH-key"}`, `null`, `{"accessToken":""} {}`,
			`{"AccessToken":"BWSYNTH-x"}`, `{"accessToken":"BWSYNTH-x"}}`, `{"accessToken":1}`, `{"accessToken":null}`,
			"{\"accessToken\":\"BWSYNTH-x\"}\f", `{"accessToken":"BWSYNTH-x","accessToken":"BWSYNTH-y"}`} {
			os.WriteFile(file, []byte(foreign), 0o600)
			f.want(f.signedIn("--context", "human", "logout"), 1, "holds neither bronzewardctl's tokens nor an automation token")
			if b, err := os.ReadFile(file); err != nil || string(b) != foreign {
				t.Errorf("logout changed the foreign file %s: %q, %v", foreign, b, err)
			}
		}
		os.Remove(file)
		os.Remove(file + ".lock")
		f.want(f.signedIn("--context", "human", "logout"), 0, "Not signed in to human")
		if _, err := os.Stat(file + ".lock"); !os.IsNotExist(err) {
			t.Errorf("a logout with no token file made a lock file: %v", err)
		}
		f.want(f.signedIn("--context", "lab", "logout"), 1, "an automation context has no sign-in")
		if _, err := os.Stat(f.tokenFile); err != nil {
			t.Errorf("the automation token file: %v", err)
		}
	})
}

// TestSignInLeakScan is the sign-in leak scan's positive control.
func TestSignInLeakScan(t *testing.T) {
	key, _ := issuer.NewKey()
	iss, _ := issuer.New("http://127.0.0.1:1", "bronzeward", key)
	tok, err := iss.Mint("h-viewer", "", time.Now())
	if err != nil || !jwtPattern.MatchString("x "+tok+" y") || !refreshPattern.MatchString("BWSYNTH-rt-1") || jwtPattern.MatchString("eyJhbGciOi") {
		t.Fatalf("the sign-in leak scan misses a token or flags a header alone: %v", err)
	}
}
