package api

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/talos"
	"github.com/ginsys/bronzeward/internal/talos/talostest"
)

// standInConfig is the machine configuration the stand-in node serves: one schema secret.
const standInConfig = "version: v1alpha1\nmachine:\n  type: worker\n  token: " + runToken +
	"\ncluster:\n  controlPlane:\n    endpoint: https://cp.example.test:6443\n"

var accessCreated = time.Date(2026, 10, 2, 9, 0, 0, 123456000, time.UTC)

// machineEnv is an ingestEnv whose machine (recorded by SMBIOS UUID uuidA) has a talostest
// stand-in as its Talos endpoint, reporting uuidA as Talos prints it (upper case), node ID nodeA,
// the cluster's Talos cluster ID and standInConfig, and whose provider answers the stand-in's
// talosconfig as the cluster's Talos access at version 3.
type machineEnv struct {
	*ingestEnv
	keys      *keyStore // the signer's CA, which the stand-in node trusts, and the cluster's first-key act
	keyAct    provider.CAKeyVersion
	pki       talostest.PKI
	node      *talostest.Node
	clusterID string
	endpoint  string // the endpoint last recorded for a machine, which the access event names
}

func newMachineEnv(t *testing.T) *machineEnv {
	t.Helper()
	me := &machineEnv{ingestEnv: newIngestEnv(t, options{})}
	ca := newTalosCA(t)
	me.pki, me.keys = talostest.NewPKIFromCA(t, ca), newKeyStore(t, ca)
	me.env.keys, me.d.sg = me.keys, me.keys.sg
	me.keyAct = me.keys.seed(t, me.db, me.cluster)
	me.node = talostest.Serve(t, me.pki)
	me.setEndpoint(t, me.machine, me.node.Endpoint)
	if err := me.db.QueryRow(`SELECT talos_cluster_id FROM cluster WHERE id = $1`, me.cluster).Scan(&me.clusterID); err != nil {
		t.Fatal(err)
	}
	me.node.SetSMBIOSUUID(t, strings.ToUpper(uuidA), true)
	me.node.SetNodeID(t, nodeA)
	me.node.SetClusterID(t, me.clusterID)
	me.node.SetMachineConfig(t, []byte(standInConfig))
	return me
}

func (me *machineEnv) setEndpoint(t *testing.T, machine, endpoint string) {
	t.Helper()
	if _, err := me.db.Exec(`UPDATE machine SET talos_endpoint = $2 WHERE id = $1`, machine, endpoint); err != nil {
		t.Fatal(err)
	}
	me.endpoint = endpoint
}

// nodeMachine inventories a machine of me's cluster recorded by Talos node ID id, at me's node.
func (me *machineEnv) nodeMachine(t *testing.T, id string) string {
	t.Helper()
	m := decode[machineBody](t, me.do(me.api, nodeMachineCall(me.human("h-importer"), "k-node-machine-0123", me.cluster, id)), http.StatusCreated).ID
	me.setEndpoint(t, m, me.node.Endpoint)
	return m
}

// run starts a source machine ingestion of machine and runs it to its end with o.
func (me *machineEnv) run(t *testing.T, machine string, o options) (op string, j job) {
	t.Helper()
	op, j = me.startJob(t, map[string]any{"source": "machine", "document": nil, "machine": machine})
	if j.node == nil {
		t.Fatal("the job carries no node")
	}
	me.runWith(t, o, j)
	return op, j
}

// wantAccessEvent asserts ev is the access record: the version identity and the endpoint dialled.
func (me *machineEnv) wantAccessEvent(t *testing.T, ev map[string]any) {
	t.Helper()
	// The event names the CA key version the act names and the certificate's serial and end.
	serial, _ := ev["serial"].(string)
	notAfter, err := time.Parse(time.RFC3339, fmt.Sprint(ev["notAfter"]))
	delete(ev, "serial")
	delete(ev, "notAfter")
	want := map[string]any{"type": "talos-access", "path": me.keyAct.Path, "version": float64(me.keyAct.Version),
		"createdTime": me.keyAct.CreatedTime.UTC().Format(time.RFC3339Nano), "endpoint": me.endpoint}
	if fmt.Sprint(ev) != fmt.Sprint(want) || serial == "" || err != nil || notAfter.IsZero() {
		t.Fatalf("access event %v, serial %q, notAfter %v (%v); want %v with a serial and an end", ev, serial, notAfter, err, want)
	}
}

