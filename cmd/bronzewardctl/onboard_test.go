package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
	"github.com/ginsys/bronzeward/internal/talos/discover"
)

// The tests of `cluster onboard` (ginsys/bronzeward#833), each over the stand-ins of
// onboard_fake_test.go: a fake API server and a stub discovery.

// TestOnboardUsageErrorsSendNothing: a missing or refused flag is exit 2 and names the flag, before
// the identity read, any dial and any write. The API and the discovery record no request.
// Written first and red: the command did not exist.
func TestOnboardUsageErrorsSendNothing(t *testing.T) {
	e := newOnboard(t)
	key := filepath.Join(t.TempDir(), "machine-config")
	if err := os.WriteFile(key, []byte("machine: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	without := func(drop ...string) []string {
		var out []string
		skip := map[string]bool{}
		for _, d := range drop {
			skip[d] = true
		}
		base := e.base()
		for i := 0; i < len(base); i++ {
			if skip[base[i]] {
				if i+1 < len(base) && !strings.HasPrefix(base[i+1], "--") {
					i++
				}
				continue
			}
			out = append(out, base[i])
		}
		return out
	}
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"no talosconfig", without("--talosconfig"), "--talosconfig"},
		{"no name", without("--name"), "--name"},
		{"no kubernetes endpoint", without("--kubernetes-endpoint"), "--kubernetes-endpoint"},
		{"a kubernetes endpoint that is not https", append(without("--kubernetes-endpoint"), "--kubernetes-endpoint", "http://k8s.example:6443"), "https"},
		{"a first key kind without its file", append(e.base(), "--first-key-kind", "machine-config"), "--first-key-file"},
		{"a first key file without its kind", append(e.base(), "--first-key-file", key), "--first-key-kind"},
		{"a first key kind that is the default", append(e.base(), "--first-key-kind", "talosconfig", "--first-key-file", key), "--first-key-kind"},
		{"a first key kind that is unknown", append(e.base(), "--first-key-kind", "bogus", "--first-key-file", key), "--first-key-kind"},
		{"skip-first-key with a first key file", append(e.base(), "--skip-first-key", "--first-key-kind", "machine-config", "--first-key-file", key), "--skip-first-key"},
		{"a first key file that cannot be read", append(e.base(), "--first-key-kind", "machine-config", "--first-key-file", key+"-absent"), "--first-key-file"},
		{"an unknown talos context", append(e.base(), "--talos-context", "nope"), "--talos-context"},
		{"review with transient staging", append(e.base(), "--review", "--staging", "transient"), "--review"},
		{"a bad staging", append(e.base(), "--staging", "bogus"), "--staging"},
		{"no-wait", append(e.base(), "--no-wait"), "--no-wait"},
		{"idempotency key", append(e.base(), "--idempotency-key", "k"), "--idempotency-key"},
		{"expect epoch", append(e.base(), "--expect-epoch", "x"), "--expect-epoch"},
		{"expect principal", append(e.base(), "--expect-principal", "x"), "--expect-principal"},
		{"if-match", append(e.base(), "--if-match", "x"), "--if-match"},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, out, errOut := e.runArgs(c.args...)
			if code != 2 || !strings.Contains(errOut, c.want) || e.requests() != 0 {
				t.Errorf("exit %d, stdout %q, stderr %q, %d requests; want exit 2 naming %q and no request", code, out, errOut, e.requests(), c.want)
			}
		})
	}
}

