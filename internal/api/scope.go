package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/id"
)

// Cluster checks (persistence-api.md §10.6 "Checking a scoped role"). A route above viewer names where
// it finds the cluster its role is checked on; the check admits a person who holds the route's role
// installation-wide or on that cluster, and refuses any other 403 forbidden.

// clusterSource is where a route reads its cluster. The zero value is none: the route needs its role
// installation-wide, as every route did before roles had scopes.
type clusterSource int

const (
	installationWide clusterSource = iota
	fromCluster                    // the path's cluster
	fromMachine                    // the path's machine
	fromImportBase                 // the path's import base revision, through its machine
	fromDraft                      // the path's draft
	fromIngestion                  // the path's ingestion: the cluster its staging claim records
	fromPlan                       // the path's plan
	fromApproval                   // the path's approval, through its plan
	fromRule                       // the path's approval rule
	fromBodyCluster                // the body's cluster
	fromBodyMachine                // the body's machine

	// The sources of reads (§10.6 "Reads and lists").
	fromRelease            // the path's release
	fromOperation          // the path's operation: its draft's cluster for a publish or an ingest, its own for a plan's
	fromAssignment         // the path's assignment head
	fromAssignmentRevision // the path's assignment revision
	fromFragment           // the path's fragment head: none for a shared one
	fromFragmentRevision   // the path's fragment revision: none for a shared one
	fromProfile            // the path's profile head: none for a shared one
	fromProfileRevision    // the path's profile revision: none for a shared one
	onAnyCluster           // no cluster: a role on any cluster reads it (§10.6 "Reads for a role on any cluster")
	fromRows               // a list: a role on any cluster admits it, and the list holds the rows of the clusters its reader may read
)

// fromBody reports whether the source is in the request body, which is read before the check.
func (s clusterSource) fromBody() bool { return s == fromBodyCluster || s == fromBodyMachine }

// scopedTo gives rt its cluster source.
func scopedTo(s clusterSource, rt *route) *route { rt.cluster = s; return rt }

// bodyTarget is the input of a route whose cluster is in its body: the cluster it names, or the
// machine it names, the other empty.
type bodyTarget interface {
	target() (cluster, machine string)
}

func (in *draftInput) target() (string, string)     { return in.Cluster, "" }
func (in *machineInput) target() (string, string)   { return in.Cluster, "" }
func (in *ruleInput) target() (string, string)      { return in.Cluster, "" }
func (in *planInput) target() (string, string)      { return "", in.Machine }
func (in *ingestionInput) target() (string, string) { return "", in.Machine }

// libraryWrite is the input of a fragment or profile entry that may be a library entry (§3.1.1).
type libraryWrite interface{ writesLibrary() bool }

func (in *fragmentInput) writesLibrary() bool { return in.Scope == scopeLibrary }
func (in *profileInput) writesLibrary() bool  { return in.Scope == scopeLibrary }

// clusterOf reads the cluster q's route names, "" where there is none to find: a resource that does
// not exist, an identifier of another kind, or a body that names none. Such a request keeps the
// route's role installation-wide, so it is refused as another cluster's resource is (§10.6).
// shared is true for a resource that has no cluster because it is the library's: a role on any
// cluster reads it (§10.6 "Reads for a role on any cluster"), which is not the same answer as a
// resource that does not exist.
func (a *API) clusterOf(ctx context.Context, q *request) (string, bool, error) {
	src := q.route.cluster
	var arg string
	switch src {
	case fromBodyCluster, fromBodyMachine:
		t, ok := q.input.(bodyTarget)
		if !ok {
			return "", false, nil
		}
		bodyCluster, bodyMachine := t.target()
		arg = bodyCluster
		if src == fromBodyMachine {
			arg = bodyMachine
		}
	default:
		arg = q.r.PathValue("id")
	}
	// A value that is no identifier of its kind reaches no query (§9.4): it names no resource.
	by := sourceQueries[src]
	if by.query == "" || id.MustHave(arg, by.kind) != nil {
		return "", false, nil
	}
	var found sql.NullString
	switch err := a.db.QueryRowContext(ctx, by.query, arg).Scan(&found); {
	case errors.Is(err, sql.ErrNoRows):
		return "", false, nil
	case err != nil:
		return "", false, err
	}
	if !found.Valid {
		if !sharedSources[src] {
			return "", false, errors.New("the cluster of the resource is NULL, which only a library source may be")
		}
		return "", true, nil
	}
	return found.String, false, nil
}

