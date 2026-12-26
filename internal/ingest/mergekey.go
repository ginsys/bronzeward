package ingest

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	// The machinery's own decoder: what it reads as a merge key and as a string is what counts.
	yamlv4 "go.yaml.in/yaml/v4"
)

// MergeKeyMessage is what a person is told with a merge-key refusal, at save and at composition.
const MergeKeyMessage = "a mapping with a merge key (<<) holds, itself or in a mapping it merges, a key that is not a plain string, " +
	"and Talos versions do not agree on the value that wins: write the key in quotes, or write the merged keys out"

// MergeKeyDocs is every document ("doc[n]") of the stream that has a mapping with a merge key and with a
// key that is not a plain string, its own or one it merges (compilation.md §2.3 step 2). The keys are not
// compared with each other. An error is the decoder's, which can quote the stream.
func (r Resolved) MergeKeyDocs() ([]string, error) { return mergeKeyDocs(r.bytes()) }

func mergeKeyDocs(stream []byte) ([]string, error) {
	var out []string
	dec := yamlv4.NewDecoder(bytes.NewReader(stream))
	for i := 0; ; i++ {
		var doc yamlv4.Node
		if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
			return out, nil
		} else if err != nil {
			return nil, err
		}
		if mergesNonString(&doc, map[*yamlv4.Node]bool{}) {
			out = append(out, fmt.Sprintf("doc[%d]", i))
		}
	}
}

// mergesNonString reports such a mapping at or under n. An alias's target is read where it is written.
func mergesNonString(n *yamlv4.Node, known map[*yamlv4.Node]bool) bool {
	if n.Kind == yamlv4.MappingNode {
		for i := 0; i < len(n.Content); i += 2 {
			if isMerge(n.Content[i]) && holdsNonString(n, known) {
				return true
			}
		}
	}
	for _, c := range n.Content {
		if mergesNonString(c, known) {
			return true
		}
	}
	return false
}

// isMerge is the decoder's own test: an alias to a merge key merges nothing.
func isMerge(key *yamlv4.Node) bool {
	return key.Kind == yamlv4.ScalarNode && key.ShortTag() == "!!merge"
}

// holdsNonString reports whether the mapping n, or a mapping it merges, holds a key that is not a plain
// string. known keeps each mapping's answer, so that a chain of merges is walked once.
func holdsNonString(n *yamlv4.Node, known map[*yamlv4.Node]bool) bool {
	if found, ok := known[n]; ok {
		return found
	}
	known[n] = false // for a mapping that merges itself
	found := false
	for i := 0; i+1 < len(n.Content); i += 2 {
		if !isMerge(n.Content[i]) {
			key := unalias(n.Content[i])
			found = found || key.Kind != yamlv4.ScalarNode || key.ShortTag() != "!!str"
			continue
		}
		value := unalias(n.Content[i+1])
		from := []*yamlv4.Node{value}
		if value.Kind == yamlv4.SequenceNode {
			from = value.Content
		}
		for _, m := range from {
			if m = unalias(m); m.Kind == yamlv4.MappingNode {
				found = holdsNonString(m, known) || found
			}
		}
	}
	known[n] = found
	return found
}

func unalias(n *yamlv4.Node) *yamlv4.Node {
	if n.Kind == yamlv4.AliasNode && n.Alias != nil {
		return n.Alias
	}
	return n
}
