package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/id"
)

// Accepting the scope (persistence-api.md §10.6): POST /grants takes clusters, the mapping carries a
// scope, and GET /identity lists the roles a person holds on clusters.

// mappedOn is an API over the same database whose mapping also gives role to group on clusters.
func (s *scopedEnv) mappedOn(role auth.Role, group string, clusters ...string) *API {
	cfg := s.cfg
	entry := config.RoleEntry{Group: group, Clusters: clusters}
	switch role {
	case auth.Author:
		s.cfg.Roles.Author = append(slices.Clone(s.cfg.Roles.Author), entry)
	case auth.Publisher:
		s.cfg.Roles.Publisher = append(slices.Clone(s.cfg.Roles.Publisher), entry)
	case auth.Warden:
		s.cfg.Roles.Warden = append(slices.Clone(s.cfg.Roles.Warden), entry)
	default:
		s.t.Fatalf("mappedOn: no test for %s", role)
	}
	a := s.build(options{})
	s.cfg = cfg
	return a
}

// scoped is a token of h-viewer's subject whose groups claim names only groups.
func (s *scopedEnv) scoped(groups ...string) string {
	return s.humanWith("h-viewer", map[string]any{"groups": groups})
}

// §10.6 "Routes": a grant of clusters is accepted, written with its clusters and no installation
// scope, recorded as the admin's act, and gives its role on those clusters only.
func TestGrantOfClustersIsAccepted(t *testing.T) {
	s := newScopedEnv(t)
	admin := s.human("h-recovery")
	body := s.grantFor("h-viewer", `"role":"warden","clusters":["`+s.cluster+`"],"reason":"runs site A"`)
	rec := s.do(s.api, grantCall(admin, "k-grant-clusters-0123456", body))
	g := decode[grantSeen](t, rec, http.StatusCreated)
	if g.Installation || !slices.Equal(g.Clusters, []string{s.cluster}) || g.Role != "warden" || g.State != "active" ||
		g.Principal != s.principalOf("h-viewer") || rec.Header().Get("Location") != prefix+"/grants/"+g.ID {
		t.Fatalf("answered %+v", g)
	}
	if n := count(t, s.db, `SELECT count(*) FROM role_grant WHERE id = $1 AND NOT installation AND clusters = $2`, g.ID,
		[]string{s.cluster}); n != 1 {
		t.Fatal("the row does not hold the clusters")
	}
	if got := decode[grantSeen](t, s.do(s.api, call{method: "GET", path: prefix + "/grants/" + g.ID, token: admin}), http.StatusOK); !slices.Equal(got.Clusters, g.Clusters) || got.Installation {
		t.Fatalf("read back %+v", got)
	}
	replay := s.do(s.api, grantCall(admin, "k-grant-clusters-0123456", body))
	if r := decode[grantSeen](t, replay, http.StatusCreated); r.ID != g.ID || replay.Header().Get("Idempotent-Replayed") != "true" {
		t.Fatalf("replay %+v", r)
	}

	// The role is held on A and nowhere else: admitted on A's resources, refused on a resource that
	// names no cluster of the grant.
	token := s.human("h-viewer")
	for _, op := range []string{"POST /plans/{id}/approvals", "POST /approval-rules/{id}/revocations", "POST /machines/{id}/freezes"} {
		kind := map[string]string{"POST /plans/{id}/approvals": "plan", "POST /approval-rules/{id}/revocations": "rule",
			"POST /machines/{id}/freezes": "machine"}[op]
		if r := s.do(s.api, s.request(op, s.ids[kind], token)); roleRefusal(t, r) != nil {
			t.Errorf("%s on A: %d %s; want admitted", op, r.Code, r.Body)
		}
		if r := s.do(s.api, s.request(op, missing(kind), token)); roleRefusal(t, r) == nil {
			t.Errorf("%s on a resource of no cluster of the grant: %d; want the role refusal", op, r.Code)
		}
	}
	if b, raw := s.identity(token); !slices.Equal(b.Roles, viewerRoles) || len(b.ClusterRoles) != 1 || b.ClusterRoles[0].Cluster != s.cluster ||
		!slices.Equal(b.ClusterRoles[0].Roles, []auth.Role{auth.Viewer, auth.Author, auth.Publisher, auth.Warden}) {
		t.Fatalf("identity: %s", raw)
	}

	// A revocation ends it: the role is gone on A, and the grant reads revoked.
	wantRevoked := decode[grantRevocationBody](t, s.do(s.api, revokeGrantCall(admin, "k-grant-clusters-revoke", g.ID)), http.StatusCreated)
	if wantRevoked.Grant != g.ID {
		t.Fatalf("revoked %+v", wantRevoked)
	}
	keep := s.grant("h-viewer", auth.Author, s.b) // a role on some cluster, so only A's check can refuse
	defer s.endGrant(keep)
	if r := s.do(s.api, s.request("POST /plans/{id}/approvals", s.ids["plan"], token)); roleRefusal(t, r) == nil {
		t.Errorf("approval on A after the revocation: %d; want the role refusal", r.Code)
	}
}

