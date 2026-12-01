package api

import (
	"net/http"
	"testing"
)

// §10.6 "Where the check happens", routes that read their cluster from the body: a person with the
// route's floor on A is admitted for a body that names A (or a machine of A) and refused for a body
// that names B, whatever the resource, and a body that names a cluster that does not exist keeps the
// route's role installation-wide.
func TestScopedRolesBodyRoutes(t *testing.T) {
	s := newScopedEnv(t)
	token := s.human("h-viewer")
	own := func(role, cluster string) func() {
		g := s.grant("h-viewer", roleOf(role), cluster)
		return func() { s.endGrant(g) }
	}
	key := func() string {
		s.n++
		return "k-scoped-body-" + string(rune('a'+s.n/26)) + string(rune('a'+s.n%26)) + "-0123456789"
	}
	draft := func(cluster string) *call {
		return &call{method: "POST", path: prefix + "/drafts", token: token, key: key(), body: `{"cluster":"` + cluster + `","title":"scoped"}`}
	}
	machine := func(cluster, uuid string) *call {
		c := machineCall(token, key(), cluster, uuid)
		return &c
	}
	plan := func(machine string) *call {
		return &call{method: "POST", path: prefix + "/plans", token: token, key: key(), body: applyBody(s.target.rel, machine, "")}
	}
	rule := func(cluster string) *call {
		return &call{method: "POST", path: prefix + "/approval-rules", token: token, key: key(),
			body: `{"cluster":"` + cluster + `","operation":"adopt","content":["` + s.fragmentRevision(cluster, "base", "cluster") +
				`"],"allWorkers":true,"expiresInSeconds":3600,"reason":"routine"}`}
	}
	ingestion := func(machine string) *call {
		return &call{method: "POST", path: prefix + "/ingestions", token: token, key: key(), ifMatch: s.etag,
			body: `{"kind":"import","machine":"` + machine + `","draft":"` + s.draft + `","source":"document","staging":"transient","marks":[],"document":"machine:\n  type: worker\n"}`}
	}
	missingCluster := missing("cluster")
	for _, c := range []struct {
		name, role string
		onA, onB   *call // the request that names A, and the one that names B
		admitted   int   // the status of the request that names A (0: not a role refusal)
	}{
		{"POST /drafts", "author", draft(s.cluster), draft(s.b), http.StatusCreated},
		{"POST /machines", "warden", machine(s.cluster, "1c1d2e3f-4a5b-4c6d-8e7f-a0b1c2d3e4f5"), machine(s.b, "2c1d2e3f-4a5b-4c6d-8e7f-a0b1c2d3e4f5"), http.StatusCreated},
		{"POST /approval-rules", "warden", rule(s.cluster), rule(s.b), http.StatusCreated},
		{"POST /plans", "publisher", plan(s.machine), plan(missing("machine")), http.StatusCreated},
		{"POST /ingestions", "warden", ingestion(s.machine), ingestion(missing("machine")), 0},
	} {
		end := own(c.role, s.cluster)
		onA := s.do(s.api, *c.onA)
		if refused := roleRefusal(t, onA) != nil; refused || (c.admitted != 0 && onA.Code != c.admitted) {
			t.Errorf("%s naming A as the floor on A: %d %s; want admitted (%d)", c.name, onA.Code, onA.Body, c.admitted)
		}
		if rec := s.do(s.api, *c.onB); roleRefusal(t, rec) == nil {
			t.Errorf("%s naming B or a missing resource as the floor on A: %d %s; want the role refusal", c.name, rec.Code, rec.Body)
		}
		end()
		// The same request again, key included: a route that committed answers its stored record to a
		// replay, so only a check before the idempotency lookup refuses it. The caller keeps the role
		// on B, so the first admission (a role on some cluster) passes and only the check on A's
		// cluster can refuse.
		keep := s.grant("h-viewer", roleOf(c.role), s.b)
		if rec := s.do(s.api, *c.onA); roleRefusal(t, rec) == nil {
			t.Errorf("%s naming A after the role ended: %d; want the role refusal", c.name, rec.Code)
		}
		s.endGrant(keep)
	}
	// The same person on B only is refused for the body that names A.
	end := own("author", s.b)
	if rec := s.do(s.api, *draft(s.cluster)); roleRefusal(t, rec) == nil {
		t.Errorf("POST /drafts naming A as the floor on B: %d %s; want the role refusal", rec.Code, rec.Body)
	}
	end()
	// A cluster that does not exist keeps the role installation-wide.
	end = own("author", s.cluster)
	if rec := s.do(s.api, *draft(missingCluster)); roleRefusal(t, rec) == nil {
		t.Errorf("POST /drafts naming a missing cluster: %d %s; want the role refusal", rec.Code, rec.Body)
	}
	end()
}

