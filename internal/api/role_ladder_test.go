package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/auth"
)

// The tests of persistence-api.md §10.3.4 "The role ladder". The floors below are transcribed from
// that section's route table and are never derived from routes(), so a route given the wrong floor
// is a difference.

var ladder = []string{"viewer", "author", "publisher", "warden", "admin"}

// humanWith is the fixture human granted exactly one role of the ladder.
var humanWith = map[string]string{
	"viewer": "h-viewer", "author": "h-author", "publisher": "h-publisher", "warden": "h-approver", "admin": "h-recovery",
}

type ladderRow struct {
	floor     string   // the lowest role a human is admitted with
	humanOnly bool     // automation is refused whatever it is granted
	service   bool     // service only: a human is refused
	perms     []string // a route with a permission: a service needs author and one of these
	svcFloor  string   // the lowest role a service is admitted with, where it is not floor
}

// ladderFloors is §10.3.4's route table, each operation once.
func ladderFloors(t *testing.T) map[string]ladderRow {
	t.Helper()
	m := map[string]ladderRow{}
	add := func(row ladderRow, ops ...string) {
		for _, op := range ops {
			if _, ok := m[op]; ok {
				t.Fatalf("%s: listed twice", op)
			}
			m[op] = row
		}
	}
	add(ladderRow{floor: "viewer"},
		"GET /acts", "GET /approval-rules", "GET /approval-rules/{id}", "GET /approvals/{id}", "GET /assignment-revisions/{id}",
		"GET /assignments", "GET /assignments/{id}", "GET /assignments/{id}/revisions", "GET /clusters", "GET /clusters/{id}",
		"GET /dependencies", "GET /dependencies/{id}", "GET /dependencies/{id}/alerts", "GET /dependencies/{id}/releases",
		"GET /clusters/{id}/document-kinds", "GET /clusters/{id}/unnamed-images", "GET /clusters/{id}/configuration", "GET /dependency-alerts", "GET /drafts", "GET /drafts/{id}", "GET /drafts/{id}/impact", "GET /fragment-revisions/{id}",
		"GET /fragments", "GET /fragments/{id}", "GET /fragments/{id}/adoptions", "GET /fragments/{id}/revisions",
		"GET /grants", "GET /grants/{id}", "GET /cluster-deletions", "GET /cluster-deletions/{id}",
		"GET /ingestions", "GET /ingestions/{id}", "GET /machines", "GET /machines/{id}", "GET /machines/{id}/observations",
		"GET /machines/{id}/position", "GET /machines/{id}/timeline", "GET /operations", "GET /operations/{id}",
		"GET /operations/{id}/events", "GET /plans", "GET /plans/{id}", "GET /principals", "GET /profile-revisions/{id}",
		"GET /profiles", "GET /profiles/{id}", "GET /profiles/{id}/adoptions", "GET /profiles/{id}/revisions", "GET /recovery",
		"GET /releases", "GET /releases/{id}", "GET /releases/{id}/machines/{m}/review", "GET /server", "GET /clusters/{id}/changes",
		"GET /clusters/{id}/changes/comparison", "GET /clusters/{id}/versions", "GET /clusters/{id}/versions/{release}")
	add(ladderRow{floor: "viewer", humanOnly: true}, "POST /releases/{id}/machines/{m}/equivalence-checks")
	add(ladderRow{}, "GET /identity") // no role
	add(ladderRow{floor: "viewer", service: true}, "POST /identity/token-renewals")
	add(ladderRow{floor: "author"},
		"POST /drafts", "POST /drafts/{id}/discard", "PUT /drafts/{id}/fragments/{name}", "DELETE /drafts/{id}/fragments/{name}",
		"PUT /drafts/{id}/profiles/{name}", "DELETE /drafts/{id}/profiles/{name}", "PUT /drafts/{id}/assignments/{machine}",
		"DELETE /drafts/{id}/assignments/{machine}", "PUT /drafts/{id}/adoptions/{kind}/{name}",
		"DELETE /drafts/{id}/adoptions/{kind}/{name}", "POST /drafts/{id}/adoptions/{kind}/{name}/detachments",
		"POST /machines/{id}/freezes", "POST /clusters/{id}/changes", "DELETE /clusters/{id}/changes/{change}")
	add(ladderRow{floor: "author", humanOnly: true}, "GET /import-base-revisions/{id}", "GET /import-base-revisions/{id}/document",
		"GET /clusters/{id}/proposals")
	add(ladderRow{floor: "author", svcFloor: "publisher"}, "PUT /library/fragments/{name}", "DELETE /library/fragments/{name}",
		"PUT /library/profiles/{name}", "DELETE /library/profiles/{name}")
	add(ladderRow{floor: "publisher"}, "POST /drafts/{id}/publications", "POST /plans",
		"POST /plans/{id}/cancellations") // a publisher for its own plan only: the handler's check
	add(ladderRow{floor: "warden", humanOnly: true},
		"POST /ingestions", "POST /ingestions/{id}/marks", "POST /ingestions/{id}/continuations", "POST /ingestions/{id}/takeovers",
		"POST /ingestions/{id}/abandonments", "GET /ingestions/{id}/review")
	add(ladderRow{floor: "warden", perms: []string{"inventory"}},
		"POST /clusters", "POST /machines", "POST /machines/{id}/talos-endpoints", "POST /machines/{id}/names", "POST /discoveries")
	add(ladderRow{floor: "warden", perms: []string{"first-key", "key-replacement"}},
		"POST /clusters/{id}/first-keys", "GET /clusters/{id}/talos-access")
	add(ladderRow{floor: "warden"}, "POST /approvals/{id}/revocations", "POST /machines/{id}/unfreezes")
	add(ladderRow{floor: "warden", humanOnly: true},
		"POST /plans/{id}/approvals", "POST /approvals", "POST /plans/{id}/apply-starts", "POST /approval-rules",
		"POST /approval-rules/{id}/revocations",
		"POST /import-base-revisions/{id}/hides", "PUT /drafts/{id}/import-bases/{machine}", "POST /drafts/{id}/proposal-acceptances",
		"POST /clusters/{id}/talosconfigs", "POST /clusters/{id}/kubeconfigs")
	add(ladderRow{floor: "admin", humanOnly: true},
		"POST /recovery/entries", "POST /recovery/exits", "POST /recovery/scopes/{machine}/marks",
		"POST /recovery/scopes/{machine}/releases", "POST /recovery/accountings",
		"POST /operations/{id}/attempts/{attempt}/accountings", "POST /operations/{id}/takeovers",
		"POST /operations/{id}/resolutions", "POST /identity-revocations", "POST /grants", "POST /grants/{id}/revocations",
		"GET /clusters/{id}/deletion", "POST /clusters/{id}/deletions", "GET /identities")
	return m
}

