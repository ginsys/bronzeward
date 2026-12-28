package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/seam"
	"github.com/ginsys/bronzeward/internal/staging"
)

// maxAttempts is the first try and three retries after a deadlock (§5 rule 5).
const maxAttempts = 4

var (
	errTransient      = errors.New("deadlock retries exhausted")
	errSnapshot       = errors.New("snapshot retries exhausted")
	errUnavailable    = errors.New("database unavailable; nothing committed")
	errUnknownOutcome = errors.New("commit outcome unknown")
)

// mutate runs a mutating request past the checks that need no transaction, then in one.
func (a *API) mutate(w http.ResponseWriter, q *request) {
	ctx := q.r.Context()
	// No mutating route takes a query (§9.1: unknown fields are refused), save the DELETE of a
	// fragment or profile entry, whose one query is its scope (§9.2) and which the fingerprint
	// covers; any other is refused before anything else.
	if ref := mutationQuery(q); ref != nil {
		a.problem(w, q, ref)
		return
	}
	q.input = q.route.input()
	canon, err := decodeBody(q.r, q.input, q.route.keyed)
	if err == nil {
		// §10.6: the role is judged on the cluster the body names, and a library entry's on the
		// installation, before the input's own checks, the key's lookup (§7.2) and a first-use
		// principal's row (§10): a person without the role learns nothing of the request's validity.
		if ref := a.bodyScopeCheck(ctx, q); ref != nil {
			a.problem(w, q, ref)
			return
		}
		err = q.input.check(a)
	}
	if err != nil {
		// An input's own refusal stands (a mark path that does not parse is 422); anything else is
		// a malformed request.
		var ref *refusal
		if !errors.As(err, &ref) {
			ref = refuse(http.StatusBadRequest, "invalid-request", err.Error())
		}
		a.problem(w, q, ref)
		return
	}
	q.material = material(q, canon)
	if q.route.keyed == "" {
		q.fingerprint = fingerprint(q, canon)
	} else if ref := a.keyedFingerprint(ctx, q, 0); ref != nil {
		a.problem(w, q, ref)
		return
	}
	if ref := a.admit(ctx, q); ref != nil {
		a.problem(w, q, ref)
		return
	}
	// §7.2: before running anything, look the key up.
	rec, err := lookup(ctx, a.db, q, false)
	if ref := (*refusal)(nil); errors.As(err, &ref) && ref.code == "epoch-mismatch" {
		// Without the key's lock the statement may have waited on an entry and missed a record
		// committed ahead of it; read again under the lock, as the transaction does, before refusing.
		err = a.inTx(ctx, func(tx *sql.Tx) error {
			if err := a.lockKey(ctx, tx, q); err != nil {
				return err
			}
			rec, err = lookup(ctx, tx, q, false)
			return err
		})
	}
	if err != nil {
		a.fail(w, q, fmt.Errorf("%w: %w", errUnavailable, err))
		return
	}
	if rec != nil && q.route.replayGuard != nil {
		if err := q.route.replayGuard(ctx, a.db, q); err != nil {
			a.fail(w, q, err)
			return
		}
	}
	if rec != nil {
		setEpoch(w, q) // the epoch the replay was decided in
		a.answer(w, q, rec, true)
		return
	}
	// The act the request records, named before prepare: a certificate's user name carries it. A
	// transaction retried after a deadlock rolled back, and takes it again.
	q.actID = id.New(id.Act)
	if q.route.prepare != nil {
		if err := q.route.prepare(ctx, a, q); err != nil {
			q.endIngest()
			a.fail(w, q, err)
			return
		}
		if a.o.afterPrepare != nil {
			a.o.afterPrepare()
		}
	}
	rec, fresh, err := a.run(ctx, q)
	q.endIngest()
	if err == nil && !fresh && q.ingest != nil {
		// Another request committed the key's record first: this claim has no transaction left.
		if err := a.inTx(ctx, func(tx *sql.Tx) error { return staging.Abandon(ctx, tx, a.d.owner, q.ingest.claim) }); err != nil {
			a.o.logf("ingestion %s: the abandonment was not recorded: %v", q.ingest.claim.ID, err)
		}
	}
	if err != nil {
		a.fail(w, q, err)
		return
	}
	setEpoch(w, q) // the epoch the transaction committed or found the record in
	a.answer(w, q, rec, !fresh)
	if fresh && rec.afterCommit != nil {
		rec.afterCommit()
	}
}

