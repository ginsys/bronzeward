package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/talos"
	"github.com/ginsys/bronzeward/internal/talos/talostest"
)

const autoFloor = 200 * time.Millisecond

// autoEnv is an execEnv with both machines of its cluster served, each by a stand-in node holding
// standInConfig, its Applied digest. Nothing is committed, so a restore leaves no operation.
type autoEnv struct {
	*execEnv
	node2   *talostest.Node
	m2      string
	stopped string // the stop time every entry of the one restore states
}

// read records a recovery observation of machine m showing what its stand-in node holds, changed by
// change.
func (ae *autoEnv) read(t *testing.T, m string, change func(*cobs)) {
	t.Helper()
	var uuid string
	if err := ae.db.QueryRow(`SELECT smbios_uuid::text FROM machine WHERE id = $1`, m).Scan(&uuid); err != nil {
		t.Fatal(err)
	}
	digest := talos.ConfigurationDigest([]byte(standInConfig))
	own := ae.machine
	ae.machine = m
	defer func() { ae.machine = own }()
	(&attemptEnv{commitEnv: ae.commitEnv}).observed(t, func(c *cobs) {
		c.purpose, c.scope, c.resource, c.uuid, c.digest = "recovery", true, "1", uuid, digest[:]
		change(c)
	})
}

// deny lists the person who entered in a's deniedSubjects, so that a records no step.
func (ae *autoEnv) deny(t *testing.T, a *API) {
	t.Helper()
	var iss, sub string
	if err := ae.db.QueryRow(`SELECT iss, sub FROM principal WHERE id = $1`, ae.principalOf("h-recovery")).Scan(&iss,
		&sub); err != nil {
		t.Fatal(err)
	}
	a.denied = auth.NewDenied([]config.DeniedSubject{{Iss: iss, Sub: sub}})
}

func newAutoEnv(t *testing.T) *autoEnv {
	t.Helper()
	xe := newExecEnv(t)
	ae := &autoEnv{execEnv: xe, node2: talostest.Serve(t, xe.pki), m2: xe.target.machine2}
	var uuid, nodeID sql.NullString
	var cluster string
	if err := ae.db.QueryRow(`SELECT m.smbios_uuid::text, m.talos_node_id, c.talos_cluster_id FROM machine m
		JOIN cluster c ON c.id = m.cluster WHERE m.id = $1`, ae.m2).Scan(&uuid, &nodeID, &cluster); err != nil {
		t.Fatal(err)
	}
	ae.node2.SetSMBIOSUUID(t, uuid.String, uuid.Valid)
	ae.node2.SetNodeID(t, cmp.Or(nodeID.String, "node-b"))
	ae.node2.SetClusterID(t, cluster)
	ae.node2.SetMachineConfig(t, []byte(standInConfig))
	mustExec(t, ae.db, `UPDATE machine SET talos_endpoint = $2 WHERE id = $1`, ae.m2, ae.node2.Endpoint)
	ae.applied(t, ae.machine, ae.m2)
	// The fixture also holds a machine no node serves, which stays closed beside these two.
	return ae
}

// applied records each machine's Desired and Applied release, the configuration its node holds.
func (ae *autoEnv) applied(t *testing.T, machines ...string) {
	t.Helper()
	digest := talos.ConfigurationDigest([]byte(standInConfig))
	for _, m := range machines {
		mustExec(t, ae.db, `UPDATE machine_state SET desired = $2, applied_release = $2, applied_digest = $3,
			applied_source = 'adoption', baseline_revision = 1 WHERE machine = $1`, m, ae.target.rel, digest[:])
	}
}

// restored is a recovery start whose entry h-recovery recorded, every earlier instance stopped now,
// with a maximum transport deadline of one floor: what the fixtures observed is then older than the
// deadline, as what a restored database holds is. With no life given it runs no recovery loop: the
// test takes its passes.
func (ae *autoEnv) restored(t *testing.T, key string, life context.Context) *API {
	t.Helper()
	ae.env.d.exe = nil
	if life != nil {
		ae.env.d.exe, ae.env.d.life, ae.env.d.runs = ae.x, life, &sync.WaitGroup{}
	}
	ae.env.d.exec = testExecution()
	ae.env.d.exec.SettleFloor, ae.env.d.exec.MaxTransportDeadline = autoFloor, autoFloor
	var entered atomic.Int32
	r := recoveryStart(t, ae.env, &entered, options{nodeTimeout: 3 * time.Second})
	ae.stopped = cmp.Or(ae.stopped, time.Now().UTC().Format(time.RFC3339Nano))
	body := strings.Replace(entryBodyText, "2026-09-25T03:00:00Z", ae.stopped, 1)
	decode[entryBody](t, ae.enter(r, key, body), http.StatusCreated)
	r.d.exe = ae.x
	return r
}