// from is the ladder from floor up.
func from(floor string) []string { return ladder[slices.Index(ladder, floor):] }

// roleRefusal is the 403 forbidden of a role check: nil when rec is anything else, since an
// admitted request is answered by what comes after the check.
func roleRefusal(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	if rec.Code != http.StatusForbidden || rec.Header().Get("Content-Type") != "application/problem+json" {
		return nil
	}
	_, doc := problem(t, rec)
	if doc["roles"] == nil {
		return nil
	}
	return doc
}

// ladderCaller is one credential of test 1 and what it holds.
type ladderCaller struct {
	name, token string
	service     bool
	granted     string
	permission  string // service only; "" for none
}

// want is what row answers c: admitted, or the members of the refusal.
func (row ladderRow) want(c ladderCaller) (admitted bool, members map[string]string) {
	rank := func(role string) int { return slices.Index(ladder, role) }
	roles := func(names []string) string { return fmt.Sprint(names) }
	switch {
	case row.floor == "":
		return true, nil
	case row.service && !c.service:
		return false, map[string]string{"serviceOnly": "true", "roles": roles([]string{"viewer", "author", "publisher"})}
	case row.service:
		return true, nil // every role automation may be granted reaches the viewer floor
	case row.humanOnly && c.service:
		return false, map[string]string{"humanOnly": "true", "roles": roles(from(row.floor))}
	case len(row.perms) > 0 && c.service:
		members = map[string]string{"roles": roles([]string{"author", "publisher"})}
		if rank(c.granted) < rank("author") {
			return false, members
		}
		if slices.Contains(row.perms, c.permission) {
			return true, nil
		}
		if len(row.perms) == 1 {
			members["permission"] = row.perms[0]
		} else {
			members["permissions"] = fmt.Sprint(row.perms)
		}
		return false, members
	case row.svcFloor != "" && c.service && rank(c.granted) < rank(row.svcFloor):
		return false, map[string]string{"roles": roles(from(row.svcFloor))}
	case rank(c.granted) < rank(row.floor):
		return false, map[string]string{"roles": roles(from(row.floor))}
	}
	return true, nil
}

