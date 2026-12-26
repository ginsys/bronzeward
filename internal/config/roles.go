package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/id"
)

// Roles lists, per role, the groups that grant it, each with the scope it grants the role on
// (design §13.7 item 2, persistence-api.md §10.6 "The mapping"). Only parseRoles builds one from a
// file.
type Roles struct{ Viewer, Author, Publisher, Warden, Admin []RoleEntry }

// RoleEntry maps one identity-provider group to a role on a scope: the whole installation, or the
// named clusters. Exactly one of Installation and Clusters is set; admin takes Installation only.
type RoleEntry struct {
	Group        string
	Installation bool
	Clusters     []string
}

// maxScopeClusters is the most clusters one entry or one stored grant names (§10.6 "Records").
const maxScopeClusters = 256

// rolesReader reads auth.roles from the yaml Node tree and the source text, never by struct
// decoding, whose dispatch skips an unmarshaler for a node tagged !!null and hides a bare ! tag.
// Every node under auth.roles must be written plain and begin where its value begins, so an alias,
// an anchor, an explicit tag or a merge key, whatever the Node keeps of it, is refused.
type rolesReader struct{ lines [][]rune }

func parseRoles(src []byte, n *yaml.Node) (Roles, error) {
	var r Roles
	if n.Kind == 0 { // no auth.roles
		return r, nil
	}
	var lines [][]rune
	for _, l := range strings.Split(string(src), "\n") {
		lines = append(lines, []rune(l))
	}
	p := rolesReader{lines}
	// An empty roles block is empty or a null spelling yaml reads with no tag, written as it is.
	if n.Kind == yaml.ScalarNode && n.Tag == "!!null" && n.Anchor == "" && n.Style&yaml.TaggedStyle == 0 &&
		slices.Contains([]string{"", "~", "null", "Null", "NULL"}, n.Value) && p.begins(n) {
		return r, nil
	}
	if err := p.plain("auth.roles", n); err != nil {
		return r, err
	}
	if n.Kind != yaml.MappingNode {
		return r, fmt.Errorf("auth.roles must be a mapping of a role to a list of entries (line %d)", n.Line)
	}
	lists := map[string]*[]RoleEntry{"viewer": &r.Viewer, "author": &r.Author, "publisher": &r.Publisher, "warden": &r.Warden, "admin": &r.Admin}
	seen := map[string]bool{}
	for i := 0; i+1 < len(n.Content); i += 2 {
		key, val := n.Content[i], n.Content[i+1]
		if err := p.key("auth.roles", key); err != nil {
			return r, err
		}
		role := key.Value
		switch dst := lists[role]; {
		case role == "approver" || role == "recovery-admin":
			return r, fmt.Errorf("auth.roles.%s is no longer a role: use auth.roles.%s", role, map[string]string{"approver": "warden", "recovery-admin": "admin, which also approves"}[role])
		case dst == nil:
			return r, fmt.Errorf("line %d: %s not found in type config.Roles", key.Line, field(role))
		case seen[role]:
			return r, fmt.Errorf("auth.roles.%s is given twice (line %d)", role, key.Line)
		default:
			seen[role] = true
			var err error
			if *dst, err = p.entries(role, val); err != nil {
				return r, err
			}
		}
	}
	return r, nil
}

// checkLineBreaks refuses a source the check below could mis-index. The file is UTF-8: yaml.v3 reads
// UTF-16 too when a byte order mark says so, and counts a node's column in that encoding's
// characters, so its positions would not be the runes of these bytes; a NUL byte is the mark of a
// UTF-16 file with no byte order mark, which yaml.v3 refuses itself. And yaml.v3 counts a lone carriage
// return, NEL, LS and PS as line breaks, which a line split on \n does not, so a node's position would
// point into another line. Only \n and \r\n end a line, and no byte order mark begins one, so for every
// file that is read the two counts agree.
func checkLineBreaks(src []byte) error {
	if !utf8.Valid(src) || slices.Contains(src, 0) {
		return errors.New("the configuration file must be UTF-8 (a UTF-16 file, with or without a byte order mark, and any other encoding is not read); save it as UTF-8")
	}
	line := 1
	rs := []rune(string(src))
	for i, c := range rs {
		switch {
		case c == '\n':
			line++
		case c == '\r' && (i+1 >= len(rs) || rs[i+1] != '\n'):
			return fmt.Errorf("line %d: a carriage return that does not end a \\r\\n line break is a line break this file does not read; end each line with \\n or \\r\\n", line)
		case c == 0x85 || c == 0x2028 || c == 0x2029:
			return fmt.Errorf("line %d: the line break U+%04X is not read; end each line with \\n or \\r\\n", line, c)
		case c == 0xfeff:
			return fmt.Errorf("line %d: a byte order mark is not read; save the file as UTF-8 without one", line)
		}
	}
	return nil
}

// plain refuses a node that stands for something other than what it is written as.
func (p rolesReader) plain(path string, n *yaml.Node) error {
	switch {
	case n.Kind == yaml.AliasNode || n.Anchor != "" || n.Style&yaml.TaggedStyle != 0:
		return fmt.Errorf("%s: line %d: an alias, an anchor or an explicit tag is not read here; write the value plain", path, n.Line)
	case !p.begins(n):
		return fmt.Errorf("%s: line %d: a tag, an anchor or an alias in front of the value is not read here; write it plain", path, n.Line)
	}
	return nil
}

