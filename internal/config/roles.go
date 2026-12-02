package config

import (
	"fmt"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/id"
)

// Roles lists, per role, the groups that grant it, each with the scope it grants the role on
// (design §13.7 item 2, persistence-api.md §10.6 "The mapping").
type Roles struct {
	Viewer    []RoleEntry
	Author    []RoleEntry
	Publisher []RoleEntry
	Warden    []RoleEntry
	Admin     []RoleEntry
	// The names the ladder replaced (persistence-api.md §10.3.4, choice §17.62), held only so
	// that validate refuses them by naming the replacement: nothing reads them as a role.
	Approver      yaml.Node
	RecoveryAdmin yaml.Node
}

// RoleEntry maps one identity-provider group to a role on a scope: the whole installation, or the
// named clusters. Exactly one of Installation and Clusters is set; admin takes Installation only.
type RoleEntry struct {
	Group        string
	Installation bool
	Clusters     []string
}

// maxScopeClusters is the most clusters one entry or one stored grant names (persistence-api.md
// §10.6 "Records").
const maxScopeClusters = 256

// UnmarshalYAML reads the five role lists and refuses every shape that is not an entry of §10.6's
// mapping: a group name alone, as every configuration before the scope wrote it, included. Such an
// entry is never read as installation-wide, since that would keep a role the operator never
// scoped. A Node decode does not carry the decoder's known-fields check, so the keys are checked
// here.
func (r *Roles) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("auth.roles must be a mapping of a role to a list of entries (line %d)", n.Line)
	}
	lists := map[string]*[]RoleEntry{"viewer": &r.Viewer, "author": &r.Author, "publisher": &r.Publisher, "warden": &r.Warden, "admin": &r.Admin}
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, val := n.Content[i], n.Content[i+1]
		if err := plainKey("auth.roles", key); err != nil {
			return err
		}
		switch key.Value {
		case "approver":
			r.Approver = *val
			continue
		case "recovery-admin":
			r.RecoveryAdmin = *val
			continue
		}
		dst, ok := lists[key.Value]
		if !ok {
			return fmt.Errorf("line %d: field %s not found in type config.Roles", key.Line, key.Value)
		}
		if seen[key.Value] {
			return fmt.Errorf("auth.roles.%s is given twice (line %d)", key.Value, key.Line)
		}
		seen[key.Value] = true
		entries, err := roleEntries(key.Value, val)
		if err != nil {
			return err
		}
		*dst = entries
	}
	return nil
}

// plainKey refuses a mapping key that is not a plain string. The key of an alias carries its
// anchor's name, not the name it stands for, so reading it would read another key than the one the
// YAML says: an anchor named installation on the group's own name would grant that group the whole
// installation. A merge key and a tagged key are refused with it, since this file reads each key by
// the text it is written as.
func plainKey(path string, key *yaml.Node) error {
	if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
		return fmt.Errorf("%s: the key at line %d must be a plain name, not an alias, a merge key or a tagged value", path, key.Line)
	}
	return nil
}

// roleEntries reads the list of one role.
func roleEntries(role string, list *yaml.Node) ([]RoleEntry, error) {
	if list.Kind == yaml.ScalarNode && list.Tag == "!!null" {
		return nil, nil
	}
	if list.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("auth.roles.%s must be a list of entries, each {group: <name>, installation: true} or {group: <name>, clusters: [cl_...]} (line %d)", role, list.Line)
	}
	var out []RoleEntry
	for i, el := range list.Content {
		e, err := roleEntry(role, fmt.Sprintf("auth.roles.%s[%d]", role, i), el)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// roleEntry reads and checks one entry; path names it in every refusal.
func roleEntry(role, path string, el *yaml.Node) (RoleEntry, error) {
	switch {
	case el.Kind == yaml.ScalarNode && el.Tag == "!!str":
		return RoleEntry{}, fmt.Errorf("%s: %q is a group name alone, which no longer maps a role; write {group: %s, installation: true} to keep the role on the whole installation, or {group: %s, clusters: [cl_...]} to give it on named clusters (line %d)",
			path, el.Value, el.Value, el.Value, el.Line)
	case el.Kind != yaml.MappingNode:
		return RoleEntry{}, fmt.Errorf("%s must be {group: <name>, installation: true} or {group: <name>, clusters: [cl_...]} (line %d)", path, el.Line)
	}
	var e RoleEntry
	var installation *bool
	var clusters *yaml.Node
	seen := map[string]bool{}
	for i := 0; i+1 < len(el.Content); i += 2 {
		key, val := el.Content[i], el.Content[i+1]
		if err := plainKey(path, key); err != nil {
			return RoleEntry{}, err
		}
		if seen[key.Value] {
			return RoleEntry{}, fmt.Errorf("%s: %q is given twice (line %d)", path, key.Value, key.Line)
		}
		seen[key.Value] = true
		switch key.Value {
		case "group":
			if val.Kind != yaml.ScalarNode || val.Tag != "!!str" {
				return RoleEntry{}, fmt.Errorf("%s: group must be a string (line %d)", path, val.Line)
			}
			e.Group = val.Value
		case "installation":
			// Only a YAML boolean: a decode into a bool alone also takes the words yes, y and on.
			var b bool
			if val.Kind != yaml.ScalarNode || val.Tag != "!!bool" || val.Decode(&b) != nil {
				return RoleEntry{}, fmt.Errorf("%s: installation must be true (line %d)", path, val.Line)
			}
			installation = &b
		case "clusters":
			clusters = val
		default:
			return RoleEntry{}, fmt.Errorf("%s: unknown field %q (an entry takes group, installation and clusters; line %d)", path, key.Value, key.Line)
		}
	}
	if e.Group == "" {
		return RoleEntry{}, fmt.Errorf("%s: group is required (line %d)", path, el.Line)
	}
	if installation != nil && !*installation {
		return RoleEntry{}, fmt.Errorf("%s: installation, when given, must be true (line %d)", path, el.Line)
	}
	if (installation == nil) == (clusters == nil) {
		return RoleEntry{}, fmt.Errorf("%s: exactly one of installation and clusters is required (line %d)", path, el.Line)
	}
	if installation != nil {
		e.Installation = true
		return e, nil
	}
	if role == "admin" {
		return RoleEntry{}, fmt.Errorf("%s: admin takes installation only (line %d)", path, el.Line)
	}
	var err error
	if e.Clusters, err = clusterList(path, clusters); err != nil {
		return RoleEntry{}, err
	}
	return e, nil
}

// clusterList reads an entry's clusters: 1 to maxScopeClusters cluster identifiers, each once. A
// cluster that no row holds covers nothing (§10.6), so only the identifier's form is checked here.
func clusterList(path string, n *yaml.Node) ([]string, error) {
	if n.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("%s: clusters must be a list of cluster identifiers (line %d)", path, n.Line)
	}
	if len(n.Content) == 0 || len(n.Content) > maxScopeClusters {
		return nil, fmt.Errorf("%s: clusters must name 1 to %d clusters, not %d (line %d)", path, maxScopeClusters, len(n.Content), n.Line)
	}
	out := make([]string, 0, len(n.Content))
	for _, c := range n.Content {
		if c.Kind != yaml.ScalarNode || id.MustHave(c.Value, id.Cluster) != nil {
			return nil, fmt.Errorf("%s: %q is not a cluster identifier (line %d)", path, c.Value, c.Line)
		}
		if slices.Contains(out, c.Value) {
			return nil, fmt.Errorf("%s: cluster %s is named more than once (line %d)", path, c.Value, c.Line)
		}
		out = append(out, c.Value)
	}
	return out, nil
}
