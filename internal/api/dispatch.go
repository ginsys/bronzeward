package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/role"

	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/seam"
	"github.com/ginsys/bronzeward/internal/talos"
	"github.com/ginsys/bronzeward/internal/talos/signer"
)

// useTime is what a passed use-time check holds for the dispatch that made it: the certificate
// signed once for the dispatch's observation, check and attempt, and the bound artifact decrypted.
// Neither is stored or logged.
type useTime struct {
	cert     signer.Cert
	artifact provider.Artifact
}

// errUseTime is a use-time check one dependency failed: nothing was committed and nothing sent.
var errUseTime = errors.New("the use-time check failed")

// dispatchPlan takes an approved apply-config plan to its sent attempt (execution-recovery.md
// §3.1 to §3.5): the certificate signed once and the bound artifact decrypted, recorded as the
// use-time check; an evidence observation taken with that certificate; the commitment; and the
// attempt. An operation another loop committed first is that loop's.
func (a *API) dispatchPlan(ctx context.Context, c dispatchCandidate) error {
	// The candidate list is a pass old: it is read again before any protected resource is, so a plan
	// revoked, expired or closed by an earlier dispatch while it queued gets neither (§3.1).
	now, err := a.dispatchCandidates(ctx, c.plan)
	if err != nil || len(now) == 0 {
		return err
	}
	u, err := a.useTimeCheck(ctx, c.machine, c.cluster, c.plan, "")
	if err != nil {
		return err
	}
	if _, err := a.observe(ctx, c.machine, observeFor{purpose: "evidence", plan: c.plan, cert: &u.cert}); err != nil {
		return err
	}
	seam.At("dispatch-evidence") // the use-time check and the evidence recorded, nothing committed
	cm, err := a.commitPlan(ctx, c.plan)
	if err != nil {
		return err
	}
	seam.At("dispatch-committed") // the operation committed, no attempt recorded
	return a.attemptAndSend(ctx, cm.Operation, 1, c.machine, c.plan, u)
}

// advance carries one operation this process owns a step on: a committed one to its attempt; a
// verifying one to its completion observation; an unresolved one to a recovery observation, and,
// classified safe to retry, to a new attempt.
func (a *API) advance(ctx context.Context, op heldOperation) error {
	if !op.sent && op.state != "verifying" {
		if done, err := a.cancelUnattempted(ctx, op); done || err != nil {
			return err
		}
	}
	switch op.state {
	case "committed":
		u, err := a.useTimeCheck(ctx, op.machine, op.cluster, op.plan, op.id)
		if err != nil {
			return err
		}
		return a.attemptAndSend(ctx, op.id, op.gen, op.machine, op.plan, u)
	case "verifying":
		return a.verify(ctx, op.id, op.gen, op.machine, op.plan, "completion")
	}
	// An attempt nobody accounted for is accounted by a decision (§5.2) before any observation can
	// settle the operation (rows 012-015, 020). The decision names recovery observations as its
	// settle's start and end, so the loop takes them, paced, and settles nothing on them.
	if op.unaccounted {
		due, err := a.recoveryReadDue(ctx, op.id)
		if err != nil || !due {
			return err
		}
		o, err := a.observe(ctx, op.machine, observeFor{purpose: "recovery", plan: op.plan, operation: op.id, paced: true})
		if errors.Is(err, errReadNotDue) {
			return nil
		}
		if err != nil {
			return err
		}
		a.o.logf("operation %s: recovery observation %s: an attempt is not accounted for", op.id, o.ID)
		return nil
	}
	// Unresolved. An operation classified safe to retry (§3.3) takes its new attempt at once; any
	// other is observed, each observation signing a certificate of its own: one with a recorded attempt
	// for its completion, which alone can complete or fail it (§4), one with none for recovery.
	if op.retry {
		return a.retryAttempt(ctx, op)
	}
	purpose := "recovery"
	if op.sent {
		purpose = "completion"
	}
	o, err := a.observe(ctx, op.machine, observeFor{purpose: purpose, plan: op.plan, operation: op.id})
	if err != nil {
		return err
	}
	s, err := a.settleOperation(ctx, op.id, op.gen, o.ID)
	if err != nil {
		return err
	}
	a.o.logf("operation %s: %s observation %s: %s: %s", op.id, purpose, o.ID, s.Outcome, s.Cause)
	if s.Outcome != "safe-to-retry" {
		return nil
	}
	return a.retryAttempt(ctx, op)
}