// wantNodeFailed asserts op failed with code naming subject, its claim abandoned, no generation
// created and the draft unchanged, and its events: started, the access record when the access
// read returned a version, then failed with code and cause.
func (me *machineEnv) wantNodeFailed(t *testing.T, op, claim, etagBefore string, status int, code, cause, subject, id string,
	accessRead bool) {
	t.Helper()
	r := readOp(t, me.db, op)
	if r.state != "failed" || r.result != nil || r.owner.Valid || r.lease.Valid {
		t.Fatalf("operation %+v", r)
	}
	if r.error["type"] != "urn:bronzeward:problem:"+code || r.error["status"] != float64(status) || r.error["title"] != titles[code] ||
		r.error["instance"] != op || r.error[subject] != id {
		t.Fatalf("error %v; want %s naming %s %s", r.error, code, subject, id)
	}
	// The problem names a cause only for a machine-identity-mismatch whose cause is one of the three
	// identity field names. Any other cause, identity-read and the access causes included, stays in the
	// terminal event, so no provider or node text can reach the document through it.
	named := code == "machine-identity-mismatch" && slices.Contains([]string{"smbios-uuid", "node-id", "cluster-id"}, cause)
	if got, ok := r.error["cause"]; named && got != cause || !named && ok {
		t.Fatalf("the problem's cause is %v (present %v); want %q named %v: %v", got, ok, cause, named, r.error)
	}
	evs := events(t, me.db, op)
	want := []string{"started", "failed"}
	if accessRead {
		want = []string{"started", "talos-access", "failed"}
		me.wantAccessEvent(t, evs[1])
	}
	if !slices.Equal(eventTypes(evs), want) {
		t.Fatalf("events %v; want %v", evs, want)
	}
	if last := evs[len(evs)-1]; last["code"] != code || last["cause"] != cause {
		t.Fatalf("terminal event %v; want code %s cause %s", last, code, cause)
	}
	if st, _, payload := claimRow(t, me.db, claim); st != "abandoned" || payload {
		t.Fatalf("claim %s, payload %v", st, payload)
	}
	if calls, created := me.f.paths(); calls != 0 || len(created) != 0 {
		t.Fatalf("%d generation creates, %v", calls, created)
	}
	me.draftUnchanged(t, etagBefore)
}

// leaked reports whether any of canaries appears in op's problem and events, the responses the
// environment answered, or the log.
func (me *machineEnv) leaked(t *testing.T, op string, canaries ...string) bool {
	t.Helper()
	var texts []string
	var perr string
	if err := me.db.QueryRow(`SELECT coalesce(error::text, '') FROM operation WHERE id = $1`, op).Scan(&perr); err != nil {
		t.Fatal(err)
	}
	texts = append(texts, perr)
	for _, e := range events(t, me.db, op) {
		texts = append(texts, fmt.Sprint(e))
	}
	texts = append(texts, me.bodies...)
	me.mu.Lock()
	texts = append(texts, me.logs...)
	me.mu.Unlock()
	for _, s := range texts {
		for _, c := range canaries {
			if strings.Contains(s, c) {
				return true
			}
		}
	}
	return false
}

// keyCanaries are the forms the stand-in's client key takes in a talosconfig and in its PEM.
func (me *machineEnv) keyCanaries() []string {
	pem := string(me.keys.ca.Key) // the CA key the certificates are signed from; the client key it signs is never stored
	lines := strings.Split(pem, "\n")
	return []string{base64.StdEncoding.EncodeToString(me.keys.ca.Key), lines[1]}
}

