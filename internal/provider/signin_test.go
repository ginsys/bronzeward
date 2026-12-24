package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/classify"
)

const (
	testPodToken = "synthetic.pod.token"
	testRole     = "bw-test"
)

// signLog collects the sign-in's log lines.
type signLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *signLog) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *signLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.lines...)
}

// bao is a stand-in OpenBao for sign-in: login hands out tok-1, tok-2, ... and every other request
// is answered by answer, which gets the token it carried.
type bao struct {
	t   *testing.T
	srv *httptest.Server
	mu  sync.Mutex
	// loginStatus, when not 0, is what a login answers instead of a token; loginBody, when not
	// empty, is the 200 body it answers.
	loginStatus int
	loginBody   string
	logins      []map[string]string
	loginNs     []string
	calls       []request
	answer      func(w http.ResponseWriter, token string)
}

func newBao(t *testing.T, answer func(http.ResponseWriter, string)) *bao {
	t.Helper()
	b := &bao{t: t, answer: answer}
	b.srv = httptest.NewServer(http.HandlerFunc(b.serve))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *bao) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	if r.URL.Path == "/v1/auth/kubernetes/login" {
		b.mu.Lock()
		in := map[string]string{}
		if err := json.Unmarshal(body, &in); err != nil {
			b.t.Errorf("login body: %v", err)
		}
		if r.Method != http.MethodPost || r.Header.Get("X-Vault-Token") != "" {
			b.t.Errorf("login: %s, carrying a token header: %v", r.Method, r.Header.Get("X-Vault-Token") != "")
		}
		b.logins = append(b.logins, in)
		b.loginNs = append(b.loginNs, r.Header.Get("X-Vault-Namespace"))
		n, status, fixed := len(b.logins), b.loginStatus, b.loginBody
		b.mu.Unlock()
		switch {
		case status != 0:
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"errors":["server text %s"]}`, in["jwt"])
		case fixed != "":
			io.WriteString(w, fixed)
		default:
			fmt.Fprintf(w, `{"auth":{"client_token":"tok-%d"}}`, n)
		}
		return
	}
	tok := r.Header.Get("X-Vault-Token")
	b.mu.Lock()
	b.calls = append(b.calls, request{r.Method, r.URL.Path, tok, body})
	b.mu.Unlock()
	b.answer(w, tok)
}

func (b *bao) counts() (logins, calls int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.logins), len(b.calls)
}

func (b *bao) refuseLogin(status int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.loginStatus = status
}

// accept answers 200 to tokens in ok and 403 to every other.
func accept(ok ...string) func(http.ResponseWriter, string) {
	return func(w http.ResponseWriter, tok string) {
		for _, o := range ok {
			if tok == o {
				io.WriteString(w, `{"data":{"keys":[]}}`)
				return
			}
		}
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"errors":["permission denied"]}`)
	}
}

