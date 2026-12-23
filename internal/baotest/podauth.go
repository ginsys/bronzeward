package baotest

// Pod sign-in against the real server with no Kubernetes: a Kubernetes auth mount whose TokenReview
// endpoint is this test process, checking pod tokens the test signs itself (compilation.md §1.1).

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// The one ServiceAccount the roles are bound to, and the audience its projected token is for.
const (
	ServiceAccount = "bronzeward"
	Audience       = "bronzeward-openbao"
)

// PodAuth is a Kubernetes auth method on the server.
type PodAuth struct {
	b     *Bao
	key   *ecdsa.PrivateKey
	Mount string
}

// Pod is what a signed pod token says.
type Pod struct{ ServiceAccount, Namespace, Audience string }

// Bronzeward is the pod every role is bound to.
var Bronzeward = Pod{ServiceAccount: ServiceAccount, Namespace: ServiceAccount, Audience: Audience}

// PodAuth mounts a Kubernetes auth method in this view's namespace, under a test-unique path,
// disabled when the test ends. The server calls the stand-in TokenReview on
// BW_TEST_BAO_CALLBACK_HOST, the name it reaches this host by (default 127.0.0.1; a server in a
// container needs host.docker.internal).
func (b *Bao) PodAuth() *PodAuth {
	b.t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		b.t.Fatal(err)
	}
	var r [6]byte
	rand.Read(r[:])
	p := &PodAuth{b: b, key: key, Mount: "bwtest-" + hex.EncodeToString(r[:])}
	host := p.tokenReview()
	b.must(http.MethodPost, "/v1/sys/auth/"+p.Mount, map[string]any{"type": "kubernetes"}, nil)
	b.t.Cleanup(func() {
		if status, _, err := b.Do(b.admin, http.MethodDelete, "/v1/sys/auth/"+p.Mount, nil); err != nil || status/100 != 2 {
			b.t.Errorf("disabling auth mount %s: status %d, %v", p.Mount, status, err)
		}
	})
	b.must(http.MethodPost, "/v1/auth/"+p.Mount+"/config", map[string]any{
		"kubernetes_host": "http://" + host, "disable_local_ca_jwt": true,
		// Required by the method and never used: the stand-in speaks plain http.
		"kubernetes_ca_cert": p.anyCA(),
	}, nil)
	return p
}

// anyCA is a self-signed certificate of the mount's key, as PEM.
func (p *PodAuth) anyCA() string {
	p.b.t.Helper()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "baotest"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &p.key.PublicKey, p.key)
	if err != nil {
		p.b.t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

// tokenReview starts the stand-in and returns the host:port the server reaches it at.
func (p *PodAuth) tokenReview() string {
	t := p.b.t
	t.Helper()
	callback := os.Getenv("BW_TEST_BAO_CALLBACK_HOST")
	if callback == "" {
		callback = "127.0.0.1"
	}
	listen := "127.0.0.1:0"
	if ip := net.ParseIP(callback); callback != "localhost" && (ip == nil || !ip.IsLoopback()) {
		listen = "0.0.0.0:0"
	}
	ln, err := net.Listen("tcp", listen)
	if err != nil {
		t.Fatal(err)
	}
	srv := &httptest.Server{Listener: ln, Config: &http.Server{Handler: http.HandlerFunc(p.review)}}
	srv.Start()
	t.Cleanup(srv.Close)
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return net.JoinHostPort(callback, port)
}

type podClaims struct {
	jwt.Claims
	Kubernetes struct {
		Namespace      string `json:"namespace"`
		ServiceAccount struct {
			Name string `json:"name"`
			UID  string `json:"uid"`
		} `json:"serviceaccount"`
	} `json:"kubernetes.io"`
}

// Token signs a projected ServiceAccount token for pod, valid ten minutes.
func (p *PodAuth) Token(pod Pod) string {
	p.b.t.Helper()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: p.key}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		p.b.t.Fatal(err)
	}
	now := time.Now()
	// A map, because OpenBao wants aud as an array, as the kubelet writes it, and jwt.Audience
	// writes a single audience as a string.
	tok, err := jwt.Signed(signer).Claims(map[string]any{
		"iss": "https://kubernetes.default.svc.cluster.local", "sub": "system:serviceaccount:" + pod.Namespace + ":" + pod.ServiceAccount,
		"aud": []string{pod.Audience}, "iat": now.Unix(), "nbf": now.Add(-time.Minute).Unix(), "exp": now.Add(10 * time.Minute).Unix(),
		"kubernetes.io": map[string]any{"namespace": pod.Namespace,
			"serviceaccount": map[string]any{"name": pod.ServiceAccount, "uid": "uid-" + pod.ServiceAccount}},
	}).Serialize()
	if err != nil {
		p.b.t.Fatal(err)
	}
	return tok
}

