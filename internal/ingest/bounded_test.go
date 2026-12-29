package ingest

import (
	"runtime"
	"slices"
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
		{"the same length with no alias", "machine:\n  env:\n    A: " + sizeMarker +
			strings.Repeat("x", len(expanding(sizeMarker+long))-len("machine:\n  env:\n    A: \n")-len(sizeMarker)) + "\n", ""},
		{"long with no alias", "machine:\n  env:\n    A: " + strings.Repeat("x", 600<<10) + "\n", ""},
		{"at the limit", twice(MaxDocument/2 - 8), ""},
		{"three over the limit", twice(MaxDocument/2-8) + "    c: d\n", ruleTooLarge},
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

// A read by place parses an identified embedded document, and writes its string, at every alias:
// the larger of the two counts.
func TestAliasedEmbeddedBounds(t *testing.T) {
	many := "a: &a " + sizeMarker + strings.Repeat("x", 3000) + "\n        b: [" + strings.Repeat("*a, ", 100) + "*a]"
	padded := func(n int) string { return `&c "a: x` + strings.Repeat(" ", n) + `"` }
	for _, c := range []struct {
		name, holder, copies string
		want                 Rule
	}{
		{"a small text that writes out large", "&c |\n        " + many, "[*c, *c, *c]", ruleTooLarge},
		// Over the bound only where each alias is charged the string.
		{"a long text that is a small document", padded(200 << 10), "[*c, *c, *c]", ruleTooLarge},
		{"the same as a key", padded(300 << 10), "[{*c : 1}]", ruleTooLarge},
		{"ordinary aliases of a shorter one", padded(100 << 10), "[*c, *c, {*c : 1}]", ""},
		{"the long one with no alias", padded(600 << 10), "[a]", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			text := "cluster:\n  inlineManifests:\n    - name: m\n      contents: " + c.holder + "\n  copies: " + c.copies + "\n"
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

// A secret at the aliases of a JSON embedded document is written out when the document is written
// back, so it is counted before that.
func TestResolvedEmbeddedBounds(t *testing.T) {
	text, decl := manifests(`{"a": &a !bwref token, "b": [` + strings.Repeat("*a, ", 100) + "*a]}\n")
	decl.Embedded[0].Format = "json"
	decl.References = map[string]Reference{"token": {Kind: provider.KindString, Version: 1}}
	s, err := Stored(text, decl)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		value string
		want  Rule
	}{{"short", ""}, {sizeMarker + strings.Repeat("x", 6000), ruleTooLarge}} {
		_, err = Resolve(s, map[string]provider.Value{"token": value(t, provider.KindString, c.value)})
		checkRefusal(t, err, c.want)
		if r, ok := OverBounds(err); ok && len(r.Paths) > 0 {
			t.Errorf("the refusal gives %q", r.Paths)
		}
	}
}

// The only aliases stand in a JSON document, which is written back without them: the text is still
// one that holds an alias, and the whole of it is held to the bound.
func TestResolvedEmbeddedTotal(t *testing.T) {
	text, decl := manifests(`{"a": &a !bwref token, "b": [` + strings.Repeat("*a, ", 50) + "*a]}\n")
	decl.Embedded[0].Format = "json"
	decl.References = map[string]Reference{"token": {Kind: provider.KindString, Version: 1}}
	values := map[string]provider.Value{"token": value(t, provider.KindString, sizeMarker+strings.Repeat("x", 6000))}
	// resolve resolves the text with note bytes beside the document.
	resolve := func(note int) (Resolved, error) {
		s, err := Stored(text+"  note: "+strings.Repeat("y", note)+"\n", decl)
		if err != nil {
			t.Fatal(err)
		}
		return Resolve(s, values)
	}
	const some = 1 << 10
	r, err := resolve(some)
	checkRefusal(t, err, "")
	docs, err := parseStream(r.bytes())
	if err != nil {
		t.Fatal(err)
	}
	full := some + MaxDocument - measure(docs, decl.Embedded).size // the note that fills the bound
	_, err = resolve(full)
	checkRefusal(t, err, "")
	_, err = resolve(full + 1)
	checkRefusal(t, err, ruleTooLarge)
}

// A mapping that resolution places has no line of its own, and still counts its level.
func TestResolvedDepth(t *testing.T) {
	decl := Declarations{References: map[string]Reference{"m": {Kind: provider.KindMapping, Version: 1}}}
	values := map[string]provider.Value{"m": value(t, provider.KindMapping, map[string]any{"k": "v"})}
	for _, c := range []struct {
		levels int
		want   Rule
	}{{128, ""}, {129, ruleTooDeep}} {
		// The top, machine and kubelet, the mappings, and the one the reference names.
		s, err := Stored("machine:\n  kubelet:\n    extraConfig: "+strings.Replace(deepMapping(c.levels-4), "1", "!bwref m", 1)+"\n", decl)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Resolve(s, values)
		checkRefusal(t, err, c.want)
	}
}

// allocates is what f allocates.
func allocates(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// With embedded documents declared, a long key over many values costs nothing for each of them.
func TestBoundsPathsAllocateLittle(t *testing.T) {
	docs, err := parseStream([]byte("? " + strings.Repeat("k", 200<<10) + "\n: [" + strings.Repeat("1,", 2000) + "1]\n"))
	if err != nil {
		t.Fatal(err)
	}
	got := allocates(func() { err = bounded(docs, []Embedded{{Path: "doc[0]/none", Format: "yaml"}}) })
	checkRefusal(t, err, "")
	if got > 16<<20 {
		t.Errorf("the check allocated %d bytes, want at most 16 MiB", got)
	}
}

// A reference used many times decodes its value once, so the refusal costs little.
func TestResolvedBoundsAllocateLittle(t *testing.T) {
	long := strings.Repeat("x", 1<<20)
	for _, c := range []struct {
		kind  provider.Kind
		value any
	}{{provider.KindString, long}, {provider.KindMapping, map[string]any{"k": long}}} {
		s, err := Stored("machine:\n  env:\n    a: &a x\n    b: *a\n  certSANs: ["+strings.Repeat("!bwref token, ", 199)+"!bwref token]\n",
			Declarations{References: map[string]Reference{"token": {Kind: c.kind, Version: 1}}})
		if err != nil {
			t.Fatal(err)
		}
		values := map[string]provider.Value{"token": value(t, c.kind, c.value)}
		got := allocates(func() { _, err = Resolve(s, values) })
		checkRefusal(t, err, ruleTooLarge)
		if got > 32<<20 {
			t.Errorf("%s: the refusal allocated %d bytes, want at most 32 MiB", c.kind, got)
		}
	}
}

// Places that share one decoded value (TestResolvedBoundsAllocateLittle) each still hold it, and are
// traced.
func TestSharedValuePlaces(t *testing.T) {
	decl := Declarations{References: map[string]Reference{
		"m": {Kind: provider.KindMapping, Version: 1}, "token": {Kind: provider.KindString, Version: 1},
	}}
	s, err := Stored("machine:\n  nodeLabels: !bwref m\n  nodeTaints: !bwref m\n  certSANs: [!bwref token, !bwref token]\n", decl)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]provider.Value{
		"m":     value(t, provider.KindMapping, map[string]any{"k": "held-member"}),
		"token": value(t, provider.KindString, "held-token"),
	}
	r, err := Resolve(s, values)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(r.bytes()); strings.Count(got, "held-member") != 2 || strings.Count(got, "held-token") != 2 {
		t.Errorf("resolved:\n%s", got)
	}
	_, tracers, _, err := Trace(s, values, 0, -1)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, tr := range tracers {
		paths = append(paths, tr.p.at.path.String())
	}
	want := []string{"doc[0]/machine/nodeLabels", "doc[0]/machine/nodeTaints", "doc[0]/machine/certSANs/0", "doc[0]/machine/certSANs/1"}
	if !slices.Equal(paths, want) {
		t.Errorf("traced at %q, want %q", paths, want)
	}
}

// Thinning reads a stored import base without Stored.
func TestThinBounds(t *testing.T) {
	text := expanding(sizeMarker+strings.Repeat("x", 6000)) + "  env:\n    A: a\n"
	_, err := Thin([]byte(text), Declarations{}, []string{"doc[0]/machine/env/A"})
	checkRefusal(t, err, ruleTooLarge)
	// The control: no alias, at the length of the text that is refused.
	const head, tail = "machine:\n  env:\n    B: ", "    A: a\n"
	plain := head + strings.Repeat("x", len(text)-len(head)-len(tail)-1) + "\n" + tail
	_, err = Thin([]byte(plain), Declarations{}, []string{"doc[0]/machine/env/A"})
	checkRefusal(t, err, "")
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
