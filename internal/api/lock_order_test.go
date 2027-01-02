package api

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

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

// The publication commit takes its locks in one order, each in one strength (PA §6.2). A holder of
// one of those rows stops the commit there: what comes before in the order is held, in the strength
// the commit takes, and what comes after is free. A holder of the release table stops it after the
// last lock, at the release's insert.
func TestPublishCommitLockOrder(t *testing.T) {
	type lock struct{ name, from, row, mode string }
	// byRow orders the locks that the commit takes in id order, which is the database's order. Locks
	// of one id keep the order they are given in.
	byRow := func(t *testing.T, p *publishEnv, l ...lock) []lock {
		t.Helper()
		rows := make([]string, len(l))
		for i := range l {
			rows[i] = l[i].row
		}
		var order string
		if err := p.db.QueryRow(`SELECT string_agg(DISTINCT x, ',' ORDER BY x) FROM unnest($1::text[]) x`,
			rows).Scan(&order); err != nil {
			t.Fatal(err)
		}
		var out []lock
		for row := range strings.SplitSeq(order, ",") {
			for _, o := range l {
				if o.row == row {
					out = append(out, o)
				}
			}
		}
		return out
	}
	// The release covers p.machine and second, and not uncovered, whose state it locks too. It edits the
	// shared fragment ntp, which moves the cluster's adoption of it: both rows are written.
	locks := func(t *testing.T, p *publishEnv, second, uncovered, ntp string, statuses []string) []lock {
		t.Helper()
		machine := func(id string) lock { return lock{"machine " + id, `machine WHERE id = $1`, id, "SHARE"} }
		state := func(id string) lock {
			return lock{"state of " + id, `machine_state WHERE machine = $1`, id, "UPDATE"}
		}
		// The commit orders the source heads itself, byte by byte, not by the database. A profile's id
		// sorts after a fragment's. An adoption takes its shared head's place, after it.
		heads := []lock{{"changed head", `fragment WHERE id = $1`, p.network, "UPDATE"},
			{"unchanged head", `fragment WHERE id = $1`, p.base, "SHARE"},
			{"shared head", `fragment WHERE id = $1`, ntp, "UPDATE"},
			{"adoption", `library_adoption WHERE fragment = $1`, ntp, "UPDATE"}}
		slices.SortStableFunc(heads, func(x, y lock) int { return strings.Compare(x.row, y.row) })
		return slices.Concat(
			[]lock{{"installation", `installation_state WHERE $1 = ''`, "", "SHARE"}},
			byRow(t, p, machine(p.machine), machine(second)),
			byRow(t, p, state(p.machine), state(second), state(uncovered)),
			heads,
			[]lock{{"profile head", `profile WHERE id = $1`, p.prf, "SHARE"},
				{"draft", `draft WHERE id = $1`, p.draft, "UPDATE"},
				{"operation", `operation WHERE id = $1`, p.job.op, "UPDATE"},
				{"first status", `dependency_status WHERE id = $1`, statuses[0], "SHARE"},
				{"second status", `dependency_status WHERE id = $1`, statuses[1], "SHARE"}})
	}
	// free reports whether mode is granted on l at once. NOWAIT is for the row alone, so the
	// probe has a deadline for a table lock.
	free := func(t *testing.T, p *publishEnv, l lock, mode string) bool {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		tx, err := p.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		var one int
		var pe *pgconn.PgError
		switch err := tx.QueryRowContext(ctx, `SELECT 1 FROM `+l.from+` FOR `+mode+` NOWAIT`, l.row).Scan(&one); {
		case err == nil:
			return true
		case errors.As(err, &pe) && pe.Code == "55P03": // lock_not_available
			return false
		default:
			t.Fatalf("%s: %v", l.name, err)
			return false
		}
	}
	for slot, name := range []string{"installation", "first machine", "second machine", "first state", "second state",
		"third state", "changed head", "unchanged head", "shared head", "adoption", "profile head", "draft", "operation",
		"first status", "second status", "release insert"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
			defer cancel()
			p := newPublishEnv(t)
			f := p.sharedFragment("ntp")
			p.adopt("fragment", "ntp", f.head, f.older, 4)
			p.share("fragment", "ntp", p.sharedRevision("ntp"), 2, 4)
			p.selectToo(nil, "cluster/ntp")
			p.compiled()
			second := p.secondMachine().machine
			uncovered := decode[machineBody](t, p.do(p.api, machineCall(p.human("h-importer"), "k-machine-3-0123456789",
				p.cluster, "2d7c8e30-4b5f-4061-8cbd-2e3f4a5b6c7d")), http.StatusCreated).ID
			other := p.otherCluster().machine
			// The commit finds its statuses there already, so that a holder and a probe reach them.
			seed, err := p.db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = seed.Rollback() }()
			if err := seedStatuses(ctx, seed, p.unit.statuses); err != nil {
				t.Fatal(err)
			}
			if err := seed.Commit(); err != nil {
				t.Fatal(err)
			}
			// The providers' names sort one way and their objects the other. The identifiers take the one
			// order in the subtest that holds the first status and the other in the next, so neither passes.
			lowest := []string{"kv", "transit"}[slot%2]
			if _, err := p.db.Exec(`UPDATE dependency_status
				SET id = 'dep_' || repeat(CASE provider WHEN $1 THEN 'a' ELSE 'z' END, 26)`, lowest); err != nil {
				t.Fatal(err)
			}
			var ids string
			if err := p.db.QueryRow(`SELECT string_agg(id, ',' ORDER BY id) FROM dependency_status`).Scan(&ids); err != nil {
				t.Fatal(err)
			}
			statuses := strings.Split(ids, ",")
			if len(statuses) != 2 {
				t.Fatalf("%d statuses; want 2", len(statuses))
			}
			all := locks(t, p, second, uncovered, f.head, statuses)
			// The heads sort by identifiers that differ between fixtures, so a head's case finds its lock by name:
			// each of the four is held once.
			at := slot
			if i := slices.IndexFunc(all, func(l lock) bool { return l.name == name }); i >= 0 {
				at = i
			}
			holder, err := p.db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = holder.Rollback() }()
			var pid int
			if err := holder.QueryRow(`SELECT pg_backend_pid()`).Scan(&pid); err != nil {
				t.Fatal(err)
			}
			hold, row := `LOCK TABLE release IN SHARE MODE`, []any(nil)
			if at < len(all) {
				hold, row = `SELECT 1 FROM `+all[at].from+` FOR UPDATE`, []any{all[at].row}
			}
			if _, err := holder.Exec(hold, row...); err != nil {
				t.Fatal(err)
			}
			type answer struct {
				ref *refusal
				err error
			}
			done := make(chan answer, 1)
			go func() {
				_, ref, err := p.a.publishCommit(ctx, p.job, p.unit)
				done <- answer{ref, err}
			}()
			waitBlockedBy(t, p.db, pid)

			for i, l := range all {
				switch {
				case i < at && l.mode == "UPDATE": // only FOR UPDATE refuses a key share
					if free(t, p, l, "KEY SHARE") {
						t.Errorf("%s is not held FOR UPDATE", l.name)
					}
				case i < at:
					if free(t, p, l, "NO KEY UPDATE") || !free(t, p, l, "SHARE") {
						t.Errorf("%s is not held FOR SHARE", l.name)
					}
				case i > at && !free(t, p, l, "UPDATE"):
					t.Errorf("%s is held before %s", l.name, all[at].name)
				}
			}
			// The commit locks the state of a machine that it does not cover, and not the machine.
			if !free(t, p, lock{"uncovered machine", `machine WHERE id = $1`, uncovered, ""}, "UPDATE") {
				t.Error("the uncovered machine is held")
			}
			if !free(t, p, lock{"other state", `machine_state WHERE machine = $1`, other, ""}, "UPDATE") {
				t.Error("the state of another cluster's machine is held")
			}
			if err := holder.Rollback(); err != nil {
				t.Fatal(err)
			}
			select {
			case got := <-done:
				if got.ref != nil || got.err != nil {
					t.Fatalf("publication: %v %v", got.ref, got.err)
				}
			case <-ctx.Done():
				t.Fatal("the publication did not answer")
			}
		})
	}
}

// openDraft is another open draft of e's cluster, with its ETag.
func (e *planEnv) openDraft(t *testing.T) (draft, etag string) {
	t.Helper()
	rec := e.do(e.api, call{method: "POST", path: prefix + "/drafts", token: e.human("h-author"),
		key: e.key(), body: `{"cluster":"` + e.cluster + `","title":"lock order"}`})
	return decode[draftBody](t, rec, http.StatusCreated).ID, rec.Header().Get("ETag")
}
