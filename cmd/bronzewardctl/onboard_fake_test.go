package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/client/apitypes"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/talos/discover"
)

// The stand-ins of cluster onboard's tests: an in-memory API server and a stub for the discovery (the
// CLI's tests may not link the stand-in Talos node; package discover's tests cover the reads). Nothing
// here is a real credential: every secret is a planted marker, so a test can search every output for it.

const (
	plantedKeyA = "synthetic-key-of-context-A"
	plantedKeyB = "synthetic-key-of-context-B"
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// twoContextTalosconfig holds contexts a (current) and b, each with its own certificate authority,
// client certificate, key, endpoint and node.
func twoContextTalosconfig() string {
	entry := func(name, key string) string {
		return "  " + name + ":\n    endpoints: [10.9.9.9:50000]\n    nodes: [10.8.8.8]\n    ca: " + b64("ca-"+name) +
			"\n    crt: " + b64("crt-"+name) + "\n    key: " + b64(key) + "\n"
	}
	return "context: a\ncontexts:\n" + entry("a", plantedKeyA) + entry("b", plantedKeyB)
}

// obMachine is a machine of the API fake.
type obMachine struct{ id, cluster, key, platform, endpoint, name string }

// obIngestion is an import of the API fake.
type obIngestion struct {
	id, machine, draft, op, state, result string
	events                                [][2]string
	// epoch is the epoch the operation was created in, which its body keeps whatever the answer's header shows
	// later; empty means ep_OB-1.
	epoch string
}

// apiFake is the Bronzeward server of the onboard tests.
type apiFake struct {
	mu       sync.Mutex
	roles    string // the GET /identity answer
	clusters []apitypes.ClusterBody
	machines []obMachine
	draft    struct {
		id, cluster, title, state string
		rev                       int
	}
	ings []obIngestion
	// assigned is the machines the draft holds an assignment entry for, in order; heads the machines that
	// hold an assignment head (GET /assignments).
	assigned, heads []string
	// failAssign, when not 0, is the number of the assignment write (from 1) answered 422 instead of stored;
	// headFirst gives the first machine recorded an assignment head.
	failAssign   int
	assignWrites int
	headFirst    bool
	// badHead adds an item to GET /assignments that cannot be read as an assignment.
	badHead bool
	// log is every request as "METHOD /path", in order; posts is each POST's body.
	log, posts []string
	// pauseFirst makes the first import of a review pause; failImportAt, when not 0, is the number of
	// the import start that ends failed; afterImport runs after the n-th released import (a write to the
	// draft by someone else).
	pauseFirst   bool
	failImportAt int
	afterImport  func(n int, f *apiFake)
	released     int
	starts       int
	// failPost maps a POST route to the number of its first request that is answered 503, a write that
	// did not happen; counts is how many POSTs each route has had.
	failPost map[string]int
	counts   map[string]int
	// keys is each first key the route was sent, in order; keyAnswer, when set, answers the n-th one
	// (from 1) instead of the route's success, which says replaced from the second key on.
	keys      []fkPost
	keyAnswer func(n int, w http.ResponseWriter)
	// onPost, when set, runs for every write before it is answered and may set headers on the answer.
	onPost func(path string, w http.ResponseWriter)
	// onGet is onPost for a read.
	onGet func(path string, w http.ResponseWriter)
	// busyPost is a POST route whose first request is answered 503 under the epoch ep_OB-2 with nothing stored, an
	// answer a write repeats.
	busyPost string
	// machineRefusal, when set, is the code of a 409 that answers every POST /machines, naming the
	// machine mch_holder as the server's `conflict` and `name-in-use` both do.
	machineRefusal string
	// switchAfter, when above 0, is the number of writes answered (from 1) after which every answer carries
	// the epoch ep_OB-2 instead of ep_OB-1: the epoch changes between two writes of one run.
	switchAfter, writesDone int
	// noEpoch leaves the Bronzeward-Epoch header off every answer: a server that shows no epoch.
	noEpoch bool
}

func (f *apiFake) writes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var w []string
	for _, l := range f.log {
		if !strings.HasPrefix(l, "GET ") {
			w = append(w, l)
		}
	}
	return w
}

// epoch is the installation's epoch now: ep_OB-1, and ep_OB-2 once switchAfter writes have been answered. The
// caller holds f.mu.
func (f *apiFake) epoch() string {
	if f.switchAfter > 0 && f.writesDone >= f.switchAfter {
		return "ep_OB-2"
	}
	return "ep_OB-1"
}

