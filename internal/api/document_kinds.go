package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
)

// documentKindsBody is GET /clusters/{id}/document-kinds's answer (persistence-api.md §3.2): the
// document kinds the cluster's machines already set, sorted, and whether one of them sets the legacy
// configuration, which has no kind. Names only, never document text.
type documentKindsBody struct {
	Kinds  []string `json:"kinds"`
	Legacy bool     `json:"legacy"`
}

// recordedKinds is the document_kinds an import base revision stores for its document, read with the
// machine role when the revision is written.
func recordedKinds(docs []byte) string {
	kinds, legacy := ingest.DocumentKinds(docs)
	b, err := json.Marshal(documentKindsBody{Kinds: append([]string{}, kinds...), Legacy: legacy})
	if err != nil {
		panic(err) // a string list and a boolean
	}
	return string(b)
}

// getDocumentKinds is GET /clusters/{id}/document-kinds (ginsys/bronzeward#1543): the union of the kinds
// recorded on the newest import base revision of each of the cluster's machines, by the rule a machine's
// role uses. It selects the recorded column and never `document`, and so reads no stored copy: the
// importer, review and hide checks of the document read do not arise, and none is bypassed.
var getDocumentKinds = item(id.Cluster, func(ctx context.Context, tx *sql.Tx, cluster string) (string, any, error) {
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT true FROM cluster WHERE id = $1`, cluster).Scan(&exists); err != nil {
		return "", nil, err // sql.ErrNoRows is 404
	}
	body := documentKindsBody{Kinds: []string{}}
	err := eachRow(ctx, tx, `SELECT k FROM (SELECT DISTINCT ON (ib.machine) ib.document_kinds AS k
			FROM import_base_revision ib JOIN machine m ON m.id = ib.machine WHERE m.cluster = $1
			ORDER BY ib.machine, ib.created_at DESC, ib.id DESC) newest WHERE k IS NOT NULL`, cluster,
		func(row *sql.Rows) error {
			var raw []byte
			if err := row.Scan(&raw); err != nil {
				return err
			}
			var one documentKindsBody
			if err := json.Unmarshal(raw, &one); err != nil {
				return err
			}
			body.Kinds = append(body.Kinds, one.Kinds...)
			body.Legacy = body.Legacy || one.Legacy
			return nil
		})
	slices.Sort(body.Kinds)
	body.Kinds = slices.Compact(body.Kinds)
	return "", body, err
})
