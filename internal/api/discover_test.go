package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/siderolabs/crypto/x509"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/talos/signer"
	"github.com/ginsys/bronzeward/internal/talos/talostest"
)

// discoveryEnv is an env with no signer identity (a discovery reads no provider) and author, a
// warden who supplies the documents.
type discoveryEnv struct {
	*env
	author string
	base   [3]int // the acts, first-key rows and idempotency records the environment starts with
}

func newDiscoveryEnv(t *testing.T, o options, maxCert time.Duration) *discoveryEnv {
	t.Helper()
	e := newEnvWith(t, deps{ing: &fakeIngester{latest: 1}, maxCert: maxCert}, o)
	d := &discoveryEnv{env: e, author: e.human("h-importer")}
	d.base[0], d.base[1], d.base[2] = d.rows(t)
	return d
}

// discoveryNode is a Talos stand-in of the cluster "c-disc" trusting ca, listing members. It holds a
// control plane configuration with ca's key, so every kind of first key can be read through it.
func discoveryNode(t *testing.T, ca *x509.PEMEncodedCertificateAndKey, members ...talostest.Member) (*talostest.Node, talostest.PKI) {
	t.Helper()
	return discoveryNodeNamed(t, ca, nil, members...)
}

// discoveryNodeNamed is discoveryNode whose certificate also names dnsNames.
func discoveryNodeNamed(t *testing.T, ca *x509.PEMEncodedCertificateAndKey, dnsNames []string, members ...talostest.Member) (*talostest.Node, talostest.PKI) {
	t.Helper()
	return discoveryNodeFor(t, talostest.NewPKIFromCA(t, ca, dnsNames...), ca, members...)
}

// discoveryNodeFor is discoveryNode serving with pki, whatever names its certificate holds.
func discoveryNodeFor(t *testing.T, pki talostest.PKI, ca *x509.PEMEncodedCertificateAndKey, members ...talostest.Member) (*talostest.Node, talostest.PKI) {
	t.Helper()
	n := talostest.Serve(t, pki)
	n.SetMachineConfig(t, []byte(controlPlaneConfig(ca)))
	n.SetNodeID(t, "n1")
	n.SetClusterID(t, "c-disc")
	n.SetMembers(t, members...)
	return n, pki
}

// hungMember is the address of the member that hangs. Port 50000, where a discovery dials each member,
// lies inside the ephemeral port range, and a live outbound connection from 127.0.0.1:50000 would make
// listening there fail; a connection to a loopback address is made from 127.0.0.1, so no outbound
// connection can take this address's port 50000, and nothing else in the repository binds it. The
// member never answers, so no TLS handshake completes and the certificate, which names 127.0.0.1 to
// 127.0.0.3, is not checked. macOS carries only 127.0.0.1 on lo0, so a developer there adds this alias
// first (no workflow runs this package on macOS).
const hungMember = "127.0.0.4"

// memberPort listens on hungMember:50000, the port a discovery dials each member at, accepts every
// connection and answers none of them, as a member that hangs does. The count is the connections made.
func memberPort(t *testing.T) *atomic.Int32 {
	t.Helper()
	l, err := net.Listen("tcp", hungMember+":50000")
	if err != nil {
		t.Fatalf("a discovery dials its members at port 50000, and this test needs %s:50000 (macOS carries only 127.0.0.1 on lo0: sudo ifconfig lo0 alias %[1]s up): %[2]v", hungMember, err)
	}
	var accepted atomic.Int32
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			t.Cleanup(func() { c.Close() })
		}
	}()
	return &accepted
}

func discoveryCall(tok, kind, document, endpoint string) call {
	b, err := json.Marshal(map[string]string{"kind": kind, "document": document, "endpoint": endpoint})
	if err != nil {
		panic(err)
	}
	return call{method: "POST", path: prefix + "/discoveries", token: tok, body: string(b)}
}

// rows counts what a discovery must not write: acts, first-key rows and idempotency records. The
// environment starts with an act of its own, so a test compares with noWrites and not with zero.
func (d *discoveryEnv) rows(t *testing.T) (acts, firstKeys, records int) {
	t.Helper()
	return count(t, d.db, "SELECT count(*) FROM act"), count(t, d.db, "SELECT count(*) FROM first_key_act"),
		count(t, d.db, "SELECT count(*) FROM idempotency_record")
}

