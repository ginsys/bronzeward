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
	TypedTooLarge     TypedFault = TypedFault(RuleTextTooLarge) // over a bound of a text (compilation.md §2.3)
)

// MaxSteps is how many steps the pointer of a typed value may have, and how many levels its value
// may nest (persistence-api.md §3.7). The document that states the value indents it once for each
// step, so a caller of Type keeps that bound; Type holds the value to its own.
const MaxSteps = 64

// extracted is how many documents of one value extraction reads.
const extracted = 16

// Typed is a value typed at one setting.
type Typed struct {
	Text   string // the value as stored, without comments; "" where Fault is set
	Fault  TypedFault
	Reason string // for TypedNotDecodable: what decodes says, "" where it says nothing
}

// HoldsReference reports whether one node of a typed value holds a reference: the tag, or its text
// in what the YAML says: quoted, escaped, in a block or in base64 (persistence-api.md §3.7).
func HoldsReference(n *yaml.Node) bool {
	text := n.Value
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!binary" && n.Decode(&text) != nil {
		text = n.Value // no text to read; the value does not load either
	}
	return n.Tag == refTag || n.Kind == yaml.ScalarNode && strings.Contains(text, refTag)
}

// Type judges value typed at the setting path of document ("" for the v1alpha1 document, else Kind
// or Kind/name): it builds the document that states this one setting and runs extraction over it,
// with no mark and no declaration, and writes nothing. decodes is given that document where the
// value holds no secret, and its answer holds nothing of it. Of several faults the first in the
// order secret, not a setting, not decodable answers. A value with an alias, or nested more than
// MaxSteps deep, is not run through extraction, so only a reference answers before that.
func Type(value Unresolved, document string, path []string, decodes func([]byte) (string, error)) (Typed, error) {
	// A value no parser takes is first no setting, where the pointer says that alone.
	unread := TypedNotDecodable
	if len(path) == 0 || naming(document, path) || slices.Contains(path, "$patch") {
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
	reference, alias, deep, shape := false, false, false, len(docs) > 1 || v.ShortTag() == "!!null" || slices.Contains(path, "$patch")
	// A null says nothing, so a block that holds only nulls is an empty block (compilation §6.4).
	for i := 1; v.Kind == yaml.MappingNode && i < len(v.Content); i += 2 {
		shape = shape || v.Content[i].ShortTag() != "!!null"
	}
	var walk func(*yaml.Node, int)
	walk = func(n *yaml.Node, levels int) { // an alias is not followed: what it names was walked
		reference = reference || HoldsReference(n)
		alias = alias || n.Kind == yaml.AliasNode
		if n.Kind == yaml.MappingNode || n.Kind == yaml.SequenceNode {
			levels++
			deep = deep || levels > MaxSteps
		}
		for i, c := range n.Content {
			if n.Kind == yaml.MappingNode && i%2 == 0 {
				shape = shape || c.ShortTag() == "!!merge" || c.Value == "$patch"
			}
			walk(c, levels)
		}
		n.HeadComment, n.LineComment, n.FootComment = "", "", ""
	}
	for _, doc := range docs { // every one: the secret rule goes first, wherever the text stands
		walk(doc, 0)
	}
	if reference {
		return Typed{Fault: TypedSecret}, nil
	}

	// An alias can make a few typed bytes stand for a value of any size, and extraction costs the
	// square of a value's depth, so both are refused here, before the value is written out.
	if alias || deep || len(path) == 0 || naming(document, path) {
		return Typed{Fault: TypedNotASetting}, nil
	}

	// The secret rule goes first here too, for the later documents of a value that is refused for its
	// shape; a value can hold thousands, and this runs inside the write's transaction.
	var b []byte
	var cand *Candidate
	var refused error
	for i, doc := range docs[:min(len(docs), extracted)] {
		text, err := stating(document, path, doc.Content[0])
		if err != nil {
			if i == 0 {
				return Typed{Fault: TypedNotDecodable}, nil
			}
			continue
		}
		s := string(text)
		c, no := Extract(Request{Input: Unresolved{s: &s}})
		// Extraction holds a text to its bounds before it searches it: a setting's value over one is not searched.
		if _, over := OverBounds(no); over && i == 0 && !shape {
			return Typed{Fault: TypedTooLarge}, nil
		}
		// These are extraction refusing what it found to be a secret, or a reference.
		var r *Refusal
		if no == nil && c.HasReferences() || errors.As(no, &r) && slices.Contains(
			[]Rule{RuleSchemaIndirect, RuleMarkKind, RuleReservedText, RuleGuardValue, RuleGuardSubstring}, r.Rule) {
			return Typed{Fault: TypedSecret}, nil
		}
		if i == 0 {
			b, cand, refused = text, c, no
		}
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

// Untyped judges the setting path of document for an act that takes no value (persistence-api.md
// §3.7). A document may be taken whole, but what names it is no setting, nor is a step that patches.
// Of a setting, decodes is given the document with a null there.
func Untyped(document string, path []string, decodes func([]byte) (string, error)) (Typed, error) {
	if naming(document, path) || slices.Contains(path, "$patch") {
		return Typed{Fault: TypedNotASetting}, nil
	}
	b, err := stating(document, path, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null"})
	if err != nil {
		return Typed{Fault: TypedNotDecodable}, nil
	}
	reason, err := decodes(b)
	if err != nil || reason == "" {
		return Typed{}, err
	}
	return Typed{Fault: TypedNotDecodable, Reason: reason}, nil
}

// naming reports a path to what names document, which is no setting of it.
func naming(document string, path []string) bool {
	names := []string{"apiVersion", "kind", "name"}
	if document == "" {
		names = []string{"apiVersion", "kind", "version"}
	}
	return len(path) == 1 && slices.Contains(names, path[0])
}

// stating is document with v at path and no other setting; the document alone where path is empty.
func stating(document string, path []string, v *yaml.Node) ([]byte, error) {
	// Each is a string, one that reads as null or a number too.
	scalar := func(s string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s} }
	node := v
	for _, key := range slices.Backward(path) {
		node = &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{scalar(key), node}}
	}
	body := &yaml.Node{Kind: yaml.MappingNode}
	for _, s := range DocumentHead(document) {
		body.Content = append(body.Content, scalar(s))
	}
	if len(path) > 0 {
		body.Content = append(body.Content, node.Content...)
	}
	return yaml.Marshal(body)
}
