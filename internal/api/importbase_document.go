package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"github.com/ginsys/bronzeward/internal/id"
)

// importBaseDocumentBody is the import base text read's answer (§9.3, choice §17.41): the stored
// sanitized document and nothing it was made from. No declarations, digest, baseline ciphertext or
// generation path: the document's own text carries the references it holds.
type importBaseDocumentBody struct {
	ID       string `json:"id"`
	Machine  string `json:"machine"`
	Document string `json:"document"`
}

// selectImportBaseDocument reads the stored text of revision $1 for a caller who is ($2) or is not a
// permitted reader. For a caller who is not, a hidden copy gives no row, so the text of a refused
// request is never selected (§3.2.1).
const selectImportBaseDocument = `SELECT document ` + importBaseReadable

// checkImportBaseReadable is the same read without the text, for a caller that needs only to know
// the revision is not refused to it (the equivalence check composes the text itself, once).
const checkImportBaseReadable = `SELECT true ` + importBaseReadable

const importBaseReadable = `FROM import_base_revision
	WHERE id = $1 AND ($2::boolean OR NOT import_base_hidden($1))`

// importBaseOrigin is the ingestion-written ancestor of a revision, itself when it has no parent: a
// thinned revision is read by its parent's readers (§3.2.2), so every read rule is that of the
// revision an ingestion wrote.
const importBaseOrigin = `WITH RECURSIVE chain(id, parent) AS (
	SELECT id, parent FROM import_base_revision WHERE id = $1
	UNION ALL
	SELECT r.id, r.parent FROM import_base_revision r JOIN chain c ON r.id = c.parent)
	SELECT id FROM chain WHERE parent IS NULL`

// readImportBaseDocument is the document of revision rev, or the refusal of the caller's read of
// it, past the author role its callers hold the caller to.
func readImportBaseDocument(ctx context.Context, tx *sql.Tx, q *request, rev string) (importBaseDocumentBody, error) {
	return readImportBase(ctx, tx, q, rev, true)
}

// checkImportBaseRead is readImportBaseDocument's refusals for revision rev, with no text selected.
func checkImportBaseRead(ctx context.Context, tx *sql.Tx, q *request, rev string) error {
	_, err := readImportBase(ctx, tx, q, rev, false)
	return err
}

// readImportBase is readImportBaseDocument, selecting the text only where withText.
func readImportBase(ctx context.Context, tx *sql.Tx, q *request, rev string, withText bool) (importBaseDocumentBody, error) {
	var body importBaseDocumentBody
	// The importer, and the claim that carried the import: its kind, its source, its review and who
	// continued it. A revision with no ingest operation or claim, and a claim with no recorded source,
	// read empty strings, which no check below admits.
	var author, kind, source, review, continuedBy string
	err := tx.QueryRowContext(ctx, `SELECT r.machine, o.author, coalesce(c.kind, ''), coalesce(c.source, ''), coalesce(c.review, ''),
			coalesce(c.continued_by, '')
		FROM import_base_revision r
		JOIN import_base_revision o ON o.id = (`+importBaseOrigin+`)
		LEFT JOIN operation op ON op.kind = 'ingest' AND op.result ->> 'importBaseRevision' = o.id
		LEFT JOIN staging_claim c ON c.id = op.ingestion
		WHERE r.id = $1`, rev).Scan(&body.Machine, &author, &kind, &source, &review, &continuedBy)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return body, refuse(http.StatusNotFound, "not-found", "no such import base revision")
	case err != nil:
		return body, err
	case source == "machine":
		// The author role may read a node's configuration (the route admits only that role): no
		// importer, review or kind test applies, a drift adoption included.
	case q.principal.ID != author:
		// Whatever the review state: the refusal tells another identity nothing about it.
		return body, refuse(http.StatusForbidden, "forbidden", "only the author of this import reads its document").
			with("rule", "not-the-importer")
	case source != "document":
		// A claim with no recorded source cannot say what it read (fail closed).
		return body, refuse(http.StatusConflict, "conflict", "this import's configuration was not provided as a file").
			with("rule", "import-not-reviewed")
	case kind != "import" || review != "continued" || continuedBy != author:
		return body, refuse(http.StatusConflict, "conflict", "this import was not continued by you after an operator review").
			with("rule", "import-not-reviewed")
	}
	body.ID = rev
	// The hide only adds a refusal, after every check above (§3.2.1).
	if withText {
		err = tx.QueryRowContext(ctx, selectImportBaseDocument, rev, permittedReader(q, q.cluster)).Scan(&body.Document)
	} else {
		var readable bool
		err = tx.QueryRowContext(ctx, checkImportBaseReadable, rev, permittedReader(q, q.cluster)).Scan(&readable)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return body, refuse(http.StatusForbidden, "forbidden", "a warden hid this stored copy").with("rule", "copy-hidden")
	}
	return body, err
}

// getImportBaseDocument is GET /import-base-revisions/{id}/document (§9.2, choice §17.41): the
// sanitized document of an import base revision, to any `author` when the claim recorded the source
// machine (the owner's decision of 2026-11-21: the author role may read a node's configuration), a
// drift adoption included. An import from a file a person provided is read only by the author who
// made it, and only when that same author continued its operator review; no-store, recording no
// act. The document can still hold a value nobody marked, so for a file import a caller who is not
// the importer is refused before anything of the review is revealed, and a refused request never
// selects the text.
func getImportBaseDocument(a *API, w http.ResponseWriter, q *request) {
	w.Header().Set("Cache-Control", "no-store")
	rev := q.r.PathValue("id")
	var body importBaseDocumentBody
	err := readTx(a, q, func(ctx context.Context, tx *sql.Tx) error {
		if q.r.URL.RawQuery != "" {
			return refuse(http.StatusBadRequest, "invalid-request", "an item read takes no query")
		}
		if id.MustHave(rev, id.ImportBase) != nil {
			return refuse(http.StatusNotFound, "not-found", "no such import base revision")
		}
		var err error
		body, err = readImportBaseDocument(ctx, tx, q, rev)
		return err
	})
	setEpoch(w, q) // the epoch the read held; a 401 drops it again
	if err != nil {
		a.fail(w, q, err)
		return
	}
	writeJSON(w, "application/json", http.StatusOK, body)
}
