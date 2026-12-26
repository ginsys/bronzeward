package api

import (
	"context"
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
	"testing"
	"time"

	"github.com/siderolabs/crypto/x509"
	clientconfig "github.com/siderolabs/talos/pkg/machinery/client/config"
	"github.com/siderolabs/talos/pkg/machinery/config/generate/secrets"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/dbtest"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/talos"
	"github.com/ginsys/bronzeward/internal/talos/talostest"

	coreconfig "github.com/siderolabs/talos/pkg/machinery/config"
)

// handoutEnv is an env with a signer over a key store, one cluster and its first-key act.
type handoutEnv struct {
	*env
	cluster, name string
	warden        string // h-approver's token, a warden installation-wide
	key           provider.CAKeyVersion
	n             int
}

func newHandoutEnv(t *testing.T) *handoutEnv {
	t.Helper()
	return newHandoutEnvCA(t, newTalosCA(t))
}

func newHandoutEnvCA(t *testing.T, ca *x509.PEMEncodedCertificateAndKey) *handoutEnv {
	t.Helper()
	keys := newKeyStore(t, ca)
	e := newEnvWith(t, deps{sg: keys.sg}, options{})
	e.keys = keys
	h := &handoutEnv{env: e, warden: e.human("h-approver")}
	h.cluster = e.createCluster(e.api, e.human("h-importer"), "k-handout-cluster-012345")
	h.key = keys.seed(t, e.db, h.cluster)
	if err := e.db.QueryRow(`SELECT name FROM cluster WHERE id = $1`, h.cluster).Scan(&h.name); err != nil {
		t.Fatal(err)
	}
	return h
}

// caEnding is a Talos CA whose certificate lapses at end.
func caEnding(t *testing.T, end time.Time) *x509.PEMEncodedCertificateAndKey {
	t.Helper()
	probe := newTalosCA(t)
	span := certificateOf(t, probe.Crt).NotAfter.Sub(certificateOf(t, probe.Crt).NotBefore)
	ca, err := secrets.NewTalosCA(end.Add(-span), coreconfig.TalosVersion1_14)
	if err != nil {
		t.Fatal(err)
	}
	return &x509.PEMEncodedCertificateAndKey{Crt: ca.CrtPEM, Key: ca.KeyPEM}
}

