package places

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strconv"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// References lists where body holds a reference, an embedded document's at the setting that holds
// it. It walks the text alone, so it answers for one that does not read as places too.
func References(body ingest.Sanitized) ([]Key, error) {
	formats := map[string]string{} // by path
	for _, e := range body.Declarations().Embedded {
		formats[e.Path] = e.Format
	}
	r := &reader{embedded: map[*yaml.Node]string{}} // the holders, an alias's too
	var out []Key
	d := yaml.NewDecoder(bytes.NewReader(body.Documents()))
	for n := 0; ; n++ {
		var doc yaml.Node
		if err := d.Decode(&doc); errors.Is(err, io.EOF) {
			return out, nil
		} else if err != nil {
			return nil, errors.New("places: a stored text does not parse")
		}
		if len(doc.Content) == 0 {
			continue
		}
		top := doc.Content[0]
		r.embed(top, ingest.Path{Doc: n}, formats)
		id := escape.Replace(field(top, "kind"))
		if name := field(top, "name"); id != "" && name != "" {
			id += "/" + name
		}
		open := map[*yaml.Node]bool{} // so an alias cycle ends
		var walk func(n *yaml.Node, pointer string)
		walk = func(n *yaml.Node, pointer string) {
			if n = deref(n); open[n] {
				return
			}
			open[n] = true
			defer delete(open, n)
			if _, holds := r.embedded[n]; n.Tag == refTag || holds && embedsRef(n.Value) {
				out = append(out, Key{Document: id, Pointer: pointer})
				return
			}
			for i, c := range n.Content {
				switch {
				case n.Kind == yaml.SequenceNode:
					walk(c, pointer+"/"+strconv.Itoa(i))
				case i%2 == 0:
				case deref(n.Content[i-1]).ShortTag() == "!!merge":
					// The keys of a merged block, or of each block of a list of them, are read here.
					if m := deref(c); m.Kind == yaml.SequenceNode {
						for _, block := range m.Content {
							walk(block, pointer)
						}
					} else {
						walk(m, pointer)
					}
				default:
					walk(c, pointer+"/"+escape.Replace(deref(n.Content[i-1]).Value))
				}
			}
		}
		walk(top, "")
	}
}

// embedsRef reports whether the embedded document text holds a reference, however its tag is
// written. One that does not parse counts as holding one.
func embedsRef(text string) bool {
	var doc yaml.Node
	if yaml.Unmarshal([]byte(text), &doc) != nil {
		return true
	}
	var holds func(n *yaml.Node) bool
	holds = func(n *yaml.Node) bool { return n.Tag == refTag || slices.ContainsFunc(n.Content, holds) }
	return holds(&doc)
}
