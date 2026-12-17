package ingest

import (
	"encoding/json"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

// The two reads a proposal makes of a stored import base (compilation.md §6.3): the leaves it may
// move, and the text of the moved ones. Neither reads a value of a reference, a provider or a node.

// Leaf is one unit a proposal may move: a scalar, or a whole list. Fixed says it never moves.
type Leaf struct {
	// Kind and Name are the identity of the document that holds it ("" for the v1alpha1 document).
	Kind, Name string
	// Pointer is the leaf's RFC 6901 pointer inside its document, and Parent that of the mapping that
	// holds it directly; with Kind and Name they name the leaf in every stream of a cluster.
	Pointer, Parent string
	// Path is the leaf's path in this stream (§2.2), which Thin and Carve take.
	Path string
	// Value is equal for two leaves of equal value: a scalar's tag and text, a list's JSON in order.
	Value string
	// Fixed is a leaf that stays in the base whatever its class: a reference site or a list that holds
	// one or an empty value, an identified embedded document, a document's identity, and every leaf of a
	// document that uses an anchor, an alias or a merge key, whose identity another document of the stream
	// has, or whose identity key is a reference.
	Fixed bool
	// Identity is a document's identity key (`apiVersion`, `kind`, `name`, and `version` of the
	// v1alpha1 document). It is fixed, and it is no setting: it counts in no class of its mapping.
	Identity bool
}

// Leaves reads the leaves of a stored import base, in document order. A stream that does not parse is
// refused; no error quotes it.
func Leaves(s Sanitized) ([]Leaf, error) {
	if err := s.Check(); err != nil {
		return nil, err
	}
	docs, err := parseStream(s.docs)
	if err != nil {
		return nil, err
	}
	host := map[string]bool{}
	for _, e := range s.decl.Embedded {
		host[e.Path] = true
	}
	type identity struct{ kind, name string }
	count := map[identity]int{}
	idents := make([]identity, len(docs))
	for i, d := range docs {
		if top := root(d); top != nil && top.Kind == yaml.MappingNode {
			idents[i] = identity{scalarOf(top, "kind"), scalarOf(top, "name")}
			count[idents[i]]++
		}
	}
	var out []Leaf
	for i, d := range docs {
		top := root(d)
		if top == nil || top.Kind != yaml.MappingNode {
			continue
		}
		w := &leafWalker{kind: idents[i].kind, name: idents[i].name, host: host, out: &out,
			fixed: count[idents[i]] > 1 || usesAnchors(top) || identityHoldsReference(top, i, host) || idents[i].kind != "" && holdsEmptyList(top)}
		w.mapping(top, Path{Doc: i}, true)
	}
	return out, nil
}

type leafWalker struct {
	kind, name string
	host       map[string]bool
	fixed      bool // every leaf of the document is fixed
	out        *[]Leaf
}

// identityKey is a key of a document's top mapping that names the document: the document stays whole
// in the base. The v1alpha1 document has no kind, and its `version` names it.
func identityKey(top *yaml.Node, key string) bool {
	switch key {
	case "apiVersion", "kind", "name":
		return true
	case "version":
		return scalarOf(top, "kind") == ""
	}
	return false
}

func (w *leafWalker) mapping(n *yaml.Node, p Path, top bool) {
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		c := p.child(keyToken(k))
		w.node(v, c, p, top && identityKey(n, keyToken(k)))
	}
}

func (w *leafWalker) node(n *yaml.Node, p, parent Path, identity bool) {
	switch n.Kind {
	case yaml.MappingNode:
		w.mapping(n, p, false)
	case yaml.ScalarNode:
		// An empty value is fixed: the machinery redacts only a non-empty secret field, so a reference never
		// stands on an empty one, and which empty field is a marked one is not read here.
		empty := n.Tag == "!!null" || n.Value == ""
		w.add(p, parent, n.Tag+"\x00"+n.Value, n.Tag == refTag || empty || w.host[p.String()], identity)
	case yaml.SequenceNode:
		value, fixed := w.list(n, p)
		w.add(p, parent, value, fixed || len(n.Content) == 0, identity)
	default: // an alias or a merge key's value: the document is fixed already
		w.add(p, parent, "alias", true, false)
	}
}

// list is a list's value and whether it holds a node that fixes it. A list that cannot be read as plain
// data is fixed, so that two such lists are never equal.
func (w *leafWalker) list(n *yaml.Node, p Path) (string, bool) {
	fixed := false
	var visit func(n *yaml.Node, p Path)
	visit = func(n *yaml.Node, p Path) {
		switch {
		case n.Kind == yaml.AliasNode, n.Tag == refTag, w.host[p.String()]:
			fixed = true
		case emptyNode(n):
			// A standalone empty value is fixed for the same reason (see node); inside a list it would move
			// with the list, and a collection that holds data in its keys has only empty values to show for it.
			fixed = true
		case n.Kind == yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				visit(n.Content[i+1], p.child(keyToken(n.Content[i])))
			}
		case n.Kind == yaml.SequenceNode:
			for i, c := range n.Content {
				visit(c, p.child(strconv.Itoa(i)))
			}
		}
	}
	visit(n, p)
	if fixed {
		return "fixed", true
	}
	var v any
	if err := n.Decode(&v); err != nil {
		return "unreadable", true
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "unreadable", true
	}
	return "list\x00" + string(b), false
}

