package config

import (
	"slices"
	"strings"
	"testing"
)

// The group mapping carries a scope (persistence-api.md §10.6 "The mapping"): each entry of a role
// names a group and exactly one of installation: true and clusters.

const (
	clusterA = "cl_aaaaaaaaaaaaaaaaaaaaaaaaaa"
	clusterB = "cl_bbbbbbbbbbbbbbbbbbbbbbbbba" // the last character of a 128-bit body has two spare bits, which must be zero
)

// withRoles is a configuration whose auth.roles block is roles, indented under it.
func withRoles(roles string) string {
	return base + "auth:\n  oidc:\n    issuer: https://idp.example.test\n    audience: bronzeward\n  roles:\n" + roles
}

func TestLoadScopedRoles(t *testing.T) {
	c, err := Load(strings.NewReader(withRoles(`    viewer:
      - {group: bw-viewers, installation: true}
    warden:
      - {group: bw-approvers, installation: true}
      - group: bw-site-a
        clusters: [` + clusterA + `, ` + clusterB + `]
    admin:
      - {group: bw-recovery, installation: true}
`)))
	if err != nil {
		t.Fatal(err)
	}
	r := c.Auth.Roles
	want := []RoleEntry{{Group: "bw-approvers", Installation: true}, {Group: "bw-site-a", Clusters: []string{clusterA, clusterB}}}
	if len(r.Warden) != 2 || r.Warden[0].Group != want[0].Group || !r.Warden[0].Installation || r.Warden[0].Clusters != nil ||
		r.Warden[1].Group != want[1].Group || r.Warden[1].Installation || !slices.Equal(r.Warden[1].Clusters, want[1].Clusters) {
		t.Fatalf("warden: %+v; want %+v", r.Warden, want)
	}
	if len(r.Viewer) != 1 || !r.Viewer[0].Installation || len(r.Admin) != 1 || r.Author != nil || r.Publisher != nil {
		t.Fatalf("roles: %+v", r)
	}
}

// A role listed with no entries is no mapping, as before.
func TestLoadScopedRolesEmpty(t *testing.T) {
	for name, roles := range map[string]string{"an empty list": "    viewer: []\n", "a null": "    viewer:\n", "no roles": ""} {
		if _, err := Load(strings.NewReader(withRoles(roles))); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// §10.6 "The mapping": a configuration from before the scope names a group alone. Reading it as
// installation-wide would keep every role it grants, so it is refused, naming the field and both
// shapes that replace it. The control is that the same group loads in each new shape.
func TestLoadRefusesBareGroups(t *testing.T) {
	for _, role := range []string{"viewer", "author", "publisher", "warden", "admin"} {
		_, err := Load(strings.NewReader(withRoles("    " + role + ": [bw-first, bw-second]\n")))
		for _, want := range []string{"auth.roles." + role + "[0]", "bw-first", "{group: bw-first, installation: true}", "clusters: [cl_"} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %v; want a refusal naming %q", role, err, want)
			}
		}
		// The second entry of a list is named by its own index, after a valid first one.
		_, err = Load(strings.NewReader(withRoles("    " + role + ":\n      - {group: bw-first, installation: true}\n      - bw-second\n")))
		if err == nil || !strings.Contains(err.Error(), "auth.roles."+role+"[1]") || !strings.Contains(err.Error(), "bw-second") {
			t.Errorf("%s second entry: %v; want a refusal naming auth.roles.%s[1]", role, err, role)
		}
		if _, err := Load(strings.NewReader(withRoles("    " + role + ": [{group: bw-first, installation: true}]\n"))); err != nil {
			t.Errorf("%s with the new shape: %v", role, err)
		}
	}
}

