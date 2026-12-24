package api

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

// dispatchCandidate is an approved apply-config plan the executor loop may dispatch, its machine and
// cluster.
type dispatchCandidate struct {
	plan, machine, cluster string
}

// heldOperation is an apply-config operation this process owns and the loop may advance: its state,
// the owner generation it holds, whether an attempt was recorded for it, whether one of its
// attempts is not accounted for, and whether its latest classification is a retry this token may
// attempt (execution-recovery.md §3.3 comparison 8).
type heldOperation struct {
	id, machine, cluster, plan, state string
	gen                               int64
	sent, unaccounted, retry          bool
}

// takeoverKey prefixes the retry time of an operation whose takeover failed: it is kept until the
// operation is taken, refused or gone, also while expired, because it orders the takeovers.
const takeoverKey = "takeover "

// executorState is what the loop keeps between passes: the lapsed owners it has seen, by owner,
// with how often this process's own registration had lapsed by then, the retry times of what failed
// short of a refusal, and the plans a refusal ended. The database's times date the last read of the
// registrations, the earliest expiry among the owners that read left still to be waited out (zero:
// none), that read's time by the database and by this process, and the database time at which each
// takeover last failed.
type executorState struct {
	seen             map[string]sighting
	lapses           int64
	retry            map[string]time.Time
	ended            map[string]bool
	read, waitedFrom time.Time
	readAt           time.Time
	failed           map[string]time.Time
}

// startExecutor registers this process and starts its executor loop, which makes its first pass
// once the registration exists and runs until life ends; a process with no executor, or no
// controller identity, has neither. The registration renews until life has ended and the loop has
// returned, so that no other server takes over an operation whose send is still in flight
// (persistence-api.md §11 rule 10).
func (a *API) startExecutor() {
	if a.d.exe == nil || a.d.owner.ID == "" {
		return
	}
	renewing, stop := context.WithCancel(context.WithoutCancel(a.d.life))
	registered := a.startRegistration(renewing)
	a.registered = registered
	a.d.runs.Add(1)
	go func() {
		defer a.d.runs.Done()
		defer stop()
		select {
		case <-registered:
			a.executorLoop(a.d.life)
		case <-a.d.life.Done():
		}
		<-a.d.life.Done() // a loop ended by a superseded epoch leaves the process renewing
	}()
}

// wakeExecutor tells this process's executor loop a plan was approved; a wake already pending
// covers it.
func (a *API) wakeExecutor() {
	select {
	case a.d.dispatch <- struct{}{}:
	default:
	}
}

// wakeLoops is a plan approval's wake: the adoption loop takes an adopt plan, the executor loop an
// apply-config plan.
func (a *API) wakeLoops() {
	a.wakeAdopter()
	a.wakeExecutor()
}

// executorLoop dispatches each approved apply-config plan (execution-recovery.md §3) and carries
// the operations this process owns to their outcome, a pass at its start, after each approval's
// wake and every heartbeat. Each pass takes over the non-terminal operations whose owner is lapsed
// (§3.4). A superseded epoch ends it: such a process dispatches nothing until it is restarted.
func (a *API) executorLoop(ctx context.Context) {
	t := time.NewTicker(a.d.timers.Heartbeat)
	defer t.Stop()
	st := &executorState{retry: map[string]time.Time{}, ended: map[string]bool{}}
	for a.executorPass(ctx, st) {
		if a.o.onExecIdle != nil {
			a.o.onExecIdle()
		}
		select {
		case <-ctx.Done():
			return
		case <-a.d.dispatch:
		case <-t.C:
		}
	}
}

