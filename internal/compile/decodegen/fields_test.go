package decodegen

import (
	"encoding"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/compile"
)

// missingKeys walks a document type beside its shape and lists the fields the type declares that the
// shape has no key for, counting the fields it looked at. It reads the types on its own, field by
// field, so that it does not repeat a mistake of shapeOf: a dropped key would have publication
// refuse a field the node decodes, and nothing else compares the data with the declared fields.
func missingKeys(t reflect.Type, s *compile.Shape, at string, seen *int) []string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if s.Kind == compile.ShapeAny {
		return nil
	}
	switch t.Kind() {
	case reflect.Slice, reflect.Map:
		if s.Elem == nil {
			// A list or map type read by its own unmarshaler alone keeps an element shape too.
			return []string{at + " (no element shape)"}
		}
		return missingKeys(t.Elem(), s.Elem, at+"[]", seen)
	case reflect.Struct:
	default:
		return nil
	}
	if s.Kind == compile.ShapeScalar && reflect.PointerTo(t).Implements(reflect.TypeFor[encoding.TextUnmarshaler]()) {
		return nil
	}
	if s.Kind == compile.ShapeMap {
		return nil // an inlined map takes every key
	}
	var missing []string
	for i := range t.NumField() {
		f := t.Field(i)
		name, options, _ := strings.Cut(f.Tag.Get("yaml"), ",")
		embedded := strings.Contains(options, "inline") || f.Anonymous && name == ""
		if name == "-" || !f.IsExported() && !f.Anonymous {
			continue
		}
		if embedded {
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				missing = append(missing, missingKeys(ft, s, at, seen)...)
			}
			continue
		}
		if name == "" {
			name = strings.ToLower(f.Name)
		}
		*seen++
		next := s.Fields[name]
		if next == nil {
			missing = append(missing, at+"."+name)
			continue
		}
		missing = append(missing, missingKeys(f.Type, next, at+"."+name, seen)...)
	}
	return missing
}

// Every field the pinned module's document types declare is a key of the data.
func TestEveryDeclaredFieldIsAKey(t *testing.T) {
	b, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	var docs compile.Documents
	if err := json.Unmarshal(b, &docs); err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, kind := range slices.Sorted(maps.Keys(docs)) {
		for version, shape := range docs[kind] {
			if kind == legacyKind {
				version = ""
			}
			doc, err := registryNew(kind, version)
			if err != nil {
				t.Fatal(err)
			}
			if m := missingKeys(reflect.TypeOf(doc), shape, kind, &seen); len(m) != 0 {
				t.Errorf("fields with no key: %q", m)
			}
		}
	}
	// Control: the walk reached the fields, and reports one taken out of a nested struct.
	if seen < 500 {
		t.Fatalf("the walk saw %d fields", seen)
	}
	rings := docs["EthernetConfig"]["v1alpha1"].Fields["rings"]
	delete(rings.Fields, "cqe-size")
	doc, err := registryNew("EthernetConfig", "v1alpha1")
	if err != nil {
		t.Fatal(err)
	}
	if m := missingKeys(reflect.TypeOf(doc), docs["EthernetConfig"]["v1alpha1"], "EthernetConfig", &seen); !slices.Equal(m, []string{"EthernetConfig.rings.cqe-size"}) {
		t.Fatalf("the control: %q", m)
	}
}
