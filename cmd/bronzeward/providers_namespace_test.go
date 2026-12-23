package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/id"
)

// namespaceStandIn answers every request 404 and records its X-Vault-Namespace header values.
func namespaceStandIn(t *testing.T) (addr string, sent func() [][]string) {
	t.Helper()
	var mu sync.Mutex
	var seen [][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, slices.Clone(r.Header.Values("X-Vault-Namespace")))
		mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() [][]string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}
}

// loadProvider loads a whole configuration whose provider block points at addr, with the optional
// namespace line, and returns its provider as config.Load resolves it.
func loadProvider(t *testing.T, addr, namespaceLine string) *config.Provider {
	t.Helper()
	dir := t.TempDir()
	tok := func(name string) string {
		p := filepath.Join(dir, name)
		writeFile(t, p, "synthetic-"+name+"-token\n", 0o600)
		return p
	}
	yaml := "listen: 127.0.0.1:0\ndatabase:\n  dsn: postgres://x\nauth:\n  oidc:\n    issuer: https://idp.test\n    audience: bronzeward\n" +
		"execution: {maxTransportDeadline: 5m}\nprovider:\n  address: " + addr + "\n" + namespaceLine +
		"  keys: {baseline: bw-baseline, staging: bw-staging, digest: bw-digest, artifact: bw-artifact}\n" +
		fmt.Sprintf("  ingestionTokenFile: %s\n  compilerTokenFile: %s\n  metadataTokenFile: %s\n  executorTokenFile: %s\n  signerTokenFile: %s\n  presenceTokenFile: %s\n",
			tok("ingestion"), tok("compiler"), tok("metadata"), tok("executor"), tok("signer"), tok("presence")) +
		"ingestion: {instance: a, heartbeat: 5s, lease: 15s, absoluteExpiry: 10m, sweep: 15s}\n"
	c, err := config.Load(strings.NewReader(yaml))
	if err != nil {
		t.Fatal(err)
	}
	return c.Provider
}

// callAll makes one request through each client providerClients builds.
func callAll(t *testing.T, p *config.Provider) {
	t.Helper()
	ctx := t.Context()
	ing, pub, exe, sg, pr, _, err := providerClients(p)
	if err != nil {
		t.Fatal(err)
	}
	cluster := id.New(id.Cluster)
	ing.EncryptBaseline(ctx, []byte("x"))
	pub.Compiler.EncryptArtifact(ctx, []byte("x"))
	pub.Meta.Transit(ctx, "bw-artifact")
	exe.DecryptArtifact(ctx, "vault:v1:AAAA", 1)
	sg.ReadCAKey(ctx, cluster)
	pr.CAKeyMetadata(ctx, cluster)
}

const identities = 6 // ingestion, compiler, metadata, executor, signer, presence

// A configuration without provider.namespace sends X-Vault-Namespace: bronzeward on every request
// of every identity the server builds (ginsys/bronzeward#1450 criterion 1), from Load to the wire.
func TestProviderClientsSendTheDefaultNamespace(t *testing.T) {
	addr, sent := namespaceStandIn(t)
	callAll(t, loadProvider(t, addr, ""))
	got := sent()
	if len(got) < identities {
		t.Fatalf("%d requests, want at least one per identity (%d)", len(got), identities)
	}
	for i, v := range got {
		if !slices.Equal(v, []string{"bronzeward"}) {
			t.Errorf("request %d carried X-Vault-Namespace %q, want exactly [bronzeward]", i, v)
		}
	}
}

func TestProviderClientsSendAConfiguredNamespace(t *testing.T) {
	addr, sent := namespaceStandIn(t)
	callAll(t, loadProvider(t, addr, "  namespace: ops/bao\n"))
	for i, v := range sent() {
		if !slices.Equal(v, []string{"ops/bao"}) {
			t.Errorf("request %d carried X-Vault-Namespace %q, want exactly [ops/bao]", i, v)
		}
	}
}

// namespace: "" is the root namespace: no header at all (criterion 2).
func TestProviderClientsSendNoHeaderForTheRoot(t *testing.T) {
	addr, sent := namespaceStandIn(t)
	callAll(t, loadProvider(t, addr, "  namespace: \"\"\n"))
	got := sent()
	if len(got) < identities {
		t.Fatalf("%d requests, want at least one per identity (%d)", len(got), identities)
	}
	for i, v := range got {
		if len(v) != 0 {
			t.Errorf("request %d carried X-Vault-Namespace %q, want none", i, v)
		}
	}
}
