package api

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/siderolabs/crypto/x509"

	"github.com/ginsys/bronzeward/internal/auth"
	"github.com/ginsys/bronzeward/internal/classify"
	"github.com/ginsys/bronzeward/internal/id"
)

// ginsys/bronzeward#1223 part C: persistence-api.md §3.3, §3.4, §10.3. The first-key route and the
// read of whether a cluster holds a key admit a service holding `author` and either key right. The
// supply then needs `first-key` where no key is stored and `key-replacement` where one is.

// eitherKeyRight is the member a refusal of a route that takes either key right carries.
var eitherKeyRight = fmt.Sprint([]any{string(auth.FirstKey), string(auth.KeyReplacement)})

// keyRightsEnv is a first-key environment with a CA and a node of the cluster that trusts it.
type keyRightsEnv struct {
	*firstKeyEnv
	ca       *x509.PEMEncodedCertificateAndKey
	endpoint string
	n        int
}

func newKeyRightsEnv(t *testing.T) *keyRightsEnv {
	t.Helper()
	f := newFirstKeyEnv(t, true)
	ca := newTalosCA(t)
	n, _ := trustingNode(t, ca)
	return &keyRightsEnv{firstKeyEnv: f, ca: ca, endpoint: n.Endpoint}
}

// author is the token of a new service holding `author` and rights.
func (e *keyRightsEnv) service(rights ...auth.Permission) string {
	e.n++
	return e.issueService(fmt.Sprintf("ci-key-%d", e.n), []auth.Role{auth.Author}, rights, auth.DefaultExpiry).Token
}

// supply is a supply of the environment's CA as tok under a key of its own.
func (e *keyRightsEnv) supply(tok string) call {
	e.n++
	return firstKeyCall(tok, fmt.Sprintf("k-fk-rights-%04d-0123456789", e.n), e.cluster, "machine-config", controlPlaneConfig(e.ca), e.endpoint)
}

// holdsNoKey fails the test where an answer holds the CA key, in PEM, in base64 or by a line of it.
func (e *keyRightsEnv) holdsNoKey(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	for _, secret := range []string{b64(e.ca.Key), string(e.ca.Key), strings.Split(string(e.ca.Key), "\n")[1]} {
		if strings.Contains(rec.Body.String(), secret) || e.logged(secret) {
			t.Fatalf("an answer or the log holds key material: %s", rec.Body)
		}
	}
}

// Each caller on a cluster with no stored key and on one with a key. A refusal names the right that
// is missing, writes nothing to the provider and records nothing.
func TestFirstKeyRights(t *testing.T) {
	for _, c := range []struct {
		caller         string
		rights         []auth.Permission // nil with human set
		human          bool
		keyless, keyed string // "" admitted; else the refusal's permission or permissions member
	}{
		{caller: "a human warden", human: true},
		{caller: "first-key", rights: []auth.Permission{auth.FirstKey}, keyed: string(auth.KeyReplacement)},
		{caller: "key-replacement", rights: []auth.Permission{auth.KeyReplacement}, keyless: string(auth.FirstKey)},
		{caller: "both rights", rights: []auth.Permission{auth.FirstKey, auth.KeyReplacement}},
		{caller: "inventory only", rights: []auth.Permission{auth.Inventory}, keyless: eitherKeyRight, keyed: eitherKeyRight},
	} {
		for _, keyed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, keyed %t", c.caller, keyed), func(t *testing.T) {
				e := newKeyRightsEnv(t)
				versions := 0
				if keyed {
					decode[firstKeyBody](t, e.do(e.api, e.supply(e.author)), http.StatusOK)
					versions = 1
				}
				tok := e.author
				if !c.human {
					tok = e.service(c.rights...)
				}
				want := c.keyless
				if keyed {
					want = c.keyed
				}
				acts, rows := firstKeyRows(t, e.firstKeyEnv)
				reads := len(e.kv.readVersions())
				rec := e.do(e.api, e.supply(tok))
				e.holdsNoKey(t, rec)
				if want == "" {
					b := decode[firstKeyBody](t, rec, http.StatusOK)
					if b.Replaced != keyed || b.CAKeyVersion.Version != versions+1 {
						t.Fatalf("answer %+v", b)
					}
					if a, r := firstKeyRows(t, e.firstKeyEnv); a != acts+1 || r != rows+1 {
						t.Fatalf("%d acts and %d rows after an admitted supply", a-acts, r-rows)
					}
					return
				}
				doc := wantProblem(t, rec, http.StatusForbidden, "forbidden")
				got := doc["permission"]
				if want == eitherKeyRight {
					got = fmt.Sprint(doc["permissions"])
					// Refused by the route: the stored key is not read for a caller with neither right.
					if n := len(e.kv.readVersions()) - reads; n != 0 {
						t.Errorf("%d provider reads for a caller with neither right", n)
					}
				}
				if got != want || doc["humanOnly"] != nil {
					t.Errorf("refusal %v; want the missing %s and no humanOnly", doc, want)
				}
				if ver, _ := e.kv.latest(e.path); ver != versions || e.kv.writes != versions {
					t.Errorf("version %d, %d writes after a refusal", ver, e.kv.writes)
				}
				if a, r := firstKeyRows(t, e.firstKeyEnv); a != acts || r != rows {
					t.Errorf("%d acts and %d rows after a refusal", a-acts, r-rows)
				}
			})
		}
	}
}