// passes takes recovery passes on a, a settle floor apart, until done.
func (ae *autoEnv) passes(t *testing.T, a *API, what string, done func() bool) {
	t.Helper()
	for range 40 {
		if !a.recoveryReadPass(t.Context()) {
			t.Fatalf("%s: the recovery passes ended", what)
		}
		if done() {
			return
		}
		time.Sleep(autoFloor)
	}
	ae.env.mu.Lock()
	defer ae.env.mu.Unlock()
	t.Fatalf("%s: not after 40 passes; the server logged %q", what, ae.env.logs[max(0, len(ae.env.logs)-12):])
}

// more takes n further passes.
func (ae *autoEnv) more(t *testing.T, a *API, n int) {
	t.Helper()
	ae.passes(t, a, "further passes", func() bool { n--; return n <= 0 })
}

func (ae *autoEnv) scope(t *testing.T, m string) string {
	t.Helper()
	var s string
	if err := ae.db.QueryRow(`SELECT scope_state FROM machine WHERE id = $1`, m).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func (ae *autoEnv) bothIn(t *testing.T, state string) func() bool {
	return func() bool { return ae.scope(t, ae.machine) == state && ae.scope(t, ae.m2) == state }
}

func (ae *autoEnv) reads(t *testing.T, m, purpose string) int {
	t.Helper()
	return count(t, ae.db, `SELECT count(*) FROM observation_start s JOIN machine_event e ON e.machine = s.machine
		AND e.revision = s.revision WHERE s.machine = $1 AND s.purpose = $2 AND e.epoch = $3`, m, purpose, epoch(t, ae.db))
}

func (ae *autoEnv) marks(t *testing.T, m string) int {
	t.Helper()
	return count(t, ae.db, `SELECT count(*) FROM machine_event WHERE machine = $1 AND kind = 'scope-state' AND epoch = $2
		AND entry->>'cause' = 'restoration-mark'`, m, epoch(t, ae.db))
}

func (ae *autoEnv) entryAct(t *testing.T) string {
	t.Helper()
	var act string
	if err := ae.db.QueryRow(`SELECT id FROM act WHERE action = 'recovery.enter' AND epoch = $1`, epoch(t, ae.db)).Scan(&act); err != nil {
		t.Fatal(err)
	}
	return act
}

func (ae *autoEnv) decrypt(err error) {
	ae.x.mu.Lock()
	defer ae.x.mu.Unlock()
	ae.x.decryptErr = err
}

// nothingSent fails the test if a node was asked to change anything.
func (ae *autoEnv) nothingSent(t *testing.T) {
	t.Helper()
	if n := len(ae.node.AppliedRequests()) + len(ae.node2.AppliedRequests()); n != 0 {
		t.Fatalf("%d requests that change a machine after the restore", n)
	}
}

// §7.7: the one entry releases every machine that passes every check, with two servers running, each
// step recorded once under the entry's person and act and marked automatic; no further act exists and
// nothing is sent to a machine.
func TestServerReleasesAfterRestore(t *testing.T) {
	t.Parallel()
	ae := newAutoEnv(t)
	life, stop := context.WithCancel(t.Context())
	r := ae.restored(t, "auto", life)
	defer stopping(r, stop)
	other := observer(t, ae.env, ae.x, options{nodeTimeout: 3 * time.Second})
	other.startRecoveryReads()
	deadline := time.Now().Add(time.Minute)
	for !ae.bothIn(t, "released")() {
		if time.Now().After(deadline) {
			t.Fatalf("scopes %s and %s; want both released", ae.scope(t, ae.machine), ae.scope(t, ae.m2))
		}
		time.Sleep(50 * time.Millisecond)
	}
	human, act := ae.principalOf("h-recovery"), ae.entryAct(t)
	for _, m := range []string{ae.machine, ae.m2} {
		if n := count(t, ae.db, `SELECT count(*) FROM scope_accounting a JOIN scope_release r ON r.machine = a.machine AND r.epoch = a.epoch
			WHERE a.machine = $1 AND a.decided_by = $2 AND a.act = $3 AND r.released_by = $2 AND r.act = $3`, m, human, act); n != 1 {
			t.Fatalf("scope %s: no accounting and release under the entry", m)
		}
		if n := count(t, ae.db, `SELECT count(*) FROM machine_event WHERE machine = $1 AND kind = 'scope-state' AND entry->>'act' = $2
			AND entry->'automatic' = 'true'::jsonb AND entry->>'cause' IN ('post-restore-accounting', 'restoration-mark', 'release')`,
			m, act); n != 3 {
			t.Fatalf("scope %s: %d automatic entries; want accounting, mark and release once each", m, n)
		}
	}
	if n := count(t, ae.db, `SELECT count(*) FROM act WHERE action LIKE 'recovery.%' AND action <> 'recovery.enter'`); n != 0 {
		t.Fatalf("%d recovery acts beside the entry", n)
	}
	ae.nothingSent(t)
}

// restoredOp leaves the second machine with an operation the restore brings back, with an attempt
// when sent.
func (ae *autoEnv) restoredOp(t *testing.T, sent bool) {
	t.Helper()
	ae.second(t)
	ae.evidence(t, ae.plan2, nil)
	r, err := ae.a.commitPlan(context.Background(), ae.plan2)
	if err != nil {
		t.Fatal(err)
	}
	if sent {
		if _, err := ae.a.recordAttempt(context.Background(), r.Operation, 1); err != nil {
			t.Fatal(err)
		}
	}
	ae.applied(t, ae.m2)
}

// §7.7: a machine that fails one check stays closed, and the machine beside it is released in the
// pass that reads it for the second time. Where only a person can change the outcome the server
// takes no further restoration observation.
func TestServerLeavesScopeToAPerson(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		arrange func(t *testing.T, ae *autoEnv) // before the entry
		entered func(t *testing.T, ae *autoEnv) // after it, before the first pass
		state   string
		marks   int
		final   bool
		// what GET /recovery then says of the scope
		status, says string
	}{
		{name: "restored operation", status: "by-hand", says: "open operation", arrange: func(t *testing.T, ae *autoEnv) { ae.restoredOp(t, false) },
			state: "pre-restore-unaccounted"},
		{name: "unaccounted attempt", status: "by-hand", says: "may have been sent", arrange: func(t *testing.T, ae *autoEnv) { ae.restoredOp(t, true) },
			state: "pre-restore-unaccounted"},
		{name: "configuration moved", status: "by-hand", says: "restarted or was changed", state: "pre-restore-unaccounted", entered: func(t *testing.T, ae *autoEnv) {
			ae.read(t, ae.m2, func(c *cobs) { c.shift, c.resource = time.Second, "rv-before" })
		}},
		{name: "configuration moved and back", status: "by-hand", says: "restarted or was changed", state: "pre-restore-unaccounted", entered: func(t *testing.T, ae *autoEnv) {
			ae.read(t, ae.m2, func(c *cobs) { c.shift = time.Second })
			ae.read(t, ae.m2, func(c *cobs) { c.shift, c.resource = time.Second, "2" })
		}},
		{name: "another identity once", status: "by-hand", says: "another machine", state: "pre-restore-unaccounted", entered: func(t *testing.T, ae *autoEnv) {
			ae.read(t, ae.m2, func(c *cobs) { c.shift, c.uuid = time.Second, "1b5a6c1e-2f3d-4e5f-8a9b-0c1d2e3f4a5b" })
		}},
		{name: "other identity", status: "by-hand", says: "another machine", state: "pre-restore-unaccounted", arrange: func(t *testing.T, ae *autoEnv) {
			ae.node2.SetNodeID(t, "another-node-id-0123456789")
			ae.node2.SetSMBIOSUUID(t, "1b5a6c1e-2f3d-4e5f-8a9b-0c1d2e3f4a5b", true)
		}},
		// The normal restart would end the operation and still not take the machine on.
		{name: "restored operation, other identity", status: "by-hand", says: "another machine", state: "pre-restore-unaccounted",
			arrange: func(t *testing.T, ae *autoEnv) {
				ae.restoredOp(t, false)
				ae.node2.SetNodeID(t, "another-node-id-0123456789")
				ae.node2.SetSMBIOSUUID(t, "1b5a6c1e-2f3d-4e5f-8a9b-0c1d2e3f4a5b", true)
			}},
		{name: "no answer", status: "waiting", says: "has not read it", state: "pre-restore-unaccounted", arrange: func(t *testing.T, ae *autoEnv) {
			silent, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = silent.Close() })
			mustExec(t, ae.db, `UPDATE machine SET talos_endpoint = $2 WHERE id = $1`, ae.m2, silent.Addr().String())
		}},
		{name: "drift", status: "by-hand", says: "differed", state: "ready", marks: 1, final: true, arrange: func(t *testing.T, ae *autoEnv) {
			ae.node2.SetMachineConfig(t, []byte(strings.Replace(standInConfig, "  type: worker\n",
				"  type: worker\n  network:\n    hostname: elsewhere\n", 1)))
		}},
		{name: "no Applied", status: "by-hand", says: "recorded as applied", state: "ready", marks: 1, final: true, arrange: func(t *testing.T, ae *autoEnv) {
			mustExec(t, ae.db, `UPDATE machine_state SET applied_release = NULL, applied_digest = NULL, applied_source = NULL,
				baseline_revision = NULL WHERE machine = $1`, ae.m2)
		}},
		{name: "refused artifact", status: "waiting", says: "artifact", state: "blocked", marks: 1, arrange: func(t *testing.T, ae *autoEnv) {
			// ALL: the release's dependency record names the key too, by a foreign key.
			mustExec(t, ae.db, `ALTER TABLE release_machine DISABLE TRIGGER ALL`)
			mustExec(t, ae.db, `UPDATE release_machine SET key_name = 'bw-other' WHERE release = $1 AND machine = $2`, ae.target.rel, ae.m2)
			mustExec(t, ae.db, `ALTER TABLE release_machine ENABLE TRIGGER ALL`)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ae := newAutoEnv(t)
			if c.arrange != nil {
				c.arrange(t, ae)
			}
			r := ae.restored(t, "person", nil)
			if c.entered != nil {
				c.entered(t, ae)
			}
			ae.passes(t, r, "the good scope is released", func() bool {
				released := ae.scope(t, ae.machine) == "released"
				if !released && ae.reads(t, ae.machine, "recovery") >= 2 {
					t.Fatal("the good scope was not released in the pass of its second read")
				}
				return released
			})
			ae.more(t, r, 8)
			if s := ae.scope(t, ae.m2); s != c.state {
				t.Fatalf("the scope is %s; want %s", s, c.state)
			}
			if n := count(t, ae.db, `SELECT count(*) FROM scope_release WHERE machine = $1`, ae.m2); n != 0 {
				t.Fatal("the server released it")
			}
			if n := ae.marks(t, ae.m2); n != c.marks {
				t.Fatalf("%d mark entries; want %d", n, c.marks)
			}
			switch n := ae.reads(t, ae.m2, "restoration"); {
			case c.marks == 0 && n != 0:
				t.Fatalf("%d restoration observations of a scope never accounted", n)
			case c.final && n != 1:
				t.Fatalf("%d restoration observations; want the one before it was left to a person", n)
			case c.marks == 1 && !c.final && n < 2:
				t.Fatalf("%d restoration observations; want the server to try again", n)
			}
			ae.shows(t, r, ae.m2, c.status, c.says)
			ae.shows(t, r, ae.machine, "", "")
			ae.nothingSent(t)
		})
	}
}

