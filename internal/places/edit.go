package places

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// Act is what a waiting change does to a place's own text (persistence-api.md §3.7).
type Act string

const (
	ActSet      Act = "set"
	ActUnset    Act = "unset"
	ActLeaveOut Act = "leave-out"
)

// Change is one waiting change of one place. Value is the text of a set: a value that ingest.Type let
// through. Edit does not judge it again; what it does with another text is not defined. Card is a set
// of one network card's address instead of a setting; its Key is then CardList.
type Change struct {
	Act   Act
	Key   Key
	Value string
	Card  *Card
}

// Unfit is a change that the own text has no room for, and why. The reason names settings and never
// a value: the comparison shows it to people.
type Unfit struct {
	Change Change
	Reason string
}

// maxEdited is the longest text that Edit gives: each line carries the indentation of its depth, so a
// short value can be written very long.
const maxEdited = 8 * ingest.MaxDocument

// ErrTooLong is changes that make a text longer than that, or one over a bound of a text
// (compilation.md §2.3).
var ErrTooLong = errors.New("places: the changes make the text too long")

// Edit gives the own text of one place with its waiting changes applied, and the changes that do not
// fit it. body is the zero value where the place has no own text, and so is the result where nothing
// is left. The references keep their names. The stored text does not change. An error is a text that
// cannot be read as settings, or ErrTooLong.
//
// The Value of a set is one that ingest.Type let through (see Change). Only a reference is looked for
// again. The write refuses an alias since API revision 58; a row stored before it can still hold one,
// and such a value can grow here without bound, so a caller judges a stored value with ingest.Type
// first.
func Edit(body ingest.Sanitized, changes []Change) (ingest.Sanitized, []Unfit, error) {
	e, err := open(body)
	if err != nil {
		return ingest.Sanitized{}, nil, err
	}
	name := func(c Change) string {
		if c.Card == nil {
			return ""
		}
		return c.Card.Name
	}
	sorted := slices.Clone(changes)
	slices.SortFunc(sorted, func(a, b Change) int {
		return cmp.Or(a.Key.compare(b.Key), cmp.Compare(a.Act, b.Act), cmp.Compare(a.Value, b.Value), cmp.Compare(name(a), name(b)))
	})
	stored := &editor{embedded: map[*yaml.Node]string{}}
	if slices.ContainsFunc(sorted, func(c Change) bool { return c.Card != nil }) {
		if stored, err = open(body); err != nil {
			return ingest.Sanitized{}, nil, err
		}
	}
	var unfit []Unfit
	for _, c := range sorted {
		var reason string
		if c.Card != nil {
			reason = e.card(c.Card, stored)
		} else {
			reason = e.apply(c)
		}
		if reason != "" {
			unfit = append(unfit, Unfit{Change: c, Reason: reason})
		}
	}
	e.prune()
	out, err := e.write()
	return out, unfit, err
}

// Says reports whether the own text body says something at the setting k or inside it. Where instead
// it leaves out as a whole a block or document that holds k, under names that one. An error is a
// text that cannot be read as settings.
func Says(body ingest.Sanitized, k Key) (says bool, under string, err error) {
	e, err := open(body)
	if err != nil {
		return false, "", err
	}
	tokens, _ := ingest.PointerTokens(k.Pointer)
document:
	for _, cur := range e.docs {
		if documentID(cur) != k.Document {
			continue
		}
		for i, token := range tokens {
			if field(cur, "$patch") == "delete" {
				under = k.block(i)
				continue document
			}
			child := member(cur, token)
			// A null says nothing, and nothing stands inside a value or a list.
			if child == nil || child.ShortTag() == "!!null" || i < len(tokens)-1 && child.Kind != yaml.MappingNode {
				continue document
			}
			cur = child
		}
		return true, "", nil
	}
	return false, under, nil
}

// block names the block that holds k after n of its steps: the document where n is 0.
func (k Key) block(n int) string {
	switch {
	case n > 0:
		return "/" + strings.Join(strings.Split(k.Pointer[1:], "/")[:n], "/")
	case k.Document != "":
		return k.Document
	}
	return "the document"
}

// editor holds the documents of an own text while the changes go in.
type editor struct {
	docs     []*yaml.Node // nil where a change took the document away
	decl     ingest.Declarations
	embedded map[*yaml.Node]string // the embedded documents of docs, with their formats
	twice    []Refusal
	removed  []removal
}

// removal is a setting taken out: its document and the blocks on the way to it.
type removal struct {
	doc int
	way []step
}

// step is one block on the way, and the block that holds it.
type step struct{ parent, block *yaml.Node }