// PA §3.3, §8: a source machine ingestion reads the cluster's Talos access, records its version
// and the endpoint dialled as an event, dials the machine's endpoint, compares the identity the
// node reports (its SMBIOS UUID in Talos's upper case against the record's lower case, and the
// cluster ID), reads the machine configuration and ingests it as a document ingestion does: the
// schema secret becomes a generation and T1 records the import base.
func TestMachineIngestion(t *testing.T) {
	me := newMachineEnv(t)
	op, j := me.run(t, me.machine, options{})
	r := readOp(t, me.db, op)
	if r.state != "succeeded" {
		t.Fatalf("operation %+v", r)
	}
	evs := events(t, me.db, op)
	if !slices.Equal(eventTypes(evs), []string{"started", "talos-access", "succeeded"}) {
		t.Fatalf("events %v", evs)
	}
	me.wantAccessEvent(t, evs[1])
	if calls, created := me.f.paths(); calls != 1 || len(created) != 1 || !generationPath.MatchString(created[0]) {
		t.Fatalf("%d generation creates, %v", calls, created)
	}
	var doc string
	if err := me.db.QueryRow(`SELECT document FROM import_base_revision WHERE machine = $1`, me.machine).Scan(&doc); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(doc, runToken) || !strings.Contains(doc, "!bwref") {
		t.Fatalf("import base document %q", doc)
	}
	// The role is read from the document at import (ginsys/bronzeward#1096): the stand-in is a worker.
	var role sql.NullString
	if err := me.db.QueryRow(`SELECT machine_role FROM import_base_revision WHERE machine = $1`, me.machine).Scan(&role); err != nil || role.String != "worker" {
		t.Fatalf("stored role %+v, %v; want worker", role, err)
	}
	if reads := me.keys.kv.readVersions(); !slices.Equal(reads, []int{me.keyAct.Version}) {
		t.Fatalf("CA key reads %v; want one, of the version the act names", reads)
	}
	if st, _, _ := claimRow(t, me.db, j.claim.ID); st != "released" {
		t.Fatalf("claim %s", st)
	}
	if me.leaked(t, op, me.keyCanaries()...) {
		t.Fatal("the talosconfig's key appears in the record or the log")
	}
}

// ginsys/bronzeward#708: a Talos v1.14 node serves document kinds that the machinery of v1.13
// does not register, and that server answered such a node with talos-access-unavailable, cause
// machine-config. The stand-in serves a configuration with two of those kinds beside the v1alpha1
// document; the ingestion reads it through nodeRead and ingest.FromTalos like any other and
// succeeds, and the import base keeps both kinds with the schema secret replaced by a reference.
func TestMachineIngestionV114Documents(t *testing.T) {
	me := newMachineEnv(t)
	me.node.SetMachineConfig(t, []byte(standInConfig+
		"---\napiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels:\n  node.example.test/pool: workers\n"+
		"---\napiVersion: v1alpha1\nkind: UnattendedInstallConfig\ninstaller: {}\nprovisioning:\n  diskSelector:\n    match: disk.dev_path == \"/dev/vda\"\n  wipe: false\n"))
	op, j := me.run(t, me.machine, options{})
	if r := readOp(t, me.db, op); r.state != "succeeded" {
		t.Fatalf("operation %+v, error %v", r, r.error)
	}
	if evs := events(t, me.db, op); !slices.Equal(eventTypes(evs), []string{"started", "talos-access", "succeeded"}) {
		t.Fatalf("events %v", evs)
	}
	var doc string
	if err := me.db.QueryRow(`SELECT document FROM import_base_revision WHERE machine = $1`, me.machine).Scan(&doc); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"kind: KubeNodeConfig", "kind: UnattendedInstallConfig"} {
		if !strings.Contains(doc, kind) {
			t.Errorf("the import base lacks %q: %q", kind, doc)
		}
	}
	if strings.Contains(doc, runToken) || !strings.Contains(doc, "!bwref") {
		t.Fatalf("import base document %q", doc)
	}
	if st, _, _ := claimRow(t, me.db, j.claim.ID); st != "released" {
		t.Fatalf("claim %s", st)
	}
}

