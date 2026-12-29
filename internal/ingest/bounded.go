package ingest

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

const (
	// a text with aliases writes out to more than MaxDocument bytes, or more than maxSpread stands
	// before its entries
	RuleTextTooLarge Rule = "text-too-large"
	RuleTextTooDeep  Rule = "text-too-deep" // a text nests more than maxLevels deep
)

// maxLevels is how deep a text may nest: a typed change writes a pointer of MaxSteps steps and a
// value that nests MaxSteps deep (persistence-api.md §3.7).
const maxLevels = 2 * MaxSteps

// maxSpread bounds what stands before the entries of a text, in all: each key counts the length of
// the path above it, each list item and further line of a value or comment its indentation.
const (
	maxSpread    = 8 * MaxDocument
	spreadDetail = "the text has too many settings that stand deep or under long names, so nest less or split it in two texts"
)

// saturated is far over any limit: a size stops there, so that two of them add up in an int.
const saturated = 1 << 29

// OverBounds is the refusal of err where a bound of a text refused it, by one of their two rules.
func OverBounds(err error) (*Refusal, bool) {
	var r *Refusal
	if errors.As(err, &r) && (r.Rule == RuleTextTooLarge || r.Rule == RuleTextTooDeep) {
		return r, true
	}
	return nil, false
}

// spot is where a node stands: the collections above it and the length of the path to it.
type spot struct{ above, path int }

// spread is what stands before the entries of a node, with the keys and the indented lines that it
// comes from: at another place each key and line counts that much more or less.
type spread struct{ sum, keys, lines int }

// extent is what a node comes to with its aliases written out, at the place of its anchor.
type extent struct {
	size, levels int
	spread       spread
	at           spot
}

// writtenOut is what a text comes to with its aliases written out: the bytes of its keys, values,
// comments and written tags, and one for each entry; and what stands before the entries.
type writtenOut struct {
	size            int
	spread          spread
	aliased         bool
	anchored        map[*yaml.Node]extent
	largeAt, deepAt int // the line at which a limit is first passed, or 0
	spreadAt        int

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

// bounded holds a text to MaxDocument bytes with its aliases written out, to maxSpread before its
// entries and to maxLevels (compilation.md §2.3). It writes nothing out: an alias adds what its
// anchor came to. A text with no alias is never too large by its bytes. An identified embedded
// document counts where it stands, as the larger of its string and itself written out; its levels
// count from its own top. The refusal names a line of docs.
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
		w.walk(d, spot{})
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
	case w.spreadAt > 0:
		return &Refusal{Rule: RuleTextTooLarge, Paths: []string{fmt.Sprintf("line %d", w.spreadAt)}, Detail: spreadDetail}
	}
	return nil
}

// walk adds n, which stands at p, and returns how many levels it nests.
func (w *writtenOut) walk(n *yaml.Node, p spot) (levels int) {
	before, was := w.size, w.spread
	w.add(n, len(n.HeadComment)+len(n.LineComment)+len(n.FootComment))
	for _, c := range [...]string{n.HeadComment, n.FootComment} {
		if c != "" {
			w.indented(n, p, strings.Count(c, "\n")+1)
		}
	}
	if n.Kind == yaml.AliasNode {
		e := w.anchored[n.Alias] // walked already: an anchor stands before its aliases, and no alias is cyclic
		w.aliased = true
		w.add(n, e.size)
		w.nests(n, p.above+e.levels)
		w.spread.keys = min(w.spread.keys+e.spread.keys, saturated)
		w.spread.lines = min(w.spread.lines+e.spread.lines, saturated)
		w.stands(n, max(0, e.spread.sum+times(e.spread.keys, p.path-e.at.path)+times(e.spread.lines, 2*(p.above-e.at.above))))
		return e.levels
	}
	if n.Style&yaml.TaggedStyle != 0 {
		w.add(n, len(n.Tag))
	}
	collection := 0
	switch n.Kind {
	case yaml.ScalarNode:
		size, held := w.size, w.spread
		w.document(n)
		w.add(n, max(0, len(n.Value)-(w.size-size))) // a read writes the string too, and it can be longer
		own := w.spread.sum - held.sum               // of the embedded document; the string's lines count if larger
		w.spread = held
		lines := strings.Count(n.Value, "\n")
		w.indented(n, p, lines)
		w.stands(n, max(0, own-times(2*p.above, lines)))
	case yaml.MappingNode:
		collection = 1
		w.add(n, len(n.Content)/2)
	case yaml.SequenceNode:
		collection = 1
		w.add(n, len(n.Content))
	}
	w.nests(n, p.above+collection)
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
		below := spot{p.above + collection, p.path}
		switch {
		case n.Kind == yaml.SequenceNode:
			w.indented(c, p, 1)
			below.path = min(p.path+2, saturated)
		case n.Kind == yaml.MappingNode && i%2 == 0:
			w.spread.keys = min(w.spread.keys+1, saturated)
			w.stands(c, p.path)
		case n.Kind == yaml.MappingNode:
			below.path = min(p.path+named(n.Content[i-1]), saturated)
		}
		levels = max(levels, w.walk(c, below))
	}
	w.at = at
	levels += collection
	if n.Anchor != "" {
		w.anchored[n] = extent{w.size - before, levels, spread{w.spread.sum - was.sum, w.spread.keys - was.keys, w.spread.lines - was.lines}, p}
	}
	return levels
}

// named is what a key adds to the path of what stands under it.
func named(key *yaml.Node) int {
	if key.Kind == yaml.AliasNode {
		key = key.Alias
	}
	return max(2, len(key.Value)+1)
}

// indented adds lines that are written at the indentation of p.
func (w *writtenOut) indented(n *yaml.Node, p spot, lines int) {
	w.spread.lines = min(w.spread.lines+lines, saturated)
	w.stands(n, times(2*p.above, lines))
}

// stands adds to what stands before the entries.
func (w *writtenOut) stands(n *yaml.Node, bytes int) {
	w.spread.sum = min(w.spread.sum+bytes, saturated)
	if w.spread.sum > maxSpread && w.spreadAt == 0 {
		w.spreadAt = max(n.Line, 1)
	}
}

// times is a product that stops at saturated, either way.
func times(a, b int) int {
	return int(max(-saturated, min(int64(a)*int64(b), saturated)))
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
	at, large, deep, wide := w.at, w.largeAt, w.deepAt, w.spreadAt
	w.at = nil // a document holds no other identified one
	w.walk(inner, spot{})
	w.at = at
	if w.spreadAt != wide {
		w.spreadAt = max(n.Line, 1)
	}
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
