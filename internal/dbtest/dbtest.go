// Package dbtest gives each test its own PostgreSQL database, created from BW_TEST_PG_DSN (a
// postgres:// URL naming its database in the path, never in a query parameter) and dropped when
// the test ends. Without that variable a test skips, unless BW_REQUIRE_PG=1, when it
// fails: CI's go-db job sets both, so a database that never came up cannot pass as skipped tests.
// A package whose tests all need the same schema builds it once as a Template and copies that.
// With BW_TEST_PG_TEMPLATE set, every database but Empty's starts as a copy of that one.
package dbtest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ginsys/bronzeward/internal/database"
)

// templateEnv names a database that new test databases are copied from. The previous-release job
// sets it to one a newer release's migrate built (persistence-api.md §11 evidence 1).
const templateEnv = "BW_TEST_PG_TEMPLATE"

// New returns a connection pool on a fresh database and that database's DSN. The database is empty,
// or a copy of the one BW_TEST_PG_TEMPLATE names.
func New(t testing.TB) (*sql.DB, string) {
	t.Helper()
	return fresh(t, os.Getenv(templateEnv))
}

// FromTemplate reports whether New copies the database BW_TEST_PG_TEMPLATE names, whose schema may
// hold more than this tree's migrations make.
func FromTemplate() bool { return os.Getenv(templateEnv) != "" }

// Empty is New for a test that needs a database with no schema, whatever BW_TEST_PG_TEMPLATE says.
func Empty(t testing.TB) (*sql.DB, string) {
	t.Helper()
	return fresh(t, "")
}

func fresh(t testing.TB, template string) (*sql.DB, string) {
	t.Helper()
	admin := os.Getenv("BW_TEST_PG_DSN")
	skip, fail := decide(admin, os.Getenv("BW_REQUIRE_PG"))
	if fail {
		t.Fatal("BW_REQUIRE_PG=1 but BW_TEST_PG_DSN is unset")
	}
	if skip {
		t.Skip("BW_TEST_PG_DSN unset")
	}
	return create(t, admin, template)
}

// Copy returns a connection pool on a new database copied from db's, as a backup taken now and
// then restored, dropped when the test ends. PostgreSQL copies only a database no other session
// is connected to, so Copy closes db's idle connections first: db must have none in use, and
// opens new ones when used again.
func Copy(t testing.TB, db *sql.DB) *sql.DB {
	t.Helper()
	var source string
	if err := db.QueryRow(`SELECT current_database()`).Scan(&source); err != nil {
		t.Fatal(err)
	}
	db.SetMaxIdleConns(0)
	db.SetMaxIdleConns(2)
	copied, _ := create(t, os.Getenv("BW_TEST_PG_DSN"), source)
	return copied
}

// Template is a database a test package builds once and its tests copy, each into a database of its
// own, so that a schema that takes half a second to apply is applied once and not once per test.
type Template struct{ admin, name string }

