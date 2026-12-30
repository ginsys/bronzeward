package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/database"
	"github.com/ginsys/bronzeward/internal/dbtest"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/migrate"
	"github.com/ginsys/bronzeward/internal/staging"
	"github.com/jackc/pgx/v5/pgconn"
)

// replica is one serving instance over an execEnv's database, with registration timers of its
// own and its executor loop started. Its loop waits on idle after each pass.
type replica struct {
	a    *API
	idle chan struct{}
	stop func()
}

func (xe *execEnv) replica(t *testing.T, heartbeat, lease time.Duration, hooks ...options) *replica {
	t.Helper()
	life, cancel := context.WithCancel(t.Context())
	s := &replica{idle: make(chan struct{})}
	d := xe.env.d
	d.exe, d.life, d.runs = xe.x, life, &sync.WaitGroup{}
	d.timers = config.Ingestion{Heartbeat: heartbeat, Lease: lease}
	d.owner = staging.Owner{ID: "x/1/" + rand.Text(), Epoch: epoch(t, xe.db)}
	o := append(hooks, options{})[0]
	o.onExecIdle = func() {
		select {
		case s.idle <- struct{}{}:
		case <-life.Done():
		}
	}
	s.a = xe.buildWith(d, o)
	s.stop = sync.OnceFunc(func() { stopping(s.a, cancel) })
	t.Cleanup(s.stop)
	s.a.startExecutor()
	return s
}

// pass runs s's loop until a pass that began after this call has ended.
func (s *replica) pass(t *testing.T) {
	t.Helper()
	passEnds(t, s.a, s.idle)
	passEnds(t, s.a, s.idle)
}

// passUntil passes s's loop until cond holds.
func (s *replica) passUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !cond(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never reached: %s", what)
		}
		s.pass(t)
	}
}

// passFor keeps passing s's loop for d.
func (s *replica) passFor(t *testing.T, d time.Duration) {
	t.Helper()
	for deadline := time.Now().Add(d); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		s.pass(t)
	}
}

// registerAs inserts the registration of an owner that is not running here: its lease, and its
// expiry at the database's time plus in.
func (e *env) registerAs(t *testing.T, owner string, lease, in time.Duration) {
	t.Helper()
	mustExec(t, e.db, `INSERT INTO instance (id, lease, expires_at)
		VALUES ($1, $2::bigint * interval '1 microsecond', clock_timestamp() + $3::bigint * interval '1 microsecond')`,
		owner, lease.Microseconds(), in.Microseconds())
}

// lapse makes each owner's registration expire now, as an outage longer than its lease would.
func (xe *execEnv) lapse(t *testing.T, owners ...string) {
	t.Helper()
	for _, o := range owners {
		mustExec(t, xe.db, `UPDATE instance SET expires_at = clock_timestamp() WHERE id = $1`, o)
	}
}

func (xe *execEnv) ownedBy(t *testing.T, s *replica) bool {
	t.Helper()
	return count(t, xe.db, `SELECT count(*) FROM operation WHERE plan = $1 AND owner = $2`, xe.pid, s.a.d.owner.ID) == 1
}

// wantUntaken is an operation still its first owner's, with no ownership transition.
func (xe *execEnv) wantUntaken(t *testing.T, owner string) {
	t.Helper()
	if n := count(t, xe.db, `SELECT count(*) FROM operation WHERE plan = $1 AND owner = $2 AND owner_gen = 1`, xe.pid, owner); n != 1 ||
		xe.entries(t, "ownership-transition") != 0 {
		t.Fatalf("the operation was taken from its owner (%d still its at generation 1)", n)
	}
}

// wantTakenALeaseAfter is one automatic takeover, made no sooner than the owner's lease after the
// expiry its registration still records.
func (xe *execEnv) wantTakenALeaseAfter(t *testing.T, owner string) {
	t.Helper()
	if n := count(t, xe.db, `SELECT count(*) FROM machine_event e JOIN instance i ON i.id = $2
		WHERE e.machine = $1 AND e.kind = 'ownership-transition' AND e.entry->>'from' = $2
			AND e.entry->>'reason' = 'owner-lapsed' AND e.at - i.expires_at >= i.lease`, xe.machine, owner); n != 1 {
		t.Fatalf("%d takeovers as owner-lapsed one lease after the expiry", n)
	}
}

// committedBy commits xe's plan under xe.a, an owner with no registration and no loop.
func (xe *execEnv) committedBy(t *testing.T) committed {
	t.Helper()
	xe.ready(t)
	cm, err := xe.a.commitPlan(context.Background(), xe.pid)
	if err != nil {
		t.Fatal(err)
	}
	return cm
}

// sending approves the plan through s and waits until its apply is held at the node.
func (xe *execEnv) sending(t *testing.T, s *replica) (release func()) {
	t.Helper()
	arrived, release := xe.node.HoldApply(t)
	t.Cleanup(release)
	waitIdle(t, s.idle, 1)
	xe.approveThrough(t, s.a)
	// The approval and the apply start wake the loop apart, so a pass may end between them.
	for deadline := time.After(30 * time.Second); ; {
		select {
		case <-arrived:
			return release
		case <-s.idle:
		case <-deadline:
			t.Fatal("no apply reached the node")
		}
	}
}

// ER §9.2: B starts and restarts while A holds an apply with its send blocked. B takes nothing and
// A completes.
func TestReplicaStartTakesNothingFromALiveOwner(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	a := xe.replica(t, time.Hour, time.Hour)
	release := xe.sending(t, a)
	for range 2 {
		b := xe.replica(t, time.Hour, time.Hour)
		waitIdle(t, b.idle, 1)
		b.pass(t)
		b.stop()
	}
	xe.wantUntaken(t, a.a.d.owner.ID)
	release()
	until(t, a.a, a.idle, "A completes", func() bool { return xe.opState(t) == "completed" })
	if n := len(xe.node.AppliedRequests()); n != 1 {
		t.Fatalf("%d requests", n)
	}
}

