package places

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// imported is an own text as an import leaves one: a configuration and a document beside it.
const imported = `version: v1alpha1
machine:
  type: worker
  network:
    hostname: walnut
  certSANs:
    - walnut.example.test
  env:
    A: "1"
    B: "2"
cluster:
  clusterName: synthetic
---
apiVersion: v1alpha1
kind: TrustedRootsConfig
name: corp
certificates: synthetic
`

func unset(pointer string) Change {
	return Change{Act: ActUnset, Key: Key{Pointer: pointer}}
}
func leaveOut(pointer string) Change {
	return Change{Act: ActLeaveOut, Key: Key{Pointer: pointer}}
}
func setTo(pointer, value string) Change {
	return Change{Act: ActSet, Key: Key{Pointer: pointer}, Value: value}
}
func in(document string, c Change) Change {
	c.Key.Document = document
	return c
}

// storedOwn is a stored text; "" is a place that has none.
func storedOwn(t *testing.T, text string) ingest.Sanitized {
	t.Helper()
	if text == "" {
		return ingest.Sanitized{}
	}
	s, _ := body(t, text)
	return s
}

func edited(t *testing.T, text string, changes ...Change) (string, []Unfit) {
	t.Helper()
	out, unfit, err := Edit(storedOwn(t, text), changes)
	if err != nil {
		t.Fatal(err)
	}
	return string(out.Documents()), unfit
}

// §3.7 "rules": unset takes out what the place's own text says, leave-out puts "$patch: delete".
func TestEditOwnText(t *testing.T) {
	const small = `version: v1alpha1
machine:
  env:
    A: "1"
    B: "2"
`
	const gone = `version: v1alpha1
machine:
  env:
    $patch: delete
`
	trusted := "apiVersion: v1alpha1\nkind: TrustedRootsConfig\nname: corp\ncertificates: synthetic\n"
	for name, c := range map[string]struct {
		text    string
		changes []Change
		want    string
	}{
		"unset a value": {small, []Change{unset("/machine/env/A")},
			"version: v1alpha1\nmachine:\n  env:\n    B: \"2\"\n"},
		"unset both, and the emptied blocks and document go": {small,
			[]Change{unset("/machine/env/A"), unset("/machine/env/B")}, ""},
		"unset a block":                   {small, []Change{unset("/machine/env")}, ""},
		"unset where nothing stands":      {small, []Change{unset("/machine/env/C"), unset("/cluster/clusterName")}, small},
		"unset of a document":             {small + "---\n" + trusted, []Change{in("TrustedRootsConfig/corp", unset(""))}, small},
		"unset the last of a document":    {small + "---\n" + trusted, []Change{in("TrustedRootsConfig/corp", unset("/certificates"))}, small},
		"unset in an absent document":     {small, []Change{in("TrustedRootsConfig/corp", unset("/certificates"))}, small},
		"unset a delete":                  {gone, []Change{unset("/machine/env")}, ""},
		"an empty block of another stays": {"version: v1alpha1\nmachine:\n  env: {}\n  type: worker\n", []Change{unset("/machine/type")}, "version: v1alpha1\nmachine:\n  env: {}\n"},
		"leave out a value": {small, []Change{leaveOut("/machine/env/A")},
			"version: v1alpha1\nmachine:\n  env:\n    A:\n      $patch: delete\n    B: \"2\"\n"},
		"leave out a block with settings":  {small, []Change{leaveOut("/machine/env")}, gone},
		"leave out under a left-out block": {gone, []Change{leaveOut("/machine/env/A")}, gone},
		"leave out what is not there": {small, []Change{leaveOut("/cluster/clusterName")},
			small + "cluster:\n  clusterName:\n    $patch: delete\n"},
		"leave out a document": {small + "---\n" + trusted, []Change{in("TrustedRootsConfig/corp", leaveOut(""))},
			small + "---\napiVersion: v1alpha1\nkind: TrustedRootsConfig\nname: corp\n$patch: delete\n"},
		"set over a value": {small, []Change{setTo("/machine/env/A", `"3"`)},
			"version: v1alpha1\nmachine:\n  env:\n    A: \"3\"\n    B: \"2\"\n"},
		"set over a delete": {gone, []Change{setTo("/machine/env", "{}")},
			"version: v1alpha1\nmachine:\n  env: {}\n"},
		"set a list in an empty place": {"", []Change{setTo("/machine/certSANs", "- a.example.test\n")},
			"version: v1alpha1\nmachine:\n  certSANs:\n    - a.example.test\n"},
		"a new document without a kind": {"", []Change{leaveOut("/machine/env")}, gone},
		"a new document of a kind": {"", []Change{in("SideroLinkConfig", leaveOut(""))},
			"apiVersion: v1alpha1\nkind: SideroLinkConfig\n$patch: delete\n"},
		"a new document of a kind with a name": {"", []Change{in("TrustedRootsConfig/corp", setTo("/certificates", "synthetic"))}, trusted},
		"nothing in an empty place":            {"", []Change{unset("/machine/env")}, ""},
		"a document of a null version says nothing": {"version: ~\n---\n" + small, []Change{unset("/machine/env/A")},
			"version: v1alpha1\nmachine:\n  env:\n    B: \"2\"\n"},
	} {
		t.Run(name, func(t *testing.T) {
			got, unfit := edited(t, c.text, c.changes...)
			if got != c.want || len(unfit) != 0 {
				t.Errorf("unfit %v\n got:\n%s\nwant:\n%s", unfit, got, c.want)
			}
		})
	}
}

