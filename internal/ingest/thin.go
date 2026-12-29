package ingest

import (
	"errors"
	"maps"
	"slices"

	"go.yaml.in/yaml/v3"
)

// RuleImportBase is the one rule Thin refuses a path by (persistence-api.md §3.2.2): the API answers
// it as 422 validation-failed with rule import-base and the path.
const RuleImportBase Rule = "import-base"

// MaxThinPaths bounds the paths of one request (persistence-api.md §3.2.2).
const MaxThinPaths = 256

// cut is one removal: the document it is in, its tokens, and the mapping key it removes (nil for a
// whole document).
type cut struct {
	text    string
	path    Path
	node    *yaml.Node // the removed node: a document's root, or a mapping's value
	parent  *yaml.Node // the mapping that holds the key
	keyNode *yaml.Node
	via     []*yaml.Node // the mappings the path walks through, the one that holds the key last
}

// Thin derives the thinner stream of a stored import base (persistence-api.md §3.2.2): the stream with
// the nodes the paths name removed, and the declarations of what remains. Each path names a whole
// document or a key of a mapping, read against the stored stream. It refuses, as RuleImportBase naming
// the path, a path that names no node, one inside a list, inside an identified embedded document or
// reached through an alias; a node that holds a reference at any depth, reading aliases as the nodes
// they stand for; a node whose anchor a kept alias uses; two paths of which one holds the other; and a
// removal that leaves no document, one with no content counting as none. A mapping that loses its last
// key stays, empty. Empty documents that stand first are not in the result. A result over a bound of a
// stored text is refused too (OverBounds). It reads no value and nothing but the stream.
func Thin(docs []byte, decl Declarations, remove []string) (Sanitized, error) {
	if len(remove) > MaxThinPaths {
		return Sanitized{}, refuse(RuleImportBase)
	}
	return ThinMany(docs, decl, remove)
}

// ThinMany is Thin without the bound on the paths of a request: for a derivation the server makes from
// the leaves it chose itself (compilation.md §6.3), which the size of the stream bounds. Every other
// refusal of Thin applies.
func ThinMany(docs []byte, decl Declarations, remove []string) (Sanitized, error) {
	if len(remove) < 1 {
		return Sanitized{}, refuse(RuleImportBase)
	}
	nodes, err := parseStream(docs)
	if err != nil {
		return Sanitized{}, err
	}
	if err := bounded(nodes, decl.Embedded); err != nil {
		return Sanitized{}, err
	}
	cuts := make([]cut, len(remove))
	for i, s := range remove {
		if cuts[i], err = locate(nodes, s); err != nil {
			return Sanitized{}, err
		}
	}
	for i, c := range cuts {
		for _, earlier := range cuts[:i] {
			if c.path.Doc == earlier.path.Doc && (prefix(c.path.Pointer, earlier.path.Pointer) || prefix(earlier.path.Pointer, c.path.Pointer)) {
				return Sanitized{}, refuse(RuleImportBase, c.text)
			}
		}
	}
	// A node an alias stands for is read at every alias: a removal inside it would change those too.
	aliased := map[*yaml.Node]bool{}
	for _, doc := range nodes {
		collectAliased(doc, aliased)
	}
	holds, err := embeddedHolders(nodes, decl)
	if err != nil {
		return Sanitized{}, err
	}
	removed := map[*yaml.Node]int{} // every node of a removed subtree, by the cut that removes it
	for i, c := range cuts {
		if holdsRef(c.node, holds) || holdsRef(c.keyNode, holds) || slices.ContainsFunc(c.via, func(m *yaml.Node) bool { return aliased[m] }) {
			return Sanitized{}, refuse(RuleImportBase, c.text)
		}
		collect(c.node, i, removed)
		if c.keyNode != nil {
			collect(c.keyNode, i, removed) // an anchor on the key is taken with it
		}
	}
	whole := map[int]bool{}
	for _, c := range cuts {
		if len(c.path.Pointer) == 0 {
			whole[c.path.Doc] = true
		}
	}
	// A document with no content counts as none (§3.2.2).
	left := false
	for d, doc := range nodes {
		if whole[d] {
			continue
		}
		none, err := writesNothing(doc)
		if err != nil {
			return Sanitized{}, err
		}
		left = left || !none
	}
	if !left {
		return Sanitized{}, refuse(RuleImportBase, cuts[len(cuts)-1].text)
	}
	// A kept alias of a removed anchor would lose its target.
	for d, doc := range nodes {
		if whole[d] {
			continue
		}
		if i, ok := orphan(doc, removed); ok {
			return Sanitized{}, refuse(RuleImportBase, cuts[i].text)
		}
	}
	dropped := map[*yaml.Node]map[*yaml.Node]bool{}
	for _, c := range cuts {
		if c.parent != nil {
			if dropped[c.parent] == nil {
				dropped[c.parent] = map[*yaml.Node]bool{}
			}
			dropped[c.parent][c.keyNode] = true
		}
	}
	for parent, keys := range dropped {
		var kept []*yaml.Node
		for i := 0; i+1 < len(parent.Content); i += 2 {
			if !keys[parent.Content[i]] {
				kept = append(kept, parent.Content[i], parent.Content[i+1])
			}
		}
		parent.Content = kept
	}
	var out []*yaml.Node
	position := map[int]int{} // a kept document's new index, by its old one
	for d, doc := range nodes {
		if !whole[d] {
			position[d] = len(out)
			out = append(out, doc)
		}
	}
	// The writer loses empty documents that stand first, and nothing declared is inside one: they are
	// left out here, and the declarations count without them. The stream is written once, because a
	// further write can change a value.
	lost := 0
	for ; lost < len(out); lost++ {
		none, err := writesNothing(out[lost])
		if err != nil {
			return Sanitized{}, err
		}
		if !none {
			break
		}
	}
	b, err := encodeStream(out[lost:])
	if err != nil {
		return Sanitized{}, err
	}
	// What was written is checked, as a read will check it.
	back, err := parseStream(b)
	if err != nil {
		return Sanitized{}, err
	}
	if len(back) != len(out)-lost {
		return Sanitized{}, errors.New("ingest: the thinned stream does not hold the documents that were written")
	}
	thinned := Declarations{References: maps.Clone(decl.References)}
	for _, e := range decl.Embedded {
		p, err := ParsePath(e.Path)
		if err != nil {
			return Sanitized{}, err
		}
		if gone(p, cuts, whole) {
			continue
		}
		if now := position[p.Doc] - lost; now != p.Doc {
			p.Doc = now
			e.Path = p.String()
		}
		thinned.Embedded = append(thinned.Embedded, e)
	}
	// Writing can move a comment onto an anchored value, which each alias repeats.
	if err := bounded(back, thinned.Embedded); err != nil {
		return Sanitized{}, err
	}
	if err := validate(back, thinned); err != nil {
		return Sanitized{}, err
	}
	return newSanitized(b, thinned), nil
}

