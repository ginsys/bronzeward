package api

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
)

// Matching a plan against the standing approval rules at its creation (persistence-api.md §10.3.3,
// "When a rule approves"), and the worker restriction, which the commitment of a plan a rule
// approved repeats.

// causeNotWorker is the refusal cause of the worker restriction at a commitment.
const causeNotWorker = "not-a-worker"

// workerFor is whether machine is a worker for a plan of kind of release (§10.3.3 "The worker
// restriction"): the release's import base and compiled artifact of the machine and, for
// apply-config, the compiled artifact of the machine's Applied release each read worker. A missing
// value, release or artifact is not worker. The caller holds the machine's row, which every change
// of its Applied release takes.
func workerFor(ctx context.Context, q querier, kind, release, machine string) (bool, error) {
	var worker bool
	err := q.QueryRowContext(ctx, `SELECT coalesce(i.machine_role = 'worker' AND m.machine_role = 'worker'
			AND ($1 <> 'apply-config' OR held.machine_role = 'worker'), false)
		FROM release_machine m JOIN import_base_revision i ON i.id = m.import_base_revision
			LEFT JOIN machine_state s ON s.machine = m.machine
			LEFT JOIN release_machine held ON held.release = s.applied_release AND held.machine = m.machine
		WHERE m.release = $2 AND m.machine = $3`, kind, release, machine).Scan(&worker)
	return worker, err
}

// composedSQL selects, as one comma-joined text, the revisions release $1 composes for machine $2:
// the profile revisions its assignment revision selects, the fragment revisions those pin, and the
// fragment revisions the assignment selects itself, each as the release's sources name it
// (require_release_selection holds each selection to one). A saved release names them in its places
// instead: the revisions attached for the machine and the profile revisions that bring them, and
// nothing its assignment revision selects (§3.8). The import base and what the compiler fills from
// the machine's record are no source.
const composedSQL = `WITH a AS (SELECT assignment_revision AS revision FROM release_machine WHERE release = $1 AND machine = $2
		AND NOT EXISTS (SELECT FROM version WHERE release = $1)),
	profiles AS (SELECT s.profile_revision AS revision FROM a
		JOIN assignment_revision_profile ap ON ap.revision = a.revision
		JOIN release_source s ON s.release = $1 AND s.kind = 'profile' AND s.name = ap.profile AND s.profile_revision IS NOT NULL),
	composed AS (SELECT revision FROM profiles
		UNION SELECT f.fragment_revision FROM profiles JOIN profile_revision_fragment f ON f.revision = profiles.revision
		UNION SELECT s.fragment_revision FROM a
			JOIN assignment_revision_fragment af ON af.revision = a.revision
			JOIN release_source s ON s.release = $1 AND s.kind = 'fragment' AND s.name = af.fragment
				AND (s.scope = 'cluster' OR s.adoption_revision IS NOT NULL)
			JOIN fragment_revision r ON r.id = s.fragment_revision AND r.layer = af.layer
		UNION SELECT fragment_revision FROM version_item WHERE release = $1 AND $2 = ANY (machines)
		UNION SELECT profile_revision FROM version_item
			WHERE release = $1 AND $2 = ANY (machines) AND profile_revision IS NOT NULL)
	SELECT coalesce(string_agg(revision, ','), '') FROM composed`

// ownTextsSQL is, as jsonb, the own texts of a version's places that reach the worker $2, each with
// its references; empty for a publication's release. The import base is compared apart.
func ownTextsSQL(release string) string {
	return `(SELECT coalesce(jsonb_agg(jsonb_build_array(v.place, t.document, t.embedded,
				(SELECT jsonb_agg(to_jsonb(f) - 'own_text' ORDER BY f.name) FROM own_text_reference f WHERE f.own_text = t.id))
			ORDER BY v.place), '[]')
		FROM version_text v JOIN own_text t ON t.id = v.own_text
		WHERE v.release = ` + release + ` AND (v.place IN ('all', 'worker') OR v.machine = $2))`
}

// outOfRecovery holds while recovery mode is off: in recovery mode no rule approves, one from before
// the entry and one written after it alike (§10.6 "Recovery mode and restore").
const outOfRecovery = `NOT (SELECT recovery_mode FROM installation_state)`