// noWrites fails the test when a call changed any of the three counts since the environment began.
func (d *discoveryEnv) noWrites(t *testing.T, after string) {
	t.Helper()
	acts, keys, records := d.rows(t)
	if got := [3]int{acts, keys, records}; got != d.base {
		t.Fatalf("%d acts, %d first-key rows and %d idempotency records after %s; the environment started with %v", acts, keys, records, after, d.base)
	}
}

// The two members of the stand-ins below are dialled at 127.0.0.2:50000 and 127.0.0.3:50000, which
// refuse at once: they are listed unanswered, and the deadline is not the cause.
var refusingMembers = []talostest.Member{
	{NodeID: "n1", Hostname: "cp-1", Addresses: []string{"127.0.0.2"}, ControlPlanePort: 6443},
	{NodeID: "n2", Hostname: "w-1", Addresses: []string{"127.0.0.3"}},
}

// PA §9.2 (API revision 29): a member that lists two addresses, both answering as it, whose own the
// walk cannot tell from a shared one, is answered `addressUncertain` with its suggestion in `address` and
// every listed address, in the order listed, with whether it answered. A member that is not uncertain
// answers `addressUncertain` false and `addresses` as an empty array, never null. Both stand-ins of n1 listen
// where a discovery dials a member (the address and port 50000), so the test is not parallel, as the
// discovery tests above that list those addresses as refusing members are not. n2 lists an address that
// refuses at once, so it is listed unanswered.
func TestDiscoveryAnswersAnUncertainAddress(t *testing.T) {
	d := newDiscoveryEnv(t, options{}, 0)
	ca := newTalosCA(t)
	pki := talostest.NewPKIFromCA(t, ca)
	members := []talostest.Member{
		{NodeID: "n1", Hostname: "cp-1", Addresses: []string{"127.0.0.3", "127.0.0.2"}, ControlPlanePort: 6443},
		{NodeID: "n2", Hostname: "w-1", Addresses: []string{"127.0.0.5"}},
	}
	first, _ := discoveryNodeFor(t, pki, ca, members...)
	for _, a := range []string{"127.0.0.2", "127.0.0.3"} {
		n := talostest.ServeOn(t, pki, a+":50000")
		n.SetNodeID(t, "n1")
		n.SetClusterID(t, "c-disc")
		n.SetMembers(t, members...)
		n.SetPlatform(t, "metal")
	}
	rec := d.do(d.api, discoveryCall(d.author, "talosconfig", string(pki.Talosconfig(first.Endpoint, "", "")), first.Endpoint))
	b := decode[discoveryBody](t, rec, http.StatusOK)
	if len(b.Members) != 2 {
		t.Fatalf("answer %+v", b)
	}
	m := b.Members[0]
	want := []discoveryAddress{{Address: "127.0.0.3", Answered: true}, {Address: "127.0.0.2", Answered: true}}
	if !m.AddressUncertain || m.Address != "127.0.0.3" || !m.Answered || !slices.Equal(m.Addresses, want) {
		t.Errorf("the member with two answering addresses: %+v, want an uncertain address at 127.0.0.3 with %+v", m, want)
	}
	if w := b.Members[1]; w.AddressUncertain || w.Answered || len(w.Addresses) != 0 {
		t.Errorf("the member that did not answer: %+v", w)
	}
	if !strings.Contains(rec.Body.String(), `"addresses":[]`) || strings.Contains(rec.Body.String(), `"addresses":null`) {
		t.Errorf("a member that is not uncertain answers addresses as an empty array: %s", rec.Body)
	}
}

