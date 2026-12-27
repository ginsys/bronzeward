package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/id"
)

// Stored grants (persistence-api.md §10.6): the grant resource, its writing and its reads. A grant's
// roles on a request are auth.StoredRolesSQL's.

func grantCreation() effectRoute {
	return effectRoute{action: "grant.create", input: func() input { return &grantInput{} }, prepare: prepareGrant,
		effect: writeGrant}
}

// grantSubject names a person by issuer and subject, so that one who never signed in can be named.
type grantSubject struct {
	Issuer  string `json:"issuer"`
	Subject string `json:"subject"`
}

// grantInput is the body of POST /grants.
type grantInput struct {
	Subject      *grantSubject `json:"subject"`
	Role         string        `json:"role"`
	Installation *bool         `json:"installation"`
	Clusters     []string      `json:"clusters"`
	Reason       string        `json:"reason"`
	principal    string        // the subject's, resolved by prepareGrant
}

// check refuses what the body alone shows to be wrong: each 422 validation-failed (§10.6
// "Routes"), save the reason, which is refused as an approval revocation's is.
func (in *grantInput) check(a *API) error {
	invalid := func(detail string) error {
		return refuse(http.StatusUnprocessableEntity, "validation-failed", detail)
	}
	switch {
	case in.Subject == nil || in.Subject.Subject == "":
		return invalid("subject must name an issuer and a subject")
	case in.Subject.Issuer != a.issuer:
		return invalid("subject.issuer is not the configured issuer")
	case !slices.Contains(anyRole, auth.Role(in.Role)):
		return invalid("role must be viewer, author, publisher, warden or admin")
	case in.Installation != nil && !*in.Installation:
		return invalid("installation, when given, must be true")
	case (in.Installation == nil) == (in.Clusters == nil):
		return invalid("exactly one of installation and clusters is required")
	case in.Clusters != nil && in.Role == string(auth.Admin):
		return invalid("admin takes installation only")
	case in.Clusters != nil:
		if detail := clustersDetail(in.Clusters); detail != "" {
			return invalid(detail)
		}
	}
	return (&reasonInput{Reason: in.Reason}).check(a)
}

// maxGrantClusters is the most clusters one grant names (§10.6 "Records").
const maxGrantClusters = 256

// clustersDetail is what is wrong with a grant's clusters, or "": 1 to maxGrantClusters cluster
// identifiers, each once. That each exists is T5h's read (writeGrant).
func clustersDetail(clusters []string) string {
	if len(clusters) == 0 || len(clusters) > maxGrantClusters {
		return fmt.Sprintf("clusters must name 1 to %d clusters", maxGrantClusters)
	}
	seen := make(map[string]bool, len(clusters))
	for _, c := range clusters {
		switch {
		case id.MustHave(c, id.Cluster) != nil:
			return "clusters must name clusters by their cl identifiers"
		case seen[c]:
			return "clusters names " + c + " more than once"
		}
		seen[c] = true
	}
	return ""
}

// subjectRevoked is the refusal of a grant to a subject that is revoked or listed in
// deniedSubjects.
func subjectRevoked() *refusal {
	return refuse(http.StatusConflict, "conflict", "the subject is revoked or listed in deniedSubjects").
		with("rule", "subject-revoked")
}

// prepareGrant gives the subject its principal row, in its own short transaction, so that a person
// can be granted a role before their first sign-in; a listed subject gets none (§10.6).
func prepareGrant(ctx context.Context, a *API, q *request) error {
	in := q.input.(*grantInput)
	idn, err := auth.EnsureHuman(ctx, a.db, a.denied, in.Subject.Issuer, in.Subject.Subject)
	switch {
	case errors.Is(err, auth.ErrIdentityRevoked):
		return subjectRevoked()
	case err != nil:
		return fmt.Errorf("%w: %w", errUnavailable, err)
	}
	in.principal = idn
	return nil
}

