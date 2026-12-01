package api

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
)

// Stored grants (persistence-api.md §10.6): the grant resource and its reads. A grant's roles on a
// request are auth.StoredRolesSQL's.

// grantBody is a grant as it is written and read. Clusters is null for an installation-wide grant,
// GrantedRole for a grant of the server's tool, and End for a grant with no recorded end.
type grantBody struct {
	ID           string        `json:"id"`
	Principal    string        `json:"principal"`
	Role         string        `json:"role"`
	Installation bool          `json:"installation"`
	Clusters     []string      `json:"clusters"`
	Reason       string        `json:"reason"`
	GrantedBy    string        `json:"grantedBy"`
	GrantedRole  *string       `json:"grantedRole"`
	Epoch        string        `json:"epoch"`
	At           time.Time     `json:"at"`
	Act          string        `json:"act"`
	State        string        `json:"state"`
	End          *grantEndBody `json:"end"`
}

// grantEndBody is a grant's one end, its revocation.
type grantEndBody struct {
	RevokedBy string    `json:"revokedBy"`
	Role      string    `json:"role"`
	Reason    string    `json:"reason"`
	Act       string    `json:"act"`
	Epoch     string    `json:"epoch"`
	At        time.Time `json:"at"`
}

// grantStates are the states a grant reads as, the values of the list's state filter, in the order
// the first that holds is taken (§10.6 "Records").
var grantStates = []string{"revoked", "subject-revoked", "earlier-epoch", "active"}

// grantStateSQL is the state of grant g, its subject's principal p and its end e, where the SQL
// term denied is the listed humans as a JSON array (deniedHumans).
func grantStateSQL(denied string) string {
	return `CASE WHEN e.role_grant IS NOT NULL THEN 'revoked'
			WHEN p.revoked OR ` + listedSQL("p", denied) + ` THEN 'subject-revoked'
			WHEN g.epoch <> (SELECT epoch FROM installation_state) THEN 'earlier-epoch' ELSE 'active' END`
}

// grantFrom defines the aliases grantStateSQL uses.
const grantFrom = `FROM role_grant g JOIN principal p ON p.id = g.subject LEFT JOIN role_grant_end e ON e.role_grant = g.id`

func selectGrant(denied string) string {
	return `SELECT g.id, g.subject, g.role, g.installation, array_to_string(g.clusters, ','), g.reason, g.granted_by,
			g.granted_role, g.epoch, g.at, g.act, ` + grantStateSQL(denied) + `,
			e.revoked_by, e.role, e.reason, e.act, e.epoch, e.at
		` + grantFrom
}

func scanGrant(r interface{ Scan(...any) error }) (*grantBody, error) {
	b := &grantBody{}
	var clusters, by, role, reason, act, epoch sql.NullString
	var ended sql.NullTime
	if err := r.Scan(&b.ID, &b.Principal, &b.Role, &b.Installation, &clusters, &b.Reason, &b.GrantedBy, &b.GrantedRole,
		&b.Epoch, &b.At, &b.Act, &b.State, &by, &role, &reason, &act, &epoch, &ended); err != nil {
		return nil, err
	}
	b.At = b.At.UTC()
	if clusters.Valid {
		b.Clusters = strings.Split(clusters.String, ",")
	}
	if by.Valid {
		b.End = &grantEndBody{RevokedBy: by.String, Role: role.String, Reason: reason.String, Act: act.String,
			Epoch: epoch.String, At: ended.Time.UTC()}
	}
	return b, nil
}

// listGrants takes the filters principal and state (§10.6).
func listGrants(a *API, w http.ResponseWriter, q *request) {
	readIn(a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
		limit, after, ref := page(q, id.Grant)
		if ref != nil {
			return "", nil, ref
		}
		v := q.r.URL.Query()
		principal, state := v.Get("principal"), v.Get("state")
		if (state != "" && !slices.Contains(grantStates, state)) || (principal != "" && id.MustHave(principal, id.Principal) != nil) {
			return "", nil, refuse(http.StatusBadRequest, "invalid-request", "principal and state each name a value of their kind")
		}
		denied, err := a.deniedHumans()
		if err != nil {
			return "", nil, err
		}
		out, err := pageRows(ctx, tx, q, limit, after, selectGrant("$3")+` WHERE g.id > $1 AND ($4 = '' OR g.subject = $4)
				AND ($5 = '' OR `+grantStateSQL("$3")+` = $5) ORDER BY g.id LIMIT $2`,
			func(r *sql.Rows) (*grantBody, string, error) {
				b, err := scanGrant(r)
				if err != nil {
					return nil, "", err
				}
				return b, b.ID, nil
			}, denied, principal, state)
		return "", out, err
	})
}

func getGrant(a *API, w http.ResponseWriter, q *request) {
	item(id.Grant, func(ctx context.Context, tx *sql.Tx, v string) (string, any, error) {
		denied, err := a.deniedHumans()
		if err != nil {
			return "", nil, err
		}
		b, err := scanGrant(tx.QueryRowContext(ctx, selectGrant("$2")+` WHERE g.id = $1`, v, denied))
		return "", b, err
	})(a, w, q)
}
