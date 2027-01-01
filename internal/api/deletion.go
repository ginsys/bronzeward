package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/migrate"
)

// deletedRecord is the rows of one table a cluster's deletion removes (persistence-api.md §3.6).
// The preview counts them and the deletion deletes them, by the same clause.
type deletedRecord struct {
	// kind names what a person reads the number of; empty for rows that are part of another kind's
	// record, which are deleted and not counted.
	kind, table string
	// where selects the cluster's rows. $1 is the cluster, or, with statuses, the comma-separated
	// identifiers of the dependency statuses no other cluster's dependency record refers to.
	where    string
	statuses bool
}

const (
	ofCluster  = `cluster = $1`
	ofMachines = `machine IN (SELECT id FROM machine WHERE cluster = $1)`
	ofPlans    = `plan IN (SELECT id FROM plan WHERE cluster = $1)`
	// An apply-config or adopt operation names its cluster; a publish or ingest one, through its draft.
	operationsOf  = `SELECT o.id FROM operation o LEFT JOIN draft d ON d.id = o.draft WHERE coalesce(o.cluster, d.cluster) = $1`
	releasesOf    = `release IN (SELECT id FROM release WHERE cluster = $1)`
	importBasesOf = `SELECT id FROM import_base_revision WHERE machine IN (SELECT id FROM machine WHERE cluster = $1)`
)

// deletedRecords are deleted in this order: a row goes before the rows its trigger's rule and its
// own clause read (0001_schema.sql, "Cluster deletion"). The foreign keys are deferred, so they set
// no order.
var deletedRecords = []deletedRecord{
	// The alerts of a status go first: their trigger admits one while a dependency record of this
	// cluster still names its version and no other cluster's does (0001_schema.sql).
	{kind: "dependency-alert", table: "dependency_alert", where: `dependency = ANY(string_to_array($1, ','))`, statuses: true},
	{kind: "operation-event", table: "operation_event", where: `operation IN (` + operationsOf + `)`},
	{kind: "idempotency-record", table: "idempotency_record", where: `operation_id IN (` + operationsOf + `)`},
	{kind: "dependency", table: "dependency", where: releasesOf},
	{kind: "dependency-status", table: "dependency_status", where: `id = ANY(string_to_array($1, ','))`, statuses: true},
	{table: "plan_state", where: ofPlans},
	{kind: "approval-rule-end", table: "approval_rule_end", where: `rule IN (SELECT id FROM approval_rule WHERE cluster = $1)`},
	{kind: "approval-rule", table: "approval_rule", where: ofCluster},
	{kind: "attempt-accounting", table: "attempt_accounting", where: ofMachines},
	{table: "attempt_response", where: ofMachines},
	{kind: "attempt", table: "attempt", where: ofMachines},
	{table: "operation_classification", where: ofMachines},
	{kind: "adoption-record", table: "adoption_record", where: ofCluster},
	{kind: "plan-cancellation", table: "plan_cancellation", where: ofMachines},
	{kind: "approval-revocation", table: "approval_revocation", where: ofMachines},
	{kind: "apply-start", table: "apply_start", where: ofMachines},
	{kind: "approval", table: "approval", where: ofMachines},
	{kind: "plan", table: "plan", where: ofCluster},
	{kind: "scope-accounting", table: "scope_accounting", where: ofMachines},
	{kind: "scope-release", table: "scope_release", where: ofMachines},
	{kind: "drift-record", table: "drift_record", where: ofMachines},
	{kind: "observation", table: "observation", where: ofMachines},
	{table: "observation_start", where: ofMachines},
	{kind: "freeze", table: "machine_freeze", where: ofMachines},
	{kind: "endpoint-change", table: "machine_endpoint_change", where: ofMachines},
	{kind: "timeline-entry", table: "machine_event", where: ofMachines},
	{table: "machine_state", where: ofMachines},
	{kind: "import-copy-hide", table: "import_copy_hide", where: `revision IN (` + importBasesOf + `)`},
	{table: "import_base_reference", where: `revision IN (` + importBasesOf + `)`},
	{kind: "import-base", table: "import_base_revision", where: ofMachines},
	{table: "version_machine", where: ofCluster},
	{table: "version_author", where: ofCluster},
	{table: "version_item", where: ofCluster},
	{table: "version_text", where: ofCluster},
	{table: "version", where: ofCluster},
	{table: "save_request_machine", where: ofCluster},
	{table: "save_request_import", where: ofCluster},
	{table: "save_request_change", where: ofCluster},
	{table: "save_request", where: ofCluster},
	{table: "release_own_text", where: ofCluster},
	{table: "own_text_reference", where: ofCluster},
	{table: "own_text", where: ofCluster},
	{table: "release_machine", where: ofCluster},
	{table: "release_source", where: ofCluster},
	{kind: "release", table: "release", where: ofCluster},
	{kind: "operation", table: "operation", where: `id IN (` + operationsOf + `)`},
	{kind: "staging-claim", table: "staging_claim", where: ofCluster},
	{table: "draft_entry", where: ofCluster},
	{table: "draft_source_entry", where: ofCluster},
	{kind: "draft", table: "draft", where: ofCluster},
	{kind: "library-adoption", table: "library_adoption", where: ofCluster},
	{kind: "fragment", table: "fragment", where: ofCluster},
	{kind: "profile", table: "profile", where: ofCluster},
	{kind: "assignment", table: "assignment", where: ofCluster},
	{table: "fragment_reference", where: `revision IN (SELECT id FROM fragment_revision WHERE cluster = $1)`},
	{table: "profile_revision_fragment", where: `revision IN (SELECT id FROM profile_revision WHERE cluster = $1)`},
	{table: "assignment_revision_profile", where: `revision IN (SELECT id FROM assignment_revision WHERE cluster = $1)`},
	{table: "assignment_revision_fragment", where: `revision IN (SELECT id FROM assignment_revision WHERE cluster = $1)`},
	{kind: "fragment-revision", table: "fragment_revision", where: ofCluster},
	{kind: "profile-revision", table: "profile_revision", where: ofCluster},
	{kind: "assignment-revision", table: "assignment_revision", where: ofCluster},
	{kind: "first-key-act", table: "first_key_act", where: ofCluster},
	{kind: "talosconfig-handout", table: "talosconfig_handout", where: ofCluster},
	{kind: "kubeconfig-handout", table: "kubeconfig_handout", where: ofCluster},
	{table: "waiting_change_reference", where: `change IN (SELECT id FROM waiting_change WHERE cluster = $1)`},
	{kind: "waiting-change", table: "waiting_change", where: ofCluster},
	{kind: "machine", table: "machine", where: ofCluster},
	{kind: "cluster", table: "cluster", where: `id = $1`},
}