// Test 1: all 123 operations, each human role and each service role with and without each
// permission. A mutating request carries no Idempotency-Key, so an admitted one is refused after
// the role check and writes nothing.
func TestRoleLadderFloors(t *testing.T) {
	e := newEnv(t, options{})
	floors := ladderFloors(t)
	if len(floors) != 123 {
		t.Fatalf("%d operations listed; §10.3.4 has 123", len(floors))
	}
	var callers []ladderCaller
	for _, r := range ladder {
		callers = append(callers, ladderCaller{name: "human " + r, token: e.human(humanWith[r]), granted: r})
	}
	store := auth.NewStore(e.db, e.cfg)
	for _, r := range ladder[:3] {
		for _, p := range []string{"", "inventory", "first-key", "key-replacement"} {
			var ps []auth.Permission
			if p != "" {
				ps = []auth.Permission{auth.Permission(p)}
			}
			is, err := store.Issue(t.Context(), "ladder-"+r+"-"+p, []auth.Role{auth.Role(r)}, ps, auth.DefaultExpiry, "h-all", "h-all")
			if err != nil {
				t.Fatal(err)
			}
			callers = append(callers, ladderCaller{name: "service " + r + " " + p, token: is.Token, service: true, granted: r, permission: p})
		}
	}
	seen := 0
	for _, rt := range routes() {
		op := rt.method + " " + rt.pattern
		row, ok := floors[op]
		if !ok {
			t.Errorf("%s: no floor in the test's table", op)
			continue
		}
		seen++
		for _, c := range callers {
			rec := e.do(e.api, call{method: rt.method, path: path(rt.pattern), token: c.token})
			doc := roleRefusal(t, rec)
			admitted, members := row.want(c)
			switch {
			case admitted && doc != nil:
				t.Errorf("%s as %s: refused %s; want admitted", op, c.name, strings.TrimSpace(rec.Body.String()))
			case !admitted && doc == nil:
				t.Errorf("%s as %s: %d; want 403 forbidden with %v", op, c.name, rec.Code, members)
			case !admitted:
				for _, m := range []string{"roles", "humanOnly", "serviceOnly", "permission", "permissions"} {
					got := ""
					if v, ok := doc[m]; ok {
						got = fmt.Sprint(v)
					}
					if got != members[m] {
						t.Errorf("%s as %s: member %s %q; want %q", op, c.name, m, got, members[m])
					}
				}
			}
		}
	}
	if seen != len(floors) {
		t.Fatalf("the server routes %d of the %d operations of the table", seen, len(floors))
	}
}

