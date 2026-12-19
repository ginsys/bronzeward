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

// ginsys/bronzeward#1223 part B: persistence-api.md §9.2, §10.3.1. The five inventory routes admit
// a human holding `warden` and a service holding `author` and the `inventory` permission
// (§10.3.4). The handlers do not read the caller's kind, so these cases run the real handlers.

// inventoryRoutes are the five routes that name the inventory permission, as "METHOD pattern".
var inventoryRoutes = []string{
	"POST /discoveries", "POST /clusters", "POST /machines",
	"POST /machines/{id}/talos-endpoints", "POST /machines/{id}/names",
}

// inventoryEnv is a discovery environment with a recorded cluster and machine of a human warden,
// which the endpoint and name routes act on, and a Talos stand-in for a discovery.
type inventoryEnv struct {
	*discoveryEnv
	cluster, machine, endpoint, document string
}

func newInventoryEnv(t *testing.T) *inventoryEnv {
	t.Helper()
	d := newDiscoveryEnv(t, options{}, 0)
	ca := newTalosCA(t)
	n, _ := discoveryNode(t, ca, refusingMembers...)
	e := &inventoryEnv{discoveryEnv: d, endpoint: n.Endpoint, document: controlPlaneConfig(ca)}
	e.cluster = d.createCluster(d.api, d.author, "k-inventory-base-0123456789")
	e.machine = decode[machineBody](t, d.do(d.api, machineCall(d.author, "k-inventory-machine-01234567", e.cluster, uuidA)), http.StatusCreated).ID
	return e
}

// service issues a service identity with roles and permissions and returns its token.
func (e *inventoryEnv) service(t *testing.T, name string, roles []auth.Role, permissions ...auth.Permission) string {
	t.Helper()
	is, err := auth.NewStore(e.db, e.cfg).Issue(t.Context(), name, roles, permissions, auth.DefaultExpiry, "h-all", "h-all")
	if err != nil {
		t.Fatal(err)
	}
	return is.Token
}

// five sends each inventory route once as tok, n making every request's key, name, address and
// identity key its own, and returns the answers in inventoryRoutes' order. The cluster and the
// machine the routes name are the environment's own.
func (e *inventoryEnv) five(tok string, n int) []*httptest.ResponseRecorder {
	key := func(what string) string { return fmt.Sprintf("k-inv-%s-%04d-0123456789", what, n) }
	uuid := fmt.Sprintf("0b5a6c1e-2f3d-4e5f-8a9b-0c1d2e3f%04x", n)
	return []*httptest.ResponseRecorder{
		e.do(e.api, discoveryCall(tok, "machine-config", e.document, e.endpoint)),
		e.do(e.api, clusterCall(tok, key("cluster"))),
		e.do(e.api, machineCall(tok, key("machine"), e.cluster, uuid)),
		e.do(e.api, replaceEndpoint(tok, key("endpoint"), e.machine, fmt.Sprintf(`{"talosEndpoint":"10.55.%d.1"}`, n))),
		e.do(e.api, renameCall(tok, key("name"), e.machine, fmt.Sprintf(`{"name":"cp-%d"}`, n))),
	}
}

// wantFive checks the five answers against the statuses an admitted caller gets.
func wantFive(t *testing.T, who string, recs []*httptest.ResponseRecorder) {
	t.Helper()
	for i, want := range []int{http.StatusOK, http.StatusCreated, http.StatusCreated, http.StatusCreated, http.StatusCreated} {
		if recs[i].Code != want {
			t.Errorf("%s: %s answered %d %s; want %d", who, inventoryRoutes[i], recs[i].Code, recs[i].Body, want)
		}
	}
}

// A service holding `author` and `inventory` is admitted on each of the five routes, as a human
// warden is: the same statuses, and the act of each recording route of the service under the role
// `author` with the caller's kind. A discovery records no act.
func TestInventoryRoutesAdmitTheInventoryPermission(t *testing.T) {
	e := newInventoryEnv(t)
	svc := e.service(t, "ci-inventory", []auth.Role{auth.Author}, auth.Inventory)
	acts := count(t, e.db, "SELECT count(*) FROM act")
	wantFive(t, "a human warden", e.five(e.author, 1))
	humanActs := count(t, e.db, "SELECT count(*) FROM act")
	if humanActs != acts+4 {
		t.Fatalf("a human's five calls recorded %d acts, want 4", humanActs-acts)
	}
	wantFive(t, "an author with the inventory permission", e.five(svc, 2))
	if got := count(t, e.db, "SELECT count(*) FROM act"); got != humanActs+4 {
		t.Fatalf("a service's five calls recorded %d acts, want 4 (a discovery records none)", got-humanActs)
	}
	for _, action := range []string{"cluster.create", "machine.inventory", "machine.talos-endpoint", "machine.name"} {
		if n := count(t, e.db, `SELECT count(*) FROM act WHERE principal_kind = 'service' AND role = 'author' AND via = 'api' AND action = $1`, action); n != 1 {
			t.Errorf("%s: %d acts of the service under role author, want 1", action, n)
		}
	}
	// The service is the one recorded as the change's author, as the human is.
	if n := count(t, e.db, `SELECT count(*) FROM machine_event v JOIN principal p ON p.id = v.entry->>'principal'
		WHERE v.machine = $1 AND v.kind IN ('endpoint-change', 'name-change') AND p.kind = 'service'`, e.machine); n != 2 {
		t.Errorf("%d timeline entries name the service, want 2", n)
	}
}

