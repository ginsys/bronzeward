package api

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/siderolabs/crypto/x509"
	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/talos/talostest"

	coreconfig "github.com/siderolabs/talos/pkg/machinery/config"
)

// kvStandIn is an in-memory KV v2 holding versions by path, spoken to by the real provider.Signer
// over HTTP. It enforces check-and-set as OpenBao does. before runs ahead of a request without the
// lock held, so a test can move the path between the signer's read and its write.
type kvStandIn struct {
	mu        sync.Mutex
	versions  map[string][]kvVersion
	writes    int // CA key writes
	setWrites int
	before    func(method, path string)
	status    map[string]int // a method's forced status, 0 for none
	lostReply bool           // a write is stored and then answered with a body the client cannot read
	gone      map[string]map[int]bool
	garble    bool   // a read is answered 200 with a body that is no KV answer
	reads     []int  // the version each read asked for, 0 for the latest
	sentinel  string // text a test plants in every error body, to scan that no record holds provider error text
}

// destroy makes version n of path absent to a read, as a soft delete or a destroy does.
func (k *kvStandIn) destroy(path string, n int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.gone == nil {
		k.gone = map[string]map[int]bool{}
	}
	if k.gone[path] == nil {
		k.gone[path] = map[int]bool{}
	}
	k.gone[path][n] = true
}

// readVersions is the versions the reads asked for, in order, 0 for the latest.
func (k *kvStandIn) readVersions() []int {
	k.mu.Lock()
	defer k.mu.Unlock()
	return append([]int(nil), k.reads...)
}

