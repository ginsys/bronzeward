package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// What GET /recovery says of the server's release (execution-recovery.md §7.7). It only reads: it
// takes no lock, writes nothing and asks no machine and no provider. It decides nothing: the passes
// decide (recovery_auto.go), on the conditions this shares with them.

const (
	autoWaiting = "waiting" // the server goes on by itself
	autoByHand  = "by-hand" // only a person goes on
	autoUnknown = "unknown" // the records do not say; the reason says where to look
)

func stands(status, reason string) *recoveryAutomatic {
	return &recoveryAutomatic{Status: status, Reason: reason}
}

// viewRecovery fills b's Automatic for the exit and for each scope not released, in recovery mode
// after an entry.
func (a *API) viewRecovery(ctx context.Context, tx *sql.Tx, b *recoveryBody) error {
	var act, id, iss, sub string
	var revoked bool
	if err := tx.QueryRowContext(ctx, entryAuthoritySQL, b.Epoch).Scan(&act, &id, &iss, &sub, &revoked); err != nil {
		return err
	}
	var none *recoveryAutomatic
	// The deny list and the timings are this process's: they say nothing of another controller.
	switch {
	case a.d.exe == nil || a.d.owner.ID == "":
		none = stands(autoUnknown, "the server you asked takes no recovery reads; see its configuration and log")
	case a.d.owner.Epoch != b.Epoch:
		none = stands(autoUnknown, "the server you asked does not run this recovery; ask the one that does, or see its log")
	case !a.mayActFor(revoked, iss, sub):
		none = stands(autoByHand, "the server records nothing more: the person who entered recovery mode was revoked "+
			"or is listed in deniedSubjects; another admin does the rest by hand")
	}
	closed := 0
	for i, s := range b.Scopes {
		if s.State == "released" {
			continue
		}
		closed++
		if none != nil {
			b.Scopes[i].Automatic = none
			continue
		}
		v, err := a.viewScope(ctx, tx, b.Epoch, act, s)
		if err != nil {
			return fmt.Errorf("the server's part in scope %s: %w", s.Machine, err)
		}
		b.Scopes[i].Automatic = v
	}
	switch {
	case none != nil:
		b.Automatic = none
	case len(b.Scopes) == 0:
		b.Automatic = stands(autoByHand, "no machine is inventoried; leave recovery mode yourself")
	case closed > 0:
		b.Automatic = stands(autoWaiting, "recovery mode ends by itself once every machine is released")
	default:
		b.Automatic = stands(autoWaiting, "the server ends recovery mode in its next pass")
	}
	return nil
}

// viewScope is the server's part in scope s, which is not released, under the entry's act.
func (a *API) viewScope(ctx context.Context, tx *sql.Tx, epoch, act string, s recoveryScope) (*recoveryAutomatic, error) {
	var byServing, attempted, held, other, drifted, unapplied, marked bool
	var stopped sql.NullTime
	var now time.Time
	if err := tx.QueryRowContext(ctx, `SELECT coalesce(sa.act = $3, false), `+unaccountedAttempt+`, `+openOperation+`,
			`+seenOtherIdentity+`, `+seenDrift+`, ms.applied_digest IS NULL, `+restorationMarked+`, r.stopped_at,
			clock_timestamp()
		FROM machine m JOIN cluster c ON c.id = m.cluster JOIN machine_state ms ON ms.machine = m.id
		JOIN recovery_epoch r ON r.epoch = $2
		LEFT JOIN scope_accounting sa ON sa.machine = m.id AND sa.epoch = $2
		WHERE m.id = $1`, s.Machine, epoch, act).Scan(&byServing, &attempted, &held, &other, &drifted, &unapplied,
		&marked, &stopped, &now); err != nil {
		return nil, err
	}
	const otherMachine = "it answered as another machine than the one recorded; check which machine is at its address"
	if s.State == "pre-restore-unaccounted" {
		switch {
		case attempted:
			return stands(autoByHand, "the restore brought back an apply that may have been sent; account for it by hand"), nil
		// Before held: ending the operation would not let the server take the machine.
		case other:
			return stands(autoByHand, otherMachine), nil
		case held:
			// The normal restart settles the operation, and the passes then take the scope.
			return stands(autoByHand, "the restore brought back an open operation on it; after a normal restart the server "+
				"goes on once that operation has ended, or account for it by hand"), nil
		case !stopped.Valid:
			return stands(autoUnknown, "the entry records no time the restore stopped; see the machine's timeline"), nil
		}
		return a.viewSettle(ctx, tx, epoch, s.Machine, stopped.Time.Add(a.d.exec.MaxTransportDeadline), now)
	}
	switch {
	case !byServing:
		return stands(autoByHand, "a person accounted for it, so marking and releasing it is theirs"), nil
	case s.State == "unresolved":
		return stands(autoByHand, "an operation holds it; settle the operation, then mark and release it"), nil
	case other:
		return stands(autoByHand, otherMachine), nil
	// The pass checks these two once before it leaves them (autoRelease).
	case unapplied && marked:
		return stands(autoByHand, "no configuration is recorded as applied to it, so there is nothing to compare with; "+
			"check it, then mark and release it"), nil
	case drifted && marked:
		return stands(autoByHand, "its configuration differed from the one recorded as applied; look at its drift record, "+
			"then mark and release it"), nil
	}
	return viewMark(ctx, tx, epoch, s)
}

