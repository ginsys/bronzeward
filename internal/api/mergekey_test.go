package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// A leak marker holds the digit 0, which no identifier can ([a-z2-7]), so a line's identifiers never hold one.
const (
	mixedKeys   = "machine:\n  kubelet:\n    extraConfig:\n      7316: qzx0explicit\n      <<: {\"7316\": qzx0inherited}\n"
	mergeWayOut = "write the key in quotes, or write the merged keys out"
	volumeKind  = "machine:\n  env: {EXAMPLE: ok}\n---\nkind: InlineDataVolumeConfig\nname: qzx0app\n"
	volumeSays  = "Bronzeward does not take a document of kind InlineDataVolumeConfig: its file names can be secret, " +
		"and Bronzeward cannot hold a file name as a secret. Take the document out, or leave the machine that needs it out of Bronzeward"
	droppedKind  = "machine:\n  env: {EXAMPLE: ok}\n---\nkind: qzx0Config\nname: qzx0app\n"
	noAPIVersion = "has no apiVersion"
)

// The other documents the library drops: the issue's example, a kind alone and a name alone.
const (
	droppedVolume   = "machine:\n  env: {EXAMPLE: ok}\n---\nkind: VolumeConfig\nname: qzx0vol\n"
	droppedHostname = "machine:\n  env: {EXAMPLE: ok}\n---\nkind: HostnameConfig\n"
	droppedName     = "machine:\n  env: {EXAMPLE: ok}\n---\nname: qzx0app\n"
	nullKey         = "machine:\n  sysctls:\n    ~: qzx0val\n"
)

// A save that is refused for what the document says tells in its detail what is wrong and quotes nothing of
// the document, for a fragment and for an import (compilation.md §2.3).
func TestSaveRefusalSaysWhy(t *testing.T) {
	for _, tc := range []struct{ name, text, rule, path, says string }{
		{"merge-key", mixedKeys, "merge-key", "doc[0]", mergeWayOut},
		{"volume-kind", volumeKind, "schema-unloadable", "doc[1]", volumeSays},
		{"dropped-document", droppedKind, "schema-unloadable", "doc[1]", noAPIVersion},
		{"dropped-volume", droppedVolume, "schema-unloadable", "doc[1]", noAPIVersion},
		{"dropped-hostname", droppedHostname, "schema-unloadable", "doc[1]", noAPIVersion},
		{"dropped-name", droppedName, "schema-unloadable", "doc[1]", noAPIVersion},
		{"null-key", nullKey, "non-string-key", "doc[0]", "line 3: write the key in quotes"},
		{"pod-label-key", podLabelKey, "non-string-key", "doc[0]", "line 9: write the key in quotes"},
		{"merged-value-key", mergedValueKey, "non-string-key", "doc[0]", "line 5: write the key in quotes"},
		{"date-value", dateValue, "schema-unloadable", "doc[0]", "line 5: write the value in quotes"},
	} {
		check := func(t *testing.T, p map[string]any) {
			t.Helper()
			paths, _ := p["paths"].([]any)
			detail, _ := p["detail"].(string)
			if p["rule"] != tc.rule || len(paths) != 1 || paths[0] != tc.path || !strings.Contains(detail, tc.says) {
				t.Errorf("problem %v, want rule %s at %s saying %q", p, tc.rule, tc.path, tc.says)
			}
			if strings.Contains(detail, "7316") || strings.Contains(detail, "qzx0") {
				t.Errorf("the detail quotes the document: %s", detail)
			}
		}
		t.Run("fragment "+tc.name, func(t *testing.T) {
			ie := newFragmentEnv(t, options{})
			check(t, wantProblem(t, ie.putFragment("registries", fragmentPut(t, "cluster", tc.text, nil, nil), ie.etag, "k-fragment-says-0001"),
				http.StatusUnprocessableEntity, "validation-failed"))
		})
		t.Run("import "+tc.name, func(t *testing.T) {
			ie := newIngestEnv(t, options{})
			op, j := ie.startJob(t, map[string]any{"document": tc.text})
			ie.runWith(t, options{}, j)
			check(t, ie.wantFailed(t, op, j.claim.ID, http.StatusUnprocessableEntity, "validation-failed"))
		})
	}
}

