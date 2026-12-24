package api

import (
	"context"
	"crypto/rand"
	"net"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/staging"
	"github.com/ginsys/bronzeward/internal/talos"
)

// drifter is a controller of the current epoch over le's database whose drift loop, once started,
// passes every interval, signals idle after each pass and stops when life ends.
func (le *loopEnv) drifter(t *testing.T, life context.Context, interval time.Duration, idle chan<- struct{}) *API {
	t.Helper()
	d := le.d
	d.exe, d.life, d.timers, d.runs, d.exec = le.x, life, idleLoop, &sync.WaitGroup{}, testExecution()
	d.exec.DriftInterval = interval
	d.owner = staging.Owner{ID: "a/1/" + rand.Text(), Epoch: epoch(t, le.db)}
	return le.buildWith(d, options{onDriftIdle: func() {
		select {
		case idle <- struct{}{}:
		case <-life.Done():
		}
	}})
}

// appliedIsNode gives the machine an Applied, the adopt plan's release with the stand-in node's
// configuration's digest.
func (le *loopEnv) appliedIsNode(t *testing.T) {
	t.Helper()
	digest := talos.ConfigurationDigest([]byte(standInConfig))
	mustExec(t, le.db, `UPDATE machine_state s SET applied_release = p.release, applied_digest = $3, applied_source = 'adoption',
			baseline_revision = 1
		FROM plan p WHERE s.machine = $1 AND p.id = $2`, le.machine, le.pid, digest[:])
}

// driftStarts counts the machine's drift observations begun, and those begun for no plan. One
// statement takes both, so a pass of a running loop cannot fall between the two counts.
func (le *loopEnv) driftStarts(t *testing.T) (all, planless int) {
	t.Helper()
	if err := le.db.QueryRow(`SELECT count(*), count(*) FILTER (WHERE plan IS NULL AND operation IS NULL)
		FROM observation_start WHERE machine = $1 AND purpose = 'drift'`, le.machine).Scan(&all, &planless); err != nil {
		t.Fatal(err)
	}
	return all, planless
}

// passUntil waits for passes of the loop until cond holds.
func passUntil(t *testing.T, idle <-chan struct{}, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("the drift loop did not %s", what)
		}
		waitIdle(t, idle, 1)
	}
}

// Execution and recovery §6.1, §6.5 (choice §10.36), PA §16: the drift loop observes a managed
// machine for no plan, reading its Talos access; a digest equal to Applied's opens nothing, a
// differing one opens a drift record naming that drift observation, Applied's digest and the
// observed one, and the digest returning to Applied's closes the record returned.
func TestDrifterOpensAndReturns(t *testing.T) {
	t.Parallel()
	le := newLoopEnv(t, "")
	le.appliedIsNode(t)
	life, stop := context.WithCancel(t.Context())
	idle := make(chan struct{})
	a := le.drifter(t, life, 20*time.Millisecond, idle)
	a.startDrifter()
	defer stopping(a, stop)
	waitIdle(t, idle, 1)
	if all, planless := le.driftStarts(t); all == 0 || all != planless {
		t.Fatalf("%d drift observations, %d of them for no plan", all, planless)
	}
	if n := count(t, le.db, `SELECT count(*) FROM observation o JOIN observation_start s ON s.machine = o.machine
			AND s.revision = o.basis
		WHERE o.machine = $1 AND s.purpose = 'drift' AND o.access_path = 'access/talos-ca/' || $2 AND o.access_version = 1
			AND o.access_serial IS NOT NULL AND o.access_not_after > now() AND o.configuration_digest IS NOT NULL`,
		le.machine, le.cluster); n == 0 {
		t.Fatal("no drift observation recorded the key version, certificate and digest it read")
	}
	if n := count(t, le.db, `SELECT count(*) FROM drift_record WHERE machine = $1`, le.machine); n != 0 {
		t.Fatalf("%d drift records while the node runs Applied", n)
	}

	drifted := standInConfig + "# changed out of band\n"
	le.node.SetMachineConfig(t, []byte(drifted))
	applied, observed := talos.ConfigurationDigest([]byte(standInConfig)), talos.ConfigurationDigest([]byte(drifted))
	opened := `SELECT count(*) FROM drift_record d JOIN observation_start s ON s.machine = d.machine
			JOIN observation o ON o.machine = s.machine AND o.basis = s.revision AND o.id = d.observation
		WHERE d.machine = $1 AND d.closed IS NULL AND s.purpose = 'drift' AND d.applied_digest = $2 AND d.observed_digest = $3`
	passUntil(t, idle, "open a drift record", func() bool { return count(t, le.db, opened, le.machine, applied[:], observed[:]) == 1 })

	le.node.SetMachineConfig(t, []byte(standInConfig))
	passUntil(t, idle, "close the record returned", func() bool {
		return count(t, le.db, `SELECT count(*) FROM drift_record WHERE machine = $1 AND resolution = 'returned'`, le.machine) == 1
	})
	if n := count(t, le.db, `SELECT count(*) FROM drift_record WHERE machine = $1`, le.machine); n != 1 {
		t.Fatalf("%d drift records", n)
	}
}

