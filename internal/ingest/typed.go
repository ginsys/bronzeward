package ingest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/provider"
)

// TypedFault is why a typed value is not stored (persistence-api.md §3.7), "" for one that is.
type TypedFault string

const (
	TypedSecret       TypedFault = "secret-not-here"
	TypedNotASetting  TypedFault = "not-a-setting"
	TypedNotDecodable TypedFault = "not-decodable"
)

// Typed is a value typed at one setting.
type Typed struct {
	Text   string // the value as stored, without comments; "" where Fault is set
	Fault  TypedFault
	Reason string // for TypedNotDecodable: what decodes says, "" where it says nothing
}

// Type judges value typed at the setting path of document ("" for the v1alpha1 document, else Kind
// or Kind/name): it builds the document that states this one setting and runs extraction over it,
// with no mark and no declaration, and writes nothing. decodes is given that document where the
// value holds no secret, and its answer holds nothing of it. Of several faults the first in the
// order secret, not a setting, not decodable answers.
func Type(value Unresolved, document string, path []string, decodes func([]byte) (string, error)) (Typed, error) {
	// What names the document is no setting of it.
	names := []string{"apiVersion", "kind", "name"}
	if document == "" {
		names = []string{"apiVersion", "kind", "version"}
	}
	// A value no parser takes is first no setting, where the pointer says that alone.
	unread := TypedNotDecodable
	if len(path) == 0 || len(path) == 1 && slices.Contains(names, path[0]) || slices.Contains(path, "$patch") {
		unread = TypedNotASetting
	}
	d := yaml.NewDecoder(bytes.NewReader(value.bytes()))
	var docs []*yaml.Node
	var broken error // the documents before the fault are judged first
	for {
		var doc yaml.Node
		if broken = d.Decode(&doc); broken != nil {
			break
		}
		docs = append(docs, &doc)
	}
	if len(docs) == 0 || len(docs[0].Content) == 0 {
		return Typed{Fault: unread}, nil
	}
	v := docs[0].Content[0]
	reference, shape := false, len(docs) > 1 || v.ShortTag() == "!!null" || slices.Contains(path, "$patch")
	// A null says nothing, so a block that holds only nulls is an empty block (compilation §6.4).
	for i := 1; v.Kind == yaml.MappingNode && i < len(v.Content); i += 2 {
		c := v.Content[i]
		if c.Kind == yaml.AliasNode {
			c = c.Alias
		}
		shape = shape || c.ShortTag() != "!!null"
	}
	var walk func(*yaml.Node)
	walk = func(n *yaml.Node) { // an alias is not followed: what it names was walked
		// The tag, or its text in what the YAML says: quoted, escaped, in a block or in base64.
		text := n.Value
		if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!binary" && n.Decode(&text) != nil {
			text = n.Value // no text to read; the value does not load either
		}
		reference = reference || n.Tag == refTag || n.Kind == yaml.ScalarNode && strings.Contains(text, refTag)
		for i, c := range n.Content {
			if n.Kind == yaml.MappingNode && i%2 == 0 {
				k := c
				if k.Kind == yaml.AliasNode {
					k = k.Alias // a key is what it names
				}
				shape = shape || k.ShortTag() == "!!merge" || k.Value == "$patch"
			}
			walk(c)
		}
		n.HeadComment, n.LineComment, n.FootComment = "", "", ""
	}
	for _, doc := range docs { // every one: the secret rule goes first, wherever the text stands
		walk(doc)
	}
	if reference {
		return Typed{Fault: TypedSecret}, nil
	}

	kind, name, _ := strings.Cut(document, "/")
	head := []string{"version", "v1alpha1"}
	if document != "" {
		head = []string{"apiVersion", "v1alpha1", "kind", strings.NewReplacer("~1", "/", "~0", "~").Replace(kind)}
		if name != "" {
			head = append(head, "name", name)
		}
	}
	if len(path) == 0 || len(path) == 1 && slices.Contains(names, path[0]) {
		return Typed{Fault: TypedNotASetting}, nil
	}

	// Each is a string, one that reads as null or a number too.
	scalar := func(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s} }
	node := v
	for _, key := range slices.Backward(path) {
		node = &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{scalar(key), node}}
	}
	body := &yaml.Node{Kind: yaml.MappingNode}
	for _, s := range head {
		body.Content = append(body.Content, scalar(s))
	}
	body.Content = append(body.Content, node.Content...)
	b, err := yaml.Marshal(body)
	if err != nil {
		return Typed{Fault: TypedNotDecodable}, nil
	}
	text := string(b)
	cand, refused := Extract(Request{Input: Unresolved{s: &text}})
	// These are extraction refusing what it found to be a secret, or a reference.
	var r *Refusal
	if refused == nil && cand.HasReferences() || errors.As(refused, &r) && slices.Contains(
		[]Rule{RuleSchemaIndirect, RuleMarkKind, RuleReservedText, RuleGuardValue, RuleGuardSubstring}, r.Rule) {
		return Typed{Fault: TypedSecret}, nil
	}
	if shape {
		return Typed{Fault: TypedNotASetting}, nil
	}
	if !errors.Is(broken, io.EOF) {
		return Typed{Fault: unread}, nil
	}
	reason, err := decodes(b)
	if err != nil {
		return Typed{}, err
	}
	if reason != "" || refused != nil {
		return Typed{Fault: TypedNotDecodable, Reason: reason}, nil
	}
	// Nothing is extracted, so Commit writes nothing: it is the last step of the pipeline's checks.
	if _, err := cand.Commit(context.Background(), func(context.Context, string, provider.Value) error {
		return errors.New("ingest: a typed value writes no generation")
	}); err != nil {
		return Typed{Fault: TypedNotDecodable}, nil
	}
	out, err := yaml.Marshal(v)
	if err != nil {
		return Typed{Fault: TypedNotDecodable}, nil
	}
	// The line end of a one-line text is no part of the value; a longer text's can be a block's.
	stored := string(out)
	if strings.Count(stored, "\n") == 1 {
		stored = strings.TrimSuffix(stored, "\n")
	}
	return Typed{Text: stored}, nil
}
