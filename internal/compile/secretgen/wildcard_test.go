package secretgen

import (
	"reflect"
	"testing"
)

// A struct whose field names are the fill's own tokens: the wildcard is decided by where the fill put a
// list row or a map key, never by the text of a token.
type tokenNamed struct {
	Zero  string            `yaml:"0"`
	Key   string            `yaml:"bwkey"`
	Map   map[string]string `yaml:"m"`
	List  []string          `yaml:"l"`
	Inner struct {
		Key string `yaml:"bwkey"`
	} `yaml:"inner"`
}

func TestWildcardFollowsPositions(t *testing.T) {
	f := newFiller()
	var v tokenNamed
	f.fill(reflect.ValueOf(&v).Elem(), "", "", 0)
	for concrete, want := range map[string]string{
		"doc[0]/0":            "/0",
		"doc[0]/bwkey":        "/bwkey",
		"doc[0]/inner/bwkey":  "/inner/bwkey",
		"doc[0]/m/bwkey":      "/m/*",
		"doc[0]/l/0":          "/l/*",
		"doc[0]/m/bwkey/more": "/m/*/more", // a name a marshaller adds below a filled node
	} {
		got, ok := f.wildcard(concrete)
		if !ok || got != want {
			t.Errorf("wildcard(%q) = %q, %v, want %q", concrete, got, ok, want)
		}
	}
	for _, bad := range []string{"", "doc[1]/a", "doc[0]", "other"} {
		if got, ok := f.wildcard(bad); ok {
			t.Errorf("wildcard(%q) = %q, want a refusal", bad, got)
		}
	}
}

// Two positions that write one concrete path cannot be told apart, and the fill says so.
type clash struct {
	A []string `yaml:"x"`
	B struct {
		Zero string `yaml:"0"`
	} `yaml:"x"`
}

func TestFillRefusesAmbiguousPositions(t *testing.T) {
	f := newFiller()
	var v clash
	f.fill(reflect.ValueOf(&v).Elem(), "", "", 0)
	if !f.ambiguous {
		t.Fatal("two fields with one YAML name were not reported as ambiguous")
	}
}