// A right never stands in for the role.
func TestFirstKeyRightsNeedTheRole(t *testing.T) {
	e := newKeyRightsEnv(t)
	viewer := e.issueService("ci-key-viewer", []auth.Role{auth.Viewer}, []auth.Permission{auth.FirstKey, auth.KeyReplacement}, auth.DefaultExpiry).Token
	doc := wantProblem(t, e.do(e.api, e.supply(viewer)), http.StatusForbidden, "forbidden")
	if doc["permission"] != nil || doc["permissions"] != nil || len(e.kv.readVersions()) != 0 || e.kv.writes != 0 {
		t.Fatalf("refusal %v, %d reads, %d writes", doc, len(e.kv.readVersions()), e.kv.writes)
	}
}

// Design §13.9's condition: a repeat of one request replays the first answer and stores nothing
// more, and a new request of a `first-key` token afterwards is refused.
func TestFirstKeyRightRepeated(t *testing.T) {
	e := newKeyRightsEnv(t)
	tok := e.service(auth.FirstKey)
	c := e.supply(tok)
	first := decode[firstKeyBody](t, e.do(e.api, c), http.StatusOK)
	if again := decode[firstKeyBody](t, e.do(e.api, c), http.StatusOK); !reflect.DeepEqual(again, first) {
		t.Fatalf("replay %+v; want %+v", again, first)
	}
	doc := wantProblem(t, e.do(e.api, e.supply(tok)), http.StatusForbidden, "forbidden")
	if doc["permission"] != string(auth.KeyReplacement) {
		t.Fatalf("a new request after success: %v", doc)
	}
	if acts, rows := firstKeyRows(t, e.firstKeyEnv); acts != 1 || rows != 1 || e.kv.writes != 1 {
		t.Fatalf("%d acts, %d rows, %d provider writes", acts, rows, e.kv.writes)
	}
}

// Two concurrent sends of a `first-key` token with different keys, both reading before either
// writes: the check-and-set lets one write, and the other is 409.
func TestFirstKeyRightConcurrentReads(t *testing.T) {
	e := newKeyRightsEnv(t)
	tok := e.service(auth.FirstKey)
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	e.kv.before = func(method, _ string) {
		if method == http.MethodPost {
			arrived <- struct{}{}
			<-release
		}
	}
	answers := make(chan *httptest.ResponseRecorder, 2)
	for _, c := range []call{e.supply(tok), e.supply(tok)} {
		go func() { answers <- e.do(e.api, c) }()
	}
	for range 2 {
		select {
		case <-arrived:
		case <-time.After(30 * time.Second):
			close(release)
			t.Fatal("two sends did not both reach their write")
		}
	}
	close(release)
	var codes []int
	for range 2 {
		rec := <-answers
		e.holdsNoKey(t, rec)
		codes = append(codes, rec.Code)
	}
	slices.Sort(codes)
	if !slices.Equal(codes, []int{http.StatusOK, http.StatusConflict}) {
		t.Fatalf("answers %v; want one 200 and one 409", codes)
	}
	if ver, _ := e.kv.latest(e.path); ver != 1 || e.kv.writes != 1 {
		t.Fatalf("version %d, %d writes", ver, e.kv.writes)
	}
	if acts, rows := firstKeyRows(t, e.firstKeyEnv); acts != 1 || rows != 1 {
		t.Fatalf("%d acts, %d rows", acts, rows)
	}
}

