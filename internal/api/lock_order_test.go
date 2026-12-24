package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/staging"
)

// PA §5 rule 5: an insert that names a machine does not wait for a transaction that holds it. It did:
// the assignment edit and the ingestion start insert after they hold a fragment head or the draft, so
// the wait closed a cycle with a publication, which waits for that head or draft, and with a
// transaction that holds the machine and waits for something the publication holds
// (ginsys/bronzeward#1643).
//
// The publication is stood in for by a transaction that takes its two locks in its order. It asks for
// the second one, without waiting, once the writer has answered or waits behind the machine's holder:
// a refusal means the publication would wait for the writer, which closes the cycle.

// lockWriter prepares a request on e's machine. It returns the publication's second lock, which the
// request holds from before its insert, and the status the request answers.
type lockWriter func(t *testing.T, e *planEnv) (lock, row string, request func() *httptest.ResponseRecorder, status int)

func editAssignment(t *testing.T, e *planEnv) (string, string, func() *httptest.ResponseRecorder, int) {
	draft, etag := e.openDraft(t)
	frg := e.fragmentHead("lock-order", "override", e.fragmentRevision(e.cluster, "lock-order", "override"), 1)
	var base string
	if err := e.db.QueryRow(`SELECT head_revision_id FROM assignment WHERE machine = $1`, e.machine).Scan(&base); err != nil {
		t.Fatal(err)
	}
	edit := call{method: "PUT", path: prefix + "/drafts/" + draft + "/assignments/" + e.machine, token: e.human("h-author"),
		key: e.key(), ifMatch: etag, body: `{"fragments":{"override":["lock-order"]},"baseRevision":"` + base + `"}`}
	return `SELECT 1 FROM fragment WHERE id = $1 FOR UPDATE`, frg,
		func() *httptest.ResponseRecorder { return e.do(e.api, edit) }, http.StatusOK
}

func startIngestionOf(t *testing.T, e *planEnv) (string, string, func() *httptest.ResponseRecorder, int) {
	draft, etag := e.openDraft(t)
	d := e.d
	d.ing, d.timers, d.runs = &fakeIngester{latest: 1}, testTimers, &sync.WaitGroup{}
	d.owner = staging.Owner{ID: "a/2/" + rand.Text(), Epoch: epoch(t, e.db)}
	ingester := e.buildWith(d, options{onRunner: func(job) {}})
	start := ingestCall(e.human("h-importer"), e.key(), etag,
		`{"kind":"import","machine":"`+e.machine+`","draft":"`+draft+`","source":"document","staging":"transient",`+
			`"marks":[],"document":"machine: {}\n"}`)
	return `SELECT 1 FROM draft WHERE id = $1 FOR UPDATE`, draft,
		func() *httptest.ResponseRecorder { return e.do(ingester, start) }, http.StatusAccepted
}

