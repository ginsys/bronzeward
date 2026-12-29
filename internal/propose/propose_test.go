package propose

import (
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

func stored(t *testing.T, text string, refs map[string]ingest.Reference) ingest.Sanitized {
	t.Helper()
	s, err := ingest.Stored(text, ingest.Declarations{References: refs})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func ref(names ...string) map[string]ingest.Reference {
	out := map[string]ingest.Reference{}
	for _, n := range names {
		out[n] = ingest.Reference{Kind: provider.KindString, Version: 1}
	}
	return out
}

// machineText is a machine's import base: its type and name vary, the rest repeats. token is the
// line a reference stands on, "" for none.
func machineText(typ, name string, token bool) string {
	var b strings.Builder
	b.WriteString("version: v1alpha1\nmachine:\n  type: " + typ + "\n")
	if token {
		b.WriteString("  token: !bwref token-" + name + "\n")
	}
	b.WriteString("  network:\n    hostname: host-" + name + "\n  kubelet:\n    image: kubelet:v1\n")
	if typ == "worker" {
		b.WriteString("    nodeIP:\n      validSubnets:\n        - 10.0.1.0/24\n")
	}
	b.WriteString("cluster:\n  clusterName: alpha\n  network:\n    podSubnets:\n      - 10.244.0.0/16\n")
	b.WriteString("---\napiVersion: v1alpha1\nkind: KmsgLogConfig\nname: remote\nurl: tcp://10.0.0.1:514\n")
	return b.String()
}

func machines(t *testing.T, token bool) []Machine {
	t.Helper()
	var out []Machine
	for _, m := range []struct{ id, typ string }{{"w1", "worker"}, {"w2", "worker"}, {"c1", "controlplane"}} {
		var refs map[string]ingest.Reference
		if token {
			refs = ref("token-" + m.id)
		}
		out = append(out, Machine{ID: m.id, Name: m.id, Role: m.typ, Base: stored(t, machineText(m.typ, m.id, token), refs)})
	}
	return out
}

func plan(t *testing.T, plans []Plan, name string) Plan {
	t.Helper()
	for _, p := range plans {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("no group %s in %d groups", name, len(plans))
	return Plan{}
}

// §6.3 "Leaves and classes" and "What never moves".
func TestClassesAndWhatNeverMoves(t *testing.T) {
	plans, failed, err := Classify(machines(t, true))
	if err != nil || len(failed) != 0 {
		t.Fatal(err, failed)
	}
	all, workers, control := plan(t, plans, ClusterName), plan(t, plans, "worker-settings"), plan(t, plans, "controlplane-settings")
	if all.Why != "" || !slices.Equal(all.Machines, []string{"c1", "w1", "w2"}) || all.Layer != LayerCluster {
		t.Fatalf("the group of all: %+v", all.Group)
	}
	if control.Why != WhyOneMachine || control.Layer != LayerRole || control.Role != "controlplane" {
		t.Fatalf("a group of one machine is not offered: %+v", control)
	}
	moved := func(p Plan, machine string) []string { return p.Moves[machine] }
	for _, want := range []string{"doc[0]/machine/kubelet/image", "doc[0]/cluster/clusterName", "doc[0]/cluster/network/podSubnets", "doc[1]/url"} {
		if !slices.Contains(moved(all, "w1"), want) {
			t.Errorf("%s does not move: %v", want, moved(all, "w1"))
		}
	}
	// Never: a reference site; what is own; the element of a list, which moves with its list; a mapping's direct
	// leaves where the mapping holds more than one class, fixed counting as one (R2: type is common to a role, and
	// token stands beside it); a document's identity.
	for _, never := range []string{"doc[0]/machine/token", "doc[0]/machine/network/hostname", "doc[0]/cluster/network/podSubnets/0",
		"doc[0]/machine/type", "doc[0]/version", "doc[1]/apiVersion", "doc[1]/kind", "doc[1]/name"} {
		for _, p := range plans {
			for m, paths := range p.Moves {
				if slices.Contains(paths, never) {
					t.Errorf("%s moves in %s on %s", never, p.Name, m)
				}
			}
		}
	}
	if !slices.Equal(moved(workers, "w1"), []string{"doc[0]/machine/kubelet/nodeIP/validSubnets"}) {
		t.Errorf("common to the role: %v", moved(workers, "w1"))
	}
	text := string(all.Fragment.Documents())
	if strings.Contains(text, "bwref") || strings.Contains(text, "token") || strings.Contains(text, "hostname") ||
		!strings.Contains(text, "version: v1alpha1") || !strings.Contains(text, "kind: KmsgLogConfig") || !strings.Contains(text, "name: remote") {
		t.Errorf("the fragment's text:\n%s", text)
	}
	// The thinned base loses the leaves and keeps every document, as a shell holding its identity where all moved.
	base := machines(t, true)[0].Base
	thin, err := Thinned(base, moved(all, "w1"))
	if err != nil {
		t.Fatal(err)
	}
	got := string(thin.Documents())
	if strings.Contains(got, "clusterName") || strings.Contains(got, "url:") || !strings.Contains(got, "token: !bwref token-w1") ||
		!strings.Contains(got, "kind: KmsgLogConfig") || !strings.Contains(got, "hostname: host-w1") {
		t.Errorf("the thinned base:\n%s", got)
	}
}

// The thinned base of a proposal reads back, also where the base holds an empty document
// (ginsys/bronzeward#1780).
func TestThinnedReadsBackBesideAnEmptyDocument(t *testing.T) {
	base, err := ingest.Stored("a: 1\n---\n---\ndata: \"k: x\"\n",
		ingest.Declarations{Embedded: []ingest.Embedded{{Path: "doc[2]/data", Format: "yaml"}}})
	if err != nil {
		t.Fatal(err)
	}
	thin, err := Thinned(base, []string{"doc[0]"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ingest.Stored(string(thin.Documents()), thin.Declarations()); err != nil {
		t.Errorf("%q with %+v does not read back: %v", thin.Documents(), thin.Declarations().Embedded, err)
	}
}

// The control of R2: with no reference beside it, the type is common to the role and moves.
func TestClassesControlWithoutTheReference(t *testing.T) {
	plans, _, err := Classify(machines(t, false))
	if err != nil {
		t.Fatal(err)
	}
	if got := plan(t, plans, "worker-settings").Moves["w1"]; !slices.Contains(got, "doc[0]/machine/type") {
		t.Errorf("with no reference in the mapping the role's type does not move: %v", got)
	}
}

// A field the machinery marks secret but holds empty carries no reference (it redacts only a non-empty one), and
// which empty field is a marked one is not read: no empty value moves, so none reaches a shared fragment.
func TestEmptyValuesNeverMove(t *testing.T) {
	text := "version: v1alpha1\nmachine:\n  type: worker\ncluster:\n  clusterName: alpha\n  secret: \"\"\n  other: null\n  list: []\n"
	var ms []Machine
	for _, id := range []string{"a", "b"} {
		ms = append(ms, Machine{ID: id, Name: id, Role: "worker", Base: stored(t, text, nil)})
	}
	plans, _, err := Classify(ms)
	if err != nil {
		t.Fatal(err)
	}
	moved := plan(t, plans, ClusterName).Moves["a"]
	// The control: the same text with a value moves, so the empty ones stay for being empty and nothing else.
	if !slices.Contains(moved, "doc[0]/machine/type") && !slices.Contains(moved, "doc[0]/cluster/clusterName") {
		t.Fatalf("the control moves nothing: %v", moved)
	}
	for _, empty := range []string{"doc[0]/cluster/secret", "doc[0]/cluster/other", "doc[0]/cluster/list"} {
		if slices.Contains(moved, empty) {
			t.Errorf("%s moves", empty)
		}
	}
}

// A document that uses an alias, and two documents of one identity, stay whole in the base.
func TestAnAnchorFixesItsDocument(t *testing.T) {
	text := "version: v1alpha1\nmachine:\n  type: worker\n  extra: &a\n    k: v\n  other: *a\ncluster:\n  clusterName: alpha\n"
	var ms []Machine
	for _, id := range []string{"a", "b"} {
		ms = append(ms, Machine{ID: id, Name: id, Role: "worker", Base: stored(t, text, nil)})
	}
	plans, _, err := Classify(ms)
	if err != nil {
		t.Fatal(err)
	}
	if p := plan(t, plans, ClusterName); p.Why != WhyNothingCommon {
		t.Fatalf("a document with an alias moves nothing: %+v", p.Moves)
	}
}

// A document with a kind that holds an empty list stays whole: merging a fragment into such a document drops
// the list (KubeAuthenticationConfig's `jwt: []`), so the check would find the machine's result different. The
// control is the v1alpha1 document, whose empty list survives a merge and whose other settings move.
func TestAKindedDocumentWithAnEmptyListStaysWhole(t *testing.T) {
	text := "version: v1alpha1\nmachine:\n  type: worker\n  certSANs: []\n  env:\n    A: b\n---\napiVersion: v1alpha1\nkind: KubeAuthenticationConfig\n" +
		"configuration:\n  anonymous:\n    enabled: true\n  jwt: []\n---\napiVersion: v1alpha1\nkind: KubeletConfig\nimage: k:v1\n"
	var ms []Machine
	for _, id := range []string{"a", "b"} {
		ms = append(ms, Machine{ID: id, Name: id, Role: "worker", Base: stored(t, text, nil)})
	}
	plans, _, err := Classify(ms)
	if err != nil {
		t.Fatal(err)
	}
	moved := plan(t, plans, ClusterName).Moves["a"]
	for _, want := range []string{"doc[0]/machine/env/A", "doc[2]/image"} {
		if !slices.Contains(moved, want) {
			t.Errorf("the control %s does not move: %v", want, moved)
		}
	}
	if slices.Contains(moved, "doc[1]/configuration/anonymous/enabled") {
		t.Errorf("a setting of a document that holds an empty list moves: %v", moved)
	}
}

// A list that holds an empty value (a null, an empty text, an empty list or mapping, one of them the only trace
// of a collection whose data is in its keys) moves with the list, so it stays whole. The control is a plain list.
func TestAListHoldingAnEmptyValueStaysWhole(t *testing.T) {
	// Each list stands alone in its mapping: a mapping that holds more than one class moves none of its leaves.
	text := "version: v1alpha1\nmachine:\n  type: worker\n  env:\n    A: b\n  ctl:\n    list:\n      - one\n      - two\n" +
		"  texts:\n    list:\n      - path: /a\n        secret: \"\"\n  nulls:\n    list:\n      - a\n      - null\n" +
		"  lists:\n    list:\n      - x\n      - []\n  maps:\n    list:\n      - path: /b\n        keys:\n          k1: {}\n"
	var ms []Machine
	for _, id := range []string{"a", "b"} {
		ms = append(ms, Machine{ID: id, Name: id, Role: "worker", Base: stored(t, text, nil)})
	}
	plans, _, err := Classify(ms)
	if err != nil {
		t.Fatal(err)
	}
	moved := plan(t, plans, ClusterName).Moves["a"]
	for _, want := range []string{"doc[0]/machine/env/A", "doc[0]/machine/ctl/list"} {
		if !slices.Contains(moved, want) {
			t.Errorf("the control %s does not move: %v", want, moved)
		}
	}
	for _, empty := range []string{"texts", "nulls", "lists", "maps"} {
		if slices.Contains(moved, "doc[0]/machine/"+empty+"/list") {
			t.Errorf("a list of %s moves", empty)
		}
	}
	if doc := string(plan(t, plans, ClusterName).Fragment.Documents()); strings.Contains(doc, "k1") || strings.Contains(doc, "secret") {
		t.Errorf("the fragment carries what the lists hold:\n%s", doc)
	}
}

// A document whose identity key is a reference stays whole: the fragment would copy the key and, with it, the
// reference. The control is the same documents with literal names.
func TestADocumentWhoseNameIsAReferenceStaysWhole(t *testing.T) {
	doc := func(name string) string {
		return pBase + "---\napiVersion: v1alpha1\nkind: KmsgLogConfig\nname: " + name + "\nurl: tcp://10.0.0.1:514\n"
	}
	build := func(t *testing.T, first string, refs map[string]ingest.Reference) []Machine {
		t.Helper()
		return []Machine{
			{ID: "w1", Name: "w1", Role: "worker", Base: stored(t, doc(first), refs)},
			{ID: "w2", Name: "w2", Role: "worker", Base: stored(t, doc("remote"), nil)},
			{ID: "w3", Name: "w3", Role: "worker", Base: stored(t, doc("remote"), nil)},
		}
	}
	const url = "doc[1]/url"
	plans, _, err := Classify(build(t, "remote", nil))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(plan(t, plans, ClusterName).Moves["w2"], url) {
		t.Fatalf("the control does not move %s: %v", url, plan(t, plans, ClusterName).Moves["w2"])
	}
	plans, _, err = Classify(build(t, "!bwref remote", ref("remote")))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range plans {
		if doc := string(p.Fragment.Documents()); strings.Contains(doc, "bwref") {
			t.Errorf("%s carries a reference:\n%s", p.Name, doc)
		}
		for m, paths := range p.Moves {
			if slices.Contains(paths, url) {
				t.Errorf("%s moves %s of %s although another machine's document is named by a reference", p.Name, url, m)
			}
		}
	}
}

// A document whose identity key is an identified embedded document stays whole too: the fragment would copy the
// key's whole text, which can hold a reference of its own. The control declares nothing and the setting moves.
func TestADocumentWhoseNameIsEmbeddedStaysWhole(t *testing.T) {
	text := pBase + "---\napiVersion: v1alpha1\nkind: KmsgLogConfig\nname: \"inner: value\"\nurl: tcp://10.0.0.1:514\n"
	run := func(decl ingest.Declarations) []Plan {
		var ms []Machine
		for _, id := range []string{"w1", "w2"} {
			s, err := ingest.Stored(text, decl)
			if err != nil {
				t.Fatal(err)
			}
			ms = append(ms, Machine{ID: id, Name: id, Role: "worker", Base: s})
		}
		plans, _, err := Classify(ms)
		if err != nil {
			t.Fatal(err)
		}
		return plans
	}
	const url = "doc[1]/url"
	if moved := plan(t, run(ingest.Declarations{}), ClusterName).Moves["w1"]; !slices.Contains(moved, url) {
		t.Fatalf("the control does not move %s: %v", url, moved)
	}
	embedded := ingest.Declarations{Embedded: []ingest.Embedded{{Path: "doc[1]/name", Format: "yaml"}}}
	for _, p := range run(embedded) {
		if doc := string(p.Fragment.Documents()); strings.Contains(doc, "inner") {
			t.Errorf("%s carries the embedded name:\n%s", p.Name, doc)
		}
		if slices.Contains(p.Moves["w1"], url) {
			t.Errorf("%s moves %s of a document whose name is an embedded document", p.Name, url)
		}
	}
}

// A comment is one machine's note and no setting: the fragment carries none of them.
func TestACommentNeverReachesAFragment(t *testing.T) {
	text := "# the head of the stream\nversion: v1alpha1\nmachine:\n  type: worker\n  # private note about this machine\n  env:\n" +
		"    A: b # trailing note\n    # foot note\ncluster:\n  clusterName: alpha\n"
	var ms []Machine
	for _, id := range []string{"a", "b"} {
		ms = append(ms, Machine{ID: id, Name: id, Role: "worker", Base: stored(t, text, nil)})
	}
	plans, _, err := Classify(ms)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(plan(t, plans, ClusterName).Fragment.Documents())
	if !strings.Contains(doc, "A: b") {
		t.Fatalf("the control: the fragment does not carry the setting:\n%s", doc)
	}
	if strings.Contains(doc, "note") || strings.Contains(doc, "head of") {
		t.Errorf("the fragment carries a comment:\n%s", doc)
	}
}

// The size limit is the ordinary request body's, which holds the document as an escaped JSON string: a text just
// under the limit in YAML is over it escaped. The control is a text of the same length that escapes to itself.
func TestTooLargeIsMeasuredAsTheRequestBody(t *testing.T) {
	big := func(c string) string {
		return "version: v1alpha1\nmachine:\n  type: worker\n  blob: '" + strings.Repeat(c, 600_000) + "'\n"
	}
	run := func(text string) Plan {
		var ms []Machine
		for _, id := range []string{"a", "b"} {
			ms = append(ms, Machine{ID: id, Name: id, Role: "worker", Base: stored(t, text, nil)})
		}
		plans, _, err := Classify(ms)
		if err != nil {
			t.Fatal(err)
		}
		return plan(t, plans, ClusterName)
	}
	if p := run(big("a")); p.Why != "" || len(p.Fragment.Documents()) < 600_000 {
		t.Fatalf("the control: why %q, %d bytes", p.Why, len(p.Fragment.Documents()))
	}
	if p := run(big(`"`)); p.Why != WhyTooLarge {
		t.Errorf("a text of %d bytes that escapes to twice that is %q, not too-large", len(p.Fragment.Documents()), p.Why)
	}
}

const (
	pBase  = "version: v1alpha1\nmachine:\n  type: worker\ncluster:\n  clusterName: alpha\n"
	pOwn   = "version: v1alpha1\ncluster:\n  clusterName: beta\n"
	layerC = LayerCluster
)

// Point 2 of ginsys/bronzeward#1385: the proposal's fragment is the first among the assignment's own of its
// layer. Three machines repeat clusterName alpha; w1 also selects a cluster-layer fragment that writes beta.
func TestFragmentFirstAmongTheAssignmentsOwn(t *testing.T) {
	var ms []Machine
	for _, id := range []string{"w1", "w2", "w3"} {
		ms = append(ms, Machine{ID: id, Name: id, Role: "worker", Base: stored(t, pBase, nil)})
	}
	plans, _, err := Classify(ms)
	if err != nil {
		t.Fatal(err)
	}
	all := plan(t, plans, ClusterName)
	if all.Why != "" || !slices.Contains(all.Moves["w1"], "doc[0]/cluster/clusterName") {
		t.Fatalf("the repeated setting is not proposed: %+v", all)
	}
	applied := Applied{
		Side:  compile.EquivalenceSide{Base: ms[0].Base, Fragments: []ingest.Sanitized{stored(t, pOwn, nil)}},
		Start: map[string]int{layerC: 0},
	}
	thin, err := Thinned(ms[0].Base, all.Moves["w1"])
	if err != nil {
		t.Fatal(err)
	}
	got := compile.Equivalent(applied.Side, Projected(applied, thin, []Insert{{Layer: layerC, Fragment: all.Fragment}}))
	if got.Verdict != compile.VerdictSame {
		t.Fatalf("first among the assignment's own: %s %s %v", got.Verdict, got.Reason, got.Differences)
	}
	// The control: last in the layer, the proposed alpha would override the machine's own beta.
	last := Projected(applied, thin, nil)
	last.Fragments = append(last.Fragments, all.Fragment)
	control := compile.Equivalent(applied.Side, last)
	if control.Verdict != compile.VerdictNotSame || len(control.Differences) != 1 || control.Differences[0].Path != "/cluster/clusterName" {
		t.Fatalf("the control does not flip: %s %s %v", control.Verdict, control.Reason, control.Differences)
	}
}

// A pin of a profile in the layer comes before the assignment's own: the fragment goes after it, at Start.
func TestFragmentGoesAfterTheLayersPins(t *testing.T) {
	applied := Applied{
		Side:  compile.EquivalenceSide{Fragments: []ingest.Sanitized{stored(t, pOwn, nil), stored(t, pBase, nil), stored(t, pOwn, nil)}},
		Start: map[string]int{LayerCluster: 1, LayerRole: 2},
	}
	one, two := stored(t, "version: v1alpha1\ncluster:\n  clusterName: one\n", nil), stored(t, "version: v1alpha1\ncluster:\n  clusterName: two\n", nil)
	got := Projected(applied, ingest.Sanitized{}, []Insert{{Layer: LayerCluster, Fragment: one}, {Layer: LayerRole, Fragment: two}})
	names := []string{}
	for _, f := range got.Fragments {
		names = append(names, strings.TrimSpace(strings.TrimPrefix(string(f.Documents()), "version: v1alpha1")))
	}
	want := []string{"cluster:\n  clusterName: beta", "cluster:\n  clusterName: one", "machine:\n  type: worker\ncluster:\n  clusterName: alpha",
		"cluster:\n  clusterName: two", "cluster:\n  clusterName: beta"}
	if !slices.Equal(names, want) {
		t.Fatalf("composition order:\n%q\nwant\n%q", names, want)
	}
}
