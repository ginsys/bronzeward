package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/compile"
)

// The publication compiles for the cluster's contract and refuses what that contract's node cannot
// decode (ginsys/bronzeward#1212). The pinned library decodes everything it composes, so the test
// takes one field out of the contract's data, as a contract older than the library would lack it.
func TestPublicationRefusesWhatTheContractCannotDecode(t *testing.T) {
	b := newBuildEnv(t)
	// Control: the same draft builds with the data whole.
	if _, ref := b.build(); ref != nil {
		t.Fatalf("the control build was refused: %+v", ref)
	}

	whole := compile.DecodeData["v1.14"]
	raw, err := json.Marshal(whole)
	if err != nil {
		t.Fatal(err)
	}
	var narrowed compile.Documents
	if err := json.Unmarshal(raw, &narrowed); err != nil {
		t.Fatal(err)
	}
	machine := narrowed["v1alpha1"][""].Fields["machine"]
	if machine == nil || machine.Fields["env"] == nil {
		t.Fatal("the data holds no machine.env to take out")
	}
	delete(machine.Fields, "env")
	compile.DecodeData["v1.14"] = narrowed
	t.Cleanup(func() { compile.DecodeData["v1.14"] = whole })

	_, ref := b.build()
	if ref == nil || ref.status != http.StatusUnprocessableEntity || ref.extra["rule"] != string(compile.RuleDecode) {
		t.Fatalf("got %+v, want a %s refusal", ref, compile.RuleDecode)
	}
	if paths, _ := ref.extra["paths"].([]string); !slices.Equal(paths, []string{"doc[0]/machine/env"}) {
		t.Errorf("paths %q", paths)
	}
}

// With a library a minor above the cluster's contract, the publication also refuses a value the
// contract's node does not know. The pinned library refuses the real values itself, so the version
// and the table's entry stand for a newer one.
func TestPublicationRefusesAValueNewerThanTheContract(t *testing.T) {
	b := newBuildEnv(t)
	version, tables := compile.LibraryVersion, compile.ValueTables
	t.Cleanup(func() { compile.LibraryVersion, compile.ValueTables = version, tables })
	compile.LibraryVersion = func() (string, error) { return "v1.15.0", nil }
	// Control: the same draft builds where no value of the table is set.
	if _, ref := b.build(); ref != nil {
		t.Fatalf("the control build was refused: %+v", ref)
	}

	compile.ValueTables = map[string]compile.ValueTable{"v1.14": {
		"v1alpha1": {"machine/type": {"controlplane": "v1.15"}},
	}}
	_, ref := b.build()
	if ref == nil || ref.status != http.StatusUnprocessableEntity || ref.extra["rule"] != string(compile.RuleValue) {
		t.Fatalf("got %+v, want a %s refusal", ref, compile.RuleValue)
	}
	if paths, _ := ref.extra["paths"].([]string); !slices.Equal(paths, []string{"doc[0]/machine/type"}) {
		t.Errorf("paths %q", paths)
	}
	want := "a Talos v1.14 node does not know a value of this configuration: the machine configuration at doc[0]/machine/type: controlplane needs Talos v1.15"
	if ref.extra["message"] != want {
		t.Errorf("message %q, want %q", ref.extra["message"], want)
	}
}

// With such a library, two layers that set a key the contract's node merges differently refuse the
// publication, which names them and no value (ginsys/bronzeward#1212).
func TestPublicationRefusesTwoLayersMergedDifferently(t *testing.T) {
	b := newBuildEnv(t)
	version := compile.LibraryVersion
	t.Cleanup(func() { compile.LibraryVersion = version })
	const web = "apiVersion: v1alpha1\nkind: ContainerConfig\nname: web\nimage: docker.io/library/nginx:1.27\nargs:\n  - --a\n"
	b.fragment("web-a", "site", web)
	b.fragment("web-b", "site", web)
	b.assignFragments(b.machine, "site", "network", "web-a", "web-b")
	// Control: with a stated library of the contract's own minor, as an older build had, the same draft builds.
	compile.LibraryVersion = func() (string, error) { return "v1.14.9", nil }
	if _, ref := b.build(); ref != nil {
		t.Fatalf("the control build was refused: %+v", ref)
	}

	compile.LibraryVersion = version
	_, ref := b.build()
	if ref == nil || ref.status != http.StatusUnprocessableEntity || ref.extra["rule"] != string(compile.RuleMerge) {
		t.Fatalf("got %+v, want a %s refusal", ref, compile.RuleMerge)
	}
	for key, want := range map[string]string{"input": "fragment[2]", "fragment": "web-b", "layer": "site"} {
		if ref.extra[key] != want {
			t.Errorf("%s %q, want %q", key, ref.extra[key], want)
		}
	}
	message, _ := ref.extra["message"].(string)
	if !strings.Contains(message, "ContainerConfig web at ") || !strings.Contains(message, "/args is set by web-a, web-b: set it in one layer") || strings.Contains(message, "--a") {
		t.Errorf("message %q", message)
	}
}