func TestMachineLockOrder(t *testing.T) {
	writers := []struct {
		name  string
		write lockWriter
	}{{"assignment edit", editAssignment}, {"ingestion start", startIngestionOf}}
	// Each holder takes a machine and then waits for the state the publication holds.
	holders := []struct {
		name string
		hold func(ctx context.Context, ae *adoptEnv, tx *sql.Tx) error
	}{
		{"drift start", func(ctx context.Context, ae *adoptEnv, tx *sql.Tx) error {
			_, _, err := ae.a.startObservation(ctx, tx, ae.machine, observeFor{purpose: "drift", paced: true}, &observed{})
			return err
		}},
		{"adoption", func(ctx context.Context, ae *adoptEnv, tx *sql.Tx) error {
			// The latest observation read no configuration, so the adoption finds no evidence once it
			// holds its locks.
			_, _, err := ae.a.adoptionTx(ctx, tx, ae.pid)
			if errors.Is(err, errNoEvidence) {
				return nil
			}
			return err
		}},
	}
	for _, w := range writers {
		for _, h := range holders {
			t.Run(w.name+" and "+h.name, func(t *testing.T) {
				t.Parallel()
				ae := newAdoptEnv(t, "")
				ae.approveIt(t)
				checkLockOrder(t, ae.planEnv, `SELECT pg_backend_pid() FROM machine_state WHERE machine = $1 FOR UPDATE`, ae.machine,
					func(ctx context.Context) error {
						return ae.a.inTx(ctx, func(tx *sql.Tx) error { return h.hold(ctx, ae, tx) })
					}, w.write)
			})
		}
	}
	// Bulk approval holds one machine and waits for the next, which the publication covers and holds
	// FOR SHARE: no machine state is involved.
	t.Run("assignment edit and bulk approval", func(t *testing.T) {
		t.Parallel()
		m := newManyEnv(t)
		// The second fixture counts its keys from 1000, past what key() can spell.
		m.b.keys = 400
		low, high := m.a, m.b
		lowPlan, highPlan := low.newPlan(t, low.key()), high.newPlan(t, high.key())
		// The approval takes the machines in the database's order, so the database says which is first.
		var first string
		if err := m.a.db.QueryRow(`SELECT least($1::text, $2::text)`, low.machine, high.machine).Scan(&first); err != nil {
			t.Fatal(err)
		}
		if first != low.machine {
			low, high = high, low
		}
		approver := m.a.human("h-approver")
		checkLockOrder(t, low, `SELECT pg_backend_pid() FROM machine WHERE id = $1 FOR SHARE`, high.machine,
			func(context.Context) error {
				if rec := m.a.approveTogether(approver, m.a.key(), lowPlan, highPlan); rec.Code != http.StatusCreated {
					return errors.New(rec.Body.String())
				}
				return nil
			}, editAssignment)
	})
}

// checkLockOrder runs one case: the publication's first lock, a holder of e's machine that waits behind
// it, then the writer's request.
func checkLockOrder(t *testing.T, e *planEnv, first, firstRow string, hold func(context.Context) error, write lockWriter) {
	t.Helper()
	lock, row, request, status := write(t, e)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	publication, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = publication.Rollback() }()
	var publisher int
	if err := publication.QueryRow(first, firstRow).Scan(&publisher); err != nil {
		t.Fatal(err)
	}
	behind := func(pid int) (waiter int) {
		if err := e.db.QueryRow(`SELECT coalesce(min(pid), 0) FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid))`,
			pid).Scan(&waiter); err != nil {
			t.Fatal(err)
		}
		return waiter
	}

	held := make(chan error, 1)
	go func() { held <- hold(ctx) }()
	var holder int
	for holder = behind(publisher); holder == 0; holder = behind(publisher) {
		select {
		case err := <-held:
			t.Fatalf("the holder never waited for the publication: %v", err)
		case <-ctx.Done():
			t.Fatal("no holder waited for the publication")
		case <-time.After(10 * time.Millisecond):
		}
	}

	answered := make(chan *httptest.ResponseRecorder, 1)
	go func() { answered <- request() }()
	var rec *httptest.ResponseRecorder
	for rec == nil && behind(holder) == 0 {
		select {
		case rec = <-answered:
		case <-ctx.Done():
			t.Fatal("the writer neither answered nor waited for the holder")
		case <-time.After(10 * time.Millisecond):
		}
	}

	if _, err := publication.ExecContext(ctx, lock+` NOWAIT`, row); err != nil {
		t.Errorf("the publication would wait for the writer, which waits for the holder: %v", err)
	}
	if err := publication.Rollback(); err != nil {
		t.Error(err)
	}
	if err := <-held; err != nil {
		t.Errorf("the holder: %v", err)
	}
	if rec == nil {
		rec = <-answered
	}
	if rec.Code != status {
		t.Errorf("the writer: %d %s", rec.Code, rec.Body)
	}
}

// openDraft is another open draft of e's cluster, with its ETag.
func (e *planEnv) openDraft(t *testing.T) (draft, etag string) {
	t.Helper()
	rec := e.do(e.api, call{method: "POST", path: prefix + "/drafts", token: e.human("h-author"),
		key: e.key(), body: `{"cluster":"` + e.cluster + `","title":"lock order"}`})
	return decode[draftBody](t, rec, http.StatusCreated).ID, rec.Header().Get("ETag")
}
