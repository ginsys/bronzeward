package signer_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/generate"
	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"github.com/siderolabs/talos/pkg/machinery/config/machine"
	"go.yaml.in/yaml/v4"

	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/talos/signer"
	"github.com/ginsys/bronzeward/internal/talos/talostest"
)

// newBundle is a synthetic secrets bundle of a cluster made under the version contract vc, as
// talosctl gen secrets makes one: aescbc encryption below Talos 1.3, secretbox from it on.
func newBundle(t *testing.T, vc *config.VersionContract) *secrets.Bundle {
	t.Helper()
	b, err := secrets.NewBundle(secrets.NewFixedClock(time.Now().Add(-time.Hour)), vc)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// generated is the control plane configuration talosctl would generate from b under vc.
func generated(t *testing.T, b *secrets.Bundle, vc *config.VersionContract) []byte {
	t.Helper()
	in, err := generate.NewInput("c", "https://10.0.0.1:6443", "1.37.1",
		generate.WithSecretsBundle(b), generate.WithVersionContract(vc))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := in.Config(machine.TypeControlPlane)
	if err != nil {
		t.Fatal(err)
	}
	out, err := cfg.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// members is what a set of b holds, the encryption document aside.
func members(b *secrets.Bundle) map[string]string {
	return map[string]string{
		provider.SetClusterID:                 b.Cluster.ID,
		provider.SetClusterSecret:             b.Cluster.Secret,
		provider.SetBootstrapToken:            b.Secrets.BootstrapToken,
		provider.SetTrustdToken:               b.TrustdInfo.Token,
		provider.SetAESCBCEncryptionSecret:    b.Secrets.AESCBCEncryptionSecret,
		provider.SetSecretboxEncryptionSecret: b.Secrets.SecretboxEncryptionSecret,
		provider.SetEtcdCrt:                   string(b.Certs.Etcd.Crt),
		provider.SetEtcdKey:                   string(b.Certs.Etcd.Key),
		provider.SetK8sCrt:                    string(b.Certs.K8s.Crt),
		provider.SetK8sKey:                    string(b.Certs.K8s.Key),
		provider.SetK8sAggregatorCrt:          string(b.Certs.K8sAggregator.Crt),
		provider.SetK8sAggregatorKey:          string(b.Certs.K8sAggregator.Key),
		provider.SetK8sServiceAccountKey:      string(b.Certs.K8sServiceAccount.Key),
	}
}

// wantSet fails unless set holds each member of want, "" meaning none. No value is printed.
func wantSet(t *testing.T, set provider.SecretsSet, want map[string]string) {
	t.Helper()
	for name, v := range want {
		switch got := set.Member(name); {
		case got == v:
		case v == "":
			t.Errorf("%s: a member the first key does not hold", name)
		case got == "":
			t.Errorf("%s: missing", name)
		default:
			t.Errorf("%s: not the cluster's", name)
		}
	}
}

// compact removes the line breaks and indentation a YAML encoder may fold a value with.
func compact(s string) string { return strings.Join(strings.Fields(s), "") }

// Each of the three first keys yields the set the cluster was made with (persistence-api.md §3.4),
// from a v1alpha1 configuration, from v1.14 documents and from v1.15 ones, whose etcd CA is in the
// EtcdCAConfig document, with either encryption provider. wantSet compares the bytes.
func TestExtractFirstKeySet(t *testing.T) {
	for name, c := range map[string]struct{ bundle, config *config.VersionContract }{
		"secretbox, v1alpha1":        {config.TalosVersion1_14, config.TalosVersion1_12},
		"secretbox, documents":       {config.TalosVersion1_14, config.TalosVersion1_14},
		"secretbox, v1.15 documents": {config.TalosVersion1_15, config.TalosVersion1_15},
		"aescbc, v1alpha1":           {config.TalosVersion1_2, config.TalosVersion1_2},
		"aescbc, documents":          {config.TalosVersion1_2, config.TalosVersion1_14},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBundle(t, c.bundle)
			cfg := generated(t, b, c.config)
			if got, want := bytes.Contains(cfg, []byte("kind: EtcdCAConfig")), c.config == config.TalosVersion1_15; got != want {
				t.Fatalf("an EtcdCAConfig document: %v, want %v", got, want)
			}
			bundleText, err := yaml.Marshal(b)
			if err != nil {
				t.Fatal(err)
			}
			pki := talostest.NewPKI(t)
			node := talostest.Serve(t, pki)
			node.SetMachineConfig(t, cfg)
			document := bytes.Contains(cfg, []byte("kind: KubeEtcdEncryptionConfig"))
			for kind, doc := range map[signer.Kind][]byte{
				signer.MachineConfig: cfg, signer.SecretsBundle: bundleText, signer.Talosconfig: pki.Talosconfig("a:1", "", ""),
			} {
				ca, set, err := signer.ExtractFirstKey(ctx(t), kind, doc, node.Endpoint)
				if err != nil {
					t.Fatalf("%s: %v", kind, err)
				}
				if !bytes.Equal(ca.Key(), b.Certs.OS.Key) {
					t.Fatalf("%s: not the cluster's os CA key", kind)
				}
				wantSet(t, set, members(b))
				if got := set.Missing(); len(got) != 0 {
					t.Errorf("%s: missing %q", kind, got)
				}
				// The encryption document is kept wherever the configuration holds one.
				kept := set.Member(provider.SetEtcdEncryptionConfig)
				if want := document && kind != signer.SecretsBundle; (kept != "") != want {
					t.Errorf("%s: the encryption configuration is kept: %v, want %v", kind, kept != "", want)
				}
			}
		})
	}
}

