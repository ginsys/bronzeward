package signer

import (
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/ginsys/bronzeward/internal/provider"
	cryptox509 "github.com/siderolabs/crypto/x509"
	"go.yaml.in/yaml/v4"
)

// adminGroup is the group a handed-out Kubernetes client certificate carries (persistence-api.md
// §3.4). The API server gives it every right.
const adminGroup = "system:masters"

// KubeCert is a client certificate and key signed from a cluster's Kubernetes CA for one handout,
// with what is recorded of it. Like Cert it lives only in the memory of the process that signed it
// and does not render; Kubeconfig, for the one answer that hands a person the file, is the way out.
type KubeCert struct {
	ca       provider.SecretsSetVersion
	name     string
	serial   string
	notAfter time.Time
	caCrt    *string // the CA certificate, public, behind a pointer so a verb prints no text from it
	crt, key *string
}

// KubernetesAuthorityNotAfter is when k's CA certificate lapses; a text that is not one CA
// certificate, or whose stated key usage leaves out certificate signing, is ErrSign. The key is not
// read here: SignKubernetes refuses one that does not belong to the certificate. The API server
// refuses a client certificate once its CA has lapsed.
func KubernetesAuthorityNotAfter(k provider.KubernetesCA) (time.Time, error) {
	ca, err := caCertificate(k.Crt())
	if err != nil || !ca.IsCA || (ca.KeyUsage != 0 && ca.KeyUsage&x509.KeyUsageCertSign == 0) {
		return time.Time{}, ErrSign
	}
	return ca.NotAfter.UTC(), nil
}

// SignKubernetes signs a client certificate from k for the user name, of the group system:masters,
// valid from now for life: the lifetime, the back-dating and the rounding are Sign's. The key
// follows the CA's algorithm, and the certificate is for client authentication alone. Whether the
// cluster trusts this CA is not checked: nothing is dialled.
func SignKubernetes(k provider.KubernetesCA, name string, now time.Time, life, max time.Duration) (KubeCert, error) {
	end, err := signedUntil(now, life, max)
	if err != nil {
		return KubeCert{}, err
	}
	if _, err := KubernetesAuthorityNotAfter(k); err != nil {
		return KubeCert{}, err
	}
	ca, err := cryptox509.NewCertificateAuthorityFromCertificateAndKey(&cryptox509.PEMEncodedCertificateAndKey{Crt: k.Crt(), Key: k.Key()})
	if err != nil {
		return KubeCert{}, ErrSign
	}
	pair, err := cryptox509.NewKeyPair(ca,
		cryptox509.CommonName(name),
		cryptox509.Organization(adminGroup),
		cryptox509.NotBefore(now.Add(-notBeforeBackdate)),
		cryptox509.NotAfter(end),
		cryptox509.KeyUsage(x509.KeyUsageDigitalSignature),
		cryptox509.ExtKeyUsage([]x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}))
	if err != nil {
		return KubeCert{}, ErrSign
	}
	block, _ := pem.Decode(pair.CrtPEM)
	if block == nil {
		return KubeCert{}, ErrSign
	}
	parsed, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return KubeCert{}, ErrSign
	}
	if parsed.NotAfter.After(now.Add(max)) || parsed.NotAfter.Before(now.Add(life)) {
		return KubeCert{}, ErrLifetime
	}
	caCrt, crt, key := string(k.Crt()), string(pair.CrtPEM), string(pair.KeyPEM)
	return KubeCert{ca: k.Version(), name: name, serial: parsed.SerialNumber.Text(16), notAfter: parsed.NotAfter.UTC(),
		caCrt: &caCrt, crt: &crt, key: &key}, nil
}

// CA is the identity of the secrets set version the certificate was signed from.
func (c KubeCert) CA() provider.SecretsSetVersion { return c.ca }

// Serial is the certificate's serial number in lower-case hexadecimal.
func (c KubeCert) Serial() string { return c.serial }

// NotAfter is when the certificate lapses, to the whole second, as the certificate states it.
func (c KubeCert) NotAfter() time.Time { return c.notAfter }

type kubeconfig struct {
	APIVersion     string         `yaml:"apiVersion"`
	Kind           string         `yaml:"kind"`
	Clusters       []namedCluster `yaml:"clusters"`
	Users          []namedUser    `yaml:"users"`
	Contexts       []namedContext `yaml:"contexts"`
	CurrentContext string         `yaml:"current-context"`
}

type namedCluster struct {
	Name    string `yaml:"name"`
	Cluster struct {
		Server string `yaml:"server"`
		CA     string `yaml:"certificate-authority-data"`
	} `yaml:"cluster"`
}

type namedUser struct {
	Name string `yaml:"name"`
	User struct {
		Crt string `yaml:"client-certificate-data"`
		Key string `yaml:"client-key-data"`
	} `yaml:"user"`
}

type namedContext struct {
	Name    string `yaml:"name"`
	Context struct {
		Cluster string `yaml:"cluster"`
		User    string `yaml:"user"`
	} `yaml:"context"`
}

// Kubeconfig is the file a person is handed (persistence-api.md §3.4): one context and one cluster
// entry named cluster, at server, and one user named as the certificate is.
func (c KubeCert) Kubeconfig(cluster, server string) ([]byte, error) {
	if c.caCrt == nil || c.crt == nil || c.key == nil {
		return nil, ErrSign
	}
	data := func(pemText string) string { return base64.StdEncoding.EncodeToString([]byte(pemText)) }
	cl, u, cx := namedCluster{Name: cluster}, namedUser{Name: c.name}, namedContext{Name: cluster}
	cl.Cluster.Server, cl.Cluster.CA = server, data(*c.caCrt)
	u.User.Crt, u.User.Key = data(*c.crt), data(*c.key)
	cx.Context.Cluster, cx.Context.User = cluster, c.name
	doc, err := yaml.Marshal(kubeconfig{APIVersion: "v1", Kind: "Config", Clusters: []namedCluster{cl},
		Users: []namedUser{u}, Contexts: []namedContext{cx}, CurrentContext: cluster})
	if err != nil {
		return nil, errKubeconfig // never the marshaller's words: the value holds the key
	}
	return doc, nil
}

var errKubeconfig = errors.New("signer: the kubeconfig could not be written")

const kubeCertText = "[kubernetes certificate]"

var errKubeCertRender = errors.New("signer: a kubernetes certificate is not marshalled")

func (KubeCert) Format(f fmt.State, _ rune)   { io.WriteString(f, kubeCertText) }
func (KubeCert) MarshalJSON() ([]byte, error) { return nil, errKubeCertRender }
func (KubeCert) MarshalText() ([]byte, error) { return nil, errKubeCertRender }
func (KubeCert) MarshalYAML() (any, error)    { return nil, errKubeCertRender }