// A fragment stored before the save refused such a mapping stops a publication, and check-library names the
// machine and the fragment before one is tried.
func TestStoredMixedMergeKeysAreRefusedAndNamed(t *testing.T) {
	b := newBuildEnv(t)
	b.fragmentOf("network", "site", sanitizedSource{embedded: []byte("[]"), document: "apiVersion: v1alpha1\nkind: KubeStaticPodConfig\nname: example\n" +
		"pod:\n  apiVersion: v1\n  kind: Pod\n  metadata:\n    name: example\n  7316: qzx0explicit\n  <<: {\"7316\": qzx0inherited}\n"})
	_, ref := b.build()
	if ref == nil || ref.status != http.StatusUnprocessableEntity || ref.extra["rule"] != "merge-key" || ref.extra["fragment"] != "network" {
		t.Fatalf("got %+v, want a merge-key refusal of the fragment network", ref)
	}
	if m, _ := ref.extra["message"].(string); !strings.Contains(m, mergeWayOut) {
		t.Errorf("message %q", m)
	}
	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 1, Refused: 1, Noted: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	line := lineWith(t, out, "refused: ", b.cluster, "machine "+b.machine, `"rule":"merge-key"`, `"fragment":"network"`, mergeWayOut)
	if strings.Contains(line, "7316") || strings.Contains(line, "qzx0") {
		t.Errorf("the line quotes the fragment: %s", line)
	}
}

// A fragment stored before the save refused a document that the library drops stops a publication, and
// check-library names it. Every such document of the text is named.
func TestStoredDroppedDocumentsAreRefusedAndNamed(t *testing.T) {
	const first = "machine:\n  env: {EXAMPLE: ok}\n"
	all := first
	for _, text := range []string{droppedKind, droppedVolume, droppedHostname, droppedName} {
		all += strings.TrimPrefix(text, first)
	}
	b := newBuildEnv(t)
	b.fragmentOf("network", "site", sanitizedSource{embedded: []byte("[]"), document: all})
	_, ref := b.build()
	if ref == nil || ref.status != http.StatusUnprocessableEntity || ref.extra["rule"] != "schema-unloadable" || ref.extra["fragment"] != "network" {
		t.Fatalf("got %+v, want a schema-unloadable refusal of the fragment network", ref)
	}
	if paths := fmt.Sprint(ref.extra["paths"]); paths != "[doc[1] doc[2] doc[3] doc[4]]" {
		t.Errorf("paths %s", paths)
	}
	if m, _ := ref.extra["message"].(string); !strings.Contains(m, noAPIVersion) {
		t.Errorf("message %q", m)
	}
	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 1, Refused: 1, Noted: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	line := lineWith(t, out, "refused: ", b.cluster, "machine "+b.machine, `"rule":"schema-unloadable"`, `"fragment":"network"`, noAPIVersion)
	if strings.Contains(line, "qzx0") {
		t.Errorf("the line quotes the fragment: %s", line)
	}
}

// A fragment stored before the save refused a null key stops a publication, and check-library names it.
func TestStoredNullKeysAreRefusedAndNamed(t *testing.T) {
	const says = "line 3: write the key in quotes"
	b := newBuildEnv(t)
	b.fragmentOf("network", "site", sanitizedSource{embedded: []byte("[]"), document: nullKey})
	_, ref := b.build()
	if ref == nil || ref.status != http.StatusUnprocessableEntity || ref.extra["rule"] != "non-string-key" || ref.extra["fragment"] != "network" {
		t.Fatalf("got %+v, want a non-string-key refusal of the fragment network", ref)
	}
	if m, _ := ref.extra["message"].(string); !strings.Contains(m, says) {
		t.Errorf("message %q", m)
	}
	n, out := b.checkLibrary()
	if n != (LibraryCheck{Checked: 1, Refused: 1, Noted: 1}) {
		t.Fatalf("%+v:\n%s", n, out)
	}
	line := lineWith(t, out, "refused: ", b.cluster, "machine "+b.machine, `"rule":"non-string-key"`, `"fragment":"network"`, says)
	if strings.Contains(line, "qzx0") {
		t.Errorf("the line quotes the fragment: %s", line)
	}
}
