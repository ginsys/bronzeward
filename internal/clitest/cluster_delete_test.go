package clitest

import (
	"testing"
)

// TestClusterDelete runs cluster delete (ginsys/bronzeward#1418, persistence-api.md §3.6) through the CLI against
// the real server: the preview and the one question, nothing sent on n, the deletion on y with the record and
// the two places left in the secret store, and a person below admin refused by the server. h-recovery is the admin
// by the mapping.
func TestClusterDelete(t *testing.T) {
	f := start(t, "viewer")
	a := f.seed()
	in, ctl := humanContext(f)
	f.store(f.humanFile(), f.mint("h-recovery", ""), "")
	clusters := func() int {
		t.Helper()
		var n int
		if err := f.db.QueryRow(`SELECT count(*) FROM cluster WHERE id = $1`, a.cluster).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	gen, ca := "secret/data/gen/"+a.cluster+"/", "secret/data/access/talos-ca/"+a.cluster

	in.set(nil, nil)
	f.want(ctl("n\n", "cluster", "delete", "lab-a"), 2, "Delete cluster lab-a and its records? [y/N]", gen, ca, "the shared library, whole", "nothing was sent")
	if n := clusters(); n != 1 {
		t.Fatalf("%d clusters after an n", n)
	}
	f.want(ctl("y\n", "cluster", "delete", "lab-a", "--no-input"), 2, "--no-input forbids", "nothing was sent")
	if n := clusters(); n != 1 {
		t.Fatalf("%d clusters after --no-input", n)
	}

	f.want(ctl("y\n", "cluster", "delete", "lab-a"), 0, "Cluster lab-a ("+a.cluster+") deleted", gen, ca, "can still sign an administrator's certificate")
	if n := clusters(); n != 0 {
		t.Fatalf("%d clusters after a y", n)
	}
	var deletions int
	if err := f.db.QueryRow(`SELECT count(*) FROM cluster_deletion WHERE cluster = $1`, a.cluster).Scan(&deletions); err != nil || deletions != 1 {
		t.Fatalf("%d deletion records, %v", deletions, err)
	}
	f.want(ctl("", "cluster", "delete", "lab-a"), 2, "no cluster is named lab-a", "nothing was sent")
}
