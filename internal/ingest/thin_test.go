package ingest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/provider"
)

// thinStream is a stored import base of three documents: the first holds two references, an alias of a
// container that holds one, a list and an anchor with an alias; the second is removable whole and holds
// an embedded document; the third holds another.
const thinStream = `machine:
  type: worker
  token: !bwref talos/token
  network:
    nameservers:
      - 1.1.1.1
  files:
    - path: /a
      content: x
cluster:
  id: abc
  holder: &holder
    secret: !bwref registry/pass
  second: *holder
extra: &keepme
  a: b
use: *keepme
---
kind: ExtraConfig
blob: "a: 1\n"
---
kind: OtherConfig
name: other
blob: "b: 2\n"
`

func thinDecl() Declarations {
	return Declarations{
		References: map[string]Reference{
			"talos/token":   {Kind: provider.KindString, Version: 1},
			"registry/pass": {Kind: provider.KindString, Version: 2},
		},
		Embedded: []Embedded{{Path: "doc[1]/blob", Format: "yaml"}, {Path: "doc[2]/blob", Format: "yaml"}},
	}
}

func thinRefusedAt(t *testing.T, remove ...string) *Refusal {
	t.Helper()
	_, err := Thin([]byte(thinStream), thinDecl(), remove)
	var r *Refusal
	if !errors.As(err, &r) || r.Rule != RuleImportBase {
		t.Fatalf("Thin(%q) = %v; want an import-base refusal", remove, err)
	}
	return r
}

func thinned(t *testing.T, stream string, decl Declarations, remove ...string) (string, Declarations) {
	t.Helper()
	s, err := Thin([]byte(stream), decl, remove)
	if err != nil {
		t.Fatalf("Thin(%q): %v", remove, err)
	}
	return string(s.Documents()), s.Declarations()
}

// PA §3.2.2 "The paths": each refusal names the rule and the path, and nothing of a value.
func TestThinRefusesPaths(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ path string }{
		"a node that is not there":               {"doc[0]/machine/nope"},
		"a document that is not there":           {"doc[9]"},
		"a malformed path":                       {"machine/type"},
		"an element of a list":                   {"doc[0]/machine/network/nameservers/0"},
		"a member of a list element":             {"doc[0]/machine/files/0/path"},
		"inside an identified embedded document": {"doc[1]/blob|yaml/a"},
		"a node that holds a reference":          {"doc[0]/machine/token"},
		"a container that holds a reference":     {"doc[0]/machine"},
		"a whole document that holds one":        {"doc[0]"},
		"an alias of a container that holds one": {"doc[0]/cluster/second"},
		"the anchor of such a container":         {"doc[0]/cluster/holder"},
		"a key of a mapping an alias holds":      {"doc[0]/cluster"},
		"an anchor a kept alias uses":            {"doc[0]/extra"},
		"a path through an alias":                {"doc[0]/use/a"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if r := thinRefusedAt(t, c.path); !slices.Equal(r.Paths, []string{c.path}) {
				t.Errorf("the refusal names %q; want %q", r.Paths, c.path)
			}
		})
	}
}

// PA §3.2.2: a control reads aliases as plain nodes and must then fail: an alias of a reference is a
// site of it, and the same stream with the reference removed from the anchor passes.
func TestThinReadsAliasesAsTheirNodes(t *testing.T) {
	t.Parallel()
	const stream = "a: &r !bwref talos/token\nb: *r\nc: d\n"
	decl := Declarations{References: map[string]Reference{"talos/token": {Kind: provider.KindString, Version: 1}}}
	for _, p := range []string{"doc[0]/a", "doc[0]/b"} {
		if _, err := Thin([]byte(stream), decl, []string{p}); err == nil {
			t.Errorf("%s was removed though it is a site of a reference", p)
		}
	}
	got, _ := thinned(t, stream, decl, "doc[0]/c")
	if !strings.Contains(got, "b: *r") || strings.Contains(got, "c: d") {
		t.Errorf("thinned: %q", got)
	}
}

