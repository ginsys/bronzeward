package api

import (
	"context"
	"time"
)

// Stopping a server (persistence-api.md §11 rule 10): once the life given to New ends, no new
// request, job or send starts, and the send in flight gets its response recorded, no longer than
// its transport deadline allows.

// recordGrace is what the record of an attempt may take past the end of life, and the record of its
// response past the attempt's transport deadline.
const recordGrace = 5 * time.Second

// stoppingRetry bounds the wait before a response record's retry once life has ended: the lease it
// otherwise waits can be longer than what the process has left.
const stoppingRetry = time.Second

// outliving is a context for work that must outlive life: it ends once life has ended, no sooner
// than least after that and not before end. While life runs only cancel ends it.
func outliving(life context.Context, end time.Time, least time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(life))
	stop := context.AfterFunc(life, func() {
		t := time.NewTimer(max(least, time.Until(end)))
		defer t.Stop()
		select {
		case <-t.C:
			cancel()
		case <-ctx.Done():
		}
	})
	return ctx, func() {
		stop()
		cancel()
	}
}

// Wait returns once the background work has ended, or ctx's error when ctx ends first. A stopping
// server waits on it before it closes the database.
func (a *API) Wait(ctx context.Context) error {
	ended := make(chan struct{})
	go func() {
		a.d.runs.Wait()
		close(ended)
	}()
	select {
	case <-ended:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