// encryptionDocument is a KubeEtcdEncryptionConfig holding several keys of both providers, under
// names that are not Talos's, and a provider a set has no member for.
const encryptionDocument = `---
apiVersion: v1alpha1
kind: KubeEtcdEncryptionConfig
config:
  resources:
    - providers:
        - secretbox:
            keys:
              - {name: mine, secret: synthetic-secretbox-first}
              - {name: key2, secret: synthetic-secretbox-second}
        - aescbc:
            keys:
              - {name: older, secret: synthetic-aescbc-first}
              - {name: key1, secret: synthetic-aescbc-second}
        - aesgcm:
            keys:
              - {name: other, secret: synthetic-aesgcm}
        - identity: {}
      resources:
        - secrets
`

// No key of an encryption document is dropped: the set keeps the document's configuration whole,
// beside the first secretbox and aescbc keys of the block that encrypts secrets.
func TestExtractFirstKeyEncryptionKeys(t *testing.T) {
	ca := newCA(t)
	doc := append(controlPlane(ca), []byte(encryptionDocument)...)
	_, set, err := signer.ExtractFirstKey(ctx(t), signer.MachineConfig, doc, "192.0.2.1:50000")
	if err != nil {
		t.Fatal(err)
	}
	wantSet(t, set, map[string]string{
		provider.SetSecretboxEncryptionSecret: "synthetic-secretbox-first",
		provider.SetAESCBCEncryptionSecret:    "synthetic-aescbc-first",
	})
	kept := set.Member(provider.SetEtcdEncryptionConfig)
	for _, want := range []string{
		"mine", "older", "synthetic-secretbox-first", "synthetic-secretbox-second",
		"synthetic-aescbc-first", "synthetic-aescbc-second", "synthetic-aesgcm",
	} {
		if !strings.Contains(compact(kept), want) {
			t.Errorf("the kept configuration lacks a key or a name of the document")
		}
	}
	if slices.Contains(set.Missing(), "etcd-encryption-key") {
		t.Error("the encryption key is named missing")
	}
}

// A part the first key does not hold is named and has no member; an absent bootstrap token is not
// the "." the machinery reads it as.
func TestExtractFirstKeyMissingParts(t *testing.T) {
	ca := newCA(t)
	all := []string{
		"cluster-id", "cluster-secret", "bootstrap-token", "trustd-token", "etcd-encryption-key",
		"etcd-ca", "kubernetes-ca", "kubernetes-aggregator-ca", "kubernetes-service-account-key",
	}
	half := "cluster:\n  token: abcdef.\n  clusterName: c\n  ca:\n    crt: " + b64(ca.Crt) + "\n"
	for name, c := range map[string]struct {
		kind signer.Kind
		doc  []byte
	}{
		"a configuration with the os CA alone": {signer.MachineConfig, controlPlane(ca)},
		"a bundle with the os CA alone":        {signer.SecretsBundle, bundle(ca)},
		"half a token and a CA without a key":  {signer.MachineConfig, append(controlPlane(ca), []byte(half)...)},
	} {
		_, set, err := signer.ExtractFirstKey(ctx(t), c.kind, c.doc, "192.0.2.1:50000")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := set.Missing(); !slices.Equal(got, all) {
			t.Errorf("%s: missing %q, want every part", name, got)
		}
		wantSet(t, set, map[string]string{provider.SetBootstrapToken: "", provider.SetK8sCrt: "", provider.SetK8sKey: ""})
	}
}

// A legacy service account key is kept where the configuration names no cluster endpoint, which the
// machinery's builder reads as no key at all.
func TestExtractFirstKeyServiceAccountWithoutEndpoint(t *testing.T) {
	ca := newCA(t)
	const key = "synthetic-service-account-key"
	doc := append(controlPlane(ca), []byte("cluster:\n  serviceAccount:\n    key: "+b64([]byte(key))+"\n")...)
	_, set, err := signer.ExtractFirstKey(ctx(t), signer.MachineConfig, doc, "192.0.2.1:50000")
	if err != nil {
		t.Fatal(err)
	}
	wantSet(t, set, map[string]string{provider.SetK8sServiceAccountKey: key})
	if slices.Contains(set.Missing(), "kubernetes-service-account-key") {
		t.Error("the service account key is named missing")
	}
}

// A set renders nothing under any verb or marshaller, in a struct that holds it too.
func TestSecretsSetDoesNotRender(t *testing.T) {
	b := newBundle(t, config.TalosVersion1_14)
	_, set, err := signer.ExtractFirstKey(ctx(t), signer.MachineConfig, generated(t, b, config.TalosVersion1_14), "192.0.2.1:50000")
	if err != nil {
		t.Fatal(err)
	}
	holder := struct{ set provider.SecretsSet }{set}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		out := fmt.Sprintf(verb, set) + fmt.Sprintf(verb, holder) + fmt.Sprintf(verb, &holder)
		for name, secret := range members(b) {
			if secret == "" {
				continue
			}
			if strings.Contains(out, secret) || strings.Contains(out, fmt.Sprintf("%x", secret)) ||
				strings.Contains(out, base64.StdEncoding.EncodeToString([]byte(secret))) {
				t.Errorf("%s renders %s", verb, name)
			}
		}
	}
	if _, err := yaml.Marshal(set); err == nil {
		t.Error("a set marshals to YAML")
	}
}