// §10.6 "Routes": each body that is not a grant of clusters is 422 validation-failed, writing
// nothing, and a revoked or listed subject is still 409.
func TestGrantOfClustersRefusals(t *testing.T) {
	s := newScopedEnv(t)
	admin := s.human("h-recovery")
	many := make([]string, 257)
	for i := range many {
		many[i] = `"` + id.New(id.Cluster) + `"`
	}
	quote := func(c string) string { return `"` + c + `"` }
	cluster, other := quote(s.cluster), quote(s.b)
	n := 0
	for name, c := range map[string]struct{ rest, want string }{
		"a cluster that does not exist": {`"role":"viewer","clusters":[` + quote(id.New(id.Cluster)) + `],"reason":"r"`, "does not exist"},
		"one of two does not exist":     {`"role":"viewer","clusters":[` + cluster + `,` + quote(id.New(id.Cluster)) + `],"reason":"r"`, "does not exist"},
		"a repeated cluster":            {`"role":"viewer","clusters":[` + cluster + `,` + other + `,` + cluster + `],"reason":"r"`, "more than once"},
		"257 clusters":                  {`"role":"viewer","clusters":[` + strings.Join(many, ",") + `],"reason":"r"`, "1 to 256"},
		"no cluster":                    {`"role":"viewer","clusters":[],"reason":"r"`, "1 to 256"},
		"not a cluster identifier":      {`"role":"viewer","clusters":[` + quote(s.machine) + `],"reason":"r"`, "cl identifiers"},
		"admin of clusters":             {`"role":"admin","clusters":[` + cluster + `],"reason":"r"`, "admin takes installation only"},
		"both scopes":                   {`"role":"viewer","installation":true,"clusters":[` + cluster + `],"reason":"r"`, "exactly one"},
	} {
		n++
		rec := s.do(s.api, grantCall(admin, fmt.Sprintf("k-grant-clrefused-%04d", n), s.grantFor("h-viewer", c.rest)))
		doc := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed")
		if detail, _ := doc["detail"].(string); !strings.Contains(detail, c.want) {
			t.Errorf("%s: detail %q; want it to say %q", name, detail, c.want)
		}
	}
	// Control: the same request with one existing cluster is accepted.
	decode[grantSeen](t, s.do(s.api, grantCall(admin, "k-grant-clrefused-ctrl", s.grantFor("h-viewer",
		`"role":"viewer","clusters":[`+cluster+`],"reason":"r"`))), http.StatusCreated)
	// A caller below admin is refused whatever the body.
	wantProblem(t, s.do(s.api, grantCall(s.human("h-approver"), "k-grant-clrefused-low", s.grantFor("h-viewer",
		`"role":"viewer","clusters":[`+cluster+`],"reason":"r"`))), http.StatusForbidden, "forbidden")
	if grants := count(t, s.db, `SELECT count(*) FROM role_grant`); grants != 1 {
		t.Fatalf("%d grants; want only the control's", grants)
	}
}

