package api

import (
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/ginsys/bronzeward/internal/auth"
)

// ginsys/bronzeward#1223 part A: persistence-api.md §10.3. A route that names a permission admits a
// human holding one of its roles, and a service only when it holds one of its roles and the
// permission. A permission never stands in for a role.

func TestAuthorizePermission(t *testing.T) {
	newRoute := func(humanOnly bool, permissions ...auth.Permission) *route {
		return &route{method: http.MethodPost, pattern: "/x", roles: []auth.Role{auth.Author, auth.Publisher},
			humanOnly: humanOnly, permissions: slices.DeleteFunc(permissions, func(p auth.Permission) bool { return p == "" })}
	}
	either := func() *route { return newRoute(false, auth.FirstKey, auth.KeyReplacement) }
	human := func(roles ...auth.Role) auth.Principal { return auth.Principal{Kind: auth.Human, Roles: roles} }
	service := func(roles []auth.Role, permissions ...auth.Permission) auth.Principal {
		return auth.Principal{Kind: auth.Service, Roles: roles, Permissions: permissions}
	}
	for _, c := range []struct {
		name     string
		rt       *route
		p        auth.Principal
		wantRole auth.Role // the role the act is recorded under; empty when refused
	}{
		{"the role and the permission", newRoute(false, auth.Inventory), service([]auth.Role{auth.Author}, auth.Inventory), auth.Author},
		{"the second listed role and the permission", newRoute(false, auth.Inventory), service([]auth.Role{auth.Publisher}, auth.Inventory), auth.Publisher},
		{"the role among other permissions", newRoute(false, auth.Inventory), service([]auth.Role{auth.Author}, auth.FirstKey, auth.Inventory), auth.Author},
		{"a human with the role and no permission", newRoute(false, auth.Inventory), human(auth.Author), auth.Author},
		{"a human with the role passes whatever the route names", newRoute(false, auth.KeyReplacement), human(auth.Publisher), auth.Publisher},
		{"a route naming no permission needs none", newRoute(false, ""), service([]auth.Role{auth.Author}), auth.Author},
		{"the role and no permission", newRoute(false, auth.Inventory), service([]auth.Role{auth.Author}), ""},
		{"the permission and no role", newRoute(false, auth.Inventory), service([]auth.Role{auth.Viewer}, auth.Inventory), ""},
		{"the permission and no role at all", newRoute(false, auth.Inventory), service(nil, auth.Inventory), ""},
		{"a permission the route does not name", newRoute(false, auth.Inventory), service([]auth.Role{auth.Author}, auth.FirstKey, auth.KeyReplacement), ""},
		{"a human without the role", newRoute(false, auth.Inventory), human(auth.Viewer), ""},
		{"a human holding permissions it cannot hold is not admitted by them", newRoute(false, auth.Inventory),
			auth.Principal{Kind: auth.Human, Roles: []auth.Role{auth.Viewer}, Permissions: []auth.Permission{auth.Inventory}}, ""},
		{"a human-only route refuses a service with the role and the permission", newRoute(true, auth.Inventory), service([]auth.Role{auth.Author}, auth.Inventory), ""},
		{"a human-only route admits a human", newRoute(true, auth.Inventory), human(auth.Author), auth.Author},
		{"the first of two permissions", either(), service([]auth.Role{auth.Author}, auth.FirstKey), auth.Author},
		{"the second of two permissions", either(), service([]auth.Role{auth.Author}, auth.KeyReplacement), auth.Author},
		{"neither of two permissions", either(), service([]auth.Role{auth.Author}, auth.Inventory), ""},
		{"both of two permissions and no role", either(), service([]auth.Role{auth.Viewer}, auth.FirstKey, auth.KeyReplacement), ""},
	} {
		q := &request{route: c.rt, principal: c.p}
		ref := authorize(q)
		switch {
		case c.wantRole == "" && (ref == nil || ref.status != http.StatusForbidden || ref.code != "forbidden"):
			t.Errorf("%s: %v; want 403 forbidden", c.name, ref)
		case c.wantRole != "" && (ref != nil || q.role != c.wantRole):
			t.Errorf("%s: refused %v, role %q; want admitted under %q", c.name, ref, q.role, c.wantRole)
		}
	}
	// The refusal of a missing permission names the permission, so a client can tell it from a
	// missing role, and still names the roles.
	q := &request{route: newRoute(false, auth.Inventory), principal: service([]auth.Role{auth.Author})}
	ref := authorize(q)
	if ref == nil || ref.extra["permission"] != auth.Inventory || fmt.Sprint(ref.extra["roles"]) != fmt.Sprint(q.route.roles) {
		t.Fatalf("refusal members %v", ref)
	}
	// Where any one of two would do, the refusal names both, in `permissions`.
	q = &request{route: either(), principal: service([]auth.Role{auth.Author})}
	if ref = authorize(q); ref == nil || ref.extra["permission"] != nil || fmt.Sprint(ref.extra["permissions"]) != "[first-key key-replacement]" {
		t.Fatalf("refusal members for either of two %v", ref)
	}
	// A refusal for a missing role does not say the permission was the trouble.
	q = &request{route: newRoute(false, auth.Inventory), principal: service([]auth.Role{auth.Viewer}, auth.Inventory)}
	if ref = authorize(q); ref == nil || ref.extra["permission"] != nil {
		t.Fatalf("a missing role named the permission: %v", ref)
	}
}