func podFile(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func newTestSignIn(t *testing.T, addr, ns, tokenFile string) (*SignIn, *signLog) {
	t.Helper()
	l := &signLog{}
	s, err := NewSignIn(SignInConfig{Address: addr, Namespace: ns, Mount: "kubernetes", Role: testRole, TokenFile: tokenFile, Identity: "orphanReport", Logf: l.logf})
	if err != nil {
		t.Fatal(err)
	}
	return s, l
}

// await signs s in, failing the test rather than retrying for ever.
func await(t *testing.T, s *SignIn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := s.Await(ctx, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
}

func reportWith(t *testing.T, addr string, cred Credential) *Report {
	t.Helper()
	r, err := NewReport(addr, "", cred)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// The readiness probe reads SignedIn under a deadline, so a log write that does not return must not
// hold it.
func TestSignedInDuringABlockedLogWrite(t *testing.T) {
	b := newBao(t, accept("tok-1"))
	entered, release := make(chan struct{}), make(chan struct{})
	s, err := NewSignIn(SignInConfig{Address: b.srv.URL, Mount: "kubernetes", Role: testRole, TokenFile: podFile(t, testPodToken),
		Identity: "orphanReport", Logf: func(string, ...any) { close(entered); <-release }})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.Await(ctx, 10*time.Millisecond) }()
	<-entered
	got := make(chan bool, 1)
	go func() { got <- s.SignedIn() }()
	select {
	case ok := <-got:
		if !ok {
			t.Error("not signed in once the token is held")
		}
	case <-time.After(5 * time.Second):
		t.Error("SignedIn waits for the log write")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestSignInRequest(t *testing.T) {
	b := newBao(t, accept("tok-1"))
	s, log := newTestSignIn(t, b.srv.URL, "team/bw", podFile(t, testPodToken+"\n"))
	if s.SignedIn() {
		t.Fatal("signed in before any sign-in")
	}
	r := reportWith(t, b.srv.URL, s)
	for range 2 {
		if _, err := r.Clusters(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if logins, calls := b.counts(); logins != 1 || calls != 2 {
		t.Fatalf("%d sign-ins and %d calls, want 1 and 2", logins, calls)
	}
	if got := b.logins[0]; got["role"] != testRole || got["jwt"] != testPodToken || len(got) != 2 {
		t.Fatalf("the login body does not hold exactly the role and the pod token: %d fields", len(got))
	}
	if b.loginNs[0] != "team/bw" {
		t.Fatalf("login namespace %q", b.loginNs[0])
	}
	if !s.SignedIn() {
		t.Fatal("not signed in after a sign-in")
	}
	want := "openbao sign-in: identity=orphanReport role=bw-test mount=kubernetes status=200 class=signed-in"
	if got := log.all(); len(got) != 1 || got[0] != want {
		t.Fatalf("%d log lines, want one line %q", len(got), want)
	}
}

func TestRefusedCallSignsInAndRepeatsOnce(t *testing.T) {
	b := newBao(t, accept("tok-2"))
	s, _ := newTestSignIn(t, b.srv.URL, "", podFile(t, testPodToken))
	if _, err := reportWith(t, b.srv.URL, s).Clusters(context.Background()); err != nil {
		t.Fatal(err)
	}
	if logins, calls := b.counts(); logins != 2 || calls != 2 {
		t.Fatalf("%d sign-ins and %d calls, want 2 and 2", logins, calls)
	}
}

// A policy refusal cannot be told from a dead token (§16.49): sent twice, one sign-in between.
func TestRefusedTwiceIsDenied(t *testing.T) {
	b := newBao(t, accept())
	s, _ := newTestSignIn(t, b.srv.URL, "", podFile(t, testPodToken))
	await(t, s)
	_, err := reportWith(t, b.srv.URL, s).Clusters(context.Background())
	if !errors.Is(err, ErrDenied) {
		t.Fatalf("%v, want ErrDenied", err)
	}
	if logins, calls := b.counts(); logins != 2 || calls != 2 {
		t.Fatalf("%d sign-ins and %d calls, want 2 and 2", logins, calls)
	}
}

// A refused create is repeated inside the client, with the same body, before the caller sees an
// error.
func TestRefusedCreateIsRepeated(t *testing.T) {
	b := newBao(t, func(w http.ResponseWriter, tok string) {
		if tok != "tok-2" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		io.WriteString(w, `{"data":{"version":1}}`)
	})
	s, _ := newTestSignIn(t, b.srv.URL, "", podFile(t, testPodToken))
	c, err := newClient(b.srv.URL, "", s)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.do(context.Background(), http.MethodPost, "/v1/secret/data/x", []byte(`{"options":{"cas":0}}`), true); err != nil {
		t.Fatal(err)
	}
	if len(b.calls) != 2 || string(b.calls[0].body) != `{"options":{"cas":0}}` || string(b.calls[1].body) != string(b.calls[0].body) {
		t.Fatalf("%d calls, or the repeat's body differs", len(b.calls))
	}
}

func TestOtherFailuresAreNotRepeated(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusNotFound, http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusServiceUnavailable} {
		b := newBao(t, func(w http.ResponseWriter, _ string) { w.WriteHeader(status) })
		s, _ := newTestSignIn(t, b.srv.URL, "", podFile(t, testPodToken))
		reportWith(t, b.srv.URL, s).Clusters(context.Background())
		if logins, calls := b.counts(); logins != 1 || calls != 1 {
			t.Errorf("status %d: %d sign-ins and %d calls, want 1 and 1", status, logins, calls)
		}
	}
}

// Concurrent calls refused on one token share one sign-in.
func TestConcurrentRefusalsShareOneSignIn(t *testing.T) {
	const n = 8
	var refused sync.WaitGroup
	refused.Add(n)
	b := newBao(t, func(w http.ResponseWriter, tok string) {
		if tok == "tok-1" {
			// Every call holds tok-1 before any of them is refused.
			refused.Done()
			refused.Wait()
			w.WriteHeader(http.StatusForbidden)
			return
		}
		io.WriteString(w, `{"data":{"keys":[]}}`)
	})
	s, _ := newTestSignIn(t, b.srv.URL, "", podFile(t, testPodToken))
	await(t, s)
	r := reportWith(t, b.srv.URL, s)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			if _, err := r.Clusters(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if logins, calls := b.counts(); logins != 2 || calls != 2*n {
		t.Fatalf("%d sign-ins and %d calls, want 2 and %d", logins, calls, 2*n)
	}
}

func TestFailedSignInClasses(t *testing.T) {
	for _, c := range []struct {
		name   string
		status int
		body   string
		kind   error
		class  string
	}{
		{"no such role", 400, "", ErrDenied, "status=400 class=denied"},
		{"wrong binding", 403, "", ErrDenied, "status=403 class=denied"},
		{"sealed", 503, "", ErrUnavailable, "status=503 class=unavailable"},
		{"server error", 500, "", ErrUnavailable, "status=500 class=unavailable"},
		{"no token in the answer", 0, `{"auth":{}}`, ErrUnavailable, "status=200 class=unavailable"},
		{"token outside ASCII", 0, `{"auth":{"client_token":"a b"}}`, ErrUnavailable, "status=200 class=unavailable"},
		{"not JSON", 0, `<html>`, ErrUnavailable, "status=200 class=unavailable"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBao(t, accept("tok-9"))
			b.loginStatus, b.loginBody = c.status, c.body
			s, log := newTestSignIn(t, b.srv.URL, "", podFile(t, testPodToken))
			r := reportWith(t, b.srv.URL, s)
			for range 2 {
				_, err := r.Clusters(context.Background())
				if !errors.Is(err, c.kind) {
					t.Fatalf("%v, want %v", err, c.kind)
				}
				if strings.Contains(err.Error(), testPodToken) || strings.Contains(err.Error(), "server text") {
					t.Fatal("the error quotes a token or server text")
				}
			}
			if _, calls := b.counts(); calls != 0 {
				t.Fatalf("%d calls without a token", calls)
			}
			// Two failures of one outcome are one line.
			if got := log.all(); len(got) != 1 || !strings.HasSuffix(got[0], c.class) || strings.Contains(got[0], testPodToken) {
				t.Fatalf("%d log lines, want one ending %q with no token", len(got), c.class)
			}
		})
	}
}

func TestNoAnswerIsUnavailable(t *testing.T) {
	s, log := newTestSignIn(t, "http://127.0.0.1:1", "", podFile(t, testPodToken))
	_, err := reportWith(t, "http://127.0.0.1:1", s).Clusters(context.Background())
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("%v, want ErrUnavailable", err)
	}
	if got := log.all(); len(got) != 1 || !strings.HasSuffix(got[0], "status=0 class=unavailable") {
		t.Fatalf("%d log lines, want one ending status=0 class=unavailable", len(got))
	}
}

// A 403 whose sign-in then fails takes the sign-in's class, and the call is not repeated.
func TestRefusedCallWithoutANewToken(t *testing.T) {
	for _, c := range []struct {
		status int
		kind   error
		answer classify.Answer
	}{
		{400, ErrDenied, classify.Answer{Status: 403}},
		{503, ErrUnavailable, classify.Answer{Status: 503}},
		{500, ErrUnavailable, classify.Answer{Status: 503}},
	} {
		b := newBao(t, accept())
		s, _ := newTestSignIn(t, b.srv.URL, "", podFile(t, testPodToken))
		await(t, s)
		b.refuseLogin(c.status)
		if _, err := reportWith(t, b.srv.URL, s).Clusters(context.Background()); !errors.Is(err, c.kind) {
			t.Errorf("status %d: %v, want %v", c.status, err, c.kind)
		}
		m, err := NewMetadata(b.srv.URL, "", s)
		if err != nil {
			t.Fatal(err)
		}
		got := m.c.get(context.Background(), "/v1/secret/metadata/x")
		if got.Status != c.answer.Status || got.Unreachable != c.answer.Unreachable {
			t.Errorf("status %d: metadata answer %v, want %v", c.status, got, c.answer)
		}
		if _, calls := b.counts(); calls != 2 {
			t.Errorf("status %d: %d calls, want one each", c.status, calls)
		}
	}
}

// The metadata read goes the same way as every other call.
func TestMetadataSignsInAgain(t *testing.T) {
	b := newBao(t, accept("tok-2"))
	s, _ := newTestSignIn(t, b.srv.URL, "", podFile(t, testPodToken))
	m, err := NewMetadata(b.srv.URL, "", s)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.c.get(context.Background(), "/v1/secret/metadata/x"); got.Status != http.StatusOK {
		t.Fatalf("answer %v", got)
	}
}

func TestAwaitRetriesUntilSignedIn(t *testing.T) {
	b := newBao(t, accept())
	b.loginStatus = http.StatusServiceUnavailable
	s, log := newTestSignIn(t, b.srv.URL, "", podFile(t, testPodToken))
	done := make(chan error, 1)
	go func() { done <- s.Await(context.Background(), time.Millisecond) }()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		if logins, _ := b.counts(); logins >= 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no third sign-in")
		}
	}
	if s.SignedIn() {
		t.Fatal("signed in while sealed")
	}
	b.refuseLogin(0)
	select {
	case err := <-done:
		if err != nil || !s.SignedIn() {
			t.Fatalf("await: %v, signed in %v", err, s.SignedIn())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("still waiting after the unseal")
	}
	if got := log.all(); len(got) != 2 {
		t.Fatalf("%d log lines, want one per change of outcome", len(got))
	}
}

func TestAwaitEndsWithItsContext(t *testing.T) {
	s, _ := newTestSignIn(t, "http://127.0.0.1:1", "", podFile(t, testPodToken))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := s.Await(ctx, time.Hour); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("await: %v", err)
	}
}

// One caller giving up does not take the shared sign-in from the others.
func TestCancelledCallerLeavesTheSharedSignIn(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/login") {
			close(entered)
			<-release
			io.WriteString(w, `{"auth":{"client_token":"tok-1"}}`)
			return
		}
		io.WriteString(w, `{"data":{"keys":[]}}`)
	}))
	t.Cleanup(srv.Close)
	s, _ := newTestSignIn(t, srv.URL, "", podFile(t, testPodToken))
	r := reportWith(t, srv.URL, s)
	ctx, cancel := context.WithCancel(context.Background())
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { _, err := r.Clusters(ctx); first <- err }()
	<-entered
	go func() { _, err := r.Clusters(context.Background()); second <- err }()
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled caller: %v", err)
	}
	close(release)
	if err := <-second; err != nil {
		t.Fatalf("other caller: %v", err)
	}
}