// §7.7: a dependency that is away is tried again without end, and the server goes on by itself when
// the check passes; a mark is written only when its result changed.
func TestServerRetriesDependencies(t *testing.T) {
	t.Parallel()
	ae := newAutoEnv(t)
	r := ae.restored(t, "away", nil)
	status := func(code int) {
		ae.keys.kv.mu.Lock()
		defer ae.keys.kv.mu.Unlock()
		if code == 0 {
			delete(ae.keys.kv.status, "GET")
			return
		}
		ae.keys.kv.status["GET"] = code
	}
	status(http.StatusServiceUnavailable)
	ae.more(t, r, 4)
	if !ae.bothIn(t, "pre-restore-unaccounted")() {
		t.Fatal("a scope was accounted while no machine could be read")
	}
	ae.decrypt(provider.ErrUnavailable)
	status(0)
	ae.passes(t, r, "both are marked blocked", ae.bothIn(t, "blocked"))
	ae.more(t, r, 8)
	ae.shows(t, r, ae.m2, "waiting", "artifact")
	for _, m := range []string{ae.machine, ae.m2} {
		if marks, reads := ae.marks(t, m), ae.reads(t, m, "restoration"); marks != 1 || reads < 2 {
			t.Fatalf("scope %s: %d marks over %d restoration observations; want one mark and another try", m, marks, reads)
		}
	}
	ae.decrypt(nil)
	ae.passes(t, r, "both are released", ae.bothIn(t, "released"))
	for _, m := range []string{ae.machine, ae.m2} {
		if marks := ae.marks(t, m); marks != 2 {
			t.Fatalf("scope %s: %d marks; want the blocked one and the ready one", m, marks)
		}
	}
	ae.nothingSent(t)
}