// §10.3.3 "A lost role", judged for the rule's own cluster: an author who holds warden on A and on B
// and writes a rule on each keeps the rule of the cluster it still holds warden on when the other
// grant ends, and loses both when none is left. Installation-wide warden keeps every rule.
func TestScopedLostRolePerCluster(t *testing.T) {
	s := newScopedEnv(t)
	token := s.human("h-viewer")
	ga, gb := s.grant("h-viewer", roleOf("warden"), s.cluster), s.grant("h-viewer", roleOf("warden"), s.b)
	write := func(cluster, k string) string {
		return decode[ruleSeen](t, s.do(s.api, call{method: "POST", path: prefix + "/approval-rules", token: token, key: k,
			body: `{"cluster":"` + cluster + `","operation":"adopt","content":["` + s.fragmentRevision(cluster, "base", "cluster") +
				`"],"allWorkers":true,"expiresInSeconds":3600,"reason":"routine"}`}), http.StatusCreated).ID
	}
	ruleA, ruleB := write(s.cluster, "k-scoped-lost-rule-a-0123"), write(s.b, "k-scoped-lost-rule-b-0123")
	ended := func(rule string) bool {
		return count(t, s.db, `SELECT count(*) FROM approval_rule_end WHERE rule = $1 AND cause = 'author-role-lost'`, rule) == 1
	}
	touch := func() { s.do(s.api, call{method: "GET", path: prefix + "/identity", token: token}) }
	touch()
	if ended(ruleA) || ended(ruleB) {
		t.Fatalf("a rule ended while warden was held on both clusters")
	}
	s.endGrant(gb)
	touch()
	if ended(ruleA) || !ended(ruleB) {
		t.Fatalf("after the grant on B ended: rule on A ended %v, rule on B ended %v; want false and true", ended(ruleA), ended(ruleB))
	}
	s.endGrant(ga)
	touch()
	if !ended(ruleA) {
		t.Fatalf("with no warden left, the rule on A stands")
	}
	// Installation-wide warden keeps every rule: h-approver holds it by the mapping.
	other := decode[ruleSeen](t, s.do(s.api, call{method: "POST", path: prefix + "/approval-rules", token: s.human("h-approver"),
		key: "k-scoped-lost-rule-w-0123", body: `{"cluster":"` + s.b + `","operation":"adopt","content":["` +
			s.fragmentRevision(s.b, "base", "cluster") + `"],"allWorkers":true,"expiresInSeconds":3600,"reason":"routine"}`}), http.StatusCreated).ID
	s.do(s.api, call{method: "GET", path: prefix + "/identity", token: s.human("h-approver")})
	if ended(other) {
		t.Fatalf("a rule of an installation-wide warden ended")
	}
}

