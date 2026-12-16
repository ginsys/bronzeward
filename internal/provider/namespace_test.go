package provider

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
)

// namespaceHeader is the header OpenBao reads the namespace from (OpenBao 2.3 and later).
const namespaceHeader = "X-Vault-Namespace"

// seen is the namespace header values one stand-in server received, one entry per request.
type seen struct {
	mu   sync.Mutex
	vals [][]string
}

func (s *seen) add(v []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.vals = append(s.vals, v)
}

func (s *seen) all() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.vals)
}

// headerServer answers every request with status and body and records its namespace header values.
func headerServer(t *testing.T, status int, body string) (*httptest.Server, *seen) {
	t.Helper()
	s := &seen{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.add(slices.Clone(r.Header.Values(namespaceHeader)))
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, s
}

// callEach makes one request with each of the seven identity clients, built for ns, and fails the
// test for a client whose call reached the server with no request: a count of the whole would hide it.
func callEach(t *testing.T, s *seen, addr, ns string) {
	t.Helper()
	ctx := t.Context()
	sent := 0
	step := func(client string) {
		t.Helper()
		if n := len(s.all()); n <= sent {
			t.Errorf("the %s client's call sent no request", client)
		} else {
			sent = n
		}
	}
	tok := tokenOf(testToken)
	cl := id.New(id.Cluster)
	cp, err := NewGenerationPath(cl, id.New(id.Ingestion), NewValueID())
	if err != nil {
		t.Fatal(err)
	}
	ca, err := NewCAPath(cl)
	if err != nil {
		t.Fatal(err)
	}

	ing, err := NewIngestion(addr, ns, tok, testKeys)
	if err != nil {
		t.Fatal(err)
	}
	ing.EncryptBaseline(ctx, []byte("x"))
	step("ingestion")

	cmp, err := NewCompiler(addr, ns, tok, testArtifactKey)
	if err != nil {
		t.Fatal(err)
	}
	cmp.ReadGeneration(ctx, cp, 1)
	step("compiler")

	exe, err := NewExecutor(addr, ns, tok, testArtifactKey)
	if err != nil {
		t.Fatal(err)
	}
	exe.DecryptArtifact(ctx, artifactCiphertext, 3) // artifactCiphertext is key version 3's
	step("executor")

	md, err := NewMetadata(addr, ns, tok)
	if err != nil {
		t.Fatal(err)
	}
	md.KV(ctx, ca)
	step("metadata")

	pr, err := NewPresence(addr, ns, tok)
	if err != nil {
		t.Fatal(err)
	}
	pr.CAKeyMetadata(ctx, cl)
	step("presence")

	rp, err := NewReport(addr, ns, tok)
	if err != nil {
		t.Fatal(err)
	}
	rp.Clusters(ctx)
	step("report")

	sg, err := NewSigner(addr, ns, tok)
	if err != nil {
		t.Fatal(err)
	}
	sg.ReadCAKey(ctx, cl)
	step("signer")
}

// Every request of every identity carries the namespace the client was built for; with none, no
// header at all, which is OpenBao's root (ginsys/bronzeward#1450 criteria 1 and 2).
func TestEveryClientSendsTheNamespace(t *testing.T) {
	for _, ns := range []string{"bronzeward", "ops/bao"} {
		t.Run(ns, func(t *testing.T) {
			srv, s := headerServer(t, http.StatusNotFound, `{"errors":[]}`)
			callEach(t, s, srv.URL, ns)
			for i, v := range s.all() {
				if !slices.Equal(v, []string{ns}) {
					t.Errorf("request %d carried %s %q, want exactly [%q]", i, namespaceHeader, v, ns)
				}
			}
		})
	}
}

func TestEmptyNamespaceSendsNoHeader(t *testing.T) {
	srv, s := headerServer(t, http.StatusNotFound, `{"errors":[]}`)
	callEach(t, s, srv.URL, "")
	for i, v := range s.all() {
		if len(v) != 0 {
			t.Errorf("request %d carried %s %q, want no header at all", i, namespaceHeader, v)
		}
	}
}

// A namespace the server would read as another path, or that could not travel in a header, is
// refused: the server canonicalises edge slashes, "//", "." and ".." and reads them as a different
// namespace (probed on the pinned OpenBao 2.6.1: "bronzeward/sub/.." read bronzeward's own data).
func TestCheckNamespace(t *testing.T) {
	for _, ok := range []string{"", "bronzeward", "a", "ops-1.v2_x", "Upper", "a/b", "a/b/c"} {
		if err := CheckNamespace(ok); err != nil {
			t.Errorf("CheckNamespace(%q) = %v, want accepted", ok, err)
		}
	}
	for _, bad := range []string{
		"/", "/a", "a/", "a//b", ".", "..", "a/./b", "a/../b", "a/..", "../a",
		"a b", " a", "a ", "a\tb", "a\nb", "a\rb", "a\x00b", "a\x7fb", "a\u00a0b",
		"a%2Fb", "a%", "a#b", "a?b", `a\b`, "a\u2028b",
	} {
		if err := CheckNamespace(bad); err == nil {
			t.Errorf("CheckNamespace(%q) accepted it", bad)
		}
	}
}

// The constructors refuse the same values, so a hand-built configuration cannot send one.
func TestNewClientsRefuseABadNamespace(t *testing.T) {
	tok := tokenOf(testToken)
	for _, bad := range []string{"/a", "a/", "..", "a b", "a\nb", "a%b"} {
		if _, err := NewIngestion("http://127.0.0.1:1", bad, tok, testKeys); err == nil {
			t.Errorf("NewIngestion accepted namespace %q", bad)
		}
		if _, err := NewMetadata("http://127.0.0.1:1", bad, tok); err == nil {
			t.Errorf("NewMetadata accepted namespace %q", bad)
		}
		if _, err := NewReport("http://127.0.0.1:1", bad, tok); err == nil {
			t.Errorf("NewReport accepted namespace %q", bad)
		}
	}
}

// A GET 404 whose errors list holds a message is a missing namespace or mount, or a route no engine
// serves, and never "no secret here": otherwise a deployment whose namespace does not exist would
// read as an empty orphan report. The two shapes that mean a path holds no live secret stay absent:
// KV's own `{"errors":[]}` and a deleted or destroyed version's metadata body. The bodies below are
// the shapes OpenBao 2.6.1 answered when probed (request fields trimmed): a missing namespace
// `{"errors":["namespace not found"]}`, a missing mount `{"errors":["no handler for route ...
// route entry not found."]}`, and for a deleted or destroyed version `data.metadata` with no errors key.
func TestGETNotFoundBodies(t *testing.T) {
	deleted := `{"data":{"data":null,"metadata":{"created_time":"2026-01-01T00:00:00Z","custom_metadata":null,` +
		`"deletion_time":"2026-01-02T00:00:00Z","destroyed":false,"version":1}}}`
	destroyed := `{"data":{"data":null,"metadata":{"created_time":"2026-01-01T00:00:00Z","custom_metadata":null,` +
		`"deletion_time":"","destroyed":true,"version":1}}}`
	for _, c := range []struct {
		name, body string
		want       error
	}{
		{"a missing namespace", `{"errors":["namespace not found"]}`, ErrStatus},
		{"a missing mount", `{"errors":["no handler for route \"secret/data/x\". route entry not found."]}`, ErrStatus},
		{"two messages", `{"errors":["a","b"]}`, ErrStatus},
		{"an empty errors list", `{"errors":[]}`, ErrAbsent},
		{"a null message", `{"errors":[null]}`, ErrAbsent},
		{"an empty message", `{"errors":[""]}`, ErrAbsent},
		{"a message beside a number", `{"errors":["namespace not found",42]}`, ErrStatus},
		{"only a number", `{"errors":[42]}`, ErrAbsent},
		{"a deleted version", deleted, ErrAbsent},
		{"a destroyed version", destroyed, ErrAbsent},
		{"no body", ``, ErrAbsent},
		{"an empty object", `{}`, ErrAbsent},
		{"not JSON", `<html>`, ErrAbsent},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv, _ := headerServer(t, http.StatusNotFound, c.body)
			cl, err := newClient(srv.URL, "", tokenOf(testToken))
			if err != nil {
				t.Fatal(err)
			}
			_, err = cl.do(t.Context(), http.MethodGet, "/v1/secret/data/x", nil, false)
			if c.want == ErrAbsent && !errors.Is(err, ErrAbsent) {
				t.Fatalf("%v, want ErrAbsent", err)
			}
			if c.want == ErrStatus && (!errors.Is(err, ErrStatus) || errors.Is(err, ErrAbsent)) {
				t.Fatalf("%v, want ErrStatus and not ErrAbsent", err)
			}
			if err != nil && strings.Contains(err.Error(), "not found") {
				t.Fatalf("the error relays the server's text: %v", err)
			}
		})
	}
}
