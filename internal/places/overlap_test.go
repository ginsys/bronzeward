package places

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// libraryTexts are the texts as a profile's check reads them: each attached from the library, at all
// machines.
func libraryTexts(t *testing.T, texts ...string) []Text {
	t.Helper()
	var out []Text
	for _, s := range texts {
		b, keys := body(t, s)
		out = append(out, Text{At: Place{Kind: All}, Body: b, Keys: keys})
	}
	return out
}

// shared reports whether the rules of compilation §6.4 give a setting, or refuse one, with sides of both
// of two texts.
func shared(t *testing.T, texts []Text) bool {
	t.Helper()
	res, err := Decide(Machine{}, nil, texts)
	if err != nil {
		t.Fatal(err)
	}
	both := func(sides []Side) bool {
		return slices.ContainsFunc(sides, func(s Side) bool { return s.Text == 0 }) &&
			slices.ContainsFunc(sides, func(s Side) bool { return s.Text == 1 })
	}
	return slices.ContainsFunc(res.Settings, func(s Setting) bool {
		return both(slices.Concat([]Side{s.Winner}, s.Beats, s.Same))
	}) || slices.ContainsFunc(res.Refusals, func(r Refusal) bool { return both(slices.Concat(r.Sides, r.Beside)) })
}

// The profile rule (persistence-api.md §3.1.3), case by case, held to what the rules of compilation
// §6.4 say of the same two texts. Where the two differ, the case says why.
func TestOverlaps(t *testing.T) {
	const version = "version: v1alpha1\n---\n"
	env := func(b string) string { return "machine:\n  env:\n" + b }
	sysctls := func(v string) string { return "machine:\n  sysctls: " + v + "\n" }
	manifest := func(v string) string { return doc("ExtraManifestConfig", "name: a\nmanifest: |\n  kind: "+v+"\n") }
	for _, c := range []struct {
		name, one, two string
		want           []string // "document pointer", none where the two do not meet
		// decide is why the rules of §6.4 answer otherwise, "" where they do not.
		decide string
	}{
		{"equal values", env("    A: a\n"), env("    A: a\n"), []string{" /machine/env/A"}, ""},
		{"different values", env("    A: a\n"), env("    A: b\n"), []string{" /machine/env/A"}, ""},
		{"different keys of one document", env("    A: a\n"), env("    B: a\n"), nil, ""},
		{"look-alike names", env("    a: a\n"), env("    ab: a\n"), nil, ""},
		{"a name that sorts between a value and a block of its name", env("    a: x\n"), env("    a-b: x\n    a:\n      c: d\n"),
			[]string{" /machine/env/a"}, ""},
		{"a slash in a name", env("    a/b: a\n"), env("    a:\n      b: a\n"), nil, ""},
		{"equal lists", times("[a.example.test]"), times("[a.example.test]"), []string{"TimeSyncConfig /ntp/servers"}, ""},
		{"different lists", times("[a.example.test]"), times("[b.example.test]"), []string{"TimeSyncConfig /ntp/servers"}, ""},
		{"a delete and a delete", sysctls("{$patch: delete}"), sysctls("{$patch: delete}"), []string{" /machine/sysctls"}, ""},
		{"a delete against a value", env("    A: a\n"), env("    A:\n      $patch: delete\n"), []string{" /machine/env/A"}, ""},
		{"a block deleted, a setting inside it", sysctls("{$patch: delete}"), sysctls("\n    a.b: \"1\""), []string{" /machine/sysctls"}, ""},
		{"a block deleted, an empty block inside it", "machine:\n  $patch: delete\n", sysctls("{}"), []string{" /machine"}, ""},
		{"a value against a block", env("    A: a\n"), env("    A:\n      b: c\n"), []string{" /machine/env/A"}, ""},
		{"a list against a block", env("    A: [a]\n"), env("    A:\n      b: c\n"), []string{" /machine/env/A"}, ""},
		{"a value against an empty block", env("    A: a\n"), env("    A: {}\n"), []string{" /machine/env/A"}, ""},
		{"a value against an empty block inside", env("    A: a\n"), env("    A:\n      b: {}\n"), []string{" /machine/env/A"}, ""},
		{"two empty blocks", sysctls("{}"), sysctls("{}"), []string{" /machine/sysctls"}, ""},
		{"an empty block beside a setting inside it", sysctls("{}"), sysctls("\n    a.b: \"1\""), nil, ""},
		{"a null beside a value", env("    A: null\n"), env("    A: a\n"), nil, ""},
		{"an embedded document", manifest("A"), manifest("B"), []string{"ExtraManifestConfig/a /manifest"}, ""},
		{"two documents of one kind", label("a", "x"), label("b", "x"), nil, ""},
		{"two names of one kind", link("mtu: 1500\n"), doc("LinkConfig", "name: lan1\nmtu: 1500\n"), nil, ""},
		{"a document with nothing but its names", doc("SideroLinkConfig", ""), doc("SideroLinkConfig", ""), []string{"SideroLinkConfig "}, ""},
		{"a version beside each", version + env("    A: a\n"), version + env("    B: a\n"), nil,
			"the rules give both the empty v1alpha1 document; a version is no setting"},
		{"a null alone in each", "machine: null\n", "cluster: null\n", nil,
			"the rules give both the empty v1alpha1 document; a null says nothing"},
		{"a value against a block that only deletes", env("    A: a\n"), env("    A:\n      b:\n        $patch: delete\n"),
			[]string{" /machine/env/A"}, "the rules refuse no delete that takes away nothing set; §3.1.3 names a value against a block"},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, texts := range [][]Text{libraryTexts(t, c.one, c.two), libraryTexts(t, c.two, c.one)} {
				over, unreadable := Overlaps(texts)
				var got []string
				for _, o := range over {
					got = append(got, o.Key.Document+" "+o.Key.Pointer)
					if !slices.Equal(o.Texts, []int{0, 1}) {
						t.Errorf("%s is named for %v", o.Key.Pointer, o.Texts)
					}
				}
				if len(unreadable) > 0 || !slices.Equal(got, c.want) {
					t.Fatalf("got %q, unreadable %v; want %q", got, unreadable, c.want)
				}
				if same := shared(t, texts) == (c.want != nil); same != (c.decide == "") {
					t.Errorf("the rules of §6.4 agree: %v; the case says %q", same, c.decide)
				}
			}
		})
	}
}

