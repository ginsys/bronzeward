package ingest

import (
	"reflect"
	"runtime"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// persistence-api.md §3.7 "Secrets": the text of a reference refuses a typed value in every form
// that YAML gives it, and the value beside it that only looks alike is taken, or refused for its
// shape alone. !!binary IWJ3cmVmIGE= is "!bwref a", YndyZWYgYQ== is "bwref a".
func TestTypeRefusesReferenceForms(t *testing.T) {
	list := []string{"machine", "pods"} // a list is one setting, and takes any block
	for name, tc := range map[string]struct {
		value, like string
		likeFault   TypedFault
	}{
		"a tag":                     {`[{k: !bwref a}]`, `[{k: bwref a}]`, ""},
		"single quoted":             {`[{k: '!bwref a'}]`, `[{k: 'bwref a'}]`, ""},
		"an escape":                 {`[{k: "\x21bwref a"}]`, `[{k: "\x41bwref a"}]`, ""},
		"a literal block":           {"- k: |\n    !bwref a\n", "- k: |\n    bwref a\n", ""},
		"a folded block":            {"- k: >\n    !bwref a\n", "- k: >\n    bwref a\n", ""},
		"binary":                    {`[{k: !!binary IWJ3cmVmIGE=}]`, `[{k: !!binary YndyZWYgYQ==}]`, ""},
		"a string tag":              {`[{k: !!str "!bwref a"}]`, `[{k: !!str "bwref a"}]`, ""},
		"an alias of a tag":         {`[{k: &a !bwref a, l: *a}]`, `[{k: &a a, l: *a}]`, TypedNotASetting},
		"an alias of binary":        {`[{k: &a !!binary IWJ3cmVmIGE=, l: *a}]`, `[{k: &a a, l: *a}]`, TypedNotASetting},
		"a mapping key":             {`[{'!bwref a': x}]`, `[{'bwref a': x}]`, ""},
		"a merge":                   {`[{<<: {k: !bwref a}}]`, `[{<<: {k: a}}]`, TypedNotASetting},
		"a list of merges":          {`[{<<: [{k: '!bwref a'}]}]`, `[{<<: [{k: a}]}]`, TypedNotASetting},
		"an embedded document":      {"- k: |\n    l: !bwref a\n", "- k: |\n    l: a\n", ""},
		"embedded in embedded":      {"- k: |\n    l: |\n      m: !bwref a\n", "- k: |\n    l: |\n      m: a\n", ""},
		"a second document":         {"a\n---\n!bwref a", "a\n---\nb", TypedNotASetting},
		"an escape in a second one": {"a\n---\n\"\\x21bwref a\"", "a\n---\n\"a\"", TypedNotASetting},
		"a comment is no value":     {`[{k: '!bwref a'}] # b`, `[{k: a}] # !bwref a`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			for _, c := range []struct {
				value string
				want  TypedFault
			}{{tc.value, TypedSecret}, {tc.like, tc.likeFault}} {
				got, err := Type(Unresolved{s: &c.value}, "", list, func([]byte) (string, error) { return "", nil })
				if err != nil || got.Fault != c.want {
					t.Errorf("%q: fault %q, %v; want %q", c.value, got.Fault, err, c.want)
				}
			}
		})
	}
}

