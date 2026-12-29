package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/client"
	"go.yaml.in/yaml/v3"
)

// escaped is every character that client.Printable escapes, the tab and the line feed apart: those
// two are YAML's own layout, as they are a text's in fragment show --document.
func escaped() []rune {
	var out []rune
	for r := rune(0); r <= 0x10ffff; r++ {
		if r != '\t' && r != '\n' && client.Printable(string(r)) != string(r) {
			out = append(out, r)
		}
	}
	return out
}

// TestYAMLWritesNoControlCharacter: a character that a terminal acts on is written to -o yaml as an
// escape, in a value and in a mapping key, and the document still reads back as the same data.
func TestYAMLWritesNoControlCharacter(t *testing.T) {
	runes := escaped()
	if len(runes) < 70 {
		t.Fatalf("only %d characters to check", len(runes))
	}
	printers := map[string]func(*env, map[string]string) ([]byte, error){
		"render": func(e *env, v map[string]string) ([]byte, error) {
			raw, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			return e.render(raw)
		},
		"composite": func(e *env, v map[string]string) ([]byte, error) {
			var out bytes.Buffer
			e.out = tableGuard{e, &out, &out}
			err := e.printComposite(v)
			return out.Bytes(), err
		},
	}
	for name, write := range printers {
		for _, r := range runes {
			c := string(r)
			want := map[string]string{
				"value":       "a" + c + "b",
				"a" + c + "b": "key",
				"lines":       "one\ntwo " + c + " three\n",
			}
			out, err := write(&env{output: "yaml"}, want)
			if err != nil {
				t.Errorf("%s %U: %v", name, r, err)
				continue
			}
			if strings.ContainsRune(string(out), r) {
				t.Errorf("%s %U is written as itself:\n%q", name, r, out)
			}
			var got map[string]string
			if err := yaml.Unmarshal(out, &got); err != nil {
				t.Errorf("%s %U: does not read back: %v\n%q", name, r, err, out)
			} else if !maps.Equal(got, want) {
				t.Errorf("%s %U: reads back as %q", name, r, got)
			}
		}
	}
}
