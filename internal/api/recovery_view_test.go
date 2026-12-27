package api

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/provider"
)

// recovery answers GET /recovery on a.
func (ae *autoEnv) recovery(t *testing.T, a *API) recoveryBody {
	t.Helper()
	return decode[recoveryBody](t, ae.do(a, call{method: "GET", path: prefix + "/recovery", token: ae.human("h-viewer")}), http.StatusOK)
}

// view is the server's part GET /recovery on a shows for scope m, or for the exit with no m.
func (ae *autoEnv) view(t *testing.T, a *API, m string) recoveryAutomatic {
	t.Helper()
	b := ae.recovery(t, a)
	found := b.Automatic
	for _, s := range b.Scopes {
		if s.Machine == m {
			found = s.Automatic
		}
	}
	if found == nil {
		return recoveryAutomatic{}
	}
	return *found
}

// shows fails unless that view has status and a reason holding says; both empty, unless it is absent.
func (ae *autoEnv) shows(t *testing.T, a *API, m, status, says string) {
	t.Helper()
	if got := ae.view(t, a, m); got.Status != status || !strings.Contains(got.Reason, says) || (status == "" && got.Reason != "") {
		t.Fatalf("the view shows %q %q; want %q with %q", got.Status, got.Reason, status, says)
	}
}

// §7.7: GET /recovery says where the server's release of each machine stands: what it waits for and
// until when, what it left to a person and why, and for the exit what ends recovery mode. The read
// writes nothing.
func TestRecoveryViewShowsTheServersPart(t *testing.T) {
	t.Parallel()

	t.Run("the waits", func(t *testing.T) {
		t.Parallel()
		ae := newAutoEnv(t)
		r := ae.restored(t, "waits", nil)
		r.d.exec.MaxTransportDeadline = time.Hour
		stopped, err := time.Parse(time.RFC3339Nano, ae.stopped)
		if err != nil {
			t.Fatal(err)
		}
		ae.shows(t, r, ae.m2, "waiting", "may still land")
		if until := ae.view(t, r, ae.m2).Until; until == nil || until.Sub(stopped.Add(time.Hour)).Abs() > time.Millisecond {
			t.Fatalf("until %v; want the stop and the longest request time, %v", until, stopped.Add(time.Hour))
		}
		ae.shows(t, r, "", "waiting", "once every machine is released")
		r.d.exec.MaxTransportDeadline = autoFloor
		time.Sleep(autoFloor)
		ae.shows(t, r, ae.m2, "waiting", "has not read it")
		r.d.exec.SettleFloor = time.Hour
		if !r.recoveryReadPass(t.Context()) {
			t.Fatal("the recovery passes ended")
		}
		ae.shows(t, r, ae.m2, "waiting", "once more")
		if until := ae.view(t, r, ae.m2).Until; until == nil || time.Until(*until) < 30*time.Minute {
			t.Fatalf("until %v; want the settle floor after the first read", until)
		}
		if n := count(t, ae.db, `SELECT count(*) FROM scope_accounting`); n != 0 {
			t.Fatalf("%d accountings before the settle floor", n)
		}
	})

	// The pass checks a scope with no Applied, or with drift, once before it leaves it to a person.
	t.Run("checked once before it is left", func(t *testing.T) {
		t.Parallel()
		ae := newAutoEnv(t)
		openDriftOn(t, ae.db, ae.m2)
		mustExec(t, ae.db, `UPDATE machine_state SET applied_release = NULL, applied_digest = NULL, applied_source = NULL,
			baseline_revision = NULL WHERE machine = $1`, ae.machine)
		r := ae.restored(t, "once", nil)
		both := []string{ae.machine, ae.m2}
		for range 2 {
			time.Sleep(autoFloor)
			for _, m := range both {
				if _, err := r.observe(t.Context(), m, observeFor{purpose: "recovery"}); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, m := range both {
			if ok, err := r.autoAccount(t.Context(), m); err != nil || !ok {
				t.Fatalf("accounting: %v, %v", ok, err)
			}
			ae.shows(t, r, m, "waiting", "next pass")
			if err := r.autoRelease(t.Context(), m); err != nil {
				t.Fatal(err)
			}
		}
		ae.shows(t, r, ae.machine, "by-hand", "no configuration is recorded")
		ae.shows(t, r, ae.m2, "by-hand", "differed")
	})

	t.Run("asked of a server a later entry replaced", func(t *testing.T) {
		t.Parallel()
		ae := newAutoEnv(t)
		first := ae.restored(t, "first", nil)
		ae.restored(t, "second", nil)
		ae.shows(t, first, ae.m2, "unknown", "does not run this recovery")
		ae.shows(t, first, "", "unknown", "does not run this recovery")
	})

	// The list of scopes and their evidence come from one state.
	t.Run("read from one snapshot", func(t *testing.T) {
		t.Parallel()
		ae := newAutoEnv(t)
		r := ae.restored(t, "snapshot", nil)
		var snapshots atomic.Int32
		r.o.inSnapshot = func(int) error { snapshots.Add(1); return nil }
		ae.recovery(t, r)
		if n := snapshots.Load(); n != 1 {
			t.Fatalf("%d snapshot reads; want the read in one", n)
		}
	})

	t.Run("released by the server", func(t *testing.T) {
		t.Parallel()
		ae := newAutoEnv(t)
		r := ae.restored(t, "released", nil)
		ae.passes(t, r, "both are released", ae.bothIn(t, "released"))
		revision := count(t, ae.db, `SELECT coalesce(max(revision), 0) FROM machine_event`)
		ae.shows(t, r, ae.m2, "", "")
		// The fixture's third machine is closed, so the exit still waits for it.
		ae.shows(t, r, "", "waiting", "once every machine is released")
		ae.releasedByHand(t)
		ae.shows(t, r, "", "waiting", "next pass")
		if n := count(t, ae.db, `SELECT coalesce(max(revision), 0) FROM machine_event`); n != revision || !ae.inRecovery(t) {
			t.Fatal("the read wrote something")
		}
		ae.passes(t, r, "the server ends it", func() bool { return !ae.inRecovery(t) })
		ae.shows(t, r, "", "", "")
		if x := ae.recovery(t, r).Exit; x == nil || !x.Automatic {
			t.Fatalf("the exit %+v; want one marked as the server's", x)
		}
	})

	t.Run("accounted by a person", func(t *testing.T) {
		t.Parallel()
		ae := newAutoEnv(t)
		ae.decrypt(provider.ErrUnavailable)
		r := ae.restored(t, "hand", nil)
		ae.passes(t, r, "both are accounted", ae.bothIn(t, "blocked"))
		ae.shows(t, r, ae.m2, "waiting", "artifact")
		mustExec(t, ae.db, `ALTER TABLE scope_accounting DISABLE TRIGGER immutable_rows`)
		mustExec(t, ae.db, `UPDATE scope_accounting SET act = (SELECT id FROM act WHERE action <> 'recovery.enter' ORDER BY id LIMIT 1)
			WHERE machine = $1`, ae.m2)
		mustExec(t, ae.db, `ALTER TABLE scope_accounting ENABLE TRIGGER immutable_rows`)
		ae.decrypt(nil)
		ae.passes(t, r, "the other is released", func() bool { return ae.scope(t, ae.machine) == "released" })
		ae.more(t, r, 6)
		if s := ae.scope(t, ae.m2); s != "blocked" {
			t.Fatalf("the scope a person accounted is %s; want blocked", s)
		}
		ae.shows(t, r, ae.m2, "by-hand", "a person accounted")
	})
}
