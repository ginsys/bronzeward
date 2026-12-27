package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// Leaving recovery mode (execution-recovery.md §7.6; persistence-api.md §9.2, §12.2): an
// admin's act, refused until every machine scope is released in the current epoch. Its
// transaction takes the installation state FOR UPDATE before it checks the scopes (T11), so it waits
// for an inventory request, which holds that row FOR SHARE, and then sees the machine that request
// inserted; then every machine FOR NO KEY UPDATE in id order and the leaving identity's principal FOR SHARE,
// not revoked. The writes follow the act-order lock (§5 rule 4).

// exitPattern is the exit's route, under prefix.
const exitPattern = "/recovery/exits"

func exitRoute() effectRoute {
	return effectRoute{action: "recovery.exit", input: func() input { return &exitRequest{} }, effect: leaveRecovery}
}

// exitRequest carries the facts the leaving identity records with the exit.
type exitRequest struct {
	Facts map[string]string `json:"facts"`
}

func (in *exitRequest) check(*API) error { return checkFacts(in.Facts) }

// exitBody is an exit's answer: the epoch it ends recovery mode in and the scopes it returned to
// normal, in identifier order.
type exitBody struct {
	Epoch    string    `json:"epoch"`
	ExitedBy string    `json:"exitedBy"`
	Role     string    `json:"role"`
	Act      string    `json:"act"`
	At       time.Time `json:"at"`
	Scopes   []string  `json:"scopes"`
}

// leaveRecovery ends recovery mode once every scope is released, and returns each released scope to
// normal with its scope state entry (ruling X1): a release authorizes within its epoch, and the next
// entry starts every scope from normal again.
func leaveRecovery(ctx context.Context, a *API, tx *sql.Tx, q *request) (result, error) {
	if !q.recovery {
		return result{}, refuse(http.StatusConflict, "conflict", "recovery mode is not in effect")
	}
	if q.epoch != a.d.owner.Epoch { // an entry committed after this controller's: it leaves nothing in the new epoch
		return result{}, errNotController
	}
	scopes, open, state, err := lockScopes(ctx, tx)
	if err != nil {
		return result{}, err
	}
	if err := holdActor(ctx, tx, q); err != nil {
		return result{}, err
	}
	if open != "" {
		return result{}, refuse(http.StatusConflict, "conflict", "the scope is "+state+"; recovery mode is left only once every scope "+
			"is released").with("machine", open).with("scope", state)
	}
	facts := map[string]any{}
	for k, v := range q.input.(*exitRequest).Facts {
		facts[k] = v
	}
	b := &exitBody{Epoch: q.epoch, ExitedBy: q.principal.ID, Role: string(q.role), Act: q.actID, Scopes: scopes}
	write := func(ctx context.Context, tx *sql.Tx) error {
		if err := a.writeExit(ctx, tx, b, facts, false); err != nil {
			return err
		}
		q.recovery = false // the answer's headers state the mode it leaves
		return nil
	}
	return result{status: http.StatusCreated, location: prefix + "/recovery", body: b, subjects: []string{q.epoch},
		atActOrder: write}, nil
}

// lockScopes reads every machine FOR NO KEY UPDATE in id order (§5 rule 4): their identifiers, and the
// first whose scope is not released with its state, both empty where every one is.
func lockScopes(ctx context.Context, tx *sql.Tx) (scopes []string, open, state string, err error) {
	scopes = []string{}
	err = each(ctx, tx, `SELECT id, scope_state FROM machine ORDER BY id FOR NO KEY UPDATE`, func(r *sql.Rows) error {
		var m, s string
		if err := r.Scan(&m, &s); err != nil {
			return err
		}
		if s != "released" && open == "" {
			open, state = m, s
		}
		scopes = append(scopes, m)
		return nil
	})
	return scopes, open, state, err
}

