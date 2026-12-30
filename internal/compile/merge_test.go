package compile

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"github.com/siderolabs/talos/pkg/machinery/config/configpatcher"
	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// measured is one document of a pair of the experiment's merge-pairs/, with what each version's
// talosctl kept of the two layers (evidence/merge-pairs.txt).
type measured struct {
	name, base, patch string
	kept              map[string]map[string][]string // by version, then key
}

const experiment = "../../experiments/talos-115-release/"

func measuredPairs(t *testing.T) []*measured {
	t.Helper()
	out, err := os.ReadFile(experiment + "evidence/merge-pairs.txt")
	if err != nil {
		t.Fatal(err)
	}
	document := func(pair, side, id string) string {
		b, err := os.ReadFile(experiment + "merge-pairs/" + pair + "." + side + ".yaml")
		if err != nil {
			t.Fatal(err)
		}
		kind, name, _ := strings.Cut(id, "/")
		for _, d := range strings.Split(string(b), "---\n") {
			if strings.Contains(d, "kind: "+kind+"\n") && strings.Contains(d, "name: "+name+"\n") {
				return d
			}
		}
		t.Fatalf("%s.%s holds no %s", pair, side, id)
		return ""
	}
	var pairs []*measured
	byName := map[string]*measured{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		label, rest, ok := strings.Cut(line, " patcher=")
		pair, id, two := strings.Cut(label, " ")
		version, rest, _ := strings.Cut(rest, " ")
		_, values, verdict := strings.Cut(rest, ":")
		if !ok || !two || !verdict {
			t.Fatalf("a line of the evidence does not read: %s", line)
		}
		m := byName[label]
		if m == nil {
			m = &measured{name: label, base: document(pair, "base", id), patch: document(pair, "patch", id), kept: map[string]map[string][]string{}}
			byName[label], pairs = m, append(pairs, m)
		}
		kept, key := map[string][]string{}, ""
		for _, word := range strings.Fields(values) {
			switch {
			case strings.HasSuffix(word, ":"):
				key = strings.TrimSuffix(word, ":")
			case word != "-" && word != "[]":
				kept[key] = append(kept[key], strings.Trim(word, `"`))
			}
		}
		if _, again := m.kept[version]; again {
			t.Fatalf("the evidence holds %s twice for %s", label, version)
		}
		m.kept[version] = kept
	}
	// Seven keys: the two of a container in four list forms, five sizes in twelve pairs.
	if len(pairs) != 68 {
		t.Fatalf("the evidence holds %d cases, want 68", len(pairs))
	}
	// A line that is missing would read as a version that keeps nothing.
	for _, m := range pairs {
		for _, version := range []string{"v1.14.9", "v1.15.0"} {
			if _, ok := m.kept[version]; !ok {
				t.Fatalf("the evidence holds no %s line for %s", version, m.name)
			}
		}
	}
	return pairs
}

func (m *measured) differs() bool {
	return !maps.EqualFunc(m.kept["v1.14.9"], m.kept["v1.15.0"], slices.Equal[[]string])
}

// layers is a composition of the generated configuration with each document as a fragment.
func layers(t *testing.T, documents ...string) Input {
	t.Helper()
	in := Input{Base: source(t, string(generatedBase(t)), ingest.Declarations{}, nil), Mode: ModeMetal, Contract: testContract}
	for i, d := range documents {
		s := source(t, d, ingest.Declarations{}, nil)
		s.Name = "layer-" + string(rune('a'+i))
		s.Revision += s.Name // two layers of one text are two revisions
		in.Fragments = append(in.Fragments, s)
	}
	return in
}