// §7.3 step 5: an operation the restore brought back with no attempt keeps its machine closed only
// until the normal restart, whose executor ends it cancelled. The server then accounts for, marks and
// releases the machine by itself, which the recovery instance says beforehand.
func TestServerGoesOnAfterNormalRestart(t *testing.T) {
	t.Parallel()
	ae := newAutoEnv(t)
	ae.restoredOp(t, false)
	r := ae.restored(t, "normal", nil)
	ae.passes(t, r, "the good scope is released", func() bool { return ae.scope(t, ae.machine) == "released" })
	ae.more(t, r, 4)
	if s := ae.scope(t, ae.m2); s != "pre-restore-unaccounted" {
		t.Fatalf("on the recovery instance the scope is %s; want pre-restore-unaccounted", s)
	}
	ae.shows(t, r, ae.m2, "by-hand", "after a normal restart the server goes on once that operation has ended")

	life, stop := context.WithCancel(t.Context())
	idle := make(chan struct{})
	a := ae.executor(t, life, idle, options{nodeTimeout: 3 * time.Second})
	// The two loops New starts for this, and nothing drives them.
	a.startExecutor()
	a.startRecoveryReads()
	defer stopping(a, stop)
	go func() {
		for {
			select {
			case <-idle:
			case <-life.Done():
				return
			}
		}
	}()
	deadline := time.Now().Add(time.Minute)
	for ae.scope(t, ae.m2) != "released" {
		if time.Now().After(deadline) {
			t.Fatalf("the scope is %s; want released", ae.scope(t, ae.m2))
		}
		time.Sleep(50 * time.Millisecond)
	}
	if n := count(t, ae.db, `SELECT count(*) FROM operation WHERE machine = $1 AND state = 'cancelled'`, ae.m2); n != 1 {
		t.Fatalf("%d cancelled operations; want the restored one", n)
	}
	if n := count(t, ae.db, `SELECT count(*) FROM act WHERE action LIKE 'recovery.%' AND action <> 'recovery.enter'`); n != 0 {
		t.Fatalf("%d recovery acts beside the entry", n)
	}
	ae.nothingSent(t)
}