// newSignerOver is the real provider.Signer speaking to kv over HTTP.
func newSignerOver(t *testing.T, kv *kvStandIn) *provider.Signer {
	t.Helper()
	srv := httptest.NewServer(kv)
	t.Cleanup(srv.Close)
	tokenFile := filepath.Join(t.TempDir(), "signer.token")
	if err := os.WriteFile(tokenFile, []byte("s.signer-test-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tok, err := provider.ReadTokenFile(tokenFile)
	if err != nil {
		t.Fatal(err)
	}
	sg, err := provider.NewSigner(srv.URL, "", tok)
	if err != nil {
		t.Fatal(err)
	}
	return sg
}

type kvVersion struct {
	ca, key string
	created time.Time
	set     map[string]string // a secrets set's members, for a version at a set path
}

func (k *kvStandIn) put(path, ca, key string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.versions[path] = append(k.versions[path], kvVersion{ca: ca, key: key, created: time.Now().UTC().Truncate(time.Second)})
}

// setPrefix is where the secrets sets are. A request there is counted apart, so that writes and
// reads stay what a test says about the CA key.
const setPrefix = "access/talos-secrets/"

func (k *kvStandIn) latest(path string) (int, kvVersion) {
	k.mu.Lock()
	defer k.mu.Unlock()
	vs := k.versions[path]
	if len(vs) == 0 {
		return 0, kvVersion{}
	}
	return len(vs), vs[len(vs)-1]
}

func (k *kvStandIn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/v1/secret/data/")
	if k.before != nil {
		k.before(r.Method, path)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if s := k.status[r.Method]; s != 0 {
		w.WriteHeader(s)
		fmt.Fprintf(w, `{"errors":[%q]}`, k.sentinel)
		return
	}
	vs := k.versions[path]
	switch r.Method {
	case http.MethodGet:
		if k.garble {
			fmt.Fprintf(w, `{"data":"not a KV answer %s"}`, k.sentinel)
			return
		}
		n := len(vs) // the latest, or the version the read names (?version=N)
		asked := 0
		if q := r.URL.Query().Get("version"); q != "" {
			n, _ = strconv.Atoi(q)
			asked = n
		}
		set := strings.HasPrefix(path, setPrefix)
		if !set {
			k.reads = append(k.reads, asked)
		}
		if n < 1 || n > len(vs) || k.gone[path][n] {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"errors":[]}`)
			return
		}
		v := vs[n-1]
		data := map[string]string{"ca": v.ca, "key": v.key}
		if set {
			data = v.set
		}
		json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
			"data":     data,
			"metadata": map[string]any{"version": n, "created_time": v.created.Format(time.RFC3339Nano), "deletion_time": "", "destroyed": false},
		}})
	case http.MethodPost:
		var in struct {
			Options struct{ CAS int } `json:"options"`
			Data    map[string]string
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if in.Options.CAS != len(vs) {
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"errors":["check-and-set parameter did not match the current version"]}`)
			return
		}
		v := kvVersion{ca: in.Data["ca"], key: in.Data["key"], created: time.Now().UTC().Truncate(time.Second)}
		if strings.HasPrefix(path, setPrefix) {
			k.setWrites++
			v = kvVersion{set: in.Data, created: v.created}
		} else {
			k.writes++
		}
		k.versions[path] = append(vs, v)
		if k.lostReply {
			fmt.Fprint(w, `{"data":{}}`) // stored, and an answer the client cannot read
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"version": len(vs) + 1, "created_time": v.created.Format(time.RFC3339Nano)}})
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// firstKeyEnv is an env with a signer over a kvStandIn, one cluster and its author.
type firstKeyEnv struct {
	*env
	kv      *kvStandIn
	author  string
	cluster string
	path    string
}

func newFirstKeyEnv(t *testing.T, withSigner bool) *firstKeyEnv {
	t.Helper()
	kv := &kvStandIn{versions: map[string][]kvVersion{}, status: map[string]int{}}
	// The presence read answers "version 1 is held", for the tests that read talos-access.
	presence := &stubPresence{}
	presence.set(taMeta(1, 1, map[string]any{"1": taVersion(taCreated, "", false)}))
	d := deps{ing: &fakeIngester{latest: 1}, presence: presence}
	if withSigner {
		d.sg = newSignerOver(t, kv)
	}
	e := newEnvWith(t, d, options{})
	f := &firstKeyEnv{env: e, kv: kv, author: e.human("h-importer")}
	f.cluster = e.createCluster(e.api, f.author, firstKeyClusterKey)
	f.path = "access/talos-ca/" + f.cluster
	return f
}

func newTalosCA(t *testing.T) *x509.PEMEncodedCertificateAndKey {
	t.Helper()
	ca, err := secrets.NewTalosCA(time.Now().Add(-time.Hour), coreconfig.TalosVersion1_14)
	if err != nil {
		t.Fatal(err)
	}
	return &x509.PEMEncodedCertificateAndKey{Crt: ca.CrtPEM, Key: ca.KeyPEM}
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

func controlPlaneConfig(ca *x509.PEMEncodedCertificateAndKey) string {
	return "version: v1alpha1\nmachine:\n  type: controlplane\n  ca:\n    crt: " + b64(ca.Crt) + "\n    key: " + b64(ca.Key) + "\n"
}

func workerConfig(ca *x509.PEMEncodedCertificateAndKey) string {
	return "version: v1alpha1\nmachine:\n  type: worker\n  ca:\n    crt: " + b64(ca.Crt) + "\n"
}

func secretsBundle(ca *x509.PEMEncodedCertificateAndKey) string {
	return "certs:\n  os:\n    crt: " + b64(ca.Crt) + "\n    key: " + b64(ca.Key) + "\n"
}

// firstKeyClusterKey is the idempotency key the first-key env registers its cluster under, so the
// Talos cluster ID of that cluster is talosClusterID(firstKeyClusterKey).
const firstKeyClusterKey = "k-fk-cluster-0123456789"

// trustingNode is a Talos stand-in of the env's cluster trusting ca, holding a control plane
// configuration with ca's key.
func trustingNode(t *testing.T, ca *x509.PEMEncodedCertificateAndKey) (*talostest.Node, talostest.PKI) {
	t.Helper()
	return nodeOfCluster(t, ca, talosClusterID(firstKeyClusterKey))
}

// nodeOfCluster is a Talos stand-in trusting ca that reports clusterID as its Talos cluster ID.
func nodeOfCluster(t *testing.T, ca *x509.PEMEncodedCertificateAndKey, clusterID string) (*talostest.Node, talostest.PKI) {
	t.Helper()
	pki := talostest.NewPKIFromCA(t, ca)
	n := talostest.Serve(t, pki)
	n.SetMachineConfig(t, []byte(controlPlaneConfig(ca)))
	n.SetNodeID(t, "stand-in-node")
	n.SetClusterID(t, clusterID)
	return n, pki
}

func firstKeyCall(tok, key, cluster, kind, document, endpoint string) call {
	b, err := json.Marshal(map[string]string{"kind": kind, "document": document, "endpoint": endpoint})
	if err != nil {
		panic(err)
	}
	return call{method: "POST", path: prefix + "/clusters/" + cluster + "/first-keys", token: tok, key: key, body: string(b)}
}

// firstKeyRows counts the acts and FirstKeyAct rows for a cluster.
func firstKeyRows(t *testing.T, f *firstKeyEnv) (acts, rows int) {
	t.Helper()
	return count(t, f.db, "SELECT count(*) FROM act WHERE action = 'cluster.first-key'"),
		count(t, f.db, "SELECT count(*) FROM first_key_act WHERE cluster = $1", f.cluster)
}

// PA §3.4: each of the three first keys, tried at the endpoint, stores the cluster's CA key and
// records one act with its FirstKeyAct row (warden for a human, the cluster, the kind, not a replacement, the
// CA certificate's fingerprint and the key's version identity), and answers the version. The answer,
// the act's rows and the log hold no byte of the document or the key.
func TestFirstKeyKinds(t *testing.T) {
	for _, kind := range []string{"machine-config", "secrets-bundle", "talosconfig"} {
		t.Run(kind, func(t *testing.T) {
			f := newFirstKeyEnv(t, true)
			ca := newTalosCA(t)
			n, pki := trustingNode(t, ca)
			doc := map[string]string{"machine-config": controlPlaneConfig(ca), "secrets-bundle": secretsBundle(ca),
				"talosconfig": string(pki.Talosconfig("a:1", "", ""))}[kind]
			rec := f.do(f.api, firstKeyCall(f.author, "k-fk-1-0123456789", f.cluster, kind, doc, n.Endpoint))
			b := decode[firstKeyBody](t, rec, http.StatusOK)
			ver, stored := f.kv.latest(f.path)
			if b.Cluster != f.cluster || b.Kind != kind || b.Replaced || b.CAKeyVersion.Version != 1 || ver != 1 ||
				!b.CAKeyVersion.CreatedTime.Equal(stored.created) {
				t.Fatalf("answer %+v, stored version %d at %v", b, ver, stored.created)
			}
			if stored.ca != string(ca.Crt) || stored.key != string(ca.Key) {
				t.Fatal("the stored key is not the document's CA")
			}
			for _, secret := range []string{b64(ca.Key), string(ca.Key), strings.TrimSpace(strings.Split(string(ca.Key), "\n")[1])} {
				if strings.Contains(rec.Body.String(), secret) || f.logged(secret) {
					t.Fatalf("the answer or the log holds key material: %s", rec.Body)
				}
			}
			if acts, rows := firstKeyRows(t, f); acts != 1 || rows != 1 {
				t.Fatalf("%d acts, %d rows", acts, rows)
			}
			fp, ok := caFingerprint(provider.NewCAKey(ca.Crt, ca.Key))
			if !ok {
				t.Fatal("no fingerprint")
			}
			if n := count(t, f.db, `SELECT count(*) FROM first_key_act k JOIN act a ON a.id = k.act
				WHERE k.cluster = $1 AND k.kind = $2 AND NOT k.replaced AND k.ca_fingerprint = $3 AND k.key_path = $4
				AND k.key_version = 1 AND k.key_created_time = $5 AND a.role = 'warden' AND a.via = 'api'
				AND a.subjects = ARRAY[$1] AND a.principal_kind = 'human'`,
				f.cluster, kind, fp, f.path, stored.created); n != 1 {
				t.Fatalf("%d matching act and row", n)
			}
		})
	}
}

// PA §3.4: a second first key replaces the first as the next version, and the answer says so. The old
// version stays in the provider as history.
func TestFirstKeyReplacement(t *testing.T) {
	f := newFirstKeyEnv(t, true)
	ca1, ca2 := newTalosCA(t), newTalosCA(t)
	n1, _ := trustingNode(t, ca1)
	n2, _ := trustingNode(t, ca2)
	decode[firstKeyBody](t, f.do(f.api, firstKeyCall(f.author, "k-fk-r1-0123456789", f.cluster, "machine-config", controlPlaneConfig(ca1), n1.Endpoint)), http.StatusOK)
	b := decode[firstKeyBody](t, f.do(f.api, firstKeyCall(f.author, "k-fk-r2-0123456789", f.cluster, "secrets-bundle", secretsBundle(ca2), n2.Endpoint)), http.StatusOK)
	if !b.Replaced || b.CAKeyVersion.Version != 2 {
		t.Fatalf("answer %+v", b)
	}
	ver, stored := f.kv.latest(f.path)
	if ver != 2 || stored.ca != string(ca2.Crt) || f.kv.versions[f.path][0].ca != string(ca1.Crt) {
		t.Fatalf("%d versions; the history is not kept", ver)
	}
	if n := count(t, f.db, "SELECT count(*) FROM first_key_act WHERE cluster = $1 AND replaced AND key_version = 2", f.cluster); n != 1 {
		t.Fatalf("%d replacement rows", n)
	}
}

// PA §3.4, §7.1: a replay under the same key answers the same body and writes nothing more, to the
// provider or the database; the same key with another document is refused.
func TestFirstKeyReplay(t *testing.T) {
	f := newFirstKeyEnv(t, true)
	ca := newTalosCA(t)
	n, _ := trustingNode(t, ca)
	c := firstKeyCall(f.author, "k-fk-replay-0123456789", f.cluster, "machine-config", controlPlaneConfig(ca), n.Endpoint)
	first := decode[firstKeyBody](t, f.do(f.api, c), http.StatusOK)
	if again := decode[firstKeyBody](t, f.do(f.api, c), http.StatusOK); !reflect.DeepEqual(again, first) {
		t.Fatalf("replay %+v; want %+v", again, first)
	}
	if acts, rows := firstKeyRows(t, f); acts != 1 || rows != 1 || f.kv.writes != 1 {
		t.Fatalf("%d acts, %d rows, %d provider writes", acts, rows, f.kv.writes)
	}
	other := firstKeyCall(f.author, "k-fk-replay-0123456789", f.cluster, "machine-config", controlPlaneConfig(newTalosCA(t)), n.Endpoint)
	if rec := f.do(f.api, other); rec.Code != http.StatusUnprocessableEntity && rec.Code != http.StatusConflict {
		t.Fatalf("the same key with another document: %d %s", rec.Code, rec.Body)
	}
	if f.kv.writes != 1 {
		t.Fatalf("%d provider writes", f.kv.writes)
	}
}

// PA §3.4: a key is stored only after a node accepted a certificate signed from it, so a document whose
// CA the node does not trust is 503 talos-access-unavailable with nothing written, and a stored key
// stays as it was. The problem quotes no byte of the document.
func TestFirstKeyTryRefusal(t *testing.T) {
	f := newFirstKeyEnv(t, true)
	good := newTalosCA(t)
	n, _ := trustingNode(t, good)
	decode[firstKeyBody](t, f.do(f.api, firstKeyCall(f.author, "k-fk-t1-0123456789", f.cluster, "machine-config", controlPlaneConfig(good), n.Endpoint)), http.StatusOK)
	unrelated := newTalosCA(t)
	rec := f.do(f.api, firstKeyCall(f.author, "k-fk-t2-0123456789", f.cluster, "machine-config", controlPlaneConfig(unrelated), n.Endpoint))
	wantProblem(t, rec, http.StatusServiceUnavailable, "talos-access-unavailable")
	if strings.Contains(rec.Body.String(), b64(unrelated.Key)) {
		t.Fatalf("the problem holds the document: %s", rec.Body)
	}
	if ver, stored := f.kv.latest(f.path); ver != 1 || stored.ca != string(good.Crt) || f.kv.writes != 1 {
		t.Fatalf("stored version %d, %d writes: the refused key moved the stored one", ver, f.kv.writes)
	}
	if acts, rows := firstKeyRows(t, f); acts != 1 || rows != 1 {
		t.Fatalf("%d acts, %d rows after the refused try", acts, rows)
	}
	// An endpoint nobody answers at is the same refusal.
	dead := httptest.NewServer(http.NotFoundHandler())
	endpoint := strings.TrimPrefix(dead.URL, "http://")
	dead.Close()
	wantProblem(t, f.do(f.api, firstKeyCall(f.author, "k-fk-t3-0123456789", f.cluster, "secrets-bundle", secretsBundle(good), endpoint)),
		http.StatusServiceUnavailable, "talos-access-unavailable")
	if f.kv.writes != 1 {
		t.Fatalf("%d writes", f.kv.writes)
	}
}

// PA §3.4 (ginsys/bronzeward#938): the endpoint's Talos cluster ID is read over the connection the
// try used and compared with the cluster record's talosClusterId, on a first supply and on a
// replacement, for each kind of document. Another cluster's key and endpoint are 422 validation-failed
// with the rule first-key-cluster-mismatch, nothing is written, the stored key and its version stay,
// and neither cluster ID is in the answer or the log. The control: the cluster's own node still
// succeeds, as every other test in this file shows, and so does a supply after a refusal.
func TestFirstKeyClusterMismatch(t *testing.T) {
	otherID := talosClusterID("k-another-cluster-0123456789")
	for _, replacement := range []bool{false, true} {
		for _, kind := range []string{"machine-config", "secrets-bundle", "talosconfig"} {
			name := kind + " as a first supply"
			if replacement {
				name = kind + " as a replacement"
			}
			t.Run(name, func(t *testing.T) {
				f := newFirstKeyEnv(t, true)
				own := newTalosCA(t)
				wantVersion, wantActs := 0, 0
				if replacement {
					n, _ := trustingNode(t, own)
					decode[firstKeyBody](t, f.do(f.api, firstKeyCall(f.author, "k-fk-m0-0123456789", f.cluster, "machine-config", controlPlaneConfig(own), n.Endpoint)), http.StatusOK)
					wantVersion, wantActs = 1, 1
				}
				foreign := newTalosCA(t)
				n, pki := nodeOfCluster(t, foreign, otherID)
				doc := map[string]string{"machine-config": controlPlaneConfig(foreign), "secrets-bundle": secretsBundle(foreign),
					"talosconfig": string(pki.Talosconfig("a:1", "", ""))}[kind]
				rec := f.do(f.api, firstKeyCall(f.author, "k-fk-m1-0123456789", f.cluster, kind, doc, n.Endpoint))
				problem := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed")
				if problem["rule"] != "first-key-cluster-mismatch" {
					t.Fatalf("rule %v; want first-key-cluster-mismatch", problem["rule"])
				}
				for _, secret := range []string{otherID, talosClusterID(firstKeyClusterKey), b64(foreign.Key), string(foreign.Key)} {
					if strings.Contains(rec.Body.String(), secret) || f.logged(secret) {
						t.Fatalf("the answer or the log holds %q: %s", secret, rec.Body)
					}
				}
				ver, stored := f.kv.latest(f.path)
				if ver != wantVersion || f.kv.writes != wantVersion || (replacement && stored.ca != string(own.Crt)) {
					t.Fatalf("stored version %d after %d writes, want %d: the refused key moved the stored one", ver, f.kv.writes, wantVersion)
				}
				if acts, rows := firstKeyRows(t, f); acts != wantActs || rows != wantActs {
					t.Fatalf("%d acts, %d rows after the refusal, want %d", acts, rows, wantActs)
				}
				// The refusal leaves the route usable: this cluster's own node is accepted next.
				good, _ := trustingNode(t, foreign)
				b := decode[firstKeyBody](t, f.do(f.api, firstKeyCall(f.author, "k-fk-m2-0123456789", f.cluster, "machine-config", controlPlaneConfig(foreign), good.Endpoint)), http.StatusOK)
				if b.CAKeyVersion.Version != wantVersion+1 {
					t.Fatalf("the control answered version %d, want %d", b.CAKeyVersion.Version, wantVersion+1)
				}
			})
		}
	}
}

// PA §3.4: a node that cannot say its cluster is not a match and not a mismatch: the identity read
// failing is 503 talos-access-unavailable, nothing written.
func TestFirstKeyNoClusterIdentity(t *testing.T) {
	f := newFirstKeyEnv(t, true)
	ca := newTalosCA(t)
	pki := talostest.NewPKIFromCA(t, ca)
	n := talostest.Serve(t, pki) // reports no node identity and no cluster information
	n.SetMachineConfig(t, []byte(controlPlaneConfig(ca)))
	wantProblem(t, f.do(f.api, firstKeyCall(f.author, "k-fk-n1-0123456789", f.cluster, "machine-config", controlPlaneConfig(ca), n.Endpoint)),
		http.StatusServiceUnavailable, "talos-access-unavailable")
	if acts, rows := firstKeyRows(t, f); acts != 0 || rows != 0 || f.kv.writes != 0 {
		t.Fatalf("%d acts, %d rows, %d writes", acts, rows, f.kv.writes)
	}
}

// PA §3.4: the signer's own refusals are 422 validation-failed with a rule, and write nothing.
func TestFirstKeyRuleRefusals(t *testing.T) {
	f := newFirstKeyEnv(t, true)
	ca := newTalosCA(t)
	n, pki := trustingNode(t, ca)
	workerNode := talostest.Serve(t, pki)
	workerNode.SetMachineConfig(t, []byte(workerConfig(ca)))
	const marker = "zq-marker-5d1e"
	for name, c := range map[string]struct {
		kind, doc, endpoint, rule string
	}{
		"garbage machine configuration": {"machine-config", marker, n.Endpoint, "first-key-unusable"},
		"garbage secrets bundle":        {"secrets-bundle", marker, n.Endpoint, "first-key-unusable"},
		"garbage talosconfig":           {"talosconfig", marker, n.Endpoint, "first-key-unusable"},
		"worker configuration":          {"machine-config", workerConfig(ca), n.Endpoint, "first-key-no-ca-key"},
		"bundle with no key":            {"secrets-bundle", "certs:\n  os:\n    crt: " + b64(ca.Crt) + "\n", n.Endpoint, "first-key-no-ca-key"},
		"talosconfig at a worker":       {"talosconfig", string(pki.Talosconfig("a:1", "", "")), workerNode.Endpoint, "first-key-endpoint-no-control-plane"},
	} {
		rec := f.do(f.api, firstKeyCall(f.author, "k-fk-rule-0123456789", f.cluster, c.kind, c.doc, c.endpoint))
		doc := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed")
		if doc["rule"] != c.rule {
			t.Errorf("%s: rule %v; want %s", name, doc["rule"], c.rule)
		}
		if strings.Contains(rec.Body.String(), marker) || strings.Contains(rec.Body.String(), b64(ca.Key)) {
			t.Errorf("%s: the problem quotes the document: %s", name, rec.Body)
		}
	}
	if acts, rows := firstKeyRows(t, f); acts != 0 || rows != 0 || f.kv.writes != 0 {
		t.Fatalf("%d acts, %d rows, %d writes after refusals", acts, rows, f.kv.writes)
	}
}

// §9.2, §10.3, §3.4: author; automation only with a key right, which the fixture's lacks. A body outside the route's members, a missing or malformed
// endpoint, an unknown kind and an empty document are 400 and write nothing; an unknown cluster is 404.
func TestFirstKeyInputRefusals(t *testing.T) {
	f := newFirstKeyEnv(t, true)
	ca := newTalosCA(t)
	n, _ := trustingNode(t, ca)
	doc := controlPlaneConfig(ca)
	raw := func(tok, cluster, body string) call {
		return call{method: "POST", path: prefix + "/clusters/" + cluster + "/first-keys", token: tok, key: "k-fk-in-aaaaaaaaaa", body: body}
	}
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	for name, c := range map[string]struct {
		call   call
		status int
		code   string
	}{
		"viewer":            {firstKeyCall(f.human("h-viewer"), "k-fk-in-0123456789", f.cluster, "machine-config", doc, n.Endpoint), 403, "forbidden"},
		"automation":        {firstKeyCall(f.robot, "k-fk-in-0123456789", f.cluster, "machine-config", doc, n.Endpoint), 403, "forbidden"},
		"no endpoint":       {firstKeyCall(f.author, "k-fk-in-0123456789", f.cluster, "machine-config", doc, ""), 400, "invalid-request"},
		"DNS endpoint":      {firstKeyCall(f.author, "k-fk-in-0123456789", f.cluster, "machine-config", doc, "node.example.test:50000"), 400, "invalid-request"},
		"unknown kind":      {firstKeyCall(f.author, "k-fk-in-0123456789", f.cluster, "kubeconfig", doc, n.Endpoint), 400, "invalid-request"},
		"empty document":    {firstKeyCall(f.author, "k-fk-in-0123456789", f.cluster, "machine-config", "", n.Endpoint), 400, "invalid-request"},
		"no document":       {raw(f.author, f.cluster, `{"kind":"machine-config","endpoint":"`+n.Endpoint+`"}`), 400, "invalid-request"},
		"document not text": {raw(f.author, f.cluster, `{"kind":"machine-config","document":1,"endpoint":"`+n.Endpoint+`"}`), 400, "invalid-request"},
		"document with NUL": {raw(f.author, f.cluster, `{"kind":"machine-config","document":"a\u0000b","endpoint":"`+n.Endpoint+`"}`), 400, "invalid-request"},
		"unknown member":    {raw(f.author, f.cluster, `{"kind":"machine-config","document":`+q(doc)+`,"endpoint":"`+n.Endpoint+`","x":1}`), 400, "invalid-request"},
		"unknown cluster":   {firstKeyCall(f.author, "k-fk-in-0123456789", id.New(id.Cluster), "machine-config", doc, n.Endpoint), 404, "not-found"},
		"not a cluster id":  {firstKeyCall(f.author, "k-fk-in-0123456789", id.New(id.Machine), "machine-config", doc, n.Endpoint), 404, "not-found"},
	} {
		rec := f.do(f.api, c.call)
		wantProblem(t, rec, c.status, c.code)
		if strings.Contains(rec.Body.String(), b64(ca.Key)) {
			t.Errorf("%s: the problem quotes the document", name)
		}
	}
	if acts, rows := firstKeyRows(t, f); acts != 0 || rows != 0 || f.kv.writes != 0 {
		t.Fatalf("%d acts, %d rows, %d writes after refusals", acts, rows, f.kv.writes)
	}
}

// §3.4: a server with no signer identity refuses a first key with 503 dependency-unavailable.
func TestFirstKeyNoSigner(t *testing.T) {
	f := newFirstKeyEnv(t, false)
	ca := newTalosCA(t)
	n, _ := trustingNode(t, ca)
	wantProblem(t, f.do(f.api, firstKeyCall(f.author, "k-fk-ns-0123456789", f.cluster, "machine-config", controlPlaneConfig(ca), n.Endpoint)),
		http.StatusServiceUnavailable, "dependency-unavailable")
	if acts, rows := firstKeyRows(t, f); acts != 0 || rows != 0 {
		t.Fatalf("%d acts, %d rows", acts, rows)
	}
}

// §3.4: two supplies racing for one cluster cannot both write. The write carries the version read, so a
// path that moved between the read and the write is 409 conflict with nothing recorded, and the other
// supply's key stays.
func TestFirstKeyRaceIsConflict(t *testing.T) {
	f := newFirstKeyEnv(t, true)
	ca, rival := newTalosCA(t), newTalosCA(t)
	n, _ := trustingNode(t, ca)
	var once sync.Once
	f.kv.before = func(method, path string) {
		if method == http.MethodPost && path == f.path {
			once.Do(func() { f.kv.put(path, string(rival.Crt), string(rival.Key)) })
		}
	}
	wantProblem(t, f.do(f.api, firstKeyCall(f.author, "k-fk-race-0123456789", f.cluster, "machine-config", controlPlaneConfig(ca), n.Endpoint)),
		http.StatusConflict, "conflict")
	if ver, stored := f.kv.latest(f.path); ver != 1 || stored.ca != string(rival.Crt) || f.kv.writes != 0 {
		t.Fatalf("stored version %d, %d writes: the loser wrote", ver, f.kv.writes)
	}
	if acts, rows := firstKeyRows(t, f); acts != 0 || rows != 0 {
		t.Fatalf("%d acts, %d rows", acts, rows)
	}
}

// §3.4: a provider that cannot be read or written is 503 dependency-unavailable; nothing is recorded.
func TestFirstKeyProviderFailure(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		for _, status := range []int{http.StatusServiceUnavailable, http.StatusForbidden, http.StatusInternalServerError} {
			t.Run(fmt.Sprintf("%s %d", method, status), func(t *testing.T) {
				f := newFirstKeyEnv(t, true)
				f.kv.status[method] = status
				ca := newTalosCA(t)
				n, _ := trustingNode(t, ca)
				wantProblem(t, f.do(f.api, firstKeyCall(f.author, "k-fk-pf-0123456789", f.cluster, "machine-config", controlPlaneConfig(ca), n.Endpoint)),
					http.StatusServiceUnavailable, "dependency-unavailable")
				if acts, rows := firstKeyRows(t, f); acts != 0 || rows != 0 || f.kv.writes != 0 {
					t.Fatalf("%d acts, %d rows, %d writes", acts, rows, f.kv.writes)
				}
			})
		}
	}
}

// PA §3.4: a talosconfig's extraction reads the machine configuration at the endpoint, and a node that
// accepts the connection and stalls that read ends in the node timeout as 503 talos-access-unavailable,
// with nothing stored. The control lets the same node answer.
func TestFirstKeyExtractionIsBounded(t *testing.T) {
	f := newFirstKeyEnv(t, true)
	api := f.build(options{nodeTimeout: 300 * time.Millisecond})
	ca := newTalosCA(t)
	n, pki := trustingNode(t, ca)
	doc := string(pki.Talosconfig("a:1", "", ""))
	n.Stall(talostest.MachineConfigType, true)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- f.do(api, firstKeyCall(f.author, "k-fk-st-0123456789", f.cluster, "talosconfig", doc, n.Endpoint))
	}()
	select {
	case rec := <-done:
		wantProblem(t, rec, http.StatusServiceUnavailable, "talos-access-unavailable")
	case <-time.After(10 * time.Second):
		t.Fatal("a stalled machine configuration read held the request past the node timeout")
	}
	if acts, rows := firstKeyRows(t, f); acts != 0 || rows != 0 || f.kv.writes != 0 {
		t.Fatalf("%d acts, %d rows, %d writes after a stalled read", acts, rows, f.kv.writes)
	}
	n.Stall(talostest.MachineConfigType, false)
	decode[firstKeyBody](t, f.do(api, firstKeyCall(f.author, "k-fk-st-0123456789", f.cluster, "talosconfig", doc, n.Endpoint)), http.StatusOK)
}

