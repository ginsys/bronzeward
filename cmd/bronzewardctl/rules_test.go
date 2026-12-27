package main

import (
	"bytes"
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

	"github.com/ginsys/bronzeward/internal/client"
)

// The standing approval rule commands (ginsys/bronzeward#1318; operator-experience.md §5.10, client
// contracts §3.2 "Writing, reading and revoking rules" and §7 item 1).

const (
	rulePrn  = "idn_aaaaaaaaaaaaaaaaaaaaaaaaaa"
	rulePrn2 = "idn_bbbbbbbbbbbbbbbbbbbbbbbbba"
)

// ruleFake serves one cluster, lab-a (a second cluster holds the same name only when twins is set), its
// workers worker-1, worker-2 and worker-3 (in no release), the control plane cp-1, a machine with no role,
// a newest release rel_new and an older rel_old, and the rules given. Every request is kept, and every
// POST body.
type ruleFake struct {
	mu       sync.Mutex
	revision int // the API revision served, 33 when 0
	// revisionLater, when not 0, is the revision served from the second read of /server on: a server that answers lower at the write's own check.
	revisionLater int
	serverReads   int
	seen          []string
	posts         []string
	answers       map[string]string // path, or path?query, to a body; a leading three-digit status is the status
	post          string            // the answer of a POST, 201 unless it starts with a status
	twins         bool
	epoch         string
	moveAt        string // the epoch moves once this path is served
	also          string // one more item of the cluster list
	recovery      bool   // every answer carries Bronzeward-Recovery-Mode: true
}

func ruleRevisionBody(id, kind, name, cluster, saved, extra string) string {
	owner := "null"
	if cluster != "" {
		owner = `"` + cluster + `"`
	}
	return fmt.Sprintf(`{"id":%q,"cluster":%s,"name":%q,"author":%q,"createdAt":%q%s}`, id, owner, name, rulePrn2, saved, extra)
}

func ruleMachineBody(id, name, role, cluster string) string {
	r := "null"
	if role != "" {
		r = `"` + role + `"`
	}
	n := "null"
	if name != "" {
		n = `"` + name + `"`
	}
	return fmt.Sprintf(`{"id":%q,"name":%s,"role":%s,"cluster":%q,"talosEndpoint":"10.0.0.9"}`, id, n, r, cluster)
}

func ruleReleaseBody(id, cluster, at string) string {
	source := func(kind, scope, head, rev, headRevision, adoption string) string {
		return fmt.Sprintf(`{"kind":%q,"scope":%q,"head":%q,"revision":%q,"headRevision":%s,"adoptionRevision":%s,"previous":null}`,
			kind, scope, head, rev, headRevision, adoption)
	}
	sources := []string{
		source("assignment", "cluster", "asg_1", "asr_1", "1", "null"),
		source("assignment", "cluster", "asg_2", "asr_2", "1", "null"),
		source("assignment", "cluster", "asg_cp", "asr_cp", "1", "null"),
		source("profile", "library", "prf_base", "prv_base", "null", "1"),
		source("fragment", "library", "frg_ntp", "frv_ntp", "null", "null"),
		source("fragment", "cluster", "frg_labels", "frv_labels", "3", "null"),
		// A fragment of the name worker-1 selects that is there only because a shared profile pins it, and
		// one of the same name in another layer: neither is what an assignment selects.
		source("fragment", "library", "frg_pinonly", "frv_pinonly", "null", "null"),
		source("fragment", "cluster", "frg_otherlayer", "frv_otherlayer", "1", "null"),
		source("fragment", "cluster", "frg_ntp2", "frv_ntp2", "1", "null"),
	}
	machine := func(m string) string {
		return fmt.Sprintf(`{"machine":%q,"mode":"container","review":"r","publicationObservation":"o","hostname":{"source":"none"}}`, m)
	}
	return fmt.Sprintf(`{"id":%q,"cluster":%q,"draft":"drf_x","draftRevision":1,"operation":"op_x","publishedAt":%q,`+
		`"publishedBy":{"principal":%q,"role":"publisher"},"sources":[%s],"machines":[%s,%s,%s]}`,
		id, cluster, at, rulePrn, strings.Join(sources, ","), machine("mch_1"), machine("mch_2"), machine("mch_cp"))
}

func newRuleFake() *ruleFake {
	cluster := `{"id":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","name":"lab-a"}`
	machines := []string{
		ruleMachineBody("mch_1", "worker-1", "worker", "cl_labaaaaaaaaaaaaaaaaaaaaaaa"),
		ruleMachineBody("mch_2", "worker-2", "worker", "cl_labaaaaaaaaaaaaaaaaaaaaaaa"),
		ruleMachineBody("mch_3", "worker-3", "worker", "cl_labaaaaaaaaaaaaaaaaaaaaaaa"),
		ruleMachineBody("mch_cp", "cp-1", "controlplane", "cl_labaaaaaaaaaaaaaaaaaaaaaaa"),
		ruleMachineBody("mch_none", "unread-1", "", "cl_labaaaaaaaaaaaaaaaaaaaaaaa"),
		ruleMachineBody("mch_else", "elsewhere", "worker", "cl_other"),
	}
	rel := ruleReleaseBody("rel_new", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "2026-11-29T14:02:00Z")
	old := ruleReleaseBody("rel_old", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "2026-11-20T10:00:00Z")
	other := ruleReleaseBody("rel_other", "cl_other", "2026-11-29T20:00:00Z")
	a := map[string]string{
		"/clusters/cl_labaaaaaaaaaaaaaaaaaaaaaaa": cluster,
		"/releases":                          `{"items":[` + old + `,` + rel + `,` + other + `]}`,
		"/releases/rel_new":                  rel,
		"/releases/rel_old":                  old,
		"/releases/rel_other":                other,
		"/machines":                          `{"items":[` + strings.Join(machines, ",") + `]}`,
		"/assignment-revisions/asr_1":        `{"id":"asr_1","machine":"mch_1","profiles":["worker-base"],"fragments":{"role":["labels"]}}`,
		"/assignment-revisions/asr_2":        `{"id":"asr_2","machine":"mch_2","profiles":["worker-base"],"fragments":{"role":["ntp"]}}`,
		"/assignment-revisions/asr_cp":       `{"id":"asr_cp","machine":"mch_cp","profiles":[],"fragments":{}}`,
		"/profile-revisions/prv_base":        ruleRevisionBody("prv_base", "profile", "worker-base", "", "2026-11-20T09:12:00Z", `,"fragments":["frv_ntp"]`),
		"/fragment-revisions/frv_ntp":        ruleRevisionBody("frv_ntp", "fragment", "ntp", "", "2026-11-29T13:50:00Z", `,"layer":"global"`),
		"/fragment-revisions/frv_labels":     ruleRevisionBody("frv_labels", "fragment", "labels", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "2026-11-28T08:01:00Z", `,"layer":"role"`),
		"/fragment-revisions/frv_pinonly":    ruleRevisionBody("frv_pinonly", "fragment", "labels", "", "2026-11-01T00:00:00Z", `,"layer":"role"`),
		"/fragment-revisions/frv_otherlayer": ruleRevisionBody("frv_otherlayer", "fragment", "labels", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "2026-11-02T00:00:00Z", `,"layer":"site"`),
		"/fragment-revisions/frv_ntp2":       ruleRevisionBody("frv_ntp2", "fragment", "ntp", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "2026-11-27T07:00:00Z", `,"layer":"role"`),
		"/principals": `{"items":[{"id":"` + rulePrn + `","kind":"human","display":"Ben Okafor"},` +
			`{"id":"` + rulePrn2 + `","kind":"human","display":"Anna Example"}]}`,
		"/identity": `{"kind":"service","principal":"svc_BWSYNTH"}`,
		"/recovery": `{"epoch":"ep_BWSYNTH-2","recoveryMode":false,"scopes":[]}`,
	}
	for _, m := range machines {
		var v struct{ ID string }
		_ = json.Unmarshal([]byte(m), &v)
		a["/machines/"+v.ID] = m
	}
	return &ruleFake{answers: a, post: ruleBody("rul_new", "active", "null", `["mch_1","mch_2"]`), epoch: "ep_BWSYNTH-2"}
}

