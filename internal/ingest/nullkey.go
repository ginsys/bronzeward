package ingest

import (
	"fmt"
	"slices"

	"go.yaml.in/yaml/v3"
)

// The library takes a mapping with a null key and drops the entry without a word: of a map with one value
// type, at the top of a free-form one, in a newer document (compilation.md §2.3). Where it refuses such a key
// instead, nothing here is asked. A key written as nothing (a bare `?`) is stored as an empty string, and its
// entry reaches the result.

// NullKeys is every document ("doc[n]") of the stream that has such a key, and what a person is told, with
// the lines of the keys in the stored text.
func (r Resolved) NullKeys() (docs []string, message string) {
	return slices.Clone(r.nullDocs), r.nullSays
}

func nullKeys(docs []*yaml.Node) (paths []string, message string) {
	var lines []int
	for i, d := range docs {
		before := len(lines)
		nullKeyLines(d, &lines)
		if len(lines) > before {
			paths = append(paths, fmt.Sprintf("doc[%d]", i))
		}
	}
	if len(paths) == 0 {
		return nil, ""
	}
	return paths, "Talos would drop an entry whose key is null: " + inQuotes(lines, "key")
}

// nullKeyLines appends the lines of the mapping keys under n that are null, one written through an alias
// included. An alias is not followed otherwise: its anchor's node is under n too.
func nullKeyLines(n *yaml.Node, lines *[]int) {
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 {
			// A style means a written tag or quotes, which are stored as they are and dropped.
			if k := deref(c); k != nil && k.Tag == "!!null" && (k.Value != "" || k.Style != 0) {
				*lines = append(*lines, c.Line)
			}
		}
		nullKeyLines(c, lines)
	}
}
