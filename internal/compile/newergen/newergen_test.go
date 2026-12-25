package newergen

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/contract"
)

// The committed tables are what the published schemas of the probed module versions give, byte for
// byte; a bump of the pinned module fails here until its version has a probe directory.
func TestValueTableIsGenerated(t *testing.T) {
	for _, e := range contract.Supported {
		committed, err := os.ReadFile(filepath.Join("..", "valuetable", e.Contract+".json"))
		if err != nil {
			t.Fatal(err)
		}
		fresh, err := Generate(filepath.Join("testdata", "probe"), e.Contract)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(committed, fresh) {
			t.Errorf("valuetable/%s.json is not what the probed modules give: run `mise run newer-data` and commit the result\n%s", e.Contract, fresh)
		}
	}
}

// Every bump of the pinned module needs a regeneration, one to a version already probed included.
func TestTheTableNamesThePinnedModule(t *testing.T) {
	pinned := func(version string) []byte {
		was := compile.LibraryVersion
		compile.LibraryVersion = func() (string, error) { return version, nil }
		defer func() { compile.LibraryVersion = was }()
		b, err := Generate(filepath.Join("testdata", "probe"), "v1.14")
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if bytes.Equal(pinned("v1.14.9"), pinned("v1.15.0")) {
		t.Error("the two pins give one table")
	}
}

// A field the older schema has without a list may hold less than the newer list says, and a list
// inside allOf or anyOf is not the values it allows.
func TestAListTheGeneratorCannotCompareStopsIt(t *testing.T) {
	free := schema(`"mode":{"type":"string"}`, ``)
	if _, err := added(free, schema(`"mode":{"enum":["a"]}`, ``)); err == nil || !strings.Contains(err.Error(), "mode") {
		t.Errorf("a list on a field that had none: got %v", err)
	}
	for _, keyword := range []string{"allOf", "anyOf"} {
		s := schema(`"mode":{"`+keyword+`":[{"enum":["a","b"]},{"enum":["a"]}]}`, ``)
		if _, err := added(s, s); err == nil || !strings.Contains(err.Error(), keyword) {
			t.Errorf("%s: got %v", keyword, err)
		}
	}
}

// A committed go.sum that lacks a line stops the generation: the download would add it unchecked.
func TestGenerateRefusesAnUnverifiedModule(t *testing.T) {
	probes := t.TempDir()
	if err := os.CopyFS(probes, os.DirFS(filepath.Join("testdata", "probe"))); err != nil {
		t.Fatal(err)
	}
	sums, err := filepath.Glob(filepath.Join(probes, "*", "go.sum.txt"))
	if err != nil || len(sums) == 0 {
		t.Fatalf("no go.sum.txt: %v", err)
	}
	for _, sum := range sums {
		if err := os.WriteFile(sum, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Generate(probes, "v1.14"); err == nil || !strings.Contains(err.Error(), "go.sum") {
		t.Fatalf("got %v, want a refusal naming go.sum", err)
	}
}

// schema is a published configuration schema holding one document, Thing, and one definition.
func schema(properties, part string) []byte {
	return []byte(`{"oneOf":[{"$ref":"#/$defs/Thing"}],"$defs":{
		"Thing":{"properties":{"kind":{"enum":["Thing"]},` + properties + `}},
		"Part":{"properties":{` + part + `}}}}`)
}

// An added value is named by the path a document holds it at, through references, list rows, free
// map keys and alternatives.
func TestAddedValuesAreNamedByPath(t *testing.T) {
	const properties = `
		"mode":{"enum":MODE},
		"rows":{"type":"array","items":{"$ref":"#/$defs/Part"}},
		"byName":{"patternProperties":{".*":{"oneOf":[{"type":"string"},{"$ref":"#/$defs/Part"}]}}}`
	older := schema(strings.Replace(properties, "MODE", `["a"]`, 1), `"type":{"enum":["x","gone"]}`)
	newer := schema(strings.Replace(properties, "MODE", `["a","b"]`, 1), `"type":{"enum":["x","y"]},"new":{"enum":["n"]}`)
	got, err := added(older, newer)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"Thing mode": {"b"}, "Thing rows/*/type": {"y"}, "Thing byName/*/type": {"y"}}
	have := map[string][]string{}
	for p, values := range got {
		have[p.kind+" "+p.path] = values
	}
	if !maps.EqualFunc(have, want, func(a, b []string) bool { return strings.Join(a, ",") == strings.Join(b, ",") }) {
		t.Errorf("got %v, want %v", have, want)
	}
}

// A list written where the walk does not follow, at a place the older schema has no list, is not
// left out silently.
func TestANewListNoDocumentReachesStopsTheGeneration(t *testing.T) {
	older := schema(`"mode":{"enum":["a"]}`, ``)
	newer := schema(`"mode":{"enum":["a"]},"other":{"then":{"enum":["n"]}}`, ``)
	if _, err := added(older, newer); err == nil || !strings.Contains(err.Error(), "then") {
		t.Fatalf("got %v, want a refusal naming the list", err)
	}
}

// The table names a map key as "*", so a schema that allows other values for some keys than for
// others is not one it can hold.
func TestAKeyPatternStopsTheGeneration(t *testing.T) {
	s := schema(`"mode":{"enum":["a"]},"byName":{"patternProperties":{"^a":{"enum":["x"]}}}`, ``)
	if _, err := added(s, s); err == nil || !strings.Contains(err.Error(), "^a") {
		t.Fatalf("got %v, want a refusal naming the pattern", err)
	}
}

// The walk of a composed document stops at a place that takes anything, so no value can be refused
// there.
func TestNoValueIsPlacedWhereTheDataTakesAnything(t *testing.T) {
	document := map[string]*compile.Shape{"v1alpha1": {Kind: compile.ShapeStruct, Fields: map[string]*compile.Shape{
		"any": {Kind: compile.ShapeAny}, "one": {Kind: compile.ShapeScalar},
	}}}
	if decodes(document, "any") || !decodes(document, "one") {
		t.Errorf("any: %v, scalar: %v", decodes(document, "any"), decodes(document, "one"))
	}
}

// A value added where no document reaches is one the walk could not refuse.
func TestAValueNoDocumentReachesStopsTheGeneration(t *testing.T) {
	older := schema(`"mode":{"enum":["a"]}`, `"type":{"enum":["x"]}`)
	newer := schema(`"mode":{"enum":["a"]}`, `"type":{"enum":["x","y"]}`)
	if _, err := added(older, newer); err == nil || !strings.Contains(err.Error(), "Part") {
		t.Fatalf("got %v, want a refusal naming Part", err)
	}
}