// Acceptance plan S7's variant deleting the artifact key: a scope is blocked on the release that
// names it and stays so with the executor moved to a new key. A release under the new key, selected
// as Desired, is what takes a machine out; the machine whose Desired still names the old key stays.
func TestNewKeyReleaseReleasesScope(t *testing.T) {
	t.Parallel()
	ae := newAutoEnv(t)
	r := ae.restored(t, "newkey", nil)
	ae.decrypt(errors.New("the key is deleted"))
	ae.passes(t, r, "both are marked blocked", ae.bothIn(t, "blocked"))
	ae.x.mu.Lock()
	ae.x.keyName, ae.x.decryptErr = "bw-artifact-2", nil
	ae.x.mu.Unlock()
	ae.more(t, r, 8)
	if !ae.bothIn(t, "blocked")() {
		t.Fatalf("scopes %s and %s under the old release; want both blocked", ae.scope(t, ae.machine), ae.scope(t, ae.m2))
	}
	// The environment's earlier release holds this machine and not the second one. ALL: the
	// release's dependency record names the key too, by a foreign key.
	mustExec(t, ae.db, `ALTER TABLE release_machine DISABLE TRIGGER ALL`)
	mustExec(t, ae.db, `UPDATE release_machine SET key_name = 'bw-artifact-2' WHERE release = $1 AND machine = $2`,
		ae.planEnv.applied.rel, ae.machine)
	mustExec(t, ae.db, `ALTER TABLE release_machine ENABLE TRIGGER ALL`)
	mustExec(t, ae.db, `UPDATE machine_state SET desired = $2 WHERE machine = $1`, ae.machine, ae.planEnv.applied.rel)
	ae.passes(t, r, "the machine with the new release is released", func() bool { return ae.scope(t, ae.machine) == "released" })
	if s := ae.scope(t, ae.m2); s != "blocked" {
		t.Fatalf("the scope with the old release is %s; want blocked", s)
	}
	ae.nothingSent(t)
}

// §7.7: the server acts on the entry's authority alone. Once the person who entered is revoked or
// listed in deniedSubjects it records no step, and its reads go on.
func TestServerStopsWithItsAuthority(t *testing.T) {
	t.Parallel()
	for _, how := range []string{"revoked", "denied"} {
		t.Run(how, func(t *testing.T) {
			t.Parallel()
			ae := newAutoEnv(t)
			r := ae.restored(t, how, nil)
			var id, iss, sub string
			if err := ae.db.QueryRow(`SELECT id, iss, sub FROM principal WHERE id = $1`, ae.principalOf("h-recovery")).Scan(&id, &iss,
				&sub); err != nil {
				t.Fatal(err)
			}
			if how == "revoked" {
				mustExec(t, ae.db, `UPDATE principal SET revoked = true WHERE id = $1`, id)
			} else {
				r.denied = auth.NewDenied([]config.DeniedSubject{{Iss: iss, Sub: sub}})
			}
			ae.more(t, r, 6)
			if ae.reads(t, ae.machine, "recovery") < 2 || !ae.bothIn(t, "pre-restore-unaccounted")() {
				t.Fatalf("scopes %s and %s after the authority ended", ae.scope(t, ae.machine), ae.scope(t, ae.m2))
			}
			ae.shows(t, r, ae.m2, "by-hand", "revoked")
			ae.shows(t, r, "", "by-hand", "revoked")
		})
	}
	t.Run("after accounting", func(t *testing.T) {
		t.Parallel()
		ae := newAutoEnv(t)
		ae.decrypt(provider.ErrUnavailable)
		r := ae.restored(t, "accounted", nil)
		ae.passes(t, r, "both are accounted", ae.bothIn(t, "blocked"))
		ae.deny(t, r)
		before := ae.reads(t, ae.machine, "restoration")
		ae.more(t, r, 6)
		if n := ae.reads(t, ae.machine, "restoration"); n != before {
			t.Fatalf("%d restoration observations after the authority ended", n-before)
		}
	})
}