// mutationQuery refuses a mutating request's query, unless its route takes one: scope, once,
// cluster or library, on a scoped route, baseRevision, once, a revision identifier of the route's
// kind, on a removal (for the Undo of a change that waits, a number), and adoptedRevision, once, a
// fragment's or a profile's revision identifier,
// on an adoption removal or a detachment (whether it is the path's kind is the transaction's).
func mutationQuery(q *request) *refusal {
	switch {
	case q.r.URL.RawQuery == "":
		return nil
	case !q.route.scoped && q.route.base == "" && !q.route.adopted:
		return refuse(http.StatusBadRequest, "invalid-request", "a mutating request takes no query")
	}
	v, err := url.ParseQuery(q.r.URL.RawQuery)
	ok := err == nil && len(v) > 0
	for name, s := range v {
		switch {
		case len(s) != 1:
			ok = false
		case name == scopeQuery && q.route.scoped:
			ok = ok && (s[0] == scopeCluster || s[0] == scopeLibrary)
		case name == baseQuery && q.route.base == id.Change:
			n, err := strconv.ParseInt(s[0], 10, 64)
			ok = ok && err == nil && n >= 1
		case name == baseQuery && q.route.base != "":
			ok = ok && id.MustHave(s[0], q.route.base) == nil
		case name == adoptedQuery && q.route.adopted:
			ok = ok && (id.MustHave(s[0], id.FragmentRevision) == nil || id.MustHave(s[0], id.ProfileRevision) == nil)
		default:
			ok = false
		}
	}
	if !ok {
		return refuse(http.StatusBadRequest, "invalid-request",
			"the query a removal takes is baseRevision, once, a revision identifier of its kind, and for a fragment or profile also scope, once: cluster or library; an adoption removal or a detachment takes adoptedRevision, once, a revision identifier")
	}
	return nil
}

// keyedFingerprint sets q's fingerprint and its key reference from the provider's HMAC (§7.1),
// under version, or the latest for 0. The provider being unreachable is 503: nothing ran.
func (a *API) keyedFingerprint(ctx context.Context, q *request, version int) *refusal {
	if a.d.ing == nil {
		return refuse(http.StatusServiceUnavailable, "dependency-unavailable", "no provider is configured; nothing was committed")
	}
	in, ok := q.input.(keyedInput)
	if !ok {
		a.o.logf("%s: route %s %s is keyed, but its input carries no keyed member", q.id, q.route.method, q.route.pattern)
		return refuse(http.StatusInternalServerError, "internal-error", "nothing was committed")
	}
	d, err := in.keyedDigest(ctx, a.d.ing.Digest, q.material, version)
	switch {
	case errors.Is(err, ingest.ErrEmptyInput):
		return refuse(http.StatusBadRequest, "invalid-request", "the document is empty")
	case errors.Is(err, provider.ErrUnavailable):
		a.o.logf("%s: fingerprint: %v", q.id, err)
		return refuse(http.StatusServiceUnavailable, "dependency-unavailable", "the provider could not compute the request's fingerprint; nothing was committed")
	case err != nil:
		a.o.logf("%s: fingerprint: %v", q.id, err)
		return refuse(http.StatusInternalServerError, "internal-error", "nothing was committed")
	}
	q.fingerprint, q.fpKey = d.Sum[:], d.KeyRef()
	return nil
}