// A change that no longer fits is returned with a reason that holds no value; the others apply.
func TestEditUnfit(t *testing.T) {
	const text = `version: v1alpha1
machine:
  type: BWSYNTH-held
  certSANs:
    - BWSYNTH-held
  env:
    $patch: delete
---
apiVersion: v1alpha1
kind: TrustedRootsConfig
name: corp
certificates: BWSYNTH-held
---
apiVersion: v1alpha1
kind: TrustedRootsConfig
name: corp
certificates: BWSYNTH-held
`
	cases := []Change{
		setTo("/machine/type/x", "BWSYNTH-typed"),
		leaveOut("/machine/certSANs/0"),
		unset("/machine/certSANs/0"),
		setTo("/machine/env/A", "BWSYNTH-typed"),
		unset("/machine/env/A"),
		in("TrustedRootsConfig/corp", unset("/certificates")),
		in("SideroLinkConfig", setTo("", "{}")), // the write refuses a set of a document
	}
	got, unfit := edited(t, text, append(slices.Clone(cases), setTo("/cluster/clusterName", "applied"))...)
	if strings.Contains(got, "SideroLinkConfig") {
		t.Errorf("a refused change left a document:\n%s", got)
	}
	if len(unfit) != len(cases) {
		t.Fatalf("unfit: %v", unfit)
	}
	for _, u := range unfit {
		if !slices.Contains(cases, u.Change) || !strings.Contains(u.Reason, u.Change.Key.Pointer) || strings.Contains(u.Reason, "BWSYNTH") {
			t.Errorf("%s %s: %q", u.Change.Act, u.Change.Key.Pointer, u.Reason)
		}
		if u.Change.Key.Document != "" {
			continue
		}
		if block := u.Change.Key.Pointer[:strings.LastIndex(u.Change.Key.Pointer, "/")]; !strings.Contains(u.Reason, " "+block+" ") {
			t.Errorf("the reason names no block %s: %q", block, u.Reason)
		}
	}
	if !strings.Contains(got, "clusterName: applied") || strings.Contains(got, "BWSYNTH-typed") {
		t.Errorf("the change that fits, and no other:\n%s", got)
	}
}

// A typed value is no way to a secret: one that holds a reference fits no text, also where the text
// declares the name, and never fails the whole read.
func TestEditValueWithReference(t *testing.T) {
	const text = "version: v1alpha1\nmachine:\n  env:\n    A: !bwref a\n"
	for _, value := range []string{"!bwref a", "!bwref undeclared", `{A: !bwref a}`} {
		got, unfit := edited(t, text, setTo("/machine/env/B", value))
		if len(unfit) != 1 || got != text || unfit[0].Reason != "/machine/env/B: the typed value holds a reference" {
			t.Errorf("%s: %v\n%s", value, unfit, got)
		}
	}
	// The write's rule: the tag however it is written, the letters in any text, in any document.
	for _, value := range []string{"!bw%72ef a", `"\x21bwref a"`, `{'!bwref a': b}`, "!!binary IWJ3cmVmIGE=", "a\n---\n!bw%72ef a", "[{<<: {k: a}}]\n---\n!bw%72ef a", "!bwref a\n---\n["} {
		got, unfit := edited(t, text, setTo("/machine/env/B", value))
		if len(unfit) != 1 || got != text || unfit[0].Reason != "/machine/env/B: the typed value holds a reference" {
			t.Errorf("%s: %v\n%s", value, unfit, got)
		}
	}
	if got, unfit := edited(t, text, setTo("/machine/env/B", "b # !bwref a")); got != text+"    B: b\n" || len(unfit) != 0 {
		t.Errorf("a comment: %v\n%s", unfit, got)
	}
	for _, value := range []string{"[", ""} {
		if _, unfit := edited(t, text, setTo("/machine/env/B", value)); len(unfit) != 1 || unfit[0].Reason != "/machine/env/B: the typed value cannot be read" {
			t.Errorf("unreadable %q: %v", value, unfit)
		}
	}
}

