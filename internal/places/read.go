package places

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
)

var escape = strings.NewReplacer("~", "~0", "/", "~1") // RFC 6901: "a/b" is one key

const refTag = "!bwref"

// head is a document of a text: what names it, as pairs of key and value.
type head struct {
	text     int
	document string
	names    []*yaml.Node
}

// reader reads one text as settings.
type reader struct {
	text     int
	decl     ingest.Declarations
	keys     map[string]string
	embedded map[*yaml.Node]string // the identified embedded documents, with their formats
	brk      breaks
	sides    []Side
	twice    []Refusal // documents that stand in the text more than once
	heads    []head
}

// read is what text i says, each setting once. A setting is a scalar, a whole list, an empty block, or a
// "$patch: delete"; a document with nothing in it is an empty block too. A null says nothing, so a block
// that holds only nulls is empty.
func read(i int, t Text, brk breaks) (*reader, error) {
	r := &reader{text: i, decl: t.Body.Declarations(), keys: t.Keys, embedded: map[*yaml.Node]string{}, brk: brk}
	formats := map[string]string{} // by path
	for _, e := range r.decl.Embedded {
		formats[e.Path] = e.Format
	}
	seen := map[string][]Side{}
	d := yaml.NewDecoder(bytes.NewReader(t.Body.Documents()))
	for n := 0; ; n++ {
		var doc yaml.Node
		err := d.Decode(&doc)
		if errors.Is(err, io.EOF) {
			for _, id := range slices.Sorted(maps.Keys(seen)) { // the same order on every call
				if all := seen[id]; len(all) > 1 {
					r.twice = append(r.twice, Refusal{Rule: RuleDocumentTwice, Key: Key{Document: id}, Sides: all})
				}
			}
			return r, nil
		}
		if err != nil {
			return nil, fmt.Errorf("places: text %d does not parse", i)
		}
		if len(doc.Content) == 0 || doc.Content[0].ShortTag() == "!!null" {
			continue // an empty document says nothing, and nor does a null
		}
		top := doc.Content[0]
		if top.Kind == yaml.MappingNode && len(top.Content) == 0 {
			continue // an empty block is an empty document
		}
		if err := sound(top); err != nil {
			return nil, fmt.Errorf("places: text %d: %w", i, err)
		}
		if len(formats) > 0 {
			r.embed(top, ingest.Path{Doc: n}, formats)
		}
		id := documentID(top)
		says, err := r.document(top, ingest.Path{Doc: n}, id)
		if err != nil {
			return nil, fmt.Errorf("places: text %d: %w", i, err)
		}
		// A document that holds only a version is not counted: it has no kind and would look like a
		// second v1alpha1 document.
		if says && !(id == "" && onlyNames(top, id)) {
			seen[id] = append(seen[id], Side{Text: i, Key: Key{Document: id}, Node: top})
		}
	}
}

// Paths is where keys stand in the text s: for each of them its pointer in each document that it names and
// that holds it, or the pointer of what holds it there, a delete or a block of text. Each path is there
// once, document by document in stream order; within a document a block is before what is inside it, and
// that in the order of the text.
func Paths(s ingest.Sanitized, keys ...Key) []string {
	named := map[string]*asked{} // the keys of each document
	for _, k := range keys {
		if named[k.Document] == nil {
			named[k.Document] = &asked{}
		}
		named[k.Document].add(strings.Split(k.Pointer, "/")[1:])
	}
	var out []string
	d := yaml.NewDecoder(bytes.NewReader(s.Documents()))
	for n := 0; ; n++ {
		var doc yaml.Node
		if d.Decode(&doc) != nil {
			return out
		}
		if len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode || len(doc.Content[0].Content) == 0 {
			continue
		}
		if a := named[documentID(doc.Content[0])]; a != nil {
			a.stand(doc.Content[0], "", func(at string) { out = append(out, fmt.Sprintf("doc[%d]%s", n, at)) })
		}
	}
}

// asked is some keys of one document, part by part, so that one walk over a document finds them all.
type asked struct {
	here  bool // a key ends here
	below map[string]*asked
}

