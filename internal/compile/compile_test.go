package compile

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/cryptotest"
	"time"

	"github.com/siderolabs/crypto/x509"
	coreconfig "github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/config/configpatcher"
	"github.com/siderolabs/talos/pkg/machinery/config/container"
	"github.com/siderolabs/talos/pkg/machinery/config/encoder"
	"github.com/siderolabs/talos/pkg/machinery/config/generate"
	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"github.com/siderolabs/talos/pkg/machinery/config/machine"
	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// compileSecret is a synthetic value, used nowhere else.
const compileSecret = "compile-test-secret-7a3c"

// testContract is the Talos contract the tests compile for and generate their fixtures with, so a
// library newer than it writes no fixture that its nodes could not decode.
const testContract = "v1.14"

// shows is whether a rendering holds s as text, as hex or as the decimal bytes fmt prints for a
// []byte it reaches by reflection.
func shows(rendered, s string) bool {
	return strings.Contains(rendered, s) || strings.Contains(rendered, fmt.Sprintf("%x", s)) ||
		strings.Contains(rendered, strings.Trim(fmt.Sprint([]byte(s)), "[]"))
}

// serviceAccountKey is the RSA 4096 key of every generatedConfig, made once for the test process.
// Talos makes one for each secrets bundle of testContract, which was 89% of the processor time of
// this package's tests (ginsys/bronzeward#1843).
var serviceAccountKey []byte

// seededServiceAccountKey makes that key from a fixed seed, as PEM.
func seededServiceAccountKey(t *testing.T) []byte {
	t.Helper()
	cryptotest.SetGlobalRandom(t, 1)
	k, err := x509.NewRSAKey()
	if err != nil {
		t.Fatal(err)
	}
	return k.KeyPEM
}

// generatedConfig is the machinery's own controlplane configuration for a fresh cluster. Its
// material is the same on every call and every run: the ingest guard scans every scalar for the
// short stand-ins these tests plant, so a random id, key or certificate that held one would fail a
// test on a rare run. The seed fixes the randomness and the clock fixes the certificate dates.
// Tests that call this must not run in parallel (SetGlobalRandom is process-wide).
func generatedConfig(t *testing.T) coreconfig.Provider {
	t.Helper()
	// Before the seed below, so that the first call and every later one read the same random bytes.
	if serviceAccountKey == nil {
		serviceAccountKey = seededServiceAccountKey(t)
	}
	cryptotest.SetGlobalRandom(t, 1)
	vc, err := coreconfig.ParseContractFromVersion(testContract)
	if err != nil {
		t.Fatal(err)
	}
	// An ECDSA service account key costs little, and the shared RSA one replaces it.
	bundle, err := secrets.NewBundle(secrets.NewFixedClock(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)), vc,
		secrets.WithECDSAServiceAccountKey())
	if err != nil {
		t.Fatal(err)
	}
	bundle.Certs.K8sServiceAccount = &x509.PEMEncodedKey{Key: slices.Clone(serviceAccountKey)}
	in, err := generate.NewInput("compile-test", "https://192.0.2.20:6443", "1.37.1",
		generate.WithInstallDisk("/dev/sda"), generate.WithSecretsBundle(bundle), generate.WithVersionContract(vc))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := in.Config(machine.TypeControlPlane)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// generatedStream is the whole generated controlplane stream, every document the machinery wrote.
