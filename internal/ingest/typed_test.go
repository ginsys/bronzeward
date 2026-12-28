package ingest

import (
	"reflect"
	"testing"

	"go.yaml.in/yaml/v3"
)

// persistence-api.md §3.7: the stored text reads back as the value that was typed, to its last line
// end.
func TestTypeKeepsTheValue(t *testing.T) {
	for name, value := range map[string]string{
		"a list that ends in a block": "- path: /etc/x\n  content: |\n    one\n    two\n",
		"a block":                     "|\n  one\n  two\n",
		"a block with no line end":    "|-\n  one\n  two\n",
		"a block with its line ends":  "|+\n  one\n\n\n",
		"an empty string":             `""`,
		"a quoted number":             `"12"`,
		"a quoted line end":           `"a\n"`,
		"one line":                    "one",
		"a list on one line":          "[a, b]",
	} {
		t.Run(name, func(t *testing.T) {
			path := []string{"machine", "env", "BW_X"}
			switch name {
			case "a list that ends in a block":
				path = []string{"machine", "files"}
			case "a list on one line":
				path = []string{"machine", "certSANs"}
			}
			got, err := Type(Unresolved{s: &value}, "", path, func([]byte) (string, error) { return "", nil })
			if err != nil || got.Fault != "" {
				t.Fatalf("fault %q, %v", got.Fault, err)
			}
			var typed, stored any
			if err := yaml.Unmarshal([]byte(value), &typed); err != nil {
				t.Fatal(err)
			}
			if err := yaml.Unmarshal([]byte(got.Text), &stored); err != nil {
				t.Fatalf("%q: %v", got.Text, err)
			}
			if !reflect.DeepEqual(typed, stored) {
				t.Errorf("stored %q reads %#v; typed %#v", got.Text, stored, typed)
			}
		})
	}
}