// §3.3 controls: a machine recorded by Talos node ID whose node has no SystemInformation
// resource is accepted, and a machine recorded by SMBIOS UUID whose node reports a matching UUID
// and cluster ID but another node ID is accepted (the node ID is not its key).
func TestMachineIngestionIdentityControls(t *testing.T) {
	t.Run("node ID machine, no systeminformation", func(t *testing.T) {
		me := newMachineEnv(t)
		m := me.nodeMachine(t, nodeA)
		me.node.SetSMBIOSUUID(t, "", false)
		op, _ := me.run(t, m, options{})
		if r := readOp(t, me.db, op); r.state != "succeeded" {
			t.Fatalf("operation %+v", r)
		}
	})
	t.Run("UUID machine, another node ID", func(t *testing.T) {
		me := newMachineEnv(t)
		me.node.SetNodeID(t, "another-node-id-0123456789")
		op, _ := me.run(t, me.machine, options{})
		if r := readOp(t, me.db, op); r.state != "succeeded" {
			t.Fatalf("operation %+v", r)
		}
	})
}

// PA §3.3, §16: a node that is not the recorded machine, or whose identity read fails on an
// accepted connection, fails the ingestion 409 machine-identity-mismatch naming the machine, with
// the access record kept and nothing read kept: no generation, no draft change.
func TestMachineIdentityMismatch(t *testing.T) {
	for name, c := range map[string]struct {
		byNodeID bool
		set      func(t *testing.T, me *machineEnv)
		cause    string
	}{
		"another SMBIOS UUID": {false, func(t *testing.T, me *machineEnv) {
			me.node.SetSMBIOSUUID(t, "1C6B7D2F-3A4E-4F60-9BAC-1D2E3F4A5B6C", true)
		}, "smbios-uuid"},
		"no systeminformation for a UUID machine": {false, func(t *testing.T, me *machineEnv) {
			me.node.SetSMBIOSUUID(t, "", false)
		}, "smbios-uuid"},
		"an empty UUID for a UUID machine": {false, func(t *testing.T, me *machineEnv) {
			me.node.SetSMBIOSUUID(t, "", true)
		}, "smbios-uuid"},
		"a UUID reported for a node ID machine": {true, func(*testing.T, *machineEnv) {}, "smbios-uuid"},
		"another node ID for a node ID machine": {true, func(t *testing.T, me *machineEnv) {
			me.node.SetSMBIOSUUID(t, "", false)
			me.node.SetNodeID(t, "another-node-id-0123456789")
		}, "node-id"},
		"another cluster ID": {false, func(t *testing.T, me *machineEnv) {
			me.node.SetClusterID(t, talosClusterID("another cluster"))
		}, "cluster-id"},
		"a failing node identity read": {false, func(_ *testing.T, me *machineEnv) {
			me.node.Fail(talostest.IdentityType, codes.Internal)
		}, "identity-read"},
		"a failing systeminformation read for a node ID machine": {true, func(_ *testing.T, me *machineEnv) {
			me.node.Fail(talostest.SystemInformationType, codes.PermissionDenied)
		}, "identity-read"},
		"no cluster information": {false, func(_ *testing.T, me *machineEnv) {
			me.node.Fail(talostest.InfoType, codes.NotFound)
		}, "identity-read"},
	} {
		t.Run(name, func(t *testing.T) {
			me := newMachineEnv(t)
			m := me.machine
			if c.byNodeID {
				m = me.nodeMachine(t, nodeA)
			}
			c.set(t, me)
			before := me.currentETag(t)
			op, j := me.run(t, m, options{})
			me.wantNodeFailed(t, op, j.claim.ID, before, http.StatusConflict, "machine-identity-mismatch", c.cause, "machine", m, true)
			if me.leaked(t, op, append(me.keyCanaries(), "stand-in", runToken)...) {
				t.Fatal("the talosconfig, the node's text or the configuration appears in the record or the log")
			}
		})
	}
}