// admit creates a human's principal row on its first admitted mutating request, in its own short
// transaction (§10). A denied or revoked subject gets 403 and no row. It then refreshes the
// human's display name from the token, in a statement of its own that commits before the
// request's transaction begins, so it holds no lock that transaction orders (§5 rule 5).
func (a *API) admit(ctx context.Context, q *request) *refusal {
	if q.principal.Kind != auth.Human {
		return nil
	}
	if q.principal.ID == "" {
		idn, err := auth.EnsureHuman(ctx, a.db, a.denied, q.principal.Issuer, q.principal.Subject)
		switch {
		case errors.Is(err, auth.ErrIdentityRevoked):
			return refuse(http.StatusForbidden, "identity-revoked", "")
		case err != nil:
			a.o.logf("%s: first-use principal: %v", q.id, err)
			return refuse(http.StatusServiceUnavailable, "dependency-unavailable", "the database could not be written; nothing was committed")
		}
		q.principal.ID = idn
	}
	if err := auth.RefreshDisplay(ctx, a.db, q.principal.ID, q.principal.Display); err != nil {
		a.o.logf("%s: display name: %v", q.id, err)
		return refuse(http.StatusServiceUnavailable, "dependency-unavailable", "the database could not be written; nothing was committed")
	}
	return nil
}

// run is the request's transaction, retried whole after a deadlock (§5 rule 5). fresh reports a
// record this request committed; otherwise rec is one found under the key lock.
func (a *API) run(ctx context.Context, q *request) (rec *record, fresh bool, err error) {
	for n := 1; ; n++ {
		rec, fresh, err = a.attempt(ctx, q, n)
		if !isDeadlock(err) {
			return rec, fresh, err
		}
		a.o.logf("%s: attempt %d deadlocked: %v", q.id, n, err)
		if n == maxAttempts {
			return nil, false, fmt.Errorf("%w: %w", errTransient, err)
		}
	}
}

// connLost reports the database connection lost or refused (§9.4's dependency-unavailable): a
// connection-exception class, an administrator's or the server's shutdown, a broken or closed
// connection, a timeout, or a statement pgx did not send because its connection was already closed
// (pgconn.SafeToRetry). A COMMIT it interrupts is resolved by resolveCommit before this is asked.
func connLost(err error) bool {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		return strings.HasPrefix(pe.Code, "08") || pe.Code == "57P01" || pe.Code == "57P02" || pe.Code == "57P03"
	}
	var ne net.Error
	return errors.Is(err, driver.ErrBadConn) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		pgconn.Timeout(err) || pgconn.SafeToRetry(err) || errors.As(err, &ne)
}

func isDeadlock(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "40P01"
}

// isSerialization reports a snapshot's serialization failure (40001): a REPEATABLE READ
// transaction found a row it had to lock changed since its snapshot.
func isSerialization(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "40001"
}

