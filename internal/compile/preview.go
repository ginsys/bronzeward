package compile

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// ErrNotText is a reference whose secret is neither plain text nor the Talos CA key: what it does to a
// composition is not known without its value.
var ErrNotText = errors.New("compile: a reference whose secret is no text")

var errTakenApart = errors.New("compile: a secret stands in a part of a value or in a name")

// Preview composes stored texts without a key: made-up text stands for each secret, the same for one
// secret in every composition of one Preview, so two of its results are equal where the texts are.
type Preview struct {
	by      map[previewed]string
	secrets map[string]stoodFor // by the text that stands for it
}

type previewed struct{ key, encoding string }

type stoodFor struct {
	name, key string // the name in the first text that has it
	ref       ingest.Reference
}

// Part is one text of a preview and the secret behind each of its references.
type Part struct {
	Text ingest.Sanitized
	Keys map[string]string
}

// TwoForms is a setting that one text gives in the old form and another in a newer document (§6 step 7):
// the path of the old form, the newer document's kind, and the texts of each by position.
type TwoForms struct {
	Old, Kind      string
	OldIn, NewerIn []int
}

// Composed is a composition and its digest, of the made-up values. In the text the references stand again,
// under names of their own, and Keys is the secret behind each.
type Composed struct {
	Text     ingest.Sanitized
	Keys     map[string]string
	Digest   [32]byte
	TwoForms []TwoForms

	text Materialized // with the made-up text: never given out
	by   *Preview
}

// Config is the composition as Talos loads it, with the made-up text in the place of each secret, where the
// references of Text would not load. No text that it holds is given out where Hides says so.
func (c Composed) Config() (config.Provider, error) { return configloader.NewFromBytes(c.text.bytes()) }

// Preview is what made this composition: a second one that it composes holds the same made-up text for the
// same secret, so the two can be compared.
func (c Composed) Preview() *Preview { return c.by }

// Hides reports whether s holds a made-up text.
func (c Composed) Hides(s string) bool { return c.by.holds(s) }

// Hostname is what the compiler decides about the name of a machine that gets this (§6 step 5a). Each
// secret in it is text, so no secret boolean has a second value to try.
func (c Composed) Hostname(machine string) (Hostname, error) {
	return decideHostname(machine, c.text, c.text, nil)
}

// Compose composes the parts in their order, the first being the base. It names what stands in two
// forms, and does not refuse it as a publication does.
func (p *Preview) Compose(parts []Part) (out Composed, err error) {
	// The machinery panics on a configuration it cannot copy (ginsys/bronzeward#1706).
	defer func() {
		if recover() != nil {
			err = &Error{Rule: RuleRejected}
		}
	}()
	if p.by == nil {
		p.by, p.secrets = map[previewed]string{}, map[string]stoodFor{}
	}
	real := make([]ingest.Resolved, len(parts))
	for i, part := range parts {
		for _, r := range part.Text.Declarations().References {
			if r.Kind != provider.KindString && r.Kind != provider.KindCAKey {
				return out, ErrNotText
			}
		}
		if real[i], err = ingest.StandIns(part.Text, func(name string, r ingest.Reference) string {
			return p.of(previewed{part.Keys[name], r.Encoding}, name, r)
		}); err != nil {
			return out, err
		}
	}
	m, err := Compose(real[0], real[1:])
	if err != nil {
		return out, err
	}
	if out.Text, out.Keys, err = p.putBack(m.bytes(), parts, real); err != nil {
		return out, err
	}
	if out.TwoForms, err = twoForms(real, m.bytes()); err != nil {
		return out, err
	}
	// The one way out: no made-up text leaves here, not as a part of a value and not in a name.
	if p.holds(string(out.Text.Documents()) + fmt.Sprint(out.TwoForms)) {
		return Composed{}, errTakenApart
	}
	out.text, out.by = m, p
	out.Digest, err = m.Digest()
	return out, err
}

