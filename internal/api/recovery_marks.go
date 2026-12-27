package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
)

// The scope mark (execution-recovery.md §7.3 steps 3, 4 and 6, §7.4; persistence-api.md §9.2): an
// admin's act that marks one accounted scope ready, blocked or unresolved from evidence the
// request itself takes (ruling M1). Before its transaction it takes a restoration observation of the
// machine and checks the dependencies dispatch would check at use time for its Desired release
// (choice §10.20). Its transaction takes the key lock, the installation state FOR SHARE, the machine
// FOR NO KEY UPDATE, the marking identity's principal FOR SHARE, not revoked, and every non-terminal
// apply-config operation on it FOR UPDATE in id order (§5 rule 5); the scope state entry is written
// once the act-order lock is held (rule 4).

func scopeMarkRoute() effectRoute {
	return effectRoute{action: "recovery.mark", input: func() input { return &scopeMarkRequest{} }, prepare: prepareMark,
		effect: markScope}
}

// scopeMarkRequest carries only the facts the marking identity records with the mark: the state is
// the evidence's, never the request's.
type scopeMarkRequest struct {
	Facts map[string]string `json:"facts"`
}

func (in *scopeMarkRequest) check(*API) error { return checkFacts(in.Facts) }

// markEvidence is what a mark's request read before its transaction: the machine, the restoration
// observation, the Desired release it checked (empty for none), and the dependency results.
type markEvidence struct {
	machine, observation, release string
	deps                          map[string]any
	missing                       []string // the dependencies that failed, in order
	otherAccess                   bool     // the observation used another Talos access version than the check passed
}

// scopeMarkBody is a mark's answer: the state the scope moved from and to, the restoration
// observation it rests on, and what is missing, in the order the evidence is checked.
type scopeMarkBody struct {
	Machine      string         `json:"machine"`
	From         string         `json:"from"`
	State        string         `json:"state"`
	Observation  string         `json:"observation"`
	Missing      []string       `json:"missing"`
	Dependencies map[string]any `json:"dependencies"`
	Revision     int64          `json:"revision"`
	MarkedBy     string         `json:"markedBy"`
	Role         string         `json:"role"`
	Act          string         `json:"act"`
	Epoch        string         `json:"epoch"`
	At           time.Time      `json:"at"`
}

// markRefusal is the refusal of a mark on a scope in state, or nil where one may be marked: one
// still pre-restore unaccounted leaves only by the step 1 decision (§7.4), and a released one only
// by recovery-mode exit or a new entry.
func markRefusal(m, state string) *refusal {
	switch state {
	case "blocked", "unresolved", "ready":
		return nil
	case "pre-restore-unaccounted":
		return refuse(http.StatusConflict, "recovery-mode-active", "the scope is still pre-restore unaccounted: "+
			"it leaves only by the post-restore accounting decision").with("machine", m).with("scope", state)
	}
	return refuse(http.StatusConflict, "conflict", "the scope is "+state+" and is not marked").with("machine", m).with("scope", state)
}

// prepareMark refuses what the transaction would refuse before anything is read, then takes the
// restoration observation (§7.3 step 4, after step 1) and the dependency check (step 3) under the
// executor identity: the cluster's Talos access, and the decryption of the Desired release's
// artifact for the machine. A machine with no Desired release has no release a plan could target,
// so only the access is checked (ruling M6).
func prepareMark(ctx context.Context, a *API, q *request) error {
	m := q.r.PathValue("machine")
	if id.MustHave(m, id.Machine) != nil {
		return refuse(http.StatusNotFound, "not-found", "no such machine")
	}
	var recovery bool
	var cluster, state string
	var desired, ct, key sql.NullString
	var version sql.NullInt64
	err := a.db.QueryRowContext(ctx, `SELECT i.recovery_mode, m.cluster, m.scope_state, s.desired, rm.ciphertext, rm.key_name, rm.key_version
		FROM installation_state i, machine m JOIN machine_state s ON s.machine = m.id
		LEFT JOIN release_machine rm ON rm.release = s.desired AND rm.machine = m.id WHERE m.id = $1`, m).Scan(&recovery, &cluster,
		&state, &desired, &ct, &key, &version)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return refuse(http.StatusNotFound, "not-found", "no such machine").with("machine", m)
	case err != nil:
		return err
	case !recovery:
		return refuse(http.StatusConflict, "conflict", "recovery mode is not in effect")
	}
	if ref := markRefusal(m, state); ref != nil {
		return ref
	}
	if a.d.exe == nil || a.d.owner.ID == "" { // after the refusals, which hold in every deployment
		return refuse(http.StatusServiceUnavailable, "dependency-unavailable", "no executor is configured; nothing was recorded")
	}
	var art *boundArtifact
	if desired.Valid { // the Desired release's record for the machine exists: machine_state references it
		art = &boundArtifact{ciphertext: ct.String, key: key.String, version: int(version.Int64)}
	}
	ev, err := a.markEvidenceOf(ctx, m, cluster, desired.String, art, false)
	if err != nil {
		return err
	}
	q.mark = ev
	return nil
}

