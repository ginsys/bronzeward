package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/id"
)

// Cluster checks on reads (persistence-api.md §10.6 "Reads and lists", "Reads for a role on any
// cluster"). A person whose only role is on cluster A reads A's resources and is refused B's. The
// person is h-viewer minted without the group that maps to viewer, so no role is installation-wide
// and every admission below is the grant's. The tables are transcribed from §10.6's table of where
// each operation finds its cluster and are never derived from routes().

// scopedReadOps are the item reads that find their cluster in the resource their path names. Each
// kind names the resource of s.ids.
var scopedReadOps = []scopedOp{
	{"GET /clusters/{id}", "cluster"}, {"GET /clusters/{id}/document-kinds", "cluster"},
	{"GET /machines/{id}", "machine"}, {"GET /machines/{id}/position", "machine"},
	{"GET /machines/{id}/observations", "machine"}, {"GET /machines/{id}/timeline", "machine"},
	{"GET /drafts/{id}", "draft"}, {"GET /drafts/{id}/impact", "openDraft"}, {"GET /ingestions/{id}", "ingestion"},
	{"GET /releases/{id}", "release"}, {"GET /releases/{id}/machines/{m}/review", "release"},
	{"GET /plans/{id}", "plan"}, {"GET /approvals/{id}", "approval"}, {"GET /approval-rules/{id}", "rule"},
	{"GET /operations/{id}", "publishOperation"}, {"GET /operations/{id}/events", "publishOperation"},
	{"GET /operations/{id}", "planOperation"}, {"GET /operations/{id}/events", "planOperation"},
	{"GET /assignments/{id}", "assignment"}, {"GET /assignments/{id}/revisions", "assignment"},
	{"GET /assignment-revisions/{id}", "assignmentRevision"},
	{"GET /fragments/{id}", "fragment"}, {"GET /fragments/{id}/revisions", "fragment"},
	{"GET /fragment-revisions/{id}", "fragmentRevision"},
	{"GET /profiles/{id}", "profile"}, {"GET /profiles/{id}/revisions", "profile"},
	{"GET /profile-revisions/{id}", "profileRevision"},
}

// sharedReadOps are the library's reads: a shared fragment or profile belongs to no cluster, so a
// role on any cluster reads it.
var sharedReadOps = []scopedOp{
	{"GET /fragments/{id}", "sharedFragment"}, {"GET /fragments/{id}/revisions", "sharedFragment"},
	{"GET /fragment-revisions/{id}", "sharedFragmentRevision"},
	{"GET /profiles/{id}", "sharedProfile"}, {"GET /profiles/{id}/revisions", "sharedProfile"},
	{"GET /profile-revisions/{id}", "sharedProfileRevision"},
	{"GET /fragments/{id}/adoptions", "sharedFragment"}, {"GET /profiles/{id}/adoptions", "sharedProfile"},
}

// rowReads are the lists of rows of several clusters: a role on any cluster admits them, and each
// holds the rows of the clusters its reader may read (scoped_lists_test.go).
var rowReads = []string{"GET /clusters", "GET /machines", "GET /drafts", "GET /ingestions", "GET /releases", "GET /plans",
	"GET /operations", "GET /approval-rules", "GET /assignments", "GET /fragments", "GET /profiles"}

var (
	// anyClusterReads need a role on some cluster and nothing of its own: the owner's decision of
	// 30 November 2026.
	anyClusterReads = []string{"GET /server", "GET /principals"}

	// installationReads need viewer installation-wide (§10.6 "Reads and lists").
	installationReads = []string{"GET /acts", "GET /recovery", "GET /dependencies", "GET /dependencies/{id}",
		"GET /dependencies/{id}/releases", "GET /dependencies/{id}/alerts", "GET /dependency-alerts", "GET /grants", "GET /grants/{id}",
		"GET /cluster-deletions", "GET /cluster-deletions/{id}"}
)

// readKinds are the identifier prefixes of the kinds a missing resource is made of.
var readKinds = map[string]id.Prefix{"cluster": id.Cluster, "machine": id.Machine, "draft": id.Draft, "ingestion": id.Ingestion,
	"release": id.Release, "plan": id.Plan, "approval": id.Approval, "rule": id.ApprovalRule, "publishOperation": id.Operation,
	"planOperation": id.Operation, "openDraft": id.Draft, "assignment": id.Assignment, "assignmentRevision": id.AssignmentRevision,
	"fragment": id.Fragment, "fragmentRevision": id.FragmentRevision, "profile": id.Profile, "profileRevision": id.ProfileRevision}

