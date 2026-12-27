package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/id"
)

// Automation tokens (persistence-api.md §10.2): bwt_<tok id>.<secret>, the secret 256 random
// bits in unpadded base64url. Only its SHA-256 is stored.
const tokenPrefix = "bwt_"

const (
	DefaultExpiry = 30 * 24 * time.Hour // choice §17.17
	MaxExpiry     = 90 * 24 * time.Hour // the schema's CHECK says 2160 hours
)

// Issued is a new token. Token is shown once and never stored.
type Issued struct {
	Identity    string
	TokenID     string
	Token       string
	Expires     time.Time
	Replaced    []string // the tokens it revoked: at most the identity's one unrevoked token
	Roles       []Role
	Permissions []Permission
	act         string // the act recording the issue
}

// Store is the token tool's database side: the only way to issue, rotate, list or revoke
// tokens (§10.2). Every transaction that issues or revokes a token first locks the identity's
// principal row FOR UPDATE, the lock identity revocation takes.
type Store struct {
	db     *sql.DB
	issuer string // operators and responsible humans are this issuer's subjects
	denied Denied
	o      storeOptions
}

// storeOptions are test hooks and the lock control; the zero value is production behaviour.
type storeOptions struct {
	noPrincipalLock bool                // the control: no FOR UPDATE on the principal row
	afterRevokeOld  func()              // in an issuing or revoking transaction, after revoking the unrevoked token
	beforeLock      func()              // in a token tool transaction, after it began and before the principal locks
	commit          func(*sql.Tx) error // replaces tx.Commit in token tool transactions
}

// inToolTx runs fn in a token tool transaction, after taking the installation state lock
// (lockEpoch); fn returns the id of the act it recorded, if any. An error from COMMIT leaves the
// outcome to the server and is resolved by reading (persistence-api.md §5 rule 6): the act is
// written in the same transaction, so its row says whether the transaction committed.
func (s *Store) inToolTx(ctx context.Context, fn func(*sql.Tx) (act string, err error)) error {
	var act string
	err := inTxCommit(ctx, s.db, func(tx *sql.Tx) error {
		if err := lockEpoch(ctx, tx); err != nil {
			return err
		}
		var err error
		act, err = fn(tx)
		return err
	}, s.commitFn())
	if !errors.Is(err, errCommit) || act == "" {
		return err
	}
	// The request's own context may be what ended the commit.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	var n int
	if rerr := s.db.QueryRowContext(rctx, `SELECT count(*) FROM act WHERE id = $1`, act).Scan(&n); rerr != nil {
		return fmt.Errorf("%w; whether act %s committed is unknown (%v): see token list", err, act, rerr)
	}
	if n == 0 {
		return err
	}
	return nil
}

// issuing runs fn, which issues a token, in a tool transaction. Resolving a lost COMMIT reply
// matters most here: assuming failure would lose the only copy of a committed token's secret,
// after a rotation had revoked the one it replaced.
func (s *Store) issuing(ctx context.Context, fn func(*sql.Tx) (Issued, error)) (Issued, error) {
	var out Issued
	if err := s.inToolTx(ctx, func(tx *sql.Tx) (string, error) {
		var err error
		out, err = fn(tx)
		return out.act, err
	}); err != nil {
		return Issued{}, err
	}
	return out, nil
}

func (s *Store) commitFn() func(*sql.Tx) error {
	if s.o.commit != nil {
		return s.o.commit
	}
	return (*sql.Tx).Commit
}

func NewStore(db *sql.DB, a config.Auth) *Store {
	return &Store{db: db, issuer: a.OIDC.Issuer, denied: NewDenied(a.DeniedSubjects)}
}

