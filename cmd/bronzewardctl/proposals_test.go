package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// proposalFake serves what proposal list, show and accept read and write: a server of the given API revision, cluster
// lab-a (cl_labaaaaaaaaaaaaaaaaaaaaaaa) of five machines, the proposals answer, the cluster's drafts, and the acceptance route. Every text is
// synthetic; "BWSYNTH-" marks what a pipe must never carry.
type proposalFake struct {
	mu            sync.Mutex
	revision      int
	body          string // the proposals answer
	drafts        string // the items of GET /drafts
	listEpoch     string // the epoch the answer to GET /drafts carries, when not empty
	clustersEpoch string // the same for GET /clusters
	post          string // the answer of the acceptance; a leading three-digit status is the status, "redirect" an unknown outcome
	noMachines    bool   // GET /machines is refused, as in a short outage of that route
	lostCreate    bool   // the answer to POST /drafts leaves its outcome unknown
	reads         []string
	writes        []string
}

const (
	proposalFingerprint = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	// proposalsAnswer: shared-settings (all) with worker-3 not the same, worker-settings, and the control planes' group
	// not offered, with worker-3 in no group at all.
	proposalsAnswer = `{"cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","fingerprint":"` + proposalFingerprint + `","proposals":[
 {"name":"shared-settings","layer":"cluster","role":null,"document":"machine:\n  sysctls:\n    vm.max_map_count: \"65530\"\n    BWSYNTH-value: \"x\"\n",
  "covers":[{"machine":"mch_1","verdict":"same"},{"machine":"mch_2","verdict":"same"},{"machine":"mch_3","verdict":"same"},{"machine":"mch_4","verdict":"same"}],
  "leftOut":[{"machine":"mch_5","verdict":"not-same","differences":[{"kind":"","name":"","path":"/machine/sysctls/BWSYNTH-path"}]}]},
 {"name":"worker-settings","layer":"role","role":"worker","document":"machine:\n  files:\n    - a\n    - b\n",
  "covers":[{"machine":"mch_3","verdict":"same"},{"machine":"mch_4","verdict":"same"}],"leftOut":[]}],
 "leftOut":[{"machine":"mch_5","reason":"release-waits"}],
 "notOffered":[{"name":"controlplane-settings","layer":"role","role":"controlplane","why":"nothing-common","leftOut":[]}]}`
	emptyDraft     = `{"id":"drf_empty","cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","title":"Empty one","state":"open","revision":3,"entries":[]}`
	usedDraft      = `{"id":"drf_used","cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","title":"Used","state":"open","revision":5,"entries":[{"kind":"fragment","name":"x"}]}`
	acceptedAnswer = `{"draft":"drf_empty","entries":[]}`
)

