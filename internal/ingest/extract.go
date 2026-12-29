package ingest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/seam"
)

// Request is one ingestion: the input, the paths the operator marks, and the declarations the
// input already carries (a draft update of a sanitized document; empty for a node read).
type Request struct {
	Input        Unresolved
	Marks        []Path
	Declarations Declarations
	// Name is the machine's stored name as the API read it for this request, or empty. A HostnameConfig
	// document whose hostname equals it is removed from the stored stream (compilation.md §2.3 step 2a).
	Name string
	// Import marks an import's input, whose machine.ca.key is set apart and offered to the signer
	// (step 3a).
	Import bool
	// staged marks a remark's input, the one whose declarations may hold the CA key's typed reference.
	staged bool
}

// Candidate is a sanitized stream whose extracted values are not yet written (compilation.md
// §2.3 steps 4-5 done, step 6 pending). It holds the values only as provider values, which
// never render.
type Candidate struct {
	docs      []byte
	decl      Declarations
	values    []namedValue
	committed bool
	filled    Filled
	// caKey is the value of machine.ca.key set apart at step 3a, in its base64 form, behind a pointer
	// so that no fmt verb prints it; caAt is its path.
	caKey     *string
	caAt      Path
	caMatched bool
	// extracted is the paths of the values step 3 took out, redacted as a refusal's are.
	extracted []string
	// unstored counts the input's leading empty documents, which the sanitized text does not hold.
	unstored int
}

// Submitted is paths of the sanitized text with its documents counted as the input counts them.
func (c *Candidate) Submitted(paths []string) []string { return counted(paths, c.unstored) }

// counted is paths with n added to each one's document.
func counted(paths []string, n int) []string {
	out := make([]string, len(paths))
	for i, s := range paths {
		if p, err := ParsePath(s); err == nil {
			p.Doc += n
			s = p.String()
		}
		out[i] = s
	}
	return out
}

// Extracted is the paths of the values the candidate took out, for a caller that takes none: they
// name no value.
func (c *Candidate) Extracted() []string { return slices.Clone(c.extracted) }

type namedValue struct {
	name  string
	value provider.Value
}

// extraction is one substituted target: its minted name, its kind and its value. plain is the
// value in Go form and lives only inside Extract, for the guard and the provider value.
type extraction struct {
	name  string
	kind  provider.Kind
	plain any
	paths []Path
}

// Extract runs compilation.md §2.3 steps 2-5 on a request: parse, check the input as authored,
// identify, substitute and guard. It writes nothing; Commit performs step 6 and constructs the
// sanitized value (step 7).
func Extract(req Request) (*Candidate, error) { return extract(req, true) }

