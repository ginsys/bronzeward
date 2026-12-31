package api

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
)

// withVersions names the table versions: every release and its version number, its position among
// its cluster's releases in the order of their publication times, from 1 (persistence-api.md §3.8).
// The number is not stored. The identifier orders releases of one time. It is computed once for each
// query, whatever the number of rows: no index leads with the cluster.
const withVersions = `WITH versions AS MATERIALIZED (SELECT id, row_number() OVER
	(PARTITION BY cluster ORDER BY published_at, id) AS number FROM release) `

// madeByPublication is how a version was made. A save and going back are not built (§3.8).
const madeByPublication = "publication"

// versionBody is one line of the version list.
type versionBody struct {
	Release     string    `json:"release"`
	Number      int       `json:"number"`
	PublishedBy createdBy `json:"publishedBy"`
	PublishedAt time.Time `json:"publishedAt"`
	MadeBy      string    `json:"madeBy"`
}

// listVersions is GET /clusters/{id}/versions: the cluster's releases, newest first. The cursor
// names a release, and the page goes on after that release's place in the order. It opens no text.
func listVersions(a *API, w http.ResponseWriter, q *request) {
	cluster := q.r.PathValue("id")
	readInOn(readSnapshot, a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
		if err := clusterExists(ctx, tx, cluster); err != nil {
			return "", nil, err
		}
		out, err := listRows(ctx, tx, q, id.Release, withVersions+`SELECT r.id, v.number, r.published_by, r.published_role, r.published_at
			FROM release r JOIN versions v ON v.id = r.id
			WHERE r.cluster = $3 AND ($1 = '' OR (r.published_at, r.id) <
				(SELECT c.published_at, c.id FROM release c WHERE c.id = $1 AND c.cluster = $3))
			ORDER BY r.published_at DESC, r.id DESC LIMIT $2`,
			func(rows *sql.Rows) (versionBody, string, error) {
				b := versionBody{MadeBy: madeByPublication}
				err := rows.Scan(&b.Release, &b.Number, &b.PublishedBy.Principal, &b.PublishedBy.Role, &b.PublishedAt)
				b.PublishedAt = b.PublishedAt.UTC()
				return b, b.Release, err
			}, cluster)
		return "", out, err
	})
}
