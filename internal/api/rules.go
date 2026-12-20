package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/id"
)

// Standing approval rules (persistence-api.md §10.3.3): the rule, its routes and its one recorded
// end. matching.go approves a plan under one; reading.go says what its end reaches.

const (
	maxRuleItems   = 256            // the content, and the named machines
	maxRuleSeconds = 30 * 24 * 3600 // a rule's longest life
)

func ruleWriting() effectRoute {
	return effectRoute{action: "approval-rule.write", input: func() input { return &ruleInput{} }, effect: writeRule}
}

func ruleRevocation() effectRoute {
	return effectRoute{action: "approval-rule.revoke", input: func() input { return &reasonInput{} }, effect: revokeRule}
}

// ruleInput is the body of POST /approval-rules. AllWorkers and Machines are the two selectors, of
// which a body holds exactly one.
type ruleInput struct {
	Cluster          string   `json:"cluster"`
	Operation        string   `json:"operation"`
	Content          []string `json:"content"`
	AllWorkers       *bool    `json:"allWorkers"`
	Machines         []string `json:"machines"`
	ExpiresInSeconds *int     `json:"expiresInSeconds"`
	Reason           string   `json:"reason"`
	// Window is the daily window the rule's plans are sent in; null or absent means now.
	Window *ruleWindow `json:"window"`
}

// ruleWindow is a rule's apply window, a daily one (persistence-api.md §10.3.3 "A rule's window"): from
// and until are a time of day, HH:MM, on the wall clock of the IANA time zone TimeZone. An until before
// from crosses midnight. It is the input and the answer alike.
type ruleWindow struct {
	From     string `json:"from"`
	Until    string `json:"until"`
	TimeZone string `json:"timeZone"`
}

var timeOfDay = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// check says what is wrong with a window of a rule of the operation, "" when the request alone shows
// nothing. Whether the time zone exists is the database's to say (writeRule).
func (w *ruleWindow) check(operation string) string {
	switch {
	case operation != "apply-config":
		return "a window applies to apply-config rules only: an adoption sends nothing"
	case w.From == "" || w.Until == "" || w.TimeZone == "":
		return "window needs from, until and timeZone"
	case !timeOfDay.MatchString(w.From) || !timeOfDay.MatchString(w.Until):
		return "window.from and window.until must each be a time of day as HH:MM, from 00:00 to 23:59"
	case w.From == w.Until:
		return "window.from and window.until must differ: a window of no length never opens"
	}
	return ""
}

// check refuses what the body alone shows to be wrong, each 422 validation-failed (§10.3.3).
func (in *ruleInput) check(*API) error {
	invalid := func(detail string) error {
		return refuse(http.StatusUnprocessableEntity, "validation-failed", detail)
	}
	switch {
	case id.MustHave(in.Cluster, id.Cluster) != nil:
		return invalid("cluster must name a cluster")
	case in.Operation != "adopt" && in.Operation != "apply-config":
		return invalid("operation must be adopt or apply-config")
	case !ruleList(in.Content, id.FragmentRevision, id.ProfileRevision):
		return invalid(fmt.Sprintf("content must name 1 to %d fragment and profile revisions, each once", maxRuleItems))
	case (in.AllWorkers == nil) == (in.Machines == nil):
		return invalid("exactly one of allWorkers and machines is required")
	case in.AllWorkers != nil && !*in.AllWorkers:
		return invalid("allWorkers, when given, must be true")
	case in.Machines != nil && !ruleList(in.Machines, id.Machine):
		return invalid(fmt.Sprintf("machines must name 1 to %d machines, each once", maxRuleItems))
	case in.ExpiresInSeconds == nil || *in.ExpiresInSeconds < 1 || *in.ExpiresInSeconds > maxRuleSeconds:
		return invalid(fmt.Sprintf("expiresInSeconds must be 1 to %d", maxRuleSeconds))
	case strings.TrimSpace(in.Reason) == "" || len(in.Reason) > maxReason:
		return invalid(fmt.Sprintf("reason must be 1 to %d bytes and not blank", maxReason))
	}
	if in.Window != nil {
		if detail := in.Window.check(in.Operation); detail != "" {
			return invalid(detail)
		}
	}
	return nil
}

