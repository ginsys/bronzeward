package provider

// What the connection under a sign-in and its calls does with an answer that is cut, too long, late
// or followed by more than it said.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// cut answers status with a body shorter than its declared length, then closes.
func cut(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Length", "100")
	w.WriteHeader(status)
	io.WriteString(w, `{"errors":`)
}

func serveTest(t *testing.T, h http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

// A login refused with 400 or 403 is denied even when the refusal's body cannot be read.
func TestCutLoginRefusalIsDenied(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusForbidden} {
		addr := serveTest(t, func(w http.ResponseWriter, _ *http.Request) { cut(w, status) })
		s, log := newTestSignIn(t, addr, "", podFile(t, testPodToken))
		_, err := reportWith(t, addr, s).Clusters(context.Background())
		if !errors.Is(err, ErrDenied) {
			t.Errorf("status %d: %v, want ErrDenied", status, err)
		}
		if got := log.all(); len(got) != 1 || !strings.HasSuffix(got[0], fmt.Sprintf("status=%d class=denied", status)) {
			t.Errorf("status %d: %d log lines, want one ending in that status, denied", status, len(got))
		}
	}
}

// A second 403 is denied even when its body cannot be read.
func TestCutSecondRefusalIsDenied(t *testing.T) {
	var logins, calls atomic.Int32
	addr := serveTest(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/login") {
			fmt.Fprintf(w, `{"auth":{"client_token":"tok-%d"}}`, logins.Add(1))
			return
		}
		calls.Add(1)
		cut(w, http.StatusForbidden)
	})
	s, _ := newTestSignIn(t, addr, "", podFile(t, testPodToken))
	_, err := reportWith(t, addr, s).Clusters(context.Background())
	if !errors.Is(err, ErrDenied) {
		t.Fatalf("%v, want ErrDenied", err)
	}
	if logins.Load() != 2 || calls.Load() != 2 {
		t.Fatalf("%d sign-ins and %d calls, want 2 and 2", logins.Load(), calls.Load())
	}
}

// A token file has no second sign-in: a 403 whose body is cut stays no answer, as before.
func TestCutRefusalOfAFixedTokenIsUnavailable(t *testing.T) {
	addr := serveTest(t, func(w http.ResponseWriter, _ *http.Request) { cut(w, http.StatusForbidden) })
	tok := "synthetic-token"
	if _, err := reportWith(t, addr, Token{p: &tok}).Clusters(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Errorf("%v, want ErrUnavailable", err)
	}
	m, err := NewMetadata(addr, "", Token{p: &tok})
	if err != nil {
		t.Fatal(err)
	}
	if got := m.c.get(context.Background(), "/v1/secret/metadata/x"); !got.Unreachable {
		t.Errorf("metadata answered status %d, want Unreachable", got.Status)
	}
}