// putBack is the composition b with its references in the place of the made-up text, those inside the
// embedded documents that the parts identify included. Such a document is found by its text, so one whose
// text also stands somewhere as ordinary text, or in another format, is left as text.
func (p *Preview) putBack(b []byte, parts []Part, real []ingest.Resolved) (ingest.Sanitized, map[string]string, error) {
	none := func(err error) (ingest.Sanitized, map[string]string, error) { return ingest.Sanitized{}, nil, err }
	formats := map[string]string{} // by the embedded document's text
	if slices.ContainsFunc(parts, func(part Part) bool { return len(part.Text.Declarations().Embedded) > 0 }) {
		for i, part := range parts {
			at := map[string]string{}
			for _, e := range part.Text.Declarations().Embedded {
				at[e.Path] = e.Format
			}
			text, err := real[i].Input().Bytes()
			if err != nil {
				return none(err)
			}
			known := map[*yaml.Node]bool{} // an alias of an embedded document is that document
			if err := ingest.WalkLeaves(text, nil, func(p ingest.Path, n *yaml.Node) error {
				if known[n] {
					return nil
				}
				known[n] = at[p.String()] != ""
				if was, ok := formats[n.Value]; ok && was != at[p.String()] {
					formats[n.Value] = ""
				} else {
					formats[n.Value] = at[p.String()]
				}
				return nil
			}); err != nil {
				return none(err)
			}
		}
	}
	decl, keys := ingest.Declarations{References: map[string]ingest.Reference{}}, map[string]string{}
	embedded := map[string]string{} // by path, all written as YAML: JSON has no reference
	if len(formats) > 0 {
		if err := ingest.WalkLeaves(b, nil, func(at ingest.Path, n *yaml.Node) error {
			if f := formats[n.Value]; f != "" {
				if p.holds(n.Value) { // any other one stays as it is written
					embedded[at.String()] = "yaml"
				}
				decl.Embedded = append(decl.Embedded, ingest.Embedded{Path: at.String(), Format: f})
			}
			return nil
		}); err != nil {
			return none(err)
		}
	}
	out, err := ingest.RewriteLeaves(b, embedded, func(_ ingest.Path, n *yaml.Node) error {
		if s, ok := p.secrets[n.Value]; ok {
			name := s.name
			for i := 2; ; i++ {
				if key, taken := keys[name]; !taken || key == s.key && decl.References[name] == s.ref {
					break
				}
				name = fmt.Sprintf("%s-%d", s.name, i)
			}
			*n = yaml.Node{Kind: yaml.ScalarNode, Tag: "!bwref", Value: name}
			decl.References[name], keys[name] = s.ref, s.key
		}
		return nil
	}, nil)
	if err != nil {
		return none(err)
	}
	text, err := ingest.Rebuilt(string(out), decl)
	return text, keys, err
}

// twoForms is the clashes of composed with every text that gives a form, the one that gives both on both
// sides.
func twoForms(real []ingest.Resolved, composed []byte) ([]TwoForms, error) {
	found, err := clashes(real, composed)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	in, err := formsOf(composed)
	if err != nil {
		return nil, err
	}
	out := make([]TwoForms, len(found))
	for i, r := range real {
		text, err := r.Input().Bytes()
		if err != nil {
			return nil, err
		}
		gives, err := formsOf(text)
		if err != nil {
			return nil, err
		}
		for j, c := range found {
			out[j].Old, out[j].Kind = c.at.String(), pairs[c.pair].doc
			for id, f := range gives {
				if id.pair != c.pair || in[id].at.String() != out[j].Old {
					continue
				}
				if f.old {
					out[j].OldIn = append(out[j].OldIn, i)
				}
				if f.doc {
					out[j].NewerIn = append(out[j].NewerIn, i)
				}
			}
		}
	}
	return out, nil
}

// holds reports whether made-up text stands in s.
func (p *Preview) holds(s string) bool {
	for made := range p.secrets {
		if strings.Contains(s, made) {
			return true
		}
	}
	return false
}

func (p *Preview) of(id previewed, name string, r ingest.Reference) string {
	v, ok := p.by[id]
	if !ok {
		b := make([]byte, 16)     // a byte field loads it, and no text written before can hold it
		_, _ = rand.Read(b)       // it never fails (crypto/rand)
		v = hex.EncodeToString(b) // no letter of it changes in an address, so a part of a value shows it
		p.by[id], p.secrets[v] = v, stoodFor{name, id.key, r}
	}
	return v
}