// deletionStays are what a cluster's deletion keeps (§3.6), as codes the clients say in words.
var deletionStays = []string{"shared-library", "acts", "people-and-grants", "other-idempotency-records", "recovery-and-monitor-records"}

// leftInProvider are the provider places a deletion names and leaves: the cluster's imported
// secrets and its Talos signing key (§6.4, §3.3). Bronzeward removes no provider object.
func leftInProvider(cluster string) []string {
	return []string{"secret/data/gen/" + cluster + "/", "secret/data/access/talos-ca/" + cluster,
		"secret/data/access/talos-secrets/" + cluster}
}

type deletedMachine struct {
	ID   string  `json:"id"`
	Name *string `json:"name"`
}

type deletedCount struct {
	Kind  string `json:"kind"`
	Count int64  `json:"count"`
}

// deletionResource is one thing that refuses a deletion, or one it only warns of: its kind, the
// resource's identifier, if it has one, and the machine it concerns, if one.
type deletionResource struct {
	Kind    string `json:"kind"`
	ID      string `json:"id,omitempty"`
	Machine string `json:"machine,omitempty"`
}

type deletedCluster struct {
	Cluster        string           `json:"cluster"`
	Name           string           `json:"name"`
	Endpoint       string           `json:"endpoint"`
	TalosClusterID string           `json:"talosClusterId"`
	Machines       []deletedMachine `json:"machines"`
	Records        []deletedCount   `json:"records"`
	Left           []string         `json:"left"`
}

type deletionPreviewBody struct {
	deletedCluster
	Stays    []string           `json:"stays"`
	Refusals []deletionResource `json:"refusals"`
	Warnings []deletionResource `json:"warnings"`
}

type clusterDeletionBody struct {
	ID string `json:"id"`
	deletedCluster
	By    string    `json:"by"`
	Role  string    `json:"role"`
	Epoch string    `json:"epoch"`
	At    time.Time `json:"at"`
}

func clusterDeletion() effectRoute {
	return effectRoute{action: "cluster.delete", input: func() input { return &noBody{} }, effect: deleteCluster}
}

