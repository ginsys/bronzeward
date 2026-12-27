package places

import (
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

var refName = regexp.MustCompile(`!bwref (\w+)`)

// body is a text as persistence would hold it, its declarations read off the text itself, and the
// secrets behind its references: each name stands for a secret of its own.
func body(t *testing.T, text string) (ingest.Sanitized, map[string]string) {
	t.Helper()
	decl, keys := ingest.Declarations{References: map[string]ingest.Reference{}}, map[string]string{}
	for _, m := range refName.FindAllStringSubmatch(text, -1) {
		decl.References[m[1]] = ingest.Reference{Kind: provider.KindString, Version: 1}
		keys[m[1]] = "secret/" + m[1] + "@1"
	}
	if strings.Contains(text, "\nmanifest: |") {
		decl.Embedded = []ingest.Embedded{{Path: "doc[0]/manifest", Format: "yaml"}}
	}
	s, err := ingest.Stored(text, decl)
	if err != nil {
		t.Fatalf("a text of the case is no stored source: %v\n%s", err, text)
	}
	return s, keys
}

func (c rulesCase) machine() (Machine, []Group) {
	m, groups := Machine{Name: "walnut", Role: "controlplane"}, []Group{{"storage", []string{"walnut"}}, {"rack", []string{"walnut", "oak"}}}
	if c.worker {
		m.Role = "worker"
	}
	if c.groups != nil {
		groups = []Group{{"storage", []string{"oak"}}}
		for _, g := range c.groups {
			groups = append(groups, Group{g, []string{"walnut"}})
		}
	}
	return m, groups
}

func (c rulesCase) decide(t *testing.T, brk breaks) map[string]string {
	t.Helper()
	var texts []Text
	for _, x := range c.texts {
		p := Place{Kind: Role, Name: x.place}
		switch group, ok := strings.CutPrefix(x.place, "group:"); {
		case ok:
			p = Place{Kind: InGroup, Name: group}
		case x.place == "base":
			p = Place{Kind: Base}
		case x.place == "all":
			p = Place{Kind: All}
		case x.place == "machine":
			p = Place{Kind: One, Name: "walnut"}
		}
		s, keys := body(t, x.yaml)
		texts = append(texts, Text{At: p, Own: x.own, Body: s, Keys: keys})
	}
	m, groups := c.machine()
	res, err := decide(m, groups, texts, brk)
	if err != nil {
		t.Fatal(err)
	}
	return written(res)
}

// written is a result in the words of the cases.
func written(res Result) map[string]string {
	side := func(k Key, s Side) string {
		if s.Key != k && !(s.absent && k.inside(s.Key)) {
			return fmt.Sprintf(" %d(%s)", s.Text, s.Key.Pointer)
		}
		return fmt.Sprintf(" %d", s.Text)
	}
	out := map[string]string{}
	for _, s := range res.Settings {
		line := fmt.Sprint(s.Winner.Text)
		for word, sides := range map[string][]Side{" beats": s.Beats, " same": s.Same} {
			if len(sides) > 0 {
				line += word
			}
			for _, x := range sides {
				line += side(s.Key, x)
			}
		}
		out[s.Key.Document+"|"+s.Key.Pointer] = line
	}
	for _, r := range res.Refusals {
		line := "refused"
		for _, x := range r.Sides {
			line += side(r.Key, x)
		}
		out[r.Key.Document+"|"+r.Key.Pointer] = line
	}
	return out
}

func TestDecide(t *testing.T) {
	broken := map[string]breaks{widestWins: {widestWins: true}, refusalsOff: {refusalsOff: true}, libraryFirst: {libraryFirst: true},
		deleteUnseen: {deleteUnseen: true}, nullCounts: {nullCounts: true}}
	for _, c := range slices.Concat(situations, measured, added, mixed, deletes) {
		t.Run(c.name, func(t *testing.T) {
			if got := c.decide(t, breaks{}); !maps.Equal(got, c.want) {
				t.Fatalf("%s:\n got %v\nwant %v", c.rule, got, c.want)
			}
			if c.by != "" && maps.Equal(c.decide(t, broken[c.by]), c.want) {
				t.Errorf("passes with %q too, so it shows nothing about it", c.by)
			}
		})
	}
}

// TestDecideTakesNoOrder: the order of the texts decides nothing.
func TestDecideTakesNoOrder(t *testing.T) {
	for _, c := range slices.Concat(situations, measured, added, mixed, deletes) {
		turned := c
		turned.texts = slices.Clone(c.texts)
		slices.Reverse(turned.texts)
		number := regexp.MustCompile(`\b\d+(\(|\b)`)
		want := map[string][]string{}
		for k, v := range c.want {
			want[k] = strings.Fields(v)
			slices.Sort(want[k])
		}
		got := map[string][]string{}
		for k, v := range turned.decide(t, breaks{}) {
			v = number.ReplaceAllStringFunc(v, func(s string) string {
				var n int
				fmt.Sscan(strings.TrimSuffix(s, "("), &n)
				return strings.Replace(s, fmt.Sprint(n), fmt.Sprint(len(c.texts)-1-n), 1)
			})
			got[k] = strings.Fields(v)
			slices.Sort(got[k])
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s: turned round\n got %v\nwant %v", c.name, got, want)
		}
	}
}

// TestDecideReads: what is no setting, and what cannot be read as settings, which is refused by position.
func TestDecideReads(t *testing.T) {
	walnut := Machine{Name: "walnut", Role: "worker"}
	for _, c := range []struct{ name, text, want string }{
		{"an alias is what it names", "kind: A\nx: &x {y: 1}\n---\nkind: B\nz: &z 1\nw: *z\n", "map[A|/x/y:0 B|/w:0 B|/z:0]"},
		{"an empty document says nothing", "---\n---\nkind: A\nx: 1\n", "map[A|/x:0]"},
		{"two documents of one kind and name", "kind: A\nx: 1\n---\nkind: A\ny: 1\n", "map[A|:refused 0 0 A|/x:0 A|/y:0]"},
		{"a merge key", "kind: A\nx: &x {y: 1}\nz:\n  <<: *x\n", "places: text 0: a merge key"},
		{"a delete inside a list", "kind: A\nx:\n  - {name: a, $patch: delete}\n", "places: text 0: a delete inside a list, which counts whole"},
		{"a reference whose secret is not given", "kind: A\nx: [{y: !bwref other}]\n", `places: text 0: the secret behind reference "other" is not given`},
	} {
		s, _ := body(t, c.text)
		res, err := Decide(walnut, nil, []Text{{At: Place{Kind: All}, Body: s}})
		if got := fmt.Sprint(written(res)); err == nil && got != c.want || err != nil && err.Error() != c.want {
			t.Errorf("%s: got %v, %v, want %s", c.name, got, err, c.want)
		}
	}
	// Under one name two texts can mean two secrets, and under two names one.
	first, _ := body(t, password("!bwref a"))
	second, _ := body(t, password("!bwref b"))
	secrets := func(a, b string, two ingest.Sanitized) string {
		res, err := Decide(walnut, nil, []Text{{At: Place{Kind: All}, Body: first, Keys: map[string]string{"a": a}},
			{At: Place{Kind: One, Name: "walnut"}, Body: two, Keys: map[string]string{"a": b, "b": b}}})
		if err != nil {
			t.Fatal(err)
		}
		return written(res)[secret]
	}
	if got := secrets("one@1", "two@1", first); got != "1 beats 0" {
		t.Errorf("one name, two secrets: %s", got)
	}
	if got := secrets("one@1", "one@1", second); got != "1 same 0" {
		t.Errorf("two names, one secret: %s", got)
	}
}

// BenchmarkDecide is one machine with the texts of the size a real one has: a whole generated control
// plane as its own text, the generated base under it, and eight attached fragments.
func BenchmarkDecide(b *testing.B) {
	read := func(name string) ingest.Sanitized {
		text, err := os.ReadFile("../compile/testdata/rendered/v1.14/" + name)
		if err != nil {
			b.Fatal(err)
		}
		s, err := ingest.Stored(string(text), ingest.Declarations{})
		if err != nil {
			b.Fatal(err)
		}
		return s
	}
	whole := read("controlplane.yaml")
	texts := []Text{{At: Place{Kind: Base}, Body: whole}, {At: Place{Kind: One, Name: "walnut"}, Own: true, Body: whole}}
	for range 4 {
		texts = append(texts, Text{At: Place{Kind: All}, Body: read("fragments/merge.yaml")},
			Text{At: Place{Kind: Role, Name: "controlplane"}, Body: read("fragments/append.yaml")})
	}
	for b.Loop() {
		if _, err := Decide(Machine{Name: "walnut", Role: "controlplane"}, nil, texts); err != nil {
			b.Fatal(err)
		}
	}
}
