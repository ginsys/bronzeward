package ingest

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/provider"
)

// The library takes a mapping with a null key and drops the entry: of a map with one value type, at the top
// of a free-form one, in a newer document. The save refuses the document (compilation.md §2.3).
func TestSaveRefusesANullKey(t *testing.T) {
	machine := func(section string) string { return "machine:\n  " + section + ":\n    ~: qzx0val\n" }
	const newer = "apiVersion: v1alpha1\nkind: "
	for name, text := range map[string]string{
		"sysctls":                   machine("sysctls"),
		"sysfs":                     machine("sysfs"),
		"node labels":               machine("nodeLabels"),
		"node annotations":          machine("nodeAnnotations"),
		"env":                       machine("env"),
		"kubelet arguments":         "machine:\n  kubelet:\n    extraArgs:\n      ~: qzx0val\n",
		"API server arguments":      "cluster:\n  apiServer:\n    extraArgs:\n      ~: qzx0val\n",
		"controller arguments":      "cluster:\n  controllerManager:\n    extraArgs:\n      ~: qzx0val\n",
		"etcd arguments":            "cluster:\n  etcd:\n    extraArgs:\n      ~: qzx0val\n",
		"API server env":            "cluster:\n  apiServer:\n    env:\n      ~: qzx0val\n",
		"registry mirrors":          "machine:\n  registries:\n    mirrors:\n      ~:\n        endpoints: [\"https://qzx0.example\"]\n",
		"registry configuration":    "machine:\n  registries:\n    config:\n      ~:\n        auth: {username: qzx0val}\n",
		"free kubelet config":       "machine:\n  kubelet:\n    extraConfig:\n      ~: qzx0val\n",
		"free admission config":     "cluster:\n  apiServer:\n    admissionControl:\n      - name: a\n        configuration:\n          ~: qzx0val\n",
		"KubeletConfig arguments":   newer + "KubeletConfig\nimage: ghcr.io/siderolabs/kubelet:v1.34.0\nextraArgs:\n  ~: qzx0val\n",
		"KubeNodeConfig labels":     newer + "KubeNodeConfig\nlabels:\n  ~: qzx0val\n",
		"static pod":                newer + "KubeStaticPodConfig\nname: example\npod:\n  apiVersion: v1\n  kind: Pod\n  metadata:\n    name: example\n  ~: qzx0val\n",
		"an aliased mapping":        "machine:\n  nodeLabels: &x {~: qzx0val}\n  sysctls: *x\n",
		"JSON":                      "{\"machine\": {\"sysctls\": {null: \"qzx0val\"}}}\n",
		"null":                      "machine:\n  sysctls:\n    null: qzx0val\n",
		"Null":                      "machine:\n  sysctls:\n    Null: qzx0val\n",
		"NULL":                      "machine:\n  sysctls:\n    NULL: qzx0val\n",
		"beside a key that is kept": "machine:\n  sysctls:\n    a.b: kept\n    ~: qzx0val\n",
		"no value either":           "machine:\n  sysctls:\n    ~:\n    a.b: kept\n",
		"a written !!null":          "machine:\n  sysctls:\n    ? !!null\n    : qzx0val\n",
		"a quoted, written !!null":  "machine:\n  sysctls:\n    ? !!null \"\"\n    : qzx0val\n",
	} {
		t.Run(name, func(t *testing.T) {
			wantSave(t, text, RuleNonStringKey, "doc[0]")
		})
	}

	t.Run("several, each with its line", func(t *testing.T) {
		_, err := Extract(request(t, "machine:\n  sysctls:\n    ~: qzx0a\n  env:\n    null: qzx0b\n---\n"+
			newer+"KubeNodeConfig\nlabels:\n  NULL: qzx0c\n"))
		var r *Refusal
		if !errors.As(err, &r) || r.Rule != RuleNonStringKey || !slices.Equal(r.Paths, []string{"doc[0]", "doc[1]"}) {
			t.Fatalf("%v, want non-string-key at doc[0] and doc[1]", err)
		}
		if !strings.Contains(r.Detail, "line 3, line 5, line 10: write the key in quotes") {
			t.Errorf("detail %q", r.Detail)
		}
		if strings.Contains(err.Error()+r.Detail, "qzx0") {
			t.Errorf("the refusal quotes the input: %s %s", err, r.Detail)
		}
	})

	for name, text := range map[string]string{
		"a quoted ~":          "machine:\n  sysctls:\n    \"~\": x\n",
		"a quoted null":       "machine:\n  sysctls:\n    'null': x\n",
		"a string tag":        "machine:\n  sysctls:\n    !!str ~: x\n",
		"a key of nothing":    "machine:\n  sysctls:\n    ?\n    : x\n",
		"an anchored nothing": "machine:\n  sysctls:\n    ? &a\n    : x\n",
		"the longest anchor":  "machine:\n  sysctls:\n    ? &" + strings.Repeat("a", 128) + "\n    : x\n",
		"a delete directive":  "machine:\n  sysctls:\n    ~: {$patch: delete}\n",
		"a nested directive":  "machine:\n  kubelet:\n    extraConfig:\n      ~:\n        child: {$patch: delete}\n", "a null value": "machine:\n  env:\n    A: ~\n",
		"inside a text value": "machine:\n  env:\n    A: |\n      ~: x\n",
	} {
		t.Run(name, func(t *testing.T) { wantSave(t, text, "", "") })
	}

	// A longer anchor makes the text as stored keep the empty key null.
	t.Run("a long anchor", func(t *testing.T) {
		wantSave(t, "machine:\n  sysctls:\n    ? &"+strings.Repeat("a", 129)+"\n    : x\n", RuleNonStringKey, "doc[0]")
	})

	// Only what the library takes for a directive is one: what stands beside it, or under an aliased word, is
	// data.
	for name, text := range map[string]string{
		"data beside a nested directive": "machine:\n  kubelet:\n    extraConfig:\n      ~:\n        a: {$patch: delete}\n        b: x\n",
		"an aliased directive":           "machine:\n  kubelet:\n    extraConfig:\n      a: &op delete\n      ~: {$patch: *op}\n",
	} {
		t.Run(name, func(t *testing.T) { wantSave(t, text, RuleNonStringKey, "doc[0]") })
	}

	// A reference's name is not the word the library reads there.
	t.Run("a reference named delete", func(t *testing.T) {
		req := request(t, "machine:\n  kubelet:\n    extraConfig:\n      ~:\n        child: {$patch: !bwref delete}\n")
		req.Declarations.References = map[string]Reference{"delete": {Kind: provider.KindString, Version: 1}}
		var r *Refusal
		if _, err := Extract(req); !errors.As(err, &r) || r.Rule != RuleNonStringKey {
			t.Fatalf("%v, want non-string-key", err)
		}
	})

	// An import base is loaded without directives: what would be one in a fragment is data there, and lost.
	t.Run("a directive in an import", func(t *testing.T) {
		req := request(t, "version: v1alpha1\nmachine:\n  kubelet:\n    extraConfig:\n      ~:\n        child: {$patch: delete}\n")
		req.Import = true
		var r *Refusal
		if _, err := Extract(req); !errors.As(err, &r) || r.Rule != RuleNonStringKey {
			t.Fatalf("%v, want non-string-key", err)
		}
	})

	// Empty documents keep their places, so the refusal names the document and line as written.
	t.Run("after empty documents", func(t *testing.T) {
		_, err := Extract(request(t, "---\n---\n# nothing\n---\nmachine:\n  sysctls:\n    ? &"+strings.Repeat("a", 129)+"\n    : x\n"))
		var r *Refusal
		if !errors.As(err, &r) || r.Rule != RuleNonStringKey || !slices.Equal(r.Paths, []string{"doc[2]"}) {
			t.Fatalf("%v, want non-string-key at doc[2]", err)
		}
		if !strings.Contains(r.Detail, "line 7:") {
			t.Errorf("detail %q", r.Detail)
		}
	})

	// The library refuses these already, and the save says what it said before.
	for name, text := range map[string]string{
		"a fixed type":         "machine:\n  ~: x\n",
		"a text tagged !!null": "machine:\n  sysctls:\n    !!null x: y\n",
	} {
		t.Run(name, func(t *testing.T) { wantSave(t, text, RuleSchemaUnloadable, "doc[0]") })
	}
}
