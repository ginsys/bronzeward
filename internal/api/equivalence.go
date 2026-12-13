package api

import (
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

const equivalenceDeadline = 60 * time.Second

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
	release, contract, version, checksum, importBase, assignment, hostname string
}

func postEquivalenceCheck(a *API, w http.ResponseWriter, q *request) {
	deadline := time.Now().Add(equivalenceDeadline)
	w.Header().Set("Cache-Control", "no-store")
	rel, m := q.r.PathValue("id"), q.r.PathValue("m")
	body := equivalenceBody{Release: rel, Machine: m, Verdict: compile.VerdictCannotDecide}
	var sides []compile.EquivalenceSide
	err := readSnapshot(a, q, func(ctx context.Context, tx *sql.Tx) error {
		body.Applied, body.Reason, sides = nil, "", nil // a retried attempt starts again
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
		if !applied.Valid {
			body.Reason = reasonNoApplied
			return nil
		}
		body.Applied = &applied.String
		was, err := recordOf(ctx, tx, applied.String, m)
		if err != nil {
			return fmt.Errorf("applied release %s of machine %s: %w", applied.String, m, err)
		}
		// Both import base documents are read as their own route reads them, before any reason.
		if !slices.ContainsFunc(atLeast(auth.Author), func(r auth.Role) bool {
			return slices.Contains(q.principal.RolesOn(q.cluster), r)
		}) {
			return refuse(http.StatusForbidden, "forbidden", "reading an import base's document needs the author role")
		}
		for _, rev := range []string{was.importBase, checked.importBase} {
			if _, err := readImportBaseDocument(ctx, tx, q, rev); err != nil {
				return err
			}
		}
		// A thinned revision, whose parent is the Applied release's, is not built (§3.2.2): until it
		// is, only the same revision passes.
		if was.importBase != checked.importBase {
			body.Reason = reasonImportBase
			return nil
		}
		version, checksum, err := compile.Machinery()
		if err != nil {
			return err
		}
		for _, r := range []releaseRecord{was, checked} {
			if r.version != version || r.checksum != checksum || compile.CheckContract(version, r.contract) != nil {
				body.Reason = reasonRenderer
				return nil
			}
		}
		for _, r := range []releaseRecord{was, checked} {
			side, err := equivalenceSide(ctx, tx, r, m)
			if err != nil {
				return err
			}
			sides = append(sides, side)
		}
		return nil
	})
	setEpoch(w, q) // the epoch the read held; a 401 drops it again
	if err != nil {
		a.fail(w, q, err)
		return
	}
	if len(sides) == 2 {
		e := compare(sides[0], sides[1], time.Until(deadline))
		body.Verdict, body.Reason = e.Verdict, e.Reason
		for _, d := range e.Differences {
			body.Differences = append(body.Differences, differenceBody(d))
		}
	}
	writeJSON(w, "application/json", http.StatusOK, body)
}

// compare answers not-composed where the comparison outlasts left or fails. An abandoned
// comparison runs to its end and is discarded: it holds no value and writes nothing.
func compare(a, b compile.EquivalenceSide, left time.Duration) compile.Equivalence {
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
		return e
	case <-time.After(left):
		return failed
	}
}

func recordOf(ctx context.Context, tx *sql.Tx, release, machine string) (releaseRecord, error) {
	r := releaseRecord{release: release}
	err := tx.QueryRowContext(ctx, `SELECT r.contract, r.machinery_version, r.machinery_checksum, m.import_base_revision,
			coalesce(m.assignment_revision, ''), coalesce(m.hostname_name, '')
		FROM release r JOIN release_machine m ON m.release = r.id
		WHERE r.id = $1 AND m.machine = $2`, release, machine).
		Scan(&r.contract, &r.version, &r.checksum, &r.importBase, &r.assignment, &r.hostname)
	return r, err
}

// equivalenceSide is r's composition of machine: its sources in the order the release's own names
// give them, and the dependency each of the base's references has on record.
func equivalenceSide(ctx context.Context, tx *sql.Tx, r releaseRecord, machine string) (compile.EquivalenceSide, error) {
	side := compile.EquivalenceSide{Hostname: r.hostname, Keys: map[string]compile.KeyRecord{}}
	reader := &snapshotReader{ctx: ctx, tx: tx, states: map[string]map[string]sourceState{"fragment": {}, "profile": {}}}
	err := reader.query(`SELECT kind, name, coalesce(fragment_revision, profile_revision) FROM release_source
		WHERE release = $1 AND kind <> 'assignment' AND coalesce(fragment_revision, profile_revision) IS NOT NULL`,
		func(row *sql.Rows) error {
			var kind, name, revision string
			err := row.Scan(&kind, &name, &revision)
			reader.states[kind][name] = sourceState{revision: revision}
			return err
		}, r.release)
	if err != nil {
		return side, err
	}
	machines := []snapshotMachine{{machine: machine, importBase: r.importBase, assignment: r.assignment}}
	sel, _, err := reader.loadSelections(machines)
	if err != nil {
		return side, err
	}
	machines[0].fragments = sel.compose(reader, r.assignment)
	sources, err := reader.readSources(machines)
	if err != nil {
		return side, err
	}
	text := func(revision string) (ingest.Sanitized, error) {
		s, err := ingest.Stored(sources[revision].document, sources[revision].declarations)
		if err != nil {
			return s, fmt.Errorf("source %s: %w", revision, err)
		}
		return s, nil
	}
	if side.Base, err = text(r.importBase); err != nil {
		return side, err
	}
	for _, frv := range machines[0].fragments {
		f, err := text(frv)
		if err != nil {
			return side, err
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
	return side, err
}
