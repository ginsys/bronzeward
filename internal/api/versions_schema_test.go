package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ginsys/bronzeward/internal/dbtest"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/migrate"
)

// §11: the migration that adds the version tables keeps every row of a database that holds releases
// and plans, adds its tables empty, and the database takes the next publication.
func TestUpgradeToVersionTables(t *testing.T) {
	ms, err := migrate.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	// Not parallel: testDB is the package's.
	was := testDB
	testDB = func(t *testing.T) *sql.DB {
		db, _ := dbtest.Empty(t)
		if _, err := migrate.Apply(context.Background(), db, ms[:5]); err != nil {
			t.Fatal(err)
		}
		if _, _, err := migrate.Install(context.Background(), db); err != nil {
			t.Fatal(err)
		}
		return db
	}
	t.Cleanup(func() { testDB = was })
	d := newDraftEnv(t)
	testDB = was
	d.reproductions = true
	p := newPlanEnvOn(d, "", "machine:\n  type: worker\n", "machine:\n  type: controlplane\n")
	decode[planBody](t, p.plan(p.robot, "k-apply-0123456789ab", applyBody(p.target.rel, p.machine, "")), http.StatusCreated)
	before := dumped(t, p.db)

	if _, err := migrate.Apply(context.Background(), p.db, ms); err != nil {
		t.Fatal(err)
	}
	if _, _, err := migrate.Install(context.Background(), p.db); err != nil {
		t.Fatal(err)
	}
	// Each old row is as it was, beside the columns that are new and hold nothing; the new rows are
	// the migration's own record and the installation's schema version.
	unset := strings.NewReplacer(`,"save_draft":null`, "", `,"shown_name":null`, "", `,"from_version":false`, "")
	after := map[string]bool{}
	for row := range dumped(t, p.db) {
		after[unset.Replace(row)] = true
	}
	for row := range before {
		if table, _, _ := strings.Cut(row, " "); !after[row] && table != "installation_state" {
			t.Errorf("the migration changed or lost a row: %s", row)
		}
	}
	if got := added(before, after); strings.Join(got, " ") != "installation_state schema_migrations" {
		t.Errorf("rows added in %q", got)
	}
	p.release(p.draftOf("k-draft-upgraded-000001"), 1, releaseProvenance)
}

// §11 rule 8: the release before this one deletes a cluster that holds a saved version. Its list
// names none of the tables of versions, so their rows must go with what they hang on.
func TestPreviousReleaseDeletesASavedCluster(t *testing.T) {
	// Not parallel: deletedRecords is the package's.
	unknown := []string{"own_text", "save_request", "save_request_change", "save_request_import", "save_request_machine",
		"version", "version_author", "version_item", "version_machine", "version_text"}
	was := deletedRecords
	t.Cleanup(func() { deletedRecords = was })
	deletedRecords = slices.DeleteFunc(slices.Clone(was), func(r deletedRecord) bool { return slices.Contains(unknown, r.table) })
	e := newEnv(t, options{})
	kept := newPlanEnvOn(newDraftEnvOn(e, "2"), "2", "machine:\n  type: worker\n", "machine:\n  type: controlplane\n")
	frv, frg := kept.sharedRows("shared-base", true, 1)
	p := fullCluster(t, e, frg, frv)
	decode[clusterDeletionBody](t, e.deletion(e.human("h-recovery"), "k-delete-previous-012345", p.cluster), http.StatusCreated)
	for _, table := range unknown {
		var n int
		if err := e.db.QueryRow(`SELECT count(*) FROM `+table+` WHERE cluster = $1`, p.cluster).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: %d rows of the deleted cluster, %v", table, n, err)
		}
	}
}

// draftOf is a further draft of d's cluster.
func (d *draftEnv) draftOf(key string) string {
	d.t.Helper()
	rec := d.do(d.api, call{method: "POST", path: prefix + "/drafts", token: d.human("h-author"), key: key,
		body: `{"cluster":"` + d.cluster + `","title":"further"}`})
	return decode[draftBody](d.t, rec, http.StatusCreated).ID
}

