// Package server assembles the HTTP handlers. Every route of the API listener but liveness
// authenticates (persistence-api.md §10); the probes' listener (§9.5) authenticates none. Neither
// probe returns data.
package server

import (
	"context"
	"net/http"
	"time"
)

// New serves liveness without authentication and hands every other request to api, which
// authenticates it first (persistence-api.md §10). A nil api answers 404 (tests). No ServeMux
// sits in front of api: it would answer an unclean path with a redirect and `OPTIONS *` with
// its own 400, both before authentication.
func New(api http.Handler) http.Handler {
	if api == nil {
		api = http.NotFoundHandler()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/livez" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		api.ServeHTTP(w, r)
	})
}

// readyBound bounds one /readyz answer.
const readyBound = 2 * time.Second

// Health serves the probes' listener (persistence-api.md §9.5): GET and HEAD of /livez, which checks
// nothing, and of /readyz, which answers 503 unless ready returns nil. Every other request is 404.
// Nothing authenticates, reads a body or answers one.
func Health(ready func(context.Context) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probe := r.Method == http.MethodGet || r.Method == http.MethodHead
		switch {
		case probe && r.URL.Path == "/livez":
		case probe && r.URL.Path == "/readyz":
			ctx, cancel := context.WithTimeout(r.Context(), readyBound)
			defer cancel()
			if ready(ctx) != nil {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// NewHTTP returns the server for addr, serving h.
//
// ReadTimeout bounds the whole request, body included: without it, a request that declares a
// body and never sends one holds its connection while net/http drains it after the response.
// IdleTimeout bounds kept-alive connections. WriteTimeout stays unset: the event stream
// (persistence-api.md §8.3) writes for longer than any fixed bound. The general OPTIONS handler
// is disabled so `OPTIONS *` reaches the handler instead of being answered 200 without authentication.
func NewHTTP(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:                         addr,
		Handler:                      h,
		ReadHeaderTimeout:            10 * time.Second,
		ReadTimeout:                  30 * time.Second,
		IdleTimeout:                  2 * time.Minute,
		DisableGeneralOptionsHandler: true,
	}
}
