package auth

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/id"
)

// renew runs Store.Renew for p in a transaction of its own and commits it, as the API's request
// transaction does (its caller writes the act).
func renew(t *testing.T, s *Store, db *sql.DB, p Principal) (Issued, error) {
	t.Helper()
	var out Issued
	err := inTx(t.Context(), db, func(tx *sql.Tx) error {
		var err error
		out, err = s.Renew(t.Context(), tx, p)
		return err
	})
	return out, err
}

func callerOf(is Issued) Principal {
	return Principal{Kind: Service, ID: is.Identity, TokenID: is.TokenID}
}

// §10.3.1: a renewal is the rotation of the caller's own identity that keeps roles, permissions
// and the replaced token's lifetime; one token is valid after; it writes no act itself.
func TestRenewKeepsGrantAndLifetime(t *testing.T) {
	db := migrated(t)
	s := storeFor(db)
	old, err := s.Issue(t.Context(), "renewer", []Role{Viewer, Publisher}, []Permission{KeyReplacement, Inventory}, 7*24*time.Hour, "h-all", "h-operator")
	if err != nil {
		t.Fatal(err)
	}
	acts := count(t, db, "SELECT count(*) FROM act")
	got, err := renew(t, s, db, callerOf(old))
	if err != nil {
		t.Fatal(err)
	}
	if !tokenShape.MatchString(got.Token) || got.Identity != old.Identity || len(got.Replaced) != 1 || got.Replaced[0] != old.TokenID {
		t.Fatalf("renewed: %+v", got)
	}
	var roles, permissions string
	var same bool
	if err := db.QueryRow(`SELECT array_to_string(n.roles, ','), array_to_string(n.permissions, ','), n.expires_at - n.issued_at = o.expires_at - o.issued_at
		FROM automation_token n, automation_token o WHERE n.id = $1 AND o.id = $2`, got.TokenID, old.TokenID).Scan(&roles, &permissions, &same); err != nil {
		t.Fatal(err)
	}
	if roles != "viewer,publisher" || permissions != "key-replacement,inventory" || !same {
		t.Errorf("roles %q, permissions %q, same lifetime %v", roles, permissions, same)
	}
	if unrevoked(t, db, old.Identity) != 1 {
		t.Error("a renewal left other than one unrevoked token")
	}
	if n := count(t, db, "SELECT count(*) FROM act"); n != acts {
		t.Errorf("%d acts became %d: the request writes the renewal's act, not the store", acts, n)
	}
	if _, err := automationVerifier(db, testAuth(testIssuerURL)).Authenticate(t.Context(), "Bearer "+old.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("the replaced token authenticates: %v", err)
	}
	if _, err := automationVerifier(db, testAuth(testIssuerURL)).Authenticate(t.Context(), "Bearer "+got.Token); err != nil {
		t.Errorf("the new token: %v", err)
	}
}

