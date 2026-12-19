package api

import (
	stdx509 "crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/siderolabs/crypto/x509"
	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"
	"go.yaml.in/yaml/v4"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/provider"
)

// kubeEnv is a handoutEnv whose cluster's secrets set holds a Kubernetes CA.
type kubeEnv struct {
	*handoutEnv
	ca       *x509.PEMEncodedCertificateAndKey
	setPath  string
	setReads atomic.Int32 // the reads of a secrets set's data
}

func newKubernetesCAPair(t *testing.T, now time.Time) *x509.PEMEncodedCertificateAndKey {
	t.Helper()
	ca, err := secrets.NewKubernetesCA(now, nil)
	if err != nil {
		t.Fatal(err)
	}
	return &x509.PEMEncodedCertificateAndKey{Crt: ca.CrtPEM, Key: ca.KeyPEM}
}

func newKubeEnv(t *testing.T) *kubeEnv {
	t.Helper()
	return newKubeEnvCA(t, newKubernetesCAPair(t, time.Now()))
}

func newKubeEnvCA(t *testing.T, ca *x509.PEMEncodedCertificateAndKey) *kubeEnv {
	t.Helper()
	h := &kubeEnv{handoutEnv: newHandoutEnv(t), ca: ca}
	h.setPath = setPrefix + h.cluster
	h.putSet(map[string]string{provider.SetK8sCrt: string(ca.Crt), provider.SetK8sKey: string(ca.Key),
		provider.SetClusterID: "synthetic-id"}, h.key.CreatedTime)
	h.keys.kv.before = func(method, path string) {
		if method == http.MethodGet && strings.HasPrefix(path, setPrefix) {
			h.setReads.Add(1)
		}
	}
	return h
}

// putSet writes the set as the next version at the cluster's path, with created_time created: the
// act the env seeded names version 1 and the CA key version's time.
func (h *kubeEnv) putSet(set map[string]string, created time.Time) {
	k := h.keys.kv
	k.mu.Lock()
	defer k.mu.Unlock()
	k.versions[h.setPath] = append(k.versions[h.setPath], kvVersion{set: set, created: created})
}

// actMissing records a further first-key act whose set lacks the parts named.
func (h *kubeEnv) actMissing(t *testing.T, missing string) {
	t.Helper()
	act := id.New(id.Act)
	mustExec(t, h.db, `INSERT INTO act (id, principal, principal_kind, via, action, subjects, epoch, at)
		SELECT $1, p.id, p.kind, 'tool', 'test', '{}', i.epoch, now() FROM principal p, installation_state i ORDER BY p.id LIMIT 1`, act)
	mustExec(t, h.db, `INSERT INTO first_key_act (act, cluster, kind, replaced, ca_fingerprint, key_path, key_version, key_created_time,
		secrets_path, secrets_version, secrets_created_time, secrets_missing)
		SELECT $1, cluster, kind, true, ca_fingerprint, key_path, 2, key_created_time, secrets_path, 2, secrets_created_time,
		string_to_array($2, ',') FROM first_key_act WHERE cluster = $3 LIMIT 1`, act, missing, h.cluster)
}

func kubeconfigCall(tok, key, cluster, body string) call {
	return call{method: "POST", path: prefix + "/clusters/" + cluster + "/kubeconfigs", token: tok, key: key, body: body}
}

func (h *kubeEnv) askKube(a *API, tok, body string) *httptest.ResponseRecorder {
	h.n++
	return h.do(a, kubeconfigCall(tok, fmt.Sprintf("k-kube-%018d", h.n), h.cluster, body))
}

// kubeFile is what a handed-out kubeconfig holds, as kubectl would read it.
type kubeFile struct {
	server, user string
	ca, crt, key []byte
	cert         *stdx509.Certificate
}