// retryAttempt is a retry's attempt on new evidence (execution-recovery.md §3.3): a new certificate
// with its use-time check, an evidence observation recorded for the operation and taken with that
// certificate, and the attempt on it. A certificate lives for one use, so the classification's
// observation, which read through an earlier one, is not the evidence; it is not reclassified here.
func (a *API) retryAttempt(ctx context.Context, op heldOperation) error {
	u, err := a.useTimeCheck(ctx, op.machine, op.cluster, op.plan, op.id)
	if err != nil {
		return err
	}
	if _, err := a.observe(ctx, op.machine, observeFor{purpose: "evidence", plan: op.plan, operation: op.id, cert: &u.cert}); err != nil {
		return err
	}
	return a.attemptAndSend(ctx, op.id, op.gen, op.machine, op.plan, u)
}

// recoveryReadDue is whether the loop takes a recovery observation of an operation with an
// unaccounted attempt (§5.2): once its attempts' latest transport deadline has passed, and then once
// per settle floor after the last read was recorded (the decision measures the floor from there), so
// that a decision finds the first successful read after that deadline and one begun after the floor,
// with no read on every pass. A read still in progress counts from its start. The floor is the
// machine's: any recovery read of it, the recovery start's of its scope included, paces this one.
func (a *API) recoveryReadDue(ctx context.Context, operation string) (bool, error) {
	var due bool
	err := a.db.QueryRowContext(ctx, `WITH d AS (SELECT max(transport_deadline) AS at, max(machine) AS machine
			FROM attempt WHERE operation = $1)
		SELECT clock_timestamp() > d.at AND NOT EXISTS (SELECT FROM observation_start s
				JOIN machine_event e ON e.machine = s.machine AND e.revision = s.revision
				LEFT JOIN observation o ON o.machine = s.machine AND o.basis = s.revision
			WHERE s.machine = d.machine AND s.purpose = 'recovery' AND e.at > d.at
				AND coalesce(o.at, e.at) > clock_timestamp() - make_interval(secs => $2))
		FROM d`, operation, a.d.exec.SettleFloor.Seconds()).Scan(&due)
	return due, err
}

// useTimeCheck is §3.1 item 2: the certificate signed for the dispatch, and the decryption of the
// bound artifact under the bound key identity and version, recorded with their results and the time
// as one use-time check entry on the machine's timeline, never the values. The certificate covers
// the node reads, the plan's check validity and its transport deadline, and is never shortened to
// fit the maximum. A failed dependency fails the check: errUseTime, with nothing committed or sent.
// The check's window runs from the database time before the first dependency read.
func (a *API) useTimeCheck(ctx context.Context, machine, cluster, plan, operation string) (useTime, error) {
	started, err := a.dbClock(ctx)
	if err != nil {
		return useTime{}, err
	}
	var art boundArtifact
	var span float64 // the plan's check validity and transport deadline, in seconds
	if err := a.db.QueryRowContext(ctx, `SELECT rm.ciphertext, rm.key_version, rm.key_name,
			EXTRACT(EPOCH FROM p.check_validity + p.transport_deadline)::float8 FROM plan p
		JOIN release_machine rm ON rm.release = p.release AND rm.machine = p.machine WHERE p.id = $1`, plan).Scan(&art.ciphertext,
		&art.version, &art.key, &span); err != nil {
		return useTime{}, err
	}
	life := nodeUseLife*a.o.nodeTimeout + time.Duration(span*float64(time.Second))
	u, deps, failed, err := a.checkDependencies(ctx, cluster, "use-time check of "+plan, &art, life)
	if err != nil {
		return u, err
	}
	result := "passed"
	if failed {
		result = "failed"
	}
	entry := map[string]any{"plan": plan, "controller": a.d.owner.ID, "result": result, "dependencies": deps,
		"started": started.UTC().Format(time.RFC3339Nano)}
	if operation != "" {
		entry["operation"] = operation
	}
	if err := a.recordUseTimeCheck(ctx, machine, entry); err != nil {
		return useTime{}, err
	}
	if failed {
		return useTime{}, fmt.Errorf("plan %s: %w", plan, errUseTime)
	}
	return u, nil
}

// boundArtifact is a release's artifact for one machine as its release_machine row binds it: the
// ciphertext and the key name and version it is encrypted under.
type boundArtifact struct {
	ciphertext, key string
	version         int
}