// PA §9.2: each kind of first key finds the cluster's identity, version, contract and members, with an
// answer that holds no byte of the document or the key. The call needs no signer, no Idempotency-Key and
// no cluster, and it records nothing: no act, no first-key row, no idempotency record, and a log line
// that names the principal and the count and no endpoint or member address.
func TestDiscoveryKinds(t *testing.T) {
	for _, kind := range []string{"machine-config", "secrets-bundle", "talosconfig"} {
		t.Run(kind, func(t *testing.T) {
			d := newDiscoveryEnv(t, options{}, 0)
			ca := newTalosCA(t)
			n, pki := discoveryNode(t, ca, refusingMembers...)
			doc := map[string]string{"machine-config": controlPlaneConfig(ca), "secrets-bundle": secretsBundle(ca),
				"talosconfig": string(pki.Talosconfig("a:1", "", ""))}[kind]
			rec := d.do(d.api, discoveryCall(d.author, kind, doc, n.Endpoint))
			b := decode[discoveryBody](t, rec, http.StatusOK)
			if b.ClusterID != "c-disc" || b.Version != "v1.14.5" || b.Contract != "v1.14" || b.Endpoint != n.Endpoint || !b.Complete ||
				b.KubernetesEndpoint != "https://127.0.0.2:6443" || len(b.Members) != 2 {
				t.Fatalf("answer %+v", b)
			}
			if m := b.Members[0]; m.NodeID != "n1" || m.Hostname != "cp-1" || m.Address != "127.0.0.2" || m.Role != "controlplane" || m.Answered || m.SMBIOSUUID != "" || m.Platform != "" {
				t.Errorf("the control plane member: %+v", m)
			}
			if m := b.Members[1]; m.NodeID != "n2" || m.Role != "worker" || m.Answered {
				t.Errorf("the worker member: %+v", m)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("Cache-Control %q", rec.Header().Get("Cache-Control"))
			}
			for _, secret := range []string{b64(ca.Key), string(ca.Key), strings.TrimSpace(strings.Split(string(ca.Key), "\n")[1])} {
				if strings.Contains(rec.Body.String(), secret) || d.logged(secret) {
					t.Fatalf("the answer or the log holds key material: %s", rec.Body)
				}
			}
			if !d.logged("200 discovery by ") || !d.logged("2 members, complete true") {
				t.Errorf("no log line for the call: %v", d.logs)
			}
			for _, value := range []string{n.Endpoint, "127.0.0.2", "127.0.0.3", "c-disc"} {
				if d.logged(value) {
					t.Errorf("the log holds %q", value)
				}
			}
			d.noWrites(t, "a discovery")
		})
	}
}

// §9.2, §10.3: author, human only; a refusal of the request comes before any dial. A body outside the
// route's members (a Talos context among them), a missing or malformed endpoint, an unknown kind, an
// empty document and a query are 400.
func TestDiscoveryInputRefusals(t *testing.T) {
	d := newDiscoveryEnv(t, options{}, 0)
	ca := newTalosCA(t)
	n, _ := discoveryNode(t, ca, refusingMembers...)
	doc := controlPlaneConfig(ca)
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	raw := func(body string) call {
		return call{method: "POST", path: prefix + "/discoveries", token: d.author, body: body}
	}
	withQuery := discoveryCall(d.author, "machine-config", doc, n.Endpoint)
	withQuery.path += "?talosContext=x"
	for name, c := range map[string]struct {
		call   call
		status int
		code   string
	}{
		"viewer":             {discoveryCall(d.human("h-viewer"), "machine-config", doc, n.Endpoint), 403, "forbidden"},
		"automation":         {discoveryCall(d.robot, "machine-config", doc, n.Endpoint), 403, "forbidden"},
		"no endpoint":        {discoveryCall(d.author, "machine-config", doc, ""), 400, "invalid-request"},
		"a URL endpoint":     {discoveryCall(d.author, "machine-config", doc, "https://node.example.test"), 400, "invalid-request"},
		"a name, port 0":     {discoveryCall(d.author, "machine-config", doc, "node.example.test:0"), 400, "invalid-request"},
		"a name with a path": {discoveryCall(d.author, "machine-config", doc, "node.example.test/x"), 400, "invalid-request"},
		"unknown kind":       {discoveryCall(d.author, "kubeconfig", doc, n.Endpoint), 400, "invalid-request"},
		"empty document":     {discoveryCall(d.author, "machine-config", "", n.Endpoint), 400, "invalid-request"},
		"no document":        {raw(`{"kind":"machine-config","endpoint":"` + n.Endpoint + `"}`), 400, "invalid-request"},
		"document not text":  {raw(`{"kind":"machine-config","document":1,"endpoint":"` + n.Endpoint + `"}`), 400, "invalid-request"},
		"a Talos context":    {raw(`{"kind":"machine-config","document":` + q(doc) + `,"endpoint":"` + n.Endpoint + `","talosContext":"x"}`), 400, "invalid-request"},
		"a query":            {withQuery, 400, "invalid-request"},
	} {
		rec := d.do(d.api, c.call)
		wantProblem(t, rec, c.status, c.code)
		if strings.Contains(rec.Body.String(), b64(ca.Key)) {
			t.Errorf("%s: the problem quotes the document", name)
		}
	}
	if seen := n.Seen(); len(seen) != 0 {
		t.Fatalf("%d requests reached the node after refusals", len(seen))
	}
	// The web client words the endpoint's refusal by how its detail starts (web/src/onboard.ts, endpointRefused).
	rec := d.do(d.api, discoveryCall(d.author, "machine-config", doc, "https://node.example.test"))
	if !strings.Contains(rec.Body.String(), `"detail":"endpoint must be `) {
		t.Errorf("the endpoint's refusal does not start as the web client expects: %s", rec.Body)
	}
	d.noWrites(t, "refusals")
}

