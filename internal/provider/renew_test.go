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
