//go:build linux

package clitest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// adoptionRow is one row of fragment uses as the API serves it: a cluster, whether it is behind the shared head,
// and its machines that hold the name.
type adoptionRow struct {
	Cluster  string
	Behind   bool
	Machines []string
}

// impactItem is one entry of draft impact as the API serves it: the machines of the draft's cluster that gain, lose or
// keep a revision, and the other clusters that use the name.
type impactItem struct {
	Name, Scope   string
	Machines      []struct{ Machine, Change string }
	OtherClusters []struct {
		Cluster   string
		Unchanged bool
	}
}

// addCluster adds a second cluster to e's server: its machine with a Talos stand-in of its own, imported,
// published with no assignment, and adopted, so that a later release of it can be planned with apply-config.
// The returned environment shares e's server, injector and client.
func (e *planEnv) addCluster(t *testing.T, id clusterIdent) *planEnv {
	t.Helper()
	b := &planEnv{f: e.f, in: e.in, ctl: e.ctl, ctlIn: e.ctlIn, bao: e.bao, s: e.f.seedAs(id)}
	b.st = e.f.newStandInAs(t, e.bao, b.s, id, e.ctl)
	h := []string{"--context", "human"}
	b.f.importMachine(t, b.s.machine, b.s.draft)
	b.f.want(b.ctl(append(h, "draft", "show", b.s.draft)...), 0)
	b.f.want(b.ctl(append(h, "publish", b.s.draft)...), 0)
	// A release is adopted only once the machine has an assignment, and one that selects nothing is enough.
	b.publishDraft(t, b.draftWith(t, "assignment", []string{"assignment", "set", b.s.machine, "--draft", "<draft>", "--none"}))
	plan := planID.FindString(b.ctl(b.create("adopt")...).out)
	if b.rel == "" || plan == "" {
		t.Fatalf("the second cluster's publication named release %q and plan %q", b.rel, plan)
	}
	b.approve(t, plan)
	adopted(t, b, plan)
	return b
}

// draftWith creates a draft of the cluster of e, imports its machine, and runs the steps in it, each a
// bronzewardctl command after "--context human" that names the draft by the placeholder "<draft>".
func (e *planEnv) draftWith(t *testing.T, title string, steps ...[]string) string {
	t.Helper()
	h := []string{"--context", "human"}
	d := draftID.FindString(e.ctl(append(h, "draft", "create", "--cluster", e.s.cluster, "--title", title)...).out)
	if d == "" {
		t.Fatalf("draft create %q printed no draft", title)
	}
	e.f.importMachine(t, e.s.machine, d)
	e.f.want(e.ctl(append(h, "draft", "show", d)...), 0)
	for _, step := range steps {
		args := append([]string{}, h...)
		for _, a := range e.based(t, step) {
			if a == "<draft>" {
				a = d
			}
			args = append(args, a)
		}
		e.f.want(e.ctl(args...), 0)
	}
	return d
}

// publishDraft publishes draft as e's cluster, which becomes the machine's Desired release, and returns it.
func (e *planEnv) publishDraft(t *testing.T, draft string) string {
	t.Helper()
	r := e.ctl("--context", "human", "publish", draft)
	e.f.want(r, 0)
	rel := regexp.MustCompile(`rel_[a-z2-7]{26}`).FindString(r.out)
	if rel == "" {
		t.Fatalf("publish %s named no release:\n%s", draft, r.out)
	}
	e.rel = rel
	return rel
}

