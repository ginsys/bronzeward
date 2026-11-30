package api

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/staging"
	"github.com/ginsys/bronzeward/internal/talos"
	"github.com/ginsys/bronzeward/internal/talos/talostest"
)

// fakeExecutor answers the executor identity's artifact decryption; the certificates a use needs are
// signed from the real signer over a kvStandIn, never read from here.
type fakeExecutor struct {
	mu sync.Mutex
	// artifact is the plaintext DecryptArtifact answers, under the key keyName (artifactKeyName if
	// empty); decryptErr, when set, is its failure; decrypts counts its calls; onDecrypt, when set,
	// runs at each call before it answers.
	artifact   []byte
	keyName    string
	decryptErr error
	decrypts   int
	onDecrypt  func()
}

// artifactKeyName is the artifact key the fixtures' releases are encrypted under.
const artifactKeyName = "bw-artifact"

func (x *fakeExecutor) DecryptArtifact(_ context.Context, _ provider.Ciphertext, _ int) (provider.Artifact, error) {
	x.mu.Lock()
	hook := x.onDecrypt
	x.mu.Unlock()
	if hook != nil {
		hook()
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.decrypts++
	if x.decryptErr != nil {
		return provider.Artifact{}, x.decryptErr
	}
	return provider.NewArtifact(x.artifact), nil
}

func (x *fakeExecutor) ArtifactKey() string { return cmp.Or(x.keyName, artifactKeyName) }

// observer is an API over e's database whose executor is x, owning under the current epoch.
func observer(t *testing.T, e *env, x Executor, o options) *API {
	t.Helper()
	d := e.d
	d.exe = x
	d.owner = staging.Owner{ID: "a/1/" + rand.Text(), Epoch: epoch(t, e.db)}
	return e.buildWith(d, o)
}

// unsignedObserver is observer for a process with no signer: every use's certificate is refused as
// provider-unavailable, so a read it starts records its cause and reaches no node.
func unsignedObserver(t *testing.T, e *env, o options) *API {
	t.Helper()
	d := e.d
	d.exe, d.sg = &fakeExecutor{}, nil
	d.owner = staging.Owner{ID: "a/1/" + rand.Text(), Epoch: epoch(t, e.db)}
	return e.buildWith(d, o)
}

// obsEnv is a machineEnv whose machine has an assignment, observed through an executor that
// answers the stand-in's talosconfig at version 3.
type obsEnv struct {
	*machineEnv
	x    *fakeExecutor
	head string // the machine's assignment head revision
}

func newObsEnv(t *testing.T) *obsEnv {
	t.Helper()
	oe := &obsEnv{machineEnv: newMachineEnv(t)}
	oe.x = &fakeExecutor{}
	author := id.New(id.Principal)
	mustExec(t, oe.db, `INSERT INTO principal (id, kind, iss, sub, created_at) VALUES ($1, 'human', 'https://idp.test', 'obs', now())`, author)
	oe.head = id.New(id.AssignmentRevision)
	mustExec(t, oe.db, `INSERT INTO assignment_revision (id, cluster, machine, author, created_at) VALUES ($1, $2, $3, $4, now())`,
		oe.head, oe.cluster, oe.machine, author)
	mustExec(t, oe.db, `INSERT INTO assignment (id, cluster, machine, head_revision_id, head_revision, etag_token, created_at)
		VALUES ($1, $2, $3, $4, 1, 'm3oxmlfh6phr7aigshdydcb4ji', now())`, id.New(id.Assignment), oe.cluster, oe.machine, oe.head)
	return oe
}

// obsRow is one observation row and its start, as stored.
type obsRow struct {
	id                                     string
	basis, revision                        int64
	purpose, endpoint, controller          string
	plan, operation                        sql.NullString
	accessPath, accessCreated              sql.NullString
	accessVersion                          sql.NullInt64
	smbios, nodeID, clusterID, assignment  sql.NullString
	runningVersion, resourceVersion        sql.NullString
	digest                                 []byte
	health                                 sql.NullString
	unread                                 map[string]map[string]string
	startKind, obsKind                     string
	startEntry, obsEntry                   map[string]any
	startEpoch, obsEpoch, installationEpoc string
}

// readObs reads machine's only observation, its start and both timeline entries.
func readObs(t *testing.T, db *sql.DB, machine string) obsRow {
	t.Helper()
	var r obsRow
	var unread, startEntry, obsEntry []byte
	err := db.QueryRow(`SELECT o.id, o.basis, o.revision, s.purpose, s.endpoint, s.controller, s.plan, s.operation,
			o.access_path, o.access_created, o.access_version,
			o.smbios_uuid::text, o.talos_node_id, o.talos_cluster_id, o.assignment_evidence, o.running_version, o.resource_version,
			o.configuration_digest, o.health::text, o.unread, se.kind, oe.kind, se.entry, oe.entry, se.epoch, oe.epoch, i.epoch
		FROM observation o JOIN observation_start s ON s.machine = o.machine AND s.revision = o.basis
		JOIN machine_event se ON se.machine = o.machine AND se.revision = o.basis
		JOIN machine_event oe ON oe.machine = o.machine AND oe.revision = o.revision, installation_state i
		WHERE o.machine = $1`, machine).Scan(&r.id, &r.basis, &r.revision, &r.purpose, &r.endpoint, &r.controller, &r.plan, &r.operation,
		&r.accessPath, &r.accessCreated, &r.accessVersion, &r.smbios, &r.nodeID, &r.clusterID, &r.assignment, &r.runningVersion,
		&r.resourceVersion, &r.digest, &r.health, &unread, &r.startKind, &r.obsKind, &startEntry, &obsEntry, &r.startEpoch, &r.obsEpoch,
		&r.installationEpoc)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range []struct {
		b []byte
		v any
	}{{unread, &r.unread}, {startEntry, &r.startEntry}, {obsEntry, &r.obsEntry}} {
		if err := json.Unmarshal(j.b, j.v); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

// unreadAll is the unread object of an observation that read no node value for cause, with the
// access read when accessRead: every node value then carries the cause, and assignment evidence
// too when the access read failed.
func unreadAll(cause string, accessRead bool) map[string]map[string]string {
	u := map[string]map[string]string{"health": {"cause": "none-bound"}}
	names := []string{"identity", "runningVersion", "configuration"}
	if !accessRead {
		names = append(names, "assignmentEvidence")
	}
	for _, n := range names {
		u[n] = map[string]string{"code": "talos-access-unavailable", "cause": cause}
	}
	return u
}

// stored is every text the observations of machine left in the database and the log.
func (oe *obsEnv) stored(t *testing.T) []string {
	t.Helper()
	rows, err := oe.db.Query(`SELECT row_to_json(o)::text FROM observation o WHERE machine = $1
		UNION ALL SELECT row_to_json(s)::text FROM observation_start s WHERE machine = $1
		UNION ALL SELECT row_to_json(e)::text FROM machine_event e WHERE machine = $1`, oe.machine)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	oe.mu.Lock()
	defer oe.mu.Unlock()
	return append(out, oe.logs...)
}

// leaks reports whether any of the talosconfig's key, the configuration's schema secret or an extra
// canary is in the database's observation records or the log.
func (oe *obsEnv) leaks(t *testing.T, extra ...string) bool {
	t.Helper()
	canaries := append(append(oe.keyCanaries(), runToken), extra...)
	for _, s := range oe.stored(t) {
		for _, c := range canaries {
			if strings.Contains(s, c) {
				return true
			}
		}
	}
	return false
}

// ER §4.1, PA §3.3: a drift observation records its start (purpose, no plan, the machine's current
// endpoint, the controller) as one timeline entry before the read, then what the read returned
// as the next: the access version, the identity as reported, the assignment head it was taken
// under, the running version, the configuration's digest and resource version, and health unread
// as none bound. Neither the talosconfig nor the configuration is stored or logged, and no request
// carries node metadata.
func TestObserveDrift(t *testing.T) {
	t.Parallel()
	oe := newObsEnv(t)
	a := observer(t, oe.env, oe.x, options{})
	var before int64
	if err := oe.db.QueryRow(`SELECT revision_counter FROM machine WHERE id = $1`, oe.machine).Scan(&before); err != nil {
		t.Fatal(err)
	}
	got, err := a.observe(t.Context(), oe.machine, observeFor{purpose: "drift"})
	if err != nil {
		t.Fatal(err)
	}
	r := readObs(t, oe.db, oe.machine)
	want := talos.ConfigurationDigest([]byte(standInConfig))
	if r.id != got.ID || id.MustHave(r.id, id.Observation) != nil || r.basis != before+1 || r.revision != before+2 ||
		got.Basis != r.basis || got.Revision != r.revision {
		t.Fatalf("observation %s at %d/%d (returned %+v); counter was %d", r.id, r.basis, r.revision, got, before)
	}
	if r.purpose != "drift" || r.plan.Valid || r.operation.Valid || r.endpoint != oe.node.Endpoint || r.controller != a.d.owner.ID {
		t.Fatalf("start %+v", r)
	}
	if r.startKind != "observation-started" || r.obsKind != "observation" || r.startEpoch != r.installationEpoc ||
		r.obsEpoch != r.installationEpoc {
		t.Fatalf("entries %s %s under %s, %s (installation %s)", r.startKind, r.obsKind, r.startEpoch, r.obsEpoch, r.installationEpoc)
	}
	if fmt.Sprint(r.startEntry) != fmt.Sprint(map[string]any{"purpose": "drift", "plan": nil, "operation": nil,
		"endpoint": oe.node.Endpoint, "controller": a.d.owner.ID}) {
		t.Fatalf("start entry %v", r.startEntry)
	}
	if fmt.Sprint(r.obsEntry) != fmt.Sprint(map[string]any{"observation": r.id, "purpose": "drift", "basis": float64(r.basis)}) {
		t.Fatalf("observation entry %v", r.obsEntry)
	}
	if !recordedFrom(t, oe.db, r.id, got.Access, oe.keyAct) {
		t.Fatalf("access %v %v %v; returned %+v, want a certificate from %+v", r.accessPath, r.accessVersion, r.accessCreated, got.Access, oe.keyAct)
	}
	if r.smbios.String != uuidA || r.nodeID.String != nodeA || r.clusterID.String != oe.clusterID || r.assignment.String != oe.head ||
		r.runningVersion.String != "v1.14.5" || string(r.digest) != string(want[:]) || r.resourceVersion.String == "" || r.health.Valid {
		t.Fatalf("values %+v", r)
	}
	if fmt.Sprint(r.unread) != fmt.Sprint(map[string]map[string]string{"health": {"cause": "none-bound"}}) {
		t.Fatalf("unread %v", r.unread)
	}
	if got.Digest == nil || *got.Digest != want || got.AssignmentEvidence != oe.head || !got.Access.signedFrom(oe.keyAct) {
		t.Fatalf("returned %+v", got)
	}
	for _, md := range oe.node.Seen() {
		if len(md.Get("node")) != 0 || len(md.Get("nodes")) != 0 {
			t.Fatalf("a request carried routing metadata: %v", md)
		}
	}
	if len(oe.node.Seen()) == 0 {
		t.Fatal("the node was never read")
	}
	if oe.leaks(t) {
		t.Fatal("the talosconfig's key or the configuration is stored or logged")
	}
}

// A comment-only edit of the node's configuration is still a drift: the observation records the digest of the
// bytes the node holds, which the form-only verdict never touches (ginsys/bronzeward#1098, check 6). The drift
// loop's record for such an edit is TestDrifterOpensAndReturns; this one names the digest it compares.
func TestObserveDriftCommentOnlyEdit(t *testing.T) {
	t.Parallel()
	oe := newObsEnv(t)
	edited := standInConfig + "# edited by hand\n"
	oe.node.SetMachineConfig(t, []byte(edited))
	got, err := observer(t, oe.env, oe.x, options{}).observe(t.Context(), oe.machine, observeFor{purpose: "drift"})
	if err != nil {
		t.Fatal(err)
	}
	was, now := talos.ConfigurationDigest([]byte(standInConfig)), talos.ConfigurationDigest([]byte(edited))
	if got.Digest == nil || *got.Digest == was || *got.Digest != now {
		t.Fatalf("observed digest %v; want the edited text's %x, not the original's %x", got.Digest, now, was)
	}
}

// PA §7.3: a node of Talos before v1.14 prints its cluster ID in the URL-safe alphabet. The
// observation reads it, records it in the standard spelling and names no value unread, so the
// recorded ID is the one the cluster was registered under, whichever Talos version answered.
func TestObserveClusterIDSpelling(t *testing.T) {
	t.Parallel()
	oe := newObsEnv(t)
	// The fixture's cluster is registered under talosClusterID("lab"), whose standard spelling holds
	// a "/", so its URL-safe spelling differs: the control that the node reports another spelling.
	standard := oe.clusterID
	raw, err := base64.StdEncoding.DecodeString(standard)
	if err != nil {
		t.Fatal(err)
	}
	urlSafe := base64.URLEncoding.EncodeToString(raw)
	if urlSafe == standard {
		t.Fatalf("the fixture's cluster ID %q has the same spelling in both alphabets", standard)
	}
	oe.node.SetClusterID(t, urlSafe)
	if _, err := observer(t, oe.env, oe.x, options{}).observe(t.Context(), oe.machine, observeFor{purpose: "drift"}); err != nil {
		t.Fatal(err)
	}
	r := readObs(t, oe.db, oe.machine)
	if r.clusterID.String != standard || fmt.Sprint(r.unread) != fmt.Sprint(map[string]map[string]string{"health": {"cause": "none-bound"}}) {
		t.Fatalf("cluster ID %q, unread %v; want %q read, nothing unread", r.clusterID.String, r.unread, standard)
	}
}

// ER §4.1 ordering, ruling P54: the start entry is committed before the access is read and before
// the node is dialled, as another connection sees it at each.
func TestObserveStartCommittedBeforeRead(t *testing.T) {
	t.Parallel()
	oe := newObsEnv(t)
	started := func() int {
		return count(t, oe.db, `SELECT count(*) FROM observation_start s JOIN machine_event e
			ON e.machine = s.machine AND e.revision = s.revision WHERE s.machine = $1`, oe.machine)
	}
	var atRead, atDial int
	oe.keys.kv.before = func(method, _ string) {
		if method == http.MethodGet {
			atRead = started()
		}
	}
	dial := func(ctx context.Context, tc []byte, endpoint string) (talos.Reader, error) {
		atDial = started()
		return talos.Dial(ctx, tc, endpoint)
	}
	a := observer(t, oe.env, oe.x, options{dial: dial})
	if _, err := a.observe(t.Context(), oe.machine, observeFor{purpose: "drift"}); err != nil {
		t.Fatal(err)
	}
	if atRead != 1 || atDial != 1 {
		t.Fatalf("committed starts seen at the access read %d, at the dial %d; want 1 each", atRead, atDial)
	}
}

// ER §4.1, PA §3.3: a failed access read is still an observation: its start and an observation
// recording no access version, no node value and no assignment evidence, each named unread with
// talos-access-unavailable and the provider-side cause; the node is never dialled.
func TestObserveAccessReadFails(t *testing.T) {
	t.Parallel()
	forced := func(status int) func(*testing.T, *obsEnv) {
		return func(_ *testing.T, oe *obsEnv) {
			oe.keys.kv.mu.Lock()
			defer oe.keys.kv.mu.Unlock()
			oe.keys.kv.status["GET"] = status
		}
	}
	for name, c := range map[string]struct {
		set   func(*testing.T, *obsEnv)
		cause string
	}{
		"no first-key act": {func(t *testing.T, oe *obsEnv) {
			mustExec(t, oe.db, `ALTER TABLE first_key_act DISABLE TRIGGER immutable_rows`)
			mustExec(t, oe.db, `DELETE FROM first_key_act WHERE cluster = $1`, oe.cluster)
			mustExec(t, oe.db, `ALTER TABLE first_key_act ENABLE TRIGGER immutable_rows`)
		}, "absent"},
		"version gone": {func(_ *testing.T, oe *obsEnv) { oe.keys.kv.destroy(oe.keyAct.Path, oe.keyAct.Version) }, "version-gone"},
		"version written again": {func(_ *testing.T, oe *obsEnv) {
			oe.keys.kv.mu.Lock()
			defer oe.keys.kv.mu.Unlock()
			oe.keys.kv.versions[oe.keyAct.Path][0].created = oe.keyAct.CreatedTime.Add(time.Hour)
		}, "version-changed"},
		"denied": {forced(http.StatusForbidden), "denied"},
		"malformed": {func(_ *testing.T, oe *obsEnv) {
			oe.keys.kv.mu.Lock()
			defer oe.keys.kv.mu.Unlock()
			oe.keys.kv.garble = true
		}, "malformed"},
		"sealed":              {forced(http.StatusServiceUnavailable), "provider-unavailable"},
		"unclassified status": {forced(http.StatusTeapot), "provider-unavailable"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			oe := newObsEnv(t)
			c.set(t, oe)
			got, err := observer(t, oe.env, oe.x, options{}).observe(t.Context(), oe.machine, observeFor{purpose: "drift"})
			if err != nil {
				t.Fatal(err)
			}
			r := readObs(t, oe.db, oe.machine)
			if r.accessPath.Valid || r.accessVersion.Valid || r.accessCreated.Valid || r.smbios.Valid || r.nodeID.Valid ||
				r.clusterID.Valid || r.assignment.Valid || r.runningVersion.Valid || r.digest != nil || r.resourceVersion.Valid || r.health.Valid {
				t.Fatalf("values recorded: %+v", r)
			}
			if fmt.Sprint(r.unread) != fmt.Sprint(unreadAll(c.cause, false)) {
				t.Fatalf("unread %v; want %v", r.unread, unreadAll(c.cause, false))
			}
			if got.Access != nil || got.Digest != nil || got.ID != r.id {
				t.Fatalf("returned %+v", got)
			}
			if n := len(oe.node.Seen()); n != 0 {
				t.Fatalf("the node was dialled: %d requests", n)
			}
		})
	}
}

// ER §4.1, PA §3.3: after the access read, a failed connection records the access version and
// the assignment evidence, and names every node value unread with talos-access-unavailable and its
// cause; a value whose own read fails is named unread with its cause, the others read. Neither
// the talosconfig's key nor the configuration is stored or logged.
func TestObserveNodeReadFails(t *testing.T) {
	t.Parallel()
	all := []string{"identity", "runningVersion", "configuration"}
	for name, c := range map[string]struct {
		set    func(t *testing.T, oe *obsEnv)
		cause  string
		unread []string // the node values unread for cause; all when every value
	}{
		"a certificate Talos refuses": {func(t *testing.T, oe *obsEnv) {
			other := newTalosCA(t) // the node trusts another CA than the one the signer holds
			oe.keys.kv.mu.Lock()
			defer oe.keys.kv.mu.Unlock()
			v := &oe.keys.kv.versions[oe.keyAct.Path][0]
			v.ca, v.key = string(other.Crt), string(other.Key)
		}, "node-unreachable", all},
		"an endpoint that does not answer": {func(t *testing.T, oe *obsEnv) {
			oe.setEndpoint(t, oe.machine, silentEndpoint(t))
		}, "node-unreachable", all},
		"identity read refused": {func(_ *testing.T, oe *obsEnv) {
			oe.node.Fail(talostest.IdentityType, codes.Internal)
		}, "identity-read", []string{"identity"}},
		"identity outside the recorded forms": {func(t *testing.T, oe *obsEnv) {
			oe.node.SetClusterID(t, "not-a-talos-cluster-id")
		}, "identity-read", []string{"identity"}},
		"configuration read refused": {func(_ *testing.T, oe *obsEnv) {
			oe.node.Fail(talostest.MachineConfigType, codes.PermissionDenied)
		}, "machine-config", []string{"configuration"}},
		"configuration the client cannot decode": {func(t *testing.T, oe *obsEnv) {
			oe.node.SetUndecodableMachineConfig(t, undecodableConfig)
		}, "machine-config-undecodable", []string{"configuration"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			oe := newObsEnv(t)
			c.set(t, oe)
			if _, err := observer(t, oe.env, oe.x, options{nodeTimeout: 500 * time.Millisecond}).observe(t.Context(), oe.machine,
				observeFor{purpose: "drift"}); err != nil {
				t.Fatal(err)
			}
			r := readObs(t, oe.db, oe.machine)
			if r.accessVersion.Int64 != int64(oe.keyAct.Version) || r.assignment.String != oe.head || r.health.Valid {
				t.Fatalf("access %v, assignment %v, health %v", r.accessVersion, r.assignment, r.health)
			}
			want := map[string]map[string]string{"health": {"cause": "none-bound"}}
			for _, n := range c.unread {
				want[n] = map[string]string{"code": "talos-access-unavailable", "cause": c.cause}
			}
			if fmt.Sprint(r.unread) != fmt.Sprint(want) {
				t.Fatalf("unread %v; want %v", r.unread, want)
			}
			read := map[string]bool{"identity": r.smbios.Valid && r.nodeID.Valid && r.clusterID.Valid,
				"runningVersion": r.runningVersion.Valid, "configuration": r.digest != nil && r.resourceVersion.Valid}
			for n, ok := range read {
				if _, isUnread := want[n]; ok == isUnread {
					t.Fatalf("%s read %v, unread %v", n, ok, isUnread)
				}
			}
			if oe.leaks(t, undecodableCanaries...) {
				t.Fatal("the talosconfig's key or the configuration is stored or logged")
			}
		})
	}
}

// Ruling P52: a machine with no assignment is observed with its assignment evidence named unread,
// unassigned, and every node value read.
func TestObserveUnassigned(t *testing.T) {
	t.Parallel()
	oe := newObsEnv(t)
	mustExec(t, oe.db, `DELETE FROM assignment WHERE machine = $1`, oe.machine)
	if _, err := observer(t, oe.env, oe.x, options{}).observe(t.Context(), oe.machine, observeFor{purpose: "drift"}); err != nil {
		t.Fatal(err)
	}
	r := readObs(t, oe.db, oe.machine)
	want := map[string]map[string]string{"health": {"cause": "none-bound"}, "assignmentEvidence": {"cause": "unassigned"}}
	if r.assignment.Valid || fmt.Sprint(r.unread) != fmt.Sprint(want) || !r.nodeID.Valid || !r.runningVersion.Valid || r.digest == nil {
		t.Fatalf("observation %+v", r)
	}
}

// §16's pass-through control: a dial whose error quotes the talosconfig is recorded by its cause
// alone; under quoteErrors, which logs the error text, the scan catches the key, so it can fail.
func TestObserveErrorTextControl(t *testing.T) {
	t.Parallel()
	for _, quote := range []bool{false, true} {
		t.Run(fmt.Sprint("quoteErrors=", quote), func(t *testing.T) {
			t.Parallel()
			oe := newObsEnv(t)
			var signedKey string // the key this observation's certificate was signed with
			quoting := func(_ context.Context, tc []byte, _ string) (talos.Reader, error) {
				signedKey = clientKey(tc)
				return nil, errors.New("talos: cannot parse " + string(tc))
			}
			if _, err := observer(t, oe.env, oe.x, options{dial: quoting, quoteErrors: quote}).observe(t.Context(), oe.machine,
				observeFor{purpose: "drift"}); err != nil {
				t.Fatal(err)
			}
			if signedKey == "" {
				t.Fatal("the dial was given no client key to scan for")
			}
			if got := oe.leaks(t, signedKey); got != quote {
				t.Fatalf("leaked %v with quoteErrors %v", got, quote)
			}
		})
	}
	// ginsys/bronzeward#715: the same control for a configuration the client cannot decode. The real
	// reader keeps none of the document, so nothing leaks even when the log quotes errors; a reader
	// that quotes it is caught under quoteErrors and by nothing without it.
	for name, quotes := range map[string]bool{"the real reader": false, "a reader that quotes the document": true} {
		for _, quote := range []bool{false, true} {
			t.Run(fmt.Sprint("undecodable/", name, "/quoteErrors=", quote), func(t *testing.T) {
				t.Parallel()
				oe := newObsEnv(t)
				oe.node.SetUndecodableMachineConfig(t, undecodableConfig)
				o := options{quoteErrors: quote}
				if quotes {
					o.dial = func(ctx context.Context, tc []byte, endpoint string) (talos.Reader, error) {
						r, err := talos.Dial(ctx, tc, endpoint)
						if err != nil {
							return nil, err
						}
						return quotingReader{r}, nil
					}
				}
				if _, err := observer(t, oe.env, oe.x, o).observe(t.Context(), oe.machine, observeFor{purpose: "drift"}); err != nil {
					t.Fatal(err)
				}
				if got := oe.leaks(t, undecodableCanaries...); got != (quotes && quote) {
					t.Fatalf("leaked %v with quoteErrors %v and reader quoting %v", got, quote, quotes)
				}
			})
		}
	}
}

// undecodableConfig is a configuration the client's machinery cannot decode, and the parts of it
// that no output may hold.
var (
	undecodableConfig   = []byte("version: v1alpha1\nmachine:\n  unknownField: UPSTRM\n")
	undecodableCanaries = []string{"UPSTRM", "unknownField"}
)

// PA §5.1: a process whose epoch is no longer the installation's, or that owns as no controller,
// records nothing and reads nothing.
func TestObserveRefusesStaleOwner(t *testing.T) {
	t.Parallel()
	oe := newObsEnv(t)
	for name, owner := range map[string]staging.Owner{
		"stale epoch":   {ID: "a/1/" + rand.Text(), Epoch: id.New(id.Epoch)},
		"no controller": {ID: "", Epoch: epoch(t, oe.db)},
	} {
		d := oe.d
		d.exe, d.owner = oe.x, owner
		if _, err := oe.buildWith(d, options{}).observe(t.Context(), oe.machine, observeFor{purpose: "drift"}); err == nil {
			t.Fatalf("%s: observed", name)
		}
	}
	if n := count(t, oe.db, `SELECT count(*) FROM observation_start WHERE machine = $1`, oe.machine); n != 0 {
		t.Fatalf("%d starts recorded", n)
	}
	if reads := oe.keys.kv.readVersions(); len(reads) != 0 || len(oe.node.Seen()) != 0 {
		t.Fatalf("read the CA key %d times, the node %d", len(reads), len(oe.node.Seen()))
	}

	// A new epoch during the read (a restore) ends this process's ownership: the start stays, as
	// the earlier epoch's entry, and nothing is recorded under the new one.
	a := observer(t, oe.env, oe.x, options{})
	var once sync.Once
	oe.keys.kv.before = func(method, _ string) {
		if method == http.MethodGet {
			once.Do(func() { newEpoch(t, oe.db) })
		}
	}
	if _, err := a.observe(t.Context(), oe.machine, observeFor{purpose: "drift"}); !errors.Is(err, errNotController) {
		t.Fatalf("observed across an epoch change: %v", err)
	}
	if s, o := count(t, oe.db, `SELECT count(*) FROM observation_start WHERE machine = $1`, oe.machine),
		count(t, oe.db, `SELECT count(*) FROM observation WHERE machine = $1`, oe.machine); s != 1 || o != 0 {
		t.Fatalf("%d starts and %d observations recorded", s, o)
	}
}

// PA §3.3 and its §16 check (AP §7.1, #25): after the machine's endpoint is replaced from A to
// B, an evidence observation for a plan created at A dials A and records it, the plan's route; a
// drift observation, for no plan, dials the machine's current endpoint B. The control resolving
// the plan's route at dispatch is refused; a plan created after the replacement is bound to B.
func TestObservePlanRoute(t *testing.T) {
	t.Parallel()
	p := newPlanEnv(t)
	p.env.signer() // the observations sign certificates from this CA, which both nodes trust
	pki := talostest.NewPKIFromCA(t, p.env.keys.ca)
	nodeA, nodeB := talostest.Serve(t, pki), talostest.Serve(t, pki)
	mustExec(t, p.db, `UPDATE machine SET talos_endpoint = $2 WHERE id = $1`, p.machine, nodeA.Endpoint)
	plan := decode[planBody](t, p.plan(p.robot, "k-plan-0123456789ab", applyBody(p.target.rel, p.machine, "")), 201)
	if plan.Route != nodeA.Endpoint {
		t.Fatalf("plan route %s; want %s", plan.Route, nodeA.Endpoint)
	}
	mustExec(t, p.db, `UPDATE machine SET talos_endpoint = $2 WHERE id = $1`, p.machine, nodeB.Endpoint)
	x := &fakeExecutor{}
	a := observer(t, p.env, x, options{})
	ev, err := a.observe(t.Context(), p.machine, observeFor{purpose: "evidence", plan: plan.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(nodeA.Seen()) == 0 || len(nodeB.Seen()) != 0 || ev.Endpoint != nodeA.Endpoint {
		t.Fatalf("evidence dialled %s: A %d requests, B %d", ev.Endpoint, len(nodeA.Seen()), len(nodeB.Seen()))
	}
	var stored, storedPlan string
	if err := p.db.QueryRow(`SELECT endpoint, plan FROM observation_start WHERE machine = $1 AND revision = $2`, p.machine,
		ev.Basis).Scan(&stored, &storedPlan); err != nil {
		t.Fatal(err)
	}
	if stored != nodeA.Endpoint || storedPlan != plan.ID {
		t.Fatalf("start records %s for %s", stored, storedPlan)
	}
	// The read route answers the start's plan (PA §9.2).
	read := decode[listPage[observationBody]](t, p.do(a, call{method: "GET", path: prefix + "/machines/" + p.machine + "/observations",
		token: p.human("h-viewer")}), 200)
	var evidence []observationBody
	for _, o := range read.Items {
		if o.ID == ev.ID {
			evidence = append(evidence, o)
		}
	}
	if len(evidence) != 1 || evidence[0].Plan == nil || *evidence[0].Plan != plan.ID || evidence[0].Operation != nil ||
		evidence[0].Purpose != "evidence" || evidence[0].Endpoint != nodeA.Endpoint {
		t.Fatalf("observations %+v", read)
	}
	seenA := len(nodeA.Seen())
	drift, err := a.observe(t.Context(), p.machine, observeFor{purpose: "drift"})
	if err != nil {
		t.Fatal(err)
	}
	if len(nodeB.Seen()) == 0 || len(nodeA.Seen()) != seenA || drift.Endpoint != nodeB.Endpoint {
		t.Fatalf("drift dialled %s: A %d requests, B %d", drift.Endpoint, len(nodeA.Seen())-seenA, len(nodeB.Seen()))
	}
	// The control resolves the route from the machine record at dispatch: the plan's evidence
	// observation then names B, which its start's reference to the plan's route refuses before
	// anything is dialled.
	seenA, seenB := len(nodeA.Seen()), len(nodeB.Seen())
	starts := count(t, p.db, `SELECT count(*) FROM observation_start WHERE machine = $1`, p.machine)
	_, err = observer(t, p.env, x, options{dispatchRoute: true}).observe(t.Context(), p.machine,
		observeFor{purpose: "evidence", plan: plan.ID})
	if err == nil || !strings.Contains(err.Error(), "observation_start_plan_machine_endpoint_fkey") {
		t.Fatalf("control: %v; want the plan-route reference refused", err)
	}
	if len(nodeA.Seen()) != seenA || len(nodeB.Seen()) != seenB ||
		count(t, p.db, `SELECT count(*) FROM observation_start WHERE machine = $1`, p.machine) != starts {
		t.Fatal("control: a node was dialled or a start recorded")
	}
	// A plan created after the replacement is bound to B, and its evidence observation dials B.
	later := decode[planBody](t, p.plan(p.robot, "k-plan-later-0123456", applyBody(p.target.rel, p.machine, "")), 201)
	if later.Route != nodeB.Endpoint {
		t.Fatalf("later plan route %s; want %s", later.Route, nodeB.Endpoint)
	}
	seenA = len(nodeA.Seen())
	lev, err := a.observe(t.Context(), p.machine, observeFor{purpose: "evidence", plan: later.ID})
	if err != nil {
		t.Fatal(err)
	}
	if lev.Endpoint != nodeB.Endpoint || len(nodeA.Seen()) != seenA {
		t.Fatalf("later plan's evidence dialled %s, A %d more requests", lev.Endpoint, len(nodeA.Seen())-seenA)
	}
	t.Logf("plan at A: evidence dials A; control (route resolved at dispatch): refused, nothing dialled; plan created after the replacement: bound to and dials B")
	// A plan of another machine is refused before anything is recorded.
	other := decode[machineBody](t, p.do(p.api, machineCall(p.human("h-importer"), "k-machine-other-0123", p.cluster,
		"1c6b7d2f-3a4e-4f60-9bac-1d2e3f4a5b6c")), 201).ID
	if _, err := a.observe(t.Context(), other, observeFor{purpose: "evidence", plan: plan.ID}); err == nil {
		t.Fatal("observed another machine for the plan")
	}
	if n := count(t, p.db, `SELECT count(*) FROM observation_start WHERE machine = $1`, other); n != 0 {
		t.Fatalf("%d starts recorded on the other machine", n)
	}
}

// lockWaited closes its channel once a session of db's database waits on a lock, polling until ctx
// ends.
func lockWaited(ctx context.Context, db *sql.DB) <-chan struct{} {
	ch := make(chan struct{})
	go func() {
		for ctx.Err() == nil {
			var n int
			if db.QueryRowContext(ctx, `SELECT count(*) FROM pg_stat_activity
				WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n) == nil && n > 0 {
				close(ch)
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}()
	return ch
}

// PA §3.3 and §16 Talos access, observations: each purpose reads the access's latest version at
// use and records it; the stale-credential control observes with an earlier version and records
// that one instead. This distinguishes the access read; it does not assert publication refusal.
func TestObservationRecordsTheAccessItRead(t *testing.T) {
	t.Parallel()
	ae := newAttemptEnv(t, "")
	p := publishFixture(t, newDraftEnv(t))
	for _, f := range []observeFor{
		{purpose: "evidence", plan: ae.pid},
		{purpose: "completion", plan: ae.pid, operation: ae.op},
		{purpose: "recovery", plan: ae.pid, operation: ae.op},
		{purpose: "restoration"},
		{purpose: "drift"},
		{purpose: "publication", operation: p.job.op, generation: p.job.gen},
	} {
		e, machine, cluster, owner := ae.env, ae.machine, ae.cluster, ae.a.d.owner
		if f.purpose == "publication" {
			// Use the owner whose running publication the observation names.
			e, machine, cluster, owner = p.env, p.machine, p.cluster, p.owner
		}
		sg := e.signer()
		named := latestActVersion(t, e.db, cluster)
		// A version written after the one the act names, which no act names: "latest" is not it.
		e.keys.kv.put(named.Path, string(e.keys.ca.Crt), string(e.keys.ca.Key))
		if latest, _ := e.keys.kv.latest(named.Path); latest == named.Version {
			t.Fatalf("%s: the store's latest is still the act's version %d", f.purpose, latest)
		}
		for _, control := range []bool{false, true} {
			d := e.d
			d.exe, d.owner, d.sg = &fakeExecutor{}, owner, sg
			if control {
				d.sg = latestSigner{sg}
			}
			// No node answers here: the access is recorded before the dial, and this test asserts only the access.
			noNode := func(context.Context, []byte, string) (talos.Reader, error) {
				return nil, errors.New("no node in this test")
			}
			got, err := e.buildWith(d, options{dial: noNode}).observe(t.Context(), machine, f)
			if err != nil {
				t.Fatalf("%s: %v", f.purpose, err)
			}
			// The observation records the act's key version with the certificate's serial and NotAfter; the
			// control signs from the latest and records no access at all.
			if recorded := recordedFrom(t, e.db, got.ID, got.Access, named); recorded == control {
				t.Fatalf("%s (control %v): the observation records %+v; want the certificate from %+v exactly when not the control", f.purpose,
					control, got.Access, named)
			}
			if n := count(t, e.db, `SELECT count(*) FROM observation o
				JOIN observation_start s ON s.machine = o.machine AND s.revision = o.basis
				WHERE o.id = $1 AND s.purpose = $2 AND s.plan IS NOT DISTINCT FROM NULLIF($3, '')
				AND s.operation IS NOT DISTINCT FROM NULLIF($4, '')
				AND s.publication_generation IS NOT DISTINCT FROM NULLIF($5::bigint, 0) AND s.controller = $6`,
				got.ID, f.purpose, f.plan, f.operation, f.generation, owner.ID); n != 1 {
				t.Fatalf("%s (control %v): the observation's start does not match", f.purpose, control)
			}
		}
	}
}

// Machine revisions are allocated in commit order under concurrent writers to one scope (PA §5 T7,
// §16): a writer allocating while another holds an uncommitted revision waits for it, so the later
// revision commits later. The control allocates without the machine row's lock, from a sequence:
// the second writer commits the higher revision first and the first a lower one after it, which a
// reader taking the highest committed revision as its basis misses (DS §7).
func TestRevisionsInCommitOrder(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		control bool
	}{{"locked", false}, {"control", true}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			p := newPlanEnv(t)
			if c.control {
				mustExec(t, p.db, `CREATE SEQUENCE revision_control`)
				mustExec(t, p.db, `SELECT setval('revision_control', revision_counter + 1, false) FROM machine WHERE id = $1`,
					p.machine)
			}
			allocate := func(tx *sql.Tx) (int64, error) {
				var rev int64
				if c.control {
					return rev, tx.QueryRow(`SELECT nextval('revision_control')`).Scan(&rev)
				}
				_, err := nextEntry(context.Background(), tx, p.machine, &rev)
				return rev, err
			}
			first, err := p.db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = first.Rollback() }()
			r1, err := allocate(first)
			if err != nil {
				t.Fatal(err)
			}
			type result struct {
				rev int64
				err error
			}
			second := make(chan result, 1)
			go func() {
				tx, err := p.db.Begin()
				if err != nil {
					second <- result{err: err}
					return
				}
				defer func() { _ = tx.Rollback() }()
				rev, err := allocate(tx)
				if err == nil {
					err = tx.Commit()
				}
				second <- result{rev, err}
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			var r2 result
			var order []int64
			select {
			case r2 = <-second: // committed while the first held its revision
				order = []int64{r2.rev, r1}
				err = first.Commit()
			case <-lockWaited(ctx, p.db):
				err = first.Commit()
				r2 = <-second
				order = []int64{r1, r2.rev}
			case <-ctx.Done():
				t.Fatal("the second writer neither committed nor waited")
			}
			if err != nil || r2.err != nil {
				t.Fatal(err, r2.err)
			}
			if inOrder := order[0] < order[1]; inOrder == c.control {
				t.Fatalf("revisions in commit order: %v", order)
			}
		})
	}
}
