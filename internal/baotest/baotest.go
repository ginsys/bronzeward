// Package baotest gives a test child tokens of a real OpenBao, made under the fixture's committed
// policy files (fixtures/openbao/policies), as dbtest gives it a database. The server is named by
// BW_TEST_BAO_ADDR and administered with BW_TEST_BAO_TOKEN (mise run dev-bao's root token
// locally, CI's go-db service); without the address a test skips, unless BW_REQUIRE_BAO=1, when
// it fails: CI's go-db job sets both, so a provider that never came up cannot pass as skipped
// tests. The policies are written under test-unique names and deleted, and the tokens revoked,
// when the test ends.
package baotest

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Keys are the Transit keys the fixture creates, bw-artifact as bin/up always has and the three
// ingestion keys.
var Keys = []string{"bw-artifact", "bw-baseline", "bw-staging", "bw-digest"}

// Policies are the fixture's policy files, by the name bin/up writes each under.
var Policies = []string{"bw-ingestion", "bw-compiler", "bw-executor", "bw-metadata", "bw-metadata-only", "bw-orphan-report", "bw-signer", "bw-presence", "bw-token-self"}

// Bao is one test's view of the server: the root namespace from New, or one namespace from Namespace.
type Bao struct {
	t     testing.TB
	Addr  string
	admin string
	// prefix names this test's policies: bwtest-<random>-.
	prefix string
	// ns is the namespace every request of this view is sent in, "" for the root.
	ns string
}

// New ensures KV v2 at secret/, Transit at transit/ and the four keys, and writes the fixture's
// policy files under this test's names.
func New(t testing.TB) *Bao {
	t.Helper()
	addr, admin := os.Getenv("BW_TEST_BAO_ADDR"), os.Getenv("BW_TEST_BAO_TOKEN")
	skip, fail := decide(addr, os.Getenv("BW_REQUIRE_BAO"))
	if fail {
		t.Fatal("BW_REQUIRE_BAO=1 but BW_TEST_BAO_ADDR is unset")
	}
	if skip {
		t.Skip("BW_TEST_BAO_ADDR unset")
	}
	if admin == "" {
		t.Fatal("BW_TEST_BAO_ADDR is set but BW_TEST_BAO_TOKEN is not")
	}
	var r [6]byte
	rand.Read(r[:])
	b := &Bao{t: t, Addr: strings.TrimSuffix(addr, "/"), admin: admin, prefix: "bwtest-" + hex.EncodeToString(r[:]) + "-"}
	b.provision()
	return b
}

// provision mounts KV v2 and Transit, creates the keys and writes the fixture's policies in this
// view's namespace.
func (b *Bao) provision() {
	b.t.Helper()
	b.ensureMount("secret", "kv", map[string]string{"version": "2"})
	b.ensureMount("transit", "transit", nil)
	for _, k := range Keys {
		b.ensureKey(k)
	}
	dir := policyDir(b.t)
	for _, name := range Policies {
		hcl, err := os.ReadFile(filepath.Join(dir, name+".hcl"))
		if err != nil {
			b.t.Fatal(err)
		}
		b.Policy(name, string(hcl))
	}
}

// Namespace makes a namespace of its own below this view's, provisions it as New does the root, and
// returns the view of the server inside it: Do, Policy, Token and the rest then act in that
// namespace, under the same administrator token. The namespace is deleted, with what it holds, when
// the test ends.
func (b *Bao) Namespace() *Bao {
	b.t.Helper()
	var r [6]byte
	rand.Read(r[:])
	name := "bwtest-" + hex.EncodeToString(r[:])
	b.must(http.MethodPut, "/v1/sys/namespaces/"+name, map[string]any{}, nil)
	b.t.Cleanup(func() {
		if status, _, err := b.Do(b.admin, http.MethodDelete, "/v1/sys/namespaces/"+name, nil); err != nil || status/100 != 2 {
			b.t.Errorf("deleting namespace %s: status %d, %v", name, status, err)
		}
	})
	child := &Bao{t: b.t, Addr: b.Addr, admin: b.admin, prefix: b.prefix, ns: name}
	if b.ns != "" {
		child.ns = b.ns + "/" + name
	}
	child.provision()
	return child
}

