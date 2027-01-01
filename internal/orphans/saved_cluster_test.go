package orphans

import (
	"slices"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
)

// The reference rows of a waiting change and of an own text name generations too (persistence-api.md
// §11.1): neither is an orphan, with a generation that nothing names as the control.
func TestSavedClusterReferences(t *testing.T) {
	w := newWorld(t)
	claim := w.claim(t, "encrypted", "abandoned", "-1 hour", "-1 minute")
	ofChange, ofOwnText, unnamed := w.gen(w.a, claim), w.gen(w.a, claim), w.gen(w.a, claim)
	change := id.New(id.Change)
	exec(t, w.db, `INSERT INTO waiting_change (id, cluster, act, place, document, pointer, text, author, at, revision)
		VALUES ($1, $2, 'set', 'all', '', '/machine/env/A', 'a', (SELECT min(id) FROM principal), now(), 1)`, change, w.a)
	exec(t, w.db, `INSERT INTO waiting_change_reference (change, name, kind, version, encoding, generation)
		VALUES ($1, 'registry/x', 'string', 1, NULL, $2)`, change, ofChange)
	// A text's references are written with the text.
	own := id.New(id.OwnText)
	tx, err := w.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO own_text (id, cluster, document, embedded) VALUES ($1, $2, '', '[]')`, []any{own, w.a}},
		{`INSERT INTO own_text_reference (own_text, cluster, name, kind, version, encoding, generation)
			VALUES ($1, $2, 'registry/x', 'string', 1, NULL, $3)`, []any{own, w.a, ofOwnText}},
	} {
		if _, err := tx.Exec(q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for _, saved := range []bool{false, true} {
		exec(t, w.db, `UPDATE cluster SET saved = $1 WHERE id = $2`, saved, w.a)
		for _, o := range []options{{}, {split: true}} {
			r, err := collect(t.Context(), &fakeLister{tree: w.tree}, w.db, "", o)
			if err != nil {
				t.Fatal(err)
			}
			if got := paths(r.Orphans); !slices.Equal(got, []string{unnamed}) {
				t.Errorf("saved %v, two statements %v: orphans %q, want %q", saved, o.split, got, unnamed)
			}
		}
	}
}