func (w *leafWalker) add(p, parent Path, value string, fixed, identity bool) {
	*w.out = append(*w.out, Leaf{Kind: w.kind, Name: w.name, Pointer: pointerOf(p), Parent: pointerOf(parent),
		Path: p.String(), Value: value, Fixed: fixed || identity || w.fixed, Identity: identity})
}

// emptyNode is a null, an empty text, a list with no element or a mapping with no key.
func emptyNode(n *yaml.Node) bool {
	switch n.Kind {
	case yaml.ScalarNode:
		return n.Tag == "!!null" || n.Value == ""
	case yaml.MappingNode, yaml.SequenceNode:
		return len(n.Content) == 0
	}
	return false
}

// identityHoldsReference reports whether a key that names the document holds a reference, an alias or an
// identified embedded document: the fragment would copy that key, so the document stays whole.
func identityHoldsReference(top *yaml.Node, doc int, host map[string]bool) bool {
	for i := 0; i+1 < len(top.Content); i += 2 {
		k := keyToken(top.Content[i])
		if !identityKey(top, k) {
			continue
		}
		if v := top.Content[i+1]; v.Tag == refTag || v.Kind == yaml.AliasNode || host[Path{Doc: doc}.child(k).String()] {
			return true
		}
	}
	return false
}

// dropComments clears the comments of n's subtree: a comment is a note on one machine's text and no setting,
// so it never reaches a fragment every role reads.
func dropComments(n *yaml.Node) {
	n.HeadComment, n.LineComment, n.FootComment = "", "", ""
	for _, c := range n.Content {
		dropComments(c)
	}
}

// usesAnchors reports whether the subtree at n holds an anchor, an alias or a merge key.
func usesAnchors(n *yaml.Node) bool {
	if n.Anchor != "" || n.Kind == yaml.AliasNode || n.Tag == "!!merge" {
		return true
	}
	for _, c := range n.Content {
		if usesAnchors(c) {
			return true
		}
	}
	return false
}

// holdsEmptyList reports whether the subtree at n holds a list with no element.
func holdsEmptyList(n *yaml.Node) bool {
	if n.Kind == yaml.SequenceNode && len(n.Content) == 0 {
		return true
	}
	for _, c := range n.Content {
		if holdsEmptyList(c) {
			return true
		}
	}
	return false
}

// scalarOf is the text of the scalar value of key in mapping m, "" for none.
func scalarOf(m *yaml.Node, key string) string {
	if v := mappingValue(m, key); v != nil && v.Kind == yaml.ScalarNode {
		return v.Value
	}
	return ""
}

func pointerOf(p Path) string {
	var b strings.Builder
	writePointer(&b, p.Pointer)
	return b.String()
}

// Carve is the stream that holds only the leaves at the paths keep names, each in its document at its
// place, and for each document that holds one, the document's identity. Documents keep their order; one
// with no kept leaf is left out. It is the text of a fragment that carries those leaves (§6.3), and it
// holds no reference: a path that names a reference, or a node that is no leaf of this stream, is
// refused as RuleImportBase naming the path.
func Carve(s Sanitized, keep []string) (Sanitized, error) {
	if err := s.Check(); err != nil {
		return Sanitized{}, err
	}
	docs, err := parseStream(s.docs)
	if err != nil {
		return Sanitized{}, err
	}
	want := map[string]bool{}
	for _, k := range keep {
		want[k] = true
	}
	var out []*yaml.Node
	for i, d := range docs {
		top := root(d)
		if top == nil || top.Kind != yaml.MappingNode {
			continue
		}
		if m := carve(top, Path{Doc: i}, want, true); m != nil {
			out = append(out, &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{m}})
		}
	}
	for k := range want {
		if want[k] {
			return Sanitized{}, refuse(RuleImportBase, k)
		}
	}
	if len(out) == 0 {
		return Sanitized{}, refuse(RuleImportBase)
	}
	for _, d := range out {
		dropComments(d)
	}
	b, err := encodeStream(out)
	if err != nil {
		return Sanitized{}, err
	}
	return newSanitized(b, Declarations{}), nil
}

// carve is n reduced to the leaves wanted, nil where none is in it. A path found is taken off want, so
// what is left in it names no leaf.
func carve(n *yaml.Node, p Path, want map[string]bool, top bool) *yaml.Node {
	if s := p.String(); want[s] {
		want[s] = false
		if n.Tag == refTag || n.Kind == yaml.AliasNode {
			want[s] = true // refused by the caller: it names a reference or an alias
			return nil
		}
		return n
	}
	if n.Kind != yaml.MappingNode {
		return nil
	}
	m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: n.Style &^ yaml.FlowStyle}
	var identity []*yaml.Node
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		if c := carve(v, p.child(keyToken(k)), want, false); c != nil {
			m.Content = append(m.Content, k, c)
		} else if top && identityKey(n, keyToken(k)) && v.Kind == yaml.ScalarNode {
			identity = append(identity, k, v)
		}
	}
	if len(m.Content) == 0 {
		return nil
	}
	if top {
		m.Content = append(identity, m.Content...)
	}
	return m
}