// The kubelet publishes the pod token through symlinks and chooses its mode.
func TestPodTokenThroughSymlinks(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "..data_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "..data_1", "token")
	if err := os.WriteFile(file, []byte("first.pod.token\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{"..data": "..data_1", "token": "..data/token"} {
		if err := os.Symlink(to, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	b := newBao(t, accept("tok-2"))
	s, _ := newTestSignIn(t, b.srv.URL, "", filepath.Join(dir, "token"))
	await(t, s)
	// The kubelet renews the token; the next sign-in reads the file again.
	if err := os.WriteFile(file, []byte("second.pod.token"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := reportWith(t, b.srv.URL, s).Clusters(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b.logins[0]["jwt"] != "first.pod.token" || b.logins[1]["jwt"] != "second.pod.token" {
		t.Fatal("the two sign-ins did not send the file's two tokens in turn")
	}
}

func TestPodTokenFileRefusals(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"missing":   filepath.Join(dir, "none"),
		"directory": dir,
		"empty":     podFile(t, ""),
		"two lines": podFile(t, testPodToken+"\nx\n"),
		"space":     podFile(t, "a b"),
		"too large": podFile(t, strings.Repeat("a", maxTokenFile+1)),
	}
	for name, path := range cases {
		_, err := NewSignIn(SignInConfig{Address: "http://127.0.0.1:1", Mount: "kubernetes", Role: testRole, TokenFile: path, Identity: "compiler", Logf: t.Logf})
		if err == nil || !strings.Contains(err.Error(), "pod token file") || strings.Contains(err.Error(), testPodToken) {
			t.Errorf("%s: no error naming the pod token file, or one that quotes it", name)
		}
	}
}

// Once started, a pod token file that cannot be read makes the sign-in unavailable.
func TestPodTokenFileLostLater(t *testing.T) {
	b := newBao(t, accept("tok-1"))
	path := podFile(t, testPodToken)
	s, log := newTestSignIn(t, b.srv.URL, "", path)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := reportWith(t, b.srv.URL, s).Clusters(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("%v, want ErrUnavailable", err)
	}
	if logins, _ := b.counts(); logins != 0 {
		t.Fatalf("%d sign-ins without a pod token", logins)
	}
	if got := log.all(); len(got) != 1 || !strings.HasSuffix(got[0], "status=0 class=unavailable") {
		t.Fatalf("%d log lines, want one ending status=0 class=unavailable", len(got))
	}
}

// Neither token reaches a log line or an error, however the sign-in and the call end. The scan is
// shown to find a planted one.
func TestSignInKeepsTokensOutOfLogsAndErrors(t *testing.T) {
	b := newBao(t, accept("tok-1"))
	s, log := newTestSignIn(t, b.srv.URL, "", podFile(t, testPodToken))
	r := reportWith(t, b.srv.URL, s)
	var seen []string
	call := func() {
		if _, err := r.Clusters(context.Background()); err != nil {
			seen = append(seen, err.Error(), fmt.Sprintf("%+v %#v", err, err))
		}
	}
	call()
	b.mu.Lock()
	b.answer = accept()
	b.mu.Unlock()
	call()
	b.refuseLogin(403)
	call()
	b.refuseLogin(503)
	call()
	seen = append(seen, log.all()...)
	// The struct printed by reflection shows no token either. The lock orders this read after the
	// sign-in goroutine's last write.
	s.mu.Lock()
	seen = append(seen, fmt.Sprintf("%v %+v %#v", s, s, s))
	s.mu.Unlock()
	leaks := func(texts []string) bool {
		all := strings.Join(texts, "\n")
		return strings.Contains(all, testPodToken) || strings.Contains(all, "tok-")
	}
	if len(seen) < 5 {
		t.Fatalf("only %d texts to scan", len(seen))
	}
	if leaks(seen) {
		t.Fatalf("a token is in one of %d log lines, errors and printed structs", len(seen))
	}
	if !leaks(append(seen, "planted "+testPodToken)) || !leaks(append(seen, "planted tok-1")) {
		t.Fatal("the scan does not find a planted token")
	}
}
