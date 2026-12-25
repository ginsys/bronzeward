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
	// The pins are two probed versions, whichever they are.
	today, err := compile.LibraryVersion()
	if err != nil {
		t.Fatal(err)
	}
	older, newer, err := versions(filepath.Join("testdata", "probe"), "v1.14", today)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(pinned(older), pinned(newer[0])) {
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

// A value is told as added only where the two schemas name the place the same way. A key that gets
// its own list, or loses it to the map's, was accepted under its other name.
func TestAKeyNamedOneWayAndTheOtherStopsTheGeneration(t *testing.T) {
	const (
		open       = `"byName":{"patternProperties":{".*":{"enum":["a"]}}}`
		additional = `"byName":{"additionalProperties":{"enum":["a"]}}`
		anything   = `"byName":{"additionalProperties":true}`
		named      = `"byName":{"properties":{"fast":{"enum":["a"]}}}`
		both       = `"byName":{"properties":{"fast":{"enum":["a"]}},"additionalProperties":{"enum":["c"]}}`
	)
	for _, tc := range []struct {
		name, older, newer, refused string
		want                        map[string]string
	}{
		{name: "a key of a pattern map named", older: open,
			newer: `"byName":{"patternProperties":{".*":{"enum":["a"]}},"properties":{"fast":{"enum":["a","b"]}}}`, refused: "byName/fast"},
		{name: "a key of an additional map named", older: additional,
			newer: `"byName":{"additionalProperties":{"enum":["a"]},"properties":{"fast":{"enum":["a","b"]}}}`, refused: "byName/fast"},
		{name: "a key of a map that takes anything named", older: anything, newer: named, refused: "byName/fast"},
		{name: "a named key left to a pattern map", older: named,
			newer: `"byName":{"patternProperties":{".*":{"enum":["a","b"]}}}`, refused: "byName/*"},
		{name: "a named key left to an additional map", older: named,
			newer: `"byName":{"additionalProperties":{"enum":["a","b"]}}`, refused: "byName/*"},
		{name: "a value added to a named key beside a map", older: both,
			newer: strings.Replace(both, `["a"]`, `["a","c"]`, 1), want: map[string]string{"byName/fast": "c"}},
		{name: "a second key named beside a map", older: both,
			newer: strings.Replace(both, `"properties":{`, `"properties":{"slow":{"enum":["c","d"]},`, 1), refused: "byName/slow"},
		{name: "a new field of a struct", older: named,
			newer: strings.Replace(named, `"properties":{`, `"properties":{"slow":{"enum":["d"]},`, 1), want: map[string]string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := added(schema(tc.older, ``), schema(tc.newer, ``))
			if tc.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refused) {
					t.Fatalf("got %v %v, want a refusal naming %s", got, err, tc.refused)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			have := map[string]string{}
			for p, values := range got {
				have[p.path] = strings.Join(values, ",")
			}
			if !maps.Equal(have, tc.want) {
				t.Errorf("got %v, want %v", have, tc.want)
			}
		})
	}
}

// A schema word the walk does not know may say what a place accepts, so none is passed over.
func TestAnUnknownSchemaWordStopsTheGeneration(t *testing.T) {
	for word, mode := range map[string]string{
		"const":    `{"oneOf":[{"enum":["a"]},{"const":"b"}]}`,
		"whatever": `{"enum":["a"],"whatever":1}`,
		"then":     `{"enum":["a"],"then":{"enum":["n"]}}`,
		"enum":     `{"$ref":"#/$defs/Part","enum":["a"]}`,
	} {
		s := schema(`"mode":`+mode, ``)
		if _, err := added(s, s); err == nil || !strings.Contains(err.Error(), `"`+word+`"`) || !strings.Contains(err.Error(), "mode") {
			t.Errorf("%s: got %v, want a refusal naming the word and the place", word, err)
		}
	}
	// A property's name is not a schema word.
	s := schema(`"const":{"enum":["a"]}`, ``)
	if _, err := added(s, s); err != nil {
		t.Errorf("a property called const: %v", err)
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