// writeGrant is T5h: the actor's and the subject's principals FOR SHARE in id order (one lock where
// they are one), neither revoked, and the actor still admin on grants read after those locks.
func writeGrant(ctx context.Context, _ *API, tx *sql.Tx, q *request) (result, error) {
	in := q.input.(*grantInput)
	ids := []string{in.principal, q.principal.ID}
	slices.Sort(ids)
	revoked := map[string]bool{}
	for _, p := range slices.Compact(ids) {
		var r bool
		if err := tx.QueryRowContext(ctx, `SELECT revoked FROM principal WHERE id = $1 FOR SHARE`, p).Scan(&r); err != nil {
			return result{}, err
		}
		revoked[p] = r
	}
	if revoked[q.principal.ID] {
		return result{}, refuse(http.StatusForbidden, "identity-revoked", "")
	}
	if err := reread(ctx, tx, q); err != nil {
		return result{}, err
	}
	if revoked[in.principal] {
		return result{}, subjectRevoked()
	}
	// The named clusters are read without a row lock: a deletion (§3.6) takes the installation state
	// FOR UPDATE, so none goes while this request holds it.
	var clusters any // NULL for an installation-wide grant
	if in.Clusters != nil {
		clusters = in.Clusters
		var unknown string
		switch err := tx.QueryRowContext(ctx, `SELECT c FROM unnest($1::text[]) WITH ORDINALITY AS t(c, n)
			WHERE NOT EXISTS (SELECT FROM cluster WHERE id = c) ORDER BY n LIMIT 1`, in.Clusters).Scan(&unknown); {
		case err == nil:
			return result{}, refuse(http.StatusUnprocessableEntity, "validation-failed", "clusters names a cluster that does not exist: "+unknown)
		case !errors.Is(err, sql.ErrNoRows):
			return result{}, err
		}
	}
	role := string(q.role)
	b := &grantBody{ID: id.New(id.Grant), Principal: in.principal, Role: in.Role, Installation: in.Clusters == nil, Clusters: in.Clusters,
		Reason: in.Reason, GrantedBy: q.principal.ID, GrantedRole: &role, Epoch: q.epoch, Act: q.actID, State: "active"}
	// §5 rule 4: the grant's time follows every lock wait, the act-order lock's included.
	write := func(ctx context.Context, tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `INSERT INTO role_grant (id, subject, role, installation, clusters, reason, granted_by,
				granted_role, epoch, act, at) VALUES ($1, $2, $3, $4, $5::text[], $6, $7, $8, $9, $10, clock_timestamp()) RETURNING at`,
			b.ID, b.Principal, b.Role, b.Installation, clusters, b.Reason, b.GrantedBy, role, b.Epoch, b.Act).Scan(&b.At)
		b.At = b.At.UTC()
		return err
	}
	return result{status: http.StatusCreated, location: prefix + "/grants/" + b.ID, body: b, subjects: []string{b.ID, b.Principal},
		atActOrder: write}, nil
}

func grantRevocation() effectRoute {
	return effectRoute{action: "grant.revoke", input: func() input { return &reasonInput{} }, effect: revokeGrant}
}

// grantRevocationBody answers a revocation.
type grantRevocationBody struct {
	Grant     string    `json:"grant"`
	RevokedBy string    `json:"revokedBy"`
	Role      string    `json:"role"`
	Reason    string    `json:"reason"`
	Act       string    `json:"act"`
	Epoch     string    `json:"epoch"`
	At        time.Time `json:"at"`
}

// grantRules selects the rules that revoking grant $2 ends: those its subject $1 wrote and no
// recovery entry of an earlier version ended, on a cluster it covered, where it is a warden or admin
// grant (§10.6 "A revoked grant ends the subject's rules"). What another grant or the mapping still
// gives is not asked.
const grantRules = `FROM approval_rule r WHERE r.author = $1 AND ` + unlapsedRule + ` AND EXISTS (SELECT FROM role_grant g
	WHERE g.id = $2 AND g.role IN ('warden', 'admin') AND (g.installation OR r.cluster = ANY(g.clusters)))`

