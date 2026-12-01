package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/ginsys/bronzeward/internal/id"
)

// maxGrantReason bounds a grant's reason in bytes, as the schema does.
const maxGrantReason = 1024

// AdminGrant is a grant the server's tool wrote.
type AdminGrant struct {
	ID, Principal string // the grant and its subject's principal
}

// GrantAdmin writes an installation-wide admin grant to the human subject of the configured issuer,
// whatever grants exist (persistence-api.md §10.6 "The first admin"). It is the only grant the tool
// writes, it revokes nothing, and no API route does what it does. It records operator, a subject of
// the same issuer, as who granted it, in no role. It creates the two principal rows where they are
// missing and refuses a revoked or listed subject or operator. It asks nothing about recovery mode,
// so it runs before a recovery start's entry too, in the epoch then current. It takes no
// idempotency key: running it twice writes two grants.
func (s *Store) GrantAdmin(ctx context.Context, subject, reason, operator string) (AdminGrant, error) {
	if strings.TrimSpace(reason) == "" || len(reason) > maxGrantReason {
		return AdminGrant{}, fmt.Errorf("grant-admin: the reason must be 1 to %d bytes and not blank", maxGrantReason)
	}
	if operator == "" || subject == "" {
		return AdminGrant{}, errors.New("grant-admin: a subject and an operator are required")
	}
	to, err := EnsureHuman(ctx, s.db, s.denied, s.issuer, subject)
	if err != nil {
		return AdminGrant{}, fmt.Errorf("grant-admin: subject: %w", err)
	}
	by, err := EnsureHuman(ctx, s.db, s.denied, s.issuer, operator)
	if err != nil {
		return AdminGrant{}, fmt.Errorf("grant-admin: operator: %w", err)
	}
	out := AdminGrant{ID: id.New(id.Grant), Principal: to}
	err = s.inToolTx(ctx, func(tx *sql.Tx) (string, error) {
		if s.o.beforeLock != nil {
			s.o.beforeLock()
		}
		if _, _, err := s.lockPrincipals(ctx, tx, "", to, by); err != nil {
			return "", err
		}
		// The act takes the act-order lock, the last wait, so the grant's time follows it.
		act, err := recordToolAct(ctx, tx, by, "grant.create", []string{out.ID, to})
		if err != nil {
			return "", err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO role_grant (id, subject, role, installation, reason, granted_by, epoch, act, at)
			SELECT $1, $2, 'admin', true, $3, $4, epoch, $5, clock_timestamp() FROM installation_state`,
			out.ID, to, reason, by, act)
		return act, err
	})
	if err != nil {
		return AdminGrant{}, fmt.Errorf("grant-admin: %w", err)
	}
	return out, nil
}
