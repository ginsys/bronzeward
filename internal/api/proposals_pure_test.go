package api

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/propose"
)

func storedText(t *testing.T, text string) ingest.Sanitized {
	t.Helper()
	s, err := ingest.Stored(text, ingest.Declarations{})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// pairSet is two workers whose composed sides are their base alone, and two plans built by hand: the group of
// all and the workers' role group. overlap says whether both move the machines' one list.
func pairSet(t *testing.T, overlap bool) *proposalSet {
	t.Helper()
	const base = "version: v1alpha1\nmachine:\n  type: worker\n  certSANs:\n    - a\n  kubelet:\n    image: k:v1\n"
	const list = "version: v1alpha1\nmachine:\n  certSANs:\n    - a\n"
	const image = "version: v1alpha1\nmachine:\n  kubelet:\n    image: k:v1\n"
	s := &proposalSet{cluster: "clu_x"}
	for _, id := range []string{"mch_w1", "mch_w2"} {
		s.machines = append(s.machines, &proposalMachine{id: id, name: id, role: "worker", base: storedText(t, base),
			composed: &propose.Applied{Side: compile.EquivalenceSide{Base: storedText(t, base)},
				Start: map[string]int{propose.LayerCluster: 0, propose.LayerRole: 0}}})
	}
	ids := []string{"mch_w1", "mch_w2"}
	moves := func(path string) map[string][]string {
		return map[string][]string{"mch_w1": {path}, "mch_w2": {path}}
	}
	all := propose.Plan{Group: propose.Group{Name: propose.ClusterName, Layer: propose.LayerCluster, Machines: ids},
		Fragment: storedText(t, list), Moves: moves("doc[0]/machine/certSANs")}
	role := propose.Plan{Group: propose.Group{Name: "worker-settings", Layer: propose.LayerRole, Role: "worker", Machines: ids},
		Fragment: storedText(t, image), Moves: moves("doc[0]/machine/kubelet/image")}
	if overlap {
		// A leaf both plans move: the one cannot be taken out twice, so the pair cannot be projected.
		role.Fragment, role.Moves = storedText(t, list), moves("doc[0]/machine/certSANs")
	}
	s.plans = []propose.Plan{all, role}
	return s
}

// compilation.md §6.3, "projected verdict": a machine both proposals cover is projected with both, and one
// whose pair is not the same is left out of the role's proposal alone, with the pair's verdict and the name of
// the other proposal. Control: disjoint plans cover the machine in both, and say nothing of a pair.
func TestPairProjectionLeavesTheMachineOutOfTheRoleProposalOnly(t *testing.T) {
	ok := pairSet(t, false).body(context.Background())
	if len(ok.Proposals) != 2 || len(ok.Proposals[1].Covers) != 2 || len(ok.Proposals[1].LeftOut) != 0 || len(ok.NotOffered) != 0 {
		t.Fatalf("the control: %+v", ok)
	}
	got := pairSet(t, true).body(context.Background())
	if len(got.Proposals) != 1 || got.Proposals[0].Name != propose.ClusterName || len(got.Proposals[0].Covers) != 2 {
		t.Fatalf("the group of all keeps both machines: %+v", got.Proposals)
	}
	if len(got.NotOffered) != 1 || got.NotOffered[0].Name != "worker-settings" || got.NotOffered[0].Why != "none-covered" || len(got.NotOffered[0].LeftOut) != 2 {
		t.Fatalf("the role's proposal covers no machine: %+v", got.NotOffered)
	}
	for _, l := range got.NotOffered[0].LeftOut {
		if l.Verdict == compile.VerdictSame || l.With != propose.ClusterName || l.Reason == "" {
			t.Errorf("left out of the role's proposal: %+v", l)
		}
	}
}

// compilation.md §6.3 "What never moves": a document with a kind that holds an empty list stays whole, because
// merging into it drops the list. The fixture is the smallest of a generated configuration's documents that does
// (KubeAuthenticationConfig with `jwt: []`). With the rule, the cluster proposal is offered and covers both
// machines; the control moves a setting of that document too, and the check finds both machines not-same.
func TestAnEmptyListKeepsItsDocumentWholeAndTheProposalIsOffered(t *testing.T) {
	const text = "version: v1alpha1\nmachine:\n  type: worker\n  env:\n    A: b\n---\napiVersion: v1alpha1\nkind: KubeAuthenticationConfig\n" +
		"configuration:\n  anonymous:\n    enabled: true\n  jwt: []\n"
	ids := []string{"mch_a", "mch_b"}
	set := func() (*proposalSet, []propose.Machine) {
		s := &proposalSet{cluster: "clu_x"}
		var in []propose.Machine
		for _, id := range ids {
			base := storedText(t, text)
			s.machines = append(s.machines, &proposalMachine{id: id, name: id, role: "worker", base: base,
				composed: &propose.Applied{Side: compile.EquivalenceSide{Base: base}, Start: map[string]int{propose.LayerCluster: 0, propose.LayerRole: 0}}})
			in = append(in, propose.Machine{ID: id, Name: id, Role: "worker", Base: base})
		}
		return s, in
	}
	s, in := set()
	plans, _, err := propose.Classify(in)
	if err != nil {
		t.Fatal(err)
	}
	s.plans = plans
	got := s.body(context.Background())
	all := got.proposal(propose.ClusterName)
	if all == nil || len(all.Covers) != 2 || len(all.LeftOut) != 0 || strings.Contains(all.Document, "jwt") || strings.Contains(all.Document, "anonymous") ||
		!strings.Contains(all.Document, "A: b") {
		t.Fatalf("the rule: %+v", got)
	}
	// The control: the rule switched off, the document's setting moves with the rest.
	off, in := set()
	plans, _, err = propose.Classify(in)
	if err != nil {
		t.Fatal(err)
	}
	p := plans[0]
	for _, id := range ids {
		p.Moves[id] = append(slices.Clone(p.Moves[id]), "doc[1]/configuration/anonymous/enabled")
	}
	if p.Fragment, err = ingest.Carve(off.machines[0].base, p.Moves[ids[0]]); err != nil {
		t.Fatal(err)
	}
	off.plans = []propose.Plan{p}
	got = off.body(context.Background())
	if len(got.Proposals) != 0 || len(got.NotOffered) != 1 || len(got.NotOffered[0].LeftOut) != 2 {
		t.Fatalf("the control: %+v", got)
	}
	for _, l := range got.NotOffered[0].LeftOut {
		if l.Verdict != compile.VerdictNotSame || len(l.Differences) != 1 || l.Differences[0].Path != "/configuration/jwt" {
			t.Errorf("the control, a machine: %+v", l)
		}
	}
}

// PA §3.2.2: the thinning a proposal makes can be refused too, here for the size of what it would write.
// The answer is an ordinary one: nothing is offered, and each machine is left out as not composed.
func TestAProposalWhoseThinningIsOverTheBoundsIsNotOffered(t *testing.T) {
	text := "data: # " + strings.Repeat("c", 200<<10) + "\n  &v x\nuses: [*v, *v]\ncut: 1\n"
	ids := []string{"mch_a", "mch_b"}
	s := &proposalSet{cluster: "clu_x"}
	moves := map[string][]string{}
	for _, id := range ids {
		s.machines = append(s.machines, &proposalMachine{id: id, name: id, base: storedText(t, text), composed: &propose.Applied{}})
		moves[id] = []string{"doc[0]/cut"}
	}
	s.plans = []propose.Plan{{Group: propose.Group{Name: propose.ClusterName, Layer: propose.LayerCluster, Machines: ids},
		Fragment: storedText(t, "cut: 1\n"), Moves: moves}}
	_, err := propose.Thinned(s.machines[0].base, moves["mch_a"])
	if _, ok := ingest.OverBounds(err); !ok {
		t.Fatalf("the control, the thinning: %v", err)
	}
	got := s.body(context.Background())
	if len(got.Proposals) != 0 || len(got.NotOffered) != 1 || len(got.NotOffered[0].LeftOut) != 2 {
		t.Fatalf("the answer: %+v", got)
	}
	for _, l := range got.NotOffered[0].LeftOut {
		if l.Verdict != compile.VerdictCannotDecide || l.Reason != compile.ReasonNotComposed {
			t.Errorf("a machine: %+v", l)
		}
	}
}

// PA §3.2.4, assignment-full:a machine in the group of all alone takes one name more, a machine with a role two,
// and an assignment holds 256. So the one-group machine is left out from 256 names, the one with a role from 255.
func TestAssignmentFullAtTheLimit(t *testing.T) {
	for _, c := range []struct {
		role  string
		names int
		full  bool
	}{{"", 254, false}, {"", 255, false}, {"", 256, true}, {"worker", 253, false}, {"worker", 254, false}, {"worker", 255, true}, {"worker", 256, true}} {
		if got := (&proposalMachine{role: c.role, names: c.names}).full(); got != c.full {
			t.Errorf("role %q with %d names: full %t, want %t", c.role, c.names, got, c.full)
		}
	}
}

// §6.3, "What never moves": the fingerprint is of stored inputs alone. It changes with a machine's role or
// Applied release, and holds no text of a base.
func TestFingerprintOfStoredInputs(t *testing.T) {
	s := pairSet(t, false)
	for _, m := range s.machines {
		m.rec.importBase, m.applied, m.readable = "ibr_"+m.id, "rel_1", true
	}
	first := s.fingerprint()
	if len(first) != 64 || first != s.fingerprint() {
		t.Fatalf("fingerprint %q is not stable", first)
	}
	for name, change := range map[string]func(){
		"role":     func() { s.machines[0].role = "controlplane" },
		"applied":  func() { s.machines[1].applied = "rel_2" },
		"root":     func() { s.machines[1].rec.importBase = "ibr_other" },
		"waits":    func() { s.machines[0].desired = "rel_3" },
		"names":    func() { s.machines[0].names = 7 },
		"readable": func() { s.machines[1].readable = false },
		"scope":    func() { s.machines[1].scope = "pre-restore-unaccounted" },
		"group":    func() { s.plans[1].Machines = slices.Clone(s.plans[1].Machines[:1]) },
	} {
		was := s.fingerprint()
		change()
		if s.fingerprint() == was {
			t.Errorf("a change of the %s leaves the fingerprint as it was", name)
		}
	}
	if strings.Contains(first, "certSANs") {
		t.Error("the fingerprint holds text")
	}
}