// The loop observes no machine that has no Applied, one whose scope an operation holds, or one
// recovery mode closes (§6.1: such a read could open nothing).
func TestDrifterSkips(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		apply bool // an approved apply-config plan of the machine, committed
		setup func(t *testing.T, le *loopEnv)
	}{
		{"no Applied", false, func(t *testing.T, le *loopEnv) {
			mustExec(t, le.db, `UPDATE machine_state SET applied_release = NULL, applied_digest = NULL, applied_source = NULL,
				baseline_revision = NULL WHERE machine = $1`, le.machine)
		}},
		{"scope held", true, func(*testing.T, *loopEnv) {}},
		{"recovery mode", false, func(t *testing.T, le *loopEnv) {
			mustExec(t, le.db, `UPDATE installation_state SET recovery_mode = true`)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var other string
			var before []func(*planEnv)
			if c.apply {
				before = append(before, func(p *planEnv) {
					other = decode[planBody](t, p.plan(p.robot, "k-apply-0123456789", applyBody(p.target.rel, p.machine, "")),
						http.StatusCreated).ID
					decode[approvalBody](t, p.approve(p.human("h-approver"), "k-approve-apply-0123", other), http.StatusCreated)
				})
			}
			le := newLoopEnv(t, "", before...)
			le.appliedIsNode(t)
			if c.apply {
				le.commitAs(t, other)
			}
			c.setup(t, le)
			life, stop := context.WithCancel(t.Context())
			idle := make(chan struct{})
			a := le.drifter(t, life, 20*time.Millisecond, idle)
			a.startDrifter()
			defer stopping(a, stop)
			waitIdle(t, idle, 3)
			if all, _ := le.driftStarts(t); all != 0 {
				t.Fatalf("%d drift observations", all)
			}
		})
	}
}

// A drift observation that reads no configuration is logged with its machine, observation and
// cause, with the error text quoted nowhere (choice §10.36), and the next pass observes again.
func TestDrifterLogsUnread(t *testing.T) {
	t.Parallel()
	le := newLoopEnv(t, "")
	le.appliedIsNode(t)
	le.env.keys.kv.mu.Lock()
	le.env.keys.kv.status["GET"] = http.StatusServiceUnavailable
	le.env.keys.kv.mu.Unlock()
	life, stop := context.WithCancel(t.Context())
	idle := make(chan struct{})
	a := le.drifter(t, life, 20*time.Millisecond, idle)
	a.startDrifter()
	defer stopping(a, stop)
	waitIdle(t, idle, 2)
	if all, _ := le.driftStarts(t); all < 2 {
		t.Fatalf("%d drift observations after two passes", all)
	}
	var obs string
	if err := le.db.QueryRow(`SELECT o.id FROM observation o JOIN observation_start s ON s.machine = o.machine AND s.revision = o.basis WHERE o.machine = $1 AND s.purpose = 'drift' ORDER BY o.revision LIMIT 1`, le.machine).Scan(&obs); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{le.machine, obs, "provider-unavailable"} {
		if !le.logged(want) {
			t.Fatalf("no log line names %q", want)
		}
	}
}