// TestSharedJourney is the client journey of criteria 1 and 2 of ginsys/bronzeward#1193, through
// bronzewardctl against one server holding two clusters, each with a machine behind a Talos stand-in: a shared
// fragment is published from cluster A; cluster B reads nothing of a later revision in its plan until its own draft
// adopts it, and every cluster and machine a change reaches is listed before and after publishing.
// The stand-ins stand for the nodes: no apply to real nodes of an adopted release is run here.
func TestSharedJourney(t *testing.T) {
	a := newPlanEnv(t)
	b := a.addCluster(t, secondCluster)
	f := a.f
	dir := t.TempDir()
	doc := func(v string) string {
		p := filepath.Join(dir, v+".yaml")
		if err := os.WriteFile(p, []byte("apiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels:\n  node.example.test/shared: "+v+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	own := filepath.Join(dir, "own.yaml")
	if err := os.WriteFile(own, []byte("apiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels:\n  node.example.test/own: b\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// What a plan of B holds: the plan create display carries the plan's whole diff.
	plan := func(e *planEnv) string {
		defer e.cancelAll(t)
		return e.ctl(e.create("apply-config")...).out
	}

	// The shared fragment is saved in the library, which moves no cluster; cluster A adopts it.
	save := func(args ...string) result {
		r := a.ctl(append([]string{"--context", "human"}, args...)...)
		f.want(r, 0)
		return r
	}
	first := frvID.FindString(save("fragment", "save", "ntp", "--file", doc("one"), "--contract", "v1.14").out)
	if first == "" {
		t.Fatal("fragment save printed no revision to give as --base")
	}
	dA1 := a.draftWith(t, "shared one", []string{"fragment", "adopt", "ntp", "--draft", "<draft>"})
	a.publishDraft(t, dA1)

	holds := func(out, what string) bool { return strings.Contains(out, what) }
	// The reads as the API's own resources (-o json): clusters by identifier, machines by identifier.
	adoptions := func(behind bool) []adoptionRow {
		args := []string{"--context", "human", "-o", "json", "fragment", "uses", "ntp"}
		if behind {
			args = append(args, "--behind")
		}
		r := b.ctl(args...)
		f.want(r, 0)
		var page struct{ Items []adoptionRow }
		if err := json.Unmarshal([]byte(r.out), &page); err != nil {
			t.Fatalf("fragment uses: %v\n%s", err, r.out)
		}
		return page.Items
	}
	impact := func(e *planEnv, draft string) impactItem {
		r := e.ctl("--context", "human", "-o", "json", "draft", "impact", draft)
		f.want(r, 0)
		var body struct{ Items []impactItem }
		if err := json.Unmarshal([]byte(r.out), &body); err != nil {
			t.Fatalf("draft impact: %v\n%s", err, r.out)
		}
		for _, it := range body.Items {
			if it.Name == "ntp" && it.Scope == "library" {
				return it
			}
		}
		t.Fatalf("draft impact of %s lists no shared ntp:\n%s", draft, r.out)
		return impactItem{}
	}
	row := func(rows []adoptionRow, cluster string) (adoptionRow, bool) {
		for _, r := range rows {
			if r.Cluster == cluster {
				return r, true
			}
		}
		return adoptionRow{}, false
	}

	// B adopts it in a draft of its own: the first revision is in B's plan, and the draft listed the machine it reaches.
	dB1 := b.draftWith(t, "adopt ntp", []string{"fragment", "adopt", "ntp", "--draft", "<draft>"},
		[]string{"assignment", "set", b.s.machine, "--draft", "<draft>", "--fragment", "global=ntp"})
	if m := impact(b, dB1).Machines; len(m) != 1 || m[0].Machine != b.s.machine || m[0].Change != "gains" {
		t.Fatalf("B's draft adopting ntp reaches %+v; want its machine, gaining it", m)
	}
	b.publishDraft(t, dB1)
	if got := plan(b); !holds(got, "shared: one") {
		t.Fatalf("B's plan after adopting holds no shared change:\n%s", got)
	}
	// Both clusters use the name on the head; B's machine is the one that selects it.
	all := adoptions(false)
	ra, okA := row(all, a.s.cluster)
	rb, okB := row(all, b.s.cluster)
	if !okA || !okB || ra.Behind || rb.Behind || len(ra.Machines) != 0 || len(rb.Machines) != 1 || rb.Machines[0] != b.s.machine {
		t.Fatalf("the clusters using ntp are not A (no machine) and B (its machine), both on the head: %+v", all)
	}

	// The library's fragment is saved again, which makes both clusters behind. A's draft takes the new revision: before
	// publishing it lists the other cluster as unchanged; afterwards B alone is behind, and listed.
	if out := save("fragment", "save", "ntp", "--file", doc("two"), "--base", first).out; !holds(out, "stay on their version") {
		t.Fatalf("the save of a fragment in use does not say the clusters stay:\n%s", out)
	}
	dA2 := a.draftWith(t, "shared two", []string{"fragment", "adopt", "ntp", "--draft", "<draft>"})
	if oc := impact(a, dA2).OtherClusters; len(oc) != 1 || oc[0].Cluster != b.s.cluster || !oc[0].Unchanged {
		t.Fatalf("A's draft changing ntp lists the other clusters as %+v; want B, unchanged", oc)
	}
	a.publishDraft(t, dA2)
	behind := adoptions(true)
	if len(behind) != 1 || behind[0].Cluster != b.s.cluster || !behind[0].Behind || len(behind[0].Machines) != 1 || behind[0].Machines[0] != b.s.machine {
		t.Fatalf("the clusters behind ntp are not B alone, with its machine: %+v", behind)
	}

	// B publishes something else: its plan holds nothing of A's new revision (criterion 1).
	dB2 := b.draftWith(t, "own labels", []string{"fragment", "set", "own", "--draft", "<draft>", "--layer", "role", "--file", own},
		[]string{"assignment", "set", b.s.machine, "--draft", "<draft>", "--fragment", "global=ntp", "--fragment", "role=own"})
	b.publishDraft(t, dB2)
	if got := plan(b); !holds(got, "own: b") || !holds(got, "shared: one") || holds(got, "shared: two") {
		t.Fatalf("B's plan before adopting the new revision is not its own change on the first revision:\n%s", got)
	}

	// B adopts the new revision: the change is in its plan before any approval, and B is no longer behind.
	dB3 := b.draftWith(t, "adopt ntp again", []string{"fragment", "adopt", "ntp", "--draft", "<draft>"})
	if m := impact(b, dB3).Machines; len(m) != 1 || m[0].Machine != b.s.machine || m[0].Change != "gains" {
		t.Fatalf("B's draft adopting the new revision reaches %+v; want its machine, gaining the revision", m)
	}
	b.publishDraft(t, dB3)
	if got := plan(b); !holds(got, "shared: two") {
		t.Fatalf("B's plan after adopting the new revision holds no change of it:\n%s", got)
	}
	if got := adoptions(true); len(got) != 0 {
		t.Fatalf("clusters are listed behind ntp after B adopted its head: %+v", got)
	}
}

// A shared fragment's first revision names the Talos version it is made for (persistence-api.md §3.1.3):
// without --contract the server refuses it, and with it the fragment is saved and a later revision of the
// name may leave it out. A removal that names a cluster's own revision and no --draft removes nothing: the
// revision is not the library's.
func TestSharedFragmentNeedsItsContract(t *testing.T) {
	a := newPlanEnv(t)
	doc := filepath.Join(t.TempDir(), "versioned.yaml")
	if err := os.WriteFile(doc, []byte("apiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels:\n  node.example.test/shared: v\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := []string{"--context", "human"}
	save := func(extra ...string) result {
		return a.ctl(slices.Concat(h, []string{"fragment", "save", "versioned", "--file", doc}, extra)...)
	}
	a.f.want(save(), 1, "422", "library-contract")
	a.f.want(save("--contract", "v1.13"), 1, "422", "library-contract")
	r := save("--contract", "v1.14")
	a.f.want(r, 0, "Saved shared fragment versioned, revision 1.", "No cluster you may see uses it yet.")
	first := frvID.FindString(r.out)
	r = save("--base", first)
	a.f.want(r, 0, "revision 2.")
	second := frvID.FindString(r.out[strings.Index(r.out, "To change it"):])

	// A text that holds a secret is refused, no part of the value is shown, and the library keeps its revision.
	secret := filepath.Join(t.TempDir(), "secret.yaml")
	if err := os.WriteFile(secret, []byte("machine:\n  token: "+docSecret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r = a.ctl(append(h, "fragment", "save", "versioned", "--file", secret, "--contract", "v1.14", "--base", second)...)
	a.f.want(r, 1, "422", "library-reference")
	for _, part := range []string{docSecret, "BWSYNTH", "doc-secret"} {
		if strings.Contains(r.out+r.err, part) {
			t.Errorf("the refusal shows %q of the value: %s%s", part, r.out, r.err)
		}
	}
	a.f.want(a.ctl(append(h, "fragment", "show", "versioned")...), 0, second, "(revision 2)")

	// The cluster has its own fragment of the same name; --draft is forgotten.
	d := a.draftWith(t, "own", []string{"fragment", "set", "versioned", "--draft", "<draft>", "--layer", "role", "--file", doc})
	a.publishDraft(t, d)
	var own string
	if err := a.f.db.QueryRow(`SELECT head_revision_id FROM fragment WHERE owner = $1 AND name = 'versioned'`, a.s.cluster).Scan(&own); err != nil {
		t.Fatal(err)
	}
	a.f.want(a.ctl(append(h, "fragment", "rm", "versioned", "--base", own)...), 1, "409", "stale-base", "--draft")
	a.f.want(a.ctl(append(h, "fragment", "show", "versioned")...), 0, "(revision 2)")
}
