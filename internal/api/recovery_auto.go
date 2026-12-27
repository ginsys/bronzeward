package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ginsys/bronzeward/internal/auth"
)

// The server's release (execution-recovery.md §7.7): the recovery entry is also the act on which the
// server accounts, marks and releases each scope that passes every check, after each pass of the
// recovery reads, and leaves recovery mode once every scope is released. Each step is the step a
// person's act writes, decided from the records and recorded under the entering person and the
// entry's act, marked automatic. A scope that fails a check is left as it is for a later pass or a
// person. Nothing is sent to a machine and nothing is approved.

// entryAuthority is what the server's steps are recorded under: the person who entered recovery mode
// and the act of that entry.
type entryAuthority struct{ principal, act string }

// scopeWithin is the longest one scope takes of a pass, in node timeouts: its recovery read, and
// apart from that its reads, dependency check and waits on the database together. One that takes
// longer is tried again in the next pass.
const scopeWithin = 10

// What the epoch of $2 saw of machine m that leaves its scope to a person: an observation of another
// identity than the record's, and a drift record, open or closed since the entry.
const (
	seenOtherIdentity = `EXISTS (SELECT FROM observation o JOIN machine_event oe ON oe.machine = o.machine AND oe.revision = o.basis
		WHERE o.machine = m.id AND oe.epoch = $2 AND o.unread->'identity' IS NULL AND NOT ` + identityMatch + `)`
	seenDrift = `EXISTS (SELECT FROM drift_record d WHERE d.machine = m.id AND (d.closed IS NULL OR EXISTS (SELECT FROM
		machine_event de WHERE de.machine = d.machine AND de.revision = d.closed AND de.epoch = $2)))`
)

// The other conditions the passes and GET /recovery (recovery_view.go) both decide on. openOperation
// and unaccountedAttempt are of machine m.
const (
	openOperation = `EXISTS (SELECT FROM operation o WHERE o.machine = m.id AND o.kind = 'apply-config'
		AND o.state IN ('committed', 'sending', 'verifying', 'unresolved'))`
	unaccountedAttempt = `EXISTS (SELECT FROM attempt t WHERE t.machine = m.id
		AND NOT EXISTS (SELECT FROM attempt_accounting c WHERE c.attempt = t.id))`
	// firstReadAfter follows a SELECT of o: the first successful read of machine $1 after $2, one
	// that read a node value.
	firstReadAfter = `FROM observation o
		JOIN machine_event se ON se.machine = o.machine AND se.revision = o.basis WHERE o.machine = $1 AND se.at > $2
		AND (o.unread->'identity' IS NULL OR o.unread->'runningVersion' IS NULL OR o.unread->'configuration' IS NULL)
		ORDER BY o.basis LIMIT 1`
	// latestRecoveryRead follows a SELECT of o, se, m and c: the latest recovery read of machine $1
	// in epoch $2.
	latestRecoveryRead = `FROM observation o JOIN observation_start s ON s.machine = o.machine AND s.revision = o.basis
		JOIN machine_event se ON se.machine = o.machine AND se.revision = o.basis
		JOIN machine m ON m.id = o.machine JOIN cluster c ON c.id = m.cluster
		WHERE o.machine = $1 AND s.purpose = 'recovery' AND se.epoch = $2 ORDER BY o.basis DESC LIMIT 1`
	// versionMovedSince: a read after observation $1 found another resource version than it did, also
	// where the version came back.
	versionMovedSince = `SELECT EXISTS (SELECT FROM observation o JOIN observation s ON s.id = $1
		WHERE o.machine = s.machine AND o.basis > s.basis AND o.resource_version <> s.resource_version)`
	// restorationMarked: the scope of machine m has a restoration mark in the epoch of $2.
	restorationMarked = `EXISTS (SELECT FROM machine_event e WHERE e.machine = m.id AND e.epoch = $2
		AND e.kind = 'scope-state' AND e.entry->>'cause' = 'restoration-mark')`
	// lastMark is the latest restoration mark of machine $1 in epoch $2.
	lastMark = `SELECT entry FROM machine_event WHERE machine = $1 AND epoch = $2 AND kind = 'scope-state'
		AND entry->>'cause' = 'restoration-mark' ORDER BY revision DESC LIMIT 1`
	// entryAuthoritySQL is the act of the recovery entry of epoch $1 and its person.
	entryAuthoritySQL = `SELECT e.id, p.id, p.iss, p.sub, p.revoked FROM act e JOIN principal p ON p.id = e.principal
		WHERE e.epoch = $1 AND e.action = 'recovery.enter'`
)