// The pinned library keeps what the v1.15.0 column says, so half of the evidence is checked on each
// run.
func TestMeasuredPairsOfThePinnedLibrary(t *testing.T) {
	for _, m := range measuredPairs(t) {
		base, err := configloader.NewFromBytes([]byte(m.base))
		if err != nil {
			t.Fatalf("%s: %v", m.name, err)
		}
		patch, err := configpatcher.LoadPatch([]byte(m.patch))
		if err != nil {
			t.Fatalf("%s: %v", m.name, err)
		}
		merged, err := configpatcher.StrategicMerge(base, patch.(configpatcher.StrategicMergePatch))
		if err != nil {
			t.Fatalf("%s: %v", m.name, err)
		}
		b, err := merged.Bytes()
		if err != nil {
			t.Fatalf("%s: %v", m.name, err)
		}
		var doc struct {
			Entrypoint   []string
			Args         []string
			Provisioning struct {
				MinSize string `yaml:"minSize"`
				MaxSize string `yaml:"maxSize"`
			}
		}
		if err := yaml.NewDecoder(bytes.NewReader(b)).Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
			t.Fatalf("%s: %v", m.name, err)
		}
		got := map[string][]string{"entrypoint": doc.Entrypoint, "args": doc.Args}
		for key, v := range map[string]string{"minSize": doc.Provisioning.MinSize, "maxSize": doc.Provisioning.MaxSize} {
			if v != "" {
				got[key] = []string{v}
			}
		}
		maps.DeleteFunc(got, func(_ string, v []string) bool { return len(v) == 0 })
		if !maps.EqualFunc(got, m.kept["v1.15.0"], slices.Equal[[]string]) {
			t.Errorf("%s: the pinned library keeps %q, the evidence says %q", m.name, got, m.kept["v1.15.0"])
		}
	}
}

// A composition is refused exactly where the two libraries keep different values of its two layers
// (ginsys/bronzeward#1212).
func TestCompileRefusesWhatTheTwoLibrariesMergeDifferently(t *testing.T) {
	// The documents of one pair are composed together, so that a refusal names every key of them
	// that differs.
	var order []string
	byPair := map[string][]*measured{}
	for _, m := range measuredPairs(t) {
		pair, _, _ := strings.Cut(m.name, " ")
		if byPair[pair] == nil {
			order = append(order, pair)
		}
		byPair[pair] = append(byPair[pair], m)
	}
	refused := 0
	compose := func(name string, documents []*measured) {
		var base, patch, differ []string
		for _, m := range documents {
			base, patch = append(base, m.base), append(patch, m.patch)
			if m.differs() {
				_, id, _ := strings.Cut(m.name, " ")
				differ = append(differ, strings.Replace(id, "/", " ", 1)+" at ")
			}
		}
		in := layers(t, strings.Join(base, "---\n"), strings.Join(patch, "---\n"))
		newerLibrary(t, "v1.14.9")
		if _, err := Compile(in); err != nil {
			t.Fatalf("%s, control, the library of the contract's own minor: %v", name, err)
		}
		newerLibrary(t, "v1.15.0")
		_, err := Compile(in)
		if len(differ) == 0 {
			if err != nil {
				t.Errorf("%s: both libraries keep the same, and it was refused: %v", name, err)
			}
			return
		}
		refused += len(differ)
		var e *Error
		if !errors.As(err, &e) || e.Rule != RuleMerge || len(e.Paths) != len(differ) {
			t.Errorf("%s: got %v, want a %s refusal of %d keys", name, err, RuleMerge, len(differ))
			return
		}
		for _, want := range differ {
			if !strings.Contains(e.Message, want) {
				t.Errorf("%s: message %q does not name %q", name, e.Message, want)
			}
		}
	}
	for _, pair := range order {
		if !slices.ContainsFunc(byPair[pair], keepsZero) {
			compose(pair, byPair[pair])
			continue
		}
		// The pinned library refuses a volume whose size it keeps as 0, before the merge is looked
		// at; only a logical volume composes. The others' settings are compared instead.
		for _, m := range byPair[pair] {
			if strings.Contains(m.name, " LVMLogicalVolumeConfig/") {
				compose(m.name, []*measured{m})
			} else if got := settingsDiffer(t, m); got != m.differs() {
				t.Errorf("%s: the settings differ: %v, the two libraries: %v", m.name, got, m.differs())
			}
		}
	}
	// Both list keys in all forms but a list over [], every size key with bytes before a percentage,
	// 0% included, and a logical volume's 0 before a percentage.
	if refused != 21 {
		t.Errorf("%d cases refused, want 21", refused)
	}
}