// deletedClusterRows reads the cluster and its machines, locked FOR UPDATE where lock is set, and
// the dependency statuses only its releases refer to.
func deletedClusterRows(ctx context.Context, tx *sql.Tx, cluster string, lock bool) (deletedCluster, string, error) {
	c := deletedCluster{Cluster: cluster, Machines: []deletedMachine{}, Records: []deletedCount{}, Left: leftInProvider(cluster)}
	forUpdate := ""
	if lock {
		forUpdate = ` FOR UPDATE`
	}
	err := tx.QueryRowContext(ctx, `SELECT name, endpoint, talos_cluster_id FROM cluster WHERE id = $1`+forUpdate, cluster).
		Scan(&c.Name, &c.Endpoint, &c.TalosClusterID)
	if errors.Is(err, sql.ErrNoRows) {
		return c, "", refuse(http.StatusNotFound, "not-found", "no such cluster")
	}
	if err != nil {
		return c, "", err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, name FROM machine WHERE cluster = $1 ORDER BY id`+forUpdate, cluster)
	if err != nil {
		return c, "", err
	}
	defer rows.Close()
	for rows.Next() {
		var m deletedMachine
		if err := rows.Scan(&m.ID, &m.Name); err != nil {
			return c, "", err
		}
		c.Machines = append(c.Machines, m)
	}
	if err := rows.Err(); err != nil {
		return c, "", err
	}
	// The statuses this cluster refers to are locked, the shared ones too, so a monitor pass records
	// no alert naming a release that is being deleted (dependency monitor §6.1 step 5).
	const referred = `FROM dependency_status s WHERE EXISTS (SELECT FROM dependency d JOIN release r ON r.id = d.release
		WHERE r.cluster = $1 AND d.provider = s.provider AND d.object = s.object AND d.version = s.version AND d.created = s.created)`
	if lock {
		if _, err := tx.ExecContext(ctx, `SELECT s.id `+referred+` ORDER BY s.id FOR UPDATE`, cluster); err != nil {
			return c, "", err
		}
	}
	var only string
	err = tx.QueryRowContext(ctx, `SELECT coalesce(string_agg(s.id, ',' ORDER BY s.id), '') `+referred+`
		AND NOT EXISTS (SELECT FROM dependency d JOIN release r ON r.id = d.release
			WHERE r.cluster <> $1 AND d.provider = s.provider AND d.object = s.object AND d.version = s.version AND d.created = s.created)`,
		cluster).Scan(&only)
	return c, only, err
}

// runningWork is what refuses the deletion (§3.6): a publication queued or running, an ingestion
// running or paused, and an operation committed, sending or verifying.
func runningWork(ctx context.Context, tx *sql.Tx, cluster string) ([]deletionResource, error) {
	return deletionResources(ctx, tx, `SELECT 'publication', o.id, '' FROM operation o JOIN draft d ON d.id = o.draft
			WHERE d.cluster = $1 AND o.kind = 'publish' AND o.state IN ('queued', 'running')
		UNION ALL SELECT 'ingestion', o.ingestion, '' FROM operation o JOIN draft d ON d.id = o.draft
			WHERE d.cluster = $1 AND o.kind = 'ingest' AND o.state = 'running'
		UNION ALL SELECT 'operation', id, machine FROM operation
			WHERE cluster = $1 AND kind = 'apply-config' AND state IN ('committed', 'sending', 'verifying')
		ORDER BY 1, 2`, cluster)
}

// deletionWarnings is what a deletion names and does not refuse (§3.6).
func deletionWarnings(ctx context.Context, tx *sql.Tx, cluster, denied string) ([]deletionResource, error) {
	// A plan waits where it reads proposed or approved, as the plan reads show it: one whose approval
	// ended reads revoked and does not wait.
	return deletionResources(ctx, tx, `SELECT 'frozen-machine', '', id FROM machine WHERE cluster = $1 AND frozen
		UNION ALL SELECT 'unresolved-operation', id, machine FROM operation WHERE cluster = $1 AND state = 'unresolved'
		UNION ALL SELECT 'waiting-plan', w.id, w.machine FROM (SELECT p.id, p.machine, `+planStateAt("c.t", "$2")+` AS state
			`+planFrom+` CROSS JOIN (SELECT clock_timestamp() AS t) c WHERE p.cluster = $1) w WHERE w.state IN ('proposed', 'approved')
		UNION ALL SELECT 'open-drift', '', r.machine FROM drift_record r JOIN machine m ON m.id = r.machine
			WHERE m.cluster = $1 AND r.closed IS NULL
		ORDER BY 1, 3, 2`, cluster, denied)
}

func deletionResources(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]deletionResource, error) {
	out := []deletionResource{}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r deletionResource
		if err := rows.Scan(&r.Kind, &r.ID, &r.Machine); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// deletedMidRequest is the answer of a draft update whose cluster a deletion removed while it ran: as for a
// cluster that does not exist, saying that the provider generations it wrote may remain (§3.6).
func deletedMidRequest() *refusal {
	return refuse(http.StatusNotFound, "not-found", "no such cluster: it was deleted while this request ran; the provider generations it wrote may remain under the cluster's generation path, which the operator checks as after any deletion")
}

// claimDeleted reports that q's draft-update claim is gone: only a cluster's deletion removes a
// claim (§3.6), so the claim fence that failed was that deletion's.
func (a *API) claimDeleted(q *request) bool {
	if q.ingest == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(q.r.Context()), 5*time.Second)
	defer cancel()
	return a.rowDeleted(ctx, "staging_claim", q.ingest.claim.ID)
}

// rowDeleted reports whether table holds no row id: only a cluster's deletion removes a machine, an
// operation or a staging claim. A read that fails answers false.
func (a *API) rowDeleted(ctx context.Context, table, id string) bool {
	var found bool
	err := a.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM `+table+` WHERE id = $1)`, id).Scan(&found)
	return err == nil && !found
}