func (f *proposalFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	w.Header().Set("Bronzeward-Epoch", "ep_BWSYNTH-1")
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodGet {
		b, _ := io.ReadAll(r.Body)
		f.writes = append(f.writes, fmt.Sprintf("%s %s if-match=%s key=%t epoch=%s body=%s", r.Method, path, r.Header.Get("If-Match"),
			r.Header.Get("Idempotency-Key") != "", r.Header.Get("Bronzeward-Expected-Epoch"), b))
	} else {
		f.reads = append(f.reads, path)
	}
	switch {
	case path == "/server":
		fmt.Fprintf(w, `{"version":"BWSYNTH","apiRevision":%d,"startMode":"normal"}`, f.revision)
	case path == "/identity":
		fmt.Fprint(w, `{"kind":"human","principal":"idn_w","roles":["warden"]}`)
	case path == "/clusters/cl_labaaaaaaaaaaaaaaaaaaaaaaa":
		fmt.Fprint(w, `{"id":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","name":"lab-a"}`)
	case path == "/clusters":
		if f.clustersEpoch != "" {
			w.Header().Set("Bronzeward-Epoch", f.clustersEpoch)
		}
		fmt.Fprint(w, `{"items":[{"id":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","name":"lab-a"}]}`)
	case path == "/machines" && f.noMachines:
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"type":"urn:bronzeward:problem:forbidden","title":"Forbidden","status":403}`)
	case path == "/machines":
		fmt.Fprint(w, `{"items":[`+strings.Join([]string{
			`{"id":"mch_1","name":"cp-1","cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa"}`, `{"id":"mch_2","name":"cp-2","cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa"}`,
			`{"id":"mch_3","name":"worker-1","cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa"}`, `{"id":"mch_4","name":"worker-2","cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa"}`,
			`{"id":"mch_5","name":"worker-3","cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa"}`, `{"id":"mch_9","name":"other","cluster":"cl_other"}`}, ",")+`]}`)
	case path == "/clusters/cl_labaaaaaaaaaaaaaaaaaaaaaaa/proposals":
		fmt.Fprint(w, f.body)
	case path == "/drafts" && r.Method == http.MethodGet:
		if f.listEpoch != "" {
			w.Header().Set("Bronzeward-Epoch", f.listEpoch)
		}
		fmt.Fprint(w, `{"items":[`+f.drafts+`]}`)
	case path == "/drafts" && r.Method == http.MethodPost && f.lostCreate:
		http.Redirect(w, r, "https://BWSYNTH.example.invalid/", http.StatusTemporaryRedirect)
	case path == "/drafts" && r.Method == http.MethodPost:
		w.Header().Set("ETag", `"1-BWSYNTH"`)
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"id":"drf_new","cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","title":"Share settings of lab-a","state":"open","revision":1,"entries":[]}`)
	case path == "/drafts/drf_used":
		w.Header().Set("ETag", `"5-BWSYNTH"`)
		fmt.Fprint(w, usedDraft)
	case path == "/drafts/drf_other_cluster":
		w.Header().Set("ETag", `"3-BWSYNTH"`)
		fmt.Fprint(w, strings.Replace(strings.Replace(emptyDraft, "drf_empty", "drf_other_cluster", 1), "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "cl_other", 1))
	case path == "/drafts/drf_empty" || path == "/drafts/drf_new" || path == "/drafts/drf_other":
		w.Header().Set("ETag", `"3-BWSYNTH"`)
		fmt.Fprint(w, strings.Replace(emptyDraft, "drf_empty", strings.TrimPrefix(path, "/drafts/"), 1))
	case strings.HasSuffix(path, "/proposal-acceptances") && r.Method == http.MethodPost:
		if f.post == "redirect" {
			http.Redirect(w, r, "https://BWSYNTH.example.invalid/", http.StatusTemporaryRedirect)
			return
		}
		body, status := f.post, http.StatusOK
		if code, rest, found := strings.Cut(body, " "); found && len(code) == 3 && code[0] >= '4' {
			status, body = int(code[0]-'0')*100+int(code[1]-'0')*10+int(code[2]-'0'), rest
			w.Header().Set("Content-Type", "application/problem+json")
		} else {
			w.Header().Set("ETag", `"4-BWSYNTH"`)
		}
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	default:
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"type":"urn:bronzeward:problem:not-found","title":"Not Found","status":404}`)
	}
}

func (f *proposalFake) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.writes...)
}

func (f *proposalFake) read() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.reads...)
}

// proposalsRead is how many times the proposals were read.
func (f *proposalFake) proposalsRead() int {
	n := 0
	for _, p := range f.read() {
		if strings.HasSuffix(p, "/proposals") {
			n++
		}
	}
	return n
}

func startProposals(t *testing.T) *proposalFake {
	t.Helper()
	f := &proposalFake{revision: 44, body: proposalsAnswer, drafts: emptyDraft, post: acceptedAnswer}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	automationContext(t, srv.URL)
	return f
}

// problem is a refusal in the server's shape.
func problemOf(status int, code, rule, more string) string {
	r := ""
	if rule != "" {
		r = `,"rule":"` + rule + `"`
	}
	return fmt.Sprintf(`%d {"type":"urn:bronzeward:problem:%s","title":"BWSYNTH","status":%d,"instance":"req_BWSYNTH"%s%s}`, status, code, status, r, more)
}

// walk is every key of a decoded answer, wherever it is.
func walk(v any, into *[]string) {
	switch x := v.(type) {
	case map[string]any:
		for k, m := range x {
			*into = append(*into, k)
			walk(m, into)
		}
	case []any:
		for _, m := range x {
			walk(m, into)
		}
	}
}

// list says each proposal in a line with its people, its number of settings, the machines it covers and its projected
// verdict, and each machine left out with its reason in words. It shows no text of any base: no value, no path, and
// for a machine that would get different settings only the way to show.
func TestProposalList(t *testing.T) {
	f := startProposals(t)
	code, out, errOut := ruleRun(t, "", "proposal", "list", "--cluster", "lab-a")
	if code != 0 || errOut != "" {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	holds(t, "the list", out,
		"Settings that repeat on the machines of lab-a (projected, texts only: not what a machine receives or runs):",
		"shared-settings  all machines  2 settings  covers cp-1, cp-2, worker-1, worker-2  projected: same on all 4",
		"worker-settings  workers  2 settings  covers worker-1, worker-2  projected: same on both",
		"left out of shared-settings: worker-3  This machine would get different settings; see bronzewardctl --context 'lab' proposal show 'shared-settings' --cluster 'cl_labaaaaaaaaaaaaaaaaaaaaaaa'\n",
		"Not offered: controlplane-settings (control plane machines)  No setting is shared",
		"Left out: worker-3  A release is waiting to be applied to this machine. Apply it first.")
	for _, never := range []string{"BWSYNTH-value", "BWSYNTH-path", "vm.max_map_count", "mch_"} {
		if strings.Contains(out, never) {
			t.Errorf("the list shows %q:\n%s", never, out)
		}
	}
	if f.proposalsRead() != 1 || len(f.sent()) != 0 {
		t.Errorf("read the proposals %d times and sent %v; want one read and nothing sent", f.proposalsRead(), f.sent())
	}
	// -o json and yaml hold no document and no differences member at any depth, and everything else the answer held.
	if !strings.Contains(proposalsAnswer, `"document"`) || !strings.Contains(proposalsAnswer, `"differences"`) || !strings.Contains(proposalsAnswer, "BWSYNTH-value") {
		t.Fatal("control: the served answer holds no text, so nothing is tested")
	}
	for _, o := range []string{"json", "yaml"} {
		code, out, errOut := ruleRun(t, "", "-o", o, "proposal", "list", "--cluster", "lab-a")
		if code != 0 || errOut != "" {
			t.Fatalf("-o %s: %d\n%s\n%s", o, code, out, errOut)
		}
		for _, never := range []string{"document", "differences", "BWSYNTH-value", "BWSYNTH-path", "vm.max_map_count"} {
			if strings.Contains(out, never) {
				t.Errorf("-o %s shows %q:\n%s", o, never, out)
			}
		}
		holds(t, "-o "+o, out, "shared-settings", "worker-settings", "release-waits", "not-same", proposalFingerprint, "nothing-common")
	}
	_, out, _ = ruleRun(t, "", "-o", "json", "proposal", "list", "--cluster", "lab-a")
	var keys []string
	var v any
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatal(err)
	}
	walk(v, &keys)
	if len(keys) == 0 {
		t.Fatal("control: the walk found no key")
	}
	for _, k := range keys {
		if k == "document" || k == "differences" {
			t.Errorf("-o json holds a %s member", k)
		}
	}
}

// With no proposal the list says why: only groups of one machine, or with nothing in common, say that no setting
// repeats on enough machines; any other reason, or no group, says that nothing can be proposed now.
func TestProposalListNothing(t *testing.T) {
	f := startProposals(t)
	for _, c := range []struct{ name, body, want, not string }{
		{"nothing common", `{"cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","fingerprint":"` + proposalFingerprint + `","proposals":[],"leftOut":[],"notOffered":[` +
			`{"name":"shared-settings","layer":"cluster","role":null,"why":"nothing-common","leftOut":[]},` +
			`{"name":"worker-settings","layer":"role","role":"worker","why":"one-machine","leftOut":[]}]}`,
			"No setting repeats on enough machines.", "Nothing can be proposed now."},
		{"one group too large", `{"cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","fingerprint":"` + proposalFingerprint + `","proposals":[],"leftOut":[],"notOffered":[` +
			`{"name":"shared-settings","layer":"cluster","role":null,"why":"too-large","leftOut":[]},` +
			`{"name":"worker-settings","layer":"role","role":"worker","why":"none-covered","leftOut":[{"machine":"mch_3","verdict":"cannot-decide","reason":"key-differs"}]}]}`,
			"Nothing can be proposed now.", "No setting repeats on enough machines."},
	} {
		f.body = c.body
		code, out, errOut := ruleRun(t, "", "proposal", "list", "--cluster", "lab-a")
		if code != 0 || !strings.Contains(out, c.want) || strings.Contains(out, c.not) {
			t.Errorf("%s: %d\n%s\n%s", c.name, code, out, errOut)
		}
	}
	_, out, _ := ruleRun(t, "", "proposal", "list", "--cluster", "lab-a")
	holds(t, "the reasons of a group", out, "Too large for one fragment", "Fewer than two machines could be compared as the same",
		"This machine's configuration holds a secret where a comparison of texts cannot decide, so it is left out.")
}

// Every reason a machine is left out has its words, and one the client does not know is shown as received.
func TestProposalLeftOutWords(t *testing.T) {
	f := startProposals(t)
	for reason, want := range map[string]string{
		"not-readable":          "You may not read this machine's imported configuration.",
		"release-waits":         "A release is waiting to be applied to this machine. Apply it first.",
		"assignment-full":       "this machine's assignment has no room left for them.",
		"no-applied":            "This machine has no applied configuration yet.",
		"recovery-mode-active":  "This machine's recovery is not accounted for yet.",
		"not-composed":          "Bronzeward could not compose this machine's configuration, or not in time.",
		"unsupported-reference": "holds a secret where a comparison of texts cannot decide",
		"key-differs":           "holds a secret where a comparison of texts cannot decide",
		"renderer":              "This machine's configuration was released for a Talos version that this server does not compose, so the two cannot be compared.",
		"BWSYNTH-new":           "Left out, reason BWSYNTH-new (this client does not know it).",
	} {
		f.body = `{"cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","fingerprint":"` + proposalFingerprint + `","proposals":[],"notOffered":[],"leftOut":[{"machine":"mch_3","reason":"` + reason + `"}]}`
		code, out, errOut := ruleRun(t, "", "proposal", "list", "--cluster", "lab-a")
		if code != 0 || !strings.Contains(out, "Left out: worker-1  ") || !strings.Contains(out, want) {
			t.Errorf("%s: %d\n%s\n%s; want %q", reason, code, out, errOut, want)
		}
	}
}

// What is wrong in the command line is refused before any request but the server's own: show and accept need a terminal,
// no -o form, and a person to answer; the forms of accept do not mix.
func TestProposalUsage(t *testing.T) {
	f := startProposals(t)
	repeat := []string{"--idempotency-key", "BWSYNTH-aaaaaaaaaaaaaaa", "--expect-epoch", "ep_BWSYNTH-1", "--expect-principal", "idn_w", "--if-match", `"3-BWSYNTH"`}
	for name, args := range map[string][]string{
		"list without a cluster":    {"proposal", "list"},
		"list with a name":          {"proposal", "list", "x", "--cluster", "lab-a"},
		"show without a cluster":    {"proposal", "show", "shared-settings"},
		"show without a name":       {"proposal", "show", "--cluster", "lab-a"},
		"show off a terminal":       {"proposal", "show", "shared-settings", "--cluster", "lab-a"},
		"show with -o json":         {"-o", "json", "proposal", "show", "shared-settings", "--cluster", "lab-a"},
		"show with --no-input":      {"--no-input", "proposal", "show", "shared-settings", "--cluster", "lab-a"},
		"accept without a cluster":  {"proposal", "accept", "shared-settings"},
		"accept nothing":            {"proposal", "accept", "--cluster", "lab-a"},
		"accept four":               {"proposal", "accept", "a", "b", "c", "d", "--cluster", "lab-a"},
		"accept an empty name":      {"proposal", "accept", "=x", "--cluster", "lab-a"},
		"accept off a terminal":     {"proposal", "accept", "shared-settings", "--cluster", "lab-a"},
		"accept with --no-input":    {"--no-input", "proposal", "accept", "shared-settings", "--cluster", "lab-a"},
		"a fingerprint of a first":  {"proposal", "accept", "shared-settings", "--cluster", "lab-a", "--fingerprint", proposalFingerprint},
		"the flags of a repeat":     append([]string{"proposal", "accept", "shared-settings", "--cluster", "lab-a"}, repeat...),
		"machines of some":          {"proposal", "accept", "a@mch_1,mch_2", "b", "--cluster", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "--draft", "drf_empty"},
		"a repeat with no flags":    {"proposal", "accept", "a@mch_1,mch_2", "--cluster", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "--draft", "drf_empty", "--fingerprint", proposalFingerprint},
		"a repeat by cluster name":  append([]string{"proposal", "accept", "a@mch_1,mch_2", "--cluster", "lab-a", "--draft", "drf_empty", "--fingerprint", proposalFingerprint}, repeat...),
		"a repeat with no draft":    append([]string{"proposal", "accept", "a@mch_1,mch_2", "--cluster", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "--fingerprint", proposalFingerprint}, repeat...),
		"a repeat with no print":    append([]string{"proposal", "accept", "a@mch_1,mch_2", "--cluster", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "--draft", "drf_empty"}, repeat...),
		"a repeat with one machine": append([]string{"proposal", "accept", "a@mch_1", "--cluster", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "--draft", "drf_empty", "--fingerprint", proposalFingerprint}, repeat...),
		"a repeat by machine name":  append([]string{"proposal", "accept", "a@cp-1,cp-2", "--cluster", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "--draft", "drf_empty", "--fingerprint", proposalFingerprint}, repeat...),
		"a repeat with an empty if": {"proposal", "accept", "a@mch_1,mch_2", "--cluster", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "--draft", "drf_empty", "--fingerprint", proposalFingerprint, "--idempotency-key", "BWSYNTH-aaaaaaaaaaaaaaa", "--expect-epoch", "ep_BWSYNTH-1", "--expect-principal", "idn_w", "--if-match", ""},
	} {
		code, out, errOut := ruleRun(t, "", args...)
		if code != 2 || out != "" || errOut == "" {
			t.Errorf("%s: %d\n%s\n%s", name, code, out, errOut)
		}
	}
	if f.proposalsRead() != 0 || len(f.sent()) != 0 {
		t.Errorf("read the proposals %d times and sent %v; want neither", f.proposalsRead(), f.sent())
	}
}

const acceptRepeated = `{"accept":[{"machines":["mch_1","mch_2"],"name":"shared-settings","proposal":"shared-settings"},` +
	`{"machines":["mch_3","mch_4"],"name":"workers","proposal":"worker-settings"}],"fingerprint":"` + proposalFingerprint + `"}`

// A repeat sends the request the block printed, with the key, the epoch and the ETag as given, and reads and asks nothing
// else: no proposal, no draft, no machine.
func TestProposalAcceptRepeat(t *testing.T) {
	f := startProposals(t)
	args := []string{"proposal", "accept", "shared-settings@mch_1,mch_2", "worker-settings=workers@mch_3,mch_4", "--cluster", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "--draft", "drf_empty",
		"--fingerprint", proposalFingerprint, "--idempotency-key", "BWSYNTH-aaaaaaaaaaaaaaa", "--expect-epoch", "ep_BWSYNTH-1", "--expect-principal", "idn_w", "--if-match", `"3-BWSYNTH"`}
	code, out, errOut := ruleRun(t, "", args...)
	if code != 0 {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	holds(t, "the answer", out, "Accepted into draft drf_empty. Publish it with: bronzewardctl --context 'lab' publish 'drf_empty'")
	want := `POST /drafts/drf_empty/proposal-acceptances if-match="3-BWSYNTH" key=true epoch=ep_BWSYNTH-1 body=` + acceptRepeated
	if got := f.sent(); len(got) != 1 || got[0] != want {
		t.Errorf("sent %q, want %q", got, want)
	}
	if f.proposalsRead() != 0 {
		t.Errorf("a repeat read the proposals %d times", f.proposalsRead())
	}
	for _, p := range f.read() {
		if strings.HasPrefix(p, "/drafts") || strings.HasPrefix(p, "/machines") {
			t.Errorf("a repeat read %s", p)
		}
	}
}

// A write whose outcome is unknown names the draft's read and prints the repeat as the second form, with the machines
// of each proposal, the fingerprint and the cluster and the draft by their IDs, and the values the repeat must give.
func TestProposalAcceptUnknownOutcome(t *testing.T) {
	f := startProposals(t)
	f.post = "redirect"
	rec := tap(t, f)
	code, out, errOut := ruleRun(t, "", "proposal", "accept", "shared-settings@mch_1,mch_2", "--cluster", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", "--draft", "drf_empty",
		"--fingerprint", proposalFingerprint, "--idempotency-key", "BWSYNTH-aaaaaaaaaaaaaaa", "--expect-epoch", "ep_BWSYNTH-1", "--expect-principal", "idn_w", "--if-match", `"3-BWSYNTH"`)
	if code != 3 || out != "" {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	holds(t, "the block", errOut, "outcome unknown", "draft show 'drf_empty'", "--idempotency-key BWSYNTH-aaaaaaaaaaaaaaa", "--if-match '\"3-BWSYNTH\"'",
		"'shared-settings@mch_1,mch_2' --cluster 'cl_labaaaaaaaaaaaaaaaaaaaaaaa' --draft 'drf_empty' --fingerprint '"+proposalFingerprint+"' --idempotency-key ")
	rec.again(t, errOut, "")
}

// The number of settings is the same for the two clients: web/src/proposal-state.test.ts reads the same cases.
func TestSettingCount(t *testing.T) {
	raw, err := os.ReadFile("../../web/src/setting-count-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []struct {
			Name, Doc string
			Want      int
		}
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) < 5 {
		t.Fatalf("control: %d cases", len(file.Cases))
	}
	for _, c := range file.Cases {
		if got, err := settingCount(c.Doc); err != nil || got != c.Want {
			t.Errorf("%s: %d, %v; want %d", c.Name, got, err, c.Want)
		}
	}
}

// shellWords splits a line as a POSIX shell reads it, for the words a person pastes: single quotes hold everything but a
// single quote, and a word goes on until a blank outside the quotes. A character after the closing quote belongs to the
// same word, which is what makes a full stop there a different argument.
func shellWords(line string) []string {
	var words []string
	var cur strings.Builder
	started, quoted, escaped := false, false, false
	for _, r := range line {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case quoted && r == '\'':
			quoted = false
		case quoted:
			cur.WriteRune(r)
		case r == '\\':
			escaped, started = true, true
		case r == '\'':
			quoted, started = true, true
		case r == ' ':
			if started {
				words, started = append(words, cur.String()), false
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if started {
		words = append(words, cur.String())
	}
	return words
}

// The splitter reads the way a shell does: its control is a word that holds a space in quotes, and a stop after the closing
// quote that stays part of the word, which is what a pasted `--cluster 'lab-a'.` asks for.
func TestShellWordsControl(t *testing.T) {
	if got := strings.Join(shellWords(`a 'b c'. 'it'\''s'`), "|"); got != `a|b c.|it's` {
		t.Errorf("the splitter read %q", got)
	}
}

// pointerAfter is the arguments of the command a line points to: what follows "see " or "with: ", to the end of the line.
func pointerAfter(t *testing.T, line, from string) []string {
	t.Helper()
	_, rest, ok := strings.Cut(line, from)
	if !ok {
		t.Fatalf("no %q in %q", from, line)
	}
	return shellWords(rest)
}

// The pointer from list to show is a command a person can paste: read as a shell reads it, its arguments are the command,
// the proposal and the cluster by its identifier, with nothing after the last one; and where the left-out machine belongs to
// no proposal there is no pointer at all.
func TestLeftOutPointerToShowIsPasteable(t *testing.T) {
	notSame := apitypes.ProposalLeftOutVerdictNotSame
	l := apitypes.ProposalLeftOut{Machine: "mch_1", Verdict: &notSame}
	for _, c := range []struct {
		proposal, cluster string
		want              []string
	}{
		{"shared-settings", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", []string{"bronzewardctl", "proposal", "show", "shared-settings", "--cluster", "cl_labaaaaaaaaaaaaaaaaaaaaaaa"}},
		{"shared-settings", "lab a", []string{"bronzewardctl", "proposal", "show", "shared-settings", "--cluster", "lab a"}},
	} {
		got := pointerAfter(t, leftOutWords(nil, l, c.proposal, c.cluster, false), "see ")
		if !slices.Equal(got, c.want) {
			t.Errorf("proposal %q cluster %q: pasted, the arguments are %q, want %q", c.proposal, c.cluster, got, c.want)
		}
	}
	if got, want := leftOutWords(nil, l, "", "cl_labaaaaaaaaaaaaaaaaaaaaaaa", false), "This machine would get different settings."; got != want {
		t.Errorf("no proposal: %q, want %q", got, want)
	}
}

// Both pointers of list and the retry after a stale read name the cluster by its identifier, which no other cluster shares,
// where a name can repeat: asked by name or by identifier, the pasted command is the same.
func TestProposalPointersNameTheClusterByIdentifier(t *testing.T) {
	f := startProposals(t)
	for _, ref := range []string{"lab-a", "cl_labaaaaaaaaaaaaaaaaaaaaaaa"} {
		_, out, errOut := ruleRun(t, "", "proposal", "list", "--cluster", ref)
		var line string
		for _, l := range strings.Split(out, "\n") {
			if strings.Contains(l, "left out of shared-settings") {
				line = l
			}
		}
		if got, want := pointerAfter(t, line, "see "), []string{"bronzewardctl", "--context", "lab", "proposal", "show", "shared-settings", "--cluster", "cl_labaaaaaaaaaaaaaaaaaaaaaaa"}; !slices.Equal(got, want) {
			t.Errorf("--cluster %s: the list points to %q, want %q\n%s\n%s", ref, got, want, out, errOut)
		}
	}
	// A group that offers no proposal points to show too.
	f.body = `{"cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","fingerprint":"` + proposalFingerprint + `","proposals":[],"leftOut":[],"notOffered":[` +
		`{"name":"workers-group","layer":"role","role":"worker","why":"none-covered","leftOut":[` +
		`{"machine":"mch_3","verdict":"not-same","differences":[{"kind":"","name":"","path":"/machine/sysctls"}]}]}]}`
	_, out, errOut := ruleRun(t, "", "proposal", "list", "--cluster", "lab-a")
	var line string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "see ") {
			line = l
		}
	}
	if got, want := pointerAfter(t, line, "see "), []string{"bronzewardctl", "--context", "lab", "proposal", "show", "workers-group", "--cluster", "cl_labaaaaaaaaaaaaaaaaaaaaaaa"}; !slices.Equal(got, want) {
		t.Errorf("a group with no proposal: the list points to %q, want %q\n%s\n%s", got, want, out, errOut)
	}
	p := &client.Problem{Status: 409, Doc: map[string]any{"type": "urn:bronzeward:problem:stale-input"}}
	s := &proposalSet{cluster: apitypes.ClusterBody{Id: "cl_labaaaaaaaaaaaaaaaaaaaaaaa", Name: "lab-a"}}
	err := proposalRefused(p, s, nil)
	if got, want := pointerAfter(t, err.Error(), "with: "), []string{"bronzewardctl", "proposal", "list", "--cluster", "cl_labaaaaaaaaaaaaaaaaaaaaaaa"}; !slices.Equal(got, want) {
		t.Errorf("the retry after a stale read points to %q, want %q\n%v", got, want, err)
	}
}

// A machine the proposals name and a machine list that was read does not hold is "a machine", never its identifier.
func TestProposalListWithAMachineTheListDoesNotHold(t *testing.T) {
	f := startProposals(t)
	f.body = strings.ReplaceAll(proposalsAnswer, "mch_2", "mch_7")
	code, out, errOut := ruleRun(t, "", "proposal", "list", "--cluster", "lab-a")
	if code != 0 || !strings.Contains(out, "a machine") || strings.Contains(out+errOut, "mch_") {
		t.Errorf("%d\n%s\n%s", code, out, errOut)
	}
}

// With the machine list refused, list still shows the proposals, each with the count of machines it covers and not one
// identifier, says that names could not be read, and exits 0. With the list read, the same command shows names, so the
// fixture does reach the code.
func TestProposalListWithoutMachineNames(t *testing.T) {
	f := startProposals(t)
	code, out, errOut := ruleRun(t, "", "proposal", "list", "--cluster", "lab-a")
	if code != 0 || !strings.Contains(out, "covers cp-1, cp-2, worker-1, worker-2") || errOut != "" {
		t.Fatalf("control, machines read: %d\n%s\n%s", code, out, errOut)
	}
	f.noMachines = true
	code, out, errOut = ruleRun(t, "", "proposal", "list", "--cluster", "lab-a")
	if code != 0 {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	holds(t, "the list", out, "shared-settings", "covers 4 machines", "worker-settings", "covers 2 machines", "left out of shared-settings: a machine  ", "Left out: a machine  ")
	holds(t, "the notice", errOut, "Machine names could not be read", "Run this again to show them.")
	if strings.Contains(out+errOut, "mch_") {
		t.Errorf("a machine identifier is shown:\n%s\n%s", out, errOut)
	}
}
