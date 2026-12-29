package ingest

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/provider"
)

// The texts below stand under machine.kubelet.extraConfig. What stands before the entries of a text
// is bounded at 4 MiB, and each count here is worked out from that.
const extra = "machine:\n  kubelet:\n    extraConfig:\n"

// under is extra, then each line at six spaces.
func under(lines ...string) string {
	return extra + "      " + strings.Join(lines, "\n      ") + "\n"
}

// deepest is 118 mappings below extraConfig, each under the key "a", and last below them. A key of the
// deepest mapping stands 122 mappings down: an item of its list is indented by 244.
func deepest(last ...string) []string {
	var lines []string
	for i := range 118 {
		lines = append(lines, strings.Repeat(" ", i)+"a:")
	}
	for _, l := range last {
		lines = append(lines, strings.Repeat(" ", 118)+l)
	}
	return lines
}

func ones(n int) string { return "[" + strings.Repeat("1,", n-1) + "1]" }

// aliasedList is a list of 3,000 near the top and aliases of it at the bottom of deepest: each
// alias counts 3,000 times 244.
func aliasedList(aliases int) string {
	var last []string
	for i := range aliases {
		last = append(last, fmt.Sprintf("k%d: *s", i))
	}
	return under(append([]string{"s: &s " + ones(3000)}, deepest(last...)...)...)
}

// longKey is 4,095 entries under a key of 995 bytes, each counting 1,024, and one more mapping under
// a key of n bytes. With n 915 the whole comes to 4 MiB.
func longKey(n int) string {
	lines := []string{strings.Repeat("k", 995) + ":"}
	for i := range 4095 {
		lines = append(lines, fmt.Sprintf("  e%d: 1", i))
	}
	return under(append(lines, strings.Repeat("p", n)+":", "  z: 1")...)
}

// aliasedKeys is a mapping of n keys near the top and an alias of it under a key of 1,000 bytes:
// each key counts 30 where it is written and 1,031 where the alias stands, and 1,109 stands beside.
func aliasedKeys(n int) string {
	keys := make([]string, n)
	for i := range keys {
		keys[i] = fmt.Sprintf("e%d: 1", i)
	}
	return under("s: &s {"+strings.Join(keys, ", ")+"}", strings.Repeat("k", 1000)+":", "  b: *s")
}

var spreadCases = []struct {
	name, text string
	want       Rule
}{
	// The shapes measured in ginsys/bronzeward#1774: 62 MB of built configuration.
	{"a deep list", under(deepest("l: " + ones(250000))...), ruleTooLarge},
	{"a deep list just under", under(deepest("l: " + ones(17000))...), ""},
	{"a list aliased deep", aliasedList(84), ruleTooLarge},
	{"a list aliased deep just under", aliasedList(5), ""},
	// 17,426 stands beside the list, and each item counts 8 at its anchor and 244 at the alias.
	{"an alias deeper than its anchor", under(append([]string{"s: &s " + ones(16575)}, deepest("l: *s")...)...), ruleTooLarge},
	{"an alias deeper than its anchor just under", under(append([]string{"s: &s " + ones(16574)}, deepest("l: *s")...)...), ""},
	{"aliased keys under a long key", aliasedKeys(3953), ruleTooLarge},
	{"aliased keys under a long key just under", aliasedKeys(3952), ""},
	{"entries under a long key", longKey(916), ruleTooLarge},
	{"entries under a long key at the limit", longKey(915), ""},
	{"a value of many lines", under(deepest(`v: "` + strings.Repeat(`x\n`, 17200) + `"`)...), ruleTooLarge},
	{"a value of many lines just under", under(deepest(`v: "` + strings.Repeat(`x\n`, 17000) + `"`)...), ""},
	{"a comment of many lines", under(slices.Insert(deepest("v: 1"), 118, slices.Repeat([]string{"#"}, 17200)...)...), ruleTooLarge},
	// The widest text of today: 250,000 items at three levels.
	{"a flat list", under("l: " + ones(250000)), ""},
}