// markEvidenceOf takes what a mark rests on: the restoration observation of machine m, then the
// dependency check of art, the artifact of release. paced refuses errReadNotDue a restoration
// observation within the settle floor of the last one.
func (a *API) markEvidenceOf(ctx context.Context, m, cluster, release string, art *boundArtifact, paced bool) (*markEvidence, error) {
	obs, err := a.observe(ctx, m, observeFor{purpose: "restoration", paced: paced})
	if err != nil {
		return nil, err
	}
	ev := &markEvidence{machine: m, observation: obs.ID, release: release}
	var u useTime
	u, ev.deps, _, err = a.checkDependencies(ctx, cluster, "restoration mark of "+m, art, nodeUseLife*a.o.nodeTimeout)
	if err != nil {
		return nil, err
	}
	// The check signed its own certificate, and so did the observation: only the CA key they were signed
	// from (path, version and created_time) is compared, never the serials, which differ by construction.
	// An observation signed from another key version is not evidence of the key the check passed.
	if d, ok := ev.deps["access"].(map[string]any); ok && d["result"] == "passed" && obs.Access != nil {
		ca := u.cert.CA()
		ev.otherAccess = ca.Path != obs.Access.Path || ca.Version != obs.Access.Version || !ca.CreatedTime.Equal(obs.Access.CreatedTime)
	}
	for _, name := range []string{"access", "artifact"} {
		if d, ok := ev.deps[name].(map[string]any); ok && d["result"] == "failed" {
			ev.missing = append(ev.missing, name)
		}
	}
	return ev, nil
}

