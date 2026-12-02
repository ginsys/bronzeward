package config

import (
	"reflect"
	"strings"
	"testing"
)

// Every decode path of an entry runs the entry checks. yaml.v3 skips an unmarshaler for a node
// tagged !!null and decodes the mapping into the fields, so a tag, an anchor, an alias or a merge
// key on the roles block or on an entry could once load a value the checks refuse. Each case below
// is either refused or read exactly as written, and a value the checks refuse is never read.

// rolesAt loads the text after `roles:` of a configuration.
func rolesAt(block string) (Roles, error) {
	c, err := Load(strings.NewReader(base + "auth:\n  oidc:\n    issuer: https://idp.example.test\n    audience: bronzeward\n  roles:" + block))
	return c.Auth.Roles, err
}

// A roles block and an entry each under a wrapper: the text before the block's mapping, and the text
// before an entry's.
var (
	blockWrappers = map[string]string{
		"a plain block": "", "a !!null block": " !!null", "a !!map block": " !!map", "a !!str block": " !!str",
		"a custom tag on the block": " !custom", "an anchor on the block": " &roles",
	}
	entryWrappers = map[string]string{
		"a plain entry": "", "a !!null entry": "!!null ", "a !!map entry": "!!map ", "a !!str entry": "!!str ",
		"a custom tag on the entry": "!custom ", "an anchor on the entry": "&entry ",
	}
)

// wardenAt is the roles block text for one warden entry under both wrappers.
func wardenAt(blockWrap, entryWrap, entry string) string {
	return blockWrap + "\n    warden:\n      - " + entryWrap + entry + "\n"
}

func TestRolesBadEntriesAreRefusedOnEveryPath(t *testing.T) {
	for _, entry := range []string{
		`{group: g, installation: "yes"}`, `{group: g, installation: yes}`, `{group: g, installation: y}`, `{group: g, installation: on}`,
		`{group: g}`, `{group: g, clusters: []}`, `{group: g, clusters: [x]}`, `{group: "", installation: true}`,
		`{group: g, installation: true, clusters: [` + clusterA + `]}`, `{group: g, installation: false}`,
		`{group: g, installation: true, extra: 1}`,
	} {
		for bn, bw := range blockWrappers {
			for en, ew := range entryWrappers {
				if r, err := rolesAt(wardenAt(bw, ew, entry)); err == nil {
					t.Errorf("%s, %s, %s: loaded as %+v", bn, en, entry, r.Warden)
				}
			}
		}
	}
	// A group name alone, which no longer maps a role, under each wrapper that still reads an entry.
	for bn, bw := range blockWrappers {
		if r, err := rolesAt(bw + "\n    warden:\n      - g\n"); err == nil {
			t.Errorf("%s, a bare group: loaded as %+v", bn, r.Warden)
		}
	}
}

// A good entry under a wrapper is refused or read as written: group g on the installation, nothing
// else, and never on another role.
func TestRolesGoodEntriesAreReadAsWritten(t *testing.T) {
	var loaded int
	for bn, bw := range blockWrappers {
		for en, ew := range entryWrappers {
			r, err := rolesAt(wardenAt(bw, ew, `{group: g, installation: true}`))
			if err != nil {
				continue
			}
			loaded++
			want := []RoleEntry{{Group: "g", Installation: true}}
			if !reflect.DeepEqual(r.Warden, want) || r.Viewer != nil || r.Author != nil || r.Publisher != nil || r.Admin != nil {
				t.Errorf("%s, %s: read as %+v; want %+v on warden only", bn, en, r, want)
			}
		}
	}
	if loaded == 0 {
		t.Error("no wrapper loads a good entry: the control, a plain entry under a plain block, is refused")
	}
	if _, err := rolesAt(wardenAt("", "", `{group: g, installation: true}`)); err != nil {
		t.Errorf("the control, a plain entry under a plain block: %v", err)
	}
}

// An alias used for a whole entry, a merge key inside an entry and in the roles block, and an alias
// as a value, are refused: each stands for something other than the text beside it.
func TestRolesAliasesAndMergeKeysAreRefused(t *testing.T) {
	for name, block := range map[string]string{
		"an alias entry":        "\n    warden:\n      - &e {group: g, installation: true}\n      - *e\n",
		"an alias list":         "\n    viewer: &l [{group: g, installation: true}]\n    warden: *l\n",
		"an alias value":        "\n    warden:\n      - {group: &n g, installation: true}\n      - {group: *n, installation: true}\n",
		"an alias flag":         "\n    warden:\n      - {group: a, installation: &t true}\n      - {group: b, installation: *t}\n",
		"a merge in an entry":   "\n    warden:\n      - {<<: {installation: \"yes\"}, group: g}\n",
		"a merge of a list":     "\n    <<: {warden: [{group: g, installation: \"yes\"}]}\n",
		"a merge with an alias": "\n    warden:\n      - &base {installation: true}\n      - {<<: *base, group: g}\n",
	} {
		if r, err := rolesAt(block); err == nil {
			t.Errorf("%s: loaded as %+v", name, r)
		}
	}
}