// gone reports that a loop's work on table row id failed only because a cluster's deletion removed
// the row (§3.6), so the loop drops that piece of work rather than report it. An error that says the
// process is no longer the controller is never dropped.
func (a *API) gone(ctx context.Context, err error, table, id string) bool {
	return err != nil && !errors.Is(err, errNotController) && a.rowDeleted(ctx, table, id)
}

func getClusterDeletion(a *API, w http.ResponseWriter, q *request) {
	// One snapshot, so the counts, the machines and the refusals are those of one state.
	itemOn(readSnapshot, id.Cluster, func(ctx context.Context, tx *sql.Tx, cluster string) (string, any, error) {
		c, only, err := deletedClusterRows(ctx, tx, cluster, false)
		if err != nil {
			return "", nil, err
		}
		b := deletionPreviewBody{deletedCluster: c, Stays: deletionStays}
		for _, r := range deletedRecords {
			if r.kind == "" {
				continue
			}
			arg := cluster
			if r.statuses {
				arg = only
			}
			var n int64
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM `+r.table+` WHERE `+r.where, arg).Scan(&n); err != nil {
				return "", nil, err
			}
			if n > 0 {
				b.Records = append(b.Records, deletedCount{r.kind, n})
			}
		}
		if b.Refusals, err = runningWork(ctx, tx, cluster); err != nil {
			return "", nil, err
		}
		denied, err := a.deniedHumans()
		if err != nil {
			return "", nil, err
		}
		if b.Warnings, err = deletionWarnings(ctx, tx, cluster, denied); err != nil {
			return "", nil, err
		}
		if q.recovery {
			b.Warnings = append(b.Warnings, deletionResource{Kind: "recovery-mode"})
		}
		return "", b, nil
	})(a, w, q)
}

const selectDeletion = `SELECT d.id, d.cluster, d.name, d.endpoint, d.talos_cluster_id, d.machines, d.records,
		d.principal, d.role, d.epoch, d.at FROM cluster_deletion d`

// scanDeletion is a stored record as the deletion's own 201 answered it (§3.6).
func scanDeletion(r interface{ Scan(...any) error }) (clusterDeletionBody, error) {
	b := clusterDeletionBody{}
	var machines, records []byte
	if err := r.Scan(&b.ID, &b.Cluster, &b.Name, &b.Endpoint, &b.TalosClusterID, &machines, &records, &b.By, &b.Role, &b.Epoch, &b.At); err != nil {
		return b, err
	}
	b.Machines, b.Records, b.Left = []deletedMachine{}, []deletedCount{}, leftInProvider(b.Cluster)
	if err := json.Unmarshal(machines, &b.Machines); err != nil {
		return b, fmt.Errorf("deletion %s: machines: %w", b.ID, err)
	}
	if err := json.Unmarshal(records, &b.Records); err != nil {
		return b, fmt.Errorf("deletion %s: records: %w", b.ID, err)
	}
	b.At = b.At.UTC()
	return b, nil
}

// listClusterDeletions is GET /cluster-deletions: every deletion in recording order, as GET /acts lists
// the acts (§9.1), so a reader that follows the cursor never passes a deletion that commits later. The
// cursor names the last deletion listed.
func listClusterDeletions(a *API, w http.ResponseWriter, q *request) {
	readIn(a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
		limit, after, ref := page(q, id.ClusterDeletion)
		if ref != nil {
			return "", nil, ref
		}
		if after != "" {
			var known bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM cluster_deletion WHERE id = $1)`, after).Scan(&known); err != nil {
				return "", nil, err
			}
			if !known {
				return "", nil, refuse(http.StatusBadRequest, "cursor-invalid", "")
			}
		}
		out, err := pageRows(ctx, tx, q, limit, after, selectDeletion+` JOIN act a ON a.id = d.act
			WHERE a.seq > coalesce((SELECT a2.seq FROM cluster_deletion d2 JOIN act a2 ON a2.id = d2.act WHERE d2.id = $1), 0)
			ORDER BY a.seq LIMIT $2`, func(r *sql.Rows) (clusterDeletionBody, string, error) {
			b, err := scanDeletion(r)
			return b, b.ID, err
		})
		return "", out, err
	})
}