func certificateOf(t *testing.T, crt []byte) *stdx509.Certificate {
	t.Helper()
	block, _ := pem.Decode(crt)
	if block == nil {
		t.Fatal("not PEM")
	}
	c, err := stdx509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// machine inventories a machine of h's cluster named name at endpoint, with an import base of role;
// "" is a machine never imported.
func (h *handoutEnv) machine(t *testing.T, name, endpoint, role string) string {
	t.Helper()
	h.n++
	m := decode[machineBody](t, h.do(h.api, machineCall(h.human("h-importer"), fmt.Sprintf("k-handout-machine-%06d", h.n), h.cluster,
		fmt.Sprintf("1b1e4c1e-0000-4000-8000-%012d", h.n))), http.StatusCreated).ID
	mustExec(t, h.db, `UPDATE machine SET name = $2, talos_endpoint = $3 WHERE id = $1`, m, name, endpoint)
	if role != "" {
		h.imported(t, m, role)
	}
	return m
}

// imported writes an import base revision of machine naming role.
func (h *handoutEnv) imported(t *testing.T, machine, role string) {
	t.Helper()
	mustExec(t, h.db, `INSERT INTO import_base_revision (id, machine, document, embedded, baseline_ciphertext, baseline_digest,
		baseline_digest_key, configuration_digest, machine_role, created_at, author) VALUES ($1, $2, 'machine: {}', '[]', '\x01', $3,
		'transit/baseline-digest:1', $3, $4, clock_timestamp(), (SELECT min(id) FROM principal))`,
		id.New(id.ImportBase), machine, make([]byte, 32), role)
}

// ask is a handout of cluster's talosconfig through a as tok, under a key of its own.
func (h *handoutEnv) ask(a *API, tok, body string) *httptest.ResponseRecorder {
	h.n++
	return h.do(a, handoutCall(tok, fmt.Sprintf("k-handout-%016d", h.n), h.cluster, body))
}

func handoutCall(tok, key, cluster, body string) call {
	return call{method: "POST", path: prefix + "/clusters/" + cluster + "/talosconfigs", token: tok, key: key, body: body}
}

// handed is the answer of an admitted handout with its talosconfig's one context and certificate.
func handed(t *testing.T, rec *httptest.ResponseRecorder) (talosconfigBody, *clientconfig.Context, *stdx509.Certificate) {
	t.Helper()
	b := decode[talosconfigBody](t, rec, http.StatusCreated)
	cfg, err := clientconfig.FromBytes([]byte(*b.Talosconfig))
	if err != nil {
		t.Fatal(err)
	}
	c := cfg.Contexts[cfg.Context]
	if c == nil || len(cfg.Contexts) != 1 || cfg.Context != b.Context {
		t.Fatalf("context %q of %d; the answer names %q", cfg.Context, len(cfg.Contexts), b.Context)
	}
	crt, err := base64.StdEncoding.DecodeString(c.Crt)
	if err != nil {
		t.Fatal(err)
	}
	return b, c, certificateOf(t, crt)
}

// recorded is the handout acts and rows the database holds.
func (h *handoutEnv) recorded(t *testing.T) [2]int {
	t.Helper()
	return [2]int{count(t, h.db, `SELECT count(*) FROM act WHERE action = $1`, handoutAction),
		count(t, h.db, `SELECT count(*) FROM talosconfig_handout`)}
}

// PA §3.4: a warden or an admin is handed an admin talosconfig of the cluster, which a node that
// trusts the cluster's CA accepts. Its context is the cluster's name and its endpoints are the
// control planes' addresses; the act and the row record it.
func TestTalosconfigHandout(t *testing.T) {
	t.Parallel()
	ca := newTalosCA(t)
	h := newHandoutEnvCA(t, ca)
	node := talostest.Serve(t, talostest.NewPKIFromCA(t, ca))
	h.machine(t, "cp-b", node.Endpoint, "controlplane")
	h.machine(t, "cp-a", "10.0.0.1:50000", "controlplane")
	h.machine(t, "worker", "10.0.0.3:50000", "worker")
	h.machine(t, "new", "10.0.0.4:50000", "")

	before := time.Now()
	rec := h.ask(h.api, h.warden, "{}")
	after := time.Now()
	b, c, cert := handed(t, rec)
	want := []string{"10.0.0.1:50000", node.Endpoint}
	if b.Cluster != h.cluster || b.Context != h.name || !slices.Equal(b.Endpoints, want) || !slices.Equal(c.Endpoints, want) || len(c.Nodes) != 0 {
		t.Errorf("cluster %s, context %q, endpoints %v and %v, nodes %v; want %s, %q, %v", b.Cluster, b.Context, b.Endpoints, c.Endpoints, c.Nodes, h.cluster, h.name, want)
	}
	if !slices.Equal(cert.Subject.Organization, []string{"os:admin"}) || cert.SerialNumber.Text(16) != b.Serial || !cert.NotAfter.Equal(b.NotAfter) {
		t.Errorf("certificate %v serial %s until %v; the answer says %s until %v", cert.Subject.Organization, cert.SerialNumber.Text(16), cert.NotAfter, b.Serial, b.NotAfter)
	}
	if cert.NotAfter.Before(before.Add(24*time.Hour)) || cert.NotAfter.After(after.Add(24*time.Hour+time.Second)) {
		t.Errorf("until %v; want 24 h from %v", cert.NotAfter, before)
	}
	if n := count(t, h.db, `SELECT count(*) FROM act WHERE id = $1 AND action = $2 AND role = 'warden' AND principal = $3
		AND subjects = $4 AND via = 'api'`, b.Act, handoutAction, h.principalOf("h-approver"), []string{h.cluster}); n != 1 {
		t.Error("no act")
	}
	if n := count(t, h.db, `SELECT count(*) FROM talosconfig_handout WHERE act = $1 AND cluster = $2 AND key_path = $3 AND key_version = $4
		AND key_created_time = $5 AND serial = $6 AND not_after = $7 AND lifetime_seconds = 86400`,
		b.Act, h.cluster, h.key.Path, h.key.Version, h.key.CreatedTime, b.Serial, b.NotAfter); n != 1 {
		t.Error("no row")
	}
	r, err := talos.Dial(t.Context(), []byte(*b.Talosconfig), node.Endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close() //nolint:errcheck
	if v, err := r.Version(t.Context()); err != nil || v == "" {
		t.Errorf("Version through the handed-out file: %q, %v", v, err)
	}
	handed(t, h.ask(h.api, h.human("h-recovery"), "{}"))
	if got := h.recorded(t); got != [2]int{2, 2} {
		t.Errorf("%v acts and rows", got)
	}
}

// A publisher, a warden of another cluster and every service token are refused, with nothing read
// from the provider, signed or recorded.
func TestTalosconfigHandoutRefused(t *testing.T) {
	t.Parallel()
	h := newHandoutEnv(t)
	other := h.createCluster(h.api, h.human("h-importer"), "k-handout-other-01234567")
	h.grant("h-viewer", auth.Warden, other)
	all := []auth.Permission{auth.Inventory, auth.FirstKey, auth.KeyReplacement}
	reads := len(h.keys.kv.readVersions())
	for name, c := range map[string]struct {
		token     string
		humanOnly bool
	}{
		"a publisher":                 {h.human("h-publisher"), false},
		"a warden of another cluster": {h.human("h-viewer"), false},
		"the automation token":        {h.robot, true},
		"a service with every right":  {h.issueService("ci-handout", []auth.Role{auth.Author, auth.Publisher}, all, auth.DefaultExpiry).Token, true},
	} {
		doc := wantProblem(t, h.ask(h.api, c.token, "{}"), http.StatusForbidden, "forbidden")
		if got := doc["humanOnly"] == true; got != c.humanOnly {
			t.Errorf("%s: humanOnly %v", name, doc["humanOnly"])
		}
	}
	if got := h.recorded(t); got != [2]int{} || len(h.keys.kv.readVersions()) != reads {
		t.Errorf("%v acts and rows, %d provider reads after refusals", got, len(h.keys.kv.readVersions())-reads)
	}
	wantProblem(t, h.do(h.api, handoutCall(h.warden, "k-handout-missing-012345", missing("cluster"), "{}")), http.StatusNotFound, "not-found")
}

// PA §3.4: the lifetime is 24 h or the deployment's maximum where that is lower; a request is met or
// refused, never shortened.
func TestTalosconfigHandoutLifetimes(t *testing.T) {
	t.Parallel()
	h := newHandoutEnv(t)
	short, long := h.build(options{}), h.build(options{})
	short.d.handoutMax, long.d.handoutMax = time.Hour, 8760*time.Hour
	for _, c := range []struct {
		a    *API
		body string
		want time.Duration
	}{
		{h.api, `{}`, 24 * time.Hour},
		{h.api, `{"lifetimeSeconds":86400}`, 24 * time.Hour},
		{h.api, `{"lifetimeSeconds":60}`, time.Minute},
		{short, `{}`, time.Hour},
		{short, `{"lifetimeSeconds":3600}`, time.Hour},
		{long, `{}`, 24 * time.Hour},
		{long, `{"lifetimeSeconds":31536000}`, 8760 * time.Hour},
	} {
		before := time.Now()
		b, _, cert := handed(t, h.ask(c.a, h.warden, c.body))
		if d := cert.NotAfter.Sub(before); d < c.want || d > c.want+30*time.Second {
			t.Errorf("%s under %s: %s; want %s", c.body, c.a.d.handoutMax, d, c.want)
		}
		if n := count(t, h.db, `SELECT lifetime_seconds FROM talosconfig_handout WHERE act = $1`, b.Act); n != int(c.want/time.Second) {
			t.Errorf("%s: recorded %d s", c.body, n)
		}
	}
	// One second is admitted, but the certificate lapses before a slow request commits, and a lapsed
	// one is not handed out (PA §3.4).
	before := time.Now()
	if rec := h.ask(h.api, h.warden, `{"lifetimeSeconds":1}`); rec.Code == http.StatusCreated {
		b, _, cert := handed(t, rec)
		// Whole-second rounding and the time to sign allow a few seconds, never ten.
		if d := cert.NotAfter.Sub(before); d < 0 || d > 8*time.Second {
			t.Errorf("one second: the certificate lasts %s", d)
		}
		// NotBefore is 300 s before the signing instant and NotAfter is rounded up to a whole second (PA §3.4).
		if d := cert.NotAfter.Sub(cert.NotBefore); d < 301*time.Second || d > 302*time.Second {
			t.Errorf("one second: the certificate spans %s", d)
		}
		if n := count(t, h.db, `SELECT lifetime_seconds FROM talosconfig_handout WHERE act = $1`, b.Act); n != 1 {
			t.Errorf("one second: recorded %d s", n)
		}
	} else {
		wantProblem(t, rec, http.StatusServiceUnavailable, "dependency-unavailable")
		// The code alone also names a failed commit: the 503 accepted here is the expiry refusal.
		if !h.logged("the certificate lapsed before the commit") {
			t.Error("one second: refused without the certificate having lapsed")
		}
	}
	held, reads := h.recorded(t), len(h.keys.kv.readVersions())
	for _, c := range []struct {
		a    *API
		body string
		max  float64
	}{
		{h.api, `{"lifetimeSeconds":86401}`, 86400},
		{short, `{"lifetimeSeconds":3601}`, 3600},
		{h.api, `{"lifetimeSeconds":31536000}`, 86400},
	} {
		doc := wantProblem(t, h.ask(c.a, h.warden, c.body), http.StatusUnprocessableEntity, "validation-failed")
		if doc["rule"] != "handout-lifetime-above-maximum" || doc["maximumSeconds"] != c.max {
			t.Errorf("%s: %v", c.body, doc)
		}
	}
	for _, body := range []string{`{"lifetimeSeconds":0}`, `{"lifetimeSeconds":-1}`, `{"lifetimeSeconds":31536001}`,
		`{"lifetimeSeconds":9223372036854775807}`, `{"lifetimeSeconds":"60"}`, `{"lifetimeSeconds":1.5}`, `{"lifetime":60}`,
		`{"lifetimeSeconds":null}`} {
		wantProblem(t, h.ask(long, h.warden, body), http.StatusBadRequest, "invalid-request")
	}
	if got := h.recorded(t); got != held || len(h.keys.kv.readVersions()) != reads {
		t.Errorf("a refused lifetime recorded %v (from %v) or read the key", got, held)
	}
}

// PA §3.4: a node refuses a certificate once its CA has lapsed, so a handout never signs past the
// CA certificate's NotAfter.
func TestTalosconfigHandoutAuthority(t *testing.T) {
	t.Parallel()
	end := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	ca := caEnding(t, end)
	if got := certificateOf(t, ca.Crt).NotAfter; !got.Equal(end) {
		t.Fatalf("the test CA lapses at %v, not %v", got, end)
	}
	h := newHandoutEnvCA(t, ca)
	b, _, cert := handed(t, h.ask(h.api, h.warden, `{}`))
	if cert.NotAfter.After(end) || cert.NotAfter.Before(end.Add(-time.Minute)) {
		t.Errorf("left out: until %v; the CA until %v", cert.NotAfter, end)
	}
	if n := count(t, h.db, `SELECT lifetime_seconds FROM talosconfig_handout WHERE act = $1`, b.Act); n <= 7100 || n > 7200 {
		t.Errorf("recorded %d s", n)
	}
	handed(t, h.ask(h.api, h.warden, `{"lifetimeSeconds":60}`))
	held := h.recorded(t)
	doc := wantProblem(t, h.ask(h.api, h.warden, `{"lifetimeSeconds":86400}`), http.StatusUnprocessableEntity, "validation-failed")
	if m, _ := doc["maximumSeconds"].(float64); doc["rule"] != "handout-lifetime-outlasts-authority" || m <= 7100 || m > 7200 {
		t.Errorf("past the CA: %v", doc)
	}
	if got := h.recorded(t); got != held {
		t.Errorf("recorded %v from %v", got, held)
	}

	lapsed := newHandoutEnvCA(t, caEnding(t, time.Now().Add(-time.Hour)))
	doc = wantProblem(t, lapsed.ask(lapsed.api, lapsed.warden, `{}`), http.StatusServiceUnavailable, "talos-access-unavailable")
	if detail, _ := doc["detail"].(string); doc["cause"] != "authority-expired" || !strings.Contains(detail, "first-keys") {
		t.Errorf("a lapsed CA: %v", doc)
	}
	if got := lapsed.recorded(t); got != [2]int{} {
		t.Errorf("a lapsed CA recorded %v", got)
	}
}

// The endpoints are the machines whose newest import base names a control plane. With none known
// the handout is still made, with none: no address is guessed.
func TestTalosconfigHandoutEndpoints(t *testing.T) {
	t.Parallel()
	h := newHandoutEnv(t)
	empty := func(what string) {
		t.Helper()
		rec := h.ask(h.api, h.warden, "{}")
		_, c, _ := handed(t, rec)
		if len(c.Endpoints) != 0 || !strings.Contains(rec.Body.String(), `"endpoints":[]`) {
			t.Errorf("%s: endpoints %v, want an empty list", what, c.Endpoints) // the answer holds a key
		}
	}
	empty("no machine")
	h.machine(t, "worker", "10.0.0.3:50000", "worker")
	was := h.machine(t, "was-cp", "10.0.0.5:50000", "controlplane")
	h.imported(t, was, "worker")
	h.machine(t, "new", "10.0.0.4:50000", "")
	empty("no control plane")
	h.imported(t, was, "controlplane")
	b, _, _ := handed(t, h.ask(h.api, h.warden, "{}"))
	if !slices.Equal(b.Endpoints, []string{"10.0.0.5:50000"}) {
		t.Errorf("endpoints %v", b.Endpoints)
	}
}

// The key is in the one answer and nowhere else: not in any table, the idempotency record, the log
// or a rendering of the answer. A repeat says it was shown once, even after the maximum was lowered.
func TestTalosconfigHandoutShownOnce(t *testing.T) {
	t.Parallel()
	h := newHandoutEnv(t)
	const key = "k-handout-shown-once-0123456"
	c := handoutCall(h.warden, key, h.cluster, `{"lifetimeSeconds":7200}`)
	b, tc, _ := handed(t, h.do(h.api, c))
	pemKey, err := base64.StdEncoding.DecodeString(tc.Key)
	if err != nil {
		t.Fatal(err)
	}
	needles := []string{tc.Key, strings.Split(string(pemKey), "\n")[1], b64(h.keys.ca.Key), strings.Split(string(h.keys.ca.Key), "\n")[1]}

	lowered := h.build(options{})
	lowered.d.handoutMax = time.Hour
	rec := h.do(lowered, c)
	doc := wantProblem(t, rec, http.StatusConflict, "conflict")
	if doc["detail"] != "handed out; shown once" || rec.Header().Get("Idempotent-Replayed") != "true" {
		t.Errorf("repeat: %v, replayed %q", doc, rec.Header().Get("Idempotent-Replayed"))
	}
	if got := h.recorded(t); got != [2]int{1, 1} {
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
		if n := count(t, h.db, record, needle); n != 0 {
			t.Error("the idempotency record's body holds key material")
		}
		if h.logged(needle) {
			t.Error("the log holds key material")
		}
		if strings.Contains(rec.Body.String(), needle) {
			t.Error("the repeat holds key material")
		}
	}
	if count(t, h.db, record, "handed out; shown once") != 1 || count(t, h.db, row("talosconfig_handout"), b.Serial) != 1 {
		t.Error("controls: the record's words or the row's serial were not found by these reads")
	}
	for _, v := range []any{b, &b, result{body: &b}} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
			if out := fmt.Sprintf(verb, v); strings.Contains(out, tc.Key) {
				t.Errorf("%s of %T renders the key", verb, v)
			}
		}
	}
}

