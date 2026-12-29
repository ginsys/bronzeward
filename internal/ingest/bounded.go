package ingest

import (
	"errors"
	"fmt"

	"go.yaml.in/yaml/v3"
)

const (
	RuleTextTooLarge Rule = "text-too-large" // a text with aliases writes out to more than MaxDocument bytes
	RuleTextTooDeep  Rule = "text-too-deep"  // a text nests more than maxLevels deep
)

// maxLevels is how deep a text may nest: a typed change writes a pointer of MaxSteps steps and a
// value that nests MaxSteps deep (persistence-api.md §3.7).
const maxLevels = 2 * MaxSteps

// saturated is far over any limit: a size stops there, so that it cannot overflow.
const saturated = 1 << 30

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
}

// bounded holds a text to MaxDocument bytes with its aliases written out, and to maxLevels
// (compilation.md §2.3). It writes nothing out: an alias adds what its anchor came to. A text with
// no alias is never too large. The identified embedded documents count into the same total, and
// their levels from their own tops. The refusal names a line of docs.
func bounded(docs []*yaml.Node, embedded []Embedded) error {
	w := writtenOut{anchored: map[*yaml.Node]extent{}}
	for _, d := range docs {
		w.walk(d, 0)
	}
	met := map[*yaml.Node]bool{}
	for _, e := range embedded {
		p, err := ParsePath(e.Path)
		if err != nil {
			continue // the declarations' own check refuses it
		}
		n, ok := resolve(docs, p.Doc, p.Pointer)
		if !ok || met[n] {
			continue
		}
		met[n] = true
		inner, err := embeddedDocument(n)
		if err != nil {
			continue
		}
		large, deep := w.largeAt, w.deepAt
		w.size -= len(n.Value) // written out, the document stands for the string that holds it
		w.walk(inner, 0)
		if w.largeAt != large {
			w.largeAt = n.Line
		}
		if w.deepAt != deep {
			w.deepAt = n.Line
		}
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
		w.add(n, len(n.Value))
	case yaml.MappingNode:
		collection = 1
		w.add(n, len(n.Content)/2)
	case yaml.SequenceNode:
		collection = 1
		w.add(n, len(n.Content))
	}
	w.nests(n, above+collection)
	for _, c := range n.Content {
		levels = max(levels, w.walk(c, above+collection))
	}
	levels += collection
	if n.Anchor != "" {
		w.anchored[n] = extent{w.size - before, levels}
	}
	return levels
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