// Three texts at two depths are named at each key where two of them meet, and texts that cannot be
// read are named alone, or in pairs for two versions of one document.
func TestOverlapsNames(t *testing.T) {
	over, _ := Overlaps(libraryTexts(t, "machine:\n  env:\n    B: b\n", "machine:\n  env:\n    $patch: delete\n",
		"machine:\n  env:\n    A: a\n", "machine:\n  env:\n    A: a\n"))
	var got []string
	for _, o := range over {
		got = append(got, fmt.Sprint(o.Key.Pointer, o.Texts))
	}
	if want := []string{"/machine/env[0 1 2 3]", "/machine/env/A[2 3]"}; !slices.Equal(got, want) {
		t.Errorf("got %q; want %q", got, want)
	}

	for _, c := range []struct {
		name  string
		texts []string
		want  []int
	}{
		{"a document twice", []string{"machine:\n  env:\n    A: a\n", label("a", "x") + "---\n" + label("b", "x")}, []int{1}},
		{"two versions", []string{"version: v1alpha1\nmachine:\n  env:\n    A: a\n", "machine:\n  env:\n    B: b\n",
			"version: v1beta1\nmachine:\n  env:\n    C: c\n"}, []int{0, 2}},
		{"no block of settings", []string{"a\n", "machine:\n  env:\n    A: a\n"}, []int{0}},
	} {
		over, unreadable := Overlaps(libraryTexts(t, c.texts...))
		if over != nil || !slices.Equal(unreadable, c.want) {
			t.Errorf("%s: %v, unreadable %v; want %v", c.name, over, unreadable, c.want)
		}
	}
}

// A document that holds only a version is no second document beside the one of the old form, which
// has no kind either (ginsys/bronzeward#1732).
// The editor puts its changes in the settings' document, also where a version stands alone before or
// after it.
func TestEditBesideAVersionDocument(t *testing.T) {
	const version, settings = "version: v1alpha1\n", "machine:\n  env:\n    A: a\n    B: b\n"
	for order, text := range map[string]string{"version first": version + "---\n" + settings, "version last": settings + "---\n" + version} {
		for name, c := range map[string]struct {
			change Change
			under  string // what Says then names
		}{
			"unset":     {unset("/machine/env/A"), ""},
			"leave-out": {leaveOut("/machine/env/A"), ""},
		} {
			t.Run(order+", "+name, func(t *testing.T) {
				got, unfit := edited(t, text, c.change)
				if len(unfit) != 0 {
					t.Fatalf("unfit %v", unfit)
				}
				if strings.Contains(got, "A: a") || !strings.Contains(got, "B: b") || !strings.Contains(got, "version: v1alpha1") {
					t.Fatalf("got %q", got)
				}
				if _, _, err := Says(storedOwn(t, got), c.change.Key); err != nil {
					t.Fatalf("got %q: %v", got, err)
				}
				if again, unfit := edited(t, got, c.change); len(unfit) != 0 || again != got {
					t.Fatalf("a second run: %q, unfit %v", again, unfit)
				}
			})
		}
	}
}

func TestVersionDocumentIsNoSecondDocument(t *testing.T) {
	const version, settings = "version: v1alpha1\n", "machine:\n  env:\n    A: a\n"
	for _, text := range []string{version + "---\n" + settings, settings + "---\n" + version, version + "---\n" + version + "---\n" + settings} {
		res, err := Decide(Machine{}, nil, libraryTexts(t, text))
		if err != nil || len(res.Refusals) > 0 {
			t.Errorf("%q: %v %v", text, res.Refusals, err)
		}
	}
	res, err := Decide(Machine{}, nil, libraryTexts(t, settings+"---\n"+settings))
	if err != nil || len(res.Refusals) != 1 || res.Refusals[0].Rule != RuleDocumentTwice {
		t.Errorf("control: %v %v", res.Refusals, err)
	}
}
