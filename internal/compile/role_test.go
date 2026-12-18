package compile

import (
	"errors"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// persistence-api.md §10.3.3: a release records the compiled artifact's machine.type as a literal. A
// secret reference cannot hold it: even one whose value is the type the base already names is refused
// by the validation pass, which keeps a stand-in there. A compiler change that admits such a
// reference has to decide what a release records for it.
func TestMachineRoleReferenceRefused(t *testing.T) {
	text := string(generatedBase(t))
	base := source(t, text, ingest.Declarations{}, nil)
	held := strings.Replace(text, "type: controlplane", "type: !bwref app/type", 1)
	if held == text {
		t.Fatal("the generated base names no controlplane type")
	}
	vals := map[string]provider.Value{"app/type": value(t, provider.KindString, "controlplane")}
	for _, mode := range []Mode{ModeMetal, ModeCloud} {
		// Control: the same type written as a literal compiles and is read.
		c := compiled(t, Input{Base: base, Fragments: []Source{frag(t, "machine:\n  type: controlplane\n")}, Mode: mode, Contract: testContract})
		if got := c.MachineRole(); got != "controlplane" {
			t.Errorf("%s: literal type: role %q, want controlplane", mode, got)
		}
		for _, tc := range []struct {
			name string
			in   Input
		}{
			{"in the import base", Input{Base: source(t, held, strRef("app/type"), vals)}},
			{"in a fragment", Input{Base: base, Fragments: []Source{
				source(t, "machine:\n  type: !bwref app/type\n", strRef("app/type"), vals)}}},
			{"in a mapping reference", Input{Base: base, Fragments: []Source{mappingType(t)}}},
		} {
			tc.in.Mode, tc.in.Contract = mode, testContract
			_, err := Compile(tc.in)
			var e *Error
			if !errors.As(err, &e) || e.Rule != RuleFidelity {
				t.Errorf("%s, %s: %v, want a fidelity refusal", mode, tc.name, err)
			}
		}
	}
}

// mappingType is a fragment whose whole machine section is a mapping reference naming the control
// plane type.
func mappingType(t *testing.T) Source {
	t.Helper()
	return source(t, "machine: !bwref app/machine\n",
		refs(map[string]ingest.Reference{"app/machine": ref(provider.KindMapping)}),
		map[string]provider.Value{"app/machine": value(t, provider.KindMapping, map[string]any{"type": "controlplane"})})
}
