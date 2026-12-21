package main

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/client"
)

const issuerBWSYNTH = "https://idp.example.invalid"

// signInSwap serves h to a person signed in as h-first, and once, on the first GET /server after the request named
// after, puts the sign-in of next into the token file and answers 401. The client then renews and adopts that pair, as
// it adopts one another process stored (client contracts §9.5 item 2). It records each POST with the subject it came as.
type signInSwap struct {
	h          http.Handler
	tok, next  string
	after      string // "METHOD /path"
	mu         sync.Mutex
	armed      bool
	posts      []string
	swapFailed error
}

func synthTokens(subject, mark string) *client.Tokens {
	exp := strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)
	claims := `{"iss":"` + issuerBWSYNTH + `","sub":"` + subject + `","exp":` + exp + `}`
	return &client.Tokens{AccessToken: "e30." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".BWSYNTH-" + mark, RefreshToken: "BWSYNTH-rt-" + mark}
}

func (s *signInSwap) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	s.mu.Lock()
	if s.armed && r.Method == http.MethodGet && path == "/server" {
		s.armed, s.after = false, ""
		next := synthTokens(s.next, "second")
		if s.next == "" {
			next.AccessToken = "BWSYNTH-opaque" // a pair whose access token names nobody
		}
		s.swapFailed = client.WriteTokens(s.tok, next)
		s.mu.Unlock()
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"type":"urn:bronzeward:problem:unauthenticated","title":"Unauthorized","status":401}`)
		return
	}
	if r.Method == http.MethodPost {
		subject := "unreadable"
		if c := client.ReadClaims(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")); c != nil {
			subject = c.Subject
		}
		s.posts = append(s.posts, path+" "+subject)
	}
	arm := s.after == r.Method+" "+path
	s.mu.Unlock()
	s.h.ServeHTTP(w, r)
	if arm {
		s.mu.Lock()
		s.armed = true
		s.mu.Unlock()
	}
}

// took is each POST as "path subject", once the swap is known to have happened.
func (s *signInSwap) took(t *testing.T) string {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.after != "" || s.armed || s.swapFailed != nil {
		t.Fatalf("the sign-in was not swapped: after %q, armed %t, %v", s.after, s.armed, s.swapFailed)
	}
	return strings.Join(s.posts, "\n")
}

// swapServer serves h behind a signInSwap, with the context "lab" signed in as h-first from a token file.
func swapServer(t *testing.T, h http.Handler, after, next string) *signInSwap {
	t.Helper()
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("XDG_STATE_HOME", home)
	t.Setenv("BRONZEWARD_TOKEN_FILE", "")
	s := &signInSwap{h: h, tok: filepath.Join(home, "tokens"), next: next, after: after}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	if err := client.WriteTokens(s.tok, synthTokens("h-first", "first")); err != nil {
		t.Fatal(err)
	}
	if err := client.UpdateConfig(func(c *client.Config) error {
		c.Current, c.Contexts = "lab", []client.Context{{Name: "lab", Server: srv.URL, Credential: "oidc",
			OIDC: &client.OIDC{Scopes: []string{"openid", "offline_access"}, Audience: "BWSYNTH-aud", Issuer: issuerBWSYNTH, ClientID: "BWSYNTH-cli", TokenFile: s.tok}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return s
}

const changedSignIn = "not sent: you confirmed as " + issuerBWSYNTH + "|h-first and this context is now signed in as " + issuerBWSYNTH + "|h-second"

// signInAgain is what follows changedSignIn: how the person who confirmed gets the write sent.
const signInAgain = " (to send it as yourself, first sign in again with: bronzewardctl --context 'lab' login)"

// TestApplyWhoCannotBeRead: where the y was given and GET /identity then fails, apply reports that failure and that
// nothing was approved, not an unconfirmed question (ginsys/bronzeward#1312).
func TestApplyWhoCannotBeRead(t *testing.T) {
	f := &applyFake{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/identity" {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `{"type":"urn:bronzeward:problem:internal","title":"Internal BWSYNTH","status":500}`)
			return
		}
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	automationContext(t, srv.URL)
	setStdin(t, "y\n")
	code, out, errOut := runCtl(t, "apply", "rel_BWSYNTH", "--all")
	if code != 1 || !strings.Contains(errOut, "Internal BWSYNTH") || !strings.Contains(errOut, "; nothing was approved") {
		t.Errorf("exit %d\n%s%s", code, out, errOut)
	}
}

// TestConfirmedWritesKeepTheirSignIn: every write a y covers goes as the person signed in at that y. Where the context's
// sign-in became another person's, the next write is refused before it is sent, the writes already answered are named,
// and nothing goes as the other person (ginsys/bronzeward#1312). A renewed pair of the same person changes nothing.
func TestConfirmedWritesKeepTheirSignIn(t *testing.T) {
	apply := []string{"apply", "rel_BWSYNTH", "--all"}
	together := []string{"approve", "pln_prepared", "pln_made", "--together", "--start"}
	single := []string{"approve", "pln_prepared"}
	planned := "/plans h-first"
	approved1 := planned + "\n/plans/pln_prepared/approvals h-first"
	started1 := approved1 + "\n/plans/pln_prepared/apply-starts h-first"
	for _, c := range []struct {
		name, after string
		args        []string
		sent        string
		says        []string // what standard output and standard error together hold
	}{
		{"apply, before the y", "GET /plans/pln_made", apply, planned,
			[]string{changedSignIn + signInAgain + "; nothing was approved for this machine"}},
		{"apply, between an approval and its start", "POST /plans/pln_prepared/approvals", apply, approved1,
			[]string{"alpha: approved (apr_BWSYNTH)", changedSignIn + signInAgain + "; its approval was recorded, and this command did not start its apply",
				changedSignIn + signInAgain + "; nothing was approved for this machine"}},
		{"apply, between two plans", "POST /plans/pln_prepared/apply-starts", apply, started1,
			[]string{"alpha: approved (apr_BWSYNTH) and apply started", changedSignIn + signInAgain + "; nothing was approved for this machine"}},
		{"approve --together --start, before the y", "GET /plans/pln_made", together, "",
			[]string{changedSignIn}},
		{"approve --together --start, between the act and its starts", "POST /approvals", together, "/approvals h-first",
			[]string{"Approved 2 plans in one act (act_BWSYNTH).", "pln_prepared: approval apr_prepared.", "pln_made: approval apr_made.", changedSignIn, "; its approval stands, start it with "}},
		{"approve, before the y", "GET /plans/pln_prepared", single, "",
			[]string{changedSignIn + signInAgain}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := swapServer(t, &applyFake{}, c.after, "h-second")
			setStdin(t, "y\n")
			code, out, errOut := runCtl(t, c.args...)
			if got := s.took(t); got != c.sent {
				t.Errorf("sent:\n%s\nwant:\n%s", got, c.sent)
			}
			if code == 0 {
				t.Errorf("exit 0\n%s%s", out, errOut)
			}
			for _, w := range c.says {
				if !strings.Contains(out+errOut, w) {
					t.Errorf("no %q in:\n%s%s", w, out, errOut)
				}
			}
		})
		t.Run(c.name+", the same person renewed", func(t *testing.T) {
			s := swapServer(t, &applyFake{}, c.after, "h-first")
			setStdin(t, "y\n")
			code, out, errOut := runCtl(t, c.args...)
			got := s.took(t)
			want := map[string]int{"apply": 5, "approve": 1}[c.args[0]]
			if len(c.args) > 3 && c.args[0] == "approve" {
				want = 3 // the act and two starts
			}
			if code != 0 || len(strings.Split(got, "\n")) != want || strings.Contains(out+errOut, "not sent") {
				t.Errorf("exit %d, sent:\n%s\nwant %d writes\n%s%s", code, got, want, out, errOut)
			}
		})
	}
}
