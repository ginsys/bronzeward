package compile

import (
	"errors"
	"fmt"
	"io"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// RuleFidelity refuses a composition its trace or flip passes do not reproduce: a pass that does
// not compose or validate when the real one does, a different tree shape, a leaf that differs
// from the real one without carrying a tracer, or one that carries a tracer without differing
// (compilation.md §8.1: fidelity fails closed).
const RuleFidelity Rule = "fidelity"

// Source is one composition input: the import base or one fragment revision, sanitized, with the
// pinned value of every reference it declares.
type Source struct {
	Revision string                    // the source revision
	Digest   string                    // the hex SHA-256 of the revision's stored text
	Text     ingest.Sanitized          // the sanitized text
	Values   map[string]provider.Value // the pinned values, by reference name
	Name     string                    // a fragment's name, for a refusal that names layers
}

// Input is one machine's composition: its import base, its fragments in composition order
// (compilation.md §6 step 1) and the platform mode it is validated in.
type Input struct {
	Base      Source
	Fragments []Source
	Mode      Mode
	// Name is the machine's name, or empty for a machine with none: the hostname the compiler fills
	// where the composition sets none (compilation.md §6 step 5a).
	Name string
	// Imported is what the import removed from the stored base (compilation.md §2.3 step 2a), the zero
	// value when it removed nothing.
	Imported ImportedHostname
	// Contract is the cluster's Talos contract, required: the composed output is refused where a
	// node of that contract cannot decode it.
	Contract string
}

// ImportedHostname is the record of an import's step 2a: Name is the machine name whose HostnameConfig
// the import removed, and Equal says that document was exactly the one the fill writes for it.
type ImportedHostname struct {
	Name  string
	Equal bool
}

// Compiled is one machine's compiled configuration and the outcome of every reference
// occurrence. Like Materialized, every fmt verb prints a placeholder and the marshallers fail.
type Compiled struct {
	m        Materialized
	outcomes []outcome
	origins  []Origin // by source: 0 the import base, i+1 fragment i
	// redacted is the configuration Redacted shows (compilation.md §8.3), or nil with redactErr
	// saying why it could not be redacted; it holds no value.
	redacted  *string
	redactErr error
	formOnly  bool
	hostname  Hostname
	// nodeSecret is whether a secret reference's value is a leaf the node name derives from.
	nodeSecret bool
}

// FormOnly reports whether the composed configuration holds the same documents, keys and values as
// the import base and differs from it in form only: comments and encoding. It is false for anything
// the comparison cannot decide, and for a base with an identified embedded document, whose string
// the resolver writes back in its own encoding.
func (c Compiled) FormOnly() bool { return c.formOnly }

// MachineRole is the compiled artifact's role (persistence-api.md §10.3.3): the machine.type of the
// composed configuration, read as an import base's is (ingest.MachineRole), "" where it names neither
// role. No secret reference can hold it: at that field the validation pass keeps a stand-in, which
// is no machine type, so such a composition is refused.
func (c Compiled) MachineRole() string { return ingest.MachineRole(c.m.bytes()) }

func sameInForm(base ingest.Resolved, m Materialized) bool {
	if base.Embedded() {
		return false
	}
	text, err := base.Input().Bytes()
	return err == nil && formOnly(text, m.bytes())
}

// outcome is where one tracer's value ended up: the output paths holding it, or the fragment
// that overrode it.
type outcome struct {
	tracer  ingest.Tracer
	source  int      // 0 the import base, i+1 fragment i
	paths   []string // the output paths, or none when overridden; cleared once shown is set
	by      int      // the overriding fragment's index, or -1
	shown   []string // paths, redacted (compilation.md §8.3)
	shownAt string   // the occurrence's source path, redacted
}

// traced is a tracer and the source it was placed in.
type traced struct {
	ingest.Tracer
	source int
}

// Materialized is the compiled configuration.
func (c Compiled) Materialized() Materialized { return c.m }

// Compile performs compilation.md §6 steps 4 to 8 on in: it resolves every source, composes them,
// traces the composition with a trace pass and a flip pass per boolean reference, attributes
// every output leaf holding a reference's value, names the fragment that overrode every other
// occurrence from the trace pass's prefix compositions, checks the output for copies and base
// overrides (step 7), and validates the real composition and every pass in the node's mode. A
// refusal names rules and paths, a path token holding a resolved value redacted (§8.3). A real
// rejection is returned as Compose returns it, and an invalid real configuration as Validate
// does, with the machinery's message redacted by the trace pass's message of the same step, or
// withheld (§8.3). Validation follows step 7 and the trace
// passes, so a step-7 refusal or a pass that fails to compose or attribute is returned first; an
// invalid real configuration is then returned as Validate returns it, before any pass's own
// validation.
//
// The hostname is decided once, from the first compilation (step 5a): where the composition sets
// none and the machine has a name, the patch of hostnamePatch is composed last and the same compile
// runs again over every source and the patch, taking no decision. The patch holds no reference, so
// no record names it.
func Compile(in Input) (_ Compiled, rejected error) {
	// The machinery panics on input it cannot copy, and a publication runs outside any request
	// (ginsys/bronzeward#1706). The panic value can quote the input, so it is dropped.
	defer func() {
		if recover() != nil {
			rejected = &Error{Rule: RuleRejected, Message: "the Talos library failed on this configuration; " +
				"a mapping key that is not a plain string is one cause: write it in quotes and save again"}
		}
	}()
	sources := append([]Source{in.Base}, in.Fragments...)
	c, err := compile(in, sources, true)
	if err != nil {
		return Compiled{}, newRedactor(sources).paths(err)
	}
	if c.hostname.Source != HostnameMachineName {
		return c, nil
	}
	patch, err := hostnamePatch(c.hostname.Name)
	if err != nil {
		return Compiled{}, err
	}
	filled, err := compile(in, append(sources, patch), false)
	if err != nil {
		return Compiled{}, newRedactor(sources).paths(err)
	}
	filled.hostname, filled.origins = c.hostname, origins(sources)
	return filled, nil
}

// notOverriddenByPatch refuses an outcome overridden by the hostname patch, the source past the
// caller's fragments: no record or refusal can name it, and Provenance would read past the origins.
// No input reaches it today (a reference cannot sit in the document the patch replaces); it stands
// between a future field of that document and a base-override refusal naming no fragment (step 7)
// or the out-of-range read.
func notOverriddenByPatch(outcomes []outcome, fragments int) error {
	for _, o := range outcomes {
		if o.by >= fragments {
			return fidelity()
		}
	}
	return nil
}

func compile(in Input, sources []Source, decide bool) (Compiled, error) {
	if _, err := ParseMode(string(in.Mode)); err != nil {
		return Compiled{}, err
	}
	// A contract with no decode data is refused, an empty one with it: the output of no compile goes
	// unchecked.
	decodes, ok := DecodeData[in.Contract]
	if !ok {
		return Compiled{}, &Error{Rule: RuleContract, Message: "the cluster's contract is not one this build renders"}
	}
	newValues, err := refusedValues(in.Contract)
	if err != nil {
		return Compiled{}, err
	}
	// Each source revision is composed once (compilation.md §6 step 1): composed twice, it would be
	// recorded as overridden by itself, its occurrences numbered twice.
	composed := map[string]bool{}
	for i, s := range sources {
		if composed[s.Revision] {
			return Compiled{}, fmt.Errorf("compile: %s: source revision composed twice", inputName(i))
		}
		composed[s.Revision] = true
	}
	real := make([]ingest.Resolved, len(sources))
	for i, s := range sources {
		r, err := ingest.Resolve(s.Text, s.Values)
		if err != nil {
			return Compiled{}, &InputError{Input: inputName(i), Err: err}
		}
		real[i] = r
	}
	m, cause, err := compose(real[0], real[1:])
	trace, first, ts, hs, traceErr := traceAll(sources)
	if err != nil {
		return Compiled{}, explain("composition", err, cause, sources, ts, traceErr, func() (string, error) {
			_, c, err := compose(trace[0], trace[1:])
			return c, err
		})
	}
	if traceErr != nil {
		return Compiled{}, traceErr
	}
	tm, err := Compose(trace[0], trace[1:])
	if err != nil {
		return Compiled{}, fidelity()
	}
	attrs, hosts, err := attribute(m.bytes(), tm.bytes(), ts, hs)
	if err != nil {
		return Compiled{}, err
	}
	traceLeaves, err := leaves(tm.bytes(), hosts)
	if err != nil {
		return Compiled{}, fidelity()
	}
	var flips []Materialized
	for _, t := range ts {
		if t.Kind() != ingest.TraceBoolean {
			continue
		}
		fs := slices.Clone(trace)
		s := sources[t.source]
		if fs[t.source], _, _, err = ingest.Trace(s.Text, s.Values, first[t.source], t.ID()); err != nil {
			return Compiled{}, fidelity()
		}
		fm, err := Compose(fs[0], fs[1:])
		if err != nil {
			return Compiled{}, fidelity()
		}
		if attrs[t.ID()], err = flipped(traceLeaves, fm.bytes(), hosts); err != nil {
			return Compiled{}, err
		}
		flips = append(flips, fm)
	}
	var hostname Hostname
	if decide {
		if hostname, err = decideHostname(in.Name, m, tm, flips); err != nil {
			return Compiled{}, fidelity()
		}
		if hostname.Source == HostnameMachineName {
			// The fill comes before the output check (steps 5a and 7): the second compile, over the
			// patch, checks and validates everything, and a copy of the literal it replaces is none.
			return Compiled{hostname: hostname}, nil
		}
	}
	pre := prefixes{sources: sources, real: real, trace: trace, first: first, hosts: hs}
	outcomes := make([]outcome, len(ts))
	for i, t := range ts {
		o := outcome{tracer: t.Tracer, source: t.source, paths: attrs[t.ID()], by: -1}
		if len(o.paths) > 0 && t.source == 0 && len(sources) > 1 {
			if o.by, err = pre.narrowed(t, len(o.paths)); err != nil {
				return Compiled{}, err
			}
		}
		if len(o.paths) == 0 {
			present, err := pre.presence(t)
			if err != nil {
				return Compiled{}, err
			}
			if o.by, err = overrider(t.source, present); err != nil {
				return Compiled{}, err
			}
		}
		outcomes[i] = o
	}
	realLeaves, err := leaves(m.bytes(), hosts)
	if err != nil {
		return Compiled{}, fidelity()
	}
	realKeys, err := keys(m.bytes(), hosts)
	if err != nil {
		return Compiled{}, fidelity()
	}
	// The compile that takes no decision is the one over the hostname patch, the last source.
	if !decide {
		if err := notOverriddenByPatch(outcomes, len(in.Fragments)); err != nil {
			return Compiled{}, err
		}
	}
	if err := checkOutput(realLeaves, realKeys, sources, outcomes); err != nil {
		return Compiled{}, err
	}
	checked, rts, err := validationPasses(sources, first, ts)
	if err != nil {
		return Compiled{}, err
	}
	// The composed output is what a node gets: patches, the hostname and the library's own encoding
	// included. A library newer than the cluster's contract loads what such a node does not. This is
	// asked before validation, whose sentence can quote a part of a secret field that only the newer
	// library knows.
	places, err := undecodable(decodes, newValues, m.bytes())
	if err != nil {
		return Compiled{}, err
	}
	// What a node cannot decode is reported before a value it does not know.
	if unknown := slices.DeleteFunc(slices.Clone(places), func(p place) bool { return p.since != "" }); len(unknown) > 0 {
		return Compiled{}, decodeError(in.Contract, unknown, newRedactor(sources))
	}
	if len(places) > 0 {
		return Compiled{}, valueError(in.Contract, places, newRedactor(sources))
	}
	if cause, err := m.validate(in.Mode); err != nil {
		// The message of the restored trace pass is the template: only its text redacts the
		// real message, and its own text never leaves (compilation.md §8.3).
		err = explain("validation", err, cause, sources, rts, nil, func() (string, error) { return checked[0].validate(in.Mode) })
		// Only stored texts are named: a second compile has the fill's patch after them.
		stored := 1 + len(in.Fragments)
		return Compiled{}, nameRefused(err, sources[:stored], real[:stored], m.bytes())
	}
	// And a key such a node would have merged otherwise from the same layers.
	if err := mergeRefusal(in.Contract, sources, real, m.bytes()); err != nil {
		return Compiled{}, err
	}
	if err := repeatRefusal(sources, real, m.bytes()); err != nil {
		return Compiled{}, err
	}
	// And a setting of which the node would get one form only.
	if err := twoFormsRefusal(sources, real, m.bytes()); err != nil {
		return Compiled{}, err
	}
	for _, p := range checked {
		if err := p.Validate(in.Mode); err != nil {
			return Compiled{}, fidelity()
		}
	}
	// The kept outcomes hold redacted paths only: fmt reaches an unexported field by reflection,
	// past Compiled's own placeholder.
	red := newRedactor(sources)
	c := Compiled{m: m, origins: origins(sources), formOnly: sameInForm(real[0], m), hostname: hostname,
		nodeSecret: holdsNodeLeaf(m.bytes(), outcomes)}
	if !decide && !c.formOnly && in.Imported.Equal && in.Imported.Name == in.Name {
		// The second compile of a fill: the base lost the fill's own document at import, and the composition
		// has it back. Only that document is set aside (compilation.md §6.1 item 5).
		c.formOnly = sameInFormBut(real[0], m, in.Name)
	}
	if text, err := redactedText(m.bytes(), hosts, outcomes, red); err != nil {
		c.redactErr = err
	} else {
		c.redacted = &text
	}
	for i, o := range outcomes {
		outcomes[i].shownAt = red.path(o.tracer.Path().String())
		for _, p := range o.paths {
			outcomes[i].shown = append(outcomes[i].shown, red.path(p))
		}
		outcomes[i].paths = nil
	}
	c.outcomes = outcomes
	return c, nil
}

// traceAll traces every source, ids in source order: the trace pass's inputs, each source's
// first id, the tracers and the hosts. Two tracers a message or a leaf could not tell apart
// refuse.
func traceAll(sources []Source) ([]ingest.Resolved, []int, []traced, []ingest.Host, error) {
	trace := make([]ingest.Resolved, len(sources))
	first := make([]int, len(sources))
	var ts []traced
	var hs []ingest.Host
	for i, s := range sources {
		first[i] = len(ts)
		r, xs, h, err := ingest.Trace(s.Text, s.Values, first[i], -1)
		if err != nil {
			return nil, nil, nil, nil, &InputError{Input: inputName(i), Err: err}
		}
		trace[i] = r
		hs = append(hs, h...)
		for _, x := range xs {
			ts = append(ts, traced{x, i})
		}
	}
	for i, t := range ts {
		for _, u := range ts[i+1:] {
			if err := t.Indistinct(u.Tracer); err != nil {
				return nil, nil, nil, nil, fmt.Errorf("compile: %w", err)
			}
		}
	}
	return trace, first, ts, hs, nil
}

// validationPasses is the trace pass and each boolean's flip pass, composed again with the value of
// every schema-secret reference restored in memory: the machinery's content checks (a PEM block,
// a key) reject a stand-in of a secret field, which the real composition passes. A reference the
// operator marked outside those fields keeps its stand-in. The compositions are validated and
// dropped. A refusal of them is the bare fidelity refusal, and no message of theirs is used,
// since it could quote a secret (compilation.md §8.1).
//
// The first composition is the trace pass restored, and its tracers are the second result. They
// redact the message of an invalid real composition, as the stand-in pass's tracers redact the
// message of any other step: the real composition and this pass differ only where a stand-in
// stands, and a restored value is quoted by its tracer like any other.
func validationPasses(sources []Source, first []int, ts []traced) ([]Materialized, []traced, error) {
	secrets := make([]ingest.SecretLeaves, len(sources))
	for i, s := range sources {
		var err error
		if secrets[i], err = ingest.SchemaSecretLeaves(s.Text, s.Values); err != nil {
			return nil, nil, fidelity()
		}
	}
	var rts []traced
	pass := func(flip int, at int) (Materialized, error) {
		in := make([]ingest.Resolved, len(sources))
		for i, s := range sources {
			f := -1
			if i == at {
				f = flip
			}
			r, xs, _, err := ingest.TraceKeeping(s.Text, s.Values, first[i], f, secrets[i])
			if err != nil {
				return Materialized{}, fidelity()
			}
			in[i] = r
			if flip < 0 {
				for _, x := range xs {
					rts = append(rts, traced{x, i})
				}
			}
		}
		m, err := Compose(in[0], in[1:])
		if err != nil {
			return Materialized{}, fidelity()
		}
		return m, nil
	}
	m, err := pass(-1, -1)
	if err != nil {
		return nil, nil, err
	}
	out := []Materialized{m}
	for _, t := range ts {
		if t.Kind() != ingest.TraceBoolean {
			continue
		}
		if m, err = pass(t.ID(), t.source); err != nil {
			return nil, nil, err
		}
		out = append(out, m)
	}
	return out, rts, nil
}

// explain sets the message of a real rejection or invalid verdict as compilation.md §8.3 shows
// it: cause, the machinery's message, redacted by the message the same step gave on the trace
// pass (trace), when that pass was traced and the step refused it alike; otherwise withheld. The
// step's input holds an unmarked value, a boolean, a mapping reference's key or a restored secret
// too short to mark a quote, when such a reference is placed in a source up to the rejected one, or
// in any source for the final load and for validation. Any other error is returned as is.
func explain(step string, err error, cause string, sources []Source, ts []traced, traceErr error, trace func() (string, error)) error {
	var e *Error
	if !errors.As(err, &e) || cause == "" {
		return err
	}
	tc := ""
	if traceErr == nil {
		c, terr := trace()
		var te *Error
		if errors.As(terr, &te) && te.Rule == e.Rule && te.Input == e.Input {
			tc = c
		}
	}
	upto := len(sources) - 1
	for i := range sources {
		if inputName(i) == e.Input {
			upto = i
		}
	}
	unmarked := slices.ContainsFunc(ts, func(t traced) bool {
		return (t.Kind() == ingest.TraceBoolean || t.Member() >= 0 || t.Unmarkable(copyFloor)) && t.source <= upto
	})
	e.Message, _ = redactMessage(step, cause, tc, ts, unmarked, newRedactor(sources))
	return err
}

func inputName(i int) string {
	if i == 0 {
		return "base"
	}
	return fmt.Sprintf("fragment[%d]", i-1)
}

func fidelity(paths ...string) error { return &Error{Rule: RuleFidelity, Paths: paths} }

// leaf is one value node of a composed stream. On the real side its value is plaintext: it is
// compared and never printed or returned.
type leaf struct {
	path  string
	kind  yaml.Kind
	tag   string
	value string
}

// leaves is every value node of a composed stream, descending into the identified embedded
// documents hosts names.
func leaves(b []byte, hosts map[string]string) ([]leaf, error) {
	var out []leaf
	err := ingest.WalkLeaves(b, hosts, func(p ingest.Path, n *yaml.Node) error {
		l := leaf{path: p.String(), kind: n.Kind}
		if n.Kind == yaml.ScalarNode {
			l.tag, l.value = n.Tag, n.Value
		}
		out = append(out, l)
		return nil
	})
	return out, err
}

// keys is every mapping key of a composed stream, at the path of the value it names, descending
// into the identified embedded documents hosts names. A key that is not a scalar is each scalar it
// holds. Like a leaf's, its value is compared and never printed or returned.
func keys(b []byte, hosts map[string]string) ([]leaf, error) {
	var out []leaf
	var add func(p string, n *yaml.Node)
	add = func(p string, n *yaml.Node) {
		if n.Kind == yaml.AliasNode && n.Alias != nil {
			n = n.Alias
		}
		if n.Kind == yaml.ScalarNode {
			out = append(out, leaf{path: p, kind: n.Kind, tag: n.Tag, value: n.Value})
			return
		}
		for _, c := range n.Content {
			add(p, c)
		}
	}
	err := ingest.WalkKeys(b, hosts, func(p ingest.Path, k *yaml.Node) error {
		add(p.String(), k)
		return nil
	})
	return out, err
}

// hostsOf finds a composed trace stream's identified embedded documents: every string that is
// exactly a document the trace pass wrote (ingest.Host), by path. Documents of two formats can
// trace to the same text (a boolean has no stand-in), and the text cannot tell them apart, so
// that fails closed.
func hostsOf(b []byte, hs []ingest.Host) (map[string]string, error) {
	hosts := map[string]string{}
	err := ingest.WalkLeaves(b, nil, func(p ingest.Path, n *yaml.Node) error {
		if n.Kind != yaml.ScalarNode {
			return nil
		}
		for _, h := range hs {
			f := h.HostFormat(n.Value)
			if f == "" {
				continue
			}
			if g, ok := hosts[p.String()]; ok && g != f {
				return fidelity()
			}
			hosts[p.String()] = f
		}
		return nil
	})
	return hosts, err
}

// shapeDiffers is the first path at which two walks stop having the same nodes, kinds and scalar
// tags in the same places, or "" when they do not.
func shapeDiffers(a, b []leaf) (string, bool) {
	for i := range min(len(a), len(b)) {
		if a[i].path != b[i].path || a[i].kind != b[i].kind || a[i].tag != b[i].tag {
			return a[i].path, true
		}
	}
	return "", len(a) != len(b)
}

// attribute walks the real and the trace composition in parallel (SP's attribution, compilation.md
// §8.1): every leaf where they differ must carry a tracer and is attributed to every tracer it
// carries, and a leaf that carries one must differ. It returns the attributed output paths by
// tracer id and the trace composition's identified embedded documents.
func attribute(real, trace []byte, ts []traced, hs []ingest.Host) (map[int][]string, map[string]string, error) {
	hosts, err := hostsOf(trace, hs)
	if err != nil {
		return nil, nil, fidelity()
	}
	rl, err := leaves(real, hosts)
	if err != nil {
		return nil, nil, fidelity()
	}
	tl, err := leaves(trace, hosts)
	if err != nil {
		return nil, nil, fidelity()
	}
	if at, ok := shapeDiffers(rl, tl); ok {
		return nil, nil, fidelity(at)
	}
	attrs := map[int][]string{}
	for i, l := range tl {
		if l.kind != yaml.ScalarNode {
			continue
		}
		differs := rl[i].value != l.value
		carried := false
		for _, t := range ts {
			if t.Carried(l.value) {
				carried = true
				attrs[t.ID()] = append(attrs[t.ID()], l.path)
			}
		}
		if differs != carried {
			return nil, nil, fidelity(l.path)
		}
	}
	return attrs, hosts, nil
}

// flipped is the output paths a flip pass changes against the trace pass: the flipped boolean's
// (SP's attributeFlip). The two must have the same shape.
func flipped(trace []leaf, flip []byte, hosts map[string]string) ([]string, error) {
	fl, err := leaves(flip, hosts)
	if err != nil {
		return nil, fidelity()
	}
	if at, ok := shapeDiffers(trace, fl); ok {
		return nil, fidelity(at)
	}
	var paths []string
	for i, l := range trace {
		if l.kind == yaml.ScalarNode && l.value != fl[i].value {
			paths = append(paths, l.path)
		}
	}
	return paths, nil
}

const compiledText = "[compiled configuration]"

var errCompiledRender = errors.New("compile: a compiled configuration is not marshalled")

func (Compiled) String() string               { return compiledText }
func (Compiled) GoString() string             { return compiledText }
func (Compiled) Format(f fmt.State, _ rune)   { io.WriteString(f, compiledText) }
func (Compiled) MarshalJSON() ([]byte, error) { return nil, errCompiledRender }
func (Compiled) MarshalText() ([]byte, error) { return nil, errCompiledRender }
func (Compiled) MarshalYAML() (any, error)    { return nil, errCompiledRender }
