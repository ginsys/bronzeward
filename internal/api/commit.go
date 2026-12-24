package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
)

// commitRefused is a commitment refused by one of execution-recovery.md §3.2's comparisons, named
// by its number ("1" to "6"), with what failed and, for comparison 3, the observation that showed
// it. Comparison 0 fails only on a plan already committed, which is not a refusal
// (errAlreadyCommitted).
type commitRefused struct {
	Comparison, Cause, Observation string
	// Holder and NodeName are comparison 6a's: the other machine's identifier and the node name it holds. A node name is
	// never a secret (client contracts A9 item 8); the entry holds no hostname.
	Holder, NodeName string
	// Drift marks comparison 3's refusal on the evidence's configuration digest, whose recording
	// applies §6.1 and §6.5 to that evidence (§3.2, choice §10.23).
	Drift bool
}

func (r *commitRefused) Error() string {
	return fmt.Sprintf("commitment refused by comparison %s: %s", r.Comparison, r.Cause)
}

func refuseCommitment(comparison, cause string) error {
	return &commitRefused{Comparison: comparison, Cause: cause}
}

// errAlreadyCommitted is a commitment not attempted because the plan already has its operation,
// committed by an attempt that took the machine's lock first: the plan's outcome, not a refusal
// (§3.2 comparison 0, DS row 009).
var errAlreadyCommitted = errors.New("the plan is already committed")

// committed is what a commitment created: the plan, its operation, the evidence observation it
// linked and the commitment entry's revision.
type committed struct {
	Plan, Operation, Observation string
	Revision                     int64
}

// commitPlan commits an approved apply-config plan (T6, execution-recovery.md §3.2,
// persistence-api.md §5) as this process, the controller of the current epoch. It holds, in
// persistence-api.md §5 rule 5's order, the installation state FOR SHARE, the cluster's machine rows in
// one id-ordered pass (its own FOR NO KEY UPDATE, the others FOR SHARE, for comparison 6a), its assignment
// head, the approving principal (the approver, or the rule's author), for an approval by rule the
// rule, and the approval FOR SHARE, the plan's state FOR UPDATE and the cluster's rollout lock
// (choice §10.29); reads the time after the last lock (rule 4); compares 0 to 6a in order, 1
// repeating the worker restriction for an approval by rule (persistence-api.md §10.3.3); and
// creates the plan's apply-config operation in committed, owned
// by this process at generation 1 in the current epoch, commits the plan to it and appends the
// commitment entry. A refusal rolls back and is
// recorded as a refusal entry by a separate transaction (§4.1). It sends nothing: §3.1 item 2's
// use-time check and the attempt are the dispatch's (ginsys/bronzeward#26).
func (a *API) commitPlan(ctx context.Context, plan string) (committed, error) {
	if a.d.owner.ID == "" {
		return committed{}, errNotController
	}
	var r committed
	var machine string
	err := a.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		r, machine, err = a.commitTx(ctx, tx, plan)
		return err
	})
	var refused *commitRefused
	if !errors.As(err, &refused) || machine == "" {
		return r, err
	}
	switch rerr := a.recordCommitRefusal(ctx, machine, plan, refused); {
	case errors.Is(rerr, errAlreadyCommitted): // committed by another attempt since this one rolled back
		return committed{}, rerr
	case rerr != nil:
		// Only a recorded refusal answers *commitRefused: an unrecorded one is attempted again.
		return committed{}, fmt.Errorf("%v, but its refusal entry was not recorded: %w", err, rerr)
	}
	return committed{}, err
}

// share answers the FOR SHARE clause of the named read, dropped by its control (options.noReadLock).
func (a *API) share(lock string) string {
	if a.o.noReadLock == lock {
		return ``
	}
	return ` FOR SHARE`
}

// superseded reports whether current, the installation's epoch, is not this process's: such a
// process issues no ownership (persistence-api.md §5.1). Its control (options.noProcessEpoch)
// drops the comparison.
func (a *API) superseded(current string) bool {
	return current != a.d.owner.Epoch && !a.o.noProcessEpoch
}

