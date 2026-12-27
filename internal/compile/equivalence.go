package compile

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// The equivalence of two configurations (compilation.md §6.2). It composes stored texts with a
// stand-in wherever a key stands and takes no provider value, so it opens no key.

// The verdicts and reasons this comparison gives (persistence-api.md §3.2.3).
const (
	VerdictSame         = "same"
	VerdictNotSame      = "not-same"
	VerdictCannotDecide = "cannot-decide"

	ReasonUnsupportedReference = "unsupported-reference"
	ReasonNotComposed          = "not-composed"
	ReasonKeyDiffers           = "key-differs"
)

// KeyRecord is what a release records for one reference: the provider object, its version and
// that version's creation time (compilation.md §9).
type KeyRecord struct {
	Object  string
	Version int64
	Created string
}

// EquivalenceSide is one release's composition of one machine, from what the release records.
type EquivalenceSide struct {
	Base      ingest.Sanitized     // the import base revision
	Fragments []ingest.Sanitized   // the fragment revisions, in composition order
	Hostname  string               // the machine name the release filled (§6 step 5a), "" where it filled none
	Keys      map[string]KeyRecord // by the base's reference name
	Contract  string               // the target contract the release records
}

// Difference names a document, or one node of it, that differs. It has no member for a value.
// The v1alpha1 document has no kind and no name, so both are "" for it.
type Difference struct {
	Kind, Name, Path string
}

// Equivalence is the comparison's answer. Differences come with not-same and with key-differs.
type Equivalence struct {
	Verdict     string
	Reason      string
	Differences []Difference
}

// equivalenceRules switches off single tests, for the owed tests' controls (persistence-api.md
// §16). Production passes the zero value.
type equivalenceRules struct {
	noCreated, nameVersionOnly, anyMerge                                          bool
	anyFragmentReference, anyKind, structural, hiddenStandIn, anyWrite, keysEqual bool
}

// Equivalent composes a and b and compares the typed documents.
func Equivalent(a, b EquivalenceSide) Equivalence { return equivalent(a, b, equivalenceRules{}) }

func cannotDecide(reason string) Equivalence {
	return Equivalence{Verdict: VerdictCannotDecide, Reason: reason}
}

// standIns draws one stand-in per identity, shared by both sides: the standard base64 of 16
// random bytes, which a byte field loads and no source written before the call can hold.
type standIns struct {
	by    map[standInIdentity]string
	rules equivalenceRules
	err   error
}

type standInIdentity struct {
	name, encoding string
	dep            KeyRecord
}

func (s *standIns) of(side EquivalenceSide) func(string, ingest.Reference) string {
	return func(name string, r ingest.Reference) string {
		dep, ok := side.Keys[name]
		if !ok {
			s.err = errors.New("compile: a reference with no recorded dependency")
		}
		if s.rules.noCreated {
			dep.Created = ""
		}
		if s.rules.nameVersionOnly {
			dep = KeyRecord{Version: r.Version}
		}
		id := standInIdentity{name, r.Encoding, dep}
		if v, ok := s.by[id]; ok {
			return v
		}
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			s.err = err
		}
		v := base64.StdEncoding.EncodeToString(b)
		s.by[id] = v
		return v
	}
}

// prepared is one side ready to compose.
type prepared struct {
	base      ingest.Resolved
	fragments []ingest.Resolved
}