// A send that reads after another's write, before its act commits, sees a stored key and is refused
// for `key-replacement`. This holds for a different request and for a duplicate of the same one; a
// repeat after the commit replays the answer. One version and one act either way.
func TestFirstKeyRightReadAfterWrite(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		t.Run(fmt.Sprintf("duplicate %t", duplicate), func(t *testing.T) {
			e := newKeyRightsEnv(t)
			tok := e.service(auth.FirstKey)
			held, release := make(chan struct{}), make(chan struct{})
			slow := e.build(options{beforeCommit: func(int) error {
				close(held)
				<-release
				return nil
			}})
			first := e.supply(tok)
			second := first
			if !duplicate {
				second = e.supply(tok)
			}
			answer := make(chan *httptest.ResponseRecorder, 1)
			go func() { answer <- e.do(slow, first) }()
			select {
			case <-held:
			case <-time.After(30 * time.Second):
				t.Fatal("the first send did not reach its commit")
			}
			rec := e.do(e.api, second)
			close(release)
			won := decode[firstKeyBody](t, <-answer, http.StatusOK)
			doc := wantProblem(t, rec, http.StatusForbidden, "forbidden")
			if doc["permission"] != string(auth.KeyReplacement) {
				t.Fatalf("the later send: %v", doc)
			}
			if duplicate {
				if again := decode[firstKeyBody](t, e.do(e.api, first), http.StatusOK); !reflect.DeepEqual(again, won) {
					t.Fatalf("replay %+v; want %+v", again, won)
				}
			}
			if acts, rows := firstKeyRows(t, e.firstKeyEnv); acts != 1 || rows != 1 || e.kv.writes != 1 {
				t.Fatalf("%d acts, %d rows, %d provider writes", acts, rows, e.kv.writes)
			}
		})
	}
}

// A key stored whose act was lost stays a stored key: the `first-key` retry is refused until a
// holder of `key-replacement` (or a person, TestFirstKeyCommitFailure) supplies again.
func TestFirstKeyRightAfterLostAct(t *testing.T) {
	e := newKeyRightsEnv(t)
	first, rotate := e.service(auth.FirstKey), e.service(auth.KeyReplacement)
	broken := e.build(options{beforeCommit: func(int) error { return errors.New("write failed") }})
	c := e.supply(first)
	doc := wantProblem(t, e.do(broken, c), http.StatusInternalServerError, "internal-error")
	if detail, _ := doc["detail"].(string); !strings.Contains(detail, "may have been stored without its act") {
		t.Fatalf("the detail is %q", detail)
	}
	for _, retry := range []call{c, e.supply(first)} {
		doc = wantProblem(t, e.do(e.api, retry), http.StatusForbidden, "forbidden")
		if doc["permission"] != string(auth.KeyReplacement) {
			t.Fatalf("a first-key retry: %v", doc)
		}
	}
	if ver, _ := e.kv.latest(e.path); ver != 1 {
		t.Fatalf("version %d after refused retries", ver)
	}
	b := decode[firstKeyBody](t, e.do(e.api, e.supply(rotate)), http.StatusOK)
	if acts, rows := firstKeyRows(t, e.firstKeyEnv); !b.Replaced || b.CAKeyVersion.Version != 2 || acts != 1 || rows != 1 {
		t.Fatalf("answer %+v, %d acts, %d rows", b, acts, rows)
	}
}

