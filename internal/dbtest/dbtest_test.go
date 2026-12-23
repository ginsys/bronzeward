package dbtest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// A drop refused because a session has not left yet is repeated until it succeeds or the bound
// passes, the last refusal with the server's detail; any other error ends it at once.
func TestDrop(t *testing.T) {
	busy := &pgconn.PgError{Code: "55006", Detail: "There is 1 other session using the database."}
	other := &pgconn.PgError{Code: "42501"}
	for _, c := range []struct {
		name    string
		answers []error
		within  time.Duration
		calls   int
		want    error
	}{
		{"busy twice, then dropped", []error{busy, busy, nil}, time.Minute, 3, nil},
		{"another error", []error{other, nil}, time.Minute, 1, other},
		{"busy past the bound", []error{busy, nil}, 0, 1, busy},
	} {
		calls := 0
		err := drop(func() error { calls++; return c.answers[calls-1] }, c.within)
		if calls != c.calls || !errors.Is(err, c.want) || c.want == busy && !strings.HasSuffix(err.Error(), busy.Detail) {
			t.Errorf("%s: %d calls, error %v; want %d calls, %v", c.name, calls, err, c.calls, c.want)
		}
	}
}

func TestDecide(t *testing.T) {
	for _, c := range []struct {
		dsn, require string
		skip, fail   bool
	}{
		{"postgres://x", "", false, false},
		{"postgres://x", "1", false, false},
		{"", "", true, false},
		{"", "1", false, true},
		{"", "0", true, false},
	} {
		skip, fail := decide(c.dsn, c.require)
		if skip != c.skip || fail != c.fail {
			t.Errorf("decide(%q, %q) = %v, %v; want %v, %v", c.dsn, c.require, skip, fail, c.skip, c.fail)
		}
	}
}

// The fresh database goes in the path; a DSN whose query names a database would override it in
// pgx, so every test would run against that shared database while cleanup dropped the fresh one.
func TestTestDSN(t *testing.T) {
	const name = "bw_test_0123456789abcdef"
	for _, c := range []struct {
		admin, want string
	}{
		{"postgres://u@h:5432/bronzeward?sslmode=disable", "postgres://u@h:5432/" + name + "?sslmode=disable"},
		{"postgresql://u@h/", "postgresql://u@h/" + name},
		{"postgres://u@h:5432/?dbname=bronzeward&sslmode=disable", ""},
		{"postgres://u@h:5432/bronzeward?database=bronzeward", ""},
		{"postgres://u@h/?sslmode=disable&db%6Eame=bronzeward", ""},
		{"mysql://u@h/bronzeward", ""},
		{"host=h dbname=bronzeward", ""},
	} {
		got, err := testDSN(c.admin, name)
		switch {
		case c.want == "" && err == nil:
			t.Errorf("testDSN(%q) = %q; want a refusal", c.admin, got)
		case c.want != "" && (err != nil || got != c.want):
			t.Errorf("testDSN(%q) = %q, %v; want %q", c.admin, got, err, c.want)
		}
	}
}

// BW_TEST_PG_TEMPLATE names a database that every new one is copied from, so that a release's tests
// run on a newer release's schema (persistence-api.md §11 evidence 1). Empty stays empty.
func TestNamedTemplate(t *testing.T) {
	tp := NewTemplate(t, func(ctx context.Context, db *sql.DB) error {
		_, err := db.ExecContext(ctx, `CREATE TABLE named_template (v text)`)
		return err
	})
	t.Cleanup(tp.Drop)
	t.Setenv("BW_TEST_PG_TEMPLATE", tp.name)
	if !FromTemplate() {
		t.Error("FromTemplate is false with a template named")
	}

	has := func(db *sql.DB) bool {
		t.Helper()
		var ok bool
		if err := db.QueryRow(`SELECT to_regclass('named_template') IS NOT NULL`).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if db, _ := New(t); !has(db) {
		t.Error("New gave a database without the template's table")
	}
	built := NewTemplate(t, func(context.Context, *sql.DB) error { return nil })
	t.Cleanup(built.Drop)
	if db, _ := built.New(t); !has(db) {
		t.Error("NewTemplate built on a database without the template's table")
	}
	if db, _ := Empty(t); has(db) {
		t.Error("Empty gave a database with the template's table")
	}
}

func TestNewGivesAnEmptyDatabase(t *testing.T) {
	db, dsn := Empty(t)
	var n int
	if err := db.QueryRow("SELECT count(*) FROM pg_tables WHERE schemaname = 'public'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("fresh database: %d tables, %v", n, err)
	}
	if dsn == "" {
		t.Fatal("no DSN returned")
	}
}

// A template is built once and every copy is a database of its own: it holds what prepare wrote, a
// row written to one copy is in no other, copies made at the same moment all succeed (concurrent
// CREATE DATABASE from one template is what a package's parallel tests do), and Drop removes it.
func TestTemplateCopies(t *testing.T) {
	tp := NewTemplate(t, func(ctx context.Context, db *sql.DB) error {
		_, err := db.ExecContext(ctx, `CREATE TABLE t (v text); INSERT INTO t VALUES ('prepared')`)
		return err
	})
	t.Cleanup(tp.Drop) // a no-op after the explicit Drop below; ends the template if a copy failed
	t.Run("copies", func(t *testing.T) {
		for i := range 8 {
			t.Run(fmt.Sprint(i), func(t *testing.T) {
				t.Parallel()
				db, _ := tp.New(t)
				if _, err := db.Exec(`INSERT INTO t VALUES ($1)`, fmt.Sprint("copy ", i)); err != nil {
					t.Fatal(err)
				}
				var vs string
				if err := db.QueryRow(`SELECT string_agg(v, ',' ORDER BY v) FROM t`).Scan(&vs); err != nil || vs != fmt.Sprint("copy ", i, ",prepared") {
					t.Fatalf("copy %d holds %q, %v; want its own row and the prepared one", i, vs, err)
				}
			})
		}
	})
	tp.Drop()
	db, _ := New(t)
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM pg_database WHERE datname = $1`, tp.name).Scan(&n); err != nil || n != 0 {
		t.Fatalf("after Drop the template is listed %d times, %v", n, err)
	}
}

// A copy is the database as it was when copied: a row written to the source afterwards is not in
// it, its sequences continue from where the source's were then, and the source keeps working.
func TestCopyIsABackup(t *testing.T) {
	db, _ := New(t)
	for _, q := range []string{`CREATE TABLE t (n bigint GENERATED ALWAYS AS IDENTITY, v text)`,
		`INSERT INTO t (v) VALUES ('before')`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	restored := Copy(t, db)
	var after int64
	if err := db.QueryRow(`INSERT INTO t (v) VALUES ('after') RETURNING n`).Scan(&after); err != nil {
		t.Fatalf("source after the copy: %v", err)
	}
	var vs string
	if err := restored.QueryRow(`SELECT string_agg(v, ',' ORDER BY n) FROM t`).Scan(&vs); err != nil || vs != "before" {
		t.Fatalf("copy holds %q, %v; want before", vs, err)
	}
	var again int64
	if err := restored.QueryRow(`INSERT INTO t (v) VALUES ('again') RETURNING n`).Scan(&again); err != nil || again != after {
		t.Fatalf("copy issued %d, %v; want %d, the number the source issued after the copy", again, err, after)
	}
}
