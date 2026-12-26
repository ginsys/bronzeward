package ingest

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/provider"
)

// secretName is a synthetic file name of a volume with "secret: true": a part of no path or
// sentence a refusal may show.
const secretName = "qzx-tenant/qzx-credential.pem"

// The machinery redacts a secret inline data volume by renaming its file paths, so a file name is
// itself secret. It would stay in the stored text and in every path: the document is refused at
// save, naming nothing but its number (compilation.md §2.3).
func TestSaveRefusesASecretFileName(t *testing.T) {
	const head = "apiVersion: v1alpha1\nkind: InlineDataVolumeConfig\nname: app\n"
	file := head + "secret: true\nfiles:\n  " + secretName + ":\n"
	for _, tc := range []struct {
		name, text string
		path       string
	}{
		{"contents", file + "    contents: " + secretText + "\n", "doc[0]"},
		{"with a mode", file + "    mode: 0o600\n    contents: " + secretText + "\n", "doc[0]"},
		{"a mode alone", file + "    mode: 0o600\n", "doc[0]"},
		{"empty contents", file + "    contents: \"\"\n", "doc[0]"},
		{"referenced contents", file + "    contents: !bwref app/password\n", "doc[0]"},
		{"a later document", "machine:\n  type: worker\n---\n" + file + "    contents: " + secretText + "\n", "doc[1]"},
		// Whether the names are secret cannot be read from a reference, and it may well stand for true.
		{"a referenced flag", head + "secret: !bwref app/flag\nfiles:\n  " + secretName + ":\n    contents: " + secretText + "\n", "doc[0]"},
		// The library reads this as the same volume.
		{"a referenced flag, the kind in binary", "apiVersion: v1alpha1\nkind: !!binary SW5saW5lRGF0YVZvbHVtZUNvbmZpZw==\nname: app\n" +
			"secret: !bwref app/flag\nfiles:\n  " + secretName + ":\n    contents: " + secretText + "\n", "doc[0]"},
	} {
		req := request(t, tc.text)
		switch {
		case strings.Contains(tc.text, "app/password"):
			req.Declarations = Declarations{References: map[string]Reference{"app/password": str(provider.KindString)}}
		case strings.Contains(tc.text, "app/flag"):
			req.Declarations = Declarations{References: map[string]Reference{"app/flag": str(provider.KindBoolean)}}
		}
		c, err := Extract(req)
		var r *Refusal
		if !errors.As(err, &r) || r.Rule != RuleSchemaSecretKey || !slices.Equal(r.Paths, []string{tc.path}) || c != nil {
			t.Errorf("%s: %v (candidate %v), want a %s refusal of %s", tc.name, err, c != nil, RuleSchemaSecretKey, tc.path)
		}
		if err != nil && (strings.Contains(fmt.Sprintf("%v %+v", err, r), "qzx") || strings.Contains(err.Error(), secretText)) {
			t.Errorf("%s: the refusal quotes the input: %v", tc.name, err)
		}
	}

	// The names of a volume that is not secret, and a secret volume with no files, are no secret.
	for name, text := range map[string]string{
		"not secret": head + "files:\n  " + secretName + ":\n    contents: " + secretText + "\n",
		"no files":   head + "secret: true\n",
	} {
		if _, err := Extract(request(t, text)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