func getClusterDeletionRecord(a *API, w http.ResponseWriter, q *request) {
	item(id.ClusterDeletion, func(ctx context.Context, tx *sql.Tx, v string) (string, any, error) {
		b, err := scanDeletion(tx.QueryRowContext(ctx, selectDeletion+` WHERE d.id = $1`, v))
		return "", b, err
	})(a, w, q)
}

// deleteCluster is the deleting transaction (§3.6). It holds the installation state FOR UPDATE, so
// no other request or job writes while it runs, then the cluster's rows in §5 rule 5's order, and
// checks the refusals after those locks.
func deleteCluster(ctx context.Context, a *API, tx *sql.Tx, q *request) (result, error) {
	cluster := q.r.PathValue("id")
	if id.MustHave(cluster, id.Cluster) != nil {
		return result{}, refuse(http.StatusNotFound, "not-found", "no such cluster")
	}
	c, only, err := deletedClusterRows(ctx, tx, cluster, true)
	if err != nil {
		return result{}, err
	}
	if _, err := tx.ExecContext(ctx, `SELECT id FROM operation WHERE id IN (`+operationsOf+`) ORDER BY id FOR UPDATE`, cluster); err != nil {
		return result{}, err
	}
	running, err := runningWork(ctx, tx, cluster)
	if err != nil {
		return result{}, err
	}
	if len(running) > 0 {
		r := running[0]
		phrase := map[string]string{"publication": "a publication is queued or running", "ingestion": "an ingestion is running or paused; abandon it first",
			"operation": "an operation is committed, sending or verifying"}[r.Kind]
		return result{}, refuse(http.StatusConflict, "conflict", phrase+": "+r.ID).with(r.Kind, r.ID)
	}
	if a.o.deletionRead != nil {
		a.o.deletionRead()
	}
	if _, err := tx.ExecContext(ctx, `SELECT set_config($1, $2, true)`, migrate.DeletionSetting, cluster); err != nil {
		return result{}, err
	}
	if _, err := tx.ExecContext(ctx, `SET CONSTRAINTS ALL DEFERRED`); err != nil {
		return result{}, err
	}
	for _, r := range deletedRecords {
		arg := cluster
		if r.statuses {
			arg = only
		}
		done, err := tx.ExecContext(ctx, `DELETE FROM `+r.table+` WHERE `+r.where, arg)
		if err != nil {
			return result{}, err
		}
		n, err := done.RowsAffected()
		if err != nil {
			return result{}, err
		}
		if n > 0 && r.kind != "" {
			c.Records = append(c.Records, deletedCount{r.kind, n})
		}
	}
	b := clusterDeletionBody{ID: id.New(id.ClusterDeletion), deletedCluster: c, By: q.principal.ID, Role: string(q.role), Epoch: q.epoch}
	machines, err := json.Marshal(b.Machines)
	if err != nil {
		return result{}, err
	}
	records, err := json.Marshal(b.Records)
	if err != nil {
		return result{}, err
	}
	if err := tx.QueryRowContext(ctx, `INSERT INTO cluster_deletion (id, cluster, name, endpoint, talos_cluster_id, machines, records,
			principal, role, epoch, at, act) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, now(), $11) RETURNING at`,
		b.ID, cluster, b.Name, b.Endpoint, b.TalosClusterID, string(machines), string(records), b.By, b.Role, b.Epoch, q.actID).Scan(&b.At); err != nil {
		return result{}, err
	}
	b.At = b.At.UTC()
	return result{status: http.StatusCreated, location: prefix + "/cluster-deletions/" + b.ID, body: b,
		subjects: []string{cluster, b.ID}}, nil
}