// ruleBody is a rule as served.
func ruleBody(id, state, end, machines string) string {
	all := "false"
	if machines == "null" {
		all = "true"
	}
	return fmt.Sprintf(`{"id":%q,"cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","operation":"apply-config","content":["prv_base","frv_ntp","frv_labels"],`+
		`"allWorkers":%s,"machines":%s,"expiresAt":"2026-12-07T00:12:00Z","reason":"NTP and labels, this week","author":%q,`+
		`"role":"warden","epoch":"ep_BWSYNTH-2","at":"2026-11-30T00:12:00Z","act":"act_w","state":%q,"end":%s}`,
		id, all, machines, rulePrn, state, end)
}

func (f *ruleFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, r.Method+" "+path)
	w.Header().Set("Bronzeward-Epoch", f.epoch)
	if f.recovery {
		w.Header().Set("Bronzeward-Recovery-Mode", "true")
	}
	if f.moveAt != "" && path == f.moveAt {
		f.epoch = "ep_BWSYNTH-3"
	}
	w.Header().Set("Content-Type", "application/json")
	if path == "/server" {
		rev := f.revision
		if rev == 0 {
			rev = 44
		}
		if f.serverReads++; f.revisionLater != 0 && f.serverReads > 1 {
			rev = f.revisionLater
		}
		fmt.Fprintf(w, `{"version":"BWSYNTH","apiRevision":%d,"startMode":"normal"}`, rev)
		return
	}
	body, ok := f.answers[path+"?"+r.URL.RawQuery]
	if !ok {
		body, ok = f.answers[path]
	}
	if path == "/clusters" {
		items := `{"id":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","name":"lab-a"}`
		if f.twins {
			items += `,{"id":"cl_twin","name":"lab-a"}`
		}
		if f.also != "" {
			items += "," + f.also
		}
		body, ok = `{"items":[`+items+`]}`, true
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		b, _ := io.ReadAll(r.Body)
		f.posts = append(f.posts, path+" "+string(b))
		body, ok, status = f.post, true, http.StatusCreated
	}
	if !ok {
		body, status, ok = `{"type":"urn:bronzeward:problem:not-found","title":"Not Found","status":404}`, http.StatusNotFound, true
		w.Header().Set("Content-Type", "application/problem+json")
	}
	if code, rest, found := strings.Cut(body, " "); found && len(code) == 3 && code[0] >= '4' && code[0] <= '5' {
		status, body = int(code[0]-'0')*100+int(code[1]-'0')*10+int(code[2]-'0'), rest
		w.Header().Set("Content-Type", "application/problem+json")
	}
	w.WriteHeader(status)
	fmt.Fprint(w, body)
}

func (f *ruleFake) took() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.posts)
}

func (f *ruleFake) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.seen)
}