// A caller the route does not admit is refused 403 `forbidden`, with no row written: a service with
// the role and no permission, with the role and other permissions, with the permission and no
// `author` role, and a human below `warden`. The refusal of a missing permission names it, and a
// refusal for a missing role does not.
func TestInventoryRoutesRefuseWithoutTheInventoryPermission(t *testing.T) {
	e := newInventoryEnv(t)
	for _, c := range []struct {
		name       string
		tok        string
		permission any // the refusal's permission member
	}{
		{"the role without the permission", e.service(t, "ci-role-only", []auth.Role{auth.Author}), string(auth.Inventory)},
		{"the role with the other permissions", e.service(t, "ci-other-permissions", []auth.Role{auth.Author}, auth.FirstKey, auth.KeyReplacement), string(auth.Inventory)},
		{"the author and publisher service of the fixture", e.robot, string(auth.Inventory)},
		{"the permission without the role", e.service(t, "ci-permission-only", []auth.Role{auth.Viewer}, auth.Inventory), nil},
		{"a human without the role", e.human("h-viewer"), nil},
		{"a human author", e.human("h-author"), nil},
		{"a human publisher", e.human("h-publisher"), nil},
	} {
		before := authorityState(t, e.db)
		for i, rec := range e.five(c.tok, 9) {
			doc := wantProblem(t, rec, http.StatusForbidden, "forbidden")
			if doc["permission"] != c.permission {
				t.Errorf("%s: %s refused with permission %v, want %v", c.name, inventoryRoutes[i], doc["permission"], c.permission)
			}
			if doc["humanOnly"] != nil {
				t.Errorf("%s: %s refused as human only: %v", c.name, inventoryRoutes[i], doc)
			}
		}
		wantSameState(t, e.db, before, c.name)
	}
}

// What the inventory permission does not open: every route that is human only after this change
// still refuses an `author` service holding `inventory`, naming humanOnly, and moves nothing. The
// routes listed are the ones the owner left to people (design §13.9): import with its review,
// approval, recovery, identity revocation. The first key and the read of whether a cluster holds
// one take a key right, which `inventory` is not (firstkey_rights_test.go).
func TestInventoryPermissionOpensNothingElse(t *testing.T) {
	e := newInventoryEnv(t)
	svc := e.service(t, "ci-inventory-only", []auth.Role{auth.Author}, auth.Inventory)
	mustStayHuman := []string{
		"POST /ingestions", "GET /ingestions/{id}/review", "POST /ingestions/{id}/marks", "POST /ingestions/{id}/continuations",
		"POST /ingestions/{id}/takeovers", "POST /ingestions/{id}/abandonments",
		"GET /import-base-revisions/{id}", "GET /import-base-revisions/{id}/document",
		"POST /plans/{id}/approvals", "POST /approvals", "POST /plans/{id}/apply-starts", "POST /recovery/entries", "POST /recovery/exits",
		"POST /recovery/scopes/{machine}/marks", "POST /recovery/scopes/{machine}/releases", "POST /recovery/accountings",
		"POST /operations/{id}/attempts/{attempt}/accountings", "POST /operations/{id}/takeovers", "POST /operations/{id}/resolutions",
		"POST /identity-revocations",
	}
	human := map[string]*route{}
	for _, rt := range routes() {
		if rt.humanOnly {
			human[rt.method+" "+rt.pattern] = rt
		}
	}
	before := authorityState(t, e.db)
	for _, name := range mustStayHuman {
		rt := human[name]
		if rt == nil {
			t.Errorf("%s is not a human-only route", name)
			continue
		}
		c := call{method: rt.method, path: path(rt.pattern), token: svc}
		if rt.mutating() {
			c.key, c.body = "k-inventory-stays-human-0123", `{}`
		}
		doc := wantProblem(t, e.do(e.api, c), http.StatusForbidden, "forbidden")
		if doc["humanOnly"] != true {
			t.Errorf("%s: humanOnly %v", name, doc["humanOnly"])
		}
	}
	for _, name := range inventoryRoutes {
		if human[name] != nil {
			t.Errorf("%s is still human only", name)
		}
	}
	wantSameState(t, e.db, before, "the refused requests")
}

// ginsys/bronzeward#1223 part B opened the inventory routes and part C the key routes. Which route
// names which permissions is stated whole, so a route gated by accident, one that loses a
// permission and one that gains another fail here.
func TestPermissionRoutesAndTheirPermissions(t *testing.T) {
	want := []string{
		"POST /clusters/{id}/first-keys first-key,key-replacement",
		"GET /clusters/{id}/talos-access first-key,key-replacement",
	}
	for _, name := range inventoryRoutes {
		want = append(want, name+" "+string(auth.Inventory))
	}
	var got []string
	for _, rt := range routes() {
		if len(rt.permissions) == 0 {
			continue
		}
		got = append(got, rt.method+" "+rt.pattern+" "+permissionList(rt))
		if rt.humanOnly || rt.serviceOnly {
			t.Errorf("%s %s names a permission and is marked for one kind of caller", rt.method, rt.pattern)
		}
		if !slices.Equal(rt.roles, atLeast(auth.Warden)) || !slices.Equal(rt.rolesFor(auth.Service), []auth.Role{auth.Author, auth.Publisher}) {
			t.Errorf("%s %s: human roles %v, service roles %v; want [warden admin] and [author publisher]", rt.method, rt.pattern, rt.roles, rt.rolesFor(auth.Service))
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("routes naming a permission:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}
