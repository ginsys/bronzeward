package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
)

// readIn answers a read route: fn runs in a transaction that holds the installation state FOR
// SHARE, as readActs does, so the epoch answered is the one read. The transaction ends before the
// response is written (§5 rule 1).
func readIn(a *API, w http.ResponseWriter, q *request, fn func(ctx context.Context, tx *sql.Tx) (etag string, body any, err error)) {
	readInOn(readTx, a, w, q, fn)
}

// txRunner runs a read's function in a transaction that holds the installation state FOR SHARE:
// readTx at the default isolation, readSnapshot at REPEATABLE READ.
type txRunner func(a *API, q *request, fn func(ctx context.Context, tx *sql.Tx) error) error

// readInOn is readIn over the transaction run opens.
func readInOn(run txRunner, a *API, w http.ResponseWriter, q *request, fn func(ctx context.Context, tx *sql.Tx) (etag string, body any, err error)) {
	var etag string
	var body any
	err := run(a, q, func(ctx context.Context, tx *sql.Tx) (err error) {
		etag, body, err = fn(ctx, tx)
		return err
	})
	setEpoch(w, q) // the epoch the read held; a 401 drops it again
	if err != nil {
		a.fail(w, q, err)
		return
	}
	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	writeJSON(w, "application/json", http.StatusOK, body)
}

// readTx is readIn's transaction: fn runs while it holds the installation state FOR SHARE, and
// the transaction ends, writing nothing, before readTx returns.
func readTx(a *API, q *request, fn func(ctx context.Context, tx *sql.Tx) error) error {
	if a.o.beforeRead != nil {
		a.o.beforeRead()
	}
	return readOnce(a, q, nil, fn)
}

// readOnce is one attempt of a read: a transaction of the given options whose first statement
// takes the installation state FOR SHARE.
func readOnce(a *API, q *request, opts *sql.TxOptions, fn func(ctx context.Context, tx *sql.Tx) error) error {
	ctx := q.r.Context()
	tx, err := a.db.BeginTx(ctx, opts)
	if err != nil {
		return fmt.Errorf("%w: %w", errUnavailable, err)
	}
	defer func() { _ = tx.Rollback() }() // it writes nothing
	if err := tx.QueryRowContext(ctx, `SELECT epoch, recovery_mode FROM installation_state FOR SHARE`).Scan(&q.epoch, &q.recovery); err != nil {
		return err
	}
	return fn(ctx, tx)
}

// readSnapshot is readTx for a read that must show one state: one REPEATABLE READ snapshot, whose
// first statement is the installation state FOR SHARE, so the snapshot is taken after the share
// lock is held and its epoch is the one answered. A serialization failure (40001) repeats the whole
// transaction, up to maxAttempts tries, then answers 503 transient-conflict; it is not declared
// read-only, because a read-only snapshot would make FOR SHARE fail.
func readSnapshot(a *API, q *request, fn func(ctx context.Context, tx *sql.Tx) error) error {
	if a.o.beforeRead != nil {
		a.o.beforeRead()
	}
	opts := &sql.TxOptions{Isolation: sql.LevelRepeatableRead}
	for n := 1; ; n++ {
		err := readOnce(a, q, opts, func(ctx context.Context, tx *sql.Tx) error {
			if a.o.inSnapshot != nil {
				if err := a.o.inSnapshot(n); err != nil {
					return err
				}
			}
			return fn(ctx, tx)
		})
		if !isSerialization(err) {
			return err
		}
		a.o.logf("%s: snapshot attempt %d failed: %v", q.id, n, err)
		if n == maxAttempts {
			return fmt.Errorf("%w: %w", errSnapshot, err)
		}
	}
}

// listPage is a collection's answer (§9.1).
type listPage[T any] struct {
	Items []T    `json:"items"`
	Next  string `json:"next,omitempty"`
}

