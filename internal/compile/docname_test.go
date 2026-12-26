package compile

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// Three of the library's sentences for what it newly refuses name no document; the refusal adds it
// (compilation.md §8.3).
func TestInvalidMessageNamesTheDocument(t *testing.T) {
	for input, want := range map[string]string{
		"tight-container-volume-undeclared": `ContainerConfig: container "web": mounts[0]: no `,
		"tight-container-volume-readonly":   `ContainerConfig: container "web": mounts[0]: volume `,
		"tight-kubelet-reserved-root":       `KubeletConfig or machine.kubelet: kubelet enforces `,
	} {
		t.Run(input, func(t *testing.T) {
			b, err := os.ReadFile(experiment + "inputs/" + input + ".yaml")
			if err != nil {
				t.Fatal(err)
			}
			in := layers(t, string(b))
			// The kubelet's check runs only with the node and network documents present.
			in.Base = source(t, string(generatedStream(t)), ingest.Declarations{}, nil)
			var r *Error
			if _, err := Compile(in); !errors.As(err, &r) || r.Rule != RuleInvalid || !strings.Contains(r.Message, want) {
				t.Errorf("%v, want an %s refusal saying %q", err, RuleInvalid, want)
			}
		})
	}
}
