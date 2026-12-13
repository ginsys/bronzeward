package config

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// auth.roles is read from the Node tree and the source text in one path (parseRoles), so no decoder
// dispatch can bypass the checks and a tag the Node hides is still refused: a node must begin where
// its written value begins. These are the shapes of R3-F1, R4-F1, R5-F1 and R5-F2 and their kin.

func TestRolesHiddenTagsMergesAndAliasesAreRefused(t *testing.T) {
	for name, block := range map[string]string{
		// R5-F1: a merge key under a !!null block replaced the explicit scoped entry.
		"a merge under a !!null block": " !!null\n    warden: [{group: g, clusters: [" + clusterA + "]}]\n    <<:\n      warden: [{group: g, installation: true}]\n",
		"a merge under a plain block":  "\n    warden: [{group: g, clusters: [" + clusterA + "]}]\n    <<:\n      warden: [{group: g, installation: true}]\n",
		// R5-F2: the bare ! tag, which the Node does not keep.
		"a bare ! on the flag":    "\n    warden: [{group: g, installation: ! true}]\n",
		"a bare ! on the group":   "\n    warden: [{group: ! g, installation: true}]\n",
		"a bare ! on the list":    "\n    warden: [{group: g, clusters: ! [" + clusterA + "]}]\n",
		"a bare ! on a cluster":   "\n    warden: [{group: g, clusters: [! " + clusterA + "]}]\n",
		"a bare ! on a key":       "\n    warden: [{group: g, ! installation: true}]\n",
		"a bare ! on the entry":   "\n    warden:\n      - ! {group: g, installation: true}\n",
		"a bare ! on the role":    "\n    warden: ! [{group: g, installation: true}]\n",
		"a bare ! on the block":   " !\n    warden: [{group: g, installation: true}]\n",
		"a bare ! on a block key": "\n    ! warden: [{group: g, installation: true}]\n",
		"a bare ! on a flag word": "\n    warden: [{group: g, installation: ! yes}]\n",
		// Explicit tags, anchors and aliases on every kind of node.
		"a !!bool tag":          "\n    warden: [{group: g, installation: !!bool true}]\n",
		"a !!str tag":           "\n    warden: [{group: !!str g, installation: true}]\n",
		"an anchor on the flag": "\n    warden: [{group: g, installation: &t true}]\n",
		"an alias flag":         "\n    warden:\n      - {group: a, installation: &t true}\n      - {group: b, installation: *t}\n",
		"an anchored block":     " &r\n    warden: [{group: g, installation: true}]\n",
		// A block entry under a tag, and a tag on a block list.
		"a tagged block entry":  "\n    warden:\n      - !!null\n        group: g\n        installation: yes\n",
		"a bare ! block entry":  "\n    warden:\n      - !\n        group: g\n        installation: true\n",
		"a tagged block list":   "\n    warden: !!seq\n      - {group: g, installation: true}\n",
		"a bare ! block list":   "\n    warden: !\n      - {group: g, installation: true}\n",
		"a block literal group": "\n    warden:\n      - group: |\n          g\n        installation: true\n",
	} {
		if r, err := rolesAt(block); err == nil {
			t.Errorf("%s: loaded as %+v", name, r)
		}
	}
	// An alias inside auth.roles whose anchor is outside it, so that only the alias can be what is refused.
	_, err := Load(strings.NewReader(base + "auth:\n  oidc:\n    issuer: https://idp.example.test\n    audience: &x bronzeward\n" +
		"  roles:\n    warden: *x\n"))
	if err == nil || !strings.Contains(err.Error(), "auth.roles.warden") || !strings.Contains(err.Error(), "alias") {
		t.Errorf("an alias as a role's list: %v; want a refusal of auth.roles.warden naming the alias", err)
	}
}

// Input the parser rejects, a character outside the basic plane before a node on its line, and a merge
// key above auth.roles (persistence-api.md §10.6 "The mapping").
func TestRolesParserAndColumnEdges(t *testing.T) {
	for name, block := range map[string]string{
		"a form feed":                     "\n    warden: [{group: g,\f installation: true}]\n",
		"a vertical tab":                  "\n    warden: [{group: g,\v installation: true}]\n",
		"a raw surrogate":                 "\n    warden: [{group: \"\xed\xa0\x80\", installation: true}]\n",
		"a bare ! after a wide character": "\n    warden: [{group: \"\U0001F600\", installation: true}, {group: h, installation: ! true}]\n",
	} {
		if r, err := rolesAt(block); err == nil {
			t.Errorf("%s: loaded as %+v", name, r)
		}
	}
	// The column after a wide character counts code points, so what follows it is read as written.
	r, err := rolesAt("\n    warden: [{group: \"\U0001F600\", installation: true}, {group: h, installation: true}]\n")
	if err != nil || len(r.Warden) != 2 || r.Warden[1].Group != "h" || !r.Warden[1].Installation {
		t.Errorf("after a wide character: %+v, %v", r.Warden, err)
	}
	// A merge key above auth.roles never replaces the roles written there.
	c, err := Load(strings.NewReader(base + "auth:\n  oidc:\n    issuer: https://idp.example.test\n    audience: bronzeward\n" +
		"  roles:\n    warden: [{group: g, clusters: [" + clusterA + "]}]\n" +
		"  <<: {roles: {warden: [{group: g, installation: true}]}}\n"))
	if err == nil && (len(c.Auth.Roles.Warden) != 1 || c.Auth.Roles.Warden[0].Installation) {
		t.Errorf("a merge above auth.roles widened the roles: %+v", c.Auth.Roles.Warden)
	}
}