// silentEndpoint is a TCP listener that accepts and never answers: an endpoint that does not answer.
func silentEndpoint(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { close(done); l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() { <-done; c.Close() }()
		}
	}()
	return l.Addr().String()
}

// PA §3.3, §16: each cause of talos-access-unavailable fails the ingestion 503 naming the cluster
// (a provider-side cause) or the machine (a node-side one), the claim abandoned, no generation and
// the draft unchanged; the access record is kept exactly when the access read returned a version,
// and no part of the talosconfig appears in the problem, the events, the responses or the log.
func TestMachineAccessUnavailable(t *testing.T) {
	for name, c := range map[string]struct {
		set        func(t *testing.T, me *machineEnv) (canaries []string)
		cause      string
		subject    string
		accessRead bool
	}{
		"no first-key act": {func(t *testing.T, me *machineEnv) []string {
			me.noSeed = true // the refusal is proven with no act, and signer() seeds none
			dropFirstKeyActs(t, me.db, me.cluster)
			return nil
		}, "absent", "cluster", false},
		"the version the act names is gone": {func(_ *testing.T, me *machineEnv) []string {
			me.keys.kv.destroy(me.keyAct.Path, me.keyAct.Version)
			return nil
		}, "version-gone", "cluster", false},
		"the version the act names was written again": {func(_ *testing.T, me *machineEnv) []string {
			me.keys.kv.mu.Lock()
			defer me.keys.kv.mu.Unlock()
			me.keys.kv.versions[me.keyAct.Path][0].created = me.keyAct.CreatedTime.Add(time.Hour)
			return nil
		}, "version-changed", "cluster", false},
		"read denied": {func(_ *testing.T, me *machineEnv) []string {
			me.keys.kv.mu.Lock()
			defer me.keys.kv.mu.Unlock()
			me.keys.kv.status["GET"] = http.StatusForbidden
			return nil
		}, "denied", "cluster", false},
		"provider sealed or partitioned": {func(_ *testing.T, me *machineEnv) []string {
			me.keys.kv.mu.Lock()
			defer me.keys.kv.mu.Unlock()
			me.keys.kv.status["GET"] = http.StatusServiceUnavailable
			return nil
		}, "provider-unavailable", "cluster", false},
		"malformed provider answer": {func(_ *testing.T, me *machineEnv) []string {
			me.keys.kv.mu.Lock()
			defer me.keys.kv.mu.Unlock()
			me.keys.kv.garble = true
			return nil
		}, "malformed", "cluster", false},
		"a CA key that cannot sign": {func(_ *testing.T, me *machineEnv) []string {
			me.keys.kv.mu.Lock()
			defer me.keys.kv.mu.Unlock()
			me.keys.kv.versions[me.keyAct.Path][0].key = "not-a-key-CANARY"
			return []string{"not-a-key-CANARY"}
		}, "sign", "cluster", false},
		"a certificate Talos refuses": {func(t *testing.T, me *machineEnv) []string {
			other := newTalosCA(t) // the node trusts another CA than the one the signer holds
			me.keys.kv.mu.Lock()
			defer me.keys.kv.mu.Unlock()
			me.keys.kv.versions[me.keyAct.Path][0].ca, me.keys.kv.versions[me.keyAct.Path][0].key = string(other.Crt), string(other.Key)
			return []string{base64.StdEncoding.EncodeToString(other.Key)}
		}, "node-unreachable", "machine", true},
		"an endpoint that does not answer": {func(t *testing.T, me *machineEnv) []string {
			me.setEndpoint(t, me.machine, silentEndpoint(t))
			return nil
		}, "node-unreachable", "machine", true},
		"a configuration read refused": {func(_ *testing.T, me *machineEnv) []string {
			me.node.Fail(talostest.MachineConfigType, codes.PermissionDenied)
			return []string{runToken}
		}, "machine-config", "machine", true},
		// The identity read answered, then the node stopped answering: the identity read's own
		// cause, as the observation loop gives it (observe.go).
		"a configuration read the node does not answer": {func(_ *testing.T, me *machineEnv) []string {
			me.node.Fail(talostest.MachineConfigType, codes.Unavailable)
			return []string{runToken}
		}, "node-unreachable", "machine", true},
		// The node answered with a configuration the client's machinery cannot decode; the
		// decoder quotes the rejected document, which is a secret, and no byte of it may leave.
		"a configuration the client cannot decode": {func(t *testing.T, me *machineEnv) []string {
			me.node.SetUndecodableMachineConfig(t, []byte("version: v1alpha1\nmachine:\n  unknownField: UPSTRM\n"))
			return []string{"UPSTRM", "unknownField"}
		}, "machine-config-undecodable", "machine", true},
	} {
		t.Run(name, func(t *testing.T) {
			me := newMachineEnv(t)
			canaries := append(c.set(t, me), me.keyCanaries()...)
			before := me.currentETag(t)
			op, j := me.startJob(t, map[string]any{"source": "machine", "document": nil})
			me.runWith(t, options{nodeTimeout: 500 * time.Millisecond}, j)
			id := me.cluster
			if c.subject == "machine" {
				id = me.machine
			}
			me.wantNodeFailed(t, op, j.claim.ID, before, http.StatusServiceUnavailable, "talos-access-unavailable", c.cause,
				c.subject, id, c.accessRead)
			if me.leaked(t, op, canaries...) {
				t.Fatal("the talosconfig or a read value appears in the record or the log")
			}
			if d, _ := readOp(t, me.db, op).error["detail"].(string); strings.Contains(d, "Talos library cannot load its configuration; repair it with talosctl") !=
				(c.cause == "machine-config-undecodable") {
				t.Fatalf("the refusal's words for a configuration that cannot be loaded: %q", d)
			}
			if c.cause == "absent" {
				// No act: the refusal names the remedy, and nothing creates the act.
				if d, _ := readOp(t, me.db, op).error["detail"].(string); !strings.Contains(d, "first-keys") {
					t.Fatalf("the refusal does not name the first-keys route: %q", d)
				}
				if n := count(t, me.db, `SELECT count(*) FROM first_key_act`); n != 0 {
					t.Fatalf("%d first-key acts after a refused ingestion; want none", n)
				}
			}
		})
	}
}

