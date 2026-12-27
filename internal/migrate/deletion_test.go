package migrate

import (
	"database/sql"
	"slices"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
)

// deleteAs runs statements in one transaction that deletes cluster ("": no cluster deletion), and
// rolls it back.
func deleteAs(t *testing.T, db *sql.DB, cluster string, statements ...stmt) error {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if cluster != "" {
		mustExec(t, tx, `SELECT set_config($1, $2, true)`, DeletionSetting, cluster)
	}
	// The cluster's records refer to each other, so the deletion defers the foreign keys; this
	// transaction ends rolled back, and a statement it makes is judged by its trigger alone.
	mustExec(t, tx, `SET CONSTRAINTS ALL DEFERRED`)
	for _, s := range statements {
		if _, err := tx.Exec(s.q, s.args...); err != nil {
			return err
		}
	}
	return nil
}

// PA §3.6 test 3: outside a cluster deletion a DELETE of an immutable row is refused, and inside it
// a row of another cluster, or of no cluster, is refused.
func TestDeletionAdmitsOnlyItsCluster(t *testing.T) {
	db, _ := installed(t)
	r := releaseRows(t, db)
	library := id.New(id.FragmentRevision)
	mustExec(t, db, insertFragmentRevision, library, nil, "shared", "global", "machine: {}\n", r.human)
	mustExec(t, db, insertActAs, id.New(id.Act), r.human, "admin", "cluster.delete", r.cluster, id.New(id.Request))

	kv := generation(r.cluster, r.claim)
	mustExec(t, db, insertAlert, id.New(id.DependencyAlert), "lost", r.depKV, "kv", kv, 1, created, "lost", "destroyed",
		"{"+r.rel+"}", nil)
	del := func(q string, args ...any) stmt { return stmt{q, args} }
	for name, c := range map[string]struct {
		cluster string // the cluster whose row it is
		rows    []stmt
	}{
		"by its release":      {r.cluster, []stmt{del(`DELETE FROM dependency WHERE release = $1`, r.rel)}},
		"by its column":       {r.cluster, []stmt{del(`DELETE FROM release_source WHERE release = $1 AND kind = 'assignment'`, r.rel)}},
		"by its import base":  {r.cluster, []stmt{del(`DELETE FROM import_base_reference WHERE revision = $1`, r.ibr)}},
		"its alert":           {r.cluster, []stmt{del(`DELETE FROM dependency_alert WHERE dependency = $1`, r.depKV)}},
		"by its draft":        {r.cluster, []stmt{del(`DELETE FROM operation_event WHERE operation = $1`, r.ingest)}},
		"the other cluster's": {r.other, []stmt{del(`DELETE FROM import_base_revision WHERE id = $1`, r.otherIBR)}},
	} {
		if err := deleteAs(t, db, c.cluster, c.rows...); err != nil {
			t.Errorf("%s, deleting its cluster: %v; want it admitted", name, err)
		}
		another := r.other
		if c.cluster == r.other {
			another = r.cluster
		}
		for setting, cluster := range map[string]string{"no deletion": "", "deleting another cluster": another} {
			if err := deleteAs(t, db, cluster, c.rows...); sqlState(err) != ImmutableSQLState {
				t.Errorf("%s, %s: %v; want SQLSTATE %s", name, setting, err, ImmutableSQLState)
			}
		}
	}
	// An alert no dependency record names belongs to no cluster: once the cluster's own dependency
	// records are gone, the trigger admits it for none.
	orphan := []stmt{del(`DELETE FROM dependency WHERE provider = 'kv'`), del(`DELETE FROM dependency_alert WHERE dependency = $1`, r.depKV)}
	if err := deleteAs(t, db, r.cluster, orphan...); sqlState(err) != ImmutableSQLState {
		t.Errorf("an alert no dependency record names: %v; want SQLSTATE %s", err, ImmutableSQLState)
	}
	for name, s := range map[string]stmt{
		"a library revision": del(`DELETE FROM fragment_revision WHERE id = $1`, library),
		"an act":             del(`DELETE FROM act`),
		"an update":          del(`UPDATE release SET digest = digest WHERE id = $1`, r.rel),
		"a truncate":         del(`TRUNCATE release CASCADE`),
	} {
		if err := deleteAs(t, db, r.cluster, s); sqlState(err) != ImmutableSQLState {
			t.Errorf("%s: %v; want SQLSTATE %s", name, err, ImmutableSQLState)
		}
	}
}

// Every immutable table, and plan_state's no-delete trigger, names how its row's cluster is found,
// or is listed as one a cluster deletion never removes from: a new table fails this until its author
// decides.
func TestEveryImmutableTableHasADeletionRule(t *testing.T) {
	db, _ := migrated(t)
	kept := []string{"act", "cluster_deletion", "identity_revocation", "instance", "lapsed_epoch", "recovery_epoch", "recovery_exit",
		"recovery_restore", "role_grant", "role_grant_end", "schema_migrations"}
	rows, err := db.Query(`SELECT c.relname, t.tgnargs FROM pg_trigger t JOIN pg_class c ON c.oid = t.tgrelid
		WHERE t.tgname IN ('immutable_rows', 'no_delete') ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var table string
		var args int
		if err := rows.Scan(&table, &args); err != nil {
			t.Fatal(err)
		}
		seen++
		if want := 1 - b2i(slices.Contains(kept, table)); args != want {
			t.Errorf("table %s: %d deletion rules, want %d", table, args, want)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if seen <= len(kept) {
		t.Fatalf("%d immutable tables read", seen)
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
