package signer_test

import (
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	cryptox509 "github.com/siderolabs/crypto/x509"
	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"go.yaml.in/yaml/v4"

	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/talos/signer"
)

// kubernetesCA is a Kubernetes CA as Talos generates one.
func kubernetesCA(t *testing.T) *cryptox509.PEMEncodedCertificateAndKey {
	t.Helper()
	ca, err := secrets.NewKubernetesCA(time.Now(), nil)
	if err != nil {
		t.Fatal(err)
	}
	return &cryptox509.PEMEncodedCertificateAndKey{Crt: ca.CrtPEM, Key: ca.KeyPEM}
}

func storedKubernetesCA(ca *cryptox509.PEMEncodedCertificateAndKey) provider.KubernetesCA {
	return provider.NewKubernetesCA(ca.Crt, ca.Key)
}

type kubeFile struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Current    string `yaml:"current-context"`
	Clusters   []struct {
		Name    string `yaml:"name"`
		Cluster struct {
			Server string `yaml:"server"`
			CA     string `yaml:"certificate-authority-data"`
		} `yaml:"cluster"`
	} `yaml:"clusters"`
	Users []struct {
		Name string `yaml:"name"`
		User struct {
			Crt string `yaml:"client-certificate-data"`
			Key string `yaml:"client-key-data"`
		} `yaml:"user"`
	} `yaml:"users"`
	Contexts []struct {
		Name    string `yaml:"name"`
		Context struct {
			Cluster string `yaml:"cluster"`
			User    string `yaml:"user"`
		} `yaml:"context"`
	} `yaml:"contexts"`
}

// kubeDocument is c's kubeconfig, parsed, with its certificate.
func kubeDocument(t *testing.T, c signer.KubeCert, cluster, server string) (kubeFile, *x509.Certificate, []byte) {
	t.Helper()
	doc, err := c.Kubeconfig(cluster, server)
	if err != nil {
		t.Fatal(err)
	}
	var f kubeFile
	if err := yaml.Unmarshal(doc, &f); err != nil || len(f.Clusters) != 1 || len(f.Users) != 1 || len(f.Contexts) != 1 {
		t.Fatalf("the kubeconfig: %v, %d clusters, %d users, %d contexts", err, len(f.Clusters), len(f.Users), len(f.Contexts))
	}
	crt, err := base64.StdEncoding.DecodeString(f.Users[0].User.Crt)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(crt)
	if block == nil {
		t.Fatal("the certificate is not PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return f, cert, doc
}

// The certificate is a client certificate of the group system:masters under the name given, that the
// CA's own pool verifies for client authentication and nothing else, and no CA.
func TestSignKubernetes(t *testing.T) {
	for algorithm, ca := range map[string]*cryptox509.PEMEncodedCertificateAndKey{
		"ECDSA": kubernetesCA(t),
		"RSA":   rsaKubernetesCA(t),
	} {
		t.Run(algorithm, func(t *testing.T) {
			const name = "bronzeward:act_ABCDEFGHIJKLMNOPQRSTUVWXYZ"
			now := time.Now()
			c, err := signer.SignKubernetes(storedKubernetesCA(ca), name, now, time.Hour, time.Hour+signer.RoundingSlack)
			if err != nil {
				t.Fatal(err)
			}
			f, cert, _ := kubeDocument(t, c, "prod: the #1 cluster", "https://10.0.0.1:6443")
			if cert.Subject.CommonName != name || !slices.Equal(cert.Subject.Organization, []string{"system:masters"}) {
				t.Errorf("subject %v", cert.Subject)
			}
			if cert.IsCA || cert.KeyUsage != x509.KeyUsageDigitalSignature || !slices.Equal(cert.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}) {
				t.Errorf("CA %v, usage %v, extended %v", cert.IsCA, cert.KeyUsage, cert.ExtKeyUsage)
			}
			if d := now.Sub(cert.NotBefore); d < 300*time.Second || d > 302*time.Second {
				t.Errorf("valid from %s before the signing", d)
			}
			if cert.NotAfter.Before(now.Add(time.Hour)) || cert.NotAfter.After(now.Add(time.Hour+time.Second)) || !cert.NotAfter.Equal(c.NotAfter()) {
				t.Errorf("until %v, recorded %v", cert.NotAfter, c.NotAfter())
			}
			if cert.SerialNumber.Text(16) != c.Serial() {
				t.Errorf("serial %s, recorded %s", cert.SerialNumber.Text(16), c.Serial())
			}
			roots := x509.NewCertPool()
			if !roots.AppendCertsFromPEM(ca.Crt) {
				t.Fatal("the CA is not PEM")
			}
			if _, err := cert.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
				t.Errorf("the CA does not verify it: %v", err)
			}
			cl, u, cx := f.Clusters[0], f.Users[0], f.Contexts[0]
			served, err := base64.StdEncoding.DecodeString(cl.Cluster.CA)
			if err != nil {
				t.Fatal(err)
			}
			if f.APIVersion != "v1" || f.Kind != "Config" || cl.Name != "prod: the #1 cluster" || cl.Cluster.Server != "https://10.0.0.1:6443" ||
				string(served) != string(ca.Crt) || u.Name != name || cx.Context.Cluster != cl.Name || cx.Context.User != name ||
				cx.Name != cl.Name || f.Current != cx.Name {
				t.Errorf("the document: %s %s, cluster %q %q, user %q, context %q %+v, current %q", f.APIVersion, f.Kind,
					cl.Name, cl.Cluster.Server, u.Name, cx.Name, cx.Context, f.Current)
			}
		})
	}
}

