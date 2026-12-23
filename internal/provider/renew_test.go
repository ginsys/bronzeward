package provider

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// replaceToken puts token in path by rename, as compilation.md §1.1.1 asks of an operator.
func replaceToken(t *testing.T, path, token string, mode os.FileMode) {
	t.Helper()
	next := path + ".new"
	if err := os.WriteFile(next, []byte(token+"\n"), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(next, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, path); err != nil {
		t.Fatal(err)
	}
}

// newFileTokenAt is a FileToken over a new file holding token, and the lines it logs.
func newFileTokenAt(t *testing.T, addr, token string) (*FileToken, *signLog) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	replaceToken(t, path, token, 0o600)
	log := &signLog{}
	f, err := NewFileToken(FileTokenConfig{Address: addr, Identity: "executor", Path: path, Logf: log.logf})
	if err != nil {
		t.Fatal(err)
	}
	return f, log
}

// Half the remaining lifetime, at least a second and at most an hour; after a check that failed, a
// minute or half the remaining lifetime if sooner; a minute once the expiry has passed.
func TestNextCheck(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		left   time.Duration // 0: no expiry
		failed bool
		want   time.Duration
	}{
		{0, false, time.Hour},
		{0, true, time.Minute},
		{768 * time.Hour, false, time.Hour},
		{10 * time.Second, false, 5 * time.Second},
		{time.Second, false, time.Second},
		{768 * time.Hour, true, time.Minute},
		{10 * time.Second, true, 5 * time.Second},
		{time.Millisecond, true, time.Second},
		{-time.Second, false, time.Minute},
		{-time.Second, true, time.Minute},
	} {
		var expiry time.Time
		if c.left != 0 {
			expiry = now.Add(c.left)
		}
		if got := nextCheck(now, expiry, c.failed); got != c.want {
			t.Errorf("nextCheck(left %s, failed %t) = %s, want %s", c.left, c.failed, got, c.want)
		}
	}
}

// Calls refused at the same time share one read of the file, and are not repeated when it holds the
// token they were refused with.
func TestRefusedCallsShareOneRead(t *testing.T) {
	const calls = 4
	var arrived sync.WaitGroup
	arrived.Add(calls)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		arrived.Done()
		arrived.Wait()
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(srv.Close)
	f, _ := newFileTokenAt(t, srv.URL, testToken)
	var reads atomic.Int32
	f.readFile = func(path string) (Token, error) {
		reads.Add(1)
		// Long enough for every refused call to be waiting for this read.
		time.Sleep(500 * time.Millisecond)
		return ReadTokenFile(path)
	}
	c, err := newClient(srv.URL, "", f)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range calls {
		wg.Go(func() {
			if _, err := c.do(t.Context(), http.MethodGet, "/v1/transit/keys/k", nil, false); !errors.Is(err, ErrDenied) {
				t.Errorf("%v, want ErrDenied", err)
			}
		})
	}
	wg.Wait()
	if requests.Load() != calls || reads.Load() != 1 {
		t.Errorf("%d requests and %d reads, want %d and 1", requests.Load(), reads.Load(), calls)
	}
}

