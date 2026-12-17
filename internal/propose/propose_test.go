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
