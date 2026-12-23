package compile

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// The pinned machinery checks the content of a secret field: it refuses a stand-in where a PEM
// block or a key stands. Validation of the trace and flip passes therefore restores the value of
// every schema-secret reference in memory (compilation.md §8.1). The control shows the stand-in
// composition of the same base is invalid, so the restore is what lets the base compile.
func TestCompileValidatesPassesWithSchemaSecretsRestored(t *testing.T) {
	base := source(t, string(generatedBase(t)), ingest.Declarations{}, nil)
	trace, _, _, _, err := traceAll([]Source{base})
	if err != nil {
		t.Fatal(err)
	}
	tm, err := Compose(trace[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	var e *Error
	if err := tm.Validate(ModeMetal); !errors.As(err, &e) || e.Rule != RuleInvalid {
		t.Fatalf("control: the stand-in composition: got %v, want an invalid verdict", err)
	}
	if _, err := Compile(Input{Base: base, Mode: ModeMetal, Contract: testContract}); err != nil {
		t.Fatalf("the generated base: %v", err)
	}
}

// The other tests compile a base with five v1.14 documents left out, so their v1alpha1 fragments
// stay valid. This one compiles the whole generated stream, no document left out, and so reaches
// the case the restore is for: the PEM and key content checks of every document, KubeNodeConfig and
// the rest included.
func TestCompileTheFullGeneratedStream(t *testing.T) {
	text := string(generatedStream(t))
	for _, kind := range []string{"KubeNodeConfig", "KubePrismConfig", "KubeNetworkConfig", "KubeFlannelCNIConfig", "ResolverConfig"} {
		if !strings.Contains(text, "kind: "+kind) {
			t.Fatalf("control: the generated stream holds no %s document", kind)
		}
	}
	c, err := Compile(Input{Base: source(t, text, ingest.Declarations{}, nil), Mode: ModeMetal, Contract: testContract})
	if err != nil {
		t.Fatalf("the full generated stream: %v", err)
	}
	if v, err := c.KubernetesVersion("v1.14"); err != nil || v == "" {
		t.Fatalf("its Kubernetes version: %q, %v", v, err)
	}
}

// On a base that holds a KubeNodeConfig document, node labels belong to that document: a v1alpha1
// machine.nodeLabels fragment is refused, and a KubeNodeConfig fragment with the same labels is
// composed and validates (ginsys/bronzeward#712).
func TestCompileNodeLabelsGoThroughKubeNodeConfig(t *testing.T) {
	base := source(t, string(generatedStream(t)), ingest.Declarations{}, nil)
	in := func(frag string) Input {
		return Input{Base: base, Fragments: []Source{source(t, frag, ingest.Declarations{}, nil)}, Mode: ModeMetal, Contract: testContract}
	}
	_, err := Compile(in("machine:\n  nodeLabels:\n    node.example.test/pool: workers\n"))
	var e *Error
	if !errors.As(err, &e) || e.Rule != RuleInvalid {
		t.Fatalf("a v1alpha1 nodeLabels fragment: got %v, want an invalid verdict", err)
	}
	if _, err := Compile(in("apiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels:\n  node.example.test/pool: workers\n")); err != nil {
		t.Fatalf("a KubeNodeConfig labels fragment: %v", err)
	}
}

// A leaf the operator marked, outside the schema-secret fields, keeps its stand-in in the passes:
// an advertised subnet the machinery reads as a CIDR is refused as a fidelity failure, since the
// stand-in is not one.
func TestCompileStillRefusesAMarkedLeafWhoseStandInIsInvalid(t *testing.T) {
	text := string(generatedBase(t))
	in := func(f Source) Input {
		return Input{Base: source(t, text, ingest.Declarations{}, nil), Fragments: []Source{f}, Mode: ModeMetal, Contract: testContract}
	}
	literal := source(t, "cluster:\n  etcd:\n    advertisedSubnets:\n      - 10.0.0.0/8\n", ingest.Declarations{}, nil)
	if _, err := Compile(in(literal)); err != nil {
		t.Fatalf("control: the unmarked subnet: %v", err)
	}
	marked := source(t, "cluster:\n  etcd:\n    advertisedSubnets:\n      - !bwref app/subnet\n", strRef("app/subnet"),
		map[string]provider.Value{"app/subnet": value(t, provider.KindString, "10.0.0.0/8")})
	_, err := Compile(in(marked))
	var e *Error
	if !errors.As(err, &e) || e.Rule != RuleFidelity {
		t.Fatalf("the marked subnet: got %v, want a fidelity refusal", err)
	}
}

// The restored passes hold real secrets, so no text of theirs may leave. The pinned machinery does
// not quote the cluster secret that is not base64, so the value here stands in two places: a logging
// format, which is not a secret field and whose message quotes it, and by alias the machine token,
// which is one, so both passes restore the real value there. The message the compiler returns is
// redacted, and no rendering of the error holds the value. The anchor is at the field that is not
// secret: the tracer of an anchor at a secret field holds the real value, finds no quote of the
// stand-in an alias gives, and the message is withheld.
func TestCompileRestoredPassesNeverEchoASecret(t *testing.T) {
	// The anchor stands before the machine's token, the first one, which becomes its alias.
	text := regexp.MustCompile(`(?s)\A(.*?\nmachine:\n)(.*?\n\s*token: )\S+`).ReplaceAllString(string(generatedBase(t)),
		"${1}    logging:\n        destinations:\n            - endpoint: tcp://127.0.0.1:514\n              format: &s !bwref app/s\n${2}*s")
	base := source(t, text, strRef("app/s"), map[string]provider.Value{"app/s": value(t, provider.KindString, compileSecret)})
	_, err := Compile(Input{Base: base, Mode: ModeMetal, Contract: testContract})
	var e *Error
	if !errors.As(err, &e) || e.Rule != RuleInvalid {
		t.Fatalf("got %v, want an invalid verdict", err)
	}
	if !strings.Contains(e.Message, "unknown logging format") || !strings.Contains(e.Message, "<redacted:app/s@1>") {
		t.Errorf("the message %q is neither the machinery's nor redacted", e.Message)
	}
	for _, rendered := range []string{
		err.Error(), fmt.Sprintf("%v", err), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err),
		fmt.Sprintf("%q", e.Message), strings.Join(e.Paths, " "), e.Input, string(e.Rule),
	} {
		if shows(rendered, compileSecret) {
			t.Errorf("a rendering holds the secret: %q", rendered)
		}
	}
}

// A restored secret too short to hold a stand-in's id marks no quote, and its real and its trace
// message are then the same text. The message is withheld, since neither the quote check nor the
// six-byte floor of the value check could find the value in it.
func TestCompileRestoredShortSecretWithholdsTheMessage(t *testing.T) {
	const short = "qz9!"
	text := regexp.MustCompile(`(?m)^(\s*clusterSecret: )\S+`).ReplaceAllString(string(generatedBase(t)), "${1}"+short)
	_, err := Compile(Input{Base: source(t, text, ingest.Declarations{}, nil), Mode: ModeMetal, Contract: testContract})
	var e *Error
	if !errors.As(err, &e) || e.Rule != RuleInvalid {
		t.Fatalf("got %v, want an invalid verdict", err)
	}
	if !strings.HasPrefix(e.Message, "<withheld:") {
		t.Errorf("the message %q is not withheld", e.Message)
	}
	for _, rendered := range []string{
		err.Error(), fmt.Sprintf("%v", err), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err),
		fmt.Sprintf("%q", e.Message), strings.Join(e.Paths, " "), e.Input, string(e.Rule),
	} {
		if shows(rendered, short) {
			t.Errorf("a rendering holds the secret: %q", rendered)
		}
	}
}

