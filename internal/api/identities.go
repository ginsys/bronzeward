package api

import (
	"context"
	"database/sql"
	"net/http"

	"github.com/ginsys/bronzeward/internal/id"
)

// identityEntry is one entry of GET /identities (§9.2, choice §17.88): a principal row, as the
// choice of an identity to revoke needs it. A member that does not apply to its kind is null.
type identityEntry struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"` // human or service
	Issuer      *string `json:"issuer"`
	Subject     *string `json:"subject"`
	Display     *string `json:"display"` // a human's display name, null until its own token gave one
	Service     *string `json:"service"`
	Responsible *string `json:"responsible"` // a service identity's responsible human
	Revoked     bool    `json:"revoked"`
}

// listIdentities answers GET /identities: every principal row, a page in identifier order. The
// list names every person with a row, so it is served under no-store and only to an admin.
func listIdentities(a *API, w http.ResponseWriter, q *request) {
	readIn(a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
		limit, after, ref := page(q, id.Principal)
		if ref != nil {
			return "", nil, ref
		}
		w.Header().Set("Cache-Control", "no-store")
		res, err := pageRows(ctx, tx, q, limit, after, `SELECT id, kind, iss, sub, display, name, responsible, revoked
			FROM principal WHERE id > $1 ORDER BY id LIMIT $2`,
			func(rows *sql.Rows) (identityEntry, string, error) {
				var e identityEntry
				var iss, sub, display, name, responsible sql.NullString
				if err := rows.Scan(&e.ID, &e.Kind, &iss, &sub, &display, &name, &responsible, &e.Revoked); err != nil {
					return e, "", err
				}
				for _, m := range []struct {
					to   **string
					from sql.NullString
				}{{&e.Issuer, iss}, {&e.Subject, sub}, {&e.Display, display}, {&e.Service, name}, {&e.Responsible, responsible}} {
					if m.from.Valid {
						*m.to = &m.from.String
					}
				}
				return e, e.ID, nil
			})
		return "", res, err
	})
}