// §9.2: the one POST that only reads takes no Idempotency-Key and no expected epoch. A call that sends
// both is not refused for them, and a second call with the same key is read again, not replayed: it
// reaches the node as the first did.
func TestDiscoveryTakesNoKeyOrEpoch(t *testing.T) {
	d := newDiscoveryEnv(t, options{}, 0)
	ca := newTalosCA(t)
	n, _ := discoveryNode(t, ca, refusingMembers...)
	c := discoveryCall(d.author, "machine-config", controlPlaneConfig(ca), n.Endpoint)
	c.key, c.expected = "k-disc-0123456789abcd", id.New(id.Epoch)
	decode[discoveryBody](t, d.do(d.api, c), http.StatusOK)
	first := len(n.Seen())
	decode[discoveryBody](t, d.do(d.api, c), http.StatusOK)
	if second := len(n.Seen()); first == 0 || second <= first {
		t.Fatalf("the node saw %d requests after the first call and %d after the second: the second was replayed", first, second)
	}
	d.noWrites(t, "two calls with a key and an epoch")
}

// §3.4: the first key's own rules are 422 here too, each with its rule and no byte of the document.
func TestDiscoveryRuleRefusals(t *testing.T) {
	d := newDiscoveryEnv(t, options{}, 0)
	ca := newTalosCA(t)
	n, pki := discoveryNode(t, ca, refusingMembers...)
	workerNode := talostest.Serve(t, pki)
	workerNode.SetMachineConfig(t, []byte(workerConfig(ca)))
	const marker = "zq-marker-9c2e"
	for name, c := range map[string]struct {
		kind, doc, endpoint, rule string
	}{
		"garbage machine configuration":      {"machine-config", marker, n.Endpoint, "first-key-unusable"},
		"garbage secrets bundle":             {"secrets-bundle", marker, n.Endpoint, "first-key-unusable"},
		"garbage talosconfig":                {"talosconfig", marker, n.Endpoint, "first-key-unusable"},
		"worker configuration":               {"machine-config", workerConfig(ca), n.Endpoint, "first-key-no-ca-key"},
		"bundle with no key":                 {"secrets-bundle", "certs:\n  os:\n    crt: " + b64(ca.Crt) + "\n", n.Endpoint, "first-key-no-ca-key"},
		"bundle with a key that cannot sign": {"secrets-bundle", "certs:\n  os:\n    crt: " + b64(ca.Crt) + "\n    key: " + b64([]byte(marker)) + "\n", n.Endpoint, "first-key-unusable"},
		"talosconfig at a worker":            {"talosconfig", string(pki.Talosconfig("a:1", "", "")), workerNode.Endpoint, "first-key-endpoint-no-control-plane"},
	} {
		rec := d.do(d.api, discoveryCall(d.author, c.kind, c.doc, c.endpoint))
		doc := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed")
		if doc["rule"] != c.rule {
			t.Errorf("%s: rule %v; want %s", name, doc["rule"], c.rule)
		}
		if strings.Contains(rec.Body.String(), marker) || strings.Contains(rec.Body.String(), b64(ca.Key)) {
			t.Errorf("%s: the problem quotes the document: %s", name, rec.Body)
		}
	}
	d.noWrites(t, "refusals")
}