// §7.7: a difference seen since the entry leaves the scope to a person, also once it ended.
func TestServerLeavesEndedDrift(t *testing.T) {
	t.Parallel()
	ae := newAutoEnv(t)
	ae.node2.SetMachineConfig(t, []byte(strings.Replace(standInConfig, "  type: worker\n",
		"  type: worker\n  network:\n    hostname: elsewhere\n", 1)))
	r := ae.restored(t, "ended", nil)
	ae.passes(t, r, "the drifted scope is marked", func() bool { return ae.marks(t, ae.m2) == 1 })
	ae.node2.SetMachineConfig(t, []byte(standInConfig))
	me := &markEnv{attemptEnv: &attemptEnv{commitEnv: ae.commitEnv}, x: ae.x}
	decode[scopeMarkBody](t, me.mark(r, ae.m2, "ended"), http.StatusCreated)
	ae.more(t, r, 8)
	if n := count(t, ae.db, `SELECT count(*) FROM scope_release WHERE machine = $1`, ae.m2); n != 0 {
		t.Fatal("the server released a scope that had differed")
	}
	ae.shows(t, r, ae.m2, "by-hand", "differed")
}

// §7.7: what is recorded while the server checks a machine counts: it writes no release over a
// person's newer mark or a newer read of another configuration, and goes on when a check of its own
// passes again.
func TestServerYieldsToNewerEvidence(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, state string
		during      func(t *testing.T, ae *autoEnv, r *API, m string)
	}{
		{"a person's blocked mark", "blocked", func(t *testing.T, ae *autoEnv, r *API, m string) {
			ae.decrypt(provider.ErrUnavailable)
			me := &markEnv{attemptEnv: &attemptEnv{commitEnv: ae.commitEnv}, x: ae.x}
			decode[scopeMarkBody](t, me.mark(r, m, "newer"), http.StatusCreated)
			ae.decrypt(nil)
		}},
		{"a later read of another configuration", "ready", func(t *testing.T, ae *autoEnv, _ *API, m string) {
			other := talos.ConfigurationDigest([]byte(standInConfig + "# changed out of band\n"))
			ae.read(t, m, func(c *cobs) { c.digest = other[:] })
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ae := newAutoEnv(t)
			r := ae.restored(t, "newer", nil)
			first := slices.Min([]string{ae.machine, ae.m2})
			fired := false
			ae.x.mu.Lock()
			ae.x.onDecrypt = func() {
				ae.x.mu.Lock()
				ae.x.onDecrypt = nil
				ae.x.mu.Unlock()
				c.during(t, ae, r, first)
				fired = true
			}
			ae.x.mu.Unlock()
			ae.passes(t, r, "the server checks the first scope", func() bool { return fired })
			if s := ae.scope(t, first); s != c.state {
				t.Fatalf("the scope is %s; want %s", s, c.state)
			}
			ae.passes(t, r, "both are released", ae.bothIn(t, "released"))
		})
	}
}

// §7.7: a scope whose row another transaction holds does not hold the others.
func TestServerPassesAHeldScope(t *testing.T) {
	t.Parallel()
	ae := newAutoEnv(t)
	ae.decrypt(provider.ErrUnavailable)
	r := ae.restored(t, "held", nil)
	ae.passes(t, r, "both are accounted", ae.bothIn(t, "blocked"))
	ae.decrypt(nil)
	first, other := min(ae.machine, ae.m2), max(ae.machine, ae.m2)
	held, err := ae.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback() }()
	mustExec(t, held, `SELECT FROM machine WHERE id = $1 FOR UPDATE`, first)
	next := observer(t, ae.env, ae.x, options{nodeTimeout: time.Second})
	time.Sleep(autoFloor)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	if err := next.autoRecover(ctx); err != nil {
		t.Fatalf("the pass ended with the scope held: %v", err)
	}
	if s := ae.scope(t, other); s != "released" {
		t.Fatalf("the other scope is %s; want released", s)
	}
}