func (a *API) attempt(ctx context.Context, q *request, n int) (*record, bool, error) {
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", errUnavailable, err)
	}
	defer func() { _ = tx.Rollback() }() // a no-op once committed
	// §7.2: the key's lock is the first statement (rule 5's order), then the lookup again under it,
	// which takes the installation state FOR SHARE, or FOR UPDATE for an exclusive route, for the
	// rest of the transaction.
	if err := a.lockKey(ctx, tx, q); err != nil {
		return nil, false, err
	}
	exclusive := q.route.exclusive && !(a.o.shareExit && q.route.pattern == exitPattern) &&
		!(a.o.shareRevoke && q.route.action == "identity.revoke") && !(a.o.shareDelete && q.route.action == "cluster.delete")
	if rec, err := lookup(ctx, tx, q, exclusive); err != nil || rec != nil {
		if err == nil && q.route.replayGuard != nil {
			err = q.route.replayGuard(ctx, tx, q)
		}
		return rec, false, err
	}
	res, err := q.route.effect(ctx, a, tx, q)
	if err != nil {
		return nil, false, err
	}
	if !a.o.noActOrder { // the last lock (rule 5), so acts commit in seq order
		if err := auth.LockActOrder(ctx, tx); err != nil {
			return nil, false, err
		}
	}
	if res.atActOrder != nil {
		if err := res.atActOrder(ctx, tx); err != nil {
			return nil, false, err
		}
	}
	body, err := json.Marshal(res.body)
	if err != nil {
		return nil, false, err
	}
	if res.status == http.StatusNoContent {
		body = []byte{}
	}
	var change sql.NullString
	if res.change != nil {
		b, err := json.Marshal(res.change)
		if err != nil {
			return nil, false, err
		}
		change = sql.NullString{String: string(b), Valid: true}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO act (id, principal, principal_kind, via, role, action, subjects, idempotency_key, request_id, epoch, at, change)
		VALUES ($1, $2, $3, 'api', $4, $5, string_to_array($6, ','), $7, $8, $9, coalesce($10, now()), $11)`,
		q.actID, q.principal.ID, string(q.principal.Kind), string(q.role), q.route.action, strings.Join(res.subjects, ","),
		q.key, q.id, q.epoch, res.actAt, change); err != nil {
		return nil, false, err
	}
	rec := &record{fingerprint: q.fingerprint, fpKey: q.fpKey, current: true, epoch: q.epoch, requestID: q.id, status: res.status,
		location: sql.NullString{String: res.location, Valid: res.location != ""},
		etag:     sql.NullString{String: res.etag, Valid: res.etag != ""}, body: body,
		afterCommit: res.afterCommit}
	if j := res.job; j != nil {
		rec.afterCommit = func() { a.startRunner(*j) }
	}
	// A repeat of the request answers the record's status and body. They are the answer's own unless
	// the route states a different pair: an answer that carries a secret shown once (§15 item 10).
	kept := *rec
	if res.stored != nil {
		stored, err := json.Marshal(res.stored.body)
		if err != nil {
			return nil, false, err
		}
		kept.status, kept.body = res.stored.status, stored
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO idempotency_record (principal, key, fingerprint, fingerprint_key, request_id, epoch, status, location, etag, body, operation_id, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, now())`,
		q.principal.ID, q.key, kept.fingerprint, kept.fpKey, q.id, q.epoch, kept.status, kept.location, kept.etag, kept.body,
		sql.NullString{String: res.operation, Valid: res.operation != ""}); err != nil {
		return nil, false, err
	}
	if a.o.afterEffect != nil {
		a.o.afterEffect()
	}
	if a.o.beforeCommit != nil {
		if err := a.o.beforeCommit(n); err != nil {
			return nil, false, err
		}
	}
	// Last before COMMIT: the request may have been open when the signal came.
	if res.job != nil && a.d.life != nil && a.d.life.Err() != nil {
		return nil, false, refuse(http.StatusServiceUnavailable, "dependency-unavailable", "the server is stopping; nothing was committed")
	}
	commit := (*sql.Tx).Commit
	if a.o.commit != nil {
		commit = a.o.commit
	}
	if err := commit(tx); err != nil {
		return a.resolveCommit(q, rec, err)
	}
	// The fixture's lost reply (internal/seam; empty in every build but instance C's): the entry
	// committed, and the request answers as if the COMMIT's reply and the read-back were both lost.
	if q.route.action == "recovery.enter" && seam.Lost("recovery-entry-commit") {
		return nil, false, fmt.Errorf("%w: the reply was lost (fixture interrupt)", errUnknownOutcome)
	}
	return rec, true, nil
}

// lockKey takes the lock of q's principal and key for tx's lifetime (§7.2).
func (a *API) lockKey(ctx context.Context, tx *sql.Tx, q *request) error {
	if a.o.noKeyLock {
		return nil
	}
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, q.principal.ID+"/"+q.key)
	return err
}