// commitTx is commitPlan's transaction. It answers the plan's machine once known, so a refusal can
// be recorded on its timeline.
func (a *API) commitTx(ctx context.Context, tx *sql.Tx, plan string) (committed, string, error) {
	r := committed{Plan: plan}
	var current string
	var recovery bool
	if err := tx.QueryRowContext(ctx, `SELECT epoch, recovery_mode FROM installation_state`+a.share("installation state")).Scan(
		&current, &recovery); err != nil {
		return r, "", err
	}
	if a.superseded(current) {
		return r, "", errNotController
	}
	// A plan row and its release are immutable, so their bindings are read before the machine's lock.
	var machine, cluster, kind, assignment, contract, release string
	var desired sql.NullString
	var baseline, bound sql.NullInt64
	var maxAgeMicros int64
	err := tx.QueryRowContext(ctx, `SELECT p.machine, p.cluster, p.kind, p.assignment_revision, p.desired_release,
			p.baseline_revision, p.drift_record, (extract(epoch FROM p.max_observation_age) * 1000000)::bigint, r.contract, p.release
		FROM plan p JOIN release r ON r.id = p.release WHERE p.id = $1`, plan).Scan(&machine, &cluster, &kind, &assignment,
		&desired, &baseline, &bound, &maxAgeMicros, &contract, &release)
	if err != nil {
		return r, "", fmt.Errorf("commitment of plan %s: %w", plan, err)
	}
	if kind != "apply-config" {
		return r, "", fmt.Errorf("commitment of plan %s: a plan of kind %s", plan, kind)
	}
	maxAge := time.Duration(maxAgeMicros) * time.Microsecond
	// The machine's lock is the one a publication's selection takes (publish.go), so Desired, read
	// under it, is the one a publication committed before it or will change only after it. It is taken
	// in one pass over the cluster's machine rows, which comparison 6a reads.
	lock := ` FOR NO KEY UPDATE`
	if a.o.noMachineLock {
		lock = ``
	}
	if err := a.lockClusterMachines(ctx, tx, cluster, machine, lock); err != nil {
		return r, machine, err
	}
	var scope string
	var frozen bool
	var drift sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT scope_state, frozen FROM machine WHERE id = $1`, machine).Scan(&scope,
		&frozen); err != nil {
		return r, machine, err
	}
	if drift, err = openDrift(ctx, tx, machine); err != nil {
		return r, machine, err
	}
	var msDesired sql.NullString
	var msBaseline sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT desired, baseline_revision FROM machine_state WHERE machine = $1`,
		machine).Scan(&msDesired, &msBaseline); err != nil {
		return r, machine, err
	}
	var head sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT head_revision_id FROM assignment WHERE machine = $1`+a.share("assignment head"),
		machine).Scan(&head)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return r, machine, err
	}
	// Every writer of a plan's state holds its machine first, so the approval read here is the one
	// the state lock below reads.
	var approval, authority, rule sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT s.approval, a.authority, a.rule FROM plan_state s
		LEFT JOIN approval a ON a.id = s.approval WHERE s.plan = $1`, plan).Scan(&approval, &authority, &rule); err != nil {
		return r, machine, err
	}
	if authority.Valid {
		if _, err := tx.ExecContext(ctx, `SELECT FROM principal WHERE id = $1 FOR SHARE`, authority.String); err != nil {
			return r, machine, err
		}
	}
	// A revocation of the rule, or its author's lost role, waits for this commitment or precedes it.
	if rule.Valid {
		if _, err := tx.ExecContext(ctx, `SELECT FROM approval_rule WHERE id = $1 FOR SHARE`, rule.String); err != nil {
			return r, machine, err
		}
	}
	var approvalEpoch string
	var approvalRevision int64
	if approval.Valid {
		if err := tx.QueryRowContext(ctx, `SELECT epoch, revision FROM approval WHERE id = $1 FOR SHARE`,
			approval.String).Scan(&approvalEpoch, &approvalRevision); err != nil {
			return r, machine, err
		}
	}
	var state string
	var operation sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT state, operation FROM plan_state WHERE plan = $1 FOR UPDATE`, plan).Scan(&state,
		&operation); err != nil {
		return r, machine, err
	}
	// The cluster's rollout lock, which only commitments take, last: another machine's commitment
	// holding the rollout scope uncommitted is waited for here, before the time is read, not at the
	// operation's insert after it.
	if a.o.noReadLock != "rollout" {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, rolloutLockClass,
			cluster); err != nil {
			return r, machine, err
		}
	}
	// PA §5 rule 4: the commitment's time, and the expiry and age judged against it, follow every
	// lock. The plan's state is the one §8.1 reads at that time, so a refusal names what a reader sees.
	denied, err := a.deniedHumans()
	if err != nil {
		return r, machine, err
	}
	var at time.Time
	var reads, ended string
	if err := tx.QueryRowContext(ctx, projectedState, plan, denied).Scan(&at, &reads, &ended); err != nil {
		return r, machine, err
	}

	// 0: no operation exists for the plan. One that exists was committed by an attempt that took the
	// machine's lock first: the plan's outcome, rolled back without a refusal entry.
	if operation.Valid || state == "committed" {
		return r, machine, fmt.Errorf("commitment of plan %s: %w", plan, errAlreadyCommitted)
	}
	// 1: approved, unexpired, not cancelled, the approval not revoked, its identity not revoked, an
	// approval by rule not ended with its rule, and the approval recorded in the current epoch. An
	// approval by rule also holds the plan's machine to be a worker.
	switch {
	case reads == "expired":
		return r, machine, refuseCommitment("1", "the plan has expired")
	case reads == "revoked" && state == "approved":
		return r, machine, refuseCommitment("1", revokedCause(ended))
	case reads != "approved":
		return r, machine, refuseCommitment("1", "the plan is "+reads)
	case approvalEpoch != current:
		return r, machine, refuseCommitment("1", "the approval is of an earlier epoch")
	}
	if rule.Valid {
		worker, err := workerFor(ctx, tx, kind, release, machine)
		if err != nil {
			return r, machine, err
		}
		if !worker {
			return r, machine, refuseCommitment("1", causeNotWorker)
		}
		// A rule with a window sends the plans it approved only inside it, judged at the commitment's
		// time. The rule is held FOR SHARE above, and it is immutable, so its window is the one read.
		var open sql.NullBool
		err = tx.QueryRowContext(ctx, `SELECT `+ruleOpensSQL("$2::timestamptz")+` <= $2::timestamptz FROM approval_rule ru
			WHERE ru.id = $1 AND ru.window_zone IS NOT NULL`, rule.String, at).Scan(&open)
		switch {
		case errors.Is(err, sql.ErrNoRows): // no window: now
		case err != nil:
			return r, machine, err
		case !open.Bool:
			return r, machine, fmt.Errorf("commitment of plan %s: the rule's window is not open: %w", plan, errApplyOutsideWindow)
		}
	} else {
		// A person's approval is committed only once its apply is started (T5j), and inside the start's
		// window when it has one, judged at the commitment's time. A start holds the machine FOR NO KEY UPDATE,
		// so this reads one that preceded this commitment.
		var window string
		err := tx.QueryRowContext(ctx, `SELECT `+applyWindowSQL("$2::timestamptz")+` FROM apply_start st WHERE st.approval = $1`,
			approval.String, at).Scan(&window)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return r, machine, fmt.Errorf("commitment of plan %s: %w", plan, errApplyNotStarted)
		case err != nil:
			return r, machine, err
		case window == "before" || window == "closed":
			return r, machine, fmt.Errorf("commitment of plan %s: the window is %s: %w", plan, window, errApplyOutsideWindow)
		}
	}
	// 2: the assignment head, the baseline revision and Desired are the bound ones. The plan row
	// fixes the artifact, operation, mode and parameters, and keeps its route through an endpoint
	// change (persistence-api.md §3.3).
	if cause := comparison2(machineBinding{head: head, desired: msDesired, baseline: msBaseline},
		planBinding{assignment: assignment, desired: desired, baseline: baseline}); cause != "" {
		return r, machine, refuseCommitment("2", cause)
	}
	// 3: the evidence is the latest observation recorded for this plan's dispatch by this process
	// (§3.1 item 1), begun after the approval and no older than the plan binds (measured from its
	// start entry, when the read began). A start with no recorded observation does not count.
	// Evidence that is missing, begun before the approval, too old or left the identity, the
	// configuration or the running version unread is no evidence: nothing is refused, and fresh
	// evidence decides (as an adoption's, choice §10.27). The PoC binds no health precondition.
	var obs sql.NullString
	var basis int64
	var startedAt time.Time
	var identityMatches, digestMatches, minorMatches bool
	var unread sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT o.id, o.basis, se.at,
			(SELECT string_agg(k, ', ' ORDER BY k) FROM jsonb_object_keys(o.unread) k
				WHERE k IN ('identity', 'configuration', 'runningVersion')),
			`+identityMatch+`, o.configuration_digest IS NOT DISTINCT FROM p.expected_digest, `+minorMatch+`
		FROM observation o JOIN observation_start s ON s.machine = o.machine AND s.revision = o.basis
			JOIN machine_event se ON se.machine = o.machine AND se.revision = o.basis
			JOIN plan p ON p.id = s.plan JOIN release rl ON rl.id = p.release
			JOIN machine m ON m.id = o.machine JOIN cluster c ON c.id = m.cluster
		WHERE o.machine = $1 AND s.purpose = 'evidence' AND s.plan = $2 AND s.controller = $3
		ORDER BY o.basis DESC LIMIT 1`, machine, plan, a.d.owner.ID).Scan(&obs, &basis, &startedAt, &unread, &identityMatches,
		&digestMatches, &minorMatches)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return r, machine, err
	}
	switch {
	case !obs.Valid:
		return r, machine, fmt.Errorf("commitment of plan %s: no evidence is recorded for it: %w", plan, errNoEvidence)
	case unread.Valid:
		return r, machine, fmt.Errorf("commitment of plan %s: evidence %s did not read the %s: %w", plan, obs.String,
			unread.String, errNoEvidence)
	case basis <= approvalRevision:
		return r, machine, fmt.Errorf("commitment of plan %s: evidence %s began before the approval: %w", plan, obs.String,
			errNoEvidence)
	case at.Sub(startedAt) > maxAge:
		return r, machine, fmt.Errorf("commitment of plan %s: evidence %s is older than the plan allows: %w", plan,
			obs.String, errNoEvidence)
	}
	// The use-time check recorded with the evidence holds for the plan's validity window at this
	// commitment, or the dispatch checks again.
	if cause, err := a.useTimeCheckCause(ctx, tx, machine, plan, obs.String, at); err != nil {
		return r, machine, err
	} else if cause != "" {
		return r, machine, fmt.Errorf("commitment of plan %s: %s: %w", plan, cause, errNoEvidence)
	}
	// The evidence's identity, digest and running minor, then any later observation, of any purpose
	// and by any process, that read one of them otherwise. A refusal names the observation that
	// showed it, not the digest: no read answers a digest (choice §17.38).
	newer, err := newerContradiction(ctx, tx, machine, plan, basis)
	if err != nil {
		return r, machine, err
	}
	refused := func(cause, observation string) error {
		return &commitRefused{Comparison: "3", Cause: cause, Observation: observation}
	}
	switch {
	case !identityMatches:
		return r, machine, refused("the evidence shows another machine identity", obs.String)
	case !digestMatches:
		return r, machine, &commitRefused{Comparison: "3", Cause: "the evidence shows a configuration digest other than the plan's",
			Observation: obs.String, Drift: true}
	case !minorMatches:
		return r, machine, refused("the evidence shows a running Talos minor other than the release's contract", obs.String)
	case newer.Valid:
		return r, machine, refused("a newer observation contradicts the evidence", newer.String)
	}
	// 4 and 5: no operation holds the machine scope or the cluster's rollout scope. The machine's
	// lock orders 4 and the rollout lock 5. Only a commitment enters the rollout scope, so the scope's
	// unique index, which still refuses a second holder, is not reached.
	var machineHeld, rolloutHeld bool
	if err := tx.QueryRowContext(ctx, `SELECT
			EXISTS (SELECT FROM operation WHERE machine = $1 AND kind = 'apply-config'
				AND state IN ('committed', 'sending', 'verifying', 'unresolved')),
			EXISTS (SELECT FROM operation WHERE cluster = $2 AND kind = 'apply-config'
				AND state IN ('committed', 'sending', 'verifying', 'unresolved'))`, machine, cluster).Scan(&machineHeld,
		&rolloutHeld); err != nil {
		return r, machine, err
	}
	switch {
	case machineHeld:
		return r, machine, refuseCommitment("4", "an operation holds the machine scope")
	case rolloutHeld:
		return r, machine, refuseCommitment("5", rolloutCause)
	}
	// 6: the scope gate, which its control (options.noScopeGate) drops.
	if cause := scopeGate(frozen, drift, bound, scope, recovery); cause != "" && !a.o.noScopeGate {
		return r, machine, refuseCommitment("6", cause)
	}
	// 6a: the hostname gate. No other machine of the cluster has an Applied release that holds the node
	// name the bound release gives this machine, unless this machine's own Applied holds it already. The
	// cluster's machine rows are held, so no publication, adoption or completed apply changes an Applied
	// release between this read and the commit. The refusal names the other machine, never a hostname.
	holder, err := hostnameHeldBy(ctx, tx, machine, release)
	if err != nil {
		return r, machine, err
	}
	if holder != nil {
		return r, machine, &commitRefused{Comparison: "6a", Holder: holder.ID, NodeName: holder.NodeName,
			Cause: "the Applied release of machine " + holder.label() + " holds the Kubernetes node name this release gives the machine"}
	}

	r.Operation, r.Observation = id.New(id.Operation), obs.String
	_, err = tx.ExecContext(ctx, `INSERT INTO operation (id, kind, state, epoch, owner, owner_gen, owner_epoch, plan, machine,
			cluster, created_at)
		VALUES ($1, 'apply-config', 'committed', $2, $3, 1, $2, $4, $5, $6, $7)`,
		r.Operation, current, a.d.owner.ID, plan, machine, cluster, at)
	if err != nil {
		return r, machine, err
	}
	if err := tx.QueryRowContext(ctx, `UPDATE machine SET revision_counter = revision_counter + 1 WHERE id = $1
		RETURNING revision_counter`, machine).Scan(&r.Revision); err != nil {
		return r, machine, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO machine_event (machine, revision, epoch, kind, entry, at)
		VALUES ($1, $2, $3, 'commitment', jsonb_build_object('plan', $4::text, 'operation', $5::text, 'approval', $6::text,
			'observation', $7::text, 'controller', $8::text, 'generation', 1,
			'comparisons', jsonb_build_array('0', '1', '2', '3', '4', '5', '6', '6a')), $9)`,
		machine, r.Revision, current, plan, r.Operation, approval.String, r.Observation, a.d.owner.ID, at); err != nil {
		return r, machine, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE plan_state SET state = 'committed', operation = $2, revision = revision + 1,
		updated_at = $3 WHERE plan = $1`, plan, r.Operation, at)
	return r, machine, err
}