// stubResolver is the options' resolver for a test: it answers from table (name to address) and
// records the endpoints it was asked to resolve. An endpoint not in the table does not resolve.
func stubResolver(table map[string]string) (func(context.Context, string) (string, string, error), func() []string) {
	var mu sync.Mutex
	var asked []string
	return func(_ context.Context, s string) (string, string, error) {
			mu.Lock()
			asked = append(asked, s)
			mu.Unlock()
			if addr, ok := table[s]; ok {
				host, _, _ := net.SplitHostPort(s)
				return addr, host, nil
			}
			return "", "", errors.New("does not resolve")
		}, func() []string {
			mu.Lock()
			defer mu.Unlock()
			return append([]string(nil), asked...)
		}
}

// §3.3, §9.2: a DNS name endpoint is resolved once, the address it gave is the one dialled (the
// extraction, the certificate and the walk), the answer names that address, and nothing is recorded.
func TestDiscoveryTakesAName(t *testing.T) {
	ca := newTalosCA(t)
	n, _ := discoveryNodeNamed(t, ca, []string{"cluster.example.test"}, refusingMembers...)
	resolve, asked := stubResolver(map[string]string{"cluster.example.test:" + portOfEndpoint(t, n.Endpoint): n.Endpoint})
	d := newDiscoveryEnv(t, options{resolve: resolve}, 0)
	name := "cluster.example.test:" + portOfEndpoint(t, n.Endpoint)
	rec := d.do(d.api, discoveryCall(d.author, "machine-config", controlPlaneConfig(ca), name))
	b := decode[discoveryBody](t, rec, http.StatusOK)
	if b.ClusterID != "c-disc" || b.Endpoint != n.Endpoint || len(b.Members) != 2 {
		t.Fatalf("answer %+v", b)
	}
	if got := asked(); len(got) != 1 || got[0] != name {
		t.Errorf("the resolver was asked for %v, want the name once", got)
	}
	if len(n.Seen()) == 0 {
		t.Error("control: no request reached the node at the resolved address")
	}
	if d.logged("cluster.example.test") {
		t.Error("the log holds the name")
	}
	d.noWrites(t, "a discovery by name")
}

// §3.3, §9.2: a name endpoint is checked against its name, with the dial on the resolved address. A
// certificate that lists the name and no address is accepted for the name; the same certificate is
// refused for the typed address; a certificate that lists the address and not the name is refused for the
// name; one that lists neither is refused. A refusal is the one undifferentiated 503 and records nothing.
func TestDiscoveryNameIsCheckedAgainstTheCertificate(t *testing.T) {
	const host = "cluster.example.test"
	loop := []net.IP{net.ParseIP("127.0.0.1")}
	tests := []struct {
		name  string
		dns   []string
		ips   []net.IP
		typed bool // the request names the address, not the name
		reads bool
	}{
		{name: "the name, the certificate lists the name only", dns: []string{host}, reads: true},
		{name: "a typed address, the certificate lists the name only", dns: []string{host}, typed: true},
		{name: "the name, the certificate lists the address only", ips: loop},
		{name: "the name, the certificate lists neither", dns: []string{"other.example.test"}, ips: []net.IP{net.ParseIP("127.0.0.9")}},
		{name: "a typed address, the certificate lists the address only", ips: loop, typed: true, reads: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ca := newTalosCA(t)
			n, _ := discoveryNodeFor(t, talostest.NewPKIFromCAFor(t, ca, tc.dns, tc.ips), ca, refusingMembers...)
			name := host + ":" + portOfEndpoint(t, n.Endpoint)
			resolve, _ := stubResolver(map[string]string{name: n.Endpoint})
			d := newDiscoveryEnv(t, options{resolve: resolve}, 0)
			endpoint := name
			if tc.typed {
				endpoint = n.Endpoint
				resolve, _ = stubResolver(map[string]string{n.Endpoint: n.Endpoint}) // an address resolves to itself
				d = newDiscoveryEnv(t, options{resolve: func(ctx context.Context, s string) (string, string, error) {
					addr, _, err := resolve(ctx, s)
					return addr, "", err
				}}, 0)
			}
			rec := d.do(d.api, discoveryCall(d.author, "machine-config", controlPlaneConfig(ca), endpoint))
			if tc.reads {
				if b := decode[discoveryBody](t, rec, http.StatusOK); b.ClusterID != "c-disc" {
					t.Fatalf("answer %+v", b)
				}
			} else {
				wantProblem(t, rec, http.StatusServiceUnavailable, "talos-access-unavailable")
			}
			d.noWrites(t, "a discovery")
		})
	}
}