// prepare holds one side to "Which compositions are decided" and resolves its sources. reason is
// "" for a side that is decided.
func (s *standIns) prepare(side EquivalenceSide) (p prepared, reason string) {
	refs := side.Base.Declarations().References
	sources := slices.Clone(side.Fragments)
	if side.Hostname != "" {
		patch, err := hostnamePatch(side.Hostname)
		if err != nil {
			return p, ReasonNotComposed
		}
		sources = append(sources, patch.Text)
	}
	for _, f := range sources {
		if !s.rules.anyFragmentReference && len(f.Declarations().References) > 0 {
			return p, ReasonUnsupportedReference
		}
	}
	for _, r := range refs {
		if !s.rules.anyKind && r.Kind != provider.KindString && r.Kind != provider.KindCAKey {
			return p, ReasonUnsupportedReference
		}
	}
	var placed []string
	draw := s.of(side)
	base, err := ingest.StandIns(side.Base, func(name string, r ingest.Reference) string {
		v := draw(name, r)
		placed = append(placed, v)
		return v
	})
	if err != nil {
		return p, ReasonNotComposed
	}
	// Read from the source, aliases and merge keys expanded: a key there may stop the base loading.
	if at, err := identifies(base, placed); err != nil {
		return p, ReasonNotComposed
	} else if at && !s.rules.structural {
		return p, ReasonUnsupportedReference
	}
	p.base = base
	// unsupported-reference comes before not-composed (persistence-api.md §3.2.3), so a source that
	// cannot be compared is noted here and answered after the reach tests.
	notComposed := false
	if integral, err := hasIntegralFloat(base); err != nil || integral {
		notComposed = true
	}
	// sources is the fragments and, last, the hostname patch. A fragment with a reference gets
	// stand-ins too: only a control reaches one.
	for _, f := range sources {
		r, err := ingest.StandIns(f, draw)
		if err != nil {
			notComposed = true
			continue
		}
		if integral, err := hasIntegralFloat(r); err != nil || integral {
			notComposed = true
		}
		p.fragments = append(p.fragments, r)
	}
	if len(placed) > 0 {
		alone, err := Compose(base, nil)
		if err != nil {
			return p, ReasonNotComposed
		}
		docs, err := composedDocuments(alone)
		if err != nil {
			return p, ReasonNotComposed
		}
		var fields []keyField
		found := map[string]bool{}
		for _, d := range docs {
			for _, v := range placed {
				for _, at := range fieldsHolding(d.node, v, nil) {
					found[v] = true
					fields = append(fields, keyField{d.kind, at})
				}
			}
		}
		for _, v := range placed {
			if !found[v] && !s.rules.hiddenStandIn {
				return p, ReasonUnsupportedReference
			}
		}
		if !s.rules.anyWrite {
			for _, f := range p.fragments {
				reached, err := reaches(f, fields)
				if err != nil {
					notComposed = true
				} else if reached {
					return p, ReasonUnsupportedReference
				}
			}
		}
	}
	if notComposed {
		return p, ReasonNotComposed
	}
	return p, ""
}

func equivalent(a, b EquivalenceSide, rules equivalenceRules) (out Equivalence) {
	// The machinery panics on a configuration it cannot copy, such as a mapping with a key that is
	// not a string: that is a side that does not compose.
	defer func() {
		if recover() != nil {
			out = cannotDecide(ReasonNotComposed)
		}
	}()
	s := &standIns{by: map[standInIdentity]string{}, rules: rules}
	pa, ra := s.prepare(a)
	pb, rb := s.prepare(b)
	// unsupported-reference comes before not-composed, whichever side gives it.
	for _, reason := range []string{ReasonUnsupportedReference, ReasonNotComposed} {
		if ra == reason || rb == reason {
			return cannotDecide(reason)
		}
	}
	if s.err != nil {
		return cannotDecide(ReasonNotComposed)
	}
	var sides [2][]document
	contracts := [2]string{a.Contract, b.Contract}
	for i, p := range []prepared{pa, pb} {
		m, err := Compose(p.base, p.fragments)
		if err != nil {
			return cannotDecide(ReasonNotComposed)
		}
		// This library may merge the side otherwise than the node, or than the library that published it:
		// its composition here is then not what the release holds.
		if !rules.anyMerge {
			found, err := nodeConflicts(contracts[i], append([]ingest.Resolved{p.base}, p.fragments...), m.bytes())
			if err != nil || len(found) > 0 {
				return cannotDecide(ReasonNotComposed)
			}
		}
		// A publication refuses a side that gives one setting in two forms.
		if found, err := clashes(append([]ingest.Resolved{p.base}, p.fragments...), m.bytes()); err != nil || len(found) > 0 {
			return cannotDecide(ReasonNotComposed)
		}
		if sides[i], err = composedDocuments(m); err != nil {
			return cannotDecide(ReasonNotComposed)
		}
	}
	values := make([]string, 0, len(s.by))
	for _, v := range s.by {
		values = append(values, v)
	}
	c := comparison{standIns: values}
	c.documents(sides[0], sides[1])
	switch {
	case len(c.out) == 0:
		return Equivalence{Verdict: VerdictSame}
	case c.keyed && !rules.keysEqual:
		return Equivalence{Verdict: VerdictCannotDecide, Reason: ReasonKeyDiffers, Differences: c.out}
	default:
		return Equivalence{Verdict: VerdictNotSame, Differences: c.out}
	}
}