// listed answers a collection of entity p in identifier order. query selects the page: its $1 is
// the last identifier listed (the empty string for the first page), $2 the row limit, $3 and $4 the
// readable clusters (readable.term), and it orders by the identifier; scan returns one row's item
// and identifier.
func listed[T any](p id.Prefix, query string, scan func(*sql.Rows) (T, string, error)) readFunc {
	return func(a *API, w http.ResponseWriter, q *request) {
		readIn(a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
			out, err := listRows(ctx, tx, q, p, query, scan, readableBy(q).args()...)
			return "", out, err
		})
	}
}

// listRows reads one page for listed; args follow query's $1 and $2.
func listRows[T any](ctx context.Context, tx *sql.Tx, q *request, p id.Prefix, query string, scan func(*sql.Rows) (T, string, error),
	args ...any) (listPage[T], error) {
	limit, after, ref := page(q, p)
	if ref != nil {
		return listPage[T]{Items: []T{}}, ref
	}
	return pageRows(ctx, tx, q, limit, after, query, scan, args...)
}

// pageRows reads the page after the identifier after, of at most limit rows, for listRows.
func pageRows[T any](ctx context.Context, tx *sql.Tx, q *request, limit int, after, query string,
	scan func(*sql.Rows) (T, string, error), args ...any) (listPage[T], error) {
	out := listPage[T]{Items: []T{}}
	rows, err := tx.QueryContext(ctx, query, append([]any{after, limit + 1}, args...)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		it, itemID, err := scan(rows)
		if err != nil {
			return out, err
		}
		out.Items, ids = append(out.Items, it), append(ids, itemID)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > limit {
		out.Items = out.Items[:limit]
		out.Next = makeCursor(q.epoch, ids[limit-1])
	}
	return out, nil
}

// item answers one entity p named by the route's {id}. It takes no query (§9.1: unknown fields
// are refused). get returns sql.ErrNoRows for an identifier the database does not hold; that, and
// an identifier of another entity, is 404.
func item(p id.Prefix, get func(ctx context.Context, tx *sql.Tx, id string) (etag string, body any, err error)) readFunc {
	return itemOn(readTx, p, get)
}

// itemOn is item over the transaction run opens.
func itemOn(run txRunner, p id.Prefix, get func(ctx context.Context, tx *sql.Tx, id string) (etag string, body any, err error)) readFunc {
	return func(a *API, w http.ResponseWriter, q *request) {
		v := q.r.PathValue("id")
		readInOn(run, a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
			if q.r.URL.RawQuery != "" {
				return "", nil, refuse(http.StatusBadRequest, "invalid-request", "an item read takes no query")
			}
			if id.MustHave(v, p) != nil {
				return "", nil, refuse(http.StatusNotFound, "not-found", "no such resource")
			}
			etag, body, err := get(ctx, tx, v)
			if errors.Is(err, sql.ErrNoRows) {
				return "", nil, refuse(http.StatusNotFound, "not-found", "no such resource")
			}
			return etag, body, err
		})
	}
}

const selectCluster = `SELECT id, name, endpoint, contract, talos_cluster_id FROM cluster`

func scanCluster(r interface{ Scan(...any) error }) (clusterBody, error) {
	var b clusterBody
	err := r.Scan(&b.ID, &b.Name, &b.Endpoint, &b.Contract, &b.TalosClusterID)
	return b, err
}

var (
	listClusters = listed(id.Cluster, selectCluster+` WHERE id > $1 AND `+readable{}.term("id", 3)+` ORDER BY id LIMIT $2`, func(r *sql.Rows) (clusterBody, string, error) {
		b, err := scanCluster(r)
		return b, b.ID, err
	})
	getCluster = item(id.Cluster, func(ctx context.Context, tx *sql.Tx, v string) (string, any, error) {
		b, err := scanCluster(tx.QueryRowContext(ctx, selectCluster+` WHERE id = $1`, v))
		return "", b, err
	})
)

// contentEqualRead is true when publication found the Desired release equal in content to a release
// whose digest is the Applied digest now (persistence-api.md §17.87). It decides nothing by itself: the
// open drift and the Observed read ignore it.
const contentEqualRead = `COALESCE(rd.content_equal_applied = s.applied_digest
		AND rd.configuration_digest IS DISTINCT FROM s.applied_digest, false)`