func handedKube(t *testing.T, rec *httptest.ResponseRecorder) (kubeconfigBody, kubeFile) {
	t.Helper()
	b := decode[kubeconfigBody](t, rec, http.StatusCreated)
	var doc struct {
		Current  string `yaml:"current-context"`
		Clusters []struct {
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
			Name string `yaml:"name"`
		} `yaml:"contexts"`
	}
	if err := yaml.Unmarshal([]byte(*b.Kubeconfig), &doc); err != nil || len(doc.Clusters) != 1 || len(doc.Users) != 1 || len(doc.Contexts) != 1 {
		t.Fatalf("the kubeconfig: %v", err) // the answer holds a key
	}
	if doc.Current != b.Context || doc.Contexts[0].Name != b.Context {
		t.Fatalf("context %q; the answer names %q", doc.Current, b.Context)
	}
	dec := func(s string) []byte {
		v, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	f := kubeFile{server: doc.Clusters[0].Cluster.Server, user: doc.Users[0].Name,
		ca: dec(doc.Clusters[0].Cluster.CA), crt: dec(doc.Users[0].User.Crt), key: dec(doc.Users[0].User.Key)}
	f.cert = certificateOf(t, f.crt)
	return b, f
}

func (h *kubeEnv) kubeRecorded(t *testing.T) [2]int {
	t.Helper()
	return [2]int{count(t, h.db, `SELECT count(*) FROM act WHERE action = $1`, kubeconfigHandoutAction),
		count(t, h.db, `SELECT count(*) FROM kubeconfig_handout`)}
}

// PA §3.4: a warden or an admin is handed an admin kubeconfig. Its user is the certificate's name,
// bronzeward: and the act's id, of the group system:masters, and its server is the cluster record's
// endpoint, whatever an imported document says.
func TestKubeconfigHandout(t *testing.T) {
	t.Parallel()
	h := newKubeEnv(t)
	cp := h.machine(t, "cp", "10.0.0.1:50000", "")
	mustExec(t, h.db, `INSERT INTO import_base_revision (id, machine, document, embedded, baseline_ciphertext, baseline_digest,
		baseline_digest_key, configuration_digest, machine_role, created_at, author) VALUES ($1, $2, $3, '[]', '\x01', $4,
		'transit/baseline-digest:1', $4, 'controlplane', clock_timestamp(), (SELECT min(id) FROM principal))`,
		id.New(id.ImportBase), cp, "cluster:\n  controlPlane:\n    endpoint: https://elsewhere.invalid:6443\n", make([]byte, 32))
	var endpoint string
	if err := h.db.QueryRow(`SELECT endpoint FROM cluster WHERE id = $1`, h.cluster).Scan(&endpoint); err != nil {
		t.Fatal(err)
	}

	before := time.Now()
	b, f := handedKube(t, h.askKube(h.api, h.warden, "{}"))
	after := time.Now()
	if b.Cluster != h.cluster || b.Context != h.name || b.Server != endpoint || f.server != endpoint {
		t.Errorf("cluster %s, context %q, server %q and %q; want %s, %q, %q", b.Cluster, b.Context, b.Server, f.server, h.cluster, h.name, endpoint)
	}
	name := "bronzeward:" + b.Act
	if f.cert.Subject.CommonName != name || f.user != name || !slices.Equal(f.cert.Subject.Organization, []string{"system:masters"}) {
		t.Errorf("certificate %v, user %q; want %s of system:masters", f.cert.Subject, f.user, name)
	}
	if f.cert.SerialNumber.Text(16) != b.Serial || !f.cert.NotAfter.Equal(b.NotAfter) {
		t.Errorf("serial %s until %v; the answer says %s until %v", f.cert.SerialNumber.Text(16), f.cert.NotAfter, b.Serial, b.NotAfter)
	}
	if f.cert.NotAfter.Before(before.Add(24*time.Hour)) || f.cert.NotAfter.After(after.Add(24*time.Hour+time.Second)) {
		t.Errorf("until %v; want 24 h from %v", f.cert.NotAfter, before)
	}
	roots := stdx509.NewCertPool()
	roots.AppendCertsFromPEM(h.ca.Crt)
	if _, err := f.cert.Verify(stdx509.VerifyOptions{Roots: roots, KeyUsages: []stdx509.ExtKeyUsage{stdx509.ExtKeyUsageClientAuth}}); err != nil || string(f.ca) != string(h.ca.Crt) {
		t.Errorf("the Kubernetes CA does not verify it (%v), or the file's CA is another", err)
	}
	if n := count(t, h.db, `SELECT count(*) FROM act WHERE id = $1 AND action = $2 AND role = 'warden' AND principal = $3
		AND subjects = $4 AND via = 'api'`, b.Act, kubeconfigHandoutAction, h.principalOf("h-approver"), []string{h.cluster}); n != 1 {
		t.Error("no act")
	}
	if n := count(t, h.db, `SELECT count(*) FROM kubeconfig_handout WHERE act = $1 AND cluster = $2 AND secrets_path = $3 AND secrets_version = 1
		AND secrets_created_time = $4 AND serial = $5 AND not_after = $6 AND lifetime_seconds = 86400`,
		b.Act, h.cluster, h.setPath, h.key.CreatedTime, b.Serial, b.NotAfter); n != 1 {
		t.Error("no row")
	}
	handedKube(t, h.askKube(h.api, h.human("h-recovery"), "{}"))
	if got := h.kubeRecorded(t); got != [2]int{2, 2} {
		t.Errorf("%v acts and rows", got)
	}
	// A deletion takes the rows with the cluster.
	if rec := h.deletion(h.human("h-recovery"), "k-kube-delete-after-012345", h.cluster); rec.Code != http.StatusCreated {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if got := h.kubeRecorded(t)[1]; got != 0 {
		t.Errorf("%d rows left", got)
	}
}

// Every other role and every service is refused, with nothing read from the provider or recorded.
func TestKubeconfigHandoutRefused(t *testing.T) {
	t.Parallel()
	h := newKubeEnv(t)
	other := h.createCluster(h.api, h.human("h-importer"), "k-kube-other-0123456789")
	h.grant("h-viewer", auth.Warden, other)
	all := []auth.Permission{auth.Inventory, auth.FirstKey, auth.KeyReplacement}
	for name, c := range map[string]struct {
		token     string
		humanOnly bool
	}{
		"a publisher":                 {h.human("h-publisher"), false},
		"a warden of another cluster": {h.human("h-viewer"), false},
		"the automation token":        {h.robot, true},
		"a service with every right":  {h.issueService("ci-kube", []auth.Role{auth.Author, auth.Publisher}, all, auth.DefaultExpiry).Token, true},
	} {
		doc := wantProblem(t, h.askKube(h.api, c.token, "{}"), http.StatusForbidden, "forbidden")
		if got := doc["humanOnly"] == true; got != c.humanOnly {
			t.Errorf("%s: humanOnly %v", name, doc["humanOnly"])
		}
	}
	if got := h.kubeRecorded(t); got != [2]int{} || h.setReads.Load() != 0 {
		t.Errorf("%v acts and rows, %d set reads after refusals", got, h.setReads.Load())
	}
	wantProblem(t, h.do(h.api, kubeconfigCall(h.warden, "k-kube-missing-012345678", missing("cluster"), "{}")), http.StatusNotFound, "not-found")
}

// The lifetime rules are the talosconfig's, and nothing is signed past the Kubernetes CA's end.
func TestKubeconfigHandoutLifetimes(t *testing.T) {
	t.Parallel()
	h := newKubeEnv(t)
	short := h.build(options{})
	short.d.handoutMax = time.Hour
	for _, c := range []struct {
		a    *API
		body string
		want time.Duration
	}{
		{h.api, `{}`, 24 * time.Hour},
		{h.api, `{"lifetimeSeconds":60}`, time.Minute},
		{short, `{}`, time.Hour},
	} {
		before := time.Now()
		_, f := handedKube(t, h.askKube(c.a, h.warden, c.body))
		if d := f.cert.NotAfter.Sub(before); d < c.want || d > c.want+30*time.Second {
			t.Errorf("%s under %s: %s; want %s", c.body, c.a.d.handoutMax, d, c.want)
		}
	}
	held := h.kubeRecorded(t)
	doc := wantProblem(t, h.askKube(h.api, h.warden, `{"lifetimeSeconds":86401}`), http.StatusUnprocessableEntity, "validation-failed")
	if doc["rule"] != "handout-lifetime-above-maximum" || doc["maximumSeconds"] != float64(86400) {
		t.Errorf("above the maximum: %v", doc)
	}
	wantProblem(t, h.askKube(h.api, h.warden, `{"lifetimeSeconds":0}`), http.StatusBadRequest, "invalid-request")
	if got := h.kubeRecorded(t); got != held {
		t.Errorf("recorded %v from %v", got, held)
	}

	end := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	span := certificateOf(t, h.ca.Crt).NotAfter.Sub(certificateOf(t, h.ca.Crt).NotBefore)
	ending := newKubeEnvCA(t, newKubernetesCAPair(t, end.Add(-span)))
	if got := certificateOf(t, ending.ca.Crt).NotAfter; !got.Equal(end) {
		t.Fatalf("the test CA lapses at %v, not %v", got, end)
	}
	b, f := handedKube(t, ending.askKube(ending.api, ending.warden, `{}`))
	if f.cert.NotAfter.After(end) || f.cert.NotAfter.Before(end.Add(-time.Minute)) {
		t.Errorf("left out: until %v; the CA until %v", f.cert.NotAfter, end)
	}
	if n := count(t, ending.db, `SELECT lifetime_seconds FROM kubeconfig_handout WHERE act = $1`, b.Act); n <= 7100 || n > 7200 {
		t.Errorf("recorded %d s", n)
	}
	doc = wantProblem(t, ending.askKube(ending.api, ending.warden, `{"lifetimeSeconds":86400}`), http.StatusUnprocessableEntity, "validation-failed")
	if m, _ := doc["maximumSeconds"].(float64); doc["rule"] != "handout-lifetime-outlasts-authority" || m <= 7100 || m > 7200 {
		t.Errorf("past the CA: %v", doc)
	}

	lapsed := newKubeEnvCA(t, newKubernetesCAPair(t, time.Now().Add(-span-time.Hour)))
	doc = wantProblem(t, lapsed.askKube(lapsed.api, lapsed.warden, `{}`), http.StatusServiceUnavailable, "talos-access-unavailable")
	if detail, _ := doc["detail"].(string); doc["cause"] != "authority-expired" || !strings.Contains(detail, "first-keys") {
		t.Errorf("a lapsed CA: %v", doc)
	}
	if got := lapsed.kubeRecorded(t); got != [2]int{} {
		t.Errorf("a lapsed CA recorded %v", got)
	}
}

// Without a usable Kubernetes CA nothing is signed, and the answer names the cause and the remedy.
func TestKubeconfigHandoutNoCA(t *testing.T) {
	t.Parallel()
	good := newKubernetesCAPair(t, time.Now())
	newRSA := func() *x509.CertificateAuthority {
		ca, err := x509.NewSelfSignedCertificateAuthority(x509.RSA(true), x509.NotAfter(time.Now().Add(48*time.Hour)))
		if err != nil {
			t.Fatal(err)
		}
		return ca
	}
	rsaCA, otherRSA := newRSA(), newRSA()
	stored := func(set map[string]string) func(*testing.T, *kubeEnv, *API) {
		return func(_ *testing.T, h *kubeEnv, _ *API) {
			h.keys.kv.mu.Lock()
			defer h.keys.kv.mu.Unlock()
			h.keys.kv.versions[h.setPath][0].set = set
		}
	}
	status := func(code int) func(*testing.T, *kubeEnv, *API) {
		return func(_ *testing.T, h *kubeEnv, _ *API) {
			h.keys.kv.mu.Lock()
			defer h.keys.kv.mu.Unlock()
			h.keys.kv.status["GET"] = code
		}
	}
	for name, c := range map[string]struct {
		cause, detail string
		set           func(t *testing.T, h *kubeEnv, a *API)
	}{
		"no act names a set": {"absent", "first-keys", func(t *testing.T, h *kubeEnv, _ *API) {
			dropFirstKeyActs(t, h.db, h.cluster)
		}},
		"the latest first key held none": {"no-kubernetes-ca", "first-keys", func(t *testing.T, h *kubeEnv, _ *API) {
			h.actMissing(t, "etcd-ca,kubernetes-ca")
		}},
		"the named version is gone": {"version-gone", "first-keys", func(_ *testing.T, h *kubeEnv, _ *API) {
			h.keys.kv.destroy(h.setPath, 1)
		}},
		"the named version was written again": {"version-changed", "first-keys", func(_ *testing.T, h *kubeEnv, _ *API) {
			h.keys.kv.mu.Lock()
			defer h.keys.kv.mu.Unlock()
			h.keys.kv.versions[h.setPath][0].created = h.key.CreatedTime.Add(time.Hour)
		}},
		"the provider is sealed":       {"provider-unavailable", "secret store", status(503)},
		"the provider denies":          {"denied", "secret store", status(http.StatusForbidden)},
		"no signer is configured":      {"provider-unavailable", "secret store", func(_ *testing.T, _ *kubeEnv, a *API) { a.d.sg = nil }},
		"the set holds no pair":        {"malformed", "secret store", stored(map[string]string{provider.SetClusterID: "synthetic-id"})},
		"the set holds no CA":          {"malformed", "first-keys", stored(map[string]string{provider.SetK8sCrt: "x", provider.SetK8sKey: "y"})},
		"the key is another CA's":      {"malformed", "first-keys", stored(map[string]string{provider.SetK8sCrt: string(good.Crt), provider.SetK8sKey: string(newKubernetesCAPair(t, time.Now()).Key)})},
		"an RSA CA with another's key": {"malformed", "first-keys", stored(map[string]string{provider.SetK8sCrt: string(rsaCA.CrtPEM), provider.SetK8sKey: string(otherRSA.KeyPEM)})},
		"an unknown member is set":     {"malformed", "secret store", stored(map[string]string{provider.SetK8sCrt: string(good.Crt), provider.SetK8sKey: string(good.Key), "other": "x"})},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newKubeEnv(t)
			a := h.build(options{})
			c.set(t, h, a)
			doc := wantProblem(t, h.askKube(a, h.warden, "{}"), http.StatusServiceUnavailable, "talos-access-unavailable")
			if detail, _ := doc["detail"].(string); doc["cause"] != c.cause || doc["cluster"] != h.cluster || !strings.Contains(detail, c.detail) {
				t.Errorf("%v; want cause %s and a detail naming %q", doc, c.cause, c.detail)
			}
			if c.cause == "no-kubernetes-ca" && h.setReads.Load() != 0 {
				t.Errorf("%d reads of a set the act says holds none", h.setReads.Load())
			}
			if got := h.kubeRecorded(t); got != [2]int{} {
				t.Errorf("recorded %v", got)
			}
		})
	}
}

