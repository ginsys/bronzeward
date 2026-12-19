package signer

import (
	"bytes"
	"context"
	"slices"
	"strings"

	"github.com/siderolabs/crypto/x509"
	"github.com/siderolabs/talos/pkg/machinery/config"
	coreconfig "github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"go.yaml.in/yaml/v4"

	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/talos"
)

// ExtractFirstKey is Extract, with the cluster's Talos secrets set the first key holds
// (persistence-api.md §3.4): one node read gives both. A part the first key does not hold has no
// member, which is no refusal.
func ExtractFirstKey(ctx context.Context, kind Kind, document []byte, endpoint string, opts ...talos.DialOption) (provider.CAKey, provider.SecretsSet, error) {
	ca, source, err := extract(ctx, kind, document, endpoint, opts)
	if err != nil {
		return provider.CAKey{}, provider.SecretsSet{}, err
	}
	if kind == SecretsBundle {
		return ca, bundleSet(source), nil
	}
	return ca, configSet(source), nil
}

// bundleSet is the set of a secrets bundle as written.
func bundleSet(document []byte) (set provider.SecretsSet) {
	defer func() {
		if recover() != nil {
			set = provider.SecretsSet{}
		}
	}()
	var b secrets.Bundle
	if yaml.NewDecoder(bytes.NewReader(document)).Decode(&b) != nil {
		return provider.SecretsSet{}
	}
	return provider.NewSecretsSet(members(&b))
}

// withoutEncryptionDocument hides a configuration's KubeEtcdEncryptionConfig from the machinery's
// bundle builder, which keeps one key of it and fails on a shape it does not expect; configSet reads
// the document itself.
type withoutEncryptionDocument struct{ config.Config }

func (withoutEncryptionDocument) K8sEtcdEncryptionConfig() coreconfig.K8sEtcdEncryptionConfig {
	return nil
}

// configSet is the set of a control plane machine configuration, as the machinery builds a bundle
// from one. The builder panics on some configurations; such a set is empty and every part is named
// missing.
func configSet(document []byte) (set provider.SecretsSet) {
	defer func() {
		if recover() != nil {
			set = provider.SecretsSet{}
		}
	}()
	cfg, err := configloader.NewFromBytes(document)
	if err != nil {
		return provider.SecretsSet{}
	}
	b, err := secrets.NewBundleFromConfig(secrets.NewClock(), withoutEncryptionDocument{cfg})
	if err != nil {
		return provider.SecretsSet{}
	}
	m := members(b)
	// The machinery hides a legacy service account key when the configuration names no cluster
	// endpoint; the key is still the document's.
	if m[provider.SetK8sServiceAccountKey] == "" {
		if raw := cfg.RawV1Alpha1(); raw != nil && raw.ClusterConfig != nil && raw.ClusterConfig.ClusterServiceAccount != nil {
			if key := raw.ClusterConfig.ClusterServiceAccount.Key; len(key) > 0 {
				m[provider.SetK8sServiceAccountKey] = string(key)
			}
		}
	}
	if enc := cfg.K8sEtcdEncryptionConfig(); enc != nil {
		// The document replaces the v1alpha1 fields, as it does in Talos.
		m[provider.SetSecretboxEncryptionSecret], m[provider.SetAESCBCEncryptionSecret] = "", ""
		if whole, err := yaml.Marshal(enc.EtcdEncryptionConfig()); err == nil {
			m[provider.SetEtcdEncryptionConfig] = string(whole)
			m[provider.SetSecretboxEncryptionSecret], m[provider.SetAESCBCEncryptionSecret] = firstKeys(whole)
		}
	}
	return provider.NewSecretsSet(m)
}

// firstKeys is the first secretbox and aescbc key of the first block of an encryption configuration
// that encrypts secrets; "" where there is none.
func firstKeys(document []byte) (secretbox, aescbc string) {
	type keys struct {
		Keys []struct {
			Secret string `yaml:"secret"`
		} `yaml:"keys"`
	}
	var c struct {
		Resources []struct {
			Resources []string `yaml:"resources"`
			Providers []struct {
				Secretbox keys `yaml:"secretbox"`
				AESCBC    keys `yaml:"aescbc"`
			} `yaml:"providers"`
		} `yaml:"resources"`
	}
	if yaml.Unmarshal(document, &c) != nil {
		return "", ""
	}
	for _, block := range c.Resources {
		if !slices.Contains(block.Resources, "secrets") {
			continue
		}
		for _, p := range block.Providers {
			if secretbox == "" && len(p.Secretbox.Keys) > 0 {
				secretbox = p.Secretbox.Keys[0].Secret
			}
			if aescbc == "" && len(p.AESCBC.Keys) > 0 {
				aescbc = p.AESCBC.Keys[0].Secret
			}
		}
		break
	}
	return secretbox, aescbc
}

// members is the set members of a bundle, "" for a part it does not hold.
func members(b *secrets.Bundle) map[string]string {
	m := map[string]string{}
	if c := b.Cluster; c != nil {
		m[provider.SetClusterID], m[provider.SetClusterSecret] = c.ID, c.Secret
	}
	if s := b.Secrets; s != nil {
		// A configuration without a token reads as ".", and half a token is none.
		if t := s.BootstrapToken; !strings.HasPrefix(t, ".") && !strings.HasSuffix(t, ".") {
			m[provider.SetBootstrapToken] = t
		}
		m[provider.SetAESCBCEncryptionSecret] = s.AESCBCEncryptionSecret
		m[provider.SetSecretboxEncryptionSecret] = s.SecretboxEncryptionSecret
	}
	if t := b.TrustdInfo; t != nil {
		m[provider.SetTrustdToken] = t.Token
	}
	if c := b.Certs; c != nil {
		pair := func(crt, key string, ca *x509.PEMEncodedCertificateAndKey) {
			if ca != nil && len(ca.Crt) > 0 && len(ca.Key) > 0 {
				m[crt], m[key] = string(ca.Crt), string(ca.Key)
			}
		}
		pair(provider.SetEtcdCrt, provider.SetEtcdKey, c.Etcd)
		pair(provider.SetK8sCrt, provider.SetK8sKey, c.K8s)
		pair(provider.SetK8sAggregatorCrt, provider.SetK8sAggregatorKey, c.K8sAggregator)
		if k := c.K8sServiceAccount; k != nil {
			m[provider.SetK8sServiceAccountKey] = string(k.Key)
		}
	}
	return m
}
