package ingest

import (
	"bytes"
	"errors"
	"io"
	"slices"

	"go.yaml.in/yaml/v3"
)

// DocumentKinds is the document kinds a machine's stored configuration sets, as the names the kind
// chooser lists (ginsys/bronzeward#1543): the sorted `kind` of every document that has one, and whether
// a document is the legacy configuration: it has no `kind` and one of that configuration's own keys
// (`machine`, `cluster`, `debug`, `persist`). An import stores it beside the machine's
// role, so a read of what the cluster's machines set never parses or shows a document. A document
// that is no mapping, and an empty one, set nothing; a `kind` that is no string sets no kind. It
// refuses nothing: text that does not parse sets nothing.
func DocumentKinds(docs []byte) (kinds []string, legacy bool) {
	dec := yaml.NewDecoder(bytes.NewReader(docs))
	for {
		var doc yaml.Node
		if err := dec.Decode(&doc); err != nil {
			if errors.Is(err, io.EOF) {
				slices.Sort(kinds)
				return slices.Compact(kinds), legacy
			}
			return nil, false
		}
		r := root(&doc)
		if r = deref(r); r == nil || r.Kind != yaml.MappingNode {
			continue
		}
		k := mappingValue(r, "kind")
		switch k = deref(k); {
		case k == nil:
			legacy = legacy || holdsLegacyKey(r)
		case k.Kind == yaml.ScalarNode && k.Tag == "!!str":
			kinds = append(kinds, k.Value)
		}
	}
}

// holdsLegacyKey reports whether a kindless mapping is the legacy configuration: it has one of the
// top-level keys that configuration alone has (`machine`, `cluster`, `debug`, `persist`). The chooser's
// rule is narrower than the decoder's (`compile.documentType` also reads `apiVersion: v1alpha1` with no
// kind as that configuration): a document whose `kind` was removed marks nothing.
func holdsLegacyKey(m *yaml.Node) bool {
	for _, key := range []string{"machine", "cluster", "debug", "persist"} {
		if mappingValue(m, key) != nil {
			return true
		}
	}
	return false
}