// extract is Extract; guarded is false only in tests, to build the control candidates that
// show a guard refusal is the guard's.
func extract(req Request, guarded bool) (_ *Candidate, err error) {
	docs, err := parse(req.Input)
	if err != nil {
		return nil, err
	}
	seam.At("parse")
	// Before anything loads a document: a loader writes the aliases out.
	if err := bounded(docs, req.Declarations.Embedded); err != nil {
		return nil, err
	}
	if err := unloadedRefusals(docs); err != nil {
		return nil, err
	}
	// A refusal path can run through a key that holds a value being extracted, before or after
	// substitution: every refusal is redacted against those values. When the machinery cannot
	// load a document its secret fields are unknown, and a refusal names documents only.
	known, complete := knownSecrets(docs, req.Marks)
	defer func() {
		err = position(err, req.Marks)
		if complete {
			err = redactRefusal(err, known)
		} else {
			err = documentsOnly(err)
		}
	}()
	// No request declares the CA key's typed reference (compilation.md §5.1): this is the one entry of
	// every request, and only stored data may hold the kind.
	for name, r := range req.Declarations.References {
		if r.Kind == provider.KindCAKey && !req.staged {
			return nil, refuse(RuleBadDeclaration, name)
		}
	}
	if err := validate(docs, req.Declarations); err != nil {
		return nil, err
	}
	declared, err := checkDeclarations(req.Declarations)
	if err != nil {
		return nil, err
	}
	var outerMarks, innerMarks []Path
	for _, m := range req.Marks {
		if m.Format == "" {
			outerMarks = append(outerMarks, m)
		} else {
			innerMarks = append(innerMarks, m)
		}
	}
	// Step 2a: the document the fill writes again is found before anything is identified and removed
	// after, so that every position stays that of the input. A mark that addresses it refuses as a mark
	// that addresses no node does, and no value is minted for a document that is then dropped.
	dropAt, filled := filledHostname(docs, req.Name)
	for _, m := range req.Marks {
		if m.Doc == dropAt {
			return nil, refuseAt(RuleMarkUnaddressed, []Path{m}, m.String())
		}
	}
	// A legacy hostname key is released the same way, as a key (releaseLegacyKey), where there is no such
	// document. It drops no document, so it changes no position and is removed at once.
	if dropAt < 0 {
		if filled, err = releaseLegacyKey(docs, req.Name, outerMarks); err != nil {
			return nil, err
		}
	}
	targets, err := identify(docs, outerMarks)
	if err != nil {
		return nil, err
	}
	// identify has loaded every document: a null key the library took is one it drops.
	nulls, says, err := nullKeys(docs) // no directive under such a key exempts it: it reads the key as a path
	if err != nil {
		return nil, err
	}
	if len(nulls) > 0 {
		return nil, &Refusal{Rule: RuleNonStringKey, Paths: nulls, Detail: says}
	}
	if err := refuseReferenceHolders(docs, targets, declared); err != nil {
		return nil, err
	}
	inner, embedded, err := identifyEmbedded(docs, innerMarks, declared, targets)
	if err != nil {
		return nil, err
	}
	found := append(targets, inner...)
	var caNodes map[*yaml.Node]bool
	if req.Import {
		if caNodes, err = caKeyNodes(docs, found); err != nil {
			return nil, err
		}
	}
	all, err := coalesce(found)
	if err != nil {
		return nil, err
	}
	seam.At("identify")
	removed := holdersRemoved(docs, all, declared)
	exs, err := substitute(all, req.Declarations.References)
	if err != nil {
		return nil, err
	}
	// Step 3a: the CA key takes its fixed name and typed reference, and no generation.
	for i, t := range all {
		if !caNodes[t.node] {
			continue
		}
		if _, ok := exs[i].plain.(string); !ok {
			return nil, refuseAt(RuleMarkKind, t.paths, t.paths[0].String())
		}
		exs[i].name, exs[i].kind, t.node.Value = CAKeyName, provider.KindCAKey, CAKeyName
	}
	for _, e := range embedded {
		plainStyle(e.doc)
		text, err := encodeStream([]*yaml.Node{e.doc})
		if err != nil {
			return nil, err
		}
		*e.outer = yaml.Node{
			Kind: yaml.ScalarNode, Tag: "!!str", Value: string(text), Style: yaml.LiteralStyle, Anchor: e.outer.Anchor,
			HeadComment: e.outer.HeadComment, LineComment: e.outer.LineComment, FootComment: e.outer.FootComment,
		}
	}
	decl := req.Declarations.clone()
	if decl.References == nil {
		decl.References = map[string]Reference{}
	}
	for _, ex := range exs {
		r := Reference{Kind: ex.kind, Version: 1}
		if ex.kind == provider.KindCAKey {
			r.Version = 0
		}
		decl.References[ex.name] = r
	}
	// The filled document leaves the stream here: the guard and the validation read the stored stream, so
	// the declarations and the holders move with their documents, and a refusal is given the input's
	// positions again on its way out.
	if dropAt >= 0 {
		docs = slices.Delete(docs, dropAt, dropAt+1)
		decl.Embedded, declared = shiftEmbedded(decl.Embedded, dropAt, 1)
		removed = storedHolders(removed, dropAt, 1)
	}
	out, back, err := encodeStable(docs)
	if err != nil {
		return nil, err
	}
	seam.At("substitute") // step 4 done: the candidate document and its declarations built, not guarded
	// The stored stream lacks the leading empty documents too, and nothing declared is inside one.
	unstored := len(docs) - len(back)
	if unstored > 0 {
		decl.Embedded, declared = shiftEmbedded(decl.Embedded, 0, unstored)
		removed = storedHolders(removed, 0, unstored)
	}
	// The stored text is held to the bounds too: a reference's name can be longer than the value it
	// stands for, and a read would then refuse what was accepted.
	if err := bounded(back, decl.Embedded); err != nil {
		err.(*Refusal).Paths = nil // its line is the stored form's, not that of the text sent
		return nil, err
	}
	if guarded {
		if err := guard(back, exs, declared); err != nil {
			return nil, inInput(from(err, guardSources(back, exs, declared, err)), unstored, dropAt)
		}
		// Check 3 reads the payloads, whose paths are the input's own.
		if err := checkPayloads(exs); err != nil {
			return nil, err
		}
	}
	misplaced := map[string]bool{}
	if err := validateRefs(back, decl, misplaced); err != nil {
		return nil, inInput(from(err, validateSources(exs, removed, misplaced, err)), unstored, dropAt)
	}
	c := &Candidate{docs: out, decl: decl, filled: filled, unstored: unstored}
	var at []string
	for _, ex := range exs {
		for _, p := range ex.paths {
			at = append(at, p.String())
		}
	}
	slices.Sort(at)
	var shown error = &Refusal{Paths: at}
	if complete {
		shown = redactRefusal(shown, known)
	} else {
		shown = documentsOnly(shown)
	}
	c.extracted = shown.(*Refusal).Paths
	for _, ex := range exs {
		if ex.kind == provider.KindCAKey {
			offered := ex.plain.(string)
			c.caKey, c.caAt = &offered, ex.paths[0]
			continue
		}
		v, err := provider.NewValue(ex.kind, ex.plain)
		if err != nil {
			return nil, refuseAt(RuleMarkKind, ex.paths, ex.paths[0].String())
		}
		c.values = append(c.values, namedValue{ex.name, v})
	}
	return c, nil
}