// checkDependencies is §3.1 item 2's two reads, shared by the use-time check and the restoration
// mark's dependency check (§7.3 step 3, choice §10.20): a certificate signed for life from the
// cluster's CA key, and the decryption of art under the executor identity, when art is set. It
// answers each dependency's result as an entry records it, never the values, and whether one
// failed; quoted names the reads in the pass-through log.
func (a *API) checkDependencies(ctx context.Context, cluster, quoted string, art *boundArtifact,
	life time.Duration) (useTime, map[string]any, bool, error) {
	var u useTime
	deps := map[string]any{}
	failed := false
	fail := func(name, cause string) {
		deps[name] = map[string]any{"result": "failed", "cause": cause}
		failed = true
	}
	switch c, cause, err := a.certFor(ctx, cluster, role.Admin, life); {
	case err == nil:
		u.cert = c
		x := accessOf(c)
		deps["access"] = map[string]any{"result": "passed", "path": x.Path, "version": x.Version,
			"created": x.CreatedTime.UTC().Format(time.RFC3339Nano), "serial": x.Serial,
			"notAfter": x.NotAfter.UTC().Format(time.RFC3339Nano)}
	case ctx.Err() != nil:
		return u, nil, false, ctx.Err()
	case cause == "": // a database failure, not a credential one
		return u, nil, false, err
	default:
		fail("access", cause)
		a.quoteObservation(quoted, cause, err)
	}
	switch {
	case art == nil:
	case art.key != a.d.exe.ArtifactKey():
		fail("artifact", "key-mismatch") // the bound key is not the one the executor decrypts under
	default:
		plain, err := a.d.exe.DecryptArtifact(ctx, provider.Ciphertext(art.ciphertext), art.version)
		switch {
		case err == nil:
			u.artifact = plain
			deps["artifact"] = map[string]any{"result": "passed", "key": art.key, "version": art.version}
		case ctx.Err() != nil:
			return u, nil, false, ctx.Err()
		case errors.Is(err, provider.ErrUnavailable):
			fail("artifact", "provider-unavailable")
		default:
			c := accessCause(err)
			if c == "provider-unavailable" { // not a provider status: the ciphertext or the version was refused
				c = "refused"
			}
			fail("artifact", c)
		}
	}
	return u, deps, failed, nil
}

// dbClock is the database's current time, the one clock the use-time check, the evidence and every
// timeline entry are compared on.
func (a *API) dbClock(ctx context.Context) (time.Time, error) {
	var t time.Time
	err := a.db.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&t)
	return t, err
}

// useTimeCheckCause is why the latest use-time check this controller recorded for the plan does not
// hold at time at, or "" when it does (§3.2 comparison 3, §3.3 comparison 3): there is none, the
// check failed, it used another certificate than the evidence observation did (the CA key's path,
// version and created_time, and the serial), the certificate has passed its NotAfter, or the plan's
// validity window, measured from before its dependency reads, has run out. The attempt is sent with
// the check's certificate, so one made again after its attempt transaction failed, with a
// certificate signed again, does not rest on evidence another certificate read.
func (a *API) useTimeCheckCause(ctx context.Context, tx *sql.Tx, machine, plan, evidence string, at time.Time) (string, error) {
	var cause string
	err := tx.QueryRowContext(ctx, `SELECT CASE WHEN e.entry->>'result' <> 'passed' THEN 'the use-time check failed'
				WHEN (e.entry #>> '{dependencies,access,path}', (e.entry #>> '{dependencies,access,version}')::bigint,
						e.entry #>> '{dependencies,access,created}', e.entry #>> '{dependencies,access,serial}')
					IS DISTINCT FROM (o.access_path, o.access_version, o.access_created, o.access_serial)
					THEN 'the use-time check used another certificate than the evidence'
				WHEN (e.entry #>> '{dependencies,access,notAfter}')::timestamptz <= $4::timestamptz
					THEN 'the certificate passed its NotAfter'
				WHEN $4::timestamptz - LEAST(e.at, (e.entry->>'started')::timestamptz) > p.check_validity THEN 'the use-time check is older than the plan allows' ELSE '' END
			FROM machine_event e JOIN plan p ON p.id = $2 LEFT JOIN observation o ON o.id = $5
			WHERE e.machine = $1 AND e.kind = 'use-time-check' AND e.entry->>'plan' = $2 AND e.entry->>'controller' = $3
			ORDER BY e.revision DESC LIMIT 1`, machine, plan, a.d.owner.ID, at, evidence).Scan(&cause)
	if errors.Is(err, sql.ErrNoRows) {
		return "no use-time check is recorded for this plan", nil
	}
	return cause, err
}

