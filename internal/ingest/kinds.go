package ingest

import (
	"bytes"
	"errors"
	"fmt"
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

// volumeKind is the kind the save refuses (compilation.md §2.3 step 2): its file names can be secret, which
// the library redacts by renaming the key, never as a value, and a reference stands at a value only.
const volumeKind = "InlineDataVolumeConfig"

const volumeKindDetail = "Bronzeward does not take a document of kind " + volumeKind + ": its file names can be secret, " +
	"and Bronzeward cannot hold a file name as a secret. Take the document out, or leave the machine that needs it out of Bronzeward"

// volumeKindDocs is every document ("doc[n]") of that kind, read as the machinery decodes it (through an alias, a
// binary tag or a merge key) and also as written: the machinery drops a document of a kind and a name by the text
// of its keys, before it decodes the kind, so a tag that does not fit hides neither the key nor the kind.
func volumeKindDocs(docs []*yaml.Node) []string {
	var out []string
	for i, d := range docs {
		var h struct {
			Kind string `yaml:"kind"`
		}
		written := &yaml.Node{}
		if r := deref(root(d)); r != nil && r.Kind == yaml.MappingNode && mappingValue(r, "kind") != nil {
			written = deref(mappingValue(r, "kind"))
			_ = written.Decode(&h.Kind)
		} else {
			_ = d.Decode(&h)
		}
		if h.Kind == volumeKind || written.Value == volumeKind {
			out = append(out, fmt.Sprintf("doc[%d]", i))
		}
	}
	return out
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