// §7.7: a server that ends between two steps is resumed by the next one from the records, and a second
// entry starts over, the process of the earlier epoch deciding nothing.
func TestServerResumesAndStartsOver(t *testing.T) {
	t.Parallel()
	t.Run("restart", func(t *testing.T) {
		t.Parallel()
		ae := newAutoEnv(t)
		ae.decrypt(provider.ErrUnavailable)
		r := ae.restored(t, "restart", nil)
		ae.passes(t, r, "both are accounted", ae.bothIn(t, "blocked"))
		ae.decrypt(nil)
		next := observer(t, ae.env, ae.x, options{nodeTimeout: 3 * time.Second})
		ae.passes(t, next, "both are released by the next server", ae.bothIn(t, "released"))
		if n := count(t, ae.db, `SELECT count(*) FROM scope_accounting`); n != 2 {
			t.Fatalf("%d accountings; want one per scope", n)
		}
	})
	t.Run("second entry reads for itself", func(t *testing.T) {
		t.Parallel()
		ae := newAutoEnv(t)
		first := ae.restored(t, "earlier", nil)
		ae.deny(t, first)
		ae.passes(t, first, "two reads of each", func() bool {
			return ae.reads(t, ae.machine, "recovery") >= 2 && ae.reads(t, ae.m2, "recovery") >= 2
		})
		second := ae.restored(t, "later", nil)
		if err := second.autoRecover(t.Context()); err != nil {
			t.Fatal(err)
		}
		if n := count(t, ae.db, `SELECT count(*) FROM scope_accounting`); n != 0 {
			t.Fatalf("%d scopes accounted before the new epoch read them", n)
		}
		ae.passes(t, second, "both are released", ae.bothIn(t, "released"))
	})
	t.Run("second entry", func(t *testing.T) {
		t.Parallel()
		ae := newAutoEnv(t)
		first := ae.restored(t, "first", nil)
		ae.more(t, first, 1)
		before := epoch(t, ae.db)
		second := ae.restored(t, "second", nil)
		if first.recoveryReadPass(t.Context()) {
			t.Fatal("the process of the superseded epoch goes on")
		}
		ae.passes(t, second, "both are released", ae.bothIn(t, "released"))
		if n := count(t, ae.db, `SELECT count(*) FROM scope_accounting WHERE epoch = $1`, before); n != 0 {
			t.Fatalf("%d accountings in the superseded epoch", n)
		}
	})
}

// §7.7: a person's mark and release while the server checks the same machine wins; the server writes
// nothing over it and goes on with the other.
func TestServerLosesToAPersonsAct(t *testing.T) {
	t.Parallel()
	ae := newAutoEnv(t)
	r := ae.restored(t, "hand", nil)
	first := slices.Min([]string{ae.machine, ae.m2}) // the server takes the scopes in identifier order
	me := &markEnv{attemptEnv: &attemptEnv{commitEnv: ae.commitEnv}, x: ae.x}
	var once sync.Once
	ae.x.mu.Lock()
	ae.x.onDecrypt = func() {
		once.Do(func() {
			ae.x.mu.Lock()
			ae.x.onDecrypt = nil
			ae.x.mu.Unlock()
			decode[scopeMarkBody](t, me.mark(r, first, "hand"), http.StatusCreated)
			decode[scopeReleaseBody](t, me.release(r, first, "hand"), http.StatusCreated)
		})
	}
	ae.x.mu.Unlock()
	ae.passes(t, r, "both are released", ae.bothIn(t, "released"))
	act := ae.entryAct(t)
	if n := count(t, ae.db, `SELECT count(*) FROM scope_release WHERE machine = $1 AND act <> $2`, first, act); n != 1 {
		t.Fatal("the person's release is not the one recorded")
	}
	if n := ae.marks(t, first); n != 1 {
		t.Fatalf("%d marks of the scope a person released; want theirs alone", n)
	}
	if n := count(t, ae.db, `SELECT count(*) FROM scope_release WHERE machine <> $1 AND act = $2`, first, act); n != 1 {
		t.Fatal("the server did not release the other scope")
	}
}

// releasedByHand stands in for a person's release of every machine but those of keep.
func (ae *autoEnv) releasedByHand(t *testing.T, keep ...string) {
	t.Helper()
	mustExec(t, ae.db, `UPDATE machine SET scope_state = 'released' WHERE NOT id = ANY($1)`, append([]string{}, keep...))
}

func (ae *autoEnv) inRecovery(t *testing.T) bool {
	t.Helper()
	return count(t, ae.db, `SELECT count(*) FROM installation_state WHERE recovery_mode`) == 1
}

