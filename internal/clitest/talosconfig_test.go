package clitest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	clientconfig "github.com/siderolabs/talos/pkg/machinery/client/config"

	"github.com/ginsys/bronzeward/internal/talos"
)

// TestClusterTalosconfig runs cluster talosconfig through the CLI against a server with a provider and a
// Talos stand-in (persistence-api.md §3.4, ginsys/bronzeward#1481): the saved file signs in to the node,
// and neither its key nor the cluster's secrets are in the command's output or arguments.
func TestClusterTalosconfig(t *testing.T) {
	f, bao := startProvider(t, "viewer")
	in := newInjector(t, f.base)
	in.writing = true
	f.want(f.ctl(nil, "", "context", "add", "human", "--server", in.URL, "--certificate-authority", in.ca,
		"--issuer", f.iss.URL, "--client-id", "BWSYNTH-cli", "--audience", "bronzeward", "--oidc-token-file", f.humanFile()), 0, "credential oidc")
	f.store(f.humanFile(), f.mint("h-all", ""), "")
	s := f.seed()
	ctl := func(args ...string) result { return f.scan(f.exec(nil, "", args...), args) }
	st := f.newStandIn(t, bao.b, s, ctl)
	// The file names the endpoints of the machines whose imported role is controlplane.
	f.importMachine(t, s.machine, s.draft)

	out := filepath.Join(t.TempDir(), "talosconfig")
	args := []string{"--context", "human", "cluster", "talosconfig", s.cluster, "--out", out, "--lifetime", "1h"}
	r := ctl(args...)
	f.want(r, 0, "Saved the talosconfig", "Nothing revokes it", st.node.Endpoint)
	info, err := os.Stat(out)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the saved file: %v, err %v; want mode 0600", info, err)
	}
	doc, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := clientconfig.FromBytes(doc)
	if err != nil {
		t.Fatal("the saved file is no talosconfig")
	}
	key := cfg.Contexts[cfg.Context].Key
	for _, where := range []string{strings.Join(args, " "), r.out, r.err} {
		if l := st.leaks(where); len(l) > 0 || strings.Contains(where, key) {
			t.Errorf("output or argv holds the file's key or the stand-in's %v", l)
		}
	}
	node, err := talos.Dial(t.Context(), doc, st.node.Endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close() //nolint:errcheck
	if v, err := node.Version(t.Context()); err != nil || v == "" {
		t.Errorf("Version through the saved file: %q, %v", v, err)
	}
}
