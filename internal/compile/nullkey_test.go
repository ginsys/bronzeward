package compile

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// A text saved before the save refused a null key is refused when it is composed, so that no release is made
// without the entry (compilation.md §6 step 5).
func TestCompileRefusesANullKey(t *testing.T) {
	old := func(text string) Source {
		return Source{Revision: "rev-old", Digest: "old", Name: "old", Text: sanitized(t, text, nil)}
	}
	const kept = "machine:\n  env: {EXAMPLE: ok}\n"
	for _, tc := range []struct {
		name, base, fragment, input, doc, line string
	}{
		{"in a fragment", "", "machine:\n  sysctls:\n    ~: qzx0val\n", "fragment[0]", "doc[0]", "line 3"},
		{"in the base", "machine:\n  sysctls:\n    null: qzx0val\n", kept, "base", "doc[0]", "line 3"},
		{"in a later document", "", kept + "---\napiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels:\n  ~: qzx0val\n", "fragment[0]", "doc[1]", "line 7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := layers(t)
			if tc.base != "" {
				in.Base = old(tc.base)
				in.Base.Revision = "rev-base"
			}
			in.Fragments = []Source{old(tc.fragment)}
			_, err := Compile(in)
			var r *Error
			if !errors.As(err, &r) || r.Rule != RuleNonStringKey || r.Input != tc.input || !slices.Equal(r.Paths, []string{tc.doc}) {
				t.Fatalf("%v, want a non-string-key refusal of %s at %s", err, tc.input, tc.doc)
			}
			if !strings.Contains(r.Message, tc.line+": write the key in quotes") {
				t.Errorf("message %q", r.Message)
			}
			if strings.Contains(err.Error(), "qzx0") {
				t.Errorf("the refusal quotes the input: %s", err)
			}
		})
	}
}

// The line is that of the stored text, which a person reads, not of the text with its values in place.
func TestANullKeyIsAtItsStoredLine(t *testing.T) {
	const name = "app/multi"
	text := "machine:\n  env:\n    A: !bwref " + name + "\n  sysctls:\n    ~: qzx0val\n"
	in := layers(t)
	in.Fragments = []Source{{
		Revision: "rev-old", Digest: "old", Name: "old",
		Text:   sanitized(t, text, map[string]ingest.Reference{name: {Kind: provider.KindString, Version: 1}}),
		Values: map[string]provider.Value{name: value(t, provider.KindString, "qzx0a\nqzx0b\nqzx0c")},
	}}
	_, err := Compile(in)
	var r *Error
	if !errors.As(err, &r) || r.Rule != RuleNonStringKey {
		t.Fatalf("%v, want a non-string-key refusal", err)
	}
	if !strings.Contains(r.Message, "line 5: write the key in quotes") {
		t.Errorf("message %q", r.Message)
	}
}

// A delete directive under a null key is refused too. The advice is to write the key in quotes: written so,
// the patch is accepted and deletes the entry the unquoted one did.
func TestADeleteDirectiveUnderANullKey(t *testing.T) {
	const at = "machine:\n  sysctls:\n    "
	const first = at + "\"~\": qzx0val\n    a.b: kept\n"
	in := layers(t, first)
	in.Fragments = append(in.Fragments, Source{Revision: "rev-old", Digest: "old", Name: "old", Text: sanitized(t, at+"~: {$patch: delete}\n", nil)})
	_, err := Compile(in)
	var r *Error
	if !errors.As(err, &r) || r.Rule != RuleNonStringKey || r.Input != "fragment[1]" {
		t.Fatalf("unquoted: %v, want a non-string-key refusal of fragment[1]", err)
	}
	c, err := Compile(layers(t, first, at+"\"~\": {$patch: delete}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if out := string(c.Materialized().bytes()); strings.Contains(out, "qzx0val") || !strings.Contains(out, "a.b: kept") {
		t.Error("the directive did not delete its key alone")
	}
}

// A key written as nothing (a bare `?`) is null too, but it is stored as an empty string and its entry
// reaches the result, so it is accepted: as saved, and in a text that still holds the `?`.
func TestAKeyOfNothingReachesTheResult(t *testing.T) {
	const text = "machine:\n  sysctls:\n    ?\n    : qzx0val\n"
	asWritten := layers(t)
	asWritten.Fragments = []Source{{Revision: "rev-old", Digest: "old", Name: "old", Text: sanitized(t, text, nil)}}
	for name, in := range map[string]Input{"saved": layers(t, text), "as written": asWritten} {
		c, err := Compile(in)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if out := string(c.Materialized().bytes()); !strings.Contains(out, "\"\": qzx0val") {
			t.Errorf("%s: the entry is not in the result", name)
		}
	}
}