// §9.2: a name that does not resolve is 503 talos-access-unavailable, quotes neither the name nor the
// document, reaches no node and records nothing.
func TestDiscoveryNameDoesNotResolve(t *testing.T) {
	ca := newTalosCA(t)
	n, _ := discoveryNode(t, ca, refusingMembers...)
	resolve, asked := stubResolver(nil)
	d := newDiscoveryEnv(t, options{resolve: resolve}, 0)
	rec := d.do(d.api, discoveryCall(d.author, "machine-config", controlPlaneConfig(ca), "gone.example.test"))
	wantProblem(t, rec, http.StatusServiceUnavailable, "talos-access-unavailable")
	if strings.Contains(rec.Body.String(), "gone.example.test") || strings.Contains(rec.Body.String(), b64(ca.Key)) {
		t.Errorf("the problem quotes the name or the document: %s", rec.Body)
	}
	if got := asked(); len(got) != 1 {
		t.Errorf("control: the resolver was asked %d times, want 1", len(got))
	}
	if len(n.Seen()) != 0 {
		t.Errorf("%d requests reached a node", len(n.Seen()))
	}
	d.noWrites(t, "an unresolved name")
}

func portOfEndpoint(t *testing.T, endpoint string) string {
	t.Helper()
	_, p, err := net.SplitHostPort(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// §9.2: an endpoint that does not answer, and an endpoint that refuses a certificate signed from the key,
// are the same 503 talos-access-unavailable with the same text: a refused key is not told apart from an
// unreachable endpoint.
func TestDiscoveryUnreachableAndRefusedKey(t *testing.T) {
	d := newDiscoveryEnv(t, options{}, 0)
	ca := newTalosCA(t)
	other := newTalosCA(t)
	n, _ := discoveryNode(t, other, refusingMembers...) // trusts another CA: it refuses ca's certificate
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := l.Addr().String()
	l.Close()
	var details []any
	for name, endpoint := range map[string]string{"unreachable": closed, "refused key": n.Endpoint} {
		rec := d.do(d.api, discoveryCall(d.author, "machine-config", controlPlaneConfig(ca), endpoint))
		doc := wantProblem(t, rec, http.StatusServiceUnavailable, "talos-access-unavailable")
		details = append(details, doc["detail"])
		if strings.Contains(rec.Body.String(), b64(ca.Key)) || strings.Contains(rec.Body.String(), endpoint) {
			t.Errorf("%s: the problem quotes the document or the endpoint: %s", name, rec.Body)
		}
	}
	if len(details) != 2 || details[0] != details[1] {
		t.Fatalf("the two refusals differ: %v", details)
	}
	d.noWrites(t, "refusals")
}

// §9.2: a cluster that lists more than 128 members is 422 validation-failed with rule too-many-members and
// the limit, before any member is dialled; one at the limit is read whole.
func TestDiscoveryTooManyMembers(t *testing.T) {
	// The members of the case at the limit hang, so that case lasts the deadline: keep it short.
	d := newDiscoveryEnv(t, options{discoverWithin: 2 * time.Second}, 0)
	dialled := memberPort(t)
	ca := newTalosCA(t)
	members := func(n int) []talostest.Member {
		var ms []talostest.Member
		for i := range n {
			ms = append(ms, talostest.Member{NodeID: "n" + string(rune('a'+i/26)) + string(rune('a'+i%26)), Hostname: "h", Addresses: []string{hungMember}})
		}
		return ms
	}
	over, _ := discoveryNode(t, ca, members(129)...)
	doc := wantProblem(t, d.do(d.api, discoveryCall(d.author, "machine-config", controlPlaneConfig(ca), over.Endpoint)),
		http.StatusUnprocessableEntity, "validation-failed")
	if doc["rule"] != "too-many-members" || doc["limit"] != float64(128) {
		t.Fatalf("problem %v; want rule too-many-members and limit 128", doc)
	}
	if got := dialled.Load(); got != 0 {
		t.Fatalf("%d members were dialled before the refusal", got)
	}
	at, _ := discoveryNode(t, ca, members(128)...)
	b := decode[discoveryBody](t, d.do(d.api, discoveryCall(d.author, "machine-config", controlPlaneConfig(ca), at.Endpoint)), http.StatusOK)
	if len(b.Members) != 128 {
		t.Fatalf("%d members at the limit", len(b.Members))
	}
}

// §9.2: at the deadline the members read so far are answered, the unread ones listed unanswered, and
// complete is false, so a client does not read an unread member as down. A call whose members all
// refused at once is complete.
func TestDiscoveryDeadlineKeepsTheMembersRead(t *testing.T) {
	// The node timeout bounds the extraction and nothing else: the walk lasts the 2 s deadline, twenty times the node timeout, and is still answered. The deadline is long enough for a slow runner to read the identity first.
	d := newDiscoveryEnv(t, options{nodeTimeout: 100 * time.Millisecond, discoverWithin: 2 * time.Second}, 0)
	memberPort(t) // hungMember:50000 accepts and never answers, so a read of that member waits for the deadline
	ca := newTalosCA(t)
	n, _ := discoveryNode(t, ca,
		talostest.Member{NodeID: "n1", Hostname: "cp-1", Addresses: []string{hungMember}, ControlPlanePort: 6443},
		talostest.Member{NodeID: "n2", Hostname: "w-1", Addresses: []string{"127.0.0.2"}})
	start := time.Now()
	b := decode[discoveryBody](t, d.do(d.api, discoveryCall(d.author, "machine-config", controlPlaneConfig(ca), n.Endpoint)), http.StatusOK)
	// The walk waits for the deadline (2 s) and not for the node timeout (100 ms), and ends at it.
	if took := time.Since(start); took < 1500*time.Millisecond || took > 10*time.Second {
		t.Fatalf("the call took %v: want the 2 s deadline to bound it, and the 100 ms node timeout not to", took)
	}
	if b.ClusterID != "c-disc" || b.Complete || len(b.Members) != 2 || b.Members[0].Answered || b.Members[1].Answered {
		t.Fatalf("answer %+v; want the identity, two members unanswered and complete false", b)
	}
	if !d.logged("complete false") {
		t.Errorf("the log line does not say the walk was cut: %v", d.logs)
	}
}

// §9.2: a deadline that passes after the identity is read and before the member list is, is the identity
// with no members and complete false, not a 503.
func TestDiscoveryDeadlineDuringTheMemberList(t *testing.T) {
	d := newDiscoveryEnv(t, options{discoverWithin: 2 * time.Second}, 0) // long enough for a slow runner to read the identity first
	ca := newTalosCA(t)
	n, _ := discoveryNode(t, ca, refusingMembers...)
	n.Stall(talostest.MemberType, true)
	b := decode[discoveryBody](t, d.do(d.api, discoveryCall(d.author, "machine-config", controlPlaneConfig(ca), n.Endpoint)), http.StatusOK)
	if b.ClusterID != "c-disc" || b.Complete || len(b.Members) != 0 {
		t.Fatalf("answer %+v; want the identity, no members and complete false", b)
	}
}

// §9.2: the deadline covers the whole call, the extraction included. A talosconfig is read at the endpoint
// before the walk; with that read stalled and a node timeout much longer than the deadline, the call
// still ends at the deadline (503), not after the node timeout.
func TestDiscoveryDeadlineCoversTheExtraction(t *testing.T) {
	d := newDiscoveryEnv(t, options{nodeTimeout: 20 * time.Second, discoverWithin: time.Second}, 0)
	ca := newTalosCA(t)
	n, pki := discoveryNode(t, ca, refusingMembers...)
	n.Stall(talostest.MachineConfigType, true)
	start := time.Now()
	wantProblem(t, d.do(d.api, discoveryCall(d.author, "talosconfig", string(pki.Talosconfig("a:1", "", "")), n.Endpoint)),
		http.StatusServiceUnavailable, "talos-access-unavailable")
	if took := time.Since(start); took < 500*time.Millisecond || took > 10*time.Second {
		t.Fatalf("the call took %v: want it to end at the 1 s deadline, not at the 20 s node timeout", took)
	}
}

// slowBody is a request body that waits before its first byte, as a client that uploads slowly does.
type slowBody struct {
	wait time.Duration
	r    io.Reader
	done bool
}

func (b *slowBody) Read(p []byte) (int, error) {
	if !b.done {
		b.done = true
		time.Sleep(b.wait)
	}
	return b.r.Read(p)
}

// §9.2: the deadline is the whole call's, from the start of the handler, so the read of the request body
// is part of it. A body that takes 3 s with a stalled cluster and a 3 s deadline ends the call at about
// 3 s, not at 6 s; the 4.5 s ceiling leaves 1.5 s for the setup before the handler (authentication and a
// database read, about 2 ms where it was measured).
func TestDiscoveryDeadlineCoversTheBody(t *testing.T) {
	d := newDiscoveryEnv(t, options{discoverWithin: 3 * time.Second}, 0)
	ca := newTalosCA(t)
	n, _ := discoveryNode(t, ca, refusingMembers...)
	n.StallVersion(true) // the walk waits for the deadline whatever the runner's speed
	c := discoveryCall(d.author, "machine-config", controlPlaneConfig(ca), n.Endpoint)
	r := httptest.NewRequest(c.method, c.path, &slowBody{wait: 3 * time.Second, r: strings.NewReader(c.body)})
	r.Header.Set("Authorization", "Bearer "+c.token)
	r.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	start := time.Now()
	d.api.ServeHTTP(rec, r)
	wantProblem(t, rec, http.StatusServiceUnavailable, "talos-access-unavailable")
	if took := time.Since(start); took < 2500*time.Millisecond || took > 4500*time.Millisecond {
		t.Fatalf("the call took %v: want it to end at the 3 s deadline counted from the start, not at 6 s", took)
	}
}

// §9.2: an endpoint that gives no cluster ID gives no identity: 503 talos-access-unavailable.
func TestDiscoveryNoClusterID(t *testing.T) {
	d := newDiscoveryEnv(t, options{}, 0)
	ca := newTalosCA(t)
	n, _ := discoveryNode(t, ca, refusingMembers...)
	n.SetClusterID(t, "")
	wantProblem(t, d.do(d.api, discoveryCall(d.author, "machine-config", controlPlaneConfig(ca), n.Endpoint)),
		http.StatusServiceUnavailable, "talos-access-unavailable")
}

// §9.2: a deadline that passes before the cluster's identity is read is 503 talos-access-unavailable.
func TestDiscoveryDeadlineBeforeTheIdentity(t *testing.T) {
	d := newDiscoveryEnv(t, options{discoverWithin: 300 * time.Millisecond}, 0)
	ca := newTalosCA(t)
	n, _ := discoveryNode(t, ca, refusingMembers...)
	n.StallVersion(true)
	wantProblem(t, d.do(d.api, discoveryCall(d.author, "machine-config", controlPlaneConfig(ca), n.Endpoint)),
		http.StatusServiceUnavailable, "talos-access-unavailable")
}

// §9.2: the reader certificate is valid for the deadline plus the signer's two seconds of rounding slack,
// so it must fit the deployment's maximum less that slack: one nanosecond short is 503
// dependency-unavailable with nothing dialled.
func TestDiscoveryCertificateLife(t *testing.T) {
	within := 20 * time.Second
	ca := newTalosCA(t)
	for _, c := range []struct {
		name    string
		maxCert time.Duration
		status  int
	}{
		{"the deadline and the slack fit", within + 2*signer.RoundingSlack, http.StatusOK},
		{"one nanosecond short", within + 2*signer.RoundingSlack - 1, http.StatusServiceUnavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDiscoveryEnv(t, options{discoverWithin: within}, c.maxCert)
			n, _ := discoveryNode(t, ca, refusingMembers...)
			rec := d.do(d.api, discoveryCall(d.author, "machine-config", controlPlaneConfig(ca), n.Endpoint))
			if c.status == http.StatusOK {
				decode[discoveryBody](t, rec, http.StatusOK)
				return
			}
			wantProblem(t, rec, http.StatusServiceUnavailable, "dependency-unavailable")
			if seen := n.Seen(); len(seen) != 0 {
				t.Fatalf("%d requests reached the node", len(seen))
			}
		})
	}
}
