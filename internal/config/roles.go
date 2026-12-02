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
	Viewer    []RoleEntry `yaml:"viewer"`
	Author    []RoleEntry `yaml:"author"`
	Publisher []RoleEntry `yaml:"publisher"`
	Warden    []RoleEntry `yaml:"warden"`
	Admin     []RoleEntry `yaml:"admin"`
	// The names the ladder replaced (persistence-api.md §10.3.4, choice §17.62), held only so
	// that validate refuses them by naming the replacement: nothing reads them as a role.
	Approver      yaml.Node `yaml:"approver"`
	RecoveryAdmin yaml.Node `yaml:"recovery-admin"`
}

// RoleEntry maps one identity-provider group to a role on a scope: the whole installation, or the
// named clusters. Exactly one of Installation and Clusters is set; admin takes Installation only.
//
// No field is read by name: every decode path of an entry runs UnmarshalYAML, and a path that
// would skip it (yaml.v3 skips an unmarshaler for a node tagged !!null, then decodes the mapping
// into the fields) finds no field to fill, so the decoder's known-fields check refuses it.
type RoleEntry struct {
	Group        string   `yaml:"-"`
	Installation bool     `yaml:"-"`
	Clusters     []string `yaml:"-"`
}

// maxScopeClusters is the most clusters one entry or one stored grant names (persistence-api.md
// §10.6 "Records").
const maxScopeClusters = 256

// UnmarshalYAML reads the five role lists and refuses every shape that is not an entry of §10.6's
// mapping: a group name alone, as every configuration before the scope wrote it, included. Such an
// entry is never read as installation-wide, since that would keep a role the operator never
// scoped. A Node decode does not carry the decoder's known-fields check, so the keys are checked
// here, and so is every node under auth.roles (plainNode).
func (r *Roles) UnmarshalYAML(n *yaml.Node) error {
	if err := plainNode("auth.roles", n); err != nil {
		return err
	}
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

// UnmarshalYAML reads one entry, whichever path decodes it: the checks of Roles.UnmarshalYAML and
// of a roles block that skipped it are the same (parseEntry). The role is not known here, so
// Auth.validate adds the one rule that needs it.
func (e *RoleEntry) UnmarshalYAML(n *yaml.Node) error {
	got, err := parseEntry("", "auth.roles entry", n)
	if err != nil {
		return err
	}
	*e = got
	return nil
}

// plainNode refuses a node that stands for something other than what it is written as: an alias
// (it carries its anchor's name, not the name it stands for), an anchor (a later alias would read
// it), a merge key and an explicit tag (a tag changes how a node is read, and yaml.v3 skips an
// unmarshaler for one tagged !!null). Everything under auth.roles is read by what it is written as.
func plainNode(path string, n *yaml.Node) error {
	switch {
	case n.Kind == yaml.AliasNode:
		return fmt.Errorf("%s: line %d: an alias is not read here; write the value out", path, n.Line)
	case n.Anchor != "":
		return fmt.Errorf("%s: line %d: an anchor is not read here; write the value out", path, n.Line)
	case n.Style&yaml.TaggedStyle != 0:
		return fmt.Errorf("%s: line %d: an explicit tag is not read here; write the value plain", path, n.Line)
	}
	return nil
}

// plainKey refuses a mapping key that is not a plain string. The key of an alias carries its
// anchor's name, not the name it stands for, so reading it would read another key than the one the
// YAML says: an anchor named installation on the group's own name would grant that group the whole
// installation. A merge key and a non-string key are refused with it, since this file reads each
// key by the text it is written as.
func plainKey(path string, key *yaml.Node) error {
	if err := plainNode(path, key); err != nil {
		return err
	}
	if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
		return fmt.Errorf("%s: the key at line %d must be a plain name, not an alias, a merge key or a non-string value", path, key.Line)
	}
	return nil
}

