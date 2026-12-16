package provider

import (
	"errors"
	"testing"

	"github.com/ginsys/bronzeward/internal/baotest"
	"github.com/ginsys/bronzeward/internal/id"
)

// TestLiveNamespace is ginsys/bronzeward#1450 criterion 3, against the real OpenBao: a namespace, its
// mounts and one identity's policy are made in it; a read and a Transit call work there through a
// client built for that namespace, and the same token is refused through a client built for the root.
func TestLiveNamespace(t *testing.T) {
	root := baotest.New(t)
	in := root.Namespace()
	ctx := t.Context()

	// The generation exists only inside the namespace, written as that namespace's administrator.
	cl := id.New(id.Cluster)
	gp, err := ParseGenerationPath(seed(t, in, cl, id.New(id.Ingestion)))
	if err != nil {
		t.Fatal(err)
	}
	tok := in.Token("bw-compiler")

	c, err := NewCompiler(in.Addr, in.Ns(), tokenOf(tok), "bw-artifact")
	if err != nil {
		t.Fatal(err)
	}
	v, _, err := c.ReadGeneration(ctx, gp, 1)
	if err != nil {
		t.Fatalf("reading the generation inside namespace %q: %v", in.Ns(), err)
	}
	if d, err := v.Decode(); err != nil || d != "synthetic" {
		t.Fatalf("the generation read inside the namespace: %q, %v", d, err)
	}
	if _, err := c.EncryptArtifact(ctx, []byte("artifact")); err != nil {
		t.Fatalf("a Transit call inside namespace %q: %v", in.Ns(), err)
	}

	// The same token through a client that sends no namespace reaches the root, where the token is
	// unknown: refused on the read and on the Transit call.
	r, err := NewCompiler(in.Addr, "", tokenOf(tok), "bw-artifact")
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = r.ReadGeneration(ctx, gp, 1)
	mustDeny(t, "the namespace token's read in the root", err)
	_, err = r.EncryptArtifact(ctx, []byte("artifact"))
	mustDeny(t, "the namespace token's Transit call in the root", err)

	// Control: the root holds none of it. An identity with a compiler policy there finds the same
	// path absent, so the read above did not succeed by reaching a copy in the root.
	rc, err := NewCompiler(root.Addr, "", tokenOf(root.Token("bw-compiler")), "bw-artifact")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := rc.ReadGeneration(ctx, gp, 1); !errors.Is(err, ErrAbsent) {
		t.Fatalf("control: the root's own compiler identity reading the same path: %v, want ErrAbsent", err)
	}

	// A namespace that does not exist is a loud error, never an absent secret.
	missing, err := NewCompiler(in.Addr, in.Ns()+"-missing", tokenOf(tok), "bw-artifact")
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = missing.ReadGeneration(ctx, gp, 1)
	if err == nil || errors.Is(err, ErrAbsent) || errors.Is(err, ErrDenied) {
		t.Fatalf("a namespace that does not exist: %v, want an error that is neither absent nor denied", err)
	}
	t.Logf("namespace %q: read and Transit call succeed; the same token is %v in the root; a missing namespace is %v", in.Ns(), ErrDenied, err)
}