// PA §3.4: a write whose answer is lost or not understood may have stored the version, so it is 503
// and says what a failed commit says; a read that fails changes nothing and says nothing was stored.
func TestFirstKeyLostWriteReply(t *testing.T) {
	f := newFirstKeyEnv(t, true)
	ca := newTalosCA(t)
	n, _ := trustingNode(t, ca)
	// The CA key's write alone: the secrets set, written before it, is confirmed.
	f.kv.before = func(method, path string) { f.kv.lostReply = method == http.MethodPost && path == f.path }
	doc := wantProblem(t, f.do(f.api, firstKeyCall(f.author, "k-fk-lw-0123456789", f.cluster, "machine-config", controlPlaneConfig(ca), n.Endpoint)),
		http.StatusServiceUnavailable, "dependency-unavailable")
	detail, _ := doc["detail"].(string)
	if !strings.Contains(detail, "may have been stored without its act") || strings.Contains(detail, "nothing was") {
		t.Errorf("the detail is %q", detail)
	}
	if ver, _ := f.kv.latest(f.path); ver != 1 {
		t.Fatalf("the key is at version %d; the provider stored it before the answer was lost", ver)
	}
	if acts, rows := firstKeyRows(t, f); acts != 0 || rows != 0 {
		t.Fatalf("%d acts, %d rows", acts, rows)
	}
	f.kv.before, f.kv.lostReply = nil, false
	b := decode[firstKeyBody](t, f.do(f.api, firstKeyCall(f.author, "k-fk-lw-0123456789", f.cluster, "machine-config", controlPlaneConfig(ca), n.Endpoint)), http.StatusOK)
	if !b.Replaced || b.CAKeyVersion.Version != 2 {
		t.Fatalf("the second supply answered %+v", b)
	}
	f.kv.status[http.MethodGet] = http.StatusServiceUnavailable
	doc = wantProblem(t, f.do(f.api, firstKeyCall(f.author, "k-fk-lw-2123456789", f.cluster, "machine-config", controlPlaneConfig(ca), n.Endpoint)),
		http.StatusServiceUnavailable, "dependency-unavailable")
	if detail, _ := doc["detail"].(string); !strings.Contains(detail, "nothing was stored") {
		t.Errorf("a failed read says %q", detail)
	}
}