// start serves f and makes it the context "lab" with an automation token.
func (f *ruleFake) start(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("XDG_STATE_HOME", home)
	tok := filepath.Join(home, "token")
	if err := os.WriteFile(tok, []byte("bwt_BWSYNTH.BWSYNTH-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := client.UpdateConfig(func(c *client.Config) error {
		c.Current, c.Contexts = "lab", []client.Context{{Name: "lab", Server: srv.URL, Credential: "automation", Automation: &client.Automation{TokenFile: tok}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// ruleRun runs bronzewardctl with stdin as standard input.
func ruleRun(t *testing.T, stdin string, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	withStdin(t, stdin, func() { code = run(args, &o, &e) })
	return code, o.String(), e.String()
}

// createArgs is rule create for worker-1 and worker-2 with the content both compose, then more.
func createArgs(more ...string) []string {
	return append([]string{"rule", "create", "--cluster", "lab-a", "--operation", "apply-config", "--machine", "worker-1,worker-2",
		"--reason", "NTP and labels, this week"}, more...)
}

func holds(t *testing.T, what, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s lacks %q:\n%s", what, w, got)
		}
	}
}

func TestRuleCreateUsage(t *testing.T) {
	base := []string{"rule", "create", "--cluster", "lab-a", "--operation", "apply-config", "--machine", "worker-1", "--composed-by", "all", "--reason", "r"}
	without := func(flag string) []string {
		i := slices.Index(base, flag)
		return slices.Concat(base[:i], base[i+2:])
	}
	for _, c := range []struct {
		name, want string
		args       []string
	}{
		{"no cluster", "--cluster", without("--cluster")},
		{"no operation", "--operation: give adopt or apply-config", without("--operation")},
		{"bad operation", "--operation: give adopt or apply-config", append(without("--operation"), "--operation", "revert")},
		{"no machines", "give --all-workers or --machine, one of them", without("--machine")},
		{"both selectors", "give --all-workers or --machine, one of them", append(slices.Clone(base), "--all-workers")},
		{"no content", "give --composed-by, or --profile and --fragment", without("--composed-by")},
		{"both contents", "give --composed-by, or --profile and --fragment", append(slices.Clone(base), "--profile", "worker-base")},
		{"no reason", "--reason: give a reason of 1 to 1024 bytes", without("--reason")},
		{"blank reason", "--reason: give a reason of 1 to 1024 bytes", append(without("--reason"), "--reason", "   ")},
		{"long reason", "--reason: give a reason of 1 to 1024 bytes", append(without("--reason"), "--reason", strings.Repeat("x", 1025))},
		{"long expiry", "--expires-in: at most 720h", append(slices.Clone(base), "--expires-in", "721h")},
		{"broken expiry", "whole seconds", append(slices.Clone(base), "--expires-in", "1500ms")},
		{"profile with a fragment ID", "--profile takes a name or a prv_ ID", append(without("--composed-by"), "--profile", "frv_ntp")},
		{"fragment with a profile ID", "--fragment takes a name or a frv_ ID", append(without("--composed-by"), "--fragment", "prv_base")},
		{"release with identifiers alone", "no release is read", append(without("--composed-by"), "--profile", "prv_base", "--release", "rel_new")},
		// A printed repeat input escapes such a character, so it could not give the same request again.
		{"a control character in an identifier", "a control character", append(without("--composed-by"), "--fragment", "frv_a\nb")},
		{"a control character in a machine", "a control character", append(without("--machine"), "--machine", "mch_a\tb")},
		{"a control character in a cluster", "a control character", append(without("--cluster"), "--cluster", "cl_a\x1b")},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newRuleFake()
			f.start(t)
			code, out, errOut := ruleRun(t, "y\n", c.args...)
			if code != 2 || out != "" || len(f.took()) != 0 || len(f.requests()) != 0 {
				t.Errorf("exit %d, stdout %q, posts %v, requests %v", code, out, f.took(), f.requests())
			}
			holds(t, "standard error", errOut, c.want)
		})
	}
}

// TestRuleCreateAsks: only y or yes sends; Enter, n and the end of input send nothing, and --no-input
// refuses before anything is asked of the server; there is no --yes.
func TestRuleCreateAsks(t *testing.T) {
	for _, c := range []struct{ stdin, want string }{
		{"n\n", "stopped: the answer is not y or yes; nothing was sent"},
		{"\n", "stopped: nothing was typed; nothing was sent"},
		{"", "stopped: nothing was typed; nothing was sent"},
	} {
		f := newRuleFake()
		f.start(t)
		code, out, errOut := ruleRun(t, c.stdin, createArgs("--composed-by", "all")...)
		if code != 2 || out != "" || len(f.took()) != 0 {
			t.Errorf("%q: exit %d, stdout %q, posts %v", c.stdin, code, out, f.took())
		}
		holds(t, "standard error", errOut, "Answering y writes it. Write it? [y/N]: ", c.want)
	}
	f := newRuleFake()
	f.start(t)
	code, _, errOut := ruleRun(t, "y\n", createArgs("--composed-by", "all", "--no-input")...)
	if code != 2 || len(f.requests()) != 0 {
		t.Errorf("--no-input: exit %d, requests %v", code, f.requests())
	}
	holds(t, "standard error", errOut, "--no-input forbids; nothing was sent")
	if code, _, errOut = ruleRun(t, "", createArgs("--composed-by", "all", "--yes")...); code != 2 || !strings.Contains(errOut, "-yes") {
		t.Errorf("--yes: exit %d: %s", code, errOut)
	}
}

const applyConfirmation = "This records a standing approval rule written by you. For 7 days from when it is recorded (until about "

const applyRest = "), a plan to apply without a reboot made for worker-1 or worker-2 of lab-a, by anyone who can make one, is approved as it is made, " +
	"with no person looking at it, when its release composes at least one profile or fragment revision for that machine, every one it composes " +
	"is among the 4 chosen here, and it keeps the machine's applied import. The controller then sends it when its gates allow. The imported " +
	"configuration and the hostname filled from the machine's name are not part of the list, and a release that drops some of the chosen " +
	"revisions, or reorders the machine's own fragments, still fits. No rule approves a plan that already exists, a revert, a reboot, a control " +
	"plane machine's plan, or the plans of the apply page, \"Adopt these machines\" and bronzewardctl apply. The rule ends when it expires, when " +
	"a warden revokes it, or when the server sees that you no longer hold warden or your access is revoked; after a recovery it approves nothing.\n"

// TestRuleCreate: --composed-by takes what the newest release composes for the machines, pins included
// and matched as the server matches (name, own or adopted, layer); the summary and the confirmation go to
// standard error, the request holds exactly the chosen identifiers, and standard output the result.
func TestRuleCreate(t *testing.T) {
	f := newRuleFake()
	f.start(t)
	code, out, errOut := ruleRun(t, "yes\n", createArgs("--composed-by", "worker-1,worker-2")...)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	holds(t, "standard error", errOut,
		"Content from release rel_new, the newest of lab-a, published 2026-11-29 14:02 UTC by Ben Okafor:\n",
		"  profile   worker-base  saved 2026-11-20 09:12 UTC  prv_base\n",
		"  fragment  ntp          saved 2026-11-29 13:50 UTC  frv_ntp  pinned by worker-base\n",
		"  fragment  labels       saved 2026-11-28 08:01 UTC  frv_labels\n",
		"  fragment  ntp          saved 2026-11-27 07:00 UTC  frv_ntp2\n",
		"worker-1: this release composes only listed revisions.\n",
		"worker-2: this release composes only listed revisions.\n",
		applyConfirmation, applyRest)
	if strings.Contains(errOut, "frv_pinonly") || strings.Contains(errOut, "frv_otherlayer") {
		t.Errorf("a fragment no assignment selects is offered:\n%s", errOut)
	}
	if want := "Written: rul_new, ends 2026-12-07 00:12 UTC. Read it with: bronzewardctl --context 'lab' rule show 'rul_new'\n"; out != want {
		t.Errorf("standard output %q, want %q", out, want)
	}
	want := `/approval-rules {"cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","content":["prv_base","frv_ntp","frv_labels","frv_ntp2"],"expiresInSeconds":604800,` +
		`"machines":["mch_1","mch_2"],"operation":"apply-config","reason":"NTP and labels, this week"}`
	if got := f.took(); len(got) != 1 || got[0] != want {
		t.Errorf("posts %v, want %s", got, want)
	}
	holds(t, "standard error", errOut, "is for a person signed in, not an automation token")
}

// TestRuleCreateAdoptAllWorkers: the adoption's confirmation, "every worker" in the request, the content
// of every worker of the release, and -o json printing the answer unchanged.
func TestRuleCreateAdoptAllWorkers(t *testing.T) {
	f := newRuleFake()
	f.post = ruleBody("rul_all", "active", "null", "null")
	f.start(t)
	code, out, errOut := ruleRun(t, "y\n", "rule", "create", "--cluster", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "--operation", "adopt", "--all-workers",
		"--composed-by", "worker-1", "--expires-in", "36h", "--reason", "r", "-o", "json")
	if code != 0 || strings.TrimSpace(out) != f.post {
		t.Fatalf("exit %d, stdout %q: %s", code, out, errOut)
	}
	holds(t, "standard error", errOut, "For 36h from when it is recorded",
		"a plan to adopt a machine made for any worker of lab-a, one added later included, by anyone who can make one, is approved as it is made, "+
			"with no person looking at it, when every profile and fragment revision its release composes for that machine is among the 3 chosen here, "+
			"a machine for which it composes none included. The adoption changes nothing on the machine, and no rule approves the adoption of a drifted machine. "+
			"The imported configuration and the hostname",
		"worker-1: this release composes only listed revisions.\n", "worker-2: not listed: ntp (saved 2026-11-27 07:00 UTC).\n")
	if strings.Contains(errOut, "applied import") || strings.Contains(errOut, "The controller then sends it") || strings.Contains(errOut, "cp-1:") {
		t.Errorf("an adoption's text, or a control plane machine's coverage:\n%s", errOut)
	}
	want := `/approval-rules {"allWorkers":true,"cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","content":["prv_base","frv_ntp","frv_labels"],"expiresInSeconds":129600,"operation":"adopt","reason":"r"}`
	if got := f.took(); len(got) != 1 || got[0] != want {
		t.Errorf("posts %v, want %s", got, want)
	}
}

// TestRuleCreateComposedBy: --composed-by names only machines the rule is for, `all` means those, and a
// machine the release does not cover composes nothing.
func TestRuleCreateComposedBy(t *testing.T) {
	for _, c := range []struct {
		name, want string
		args       []string
	}{
		{"not a chosen machine", "worker-2 is not a machine this rule is for", []string{"--machine", "worker-1", "--composed-by", "worker-2"}},
		{"not a worker of the release", "cp-1 is not a machine this rule is for", []string{"--all-workers", "--composed-by", "cp-1"}},
		{"a worker outside the release", "worker-3 is not a machine this rule is for", []string{"--all-workers", "--composed-by", "worker-3"}},
		{"a chosen machine outside the release", "release rel_new does not cover worker-3", []string{"--machine", "worker-3", "--composed-by", "worker-3"}},
		{"nothing composed", "no revision is chosen", []string{"--machine", "worker-3", "--composed-by", "all"}},
	} {
		f := newRuleFake()
		f.start(t)
		code, out, errOut := ruleRun(t, "y\n", append([]string{"rule", "create", "--cluster", "lab-a", "--operation", "adopt", "--reason", "r"}, c.args...)...)
		if code != 2 || out != "" || len(f.took()) != 0 || strings.Contains(errOut, "Answering y") {
			t.Errorf("%s: exit %d, stdout %q, posts %v: %s", c.name, code, out, f.took(), errOut)
		}
		holds(t, c.name, errOut, c.want, "nothing was sent")
	}
	f := newRuleFake()
	f.start(t)
	code, _, errOut := ruleRun(t, "y\n", "rule", "create", "--cluster", "lab-a", "--operation", "adopt", "--reason", "r",
		"--machine", "worker-1,worker-3", "--composed-by", "all")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	holds(t, "standard error", errOut, "worker-3: this release does not cover it.\n", "among the 3 chosen here")
	if strings.Contains(errOut, "frv_ntp2") {
		t.Errorf("all took content composed only for another machine:\n%s", errOut)
	}
}

// TestRuleCreateByName: a name is the revision the release composes under it for the chosen machines;
// --profile adds no pin; two revisions of a name are refused with both; an identifier chooses.
func TestRuleCreateByName(t *testing.T) {
	f := newRuleFake()
	f.start(t)
	code, _, errOut := ruleRun(t, "y\n", createArgs("--profile", "worker-base", "--fragment", "labels")...)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	holds(t, "standard error", errOut, "worker-1: not listed: ntp (saved 2026-11-29 13:50 UTC).\n", "among the 2 chosen here")
	if got := f.took(); len(got) != 1 || !strings.Contains(got[0], `"content":["prv_base","frv_labels"]`) {
		t.Errorf("posts %v", got)
	}
	for _, c := range []struct {
		name string
		args []string
		want []string
	}{
		{"two revisions", []string{"--fragment", "ntp"}, []string{"ntp stands for two revisions", "frv_ntp (saved 2026-11-29 13:50 UTC)", "frv_ntp2 (saved 2026-11-27 07:00 UTC)"}},
		{"no such name", []string{"--fragment", "absent"}, []string{"composes no fragment named absent"}},
		{"a profile name as a fragment", []string{"--fragment", "worker-base"}, []string{"composes no fragment named worker-base"}},
	} {
		f := newRuleFake()
		f.start(t)
		code, _, errOut := ruleRun(t, "y\n", createArgs(c.args...)...)
		if code != 2 || len(f.took()) != 0 {
			t.Errorf("%s: exit %d, posts %v: %s", c.name, code, f.took(), errOut)
		}
		holds(t, c.name, errOut, c.want...)
	}
	f = newRuleFake()
	f.start(t)
	if code, _, errOut := ruleRun(t, "y\n", createArgs("--fragment", "frv_ntp2", "--profile", "worker-base")...); code != 0 {
		t.Fatalf("an identifier among names: exit %d: %s", code, errOut)
	} else {
		holds(t, "standard error", errOut, "among the 2 chosen here", "Content from release rel_new")
	}
	if got := f.took(); len(got) != 1 || !strings.Contains(got[0], `"content":["prv_base","frv_ntp2"]`) {
		t.Errorf("posts %v", got)
	}
}

// TestRuleCreateIdentifiers: identifiers alone read no release and show no coverage; the names are the
// revision reads', and one that cannot be read is shown by identifier with the failure.
func TestRuleCreateIdentifiers(t *testing.T) {
	f := newRuleFake()
	f.start(t)
	code, _, errOut := ruleRun(t, "y\n", createArgs("--fragment", "frv_gone", "--profile", "prv_base")...)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	holds(t, "standard error", errOut, "worker-base", "frv_gone (name not read: ", "404", "among the 2 chosen here")
	for _, q := range f.requests() {
		if strings.Contains(q, "/releases") || strings.Contains(q, "/assignment-revisions") {
			t.Errorf("identifiers alone read %s", q)
		}
	}
	if strings.Contains(errOut, "this release") {
		t.Errorf("coverage shown with no release:\n%s", errOut)
	}
	one := newRuleFake()
	one.start(t)
	if code, _, errOut := ruleRun(t, "y\n", createArgs("--profile", "prv_base")...); code != 0 || !strings.Contains(errOut, "every one it composes is the revision chosen here") {
		t.Errorf("one revision: exit %d: %s", code, errOut)
	}
	many := createArgs()
	for i := range 257 {
		many = append(many, "--fragment", fmt.Sprintf("frv_%d", i))
	}
	g := newRuleFake()
	g.start(t)
	if code, _, errOut := ruleRun(t, "y\n", many...); code != 2 || len(g.took()) != 0 || !strings.Contains(errOut, "at most 256 revisions") {
		t.Errorf("257 revisions: exit %d, posts %v: %s", code, g.took(), errOut)
	}
}

// TestRuleCreateMachines: a machine is given by name or ID; one that does not read worker is refused with
// the role it reads before anything is sent; --cluster takes a name or an ID.
func TestRuleCreateMachines(t *testing.T) {
	for _, c := range []struct {
		name, cluster, machine, want string
		twins                        bool
	}{
		{"control plane", "lab-a", "cp-1", "cp-1 reads controlplane, not worker", false},
		{"no role", "lab-a", "mch_none", "unread-1 reads no role, not worker", false},
		{"unknown", "lab-a", "nobody", "nobody is not a machine of cluster lab-a", false},
		{"another cluster's", "lab-a", "elsewhere", "elsewhere is not a machine of cluster lab-a", false},
		{"no such cluster", "lab-z", "worker-1", "no cluster is named lab-z", false},
		{"two clusters of the name", "lab-a", "worker-1", "lab-a names 2 clusters: cl_labaaaaaaaaaaaaaaaaaaaaaaa, cl_twin", true},
	} {
		f := newRuleFake()
		f.twins = c.twins
		f.start(t)
		code, _, errOut := ruleRun(t, "y\n", "rule", "create", "--cluster", c.cluster, "--operation", "adopt", "--machine", c.machine,
			"--profile", "prv_base", "--reason", "r")
		if code != 2 || len(f.took()) != 0 || strings.Contains(errOut, "Answering y") {
			t.Errorf("%s: exit %d, posts %v: %s", c.name, code, f.took(), errOut)
		}
		holds(t, c.name, errOut, c.want, "nothing was sent")
	}
}

// TestRuleClusterNamedLikeAnID: a cluster's name may begin with cl_. It is read as an identifier first and,
// where it is none and no cluster has it as one, as a name.
func TestRuleClusterNamedLikeAnID(t *testing.T) {
	f := newRuleFake()
	f.also = `{"id":"cl_other","name":"cl_edge"}`
	f.answers["/approval-rules"] = `{"items":[]}`
	f.start(t)
	code, out, errOut := ruleRun(t, "", "rule", "list", "--cluster", "cl_edge")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	holds(t, "list", out, "None found.")
}

// TestRuleCreateRelease: --release is the content's source, and one of another cluster is refused.
func TestRuleCreateRelease(t *testing.T) {
	f := newRuleFake()
	f.start(t)
	code, _, errOut := ruleRun(t, "y\n", createArgs("--composed-by", "all", "--release", "rel_old")...)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	holds(t, "standard error", errOut, "Content from release rel_old of lab-a, published 2026-11-20 10:00 UTC by Ben Okafor:\n")
	g := newRuleFake()
	g.start(t)
	if code, _, errOut := ruleRun(t, "y\n", createArgs("--composed-by", "all", "--release", "rel_other")...); code != 2 || len(g.took()) != 0 ||
		!strings.Contains(errOut, "release rel_other is not a release of cluster lab-a") {
		t.Errorf("another cluster's release: exit %d, posts %v: %s", code, g.took(), errOut)
	}
}

// TestRuleCreateReadFails: a read of what the release composes that fails is named, and nothing is asked.
func TestRuleCreateReadFails(t *testing.T) {
	for _, path := range []string{"/assignment-revisions/asr_2", "/fragment-revisions/frv_ntp", "/profile-revisions/prv_base"} {
		f := newRuleFake()
		f.answers[path] = `404 {"type":"urn:bronzeward:problem:not-found","title":"Not Found","status":404}`
		f.start(t)
		code, _, errOut := ruleRun(t, "y\n", createArgs("--composed-by", "all")...)
		if code == 0 || len(f.took()) != 0 || strings.Contains(errOut, "Answering y") {
			t.Errorf("%s: exit %d, posts %v: %s", path, code, f.took(), errOut)
		}
		holds(t, path, errOut, "worker-2", path, "nothing was sent")
	}
}

// TestRuleCreateEpochMoved: content read across an epoch change is not offered.
func TestRuleCreateEpochMoved(t *testing.T) {
	f := newRuleFake()
	f.moveAt = "/releases"
	f.start(t)
	code, _, errOut := ruleRun(t, "y\n", createArgs("--composed-by", "all")...)
	if code != 2 || len(f.took()) != 0 || strings.Contains(errOut, "Answering y") {
		t.Errorf("exit %d, posts %v: %s", code, f.took(), errOut)
	}
	holds(t, "standard error", errOut, "the epoch changed", "nothing was sent")
}

// TestRuleGate: the rule verbs refuse a server below the client's minimum before any request of
// their own, with both revisions named.
func TestRuleGate(t *testing.T) {
	verbs := [][]string{{"rule", "list"}, {"rule", "show", "rul_x"}, createArgs("--composed-by", "all"), {"rule", "revoke", "rul_x", "--reason", "r"}}
	for _, args := range verbs {
		f := newRuleFake()
		f.revision = 24
		f.start(t)
		code, out, errOut := ruleRun(t, "y\n", args...)
		if code != 1 || out != "" {
			t.Errorf("%v: exit %d, stdout %q", args, code, out)
		}
		holds(t, args[1], errOut, "serves API revision 24", "needs revision 44 or later")
		for _, q := range f.requests() {
			if q != "GET /server" && q != "GET /identity" {
				t.Errorf("%v below the minimum sent %s", args, q)
			}
		}
	}
}

// TestRuleCreateRepeat: a repeat gives the cluster, machines and content by identifier and the expiry as
// sent, reads no release, judges no role, and sends the same body.
func TestRuleCreateRepeat(t *testing.T) {
	repeat := []string{"--idempotency-key", "BWSYNTHkey0000000000AA", "--expect-epoch", "ep_BWSYNTH-2", "--expect-principal", "svc_BWSYNTH"}
	exact := []string{"rule", "create", "--cluster", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "--operation", "apply-config", "--machine", "mch_cp,mch_2",
		"--profile", "prv_base", "--fragment", "frv_ntp", "--fragment", "frv_labels", "--expires-in", "168h0m0s", "--reason", "r"}
	swap := func(flag, value string) []string {
		a := slices.Clone(exact)
		a[slices.Index(a, flag)+1] = value
		return a
	}
	for _, c := range []struct {
		name string
		args []string
	}{
		{"a cluster name", swap("--cluster", "lab-a")},
		{"a machine name", swap("--machine", "worker-1")},
		{"a content name", swap("--profile", "worker-base")},
		{"composed-by", []string{"rule", "create", "--cluster", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "--operation", "apply-config", "--machine", "mch_1",
			"--composed-by", "all", "--expires-in", "168h", "--reason", "r"}},
		{"a release", append(slices.Clone(exact), "--release", "rel_new")},
		{"no expiry", slices.Delete(slices.Clone(exact), slices.Index(exact, "--expires-in"), slices.Index(exact, "--expires-in")+2)},
	} {
		f := newRuleFake()
		f.start(t)
		code, _, errOut := ruleRun(t, "y\n", append(c.args, repeat...)...)
		if code != 2 || len(f.took()) != 0 {
			t.Errorf("%s: exit %d, posts %v: %s", c.name, code, f.took(), errOut)
		}
		holds(t, c.name, errOut, "a repeat of rule create", "nothing was sent")
	}
	f := newRuleFake()
	f.start(t)
	code, _, errOut := ruleRun(t, "y\n", append(slices.Clone(exact), repeat...)...)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	want := `/approval-rules {"cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","content":["prv_base","frv_ntp","frv_labels"],"expiresInSeconds":604800,"machines":["mch_cp","mch_2"],"operation":"apply-config","reason":"r"}`
	if got := f.took(); len(got) != 1 || got[0] != want {
		t.Errorf("posts %v, want %s", got, want)
	}
	for _, q := range f.requests() {
		if strings.Contains(q, "/releases") || strings.Contains(q, "/assignment-revisions") {
			t.Errorf("a repeat read %s", q)
		}
	}
}

// TestRuleCreateUnknown: an unknown outcome names rule list as its read, and its repeat gives every
// revision and machine by identifier and the expiry as sent, with no --release and no --composed-by.
func TestRuleCreateUnknown(t *testing.T) {
	f := newRuleFake()
	f.post = `500 {"type":"urn:bronzeward:problem:internal-error","title":"Internal Server Error","status":500}`
	f.answers["/approval-rules"] = `{"items":[]}`
	f.start(t)
	code, out, errOut := ruleRun(t, "y\n", createArgs("--composed-by", "all", "--release", "rel_new")...)
	if code != 3 || out != "" {
		t.Fatalf("exit %d, stdout %q: %s", code, out, errOut)
	}
	holds(t, "block", errOut, "outcome unknown", "rule list --cluster 'cl_labaaaaaaaaaaaaaaaaaaaaaaa'",
		"bronzewardctl --context lab rule create --cluster 'cl_labaaaaaaaaaaaaaaaaaaaaaaa' --operation apply-config --machine 'mch_1,mch_2' --reason 'NTP and labels, this week'"+
			" --fragment 'frv_ntp' --fragment 'frv_labels' --fragment 'frv_ntp2' --profile 'prv_base' --expires-in '168h0m0s' --idempotency-key ")
}

func TestRuleList(t *testing.T) {
	end := func(cause, by, role, reason string) string {
		q := func(s string) string {
			if s == "" {
				return "null"
			}
			return `"` + s + `"`
		}
		return fmt.Sprintf(`{"cause":%q,"at":"2026-11-29T10:00:00Z","revokedBy":%s,"role":%s,"reason":%s,"act":null}`, cause, q(by), q(role), q(reason))
	}
	f := newRuleFake()
	rules := []string{
		ruleBody("rul_active", "active", "null", `["mch_1","mch_2"]`),
		ruleBody("rul_expired", "expired", "null", "null"),
		ruleBody("rul_revoked", "revoked", end("revocation", rulePrn2, "warden", "no longer wanted"), "null"),
		ruleBody("rul_lost", "revoked", end("author-role-lost", "", "", ""), "null"),
		ruleBody("rul_denied", "revoked", "null", "null"),
		ruleBody("rul_epoch", "earlier-epoch", "null", "null"),
		ruleBody("rul_odd", "paused", end("superseded", "", "", ""), `["mch_gone"]`),
		ruleBody("rul_grant", "revoked", end("author-grant-revoked", "", "", ""), "null"),
	}
	f.answers["/approval-rules"] = `{"items":[` + strings.Join(rules, ",") + `]}`
	f.start(t)
	code, out, errOut := ruleRun(t, "", "rule", "list")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 9 || !strings.HasPrefix(lines[0], "STATE") || !strings.HasSuffix(lines[0], "RULE") || !strings.Contains(lines[0], "CLUSTER") {
		t.Fatalf("table:\n%s", out)
	}
	for i, want := range [][]string{
		{"Active", "Apply without a reboot", "worker-1, worker-2", "worker-base, ntp, labels", "Ben Okafor", "2026-12-07 00:12 UTC", "none", "lab-a", "rul_active"},
		{"Expired", "every worker", "expired 2026-12-07 00:12 UTC", "rul_expired"},
		{"Revoked", "by Anna Example, 2026-11-29 10:00 UTC: no longer wanted", "rul_revoked"},
		{"Revoked", "its author no longer holds warden, 2026-11-29 10:00 UTC", "rul_lost"},
		{"Revoked", "its author's access was revoked or is denied", "rul_denied"},
		{"Earlier epoch", "ended by a recovery entry of an earlier version; write a new rule", "rul_epoch"},
		{"paused", "mch_gone (name not read: ", "superseded, 2026-11-29 10:00 UTC", "rul_odd"},
		{"Revoked", "a grant to its author was revoked, 2026-11-29 10:00 UTC", "rul_grant"},
	} {
		holds(t, "row", lines[i+1], want...)
	}
	if strings.Contains(lines[7], "Active") {
		t.Errorf("an unknown state reads Active: %s", lines[7])
	}
	_, out, _ = ruleRun(t, "", "rule", "list", "--cluster", "lab-a", "--state", "active")
	if strings.Contains(out, "CLUSTER") {
		t.Errorf("--cluster repeats the cluster column:\n%s", out)
	}
	if !slices.Contains(f.requests(), "GET /approval-rules") {
		t.Errorf("requests %v", f.requests())
	}
	f.answers["/approval-rules?cluster=cl_labaaaaaaaaaaaaaaaaaaaaaaa&state=revoked"] = `{"items":[]}`
	if _, out, _ = ruleRun(t, "", "rule", "list", "--cluster", "lab-a", "--state", "revoked"); out != "None found.\n" {
		t.Errorf("the filters are not sent: %q", out)
	}
	f.answers["/approval-rules"] = `{"items":[` + rules[0] + `],"next":"c2"}`
	_, out, _ = ruleRun(t, "", "rule", "list", "-o", "json")
	if strings.TrimSpace(out) != f.answers["/approval-rules"] {
		t.Errorf("-o json: %s", out)
	}
	_, out, _ = ruleRun(t, "", "rule", "list")
	holds(t, "one page", out, "Next page: --cursor c2")
}

// In recovery mode an active rule reads Active and approves nothing (persistence and API §10.6), so
// both commands say so; with no active rule shown, or outside recovery mode, neither does.
func TestRuleRecoveryModeNote(t *testing.T) {
	const note = "Approves nothing until recovery mode ends."
	f := newRuleFake()
	f.answers["/approval-rules"] = `{"items":[` + ruleBody("rul_a", "active", "null", "null") + `]}`
	f.answers["/approval-rules/rul_a"] = ruleBody("rul_a", "active", "null", "null")
	f.answers["/approval-rules/rul_x"] = ruleBody("rul_x", "expired", "null", "null")
	f.start(t)
	for _, mode := range []bool{false, true} {
		f.mu.Lock()
		f.recovery = mode
		f.mu.Unlock()
		for _, args := range [][]string{{"rule", "list"}, {"rule", "show", "rul_a"}} {
			code, out, errOut := ruleRun(t, "", args...)
			if code != 0 || strings.Contains(out, note) != mode {
				t.Errorf("recovery mode %t, %v: exit %d, note shown %t:\n%s%s", mode, args, code, strings.Contains(out, note), out, errOut)
			}
			if _, raw, _ := ruleRun(t, "", append(args, "-o", "json")...); strings.Contains(raw, note) {
				t.Errorf("%v -o json is the server's answer: %s", args, raw)
			}
		}
	}
	if _, out, _ := ruleRun(t, "", "rule", "show", "rul_x"); strings.Contains(out, note) {
		t.Errorf("an expired rule does not approve after recovery mode either:\n%s", out)
	}
	f.mu.Lock()
	f.answers["/approval-rules"] = `{"items":[` + ruleBody("rul_x", "expired", "null", "null") + `]}`
	f.mu.Unlock()
	if _, out, _ := ruleRun(t, "", "rule", "list"); strings.Contains(out, note) {
		t.Errorf("no active rule listed:\n%s", out)
	}
}

// Only a recovery entry of an earlier version ends a grant, so grant show says that of one it ended.
func TestGrantShowEarlierEpoch(t *testing.T) {
	f := newRuleFake()
	f.answers["/grants/rg_a"] = `{"id":"rg_a","act":"act_w","at":"2026-11-30T00:12:00Z","epoch":"ep_BWSYNTH-1","grantedBy":"` + rulePrn2 + `","grantedRole":"admin",` +
		`"installation":true,"clusters":null,"end":null,"principal":"` + rulePrn + `","reason":"on call","role":"warden","state":"earlier-epoch"}`
	f.start(t)
	code, out, errOut := ruleRun(t, "", "grant", "show", "rg_a")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	holds(t, "show", out, "Earlier epoch: ended by a recovery entry of an earlier version")
}

func TestRuleShow(t *testing.T) {
	f := newRuleFake()
	f.answers["/approval-rules/rul_a"] = ruleBody("rul_a", "active", "null", `["mch_1","mch_2"]`)
	f.answers["/fragment-revisions/frv_labels"] = `404 {"type":"urn:bronzeward:problem:not-found","title":"Not Found","status":404}`
	f.start(t)
	code, out, errOut := ruleRun(t, "", "rule", "show", "rul_a")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	holds(t, "show", out, "Rule rul_a", "State", "Active", "Cluster", "lab-a", "Plan kind", "Apply without a reboot", "Machines", "worker-1, worker-2",
		"Expires", "2026-12-07 00:12 UTC", "Reason", "NTP and labels, this week", "Author", "Ben Okafor (warden)", "Written", "2026-11-30 00:12 UTC",
		"Epoch", "ep_BWSYNTH-2", "End", "none", "Approved content", "worker-base", "shared", "2026-11-20 09:12 UTC by Anna Example",
		"frv_labels (name not read: ", "Identifiers", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "mch_1 (worker-1)", "prv_base", rulePrn, "act_w")
	if strings.Contains(out, "{") {
		t.Errorf("a record shown as raw text:\n%s", out)
	}
	f.answers["/fragment-revisions/frv_labels"] = ruleRevisionBody("frv_labels", "fragment", "labels", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "2026-11-28T08:01:00Z", `,"layer":"role"`)
	_, out, _ = ruleRun(t, "", "rule", "show", "rul_a")
	holds(t, "own", out, "the cluster's own")
	_, out, _ = ruleRun(t, "", "rule", "show", "rul_a", "-o", "json")
	if strings.TrimSpace(out) != f.answers["/approval-rules/rul_a"] {
		t.Errorf("-o json: %s", out)
	}
	code, _, errOut = ruleRun(t, "", "rule", "show", "rul_none")
	if code != 1 {
		t.Errorf("exit %d", code)
	}
	holds(t, "404", errOut, "no such cluster, or no such rule")
}

const revokeSentence = "This records the rule's end, by you. The rule approves no further plan. A plan it approved since the last recovery and not yet " +
	"committed can no longer run. A committed operation is not stopped, and a plan a person approved after a recovery is not affected."

func TestRuleRevoke(t *testing.T) {
	revoked := `{"rule":"rul_a","revokedBy":"` + rulePrn2 + `","role":"warden","reason":"done","act":"act_r","epoch":"ep_BWSYNTH-2","at":"2026-11-30T01:00:00Z"}`
	for _, state := range []string{"active", "expired", "earlier-epoch", "revoked"} {
		f := newRuleFake()
		// Revoke is offered while no end is recorded, whatever the state.
		f.answers["/approval-rules/rul_a"], f.post = ruleBody("rul_a", state, "null", "null"), revoked
		f.start(t)
		code, out, errOut := ruleRun(t, "y\n", "rule", "revoke", "rul_a", "--reason", "done")
		if code != 0 || out != "Revocation of rule rul_a recorded by Anna Example (warden), act act_r.\n" {
			t.Errorf("%s: exit %d, stdout %q: %s", state, code, out, errOut)
		}
		holds(t, state, errOut, "Rule rul_a", "NTP and labels, this week", revokeSentence+"\n", "Revoke it? [y/N]: ")
		if got := f.took(); len(got) != 1 || got[0] != `/approval-rules/rul_a/revocations {"reason":"done"}` {
			t.Errorf("%s: posts %v", state, got)
		}
	}
	for _, stdin := range []string{"n\n", "\n", ""} {
		f := newRuleFake()
		f.answers["/approval-rules/rul_a"] = ruleBody("rul_a", "active", "null", "null")
		f.start(t)
		if code, out, errOut := ruleRun(t, stdin, "rule", "revoke", "rul_a", "--reason", "done"); code != 2 || out != "" || len(f.took()) != 0 {
			t.Errorf("%q: exit %d, stdout %q, posts %v: %s", stdin, code, out, f.took(), errOut)
		}
	}
	f := newRuleFake()
	f.answers["/approval-rules/rul_a"] = ruleBody("rul_a", "revoked", `{"cause":"author-role-lost","at":"2026-11-29T10:00:00Z"}`, "null")
	f.start(t)
	code, out, errOut := ruleRun(t, "y\n", "rule", "revoke", "rul_a", "--reason", "done")
	if code != 1 || out != "" || len(f.took()) != 0 || strings.Contains(errOut, "Revoke it?") {
		t.Errorf("ended: exit %d, stdout %q, posts %v: %s", code, out, f.took(), errOut)
	}
	holds(t, "ended", errOut, "its author no longer holds warden", "This rule already has an end. Nothing changed.")
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"rule", "revoke", "rul_a"}, "--reason: give a reason of 1 to 1024 bytes"},
		{[]string{"rule", "revoke", "rul_a", "--reason", "r", "--no-input"}, "--no-input forbids; nothing was sent"},
	} {
		g := newRuleFake()
		g.start(t)
		if code, _, errOut := ruleRun(t, "y\n", c.args...); code != 2 || len(g.requests()) != 0 || !strings.Contains(errOut, c.want) {
			t.Errorf("%v: exit %d, requests %v: %s", c.args, code, g.requests(), errOut)
		}
	}
	// A repeat is sent even though the rule now reads ended: the first attempt may have ended it.
	r := newRuleFake()
	r.answers["/approval-rules/rul_a"], r.post = ruleBody("rul_a", "revoked", `{"cause":"revocation","at":"2026-11-29T10:00:00Z"}`, "null"), revoked
	r.start(t)
	if code, _, errOut := ruleRun(t, "y\n", "rule", "revoke", "rul_a", "--reason", "done", "--idempotency-key", "BWSYNTHkey0000000000AA",
		"--expect-epoch", "ep_BWSYNTH-2", "--expect-principal", "svc_BWSYNTH"); code != 0 || len(r.took()) != 1 {
		t.Errorf("repeat: exit %d, posts %v: %s", code, r.took(), errOut)
	}
	u := newRuleFake()
	u.answers["/approval-rules/rul_a"] = ruleBody("rul_a", "active", "null", "null")
	u.post = `500 {"type":"urn:bronzeward:problem:internal-error","title":"Internal Server Error","status":500}`
	u.start(t)
	code, _, errOut = ruleRun(t, "y\n", "rule", "revoke", "rul_a", "--reason", "done")
	if code != 3 {
		t.Errorf("unknown: exit %d", code)
	}
	holds(t, "unknown", errOut, "rule show 'rul_a'", "shows state active", "--idempotency-key ")
}