// Observed is the observation of the highest basis (execution-recovery §4.1) that read the
// configuration, matched by digest against the
// Applied artifact's and then the Desired release's; the digest is compared here and never served.
// Pending convergence (execution-recovery §1) compares the Desired release's artifact digest for
// the machine with the Applied digest, which after an adoption is the import base's, never the
// release identifiers; a machine with a Desired release and no Applied state is pending, and a
// Desired release that differs by digest is not when it is equal in content to the Applied one.
// The two version numbers (§3.8) are those of the Desired and the Applied release. The running Talos
// version is that of the observation of the highest basis that read the version, of any purpose: not
// the Observed one, which is picked by the configuration read.
var selectMachine = withVersions + `SELECT m.id, m.cluster, m.name, m.smbios_uuid::text, m.talos_node_id, m.serial, m.platform, m.talos_endpoint, m.frozen, m.scope_state, s.desired,
		s.applied_release, s.applied_source, ra.import_base_revision, ob.id, ob.at,
		CASE WHEN ob.configuration_digest = s.applied_digest THEN s.applied_release
			WHEN ob.configuration_digest = rd.configuration_digest THEN s.desired END,
		d.opened, d.observation, d.last_observation, d.late_landing,
		s.desired IS NOT NULL AND ((rd.configuration_digest IS DISTINCT FROM s.applied_digest AND NOT ` + contentEqualRead + `)
			OR rdi.parent IS NOT NULL AND rd.import_base_revision IS DISTINCT FROM ra.import_base_revision),
		COALESCE(s.desired IS NOT NULL AND rd.configuration_digest IS DISTINCT FROM s.applied_digest AND rd.form_only
			AND NOT ` + contentEqualRead + ` AND rdi.configuration_digest = s.applied_digest AND d.opened IS NULL, false),
		(SELECT ib.machine_role FROM import_base_revision ib WHERE ib.machine = m.id ORDER BY ib.created_at DESC, ib.id DESC LIMIT 1),
		s.desired IS NOT NULL AND ` + contentEqualRead + `,
		vd.number, va.number, rv.running_version, rv.at
	FROM machine m JOIN machine_state s ON s.machine = m.id
	LEFT JOIN versions vd ON vd.id = s.desired
	LEFT JOIN versions va ON va.id = s.applied_release
	LEFT JOIN release_machine rd ON rd.release = s.desired AND rd.machine = m.id
	LEFT JOIN import_base_revision rdi ON rdi.id = rd.import_base_revision
	LEFT JOIN release_machine ra ON ra.release = s.applied_release AND ra.machine = m.id
	LEFT JOIN drift_record d ON d.machine = m.id AND d.closed IS NULL
	LEFT JOIN LATERAL (SELECT o.id, o.at, o.configuration_digest FROM observation o
		WHERE o.machine = m.id AND o.configuration_digest IS NOT NULL ORDER BY o.basis DESC LIMIT 1) ob ON true
	LEFT JOIN LATERAL (SELECT o.running_version, o.at FROM observation o
		WHERE o.machine = m.id AND o.running_version IS NOT NULL ORDER BY o.basis DESC LIMIT 1) rv ON true`

func scanMachine(r interface{ Scan(...any) error }) (machineBody, error) {
	var b machineBody
	var rel, source, base, obs, observedRelease, driftObs, driftLast, late, running sql.NullString
	var observedAt, runningAt sql.NullTime
	var opened sql.NullInt64
	var appliedVersion *int
	err := r.Scan(&b.ID, &b.Cluster, &b.Name, &b.Hardware.SMBIOSUUID, &b.Hardware.TalosNodeID, &b.Hardware.Serial, &b.Platform, &b.TalosEndpoint, &b.Frozen, &b.ScopeState, &b.Desired, &rel, &source, &base,
		&obs, &observedAt, &observedRelease, &opened, &driftObs, &driftLast, &late, &b.PendingConvergence, &b.FormOnly, &b.Role, &b.ContentEqual,
		&b.ShouldRunVersion, &appliedVersion, &running, &runningAt)
	if running.Valid {
		b.RunningTalos = &runningTalos{Version: running.String, At: runningAt.Time.UTC()}
	}
	switch {
	case !rel.Valid: // nothing was applied: nothing is known to run
	case !b.PendingConvergence && b.ShouldRunVersion != nil:
		b.RunsVersion = b.ShouldRunVersion
	case b.PendingConvergence && source.String == "adoption":
		b.RunsAsImported = true
	default:
		b.RunsVersion = appliedVersion
	}
	if opened.Valid {
		b.OpenDrift = &openDriftBody{Revision: opened.Int64, Observation: driftObs.String, LastObservation: driftLast.String}
		if late.Valid {
			b.OpenDrift.LateLanding = &late.String
		}
	}
	if rel.Valid {
		b.Applied = &applied{Release: rel.String, Source: source.String}
		if base.Valid {
			b.Applied.ImportBase = &base.String
		}
	}
	if obs.Valid {
		b.Observed = &observedBody{Observation: obs.String, At: observedAt.Time.UTC()}
		if observedRelease.Valid {
			b.Observed.Release = &observedRelease.String
		}
	}
	return b, err
}