// ER §9.2: A stops renewing during a send. B takes over only after A has been lapsed for one of
// A's leases, the operation unresolved and its attempt unaccounted; the response A then records
// accounts for the attempt and leaves the operation B's.
func TestReplicaTakesOverOneLeaseAfterRenewalStops(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	a := xe.replica(t, time.Hour, 2*time.Second) // no renewal comes within the lease
	release := xe.sending(t, a)
	b := xe.replica(t, time.Hour, time.Hour)
	waitIdle(t, b.idle, 1)
	b.passUntil(t, "B takes over", func() bool { return xe.ownedBy(t, b) })
	xe.wantTakenALeaseAfter(t, a.a.d.owner.ID)
	if s := xe.opState(t); s != "unresolved" {
		t.Fatalf("the operation is %s", s)
	}
	accounted := func() int {
		return count(t, xe.db, `SELECT count(*) FROM attempt_accounting c JOIN attempt t ON t.id = c.attempt WHERE t.plan = $1`, xe.pid)
	}
	if n := accounted(); n != 0 {
		t.Fatalf("%d accountings while the send is held", n)
	}
	release()
	for deadline := time.Now().Add(30 * time.Second); accounted() != 1; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the old owner's response did not account for its attempt")
		}
	}
	if !xe.ownedBy(t, b) {
		t.Fatal("the late response moved the operation from its new owner")
	}
}

// ER §9.2: A stops after the commitment and before the attempt. B takes over a lease later,
// classifies it safe to retry and sends once; A, lapsed but running, has its attempt refused and
// sends nothing.
func TestReplicaRetriesAnOperationStoppedBeforeItsAttempt(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	cm := xe.committedBy(t)
	owner := xe.a.d.owner.ID
	xe.registerAs(t, owner, time.Second, 0)
	held, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	b := xe.replica(t, time.Hour, time.Hour, options{candidatesRead: func() {
		var now string
		if xe.db.QueryRow(`SELECT owner FROM operation WHERE id = $1`, cm.Operation).Scan(&now) == nil && now != owner {
			once.Do(func() { close(held); <-resume }) // B has taken over and not yet acted on it
		}
	}})
	release := sync.OnceFunc(func() { close(resume) })
	t.Cleanup(release) // before b stops
	waitIdle(t, b.idle, 1)
	xe.wantUntaken(t, owner)
	deadline := time.After(30 * time.Second)
wait:
	for {
		b.a.wakeExecutor()
		select {
		case <-held:
			break wait
		case <-b.idle:
			time.Sleep(50 * time.Millisecond)
		case <-deadline:
			t.Fatal("B never took over")
		}
	}
	xe.wantTakenALeaseAfter(t, owner)
	_, err := xe.a.recordAttempt(context.Background(), cm.Operation, 1)
	var refused *attemptRefused
	if !errors.As(err, &refused) || refused.Comparison != "7" || !strings.Contains(refused.Cause, "owner token") {
		t.Fatalf("the lapsed owner's attempt on an operation taken over: %v", err)
	}
	if n := len(xe.node.AppliedRequests()); n != 0 {
		t.Fatalf("%d requests before B retried", n)
	}
	release()
	b.passUntil(t, "the operation completes", func() bool { return xe.opState(t) == "completed" })
	if n := len(xe.node.AppliedRequests()); n != 1 {
		t.Fatalf("%d requests", n)
	}
	if n := count(t, xe.db, `SELECT count(*) FROM attempt WHERE plan = $1 AND owner = $2`, xe.pid, b.a.d.owner.ID); n != 1 {
		t.Fatalf("%d attempts by B", n)
	}
	if n := count(t, xe.db, `SELECT count(*) FROM operation_classification WHERE operation = $1 AND outcome = 'safe-to-retry'`,
		cm.Operation); n != 1 {
		t.Fatalf("%d safe-to-retry classifications", n)
	}
}

// PA §5.1: a renewal that commits before B's takeover refuses it, B having seen A lapsed for a
// lease; the control, with no renewal, takes over.
func TestReplicaRenewalRefusesAPendingTakeover(t *testing.T) {
	t.Parallel()
	for name, renews := range map[string]bool{"A renews": true, "A does not (control)": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			xe := newExecEnv(t)
			xe.committedBy(t)
			owner := xe.a.d.owner.ID
			xe.registerAs(t, owner, time.Second, 0)
			b := observer(t, xe.env, &fakeExecutor{}, options{})
			xe.registerAs(t, b.d.owner.ID, time.Hour, time.Hour)
			st := &executorState{}
			var due []lapsedOperation
			for deadline := time.Now().Add(30 * time.Second); len(due) == 0; time.Sleep(50 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the lapsed owner's operation never became due")
				}
				var err error
				if due, err = b.lapsedOperations(context.Background(), st); err != nil {
					t.Fatal(err)
				}
			}
			if renews {
				if lapsed, err := xe.a.renewRegistration(context.Background()); err != nil || !lapsed {
					t.Fatalf("renewal of a lapsed registration: lapsed %t, %v", lapsed, err)
				}
			}
			err := b.takeOverLapsed(context.Background(), due[0])
			if !renews {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			var refused *outcomeRefused
			if !errors.As(err, &refused) {
				t.Fatalf("takeover after the renewal: %v", err)
			}
			xe.wantUntaken(t, owner)
		})
	}
}

// ER §9.2: an outage lapses both, and B, with a lease far shorter than A's, takes nothing from a
// running A.
func TestReplicaOutageWithShortTimersTakesNothing(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	a := xe.replica(t, time.Hour, time.Hour)
	xe.sending(t, a)
	b := xe.replica(t, 100*time.Millisecond, time.Second)
	waitIdle(t, b.idle, 1)
	xe.lapse(t, a.a.d.owner.ID, b.a.d.owner.ID)
	lapsed := xe.dbNow(t)
	b.passFor(t, 3*time.Second)
	xe.wantUntaken(t, a.a.d.owner.ID)
	// B renewed and stayed live past its own lease, so A's lease is what held it off.
	if n := count(t, xe.db, `SELECT count(*) FROM instance WHERE id = $1
		AND expires_at > $2::timestamptz + interval '2 seconds'`, b.a.d.owner.ID, lapsed); n != 1 {
		t.Fatal("B did not stay registered past its own lease")
	}
}

// ER §9.2: with equal timers, an outage that lapses only A moves nothing once A renews. B stays
// able to take over past the grace it would have waited, and does once A alone stops renewing.
func TestReplicaOutageMovesNothingOnceTheOwnerRenews(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	a := xe.replica(t, 200*time.Millisecond, 2*time.Second)
	xe.sending(t, a)
	b := xe.replica(t, 200*time.Millisecond, 2*time.Second)
	waitIdle(t, b.idle, 1)
	xe.lapse(t, a.a.d.owner.ID)
	lapsed := xe.dbNow(t)
	b.passFor(t, 4*time.Second)
	xe.wantUntaken(t, a.a.d.owner.ID)
	if n := count(t, xe.db, `SELECT count(*) FROM instance WHERE id IN ($1, $2)
		AND expires_at > $3::timestamptz + interval '4 seconds'`, a.a.d.owner.ID, b.a.d.owner.ID, lapsed); n != 2 {
		t.Fatalf("%d of the two registrations renewed past the grace", n)
	}
	a.stop()
	b.passUntil(t, "B takes over", func() bool { return xe.ownedBy(t, b) })
}

