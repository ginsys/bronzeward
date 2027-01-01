package api

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ginsys/bronzeward/internal/classify"
	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/staging"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// publishJob is a running publish operation as the worker that claimed it holds it (§5.1): the
// draft revision it binds and the owner generation of the claim; the owner and its epoch are the
// serving process's.
type publishJob struct {
	op, draft, cluster string
	draftRev           int
	gen                int64
}

// releaseUnit is compilation.md §11's hand-off unit: only sanitized or encrypted values. The heads
// the draft changes are the draft's own entries; unchanged are the heads the compilation used as
// its snapshot read them.
type releaseUnit struct {
	renderer  rendererBody
	unchanged []usedHead
	machines  []unitMachine
	statuses  []unitStatus
}

// usedHead is a head the release uses unchanged, at the revision and head revision the snapshot
// read (compilation §6 step 1). A shared name is held as the cluster's adoption of it
// (persistence-api.md §3.1.1): adopted, head its shared head, headRevision the adoption counter.
// A fragment revision only a shared profile pins is pinned: its shared head and name, held by no
// lock, since the pin belongs to the immutable profile revision.
type usedHead struct {
	kind, head, revision string
	headRevision         int
	adopted, pinned      bool
	name                 string // a pinned one's
}

// unitMachine is one covered machine's artifact: its import base and assignment revisions, the
// mode stage 3 validated it in, the ciphertext and its plaintext's configuration digest, the
// redacted configuration (nil: it could not be redacted) and provenance, and its dependency
// records (compilation §9).
type unitMachine struct {
	machine, importBase, assignment, mode string
	observation                           string
	images                                compile.Naming // what its configuration names, for a newer Talos
	ciphertext                            provider.Ciphertext
	configuration                         [32]byte
	redacted                              *string
	provenance                            []compile.Record
	effective, reproduction               []unitDependency
	encryption                            unitDependency
	formOnly                              bool             // the compiled configuration differs from the import base in form only
	name                                  string           // the machine's name at the snapshot, "" for none (§3.5)
	hostname                              compile.Hostname // where its hostname came from (compilation §6.1)
	nodeName                              *string          // the node name it records; nil: not compared (persistence-api.md §9.3)
	role                                  string           // the compiled artifact's machine.type, "" for neither role (§10.3.3)
}

// unitDependency is one dependency record: a KV generation path or the Transit key name, its
// version and the creation time that identifies it; a reproduction dependency also names its
// source revision, that revision's text digest, the redacted path and its ordinal there.
type unitDependency struct {
	reference, object string
	version           int64
	created           time.Time
	source            string
	digest            [32]byte
	path              string
	occurrence        int
}

// unitStatus is publication's own classification of one provider object version (compilation §6
// step 3, §11), with the database time its request began: the row T3 seeds (dependency monitor
// §5.2).
type unitStatus struct {
	provider classify.Provider
	object   string
	version  int64
	result   classify.Result
	began    time.Time
}

// headKind is one head table and the draft source entry and release source columns that name it.
type headKind struct {
	table, key, revision string
	prefix               id.Prefix
}

var headKinds = map[string]headKind{
	"fragment":   {"fragment", "name", "fragment_revision", id.Fragment},
	"profile":    {"profile", "name", "profile_revision", id.Profile},
	"assignment": {"assignment", "machine", "assignment_revision", id.Assignment},
}

// sourceHead is one head a release names: a draft entry's (changed) or one the compilation used
// unchanged. key is its name, or its machine for an assignment; revision "" is a removal; base is
// the head revision the author edited from, 0 when the draft introduces the name. For an adopted
// one (usedHead) base and actual are the cluster's adoption counter. A draft's shared entry is
// shared: head its shared head; a shared edit also moves the cluster's adoption, from counter
// adoptionBase (0: none), and previous is the revision adopted before. A draft's adoption entry or
// removal is shared, adopted and changed: it sets the cluster's adoption alone, from counter base
// (0: none); adoptionActual is the counter the release leaves it at.
type sourceHead struct {
	kind, key, head, revision    string
	base, actual                 int // actual: the head revision read under its lock
	changed, adopted, pinned     bool
	shared                       bool
	adoptionBase, adoptionActual int
	previous                     string
}

// adopts reports whether h is a shared edit, which writes its head and sets the cluster's
// adoption.
func (h sourceHead) adopts() bool { return h.shared && !h.adopted && h.revision != "" }

// adoption reports whether h is the draft's adoption entry or removal.
func (h sourceHead) adoption() bool { return h.changed && h.adopted }

// moves reports whether the publication writes h's head: a changed head, except a removal of a
// name the draft introduces, which creates nothing (§3.1), and an adoption entry or removal,
// which writes the adoption alone (§3.1.1).
func (h sourceHead) moves() bool {
	return h.changed && !h.adopted && (h.head != "" || h.revision != "")
}

// sourced reports whether the release names h among its sources. A shared removal is none: the
// release records the cluster's adoption, its removal included, never a shared head's move
// (§3.1.1).
func (h sourceHead) sourced() bool { return h.revision != "" || h.adoption() || h.moves() && !h.shared }

// noRelease ends the detail of a publication refusal, which T3 rolled back or which came before
// it: the operation, its act and events, and the observations already recorded stay (§9.4, §14).
const noRelease = "no release or Desired change was committed"

// savedCluster refuses to publish a draft of a cluster that a later release saved (§11.1): this
// release knows neither its shown names nor its saved items, so its releases would leave them out.
func savedCluster(ctx context.Context, tx *sql.Tx, cluster string) (*refusal, error) {
	var saved bool
	if err := tx.QueryRowContext(ctx, `SELECT saved FROM cluster WHERE id = $1`, cluster).Scan(&saved); err != nil || !saved {
		return nil, err
	}
	return refuse(http.StatusConflict, "conflict",
		"a later release saved this cluster, so this release does not publish its drafts; run that release to change it").
		with("rule", "saved-cluster"), nil
}

// publishCommit is the publication commit (T3, persistence-api.md §6.2): the release, its machines,
// sources and dependency records, the statuses it seeds, the heads moved, the covered machines'
// Desired, the draft published and the operation succeeded naming the release, in one
// transaction. A worker that no longer owns the operation writes nothing (staging.ErrFenced).
func (a *API) publishCommit(ctx context.Context, j publishJob, u releaseUnit) (string, *refusal, error) {
	var rel string
	var ref *refusal
	err := a.inTx(ctx, func(tx *sql.Tx) error {
		var err error
		rel, ref, err = a.commitRelease(ctx, tx, j, u)
		if err == nil && ref != nil {
			return errRefused
		}
		if err == nil {
			err = a.step("publish-commit") // every statement made, before COMMIT
		}
		return err
	})
	var pe *pgconn.PgError
	switch {
	case errors.Is(err, errRefused):
	case isDeadlock(err):
		ref = refuse(http.StatusServiceUnavailable, "transient-conflict", "the publication deadlocked on every attempt; "+noRelease)
	case errors.Is(err, errStop) && (errors.As(err, &pe) && !connLost(err) || errors.Is(err, pgx.ErrTxCommitRollback)):
		// The server rejected the COMMIT, a deferred trigger for one, or answered it with ROLLBACK:
		// the release rolled back. A lost reply instead leaves the outcome unknown, for a retry to
		// read (§5 rule 6).
		a.o.logf("publication %s: %v", j.op, err)
		ref = refuse(http.StatusInternalServerError, "internal-error", "the publication commit was rejected; "+noRelease)
	case errors.As(err, &pe) && strings.HasPrefix(pe.Code, "23"):
		// A statement broke an integrity constraint the unit should have met (a release machine in
		// another mode than its machine's platform, for one): the transaction rolled back, and a
		// retry would break it again, so the operation fails rather than staying running.
		a.o.logf("publication %s: %v", j.op, err)
		ref = refuse(http.StatusInternalServerError, "internal-error", "the publication broke a database constraint; "+noRelease)
	}
	if ref != nil {
		// The refusal rolled the commit back; a separate transaction records the operation failed
		// with its problem and terminal event (§6.2), fenced on this owner.
		if err := a.inTx(ctx, func(tx *sql.Tx) error {
			return a.finishPublish(ctx, tx, j, "failed", nil, problemDoc(j.op, ref),
				map[string]any{"type": "failed", "code": ref.code})
		}); err != nil {
			return "", nil, err
		}
		return "", ref, nil
	}
	if err != nil {
		return "", nil, err
	}
	return rel, nil, nil
}