// keepsZero says that the pinned library keeps a size of 0 of m's two layers.
func keepsZero(m *measured) bool {
	return slices.Equal(m.kept["v1.15.0"]["maxSize"], []string{"0"})
}

// settingsDiffer is what mergeSettings says of m's two layers: the first keeps a value that the
// second replaces.
func settingsDiffer(t *testing.T, m *measured) bool {
	t.Helper()
	base, err := configloader.NewFromBytes([]byte(m.base))
	if err != nil {
		t.Fatalf("%s: %v", m.name, err)
	}
	patch, err := configpatcher.LoadPatch([]byte(m.patch))
	if err != nil {
		t.Fatalf("%s: %v", m.name, err)
	}
	later := mergeSettings(patch.(configpatcher.StrategicMergePatch).Documents()[0])
	for k, earlier := range mergeSettings(base.Documents()[0]) {
		if earlier.keeps && later[k].replaces {
			return true
		}
	}
	return false
}

const (
	webArgs  = "apiVersion: v1alpha1\nkind: ContainerConfig\nname: web\nimage: docker.io/library/nginx:1.27\nargs:\n  - --a\n"
	webOther = "apiVersion: v1alpha1\nkind: ContainerConfig\nname: web\nimage: docker.io/library/nginx:1.27\n"
	webGone  = "apiVersion: v1alpha1\nkind: ContainerConfig\nname: web\nargs:\n  $patch: delete\n"
	swapGone = "apiVersion: v1alpha1\nkind: SwapVolumeConfig\nname: swap\nprovisioning:\n  maxSize:\n    $patch: delete\n"
)

func swap(size string) string {
	return "apiVersion: v1alpha1\nkind: SwapVolumeConfig\nname: swap\nprovisioning:\n  diskSelector:\n    match: disk.transport == 'nvme'\n  minSize: 1GiB\n  maxSize: " + size + "\n"
}

// The refusal names the document, the key and every layer that sets it, and no value.
func TestCompileNamesTheLayersOfAMergeRefusal(t *testing.T) {
	newerLibrary(t, "v1.15.0")
	e := refusal(t, layers(t, webArgs, webOther, webArgs), RuleMerge, "--a")
	if e.Input != "fragment[2]" || len(e.Paths) != 1 || !strings.HasSuffix(e.Paths[0], "/args") {
		t.Fatalf("input %q, paths %q", e.Input, e.Paths)
	}
	want := "a Talos v1.14 node merges a key of this configuration differently: ContainerConfig web at " + e.Paths[0] +
		" is set by layer-a, layer-c: set it in one layer"
	if e.Message != want {
		t.Errorf("message %q, want %q", e.Message, want)
	}

	in := layers(t, webArgs)
	in.Base = source(t, string(generatedBase(t))+"---\n"+webArgs, ingest.Declarations{}, nil)
	e = refusal(t, in, RuleMerge)
	if e.Input != "fragment[0]" || !strings.Contains(e.Message, "is set by the import base, layer-a:") {
		t.Errorf("input %q, message %q", e.Input, e.Message)
	}

	// A percentage between two byte sizes is overridden by both libraries; a last one is not.
	if _, err := Compile(layers(t, swap("1GiB"), swap("50%"), swap("2GiB"))); err != nil {
		t.Errorf("control, a byte size last: %v", err)
	}
	e = refusal(t, layers(t, swap("50%"), swap("2GiB"), swap("80%")), RuleMerge)
	if !strings.Contains(e.Message, "SwapVolumeConfig swap at ") || !strings.Contains(e.Message, "is set by layer-a, layer-b, layer-c:") {
		t.Errorf("message %q", e.Message)
	}
}

// A layer that sets a key in two of its documents is named once.
func TestCompileNamesALayerOfAMergeRefusalOnce(t *testing.T) {
	newerLibrary(t, "v1.15.0")
	twice := webArgs + "---\n" + webArgs
	for _, c := range []struct {
		fragments []string
		want      string
	}{
		{[]string{webOther, twice}, " is set more than once by layer-b: set it once"},
		{[]string{webArgs, twice}, " is set by layer-a, layer-b: set it in one layer"},
	} {
		e := refusal(t, layers(t, c.fragments...), RuleMerge)
		if !strings.HasSuffix(e.Message, c.want) {
			t.Errorf("message %q, want it to end %q", e.Message, c.want)
		}
	}
}

