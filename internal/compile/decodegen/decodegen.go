// Package decodegen makes a contract's decode data (compile.Documents) from the pinned machinery
// module: the kinds in its own registry, and for each the type its decoder walks for unknown keys.
// Only its command (decodedata) and tests import it, so the server does not link it.
package decodegen

import (
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	_ "unsafe" // go:linkname

	"github.com/siderolabs/talos/pkg/machinery/config/config"
	_ "github.com/siderolabs/talos/pkg/machinery/config/configloader" // registers every document
	"go.yaml.in/yaml/v4"

	"github.com/ginsys/bronzeward/internal/compile"
)

// The registry is internal to the module and no public call lists its kinds. These two names are
// what the decoder looks a document up in; a rename upstream fails the link.

//go:linkname registryKinds github.com/siderolabs/talos/pkg/machinery/config/internal/registry.Kinds
func registryKinds() []string

//go:linkname registryNew github.com/siderolabs/talos/pkg/machinery/config/internal/registry.New
func registryNew(kind, version string) (config.Document, error)

// versions are the apiVersions tried for a kind: the registry lists none. A test fails when the
// module's registrations name another.
var versions = []string{"v1alpha1"}

// legacyKind is the legacy machine configuration's registration, which takes any version.
const legacyKind = "v1alpha1"

// Generate is the data of the pinned module, as the bytes of its file.
func Generate() ([]byte, error) {
	docs := compile.Documents{}
	for _, kind := range registryKinds() {
		try := versions
		if kind == legacyKind {
			try = []string{""}
		}
		got := map[string]*compile.Shape{}
		for _, v := range try {
			doc, err := registryNew(kind, v)
			if err != nil {
				continue
			}
			s, err := shapeOf(reflect.TypeOf(doc), map[reflect.Type]bool{})
			if err != nil {
				return nil, fmt.Errorf("%s: %w", kind, err)
			}
			got[v] = s
		}
		if len(got) == 0 {
			return nil, fmt.Errorf("%s answers none of the versions %q", kind, versions)
		}
		docs[kind] = got
	}
	b, err := json.MarshalIndent(docs, "", " ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

type obsoleteUnmarshaler interface {
	UnmarshalYAML(unmarshal func(any) error) error
}

// custom reports whether t or its pointer has its own YAML unmarshaler, as xyaml does.
func custom(t reflect.Type) bool {
	p := reflect.PointerTo(t)
	current, obsolete := reflect.TypeFor[yaml.Unmarshaler](), reflect.TypeFor[obsoleteUnmarshaler]()
	return t.Implements(current) || p.Implements(current) || t.Implements(obsolete) || p.Implements(obsolete)
}

// shapeOf is t as xyaml's internalCheckUnknownKeys walks it.
func shapeOf(t reflect.Type, open map[reflect.Type]bool) (*compile.Shape, error) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == reflect.TypeFor[any]() {
		return &compile.Shape{Kind: compile.ShapeAny}, nil
	}
	s := &compile.Shape{Kind: compile.ShapeScalar, Custom: custom(t)}
	// A struct read from a string (an address, a CEL expression) is a scalar in a document. xyaml
	// would walk its unexported fields for a mapping, which no encoder writes; the expression's
	// types also hold themselves.
	if !s.Custom && t.Kind() == reflect.Struct && reflect.PointerTo(t).Implements(reflect.TypeFor[encoding.TextUnmarshaler]()) {
		return s, nil
	}
	if open[t] {
		return nil, fmt.Errorf("type %s holds itself", t)
	}
	open[t] = true
	defer delete(open, t)
	elem := func(of reflect.Type) (err error) {
		s.Elem, err = shapeOf(of, open)
		return err
	}
	switch t.Kind() {
	case reflect.Map:
		s.Kind = compile.ShapeMap
		return s, elem(t.Elem())
	case reflect.Slice:
		s.Kind = compile.ShapeList
		return s, elem(t.Elem())
	case reflect.Struct:
		keys, inline := structKeys(t)
		if inline != nil {
			s.Kind = compile.ShapeMap
			return s, elem(inline.Elem())
		}
		s.Kind, s.Fields = compile.ShapeStruct, map[string]*compile.Shape{}
		for key, index := range keys {
			f, err := shapeOf(t.FieldByIndex(index).Type, open)
			if err != nil {
				return nil, err
			}
			s.Fields[key] = f
		}
	}
	return s, nil
}

// structKeys is xyaml's structKeys: a struct's YAML keys, or the inlined map that takes any key.
func structKeys(t reflect.Type) (map[string][]int, reflect.Type) {
	keys := map[string][]int{}
	for _, f := range reflect.VisibleFields(t) {
		tag := f.Tag.Get("yaml")
		switch tag {
		case "":
			keys[strings.ToLower(f.Name)] = f.Index
			continue
		case "-":
			continue
		}
		name, options, found := strings.Cut(tag, ",")
		if found {
			for o := range strings.SplitSeq(options, ",") {
				if o == "inline" && f.Type.Kind() == reflect.Map {
					return nil, f.Type
				}
			}
		}
		if name != "" {
			keys[name] = f.Index
		}
	}
	return keys, nil
}
