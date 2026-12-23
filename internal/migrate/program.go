package migrate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	_ "embed"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// previous holds p, the schema version of the release published before this one (§11 rule 7); it
// is the binary's own until a second release. A file, so a release check reads it as it is.
//
//go:embed previous
var previousFile string

// Program is a release's schema versions (§11 rule 7): the migrations it embeds, whose count is
// its own version n, and p, the n of the release published before it.
type Program struct {
	Migrations []Migration
	Previous   int
}

// Current is this binary's program.
func Current() (Program, error) {
	ms, err := Embedded()
	if err != nil {
		return Program{}, err
	}
	p, err := strconv.Atoi(strings.TrimSpace(previousFile))
	if err != nil || p < 1 || p > len(ms) {
		return Program{}, fmt.Errorf("migrations: previous holds %q, not a version from 1 to %d", previousFile, len(ms))
	}
	return Program{ms, p}, nil
}

// appPrefix starts every Bronzeward program's application_name; its n follows.
const appPrefix = "bronzeward/"

// AppName names the program's sessions, so that migrate can end the ones below the floor.
func (p Program) AppName() string { return appPrefix + strconv.Itoa(len(p.Migrations)) }

// Admit refuses a new connection when the floor is above the program (§11 rule 9 item 4). A
// database with no schema yet admits every program.
func (p Program) Admit(ctx context.Context, conn *pgx.Conn) error {
	var floor int
	err := conn.QueryRow(ctx, "SELECT floor FROM schema_floor").Scan(&floor)
	var pe *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows), errors.As(err, &pe) && pe.Code == "42P01": // undefined_table
		return nil
	case err != nil:
		return fmt.Errorf("schema: the floor: %w", err)
	}
	return admits(floor, len(p.Migrations))
}

func admits(floor, n int) error {
	if floor > n {
		return fmt.Errorf("schema: the floor is %d and this program's schema version is %d: the program is too old for this database; run the current release", floor, n)
	}
	return nil
}

// querier is *sql.DB, *sql.Tx or *sql.Conn.
type querier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// readFloor reads the floor, 0 while none is recorded.
func readFloor(ctx context.Context, q querier) (int, error) {
	var exists bool
	if err := q.QueryRowContext(ctx, "SELECT to_regclass('schema_floor') IS NOT NULL").Scan(&exists); err != nil || !exists {
		return 0, err
	}
	var floor int
	err := q.QueryRowContext(ctx, "SELECT floor FROM schema_floor").Scan(&floor)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return floor, err
}

// Updated says what an update did.
type Updated struct {
	Applied []int
	Version int // the highest migration recorded
	Epoch   string
	Created bool
}

// Update is migrate's run (§11 rule 9): it raises the floor to p, ends the sessions of programs
// below the floor, applies the missing migrations and records the installation. It refuses a
// database whose highest migration is below p, a skipped release, unless the operator says every
// server is stopped. On a newer schema that admits p it changes nothing. Every step can be run
// again after an interruption.
func Update(ctx context.Context, db *sql.DB, p Program, serversStopped bool) (Updated, error) {
	return update(ctx, db, p, serversStopped, options{})
}

func update(ctx context.Context, db *sql.DB, p Program, serversStopped bool, o options) (Updated, error) {
	var u Updated
	conn, err := db.Conn(ctx)
	if err != nil {
		return u, fmt.Errorf("migrate: %w", err)
	}
	// The whole run holds the advisory lock on one session, so that no other run acts between
	// its check and its last write. It is released explicitly, because a session pooler keeps
	// the database session, and the session is discarded with its lock bound.
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(ctx, "SELECT pg_advisory_unlock_all()")
		if o.atEnd != nil {
			o.atEnd()
		}
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	}()
	// §11 rule 4: the wait for another run is not bounded; every lock after it is.
	for _, q := range []string{
		"SELECT pg_advisory_lock(" + strconv.FormatInt(lockKey, 10) + ")",
		"SET lock_timeout = '5s'",
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			return u, fmt.Errorf("migrate: %w", err)
		}
	}
	if err := raiseFloor(ctx, conn, p, serversStopped, o); err != nil {
		return u, fmt.Errorf("migrate: %w", err)
	}
	if o.afterFloor != nil {
		o.afterFloor()
	}
	if err := endSessionsBelowFloor(ctx, conn, o); err != nil {
		return u, fmt.Errorf("migrate: ending the sessions of older servers: %w", err)
	}
	if o.afterSessions != nil {
		o.afterSessions()
	}
	if u.Applied, err = applyOn(ctx, conn, p.Migrations, o); err != nil {
		return u, err
	}
	if u.Epoch, u.Created, err = installOn(ctx, conn, len(p.Migrations), p.Previous, o); err != nil {
		return u, err
	}
	if u.Created {
		if o.afterInstall != nil {
			o.afterInstall()
		}
		// A first installation had no floor before it committed one: a server admitted until
		// then is ended now.
		if err := endSessionsBelowFloor(ctx, conn, o); err != nil {
			return u, fmt.Errorf("migrate: ending the sessions of older servers: %w", err)
		}
	}
	if err := conn.QueryRowContext(ctx, "SELECT max(version) FROM schema_migrations").Scan(&u.Version); err != nil {
		return u, fmt.Errorf("migrate: %w", err)
	}
	return u, nil
}

