package migrate

import (
	"database/sql"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
)

// A revision's number (PA §3.1, "A revision's number"): the database assigns it as the revision is
// stored, one series per cluster-or-library and name for a fragment or a profile and one per machine
// for an assignment, from 1, in the order the revisions commit, and it never changes.

const revisionDoc = "machine: {}\n"

// A series is where one kind of revision is stored: insert stores a revision of the series named by
// key, in x, and returns its identifier; number reads it back.
type revisionSeries struct {
	name, table string
	insert      func(x execer, s sources, key string) (string, error)
	number      func(t *testing.T, db *sql.DB, rev string) int
}

// stored is what a goroutine's insert reports.
type stored struct {
	rev string
	err error
}

func (c revisionSeries) store(x execer, s sources, key string) stored {
	rev, err := c.insert(x, s, key)
	return stored{rev, err}
}

// put is insert, failing the test on an error. A goroutine calls store: a test's goroutine may not fail it.
func (c revisionSeries) put(t *testing.T, x execer, s sources, key string) string {
	t.Helper()
	rev, err := c.insert(x, s, key)
	if err != nil {
		t.Fatalf("%s %q: %v", c.name, key, err)
	}
	return rev
}

func revisionNumberOf(table string) func(*testing.T, *sql.DB, string) int {
	return func(t *testing.T, db *sql.DB, rev string) int {
		t.Helper()
		var n int
		if err := db.QueryRow(`SELECT number FROM `+table+` WHERE id = $1`, rev).Scan(&n); err != nil {
			t.Fatalf("%s %s: %v", table, rev, err)
		}
		return n
	}
}

// revisionSeriesOf lists the three kinds. A key is a cluster's name ("cluster/<name>" and
// "other/<name>"), the library's ("library/<name>") or a machine ("machine", "other-machine").
func revisionSeriesOf(t *testing.T) []revisionSeries {
	t.Helper()
	fragment := func(x execer, s sources, key string) (string, error) {
		frv, cluster, name := id.New(id.FragmentRevision), any(s.cluster), "registries"
		switch key {
		case "other":
			cluster = s.other
		case "library":
			cluster = nil
		case "site":
			name = "site-dns"
		}
		layer := "override"
		if name == "site-dns" {
			layer = "site"
		}
		_, err := x.Exec(insertFragmentRevision, frv, cluster, name, layer, revisionDoc, s.human)
		return frv, err
	}
	profile := func(x execer, s sources, key string) (string, error) {
		prv, cluster, name := id.New(id.ProfileRevision), any(s.cluster), "workers"
		switch key {
		case "other":
			cluster = s.other
		case "library":
			cluster = nil
		case "storage":
			name = "storage"
		}
		_, err := x.Exec(insertProfileRevision, prv, cluster, name, s.human)
		return prv, err
	}
	assignment := func(x execer, s sources, key string) (string, error) {
		asr, machine, cluster := id.New(id.AssignmentRevision), s.machine, s.cluster
		if key == "other" {
			machine, cluster = s.otherMachine, s.other
		}
		_, err := x.Exec(insertAssignmentRevision, asr, cluster, machine, s.human)
		return asr, err
	}
	return []revisionSeries{
		{"fragment", "fragment_revision", fragment, revisionNumberOf("fragment_revision")},
		{"profile", "profile_revision", profile, revisionNumberOf("profile_revision")},
		{"assignment", "assignment_revision", assignment, revisionNumberOf("assignment_revision")},
	}
}

