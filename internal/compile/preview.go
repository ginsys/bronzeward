package compile

import (
	"crypto/rand"
	"encoding/base64"
	"errors"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// ErrNotText is a reference whose secret is neither plain text nor the Talos CA key: what it does to a
// composition is not known without its value.
var ErrNotText = errors.New("compile: a reference whose secret is no text")

// Preview composes stored texts without a key: made-up text stands for each secret, the same for one
// secret in every composition of one Preview, so two of its results are equal where the texts are.
type Preview struct{ by map[previewed]string }

type previewed struct{ key, encoding string }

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

// Composed is a composition and its digest. The text holds made-up values and no secret.
type Composed struct {
	Text     ingest.Sanitized
	Digest   [32]byte
	TwoForms []TwoForms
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
		p.by = map[previewed]string{}
	}
	real := make([]ingest.Resolved, len(parts))
	for i, part := range parts {
		for _, r := range part.Text.Declarations().References {
			if r.Kind != provider.KindString && r.Kind != provider.KindCAKey {
				return out, ErrNotText
			}
		}
		if real[i], err = ingest.StandIns(part.Text, func(name string, r ingest.Reference) string {
			return p.of(previewed{part.Keys[name], r.Encoding})
		}); err != nil {
			return out, err
		}
	}
	m, err := Compose(real[0], real[1:])
	if err != nil {
		return out, err
	}
	if out.Text, err = ingest.Stored(string(m.bytes()), ingest.Declarations{}); err != nil {
		return out, err
	}
	found, err := clashes(real, m.bytes())
	if err != nil {
		return out, err
	}
	for _, c := range found {
		out.TwoForms = append(out.TwoForms, TwoForms{Old: c.at.String(), Kind: pairs[c.pair].doc, OldIn: c.old, NewerIn: c.doc})
	}
	out.Digest, err = m.Digest()
	return out, err
}

func (p *Preview) of(id previewed) string {
	v, ok := p.by[id]
	if !ok {
		b := make([]byte, 16) // a byte field loads it, and no text written before can hold it
		_, _ = rand.Read(b)   // it never fails (crypto/rand)
		v = base64.StdEncoding.EncodeToString(b)
		p.by[id] = v
	}
	return v
}