func (a *API) commitRelease(ctx context.Context, tx *sql.Tx, j publishJob, u releaseUnit) (string, *refusal, error) {
	// The draft's entries name the heads it changes (ruling R9); its revision, checked under its
	// lock below, holds them, since every draft update moves it.
	heads, err := draftHeads(ctx, tx, j.draft)
	if err != nil {
		return "", nil, err
	}
	for _, h := range u.unchanged {
		heads = append(heads, sourceHead{kind: h.kind, key: h.name, head: h.head, revision: h.revision, base: h.headRevision,
			adopted: h.adopted, pinned: h.pinned})
	}

	var epoch string
	var recovery bool
	if err := tx.QueryRowContext(ctx, `SELECT epoch, recovery_mode FROM installation_state FOR SHARE`).
		Scan(&epoch, &recovery); err != nil {
		return "", nil, err
	}
	if epoch != a.d.owner.Epoch {
		return "", nil, staging.ErrFenced
	}
	covered := make([]string, len(u.machines))
	for i, m := range u.machines {
		covered[i] = m.machine
	}
	slices.Sort(covered)
	// The name is read under the row lock the rename takes (§3.5), so a rename either committed
	// before this read or waits for this commit.
	scopes, names := map[string]string{}, map[string]string{}
	err = eachRow(ctx, tx, `SELECT id, scope_state, coalesce(name, '') FROM machine WHERE id = ANY ($1) ORDER BY id FOR SHARE`, covered,
		func(row *sql.Rows) error {
			var m, s, n string
			err := row.Scan(&m, &s, &n)
			scopes[m], names[m] = s, n
			return err
		})
	if err != nil {
		return "", nil, err
	}
	// Every machine state of the cluster is locked, not only the covered ones, so the coverage
	// (ruling R21') cannot change before COMMIT. Each machine's import base in use (§3.2) is read
	// by the next statement: a locking read that waited re-checks the locked row alone, not rows
	// joined to it.
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM machine_state s JOIN machine m ON m.id = s.machine
		WHERE m.cluster = $1 ORDER BY s.machine FOR UPDATE OF s`, j.cluster); err != nil {
		return "", nil, err
	}
	bases := map[string]string{}
	moved := map[string][2]string{} // a thinned entry's parent and the root now, where they differ (§3.2.2)
	var thinned []string            // the machines whose entry is a thinned one
	rows, err := tx.QueryContext(ctx, `SELECT m.id, coalesce(`+importBaseInUse+`, ''),
			coalesce(eb.parent, ''), coalesce(rb.id, '')
		FROM machine_state st
		JOIN machine m ON m.id = st.machine`+importBaseJoins+`
		WHERE m.cluster = $2 ORDER BY m.id`, j.draft, j.cluster)
	if err != nil {
		return "", nil, err
	}
	for rows.Next() {
		var m, b, parent, root string
		if err := rows.Scan(&m, &b, &parent, &root); err != nil {
			_ = rows.Close()
			return "", nil, err
		}
		bases[m] = b
		if parent != "" {
			thinned = append(thinned, m)
		}
		if parent != "" && parent != root {
			moved[m] = [2]string{parent, root}
		}
	}
	if err := rows.Err(); err != nil {
		return "", nil, err
	}
	if len(scopes) != len(covered) || slices.ContainsFunc(covered, func(m string) bool { _, ok := bases[m]; return !ok }) {
		return "", nil, errors.New("a covered machine has no record or no state of the cluster")
	}
	pins, err := sharedPins(ctx, tx, j.draft)
	if err != nil {
		return "", nil, err
	}
	headRows, err := lockSources(ctx, tx, j.cluster, heads, pins)
	if err != nil {
		return "", nil, err
	}
	appeared, err := appearedAssignments(ctx, tx, covered, heads)
	if err != nil {
		return "", nil, err
	}
	// The sources whose heads are compared, in id order.
	locked := slices.DeleteFunc(slices.Clone(heads), func(h sourceHead) bool { return h.pinned })
	locked = append(locked, appeared...)
	slices.SortStableFunc(locked, func(x, y sourceHead) int { return strings.Compare(x.head, y.head) })
	// The operations holding a covered machine's scope, read after the machine and head locks: a
	// commitment holds the machine FOR NO KEY UPDATE and the assignment head FOR SHARE, so one that held
	// either has committed by now and its operation is visible to this statement (§1.2 item 2).
	held := map[string]string{}
	err = eachRow(ctx, tx, `SELECT machine, id FROM operation WHERE machine = ANY ($1) AND kind = 'apply-config'
		AND state IN ('committed', 'sending', 'verifying', 'unresolved')`, covered,
		func(row *sql.Rows) error {
			var m, op string
			err := row.Scan(&m, &op)
			held[m] = op
			return err
		})
	if err != nil {
		return "", nil, err
	}
	var draftState string
	var draftRev int
	if err := tx.QueryRowContext(ctx, `SELECT state, revision FROM draft WHERE id = $1 FOR UPDATE`, j.draft).
		Scan(&draftState, &draftRev); err != nil {
		return "", nil, err
	}
	// The operation's lock holds its owner, generation and epoch until COMMIT; the fenced UPDATE
	// that ends it (finishPublish) is the ownership check, and a superseded worker's whole
	// transaction rolls back with it, its refusal included (§5.1).
	var by, role, opState string
	var opRelease sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT created_by, created_role, state, result->>'release' FROM operation
		WHERE id = $1 AND kind = 'publish' FOR UPDATE`, j.op).Scan(&by, &role, &opState, &opRelease); err != nil {
		return "", nil, a.fenced(err)
	}

	content := releaseContent{cluster: j.cluster, draft: j.draft, draftRev: j.draftRev, renderer: u.renderer}
	for _, h := range heads {
		if h.sourced() {
			content.sources = append(content.sources, contentSource{kind: h.kind, key: h.key, revision: h.revision})
		}
	}
	for _, m := range u.machines {
		content.machines = append(content.machines, contentMachine{machine: m.machine, importBase: m.importBase,
			assignment: m.assignment, mode: m.mode, configuration: m.configuration[:]})
	}
	digest := content.digest()

	// The release of this draft revision comes first (§6.2): a commit-unknown retry, or a worker
	// that superseded the first, meets it before the checks its commit has made fail.
	var existing string
	var existingDigest []byte
	switch err := tx.QueryRowContext(ctx, `SELECT id, digest FROM release WHERE draft = $1 AND draft_revision = $2`,
		j.draft, j.draftRev).Scan(&existing, &existingDigest); {
	case err == nil:
		same := string(existingDigest) == string(digest[:])
		switch {
		case same && opState == "succeeded" && opRelease.String == existing:
			return existing, nil, nil
		case !same:
			return "", refuse(http.StatusConflict, "conflict", "the draft revision was published with other content").
				with("release", existing), nil
		}
		return existing, nil, a.finishPublish(ctx, tx, j, "succeeded", map[string]any{"release": existing}, nil,
			map[string]any{"type": "succeeded", "release": existing})
	case !errors.Is(err, sql.ErrNoRows):
		return "", nil, err
	}
	// Read after the machine states are locked, so a save that held them is seen (§11.1).
	if ref, err := savedCluster(ctx, tx, j.cluster); ref != nil || err != nil {
		return "", ref, err
	}
	if ref, err := checkInputs(j, u, draftState, draftRev, heads, locked, bases, moved, thinned, scopes, names, held, recovery); ref != nil || err != nil {
		return "", ref, err
	}
	if ref := checkAdoptedHeads(heads, headRows); ref != nil {
		return "", ref, nil
	}
	if ref := checkSharedPins(pins, headRows, heads); ref != nil {
		return "", ref, nil
	}
	if ref, err := checkHostnameSwap(ctx, tx, j.cluster, u); ref != nil || err != nil {
		return "", ref, err
	}

	for _, m := range u.machines {
		images := compiledImages{kubernetes: u.renderer.KubernetesVersion, unnamed: m.images.Unnamed, record: u.renderer.KubernetesVersion}
		if ref, err := a.publicationEvidence(ctx, tx, j, m.machine, m.observation, u.renderer.Contract, images, true); ref != nil || err != nil {
			return "", ref, err
		}
		if ref, err := imageNameRefusal(ctx, tx, m); ref != nil || err != nil {
			return "", ref, err
		}
	}
	if err := seedStatuses(ctx, tx, u.statuses); err != nil {
		return "", nil, err
	}
	if ref, err := recheckStatuses(ctx, tx, u); ref != nil || err != nil {
		return "", ref, err
	}

	rel := id.New(id.Release)
	r := u.renderer
	// The time is an order: read under the machine locks above, and always later than the cluster's latest release,
	// so it follows the order in which releases become Desired. A standing rule's match compares it (matching.go).
	// After a clock that ran ahead is corrected, it runs ahead until the clock catches up.
	if _, err := tx.ExecContext(ctx, `INSERT INTO release (id, cluster, draft, draft_revision, digest, contract,
		machinery_version, machinery_checksum, kubernetes_version, operation, published_by, published_role, epoch,
		published_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, greatest(clock_timestamp(),
			(SELECT max(published_at) + interval '1 microsecond' FROM release WHERE cluster = $2)))`,
		rel, j.cluster, j.draft, j.draftRev, digest[:], r.Contract, r.MachineryVersion, r.MachineryChecksum,
		r.KubernetesVersion, j.op, by, role, epoch); err != nil {
		return "", nil, err
	}
	// The heads move before the release's sources are written, so each source names the head
	// revision the release left its head at (ruling R10).
	for i := range heads {
		h := &heads[i]
		from := h.base // an adoption entry's base is the adoption counter
		if h.moves() {
			if ref, err := moveHead(ctx, tx, j.cluster, h); err != nil || ref != nil {
				return "", ref, err
			}
			from = h.adoptionBase
		}
		if h.adopts() || h.adoption() {
			if err := adopt(ctx, tx, j.cluster, h, from); err != nil {
				return "", nil, err
			}
		}
	}
	if ref, err := checkOneScope(ctx, tx, j.draft); ref != nil || err != nil {
		return "", ref, err
	}
	for _, h := range heads {
		if !h.sourced() {
			continue
		}
		k := headKinds[h.kind]
		name, machine := sql.NullString{String: h.key, Valid: h.kind != "assignment"}, sql.NullString{String: h.key, Valid: h.kind == "assignment"}
		if h.pinned || h.adopts() || h.adoption() {
			// A pin-only source has no adoption; the others record the one the draft set or removed.
			counter := sql.NullInt64{Int64: int64(h.adoptionActual), Valid: !h.pinned}
			if _, err := tx.ExecContext(ctx, `INSERT INTO release_source (release, cluster, kind, `+h.kind+`, name, `+
				k.revision+`, previous_`+k.revision+`, scope, adoption_revision) VALUES ($1, $2, $3, $4, $5, $6, $7, 'library', $8)`,
				rel, j.cluster, h.kind, h.head, name, nullable(h.revision), nullable(h.previous), counter); err != nil {
				return "", nil, err
			}
			continue
		}
		if h.adopted {
			// The adoption the release compiled, unchanged: its counter, the same revision before it.
			if _, err := tx.ExecContext(ctx, `INSERT INTO release_source (release, cluster, kind, `+h.kind+`, name, `+
				k.revision+`, previous_`+k.revision+`, scope, adoption_revision) VALUES ($1, $2, $3, $4, $5, $6, $6, 'library', $7)`,
				rel, j.cluster, h.kind, h.head, name, h.revision, h.base); err != nil {
				return "", nil, err
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO release_source (release, cluster, kind, `+h.kind+`, name, machine, `+
			k.revision+`, head_revision) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, rel, j.cluster, h.kind, h.head, name, machine,
			sql.NullString{String: h.revision, Valid: h.revision != ""}, h.base); err != nil {
			return "", nil, err
		}
	}
	// The machines come after the sources, so each one's content-equal verdict reads the release's stored
	// sources beside the Applied release's (persistence-api.md §17.87); the machine's source reference is
	// deferred, and nothing between reads release_machine.
	for _, m := range u.machines {
		equal, err := contentEqualApplied(ctx, tx, rel, m)
		if err != nil {
			return "", nil, err
		}
		if err := insertReleaseMachine(ctx, tx, rel, j.cluster, m, equal); err != nil {
			return "", nil, err
		}
	}
	// The unit's records agree with the declarations of the sources the release now names; a
	// disagreement is the unit's defect, which a retry would repeat (ruling R16).
	mismatch, err := checkDeclarations(ctx, tx, rel, u)
	if err != nil {
		return "", nil, err
	}
	if mismatch != "" {
		a.o.logf("publication %s: %s", j.op, mismatch)
		return "", refuse(http.StatusInternalServerError, "internal-error",
			"the compiled release disagrees with its sources' reference declarations; "+noRelease), nil
	}
	for _, m := range u.machines {
		if err := insertDependencies(ctx, tx, rel, m); err != nil {
			return "", nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE machine_state SET desired = $2, revision = revision + 1 WHERE machine = ANY ($1)`,
		covered, rel); err != nil {
		return "", nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE draft SET state = 'published', release = $2, revision = revision + 1,
		etag_token = $3 WHERE id = $1`, j.draft, rel, etagToken()); err != nil {
		return "", nil, err
	}
	// The digest the release carries is the one its stored rows give (ruling R14).
	stored, err := releaseDigest(ctx, tx, rel)
	if err != nil {
		return "", nil, err
	}
	if stored != digest {
		return "", nil, fmt.Errorf("release %s: the stored rows give another digest", rel)
	}
	if err := a.finishPublish(ctx, tx, j, "succeeded", map[string]any{"release": rel}, nil,
		map[string]any{"type": "succeeded", "release": rel}); err != nil {
		return "", nil, err
	}
	return rel, nil, nil
}

// checkInputs compares what the commit read under its locks with what the draft and the
// compilation bound (§6.2): the draft open at the bound revision; stale input in its three forms
// (§4.2), heads in id order, then machines; for an assignment change, no operation holding the
// machine's scope (execution-recovery §8 invariant 9) and, in recovery mode, the scope released
// (§12.2). A changed assignment of a machine the release does not cover is the unit's defect, and
// an error (ruling R13).
func checkInputs(j publishJob, u releaseUnit, draftState string, draftRev int, heads, locked []sourceHead,
	bases map[string]string, moved map[string][2]string, thinned []string, scopes, names, held map[string]string, recovery bool) (*refusal, error) {
	switch {
	case draftState != "open":
		return refuse(http.StatusConflict, "conflict", "the draft is no longer open").with("draft", j.draft), nil
	case draftRev != j.draftRev:
		return refuse(http.StatusConflict, "conflict", "the draft moved after the publication bound it").with("draft", j.draft), nil
	}
	conflicts := []map[string]any{}
	for _, h := range locked {
		switch {
		case h.head == "":
		case h.adoption():
			if h.actual != h.base {
				conflicts = append(conflicts, map[string]any{"head": h.head, "scope": "adoption",
					"expected": counterOrAbsent(h.base), "actual": counterOrAbsent(h.actual)})
			}
		case h.changed && h.base == 0:
			conflicts = append(conflicts, map[string]any{"head": h.head, "expected": "absent", "actual": h.actual})
		case h.actual != h.base:
			c := map[string]any{"head": h.head, "expected": h.base, "actual": h.actual}
			if h.adopted {
				c["scope"] = "adoption"
			}
			conflicts = append(conflicts, c)
		}
		if h.head != "" && h.adopts() && h.adoptionActual != h.adoptionBase {
			conflicts = append(conflicts, map[string]any{"head": h.head, "scope": "adoption",
				"expected": counterOrAbsent(h.adoptionBase), "actual": counterOrAbsent(h.adoptionActual)})
		}
	}
	machines := slices.Clone(u.machines)
	slices.SortFunc(machines, func(x, y unitMachine) int { return strings.Compare(x.machine, y.machine) })
	// A thinned entry holds only while Applied still is what it was thinned from (§3.2.2).
	for _, m := range slices.Sorted(maps.Keys(moved)) {
		conflicts = append(conflicts, map[string]any{"machine": m, "parent": moved[m][0], "root": rootOrAbsent(moved[m][1])})
	}
	for _, m := range machines {
		if b := bases[m.machine]; b != m.importBase {
			actual := any(b)
			if b == "" {
				actual = "absent"
			}
			conflicts = append(conflicts, map[string]any{"machine": m.machine, "expected": m.importBase, "actual": actual})
		}
		// The name form (§4.2): compilation may have filled the name into the hostname, so a rename
		// since the snapshot is refused for every covered machine, filled or not. A string or null
		// each side, never "absent".
		if n := names[m.machine]; n != m.name {
			conflicts = append(conflicts, map[string]any{"machine": m.machine, "expected": nameOrNull(m.name), "actual": nameOrNull(n)})
		}
	}
	// A machine covered now that the unit does not cover (ruling R21').
	for _, m := range slices.Sorted(maps.Keys(bases)) {
		if b := bases[m]; b != "" && !slices.ContainsFunc(machines, func(x unitMachine) bool { return x.machine == m }) {
			conflicts = append(conflicts, map[string]any{"machine": m, "expected": "absent", "actual": b})
		}
	}
	if len(conflicts) > 0 {
		return refuse(http.StatusConflict, "stale-input", fmt.Sprintf("Publication refused: %d input(s) moved.", len(conflicts))).
			with("conflicts", conflicts), nil
	}
	// The end of an apply can move the configuration the entry was thinned from, and the release would then hold
	// a split that no longer counts (§3.2.2).
	for _, m := range thinned {
		if op := held[m]; op != "" {
			return refuse(http.StatusConflict, "scope-busy", "The apply "+op+" on the machine has not ended, so a draft that thins "+
				"its import base is not published. Wait until it has ended, then publish again. If that apply changed "+
				"the applied imported configuration, publishing is refused, and you start again from the new one.").
				with("scope", m).with("operation", op), nil
		}
	}
	for _, h := range heads {
		if !h.changed || h.kind != "assignment" {
			continue
		}
		scope, covered := scopes[h.key]
		switch {
		case !covered:
			return nil, fmt.Errorf("the draft changes the assignment of machine %s, which the release does not cover", h.key)
		case held[h.key] != "":
			return refuse(http.StatusConflict, "scope-busy", "an operation holds the machine scope; its assignment cannot change").
				with("scope", h.key).with("operation", held[h.key]), nil
		case recovery && scope != "released":
			return refuse(http.StatusConflict, "recovery-mode-active",
				"recovery mode refuses an assignment change on a scope not released in the current epoch").with("scope", h.key), nil
		}
	}
	return nil, nil
}

// recheckStatuses locks every named version's status FOR SHARE in dep order, rows a concurrent
// publication inserted included, and refuses one recorded other than retained not before
// publication began classifying that version (dependency monitor §5.2).
func recheckStatuses(ctx context.Context, tx *sql.Tx, u releaseUnit) (*refusal, error) {
	type key struct {
		provider, object string
		version          int64
		created          string
	}
	began := map[key]time.Time{}
	for _, s := range u.statuses {
		began[key{string(s.provider), s.object, s.version, createdText(s.result.Created)}] = s.began
	}
	type version struct {
		provider, object string
		version          int64
	}
	var providers, objects []string
	var versions []int64
	named := map[version]string{} // the creation time the unit names
	name := func(provider string, d unitDependency) error {
		k := key{provider, d.object, d.version, createdText(d.created)}
		if _, ok := began[k]; !ok {
			return fmt.Errorf("the %s dependency %s version %d has no classification", provider, d.object, d.version)
		}
		v := version{provider, d.object, d.version}
		if c, ok := named[v]; ok && c != k.created {
			return fmt.Errorf("the %s dependency %s version %d is named under two creation times", provider, d.object, d.version)
		} else if !ok {
			named[v] = k.created
			providers, objects, versions = append(providers, k.provider), append(objects, k.object), append(versions, k.version)
		}
		return nil
	}
	for _, m := range u.machines {
		for _, d := range slices.Concat(m.effective, m.reproduction) {
			if err := name("kv", d); err != nil {
				return nil, err
			}
		}
		if err := name("transit", m.encryption); err != nil {
			return nil, err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT provider, object, version, created, class, recorded_at FROM dependency_status
		WHERE (provider, object, version) IN (SELECT * FROM unnest($1::text[], $2::text[], $3::bigint[]))
		ORDER BY id FOR SHARE`, providers, objects, versions)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ref *refusal
	for rows.Next() {
		var k key
		var class string
		var recorded time.Time
		if err := rows.Scan(&k.provider, &k.object, &k.version, &k.created, &class, &recorded); err != nil {
			return nil, err
		}
		if k.created != named[version{k.provider, k.object, k.version}] {
			// A Transit key version keeps the identity of each key it was created under; a KV
			// version holds one, so another means the version was created again (PA §6.1).
			if ref == nil && k.provider == string(classify.KV) {
				ref = refuse(http.StatusUnprocessableEntity, "validation-failed",
					fmt.Sprintf("Publication refused: the kv dependency %s version %d was recorded under another creation time.",
						k.object, k.version)).
					with("dependency", map[string]any{"provider": k.provider, "object": k.object, "version": k.version,
						"reason": compile.ReasonCreatedChanged})
			}
			continue
		}
		// Not before: a transition recorded at the instant publication began may follow its request.
		if ref == nil && class != string(classify.Retained) && !recorded.Before(began[k]) {
			ref = refuse(http.StatusUnprocessableEntity, "validation-failed",
				fmt.Sprintf("Publication refused: the %s dependency %s version %d was recorded %s after publication classified it.",
					k.provider, k.object, k.version, class)).
				with("dependency", map[string]any{"provider": k.provider, "object": k.object, "version": k.version})
		}
	}
	return ref, rows.Err()
}

// draftHeads reads the draft's source entries with the head each names, if one exists yet: a
// cluster entry's is its cluster's, a shared one's the shared head of its name.
func draftHeads(ctx context.Context, tx *sql.Tx, draft string) ([]sourceHead, error) {
	var out []sourceHead
	err := eachRow(ctx, tx, `SELECT e.kind, coalesce(e.name, e.machine),
			coalesce(e.fragment_revision, e.profile_revision, e.assignment_revision, ''), coalesce(e.base, 0),
			coalesce(f.id, p.id, a.id, ''), e.scope = 'library', coalesce(e.adoption_base, 0), e.adoption
		FROM draft_source_entry e
		LEFT JOIN fragment f ON e.kind = 'fragment' AND f.owner = e.owner AND f.name = e.name
		LEFT JOIN profile p ON e.kind = 'profile' AND p.owner = e.owner AND p.name = e.name
		LEFT JOIN assignment a ON e.kind = 'assignment' AND a.machine = e.machine
		WHERE e.draft = $1`, draft, func(row *sql.Rows) error {
		h := sourceHead{changed: true}
		if err := row.Scan(&h.kind, &h.key, &h.revision, &h.base, &h.head, &h.shared, &h.adoptionBase, &h.adopted); err != nil {
			return err
		}
		out = append(out, h)
		return nil
	})
	return out, err
}

// sharedPin is one pin of a shared profile revision the draft proposes (an adopted one's pins are
// taken as written): the profile, the pin's
// position, the fragment revision, its name and the name's shared head ("" with none).
type sharedPin struct {
	profile              string
	position             int
	revision, name, head string
}

func sharedPins(ctx context.Context, tx *sql.Tx, draft string) ([]sharedPin, error) {
	var out []sharedPin
	err := eachRow(ctx, tx, `SELECT e.name, p.position, p.fragment_revision, f.name, coalesce(h.id, '')
		FROM draft_source_entry e
		JOIN profile_revision_fragment p ON p.revision = e.profile_revision
		JOIN fragment_revision f ON f.id = p.fragment_revision
		LEFT JOIN fragment h ON h.owner = 'library' AND h.name = f.name
		WHERE e.draft = $1 AND e.scope = 'library' AND NOT e.adoption ORDER BY e.name, p.position`, draft, func(row *sql.Rows) error {
		var p sharedPin
		if err := row.Scan(&p.profile, &p.position, &p.revision, &p.name, &p.head); err != nil {
			return err
		}
		out = append(out, p)
		return nil
	})
	return out, err
}

// lockTarget is one row of T3's pass over heads: a head, or the cluster's adoption of a shared
// one, which takes that head's place in the id order, after it (§6.2).
type lockTarget struct {
	head     string
	adoption bool
}

// lockedRow is what that lock read: the name or machine, the head revision or adoption counter (0:
// no adoption yet) and the revision it is at ("" removed).
type lockedRow struct {
	key, revision string
	counter       int
}

// lockSources takes, in one pass in id order, one row at a time, every existing head the release
// changes or uses and every adoption it uses or sets, FOR UPDATE where it writes and FOR SHARE
// where it holds, with FOR SHARE too the shared head each pin of a proposed shared profile is
// checked against and the shared head of each adoption entry (persistence-api.md §3.1.1). It
// gives each source its name and the counters read, and answers every row read.
func lockSources(ctx context.Context, tx *sql.Tx, cluster string, heads []sourceHead, pins []sharedPin) (map[lockTarget]lockedRow, error) {
	type want struct {
		kind   string
		update bool
	}
	wanted := map[lockTarget]want{}
	add := func(t lockTarget, kind string, update bool) {
		wanted[t] = want{kind, update || wanted[t].update}
	}
	used := map[lockTarget]bool{}
	for _, h := range heads {
		if h.pinned || h.head == "" {
			continue
		}
		t := lockTarget{h.head, h.adopted}
		if used[t] {
			return nil, fmt.Errorf("head %s used twice", h.head)
		}
		used[t] = true
		add(t, h.kind, h.changed)
		if h.adopts() {
			add(lockTarget{h.head, true}, h.kind, true)
		}
		// An adoption entry holds its shared head, which another cluster's publication can
		// remove; a removal of an adoption reads no head.
		if h.adoption() && h.revision != "" {
			add(lockTarget{h.head, false}, h.kind, false)
		}
	}
	for _, p := range pins {
		if p.head != "" {
			add(lockTarget{p.head, false}, "fragment", false)
		}
	}
	order := slices.SortedFunc(maps.Keys(wanted), func(x, y lockTarget) int {
		after := func(t lockTarget) int {
			if t.adoption {
				return 1
			}
			return 0
		}
		return cmp.Or(strings.Compare(x.head, y.head), cmp.Compare(after(x), after(y)))
	})
	rows := map[lockTarget]lockedRow{}
	for _, t := range order {
		w := wanted[t]
		k, ok := headKinds[w.kind]
		if !ok {
			return nil, fmt.Errorf("head %s of an unknown kind", t.head)
		}
		mode := "SHARE"
		if w.update {
			mode = "UPDATE"
		}
		query, args := `SELECT `+k.key+`, head_revision, coalesce(head_revision_id, '') FROM `+k.table+` WHERE id = $1 FOR `+mode,
			[]any{t.head}
		if t.adoption {
			// The cluster's adoption, in its shared head's place; an unchanged one reads no head (§6.2).
			query = `SELECT name, adoption_revision, coalesce(` + k.revision + `, '') FROM library_adoption
				WHERE cluster = $1 AND ` + k.table + ` = $2 FOR ` + mode
			args = []any{cluster, t.head}
		}
		var r lockedRow
		// Only the adoption a shared edit writes may not exist yet.
		if err := tx.QueryRowContext(ctx, query, args...).Scan(&r.key, &r.counter, &r.revision); err != nil &&
			!(errors.Is(err, sql.ErrNoRows) && t.adoption && w.update) {
			return nil, err
		}
		rows[t] = r
	}
	for i := range heads {
		h := &heads[i]
		if h.pinned || h.head == "" {
			continue
		}
		r := rows[lockTarget{h.head, h.adopted}]
		if h.adoption() { // its row may not exist yet, and its name is the entry's
			h.actual, h.previous = r.counter, r.revision
			continue
		}
		h.key, h.actual = r.key, r.counter
		if h.adopts() {
			a := rows[lockTarget{h.head, true}]
			h.adoptionActual, h.previous = a.counter, a.revision
		}
	}
	return rows, nil
}

// appearedAssignments are the assignment heads with a revision of covered machines that heads,
// the release's sources as locked, do not hold: another publication introduced each since the
// snapshot, which compiled its machine with no assignment (persistence-api.md §4.2). Each is
// answered as an introduced head that exists, so checkInputs refuses it, expected absent. Only a
// publication writes an assignment head, and each holds every machine state of its cluster until
// COMMIT, so this read, made under those locks, sees every earlier one.
func appearedAssignments(ctx context.Context, tx *sql.Tx, covered []string, heads []sourceHead) ([]sourceHead, error) {
	held := map[string]bool{}
	for _, h := range heads {
		if h.kind == "assignment" {
			held[h.key] = true
		}
	}
	var out []sourceHead
	err := eachRow(ctx, tx, `SELECT machine, id, head_revision FROM assignment
		WHERE machine = ANY ($1) AND head_revision_id IS NOT NULL`, covered, func(row *sql.Rows) error {
		h := sourceHead{kind: "assignment", changed: true}
		if err := row.Scan(&h.key, &h.head, &h.actual); err != nil {
			return err
		}
		if !held[h.key] {
			out = append(out, h)
		}
		return nil
	})
	return out, err
}

// checkSharedPins holds each pin of a proposed shared profile to its fragment's shared head, as
// locked, or the draft's shared proposal (§3.1.1).
func checkSharedPins(pins []sharedPin, rows map[lockTarget]lockedRow, heads []sourceHead) *refusal {
	proposed := map[string]string{}
	for _, h := range heads {
		if h.shared && !h.adopted && h.kind == "fragment" { // an adoption entry proposes nothing
			proposed[h.key] = h.revision
		}
	}
	for _, p := range pins {
		if rows[lockTarget{head: p.head}].revision != p.revision && proposed[p.name] != p.revision {
			return pinRefusal(sharedPinDetail, p.profile, p.position, p.revision)
		}
	}
	return nil
}

// adopt sets the cluster's adoption of h's shared head to h's revision ("" removes it, keeping
// the row), from the counter base the draft was edited at, or inserts its first one (base 0);
// h.adoptionActual becomes the counter the release leaves it at. The commit holds every machine
// state of the cluster, so no other publication of the cluster writes its adoptions meanwhile.
func adopt(ctx context.Context, tx *sql.Tx, cluster string, h *sourceHead, base int) error {
	k := headKinds[h.kind]
	if base == 0 {
		h.adoptionActual = 1
		_, err := tx.ExecContext(ctx, `INSERT INTO library_adoption (cluster, kind, name, `+k.table+`, `+k.revision+`,
			adoption_revision, etag_token) VALUES ($1, $2, $3, $4, $5, 1, $6)`,
			cluster, h.kind, h.key, h.head, h.revision, etagToken())
		return err
	}
	return tx.QueryRowContext(ctx, `UPDATE library_adoption SET `+k.revision+` = $4, adoption_revision = adoption_revision + 1,
		etag_token = $5 WHERE cluster = $1 AND kind = $2 AND name = $3 AND adoption_revision = $6 RETURNING adoption_revision`,
		cluster, h.kind, h.key, nullable(h.revision), etagToken(), base).Scan(&h.adoptionActual)
}

// checkAdoptedHeads refuses an adoption entry whose shared head, as locked, holds no revision or
// does not exist (persistence-api.md §3.1.1, rule library-removed).
func checkAdoptedHeads(heads []sourceHead, rows map[lockTarget]lockedRow) *refusal {
	for _, h := range heads {
		if h.adoption() && h.revision != "" && rows[lockTarget{head: h.head}].revision == "" {
			return refuse(http.StatusUnprocessableEntity, "validation-failed",
				"Publication refused: the shared name an entry adopts has been removed from the library.").
				with("rule", "library-removed").with("kind", h.kind).with("name", h.key)
		}
	}
	return nil
}

// checkOneScope refuses a publication after which the cluster would hold a name the draft has an
// entry for both as its own and by adoption (persistence-api.md §3.1.1, rule name-in-two-scopes).
// It runs once the commit's heads and adoptions are written. Only a publication writes a
// cluster's heads and adoptions, and each holds every machine state of its cluster until COMMIT,
// so this statement sees what an earlier one of the cluster committed.
func checkOneScope(ctx context.Context, tx *sql.Tx, draft string) (*refusal, error) {
	var kind, name string
	err := tx.QueryRowContext(ctx, `SELECT e.kind, e.name FROM draft_source_entry e
		JOIN library_adoption a ON a.cluster = e.cluster AND a.kind = e.kind AND a.name = e.name
			AND coalesce(a.fragment_revision, a.profile_revision) IS NOT NULL
		WHERE e.draft = $1 AND (
			e.kind = 'fragment' AND EXISTS (SELECT FROM fragment h WHERE h.cluster = e.cluster AND h.name = e.name
				AND h.head_revision_id IS NOT NULL)
			OR e.kind = 'profile' AND EXISTS (SELECT FROM profile h WHERE h.cluster = e.cluster AND h.name = e.name
				AND h.head_revision_id IS NOT NULL))
		ORDER BY e.kind, e.name LIMIT 1`, draft).Scan(&kind, &name)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return refuse(http.StatusUnprocessableEntity, "validation-failed",
		"Publication refused: the cluster would hold a name both as its own and as shared.").
		with("rule", "name-in-two-scopes").with("kind", kind).with("name", name), nil
}

// counterOrAbsent is an adoption counter as a conflict answers it.
func counterOrAbsent(n int) any {
	if n == 0 {
		return "absent"
	}
	return n
}

// moveHead points a changed head at its revision, from the base the author edited, or inserts
// the head of a name the draft introduces at head revision 1; h.base becomes the head revision
// the release leaves it at. A name has no row to lock until it is introduced: another publication
// that introduced it meanwhile fails the insert at the unique index once it commits, and the
// commit refuses stale-input naming that head (§6.2).
func moveHead(ctx context.Context, tx *sql.Tx, cluster string, h *sourceHead) (*refusal, error) {
	k := headKinds[h.kind]
	rev := sql.NullString{String: h.revision, Valid: h.revision != ""}
	// The update refuses another layer than the head's; a draft staged before that check still can
	// hold one, which the head's foreign key would refuse.
	if h.kind == "fragment" && h.head != "" && h.revision != "" {
		var other bool
		if err := tx.QueryRowContext(ctx, `SELECT h.layer <> r.layer FROM fragment h, fragment_revision r
			WHERE h.id = $1 AND r.id = $2`, h.head, h.revision).Scan(&other); err != nil {
			return nil, err
		}
		if other {
			return layerRefusal("Publication refused: a fragment's name keeps the layer it was published in.", h.key), nil
		}
	}
	if h.head != "" {
		return nil, tx.QueryRowContext(ctx, `UPDATE `+k.table+` SET head_revision_id = $2, head_revision = head_revision + 1,
			etag_token = $3 WHERE id = $1 AND head_revision = $4 RETURNING head_revision`,
			h.head, rev, etagToken(), h.base).Scan(&h.base)
	}
	if _, err := tx.ExecContext(ctx, `SAVEPOINT introduce`); err != nil {
		return nil, err
	}
	err := insertHead(ctx, tx, h, rev)
	var pe *pgconn.PgError
	if !errors.As(err, &pe) || pe.Code != "23505" {
		if err == nil {
			_, err = tx.ExecContext(ctx, `RELEASE SAVEPOINT introduce`)
		}
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `ROLLBACK TO SAVEPOINT introduce`); err != nil {
		return nil, err
	}
	// The winner's head: a shared one belongs to no cluster, and two clusters meet at its name.
	key := `machine = $1`
	args := []any{h.key}
	switch {
	case h.shared:
		key = `owner = 'library' AND name = $1`
	case h.kind != "assignment":
		key, args = `cluster = $1 AND name = $2`, []any{cluster, h.key}
	}
	var other string
	var actual int
	if err := tx.QueryRowContext(ctx, `SELECT id, head_revision FROM `+k.table+` WHERE `+key, args...).Scan(&other, &actual); err != nil {
		return nil, fmt.Errorf("%s %s: %w after %w", h.kind, h.key, err, pe)
	}
	return refuse(http.StatusConflict, "stale-input", "Publication refused: 1 input(s) moved.").
		with("conflicts", []map[string]any{{"head": other, "expected": "absent", "actual": actual}}), nil
}

// insertHead inserts the head of a name the draft introduces at head revision 1, at its
// revision's scope: the cluster's, or shared for a revision of no cluster.
func insertHead(ctx context.Context, tx *sql.Tx, h *sourceHead, rev sql.NullString) error {
	k := headKinds[h.kind]
	h.head = id.New(k.prefix)
	h.base = 1
	var q string
	switch h.kind {
	case "fragment":
		q = `INSERT INTO fragment (id, cluster, scope, name, layer, head_revision_id, head_revision, etag_token, created_at)
			SELECT $1, cluster, CASE WHEN cluster IS NULL THEN 'library' ELSE 'cluster' END, name, layer, id, 1, $3, now()
			FROM fragment_revision WHERE id = $2`
	case "profile":
		q = `INSERT INTO profile (id, cluster, scope, name, head_revision_id, head_revision, etag_token, created_at)
			SELECT $1, cluster, CASE WHEN cluster IS NULL THEN 'library' ELSE 'cluster' END, name, id, 1, $3, now()
			FROM profile_revision WHERE id = $2`
	default:
		q = `INSERT INTO assignment (id, cluster, machine, head_revision_id, head_revision, etag_token, created_at)
			SELECT $1, cluster, machine, id, 1, $3, now() FROM assignment_revision WHERE id = $2`
	}
	res, err := tx.ExecContext(ctx, q, h.head, rev, etagToken())
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("%s %s: the draft introduces it without a revision", h.kind, h.key)
	}
	return nil
}

// seedStatuses inserts a retained status for each version the unit classified that has none, in
// (provider, object, version, created) order (dependency monitor §5.2). A KV version holds one
// identity (PA §3): a status of it under another creation time, a concurrent publication's
// included once that commits, keeps the version, and recheckStatuses refuses.
func seedStatuses(ctx context.Context, tx *sql.Tx, statuses []unitStatus) error {
	ordered := slices.Clone(statuses)
	slices.SortFunc(ordered, func(x, y unitStatus) int {
		return cmp.Or(strings.Compare(string(x.provider), string(y.provider)), strings.Compare(x.object, y.object),
			cmp.Compare(x.version, y.version), strings.Compare(createdText(x.result.Created), createdText(y.result.Created)))
	})
	for _, s := range ordered {
		if s.result.Class != classify.Retained {
			return fmt.Errorf("a %s status of class %s reached the publication commit", s.provider, s.result.Class)
		}
		var deletion sql.NullTime
		if s.result.Reason == classify.DeletionScheduled {
			deletion = sql.NullTime{Time: s.result.Deletion, Valid: true}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO dependency_status (id, provider, object, version, created, class, reason,
			deletion_observed, first_retained_at, observed_from, recorded_at, answer_date)
			VALUES ($1, $2, $3, $4, $5, 'retained', $6, $7, $8, $8, clock_timestamp(), $9)
			ON CONFLICT DO NOTHING`,
			id.New(id.Dependency), string(s.provider), s.object, s.version, createdText(s.result.Created),
			sql.NullString{String: string(s.result.Reason), Valid: s.result.Reason != classify.None}, deletion, s.began,
			sql.NullTime{Time: s.result.Date, Valid: !s.result.Date.IsZero()}); err != nil {
			return err
		}
	}
	return nil
}

// nameOrNull is a machine name as the name form of a conflict answers it: null for no name.
func nameOrNull(name string) any {
	if name == "" {
		return nil
	}
	return name
}

// createdText is a provider creation time as the status and dependency rows keep it: RFC 3339 in
// UTC with its nanoseconds, trailing zeros dropped.
func createdText(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// insertReleaseMachine writes m's row; contentEqual is the Applied digest the release equals in content, or nil.
func insertReleaseMachine(ctx context.Context, tx *sql.Tx, rel, cluster string, m unitMachine, contentEqual []byte) error {
	records := make([]provenanceRecord, 0, len(m.provenance))
	for _, r := range m.provenance {
		p := provenanceRecord{Reference: r.Reference, Version: r.Version, Encoding: r.Encoding,
			Source: provenanceSource{Revision: r.Source.Revision, Digest: r.Source.Digest, Path: r.SourcePath, Occurrence: r.Occurrence},
			Output: r.Output}
		if r.Member >= 0 {
			p.Member = &r.Member
		}
		if r.OverriddenBy != nil {
			p.OverriddenBy = &provenanceOrigin{Revision: r.OverriddenBy.Revision, Digest: r.OverriddenBy.Digest}
		}
		records = append(records, p)
	}
	provenance, err := json.Marshal(records)
	if err != nil {
		return err
	}
	cipherDigest := sha256.Sum256([]byte(m.ciphertext))
	var redacted sql.NullString
	if m.redacted != nil {
		redacted = sql.NullString{String: *m.redacted, Valid: true}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO release_machine (release, cluster, machine, import_base_revision,
		assignment_revision, mode, ciphertext, ciphertext_digest, configuration_digest, redacted, provenance, key_name, publication_observation,
		form_only, hostname_source, hostname_name, node_name_recorded, node_name, machine_role, content_equal_applied)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, true, $17, nullif($18, ''), $19)`, rel, cluster, m.machine, m.importBase,
		sql.NullString{String: m.assignment, Valid: m.assignment != ""}, m.mode, string(m.ciphertext), cipherDigest[:],
		m.configuration[:], redacted, string(provenance), m.encryption.object, m.observation, m.formOnly,
		string(m.hostname.Source), sql.NullString{String: m.hostname.Name, Valid: m.hostname.Name != ""}, m.nodeName, m.role, contentEqual)
	return err
}

func insertDependencies(ctx context.Context, tx *sql.Tx, rel string, m unitMachine) error {
	insert := func(kind, prov string, d unitDependency, withSource bool) error {
		var source, path sql.NullString
		var digest []byte
		var occurrence sql.NullInt64
		if withSource {
			source, path = sql.NullString{String: d.source, Valid: true}, sql.NullString{String: d.path, Valid: true}
			digest, occurrence = d.digest[:], sql.NullInt64{Int64: int64(d.occurrence), Valid: true}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO dependency (release, machine, kind, provider, object, version, created,
			reference, source_revision, source_digest, path, occurrence)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`, rel, m.machine, kind, prov, d.object, d.version,
			createdText(d.created), sql.NullString{String: d.reference, Valid: d.reference != ""}, source, digest, path, occurrence)
		return err
	}
	for _, d := range m.effective {
		if err := insert("effective", "kv", d, false); err != nil {
			return err
		}
	}
	for _, d := range m.reproduction {
		if err := insert("reproduction", "kv", d, true); err != nil {
			return err
		}
	}
	return insert("encryption", "transit", m.encryption, false)
}

