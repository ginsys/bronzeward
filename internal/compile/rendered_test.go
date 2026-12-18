package compile

import (
	"bytes"
	"encoding/base64"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/cryptotest"
	"time"

	coreconfig "github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

var updateRendered = flag.Bool("update", false, "rewrite testdata/rendered/<contract>/expected")

// renderedDir holds one directory per contract: cases.yaml, the committed inputs it names, and
// expected/<case>.yaml, the configuration Compile gives for each. A contract gets its cases by
// adding a directory.
const renderedDir = "testdata/rendered"

type renderedCase struct {
	Name        string `yaml:"name"`
	Base        string `yaml:"base"`
	MachineName string `yaml:"machineName"`
	Fragments   []struct {
		File         string              `yaml:"file"`
		Declarations ingest.Declarations `yaml:"declarations"`
	} `yaml:"fragments"`
	Values map[string]string `yaml:"values"`
}

// What the pinned machinery module renders from fixed inputs, byte for byte, so that an update of
// the module that changes what a machine would receive fails here and shows the change
// (compilation.md §10.2). The compared form is the materialized one, which publication stores, with
// every filled value put back as its placeholder.
func TestRendered(t *testing.T) {
	entries, err := os.ReadDir(renderedDir)
	if err != nil {
		t.Fatal(err)
	}
	supported, err := SupportedContracts()
	if err != nil {
		t.Fatal(err)
	}
	var contracts []string
	for _, e := range entries {
		contracts = append(contracts, e.Name())
	}
	for _, c := range supported {
		if !slices.Contains(contracts, c) {
			t.Errorf("supported contract %s has no cases: add %s/%s", c, renderedDir, c)
		}
	}
	for _, contract := range contracts {
		t.Run(contract, func(t *testing.T) { renderedContract(t, contract) })
	}
}

func renderedContract(t *testing.T, contract string) {
	dir := filepath.Join(renderedDir, contract)
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	var file struct {
		Cases []renderedCase `yaml:"cases"`
	}
	dec := yaml.NewDecoder(strings.NewReader(read("cases.yaml")))
	dec.KnownFields(true)
	if err := dec.Decode(&file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) == 0 {
		t.Fatalf("%s/cases.yaml names no case", dir)
	}
	material := renderedMaterial(t, contract)

	expected := map[string]bool{}
	for _, c := range file.Cases {
		expected[c.Name+".yaml"] = true
		t.Run(c.Name, func(t *testing.T) {
			in := Input{Mode: ModeMetal, Name: c.MachineName, Contract: contract,
				Base: source(t, fillPlaceholders(t, read(c.Base), material), ingest.Declarations{}, nil)}
			masks := map[string]string{}
			for name, v := range material {
				masks[name] = v
			}
			for _, f := range c.Fragments {
				values := map[string]provider.Value{}
				for name, ref := range f.Declarations.References {
					// A reference's mask must not replace a generated value's, and it covers
					// the value as written only, not an encoding of it.
					if _, taken := material[name]; taken || ref.Encoding != "" {
						t.Fatalf("cases.yaml: the reference %s takes a placeholder's name or declares an encoding", name)
					}
					// An empty value would mask every position of the output.
					if c.Values[name] == "" {
						t.Fatalf("cases.yaml gives the reference %s no value", name)
					}
					values[name] = value(t, ref.Kind, c.Values[name])
					masks[name] = c.Values[name]
				}
				in.Fragments = append(in.Fragments, source(t, read(f.File), f.Declarations, values))
			}
			got := maskValues(t, string(compiled(t, in).m.bytes()), masks)

			path := filepath.Join(dir, "expected", c.Name+".yaml")
			if *updateRendered {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v: write it with `mise run rendered-data`", err)
			}
			if !bytes.Equal(want, []byte(got)) {
				t.Errorf("case %s: the rendered configuration differs from internal/compile/%s\n%s"+
					"If the change is wanted, run `mise run rendered-data` and commit the difference.",
					c.Name, path, lineDiff(string(want), got))
			}
		})
	}
	outputs, err := os.ReadDir(filepath.Join(dir, "expected"))
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range outputs {
		if !expected[o.Name()] {
			t.Errorf("%s/expected/%s belongs to no case", dir, o.Name())
		}
	}
}

// renderedMaterial is the value of each placeholder of the base templates: keys, certificates,
// tokens and IDs the machinery generates for the run, synthetic and never committed.
func renderedMaterial(t *testing.T, contract string) map[string]string {
	t.Helper()
	cryptotest.SetGlobalRandom(t, 1)
	vc, err := coreconfig.ParseContractFromVersion(contract)
	if err != nil {
		t.Fatal(err)
	}
	b, err := secrets.NewBundle(secrets.NewFixedClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)), vc)
	if err != nil {
		t.Fatal(err)
	}
	e := base64.StdEncoding.EncodeToString
	return map[string]string{
		"trustd-token": b.TrustdInfo.Token, "bootstrap-token": b.Secrets.BootstrapToken,
		"os-ca-crt": e(b.Certs.OS.Crt), "os-ca-key": e(b.Certs.OS.Key),
		"etcd-ca-crt": e(b.Certs.Etcd.Crt), "etcd-ca-key": e(b.Certs.Etcd.Key),
		"cluster-id": b.Cluster.ID, "cluster-secret": b.Cluster.Secret,
		"secretbox-secret": b.Secrets.SecretboxEncryptionSecret,
		"k8s-ca-crt":       string(b.Certs.K8s.Crt), "k8s-ca-key": string(b.Certs.K8s.Key),
		"aggregator-ca-crt": string(b.Certs.K8sAggregator.Crt), "aggregator-ca-key": string(b.Certs.K8sAggregator.Key),
		"service-account-key": string(b.Certs.K8sServiceAccount.Key),
	}
}