// ER §3.4: a renewed expiry discards what was seen, so a later lapse is waited out afresh.
func TestReplicaRenewalStartsTheWaitAfresh(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	xe.committedBy(t)
	owner := xe.a.d.owner.ID
	xe.registerAs(t, owner, time.Second, 0)
	b := xe.replica(t, time.Hour, time.Hour)
	waitIdle(t, b.idle, 1) // B has seen A lapsed
	if _, err := xe.a.renewRegistration(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond) // A lapses again, B having read nothing in between
	b.pass(t)
	xe.wantUntaken(t, owner)
	b.passUntil(t, "B takes over", func() bool { return xe.ownedBy(t, b) })
	xe.wantTakenALeaseAfter(t, owner)
}

// ER §3.4: an instance whose own registration is lapsed takes nothing over, not even an owner
// with no registration.
func TestReplicaWithALapsedRegistrationTakesNothing(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	b := xe.replica(t, time.Hour, time.Hour)
	waitIdle(t, b.idle, 1)
	xe.lapse(t, b.a.d.owner.ID)
	xe.committedBy(t)
	b.pass(t)
	xe.wantUntaken(t, xe.a.d.owner.ID)
	if _, err := b.a.renewRegistration(context.Background()); err != nil {
		t.Fatal(err)
	}
	b.passUntil(t, "B takes over once its registration is live", func() bool { return xe.ownedBy(t, b) })
}

// ER §9.2: one approval seen by two instances creates one operation and one send, with no refusal
// entry. Both reach the use-time check before either commits.
func TestReplicasDispatchOneApprovalOnce(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	a, b := xe.replica(t, time.Hour, time.Hour), xe.replica(t, time.Hour, time.Hour)
	waitIdle(t, a.idle, 1)
	waitIdle(t, b.idle, 1)
	var mu sync.Mutex
	arrived, both := 0, make(chan struct{})
	xe.x.mu.Lock()
	xe.x.onDecrypt = func() {
		mu.Lock()
		if arrived++; arrived == 2 {
			close(both)
		}
		mu.Unlock()
		select {
		case <-both:
		case <-time.After(10 * time.Second):
		}
	}
	xe.x.mu.Unlock()
	xe.approveThrough(t, a.a)
	b.a.wakeExecutor()
	for deadline := time.Now().Add(60 * time.Second); xe.opState(t) != "completed"; {
		if time.Now().After(deadline) {
			t.Fatalf("the operation is %q", xe.opState(t))
		}
		select {
		case <-a.idle:
		case <-b.idle:
		case <-time.After(50 * time.Millisecond):
			a.a.wakeExecutor()
			b.a.wakeExecutor()
		}
	}
	// Each ends a pass begun after the completion, so whatever the losing one wrote is in.
	a.pass(t)
	b.pass(t)
	mu.Lock()
	defer mu.Unlock()
	if arrived < 2 {
		t.Fatal("only one instance took the plan up: the case proves nothing")
	}
	if n := count(t, xe.db, `SELECT count(*) FROM operation WHERE plan = $1`, xe.pid); n != 1 || len(xe.node.AppliedRequests()) != 1 {
		t.Fatalf("%d operations, %d requests", n, len(xe.node.AppliedRequests()))
	}
	if n := xe.entries(t, "refusal"); n != 0 {
		t.Fatalf("%d refusal entries", n)
	}
}

// ER §3.4: no executor pass runs before the registration's row exists.
func TestReplicaPassesOnlyOnceRegistered(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	tx, err := xe.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	mustExec(t, tx, `LOCK TABLE instance IN EXCLUSIVE MODE`) // reads pass, the insert waits
	s := xe.replica(t, 200*time.Millisecond, time.Hour)
	select {
	case <-s.idle:
		t.Fatal("a pass ended before the instance could register")
	case <-time.After(time.Second):
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s.idle, 1)
	if n := count(t, xe.db, `SELECT count(*) FROM instance WHERE id = $1 AND lease = interval '1 hour'
		AND expires_at > clock_timestamp()`, s.a.d.owner.ID); n != 1 {
		t.Fatal("the instance is not registered with its own lease")
	}
}

// unguarded runs one statement with the schema's triggers and foreign keys off.
func unguarded(db *sql.DB, query string, args ...any) (err error) {
	ctx := context.Background()
	c, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() {
		_, reset := c.ExecContext(ctx, `RESET session_replication_role`)
		err = errors.Join(err, reset, c.Close())
	}()
	if _, err = c.ExecContext(ctx, `SET session_replication_role = replica`); err != nil {
		return err
	}
	_, err = c.ExecContext(ctx, query, args...)
	return err
}

// ER §3.4: a takeover whose read fails discards what was seen and ends the pass's takeovers, also
// where the operation is then found deleted. So of two that were due one is tried, and the retry,
// here long before the owner's lease has passed again, tries none.
func TestReplicaFailedTakeoverStartsTheWaitAfresh(t *testing.T) {
	t.Parallel()
	for name, deleted := range map[string]bool{"the read fails": false, "the operation is then found deleted": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			xe := newExecEnv(t)
			var fail atomic.Bool
			fail.Store(true)
			var first string
			tries := 0
			b, owner := xe.lapsedOwner(t, 2*time.Second, 0, options{takeoverLocked: func() {
				tries++
				if !fail.Load() {
					return
				}
				gone := make(chan error, 1)
				if deleted && tries == 1 {
					// It waits on the taker's row lock, so it lands once the database ends that transaction.
					go func() { gone <- unguarded(xe.db, `DELETE FROM operation WHERE id = $1`, first) }()
				} else {
					gone <- nil
				}
				time.Sleep(time.Second) // idle past the bound: the database ends the transaction
				if err := <-gone; err != nil {
					t.Error(err)
				}
			}})
			// A second due operation of the same owner, on a machine and cluster of its own.
			if err := unguarded(xe.db, `INSERT INTO operation (id, kind, state, epoch, owner, owner_gen, owner_epoch,
				created_at, plan, machine, cluster) SELECT $1, kind, state, epoch, owner, owner_gen, owner_epoch,
				created_at, $2, $3, $4 FROM operation WHERE plan = $5`,
				id.New(id.Operation), id.New(id.Plan), id.New(id.Machine), id.New(id.Cluster), xe.pid); err != nil {
				t.Fatal(err)
			}
			if err := xe.db.QueryRow(`SELECT id FROM operation WHERE kind = 'apply-config'
				ORDER BY created_at, id LIMIT 1`).Scan(&first); err != nil {
				t.Fatal(err)
			}
			b.d.timers.Heartbeat = 200 * time.Millisecond
			b.d.timers.Lease = 10 * time.Millisecond
			st := &executorState{retry: map[string]time.Time{}, ended: map[string]bool{}}
			for deadline := time.Now().Add(30 * time.Second); tries == 0; time.Sleep(50 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("no takeover was tried")
				}
				b.executorPass(t.Context(), st)
			}
			if tries != 1 {
				t.Fatalf("%d takeovers tried in the pass whose read failed", tries)
			}
			fail.Store(false)
			time.Sleep(50 * time.Millisecond)
			b.executorPass(t.Context(), st)
			if tries != 1 {
				t.Fatalf("%d takeovers tried before a fresh wait", tries)
			}
			if n := count(t, xe.db, `SELECT count(*) FROM operation WHERE owner <> $1 OR owner_gen <> 1`, owner); n != 0 {
				t.Fatalf("%d operations taken from their owner", n)
			}
		})
	}
}

