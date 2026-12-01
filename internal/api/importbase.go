package api

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
)

// importBaseBody is the import base summary (§3.2, §9.3, choice §17.38): that a revision exists,
// whose it is, when it was written and how much it holds, and nothing it holds. It carries no
// document text, no digest, no reference name and no generation path: documentBytes is the
// stored document's size, references and embedded are counts.
type importBaseBody struct {
	ID            string    `json:"id"`
	Machine       string    `json:"machine"`
	Author        string    `json:"author"`
	CreatedAt     time.Time `json:"createdAt"`
	DocumentBytes int       `json:"documentBytes"`
	References    int       `json:"references"`
	Embedded      int       `json:"embedded"`
	// Hidden is null for a copy no warden hid (§3.2.1).
	Hidden *hiddenBody `json:"hidden"`
}

// hiddenBody is a hide as the summary shows it; the reason only to a permitted reader.
type hiddenBody struct {
	By     string    `json:"by"`
	At     time.Time `json:"at"`
	Reason string    `json:"reason,omitempty"`
}

// getImportBase is GET /import-base-revisions/{id} (§9.2): the one read of an import base
// revision. It selects the document's size and never the document, so the text cannot reach the
// answer, and answers an author under no-store like the review read.
func getImportBase(a *API, w http.ResponseWriter, q *request) {
	w.Header().Set("Cache-Control", "no-store")
	item(id.ImportBase, func(ctx context.Context, tx *sql.Tx, v string) (string, any, error) {
		var b importBaseBody
		var by, reason sql.NullString
		var at sql.NullTime
		err := tx.QueryRowContext(ctx, `SELECT r.id, r.machine, r.author, r.created_at, octet_length(r.document),
				(SELECT count(*) FROM import_base_reference c WHERE c.revision = r.id), jsonb_array_length(r.embedded),
				h.principal, h.at, CASE WHEN $2::boolean THEN h.reason END
			FROM import_base_revision r LEFT JOIN import_copy_hide h ON h.revision = r.id
			WHERE r.id = $1`, v, permittedReader(q, q.cluster)).
			Scan(&b.ID, &b.Machine, &b.Author, &b.CreatedAt, &b.DocumentBytes, &b.References, &b.Embedded, &by, &at, &reason)
		b.CreatedAt = b.CreatedAt.UTC()
		if by.Valid {
			b.Hidden = &hiddenBody{By: by.String, At: at.Time.UTC(), Reason: reason.String}
		}
		return "", b, err
	})(a, w, q)
}