func TestLoadRefusesRoleEntries(t *testing.T) {
	// 257 distinct valid identifiers, so that the count alone can refuse them; 256 of them load.
	long := make([]string, 257)
	for i := range long {
		long[i] = "cl_" + strings.Repeat("a", 23) + string([]rune{rune('a' + i/26), rune('a' + i%26)}) + "a"
	}
	if _, err := Load(strings.NewReader(withRoles("    warden:\n      - {group: g, clusters: [" + strings.Join(long[:256], ", ") + "]}\n"))); err != nil {
		t.Errorf("256 clusters: %v; want loaded", err)
	}
	for name, c := range map[string]struct{ entry, want string }{
		"both scopes":              {`{group: g, installation: true, clusters: [` + clusterA + `]}`, "exactly one of installation and clusters"},
		"neither scope":            {`{group: g}`, "exactly one of installation and clusters"},
		"installation false":       {`{group: g, installation: false}`, "installation, when given, must be true"},
		"installation false+list":  {`{group: g, installation: false, clusters: [` + clusterA + `]}`, "installation, when given, must be true"},
		"no group":                 {`{installation: true}`, "group is required"},
		"empty group":              {`{group: "", installation: true}`, "group is required"},
		"a typo for clusters":      {`{group: g, cluster: [` + clusterA + `]}`, `field cluster is unknown`},
		"a typo with a good scope": {`{group: g, installation: true, instalation: true}`, `field instalation is unknown`},
		"empty clusters":           {`{group: g, clusters: []}`, "clusters must name 1 to 256 clusters"},
		"too many clusters":        {`{group: g, clusters: [` + strings.Join(long, ", ") + `]}`, "clusters must name 1 to 256 clusters"},
		"not a cluster":            {`{group: g, clusters: [mach_aaaaaaaaaaaaaaaaaaaaaaaaaa]}`, "mach_aaaaaaaaaaaaaaaaaaaaaaaaaa"},
		"a repeated cluster":       {`{group: g, clusters: [` + clusterA + `, ` + clusterA + `]}`, "more than once"},
		"a group that is a list":   {`{group: [a, b], installation: true}`, "group must be a string"},
		"clusters as a string":     {`{group: g, clusters: ` + clusterA + `}`, "clusters must be a list"},
		"a number":                 {`7`, "auth.roles.warden[0]"},
		"a nested list":            {`[g]`, "auth.roles.warden[0]"},
		"a repeated key":           {`{group: g, group: h, installation: true}`, `"group" is given twice`},
		// An alias used as a key carries its anchor's name in the node, not the name it stands for, so
		// reading the name would give group "clusters" the installation (the anchor installation).
		"an alias as a key":       {`{group: &installation clusters, *installation : true}`, "anchor"},
		"a merge key":             {`{<<: {installation: true}, group: g}`, "merge"},
		"a key that is no string": {`{group: g, 1: true}`, "plain"},
		"a quoted scope key":      {`{group: g, "installation": true}`, ""},
	} {
		if c.want == "" { // a quoted key is the same key: the control that plain keys still load
			if _, err := Load(strings.NewReader(withRoles("    warden:\n      - " + c.entry + "\n"))); err != nil {
				t.Errorf("%s: %v; want loaded", name, err)
			}
			continue
		}
		_, err := Load(strings.NewReader(withRoles("    warden:\n      - " + c.entry + "\n")))
		if err == nil || !strings.Contains(err.Error(), "auth.roles.warden[0]") || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v; want a refusal of auth.roles.warden[0] naming %q", name, err, c.want)
		}
	}
	// admin takes installation only, whatever the cluster list says.
	_, err := Load(strings.NewReader(withRoles("    admin:\n      - {group: g, clusters: [" + clusterA + "]}\n")))
	if err == nil || !strings.Contains(err.Error(), "auth.roles.admin[0]") || !strings.Contains(err.Error(), "admin takes installation only") {
		t.Errorf("admin with clusters: %v", err)
	}
	// The roles block itself. An alias for a role name stands for another name than the one it is
	// written as, so it is refused too: here *viewer means admin, which takes no clusters.
	if _, err := Load(strings.NewReader(base + "auth:\n  oidc:\n    issuer: https://idp.example.test\n    audience: &viewer admin\n" +
		"  roles:\n    *viewer : [{group: g, clusters: [" + clusterA + "]}]\n")); err == nil || !strings.Contains(err.Error(), "alias") {
		t.Errorf("an alias as a role name: %v; want a refusal naming the alias", err)
	}
	for name, roles := range map[string]string{
		"a role that is not a list": "    warden: {group: g, installation: true}\n",
		"a role given twice":        "    warden: []\n    warden: []\n",
	} {
		if _, err := Load(strings.NewReader(withRoles(roles))); err == nil || !strings.Contains(err.Error(), "auth.roles.warden") {
			t.Errorf("%s: %v; want a refusal naming auth.roles.warden", name, err)
		}
	}
}