// viewSettle is where the accounting of machine m stands, by the steps of autoAccount: no lock is
// taken and nothing is judged that settled does not judge again.
func (a *API) viewSettle(ctx context.Context, tx *sql.Tx, epoch, m string, deadline, now time.Time) (*recoveryAutomatic, error) {
	if now.Before(deadline) {
		v := stands(autoWaiting, "a request sent before the restore may still land on it")
		v.Until = &deadline
		return v, nil
	}
	unread := stands(autoWaiting, "the server has not read it yet; check that it is reachable")
	var start string
	var at time.Time
	var version sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT o.at, o.id, o.resource_version `+firstReadAfter, m, deadline).Scan(&at, &start, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return unread, nil
	}
	if err != nil {
		return nil, err
	}
	if !version.Valid {
		return stands(autoUnknown, "the first read of it after the restore read no configuration version, "+
			"which the server needs; see the machine's timeline"), nil
	}
	var moved bool
	if err := tx.QueryRowContext(ctx, versionMovedSince, start).Scan(&moved); err != nil {
		return nil, err
	}
	if moved {
		return stands(autoByHand, "the machine restarted or was changed while the server checked it; "+
			"look at it, then account for it with an explanation"), nil
	}
	var end string
	var began time.Time
	var same bool
	var last sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT o.id, o.unread->'identity' IS NULL AND coalesce(`+identityMatch+`, false), se.at,
		o.resource_version `+latestRecoveryRead, m, epoch).Scan(&end, &same, &began, &last)
	if errors.Is(err, sql.ErrNoRows) {
		return unread, nil
	}
	if err != nil {
		return nil, err
	}
	if anchor := at.Add(a.d.exec.SettleFloor); end == start || began.Before(anchor) {
		v := stands(autoWaiting, "the server reads it once more to see that nothing changes")
		if now.Before(anchor) {
			v.Until = &anchor
		}
		return v, nil
	}
	if !same || !last.Valid {
		return stands(autoWaiting, "the last read did not read all of it; the server reads it again"), nil
	}
	return stands(autoWaiting, "the server accounts for it in its next pass"), nil
}

// viewMark is where the mark and release of an accounted scope stand, by its last restoration mark.
func viewMark(ctx context.Context, tx *sql.Tx, epoch string, s recoveryScope) (*recoveryAutomatic, error) {
	var raw []byte
	err := tx.QueryRowContext(ctx, lastMark, s.Machine, epoch).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return stands(autoWaiting, "the server checks it in its next pass"), nil
	}
	if err != nil {
		return nil, err
	}
	var last struct {
		Dependencies map[string]map[string]any `json:"dependencies"`
	}
	if err := json.Unmarshal(raw, &last); err != nil {
		return nil, err
	}
	if s.State == "ready" {
		return stands(autoWaiting, "the server checks it again and releases it if that passes"), nil
	}
	if s.State == "blocked" {
		for _, name := range []string{"access", "artifact"} {
			if d := last.Dependencies[name]; d["result"] == "failed" {
				return stands(autoWaiting, fmt.Sprintf("the last check of its %s failed (%v); the server tries again", name,
					d["cause"])), nil
			}
		}
	}
	return stands(autoWaiting, "the last check could not confirm what it runs; the server checks it again"), nil
}