// Issue creates the service identity name, with the human responsible for it, and its first
// token, holding roles and permissions (none if permissions is empty). operator is recorded in
// the act.
func (s *Store) Issue(ctx context.Context, name string, roles []Role, permissions []Permission, expiry time.Duration, responsible, operator string) (Issued, error) {
	if name == "" {
		return Issued{}, errors.New("token: a service identity needs a name")
	}
	// A restore can free the name of a revoked identity created after the backup (§10.4, #391):
	// a listed name is refused as the unique index refuses it while that identity's row exists.
	if s.denied.Service("", name) {
		return Issued{}, fmt.Errorf("token: %w: the name %s is in deniedSubjects", ErrIdentityRevoked, name)
	}
	if err := checkGrant(roles, expiry); err != nil {
		return Issued{}, err
	}
	if err := checkPermissions(permissions); err != nil {
		return Issued{}, err
	}
	resp, err := EnsureHuman(ctx, s.db, s.denied, s.issuer, responsible)
	if err != nil {
		return Issued{}, fmt.Errorf("token: responsible human: %w", err)
	}
	op, err := EnsureHuman(ctx, s.db, s.denied, s.issuer, operator)
	if err != nil {
		return Issued{}, fmt.Errorf("token: operator: %w", err)
	}
	identity := id.New(id.Principal)
	out, err := s.issuing(ctx, func(tx *sql.Tx) (Issued, error) {
		if s.o.beforeLock != nil {
			s.o.beforeLock()
		}
		if _, _, err := s.lockPrincipals(ctx, tx, "", resp, op); err != nil {
			return Issued{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO principal (id, kind, name, responsible, created_at)
			VALUES ($1, 'service', $2, $3, now())`, identity, name, resp); err != nil {
			return Issued{}, err
		}
		return s.issue(ctx, tx, identity, roles, permissions, expiry, op, "token.issue")
	})
	if err != nil {
		return Issued{}, fmt.Errorf("token: issue: %w", err)
	}
	return out, nil
}

// Rotate issues identity a new token and revokes its unrevoked one, expired or not, in one
// transaction; it is also the reissue after a restore (§12.3). roles nil keeps the latest
// token's, and so does permissions nil; an empty permissions clears them. A renewal of a caller's
// own token (§10.3.1) is this rotation with both nil. It refuses a revoked identity and one that
// deniedSubjects lists.
func (s *Store) Rotate(ctx context.Context, identity string, roles []Role, permissions []Permission, expiry time.Duration, operator string) (Issued, error) {
	if err := id.MustHave(identity, id.Principal); err != nil {
		return Issued{}, fmt.Errorf("token: %w", err)
	}
	// Its name is checked under the lock, once the row is read.
	if s.denied.Service(identity, "") {
		return Issued{}, fmt.Errorf("token: %w: %s is in deniedSubjects", ErrIdentityRevoked, identity)
	}
	check := checkExpiry(expiry)
	if roles != nil {
		check = checkGrant(roles, expiry)
	}
	if check == nil {
		check = checkPermissions(permissions)
	}
	if check != nil {
		return Issued{}, check
	}
	op, err := EnsureHuman(ctx, s.db, s.denied, s.issuer, operator)
	if err != nil {
		return Issued{}, fmt.Errorf("token: operator: %w", err)
	}
	out, err := s.issuing(ctx, func(tx *sql.Tx) (Issued, error) {
		if s.o.beforeLock != nil {
			s.o.beforeLock()
		}
		revoked, name, err := s.lockPrincipals(ctx, tx, identity, op)
		if err != nil {
			return Issued{}, err
		}
		switch {
		case revoked:
			return Issued{}, fmt.Errorf("%w: %s", ErrIdentityRevoked, identity)
		case s.denied.Service(identity, name):
			return Issued{}, fmt.Errorf("%w: %s's name %s is in deniedSubjects", ErrIdentityRevoked, identity, name)
		}
		grant, held := roles, permissions
		if grant == nil || held == nil {
			var r, p string
			// The last issued token's grant: seq, not issued_at, orders tokens by replacement.
			if err := tx.QueryRowContext(ctx, `SELECT array_to_string(roles, ','), array_to_string(permissions, ',')
				FROM automation_token WHERE owner = $1 ORDER BY seq DESC LIMIT 1`, identity).Scan(&r, &p); err != nil {
				return Issued{}, err
			}
			if grant == nil {
				grant = ParseRoles(r)
			}
			if held == nil {
				held = ParsePermissions(p)
			}
		}
		return s.issue(ctx, tx, identity, grant, held, expiry, op, "token.rotate")
	})
	if err != nil {
		return Issued{}, fmt.Errorf("token: rotate: %w", err)
	}
	return out, nil
}

// Revoke revokes identity's unrevoked token without revoking the identity; Rotate issues it a
// new one. It returns what it revoked and records an act only if that is something.
func (s *Store) Revoke(ctx context.Context, identity, operator string) ([]string, error) {
	if err := id.MustHave(identity, id.Principal); err != nil {
		return nil, fmt.Errorf("token: %w", err)
	}
	op, err := EnsureHuman(ctx, s.db, s.denied, s.issuer, operator)
	if err != nil {
		return nil, fmt.Errorf("token: operator: %w", err)
	}
	var revoked []string
	err = s.inToolTx(ctx, func(tx *sql.Tx) (string, error) {
		if s.o.beforeLock != nil {
			s.o.beforeLock()
		}
		if _, _, err := s.lockPrincipals(ctx, tx, identity, op); err != nil {
			return "", err
		}
		var err error
		if revoked, err = revokeTokens(ctx, tx, identity); err != nil || len(revoked) == 0 {
			return "", err
		}
		if s.o.afterRevokeOld != nil {
			s.o.afterRevokeOld()
		}
		return recordToolAct(ctx, tx, op, "token.revoke", append([]string{identity}, revoked...))
	})
	if err != nil {
		return nil, fmt.Errorf("token: revoke: %w", err)
	}
	return revoked, nil
}

// lockEpoch takes the installation state FOR SHARE, first in every token tool transaction
// (persistence-api.md §5 rule 5's order). Recovery-mode entry takes it FOR UPDATE (T9), so it
// cannot commit a new epoch between a token's or act's epoch read and the commit.
func lockEpoch(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `SELECT 1 FROM installation_state FOR SHARE`)
	return err
}

// lockPrincipals locks the principals a tool transaction acts on, in id order (rule 5): the
// service identity, if service is not empty, FOR UPDATE, and each human FOR SHARE, against
// identity revocation's FOR UPDATE (T5c). EnsureHuman's check ran before the transaction, so a
// human is checked again here, under the lock (rule 2). It reports whether service is revoked,
// and its name.
func (s *Store) lockPrincipals(ctx context.Context, tx *sql.Tx, service string, humans ...string) (revoked bool, name string, err error) {
	ids := slices.Clone(humans)
	if service != "" {
		ids = append(ids, service)
	}
	slices.Sort(ids)
	for _, p := range slices.Compact(ids) {
		if p == service {
			if revoked, name, err = s.lockService(ctx, tx, p); err != nil {
				return false, "", err
			}
			continue
		}
		var r bool
		if err := tx.QueryRowContext(ctx, `SELECT revoked FROM principal WHERE id = $1 FOR SHARE`, p).Scan(&r); err != nil {
			return false, "", err
		}
		if r {
			return false, "", fmt.Errorf("%w: %s", ErrIdentityRevoked, p)
		}
	}
	return revoked, name, nil
}

// lockService locks identity's principal row FOR UPDATE and reports whether it is revoked, and
// its name.
func (s *Store) lockService(ctx context.Context, tx *sql.Tx, identity string) (revoked bool, name string, err error) {
	q := `SELECT kind, revoked, coalesce(name, '') FROM principal WHERE id = $1`
	if !s.o.noPrincipalLock {
		q += ` FOR UPDATE`
	}
	var kind string
	switch err := tx.QueryRowContext(ctx, q, identity).Scan(&kind, &revoked, &name); {
	case errors.Is(err, sql.ErrNoRows):
		return false, "", fmt.Errorf("no identity %s", identity)
	case err != nil:
		return false, "", err
	case kind != string(Service):
		return false, "", fmt.Errorf("%s is a human, not a service identity", identity)
	}
	return revoked, name, nil
}

// Renew replaces the token the caller authenticated with by a new one (§10.3.1), in tx, which is
// the transaction of an API request: it holds the installation state FOR SHARE and the request's
// key lock, and the request writes the act, which is the service identity's own and not an
// operator's. It locks the identity's principal row FOR UPDATE, as every issuing transaction does,
// refuses a revoked identity and one that deniedSubjects lists, by identifier or by name, and then
// reads the caller's own token row under that lock. A token that is no longer the identity's valid
// one (revoked, replaced by the tool or expired since the request authenticated, or ended by an
// earlier version's recovery entry) is refused, so a renewal never replaces a token an operator issued after it. The new
// token holds that row's roles and permissions and its lifetime, never more of either.
func (s *Store) Renew(ctx context.Context, tx *sql.Tx, p Principal) (Issued, error) {
	if p.Kind != Service || id.MustHave(p.ID, id.Principal) != nil || id.MustHave(p.TokenID, id.Token) != nil {
		return Issued{}, fmt.Errorf("%w: only a service identity's own token renews", ErrUnauthenticated)
	}
	// Its name is checked under the lock, once the row is read.
	if s.denied.Service(p.ID, "") {
		return Issued{}, fmt.Errorf("token: %w: %s is in deniedSubjects", ErrIdentityRevoked, p.ID)
	}
	revoked, name, err := s.lockService(ctx, tx, p.ID)
	switch {
	case err != nil:
		return Issued{}, err
	case revoked:
		return Issued{}, fmt.Errorf("token: %w: %s", ErrIdentityRevoked, p.ID)
	case s.denied.Service(p.ID, name):
		return Issued{}, fmt.Errorf("token: %w: %s's name %s is in deniedSubjects", ErrIdentityRevoked, p.ID, name)
	}
	// clock_timestamp, not now(): the transaction's start can precede the principal lock's wait, and a
	// token that expired during the wait must not renew.
	var roles, permissions string
	var valid bool
	var lifetime int64 // microseconds
	err = tx.QueryRowContext(ctx, `SELECT array_to_string(t.roles, ','), array_to_string(t.permissions, ','),
			t.revoked_at IS NULL AND t.expires_at > clock_timestamp()
				AND NOT EXISTS (SELECT FROM lapsed_epoch l WHERE l.epoch = t.epoch),
			floor(extract(epoch FROM t.expires_at - t.issued_at) * 1000000)::bigint
		FROM automation_token t WHERE t.id = $1 AND t.owner = $2`, p.TokenID, p.ID).
		Scan(&roles, &permissions, &valid, &lifetime)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return Issued{}, fmt.Errorf("%w: token %s is not %s's", ErrUnauthenticated, p.TokenID, p.ID)
	case err != nil:
		return Issued{}, err
	case !valid:
		return Issued{}, fmt.Errorf("%w: token %s is no longer %s's valid token", ErrUnauthenticated, p.TokenID, p.ID)
	}
	expiry := time.Duration(lifetime) * time.Microsecond
	if err := checkExpiry(expiry); err != nil {
		return Issued{}, err
	}
	out, err := s.insertToken(ctx, tx, p.ID, ParseRoles(roles), ParsePermissions(permissions), expiry)
	if err != nil {
		return Issued{}, fmt.Errorf("token: renew: %w", err)
	}
	return out, nil
}

// issue revokes identity's unrevoked token and inserts a new one in the current epoch, and writes
// the tool's act. The caller holds the principal lock, or created the row in tx; the partial unique
// index backs both.
func (s *Store) issue(ctx context.Context, tx *sql.Tx, identity string, roles []Role, permissions []Permission, expiry time.Duration, operator, action string) (Issued, error) {
	out, err := s.insertToken(ctx, tx, identity, roles, permissions, expiry)
	if err != nil {
		return Issued{}, err
	}
	out.act, err = recordToolAct(ctx, tx, operator, action, append([]string{identity, out.TokenID}, out.Replaced...))
	if err != nil {
		return Issued{}, err
	}
	return out, nil
}

// insertToken revokes identity's unrevoked token, which Replaced lists, and inserts a new one in the
// current epoch. It writes no act: the tool's act is issue's, and an API request writes its own.
func (s *Store) insertToken(ctx context.Context, tx *sql.Tx, identity string, roles []Role, permissions []Permission, expiry time.Duration) (Issued, error) {
	old, err := revokeTokens(ctx, tx, identity)
	if err != nil {
		return Issued{}, err
	}
	if s.o.afterRevokeOld != nil {
		s.o.afterRevokeOld()
	}
	var secret [32]byte
	rand.Read(secret[:])
	sum := sha256.Sum256(secret[:])
	tok := id.New(id.Token)
	var expires time.Time
	if err := tx.QueryRowContext(ctx, `INSERT INTO automation_token (id, owner, secret_sha256, roles, permissions, epoch, issued_at, expires_at)
		SELECT $1, $2, $3, string_to_array($4, ','), string_to_array($5, ','), epoch, now(), now() + $6::bigint * interval '1 microsecond'
		FROM installation_state RETURNING expires_at`,
		tok, identity, sum[:], joinRoles(roles), joinPermissions(permissions), expiry.Microseconds()).Scan(&expires); err != nil {
		return Issued{}, err
	}
	return Issued{Identity: identity, TokenID: tok, Expires: expires, Replaced: old, Roles: roles, Permissions: permissions,
		Token: tokenPrefix + tok + "." + base64.RawURLEncoding.EncodeToString(secret[:])}, nil
}

func revokeTokens(ctx context.Context, tx *sql.Tx, identity string) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `UPDATE automation_token SET revoked_at = now()
		WHERE owner = $1 AND revoked_at IS NULL RETURNING id`, identity)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		ids = append(ids, t)
	}
	return ids, rows.Err()
}

// actOrderKey is the act-order lock's key: the two-int4 advisory key space, apart from the
// bigint space of the idempotency-key locks (§7.2).
const actOrderKey = 0x62776163 // "bwac"

// LockActOrder takes the act-order lock for tx's lifetime (§5 rule 5, last). Every transaction
// that writes an act takes it just before the act, so a later act never commits before an
// earlier one and a reader paging acts by seq never passes one that commits after it (§10.5).
func LockActOrder(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1, 0)`, actOrderKey)
	return err
}

// recordToolAct writes the act of a token command: the operator, no API role (§10.2, §10.5).
// It returns the act's id.
func recordToolAct(ctx context.Context, tx *sql.Tx, operator, action string, subjects []string) (string, error) {
	if err := LockActOrder(ctx, tx); err != nil {
		return "", err
	}
	act := id.New(id.Act)
	if _, err := tx.ExecContext(ctx, `INSERT INTO act (id, principal, principal_kind, via, action, subjects, epoch, at)
		SELECT $1, $2, 'human', 'tool', $3, string_to_array($4, ','), epoch, now() FROM installation_state`,
		act, operator, action, strings.Join(subjects, ",")); err != nil {
		return "", err
	}
	return act, nil
}

// checkGrant refuses a role outside viewer, author and publisher, a repeat, no role, or a bad
// expiry (§10.2; design §13.7 item 2).
func checkGrant(roles []Role, expiry time.Duration) error {
	if len(roles) == 0 {
		return errors.New("token: at least one role is required")
	}
	seen := map[Role]bool{}
	for _, r := range roles {
		switch r {
		case Viewer, Author, Publisher:
		case Warden, Admin:
			return fmt.Errorf("token: automation never holds %s", r)
		default:
			return fmt.Errorf("token: unknown role %q", r)
		}
		if seen[r] {
			return fmt.Errorf("token: role %s given twice", r)
		}
		seen[r] = true
	}
	return checkExpiry(expiry)
}

// checkPermissions refuses a name that is not one of the three permissions, and a repeat. None
// (nil or empty) is valid: a permission never stands in for a role, which checkGrant requires.
func checkPermissions(permissions []Permission) error {
	seen := map[Permission]bool{}
	for _, p := range permissions {
		switch p {
		case Inventory, FirstKey, KeyReplacement:
		default:
			return fmt.Errorf("token: unknown permission %q", p)
		}
		if seen[p] {
			return fmt.Errorf("token: permission %s given twice", p)
		}
		seen[p] = true
	}
	return nil
}

func checkExpiry(d time.Duration) error {
	if d <= 0 || d > MaxExpiry {
		return fmt.Errorf("token: expiry %s is outside (0, %s]", d, MaxExpiry)
	}
	return nil
}

func joinRoles(rs []Role) string {
	s := make([]string, len(rs))
	for i, r := range rs {
		s[i] = string(r)
	}
	return strings.Join(s, ",")
}

func joinPermissions(ps []Permission) string {
	s := make([]string, len(ps))
	for i, p := range ps {
		s[i] = string(p)
	}
	return strings.Join(s, ",")
}

// Listed is one token of a service identity, for `bronzeward token list`. It holds no secret
// and no digest.
type Listed struct {
	Identity, Name, Responsible, TokenID string
	IdentityRevoked, Lapsed, Expired     bool // Lapsed: an earlier version's recovery entry ended it
	IdentityDenied                       bool // deniedSubjects lists it (§10.4)
	Roles                                []Role
	Permissions                          []Permission
	Issued, Expires                      time.Time
	TokenRevoked                         *time.Time
}

// List returns every token of every service identity, in issuance order per identity.
func (s *Store) List(ctx context.Context) ([]Listed, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.name, r.sub, p.revoked, t.id, array_to_string(t.roles, ','),
			array_to_string(t.permissions, ','), t.issued_at, t.expires_at,
			EXISTS (SELECT FROM lapsed_epoch l WHERE l.epoch = t.epoch), t.expires_at <= now(), t.revoked_at
		FROM principal p
		JOIN principal r ON r.id = p.responsible
		JOIN automation_token t ON t.owner = p.id
		WHERE p.kind = 'service'
		ORDER BY p.name, t.seq`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Listed
	for rows.Next() {
		var l Listed
		var roles, permissions string
		var revokedAt sql.NullTime
		if err := rows.Scan(&l.Identity, &l.Name, &l.Responsible, &l.IdentityRevoked, &l.TokenID, &roles, &permissions,
			&l.Issued, &l.Expires, &l.Lapsed, &l.Expired, &revokedAt); err != nil {
			return nil, err
		}
		l.Roles = ParseRoles(roles)
		l.Permissions = ParsePermissions(permissions)
		l.IdentityDenied = s.denied.Service(l.Identity, l.Name)
		if revokedAt.Valid {
			l.TokenRevoked = &revokedAt.Time
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