// NewTemplate creates a database, runs prepare on it and closes it, skipping or failing the calling
// test as New does when BW_TEST_PG_DSN is unset. The caller drops it with Drop after the last test.
func NewTemplate(t testing.TB, prepare func(context.Context, *sql.DB) error) *Template {
	t.Helper()
	admin := os.Getenv("BW_TEST_PG_DSN")
	skip, fail := decide(admin, os.Getenv("BW_REQUIRE_PG"))
	if fail {
		t.Fatal("BW_REQUIRE_PG=1 but BW_TEST_PG_DSN is unset")
	}
	if skip {
		t.Skip("BW_TEST_PG_DSN unset")
	}
	var b [8]byte
	rand.Read(b[:])
	name := "bw_tpl_" + hex.EncodeToString(b[:])
	dsn, err := testDSN(admin, name)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	adb, err := database.Open(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	defer adb.Close()
	if _, err := adb.ExecContext(ctx, createStatement(name, os.Getenv(templateEnv))); err != nil {
		t.Fatal(err)
	}
	tp := &Template{admin: admin, name: name}
	db, err := database.Open(ctx, dsn)
	if err == nil {
		err = prepare(ctx, db)
		db.Close() // PostgreSQL copies only a database no session is connected to
	}
	if err != nil {
		tp.Drop()
		t.Fatal(err)
	}
	return tp
}

// New returns a connection pool on a copy of the template and its DSN, dropped when the test ends.
func (tp *Template) New(t testing.TB) (*sql.DB, string) {
	t.Helper()
	return create(t, tp.admin, tp.name)
}

// Drop removes the template, once no test copies it. A second call is a no-op, and a failure
// leaves the template for the server's end.
func (tp *Template) Drop() {
	ctx := context.Background()
	adb, err := database.Open(ctx, tp.admin)
	if err != nil {
		return
	}
	defer adb.Close()
	_ = drop(func() error {
		_, err := adb.ExecContext(ctx, "DROP DATABASE IF EXISTS "+tp.name+" WITH (FORCE)")
		return err
	}, time.Minute)
}

// create makes a database, from template when one is named, and returns a pool on it and its DSN.
func create(t testing.TB, admin, template string) (*sql.DB, string) {
	t.Helper()
	var b [8]byte
	rand.Read(b[:])
	name := "bw_test_" + hex.EncodeToString(b[:])
	dsn, err := testDSN(admin, name)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	adb, err := database.Open(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := adb.ExecContext(ctx, createStatement(name, template)); err != nil {
		adb.Close()
		t.Fatal(err)
	}
	db, err := database.Open(ctx, dsn)
	// One cleanup, in order: close the pool, drop the database, close the admin pool.
	t.Cleanup(func() {
		if db != nil {
			db.Close()
		}
		if err := drop(func() error {
			_, err := adb.ExecContext(context.Background(), "DROP DATABASE "+name+" WITH (FORCE)")
			return err
		}, time.Minute); err != nil {
			t.Errorf("drop %s: %v", name, err)
		}
		adb.Close()
	})
	if err != nil {
		t.Fatal(err)
	}
	return db, dsn
}

// createStatement creates database name, copied from template when one is named.
func createStatement(name, template string) string {
	stmt := "CREATE DATABASE " + name
	if template != "" {
		// PostgreSQL waits a few seconds for the closed sessions to end before it refuses.
		// FILE_COPY (PostgreSQL 15 and later) copies the files and writes no copy of every block to
		// the log, as the default WAL_LOG does: 6 MB of log for a migrated database against 1 kB.
		stmt += " TEMPLATE " + pgx.Identifier{template}.Sanitize() + " STRATEGY FILE_COPY"
	}
	return stmt
}

// drop runs exec, a DROP DATABASE ... WITH (FORCE). PostgreSQL signals the database's sessions,
// waits about 5 s for them to leave and then refuses with SQLSTATE 55006 (object_in_use); a
// session on a slow runner can take longer, so a drop refused so is repeated until within has
// passed. The last refusal carries the server's detail, which says what still used the database.
func drop(exec func() error, within time.Duration) error {
	deadline := time.Now().Add(within)
	for {
		err := exec()
		var pe *pgconn.PgError
		if !errors.As(err, &pe) || pe.Code != "55006" {
			return err
		}
		const pause = 100 * time.Millisecond
		if time.Until(deadline) <= pause { // no repeat starts past the bound
			return fmt.Errorf("%w: %s", err, pe.Detail)
		}
		time.Sleep(pause)
	}
}

// WaitForLockWait polls until some session of this database waits on a lock.
func WaitForLockWait(t testing.TB, db *sql.DB) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("no session started waiting on a lock within 10s")
}

// testDSN is admin with its database replaced by name. It refuses a DSN where pgx would connect
// to another database, as a dbname or database query parameter makes it: the tests would then
// share that database while cleanup dropped the unused fresh one.
func testDSN(admin, name string) (string, error) {
	u, err := url.Parse(admin)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return "", errors.New("BW_TEST_PG_DSN must be a postgres:// URL")
	}
	u.Path = "/" + name
	dsn := u.String()
	cfg, err := pgconn.ParseConfig(dsn)
	if err != nil { // withheld, as database.Open does: the parser's message can quote the password
		return "", errors.New("BW_TEST_PG_DSN does not parse")
	}
	if cfg.Database != name {
		return "", errors.New("BW_TEST_PG_DSN must name its database in the URL path, not in a dbname or database query parameter: each test replaces the path with its own database")
	}
	return dsn, nil
}

func decide(dsn, require string) (skip, fail bool) {
	switch {
	case dsn != "":
		return false, false
	case require == "1":
		return false, true
	default:
		return true, false
	}
}