// open reads body as the rules read it, and copies its documents so that each stands for itself:
// no alias, no comment, and no document that says nothing at all, which read passes over too.
func open(body ingest.Sanitized) (*editor, error) {
	e := &editor{decl: body.Declarations(), embedded: map[*yaml.Node]string{}}
	keys := map[string]string{} // no secret is compared here, so a name stands for itself
	for name := range e.decl.References {
		keys[name] = name
	}
	r, err := read(0, Text{Body: body, Keys: keys}, breaks{})
	if err == nil {
		err = oneName(r.heads)
	}
	if err != nil {
		return nil, err
	}
	e.twice = r.twice
	formats := map[string]string{}
	for _, m := range e.decl.Embedded {
		formats[m.Path] = m.Format
	}
	d := yaml.NewDecoder(bytes.NewReader(body.Documents()))
	for n := 0; ; n++ {
		var doc yaml.Node
		if err := d.Decode(&doc); errors.Is(err, io.EOF) {
			return e, nil
		} else if err != nil {
			return nil, errors.New("places: the own text does not parse")
		}
		if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode || silent(doc.Content[0]) {
			continue
		}
		found := &reader{embedded: map[*yaml.Node]string{}}
		if len(formats) > 0 {
			found.embed(doc.Content[0], ingest.Path{Doc: n}, formats)
		}
		e.docs = append(e.docs, e.copy(doc.Content[0], found.embedded))
	}
}

// silent reports whether a document is empty, or holds only what would name it, as null.
func silent(d *yaml.Node) bool {
	id := documentID(d)
	for i := 0; i+1 < len(d.Content); i += 2 {
		if !names(id, deref(d.Content[i]).Value) || deref(d.Content[i+1]).ShortTag() != "!!null" {
			return false
		}
	}
	return true
}

func (e *editor) copy(n *yaml.Node, embedded map[*yaml.Node]string) *yaml.Node {
	n = deref(n)
	out := plain(n)
	// A block keeps its style: ingestion stores only a text that writes back the same (encodeStable).
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 {
			// A key is a text only, also as an alias of an embedded document.
			out.Content = append(out.Content, plain(deref(c)))
			continue
		}
		out.Content = append(out.Content, e.copy(c, embedded))
	}
	if format, ok := embedded[n]; ok {
		e.embedded[out] = format
	}
	return out
}

// find gives the place of a document in docs, -1 for none. A version can stand in a document of its
// own beside the settings (see read), and the changes go in the one with the settings.
func (e *editor) find(document string) int {
	is := func(d *yaml.Node) bool { return d != nil && documentID(d) == document }
	if at := slices.IndexFunc(e.docs, func(d *yaml.Node) bool { return is(d) && !onlyNames(d, document) }); at >= 0 {
		return at
	}
	return slices.IndexFunc(e.docs, is)
}

// says reports whether a document holds more than what names it, nulls aside.
func says(d *yaml.Node, document string) bool {
	for i := 0; i+1 < len(d.Content); i += 2 {
		if !names(document, d.Content[i].Value) && d.Content[i+1].ShortTag() != "!!null" {
			return true
		}
	}
	return false
}

// apply does one change, or says why the own text has no room for it.
func (e *editor) apply(c Change) string {
	var tokens []string
	if c.Key.Pointer != "" {
		for _, t := range strings.Split(c.Key.Pointer[1:], "/") {
			tokens = append(tokens, strings.NewReplacer("~1", "/", "~0", "~").Replace(t))
		}
	}
	// about names the setting; refuse names with it the block or document that stands against it.
	about := func(why string) string {
		return strings.TrimSpace(c.Key.Document+" "+c.Key.Pointer) + ": " + why
	}
	refuse := func(n int, why string) string {
		block := "the document"
		if n > 0 {
			block = "/" + strings.Join(strings.Split(c.Key.Pointer[1:], "/")[:n], "/")
		}
		return about(block + " " + why)
	}
	if slices.ContainsFunc(e.twice, func(r Refusal) bool { return r.Key.Document == c.Key.Document }) {
		return refuse(0, "stands more than once in this place's own text")
	}
	var value *yaml.Node
	if c.Act == ActSet {
		if len(tokens) == 0 {
			return refuse(0, "takes no typed value as a whole")
		}
		var why string
		if value, why = e.typed(c.Value); why != "" {
			return about(why)
		}
	}
	at := e.find(c.Key.Document)
	if at < 0 {
		if c.Act == ActUnset {
			return ""
		}
		d := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		for _, s := range ingest.DocumentHead(c.Key.Document) {
			d.Content = append(d.Content, str(s))
		}
		at = len(e.docs)
		e.docs = append(e.docs, d)
	}
	top := e.docs[at]
	if len(tokens) == 0 { // the document itself
		var named []*yaml.Node
		for i := 0; i+1 < len(top.Content); i += 2 {
			if names(c.Key.Document, top.Content[i].Value) {
				// As text also where the stored name is a plain number, boolean or date, which
				// Talos reads as written: the search of a delete takes names that are strings.
				// Any other kind stays as it is, and its delete stays refused.
				name := top.Content[i+1]
				if slices.Contains([]string{"!!int", "!!bool", "!!float", "!!timestamp"}, name.ShortTag()) {
					name = str(name.Value)
				}
				named = append(named, top.Content[i], name)
			}
		}
		if c.Act == ActUnset {
			e.docs[at] = nil
		} else {
			top.Content = append(named, deletion().Content...)
		}
		return ""
	}
	var way []step
	cur := top
	for i, token := range tokens {
		if field(cur, "$patch") == "delete" {
			if c.Act == ActLeaveOut {
				return "" // left out already
			}
			return refuse(i, "is left out as a whole by this place's own text")
		}
		child := member(cur, token)
		if i == len(tokens)-1 {
			switch {
			case c.Act == ActSet:
				put(cur, token, value)
			case c.Act == ActLeaveOut:
				put(cur, token, deletion())
			case child != nil && child.ShortTag() != "!!null": // a null says nothing
				drop(cur, child)
				e.removed = append(e.removed, removal{doc: at, way: way})
			}
			return ""
		}
		if child == nil || child.ShortTag() == "!!null" {
			if c.Act == ActUnset {
				return ""
			}
			child = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			put(cur, token, child)
		}
		if child.Kind != yaml.MappingNode {
			return refuse(i+1, "holds a value or a list, so nothing stands inside it")
		}
		way = append(way, step{parent: cur, block: child})
		cur = child
	}
	return ""
}