// document is one composed document, by kind and name.
type document struct {
	kind, name string
	node       *yaml.Node
}

// composedDocuments is every document of a composed configuration, which the machinery has loaded
// as typed documents and written back. Two that share a kind and name are refused.
func composedDocuments(m Materialized) ([]document, error) {
	dec := yaml.NewDecoder(bytes.NewReader(m.bytes()))
	var out []document
	seen := map[[2]string]bool{}
	for {
		var n yaml.Node
		err := dec.Decode(&n)
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil || len(n.Content) == 0 {
			return nil, errors.New("compile: a composed stream does not parse")
		}
		top := n.Content[0]
		d := document{kind: scalarMember(top, "kind"), node: top}
		if d.kind != "" {
			d.name = scalarMember(top, "name")
		}
		if seen[[2]string{d.kind, d.name}] {
			return nil, errors.New("compile: two documents share a kind and name")
		}
		seen[[2]string{d.kind, d.name}] = true
		if !uniqueKeys(top) {
			return nil, errors.New("compile: a mapping holds two keys of one text")
		}
		out = append(out, d)
	}
}

func scalarMember(n *yaml.Node, key string) string {
	if v := members(n)[key]; v != nil && v.Kind == yaml.ScalarNode {
		return v.Value
	}
	return ""
}

// unalias follows an alias to its anchored node.
func unalias(n *yaml.Node) *yaml.Node {
	for n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	return n
}

// keyTags is the tag of each mapping key by its text: a boolean true and the string "true" are two
// keys the machinery keeps apart, which the text alone does not.
func keyTags(n *yaml.Node) map[string]string {
	n = unalias(n)
	out := map[string]string{}
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := unalias(n.Content[i])
			out[k.Value] = k.ShortTag()
		}
	}
	return out
}

// uniqueKeys reports whether no mapping under n holds two keys of one text: two such keys cannot be
// told apart in a difference's path.
func uniqueKeys(n *yaml.Node) bool {
	n = unalias(n)
	if n.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := unalias(n.Content[i]).Value
			if seen[k] {
				return false
			}
			seen[k] = true
		}
	}
	for _, c := range n.Content {
		if !uniqueKeys(c) {
			return false
		}
	}
	return true
}

func members(n *yaml.Node) map[string]*yaml.Node {
	n = unalias(n)
	out := map[string]*yaml.Node{}
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			out[unalias(n.Content[i]).Value] = unalias(n.Content[i+1])
		}
	}
	return out
}

// fieldsHolding is the pointer tokens of every scalar under n that holds v.
func fieldsHolding(n *yaml.Node, v string, at []string) [][]string {
	n = unalias(n)
	var out [][]string
	switch n.Kind {
	case yaml.ScalarNode:
		if strings.Contains(n.Value, v) {
			out = append(out, slices.Clone(at))
		}
	case yaml.MappingNode:
		for k, x := range members(n) {
			out = append(out, fieldsHolding(x, v, append(slices.Clone(at), k))...)
		}
	case yaml.SequenceNode:
		for i, x := range n.Content {
			out = append(out, fieldsHolding(x, v, append(slices.Clone(at), strconv.Itoa(i)))...)
		}
	}
	return out
}

