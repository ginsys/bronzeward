package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/id"
)

// Cluster checks above viewer (persistence-api.md §10.6 "Checking a scoped role"). A person who holds
// a role on cluster A only is admitted on A and refused on B. No route writes a grant of clusters
// yet, so these tests write the rows (env.grant). The person is h-viewer, who holds viewer
// installation-wide through the mapping, so every refusal below is the role check of the route's
// floor on that cluster and never an authentication refusal.

// scopedOp is one operation above viewer whose cluster is read from the resource its path names. The
// table is transcribed from §10.6's table of where each of the 105 operations finds its cluster and
// is never derived from routes(), so a route with a wrong source is a difference.
type scopedOp struct{ op, kind string }

var scopedPathOps = []scopedOp{
	{"POST /clusters/{id}/first-keys", "cluster"}, {"GET /clusters/{id}/talos-access", "cluster"},
	{"POST /clusters/{id}/talosconfigs", "cluster"}, {"POST /clusters/{id}/kubeconfigs", "cluster"},
	{"GET /clusters/{id}/proposals", "cluster"}, {"POST /drafts/{id}/proposal-acceptances", "draft"},
	{"POST /clusters/{id}/changes", "cluster"}, {"DELETE /clusters/{id}/changes/{change}", "cluster"},
	{"POST /machines/{id}/talos-endpoints", "machine"}, {"POST /machines/{id}/names", "machine"},
	{"POST /machines/{id}/freezes", "machine"}, {"POST /machines/{id}/unfreezes", "machine"},
	{"GET /import-base-revisions/{id}", "importBase"}, {"GET /import-base-revisions/{id}/document", "importBase"},
	{"POST /import-base-revisions/{id}/hides", "importBase"},
	{"POST /drafts/{id}/discard", "draft"}, {"POST /drafts/{id}/publications", "draft"},
	{"PUT /drafts/{id}/fragments/{name}", "draft"}, {"DELETE /drafts/{id}/fragments/{name}", "draft"},
	{"PUT /drafts/{id}/profiles/{name}", "draft"}, {"DELETE /drafts/{id}/profiles/{name}", "draft"},
	{"PUT /drafts/{id}/assignments/{machine}", "draft"}, {"DELETE /drafts/{id}/assignments/{machine}", "draft"},
	{"PUT /drafts/{id}/adoptions/{kind}/{name}", "draft"}, {"DELETE /drafts/{id}/adoptions/{kind}/{name}", "draft"},
	{"POST /drafts/{id}/adoptions/{kind}/{name}/detachments", "draft"}, {"PUT /drafts/{id}/import-bases/{machine}", "draft"},
	{"GET /ingestions/{id}/review", "ingestion"}, {"POST /ingestions/{id}/marks", "ingestion"},
	{"POST /ingestions/{id}/continuations", "ingestion"}, {"POST /ingestions/{id}/takeovers", "ingestion"},
	{"POST /ingestions/{id}/abandonments", "ingestion"},
	{"POST /plans/{id}/cancellations", "plan"}, {"POST /plans/{id}/approvals", "plan"},
	{"POST /plans/{id}/apply-starts", "plan"},
	{"POST /approvals/{id}/revocations", "approval"},
	{"POST /approval-rules/{id}/revocations", "rule"},
}

// scopedBodyOps read their cluster from the body's cluster or machine; scopedInstallOps need their role
// installation-wide, whatever a person holds on a cluster.
var (
	scopedBodyOps = []string{"POST /drafts", "POST /machines", "POST /approval-rules", "POST /plans", "POST /ingestions"}

	// scopedEachOps judge the role on the cluster of each resource the body names, in the transaction
	// (TestApproveTogetherRoles); the check before it admits a role on any cluster.
	scopedEachOps = []string{"POST /approvals"}

	scopedInstallOps = []string{"POST /clusters", "POST /discoveries",
		"POST /recovery/entries", "POST /recovery/exits", "POST /recovery/scopes/{machine}/marks",
		"POST /recovery/scopes/{machine}/releases", "POST /recovery/accountings",
		"POST /operations/{id}/attempts/{attempt}/accountings", "POST /operations/{id}/takeovers",
		"POST /operations/{id}/resolutions", "POST /identity-revocations", "POST /grants", "POST /grants/{id}/revocations",
		"GET /clusters/{id}/deletion", "POST /clusters/{id}/deletions", "GET /identities",
		"PUT /library/fragments/{name}", "DELETE /library/fragments/{name}",
		"PUT /library/profiles/{name}", "DELETE /library/profiles/{name}"}
)