// locate finds what path s removes. The walk goes through mappings only: a list, a scalar and an alias
// end it as no node.
func locate(nodes []*yaml.Node, s string) (cut, error) {
	bad := refuse(RuleImportBase, s)
	p, err := ParsePath(s)
	if err != nil || p.Format != "" || p.Doc >= len(nodes) {
		return cut{}, bad
	}
	c := cut{text: s, path: p}
	n := root(nodes[p.Doc])
	if n == nil {
		return cut{}, bad
	}
	if len(p.Pointer) == 0 {
		c.node = n
		return c, nil
	}
	for i, tok := range p.Pointer {
		if n.Kind != yaml.MappingNode {
			return cut{}, bad
		}
		at := -1
		for j := 0; j+1 < len(n.Content); j += 2 {
			if k := deref(n.Content[j]); k != nil && k.Kind == yaml.ScalarNode && k.Value == tok {
				at = j
				break
			}
		}
		if at < 0 {
			return cut{}, bad
		}
		c.via = append(c.via, n)
		if i == len(p.Pointer)-1 {
			c.parent, c.keyNode, c.node = n, n.Content[at], n.Content[at+1]
			return c, nil
		}
		n = n.Content[at+1]
	}
	return cut{}, bad
}

// prefix reports whether a is b or holds b, as token lists.
func prefix(a, b []string) bool { return len(a) <= len(b) && slices.Equal(a, b[:len(a)]) }

// holdsRef reports whether n or any node under it is a reference, reading an alias as the node it
// stands for. The graph is acyclic (parseStream refuses a cycle), and seen keeps each node's answer so
// a shared node is read once.
func holdsRef(n *yaml.Node, seen map[*yaml.Node]bool) bool {
	if n == nil {
		return false
	}
	if v, ok := seen[n]; ok {
		return v
	}
	seen[n] = false
	held := n.Tag == refTag
	if n.Kind == yaml.AliasNode {
		held = holdsRef(n.Alias, seen)
	}
	for _, c := range n.Content {
		held = holdsRef(c, seen) || held
	}
	seen[n] = held
	return held
}

// collectAliased records every node an alias in the subtree at n stands for.
func collectAliased(n *yaml.Node, into map[*yaml.Node]bool) {
	if n.Kind == yaml.AliasNode {
		into[n.Alias] = true
		return
	}
	for _, c := range n.Content {
		collectAliased(c, into)
	}
}

// embeddedHolders seeds holdsRef with every identified embedded document that holds a reference, which a
// node's own tags do not show: the document is a string. The nodes are found by their declared paths,
// through lists and aliases, so a cut that takes the holder or an alias of it, at any depth, reads as
// holding a reference. A document that does not parse is not read as free of references.
func embeddedHolders(nodes []*yaml.Node, decl Declarations) (map[*yaml.Node]bool, error) {
	holds := map[*yaml.Node]bool{}
	for _, e := range decl.Embedded {
		p, err := ParsePath(e.Path)
		if err != nil {
			return nil, err
		}
		if p.Format != "" {
			continue
		}
		n, ok := resolve(nodes, p.Doc, p.Pointer)
		if !ok {
			continue
		}
		inner, err := embeddedDocument(n)
		if err != nil || holdsRef(root(inner), map[*yaml.Node]bool{}) {
			holds[n] = true
		}
	}
	return holds, nil
}

// collect records every node of the subtree at n as removed by cut i. An alias node is a leaf here:
// what it stands for is its anchor's own subtree.
func collect(n *yaml.Node, i int, into map[*yaml.Node]int) {
	into[n] = i
	for _, c := range n.Content {
		collect(c, i, into)
	}
}

// orphan finds a kept alias in the subtree at n whose anchor a removal takes, and the cut that does.
func orphan(n *yaml.Node, removed map[*yaml.Node]int) (int, bool) {
	if _, gone := removed[n]; gone {
		return 0, false
	}
	if n.Kind == yaml.AliasNode {
		i, taken := removed[n.Alias]
		return i, taken
	}
	for _, c := range n.Content {
		if i, ok := orphan(c, removed); ok {
			return i, true
		}
	}
	return 0, false
}

// gone reports whether a removal takes the node an embedded declaration's path names: its document,
// or a key it lies under.
func gone(p Path, cuts []cut, whole map[int]bool) bool {
	if whole[p.Doc] {
		return true
	}
	return slices.ContainsFunc(cuts, func(c cut) bool {
		return c.path.Doc == p.Doc && len(c.path.Pointer) > 0 && prefix(c.path.Pointer, p.Pointer)
	})
}
