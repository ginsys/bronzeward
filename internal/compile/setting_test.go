package compile

import (
	"strings"
	"testing"
)

// persistence-api.md §3.7 "not-decodable": the reason says what kind of fault it is and holds
// nothing of the text, also where the text imitates the reader's message.
func TestSetting(t *testing.T) {
	const value = "BWSYNTH-value"
	main := func(body string) string { return "version: v1alpha1\nmachine:\n  " + body + "\n" }
	for name, tc := range map[string]struct{ text, want string }{
		"a string":         {main("env:\n    A: " + value), ""},
		"a boolean":        {main("time:\n    disabled: true"), ""},
		"a named document": {"apiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels:\n  zone: a\n", ""},
		"an unknown field": {main(value + ": x"), "knows no setting at this path"},
		"an unknown kind":  {"apiVersion: v1alpha1\nkind: " + value + "\n", "knows no document of this kind"},
		"a wrong type":     {main("time:\n    disabled: " + value), "a value of type bool"},
		"a mapping":        {main("env: " + value), "a value of type map[string]string"},
		"an imitation":     {main(`time:` + "\n" + `    disabled: "x into ` + value + `"`), "a value of type bool"},
		"no document":      {"# nothing\n", "cannot read this value"},
		"not YAML":         {"a: [", "cannot read this value"},
	} {
		got, err := Setting("v1.14", []byte(tc.text))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) || strings.Contains(got, value) {
			t.Errorf("%s: %q; want %q", name, got, tc.want)
		}
	}
	if _, err := Setting("v0.1", []byte(main("env: {}"))); err == nil {
		t.Error("a contract with no decode data is accepted")
	}
}