// renewingServer answers every lookup and renewal as for a periodic token of an hour, and names
// each request on the channel it returns. A lookup of the token held waits until release is closed.
func renewingServer(t *testing.T, held string, release <-chan struct{}) (string, <-chan string) {
	t.Helper()
	seen := make(chan string, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("X-Vault-Token")
		seen <- r.URL.Path + " " + token
		if r.URL.Path == "/v1/auth/token/renew-self" {
			io.WriteString(w, `{"auth":{"lease_duration":3600}}`)
			return
		}
		if token == held {
			select {
			case <-release:
			case <-r.Context().Done(): // a test that failed before release still closes the server
			}
		}
		io.WriteString(w, `{"data":{"ttl":3600,"expire_time":"2099-01-01T00:00:00Z","renewable":true,"period":3600,"creation_ttl":3600}}`)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, seen
}

func nextRequest(t *testing.T, seen <-chan string) string {
	t.Helper()
	select {
	case r := <-seen:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("no request within 5s")
		return ""
	}
}

// A token replaced while it is being looked up is not renewed, and the check that finds this leaves
// the new token to the wake-up the replacement sent, not to a second one of its own.
func TestReplacedWhileLookingUp(t *testing.T) {
	const next = testToken + "-next"
	release := make(chan struct{})
	addr, seen := renewingServer(t, testToken, release)
	f, _ := newFileTokenAt(t, addr, testToken)
	refused := f.held()
	waited := make(chan time.Duration, 1)
	go func() {
		wait, _ := f.check(t.Context())
		waited <- wait
	}()
	nextRequest(t, seen) // the old token's lookup, now held
	replaceToken(t, f.cfg.Path, next, 0o600)
	if _, err := f.replace(t.Context(), refused, time.Now()); err != nil {
		t.Fatal(err)
	}
	close(release)
	if wait := <-waited; wait < minCheckWait {
		t.Errorf("the overtaken check asks for the next after %s, want at least %s", wait, minCheckWait)
	}
	if len(seen) != 0 {
		t.Errorf("after the replacement the old token was used: %s", <-seen)
	}
}

// Run checks a token that a refused call took up at once, not at the old token's next check.
func TestRunChecksAReplacedToken(t *testing.T) {
	const next = testToken + "-next"
	addr, seen := renewingServer(t, "", nil)
	f, _ := newFileTokenAt(t, addr, testToken)
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.Run(t.Context())
	}()
	t.Cleanup(func() { <-done })
	nextRequest(t, seen)
	nextRequest(t, seen)
	refused := f.held()
	replaceToken(t, f.cfg.Path, next, 0o600)
	if _, err := f.replace(t.Context(), refused, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/v1/auth/token/lookup-self " + next, "/v1/auth/token/renew-self " + next} {
		if got := nextRequest(t, seen); got != want {
			t.Errorf("request %q, want %q", got, want)
		}
	}
}

// A check that sees a replacement consumes its wake-up, so Run does not check the token again.
func TestCheckConsumesTheWakeUp(t *testing.T) {
	addr, _ := renewingServer(t, "", nil)
	f, _ := newFileTokenAt(t, addr, testToken)
	refused := f.held()
	replaceToken(t, f.cfg.Path, testToken+"-next", 0o600)
	if _, err := f.replace(t.Context(), refused, time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(f.taken) != 1 {
		t.Fatal("the replacement sent no wake-up")
	}
	if err := f.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(f.taken) != 0 {
		t.Error("the wake-up outlives the check that saw its token")
	}
}

// The status line is written with no lock a call needs: a log that blocks delays no call.
func TestStatusLineHoldsNoLock(t *testing.T) {
	addr, _ := renewingServer(t, "", nil)
	f, _ := newFileTokenAt(t, addr, testToken)
	logged := make(chan struct{})
	f.cfg.Logf = func(string, ...any) {
		f.held() // what every call does first
		close(logged)
	}
	go func() { _ = f.Check(t.Context()) }()
	select {
	case <-logged:
	case <-time.After(5 * time.Second):
		t.Fatal("writing the line blocks a call")
	}
}

// A 403 whose file cannot be read keeps the call's own answer, and one whose body is cut keeps that
// read error, as with a fixed token (additions to the plan: no file error replaces the answer).
func TestRefusedCallKeepsItsAnswer(t *testing.T) {
	var cut atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cut.Load() {
			w.Header().Set("Content-Length", "100")
		}
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{}`)
	}))
	t.Cleanup(srv.Close)
	f, _ := newFileTokenAt(t, srv.URL, testToken)
	c, err := newClient(srv.URL, "", f)
	if err != nil {
		t.Fatal(err)
	}
	var reads atomic.Int32
	f.readFile = func(path string) (Token, error) {
		reads.Add(1)
		return ReadTokenFile(path)
	}
	call := func() error {
		_, err := c.do(t.Context(), http.MethodGet, "/v1/transit/keys/k", nil, false)
		return err
	}
	cut.Store(true)
	if err := call(); !errors.Is(err, ErrUnavailable) {
		t.Errorf("a cut 403: %v, want the read error", err)
	}
	cut.Store(false)
	if err := os.Chmod(f.cfg.Path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := call(); !errors.Is(err, ErrDenied) {
		t.Errorf("an unreadable file: %v, want the call's ErrDenied", err)
	}
	if reads.Load() != 2 {
		t.Errorf("%d reads, want one for each refused call", reads.Load())
	}
}