// PA §3.4, §6.3, §13.2: the provider write comes first, so a transaction that fails after it leaves
// the key stored with no act. The answer keeps its status and code but says so, and never that
// nothing was stored; supplying again stores the next version, records its act and says `replaced`.
func TestFirstKeyCommitFailure(t *testing.T) {
	for name, c := range map[string]struct {
		fail   func(int) error
		status int
		code   string
	}{
		"a failed commit":            {func(int) error { return fmt.Errorf("write failed") }, http.StatusInternalServerError, "internal-error"},
		"deadlocks on every attempt": {deadlock(maxAttempts), http.StatusServiceUnavailable, "transient-conflict"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFirstKeyEnv(t, true)
			ca := newTalosCA(t)
			n, _ := trustingNode(t, ca)
			broken := f.build(options{beforeCommit: c.fail})
			call := firstKeyCall(f.author, "k-fk-cf-0123456789", f.cluster, "machine-config", controlPlaneConfig(ca), n.Endpoint)
			doc := wantProblem(t, f.do(broken, call), c.status, c.code)
			detail, _ := doc["detail"].(string)
			if !strings.Contains(detail, "may have been stored without its act") || !strings.Contains(detail, "supply again") || strings.Contains(detail, "nothing") {
				t.Errorf("the detail is %q", detail)
			}
			if ver, _ := f.kv.latest(f.path); ver != 1 {
				t.Fatalf("the key is at version %d; the provider write precedes the transaction", ver)
			}
			if acts, rows := firstKeyRows(t, f); acts != 0 || rows != 0 {
				t.Fatalf("%d acts, %d rows after a failed transaction", acts, rows)
			}
			b := decode[firstKeyBody](t, f.do(f.api, call), http.StatusOK)
			if !b.Replaced || b.CAKeyVersion.Version != 2 {
				t.Fatalf("the second supply answered %+v", b)
			}
			if acts, rows := firstKeyRows(t, f); acts != 1 || rows != 1 {
				t.Fatalf("%d acts, %d rows after the second supply", acts, rows)
			}
		})
	}
}

// The document type prints a placeholder under every verb and does not marshal, so a log line or an
// encoder that reaches it holds none of it.
func TestFirstKeyDocumentRedacts(t *testing.T) {
	var d firstKeyDocument
	if err := json.Unmarshal([]byte(`"secret-text"`), &d); err != nil {
		t.Fatal(err)
	}
	in := &firstKeyInput{Kind: "machine-config", Document: d, Endpoint: "10.0.0.1:50000"}
	for _, v := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		if got := fmt.Sprintf(v, d) + fmt.Sprintf(v, in) + fmt.Sprintf(v, &in.Document); strings.Contains(got, "secret") {
			t.Errorf("%s prints the document: %s", v, got)
		}
	}
	if b, err := json.Marshal(in); err == nil || strings.Contains(string(b), "secret") {
		t.Errorf("marshal: %q, %v", b, err)
	}
	for name, bad := range map[string]string{"empty": `""`, "not a string": `1`, "NUL": `"a\u0000"`, "replacement": "\"a�\"", "lone surrogate": `"\ud800"`} {
		var d firstKeyDocument
		if err := json.Unmarshal([]byte(bad), &d); err == nil || d.size() != 0 {
			t.Errorf("%s accepted", name)
		}
	}
}