// lockClusterMachines takes the machine rows of the plan's cluster in id order, one row at a time
// (persistence-api.md §5 rule 5; execution-recovery.md §3.2 comparison 6a): the commitment's own row
// with own, every other row FOR SHARE. The gate reads other machines' Applied releases, which a
// publication, an adoption and a completed apply change under their machine's row. Two commitments of
// one cluster take rows in the same order, so neither waits for a row the other holds while holding
// one the other wants. A machine inserted after the list is read has no Applied release to read, so
// the gate cannot miss it. The control (options.noReadLock "other machines") drops the share locks. The
// rollout control (noReadLock "rollout") drops them too, since this pass orders the commitments that lock orders.
func (a *API) lockClusterMachines(ctx context.Context, tx *sql.Tx, cluster, machine, own string) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM machine WHERE cluster = $1 ORDER BY id`, cluster)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			_ = rows.Close()
			return err
		}
		ids = append(ids, m)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	other := a.share("other machines")
	if a.o.noReadLock == "rollout" {
		// The pass orders two commitments of one cluster by itself, so the rollout lock's control drops it too.
		other = ``
	}
	for _, m := range ids {
		lock := other
		if m == machine {
			lock = own
		}
		if _, err := tx.ExecContext(ctx, `SELECT FROM machine WHERE id = $1`+lock, m); err != nil {
			return err
		}
	}
	return nil
}

const rolloutCause = "an operation holds the cluster's rollout scope"

// rolloutLockClass is the rollout lock's class in the two-int4 advisory key space; the cluster's
// hashed id is its object. Two clusters whose ids hash alike only share a lock.
const rolloutLockClass = 0x62777273 // "bwrs"

// identityMatch and minorMatch compare an observation o of machine m in cluster c with what they
// bind (§3.2 comparison 3, choice §10.26): the identity under the machine's identity key and the
// cluster's Talos ID; the running minor with release rl's contract.
const (
	identityMatch = `(CASE WHEN m.smbios_uuid IS NOT NULL THEN o.smbios_uuid IS NOT DISTINCT FROM m.smbios_uuid
			ELSE o.talos_node_id IS NOT DISTINCT FROM m.talos_node_id AND o.smbios_uuid IS NULL END
		AND o.talos_cluster_id IS NOT DISTINCT FROM c.talos_cluster_id)`
	minorMatch = `(substring(o.running_version FROM '^v[0-9]+\.[0-9]+') IS NOT DISTINCT FROM rl.contract)`
)

// newerContradiction answers the first observation of machine after basis, of any purpose and by
// any process, that read the identity, the configuration digest or the running minor otherwise
// than plan binds (§3.2 and §3.3 comparison 3).
func newerContradiction(ctx context.Context, tx *sql.Tx, machine, plan string, basis int64) (sql.NullString, error) {
	var newer sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT o.id FROM observation o JOIN machine m ON m.id = o.machine
			JOIN cluster c ON c.id = m.cluster JOIN plan p ON p.id = $2 JOIN release rl ON rl.id = p.release
		WHERE o.machine = $1 AND o.basis > $3 AND (
			(o.unread->'identity' IS NULL AND NOT (`+identityMatch+`))
			OR (o.unread->'configuration' IS NULL AND o.configuration_digest IS DISTINCT FROM p.expected_digest)
			OR (o.unread->'runningVersion' IS NULL AND NOT `+minorMatch+`))
		ORDER BY o.basis LIMIT 1`, machine, plan, basis).Scan(&newer)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return newer, err
}