// The wrappers of roles_paths_test.go, with the bare ! added: a block and an entry under each still
// either refuses a bad entry or reads a good one as written.
func TestRolesWrappersWithTheBareTag(t *testing.T) {
	for bn, bw := range map[string]string{"a bare ! block": " !", "a !!null block": " !!null"} {
		for en, ew := range map[string]string{"a bare ! entry": "! ", "a !!null entry": "!!null ", "a plain entry": ""} {
			for _, entry := range []string{`{group: g, installation: "yes"}`, `{group: g, installation: yes}`, `{group: g, installation: ! true}`, `{group: g}`} {
				if r, err := rolesAt(wardenAt(bw, ew, entry)); err == nil {
					t.Errorf("%s, %s, %s: loaded as %+v", bn, en, entry, r.Warden)
				}
			}
		}
	}
}

// What a person may write stays readable exactly as written: block and flow style, quoting,
// comments, blank lines, a document that ends in no newline, CRLF line ends and several roles.
func TestRolesStylesLoadAsWritten(t *testing.T) {
	want := func(r Roles, role string, es ...RoleEntry) {
		t.Helper()
		got := map[string][]RoleEntry{"viewer": r.Viewer, "author": r.Author, "publisher": r.Publisher, "warden": r.Warden, "admin": r.Admin}[role]
		if !reflect.DeepEqual(got, es) {
			t.Errorf("%s: read as %+v; want %+v", role, got, es)
		}
	}
	for name, c := range map[string]struct {
		block string
		check func(Roles)
	}{
		"block entries": {"\n    warden:\n      - group: g\n        installation: true\n      - group: h\n        clusters:\n          - " + clusterA + "\n          - " + clusterB + "\n",
			func(r Roles) {
				want(r, "warden", RoleEntry{Group: "g", Installation: true}, RoleEntry{Group: "h", Clusters: []string{clusterA, clusterB}})
			}},
		"flow entries, quoted": {"\n    admin: [{group: \"g\", installation: true}]\n    viewer: [{group: 'v', installation: true}, {group: \"w x\", clusters: [\"" + clusterA + "\"]}]\n",
			func(r Roles) {
				want(r, "admin", RoleEntry{Group: "g", Installation: true})
				want(r, "viewer", RoleEntry{Group: "v", Installation: true}, RoleEntry{Group: "w x", Clusters: []string{clusterA}})
			}},
		"comments and blank lines": {" # the roles\n\n    # warden\n    warden:   # the list\n\n      # first\n      - {group: g,   installation: true}  # done\n",
			func(r Roles) { want(r, "warden", RoleEntry{Group: "g", Installation: true}) }},
		"an empty role": {"\n    viewer:\n    warden: [{group: g, installation: true}]\n",
			func(r Roles) { want(r, "viewer"); want(r, "warden", RoleEntry{Group: "g", Installation: true}) }},
		"CRLF line ends": {"\r\n    warden:\r\n      - group: g\r\n        installation: true\r\n",
			func(r Roles) { want(r, "warden", RoleEntry{Group: "g", Installation: true}) }},
		"a quoted key": {"\n    warden: [{\"group\": g, 'installation': true}]\n",
			func(r Roles) { want(r, "warden", RoleEntry{Group: "g", Installation: true}) }},
	} {
		r, err := rolesAt(c.block)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		c.check(r)
	}
}

// The fixture's configuration template, which carries a comment after the roles key, loads.
func TestFixtureConfigLoads(t *testing.T) {
	b, err := os.ReadFile("../../fixtures/server.yaml.in")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Load(strings.NewReader(strings.NewReplacer("@DSN@", "postgres://x", "@INSTANCE@", "a").Replace(string(b))))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Auth.Roles.Warden) != 1 || !c.Auth.Roles.Warden[0].Installation || len(c.Auth.Roles.Admin) != 1 {
		t.Fatalf("roles: %+v", c.Auth.Roles)
	}
}