// keyField is where a key stands in the import base: its document's kind and the tokens to it.
type keyField struct {
	kind string
	at   []string
}

// expandedDocuments is every document of a source that is not empty, its aliases and merge keys
// expanded.
func expandedDocuments(r ingest.Resolved) ([]any, error) {
	b, err := r.Input().Bytes()
	if err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	var out []any
	for {
		var doc any
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, errors.New("compile: a source does not parse")
		}
		if doc != nil {
			out = append(out, doc)
		}
	}
}

// hasIntegralFloat reports whether a source holds a float scalar, as a value or a key, that is a
// whole number or cannot be read as a number: the composed text writes 1.0 as 1, so a typed float and
// a typed integer could not be told apart there.
func hasIntegralFloat(r ingest.Resolved) (bool, error) {
	b, err := r.Input().Bytes()
	if err != nil {
		return false, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	for {
		var n yaml.Node
		err := dec.Decode(&n)
		if errors.Is(err, io.EOF) {
			return false, nil
		}
		if err != nil {
			return false, errors.New("compile: a source does not parse")
		}
		if floatNode(&n) {
			return true, nil
		}
	}
}

func floatNode(n *yaml.Node) bool {
	// The pinned machinery's loader reads a plain -0 as negative floating-point zero, which this
	// package's decoder tags as an integer.
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!int" && negativeZero(n.Value) {
		return true
	}
	if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!float" {
		f, err := strconv.ParseFloat(strings.ReplaceAll(n.Value, "_", ""), 64)
		return err != nil || f == math.Trunc(f) || math.IsInf(f, 0)
	}
	return slices.ContainsFunc(n.Content, floatNode) // an alias points at a node the walk reaches
}

// negativeZero reports whether an integer's text is zero with a minus sign: -0, -0x0, -0b0, -0o0.
func negativeZero(s string) bool {
	rest, ok := strings.CutPrefix(strings.ReplaceAll(s, "_", ""), "-")
	if !ok {
		return false
	}
	n, err := strconv.ParseUint(rest, 0, 64)
	return err == nil && n == 0
}

// identifies reports whether a stand-in stands at a document's apiVersion, kind or name, by which
// a patch finds the document it is merged into.
func identifies(base ingest.Resolved, standIns []string) (bool, error) {
	docs, err := expandedDocuments(base)
	for _, doc := range docs {
		top, _, _ := mapping(doc)
		for _, key := range []string{"apiVersion", "kind", "name"} {
			v, _ := top[key].(string)
			if slices.ContainsFunc(standIns, func(s string) bool { return strings.Contains(v, s) }) {
				return true, err
			}
		}
	}
	return false, err
}

// reaches reports whether a fragment, its aliases and merge keys expanded, writes at or below a
// key's field, meets anything but a mapping on the way, or has a $patch directive on the way.
func reaches(f ingest.Resolved, fields []keyField) (bool, error) {
	docs, err := expandedDocuments(f)
	if err != nil {
		return false, err
	}
	for _, doc := range docs {
		top, _, ok := mapping(doc)
		if !ok {
			return true, nil
		}
		kind, _ := top["kind"].(string)
		for _, field := range fields {
			if field.kind == kind && walkReaches(doc, field.at) {
				return true, nil
			}
		}
	}
	return false, nil
}

func walkReaches(node any, at []string) bool {
	for _, tok := range at {
		strs, others, ok := mapping(node)
		if !ok {
			return true
		}
		if _, ok := strs["$patch"]; ok {
			return true
		}
		if len(others) > 0 && !plainName(tok) {
			return true
		}
		if node, ok = strs[tok]; !ok {
			return false
		}
	}
	return true
}

