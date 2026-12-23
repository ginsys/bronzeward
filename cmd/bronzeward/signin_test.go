package main

// The server and `bronzeward orphans` with pod sign-in (compilation.md §1.1), against a real
// OpenBao's Kubernetes auth method and, for serve, a proxy that answers as a sealed server does.

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/baotest"
	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/dbtest"
	"github.com/ginsys/bronzeward/internal/migrate"
)

// The identities the server signs in at start, and the one only `orphans` does.
var serverIdentities = []string{"ingestion", "compiler", "metadata", "executor", "signer", "presence"}

var identityPolicies = map[string]string{
	"ingestion": "bw-ingestion", "compiler": "bw-compiler", "metadata": "bw-metadata", "executor": "bw-executor",
	"signer": "bw-signer", "presence": "bw-presence", "orphanReport": "bw-orphan-report",
}

// podAuthBlock writes a role per identity and a pod token, and returns the kubernetesAuth block of
// a provider configuration.
func podAuthBlock(t *testing.T, a *baotest.PodAuth) (block, podToken string) {
	t.Helper()
	podToken = a.Token(baotest.Bronzeward)
	file := filepath.Join(t.TempDir(), "pod-token")
	writeFile(t, file, podToken, 0o644)
	block = "  kubernetesAuth:\n    mount: " + a.Mount + "\n    tokenFile: " + file + "\n    roles:\n"
	for identity, policy := range identityPolicies {
		block += "      " + identity + ": " + a.Role(identity, "1h", policy) + "\n"
	}
	return block, podToken
}

func podServeConfig(t *testing.T, dsn, address, block string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "bronzeward.yaml")
	writeFile(t, p, "listen: 127.0.0.1:0\ndatabase:\n  dsn: "+dsn+"\nauth:\n  oidc:\n    issuer: https://idp.test\n    audience: bronzeward\n"+
		"execution: {maxTransportDeadline: 5m}\nprovider:\n  address: "+address+"\n  namespace: \"\"\n"+
		"  keys: {baseline: bw-baseline, staging: bw-staging, digest: bw-digest, artifact: bw-artifact}\n"+block+
		"ingestion: {instance: a, heartbeat: 5s, lease: 15s, absoluteExpiry: 10m, sweep: 15s}\n", 0o600)
	return p
}

// captureLog sends the standard logger to the returned writer until the test ends.
func captureLog(t *testing.T) *addrWriter {
	t.Helper()
	w, was := newAddrWriter(), log.Writer()
	log.SetOutput(w)
	t.Cleanup(func() { log.SetOutput(was) })
	return w
}

// signInLine reports whether the log holds identity's line ending with outcome.
func signInLine(text, identity, outcome string) bool {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "openbao sign-in: identity="+identity+" ") && strings.HasSuffix(line, outcome) {
			return true
		}
	}
	return false
}

