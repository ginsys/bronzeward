package places

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
)

var escape = strings.NewReplacer("~", "~0", "/", "~1") // RFC 6901: "a/b" is one key

// reader reads one text as settings.
type reader struct {
	text     int
	decl     ingest.Declarations
	keys     map[string]string
	embedded map[string]bool // the paths of the identified embedded documents
	brk      breaks
	sides    []Side
}

// read is what text i says, each setting once, and its documents that stand there twice. A setting is a
// scalar, a whole list, an empty block, or a "$patch: delete"; a document with nothing in it is an
// empty block too. A null says nothing, so a block that holds only nulls is empty.
func read(i int, t Text, brk breaks) ([]Side, []Refusal, error) {
	r := &reader{text: i, decl: t.Body.Declarations(), keys: t.Keys, embedded: map[string]bool{}, brk: brk}
	for _, e := range r.decl.Embedded {
		r.embedded[e.Path] = true
	}
	var twice []Refusal
	seen := map[string]Side{}
	d := yaml.NewDecoder(bytes.NewReader(t.Body.Documents()))
	for n := 0; ; n++ {
		var doc yaml.Node
		err := d.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return r.sides, twice, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("places: text %d does not parse", i)
		}
		if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
			continue // an empty document says nothing
		}
		top := doc.Content[0]
		kind, name := field(top, "kind"), field(top, "name")
		id := kind
		if kind != "" && name != "" {
			id += "/" + name
		}
		here := Side{Text: i, Key: Key{Document: id}, Node: top}
		if first, ok := seen[id]; ok {
			twice = append(twice, Refusal{Rule: RuleDocumentTwice, Key: here.Key, Sides: []Side{first, here}})
		}
		seen[id] = here
		if err := r.document(top, ingest.Path{Doc: n}, id); err != nil {
			return nil, nil, fmt.Errorf("places: text %d: %w", i, err)
		}
	}
}

func (r *reader) document(top *yaml.Node, at ingest.Path, id string) error {
	body := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for i := 0; i+1 < len(top.Content); i += 2 {
		if k := deref(top.Content[i]); !names(id, k.Value) {
			body.Content = append(body.Content, k, top.Content[i+1])
		}
	}
	return r.setting(body, at, id)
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
			k := deref(n.Content[i])
			if k.ShortTag() == "!!merge" {
				return errors.New("a merge key")
			}
			if err := r.setting(n.Content[i+1], below(at, k.Value), id); err != nil {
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
	value, err := r.canon(n, at)
	if err != nil {
		return err
	}
	var pointer strings.Builder
	for _, t := range at.Pointer {
		pointer.WriteString("/" + escape.Replace(t))
	}
	r.sides = append(r.sides, Side{Text: r.text, Key: Key{Document: id, Pointer: pointer.String()}, Node: n, value: value, absent: deletes})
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
// secret behind it, not its name.
func (r *reader) canon(n *yaml.Node, at ingest.Path) (string, error) {
	n = deref(n)
	switch n.Kind {
	case yaml.MappingNode:
		var pairs []string
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := deref(n.Content[i])
			v, err := r.canon(n.Content[i+1], below(at, k.Value))
			if err != nil {
				return "", err
			}
			pairs = append(pairs, fmt.Sprintf("%s %q: %s", k.ShortTag(), k.Value, v))
		}
		slices.Sort(pairs)
		return "{" + strings.Join(pairs, ", ") + "}", nil
	case yaml.SequenceNode:
		var items []string
		for i, c := range n.Content {
			if field(deref(c), "$patch") != "" {
				return "", errors.New("a delete inside a list, which counts whole")
			}
			v, err := r.canon(c, below(at, strconv.Itoa(i)))
			if err != nil {
				return "", err
			}
			items = append(items, v)
		}
		return "[" + strings.Join(items, ", ") + "]", nil
	}
	if n.Tag == "!bwref" {
		secret, ok := r.keys[n.Value]
		if !ok {
			return "", fmt.Errorf("the secret behind reference %q is not given", n.Value)
		}
		return fmt.Sprintf("!bwref %q %s", secret, r.decl.References[n.Value].Encoding), nil
	}
	out := fmt.Sprintf("%s %q", n.ShortTag(), n.Value)
	if at.Format != "" || !r.embedded[at.String()] {
		return out, nil
	}
	// An embedded document is compared as it is written, and by the secrets behind its references.
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(n.Value), &doc); err != nil || len(doc.Content) == 0 {
		return "", errors.New("an embedded document that does not parse")
	}
	at.Format = "yaml"
	inner, err := r.canon(doc.Content[0], at)
	return out + " " + inner, err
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
