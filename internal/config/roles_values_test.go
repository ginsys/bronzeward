package config

import (
	"slices"
	"strings"
	"testing"
)

// Every value shape each key of an auth.roles entry can receive is either the exact form written or
// refused with its field path, never wider than written. yaml/v3 decodes yes, y, on and their
// quoted forms into a bool by its YAML 1.1 compatibility rule, and null, a list and a map into
// nothing at all, so a decode alone would let several of these through as the installation.

func loadEntry(entry string) (RoleEntry, error) {
	c, err := Load(strings.NewReader(withRoles("    warden:\n      - " + entry + "\n")))
	if err != nil {
		return RoleEntry{}, err
	}
	if len(c.Auth.Roles.Warden) != 1 {
		return RoleEntry{}, nil
	}
	return c.Auth.Roles.Warden[0], nil
}

// The installation key takes the YAML boolean true and nothing else.
func TestInstallationValueShapes(t *testing.T) {
	for _, v := range []string{"true", "True", "TRUE"} {
		e, err := loadEntry("{group: g, installation: " + v + "}")
		if err != nil || !e.Installation || e.Clusters != nil || e.Group != "g" {
			t.Errorf("installation: %s: %+v, %v; want the installation and no clusters", v, e, err)
		}
	}
	for _, v := range []string{
		`"true"`, `'true'`, `false`, `False`, `"false"`,
		`yes`, `"yes"`, `Yes`, `no`, `"no"`, `on`, `"on"`, `On`, `off`, `"off"`,
		`y`, `"y"`, `Y`, `n`, `"n"`, `N`,
		`1`, `"1"`, `0`, `"0"`,
		``, `null`, `~`, `""`, `[true]`, `[]`, `{a: true}`, `{}`,
	} {
		e, err := loadEntry("{group: g, installation: " + v + "}")
		if err == nil || !strings.Contains(err.Error(), "auth.roles.warden[0]") || !strings.Contains(err.Error(), "must be true") {
			t.Errorf("installation: %s: %+v, %v; want a refusal of auth.roles.warden[0] saying it must be true", v, e, err)
		}
	}
}

// The group key takes a string, written as it is: the word true or yes is never turned into a
// boolean or a number, and a boolean, a number, null, a list and a map are refused.
func TestGroupValueShapes(t *testing.T) {
	for in, want := range map[string]string{
		`g`: "g", `"g"`: "g", `yes`: "yes", `"yes"`: "yes", `"true"`: "true", `'1'`: "1", `on`: "on",
	} {
		e, err := loadEntry("{group: " + in + ", installation: true}")
		if err != nil || e.Group != want || !e.Installation {
			t.Errorf("group: %s: %+v, %v; want group %q on the installation", in, e, err, want)
		}
	}
	for _, v := range []string{`true`, `false`, `1`, `0`, `1.5`, `null`, `~`, ``, `[g]`, `{a: g}`, `""`} {
		e, err := loadEntry("{group: " + v + ", installation: true}")
		if err == nil || !strings.Contains(err.Error(), "auth.roles.warden[0]") || !strings.Contains(err.Error(), "group") {
			t.Errorf("group: %s: %+v, %v; want a refusal of auth.roles.warden[0] naming the group", v, e, err)
		}
	}
}

// The clusters key takes a list of cluster identifiers, each a plain or quoted string.
func TestClustersValueShapes(t *testing.T) {
	for _, in := range []string{`[` + clusterA + `]`, `["` + clusterA + `"]`, `['` + clusterA + `', ` + clusterB + `]`} {
		e, err := loadEntry("{group: g, clusters: " + in + "}")
		if err != nil || e.Installation || len(e.Clusters) == 0 || !slices.Contains(e.Clusters, clusterA) {
			t.Errorf("clusters: %s: %+v, %v; want the named clusters and no installation", in, e, err)
		}
	}
	for _, v := range []string{
		`true`, `yes`, `1`, `null`, `~`, ``, `""`, clusterA, `{a: b}`, `{}`, `[]`,
		`[true]`, `[yes]`, `[1]`, `[null]`, `[~]`, `[""]`, `[[` + clusterA + `]]`, `[{a: b}]`, `[x]`,
	} {
		e, err := loadEntry("{group: g, clusters: " + v + "}")
		if err == nil || !strings.Contains(err.Error(), "auth.roles.warden[0]") || !strings.Contains(err.Error(), "cluster") {
			t.Errorf("clusters: %s: %+v, %v; want a refusal of auth.roles.warden[0] naming the cluster", v, e, err)
		}
	}
}