// §7.7: once every scope is released the server ends recovery mode, once, under the entry's person
// and act and marked automatic, with no further act and nothing sent.
func TestServerEndsRecovery(t *testing.T) {
	t.Parallel()
	ae := newAutoEnv(t)
	life, stop := context.WithCancel(t.Context())
	r := ae.restored(t, "exit", life)
	defer stopping(r, stop)
	ae.releasedByHand(t, ae.machine, ae.m2)
	other := observer(t, ae.env, ae.x, options{nodeTimeout: 3 * time.Second})
	other.startRecoveryReads()
	deadline := time.Now().Add(time.Minute)
	for ae.inRecovery(t) {
		if time.Now().After(deadline) {
			t.Fatalf("still in recovery mode, scopes %s and %s", ae.scope(t, ae.machine), ae.scope(t, ae.m2))
		}
		time.Sleep(50 * time.Millisecond)
	}
	human, act := ae.principalOf("h-recovery"), ae.entryAct(t)
	if n := count(t, ae.db, `SELECT count(*) FROM recovery_exit WHERE epoch = $1 AND exited_by = $2 AND act = $3 AND role = 'admin'
		AND facts->'automatic' = 'true'::jsonb`, epoch(t, ae.db), human, act); n != 1 {
		t.Fatal("no automatic exit under the entry")
	}
	if n := count(t, ae.db, `SELECT count(*) FROM machine m WHERE m.scope_state <> 'normal' OR NOT EXISTS (SELECT FROM machine_event e
		WHERE e.machine = m.id AND e.kind = 'scope-state' AND e.entry->>'cause' = 'exit' AND e.entry->>'act' = $1
		AND e.entry->'automatic' = 'true'::jsonb)`, act); n != 0 {
		t.Fatalf("%d scopes are not returned to normal by an automatic exit entry", n)
	}
	if n := count(t, ae.db, `SELECT count(*) FROM act WHERE action LIKE 'recovery.%' AND action <> 'recovery.enter'`); n != 0 {
		t.Fatalf("%d recovery acts beside the entry", n)
	}
	ae.nothingSent(t)
}

// §7.7: recovery mode stays while a machine is closed, and once the authority ended. With every scope
// released by hand the server ends it too.
func TestServerStaysInRecovery(t *testing.T) {
	t.Parallel()
	t.Run("a closed machine", func(t *testing.T) {
		t.Parallel()
		ae := newAutoEnv(t)
		r := ae.restored(t, "closed", nil)
		ae.passes(t, r, "both are released", ae.bothIn(t, "released"))
		ae.more(t, r, 6)
		if !ae.inRecovery(t) {
			t.Fatal("recovery mode ended over a closed machine")
		}
	})
	t.Run("authority ended", func(t *testing.T) {
		t.Parallel()
		ae := newAutoEnv(t)
		r := ae.restored(t, "unauthorized", nil)
		ae.releasedByHand(t)
		denied := r.denied
		ae.deny(t, r)
		ae.more(t, r, 3)
		if !ae.inRecovery(t) {
			t.Fatal("recovery mode ended on an authority that had ended")
		}
		// With nothing the server may write, a pass takes no lock on the installation state.
		held, err := ae.db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = held.Rollback() }()
		mustExec(t, held, `SELECT FROM installation_state FOR SHARE`)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if err := r.autoRecover(ctx); err != nil {
			t.Fatalf("a pass of an ended authority waits for the installation state: %v", err)
		}
		if err := held.Rollback(); err != nil {
			t.Fatal(err)
		}
		r.denied = denied
		ae.passes(t, r, "all released by hand, the server ends it", func() bool { return !ae.inRecovery(t) })
	})
}

// §7.7: the server's exit waits for an inventory holding the installation state and sees what it
// added.
func TestServerExitSeesInventory(t *testing.T) {
	t.Parallel()
	ae := newAutoEnv(t)
	r := ae.restored(t, "inventory", nil)
	ae.releasedByHand(t)
	held, err := ae.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback() }()
	mustExec(t, held, `SELECT FROM installation_state FOR SHARE`)
	done := make(chan error, 1)
	go func() { done <- r.autoRecover(context.Background()) }()
	waitForLockWaits(t, ae.db, 1)
	// The machine the inventory adds starts closed (§7.4).
	mustExec(t, held, `UPDATE machine SET scope_state = 'ready' WHERE id = $1`, ae.m2)
	if err := held.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !ae.inRecovery(t) {
		t.Fatal("recovery mode ended over a machine added meanwhile")
	}
}

// §7.7: a machine whose row another transaction holds does not hold the reads of the others.
func TestServerReadsPassAHeldMachine(t *testing.T) {
	t.Parallel()
	ae := newAutoEnv(t)
	ae.restored(t, "held-read", nil)
	first, other := min(ae.machine, ae.m2), max(ae.machine, ae.m2)
	held, err := ae.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Rollback() }()
	mustExec(t, held, `SELECT FROM machine WHERE id = $1 FOR UPDATE`, first)
	next := observer(t, ae.env, ae.x, options{nodeTimeout: time.Second})
	time.Sleep(autoFloor)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	if !next.recoveryReadPass(ctx) {
		t.Fatal("the pass did not end with a machine held")
	}
	if n := ae.reads(t, other, "recovery"); n != 1 {
		t.Fatalf("%d recovery observations of the other machine; want one", n)
	}
}
