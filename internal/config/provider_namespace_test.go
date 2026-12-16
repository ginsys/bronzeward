package config

import (
	"strings"
	"testing"
)

func loadWithNamespace(line string) (Config, error) {
	return Load(strings.NewReader(base + authBlock + providerBlock + line + ingestionBlock))
}

// provider.namespace names the OpenBao namespace every request is sent in. An absent key is the
// default; an explicit empty string is the root namespace (ginsys/bronzeward#1450).
func TestProviderNamespaceDefaultsAndExplicitValues(t *testing.T) {
	for name, c := range map[string]struct{ line, want string }{
		"absent":           {"", DefaultNamespace},
		"explicit":         {"  namespace: ops\n", "ops"},
		"nested":           {"  namespace: ops/bronzeward\n", "ops/bronzeward"},
		"quoted":           {"  namespace: \"ops\"\n", "ops"},
		"empty is root":    {"  namespace: \"\"\n", ""},
		"single-quoted":    {"  namespace: ''\n", ""},
		"default spelled":  {"  namespace: bronzeward\n", "bronzeward"},
		"quoted look-like": {"  namespace: \"123\"\n", "123"},
	} {
		got, err := loadWithNamespace(c.line)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if got.Provider.Namespace != c.want {
			t.Errorf("%s: Namespace %q, want %q", name, got.Provider.Namespace, c.want)
		}
	}
	if DefaultNamespace != "bronzeward" {
		t.Fatalf("DefaultNamespace is %q, want bronzeward", DefaultNamespace)
	}
}

// A value the server would read as another path, or that is not a string, is refused at load. A bare
// `namespace:` is refused rather than read as unset, so nobody writes it meaning the root.
func TestProviderNamespaceRefused(t *testing.T) {
	for name, line := range map[string]string{
		"leading slash":   "  namespace: /ops\n",
		"trailing slash":  "  namespace: ops/\n",
		"double slash":    "  namespace: ops//sub\n",
		"dot":             "  namespace: \".\"\n",
		"dot-dot":         "  namespace: \"..\"\n",
		"dot segment":     "  namespace: ops/./sub\n",
		"dot-dot segment": "  namespace: ops/../sub\n",
		"space":           "  namespace: \"a b\"\n",
		"leading space":   "  namespace: \" ops\"\n",
		"tab":             "  namespace: \"a\\tb\"\n",
		"newline":         "  namespace: \"a\\nb\"\n",
		"percent":         "  namespace: \"a%2Fb\"\n",
		"hash":            "  namespace: \"a#b\"\n",
		"question":        "  namespace: \"a?b\"\n",
		"backslash":       "  namespace: 'a\\b'\n",
		"bare key":        "  namespace:\n",
		"null":            "  namespace: null\n",
		"tilde":           "  namespace: ~\n",
		"integer":         "  namespace: 123\n",
		"bool":            "  namespace: true\n",
		"list":            "  namespace: [ops]\n",
		"map":             "  namespace: {a: b}\n",
	} {
		_, err := loadWithNamespace(line)
		if err == nil || !strings.Contains(err.Error(), "provider.namespace") {
			t.Errorf("%s: %v; want an error naming provider.namespace", name, err)
		}
	}
}

// A refusal for the wrong type tells the operator what to write for the root.
func TestProviderNamespaceNullNamesTheRootSpelling(t *testing.T) {
	_, err := loadWithNamespace("  namespace:\n")
	if err == nil || !strings.Contains(err.Error(), `""`) {
		t.Fatalf("%v; want the refusal to say that \"\" is the root namespace", err)
	}
}

// A hand-built Provider has no default applied: its empty Namespace is the root, and a bad one is
// still judged by validate.
func TestProviderValidateJudgesAHandBuiltNamespace(t *testing.T) {
	c, err := Load(strings.NewReader(base + authBlock + providerBlock + ingestionBlock))
	if err != nil {
		t.Fatal(err)
	}
	p := *c.Provider
	p.Namespace = ""
	if err := p.validate(); err != nil {
		t.Fatalf("an empty Namespace is the root: %v", err)
	}
	p.Namespace = "a//b"
	if err := p.validate(); err == nil || !strings.Contains(err.Error(), "provider.namespace") {
		t.Fatalf("%v; want an error naming provider.namespace", err)
	}
}
