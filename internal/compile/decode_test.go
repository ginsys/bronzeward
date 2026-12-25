package compile

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/config/configloader"

	"github.com/ginsys/bronzeward/internal/contract"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

func scalarShape() *Shape { return &Shape{Kind: "scalar"} }

func structShape(fields map[string]*Shape) *Shape { return &Shape{Kind: "struct", Fields: fields} }

// handDocuments is a small contract written by hand: every node kind the walk knows.
func handDocuments() Documents {
	meta := func(more map[string]*Shape) *Shape {
		f := map[string]*Shape{"apiVersion": scalarShape(), "kind": scalarShape()}
		maps.Copy(f, more)
		return structShape(f)
	}
	return Documents{
		"v1alpha1": {"": structShape(map[string]*Shape{
			"version": scalarShape(),
			"machine": structShape(map[string]*Shape{
				"type":       scalarShape(),
				"nodeLabels": {Kind: "map", Elem: scalarShape()},
			}),
		})},
		"Thing": {"v1alpha1": meta(map[string]*Shape{
			"name":   scalarShape(),
			"rows":   {Kind: "list", Elem: structShape(map[string]*Shape{"a": scalarShape()})},
			"free":   {Kind: "any"},
			"labels": {Kind: "map", Elem: scalarShape()},
			"own":    {Kind: "struct", Fields: map[string]*Shape{}, Custom: true},
		})},
	}
}

// shown is each refused place as "kind path", "?" leading an unknown kind.
func shown(places []place) []string {
	var out []string
	for _, p := range places {
		s := p.kind + " " + p.path.String()
		if p.unknownKind {
			s = "?" + s
		}
		out = append(out, s)
	}
	return out
}