// §16's pass-through control: a dial whose error quotes the talosconfig is reported by its cause
// alone, and under quoteErrors, which logs the error text, the same scan catches the key, so the
// scan above can fail.
func TestMachineAccessErrorTextControl(t *testing.T) {
	for _, quote := range []bool{false, true} {
		t.Run(fmt.Sprint("quoteErrors=", quote), func(t *testing.T) {
			me := newMachineEnv(t)
			var signedKey string // the key this ingestion's certificate was signed with
			quoting := func(_ context.Context, tc []byte, _ string) (talos.Reader, error) {
				signedKey = clientKey(tc)
				return nil, errors.New("talos: cannot parse " + string(tc))
			}
			op, j := me.startJob(t, map[string]any{"source": "machine", "document": nil})
			me.runWith(t, options{dial: quoting, quoteErrors: quote}, j)
			if r := readOp(t, me.db, op); r.state != "failed" || signedKey == "" {
				t.Fatalf("operation %+v, client key %q", r, signedKey)
			}
			if got := me.leaked(t, op, append(me.keyCanaries(), signedKey)...); got != quote {
				t.Fatalf("leaked %v with quoteErrors %v", got, quote)
			}
		})
	}
	// ginsys/bronzeward#715: a node that answers with a configuration the client cannot decode is
	// reported by its cause alone. Through the real reader, no part of the document or of the
	// decoder's text is in the record, the responses or the log, even under quoteErrors, which logs
	// the error text. The control: a reader whose error does quote the canary is caught by the same
	// scan under quoteErrors and by nothing without it, so the scan can fail.
	canaries := []string{"UPSTRM", "unknownField"}
	undecodable := []byte("version: v1alpha1\nmachine:\n  unknownField: UPSTRM\n")
	for name, quotes := range map[string]bool{"the real reader": false, "a reader that quotes the document": true} {
		for _, quote := range []bool{false, true} {
			t.Run(fmt.Sprint("undecodable/", name, "/quoteErrors=", quote), func(t *testing.T) {
				me := newMachineEnv(t)
				me.node.SetUndecodableMachineConfig(t, undecodable)
				o := options{quoteErrors: quote, nodeTimeout: 500 * time.Millisecond}
				if quotes {
					o.dial = func(ctx context.Context, tc []byte, endpoint string) (talos.Reader, error) {
						r, err := talos.Dial(ctx, tc, endpoint)
						if err != nil {
							return nil, err
						}
						return quotingReader{r}, nil
					}
				}
				op, j := me.startJob(t, map[string]any{"source": "machine", "document": nil})
				me.runWith(t, o, j)
				evs := events(t, me.db, op)
				if r := readOp(t, me.db, op); r.state != "failed" || evs[len(evs)-1]["cause"] != "machine-config-undecodable" {
					t.Fatalf("operation %+v, events %v; want failed with machine-config-undecodable", r, evs)
				}
				if got := me.leaked(t, op, canaries...); got != (quotes && quote) {
					t.Fatalf("leaked %v with quoteErrors %v and reader quoting %v", got, quote, quotes)
				}
			})
		}
	}
}