// A lifetime past the maximum is refused and never shortened.
func TestSignKubernetesRefusesALongerLifetime(t *testing.T) {
	ca := storedKubernetesCA(kubernetesCA(t))
	for name, life := range map[string]time.Duration{"nothing": 0, "negative": -time.Second, "above the maximum": time.Hour} {
		if _, err := signer.SignKubernetes(ca, "bronzeward:x", time.Now(), life, time.Hour); !errors.Is(err, signer.ErrLifetime) {
			t.Errorf("%s: %v, want ErrLifetime", name, err)
		}
	}
}

// rsaKubernetesCA is an RSA CA, as older clusters hold.
func rsaKubernetesCA(t *testing.T) *cryptox509.PEMEncodedCertificateAndKey {
	t.Helper()
	ca, err := cryptox509.NewSelfSignedCertificateAuthority(cryptox509.RSA(true),
		cryptox509.NotBefore(time.Now()), cryptox509.NotAfter(time.Now().Add(time.Hour*48)))
	if err != nil {
		t.Fatal(err)
	}
	return &cryptox509.PEMEncodedCertificateAndKey{Crt: ca.CrtPEM, Key: ca.KeyPEM}
}

// A key that does not belong to the CA certificate, of its algorithm or another, signs nothing.
func TestSignKubernetesRefusesAMismatchedKey(t *testing.T) {
	ecdsa, rsa := kubernetesCA(t), rsaKubernetesCA(t)
	for name, ca := range map[string]*cryptox509.PEMEncodedCertificateAndKey{
		"ECDSA, another ECDSA key": {Crt: ecdsa.Crt, Key: kubernetesCA(t).Key},
		"ECDSA, an RSA key":        {Crt: ecdsa.Crt, Key: rsa.Key},
		"RSA, another RSA key":     {Crt: rsa.Crt, Key: rsaKubernetesCA(t).Key},
		"RSA, an ECDSA key":        {Crt: rsa.Crt, Key: ecdsa.Key},
		"no key":                   {Crt: ecdsa.Crt, Key: []byte("not a key")},
	} {
		c, err := signer.SignKubernetes(storedKubernetesCA(ca), "bronzeward:x", time.Now(), time.Minute, time.Hour)
		if !errors.Is(err, signer.ErrSign) || c.Serial() != "" {
			t.Errorf("%s: %v, want ErrSign and no certificate", name, err)
		}
	}
}

// A stored certificate that is no CA signs nothing.
func TestKubernetesAuthority(t *testing.T) {
	good := kubernetesCA(t)
	end, err := signer.KubernetesAuthorityNotAfter(storedKubernetesCA(good))
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(good.Crt)
	parsedCA, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if !end.Equal(parsedCA.NotAfter) {
		t.Errorf("until %v, the CA until %v", end, parsedCA.NotAfter)
	}
	leaf, err := cryptox509.NewKeyPair(mustAuthority(t, good), cryptox509.NotBefore(time.Now()), cryptox509.NotAfter(time.Now().Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	for name, ca := range map[string]*cryptox509.PEMEncodedCertificateAndKey{
		"the certificate":       {Crt: []byte("not a certificate"), Key: good.Key},
		"a leaf and its key":    {Crt: leaf.CrtPEM, Key: leaf.KeyPEM},
		"no certificate or key": {},
	} {
		k := storedKubernetesCA(ca)
		if _, err := signer.KubernetesAuthorityNotAfter(k); !errors.Is(err, signer.ErrSign) {
			t.Errorf("%s: %v, want ErrSign", name, err)
		}
		if _, err := signer.SignKubernetes(k, "bronzeward:x", time.Now(), time.Minute, time.Hour); !errors.Is(err, signer.ErrSign) {
			t.Errorf("signing with %s: %v, want ErrSign", name, err)
		}
	}
}

func mustAuthority(t *testing.T, ca *cryptox509.PEMEncodedCertificateAndKey) *cryptox509.CertificateAuthority {
	t.Helper()
	a, err := cryptox509.NewCertificateAuthorityFromCertificateAndKey(ca)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestKubeCertDoesNotRender(t *testing.T) {
	c, err := signer.SignKubernetes(storedKubernetesCA(kubernetesCA(t)), "bronzeward:x", time.Now(), time.Minute, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	f, _, _ := kubeDocument(t, c, "c", "https://10.0.0.1:6443")
	key := f.Users[0].User.Key
	raw, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		t.Fatal(err)
	}
	needle := strings.Split(string(raw), "\n")[1]
	for _, v := range []any{c, &c, struct{ C signer.KubeCert }{c}, []signer.KubeCert{c}} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
			if out := fmt.Sprintf(verb, v); strings.Contains(out, key) || strings.Contains(out, needle) {
				t.Errorf("%s of %T prints the key", verb, v)
			}
		}
	}
	if _, err := json.Marshal(c); err == nil {
		t.Error("json.Marshal(KubeCert) succeeded")
	}
}