// §10.6 "The library": a library entry, a write or a removal, needs author installation-wide, so an
// author of the draft's cluster is refused, one entry of its own cluster is admitted, and the
// publication of a draft that holds a library entry needs publisher installation-wide.
func TestScopedLibraryRule(t *testing.T) {
	s := newScopedEnv(t)
	token := s.human("h-viewer")
	del := func(scope string) *call {
		q := ""
		if scope != "" {
			q = "?scope=" + scope
		}
		return &call{method: "DELETE", path: prefix + "/drafts/" + s.draft + "/fragments/base" + q, token: token, key: "k-scoped-lib-del-" + scope + "-012", ifMatch: s.etag}
	}
	g := s.grant("h-viewer", roleOf("publisher"), s.cluster)
	if rec := s.do(s.api, *del("")); roleRefusal(t, rec) != nil {
		t.Errorf("removal of a cluster entry by a publisher on the draft's cluster: %d %s; want admitted", rec.Code, rec.Body)
	}
	if rec := s.do(s.api, *del("library")); roleRefusal(t, rec) == nil {
		t.Errorf("removal of a library entry by a publisher on the draft's cluster: %d %s; want the role refusal", rec.Code, rec.Body)
	}
	publish := call{method: "POST", path: prefix + "/drafts/" + s.draft + "/publications", token: token, key: "k-scoped-lib-publish-01", ifMatch: s.etag, body: "{}"}
	if rec := s.do(s.api, publish); roleRefusal(t, rec) != nil {
		t.Errorf("publication of a draft with no library entry by a publisher on its cluster: %d %s; want admitted", rec.Code, rec.Body)
	}
	library, _ := s.sharedRows("shared", false, 0)
	mustExec(t, s.db, `INSERT INTO draft_source_entry (draft, cluster, kind, name, scope, fragment_revision, base)
		VALUES ($1, $2, 'fragment', 'shared', 'library', $3, NULL)`, s.draft, s.cluster, library)
	publish.key = "k-scoped-lib-publish-02"
	if rec := s.do(s.api, publish); roleRefusal(t, rec) == nil {
		t.Errorf("publication of a draft with a library entry by a publisher on its cluster: %d %s; want the role refusal", rec.Code, rec.Body)
	}
	s.endGrant(g)
	// Installation-wide: h-publisher holds publisher by the mapping.
	publish.token, publish.key = s.human("h-publisher"), "k-scoped-lib-publish-03"
	if rec := s.do(s.api, publish); roleRefusal(t, rec) != nil {
		t.Errorf("publication of a draft with a library entry by an installation-wide publisher: %d %s; want admitted", rec.Code, rec.Body)
	}
}

// §10.6 "Checking a scoped role" and §3.2.1: a hide is a warden's act on the copy's cluster, and the
// reader of a hidden copy's diff is a person who holds warden on the plan's cluster.
func TestScopedHiddenCopyReader(t *testing.T) {
	s := newScopedEnv(t)
	viewer := s.human("h-viewer")
	hide := func(k string) *call {
		c := hideCall(viewer, k, s.target.ibr, "found a value")
		return &c
	}
	gb := s.grant("h-viewer", roleOf("warden"), s.b)
	if rec := s.do(s.api, *hide("k-scoped-hide-on-b-012345")); roleRefusal(t, rec) == nil {
		t.Errorf("hide of a copy of A by a warden on B: %d %s; want the role refusal", rec.Code, rec.Body)
	}
	s.endGrant(gb)
	ga := s.grant("h-viewer", roleOf("warden"), s.cluster)
	decode[copyHideBody](t, s.do(s.api, *hide("k-scoped-hide-on-a-012345")), http.StatusCreated)
	plan := func(token string) planBody {
		return decode[planBody](t, s.do(s.api, call{method: "GET", path: prefix + "/plans/" + s.ids["plan"], token: token}), http.StatusOK)
	}
	if d := plan(viewer).Evidence.Diff; d == nil || d.Withheld {
		t.Errorf("a warden on the plan's cluster reads the diff: %+v; want it shown", d)
	}
	if d := plan(s.human("h-author")).Evidence.Diff; d == nil || !d.Withheld {
		t.Errorf("an author reads the diff: %+v; want it withheld", d)
	}
	// The review data of a release machine is the same read, on the release's cluster.
	review := func(token string) reviewBody {
		return decode[reviewBody](t, s.do(s.api, call{method: "GET", token: token,
			path: prefix + "/releases/" + s.target.rel + "/machines/" + s.machine + "/review"}), http.StatusOK)
	}
	if r := review(viewer); r.Hidden {
		t.Errorf("a warden on the release's cluster reads its review: %+v; want it shown", r)
	}
	s.endGrant(ga)
	gb = s.grant("h-viewer", roleOf("warden"), s.b)
	if d := plan(viewer).Evidence.Diff; d == nil || !d.Withheld {
		t.Errorf("a warden on another cluster reads the diff: %+v; want it withheld", d)
	}
	if r := review(viewer); !r.Hidden {
		t.Errorf("a warden on another cluster reads the review: %+v; want it withheld", r)
	}
	s.endGrant(gb)
}