// scopedEnv is a plan environment (cluster A with a machine, drafts, releases, an import base, a plan
// with an approval and a rule) and a second cluster B with no resource: a person whose role is on B
// calls A's resources and is refused, a person whose role is on A is admitted.
type scopedEnv struct {
	*planEnv
	b   string
	ids map[string]string // the resource of each kind, of cluster A
	n   int
}

func newScopedEnv(t *testing.T) *scopedEnv {
	t.Helper()
	p := newPlanEnv(t)
	s := &scopedEnv{planEnv: p, ids: map[string]string{}}
	s.b = p.createCluster(p.api, p.human("h-importer"), "k-cluster-b-0123456789")
	plan := decode[planBody](t, p.plan(p.robot, "k-scoped-plan-0123456789", applyBody(p.target.rel, p.machine, "")), http.StatusCreated)
	apr := decode[approvalBody](t, p.approve(p.human("h-approver"), "k-scoped-approve-012345678", plan.ID), http.StatusCreated)
	frv := p.fragmentRevision(p.cluster, "base", "cluster")
	rule := decode[ruleSeen](t, p.do(p.api, call{method: "POST", path: prefix + "/approval-rules", token: p.human("h-approver"),
		key: "k-scoped-rule-0123456789", body: `{"cluster":"` + p.cluster + `","operation":"adopt","content":["` + frv +
			`"],"allWorkers":true,"expiresInSeconds":3600,"reason":"routine"}`}), http.StatusCreated)
	claim := id.New(id.Ingestion)
	mustExec(t, p.db, `INSERT INTO staging_claim (id, mode, state, owner, owner_gen, owner_epoch, lease_until, expires_at,
		principal, idempotency_key, cluster, machine, kind, created_at)
		SELECT $1, 'transient', 'held', 'run/1/start', 1, epoch, now() + interval '1 minute', now() + interval '1 hour',
		$2, 'k-scoped-ingest-0123456', $3, $4, 'import', now() FROM installation_state`, claim, p.principalOf("h-importer"), p.cluster, p.machine)
	s.ids = map[string]string{"cluster": p.cluster, "machine": p.machine, "importBase": p.target.ibr, "draft": p.draft,
		"ingestion": claim, "plan": plan.ID, "approval": apr.ID, "rule": rule.ID}
	return s
}

func indexOf(role string) int { return slices.Index(ladder, role) }

func roleOf(role string) auth.Role { return auth.Role(role) }

// missing is an identifier of kind that no row holds.
func missing(kind string) string {
	return map[string]string{"cluster": id.New(id.Cluster), "machine": id.New(id.Machine), "importBase": id.New(id.ImportBase),
		"draft": id.New(id.Draft), "ingestion": id.New(id.Ingestion), "plan": id.New(id.Plan), "approval": id.New(id.Approval),
		"rule": id.New(id.ApprovalRule)}[kind]
}

// request is op as a request on the resource of its kind, with the identifier res: a mutation carries
// no Idempotency-Key, so an admitted one is refused after the role check and writes nothing.
func (s *scopedEnv) request(op, res, token string) call {
	method, pattern, _ := strings.Cut(op, " ")
	p := strings.NewReplacer("{id}", res, "{name}", "base", "{machine}", s.machine, "{kind}", "fragments",
		"{change}", id.New(id.Change)).Replace(pattern)
	return call{method: method, path: prefix + p, token: token}
}

