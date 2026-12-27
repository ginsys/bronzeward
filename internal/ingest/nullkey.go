package ingest

import (
	"fmt"

	"go.yaml.in/yaml/v3"
)

// The library takes a mapping with a null key and drops the entry without a word: of a map with one value
// type, at the top of a free-form one, in a newer document (compilation.md §2.3). Where it refuses such a key
// instead, nothing here is asked. What counts is the key in the text as it is stored: a bare `?` is written
// there as an empty string and its entry reaches the result, but not under an anchor too long for the writer.

// NullKeys is every document ("doc[n]") of the stream that has such a key, and what a person is told, with
// the lines of the keys in the stored text. patch says the stream is loaded as a patch, its delete directives
// read; the import base is not. An error is the parser's refusal.
func (r Resolved) NullKeys(patch bool) (docs []string, message string, err error) {
	// The stored text, not the resolved one: a value placed in it can move the lines.
	stored, err := parseStream(r.stored)
	if err != nil {
		return nil, "", err
	}
	return nullKeys(stored, patch)
}

// nullKeys is NullKeys of the stream docs, at the lines of docs.
func nullKeys(docs []*yaml.Node, patch bool) (paths []string, message string, err error) {
	var lines []int
	for i, d := range docs {
		var found []int
		if nullKeyLines(d, d, patch, &found); len(found) == 0 {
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
		if nullKeyLines(d, stored[0], patch, &found); len(found) > 0 {
			paths = append(paths, fmt.Sprintf("doc[%d]", i))
			lines = append(lines, found...)
		}
	}
	if len(paths) == 0 {
		return nil, "", nil
	}
	return paths, "Talos would drop an entry whose key is null: " + inQuotes(lines, "key"), nil
}

// nullKeyLines appends the lines in w of the mapping keys that are null in s, one written through an alias
// included. w and s are one document: w gives the lines and s the keys. An alias is not followed otherwise:
// its anchor's node is under w too.
func nullKeyLines(w, s *yaml.Node, patch bool, lines *[]int) {
	for i, c := range w.Content {
		if w.Kind == yaml.MappingNode && i%2 == 0 {
			if k := deref(s.Content[i]); k != nil && k.Tag == "!!null" && !(patch && deleted(w.Content[i+1])) {
				*lines = append(*lines, c.Line)
			}
		}
		nullKeyLines(c, s.Content[i], patch, lines)
	}
}

// deleted reports whether the library takes v out of the text before it reads any data, and so its key with
// it: a delete directive (`$patch: delete`, the word written out, not aliased and not a reference), or a
// mapping or list of nothing but such. The entry is then no data that could be lost.
func deleted(v *yaml.Node) bool {
	switch v.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(v.Content); i += 2 {
			if k, x := v.Content[i], v.Content[i+1]; k.Value == "$patch" && x.Kind == yaml.ScalarNode && x.Tag != refTag && x.Value == "delete" {
				return true
			}
		}
		for i := 1; i < len(v.Content); i += 2 {
			if !deleted(v.Content[i]) {
				return false
			}
		}
		return len(v.Content) > 0
	case yaml.SequenceNode:
		for _, c := range v.Content {
			if !deleted(c) {
				return false
			}
		}
		return len(v.Content) > 0
	}
	return false
}