// Ns is the namespace this view acts in, "" for the root, as the provider clients are given it.
func (b *Bao) Ns() string { return b.ns }

// Admin is the administrator's token.
func (b *Bao) Admin() string { return b.admin }

// Policy writes hcl under this test's name for name, deleted when the test ends.
func (b *Bao) Policy(name, hcl string) {
	b.t.Helper()
	full := b.prefix + name
	b.must(http.MethodPut, "/v1/sys/policies/acl/"+full, map[string]string{"policy": hcl}, nil)
	b.t.Cleanup(func() {
		if status, _, err := b.Do(b.admin, http.MethodDelete, "/v1/sys/policies/acl/"+full, nil); err != nil || status/100 != 2 {
			b.t.Errorf("deleting policy %s: status %d, %v", full, status, err)
		}
	})
}

// Name is the name name is written under on the server for this test.
func (b *Bao) Name(name string) string { return b.prefix + name }

// Token is a child token of the administrator holding exactly the named policies (each written
// by New or Policy), without the default policy, with a five-minute TTL, revoked when the test
// ends.
func (b *Bao) Token(policies ...string) string {
	b.t.Helper()
	tok, _ := b.TokenWith(map[string]any{"ttl": "5m"}, policies...)
	return tok
}

// TokenWith is Token with the lifetime parameters of auth/token/create given (ttl, period,
// explicit_max_ttl, renewable), and returns the accessor too. A token that has already expired is
// not revoked again.
func (b *Bao) TokenWith(params map[string]any, policies ...string) (token, accessor string) {
	b.t.Helper()
	full := make([]string, len(policies))
	for i, p := range policies {
		full[i] = b.prefix + p
	}
	in := map[string]any{"policies": full, "no_default_policy": true}
	for k, v := range params {
		in[k] = v
	}
	var out struct {
		Auth struct {
			ClientToken string `json:"client_token"`
			Accessor    string `json:"accessor"`
		} `json:"auth"`
	}
	b.must(http.MethodPost, "/v1/auth/token/create", in, &out)
	if out.Auth.ClientToken == "" || out.Auth.Accessor == "" {
		b.t.Fatal("token create returned no token or no accessor")
	}
	tok := out.Auth.ClientToken
	b.t.Cleanup(func() {
		// Revoking a token that is gone answers 204 too, so any other answer is a failure.
		if status, _, err := b.Do(b.admin, http.MethodPost, "/v1/auth/token/revoke", map[string]string{"token": tok}); err != nil || status/100 != 2 {
			b.t.Errorf("revoking a test token: status %d, %v", status, err)
		}
	})
	return tok, out.Auth.Accessor
}

// Revoke revokes token now.
func (b *Bao) Revoke(token string) {
	b.t.Helper()
	b.must(http.MethodPost, "/v1/auth/token/revoke", map[string]string{"token": token}, nil)
}

// oneShot keeps no connection: on a kept one net/http writes what a server sends beyond its answer,
// a token it echoes included, to the process log.
var oneShot = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DisableKeepAlives = true
	return t
}()