// ER §3.4: a takeover that keeps failing holds back no other. It is tried after those that have
// not failed, and not while an owner that had lapsed when it failed is still being waited out,
// whose wait each failure would start afresh.
func TestReplicaFailingTakeoverDoesNotHoldBackTheNext(t *testing.T) {
	t.Parallel()
	for name, unregistered := range map[string]bool{"of the same owner": false, "of an owner with no registration": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			xe := newExecEnv(t)
			logs := &logLines{}
			b, owner := xe.lapsedOwner(t, time.Second, 0, options{logf: logs.add})
			if unregistered {
				owner = "gone" // due at once, with nothing to wait for
			}
			// An older operation on a machine that is not there: its takeover always fails.
			broken := id.New(id.Operation)
			if err := unguarded(xe.db, `INSERT INTO operation (id, kind, state, epoch, owner, owner_gen, owner_epoch,
				created_at, plan, machine, cluster) SELECT $1, kind, state, epoch, $6, owner_gen, owner_epoch,
				created_at - interval '1 hour', $2, $3, $4 FROM operation WHERE plan = $5`,
				broken, id.New(id.Plan), id.New(id.Machine), id.New(id.Cluster), xe.pid, owner); err != nil {
				t.Fatal(err)
			}
			b.d.timers.Lease = 10 * time.Millisecond // the retry delay, over long before the fresh sight is due
			st := &executorState{retry: map[string]time.Time{}, ended: map[string]bool{}}
			taken := func() bool {
				return count(t, xe.db, `SELECT count(*) FROM operation WHERE plan = $1 AND owner = $2`, xe.pid, b.d.owner.ID) == 1
			}
			for deadline := time.Now().Add(20 * time.Second); !taken(); time.Sleep(50 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("the operation behind the failing one was never taken: %q", logs.all())
				}
				b.executorPass(t.Context(), st)
			}
			if !slices.ContainsFunc(logs.all(), func(l string) bool { return strings.HasPrefix(l, "takeover of "+broken+": ") }) {
				t.Fatalf("no line names the failed takeover: %q", logs.all())
			}
		})
	}
}

// ER §3.4: a failed takeover waits only for the owners that had lapsed when it failed, so that
// owners lapsing one after another cannot keep it from being tried again.
func TestReplicaFailedTakeoverIgnoresALaterLapse(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	logs := &logLines{}
	b, owner := xe.lapsedOwner(t, time.Second, 0, options{logf: logs.add})
	// Its only operation is on a machine that is not there, so its takeover always fails.
	if err := unguarded(xe.db, `UPDATE operation SET owner = 'gone', machine = $1, cluster = $2 WHERE plan = $3`,
		id.New(id.Machine), id.New(id.Cluster), xe.pid); err != nil {
		t.Fatal(err)
	}
	b.d.timers.Lease = 10 * time.Millisecond
	st := &executorState{retry: map[string]time.Time{}, ended: map[string]bool{}}
	tries := func() (n int) {
		for _, l := range logs.all() {
			if strings.HasPrefix(l, "takeover of ") {
				n++
			}
		}
		return n
	}
	b.executorPass(t.Context(), st)
	if tries() != 1 {
		t.Fatalf("the takeover was not tried once: %q", logs.all())
	}
	// The failure's time can be late by the read's wait: the lapse is induced once the database's
	// clock is past it.
	var failed time.Time
	for _, at := range st.failed {
		failed = at
	}
	if failed.IsZero() {
		t.Fatal("no failure was recorded")
	}
	for deadline := time.Now().Add(10 * time.Second); count(t, xe.db, `SELECT count(*) WHERE clock_timestamp() > $1`, failed) == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the database's clock never passed the failure's time")
		}
	}
	// The other owner lapses after that failure, and its wait, an hour, outlasts the test.
	if _, err := xe.db.Exec(`UPDATE instance SET lease = interval '1 hour', expires_at = clock_timestamp() WHERE id = $1`, owner); err != nil {
		t.Fatal(err)
	}
	if err := unguarded(xe.db, `INSERT INTO operation (id, kind, state, epoch, owner, owner_gen, owner_epoch,
		created_at, plan, machine, cluster) SELECT $1, kind, state, epoch, $2, owner_gen, owner_epoch,
		created_at, $3, $4, $5 FROM operation WHERE plan = $6`,
		id.New(id.Operation), owner, id.New(id.Plan), id.New(id.Machine), id.New(id.Cluster), xe.pid); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	b.executorPass(t.Context(), st)
	if tries() != 2 {
		t.Fatalf("an owner that lapsed after the failure held the retry back: %q", logs.all())
	}
}