// roleEntries reads the list of one role.
func roleEntries(role string, list *yaml.Node) ([]RoleEntry, error) {
	path := "auth.roles." + role
	if err := plainNode(path, list); err != nil {
		return nil, err
	}
	if list.Kind == yaml.ScalarNode && list.Tag == "!!null" {
		return nil, nil
	}
	if list.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("%s must be a list of entries, each {group: <name>, installation: true} or {group: <name>, clusters: [cl_...]} (line %d)", path, list.Line)
	}
	var out []RoleEntry
	for i, el := range list.Content {
		e, err := parseEntry(role, fmt.Sprintf("%s[%d]", path, i), el)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// parseEntry reads one entry and checks it; path names it in every refusal, and role, where known,
// adds the rule that admin takes the installation only.
func parseEntry(role, path string, el *yaml.Node) (RoleEntry, error) {
	if err := plainNode(path, el); err != nil {
		return RoleEntry{}, err
	}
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
		if err := plainNode(path, val); err != nil {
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
	if installation != nil && !*installation {
		return RoleEntry{}, fmt.Errorf("%s: installation, when given, must be true (line %d)", path, el.Line)
	}
	e.Installation = installation != nil
	if clusters != nil {
		list, err := clusterNodes(path, clusters)
		if err != nil {
			return RoleEntry{}, err
		}
		e.Clusters = list
	}
	if err := e.check(role, path); err != nil {
		return RoleEntry{}, fmt.Errorf("%w (line %d)", err, el.Line)
	}
	return e, nil
}

// clusterNodes reads the strings of an entry's clusters list; check judges them.
func clusterNodes(path string, n *yaml.Node) ([]string, error) {
	if n.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("%s: clusters must be a list of cluster identifiers (line %d)", path, n.Line)
	}
	out := make([]string, 0, len(n.Content))
	for _, c := range n.Content {
		if err := plainNode(path, c); err != nil {
			return nil, err
		}
		if c.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("%s: a cluster must be a cluster identifier, not a list or a mapping (line %d)", path, c.Line)
		}
		out = append(out, c.Value)
	}
	if len(out) == 0 {
		return []string{}, nil // an empty list is not an absent one: check refuses it by its count
	}
	return out, nil
}

// check is every invariant of an entry, on the decoded value, so that one that reached the struct by
// any path is judged as one that was parsed. role is empty where the entry's role is not known.
func (e RoleEntry) check(role, path string) error {
	if e.Group == "" {
		return fmt.Errorf("%s: group is required", path)
	}
	scoped := e.Clusters != nil
	if e.Installation == scoped {
		return fmt.Errorf("%s: exactly one of installation and clusters is required", path)
	}
	if !scoped {
		return nil
	}
	if role == "admin" {
		return fmt.Errorf("%s: admin takes installation only", path)
	}
	if len(e.Clusters) == 0 || len(e.Clusters) > maxScopeClusters {
		return fmt.Errorf("%s: clusters must name 1 to %d clusters, not %d", path, maxScopeClusters, len(e.Clusters))
	}
	for i, c := range e.Clusters {
		if id.MustHave(c, id.Cluster) != nil {
			return fmt.Errorf("%s: %q is not a cluster identifier", path, c)
		}
		if slices.Contains(e.Clusters[:i], c) {
			return fmt.Errorf("%s: cluster %s is named more than once", path, c)
		}
	}
	return nil
}

// check re-checks every entry of every role after decoding, whichever path decoded it
// (Auth.validate), with the role each list belongs to.
func (r Roles) check() error {
	for _, l := range []struct {
		role    string
		entries []RoleEntry
	}{{"viewer", r.Viewer}, {"author", r.Author}, {"publisher", r.Publisher}, {"warden", r.Warden}, {"admin", r.Admin}} {
		for i, e := range l.entries {
			if err := e.check(l.role, fmt.Sprintf("auth.roles.%s[%d]", l.role, i)); err != nil {
				return err
			}
		}
	}
	return nil
}