// The key is in the one answer and nowhere else, and a repeat says it was shown once.
func TestKubeconfigHandoutShownOnce(t *testing.T) {
	t.Parallel()
	h := newKubeEnv(t)
	c := kubeconfigCall(h.warden, "k-kube-shown-once-012345678", h.cluster, `{"lifetimeSeconds":7200}`)
	b, f := handedKube(t, h.do(h.api, c))
	caKey, _ := pem.Decode(h.ca.Key)
	if caKey == nil {
		t.Fatal("the test CA key is not PEM")
	}
	needles := []string{base64.StdEncoding.EncodeToString(f.key), strings.Split(string(f.key), "\n")[1],
		b64(h.ca.Key), strings.Split(string(h.ca.Key), "\n")[1]}

	rec := h.do(h.api, c)
	doc := wantProblem(t, rec, http.StatusConflict, "conflict")
	if doc["detail"] != "handed out; shown once" || rec.Header().Get("Idempotent-Replayed") != "true" {
		t.Errorf("repeat: %v, replayed %q", doc, rec.Header().Get("Idempotent-Replayed"))
	}
	if got := h.kubeRecorded(t); got != [2]int{1, 1} {
		t.Errorf("%v acts and rows after a repeat", got)
	}

	rows, err := h.db.Query(`SELECT tablename FROM pg_tables WHERE schemaname = 'public'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	record := `SELECT count(*) FROM idempotency_record WHERE strpos(convert_from(body, 'UTF8'), $1) > 0`
	row := func(table string) string { return `SELECT count(*) FROM ` + table + ` x WHERE strpos(x::text, $1) > 0` }
	for _, needle := range needles {
		for _, table := range tables {
			if n := count(t, h.db, row(table), needle); n != 0 {
				t.Errorf("%s holds key material", table)
			}
		}
		if count(t, h.db, record, needle) != 0 || h.logged(needle) || strings.Contains(rec.Body.String(), needle) {
			t.Error("the record, the log or the repeat holds key material")
		}
	}
	if count(t, h.db, record, "handed out; shown once") != 1 || count(t, h.db, row("kubeconfig_handout"), b.Serial) != 1 {
		t.Error("controls: the record's words or the row's serial were not found by these reads")
	}
	for _, v := range []any{b, &b, result{body: &b}} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
			if out := fmt.Sprintf(verb, v); strings.Contains(out, needles[0]) || strings.Contains(out, needles[1]) {
				t.Errorf("%s of %T renders the key", verb, v)
			}
		}
	}
}

// No file is answered where the record did not commit, or the cluster was deleted before it.
func TestKubeconfigHandoutNotCommitted(t *testing.T) {
	t.Parallel()
	// LS0tLS1CRUdJTi opens every base64 PEM block a kubeconfig holds.
	const pemBlock = "LS0tLS1CRUdJTi"
	h := newKubeEnv(t)
	a := h.build(options{commit: func(tx *sql.Tx) error {
		_ = tx.Rollback()
		return errors.New("the connection was reset")
	}})
	rec := h.askKube(a, h.warden, "{}")
	wantProblem(t, rec, http.StatusServiceUnavailable, "dependency-unavailable")
	if strings.Contains(rec.Body.String(), pemBlock) || h.logged(pemBlock) {
		t.Error("a file or its log after a failed commit")
	}
	gone := h.build(options{afterPrepare: func() {
		if rec := h.deletion(h.human("h-recovery"), "k-kube-delete-between-0123", h.cluster); rec.Code != http.StatusCreated {
			t.Errorf("delete: %d %s", rec.Code, rec.Body)
		}
	}})
	rec = h.askKube(gone, h.warden, "{}")
	wantProblem(t, rec, http.StatusNotFound, "not-found")
	if strings.Contains(rec.Body.String(), pemBlock) {
		t.Error("a file was answered")
	}
	if got := h.kubeRecorded(t); got != [2]int{} {
		t.Errorf("recorded %v", got)
	}
}