// ER §3.4: a takeover's failure is timed where it returns, so an owner that lapses while the
// failure is being reported lapsed after it and does not hold the retry.
func TestReplicaFailedTakeoverIsTimedWhereItReturns(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	logs := &logLines{}
	var lapse func() // run once, while the failure is reported
	b, owner := xe.lapsedOwner(t, time.Second, 0, options{logf: func(format string, args ...any) {
		logs.add(format, args...)
		if lapse != nil && strings.HasPrefix(fmt.Sprintf(format, args...), "takeover of ") {
			lapse()
			lapse = nil
		}
	}})
	if _, err := xe.db.Exec(`UPDATE instance SET lease = interval '1 hour', expires_at = clock_timestamp() + interval '1 hour'
		WHERE id = $1`, owner); err != nil {
		t.Fatal(err)
	}
	// The owner keeps one operation; the other, of an owner with no registration on a machine that is
	// not there, is due at once and always fails.
	if err := unguarded(xe.db, `INSERT INTO operation (id, kind, state, epoch, owner, owner_gen, owner_epoch,
		created_at, plan, machine, cluster) SELECT $1, kind, state, epoch, 'gone', owner_gen, owner_epoch,
		created_at, $2, $3, $4 FROM operation WHERE plan = $5`,
		id.New(id.Operation), id.New(id.Plan), id.New(id.Machine), id.New(id.Cluster), xe.pid); err != nil {
		t.Fatal(err)
	}
	lapse = func() {
		time.Sleep(time.Second) // far longer than the estimate of the failure's time can be late by
		if _, err := xe.db.Exec(`UPDATE instance SET expires_at = clock_timestamp() WHERE id = $1`, owner); err != nil {
			t.Error(err)
		}
		time.Sleep(time.Second) // and a time read after the report is as far past the lapse
	}
	b.d.timers.Lease = 10 * time.Millisecond
	st := &executorState{retry: map[string]time.Time{}, ended: map[string]bool{}}
	b.executorPass(t.Context(), st)
	time.Sleep(50 * time.Millisecond) // the retry delay, which runs from after the report, is over
	b.executorPass(t.Context(), st)
	if st.waitedFrom.IsZero() {
		t.Fatal("no owner is waited out: the case proves nothing")
	}
	if n := len(slices.DeleteFunc(logs.all(), func(l string) bool { return !strings.HasPrefix(l, "takeover of ") })); n != 2 {
		t.Fatalf("%d takeovers tried, want the failed one again: %q", n, logs.all())
	}
}

// A failed takeover is remembered while the read of the other servers' operations still returns its
// operation, due or not, and forgotten once it does not.
func TestReplicaForgetsAFailedTakeoverOfAnOperationNoLongerRead(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	b, _ := xe.lapsedOwner(t, time.Second, 0, options{})
	// Its only operation is on a machine that is not there, so its takeover always fails.
	if err := unguarded(xe.db, `UPDATE operation SET owner = 'gone', machine = $1, cluster = $2 WHERE plan = $3`,
		id.New(id.Machine), id.New(id.Cluster), xe.pid); err != nil {
		t.Fatal(err)
	}
	var op string
	if err := xe.db.QueryRow(`SELECT id FROM operation WHERE plan = $1`, xe.pid).Scan(&op); err != nil {
		t.Fatal(err)
	}
	st := &executorState{retry: map[string]time.Time{}, ended: map[string]bool{}}
	remembered := func() bool {
		_, retry := st.retry[takeoverKey+op]
		_, failed := st.failed[op]
		if retry != failed {
			t.Fatalf("one entry without the other: retry %v, failed %v", retry, failed)
		}
		return retry
	}
	b.executorPass(t.Context(), st)
	if !remembered() {
		t.Fatal("the takeover did not fail: the case proves nothing")
	}
	xe.registerAs(t, "gone", time.Hour, time.Hour) // listed, not due
	b.executorPass(t.Context(), st)
	if !remembered() {
		t.Fatal("forgotten while its operation is still another server's")
	}
	if err := unguarded(xe.db, `DELETE FROM operation WHERE id = $1`, op); err != nil {
		t.Fatal(err)
	}
	b.executorPass(t.Context(), st)
	if remembered() {
		t.Fatal("remembered after its operation is gone")
	}
}

// ER §3.4: an owner that lapses while a takeover is under way had lapsed when it failed, so the
// failed one is not tried while that owner is waited out: trying it would start the wait afresh.
func TestReplicaFailedTakeoverWaitsForALapseBeforeItsFailure(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	logs := &logLines{}
	var lapse func() // set for the first pass: it runs inside the takeover, before it fails
	b, owner := xe.lapsedOwner(t, time.Second, 0, options{logf: logs.add, takeoverLocked: func() {
		if lapse != nil {
			lapse()
			lapse = nil
		}
	}})
	if _, err := xe.db.Exec(`UPDATE instance SET lease = interval '1 hour', expires_at = clock_timestamp() + interval '1 hour'
		WHERE id = $1`, owner); err != nil {
		t.Fatal(err)
	}
	// The owner keeps one operation; the other, of an owner with no registration on a machine that is
	// not there, is due at once and always fails.
	if err := unguarded(xe.db, `INSERT INTO operation (id, kind, state, epoch, owner, owner_gen, owner_epoch,
		created_at, plan, machine, cluster) SELECT $1, kind, state, epoch, 'gone', owner_gen, owner_epoch,
		created_at, $2, $3, $4 FROM operation WHERE plan = $5`,
		id.New(id.Operation), id.New(id.Plan), id.New(id.Machine), id.New(id.Cluster), xe.pid); err != nil {
		t.Fatal(err)
	}
	lapse = func() {
		time.Sleep(time.Second) // a time read before the takeover is well before the lapse
		if _, err := xe.db.Exec(`UPDATE instance SET expires_at = clock_timestamp() WHERE id = $1`, owner); err != nil {
			t.Error(err)
		}
	}
	b.d.timers.Lease = 10 * time.Millisecond
	st := &executorState{retry: map[string]time.Time{}, ended: map[string]bool{}}
	b.executorPass(t.Context(), st)
	time.Sleep(50 * time.Millisecond) // the retry delay is over
	b.executorPass(t.Context(), st)
	if st.waitedFrom.IsZero() {
		t.Fatal("no owner is waited out: the case proves nothing")
	}
	tries := 0
	for _, l := range logs.all() {
		if strings.HasPrefix(l, "takeover of ") {
			tries++
		}
	}
	if tries != 1 {
		t.Fatalf("the failed takeover was tried %d times while the other owner was waited out: %q", tries, logs.all())
	}
}

