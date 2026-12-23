// Package database opens Bronzeward's PostgreSQL database through pgx's database/sql driver
// (persistence-api.md §5: read committed is the default; a read that must show one state takes a
// REPEATABLE READ snapshot).
package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// Program is a Bronzeward program that uses the database (persistence-api.md §11 rule 9).
type Program interface {
	// AppName is the program's session application_name, which names its schema version.
	AppName() string
	// Admit refuses a connection the schema does not admit this program on.
	Admit(context.Context, *pgx.Conn) error
}

// Open connects to dsn and checks the connection. Errors never carry the DSN's password: a parse
// error is replaced by a fixed message (pgx's redaction is best effort and misses
// "password = x"), and a connection error names only user, database and host.
func Open(ctx context.Context, dsn string) (*sql.DB, error) {
	return open(ctx, dsn, nil)
}

// OpenAs is Open for a Bronzeward program: every session is named for it, whatever the DSN says,
// and every new connection is admitted before its first use.
func OpenAs(ctx context.Context, dsn string, p Program) (*sql.DB, error) {
	return open(ctx, dsn, p)
}

func open(ctx context.Context, dsn string, p Program) (*sql.DB, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("database: the DSN does not parse (the parser's message is withheld: it can quote the password)")
	}
	var opts []stdlib.OptionOpenDB
	if p != nil {
		cfg.RuntimeParams["application_name"] = p.AppName()
		opts = append(opts, stdlib.OptionAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
			err := p.Admit(ctx, conn)
			if err != nil {
				_ = conn.Close(ctx) // pgx's driver leaves a refused connection open
			}
			return err
		}))
	}
	db := stdlib.OpenDB(*cfg, opts...)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("database: %w", err)
	}
	return db, nil
}
