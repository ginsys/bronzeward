package secretgen

import (
	"reflect"
	"slices"
	"strconv"
	"testing"
	_ "unsafe" // go:linkname

	"github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/config/encoder"
	"go.yaml.in/yaml/v3"
)

// As in decodegen: no public call lists the registry's kinds.

//go:linkname registryKinds github.com/siderolabs/talos/pkg/machinery/config/internal/registry.Kinds
func registryKinds() []string

//go:linkname registryNew github.com/siderolabs/talos/pkg/machinery/config/internal/registry.New
func registryNew(kind, version string) (config.Document, error)

// The compiler redacts a value and never a mapping key. The library renames a key in one kind, the volume whose
// file names can be secret, which the save refuses (compilation.md §2.3 step 2). Another such kind fails here.
func TestOnlyTheRefusedVolumeRenamesAKey(t *testing.T) {
	// walk lists each mapping key by its whole path and its type, so a key that only moves to another level,
	// or only turns from a number into text, counts too.
	part := func(k *yaml.Node) string { return "." + k.ShortTag() + strconv.Quote(k.Value) }
	var walk func(n *yaml.Node, at string) []string
	walk = func(n *yaml.Node, at string) (out []string) {
		for i, c := range n.Content {
			switch {
			case n.Kind == yaml.MappingNode && i%2 == 0:
				out = append(out, at+part(c))
			case n.Kind == yaml.MappingNode:
				out = append(out, walk(c, at+part(n.Content[i-1]))...)
			case n.Kind == yaml.SequenceNode:
				out = append(out, walk(c, at+"["+strconv.Itoa(i)+"]")...)
			default: // the document node
				out = append(out, walk(c, at)...)
			}
		}
		return out
	}
	keys := func(d config.Document) []string {
		b, err := encoder.NewEncoder(d, encoder.WithComments(encoder.CommentsDisabled)).Encode()
		var n yaml.Node
		if err == nil {
			err = yaml.Unmarshal(b, &n)
		}
		out := walk(&n, "")
		if err != nil || len(out) == 0 {
			t.Fatalf("%s: %d keys, %v", d.Kind(), len(out), err)
		}
		return out
	}
	var renames []string
	for _, kind := range registryKinds() {
		version := "v1alpha1"
		if kind == "v1alpha1" { // the legacy configuration
			version = ""
		}
		for _, off := range []bool{false, true} {
			d, err := registryNew(kind, version)
			if err != nil {
				t.Fatalf("%s: %v", kind, err)
			}
			secret, ok := d.(config.SecretDocument)
			if !ok {
				continue
			}
			f := newFiller()
			f.off, f.free = off, map[string]any{"secret": "a", "list": []any{map[string]any{"secret": "b", keyToken: "c"}}}
			f.fill(reflect.ValueOf(d).Elem(), "", "", 0)
			before := keys(d)
			secret.Redact("REDACTED")
			if !slices.Equal(before, keys(d)) {
				renames = append(renames, kind)
			}
		}
	}
	if !slices.Equal(renames, []string{"InlineDataVolumeConfig"}) {
		t.Errorf("the redaction changes a key of %q, want InlineDataVolumeConfig alone", renames)
	}
}
