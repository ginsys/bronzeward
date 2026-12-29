package ingest

import (
	"runtime"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/provider"
)

const (
	ruleTooLarge = Rule("text-too-large")
	ruleTooDeep  = Rule("text-too-deep")

	// sizeMarker stands in the part a text repeats, so a refusal that quotes the text shows it.
	sizeMarker = "qzx-repeated-part"
)

// expanding is a short text that writes out to about a thousand times its repeated part.
func expanding(part string) string {
	ten := func(name string) string { return "[" + strings.Repeat("*"+name+", ", 9) + "*" + name + "]" }
	return "machine:\n  kubelet:\n    extraConfig:\n      a: &a " + part + "\n      b: &b " + ten("a") +
		"\n      c: &c " + ten("b") + "\n      d: " + ten("c") + "\n"
}

// twice is a text of one long value and one alias of it, which counts 2*n+16: the keys machine, env,
// a and b, one for each of the four entries, and the value twice.
func twice(n int) string {
	return "machine:\n  env:\n    a: &a " + strings.Repeat("x", n) + "\n    b: *a\n"
}

// nested is a configuration whose deepest mapping stands levels deep: the top, machine, kubelet and
// the mappings of extraConfig.
func nested(levels int) string {
	return "machine:\n  kubelet:\n    extraConfig: " + deepMapping(levels-3) + "\n"
}

func deepMapping(n int) string { return strings.Repeat("{a: ", n) + "1" + strings.Repeat("}", n) }

// aliasedDeep places an anchor of 100 levels 100 levels down: 100 as written, 200 written out.
func aliasedDeep() string {
	return "machine:\n  kubelet:\n    extraConfig:\n      a: &a " + deepMapping(100) + "\n      b: " +
		strings.Repeat("{a: ", 100) + "*a" + strings.Repeat("}", 100) + "\n"
}

func boundedCases() []struct {
	name, text string
	want       Rule
} {
	long := strings.Repeat("x", 6000)
	return []struct {
		name, text string
		want       Rule
	}{
		{"aliases write out over the limit", expanding(sizeMarker + long), ruleTooLarge},
		{"ordinary aliases", "machine:\n  env:\n    A: &a " + sizeMarker + "\n    B: *a\n", ""},
		{"the same length with no alias", "machine:\n  env:\n    A: " + sizeMarker + strings.Repeat("x", len(expanding(long))) + "\n", ""},
		{"long with no alias", "machine:\n  env:\n    A: " + strings.Repeat("x", 600<<10) + "\n", ""},
		{"at the limit", twice(MaxDocument/2 - 8), ""},
		{"one byte over the limit", twice(MaxDocument/2-8) + "    c: d\n", ruleTooLarge},
		{"a repeated comment", "machine:\n  env:\n    A: &a x # " + sizeMarker + strings.Repeat("c", 2000) +
			"\n  certSANs: [" + strings.Repeat("*a, ", 400) + "*a]\n", ruleTooLarge},
		{"128 levels", nested(128), ""},
		{"129 levels", nested(129), ruleTooDeep},
		{"an alias that nests over the limit", aliasedDeep(), ruleTooDeep},
	}
}

func checkRefusal(t *testing.T, err error, want Rule) {
	t.Helper()
	switch {
	case want == "" && err != nil:
		t.Fatalf("refused: %v", err)
	case want != "" && !isRule(err, want):
		t.Fatalf("got %v, want the rule %s", err, want)
	case err != nil && strings.Contains(err.Error(), sizeMarker):
		t.Fatal("the refusal holds a part of the text")
	}
}

