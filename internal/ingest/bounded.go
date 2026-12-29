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

	at *declTree // the identified embedded documents at or under the node being walked, or nil
}

// declTree is the paths of the identified embedded documents, a token at a time, so that the walk
// builds no path of its own.
type declTree struct {
	here bool
	next map[string]*declTree
}

func (t *declTree) child(token string) *declTree {
	if t.next == nil {
		t.next = map[string]*declTree{}
	}
	if t.next[token] == nil {
		t.next[token] = &declTree{}
	}
	return t.next[token]
}

// bounded holds a text to MaxDocument bytes with its aliases written out, and to maxLevels
// (compilation.md §2.3). It writes nothing out: an alias adds what its anchor came to. A text with
// no alias is never too large. An identified embedded document counts where it stands, as the larger
// of its string and itself written out; its levels count from its own top. The refusal names a line
// of docs.
func bounded(docs []*yaml.Node, embedded []Embedded) error {
	w := measure(docs, embedded)
	return w.refusal()
}

// measure walks docs, with the embedded documents identified in them.
func measure(docs []*yaml.Node, embedded []Embedded) writtenOut {
	declared := &declTree{}
	for _, e := range embedded {
		p, err := ParsePath(e.Path)
		if err != nil || p.Format != "" { // the declarations' own check refuses it
			continue
		}
		t := declared.child(strconv.Itoa(p.Doc))
		for _, token := range p.Pointer {
			t = t.child(token)
		}
		t.here = true
	}
	w := writtenOut{anchored: map[*yaml.Node]extent{}}
	for i, d := range docs {
		w.at = declared.next[strconv.Itoa(i)]
		w.walk(d, 0)
	}
	return w
}

// refusal is the bound that what was walked is over, if one.
func (w *writtenOut) refusal() error {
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
		was := w.size
		w.document(n)
		w.add(n, max(0, len(n.Value)-(w.size-was))) // a read writes the string too, and it can be longer
	case yaml.MappingNode:
		collection = 1
		w.add(n, len(n.Content)/2)
	case yaml.SequenceNode:
		collection = 1
		w.add(n, len(n.Content))
	}
	w.nests(n, above+collection)
	at := w.at
	for i, c := range n.Content {
		w.at = nil
		switch {
		case at == nil:
		case n.Kind == yaml.DocumentNode:
			w.at = at
		case n.Kind == yaml.SequenceNode:
			w.at = at.next[strconv.Itoa(i)]
		case n.Kind == yaml.MappingNode && i%2 == 1:
			w.at = at.next[keyToken(n.Content[i-1])]
		}
		levels = max(levels, w.walk(c, above+collection))
	}
	w.at = at
	levels += collection
	if n.Anchor != "" {
		w.anchored[n] = extent{w.size - before, levels}
	}
	return levels
}

// document walks the embedded document that n holds, where one is identified there. What it nests is
// its own.
func (w *writtenOut) document(n *yaml.Node) {
	if w.at == nil || !w.at.here {
		return
	}
	inner, err := embeddedDocument(n)
	if err != nil {
		return // the declarations' own check refuses it
	}
	at, large, deep := w.at, w.largeAt, w.deepAt
	w.at = nil // a document holds no other identified one
	w.walk(inner, 0)
	w.at = at
	if w.largeAt != large {
		w.largeAt = n.Line
	}
	if w.deepAt != deep {
		w.deepAt = n.Line
	}
}

func (w *writtenOut) add(n *yaml.Node, bytes int) {
	w.size = min(w.size+bytes, saturated)
	if w.size > MaxDocument && w.largeAt == 0 {
		w.largeAt = n.Line
	}
}

func (w *writtenOut) nests(n *yaml.Node, levels int) {
	if levels > maxLevels && w.deepAt == 0 {
		w.deepAt = max(n.Line, 1) // a node that resolution placed has no line
	}
}