// §10.6 "Where the check happens": a person with the route's floor on A is admitted on A's
// resources and refused on B's, one rung below the floor on A is refused, and a resource that does
// not exist keeps the route's role installation-wide, so it is refused as B's is.
func TestScopedRolesAboveViewer(t *testing.T) {
	s := newScopedEnv(t)
	floors := ladderFloors(t)
	token := s.human("h-viewer")
	for _, floor := range []string{"author", "publisher", "warden"} {
		below := ladder[indexOf(floor)-1]
		for _, c := range []struct {
			name, role, cluster string
			admitted            bool
		}{
			{"the floor on A", floor, s.cluster, true}, {"the floor on B", floor, s.b, false},
			{"one rung below the floor on A", below, s.cluster, false},
		} {
			g := s.grant("h-viewer", roleOf(c.role), c.cluster)
			for _, so := range scopedPathOps {
				if floors[so.op].floor != floor {
					continue
				}
				rec := s.do(s.api, s.request(so.op, s.ids[so.kind], token))
				if refused := roleRefusal(t, rec) != nil; refused == c.admitted {
					t.Errorf("%s as %s: %d %s; admitted should be %v", so.op, c.name, rec.Code, strings.TrimSpace(rec.Body.String()), c.admitted)
				}
				if c.admitted {
					// A resource that does not exist needs the role installation-wide.
					rec = s.do(s.api, s.request(so.op, missing(so.kind), token))
					if roleRefusal(t, rec) == nil {
						t.Errorf("%s on a missing %s as %s: %d; want the role refusal", so.op, so.kind, c.name, rec.Code)
					}
				}
			}
			s.endGrant(g)
		}
	}
}

// Every route above viewer has a cluster source in the test's tables or is a named installation-wide
// route, and no table names a route the server does not have: a route added with a floor and no
// cluster source is a difference.
func TestScopedRolesCoverEveryRouteAboveViewer(t *testing.T) {
	floors := ladderFloors(t)
	known := map[string]bool{}
	for _, so := range scopedPathOps {
		known[so.op] = true
	}
	for _, op := range slices.Concat(scopedBodyOps, scopedEachOps, scopedInstallOps) {
		known[op] = true
	}
	routed := map[string]bool{}
	for _, rt := range routes() {
		op := rt.method + " " + rt.pattern
		routed[op] = true
		if f := floors[op].floor; f != "" && f != "viewer" && !known[op] && op != "POST /identity/token-renewals" {
			t.Errorf("%s (floor %s): no cluster source in the scoped tables", op, f)
		}
	}
	for op := range known {
		if !routed[op] {
			t.Errorf("%s: in the scoped tables, not routed", op)
		}
	}
}

// §10.6 "Where the check happens": the check precedes the idempotency lookup, so a person who lost the
// role on a cluster and repeats a request that committed answers 403, never the stored answer.
func TestScopedRoleReplayAfterLoss(t *testing.T) {
	s := newScopedEnv(t)
	token := s.human("h-viewer")
	g := s.grant("h-viewer", roleOf("author"), s.cluster)
	req := call{method: "POST", path: prefix + "/machines/" + s.machine + "/freezes", token: token, key: "k-scoped-freeze-0123456",
		body: `{"reason":"hold"}`}
	first := s.do(s.api, req)
	decode[freezeBody](t, first, http.StatusCreated)
	if again := s.do(s.api, req); again.Code != http.StatusCreated || again.Body.String() != first.Body.String() {
		t.Fatalf("replay with the role: %d %s", again.Code, again.Body)
	}
	// The caller keeps author on the other cluster, so the first admission (a role on some cluster)
	// still passes and only the check on A's cluster, before the idempotency lookup, can refuse.
	keep := s.grant("h-viewer", roleOf("author"), s.b)
	defer s.endGrant(keep)
	s.endGrant(g)
	if rec := s.do(s.api, req); roleRefusal(t, rec) == nil {
		t.Fatalf("replay after the role ended: %d %s; want the role refusal, not the stored answer", rec.Code, rec.Body)
	}
}
