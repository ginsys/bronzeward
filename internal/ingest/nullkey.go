package ingest

import (
	"fmt"
	"slices"

	"go.yaml.in/yaml/v3"
)

// The library takes a mapping with a null key and drops the entry without a word: of a map with one value
// type, at the top of a free-form one, in a newer document (compilation.md §2.3). Where it refuses such a key
// instead, nothing here is asked. What counts is the key in the text as it is stored: a bare `?` is written
// there as an empty string and its entry reaches the result, but not under an anchor too long for the writer.

// NullKeys is every document ("doc[n]") of the stream that has such a key, and what a person is told, with
// the lines of the keys in the stored text.
func (r Resolved) NullKeys() (docs []string, message string) {
	return slices.Clone(r.nullDocs), r.nullSays
}

// writtenNullKeys is nullKeys of a stream that is not stored yet: the keys as the stored text will have them,
// at the lines of the text as written.
func writtenNullKeys(docs []*yaml.Node) (paths []string, message string, err error) {
	// One document at a time, and only one with a null key: writing a stream drops its empty documents, which
	// would move the others.
	stored := slices.Clone(docs)
	for i, d := range docs {
		var lines []int
		if nullKeyLines(d, d, &lines); len(lines) == 0 {
			continue
		}
		b, err := encodeStream([]*yaml.Node{d})
		if err != nil {
			return nil, "", err
		}
		written, err := parseStream(b)
		if err != nil {
			return nil, "", err
		}
		stored[i] = written[0]
	}
	paths, message = nullKeys(docs, stored)
	return paths, message, nil
}

// nullKeys takes one stream twice: written gives the lines and stored the keys.
func nullKeys(written, stored []*yaml.Node) (paths []string, message string) {
	var lines []int
	for i, d := range written {
		before := len(lines)
		nullKeyLines(d, stored[i], &lines)
		if len(lines) > before {
			paths = append(paths, fmt.Sprintf("doc[%d]", i))
		}
	}
	if len(paths) == 0 {
		return nil, ""
	}
	return paths, "Talos would drop an entry whose key is null: " + inQuotes(lines, "key")
}

// nullKeyLines appends the lines in w of the mapping keys that are null in s, one written through an alias
// included. An alias is not followed otherwise: its anchor's node is under w too.
func nullKeyLines(w, s *yaml.Node, lines *[]int) {
	for i, c := range w.Content {
		if w.Kind == yaml.MappingNode && i%2 == 0 {
			if k := deref(s.Content[i]); k != nil && k.Tag == "!!null" && !deletes(w.Content[i+1]) {
				*lines = append(*lines, c.Line)
			}
		}
		nullKeyLines(c, s.Content[i], lines)
	}
}

// deletes reports whether v is a delete directive. It is no entry: the library removes the entry of the key's
// text, a null key's too.
func deletes(v *yaml.Node) bool {
	m := deref(v)
	if m == nil || m.Kind != yaml.MappingNode {
		return false
	}
	op := deref(mappingValue(m, "$patch"))
	return op != nil && op.Value == "delete"
}
