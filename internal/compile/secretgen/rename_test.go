package secretgen

import (
	"reflect"
	"regexp"
	"slices"
	"testing"
	_ "unsafe" // go:linkname

	"github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/config/encoder"
)

// As in decodegen: no public call lists the registry's kinds.

//go:linkname registryKinds github.com/siderolabs/talos/pkg/machinery/config/internal/registry.Kinds
func registryKinds() []string

//go:linkname registryNew github.com/siderolabs/talos/pkg/machinery/config/internal/registry.New
func registryNew(kind, version string) (config.Document, error)

// The compiler redacts a value and never a mapping key. The library renames a key in one kind, the volume whose
// file names can be secret, which the save refuses (compilation.md §2.3 step 2). Another such kind fails here.
func TestOnlyTheRefusedVolumeRenamesAKey(t *testing.T) {
	key := regexp.MustCompile(`(?m)^[ -]*[^ ]+:(?: |$)`)
	keys := func(d config.Document) []string {
		b, err := encoder.NewEncoder(d, encoder.WithComments(encoder.CommentsDisabled)).Encode()
		out := key.FindAllString(string(b), -1)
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
