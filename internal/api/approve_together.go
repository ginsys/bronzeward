package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/id"
)

func planApprovalsTogether() effectRoute {
	return effectRoute{action: "plan.approve-many", input: func() input { return &approveTogetherInput{} }, effect: approvePlansTogether, replayGuard: guardTogetherReplay}
}

// maxApprovedTogether is the most plans one act approves. The act holds the act-order lock while it writes
// each approval, so the bound is what keeps one press from holding every other writer for long.
const maxApprovedTogether = 200

// approveTogetherInput is T5k's request (§9.2): the plans the person was shown. A plan row is immutable, so its
// identifier is its content; the epoch the person saw is the request's Bronzeward-Expected-Epoch.
type approveTogetherInput struct {
	Plans []string `json:"plans"`
}

func (in *approveTogetherInput) check(*API) error {
	if len(in.Plans) == 0 || len(in.Plans) > maxApprovedTogether {
		return fmt.Errorf("plans must name 1 to %d plans", maxApprovedTogether)
	}
	seen := make(map[string]bool, len(in.Plans))
	for _, p := range in.Plans {
		switch {
		case id.MustHave(p, id.Plan) != nil:
			return errors.New("plans must hold plan identifiers")
		case seen[p]:
			return errors.New("plans must not name a plan twice")
		}
		seen[p] = true
	}
	return nil
}

// approvedTogetherBody is §9.3's answer: the act and its time, and one approval per plan, in plan identifier
// order. Every approval has the act's time.
type approvedTogetherBody struct {
	Act       string         `json:"act"`
	At        time.Time      `json:"at"`
	Approvals []approvalBody `json:"approvals"`
}

// refusedPlan is one plan an act could not approve. The cluster and the machine are named only where the person
// may read the cluster (§10.6 "Other clusters' names"); the state, for a plan that cannot be approved in the one it
// reads as.
type refusedPlan struct {
	Plan    string `json:"plan"`
	Cluster string `json:"cluster,omitempty"`
	Machine string `json:"machine,omitempty"`
	Reason  string `json:"reason"`
	State   string `json:"state,omitempty"`
}