// executorPass runs one pass and answers false when the loop ends. Work that failed short of a
// refusal waits a lease before it is attempted again.
func (a *API) executorPass(ctx context.Context, st *executorState) bool {
	step := func(key string, err error) bool {
		var refused *commitRefused
		what := "dispatch of " + key
		if op, ok := strings.CutPrefix(key, takeoverKey); ok {
			what = "takeover of " + op
		}
		switch {
		case err == nil:
		case ctx.Err() != nil:
			return false
		case errors.Is(err, errNotController):
			a.o.logf("executor: the epoch is superseded; it dispatches nothing until restarted")
			return false
		case errors.Is(err, errAlreadyCommitted), errors.Is(err, errApplyNotStarted), errors.Is(err, errApplyOutsideWindow):
			a.o.logf("executor: %v", err)
		case errors.As(err, &refused):
			a.o.logf("%s: %v", what, err)
			// A plan whose approval, bindings or evidence a refusal showed is dead for this process
			// (§3.2: a refused record ends the attempts for that plan, and a new plan is the retry);
			// a held scope or a gate is retried.
			switch refused.Comparison {
			case "1", "2", "3":
				st.ended[key] = true
			default:
				st.retry[key] = time.Now().Add(a.d.timers.Lease)
			}
		default:
			a.o.logf("%s: %v; retried after %s", what, err, a.d.timers.Lease)
			st.retry[key] = time.Now().Add(a.d.timers.Lease)
		}
		return true
	}
	lapsed, err := a.lapsedOperations(ctx, st)
	if err != nil {
		return step("takeover", err)
	}
	if a.o.takeoversRead != nil {
		a.o.takeoversRead()
	}
	// A takeover that failed short of a refusal is retried after the lease. Its read of the
	// registrations may be what failed, so what was seen is discarded and the rest waits for a
	// fresh sight (§3.4). So that it cannot hold the others back, one that failed goes behind them,
	// the one that failed longest ago first, and is not tried while an owner is still waited out that
	// had lapsed when it failed. An owner lapsing later does not hold it, so the wait ends.
	slices.SortStableFunc(lapsed, func(x, y lapsedOperation) int {
		return st.retry[takeoverKey+x.id].Compare(st.retry[takeoverKey+y.id])
	})
	for _, op := range lapsed {
		key := takeoverKey + op.id
		if at, tried := st.retry[key]; tried &&
			(time.Now().Before(at) || !st.waitedFrom.IsZero() && !st.waitedFrom.After(st.failed[op.id])) {
			continue
		}
		err := a.takeOverLapsed(ctx, op)
		// By the database's clock, which the owners' expiries are on, and with no query: the database
		// may be what failed. It is late by at most the last read's wait for the database. Read here, so
		// that an owner lapsing while the failure is looked into and reported lapsed after it.
		returned := st.read.Add(time.Since(st.readAt))
		var refused *outcomeRefused
		switch {
		case err == nil, errors.As(err, &refused): // refused: its owner renewed, another process took it first, or it ended
			delete(st.retry, key)
			continue
		case a.gone(ctx, err, "operation", op.id): // deleted with its cluster (persistence-api.md §3.6): not reported or retried
			delete(st.retry, key)
		case !step(key, err):
			return false
		default:
			if st.failed == nil {
				st.failed = map[string]time.Time{}
			}
			st.failed[op.id] = returned
		}
		st.seen = nil
		break
	}
	held, err := a.heldOperations(ctx)
	if err != nil {
		return step("operations", err)
	}
	if a.o.candidatesRead != nil {
		a.o.candidatesRead()
	}
	for _, op := range held {
		// A dispatch that failed after its commitment stored its delay under the plan.
		if time.Now().Before(st.retry[op.id]) || time.Now().Before(st.retry[op.plan]) {
			continue
		}
		delete(st.retry, op.id)
		err := a.advance(ctx, op)
		if err != nil && a.gone(ctx, err, "operation", op.id) { // deleted with its cluster (persistence-api.md §3.6)
			continue
		}
		if !step(op.id, err) {
			return false
		}
	}
	cs, err := a.dispatchCandidates(ctx, "")
	if err != nil {
		return step("candidates", err)
	}
	for _, c := range cs {
		if st.ended[c.plan] || time.Now().Before(st.retry[c.plan]) {
			continue
		}
		delete(st.retry, c.plan)
		err := a.dispatchPlan(ctx, c)
		if err != nil && a.gone(ctx, err, "machine", c.machine) { // deleted with its cluster
			continue
		}
		if !step(c.plan, err) {
			return false
		}
	}
	for k, at := range st.retry { // what is no longer a candidate keeps no time
		if !time.Now().Before(at) && !strings.HasPrefix(k, takeoverKey) {
			delete(st.retry, k)
		}
	}
	return true
}

// currentEpoch answers the installation's epoch, or errNotController when it is not this
// process's.
func (a *API) currentEpoch(ctx context.Context) (string, error) {
	var current string
	if err := a.db.QueryRowContext(ctx, `SELECT epoch FROM installation_state`).Scan(&current); err != nil {
		return "", err
	}
	if current != a.d.owner.Epoch {
		return "", errNotController
	}
	return current, nil
}