// Each series counts from 1 and independently of the others: a cluster's name, another cluster's
// name, the library's name (a shared revision has its own series), another name, and for an
// assignment each machine. The rows sourceRows made are the first of their series.
func TestRevisionNumbers(t *testing.T) {
	db, _ := installed(t)
	s := sourceRows(t, db)
	for _, c := range []struct {
		table, rev string
		want       int
	}{{"fragment_revision", s.frv1, 1}, {"fragment_revision", s.frv2, 2}, {"fragment_revision", s.frvOther, 1},
		{"fragment_revision", s.frvSite, 1}, {"profile_revision", s.prv, 1}, {"assignment_revision", s.asr, 1}} {
		if got := revisionNumberOf(c.table)(t, db, c.rev); got != c.want {
			t.Errorf("%s %s: number %d; want %d", c.table, c.rev, got, c.want)
		}
	}
	for _, c := range revisionSeriesOf(t) {
		keys := map[string]int{"cluster": 1, "other": 1, "library": 0}
		if c.name == "assignment" {
			delete(keys, "library")
		}
		// The series the fixtures already hold continue from them; the others start at 1.
		have := map[string]int{}
		switch c.name {
		case "fragment":
			have["cluster"], have["other"] = 2, 1
		case "profile":
			have["cluster"] = 1
		case "assignment":
			have["cluster"] = 1
		}
		for key := range keys {
			for i := 1; i <= 2; i++ {
				rev := c.put(t, db, s, key)
				if got, want := c.number(t, db, rev), have[key]+i; got != want {
					t.Errorf("%s series %q, revision %d: number %d; want %d", c.name, key, i, got, want)
				}
			}
		}
	}
	// A name of its own in the cluster starts again at 1.
	if got := revisionNumberOf("fragment_revision")(t, db, revisionSeriesOf(t)[0].put(t, db, s, "site")); got != 2 {
		t.Errorf("second revision of site-dns: number %d; want 2", got)
	}
	if got := revisionNumberOf("profile_revision")(t, db, revisionSeriesOf(t)[1].put(t, db, s, "storage")); got != 1 {
		t.Errorf("first revision of storage: number %d; want 1", got)
	}
}

// A number is the database's: an INSERT that supplies one gets the next of its series instead, and
// the stored one cannot be changed (the table is immutable, BW001), or reused (the unique index,
// the backstop of the lock, shown by turning the trigger off).
func TestRevisionNumberIsTheDatabases(t *testing.T) {
	db, _ := installed(t)
	s := sourceRows(t, db)
	frv := id.New(id.FragmentRevision)
	mustExec(t, db, `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at, number)
		VALUES ($1, $2, 'registries', 'override', $3, $4, '[]', now(), 99)`, frv, s.cluster, revisionDoc, s.human)
	if got := revisionNumberOf("fragment_revision")(t, db, frv); got != 3 {
		t.Errorf("a supplied number 99: stored %d; want 3", got)
	}
	for _, c := range []struct{ table, id string }{{"fragment_revision", frv}, {"profile_revision", s.prv}, {"assignment_revision", s.asr}} {
		if _, err := db.Exec(`UPDATE `+c.table+` SET number = 50 WHERE id = $1`, c.id); sqlState(err) != ImmutableSQLState {
			t.Errorf("%s: an update of the number: %v; want SQLSTATE %s", c.table, err, ImmutableSQLState)
		}
	}
	// With the trigger off, the unique index refuses a number a series already holds.
	for _, c := range []struct {
		table, q string
		args     []any
	}{
		{"fragment_revision", `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at, number)
			VALUES ($1, $2, 'registries', 'override', $3, $4, '[]', now(), 1)`, []any{id.New(id.FragmentRevision), s.cluster, revisionDoc, s.human}},
		{"profile_revision", `INSERT INTO profile_revision (id, cluster, name, author, created_at, number) VALUES ($1, $2, 'workers', $3, now(), 1)`,
			[]any{id.New(id.ProfileRevision), s.cluster, s.human}},
		{"assignment_revision", `INSERT INTO assignment_revision (id, cluster, machine, author, created_at, number) VALUES ($1, $2, $3, $4, now(), 1)`,
			[]any{id.New(id.AssignmentRevision), s.cluster, s.machine, s.human}},
	} {
		func() {
			tx, err := db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback() }()
			mustExec(t, tx, `ALTER TABLE `+c.table+` DISABLE TRIGGER number`)
			if _, err := tx.Exec(c.q, c.args...); sqlState(err) != "23505" {
				t.Errorf("%s: a number its series holds: %v; want SQLSTATE 23505", c.table, err)
			}
		}()
	}
}

