package provider

// Pod sign-in against a real OpenBao's Kubernetes auth method (compilation.md §1.1, "Required
// verification"), its TokenReview answered by internal/baotest.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/baotest"
	"github.com/ginsys/bronzeward/internal/id"
)

// signInAs is identity's sign-in at addr under role, its pod token saying pod.
func signInAs(t *testing.T, b *baotest.Bao, a *baotest.PodAuth, addr, identity, role string, pod baotest.Pod) (*SignIn, *signLog) {
	t.Helper()
	l := &signLog{}
	s, err := NewSignIn(SignInConfig{Address: addr, Namespace: b.Ns(), Mount: a.Mount, Role: role, TokenFile: podFile(t, a.Token(pod)), Identity: identity, Logf: l.logf})
	if err != nil {
		t.Fatal(err)
	}
	return s, l
}

func held(s *SignIn) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tok.value()
}

func TestLivePodSignInEveryIdentity(t *testing.T) {
	b := live(t)
	a := b.PodAuth()
	ctx := t.Context()
	cred := func(identity, policy string) *SignIn {
		s, _ := signInAs(t, b, a, b.Addr, identity, a.Role(identity, "1h", policy), baotest.Bronzeward)
		return s
	}
	allowed := func(identity string, err error) {
		t.Helper()
		if err != nil {
			t.Errorf("%s: an allowed call: %v", identity, err)
		}
	}
	cluster := id.New(id.Cluster)
	gp, err := NewGenerationPath(cluster, id.New(id.Ingestion), NewValueID())
	if err != nil {
		t.Fatal(err)
	}

	ing, err := NewIngestion(b.Addr, "", cred("ingestion", "bw-ingestion"), fixtureKeys)
	if err != nil {
		t.Fatal(err)
	}
	_, err = ing.EncryptBaseline(ctx, []byte("synthetic"))
	allowed("ingestion", err)

	comp, err := NewCompiler(b.Addr, "", cred("compiler", "bw-compiler"), "bw-artifact")
	if err != nil {
		t.Fatal(err)
	}
	ct, err := comp.EncryptArtifact(ctx, []byte("synthetic"))
	allowed("compiler", err)

	exe, err := NewExecutor(b.Addr, "", cred("executor", "bw-executor"), "bw-artifact")
	if err != nil {
		t.Fatal(err)
	}
	version, err := ct.KeyVersion()
	if err != nil {
		t.Fatal(err)
	}
	_, err = exe.DecryptArtifact(ctx, ct, version)
	allowed("executor", err)

	meta, err := NewMetadata(b.Addr, "", cred("metadata", "bw-metadata"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := meta.KV(ctx, gp)
	allowed("metadata", err)
	if got.Status != http.StatusNotFound {
		t.Errorf("metadata: %v, want the 404 of a path that holds nothing", got)
	}

	signer, err := NewSigner(b.Addr, "", cred("signer", "bw-signer"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := signer.ReadCAKey(ctx, cluster); !errors.Is(err, ErrAbsent) {
		t.Errorf("signer: %v, want ErrAbsent", err)
	}

	pres, err := NewPresence(b.Addr, "", cred("presence", "bw-presence"))
	if err != nil {
		t.Fatal(err)
	}
	got, err = pres.CAKeyMetadata(ctx, cluster)
	allowed("presence", err)
	if got.Status != http.StatusNotFound {
		t.Errorf("presence: %v, want the 404 of a path that holds nothing", got)
	}

	rep, err := NewReport(b.Addr, "", cred("orphanReport", "bw-orphan-report"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = rep.Clusters(ctx)
	allowed("orphanReport", err)
}

// A token past its TTL, and a revoked one, are replaced: the call succeeds after one repeat.
func TestLivePodSignInReplacesADeadToken(t *testing.T) {
	b := live(t)
	a := b.PodAuth()
	role := a.Role("compiler", "2s", "bw-compiler")
	for _, c := range []struct {
		name string
		kill func(tok string)
	}{
		{"expired", func(string) { time.Sleep(3 * time.Second) }},
		{"revoked", func(tok string) {
			if status, _, err := b.Do(b.Admin(), http.MethodPost, "/v1/auth/token/revoke", map[string]string{"token": tok}); err != nil || status/100 != 2 {
				// The error may quote what the server answered, so it is not printed.
				t.Fatalf("revoking: status %d, a transport error: %v", status, err != nil)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := b.Proxy(t)
			s, _ := signInAs(t, b, a, p.Addr, "compiler", role, baotest.Bronzeward)
			comp, err := NewCompiler(p.Addr, "", s, "bw-artifact")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := comp.EncryptArtifact(t.Context(), []byte("synthetic")); err != nil {
				t.Fatal(err)
			}
			first := held(s)
			c.kill(first)
			if _, err := comp.EncryptArtifact(t.Context(), []byte("synthetic")); err != nil {
				t.Fatalf("the call after the token died: %v", err)
			}
			if held(s) == first {
				t.Fatal("the token was not replaced")
			}
			if logins, calls := p.Count("/v1/auth/"), p.Count("/v1/transit/"); logins != 2 || calls != 3 {
				t.Fatalf("%d sign-ins and %d calls, want 2 and 3", logins, calls)
			}
		})
	}
}

// A request the policy refuses is sent twice with one sign-in between, and is denied.
func TestLivePodSignInPolicyRefusal(t *testing.T) {
	b := live(t)
	a := b.PodAuth()
	p := b.Proxy(t)
	// The orphan report's role may not encrypt.
	s, _ := signInAs(t, b, a, p.Addr, "orphanReport", a.Role("report", "1h", "bw-orphan-report"), baotest.Bronzeward)
	await(t, s)
	comp, err := NewCompiler(p.Addr, "", s, "bw-artifact")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := comp.EncryptArtifact(t.Context(), []byte("synthetic")); !errors.Is(err, ErrDenied) {
		t.Fatalf("%v, want ErrDenied", err)
	}
	if logins, calls := p.Count("/v1/auth/"), p.Count("/v1/transit/"); logins != 2 || calls != 2 {
		t.Fatalf("%d sign-ins and %d calls, want 2 and 2", logins, calls)
	}
}

func TestLivePodSignInRefused(t *testing.T) {
	b := live(t)
	a := b.PodAuth()
	role := a.Role("compiler", "1h", "bw-compiler")
	with := func(change func(*baotest.Pod)) baotest.Pod {
		pod := baotest.Bronzeward
		change(&pod)
		return pod
	}
	for _, c := range []struct {
		name, role string
		pod        baotest.Pod
		status     string
	}{
		{"audience", role, with(func(p *baotest.Pod) { p.Audience = "other" }), "status=403"},
		{"service account", role, with(func(p *baotest.Pod) { p.ServiceAccount = "other" }), "status=403"},
		{"namespace", role, with(func(p *baotest.Pod) { p.Namespace = "other" }), "status=403"},
		{"unknown role", "bw-none", baotest.Bronzeward, "status=400"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, log := signInAs(t, b, a, b.Addr, "compiler", c.role, c.pod)
			comp, err := NewCompiler(b.Addr, "", s, "bw-artifact")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := comp.EncryptArtifact(t.Context(), []byte("synthetic")); !errors.Is(err, ErrDenied) {
				t.Fatalf("%v, want ErrDenied", err)
			}
			want := "openbao sign-in: identity=compiler role=" + c.role + " mount=" + a.Mount + " " + c.status + " class=denied"
			if got := log.all(); len(got) != 1 || got[0] != want {
				t.Fatalf("%d log lines, want one line %q", len(got), want)
			}
		})
	}
}

// Calls refused together on one revoked token cause one sign-in.
func TestLivePodSignInConcurrentRefusals(t *testing.T) {
	b := live(t)
	a := b.PodAuth()
	p := b.Proxy(t)
	s, _ := signInAs(t, b, a, p.Addr, "compiler", a.Role("compiler", "1h", "bw-compiler"), baotest.Bronzeward)
	await(t, s)
	comp, err := NewCompiler(p.Addr, "", s, "bw-artifact")
	if err != nil {
		t.Fatal(err)
	}
	if status, _, err := b.Do(b.Admin(), http.MethodPost, "/v1/auth/token/revoke", map[string]string{"token": held(s)}); err != nil || status/100 != 2 {
		t.Fatalf("revoking: status %d, a transport error: %v", status, err != nil)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if _, err := comp.EncryptArtifact(context.Background(), []byte("synthetic")); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if logins := p.Count("/v1/auth/"); logins != 2 {
		t.Fatalf("%d sign-ins, want the first and one more", logins)
	}
}

// The auth method is mounted in provider.namespace, and the sign-in carries that namespace.
func TestLivePodSignInInANamespace(t *testing.T) {
	root := live(t)
	b := root.Namespace()
	a := b.PodAuth()
	s, _ := signInAs(t, b, a, b.Addr, "compiler", a.Role("compiler", "1h", "bw-compiler"), baotest.Bronzeward)
	comp, err := NewCompiler(b.Addr, b.Ns(), s, "bw-artifact")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := comp.EncryptArtifact(t.Context(), []byte("synthetic")); err != nil {
		t.Fatal(err)
	}
}

// The pod token as the kubelet publishes it, behind symlinks with mode 0644, signs in, and neither
// it nor the OpenBao token reaches a log line or an error, however the sign-in and the call end. The
// scan is shown to find a planted one.
func TestLivePodSignInThroughSymlinksKeepsTokensOut(t *testing.T) {
	b := live(t)
	a := b.PodAuth()
	p := b.Proxy(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "..data_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	pod := a.Token(baotest.Bronzeward)
	file := filepath.Join(dir, "..data_1", "token")
	if err := os.WriteFile(file, []byte(pod), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0o644); err != nil {
		t.Fatal(err)
	}
	for link, to := range map[string]string{"..data": "..data_1", "token": "..data/token"} {
		if err := os.Symlink(to, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	log := &signLog{}
	s, err := NewSignIn(SignInConfig{Address: p.Addr, Mount: a.Mount, Role: a.Role("report", "1h", "bw-orphan-report"),
		TokenFile: filepath.Join(dir, "token"), Identity: "orphanReport", Logf: log.logf})
	if err != nil {
		t.Fatal(err)
	}
	rep := reportWith(t, p.Addr, s)
	comp, err := NewCompiler(p.Addr, "", s, "bw-artifact")
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	note := func(err error) {
		if err != nil {
			seen = append(seen, err.Error(), fmt.Sprintf("%+v %#v", err, err))
		}
	}
	if _, err := rep.Clusters(t.Context()); err != nil {
		t.Fatal(err)
	}
	token := held(s)
	_, err = comp.EncryptArtifact(t.Context(), []byte("synthetic"))
	if !errors.Is(err, ErrDenied) {
		t.Fatalf("%v, want ErrDenied", err)
	}
	note(err)
	second := held(s)
	p.Seal(true)
	_, err = rep.Clusters(t.Context())
	if err == nil {
		t.Fatal("a call to a sealed provider answered")
	}
	note(err)
	seen = append(seen, log.all()...)
	s.mu.Lock()
	seen = append(seen, fmt.Sprintf("%v %+v %#v", s, s, s))
	s.mu.Unlock()
	secrets := []string{pod, token, second}
	leaks := func(texts []string) bool {
		all := strings.Join(texts, "\n")
		for _, secret := range secrets {
			if strings.Contains(all, secret) {
				return true
			}
		}
		return false
	}
	if len(seen) < 5 || token == "" || second == "" {
		t.Fatalf("only %d texts to scan, or no token was held", len(seen))
	}
	if leaks(seen) {
		t.Fatalf("a token is in one of %d log lines, errors and printed structs", len(seen))
	}
	for _, secret := range secrets {
		if !leaks(append(seen, "planted "+secret)) {
			t.Fatal("the scan does not find a planted token")
		}
	}
}