// resolveCommit settles a failed COMMIT by reading back (§5 rule 6): the record carries this
// request's id only if the transaction committed. The server may still be committing after the
// client lost the reply, so the read waits on the key lock, which that transaction holds until
// it ends; a wait past the bound leaves the outcome unknown.
func (a *API) resolveCommit(q *request, rec *record, cerr error) (*record, bool, error) {
	// A server answer that is not a connection loss is a definitive rollback, a deferred
	// constraint's violation for one: nothing to read back, and not a database outage. A
	// deadlock stays retryable (run).
	var pe *pgconn.PgError
	if errors.As(cerr, &pe) && !connLost(cerr) {
		return nil, false, cerr
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(q.r.Context()), 10*time.Second)
	defer cancel()
	var n int
	err := func() error {
		tx, err := a.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		if err := a.lockKey(ctx, tx, q); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, `SELECT count(*) FROM idempotency_record WHERE principal = $1 AND key = $2 AND request_id = $3`,
			q.principal.ID, q.key, q.id).Scan(&n)
	}()
	switch {
	case err != nil:
		return nil, false, fmt.Errorf("%w: commit: %v; read back: %v", errUnknownOutcome, cerr, err)
	case n == 1:
		a.o.logf("%s: commit reported %v, but the record is there: committed", q.id, cerr)
		return rec, true, nil
	default:
		return nil, false, fmt.Errorf("%w: commit: %w", errUnavailable, cerr)
	}
}

// notCommitted ends the detail of a refusal that can come after a route's earlier transaction
// committed: a draft entry's staging claim, a scope mark's observation or its start, or a principal
// row stays, and only the request's own transaction, with its act and idempotency record, committed
// nothing (§7.2, §9.2, §14).
const notCommitted = "nothing of the request's own transaction was committed"

// fail answers an error from a mutating request and logs its cause under the request id.
func (a *API) fail(w http.ResponseWriter, q *request, err error) {
	a.o.logf("%s %s %s: %v", q.id, q.r.Method, q.r.URL.EscapedPath(), err)
	var ref *refusal
	own := false
	switch {
	case errors.As(err, &ref):
		own = true
		if ref.code == "epoch-mismatch" {
			setEpoch(w, q) // the epoch the lookup read, which the problem names
		}
	case errors.Is(err, staging.ErrFenced) && a.claimDeleted(q):
		// The cluster's deletion removed the draft update's claim after its document was ingested.
		ref = deletedMidRequest()
	case errors.Is(err, staging.ErrEpochSuperseded), errors.Is(err, errNotController):
		ref = refuse(http.StatusServiceUnavailable, "epoch-superseded", "this server started before the current recovery epoch and may issue no ownership; "+notCommitted)
	case errors.Is(err, errTransient):
		ref = refuse(http.StatusServiceUnavailable, "transient-conflict", "the request deadlocked on every attempt; "+notCommitted)
	case errors.Is(err, errSnapshot):
		ref = refuse(http.StatusServiceUnavailable, "transient-conflict", "the read could not take one consistent snapshot on any attempt; nothing was written, and the read can be repeated")
	case errors.Is(err, errUnknownOutcome):
		ref = refuse(http.StatusInternalServerError, "internal-error", "the outcome is unknown; retrying with the same Idempotency-Key answers it")
	case errors.Is(err, errUnavailable), connLost(err):
		ref = refuse(http.StatusServiceUnavailable, "dependency-unavailable", "the database failed; "+notCommitted)
	default:
		ref = refuse(http.StatusInternalServerError, "internal-error", notCommitted)
	}
	if q.stored != nil && !errors.Is(err, errUnknownOutcome) {
		// A first key's prepare wrote the provider before this transaction failed: the problem keeps
		// its status and code, and its detail must not say that nothing was stored (§3.4).
		ref = keyStoredWithoutAct(ref, own)
	}
	a.problem(w, q, ref)
}