// review is the TokenReview API, for tokens this mount's key signed.
func (p *PodAuth) review(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Spec struct {
			Token     string   `json:"token"`
			Audiences []string `json:"audiences"`
		} `json:"spec"`
	}
	if r.Method != http.MethodPost || r.URL.Path != "/apis/authentication.k8s.io/v1/tokenreviews" || json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in) != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	status := map[string]any{"authenticated": false, "error": "not a token of this test"}
	var c podClaims
	tok, err := jwt.ParseSigned(in.Spec.Token, []jose.SignatureAlgorithm{jose.ES256})
	if err == nil && tok.Claims(&p.key.PublicKey, &c) == nil && c.Validate(jwt.Expected{Time: time.Now()}) == nil {
		status = map[string]any{"authenticated": true, "audiences": in.Spec.Audiences, "user": map[string]any{
			"username": c.Subject, "uid": c.Kubernetes.ServiceAccount.UID,
			"groups": []string{"system:serviceaccounts", "system:serviceaccounts:" + c.Kubernetes.Namespace},
		}}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]any{"apiVersion": "authentication.k8s.io/v1", "kind": "TokenReview", "status": status})
}

// Role writes a role bound to Bronzeward's ServiceAccount, namespace and audience, granting the
// named policies (each written by New or Policy) and no default policy, its tokens living ttl. It
// returns the role's name.
func (p *PodAuth) Role(name, ttl string, policies ...string) string {
	p.b.t.Helper()
	full := make([]string, len(policies))
	for i, n := range policies {
		full[i] = p.b.prefix + n
	}
	p.b.must(http.MethodPost, "/v1/auth/"+p.Mount+"/role/"+name, map[string]any{
		"bound_service_account_names": []string{ServiceAccount}, "bound_service_account_namespaces": []string{ServiceAccount},
		"audience": Audience, "token_policies": full, "token_no_default_policy": true, "token_ttl": ttl, "token_max_ttl": ttl,
	}, nil)
	return name
}

// Proxy stands in front of the server: it counts the requests sent on, and while sealed answers 503
// as a sealed OpenBao does, without sending them. The shared server cannot be sealed: every test
// beside this one uses it.
type Proxy struct {
	Addr string

	mu     sync.Mutex
	sealed bool
	down   bool
	lose   string
	paths  []string
}

// Down makes the proxy drop every request unanswered, without sending it, or stops it doing so.
func (p *Proxy) Down(down bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = down
}

// Lose makes the proxy send a request for path on and then drop its answer, so the server has done
// what the caller never hears of. "" stops it.
func (p *Proxy) Lose(path string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lose = path
}

// Proxy starts a proxy to the server, closed when the test ends.
func (b *Bao) Proxy(t testing.TB) *Proxy {
	t.Helper()
	target, err := url.Parse(b.Addr)
	if err != nil {
		t.Fatal(err)
	}
	p := &Proxy{}
	forward := &httputil.ReverseProxy{
		// The default logger writes a transport error, which may quote what a peer sent.
		Transport: oneShot,
		ErrorLog:  log.New(io.Discard, "", 0),
		Rewrite:   func(r *httputil.ProxyRequest) { r.SetURL(target) },
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		sealed, down, lose := p.sealed, p.down, p.lose
		if !sealed && !down {
			p.paths = append(p.paths, r.URL.Path)
		}
		p.mu.Unlock()
		switch {
		case down:
			panic(http.ErrAbortHandler)
		case sealed:
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, `{"errors":["Vault is sealed"]}`)
		case r.URL.Path == lose:
			forward.ServeHTTP(httptest.NewRecorder(), r)
			panic(http.ErrAbortHandler)
		default:
			forward.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	p.Addr = srv.URL
	return p
}

// Seal makes the proxy answer as a sealed server, or stops it doing so.
func (p *Proxy) Seal(sealed bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sealed = sealed
}

// Count is the number of requests sent on whose path starts with prefix.
func (p *Proxy) Count(prefix string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, path := range p.paths {
		if strings.HasPrefix(path, prefix) {
			n++
		}
	}
	return n
}
