package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
)

// The equivalence check (persistence-api.md §3.2.3, compilation.md §6.2): it composes what a
// release and the machine's Applied release record, with a stand-in wherever a key stands. It
// writes nothing, makes no provider request and selects no ciphertext.

const equivalenceDeadline = 60 * time.Second // PA §3.2.3

// The reasons the stored records decide, before anything is composed.
const (
	reasonNoApplied  = "no-applied"
	reasonImportBase = "import-base"
	reasonRenderer   = "renderer"
)

type equivalenceBody struct {
	Release     string           `json:"release"`
	Machine     string           `json:"machine"`
	Applied     *string          `json:"applied"`
	Verdict     string           `json:"verdict"`
	Reason      string           `json:"reason,omitempty"`
	Differences []differenceBody `json:"differences,omitempty"`
}

type differenceBody struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// releaseRecord is what one release records for one machine.
type releaseRecord struct {
	release, contract, importBase, importBaseParent, assignment, hostname string
}

func postEquivalenceCheck(a *API, w http.ResponseWriter, q *request) {
	// The deadline bounds the reads too: one that outlasts it fails the request, so a refusal that
	// was not established is never answered past.
	limit := cmp.Or(a.o.equivalenceFor, equivalenceDeadline)
	deadline, cancel := context.WithTimeout(q.r.Context(), limit)
	defer cancel()
	q.r = q.r.WithContext(deadline)
	w.Header().Set("Cache-Control", "no-store")
	rel, m := q.r.PathValue("id"), q.r.PathValue("m")
	body := equivalenceBody{Release: rel, Machine: m, Verdict: compile.VerdictCannotDecide}
	var sides []compile.EquivalenceSide
	authorized, attempt := false, 0
	err := readSnapshot(a, q, func(ctx context.Context, tx *sql.Tx) (err error) {
		attempt++
		body.Applied, body.Reason, sides, authorized = nil, "", nil, false // a retried attempt starts again
		// An attempt that fails for any cause but the deadline leaves nothing of its own behind, so a
		// later attempt that never starts cannot be answered from it. A serialization failure that
		// arrives after the deadline expired is one of those causes.
		defer func() {
			if err != nil && !errors.Is(err, context.DeadlineExceeded) {
				body.Applied, authorized = nil, false
			}
		}()
		// The grants are the snapshot's: one ended since the request was routed admits nothing.
		if err := reread(ctx, tx, q); err != nil {
			return err
		}
		if q.r.URL.RawQuery != "" {
			return refuse(http.StatusBadRequest, "invalid-request", "this request takes no query")
		}
		if n, _ := io.ReadFull(q.r.Body, make([]byte, 1)); n != 0 {
			return refuse(http.StatusBadRequest, "invalid-request", "this request takes no body")
		}
		notFound := refuse(http.StatusNotFound, "not-found", "no such resource")
		if id.MustHave(rel, id.Release) != nil || id.MustHave(m, id.Machine) != nil {
			return notFound
		}
		checked, err := recordOf(ctx, tx, rel, m)
		if errors.Is(err, sql.ErrNoRows) {
			return notFound
		}
		if err != nil {
			return err
		}
		var scope string
		var applied sql.NullString
		if err := tx.QueryRowContext(ctx, `SELECT m.scope_state, s.applied_release
			FROM machine m JOIN machine_state s ON s.machine = m.id WHERE m.id = $1`, m).Scan(&scope, &applied); err != nil {
			return err
		}
		if scope == "pre-restore-unaccounted" {
			return refuse(http.StatusConflict, "recovery-mode-active",
				"the machine's scope is still pre-restore unaccounted").with("machine", m).with("scope", scope)
		}
		// A saved release's texts are in its places, which the check does not compose (§3.2.3).
		var saved bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM version WHERE release IN ($1, $2))`,
			rel, applied).Scan(&saved); err != nil {
			return err
		}
		if saved {
			return refuse(http.StatusConflict, "conflict",
				"a save made one of the two releases, and the check does not compare a saved one: a plan of the machine shows what it changes").
				with("rule", "saved-cluster")
		}
		if !applied.Valid {
			body.Reason = reasonNoApplied
			return nil
		}
		body.Applied = &applied.String
		was, err := recordOf(ctx, tx, applied.String, m)
		if err != nil {
			return fmt.Errorf("applied release %s of machine %s: %w", applied.String, m, err)
		}
		// Both import bases are held to the read refusals of their own route, before any reason. Only
		// the check is made here: the text is loaded later, when the request reaches composition.
		if !slices.ContainsFunc(atLeast(auth.Author), func(r auth.Role) bool {
			return slices.Contains(q.principal.RolesOn(q.cluster), r)
		}) {
			return refuse(http.StatusForbidden, "forbidden", "no role of this credential qualifies").with("roles", atLeast(auth.Author))
		}
		for _, rev := range []string{was.importBase, checked.importBase} {
			if err := checkImportBaseRead(ctx, tx, q, rev); err != nil {
				return err
			}
		}
		authorized = true
		if a.o.inEquivalence != nil {
			if err := a.o.inEquivalence(attempt); err != nil {
				return err
			}
		}
		// Only the Applied release's own import base, or a thinned revision whose parent it is (§3.2.2).
		if was.importBase != checked.importBase && was.importBase != checked.importBaseParent {
			body.Reason = reasonImportBase
			return nil
		}
		// The library's version is not compared: both sides are composed here, under this server's own.
		version, _, err := compile.Machinery()
		if err != nil {
			return err
		}
		for _, r := range []releaseRecord{was, checked} {
			if compile.CheckContract(version, r.contract) != nil {
				body.Reason = reasonRenderer
				return nil
			}
		}
		for _, r := range []releaseRecord{was, checked} {
			side, err := equivalenceSide(ctx, tx, r, m)
			if isOverBounds(err) { // a stored text over the size or nesting bound
				body.Reason = compile.ReasonNotComposed
				return nil
			}
			if err != nil {
				return err
			}
			sides = append(sides, side)
		}
		return nil
	})
	setEpoch(w, q) // the epoch the read held; a 401 drops it again
	if err != nil && authorized && deadline.Err() != nil {
		// The reads the caller's authority rests on were passed: a later read that outlasts the
		// deadline is the deadline of the table, never an error.
		err, body.Reason, body.Differences = nil, compile.ReasonNotComposed, nil
	}
	if err != nil {
		a.fail(w, q, err)
		return
	}
	if len(sides) == 2 {
		e := compare(deadline, sides[0], sides[1])
		body.Verdict, body.Reason = e.Verdict, e.Reason
		for _, d := range e.Differences {
			body.Differences = append(body.Differences, differenceBody(d))
		}
	}
	writeJSON(w, "application/json", http.StatusOK, body)
}

// compare answers not-composed where the comparison outlasts ctx or fails. An abandoned
// comparison runs to its end and is discarded: it holds no value and writes nothing.
func compare(ctx context.Context, a, b compile.EquivalenceSide) compile.Equivalence {
	failed := compile.Equivalence{Verdict: compile.VerdictCannotDecide, Reason: compile.ReasonNotComposed}
	done := make(chan compile.Equivalence, 1)
	go func() {
		defer func() {
			if recover() != nil {
				done <- failed
			}
		}()
		done <- compile.Equivalent(a, b)
	}()
	select {
	case e := <-done:
		if ctx.Err() != nil {
			return failed // an answer that came after the deadline is not given
		}
		return e
	case <-ctx.Done():
		return failed
	}
}

func recordOf(ctx context.Context, tx *sql.Tx, release, machine string) (releaseRecord, error) {
	r := releaseRecord{release: release}
	err := tx.QueryRowContext(ctx, `SELECT r.contract, m.import_base_revision,
			coalesce(i.parent, ''), coalesce(m.assignment_revision, ''), coalesce(m.hostname_name, '')
		FROM release r JOIN release_machine m ON m.release = r.id
			JOIN import_base_revision i ON i.id = m.import_base_revision
		WHERE r.id = $1 AND m.machine = $2`, release, machine).
		Scan(&r.contract, &r.importBase, &r.importBaseParent, &r.assignment, &r.hostname)
	return r, err
}

// releaseFragments is the fragment revisions r composes for machine, in composition order, as the
// release's own names give them.
func releaseFragments(ctx context.Context, tx *sql.Tx, r releaseRecord, machine string) ([]string, error) {
	out, _, err := releaseComposition(ctx, tx, r, machine)
	return out, err
}

// releaseComposition is releaseFragments, and for each layer where the assignment's own fragments of it
// begin in that list (§3.2.4).
func releaseComposition(ctx context.Context, tx *sql.Tx, r releaseRecord, machine string) ([]string, map[string]int, error) {
	reader, sel, err := releaseSelections(ctx, tx, r.release, []snapshotMachine{{machine: machine, assignment: r.assignment}})
	if err != nil {
		return nil, nil, err
	}
	out, starts := sel.composeRuns(reader, r.assignment)
	return out, starts, nil
}

// releaseSelections is what the assignment revisions of machines select, under the names that release
// gives, and the reader that holds those names. It reads all the machines together.
func releaseSelections(ctx context.Context, tx *sql.Tx, release string, machines []snapshotMachine) (*snapshotReader, selections, error) {
	reader := &snapshotReader{ctx: ctx, tx: tx, states: map[string]map[string]sourceState{"fragment": {}, "profile": {}}}
	var assignments []string
	for _, m := range machines {
		assignments = append(assignments, m.assignment)
	}
	// A release also names revisions only a pin reaches, under a name the assignment may select: the
	// selected fragment is the row composedSQL takes.
	err := reader.query(`SELECT 'profile', name, profile_revision FROM release_source
			WHERE release = $1 AND kind = 'profile' AND profile_revision IS NOT NULL
		UNION ALL SELECT 'fragment', s.name, s.fragment_revision FROM assignment_revision_fragment af
			JOIN release_source s ON s.release = $1 AND s.kind = 'fragment' AND s.name = af.fragment
				AND (s.scope = 'cluster' OR s.adoption_revision IS NOT NULL)
			JOIN fragment_revision r ON r.id = s.fragment_revision AND r.layer = af.layer
			WHERE af.revision = ANY ($2)`,
		func(row *sql.Rows) error {
			var kind, name, revision string
			err := row.Scan(&kind, &name, &revision)
			reader.states[kind][name] = sourceState{revision: revision}
			return err
		}, release, assignments)
	if err != nil {
		return nil, selections{}, err
	}
	sel, _, err := reader.loadSelections(machines)
	return reader, sel, err
}

// equivalenceSide is r's composition of machine, and the dependency each of the base's references
// has on record.
func equivalenceSide(ctx context.Context, tx *sql.Tx, r releaseRecord, machine string) (compile.EquivalenceSide, error) {
	side, _, err := equivalenceSideOf(ctx, tx, r, machine)
	return side, err
}

// equivalenceSideOf is equivalenceSide, and where the assignment's own fragments of each layer begin among
// the side's fragments.
func equivalenceSideOf(ctx context.Context, tx *sql.Tx, r releaseRecord, machine string) (compile.EquivalenceSide, map[string]int, error) {
	side := compile.EquivalenceSide{Hostname: r.hostname, Contract: r.contract, Keys: map[string]compile.KeyRecord{}}
	fragments, starts, err := releaseComposition(ctx, tx, r, machine)
	if err != nil {
		return side, nil, err
	}
	machines := []snapshotMachine{{machine: machine, importBase: r.importBase, assignment: r.assignment, fragments: fragments}}
	reader := &snapshotReader{ctx: ctx, tx: tx}
	sources, err := reader.readSources(machines)
	if err != nil {
		return side, nil, err
	}
	text := func(revision string) (ingest.Sanitized, error) {
		s, err := ingest.Stored(sources[revision].document, sources[revision].declarations)
		if err != nil {
			return s, fmt.Errorf("source %s: %w", revision, err)
		}
		return s, nil
	}
	if side.Base, err = text(r.importBase); err != nil {
		return side, nil, err
	}
	for _, frv := range machines[0].fragments {
		f, err := text(frv)
		if err != nil {
			return side, nil, err
		}
		side.Fragments = append(side.Fragments, f)
	}
	err = reader.query(`SELECT reference, object, version, created FROM dependency
		WHERE release = $1 AND machine = $2 AND kind = 'reproduction' AND source_revision = $3`,
		func(row *sql.Rows) error {
			var name string
			var k compile.KeyRecord
			err := row.Scan(&name, &k.Object, &k.Version, &k.Created)
			side.Keys[name] = k
			return err
		}, r.release, machine, r.importBase)
	return side, starts, err
}
