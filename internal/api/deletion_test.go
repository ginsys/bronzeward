package api

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/dbtest"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/migrate"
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
	"installation_state", "instance", "lapsed_epoch", "principal", "recovery_epoch", "recovery_exit", "recovery_restore", "role_grant", "role_grant_end",
	"schema_floor", "schema_migrations"}

// savedRows writes, for one machine of rel, the rows a saved version of it would have (§3.8): one in
// each table of versions. Nothing in this build writes them.
func savedRows(t *testing.T, tx *sql.Tx, cluster, machine, rel, frv string) {
	t.Helper()
	own := id.New(id.OwnText)
	mustExec(t, tx, `INSERT INTO own_text (id, cluster, document, embedded) VALUES ($1, $2, 'machine: {}', '[]')`, own, cluster)
	mustExec(t, tx, `INSERT INTO own_text_reference (own_text, cluster, name, kind, version, generation)
		VALUES ($1, $2, 'registry/x', 'string', 1, $3)`, own, cluster, "gen/"+cluster+"/"+id.New(id.Ingestion)+"/v1")
	mustExec(t, tx, `INSERT INTO release_own_text (release, cluster, own_text) VALUES ($1, $2, $3)`, rel, cluster, own)
	mustExec(t, tx, `INSERT INTO save_request (operation, cluster) SELECT operation, cluster FROM release WHERE id = $1`, rel)
	mustExec(t, tx, `INSERT INTO save_request_change (operation, cluster, change, revision, author)
		SELECT operation, cluster, $2, 1, published_by FROM release WHERE id = $1`, rel, id.New(id.Change))
	mustExec(t, tx, `INSERT INTO save_request_import (operation, cluster, machine, import_base_revision)
		SELECT r.operation, r.cluster, m.machine, m.import_base_revision FROM release r JOIN release_machine m ON m.release = r.id
		WHERE r.id = $1 AND m.machine = $2`, rel, machine)
	mustExec(t, tx, `INSERT INTO save_request_machine (operation, cluster, machine, not_compared)
		SELECT operation, cluster, $2, false FROM release WHERE id = $1`, rel, machine)
	mustExec(t, tx, `INSERT INTO version (release, cluster, made_by) VALUES ($1, $2, 'save')`, rel, cluster)
	mustExec(t, tx, `INSERT INTO version_text (release, cluster, place, own_text) VALUES ($1, $2, 'all', $3)`, rel, cluster, own)
	mustExec(t, tx, `INSERT INTO version_item (release, cluster, place, position, fragment_revision, fragment_owner,
		shown_name, machines) VALUES ($1, $2, 'all', 0, $3, 'library', 'shared-base', ARRAY[$4])`, rel, cluster, frv, machine)
	mustExec(t, tx, `INSERT INTO version_author (release, cluster, place, principal)
		SELECT id, cluster, 'all', published_by FROM release WHERE id = $1`, rel)
	mustExec(t, tx, `INSERT INTO version_machine (release, cluster, machine, text_order, result_text, not_compared)
		VALUES ($1, $2, $3, ARRAY[$4], $4, false)`, rel, cluster, machine, own)
	mustExec(t, tx, `UPDATE cluster SET save_draft = (SELECT draft FROM release WHERE id = $1) WHERE id = $2`, rel, cluster)
}