func (a *asked) add(parts []string) {
	if len(parts) == 0 {
		a.here = true
		return
	}
	if a.below == nil {
		a.below = map[string]*asked{}
	}
	if a.below[parts[0]] == nil {
		a.below[parts[0]] = &asked{}
	}
	a.below[parts[0]].add(parts[1:])
}

// stand gives stood each place at or under n, which is at, where one of a's keys stands.
func (a *asked) stand(n *yaml.Node, at string, stood func(string)) {
	var held []string // the parts of a that n holds, in its order
	var values []*yaml.Node
	for i := 0; n.Kind == yaml.MappingNode && i+1 < len(n.Content); i += 2 {
		if part := escape.Replace(deref(n.Content[i]).Value); a.below[part] != nil {
			held, values = append(held, part), append(values, deref(n.Content[i+1]))
		}
	}
	// A key ends here and n says something, or one goes on, n does not hold it and n takes its place: a
	// delete or a block of text.
	if a.here && n.ShortTag() != "!!null" ||
		len(held) < len(a.below) && (n.Kind == yaml.ScalarNode || field(n, "$patch") == "delete") {
		stood(at)
	}
	for i, part := range held {
		a.below[part].stand(values[i], at+"/"+part, stood)
	}
}

// embed finds the embedded documents under n. An alias of one is one too, as it is the same node.
func (r *reader) embed(n *yaml.Node, at ingest.Path, formats map[string]string) {
	if format, ok := formats[at.String()]; ok {
		r.embedded[deref(n)] = format
	}
	for i, c := range n.Content {
		switch {
		case n.Kind == yaml.SequenceNode:
			r.embed(c, below(at, strconv.Itoa(i)), formats)
		case i%2 == 1:
			r.embed(c, below(at, deref(n.Content[i-1]).Value), formats)
		}
	}
}

