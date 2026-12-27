package migrate

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/database"
	"github.com/ginsys/bronzeward/internal/dbtest"
	"github.com/ginsys/bronzeward/internal/id"
)

// releases returns three releases in a row: r0 is this binary's schema, r1 adds a table (and so
// still admits r0), r2 removes it again in two steps and no longer admits r0.
func releases(t *testing.T) (r0, r1, r2 Program) {
	t.Helper()
	ms, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	n := len(ms)
	m1 := append(slices.Clone(ms), mig(n+1, "CREATE TABLE extra (x integer)"))
	m2 := append(slices.Clone(m1), mig(n+2, "DROP TABLE extra"), mig(n+3, "CREATE TABLE later (x integer)"))
	return Program{ms, n}, Program{m1, n}, Program{m2, n + 1}
}

// pool is p's connection pool on dsn.
func pool(t *testing.T, dsn string, p Program) *sql.DB {
	t.Helper()
	db, err := database.OpenAs(context.Background(), dsn, p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// updated runs p's migrate, bounded so that a run that waits on a lock fails.
func updated(t *testing.T, dsn string, p Program) Updated {
	t.Helper()
	db := pool(t, dsn, p)
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	u, err := Update(ctx, db, p, false)
	if err != nil {
		t.Fatalf("migrate at schema version %d: %v", len(p.Migrations), err)
	}
	return u
}

func floorOf(t *testing.T, db *sql.DB) int {
	t.Helper()
	var f int
	if err := db.QueryRow("SELECT floor FROM schema_floor").Scan(&f); err != nil {
		t.Fatal(err)
	}
	return f
}

// serves is what a server of p does at start and in a request.
func serves(t *testing.T, dsn string, p Program) {
	t.Helper()
	db := pool(t, dsn, p)
	defer db.Close()
	if err := Check(context.Background(), db, p.Migrations); err != nil {
		t.Fatalf("Check at schema version %d: %v", len(p.Migrations), err)
	}
	var epoch string
	if err := db.QueryRow("SELECT epoch FROM installation_state FOR SHARE").Scan(&epoch); err != nil {
		t.Fatal(err)
	}
}

func wantFloorError(t *testing.T, what string, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "floor") {
		t.Fatalf("%s: %v; want a refusal that names the floor", what, err)
	}
}

func TestProgramNamesItsSessions(t *testing.T) {
	_, dsn := dbtest.New(t)
	r0, _, _ := releases(t)
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("application_name", "from-the-dsn")
	u.RawQuery = q.Encode()
	var name string
	if err := pool(t, u.String(), r0).QueryRow("SHOW application_name").Scan(&name); err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("bronzeward/%d", len(r0.Migrations)); name != want {
		t.Fatalf("application_name %q, want %q", name, want)
	}
}

func TestUpdateInstalls(t *testing.T) {
	db, dsn := dbtest.New(t)
	cur, err := Current()
	if err != nil {
		t.Fatal(err)
	}
	u := updated(t, dsn, cur)
	if !u.Created || u.Version != len(cur.Migrations) || len(u.Applied) != len(cur.Migrations) {
		t.Fatalf("first run: %+v", u)
	}
	if f := floorOf(t, db); f != cur.Previous {
		t.Fatalf("floor %d, want %d", f, cur.Previous)
	}
	serves(t, dsn, cur)
}

// §11 evidence 3: the previous release starts again after a migration that adds and after one that
// removes: its migrate changes nothing, it serves, and it reads what the newer one wrote.
func TestPreviousReleaseStartsAgain(t *testing.T) {
	db, dsn := dbtest.New(t)
	r0, r1, r2 := releases(t)
	writtenAndRead := func(newer, older Program, sub string) {
		t.Helper()
		who := id.New(id.Principal)
		mustExec(t, pool(t, dsn, newer), `INSERT INTO principal (id, kind, iss, sub, created_at) VALUES ($1, 'human', 'https://idp.test', $2, now())`, who, sub)
		var got string
		if err := pool(t, dsn, older).QueryRow("SELECT sub FROM principal WHERE id = $1", who).Scan(&got); err != nil || got != sub {
			t.Fatalf("schema version %d reads %q, %v; version %d wrote %q", len(older.Migrations), got, err, len(newer.Migrations), sub)
		}
	}
	updated(t, dsn, r0)
	updated(t, dsn, r1)
	if u := updated(t, dsn, r0); len(u.Applied) != 0 || u.Version != len(r1.Migrations) {
		t.Fatalf("r0 after r1: %+v", u)
	}
	serves(t, dsn, r0)
	writtenAndRead(r1, r0, "after-the-add")
	updated(t, dsn, r2)
	if u := updated(t, dsn, r1); len(u.Applied) != 0 || u.Version != len(r2.Migrations) {
		t.Fatalf("r1 after r2: %+v", u)
	}
	serves(t, dsn, r1)
	writtenAndRead(r2, r1, "after-the-removal")
	if f := floorOf(t, db); f != r2.Previous {
		t.Fatalf("floor %d after the older migrate, want %d", f, r2.Previous)
	}
}

// §11 evidence 4: a program below the floor refuses to start.
func TestBelowTheFloorRefused(t *testing.T) {
	db, dsn := dbtest.New(t)
	r0, r1, r2 := releases(t)
	for _, r := range []Program{r0, r1, r2} {
		updated(t, dsn, r)
	}
	_, err := database.OpenAs(context.Background(), dsn, r0)
	wantFloorError(t, "OpenAs", err)
	// The refused connection is closed, not left for the server to keep.
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND application_name = $1",
			r0.AppName()).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d sessions of the refused program remain", n)
		}
	}
	wantFloorError(t, "Check", Check(context.Background(), db, r0.Migrations))
	_, err = Update(context.Background(), db, r0, true)
	wantFloorError(t, "Update", err)
}