// typed gives the value that a typed text stands for, or why the own text takes none. A reference
// goes first, in any of its documents, as in the write: that guards a secret.
func (e *editor) typed(text string) (*yaml.Node, string) {
	var docs []*yaml.Node
	var broken error
	for d := yaml.NewDecoder(strings.NewReader(text)); broken == nil; {
		var doc yaml.Node
		if broken = d.Decode(&doc); broken == nil {
			docs = append(docs, &doc)
		}
	}
	if slices.ContainsFunc(docs, referenceIn) {
		return nil, "the typed value holds a reference"
	}
	if !errors.Is(broken, io.EOF) || len(docs) == 0 || len(docs[0].Content) == 0 {
		return nil, "the typed value cannot be read"
	}
	return e.copy(docs[0].Content[0], nil), ""
}

// referenceIn reports whether a node or one below it holds a reference. An alias is not followed:
// what it names is below the same document.
func referenceIn(n *yaml.Node) bool {
	return ingest.HoldsReference(n) || slices.ContainsFunc(n.Content, referenceIn)
}

// prune takes away the blocks and documents that the removals left with nothing.
func (e *editor) prune() {
	empty := &reader{}
	for _, r := range e.removed {
		for _, s := range slices.Backward(r.way) {
			if empty.onlyNulls(s.block) {
				drop(s.parent, s.block)
			}
		}
		if d := e.docs[r.doc]; d != nil && !says(d, documentID(d)) {
			e.docs[r.doc] = nil
		}
	}
}

// write gives the documents as one stored text, with the declarations that it still uses.
func (e *editor) write() (ingest.Sanitized, error) {
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	decl := ingest.Declarations{References: map[string]ingest.Reference{}}
	use := func(name string) { decl.References[name] = e.decl.References[name] }
	n := 0
	for _, d := range e.docs {
		if d == nil {
			continue
		}
		var walk func(*yaml.Node, ingest.Path) error
		walk = func(node *yaml.Node, at ingest.Path) error {
			if node.Tag == refTag {
				use(node.Value)
			}
			if format, ok := e.embedded[node]; ok {
				decl.Embedded = append(decl.Embedded, ingest.Embedded{Path: at.String(), Format: format})
				var inner yaml.Node
				if err := yaml.Unmarshal([]byte(node.Value), &inner); err != nil {
					return errors.New("places: an embedded document does not parse")
				}
				return walk(&inner, at)
			}
			for i, c := range node.Content {
				token := strconv.Itoa(i)
				if node.Kind == yaml.MappingNode && i%2 == 1 {
					token = node.Content[i-1].Value
				}
				if err := walk(c, below(at, token)); err != nil {
					return err
				}
			}
			return nil
		}
		if err := walk(d, ingest.Path{Doc: n}); err != nil {
			return ingest.Sanitized{}, err
		}
		spell(d, false)
		if err := enc.Encode(d); err != nil {
			return ingest.Sanitized{}, errors.New("places: the edited text does not encode")
		}
		n++
	}
	if n == 0 {
		return ingest.Sanitized{}, nil
	}
	if b.Len() > maxEdited { // before it is parsed again
		return ingest.Sanitized{}, ErrTooLong
	}
	// With the bounds: each change can be inside them and not all of them together.
	out, err := ingest.Stored(b.String(), decl)
	if _, over := ingest.OverBounds(err); over {
		return ingest.Sanitized{}, ErrTooLong
	}
	if err != nil {
		return ingest.Sanitized{}, fmt.Errorf("places: the edited text: %w", err)
	}
	return out, nil
}

func str(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s} }

// deletion is the block that says a setting is left out.
func deletion() *yaml.Node {
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{str("$patch"), str("delete")}}
}

// put sets the member of a block, and adds it where the block has none.
func put(block *yaml.Node, key string, value *yaml.Node) {
	for i := 0; i+1 < len(block.Content); i += 2 {
		if block.Content[i].Value == key {
			block.Content[i+1] = value
			return
		}
	}
	block.Content = append(block.Content, str(key), value)
}

// drop takes a member out of a block, by its value.
func drop(block, value *yaml.Node) {
	for i := 0; i+1 < len(block.Content); i += 2 {
		if block.Content[i+1] == value {
			block.Content = slices.Delete(block.Content, i, i+2)
			return
		}
	}
}