// TestRulePeople: what goes to standard error before a question names its people in every output
// format, and a name that cannot be read is shown by identifier with that read's failure.
func TestRulePeople(t *testing.T) {
	revoke := []string{"rule", "revoke", "rul_a", "--reason", "done"}
	for _, format := range []string{"table", "json", "yaml"} {
		for _, c := range []struct {
			args []string
			want []string
		}{
			{createArgs("--composed-by", "all"), []string{"published 2026-11-29 14:02 UTC by Ben Okafor:\n"}},
			{revoke, []string{"Ben Okafor (warden)", "2026-11-20 09:12 UTC by Anna Example"}},
		} {
			f := newRuleFake()
			f.answers["/approval-rules/rul_a"] = ruleBody("rul_a", "active", "null", "null")
			f.start(t)
			_, _, errOut := ruleRun(t, "n\n", append(slices.Clone(c.args), "-o", format)...)
			holds(t, format+" "+c.args[1], errOut, c.want...)
			if strings.Contains(errOut, "name not read") {
				t.Errorf("%s %s: a name is said to be unread:\n%s", format, c.args[1], errOut)
			}
		}
		for _, args := range [][]string{createArgs("--composed-by", "all"), revoke} {
			f := newRuleFake()
			f.answers["/approval-rules/rul_a"] = ruleBody("rul_a", "active", "null", "null")
			f.answers["/principals"] = `404 {"type":"urn:bronzeward:problem:not-found","title":"Not Found","status":404}`
			f.start(t)
			_, _, errOut := ruleRun(t, "n\n", append(slices.Clone(args), "-o", format)...)
			holds(t, format+" "+args[1]+" unread", errOut, rulePrn+" (name not read: GET /api/v1/principals", "404")
		}
	}
	// An identifier the read answers with no name for is shown as unnamed, and says so.
	f := newRuleFake()
	f.answers["/approval-rules/rul_a"] = ruleBody("rul_a", "active", "null", "null")
	f.answers["/principals"] = `{"items":[{"id":"` + rulePrn + `","kind":"unknown"}]}`
	f.start(t)
	_, out, errOut := ruleRun(t, "", "rule", "show", "rul_a")
	holds(t, "no name given", out+errOut, rulePrn+" (name not read: GET /api/v1/principals gives no name for it)")
}

