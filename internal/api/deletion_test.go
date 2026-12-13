package api

import (
	"bytes"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
)

// dumped is every row of every table of db, as "<table> <row>".
func dumped(t *testing.T, db *sql.DB) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	for _, table := range tablesOf(t, db) {
		rows, err := db.Query(`SELECT row_to_json(x)::text FROM ` + table + ` x`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out[table+" "+s] = true
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
	return out
}

func tablesOf(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// added are the tables with a row in after that before lacks.
func added(before, after map[string]bool) []string {
	var out []string
	for row := range after {
		if table, _, _ := strings.Cut(row, " "); !before[row] && !slices.Contains(out, table) {
			out = append(out, table)
		}
	}
	slices.Sort(out)
	return out
}

func (e *env) deletion(token, k, cluster string) *httptest.ResponseRecorder {
	return e.do(e.api, call{method: "POST", path: prefix + "/clusters/" + cluster + "/deletions", token: token, key: k})
}

func (e *env) deletionPreview(token, cluster string) *httptest.ResponseRecorder {
	return e.do(e.api, call{method: "GET", path: prefix + "/clusters/" + cluster + "/deletion", token: token})
}

// neverDeleted are the tables no deletion removes a row of.
var neverDeleted = []string{"act", "automation_token", "cluster_deletion", "dependency_monitor", "identity_revocation",
	"installation_state", "principal", "recovery_epoch", "recovery_exit", "recovery_restore", "role_grant", "role_grant_end",
	"schema_migrations"}

// fullCluster is a cluster in e's database with a record in every table a deletion removes from,
// whose library adoption is of the shared fragment (frg, frv). Its apply-config operation is
// unresolved, which a deletion warns of and does not refuse.
func fullCluster(t *testing.T, e *env, frg, frv string) *commitEnv {
	t.Helper()
	d := newDraftEnvOn(e, "")
	d.reproductions = true // a KV dependency status of the cluster's own generation path
	ce := &commitEnv{planEnv: newPlanEnvOn(d, "", "machine:\n  type: worker\n", "machine:\n  type: controlplane\n")}
	b := decode[planBody](t, ce.plan(ce.robot, "k-apply-0123456789ab", applyBody(ce.target.rel, ce.machine, "")), http.StatusCreated)
	ce.pid, ce.a = b.ID, observer(t, ce.env, &fakeExecutor{}, options{})
	ae := &attemptEnv{commitEnv: ce}
	ae.commit(t)
	ae.seedAttempt(t)
	ce.second(t)

	tx, err := ce.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	exec := func(q string, args ...any) {
		t.Helper()
		mustExec(t, tx, q, args...)
	}
	var epoch, att, obs, owner string
	var gen int64
	if err := tx.QueryRow(`SELECT i.epoch, a.id, a.observation, a.owner, a.owner_gen FROM installation_state i, attempt a
		WHERE a.operation = $1`, ae.op).Scan(&epoch, &att, &obs, &owner, &gen); err != nil {
		t.Fatal(err)
	}
	exec(`SET CONSTRAINTS ALL DEFERRED`)
	m, cluster, seed := ce.machine, ce.cluster, ce.seed
	act := func() string {
		t.Helper()
		a := id.New(id.Act)
		exec(`INSERT INTO act (id, principal, principal_kind, via, role, action, subjects, request_id, epoch, at)
			VALUES ($1, $2, 'human', 'api', 'admin', 'test', '{}', $3, $4, now())`, a, seed, id.New(id.Request), epoch)
		return a
	}
	next := func(machine string) (rev int64) {
		t.Helper()
		if err := tx.QueryRow(`UPDATE machine SET revision_counter = revision_counter + 1 WHERE id = $1 RETURNING revision_counter`,
			machine).Scan(&rev); err != nil {
			t.Fatal(err)
		}
		return rev
	}
	at := func(machine string, rev int64, kind, entry string) {
		t.Helper()
		exec(`INSERT INTO machine_event (machine, revision, epoch, kind, entry, at) VALUES ($1, $2, $3, $4, $5::jsonb, now())`,
			machine, rev, epoch, kind, entry)
	}
	ev := func(machine, kind, entry string) int64 {
		t.Helper()
		rev := next(machine)
		at(machine, rev, kind, entry)
		return rev
	}
	named := `{"operation":"` + ae.op + `","attempt":"` + att + `"}`

	exec(`INSERT INTO attempt_response (attempt, machine, class, code, text, owner, owner_gen, owner_epoch, at, revision)
		VALUES ($1, $2, 'accepted', 0, 'applied', $3, $4, $5, now(), $6)`, att, m, owner, gen, epoch, ev(m, "response", named))
	exec(`INSERT INTO attempt_accounting (attempt, machine, basis, response_from_target, epoch, at, revision)
		VALUES ($1, $2, 'response', true, $3, now(), $4)`, att, m, epoch, ev(m, "accounting", named))
	exec(`INSERT INTO operation_classification (operation, machine, revision, outcome, owner, owner_gen, owner_epoch, relied, at)
		VALUES ($1, $2, $3, 'rejected', $4, $5, $6, '[]', now())`, ae.op, m,
		ev(m, "classification", `{"operation":"`+ae.op+`","outcome":"rejected","observation":null,"relied":[]}`), owner, gen, epoch)
	exec(`UPDATE operation SET state = 'unresolved' WHERE id = $1`, ae.op)
	exec(`INSERT INTO approval_revocation (approval, plan, machine, revoked_by, role, reason, act, epoch, at, revision)
		VALUES ($1, $2, $3, $4, 'warden', 'test', $5, $6, now(), $7)`, ce.approval2, ce.plan2, ce.machine2, seed, act(), epoch,
		ev(ce.machine2, "approval-revocation", `{}`))
	exec(`INSERT INTO plan_cancellation (plan, machine, cancelled_by, cancelled_by_kind, role, reason, act, epoch, at, revision)
		VALUES ($1, $2, $3, 'human', 'warden', 'test', $4, $5, now(), $6)`, ce.plan2, ce.machine2, seed, act(), epoch,
		ev(ce.machine2, "plan-cancellation", `{}`))

	// An adopt plan of the machine, completed with its adoption record.
	adopt, approval, adoption := id.New(id.Plan), id.New(id.Approval), id.New(id.Operation)
	exec(`INSERT INTO plan (id, cluster, machine, kind, release, assignment_revision, desired_release, route, max_observation_age,
			check_validity, expires_at, idempotency_key, approval_policy, created_by, created_by_kind, created_role, epoch, created_at,
			evidence, revision)
		SELECT $1, cluster, machine, 'adopt', release, assignment_revision, desired_release, route, max_observation_age,
			check_validity, expires_at, 'k-adopt-0123456789ab', approval_policy, created_by, created_by_kind, created_role, epoch,
			created_at, evidence, $2 FROM plan WHERE id = $3`, adopt, ev(m, "plan", `{}`), ce.pid)
	exec(`INSERT INTO plan_state (plan, state, updated_at) VALUES ($1, 'proposed', now())`, adopt)
	exec(`INSERT INTO approval (id, plan, machine, approver, role, epoch, self_approval, act, at, revision)
		VALUES ($1, $2, $3, $4, 'warden', $5, '{}', $6, now(), $7)`, approval, adopt, m, seed, epoch, act(), ev(m, "approval", `{}`))
	exec(`UPDATE plan_state SET state = 'approved', approval = $2 WHERE plan = $1`, adopt, approval)
	exec(`INSERT INTO operation (id, kind, state, epoch, plan, machine, cluster, created_at) VALUES ($1, 'adopt', 'completed', $2, $3, $4, $5, now())`,
		adoption, epoch, adopt, m, cluster)
	exec(`INSERT INTO adoption_record (plan, machine, cluster, operation, approval, observation, epoch, at, revision, baseline_digest)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now(), $8, $9)`, adopt, m, cluster, adoption, approval, obs, epoch, ev(m, "adoption", `{}`),
		make([]byte, 32))
	exec(`UPDATE plan_state SET state = 'committed', operation = $2 WHERE plan = $1`, adopt, adoption)

	rule := id.New(id.ApprovalRule)
	exec(`INSERT INTO approval_rule (id, cluster, operation, content, all_workers, expires_at, reason, author, role, epoch, act, at)
		VALUES ($1, $2, 'adopt', ARRAY[$3], true, now() + interval '1 hour', 'routine', $4, 'warden', $5, $6, now())`,
		rule, cluster, id.New(id.FragmentRevision), seed, epoch, act())
	exec(`INSERT INTO approval_rule_end (rule, cause, revoked_by, role, reason, act, epoch, at)
		VALUES ($1, 'revocation', $2, 'warden', 'done', $3, $4, now())`, rule, seed, act(), epoch)

	drift := next(m)
	at(m, drift, "drift", fmt.Sprintf(`{"record":%d,"change":"opened","observation":%q}`, drift, obs))
	exec(`INSERT INTO drift_record (machine, opened, observation, applied_digest, observed_digest, last_observation)
		VALUES ($1, $2, $3, $4, $5, $3)`, m, drift, obs, make([]byte, 32), bytes.Repeat([]byte{1}, 32))
	accounted := ev(m, "scope-state", `{"from":"pre-restore-unaccounted","to":"blocked","cause":"accounting"}`)
	exec(`INSERT INTO scope_accounting (machine, epoch, decided_by, role, act, start_observation, end_observation, facts, at, revision)
		VALUES ($1, $2, $3, 'admin', $4, $5, $5, '{}', now(), $6)`, m, epoch, seed, act(), obs, accounted)
	exec(`INSERT INTO scope_release (machine, epoch, released_by, role, act, mark_revision, facts, at, revision)
		VALUES ($1, $2, $3, 'admin', $4, $5, '{}', now(), $6)`, m, epoch, seed, act(), accounted,
		ev(m, "scope-state", `{"from":"blocked","to":"released","cause":"release"}`))
	exec(`INSERT INTO machine_freeze (machine, revision, entry_kind, frozen, principal, role, reason, act, epoch, at)
		VALUES ($1, $2, 'freeze', true, $3, 'author', 'test', $4, $5, now())`, m, ev(m, "freeze", `{}`), seed, act(), epoch)
	exec(`UPDATE machine SET frozen = true WHERE id = $1`, m)
	exec(`INSERT INTO machine_endpoint_change (machine, revision, previous_endpoint, new_endpoint, act)
		VALUES ($1, $2, '10.0.0.1:50000', '10.0.0.2:50000', $3)`, m, ev(m, "endpoint-change", `{}`), act())
	exec(`INSERT INTO first_key_act (act, cluster, kind, replaced, ca_fingerprint, key_path, key_version, key_created_time)
		VALUES ($1, $2, 'talosconfig', false, $3, 'access/talos-ca/' || $2, 1, now())`, act(), cluster, strings.Repeat("a", 64))
	exec(`INSERT INTO import_copy_hide (revision, reason, principal, principal_kind, role, act, epoch, at)
		VALUES ($1, 'test', $2, 'human', 'warden', $3, $4, now())`, ce.target.ibr, seed, act(), epoch)

	// Sources: each revision with its rows in its own transaction.
	claim, ingest := id.New(id.Ingestion), id.New(id.Operation)
	ibr, frvOwn, prv, asr := id.New(id.ImportBase), id.New(id.FragmentRevision), id.New(id.ProfileRevision), id.New(id.AssignmentRevision)
	exec(`INSERT INTO import_base_revision (id, machine, document, embedded, baseline_ciphertext, baseline_digest, baseline_digest_key,
			configuration_digest, created_at, author) VALUES ($1, $2, 'machine: {}', '[]', '\x01', $3, 'transit/baseline-digest:1', $3, now(), $4)`,
		ibr, m, make([]byte, 32), seed)
	generation := "gen/" + cluster + "/" + claim + "/v1"
	exec(`INSERT INTO import_base_reference (revision, name, kind, version, generation) VALUES ($1, 'registry/x', 'string', 1, $2)`,
		ibr, generation)
	exec(`INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at)
		VALUES ($1, $2, 'own-entry', 'override', 'machine: {}', $3, '[]', now())`, frvOwn, cluster, seed)
	exec(`INSERT INTO fragment_reference (revision, name, kind, version, generation) VALUES ($1, 'registry/x', 'string', 1, $2)`,
		frvOwn, generation)
	exec(`INSERT INTO profile_revision (id, cluster, name, author, created_at) VALUES ($1, $2, 'workers', $3, now())`, prv, cluster, seed)
	exec(`INSERT INTO profile_revision_fragment (revision, cluster, position, fragment_revision) VALUES ($1, $2, 0, $3)`, prv, cluster, frvOwn)
	exec(`INSERT INTO profile (id, cluster, scope, name, head_revision_id, head_revision, etag_token, created_at)
		VALUES ($1, $2, 'cluster', 'workers', $3, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, id.New(id.Profile), cluster, prv)
	exec(`INSERT INTO assignment_revision (id, cluster, machine, author, created_at) VALUES ($1, $2, $3, $4, now())`, asr, cluster, m, seed)
	exec(`INSERT INTO assignment_revision_profile (revision, position, profile) VALUES ($1, 0, 'workers')`, asr)
	exec(`INSERT INTO assignment_revision_fragment (revision, layer, position, fragment) VALUES ($1, 'override', 0, 'own-entry')`, asr)
	exec(`INSERT INTO library_adoption (cluster, kind, name, fragment, fragment_revision, adoption_revision, etag_token)
		VALUES ($1, 'fragment', 'shared-base', $2, $3, 1, 'm3oxmlfh6phr7aigshdydcb4ji')`, cluster, frg, frv)
	exec(`INSERT INTO draft_entry (draft, cluster, kind, machine, import_base_revision) VALUES ($1, $2, 'import-base', $3, $4)`,
		ce.draft, cluster, m, ibr)
	exec(`INSERT INTO draft_source_entry (draft, cluster, kind, name, fragment_revision) VALUES ($1, $2, 'fragment', 'own-entry', $3)`,
		ce.draft, cluster, frvOwn)

	// A failed ingestion, with its event and the request's idempotency record.
	exec(`INSERT INTO staging_claim (id, mode, state, owner, owner_gen, owner_epoch, lease_until, expires_at, created_at, cluster, machine, kind)
		VALUES ($1, 'transient', 'abandoned', 'run-1', 1, $2, now(), now(), now(), $3, $4, 'import')`, claim, epoch, cluster, m)
	exec(`INSERT INTO operation (id, kind, state, epoch, draft, draft_revision, ingestion, created_by, created_by_kind, created_role,
			created_at, error) VALUES ($1, 'ingest', 'failed', $2, $3, 1, $4, $5, 'human', 'warden', now(), '{}')`,
		ingest, epoch, ce.draft, claim, seed)
	exec(`INSERT INTO operation_event (operation, number, epoch, entry, at, kind) VALUES ($1, 1, $2, '{}', now(), 'ingest')`, ingest, epoch)
	exec(`INSERT INTO idempotency_record (principal, key, fingerprint, request_id, epoch, status, body, operation_id, created_at)
		VALUES ($1, 'k-ingest-0123456789ab', $2, $3, $4, 202, '{}', $5, now())`, seed, make([]byte, 32), id.New(id.Request), epoch, ingest)

	// An alert of the cluster's own dependency status.
	exec(`INSERT INTO dependency_alert (id, kind, dependency, provider, object, version, created, class, reason, releases,
			observed_from, epoch, recorded_at)
		SELECT $1, 'lost', s.id, s.provider, s.object, s.version, s.created, 'lost', 'destroyed', ARRAY[$2], now(), $3, now()
		FROM dependency_status s WHERE s.object = $4`, id.New(id.DependencyAlert), ce.target.rel, epoch, ce.reproducedPass())
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return ce
}

// PA §3.6 test 1: a cluster with a record of every kind is deleted: none of them remains, the
// second cluster's and the library's rows are unchanged by a full data dump, and the deletion record
// and its act exist. The record coverage is the control: every table a deletion removes from holds
// a row of the deleted cluster before it, so a new table fails here until it is deleted or listed.
func TestClusterDeletion(t *testing.T) {
	t.Parallel()
	db := migrated(t)
	useDatabase(t, db)
	e := newEnv(t, options{})
	kept := newPlanEnvOn(newDraftEnvOn(e, "2"), "2", "machine:\n  type: worker\n", "machine:\n  type: controlplane\n")
	frv, frg := kept.sharedRows("shared-base", true, 1)
	e.signer() // seeds the second cluster's first-key act now, not when the first is observed
	before := dumped(t, db)
	p := fullCluster(t, e, frg, frv)
	full := dumped(t, db)
	for _, table := range tablesOf(t, db) {
		if !slices.Contains(neverDeleted, table) && !slices.Contains(added(before, full), table) {
			t.Errorf("the deleted cluster has no %s record: the test proves nothing about it", table)
		}
	}
	admin := e.human("h-recovery")
	preview := decode[deletionPreviewBody](t, e.deletionPreview(admin, p.cluster), http.StatusOK)
	rec := e.deletion(admin, "k-delete-0123456789ab", p.cluster)
	got := decode[clusterDeletionBody](t, rec, http.StatusCreated)
	if id.MustHave(got.ID, id.ClusterDeletion) != nil || rec.Header().Get("Location") != prefix+"/cluster-deletions/"+got.ID ||
		got.Cluster != p.cluster || len(got.Machines) != 3 || got.Role != "admin" || !slices.Equal(got.Records, preview.Records) {
		t.Fatalf("deletion %+v, preview %+v", got, preview)
	}
	after := dumped(t, db)
	for row := range before {
		if !after[row] {
			t.Errorf("a row of the second cluster or of the library changed: %s", row)
		}
	}
	for row := range after {
		table, _, _ := strings.Cut(row, " ")
		if !before[row] && !slices.Contains([]string{"act", "cluster_deletion", "idempotency_record", "principal"}, table) {
			t.Errorf("a row of the deleted cluster remains: %s", row)
		}
	}
	var action string
	if err := db.QueryRow(`SELECT a.action FROM act a JOIN cluster_deletion c ON c.act = a.id
		WHERE c.id = $1 AND a.subjects = ARRAY[$2, $1]`, got.ID, p.cluster).Scan(&action); err != nil || action != "cluster.delete" {
		t.Errorf("the deletion's act: %q %v", action, err)
	}
	// The replay answers the stored 201 although the cluster is gone (§3.6); another key finds nothing.
	if again := e.deletion(admin, "k-delete-0123456789ab", p.cluster); again.Code != http.StatusCreated || again.Body.String() != rec.Body.String() {
		t.Errorf("replay: %d %s", again.Code, again.Body)
	}
	wantProblem(t, e.deletion(admin, "k-delete-other-0123456789", p.cluster), http.StatusNotFound, "not-found")
	wantProblem(t, e.deletionPreview(admin, p.cluster), http.StatusNotFound, "not-found")
	decode[clusterBody](t, e.do(e.api, call{method: "GET", path: prefix + "/clusters/" + kept.cluster, token: admin}), http.StatusOK)
}