// fullCluster is a cluster in e's database with a record in every table a deletion removes from,
// whose library adoption is of the shared fragment (frg, frv). Its apply-config operation is
// unresolved, which a deletion warns of and does not refuse.
func fullCluster(t *testing.T, e *env, frg, frv string) *commitEnv {
	t.Helper()
	d := newDraftEnvOn(e, "")
	d.reproductions = true // a KV dependency status of the cluster's own generation path
	written := false
	d.releaseRows = func(tx *sql.Tx, rel string) { // written with its release
		if !written {
			written = true
			savedRows(t, tx, d.cluster, d.machine, rel, frv)
		}
	}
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
	exec(`INSERT INTO first_key_act (act, cluster, kind, replaced, ca_fingerprint, key_path, key_version, key_created_time,
		secrets_path, secrets_version, secrets_created_time, secrets_missing)
		VALUES ($1, $2, 'talosconfig', false, $3, 'access/talos-ca/' || $2, 1, now(), 'access/talos-secrets/' || $2, 1, now(), '{}')`,
		act(), cluster, strings.Repeat("a", 64))
	exec(`INSERT INTO talosconfig_handout (act, cluster, key_path, key_version, key_created_time, serial, not_after, lifetime_seconds)
		VALUES ($1, $2, 'access/talos-ca/' || $2, 1, now(), '1a', now() + interval '1 day', 86400)`, act(), cluster)
	exec(`INSERT INTO kubeconfig_handout (act, cluster, secrets_path, secrets_version, secrets_created_time, serial, not_after, lifetime_seconds)
		VALUES ($1, $2, 'access/talos-secrets/' || $2, 1, now(), '1b', now() + interval '1 day', 86400)`, act(), cluster)
	exec(`INSERT INTO waiting_change (id, cluster, act, place, machine, document, pointer, text, author, at, revision)
		VALUES ($1, $2, 'set', 'machine', $3, 'v1alpha1', '/machine/env', 'a', $4, now(), 1)`, id.New(id.Change), cluster, m, seed)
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
	exec(`INSERT INTO waiting_change_reference (change, name, kind, version, generation)
		SELECT id, 'registry/x', 'string', 1, $2 FROM waiting_change WHERE cluster = $1`, cluster, generation)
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

	// A grant that names the cluster: it stays, and gives no role there once the cluster is gone (§3.6).
	exec(`INSERT INTO role_grant (id, subject, role, installation, clusters, reason, granted_by, granted_role, epoch, at, act)
		VALUES ($1, $2, 'viewer', false, ARRAY[$3], 'test', $2, 'admin', $4, now(), $5)`, id.New(id.Grant), seed, cluster, epoch, act())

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
// On a newer release's schema that control is left out: this binary knows no row for its tables.
func TestClusterDeletion(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	db := e.db
	kept := newPlanEnvOn(newDraftEnvOn(e, "2"), "2", "machine:\n  type: worker\n", "machine:\n  type: controlplane\n")
	frv, frg := kept.sharedRows("shared-base", true, 1)
	e.signer() // seeds the second cluster's first-key act now, not when the first is observed
	before := dumped(t, db)
	p := fullCluster(t, e, frg, frv)
	full := dumped(t, db)
	for _, table := range tablesOf(t, db) {
		if !dbtest.FromTemplate() && !slices.Contains(neverDeleted, table) && !slices.Contains(added(before, full), table) {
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
	// What the deletion counts is what the dump lost, table by table: a kind missing from the list, or
	// counted wrong, fails here, and so does a row of the acts, grants or principals going.
	lost := map[string]int{}
	for row := range full {
		if !after[row] {
			table, _, _ := strings.Cut(row, " ")
			lost[table]++
		}
	}
	// Only these tables are deleted without a count of their own, as parts of another kind's record.
	uncounted := []string{"assignment_revision_fragment", "assignment_revision_profile", "attempt_response", "draft_entry",
		"draft_source_entry", "fragment_reference", "import_base_reference", "machine_state",
		"observation_start", "operation_classification", "own_text_reference", "plan_state", "profile_revision_fragment",
		"release_machine", "release_own_text", "release_source", "waiting_change_reference",
		"own_text", "save_request", "save_request_change", "save_request_import", "save_request_machine", "version",
		"version_author", "version_item", "version_machine", "version_text"}
	listed := map[string]bool{}
	for _, r := range deletedRecords {
		listed[r.table] = true
		if r.kind == "" {
			if !slices.Contains(uncounted, r.table) {
				t.Errorf("table %s is deleted with no kind of its own: a count the clients cannot show", r.table)
			}
			continue
		}
		if slices.Contains(uncounted, r.table) {
			t.Errorf("table %s has a kind and is listed as uncounted", r.table)
		}
		have := 0
		for _, c := range got.Records {
			if c.Kind == r.kind {
				have = int(c.Count)
			}
		}
		if have != lost[r.table] {
			t.Errorf("the deletion counts %d %s and the dump lost %d %s rows", have, r.kind, lost[r.table], r.table)
		}
	}
	for table, n := range lost {
		if !listed[table] {
			t.Errorf("%d %s rows are gone and the deletion does not list the table", n, table)
		}
	}
	for _, table := range []string{"act", "role_grant", "role_grant_end", "principal"} {
		if lost[table] != 0 {
			t.Errorf("%d %s rows are gone; a deletion keeps them", lost[table], table)
		}
	}
	if n := count(t, db, `SELECT count(*) FROM role_grant WHERE $1 = ANY (clusters)`, p.cluster); n != 1 {
		t.Errorf("%d grants name the deleted cluster; want the one that was made", n)
	}
	for row := range after {
		table, _, _ := strings.Cut(row, " ")
		if !before[row] && !slices.Contains([]string{"act", "cluster_deletion", "idempotency_record", "principal", "role_grant"}, table) {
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

func resourceKinds(rs []deletionResource) []string {
	out := []string{}
	for _, r := range rs {
		out = append(out, r.Kind)
	}
	return out
}

// publishing adds a publish operation in state of a new open draft of p's cluster.
func publishing(state string) func(*planEnv) {
	return func(p *planEnv) {
		owner, lease := any("run-1/4242/publish"), any("1 minute")
		gen := 1
		if state == "queued" {
			owner, lease, gen = nil, nil, 0
		}
		mustExec(p.t, p.db, `INSERT INTO operation (id, kind, state, epoch, owner, owner_gen, owner_epoch, lease_until, draft,
				draft_revision, created_by, created_by_kind, created_role, created_at)
			SELECT $1, 'publish', $2, epoch, $3, $4, CASE WHEN $3::text IS NULL THEN NULL ELSE epoch END, now() + $5::interval, $6, 1,
				$7, 'human', 'publisher', now() FROM installation_state`,
			id.New(id.Operation), state, owner, gen, lease, p.secondDraft("k-draft-refusal-0123456789"), p.seed)
	}
}

// PA §3.6 test 2, the refusals: each alone, in the preview and at the deletion, which changes
// nothing. The control is TestClusterDeletionWarns' plain cluster, deleted with no refusal.
func TestClusterDeletionRefuses(t *testing.T) {
	t.Parallel()
	ingesting := func(t *testing.T) (*env, string) {
		ie := newIngestEnv(t, options{})
		if rec := ie.do(ie.api, ingestCall(ie.human("h-importer"), key, ie.etag, ie.body(nil))); rec.Code != http.StatusAccepted {
			t.Fatalf("ingestion: %d %s", rec.Code, rec.Body)
		}
		return ie.env, ie.cluster
	}
	applying := func(states ...string) func(t *testing.T) (*env, string) {
		return func(t *testing.T) (*env, string) {
			ae := newAttemptEnv(t, "")
			if len(states) > 0 {
				ae.seedAttempt(t)
			}
			for _, s := range states {
				mustExec(t, ae.db, `UPDATE operation SET state = $2 WHERE id = $1`, ae.op, s)
			}
			return ae.env, ae.cluster
		}
	}
	published := func(state string) func(t *testing.T) (*env, string) {
		return func(t *testing.T) (*env, string) {
			p := newPlanEnv(t)
			publishing(state)(p)
			return p.env, p.cluster
		}
	}
	type refused struct {
		setup  func(t *testing.T) (*env, string)
		kind   string
		prefix id.Prefix // the kind of identifier the problem names
	}
	for name, c := range map[string]refused{
		"a publication queued":  {published("queued"), "publication", id.Operation},
		"a publication running": {published("running"), "publication", id.Operation},
		"an ingestion running":  {ingesting, "ingestion", id.Ingestion},
		"an ingestion paused": {func(t *testing.T) (*env, string) {
			e, cluster := ingesting(t)
			mustExec(t, e.db, `UPDATE staging_claim SET mode = 'encrypted', state = 'paused', review = 'pending', payload = '\x01',
				payload_digest = $1`, make([]byte, 32))
			return e, cluster
		}, "ingestion", id.Ingestion},
		"an operation committed": {applying(), "operation", id.Operation},
		"an operation sending":   {applying("sending"), "operation", id.Operation},
		"an operation verifying": {applying("sending", "verifying"), "operation", id.Operation},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, cluster := c.setup(t)
			admin := e.human("h-recovery")
			preview := decode[deletionPreviewBody](t, e.deletionPreview(admin, cluster), http.StatusOK)
			if got := resourceKinds(preview.Refusals); !slices.Equal(got, []string{c.kind}) {
				t.Fatalf("refusals %v, want %s", preview.Refusals, c.kind)
			}
			before := dumped(t, e.db)
			doc := wantProblem(t, e.deletion(admin, "k-delete-0123456789ab", cluster), http.StatusConflict, "conflict")
			named, _ := doc[c.kind].(string)
			if named != preview.Refusals[0].ID || id.MustHave(named, c.prefix) != nil {
				t.Errorf("problem %v does not name the %s %s, of kind %s", doc, c.kind, preview.Refusals[0].ID, c.prefix)
			}
			// The refused request changes nothing, an act and an idempotency record included; its
			// principal's first sign-in is its own short transaction.
			after := dumped(t, e.db)
			for _, table := range append(added(before, after), added(after, before)...) {
				if table != "principal" {
					t.Errorf("the refused deletion changed rows of %s", table)
				}
			}
		})
	}
}

// PA §3.6 test 2, the warnings: each alone is named by the preview and refuses nothing. The plain
// cluster is every case's control.
func TestClusterDeletionWarns(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		setup func(t *testing.T) (*env, string)
		want  []string
	}{
		"nothing": {func(t *testing.T) (*env, string) {
			p := newPlanEnv(t)
			return p.env, p.cluster
		}, []string{}},
		"a frozen machine": {func(t *testing.T) (*env, string) {
			p := newPlanEnv(t)
			mustExec(t, p.db, `UPDATE machine SET frozen = true WHERE id = $1`, p.machine)
			return p.env, p.cluster
		}, []string{"frozen-machine"}},
		"an unresolved operation": {func(t *testing.T) (*env, string) {
			ae := newAttemptEnv(t, "")
			mustExec(t, ae.db, `UPDATE operation SET state = 'unresolved' WHERE id = $1`, ae.op)
			return ae.env, ae.cluster
		}, []string{"unresolved-operation"}},
		"a waiting plan": {func(t *testing.T) (*env, string) {
			ce := newCommitEnv(t, "")
			return ce.env, ce.cluster
		}, []string{"waiting-plan"}},
		"open drift": {func(t *testing.T) (*env, string) {
			p := newPlanEnv(t)
			openDriftOn(t, p.db, p.machine)
			return p.env, p.cluster
		}, []string{"open-drift"}},
		"recovery mode": {func(t *testing.T) (*env, string) {
			p := newPlanEnv(t)
			mustExec(t, p.db, `UPDATE installation_state SET recovery_mode = true`)
			return p.env, p.cluster
		}, []string{"recovery-mode"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, cluster := c.setup(t)
			admin := e.human("h-recovery")
			preview := decode[deletionPreviewBody](t, e.deletionPreview(admin, cluster), http.StatusOK)
			if got := resourceKinds(preview.Warnings); !slices.Equal(got, c.want) || len(preview.Refusals) != 0 {
				t.Errorf("warnings %v, refusals %v; want warnings %v", preview.Warnings, preview.Refusals, c.want)
			}
			decode[clusterDeletionBody](t, e.deletion(admin, "k-delete-0123456789ab", cluster), http.StatusCreated)
		})
	}
}

// PA §3.6 test 4: a shared Transit key's dependency status, with its alert, stays while another
// cluster's release refers to it and goes with the last.
func TestClusterDeletionSharedKeyStatus(t *testing.T) {
	t.Parallel()
	e := newEnv(t, options{})
	var clusters []string
	var releases []string
	for _, tag := range []string{"", "2"} {
		// Every seeded release refers to the installation's one Transit key.
		p := newPlanEnvOn(newDraftEnvOn(e, tag), tag, "machine:\n  type: worker\n", "machine:\n  type: controlplane\n")
		clusters, releases = append(clusters, p.cluster), append(releases, p.target.rel)
	}
	if n := count(t, e.db, `SELECT count(*) FROM dependency_status WHERE provider = 'transit'`); n != 1 {
		t.Fatalf("%d Transit statuses, want the one both clusters refer to", n)
	}
	mustExec(t, e.db, `INSERT INTO dependency_alert (id, kind, dependency, provider, object, version, created, class, reason,
			releases, observed_from, epoch, recorded_at)
		SELECT $1, 'lost', s.id, s.provider, s.object, s.version, s.created, 'lost', 'trimmed', ARRAY[$2, $3], now(), i.epoch, now()
		FROM dependency_status s, installation_state i`, id.New(id.DependencyAlert), releases[0], releases[1])
	admin := e.human("h-recovery")
	// The API leaves a shared status's alert out of its own DELETE; the trigger must refuse it as well,
	// for a writer that does not: a deletion of the first cluster is refused the alert while the second
	// still refers to the key.
	tx, err := e.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, tx, `SELECT set_config($1, $2, true)`, migrate.DeletionSetting, clusters[0])
	var refused *pgconn.PgError
	if _, err := tx.Exec(`DELETE FROM dependency_alert`); !errors.As(err, &refused) || refused.Code != migrate.ImmutableSQLState {
		t.Errorf("a shared key's alert deleted by the first cluster's deletion: %v; want SQLSTATE %s", err, migrate.ImmutableSQLState)
	}
	_ = tx.Rollback()
	for i, want := range []int{1, 0} {
		decode[clusterDeletionBody](t, e.deletion(admin, fmt.Sprintf("k-delete-%d-0123456789", i), clusters[i]), http.StatusCreated)
		for _, table := range []string{"dependency_status", "dependency_alert"} {
			if n := count(t, e.db, `SELECT count(*) FROM `+table); n != want {
				t.Errorf("after deletion %d: %d %s rows, want %d", i+1, n, table, want)
			}
		}
	}
}

// PA §3.6 test 5: a failure before the commit leaves every row in place, and the request can be sent
// again.
func TestClusterDeletionFailedCommit(t *testing.T) {
	t.Parallel()
	p := newPlanEnv(t)
	admin := p.human("h-recovery")
	decode[deletionPreviewBody](t, p.deletionPreview(admin, p.cluster), http.StatusOK)
	var failed atomic.Bool
	failing := p.build(options{beforeCommit: func(int) error {
		if failed.CompareAndSwap(false, true) {
			return errors.New("injected")
		}
		return nil
	}})
	c := call{method: "POST", path: prefix + "/clusters/" + p.cluster + "/deletions", token: admin, key: "k-delete-0123456789ab"}
	before := dumped(t, p.db)
	if rec := p.do(failing, c); rec.Code != http.StatusInternalServerError {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	// The admitted request refreshes its principal's display in its own transaction (§10).
	unchanged := []string{"principal"}
	after := dumped(t, p.db)
	for _, table := range append(added(before, after), added(after, before)...) {
		if !slices.Contains(unchanged, table) {
			t.Errorf("the failed deletion changed rows of %s", table)
		}
	}
	decode[clusterDeletionBody](t, p.do(failing, c), http.StatusCreated)
}

// gate stops the first transaction that calls hold until open is called.
type gate struct {
	once, opening   sync.Once
	reached, opened chan struct{}
}

func newGate() *gate { return &gate{reached: make(chan struct{}), opened: make(chan struct{})} }

func (g *gate) hold() {
	g.once.Do(func() {
		close(g.reached)
		<-g.opened
	})
}

func (g *gate) open() { g.opening.Do(func() { close(g.opened) }) }

func (g *gate) commit(tx *sql.Tx) error {
	g.hold()
	return tx.Commit()
}

// raceBound is how long a race waits for a step that should be immediate.
const raceBound = 20 * time.Second

// raceRun runs run and returns a channel closed when it has ended.
func raceRun(run func()) <-chan struct{} {
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		run()
	}()
	return ended
}

func await(t *testing.T, what string, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(raceBound):
		t.Fatalf("no %s within %s", what, raceBound)
	}
}

// heldFirst runs first until g holds it; the gate is opened when the test ends, however it ends.
func heldFirst(t *testing.T, g *gate, first func()) <-chan struct{} {
	t.Helper()
	ended := raceRun(first)
	t.Cleanup(func() {
		g.open()
		<-ended
	})
	select {
	case <-g.reached:
	case <-ended:
		t.Fatal("the first request ended before it was held")
	case <-time.After(raceBound):
		t.Fatalf("the first request was not held within %s", raceBound)
	}
	return ended
}

// raceHeld runs first until g holds it, then second until it waits on a lock of first's, then opens
// g, and returns when both have ended.
func raceHeld(t *testing.T, db *sql.DB, g *gate, first, second func()) {
	t.Helper()
	firstEnded := heldFirst(t, g, first)
	secondEnded := raceRun(second)
	dbtest.WaitForLockWait(t, db)
	g.open()
	await(t, "end of the first request", firstEnded)
	await(t, "end of the second request", secondEnded)
}

// publicationCall is a request to publish a new open draft of p's cluster.
func publicationCall(p *planEnv) call {
	p.t.Helper()
	d := p.secondDraft("k-draft-race-0123456789ab")
	rec := p.do(p.api, call{method: "GET", path: prefix + "/drafts/" + d, token: p.human("h-author")})
	const once = "k-publish-race-0123456789" // apart from its field, or the bundle's secret scan reads a credential
	return call{method: "POST", path: prefix + "/drafts/" + d + "/publications", token: p.robot, key: once,
		ifMatch: rec.Header().Get("ETag"), body: `{}`}
}

// PA §3.6 test 6: a deletion raced against a publication, a commitment, an attempt and an ingestion
// start: one of the two is refused and nothing is left half done. The control is the publication
// against a deletion that holds the installation state FOR SHARE only, where neither is refused.
func TestClusterDeletionRaces(t *testing.T) {
	t.Parallel()
	const k = "k-delete-race-0123456789"
	// deletedFirst holds a deletion after its refusals are read, and runs writer against it.
	deletedFirst := func(t *testing.T, e *env, cluster string, writer func()) {
		t.Helper()
		g := newGate()
		d := e.build(options{deletionRead: g.hold})
		admin := e.human("h-recovery")
		raceHeld(t, e.db, g, func() {
			decode[clusterDeletionBody](t, e.do(d, call{method: "POST", path: prefix + "/clusters/" + cluster + "/deletions",
				token: admin, key: k}), http.StatusCreated)
		}, writer)
	}
	// writtenFirst holds a writer before its commit, and runs a deletion against it, refused for kind.
	writtenFirst := func(t *testing.T, e *env, cluster, kind string, g *gate, writer func()) {
		t.Helper()
		admin := e.human("h-recovery")
		raceHeld(t, e.db, g, writer, func() {
			doc := wantProblem(t, e.deletion(admin, k, cluster), http.StatusConflict, "conflict")
			if doc[kind] == nil {
				t.Errorf("refused %v, want for the %s", doc, kind)
			}
		})
	}
	t.Run("publication", func(t *testing.T) {
		t.Parallel()
		p := newPlanEnv(t)
		c := publicationCall(p)
		publisher := p.publisherAs("run-1/1/race", options{})
		deletedFirst(t, p.env, p.cluster, func() { wantProblem(t, p.do(publisher, c), http.StatusNotFound, "not-found") })

		w := newPlanEnv(t)
		c = publicationCall(w)
		g := newGate()
		held := w.publisherAs("run-1/1/race", options{commit: g.commit})
		writtenFirst(t, w.env, w.cluster, "publication", g, func() {
			if rec := w.do(held, c); rec.Code != http.StatusAccepted {
				t.Errorf("publication: %d %s", rec.Code, rec.Body)
			}
		})
	})
	t.Run("ingestion start", func(t *testing.T) {
		t.Parallel()
		ie := newIngestEnv(t, options{})
		c := ingestCall(ie.human("h-importer"), key, ie.etag, ie.body(nil))
		deletedFirst(t, ie.env, ie.cluster, func() { wantProblem(t, ie.do(ie.api, c), http.StatusNotFound, "not-found") })

		w := newIngestEnv(t, options{})
		c = ingestCall(w.human("h-importer"), key, w.etag, w.body(nil))
		g := newGate()
		o := w.captured
		o.commit = g.commit
		held := w.build(o)
		writtenFirst(t, w.env, w.cluster, "ingestion", g, func() {
			if rec := w.do(held, c); rec.Code != http.StatusAccepted {
				t.Errorf("ingestion: %d %s", rec.Code, rec.Body)
			}
		})
	})
	t.Run("commitment", func(t *testing.T) {
		t.Parallel()
		ce := newCommitEnv(t, "")
		ce.ready(t)
		deletedFirst(t, ce.env, ce.cluster, func() {
			if r, err := ce.a.commitPlan(context.Background(), ce.pid); err == nil {
				t.Errorf("committed %+v after the deletion", r)
			}
		})

		// The controller that commits is the one that recorded the evidence, so it is held from the
		// start and its gate is armed only once the plan is ready.
		w := newCommitEnv(t, "")
		g := newGate()
		var armed atomic.Bool
		w.a = observer(t, w.env, &fakeExecutor{}, options{commit: func(tx *sql.Tx) error {
			if armed.Load() {
				g.hold()
			}
			return tx.Commit()
		}})
		w.ready(t)
		armed.Store(true)
		writtenFirst(t, w.env, w.cluster, "operation", g, func() {
			if _, err := w.a.commitPlan(context.Background(), w.pid); err != nil {
				t.Errorf("commitment: %v", err)
			}
		})
	})
	t.Run("attempt", func(t *testing.T) {
		t.Parallel()
		g := newGate()
		ae, armed := hookedAttemptEnv(t, func(_ *attemptEnv, tx *sql.Tx) error {
			g.hold()
			return tx.Commit()
		})
		armed.Store(true)
		writtenFirst(t, ae.env, ae.cluster, "operation", g, func() {
			if _, err := ae.a.recordAttempt(context.Background(), ae.op, 1); err != nil {
				t.Errorf("attempt: %v", err)
			}
		})
	})
	t.Run("control", func(t *testing.T) {
		t.Parallel()
		p := newPlanEnv(t)
		c := publicationCall(p)
		g := newGate()
		shared := p.build(options{deletionRead: g.hold, shareDelete: true})
		publisher := p.publisherAs("run-1/1/race", options{})
		admin := p.human("h-recovery")
		var deleted, published *httptest.ResponseRecorder
		ended := heldFirst(t, g, func() {
			deleted = p.do(shared, call{method: "POST", path: prefix + "/clusters/" + p.cluster + "/deletions", token: admin, key: k})
		})
		await(t, "publication beside a sharing deletion", raceRun(func() { published = p.do(publisher, c) }))
		g.open()
		await(t, "end of the sharing deletion", ended)
		// Neither is refused: the publication is accepted after the refusals were read, and the
		// deletion then removes the queued operation it never saw.
		if published.Code != http.StatusAccepted || deleted.Code != http.StatusCreated {
			t.Errorf("sharing deletion: publication %d, deletion %d %s; want both admitted", published.Code, deleted.Code, deleted.Body)
		}
	})
}

// PA §3.4, §3.6: a first key whose provider write lands while a deletion commits fails on its own
// transaction, and answers as for a cluster that does not exist, saying a key may have been stored;
// the remedy "read talos-access and supply again" is wrong for a cluster that is gone. The control is
// the same supply with no deletion, which stores the key and answers 200.
func TestClusterDeletionRacesAFirstKey(t *testing.T) {
	t.Parallel()
	supply := func(t *testing.T, f *firstKeyEnv, k string) *httptest.ResponseRecorder {
		t.Helper()
		ca := newTalosCA(t)
		n, _ := trustingNode(t, ca)
		return f.do(f.api, firstKeyCall(f.author, k, f.cluster, "machine-config", controlPlaneConfig(ca), n.Endpoint))
	}
	t.Run("control", func(t *testing.T) {
		t.Parallel()
		f := newFirstKeyEnv(t, true)
		decode[firstKeyBody](t, supply(t, f, "k-fk-control-0123456789"), http.StatusOK)
	})
	t.Run("deleted", func(t *testing.T) {
		t.Parallel()
		f := newFirstKeyEnv(t, true)
		admin := f.human("h-recovery")
		var deleted atomic.Pointer[httptest.ResponseRecorder]
		// The deletion commits after the supply read the cluster and before its write's transaction.
		f.kv.before = func(method, _ string) {
			if method == http.MethodPost && deleted.Load() == nil {
				deleted.Store(f.deletion(admin, "k-delete-fk-0123456789", f.cluster))
			}
		}
		doc := wantProblem(t, supply(t, f, "k-fk-deleted-0123456789"), http.StatusNotFound, "not-found")
		if d := deleted.Load(); d == nil || d.Code != http.StatusCreated {
			t.Fatalf("the deletion: %v", d)
		}
		detail, _ := doc["detail"].(string)
		if !strings.Contains(detail, "may have been stored") || strings.Contains(detail, "supply again") || strings.Contains(detail, "nothing was stored") {
			t.Errorf("the detail is %q", detail)
		}
		if doc[keyMayBeStored] != true {
			t.Errorf("the problem lacks %s: %v", keyMayBeStored, doc)
		}
		if ver, _ := f.kv.latest(f.path); ver != 1 {
			t.Errorf("the key is at version %d; the provider write precedes the transaction", ver)
		}
	})
}

// PA §3.6: a draft update whose generation lands in the provider while a deletion commits fails on its
// own transaction, because the deletion removed its claim. It answers as for a cluster that does not
// exist and says its generation may remain in the provider, not that nothing was committed by a server
// failure. The control is the same update with no deletion, which answers 200.
func TestClusterDeletionRacesADraftUpdate(t *testing.T) {
	t.Parallel()
	put := func(ie *ingestEnv, k string) *httptest.ResponseRecorder {
		return ie.putFragment("registries", fragmentPut(t, "cluster", labelDoc, []string{labelMark}, nil), ie.etag, k)
	}
	t.Run("control", func(t *testing.T) {
		t.Parallel()
		ie := newFragmentEnv(t, options{})
		ie.fragmentOK(t, put(ie, "k-frag-control-0123456789"))
	})
	// A generation that fails with no deletion keeps its answer and its abandonment: the 404 is the deletion's alone.
	t.Run("an ordinary failure", func(t *testing.T) {
		t.Parallel()
		ie := newFragmentEnv(t, options{})
		ie.f.onCreate = func(context.Context, int) error { return errors.New("the provider failed") }
		rec := put(ie, "k-frag-failed-0123456789")
		doc := wantProblem(t, rec, http.StatusInternalServerError, "internal-error")
		if detail, _ := doc["detail"].(string); strings.Contains(detail, "no such cluster") || strings.Contains(detail, "may remain") {
			t.Errorf("an ordinary failure answered %q, a deletion's detail", detail)
		}
		if n := count(t, ie.db, `SELECT count(*) FROM staging_claim WHERE cluster = $1 AND state = 'abandoned'`, ie.cluster); n != 1 {
			t.Errorf("%d abandoned claims after an ordinary failure, want 1", n)
		}
	})
	// The generation fails for its own reason and a deletion commits after the abandonment, before the claim
	// is read: the request answers the deletion's 404, not the failure's 500. The claim is read after the
	// abandonment for this case; read before it, the deletion would be missed.
	t.Run("deleted between the failure and the abandonment", func(t *testing.T) {
		t.Parallel()
		ie := setupIngestEnv(t)
		admin := ie.human("h-recovery")
		var failed, hooked atomic.Bool
		var deleted atomic.Pointer[httptest.ResponseRecorder]
		// The first commit after the generation failed is the abandonment's: the deletion follows it at once,
		// before the request reads its claim.
		ie.api = ie.build(options{commit: func(tx *sql.Tx) error {
			err := tx.Commit()
			if err == nil && failed.Load() && hooked.CompareAndSwap(false, true) {
				deleted.Store(ie.deletion(admin, "k-delete-failed-0123456789", ie.cluster))
			}
			return err
		}})
		ie.f.onCreate = func(context.Context, int) error {
			failed.Store(true)
			return errors.New("the provider failed")
		}
		doc := wantProblem(t, put(ie, "k-frag-failed-del-0123456789"), http.StatusNotFound, "not-found")
		if d := deleted.Load(); d == nil || d.Code != http.StatusCreated {
			t.Fatalf("the deletion: %v", d)
		}
		if detail, _ := doc["detail"].(string); !strings.Contains(detail, "no such cluster") || !strings.Contains(detail, "may remain") {
			t.Errorf("the detail is %q", detail)
		}
	})
	// The deletion commits while a generation is being written: the claim's heartbeat meets the fence first and
	// cancels the write, so the ingestion fails before the request's transaction. It answers the same.
	t.Run("deleted in flight", func(t *testing.T) {
		t.Parallel()
		ie := setupIngestEnv(t)
		ie.d.timers.Heartbeat = 20 * time.Millisecond
		ie.api = ie.build(options{})
		admin := ie.human("h-recovery")
		var deleted atomic.Pointer[httptest.ResponseRecorder]
		var cancelled atomic.Bool
		ie.f.onCreate = func(ctx context.Context, _ int) error {
			if deleted.Load() == nil {
				deleted.Store(ie.deletion(admin, "k-delete-flight-0123456789", ie.cluster))
			}
			select {
			case <-ctx.Done():
				cancelled.Store(true)
				return ctx.Err()
			case <-time.After(raceBound):
				return errors.New("the heartbeat never cancelled the write")
			}
		}
		doc := wantProblem(t, put(ie, "k-frag-flight-0123456789"), http.StatusNotFound, "not-found")
		if d := deleted.Load(); d == nil || d.Code != http.StatusCreated {
			t.Fatalf("the deletion: %v", d)
		}
		if !cancelled.Load() {
			t.Error("the write was not cancelled by the claim's heartbeat: the case did not reach the branch it is for")
		}
		if detail, _ := doc["detail"].(string); !strings.Contains(detail, "no such cluster") || !strings.Contains(detail, "may remain") {
			t.Errorf("the detail is %q", detail)
		}
	})
	t.Run("deleted", func(t *testing.T) {
		t.Parallel()
		ie := newFragmentEnv(t, options{})
		admin := ie.human("h-recovery")
		var deleted atomic.Pointer[httptest.ResponseRecorder]
		// The deletion commits after the document was ingested and before the request's transaction.
		ie.f.onCreate = func(context.Context, int) error {
			if deleted.Load() == nil {
				deleted.Store(ie.deletion(admin, "k-delete-frag-0123456789", ie.cluster))
			}
			return nil
		}
		doc := wantProblem(t, put(ie, "k-frag-deleted-0123456789"), http.StatusNotFound, "not-found")
		if d := deleted.Load(); d == nil || d.Code != http.StatusCreated {
			t.Fatalf("the deletion: %v", d)
		}
		detail, _ := doc["detail"].(string)
		if !strings.Contains(detail, "no such cluster") || !strings.Contains(detail, "may remain") || strings.Contains(detail, "nothing of the request") {
			t.Errorf("the detail is %q", detail)
		}
	})
}

// A loop drops its work on a machine or operation a deletion removed, and reports it on one that
// is there.
func TestClusterDeletionLoopsDropTheRow(t *testing.T) {
	t.Parallel()
	ae := newAttemptEnv(t, "")
	mustExec(t, ae.db, `UPDATE operation SET state = 'unresolved' WHERE id = $1`, ae.op)
	ctx := t.Context()
	// The failure a loop meets is the real one: an observation of a machine that is there or is gone.
	_, before := ae.a.observe(ctx, ae.machine, observeFor{purpose: "drift"})
	injected := errors.New("injected")
	if ae.a.gone(ctx, injected, "machine", ae.machine) || ae.a.gone(ctx, injected, "operation", ae.op) || ae.a.gone(ctx, before, "machine", ae.machine) {
		t.Error("work on a row that is there reads as dropped")
	}
	decode[clusterDeletionBody](t, ae.deletion(ae.human("h-recovery"), "k-delete-0123456789ab", ae.cluster), http.StatusCreated)
	_, after := ae.a.observe(ctx, ae.machine, observeFor{purpose: "drift"})
	if after == nil || !ae.a.gone(ctx, after, "machine", ae.machine) || !ae.a.gone(ctx, injected, "operation", ae.op) {
		t.Errorf("work on a deleted row is not dropped: %v", after)
	}
	if ae.a.gone(ctx, errNotController, "machine", ae.machine) || ae.a.gone(ctx, nil, "machine", ae.machine) {
		t.Error("a superseded controller, or no error, reads as dropped")
	}
}

// PA §3.6, §3.2.1: the replay of a plan of a deleted machine does not show the diff a hidden stored
// copy withheld before the deletion took the hide.
func TestClusterDeletionKeepsAHiddenDiffWithheld(t *testing.T) {
	t.Parallel()
	p := newPlanEnv(t)
	publisher := p.human("h-publisher")
	body := applyBody(p.target.rel, p.machine, "")
	made := decode[planBody](t, p.plan(publisher, "k-plan-before-012345", body), http.StatusCreated)
	if made.Evidence.Diff.Unified == "" {
		t.Fatal("control: the plan has no diff to withhold")
	}
	p.hide(p.applied.ibr)
	decode[clusterDeletionBody](t, p.deletion(p.human("h-recovery"), "k-delete-0123456789ab", p.cluster), http.StatusCreated)
	rec := p.plan(publisher, "k-plan-before-012345", body)
	m := decode[map[string]any](t, rec, http.StatusCreated)
	ev, _ := m["evidence"].(map[string]any)
	diff, _ := ev["diff"].(map[string]any)
	if rec.Header().Get("Idempotent-Replayed") != "true" || diff["withheld"] != true || diff["withheldReason"] != "hidden" || diff["unified"] != "" {
		t.Errorf("replay after the deletion: %s %v", rec.Header().Get("Idempotent-Replayed"), diff)
	}
}

// PA §3.6: the preview names a plan as waiting where the plan reads proposed or approved, so a plan
// whose approver was revoked, which reads revoked, is no warning. The first reading is the control.
func TestClusterDeletionPreviewReadsPlansAsTheyRead(t *testing.T) {
	t.Parallel()
	ce := newCommitEnv(t, "")
	ce.approveIt(t)
	admin := ce.human("h-recovery")
	waiting := func() []string {
		return resourceKinds(decode[deletionPreviewBody](t, ce.deletionPreview(admin, ce.cluster), http.StatusOK).Warnings)
	}
	if got := waiting(); !slices.Equal(got, []string{"waiting-plan"}) {
		t.Fatalf("control: warnings %v with an approved plan", got)
	}
	body := `{"identity":"` + ce.principalOf("h-approver") + `","reason":"left"}`
	revocationOf(t, revoke(ce.env, admin, "k-revoke-approver-0123456789", body))
	if got := waiting(); len(got) != 0 {
		t.Errorf("warnings %v for a plan that reads revoked", got)
	}
}

// PA §3.6 test 7: the provider receives no request from a preview or a deletion. The control is the
// ingestion before them, whose requests the same count sees.
func TestClusterDeletionAsksNoProvider(t *testing.T) {
	t.Parallel()
	ie := newIngestEnv(t, options{})
	asked := func() int {
		ie.f.mu.Lock()
		defer ie.f.mu.Unlock()
		return len(ie.f.versions) + ie.f.calls + ie.f.decrypts + ie.f.encrypts
	}
	author := ie.human("h-importer")
	if rec := ie.do(ie.api, ingestCall(author, key, ie.etag, ie.body(nil))); rec.Code != http.StatusAccepted {
		t.Fatalf("ingestion: %d %s", rec.Code, rec.Body)
	}
	claim := ie.runs()[0].claim.ID
	if rec := ie.do(ie.api, abandonCall(author, "k-abandon-0123456789ab", claim)); rec.Code >= 300 {
		t.Fatalf("abandonment: %d %s", rec.Code, rec.Body)
	}
	before := asked()
	if before == 0 {
		t.Fatal("the ingestion asked the provider nothing: the count proves nothing")
	}
	admin := ie.human("h-recovery")
	decode[deletionPreviewBody](t, ie.deletionPreview(admin, ie.cluster), http.StatusOK)
	decode[clusterDeletionBody](t, ie.deletion(admin, "k-delete-0123456789ab", ie.cluster), http.StatusCreated)
	if n := asked(); n != before {
		t.Errorf("%d provider requests from a preview and a deletion", n-before)
	}
}

// PA §3.6 test 8: only an admin who is a person deletes: every role below is refused, and a service
// with publisher and every permission.
func TestClusterDeletionRoles(t *testing.T) {
	t.Parallel()
	p := newPlanEnv(t)
	all, err := auth.NewStore(p.db, p.cfg).Issue(t.Context(), "deleter", []auth.Role{auth.Publisher},
		[]auth.Permission{auth.Inventory, auth.FirstKey, auth.KeyReplacement}, auth.DefaultExpiry, "h-all", "h-all")
	if err != nil {
		t.Fatal(err)
	}
	for name, token := range map[string]string{"viewer": p.human("h-viewer"), "author": p.human("h-author"),
		"publisher": p.human("h-publisher"), "warden": p.human("h-approver"), "a service": all.Token} {
		wantProblem(t, p.deletionPreview(token, p.cluster), http.StatusForbidden, "forbidden")
		wantProblem(t, p.deletion(token, "k-delete-"+strings.ReplaceAll(name, " ", "-")+"-0123456789", p.cluster),
			http.StatusForbidden, "forbidden")
	}
	decode[clusterDeletionBody](t, p.deletion(p.human("h-recovery"), "k-delete-0123456789ab", p.cluster), http.StatusCreated)
}
