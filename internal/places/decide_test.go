package places

import (
	"cmp"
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
		t.Fatalf("a text of the case is no stored source: %v", err) // not the text: it can be a whole configuration with keys
	}
	return s, keys
}

var allCases = slices.Concat(situations, measured, added, mixed, deletes, several)

func asGiven(text int) int { return text }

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

// placed is the texts of the case, each at its place.
func (c rulesCase) placed(t *testing.T) []Text {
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
	return texts
}

func (c rulesCase) decide(t *testing.T, brk breaks, number func(int) int) map[string]string {
	t.Helper()
	m, groups := c.machine()
	res, err := decide(m, groups, c.placed(t), brk)
	if err != nil {
		t.Fatal(err)
	}
	return written(res, number)
}

var ruleWords = map[Rule]string{RuleDiffers: "differ", RuleListsDiffer: "lists", RuleDeletedAndSet: "deleted", RuleValueAndBlock: "block", RuleDocumentTwice: "twice"}

// written is a result in the words of the cases, each text under the number that it gets from number.
// A key with two lines, or a refusal out of the order of the keys, says so.
func written(res Result, number func(int) int) map[string]string {
	out := map[string]string{}
	line := func(k Key, word string, sides, more []Side, moreWord string) {
		for _, x := range [][]Side{sides, more} {
			slices.SortFunc(x, func(a, b Side) int {
				return cmp.Or(cmp.Compare(number(a.Text), number(b.Text)), cmp.Compare(a.Key.Pointer, b.Key.Pointer))
			})
		}
		for _, s := range sides {
			word += side(k, s, number)
		}
		if len(more) > 0 {
			word += moreWord
		}
		for _, s := range more {
			word += side(k, s, number)
		}
		at := k.Document + "|" + k.Pointer
		if out[at] != "" {
			word = out[at] + " and " + word
		}
		out[at] = word
	}
	for _, s := range res.Settings {
		head := fmt.Sprint(number(s.Winner.Text))
		if len(s.Beats) > 0 {
			head += " beats"
		}
		line(s.Key, head, s.Beats, s.Same, " same")
	}
	for i, r := range res.Refusals {
		if i > 0 && cmp.Or(cmp.Compare(res.Refusals[i-1].Key.Document, r.Key.Document), cmp.Compare(res.Refusals[i-1].Key.Pointer, r.Key.Pointer)) > 0 {
			line(r.Key, "out of order", nil, nil, "")
		}
		line(r.Key, ruleWords[r.Rule], r.Sides, r.Beside, " beside")
	}
	return out
}

func side(k Key, s Side, number func(int) int) string {
	if s.Key != k && !(s.absent && k.inside(s.Key)) {
		return fmt.Sprintf(" %d(%s)", number(s.Text), s.Key.Pointer)
	}
	return fmt.Sprintf(" %d", number(s.Text))
}

func TestDecide(t *testing.T) {
	broken := map[string]breaks{widestWins: {widestWins: true}, refusalsOff: {refusalsOff: true}, libraryFirst: {libraryFirst: true},
		deleteUnseen: {deleteUnseen: true}, nullCounts: {nullCounts: true}}
	for _, c := range allCases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.decide(t, breaks{}, asGiven); !maps.Equal(got, c.want) {
				t.Fatalf("%s:\n got %v\nwant %v", c.rule, got, c.want)
			}
			if c.by != "" && maps.Equal(c.decide(t, broken[c.by], asGiven), c.want) {
				t.Errorf("passes with %q too, so it shows nothing about it", c.by)
			}
		})
	}
}

// TestDecideTakesNoOrder: the order of the texts decides nothing.
func TestDecideTakesNoOrder(t *testing.T) {
	for _, c := range allCases {
		turned := c
		turned.texts = slices.Clone(c.texts)
		slices.Reverse(turned.texts)
		got := turned.decide(t, breaks{}, func(text int) int { return len(c.texts) - 1 - text })
		if !maps.Equal(got, c.want) {
			t.Errorf("%s: turned round\n got %v\nwant %v", c.name, got, c.want)
		}
	}
}

