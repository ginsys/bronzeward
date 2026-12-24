package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// persistence-api.md §9.5: /livez checks nothing, /readyz answers 204 only when the server is ready,
// within one bound, and every other path or method is 404. No answer has a body.
func TestHealth(t *testing.T) {
	ask := func(method, path string, ready func(context.Context) error) int {
		t.Helper()
		w := httptest.NewRecorder()
		Health(ready).ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Body.Len() != 0 {
			t.Errorf("%s %s: a body %q", method, path, w.Body)
		}
		return w.Code
	}
	var left time.Duration
	passes := func(ctx context.Context) error {
		deadline, _ := ctx.Deadline()
		left = time.Until(deadline)
		return nil
	}
	fails := func(context.Context) error { return errors.New("no") }
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		if got := ask(method, "/livez", fails); got != http.StatusNoContent {
			t.Errorf("%s /livez while unready: %d", method, got)
		}
		if got := ask(method, "/readyz", passes); got != http.StatusNoContent {
			t.Errorf("%s /readyz: %d", method, got)
		}
		if got := ask(method, "/readyz", fails); got != http.StatusServiceUnavailable {
			t.Errorf("%s /readyz while unready: %d", method, got)
		}
	}
	if left <= time.Second || left > 2*time.Second {
		t.Errorf("%v left to answer, want just under 2s", left)
	}
	hangs := func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Second):
			t.Error("the readiness check's context never ends")
			return nil
		}
	}
	if got := ask(http.MethodGet, "/readyz", hangs); got != http.StatusServiceUnavailable {
		t.Errorf("/readyz on a check that hangs: %d", got)
	}
	asked := func(context.Context) error { t.Error("/livez asked whether the server is ready"); return nil }
	ask(http.MethodGet, "/livez", asked)

	// /livez answers while a readiness check, held by the test, is under way.
	entered, release := make(chan struct{}), make(chan struct{})
	h := Health(func(context.Context) error { close(entered); <-release; return nil })
	get := func(path string) <-chan int {
		code := make(chan int, 1)
		go func() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
			code <- w.Code
		}()
		return code
	}
	readyz := get("/readyz")
	select {
	case <-entered:
	case got := <-readyz:
		t.Fatalf("/readyz answered %d without asking", got)
	case <-time.After(10 * time.Second):
		t.Fatal("/readyz never asked whether the server is ready")
	}
	select {
	case got := <-get("/livez"):
		if got != http.StatusNoContent {
			t.Errorf("/livez during a readiness check: %d", got)
		}
	case <-time.After(10 * time.Second):
		t.Error("/livez waits for the readiness check")
	}
	close(release)
	select {
	case got := <-readyz:
		if got != http.StatusNoContent {
			t.Errorf("/readyz once ready: %d", got)
		}
	case <-time.After(10 * time.Second):
		t.Error("/readyz never answered")
	}
	for _, c := range [][2]string{
		{http.MethodPost, "/livez"}, {http.MethodPost, "/readyz"}, {http.MethodOptions, "*"},
		{http.MethodGet, "/"}, {http.MethodGet, "/readyz/"}, {http.MethodGet, "//livez"}, {http.MethodGet, "/api/v1/server"},
	} {
		if got := ask(c[0], c[1], passes); got != http.StatusNotFound {
			t.Errorf("%s %s: %d", c[0], c[1], got)
		}
	}
}
