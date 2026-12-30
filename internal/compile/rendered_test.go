package compile

import (
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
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
// (compilation.md §10.2). The compared form is the materialized one, which publication stores,
// against the expected file with its placeholders filled by the run's values.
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
	read := func(t *testing.T, name string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	var file struct {
		Cases []renderedCase `yaml:"cases"`
	}
	dec := yaml.NewDecoder(strings.NewReader(read(t, "cases.yaml")))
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
				Base: source(t, fillPlaceholders(t, read(t, c.Base), material), ingest.Declarations{}, nil)}
			filled := maps.Clone(material)
			for _, f := range c.Fragments {
				values := map[string]provider.Value{}
				for name, ref := range f.Declarations.References {
					// A reference must not take a generated value's placeholder, and the
					// placeholder stands for the value as written only, not an encoding of it.
					if _, taken := material[name]; taken || ref.Encoding != "" {
						t.Fatalf("cases.yaml: the reference %s takes a placeholder's name or declares an encoding", name)
					}
					// The mask of an empty value would take every position of the output.
					if c.Values[name] == "" {
						t.Fatalf("cases.yaml gives the reference %s no value", name)
					}
					values[name] = value(t, ref.Kind, c.Values[name])
					filled[name] = c.Values[name]
				}
				in.Fragments = append(in.Fragments, source(t, read(t, f.File), f.Declarations, values))
			}
			got := string(compiled(t, in).m.bytes())

			path := filepath.Join(dir, "expected", c.Name+".yaml")
			if *updateRendered {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(maskValues(t, got, filled)), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("%v: write it with `mise run rendered-data`", err)
			}
			if !sameRendered(t, string(want), got, filled) {
				t.Errorf("case %s: the rendered configuration differs from internal/compile/%s\n%s"+
					"If the change is wanted, run `mise run rendered-data` and commit the difference.",
					c.Name, path, difference(t, string(want), got, filled))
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
		// v1.15 holds the etcd CA in a document of its own, as PEM.
		"etcd-ca-pem-crt": string(b.Certs.Etcd.Crt), "etcd-ca-pem-key": string(b.Certs.Etcd.Key),
		"cluster-id": b.Cluster.ID, "cluster-secret": b.Cluster.Secret,
		"secretbox-secret": b.Secrets.SecretboxEncryptionSecret,
		"k8s-ca-crt":       string(b.Certs.K8s.Crt), "k8s-ca-key": string(b.Certs.K8s.Key),
		"aggregator-ca-crt": string(b.Certs.K8sAggregator.Crt), "aggregator-ca-key": string(b.Certs.K8sAggregator.Key),
		"service-account-key": string(b.Certs.K8sServiceAccount.Key),
	}
}

// A placeholder is a generated value's name, or a reference's (the grammar of §5.1), in brackets.
var placeholder = regexp.MustCompile(`<([a-z0-9/-]+)>`)

// fillPlaceholders replaces each <name> of a base template or an expected file by its value, the
// further lines of a multi-line value indented as the placeholder's line is.
func fillPlaceholders(t *testing.T, text string, values map[string]string) string {
	t.Helper()
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		indent := line[:len(line)-len(strings.TrimLeft(line, " "))]
		lines[i] = placeholder.ReplaceAllStringFunc(line, func(s string) string {
			v, ok := values[s[1:len(s)-1]]
			if !ok {
				t.Fatalf("no value for the placeholder %s", s)
			}
			return strings.ReplaceAll(strings.TrimRight(v, "\n"), "\n", "\n"+indent)
		})
	}
	return strings.Join(lines, "\n")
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
	if found := survivor(out, values); found != "" {
		t.Fatal(found)
	}
	return out
}

// survivor says where the masked output still holds a value, by line and name only, so that
// nothing prints the value; "" where it holds none.
func survivor(out string, values map[string]string) string {
	for n, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "-----BEGIN") {
			return fmt.Sprintf("line %d of the output holds a PEM block no placeholder covers; not printed", n+1)
		}
		if name := heldValue(line, values); name != "" {
			return fmt.Sprintf("line %d of the output holds part of <%s> in a changed form; not printed", n+1, name)
		}
	}
	// An escape keeps a value out of every line's bytes, so the keys and values are read as well.
	line, name, err := heldYAML(out, values)
	switch {
	case name != "":
		return fmt.Sprintf("line %d of the output holds part of <%s> in a changed form; not printed", line, name)
	case err != nil:
		return "the output does not read as YAML, so it cannot be checked; not printed"
	}
	return ""
}

// heldYAML is the line of the first key or value of the YAML stream that holds part of a value,
// and the value's name; "" where none does. The error is the stream's, where it does not read.
func heldYAML(stream string, values map[string]string) (int, string, error) {
	dec := yaml.NewDecoder(strings.NewReader(stream))
	for {
		var doc yaml.Node
		if err := dec.Decode(&doc); errors.Is(err, io.EOF) {
			return 0, "", nil
		} else if err != nil {
			return 0, "", err
		}
		if line, name := heldScalar(&doc, values); name != "" {
			return line, name, nil
		}
	}
}

// heldScalar is heldYAML for one node. A scalar is read as written, decoded where it is binary,
// and as a stream of its own where it is a block of lines, as an inline manifest is.
func heldScalar(n *yaml.Node, values map[string]string) (int, string) {
	if n.Kind == yaml.ScalarNode {
		text := n.Value
		if n.Tag == "!!binary" && n.Decode(&text) != nil {
			text = n.Value
		}
		name := heldValue(text, values)
		if name == "" && strings.Contains(text, "\n") {
			// Most blocks are certificates or scripts, so one that does not read as YAML is left
			// to the byte check above: an escape inside a broken embedded document goes unseen.
			_, name, _ = heldYAML(text, values)
		}
		return n.Line, name
	}
	for _, c := range n.Content {
		if line, name := heldScalar(c, values); name != "" {
			return line, name
		}
	}
	return 0, ""
}

