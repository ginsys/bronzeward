package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Stopping a server (persistence-api.md §11 rule 10, evidence 7).

// signal stops s as SIGTERM does and answers a channel closed once its background work has ended.
func (s *replica) signal() <-chan struct{} {
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		s.stop()
	}()
	return ended
}

// endsWithin fails unless ended closes within d.
func endsWithin(t *testing.T, ended <-chan struct{}, d time.Duration) {
	t.Helper()
	select {
	case <-ended:
	case <-time.After(d):
		t.Fatalf("the background work did not end within %s", d)
	}
}

// stillRuns fails when ended closes within d.
func stillRuns(t *testing.T, ended <-chan struct{}, d time.Duration) {
	t.Helper()
	select {
	case <-ended:
		t.Fatal("the background work ended with a send in flight")
	case <-time.After(d):
	}
}

func (xe *execEnv) responses(t *testing.T, class string) int {
	t.Helper()
	return count(t, xe.db, `SELECT count(*) FROM attempt_response r JOIN attempt a ON a.id = r.attempt
		WHERE a.plan = $1 AND r.class = $2`, xe.pid, class)
}

// A loop ended by a superseded epoch leaves the process renewing until the signal.
func TestSupersededLoopKeepsRenewing(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	s := xe.replica(t, 500*time.Millisecond, time.Hour)
	waitIdle(t, s.idle, 1)
	newEpoch(t, xe.db)
	s.a.wakeExecutor()
	for ended := false; !ended; { // a pass under way may still end; the next one ends the loop
		select {
		case <-s.idle:
		case <-time.After(2 * time.Second):
			ended = true
		}
	}
	xe.lapse(t, s.a.d.owner.ID)
	for deadline := time.Now().Add(10 * time.Second); count(t, xe.db,
		`SELECT count(*) FROM instance WHERE id = $1 AND expires_at > clock_timestamp()`, s.a.d.owner.ID) != 1; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the registration is renewed no longer")
		}
	}
}

// A wait ends with its context while a loop that ignores its own still runs.
func TestWaitEndsWithItsContext(t *testing.T) {
	t.Parallel()
	a := &API{d: deps{runs: &sync.WaitGroup{}}}
	a.d.runs.Add(1)
	defer a.d.runs.Done()
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := a.Wait(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("wait: %v", err)
	}
}

// Once stopping, a response record that lost its connection is retried within the stop's bound,
// not a lease later.
func TestStopRetriesTheResponseRecordWithinItsBound(t *testing.T) {
	t.Parallel()
	for name, waiting := range map[string]bool{"lost after the signal": false, "the signal during the wait": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			xe := newExecEnv(t)
			var once atomic.Bool
			lost := make(chan struct{})
			s := xe.replica(t, time.Hour, time.Hour, options{commit: func(tx *sql.Tx) error {
				var response bool
				if err := tx.QueryRow(`SELECT EXISTS (SELECT FROM attempt_response)`).Scan(&response); err != nil || !response ||
					!once.CompareAndSwap(false, true) {
					return tx.Commit()
				}
				_ = tx.Rollback()
				close(lost)
				return fmt.Errorf("the connection closed: %w", driver.ErrBadConn)
			}})
			release := xe.sending(t, s)
			var ended <-chan struct{}
			if waiting {
				release()
				<-lost
				ended = s.signal()
			} else {
				ended = s.signal()
				stillRuns(t, ended, 200*time.Millisecond)
				release()
			}
			endsWithin(t, ended, 20*time.Second)
			if n := xe.responses(t, "accepted"); n != 1 {
				t.Fatalf("%d accepted responses recorded, want 1", n)
			}
		})
	}
}

// A server stopped with a send in flight records its response, and takes no completion
// observation: the operation is left verifying for the next owner.
func TestStopRecordsTheSendInFlight(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	s := xe.replica(t, time.Hour, time.Hour)
	release := xe.sending(t, s)
	ended := s.signal()
	stillRuns(t, ended, time.Second)
	release()
	endsWithin(t, ended, 30*time.Second)
	if n := xe.responses(t, "accepted"); n != 1 {
		t.Fatalf("%d accepted responses recorded, want 1", n)
	}
	if st := xe.opState(t); st != "verifying" {
		t.Fatalf("the operation is %s, want verifying", st)
	}
	if n := count(t, xe.db, `SELECT count(*) FROM observation_start WHERE machine = $1 AND purpose = 'completion'`, xe.machine); n != 0 {
		t.Fatalf("%d completion observations started after the signal", n)
	}
}