// §10.6 "The mapping": a group mapped to warden on cluster A makes its members wardens on A and
// nothing elsewhere. The control is the same person with the mapping for B: refused on A.
func TestMappedWardenOnOneCluster(t *testing.T) {
	s := newScopedEnv(t)
	onA := s.mappedOn(auth.Warden, "bw-site-a", s.cluster)
	token := s.scoped("bw-site-a")
	floors := ladderFloors(t)
	for _, so := range scopedPathOps {
		admitted := s.do(onA, s.request(so.op, s.ids[so.kind], token))
		if roleRefusal(t, admitted) != nil {
			t.Errorf("%s on A through the mapping: %d %s; want admitted", so.op, admitted.Code, admitted.Body)
		}
		if refused := s.do(onA, s.request(so.op, missing(so.kind), token)); roleRefusal(t, refused) == nil {
			t.Errorf("%s on a resource of no mapped cluster: %d; want the role refusal", so.op, refused.Code)
		}
		if f := floors[so.op].floor; f == "" {
			t.Errorf("%s has no floor in the ladder table", so.op)
		}
	}
	onB := s.mappedOn(auth.Warden, "bw-site-a", s.b)
	for _, so := range scopedPathOps {
		if rec := s.do(onB, s.request(so.op, s.ids[so.kind], token)); roleRefusal(t, rec) == nil {
			t.Errorf("%s on A with the mapping for B: %d; want the role refusal", so.op, rec.Code)
		}
	}
	// A route that needs the role installation-wide refuses it.
	for _, op := range []string{"POST /clusters", "POST /discoveries", "POST /grants"} {
		if rec := s.do(onA, s.request(op, "", token)); roleRefusal(t, rec) == nil {
			t.Errorf("%s through a role on one cluster: %d; want the role refusal", op, rec.Code)
		}
	}
	// Both sources add up: a stored author grant on B beside the mapped warden on A.
	g := s.grant("h-viewer", auth.Author, s.b)
	defer s.endGrant(g)
	if rec := s.do(onA, s.request("POST /drafts/{id}/discard", s.ids["draft"], token)); roleRefusal(t, rec) != nil {
		t.Errorf("a mapped role on A beside a stored grant on B: %d; want admitted on A", rec.Code)
	}
}

// §10.6 "The mapping": a cluster identifier that no row holds covers nothing. A person whose only
// mapping names such a cluster holds no role on any cluster, so the reads a role on any cluster
// admits (GET /server) are refused and the identity lists no cluster. The control is a mapping of
// a cluster that exists: it admits them.
func TestMappedClusterThatDoesNotExistCoversNothing(t *testing.T) {
	s := newScopedEnv(t)
	token := s.humanWith("h-none", map[string]any{"groups": []string{"bw-site-a"}})
	read := func(a *API, path string) *httptest.ResponseRecorder {
		return s.do(a, call{method: "GET", path: prefix + path, token: token})
	}
	onMissing := s.mappedOn(auth.Warden, "bw-site-a", id.New(id.Cluster))
	wantProblem(t, read(onMissing, "/server"), http.StatusForbidden, "forbidden")
	if b := decode[identityBody](t, read(onMissing, "/identity"), http.StatusOK); len(b.Roles) != 0 || len(b.ClusterRoles) != 0 {
		t.Fatalf("a mapping of a cluster no row holds: %+v", b)
	}
	if rec := read(s.mappedOn(auth.Warden, "bw-site-a", s.cluster), "/server"); rec.Code != http.StatusOK {
		t.Fatalf("the control, a mapping of an existing cluster: %d %s", rec.Code, rec.Body)
	}
}