var placeholder = regexp.MustCompile(`(?m)^( *)(.*?)<([a-z0-9-]+)>`)

// fillPlaceholders replaces each <name> of a base template by its value, the further lines of a
// multi-line value indented as the placeholder's line is.
func fillPlaceholders(t *testing.T, text string, material map[string]string) string {
	t.Helper()
	return placeholder.ReplaceAllStringFunc(text, func(s string) string {
		g := placeholder.FindStringSubmatch(s)
		v, ok := material[g[3]]
		if !ok {
			t.Fatalf("no value for the placeholder <%s>", g[3])
		}
		return g[1] + g[2] + strings.ReplaceAll(strings.TrimRight(v, "\n"), "\n", "\n"+g[1])
	})
}

// maskValues puts every filled value of the output back as <name>, at whatever indentation it was
// written. A value that survives in another form fails the test with its name and line only, so
// that no failure prints it and no expected file is written with it.
func maskValues(t *testing.T, out string, values map[string]string) string {
	t.Helper()
	names := slices.Sorted(maps.Keys(values))
	// Longest first, so that a value inside another does not break the longer one.
	slices.SortStableFunc(names, func(a, b string) int { return len(values[b]) - len(values[a]) })
	for _, name := range names {
		out = maskValue(out, name, values[name])
	}
	const piece = 16
	for n, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "-----BEGIN") {
			t.Fatalf("line %d of the output holds a PEM block no placeholder covers; not printed", n+1)
		}
		for name, v := range values {
			for _, part := range strings.Split(v, "\n") {
				if part == "" {
					continue
				}
				size := min(piece, len(part))
				for i := 0; i+size <= len(part); i++ {
					if strings.Contains(line, part[i:i+size]) {
						t.Fatalf("line %d of the output holds part of <%s> in a changed form; not printed", n+1, name)
					}
				}
			}
		}
	}
	return out
}

// maskValue puts one filled value back as <name>. A multi-line value is the content of a block
// scalar, so it is put back only where every line has the first line's indentation: a line written
// deeper changes the bytes a machine receives.
func maskValue(out, name, value string) string {
	want := strings.Split(strings.TrimRight(value, "\n"), "\n")
	mask := "<" + name + ">"
	if len(want) == 1 {
		return strings.ReplaceAll(out, want[0], mask)
	}
	lines := strings.Split(out, "\n")
	var masked []string
	for i := 0; i < len(lines); i++ {
		indent, ok := strings.CutSuffix(lines[i], want[0])
		if ok && strings.Trim(indent, " ") == "" && i+len(want) <= len(lines) &&
			slices.EqualFunc(lines[i:i+len(want)], want, func(got, w string) bool { return got == indent+w }) {
			masked = append(masked, indent+mask)
			i += len(want) - 1
			continue
		}
		masked = append(masked, lines[i])
	}
	return strings.Join(masked, "\n")
}

// The mask must not make two different byte streams compare equal.
func TestMaskValue(t *testing.T) {
	const value = "-----BEGIN X-----\nabc\n-----END X-----\n"
	const block = "k: |\n  -----BEGIN X-----\n  abc\n  -----END X-----\n"
	const deeper = "k: |\n  -----BEGIN X-----\n   abc\n  -----END X-----\n"
	for _, c := range []struct{ name, in, want string }{
		{"a block scalar", block, "k: |\n  <v>\n"},
		{"two blocks at two indentations", block + "  j: |\n    -----BEGIN X-----\n    abc\n    -----END X-----\n",
			"k: |\n  <v>\n  j: |\n    <v>\n"},
		{"a line indented deeper than the first", deeper, deeper},
		{"a first line indented deeper than the rest, beside a whole block",
			block + "  j: |\n    -----BEGIN X-----\n  abc\n  -----END X-----\n",
			"k: |\n  <v>\n  j: |\n    -----BEGIN X-----\n  abc\n  -----END X-----\n"},
	} {
		if got := maskValue(c.in, "v", value); got != c.want {
			t.Errorf("%s: masked to %q, want %q", c.name, got, c.want)
		}
	}
}

// lineDiff lists the lines that differ, by a longest common subsequence: "expected n" is line n of
// the committed file, "rendered n" line n of this run's output.
func lineDiff(want, got string) string {
	a, b := strings.Split(want, "\n"), strings.Split(got, "\n")
	// common[i][j] is the length of the common subsequence of a[i:] and b[j:].
	common := make([][]int, len(a)+1)
	for i := range common {
		common[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				common[i][j] = common[i+1][j+1] + 1
			} else {
				common[i][j] = max(common[i+1][j], common[i][j+1])
			}
		}
	}
	var d strings.Builder
	for i, j := 0, 0; i < len(a) || j < len(b); {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			i, j = i+1, j+1
		case i < len(a) && (j == len(b) || common[i+1][j] >= common[i][j+1]):
			fmt.Fprintf(&d, "  expected %4d: %s\n", i+1, a[i])
			i++
		default:
			fmt.Fprintf(&d, "  rendered %4d: %s\n", j+1, b[j])
			j++
		}
	}
	return d.String()
}