// writeExit ends recovery mode as the exit b records: each of b's scopes returns to normal with its
// scope state entry. automatic marks the entries and the facts as the server's (§7.7), by a member no
// request can set, since a request's facts hold text only. The caller holds the locks and the act order.
func (a *API) writeExit(ctx context.Context, tx *sql.Tx, b *exitBody, facts map[string]any, automatic bool) error {
	if automatic {
		facts["automatic"] = true
	}
	doc, err := json.Marshal(facts)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE installation_state SET recovery_mode = false`); err != nil {
		return err
	}
	for _, m := range b.Scopes {
		if _, err := tx.ExecContext(ctx, `UPDATE machine SET scope_state = 'normal' WHERE id = $1`, m); err != nil {
			return err
		}
		entry := map[string]any{"from": "released", "to": "normal", "cause": "exit", "exitedBy": b.ExitedBy, "role": b.Role,
			"act": b.Act}
		if automatic {
			entry["automatic"] = true
		}
		if _, _, err := a.appendEntry(ctx, tx, operationLock{machine: m, current: b.Epoch}, "scope-state", entry); err != nil {
			return err
		}
	}
	return tx.QueryRowContext(ctx, `INSERT INTO recovery_exit (epoch, exited_by, role, act, facts, at)
		VALUES ($1, $2, 'admin', $3, $4::jsonb, clock_timestamp()) RETURNING at`, b.Epoch, b.ExitedBy, b.Act,
		string(doc)).Scan(&b.At)
}

// recoveryBody is GET /recovery (persistence-api.md §9.2; ruling X2): the current epoch, whether
// recovery mode is in effect, the entry that minted the epoch (null for the installation's), the exit
// that ended its recovery mode (null before one), and every machine's scope state in identifier
// order. Each scope's recovery timeline is its machine's timeline (§9.2), its scope-state entries.
type recoveryBody struct {
	Epoch        string            `json:"epoch"`
	RecoveryMode bool              `json:"recoveryMode"`
	Entry        *recoveryEntryRef `json:"entry"`
	Exit         *recoveryExitRef  `json:"exit"`
	Scopes       []recoveryScope   `json:"scopes"`
	// Automatic is the server's part in the exit, absent outside recovery mode.
	Automatic *recoveryAutomatic `json:"automatic,omitempty"`
}

type recoveryEntryRef struct {
	EnteredBy string           `json:"enteredBy"`
	EnteredAt time.Time        `json:"enteredAt"`
	StoppedAt time.Time        `json:"stoppedAt"`
	Reason    string           `json:"reason"`
	Restored  []restoredBackup `json:"restored"`
}

type recoveryExitRef struct {
	ExitedBy string    `json:"exitedBy"`
	Act      string    `json:"act"`
	At       time.Time `json:"at"`
	// Automatic: the server ended recovery mode, on that person's entry (§7.7).
	Automatic bool `json:"automatic,omitempty"`
}

type recoveryScope struct {
	Machine string `json:"machine"`
	State   string `json:"state"`
	// Automatic is the server's part in this scope, absent once it is released and outside recovery mode.
	Automatic *recoveryAutomatic `json:"automatic,omitempty"`
}

// recoveryAutomatic is where the server's release of a scope stands (execution-recovery.md §7.7).
type recoveryAutomatic struct {
	Status string     `json:"status"` // waiting (the server goes on by itself), by-hand or unknown
	Reason string     `json:"reason"`
	Until  *time.Time `json:"until,omitempty"` // the earliest it can go on, where it waits for a time
}

func getRecovery(a *API, w http.ResponseWriter, q *request) {
	// One snapshot: a release between two statements would show one scope's state with another's evidence.
	readInOn(readSnapshot, a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
		if q.r.URL.RawQuery != "" {
			return "", nil, refuse(http.StatusBadRequest, "invalid-request", "the recovery read takes no query")
		}
		b := recoveryBody{Epoch: q.epoch, RecoveryMode: q.recovery, Scopes: []recoveryScope{}}
		var by, reason sql.NullString
		var stopped sql.NullTime
		var at time.Time
		if err := tx.QueryRowContext(ctx, `SELECT entered_by, entered_at, stopped_at, reason FROM recovery_epoch WHERE epoch = $1`,
			q.epoch).Scan(&by, &at, &stopped, &reason); err != nil {
			return "", nil, err
		}
		if by.Valid {
			b.Entry = &recoveryEntryRef{EnteredBy: by.String, EnteredAt: at, StoppedAt: stopped.Time, Reason: reason.String,
				Restored: []restoredBackup{}}
			if err := each(ctx, tx, `SELECT family, backup, taken_at FROM recovery_restore WHERE epoch = $1 ORDER BY family`,
				func(r *sql.Rows) error {
					var rb restoredBackup
					err := r.Scan(&rb.Family, &rb.Backup, &rb.TakenAt)
					b.Entry.Restored = append(b.Entry.Restored, rb)
					return err
				}, q.epoch); err != nil {
				return "", nil, err
			}
		}
		var x recoveryExitRef
		switch err := tx.QueryRowContext(ctx, `SELECT exited_by, act, at, coalesce(facts->'automatic' = 'true'::jsonb, false)
			FROM recovery_exit WHERE epoch = $1`, q.epoch).Scan(&x.ExitedBy, &x.Act, &x.At, &x.Automatic); {
		case err == nil:
			b.Exit = &x
		case !errors.Is(err, sql.ErrNoRows):
			return "", nil, err
		}
		err := each(ctx, tx, `SELECT id, scope_state FROM machine ORDER BY id`, func(r *sql.Rows) error {
			var s recoveryScope
			err := r.Scan(&s.Machine, &s.State)
			b.Scopes = append(b.Scopes, s)
			return err
		})
		if err == nil && b.RecoveryMode && b.Entry != nil {
			err = a.viewRecovery(ctx, tx, &b)
		}
		return "", b, err
	})
}

// each runs fn on every row query returns.
func each(ctx context.Context, tx *sql.Tx, query string, fn func(*sql.Rows) error, args ...any) error {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	for rows.Next() {
		if err := fn(rows); err != nil {
			_ = rows.Close()
			return err
		}
	}
	return errors.Join(rows.Err(), rows.Close())
}

// normalStartRefusal is the refusal, by a recovery start after its entry, of the acts it does not
// serve (execution-recovery.md §7.2; persistence-api.md §12.2; ruling X3): a normal restart serves them.
func normalStartRefusal() *refusal {
	return refuse(http.StatusConflict, "recovery-mode-active",
		"this process started with the recovery-start flag; restart it without the flag for this act")
}
