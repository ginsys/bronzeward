package main

import (
	"context"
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

// stopServing is serve's stop on a signal: no new request, then the background work, all within
// bound from now.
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
