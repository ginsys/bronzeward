package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
)

func planApproval() effectRoute {
	return effectRoute{action: "plan.approve", input: func() input { return &approvalInput{} }, effect: approvePlan}
}

// approvalInput is T5a's request, {} (§9.2): the plan is the path's and the approver the caller.
type approvalInput struct{}

func (*approvalInput) check(*API) error { return nil }

// approvalBy is who approved and in which role.
type approvalBy struct {
	Principal string `json:"principal"`
	Role      string `json:"role"`
}

// selfApproval is an approval's self-approval mark (§10.5): marked when any reason holds, with
// every reason that holds in §10.5's table order.
type selfApproval struct {
	Marked  bool     `json:"marked"`
	Reasons []string `json:"reasons"`
}

// approvalRule names the standing rule an approval was written under, and its author.
type approvalRule struct {
	ID     string `json:"id"`
	Author string `json:"author"`
}

// approvalBody is §9.3's approval resource. A person's approval answers its approver and a null
// rule; a standing rule's answers a null approver and the rule (§10.3.3). UnseenOverwrite marks
// the approval of a revert, which overwrites a drifted configuration no reviewer has seen
// (execution-recovery.md §6.4, choice §10.16).
type approvalBody struct {
	ID              string        `json:"id"`
	Plan            string        `json:"plan"`
	Approver        *approvalBy   `json:"approver"`
	Rule            *approvalRule `json:"rule"`
	Epoch           string        `json:"epoch"`
	SelfApproval    selfApproval  `json:"selfApproval"`
	UnseenOverwrite bool          `json:"unseenOverwrite"`
}

// unseenOverwrite is the SQL deriving, from plan p, whether approving it approves an unseen
// overwrite: a revert's. A plan is immutable, so the mark needs no column of its own.
const unseenOverwrite = `(p.kind = 'apply-config' AND p.drift_record IS NOT NULL)`