// No file is answered where the record did not commit.
func TestTalosconfigHandoutNotCommitted(t *testing.T) {
	t.Parallel()
	h := newHandoutEnv(t)
	a := h.build(options{commit: func(tx *sql.Tx) error {
		_ = tx.Rollback()
		return errors.New("the connection was reset")
	}})
	rec := h.ask(a, h.warden, "{}")
	wantProblem(t, rec, http.StatusServiceUnavailable, "dependency-unavailable")
	// LS0tLS1CRUdJTi opens every base64 PEM block a talosconfig holds.
	const pemBlock = "LS0tLS1CRUdJTi"
	if strings.Contains(rec.Body.String(), pemBlock) || h.logged(pemBlock) {
		t.Error("a file or its log after a failed commit")
	}
	if got := h.recorded(t); got != [2]int{} {
		t.Errorf("recorded %v", got)
	}
}

// What changed between the signing and the commit decides the answer: a role or an identity gone, or
// the cluster deleted, gives no file, no act and no row.
func TestTalosconfigHandoutChangedBeforeCommit(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		status int
		code   string
		set    func(t *testing.T, h *handoutEnv) (token string, after func())
	}{
		"the grant was revoked": {http.StatusForbidden, "forbidden", func(t *testing.T, h *handoutEnv) (string, func()) {
			g := h.grant("h-viewer", auth.Warden)
			tok := h.human("h-viewer")
			handed(t, h.ask(h.api, tok, "{}")) // the control: the grant admits
			return tok, func() { h.endGrant(g) }
		}},
		"the identity was revoked": {http.StatusForbidden, "identity-revoked", func(t *testing.T, h *handoutEnv) (string, func()) {
			handed(t, h.ask(h.api, h.warden, "{}"))
			who := h.principalOf("h-approver")
			return h.warden, func() {
				revocationOf(t, revoke(h.env, h.human("h-recovery"), "k-handout-revoke-0123456", `{"identity":"`+who+`","reason":"left"}`))
			}
		}},
		"the cluster was deleted": {http.StatusNotFound, "not-found", func(t *testing.T, h *handoutEnv) (string, func()) {
			return h.warden, func() {
				if rec := h.deletion(h.human("h-recovery"), "k-handout-delete-0123456", h.cluster); rec.Code != http.StatusCreated {
					t.Fatalf("delete: %d %s", rec.Code, rec.Body)
				}
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHandoutEnv(t)
			tok, after := c.set(t, h)
			held := h.recorded(t)
			a := h.build(options{afterPrepare: after})
			rec := h.do(a, handoutCall(tok, "k-handout-between-012345", h.cluster, "{}"))
			wantProblem(t, rec, c.status, c.code)
			if strings.Contains(rec.Body.String(), "LS0tLS1CRUdJTi") {
				t.Error("a file was answered")
			}
			// A deletion removes the cluster's rows, and there were none; the other cases keep the control's.
			if got := h.recorded(t); got != held {
				t.Errorf("recorded %v from %v", got, held)
			}
			if n := count(t, h.db, `SELECT count(*) FROM idempotency_record WHERE key = 'k-handout-between-012345'`); n != 0 {
				t.Error("an idempotency record of a refused handout")
			}
		})
	}
}

