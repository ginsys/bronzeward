package ingest

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// Talos libraries do not agree on the value of a mapping that has a merge key and a key that is not a
// plain string: at the top of a free map an integer 1 and a merged "1" are one key, and which value wins
// changed with v1.15. The save refuses each such mapping, whatever its keys are (compilation.md §2.3).
func TestSaveRefusesANonStringKeyBesideAMerge(t *testing.T) {
	// The kubelet's extra configuration is a free map, where the library takes a merge key.
	const free = "machine:\n  kubelet:\n    extraConfig:\n"
	beside := func(key string) string {
		return free + "      " + key + ": qzxvalue\n      <<: {\"7316\": qzxmerged}\n"
	}
	const sysctls = "machine:\n  type: worker\n---\napiVersion: v1alpha1\nkind: SysctlConfig\nparams:\n"
	for _, tc := range []struct {
		name, text string
		rule       Rule // "" where the text is saved
		at         string
	}{
		// The key beside the merge.
		{"integer", beside("7316"), "merge-key", "doc[0]"},
		{"octal", beside("0o17"), "merge-key", "doc[0]"},
		{"hex", beside("0x1F"), "merge-key", "doc[0]"},
		{"underscore", beside("7_316"), "merge-key", "doc[0]"},
		{"boolean", beside("true"), "merge-key", "doc[0]"},
		{"null", beside("~"), "merge-key", "doc[0]"},
		{"float", beside("7.316"), "merge-key", "doc[0]"},
		{"infinity", beside(".inf"), "merge-key", "doc[0]"},
		{"date", beside("2001-12-14"), "merge-key", "doc[0]"},
		{"an alias to an integer", "machine:\n  env: {n: &n 7316}\n  kubelet:\n    extraConfig:\n      *n : a\n      <<: {c: d}\n", "merge-key", "doc[0]"},
		{"a reference", beside("!bwref s-x"), "merge-key", "doc[0]"},
		{"yes, a string to the library", beside("yes"), "", ""},
		{"a string tag", beside("!!str 7316"), "", ""},
		{"double quotes", beside("\"17\""), "", ""},
		{"single quotes", beside("'17'"), "", ""},
		{"a word", beside("a"), "", ""},
		// Refused by an earlier or a later rule, as without a merge key.
		{"empty key", beside(""), RuleParse, "line 3"},
		{"binary", beside("!!binary YQ=="), RuleParse, "line 4"},
		{"a mapping", free + "      ? {x: y}\n      : a\n      <<: {c: d}\n", RuleParse, "line 4"},
		{"an alias to a string", "machine:\n  env: {n: &n x}\n  kubelet:\n    extraConfig:\n      *n : a\n      <<: {c: d}\n", RuleSchemaUnloadable, "doc[0]"},

		// The merge.
		{"the key in the merged mapping", free + "      \"7316\": a\n      <<: {7316: b}\n", "merge-key", "doc[0]"},
		{"in a merged alias", "machine:\n  nodeLabels: &x {7316: b}\n  kubelet:\n    extraConfig:\n      a: b\n      <<: *x\n", "merge-key", "doc[0]"},
		{"in a merged list", free + "      a: b\n      <<: [{c: d}, {true: e}]\n", "merge-key", "doc[0]"},
		{"in an alias of a merged list", "machine:\n  nodeLabels: &x {7316: b}\n  kubelet:\n    extraConfig:\n      a: b\n      <<: [{c: d}, *x ]\n", "merge-key", "doc[0]"},
		{"merged twice over", free + "      a: b\n      <<: {<<: {7316: e}}\n", "merge-key", "doc[0]"},
		{"a merge written out", free + "      7316: a\n      !!merge <<: {c: d}\n", "merge-key", "doc[0]"},
		{"a merge tag on another key", free + "      7316: a\n      !!merge x: {c: d}\n", "merge-key", "doc[0]"},
		{"an alias to a merge sign, which merges nothing", free + "      a: {&m <<: {c: d}}\n      *m : {x: y}\n      7316: e\n", RuleSchemaUnloadable, "doc[0]"},
		{"a quoted merge sign", free + "      7316: a\n      \"<<\": b\n", "", ""},

		// The place. The library panics on such a map below the top of a free one, so the refusal comes
		// before it loads the document.
		{"below the top", free + "      a:\n        7316: b\n        <<: {c: d}\n", "merge-key", "doc[0]"},
		{"in a list", free + "      a:\n        - 7316: b\n          <<: {c: d}\n", "merge-key", "doc[0]"},
		{"in a typed map", "machine:\n  nodeLabels:\n    7316: b\n    <<: {c: d}\n", "merge-key", "doc[0]"},
		{"in a later document", sysctls + "  7316: a\n  <<: {c: d}\n", "merge-key", "doc[1]"},
		{"the integer in another map", free + "      7316: a\n      b:\n        <<: {c: d}\n", "", ""},
		{"an integer and no merge", free + "      7316: a\n", "", ""},
		{"strings only", free + "      a: explicit\n      <<: {a: inherited, \"7316\": b}\n", "", ""},
		{"strings only, below the top", free + "      x:\n        a: explicit\n        <<: {a: inherited, \"7316\": b}\n", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) { wantSave(t, tc.text, tc.rule, tc.at) })
	}
}

