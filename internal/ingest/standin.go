package ingest

import "go.yaml.in/yaml/v3"

// StandIns is Resolve with a stand-in string in place of each reference's value (compilation.md
// §6.2): standIn gives the string for a declared name, placed as it is, with no encoding applied,
// and an alias of the node gives it too. It takes no value, so it can open no key. structural says
// that a reference stands at a document's apiVersion, kind or name, by which a patch finds the
// document it is merged into.
func StandIns(s Sanitized, standIn func(name string, r Reference) string) (out Resolved, structural bool, err error) {
	out, err = resolveWith(s, func(name string, r Reference, p Path, _ *yaml.Node) (*yaml.Node, error) {
		if p.Format == "" && len(p.Pointer) == 1 {
			switch p.Pointer[0] {
			case "apiVersion", "kind", "name":
				structural = true
			}
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: standIn(name, r)}, nil
	}, nil, nil)
	return out, structural, err
}
