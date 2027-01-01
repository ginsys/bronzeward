package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/fixtures/oidc/issuer"
	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/config"
	"github.com/ginsys/bronzeward/internal/dbtest"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/migrate"
	"github.com/ginsys/bronzeward/internal/provider"
)

// env is one test's database, fixture issuer and API. robot is the automation identity of AP §2:
// author and publisher, h-all responsible.
type env struct {
	t       *testing.T
	db      *sql.DB
	iss     *issuer.Issuer
	cfg     config.Auth
	api     *API
	d       deps
	robot   string // its bearer token
	robotID string
	mu      sync.Mutex
	logs    []string
	keys    *keyStore // the signer's CA key store, made on first use or by a test that has a node trust its CA
	keyMu   sync.Mutex
	seeded  map[string]bool // the clusters signer() has seeded an act for
	noSeed  bool            // signer() seeds no act: the environment starts with none
}

// signer is the signer an API with an executor signs its observations' certificates through: e's
// keyStore, made on first use, with a first-key act and CA key version seeded once for each cluster
// when first seen. It never seeds a cluster again, so a test that removes an act, or a version, to
// prove a refusal keeps it removed; a test that needs a cluster never seeded sets noSeed first
// (the refusal tests that start with no act at all).
func (e *env) signer() *provider.Signer {
	e.t.Helper()
	e.keyMu.Lock()
	defer e.keyMu.Unlock()
	if e.keys == nil {
		e.keys = newKeyStore(e.t, newTalosCA(e.t))
	}
	if e.noSeed {
		return e.keys.sg
	}
	if e.seeded == nil {
		e.seeded = map[string]bool{}
	}
	rows, err := e.db.Query(`SELECT id FROM cluster`)
	if err != nil {
		e.t.Fatal(err)
	}
	var clusters []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			e.t.Fatal(err)
		}
		clusters = append(clusters, c)
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	rows.Close()
	for _, c := range clusters {
		if !e.seeded[c] {
			e.seeded[c] = true
			e.keys.seed(e.t, e.db, c)
		}
	}
	return e.keys.sg
}

func newEnv(t *testing.T, o options) *env {
	t.Helper()
	return newEnvWith(t, deps{}, o)
}

// newEnvWith is newEnv with ingestion's dependencies.
func newEnvWith(t *testing.T, d deps, o options) *env {
	t.Helper()
	e := &env{t: t, db: testDB(t), d: d, seeded: map[string]bool{}}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	key, err := issuer.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	if e.iss, err = issuer.New("http://"+l.Addr().String(), "bronzeward", key); err != nil {
		t.Fatal(err)
	}
	srv := &httptest.Server{Listener: l, Config: &http.Server{Handler: e.iss.Handler()}}
	srv.Start()
	t.Cleanup(srv.Close)
	e.cfg = testAuth(e.iss.URL)
	tok, err := auth.NewStore(e.db, e.cfg).Issue(t.Context(), "ci", []auth.Role{auth.Author, auth.Publisher}, nil, auth.DefaultExpiry, "h-all", "h-all")
	if err != nil {
		t.Fatal(err)
	}
	e.robot, e.robotID = tok.Token, tok.Identity
	e.api = e.build(o)
	return e
}

// build returns an API over e's database and issuer, as serve builds it, with test options.
func (e *env) build(o options) *API {
	return e.buildWith(e.d, o)
}

// buildWith is build with other ingestion dependencies: another process over the same database.
func (e *env) buildWith(d deps, o options) *API {
	if o.logf == nil {
		o.logf = e.logf
	}
	if d.exe != nil && d.sg == nil {
		d.sg = e.signer()
	}
	if d.exec.MaxTransportDeadline == 0 {
		d.exec = testExecution()
	}
	return newAPI(e.db, auth.NewVerifier(e.cfg, e.db, auth.Discover(e.cfg.OIDC)), e.cfg, d, o)
}

func (e *env) logf(format string, args ...any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.logs = append(e.logs, fmt.Sprintf(format, args...))
}

func (e *env) logged(sub string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, l := range e.logs {
		if strings.Contains(l, sub) {
			return true
		}
	}
	return false
}

// human returns a valid access token for one of issuer.Humans.
func (e *env) human(name string) string {
	e.t.Helper()
	tok, err := e.iss.Mint(name, "", time.Now())
	if err != nil {
		fatalf(e.t, "%v", err)
	}
	return tok
}

// call is one request; path is a full path (prefix + … or path(…)).
type call struct {
	method, path, token, key, ifMatch, body string
	expected                                string // Bronzeward-Expected-Epoch
	// expectedValues, when set, are sent as Bronzeward-Expected-Epoch headers instead of expected,
	// so a test can send an empty one or several.
	expectedValues []string
}

