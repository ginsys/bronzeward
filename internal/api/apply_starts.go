package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
)

// errApplyNotStarted is a commitment not attempted because a person approved the plan and no warden
// has started its apply. It is no refusal of the plan: nothing is recorded, and the plan is a
// candidate once it is started.
var errApplyNotStarted = errors.New("the plan's apply has not been started")

func planApplyStart() effectRoute {
	return effectRoute{action: "plan.start-apply", input: func() input { return &applyStartInput{} }, effect: startApply}
}

// applyStartInput is T5j's request, {} (§9.2): the plan is the path's and the starter the caller.
type applyStartInput struct{}

func (*applyStartInput) check(*API) error { return nil }

// applyStartBody is §9.3's apply start.
type applyStartBody struct {
	Plan      string     `json:"plan"`
	Approval  string     `json:"approval"`
	StartedBy approvalBy `json:"startedBy"`
	Epoch     string     `json:"epoch"`
	At        time.Time  `json:"at"`
}

// startApply is T5j (persistence-api.md §5): the plan's machine FOR UPDATE, its scope not
// pre-restore unaccounted; the starter's principal FOR SHARE, not revoked (rule 2); the plan's state
// FOR UPDATE, reading approved by a person's approval of the current epoch, not yet started, and
// unexpired once the act-order lock is held (rule 4). The start is one apply-start entry on the
// machine's timeline and one row naming the approval; the plan stays approved. A standing rule's
// approval starts its plan itself, and an adopt plan sends nothing, so neither takes a start.
func startApply(ctx context.Context, a *API, tx *sql.Tx, q *request) (result, error) {
	plan := q.r.PathValue("id")
	if id.MustHave(plan, id.Plan) != nil {
		return result{}, refuse(http.StatusNotFound, "not-found", "no such plan")
	}
	b := applyStartBody{Plan: plan, StartedBy: approvalBy{Principal: q.principal.ID, Role: string(q.role)}, Epoch: q.epoch}
	// A plan row is immutable, so its machine and kind are read before the machine's lock.
	var machine, kind, scope string
	err := tx.QueryRowContext(ctx, `SELECT machine, kind FROM plan WHERE id = $1`, plan).Scan(&machine, &kind)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return result{}, refuse(http.StatusNotFound, "not-found", "no such plan").with("plan", plan)
	case err != nil:
		return result{}, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT scope_state FROM machine WHERE id = $1 FOR UPDATE`, machine).Scan(&scope); err != nil {
		return result{}, err
	}
	if scope == "pre-restore-unaccounted" {
		return result{}, refuse(http.StatusConflict, "recovery-mode-active",
			"the machine's scope is still pre-restore unaccounted").with("machine", machine).with("scope", scope)
	}
	if err := holdActor(ctx, tx, q); err != nil {
		return result{}, err
	}
	denied, err := a.deniedHumans()
	if err != nil {
		return result{}, err
	}
	var state string
	var approval, epoch sql.NullString
	var byRule, started bool
	if err := tx.QueryRowContext(ctx, `SELECT `+planStateAt("c.t", "$2")+`, a.id, a.epoch, a.rule IS NOT NULL,
			st.approval IS NOT NULL
		`+planFrom+` CROSS JOIN (SELECT clock_timestamp() AS t) c
		WHERE p.id = $1 FOR UPDATE OF s`, plan, denied).Scan(&state, &approval, &epoch, &byRule, &started); err != nil {
		return result{}, err
	}
	conflict := func(state, detail string) (result, error) {
		return result{}, refuse(http.StatusConflict, "conflict", detail).with("plan", plan).with("state", state)
	}
	switch {
	case kind != "apply-config":
		return conflict(state, "an adoption sends nothing to its machine and needs no start")
	case state != "approved":
		return conflict(state, "the plan is not approved")
	case epoch.String != q.epoch:
		return conflict(state, "the approval is of an earlier epoch: approve the plan again")
	case byRule:
		return conflict(state, "a standing rule approved the plan, which starts it")
	case started:
		return conflict(state, "the plan's apply is already started")
	}
	b.Approval = approval.String
	// PA §5 rule 4: the start's time, and the expiry it is judged against, follow every lock wait,
	// the act-order lock's included.
	write := func(ctx context.Context, tx *sql.Tx) error {
		var expired bool
		if err := tx.QueryRowContext(ctx, `SELECT c.t, p.expires_at <= c.t FROM plan p, (SELECT clock_timestamp() AS t) c
			WHERE p.id = $1`, plan).Scan(&b.At, &expired); err != nil {
			return err
		}
		if expired {
			return refuse(http.StatusConflict, "conflict", "the plan has expired").with("plan", plan).with("state", "expired")
		}
		var rev int64
		if err := tx.QueryRowContext(ctx, `UPDATE machine SET revision_counter = revision_counter + 1 WHERE id = $1
			RETURNING revision_counter`, machine).Scan(&rev); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO machine_event (machine, revision, epoch, kind, entry, at)
			VALUES ($1, $2, $3, 'apply-start', jsonb_build_object('plan', $4::text, 'approval', $5::text, 'principal', $6::text,
				'role', $7::text), $8)`,
			machine, rev, q.epoch, plan, b.Approval, b.StartedBy.Principal, b.StartedBy.Role, b.At); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO apply_start (approval, plan, machine, started_by, role, act, epoch, at, revision)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			b.Approval, plan, machine, b.StartedBy.Principal, b.StartedBy.Role, q.actID, q.epoch, b.At, rev)
		return err
	}
	return result{status: http.StatusCreated, body: &b, subjects: []string{b.Approval, plan, machine}, atActOrder: write,
		afterCommit: a.wakeLoops}, nil
}
