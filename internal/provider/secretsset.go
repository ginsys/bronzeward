package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/ginsys/bronzeward/internal/id"
)

// The members of a cluster's Talos secrets set as the provider holds it (persistence-api.md §3.3):
// one string each, a certificate and its key in PEM. A part the first key did not hold has no member.
// The os CA key is not one: it is at CAKeyPath.
const (
	SetClusterID                 = "clusterId"
	SetClusterSecret             = "clusterSecret"
	SetBootstrapToken            = "bootstrapToken"
	SetTrustdToken               = "trustdToken"
	SetAESCBCEncryptionSecret    = "aescbcEncryptionSecret"
	SetSecretboxEncryptionSecret = "secretboxEncryptionSecret"
	// SetEtcdEncryptionConfig is the whole configuration of a KubeEtcdEncryptionConfig document, as
	// YAML, so that no key it holds is lost. A secrets bundle has no place for it.
	SetEtcdEncryptionConfig = "etcdEncryptionConfig"
	SetEtcdCrt              = "etcdCrt"
	SetEtcdKey              = "etcdKey"
	SetK8sCrt               = "k8sCrt"
	SetK8sKey               = "k8sKey"
	SetK8sAggregatorCrt     = "k8sAggregatorCrt"
	SetK8sAggregatorKey     = "k8sAggregatorKey"
	SetK8sServiceAccountKey = "k8sServiceAccountKey"
)

// setParts are the parts a set is asked for, by the name an answer gives a missing one (§3.4), each
// with the members any of which holds it.
var setParts = []struct {
	name    string
	members []string
}{
	{"cluster-id", []string{SetClusterID}},
	{"cluster-secret", []string{SetClusterSecret}},
	{"bootstrap-token", []string{SetBootstrapToken}},
	{"trustd-token", []string{SetTrustdToken}},
	{"etcd-encryption-key", []string{SetAESCBCEncryptionSecret, SetSecretboxEncryptionSecret, SetEtcdEncryptionConfig}},
	{"etcd-ca", []string{SetEtcdKey}},
	{"kubernetes-ca", []string{SetK8sKey}},
	{"kubernetes-aggregator-ca", []string{SetK8sAggregatorKey}},
	{"kubernetes-service-account-key", []string{SetK8sServiceAccountKey}},
}

// SecretsSet is a cluster's Talos secrets set, the os CA key aside. Like CAKey it does not render:
// every fmt verb prints a placeholder and the marshallers fail, and each value sits behind a pointer
// to a string. Member is the one way out of a value.
type SecretsSet struct{ members map[string]*string }

// NewSecretsSet is the set of the members given; an empty value is no member.
func NewSecretsSet(members map[string]string) SecretsSet {
	s := SecretsSet{members: map[string]*string{}}
	for name, v := range members {
		if v != "" {
			s.members[name] = &v
		}
	}
	return s
}

// Member is a copy of the named member's value, "" when the set has none.
func (s SecretsSet) Member(name string) string {
	if p := s.members[name]; p != nil {
		return *p
	}
	return ""
}

// Missing names the parts the set does not hold, in the contract's order (§3.4); it is never nil and
// holds no value.
func (s SecretsSet) Missing() []string {
	missing := []string{}
	for _, part := range setParts {
		held := false
		for _, m := range part.members {
			held = held || s.members[m] != nil
		}
		if !held {
			missing = append(missing, part.name)
		}
	}
	return missing
}

const secretsSetText = "[talos secrets set]"

var errSecretsSetRender = errors.New("provider: a talos secrets set is not marshalled")

func (SecretsSet) Format(f fmt.State, _ rune)   { io.WriteString(f, secretsSetText) }
func (SecretsSet) MarshalJSON() ([]byte, error) { return nil, errSecretsSetRender }
func (SecretsSet) MarshalText() ([]byte, error) { return nil, errSecretsSetRender }
func (SecretsSet) MarshalYAML() (any, error)    { return nil, errSecretsSetRender }

const secretsSetPrefix = "access/talos-secrets/"

// SecretsSetPath is the KV path of a cluster's secrets set, access/talos-secrets/<cluster>
// (persistence-api.md §3.3): a path of its own, which the signer's policy alone grants.
func SecretsSetPath(cluster string) (string, error) {
	if err := id.MustHave(cluster, id.Cluster); err != nil {
		return "", fmt.Errorf("provider: secrets set path cluster: %w", err)
	}
	return secretsSetPrefix + cluster, nil
}

// SecretsSetVersion identifies one version of a cluster's secrets set. It holds no secret.
type SecretsSetVersion struct {
	Path        string
	Version     int
	CreatedTime time.Time
}

// ReadSecretsSetVersion is the version number of cluster's latest secrets set, which the next write
// is checked against. The provider answers with the data, which is dropped here: no method returns a
// stored set. No version is ErrAbsent; the rest is as ReadCAKey.
func (s *Signer) ReadSecretsSetVersion(ctx context.Context, cluster string) (int, error) {
	p, err := SecretsSetPath(cluster)
	if err != nil {
		return 0, err
	}
	l, err := readLatest(ctx, s.c, p)
	if err != nil {
		return 0, err
	}
	return l.version, nil
}

// WriteSecretsSet stores set as the next version at cluster's secrets set path, check-and-set as
// WriteCAKey. A set with no member is written too, so that every first key has a version of its own.
func (s *Signer) WriteSecretsSet(ctx context.Context, cluster string, set SecretsSet, cas int) (SecretsSetVersion, error) {
	p, err := SecretsSetPath(cluster)
	if err != nil {
		return SecretsSetVersion{}, err
	}
	if cas < 0 {
		return SecretsSetVersion{}, errors.New("provider: a cas of 0 or more is required")
	}
	data := map[string]string{}
	for name, v := range set.members {
		data[name] = *v
	}
	version, created, err := writeKV(ctx, s.c, p, cas, data)
	if err != nil {
		return SecretsSetVersion{}, err
	}
	return SecretsSetVersion{Path: p, Version: version, CreatedTime: created}, nil
}
