package api

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	coreconfig "github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/encoder"
	"github.com/siderolabs/talos/pkg/machinery/config/generate"
	"github.com/siderolabs/talos/pkg/machinery/config/machine"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
	"github.com/ginsys/bronzeward/internal/provider"
)

func yamlDoc(kind, body string) string { return "apiVersion: v1alpha1\nkind: " + kind + "\n" + body }
func label(k, v string) string         { return yamlDoc("KubeNodeConfig", "labels:\n  "+k+": "+v+"\n") }
func times(list string) string         { return yamlDoc("TimeSyncConfig", "ntp:\n  servers: "+list+"\n") }
func web(body string) string           { return yamlDoc("ContainerConfig", "name: web\n"+body) }
func external(url string) string {
	return yamlDoc("KubeExternalManifestConfig", "name: extra\nurl: "+url+"\n")
}
func probe(path, content string) string {
	return yamlDoc("ExtensionServiceConfig", "name: probe\nconfigFiles:\n  - mountPath: "+path+"\n    content: "+content+"\n")
}

type shapeText struct{ layer, text string }

// storedShape is a machine as it can be stored: what it was imported with beside the generated settings,
// what a split moved out of that, and its fragments in today's order. want is each setting that places do
// not decide as today's order does, with the text that wins by that order, the import base being 0:
// written by hand.
type storedShape struct {
	name, extra string
	moved       []string
	fragments   []shapeText
	want        map[string]int
	forms       string // what stands in two forms
}

const (
	tier          = "KubeNodeConfig|/labels/tier"
	duty          = "KubeNodeConfig|/labels/duty"
	owner         = "KubeNodeConfig|/labels/own"
	servers       = "TimeSyncConfig|/ntp/servers"
	accessSetting = "ContainerConfig/web|/security/machinedAccess"
	address       = "KubeExternalManifestConfig/extra|/url"
	files         = "ExtensionServiceConfig/probe|/configFiles"
)

var (
	importedWith = label("tier", "base") + "---\n" + label("duty", "api") + "---\n" + label("own", "yes")
	splitMore    = "---\n" + times("[a.example.test]") + "---\n" + web("image: reg.example.test/web:1\nsecurity:\n  machinedAccess: true\n")
	movedLabels  = []string{tier, duty}
	movedMore    = []string{tier, duty, servers, "ContainerConfig|/security/machinedAccess"}
)

