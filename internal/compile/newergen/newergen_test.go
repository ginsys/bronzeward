package newergen

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

// A committed go.sum that lacks a line stops the generation: the download would add it unchecked.
func TestGenerateRefusesAnUnverifiedModule(t *testing.T) {
	probes := t.TempDir()
	for _, version := range []string{"v1.14.9", "v1.15.0"} {
		if err := os.CopyFS(filepath.Join(probes, version), os.DirFS(filepath.Join("testdata", "probe", version))); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(probes, "v1.15.0", "go.sum.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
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

// A value added where no document reaches is one the walk could not refuse.
func TestAValueNoDocumentReachesStopsTheGeneration(t *testing.T) {
	older := schema(`"mode":{"enum":["a"]}`, `"type":{"enum":["x"]}`)
	newer := schema(`"mode":{"enum":["a"]}`, `"type":{"enum":["x","y"]}`)
	if _, err := added(older, newer); err == nil || !strings.Contains(err.Error(), "Part") {
		t.Fatalf("got %v, want a refusal naming Part", err)
	}
}