// caKeyNodes is the identified machine.ca.key nodes of an import. A target that holds one as a
// member would carry the key into a generation, so it is refused mark-kind.
func caKeyNodes(docs []*yaml.Node, ts []*target) (map[*yaml.Node]bool, error) {
	out := map[*yaml.Node]bool{}
	for i := range docs {
		n, ok := resolve(docs, i, []string{"machine", "ca", "key"})
		if ok && slices.ContainsFunc(ts, func(t *target) bool { return t.node == n }) {
			out[n] = true
		}
	}
	for _, t := range ts {
		if slices.ContainsFunc(t.node.Content, func(c *yaml.Node) bool { return out[deref(c)] }) {
			return nil, refuseAt(RuleMarkKind, t.paths, t.paths[0].String())
		}
	}
	return out, nil
}

// HasReferences reports whether the candidate's document carries or would mint any reference.
func (c *Candidate) HasReferences() bool { return len(c.decl.References) > 0 || c.caKey != nil }

// OffersCAKey reports whether step 3a set a CA key apart, which MatchCAKey must accept before Commit.
func (c *Candidate) OffersCAKey() bool { return c.caKey != nil }

// MatchCAKey offers the CA key, in its base64 form, to same: the signer's comparison with the stored
// key. A false answer is the ca-key-mismatch refusal, which names the path and no value.
func (c *Candidate) MatchCAKey(same func(offered string) bool) error {
	if c.caKey == nil {
		return errors.New("ingest: no CA key to match")
	}
	if !same(*c.caKey) {
		return refuse(RuleCAKeyMismatch, c.caAt.String())
	}
	c.caMatched = true
	return nil
}

// guardSources is the paths of every extraction whose value alone the guard refuses by refused's
// rule, or nil: the extractions refused arises from, of which it names the first mark in the
// request (exs is not in request order). The rule is the same alone as together, since an equal
// copy of any value outranks a copy within. Every reference of the run is skipped as the guard
// skips it, since a short value can be part of a generated name.
func guardSources(docs []*yaml.Node, exs []extraction, embedded map[string]string, refused error) []Path {
	var r *Refusal
	if !errors.As(refused, &r) {
		return nil
	}
	var out []Path
	for _, ex := range exs {
		var alone *Refusal
		if errors.As(guardValues(docs, []extraction{ex}, exs, embedded), &alone) && alone.Rule == r.Rule {
			out = append(out, ex.paths...)
		}
	}
	return out
}

// validateSources is the paths of the extractions a refusal of the substituted stream arises
// from: the input passed the same checks as authored, so it arises from what substitution put
// in. Those are the extractions whose reference validation found out of place (misplaced, by
// name: a document's root, or an anchored node an alias uses as a key), or, with none, those
// that took out the holder of an identified embedded document refused (removed[k], extraction
// k's).
func validateSources(exs []extraction, removed [][]string, misplaced map[string]bool, refused error) []Path {
	var r *Refusal
	if !errors.As(refused, &r) {
		return nil
	}
	var out []Path
	for k, ex := range exs {
		took := slices.ContainsFunc(removed[k], func(h string) bool { return slices.Contains(r.Paths, h) })
		if misplaced[ex.name] || len(misplaced) == 0 && took {
			out = append(out, ex.paths...)
		}
	}
	return out
}

