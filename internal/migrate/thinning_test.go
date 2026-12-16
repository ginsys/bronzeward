package migrate

import (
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
	// An ingested revision still needs all four columns.
	for name, q := range map[string]string{
		"no ciphertext":    `INSERT INTO import_base_revision (id, machine, document, embedded, baseline_digest, baseline_digest_key, configuration_digest, created_at, author) VALUES ($1, $2, 'x', '[]', $3, 'k:1', $3, now(), ` + firstAuthor + `)`,
		"no keyed digest":  `INSERT INTO import_base_revision (id, machine, document, embedded, baseline_ciphertext, baseline_digest_key, configuration_digest, created_at, author) VALUES ($1, $2, 'x', '[]', '\x01', 'k:1', $3, now(), ` + firstAuthor + `)`,
		"no configuration": `INSERT INTO import_base_revision (id, machine, document, embedded, baseline_ciphertext, baseline_digest, baseline_digest_key, created_at, author) VALUES ($1, $2, 'x', '[]', '\x01', $3, 'k:1', now(), ` + firstAuthor + `)`,
		"none of the four": `INSERT INTO import_base_revision (id, machine, document, embedded, created_at, author) VALUES ($1, $2, 'x', '[]', now(), ` + firstAuthor + `)`,
	} {
		if _, err := db.Exec(q, id.New(id.ImportBase), a.machine, digest(1)); err == nil {
			t.Errorf("%s: an ingested revision was admitted", name)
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
