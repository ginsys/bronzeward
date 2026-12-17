package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/id"
)

// Hiding a stored copy (persistence-api.md §3.2.1, choice §17.67). A hidden base is an import base
// revision with a hide record; reads ask it when they answer.

func copyHide() effectRoute {
	return effectRoute{action: "import-base.hide", input: func() input { return &reasonInput{} }, effect: hideCopy}
}

// copyHideBody is the hide record as its route answers it.
type copyHideBody struct {
	Revision      string    `json:"revision"`
	Reason        string    `json:"reason"`
	Principal     string    `json:"principal"`
	PrincipalKind string    `json:"principalKind"`
	Role          string    `json:"role"`
	Act           string    `json:"act"`
	Epoch         string    `json:"epoch"`
	At            time.Time `json:"at"`
}

// hideCopy records one hide of one revision. It reads no document. The later of two requests that
// race waits on the first one's row and inserts none.
func hideCopy(ctx context.Context, _ *API, tx *sql.Tx, q *request) (result, error) {
	rev := q.r.PathValue("id")
	missing := refuse(http.StatusNotFound, "not-found", "no such import base revision")
	if id.MustHave(rev, id.ImportBase) != nil {
		return result{}, missing
	}
	b := copyHideBody{Revision: rev, Reason: q.input.(*reasonInput).Reason, Principal: q.principal.ID,
		PrincipalKind: string(q.principal.Kind), Role: string(q.role), Act: q.actID, Epoch: q.epoch}
	var machine string
	err := tx.QueryRowContext(ctx, `SELECT machine FROM import_base_revision WHERE id = $1`, rev).Scan(&machine)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return result{}, missing
	case err != nil:
		return result{}, err
	}
	// The machine's row first, then the actor's principal (§5 rule 5). A thinned revision is hidden by a hide
	// of any ancestor (§3.2.2): a second hide would change who and when its readers are told. The hides of one
	// machine's revisions queue on its row, so a hide of an ancestor that commits meanwhile is seen below.
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM machine WHERE id = $1 FOR NO KEY UPDATE`, machine); err != nil {
		return result{}, err
	}
	if err := holdActor(ctx, tx, q); err != nil {
		return result{}, err
	}
	var hidden bool
	if err := tx.QueryRowContext(ctx, `SELECT import_base_hidden($1)`, rev).Scan(&hidden); err != nil {
		return result{}, err
	}
	if hidden {
		return result{}, refuse(http.StatusConflict, "conflict", "this copy is already hidden").with("rule", "already-hidden")
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO import_copy_hide (revision, reason, principal, principal_kind, role, act, epoch, at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now()) ON CONFLICT (revision) DO NOTHING RETURNING at`,
		rev, b.Reason, b.Principal, b.PrincipalKind, b.Role, b.Act, b.Epoch).Scan(&b.At)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return result{}, refuse(http.StatusConflict, "conflict", "this copy is already hidden").with("rule", "already-hidden")
	case err != nil:
		return result{}, err
	}
	b.At = b.At.UTC()
	return result{status: http.StatusCreated, location: prefix + "/import-base-revisions/" + rev, body: b,
		subjects: []string{rev, machine}}, nil
}

// permittedReader reports whether q's caller reads a hidden copy of a machine of cluster and what is
// derived from it: a person who holds warden on that cluster, installation-wide included, admin
// included (§10.6, "Checking a scoped role"). A service is never one.
func permittedReader(q *request, cluster string) bool {
	return q.principal.Kind == auth.Human && slices.Contains(q.principal.RolesOn(cluster), auth.Warden)
}

// withholdHiddenDiffs withholds, for a caller who is not a permitted reader, the diff of every plan
// whose machine has a hidden base in the diff's from release or its to release. It asks the records
// as they are when the answer is made; the stored evidence is unchanged. A plan of a machine a cluster's
// deletion removed (§3.6) is withheld too: the deletion took the hide records, and a replay of the
// stored plan must not show what the hide withheld. It is one statement for a
// whole page, since a list reads it while its transaction holds the installation state.
func withholdHiddenDiffs(ctx context.Context, db querier, q *request, plans []*planBody) error {
	var diffs []*planDiff
	var machines, from, to []string
	for _, p := range plans {
		if permittedReader(q, p.Cluster) {
			continue
		}
		if d := p.Evidence.Diff; d != nil {
			diffs, machines, from, to = append(diffs, d), append(machines, p.Machine), append(from, d.From), append(to, d.To)
		}
	}
	if len(diffs) == 0 {
		return nil
	}
	// The positions, from 1, of the diffs a hide covers.
	var covered string
	if err := db.QueryRowContext(ctx, `SELECT coalesce(string_agg(d.n::text, ','), '')
		FROM unnest($1::text[], $2::text[], $3::text[]) WITH ORDINALITY AS d(machine, from_release, to_release, n)
		WHERE EXISTS (SELECT FROM release_machine m
			WHERE m.machine = d.machine AND m.release IN (d.from_release, d.to_release)
				AND import_base_hidden(m.import_base_revision))
			OR NOT EXISTS (SELECT FROM machine WHERE id = d.machine)`,
		machines, from, to).Scan(&covered); err != nil {
		return err
	}
	if covered == "" {
		return nil
	}
	for _, s := range strings.Split(covered, ",") {
		n, err := strconv.Atoi(s)
		if err != nil {
			return err
		}
		d := diffs[n-1]
		d.Withheld, d.Hidden, d.Unified, d.FromFormOnly, d.WithheldReason = true, true, "", false, withheldHidden
	}
	return nil
}

// withholdStoredPlan is withholdHiddenDiffs over the plan body that POST /plans answers, first or
// as a replay: the idempotency record keeps the plan's evidence as stored, and what is sent is
// checked here, for the caller, when it is sent (§3.2.1, an exception to §7.2). A permitted
// reader's answer is the record's bytes.
func withholdStoredPlan(ctx context.Context, db querier, q *request, body []byte) ([]byte, error) {
	var p planBody
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, err
	}
	if permittedReader(q, p.Cluster) {
		return body, nil
	}
	if err := withholdHiddenDiffs(ctx, db, q, []*planBody{&p}); err != nil {
		return nil, err
	}
	if p.Evidence.Diff == nil || !p.Evidence.Diff.Hidden {
		return body, nil
	}
	return json.Marshal(p)
}