// holdersRemoved is, for each target, the paths of the identified embedded documents whose
// holder its substitution takes out of the stream: the holder itself, however the mark reached
// it (an alias included), or a node the holder lies under.
func holdersRemoved(docs []*yaml.Node, ts []*target, declared map[string]string) [][]string {
	out := make([][]string, len(ts))
	holders := map[*yaml.Node][]string{}
	for key := range declared {
		if p, err := ParsePath(key); err == nil {
			if n, ok := resolve(docs, p.Doc, p.Pointer); ok {
				holders[n] = append(holders[n], key)
			}
		}
	}
	if len(holders) == 0 {
		return out
	}
	for k, t := range ts {
		// An alias in the subtree is not followed: substitution leaves the node it names.
		var walk func(n *yaml.Node)
		walk = func(n *yaml.Node) {
			out[k] = append(out[k], holders[n]...)
			for _, c := range n.Content {
				walk(c)
			}
		}
		walk(t.node)
	}
	return out
}

// knownSecrets is the text of every value the request would extract that can be found before
// extraction: each value the machinery redacts, and every scalar under each mark (keys included),
// outer or inside an embedded document that parses, aliases followed. complete is false when the
// machinery could not load a document, or a value it redacts is not the text of the input scalar
// at its path (schema-indirect): the input's own spelling of the secret is then unknown. Other
// failures are skipped here; identification reports them.
func knownSecrets(docs []*yaml.Node, marks []Path) (texts []string, complete bool) {
	var values []any
	complete = true
	for i, d := range docs {
		pointers, err := schemaPointers(d, i, nil)
		if err != nil {
			complete = false
		}
		for _, sp := range pointers {
			n, ok := resolve(docs, i, sp.pointer)
			if ok && n.Tag == refTag && n.Kind == yaml.ScalarNode {
				continue // already a reference: it loads as a null and holds no secret
			}
			values = append(values, sp.value)
			if atCAKey(Path{Doc: i, Pointer: sp.pointer}) {
				values = append(values, forms(extraction{kind: provider.KindCAKey, plain: sp.value})...)
			}
			if !ok || n.Kind != yaml.ScalarNode || n.Value != scalarText(sp.value) {
				complete = false
			}
		}
	}
	seen := map[*yaml.Node]bool{}
	var collect func(n *yaml.Node)
	collect = func(n *yaml.Node) {
		if n = deref(n); n == nil || seen[n] {
			return
		}
		seen[n] = true
		switch n.Kind {
		case yaml.ScalarNode:
			if n.Tag != refTag {
				values = append(values, n.Value)
			}
		case yaml.MappingNode, yaml.SequenceNode:
			// A marked mapping's keys are extracted with its members.
			for _, c := range n.Content {
				collect(c)
			}
		}
	}
	for _, m := range marks {
		n, ok := resolve(docs, m.Doc, m.Pointer)
		if ok && m.Format != "" {
			inner, err := embeddedDocument(n)
			if err != nil {
				continue
			}
			n, ok = resolveIn(root(inner), m.Inner)
		}
		if !ok {
			continue
		}
		collect(n)
	}
	return searchTexts(values), complete
}

// refuseReferenceHolders refuses mark-kind a target that is, or holds as a member, an identified
// embedded document with a reference inside it (compilation.md §3.6 item 3): its value would
// carry the reference's name, never the value the name stands for.
func refuseReferenceHolders(docs []*yaml.Node, targets []*target, declared map[string]string) error {
	holders := map[*yaml.Node]bool{}
	for key := range declared {
		p, err := ParsePath(key)
		if err != nil {
			continue
		}
		n, ok := resolve(docs, p.Doc, p.Pointer)
		if !ok {
			continue
		}
		if inner, err := embeddedDocument(n); err == nil && holdsReference(inner) {
			holders[n] = true
		}
	}
	for _, t := range targets {
		n := deref(t.node)
		held := holders[n]
		for i := 1; n.Kind == yaml.MappingNode && i < len(n.Content); i += 2 {
			held = held || holders[deref(n.Content[i])]
		}
		if held {
			return refuseAt(RuleMarkKind, t.paths, t.paths[0].String())
		}
	}
	return nil
}