// newScopedReadEnv is the scoped environment with the resources the reads need: a release's publish
// operation, a committed plan's operation, an assignment and its revision, a fragment and a profile
// of cluster A with their revisions, and a shared fragment and profile with theirs.
func newScopedReadEnv(t *testing.T) *scopedEnv {
	t.Helper()
	s := newScopedEnv(t)
	s.commitAs(t, s.ids["plan"])
	var planOp, profileRev string
	if err := s.db.QueryRow(`SELECT operation FROM plan_state WHERE plan = $1`, s.ids["plan"]).Scan(&planOp); err != nil {
		t.Fatal(err)
	}
	frv := s.fragmentRevision(s.cluster, "reads", "override")
	prf := s.profileHead("reads", 1)
	if err := s.db.QueryRow(`SELECT head_revision_id FROM profile WHERE id = $1`, prf).Scan(&profileRev); err != nil {
		t.Fatal(err)
	}
	sfrv, sprv, sfrg, sprf := id.New(id.FragmentRevision), id.New(id.ProfileRevision), id.New(id.Fragment), id.New(id.Profile)
	mustExec(t, s.db, `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at)
		VALUES ($1, NULL, 'shared-reads', 'override', 'machine: {}', $2, '[]', now())`, sfrv, s.seed)
	mustExec(t, s.db, `INSERT INTO fragment (id, cluster, scope, name, layer, head_revision_id, head_revision, etag_token, created_at)
		VALUES ($1, NULL, 'library', 'shared-reads', 'override', $2, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, sfrg, sfrv)
	mustExec(t, s.db, `INSERT INTO profile_revision (id, cluster, name, author, created_at) VALUES ($1, NULL, 'shared-reads', $2, now())`,
		sprv, s.seed)
	mustExec(t, s.db, `INSERT INTO profile (id, cluster, scope, name, head_revision_id, head_revision, etag_token, created_at)
		VALUES ($1, NULL, 'library', 'shared-reads', $2, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, sprf, sprv)
	asg := s.heads[s.machine]
	for k, v := range map[string]string{"release": s.target.rel, "publishOperation": s.target.op, "planOperation": planOp,
		"assignment": asg[0], "assignmentRevision": asg[1], "fragment": s.fragmentHead("reads", "override", frv, 1),
		"fragmentRevision": frv, "profile": prf, "profileRevision": profileRev,
		"sharedFragment": sfrg, "sharedFragmentRevision": sfrv, "sharedProfile": sprf, "sharedProfileRevision": sprv,
		"openDraft": s.secondDraft("k-open-draft-0123456789")} {
		s.ids[k] = v
	}
	return s
}

// roleless is h-viewer's token without the group that maps to viewer: the credential holds no role
// but what a grant gives.
func (s *scopedEnv) roleless() string {
	s.t.Helper()
	tok, err := s.iss.MintWithoutGroup("h-viewer", "bw-viewers", time.Now())
	if err != nil {
		s.t.Fatal(err)
	}
	return tok
}

// readRequest is op as a GET on the resource res, with the machine the release review names.
func (s *scopedEnv) readRequest(op, res, token string) call {
	method, pattern, _ := strings.Cut(op, " ")
	p := strings.NewReplacer("{id}", res, "{m}", s.machine).Replace(pattern)
	return call{method: method, path: prefix + p, token: token}
}

// onRawRows reports whether path is a read that answers 500 on this environment's hand-written rows
// (a claim with no ingest operation, a plan committed with no timeline entry), whoever calls it:
// what these check here is the role, so an admitted call is any answer but the role refusal.
func onRawRows(path string) bool {
	return strings.HasSuffix(path, "/position") || strings.Contains(path, "/ingestions/")
}

// wantRead checks one read: admitted is 200, any other is the role refusal, and a refusal is never
// anything but 403 forbidden naming roles.
func (s *scopedEnv) wantRead(t *testing.T, what string, c call, admitted bool) {
	t.Helper()
	rec := s.do(s.api, c)
	raw := rec.Code == http.StatusInternalServerError && onRawRows(c.path)
	if refused := roleRefusal(t, rec) != nil; refused == admitted || (admitted && rec.Code != http.StatusOK && !raw) {
		t.Errorf("%s: %s %s answered %d %s; admitted should be %v", what, c.method, c.path, rec.Code,
			strings.TrimSpace(rec.Body.String()), admitted)
	}
}

// §10.6 "Reads and lists": a read of one cluster's resource needs the route's floor, viewer, on that
// cluster. A role on A admits A's resources and refuses B's, whatever rung the role is; a resource
// that does not exist keeps the role installation-wide, so a person of A only is refused it, and an
// installation-wide viewer reaches the handler's 404.
func TestScopedReadsEveryRoute(t *testing.T) {
	s := newScopedReadEnv(t)
	token := s.roleless()
	for _, role := range []string{"viewer", "author", "publisher", "warden"} {
		for _, c := range []struct {
			name, cluster string
			admitted      bool
		}{{"on A", s.cluster, true}, {"on B", s.b, false}} {
			g := s.grant("h-viewer", roleOf(role), c.cluster)
			for _, so := range scopedReadOps {
				s.wantRead(t, role+" "+c.name, s.readRequest(so.op, s.ids[so.kind], token), c.admitted)
				if c.admitted {
					s.wantRead(t, role+" "+c.name+", missing "+so.kind, s.readRequest(so.op, id.New(readKinds[so.kind]), token), false)
				}
			}
			s.endGrant(g)
		}
	}
	viewer := s.human("h-viewer")
	for _, so := range scopedReadOps {
		rec := s.do(s.api, s.readRequest(so.op, id.New(readKinds[so.kind]), viewer))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s on a missing %s as an installation-wide viewer: %d %s; want 404", so.op, so.kind, rec.Code, rec.Body)
		}
		s.wantRead(t, "installation-wide viewer", s.readRequest(so.op, s.ids[so.kind], viewer), true)
	}
}