// proxy forwards to the database until it is cut; a cut connection keeps both ends open and
// carries nothing, as a partition does.
type proxy struct {
	mu   sync.Mutex
	open *sync.Cond
	cut  bool
}

func newProxy(t *testing.T, dsn string) (*proxy, string) {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	target := u.Host
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{}
	p.open = sync.NewCond(&p.mu)
	t.Cleanup(func() { p.set(false); ln.Close() })
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", target)
			if err != nil {
				in.Close()
				continue
			}
			go p.pipe(out, in)
			go p.pipe(in, out)
		}
	}()
	u.Host = ln.Addr().String()
	return p, u.String()
}

func (p *proxy) set(cut bool) {
	p.mu.Lock()
	p.cut = cut
	p.mu.Unlock()
	p.open.Broadcast()
}

func (p *proxy) pipe(dst, src net.Conn) {
	defer dst.Close()
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		p.mu.Lock()
		for p.cut {
			p.open.Wait()
		}
		p.mu.Unlock()
		if n > 0 {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// §11 evidence 5: a server cut off during a write writes nothing once the database is updated.
func TestCutOffServerWritesNothing(t *testing.T) {
	db, dsn := dbtest.New(t)
	r0, r1, r2 := releases(t)
	updated(t, dsn, r0)
	updated(t, dsn, r1)
	link, through := newProxy(t, dsn)
	old := pool(t, through, r0)
	old.SetMaxOpenConns(1)
	tx, err := old.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, q := range []string{
		"SELECT epoch FROM installation_state FOR SHARE",
		"UPDATE installation_state SET recovery_mode = true",
	} {
		if _, err := tx.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	link.set(true)
	updated(t, dsn, r2)
	link.set(false)
	if err := tx.Commit(); err == nil {
		t.Fatal("the cut-off server committed")
	}
	_, err = old.Exec("UPDATE installation_state SET recovery_mode = true")
	wantFloorError(t, "the returned server's next write", err)
	var mode bool
	if err := db.QueryRow("SELECT recovery_mode FROM installation_state").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode {
		t.Fatal("the cut-off server's write arrived")
	}
}

// §11 evidence 6: servers starting at once apply each step once.
func TestConcurrentUpdatesApplyOnce(t *testing.T) {
	_, dsn := dbtest.New(t)
	r0, r1, _ := releases(t)
	updated(t, dsn, r0)
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		applied []int
	)
	for range 4 {
		db := pool(t, dsn, r1)
		wg.Add(1)
		go func() {
			defer wg.Done()
			u, err := Update(context.Background(), db, r1, false)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				t.Error(err)
			}
			applied = append(applied, u.Applied...)
		}()
	}
	wg.Wait()
	if want := []int{len(r1.Migrations)}; !slices.Equal(applied, want) {
		t.Fatalf("applied %v between them, want %v", applied, want)
	}
}

// state is what an update leaves behind.
func state(t *testing.T, db *sql.DB) string {
	t.Helper()
	var s string
	if err := db.QueryRow(`SELECT concat_ws('; ',
		(SELECT string_agg(version::text, ',' ORDER BY version) FROM schema_migrations),
		(SELECT string_agg(tablename, ',' ORDER BY tablename) FROM pg_tables WHERE schemaname = 'public'),
		(SELECT floor FROM schema_floor),
		(SELECT schema_version FROM installation_state))`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// §11 evidence 8: an update killed at each of its steps and run again ends as an uninterrupted
// run, and the previous release serves throughout.
func TestKilledUpdateRunsAgain(t *testing.T) {
	r0, r1, r2 := releases(t)
	n := len(r0.Migrations)
	before := func(t *testing.T) (*sql.DB, string) {
		db, dsn := dbtest.New(t)
		updated(t, dsn, r0)
		updated(t, dsn, r1)
		return db, dsn
	}
	db, dsn := before(t)
	updated(t, dsn, r2)
	want := state(t, db)

	step := func(v int, cancel func()) func(int) {
		return func(got int) {
			if got == v {
				cancel()
			}
		}
	}
	body := func(v int, cancel func()) func(int, int) {
		return func(got, _ int) {
			if got == v {
				cancel()
			}
		}
	}
	for _, c := range []struct {
		name string
		at   func(cancel func()) options
	}{
		{"after the floor", func(cancel func()) options { return options{afterFloor: cancel} }},
		{"after the sessions", func(cancel func()) options { return options{afterSessions: cancel} }},
		{"before the first step", func(cancel func()) options { return options{beforeStep: step(n+2, cancel)} }},
		{"inside the first step", func(cancel func()) options { return options{afterBody: body(n+2, cancel)} }},
		{"before the second step", func(cancel func()) options { return options{beforeStep: step(n+3, cancel)} }},
		{"inside the second step", func(cancel func()) options { return options{afterBody: body(n+3, cancel)} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, dsn := before(t)
			previous := pool(t, dsn, r1)
			serving := func() {
				t.Helper()
				var epoch string
				if err := previous.QueryRow("SELECT epoch FROM installation_state FOR SHARE").Scan(&epoch); err != nil {
					t.Fatalf("the previous release stopped serving: %v", err)
				}
			}
			serving()
			run := pool(t, dsn, r2)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if _, err := update(ctx, run, r2, false, c.at(cancel)); err == nil {
				t.Fatal("the killed update reported success")
			}
			serving()
			if f := floorOf(t, db); f != r2.Previous {
				t.Fatalf("floor %d after the kill, want %d", f, r2.Previous)
			}
			updated(t, dsn, r2)
			serving()
			if got := state(t, db); got != want {
				t.Fatalf("end state\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// §11 rule 9 item 1: a skipped release is refused with nothing changed, and admitted once the
// operator says every server is stopped.
func TestSkippedReleaseRefused(t *testing.T) {
	db, dsn := dbtest.New(t)
	r0, _, r2 := releases(t)
	updated(t, dsn, r0)
	before := state(t, db)
	run := pool(t, dsn, r2)
	_, err := Update(context.Background(), run, r2, false)
	if err == nil || !strings.Contains(err.Error(), "skipped") {
		t.Fatalf("two releases on: %v", err)
	}
	if got := state(t, db); got != before {
		t.Fatalf("the refused run changed the database:\n%s\nwas\n%s", got, before)
	}
	u, err := Update(context.Background(), run, r2, true)
	if err != nil || len(u.Applied) != 3 {
		t.Fatalf("with the servers stopped: %+v, %v", u, err)
	}
	if f := floorOf(t, db); f != r2.Previous {
		t.Fatalf("floor %d, want %d", f, r2.Previous)
	}
}

// §11 rule 9 item 3: a migrate role that cannot end an older server's session fails before its
// first step.
func TestRoleThatCannotEndSessions(t *testing.T) {
	db, dsn := dbtest.New(t)
	r0, r1, r2 := releases(t)
	updated(t, dsn, r0)
	updated(t, dsn, r1)
	var b [6]byte
	rand.Read(b[:])
	role := "bw_mig_" + hex.EncodeToString(b[:])
	for _, q := range []string{
		"CREATE ROLE " + role + " LOGIN",
		"GRANT CREATE, USAGE ON SCHEMA public TO " + role,
		"GRANT SELECT, INSERT, UPDATE ON ALL TABLES IN SCHEMA public TO " + role,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, q := range []string{"DROP OWNED BY " + role, "DROP ROLE " + role} {
			if _, err := db.Exec(q); err != nil {
				t.Error(err)
			}
		}
	})
	older := pool(t, dsn, r0)
	held, err := older.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.User(role)
	run := pool(t, u.String(), r2)
	_, err = Update(context.Background(), run, r2, false)
	if code := sqlState(err); code != "42501" { // insufficient_privilege
		t.Fatalf("Update: %v (SQLSTATE %q); want 42501", err, code)
	}
	run.Close()
	if vs := versions(t, db); len(vs) != len(r1.Migrations) {
		t.Fatalf("versions %v: a step ran", vs)
	}
}

// A migrate at start runs beside serving transactions, which hold installation_state FOR SHARE: it
// does not wait with nothing to apply, and with a step it waits only after the older sessions are
// ended.
func TestUpdateBesideServingTransactions(t *testing.T) {
	db, dsn := dbtest.New(t)
	r0, r1, r2 := releases(t)
	updated(t, dsn, r0)
	updated(t, dsn, r1)
	share := func(p Program) (*sql.Tx, int) {
		t.Helper()
		tx, err := pool(t, dsn, p).Begin()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tx.Rollback() })
		var pid int
		if err := tx.QueryRow("SELECT pg_backend_pid() FROM installation_state FOR SHARE").Scan(&pid); err != nil {
			t.Fatal(err)
		}
		return tx, pid
	}
	_, older := share(r0)
	previous, _ := share(r1)
	updated(t, dsn, r1) // nothing to apply: it returns while both are held
	run := pool(t, dsn, r2)
	done := make(chan error, 1)
	go func() {
		_, err := Update(context.Background(), run, r2, false)
		done <- err
	}()
	dbtest.WaitForLockWait(t, db)
	var alive bool
	if err := db.QueryRow("SELECT EXISTS (SELECT FROM pg_stat_activity WHERE pid = $1)", older).Scan(&alive); err != nil {
		t.Fatal(err)
	}
	if alive {
		t.Fatal("migrate waits for a lock while the older server's session is still open")
	}
	if err := previous.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// bounded is a context that ends a run that waits on a lock.
func bounded(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// §11 rule 9 item 4: a first installation leaves no older server admitted: one that connected
// before it is ended, and one that connects once it has committed is refused.
func TestFirstInstallLeavesNoOlderServer(t *testing.T) {
	_, dsn := dbtest.New(t)
	r0, _, r2 := releases(t)
	held, err := pool(t, dsn, r0).Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	var late error
	if _, err := update(bounded(t), pool(t, dsn, r2), r2, false, options{afterInstall: func() {
		db, err := database.OpenAs(context.Background(), dsn, r0)
		if late = err; err == nil {
			db.Close()
		}
	}}); err != nil {
		t.Fatal(err)
	}
	wantFloorError(t, "a server starting once the installation committed", late)
	if err := held.PingContext(context.Background()); err == nil {
		t.Fatal("the older server's session outlived the installation")
	}
}

// §11 rule 9 item 1: two runs on an empty database do not interleave: the older one does not
// install under the newer one after the newer one found nothing installed.
func TestConcurrentFirstInstalls(t *testing.T) {
	db, dsn := dbtest.New(t)
	r0, _, r2 := releases(t)
	older := pool(t, dsn, r0)
	done := make(chan error, 1)
	if _, err := update(bounded(t), pool(t, dsn, r2), r2, false, options{afterFloor: func() {
		ctx := bounded(t)
		go func() {
			_, err := Update(ctx, older, r0, false)
			done <- err
		}()
		// Go on only once the older run is seen to wait for the lock; ctx ends it if it never does.
		for {
			select {
			case err := <-done:
				t.Errorf("the older migrate ran inside the newer one: %v", err)
				done <- err
				return
			case <-time.After(20 * time.Millisecond):
			}
			var waiting bool
			if err := db.QueryRow(`SELECT EXISTS (SELECT FROM pg_stat_activity
				WHERE datname = current_database() AND wait_event = 'advisory')`).Scan(&waiting); err != nil {
				t.Error(err)
				return
			}
			if waiting {
				return
			}
		}
	}}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil {
		t.Fatal("the older migrate succeeded beside the newer installation")
	}
}

// §11 rule 1: an update stopped between a step and the installation record leaves the previous
// release's migrate nothing to change, and so nothing to wait for.
func TestPreviousReleaseAfterAnUnrecordedStep(t *testing.T) {
	db, dsn := dbtest.New(t)
	r0, r1, _ := releases(t)
	updated(t, dsn, r0)
	if _, err := Apply(context.Background(), db, r1.Migrations); err != nil {
		t.Fatal(err)
	}
	serving, err := pool(t, dsn, r0).Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer serving.Rollback()
	if _, err := serving.Exec("SELECT epoch FROM installation_state FOR SHARE"); err != nil {
		t.Fatal(err)
	}
	updated(t, dsn, r0)
	var v int
	if err := db.QueryRow("SELECT schema_version FROM installation_state").Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != len(r0.Migrations) {
		t.Fatalf("the older migrate recorded schema version %d", v)
	}
}

// §11 rule 4: the bound holds for every lock the update waits for, not only inside a step.
func TestLockedRecordFailsAfterTheBound(t *testing.T) {
	db, dsn := dbtest.New(t)
	r0, r1, _ := releases(t)
	updated(t, dsn, r0)
	held, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer held.Rollback()
	if _, err := held.Exec("LOCK TABLE schema_migrations IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	_, err = Update(bounded(t), pool(t, dsn, r1), r1, false)
	if code := sqlState(err); code != "55P03" { // lock_not_available
		t.Fatalf("Update on a locked record: %v (SQLSTATE %q); want 55P03", err, code)
	}
}

// §11 rule 9 item 3: an older program whose connection is still starting when the sessions are
// ended does not fail the update.
func TestStartingSessionDoesNotFailTheUpdate(t *testing.T) {
	_, dsn := dbtest.New(t)
	r0, r1, r2 := releases(t)
	updated(t, dsn, r0)
	updated(t, dsn, r1)
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("application_name", r0.AppName()) // as a session not yet admitted shows
	u.RawQuery = q.Encode()
	var once sync.Once
	if _, err := update(bounded(t), pool(t, dsn, r2), r2, false, options{afterTerminate: func() {
		once.Do(func() {
			db, err := database.Open(context.Background(), u.String())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { db.Close() })
		})
	}}); err != nil {
		t.Fatal(err)
	}
}

// §11 rule 9: an older program does not record an installation over the newer schema that a
// stopped first installation left.
func TestOlderProgramDoesNotInstallOverNewerSchema(t *testing.T) {
	db, dsn := dbtest.New(t)
	r0, _, r2 := releases(t)
	if _, err := Apply(context.Background(), db, r2.Migrations); err != nil {
		t.Fatal(err)
	}
	if _, err := Update(bounded(t), pool(t, dsn, r0), r0, false); err == nil {
		t.Fatal("the older migrate recorded the installation")
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM installation_state").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d installations after the refusal", n)
	}
	updated(t, dsn, r2)
}

// §11 rule 9 item 4: the run releases its lock itself, because a session pooler keeps the database
// session after the run's connection closes.
func TestUpdateReleasesItsLock(t *testing.T) {
	db, dsn := dbtest.New(t)
	r0, _, _ := releases(t)
	held := -1
	if _, err := update(bounded(t), pool(t, dsn, r0), r0, false, options{atEnd: func() {
		if err := db.QueryRow(`SELECT count(*) FROM pg_locks WHERE locktype = 'advisory'
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&held); err != nil {
			t.Error(err)
		}
	}}); err != nil {
		t.Fatal(err)
	}
	if held != 0 {
		t.Fatalf("%d advisory locks held as the run ends", held)
	}
}

// §11 rule 4: a step that cannot lock a table within the bound fails, leaving nothing of itself,
// and succeeds when run again.
func TestLockedTableFailsAfterTheBound(t *testing.T) {
	db, _ := dbtest.New(t)
	if _, err := Apply(context.Background(), db, synthetic(1)); err != nil {
		t.Fatal(err)
	}
	held, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer held.Rollback()
	if _, err := held.Exec("LOCK TABLE t1 IN ACCESS SHARE MODE"); err != nil {
		t.Fatal(err)
	}
	ms := append(synthetic(1), mig(2, "ALTER TABLE t1 ADD COLUMN y integer"))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err = Apply(ctx, db, ms)
	if code := sqlState(err); code != "55P03" { // lock_not_available
		t.Fatalf("Apply on a locked table: %v (SQLSTATE %q); want 55P03", err, code)
	}
	if err := held.Rollback(); err != nil {
		t.Fatal(err)
	}
	if vs := versions(t, db); len(vs) != 1 {
		t.Fatalf("versions after the failure: %v", vs)
	}
	if _, err := Apply(context.Background(), db, ms); err != nil {
		t.Fatalf("run again: %v", err)
	}
}
