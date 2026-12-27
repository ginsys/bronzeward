package compile

import (
	"errors"
	"strings"
	"testing"
)

// No save stores a key the library cannot copy. Composing a text that holds one is refused all the
// same, never a panic, and quotes nothing of the text (ginsys/bronzeward#1706, compilation.md §2.3).
func TestCompileRefusesAKeyTheLibraryCannotCopy(t *testing.T) {
	old := func(rev, text string) Source {
		return Source{Revision: rev, Digest: "old", Name: "old", Text: sanitized(t, text, nil)}
	}
	refusedFor := func(t *testing.T, err error) {
		t.Helper()
		if s := err.Error(); strings.Contains(s, "7316") || strings.Contains(s, "qzx") {
			t.Errorf("the refusal quotes the input: %s", s)
		}
	}
	t.Run("in a fragment", func(t *testing.T) {
		in := layers(t)
		in.Fragments = []Source{old("rev-old", podWith("  annotations:\n    7316: qzxvalue\n"))}
		_, err := Compile(in)
		var r *Error
		if !errors.As(err, &r) || r.Rule != RuleRejected || !strings.Contains(r.Message, "write it in quotes") {
			t.Fatalf("%v, want a rejected refusal that says to quote the key", err)
		}
		refusedFor(t, err)
	})
	t.Run("in the base", func(t *testing.T) {
		in := layers(t)
		in.Base = old("rev-base", "version: v1alpha1\nmachine:\n  type: worker\n  kubelet:\n    extraConfig:\n      x:\n        7316: qzxvalue\n")
		in.Fragments = nil
		// Nothing copies a base composed alone; the pass that restores its secrets then fails to load it.
		_, err := Compile(in)
		var r *Error
		if !errors.As(err, &r) || r.Rule != RuleFidelity {
			t.Fatalf("%v, want a fidelity refusal", err)
		}
		refusedFor(t, err)
	})
}
