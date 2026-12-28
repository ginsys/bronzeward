package api

import (
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// readCluster reads each machine of a stored cluster as places, in a transaction that can write nothing.
func readCluster(t *testing.T, db *sql.DB, cluster string) ([]snapshotMachine, []readPlaces) {
	t.Helper()
	tx, err := db.BeginTx(t.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	machines, sources, err := standing(t.Context(), tx, cluster)
	if err != nil {
		t.Fatal(err)
	}
	var out []readPlaces
	for _, m := range machines {
		at, texts, err := storedTexts(m, sources)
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
		name     string
		machines int
		refused  bool // a publication refuses what is stored
		seed     func(t *testing.T) (*API, string)
	}{
		{"four machines that repeat settings", 4, false, func(t *testing.T) (*API, string) {
			p := newProposalEnv(t)
			return p.a, p.cluster
		}},
		{"a profile, its fragments and one more", 1, true, func(t *testing.T) (*API, string) {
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
			for i, got := range read {
				if got.unread != "" || len(got.result.Settings) == 0 {
					t.Errorf("machine %s cannot be read as places: %s %v", machines[i].machine, got.unread, got.at)
				}
			}
			if len(read) != c.machines {
				t.Errorf("%d machines read, want %d", len(read), c.machines)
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
	tx, err := c.db.BeginTx(t.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	machines, sources, err := standing(t.Context(), tx, c.cluster)
	if err != nil || len(machines) != 1 {
		t.Fatalf("machines %+v, %v", machines, err)
	}
	_, texts, err := storedTexts(machines[0], sources)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := texts[0].Keys[ingest.CAKeyName], fmt.Sprintf("%s@%d", c.path, c.act.Version); got != want {
		t.Errorf("the key is %q, want %q", got, want)
	}
}
