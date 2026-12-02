package auth

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/config"
)

const (
	clusterA = "cl_aaaaaaaaaaaaaaaaaaaaaaaaaa"
	clusterB = "cl_bbbbbbbbbbbbbbbbbbbbbbbbba"
)

var (
	toViewer = []Role{Viewer}
	toAuthor = []Role{Viewer, Author}
	toWarden = []Role{Viewer, Author, Publisher, Warden}
)

// §10.6 "The mapping": a group maps to a role on a scope, the whole installation or named clusters.
// An entry of clusters gives its role on those clusters only, and the roles of a person's groups
// on one cluster add up as they do installation-wide (§10.6 "A request's roles").
func TestHumanRolesOnClusters(t *testing.T) {
	f := newFixture(t)
	f.cfg.Roles = config.Roles{
		Viewer: []config.RoleEntry{{Group: "bw-viewers", Installation: true}, {Group: "bw-site-b", Clusters: []string{clusterA, clusterB}}},
		Author: []config.RoleEntry{{Group: "bw-site-b", Clusters: []string{clusterB}}},
		Warden: []config.RoleEntry{{Group: "bw-approvers", Installation: true}, {Group: "bw-site-a", Clusters: []string{clusterA}}},
		Admin:  []config.RoleEntry{{Group: "bw-recovery", Installation: true}},
	}
	v := f.verifier()
	for _, c := range []struct {
		name   string
		groups []string
		roles  []Role
		on     map[string][]Role
	}{
		{"a scoped group alone", []string{"bw-site-a"}, nil, map[string][]Role{clusterA: toWarden}},
		{"two scoped groups", []string{"bw-site-a", "bw-site-b"}, nil, map[string][]Role{clusterA: toWarden, clusterB: toAuthor}},
		{"one group of two roles", []string{"bw-site-b"}, nil, map[string][]Role{clusterA: toViewer, clusterB: toAuthor}},
		{"an installation group and a scoped one", []string{"bw-viewers", "bw-site-a"}, toViewer, map[string][]Role{clusterA: toWarden}},
		{"an installation warden and a scoped group", []string{"bw-approvers", "bw-site-b"}, toWarden, map[string][]Role{clusterA: toViewer, clusterB: toAuthor}},
		{"an installation group alone", []string{"bw-recovery"}, []Role{Viewer, Author, Publisher, Warden, Admin}, nil},
		{"a group no entry names", []string{"bw-elsewhere"}, nil, nil},
		{"no groups", nil, nil, nil},
	} {
		tok, err := f.iss.Sign(map[string]any{"iss": f.iss.URL, "aud": "bronzeward", "sub": "h-scoped", "groups": c.groups,
			"iat": time.Now().Unix(), "nbf": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix(), "jti": "j-" + c.name})
		if err != nil {
			t.Fatal(err)
		}
		p, err := v.Authenticate(t.Context(), "Bearer "+tok)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !slices.Equal(p.Roles, c.roles) || !maps.EqualFunc(p.ClusterRoles, c.on, slices.Equal[[]Role]) {
			t.Errorf("%s: roles %v on %v; want roles %v on %v", c.name, p.Roles, p.ClusterRoles, c.roles, c.on)
		}
	}
}

// MergeClusterRoles is the roles of two sources on each cluster: the effective roles of their union.
func TestMergeClusterRoles(t *testing.T) {
	for _, c := range []struct {
		name       string
		mapped, by map[string][]Role
		want       map[string][]Role
	}{
		{"neither", nil, nil, nil},
		{"mapped only", map[string][]Role{clusterA: toViewer}, nil, map[string][]Role{clusterA: toViewer}},
		{"stored only", nil, map[string][]Role{clusterA: toAuthor}, map[string][]Role{clusterA: toAuthor}},
		{"the higher of two on one cluster", map[string][]Role{clusterA: toViewer}, map[string][]Role{clusterA: toWarden},
			map[string][]Role{clusterA: toWarden}},
		{"two clusters, one each", map[string][]Role{clusterA: toWarden}, map[string][]Role{clusterB: toAuthor},
			map[string][]Role{clusterA: toWarden, clusterB: toAuthor}},
	} {
		if got := MergeClusterRoles(c.mapped, c.by); !maps.EqualFunc(got, c.want, slices.Equal[[]Role]) || (c.want == nil) != (got == nil) {
			t.Errorf("%s: %v; want %v", c.name, got, c.want)
		}
	}
	// The sources are not changed.
	mapped := map[string][]Role{clusterA: toViewer}
	MergeClusterRoles(mapped, map[string][]Role{clusterA: toWarden})
	if !slices.Equal(mapped[clusterA], toViewer) {
		t.Errorf("the merge changed its argument: %v", mapped)
	}
}