// ruleList reports whether l holds 1 to maxRuleItems identifiers, each once and of one of kinds.
func ruleList(l []string, kinds ...id.Prefix) bool {
	if len(l) == 0 || len(l) > maxRuleItems || len(slices.Compact(slices.Sorted(slices.Values(l)))) != len(l) {
		return false
	}
	return !slices.ContainsFunc(l, func(v string) bool {
		p, err := id.Parse(v)
		return err != nil || !slices.Contains(kinds, p)
	})
}

// ruleBody is a rule as it is written and read. Machines is null for a rule that names every
// worker, and End null for a rule with no recorded end.
type ruleBody struct {
	ID         string       `json:"id"`
	Cluster    string       `json:"cluster"`
	Operation  string       `json:"operation"`
	Content    []string     `json:"content"`
	AllWorkers bool         `json:"allWorkers"`
	Machines   []string     `json:"machines"`
	Window     *ruleWindow  `json:"window"`
	ExpiresAt  time.Time    `json:"expiresAt"`
	Reason     string       `json:"reason"`
	Author     string       `json:"author"`
	Role       string       `json:"role"`
	Epoch      string       `json:"epoch"`
	At         time.Time    `json:"at"`
	Act        string       `json:"act"`
	State      string       `json:"state"`
	End        *ruleEndBody `json:"end"`
}

// ruleEndBody is a rule's recorded end. A lost role names no person, role, reason or act, and so
// does a revoked grant's end, which names the grant: that grant's end holds them. Grant is null for
// every other cause.
type ruleEndBody struct {
	Cause     string    `json:"cause"`
	At        time.Time `json:"at"`
	RevokedBy *string   `json:"revokedBy"`
	Role      *string   `json:"role"`
	Reason    *string   `json:"reason"`
	Act       *string   `json:"act"`
	Grant     *string   `json:"grant"`
}

// ruleRevocationBody answers a revocation.
type ruleRevocationBody struct {
	Rule      string    `json:"rule"`
	RevokedBy string    `json:"revokedBy"`
	Role      string    `json:"role"`
	Reason    string    `json:"reason"`
	Act       string    `json:"act"`
	Epoch     string    `json:"epoch"`
	At        time.Time `json:"at"`
}

// holdPrincipal locks the acting human's principal FOR SHARE and refuses a revoked one (§5 rule 2).
func holdPrincipal(ctx context.Context, tx *sql.Tx, principal string) error {
	var revoked bool
	if err := tx.QueryRowContext(ctx, `SELECT revoked FROM principal WHERE id = $1 FOR SHARE`, principal).Scan(&revoked); err != nil {
		return err
	}
	if revoked {
		return refuse(http.StatusForbidden, "identity-revoked", "")
	}
	return nil
}

// holdActor is holdPrincipal for a route's actor: it locks the principal and reads its grants again
// (reread).
func holdActor(ctx context.Context, tx *sql.Tx, q *request) error {
	if err := holdPrincipal(ctx, tx, q.principal.ID); err != nil {
		return err
	}
	return reread(ctx, tx, q)
}

// reread reads a human actor's stored grants by a statement of its own and judges the route's role
// on them and the token's mapped roles; the caller's own identity needs no role (§10.3). It takes no
// lock. After a transaction locked the actor's principal, a revocation, which locks that row FOR NO
// KEY UPDATE, either committed before this statement, which sees it, or waits for the transaction
// (§10.6 "One lock covers a principal's grants"). A service's roles are its token row's, which no
// grant changes.
func reread(ctx context.Context, db querier, q *request) error {
	if q.principal.Kind != auth.Human {
		return nil
	}
	var stored, onClusters string
	if err := db.QueryRowContext(ctx, `SELECT `+auth.StoredRolesSQL+`, `+auth.StoredClusterRolesSQL+` FROM installation_state i`,
		q.principal.ID).Scan(&stored, &onClusters); err != nil {
		return err
	}
	q.principal.Roles = auth.WithStored(q.mapped, stored)
	q.principal.ClusterRoles = auth.MergeClusterRoles(q.mappedOn, auth.ClusterRoles(onClusters))
	if q.route.pattern == identityPattern {
		return nil
	}
	// The route's role is judged where the request first judged it: on its cluster, on any cluster
	// (a shared resource, the server, the principals), or installation-wide.
	if ref := judge(q, q.cluster, q.anywhere); ref != nil {
		return ref
	}
	return nil
}