// A layer's documents hold together only as a whole: here its first configures a link that is
// still the peer of a veth pair, and its second renames that peer.
func TestCompileMergesALayerThatHoldsTogetherOnlyWhole(t *testing.T) {
	const (
		veth = "apiVersion: v1alpha1\nkind: VethConfig\nname: veth0\npeer:\n  name: %s\n"
		link = "apiVersion: v1alpha1\nkind: LinkConfig\nname: veth-a\nmtu: 1400\n"
	)
	in := layers(t, fmt.Sprintf(veth, "veth-a"), link+"---\n"+fmt.Sprintf(veth, "veth-b"))
	newerLibrary(t, "v1.14.9")
	if _, err := Compile(in); err != nil {
		t.Fatalf("control, the library of the contract's own minor: %v", err)
	}
	newerLibrary(t, "v1.15.0")
	if _, err := Compile(in); err != nil {
		t.Errorf("no merged key is set: %v", err)
	}
}

// A delete of a document that is not there deletes nothing, and so ends no key's history. Here the
// library reads the delete's apiVersion as the alias's name, which makes it another document. An input
// check refuses such a text now; one stored before it still composes this way.
func TestCompileKeepsTheHistoryUnderAnUnmatchedDelete(t *testing.T) {
	newerLibrary(t, "v1.15.0")
	other, err := ingest.Stored("image: &other v1alpha1\napiVersion: *other\nkind: ContainerConfig\nname: web\nargs:\n  $patch: delete\n",
		ingest.Declarations{})
	if err != nil {
		t.Fatal(err)
	}
	in := layers(t, webArgs, webArgs, webArgs)
	in.Fragments[1].Text = other
	refusal(t, in, RuleMerge)
}

// What a layer deletes no later layer merges with, and another name is another document.
func TestCompileMergesNoDeletedOrOtherDocument(t *testing.T) {
	newerLibrary(t, "v1.15.0")
	for name, fragments := range map[string][]string{
		"args deleted in between": {webArgs, webGone, webArgs},
		"size deleted in between": {swap("1GiB"), swapGone, swap("50%")},
		"another name":            {webArgs, strings.Replace(webArgs, "name: web", "name: api", 1)},
		"one layer":               {webArgs, webOther},
	} {
		if _, err := Compile(layers(t, fragments...)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A document's and a layer's name that hold a resolved value are left out (compilation.md §8.3).
func TestMergeRefusalRedactsValues(t *testing.T) {
	const secret = "secretcontainer"
	red := newRedactor([]Source{{Values: map[string]provider.Value{"app/v": value(t, provider.KindString, secret)}}})
	found := []conflict{{kind: "ContainerConfig", name: secret, at: ingest.Path{Doc: 1, Pointer: []string{"args"}}, layers: []int{0, 1}}}
	e := mergeError("v1.14", found, []Source{{}, {Name: secret}}, red)
	if e.Rule != RuleMerge || e.Input != "fragment[0]" || strings.Contains(e.Error(), secret) {
		t.Fatalf("the refusal quotes a value or has the wrong rule or input: %v", e)
	}
	if want := "ContainerConfig " + redactedToken + " at doc[1]/args is set by the import base, " + redactedToken + ":"; !strings.Contains(e.Message, want) {
		t.Errorf("message %q lacks %q", e.Message, want)
	}

	const spanning = "set by the import"
	red = newRedactor([]Source{{Values: map[string]provider.Value{"app/v": value(t, provider.KindString, spanning)}}})
	e = mergeError("v1.14", found, []Source{{}, {}}, red)
	if strings.Contains(e.Message, spanning) || e.Message == "" || !slices.Equal(e.Paths, []string{"doc[1]/args"}) {
		t.Errorf("a value spelled across the parts: %q, paths %q", e.Message, e.Paths)
	}
}