// A send that is never answered holds the stop to the attempt's transport deadline and no longer,
// and what it came to is recorded.
func TestStopEndsAtTheSendsDeadline(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	mustExec(t, xe.db, `ALTER TABLE plan DISABLE TRIGGER immutable_rows`)
	mustExec(t, xe.db, `UPDATE plan SET transport_deadline = interval '4 seconds' WHERE id = $1`, xe.pid)
	mustExec(t, xe.db, `ALTER TABLE plan ENABLE TRIGGER immutable_rows`)
	s := xe.replica(t, time.Hour, time.Hour)
	xe.sending(t, s)
	endsWithin(t, s.signal(), 30*time.Second)
	if n := count(t, xe.db, `SELECT count(*) FROM attempt WHERE plan = $1
		AND clock_timestamp() BETWEEN transport_deadline AND transport_deadline + interval '5 seconds'`, xe.pid); n != 1 {
		t.Fatal("the stop did not end at the attempt's transport deadline")
	}
	if n := xe.responses(t, "transport"); n != 1 {
		t.Fatalf("%d transport responses recorded, want 1", n)
	}
}

// A request already open when the signal came claims no new job: nothing of it is committed.
func TestStopRefusesANewJob(t *testing.T) {
	t.Parallel()
	ie := newIngestEnv(t, options{})
	author := ie.human("h-importer")
	life, stop := context.WithCancel(t.Context())
	d := ie.d
	d.life = life
	a := ie.buildWith(d, ie.captured)
	stop()
	rec := ie.do(a, ingestCall(author, key, ie.etag, ie.body(nil)))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if claims, ops := ie.rowCounts(t); claims != 0 || ops != 0 || len(ie.runs()) != 0 {
		t.Fatalf("%d claims, %d operations, %d jobs after the signal", claims, ops, len(ie.runs()))
	}
}

// The signal is checked before the attempt is recorded: past it nothing is recorded and nothing
// is sent.
func TestStopBeforeTheAttemptSendsNothing(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	cm := xe.committedBy(t)
	life, stop := context.WithCancel(t.Context())
	stop()
	err := xe.a.attemptAndSend(life, cm.Operation, 1, xe.machine, xe.pid, useTime{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("an attempt after the signal: %v", err)
	}
	if n := xe.entries(t, "attempt") + len(xe.node.AppliedRequests()); n != 0 {
		t.Fatalf("%d attempts and requests after the signal", n)
	}
}

// An attempt whose record is committing when the signal comes is a send in flight: it is
// recorded, sent and answered.
func TestStopDuringTheAttemptRecordStillSends(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	life, stop := context.WithCancel(t.Context())
	idle := make(chan struct{})
	signalled := false // the executor loop's goroutine alone commits an attempt
	a := xe.executor(t, life, idle, options{commit: func(tx *sql.Tx) error {
		var n int
		if !signalled && tx.QueryRow(`SELECT count(*) FROM attempt`).Scan(&n) == nil && n > 0 {
			signalled = true
			stop()
		}
		return tx.Commit()
	}})
	a.startExecutor()
	t.Cleanup(func() { stopping(a, stop) })
	waitIdle(t, idle, 1)
	xe.approveThrough(t, a)
	for deadline := time.After(30 * time.Second); life.Err() == nil; {
		a.wakeExecutor()
		select {
		case <-idle:
		case <-life.Done():
		case <-deadline:
			t.Fatal("no attempt was recorded")
		}
	}
	stopping(a, stop)
	if n := len(xe.node.AppliedRequests()); n != 1 {
		t.Fatalf("%d requests reached the node, want 1", n)
	}
	if n := xe.responses(t, "accepted"); n != 1 {
		t.Fatalf("%d accepted responses recorded, want 1", n)
	}
}

// The registration renews until the send in flight has its response, so that no other server takes
// the operation over while it is being sent.
func TestStopKeepsTheRegistrationUntilTheSendEnds(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	a := xe.replica(t, 500*time.Millisecond, 2*time.Second)
	release := xe.sending(t, a)
	ended := a.signal()
	b := xe.replica(t, time.Hour, time.Hour)
	waitIdle(t, b.idle, 1)
	b.passFor(t, 6*time.Second)
	if n := count(t, xe.db, `SELECT count(*) FROM instance WHERE id = $1 AND expires_at > clock_timestamp()`, a.a.d.owner.ID); n != 1 {
		t.Fatal("the registration lapsed with its send in flight")
	}
	xe.wantUntaken(t, a.a.d.owner.ID)
	release()
	endsWithin(t, ended, 30*time.Second)
	if n := xe.responses(t, "accepted"); n != 1 {
		t.Fatalf("%d accepted responses recorded, want 1", n)
	}
}