// recordUseTimeCheck appends the use-time check entry under the same epoch check and machine lock
// as an observation's.
func (a *API) recordUseTimeCheck(ctx context.Context, machine string, entry map[string]any) error {
	body, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	return a.inTx(ctx, func(tx *sql.Tx) error {
		var current string
		if err := tx.QueryRowContext(ctx, `SELECT epoch FROM installation_state FOR SHARE`).Scan(&current); err != nil {
			return err
		}
		if current != a.d.owner.Epoch {
			return errNotController
		}
		var rev int64
		at, err := nextEntry(ctx, tx, machine, &rev)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO machine_event (machine, revision, epoch, kind, entry, at)
			VALUES ($1, $2, $3, 'use-time-check', $4::jsonb, $5)`, machine, rev, current, string(body), at)
		return err
	})
}

// attemptAndSend records the operation's attempt and, only if it is recorded, makes its one
// request under the attempt's absolute transport deadline; records the response; and, when the
// node accepted, takes the completion observation. An attempt that is refused sent nothing, and
// its refusal is recorded and settled by the attempt itself.
func (a *API) attemptAndSend(ctx context.Context, operation string, gen int64, machine, plan string, u useTime) error {
	// A stopping server starts no send. A recorded attempt is a send in flight, so neither its record
	// nor the send ends with ctx (persistence-api.md §11 rule 10).
	if err := ctx.Err(); err != nil {
		return err
	}
	rctx, done := outliving(ctx, time.Time{}, recordGrace)
	at, err := a.recordAttempt(rctx, operation, gen)
	done()
	if err != nil {
		return err
	}
	seam.At("dispatch-attempted") // the attempt recorded, nothing sent
	record, done := outliving(ctx, at.Deadline.Add(recordGrace), 0)
	defer done()
	sctx, cancel := context.WithDeadline(record, at.Deadline)
	resp := a.send(sctx, u.cert, at, u.artifact)
	cancel()
	seam.At("dispatch-sent") // the request made, no response recorded
	return a.respond(ctx, record, at.Attempt, operation, gen, machine, plan, resp)
}

// respond records the attempt's response. The response is held only in this process, so a lost
// database connection is retried after each lease until the record commits (DS row 016). One that
// commits after a takeover (§3.4), by another controller or by this one on an admin's
// request, is a late response: recordResponse decides what is recorded and what moves, and the
// operation stays with its new owner. A retry that finds the response already recorded met a COMMIT
// that succeeded after its reply was lost: the loop carries the operation on from its recorded
// state. Any other failure leaves the operation sending until a takeover moves it to unresolved
// (§3.4): an admin's, or another instance's once this one's registration is lapsed. record is the
// context the response is written under, which outlives ctx; once ctx has ended the retry waits no
// longer than stoppingRetry and no completion observation is taken (persistence-api.md §11 rule 10).
func (a *API) respond(ctx, record context.Context, attempt, operation string, gen int64, machine, plan string, resp talos.Response) error {
	r, err := a.recordResponse(record, attempt, resp)
	for err != nil && connLost(err) {
		ended, wait := ctx.Done(), a.d.timers.Lease
		if ctx.Err() != nil {
			ended, wait = nil, min(wait, stoppingRetry)
		}
		a.o.logf("operation %s: response of attempt %s not recorded: %v; retried after %s", operation, attempt, err, wait)
		select {
		case <-record.Done():
			return err
		case <-ended: // retried at once
		case <-time.After(wait):
		}
		r, err = a.recordResponse(record, attempt, resp)
		var ref *outcomeRefused
		if errors.As(err, &ref) && ref.Cause == alreadyResponded {
			seam.At("dispatch-responded")
			return nil
		}
	}
	if err != nil {
		return err
	}
	seam.At("dispatch-responded") // the response recorded, no completion observation
	if r.State != "verifying" || ctx.Err() != nil {
		return nil
	}
	return a.verify(ctx, operation, gen, machine, plan, "completion")
}

// verify takes an observation for operation of the given purpose and settles the operation on it.
func (a *API) verify(ctx context.Context, operation string, gen int64, machine, plan, purpose string) error {
	o, err := a.observe(ctx, machine, observeFor{purpose: purpose, plan: plan, operation: operation})
	if err != nil {
		return err
	}
	seam.At("dispatch-observed") // the observation recorded, the operation not settled on it
	s, err := a.settleOperation(ctx, operation, gen, o.ID)
	if err != nil {
		return err
	}
	a.o.logf("operation %s: %s observation %s: %s: %s", operation, purpose, o.ID, s.Outcome, s.Cause)
	return nil
}
