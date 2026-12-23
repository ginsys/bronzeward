package api

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/staging"
)

// replica is one serving instance over an execEnv's database, with registration timers of its
// own and its executor loop started. Its loop waits on idle after each pass.
type replica struct {
	a    *API
	idle chan struct{}
	stop func()
}

func (xe *execEnv) replica(t *testing.T, heartbeat, lease time.Duration) *replica {
	t.Helper()
	life, cancel := context.WithCancel(t.Context())
	s := &replica{idle: make(chan struct{})}
	d := xe.env.d
	d.exe, d.life, d.runs = xe.x, life, &sync.WaitGroup{}
	d.timers = config.Ingestion{Heartbeat: heartbeat, Lease: lease}
	d.owner = staging.Owner{ID: "x/1/" + rand.Text(), Epoch: epoch(t, xe.db)}
	s.a = xe.buildWith(d, options{onExecIdle: func() {
		select {
		case s.idle <- struct{}{}:
		case <-life.Done():
		}
	}})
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
	b := xe.replica(t, time.Hour, time.Hour)
	waitIdle(t, b.idle, 1)
	xe.wantUntaken(t, owner)
	b.passUntil(t, "B takes over", func() bool { return xe.ownedBy(t, b) })
	xe.wantTakenALeaseAfter(t, owner)
	if _, err := xe.a.recordAttempt(context.Background(), cm.Operation, 1); err == nil {
		t.Fatal("the lapsed owner recorded an attempt on an operation taken over")
	}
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
	b.passFor(t, 3*time.Second)
	xe.wantUntaken(t, a.a.d.owner.ID)
}

// ER §9.2: with equal timers, an outage that lapses only A moves nothing once A renews.
func TestReplicaOutageMovesNothingOnceTheOwnerRenews(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	a := xe.replica(t, 200*time.Millisecond, 2*time.Second)
	xe.sending(t, a)
	b := xe.replica(t, 200*time.Millisecond, 2*time.Second)
	waitIdle(t, b.idle, 1)
	xe.lapse(t, a.a.d.owner.ID)
	b.passFor(t, 4*time.Second)
	xe.wantUntaken(t, a.a.d.owner.ID)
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
	b.pass(t)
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

// PA §5.1: a renewal attempt is abandoned after one heartbeat, and a later one renews.
func TestReplicaAbandonsAHungRenewal(t *testing.T) {
	t.Parallel()
	xe := newExecEnv(t)
	s := xe.replica(t, 200*time.Millisecond, time.Hour)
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
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		seen += waiting("0")
		if n := waiting("1500 milliseconds"); n != 0 {
			t.Fatalf("%d renewals still waiting after 1.5 s on a 200 ms heartbeat", n)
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
