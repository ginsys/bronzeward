package api

import (
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// standingOf is each machine of a stored cluster that has an import base, read in a transaction that can
// write nothing.
func standingOf(t *testing.T, db *sql.DB, cluster string) []standingMachine {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	var ids string
	if err := tx.QueryRow(`SELECT coalesce(string_agg(id, ' ' ORDER BY id), '') FROM machine WHERE cluster = $1`, cluster).Scan(&ids); err != nil {
		t.Fatal(err)
	}
	var out []standingMachine
	for _, id := range strings.Fields(ids) {
		m, err := standing(t.Context(), tx, cluster, id)
		if err != nil {
			t.Fatal(err)
		}
		if m.importBase != "" {
			out = append(out, m)
		}
	}
	return out
}

// readCluster reads each machine of a stored cluster as places.
func readCluster(t *testing.T, db *sql.DB, cluster string) ([]snapshotMachine, []readPlaces) {
	t.Helper()
	var machines []snapshotMachine
	var out []readPlaces
	for _, m := range standingOf(t, db, cluster) {
		machines = append(machines, m.snapshotMachine)
		at, texts, err := storedTexts(m)
		if err != nil {
			t.Fatal(err)
		}
		got, err := readAsPlaces(at, texts)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, got)
	}
	return machines, out
}

// TestClustersReadAsPlaces reads stored clusters, one that a publication refuses too, and finds the
// configuration that today's composition gives each machine.
func TestClustersReadAsPlaces(t *testing.T) {
	for _, c := range []struct {
		name    string
		roles   string // of each machine, as recorded with its import base
		refused bool   // a publication refuses what is stored
		seed    func(t *testing.T) (*API, string)
	}{
		{"four machines that repeat settings", "controlplane controlplane worker worker", false, func(t *testing.T) (*API, string) {
			p := newProposalEnv(t)
			return p.a, p.cluster
		}},
		{"a profile, its fragments and one more", "worker", true, func(t *testing.T) (*API, string) {
			m := newMatchEnv(t, true)
			return m.api, m.cluster
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, cluster := c.seed(t)
			machines, read := readCluster(t, a.db, cluster)
			if s, ref, err := a.readSnapshot(t.Context(), publishJob{cluster: cluster}); err != nil {
				t.Fatal(err)
			} else if (ref != nil) != c.refused {
				t.Fatalf("a publication of it: %v", ref)
			} else if ref == nil && !reflect.DeepEqual(s.machines, machines) {
				t.Errorf("a publication composes %+v, the read %+v", s.machines, machines)
			}
			var roles []string
			for i, got := range read {
				roles = append(roles, machines[i].role)
				if got.unread != "" || len(got.result.Settings) == 0 {
					t.Errorf("machine %s cannot be read as places: %s %v", machines[i].machine, got.unread, got.at)
				}
			}
			if slices.Sort(roles); strings.Join(roles, " ") != c.roles {
				t.Errorf("machines with the recorded roles %q read, want %q", roles, c.roles)
			}
		})
	}
}

// TestStopsReadAsPlaces follows each error that stops a whole machine (compilation.md §6.4) as a stored
// cluster would have it: most cannot be saved, and two are published today. Such a machine is named as one
// that cannot be read as places, and its release stays.
func TestStopsReadAsPlaces(t *testing.T) {
	for _, c := range []struct{ name, text, unread string }{
		{"no error", label("b", "x"), ""},
		{"two versions of the machine document", "version: v1beta1\nmachine: {sysctls: {vm.x: \"1\"}}\n", unreadText},
		{"a $patch that is no delete, where any key can stand", "machine:\n  sysctls: {$patch: replace, vm.x: \"1\"}\n", unreadText},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBuildEnv(t)
			b.fragment("network", "site", c.text)
			rel, base := b.published()
			b.adopted(rel, base)
			release := func() (row string) {
				if err := b.db.QueryRow(`SELECT string_agg(m::text || s::text, '') FROM release_machine m JOIN machine_state s USING (machine)`).Scan(&row); err != nil {
					t.Fatal(err)
				}
				return row
			}
			before := release()
			_, read := readCluster(t, b.db, b.cluster)
			if len(read) != 1 || read[0].unread != c.unread {
				t.Errorf("read %+v, want %q", read, c.unread)
			}
			if after := release(); after != before || before == "" {
				t.Errorf("the release was %q and is %q", before, after)
			}
		})
	}
	for name, text := range map[string]string{
		"a version of another document": "apiVersion: v1beta1\nkind: KubeNodeConfig\nlabels: {b: x}\n",
		"a null key":                    "machine:\n  sysctls: {null: a, vm.x: \"1\"}\n",
		"a merge key":                   "machine:\n  sysctls: &l {vm.x: \"1\"}\n  nodeLabels: {<<: *l}\n",
		"a delete inside a list":        web("image: a\nvolumes:\n  - {name: a, $patch: delete}\n"),
		"a null kind":                   "apiVersion: v1alpha1\nkind: ~\nlabels: {b: x}\n",
		"a $patch that is no delete":    "machine:\n  $patch: replace\n",
	} {
		u, err := ingest.Read(strings.NewReader(text), 1<<20)
		if err == nil {
			_, err = ingest.Extract(ingest.Request{Input: u})
		}
		if refused := (*ingest.Refusal)(nil); !errors.As(err, &refused) {
			t.Errorf("%s can be saved: %v", name, err)
		}
	}
}