// holdsReference reports whether n or any node under it is a !bwref. An alias needs no visit: its
// anchored node is visited where it stands.
func holdsReference(n *yaml.Node) bool {
	if n.Tag == refTag {
		return true
	}
	for _, c := range n.Content {
		if holdsReference(c) {
			return true
		}
	}
	return false
}

// embeddedDoc is an identified embedded document with marks inside it: the outer string scalar
// that holds it and its parsed document, which substitution changes and extract writes back.
type embeddedDoc struct {
	outer, doc *yaml.Node
}

// identifyEmbedded resolves marks inside identified embedded documents (compilation.md §2.2,
// §5.4). The outer path must be declared in embedded with the mark's format; an embedded
// document is parsed once however many marks it holds. Its outer scalar must not itself be
// extracted: it cannot be both a reference and the document holding one.
func identifyEmbedded(docs []*yaml.Node, marks []Path, declared map[string]string, outer []*target) ([]*target, []embeddedDoc, error) {
	extracted := map[*yaml.Node]bool{}
	for _, t := range outer {
		extracted[t.node] = true
	}
	parsed := map[string]*embeddedDoc{}
	var order []string
	var out []*target
	byNode := map[*yaml.Node]*target{}
	for _, m := range marks {
		holder := Path{Doc: m.Doc, Pointer: m.Pointer}
		key := holder.String()
		if format, ok := declared[key]; !ok || format != m.Format {
			return nil, nil, refuseAt(RuleBadPath, []Path{m}, m.String())
		}
		e, ok := parsed[key]
		if !ok {
			n, found := resolve(docs, m.Doc, m.Pointer)
			if !found || extracted[n] {
				return nil, nil, refuseAt(RuleEmbedded, []Path{m}, key)
			}
			doc, err := embeddedDocument(n)
			if err != nil {
				return nil, nil, refuseAt(RuleEmbedded, []Path{m}, key)
			}
			e = &embeddedDoc{outer: n, doc: doc}
			parsed[key] = e
			order = append(order, key)
		}
		n, found := resolveIn(root(e.doc), m.Inner)
		if !found {
			return nil, nil, refuseAt(RuleMarkUnaddressed, []Path{m}, m.String())
		}
		if n.Tag == refTag {
			continue
		}
		if t, dup := byNode[n]; dup {
			t.paths = append(t.paths, m)
			continue
		}
		if _, _, err := valueOf(n); err != nil {
			return nil, nil, refuseAt(RuleMarkKind, []Path{m}, m.String())
		}
		t := &target{node: n, paths: []Path{m}}
		byNode[n] = t
		out = append(out, t)
	}
	var docsOut []embeddedDoc
	for _, k := range order {
		docsOut = append(docsOut, *parsed[k])
	}
	return out, docsOut, nil
}

// plainStyle drops the author's styles and comments from an embedded document before it is
// re-serialized (compilation.md §5.4: formatting, comments and quoting are not preserved; an
// identified JSON document is written back as block YAML).
func plainStyle(n *yaml.Node) {
	n.Style = 0
	n.HeadComment, n.LineComment, n.FootComment = "", "", ""
	for _, c := range n.Content {
		plainStyle(c)
	}
}