// approvePlan is T5a (persistence-api.md §5): the plan's machine FOR NO KEY UPDATE, its scope not
// pre-restore unaccounted; the approver's principal FOR SHARE, not revoked (rule 2); the plan's
// state FOR UPDATE, proposed, or approved by an approval of an earlier epoch, and unexpired once
// the act-order lock is held (rule 4). The approval is one approval entry on the machine's
// timeline, and the plan becomes approved under it.
func approvePlan(ctx context.Context, a *API, tx *sql.Tx, q *request) (result, error) {
	plan := q.r.PathValue("id")
	if id.MustHave(plan, id.Plan) != nil {
		return result{}, refuse(http.StatusNotFound, "not-found", "no such plan")
	}
	b := approvalBody{ID: id.New(id.Approval), Plan: plan, Approver: &approvalBy{Principal: q.principal.ID, Role: string(q.role)},
		Epoch: q.epoch, SelfApproval: selfApproval{Reasons: []string{}}}
	// A plan row is immutable, so its machine is read before the machine's lock.
	var machine, scope string
	err := tx.QueryRowContext(ctx, `SELECT machine, `+unseenOverwrite+` FROM plan p WHERE id = $1`, plan).Scan(&machine,
		&b.UnseenOverwrite)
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
	// The principal the plan's current approval depends on, if any: its approver, or its rule's
	// author. Every writer of a plan's state holds its machine first, so the approval this reads is
	// the one the state lock below reads; the principal is held with the approver's, so a
	// revocation of it either commits before the projection below reads it or waits for this
	// approval.
	var held sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT a.authority FROM plan_state s LEFT JOIN approval a ON a.id = s.approval
		WHERE s.plan = $1`, plan).Scan(&held); err != nil {
		return result{}, err
	}
	ids := []string{q.principal.ID}
	if held.Valid {
		ids = append(ids, held.String)
	}
	slices.Sort(ids)
	for _, p := range slices.Compact(ids) {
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
	// The state as selectPlan reads it, so a refusal names the state a read names; the expiry is
	// judged again after the act-order wait. An approval of an earlier epoch is void
	// (execution-recovery.md §2).
	denied, err := a.deniedHumans()
	if err != nil {
		return result{}, err
	}
	var state string
	var earlier bool
	var authority sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT `+planStateAt("c.t", "$3")+`, a.epoch IS NOT NULL AND a.epoch <> $2, a.authority
		`+planFrom+` CROSS JOIN (SELECT clock_timestamp() AS t) c
		WHERE p.id = $1 FOR UPDATE OF s`, plan, q.epoch, denied).Scan(&state, &earlier, &authority); err != nil {
		return result{}, err
	}
	if authority != held {
		return result{}, errors.New("approve: the plan's approval changed under its machine's lock")
	}
	if state != "proposed" && (state != "approved" || !earlier) {
		return result{}, refuse(http.StatusConflict, "conflict",
			"the plan is neither proposed nor awaiting approval in the current epoch").with("plan", plan).with("state", state)
	}
	if b.SelfApproval.Reasons, err = selfApprovalReasons(ctx, tx, plan, q.principal.ID); err != nil {
		return result{}, err
	}
	b.SelfApproval.Marked = len(b.SelfApproval.Reasons) > 0
	mark, err := json.Marshal(b.SelfApproval)
	if err != nil {
		return result{}, err
	}
	// PA §5 rule 4: the approval's time, and the expiry it is judged against, follow every lock
	// wait, the act-order lock's included.
	write := func(ctx context.Context, tx *sql.Tx) error {
		var at time.Time
		var expired bool
		if err := tx.QueryRowContext(ctx, `SELECT c.t, p.expires_at <= c.t FROM plan p, (SELECT clock_timestamp() AS t) c
			WHERE p.id = $1`, plan).Scan(&at, &expired); err != nil {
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
			VALUES ($1, $2, $3, 'approval', jsonb_build_object('plan', $4::text, 'approval', $5::text, 'principal', $6::text,
				'role', $7::text, 'selfApproval', $8::jsonb, 'unseenOverwrite', $10::boolean), $9)`,
			machine, rev, q.epoch, plan, b.ID, b.Approver.Principal, b.Approver.Role, mark, at, b.UnseenOverwrite); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO approval (id, plan, machine, approver, role, epoch, self_approval, act, at, revision)
			VALUES ($1, $2, $3, $4, $5, $6, string_to_array($7, ','), $8, $9, $10)`,
			b.ID, plan, machine, b.Approver.Principal, b.Approver.Role, q.epoch, strings.Join(b.SelfApproval.Reasons, ","),
			q.actID, at, rev); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE plan_state SET state = 'approved', approval = $2, revision = revision + 1,
			updated_at = $3 WHERE plan = $1`, plan, b.ID, at)
		return err
	}
	return result{status: http.StatusCreated, location: prefix + "/approvals/" + b.ID, body: &b,
		subjects: []string{b.ID, plan, machine}, atActOrder: write, afterCommit: a.wakeLoops}, nil
}

// approveByRule writes b's approval under rule, whose author is author, at b's creation (T4,
// §10.3.3), and moves b to approved: an approval entry after the plan's on the machine's timeline,
// the approval with no act, and the self-approval mark computed against the author (§10.5), which
// never blocks. No rule approves a revert, so it approves no unseen overwrite. It runs once the
// act-order lock is held, over rows the transaction holds or wrote.
func approveByRule(ctx context.Context, tx *sql.Tx, b *planBody, rule, author string, at time.Time) error {
	reasons, err := selfApprovalReasons(ctx, tx, b.ID, author)
	if err != nil {
		return err
	}
	mark, err := json.Marshal(selfApproval{Marked: len(reasons) > 0, Reasons: reasons})
	if err != nil {
		return err
	}
	apr := id.New(id.Approval)
	var rev int64
	if err := tx.QueryRowContext(ctx, `UPDATE machine SET revision_counter = revision_counter + 1 WHERE id = $1
		RETURNING revision_counter`, b.Machine).Scan(&rev); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO machine_event (machine, revision, epoch, kind, entry, at)
		VALUES ($1, $2, $3, 'approval', jsonb_build_object('plan', $4::text, 'approval', $5::text, 'rule', $6::text,
			'author', $7::text, 'selfApproval', $8::jsonb, 'unseenOverwrite', false), $9)`,
		b.Machine, rev, b.Epoch, b.ID, apr, rule, author, mark, at); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO approval (id, plan, machine, rule, rule_author, epoch, self_approval, at, revision)
		VALUES ($1, $2, $3, $4, $5, $6, string_to_array($7, ','), $8, $9)`,
		apr, b.ID, b.Machine, rule, author, b.Epoch, strings.Join(reasons, ","), at, rev); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, `UPDATE plan_state SET state = 'approved', approval = $2, revision = revision + 1,
		updated_at = $3 WHERE plan = $1 RETURNING revision`, b.ID, apr, at).Scan(&b.Revision); err != nil {
		return err
	}
	b.State, b.Approval = "approved", &apr
	return nil
}

// getApproval reads approval v as it was written (§9.3). An approval is immutable, so it carries
// no ETag.
var getApproval = item(id.Approval, func(ctx context.Context, tx *sql.Tx, v string) (string, any, error) {
	b := approvalBody{SelfApproval: selfApproval{Reasons: []string{}}}
	var reasons string
	var approver, role, rule, author sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT a.id, a.plan, a.approver, a.role, a.rule, a.rule_author, a.epoch,
			array_to_string(a.self_approval, ','), `+unseenOverwrite+`
		FROM approval a JOIN plan p ON p.id = a.plan WHERE a.id = $1`, v).Scan(&b.ID, &b.Plan, &approver, &role, &rule,
		&author, &b.Epoch, &reasons, &b.UnseenOverwrite); err != nil {
		return "", nil, err
	}
	if rule.Valid {
		b.Rule = &approvalRule{ID: rule.String, Author: author.String}
	} else {
		b.Approver = &approvalBy{Principal: approver.String, Role: role.String}
	}
	if reasons != "" {
		b.SelfApproval.Reasons = strings.Split(reasons, ",")
	}
	b.SelfApproval.Marked = len(b.SelfApproval.Reasons) > 0
	return "", b, nil
})