func (f *apiFake) etag() string { return fmt.Sprintf(`"%d-OB"`, f.draft.rev) }

func (f *apiFake) draftJSON() string {
	entries := make([]string, 0, len(f.assigned))
	for _, m := range f.assigned {
		entries = append(entries, fmt.Sprintf(`{"kind":"assignment","machine":%q,"head":null,"base":null,"revision":"asr_OB"}`, m))
	}
	return fmt.Sprintf(`{"id":%q,"cluster":%q,"title":%q,"state":%q,"revision":%d,"entries":[%s]}`,
		f.draft.id, f.draft.cluster, f.draft.title, f.draft.state, f.draft.rev, strings.Join(entries, ","))
}

func (f *apiFake) machineJSON(m obMachine) string {
	hw := `"talosNodeId":` + fmt.Sprintf("%q", m.key)
	if strings.Contains(m.key, "-") {
		hw = `"smbiosUuid":` + fmt.Sprintf("%q", m.key)
	}
	return fmt.Sprintf(`{"id":%q,"cluster":%q,"hardware":{%s},"platform":%q,"scopeState":"normal","talosEndpoint":%q,"frozen":false,"pendingConvergence":false}`,
		m.id, m.cluster, hw, m.platform, m.endpoint)
}

func (f *apiFake) ingJSON(i obIngestion) string {
	review := "null"
	if i.state == "paused" {
		review = `"pending"`
	}
	return fmt.Sprintf(`{"id":%q,"kind":"import","mode":"encrypted","state":%q,"machine":%q,"draft":%q,"operation":%q,"review":%s,`+
		`"ownerGeneration":1,"leaseUntil":%q,"expiresAt":"2030-01-01T00:00:00Z","createdAt":"2026-11-01T06:00:00Z"}`,
		i.id, i.state, i.machine, i.draft, i.op, review, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
}

func (f *apiFake) problem(w http.ResponseWriter, status int, code, extra string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"type":"urn:bronzeward:problem:%s","title":"OB","status":%d,"instance":"req_OB"%s}`, code, status, extra)
}

func (f *apiFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, r.Method+" "+path)
	epoch := f.epoch()
	if r.Method != http.MethodGet {
		defer func() { f.writesDone++ }()
	}
	if !f.noEpoch {
		w.Header().Set("Bronzeward-Epoch", epoch)
	}
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet && f.onGet != nil {
		f.onGet(path, w)
	}
	var body []byte
	if r.Method != http.MethodGet {
		body, _ = io.ReadAll(r.Body)
		f.posts = append(f.posts, r.Method+" "+path+" "+string(body))
		if f.counts == nil {
			f.counts = map[string]int{}
		}
		f.counts[path]++
		if f.onPost != nil {
			f.onPost(path, w)
		}
		if n := f.failPost[path]; n > 0 && f.counts[path] >= n {
			f.problem(w, http.StatusUnprocessableEntity, "validation-failed", "")
			return
		}
		if path == f.busyPost && f.counts[path] == 1 {
			w.Header().Set("Bronzeward-Epoch", "ep_OB-2")
			f.problem(w, http.StatusServiceUnavailable, "transient-conflict", "")
			return
		}
	}
	switch {
	case path == "/server":
		fmt.Fprint(w, `{"version":"OB","apiRevision":26,"startMode":"normal"}`)
	case path == "/identity":
		fmt.Fprint(w, f.roles)
	case path == "/recovery": // the read a repeat of a write is confirmed by
		fmt.Fprint(w, `{}`)
	case r.Method == http.MethodPost && path == "/clusters":
		var in apitypes.ClusterInput
		_ = json.Unmarshal(body, &in)
		for _, c := range f.clusters {
			if c.TalosClusterId == in.TalosClusterId {
				f.problem(w, http.StatusConflict, "conflict", `,"cluster":`+fmt.Sprintf("%q", c.Id))
				return
			}
		}
		c := apitypes.ClusterBody{Id: id.New(id.Cluster), Name: in.Name, Endpoint: in.Endpoint, Contract: in.Contract, TalosClusterId: in.TalosClusterId}
		f.clusters = append(f.clusters, c)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(c)
	case r.Method == http.MethodGet && path == "/clusters":
		b, _ := json.Marshal(f.clusters)
		fmt.Fprintf(w, `{"items":%s}`, b)
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/clusters/"):
		for _, c := range f.clusters {
			if "/clusters/"+c.Id == path {
				_ = json.NewEncoder(w).Encode(c)
				return
			}
		}
		f.problem(w, http.StatusNotFound, "not-found", "")
	case r.Method == http.MethodPost && path == "/machines":
		var in apitypes.MachineInput
		_ = json.Unmarshal(body, &in)
		key := ""
		if in.TalosNodeId != nil {
			key = *in.TalosNodeId
		}
		if in.SmbiosUuid != nil {
			key = strings.ToLower(*in.SmbiosUuid)
		}
		if f.machineRefusal != "" {
			f.problem(w, http.StatusConflict, f.machineRefusal, `,"machine":"mch_holder"`)
			return
		}
		for _, m := range f.machines {
			if m.key == key {
				f.problem(w, http.StatusConflict, "conflict", `,"machine":`+fmt.Sprintf("%q", m.id))
				return
			}
		}
		name := ""
		if in.Name != nil {
			name = *in.Name
		}
		for _, m := range f.machines {
			// A name another machine of the cluster holds, as the server refuses it (§3.5).
			if name != "" && m.cluster == in.Cluster && m.name == name {
				f.problem(w, http.StatusConflict, "name-in-use", `,"machine":`+fmt.Sprintf("%q", m.id))
				return
			}
		}
		m := obMachine{id: id.New(id.Machine), cluster: in.Cluster, key: key, platform: string(in.Platform), endpoint: in.TalosEndpoint, name: name}
		f.machines = append(f.machines, m)
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, f.machineJSON(m))
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/first-keys"):
		p := fkPost{path: path, key: r.Header.Get("Idempotency-Key")}
		_ = json.Unmarshal(body, &p.in)
		f.keys = append(f.keys, p)
		if f.keyAnswer != nil {
			f.keyAnswer(len(f.keys), w)
			return
		}
		fmt.Fprintf(w, `{"cluster":%q,"kind":%q,"replaced":%t,"caKeyVersion":{"version":%d,"createdTime":"2026-11-19T21:00:00Z"}}`,
			strings.TrimSuffix(strings.TrimPrefix(path, "/clusters/"), "/first-keys"), p.in.Kind, len(f.keys) > 1, len(f.keys))
	case r.Method == http.MethodGet && path == "/machines":
		var items []string
		for _, m := range f.machines {
			if m.cluster == r.URL.Query().Get("cluster") {
				items = append(items, f.machineJSON(m))
			}
		}
		fmt.Fprintf(w, `{"items":[%s]}`, strings.Join(items, ","))
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/machines/"):
		for _, m := range f.machines {
			if "/machines/"+m.id == path {
				fmt.Fprint(w, f.machineJSON(m))
				return
			}
		}
		f.problem(w, http.StatusNotFound, "not-found", "")
	case r.Method == http.MethodGet && path == "/drafts":
		if f.draft.id == "" {
			fmt.Fprint(w, `{"items":[]}`)
			return
		}
		fmt.Fprintf(w, `{"items":[%s]}`, f.draftJSON())
	case r.Method == http.MethodPost && path == "/drafts":
		var in apitypes.DraftInput
		_ = json.Unmarshal(body, &in)
		f.draft.id, f.draft.cluster, f.draft.title, f.draft.state, f.draft.rev = id.New(id.Draft), in.Cluster, in.Title, "open", 1
		w.Header().Set("ETag", f.etag())
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, f.draftJSON())
	case r.Method == http.MethodGet && f.draft.id != "" && path == "/drafts/"+f.draft.id:
		w.Header().Set("ETag", f.etag())
		fmt.Fprint(w, f.draftJSON())
	case r.Method == http.MethodGet && path == "/assignments":
		heads := f.heads
		if f.headFirst && len(f.machines) > 0 {
			heads = append(slices.Clone(heads), f.machines[0].id)
		}
		items := make([]string, 0, len(heads))
		for _, m := range heads {
			items = append(items, fmt.Sprintf(`{"id":"asg_%s","cluster":%q,"machine":%q,"headRevision":1,"revision":"asr_OB","createdAt":"2026-11-01T06:00:00Z"}`, m, f.draft.cluster, m))
		}
		if f.badHead {
			items = append(items, `7`) // an item the client cannot read as an assignment
		}
		fmt.Fprintf(w, `{"items":[%s]}`, strings.Join(items, ","))
	case r.Method == http.MethodPut && f.draft.id != "" && strings.HasPrefix(path, "/drafts/"+f.draft.id+"/assignments/"):
		if f.assignWrites++; f.assignWrites == f.failAssign {
			f.problem(w, http.StatusUnprocessableEntity, "validation-failed", "")
			return
		}
		if r.Header.Get("If-Match") != f.etag() {
			f.problem(w, http.StatusPreconditionFailed, "precondition-failed", "")
			return
		}
		f.draft.rev++
		f.assigned = append(f.assigned, strings.TrimPrefix(path, "/drafts/"+f.draft.id+"/assignments/"))
		w.Header().Set("ETag", f.etag())
		fmt.Fprint(w, `{}`)
	case r.Method == http.MethodPost && path == "/ingestions":
		f.startImport(w, r, body)
	case r.Method == http.MethodGet && path == "/ingestions":
		var items []string
		for _, i := range f.ings {
			if i.machine == r.URL.Query().Get("machine") {
				items = append(items, f.ingJSON(i))
			}
		}
		fmt.Fprintf(w, `{"items":[%s]}`, strings.Join(items, ","))
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/ingestions/"):
		for _, i := range f.ings {
			if "/ingestions/"+i.id == path {
				fmt.Fprint(w, f.ingJSON(i))
				return
			}
		}
		f.problem(w, http.StatusNotFound, "not-found", "")
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/operations/"):
		f.operation(w, r, strings.TrimPrefix(path, "/operations/"))
	default:
		f.problem(w, http.StatusNotFound, "not-found", "")
	}
}

func (f *apiFake) startImport(w http.ResponseWriter, r *http.Request, body []byte) {
	var in apitypes.IngestionInput
	_ = json.Unmarshal(body, &in)
	if r.Header.Get("If-Match") != f.etag() {
		f.problem(w, http.StatusPreconditionFailed, "precondition-failed", "")
		return
	}
	i := obIngestion{id: id.New(id.Ingestion), machine: in.Machine, draft: in.Draft, op: id.New(id.Operation), epoch: f.epoch()}
	f.starts++
	switch {
	case f.failImportAt != 0 && f.starts == f.failImportAt:
		i.state, i.events = "abandoned", [][2]string{{"started", `{"type":"started"}`}, {"failed", `{"type":"failed","code":"validation-failed"}`}}
		i.result = "FAILED"
	case f.pauseFirst && f.released == 0 && in.Review != nil && *in.Review:
		i.state, i.events = "paused", [][2]string{{"started", `{"type":"started"}`}, {"staged", `{"type":"staged"}`}, {"paused", `{"type":"paused","generation":1}`}}
		i.result = "RUNNING"
	default:
		f.draft.rev++
		i.state, i.events = "released", [][2]string{{"started", `{"type":"started"}`}, {"succeeded", `{"type":"succeeded"}`}}
		i.result = fmt.Sprintf(`{"draft":%q,"draftRevision":%d,"importBaseRevision":"ibr_OB"}`, in.Draft, f.draft.rev)
		f.released++
		if f.afterImport != nil {
			f.afterImport(f.released, f)
		}
	}
	f.ings = append(f.ings, i)
	w.WriteHeader(http.StatusAccepted)
	fmt.Fprintf(w, `{"ingestion":%q,"operation":%q}`, i.id, i.op)
}

func (f *apiFake) operation(w http.ResponseWriter, r *http.Request, rest string) {
	op, events, _ := strings.Cut(rest, "/")
	var ing *obIngestion
	for k := range f.ings {
		if f.ings[k].op == op {
			ing = &f.ings[k]
		}
	}
	if ing == nil {
		f.problem(w, http.StatusNotFound, "not-found", "")
		return
	}
	if events == "events" {
		if r.Header.Get("Accept") == "text/event-stream" {
			w.Header().Set("Content-Type", "text/event-stream")
			for n, e := range ing.events {
				fmt.Fprintf(w, "id: %s:%d\nevent: %s\ndata: %s\n\n", f.epoch(), n+1, e[0], e[1])
			}
			fmt.Fprint(w, ": keep-alive\n\n")
			return
		}
		var items []string
		for n, e := range ing.events {
			items = append(items, fmt.Sprintf(`{"id":"%s:%d","at":"2026-11-01T06:00:00Z","type":%q,"data":%s}`, f.epoch(), n+1, e[0], e[1]))
		}
		fmt.Fprintf(w, `{"items":[%s]}`, strings.Join(items, ","))
		return
	}
	state, result, problem := "succeeded", ing.result, "null"
	switch ing.result {
	case "FAILED":
		state, result, problem = "failed", "null", `{"type":"urn:bronzeward:problem:validation-failed","title":"OB","status":422}`
	case "RUNNING":
		state, result = "running", "null"
	}
	fmt.Fprintf(w, `{"id":%q,"kind":"ingest","state":%q,"subject":{"draft":%q,"draftRevision":1},"result":%s,"error":%s,`+
		`"createdAt":"2026-11-01T06:00:00Z","epoch":%q,"lastEvent":%d}`, op, state, ing.draft, result, problem, cmp.Or(ing.epoch, "ep_OB-1"), len(ing.events))
}

// onboardEnv is one test's world.
type onboardEnv struct {
	t        *testing.T
	api      *apiFake
	file     string // the talosconfig
	result   discover.Result
	answered string   // the endpoint the stub says answered, as discoverCluster returns it
	calls    []string // "context|endpoint" of each discovery call
	given    [][]byte
}

var obTwoMembers = discover.Result{
	ClusterID: "talos-cluster-1", Version: "v1.14.5", Contract: "v1.14", Supported: true,
	KubernetesEndpoint: "https://10.0.0.1:6443",
	Members: []discover.Member{
		{NodeID: "node-1", Hostname: "cp-1", Address: "10.0.0.1", Role: "controlplane", SMBIOSUUID: "11111111-2222-3333-4444-555555555555", Platform: "metal", Answered: true},
		{NodeID: "node-2", Hostname: "w-1", Address: "10.0.0.2", Role: "worker", SMBIOSUUID: "66666666-7777-8888-9999-000000000000", Platform: "metal", Answered: true},
	},
}

func newOnboard(t *testing.T) *onboardEnv {
	t.Helper()
	e := &onboardEnv{t: t, api: &apiFake{roles: `{"kind":"human","principal":"h_OB","roles":["viewer","author","publisher","warden"]}`}, result: obTwoMembers}
	api := httptest.NewServer(e.api)
	t.Cleanup(api.Close)
	automationContext(t, api.URL)
	e.file = filepath.Join(t.TempDir(), "talosconfig")
	if err := os.WriteFile(e.file, []byte(twoContextTalosconfig()), 0o600); err != nil {
		t.Fatal(err)
	}
	old, oldMargin := discoverCluster, leaseMargin
	discoverCluster = func(_ context.Context, tc []byte, contextName, endpoint string) (discover.Result, string, error) {
		e.calls, e.given = append(e.calls, contextName+"|"+endpoint), append(e.given, tc)
		// Like discoverEach: a typed endpoint is the one named, else the stub's own answer.
		return e.result, cmp.Or(endpoint, e.answered), nil
	}
	leaseMargin = 0
	t.Cleanup(func() { discoverCluster, leaseMargin = old, oldMargin })
	return e
}

// base is the flags every successful run carries.
func (e *onboardEnv) base() []string {
	return []string{"cluster", "onboard", "--talosconfig", e.file, "--name", "lab", "--kubernetes-endpoint", "proposed"}
}

func (e *onboardEnv) run(extra ...string) (int, string, string) {
	e.t.Helper()
	var o, er bytes.Buffer
	code := run(append(e.base(), extra...), &o, &er)
	return code, o.String(), er.String()
}

// runArgs runs exactly args.
func (e *onboardEnv) runArgs(args ...string) (int, string, string) {
	e.t.Helper()
	var o, er bytes.Buffer
	code := run(args, &o, &er)
	return code, o.String(), er.String()
}

// requests is every request any stand-in saw: nothing may have been sent when a usage error ends the command.
func (e *onboardEnv) requests() int {
	e.api.mu.Lock()
	defer e.api.mu.Unlock()
	return len(e.api.log) + len(e.calls)
}

// everything is every byte a command printed, with the request bodies the stand-ins kept.
func (e *onboardEnv) noneOf(marker string, outputs ...string) {
	e.t.Helper()
	for _, o := range outputs {
		if strings.Contains(o, marker) {
			e.t.Errorf("output holds %q: %q", marker, o)
		}
	}
}