// A drift loop whose epoch is superseded ends (persistence-api.md §5.1).
func TestDrifterEpoch(t *testing.T) {
	t.Parallel()
	le := newLoopEnv(t, "")
	life, stop := context.WithCancel(t.Context())
	defer stop()
	a := le.drifter(t, life, 20*time.Millisecond, make(chan struct{}, 100))
	newEpoch(t, le.db)
	a.startDrifter()
	done := make(chan struct{})
	go func() {
		a.d.runs.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the drift loop still runs in a superseded epoch")
	}
	if !le.logged("superseded") {
		t.Fatal("no log line names the superseded epoch")
	}
}

// pass runs one drift pass of a.
func pass(t *testing.T, a *API) {
	t.Helper()
	if !a.driftPass(t.Context()) {
		t.Fatal("the drift loop would end")
	}
}

// Execution and recovery choice §10.36, PA §5.1: of two instances, one observes a machine in each
// drift interval, also where both found it before either claimed it, and the claim moves no
// revision.
func TestDrifterObservesOncePerIntervalForTheInstallation(t *testing.T) {
	t.Parallel()
	le := newLoopEnv(t, "")
	le.appliedIsNode(t)
	const interval = 3 * time.Second
	a, b := le.drifter(t, t.Context(), interval, nil), le.drifter(t, t.Context(), interval, nil)
	revision := func() int {
		return count(t, le.db, `SELECT revision FROM machine_state WHERE machine = $1`, le.machine)
	}
	before := revision()
	// Each pass waits, once it has read its candidates, until the other has read its own.
	meet := func(mine, theirs chan struct{}) func() {
		return func() {
			close(mine)
			select {
			case <-theirs:
			case <-time.After(10 * time.Second):
				t.Error("the other instance never read its candidates")
			}
		}
	}
	first, second := make(chan struct{}), make(chan struct{})
	a.o.candidatesRead, b.o.candidatesRead = meet(first, second), meet(second, first)
	done := make(chan bool)
	go func() { done <- a.driftPass(t.Context()) }()
	pass(t, b)
	select {
	case on := <-done:
		if !on {
			t.Fatal("the drift loop would end")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the other pass never ended")
	}
	a.o.candidatesRead, b.o.candidatesRead = nil, nil
	starts := func(want int, when string) {
		t.Helper()
		if all, _ := le.driftStarts(t); all != want {
			t.Fatalf("%s: %d drift observations, want %d", when, all, want)
		}
	}
	starts(1, "both at once")
	pass(t, a)
	pass(t, b)
	starts(1, "within the interval")
	time.Sleep(interval)
	pass(t, b)
	pass(t, a)
	starts(2, "an interval later")
	if after := revision(); after != before {
		t.Fatalf("the machine state's revision moved from %d to %d", before, after)
	}
}

// ER choice §10.36: the claim is dated after every lock of the start, so an interval lies between two
// starts also where one waited, on the machine's lock, on the state's row, which publication locks
// without it, or on the assignment's. The start takes them in that order (PA §5 rule 5), so while it
// waits for one it holds none of those after it.
func TestDrifterStartDatesItsClaimAfterItsLocks(t *testing.T) {
	t.Parallel()
	le := newLoopEnv(t, "")
	le.appliedIsNode(t)
	const interval = 2 * time.Second
	a := le.drifter(t, t.Context(), interval, nil)
	reached := make(chan struct{}, 1)
	a.o.candidatesRead = func() { reached <- struct{}{} }
	rows := []string{"machine WHERE id", "machine_state WHERE machine", "assignment WHERE machine"}
	for i, row := range rows {
		mustExec(t, le.db, `UPDATE machine_state SET drift_due = NULL WHERE machine = $1`, le.machine)
		tx, err := le.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		var blocker int
		if err := tx.QueryRow(`SELECT pg_backend_pid() FROM `+row+` = $1 FOR UPDATE`, le.machine).Scan(&blocker); err != nil {
			t.Fatal(err)
		}
		done := make(chan bool, 1)
		go func() { done <- a.driftPass(t.Context()) }()
		select {
		case <-reached:
		case <-time.After(10 * time.Second):
			t.Fatal("the pass never read its candidates")
		}
		waitBlockedBy(t, le.db, blocker)
		time.Sleep(interval) // the start waits longer than a claim lasts
		for _, later := range rows[i+1:] {
			if _, err := tx.Exec(`SELECT FROM `+later+` = $1 FOR UPDATE NOWAIT`, le.machine); err != nil {
				t.Fatalf("%s: %s while the start waits: %v", row, later, err)
			}
		}
		var released time.Time
		if err := le.db.QueryRow(`SELECT clock_timestamp()`).Scan(&released); err != nil {
			t.Fatal(err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Fatal("the pass never ended")
		}
		if all, _ := le.driftStarts(t); all != i+1 {
			t.Fatalf("%s: %d drift observations, want %d", row, all, i+1)
		}
		if count(t, le.db, `SELECT count(*) FROM machine_state
				WHERE machine = $1 AND drift_due >= $2::timestamptz + interval '2 seconds'`, le.machine, released) != 1 {
			t.Fatalf("%s: the claim is dated from before the wait", row)
		}
	}
}

// ER choice §10.36: a failed read is logged, and the machine is due again at its next drift time.
func TestDrifterWaitsAnIntervalAfterAFailedRead(t *testing.T) {
	t.Parallel()
	le := newLoopEnv(t, "")
	le.appliedIsNode(t)
	le.env.keys.kv.mu.Lock()
	le.env.keys.kv.status["GET"] = http.StatusServiceUnavailable
	le.env.keys.kv.mu.Unlock()
	const interval = 3 * time.Second
	a := le.drifter(t, t.Context(), interval, nil)
	pass(t, a)
	pass(t, a)
	if all, _ := le.driftStarts(t); all != 1 || !le.logged("provider-unavailable") {
		t.Fatalf("%d drift observations within an interval of the failed one", all)
	}
	time.Sleep(interval)
	pass(t, a)
	if all, _ := le.driftStarts(t); all != 2 {
		t.Fatalf("%d drift observations an interval later", all)
	}
}

// ER choice §10.36: each machine is claimed as it is reached, so a node that does not answer holds
// back only itself: another instance observes the other machines meanwhile.
func TestDrifterUnansweringMachineHoldsBackOnlyItself(t *testing.T) {
	t.Parallel()
	le := newLoopEnv(t, "")
	le.appliedIsNode(t)
	digest := talos.ConfigurationDigest([]byte(standInConfig))
	mustExec(t, le.db, `UPDATE machine_state s SET applied_release = p.release, applied_digest = $3,
			applied_source = 'adoption', baseline_revision = 1
		FROM plan p WHERE s.machine = $1 AND p.id = $2`, le.target.machine2, le.pid, digest[:])
	// The pass takes the machines in identifier order: the first one's node takes the connection and
	// says nothing, and the other's refuses it.
	machines := []string{le.machine, le.target.machine2}
	slices.Sort(machines)
	silent, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	mustExec(t, le.db, `UPDATE machine SET talos_endpoint = $2 WHERE id = $1`, machines[0], silent.Addr().String())
	mustExec(t, le.db, `UPDATE machine SET talos_endpoint = '127.0.0.1:1' WHERE id = $1`, machines[1])
	starts := func(m string) int {
		return count(t, le.db, `SELECT count(*) FROM observation_start WHERE machine = $1 AND purpose = 'drift'`, m)
	}
	a, b := le.drifter(t, t.Context(), time.Hour, nil), le.drifter(t, t.Context(), time.Hour, nil)
	held, release := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.driftPass(held)
	}()
	defer func() {
		release()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Error("the first instance's pass never ended")
		}
	}()
	for deadline := time.Now().Add(10 * time.Second); starts(machines[0]) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the first machine was never observed")
		}
	}
	pass(t, b)
	if first, second := starts(machines[0]), starts(machines[1]); first != 1 || second != 1 {
		t.Fatalf("%d and %d drift observations, want one of each", first, second)
	}
	select {
	case <-done:
		t.Fatal("the first instance's pass ended: the case proves nothing")
	default:
	}
}

