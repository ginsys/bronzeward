package api

import (
	"crypto/rand"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/staging"
)

// PA §3.6: a loop whose row a cluster's deletion removed drops that piece of work and reports no
// failure. Each test runs the loop's own pass, with a deletion committed after the pass read the rows
// it works on (or, for a takeover, after the operation was read); its control is the same pass with no
// deletion, which does the work. Removing the loop's call of a.gone turns the deleted case red.

// logLines collects a controller's server log.
type logLines struct {
	mu    sync.Mutex
	lines []string
}

func (l *logLines) add(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *logLines) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.lines...)
}

// onceDeleting runs fn the first time it is called, and reports whether it did.
type onceDeleting struct {
	done atomic.Bool
	fn   func()
}

func (o *onceDeleting) run() {
	if o.done.CompareAndSwap(false, true) {
		o.fn()
	}
}

// wantLogs checks a pass's log: a pass whose row was deleted reports nothing, and the control, which
// does the work, reports it, so an empty log there would mean the capture saw nothing.
func wantLogs(t *testing.T, logs *logLines, quiet bool) {
	t.Helper()
	lines := logs.all()
	switch {
	case quiet && len(lines) != 0:
		t.Errorf("the pass logged %q", lines)
	case !quiet && len(lines) == 0:
		t.Error("control: the pass reported no work")
	}
}

// loopController is a controller of the current epoch over le's database, logging to logs.
func (le *loopEnv) loopController(t *testing.T, logs *logLines, read func()) *API {
	t.Helper()
	d := le.d
	d.exe, d.life, d.timers, d.runs, d.exec = le.x, t.Context(), idleLoop, &sync.WaitGroup{}, testExecution()
	d.owner = staging.Owner{ID: "a/1/" + rand.Text(), Epoch: epoch(t, le.db)}
	return le.buildWith(d, options{logf: logs.add, candidatesRead: read})
}

func TestClusterDeletionDriftPassDropsTheRow(t *testing.T) {
	t.Parallel()
	for _, deleteIt := range []bool{false, true} {
		t.Run(fmt.Sprintf("deleted %t", deleteIt), func(t *testing.T) {
			t.Parallel()
			le := newLoopEnv(t, "")
			le.appliedIsNode(t)
			admin := le.human("h-recovery")
			logs := &logLines{}
			d := &onceDeleting{fn: func() {
				if deleteIt {
					decode[clusterDeletionBody](t, le.deletion(admin, "k-delete-drift-0123456789", le.cluster), http.StatusCreated)
				}
			}}
			a := le.loopController(t, logs, d.run)
			if !a.driftPass(t.Context()) {
				t.Fatal("the pass ended the loop")
			}
			if !d.done.Load() {
				t.Fatal("the pass read no candidate: the case proves nothing")
			}
			if n := count(t, le.db, `SELECT count(*) FROM cluster WHERE id = $1`, le.cluster); (n == 0) != deleteIt {
				t.Fatalf("%d clusters after the pass, deleted %t", n, deleteIt)
			}
			wantLogs(t, logs, true) // a pass that finds no drift logs nothing, deleted or not
			if !deleteIt {
				if all, _ := le.driftStarts(t); all != 1 {
					t.Errorf("control: %d drift observations begun", all)
				}
			}
		})
	}
}

func TestClusterDeletionAdoptionPassDropsTheRow(t *testing.T) {
	t.Parallel()
	for _, deleteIt := range []bool{false, true} {
		t.Run(fmt.Sprintf("deleted %t", deleteIt), func(t *testing.T) {
			t.Parallel()
			le := newLoopEnv(t, "")
			admin := le.human("h-recovery")
			logs := &logLines{}
			d := &onceDeleting{fn: func() {
				if deleteIt {
					decode[clusterDeletionBody](t, le.deletion(admin, "k-delete-adopt-0123456789", le.cluster), http.StatusCreated)
				}
			}}
			a := le.loopController(t, logs, d.run)
			le.approveThrough(t, a)
			if !a.adoptPass(t.Context(), map[string]time.Time{}) {
				t.Fatal("the pass ended the loop")
			}
			if !d.done.Load() {
				t.Fatal("the pass read no candidate: the case proves nothing")
			}
			want := 1
			if deleteIt {
				want = 0
			}
			if n := count(t, le.db, `SELECT count(*) FROM adoption_record WHERE cluster = $1`, le.cluster); n != want {
				t.Errorf("%d adoption records, want %d", n, want)
			}
			wantLogs(t, logs, deleteIt)
		})
	}
}