var (
	// listMachines takes the filter cluster (§9.2).
	listMachines = readFunc(func(a *API, w http.ResponseWriter, q *request) {
		readIn(a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
			limit, after, ref := page(q, id.Machine)
			if ref != nil {
				return "", nil, ref
			}
			cluster := q.r.URL.Query().Get("cluster")
			if cluster != "" && id.MustHave(cluster, id.Cluster) != nil {
				return "", nil, refuse(http.StatusBadRequest, "invalid-request", "cluster names a cluster")
			}
			out, err := pageRows(ctx, tx, q, limit, after,
				selectMachine+` WHERE m.id > $1 AND ($3 = '' OR m.cluster = $3) AND `+readable{}.term("m.cluster", 4)+` ORDER BY m.id LIMIT $2`,
				func(r *sql.Rows) (machineBody, string, error) {
					b, err := scanMachine(r)
					return b, b.ID, err
				}, append([]any{cluster}, readableBy(q).args()...)...)
			return "", out, err
		})
	})
	getMachine = item(id.Machine, func(ctx context.Context, tx *sql.Tx, v string) (string, any, error) {
		b, err := scanMachine(tx.QueryRowContext(ctx, selectMachine+` WHERE m.id = $1`, v))
		return "", b, err
	})
)

// draftRow is a draft with its ETag, before its entries are read.
type draftRow struct {
	draftBody
	token string
}

const selectDraft = `SELECT id, cluster, title, state, revision, etag_token FROM draft`

// draftLock is the clause a draft read takes its draft rows with. The entries are read by a second
// statement, and under read committed (§5 rule 3) a draft transaction could commit between the
// two, pairing revision N's ETag with revision N+1's entries. Every write of a draft's entries
// holds the draft FOR UPDATE (T1), so FOR SHARE waits for one in progress and holds off the next
// until the read ends (rule 2); the draft comes after the installation state (rule 5).
func draftLock(a *API) string {
	if a.o.noDraftLock {
		return ""
	}
	return " FOR SHARE"
}

func scanDraft(r interface{ Scan(...any) error }) (draftRow, error) {
	var d draftRow
	err := r.Scan(&d.ID, &d.Cluster, &d.Title, &d.State, &d.Revision, &d.token)
	d.Entries = []any{}
	return d, err
}