// ER choice §10.36: the loop first looks one interval after it starts, then every heartbeat where
// that is shorter, so a claim another instance left is observed soon after its time.
func TestDrifterLooksEveryHeartbeat(t *testing.T) {
	t.Parallel()
	le := newLoopEnv(t, "")
	le.appliedIsNode(t)
	const interval = 4 * time.Second
	life, stop := context.WithCancel(t.Context())
	idle := make(chan struct{}, 1000)
	a := le.drifter(t, life, interval, idle)
	a.d.timers.Heartbeat = 100 * time.Millisecond
	begun := time.Now()
	// Claimed by an instance that then stopped, due between the loop's first and second interval.
	mustExec(t, le.db, `UPDATE machine_state SET drift_due = clock_timestamp() + interval '5 seconds' WHERE machine = $1`, le.machine)
	a.startDrifter()
	defer stopping(a, stop)
	observed := func() bool { all, _ := le.driftStarts(t); return all != 0 }
	for !observed() {
		if time.Since(begun) > 7*time.Second {
			t.Fatal("not observed within 2 s of its time: the loop looks once an interval")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if took := time.Since(begun); took < 5*time.Second {
		t.Fatalf("observed after %s, before the claim's time", took)
	}
}

// ER choice §10.36: where the interval is no longer than a heartbeat, a lone instance observes at
// every pass, not at every other one.
func TestDrifterObservesEveryPassAtAShortInterval(t *testing.T) {
	t.Parallel()
	le := newLoopEnv(t, "")
	le.appliedIsNode(t)
	life, stop := context.WithCancel(t.Context())
	idle := make(chan struct{}, 1000)
	a := le.drifter(t, life, time.Second, idle) // the heartbeat is an hour
	a.startDrifter()
	defer stopping(a, stop)
	waitIdle(t, idle, 2)
	if all, _ := le.driftStarts(t); all < 2 {
		t.Fatalf("%d drift observations in two passes an interval apart", all)
	}
}

// ER choice §10.36: no pass runs at startup.
func TestDrifterReadsNothingBeforeOneInterval(t *testing.T) {
	t.Parallel()
	le := newLoopEnv(t, "")
	le.appliedIsNode(t)
	life, stop := context.WithCancel(t.Context())
	idle := make(chan struct{}, 1000)
	const interval = 3 * time.Second
	a := le.drifter(t, life, interval, idle)
	a.d.timers.Heartbeat = 50 * time.Millisecond
	begun := time.Now()
	a.startDrifter()
	defer stopping(a, stop)
	for all, _ := le.driftStarts(t); all == 0; all, _ = le.driftStarts(t) {
		if time.Since(begun) > 30*time.Second {
			t.Fatal("no drift observation")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if took := time.Since(begun); took < interval {
		t.Fatalf("observed after %s, before one interval", took)
	}
}

// New starts the drift loop of a controller with an executor, at the configured interval.
func TestNewStartsDrifter(t *testing.T) {
	t.Parallel()
	le := newLoopEnv(t, "")
	le.appliedIsNode(t)
	ex := testExecution()
	ex.DriftInterval = 20 * time.Millisecond
	life, stop := context.WithCancel(t.Context())
	h := New(life, le.db, auth.NewVerifier(le.cfg, le.db, auth.Discover(le.cfg.OIDC)), le.cfg, ex, nil, nil, le.x, le.signer(), nil, 0, 0,
		&config.Ingestion{Instance: "a", Heartbeat: time.Hour, Lease: 2 * time.Hour}, epoch(t, le.db), false, nil)
	defer stopping(h, stop)
	deadline := time.Now().Add(5 * time.Second)
	for all, _ := le.driftStarts(t); all == 0; all, _ = le.driftStarts(t) {
		if time.Now().After(deadline) {
			t.Fatal("no drift observation")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
