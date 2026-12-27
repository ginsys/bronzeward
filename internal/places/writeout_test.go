package places

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	coreconfig "github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/encoder"
	"github.com/siderolabs/talos/pkg/machinery/config/generate"
	"github.com/siderolabs/talos/pkg/machinery/config/machine"
	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// generated is a configuration as generation writes it for a contract, with fresh synthetic secrets,
// which no test prints.
func generated(t *testing.T, contract string, role machine.Type) string {
	t.Helper()
	vc, err := coreconfig.ParseContractFromVersion(contract)
	if err != nil {
		t.Fatal(err)
	}
	in, err := generate.NewInput("places", "https://192.0.2.20:6443", "1.37.1", generate.WithInstallDisk("/dev/sda"), generate.WithVersionContract(vc))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := in.Config(role)
	if err != nil {
		t.Fatal(err)
	}
	b, err := cfg.EncodeBytes(encoder.WithComments(encoder.CommentsDisabled))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// composed writes a result out and composes it with nothing over or under it. Each reference has the
// value "synthetic-" and what its secret is called.
func composed(t *testing.T, res Result) (map[string]any, error) {
	t.Helper()
	text, keys, err := res.WriteOut()
	if err != nil {
		return nil, err
	}
	values := map[string]provider.Value{}
	for name, secret := range keys {
		if values[name], err = provider.NewValue(provider.KindString, "synthetic-"+secret); err != nil {
			t.Fatal(err)
		}
	}
	r, err := ingest.Resolve(text, values)
	if err != nil {
		return nil, err
	}
	if _, err := compile.Compose(r, nil); err != nil {
		return nil, err
	}
	// What Compose made is closed to other packages. Over one text it is that text as the library loads
	// it and writes it again.
	cfg, err := r.Input().Config()
	if err != nil {
		return nil, err
	}
	b, err := cfg.EncodeBytes(encoder.WithComments(encoder.CommentsDisabled))
	return flat(t, string(b)), err
}

// flat is a text as "document|pointer" to its values and whole lists. What is empty is left out.
func flat(t *testing.T, text string) map[string]any {
	t.Helper()
	out := map[string]any{}
	d := yaml.NewDecoder(strings.NewReader(text))
	for {
		var doc map[string]any
		if d.Decode(&doc) != nil {
			return out
		}
		id := ""
		if kind, ok := doc["kind"].(string); ok {
			id = kind
			if name, ok := doc["name"].(string); ok {
				id += "/" + name
				delete(doc, "name")
			}
			delete(doc, "kind")
		} else {
			delete(doc, "version")
		}
		delete(doc, "apiVersion")
		var walk func(at string, v any)
		walk = func(at string, v any) {
			switch v := v.(type) {
			case map[string]any:
				for k, c := range v {
					walk(at+"/"+strings.NewReplacer("~", "~0", "/", "~1").Replace(k), c)
				}
			case nil:
			case []any:
				if len(v) > 0 {
					out[id+"|"+at] = v
				}
			default:
				out[id+"|"+at] = v
			}
		}
		walk("", doc)
	}
}

// byLibrary is what the Talos library itself changes in a case: it leaves out a 0, and writes a
// required field that no text gives as empty text.
var byLibrary = map[string]map[string]any{
	"0 over a number":                                                   {mtu: nil},
	"a document's own setting called version":                           {"KubeAuthenticationWebhookConfig|/kubeconfig": ""},
	"an empty block under a wider setting in it":                        {image: ""},
	"a delete takes an empty block, and a narrower setting in it stays": {image: ""},
}

// expected is what a machine must have: the generated configuration without what any text deletes, and
// over it the values of the winners, which want names by hand. It calls nothing of this package.
func (c rulesCase) expected(t *testing.T, base string) map[string]any {
	t.Helper()
	out := flat(t, base)
	texts := make([]map[string]any, len(c.texts))
	for i, x := range c.texts {
		texts[i] = flat(t, refName.ReplaceAllString(x.yaml, "synthetic-secret/$1@1"))
		for k := range texts[i] {
			if gone, ok := strings.CutSuffix(k, "/$patch"); ok {
				maps.DeleteFunc(out, func(o string, _ any) bool { return o == gone || strings.HasPrefix(o, gone+"/") })
			}
		}
	}
	for k, line := range c.want {
		var winner int
		if _, err := fmt.Sscan(line, &winner); err != nil {
			t.Fatal(err)
		}
		if v, ok := texts[winner][k]; ok {
			out[k] = v
		}
	}
	for k, v := range byLibrary[c.name] {
		if out[k] = v; v == nil {
			delete(out, k)
		}
	}
	return out
}

// spoiled is the result with a losing side in the place of each winner of the case, or without the
// winner where nothing lost.
func (c rulesCase) spoiled(res Result) Result {
	bad := res
	bad.Settings = nil
	for _, s := range res.Settings {
		if _, named := c.want[s.Key.Document+"|"+s.Key.Pointer]; named {
			i := slices.IndexFunc(s.Beats, func(b Side) bool { return !b.absent })
			if i < 0 {
				continue
			}
			s.Key, s.Winner, s.Beats = s.Beats[i].Key, s.Beats[i], nil
		}
		bad.Settings = append(bad.Settings, s)
	}
	return bad
}

// shows reports whether the case leaves something to see in the configuration.
func (c rulesCase) shows(want map[string]any) bool {
	for k, line := range c.want {
		if want[k] != nil || strings.Contains(line, "beats") {
			return true
		}
	}
	return false
}

func differing(a, b map[string]any) []string {
	var out []string
	all := maps.Clone(a)
	maps.Copy(all, b)
	for _, k := range slices.Sorted(maps.Keys(all)) {
		x, _ := json.Marshal(a[k])
		y, _ := json.Marshal(b[k])
		if !bytes.Equal(x, y) {
			out = append(out, k)
		}
	}
	return out
}

// TestWriteOut composes every case that the rules decide, over a generated configuration, on both
// contracts: every setting of the result is compared.
func TestWriteOut(t *testing.T) {
	for _, contract := range []string{"v1.14", "v1.15"} {
		bases := map[bool]string{false: generated(t, contract, machine.TypeControlPlane), true: generated(t, contract, machine.TypeWorker)}
		for _, c := range allCases {
			t.Run(contract+"/"+c.name, func(t *testing.T) {
				base := bases[c.worker]
				texts := []Text{}
				for _, x := range c.placed(t) {
					if x.At.Kind == Base {
						x.Body, _ = body(t, base) // the real one, in the place of the case's
					}
					texts = append(texts, x)
				}
				if !slices.ContainsFunc(texts, func(x Text) bool { return x.At.Kind == Base }) {
					s, _ := body(t, base)
					texts = append(texts, Text{At: Place{Kind: Base}, Body: s})
				}
				m, groups := c.machine()
				res, err := Decide(m, groups, texts)
				if err != nil {
					t.Fatal(err)
				}
				got, err := composed(t, res)
				if len(res.Refusals) > 0 { // the refusals themselves are TestDecide's
					if err == nil {
						t.Fatal("written out, though the rules refuse it")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				want := c.expected(t, base)
				if wrong := differing(got, want); len(wrong) > 0 {
					t.Fatalf("not as expected: %v", wrong)
				}
				// The control: with a losing side written for its winner, or a winner left out, it must fail.
				if bad, err := composed(t, c.spoiled(res)); err == nil && len(differing(bad, want)) == 0 && c.shows(want) {
					t.Error("a loser written, or a winner left out, passes too")
				}
			})
		}
	}
}

// finished gives the finished text of texts at the machine walnut, a worker.
func finished(t *testing.T, texts ...Text) (string, ingest.Declarations, map[string]string) {
	t.Helper()
	res, err := Decide(Machine{Name: "walnut", Role: "worker"}, nil, texts)
	if err != nil {
		t.Fatal(err)
	}
	s, keys, err := res.WriteOut()
	if err != nil {
		t.Fatal(err)
	}
	return string(s.Documents()), s.Declarations(), keys
}

func TestWriteOutText(t *testing.T) {
	all, one := Place{Kind: All}, Place{Kind: One, Name: "walnut"}
	at := func(p Place, y string) Text {
		s, keys := body(t, y)
		return Text{At: p, Body: s, Keys: keys}
	}
	for _, c := range []struct {
		name  string
		texts []Text
		want  string
	}{
		{"documents stand in the order of the texts, settings in the order of their keys",
			[]Text{at(one, "kind: B\nz: 1\ny: 1\n"), at(all, "kind: A\nx: 1\n---\nkind: B\na: 1\n")}, "kind: B\na: 1\ny: 1\nz: 1\n---\nkind: A\nx: 1\n"},
		{"what names a document is put together from every text",
			[]Text{at(all, "machine:\n  type: worker\n"), at(one, "version: v1alpha1\ncluster:\n  id: a\n")}, "version: v1alpha1\ncluster:\n  id: a\nmachine:\n  type: worker\n"},
		{"an alias is written as what it names", []Text{at(all, "kind: A\nx: &x [{y: 1}]\nz: *x\n")}, "kind: A\nx: [{y: 1}]\nz: [{y: 1}]\n"},
		{"a document that is only named, and a block that is only there", []Text{at(all, "kind: A\n---\nkind: B\nx: {}\n")}, "kind: A\n---\nkind: B\nx: {}\n"},
		{"a block and a document of nulls are there", []Text{at(all, "kind: A\nx: null\n---\nkind: B\nx: {y: null}\n")}, "kind: A\n---\nkind: B\nx: {}\n"},
		{"what a delete empties is still there", []Text{at(all, "kind: A\nx: {y: 1}\n"), at(one, "kind: A\nx: {y: {$patch: delete}}\n")}, "kind: A\nx: {}\n"},
		{"a delete of what nothing holds leaves nothing", []Text{at(all, "kind: A\nx: 1\n"), at(one, "kind: B\nx: {$patch: delete}\n")}, "kind: A\nx: 1\n"},
		{"a deleted block is not there", []Text{at(all, "kind: A\nx: {y: 1}\nz: 1\n"), at(one, "kind: A\nx: {$patch: delete}\n")}, "kind: A\nz: 1\n"},
		{"a deleted document is not there", []Text{at(all, "kind: A\nx: {y: 1}\n---\nkind: B\nz: 1\n"), at(one, "kind: A\n$patch: delete\n")}, "kind: B\nz: 1\n"},
		{"text that looks like a number stays text", []Text{at(all, "kind: A\nx: \"110\"\ny: 110\n")}, "kind: A\nx: \"110\"\ny: 110\n"},
	} {
		if got, _, _ := finished(t, c.texts...); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}

	res, err := Decide(Machine{Name: "walnut"}, nil, []Text{at(one, "kind: A\nx: {$patch: delete}\n")})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := res.WriteOut(); err == nil {
		t.Error("a result with nothing in it was written out")
	}
}

// TestWriteOutReferences: a name can stand for another secret in another text, also in an embedded
// document, and what a list or an embedded document holds is declared where it stands now.
func TestWriteOutReferences(t *testing.T) {
	text := func(p Place, secret, y string, embedded ...string) Text {
		d := ingest.Declarations{References: map[string]ingest.Reference{"a": {Kind: provider.KindString, Version: 1}}}
		for _, e := range embedded {
			d.Embedded = append(d.Embedded, ingest.Embedded{Path: e, Format: "yaml"})
		}
		s, err := ingest.Stored(y, d)
		if err != nil {
			t.Fatal(err)
		}
		return Text{At: p, Body: s, Keys: map[string]string{"a": secret}}
	}
	all, one := Place{Kind: All}, Place{Kind: One, Name: "walnut"}
	got, decl, keys := finished(t,
		text(all, "first@1", "kind: A\nx: !bwref a\n"),
		text(all, "first@1", "kind: A\ny: !bwref a\n"),
		text(one, "second@1", "kind: Z\n---\nkind: B\nfiles:\n  - contents: |\n      token: !bwref a\n", "doc[1]/files/0/contents"))
	if want := "kind: A\nx: !bwref a\ny: !bwref a\n---\nkind: Z\n---\nkind: B\nfiles:\n  - contents: |\n      token: !bwref a-2\n"; got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if want := map[string]string{"a": "first@1", "a-2": "second@1"}; !maps.Equal(keys, want) {
		t.Errorf("secrets %v, want %v", keys, want)
	}
	if want := []ingest.Embedded{{Path: "doc[2]/files/0/contents", Format: "yaml"}}; !slices.Equal(decl.Embedded, want) || len(decl.References) != 2 {
		t.Errorf("declared %v, want %v", decl, want)
	}
}

// TestWriteOutAsToday: where the order of today and the places say the same, the bytes are the same:
// what a delete empties, a document that is only named, and the order of the documents.
func TestWriteOutAsToday(t *testing.T) {
	base := generated(t, "v1.14", machine.TypeControlPlane)
	resolve := func(s ingest.Sanitized) ingest.Resolved {
		r, err := ingest.Resolve(s, nil)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	digest := func(base ingest.Resolved, over ...ingest.Resolved) [32]byte {
		m, err := compile.Compose(base, over)
		if err != nil {
			t.Fatal(err)
		}
		d, err := m.Digest()
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	image := "image: reg.example.test/web:1\n"
	for name, pair := range map[string][2]string{
		"values":                         {link("mtu: 9000\n"), link("mtu: 1500\n") + "---\n" + label("rack", "r1")},
		"the last setting of a block":    {web(image + "security:\n  profile: restricted\n"), web("security:\n  profile: " + gone + "\n")},
		"a block":                        {web(image + "security:\n  profile: restricted\n"), web("security: " + gone + "\n")},
		"the last setting of a document": {sink("192.0.2.9:4000"), sink(gone)},
		"a document":                     {web(image), web("$patch: delete\n")},
		"only named":                     {doc("KubeFlannelCNIConfig", ""), link("up: true\n")},
	} {
		under, _ := body(t, base)
		wide, _ := body(t, pair[0])
		narrow, _ := body(t, pair[1])
		res, err := Decide(Machine{Name: "walnut", Role: "controlplane"}, nil,
			[]Text{{At: Place{Kind: Base}, Body: under}, {At: Place{Kind: All}, Body: wide}, {At: Place{Kind: One, Name: "walnut"}, Body: narrow}})
		if err != nil {
			t.Fatal(err)
		}
		text, _, err := res.WriteOut()
		if err != nil {
			t.Fatal(err)
		}
		if digest(resolve(text)) != digest(resolve(under), resolve(wide), resolve(narrow)) {
			t.Errorf("%s: other bytes than today", name)
		}
	}
}