// coalesce drops each target that is a member value of a mapping target and is reached only
// through it: the mapping's extraction carries its value, which substituting it first would
// turn into a reference the mapping cannot hold. A member that aliases a target, or a target
// that is also reached outside the mapping, cannot be carried and refuses the mapping. An alias
// that reaches a member from outside needs an anchor on it, which identification has already
// refused (valueOf).
func coalesce(ts []*target) ([]*target, error) {
	byNode := map[*yaml.Node]*target{}
	for _, t := range ts {
		byNode[t.node] = t
	}
	inside := map[*target]bool{}
	for _, p := range ts {
		if p.node.Kind != yaml.MappingNode {
			continue
		}
		for i := 1; i < len(p.node.Content); i += 2 {
			m := p.node.Content[i]
			c := byNode[deref(m)]
			if c == nil {
				continue
			}
			if m.Kind == yaml.AliasNode || !reachedOnlyThrough(c.paths, p.paths) {
				return nil, refuseAt(RuleMarkKind, p.paths, p.paths[0].String())
			}
			inside[c] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(ts), func(t *target) bool { return inside[t] }), nil
}

// reachedOnlyThrough reports whether every path in cs lies strictly below a path in ps.
func reachedOnlyThrough(cs, ps []Path) bool {
	for _, c := range cs {
		if !slices.ContainsFunc(ps, func(p Path) bool { return below(c, p) }) {
			return false
		}
	}
	return true
}

func below(c, p Path) bool {
	if c.Doc != p.Doc || c.Format != p.Format {
		return false
	}
	if c.Format == "" {
		return len(c.Pointer) > len(p.Pointer) && slices.Equal(c.Pointer[:len(p.Pointer)], p.Pointer)
	}
	return slices.Equal(c.Pointer, p.Pointer) && len(c.Inner) > len(p.Inner) && slices.Equal(c.Inner[:len(p.Inner)], p.Inner)
}

// substitute replaces each target node in place by a reference under a newly minted name
// (compilation.md §5.1: "s-" and a random identifier, never derived from the value). The node
// keeps its anchor and comments, so every alias of it yields the reference.
func substitute(targets []*target, taken map[string]Reference) ([]extraction, error) {
	minted := map[string]bool{}
	var out []extraction
	for _, t := range targets {
		kind, plain, err := valueOf(t.node)
		if err != nil {
			return nil, refuseAt(RuleMarkKind, t.paths, t.paths[0].String())
		}
		name := "s-" + provider.NewValueID()
		if _, dup := taken[name]; dup || minted[name] {
			return nil, errors.New("ingest: a minted name collided; retry")
		}
		minted[name] = true
		*t.node = yaml.Node{
			Kind: yaml.ScalarNode, Tag: refTag, Value: name, Anchor: t.node.Anchor,
			HeadComment: t.node.HeadComment, LineComment: t.node.LineComment, FootComment: t.node.FootComment,
		}
		out = append(out, extraction{name: name, kind: kind, plain: plain, paths: t.paths})
	}
	return out, nil
}

// encodeStream writes the documents through the pinned encoder with two-space indentation.
func encodeStream(docs []*yaml.Node) ([]byte, error) {
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	for _, d := range docs {
		if err := enc.Encode(d); err != nil {
			return nil, errors.New("ingest: the sanitized stream could not be encoded")
		}
	}
	if err := enc.Close(); err != nil {
		return nil, errors.New("ingest: the sanitized stream could not be encoded")
	}
	return b.Bytes(), nil
}

// unloadedRefusals is the end of step 2 of compilation.md §2.3: what is refused before the machinery loads a document,
// because it drops the document or panics on it, or because another version of it reads the text otherwise.
// It names documents only.
func unloadedRefusals(docs []*yaml.Node) error {
	if bad := volumeKindDocs(docs); len(bad) > 0 {
		return &Refusal{Rule: RuleSchemaUnloadable, Paths: bad, Detail: volumeKindDetail}
	}
	// Each document is written alone: writing the stream drops its empty documents, which would move the others.
	var dropped, merged, empty []string
	for i, d := range docs {
		one, err := encodeStream([]*yaml.Node{d})
		if err != nil {
			return err
		}
		if noDocument(one) {
			empty = append(empty, fmt.Sprintf("doc[%d]", i))
		}
		lost, err := droppedDocs(one)
		if err != nil {
			return refuse(RuleSchemaUnloadable) // the machinery's own decoder does not take the text
		}
		keys, err := mergeKeyDocs(one)
		if err != nil {
			return refuse(RuleSchemaUnloadable)
		}
		if len(lost) > 0 {
			dropped = append(dropped, fmt.Sprintf("doc[%d]", i))
		}
		if len(keys) > 0 {
			merged = append(merged, fmt.Sprintf("doc[%d]", i))
		}
	}
	if len(dropped) > 0 {
		return &Refusal{Rule: RuleSchemaUnloadable, Paths: dropped, Detail: NoAPIVersionMessage}
	}
	if len(merged) > 0 {
		return &Refusal{Rule: RuleMergeKey, Paths: merged, Detail: MergeKeyMessage}
	}
	// A stream of empty documents alone would be written as nothing, which does not parse back.
	if len(empty) == len(docs) {
		return &Refusal{Rule: RuleSchemaUnloadable, Paths: empty, Detail: "the stream holds only empty documents"}
	}
	return nil
}

// noDocument reports whether a written text parses back as no document: nothing, or a comment alone.
func noDocument(written []byte) bool {
	return errors.Is(yaml.NewDecoder(bytes.NewReader(written)).Decode(new(yaml.Node)), io.EOF)
}

// writesNothing reports whether d, written alone, is no document.
func writesNothing(d *yaml.Node) (bool, error) {
	one, err := encodeStream([]*yaml.Node{d})
	if err != nil {
		return false, err
	}
	return noDocument(one), nil
}

// encodeStable writes the documents as encodeStream does, then writes their parse again until the
// text no longer changes, and returns that text and its parse. The encoder moves a blank line
// inside a run of comments when it writes a parsed document (talosctl writes such runs), so its
// first output is not always what it writes for that output's own parse; a staged document must
// be, since a mark re-encodes it and refuses any other change (compilation.md §3.6 item 3).
//
// The encoder lets go of a tail of comments one blank-line-separated run per write, so the number
// of writes grows with the blank lines in the text and a fixed count refused a configuration that
// had several such tails (a generated Talos v1.14 configuration has four). The bound is therefore
// the number of blank lines in the first output plus two. That each write consumes at least one
// blank line is an observation, not a proof. The bound is safe if it is wrong: the loop accepts
// only a fixed point, so a bound that is too small can only refuse a stream, never accept one
// that is not stable.
func encodeStable(docs []*yaml.Node) ([]byte, []*yaml.Node, error) {
	return encodeStableWith(docs, encodeStream)
}

// encodeStableWith is encodeStable with the encoder given, so that a test can give one that never
// settles.
func encodeStableWith(docs []*yaml.Node, encode func([]*yaml.Node) ([]byte, error)) ([]byte, []*yaml.Node, error) {
	out, err := encode(docs)
	if err != nil {
		return nil, nil, err
	}
	rounds := 2
	for _, line := range bytes.Split(out, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			rounds++
		}
	}
	for range rounds {
		back, err := parseStream(out)
		if err != nil {
			return nil, nil, errors.New("ingest: the sanitized stream does not parse back")
		}
		again, err := encode(back)
		if err != nil {
			return nil, nil, err
		}
		if bytes.Equal(again, out) {
			return out, back, nil
		}
		out = again
	}
	return nil, nil, errors.New("ingest: the sanitized stream has no stable encoding")
}