var storedShapes = []storedShape{
	{name: "an old field from the cluster and its newer document from the role", forms: "[{doc[0]/machine/sysctls/vm.x SysctlConfig [1] [2]}]",
		fragments: []shapeText{{"cluster", "machine:\n  sysctls: {vm.x: \"1\"}\n"}, {"role", yamlDoc("SysctlConfig", "params: {vm.x: \"2\"}\n")}}},
	{name: "split, and a second cluster fragment differs", extra: importedWith, moved: movedLabels,
		fragments: []shapeText{{"cluster", label("tier", "base")}, {"cluster", label("tier", "new")}, {"role", label("duty", "api")}},
		want:      map[string]int{tier: 2}},
	{name: "split, and a second cluster fragment has another list", extra: times("[a.example.test]"), moved: []string{servers},
		fragments: []shapeText{{"cluster", times("[a.example.test]")}, {"cluster", times("[b.example.test]")}},
		want:      map[string]int{servers: together}},
	{name: "split into cluster and role", extra: importedWith + splitMore, moved: movedMore,
		fragments: []shapeText{{"cluster", label("tier", "base") + splitMore}, {"role", label("duty", "api")}}},
	{name: "split, the role changes a cluster value", extra: importedWith, moved: movedLabels,
		fragments: []shapeText{{"cluster", label("tier", "base")}, {"role", label("tier", "cp")}}},
	{name: "split, a workload fragment over the role's", extra: importedWith, moved: movedLabels,
		fragments: []shapeText{{"cluster", label("tier", "base")}, {"role", label("duty", "api")}, {"workload", label("duty", "store")}}},
	{name: "split, an override over the cluster's", extra: importedWith, moved: movedLabels,
		fragments: []shapeText{{"cluster", label("tier", "base")}, {"role", label("duty", "api")}, {"override", label("tier", "one")}}},
	{name: "a cluster fragment over an imported value", extra: importedWith,
		fragments: []shapeText{{"cluster", label("tier", "new")}},
		want:      map[string]int{tier: 1}},
	{name: "an override over an imported value", extra: importedWith,
		fragments: []shapeText{{"override", label("own", "no")}},
		want:      map[string]int{owner: 1}},
	{name: "a role fragment restates a container without its yes/no setting",
		fragments: []shapeText{{"cluster", web("image: reg.example.test/web:1\nsecurity:\n  machinedAccess: true\n")},
			{"role", web("image: reg.example.test/web:2\nsecurity:\n  profile: restricted\n")}},
		want: map[string]int{accessSetting: together}},
	{name: "a role fragment gives an address with fewer parts",
		fragments: []shapeText{{"cluster", external("https://example.test/a.yaml?v=1")}, {"role", external("https://example.test")}},
		want:      map[string]int{address: together}},
	{name: "an empty block", fragments: []shapeText{{"cluster", "machine:\n  features:\n    imageCache: {}\n"}, {"role", label("tier", "a")}}},
	{name: "global and cluster differ", fragments: []shapeText{{"global", label("tier", "a")}, {"cluster", label("tier", "b")}},
		want: map[string]int{tier: 2}},
	{name: "an empty block after two values", fragments: []shapeText{{"cluster", label("tier", "a")}, {"cluster", label("tier", "b")}, {"cluster", yamlDoc("KubeNodeConfig", "labels: {}\n")}},
		want: map[string]int{tier: 2}},
	{name: "global and site equal", fragments: []shapeText{{"global", label("tier", "a")}, {"site", label("tier", "a")}}},
	{name: "global and cluster each add time servers",
		fragments: []shapeText{{"global", times("[a.example.test]")}, {"cluster", times("[b.example.test]") + "---\n" + label("disk", "d")}},
		want:      map[string]int{servers: together}},
	{name: "a cluster fragment adds a time server to the imported ones", extra: times("[a.example.test]"),
		fragments: []shapeText{{"cluster", times("[b.example.test]") + "---\n" + label("disk", "d")}},
		want:      map[string]int{servers: together}},
	{name: "one fragment gives a document twice, differently", fragments: []shapeText{{"cluster", label("tier", "a") + "---\n" + label("tier", "b") + "---\n" + label("disk", "d")}},
		want: map[string]int{tier: 1}},
	{name: "one fragment gives a list twice, over the imported one", extra: times("[a.example.test]"),
		fragments: []shapeText{{"cluster", times("[b.example.test]") + "---\n" + times("[c.example.test]") + "---\n" + label("disk", "d")}},
		want:      map[string]int{servers: together}},
	{name: "one fragment gives a list twice, and nothing else gives it",
		fragments: []shapeText{{"cluster", times("[b.example.test]") + "---\n" + times("[c.example.test]") + "---\n" + label("disk", "d")}},
		want:      map[string]int{servers: together}},
	{name: "a fragment deletes a document, and one after it gives a list twice", extra: times("[a.example.test]"),
		fragments: []shapeText{{"cluster", yamlDoc("TimeSyncConfig", "$patch: delete\n")}, {"cluster", times("[b.example.test]") + "---\n" + times("[c.example.test]")}},
		want:      map[string]int{servers: together}},
	{name: "one fragment gives an empty document and deletes it", fragments: []shapeText{{"cluster", yamlDoc("TimeSyncConfig", "") + "---\n" + yamlDoc("TimeSyncConfig", "$patch: delete\n") + "---\n" + label("disk", "d")}},
		want: map[string]int{"TimeSyncConfig|": 1}},
	{name: "one fragment gives an empty document twice", fragments: []shapeText{{"cluster", yamlDoc("TimeSyncConfig", "") + "---\n" + yamlDoc("TimeSyncConfig", "")}}},
	{name: "an imported setting in two forms, and a fragment sets the old one again", extra: "machine:\n  sysctls: {vm.x: \"1\"}\n---\n" + yamlDoc("SysctlConfig", "params: {vm.x: \"2\"}\n"),
		forms:     "[{doc[0]/machine/sysctls/vm.x SysctlConfig [0 1] [0]}]",
		fragments: []shapeText{{"cluster", "machine:\n  sysctls: {vm.x: \"3\"}\n"}},
		want:      map[string]int{"|/machine/sysctls/vm.x": 1}},
	{name: "one fragment gives a document twice, with other settings",
		fragments: []shapeText{{"cluster", "machine:\n  sysctls: {vm.x: \"1\"}\n---\nmachine:\n  sysctls: {vm.y: \"2\"}\n"}}},
	{name: "a keyed list from the cluster and from the role",
		fragments: []shapeText{{"cluster", probe("/a", "x") + "---\n" + label("disk", "d")}, {"role", probe("/b", "y")}},
		want:      map[string]int{files: together}},
}