// heldValue names a value of which text holds a 16-character piece, or the whole of a shorter
// line of it; "" where there is none.
func heldValue(text string, values map[string]string) string {
	const piece = 16
	for name, v := range values {
		for _, part := range strings.Split(v, "\n") {
			if part == "" {
				continue
			}
			size := min(piece, len(part))
			for i := 0; i+size <= len(part); i++ {
				if strings.Contains(text, part[i:i+size]) {
					return name
				}
			}
		}
	}
	return ""
}

// A value an escape breaks up is in no line's bytes, and a reader of the file still gets it: it is
// found in the keys and values as YAML reads them.
func TestSurvivor(t *testing.T) {
	const value = "synthetic-value-0123456789-abcdefghijklmnop"
	var escaped strings.Builder
	for i := range len(value) {
		if i%12 == 0 {
			fmt.Fprintf(&escaped, `\x%02x`, value[i])
			continue
		}
		escaped.WriteByte(value[i])
	}
	values := map[string]string{"v": value}
	for name, c := range map[string]struct {
		out  string
		line int // 0 where nothing survives
	}{
		"masked":                              {"k: <v>\nj: |\n  <v>\n", 0},
		"a value written with escapes":        {"a: 1\nk: \"" + escaped.String() + "\"\n", 2},
		"a key written with escapes":          {"\"" + escaped.String() + "\": 1\n", 1},
		"a sequence item in a later document": {"a: 1\n---\n- \"" + escaped.String() + "\"\n", 3},
		"escaped inside an embedded document": {"a: 1\nk: |\n  j: \"" + escaped.String() + "\"\n", 2},
		"a binary scalar":                     {"k: !!binary " + base64.StdEncoding.EncodeToString([]byte(value)) + "\n", 1},
		"text that is no YAML":                {"k: |\n  a: b: c\n  [\n", 0},
	} {
		got := survivor(c.out, values)
		want := ""
		if c.line > 0 {
			want = fmt.Sprintf("line %d of the output holds part of <v> in a changed form; not printed", c.line)
		}
		if got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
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

// sameRendered reports whether got is, byte for byte, the expected file with its placeholders
// filled by the run's values. It reads no mask, so no fault of the mask can hide a change.
func sameRendered(t *testing.T, want, got string, values map[string]string) bool {
	t.Helper()
	return got == fillPlaceholders(t, want, values)
}

// difference says how two outputs that sameRendered denied differ: the line at which the bytes
// first part, and the changed lines of the masked texts, which may not show that one.
func difference(t *testing.T, want, got string, values map[string]string) string {
	t.Helper()
	// Both sides are masked: an expected file may hold a value that was written into it by hand.
	d := lineDiff(maskValues(t, want, values), maskValues(t, got, values))
	if d == "" {
		d = "  only in how a filled value is written\n"
	}
	a, b := strings.Split(fillPlaceholders(t, want, values), "\n"), strings.Split(got, "\n")
	n := 0
	for n < min(len(a), len(b)) && a[n] == b[n] {
		n++
	}
	return fmt.Sprintf("  the bytes first differ at rendered line %d\n%s", n+1, d)
}

// The compared bytes are the output's own: what a mask would take for the same is not the same.
func TestSameRendered(t *testing.T) {
	values := map[string]string{"v": "one\ntwo\n", "app/token": "synthetic"}
	const want = "k: |\n  <v>\nt: <app/token> <app/token>\n"
	for _, c := range []struct {
		name, got string
		same      bool
	}{
		{"the values as written", "k: |\n  one\n  two\nt: synthetic synthetic\n", true},
		{"a literal placeholder where a value stood", "k: |\n  one\n  two\nt: <app/token> synthetic\n", false},
		{"a line indented deeper than the first", "k: |\n  one\n   two\nt: synthetic synthetic\n", false},
		{"a first line indented deeper than the rest", "k: |\n    one\n  two\nt: synthetic synthetic\n", false},
	} {
		if same := sameRendered(t, want, c.got, values); same != c.same {
			t.Errorf("%s: same %v, want %v", c.name, same, c.same)
		}
	}
	// Masked texts that agree give no changed line, and the failure still prints no value.
	got := difference(t, want, "k: |\n  one\n  two\nt: <app/token> synthetic\n", values)
	if got != "  the bytes first differ at rendered line 4\n  only in how a filled value is written\n" {
		t.Errorf("a difference the mask removes is described as %q", got)
	}
	// An expected file that holds a value as written is masked before its lines are printed.
	got = difference(t, "t: synthetic\nu: 1\n", "t: <app/token>\nu: 2\n", values)
	if strings.Contains(got, "synthetic") {
		t.Errorf("a value an expected file holds is printed: %q", got)
	}
	// Beside a line the masked texts do show, the earlier one they do not is still named.
	got = difference(t, want+"u: 1\n", "k: |\n  one\n  two\nt: <app/token> synthetic\nu: 2\n", values)
	if got != "  the bytes first differ at rendered line 4\n  expected    4: u: 1\n  rendered    4: u: 2\n" {
		t.Errorf("a difference the mask removes beside one it shows is described as %q", got)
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
