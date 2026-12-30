package places

import (
	"bytes"
	"errors"
	"fmt"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// target is what a reference stands for: two references are one only where all of it is equal.
type target struct {
	key  string
	decl ingest.Reference
}

// writer builds the finished text.
type writer struct {
	texts    []Text
	embedded map[*yaml.Node]string // the embedded documents of the texts, with their formats
	docs     []*yaml.Node
	members  map[*yaml.Node]map[string]*yaml.Node // of the blocks that put has been in
	index    map[string]int                       // the place of a document in docs, by its identity
	secrets  map[string]target
	decl     ingest.Declarations
}

// WriteOut writes the settings as one text, one document for each kind and name, and gives the secret
// behind each of its references. Nothing is to be laid over or under it: the generated base is one of
// the texts. The order of the texts decides only in which order the documents stand.
//
// It refuses a result that holds a refusal, and one with nothing in it.
func (r Result) WriteOut() (ingest.Sanitized, map[string]string, error) {
	if len(r.Refusals) > 0 {
		return ingest.Sanitized{}, nil, fmt.Errorf("places: %d settings are refused", len(r.Refusals))
	}
	w := &writer{texts: r.texts, embedded: r.embedded, index: map[string]int{}, secrets: map[string]target{},
		members: map[*yaml.Node]map[string]*yaml.Node{}}
	w.decl.References = map[string]ingest.Reference{}
	written := map[string]bool{}
	for _, s := range r.Settings {
		if len(r.kept(s)) > 0 {
			written[s.Key.Document] = true
		}
	}
	for _, h := range r.heads {
		if written[h.document] {
			w.head(h)
		}
	}
	for _, s := range r.Settings {
		for _, at := range r.kept(s) {
			if err := w.put(s, at); err != nil {
				return ingest.Sanitized{}, nil, err
			}
		}
	}
	var b bytes.Buffer
	e := yaml.NewEncoder(&b)
	e.SetIndent(2)
	for _, d := range w.docs {
		spell(d, false)
		if err := e.Encode(d); err != nil {
			return ingest.Sanitized{}, nil, errors.New("places: the finished text does not encode")
		}
	}
	out, err := ingest.Rebuilt(b.String(), w.decl)
	if err != nil {
		return ingest.Sanitized{}, nil, fmt.Errorf("places: the finished text: %w", err)
	}
	keys := map[string]string{}
	for name, s := range w.secrets {
		keys[name] = s.key
	}
	return out, keys, nil
}

// kept is the paths that a setting leaves in the finished text. A deleted setting leaves the blocks it
// was taken out of, as Talos does: for each text that gave it, the innermost block that no delete at
// least as strong as that text takes away too.
func (r Result) kept(s Setting) [][]string {
	if !s.Winner.absent {
		return [][]string{s.Winner.at.Pointer}
	}
	var out [][]string
	deletes := slices.DeleteFunc(append([]Side{s.Winner}, slices.Concat(s.Same, s.Beats)...), func(d Side) bool { return !d.absent })
	for _, given := range s.Beats {
		var widest *ingest.Path
		for _, d := range deletes {
			covers := d.Key == given.Key || given.Key.inside(d.Key)
			a, b := r.texts[given.Text], r.texts[d.Text]
			if covers && a.At.Kind <= b.At.Kind && !hides(a, b, breaks{}) && (widest == nil || len(d.at.Pointer) < len(widest.Pointer)) {
				widest = &d.at
			}
		}
		if !given.absent && widest != nil && len(widest.Pointer) > 0 {
			out = append(out, widest.Pointer[:len(widest.Pointer)-1])
		}
	}
	return out
}

// head starts a document, or adds what names it where an earlier text left that out.
func (w *writer) head(h head) {
	i, ok := w.index[h.document]
	if !ok {
		i = len(w.docs)
		w.index[h.document] = i
		w.docs = append(w.docs, &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"})
	}
	for j := 0; j < len(h.names); j += 2 {
		if key := h.names[j]; member(w.docs[i], key.Value) == nil {
			w.docs[i].Content = append(w.docs[i].Content, plain(key), plain(h.names[j+1]))
		}
	}
}

// put writes one setting at its path, or only the block at the path where the setting is a delete. A
// value or a list on the way there has no room for that block. It is written before, by the order of the keys.
func (w *writer) put(s Setting, at []string) error {
	i := w.index[s.Key.Document]
	m := w.docs[i]
	block := s.Winner.absent || s.Winner.Node.Kind == yaml.MappingNode
	for n, token := range at {
		if m.Kind != yaml.MappingNode && s.Winner.absent {
			return nil
		} else if m.Kind != yaml.MappingNode {
			return fmt.Errorf("places: no place for %v", s.Key)
		}
		held := w.members[m]
		if held == nil {
			held = map[string]*yaml.Node{}
			for j := len(m.Content) - 2; j >= 0; j -= 2 {
				held[m.Content[j].Value] = m.Content[j+1]
			}
			w.members[m] = held
		}
		child := held[token]
		if child == nil {
			child = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"} // an empty block can get settings later
			if n == len(at)-1 && !block {
				var err error
				if child, err = w.copy(s.Winner.Node, s.Winner.Text, ingest.Path{Doc: i, Pointer: at}); err != nil {
					return err
				}
			}
			m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: token}, child)
			held[token] = child
		}
		m = child
	}
	return nil
}