// PA §3.2.2: two paths of one request of which one holds the other, a repeated path, a removal that
// leaves no document, and the count.
func TestThinRefusesRequests(t *testing.T) {
	t.Parallel()
	for name, remove := range map[string][]string{
		"one holds the other":  {"doc[0]/extra", "doc[0]/extra/a"},
		"a document and a key": {"doc[1]", "doc[1]/kind"},
		"the same path twice":  {"doc[0]/extra", "doc[0]/extra"},
	} {
		if r := thinRefusedAt(t, remove...); r.Rule != RuleImportBase {
			t.Errorf("%s: %v", name, r)
		}
	}
	two := "a: 1\n---\nb: 2\n"
	if _, err := Thin([]byte(two), Declarations{}, []string{"doc[0]", "doc[1]"}); err == nil {
		t.Error("a removal that leaves no document was admitted")
	}
	if _, err := Thin([]byte(two), Declarations{}, nil); err == nil {
		t.Error("an empty list of paths was admitted")
	}
	// Distinct paths that each name a key, so that only the count limit can refuse the list: a limit removed would admit it.
	var keys strings.Builder
	many := make([]string, MaxThinPaths+1)
	for i := range many {
		fmt.Fprintf(&keys, "k%d: 1\n", i)
		many[i] = fmt.Sprintf("doc[0]/k%d", i)
	}
	if _, err := Thin([]byte(keys.String()+"---\nb: 2\n"), Declarations{}, many); err == nil {
		t.Error("more than 256 paths were admitted")
	}
	if _, err := Thin([]byte(keys.String()+"---\nb: 2\n"), Declarations{}, many[:MaxThinPaths]); err != nil {
		t.Errorf("exactly 256 distinct valid paths were refused: %v", err)
	}
	// ThinMany is the server's own derivation (a proposal's): the same paths it admits are the ones Thin refuses,
	// and every other rule stays.
	if _, err := ThinMany([]byte(keys.String()+"---\nb: 2\n"), Declarations{}, many); err != nil {
		t.Errorf("ThinMany refused %d distinct valid paths: %v", len(many), err)
	}
	if _, err := ThinMany([]byte(keys.String()+"---\nb: 2\n"), Declarations{}, append(many, "doc[0]/k0")); err == nil {
		t.Error("ThinMany admitted two paths of one node")
	}
	if _, err := ThinMany([]byte(two), Declarations{}, nil); err == nil {
		t.Error("ThinMany admitted an empty list of paths")
	}
}

// PA §3.2.2 "The paths", §16 "the derived document differs from the root by the removed nodes only":
// removing an anchor with its alias, a list whole, and a mapping's last key.
func TestThinRemovesNodesOnly(t *testing.T) {
	t.Parallel()
	got, decl := thinned(t, thinStream, thinDecl(), "doc[0]/extra", "doc[0]/use", "doc[0]/machine/network/nameservers")
	want := strings.NewReplacer("extra: &keepme\n  a: b\nuse: *keepme\n", "", "  network:\n    nameservers:\n      - 1.1.1.1\n", "  network: {}\n").Replace(thinStream)
	if !sameStream(t, got, want) {
		t.Errorf("thinned:\n%s\nwant the root less the three nodes:\n%s", got, want)
	}
	if len(decl.References) != 2 || len(decl.Embedded) != 2 {
		t.Errorf("declarations %+v", decl)
	}
	// A mapping that loses its last key stays, empty.
	got, _ = thinned(t, "a:\n  b: 1\nc: 2\n", Declarations{}, "doc[0]/a/b")
	if !sameStream(t, got, "a: {}\nc: 2\n") {
		t.Errorf("an emptied mapping: %q", got)
	}
}

// PA §3.2.2: the documents keep their order and the positions in the kept declarations are renumbered;
// a declaration inside a removed document is dropped with it.
func TestThinRenumbersDeclarations(t *testing.T) {
	t.Parallel()
	got, decl := thinned(t, thinStream, thinDecl(), "doc[1]")
	if strings.Contains(got, "ExtraConfig") || !strings.Contains(got, "OtherConfig") ||
		strings.Index(got, "machine:") > strings.Index(got, "OtherConfig") {
		t.Errorf("thinned: %q", got)
	}
	if want := []Embedded{{Path: "doc[1]/blob", Format: "yaml"}}; !slices.Equal(decl.Embedded, want) {
		t.Errorf("embedded %+v; want %+v", decl.Embedded, want)
	}
	if len(decl.References) != 2 {
		t.Errorf("references %+v", decl.References)
	}
	// A declaration under a removed key goes with it.
	_, decl = thinned(t, thinStream, thinDecl(), "doc[2]/blob")
	if want := []Embedded{{Path: "doc[1]/blob", Format: "yaml"}}; !slices.Equal(decl.Embedded, want) {
		t.Errorf("embedded %+v; want %+v", decl.Embedded, want)
	}
}

// The result passes the checks a stored stream passes: every name declared and used, every identified
// embedded document a string that parses.
func TestThinResultIsValid(t *testing.T) {
	t.Parallel()
	got, decl := thinned(t, thinStream, thinDecl(), "doc[1]", "doc[0]/extra", "doc[0]/use")
	docs, err := parseStream([]byte(got))
	if err != nil {
		t.Fatal(err)
	}
	if err := validate(docs, decl); err != nil {
		t.Errorf("validate: %v", err)
	}
}