// A takeover owed from the controller's start names an operation a deletion has removed since it was
// read: the executor drops it. The control takes the operation over.
func TestClusterDeletionTakeoverDropsTheRow(t *testing.T) {
	t.Parallel()
	for _, deleteIt := range []bool{false, true} {
		t.Run(fmt.Sprintf("deleted %t", deleteIt), func(t *testing.T) {
			t.Parallel()
			ae := newAttemptEnv(t, "")
			// A deletion refuses a committed operation; an unresolved one only warns.
			mustExec(t, ae.db, `UPDATE operation SET state = 'unresolved' WHERE id = $1`, ae.op)
			var gen int64
			if err := ae.db.QueryRow(`SELECT owner_gen FROM operation WHERE id = $1`, ae.op).Scan(&gen); err != nil {
				t.Fatal(err)
			}
			if deleteIt {
				decode[clusterDeletionBody](t, ae.deletion(ae.human("h-recovery"), "k-delete-take-0123456789", ae.cluster), http.StatusCreated)
			}
			logs := &logLines{}
			b := observer(t, ae.env, &fakeExecutor{}, options{logf: logs.add})
			st := &executorState{retry: map[string]time.Time{}, ended: map[string]bool{}, owed: []heldOperation{{id: ae.op, gen: gen}}}
			b.executorPass(t.Context(), st)
			wantLogs(t, logs, deleteIt)
			if !deleteIt {
				if len(st.owed) != 0 {
					t.Errorf("control: %d operations still owed after the takeover", len(st.owed))
				}
				if n := count(t, ae.db, `SELECT count(*) FROM operation WHERE id = $1 AND owner = $2`, ae.op, b.d.owner.ID); n != 1 {
					t.Error("control: the pass took the operation over under no owner of its own")
				}
			}
		})
	}
}

// An operation this controller holds, read at the start of a pass, is removed by a deletion before the
// pass advances it: the executor drops it. The control advances it.
func TestClusterDeletionAdvanceDropsTheRow(t *testing.T) {
	t.Parallel()
	for _, deleteIt := range []bool{false, true} {
		t.Run(fmt.Sprintf("deleted %t", deleteIt), func(t *testing.T) {
			t.Parallel()
			logs := &logLines{}
			ae := &attemptEnv{commitEnv: newCommitEnv(t, "")}
			var admin string
			d := &onceDeleting{fn: func() {
				if deleteIt {
					decode[clusterDeletionBody](t, ae.deletion(admin, "k-delete-adv-0123456789", ae.cluster), http.StatusCreated)
				}
			}}
			ae.a = observer(t, ae.env, &fakeExecutor{}, options{logf: logs.add, candidatesRead: d.run})
			admin = ae.human("h-recovery")
			ae.commit(t)
			mustExec(t, ae.db, `UPDATE operation SET state = 'unresolved' WHERE id = $1`, ae.op)
			st := &executorState{retry: map[string]time.Time{}, ended: map[string]bool{}}
			ae.a.executorPass(t.Context(), st)
			if !d.done.Load() {
				t.Fatal("the pass read no held operation: the case proves nothing")
			}
			wantLogs(t, logs, deleteIt)
			if n := count(t, ae.db, `SELECT count(*) FROM operation WHERE id = $1`, ae.op); (n == 0) != deleteIt {
				t.Errorf("%d operations after the pass, deleted %t", n, deleteIt)
			}
			// The control's work is a recovery observation of the machine, begun and recorded.
			if n := count(t, ae.db, `SELECT count(*) FROM observation o JOIN observation_start s ON s.machine = o.machine AND s.revision = o.basis
				WHERE s.machine = $1 AND s.purpose = 'recovery'`, ae.machine); !deleteIt && n == 0 {
				t.Error("control: the pass recorded no recovery observation, so it advanced nothing")
			}
		})
	}
}

// A deletion that commits while a dispatch checks its dependencies removes the plan's machine: the
// executor drops the dispatch. The control dispatches the plan.
func TestClusterDeletionDispatchDropsTheRow(t *testing.T) {
	t.Parallel()
	for _, deleteIt := range []bool{false, true} {
		t.Run(fmt.Sprintf("deleted %t", deleteIt), func(t *testing.T) {
			t.Parallel()
			xe := newExecEnv(t)
			logs := &logLines{}
			a := xe.executor(t, t.Context(), make(chan struct{}), options{logf: logs.add})
			xe.approveThrough(t, a)
			admin := xe.human("h-recovery")
			d := &onceDeleting{fn: func() {
				if deleteIt {
					decode[clusterDeletionBody](t, xe.deletion(admin, "k-delete-disp-0123456789", xe.cluster), http.StatusCreated)
				}
			}}
			// The use-time check decrypts the bound artifact: the deletion commits there.
			xe.x.mu.Lock()
			xe.x.onDecrypt = d.run
			xe.x.mu.Unlock()
			st := &executorState{retry: map[string]time.Time{}, ended: map[string]bool{}}
			a.executorPass(t.Context(), st)
			if !d.done.Load() {
				t.Fatal("the dispatch checked no artifact: the case proves nothing")
			}
			wantLogs(t, logs, deleteIt)
			// The control's work is a committed operation of the plan, and its attempt recorded: each is counted by itself.
			for _, table := range []string{"operation", "attempt"} {
				if n := count(t, xe.db, `SELECT count(*) FROM `+table+` WHERE plan = $1`, xe.pid); (n == 0) != deleteIt {
					t.Errorf("%d rows of %s for the plan after the pass, deleted %t", n, table, deleteIt)
				}
			}
		})
	}
}