// copy is a node of a text, for the path to in the finished one: each alias is what it names, each
// reference has its name there, and each embedded document is declared there.
func (w *writer) copy(n *yaml.Node, text int, to ingest.Path) (*yaml.Node, error) {
	n = deref(n)
	out := plain(n)
	for i, c := range n.Content {
		token := fmt.Sprint(i)
		if n.Kind == yaml.MappingNode {
			if i%2 == 0 {
				out.Content = append(out.Content, plain(deref(c)))
				continue
			}
			token = deref(n.Content[i-1]).Value
		}
		child, err := w.copy(c, text, below(to, token))
		if err != nil {
			return nil, err
		}
		out.Content = append(out.Content, child)
	}
	if n.Tag == refTag {
		out.Value = w.name(text, n.Value)
	}
	if format, ok := w.embedded[n]; ok {
		w.decl.Embedded = append(w.decl.Embedded, ingest.Embedded{Path: to.String(), Format: format})
		return out, w.rename(out, text)
	}
	return out, nil
}

// rename gives the references of an embedded document their names in the finished text. The document
// is written again only where a name changed.
func (w *writer) rename(n *yaml.Node, text int) error {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(n.Value), &doc); err != nil {
		return errors.New("places: an embedded document does not parse")
	}
	changed := false
	var walk func(*yaml.Node)
	walk = func(n *yaml.Node) {
		if n.Tag == refTag {
			name := w.name(text, n.Value)
			changed = changed || name != n.Value
			n.Value = name
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	if walk(&doc); !changed {
		return nil
	}
	spell(&doc, false)
	b, err := yaml.Marshal(&doc)
	if err != nil {
		return errors.New("places: an embedded document does not encode")
	}
	n.Value = string(b)
	return nil
}

// name is the name in the finished text of a text's reference: its own, or with a number behind it
// where that name stands for another secret already.
func (w *writer) name(text int, name string) string {
	s := target{w.texts[text].Keys[name], w.texts[text].Body.Declarations().References[name]}
	out := name
	for i := 2; ; i++ {
		if have, taken := w.secrets[out]; !taken || have == s {
			w.secrets[out], w.decl.References[out] = s, s.decl
			return out
		}
		out = fmt.Sprintf("%s-%d", name, i)
	}
}

// plain is a node without what is under it, its comments and its anchor.
func plain(n *yaml.Node) *yaml.Node {
	return &yaml.Node{Kind: n.Kind, Tag: n.Tag, Value: n.Value, Style: n.Style}
}

// spell gives a null without a text one, "null", where the encoder writes its block on one line:
// there it would read as an empty text. Elsewhere it stays, so that Differ sees no change.
func spell(n *yaml.Node, line bool) {
	line = line || n.Style&yaml.FlowStyle != 0
	if line && n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null" && n.Value == "" {
		n.Value = "null"
	}
	for _, c := range n.Content {
		spell(c, line)
	}
}

func member(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}