// CreateError is a create callback's failure for one reference. It names the reference and
// answers errors.Is for the cause, but never renders or returns it: the callback's message is
// the caller's text and can hold the value it was writing, and a reporter that walks a chain
// through Unwrap renders every error it reaches. errors.As cannot reach the cause for the same
// reason: it would hand the caller the error itself.
// The cause sits behind a function, not in an error field, so that reflection over a CreateError
// (any fmt verb without a method, or an enclosing error's unexported field) shows an address.
type CreateError struct {
	Name  string
	cause func() error
}

func newCreateError(name string, err error) *CreateError {
	return &CreateError{Name: name, cause: func() error { return err }}
}

func (e *CreateError) Error() string {
	return fmt.Sprintf("ingest: creating the generation of %s failed", e.Name)
}

// Format prints the message for every verb.
func (e *CreateError) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, e.Error()) }

// Is reports whether the cause's chain holds target.
func (e *CreateError) Is(target error) bool {
	return e.cause != nil && errors.Is(e.cause(), target)
}

// Commit performs compilation.md §2.3 step 6 through create, once per extracted value in order,
// then constructs the sanitized value (step 7). A failed create returns a CreateError and no
// sanitized value; a candidate commits at most once, failed or not.
func (c *Candidate) Commit(ctx context.Context, create func(ctx context.Context, name string, v provider.Value) error) (Sanitized, error) {
	if c == nil || len(c.docs) == 0 || create == nil {
		return Sanitized{}, errors.New("ingest: no candidate to commit")
	}
	if c.committed {
		return Sanitized{}, errors.New("ingest: the candidate was already committed")
	}
	if c.caKey != nil && !c.caMatched {
		return Sanitized{}, errors.New("ingest: the candidate's CA key was not matched")
	}
	c.committed = true
	for i, v := range c.values {
		if i == 1 {
			seam.At("generation-first") // step 6 part done: the first generation created, more to come
		}
		if err := create(ctx, v.name, v.value); err != nil {
			return Sanitized{}, newCreateError(v.name, err)
		}
	}
	seam.At("generation") // step 6 done: every generation created, nothing constructed
	return newSanitized(c.docs, c.decl), nil
}