// finishPublish moves j's running operation to state with its result or problem, clears its
// owner and lease, and appends the terminal event (§8.2), fenced on this owner's generation and
// epoch.
func (a *API) finishPublish(ctx context.Context, tx *sql.Tx, j publishJob, state string, result, problem, entry map[string]any) error {
	// An owner's own transition requires its epoch to be the current one (§5.1), read here also in
	// the failure transaction, which takes no other lock first.
	var current string
	if err := tx.QueryRowContext(ctx, `SELECT epoch FROM installation_state FOR SHARE`).Scan(&current); err != nil {
		return err
	}
	if current != a.d.owner.Epoch {
		return staging.ErrFenced
	}
	// T3 already holds the row; the failure transaction takes it here. Under the lock the lease
	// is compared with the current time: an owner whose lease lapsed, even with no other claim
	// yet, ends nothing (§5.1).
	if err := lockOperation(ctx, tx, j.op); err != nil {
		return err
	}
	var n int
	err := tx.QueryRowContext(ctx, `UPDATE operation SET state = $5, result = $6::jsonb, error = $7::jsonb,
		owner = NULL, owner_epoch = NULL, lease_until = NULL, last_event = last_event + 1
		WHERE id = $1 AND owner = $2 AND owner_gen = $3 AND owner_epoch = $4 AND state = 'running'
			AND lease_until > clock_timestamp() RETURNING last_event`,
		j.op, a.d.owner.ID, j.gen, a.d.owner.Epoch, state, jsonOrNull(result), jsonOrNull(problem)).Scan(&n)
	if err != nil {
		return a.fenced(err)
	}
	b, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO operation_event (operation, number, epoch, kind, entry, at)
		VALUES ($1, $2, $3, 'publish', $4, clock_timestamp())`, j.op, n, a.d.owner.Epoch, string(b))
	return err
}

// releaseContent is what a release's digest covers (ruling R14): its cluster, draft revision and
// renderer record, each source by kind and name (or machine) with its revision ("" for a removal),
// and each machine with its import base, assignment revision, mode and configuration digest. No
// head identifier, ciphertext or time.
type releaseContent struct {
	cluster, draft string
	draftRev       int
	renderer       rendererBody
	sources        []contentSource
	machines       []contentMachine
}

type contentSource struct{ kind, key, revision string }

type contentMachine struct {
	machine, importBase, assignment, mode string
	configuration                         []byte
}

// digest is SHA-256 over a versioned encoding of c in which every string is length-prefixed and
// sources and machines are sorted, so no two contents share an encoding. A release that moves a
// name between scopes has two sources of one kind and name, so the revision orders them.
func (c releaseContent) digest() [32]byte {
	h := sha256.New()
	put := func(s string) {
		_ = binary.Write(h, binary.BigEndian, uint64(len(s)))
		h.Write([]byte(s))
	}
	count := func(n int) { _ = binary.Write(h, binary.BigEndian, uint64(n)) }
	sources := slices.Clone(c.sources)
	slices.SortFunc(sources, func(x, y contentSource) int {
		return cmp.Or(strings.Compare(x.kind, y.kind), strings.Compare(x.key, y.key), strings.Compare(x.revision, y.revision))
	})
	machines := slices.Clone(c.machines)
	slices.SortFunc(machines, func(x, y contentMachine) int { return strings.Compare(x.machine, y.machine) })

	put("bronzeward-release-digest/1")
	put(c.cluster)
	put(c.draft)
	count(c.draftRev)
	put(c.renderer.Contract)
	put(c.renderer.MachineryVersion)
	put(c.renderer.MachineryChecksum)
	put(c.renderer.KubernetesVersion)
	count(len(sources))
	for _, s := range sources {
		put(s.kind)
		put(s.key)
		put(s.revision)
	}
	count(len(machines))
	for _, m := range machines {
		put(m.machine)
		put(m.importBase)
		put(m.assignment)
		put(m.mode)
		put(string(m.configuration))
	}
	var out [32]byte
	h.Sum(out[:0])
	return out
}

// rowsQuerier reads rows as well as one row.
type rowsQuerier interface {
	querier
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// releaseDigest is a stored release's content digest, recomputed from its stored rows.
func releaseDigest(ctx context.Context, q rowsQuerier, release string) ([32]byte, error) {
	var c releaseContent
	r := &c.renderer
	if err := q.QueryRowContext(ctx, `SELECT cluster, draft, draft_revision, contract, machinery_version, machinery_checksum,
		kubernetes_version FROM release WHERE id = $1`, release).Scan(&c.cluster, &c.draft, &c.draftRev, &r.Contract,
		&r.MachineryVersion, &r.MachineryChecksum, &r.KubernetesVersion); err != nil {
		return [32]byte{}, err
	}
	err := eachQueried(ctx, q, `SELECT kind, coalesce(name, machine), coalesce(fragment_revision, profile_revision,
		assignment_revision, '') FROM release_source WHERE release = $1`, release, func(row *sql.Rows) error {
		var s contentSource
		if err := row.Scan(&s.kind, &s.key, &s.revision); err != nil {
			return err
		}
		c.sources = append(c.sources, s)
		return nil
	})
	if err != nil {
		return [32]byte{}, err
	}
	err = eachQueried(ctx, q, `SELECT machine, import_base_revision, coalesce(assignment_revision, ''), mode,
		configuration_digest FROM release_machine WHERE release = $1`, release, func(row *sql.Rows) error {
		var m contentMachine
		if err := row.Scan(&m.machine, &m.importBase, &m.assignment, &m.mode, &m.configuration); err != nil {
			return err
		}
		c.machines = append(c.machines, m)
		return nil
	})
	if err != nil {
		return [32]byte{}, err
	}
	return c.digest(), nil
}

func eachQueried(ctx context.Context, q rowsQuerier, query string, arg any, fn func(*sql.Rows) error) error {
	rows, err := q.QueryContext(ctx, query, arg)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := fn(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}