func generatedStream(t *testing.T) []byte {
	t.Helper()
	b, err := generatedConfig(t).EncodeBytes(encoder.WithComments(encoder.CommentsAll))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// generatedBase is a freshly generated controlplane configuration, as the operator would import
// it, with the install disk talosctl gen config sets by default.
func generatedBase(t *testing.T) []byte {
	t.Helper()
	cfg := generatedConfig(t)
	// v1.14 moved the node labels, the KubePrism port, the cluster network, the Flannel settings and
	// the host DNS resolver into documents of their own, and validation refuses a v1alpha1 field a
	// present document owns. The fragments of these tests set those v1alpha1 fields, so the base
	// leaves those documents out (a v1.14 operator fragment that sets such a field beside its
	// document is refused by validation: the PR's stated limitation).
	var keep []config.Document
	for _, d := range cfg.Documents() {
		switch d.Kind() {
		case "KubeNodeConfig", "KubePrismConfig", "KubeNetworkConfig", "KubeFlannelCNIConfig", "ResolverConfig":
		default:
			keep = append(keep, d)
		}
	}
	trimmed, err := container.New(keep...)
	if err != nil {
		t.Fatal(err)
	}
	b, err := trimmed.EncodeBytes(encoder.WithComments(encoder.CommentsAll))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// resolved ingests text as bronzeward does (schema secrets extracted, marks applied), stores
// each extracted value beside the given ones, and resolves the result.
func resolved(t *testing.T, text string, decl ingest.Declarations, values map[string]provider.Value, marks ...string) ingest.Resolved {
	t.Helper()
	s := source(t, text, decl, values, marks...)
	r, err := ingest.Resolve(s.Text, s.Values)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// source ingests text as resolved does and gives the composition input: the sanitized text, its
// revision and digest, and every value it references.
func source(t *testing.T, text string, decl ingest.Declarations, values map[string]provider.Value, marks ...string) Source {
	t.Helper()
	u, err := ingest.Read(strings.NewReader(text), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	req := ingest.Request{Input: u, Declarations: decl}
	for _, m := range marks {
		p, err := ingest.ParsePath(m)
		if err != nil {
			t.Fatal(err)
		}
		req.Marks = append(req.Marks, p)
	}
	c, err := ingest.Extract(req)
	if err != nil {
		t.Fatal(err)
	}
	all := maps.Clone(values)
	if all == nil {
		all = map[string]provider.Value{}
	}
	s, err := c.Commit(context.Background(), func(_ context.Context, name string, v provider.Value) error {
		all[name] = v
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(text))
	return Source{Revision: "rev-" + hex.EncodeToString(sum[:4]), Digest: hex.EncodeToString(sum[:]), Text: s, Values: all}
}

func value(t *testing.T, k provider.Kind, v any) provider.Value {
	t.Helper()
	val, err := provider.NewValue(k, v)
	if err != nil {
		t.Fatal(err)
	}
	return val
}

func strRef(name string) ingest.Declarations {
	return ingest.Declarations{References: map[string]ingest.Reference{name: {Kind: provider.KindString, Version: 1}}}
}

// native is talosctl's composition of literal inputs (machineconfig patch: LoadPatch, Apply,
// Bytes), normalized as SR normalized it, by re-encoding the loaded configuration.
func native(t *testing.T, base []byte, fragments ...string) []byte {
	t.Helper()
	var patches []configpatcher.Patch
	for _, f := range fragments {
		p, err := configpatcher.LoadPatch([]byte(f))
		if err != nil {
			t.Fatal(err)
		}
		patches = append(patches, p)
	}
	out, err := configpatcher.Apply(configpatcher.WithBytes(base), patches)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := out.Config()
	if err != nil {
		t.Fatal(err)
	}
	b, err := cfg.EncodeBytes(encoder.WithComments(encoder.CommentsDisabled))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestComposeMatchesNativeComposition(t *testing.T) {
	base := generatedBase(t)
	literal := "machine:\n  nodeLabels:\n    team: " + compileSecret + "\n"
	tagged := "machine:\n  nodeLabels:\n    team: !bwref team\n"
	plain := "cluster:\n  network:\n    dnsDomain: compile.test\n"
	m, err := Compose(
		resolved(t, string(base), ingest.Declarations{}, nil),
		[]ingest.Resolved{
			resolved(t, tagged, strRef("team"), map[string]provider.Value{"team": value(t, provider.KindString, compileSecret)}),
			resolved(t, plain, ingest.Declarations{}, nil),
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := native(t, base, literal, plain)
	if !bytes.Equal(m.bytes(), want) {
		t.Fatalf("composition differs from native composition of the literal inputs")
	}
}

func TestComposeWithoutFragmentsReencodes(t *testing.T) {
	base := generatedBase(t)
	if !bytes.Contains(base, []byte("# ")) {
		t.Fatal("control: the generated base carries no comments")
	}
	m, err := Compose(resolved(t, string(base), ingest.Declarations{}, nil), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(m.bytes(), native(t, base, "machine: {}\n")) {
		t.Fatal("a base without fragments is not re-encoded as talosctl's normalized output")
	}
}

func TestComposeRejectsTypeMismatch(t *testing.T) {
	base := generatedBase(t)
	frag := "machine:\n  features:\n    kubePrism:\n      port: !bwref port\n"
	r := resolved(t, frag, strRef("port"), map[string]provider.Value{"port": value(t, provider.KindString, compileSecret)})
	ok := resolved(t, "machine:\n  nodeLabels:\n    a: b\n", ingest.Declarations{}, nil)
	_, err := Compose(resolved(t, string(base), ingest.Declarations{}, nil), []ingest.Resolved{ok, r})
	var e *Error
	if !errors.As(err, &e) || e.Rule != RuleRejected || e.Input != "fragment[1]" {
		t.Fatalf("got %v, want a rejection of fragment[1]", err)
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		if s := fmt.Sprintf(verb, err); strings.Contains(s, compileSecret) || strings.Contains(s, "cannot") {
			t.Fatalf("%s renders the machinery's message: %s", verb, s)
		}
	}
}

func TestComposeRejectsAnUnloadableBase(t *testing.T) {
	r := resolved(t, "machine:\n  features:\n    kubePrism:\n      port: !bwref port\n", strRef("port"),
		map[string]provider.Value{"port": value(t, provider.KindString, compileSecret)})
	_, err := Compose(r, nil)
	var e *Error
	if !errors.As(err, &e) || e.Rule != RuleRejected || e.Input != "base" {
		t.Fatalf("got %v, want a rejection of the base", err)
	}
	if strings.Contains(fmt.Sprintf("%#v", err), compileSecret) {
		t.Fatal("the error renders the value")
	}
}

// A reference's text written as !!binary is no reference and holds no secret, so a library save takes
// it (persistence-api.md §3.1.3); composition reads the string it encodes and refuses it (§5.5).
func TestComposeRefusesReservedTextWrittenBinary(t *testing.T) {
	base := resolved(t, string(generatedBase(t)), ingest.Declarations{}, nil)
	frag := resolved(t, "machine:\n  nodeLabels:\n    team: !!binary IWJ3cmVmIHJlZ2lzdHJ5L3Bhc3M=\n", ingest.Declarations{}, nil)
	_, err := Compose(base, []ingest.Resolved{frag})
	var e *Error
	if !errors.As(err, &e) || e.Rule != RuleReservedText {
		t.Fatalf("got %v, want reserved-text", err)
	}
}

func TestComposeRefusesReservedTextInOutput(t *testing.T) {
	base := generatedBase(t)
	tagged := "machine:\n  nodeLabels:\n    team: !bwref team\n"
	for _, tc := range []struct {
		name  string
		frag  string
		decl  ingest.Declarations
		value provider.Value
		want  []string
	}{
		{"value", tagged, strRef("team"), value(t, provider.KindString, "x-!bwref-y"), []string{"doc[0]"}},
		{"key", "machine:\n  nodeLabels: !bwref labels\n",
			ingest.Declarations{References: map[string]ingest.Reference{"labels": {Kind: provider.KindMapping, Version: 1}}},
			value(t, provider.KindMapping, map[string]string{"!bwref-k": "v"}), []string{"doc[0]"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name := "team"
			if tc.name == "key" {
				name = "labels"
			}
			r := resolved(t, tc.frag, tc.decl, map[string]provider.Value{name: tc.value})
			_, err := Compose(resolved(t, string(base), ingest.Declarations{}, nil), []ingest.Resolved{r})
			var e *Error
			if !errors.As(err, &e) || e.Rule != RuleReservedText || fmt.Sprint(e.Paths) != fmt.Sprint(tc.want) {
				t.Fatalf("got %v, want reserved-text at %v", err, tc.want)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	base := generatedBase(t)
	b := resolved(t, string(base), ingest.Declarations{}, nil)
	m, err := Compose(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Validate(ModeMetal); err != nil {
		t.Fatalf("a generated base does not validate in metal mode: %v", err)
	}
	frag := "cluster:\n  network:\n    dnsDomain: !bwref domain\n"
	bad, err := Compose(b, []ingest.Resolved{resolved(t, frag, strRef("domain"),
		map[string]provider.Value{"domain": value(t, provider.KindString, "compile not a domain 7a3c")})})
	if err != nil {
		t.Fatal(err)
	}
	err = bad.Validate(ModeMetal)
	var e *Error
	if !errors.As(err, &e) || e.Rule != RuleInvalid {
		t.Fatalf("got %v, want an invalid verdict", err)
	}
	if s := fmt.Sprintf("%#v", err); strings.Contains(s, "7a3c") {
		t.Fatalf("the verdict renders the machinery's message: %s", s)
	}
	// Validation is not strict: a warning, here the deprecation of machine.files (new in machinery
	// v1.14.5), does not refuse a publication (ginsys/bronzeward#712).
	warned, err := Compose(b, []ingest.Resolved{resolved(t,
		"machine:\n  files:\n    - content: compile test file\n      permissions: 0o644\n      path: /var/etc/compile-test.conf\n      op: create\n",
		ingest.Declarations{}, nil)})
	if err != nil {
		t.Fatal(err)
	}
	if err := warned.Validate(ModeMetal); err != nil {
		t.Fatalf("a deprecation warning refused the publication: %v", err)
	}
	// The node's mode decides: container mode requires kube DNS forwarded to the host.
	unforwarded, err := Compose(b, []ingest.Resolved{resolved(t,
		"machine:\n  features:\n    hostDNS:\n      enabled: true\n      forwardKubeDNSToHost: false\n", ingest.Declarations{}, nil)})
	if err != nil {
		t.Fatal(err)
	}
	if err := unforwarded.Validate(ModeMetal); err != nil {
		t.Fatalf("metal mode: %v", err)
	}
	if err := unforwarded.Validate(ModeContainer); !errors.As(err, &e) || e.Rule != RuleInvalid {
		t.Fatalf("container mode: got %v, want an invalid verdict", err)
	}
	if err := m.Validate(Mode("")); err == nil {
		t.Fatal("an unknown mode was accepted")
	}
	if err := (Materialized{}).Validate(ModeMetal); err == nil {
		t.Fatal("the zero Materialized was validated")
	}
}

func TestModeIsRuntimeMode(t *testing.T) {
	for _, tc := range []struct {
		m                  Mode
		install, container bool
	}{
		{ModeMetal, true, false},
		{ModeContainer, false, true},
		{ModeCloud, false, false},
	} {
		if tc.m.String() != string(tc.m) || tc.m.RequiresInstall() != tc.install || tc.m.InContainer() != tc.container {
			t.Errorf("%s: install %v container %v", tc.m, tc.m.RequiresInstall(), tc.m.InContainer())
		}
	}
	if _, err := ParseMode("docker"); err == nil {
		t.Fatal("an unknown mode parsed")
	}
	if m, err := ParseMode("container"); err != nil || m != ModeContainer {
		t.Fatalf("container: %v %v", m, err)
	}
}

func TestMaterializedNeverRenders(t *testing.T) {
	r := resolved(t, "machine:\n  nodeLabels:\n    team: !bwref team\n", strRef("team"),
		map[string]provider.Value{"team": value(t, provider.KindString, compileSecret)})
	m, err := Compose(resolved(t, string(generatedBase(t)), ingest.Declarations{}, nil), []ingest.Resolved{r})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(m.bytes(), []byte(compileSecret)) {
		t.Fatal("control: the composition does not hold the value")
	}
	holder := struct{ M Materialized }{m}
	hidden := struct{ m Materialized }{m} // printed by reflection, past the placeholder
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		for _, x := range []any{m, &m, holder, hidden} {
			if s := fmt.Sprintf(verb, x); shows(s, compileSecret) || shows(s, "team") {
				t.Fatalf("%s renders the composition: %s", verb, s)
			}
		}
	}
	if _, err := json.Marshal(m); err == nil {
		t.Fatal("json marshalled the composition")
	}
	if _, err := yaml.Marshal(m); err == nil {
		t.Fatal("yaml marshalled the composition")
	}
	if _, err := m.MarshalText(); err == nil {
		t.Fatal("text marshalled the composition")
	}
}