func TestUndecodableByShape(t *testing.T) {
	const thing = "apiVersion: v1alpha1\nkind: Thing\n"
	for _, c := range []struct {
		name, stream string
		want         []string
	}{
		{"known fields", thing + "name: a\nrows:\n  - a: 1\n", nil},
		{"unknown top field", thing + "zz: 1\n", []string{"Thing doc[0]/zz"}},
		{"unknown field in a list row", thing + "rows:\n  - a: 1\n  - zz: 1\n", []string{"Thing doc[0]/rows/1/zz"}},
		{"multi-document stream", thing + "---\n" + thing + "zz: 1\n", []string{"Thing doc[1]/zz"}},
		{"unknown kind", "apiVersion: v1alpha1\nkind: Other\nzz: 1\n", []string{"?Other doc[0]"}},
		{"unknown version", "apiVersion: v1alpha2\nkind: Thing\n", []string{"?Thing doc[0]"}},
		{"kind without apiVersion", "kind: Thing\n", []string{"?Thing doc[0]"}},
		{"legacy document", "version: v1alpha1\nmachine:\n  type: worker\n", nil},
		{"legacy document, unknown field", "version: v1alpha1\nmachine:\n  zz: 1\n", []string{"v1alpha1 doc[0]/machine/zz"}},
		{"legacy kind, any apiVersion", "apiVersion: other\nkind: v1alpha1\nversion: v1alpha1\n", []string{"v1alpha1 doc[0]/apiVersion", "v1alpha1 doc[0]/kind"}},
		{"free-form map", thing + "labels:\n  any/key: v\n", nil},
		{"any", thing + "free:\n  deep:\n    - x: 1\n", nil},
		{"embedded document is a string", thing + "name: |\n  kind: Other\n  zz: 1\n", nil},
		{"empty document", "---\n---\n" + thing, nil},
		{"null value of a field", thing + "rows:\n", nil},
		{"mapping where a scalar is", thing + "name:\n  zz: 1\n", []string{"Thing doc[0]/name"}},
		{"sequence where a struct is", thing + "rows:\n  - - 1\n", []string{"Thing doc[0]/rows/0"}},
		{"custom type accepts a sequence", thing + "own:\n  - 1\n", nil},
		{"alias", thing + "rows: &r\n  - zz: 1\nfree: *r\n", []string{"Thing doc[0]/rows/0/zz"}},
		{"non-scalar key", thing + "? [a]\n: 1\n", []string{"Thing doc[0]"}},
		{"document that is no mapping", "- 1\n", []string{"? doc[0]"}},
	} {
		places, err := undecodable(handDocuments(), nil, []byte(c.stream))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		} else if got := shown(places); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// Behaviour 4 of ginsys/bronzeward#1212 (chosen): a contract joins the list only with its data.
func TestDecodeDataCoversTheSupportedContracts(t *testing.T) {
	var listed []string
	for _, e := range contract.Supported {
		listed = append(listed, e.Contract)
	}
	got := slices.Sorted(maps.Keys(DecodeData))
	slices.Sort(listed)
	if !slices.Equal(got, listed) {
		t.Fatalf("decode data for %q, supported contracts %q", got, listed)
	}
}

// The data itself, not a hand-written one, refuses what a v1.14 node does not know.
func TestUndecodableByTheV114Data(t *testing.T) {
	const stream = "apiVersion: v1alpha1\nkind: CPUPartitionConfig\n---\napiVersion: v1alpha1\nkind: KubePrismConfig\nreadinessCheck: true\n"
	places, err := undecodable(DecodeData["v1.14"], nil, []byte(stream))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"?CPUPartitionConfig doc[0]", "KubePrismConfig doc[1]/readinessCheck"}
	if got := shown(places); !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// narrow gives contract c the data change leaves of it, for this test.
func narrow(t *testing.T, c string, change func(Documents)) {
	t.Helper()
	was, held := DecodeData[c]
	d := maps.Clone(was)
	if d == nil {
		d = Documents{}
	}
	change(d)
	DecodeData[c] = d
	t.Cleanup(func() {
		if held {
			DecodeData[c] = was
		} else {
			delete(DecodeData, c)
		}
	})
}

func TestCompileRequiresAContractWithData(t *testing.T) {
	base := source(t, string(generatedBase(t)), ingest.Declarations{}, nil)
	for _, c := range []string{"", "v1.13", "v1.14.7"} {
		var e *Error
		if _, err := Compile(Input{Base: base, Mode: ModeMetal, Contract: c}); !errors.As(err, &e) || e.Rule != RuleContract {
			t.Errorf("contract %q: got %v, want a %s refusal", c, err, RuleContract)
		}
	}
}

// A document the library loads and the contract's data lacks is refused, named by kind and path:
// what a newer library would compose for an older contract.
func TestCompileRefusesWhatTheContractCannotDecode(t *testing.T) {
	base := source(t, string(generatedBase(t)), ingest.Declarations{}, nil)
	sysctls := source(t, "apiVersion: v1alpha1\nkind: SysctlConfig\nparams:\n  net.ipv4.ip_forward: \"1\"\n", ingest.Declarations{}, nil)
	in := Input{Base: base, Fragments: []Source{sysctls}, Mode: ModeMetal, Contract: testContract}
	if _, err := Compile(in); err != nil {
		t.Fatalf("control, the whole data: %v", err)
	}
	t.Run("kind", func(t *testing.T) {
		narrow(t, "v1.14", func(d Documents) { delete(d, "SysctlConfig") })
		e := refusal(t, in, RuleDecode)
		for _, want := range []string{"Talos v1.14", "unknown document kind SysctlConfig at doc["} {
			if !strings.Contains(e.Message, want) {
				t.Errorf("message %q lacks %q", e.Message, want)
			}
		}
	})
	t.Run("field", func(t *testing.T) {
		narrow(t, "v1.14", func(d Documents) {
			s := d["SysctlConfig"]["v1alpha1"]
			if s == nil {
				t.Fatal("no data for SysctlConfig")
			}
			f := maps.Clone(s.Fields)
			delete(f, "params")
			d["SysctlConfig"] = map[string]*Shape{"v1alpha1": structShape(f)}
		})
		e := refusal(t, in, RuleDecode)
		if len(e.Paths) != 1 || !strings.HasSuffix(e.Paths[0], "/params") {
			t.Errorf("paths %q, want the params field alone", e.Paths)
		}
		if want := "unknown field in SysctlConfig at " + strings.Join(e.Paths, ""); !strings.Contains(e.Message, want) {
			t.Errorf("message %q lacks %q", e.Message, want)
		}
	})
	t.Run("patch delete leaves nothing to refuse", func(t *testing.T) {
		narrow(t, "v1.14", func(d Documents) { delete(d, "HostnameConfig") })
		kept := Input{Base: base, Mode: ModeMetal, Contract: testContract}
		refusal(t, kept, RuleDecode)
		kept.Fragments = []Source{source(t, hostDelete, ingest.Declarations{}, nil)}
		if _, err := Compile(kept); err != nil {
			t.Errorf("a deleted document: %v", err)
		}
	})
}

// A path token or a kind that holds a resolved value is redacted (compilation.md §8.3).
func TestDecodeRefusalRedactsValues(t *testing.T) {
	red := newRedactor([]Source{{Values: map[string]provider.Value{
		"app/kind": value(t, provider.KindString, "SecretKindName"),
		"app/key":  value(t, provider.KindString, "pods"),
	}}})
	e := decodeError("v1.14", []place{
		{kind: "SecretKindName", path: ingest.Path{Doc: 1}, unknownKind: true},
		{kind: "Thing", path: ingest.Path{Doc: 2, Pointer: []string{"pods"}}},
	}, red)
	text := e.Error()
	if e.Rule != RuleDecode || strings.Contains(text, "SecretKindName") || strings.Contains(text, "pods") {
		t.Fatalf("the refusal quotes a value or has the wrong rule: %v", e)
	}
	for _, want := range []string{"unknown document kind <redacted> at doc[1]", "unknown field in Thing at doc[2]/<redacted>"} {
		if !strings.Contains(e.Message, want) {
			t.Errorf("message %q lacks %q", e.Message, want)
		}
	}
}

// A value can be spelled by a kind, the words between and a path together, none of which holds it.
func TestDecodeRefusalRedactsAValueAcrossItsParts(t *testing.T) {
	const spanning = "SysctlConfig at doc["
	red := newRedactor([]Source{{Values: map[string]provider.Value{"app/v": value(t, provider.KindString, spanning)}}})
	e := decodeError("v1.14", []place{{kind: "SysctlConfig", path: ingest.Path{Doc: 1}, unknownKind: true}}, red)
	if e.Rule != RuleDecode || strings.Contains(e.Message, spanning) || e.Message == "" {
		t.Fatalf("the refusal quotes a value or says nothing: %q", e.Message)
	}
	if !slices.Equal(e.Paths, []string{"doc[1]"}) {
		t.Errorf("paths %q", e.Paths)
	}
}

// The check reads a document's kind and version as the pinned machinery does, from every node of
// its top level, values included: the two give one verdict.
func TestUndecodableReadsKindAndVersionAsTheMachinery(t *testing.T) {
	for name, doc := range map[string]string{
		"a value selects the legacy version":  "kind: KernelModuleConfig\nname: debug\n",
		"a value spelling a key names a kind": "apiVersion: v1alpha1\nkind: HostnameConfig\nhostname: kind\n",
		"a value spelling the version key":    "apiVersion: v1alpha1\nkind: HostnameConfig\nhostname: apiVersion\n",
		"a value that takes the next key":     "apiVersion: v1alpha1\nhostname: kind\nkind: HostnameConfig\n",
		"the legacy kind without a version":   "kind: v1alpha1\n",
		"control: a known document":           "apiVersion: v1alpha1\nkind: HostnameConfig\nhostname: node-a\n",
		"control: an unknown field":           "apiVersion: v1alpha1\nkind: HostnameConfig\nzz: 1\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, loaded := configloader.NewFromBytes([]byte(doc))
			places, err := undecodable(DecodeData[testContract], nil, []byte(doc))
			if err != nil {
				t.Fatal(err)
			}
			if (loaded == nil) != (len(places) == 0) {
				t.Errorf("the machinery: %v; the check: %q", loaded, shown(places))
			}
		})
	}
}