// revokeGrant is T5i: the principals in id order, the actor's FOR SHARE and the subject's FOR NO KEY
// UPDATE (the stronger alone where they are one), the actor not revoked and still admin; the grant
// reading active or subject-revoked, read after those locks; then the rules it ends FOR UPDATE in id
// order. The ends of those unexpired with none recorded are written by a later statement.
func revokeGrant(ctx context.Context, a *API, tx *sql.Tx, q *request) (result, error) {
	grant := q.r.PathValue("id")
	missing := refuse(http.StatusNotFound, "not-found", "no such grant")
	if id.MustHave(grant, id.Grant) != nil {
		return result{}, missing
	}
	// A grant row is immutable, so its subject is read before the principals' locks.
	var subject string
	err := tx.QueryRowContext(ctx, `SELECT subject FROM role_grant WHERE id = $1`, grant).Scan(&subject)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return result{}, missing
	case err != nil:
		return result{}, err
	}
	ids := []string{subject, q.principal.ID}
	slices.Sort(ids)
	var actorRevoked bool
	for _, p := range slices.Compact(ids) {
		strength := "SHARE"
		if p == subject {
			strength = "NO KEY UPDATE"
		}
		var r bool
		if err := tx.QueryRowContext(ctx, `SELECT revoked FROM principal WHERE id = $1 FOR `+strength, p).Scan(&r); err != nil {
			return result{}, err
		}
		actorRevoked = actorRevoked || p == q.principal.ID && r
	}
	if actorRevoked {
		return result{}, refuse(http.StatusForbidden, "identity-revoked", "")
	}
	if err := reread(ctx, tx, q); err != nil {
		return result{}, err
	}
	denied, err := a.deniedHumans()
	if err != nil {
		return result{}, err
	}
	var state string
	if err := tx.QueryRowContext(ctx, `SELECT `+grantStateSQL("$2")+` `+grantFrom+` WHERE g.id = $1`, grant, denied).
		Scan(&state); err != nil {
		return result{}, err
	}
	if state == "revoked" || state == "earlier-epoch" {
		return result{}, refuse(http.StatusConflict, "conflict", "the grant gives nothing and reads "+state).with("grant", grant)
	}
	if _, err := tx.ExecContext(ctx, `SELECT 1 `+grantRules+` ORDER BY r.id FOR UPDATE OF r`, subject, grant); err != nil {
		return result{}, err
	}
	b := &grantRevocationBody{Grant: grant, RevokedBy: q.principal.ID, Role: string(q.role),
		Reason: q.input.(*reasonInput).Reason, Act: q.actID, Epoch: q.epoch}
	// §5 rule 4: the ends' times follow every lock wait. The grant's end comes first, since a rule's
	// end names it.
	write := func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `INSERT INTO role_grant_end (role_grant, revoked_by, role, reason, act, epoch, at)
			VALUES ($1, $2, $3, $4, $5, $6, clock_timestamp()) RETURNING at`,
			b.Grant, b.RevokedBy, b.Role, b.Reason, b.Act, b.Epoch).Scan(&b.At); err != nil {
			return err
		}
		b.At = b.At.UTC()
		_, err := tx.ExecContext(ctx, `INSERT INTO approval_rule_end (rule, cause, role_grant, epoch, at)
			SELECT a.id, 'author-grant-revoked', $2, $3, c.t FROM approval_rule a CROSS JOIN (SELECT clock_timestamp() AS t) c
			WHERE a.id IN (SELECT r.id `+grantRules+`) AND a.expires_at > c.t
				AND NOT EXISTS (SELECT FROM approval_rule_end e WHERE e.rule = a.id)`, subject, b.Grant, b.Epoch)
		return err
	}
	return result{status: http.StatusCreated, body: b, subjects: []string{grant, subject}, atActOrder: write}, nil
}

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
			WHEN EXISTS (SELECT FROM lapsed_epoch l WHERE l.epoch = g.epoch) THEN 'earlier-epoch' ELSE 'active' END`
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