// §3.4: a recovery entry that commits after the provider write makes the transaction refuse a
// request that names the epoch before it. The problem says the key may be stored and marks it, so a
// client does not read it as nothing stored.
func TestFirstKeyEpochChangeAfterStore(t *testing.T) {
	e := newKeyRightsEnv(t)
	tok := e.service(auth.FirstKey)
	named := e.supply(tok)
	named.expected = epoch(t, e.db)
	var once sync.Once
	e.kv.before = func(method, _ string) {
		if method != http.MethodPost {
			return
		}
		once.Do(func() {
			ep := id.New(id.Epoch)
			if _, err := e.db.Exec("INSERT INTO recovery_epoch (epoch, entered_at) VALUES ($1, now())", ep); err != nil {
				t.Error(err)
			}
			if _, err := e.db.Exec("UPDATE installation_state SET epoch = $1", ep); err != nil {
				t.Error(err)
			}
		})
	}
	doc := wantProblem(t, e.do(e.api, named), http.StatusPreconditionFailed, "epoch-mismatch")
	if detail, _ := doc["detail"].(string); doc["keyMayBeStored"] != true || !strings.Contains(detail, "may have been stored without its act") ||
		!strings.Contains(detail, "key-replacement") {
		t.Errorf("the problem is %v", doc)
	}
	if ver, _ := e.kv.latest(e.path); ver != 1 {
		t.Fatalf("version %d; the provider write precedes the refusal", ver)
	}
	if acts, rows := firstKeyRows(t, e.firstKeyEnv); acts != 0 || rows != 0 {
		t.Fatalf("%d acts, %d rows", acts, rows)
	}
	// The control: the same token is still served, and its next request, now a replacement it may
	// not make, is refused with no mark and no write.
	doc = wantProblem(t, e.do(e.api, e.supply(tok)), http.StatusForbidden, "forbidden")
	if doc["keyMayBeStored"] != nil || e.kv.writes != 1 {
		t.Errorf("a refusal before the store: %v, %d writes", doc, e.kv.writes)
	}
}

// §3.4: a latest version deleted in the provider reads as no key, and the check-and-set write at
// version 0 is refused because the path has versions. That is 503 with no key stored (the secrets
// set, written first, stays), not the 409
// of a lost race (TestFirstKeyRaceIsConflict is that case). `key-replacement` alone reads no key
// there and is refused for `first-key`.
func TestFirstKeyOverDeletedVersion(t *testing.T) {
	e := newKeyRightsEnv(t)
	decode[firstKeyBody](t, e.do(e.api, e.supply(e.author)), http.StatusOK)
	e.kv.destroy(e.path, 1)
	for who, tok := range map[string]string{"a human": e.author, "first-key": e.service(auth.FirstKey)} {
		rec := e.do(e.api, e.supply(tok))
		e.holdsNoKey(t, rec)
		doc := wantProblem(t, rec, http.StatusServiceUnavailable, "dependency-unavailable")
		if detail, _ := doc["detail"].(string); doc["keyMayBeStored"] != nil || !strings.Contains(detail, "no CA key was stored; the secrets set was, with no act") || strings.Contains(detail, "may have been stored") {
			t.Errorf("%s: the detail is %q", who, detail)
		}
	}
	doc := wantProblem(t, e.do(e.api, e.supply(e.service(auth.KeyReplacement))), http.StatusForbidden, "forbidden")
	if doc["permission"] != string(auth.FirstKey) {
		t.Errorf("key-replacement over a deleted version: %v", doc)
	}
	if acts, rows := firstKeyRows(t, e.firstKeyEnv); acts != 1 || rows != 1 || e.kv.writes != 1 {
		t.Fatalf("%d acts, %d rows, %d provider writes", acts, rows, e.kv.writes)
	}
}