// Without a usable CA key nothing is signed, and the answer names the cause.
func TestTalosconfigHandoutNoKey(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		cause, detail string
		set           func(t *testing.T, h *handoutEnv, a *API)
	}{
		"no act names a key": {"absent", "first-keys", func(t *testing.T, h *handoutEnv, _ *API) {
			dropFirstKeyActs(t, h.db, h.cluster)
		}},
		"the named version is gone": {"version-gone", "first-keys", func(_ *testing.T, h *handoutEnv, _ *API) {
			h.keys.kv.destroy(h.key.Path, h.key.Version)
		}},
		"the named version was written again": {"version-changed", "first-keys", func(_ *testing.T, h *handoutEnv, _ *API) {
			h.keys.kv.mu.Lock()
			defer h.keys.kv.mu.Unlock()
			h.keys.kv.versions[h.key.Path][0].created = h.key.CreatedTime.Add(time.Hour)
		}},
		"the provider is sealed": {"provider-unavailable", "secret store", func(_ *testing.T, h *handoutEnv, _ *API) {
			h.keys.kv.mu.Lock()
			defer h.keys.kv.mu.Unlock()
			h.keys.kv.status["GET"] = 503
		}},
		"the provider denies the read": {"denied", "secret store", func(_ *testing.T, h *handoutEnv, _ *API) {
			h.keys.kv.mu.Lock()
			defer h.keys.kv.mu.Unlock()
			h.keys.kv.status["GET"] = http.StatusForbidden
		}},
		"no signer is configured": {"provider-unavailable", "secret store", func(_ *testing.T, _ *handoutEnv, a *API) {
			a.d.sg = nil
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHandoutEnv(t)
			a := h.build(options{})
			c.set(t, h, a)
			doc := wantProblem(t, h.ask(a, h.warden, "{}"), http.StatusServiceUnavailable, "talos-access-unavailable")
			if detail, _ := doc["detail"].(string); doc["cause"] != c.cause || doc["cluster"] != h.cluster || !strings.Contains(detail, c.detail) {
				t.Errorf("%v; want cause %s and a detail naming %q", doc, c.cause, c.detail)
			}
			if got := h.recorded(t); got != [2]int{} {
				t.Errorf("recorded %v", got)
			}
		})
	}
}