// §10.6 "Reads for a role on any cluster" and "The library": a role on any one cluster reads the
// server, the principals' names and the shared library, a person with no role at all reads none of
// them, and the cluster-scope fragment of A stays A's.
func TestScopedReadsAnyCluster(t *testing.T) {
	s := newScopedReadEnv(t)
	token := s.roleless()
	principals := "/principals?id=" + s.principalOf("h-importer")
	anywhere := func(what string, admitted bool) {
		t.Helper()
		s.wantRead(t, what, call{method: "GET", path: prefix + "/server", token: token}, admitted)
		s.wantRead(t, what, call{method: "GET", path: prefix + principals, token: token}, admitted)
		for _, so := range sharedReadOps {
			s.wantRead(t, what, s.readRequest(so.op, s.ids[so.kind], token), admitted)
		}
	}
	anywhere("no role", false)
	g := s.grant("h-viewer", auth.Viewer, s.b)
	anywhere("a role on B only", true)
	s.wantRead(t, "a role on B only, A's fragment", s.readRequest("GET /fragments/{id}", s.ids["fragment"], token), false)
	s.endGrant(g)
	anywhere("a revoked grant", false)
}

// A read rereads its person's grants when an entry commits between routing and its transaction
// (a grant gives its role only in its own epoch), and judges them where the request first judged
// the route: on the resource's cluster, on any cluster for the server, the principals and the
// library, and installation-wide for a resource that does not exist. A person with a role on A
// whose grant is replaced by an entry is still admitted to each, and still refused the last.
func TestScopedReadsAcrossAnEntry(t *testing.T) {
	s := newScopedReadEnv(t)
	token := s.roleless()
	armed := false
	s.api = s.build(options{beforeRead: func() {
		if armed {
			armed = false
			newEpoch(t, s.db)
			s.grant("h-viewer", auth.Viewer, s.cluster) // the replacement grant of the new epoch
		}
	}})
	for _, c := range []struct {
		what     string
		c        call
		admitted bool
	}{
		{"the server", call{method: "GET", path: prefix + "/server", token: token}, true},
		{"the principals", call{method: "GET", path: prefix + "/principals?id=" + s.principalOf("h-importer"), token: token}, true},
		{"a shared fragment", s.readRequest("GET /fragments/{id}", s.ids["sharedFragment"], token), true},
		{"a shared profile revision", s.readRequest("GET /profile-revisions/{id}", s.ids["sharedProfileRevision"], token), true},
		{"A's cluster", s.readRequest("GET /clusters/{id}", s.cluster, token), true},
		{"a missing fragment", s.readRequest("GET /fragments/{id}", id.New(id.Fragment), token), false},
	} {
		s.grant("h-viewer", auth.Viewer, s.cluster)
		armed = true
		s.wantRead(t, c.what+" across an entry", c.c, c.admitted)
		if armed && c.admitted { // a refusal comes before the read's transaction
			t.Errorf("%s: no read transaction ran, so no entry committed in between", c.what)
		}
		armed = false
	}
}