// Test 2: an act records the lowest role that admits it (choice §17.60). A warden and an admin act
// on routes of floors below their own; a publisher cancels its own plan and an admin another's; a
// service on a permission route is recorded as author.
func TestRoleLadderRecordedRole(t *testing.T) {
	t.Parallel()
	p := newPlanEnv(t)
	warden, admin := p.human("h-approver"), p.human("h-recovery")
	actRole := func(act, want, what string) {
		t.Helper()
		var got string
		if err := p.db.QueryRow(`SELECT role FROM act WHERE id = $1`, act).Scan(&got); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if got != want {
			t.Errorf("%s: recorded as %s; want %s", what, got, want)
		}
	}
	plan := func(creator, k string) string {
		t.Helper()
		return decode[planBody](t, p.plan(creator, k, applyBody(p.target.rel, p.machine, "")), http.StatusCreated).ID
	}
	reason := `{"reason":"superseded"}`

	for who, token := range map[string]string{"a warden": warden, "an admin": admin} {
		k := strings.ReplaceAll(who, " ", "-")
		// The author floor.
		fr := decode[freezeBody](t, p.do(p.api, scopeAct(token, "k-ladder-freeze-"+k, "freezes", p.machine, `{"reason":"hold"}`)), http.StatusCreated)
		actRole(fr.Act, "author", who+"'s freeze")
		// The warden floor: below an admin's, a warden's own.
		un := decode[freezeBody](t, p.do(p.api, scopeAct(token, "k-ladder-unfreeze-"+k, "unfreezes", p.machine, `{"reason":"release"}`)), http.StatusCreated)
		actRole(un.Act, "warden", who+"'s unfreeze")
	}

	// The publisher floor: plan creation by a warden and by an admin. The plan table's created_role is a constant, so
	// the role the request was admitted under is read from the answer and from the machine's timeline entry.
	created := func(token, who, k string) string {
		t.Helper()
		b := decode[planBody](t, p.plan(token, k, applyBody(p.target.rel, p.machine, "")), http.StatusCreated)
		if b.CreatedBy.Role != "publisher" {
			t.Errorf("%s's plan: the answer records %q; want publisher", who, b.CreatedBy.Role)
		}
		var got string
		if err := p.db.QueryRow(`SELECT entry->>'role' FROM machine_event WHERE kind = 'plan' AND entry->>'plan' = $1`,
			b.ID).Scan(&got); err != nil || got != "publisher" {
			t.Errorf("%s's plan: the timeline records %q (%v); want publisher", who, got, err)
		}
		return b.ID
	}
	created(warden, "a warden", "k-ladder-plan-warden-own0")

	// A cancellation of one's own plan and of another's.
	own := created(admin, "an admin", "k-ladder-plan-admin-own-0")
	actRole(decode[cancellationBody](t, p.cancel(admin, "k-ladder-cancel-own-0001", own, reason), http.StatusOK).Act,
		"publisher", "an admin's cancellation of its own plan")
	actRole(decode[cancellationBody](t, p.cancel(admin, "k-ladder-cancel-other-01", plan(p.robot, "k-ladder-plan-robot-001"), reason), http.StatusOK).Act,
		"warden", "an admin's cancellation of another's plan")
	actRole(decode[cancellationBody](t, p.cancel(warden, "k-ladder-cancel-other-02", plan(p.robot, "k-ladder-plan-robot-002"), reason), http.StatusOK).Act,
		"warden", "a warden's cancellation of another's plan")
	publisher := p.human("h-publisher")
	actRole(decode[cancellationBody](t, p.cancel(publisher, "k-ladder-cancel-own-0002", plan(publisher, "k-ladder-plan-publisher-1"), reason), http.StatusOK).Act,
		"publisher", "a publisher's cancellation of its own plan")
	wantProblem(t, p.cancel(publisher, "k-ladder-cancel-other-03", plan(p.robot, "k-ladder-plan-robot-003"), reason),
		http.StatusForbidden, "forbidden")

	// An approval is revoked at the warden floor.
	approved := plan(p.robot, "k-ladder-plan-approved-1")
	ap := decode[approvalBody](t, p.approve(warden, "k-ladder-approve-000001", approved), http.StatusCreated)
	actRole(decode[approvalRevocationBody](t, p.revokeApproval(admin, "k-ladder-revoke-0000001", ap.ID, reason), http.StatusCreated).Act,
		"warden", "an admin's revocation of an approval")

	// A service on a permission route is recorded as author, whatever it is granted.
	is, err := auth.NewStore(p.db, p.cfg).Issue(t.Context(), "ladder-inventory", []auth.Role{auth.Publisher},
		[]auth.Permission{auth.Inventory}, auth.DefaultExpiry, "h-all", "h-all")
	if err != nil {
		t.Fatal(err)
	}
	p.createCluster(p.api, is.Token, "k-ladder-cluster-service")
	var role string
	if err := p.db.QueryRow(`SELECT role FROM act WHERE principal = $1 AND action <> 'token.issue'`, is.Identity).Scan(&role); err != nil || role != "author" {
		t.Errorf("a publisher service's cluster creation: recorded as %q (%v); want author", role, err)
	}
}
