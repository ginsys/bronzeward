package api

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
)

// versionNumber is the number of the version that is the release row r: its position among its
// cluster's releases in the order of their publication times, from 1 (persistence-api.md §3.8). The
// number is not stored. The identifier orders releases of one time.
func versionNumber(r string) string {
	return `(SELECT count(*) FROM release v WHERE v.cluster = ` + r + `.cluster
		AND (v.published_at, v.id) <= (` + r + `.published_at, ` + r + `.id))`
}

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
		out, err := listRows(ctx, tx, q, id.Release, `SELECT r.id, `+versionNumber("r")+`, r.published_by, r.published_role, r.published_at
			FROM release r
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