// sharedSources are the sources whose resource may belong to no cluster, because it is the
// library's: a NULL cluster of any other source is a defect that is refused, never admitted.
var sharedSources = map[clusterSource]bool{fromFragment: true, fromFragmentRevision: true, fromProfile: true, fromProfileRevision: true}

// sourceQueries is, for each source, the kind of identifier it takes and the statement that reads
// the cluster of the resource it names.
var sourceQueries = map[clusterSource]struct {
	kind  id.Prefix
	query string
}{
	fromCluster:     {id.Cluster, `SELECT id FROM cluster WHERE id = $1`},
	fromBodyCluster: {id.Cluster, `SELECT id FROM cluster WHERE id = $1`},
	fromMachine:     {id.Machine, `SELECT cluster FROM machine WHERE id = $1`},
	fromBodyMachine: {id.Machine, `SELECT cluster FROM machine WHERE id = $1`},
	fromImportBase: {id.ImportBase, `SELECT m.cluster FROM import_base_revision i JOIN machine m ON m.id = i.machine
		WHERE i.id = $1`},
	fromDraft:     {id.Draft, `SELECT cluster FROM draft WHERE id = $1`},
	fromIngestion: {id.Ingestion, `SELECT cluster FROM staging_claim WHERE id = $1`},
	fromPlan:      {id.Plan, `SELECT cluster FROM plan WHERE id = $1`},
	fromApproval:  {id.Approval, `SELECT p.cluster FROM approval a JOIN plan p ON p.id = a.plan WHERE a.id = $1`},
	fromRule:      {id.ApprovalRule, `SELECT cluster FROM approval_rule WHERE id = $1`},

	// A read's sources. A fragment or a profile of the library, and its revisions, have a NULL
	// cluster: shared (clusterOf).
	fromRelease: {id.Release, `SELECT cluster FROM release WHERE id = $1`},
	// A publish or an ingest operation binds a draft and has no cluster of its own; a plan's has one.
	fromOperation: {id.Operation, `SELECT coalesce(o.cluster, d.cluster) FROM operation o LEFT JOIN draft d ON d.id = o.draft
		WHERE o.id = $1`},
	fromAssignment:         {id.Assignment, `SELECT cluster FROM assignment WHERE id = $1`},
	fromAssignmentRevision: {id.AssignmentRevision, `SELECT cluster FROM assignment_revision WHERE id = $1`},
	fromFragment:           {id.Fragment, `SELECT cluster FROM fragment WHERE id = $1`},
	fromFragmentRevision:   {id.FragmentRevision, `SELECT cluster FROM fragment_revision WHERE id = $1`},
	fromProfile:            {id.Profile, `SELECT cluster FROM profile WHERE id = $1`},
	fromProfileRevision:    {id.ProfileRevision, `SELECT cluster FROM profile_revision WHERE id = $1`},
}

// clusterCheck judges the route's role on the cluster q's request touches and records it in
// q.cluster and, with the role that admits, q.role. It runs before the idempotency lookup (§7.2), so
// a person who lost the role is refused where the request is a replay; and before a human's
// principal row is first written (§10), so a refused one writes nothing. A route with no cluster
// source keeps authorize's installation-wide judgement. A route that reads no cluster but admits a
// role on any (onAnyCluster), and a shared resource, which belongs to none, keep authorize's
// judgement too, which has admitted a role on any cluster.
func (a *API) clusterCheck(ctx context.Context, q *request) *refusal {
	if q.route.cluster == installationWide || (q.route.cluster.fromBody() && q.input == nil) {
		return nil
	}
	if q.route.cluster == onAnyCluster || q.route.cluster == fromRows {
		q.anywhere = true
		return nil
	}
	cluster, shared, err := a.clusterOf(ctx, q)
	if err != nil {
		a.o.logf("%s: the cluster of %s: %v", q.id, q.r.URL.EscapedPath(), err)
		return refuse(http.StatusServiceUnavailable, "dependency-unavailable", "the database could not be read; nothing was committed")
	}
	if shared {
		q.anywhere = true
		return nil
	}
	q.cluster = cluster
	return judge(q, cluster, false)
}

