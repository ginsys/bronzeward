package clitest

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"go.yaml.in/yaml/v4"
)

// TestClusterKubeconfig runs cluster kubeconfig through the CLI against a server with a provider
// (persistence-api.md §3.4, ginsys/bronzeward#1486): the saved file holds a client certificate the
// cluster's Kubernetes CA signed for system:masters, and neither its key nor the CA's is in the
// command's output or arguments.
func TestClusterKubeconfig(t *testing.T) {
	f, bao := startProvider(t, "viewer")
	in := newInjector(t, f.base)
	in.writing = true
	f.want(f.ctl(nil, "", "context", "add", "human", "--server", in.URL, "--certificate-authority", in.ca,
		"--issuer", f.iss.URL, "--client-id", "BWSYNTH-cli", "--audience", "bronzeward", "--oidc-token-file", f.humanFile()), 0, "credential oidc")
	f.store(f.humanFile(), f.mint("h-all", ""), "")
	s := f.seed()
	ctl := func(args ...string) result { return f.scan(f.exec(nil, "", args...), args) }
	st := f.newStandIn(t, bao.b, s, ctl)

	// The stand-in's first key holds the Talos CA only; this one holds the Kubernetes CA too.
	talosCA := st.cfg.RawV1Alpha1().MachineConfig.MachineCA
	kubeCA, err := secrets.NewKubernetesCA(time.Now().Add(-time.Hour), nil)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.StdEncoding.EncodeToString
	bundle := "certs:\n  os:\n    crt: " + b64(talosCA.Crt) + "\n    key: " + b64(talosCA.Key) +
		"\n  k8s:\n    crt: " + b64(kubeCA.CrtPEM) + "\n    key: " + b64(kubeCA.KeyPEM) + "\n"
	fk, err := json.Marshal(map[string]string{"kind": "secrets-bundle", "document": bundle, "endpoint": st.node.Endpoint})
	if err != nil {
		t.Fatal(err)
	}
	q, _ := http.NewRequest(http.MethodPost, f.base+"/api/v1/clusters/"+s.cluster+"/first-keys", strings.NewReader(string(fk)))
	q.Header.Set("Authorization", "Bearer "+f.mint("h-all", ""))
	q.Header.Set("Content-Type", "application/json")
	q.Header.Set("Idempotency-Key", "k-first-key-kube-"+s.cluster)
	f.do(q, http.StatusOK)

	out := filepath.Join(t.TempDir(), "kubeconfig")
	args := []string{"--context", "human", "cluster", "kubeconfig", s.cluster, "--out", out, "--lifetime", "1h"}
	r := ctl(args...)
	f.want(r, 0, "Saved the kubeconfig", "Nothing revokes it", "full Kubernetes administrator access", "https://cp.example.test:6443")
	info, err := os.Stat(out)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the saved file: %v, err %v; want mode 0600", info, err)
	}
	doc, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Clusters []struct {
			Cluster struct {
				CA string `yaml:"certificate-authority-data"`
			} `yaml:"cluster"`
		} `yaml:"clusters"`
		Users []struct {
			User struct {
				Crt string `yaml:"client-certificate-data"`
				Key string `yaml:"client-key-data"`
			} `yaml:"user"`
		} `yaml:"users"`
	}
	if err := yaml.Unmarshal(doc, &file); err != nil || len(file.Clusters) != 1 || len(file.Users) != 1 {
		t.Fatal("the saved file is no kubeconfig with one cluster and one user")
	}
	decode := func(s string) []byte {
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			t.Fatal("a member of the saved file is no base64")
		}
		return b
	}
	u := file.Users[0].User
	for _, where := range []string{strings.Join(args, " "), r.out, r.err} {
		if l := st.leaks(where); len(l) > 0 || strings.Contains(where, u.Key) || strings.Contains(where, b64(kubeCA.KeyPEM)) {
			t.Errorf("output or argv holds the file's key, the CA's key or the stand-in's %v", l)
		}
	}
	pair, err := tls.X509KeyPair(decode(u.Crt), decode(u.Key))
	if err != nil {
		t.Fatal("the file's certificate and key are no pair")
	}
	// The file's CA is the set's, and the client certificate is checked against the set's CA alone.
	if got := decode(file.Clusters[0].Cluster.CA); !bytes.Equal(bytes.TrimSpace(got), bytes.TrimSpace(kubeCA.CrtPEM)) {
		t.Error("the file's CA is not the Kubernetes CA of the first key")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(kubeCA.CrtPEM) {
		t.Fatal("the set holds no CA certificate")
	}
	if _, err := pair.Leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		t.Errorf("the client certificate is not one of the cluster's CA: %v", err)
	}
	if o := pair.Leaf.Subject.Organization; len(o) != 1 || o[0] != "system:masters" {
		t.Errorf("the certificate's organisations: %v; want system:masters", o)
	}
}
