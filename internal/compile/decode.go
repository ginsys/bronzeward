package compile

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// The machinery library and a cluster's Talos contract move apart (compilation.md §10.2): a newer
// library loads documents and fields an older node does not. The composed output is therefore
// checked against what the contract's own machinery decodes, held as data.

// RuleDecode refuses a composed document the cluster's contract cannot decode.
const RuleDecode Rule = "contract-decode"

// Shape is one node of a contract's decode data: a type as the machinery's unknown-key check
// (xyaml.CheckUnknownKeys) walks it.
type Shape struct {
	Kind   string            `json:"kind"`             // ShapeStruct to ShapeScalar
	Fields map[string]*Shape `json:"fields,omitempty"` // a struct's keys
	Elem   *Shape            `json:"elem,omitempty"`   // a map's values, a list's rows
	Custom bool              `json:"custom,omitempty"` // its own unmarshaler: a mapping or a sequence it has no place for is accepted
}

// The kinds of a Shape. A struct takes its fields only; a map any key; any takes everything.
const (
	ShapeStruct = "struct"
	ShapeMap    = "map"
	ShapeList   = "list"
	ShapeAny    = "any"
	ShapeScalar = "scalar"
)

// Documents are the documents one contract decodes: document kind, then apiVersion. The version ""
// stands for any, the legacy machine configuration's, under the kind legacyKind.
type Documents map[string]map[string]*Shape

const legacyKind = "v1alpha1"

// The files are written by `mise run decode-data` from the machinery module of their own minor
// (package decodegen).
//
//go:embed decodeschema/*.json
var decodeFiles embed.FS

// DecodeData is the decode data by contract. A test narrows it to stand for a newer library.
var DecodeData = loadDecodeData(decodeFiles)

// loadDecodeData reads the embedded files. A file that does not read is left out, so its contract
// is refused.
func loadDecodeData(files fs.FS) map[string]Documents {
	out := map[string]Documents{}
	names, err := fs.Glob(files, "decodeschema/*.json")
	if err != nil {
		return out
	}
	for _, name := range names {
		b, err := fs.ReadFile(files, name)
		var d Documents
		if err == nil && json.Unmarshal(b, &d) == nil && len(d) > 0 {
			out[strings.TrimSuffix(strings.TrimPrefix(name, "decodeschema/"), ".json")] = d
		}
	}
	return out
}

// place is one thing a contract cannot decode: a document whose kind or version it does not know,
// or a node of a known document.
type place struct {
	kind        string // the document's kind, "" where it names none
	path        ingest.Path
	unknownKind bool
	value       string // a value the contract does not know, with the first minor that does
	since       string
}

// undecodable lists, in stream order, what of stream a node with d cannot decode. It follows the
// machinery's decoder: how a document's kind and version are read, then its unknown-key walk. A
// value in a known field is judged only against refused, the values of a ValueTable: such a place
// holds the value.
func undecodable(d Documents, refused map[string]map[string]map[string]string, stream []byte) ([]place, error) {
	return decodePlaces(d, refused, stream, false)
}

// decodePlaces is undecodable; with text the stream is one fragment's own text, not a composed
// configuration, and what only such a text holds is passed: a "$patch", and an empty block as a
// document. A composed configuration holds neither, so this check still finds one that does.
func decodePlaces(d Documents, refused map[string]map[string]map[string]string, stream []byte, text bool) ([]place, error) {
	dec := yaml.NewDecoder(bytes.NewReader(stream))
	var out []place
	for i := 0; ; i++ {
		var n yaml.Node
		if err := dec.Decode(&n); errors.Is(err, io.EOF) {
			return out, nil
		} else if err != nil {
			return nil, errors.New("compile: the composed output does not parse")
		}
		// An empty block says nothing either: the machinery composes a stream as if it were not there.
		if len(n.Content) == 0 || n.Content[0].Tag == "!!null" || text && n.Content[0].Kind == yaml.MappingNode && len(n.Content[0].Content) == 0 {
			continue
		}
		doc := n.Content[0]
		if text && len(doc.Content) == 2 && doc.Content[0].Value == "version" && doc.Content[1].Kind == yaml.ScalarNode {
			continue // a document with only a version says nothing (compilation §2.3)
		}
		kind, version := documentType(doc)
		shape := d[kind][version]
		if kind == legacyKind {
			shape = d[legacyKind][""]
		}
		if shape == nil {
			out = append(out, place{kind: kind, path: ingest.Path{Doc: i}, unknownKind: true})
			continue
		}
		w := walker{open: map[*yaml.Node]bool{}, values: refused[kind], text: text}
		w.walk(shape, doc, nil, nil)
		for _, p := range w.refused {
			p.kind, p.path.Doc = kind, i
			out = append(out, p)
		}
	}
}