// approvePlansTogether is T5k (persistence-api.md §5): T5a for a set of plans in one transaction and one act. The
// machines of the plans FOR NO KEY UPDATE in identifier order, each scope not pre-restore unaccounted; the principals of
// the approver and of each current approval's authority FOR SHARE in identifier order, the approver not revoked;
// the plans' states FOR UPDATE in plan identifier order, each proposed or approved by an earlier epoch; the
// act-order lock last, and then every expiry judged against one clock reading (rule 4). The person holds `warden`
// on the cluster of each plan, installation-wide or by a grant. Where any plan cannot be approved the act approves
// none, and the refusal names each one.
func approvePlansTogether(ctx context.Context, a *API, tx *sql.Tx, q *request) (result, error) {
	plans := slices.Clone(q.input.(*approveTogetherInput).Plans)
	slices.Sort(plans)

	// Plan rows are immutable, so their machines are read before the machines' locks.
	rows := make(map[string]planRow, len(plans))
	rs, err := tx.QueryContext(ctx, `SELECT id, cluster, machine, `+unseenOverwrite+` FROM plan p WHERE id = ANY($1)`, plans)
	if err != nil {
		return result{}, err
	}
	for rs.Next() {
		var p string
		var r planRow
		if err := rs.Scan(&p, &r.cluster, &r.machine, &r.unseen); err != nil {
			_ = rs.Close()
			return result{}, err
		}
		rows[p] = r
	}
	if err := errors.Join(rs.Err(), rs.Close()); err != nil {
		return result{}, err
	}
	var machines []string
	for _, r := range rows {
		machines = append(machines, r.machine)
	}
	slices.Sort(machines)
	machines = slices.Compact(machines)

	// PA §5 rule 5: the machines by identifier. Every writer of one of these plans' states holds its machine first,
	// and a writer of one machine waits for no other while it holds it, so no act waits in a cycle.
	scope := make(map[string]string, len(machines))
	if len(machines) > 0 {
		ms, err := tx.QueryContext(ctx, `SELECT id, scope_state FROM machine WHERE id = ANY($1) ORDER BY id FOR NO KEY UPDATE`, machines)
		if err != nil {
			return result{}, err
		}
		for ms.Next() {
			var m, s string
			if err := ms.Scan(&m, &s); err != nil {
				_ = ms.Close()
				return result{}, err
			}
			scope[m] = s
		}
		if err := errors.Join(ms.Err(), ms.Close()); err != nil {
			return result{}, err
		}
	}

	// The principal each plan's current approval depends on, if any, is held with the approver's, so a revocation of
	// it either commits before the projection below reads it or waits for this act.
	held := make(map[string]sql.NullString, len(rows))
	principals := []string{q.principal.ID}
	if len(rows) > 0 {
		hs, err := tx.QueryContext(ctx, `SELECT s.plan, a.authority FROM plan_state s LEFT JOIN approval a ON a.id = s.approval
			WHERE s.plan = ANY($1)`, plans)
		if err != nil {
			return result{}, err
		}
		for hs.Next() {
			var p string
			var authority sql.NullString
			if err := hs.Scan(&p, &authority); err != nil {
				_ = hs.Close()
				return result{}, err
			}
			held[p] = authority
			if authority.Valid {
				principals = append(principals, authority.String)
			}
		}
		if err := errors.Join(hs.Err(), hs.Close()); err != nil {
			return result{}, err
		}
	}
	slices.Sort(principals)
	for _, p := range slices.Compact(principals) {
		var revoked bool
		if err := tx.QueryRowContext(ctx, `SELECT revoked FROM principal WHERE id = $1 FOR SHARE`, p).Scan(&revoked); err != nil {
			return result{}, err
		}
		if revoked && p == q.principal.ID {
			return result{}, refuse(http.StatusForbidden, "identity-revoked", "")
		}
	}
	if err := reread(ctx, tx, q); err != nil {
		return result{}, err
	}

	// Each plan is judged on its own cluster, in plan identifier order. What the person may not act on is
	// refused as forbidden and read no further, so a refusal tells nothing of a cluster's plans.
	reads, installation := readableBy(q), slices.Contains(q.principal.RolesOn(""), auth.Warden)
	var refused []refusedPlan
	var forbidden, missing bool
	var open []string // the plans whose state is read below
	for _, p := range plans {
		r, found := rows[p]
		switch f, kind := judgeTogether(q, p, r, found, reads, installation); {
		case kind == togetherMissing:
			refused, missing = append(refused, f), true
		case kind == togetherForbidden:
			refused, forbidden = append(refused, f), true
		case scope[r.machine] == "pre-restore-unaccounted":
			refused = append(refused, refusedPlan{Plan: p, Cluster: r.cluster, Machine: r.machine, Reason: "recovery-mode-active"})
		default:
			open = append(open, p)
		}
	}

	// The state as selectPlan reads it, so a refusal names the state a read names; the expiry is judged again after
	// the act-order wait. An approval of an earlier epoch is void (execution-recovery.md §2).
	denied, err := a.deniedHumans()
	if err != nil {
		return result{}, err
	}
	if len(open) > 0 {
		ss, err := tx.QueryContext(ctx, `SELECT p.id, `+planStateAt("c.t", "$3")+`, a.epoch IS NOT NULL AND a.epoch <> $2, a.authority
			`+planFrom+` CROSS JOIN (SELECT clock_timestamp() AS t) c
			WHERE p.id = ANY($1) ORDER BY p.id FOR UPDATE OF s`, open, q.epoch, denied)
		if err != nil {
			return result{}, err
		}
		for ss.Next() {
			var p, state string
			var earlier bool
			var authority sql.NullString
			if err := ss.Scan(&p, &state, &earlier, &authority); err != nil {
				_ = ss.Close()
				return result{}, err
			}
			if authority != held[p] {
				_ = ss.Close()
				return result{}, errors.New("approve: a plan's approval changed under its machine's lock")
			}
			if state != "proposed" && (state != "approved" || !earlier) {
				r := rows[p]
				refused = append(refused, refusedPlan{Plan: p, Cluster: r.cluster, Machine: r.machine, Reason: "conflict", State: state})
			}
		}
		if err := errors.Join(ss.Err(), ss.Close()); err != nil {
			return result{}, err
		}
	}
	if len(refused) > 0 {
		return result{}, refuseTogether(refused, len(plans), forbidden, missing)
	}

	b := approvedTogetherBody{Act: q.actID, Approvals: make([]approvalBody, 0, len(plans))}
	marks := make([][]byte, len(plans))
	subjects := make([]string, 0, 3*len(plans))
	seen := map[string]bool{}
	for i, p := range plans {
		r := rows[p]
		ap := approvalBody{ID: id.New(id.Approval), Plan: p, Approver: &approvalBy{Principal: q.principal.ID, Role: string(auth.Warden)},
			Epoch: q.epoch, UnseenOverwrite: r.unseen}
		if ap.SelfApproval.Reasons, err = selfApprovalReasons(ctx, tx, p, q.principal.ID); err != nil {
			return result{}, err
		}
		ap.SelfApproval.Marked = len(ap.SelfApproval.Reasons) > 0
		if marks[i], err = json.Marshal(ap.SelfApproval); err != nil {
			return result{}, err
		}
		b.Approvals = append(b.Approvals, ap)
		subjects = append(subjects, ap.ID, p)
		if !seen[r.machine] {
			seen[r.machine] = true
			subjects = append(subjects, r.machine)
		}
	}

	// PA §5 rule 4: the act's time, and every expiry it is judged against, follow every lock wait, the act-order
	// lock's included.
	write := func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&b.At); err != nil {
			return err
		}
		ls, err := tx.QueryContext(ctx, `SELECT id FROM plan WHERE id = ANY($1) AND expires_at <= $2 ORDER BY id`, plans, b.At)
		if err != nil {
			return err
		}
		var lapsed []refusedPlan
		for ls.Next() {
			var p string
			if err := ls.Scan(&p); err != nil {
				_ = ls.Close()
				return err
			}
			lapsed = append(lapsed, refusedPlan{Plan: p, Cluster: rows[p].cluster, Machine: rows[p].machine, Reason: "conflict", State: "expired"})
		}
		if err := errors.Join(ls.Err(), ls.Close()); err != nil {
			return err
		}
		if len(lapsed) > 0 {
			return refuseTogether(lapsed, len(plans), false, false)
		}
		for i, ap := range b.Approvals {
			machine := rows[ap.Plan].machine
			var rev int64
			if err := tx.QueryRowContext(ctx, `UPDATE machine SET revision_counter = revision_counter + 1 WHERE id = $1
				RETURNING revision_counter`, machine).Scan(&rev); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO machine_event (machine, revision, epoch, kind, entry, at)
				VALUES ($1, $2, $3, 'approval', jsonb_build_object('plan', $4::text, 'approval', $5::text, 'principal', $6::text,
					'role', $7::text, 'selfApproval', $8::jsonb, 'unseenOverwrite', $10::boolean), $9)`,
				machine, rev, q.epoch, ap.Plan, ap.ID, ap.Approver.Principal, ap.Approver.Role, marks[i], b.At, ap.UnseenOverwrite); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO approval (id, plan, machine, approver, role, epoch, self_approval, act, at, revision)
				VALUES ($1, $2, $3, $4, $5, $6, string_to_array($7, ','), $8, $9, $10)`,
				ap.ID, ap.Plan, machine, ap.Approver.Principal, ap.Approver.Role, q.epoch, strings.Join(ap.SelfApproval.Reasons, ","),
				q.actID, b.At, rev); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE plan_state SET state = 'approved', approval = $2, revision = revision + 1,
				updated_at = $3 WHERE plan = $1`, ap.Plan, ap.ID, b.At); err != nil {
				return err
			}
		}
		return nil
	}
	return result{status: http.StatusCreated, body: &b, subjects: subjects, actAt: &b.At, atActOrder: write, afterCommit: a.wakeLoops}, nil
}

// refuseTogether is the refusal of an act that approves none: the most specific status, forbidden over not found
// over conflict, and every plan that cannot be approved, with its reason.
// planRow is what T5k reads of a plan before any lock: the row is immutable.
type planRow struct {
	cluster, machine string
	unseen           bool
}

// The part of T5k's judgement that depends on the person alone, plan by plan.
const (
	togetherOK = iota
	togetherForbidden
	togetherMissing
)

// judgeTogether is the person's role on one plan's cluster. What the person may not act on is refused as forbidden and
// read no further, so a refusal tells nothing of a cluster's plans; a plan that does not exist reads as forbidden
// unless the person holds `warden` installation-wide.
func judgeTogether(q *request, p string, r planRow, found bool, reads readable, installation bool) (refusedPlan, int) {
	switch {
	case !found && installation:
		return refusedPlan{Plan: p, Reason: "not-found"}, togetherMissing
	case !found || !slices.Contains(q.principal.RolesOn(r.cluster), auth.Warden):
		f := refusedPlan{Plan: p, Reason: "forbidden"}
		if found && reads.reads(r.cluster) {
			f.Cluster, f.Machine = r.cluster, r.machine
		}
		return f, togetherForbidden
	}
	return refusedPlan{}, togetherOK
}

// guardTogetherReplay refuses a replay by a person who has lost `warden` on the cluster of a plan the stored answer
// approved (§10.6): the check before the idempotency lookup admits a role on any cluster, and the per-plan one
// belongs to the transaction, which a replay does not run. Only a forbidden plan refuses here. A plan that no longer
// exists (its cluster was deleted) is not found for a person with the role installation-wide, and the stored answer
// stands for them.
func guardTogetherReplay(ctx context.Context, db rowsQuerier, q *request) error {
	plans := q.input.(*approveTogetherInput).Plans
	rows := make(map[string]planRow, len(plans))
	rs, err := db.QueryContext(ctx, `SELECT id, cluster, machine, false FROM plan WHERE id = ANY($1)`, plans)
	if err != nil {
		return err
	}
	for rs.Next() {
		var p string
		var r planRow
		if err := rs.Scan(&p, &r.cluster, &r.machine, &r.unseen); err != nil {
			_ = rs.Close()
			return err
		}
		rows[p] = r
	}
	if err := errors.Join(rs.Err(), rs.Close()); err != nil {
		return err
	}
	reads, installation := readableBy(q), slices.Contains(q.principal.RolesOn(""), auth.Warden)
	var refused []refusedPlan
	for _, p := range slices.Sorted(slices.Values(plans)) {
		r, found := rows[p]
		if f, kind := judgeTogether(q, p, r, found, reads, installation); kind == togetherForbidden {
			refused = append(refused, f)
		}
	}
	if len(refused) > 0 {
		// The request was answered before: say nothing of what that answer approved.
		return refuse(http.StatusForbidden, "forbidden",
			fmt.Sprintf("%d of %d plans are of clusters where you no longer hold warden", len(refused), len(plans))).with("plans", refused)
	}
	return nil
}

func refuseTogether(refused []refusedPlan, of int, forbidden, missing bool) *refusal {
	detail := fmt.Sprintf("%d of %d plans cannot be approved; none was approved", len(refused), of)
	status, code := http.StatusConflict, "conflict"
	switch {
	case forbidden:
		status, code = http.StatusForbidden, "forbidden"
	case missing:
		status, code = http.StatusNotFound, "not-found"
	}
	return refuse(status, code, detail).with("plans", refused)
}
