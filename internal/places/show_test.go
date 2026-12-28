package places

import (
	"reflect"
	"slices"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// TestSideYAML: what a side shows reads back as what its text says, the last line break included.
func TestSideYAML(t *testing.T) {
	for text, want := range map[string]string{
		"v: a\n":                         "a",
		"v: |\n  a\n":                    "|\n    a\n",
		"v: |-\n  a\n":                   "|-\n    a",
		"v: |+\n  a\n\n":                 "|+\n    a\n\n",
		"v: >\n  a\n":                    ">\n    a\n",
		"v: >+\n  a\n\n":                 ">+\n    a\n\n",
		"v: \"a\\n\"\n":                  "\"a\\n\"",
		"v:\n  - b: |\n      a\n":        "- b: |\n    a\n",
		"v:\n  - b: |\n      a\n  - c\n": "- b: |\n    a\n- c",
	} {
		var doc, back struct{ V yaml.Node }
		if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
			t.Fatal(err)
		}
		got, err := Side{Node: &doc.V}.YAML()
		if err != nil || got != want {
			t.Errorf("%q: got %q, %v, want %q", text, got, err, want)
		}
		var is, was any
		if err := yaml.Unmarshal([]byte(got), &back.V); err != nil {
			t.Fatal(err)
		}
		if doc.V.Decode(&was) != nil || back.V.Decode(&is) != nil || !reflect.DeepEqual(is, was) {
			t.Errorf("%q: %q reads back as %#v, not %#v", text, got, is, was)
		}
	}
}

// TestSideYAMLNull: an alias of an empty null stays a null where the value stands on one line, and a
// null key stays one everywhere.
func TestSideYAMLNull(t *testing.T) {
	for text, want := range map[string]string{
		"a: &n\nv: [*n]\n":      "[null]",
		"a: &n\nv: {k: *n}\n":   "{k: null}",
		"a: &n\nv:\n  - [*n]\n": "- [null]",
		"a: &n\nv: [{k: *n}]\n": "[{k: null}]",
		"a: &n ~\nv: [*n]\n":    "[~]",
		"a: &n ''\nv: [*n]\n":   "['']",
		"a: &n\nv: {k: [*n]}\n": "{k: [null]}",
		"v: [&e , *e, '', x]\n": "[null, null, '', x]",
		"v:\n  ? \n  : x\n":     "null: x",
	} {
		var doc struct{ V yaml.Node }
		if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
			t.Fatal(text, err)
		}
		if got, err := (Side{Node: &doc.V}).YAML(); err != nil || got != want {
			t.Errorf("%q: got %q, %v, want %q", text, got, err, want)
		}
	}
}

// TestAsYAML: every short text reads back, in every style and place.
func TestAsYAML(t *testing.T) {
	values := []string{""}
	for _, a := range []string{"a", " ", "\n", "#", ":", "\t", "\""} {
		for _, b := range []string{"", "a", " ", "\n", "\t", "\n\n"} {
			for _, c := range []string{"", "a", " ", "\n"} {
				values = append(values, a+b+c)
			}
		}
	}
	for _, v := range values {
		for _, style := range []yaml.Style{0, yaml.LiteralStyle, yaml.FoldedStyle, yaml.DoubleQuotedStyle, yaml.SingleQuotedStyle} {
			n := func(v string) *yaml.Node {
				return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v, Style: style}
			}
			list := func(l ...*yaml.Node) *yaml.Node { return &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: l} }
			for _, top := range []*yaml.Node{n(v), list(n("z"), n(v)), list(n(v), n("z"))} {
				var want, back any
				if err := top.Decode(&want); err != nil {
					t.Fatal(err)
				}
				text, err := asYAML(top)
				if err != nil || yaml.Unmarshal([]byte(text), &back) != nil || !reflect.DeepEqual(back, want) {
					t.Errorf("%q in style %d: %q reads back as %#v, not %#v (%v)", v, style, text, back, want, err)
				}
			}
		}
	}
}

// TestKeys: a null and a value have the same key, and what cannot be read as settings has none.
func TestKeys(t *testing.T) {
	const labels = "kind: KubeNodeConfig\nlabels: "
	for text, want := range map[string][]Key{
		labels + "{b: x, a: null}\n":                   {{"KubeNodeConfig", "/labels/a"}, {"KubeNodeConfig", "/labels/b"}},
		labels + "{a: y}\n---\n" + labels + "{a: z}\n": {{"KubeNodeConfig", "/labels/a"}},
		labels + "null\n":                              {{"KubeNodeConfig", "/labels"}},
		labels + "{}\n":                                {{"KubeNodeConfig", "/labels"}},
		labels + "{$patch: replace, a: y}\n":           nil,
		"apiVersion: a\n" + labels + "{a: y}\n---\napiVersion: b\n" + labels + "{a: y}\n": nil,
	} {
		body, err := ingest.Stored(text, ingest.Declarations{})
		if err != nil {
			t.Fatal(err)
		}
		got, err := Keys(Text{Body: body})
		if want == nil && err == nil || want != nil && (err != nil || !slices.Equal(got, want)) {
			t.Errorf("%s: %v, %v, want %v", text, got, err, want)
		}
	}
}

// TestShown: a configuration whose aliases go round is read too, and nothing inside an alias is a key.
func TestShown(t *testing.T) {
	shown := Shown([]byte("machine: &m\n  a: 1\n  b: *m\n---\nkind: X\nname: y\nc: {d: null}\n"))
	var got []string
	for k := range shown {
		got = append(got, k.Document+k.Pointer)
	}
	slices.Sort(got)
	if want := []string{"", "/machine", "/machine/a", "/machine/b", "X/y", "X/y/c", "X/y/c/d", "X/y/kind", "X/y/name"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if Shown([]byte("a: [")) != nil {
		t.Error("a text that does not parse shows keys")
	}
}