// The same rule over HTTP, on a test-only route that names a permission and records an act: the
// refusals leave no act and no record, the admitted requests are answered 201 and recorded under
// the caller's role.
func TestPermissionRouteOverHTTP(t *testing.T) {
	rt := testRoute(nil)
	rt.roles = []auth.Role{auth.Author}
	rt.permissions = []auth.Permission{auth.Inventory}
	e := newEnv(t, options{extra: []*route{rt}})
	store := auth.NewStore(e.db, e.cfg)
	token := func(name string, roles []auth.Role, permissions []auth.Permission) string {
		t.Helper()
		is, err := store.Issue(t.Context(), name, roles, permissions, auth.DefaultExpiry, "h-all", "h-all")
		if err != nil {
			t.Fatal(err)
		}
		return is.Token
	}
	n := 0
	send := func(tok string) int {
		n++
		return e.do(e.api, post(tok, fmt.Sprintf("k-permission-%08d", n), `{}`)).Code
	}
	both := token("ci-both", []auth.Role{auth.Author}, []auth.Permission{auth.Inventory})
	roleOnly := token("ci-role-only", []auth.Role{auth.Author}, nil)
	permissionOnly := token("ci-permission-only", []auth.Role{auth.Viewer}, []auth.Permission{auth.Inventory})
	other := token("ci-other", []auth.Role{auth.Author}, []auth.Permission{auth.FirstKey, auth.KeyReplacement})
	for name, c := range map[string]struct {
		tok  string
		want int
	}{
		"the role with the permission":      {both, http.StatusCreated},
		"a human with the role":             {e.human("h-author"), http.StatusCreated},
		"the role without the permission":   {roleOnly, http.StatusForbidden},
		"the permission without the role":   {permissionOnly, http.StatusForbidden},
		"the role with another permission":  {other, http.StatusForbidden},
		"a human without the role":          {e.human("h-viewer"), http.StatusForbidden},
		"the author-publisher service only": {e.robot, http.StatusForbidden},
	} {
		acts, records := rows(t, e)
		got := send(c.tok)
		if got != c.want {
			t.Errorf("%s: %d; want %d", name, got, c.want)
		}
		if a, r := rows(t, e); c.want == http.StatusForbidden && (a != acts || r != records) {
			t.Errorf("%s: a refused request left %d acts and %d records", name, a-acts, r-records)
		}
	}
	var role string
	if err := e.db.QueryRow(`SELECT role FROM act WHERE via = 'api' AND principal_kind = 'service'`).Scan(&role); err != nil || role != string(auth.Author) {
		t.Fatalf("the admitted service's act role %q, %v", role, err)
	}
}

// Part A built the mechanism and opened no route, and a guard here said so. Parts B and C name
// permissions on routes: TestPermissionRoutesAndTheirPermissions (inventory_permission_test.go)
// states which route names which.
