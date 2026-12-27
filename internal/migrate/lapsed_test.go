package migrate

import (
	"context"
	"slices"
	"testing"

	"github.com/ginsys/bronzeward/internal/dbtest"
	"github.com/ginsys/bronzeward/internal/id"
)

// §10.6 "Recovery mode and restore": the grants, tokens and rules that an earlier version's entry
// had ended stay ended. The upgrade records every epoch but the current one as lapsed, and those
// records cannot be changed.
func TestUpgradeLapsesEarlierEpochs(t *testing.T) {
	db, _ := dbtest.New(t)
	ms, err := Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(context.Background(), db, ms[:1]); err != nil {
		t.Fatal(err)
	}
	first, _, err := Install(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	second, current := id.New(id.Epoch), id.New(id.Epoch)
	for _, ep := range []string{second, current} {
		mustExec(t, db, `INSERT INTO recovery_epoch (epoch, entered_at) VALUES ($1, now())`, ep)
		mustExec(t, db, `UPDATE installation_state SET epoch = $1`, ep)
	}
	if _, err := Apply(context.Background(), db, ms); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(`SELECT epoch FROM lapsed_epoch`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var lapsed []string
	for rows.Next() {
		var ep string
		if err := rows.Scan(&ep); err != nil {
			t.Fatal(err)
		}
		lapsed = append(lapsed, ep)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	want := []string{first, second}
	slices.Sort(lapsed)
	slices.Sort(want)
	if !slices.Equal(lapsed, want) {
		t.Fatalf("lapsed %v, want %v", lapsed, want)
	}
	for _, q := range []string{`DELETE FROM lapsed_epoch`, `UPDATE lapsed_epoch SET epoch = epoch`} {
		if _, err := db.Exec(q); err == nil {
			t.Errorf("%s was accepted", q)
		}
	}
}
