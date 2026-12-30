package migrate

import (
	"context"
	"slices"
	"testing"

	"github.com/ginsys/bronzeward/internal/dbtest"
	"github.com/ginsys/bronzeward/internal/id"
)

// §11.1: the migration that adds the mark leaves every cluster of an earlier schema unmarked, with
// its waiting changes as they were and the new tables empty.
func TestUpgradeLeavesClustersUnsaved(t *testing.T) {
	db, _ := dbtest.Empty(t)
	ms, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(context.Background(), db, ms[:3]); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Install(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	cluster, author, change := id.New(id.Cluster), id.New(id.Principal), id.New(id.Change)
	mustExec(t, db, `INSERT INTO principal (id, kind, iss, sub, created_at) VALUES ($1, 'human', 'https://idp.test', 'alice', now())`, author)
	mustExec(t, db, `INSERT INTO cluster (id, name, endpoint, contract, talos_cluster_id, created_at)
		VALUES ($1, 'office', 'https://cp.example.test:6443', 'v1.13', '8TMwqXnWOTdw7xFDHSn+f6JMbBQrSWAuyzCfGIRVSL0=', now())`, cluster)
	mustExec(t, db, `INSERT INTO waiting_change (id, cluster, act, place, document, pointer, text, author, at, revision)
		VALUES ($1, $2, 'set', 'all', '', '/machine/env/A', 'a', $3, now(), 1)`, change, cluster, author)
	applied, err := Apply(context.Background(), db, ms[:4])
	if err != nil || !slices.Equal(applied, []int{4}) {
		t.Fatalf("applied %v, %v; want version 4 alone", applied, err)
	}
	var saved bool
	var text string
	var revision, rows int
	if err := db.QueryRow(`SELECT c.saved, w.text, w.revision,
			(SELECT count(*) FROM waiting_change_reference) + (SELECT count(*) FROM own_text_reference)
			+ (SELECT count(*) FROM release_own_text)
		FROM cluster c JOIN waiting_change w ON w.cluster = c.id WHERE c.id = $1 AND w.id = $2`,
		cluster, change).Scan(&saved, &text, &revision, &rows); err != nil {
		t.Fatal(err)
	}
	if saved || text != "a" || revision != 1 || rows != 0 {
		t.Fatalf("saved %v, change %q at revision %d, %d rows in the new tables", saved, text, revision, rows)
	}
}