// sound refuses a document that is no block of settings, is named by a reference or has a null as its
// kind or name, a key that is null, and what the rules give no meaning: a merge key, a "$patch" that is
// no delete, and any "$patch" inside a list.
func sound(top *yaml.Node) error {
	if top.Kind != yaml.MappingNode {
		return errors.New("a document that is no block of settings")
	}
	kind := field(top, "kind") // once: it is read for every key of the document
	var walk func(n *yaml.Node, inList bool) error
	walk = func(n *yaml.Node, inList bool) error {
		n = deref(n)
		for i, c := range n.Content {
			if n.Kind == yaml.MappingNode && i%2 == 0 {
				switch k := deref(c); {
				case k.ShortTag() == "!!merge":
					return errors.New("a merge key")
				case k.ShortTag() == "!!null":
					return errors.New("a key that is null")
				case k.Value != "$patch":
				case inList:
					return errors.New("a $patch inside a list, which counts whole")
				case deref(n.Content[i+1]).Value != "delete" || deref(n.Content[i+1]).Tag == refTag:
					return errors.New("a $patch that is no delete")
				}
				if k, v := deref(c).Value, deref(n.Content[i+1]); n == top && names(kind, k) {
					switch {
					case v.Tag == refTag:
						return errors.New("a document named by a reference")
					case v.ShortTag() == "!!null" && (k == "kind" || k == "name"):
						return errors.New("a document whose kind or name is null")
					}
				}
				continue
			}
			if err := walk(c, inList || n.Kind == yaml.SequenceNode); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(top, false)
}

// document reads the settings of one document. One that holds only a null version says nothing.
func (r *reader) document(top *yaml.Node, at ingest.Path, id string) (says bool, err error) {
	body := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	h := head{text: r.text, document: id}
	for i := 0; i+1 < len(top.Content); i += 2 {
		if k, v := deref(top.Content[i]), deref(top.Content[i+1]); names(id, k.Value) {
			if v.ShortTag() != "!!null" {
				h.names = append(h.names, k, v)
			}
		} else {
			body.Content = append(body.Content, k, top.Content[i+1])
		}
	}
	if len(h.names)+len(body.Content) == 0 {
		return false, nil
	}
	r.heads = append(r.heads, h)
	return true, r.setting(body, at, id)
}

// onlyNames reports whether the document top holds nothing but what names it.
func onlyNames(top *yaml.Node, id string) bool {
	for i := 0; i < len(top.Content); i += 2 {
		if !names(id, deref(top.Content[i]).Value) {
			return false
		}
	}
	return true
}

// names reports whether the key of a document says which document it is, and is no setting. Only the
// v1alpha1 document, which has no kind, is told apart by its version.
func names(id, key string) bool {
	return key == "apiVersion" || key == "kind" || key == "version" && id == "" || key == "name" && id != ""
}

func (r *reader) setting(n *yaml.Node, at ingest.Path, id string) error {
	n = deref(n)
	deletes := field(n, "$patch") == "delete"
	if n.Kind == yaml.MappingNode && !deletes && !r.onlyNulls(n) {
		for i := 0; i+1 < len(n.Content); i += 2 {
			if err := r.setting(n.Content[i+1], below(at, deref(n.Content[i]).Value), id); err != nil {
				return err
			}
		}
		return nil
	}
	if n.Kind == yaml.MappingNode && !deletes {
		n = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}
	if n.ShortTag() == "!!null" && !r.brk.nullCounts || deletes && r.brk.deleteUnseen {
		return nil
	}
	said := n
	if deletes {
		said = deletion() // what else its mapping holds says nothing: every delete says the same
	}
	value, err := r.canon(said)
	if err != nil {
		return err
	}
	var pointer strings.Builder
	for _, t := range at.Pointer {
		pointer.WriteString("/" + escape.Replace(t))
	}
	r.sides = append(r.sides, Side{Text: r.text, Key: Key{Document: id, Pointer: pointer.String()}, Node: n, at: at, value: value, absent: deletes})
	return nil
}

// onlyNulls reports whether a block holds nothing, or nothing but nulls, which say nothing.
func (r *reader) onlyNulls(n *yaml.Node) bool {
	for i := 1; i < len(n.Content); i += 2 {
		if deref(n.Content[i]).ShortTag() != "!!null" || r.brk.nullCounts {
			return false
		}
	}
	return true
}

// canon is equal for equal content: the order of a mapping's keys says nothing, and a reference is the
// secret and version behind it, not its name. A scalar counts as it is spelled: 1.10 and 1.1 are one
// number and two texts, and Talos says which it reads.
func (r *reader) canon(n *yaml.Node) (string, error) {
	n = deref(n)
	switch n.Kind {
	case yaml.MappingNode:
		var pairs []string
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := deref(n.Content[i])
			v, err := r.canon(n.Content[i+1])
			if err != nil {
				return "", err
			}
			pairs = append(pairs, fmt.Sprintf("%s %q: %s", k.ShortTag(), k.Value, v))
		}
		slices.Sort(pairs)
		return "{" + strings.Join(pairs, ", ") + "}", nil
	case yaml.SequenceNode:
		var items []string
		for _, c := range n.Content {
			v, err := r.canon(c)
			if err != nil {
				return "", err
			}
			items = append(items, v)
		}
		return "[" + strings.Join(items, ", ") + "]", nil
	}
	if n.Tag == refTag {
		secret, ok := r.keys[n.Value]
		if !ok {
			return "", fmt.Errorf("the secret behind reference %q is not given", n.Value)
		}
		d := r.decl.References[n.Value]
		return fmt.Sprintf("%s %q %d %s", refTag, secret, d.PinnedVersion(), d.Encoding), nil
	}
	out := fmt.Sprintf("%s %q", n.ShortTag(), n.Value)
	format, ok := r.embedded[n]
	if !ok {
		return out, nil
	}
	// An embedded document is compared by its content, as its references are part of its text, and by its
	// format: the same content in another one is another file.
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(n.Value), &doc); err != nil || len(doc.Content) == 0 {
		return "", errors.New("an embedded document that does not parse")
	}
	inner, err := r.canon(doc.Content[0])
	return "embedded " + format + " " + inner, err
}

func below(at ingest.Path, token string) ingest.Path {
	at.Pointer = append(slices.Clone(at.Pointer), token)
	return at
}

func deref(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

func field(m *yaml.Node, key string) string {
	if m.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(m.Content); i += 2 {
			if deref(m.Content[i]).Value == key {
				return deref(m.Content[i+1]).Value
			}
		}
	}
	return ""
}