func shapeBase(t testing.TB, contract string, kind machine.Type) string {
	t.Helper()
	vc, err := coreconfig.ParseContractFromVersion(contract)
	if err != nil {
		t.Fatal(err)
	}
	in, err := generate.NewInput("places", "https://192.0.2.20:6443", "1.37.1", generate.WithInstallDisk("/dev/sda"), generate.WithVersionContract(vc), generate.WithSecretsBundle(testSecrets(t, vc)))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := in.Config(kind)
	if err != nil {
		t.Fatal(err)
	}
	out, err := cfg.EncodeBytes(encoder.WithComments(encoder.CommentsDisabled))
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func storedAs(t testing.TB, text string) ingest.Sanitized {
	t.Helper()
	s, err := ingest.Stored(text, ingest.Declarations{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// build is the shape as a snapshot gives it.
func (s storedShape) build(t testing.TB, generated string) standingMachine {
	t.Helper()
	parts := []compile.Part{{Text: storedAs(t, generated)}}
	if s.extra != "" {
		parts = append(parts, compile.Part{Text: storedAs(t, s.extra)})
	}
	var p compile.Preview
	c, err := p.Compose(parts)
	if err != nil {
		t.Fatal(err)
	}
	imported := c.Text
	if len(s.moved) > 0 {
		leaves, err := ingest.Leaves(imported)
		if err != nil {
			t.Fatal(err)
		}
		var paths []string
		for _, l := range leaves {
			if slices.Contains(s.moved, l.Kind+"|"+l.Pointer) {
				paths = append(paths, l.Path)
			}
		}
		if imported, err = ingest.Thin(imported.Documents(), ingest.Declarations{}, paths); err != nil {
			t.Fatal(err)
		}
	}
	m := snapshotMachine{machine: "m", importBase: "ibr", role: ingest.MachineRole([]byte(generated))}
	sources := map[string]storedSource{"ibr": {document: string(imported.Documents())}}
	for i, f := range s.fragments {
		id := fmt.Sprintf("frv%d", i)
		m.fragments = append(m.fragments, id)
		sources[id] = storedSource{name: id, layer: f.layer, document: f.text}
	}
	return standingMachine{snapshotMachine: m, sources: sources}
}

// TestStoredReadAsPlaces: each stored shape, read as places, composes to what today's order gives.
func TestStoredReadAsPlaces(t *testing.T) {
	for _, contract := range []string{"v1.14", "v1.15"} {
		for kind, role := range map[machine.Type]string{machine.TypeControlPlane: "controlplane", machine.TypeWorker: "worker"} {
			generated := shapeBase(t, contract, kind)
			for _, s := range storedShapes {
				t.Run(contract+"/"+role+"/"+s.name, func(t *testing.T) {
					at, texts, err := storedTexts(s.build(t, generated))
					if err != nil {
						t.Fatal(err)
					}
					if at.Role != role {
						t.Fatalf("role %q", at.Role)
					}
					got, err := readAsPlaces(at, texts)
					if err != nil {
						t.Fatal(err)
					}
					if got.unread != "" {
						t.Fatalf("%s at %v; by %v", got.unread, got.at, got.by)
					}
					by := byName(got)
					if forms := fmt.Sprint(got.twoForms); forms != cmp.Or(s.forms, "[]") {
						t.Errorf("in two forms: %s", forms)
					}
					if !maps.Equal(by, s.want) {
						t.Errorf("got %v, want %v", by, s.want)
					}
				})
			}
		}
	}
}

// byName is what today's order decides, each setting by its document and path.
func byName(p readPlaces) map[string]int {
	out := map[string]int{}
	for k, text := range p.by {
		out[k.Document+"|"+k.Pointer] = text
	}
	return out
}

// TestImportedIsOwn: by the rules of places the import base is the machine's own text, so it wins over an
// attached override. Today the override wins, and that stands.
func TestImportedIsOwn(t *testing.T) {
	s := storedShape{extra: importedWith, fragments: []shapeText{{"override", label("own", "no")}}}
	at, texts, err := storedTexts(s.build(t, shapeBase(t, "v1.15", machine.TypeWorker)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := readAsPlaces(at, texts)
	if err != nil || len(got.decided.Refusals) > 0 {
		t.Fatalf("refusals %+v, %v", got.decided.Refusals, err)
	}
	of := func(r places.Result) string {
		i := slices.IndexFunc(r.Settings, func(s places.Setting) bool { return s.Key.Document+"|"+s.Key.Pointer == owner })
		return r.Settings[i].Winner.Node.Value
	}
	if of(got.decided) != "yes" || of(got.result) != "no" {
		t.Errorf("by place %q, by today's order %q", of(got.decided), of(got.result))
	}
}

// TestJoinedSecret: a list that Talos joins from two texts keeps the reference to its secret, with its name,
// inside an embedded document too. A file is declared as an embedded document only where that is sure.
func TestJoinedSecret(t *testing.T) {
	secret := map[string]ingest.Reference{"a": {Kind: provider.KindString, Version: 1}}
	for name, c := range map[string]struct {
		content, other, format string
		refs                   map[string]ingest.Reference
		declared               int
	}{
		"as the content":                 {"!bwref a", "y", "", secret, 0},
		"inside yaml":                    {"|\n      token: !bwref a", "y", "yaml", secret, 1},
		"inside json":                    {"|\n      token: !bwref a", "y", "json", secret, 1},
		"a document with no secret":      {"'{\"token\":\"x\"}'", "y", "json", nil, 1},
		"the same text as ordinary text": {"'{\"token\":\"x\"}'", "|\n      {\"token\":\"x\"}", "json", nil, 0},
		"an anchor inside a document":    {"|\n      x: &v hello\n      y: *v", "y", "yaml", nil, 1},
		"a document under an alias too":  {"&file 'token: !bwref a'\n  - mountPath: /c\n    content: *file", "y", "yaml", secret, 2},
	} {
		decl := ingest.Declarations{References: c.refs}
		if c.format != "" {
			decl.Embedded = []ingest.Embedded{{Path: "doc[0]/configFiles/0/content", Format: c.format}}
		}
		got := withSecret(t, probe("/a", c.content), probe("/b", c.other), decl)
		if got.unread != "" || !maps.Equal(byName(got), map[string]int{files: together}) {
			t.Errorf("%s: unread %q, by %v", name, got.unread, byName(got))
			continue
		}
		i := slices.IndexFunc(got.result.Settings, func(s places.Setting) bool { return s.Key.Document+"|"+s.Key.Pointer == files })
		if secret := got.result.Secret(got.result.Settings[i].Winner); secret != (c.refs != nil) {
			t.Errorf("%s: read as a secret: %t", name, secret)
		}
		text, keys, err := got.result.WriteOut()
		want := map[string]string{}
		for n := range c.refs {
			want[n] = "s1"
		}
		if err != nil || !maps.Equal(keys, want) || len(text.Declarations().Embedded) != c.declared {
			t.Errorf("%s: the secrets of the result are %v, its documents %v, %v", name, keys, text.Declarations().Embedded, err)
		}
	}
}

// TestAnchorBesideSecret: in an embedded document that holds a secret, the reference is written back without
// the anchors of the document. The machine is named, and no value comes out.
func TestAnchorBesideSecret(t *testing.T) {
	got := withSecret(t, probe("/a", "|\n      token: !bwref a\n      x: &v hello\n      y: *v"), probe("/b", "y"), ingest.Declarations{
		References: map[string]ingest.Reference{"a": {Kind: provider.KindString, Version: 1}},
		Embedded:   []ingest.Embedded{{Path: "doc[0]/configFiles/0/content", Format: "yaml"}}})
	if got.unread != unreadDifferent {
		t.Errorf("unread %q", got.unread)
	}
}

// TestSecretTakenApart: Talos puts the address of a manifest together from two texts. Where one is a secret,
// no reference can stand for a part of it, so the machine is named and no made-up text comes out.
func TestSecretTakenApart(t *testing.T) {
	got := withSecret(t, external("https://example.test/a"), external("!bwref a"),
		ingest.Declarations{References: map[string]ingest.Reference{"a": {Kind: provider.KindString, Version: 1}}})
	if got.unread != unreadToday || len(got.result.Settings) > 0 {
		t.Errorf("unread %q, %d settings", got.unread, len(got.result.Settings))
	}
}

// TestSecretName: a setting in two forms is reported by its name. Where a secret is that name, the machine is
// named, and the report holds no made-up text.
func TestSecretName(t *testing.T) {
	at := places.Machine{Name: "m", Role: "worker"}
	for old, newer := range map[string]string{
		"    kernel:\n        modules: [{name: !bwref a}]\n":                     yamlDoc("KernelModuleConfig", "name: !bwref a\n"),
		"    network:\n        interfaces: [{interface: !bwref a, mtu: 1500}]\n": yamlDoc("LinkConfig", "name: !bwref a\nmtu: 1400\n"),
	} {
		var texts []placedText
		for _, s := range []string{strings.Replace(shapeBase(t, "v1.15", machine.TypeWorker), "machine:\n", "machine:\n"+old, 1), newer} {
			body, err := ingest.Stored(s, ingest.Declarations{References: map[string]ingest.Reference{"a": {Kind: provider.KindString, Version: 1}}})
			if err != nil {
				t.Fatal(err)
			}
			texts = append(texts, placedText{Text: places.Text{At: placeOf("cluster", at), Own: len(texts) == 0, Body: body, Keys: map[string]string{"a": "s1"}}})
		}
		if got, err := readAsPlaces(at, texts); err != nil || got.unread != unreadToday || len(got.twoForms) > 0 {
			t.Errorf("unread %q, two forms %v, %v", got.unread, got.twoForms, err)
		}
	}
}

// withSecret reads a worker with two cluster fragments; the declarations are those of the one that holds
// the reference or the embedded document, the first where neither holds a reference.
func withSecret(t *testing.T, first, second string, decl ingest.Declarations) readPlaces {
	t.Helper()
	at := places.Machine{Name: "m", Role: "worker"}
	texts := []placedText{{Text: places.Text{At: placeOf("", at), Own: true, Body: storedAs(t, shapeBase(t, "v1.15", machine.TypeWorker))}}}
	holds := !strings.Contains(second, "!bwref")
	for _, s := range []string{first, second} {
		p := placedText{Text: places.Text{At: placeOf("cluster", at)}}
		if holds {
			var err error
			if p.Body, err = ingest.Stored(s, decl); err != nil {
				t.Fatal(err)
			}
			p.Keys = map[string]string{"a": "s1"}
		} else {
			p.Body = storedAs(t, s)
		}
		holds = !holds
		texts = append(texts, p)
	}
	got, err := readAsPlaces(at, texts)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TestDocumentOrder: a document that one fragment deletes and the next one gives again stands last today.
// The settings are the same and the order is not, so the machine is named, with the document.
func TestDocumentOrder(t *testing.T) {
	s := storedShape{extra: label("tier", "a") + "---\n" + times("[a.example.test]"),
		fragments: []shapeText{{"cluster", yamlDoc("KubeNodeConfig", "$patch: delete\n")}, {"cluster", label("tier", "a")}}}
	at, texts, err := storedTexts(s.build(t, shapeBase(t, "v1.15", machine.TypeWorker)))
	if err != nil {
		t.Fatal(err)
	}
	got, err := readAsPlaces(at, texts)
	if err != nil || got.unread != unreadDifferent || len(got.at) == 0 {
		t.Errorf("unread %q at %v, %v", got.unread, got.at, err)
	}
}

// TestStoredSecrets reads fragments with secrets and embedded documents over a generated configuration.
func TestStoredSecrets(t *testing.T) {
	base := storedAs(t, shapeBase(t, "v1.15", machine.TypeControlPlane))
	at := places.Machine{Name: "m", Role: "controlplane"}
	probeFile := yamlDoc("ExtensionServiceConfig", "name: probe\nconfigFiles:\n  - mountPath: /a\n    content: |\n      %s\n")
	token, plain, labelled := fmt.Sprintf(probeFile, "token: !bwref a"), fmt.Sprintf(probeFile, `{"a": "b"}`), yamlDoc("KubeNodeConfig", "labels: {x: !bwref a}\n")
	type stored struct{ layer, text, secret, format string }
	for _, c := range []struct {
		name   string
		kind   provider.Kind
		texts  []stored
		unread string
		want   map[string]int
	}{
		{"one secret in two files", provider.KindString, []stored{{"cluster", token, "s1", "yaml"}, {"role", token, "s1", "yaml"}}, "", nil},
		{"two secrets in one file", provider.KindString, []stored{{"cluster", token, "s1", "yaml"}, {"role", token, "s2", "yaml"}}, "", map[string]int{files: 2}},
		{"two secrets in one setting", provider.KindString, []stored{{"global", labelled, "s1", ""}, {"cluster", labelled, "s2", ""}}, "", map[string]int{"KubeNodeConfig|/labels/x": 2}},
		{"one content in two formats", provider.KindString, []stored{{"cluster", plain, "", "yaml"}, {"cluster", plain, "", "json"}}, "", map[string]int{files: 2}},
		{"a secret as a duration", provider.KindString, []stored{{"cluster", yamlDoc("TimeSyncConfig", "bootTimeout: !bwref a\n"), "s1", ""}}, unreadToday, nil},
		{"a secret that is a block", provider.KindMapping, []stored{{"cluster", yamlDoc("KubeNodeConfig", "labels: !bwref a\n"), "s1", ""}}, unreadSecret, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			texts := []placedText{{Text: places.Text{At: placeOf("", at), Own: true, Body: base}}}
			for _, s := range c.texts {
				d, keys := ingest.Declarations{References: map[string]ingest.Reference{}}, map[string]string{}
				if s.secret != "" {
					d.References["a"], keys["a"] = ingest.Reference{Kind: c.kind, Version: 1}, s.secret
				}
				if s.format != "" {
					d.Embedded = []ingest.Embedded{{Path: "doc[0]/configFiles/0/content", Format: s.format}}
				}
				body, err := ingest.Stored(s.text, d)
				if err != nil {
					t.Fatal(err)
				}
				texts = append(texts, placedText{layer: s.layer, Text: places.Text{At: placeOf(s.layer, at), Body: body, Keys: keys}})
			}
			got, err := readAsPlaces(at, texts)
			if err != nil || got.unread != c.unread || !maps.Equal(byName(got), c.want) {
				t.Errorf("unread %q, by %v, %v; want %q, %v", got.unread, byName(got), err, c.unread, c.want)
			}
		})
	}
}