// TestRuleRefusals: each row of §5.10 "Refusals" as the command says it.
func TestRuleRefusals(t *testing.T) {
	problem := func(status int, code, extra string) string {
		return fmt.Sprintf(`%d {"type":"urn:bronzeward:problem:%s","title":"Refused","status":%d%s}`, status, code, status, extra)
	}
	for _, c := range []struct {
		name, post string
		revoke     bool
		want       []string
	}{
		{"role", problem(403, "forbidden", `,"roles":["warden","admin"]`), false, []string{"Needs one of the roles [warden admin]."}},
		{"human", problem(403, "forbidden", `,"humanOnly":true`), true, []string{"This needs a person signed in, not an automation token."}},
		{"recovery", problem(409, "recovery-mode-active", ""), false,
			[]string{"This server was started for recovery: no rule can be written until it is restarted normally."}},
		{"invalid", problem(422, "validation-failed", `,"detail":"content names a revision that is not of the cluster or the library: frv_labels"`), false,
			[]string{"Not written", "frv_labels", "frv_labels is labels"}},
		{"not found", problem(404, "not-found", ""), false, []string{"no such cluster, or no such rule"}},
		{"ended", problem(409, "conflict", `,"detail":"the approval rule has already ended; an end is permanent"`), true,
			[]string{"This rule already has an end. Nothing changed.", "Rule rul_a"}},
	} {
		f := newRuleFake()
		f.answers["/approval-rules/rul_a"], f.post = ruleBody("rul_a", "active", "null", "null"), c.post
		f.start(t)
		args := createArgs("--composed-by", "all")
		if c.revoke {
			args = []string{"rule", "revoke", "rul_a", "--reason", "done"}
		}
		code, out, errOut := ruleRun(t, "y\n", args...)
		if code != 1 || out != "" {
			t.Errorf("%s: exit %d, stdout %q", c.name, code, out)
		}
		holds(t, c.name, errOut, c.want...)
		if c.name == "ended" {
			n := 0
			for _, q := range f.requests() {
				if q == "GET /approval-rules/rul_a" {
					n++
				}
			}
			if n != 2 {
				t.Errorf("the rule is read %d times; want it read again after the conflict", n)
			}
		}
	}
}