// selfApprovalReasons are the §10.5 reasons that hold for approver on plan, in the table's order
// (choice §17.39). The plan's release contains its sources' revisions and its machines' import
// base revisions; its draft introduced the revisions of the draft's own entries. An authored
// revision the draft introduced is a change, any other one is reused, however long ago it was
// written (execution-recovery.md choice §10.4). A release that a save made is read as its
// version and its request record it (savedSelfApproval). The rows read take no lock: each is
// immutable, a published draft's entries are no longer written, and a service identity's
// responsible human is set when the token tool creates it.
func selfApprovalReasons(ctx context.Context, tx *sql.Tx, plan, approver string) ([]string, error) {
	var saved bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM plan p JOIN version v ON v.release = p.release
		WHERE p.id = $1)`, plan).Scan(&saved); err != nil {
		return nil, err
	}
	query, args := publishedSelfApproval, []any{plan, approver}
	if saved {
		unused, err := unselectedSources(ctx, tx, plan)
		if err != nil {
			return nil, err
		}
		query, args = savedSelfApproval, append(args, unused)
	}
	var holds [5]bool
	err := tx.QueryRowContext(ctx, query, args...).Scan(&holds[0], &holds[1], &holds[2], &holds[3], &holds[4])
	if err != nil {
		return nil, err
	}
	reasons := []string{}
	for i, r := range []string{"created-plan", "published", "authored-change", "authored-reused", "owned-automation"} {
		if holds[i] {
			reasons = append(reasons, r)
		}
	}
	return reasons, nil
}

// publishedSelfApproval answers, for plan $1 and approver $2, which of the five reasons hold.
const publishedSelfApproval = `WITH pr AS (SELECT p.created_by, r.id AS release, r.draft, r.published_by
			FROM plan p JOIN release r ON r.id = p.release WHERE p.id = $1),
		contained (revision, author) AS (
			SELECT f.id, f.author FROM pr JOIN release_source s ON s.release = pr.release JOIN fragment_revision f ON f.id = s.fragment_revision
			UNION ALL SELECT v.id, v.author FROM pr JOIN release_source s ON s.release = pr.release
				JOIN profile_revision v ON v.id = s.profile_revision
			UNION ALL SELECT a.id, a.author FROM pr JOIN release_source s ON s.release = pr.release
				JOIN assignment_revision a ON a.id = s.assignment_revision
			UNION ALL SELECT i.id, i.author FROM pr JOIN release_machine m ON m.release = pr.release
				JOIN import_base_revision i ON i.id = m.import_base_revision),
		introduced (revision) AS (
			SELECT coalesce(e.fragment_revision, e.profile_revision, e.assignment_revision) FROM pr
				JOIN draft_source_entry e ON e.draft = pr.draft
			UNION ALL SELECT e.import_base_revision FROM pr JOIN draft_entry e ON e.draft = pr.draft)
		SELECT pr.created_by = $2, pr.published_by = $2,
			EXISTS (SELECT FROM contained c WHERE c.author = $2 AND c.revision IN (SELECT revision FROM introduced)),
			EXISTS (SELECT FROM contained c WHERE c.author = $2
				AND NOT EXISTS (SELECT FROM introduced i WHERE i.revision = c.revision)),
			EXISTS (SELECT FROM principal s WHERE s.kind = 'service' AND s.responsible = $2
				AND (s.id IN (pr.created_by, pr.published_by) OR s.id IN (SELECT author FROM contained)))
		FROM pr`

// unselectedSources is, of the publications whose records the mark of the saved plan reads, each
// fragment and profile revision that a publication lists and none of its machines selected, as
// "release revision": a publication also lists what a change wrote and no machine uses, and an item
// counts as reused only where a machine selected it (§3.8).
func unselectedSources(ctx context.Context, tx *sql.Tx, plan string) ([]string, error) {
	machines := map[string][]snapshotMachine{}
	err := eachRow(ctx, tx, `WITH pr AS (SELECT r.id AS release, r.operation
				FROM plan p JOIN release r ON r.id = p.release WHERE p.id = $1),
			held (release) AS (
				SELECT m.result_release FROM pr JOIN version_machine m ON m.release = pr.release
					WHERE m.result_release IS NOT NULL
				UNION SELECT s.base FROM pr JOIN save_request s ON s.operation = pr.operation WHERE s.base IS NOT NULL)
		SELECT h.release, m.machine, coalesce(m.assignment_revision, '') FROM held h
		JOIN release_machine m ON m.release = h.release
		WHERE NOT EXISTS (SELECT FROM version v WHERE v.release = h.release)`, plan,
		func(row *sql.Rows) error {
			var release string
			var m snapshotMachine
			err := row.Scan(&release, &m.machine, &m.assignment)
			machines[release] = append(machines[release], m)
			return err
		})
	if err != nil {
		return nil, err
	}
	unused := []string{} // never nil: the query reads NULL as every source
	for release, of := range machines {
		reader, sel, err := releaseSelections(ctx, tx, release, of)
		if err != nil {
			return nil, err
		}
		used := map[string]bool{}
		for _, m := range of {
			for _, frv := range sel.compose(reader, m.assignment) {
				used[frv] = true
			}
			for _, name := range sel.profiles[m.assignment] {
				used[reader.states["profile"][name].revision] = true
			}
		}
		err = eachRow(ctx, tx, `SELECT coalesce(fragment_revision, profile_revision) FROM release_source
			WHERE release = $1 AND kind IN ('fragment', 'profile')
				AND coalesce(fragment_revision, profile_revision) IS NOT NULL`, release,
			func(row *sql.Rows) error {
				var revision string
				err := row.Scan(&revision)
				if !used[revision] {
					unused = append(unused, release+" "+revision)
				}
				return err
			})
		if err != nil {
			return nil, err
		}
	}
	return unused, nil
}

// savedSelfApproval is publishedSelfApproval for the release of a version (§3.8, "Who wrote a
// version"). Its change is what its save took: the request's changes and imports. The records of a
// release are the revisions and import bases it holds and who the version says wrote its places:
// of its own release, of those it names for a machine's result, and of the one it was saved on,
// without the sources $3 names (unselectedSources). The save draft stays open, so its entries say
// nothing about the release.
const savedSelfApproval = `WITH pr AS (SELECT p.created_by, r.id AS release, r.operation, r.published_by
			FROM plan p JOIN release r ON r.id = p.release WHERE p.id = $1),
		imports (revision) AS (
			SELECT i.import_base_revision FROM pr JOIN save_request_import i ON i.operation = pr.operation),
		taken (author) AS (
			SELECT c.author FROM pr JOIN save_request_change c ON c.operation = pr.operation
			UNION ALL SELECT i.author FROM imports JOIN import_base_revision i ON i.id = imports.revision),
		held (release, at) AS (
			SELECT release, 'own' FROM pr
			UNION SELECT m.result_release, 'named' FROM pr JOIN version_machine m ON m.release = pr.release
				WHERE m.result_release IS NOT NULL
			UNION ALL SELECT s.base, 'base' FROM pr JOIN save_request s ON s.operation = pr.operation WHERE s.base IS NOT NULL),
		record (at, author, revision) AS (
			SELECT h.at, f.author, true FROM held h JOIN release_source s ON s.release = h.release
				JOIN fragment_revision f ON f.id = s.fragment_revision
				WHERE h.release || ' ' || f.id <> ALL ($3::text[])
			UNION ALL SELECT h.at, v.author, true FROM held h JOIN release_source s ON s.release = h.release
				JOIN profile_revision v ON v.id = s.profile_revision
				WHERE h.release || ' ' || v.id <> ALL ($3::text[])
			-- A revision that selects nothing, as a save writes one, holds nothing that anyone wrote.
			UNION ALL SELECT h.at, a.author, true FROM held h JOIN release_source s ON s.release = h.release
				JOIN assignment_revision a ON a.id = s.assignment_revision
				WHERE EXISTS (SELECT FROM assignment_revision_profile p WHERE p.revision = a.id)
					OR EXISTS (SELECT FROM assignment_revision_fragment f WHERE f.revision = a.id)
			UNION ALL SELECT h.at, i.author, true FROM held h JOIN release_machine m ON m.release = h.release
				JOIN import_base_revision i ON i.id = m.import_base_revision
				WHERE h.at <> 'own' OR i.id NOT IN (SELECT revision FROM imports)
			UNION ALL SELECT h.at, f.author, true FROM held h JOIN version_item t ON t.release = h.release
				JOIN fragment_revision f ON f.id = t.fragment_revision
			UNION ALL SELECT h.at, v.author, true FROM held h JOIN version_item t ON t.release = h.release
				JOIN profile_revision v ON v.id = t.profile_revision
			UNION ALL SELECT h.at, w.principal, false FROM held h JOIN version_author w ON w.release = h.release)
		SELECT pr.created_by = $2, pr.published_by = $2,
			EXISTS (SELECT FROM taken WHERE author = $2),
			EXISTS (SELECT FROM record WHERE author = $2 AND (at = 'named' OR at = 'own' AND revision))
				-- The version names who wrote its places, this save's authors too: such an author wrote
				-- earlier only where the release saved on says so.
				OR EXISTS (SELECT FROM record WHERE author = $2 AND at = 'own' AND NOT revision)
					AND (NOT EXISTS (SELECT FROM taken WHERE author = $2)
						OR EXISTS (SELECT FROM record WHERE author = $2 AND at = 'base')),
			EXISTS (SELECT FROM principal s WHERE s.kind = 'service' AND s.responsible = $2
				AND (s.id IN (pr.created_by, pr.published_by) OR s.id IN (SELECT author FROM taken)
					OR s.id IN (SELECT author FROM record WHERE at <> 'base')))
		FROM pr`