// A block of text comes out as it stood, so that a certificate or a file reads as it does in what
// the machine runs.
func TestEditKeepsBlockText(t *testing.T) {
	const blocks = "    A: |\n      first\n        deeper\n      last\n    B: |+\n      kept\n\n"
	const text = "version: v1alpha1\nmachine:\n  env:\n" + blocks + "    C: c\n"
	got, unfit := edited(t, text, setTo("/machine/env/C", "d"))
	if want := strings.Replace(text, "C: c", "C: d", 1); got != want || len(unfit) != 0 {
		t.Errorf("unfit %v\n got:\n%s\nwant:\n%s", unfit, got, want)
	}
}

// compilation.md §6.4 "What is not read": a text that cannot be read as settings is an error.
func TestEditUnreadable(t *testing.T) {
	for name, text := range map[string]string{
		"a merge key":  "version: v1alpha1\nmachine:\n  env:\n    <<: {A: b}\n",
		"two versions": "apiVersion: v1alpha1\nkind: SideroLinkConfig\napiUrl: a\n---\napiVersion: v1alpha2\nkind: SideroLinkConfig\napiUrl: b\n",
	} {
		if out, _, err := Edit(storedOwn(t, text), []Change{unset("/machine/env")}); err == nil {
			t.Errorf("%s: %s", name, out.Documents())
		}
	}
}

// §3.7 "nothing-here": what a place's own text says at a setting, and the block that it leaves out
// around one.
func TestSays(t *testing.T) {
	own := storedOwn(t, "version: v1alpha1\nmachine:\n  env:\n    A: a\n    N: null\n  certSANs: [a]\n  sysctls: {}\n  time:\n    $patch: delete\n"+
		"---\napiVersion: v1alpha1\nkind: SideroLinkConfig\n$patch: delete\n")
	for _, tc := range []struct {
		document, pointer string
		says              bool
		under             string
	}{
		{"", "/machine/env/A", true, ""},
		{"", "/machine/env", true, ""},
		{"", "/machine/sysctls", true, ""},
		{"", "/machine/time", true, ""},
		{"", "/machine/env/N", false, ""},
		{"", "/machine/env/A/b", false, ""},
		{"", "/machine/certSANs/0", false, ""},
		{"", "/machine/time/disabled", false, "/machine/time"},
		{"SideroLinkConfig", "", true, ""},
		{"SideroLinkConfig", "/apiUrl", false, "SideroLinkConfig"},
		{"KubeNodeConfig", "", false, ""},
	} {
		says, under, err := Says(own, Key{Document: tc.document, Pointer: tc.pointer})
		if err != nil || says != tc.says || under != tc.under {
			t.Errorf("%s %s: %v %q %v", tc.document, tc.pointer, says, under, err)
		}
	}
	// A document held twice says what either says.
	twice := storedOwn(t, "apiVersion: v1alpha1\nkind: SideroLinkConfig\n$patch: delete\n---\napiVersion: v1alpha1\nkind: SideroLinkConfig\napiUrl: a\n")
	if says, _, err := Says(twice, Key{Document: "SideroLinkConfig", Pointer: "/apiUrl"}); err != nil || !says {
		t.Errorf("twice: %v %v", says, err)
	}
}