// With OpenBao sealed at start the server keeps running and signs in once it is unsealed.
func TestServePodSignInWaitsForTheUnseal(t *testing.T) {
	db, dsn := dbtest.New(t)
	ms, err := migrate.Embedded()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrate.Apply(t.Context(), db, ms); err != nil {
		t.Fatal(err)
	}
	if _, _, err := migrate.Install(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	b := baotest.New(t)
	a := b.PodAuth()
	proxy := b.Proxy(t)
	proxy.Seal(true)
	block, podToken := podAuthBlock(t, a)
	logged := captureLog(t)
	out, stop, ended := startServe(t, podServeConfig(t, dsn, proxy.Addr, block))
	defer func() {
		stop()
		<-ended
	}()

	all := func(outcome string) {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			missing := ""
			for _, identity := range serverIdentities {
				if !signInLine(logged.String(), identity, outcome) {
					missing = identity
				}
			}
			if missing == "" {
				return
			}
			select {
			case err := <-ended:
				t.Fatalf("serve ended: %v", err)
			default:
			}
			if time.Now().After(deadline) {
				t.Fatalf("no %q line for %s in %q", outcome, missing, logged.String())
			}
		}
	}
	addr := <-out.addr
	all("status=503 class=unavailable")
	resp, err := http.Get("http://" + addr + "/livez")
	if err != nil {
		t.Fatalf("serve while sealed: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		t.Fatalf("/livez while sealed: status %d", resp.StatusCode)
	}
	if strings.Contains(logged.String(), "class=signed-in") {
		t.Fatalf("signed in while sealed: %q", logged.String())
	}

	proxy.Seal(false)
	all("status=200 class=signed-in")
	if n := proxy.Count("/v1/auth/" + a.Mount + "/login"); n != len(serverIdentities) {
		t.Errorf("%d sign-ins, want one for each of %d identities and none for the orphan report", n, len(serverIdentities))
	}
	if text := logged.String(); strings.Contains(text, "identity=orphanReport") || strings.Contains(text, podToken) || strings.Contains(out.String(), podToken) {
		t.Errorf("the log names the orphan report, or holds the pod token: %q", text)
	}
}

// A pod token file that cannot be read at start ends the start.
func TestServeRefusesAnUnreadablePodToken(t *testing.T) {
	_, dsn, _, _, _ := sweepFixtureDSN(t)
	block := "  kubernetesAuth:\n    tokenFile: " + filepath.Join(t.TempDir(), "none") + "\n" +
		"    roles: {ingestion: a, compiler: b, metadata: c, executor: d}\n"
	_, _, ended := startServe(t, podServeConfig(t, dsn, "http://127.0.0.1:1", block))
	select {
	case err := <-ended:
		if err == nil || !strings.Contains(err.Error(), "provider.kubernetesAuth") || !strings.Contains(err.Error(), "pod token file") {
			t.Fatalf("serve: %v; want a refusal naming provider.kubernetesAuth and the pod token file", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("serve started without a pod token")
	}
}

// An optional identity without a role is absent, and the orphan report is never the server's.
func TestProviderClientsPodSignInIdentities(t *testing.T) {
	file := filepath.Join(t.TempDir(), "pod-token")
	writeFile(t, file, "synthetic.pod.token", 0o644)
	roles := config.KubernetesRoles{Ingestion: "a", Compiler: "b", Metadata: "c", Executor: "d"}
	p := &config.Provider{Address: "http://127.0.0.1:1", Keys: config.ProviderKeys{Baseline: "bw-baseline", Staging: "bw-staging", Digest: "bw-digest", Artifact: "bw-artifact"},
		KubernetesAuth: &config.KubernetesAuth{Mount: "kubernetes", TokenFile: file, Roles: roles}}
	for i, want := range []int{4, 6} {
		if i == 1 {
			p.KubernetesAuth.Roles.Signer, p.KubernetesAuth.Roles.Presence, p.KubernetesAuth.Roles.OrphanReport = "e", "f", "g"
		}
		_, _, exe, sg, pr, signIns, err := providerClients(p)
		if err != nil {
			t.Fatal(err)
		}
		if exe == nil || (sg != nil) != (i == 1) || (pr != nil) != (i == 1) || len(signIns) != want {
			t.Errorf("executor %v, signer %v, presence %v, %d sign-ins; want %d", exe, sg, pr, len(signIns), want)
		}
	}
}

// podOrphans is newOrphanEnv with the configuration signing in instead of reading token files.
func podOrphans(t *testing.T, change func(block string) string) *orphanEnv {
	t.Helper()
	e := newOrphanEnv(t)
	block, _ := podAuthBlock(t, e.b.PodAuth())
	b, err := os.ReadFile(e.config)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, line := range strings.SplitAfter(string(b), "\n") {
		if strings.HasPrefix(line, "ingestion: ") {
			kept = append(kept, change(block))
		}
		if !strings.Contains(line, "TokenFile: ") {
			kept = append(kept, line)
		}
	}
	writeFile(t, e.config, strings.Join(kept, ""), 0o600)
	return e
}

// `orphans` signs the orphan report in when it runs.
func TestOrphansPodSignIn(t *testing.T) {
	e := podOrphans(t, func(block string) string { return block })
	g := e.gen(t, e.a, e.claim(t, "transient", "abandoned", "-1 hour", "-1 hour"))
	printed, other, err := e.run()
	if err != nil {
		t.Fatalf("orphans: %v: %s", err, other)
	}
	if !strings.Contains(printed, g) {
		t.Errorf("the generation %s is not reported: %q", g, printed)
	}
	if !signInLine(other, "orphanReport", "status=200 class=signed-in") || strings.Count(other, "openbao sign-in:") != 1 {
		t.Errorf("want one sign-in, the orphan report's: %q", other)
	}
}

func TestOrphansPodSignInFailures(t *testing.T) {
	role := regexp.MustCompile(`(?m)^      orphanReport: .*\n`)
	for name, c := range map[string]struct {
		// with replaces the orphanReport role line; want is the error, line the sign-in log's end.
		with, want, line string
	}{
		"refused": {"      orphanReport: no-such-role\n", "the provider refused the request", "status=400 class=denied"},
		"no role": {"", "no provider.kubernetesAuth.roles.orphanReport", ""},
	} {
		t.Run(name, func(t *testing.T) {
			e := podOrphans(t, func(block string) string { return role.ReplaceAllString(block, c.with) })
			printed, other, err := e.run()
			if err == nil || !strings.Contains(err.Error(), c.want) || printed != "" {
				t.Fatalf("orphans: %v, printed %q; want an error naming %q", err, printed, c.want)
			}
			if c.line != "" && !signInLine(other, "orphanReport", c.line) {
				t.Errorf("no %q sign-in line: %q", c.line, other)
			}
		})
	}
}