// Compilation §2.3: a text is held to its size with aliases written out, and to its depth.
func TestExtractBounds(t *testing.T) {
	for _, c := range boundedCases() {
		t.Run(c.name, func(t *testing.T) {
			u, err := Read(strings.NewReader(c.text), 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			_, err = Extract(Request{Input: u})
			checkRefusal(t, err, c.want)
		})
	}
}

// A text that is stored already is held to the same bounds.
func TestStoredBounds(t *testing.T) {
	for _, c := range boundedCases() {
		t.Run(c.name, func(t *testing.T) {
			_, err := Stored(c.text, Declarations{})
			checkRefusal(t, err, c.want)
		})
	}
}

// The check itself writes nothing out: what a refusal allocates follows the text, not what its
// aliases stand for.
func TestBoundsAllocateLittle(t *testing.T) {
	req := request(t, expanding(sizeMarker+strings.Repeat("x", 6000)))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, err := Extract(req)
	runtime.ReadMemStats(&after)
	checkRefusal(t, err, ruleTooLarge)
	if got := after.TotalAlloc - before.TotalAlloc; got > 16<<20 {
		t.Errorf("the refusal allocated %d bytes, want at most 16 MiB", got)
	}
}

// A reference's name can be longer than the secret it replaces, so the stored form is held to the
// size too: else a text would be accepted that no read takes.
func TestBoundsStoredForm(t *testing.T) {
	text := "machine:\n  nodeLabels:\n    k: &t zqv\n  certSANs: [" + strings.Repeat("*t, ", 20000) + "*t]\n"
	_, err := Extract(request(t, text, "doc[0]/machine/nodeLabels/k"))
	checkRefusal(t, err, ruleTooLarge)
}

// manifests is a stream with one inline manifest for each contents.
func manifests(contents ...string) (string, Declarations) {
	var b strings.Builder
	var d Declarations
	b.WriteString("cluster:\n  inlineManifests:\n")
	for i, c := range contents {
		b.WriteString("    - name: m" + string(rune('0'+i)) + "\n      contents: |\n")
		for _, line := range strings.Split(strings.TrimSuffix(c, "\n"), "\n") {
			b.WriteString("        " + line + "\n")
		}
		d.Embedded = append(d.Embedded, Embedded{Path: "doc[0]/cluster/inlineManifests/" + string(rune('0'+i)) + "/contents", Format: "yaml"})
	}
	return b.String(), d
}

// An identified embedded document writes out into the same total as the text that holds it, and its
// levels count from its own top.
func TestEmbeddedBounds(t *testing.T) {
	part := sizeMarker + strings.Repeat("x", 3000)
	// Each writes out to about 300 KiB.
	manifest := "apiVersion: v1\nkind: ConfigMap\ndata:\n  a: &a " + part + "\n  b: [" + strings.Repeat("*a, ", 100) + "*a]\n"
	deep := "apiVersion: v1\nkind: ConfigMap\ndata: " + deepMapping(127) + "\n"
	for _, c := range []struct {
		name     string
		contents []string
		want     Rule
	}{
		{"one under the limit", []string{manifest}, ""},
		{"two together over it", []string{manifest, manifest}, ruleTooLarge},
		{"128 levels of its own", []string{deep}, ""},
		{"129 levels of its own", []string{"apiVersion: v1\nkind: ConfigMap\ndata: " + deepMapping(128) + "\n"}, ruleTooDeep},
	} {
		t.Run(c.name, func(t *testing.T) {
			text, decl := manifests(c.contents...)
			req := request(t, text)
			req.Declarations = decl
			_, err := Extract(req)
			checkRefusal(t, err, c.want)
			_, err = Stored(text, decl)
			checkRefusal(t, err, c.want)
		})
	}
}

// An alias of an identified embedded document stands for the parsed document, as a read by place
// parses it at every alias: its size is what counts, not that of the string.
func TestAliasedEmbeddedBounds(t *testing.T) {
	many := "a: &a " + sizeMarker + strings.Repeat("x", 3000) + "\n        b: [" + strings.Repeat("*a, ", 100) + "*a]"
	for _, c := range []struct {
		name, holder string
		want         Rule
	}{
		{"a small text that writes out large", "&c |\n        " + many, ruleTooLarge},
		{"a long text that is a small document", `&c "a: x` + strings.Repeat(" ", 600<<10) + `"`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			text := "cluster:\n  inlineManifests:\n    - name: m\n      contents: " + c.holder + "\n  copies: [*c, *c, *c]\n"
			_, err := Stored(text, Declarations{Embedded: []Embedded{{Path: "doc[0]/cluster/inlineManifests/0/contents", Format: "yaml"}}})
			checkRefusal(t, err, c.want)
		})
	}
}

// Tracing puts a stand-in of five digits for a number. A text that resolves to just the limit is
// still traced.
func TestTraceAtTheBound(t *testing.T) {
	decl := Declarations{References: map[string]Reference{
		"long": {Kind: provider.KindString, Version: 1}, "n": {Kind: provider.KindInteger, Version: 1},
	}}
	s, err := Stored("machine:\n  env:\n    a: !bwref long\n    b: &b !bwref n\n    c: *b\n", decl)
	if err != nil {
		t.Fatal(err)
	}
	for length := MaxDocument; ; length-- {
		values := map[string]provider.Value{
			"long": value(t, provider.KindString, strings.Repeat("x", length)), "n": value(t, provider.KindInteger, 1),
		}
		if _, err := Resolve(s, values); err != nil {
			continue
		}
		if _, _, _, err := Trace(s, values, 0, -1); err != nil {
			t.Fatalf("resolved with %d bytes, but not traced: %v", length, err)
		}
		return
	}
}

// A publication places the secret at every alias of its reference, so the resolved text is held to
// the bounds too. The refusal gives no line and no size.
func TestResolvedBounds(t *testing.T) {
	decl := Declarations{References: map[string]Reference{"token": {Kind: provider.KindString, Version: 1}}}
	aliased := "machine:\n  env:\n    a: &a !bwref token\n  certSANs: [" + strings.Repeat("*a, ", 100) + "*a]\n"
	long := sizeMarker + strings.Repeat("x", 6000)
	for _, c := range []struct {
		name, text, value string
		want              Rule
	}{
		{"a short secret", aliased, "short", ""},
		{"a long secret at many aliases", aliased, long, ruleTooLarge},
		{"a long secret and no alias", "machine:\n  env:\n    a: !bwref token\n", strings.Repeat("x", 600<<10), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, err := Stored(c.text, decl)
			if err != nil {
				t.Fatal(err)
			}
			values := map[string]provider.Value{"token": value(t, provider.KindString, c.value)}
			_, err = Resolve(s, values)
			checkRefusal(t, err, c.want)
			if r, ok := OverBounds(err); ok && len(r.Paths) > 0 {
				t.Errorf("the refusal gives %q", r.Paths)
			}
		})
	}
}

// Thinning reads a stored import base without Stored.
func TestThinBounds(t *testing.T) {
	text := expanding(sizeMarker+strings.Repeat("x", 6000)) + "  env:\n    A: a\n"
	_, err := Thin([]byte(text), Declarations{}, []string{"doc[0]/machine/env/A"})
	checkRefusal(t, err, ruleTooLarge)
}

// A resume reads a staged document without Stored.
func TestOpenBounds(t *testing.T) {
	st := staged()
	st.Sanitized, st.Generations = newSanitized([]byte(expanding(sizeMarker+strings.Repeat("x", 6000))), Declarations{}), nil
	b, sum, err := st.Seal()
	if err != nil {
		t.Fatal(err)
	}
	_, err = Open(b, sum)
	checkRefusal(t, err, ruleTooLarge)
}