// follow rereads q's stored grants where the statement that just set q.epoch moved it from was, the
// epoch they were read in: a grant gives its role only in its own epoch (§10.6 "Recovery mode and
// restore"), and an entry can commit between the two reads. The caller holds the installation state
// where it holds a transaction.
func follow(ctx context.Context, db querier, q *request, was string) error {
	if q.epoch == was {
		return nil
	}
	return reread(ctx, db, q)
}

// writeRule records a rule: the author's principal FOR SHARE, so that the lost role, which locks
// it FOR NO KEY UPDATE, either waits for this rule and ends it or precedes it (§10.3.3 "Locks and
// checks"). The cluster, its revisions and its machines are read without a row lock: a revision is
// immutable, a machine's cluster is fixed, and a deletion (§3.6) takes the installation state FOR
// UPDATE, so none goes while this request holds it.
func writeRule(ctx context.Context, _ *API, tx *sql.Tx, q *request) (result, error) {
	in := q.input.(*ruleInput)
	if err := clusterExists(ctx, tx, in.Cluster); err != nil {
		return result{}, err
	}
	if err := holdActor(ctx, tx, q); err != nil {
		return result{}, err
	}
	content := strings.Join(in.Content, ",") // identifiers, which hold no comma
	var machines sql.NullString
	if in.Machines != nil {
		machines = sql.NullString{String: strings.Join(in.Machines, ","), Valid: true}
	}
	for _, c := range []struct {
		list   sql.NullString
		detail string
		absent string
	}{
		{sql.NullString{String: content, Valid: true}, "content names a revision that is not of the cluster or the library: ",
			`SELECT FROM fragment_revision r WHERE r.id = x AND r.owner IN ($2, 'library')
				UNION ALL SELECT FROM profile_revision r WHERE r.id = x AND r.owner IN ($2, 'library')`},
		{machines, "machines names a machine that is not of the cluster: ", `SELECT FROM machine m WHERE m.id = x AND m.cluster = $2`},
	} {
		var foreign string
		err := tx.QueryRowContext(ctx, `SELECT x FROM unnest(string_to_array($1::text, ',')) x WHERE NOT EXISTS (`+c.absent+`) LIMIT 1`,
			c.list, in.Cluster).Scan(&foreign)
		switch {
		case err == nil:
			return result{}, refuse(http.StatusUnprocessableEntity, "validation-failed", c.detail+foreign)
		case !errors.Is(err, sql.ErrNoRows):
			return result{}, err
		}
	}
	// The database that judges the window is the one that names its zones, and only by their name in its
	// list: an abbreviation, an offset or another case would be read differently or not at all.
	var from, until, zone sql.NullString
	if w := in.Window; w != nil {
		var known bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM pg_timezone_names WHERE name = $1)`, w.TimeZone).Scan(&known); err != nil {
			return result{}, err
		}
		if !known {
			return result{}, refuse(http.StatusUnprocessableEntity, "validation-failed",
				"window.timeZone is not a time zone name the server knows: use an IANA name such as Europe/Brussels")
		}
		from, until, zone = sql.NullString{String: w.From, Valid: true}, sql.NullString{String: w.Until, Valid: true},
			sql.NullString{String: w.TimeZone, Valid: true}
	}
	b := &ruleBody{ID: id.New(id.ApprovalRule), Cluster: in.Cluster, Operation: in.Operation, Content: in.Content,
		AllWorkers: in.Machines == nil, Machines: in.Machines, Window: in.Window, Reason: in.Reason, Author: q.principal.ID,
		Role: string(q.role), Epoch: q.epoch, Act: q.actID, State: "active"}
	// PA §5 rule 4: the writing time, and so the expiry, follow every lock wait, the act-order
	// lock's included. The rows referenced are held or are rows nothing locks FOR UPDATE.
	write := func(ctx context.Context, tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `INSERT INTO approval_rule (id, cluster, operation, content, all_workers, machines,
				expires_at, reason, author, role, epoch, act, at, window_from, window_until, window_zone)
			SELECT $1, $2, $3, string_to_array($4, ','), $5, string_to_array($6::text, ','), c.t + make_interval(secs => $7),
				$8, $9, $10, $11, $12, c.t, $13::time, $14::time, $15 FROM (SELECT clock_timestamp() AS t) c
			RETURNING at, expires_at`,
			b.ID, b.Cluster, b.Operation, content, b.AllWorkers, machines, *in.ExpiresInSeconds, b.Reason, b.Author, b.Role,
			b.Epoch, b.Act, from, until, zone).Scan(&b.At, &b.ExpiresAt)
		b.At, b.ExpiresAt = b.At.UTC(), b.ExpiresAt.UTC()
		return err
	}
	return result{status: http.StatusCreated, location: prefix + "/approval-rules/" + b.ID, body: b, subjects: []string{b.ID},
		atActOrder: write}, nil
}

// revokeRule records a rule's revocation, for an active, expired or earlier-epoch rule alike: the
// revoking human's principal FOR SHARE, then the rule FOR UPDATE. Its end is read by a statement
// of its own, so that one committed during the wait for the rule is seen.
func revokeRule(ctx context.Context, _ *API, tx *sql.Tx, q *request) (result, error) {
	rule := q.r.PathValue("id")
	missing := refuse(http.StatusNotFound, "not-found", "no such approval rule")
	if id.MustHave(rule, id.ApprovalRule) != nil {
		return result{}, missing
	}
	if err := holdActor(ctx, tx, q); err != nil {
		return result{}, err
	}
	var held int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM approval_rule WHERE id = $1 FOR UPDATE`, rule).Scan(&held)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return result{}, missing
	case err != nil:
		return result{}, err
	}
	var ended bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM approval_rule_end WHERE rule = $1)`, rule).Scan(&ended); err != nil {
		return result{}, err
	}
	if ended {
		return result{}, refuse(http.StatusConflict, "conflict", "the approval rule has already ended; an end is permanent")
	}
	b := &ruleRevocationBody{Rule: rule, RevokedBy: q.principal.ID, Role: string(q.role),
		Reason: q.input.(*reasonInput).Reason, Act: q.actID, Epoch: q.epoch}
	write := func(ctx context.Context, tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, `INSERT INTO approval_rule_end (rule, cause, revoked_by, role, reason, act, epoch, at)
			VALUES ($1, 'revocation', $2, $3, $4, $5, $6, clock_timestamp()) RETURNING at`,
			b.Rule, b.RevokedBy, b.Role, b.Reason, b.Act, b.Epoch).Scan(&b.At)
		b.At = b.At.UTC()
		return err
	}
	return result{status: http.StatusCreated, body: b, subjects: []string{rule}, atActOrder: write}, nil
}

// ruleStates are the states a rule reads as, the values of the list's state filter.
var ruleStates = []string{"revoked", "earlier-epoch", "expired", "active"}

// ruleStateSQL is the state of rule r, its author's principal p and its end e, the first that holds
// (§10.3.3), where the SQL term denied is the listed humans as a JSON array. The clock is read when
// the rule is.
func ruleStateSQL(denied string) string {
	return `CASE WHEN e.rule IS NOT NULL OR p.revoked OR ` + listedSQL("p", denied) + ` THEN 'revoked'
			WHEN r.epoch <> (SELECT epoch FROM installation_state) THEN 'earlier-epoch'
			WHEN r.expires_at <= c.t THEN 'expired' ELSE 'active' END`
}

// ruleFrom defines the aliases ruleStateSQL uses beside the clock reading c.
const ruleFrom = `FROM approval_rule r JOIN principal p ON p.id = r.author LEFT JOIN approval_rule_end e ON e.rule = r.id`

func selectRule(denied string) string {
	return `SELECT r.id, r.cluster, r.operation, array_to_string(r.content, ','), r.all_workers, array_to_string(r.machines, ','),
			r.expires_at, r.reason, r.author, r.role, r.epoch, r.at, r.act, ` + ruleStateSQL(denied) + `,
			e.cause, e.at, e.revoked_by, e.role, e.reason, e.act, e.role_grant,
			to_char(r.window_from, 'HH24:MI'), to_char(r.window_until, 'HH24:MI'), r.window_zone
		` + ruleFrom + ` CROSS JOIN (SELECT clock_timestamp() AS t) c`
}

func scanRule(r interface{ Scan(...any) error }) (*ruleBody, error) {
	b := &ruleBody{}
	var content string
	var machines, cause, from, until, zone sql.NullString
	var ended sql.NullTime
	var end ruleEndBody
	if err := r.Scan(&b.ID, &b.Cluster, &b.Operation, &content, &b.AllWorkers, &machines, &b.ExpiresAt, &b.Reason, &b.Author,
		&b.Role, &b.Epoch, &b.At, &b.Act, &b.State, &cause, &ended, &end.RevokedBy, &end.Role, &end.Reason, &end.Act,
		&end.Grant, &from, &until, &zone); err != nil {
		return nil, err
	}
	if zone.Valid {
		b.Window = &ruleWindow{From: from.String, Until: until.String, TimeZone: zone.String}
	}
	b.At, b.ExpiresAt, b.Content = b.At.UTC(), b.ExpiresAt.UTC(), strings.Split(content, ",")
	if machines.Valid {
		b.Machines = strings.Split(machines.String, ",")
	}
	if cause.Valid {
		end.Cause, end.At = cause.String, ended.Time.UTC()
		b.End = &end
	}
	return b, nil
}

// deniedHumans is deniedSubjects' humans as the JSON array ruleStateSQL takes.
func (a *API) deniedHumans() (string, error) {
	type human struct {
		Iss string `json:"iss"`
		Sub string `json:"sub"`
	}
	list := []human{} // an array when empty too: the query reads one
	for _, h := range a.denied.Humans() {
		list = append(list, human{h[0], h[1]})
	}
	b, err := json.Marshal(list)
	return string(b), err
}

// listRules takes the filters cluster and state (§10.3.3).
func listRules(a *API, w http.ResponseWriter, q *request) {
	readIn(a, w, q, func(ctx context.Context, tx *sql.Tx) (string, any, error) {
		limit, after, ref := page(q, id.ApprovalRule)
		if ref != nil {
			return "", nil, ref
		}
		v := q.r.URL.Query()
		cluster, state := v.Get("cluster"), v.Get("state")
		if (state != "" && !slices.Contains(ruleStates, state)) || (cluster != "" && id.MustHave(cluster, id.Cluster) != nil) {
			return "", nil, refuse(http.StatusBadRequest, "invalid-request", "cluster and state each name a value of their kind")
		}
		denied, err := a.deniedHumans()
		if err != nil {
			return "", nil, err
		}
		out, err := pageRows(ctx, tx, q, limit, after, selectRule("$3")+` WHERE r.id > $1 AND ($4 = '' OR r.cluster = $4)
				AND ($5 = '' OR `+ruleStateSQL("$3")+` = $5) AND `+readable{}.term("r.cluster", 6)+` ORDER BY r.id LIMIT $2`,
			func(r *sql.Rows) (*ruleBody, string, error) {
				b, err := scanRule(r)
				if err != nil {
					return nil, "", err
				}
				return b, b.ID, nil
			}, append([]any{denied, cluster, state}, readableBy(q).args()...)...)
		return "", out, err
	})
}

func getRule(a *API, w http.ResponseWriter, q *request) {
	item(id.ApprovalRule, func(ctx context.Context, tx *sql.Tx, v string) (string, any, error) {
		denied, err := a.deniedHumans()
		if err != nil {
			return "", nil, err
		}
		b, err := scanRule(tx.QueryRowContext(ctx, selectRule("$2")+` WHERE r.id = $1`, v, denied))
		return "", b, err
	})(a, w, q)
}

// activeRules selects the rules of author $1 that are active and could take an end: of the current
// epoch, unexpired, with none recorded.
const activeRules = `SELECT FROM approval_rule r WHERE r.author = $1 AND r.epoch = (SELECT epoch FROM installation_state)
	AND r.expires_at > clock_timestamp() AND NOT EXISTS (SELECT FROM approval_rule_end e WHERE e.rule = r.id)`

// lostRole ends the active rules of a human whose effective roles, those of its token and of its
// stored grants (§10.6), lack warden (§10.3.3 "A lost role"), before the request is routed or
// role-checked, so that a read and a refused request count too. It first looks without a lock: with
// no active rule committed there is nothing to end, and the request takes no lock. A rule that
// commits after that look stands until the author's next such request. A failure refuses the
// request: the server has seen the loss and could not record it. Before a recovery start's entry
// nothing is recorded (§12.2).
func (a *API) lostRole(ctx context.Context, q *request) *refusal {
	p := q.principal
	if p.Kind != auth.Human || p.ID == "" || slices.Contains(p.Roles, auth.Warden) || a.d.preEntry.Load() {
		return nil
	}
	// A grant of clusters keeps the rules of the clusters it covers (§10.3.3 "A lost role": judged for
	// the rule's own cluster); the rules of any other cluster end.
	var kept []string
	for cluster, roles := range p.ClusterRoles {
		if slices.Contains(roles, auth.Warden) {
			kept = append(kept, cluster)
		}
	}
	keptList := strings.Join(kept, ",")
	var active bool
	err := a.db.QueryRowContext(ctx, `SELECT EXISTS (`+activeRules+` AND r.cluster <> ALL(string_to_array($2, ',')))`, p.ID, keptList).Scan(&active)
	if err == nil && active {
		err = a.inTx(ctx, func(tx *sql.Tx) error { return a.endLostRole(ctx, tx, p.ID, keptList) })
	}
	if err != nil {
		a.o.logf("%s: the lost warden role of %s: %v", q.id, p.ID, err)
		return refuse(http.StatusServiceUnavailable, "dependency-unavailable",
			"the database could not end the approval rules of an author who no longer holds warden; nothing of the request was done")
	}
	return nil
}

// endLostRole records those ends in a transaction of its own: the installation state FOR SHARE, so
// the epoch stands; the author's principal FOR NO KEY UPDATE, which waits for a rule being written
// under it but not for the key lock an act's reference takes after the act-order lock, so that a
// revocation waiting for that lock cannot close a cycle (§5 rule 5); then the author's rules FOR
// UPDATE, which waits for a revocation. The ends are inserted by a
// statement of their own, which sees what committed during those waits and reads the clock after
// them. No act is written and no person named.
func (a *API) endLostRole(ctx context.Context, tx *sql.Tx, author, kept string) error {
	var epoch string
	if err := tx.QueryRowContext(ctx, `SELECT epoch FROM installation_state FOR SHARE`).Scan(&epoch); err != nil {
		return err
	}
	if a.o.beforeLostRole != nil {
		if err := a.o.beforeLostRole(); err != nil {
			return err
		}
	}
	var revoked bool
	if err := tx.QueryRowContext(ctx, `SELECT revoked FROM principal WHERE id = $1 FOR NO KEY UPDATE`, author).Scan(&revoked); err != nil {
		return err
	}
	if revoked { // its rules read revoked already
		return nil
	}
	if _, err := tx.ExecContext(ctx, `SELECT 1 FROM approval_rule WHERE author = $1 AND epoch = $2 ORDER BY id FOR UPDATE`,
		author, epoch); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO approval_rule_end (rule, cause, epoch, at)
		SELECT r.id, 'author-role-lost', r.epoch, c.t FROM approval_rule r CROSS JOIN (SELECT clock_timestamp() AS t) c
		WHERE r.author = $1 AND r.epoch = $2 AND r.expires_at > c.t AND r.cluster <> ALL(string_to_array($3, ','))
			AND NOT EXISTS (SELECT FROM approval_rule_end e WHERE e.rule = r.id)`, author, epoch, kept)
	return err
}