// withEntries reads the entries of ds into them: import base entries in machine order, then
// source entries (§3.1) and adoption entries and removals (§3.1.1) as the update routes answer
// them, fragments, profiles and assignments, each by name or machine.
func withEntries(ctx context.Context, tx *sql.Tx, ds []*draftBody) error {
	if len(ds) == 0 {
		return nil
	}
	byID := map[string]*draftBody{}
	var ids []string
	for _, d := range ds {
		byID[d.ID] = d
		ids = append(ids, d.ID)
	}
	err := eachRow(ctx, tx, `SELECT draft, kind, machine, import_base_revision FROM draft_entry
		WHERE draft = ANY (string_to_array($1, ',')) ORDER BY draft, machine`, strings.Join(ids, ","), func(r *sql.Rows) error {
		var d string
		var e draftEntry
		if err := r.Scan(&d, &e.Kind, &e.Machine, &e.Revision); err != nil {
			return err
		}
		byID[d].Entries = append(byID[d].Entries, e)
		return nil
	})
	if err != nil {
		return err
	}
	return eachRow(ctx, tx, `SELECT e.draft, e.kind, COALESCE(e.name, ''), COALESCE(e.machine, ''), COALESCE(f.id, p.id, a.id), e.base,
			COALESCE(e.fragment_revision, e.profile_revision, e.assignment_revision),
			COALESCE(fr.number, pr.number, ar.number), fr.document, e.scope = 'library',
			e.adoption_base, e.adoption
		FROM draft_source_entry e
		LEFT JOIN fragment_revision fr ON fr.id = e.fragment_revision
		LEFT JOIN profile_revision pr ON pr.id = e.profile_revision
		LEFT JOIN assignment_revision ar ON ar.id = e.assignment_revision
		LEFT JOIN fragment f ON e.kind = 'fragment' AND f.owner = e.owner AND f.name = e.name
		LEFT JOIN profile p ON e.kind = 'profile' AND p.owner = e.owner AND p.name = e.name
		LEFT JOIN assignment a ON e.kind = 'assignment' AND a.machine = e.machine
		WHERE e.draft = ANY (string_to_array($1, ','))
		ORDER BY e.draft, array_position(ARRAY['fragment', 'profile', 'assignment'], e.kind), e.name, e.machine, e.scope`,
		strings.Join(ids, ","), func(r *sql.Rows) error {
			var d string
			var e sourceEntry
			var shared, adoption bool
			var adopted sql.NullInt64
			if err := r.Scan(&d, &e.Kind, &e.Name, &e.Machine, &e.Head, &e.Base, &e.Revision, &e.Number, &e.Document, &shared,
				&adopted, &adoption); err != nil {
				return err
			}
			if adoption {
				byID[d].Entries = append(byID[d].Entries, adoptionEntry{Kind: adoptionKind, Of: e.Kind, Name: e.Name,
					Head: e.Head, Base: e.Base, Revision: e.Revision})
				return nil
			}
			if shared {
				e.Scope = scopeLibrary
				if e.Revision != nil {
					e.AdoptionBase = adoptionBase(adopted)
				}
			}
			byID[d].Entries = append(byID[d].Entries, e)
			return nil
		})
}

func listDrafts(a *API, w http.ResponseWriter, q *request) {
	readIn(a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
		limit, after, ref := page(q, id.Draft)
		if ref != nil {
			return "", nil, ref
		}
		out := listPage[*draftBody]{Items: []*draftBody{}}
		err := func() error {
			args := append([]any{after, limit + 1}, readableBy(q).args()...)
			rows, err := tx.QueryContext(ctx, selectDraft+` WHERE id > $1 AND `+readable{}.term("cluster", 3)+` ORDER BY id LIMIT $2`+draftLock(a), args...)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				d, err := scanDraft(rows)
				if err != nil {
					return err
				}
				out.Items = append(out.Items, &d.draftBody)
			}
			return rows.Err()
		}()
		if err != nil {
			return "", nil, err
		}
		if len(out.Items) > limit {
			out.Items = out.Items[:limit]
			out.Next = makeCursor(q.epoch, out.Items[limit-1].ID)
		}
		return "", out, withEntries(ctx, tx, out.Items)
	})
}

func getDraft(a *API, w http.ResponseWriter, q *request) {
	item(id.Draft, func(ctx context.Context, tx *sql.Tx, v string) (string, any, error) {
		d, err := scanDraft(tx.QueryRowContext(ctx, selectDraft+` WHERE id = $1`+draftLock(a), v))
		if err != nil {
			return "", nil, err
		}
		return etag(d.Revision, d.token), &d.draftBody, withEntries(ctx, tx, []*draftBody{&d.draftBody})
	})(a, w, q)
}

