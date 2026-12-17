package migrate

import (
	"strconv"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
)

const (
	// insertThinned is a thinned revision (persistence-api.md §3.2.2): a parent, and no baseline
	// ciphertext, keyed digest or configuration digest.
	insertThinned = `INSERT INTO import_base_revision (id, machine, parent, document, embedded, created_at, author)
		VALUES ($1, $2, $3, $4, '[]', now(), ` + firstAuthor + `)`
)

// PA §3.2.2, §16 "the thinned revision": the schema admits a revision with a parent and none of the four
// baseline columns, and refuses each mix of the two forms, a parent of another machine, an unknown
// parent and a removed-hostname record on a thinned revision.
func TestThinnedImportBaseConstraints(t *testing.T) {
	db, _ := installed(t)
	a := adoptionRows(t, db)
	mustExec(t, db, insertThinned, id.New(id.ImportBase), a.machine, a.ibr, "machine:\n  type: worker\n")
	// Each mix of the four baseline columns other than all four set, with no parent, is refused as the
	// CHECK, with every placeholder bound; the control is all four set, which is admitted.
	baseline := []string{"baseline_ciphertext", "baseline_digest", "baseline_digest_key", "configuration_digest"}
	values := map[string]any{"baseline_ciphertext": []byte{1}, "baseline_digest": digest(1), "baseline_digest_key": "k:1", "configuration_digest": digest(1)}
	insertWith := func(parent any, with []string) error {
		cols, marks := "id, machine, document, embedded, created_at, author", "$1, $2, 'x', '[]', now(), "+firstAuthor
		args := []any{id.New(id.ImportBase), a.machine}
		if parent != nil {
			cols, marks, args = cols+", parent", marks+", $3", append(args, parent)
		}
		for _, c := range with {
			args = append(args, values[c])
			cols, marks = cols+", "+c, marks+", $"+strconv.Itoa(len(args))
		}
		_, err := db.Exec("INSERT INTO import_base_revision ("+cols+") VALUES ("+marks+")", args...)
		return err
	}
	if err := insertWith(nil, baseline); err != nil {
		t.Fatalf("control: an ingested revision with all four columns: %v", err)
	}
	for mask := 0; mask < 16; mask++ { // every subset of the four
		var with []string
		for i, c := range baseline {
			if mask&(1<<i) != 0 {
				with = append(with, c)
			}
		}
		if mask != 15 {
			if got := sqlState(insertWith(nil, with)); got != "23514" {
				t.Errorf("an ingested revision with only %v: SQLSTATE %q; want 23514", with, got)
			}
		}
		if mask != 0 {
			if got := sqlState(insertWith(a.ibr, with)); got != "23514" {
				t.Errorf("a thinned revision with %v: SQLSTATE %q; want 23514", with, got)
			}
		}
	}
	for _, c := range []struct {
		name, q string
		args    []any
		want    string
	}{
		{"a parent and a ciphertext", `INSERT INTO import_base_revision (id, machine, parent, document, embedded, baseline_ciphertext, created_at, author)
			VALUES ($1, $2, $3, 'x', '[]', '\x01', now(), ` + firstAuthor + `)`, []any{id.New(id.ImportBase), a.machine, a.ibr}, "23514"},
		{"a parent and a configuration digest", `INSERT INTO import_base_revision (id, machine, parent, document, embedded, configuration_digest, created_at, author)
			VALUES ($1, $2, $3, 'x', '[]', $4, now(), ` + firstAuthor + `)`, []any{id.New(id.ImportBase), a.machine, a.ibr, digest(1)}, "23514"},
		{"a parent and a removed hostname", `INSERT INTO import_base_revision (id, machine, parent, document, embedded, filled_hostname, filled_hostname_equal,
			created_at, author) VALUES ($1, $2, $3, 'x', '[]', 'web-1', true, now(), ` + firstAuthor + `)`, []any{id.New(id.ImportBase), a.machine, a.ibr}, "23514"},
		{"a parent of another machine", insertThinned, []any{id.New(id.ImportBase), a.machine, a.otherIBR, "x"}, "23503"},
		{"an unknown parent", insertThinned, []any{id.New(id.ImportBase), a.machine, id.New(id.ImportBase), "x"}, "23503"},
	} {
		_, err := db.Exec(c.q, c.args...)
		if got := sqlState(err); got != c.want {
			t.Errorf("%s: SQLSTATE %q; want %s", c.name, got, c.want)
		}
	}
}
