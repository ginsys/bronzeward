package compile

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/contract"
)

// unknownKey is a key no document has.
const unknownKey = "zz-unknown"

// wrap puts leaf at the end of the path down from a document's root: a struct field or a map key
// as a mapping of one entry, a list row as a sequence of one.
func wrap(path []step, leaf any) any {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i].row {
			leaf = []any{leaf}
		} else {
			leaf = map[string]any{path[i].key: leaf}
		}
	}
	return leaf
}

type step struct {
	key string
	row bool
}

// probe is a document of kind and version holding body.
func probe(t *testing.T, kind, version string, body any) []byte {
	t.Helper()
	doc := map[string]any{}
	if m, ok := body.(map[string]any); ok {
		maps.Copy(doc, m)
	}
	if kind == legacyKind {
		// The decoder knows the legacy document by one of four keys.
		if _, ok := doc["machine"]; !ok {
			if _, ok := doc["debug"]; !ok {
				doc["debug"] = nil
			}
		}
	} else {
		doc["kind"], doc["apiVersion"] = kind, version
	}
	b, err := yaml.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// load is the machinery's verdict on a probe: whether it found an unknown key.
func load(t *testing.T, b []byte) (unknown bool, err error) {
	t.Helper()
	_, err = configloader.NewFromBytes(b)
	return err != nil && strings.Contains(err.Error(), "unknown keys found"), err
}

// The data equals what the pinned machinery decodes, in both directions, at every struct and map
// node of every document: a key the data lacks is one the machinery refuses, and a key the data
// holds is one it does not.
func TestDecodeDataMatchesThePinnedMachinery(t *testing.T) {
	version, _, err := Machinery()
	if err != nil {
		t.Fatal(err)
	}
	minor, ok := contract.Minor(version)
	d, held := DecodeData[minor]
	if !ok || !held {
		t.Skipf("no data for the pinned module's minor %q", minor)
	}
	nodes, keys := 0, 0
	for _, kind := range slices.Sorted(maps.Keys(d)) {
		for apiVersion, root := range d[kind] {
			if kind == legacyKind {
				apiVersion = "v1alpha1"
			}
			// Below a type with its own unmarshaler the machinery refuses a probe at the value's
			// form, before its unknown-key check: there the probe need only be refused.
			var visit func(s *Shape, path []step, own bool)
			visit = func(s *Shape, path []step, own bool) {
				own = own || s.Custom
				switch s.Kind {
				case ShapeList:
					visit(s.Elem, append(slices.Clip(path), step{row: true}), own)
					return
				case ShapeMap:
					visit(s.Elem, append(slices.Clip(path), step{key: "1"}), own)
					return
				case ShapeStruct:
				default:
					return
				}
				nodes++
				b := probe(t, kind, apiVersion, wrap(path, map[string]any{unknownKey: nil}))
				if unknown, err := load(t, b); !unknown && (!own || err == nil) {
					t.Errorf("%s: the machinery takes an unknown key: %v\n%s", kind, err, b)
				}
				places, err := undecodable(d, nil, b)
				if err != nil || len(places) != 1 || places[0].path.Pointer[len(places[0].path.Pointer)-1] != unknownKey {
					t.Errorf("%s: the check reports %q (%v), want the unknown key alone\n%s", kind, shown(places), err, b)
				}
				for _, key := range slices.Sorted(maps.Keys(s.Fields)) {
					keys++
					next := append(slices.Clip(path), step{key: key})
					b := probe(t, kind, apiVersion, wrap(next, nil))
					if kind != legacyKind && (key == "kind" || key == "apiVersion") && len(path) == 0 {
						b = probe(t, kind, apiVersion, map[string]any{})
					}
					if unknown, err := load(t, b); unknown {
						t.Errorf("%s: the machinery does not know %s: %v\n%s", kind, key, err, b)
					}
					if places, err := undecodable(d, nil, b); err != nil || len(places) != 0 {
						t.Errorf("%s: the check refuses the known %s: %q (%v)", kind, key, shown(places), err)
					}
					visit(s.Fields[key], next, own)
				}
			}
			visit(root, nil, false)
		}
	}
	// Control: the walk reached the documents and their nested nodes.
	if nodes < len(d) || keys < 500 {
		t.Fatalf("probed %d struct nodes and %d keys of %d documents", nodes, keys, len(d))
	}
	t.Logf("probed %d struct nodes and %d keys of %d documents", nodes, keys, len(d))
}

// The check refuses nothing of what the pinned generator itself writes.
func TestUndecodableTakesTheGeneratedStream(t *testing.T) {
	places, err := undecodable(DecodeData["v1.14"], nil, generatedStream(t))
	if err != nil || len(places) != 0 {
		t.Fatalf("got %q (%v)", shown(places), err)
	}
	// Control: the same stream with one unknown field is refused.
	b := append(generatedStream(t), []byte("---\napiVersion: v1alpha1\nkind: SysctlConfig\nzz: 1\n")...)
	if places, err := undecodable(DecodeData["v1.14"], nil, b); err != nil || len(places) != 1 {
		t.Fatalf("the control: got %q (%v)", shown(places), err)
	}
}