// setFloor raises the floor to $1, and records it where there is none.
const setFloor = `INSERT INTO schema_floor AS f (floor) VALUES ($1)
	ON CONFLICT (singleton) DO UPDATE SET floor = excluded.floor WHERE f.floor < excluded.floor`

// raiseFloor checks, on an installed database, that the update is allowed, and raises the floor
// to p if it is lower, in one transaction that commits before anything else happens. A database
// with no installation has no server to keep out; its floor is written with the installation.
func raiseFloor(ctx context.Context, conn *sql.Conn, p Program, serversStopped bool, o options) error {
	return inTx(ctx, conn, o, func(tx *sql.Tx) error {
		var installed bool
		if err := tx.QueryRowContext(ctx, "SELECT to_regclass('installation_state') IS NOT NULL").Scan(&installed); err != nil || !installed {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT FROM installation_state)").Scan(&installed); err != nil || !installed {
			return err
		}
		recorded, err := recordedMigrations(ctx, tx)
		if err != nil {
			return err
		}
		highest := 0
		for v, r := range recorded {
			highest = max(highest, v)
			i := slices.IndexFunc(p.Migrations, func(m Migration) bool { return m.Version == v })
			if i >= 0 && (r.name != p.Migrations[i].Name || r.checksum != p.Migrations[i].Checksum) {
				return fmt.Errorf("migration %d was applied with another name or checksum: edited after it was applied", v)
			}
		}
		floor, err := readFloor(ctx, tx)
		if err != nil {
			return err
		}
		if err := admits(floor, len(p.Migrations)); err != nil {
			return err
		}
		if highest < p.Previous && !serversStopped {
			return fmt.Errorf("the database is at schema version %d and this release follows one at %d: a release was skipped; stop every server, confirm that they are stopped, and run migrate -servers-stopped", highest, p.Previous)
		}
		_, err = tx.ExecContext(ctx, setFloor, p.Previous)
		return err
	})
}

// olderSessions are the sessions of this database held by programs below the floor $1; 12 is one
// past appPrefix.
const olderSessions = ` FROM pg_stat_activity
	WHERE datname = current_database() AND pid <> pg_backend_pid()
	AND CASE WHEN application_name ~ '^` + appPrefix + `[0-9]{1,9}$'
		THEN substr(application_name, 12)::integer < $1 ELSE false END`

// endSessionsBelowFloor ends them and fails if one is left. It runs outside a transaction, so that
// each read of pg_stat_activity is current. A program that is still starting shows as a session
// until its admission refuses it, so it is tried again before the update fails.
func endSessionsBelowFloor(ctx context.Context, conn *sql.Conn, o options) error {
	floor, err := readFloor(ctx, conn)
	if err != nil || floor == 0 {
		return err
	}
	for try := 1; ; try++ {
		if _, err := conn.ExecContext(ctx, "SELECT pg_terminate_backend(pid, 10000)"+olderSessions, floor); err != nil {
			return err
		}
		if o.afterTerminate != nil {
			o.afterTerminate()
		}
		var left int
		if err := conn.QueryRowContext(ctx, "SELECT count(*)"+olderSessions, floor).Scan(&left); err != nil {
			return err
		}
		switch {
		case left == 0:
			return nil
		case try == 10:
			return fmt.Errorf("%d sessions below the floor %d did not end", left, floor)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}