// quotingReader is a reader whose configuration read fails as the machinery's decoder does: with
// the rejected document in the error text.
type quotingReader struct{ talos.Reader }

func (quotingReader) MachineConfig(context.Context) (talos.Config, error) {
	return talos.Config{}, fmt.Errorf("%w: unknownField: UPSTRM", talos.ErrUndecodable)
}

// §5.1: the access event commits under the claim's full fence, so a run whose claim lapsed (its
// lease, here, before the heartbeat noticed) records nothing and never dials the node: the
// operation keeps only its start, and the claim stays for the sweep.
func TestMachineAccessEventFencedByTheClaim(t *testing.T) {
	me := newMachineEnv(t)
	op, j := me.startJob(t, map[string]any{"source": "machine", "document": nil})
	mustExec(t, me.db, `UPDATE staging_claim SET lease_until = now() - interval '1 second' WHERE id = $1`, j.claim.ID)
	me.runWith(t, options{}, j)
	if evs := events(t, me.db, op); !slices.Equal(eventTypes(evs), []string{"started"}) {
		t.Fatalf("events %v", evs)
	}
	if seen := me.node.Seen(); len(seen) != 0 {
		t.Fatalf("%d node requests after the claim lapsed", len(seen))
	}
	if st, _, _ := claimRow(t, me.db, j.claim.ID); st != "held" {
		t.Fatalf("claim %s", st)
	}
	if calls, _ := me.f.paths(); calls != 0 {
		t.Fatalf("%d generation creates", calls)
	}
}

// A dial that fails because the run was cancelled (a shutdown) stops the run without an outcome:
// the claim stays held for its next owner, not abandoned as talos-access-unavailable.
func TestMachineDialCancelledStops(t *testing.T) {
	me := newMachineEnv(t)
	op, j := me.startJob(t, map[string]any{"source": "machine", "document": nil})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cancelling := func(ctx context.Context, _ []byte, _ string) (talos.Reader, error) {
		cancel()
		<-ctx.Done()
		return nil, ctx.Err()
	}
	me.build(options{dial: cancelling}).runIngest(ctx, j)
	if r := readOp(t, me.db, op); r.state != "running" || r.error != nil {
		t.Fatalf("operation %+v", r)
	}
	if evs := events(t, me.db, op); !slices.Equal(eventTypes(evs), []string{"started", "talos-access"}) {
		t.Fatalf("events %v", evs)
	}
	if st, _, _ := claimRow(t, me.db, j.claim.ID); st != "held" {
		t.Fatalf("claim %s", st)
	}
}