// mapping is v as a mapping: its string keys, and its other keys, such as an unquoted true, which
// decode apart. The machinery may load such a key as a field's name, by its own text, which this
// package cannot recover from the decoded value (.inf, a timestamp, yes). So a key of that kind
// counts as the field's name for any token that is not a plain name (plainName), and is beside it
// for a plain one.
func mapping(v any) (strs map[string]any, others []any, ok bool) {
	switch m := v.(type) {
	case map[string]any:
		return m, nil, true
	case map[any]any:
		strs = map[string]any{}
		for k, x := range m {
			if s, isString := k.(string); isString {
				strs[s] = x
			} else {
				others = append(others, k)
			}
		}
		return strs, others, true
	}
	return nil, nil, false
}

var plainNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]*$`)

// plainName reports whether tok is a name no key that is not a string can be loaded as: it starts
// with a letter or an underscore, holds only letters, digits, underscores and hyphens, and is none
// of the words YAML 1.1 reads as a boolean or null.
func plainName(tok string) bool {
	switch strings.ToLower(tok) {
	case "true", "false", "yes", "no", "on", "off", "y", "n", "null":
		return false
	}
	return plainNameRE.MatchString(tok)
}

// comparison collects the differences of two compositions, and whether a differing node holds a
// stand-in on either side.
type comparison struct {
	standIns []string
	out      []Difference
	keyed    bool
}

func (c *comparison) documents(a, b []document) {
	other := map[[2]string]*yaml.Node{}
	for _, d := range b {
		other[[2]string{d.kind, d.name}] = d.node
	}
	for _, d := range a {
		k := [2]string{d.kind, d.name}
		if x, ok := other[k]; ok {
			c.nodes(d.kind, d.name, "", d.node, x)
			delete(other, k)
		} else {
			c.differ(d.kind, d.name, "", d.node)
		}
	}
	for _, d := range b {
		if x, ok := other[[2]string{d.kind, d.name}]; ok {
			c.differ(d.kind, d.name, "", x)
		}
	}
}

var pointerEscaper = strings.NewReplacer("~", "~0", "/", "~1")

// nodes compares two nodes at path. A list that differs is one difference at the list.
func (c *comparison) nodes(kind, name, path string, a, b *yaml.Node) {
	a, b = unalias(a), unalias(b)
	if a.Kind == yaml.MappingNode && b.Kind == yaml.MappingNode {
		x, y := members(a), members(b)
		keys := make([]string, 0, len(x)+len(y))
		for k := range x {
			keys = append(keys, k)
		}
		for k := range y {
			if x[k] == nil {
				keys = append(keys, k)
			}
		}
		slices.Sort(keys)
		ta, tb := keyTags(a), keyTags(b)
		for _, k := range keys {
			at := path + "/" + pointerEscaper.Replace(k)
			switch {
			case x[k] == nil:
				c.differ(kind, name, at, y[k])
			case y[k] == nil:
				c.differ(kind, name, at, x[k])
			case ta[k] != tb[k]:
				c.differ(kind, name, at, x[k], y[k])
			default:
				c.nodes(kind, name, at, x[k], y[k])
			}
		}
		return
	}
	if !equalNodes(a, b) {
		c.differ(kind, name, path, a, b)
	}
}

func equalNodes(a, b *yaml.Node) bool {
	a, b = unalias(a), unalias(b)
	if a.Kind != b.Kind {
		return false
	}
	switch a.Kind {
	case yaml.ScalarNode:
		return a.ShortTag() == b.ShortTag() && a.Value == b.Value
	case yaml.MappingNode:
		x, y := members(a), members(b)
		if len(x) != len(y) {
			return false
		}
		tx, ty := keyTags(a), keyTags(b)
		for k, v := range x {
			if y[k] == nil || tx[k] != ty[k] || !equalNodes(v, y[k]) {
				return false
			}
		}
		return true
	}
	return slices.EqualFunc(a.Content, b.Content, equalNodes)
}

func (c *comparison) differ(kind, name, path string, nodes ...*yaml.Node) {
	c.out = append(c.out, Difference{kind, name, path})
	for _, n := range nodes {
		for _, v := range c.standIns {
			if len(fieldsHolding(n, v, nil)) > 0 {
				c.keyed = true
			}
		}
	}
}