// A stored CA that is not one signs nothing and is answered as malformed, not as a server error.
func TestTalosconfigHandoutMalformedKey(t *testing.T) {
	t.Parallel()
	good := newTalosCA(t)
	for name, ca := range map[string]*x509.PEMEncodedCertificateAndKey{
		"the certificate": {Crt: []byte("not a certificate"), Key: good.Key},
		"the private key": {Crt: good.Crt, Key: []byte("not a key")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHandoutEnvCA(t, ca)
			doc := wantProblem(t, h.ask(h.api, h.warden, "{}"), http.StatusServiceUnavailable, "talos-access-unavailable")
			if detail, _ := doc["detail"].(string); doc["cause"] != "malformed" || doc["cluster"] != h.cluster || !strings.Contains(detail, "first-keys") {
				t.Errorf("%v", doc)
			}
			if got := h.recorded(t); got != [2]int{} {
				t.Errorf("recorded %v", got)
			}
		})
	}
}

// The lifetime starts at the signing: what the request waits for before it does not eat it.
func TestTalosconfigHandoutLifetimeStartsAtSigning(t *testing.T) {
	t.Parallel()
	h := newHandoutEnv(t)
	tx, err := h.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	// The endpoint read waits for this lock, longer than the lifetime asked for.
	if _, err := tx.Exec(`LOCK TABLE import_base_revision IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	done := make(chan *httptest.ResponseRecorder)
	c := handoutCall(h.warden, "k-handout-slow-read-012345", h.cluster, `{"lifetimeSeconds":2}`)
	go func() { done <- h.do(h.api, c) }()
	dbtest.WaitForLockWait(t, h.db)
	time.Sleep(3500 * time.Millisecond) // NotAfter is at most 3 s past the signing, rounded up
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	_, _, cert := handed(t, <-done)
	if left := time.Until(cert.NotAfter); left <= 0 {
		t.Errorf("handed out %s after it expired", -left)
	}
}

// A certificate that lapsed while the commit waited is not handed out, and the key is not spent.
func TestTalosconfigHandoutExpiredBeforeCommit(t *testing.T) {
	t.Parallel()
	for name, lock := range map[string]func(*sql.Tx, *handoutEnv) error{
		// The row's foreign key waits for this lock, which the preparation's reads do not.
		"waiting for the cluster row": func(tx *sql.Tx, h *handoutEnv) error {
			_, err := tx.Exec(`SELECT 1 FROM cluster WHERE id = $1 FOR UPDATE`, h.cluster)
			return err
		},
		// The transaction's last lock, taken after the handout's own writes.
		"waiting for the act order": func(tx *sql.Tx, _ *handoutEnv) error {
			return auth.LockActOrder(context.Background(), tx)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHandoutEnv(t)
			tx, err := h.db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback() }()
			if err := lock(tx, h); err != nil {
				t.Fatal(err)
			}
			done := make(chan *httptest.ResponseRecorder)
			c := handoutCall(h.warden, "k-handout-slow-commit-0123", h.cluster, `{"lifetimeSeconds":2}`)
			go func() { done <- h.do(h.api, c) }()
			dbtest.WaitForLockWait(t, h.db)
			time.Sleep(3500 * time.Millisecond)
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			wantProblem(t, <-done, http.StatusServiceUnavailable, "dependency-unavailable")
			if got := h.recorded(t); got != [2]int{} {
				t.Errorf("recorded %v", got)
			}
			handed(t, h.do(h.api, c))
		})
	}
}

// PA §12: a handout is accepted in recovery mode after the entry, where an earlier epoch's grant
// gives no role.
func TestTalosconfigHandoutInRecoveryMode(t *testing.T) {
	t.Parallel()
	h := newHandoutEnv(t)
	mustExec(t, h.db, `UPDATE installation_state SET recovery_mode = true`)
	rec := h.ask(h.api, h.warden, "{}")
	handed(t, rec)
	if rec.Header().Get("Bronzeward-Recovery-Mode") != "true" {
		t.Errorf("the answer is not marked: %v", rec.Header())
	}
}