// Compilation §2.3: what stands before the entries of a text is bounded, with aliases or without.
func TestSpreadBounds(t *testing.T) {
	for _, c := range spreadCases {
		t.Run(c.name, func(t *testing.T) {
			docs, err := parseStream([]byte(c.text))
			if err != nil {
				t.Fatal(err)
			}
			err = bounded(docs, nil)
			checkRefusal(t, err, c.want)
			if c.want == "" {
				return
			}
			if r, ok := OverBounds(err); !ok || r.Detail != "the text has too many settings that stand deep or under long names, so nest less or split it in two texts" || len(r.Paths) != 1 {
				t.Errorf("the refusal says %+v", r)
			}
			_, err = Stored(c.text, Declarations{})
			checkRefusal(t, err, c.want)
			u, err := Read(strings.NewReader(c.text), 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			_, err = Extract(Request{Input: u})
			checkRefusal(t, err, c.want)
		})
	}
}

// An embedded document counts as the larger of its string, line by line where it stands, and its own
// entries from its own top.
func TestSpreadEmbedded(t *testing.T) {
	path := "doc[0]/machine/kubelet/extraConfig" + strings.Repeat("/a", 118) + "/v"
	deep := func(lines int) (string, Declarations) {
		return under(deepest(`v: "x: 1\n` + strings.Repeat(`\n`, lines-1) + `"`)...),
			Declarations{Embedded: []Embedded{{Path: path, Format: "yaml"}}}
	}
	wide := func(entries int) (string, Declarations) {
		var b strings.Builder
		b.WriteString(strings.Repeat("k", 1000) + ":\n")
		for i := range entries {
			fmt.Fprintf(&b, "  e%d: 1\n", i)
		}
		return manifests(b.String())
	}
	for _, c := range []struct {
		name string
		text func() (string, Declarations)
		want Rule
	}{
		{"many lines in a deep place", func() (string, Declarations) { return deep(17200) }, ruleTooLarge},
		{"many lines in a deep place just under", func() (string, Declarations) { return deep(17000) }, ""},
		{"many entries of its own", func() (string, Declarations) { return wide(4200) }, ruleTooLarge},
		{"many entries of its own just under", func() (string, Declarations) { return wide(4000) }, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			text, decl := c.text()
			_, err := Stored(text, decl)
			checkRefusal(t, err, c.want)
		})
	}
}

// A publication places the secret's lines where its reference stands.
func TestSpreadResolved(t *testing.T) {
	s, err := Stored(under(deepest("v: !bwref token")...), Declarations{References: map[string]Reference{"token": {Kind: provider.KindString, Version: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		lines int
		want  Rule
	}{{17000, ""}, {17200, ruleTooLarge}} {
		_, err = Resolve(s, map[string]provider.Value{"token": value(t, provider.KindString, strings.Repeat("x\n", c.lines))})
		checkRefusal(t, err, c.want)
		if r, ok := OverBounds(err); ok && len(r.Paths) > 0 {
			t.Errorf("the refusal gives %q", r.Paths)
		}
	}
}

// A JSON document is written back only after it is counted with the values in place.
func TestResolvedEmbeddedRefusesEarly(t *testing.T) {
	text, decl := manifests(`{"a": &a !bwref token, "b": [` + strings.Repeat("*a, ", 1000) + "*a]}\n")
	decl.Embedded[0].Format = "json"
	decl.References = map[string]Reference{"token": {Kind: provider.KindString, Version: 1}}
	s, err := Stored(text, decl)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]provider.Value{"token": value(t, provider.KindString, strings.Repeat("x", 100<<10))}
	got := allocates(func() { _, err = Resolve(s, values) })
	checkRefusal(t, err, ruleTooLarge)
	if got > 16<<20 {
		t.Errorf("the refusal allocated %d bytes, want at most 16 MiB", got)
	}
}
