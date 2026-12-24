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

// errApplyOutsideWindow is a commitment not attempted because the plan's apply was started with a
// window, and the commitment's time is before it opens or after it closed. Nothing is recorded.
var errApplyOutsideWindow = errors.New("the plan's apply window is not open")

func planApplyStart() effectRoute {
	return effectRoute{action: "plan.start-apply", input: func() input { return &applyStartInput{} }, effect: startApply}
}

// applyStartInput is T5j's request (§9.2): the plan is the path's and the starter the caller. It is {}
// to apply now, or carries a window, which the controller sends the plan inside of.
type applyStartInput struct {
	Window *applyWindowInput `json:"window"`
}

// applyWindowInput is a start's window: both ends, as instants.
type applyWindowInput struct {
	From  *time.Time `json:"from"`
	Until *time.Time `json:"until"`
}

// check holds the window to what the request alone shows: both ends, the end after the start. What
// depends on the clock and on the plan is judged under the locks, in startApply.
func (in *applyStartInput) check(*API) error {
	w := in.Window
	switch {
	case w == nil:
		return nil
	case w.From == nil || w.Until == nil:
		return errors.New("a window needs both from and until")
	}
	// The database keeps microseconds: cut the ends to them here, so what is judged, stored and read
	// back is the same instant, and two ends within one microsecond are refused as one.
	*w.From = w.From.Truncate(time.Microsecond)
	*w.Until = w.Until.Truncate(time.Microsecond)
	switch {
	case !w.Until.After(*w.From):
		return errors.New("a window must end after it starts")
	}
	return nil
}

// applyWindow is a start's window as it is answered.
type applyWindow struct {
	From  time.Time `json:"from"`
	Until time.Time `json:"until"`
}

// applyStartBody is §9.3's apply start; Window is null for a start that means now.
type applyStartBody struct {
	Plan      string       `json:"plan"`
	Approval  string       `json:"approval"`
	StartedBy approvalBy   `json:"startedBy"`
	Epoch     string       `json:"epoch"`
	At        time.Time    `json:"at"`
	Window    *applyWindow `json:"window"`
}

// startApply is T5j (persistence-api.md §5): the plan's machine FOR NO KEY UPDATE, its scope not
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
	if err := tx.QueryRowContext(ctx, `SELECT scope_state FROM machine WHERE id = $1 FOR NO KEY UPDATE`, machine).Scan(&scope); err != nil {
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
	// the act-order lock's included. So does the window: it must end in the future and by the plan's
	// expiry, and the plan has no expiry of its own for it.
	var from, until sql.NullString
	write := func(ctx context.Context, tx *sql.Tx) error {
		var expired bool
		var expires time.Time
		if err := tx.QueryRowContext(ctx, `SELECT c.t, p.expires_at <= c.t, p.expires_at FROM plan p, (SELECT clock_timestamp() AS t) c
			WHERE p.id = $1`, plan).Scan(&b.At, &expired, &expires); err != nil {
			return err
		}
		if expired {
			return refuse(http.StatusConflict, "conflict", "the plan has expired").with("plan", plan).with("state", "expired")
		}
		if w := q.input.(*applyStartInput).Window; w != nil {
			switch {
			case !w.Until.After(b.At):
				return refuse(http.StatusConflict, "conflict", "the window ends in the past").with("plan", plan).with("state", state)
			case w.Until.After(expires):
				return refuse(http.StatusConflict, "conflict", "the window ends after the plan expires").with("plan", plan).
					with("state", state).with("expiresAt", expires.UTC())
			}
			b.Window = &applyWindow{From: w.From.UTC(), Until: w.Until.UTC()}
			from = sql.NullString{String: b.Window.From.Format(time.RFC3339Nano), Valid: true}
			until = sql.NullString{String: b.Window.Until.Format(time.RFC3339Nano), Valid: true}
		}
		var rev int64
		if err := tx.QueryRowContext(ctx, `UPDATE machine SET revision_counter = revision_counter + 1 WHERE id = $1
			RETURNING revision_counter`, machine).Scan(&rev); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO machine_event (machine, revision, epoch, kind, entry, at)
			VALUES ($1, $2, $3, 'apply-start', jsonb_build_object('plan', $4::text, 'approval', $5::text, 'principal', $6::text,
				'role', $7::text) || CASE WHEN $9::text IS NULL THEN '{}'::jsonb
				ELSE jsonb_build_object('from', $9::text, 'until', $10::text) END, $8)`,
			machine, rev, q.epoch, plan, b.Approval, b.StartedBy.Principal, b.StartedBy.Role, b.At, from, until); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO apply_start (approval, plan, machine, started_by, role, act, epoch, at, revision,
				window_from, window_until)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10::timestamptz, $11::timestamptz)`,
			b.Approval, plan, machine, b.StartedBy.Principal, b.StartedBy.Role, q.actID, q.epoch, b.At, rev, from, until)
		return err
	}
	return result{status: http.StatusCreated, body: &b, subjects: []string{b.Approval, plan, machine}, atActOrder: write,
		afterCommit: a.wakeLoops}, nil
}