// §10.6 "GET /identity": roles stays installation-wide, and clusterRoles lists, in cluster order,
// each cluster where the person holds a role that roles lacks, with the effective roles there.
func TestIdentityClusterRoles(t *testing.T) {
	s := newScopedEnv(t)
	token := s.human("h-viewer") // viewer installation-wide through the mapping
	clusters := func(tok string, a *API) []identityCluster {
		t.Helper()
		rec := s.do(a, call{method: "GET", path: prefix + "/identity", token: tok})
		return decode[identityBody](t, rec, http.StatusOK).ClusterRoles
	}
	if got := clusters(token, s.api); got == nil || len(got) != 0 {
		t.Fatalf("with no grant: %v; want []", got)
	}
	// A grant that adds nothing to the installation-wide role is left out.
	same := s.grant("h-viewer", auth.Viewer, s.cluster)
	if got := clusters(token, s.api); len(got) != 0 {
		t.Fatalf("a viewer grant beside installation viewer: %v; want none", got)
	}
	s.endGrant(same)
	pa, wb := s.grant("h-viewer", auth.Publisher, s.cluster), s.grant("h-viewer", auth.Warden, s.b)
	defer s.endGrant(pa)
	defer s.endGrant(wb)
	want := []identityCluster{{s.cluster, publisherRoles}, {s.b, []auth.Role{auth.Viewer, auth.Author, auth.Publisher, auth.Warden}}}
	slices.SortFunc(want, func(x, y identityCluster) int { return strings.Compare(x.Cluster, y.Cluster) })
	if got := clusters(token, s.api); !slices.EqualFunc(got, want, func(x, y identityCluster) bool {
		return x.Cluster == y.Cluster && slices.Equal(x.Roles, y.Roles)
	}) {
		t.Fatalf("clusterRoles %v; want %v", got, want)
	}
	if b, _ := s.identity(token); !slices.Equal(b.Roles, viewerRoles) {
		t.Fatalf("roles %v; want installation-wide viewer only", b.Roles)
	}
	// The mapping's scope shows too, and a person with no installation-wide role still reads it.
	onA := s.mappedOn(auth.Warden, "bw-site-a", s.cluster)
	rec := s.do(onA, call{method: "GET", path: prefix + "/identity", token: s.humanWith("h-none", map[string]any{"groups": []string{"bw-site-a"}})})
	if b := decode[identityBody](t, rec, http.StatusOK); len(b.Roles) != 0 || len(b.ClusterRoles) != 1 || b.ClusterRoles[0].Cluster != s.cluster {
		t.Fatalf("a mapped scope alone: %+v", b)
	}
	// A service holds its roles installation-wide: none beyond them.
	if got := clusters(s.robot, s.api); got == nil || len(got) != 0 {
		t.Fatalf("a service: %v; want []", got)
	}
}

// §10.3.3 "A lost role", judged for the rule's own cluster: a warden by the mapping on A keeps the
// rule it wrote on A while the mapping stands, and loses it at the first request after the mapping
// is gone.
func TestMappedScopedWardenKeepsItsRule(t *testing.T) {
	s := newScopedEnv(t)
	onA := s.mappedOn(auth.Warden, "bw-site-a", s.cluster)
	token := s.scoped("bw-site-a")
	rule := decode[ruleSeen](t, s.do(onA, call{method: "POST", path: prefix + "/approval-rules", token: token, key: "k-scoped-mapped-rule-01",
		body: `{"cluster":"` + s.cluster + `","operation":"adopt","content":["` + s.fragmentRevision(s.cluster, "base", "cluster") +
			`"],"allWorkers":true,"expiresInSeconds":3600,"reason":"routine"}`}), http.StatusCreated)
	ended := func() bool {
		return count(t, s.db, `SELECT count(*) FROM approval_rule_end WHERE rule = $1 AND cause = 'author-role-lost'`, rule.ID) == 1
	}
	s.do(onA, call{method: "GET", path: prefix + "/identity", token: token})
	if ended() {
		t.Fatal("the rule ended while the mapping stood")
	}
	s.do(s.api, call{method: "GET", path: prefix + "/identity", token: token}) // the group maps to nothing here
	if !ended() {
		t.Fatal("the rule stands after the mapping was removed")
	}
}