func (e *env) do(h http.Handler, c call) *httptest.ResponseRecorder {
	var body io.Reader
	if c.body != "" {
		body = strings.NewReader(c.body)
	}
	r := httptest.NewRequest(c.method, c.path, body)
	if c.token != "" {
		r.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.key != "" {
		r.Header.Set("Idempotency-Key", c.key)
	}
	if c.ifMatch != "" {
		r.Header.Set("If-Match", c.ifMatch)
	}
	if c.expected != "" {
		r.Header.Set(expectedEpochHeader, c.expected)
	}
	for _, v := range c.expectedValues {
		r.Header.Add(expectedEpochHeader, v)
	}
	if c.body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	checkAnswerHeaders(e.t, rec)
	checkResponse(e.t, r, c.body, rec)
	return rec
}

// handedFile is the answer member that holds a handed-out file.
var handedFile = regexp.MustCompile(`"(talosconfig|kubeconfig)"\s*:`)

// printable is rec's body for a failure message. A handed-out talosconfig or kubeconfig holds a
// private key and is not printed.
func printable(rec *httptest.ResponseRecorder) string {
	if b := rec.Body.String(); !handedFile.MatchString(b) {
		return b
	}
	return "(withheld: it holds a private key)"
}

// problem decodes rec's problem document and returns its code, failing the test if rec is not one.
func problem(t *testing.T, rec *httptest.ResponseRecorder) (code string, doc map[string]any) {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		fatalf(t, "status %d, Content-Type %q, body %s: not a problem", rec.Code, ct, printable(rec))
		return "", nil
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		fatalf(t, "%v", err)
		return "", nil
	}
	typ, _ := doc["type"].(string)
	instance, _ := doc["instance"].(string)
	code, ok := strings.CutPrefix(typ, "urn:bronzeward:problem:")
	if !ok || doc["status"] != float64(rec.Code) || !strings.HasPrefix(instance, "req_") {
		fatalf(t, "malformed problem %s", printable(rec))
		return "", nil
	}
	return code, doc
}

func wantProblem(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) map[string]any {
	t.Helper()
	got, doc := problem(t, rec)
	if rec.Code != status || got != code {
		fatalf(t, "got %d %s (%s); want %d %s", rec.Code, got, printable(rec), status, code)
		return nil
	}
	return doc
}

// testDB is the database newEnvWith opens: a fresh, migrated one, except while the e2e seed tests
// point it at another, so that the helpers every API test uses write the records the browser cases
// read (e2eseed_test.go). Only a test that does not run in parallel may set it.
//
// It is the slowest package of CI's go-db job (ginsys/bronzeward#1843). To keep a new test cheap, take
// its generated Talos configuration from generatedConfig or shapeBase, or give generate.NewInput the
// bundle of testSecrets: for a contract after v1.6, a bundle of Talos's own makes an RSA 4096 key each
// time. And call t.Parallel, unless the test sets testDB or needs something the process or the host
// has only once, such as a listener on a fixed address (discover_test.go).
var testDB = migrated

// schema is the database every test copies: the binary's schema, applied once per test process
// (about half a second of DDL, against a few tens of milliseconds for a copy). Install is not part
// of it, so each copy mints its own epoch and installation time.
var schema struct {
	sync.Mutex
	tp *dbtest.Template
}

// TestMain drops the schema template after the last test. A run that dies leaves it to the server.
func TestMain(m *testing.M) {
	code := m.Run()
	schema.Lock()
	if schema.tp != nil {
		schema.tp.Drop()
	}
	schema.Unlock()
	os.Exit(code)
}

func schemaTemplate(t *testing.T) *dbtest.Template {
	t.Helper()
	schema.Lock()
	defer schema.Unlock()
	if schema.tp == nil {
		schema.tp = dbtest.NewTemplate(t, func(ctx context.Context, db *sql.DB) error {
			ms, err := migrate.Embedded()
			if err != nil {
				return err
			}
			_, err = migrate.Apply(ctx, db, ms)
			return err
		})
	}
	return schema.tp
}