// A renewal replaces the caller's own token and nothing else: where that token is no longer the
// identity's valid one, or the identity is revoked or denied, it refuses and writes nothing.
func TestRenewRefuses(t *testing.T) {
	for _, c := range []struct {
		name  string
		want  error
		setup func(t *testing.T, db *sql.DB, cfg *config.Auth, s *Store, old Issued) Principal
	}{
		{"the token revoked by the tool", ErrUnauthenticated, func(t *testing.T, _ *sql.DB, _ *config.Auth, s *Store, old Issued) Principal {
			if _, err := s.Revoke(t.Context(), old.Identity, "h-operator"); err != nil {
				t.Fatal(err)
			}
			return callerOf(old)
		}},
		{"the token replaced by a rotation", ErrUnauthenticated, func(t *testing.T, _ *sql.DB, _ *config.Auth, s *Store, old Issued) Principal {
			if _, err := s.Rotate(t.Context(), old.Identity, nil, nil, DefaultExpiry, "h-operator"); err != nil {
				t.Fatal(err)
			}
			return callerOf(old)
		}},
		{"the token expired", ErrUnauthenticated, func(t *testing.T, db *sql.DB, _ *config.Auth, _ *Store, old Issued) Principal {
			mustExec(t, db, `UPDATE automation_token SET issued_at = now() - interval '2 hours', expires_at = now() - interval '1 hour' WHERE id = $1`, old.TokenID)
			return callerOf(old)
		}},
		{"the token from an earlier epoch", ErrUnauthenticated, func(t *testing.T, db *sql.DB, _ *config.Auth, _ *Store, old Issued) Principal {
			newEpoch(t, db)
			return callerOf(old)
		}},
		{"a token of another identity", ErrUnauthenticated, func(t *testing.T, _ *sql.DB, _ *config.Auth, s *Store, old Issued) Principal {
			other, err := s.Issue(t.Context(), "other", []Role{Author}, nil, DefaultExpiry, "h-all", "h-operator")
			if err != nil {
				t.Fatal(err)
			}
			return Principal{Kind: Service, ID: old.Identity, TokenID: other.TokenID}
		}},
		{"a human", ErrUnauthenticated, func(*testing.T, *sql.DB, *config.Auth, *Store, Issued) Principal {
			return Principal{Kind: Human, Issuer: testIssuerURL, Subject: "h-all"}
		}},
		{"the identity revoked", ErrIdentityRevoked, func(t *testing.T, db *sql.DB, _ *config.Auth, _ *Store, old Issued) Principal {
			if err := revokeIdentity(t, db, old.Identity); err != nil {
				t.Fatal(err)
			}
			return callerOf(old)
		}},
		{"the identifier in deniedSubjects", ErrIdentityRevoked, func(_ *testing.T, _ *sql.DB, cfg *config.Auth, _ *Store, old Issued) Principal {
			cfg.DeniedSubjects = []config.DeniedSubject{{Identity: old.Identity, Name: "elsewhere"}}
			return callerOf(old)
		}},
		{"the name in deniedSubjects", ErrIdentityRevoked, func(_ *testing.T, _ *sql.DB, cfg *config.Auth, _ *Store, old Issued) Principal {
			cfg.DeniedSubjects = []config.DeniedSubject{{Identity: id.New(id.Principal), Name: "refused"}}
			return callerOf(old)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			db := migrated(t)
			plain := storeFor(db)
			old, err := plain.Issue(t.Context(), "refused", []Role{Author}, []Permission{Inventory}, DefaultExpiry, "h-all", "h-operator")
			if err != nil {
				t.Fatal(err)
			}
			cfg := testAuth(testIssuerURL)
			p := c.setup(t, db, &cfg, plain, old)
			tokens := count(t, db, "SELECT count(*) FROM automation_token")
			live := count(t, db, "SELECT count(*) FROM automation_token WHERE revoked_at IS NULL")
			if _, err := renew(t, NewStore(db, cfg), db, p); !errors.Is(err, c.want) {
				t.Fatalf("got %v; want %v", err, c.want)
			}
			if n := count(t, db, "SELECT count(*) FROM automation_token"); n != tokens {
				t.Errorf("%d tokens became %d", tokens, n)
			}
			if n := count(t, db, "SELECT count(*) FROM automation_token WHERE revoked_at IS NULL"); n != live {
				t.Errorf("%d valid tokens became %d", live, n)
			}
		})
	}
}

// A token that expires while its renewal waits for the principal lock does not renew: the check
// reads the clock after the wait, not the transaction's start. The renewal starts before the
// expiry, waits behind a holder of the lock until after it, and is then refused with no write.
func TestRenewRefusesATokenThatExpiredDuringTheLockWait(t *testing.T) {
	db := migrated(t)
	s := storeFor(db)
	old := issued(t, s, "expiring")
	mustExec(t, db, `UPDATE automation_token SET issued_at = now() - interval '1 hour', expires_at = now() + interval '3 seconds' WHERE id = $1`, old.TokenID)
	holder, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback() }()
	if _, err := holder.ExecContext(t.Context(), `SELECT 1 FROM principal WHERE id = $1 FOR UPDATE`, old.Identity); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := renew(t, s, db, callerOf(old))
		done <- err
	}()
	// The case runs only if the renewal's transaction began before the token expired and is waiting
	// for the lock: a slow start would make the refusal true of the old check too.
	var expires time.Time
	if err := db.QueryRow(`SELECT expires_at FROM automation_token WHERE id = $1`, old.TokenID).Scan(&expires); err != nil {
		t.Fatal(err)
	}
	waiting := false
	for range 40 {
		if count(t, db, `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database() AND xact_start < $1`, expires) > 0 {
			waiting = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !waiting {
		t.Fatal("the renewal never waited for the principal lock: the case did not run")
	}
	time.Sleep(3500 * time.Millisecond)
	if err := holder.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("got %v; want ErrUnauthenticated", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the renewal never finished")
	}
	if n := count(t, db, "SELECT count(*) FROM automation_token WHERE owner = $1", old.Identity); n != 1 || unrevoked(t, db, old.Identity) != 1 {
		t.Errorf("%d tokens, %d unrevoked: the refused renewal wrote", n, unrevoked(t, db, old.Identity))
	}
}
