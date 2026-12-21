package ingest

import (
	"slices"
	"testing"
)

// DocumentKinds reads the document kinds a machine's stored configuration sets, for the kind chooser's
// mark (ginsys/bronzeward#1543). It reads the names only, never a value, and refuses nothing: text it
// cannot read sets no kind.
func TestDocumentKinds(t *testing.T) {
	for _, c := range []struct {
		name, docs string
		kinds      []string
		legacy     bool
	}{
		{"one kind", "apiVersion: v1alpha1\nkind: HostnameConfig\nauto: stable\n", []string{"HostnameConfig"}, false},
		{"the legacy document", "version: v1alpha1\nmachine:\n  type: worker\n", nil, true},
		{"the legacy document and two kinds", "machine:\n  token: !bwref a\n---\nkind: KubeNodeConfig\n---\nkind: HostnameConfig\n",
			[]string{"HostnameConfig", "KubeNodeConfig"}, true},
		{"kinds come back sorted", "kind: Zeta\n---\nkind: Alpha\n---\nkind: Mid\n", []string{"Alpha", "Mid", "Zeta"}, false},
		{"a kind removed from a document leaves no legacy document", "apiVersion: v1alpha1\nlabels:\n  a: b\n", nil, false},
		{"an empty mapping is no legacy document", "{}\n", nil, false},
		{"the machine key marks it", "machine: {}\n", nil, true},
		{"the cluster key marks it", "cluster: {}\n", nil, true},
		{"the debug key marks it", "debug: true\n", nil, true},
		{"the persist key marks it", "persist: true\n", nil, true},
		{"a kind beside a legacy key is no legacy document", "kind: HostnameConfig\nmachine: {}\n", []string{"HostnameConfig"}, false},
		{"a kind named twice", "kind: HostnameConfig\n---\nkind: HostnameConfig\n", []string{"HostnameConfig"}, false},
		{"a kind that is not a string is no kind", "kind: 1\nname: x\n", nil, false},
		{"a null kind is no kind", "kind:\nname: x\n", nil, false},
		{"a kind that is a mapping is no kind", "kind:\n  a: b\n", nil, false},
		{"an alias resolves", "x: &k HostnameConfig\nkind: *k\n", []string{"HostnameConfig"}, false},
		{"an empty document is ignored", "kind: HostnameConfig\n---\n---\nkind: KubeNodeConfig\n", []string{"HostnameConfig", "KubeNodeConfig"}, false},
		{"a document that is not a mapping is ignored", "- a\n- b\n---\nkind: HostnameConfig\n", []string{"HostnameConfig"}, false},
		{"a scalar document is ignored", "just text\n", nil, false},
		{"malformed text sets nothing", "kind: HostnameConfig\n---\nmachine: [unclosed\n", nil, false},
		{"empty", "", nil, false},
	} {
		kinds, legacy := DocumentKinds([]byte(c.docs))
		if !slices.Equal(kinds, c.kinds) || legacy != c.legacy {
			t.Errorf("%s: DocumentKinds = %v, %v; want %v, %v", c.name, kinds, legacy, c.kinds, c.legacy)
		}
	}
}
