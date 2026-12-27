package ingest

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// The library drops a document that holds only version, kind and name, whatever it says, before it asks for
// an apiVersion. The save refuses such a document where it has a kind or a name (compilation.md §2.3).
func TestSaveRefusesADocumentTheLibraryDrops(t *testing.T) {
	const first = "machine:\n  env:\n    EXAMPLE: ok\n---\n"
	for name, doc := range map[string]string{
		"kind alone":             "kind: HostnameConfig\n",
		"an unknown kind, named": "kind: NoSuchConfig\nname: qzx0\n",
		"name alone":             "name: qzx0\n",
		"version and kind":       "version: v1alpha1\nkind: VolumeConfig\n",
		"a quoted key":           "\"kind\": HostnameConfig\n",
		"a tagged kind":          "kind: !!int HostnameConfig\n",
		"a null kind":            "kind:\n",
		"an anchored name":       "kind: HostnameConfig\nname: &n qzx0\n",
	} {
		t.Run(name, func(t *testing.T) {
			wantSave(t, first+doc, RuleSchemaUnloadable, "doc[1]")
			wantSaysNoAPIVersion(t, request(t, first+doc))
			wantSave(t, doc, RuleSchemaUnloadable, "doc[0]")
		})
	}
	t.Run("several", func(t *testing.T) {
		_, err := Extract(request(t, first+"kind: HostnameConfig\n---\nversion: v1alpha1\n---\nname: qzx0\n"))
		var r *Refusal
		if !errors.As(err, &r) || r.Rule != RuleSchemaUnloadable || !slices.Equal(r.Paths, []string{"doc[1]", "doc[3]"}) {
			t.Fatalf("%v, want schema-unloadable at doc[1] and doc[3]", err)
		}
	})
	t.Run("after empty documents", func(t *testing.T) {
		wantSave(t, "---\n---\n# nothing\n---\nkind: HostnameConfig\n", RuleSchemaUnloadable, "doc[2]")
		// The merge key refusal is found in the same pass.
		wantSave(t, "---\n---\n# nothing\n---\nmachine:\n  kubelet:\n    extraConfig:\n      1: a\n      <<: {b: x}\n",
			RuleMergeKey, "doc[2]")
	})
	t.Run("a marked name", func(t *testing.T) {
		wantSaysNoAPIVersion(t, request(t, first+"kind: HostnameConfig\nname: qzx0\n", "doc[1]/name"))
	})

	for name, text := range map[string]string{
		"version alone":       first + "version: v1alpha1\n",
		"comments only":       first + "# kind: HostnameConfig\n",
		"an empty document":   first,
		"an empty mapping":    first + "{}\n",
		"a null document":     first + "~\n",
		"a complete document": first + "apiVersion: v1alpha1\nkind: HostnameConfig\nhostname: example\n",
		"no document's keys":  "machine:\n  env:\n    kind: HostnameConfig\n    name: app\n",
	} {
		t.Run(name, func(t *testing.T) { wantSave(t, text, "", "") })
	}
}

// wantSaysNoAPIVersion holds Extract to saying what the refused document lacks, and nothing it holds.
func wantSaysNoAPIVersion(t *testing.T, req Request) {
	t.Helper()
	_, err := Extract(req)
	var r *Refusal
	if !errors.As(err, &r) || r.Rule != RuleSchemaUnloadable || r.Detail != NoAPIVersionMessage {
		t.Fatalf("%v, want a schema-unloadable refusal that says apiVersion is missing", err)
	}
	if strings.Contains(err.Error(), "qzx0") {
		t.Errorf("the refusal quotes the input: %s", err)
	}
}
