package ingest

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
)

// The library panics where it copies a free map that holds, below its top, a key that is not a plain
// string (ginsys/bronzeward#1706). The save refuses such a document, naming the lines of the keys and
// never a key (compilation.md §2.3).
func TestSaveRefusesAKeyTheLibraryCannotCopy(t *testing.T) {
	const free = "machine:\n  kubelet:\n    extraConfig:\n"
	nested := func(key string) string { return free + "      x:\n        " + key + ": qzxvalue\n" }
	const later = "machine:\n  env: {EXAMPLE: ok}\n---\napiVersion: v1alpha1\nkind: KubeStaticPodConfig\nname: example\n" +
		"pod:\n  apiVersion: v1\n  kind: Pod\n  metadata:\n    annotations:\n      7316: qzxvalue\n"
	for _, tc := range []struct{ name, text, at, lines string }{
		{"a pod label", "version: v1alpha1\nmachine:\n  type: worker\n  pods:\n    - apiVersion: v1\n      kind: Pod\n" +
			"      metadata:\n        labels:\n          1: qzxvalue\n", "doc[0]", "line 9"},
		{"in a merged value", free + "      a: b\n      <<: {x: {7316: c}}\n", "doc[0]", "line 5"},
		{"integer", nested("7316"), "doc[0]", "line 5"},
		{"boolean", nested("true"), "doc[0]", "line 5"},
		{"null", nested("~"), "doc[0]", "line 5"},
		{"float", nested("7.316"), "doc[0]", "line 5"},
		{"date", nested("2001-12-14"), "doc[0]", "line 5"},
		{"in a list", free + "      x:\n        - 7316: qzxvalue\n", "doc[0]", "line 5"},
		{"in a later document", later, "doc[1]", "line 12"},
		{"two on one line", free + "      x: {1: a, 2: b}\n", "doc[0]", "line 4"},
		{"more than five", free + "      x:\n        1: a\n        2: a\n        3: a\n        4: a\n        5: a\n        6: a\n",
			"doc[0]", "line 5, line 6, line 7, line 8, line 9 and more"},
		// A quoted key leaves the list, so the sixth is named once the five are quoted.
		{"the sixth, once five are quoted", free + "      x:\n        \"1\": a\n        \"2\": a\n        \"3\": a\n        \"4\": a\n        \"5\": a\n        6: a\n",
			"doc[0]", "line 10"},
		// A typed map takes such a key, and it is named too: quoting it changes nothing.
		{"beside a typed map", "machine:\n  sysctls:\n    7316: a\n  kubelet:\n    extraConfig:\n      x:\n        7316: b\n",
			"doc[0]", "line 3, line 7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Extract(request(t, tc.text))
			var r *Refusal
			if !errors.As(err, &r) || r.Rule != "non-string-key" || !slices.Equal(r.Paths, []string{tc.at}) || c != nil {
				t.Fatalf("%v, want a non-string-key refusal of %s", err, tc.at)
			}
			if want := tc.lines + ": write the key in quotes"; r.Detail != want {
				t.Errorf("detail %q, want %q", r.Detail, want)
			}
			if s := err.Error() + r.Detail; strings.Contains(s, "7316") || strings.Contains(s, "qzx") {
				t.Errorf("the refusal quotes the input: %s", s)
			}
		})
	}
}

// The library panics on an unquoted date or time value in a free map too: the refusal names the lines,
// never a value.
func TestSaveRefusesADateTheLibraryCannotCopy(t *testing.T) {
	const free = "machine:\n  kubelet:\n    extraConfig:\n"
	for _, tc := range []struct {
		name, text string
		rule       Rule
		detail     string
	}{
		{"at the top of a map", free + "      when: 7316-12-14\n", RuleSchemaUnloadable, "line 4: write the value in quotes"},
		{"a time in a list", free + "      x:\n        - 7316-12-14T10:00:00Z\n", RuleSchemaUnloadable, "line 5: write the value in quotes"},
		{"more than five", free + "      x: [7316-01-01, 7316-01-02]\n      a: 7316-01-03\n      b: 7316-01-04\n      c: 7316-01-05\n" +
			"      d: 7316-01-06\n      e: 7316-01-07\n", RuleSchemaUnloadable,
			"line 4, line 5, line 6, line 7, line 8 and more: write the value in quotes"},
		{"beside a key", free + "      x:\n        1: a\n      when: 7316-12-14\n", "non-string-key",
			"line 5: write the key in quotes; line 6: write the value in quotes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Extract(request(t, tc.text))
			var r *Refusal
			if !errors.As(err, &r) || r.Rule != tc.rule || !slices.Equal(r.Paths, []string{"doc[0]"}) || c != nil {
				t.Fatalf("%v, want a %s refusal of doc[0]", err, tc.rule)
			}
			if r.Detail != tc.detail {
				t.Errorf("detail %q, want %q", r.Detail, tc.detail)
			}
			if s := err.Error() + r.Detail; strings.Contains(s, "7316") {
				t.Errorf("the refusal quotes the input: %s", s)
			}
		})
	}
}

// What the library copies is saved as before: a quoted key, and a key that is not a plain string at the
// top of a free map or in a typed map.
func TestSaveKeepsTheKeysTheLibraryCopies(t *testing.T) {
	const free = "machine:\n  kubelet:\n    extraConfig:\n"
	for name, text := range map[string]string{
		"quoted below the top":    free + "      x:\n        \"7316\": a\n",
		"at the top of a map":     free + "      7316: a\n",
		"a boolean at the top":    free + "      true: a\n",
		"in a typed map":          "machine:\n  sysctls:\n    7316: a\n",
		"a label of the machine":  "machine:\n  nodeLabels:\n    7316: a\n",
		"a variable of a machine": "machine:\n  env:\n    7316: a\n",
		"a quoted date":           free + "      when: \"7316-12-14\"\n",
		"a date in a typed map":   "machine:\n  env:\n    WHEN: 7316-12-14\n",
	} {
		t.Run(name, func(t *testing.T) { wantSave(t, text, "", "") })
	}
	load := func(text string) []byte {
		p, err := configloader.NewFromBytes([]byte("version: v1alpha1\n" + text))
		if err != nil {
			t.Fatal(err)
		}
		b, err := p.EncodeBytes()
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	if !bytes.Equal(load("machine:\n  sysctls:\n    7316: a\n"), load("machine:\n  sysctls:\n    \"7316\": a\n")) {
		t.Error("quoting a key of a typed map changes the configuration")
	}
}

// A panic of the library for any other cause refuses the document; its value, which can quote the
// input, is dropped.
func TestALibraryPanicRefusesTheDocument(t *testing.T) {
	machineryLoaded = func() { panic("qzxmarker") }
	t.Cleanup(func() { machineryLoaded = nil })
	c, err := Extract(request(t, "machine:\n  token: qzxvalue\n"))
	var r *Refusal
	if !errors.As(err, &r) || r.Rule != RuleSchemaUnloadable || !slices.Equal(r.Paths, []string{"doc[0]"}) || c != nil {
		t.Fatalf("%v, want a schema-unloadable refusal of doc[0]", err)
	}
	if r.Detail != "the Talos library failed on this document" {
		t.Errorf("detail %q", r.Detail)
	}
	if s := err.Error() + r.Detail; strings.Contains(s, "qzx") {
		t.Errorf("the refusal quotes the panic or the input: %s", s)
	}
}