// operationSubject is what the operation acts on: a draft revision for a publish or ingest, with
// an ingest's ingestion; a plan and its machine for an apply-config or adopt operation.
type operationSubject struct {
	Draft         string `json:"draft,omitempty"`
	DraftRevision int    `json:"draftRevision,omitempty"`
	Ingestion     string `json:"ingestion,omitempty"`
	Plan          string `json:"plan,omitempty"`
	Machine       string `json:"machine,omitempty"`
}

type createdBy struct {
	Principal string `json:"principal"`
	Role      string `json:"role"`
}

// operationBody is §8.3's operation resource.
type operationBody struct {
	ID        string            `json:"id"`
	Kind      string            `json:"kind"`
	State     string            `json:"state"`
	Epoch     string            `json:"epoch"`
	LastEvent int               `json:"lastEvent"`
	Subject   *operationSubject `json:"subject"`
	CreatedBy *createdBy        `json:"createdBy"`
	CreatedAt time.Time         `json:"createdAt"`
	Result    json.RawMessage   `json:"result"`
	Error     json.RawMessage   `json:"error"`
	// Attempts is the resource's own: the attempts of an apply-config operation, by number.
	Attempts []attemptBody `json:"attempts,omitempty"`
}

var getOperation = item(id.Operation, func(ctx context.Context, tx *sql.Tx, v string) (string, any, error) {
	b, err := readOperation(ctx, tx, v)
	return "", b, err
})

// selectOperation never selects a digest: an operation's result names what it applied, and the
// artifact's digest stays in the database (choice §17.38).
const selectOperation = `SELECT id, kind, state, epoch, last_event, draft, draft_revision, ingestion, plan, machine, created_by,
		created_role, created_at, (result - 'digest')::text, error::text
	FROM operation`

func scanOperation(r interface{ Scan(...any) error }) (operationBody, error) {
	var b operationBody
	var draft, ingestion, plan, machine, principal, role, res, fail sql.NullString
	var revision sql.NullInt64
	err := r.Scan(&b.ID, &b.Kind, &b.State, &b.Epoch, &b.LastEvent, &draft, &revision, &ingestion, &plan, &machine,
		&principal, &role, &b.CreatedAt, &res, &fail)
	if err != nil {
		return b, err
	}
	if plan.Valid {
		b.Subject = &operationSubject{Plan: plan.String, Machine: machine.String}
	}
	b = finishOperation(b, draft, revision, principal, role, res, fail)
	if ingestion.Valid && b.Subject != nil {
		b.Subject.Ingestion = ingestion.String
	}
	return b, nil
}

// readOperation reads operation v as §8.3 shows it. Only a plan operation shows attempts, and its
// row is locked FOR SHARE before they are read: a transaction that moves the operation and records
// an attempt or its accounting commits whole either before or after this read, never between its
// two statements. Whether an operation has a plan is fixed at its insert, so the first read takes
// no lock, and an operation without attempts is not made to wait for a transaction that holds it.
func readOperation(ctx context.Context, tx *sql.Tx, v string) (operationBody, error) {
	b, err := scanOperation(tx.QueryRowContext(ctx, selectOperation+` WHERE id = $1`, v))
	if err != nil || b.Subject == nil || b.Subject.Plan == "" {
		return b, err
	}
	if b, err = scanOperation(tx.QueryRowContext(ctx, selectOperation+` WHERE id = $1 FOR SHARE`, v)); err != nil {
		return b, err
	}
	b.Attempts, err = readAttempts(ctx, tx, v)
	return b, err
}

// finishOperation completes an operation row's body from its nullable columns.
func finishOperation(b operationBody, draft sql.NullString, revision sql.NullInt64, principal, role, res, fail sql.NullString) operationBody {
	// A NULL result or error stays a nil RawMessage, which marshals as null (§8.3).
	if res.Valid {
		b.Result = json.RawMessage(res.String)
	}
	if fail.Valid {
		b.Error = json.RawMessage(fail.String)
	}
	if draft.Valid {
		b.Subject = &operationSubject{Draft: draft.String, DraftRevision: int(revision.Int64)}
	}
	if principal.Valid {
		b.CreatedBy = &createdBy{Principal: principal.String, Role: role.String}
	}
	b.CreatedAt = b.CreatedAt.UTC()
	return b
}