// autoRecover takes each scope not released as far as the records allow. A scope it cannot take
// further does not hold the others.
func (a *API) autoRecover(ctx context.Context) error {
	rows, err := a.db.QueryContext(ctx, `SELECT m.id, m.scope_state = 'pre-restore-unaccounted', coalesce(sa.act = e.id, false)
		FROM machine m JOIN act e ON e.epoch = $1 AND e.action = 'recovery.enter'
		LEFT JOIN scope_accounting sa ON sa.machine = m.id AND sa.epoch = $1
		WHERE m.scope_state <> 'released' ORDER BY m.id`, a.d.owner.Epoch)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	type scope struct {
		machine                string
		unaccounted, byServing bool
	}
	var scopes []scope
	for rows.Next() {
		var s scope
		if err := rows.Scan(&s.machine, &s.unaccounted, &s.byServing); err != nil {
			return err
		}
		scopes = append(scopes, s)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, s := range scopes {
		// The server marks and releases only what it accounted: a scope a person accounted is theirs.
		within, cancel := context.WithTimeout(ctx, scopeWithin*a.o.nodeTimeout)
		accounted, err := s.byServing, error(nil)
		if s.unaccounted {
			accounted, err = a.autoAccount(within, s.machine)
		}
		if err == nil && accounted {
			err = a.autoRelease(within, s.machine)
		}
		cancel()
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, errNotController):
			return err
		case err != nil:
			a.o.logf("recovery release of machine %s: %v", s.machine, err)
		}
	}
	return a.autoExit(ctx)
}