// ER §3.4 and PA §11 rule 9: an update that raises the floor past a running server ends its sessions
// and admits no new one, so it renews no longer and a server still admitted takes its apply over.
func TestReplicaCutOffByMigrateIsTakenOver(t *testing.T) {
	t.Parallel()
	if dbtest.FromTemplate() {
		t.Skip("it adds the next release itself, so it needs this tree's own schema, not the template's")
	}
	xe := newExecEnv(t)
	current, err := migrate.Current()
	if err != nil {
		t.Fatal(err)
	}
	var name string
	if err := xe.db.QueryRow(`SELECT current_database()`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	dsn, err := url.Parse(os.Getenv("BW_TEST_PG_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	dsn.Path = "/" + name
	admitted, err := database.OpenAs(t.Context(), dsn.String(), current)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admitted.Close() }) // after the server that uses it has stopped
	db := xe.env.db
	xe.env.db = admitted
	a := xe.replica(t, 200*time.Millisecond, 2*time.Second)
	xe.env.db = db
	xe.sending(t, a)
	b := xe.replica(t, time.Hour, time.Hour)
	waitIdle(t, b.idle, 1)
	// Each release is a no-op migration on top of the one before, and keeps that one admitted.
	release := func(p migrate.Program) migrate.Program {
		n := len(p.Migrations)
		ms := append(slices.Clone(p.Migrations), migrate.Migration{Version: n + 1, Name: "nothing", SQL: "SELECT 1", Checksum: "test"})
		next := migrate.Program{Migrations: ms, Previous: n}
		if _, err := migrate.Update(t.Context(), xe.db, next, false); err != nil {
			t.Fatal(err)
		}
		return next
	}
	next := release(current)
	b.passFor(t, 3*time.Second)
	xe.wantUntaken(t, a.a.d.owner.ID) // one release on, the old server is still admitted
	release(next)
	b.passUntil(t, "B takes over", func() bool { return xe.ownedBy(t, b) })
	xe.wantTakenALeaseAfter(t, a.a.d.owner.ID)
	if n := count(t, xe.db, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database()
		AND application_name = $1`, current.AppName()); n != 0 {
		t.Fatalf("%d sessions of the cut-off server", n)
	}
}

// PA §5.1: a running instance whose row is gone, as a database restored under it leaves it, writes
// it again and counts that as a lapse of its own.
func TestReplicaRegistersAgainOnceItsRowIsGone(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	s := xe.replica(t, 200*time.Millisecond, time.Hour)
	waitIdle(t, s.idle, 1)
	before := s.a.lapses.Load()
	mustExec(t, xe.db, `ALTER TABLE instance DISABLE TRIGGER no_delete`) // a restore replaces the rows
	mustExec(t, xe.db, `DELETE FROM instance WHERE id = $1`, s.a.d.owner.ID)
	for deadline := time.Now().Add(10 * time.Second); count(t, xe.db, `SELECT count(*) FROM instance
		WHERE id = $1 AND lease = interval '1 hour' AND expires_at > clock_timestamp()`, s.a.d.owner.ID) != 1; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the instance did not register again")
		}
	}
	if s.a.lapses.Load() == before {
		t.Fatal("registering again did not count as a lapse")
	}
}

// PA §5.1: a renewal attempt is abandoned after one heartbeat, and a later one renews.
func TestReplicaAbandonsAHungRenewal(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	s := xe.replica(t, time.Second, time.Hour)
	waitIdle(t, s.idle, 1)
	tx, err := xe.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	mustExec(t, tx, `SELECT FROM instance WHERE id = $1 FOR UPDATE`, s.a.d.owner.ID)
	waiting := func(older string) int {
		return count(t, xe.db, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database()
			AND wait_event_type = 'Lock' AND query LIKE '%FROM instance WHERE id%FOR UPDATE%'
			AND clock_timestamp() - xact_start > $1::interval`, older)
	}
	seen := 0
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		seen += waiting("0")
		if n := waiting("1800 milliseconds"); n != 0 {
			t.Fatalf("%d renewals still waiting after 1.8 s on a 1 s heartbeat", n)
		}
	}
	if seen == 0 {
		t.Fatal("no renewal ever waited on the row: the case proves nothing")
	}
	var before time.Time
	if err := tx.QueryRow(`SELECT expires_at FROM instance WHERE id = $1`, s.a.d.owner.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); count(t, xe.db, `SELECT count(*) FROM instance WHERE id = $1 AND expires_at > $2`,
		s.a.d.owner.ID, before) != 1; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no renewal after the abandoned ones")
		}
	}
}

// ER §3.4: admin takes an operation from a live owner; the route tests no registration.
func TestReplicaAdminTakesALiveOwnersOperation(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	cm := xe.committedBy(t)
	xe.registerAs(t, xe.a.d.owner.ID, time.Hour, time.Hour)
	next := observer(t, xe.env, &fakeExecutor{}, options{})
	if w := xe.do(next, call{method: "POST", path: prefix + "/operations/" + cm.Operation + "/takeovers", token: xe.human("h-recovery"),
		key: xe.key(), body: `{"generation":1,"reason":"moving it by hand"}`}); w.Code != http.StatusCreated {
		t.Fatalf("takeover: %d %s", w.Code, w.Body)
	}
	if n := count(t, xe.db, `SELECT count(*) FROM operation WHERE id = $1 AND owner = $2 AND owner_gen = 2`, cm.Operation,
		next.d.owner.ID); n != 1 {
		t.Fatal("the admin's takeover did not move the operation")
	}
}

// lapsedOwner is xe's plan committed under xe.a, whose registration, of lease, expires in in, and b,
// an instance registered for an hour with no loop.
func (xe *execEnv) lapsedOwner(t *testing.T, lease, in time.Duration, o options) (b *API, owner string) {
	t.Helper()
	xe.committedBy(t)
	owner = xe.a.d.owner.ID
	xe.registerAs(t, owner, lease, in)
	b = observer(t, xe.env, &fakeExecutor{}, o)
	xe.registerAs(t, b.d.owner.ID, time.Hour, time.Hour)
	return b, owner
}

// dueFrom reads as b's loop does until a takeover is due.
func dueFrom(t *testing.T, b *API, st *executorState) lapsedOperation {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		due, err := b.lapsedOperations(context.Background(), st)
		if err != nil {
			t.Fatal(err)
		}
		if len(due) != 0 {
			return due[0]
		}
		if time.Now().After(deadline) {
			t.Fatal("the lapsed owner's operation never became due")
		}
	}
}

func (xe *execEnv) dbNow(t *testing.T) (now time.Time) {
	t.Helper()
	if err := xe.db.QueryRow(`SELECT clock_timestamp()`).Scan(&now); err != nil {
		t.Fatal(err)
	}
	return now
}

// ER §3.4: the wait runs from this instance's first sight of the lapse, not from the expiry: an
// owner long expired is still waited out.
func TestReplicaWaitRunsFromTheFirstSight(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	b, _ := xe.lapsedOwner(t, time.Second, -10*time.Second, options{})
	first := xe.dbNow(t)
	st := &executorState{}
	if due, err := b.lapsedOperations(context.Background(), st); err != nil || len(due) != 0 {
		t.Fatalf("%d due at first sight, %v", len(due), err)
	}
	dueFrom(t, b, st)
	if waited := xe.dbNow(t).Sub(first); waited < time.Second {
		t.Fatalf("due %s after the first sight of a 1 s lease", waited)
	}
}

