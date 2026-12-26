package compile

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// One layer can hold a volume's files and another make the volume secret, each saved alone. The
// composition is refused before validation, whose message quotes a file name, and before any
// refusal that names a path (compilation.md §6).
func TestCompileRefusesASecretFileName(t *testing.T) {
	const head = "apiVersion: v1alpha1\nkind: InlineDataVolumeConfig\nname: app\n"
	files := func(name string) string { return head + "files:\n  " + name + ":\n    contents: not-a-secret-here\n" }
	for name, path := range map[string]string{
		"a name": "qzx-tenant/qzx-credential.pem",
		// Validation refuses this name and quotes it, so the refusal must come first.
		"a name validation refuses": "../qzx-tenant/qzx-credential.pem",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Compile(layers(t, files(path), head+"secret: true\n"))
			var r *Error
			if !errors.As(err, &r) || r.Rule != RuleSecretKey || len(r.Paths) != 1 || !strings.HasPrefix(r.Paths[0], "doc[") || slices.Contains(r.Paths, "") {
				t.Fatalf("%v, want a %s refusal of one document", err, RuleSecretKey)
			}
			if text := fmt.Sprintf("%v %+v %s", err, r, r.Message); strings.Contains(text, "qzx") {
				t.Errorf("the refusal quotes a file name: %s", text)
			}
		})
	}
	if _, err := Compile(layers(t, files("qzx-tenant/qzx-credential.pem"))); err != nil && strings.Contains(err.Error(), string(RuleSecretKey)) {
		t.Errorf("a volume that is not secret: %v", err)
	}
}