// migrated returns a fresh database at the binary's schema, installed.
func migrated(t *testing.T) *sql.DB {
	t.Helper()
	db, _ := schemaTemplate(t).New(t)
	if _, _, err := migrate.Install(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	return db
}

// testAuth is examples/bronzeward.yaml's auth block with issuerURL.
func testAuth(issuerURL string) config.Auth {
	return config.Auth{
		OIDC: config.OIDC{Issuer: issuerURL, Audience: "bronzeward", GroupsClaim: "groups", MaxTokenLifetime: 15 * time.Minute},
		Roles: config.Roles{
			Viewer: wholeInstallation("bw-viewers"), Author: wholeInstallation("bw-authors"), Publisher: wholeInstallation("bw-publishers"),
			Warden: wholeInstallation("bw-approvers"), Admin: wholeInstallation("bw-recovery"),
		},
	}
}

// wholeInstallation maps each group to a role on the whole installation.
func wholeInstallation(groups ...string) []config.RoleEntry {
	out := make([]config.RoleEntry, len(groups))
	for i, g := range groups {
		out[i] = config.RoleEntry{Group: g, Installation: true}
	}
	return out
}

// fataler is what fatalf needs of a *testing.T, so a test can pass a recording stand-in.
type fataler interface {
	Helper()
	Fatalf(format string, args ...any)
	Errorf(format string, args ...any)
}

// onTestGoroutine reports whether the caller runs on a test's own goroutine: only that stack has a
// testing.tRunner frame, at its bottom. runtime.Stack cuts the bottom first when the buffer is short, so
// the buffer grows until the whole stack fits.
func onTestGoroutine() bool {
	buf := make([]byte, 4096)
	for {
		n := runtime.Stack(buf, false)
		if n < len(buf) {
			return bytes.Contains(buf[:n], []byte("testing.tRunner("))
		}
		buf = make([]byte, 2*len(buf))
	}
}

// fatalf is t.Fatalf for a helper that a hook may call: a hook runs on the goroutine of the executor, the
// runner or the adopter, where t.FailNow marks the test finished from the wrong goroutine and ends that
// goroutine, so the loop under test stops and the test waits for a timeout. Off the test's goroutine it
// reports with t.Errorf and returns, and the caller gets the zero value of whatever it was reading.
func fatalf(t fataler, format string, args ...any) {
	t.Helper()
	if onTestGoroutine() {
		t.Fatalf(format, args...)
		return
	}
	t.Errorf(format, args...)
}

func count(t *testing.T, db *sql.DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		fatalf(t, "%v", err)
	}
	return n
}

// execer is a *sql.DB or a *sql.Tx.
type execer interface {
	Exec(string, ...any) (sql.Result, error)
}

func mustExec(t *testing.T, db execer, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		fatalf(t, "%s: %v", q, err)
	}
}

// storeImportBase writes import base revision ibr of machine, of the text 'machine: {}', declaring
// registry/pass as kind with encoding (nil for none) at version 1 in generation, in one
// transaction: a revision's rows are written with it (refuse_late_revision_row).
func storeImportBase(t *testing.T, db *sql.DB, ibr, machine, kind string, encoding any, generation string) {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	mustExec(t, tx, `INSERT INTO import_base_revision (id, machine, document, embedded, baseline_ciphertext, baseline_digest,
		baseline_digest_key, configuration_digest, created_at, author) VALUES ($1, $2, 'machine: {}', '[]', '\x01', $3, 'transit/baseline-digest:1', $3, now(),
		(SELECT min(id) FROM principal))`,
		ibr, machine, make([]byte, 32))
	mustExec(t, tx, `INSERT INTO import_base_reference (revision, name, kind, version, encoding, generation)
		VALUES ($1, 'registry/pass', $2, 1, $3, $4)`, ibr, kind, encoding, generation)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

// newEpoch records a new current epoch, as a recovery-mode entry does (§12.1).
func newEpoch(t *testing.T, db *sql.DB) string {
	t.Helper()
	ep := id.New(id.Epoch)
	mustExec(t, db, "INSERT INTO recovery_epoch (epoch, entered_at) VALUES ($1, now())", ep)
	mustExec(t, db, "UPDATE installation_state SET epoch = $1", ep)
	return ep
}

// lapse is newEpoch over a database an earlier version entered recovery in, as migration 0002 leaves
// it: the epoch before is lapsed, and its grants, tokens and rules stay ended.
func lapse(t *testing.T, db *sql.DB) string {
	t.Helper()
	before := epoch(t, db)
	ep := newEpoch(t, db)
	mustExec(t, db, "INSERT INTO lapsed_epoch (epoch) VALUES ($1)", before)
	return ep
}

func epoch(t *testing.T, db *sql.DB) string {
	t.Helper()
	var ep string
	if err := db.QueryRow("SELECT epoch FROM installation_state").Scan(&ep); err != nil {
		fatalf(t, "%v", err)
	}
	return ep
}

// Well-formed identifiers whose records need not exist (AP S0 step 4).
var (
	drf, pln, apr = id.New(id.Draft), id.New(id.Plan), id.New(id.Approval)
	mch, op, att  = id.New(id.Machine), id.New(id.Operation), id.New(id.Attempt)
	ing           = id.New(id.Ingestion)
)

// path fills a route pattern's wildcards with well-formed identifiers or names.
func path(pattern string) string {
	r := strings.NewReplacer("{id}", drf, "{name}", "base", "{machine}", mch, "{m}", mch, "{attempt}", att)
	switch {
	case strings.HasPrefix(pattern, "/plans/"):
		r = strings.NewReplacer("{id}", pln)
	case strings.HasPrefix(pattern, "/approvals/"):
		r = strings.NewReplacer("{id}", apr)
	case strings.HasPrefix(pattern, "/machines/"):
		r = strings.NewReplacer("{id}", mch)
	case strings.HasPrefix(pattern, "/operations/"):
		r = strings.NewReplacer("{id}", op, "{attempt}", att)
	case strings.HasPrefix(pattern, "/ingestions/"):
		r = strings.NewReplacer("{id}", ing)
	}
	return prefix + r.Replace(pattern)
}