var client = &http.Client{
	Transport:     oneShot,
	Timeout:       30 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Do sends one request as token, in this view's namespace, and returns the status and body. in is
// encoded as JSON unless nil.
func (b *Bao) Do(token, method, path string, in any) (int, []byte, error) {
	var body io.Reader
	if in != nil {
		enc, err := json.Marshal(in)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(enc)
	}
	req, err := http.NewRequest(method, b.Addr+path, body)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Vault-Token", token)
	if b.ns != "" {
		req.Header.Set("X-Vault-Namespace", b.ns)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return resp.StatusCode, out, err
}

// must sends as the administrator and fails the test unless the answer is 2xx.
func (b *Bao) must(method, path string, in, out any) {
	b.t.Helper()
	status, body, err := b.Do(b.admin, method, path, in)
	if err != nil {
		b.t.Fatalf("%s %s: %v", method, path, err)
	}
	if status/100 != 2 {
		b.t.Fatalf("%s %s: status %d: %s", method, path, status, body)
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			b.t.Fatalf("%s %s: %v", method, path, err)
		}
	}
}

// ensureMount mounts typ at path unless a mount is there, which must then be of that type and
// options. A concurrent test may mount it first: the create's failure is followed by a read.
func (b *Bao) ensureMount(path, typ string, options map[string]string) {
	b.t.Helper()
	check := func() (bool, error) {
		status, body, err := b.Do(b.admin, http.MethodGet, "/v1/sys/mounts/"+path, nil)
		if err != nil {
			return false, err
		}
		if status != http.StatusOK {
			return false, nil
		}
		var m struct {
			Data struct {
				Type    string            `json:"type"`
				Options map[string]string `json:"options"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &m); err != nil {
			return false, err
		}
		if m.Data.Type != typ {
			return false, fmt.Errorf("%s/ is a %s mount, want %s", path, m.Data.Type, typ)
		}
		for k, v := range options {
			if m.Data.Options[k] != v {
				return false, fmt.Errorf("%s/ has option %s=%q, want %q", path, k, m.Data.Options[k], v)
			}
		}
		return true, nil
	}
	if ok, err := check(); err != nil {
		b.t.Fatal(err)
	} else if !ok {
		status, body, err := b.Do(b.admin, http.MethodPost, "/v1/sys/mounts/"+path, map[string]any{"type": typ, "options": options})
		if err != nil {
			b.t.Fatal(err)
		}
		if ok, cerr := check(); cerr != nil || !ok {
			b.t.Fatalf("mounting %s/: status %d: %s (then %v)", path, status, body, cerr)
		}
	}
	if typ == "kv" {
		b.awaitKV(path)
	}
}

// awaitKV waits until the KV mount at path answers a request: OpenBao still prepares a new version 2
// mount for a moment after it is listed, and refuses every request on it until then.
func (b *Bao) awaitKV(path string) {
	b.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		status, body, err := b.Do(b.admin, http.MethodGet, "/v1/"+path+"/metadata/bwtest-ready", nil)
		switch {
		case err != nil:
			b.t.Fatal(err)
		case status == http.StatusOK || status == http.StatusNotFound:
			return
		case !bytes.Contains(body, []byte("Upgrading from non-versioned to versioned data")) || time.Now().After(deadline):
			b.t.Fatalf("%s/ does not answer: status %d: %s", path, status, body)
		}
	}
}

// ensureKey creates a Transit key of the default type, aes256-gcm96, unless it exists: read first,
// created on 404.
func (b *Bao) ensureKey(name string) {
	b.t.Helper()
	status, body, err := b.Do(b.admin, http.MethodGet, "/v1/transit/keys/"+name, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	switch status {
	case http.StatusOK:
		return
	case http.StatusNotFound:
		b.must(http.MethodPost, "/v1/transit/keys/"+name, map[string]any{}, nil)
	default:
		b.t.Fatalf("reading transit key %s: status %d: %s", name, status, body)
	}
}

// policyDir is fixtures/openbao/policies of the module the test runs in, found from the working
// directory up to go.mod.
func policyDir(t testing.TB) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return filepath.Join(dir, "fixtures", "openbao", "policies")
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the working directory")
		}
		dir = parent
	}
}

func decide(addr, require string) (skip, fail bool) {
	switch {
	case addr != "":
		return false, false
	case require == "1":
		return false, true
	default:
		return true, false
	}
}