// An alias restores the real value at its own path, with no tracer of its own: an alias of a scalar
// reference that stands at a schema-secret field holds the secret in both passes whatever the
// anchor's stand-in is. A secret that short is not found by the value check either, so the message is
// withheld.
func TestCompileRestoredShortSecretAtAnAliasWithholdsTheMessage(t *testing.T) {
	const short = "qz9!"
	text := string(generatedBase(t))
	text = regexp.MustCompile(`(?m)^(\s*clusterID: )\S+`).ReplaceAllString(text, "${1}&s !bwref app/s")
	text = regexp.MustCompile(`(?m)^(\s*clusterSecret: )\S+`).ReplaceAllString(text, "${1}*s")
	base := source(t, text, strRef("app/s"), map[string]provider.Value{"app/s": value(t, provider.KindString, short)})
	_, err := Compile(Input{Base: base, Mode: ModeMetal, Contract: testContract})
	var e *Error
	if !errors.As(err, &e) || e.Rule != RuleInvalid {
		t.Fatalf("got %v, want an invalid verdict", err)
	}
	if !strings.HasPrefix(e.Message, "<withheld:") {
		t.Errorf("the message %q is not withheld", e.Message)
	}
	for _, rendered := range []string{
		err.Error(), fmt.Sprintf("%v", err), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err),
		fmt.Sprintf("%q", e.Message), strings.Join(e.Paths, " "), e.Input, string(e.Rule),
	} {
		if shows(rendered, short) {
			t.Errorf("a rendering holds the secret: %q", rendered)
		}
	}
}