// ER §3.4: this instance's own registration found lapsed discards what it has seen. Its renewal may
// come before its next pass: that neither keeps a sighting nor lets a takeover already due go.
func TestReplicaOwnLapseStartsTheWaitAfresh(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	b, owner := xe.lapsedOwner(t, time.Second, 0, options{})
	st := &executorState{}
	op := dueFrom(t, b, st)
	xe.lapse(t, b.d.owner.ID)
	if lapsed, err := b.renewRegistration(context.Background()); err != nil || !lapsed {
		t.Fatalf("renewal of a lapsed registration: lapsed %t, %v", lapsed, err)
	}
	if due, err := b.lapsedOperations(context.Background(), st); err != nil || len(due) != 0 {
		t.Errorf("%d due at once after this instance's own lapse, %v", len(due), err)
	}
	var refused *outcomeRefused
	if err := b.takeOverLapsed(context.Background(), op); !errors.As(err, &refused) {
		t.Errorf("the takeover due before the lapse: %v", err)
	}
	xe.wantUntaken(t, owner)
}

// PA §5.1: the takeover's share of the owner's row holds that owner's renewal until it commits.
func TestReplicaTakeoverHoldsOffARenewal(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	locked, resume := make(chan struct{}), make(chan struct{})
	b, _ := xe.lapsedOwner(t, time.Second, 0, options{takeoverLocked: func() { close(locked); <-resume }})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	op := dueFrom(t, b, &executorState{})
	took, renewed := make(chan error, 1), make(chan error, 1)
	go func() { took <- b.takeOverLapsed(context.Background(), op) }()
	select {
	case <-locked:
	case err := <-took:
		t.Fatalf("the takeover ended before its write: %v", err)
	}
	go func() {
		_, err := xe.a.renewRegistration(context.Background())
		renewed <- err
	}()
	for deadline := time.Now().Add(10 * time.Second); count(t, xe.db, `SELECT count(*) FROM pg_stat_activity
		WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%FROM instance WHERE id%FOR UPDATE%'`) == 0; time.Sleep(20 * time.Millisecond) {
		select {
		case err := <-renewed:
			t.Fatalf("the owner renewed between the takeover's test and its write: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the renewal neither waited nor ended")
		}
	}
	release()
	if err := <-took; err != nil {
		t.Fatal(err)
	}
	if err := <-renewed; err != nil {
		t.Fatal(err)
	}
	if n := count(t, xe.db, `SELECT count(*) FROM operation WHERE plan = $1 AND owner = $2`, xe.pid, b.d.owner.ID); n != 1 {
		t.Fatal("B did not take the operation over")
	}
}

// PA §5.1: the database ends a renewal or an automatic takeover left idle for a heartbeat, as a
// paused process leaves it, so no registration stays locked past that.
func TestReplicaIdleLockEndsAtTheDatabase(t *testing.T) {
	t.Parallel()
	for name, takes := range map[string]bool{"renewal": false, "takeover": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			xe := newExecEnv(t)
			locked, resume := make(chan struct{}), make(chan struct{})
			pause := func() { close(locked); <-resume }
			o := options{renewalLocked: pause}
			if takes {
				o = options{takeoverLocked: pause}
			}
			b, owner := xe.lapsedOwner(t, time.Second, 0, o)
			row := b.d.owner.ID
			var op lapsedOperation
			if takes {
				op, row = dueFrom(t, b, &executorState{}), owner
			}
			b.d.timers.Heartbeat = 200 * time.Millisecond
			// The release below bounds the wait loosely; the setting itself says how long.
			tx, err := xe.db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback() }()
			var set string
			if err := b.boundIdle(t.Context(), tx); err != nil {
				t.Fatal(err)
			}
			if err := tx.QueryRow(`SELECT current_setting('idle_in_transaction_session_timeout')`).Scan(&set); err != nil {
				t.Fatal(err)
			}
			if set != "200ms" {
				t.Fatalf("a transaction may stay idle for %s, the heartbeat is 200ms", set)
			}
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
			release := sync.OnceFunc(func() { close(resume) })
			defer release()
			done := make(chan error, 1)
			go func() {
				if takes {
					done <- b.takeOverLapsed(context.Background(), op)
					return
				}
				_, err := b.renewRegistration(context.Background())
				done <- err
			}()
			select {
			case <-locked:
			case err := <-done:
				t.Fatalf("the %s ended before it could be paused: %v", name, err)
			}
			// Fifteen heartbeats: room for a loaded host, none for a bound many times too long.
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			_, err = xe.db.ExecContext(ctx, `SELECT FROM instance WHERE id = $1 FOR UPDATE`, row)
			release()
			if err != nil {
				t.Fatalf("the lock of a process paused in its %s: %v", name, err)
			}
			if err := <-done; err == nil {
				t.Fatal("the paused transaction committed")
			}
		})
	}
}

// handler is New's, for a controller with an executor.
func (xe *execEnv) handler(life context.Context, sg Signer, epoch string, recovery bool) *API {
	return New(life, xe.db, auth.NewVerifier(xe.cfg, xe.db, auth.Discover(xe.cfg.OIDC)), xe.cfg, testExecution(), nil, nil,
		&fakeExecutor{}, sg, nil, 0, 0, &config.Ingestion{Instance: "a", Heartbeat: time.Second, Lease: time.Hour},
		epoch, recovery, func() {})
}

// ER §3.4: no apply-config operation is a process's before its registration exists, or another
// instance would take it at once. New answers meanwhile, and refuses the takeover an admin asks of it.
func TestReplicaTakeoverWaitsForTheRegistration(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	cm := xe.committedBy(t)
	xe.registerAs(t, xe.a.d.owner.ID, time.Hour, time.Hour)
	sg, ep := xe.signer(), epoch(t, xe.db)
	tx, err := xe.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	mustExec(t, tx, `LOCK TABLE instance IN EXCLUSIVE MODE`) // reads pass, the insert waits
	life, stop := context.WithCancel(t.Context())
	defer stop()
	built := make(chan *API, 1)
	go func() { built <- xe.handler(life, sg, ep, false) }()
	var a *API
	select {
	case a = <-built:
	case <-time.After(10 * time.Second):
		// Either releases a New that waits: the end of life, or the insert it waits for.
		stop()
		_ = tx.Rollback()
		select {
		case a = <-built:
			stopping(a, stop)
		case <-time.After(10 * time.Second):
		}
		t.Fatal("New waited for the registration")
	}
	defer stopping(a, stop)
	take := func() *httptest.ResponseRecorder {
		return xe.do(a, call{method: "POST", path: prefix + "/operations/" + cm.Operation + "/takeovers", token: xe.human("h-recovery"),
			key: xe.key(), body: `{"generation":1,"reason":"moving it by hand"}`})
	}
	if w := take(); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("a takeover before the registration: %d %s", w.Code, w.Body)
	}
	xe.wantUntaken(t, xe.a.d.owner.ID)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		w := take()
		if w.Code == http.StatusCreated {
			break
		}
		if w.Code != http.StatusServiceUnavailable || time.Now().After(deadline) {
			t.Fatalf("a takeover once the registration can be written: %d %s", w.Code, w.Body)
		}
	}
	if n := count(t, xe.db, `SELECT count(*) FROM instance WHERE id = $1`, a.d.owner.ID); n != 1 {
		t.Fatal("the new owner is not registered")
	}
}