// §3.4: where the read after a refused write at version 0 fails, nothing says another supply stored
// a key, so the answer is the same 503.
func TestFirstKeyRefusedWriteThenUnread(t *testing.T) {
	e := newKeyRightsEnv(t)
	rival := newTalosCA(t)
	e.kv.before = func(method, path string) {
		if method == http.MethodPost {
			e.kv.put(path, string(rival.Crt), string(rival.Key))
			e.kv.mu.Lock()
			e.kv.status[http.MethodGet] = http.StatusServiceUnavailable
			e.kv.mu.Unlock()
		}
	}
	doc := wantProblem(t, e.do(e.api, e.supply(e.author)), http.StatusServiceUnavailable, "dependency-unavailable")
	if detail, _ := doc["detail"].(string); !strings.Contains(detail, "nothing was stored") {
		t.Fatalf("the detail is %q", detail)
	}
	if acts, rows := firstKeyRows(t, e.firstKeyEnv); acts != 0 || rows != 0 || e.kv.writes != 0 {
		t.Fatalf("%d acts, %d rows, %d provider writes", acts, rows, e.kv.writes)
	}
}

// A stated limit, not a guard: "no key" is what the provider reads. A path whose metadata was
// removed in the provider reads as one that never held a key, so a `first-key` token writes it
// again although an act is recorded for the cluster.
func TestFirstKeyAfterRemovedMetadata(t *testing.T) {
	e := newKeyRightsEnv(t)
	tok := e.service(auth.FirstKey)
	decode[firstKeyBody](t, e.do(e.api, e.supply(tok)), http.StatusOK)
	e.kv.mu.Lock()
	delete(e.kv.versions, e.path)
	e.kv.mu.Unlock()
	if b := decode[firstKeyBody](t, e.do(e.api, e.supply(tok)), http.StatusOK); b.Replaced || b.CAKeyVersion.Version != 1 {
		t.Fatalf("answer %+v", b)
	}
}

// What the two key rights do not open: the inventory writes, import and its review, the reads of an
// import base and approval.
func TestKeyRightsOpenNothingElse(t *testing.T) {
	e := newKeyRightsEnv(t)
	tok := e.service(auth.FirstKey, auth.KeyReplacement)
	table := map[string]*route{}
	for _, rt := range routes() {
		table[rt.method+" "+rt.pattern] = rt
	}
	before := authorityState(t, e.db)
	check := func(name, member string, want any) {
		rt := table[name]
		if rt == nil {
			t.Fatalf("no route %s", name)
		}
		c := call{method: rt.method, path: path(rt.pattern), token: tok}
		if rt.mutating() || rt.readOnly {
			c.key, c.body = "k-key-rights-nothing-else-01", `{}`
		}
		if doc := wantProblem(t, e.do(e.api, c), http.StatusForbidden, "forbidden"); doc[member] != want {
			t.Errorf("%s: %v; want %s %v", name, doc, member, want)
		}
	}
	for _, name := range inventoryRoutes {
		check(name, "permission", string(auth.Inventory))
	}
	for _, name := range []string{"POST /ingestions", "GET /ingestions/{id}/review", "GET /import-base-revisions/{id}",
		"GET /import-base-revisions/{id}/document", "POST /plans/{id}/approvals", "POST /approvals", "POST /plans/{id}/apply-starts"} {
		check(name, "humanOnly", true)
	}
	wantSameState(t, e.db, before, "the refused requests")
}