// wantState runs q under a savepoint of tx and wants it refused with SQLSTATE state and, where
// constraint is not empty, by that constraint; with no state it wants the statement to write a row.
func wantState(t *testing.T, tx *sql.Tx, state, constraint, q string, args ...any) {
	t.Helper()
	mustExec(t, tx, `SAVEPOINT s`)
	res, err := tx.Exec(q, args...)
	var pe *pgconn.PgError
	switch {
	case state == "" && err != nil:
		t.Errorf("%s: %v", q, err)
	case state == "":
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			t.Errorf("%s: wrote %d rows, %v", q, n, err)
		}
	case !errors.As(err, &pe) || pe.Code != state || constraint != "" && pe.ConstraintName != constraint:
		t.Errorf("%s: %v; want %s %s", q, err, state, constraint)
	}
	mustExec(t, tx, `ROLLBACK TO SAVEPOINT s`)
}

// §3.8: what the database itself keeps of a version.
func TestVersionTablesRefuse(t *testing.T) {
	t.Parallel()
	d := newDraftEnv(t)
	d.reproductions = true
	frv, frg := d.sharedRows("shared-base", true, 1)
	const (
		check, unique, foreign, late = "23514", "23505", "23503", "BW001"
		machineRow                   = `INSERT INTO version_machine (release, cluster, machine, text_order, result_release,
			result_text, not_compared) VALUES ($1, $2, $3, ARRAY['x'], $4, $5, false)`
	)
	release := func(draft string, rows func(tx *sql.Tx, rel string)) string {
		d.releaseRows = rows
		return d.release(draft, 1, releaseProvenance).rel
	}
	// A publication, then a version with a text of its own for d.machine.
	published := release(d.draft, nil)
	var saved, own, operation string
	saved = release(d.draftOf("k-draft-version-0000001"), func(tx *sql.Tx, rel string) {
		savedRows(t, tx, d.cluster, d.machine, rel, frv)
		var other string
		if err := tx.QueryRow(`SELECT o.own_text, m.machine FROM release_own_text o, release_machine m
			WHERE o.release = $1 AND m.release = $1 AND m.machine <> $2`, rel, d.machine).Scan(&own, &other); err != nil {
			t.Fatal(err)
		}
		if err := tx.QueryRow(`SELECT operation FROM release WHERE id = $1`, rel).Scan(&operation); err != nil {
			t.Fatal(err)
		}
		// Exactly one of a release and a text; the release holds the machine and is not this one.
		wantState(t, tx, check, "", machineRow, rel, d.cluster, other, nil, nil)
		wantState(t, tx, check, "", machineRow, rel, d.cluster, other, published, own)
		wantState(t, tx, check, "", machineRow, rel, d.cluster, other, rel, nil)
		wantState(t, tx, foreign, "", machineRow, rel, d.cluster, other, published, nil)
		wantState(t, tx, unique, "", `INSERT INTO version_text (release, cluster, place, own_text)
			VALUES ($1, $2, 'all', $3)`, rel, d.cluster, own)
		wantState(t, tx, check, "", `INSERT INTO version_text (release, cluster, place, own_text)
			VALUES ($1, $2, 'machine', $3)`, rel, d.cluster, own)
		wantState(t, tx, check, "", `INSERT INTO version_text (release, cluster, place, machine, own_text)
			VALUES ($1, $2, 'worker', $3, $4)`, rel, d.cluster, d.machine, own)
		wantState(t, tx, unique, "", `INSERT INTO version_author (release, cluster, place, principal)
			SELECT release, cluster, place, principal FROM version_author WHERE release = $1`, rel)
		// A result text is a reproduction source, as an import base or a fragment revision is.
		source := `INSERT INTO dependency (release, machine, kind, provider, object, version, created, reference,
				source_revision, source_digest, path, occurrence)
			SELECT release, machine, kind, provider, object, version, created, reference, $2, source_digest, path, occurrence + 10
			FROM dependency WHERE release = $1 AND kind = 'reproduction' AND occurrence = 0`
		wantState(t, tx, "", "", source, rel, own)
		wantState(t, tx, check, "dependency_source_revision_check", source, rel, "x"+own)
	})
	// Two revisions of one name: only a row a version copied is exempt.
	release(d.draftOf("k-draft-version-0000002"), func(tx *sql.Tx, rel string) {
		var second string
		if err := tx.QueryRow(`INSERT INTO fragment_revision (id, name, layer, document, author, created_at, embedded)
			SELECT $1, name, layer, document, author, now(), embedded FROM fragment_revision WHERE id = $2 RETURNING id`,
			id.New(id.FragmentRevision), frv).Scan(&second); err != nil {
			t.Fatal(err)
		}
		source := `INSERT INTO release_source (release, cluster, kind, fragment, name, fragment_revision, scope,
			adoption_revision, from_version) VALUES ($1, $2, 'fragment', $3, 'shared-base', $4, 'library', 1, $5)`
		mustExec(t, tx, source, rel, d.cluster, frg, frv, false)
		wantState(t, tx, unique, "release_source_fragment", source, rel, d.cluster, frg, second, false)
		wantState(t, tx, "", "", source, rel, d.cluster, frg, second, true)
	})
	// A result names the release that holds the texts.
	pointer := release(d.draftOf("k-draft-version-0000003"), func(tx *sql.Tx, rel string) {
		mustExec(t, tx, `INSERT INTO version (release, cluster, made_by) VALUES ($1, $2, 'save')`, rel, d.cluster)
		wantState(t, tx, check, "", `INSERT INTO version (release, cluster, made_by) VALUES ($1, $2, 'back')`, rel, d.cluster)
		mustExec(t, tx, machineRow, rel, d.cluster, d.machine, saved, nil)
	})
	release(d.draftOf("k-draft-version-0000004"), func(tx *sql.Tx, rel string) {
		mustExec(t, tx, `INSERT INTO version (release, cluster, made_by, from_release) VALUES ($1, $2, 'back', $3)`,
			rel, d.cluster, saved)
		wantState(t, tx, check, "version_machine_chained", machineRow, rel, d.cluster, d.machine, pointer, nil)
		wantState(t, tx, "", "", machineRow, rel, d.cluster, d.machine, saved, nil)
	})

	// Nothing is added to what is written, and nothing of it changes.
	tx, err := d.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	wantState(t, tx, late, "", `INSERT INTO version_text (release, cluster, place, own_text)
		VALUES ($1, $2, 'worker', $3)`, saved, d.cluster, own)
	wantState(t, tx, late, "", `INSERT INTO version (release, cluster, made_by) VALUES ($1, $2, 'save')`, published, d.cluster)
	wantState(t, tx, late, "", `INSERT INTO own_text_reference (own_text, cluster, name, kind, version, generation)
		VALUES ($1, $2, 'registry/y', 'string', 1, 'gen/' || $2 || '/' || $3 || '/v1')`, own, d.cluster, id.New(id.Ingestion))
	wantState(t, tx, late, "", `INSERT INTO save_request_change (operation, cluster, change, revision, author)
		SELECT $1, $2, $3, 1, published_by FROM release WHERE id = $4`, operation, d.cluster, id.New(id.Change), saved)
	for _, table := range []string{"own_text", "save_request", "save_request_change", "save_request_import",
		"save_request_machine", "version", "version_text", "version_item", "version_author", "version_machine"} {
		wantState(t, tx, late, "", `UPDATE `+table+` SET cluster = cluster`)
		wantState(t, tx, late, "", `DELETE FROM `+table)
	}
}