// §3.7: the same rows give the same text in every order.
func TestEditEveryOrder(t *testing.T) {
	changes := []Change{
		unset("/machine/env/A"), leaveOut("/machine/env/B"), setTo("/machine/env/C", "c"),
		in("SideroLinkConfig", leaveOut("")), in("TrustedRootsConfig/other", setTo("/certificates", "x")),
	}
	want, _ := edited(t, imported, changes...)
	var permute func(k int)
	permute = func(k int) {
		if k == len(changes) {
			if got, _ := edited(t, imported, changes...); got != want {
				t.Errorf("%v:\n%s\nwant:\n%s", changes, got, want)
			}
			return
		}
		for i := k; i < len(changes); i++ {
			changes[k], changes[i] = changes[i], changes[k]
			permute(k + 1)
			changes[k], changes[i] = changes[i], changes[k]
		}
	}
	permute(0)
}

// A reference stays declared as long as it is used, an alias gives its value without its anchor, and
// an embedded document is declared where it stands after the edit.
func TestEditKeepsReferences(t *testing.T) {
	text := `apiVersion: v1alpha1
kind: TrustedRootsConfig
name: corp
certificates: synthetic
---
version: v1alpha1
machine:
  env: &env
    A: !bwref registry/a
  sysctls: *env
  files:
    - content: !bwref registry/b
  registries:
    mirrors: !bwref registry/c
---
apiVersion: v1alpha1
kind: ExtensionServiceConfig
name: e
manifest: |
  password: !bwref registry/d
`
	d := ingest.Declarations{References: map[string]ingest.Reference{}, Embedded: []ingest.Embedded{{Path: "doc[2]/manifest", Format: "yaml"}}}
	for _, name := range []string{"registry/a", "registry/b", "registry/c", "registry/d"} {
		d.References[name] = ingest.Reference{Kind: provider.KindString, Version: 1}
	}
	s, err := ingest.Stored(text, d)
	if err != nil {
		t.Fatal(err)
	}
	out, unfit, err := Edit(s, []Change{
		in("TrustedRootsConfig/corp", unset("")), unset("/machine/env"), unset("/machine/registries/mirrors"),
	})
	if err != nil || len(unfit) != 0 {
		t.Fatal(err, unfit)
	}
	got := string(out.Documents())
	if strings.Contains(got, "&env") || !strings.Contains(got, "sysctls:\n    A: !bwref registry/a\n") || strings.Contains(got, "registries") {
		t.Errorf("%s", got)
	}
	var names []string
	for name := range out.Declarations().References {
		names = append(names, name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"registry/a", "registry/b", "registry/d"}) {
		t.Errorf("declared: %v", names)
	}
	if e := out.Declarations().Embedded; len(e) != 1 || e[0] != (ingest.Embedded{Path: "doc[1]/manifest", Format: "yaml"}) {
		t.Errorf("embedded: %v", e)
	}
}