// begins reports whether the source text at the node's position starts with the node's own written
// form: its quote, bracket or dash, or the first character of its value. A property written before
// the node (a tag the Node does not keep, an anchor, an alias) moves the position to itself.
func (p rolesReader) begins(n *yaml.Node) bool {
	var want rune
	switch {
	case n.Kind == yaml.ScalarNode && n.Style&yaml.DoubleQuotedStyle == 0 && n.Style&yaml.SingleQuotedStyle == 0 &&
		n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) == 0 && n.Value == "":
		// An empty value has no text of its own to confirm, but a bare tag in front of it puts the
		// node on the tag, so the position must not hold a !.
		return !(n.Line >= 1 && n.Line <= len(p.lines) && n.Column >= 1 && n.Column <= len(p.lines[n.Line-1]) && p.lines[n.Line-1][n.Column-1] == '!')
	case n.Kind == yaml.ScalarNode && n.Style&yaml.DoubleQuotedStyle != 0:
		want = '"'
	case n.Kind == yaml.ScalarNode && n.Style&yaml.SingleQuotedStyle != 0:
		want = '\''
	case n.Kind == yaml.ScalarNode && n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0:
		return false
	case n.Kind == yaml.ScalarNode:
		want = []rune(n.Value)[0]
	case n.Kind == yaml.MappingNode && n.Style&yaml.FlowStyle != 0:
		want = '{'
	case n.Kind == yaml.SequenceNode && n.Style&yaml.FlowStyle != 0:
		want = '['
	case n.Kind == yaml.SequenceNode:
		want = '-'
	case n.Kind == yaml.MappingNode && len(n.Content) > 0:
		return p.begins(n.Content[0]) && n.Content[0].Line == n.Line && n.Content[0].Column == n.Column
	default:
		return false
	}
	return n.Line >= 1 && n.Line <= len(p.lines) && n.Column >= 1 && n.Column <= len(p.lines[n.Line-1]) && p.lines[n.Line-1][n.Column-1] == want
}

// key reads a mapping key: a plain string, so a merge key or a non-string key is refused.
func (p rolesReader) key(path string, k *yaml.Node) error {
	if err := p.plain(path, k); err != nil {
		return err
	}
	if k.Kind != yaml.ScalarNode || k.Tag != "!!str" {
		return fmt.Errorf("%s: the key at line %d must be a plain name, not an alias, a merge key or a non-string value", path, k.Line)
	}
	return nil
}

// entries reads the list of one role.
func (p rolesReader) entries(role string, list *yaml.Node) ([]RoleEntry, error) {
	path := "auth.roles." + role
	if err := p.plain(path, list); err != nil {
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
		e, err := p.entry(role, fmt.Sprintf("%s[%d]", path, i), el)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, nil
}

// entry reads one entry and checks it; path names it in every refusal.
func (p rolesReader) entry(role, path string, el *yaml.Node) (RoleEntry, error) {
	if err := p.plain(path, el); err != nil {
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
	var installation, clusters bool
	seen := map[string]bool{}
	for i := 0; i+1 < len(el.Content); i += 2 {
		key, val := el.Content[i], el.Content[i+1]
		if err := p.key(path, key); err != nil {
			return RoleEntry{}, err
		}
		if err := p.plain(path, val); err != nil {
			return RoleEntry{}, err
		}
		if seen[key.Value] { // only the three fields below get here twice
			return RoleEntry{}, fmt.Errorf("%s: %q is given twice (line %d)", path, key.Value, key.Line)
		}
		seen[key.Value] = true
		switch key.Value {
		case "group":
			if val.Kind != yaml.ScalarNode || val.Tag != "!!str" {
				return RoleEntry{}, fmt.Errorf("%s: group must be a string (line %d)", path, val.Line)
			}
			e.Group = val.Value
		case "installation": // only the YAML boolean: a bool decode alone also takes yes, y and on
			var b bool
			if val.Kind != yaml.ScalarNode || val.Tag != "!!bool" || val.Decode(&b) != nil {
				return RoleEntry{}, fmt.Errorf("%s: installation must be true (line %d)", path, val.Line)
			} else if !b {
				return RoleEntry{}, fmt.Errorf("%s: installation, when given, must be true (line %d)", path, val.Line)
			}
			e.Installation, installation = true, true
		case "clusters":
			clusters = true
			if val.Kind != yaml.SequenceNode {
				return RoleEntry{}, fmt.Errorf("%s: clusters must be a list of cluster identifiers (line %d)", path, val.Line)
			}
			e.Clusters = []string{}
			for _, c := range val.Content {
				if err := p.plain(path, c); err != nil {
					return RoleEntry{}, err
				} else if c.Kind != yaml.ScalarNode {
					return RoleEntry{}, fmt.Errorf("%s: a cluster must be a cluster identifier, not a list or a mapping (line %d)", path, c.Line)
				}
				e.Clusters = append(e.Clusters, c.Value)
			}
		default:
			return RoleEntry{}, fmt.Errorf("%s: %s is unknown (an entry takes group, installation and clusters; line %d)", path, field(key.Value), key.Line)
		}
	}
	if installation == clusters && e.Group != "" {
		return RoleEntry{}, fmt.Errorf("%s: exactly one of installation and clusters is required (line %d)", path, el.Line)
	}
	if err := e.check(role, path); err != nil {
		return RoleEntry{}, fmt.Errorf("%w (line %d)", err, el.Line)
	}
	return e, nil
}

// check is every invariant of an entry, on the value, so a hand-built one is judged as one that
// was read. role is empty where it is not known.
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
		} else if slices.Contains(e.Clusters[:i], c) {
			return fmt.Errorf("%s: cluster %s is named more than once", path, c)
		}
	}
	return nil
}

// check judges every entry of every role (Auth.validate), with the role each list belongs to.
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