// PA §3.2.2 "The paths", one request, one set of nodes: a node an embedded document's reference makes
// a site of is kept; a key's anchor a kept alias uses is kept; a node inside one an alias stands for
// is kept, since the alias would lose it too; a key an alias spells is addressed by what it spells.
// The controls are the same streams with the one condition absent, which pass.
func TestThinRefusesWhatReachesOtherNodes(t *testing.T) {
	t.Parallel()
	decl := func(embedded string) Declarations {
		d := Declarations{References: map[string]Reference{"registry/pass": {Kind: provider.KindString, Version: 1}}}
		if embedded != "" {
			d.Embedded = []Embedded{{Path: embedded, Format: "yaml"}}
		}
		return d
	}
	for name, c := range map[string]struct {
		stream, embedded, path, control string
	}{
		"an embedded document that holds a reference": {
			"top: !bwref registry/pass\nblob: \"password: !bwref registry/pass\\n\"\n", "doc[0]/blob", "doc[0]/blob",
			"top: !bwref registry/pass\nblob: \"password: x\\n\"\n"},
		"a list that holds an embedded document that holds a reference": {
			"top: !bwref registry/pass\nitems:\n  - body: \"password: !bwref registry/pass\\n\"\n", "doc[0]/items/0/body", "doc[0]/items",
			"top: !bwref registry/pass\nitems:\n  - body: \"password: x\\n\"\n"},
		"an alias of an embedded document that holds a reference": {
			"top: !bwref registry/pass\nblob: &b \"password: !bwref registry/pass\\n\"\ncopy: *b\n", "doc[0]/blob", "doc[0]/copy",
			"top: !bwref registry/pass\nblob: &b \"password: x\\n\"\ncopy: *b\n"},
		"a key whose anchor a kept alias uses": {
			"&label key: value\ncopy: *label\n", "", "doc[0]/key", "key: value\ncopy: other\n"},
		"a node inside one an alias stands for": {
			"a: &shared {x: 1, y: 2}\nb: *shared\n", "", "doc[0]/a/x", "a: {x: 1, y: 2}\nb: {x: 1, y: 2}\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := Thin([]byte(c.stream), decl(c.embedded), []string{c.path})
			var r *Refusal
			if !errors.As(err, &r) || r.Rule != RuleImportBase || !slices.Equal(r.Paths, []string{c.path}) {
				t.Fatalf("Thin(%q) = %v; want an import-base refusal naming it", c.path, err)
			}
			d := decl(c.embedded)
			if c.embedded == "" {
				d.References = nil // the streams of these cases hold no reference
			}
			if _, err := Thin([]byte(c.control), d, []string{c.path}); err != nil {
				t.Fatalf("control: %v", err)
			}
		})
	}
	t.Run("a key that is an alias of an embedded document that holds a reference", func(t *testing.T) {
		t.Parallel()
		stream := "top: !bwref registry/pass\nblob: &b \"password: !bwref registry/pass\\n\"\nsettings: {*b: keep, other: 1}\n"
		path := "doc[0]/settings/password: !bwref registry~1pass\n"
		_, err := Thin([]byte(stream), decl("doc[0]/blob"), []string{path})
		var r *Refusal
		if !errors.As(err, &r) || r.Rule != RuleImportBase {
			t.Fatalf("Thin(%q) = %v; want an import-base refusal", path, err)
		}
		// The control: the same shape with a holder that holds no reference, and the cut is taken.
		control := "top: !bwref registry/pass\nblob: &b \"password: x\\n\"\nsettings: {*b: keep, other: 1}\n"
		if _, err := Thin([]byte(control), decl("doc[0]/blob"), []string{"doc[0]/settings/password: x\n"}); err != nil {
			t.Fatalf("control: %v", err)
		}
	})
	t.Run("a key an alias spells", func(t *testing.T) {
		t.Parallel()
		got, _ := thinned(t, "label: &k foo\nsettings: {*k: 1, other: 2}\n", Declarations{}, "doc[0]/settings/foo")
		if strings.Contains(got, "foo: 1") || !strings.Contains(got, "other: 2") {
			t.Errorf("thinned: %q", got)
		}
	})
}

// sameStream reports whether two streams parse to the same documents.
func sameStream(t *testing.T, a, b string) bool {
	t.Helper()
	var x, y []any
	for _, s := range []struct {
		text string
		into *[]any
	}{{a, &x}, {b, &y}} {
		dec := yaml.NewDecoder(strings.NewReader(s.text))
		for {
			var v any
			if err := dec.Decode(&v); err != nil {
				break
			}
			*s.into = append(*s.into, v)
		}
	}
	return len(x) == len(y) && len(x) > 0 && strings.TrimSpace(mustJSON(t, x)) == strings.TrimSpace(mustJSON(t, y))
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := yaml.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