// ER §3.4: a recovery start registers nothing, before its entry or after it.
func TestReplicaRecoveryStartRegistersNothing(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	life, stop := context.WithCancel(t.Context())
	a := xe.handler(life, xe.signer(), epoch(t, xe.db), true)
	defer stopping(a, stop)
	none := func(when string) {
		time.Sleep(2 * time.Second) // two heartbeats
		if n := count(t, xe.db, `SELECT count(*) FROM instance`); n != 0 {
			t.Fatalf("%d registrations %s the entry", n, when)
		}
	}
	none("before")
	decode[entryBody](t, xe.enter(a, "1", entryBodyText), http.StatusCreated)
	none("after")
}

// PA §5.1: one reading of the clock judges the lapse and dates the expiry, so a registration that
// expires while its renewal runs is not extended from after the lapse as though unbroken.
func TestReplicaRenewalDatesFromItsOneReading(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	a := observer(t, xe.env, &fakeExecutor{}, options{renewalLocked: func() { time.Sleep(4 * time.Second) }})
	a.d.timers.Heartbeat = time.Hour // the pause is idle time, which the database must allow
	xe.registerAs(t, a.d.owner.ID, time.Hour, 3*time.Second)
	var expiry time.Time
	if err := xe.db.QueryRow(`SELECT expires_at FROM instance WHERE id = $1`, a.d.owner.ID).Scan(&expiry); err != nil {
		t.Fatal(err)
	}
	lapsed, err := a.renewRegistration(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if lapsed {
		t.Fatal("a registration read while live is answered as lapsed")
	}
	if n := count(t, xe.db, `SELECT count(*) FROM instance WHERE id = $1 AND expires_at > $2 AND expires_at - lease < $2`,
		a.d.owner.ID, expiry); n != 1 {
		t.Fatal("not extended, or extended as unbroken from a time after it had expired")
	}
}

// A renewal whose commit is not confirmed is tried again at the next heartbeat, and its line says
// so: no run stops.
func TestReplicaRenewalNotConfirmed(t *testing.T) {
	t.Parallel()
	const heartbeat = 500 * time.Millisecond
	for _, c := range []struct {
		name, cause string
		slow        bool // the database holds the first renewal's COMMIT for two heartbeats
	}{
		{"the commit outlasts the heartbeat", "timeout: context deadline exceeded", true},
		{"the commit fails at once", "connection reset", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			xe := newExecEnv(t)
			if c.slow { // a deferred trigger runs inside COMMIT
				mustExec(t, xe.db, `CREATE SEQUENCE slow_once`)
				mustExec(t, xe.db, `CREATE FUNCTION slow_commit() RETURNS trigger LANGUAGE plpgsql AS
					$$ BEGIN IF nextval('slow_once') = 1 THEN PERFORM pg_sleep(1); END IF; RETURN NULL; END $$`)
				mustExec(t, xe.db, `CREATE CONSTRAINT TRIGGER slow_commit AFTER UPDATE ON instance
					DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION slow_commit()`)
			}
			var (
				logs   logLines
				failed atomic.Bool
				once   sync.Once
				before time.Time
			)
			renewed := make(chan struct{})
			a := observer(t, xe.env, &fakeExecutor{}, options{logf: logs.add, commit: func(tx *sql.Tx) error {
				if !c.slow && !failed.Swap(true) {
					return errors.New(c.cause)
				}
				err := tx.Commit()
				if err == nil {
					once.Do(func() { close(renewed) })
				}
				return err
			}})
			a.d.timers = config.Ingestion{Heartbeat: heartbeat, Lease: time.Hour}
			// The registration is there before the loop starts, so this expiry precedes every renewal.
			xe.registerAs(t, a.d.owner.ID, time.Hour, time.Hour)
			if err := xe.db.QueryRow(`SELECT expires_at FROM instance WHERE id = $1`, a.d.owner.ID).Scan(&before); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			t.Cleanup(func() { stopping(a, cancel) })
			a.startRegistration(ctx)
			select {
			case <-renewed:
			case <-time.After(30 * time.Second):
				t.Fatalf("no renewal after the one not confirmed: %q", logs.all())
			}
			if n := count(t, xe.db, `SELECT count(*) FROM instance WHERE id = $1 AND expires_at > $2`, a.d.owner.ID, before); n != 1 {
				t.Error("the next renewal did not extend the registration")
			}
			lines := logs.all()
			t.Logf("logged %q", lines)
			want := "instance registration: not confirmed; trying again at the next heartbeat: COMMIT: " + c.cause
			if !slices.Contains(lines, want) {
				t.Errorf("logged %q, want the line %q", lines, want)
			}
			for _, l := range lines {
				if strings.Contains(l, "the run stops") {
					t.Errorf("logged %q", l)
				}
			}
		})
	}
}

// An unconfirmed commit answers an error that is errStop and its cause, and that says of no run
// that it stops: the caller's line does, where one does.
func TestCommitErrorNamesNoRun(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	cause := &pgconn.PgError{Severity: "ERROR", Code: "40001", Message: "could not serialize access"}
	a := observer(t, xe.env, &fakeExecutor{}, options{commit: func(*sql.Tx) error { return cause }})
	err := a.attemptTx(t.Context(), func(*sql.Tx) error { return nil })
	if !errors.Is(err, errStop) || !errors.Is(err, cause) || !isSerialization(err) {
		t.Fatalf("%v is not errStop and its cause", err)
	}
	if want := "COMMIT: " + cause.Error(); err.Error() != want {
		t.Errorf("error %q, want %q", err, want)
	}
}

// The database reads the bound in whole milliseconds, zero as none, and holds no more than an int32.
func TestReplicaIdleBound(t *testing.T) {
	t.Parallel()
	for d, want := range map[time.Duration]int64{
		0: 0, 500 * time.Microsecond: 1, 1500 * time.Microsecond: 2, 5 * time.Second: 5000, 1000 * time.Hour: math.MaxInt32,
	} {
		if got := idleMillis(d); got != want {
			t.Errorf("idleMillis(%s) = %d, want %d", d, got, want)
		}
	}
}
