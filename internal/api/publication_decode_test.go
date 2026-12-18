package api

import (
	"encoding/json"
	"net/http"
	"slices"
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