// ruleCandidates are the rules that fit plan b at an unlocked read, and their authors: of its
// cluster and operation, active, selecting its machine and listing every revision its release
// composes, on a plan binding no drift record whose machine is a worker and that no version since
// the Applied one saved without a comparison; for apply-config also on the Applied release's import
// base and own texts, with at least one composed revision, and with no release on another import
// base published for the machine since. None for a plan that no rule can fit. Which one approves is
// chosen under locks (chooseRule).
func (a *API) ruleCandidates(ctx context.Context, tx *sql.Tx, b *planBody) (rules, authors []string, err error) {
	if b.DriftRecord != nil {
		return nil, nil, nil
	}
	worker, err := workerFor(ctx, tx, b.Operation, b.Release, b.Machine)
	if err != nil || !worker {
		return nil, nil, err
	}
	// A machine that a version saved without a comparison waits for a person's apply of that version or
	// a later one (§3.8 "A machine that cannot be compared"). The machine runs its Applied release only
	// where Applied is that release's configuration: an adoption can set it and leave the node as it was.
	var unseen bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM version_machine m
			JOIN release saved ON saved.id = m.release JOIN release planned ON planned.id = $1
			LEFT JOIN (machine_state s
				JOIN release_machine held ON held.release = s.applied_release AND held.machine = s.machine
					AND held.configuration_digest = s.applied_digest
				JOIN release applied ON applied.id = held.release) ON s.machine = m.machine
		WHERE m.machine = $2 AND m.not_compared AND saved.published_at <= planned.published_at
			AND (applied.id IS NULL OR saved.published_at > applied.published_at))`,
		b.Release, b.Machine).Scan(&unseen); err != nil || unseen {
		return nil, nil, err
	}
	var composed string
	if err := tx.QueryRowContext(ctx, composedSQL, b.Release, b.Machine).Scan(&composed); err != nil {
		return nil, nil, err
	}
	if b.Operation == "apply-config" {
		// A release on another import base may have taken over what the machine's fragments held, and the
		// assignment with it: one back on the Applied import base can then lack those settings
		// (ginsys/bronzeward#1696). A release published after the plan moves Desired, so the commitment refuses the plan.
		// The own texts that saves wrote are no revision a rule can list, so they are those of the
		// Applied release too.
		var unchanged bool
		err := tx.QueryRowContext(ctx, `SELECT m.import_base_revision = held.import_base_revision AND NOT EXISTS (
				SELECT FROM release since JOIN release_machine o ON o.release = since.id AND o.machine = m.machine
				WHERE since.cluster = applied.cluster AND since.published_at >= applied.published_at
					AND o.import_base_revision <> held.import_base_revision)
				AND `+ownTextsSQL("m.release")+` = `+ownTextsSQL("held.release")+`
			FROM release_machine m JOIN machine_state s ON s.machine = m.machine
				JOIN release_machine held ON held.release = s.applied_release AND held.machine = m.machine
				JOIN release applied ON applied.id = held.release
			WHERE m.release = $1 AND m.machine = $2`, b.Release, b.Machine).Scan(&unchanged)
		if err != nil || !unchanged || composed == "" {
			return nil, nil, err
		}
	}
	denied, err := a.deniedHumans()
	if err != nil {
		return nil, nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT r.id, r.author `+ruleFrom+` CROSS JOIN (SELECT clock_timestamp() AS t) c
		WHERE r.cluster = $2 AND r.operation = $3 AND (r.all_workers OR $4 = ANY (r.machines))
			AND string_to_array($5, ',') <@ r.content AND `+ruleStateSQL("$1")+` = 'active' AND `+outOfRecovery+`
		ORDER BY r.id`, denied, b.Cluster, b.Operation, b.Machine, composed)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var rule, author string
		if err := rows.Scan(&rule, &author); err != nil {
			return nil, nil, err
		}
		rules, authors = append(rules, rule), append(authors, author)
	}
	return rules, authors, rows.Err()
}

// lockForCreation takes T4's principal and rule locks (§5 rule 5): the creator's and the candidate
// authors' principals FOR SHARE in id order, then the candidate rules FOR SHARE in id order. A
// revocation or a lost role either commits before the choice reads it or waits for this plan. The
// creator's lock also holds the plan's reference to it against that creator's identity revocation
// (rule 5), as the key lock a creation took before it matched rules did.
func lockForCreation(ctx context.Context, tx *sql.Tx, creator string, rules, authors []string) error {
	principals := append([]string{creator}, authors...)
	slices.Sort(principals)
	for _, p := range slices.Compact(principals) {
		if _, err := tx.ExecContext(ctx, `SELECT 1 FROM principal WHERE id = $1 FOR SHARE`, p); err != nil {
			return err
		}
	}
	for _, r := range rules { // ruleCandidates answers them in id order
		if _, err := tx.ExecContext(ctx, `SELECT 1 FROM approval_rule WHERE id = $1 FOR SHARE`, r); err != nil {
			return err
		}
	}
	return nil
}

// chooseRule answers the newest of the locked candidates, by writing time then identifier, that is
// still active at at, the plan's creation time, and its author; none is "". The read is a statement
// of its own after the locks, so it sees what committed during their waits.
func (a *API) chooseRule(ctx context.Context, tx *sql.Tx, rules []string, at any) (rule, author string, err error) {
	if len(rules) == 0 {
		return "", "", nil
	}
	denied, err := a.deniedHumans()
	if err != nil {
		return "", "", err
	}
	err = tx.QueryRowContext(ctx, `SELECT r.id, r.author `+ruleFrom+` CROSS JOIN (SELECT $3::timestamptz AS t) c
		WHERE r.id = ANY (string_to_array($2, ',')) AND `+ruleStateSQL("$1")+` = 'active' AND `+outOfRecovery+`
		ORDER BY r.at DESC, r.id DESC LIMIT 1`, denied, strings.Join(rules, ","), at).Scan(&rule, &author)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return rule, author, err
}
