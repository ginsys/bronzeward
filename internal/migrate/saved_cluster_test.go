package migrate

import (
	"context"
	"testing"

	"github.com/ginsys/bronzeward/internal/dbtest"
	"github.com/ginsys/bronzeward/internal/id"
)

// §11.1: the migration that adds the mark leaves every cluster of an earlier schema unmarked, with
// its waiting changes as they were.
func TestUpgradeLeavesClustersUnsaved(t *testing.T) {
	db, _ := dbtest.New(t)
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
	cluster, author := id.New(id.Cluster), id.New(id.Principal)
	mustExec(t, db, `INSERT INTO principal (id, kind, iss, sub, created_at) VALUES ($1, 'human', 'https://idp.test', 'alice', now())`, author)
	mustExec(t, db, `INSERT INTO cluster (id, name, endpoint, contract, talos_cluster_id, created_at)
		VALUES ($1, 'office', 'https://cp.example.test:6443', 'v1.13', '8TMwqXnWOTdw7xFDHSn+f6JMbBQrSWAuyzCfGIRVSL0=', now())`, cluster)
	mustExec(t, db, `INSERT INTO waiting_change (id, cluster, act, place, document, pointer, text, author, at, revision)
		VALUES ($1, $2, 'set', 'all', '', '/machine/env/A', 'a', $3, now(), 1)`, id.New(id.Change), cluster, author)
	if _, err := Apply(context.Background(), db, ms); err != nil {
		t.Fatal(err)
	}
	var saved bool
	var changes int
	if err := db.QueryRow(`SELECT saved, (SELECT count(*) FROM waiting_change WHERE cluster = c.id) FROM cluster c WHERE id = $1`,
		cluster).Scan(&saved, &changes); err != nil {
		t.Fatal(err)
	}
	if saved || changes != 1 {
		t.Fatalf("saved %v, %d waiting changes", saved, changes)
	}
}