// An insert that rolls back stores nothing and uses no number, so a series has no gap; a revision
// that commits keeps its number whatever happens to the draft that made it.
func TestRevisionNumberRollbackLeavesNoGap(t *testing.T) {
	db, _ := installed(t)
	s := sourceRows(t, db)
	for _, c := range revisionSeriesOf(t) {
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		lost := c.put(t, tx, s, "cluster")
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM `+c.table+` WHERE id = $1`, lost).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s: rolled back revision stored: %d, %v", c.name, n, err)
		}
		next := c.put(t, db, s, "cluster")
		want := map[string]int{"fragment": 3, "profile": 2, "assignment": 2}[c.name]
		if got := c.number(t, db, next); got != want {
			t.Errorf("%s: number after a rolled back insert: %d; want %d", c.name, got, want)
		}
	}
}

// waitForAdvisoryWait reads, until it sees one, a session waiting for an advisory lock in this
// database, and fails the test after five seconds.
func waitForAdvisoryWait(t *testing.T, db *sql.DB) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no session waited for an advisory lock")
}

// PA §5 rule 5: two stores of one series do not run side by side. The second waits for the first
// to commit and then takes the next number, so numbers grow in commit order and are never equal;
// a store of another series does not wait. Read committed is the default level of every
// request transaction.
func TestRevisionNumberRace(t *testing.T) {
	db, _ := installed(t)
	s := sourceRows(t, db)
	for _, c := range revisionSeriesOf(t) {
		first, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		a := c.put(t, first, s, "cluster")
		// Control: another series stores while the first is open.
		other := make(chan stored, 1)
		go func() { other <- c.store(db, s, "other") }()
		select {
		case r := <-other:
			if r.err != nil {
				t.Fatalf("%s: a store of another series: %v", c.name, r.err)
			}
			if got := c.number(t, db, r.rev); got != map[string]int{"fragment": 2, "profile": 1, "assignment": 1}[c.name] {
				t.Errorf("%s: another series' number %d", c.name, got)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: a store of another series waited", c.name)
		}
		second := make(chan stored, 1)
		go func() { second <- c.store(db, s, "cluster") }()
		waitForAdvisoryWait(t, db)
		select {
		case r := <-second:
			t.Fatalf("%s: a second store of the series did not wait for the first (%s, %v)", c.name, r.rev, r.err)
		case <-time.After(100 * time.Millisecond):
		}
		if err := first.Commit(); err != nil {
			t.Fatal(err)
		}
		var b stored
		select {
		case b = <-second:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the second store did not finish after the first committed", c.name)
		}
		if b.err != nil {
			t.Fatalf("%s: the second store: %v", c.name, b.err)
		}
		na, nb := c.number(t, db, a), c.number(t, db, b.rev)
		want := map[string]int{"fragment": 3, "profile": 2, "assignment": 2}[c.name]
		if na != want || nb != want+1 {
			t.Errorf("%s: numbers %d then %d; want %d then %d", c.name, na, nb, want, want+1)
		}
	}
}

// Under REPEATABLE READ the number is read from a snapshot that cannot see a store committed
// after it, so the insert is refused by the unique index and never duplicates a number. No request
// transaction runs at that level (internal/api/tx.go attempt uses the default; REPEATABLE READ is
// readSnapshot's, which is read only).
func TestRevisionNumberRepeatableReadRefuses(t *testing.T) {
	db, _ := installed(t)
	s := sourceRows(t, db)
	for _, c := range revisionSeriesOf(t) {
		tx, err := db.BeginTx(t.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
		if err != nil {
			t.Fatal(err)
		}
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM ` + c.table).Scan(&n); err != nil { // the snapshot is taken here
			t.Fatal(err)
		}
		committed := c.put(t, db, s, "cluster")
		func() {
			defer func() { _ = tx.Rollback() }()
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("%s: %v", c.name, r)
				}
			}()
			dup := id.New(map[string]id.Prefix{"fragment": id.FragmentRevision, "profile": id.ProfileRevision, "assignment": id.AssignmentRevision}[c.name])
			var err error
			switch c.name {
			case "fragment":
				_, err = tx.Exec(insertFragmentRevision, dup, s.cluster, "registries", "override", revisionDoc, s.human)
			case "profile":
				_, err = tx.Exec(insertProfileRevision, dup, s.cluster, "workers", s.human)
			default:
				_, err = tx.Exec(insertAssignmentRevision, dup, s.cluster, s.machine, s.human)
			}
			if st := sqlState(err); st != "23505" && st != "40001" {
				t.Errorf("%s: a store at REPEATABLE READ after %s committed: %v; want SQLSTATE 23505 or 40001", c.name, committed, err)
			}
		}()
	}
}
