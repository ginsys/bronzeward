package places

import (
	"bytes"
	"cmp"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// Sides is a lookup of every side of r that speaks of a key: at it, inside it, or about a block that it
// is inside of, in the order of the texts.
func (r Result) Sides() func(Key) []Side {
	held := map[Key][]Side{} // by the side's key, each thing that a text says there once
	take := func(sides ...Side) {
		for _, s := range sides {
			if !slices.ContainsFunc(held[s.Key], func(o Side) bool { return o.Text == s.Text && o.Says(s) }) {
				held[s.Key] = append(held[s.Key], s)
			}
		}
	}
	for _, s := range r.Settings {
		take(s.Winner)
		take(s.Beats...)
		take(s.Same...)
	}
	for _, f := range r.Refusals {
		take(f.Sides...)
		take(f.Beside...)
	}
	keys := slices.SortedFunc(maps.Keys(held), Key.compare)
	return func(k Key) (out []Side) {
		for _, m := range Meeting(keys, k) {
			for _, s := range held[m] {
				if s.about(k) {
					out = append(out, s)
				}
			}
		}
		slices.SortStableFunc(out, func(a, b Side) int { return cmp.Or(cmp.Compare(a.Text, b.Text), a.Key.compare(b.Key)) })
		return out
	}
}

// about reports whether s speaks of k. An empty block says nothing about what is inside it.
func (s Side) about(k Key) bool {
	return k.meets(s.Key) && !(k.inside(s.Key) && !s.absent && s.Node.Kind == yaml.MappingNode)
}

// Meets reports whether one of the two keys is the other or is inside it.
func (k Key) Meets(o Key) bool { return k.meets(o) }

// Compare orders keys by document, then by pointer.
func (k Key) Compare(o Key) int { return k.compare(o) }

// Deletes reports whether s takes the setting away.
func (s Side) Deletes() bool { return s.absent }

// Empty reports whether s is a block or a list with nothing in it.
func (s Side) Empty() bool {
	return !s.absent && deref(s.Node).Kind != yaml.ScalarNode && len(deref(s.Node).Content) == 0
}

// Says reports whether s and o say the same.
func (s Side) Says(o Side) bool { return s.absent == o.absent && (s.absent || s.value == o.value) }

// Stands reports whether the path p of the side's own text is in what s says, or s in what is at p.
func (s Side) Stands(p ingest.Path) bool {
	n := min(len(p.Pointer), len(s.at.Pointer))
	return p.Doc == s.at.Doc && slices.Equal(p.Pointer[:n], s.at.Pointer[:n])
}

// YAML is what s says as its text spells it, "" for a delete. It holds the name of a reference and not
// its value, and no comment.
func (s Side) YAML() (string, error) {
	if s.absent {
		return "", nil
	}
	var clean func(n *yaml.Node) *yaml.Node
	clean = func(n *yaml.Node) *yaml.Node {
		n = deref(n)
		out := plain(n)
		for _, c := range n.Content {
			out.Content = append(out.Content, clean(c))
		}
		return out
	}
	out := clean(s.Node)
	spell(out, false) // an alias of an empty null is a null of its own here
	return asYAML(out)
}

// asYAML is n as YAML that reads back as n. The library writes some blocks of text so that they do not;
// those are quoted. The line break at the end is there only where it belongs to a block.
func asYAML(n *yaml.Node) (string, error) {
	var quote func(n *yaml.Node)
	quote = func(n *yaml.Node) {
		if n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 || strings.Contains(n.Value, "\n") {
			n.Style = yaml.DoubleQuotedStyle
		}
		for _, c := range n.Content {
			quote(c)
		}
	}
	for quoted := false; ; quoted = true {
		if quoted {
			quote(n)
		}
		b, err := yaml.Marshal(n)
		if err != nil {
			return "", errors.New("places: a value that cannot be written")
		}
		for _, text := range []string{strings.TrimSuffix(string(b), "\n"), string(b)} {
			var back yaml.Node
			if quoted || yaml.Unmarshal([]byte(text), &back) == nil && len(back.Content) == 1 && same(n, back.Content[0]) {
				return text, nil
			}
		}
	}
}

func same(a, b *yaml.Node) bool {
	return a.Kind == b.Kind && a.Value == b.Value && slices.EqualFunc(a.Content, b.Content, same)
}

// Secret reports whether a reference stands in what s says, an embedded document of it included.
func (r Result) Secret(s Side) bool {
	var holds func(n *yaml.Node) bool
	holds = func(n *yaml.Node) bool {
		n = deref(n)
		if _, ok := r.embedded[n]; ok {
			var doc yaml.Node
			if err := yaml.Unmarshal([]byte(n.Value), &doc); err != nil || slices.ContainsFunc(doc.Content, holds) {
				return true
			}
		}
		return n.Tag == refTag || slices.ContainsFunc(n.Content, holds)
	}
	return holds(s.Node)
}

// Written is every side that t writes: each value, list, empty block and delete of each of its
// documents, also of one that t holds twice. No rule weighs them. A null gives none.
func Written(t Text) ([]Side, error) {
	r, err := read(0, t, breaks{})
	if err != nil {
		return nil, err
	}
	return r.sides, oneName(r.heads)
}

// Keys is the key of each setting that t holds, in order. A null has its key too, as
// else a null could be told from a value. An error is a text that cannot be read as settings.
func Keys(t Text) ([]Key, error) { return keys(t, breaks{nullCounts: true}) }

// Given is Keys without the nulls, which give no setting (compilation §6.4): for a text whose nulls the
// caller may tell from a value.
func Given(t Text) ([]Key, error) { return keys(t, breaks{}) }

func keys(t Text, brk breaks) ([]Key, error) {
	r, err := read(0, t, brk)
	if err != nil {
		return nil, err
	}
	var out []Key
	for _, s := range r.sides {
		out = append(out, s.Key)
	}
	slices.SortFunc(out, Key.compare)
	return slices.Compact(out), oneName(r.heads)
}

// At is the key of each setting of t that stands at, inside or around one of paths.
func At(t Text, paths []ingest.Path) ([]Key, error) {
	r, err := read(0, t, breaks{nullCounts: true})
	if err != nil {
		return nil, err
	}
	var out []Key
	for _, s := range r.sides {
		if slices.ContainsFunc(paths, s.Stands) {
			out = append(out, s.Key)
		}
	}
	return out, nil
}

// Shown is every key that stands in the documents of b, the blocks around a setting included. It is nil
// where b does not parse. It follows no alias, which can go round: Talos writes none.
func Shown(b []byte) map[Key]bool {
	out := map[Key]bool{}
	for d := yaml.NewDecoder(bytes.NewReader(b)); ; {
		var doc yaml.Node
		if err := d.Decode(&doc); errors.Is(err, io.EOF) {
			return out
		} else if err != nil {
			return nil
		}
		if len(doc.Content) == 0 {
			continue
		}
		id := documentID(doc.Content[0])
		var walk func(n *yaml.Node, pointer string)
		walk = func(n *yaml.Node, pointer string) {
			out[Key{Document: id, Pointer: pointer}] = true
			if n.Kind == yaml.MappingNode {
				for i := 0; i+1 < len(n.Content); i += 2 {
					walk(n.Content[i+1], pointer+"/"+escape.Replace(deref(n.Content[i]).Value))
				}
			}
		}
		walk(doc.Content[0], "")
	}
}

// documentID is the Document of the keys of the document top.
func documentID(top *yaml.Node) string {
	id := escape.Replace(field(top, "kind"))
	if name := field(top, "name"); id != "" && name != "" {
		id += "/" + name
	}
	return id
}
