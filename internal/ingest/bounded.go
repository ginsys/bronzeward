package ingest

import (
	"errors"
	"fmt"
	"strconv"

	"go.yaml.in/yaml/v3"
)

const (
	RuleTextTooLarge Rule = "text-too-large" // a text with aliases writes out to more than MaxDocument bytes
	RuleTextTooDeep  Rule = "text-too-deep"  // a text nests more than maxLevels deep
)

// maxLevels is how deep a text may nest: a typed change writes a pointer of MaxSteps steps and a
// value that nests MaxSteps deep (persistence-api.md §3.7).
const maxLevels = 2 * MaxSteps

// saturated is far over any limit: a size stops there, so that two of them add up in an int.
const saturated = 1 << 29

// OverBounds is the refusal of err where it is one of the two bounds of a text.
func OverBounds(err error) (*Refusal, bool) {
	var r *Refusal
	if errors.As(err, &r) && (r.Rule == RuleTextTooLarge || r.Rule == RuleTextTooDeep) {
		return r, true
	}
	return nil, false
}

// extent is what a node comes to with its aliases written out.
type extent struct{ size, levels int }

// writtenOut is what a text comes to with its aliases written out: the bytes of its keys, values,
// comments and written tags, and one for each entry.
type writtenOut struct {
	size            int
	aliased         bool
	anchored        map[*yaml.Node]extent
	largeAt, deepAt int // the line at which a limit is first passed, or 0

	declared map[string]bool // the paths of the identified embedded documents
	at       Path            // of the node being walked, while it can hold one
}

// bounded holds a text to MaxDocument bytes with its aliases written out, and to maxLevels
// (compilation.md §2.3). It writes nothing out: an alias adds what its anchor came to. A text with
// no alias is never too large. An identified embedded document counts where it stands, so an alias
// of it, or of what holds it, adds the document and not the string; its levels count from its own
// top. The refusal names a line of docs.
func bounded(docs []*yaml.Node, embedded []Embedded) error {
	w := writtenOut{anchored: map[*yaml.Node]extent{}, declared: map[string]bool{}}
	for _, e := range embedded {
		if p, err := ParsePath(e.Path); err == nil { // else the declarations' own check refuses it
			w.declared[p.String()] = true
		}
	}
	for i, d := range docs {
		w.at = Path{Doc: i}
		w.walk(d, 0)
	}
	switch {
	case w.deepAt > 0:
		return refuse(RuleTextTooDeep, fmt.Sprintf("line %d", w.deepAt))
	case w.aliased && w.size > MaxDocument:
		return refuse(RuleTextTooLarge, fmt.Sprintf("line %d", w.largeAt))
	}
	return nil
}

// walk adds n, which stands under above collections, and returns how many levels it nests.
func (w *writtenOut) walk(n *yaml.Node, above int) (levels int) {
	before := w.size
	w.add(n, len(n.HeadComment)+len(n.LineComment)+len(n.FootComment))
	if n.Kind == yaml.AliasNode {
		e := w.anchored[n.Alias] // walked already: an anchor stands before its aliases, and no alias is cyclic
		w.aliased = true
		w.add(n, e.size)
		w.nests(n, above+e.levels)
		return e.levels
	}
	if n.Style&yaml.TaggedStyle != 0 {
		w.add(n, len(n.Tag))
	}
	collection := 0
	switch n.Kind {
	case yaml.ScalarNode:
		if !w.document(n) {
			w.add(n, len(n.Value))
		}
	case yaml.MappingNode:
		collection = 1
		w.add(n, len(n.Content)/2)
	case yaml.SequenceNode:
		collection = 1
		w.add(n, len(n.Content))
	}
	w.nests(n, above+collection)
	for i, c := range n.Content {
		depth := len(w.at.Pointer)
		switch {
		case n.Kind == yaml.SequenceNode:
			w.at.Pointer = append(w.at.Pointer, strconv.Itoa(i))
		case n.Kind == yaml.MappingNode && i%2 == 1:
			w.at.Pointer = append(w.at.Pointer, keyToken(n.Content[i-1]))
		}
		levels = max(levels, w.walk(c, above+collection))
		w.at.Pointer = w.at.Pointer[:depth]
	}
	levels += collection
	if n.Anchor != "" {
		w.anchored[n] = extent{w.size - before, levels}
	}
	return levels
}

// document walks the embedded document that n holds, where one is identified there, and says whether
// it did: written out, the document stands for the string. What it nests is its own.
func (w *writtenOut) document(n *yaml.Node) bool {
	if len(w.declared) == 0 || !w.declared[w.at.String()] {
		return false
	}
	inner, err := embeddedDocument(n)
	if err != nil {
		return false // the declarations' own check refuses it
	}
	declared, large, deep := w.declared, w.largeAt, w.deepAt
	w.declared = nil // a document holds no other identified one
	w.walk(inner, 0)
	w.declared = declared
	if w.largeAt != large {
		w.largeAt = n.Line
	}
	if w.deepAt != deep {
		w.deepAt = n.Line
	}
	return true
}

func (w *writtenOut) add(n *yaml.Node, bytes int) {
	w.size = min(w.size+bytes, saturated)
	if w.size > MaxDocument && w.largeAt == 0 {
		w.largeAt = n.Line
	}
}

func (w *writtenOut) nests(n *yaml.Node, levels int) {
	if levels > maxLevels && w.deepAt == 0 {
		w.deepAt = n.Line
	}
}