// A login answer over the response limit is refused, not read as far as the limit.
func TestOversizedLoginAnswerIsUnavailable(t *testing.T) {
	addr := serveTest(t, func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"auth":{"client_token":"tok-1"}}`+strings.Repeat(" ", maxResponse)+"x")
	})
	s, _ := newTestSignIn(t, addr, "", podFile(t, testPodToken))
	if _, err := reportWith(t, addr, s).Clusters(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("%v, want ErrUnavailable", err)
	}
	if s.SignedIn() {
		t.Fatal("signed in from an oversized answer")
	}
}

// Calls sent with one token share its failed sign-in too: a refusal that arrives after the sign-in
// has failed does not start another.
func TestLateRefusalSharesTheFailedSignIn(t *testing.T) {
	var logins atomic.Int32
	var refuse atomic.Bool
	late := make(chan struct{})
	var arrived sync.WaitGroup
	arrived.Add(2)
	var order atomic.Int32
	addr := serveTest(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/login") {
			n := logins.Add(1)
			if refuse.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			fmt.Fprintf(w, `{"auth":{"client_token":"tok-%d"}}`, n)
			return
		}
		// The two calls sent with tok-1 are both held before either is refused, and the second
		// refusal waits for the first call's end.
		if n := order.Add(1); n <= 2 {
			arrived.Done()
			arrived.Wait()
			if n == 2 {
				<-late
			}
		}
		w.WriteHeader(http.StatusForbidden)
	})
	s, _ := newTestSignIn(t, addr, "", podFile(t, testPodToken))
	await(t, s)
	refuse.Store(true)
	r := reportWith(t, addr, s)
	done := make(chan error, 2)
	for range 2 {
		go func() { _, err := r.Clusters(context.Background()); done <- err }()
	}
	first := <-done
	close(late)
	for _, err := range []error{first, <-done} {
		if !errors.Is(err, ErrUnavailable) {
			t.Errorf("%v, want ErrUnavailable", err)
		}
	}
	if n := logins.Load(); n != 2 {
		t.Fatalf("%d sign-ins, want the first and one more", n)
	}
	// A call made after the failure signs in again.
	refuse.Store(false)
	if _, err := r.Clusters(context.Background()); !errors.Is(err, ErrDenied) {
		t.Fatalf("%v, want ErrDenied from a handler that refuses every call", err)
	}
	if n := logins.Load(); n != 3 {
		t.Fatalf("%d sign-ins, want a third for the later call", n)
	}
}

// A read whose connection drops is not sent again below the client: only a 403 repeats a call.
func TestDroppedReadIsNotSentAgain(t *testing.T) {
	var reads atomic.Int32
	addr := serveTest(t, func(w http.ResponseWriter, _ *http.Request) {
		if reads.Add(1) == 2 {
			c, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			c.Close()
			return
		}
		io.WriteString(w, `{"data":{"keys":[]}}`)
	})
	tok := "synthetic-token"
	r := reportWith(t, addr, Token{p: &tok})
	if _, err := r.Clusters(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.Clusters(context.Background())
	if n := reads.Load(); n != 2 {
		t.Fatalf("%d requests reached the server, want 2", n)
	}
}

// lockedBuffer is a log destination safe to read while it is written.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// Bytes a server sends beyond its answer, which may echo what it was sent, reach no log: net/http
// writes them to the process log when it keeps the connection. The same exchange on a kept
// connection shows that the capture finds them.
func TestExtraServerBytesReachNoLog(t *testing.T) {
	logged, was := &lockedBuffer{}, log.Writer()
	log.SetOutput(logged)
	t.Cleanup(func() { log.SetOutput(was) })
	echoed := make(chan error, 2)
	addr := serveTest(t, func(w http.ResponseWriter, r *http.Request) {
		c, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			echoed <- err
			return
		}
		t.Cleanup(func() { c.Close() })
		const body = `{"data":{"keys":[]}}`
		fmt.Fprintf(rw, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n%s", len(body), body)
		if err := rw.Flush(); err != nil {
			echoed <- err
			return
		}
		// Late enough for the client to have read the answer and, if it keeps the connection, to
		// have put it aside. A client that keeps none has closed it, so this write may fail.
		time.Sleep(50 * time.Millisecond)
		fmt.Fprintf(rw, "echo %s", r.Header.Get("X-Vault-Token"))
		rw.Flush()
		echoed <- nil
	})
	exchange := func(tok string, keep bool) {
		t.Helper()
		r := reportWith(t, addr, Token{p: &tok})
		if keep {
			r.c.http.Transport.(*http.Transport).DisableKeepAlives = false
		}
		if _, err := r.Clusters(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := <-echoed; err != nil {
			t.Fatal(err)
		}
	}
	found := func(tok string, wait time.Duration) bool {
		for deadline := time.Now().Add(wait); ; time.Sleep(10 * time.Millisecond) {
			if strings.Contains(logged.String(), tok) {
				return true
			}
			if time.Now().After(deadline) {
				return false
			}
		}
	}
	exchange("synthetic-echoed-token", false)
	exchange("synthetic-control-token", true)
	if !found("synthetic-control-token", 5*time.Second) {
		t.Fatal("the capture does not find the bytes a kept connection logs")
	}
	if found("synthetic-echoed-token", 0) {
		t.Fatal("the echoed token is in the process log")
	}
}