// markScope is step 6's mark under the locks above, from the evidence prepareMark took: unresolved
// while a non-terminal operation holds the scope; otherwise blocked naming each missing item — the
// observation, when it did not read the identity, does not follow the step 1 decision, is followed
// by an operation change (§6.1 excludes it from drift) or used another access version than the check; the
// identity, when the one read is not the one the machine record binds or a later observation read
// another (§3.2 comparison 3, choice §10.26); each failed dependency — and ready when nothing is missing.
func markScope(ctx context.Context, a *API, tx *sql.Tx, q *request) (result, error) {
	ev := q.mark
	if !q.recovery {
		return result{}, refuse(http.StatusConflict, "conflict", "recovery mode is not in effect")
	}
	if q.epoch != a.d.owner.Epoch { // an entry committed after the observation: a superseded controller marks nothing
		return result{}, errNotController
	}
	// The lock is its own statement: a statement that waits on it keeps the snapshot it started with,
	// so Desired, which publication moves under the machine FOR SHARE, is read by the next one.
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM machine WHERE id = $1 FOR NO KEY UPDATE`, ev.machine); err != nil {
		return result{}, err
	}
	if err := holdActor(ctx, tx, q); err != nil {
		return result{}, err
	}
	b, err := a.judgeMark(ctx, tx, ev, q.epoch)
	if err != nil {
		return result{}, err
	}
	b.MarkedBy, b.Role, b.Act = q.principal.ID, string(q.role), q.actID
	facts := map[string]any{}
	for k, v := range q.input.(*scopeMarkRequest).Facts {
		facts[k] = v
	}
	write := func(ctx context.Context, tx *sql.Tx) error { return a.writeMark(ctx, tx, ev, b, facts, false) }
	return result{status: http.StatusCreated, location: prefix + "/machines/" + ev.machine, body: b, subjects: []string{ev.machine},
		atActOrder: write}, nil
}

// judgeMark is what the evidence marks the scope, read under the machine's lock: it takes the
// scope's non-terminal operations FOR UPDATE, and refuses a scope that is not marked or whose
// Desired release moved since it was checked.
func (a *API) judgeMark(ctx context.Context, tx *sql.Tx, ev *markEvidence, epoch string) (*scopeMarkBody, error) {
	var state string
	var desired sql.NullString
	// quiet is §6.1's exclusion read the other way: no commitment or operation state change at or
	// after the observation's basis, so its drift rules applied to it.
	// contradicted: a later observation, of any purpose and by any process (another mark's included),
	// read an identity other than the record's (§3.2 comparison 3).
	var read, matches, accounted, quiet, contradicted bool
	err := tx.QueryRowContext(ctx, `SELECT m.scope_state, s.desired, o.unread->'identity' IS NULL, coalesce(`+identityMatch+`, false),
			coalesce(o.basis > sa.revision, false), NOT EXISTS (SELECT FROM machine_event e WHERE e.machine = m.id
				AND e.revision >= o.basis AND e.kind IN ('commitment', 'operation-state')),
			EXISTS (SELECT FROM observation o WHERE o.machine = m.id AND o.basis > (SELECT basis FROM observation WHERE id = $2)
				AND o.unread->'identity' IS NULL AND NOT `+identityMatch+`)
		FROM machine m JOIN cluster c ON c.id = m.cluster JOIN machine_state s ON s.machine = m.id
		JOIN observation o ON o.id = $2 AND o.machine = m.id
		LEFT JOIN scope_accounting sa ON sa.machine = m.id AND sa.epoch = $3
		WHERE m.id = $1`, ev.machine, ev.observation, epoch).Scan(&state, &desired, &read, &matches, &accounted, &quiet,
		&contradicted)
	if err != nil {
		return nil, err
	}
	if ref := markRefusal(ev.machine, state); ref != nil {
		return nil, ref
	}
	if desired.String != ev.release {
		return nil, refuse(http.StatusConflict, "conflict", "the Desired release changed while the scope was checked; "+
			"nothing was marked").with("machine", ev.machine)
	}
	var held int
	if err := tx.QueryRowContext(ctx, `WITH l AS (SELECT id FROM operation WHERE machine = $1 AND kind = 'apply-config'
		AND state IN ('committed', 'sending', 'verifying', 'unresolved') ORDER BY id FOR UPDATE) SELECT count(*) FROM l`,
		ev.machine).Scan(&held); err != nil {
		return nil, err
	}
	b := &scopeMarkBody{Machine: ev.machine, From: state, Observation: ev.observation, Missing: []string{}, Dependencies: ev.deps,
		Epoch: epoch}
	if !read || !accounted || !quiet || ev.otherAccess {
		b.Missing = append(b.Missing, "observation")
	}
	// An identity read and not the record's is missing whether or not the observation counts, as is one
	// a newer observation contradicts.
	if (read && !matches) || contradicted {
		b.Missing = append(b.Missing, "identity")
	}
	b.Missing = append(b.Missing, ev.missing...)
	switch {
	case held > 0:
		b.State = "unresolved"
	case len(b.Missing) > 0:
		b.State = "blocked"
	default:
		b.State = "ready"
	}
	return b, nil
}

// writeMark records the mark b under the act-order lock: the scope's state and its scope state
// entry, automatic for one the server made (§7.7).
func (a *API) writeMark(ctx context.Context, tx *sql.Tx, ev *markEvidence, b *scopeMarkBody, facts map[string]any, automatic bool) error {
	// The Desired release the dependencies were checked for, null for none: a release compares it (ruling G4).
	var checked any
	if ev.release != "" {
		checked = ev.release
	}
	if _, err := tx.ExecContext(ctx, `UPDATE machine SET scope_state = $2 WHERE id = $1`, ev.machine, b.State); err != nil {
		return err
	}
	entry := map[string]any{"from": b.From, "to": b.State, "cause": "restoration-mark", "markedBy": b.MarkedBy, "role": b.Role,
		"act": b.Act, "observation": ev.observation, "release": checked, "missing": slices.Clone(b.Missing), "dependencies": ev.deps,
		"facts": facts}
	if automatic {
		entry["automatic"] = true
	}
	rev, when, err := a.appendEntry(ctx, tx, operationLock{machine: ev.machine, current: b.Epoch}, "scope-state", entry)
	b.Revision, b.At = rev, when
	return err
}
