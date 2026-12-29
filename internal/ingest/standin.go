package ingest

import "go.yaml.in/yaml/v3"

// StandIns is Resolve with a stand-in string in place of each reference's value (compilation.md
// §6.2): standIn gives the string for a declared name, placed as it is, with no encoding applied,
// and an alias of the node gives it too. It takes no value, so it can open no key.
func StandIns(s Sanitized, standIn func(name string, r Reference) string) (Resolved, error) {
	return resolveWith(s, func(name string, r Reference, _ Path, _ *yaml.Node) (*yaml.Node, error) {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: standIn(name, r)}, nil
	}, nil, nil, false) // no value, and s may be a text the server made, larger than a stored one
}