// persistence-api.md §3.7 "Refusals of a write": what is no setting answers so before a value that
// no parser takes, and a "$patch" key is one also as an alias.
func TestTypeNotASettingFirst(t *testing.T) {
	list := []string{"machine", "pods"}
	for name, tc := range map[string]struct {
		value string
		path  []string
		want  TypedFault
	}{
		"a name of the document":    {"[unclosed", []string{"version"}, TypedNotASetting},
		"a step that patches":       {"[unclosed", []string{"machine", "$patch"}, TypedNotASetting},
		"nothing, at a name":        {"# only", []string{"version"}, TypedNotASetting},
		"a setting":                 {"[unclosed", list, TypedNotDecodable},
		"a reference, then no YAML": {"!bwref a\n---\n[unclosed", list, TypedSecret},
		"a secret path, then none":  {"abc\n---\n[unclosed", []string{"machine", "token"}, TypedSecret},
		"two documents, then none":  {"a\n---\nb\n---\n[unclosed", list, TypedNotASetting},
		"one document, then none":   {"a\n---\n[unclosed", list, TypedNotDecodable},
		"a secret path, later":      {"null\n---\nabc", []string{"machine", "token"}, TypedSecret},
		"a secret key, later":       {"a\n---\n{reg.example.test: {auth: {password: x}}}", []string{"machine", "registries", "config"}, TypedSecret},
		"a block of nulls":          {"{a: null, b: ~}", []string{"machine", "env"}, ""},
		"an alias of a null":        {"{a: &n null, b: *n}", []string{"machine", "env"}, TypedNotASetting},
		"an anchor nothing names":   {"{a: &n null}", []string{"machine", "env"}, ""},
		"a block with a value":      {"{a: null, b: x}", []string{"machine", "env"}, TypedNotASetting},
		"an alias of $patch":        {`[{k: &a $patch}, {*a : delete}]`, list, TypedNotASetting},
	} {
		got, err := Type(Unresolved{s: &tc.value}, "", tc.path, func([]byte) (string, error) { return "", nil })
		if err != nil || got.Fault != tc.want {
			t.Errorf("%s: fault %q, %v; want %q", name, got.Fault, err, tc.want)
		}
	}
}

// persistence-api.md §3.7: an alias can make a few typed bytes stand for a value of any size, so the
// write refuses it before it writes the value out.
func TestTypeRefusesAliases(t *testing.T) {
	for name, value := range map[string]string{
		"a long text many times": "[&a " + strings.Repeat("x", 4096) + strings.Repeat(", *a", 1000) + "]",
		"one alias":              "[&a x, *a]",
		"a value that holds it":  "&a [*a]",
		"in a later document":    "a\n---\n[&a x, *a]",
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		got, err := Type(Unresolved{s: &value}, "", []string{"machine", "certSANs"}, func([]byte) (string, error) { return "", nil })
		runtime.ReadMemStats(&after)
		if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; err != nil || got.Fault != TypedNotASetting || mb > 16 {
			t.Errorf("%s: fault %q, %v, %d MB", name, got.Fault, err, mb)
		}
	}
}

// §3.7: a value whose list items stand over the bound of a text answers so, and is not searched for
// secrets: the one with a password gets the same answer.
func TestTypeRefusesAValueOverTheBound(t *testing.T) {
	long := []string{"machine", "kubelet", "extraConfig", strings.Repeat("k", 1000)}
	items := strings.Repeat("a, ", 5000) + "a"
	for name, c := range map[string]struct {
		value string
		want  TypedFault
	}{
		"a few items":               {"[a, a]", ""},
		"many items":                {"[" + items + "]", TypedTooLarge},
		"many items and a password": {"[{auth: {password: x}}, " + items + "]", TypedTooLarge},
		"many items in a block":     {"{a: [" + items + "]}", TypedNotASetting},
	} {
		loads := 0
		machineryLoaded = func() { loads++ }
		got, err := Type(Unresolved{s: &c.value}, "", long, func([]byte) (string, error) { return "", nil })
		machineryLoaded = nil
		if err != nil || got.Fault != c.want || got.Text != "" && c.want != "" || got.Reason != "" {
			t.Errorf("%s: fault %q, reason %q, %v; want %q", name, got.Fault, got.Reason, err, c.want)
		}
		if (loads == 0) != (c.want == TypedTooLarge) && c.want != TypedNotASetting {
			t.Errorf("%s: the secret search loaded the machinery %d times", name, loads)
		}
	}
}

// §3.7: extraction reads the first 16 documents of a value, so that one of thousands costs the write
// no more.
func TestTypeSecretInALaterDocument(t *testing.T) {
	for documents, want := range map[int]TypedFault{16: TypedSecret, 17: TypedNotASetting} {
		value := strings.Repeat("a\n---\n", documents-1) + "{reg.example.test: {auth: {password: x}}}"
		got, err := Type(Unresolved{s: &value}, "", []string{"machine", "registries", "config"}, func([]byte) (string, error) { return "", nil })
		if err != nil || got.Fault != want {
			t.Errorf("secret in document %d: fault %q, %v; want %q", documents, got.Fault, err, want)
		}
	}
}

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