// The encoder writes a block inside a one-line block or list on that line too, where a null without a
// text would read as an empty text. An empty text stays one. Edit and WriteOut copy with plain.
func TestNullStaysNull(t *testing.T) {
	// outer reads one setting back with the parser.
	outer := func(documents []byte) any {
		var d struct {
			Machine struct {
				Kubelet struct {
					ExtraConfig map[string]any `yaml:"extraConfig"`
				}
			}
		}
		if err := yaml.Unmarshal(documents, &d); err != nil {
			t.Fatal(err)
		}
		return d.Machine.Kubelet.ExtraConfig["outer"]
	}
	read := func(value string) (v any) {
		if err := yaml.Unmarshal([]byte(value), &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	for name, c := range map[string]struct{ text, edit, written string }{
		"a one-line block": {"      outer: {child: {ignored: , set: a}}\n", "{child: {ignored: null, set: a}}", "{child: {set: a}}"},
		"a block after an alias": {"      original: &b\n        ignored:\n        set: a\n      outer: {child: *b}\n",
			"{child: {ignored: null, set: a}}", "{child: {set: a}}"},
		"a one-line list":       {"      outer: [{ignored: }]\n", "[{ignored: null}]", "[{ignored: null}]"},
		"a list after an alias": {"      original:\n        ignored: &n\n      outer: [*n]\n", "[null]", "[null]"},
		"empty texts":           {"      outer: [{a: '', b: !!str , c: \"\"}]\n", "[{a: '', b: '', c: ''}]", "[{a: '', b: '', c: ''}]"},
	} {
		s := storedOwn(t, "version: v1alpha1\nmachine:\n  kubelet:\n    extraConfig:\n"+c.text)
		out, _, err := Edit(s, nil)
		if err != nil {
			t.Fatal(name, err)
		}
		if got := outer(out.Documents()); !reflect.DeepEqual(got, read(c.edit)) {
			t.Errorf("%s, edit: %#v\n%s", name, got, out.Documents())
		}
		res, err := Decide(Machine{Name: "walnut", Role: "worker"}, nil, []Text{{At: Place{Kind: All}, Own: true, Body: s}})
		if err != nil {
			t.Fatal(name, err)
		}
		written, _, err := res.WriteOut()
		if err != nil {
			t.Fatal(name, err)
		}
		if got := outer(written.Documents()); !reflect.DeepEqual(got, read(c.written)) {
			t.Errorf("%s, write-out: %#v\n%s", name, got, written.Documents())
		}
	}

	// A block of several lines keeps the spelling of its null, so that Differ sees no change.
	const block = "version: v1alpha1\nmachine:\n  kubelet:\n    extraConfig:\n      outer:\n        - missing:\n"
	if got, _ := edited(t, block); got != block {
		t.Errorf("edit:\n%s", got)
	}
	all := Place{Kind: All}
	decided := func(texts ...Text) string {
		t.Helper()
		res, err := Decide(Machine{Name: "walnut", Role: "worker"}, nil, texts)
		if err != nil || len(res.Refusals) != 0 {
			t.Fatal(err, res.Refusals)
		}
		written, _, err := res.WriteOut()
		if err != nil {
			t.Fatal(err)
		}
		return string(written.Documents())
	}
	s := storedOwn(t, block)
	if got := decided(Text{At: all, Own: true, Body: s}); got != block {
		t.Errorf("write-out:\n%s", got)
	}

	// The write-out writes an embedded document again where it renames a reference.
	one, oneKeys := body(t, "version: v1alpha1\nmachine:\n  env:\n    A: !bwref a\n")
	two, twoKeys := body(t, "apiVersion: v1alpha1\nkind: ExtensionServiceConfig\nname: e\nmanifest: |\n  {token: !bwref a, ignored: }\n")
	twoKeys["a"] = "secret/other@1"
	got := decided(Text{At: all, Own: true, Body: one, Keys: oneKeys},
		Text{At: Place{Kind: One, Name: "walnut"}, Own: true, Body: two, Keys: twoKeys})
	if !strings.Contains(got, "{token: !bwref a-2, ignored: null}") {
		t.Errorf("renamed:\n%s", got)
	}
}

// A mapping key that is an alias of an embedded document is a text only.
func TestEditKeyAliasOfEmbedded(t *testing.T) {
	const text = "version: v1alpha1\nmachine:\n  env:\n    DOC: &k label\n  kubelet:\n    extraConfig:\n      nested:\n        *k : x\n"
	s, err := ingest.Stored(text, ingest.Declarations{Embedded: []ingest.Embedded{{Path: "doc[0]/machine/env/DOC", Format: "yaml"}}})
	if err != nil {
		t.Fatal(err)
	}
	out, unfit, err := Edit(s, []Change{setTo("/machine/env/OTHER", "ok")})
	if err != nil || len(unfit) != 0 {
		t.Fatal(err, unfit)
	}
	if e := out.Declarations().Embedded; len(e) != 1 || e[0].Path != "doc[0]/machine/env/DOC" {
		t.Errorf("embedded: %v", e)
	}
}

// gets is what the machine walnut gets from the texts, each setting as its value.
func gets(t *testing.T, texts ...Text) map[string]string {
	t.Helper()
	res, err := Decide(Machine{Name: "walnut", Role: "worker"}, nil, texts)
	if err != nil || len(res.Refusals) != 0 {
		t.Fatal(err, res.Refusals)
	}
	out := map[string]string{}
	for _, s := range res.Settings {
		b, err := yaml.Marshal(s.Winner.Node)
		if err != nil {
			t.Fatal(err)
		}
		value := strings.TrimSpace(string(b))
		if s.Winner.absent {
			value = "left out"
		}
		out[s.Key.Document+"|"+s.Key.Pointer] = value
	}
	return out
}

// §3.7 tests 7 and 8, over what the machine gets: a value typed over the import base changes the
// result and leaves the stored base as it is; unset gives way to the library item at the same place,
// leave-out leaves out over a wider place and over the library.
func TestEditDecided(t *testing.T) {
	const one = "version: v1alpha1\nmachine:\n  network:\n    hostname: imported\n  env:\n    A: own\n"
	base, _ := body(t, one)
	library, _ := body(t, "version: v1alpha1\nmachine:\n  network:\n    hostname: library\n")
	wider, _ := body(t, "version: v1alpha1\nmachine:\n  env:\n    A: wider\n    B: wider\n")
	at := Place{Kind: One, Name: "walnut"}
	decidedWith := func(changes ...Change) map[string]string {
		t.Helper()
		out, unfit, err := Edit(base, changes)
		if err != nil || len(unfit) != 0 {
			t.Fatal(err, unfit)
		}
		texts := []Text{{At: Place{Kind: All}, Own: true, Body: wider}, {At: at, Body: library}}
		if out.Documents() != nil {
			texts = append(texts, Text{At: at, Own: true, Body: out})
		}
		return gets(t, texts...)
	}
	const host, a, b, env = "|/machine/network/hostname", "|/machine/env/A", "|/machine/env/B", "|/machine/env"
	for name, c := range map[string]struct {
		changes []Change
		want    map[string]string
	}{
		"none":                       {nil, map[string]string{host: "imported", a: "own", b: "wider"}},
		"a value over the import":    {[]Change{setTo("/machine/network/hostname", "typed")}, map[string]string{host: "typed", a: "own", b: "wider"}},
		"unset beside the library":   {[]Change{unset("/machine/network/hostname")}, map[string]string{host: "library", a: "own", b: "wider"}},
		"unset over a wider place":   {[]Change{unset("/machine/env/A")}, map[string]string{host: "imported", a: "wider", b: "wider"}},
		"leave out over the library": {[]Change{leaveOut("/machine/network/hostname")}, map[string]string{host: "left out", a: "own", b: "wider"}},
		"leave out a block":          {[]Change{leaveOut("/machine/env")}, map[string]string{host: "imported", env: "left out"}},
		"unset the whole document":   {[]Change{unset("")}, map[string]string{host: "library", a: "wider", b: "wider"}},
	} {
		if got := decidedWith(c.changes...); !maps.Equal(got, c.want) {
			t.Errorf("%s: %v; want %v", name, got, c.want)
		}
	}
	if string(base.Documents()) != one {
		t.Errorf("the stored base changed:\n%s", base.Documents())
	}
}

// The changes of a place can each be inside the bounds of a text and not all of them together: the
// edited text is then a too long one. A stored text just inside them is written out inside them.
func TestEditOverBound(t *testing.T) {
	list := func(n int) string { return "[" + strings.Repeat("a,", n-1) + "a]" }
	// About 9,440 items in each of 14 lists, or 179,400 in one, reach the bound on what stands
	// before the entries: each case is some 1 % from it.
	for items, want := range map[int]error{9340: nil, 9530: ErrTooLong} {
		var changes []Change
		for _, p := range []string{
			"/machine/certSANs", "/cluster/apiServer/certSANs", "/machine/kubelet/clusterDNS",
			"/cluster/network/podSubnets", "/cluster/network/serviceSubnets", "/machine/time/servers",
			"/machine/network/nameservers", "/machine/network/searchDomains", "/cluster/extraManifests",
			"/cluster/etcd/advertisedSubnets", "/cluster/etcd/listenSubnets", "/machine/install/extraKernelArgs",
			"/machine/kubelet/nodeIP/validSubnets", "/machine/udev/rules",
		} {
			changes = append(changes, setTo(p, list(items)))
		}
		if _, unfit, err := Edit(ingest.Sanitized{}, changes); !errors.Is(err, want) || len(unfit) != 0 {
			t.Errorf("%d items in each list: %v %v", items, err, unfit)
		}
	}

	stored, err := ingest.Stored("version: v1alpha1\nmachine:\n  certSANs: "+list(177500)+"\n  sysctls: {vm.x: y}\n",
		ingest.Declarations{})
	if err != nil {
		t.Fatal(err)
	}
	out, unfit, err := Edit(stored, []Change{unset("/machine/sysctls/vm.x")})
	if err != nil || len(unfit) != 0 || strings.Contains(string(out.Documents()), "vm.x") {
		t.Errorf("the stored text: %v %v", err, unfit)
	}

	// Nesting too. No row that the write takes nests so deep.
	deep := strings.Repeat("[", 130) + strings.Repeat("]", 130)
	if _, _, err := Edit(ingest.Sanitized{}, []Change{setTo("/machine/env/A", deep)}); !errors.Is(err, ErrTooLong) {
		t.Errorf("too deep: %v", err)
	}
}