// readable is the clusters a reader may read (§10.6 "Reads and lists"): every cluster for a principal
// that holds a role installation-wide, since such a role holds on each cluster, and else those it has
// a grant of clusters on, each of which includes viewer. A list filters its rows by it inside its
// query, so each page fills from the rows the reader may read.
type readable struct {
	all      bool
	clusters []string
}

// readableBy is the clusters q's principal may read, as its roles stand now.
func readableBy(q *request) readable {
	if len(q.principal.Roles) > 0 {
		return readable{all: true}
	}
	r := readable{}
	for cluster, roles := range q.principal.ClusterRoles {
		if len(roles) > 0 {
			r.clusters = append(r.clusters, cluster)
		}
	}
	slices.Sort(r.clusters)
	return r
}

// reads reports whether the reader may read the resources of cluster.
func (r readable) reads(cluster string) bool { return r.all || slices.Contains(r.clusters, cluster) }

// term is the SQL that keeps the rows whose column col names a readable cluster: it takes the
// parameters $n and $n+1, which args supplies in that order.
func (r readable) term(col string, n int) string {
	return fmt.Sprintf(`($%d OR %s = ANY (string_to_array($%d, ',')))`, n, col, n+1)
}

// args are the parameters of term: whether every cluster is readable, and else the readable ones,
// comma-separated (an identifier holds no comma).
func (r readable) args() []any { return []any{r.all, strings.Join(r.clusters, ",")} }

// bodyScopeCheck is the checks of a mutating route that need its decoded body: the cluster the body
// names, and the library rule.
func (a *API) bodyScopeCheck(ctx context.Context, q *request) *refusal {
	if q.route.cluster.fromBody() {
		if ref := a.clusterCheck(ctx, q); ref != nil {
			return ref
		}
	}
	return a.libraryCheck(ctx, q)
}

// libraryCheck is §10.6's library rule on a draft route, after the body is read: a fragment or
// profile entry that is a library entry, a write or a removal, needs `author` installation-wide,
// since it moves what every cluster may adopt; the publication of a draft that holds one needs
// `publisher` installation-wide. The draft's cluster checked the rest (clusterCheck).
func (a *API) libraryCheck(ctx context.Context, q *request) *refusal {
	switch {
	case q.route.libraryWrite && writesLibrary(q):
		return installationRole(q, auth.Author)
	case q.route.libraryPublish:
		ref, err := libraryPublication(ctx, a.db, q, q.r.PathValue("id"))
		if err != nil {
			a.o.logf("%s: the library entries of %s: %v", q.id, q.r.PathValue("id"), err)
			return refuse(http.StatusServiceUnavailable, "dependency-unavailable", "the database could not be read; nothing was committed")
		}
		return ref
	}
	return nil
}

// libraryPublication refuses q's publication of draft where the draft holds a library entry and the
// caller lacks publisher installation-wide. The publication's transaction asks again once it holds
// the draft, since an entry can be written between the first read and that lock.
func libraryPublication(ctx context.Context, db querier, q *request, draft string) (*refusal, error) {
	var held bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM draft_source_entry WHERE draft = $1 AND scope = 'library' AND NOT adoption)`,
		draft).Scan(&held); err != nil || !held {
		return nil, err
	}
	return installationRole(q, auth.Publisher), nil
}

// installationRole refuses a caller that does not hold need installation-wide. Effective roles hold
// every role below the highest one granted, so holding need is holding it.
func installationRole(q *request, need auth.Role) *refusal {
	if slices.Contains(q.principal.Roles, need) {
		return nil
	}
	return refuse(http.StatusForbidden, "forbidden", "no role of this credential qualifies").with("roles", atLeast(need))
}

// writesLibrary reports whether q's fragment or profile entry is a library entry: the body's scope
// of a write, the query's of a removal.
func writesLibrary(q *request) bool {
	if w, ok := q.input.(libraryWrite); ok && w.writesLibrary() {
		return true
	}
	return q.r.Method == http.MethodDelete && q.r.URL.Query().Get(scopeQuery) == scopeLibrary
}