// documentType is a document's kind and version as the machinery's decoder takes them: it looks at
// every node of the top level, values included, and takes the node after one that reads "kind" or
// "apiVersion"; one that reads as a key of the legacy configuration makes the version v1alpha1. A
// document of that version with no kind is that configuration. A document with no kind or no
// version has neither shape, and so has one the decoder cannot read them from.
func documentType(n *yaml.Node) (kind, version string) {
	if n.Kind != yaml.MappingNode {
		return "", ""
	}
	for i, node := range n.Content {
		var into *string
		switch node.Value {
		case "kind":
			into = &kind
		case "apiVersion":
			into = &version
		case "machine", "cluster", "debug", "persist":
			version = "v1alpha1"
		}
		if into == nil {
			continue
		}
		if i+1 == len(n.Content) || n.Content[i+1].Decode(into) != nil {
			return "", ""
		}
	}
	if kind == "" && version == "v1alpha1" {
		kind = legacyKind
	}
	return kind, version
}

type walker struct {
	open    map[*yaml.Node]bool          // the anchored nodes on the current walk, so an alias cycle ends
	values  map[string]map[string]string // the document's refused values by path pattern
	refused []place
	text    bool // a fragment's own text, whose "$patch" is no field
}

func (w *walker) refuse(at []string) { w.add(at, place{}) }

func (w *walker) add(at []string, p place) {
	p.path.Pointer = append([]string(nil), at...)
	w.refused = append(w.refused, p)
}

// walk is xyaml's internalCheckUnknownKeys over data: it records the path of every key s has no
// field for, and of every mapping or sequence s has no place for. pattern is at with "*" for a list
// row and a map key, as a ValueTable names a place; a scalar holding a refused value is recorded too.
func (w *walker) walk(s *Shape, n *yaml.Node, at, pattern []string) {
	if n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	if n.Anchor != "" {
		if w.open[n] {
			w.refuse(at)
			return
		}
		w.open[n] = true
		defer delete(w.open, n)
	}
	// In a fragment's text a "$patch" is no field: a delete alone holds nothing to decode, whatever
	// it stands for.
	if s.Kind == ShapeAny || w.text && n.Kind == yaml.MappingNode && len(n.Content) == 2 && n.Content[0].Value == "$patch" {
		return
	}
	switch n.Kind {
	case yaml.MappingNode:
		if s.Kind != ShapeStruct && s.Kind != ShapeMap {
			if !s.Custom {
				w.refuse(at)
			}
			return
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i]
			if key.Kind != yaml.ScalarNode {
				w.refuse(at)
				continue
			}
			if w.text && key.Value == "$patch" { // beside a document's name, as a document's delete has it
				continue
			}
			next, part := s.Elem, "*"
			if s.Kind == ShapeStruct {
				next, part = s.Fields[key.Value], key.Value
			}
			if next == nil {
				w.refuse(append(at, key.Value))
				continue
			}
			w.walk(next, n.Content[i+1], append(at, key.Value), append(pattern, part))
		}
	case yaml.SequenceNode:
		if s.Kind != ShapeList {
			if !s.Custom {
				w.refuse(at)
			}
			return
		}
		for i, row := range n.Content {
			w.walk(s.Elem, row, append(at, strconv.Itoa(i)), append(pattern, "*"))
		}
	case yaml.ScalarNode:
		value := n.Value
		// Talos reads an enum decoded and in any letters, and writes it as a ValueTable names it.
		if w.text && n.Decode(&value) == nil {
			value = strings.ToLower(value)
		}
		if since := w.values[strings.Join(pattern, "/")][value]; since != "" {
			w.add(at, place{value: n.Value, since: since})
		}
	}
}

// decodeError is the refusal of places for contract c: each named by its document's kind and its
// path, a token that holds a resolved value redacted (§8.3). Where the assembled message spells a
// value across its parts, it names no place: the redacted paths still do.
func decodeError(c string, places []place, red redactor) *Error {
	e := &Error{Rule: RuleDecode}
	var said []string
	for _, p := range places {
		path := red.path(p.path.String())
		e.Paths = append(e.Paths, path)
		kind := saidKind(p.kind, red)
		switch {
		case p.unknownKind && kind == "":
			said = append(said, "a document with no kind at "+path)
		case p.unknownKind:
			said = append(said, fmt.Sprintf("unknown document kind %s at %s", kind, path))
		default:
			said = append(said, fmt.Sprintf("unknown field in %s at %s", kind, path))
		}
	}
	e.say(fmt.Sprintf("a Talos %s node cannot decode this configuration", c), said, red)
	return e
}

// saidKind is a document's kind as a refusal names it.
func saidKind(kind string, red redactor) string {
	switch {
	case kind == legacyKind:
		return "the machine configuration"
	case kind != "" && (red.opaque || red.renders(kind)):
		return redactedToken
	}
	return kind
}

// say sets e's message: fixed and what is said of each place, or fixed alone where the whole would
// spell a resolved value.
func (e *Error) say(fixed string, said []string, red redactor) {
	e.Message = fixed + ": " + strings.Join(said, "; ")
	if red.renders(e.Message) {
		e.Message = fixed
	}
}