// autoExit ends recovery mode once every scope is released, by the writes of a person's exit (§7.6). It
// takes the installation state FOR UPDATE before it reads the scopes, as that exit does (T11), and so
// only where a read without a lock found every scope released and the entering person's authority is
// read as not ended.
func (a *API) autoExit(ctx context.Context) error {
	var closed bool
	if err := a.db.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT FROM machine)
		OR EXISTS (SELECT FROM machine WHERE scope_state <> 'released')`).Scan(&closed); err != nil || closed {
		return err
	}
	// Where the authority ended there is nothing to write until a person exits: a pass then locks nothing
	// of the installation or a machine for it.
	may := false
	if err := a.inTx(ctx, func(tx *sql.Tx) (err error) {
		_, may, err = a.entryAuthority(ctx, tx)
		return err
	}); err != nil || !may {
		return err
	}
	return a.inTx(ctx, func(tx *sql.Tx) error {
		if on, err := a.inRecovery(ctx, tx, "UPDATE"); err != nil || !on {
			return err
		}
		scopes, open, _, err := lockScopes(ctx, tx)
		if err != nil || len(scopes) == 0 || open != "" {
			return err
		}
		by, may, err := a.entryAuthority(ctx, tx)
		if err != nil || !may {
			return err
		}
		if err := auth.LockActOrder(ctx, tx); err != nil {
			return err
		}
		return a.writeExit(ctx, tx, &exitBody{Epoch: a.d.owner.Epoch, ExitedBy: by.principal, Role: "admin", Act: by.act,
			Scopes: scopes}, map[string]any{}, true)
	})
}

// inRecovery takes the installation state FOR lock and answers whether recovery mode is in effect, or
// errNotController where the epoch is not this process's.
func (a *API) inRecovery(ctx context.Context, tx *sql.Tx, lock string) (bool, error) {
	var current string
	var recovery bool
	if err := tx.QueryRowContext(ctx, `SELECT epoch, recovery_mode FROM installation_state FOR `+lock).Scan(&current,
		&recovery); err != nil {
		return false, err
	}
	if current != a.d.owner.Epoch {
		return false, errNotController
	}
	return recovery, nil
}

// entryAuthority takes the entering person's principal FOR SHARE and answers whether the server may
// still act for them: not once they are revoked or listed in deniedSubjects.
func (a *API) entryAuthority(ctx context.Context, tx *sql.Tx) (entryAuthority, bool, error) {
	var by entryAuthority
	var iss, sub string
	var revoked bool
	if err := tx.QueryRowContext(ctx, entryAuthoritySQL+` FOR SHARE OF p`, a.d.owner.Epoch).Scan(&by.act, &by.principal, &iss,
		&sub, &revoked); err != nil {
		return by, false, err
	}
	return by, a.mayActFor(revoked, iss, sub), nil
}

// mayActFor reports whether the server may still act for the entering person.
func (a *API) mayActFor(revoked bool, iss, sub string) bool {
	return !revoked && !a.denied.Human(iss, sub)
}

// autoTx runs one step of the server's release of machine m under the installation state FOR SHARE,
// the machine FOR NO KEY UPDATE and the entering person's principal FOR SHARE. step does not run once
// recovery mode has ended, or once that person is revoked or listed in deniedSubjects: the server
// then records nothing further.
func (a *API) autoTx(ctx context.Context, m string, step func(*sql.Tx, entryAuthority) error) error {
	return a.inTx(ctx, func(tx *sql.Tx) error {
		if on, err := a.inRecovery(ctx, tx, "SHARE"); err != nil || !on {
			return err
		}
		if _, err := tx.ExecContext(ctx, `SELECT 1 FROM machine WHERE id = $1 FOR NO KEY UPDATE`, m); err != nil {
			return err
		}
		by, may, err := a.entryAuthority(ctx, tx)
		if err != nil || !may {
			return err
		}
		return step(tx, by)
	})
}

// autoAccount is the post-restore accounting of a scope no restored operation or unaccounted attempt
// is on, which no read of the epoch found under another identity, and whose settle passes with no
// explanation (settled): the start is the first successful read after the transport deadline, the end
// the latest recovery read of this epoch, and no read since the start found another resource version.
// It answers whether it accounted the scope.
func (a *API) autoAccount(ctx context.Context, m string) (bool, error) {
	var accounted bool
	err := a.autoTx(ctx, m, func(tx *sql.Tx, by entryAuthority) error {
		var clean bool
		var stopped sql.NullTime
		if err := tx.QueryRowContext(ctx, `SELECT m.scope_state = 'pre-restore-unaccounted'
				AND NOT `+openOperation+` AND NOT `+unaccountedAttempt+`
				AND NOT `+seenOtherIdentity+`, r.stopped_at
			FROM machine m JOIN cluster c ON c.id = m.cluster JOIN recovery_epoch r ON r.epoch = $2
			WHERE m.id = $1`, m, a.d.owner.Epoch).Scan(&clean,
			&stopped); err != nil {
			return err
		}
		if !clean || !stopped.Valid {
			return nil
		}
		deadline := stopped.Time.Add(a.d.exec.MaxTransportDeadline)
		s := scopeSettle{Machine: m}
		var same bool
		err := tx.QueryRowContext(ctx, `SELECT o.id, o.unread->'identity' IS NULL AND coalesce(`+identityMatch+`, false) `+
			latestRecoveryRead, m, a.d.owner.Epoch).Scan(&s.End, &same)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !same) {
			return nil
		}
		if err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, `SELECT o.id `+firstReadAfter, m, deadline).Scan(&s.Start)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// A version that moved and came back still moved.
		var moved bool
		if err := tx.QueryRowContext(ctx, versionMovedSince, s.Start).Scan(&moved); err != nil || moved {
			return err
		}
		if err := auth.LockActOrder(ctx, tx); err != nil {
			return err
		}
		b := &scopeAccountingBody{DecidedBy: by.principal, Role: "admin", Act: by.act, automatic: true}
		_, err = a.accountScope(ctx, tx, a.d.owner.Epoch, s, deadline, b, map[string]any{})
		var not *refusal
		if errors.As(err, &not) { // the settle rule does not hold, or not yet; nothing was written
			return nil
		}
		accounted = err == nil
		return err
	})
	return accounted && err == nil, err
}

// autoRelease takes a fresh restoration observation and dependency check of a scope the server
// accounted, at most once a settle floor, and records the mark when it releases the scope or found
// something else than the last mark did. It releases only a ready scope whose configuration was
// read and is the one Applied explains, with no later read of another. A scope only a person can
// change (another identity, no Applied, drift) is checked at most once and then left. Where a mark
// was recorded after its observation began, it writes nothing.
func (a *API) autoRelease(ctx context.Context, m string) error {
	var cluster string
	var desired, ct, key sql.NullString
	var version sql.NullInt64
	var left bool
	err := a.db.QueryRowContext(ctx, `SELECT m.cluster, s.desired, rm.ciphertext, rm.key_name, rm.key_version,
			`+seenOtherIdentity+` OR ((s.applied_digest IS NULL OR `+seenDrift+`) AND `+restorationMarked+`)
		FROM machine m JOIN cluster c ON c.id = m.cluster JOIN machine_state s ON s.machine = m.id
		LEFT JOIN release_machine rm ON rm.release = s.desired AND rm.machine = m.id
		WHERE m.id = $1 AND m.scope_state IN ('blocked', 'ready')`, m, a.d.owner.Epoch).Scan(&cluster, &desired, &ct, &key, &version, &left)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && left) {
		return nil
	}
	if err != nil {
		return err
	}
	// The authority is asked before anything is taken, and again where the step is written.
	var may bool
	if err := a.autoTx(ctx, m, func(*sql.Tx, entryAuthority) error { may = true; return nil }); err != nil || !may {
		return err
	}
	var art *boundArtifact
	if desired.Valid {
		art = &boundArtifact{ciphertext: ct.String, key: key.String, version: int(version.Int64)}
	}
	ev, err := a.markEvidenceOf(ctx, m, cluster, desired.String, art, true)
	if errors.Is(err, errReadNotDue) {
		return nil
	}
	if err != nil {
		return err
	}
	return a.autoTx(ctx, m, func(tx *sql.Tx, by entryAuthority) error {
		b, err := a.judgeMark(ctx, tx, ev, a.d.owner.Epoch)
		var not *refusal
		if errors.As(err, &not) { // a person released the scope, or Desired moved, while it was checked
			return nil
		}
		if err != nil {
			return err
		}
		b.MarkedBy, b.Role, b.Act = by.principal, "admin", by.act
		// superseded: a mark was recorded after this observation began, so it rests on newer evidence.
		var superseded, explained bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM machine_event e WHERE e.machine = m.id AND e.epoch = $2
					AND e.kind = 'scope-state' AND e.entry->>'cause' = 'restoration-mark' AND e.revision > o.basis),
				coalesce(o.configuration_digest = s.applied_digest, false)
				AND NOT EXISTS (SELECT FROM observation n WHERE n.machine = m.id AND n.basis > o.basis
					AND n.configuration_digest <> s.applied_digest)
				AND NOT `+seenDrift+` AND NOT `+seenOtherIdentity+`
			FROM machine m JOIN cluster c ON c.id = m.cluster JOIN machine_state s ON s.machine = m.id
			JOIN observation o ON o.machine = m.id AND o.id = $3 WHERE m.id = $1`, m, b.Epoch,
			ev.observation).Scan(&superseded, &explained); err != nil || superseded {
			return err
		}
		release := b.State == "ready" && explained
		if !release {
			same, err := sameAsLastMark(ctx, tx, b, a.d.owner.Epoch)
			if err != nil || same {
				return err
			}
		}
		if err := auth.LockActOrder(ctx, tx); err != nil {
			return err
		}
		if err := a.writeMark(ctx, tx, ev, b, map[string]any{}, true); err != nil || !release {
			return err
		}
		return a.writeRelease(ctx, tx, &scopeReleaseBody{Machine: m, From: b.State, State: "released", Mark: b.Revision,
			ReleasedBy: by.principal, Role: "admin", Act: by.act, Epoch: b.Epoch}, map[string]any{}, true)
	})
}

// sameAsLastMark reports whether b found what the scope's last mark of the epoch did: the state, the
// missing items and why each dependency failed.
func sameAsLastMark(ctx context.Context, tx *sql.Tx, b *scopeMarkBody, epoch string) (bool, error) {
	var raw []byte
	err := tx.QueryRowContext(ctx, lastMark, b.Machine, epoch).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var last struct {
		To           string         `json:"to"`
		Missing      []string       `json:"missing"`
		Dependencies map[string]any `json:"dependencies"`
	}
	if err := json.Unmarshal(raw, &last); err != nil {
		return false, err
	}
	found := func(state string, missing []string, deps map[string]any) string {
		why := func(name string) any { d, _ := deps[name].(map[string]any); return d["cause"] }
		return fmt.Sprint(state, missing, why("access"), why("artifact"))
	}
	return found(last.To, last.Missing, last.Dependencies) == found(b.State, b.Missing, b.Dependencies), nil
}
