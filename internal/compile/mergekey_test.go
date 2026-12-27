package compile

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// Two libraries give two values for {1: explicit, <<: {"1": inherited}}, so the comparison, which composes
// both sides with one of them, cannot say what a node of the other holds (ginsys/bronzeward#1212).
func TestComparisonCannotDecideANonStringKeyBesideAMerge(t *testing.T) {
	const base = "version: v1alpha1\nmachine:\n  type: worker\n"
	const extra = "  kubelet:\n    extraConfig:\n"
	const mixed = extra + "      1: explicit\n      <<: {\"1\": inherited}\n"
	inFragment, inBase := plain(t, base, "machine:\n"+mixed), plain(t, base+mixed)
	explicit := plain(t, base, "machine:\n"+extra+"      \"1\": explicit\n")
	inherited := plain(t, base, "machine:\n"+extra+"      \"1\": inherited\n")
	for name, sides := range map[string][2]EquivalenceSide{
		"against the explicit value":  {inFragment, explicit},
		"against the inherited value": {inFragment, inherited},
		"as the later side":           {inherited, inFragment},
		"against itself":              {inFragment, inFragment},
		"in the base":                 {inBase, inBase},
	} {
		t.Run(name, func(t *testing.T) {
			want(t, Equivalent(sides[0], sides[1]), "cannot-decide", "not-composed")
		})
	}
	merged := plain(t, base, "machine:\n"+extra+"      a: explicit\n      <<: {a: inherited, \"1\": b}\n")
	written := plain(t, base, "machine:\n"+extra+"      a: explicit\n      \"1\": b\n")
	want(t, Equivalent(merged, written), "same", "") // string keys only compare as before
}

// podWith is a document whose pod holds the lines of rest at its top, a free map.
func podWith(rest string) string {
	return "apiVersion: v1alpha1\nkind: KubeStaticPodConfig\nname: example\npod:\n  apiVersion: v1\n  kind: Pod\n  metadata: {name: example}\n" + rest
}

// A text saved before the save refused such a mapping is refused when it is composed, before the library
// loads it, naming the input and its document and nothing the text holds (compilation.md §6 step 5).
func TestCompileRefusesANonStringKeyBesideAMerge(t *testing.T) {
	old := func(text string) Source {
		return Source{Revision: "rev-old", Digest: "old", Name: "old", Text: sanitized(t, text, nil)}
	}
	const mixed = "  7316: qzxexplicit\n  <<: {\"7316\": qzxinherited}\n"
	const below = "  metadata:\n    annotations:\n      7316: qzxexplicit\n      <<: {\"7316\": qzxinherited}\n" // the library panics on it
	const first = "machine:\n  env: {EXAMPLE: ok}\n---\n"
	for _, tc := range []struct {
		name, base, fragment, input, doc string
	}{
		{"at the top of the pod", "", podWith(mixed), "fragment[0]", "doc[0]"},
		{"in a later document", "", first + podWith(mixed), "fragment[0]", "doc[1]"},
		{"below the top", "", first + strings.Replace(podWith(below), "  metadata: {name: example}\n", "", 1), "fragment[0]", "doc[1]"},
		{"in the base", "machine:\n  kubelet:\n    extraConfig:\n" + strings.ReplaceAll(mixed, "  ", "      "), "machine:\n  env: {EXAMPLE: ok}\n", "base", "doc[0]"},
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
			if !errors.As(err, &r) || r.Rule != "merge-key" || r.Input != tc.input || !slices.Equal(r.Paths, []string{tc.doc}) {
				t.Fatalf("%v, want a merge-key refusal of %s at %s", err, tc.input, tc.doc)
			}
			if !strings.Contains(r.Message, "write the key in quotes, or write the merged keys out") {
				t.Errorf("the message does not tell the way out: %q", r.Message)
			}
			if s := err.Error(); strings.Contains(s, "7316") || strings.Contains(s, "qzx") {
				t.Errorf("the refusal quotes the input: %s", s)
			}
		})
	}
	in := layers(t)
	in.Fragments = []Source{old(podWith("  a: explicit\n  <<: {a: inherited, \"7316\": b}\n"))}
	if _, err := Compile(in); err != nil {
		t.Errorf("a merge of string keys: %v", err)
	}
}

// The library drops a document that holds only a kind and a name. A text saved before the save refused it is
// refused when it is composed, so that no release is made without it (compilation.md §6 step 5).
func TestCompileRefusesADocumentTheLibraryDrops(t *testing.T) {
	const first = "machine:\n  env: {EXAMPLE: ok}\n---\n"
	for name, doc := range map[string]string{
		"an unknown kind, named": "kind: NoSuchConfig\nname: qzx0\n",
		"the volume kind":        "kind: InlineDataVolumeConfig\nname: qzx0\n",
	} {
		t.Run(name, func(t *testing.T) {
			in := layers(t)
			in.Fragments = []Source{{Revision: "rev-old", Digest: "old", Name: "old", Text: sanitized(t, first+doc, nil)}}
			_, err := Compile(in)
			var r *Error
			if !errors.As(err, &r) || r.Rule != RuleSchemaUnloadable || r.Input != "fragment[0]" || !slices.Equal(r.Paths, []string{"doc[1]"}) {
				t.Fatalf("%v, want a schema-unloadable refusal of fragment[0] at doc[1]", err)
			}
			if r.Message != ingest.NoAPIVersionMessage {
				t.Errorf("message %q", r.Message)
			}
			if strings.Contains(err.Error(), "qzx0") {
				t.Errorf("the refusal quotes the input: %s", err)
			}
		})
	}
}