// §10.6 "Reads and lists": the dependency reads, GET /acts, GET /recovery and the grant reads need
// viewer installation-wide; a role on A is not enough, and an installation-wide viewer is not refused.
func TestScopedReadsInstallationWide(t *testing.T) {
	s := newScopedReadEnv(t)
	token, viewer := s.roleless(), s.human("h-viewer")
	g := s.grant("h-viewer", auth.Viewer, s.cluster)
	defer s.endGrant(g)
	for _, op := range installationReads {
		res := id.New(id.Dependency)
		switch op {
		case "GET /grants/{id}":
			res = id.New(id.Grant)
		case "GET /cluster-deletions/{id}":
			res = id.New(id.ClusterDeletion)
		}
		if rec := s.do(s.api, s.readRequest(op, res, token)); roleRefusal(t, rec) == nil {
			t.Errorf("%s as a role on A only: %d %s; want the role refusal", op, rec.Code, rec.Body)
		}
		if rec := s.do(s.api, s.readRequest(op, res, viewer)); roleRefusal(t, rec) != nil {
			t.Errorf("%s as an installation-wide viewer: %d %s; want no role refusal", op, rec.Code, rec.Body)
		}
	}
}

// A NULL cluster means shared only for a source whose resource may be the library's. A source that
// finds one anywhere else (a column that stops being NOT NULL, a join that finds no cluster) is
// refused, never admitted on any cluster: the error is a 503, as it was before the shared reads.
func TestScopedReadsNullClusterIsSharedOnlyForTheLibrary(t *testing.T) {
	e := newEnv(t, options{})
	a := e.build(options{})
	for src, wantShared := range map[clusterSource]bool{fromDraft: false, fromOperation: false, fromRelease: false, fromMachine: false,
		fromFragment: true, fromFragmentRevision: true, fromProfile: true, fromProfileRevision: true} {
		was := sourceQueries[src]
		t.Cleanup(func() { sourceQueries[src] = was })
		null := was
		null.query = `SELECT NULL::text WHERE $1 <> ''`
		sourceQueries[src] = null
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.SetPathValue("id", id.New(was.kind))
		cluster, shared, err := a.clusterOf(context.Background(), &request{r: r, route: &route{cluster: src}})
		if shared != wantShared || cluster != "" || (err != nil) == wantShared {
			t.Errorf("source %d with a NULL cluster: cluster %q, shared %v, error %v; want shared %v and an error only if not", src, cluster,
				shared, err, wantShared)
		}
		sourceQueries[src] = was
	}
}

// Every GET route is in exactly one of the tables or is one an earlier change scoped, and no table
// names a route the server does not have: a read added with no cluster source is a difference.
func TestScopedReadsCoverEveryRoute(t *testing.T) {
	known := map[string]string{}
	add := func(table, op string) {
		if prev, ok := known[op]; ok && prev != table && !(strings.HasPrefix(prev, "item") && strings.HasPrefix(table, "item")) {
			t.Errorf("%s: in %s and in %s", op, prev, table)
		}
		known[op] = table
	}
	for _, so := range scopedReadOps {
		add("item", so.op)
	}
	for _, so := range sharedReadOps {
		add("item", so.op)
	}
	for _, so := range scopedPathOps {
		if strings.HasPrefix(so.op, "GET ") {
			add("item (an earlier change)", so.op)
		}
	}
	for _, op := range anyClusterReads {
		add("any cluster", op)
	}
	for _, op := range rowReads {
		add("rows", op)
	}
	for _, op := range installationReads {
		add("installation-wide", op)
	}
	add("no role", "GET /identity")
	add("admin installation-wide (scoped_roles_test.go)", "GET /clusters/{id}/deletion")
	add("admin installation-wide (scoped_roles_test.go)", "GET /identities")
	var routed []string
	for _, rt := range routes() {
		if op := rt.method + " " + rt.pattern; rt.method == http.MethodGet {
			routed = append(routed, op)
			if known[op] == "" {
				t.Errorf("%s: no cluster source in the scoped read tables", op)
			}
		}
	}
	for op := range known {
		if !slices.Contains(routed, op) {
			t.Errorf("%s: in the scoped read tables, not routed", op)
		}
	}
}
