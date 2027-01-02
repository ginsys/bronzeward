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
	// That one writes its rows itself: this one is the server's own commit, of a further cluster.
	if rel, ref := (&publishEnv{draftEnv: p.draftEnv}).otherCluster().commit(); ref != nil || rel == "" {
		t.Fatalf("commit on the upgraded database: %q %v", rel, ref)
	}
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
	theirCluster := newDraftEnvOn(d.env, "2").cluster
	const (
		check, unique, foreign, late = "23514", "23505", "23503", "BW001"
		machineRow                   = `INSERT INTO version_machine (release, cluster, machine, text_order, result_release,
			result_text, not_compared) VALUES ($1, $2, $3, ARRAY['x'], $4, $5, false)`
		itemRow = `INSERT INTO version_item (release, cluster, place, position, fragment_revision, fragment_owner,
			shown_name, machines) VALUES ($1, $2, 'worker', 0, $3, $4, 'shared-base', ARRAY['mch'])`
		holders = `INSERT INTO version_item (release, cluster, place, machine, position, fragment_revision,
			fragment_owner, shown_name, machines) VALUES ($1, $2, $3, $4, 1, $5, 'library', 'shared-base', $6::text[])`
		typedText = `INSERT INTO version_text (release, cluster, place, own_text, typed) VALUES ($1, $2, 'controlplane', $3, $4)`
	)
	var base string // d.machine's import base revision in the last release
	release := func(draft string, rows func(tx *sql.Tx, rel string)) string {
		d.releaseRows = rows
		s := d.release(draft, 1, releaseProvenance)
		base = s.ibr
		return s.rel
	}
	// A publication, then a version with a text of its own for d.machine.
	published := release(d.draft, nil)
	var saved, own, operation, other, object, copied string
	var version int
	// A reproduction row of rel beside its first one, of another name, source and object.
	const occurrence = `INSERT INTO dependency (release, machine, kind, provider, object, version, created, reference,
			source_revision, source_digest, path, occurrence)
		SELECT release, machine, kind, provider, $2, version, created, $3, $4, source_digest, path, $5
		FROM dependency WHERE release = $1 AND kind = 'reproduction' AND occurrence = 0`
	// The effective row of that reproduction row.
	const effective = `INSERT INTO dependency (release, machine, kind, provider, object, version, created, reference)
		SELECT release, machine, 'effective', provider, object, version, created, reference FROM dependency
		WHERE release = $1 AND occurrence = $2`
	const textReference = `INSERT INTO own_text_reference (own_text, cluster, name, kind, version, generation)
		VALUES ($1, $2, $3, $4, $5, $6)`
	// A text of rel's, declaring one reference.
	declaring := func(tx *sql.Tx, rel, name, kind string, version, generation any) string {
		text := id.New(id.OwnText)
		mustExec(t, tx, `INSERT INTO own_text (id, cluster, document, embedded) VALUES ($1, $2, 'machine: {}', '[]')`,
			text, d.cluster)
		mustExec(t, tx, textReference, text, d.cluster, name, kind, version, generation)
		mustExec(t, tx, `INSERT INTO release_own_text (release, cluster, own_text) VALUES ($1, $2, $3)`, rel, d.cluster, text)
		return text
	}
	const releaseText = `INSERT INTO release_own_text (release, cluster, own_text) VALUES ($1, $2, $3)`
	const source = `INSERT INTO release_source (release, cluster, kind, fragment, name, fragment_revision, scope,
		adoption_revision, from_version) VALUES ($1, $2, 'fragment', $3, 'shared-base', $4, 'library', 1, $5)`
	saved = release(d.draftOf("k-draft-version-0000001"), func(tx *sql.Tx, rel string) {
		savedRows(t, tx, d.cluster, d.machine, rel, frv)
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
		// The written settings are places, never a value.
		wantState(t, tx, "", "", typedText, rel, d.cluster, own, `[{"document":"","pointer":"/machine/env/X"}]`)
		wantState(t, tx, check, "", typedText, rel, d.cluster, own, `[{"document":"","pointer":"/x","value":"v"}]`)
		wantState(t, tx, check, "", typedText, rel, d.cluster, own, `[{"document":"","pointer":1}]`)
		wantState(t, tx, check, "", typedText, rel, d.cluster, own, `["/machine/env/X"]`)
		wantState(t, tx, check, "", typedText, rel, d.cluster, own, `[{}]`)
		wantState(t, tx, check, "", typedText, rel, d.cluster, own, `[{"document":""}]`)
		// A row names who has it: at a machine's place, that machine and no other.
		wantState(t, tx, "", "", holders, rel, d.cluster, "machine", d.machine, frv, "{"+d.machine+"}")
		wantState(t, tx, check, "", holders, rel, d.cluster, "all", nil, frv, "{}")
		wantState(t, tx, check, "", holders, rel, d.cluster, "all", nil, frv, "{NULL}")
		wantState(t, tx, check, "", holders, rel, d.cluster, "machine", d.machine, frv, "{"+other+"}")
		wantState(t, tx, check, "", holders, rel, d.cluster, "machine", d.machine, frv, "{"+d.machine+","+other+"}")
		// A result text is one that the release was compiled from, whichever of the two is written first.
		unlisted := id.New(id.OwnText)
		mustExec(t, tx, `INSERT INTO own_text (id, cluster, document, embedded) VALUES ($1, $2, 'machine: {}', '[]')`,
			unlisted, d.cluster)
		mustExec(t, tx, `SAVEPOINT early`)
		mustExec(t, tx, machineRow, rel, d.cluster, other, nil, unlisted)
		wantState(t, tx, foreign, "version_machine_held", `SET CONSTRAINTS version_machine_held IMMEDIATE`)
		mustExec(t, tx, releaseText, rel, d.cluster, unlisted)
		mustExec(t, tx, `SET CONSTRAINTS version_machine_held IMMEDIATE`)
		mustExec(t, tx, `ROLLBACK TO SAVEPOINT early`)
		// A result text is a reproduction source, as an import base or a fragment revision is.
		if err := tx.QueryRow(`SELECT object, version FROM dependency WHERE release = $1 AND kind = 'reproduction'
			AND occurrence = 0`, rel).Scan(&object, &version); err != nil {
			t.Fatal(err)
		}
		wantState(t, tx, "", "", occurrence, rel, object, "registry/x", own, 10)
		wantState(t, tx, check, "dependency_source_revision_check", occurrence, rel, object, "registry/x", "x"+own, 10)
		mustExec(t, tx, `SET CONSTRAINTS own_source IMMEDIATE`)
		wantState(t, tx, foreign, "dependency_own_text", occurrence, rel, object, "registry/x", id.New(id.OwnText), 10)

		// A version's release declares an effective dependency by a text of its own that names it.
		mustExec(t, tx, `SET CONSTRAINTS effective IMMEDIATE`)
		mine := declaring(tx, rel, "registry/own", "string", version, object)
		mustExec(t, tx, occurrence, rel, object, "registry/own", mine, 20)
		wantState(t, tx, "", "", effective, rel, 20)
		mustExec(t, tx, occurrence, rel, object, "registry/other", mine, 21)
		wantState(t, tx, check, "dependency_effective", effective, rel, 21)
		// The typed reference to the CA key names the signer's path of the cluster.
		access := "access/talos-ca/" + d.cluster
		mustExec(t, tx, `INSERT INTO dependency_status (id, provider, object, version, created, class, reason,
				first_retained_at, observed_from, recorded_at, answer_date)
			SELECT $1, provider, $2, version, created, class, reason, first_retained_at, observed_from, recorded_at,
				answer_date FROM dependency_status WHERE object = $3`, id.New(id.Dependency), access, object)
		ca := declaring(tx, rel, "talos/ca-key", "talos-ca-key", nil, nil)
		mustExec(t, tx, occurrence, rel, access, "talos/ca-key", ca, 23)
		wantState(t, tx, "", "", effective, rel, 23)
		wantState(t, tx, check, "own_text_reference_ca_key", textReference, mine, d.cluster, "talos/ca-key",
			"talos-ca-key", version, object)
		wantState(t, tx, check, "own_text_reference_ca_key", textReference, mine, d.cluster, "registry/none",
			"string", nil, nil)

		// Or by a fragment revision that a place of the version has.
		if err := tx.QueryRow(`INSERT INTO fragment_revision (id, name, layer, document, author, created_at, embedded)
			SELECT $1, name, layer, document, author, now(), embedded FROM fragment_revision WHERE id = $2 RETURNING id`,
			id.New(id.FragmentRevision), frv).Scan(&copied); err != nil {
			t.Fatal(err)
		}
		mustExec(t, tx, `INSERT INTO fragment_reference (revision, name, kind, version, generation)
			VALUES ($1, 'registry/frag', 'string', $2, $3)`, copied, version, object)
		mustExec(t, tx, source, rel, d.cluster, frg, copied, true)
		mustExec(t, tx, occurrence, rel, object, "registry/frag", copied, 22)
		wantState(t, tx, check, "dependency_effective", effective, rel, 22)
		mustExec(t, tx, `SAVEPOINT held`)
		mustExec(t, tx, itemRow, rel, d.cluster, copied, "library")
		wantState(t, tx, "", "", effective, rel, 22)
		mustExec(t, tx, `ROLLBACK TO SAVEPOINT held`)

		// A version's release names stored texts of its cluster; a text's reference is its cluster's.
		mustExec(t, tx, `SET CONSTRAINTS own_text_written IMMEDIATE`)
		wantState(t, tx, foreign, "release_own_text_text", releaseText, rel, d.cluster, id.New(id.OwnText))
		wantState(t, tx, foreign, "own_text_reference_text", textReference, mine, theirCluster, "registry/theirs",
			"string", version, object)
		wantState(t, tx, "", "", textReference, id.New(id.OwnText), d.cluster, "registry/none", "string", version, object)
		// A save's request is a publication job of its own cluster.
		claim, ingest := id.New(id.Ingestion), id.New(id.Operation)
		mustExec(t, tx, `INSERT INTO staging_claim (id, mode, state, owner, owner_gen, owner_epoch, lease_until, expires_at,
				created_at, cluster, machine, kind)
			SELECT $1, 'transient', 'abandoned', 'run-1', 1, epoch, now(), now(), now(), $2, $3, 'import'
			FROM installation_state`, claim, d.cluster, d.machine)
		mustExec(t, tx, `INSERT INTO operation (id, kind, state, epoch, draft, draft_revision, ingestion, created_by,
				created_by_kind, created_role, created_at, error)
			SELECT $1, 'ingest', 'failed', o.epoch, o.draft, o.draft_revision, $2, o.created_by, o.created_by_kind,
				o.created_role, now(), '{}' FROM operation o, release r WHERE r.id = $3 AND o.id = r.operation`,
			ingest, claim, rel)
		wantState(t, tx, check, "save_request_operation", `INSERT INTO save_request (operation, cluster) VALUES ($1, $2)`,
			ingest, d.cluster)
		// An attached revision is the cluster's or the library's.
		var theirs string
		if err := tx.QueryRow(`INSERT INTO fragment_revision (id, cluster, name, layer, document, author, created_at, embedded)
			SELECT $1, $2, name, layer, document, author, now(), embedded FROM fragment_revision WHERE id = $3 RETURNING id`,
			id.New(id.FragmentRevision), theirCluster, frv).Scan(&theirs); err != nil {
			t.Fatal(err)
		}
		wantState(t, tx, "", "", itemRow, rel, d.cluster, frv, "library")
		wantState(t, tx, foreign, "", itemRow, rel, d.cluster, theirs, "library")
		wantState(t, tx, check, "", itemRow, rel, d.cluster, theirs, theirCluster)
		// The save draft is a draft of its cluster, and a shown name has a name's form.
		wantState(t, tx, foreign, "cluster_save_draft", `UPDATE cluster SET save_draft = (SELECT draft FROM release
			WHERE id = $1) WHERE id = $2`, rel, theirCluster)
		wantState(t, tx, check, "fragment_shown_name_check", `UPDATE fragment SET shown_name = 'Not A Name'
			WHERE id = $1`, frg)
		// So is the profile revision that brings it.
		profileRevision := func(cluster, name string, fragments ...string) (prv string) {
			if err := tx.QueryRow(`INSERT INTO profile_revision (id, cluster, name, author, created_at)
				SELECT $1, $2, $3, author, now() FROM fragment_revision WHERE id = $4 RETURNING id`,
				id.New(id.ProfileRevision), cluster, name, frv).Scan(&prv); err != nil {
				t.Fatal(err)
			}
			for i, f := range fragments {
				mustExec(t, tx, `INSERT INTO profile_revision_fragment (revision, cluster, library, position, fragment_revision)
					VALUES ($1, $2, true, $3, $4)`, prv, cluster, i, f)
			}
			return prv
		}
		pinned := profileRevision(theirCluster, "theirs", frv)
		ours, without := profileRevision(d.cluster, "ours", frv), profileRevision(d.cluster, "without")
		const brought = `INSERT INTO version_item (release, cluster, place, position, fragment_revision, fragment_owner,
				profile_revision, profile_owner, shown_name, profile_shown_name, machines)
			VALUES ($1, $2, 'worker', 0, $3, 'library', $4, $5, 'shared-base', 'theirs', ARRAY['mch'])`
		wantState(t, tx, foreign, "", brought, rel, d.cluster, frv, pinned, "library")
		wantState(t, tx, check, "", brought, rel, d.cluster, frv, pinned, theirCluster)
		wantState(t, tx, "", "", brought, rel, d.cluster, frv, ours, d.cluster)
		wantState(t, tx, foreign, "version_item_brought", brought, rel, d.cluster, frv, without, d.cluster)
	})
	savedBase := base
	// Two revisions of one name: only a row a version copied is exempt.
	bare := release(d.draftOf("k-draft-version-0000002"), func(tx *sql.Tx, rel string) {
		var second string
		if err := tx.QueryRow(`INSERT INTO fragment_revision (id, name, layer, document, author, created_at, embedded)
			SELECT $1, name, layer, document, author, now(), embedded FROM fragment_revision WHERE id = $2 RETURNING id`,
			id.New(id.FragmentRevision), frv).Scan(&second); err != nil {
			t.Fatal(err)
		}
		// These checks run at commit, so the order of a release's rows decides nothing.
		mustExec(t, tx, `SAVEPOINT early`)
		text := id.New(id.OwnText)
		mustExec(t, tx, occurrence, rel, object, "registry/early", text, 30)
		mustExec(t, tx, releaseText, rel, d.cluster, text)
		mustExec(t, tx, source, rel, d.cluster, frg, second, true)
		wantState(t, tx, check, "release_source_from_version", `SET CONSTRAINTS copied IMMEDIATE`)
		mustExec(t, tx, `INSERT INTO version (release, cluster, made_by) VALUES ($1, $2, 'save')`, rel, d.cluster)
		wantState(t, tx, foreign, "release_own_text_text", `SET CONSTRAINTS own_text_written IMMEDIATE`)
		mustExec(t, tx, `ROLLBACK TO SAVEPOINT early`)
		// A publication is judged as before, and its own text declares nothing.
		mustExec(t, tx, `SET CONSTRAINTS effective IMMEDIATE`)
		mustExec(t, tx, `SET CONSTRAINTS own_text_written IMMEDIATE`)
		wantState(t, tx, "", "", releaseText, rel, d.cluster, id.New(id.OwnText))
		mine := declaring(tx, rel, "registry/published", "string", version, object)
		mustExec(t, tx, occurrence, rel, object, "registry/published", mine, 20)
		wantState(t, tx, check, "dependency_effective", effective, rel, 20)
		mustExec(t, tx, source, rel, d.cluster, frg, frv, false)
		wantState(t, tx, unique, "release_source_fragment", source, rel, d.cluster, frg, second, false)
		mustExec(t, tx, `SET CONSTRAINTS copied IMMEDIATE`)
		wantState(t, tx, check, "release_source_from_version", source, rel, d.cluster, frg, second, true)
		mustExec(t, tx, `INSERT INTO version (release, cluster, made_by) VALUES ($1, $2, 'save')`, rel, d.cluster)
		wantState(t, tx, "", "", source, rel, d.cluster, frg, second, true)
		// A result is not one of another import base: hiding that base hides what came from it.
		mustExec(t, tx, `SET CONSTRAINTS chained IMMEDIATE`)
		wantState(t, tx, check, "version_machine_base", machineRow, rel, d.cluster, d.machine, saved, nil)
	})
	// The releases from here on compose d.machine from the saved version's import base.
	d.importBase = savedBase
	// A result names the release that holds the texts.
	pointer := release(d.draftOf("k-draft-version-0000003"), func(tx *sql.Tx, rel string) {
		mustExec(t, tx, `INSERT INTO version (release, cluster, made_by) VALUES ($1, $2, 'save')`, rel, d.cluster)
		wantState(t, tx, check, "", `INSERT INTO version (release, cluster, made_by) VALUES ($1, $2, 'back')`, rel, d.cluster)
		// Or by a fragment revision of the release that holds the machine's result.
		mustExec(t, tx, source, rel, d.cluster, frg, copied, true)
		mustExec(t, tx, `SET CONSTRAINTS effective IMMEDIATE`)
		mustExec(t, tx, occurrence, rel, object, "registry/frag", copied, 22)
		wantState(t, tx, check, "dependency_effective", effective, rel, 22)
		mustExec(t, tx, machineRow, rel, d.cluster, d.machine, saved, nil)
		wantState(t, tx, "", "", effective, rel, 22)
	})
	release(d.draftOf("k-draft-version-0000004"), func(tx *sql.Tx, rel string) {
		wantState(t, tx, check, "", `INSERT INTO version (release, cluster, made_by, from_release)
			VALUES ($1, $2, 'back', $1)`, rel, d.cluster)
		mustExec(t, tx, `INSERT INTO version (release, cluster, made_by, from_release) VALUES ($1, $2, 'back', $3)`,
			rel, d.cluster, saved)
		// The chain check runs at commit too: the row goes in, and the commit would refuse it.
		mustExec(t, tx, `SAVEPOINT early`)
		mustExec(t, tx, machineRow, rel, d.cluster, d.machine, bare, nil)
		wantState(t, tx, check, "version_machine_chained", `SET CONSTRAINTS chained IMMEDIATE`)
		mustExec(t, tx, `ROLLBACK TO SAVEPOINT early`)
		mustExec(t, tx, `SET CONSTRAINTS chained IMMEDIATE`)
		wantState(t, tx, check, "version_machine_chained", machineRow, rel, d.cluster, d.machine, pointer, nil)
		// A version that holds no row for the machine holds no texts of it either.
		wantState(t, tx, check, "version_machine_chained", machineRow, rel, d.cluster, d.machine, bare, nil)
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
	wantState(t, tx, late, "", machineRow, saved, d.cluster, other, nil, own)
	wantState(t, tx, late, "", itemRow, saved, d.cluster, frv, "library")
	wantState(t, tx, late, "", `INSERT INTO version_author (release, cluster, place, principal)
		SELECT id, cluster, 'worker', published_by FROM release WHERE id = $1`, saved)
	wantState(t, tx, check, "save_request_operation", `INSERT INTO save_request (operation, cluster)
		SELECT operation, $1 FROM release WHERE id = $2`, theirCluster, published)
	for _, table := range []string{"own_text", "save_request", "save_request_change", "save_request_import",
		"save_request_machine", "version", "version_text", "version_item", "version_author", "version_machine"} {
		wantState(t, tx, late, "", `UPDATE `+table+` SET cluster = cluster`)
		wantState(t, tx, late, "", `DELETE FROM `+table)
	}
}
