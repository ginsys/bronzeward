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
		if mergesNonString(&doc) {
			out = append(out, fmt.Sprintf("doc[%d]", i))
		}
	}
}

// mergesNonString reports such a mapping at or under n. An alias's target is read where it is written.
func mergesNonString(n *yamlv4.Node) bool {
	if n.Kind == yamlv4.MappingNode {
		if merges, nonString := mergedKeys(n, map[*yamlv4.Node]bool{}); merges && nonString {
			return true
		}
	}
	for _, c := range n.Content {
		if mergesNonString(c) {
			return true
		}
	}
	return false
}

// mergedKeys reports whether the mapping n has a merge key, and whether it or a mapping it merges holds a
// key that is not a plain string.
func mergedKeys(n *yamlv4.Node, seen map[*yamlv4.Node]bool) (merges, nonString bool) {
	if seen[n] {
		return false, false
	}
	seen[n] = true
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, value := unalias(n.Content[i]), unalias(n.Content[i+1])
		if key.Kind != yamlv4.ScalarNode || key.ShortTag() != "!!merge" {
			nonString = nonString || key.Kind != yamlv4.ScalarNode || key.ShortTag() != "!!str"
			continue
		}
		merges = true
		from := []*yamlv4.Node{value}
		if value.Kind == yamlv4.SequenceNode {
			from = value.Content
		}
		for _, m := range from {
			if m = unalias(m); m.Kind == yamlv4.MappingNode {
				_, other := mergedKeys(m, seen)
				nonString = nonString || other
			}
		}
	}
	return merges, nonString
}

func unalias(n *yamlv4.Node) *yamlv4.Node {
	if n.Kind == yamlv4.AliasNode && n.Alias != nil {
		return n.Alias
	}
	return n
}
