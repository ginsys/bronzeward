package api

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"math"
	"strconv"
	"strings"
	"time"
)

// Instance registrations and the automatic takeover (execution-recovery.md §3.4,
// persistence-api.md §5.1). A process that runs an executor registers under its owner identity and
// renews that registration; another takes its operations over only once it is lapsed.

// sighting is a lapsed owner as the executor loop first found it: the expiry it read, and the
// database's time of that read.
type sighting struct{ expiry, at time.Time }

// lapsedOperation is an operation the loop may take over, with its owner, what the loop saw of
// that owner's lapse (an owner with no registration has no sighting) and how often this process's
// own registration had lapsed when it looked.
type lapsedOperation struct {
	id, owner string
	gen       int64
	seen      sighting
	lapses    int64
}

// leaseMicros reads an interval as whole microseconds.
const leaseMicros = `(extract(epoch FROM lease) * 1000000)::bigint`

// startRegistration registers this process and then renews the registration every heartbeat until
// ctx ends, each try abandoned after one heartbeat. The channel it answers is closed once the
// registration exists.
func (a *API) startRegistration(ctx context.Context) <-chan struct{} {
	registered := make(chan struct{})
	a.d.runs.Add(1)
	go func() {
		defer a.d.runs.Done()
		t := time.NewTicker(a.d.timers.Heartbeat)
		defer t.Stop()
		for exists := false; ; {
			try, cancel := context.WithTimeout(ctx, a.d.timers.Heartbeat)
			var lapsed bool
			var err error
			if exists {
				lapsed, err = a.renewRegistration(try)
			} else if err = a.register(try, a.db.ExecContext); err == nil {
				exists = true
				close(registered)
			}
			cancel()
			switch {
			case ctx.Err() != nil:
				return
			case err != nil:
				a.o.logf("instance registration: not confirmed; trying again at the next heartbeat: %v", err)
			case lapsed:
				a.o.logf("instance registration: it had lapsed; renewed")
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	return registered
}

// register inserts this process's registration with its own lease through exec.
func (a *API) register(ctx context.Context, exec func(context.Context, string, ...any) (sql.Result, error)) error {
	lease := a.d.timers.Lease
	if a.o.instanceLease != 0 {
		lease = a.o.instanceLease
	}
	// The identity is this process's own, so a row already there is its own insert, answered late.
	_, err := exec(ctx, `INSERT INTO instance (id, lease, expires_at)
		VALUES ($1, $2::bigint * interval '1 microsecond', clock_timestamp() + $2::bigint * interval '1 microsecond')
		ON CONFLICT (id) DO NOTHING`, a.d.owner.ID, lease.Microseconds())
	return err
}

// renewRegistration sets this process's expiry one lease after the database's time read with the
// row locked, and answers whether it had lapsed. A row that is gone, as a database restored under
// this process leaves it, is written again and counts as lapsed. It tries once: the next heartbeat
// is the retry.
func (a *API) renewRegistration(ctx context.Context) (lapsed bool, err error) {
	err = a.attemptTx(ctx, func(tx *sql.Tx) error {
		if err := a.boundIdle(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `SELECT FROM instance WHERE id = $1 FOR UPDATE`, a.d.owner.ID); err != nil {
			return err
		}
		// One reading of the clock judges the lapse and dates the new expiry: a registration that
		// expires under this renewal counts as renewed while it was live.
		var now time.Time
		err := tx.QueryRowContext(ctx, `SELECT c.t, i.expires_at <= c.t
			FROM instance i, (SELECT clock_timestamp() AS t) c WHERE i.id = $1`, a.d.owner.ID).Scan(&now, &lapsed)
		if errors.Is(err, sql.ErrNoRows) {
			lapsed = true
			a.lapses.Add(1)
			return a.register(ctx, tx.ExecContext)
		}
		if err != nil {
			return err
		}
		if a.o.renewalLocked != nil {
			a.o.renewalLocked()
		}
		if lapsed {
			// Counted with the row locked: a takeover of this process's that gets its share of the
			// row after this renewal sees the count moved.
			a.lapses.Add(1)
		}
		_, err = tx.ExecContext(ctx, `UPDATE instance SET expires_at = $2::timestamptz + lease WHERE id = $1`, a.d.owner.ID, now)
		return err
	})
	return lapsed, err
}

// boundIdle has the database end tx once this process leaves it idle for a heartbeat. A process
// paused or cut off between two statements would otherwise keep a registration locked, and whoever
// waits for it waiting, until its connection drops.
func (a *API) boundIdle(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `SELECT set_config('idle_in_transaction_session_timeout', $1, true)`,
		strconv.FormatInt(idleMillis(a.d.timers.Heartbeat), 10))
	return err
}

// idleMillis is d in PostgreSQL's whole milliseconds: rounded up, so that a heartbeat under one does
// not read as no timeout, and no more than the setting holds.
func idleMillis(d time.Duration) int64 {
	ms := int64(d / time.Millisecond)
	if d%time.Millisecond > 0 {
		ms++
	}
	return min(ms, math.MaxInt32)
}

// lapsedOperations are the non-terminal apply-config operations another process owns that this one
// may take over now: an owner with no registration at once, a lapsed one once its expiry has stayed
// the same for that owner's lease since this loop first read it. A read that fails, or this process's
// own registration lapsed or missing, takes nothing and forgets what was seen, as does a lapse that
// a renewal ended since the last pass. A failed takeover is remembered only while this reads its
// operation.
func (a *API) lapsedOperations(ctx context.Context, st *executorState) ([]lapsedOperation, error) {
	lapses := a.lapses.Load()
	seen := st.seen
	if st.lapses != lapses {
		seen = nil
	}
	st.seen, st.waitedFrom, st.lapses = nil, time.Time{}, lapses
	if _, err := a.currentEpoch(ctx); err != nil {
		return nil, err
	}
	// Before the query, so that a time added to the database's errs late, never early.
	asked := time.Now()
	rows, err := a.db.QueryContext(ctx, `SELECT o.id, o.owner_gen, coalesce(o.owner, ''), i.expires_at, `+leaseMicros+`, c.t,
			EXISTS (SELECT FROM instance me WHERE me.id = $1 AND me.expires_at > c.t)
		FROM operation o CROSS JOIN (SELECT clock_timestamp() AS t) c LEFT JOIN instance i ON i.id = o.owner
		WHERE o.kind = 'apply-config' AND o.state IN ('committed', 'sending', 'verifying', 'unresolved')
			AND o.owner IS DISTINCT FROM $1 ORDER BY o.created_at, o.id`, a.d.owner.ID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	next := map[string]sighting{}
	var due []lapsedOperation
	listed := map[string]bool{}
	for rows.Next() {
		op := lapsedOperation{lapses: lapses}
		var expiry sql.NullTime
		var lease sql.NullInt64
		var now time.Time
		var live bool
		if err := rows.Scan(&op.id, &op.gen, &op.owner, &expiry, &lease, &now, &live); err != nil {
			return nil, err
		}
		if !live {
			return nil, nil
		}
		st.read, st.readAt = now, asked
		listed[op.id] = true
		switch {
		case !expiry.Valid:
			due = append(due, op)
		case !expiry.Time.After(now):
			s, ok := seen[op.owner]
			if !ok || !s.expiry.Equal(expiry.Time) {
				s = sighting{expiry: expiry.Time, at: now}
			}
			next[op.owner] = s
			if now.Sub(s.at) >= time.Duration(lease.Int64)*time.Microsecond {
				op.seen = s
				due = append(due, op)
			} else if st.waitedFrom.IsZero() || s.expiry.Before(st.waitedFrom) {
				st.waitedFrom = s.expiry
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	st.seen = next
	for k := range st.retry {
		if op, ok := strings.CutPrefix(k, takeoverKey); ok && !listed[op] {
			delete(st.retry, k)
		}
	}
	maps.DeleteFunc(st.failed, func(op string, _ time.Time) bool { return !listed[op] })
	return due, nil
}

// takeOverLapsed takes op over with the test of both registrations in the same transaction, after
// the machine and operation locks: a renewal cannot commit between the test and the change, and one
// that committed first refuses it.
func (a *API) takeOverLapsed(ctx context.Context, op lapsedOperation) error {
	return a.inTx(ctx, func(tx *sql.Tx) error {
		if err := a.boundIdle(ctx, tx); err != nil {
			return err
		}
		if _, err := a.lockOperationAs(ctx, tx, op.id, true); err != nil {
			return err
		}
		if err := a.stillLapsed(ctx, tx, op); err != nil {
			return err
		}
		if a.o.takeoverLocked != nil {
			a.o.takeoverLocked()
		}
		_, err := a.takeOverTx(ctx, tx, op.id, op.gen, "owner-lapsed", nil)
		return err
	})
}

// stillLapsed locks this process's registration and op's owner's, in id order, and refuses unless,
// at a time read after those locks, this one is live and the owner has no registration or the one
// seen lapsed, unrenewed, for its lease.
func (a *API) stillLapsed(ctx context.Context, tx *sql.Tx, op lapsedOperation) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, expires_at, `+leaseMicros+` FROM instance
		WHERE id IN ($1, $2) ORDER BY id FOR SHARE`, a.d.owner.ID, op.owner)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	type registration struct {
		expiry time.Time
		lease  int64
	}
	found := map[string]registration{}
	for rows.Next() {
		var id string
		var r registration
		if err := rows.Scan(&id, &r.expiry, &r.lease); err != nil {
			return err
		}
		found[id] = r
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var now time.Time
	if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
		return err
	}
	if mine, ok := found[a.d.owner.ID]; !ok || !mine.expiry.After(now) {
		return refuseOutcome("takeover", "this process's registration is lapsed")
	}
	if a.lapses.Load() != op.lapses {
		return refuseOutcome("takeover", "this process's registration has lapsed since it looked")
	}
	if r, ok := found[op.owner]; ok && (r.expiry.After(now) || !r.expiry.Equal(op.seen.expiry) ||
		now.Sub(op.seen.at) < time.Duration(r.lease)*time.Microsecond) {
		return refuseOutcome("takeover", "the owner's registration has not stayed lapsed for its lease")
	}
	return nil
}
