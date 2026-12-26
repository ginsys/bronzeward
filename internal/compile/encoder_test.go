package compile

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"github.com/siderolabs/talos/pkg/machinery/config/encoder"
	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/talos"
)

// What the two pins of go.yaml.in/yaml/v4 render (ginsys/bronzeward#1538). The machinery encodes every
// machine configuration with it. testdata/encoder/<version> holds the rendered goldens of
// testdata/rendered/v1.14/expected as each pin wrote them: rc.6, the pin beside v1.14's machinery, and
// v4.0.0, the pin of go.mod, which v1.15's machinery requires. Regenerate the one a pin move makes stale
// with `mise run rendered-data` into testdata/rendered, then copy; the research report names the commands.
const (
	encoderDir = "testdata/encoder"
	rc6        = "v4.0.0-rc.6" // the directory of the pin before v4.0.0
)

func yamlVersion(t *testing.T) string {
	t.Helper()
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		t.Fatal("the test binary records no build info")
	}
	for _, d := range bi.Deps {
		if d.Path == "go.yaml.in/yaml/v4" {
			return d.Version
		}
	}
	t.Fatal("go.yaml.in/yaml/v4 is not a dependency of this build")
	return ""
}

func readEncoderFile(t *testing.T, dir, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(encoderDir, dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func yamlDocuments(t *testing.T, b []byte) []any {
	t.Helper()
	dec := yaml.NewDecoder(bytes.NewReader(b))
	var docs []any
	for {
		var v any
		err := dec.Decode(&v)
		if errors.Is(err, io.EOF) {
			return docs
		}
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, v)
	}
}

// The directory of this build's pin is the goldens TestRendered holds, so the pair below is measured
// against the code that ships; where no directory names the pin, the fixture is stale.
func TestEncoderFixtureIsThisPin(t *testing.T) {
	version := yamlVersion(t)
	dir := filepath.Join(encoderDir, version)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("no fixture for go.yaml.in/yaml/v4 %s: %v (copy testdata/rendered/v1.14/expected to %s)", version, err, dir)
	}
	for _, e := range entries {
		want, err := os.ReadFile(filepath.Join(renderedDir, "v1.14", "expected", e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if got := readEncoderFile(t, version, e.Name()); !bytes.Equal(got, want) {
			t.Errorf("%s: the %s fixture is not the rendered golden", e.Name(), version)
		}
	}
}

// The two pins write one content in two byte streams: the documents parse equal, the bytes differ in
// one scalar's quoting where a golden holds one, and so does the configuration digest, which is over
// the bytes (talos.ConfigurationDigest). The worker golden holds none and is the same bytes.
func TestEncoderPinsWriteOneContentInTwoStreams(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(encoderDir, rc6, "*.yaml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no rc.6 goldens: %v", err)
	}
	differing := map[string]bool{}
	for _, f := range files {
		name := filepath.Base(f)
		old, next := readEncoderFile(t, rc6, name), readEncoderFile(t, "v4.0.0", name)
		if !reflect.DeepEqual(yamlDocuments(t, old), yamlDocuments(t, next)) {
			t.Errorf("%s: the pins write different content, not only another encoding", name)
		}
		same := bytes.Equal(old, next)
		if digests := talos.ConfigurationDigest(old) == talos.ConfigurationDigest(next); digests != same {
			t.Errorf("%s: bytes equal %t but digests equal %t", name, same, digests)
		}
		differing[name] = !same
		if !same {
			// The whole difference is the one scalar: every other line is byte for byte the same.
			oldLines, nextLines := bytes.Split(old, []byte("\n")), bytes.Split(next, []byte("\n"))
			if len(oldLines) != len(nextLines) {
				t.Fatalf("%s: %d lines at rc.6, %d at v4.0.0", name, len(oldLines), len(nextLines))
			}
			var changed []string
			for i := range oldLines {
				if !bytes.Equal(oldLines[i], nextLines[i]) {
					changed = append(changed, string(oldLines[i])+" -> "+string(nextLines[i]))
				}
			}
			if want := []string{`auto: 'off' -> auto: "off"`}; !reflect.DeepEqual(changed, want) {
				t.Errorf("%s: the lines that differ between the pins: %q, want %q", name, changed, want)
			}
		}
	}
	want := map[string]bool{"composed.yaml": true, "controlplane.yaml": true, "worker.yaml": false}
	if !reflect.DeepEqual(differing, want) {
		t.Errorf("the goldens that differ between the pins: %v, want %v", differing, want)
	}
}

// schemaLeaves, which reads each leaf the machinery redacts, requires a composed configuration to
// encode again as it stands. Bytes the other encoder wrote are refused, though they load to the same
// configuration, so a stored plaintext of the other encoder would not pass it. Its caller redactedText
// is given the bytes this build's encoder has just composed, so no stored byte reaches it; this case is the boundary of that fact, not a defect today. (SchemaLeaves, its exported
// form, has one more caller, secretgen, which also passes bytes it has just encoded.)
func TestSchemaLeavesRefusesBytesOfTheOtherEncoder(t *testing.T) {
	cfg, err := configloader.NewFromBytes([]byte("apiVersion: v1alpha1\nkind: HostnameConfig\nauto: \"off\"\nhostname: synthetic\n"))
	if err != nil {
		t.Fatal(err)
	}
	own, err := cfg.EncodeBytes(encoder.WithComments(encoder.CommentsDisabled))
	if err != nil {
		t.Fatal(err)
	}
	other := bytes.ReplaceAll(own, []byte(`auto: "off"`), []byte(`auto: 'off'`))
	if bytes.Equal(own, other) {
		other = bytes.ReplaceAll(own, []byte(`auto: 'off'`), []byte(`auto: "off"`))
	}
	if bytes.Equal(own, other) {
		t.Fatalf("the encoder wrote no auto scalar: %q", own)
	}
	if _, err := schemaLeaves(own); err != nil {
		t.Fatalf("control: the encoder's own bytes are refused: %v", err)
	}
	loaded, err := configloader.NewFromBytes(other)
	if err != nil {
		t.Fatalf("the other encoder's bytes do not load: %v", err)
	}
	again, err := loaded.EncodeBytes(encoder.WithComments(encoder.CommentsDisabled))
	if err != nil || !bytes.Equal(again, own) {
		t.Fatalf("the other encoder's bytes do not load to the same configuration: %v", err)
	}
	if _, err := schemaLeaves(other); !errors.Is(err, errRedactEncode) {
		t.Fatalf("the other encoder's bytes: %v, want errRedactEncode", err)
	}
}