// TestCAKeyVersion: the Talos CA key of an import base has the version that a publication gives it.
func TestCAKeyVersion(t *testing.T) {
	c := newCAKeyEnv(t)
	rel, base := c.published()
	c.adopted(rel, base)
	machines := standingOf(t, c.db, c.cluster)
	if len(machines) != 1 {
		t.Fatalf("machines %+v", machines)
	}
	_, texts, err := storedTexts(machines[0])
	if err != nil {
		t.Fatal(err)
	}
	if got, want := texts[0].Keys[ingest.CAKeyName], fmt.Sprintf("%s@%d", c.path, c.act.Version); got != want {
		t.Errorf("the key is %q, want %q", got, want)
	}
}

// TestNoImportBase: a publication with no draft leaves out a machine without an import base in use, so the read finds no
// text and no fault there, also where the published assignment selects a fragment that is gone.
func TestNoImportBase(t *testing.T) {
	b := newBuildEnv(t)
	b.published()
	mustExec(t, b.db, `UPDATE assignment SET head_revision_id = $2, head_revision = head_revision + 1 WHERE machine = $1`,
		b.machine, b.publishEnv.assignmentRevision([]string{"standard"}, "site/gone"))
	tx, err := b.db.BeginTx(t.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	m, err := standing(t.Context(), tx, b.cluster, b.machine)
	if err != nil || m.importBase != "" || m.assignment == "" || len(m.faults) > 0 {
		t.Fatalf("import base %q, assignment %q, faults %+v, %v", m.importBase, m.assignment, m.faults, err)
	}
	if _, texts, err := storedTexts(m); err != nil || len(texts) > 0 {
		t.Errorf("%d texts, %v", len(texts), err)
	}
}

// TestSelectionFaults: the read names every fault of one machine's selections, and has one exactly where a
// publication refuses them.
func TestSelectionFaults(t *testing.T) {
	const machine = "m"
	fragment := func(cause, name, layer string) selectionFault {
		return selectionFault{cause: cause, fragment: name, layer: layer}
	}
	two := selectionFault{cause: faultTwo, fragment: "ntp", sources: []map[string]any{
		{"profile": "base", "revision": "ntp-1"}, {"fragment": "ntp", "revision": "ntp-2"}}}
	for _, c := range []struct {
		name   string
		change func(r *snapshotReader, sel selections)
		want   []selectionFault
	}{
		{"none", func(*snapshotReader, selections) {}, nil},
		{"a fragment without a revision", func(r *snapshotReader, sel selections) {
			sel.fragments["asr"]["site"] = []string{"dns", "gone"}
		}, []selectionFault{fragment(faultNoRevision, "gone", "site")}},
		{"a profile without a revision", func(r *snapshotReader, sel selections) {
			sel.profiles["asr"] = []string{"gone", "base"}
		}, []selectionFault{{cause: faultNoRevision, profile: "gone"}}},
		{"a fragment that moved to another layer", func(r *snapshotReader, sel selections) {
			sel.revisions["dns-1"] = [2]string{"dns", "role"}
		}, []selectionFault{fragment(faultLayer, "dns", "site")}},
		{"a pin that its fragment has left", func(r *snapshotReader, sel selections) {
			r.states["fragment"]["ntp"] = sourceState{revision: "ntp-2"}
		}, []selectionFault{{cause: faultPin, profile: "base", fragment: "ntp", revision: "ntp-1"}}},
		{"a shared profile's old pin is taken as written", func(r *snapshotReader, sel selections) {
			r.states["fragment"]["ntp"] = sourceState{revision: "ntp-2"}
			sel.shared["base-1"] = true
		}, nil},
		{"two revisions of one fragment", func(r *snapshotReader, sel selections) {
			r.states["fragment"]["ntp"] = sourceState{revision: "ntp-2"}
			sel.shared["base-1"] = true
			sel.fragments["asr"]["global"] = []string{"ntp"}
		}, []selectionFault{two}},
		{"three at once", func(r *snapshotReader, sel selections) {
			sel.fragments["asr"]["site"] = []string{"gone", "dns"}
			sel.fragments["asr"]["role"] = []string{"dns", "lost"}
		}, []selectionFault{fragment(faultNoRevision, "gone", "site"), fragment(faultLayer, "dns", "role"), fragment(faultNoRevision, "lost", "role")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := &snapshotReader{states: map[string]map[string]sourceState{
				"fragment": {"ntp": {revision: "ntp-1"}, "dns": {revision: "dns-1"}}, "profile": {"base": {revision: "base-1"}}}}
			sel := selections{
				profiles:  map[string][]string{"asr": {"base"}},
				fragments: map[string]map[string][]string{"asr": {"site": {"dns"}}},
				pins:      map[string][]string{"base-1": {"ntp-1"}},
				named:     map[string]string{"base-1": "base"},
				revisions: map[string][2]string{"ntp-1": {"ntp", "global"}, "ntp-2": {"ntp", "global"}, "dns-1": {"dns", "site"}},
				shared:    map[string]bool{},
			}
			c.change(r, sel)
			m := snapshotMachine{machine: machine, assignment: "asr"}
			got := r.faults(sel, m)
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %+v, want %+v", got, c.want)
			}
			all := []snapshotMachine{m}
			if refused := r.checkSelections(sel, []string{"base-1"}, all) != nil || sel.pinConflict(r, all) != nil; refused != (len(got) > 0) {
				t.Errorf("a publication refuses: %v, the read names %d", refused, len(got))
			}
		})
	}
}