// TestOnboardFullRun: a two-member cluster is recorded, the first key is sent once with the exact
// document, to the first control-plane member's address, after the machines and before the draft; one
// draft is created and both imports are released.
func TestOnboardFullRun(t *testing.T) {
	e := newOnboard(t)
	code, out, errOut := e.run()
	if code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	a := e.api
	if len(a.clusters) != 1 || len(a.machines) != 2 || a.draft.title != "onboard lab" || len(a.ings) != 2 {
		t.Fatalf("recorded %d clusters, %d machines, draft %q, %d imports", len(a.clusters), len(a.machines), a.draft.title, len(a.ings))
	}
	cl := a.clusters[0]
	if cl.Name != "lab" || cl.Endpoint != "https://10.0.0.1:6443" || cl.Contract != "v1.14" || cl.TalosClusterId != "talos-cluster-1" {
		t.Errorf("the cluster was recorded as %+v", cl)
	}
	want := []string{"POST /clusters", "POST /machines", "POST /machines", "POST /clusters/" + cl.Id + "/first-keys", "POST /drafts", "POST /ingestions", "POST /ingestions", "PUT /drafts/" + a.draft.id + "/assignments/" + a.machines[0].id, "PUT /drafts/" + a.draft.id + "/assignments/" + a.machines[1].id}
	if got := a.writes(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("writes %q; want %q", got, want)
	}
	if !strings.Contains(a.posts[1], `"talosEndpoint":"10.0.0.1"`) || !strings.Contains(a.posts[1], `"smbiosUuid":"11111111-2222-3333-4444-555555555555"`) {
		t.Errorf("the first machine was sent as %q", a.posts[1])
	}
	// One first key: the talosconfig cut to its current context, tried at the control-plane member's address.
	doc, err := discover.OneContext([]byte(twoContextTalosconfig()), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(a.keys) != 1 || a.keys[0].in.Kind != "talosconfig" || a.keys[0].in.Endpoint != "10.0.0.1" || a.keys[0].in.Document != string(doc) {
		t.Fatalf("first keys sent %+v; want one talosconfig, the one context, for 10.0.0.1", a.keys)
	}
	if len(e.calls) != 1 || e.calls[0] != "|" {
		t.Errorf("discovery calls %q; want one, with no context and no endpoint", e.calls)
	}
	for _, line := range []string{"Cluster " + cl.Id + ": created", "First key: stored", "Draft " + a.draft.id + " (onboard lab)"} {
		if !strings.Contains(out, line) {
			t.Errorf("stdout lacks %q:\n%s", line, out)
		}
	}
	for _, m := range a.machines {
		if !strings.Contains(out, m.id) {
			t.Errorf("stdout lacks the machine %s:\n%s", m.id, out)
		}
	}
	if strings.Count(out, "released") != 2 || !strings.Contains(out, "Next:") {
		t.Errorf("stdout lacks two released imports and a next step:\n%s", out)
	}
	for _, marker := range []string{b64(plantedKeyA), b64(plantedKeyB), plantedKeyA} {
		e.noneOf(marker, out, errOut)
	}
}

// TestOnboardJSONIsOneObject: -o json prints one object, once, at the end, with the cluster, the
// first key, the draft and each machine with its add and its import. The 202 answer of an import never
// reaches standard output.
func TestOnboardJSONIsOneObject(t *testing.T) {
	e := newOnboard(t)
	code, out, errOut := e.run("-o", "json")
	if code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	dec := json.NewDecoder(strings.NewReader(out))
	var obj onboarding
	if err := dec.Decode(&obj); err != nil {
		t.Fatalf("stdout is not one object: %v\n%s", err, out)
	}
	if _, err := dec.Token(); err != io.EOF {
		t.Errorf("stdout holds more than one value:\n%s", out)
	}
	if strings.Contains(out, `"ingestion"`) || strings.Contains(out, `"operation"`) {
		t.Errorf("an import's 202 answer reached stdout:\n%s", out)
	}
	if obj.Cluster.State != "created" || obj.Cluster.ID != e.api.clusters[0].Id || obj.FirstKey.State != "stored" || obj.Draft == nil || obj.Draft.ID != e.api.draft.id {
		t.Errorf("object %+v", obj)
	}
	if len(obj.Machines) != 2 {
		t.Fatalf("%d machines in the object", len(obj.Machines))
	}
	for i, m := range obj.Machines {
		if m.Node != obTwoMembers.Members[i].NodeID || m.Machine != e.api.machines[i].id || m.Add.State != "created" || m.Import.State != "released" || m.Import.Command != "" || m.Import.Error != "" {
			t.Errorf("machine %d: %+v", i, m)
		}
	}
	if !strings.Contains(out, `"firstKey"`) {
		t.Errorf("the object has no firstKey step:\n%s", out)
	}
	for _, marker := range []string{b64(plantedKeyA), b64(plantedKeyB)} {
		e.noneOf(marker, out, errOut)
	}
}

// TestOnboardNamesMissingSecretParts: what the first key's answer says the stored secrets set lacks is
// printed under the first-key line and is in the JSON object; a whole set adds nothing
// (ginsys/bronzeward#1483).
func TestOnboardNamesMissingSecretParts(t *testing.T) {
	answer := func(missing string) func(int, http.ResponseWriter) {
		return func(_ int, w http.ResponseWriter) {
			fmt.Fprintf(w, `{"cluster":"cl_SYNTH","kind":"talosconfig","replaced":false,"secretsMissing":%s,"caKeyVersion":{"version":1,"createdTime":"2026-11-19T21:00:00Z"}}`, missing)
		}
	}
	e := newOnboard(t)
	e.api.keyAnswer = answer(`["etcd-ca","bootstrap-token"]`)
	code, out, errOut := e.run()
	if code != 0 || !strings.Contains(out, "First key: stored\n  The stored secrets set lacks: etcd-ca, bootstrap-token.") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	e = newOnboard(t)
	e.api.keyAnswer = answer(`["etcd-ca"]`)
	if _, out, _ = e.run("-o", "json"); !strings.Contains(out, `"secretsMissing"`) || !strings.Contains(out, `"etcd-ca"`) {
		t.Errorf("the object does not name the missing part:\n%s", out)
	}
	e = newOnboard(t)
	e.api.keyAnswer = answer(`[]`)
	if _, out, _ = e.run(); strings.Contains(out, "secrets set") {
		t.Errorf("a whole set is mentioned:\n%s", out)
	}
}

// TestOnboardUsesTheChosenContext:without --talos-context the run uses the file's current context A;
// with it, B. Either way the first key holds one context, with the chosen name, and no byte of the other
// context's key.
func TestOnboardUsesTheChosenContext(t *testing.T) {
	for _, c := range []struct {
		flag, ctx, keep, drop string
	}{
		{"", "a", plantedKeyA, plantedKeyB},
		{"b", "b", plantedKeyB, plantedKeyA},
	} {
		t.Run("context "+c.ctx, func(t *testing.T) {
			e := newOnboard(t)
			args := []string{}
			if c.flag != "" {
				args = append(args, "--talos-context", c.flag)
			}
			if code, out, errOut := e.run(args...); code != 0 {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
			}
			if len(e.calls) != 1 || e.calls[0] != c.flag+"|" {
				t.Errorf("discovery calls %q; want one with context %q", e.calls, c.flag)
			}
			if len(e.api.keys) != 1 {
				t.Fatalf("%d first keys sent, want one", len(e.api.keys))
			}
			doc := e.api.keys[0].in.Document
			if !strings.HasPrefix(doc, "context: "+c.ctx+"\n") || strings.Count(doc, "ca: ") != 1 || !strings.Contains(doc, b64(c.keep)) {
				t.Errorf("the sent document is not one context %q with its key:\n%s", c.ctx, doc)
			}
			e.noneOf(b64(c.drop), e.api.posts...)
			e.noneOf(c.drop, e.api.posts...)
		})
	}
}

// TestOnboardSecondRunWritesNothingNew: after a full run, a second one with --skip-first-key changes no
// state, sends no first key, creates no draft and starts no import. Its cluster and machine POSTs are
// each answered 409, which is how it finds what exists; the flags are not applied to the existing
// cluster.
func TestOnboardSecondRunWritesNothingNew(t *testing.T) {
	e := newOnboard(t)
	if code, out, errOut := e.run(); code != 0 {
		t.Fatalf("first run: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	before := len(e.api.writes())
	rev, ings, keys := e.api.draft.rev, len(e.api.ings), len(e.api.keys)
	args := []string{"cluster", "onboard", "--talosconfig", e.file, "--name", "another-name", "--kubernetes-endpoint", "https://elsewhere:6443", "--skip-first-key"}
	code, out, errOut := e.runArgs(args...)
	if code != 0 {
		t.Fatalf("second run: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	later := e.api.writes()[before:]
	if strings.Join(later, ",") != "POST /clusters,POST /machines,POST /machines" {
		t.Errorf("second run's writes %q; want the three refused creates only", later)
	}
	if len(e.api.clusters) != 1 || len(e.api.machines) != 2 || e.api.draft.rev != rev || len(e.api.ings) != ings || len(e.api.keys) != keys {
		t.Errorf("the second run changed state: %d clusters, %d machines, draft revision %d, %d imports, %d first keys", len(e.api.clusters), len(e.api.machines), e.api.draft.rev, len(e.api.ings), len(e.api.keys))
	}
	for _, want := range []string{"existing", "lab", "skipped", "https://10.0.0.1:6443", "(onboard lab): existing"} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "another-name") {
		t.Errorf("the flags were applied to the existing cluster:\n%s", out)
	}
}

// TestOnboardFirstKey: the first key is the step after the machines and before the draft, sent to the
// route of the recorded cluster once; --skip-first-key sends no first-key request at all and the rest of
// the run is the same.
func TestOnboardFirstKey(t *testing.T) {
	for _, skip := range []bool{false, true} {
		e := newOnboard(t)
		var extra []string
		if skip {
			extra = append(extra, "--skip-first-key")
		}
		code, out, errOut := e.run(extra...)
		if code != 0 {
			t.Fatalf("skip %v: exit %d, stdout %q, stderr %q", skip, code, out, errOut)
		}
		var sawKey, sawDraft bool
		for _, w := range e.api.writes() {
			switch {
			case strings.HasSuffix(w, "/first-keys"):
				sawKey = true
				if sawDraft || w != "POST /clusters/"+e.api.clusters[0].Id+"/first-keys" {
					t.Errorf("skip %v: first key %q sent after the draft or to another cluster", skip, w)
				}
			case w == "POST /drafts":
				sawDraft = true
			}
		}
		if sawKey == skip || len(e.api.keys) != map[bool]int{false: 1, true: 0}[skip] || len(e.api.ings) != 2 {
			t.Errorf("skip %v: %d first keys, %d imports; want %d and 2", skip, len(e.api.keys), len(e.api.ings), map[bool]int{false: 1, true: 0}[skip])
		}
	}
}

// TestOnboardRerunReplacesTheFirstKey: a rerun with the default flags supplies the first key again; where
// the server reads a stored key, the route answers that it replaced one, and the command says so; the
// draft and the imports of the first run stand and nothing is created twice.
func TestOnboardRerunReplacesTheFirstKey(t *testing.T) {
	e := newOnboard(t)
	if code, out, errOut := e.run(); code != 0 {
		t.Fatalf("first run: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	ings, rev := len(e.api.ings), e.api.draft.rev
	code, out, errOut := e.run()
	if code != 0 || len(e.api.keys) != 2 || len(e.api.ings) != ings || e.api.draft.rev != rev {
		t.Errorf("rerun: exit %d, %d first keys, %d imports, draft revision %d; want 0, 2, %d and %d", code, len(e.api.keys), len(e.api.ings), e.api.draft.rev, ings, rev)
	}
	if !strings.Contains(out, "First key: replaced") {
		t.Errorf("stdout lacks the replaced first key:\n%s%s", out, errOut)
	}
}

// TestOnboardOtherFirstKey: --first-key-kind and --first-key-file send that document instead of the
// talosconfig, as that kind, to the same member address; the rerun command a stopped run prints names
// the pair.
func TestOnboardOtherFirstKey(t *testing.T) {
	e := newOnboard(t)
	const planted = "machine: {token: PLANTED-MACHINE-CONFIG}\n"
	key := filepath.Join(t.TempDir(), "controlplane.yaml")
	if err := os.WriteFile(key, []byte(planted), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := e.run("--first-key-kind", "machine-config", "--first-key-file", key); code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if len(e.api.keys) != 1 || e.api.keys[0].in.Kind != "machine-config" || e.api.keys[0].in.Document != planted || e.api.keys[0].in.Endpoint != "10.0.0.1" {
		t.Fatalf("first keys sent %+v; want the machine configuration for 10.0.0.1", e.api.keys)
	}
	// A run stopped after the first key's refusal names the pair in its rerun command, not the default.
	e2 := newOnboard(t)
	e2.api.keyAnswer = func(_ int, w http.ResponseWriter) {
		refuse(http.StatusUnprocessableEntity, "validation-failed", `,"rule":"first-key-unusable"`)(0, w, nil)
	}
	_, out, _ := e2.run("--first-key-kind", "machine-config", "--first-key-file", key)
	if !strings.Contains(out, "--first-key-kind machine-config --first-key-file '"+key+"'") {
		t.Errorf("the rerun command lacks the first key pair:\n%s", out)
	}
}

// TestOnboardNamesMachines: a machine is named by the hostname its node reports, lowercased
// (operator experience §5.2); a node whose hostname is no valid name, or none, is recorded unnamed and
// its line says why, in words, so that no hostname is dropped without a word.
func TestOnboardNamesMachines(t *testing.T) {
	e := newOnboard(t)
	r := obTwoMembers
	r.Members = append([]discover.Member(nil), obTwoMembers.Members...)
	r.Members[0].Hostname = "Alcorak.Office.Ginsys.Net"
	r.Members[1].Hostname = "W_2"
	r.Members = append(r.Members, discover.Member{NodeID: "node-3", Address: "10.0.0.3", Role: "worker", Platform: "metal", Answered: true})
	e.result = r
	code, out, errOut := e.run("--no-import")
	if code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	a := e.api
	if len(a.posts) < 4 {
		t.Fatalf("%d writes: %q", len(a.posts), a.posts)
	}
	if !strings.Contains(a.posts[1], `"name":"alcorak.office.ginsys.net"`) {
		t.Errorf("the first machine was sent as %q; want the hostname lowercased as its name", a.posts[1])
	}
	for i, p := range a.posts[2:4] {
		if strings.Contains(p, `"name"`) {
			t.Errorf("machine %d was sent as %q; want no name", i+2, p)
		}
	}
	for _, line := range []string{
		"(named by its hostname in lower case)",
		`(no name: the hostname "W_2" is not a valid name)`,
		"(no name: the node reported no hostname)",
	} {
		if !strings.Contains(out, line) {
			t.Errorf("stdout lacks %q:\n%s", line, out)
		}
	}
}

// TestOnboardNameHeldByAnotherMachine: two nodes that report one hostname (a replaced node whose old
// record keeps the name) are both recorded: the first is named, the second is recorded without a name and
// says which machine holds it, and the run goes on to the end.
func TestOnboardNameHeldByAnotherMachine(t *testing.T) {
	e := newOnboard(t)
	r := obTwoMembers
	r.Members = append([]discover.Member(nil), obTwoMembers.Members...)
	r.Members[0].Hostname = "alcorak.office.ginsys.net"
	r.Members[1].Hostname = "alcorak.office.ginsys.net"
	e.result = r
	code, out, errOut := e.run("--no-import", "-o", "json")
	if code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	var obj onboarding
	if err := json.Unmarshal([]byte(out), &obj); err != nil || len(obj.Machines) != 2 {
		t.Fatalf("stdout %q (%v); want two machines", out, err)
	}
	first, second := obj.Machines[0], obj.Machines[1]
	if first.Name != "alcorak.office.ginsys.net" || first.Add.State != obCreated {
		t.Errorf("first machine %+v; want it created and named by its hostname", first)
	}
	if second.Add.State != obCreated || second.Name != "" || second.Machine == "" {
		t.Errorf("second machine %+v; want it created, with no name", second)
	}
	if want := `the name "alcorak.office.ginsys.net" is already held by another machine`; !strings.Contains(second.NameNote, want) {
		t.Errorf("second machine's nameNote %q; want it to say %q", second.NameNote, want)
	}
	if strings.Contains(second.NameNote, "mch_") || second.NameHeldBy != first.Machine {
		t.Errorf("second machine's nameNote %q and nameHeldBy %q; want no identifier in the note and the first machine's %q for a script", second.NameNote, second.NameHeldBy, first.Machine)
	}
	var posts int
	for _, p := range e.api.writes() {
		if strings.HasPrefix(p, "POST /machines") {
			posts++
		}
	}
	if posts != 3 {
		t.Errorf("%d machine writes, want 3 (the first, the second with its name refused, the second again without)", posts)
	}
}

// TestNameRefusal: only a refusal of a name that was sent is a reason to record the machine unnamed.
func TestNameRefusal(t *testing.T) {
	problem := func(code string) error {
		return &client.Problem{Status: 400, Doc: map[string]any{"type": "urn:bronzeward:problem:" + code, "machine": "mch_HOLDER"}}
	}
	for _, c := range []struct {
		what         string
		err          error
		name         string
		want, holder string
	}{
		{"a name another machine holds", problem("name-in-use"), "cp-1", `no name: the name "cp-1" is already held by another machine of the cluster; rename that machine, then name this one`, "mch_HOLDER"},
		{"a grammar the server does not take", problem("invalid-request"), "a.b", `no name: the server refused the hostname "a.b" as a name`, ""},
		// §6 item 8: a name that holds a quote, a tab and ESC cannot close its quotes or reach the terminal as itself.
		{"a held name with a quote, tab and ESC", problem("name-in-use"), "a\"b\tc\x1b", `no name: the name "a\x22b\x09c\x1b" is already held by another machine of the cluster; rename that machine, then name this one`, "mch_HOLDER"},
		{"a refused name with a quote, tab and ESC", problem("invalid-request"), "a\"b\tc\x1b", `no name: the server refused the hostname "a\x22b\x09c\x1b" as a name`, ""},
		{"another refusal", problem("forbidden"), "cp-1", "", ""},
		{"no refusal", nil, "cp-1", "", ""},
		{"a refusal when no name was sent", problem("invalid-request"), "", "", ""},
		{"an error that is no problem", errors.New("boom"), "cp-1", "", ""},
	} {
		if got, holder := nameRefusal(c.err, c.name); got != c.want || holder != c.holder {
			t.Errorf("%s: nameRefusal = %q, %q; want %q, %q", c.what, got, holder, c.want, c.holder)
		}
	}
}

// TestOnboardSkipFirstKeyNeedsNoControlPlaneAddress: the address of the first control-plane member
// carries the first key and nothing else, so a run that sends none is not refused for lacking it.
func TestOnboardSkipFirstKeyNeedsNoControlPlaneAddress(t *testing.T) {
	e := newOnboard(t)
	r := obTwoMembers
	r.Members = append([]discover.Member(nil), obTwoMembers.Members...)
	r.Members[0] = discover.Member{NodeID: "node-1", Hostname: "cp-1", Address: "10.0.0.1", Role: "controlplane"}
	e.result = r
	code, out, errOut := e.run("--skip-first-key", "--no-import")
	if code != 0 || len(e.api.keys) != 0 || strings.Contains(out+errOut, "no control-plane member answered") || !strings.Contains(out, "First key: skipped") {
		t.Errorf("exit %d, %d first keys, stdout %q, stderr %q; want 0, none, the first key skipped and no refusal for the address", code, len(e.api.keys), out, errOut)
	}
}

// TestOnboardFirstKeySaveFails: a first key the server stored stays stored in the report when keeping
// what the answers taught the context fails afterwards, as plan create's plan does: the run still ends
// with the error, and its rerun command skips the key, which a repeat would replace.
func TestOnboardFirstKeySaveFails(t *testing.T) {
	for _, c := range []struct{ name, body string }{
		{"a readable answer", `{"cluster":"cl_x","kind":"talosconfig","replaced":false,"caKeyVersion":{"version":1,"createdTime":"2026-11-19T21:00:00Z"}}`},
		{"an answer that is not JSON", `{`},
	} {
		e := newOnboard(t)
		e.api.keyAnswer = func(_ int, w http.ResponseWriter) {
			if err := os.WriteFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "bronzeward", "config.yaml"), []byte("{"), 0o600); err != nil {
				t.Error(err)
			}
			w.Header().Set("Bronzeward-Epoch", "ep_OB-2")
			_, _ = io.WriteString(w, c.body)
		}
		code, out, errOut := e.run()
		if code != 1 || len(e.api.keys) != 1 || !strings.Contains(out, "First key: stored") || !strings.Contains(out, "--skip-first-key") || !strings.Contains(errOut, "keeping the epoch") {
			t.Errorf("%s: exit %d, %d first keys, stdout %q, stderr %q; want 1, 1, the key stored, --skip-first-key in the rerun and the save failure reported", c.name, code, len(e.api.keys), out, errOut)
		}
	}
}

// TestOnboardRerunNamesTheEndpointThatAnswered: with no --endpoint and several listed, the command that carries
// on selects the endpoint that answered, so a rerun does not wait out the ones that did not.
func TestOnboardRerunNamesTheEndpointThatAnswered(t *testing.T) {
	e := newOnboard(t)
	e.answered = "10.0.0.2"
	e.api.keyAnswer = func(_ int, w http.ResponseWriter) {
		if err := os.WriteFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "bronzeward", "config.yaml"), []byte("{"), 0o600); err != nil {
			t.Error(err)
		}
		w.Header().Set("Bronzeward-Epoch", "ep_OB-2")
		_, _ = io.WriteString(w, `{"cluster":"cl_x","kind":"talosconfig","replaced":false,"caKeyVersion":{"version":1,"createdTime":"2026-11-19T21:00:00Z"}}`)
	}
	code, out, _ := e.run()
	if code != 1 || !strings.Contains(out, "--endpoint '10.0.0.2'") {
		t.Errorf("exit %d, stdout %q; want the rerun command to carry --endpoint '10.0.0.2'", code, out)
	}
}

// TestOnboardFirstKeyAnswers: each class of answer of the first-key route. A refusal the route decides
// before it stores anything is exit 1, naming the rule and nothing of the server's words; every other
// answer leaves the outcome unknown, exit 3. Exactly one first key is sent, nothing after it runs, and
// the cluster and the machines stay recorded.
func TestOnboardFirstKeyAnswers(t *testing.T) {
	for _, c := range []struct {
		name   string
		answer func(int, http.ResponseWriter, *http.Request)
		code   int
		state  string
		says   string
	}{
		{"a refusing rule", refuse(http.StatusUnprocessableEntity, "validation-failed", `,"rule":"first-key-no-ca-key"`), 1, "failed", "first-key-no-ca-key"},
		{"a key that could not be tried", refuse(http.StatusServiceUnavailable, "talos-access-unavailable", ""), 1, "failed", "could not be tried"},
		{"a refused role", refuse(http.StatusForbidden, "forbidden", ""), 1, "failed", "forbidden"},
		{"a 500", refuse(http.StatusInternalServerError, "internal-error", ""), 3, "unknown", "outcome unknown"},
		{"a conflict of a code the client does not know", refuse(http.StatusConflict, "BWSYNTH-new-error", ""), 3, "unknown", "outcome unknown"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newOnboard(t)
			e.api.keyAnswer = func(n int, w http.ResponseWriter) { c.answer(n, w, nil) }
			code, out, errOut := e.run("-o", "json")
			if code != c.code || !strings.Contains(out+errOut, c.says) {
				t.Errorf("exit %d, stdout %q, stderr %q; want %d and %q", code, out, errOut, c.code, c.says)
			}
			var obj onboarding
			if err := json.Unmarshal([]byte(out), &obj); err != nil {
				t.Fatalf("stdout is not the object: %v\n%s", err, out)
			}
			if obj.FirstKey.State != c.state || obj.FirstKey.Command == "" || obj.FirstKey.Error == "" || obj.Draft != nil {
				t.Errorf("first key %+v, draft %v; want state %q with its command and error, and no draft", obj.FirstKey, obj.Draft, c.state)
			}
			if len(e.api.keys) != 1 || e.api.draft.id != "" || len(e.api.ings) != 0 || len(e.api.clusters) != 1 || len(e.api.machines) != 2 {
				t.Errorf("%d first keys, draft %q, %d imports, %d clusters, %d machines", len(e.api.keys), e.api.draft.id, len(e.api.ings), len(e.api.clusters), len(e.api.machines))
			}
			// The run takes no repeat flags, so an unknown step names the command that carries on, with the
			// context used although none was typed.
			const carryOn = "cluster onboard takes no repeat flags; to carry on, run:\n  bronzewardctl --context lab cluster onboard --talosconfig "
			if c.state == "unknown" && !strings.Contains(errOut, carryOn) {
				t.Errorf("stderr %q; want %q", errOut, carryOn)
			}
			for _, marker := range []string{b64(plantedKeyA), b64(plantedKeyB), fkPlanted} {
				e.noneOf(marker, out, errOut)
			}
		})
	}
}

// TestOnboardStopsWhenNoControlPlaneAnswered: a cluster whose control-plane members did not answer has no
// address for the first key, so the run stops at discovery with exit 1 and sends nothing.
func TestOnboardStopsWhenNoControlPlaneAnswered(t *testing.T) {
	e := newOnboard(t)
	r := obTwoMembers
	r.Members = append([]discover.Member(nil), obTwoMembers.Members...)
	r.Members[0] = discover.Member{NodeID: "node-1", Hostname: "cp-1", Address: "10.0.0.1", Role: "controlplane"}
	e.result = r
	code, out, errOut := e.run()
	if code != 1 || len(e.api.writes()) != 0 || len(e.api.keys) != 0 || !strings.Contains(out+errOut, "no control-plane member answered") {
		t.Errorf("exit %d, writes %q, stdout %q, stderr %q; want 1, no write and the reason", code, e.api.writes(), out, errOut)
	}
}

// TestOnboardRerunAfterAFailure: a failure injected at each of four steps, then a rerun, ends in the
// state of an uninterrupted run.
func TestOnboardRerunAfterAFailure(t *testing.T) {
	state := func(e *onboardEnv) string {
		released := 0
		for _, i := range e.api.ings {
			if i.state == "released" {
				released++
			}
		}
		return strings.Join([]string{strconv.Itoa(len(e.api.clusters)), strconv.Itoa(len(e.api.machines)), e.api.draft.title, strconv.Itoa(e.api.draft.rev), strconv.Itoa(released)}, "/")
	}
	clean := newOnboard(t)
	if code, out, errOut := clean.run(); code != 0 {
		t.Fatalf("uninterrupted run: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	want := state(clean)
	for _, c := range []struct {
		name   string
		inject func(*onboardEnv)
		fix    func(*onboardEnv)
	}{
		{"after the cluster", func(e *onboardEnv) { e.api.failPost = map[string]int{"/machines": 1} }, func(e *onboardEnv) { e.api.failPost = nil }},
		{"after the first machine", func(e *onboardEnv) { e.api.failPost = map[string]int{"/machines": 2} }, func(e *onboardEnv) { e.api.failPost = nil }},
		{"the first key refused", func(e *onboardEnv) {
			e.api.keyAnswer = func(n int, w http.ResponseWriter) {
				refuse(http.StatusUnprocessableEntity, "validation-failed", `,"rule":"first-key-unusable"`)(n, w, nil)
			}
		}, func(e *onboardEnv) { e.api.keyAnswer = nil }},
		{"the first key lost", func(e *onboardEnv) {
			e.api.keyAnswer = func(n int, w http.ResponseWriter) {
				refuse(http.StatusInternalServerError, "internal-error", "")(n, w, nil)
			}
		}, func(e *onboardEnv) { e.api.keyAnswer = nil }},
		{"the second import failed", func(e *onboardEnv) { e.api.failImportAt = 2 }, func(e *onboardEnv) { e.api.failImportAt = 0 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newOnboard(t)
			c.inject(e)
			if code, out, errOut := e.run(); code == 0 {
				t.Fatalf("the injected failure did not stop the run: stdout %q, stderr %q", out, errOut)
			}
			c.fix(e)
			// The rerun supplies the first key again where the first run did not store one, and says
			// --skip-first-key where it stored it: the second state is that of an uninterrupted run too.
			args := e.base()
			if len(e.api.keys) > 0 && c.name == "the second import failed" {
				args = append(args, "--skip-first-key")
			}
			if code, out, errOut := e.runArgs(args...); code != 0 {
				t.Fatalf("rerun: exit %d, stdout %q, stderr %q", code, out, errOut)
			}
			if got := state(e); got != want {
				t.Errorf("state after the rerun %q; want %q, that of the uninterrupted run", got, want)
			}
		})
	}
}

// TestOnboardMachineInAnotherCluster: a machine already recorded in another cluster stops the command,
// names both cluster IDs, and leaves the first key and every later step undone.
func TestOnboardMachineInAnotherCluster(t *testing.T) {
	e := newOnboard(t)
	other := "cl_" + strings.Repeat("0", 26)
	e.api.machines = append(e.api.machines, obMachine{id: "mch_" + strings.Repeat("1", 26), cluster: other, key: "11111111-2222-3333-4444-555555555555", platform: "metal", endpoint: "10.0.0.1"})
	code, out, errOut := e.run()
	if code != 1 || !strings.Contains(out+errOut, other) || !strings.Contains(out+errOut, e.api.clusters[0].Id) {
		t.Errorf("exit %d, stdout %q, stderr %q; want 1 naming %s and %s", code, out, errOut, other, e.api.clusters[0].Id)
	}
	if len(e.api.keys) != 0 || e.api.draft.id != "" || len(e.api.ings) != 0 {
		t.Errorf("a later step ran: %d first keys, draft %q, %d imports", len(e.api.keys), e.api.draft.id, len(e.api.ings))
	}
}

// TestOnboardSendsNothingForACallerBelowWarden: a caller who is not a person with the warden role gets
// exit 1 that names the role, and nothing is written or dialled.
func TestOnboardSendsNothingForACallerBelowWarden(t *testing.T) {
	for _, roles := range []string{`{"kind":"human","principal":"h_OB","roles":["viewer","author","publisher"]}`, `{"kind":"service","principal":"svc_OB","roles":["viewer","author","publisher"]}`} {
		e := newOnboard(t)
		e.api.roles = roles
		code, out, errOut := e.run()
		if code != 1 || !strings.Contains(out+errOut, "needs a warden signed in as a person") || len(e.api.writes()) != 0 || len(e.calls) != 0 {
			t.Errorf("roles %s: exit %d, stdout %q, stderr %q, writes %q, dials %d", roles, code, out, errOut, e.api.writes(), len(e.calls))
		}
	}
}

// TestOnboardStopsBeforeSendingWhenTheClusterCannotBeRecorded: a contract the machinery does not
// support, and a proposed Kubernetes endpoint that is missing or not https, are exit 1 and send nothing.
func TestOnboardStopsBeforeSendingWhenTheClusterCannotBeRecorded(t *testing.T) {
	for name, edit := range map[string]func(*discover.Result){
		"unsupported contract": func(r *discover.Result) { r.Supported = false },
		"no proposal":          func(r *discover.Result) { r.KubernetesEndpoint = "" },
		"proposal not https":   func(r *discover.Result) { r.KubernetesEndpoint = "http://10.0.0.1:6443" },
	} {
		t.Run(name, func(t *testing.T) {
			e := newOnboard(t)
			edit(&e.result)
			code, out, errOut := e.run()
			if code != 1 || len(e.api.writes()) != 0 {
				t.Errorf("exit %d, stdout %q, stderr %q, writes %q", code, out, errOut, e.api.writes())
			}
		})
	}
}

// TestOnboardKubernetesEndpointGiven: an https URL is sent as it is, in place of the proposal.
func TestOnboardKubernetesEndpointGiven(t *testing.T) {
	e := newOnboard(t)
	args := append(e.base()[:6:6], "--kubernetes-endpoint", "https://k8s.lab.example:6443")
	if code, out, errOut := e.runArgs(args...); code != 0 || e.api.clusters[0].Endpoint != "https://k8s.lab.example:6443" {
		t.Errorf("exit %d, stdout %q, stderr %q, endpoint %q", code, out, errOut, e.api.clusters[0].Endpoint)
	}
}

// TestOnboardMembersThatDidNotAnswer: a member that did not answer, or reported no platform, is listed as
// not recorded with the reason, and gets no machine and no import.
func TestOnboardMembersThatDidNotAnswer(t *testing.T) {
	e := newOnboard(t)
	r := obTwoMembers
	r.Members = append([]discover.Member(nil), obTwoMembers.Members...)
	r.Members[1] = discover.Member{NodeID: "node-2", Hostname: "w-1", Address: "10.0.0.2", Role: "worker"}
	e.result = r
	code, out, errOut := e.run()
	if code != 0 || len(e.api.machines) != 1 || len(e.api.ings) != 1 {
		t.Errorf("exit %d, %d machines, %d imports, stdout %q, stderr %q", code, len(e.api.machines), len(e.api.ings), out, errOut)
	}
	if !strings.Contains(out, "not recorded") || !strings.Contains(out, "did not answer") {
		t.Errorf("stdout lacks the not-recorded member:\n%s", out)
	}
}

// TestOnboardNoImport: --no-import stops after the first key, with no draft and no import.
func TestOnboardNoImport(t *testing.T) {
	e := newOnboard(t)
	code, out, errOut := e.run("--no-import")
	if code != 0 || e.api.draft.id != "" || len(e.api.ings) != 0 || len(e.api.keys) != 1 {
		t.Errorf("exit %d, draft %q, %d imports, %d first keys, stdout %q, stderr %q", code, e.api.draft.id, len(e.api.ings), len(e.api.keys), out, errOut)
	}
}

// TestOnboardReviewPause: with --review the first import pauses, the command exits 0 and prints the
// review, continue and rerun commands. A rerun before the continue stops at that paused import; after the
// continue, a rerun imports the next machine only.
func TestOnboardReviewPause(t *testing.T) {
	e := newOnboard(t)
	e.api.pauseFirst = true
	code, out, errOut := e.run("--review")
	if code != 0 || len(e.api.ings) != 1 || e.api.ings[0].state != "paused" {
		t.Fatalf("exit %d, %d imports, stdout %q, stderr %q; want 0 and one paused import", code, len(e.api.ings), out, errOut)
	}
	// A machine whose import is paused has none released, so the run stops at it and sends no assignment.
	if got := putsOf(e.api); len(got) != 0 {
		t.Errorf("a run that stopped at a paused import wrote assignments for %q; want none", got)
	}
	paused := e.api.ings[0].id
	for _, want := range []string{"import review " + paused, "import continue " + paused, "cluster onboard", "paused"} {
		if !strings.Contains(strings.ReplaceAll(out, "'", ""), want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	skip := []string{"cluster", "onboard", "--talosconfig", e.file, "--name", "lab", "--kubernetes-endpoint", "proposed", "--skip-first-key", "--review"}
	if code, out, errOut := e.runArgs(skip...); code != 0 || len(e.api.ings) != 1 || !strings.Contains(out, "import status") {
		t.Errorf("rerun before the continue: exit %d, %d imports, stdout %q, stderr %q; want a stop at the paused import", code, len(e.api.ings), out, errOut)
	}
	// The operator continues it: the import is released into the draft.
	e.api.mu.Lock()
	e.api.ings[0].state = "released"
	e.api.draft.rev++
	e.api.released++
	e.api.mu.Unlock()
	if code, out, errOut := e.runArgs(skip...); code != 0 || len(e.api.ings) != 2 || e.api.ings[1].machine != e.api.machines[1].id {
		t.Errorf("rerun after the continue: exit %d, %d imports, stdout %q, stderr %q; want the second machine imported only", code, len(e.api.ings), out, errOut)
	}
	// Both imports are released now, so each machine gets its assignment, and only now.
	if got := putsOf(e.api); len(got) != 2 {
		t.Errorf("after both imports were released the assignment writes were %q; want one for each machine", got)
	}
}

// TestOnboardDraftMovedBetweenImports: a write to the draft after the first import stops the command with
// no retry: the second machine is not imported, and the kept ETag is not taken over that edit.
func TestOnboardDraftMovedBetweenImports(t *testing.T) {
	e := newOnboard(t)
	e.api.afterImport = func(n int, f *apiFake) {
		if n == 1 {
			f.draft.rev++
		}
	}
	code, out, errOut := e.run()
	if code != 1 || len(e.api.ings) != 1 || !strings.Contains(out+errOut, "another write followed") {
		t.Errorf("exit %d, %d imports, stdout %q, stderr %q; want 1, one import and the other write named", code, len(e.api.ings), out, errOut)
	}
	if !strings.Contains(out, "not-run") {
		t.Errorf("stdout does not show the second import as not-run:\n%s", out)
	}
}

// TestOnboardFailedImportStops: an import that ends failed stops the command (exit 4) and the later
// machines are not-run.
func TestOnboardFailedImportStops(t *testing.T) {
	e := newOnboard(t)
	e.api.failImportAt = 1
	code, out, errOut := e.run()
	if code != 4 || len(e.api.ings) != 1 || !strings.Contains(out, "not-run") {
		t.Errorf("exit %d, %d imports, stdout %q, stderr %q; want 4, one import and a not-run import", code, len(e.api.ings), out, errOut)
	}
}

// TestOnboardHeldImportStops: a machine whose import into the draft is held stops the command with exit 1
// and names import status.
func TestOnboardHeldImportStops(t *testing.T) {
	e := newOnboard(t)
	if code, out, errOut := e.run("--no-import"); code != 0 {
		t.Fatalf("setup: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	e.api.mu.Lock()
	e.api.draft.id, e.api.draft.cluster, e.api.draft.title, e.api.draft.state, e.api.draft.rev = "drf_"+strings.Repeat("2", 26), e.api.clusters[0].Id, "onboard lab", "open", 1
	e.api.ings = append(e.api.ings, obIngestion{id: "ing_" + strings.Repeat("3", 26), machine: e.api.machines[0].id, draft: e.api.draft.id, op: "op_" + strings.Repeat("4", 26), state: "held"})
	e.api.mu.Unlock()
	args := []string{"cluster", "onboard", "--talosconfig", e.file, "--name", "lab", "--kubernetes-endpoint", "proposed", "--skip-first-key"}
	code, out, errOut := e.runArgs(args...)
	if code != 1 || len(e.api.ings) != 1 || !strings.Contains(out+errOut, "import status") {
		t.Errorf("exit %d, %d imports, stdout %q, stderr %q; want 1, no new import and import status named", code, len(e.api.ings), out, errOut)
	}
}

// TestOnboardActiveImportOutranksAnEarlierRelease: a machine with a released import and a newer held one
// into the same draft stops the run, as the held one alone does.
func TestOnboardActiveImportOutranksAnEarlierRelease(t *testing.T) {
	e := newOnboard(t)
	if code, out, errOut := e.run("--no-import"); code != 0 {
		t.Fatalf("setup: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	e.api.mu.Lock()
	e.api.draft.id, e.api.draft.cluster, e.api.draft.title, e.api.draft.state, e.api.draft.rev = "drf_"+strings.Repeat("2", 26), e.api.clusters[0].Id, "onboard lab", "open", 1
	for i, state := range []string{"released", "held"} {
		e.api.ings = append(e.api.ings, obIngestion{id: "ing_" + strings.Repeat(string(rune('3'+i)), 26), machine: e.api.machines[0].id, draft: e.api.draft.id, op: "op_" + strings.Repeat("5", 26), state: state})
	}
	e.api.mu.Unlock()
	args := []string{"cluster", "onboard", "--talosconfig", e.file, "--name", "lab", "--kubernetes-endpoint", "proposed", "--skip-first-key"}
	code, out, errOut := e.runArgs(args...)
	if code != 1 || len(e.api.ings) != 2 || !strings.Contains(out+errOut, "import status") {
		t.Errorf("exit %d, %d imports, stdout %q, stderr %q; want 1, no new import and import status named", code, len(e.api.ings), out, errOut)
	}
}

// TestOnboardRecoveryCommandsKeepTheirFlags: the commands a stopped run prints reach the server the run
// did (the global --context), and a recovery command keeps --skip-first-key where the run was given it.
func TestOnboardRecoveryCommandsKeepTheirFlags(t *testing.T) {
	e := newOnboard(t)
	e.api.pauseFirst = true
	code, out, errOut := e.run("--review", "--context", "lab")
	if code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	for _, cmd := range []string{"import status", "import review", "import continue", "cluster onboard"} {
		if !strings.Contains(out, "bronzewardctl --context 'lab' "+cmd) {
			t.Errorf("no %q command with the context in:\n%s", cmd, out)
		}
	}
	// A run that completes names the context in its last line too.
	e3 := newOnboard(t)
	if code, out, errOut := e3.run("--context", "lab"); code != 0 || !strings.Contains(out, "bronzewardctl --context 'lab' draft show") {
		t.Errorf("exit %d, stdout %q, stderr %q; want the draft show command with the context", code, out, errOut)
	}
	e2 := newOnboard(t)
	e2.api.failPost = map[string]int{"/machines": 1}
	args := []string{"cluster", "onboard", "--talosconfig", e2.file, "--name", "lab", "--kubernetes-endpoint", "proposed", "--skip-first-key"}
	code, out, errOut = e2.runArgs(args...)
	if code == 0 || !strings.Contains(out, "--skip-first-key") {
		t.Errorf("exit %d, stdout %q, stderr %q; want a failure whose recovery command keeps --skip-first-key", code, out, errOut)
	}
}

// TestOnboardRefusesBeforeAnyRequest: a context with no endpoint and none given, and a file name that
// cannot be printed back in a command, are exit 2 before the identity read.
func TestOnboardRefusesBeforeAnyRequest(t *testing.T) {
	e := newOnboard(t)
	noEndpoint := strings.ReplaceAll(twoContextTalosconfig(), "endpoints: [10.9.9.9:50000]", "endpoints: []")
	if err := os.WriteFile(e.file, []byte(noEndpoint), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := e.run(); code != 2 || !strings.Contains(errOut, "--endpoint") || e.requests() != 0 {
		t.Errorf("no endpoint: exit %d, stdout %q, stderr %q, %d requests", code, out, errOut, e.requests())
	}
	// The endpoint check reads the context the run uses: --talos-context b, not the file's current a.
	oneEmpty := strings.Replace(twoContextTalosconfig(), "endpoints: [10.9.9.9:50000]", "endpoints: []", 1) // context a only
	if err := os.WriteFile(e.file, []byte(oneEmpty), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := e.run("--talos-context", "b"); code != 0 {
		t.Errorf("context b has an endpoint: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	before := e.requests()
	tabbed := filepath.Join(filepath.Dir(e.file), "talos\tconfig")
	if err := os.WriteFile(tabbed, []byte(twoContextTalosconfig()), 0o600); err != nil {
		t.Fatal(err)
	}
	args := append([]string{"cluster", "onboard", "--talosconfig", tabbed}, e.base()[4:]...)
	if code, out, errOut := e.runArgs(args...); code != 2 || !strings.Contains(errOut, "rename the file") || e.requests() != before {
		t.Errorf("unprintable name: exit %d, stdout %q, stderr %q, %d new requests", code, out, errOut, e.requests()-before)
	}
}

// TestOnboardPrintedCommandsAreShell: no printed command line carries text after the command, so copying
// a line whole into a shell runs it.
func TestOnboardPrintedCommandsAreShell(t *testing.T) {
	e := newOnboard(t)
	e.api.pauseFirst = true
	code, out, errOut := e.run("--review")
	if code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "bronzewardctl ") && strings.Contains(l, " (") {
			t.Errorf("a command line carries text after the command: %q", l)
		}
	}
}

// TestOnboardHeldImportErrorKeepsTheContext: the error text that names import status carries the
// global --context, like every printed command.
func TestOnboardHeldImportErrorKeepsTheContext(t *testing.T) {
	e := newOnboard(t)
	if code, out, errOut := e.run("--no-import"); code != 0 {
		t.Fatalf("setup: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	e.api.mu.Lock()
	e.api.draft.id, e.api.draft.cluster, e.api.draft.title, e.api.draft.state, e.api.draft.rev = "drf_"+strings.Repeat("2", 26), e.api.clusters[0].Id, "onboard lab", "open", 1
	e.api.ings = append(e.api.ings, obIngestion{id: "ing_" + strings.Repeat("3", 26), machine: e.api.machines[0].id, draft: e.api.draft.id, op: "op_" + strings.Repeat("4", 26), state: "held"})
	e.api.mu.Unlock()
	args := []string{"cluster", "onboard", "--talosconfig", e.file, "--name", "lab", "--kubernetes-endpoint", "proposed", "--skip-first-key", "--context", "lab"}
	_, out, errOut := e.runArgs(args...)
	if !strings.Contains(errOut, "bronzewardctl --context 'lab' import status") {
		t.Errorf("stderr %q (stdout %q) names import status without the context", errOut, out)
	}
}

// TestOnboardSettleAfterASaveFailure: an import whose follow ended well or paused but whose context could
// not be saved (the afterEnd class classify reads as done) is settled by reading the ingestion, never
// assumed released. The class is the input the branch decides on, so the test builds it.
func TestOnboardSettleAfterASaveFailure(t *testing.T) {
	if got := classify(saveFailed{afterEnd{errors.New("disk full")}}, true); got != stateDone {
		t.Fatalf("a save failure after an accepted import classifies as %q, not done: the case no longer reaches the branch", got)
	}
	id := "ing_" + strings.Repeat("3", 26)
	for _, c := range []struct {
		name, state, command string
		read                 error
		want                 string
	}{
		{"released", "released", "", nil, obReleased},
		{"paused", "paused", "bronzewardctl --context 'lab' import status", nil, statePaused.s()},
		{"another state", "held", "bronzewardctl --context 'lab' import status", nil, stateUnknown.s()},
		{"read failed", "", "bronzewardctl --context 'lab' import status", errors.New("no answer"), stateUnknown.s()},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := &onboardMachine{Machine: "mch_x", Import: onboardPart{State: stateDone.s(), ID: id, Error: "disk full"}}
			read := func(got string) (*apitypes.IngestionBody, error) {
				if got != id {
					t.Errorf("read ingestion %q, want %q", got, id)
				}
				if c.read != nil {
					return nil, c.read
				}
				return &apitypes.IngestionBody{Id: id, State: c.state}, nil
			}
			onboardSettle(m, id, "--context 'lab' ", read)
			if m.Import.State != c.want || !strings.HasPrefix(m.Import.Command, c.command) || m.Import.ID != id {
				t.Errorf("import %+v; want state %q, a command starting %q and id %q", m.Import, c.want, c.command, id)
			}
			if m.Import.Error != "disk full" {
				t.Errorf("the error that stopped the run is %q, want it kept as \"disk full\"", m.Import.Error)
			}
		})
	}
}

// TestOnboardAdoptsOnlyAConflict (ginsys/bronzeward#985, client contracts A9 item 3): a `conflict` on
// POST /machines names the machine that holds the identity, and onboard adopts it as an existing node. A
// `name-in-use` names a machine too, and is no existing node: it is read by its code, never adopted.
func TestOnboardAdoptsOnlyAConflict(t *testing.T) {
	for _, c := range []struct {
		code    string
		adopted bool
	}{{"conflict", true}, {"name-in-use", false}} {
		e := newOnboard(t)
		e.api.machineRefusal = c.code
		code, out, errOut := e.run("-o", "json")
		e.api.mu.Lock()
		read := slices.Contains(e.api.log, "GET /machines/mch_holder")
		e.api.mu.Unlock()
		if read != c.adopted {
			t.Errorf("%s: the holder was read %t, want %t (exit %d, stdout %q, stderr %q)", c.code, read, c.adopted, code, out, errOut)
		}
		if !c.adopted {
			if code == 0 || !strings.Contains(out+errOut, c.code) {
				t.Errorf("%s: exit %d, stdout %q, stderr %q; want a failure that names the code", c.code, code, out, errOut)
			}
			var obj onboarding
			if err := json.Unmarshal([]byte(out), &obj); err != nil || len(obj.Machines) == 0 || obj.Machines[0].Add.State == "existing" {
				t.Errorf("%s: machines %+v (%v); want the first machine not adopted", c.code, obj.Machines, err)
			}
		}
	}
}

// TestQualifyNamesTheContextOnce: a command that already names --context is left alone, and so are an
// empty prefix and an empty command.
func TestQualifyNamesTheContextOnce(t *testing.T) {
	const ctx = "--context 'lab' "
	for _, c := range []struct{ ctx, cmd, want string }{
		{ctx, "bronzewardctl import status 'i'", "bronzewardctl --context 'lab' import status 'i'"},
		{ctx, "bronzewardctl --context 'lab' import status 'i'", "bronzewardctl --context 'lab' import status 'i'"},
		{"", "bronzewardctl import status 'i'", "bronzewardctl import status 'i'"},
		{ctx, "", ""},
	} {
		if got := qualify(c.ctx, c.cmd); got != c.want {
			t.Errorf("qualify(%q, %q) = %q, want %q", c.ctx, c.cmd, got, c.want)
		}
	}
}

// putsOf is the assignment writes of the fake's log, as the machine each names.
func putsOf(a *apiFake) []string {
	var out []string
	for _, w := range a.writes() {
		if strings.HasPrefix(w, "PUT ") {
			out = append(out, w[strings.LastIndex(w, "/")+1:])
		}
	}
	return out
}

// TestOnboardGivesEachImportedMachineAnEmptyAssignment: a machine whose import was released gets one
// assignment that selects nothing, sent as an empty body after the imports; the table says so, and
// running again sends none (ginsys/bronzeward#1068).
func TestOnboardGivesEachImportedMachineAnEmptyAssignment(t *testing.T) {
	e := newOnboard(t)
	code, out, errOut := e.run()
	if code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	a := e.api
	if got := putsOf(a); len(got) != 2 || got[0] != a.machines[0].id || got[1] != a.machines[1].id {
		t.Errorf("assignment writes for %q; want one for each machine, in order", got)
	}
	for _, p := range a.posts {
		if strings.HasPrefix(p, "PUT ") && !strings.HasSuffix(p, " {}") {
			t.Errorf("an assignment was sent as %q; want an empty body", p)
		}
	}
	if strings.Count(out, "assignment created") != 2 {
		t.Errorf("stdout lacks two created assignments:\n%s", out)
	}
	code, out, errOut = e.run()
	if code != 0 {
		t.Fatalf("second run: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if got := putsOf(a); len(got) != 2 {
		t.Errorf("a second run sent more assignment writes: %q", got)
	}
	if strings.Count(out, "assignment existing") != 2 {
		t.Errorf("the second run's stdout lacks two existing assignments:\n%s", out)
	}
}

// TestOnboardLeavesAMachineWithAnAssignmentHeadAlone: a machine that already holds an assignment head is
// not written over, and the machine without one is.
func TestOnboardLeavesAMachineWithAnAssignmentHeadAlone(t *testing.T) {
	e := newOnboard(t)
	e.api.headFirst = true
	code, out, errOut := e.run()
	if code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if got := putsOf(e.api); len(got) != 1 || got[0] != e.api.machines[1].id {
		t.Errorf("assignment writes for %q; want only the second machine", got)
	}
	if strings.Count(out, "assignment existing") != 1 || strings.Count(out, "assignment created") != 1 {
		t.Errorf("stdout lacks one existing and one created assignment:\n%s", out)
	}
}

// TestOnboardUnreadableAssignmentHeadStopsTheStep: an assignment head the client cannot read may be a
// machine's real selection, so the step stops with nothing written, names the rerun command, and the
// imports already released stay.
func TestOnboardUnreadableAssignmentHeadStopsTheStep(t *testing.T) {
	e := newOnboard(t)
	e.api.badHead = true
	code, out, _ := e.run()
	if code == 0 || !strings.Contains(out, "assignment failed") || !strings.Contains(out, "bronzewardctl --context 'lab' cluster onboard") {
		t.Fatalf("exit %d, stdout %q; want a failed assignment step and the rerun command", code, out)
	}
	if got := putsOf(e.api); len(got) != 0 {
		t.Errorf("assignment writes %q after an unreadable head; want none", got)
	}
	if len(e.api.ings) != 2 {
		t.Errorf("%d imports; want both released before the step", len(e.api.ings))
	}
}

// TestOnboardEpochThatCameBackStopsTheRun: one answer of the run shows another epoch and the next shows the first
// again, as after a database restore (ginsys/bronzeward#1247 item 13). The next write goes on a client of its own,
// which sees only the first epoch, and it is still not sent. Written first and red: the run sent every later write.
func TestOnboardEpochThatCameBackStopsTheRun(t *testing.T) {
	type hook = func(path string, w http.ResponseWriter)
	for _, c := range []struct {
		name, path string
		on         func(*apiFake, hook)
		writes     int // the writes sent up to the answer that showed the other epoch
	}{
		{"on a list read", "/drafts", func(a *apiFake, h hook) { a.onGet = h }, 4},
		{"on a write's own answer", "/machines", func(a *apiFake, h hook) { a.onPost = h }, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newOnboard(t)
			shown := false
			c.on(e.api, func(path string, w http.ResponseWriter) {
				if path == c.path && !shown {
					shown = true
					w.Header().Set("Bronzeward-Epoch", "ep_OB-2")
				}
			})
			code, out, errOut := e.run()
			if got := e.api.writes(); code == 0 || len(got) != c.writes {
				t.Errorf("exit %d, writes %q; want a failure and the %d writes sent before the change", code, got, c.writes)
			}
			if !strings.Contains(errOut, "not sent") || !strings.Contains(errOut, "the epoch changed") {
				t.Errorf("stderr does not say the epoch changed:\n%s", errOut)
			}
			const cause = "The server's epoch changed from 'ep_OB-1' and back since this run began; no later write was sent."
			if strings.Count(out, cause) != 1 {
				t.Errorf("stdout does not say the cause once:\n%s", out)
			}
		})
	}
}

// TestOnboardEpochSeenAfterTheFirstReadOnItsOwnClient: the answer that pins the run's epoch shows a new one, so its
// client reads GET /server again; that read is answered once under the old epoch (a 503 it repeats) and then under the
// pinned one. The run saw another epoch after it began, on the client that began it: nothing is sent.
func TestOnboardEpochSeenAfterTheFirstReadOnItsOwnClient(t *testing.T) {
	e := newOnboard(t)
	e.api.switchAfter, e.api.writesDone = 1, 1 // ep_OB-2, but for the two answers below
	reads := 0
	e.api.onGet = func(path string, w http.ResponseWriter) {
		if path != "/server" {
			return
		}
		if reads++; reads <= 2 {
			w.Header().Set("Bronzeward-Epoch", "ep_OB-1")
		}
		if reads == 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}
	code, out, errOut := e.run()
	if got := e.api.writes(); code == 0 || len(got) != 0 {
		t.Errorf("exit %d, writes %q; want a failure and no write", code, got)
	}
	const cause = "The server's epoch changed from 'ep_OB-2' and back since this run began; no later write was sent."
	if strings.Count(out, cause) != 1 {
		t.Errorf("stdout does not say the cause once:\n%s\nstderr:\n%s", out, errOut)
	}
}

// TestOnboardAContextSavedStaleDoesNotStopTheRun: another command saves an old epoch into the context before a step
// of the run that reads. No answer of the run showed it, so the run goes on and says nothing about the epoch.
func TestOnboardAContextSavedStaleDoesNotStopTheRun(t *testing.T) {
	e := newOnboard(t)
	e.api.onPost = func(path string, _ http.ResponseWriter) {
		if !strings.HasSuffix(path, "/first-keys") {
			return
		}
		if err := client.UpdateConfig(func(cfg *client.Config) error {
			for i := range cfg.Contexts {
				cfg.Contexts[i].LastEpoch = "ep_OB-0"
			}
			return nil
		}); err != nil {
			t.Error(err)
		}
	}
	code, out, errOut := e.run()
	if got := e.api.writes(); code != 0 || len(got) != 9 || strings.Contains(out, "since this run began") {
		t.Errorf("exit %d, writes %q; want the full run and no epoch sentence:\n%s\nstderr:\n%s", code, got, out, errOut)
	}
}

// TestOnboardEpochSeenByAWriteThatIsRepeated: a write is answered 503 under another epoch, the confirming read shows
// the first again and the same write is repeated and stored (client contract section 8.4). No later write is sent,
// and the sentence claims no more than that.
func TestOnboardEpochSeenByAWriteThatIsRepeated(t *testing.T) {
	e := newOnboard(t)
	e.api.busyPost = "/clusters"
	code, out, errOut := e.run()
	if got := e.api.writes(); code == 0 || strings.Join(got, ",") != "POST /clusters,POST /clusters" {
		t.Errorf("exit %d, writes %q; want the cluster write twice and nothing after it", code, got)
	}
	const cause = "The server's epoch changed from 'ep_OB-1' and back since this run began; no later write was sent."
	if strings.Count(out, cause) != 1 {
		t.Errorf("stdout does not say the cause once:\n%s\nstderr:\n%s", out, errOut)
	}
}

// TestOnboardAssignmentFailureStopsAndRerunWritesTheRest: a refused assignment write ends the run with
// the rerun command, and the rerun writes only what is missing.
func TestOnboardAssignmentFailureStopsAndRerunWritesTheRest(t *testing.T) {
	e := newOnboard(t)
	e.api.failAssign = 2
	code, out, _ := e.run()
	if code == 0 || !strings.Contains(out, "assignment failed") || !strings.Contains(out, "bronzewardctl --context 'lab' cluster onboard") {
		t.Fatalf("exit %d, stdout %q; want a failed assignment and the rerun command", code, out)
	}
	if got := putsOf(e.api); len(got) != 2 {
		t.Fatalf("first run's assignment writes %q; want the created one and the refused one", got)
	}
	e.api.failAssign = 0
	if code, out, errOut := e.run(); code != 0 {
		t.Fatalf("rerun: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if len(e.api.assigned) != 2 {
		t.Errorf("the draft holds %d assignments after the rerun; want 2", len(e.api.assigned))
	}
}

// TestOnboardSummaryCommand: the summary's rerun command names the context used although none was
// typed, and is not printed where a value would be printed escaped, and so as another value.
func TestOnboardSummaryCommand(t *testing.T) {
	const line = "bronzewardctl --context 'lab' cluster onboard "
	for name, want := range map[string]bool{"orchard": true, "or\tchard": false} {
		e := newOnboard(t)
		e.api.keyAnswer = func(_ int, w http.ResponseWriter) { w.WriteHeader(http.StatusInternalServerError) }
		code, out, errOut := e.run("--name", name)
		if code != 3 || strings.Contains(out, line) != want || (!want && strings.Contains(out+errOut, " cluster onboard --talosconfig")) {
			t.Errorf("%q: exit %d, stdout %q, stderr %q; want the command: %v", name, code, out, errOut, want)
		}
	}
}