// ginsys/bronzeward#1223 "Done when": one token with `author`, `inventory` and `first-key`
// discovers, records a cluster and a machine and supplies the first key. It then cannot replace the
// key, approve a plan or start an import. No route issues a token (AP S0 step 5).
func TestAutomationOnboardsToTheFirstKey(t *testing.T) {
	kv := &kvStandIn{versions: map[string][]kvVersion{}, status: map[string]int{}}
	e := newEnvWith(t, deps{ing: &fakeIngester{latest: 1}, sg: newSignerOver(t, kv)}, options{})
	tok := e.issueService("ci-onboard", []auth.Role{auth.Author}, []auth.Permission{auth.Inventory, auth.FirstKey}, auth.DefaultExpiry).Token
	ca := newTalosCA(t)
	members, _ := discoveryNode(t, ca, refusingMembers...)
	if rec := e.do(e.api, discoveryCall(tok, "machine-config", controlPlaneConfig(ca), members.Endpoint)); rec.Code != http.StatusOK {
		t.Fatalf("discovery: %d %s", rec.Code, rec.Body)
	}
	cluster := e.createCluster(e.api, tok, firstKeyClusterKey)
	decode[machineBody](t, e.do(e.api, machineCall(tok, "k-onboard-machine-0123456789", cluster, uuidA)), http.StatusCreated)
	node, _ := trustingNode(t, ca)
	supply := func(key string) *httptest.ResponseRecorder {
		return e.do(e.api, firstKeyCall(tok, key, cluster, "machine-config", controlPlaneConfig(ca), node.Endpoint))
	}
	decode[firstKeyBody](t, supply("k-onboard-first-key-0123456789"), http.StatusOK)
	if doc := wantProblem(t, supply("k-onboard-second-key-012345678"), http.StatusForbidden, "forbidden"); doc["permission"] != string(auth.KeyReplacement) {
		t.Errorf("a second supply: %v", doc)
	}
	for _, pattern := range []string{"/plans/{id}/approvals", "/plans/{id}/apply-starts", "/ingestions"} {
		rec := e.do(e.api, call{method: http.MethodPost, path: path(pattern), token: tok, key: "k-onboard-refused-0123456789", ifMatch: `"1-x"`, body: `{}`})
		wantProblem(t, rec, http.StatusForbidden, "forbidden")
	}
	if n := count(t, e.db, `SELECT count(*) FROM act WHERE via = 'api' AND principal_kind = 'service' AND role = 'author'`); n != 3 {
		t.Errorf("%d acts of the service, want the cluster, the machine and the first key", n)
	}
}

// §3.3 Presence: either key right reads whether a cluster holds a key; `inventory` and a right
// without the role do not. The body is the presence answer and nothing else. The environment has no
// signer, so the route reads no key.
func TestTalosAccessKeyRights(t *testing.T) {
	f := newTalosAccessEnv(t, true)
	held := taMeta(1, 0, map[string]any{"1": taVersion(taCreated, "", false)})
	gone := taExact(http.StatusNotFound, `{"errors":[]}`)
	if f.stub.set(held); classify.AnswerReason(classify.KV, gone) != classify.Absent {
		t.Fatal("the absent answer is not read as absent")
	}
	token := func(name string, role auth.Role, rights ...auth.Permission) string {
		return f.issueService(name, []auth.Role{role}, rights, auth.DefaultExpiry).Token
	}
	for name, tok := range map[string]string{
		"first-key":       token("ci-ta-first", auth.Author, auth.FirstKey),
		"key-replacement": token("ci-ta-replace", auth.Author, auth.KeyReplacement),
	} {
		f.stub.set(held)
		rec := f.get(tok, f.cluster)
		wantHeld(t, rec, 1, taCreated)
		if strings.Contains(rec.Body.String(), taMarker) || strings.Contains(rec.Body.String(), "PRIVATE KEY") || strings.Contains(rec.Body.String(), "access/talos-ca") {
			t.Errorf("%s: the body holds more than the presence answer: %s", name, rec.Body)
		}
		f.stub.set(gone)
		wantNotHeld(t, f.get(tok, f.cluster), reasonNeverWritten)
	}
	asked := len(f.stub.asked())
	doc := wantProblem(t, f.get(token("ci-ta-inventory", auth.Author, auth.Inventory), f.cluster), http.StatusForbidden, "forbidden")
	if fmt.Sprint(doc["permissions"]) != eitherKeyRight || doc["humanOnly"] != nil {
		t.Errorf("inventory only: %v", doc)
	}
	wantProblem(t, f.get(token("ci-ta-viewer", auth.Viewer, auth.FirstKey, auth.KeyReplacement), f.cluster), http.StatusForbidden, "forbidden")
	if n := len(f.stub.asked()); n != asked {
		t.Errorf("%d provider reads for refused callers", n-asked)
	}
}
