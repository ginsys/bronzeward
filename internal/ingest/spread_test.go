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

// longKey is 4,071 entries under a key of 995 bytes, each counting 1,026 and the digits of its
// number, and one more mapping under a key of n bytes. With n 574 the whole comes to 4 MiB.
func longKey(n int) string {
	lines := []string{strings.Repeat("k", 995) + ":"}
	for i := range 4071 {
		lines = append(lines, fmt.Sprintf("  e%d: 1", i))
	}
	return under(append(lines, strings.Repeat("p", n)+":", "  z: 1")...)
}

// underKey is n items of a list under a key of 500,000 bytes, which alone is a path of 500,029.
func underKey(key string, n int) string {
	return under("? "+key, ": "+ones(n))
}

// longName is a second document whose kind and name are 500,002 bytes of every path in it, with n
// settings beside those two. A path writes the name as it is, a "/" in it too.
func longName(char string, n int) string {
	text := under("x: 1") + "---\nkind: K\nname: " + strings.Repeat(char, 500000) + "\n"
	for i := range n {
		text += fmt.Sprintf("a%d: 1\n", i)
	}
	return text
}

// aliasKey is a key of 200,000 bytes, and n items under an alias of it in another mapping.
func aliasKey(n int) string {
	return under("a:", "  ? &k "+strings.Repeat("k", 200000), "  : 1", "b:", "  ? *k", "  : "+ones(n))
}

// aliasedKeys is a mapping of n keys near the top and an alias of it under a key of 1,000 bytes:
// each key counts 32 and the digits of its number where it is written and 1,033 and those where the
// alias stands.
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
	// Each item of the deepest list counts 267 and the digits of its index.
	{"a deep list one over", under(deepest("l: " + ones(15397))...), ruleTooLarge},
	{"a deep list just under", under(deepest("l: " + ones(15396))...), ""},
	{"a list aliased deep", aliasedList(5), ruleTooLarge},
	{"a list aliased deep just under", aliasedList(4), ""},
	// The list alone counts under the limit, and the alias at the top counts it once more.
	{"an alias less deep than its anchor", under(append(deepest("l: &s "+ones(10000)), "t: *s")...), ruleTooLarge},
	{"a list under a long key of tildes", underKey(strings.Repeat("~", 300000), 7), ruleTooLarge},
	// An item counts 31 and the digits of its index at the anchor, and 236 more at the alias.
	{"an alias deeper than its anchor", under(append([]string{"s: &s " + ones(13633)}, deepest("l: *s")...)...), ruleTooLarge},
	{"an alias deeper than its anchor just under", under(append([]string{"s: &s " + ones(13632)}, deepest("l: *s")...)...), ""},
	{"aliased keys under a long key", aliasedKeys(3910), ruleTooLarge},
	{"aliased keys under a long key just under", aliasedKeys(3909), ""},
	{"entries under a long key", longKey(575), ruleTooLarge},
	{"entries under a long key at the limit", longKey(574), ""},
	{"a list under a long key", underKey(strings.Repeat("k", 500000), 8), ruleTooLarge},
	{"a list under a long key just under", underKey(strings.Repeat("k", 500000), 7), ""},
	// A path writes each "/" of a key as two bytes.
	{"a list under a long key of slashes", underKey(strings.Repeat("/", 300000), 7), ruleTooLarge},
	{"settings of a document with a long name", longName("n", 7), ruleTooLarge},
	{"settings of a document with a long name just under", longName("n", 6), ""},
	{"settings of a document with a long name of slashes just under", longName("/", 6), ""},
	// An alias as a key adds what its anchor does: each item under it counts 200,000 and more.
	{"a list under a long key written as an alias", aliasKey(19), ruleTooLarge},
	{"a list under a long key written as an alias just under", aliasKey(18), ""},
	{"a value of many lines", under(deepest(`v: "` + strings.Repeat(`x\n`, 17200) + `"`)...), ruleTooLarge},
	{"a value of many lines just under", under(deepest(`v: "` + strings.Repeat(`x\n`, 17000) + `"`)...), ""},
	{"a comment of many lines", under(slices.Insert(deepest("v: 1"), 118, slices.Repeat([]string{"#"}, 17200)...)...), ruleTooLarge},
	// The writer keeps U+2028 and U+2029 in a block of text and indents what follows each.
	{"a value of many line separators", under(deepest(`v: "` + strings.Repeat(`x\L`, 17200) + `"`)...), ruleTooLarge},
	{"a value of many paragraph separators", under(deepest(`v: "` + strings.Repeat(`x\P`, 17200) + `"`)...), ruleTooLarge},
	// 250,000 items at three levels, which the two earlier bounds take. An item counts 31 and the
	// digits of its index.
	{"a flat list", under("l: " + ones(250000)), ruleTooLarge},
	{"a flat list one over", under("l: " + ones(116361)), ruleTooLarge},
	{"a flat list just under", under("l: " + ones(116360)), ""},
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
			if r, ok := OverBounds(err); c.want != "" && (!ok || r.Detail != "the text has too many settings or list items, or they stand too deep or under too long names, so split it in two texts or nest less" || len(r.Paths) != 1) {
				t.Errorf("the refusal says %+v", r)
			}
			// A text inside the bounds is taken where one is stored and where one is sent too.
			if c.want == "" && strings.Contains(c.text, "\nkind: K\n") {
				return // no schema loads a kind K, so only the count takes this one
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

// An embedded document counts as the larger of its string, line by line where it stands, and the
// paths of its own entries, which begin with its holder's.
func TestSpreadEmbedded(t *testing.T) {
	path := "doc[0]/machine/kubelet/extraConfig" + strings.Repeat("/a", 118) + "/v"
	// held is n entries in a string under a key of 500,000 bytes.
	held := func(n int) (string, Declarations) {
		key := strings.Repeat("k", 500000)
		lines := []string{"? " + key, ": |"}
		for i := range n {
			lines = append(lines, fmt.Sprintf("  a%d: 1", i))
		}
		return under(lines...), Declarations{Embedded: []Embedded{{Path: "doc[0]/machine/kubelet/extraConfig/" + key, Format: "yaml"}}}
	}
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
	// aliased is n entries in a string near the top and an alias of it under a key of 500,000 bytes.
	aliased := func(n int) (string, Declarations) {
		lines := []string{"a: &d |"}
		for i := range n {
			lines = append(lines, fmt.Sprintf("  a%d: 1", i))
		}
		lines = append(lines, "? "+strings.Repeat("k", 500000), ": {b: *d}")
		return under(lines...), Declarations{Embedded: []Embedded{{Path: "doc[0]/machine/kubelet/extraConfig/a", Format: "yaml"}}}
	}
	for _, c := range []struct {
		name string
		text func() (string, Declarations)
		want Rule
	}{
		{"its entries at an alias under a long key", func() (string, Declarations) { return aliased(7) }, ruleTooLarge},
		{"its entries at an alias under a long key just under", func() (string, Declarations) { return aliased(6) }, ""},
		{"many lines in a deep place", func() (string, Declarations) { return deep(17200) }, ruleTooLarge},
		{"many lines in a deep place just under", func() (string, Declarations) { return deep(17000) }, ""},
		{"many entries of its own", func() (string, Declarations) { return wide(4200) }, ruleTooLarge},
		{"many entries of its own just under", func() (string, Declarations) { return wide(4000) }, ""},
		{"entries under its holder's long key", func() (string, Declarations) { return held(8) }, ruleTooLarge},
		{"entries under its holder's long key just under", func() (string, Declarations) { return held(7) }, ""},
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
