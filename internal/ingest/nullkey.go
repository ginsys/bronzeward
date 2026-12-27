package ingest

import (
	"fmt"
	"slices"

	"go.yaml.in/yaml/v3"
)

// The library takes a mapping with a null key and drops the entry without a word: of a map with one value
// type, at the top of a free-form one, in a newer document (compilation.md §2.3). Under a delete directive it
// reads the key's text as a path instead. Where it refuses such a key, nothing here is asked. What counts is
// the key in the text as it is stored: a bare `?` is written there as an empty string and its entry reaches
// the result, but not under an anchor too long for the writer.

// NullKeys is every document ("doc[n]") of the stream that has such a key, and what a person is told, with
// the lines of the keys in the stored text.
func (r Resolved) NullKeys() (docs []string, message string) {
	return slices.Clone(r.nullDocs), r.nullSays
}

// nullKeys is NullKeys of the stream docs, at the lines of docs.
func nullKeys(docs []*yaml.Node) (paths []string, message string, err error) {
	var lines []int
	for i, d := range docs {
		var found []int
		if nullKeyLines(d, d, &found); len(found) == 0 {
			continue
		}
		// Written alone: writing a stream drops its empty documents, which would move the others.
		b, err := encodeStream([]*yaml.Node{d})
		if err != nil {
			return nil, "", err
		}
		stored, err := parseStream(b)
		if err != nil {
			return nil, "", err
		}
		found = found[:0]
		if nullKeyLines(d, stored[0], &found); len(found) > 0 {
			paths = append(paths, fmt.Sprintf("doc[%d]", i))
			lines = append(lines, found...)
		}
	}
	if len(paths) == 0 {
		return nil, "", nil
	}
	return paths, "A key is null, and Talos drops or misreads such an entry: " + inQuotes(lines, "key"), nil
}

// nullKeyLines appends the lines in w of the mapping keys that are null in s, one written through an alias
// included. w and s are one document: w gives the lines and s the keys. An alias is not followed otherwise:
// its anchor's node is under w too.
func nullKeyLines(w, s *yaml.Node, lines *[]int) {
	for i, c := range w.Content {
		if w.Kind == yaml.MappingNode && i%2 == 0 {
			if k := deref(s.Content[i]); k != nil && k.Tag == "!!null" {
				*lines = append(*lines, c.Line)
			}
		}
		nullKeyLines(c, s.Content[i], lines)
	}
}
