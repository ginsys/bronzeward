package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// Stopping the server (persistence-api §11 rule 10).

// stopGrace is how long past the longest send a stopping server waits for its background work; the
// pods' stop period allows 30 s.
const stopGrace = 15 * time.Second

// signalContext ends on the first SIGINT or SIGTERM and then stops catching them, so that a second
// one ends the process at once: a stop may take as long as a send.
func signalContext() (context.Context, context.CancelFunc) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop)
	return ctx, stop
}

// listening is one server and the listener it serves.
type listening struct {
	srv *http.Server
	ln  net.Listener
}

// serveUntilStopped serves the API, and the probes where probes holds a server, until ctx ends or a
// listener fails, and stops the same way after either: end ends what runs on ctx, and the API
// server and that work are stopped within bound. The probes are answered until then, so their
// listener is closed last. The result names a listener that failed; where the other fails in the
// same instant it may go unnamed, since Serve answers ErrServerClosed once the stop has begun.
func serveUntilStopped(ctx context.Context, end context.CancelFunc, api, probes listening, wait func(context.Context) error, bound time.Duration, logf func(string, ...any)) error {
	// Serve always returns an error, so a nil one below is one not yet received.
	errc := make(chan error, 1)
	go func() { errc <- api.srv.Serve(api.ln) }()
	var probesc chan error // stays nil, and never ready, without a health listener
	if probes.srv != nil {
		probesc = make(chan error, 1)
		go func() { probesc <- probes.srv.Serve(probes.ln) }()
	}
	var served, probed error
	select {
	case served = <-errc:
	case probed = <-probesc:
	case <-ctx.Done():
	}
	end()
	err := stopServing(api.srv.Shutdown, wait, bound, logf)
	if served == nil {
		served = <-errc
	}
	if probes.srv != nil {
		_ = probes.srv.Close()
		if probed == nil {
			probed = <-probesc
		}
	}
	return errors.Join(listenerFailure("API listener", served), listenerFailure("health listener", probed), err)
}

// listenerFailure is what Serve answered, nothing where that was the server being told to stop.
func listenerFailure(name string, err error) error {
	if err == nil || errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return fmt.Errorf("%s: %w", name, err)
}

// stopServing is serve's stop: no new request, then the background work, all within bound from now.
func stopServing(shutdown, wait func(context.Context) error, bound time.Duration, logf func(string, ...any)) error {
	ctx, cancel := context.WithTimeout(context.Background(), bound)
	defer cancel()
	shut, done := context.WithTimeout(ctx, 10*time.Second)
	defer done()
	err := shutdown(shut)
	if wait(ctx) != nil {
		logf("stopping: background work still runs after %s; exiting", bound)
	}
	return err
}