// wantSave holds Extract to saving text (rule ""), or to refusing it by rule at the one path at.
func wantSave(t *testing.T, text string, rule Rule, at string) {
	t.Helper()
	c, err := Extract(request(t, text))
	if rule == "" {
		if err != nil {
			t.Fatalf("%v, want it saved", err)
		}
		return
	}
	var r *Refusal
	if !errors.As(err, &r) || r.Rule != rule || !slices.Equal(r.Paths, []string{at}) || c != nil {
		t.Fatalf("%v (candidate %v), want a %s refusal of %s", err, c != nil, rule, at)
	}
	if s := err.Error(); strings.Contains(s, "7316") || strings.Contains(s, "qzx") {
		t.Errorf("the refusal quotes the input: %s", s)
	}
}

// No supported contract knows the kind, whose file names can be secret, and the library drops a document
// that holds only a kind and a name without a word. The save refuses every document of it.
func TestSaveRefusesTheInlineDataVolumeKind(t *testing.T) {
	const first = "machine:\n  env:\n    EXAMPLE: ok\n---\n"
	for name, doc := range map[string]string{
		"kind and name":            "kind: InlineDataVolumeConfig\nname: app\n",
		"kind alone":               "kind: InlineDataVolumeConfig\n",
		"version, kind and name":   "version: v1alpha1\nkind: InlineDataVolumeConfig\nname: app\n",
		"a binary kind":            "kind: !!binary SW5saW5lRGF0YVZvbHVtZUNvbmZpZw==\nname: app\n",
		"a quoted kind":            "kind: \"InlineDataVolumeConfig\"\nname: app\n",
		"with an apiVersion":       "apiVersion: v1alpha1\nkind: InlineDataVolumeConfig\nname: app\n",
		"with files":               "apiVersion: v1alpha1\nkind: InlineDataVolumeConfig\nname: app\nfiles:\n  qzxfile.pem:\n    contents: qzxvalue\n",
		"an alias as the kind":     "name: &k InlineDataVolumeConfig\nkind: *k\n",
		"a kind key tagged !!int":  "!!int kind: InlineDataVolumeConfig\nname: app\n",
		"a kind tagged !!int":      "kind: !!int InlineDataVolumeConfig\nname: app\n",
		"a kind tagged !!null":     "kind: !!null InlineDataVolumeConfig\nname: app\n",
		"a kind through a merge":   "<<: {kind: InlineDataVolumeConfig}\nname: app\n",
		"a delete of the document": "apiVersion: v1alpha1\nkind: InlineDataVolumeConfig\n$patch: delete\n",
	} {
		t.Run(name, func(t *testing.T) {
			wantSave(t, first+doc, RuleSchemaUnloadable, "doc[1]")
			var r *Refusal // the library refuses some of these too, and says nothing
			if _, err := Extract(request(t, first+doc)); !errors.As(err, &r) || r.Detail != volumeKindDetail {
				t.Errorf("%v does not say that no Talos version knows the kind", err)
			}
			wantSave(t, doc, RuleSchemaUnloadable, "doc[0]")
		})
	}
	wantSave(t, "machine:\n  env:\n    kind: InlineDataVolumeConfig\n", "", "") // no document's kind
}