// heldOperations are the operations this process owns that the loop advances: committed (its
// attempt not yet recorded), verifying and unresolved. A sending one is not: its response or a
// takeover moves it (§3.4). sent marks an operation with a recorded attempt. retry marks an
// unresolved operation whose latest classification is this token's safe-to-retry, its observation
// still within the plan's age, with no attempt, response, takeover or classification since: one
// that has aged out is observed and classified again.
func (a *API) heldOperations(ctx context.Context) ([]heldOperation, error) {
	current, err := a.currentEpoch(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := a.db.QueryContext(ctx, `SELECT o.id, o.machine, o.cluster, o.plan, o.state, o.owner_gen,
			EXISTS (SELECT FROM attempt WHERE operation = o.id),
			EXISTS (SELECT FROM attempt t WHERE t.operation = o.id
				AND NOT EXISTS (SELECT FROM attempt_accounting c WHERE c.attempt = t.id)),
			EXISTS (SELECT FROM operation_classification c JOIN observation ob ON ob.id = c.observation
					JOIN machine_event se ON se.machine = ob.machine AND se.revision = ob.basis
				WHERE c.operation = o.id AND c.outcome = 'safe-to-retry'
					AND c.owner = o.owner AND c.owner_gen = o.owner_gen AND c.owner_epoch = o.owner_epoch
					AND c.revision = (SELECT max(revision) FROM operation_classification WHERE operation = o.id)
					AND clock_timestamp() - se.at <= p.max_observation_age
					AND NOT EXISTS (SELECT FROM machine_event e WHERE e.machine = o.machine AND e.revision > c.revision
						AND e.kind IN ('attempt', 'response', 'ownership-transition', 'classification') AND e.entry->>'operation' = o.id))
		FROM operation o JOIN plan p ON p.id = o.plan WHERE o.kind = 'apply-config'
				AND o.state IN ('committed', 'verifying', 'unresolved')
				AND o.owner = $1 AND o.owner_epoch = $2 ORDER BY o.created_at, o.id`, a.d.owner.ID, current)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ops []heldOperation
	for rows.Next() {
		var op heldOperation
		if err := rows.Scan(&op.id, &op.machine, &op.cluster, &op.plan, &op.state, &op.gen, &op.sent, &op.unaccounted,
			&op.retry); err != nil {
			return nil, err
		}
		ops = append(ops, op)
	}
	return ops, rows.Err()
}

// dispatchCandidates are the apply-config plans the loop may commit now, read at the database's
// current time: approved in the current epoch and reading approved (so unexpired, its approving
// identity not revoked and its rule not ended), the apply of a person's approval started, the window of
// the start or of the rule, if it has one, open, the approval not revoked, the machine's scope open and no operation holding it or the cluster's rollout scope, and
// the hostname gate open (comparison 6a, by the rule the commitment reads, as a subquery), which the
// loop waits for rather than have refused: a plan behind a frozen scope, a held rollout scope or a
// closed gate writes no refusal entry per lease. The read takes no lock, so the commitment stays the
// authority: a gate that closes between this read and the commitment is refused there. A plan names
// the one candidate to read again
// immediately before its dispatch: an earlier dispatch in the pass, or a revocation, may have
// closed it since the list was read.
func (a *API) dispatchCandidates(ctx context.Context, plan string) ([]dispatchCandidate, error) {
	current, err := a.currentEpoch(ctx)
	if err != nil {
		return nil, err
	}
	denied, err := a.deniedHumans()
	if err != nil {
		return nil, err
	}
	rows, err := a.db.QueryContext(ctx, `SELECT p.id, p.machine, p.cluster
		`+planFrom+` JOIN machine m ON m.id = p.machine CROSS JOIN installation_state i
			CROSS JOIN (SELECT clock_timestamp() AS t) c
		WHERE p.kind = 'apply-config' AND `+planStateAt("c.t", "$3")+` = 'approved' AND a.epoch = i.epoch AND i.epoch = $1
			AND (a.rule IS NOT NULL OR st.approval IS NOT NULL) AND `+applyWindowStateSQL("c.t")+` IN ('none', 'open')
			AND NOT EXISTS (SELECT FROM approval_revocation x WHERE x.approval = a.id)
			AND m.scope_state IN ('normal', 'released') AND NOT m.frozen AND NOT (i.recovery_mode AND m.scope_state <> 'released')
			AND NOT EXISTS (SELECT FROM operation o WHERE o.kind = 'apply-config'
				AND o.state IN ('committed', 'sending', 'verifying', 'unresolved') AND (o.machine = p.machine OR o.cluster = p.cluster))
			AND NOT EXISTS (`+hostnameHolderQuery("p.machine", "p.release")+`)
			AND ($2 = '' OR p.id = $2)
		ORDER BY coalesce(st.at, a.at), p.id`, current, plan, denied)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var cs []dispatchCandidate
	for rows.Next() {
		var c dispatchCandidate
		if err := rows.Scan(&c.plan, &c.machine, &c.cluster); err != nil {
			return nil, err
		}
		cs = append(cs, c)
	}
	return cs, rows.Err()
}
