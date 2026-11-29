package secretgen

import (
	"encoding/json"
	"strings"
	"testing"
)

// The legacy v1alpha1 document is the one definition named v1alpha1.Config. A definition that gives
// no apiVersion and kind is no stand-in for it: it is unfilled, with its reason, and holds no path.
func TestKindWithoutAPIVersionIsNotTheLegacyDocument(t *testing.T) {
	const schema = `{
  "oneOf": [{"$ref": "#/$defs/no.Enums"}, {"$ref": "#/$defs/half.Enums"}],
  "$defs": {
    "no.Enums": {"properties": {"name": {"type": "string"}}},
    "half.Enums": {"properties": {"kind": {"enum": ["Half"]}}}
  }
}`
	b, err := Generate([]byte(schema), "v9")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Kinds map[string]kindOf `json:"kinds"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	for _, def := range []string{"no.Enums", "half.Enums"} {
		k, ok := doc.Kinds[def]
		if !ok || k.Status != "unfilled" || len(k.Secrets) != 0 || !strings.Contains(k.Reason, "apiVersion") {
			t.Errorf("%s: %+v, want unfilled with a reason that names apiVersion and kind", def, k)
		}
	}
}