// machineBinding is the three values of a machine that a plan binds (§3.2 comparison 2): the head of
// its assignment, its Desired release and its baseline revision.
type machineBinding struct {
	head, desired sql.NullString
	baseline      sql.NullInt64
}

// planBinding is what a plan bound at creation: the machine's assignment revision, its Desired
// release (none for a handover) and its baseline revision (none without an Applied).
type planBinding struct {
	assignment string
	desired    sql.NullString
	baseline   sql.NullInt64
}

// comparison2 is §3.2 comparison 2's cause, or "" when it passes: the machine's assignment head,
// baseline revision and Desired release are the bound ones. The commitment judges it under the
// machine's lock and the position read (§9.3) judges it against its snapshot, so a plan the read
// shows is one this comparison admits, and a term added here reaches both.
func comparison2(m machineBinding, p planBinding) string {
	switch {
	case !m.head.Valid || m.head.String != p.assignment:
		return "the machine's assignment revision changed"
	case m.baseline != p.baseline:
		return "the machine's baseline revision changed"
	case m.desired != p.desired:
		return "the machine's Desired release changed"
	}
	return ""
}

// driftCause is the drift part of comparison 6's cause, or "" when it passes. open is the drift
// record open on the machine and bound the one the plan binds: a revert (§6.4) passes only while
// its own record is open, every other plan only while none is.
func driftCause(open, bound sql.NullInt64) string {
	switch {
	case open.Valid && open != bound:
		return "a drift record is open on the machine"
	case bound.Valid && !open.Valid:
		return "the drift record the plan binds is closed"
	}
	return ""
}