// TestDecideReads: what is no setting, and what cannot be read as settings, which is refused by position.
func TestDecideReads(t *testing.T) {
	walnut := Machine{Name: "walnut", Role: "worker"}
	for _, c := range []struct{ name, text, want string }{
		{"an alias is what it names", "kind: A\nx: &x {y: 1}\n---\nkind: B\nz: &z 1\nw: *z\n", "map[A|/x/y:0 B|/w:0 B|/z:0]"},
		{"an empty document says nothing", "---\n---\nkind: A\nx: 1\n", "map[A|/x:0]"},
		{"two documents of one kind and name", "kind: A\nx: 1\n---\nkind: A\ny: 1\n", "map[A|:twice 0 0 A|/x:0 A|/y:0]"},
		{"three documents of one kind and name", "kind: A\nx: 1\n---\nkind: A\ny: 1\n---\nkind: A\nz: 1\n", "map[A|:twice 0 0 0 A|/x:0 A|/y:0 A|/z:0]"},
		{"two empty documents of one kind", "kind: A\n---\nkind: A\n", "map[A|:twice 0 0]"},
		{"a document that is an empty block", "{}\n---\nversion: v1alpha1\nx: 1\n", "map[|/x:0]"},
		{"a document with only a null version", "version: null\n---\nversion: v1alpha1\nx: 1\n", "map[|/x:0]"},
		{"a named document with a null version", "apiVersion: ~\nkind: A\n", "map[A|:0]"},
		{"two versions in one text", "version: a\nx: 1\n---\nversion: b\ny: 1\n", "places: texts 0 and 0 name one document with another version"},
		{"a document that is null", "null\n---\nkind: A\nx: 1\n", "map[A|/x:0]"},
		{"a reference called delete", "kind: A\nx: {$patch: !bwref delete}\n", "places: text 0: a $patch that is no delete"},
		{"a secret as a version", "apiVersion: !bwref a\nkind: A\nx: 1\n", "places: text 0: a document named by a reference"},
		{"two documents of one kind that differ", "kind: A\nx: 1\n---\nkind: A\nx: 2\n", "map[A|:twice 0 0 A|/x:differ 0 0]"},
		{"a document whose name is null", "kind: TrustedRootsConfig\ncertificates: a\n---\nkind: TrustedRootsConfig\nname: null\ncertificates: b\n", "places: text 0: a document whose kind or name is null"},
		{"a document whose kind is null", "kind: ~\nx: 1\n", "places: text 0: a document whose kind or name is null"},
		{"two documents of one kind that delete one block", "kind: A\nx: {$patch: delete, y: 1}\n---\nkind: A\nx: {$patch: delete, y: 2}\n", "map[A|:twice 0 0 A|/x:0]"},
		{"a null as a key", "kind: A\nx: {null: 1}\n", "places: text 0: a key that is null"},
		{"a null as a key in a list", "kind: A\nx: [{~: 1}]\n", "places: text 0: a key that is null"},
		{"a document called null", "kind: A\nname: \"null\"\nx: 1\n", "map[A/null|/x:0]"},
		{"a wrong $patch beside a delete", "kind: A\nx: {$patch: delete, y: {$patch: replace}}\n", "places: text 0: a $patch that is no delete"},
		{"a slash in a kind", "kind: A/B\nx: 1\n---\nkind: A\nname: B\nx: 1\n", "map[A/B|/x:0 A~1B|/x:0]"},
		{"a document that is a list", "[1]\n", "places: text 0: a document that is no block of settings"},
		{"a merge key inside a list", "kind: A\nx: [{<<: {a: 1}}]\n", "places: text 0: a merge key"},
		{"a merge key with nothing", "kind: A\nx: {<<: null}\n", "places: text 0: a merge key"},
		{"a delete deep inside a list", "kind: A\nx:\n  - y: {$patch: delete}\n", "places: text 0: a $patch inside a list, which counts whole"},
		{"a $patch that is no delete", "kind: A\nx: {$patch: replace, y: 1}\n", "places: text 0: a $patch that is no delete"},
		{"a document named by a secret", "kind: A\nname: !bwref a\nx: 1\n", "places: text 0: a document named by a reference"},
		{"a merge key", "kind: A\nx: &x {y: 1}\nz:\n  <<: *x\n", "places: text 0: a merge key"},
		{"a delete inside a list", "kind: A\nx:\n  - {name: a, $patch: delete}\n", "places: text 0: a $patch inside a list, which counts whole"},
		{"a reference whose secret is not given", "kind: A\nx: [{y: !bwref other}]\n", `places: text 0: the secret behind reference "other" is not given`},
	} {
		s, _ := body(t, c.text)
		res, err := Decide(walnut, nil, []Text{{At: Place{Kind: All}, Body: s}})
		if got := fmt.Sprint(written(res, asGiven)); err == nil && got != c.want || err != nil && err.Error() != c.want {
			t.Errorf("%s: got %v, %v, want %s", c.name, got, err, c.want)
		}
	}
	// Of two equally strong texts that say the same, the first given is the winner.
	one, _ := body(t, label("disk", "a"))
	res, err := Decide(walnut, nil, []Text{{At: Place{Kind: All}, Body: one}, {At: Place{Kind: All}, Body: one}})
	if err != nil || written(res, asGiven)[disk] != "0 same 1" {
		t.Errorf("two equal texts at one place: %v, %v", res, err)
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
		return written(res, asGiven)[secret]
	}
	if got := secrets("one@1", "two@1", first); got != "1 beats 0" {
		t.Errorf("one name, two secrets: %s", got)
	}
	if got := secrets("one@1", "one@1", second); got != "1 same 0" {
		t.Errorf("two names, one secret: %s", got)
	}
	later, err := ingest.Stored(password("!bwref a"), ingest.Declarations{References: map[string]ingest.Reference{"a": {Kind: provider.KindString, Version: 2}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := secrets("one", "one", later); got != "1 beats 0" {
		t.Errorf("one secret, two versions: %s", got)
	}
	// The same holds inside an embedded document, where the name is part of the text.
	first, _ = body(t, manifest("!bwref a"))
	second, _ = body(t, manifest("!bwref b"))
	embedded := func(a, b string) string {
		res, err := Decide(walnut, nil, []Text{{At: Place{Kind: All}, Body: first, Keys: map[string]string{"a": a}},
			{At: Place{Kind: One, Name: "walnut"}, Body: second, Keys: map[string]string{"b": b}}})
		if err != nil {
			t.Fatal(err)
		}
		return written(res, asGiven)[inline]
	}
	if got := embedded("one", "one"); got != "1 same 0" {
		t.Errorf("an embedded document, two names, one secret: %s", got)
	}
	if got := embedded("one", "two"); got != "1 beats 0" {
		t.Errorf("an embedded document, two names, two secrets: %s", got)
	}
}

// TestDecideNamesDocumentsHeldTwiceInOneOrder: what Lift refuses of documents that stand twice in a text
// comes in the order of their names, the same on every call.
func TestDecideNamesDocumentsHeldTwiceInOneOrder(t *testing.T) {
	var docs []string
	for _, kind := range []string{"C", "A", "B"} {
		docs = append(docs, "kind: "+kind+"\n$patch: delete\n", "kind: "+kind+"\nz: null\n")
	}
	b, _ := body(t, strings.Join(docs, "---\n"))
	for range 200 {
		res, err := Decide(Machine{}, nil, []Text{{At: Place{Kind: All}, Body: b}})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, f := range res.Lift().Refusals {
			got = append(got, f.Key.Document+" "+ruleWords[f.Rule])
		}
		if want := []string{"A deleted", "B deleted", "C deleted"}; !slices.Equal(got, want) {
			t.Fatalf("refused %q, want %q", got, want)
		}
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