// The value check of a message ignores an integer, whatever its length, and no tracer stands at an
// alias: an INTEGER reference at an alias of a schema secret holds its real value in both passes
// and the message would quote it, so the message is withheld even at eight digits.
func TestCompileRestoredIntegerAtAnAliasWithholdsTheMessage(t *testing.T) {
	const digits = "12345678"
	text := string(generatedBase(t))
	text = regexp.MustCompile(`(?m)^(\s*clusterID: )\S+`).ReplaceAllString(text, "${1}&s !bwref app/s")
	text = regexp.MustCompile(`(?m)^(\s*clusterSecret: )\S+`).ReplaceAllString(text, "${1}*s")
	decl := ingest.Declarations{References: map[string]ingest.Reference{"app/s": {Kind: provider.KindInteger, Version: 1}}}
	base := source(t, text, decl, map[string]provider.Value{"app/s": value(t, provider.KindInteger, 12345678)})
	_, err := Compile(Input{Base: base, Mode: ModeMetal, Contract: testContract})
	var e *Error
	if !errors.As(err, &e) || e.Rule != RuleInvalid {
		t.Fatalf("got %v, want an invalid verdict", err)
	}
	if !strings.HasPrefix(e.Message, "<withheld:") {
		t.Errorf("the message %q is not withheld", e.Message)
	}
	for _, rendered := range []string{
		err.Error(), fmt.Sprintf("%v", err), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err),
		fmt.Sprintf("%q", e.Message), strings.Join(e.Paths, " "), e.Input, string(e.Rule),
	} {
		if shows(rendered, digits) {
			t.Errorf("a rendering holds the secret: %q", rendered)
		}
	}
}

// A restored secret whose lines are all too short for the id is headless, but its value is not short:
// the value check can find the whole value, so the message keeps its diagnostic, as it does for any
// secret of six bytes or more. The pinned machinery does not quote the value here; TestRedactMessage
// holds the redaction of a copy of such a value.
func TestCompileRestoredLongMultilineSecretKeepsTheDiagnostic(t *testing.T) {
	const multi = "ab\ncd\nef"
	text := regexp.MustCompile(`(?m)^(\s*clusterSecret: )\S+`).ReplaceAllString(string(generatedBase(t)), `${1}"ab\ncd\nef"`)
	_, err := Compile(Input{Base: source(t, text, ingest.Declarations{}, nil), Mode: ModeMetal, Contract: testContract})
	var e *Error
	if !errors.As(err, &e) || e.Rule != RuleInvalid {
		t.Fatalf("got %v, want an invalid verdict", err)
	}
	if strings.HasPrefix(e.Message, "<withheld:") || !strings.Contains(e.Message, "invalid clusterSecret") {
		t.Errorf("the message %q is withheld or not the machinery's", e.Message)
	}
	for _, rendered := range []string{
		err.Error(), fmt.Sprintf("%v", err), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err),
		fmt.Sprintf("%q", e.Message), strings.Join(e.Paths, " "), e.Input, string(e.Rule),
	} {
		if shows(rendered, multi) {
			t.Errorf("a rendering holds the secret: %q", rendered)
		}
	}
}