// R3-F1's value shapes again, on each path that reaches an entry: the plain block, a block that
// skips the unmarshaler, and an entry that does. The installation key takes the YAML boolean true.
func TestInstallationValueShapesOnEveryPath(t *testing.T) {
	paths := map[string]func(v string) string{
		"a plain block":        func(v string) string { return wardenAt("", "", `{group: g, installation: `+v+`}`) },
		"a !!null block":       func(v string) string { return wardenAt(" !!null", "", `{group: g, installation: `+v+`}`) },
		"a !!null entry":       func(v string) string { return wardenAt("", "!!null ", `{group: g, installation: `+v+`}`) },
		"a !!null block+entry": func(v string) string { return wardenAt(" !!null", "!!null ", `{group: g, installation: `+v+`}`) },
	}
	good := []string{"true", "True", "TRUE"}
	bad := []string{
		`"true"`, `'true'`, `false`, `False`, `"false"`, `yes`, `"yes"`, `Yes`, `no`, `"no"`, `on`, `"on"`, `off`, `"off"`,
		`y`, `"y"`, `n`, `"n"`, `1`, `"1"`, `0`, `"0"`, ``, `null`, `~`, `""`, `[true]`, `[]`, `{a: true}`, `{}`,
	}
	for pn, path := range paths {
		for _, v := range bad {
			if r, err := rolesAt(path(v)); err == nil {
				t.Errorf("%s, installation: %s: loaded as %+v", pn, v, r.Warden)
			}
		}
		for _, v := range good {
			if r, err := rolesAt(path(v)); err == nil && !reflect.DeepEqual(r.Warden, []RoleEntry{{Group: "g", Installation: true}}) {
				t.Errorf("%s, installation: %s: read as %+v", pn, v, r.Warden)
			}
		}
	}
}

// admin takes the installation only, on every path.
func TestAdminWithClustersIsRefusedOnEveryPath(t *testing.T) {
	for bn, bw := range blockWrappers {
		for en, ew := range entryWrappers {
			block := bw + "\n    admin:\n      - " + ew + `{group: g, clusters: [` + clusterA + `]}` + "\n"
			if r, err := rolesAt(block); err == nil {
				t.Errorf("%s, %s: admin on clusters loaded as %+v", bn, en, r.Admin)
			}
		}
	}
}

// Auth.validate judges the value, whatever decoded it: a hand-built Auth with an entry the parser
// would have refused is refused.
func TestAuthValidateJudgesEveryEntry(t *testing.T) {
	good := RoleEntry{Group: "g", Installation: true}
	for name, roles := range map[string]Roles{
		"no scope":               {Warden: []RoleEntry{{Group: "g"}}},
		"both scopes":            {Warden: []RoleEntry{{Group: "g", Installation: true, Clusters: []string{clusterA}}}},
		"no group":               {Warden: []RoleEntry{{Installation: true}}},
		"an empty cluster list":  {Warden: []RoleEntry{{Group: "g", Clusters: []string{}}}},
		"a repeated cluster":     {Warden: []RoleEntry{{Group: "g", Clusters: []string{clusterA, clusterA}}}},
		"not a cluster":          {Warden: []RoleEntry{{Group: "g", Clusters: []string{"x"}}}},
		"admin on clusters":      {Admin: []RoleEntry{{Group: "g", Clusters: []string{clusterA}}}},
		"a bad entry after good": {Viewer: []RoleEntry{good, {Group: "h"}}},
	} {
		a := Auth{OIDC: OIDC{Issuer: "https://idp.example.test", Audience: "bronzeward"}, Roles: roles}
		if err := a.validate(); err == nil || !strings.Contains(err.Error(), "auth.roles.") {
			t.Errorf("%s: %v; want a refusal naming the field", name, err)
		}
	}
	a := Auth{OIDC: OIDC{Issuer: "https://idp.example.test", Audience: "bronzeward"}, Roles: Roles{Warden: []RoleEntry{good, {Group: "h", Clusters: []string{clusterA, clusterB}}}}}
	if err := a.validate(); err != nil {
		t.Errorf("the control, two good entries: %v", err)
	}
}