// scopeGate is §3.2 and §3.3 comparison 6's cause, or "" when the gate passes. open is the drift
// record open on the machine and bound the one the plan binds (driftCause).
func scopeGate(frozen bool, open, bound sql.NullInt64, scope string, recovery bool) string {
	if frozen {
		return "the machine scope is frozen"
	}
	if cause := driftCause(open, bound); cause != "" {
		return cause
	}
	switch {
	case scope != "normal" && scope != "released":
		return "the machine scope is " + scope
	case recovery && scope != "released":
		return "recovery mode is in effect and the scope is not released"
	}
	return ""
}

// recordCommitRefusal is a refused commitment's refusal entry (execution-recovery.md §4.1),
// recorded after the refused transaction rolled back. Unlike an adoption's, a commitment's refusal
// is not the plan's outcome: each refused attempt records one, unless the plan was committed since.
// A refusal on the evidence's digest applies the drift rules to that evidence in the same
// transaction.
func (a *API) recordCommitRefusal(ctx context.Context, machine, plan string, refused *commitRefused) error {
	return a.recordRefusalEntry(ctx, machine, plan, "commitment", refused.Comparison, refused.Cause, refused.Observation,
		refused.Holder, refused.NodeName, errAlreadyCommitted, false, refused.Drift)
}
