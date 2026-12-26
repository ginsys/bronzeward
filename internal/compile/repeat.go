package compile

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// RuleRepeat refuses an output that holds an item of one of the import base's lists more often than the
// import base does (compilation.md §6 step 7). The machinery appends most lists, so an item that the
// import base and a fragment both hold would reach the node twice.
const RuleRepeat Rule = "list-repeated"

// elementKeys are the lists whose elements the machinery merges by a key, by their path (* for an
// element of the list above), with the keys it takes, the first one set. An element of every other list
// is compared whole, a list of the same name in free-form settings among them.
var elementKeys = map[string][]string{
	"machine/network/interfaces":         {"interface", "deviceSelector"},
	"machine/network/interfaces/*/vlans": {"vlanId"},
	"cluster/apiServer/admissionControl": {"name"},
}

// keysOf are the keys of the elements of the list at at.
func keysOf(at []string) []string {
	p := strings.Join(at, "/")
	for pattern, keys := range elementKeys {
		if ok, err := path.Match(pattern, p); err == nil && ok {
			return keys
		}
	}
	return nil
}

// list is the lists of one place of a stream: where the first is, and the items of all of them as text.
type list struct {
	kind  string
	at    ingest.Path
	items []string
}

// listsOf is the stream's lists by place, which names an element by its key where the machinery merges
// by one, and not by its position. Two elements of one key share their places: the machinery merges into
// the first.
func listsOf(stream []byte) (map[string]list, error) {
	nodes, err := parseDocuments(stream)
	if err != nil {
		return nil, fidelity()
	}
	out := map[string]list{}
	for doc, d := range nodes {
		if len(d.Content) == 0 {
			continue
		}
		kind, _ := documentType(d.Content[0])
		var walk func(n *yaml.Node, place string, at []string)
		walk = func(n *yaml.Node, place string, at []string) {
			n = unalias(n)
			switch {
			case n.Kind == yaml.MappingNode:
				for i := 0; i+1 < len(n.Content); i += 2 {
					key := n.Content[i].Value
					walk(n.Content[i+1], place+"\x00"+key, append(at, key))
				}
			case n.Kind != yaml.SequenceNode || len(at) == 0:
			case kind == "ContainerConfig" && len(at) == 1 && (at[0] == "entrypoint" || at[0] == "args"): // a repeated word can be meant
			default:
				l, seen := out[place]
				if !seen {
					l.kind, l.at = kind, ingest.Path{Doc: doc, Pointer: slices.Clone(at)}
				}
				for i, x := range n.Content {
					l.items = append(l.items, itemText(x))
					for _, key := range keysOf(at) {
						if v := members(x)[key]; v != nil {
							walk(x, place+"\x00"+key+itemText(v), append(at, strconv.Itoa(i)))
							break
						}
					}
				}
				out[place] = l
			}
		}
		name := ""
		if kind != legacyKind {
			name = scalarMember(d.Content[0], "name")
		}
		walk(d.Content[0], kind+"\x00"+name, nil)
	}
	return out, nil
}

// itemText is a node's value as a text that two nodes share only where their values are equal, whatever
// their form and the order of their keys.
func itemText(n *yaml.Node) string {
	var v any
	if err := n.Decode(&v); err != nil {
		return fmt.Sprintf("%p", n) // equal to no other
	}
	return fmt.Sprintf("%#v", v)
}

func times(items []string, item string) (n int) {
	for _, x := range items {
		if x == item {
			n++
		}
	}
	return n
}

// repeatRefusal compares the import base composed alone with the output. Only these two ends count, so a
// list that a fragment replaces or deletes is judged by what is left of it. The refusal names each list by
// its document's kind and its path, and the fragments whose own text holds a repeated item there, never
// the item (§8.3).
func repeatRefusal(sources []Source, real []ingest.Resolved, composed []byte) error {
	alone, err := Compose(real[0], nil)
	if err != nil {
		return fidelity()
	}
	layers := make([]map[string]list, len(real))
	for i, r := range real {
		text, err := r.Input().Bytes()
		if err != nil {
			return fidelity()
		}
		if i == 0 {
			text = alone.bytes()
		}
		if layers[i], err = listsOf(text); err != nil {
			return err
		}
	}
	out, err := listsOf(composed)
	if err != nil {
		return err
	}
	red := newRedactor(sources)
	e := &Error{Rule: RuleRepeat}
	var said []string
	for _, place := range slices.SortedFunc(maps.Keys(out), func(a, b string) int {
		return cmp.Compare(out[a].at.String(), out[b].at.String())
	}) {
		base, o := layers[0][place], out[place]
		again := slices.DeleteFunc(slices.Clone(base.items), func(x string) bool { return times(o.items, x) <= times(base.items, x) })
		if len(again) == 0 {
			continue
		}
		path := red.path(o.at.String())
		e.Paths = append(e.Paths, path)
		var names []string
		for i := 1; i < len(layers); i++ {
			if slices.ContainsFunc(again, func(x string) bool { return slices.Contains(layers[i][place].items, x) }) {
				e.Input = cmp.Or(e.Input, inputName(i))
				names = append(names, layerName(i, sources, red))
			}
		}
		text := saidKind(o.kind, red) + " at " + path
		if len(names) > 0 {
			text += ", which " + strings.Join(names, ", ") + " also sets"
		}
		said = append(said, text)
	}
	if len(said) == 0 {
		return nil
	}
	e.say("a list of the imported configuration would hold an entry more often than the imported configuration does. "+
		"For this machine, select in a fragment's place one without the entries that would then come twice, or stop "+
		"selecting it if nothing else in it is wanted", said, red)
	return e
}
