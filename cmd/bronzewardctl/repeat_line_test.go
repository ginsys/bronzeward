package main

// The outcome-unknown block ends with one command line that repeats the request
// (ginsys/bronzeward#1472; client-contracts.md §8.4 item 4). Each test reads that line back through a
// POSIX shell, runs what it says and compares the request on the wire with the first one.

import (
	"bytes"
	"flag"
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

// sentWrite is one write as the server got it.
type sentWrite struct{ method, uri, body, key, epoch, ifMatch string }

// dropping answers reads and redirects every write, which leaves its outcome unknown.
type dropping struct {
	mu      sync.Mutex
	answers map[string]string // method and path without /api/v1
	reads   http.Handler      // another test's fake, for the reads answers does not hold
	writes  []sentWrite
}

func (d *dropping) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		b, _ := io.ReadAll(r.Body)
		d.mu.Lock()
		d.writes = append(d.writes, sentWrite{r.Method, r.URL.RequestURI(), string(b), r.Header.Get("Idempotency-Key"),
			r.Header.Get("Bronzeward-Expected-Epoch"), r.Header.Get("If-Match")})
		d.mu.Unlock()
		w.Header().Set("Bronzeward-Epoch", "ep_BWSYNTH-1")
		http.Redirect(w, r, "https://BWSYNTH.example.invalid/", http.StatusTemporaryRedirect)
		return
	}
	a, ok := d.answers[strings.TrimPrefix(r.URL.Path, "/api/v1")]
	if !ok && d.reads != nil {
		d.reads.ServeHTTP(w, r)
		return
	}
	w.Header().Set("Bronzeward-Epoch", "ep_BWSYNTH-1")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", `"r1"`)
	switch {
	case ok:
		fmt.Fprint(w, a)
	case r.URL.Path == "/api/v1/server":
		fmt.Fprint(w, `{"version":"BWSYNTH","apiRevision":99,"startMode":"normal","settleFloorSeconds":30,"maxTransportDeadlineSeconds":120}`)
	case r.URL.Path == "/api/v1/identity":
		fmt.Fprint(w, `{"kind":"service","principal":"svc_BWSYNTH"}`)
	default:
		http.NotFound(w, r)
	}
}

func (d *dropping) took() []sentWrite {
	d.mu.Lock()
	defer d.mu.Unlock()
	w := d.writes
	d.writes = nil
	return w
}

// repeatWords is the arguments of the command on the line after the block's "run:", as a POSIX shell
// reads them; nil when the block prints no repeat line.
func repeatWords(errOut string) []string {
	_, after, ok := strings.Cut(errOut, "To repeat exactly this request, run:\n")
	if !ok {
		return nil
	}
	line, _, _ := strings.Cut(after, "\n")
	words := shellWords(strings.TrimSpace(line))
	if len(words) == 0 || words[0] != "bronzewardctl" {
		return nil
	}
	return words[1:]
}

// tapped keeps every write another test's fake serves.
type tapped struct {
	fake   http.Handler
	mu     sync.Mutex
	writes []sentWrite
}

// tap puts a server that keeps the writes in front of fake, and points the context at it.
func tap(t *testing.T, fake http.Handler) *tapped {
	t.Helper()
	p := &tapped{fake: fake}
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	automationContext(t, srv.URL)
	return p
}

func (p *tapped) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		b, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(b))
		p.mu.Lock()
		p.writes = append(p.writes, sentWrite{r.Method, r.URL.RequestURI(), string(b), r.Header.Get("Idempotency-Key"),
			r.Header.Get("Bronzeward-Expected-Epoch"), r.Header.Get("If-Match")})
		p.mu.Unlock()
	}
	p.fake.ServeHTTP(w, r)
}

func (p *tapped) all() []sentWrite {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.writes)
}

// again runs the line the block printed, with stdin, and checks that what it sends is the write of the
// block's key, unchanged, once or with the client's own retries.
func (p *tapped) again(t *testing.T, errOut, stdin string) {
	t.Helper()
	words := repeatWords(errOut)
	before := p.all()
	at := slices.IndexFunc(before, func(w sentWrite) bool { return slices.Contains(words, w.key) })
	if at < 0 {
		t.Fatalf("no write has the printed key: %q in\n%s", words, errOut)
	}
	setStdin(t, stdin)
	code, _, said := runCtl(t, words...)
	after := p.all()
	sent := after[len(before):]
	if len(sent) == 0 || slices.ContainsFunc(sent, func(w sentWrite) bool { return w != before[at] }) {
		t.Errorf("%q: exit %d, sent %+v, want %+v again\n%s", words, code, sent, before[at], said)
	}
}

type repeatCase struct {
	name    string
	args    []string
	stdin   string
	answers map[string]string
	reads   func() http.Handler
	says    string // a sentence the block must hold
	never   string // text the block must not hold
}

const (
	twoClusters = `{"items":[{"id":"cl_oneaaaaaaaaaaaaaaaaaaaaaaa","name":"alpha"},{"id":"cl_twoaaaaaaaaaaaaaaaaaaaaaaa","name":"beta"}]}`
	oneMachine  = `{"items":[{"id":"mch_b","name":"db-1","cluster":"cl_oneaaaaaaaaaaaaaaaaaaaaaaa"}]}`
	openDraft   = `{"id":"drf_a","cluster":"cl_oneaaaaaaaaaaaaaaaaaaaaaaa","state":"open","revision":1,"title":"t","entries":[]}`
	oneFragment = `{"items":[{"id":"frg_1","cluster":"cl_oneaaaaaaaaaaaaaaaaaaaaaaa","name":"base","revision":"frv_a"}]}`
)

func inventory() map[string]string {
	return map[string]string{"/clusters": twoClusters, "/machines": oneMachine,
		"/machines/mch_b": `{"id":"mch_b","name":"db-1","cluster":"cl_oneaaaaaaaaaaaaaaaaaaaaaaa"}`}
}

func drafted() map[string]string {
	a := inventory()
	a["/drafts/drf_a"], a["/fragments"], a["/profiles"] = openDraft, oneFragment, `{"items":[]}`
	return a
}

func repeatCases(tokenFile, keyFile string) []repeatCase {
	quoted := `it's "one" word`
	add := []string{"cluster", "add", "--name", quoted, "--endpoint", "https://k.example.invalid:6443", "--contract", "v1.14", "--talos-cluster-id", "BWSYNTH"}
	ifm := []string{"--if-match", `"r1"`}
	with := func(a []string, more ...string) []string { return append(append([]string{}, a...), more...) }
	return []repeatCase{
		{name: "cluster add", args: add},
		{name: "cluster add, -- at the end", args: with(add, "--")},
		{name: "cluster add, -- between the words", args: []string{"--", "cluster", "--context", "lab", "add", "--name", "a"}},
		{name: "import start, --marks=false", args: with([]string{"import", "start", "--machine", "mch_b", "--draft", "drf_a", "--marks=false", "--no-wait"}, ifm...),
			answers: inventory(), never: "give the marks"},
		{name: "cluster add, token on standard input", args: with(add, "--token-stdin"), stdin: "bwt_BWSYNTH.piped-secret\n",
			says: "give the token on standard input again", never: "piped-secret"},
		{name: "cluster add, token file", args: with(add, "--token-file="+tokenFile), never: "filed-secret"},
		{name: "cluster delete by name", args: []string{"cluster", "delete", "orchard"}, stdin: "y\n",
			answers: map[string]string{"/clusters": `{"items":[{"id":"cl_bwsynthaaaaaaaaaaaaaaaaaaa","name":"orchard"}]}`,
				"/clusters/cl_bwsynthaaaaaaaaaaaaaaaaaaa/deletion": deletePreview}},
		{name: "cluster first-key", args: []string{"cluster", "first-key", "--cluster", "cl_oneaaaaaaaaaaaaaaaaaaaaaaa", "--kind", "secrets-bundle", "--endpoint", "10.0.0.9", "--file", keyFile},
			never: "BWSYNTH: document"},
		{name: "machine add", args: []string{"machine", "add", "--cluster", "cl_oneaaaaaaaaaaaaaaaaaaaaaaa", "--talos-node-id", "n1", "--talos-endpoint", "10.0.0.9"}},
		{name: "machine rename by name", args: []string{"machine", "rename", "db-1", "--cluster", "alpha", "--name", "db-2"}, answers: inventory()},
		{name: "machine set-endpoint by name", args: []string{"machine", "set-endpoint", "db-1", "--talos-endpoint", "10.0.0.9"}, answers: inventory()},
		{name: "machine freeze by name", args: []string{"machine", "freeze", "--cluster=alpha", "db-1", "--reason", quoted}, answers: inventory()},
		{name: "plan create by name", args: []string{"plan", "create", "--release", "rel_a", "--machine", "db-1", "--cluster", "alpha", "--operation", "adopt"}, answers: inventory()},
		{name: "plan cancel", args: []string{"plan", "cancel", "pln_a", "--reason", "r"}},
		{name: "approve", args: []string{"approve", "pln_BWSYNTH"}, stdin: "y\n", reads: func() http.Handler {
			return &planFake{state: "proposed", op: "apply-config", evidence: diffEvidence, desired: "rel_BWSYNTH", assignment: "asr_BWSYNTH-1"}
		}},
		{name: "approval revoke", args: []string{"approval", "revoke", "apr_a", "--reason", "r"}},
		{name: "draft create", args: []string{"draft", "create", "--cluster", "cl_oneaaaaaaaaaaaaaaaaaaaaaaa", "--title", "two words"}},
		{name: "draft discard", args: with([]string{"draft", "discard", "drf_a"}, ifm...)},
		{name: "publish", args: with([]string{"publish", "drf_a", "--no-wait"}, ifm...)},
		{name: "fragment set", args: with([]string{"fragment", "set", "f", "--draft", "drf_a", "--layer", "role", "--file", "-"}, ifm...),
			stdin: "machine:\n  nodeLabels:\n    a: b\n", answers: drafted(), says: "give the document on standard input again"},
		{name: "fragment rm", args: with([]string{"fragment", "rm", "f", "--draft", "drf_a"}, ifm...), answers: drafted()},
		{name: "fragment adopt, the head's revision", args: with([]string{"fragment", "adopt", "base", "--draft", "drf_a"}, ifm...),
			answers: map[string]string{"/drafts/drf_a": openDraft, "/fragments": `{"items":[{"id":"frg_1","cluster":null,"name":"base","revision":"frv_a"}]}`,
				"/fragments/frg_1/adoptions": `{"items":[]}`}},
		{name: "fragment detach", args: with([]string{"fragment", "detach", "base", "--draft", "drf_a"}, ifm...)},
		{name: "profile set by fragment name", args: with([]string{"profile", "set", "p", "--draft", "drf_a", "--fragments", "base"}, ifm...), answers: drafted()},
		{name: "assignment set by name", args: with([]string{"assignment", "set", "db-1", "--cluster", "alpha", "--draft", "drf_a", "--profiles", "p1"}, ifm...), answers: drafted()},
		{name: "import start by name", args: with([]string{"import", "start", "--machine", "db-1", "--cluster", "alpha", "--draft", "drf_a", "--no-wait"}, ifm...), answers: inventory()},
		{name: "import continue", args: []string{"import", "continue", "ing_1", "--no-wait"}},
		{name: "import abandon", args: []string{"import", "abandon", "ing_1"}},
		{name: "import mark", args: []string{"import", "mark", "ing_1", "--no-wait"}, stdin: "/machine/token\n", says: "give the marks again", never: "/machine/token"},
		{name: "import-base thin by name", args: with([]string{"import-base", "thin", "db-1", "--draft", "drf_a", "--remove", "/machine/network"}, ifm...), answers: inventory()},
		{name: "import-base thin --keep-all by name", args: with([]string{"import-base", "thin", "db-1", "--draft", "drf_a", "--keep-all"}, ifm...), answers: inventory()},
		{name: "import-base hide", args: []string{"import-base", "hide", "ibr_a", "--reason", "r"}},
		{name: "rule create", args: createArgs("--composed-by", "all"), stdin: "y\n", reads: func() http.Handler { return newRuleFake() }},
		{name: "rule revoke", args: []string{"rule", "revoke", "rul_a", "--reason", "r"}, stdin: "y\n", reads: func() http.Handler {
			f := newRuleFake()
			f.answers["/approval-rules/rul_a"] = ruleBody("rul_a", "active", "null", "null")
			return f
		}},
		{name: "grant create by cluster name", args: []string{"grant", "create", "--iss", "https://idp.example.invalid", "--sub", "o'brien", "--role", "viewer", "--cluster", "alpha", "--reason", "r"},
			stdin: "y\n", answers: map[string]string{"/clusters": `{"items":[{"id":"cl_aaaaaaaaaaaaaaaaaaaaaaaaaa","name":"alpha"}]}`,
				"/clusters/cl_aaaaaaaaaaaaaaaaaaaaaaaaaa": `{"id":"cl_aaaaaaaaaaaaaaaaaaaaaaaaaa","name":"alpha"}`}},
		{name: "grant revoke", args: []string{"grant", "revoke", "grn_a", "--reason", "r"}, stdin: "y\n",
			answers: map[string]string{"/grants/grn_a": `{"id":"grn_a","state":"active","role":"viewer","subject":{"issuer":"https://idp.example.invalid","subject":"s"}}`}},
		{name: "identity revoke", args: []string{"identity", "revoke", "--identity", "idn_a", "--reason", "r"}, stdin: "y\n"},
		{name: "recovery enter", args: []string{"recovery", "enter", "--restored", "family=database,backup=b1,taken-at=2026-11-01T08:00:00Z",
			"--stopped-at", "2026-11-01T08:30:00Z", "--reason", "r"}, stdin: "y\n"},
		{name: "recovery exit", args: []string{"recovery", "exit", "--fact", "a=b c"}},
		{name: "recovery mark by name", args: []string{"recovery", "mark", "db-1"}, answers: inventory()},
		{name: "recovery release by name", args: []string{"recovery", "release", "db-1"}, answers: inventory()},
		{name: "recovery resolve", args: []string{"recovery", "resolve", "op_a", "--reason", "r"},
			answers: map[string]string{"/operations/op_a": `{"id":"op_a","kind":"apply-config","state":"unresolved","attempts":[]}`}},
		{name: "recovery takeover", args: []string{"recovery", "takeover", "op_a", "--reason", "r"},
			answers: map[string]string{"/operations/op_a": `{"id":"op_a","kind":"apply-config","state":"running","attempts":[]}`,
				"/operations/op_a/events": `{"items":[]}`}},
	}
}

func TestUnknownOutcomeRepeatLine(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("bwt_BWSYNTH.filed-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(t.TempDir(), "bundle")
	if err := os.WriteFile(keyFile, []byte("BWSYNTH: document\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range repeatCases(tokenFile, keyFile) {
		t.Run(c.name, func(t *testing.T) {
			d := &dropping{answers: c.answers}
			if c.reads != nil {
				d.reads = c.reads()
			}
			srv := httptest.NewServer(d)
			t.Cleanup(srv.Close)
			automationContext(t, srv.URL)
			run := func(args []string) (int, string) {
				setStdin(t, c.stdin)
				old := os.Stdin // the client reads a piped token from os.Stdin itself
				os.Stdin = stdin
				defer func() { os.Stdin = old }()
				code, _, errOut := runCtl(t, args...)
				return code, errOut
			}
			code, errOut := run(c.args)
			first := d.took()
			if code != 3 || len(first) != 1 {
				t.Fatalf("exit %d with %d writes, want 3 with one:\n%s", code, len(first), errOut)
			}
			if c.says != "" && !strings.Contains(errOut, c.says) {
				t.Errorf("the block does not say %q:\n%s", c.says, errOut)
			}
			if c.never != "" && strings.Contains(errOut, c.never) {
				t.Errorf("the block holds %q:\n%s", c.never, errOut)
			}
			words := repeatWords(errOut)
			if words == nil {
				t.Fatalf("the block does not end with a bronzewardctl command:\n%s", errOut)
			}
			code, errOut = run(words)
			if again := d.took(); code != 3 || len(again) != 1 || again[0] != first[0] {
				t.Errorf("%q: exit %d, sent %+v, want %+v:\n%s", words, code, again, first[0], errOut)
			}
		})
	}
}

// A word a terminal would not show as it is cannot be pasted back, so no command is printed for it.
func TestNoRepeatLineForAWordThatCannotBePrinted(t *testing.T) {
	d := &dropping{}
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	automationContext(t, srv.URL)
	code, _, errOut := runCtl(t, "cluster", "add", "--name", "a\nb")
	if code != 3 || !strings.Contains(errOut, "No command line can be printed") || !strings.Contains(errOut, "--idempotency-key ") || repeatWords(errOut) != nil {
		t.Errorf("exit %d, want the flags and no command:\n%s", code, errOut)
	}
}

// The repeat flags' values are words of the line as the typed ones are.
func TestNoRepeatLineForAFlagValueThatCannotBePrinted(t *testing.T) {
	d := &dropping{}
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	automationContext(t, srv.URL)
	code, _, errOut := runCtl(t, "publish", "drf_a", "--no-wait", "--if-match", "\"r\t1\"")
	if code != 3 || !strings.Contains(errOut, "No command line can be printed") || repeatWords(errOut) != nil {
		t.Errorf("exit %d, want no command:\n%s", code, errOut)
	}
}

// Neither the carry-on line nor proposal accept's draft line is printed with an escaped word.
func TestNoCarryOnLineForAWordThatCannotBePrinted(t *testing.T) {
	words := []string{"cluster", "onboard", "--name", "a\tb"}
	u := &client.Unknown{CarryOn: &client.CarryOn{Why: "BWSYNTH why", Args: words}}
	for name, lines := range map[string][]string{"carry-on": u.Lines(), "draft creation": draftUnknownError{&client.Unknown{}, words}.Lines()} {
		said := strings.Join(lines, "\n")
		if strings.Contains(said, "bronzewardctl cluster onboard") || !strings.Contains(said, "control or direction character") {
			t.Errorf("%s:\n%s", name, said)
		}
	}
}

// With no line, the block still gives what was sent: the identifier of a machine typed by name.
func TestUnprintableArgumentsAreGivenAsSent(t *testing.T) {
	d := &dropping{answers: inventory()}
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	automationContext(t, srv.URL)
	code, _, errOut := runCtl(t, "machine", "freeze", "db-1", "--reason", "a\nb")
	if code != 3 || !strings.Contains(errOut, "these arguments, one per line") || !strings.Contains(errOut, "\n    mch_b\n") ||
		strings.Contains(errOut, "\n    db-1\n") || repeatWords(errOut) != nil {
		t.Errorf("exit %d:\n%s", code, errOut)
	}
}

// A global flag's value is a value, whatever it looks like, and a dash word keeps its "--".
func TestRepeatArgumentsReadFlagsNotTokens(t *testing.T) {
	fs := flag.NewFlagSet("", flag.ContinueOnError)
	fs.String("context", "", "")
	fs.String("token-file", "", "")
	for _, c := range []struct{ typed, want []string }{
		{[]string{"--token-file", "--context"}, []string{"--context", "lab", "--token-file", "--context", "x", "--", "-a"}},
		{[]string{"--context", "--", "--"}, []string{"--context", "--", "x", "--", "-a"}},
		{[]string{"--context="}, []string{"--context", "lab", "x", "--", "-a"}},
	} {
		cmd := &command{global: typedWords(fs, c.typed), name: []string{"x"}}
		cmd.place("-a")
		if got := cmd.args("lab"); !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, want %q", c.typed, got, c.want)
		}
	}
}

// A refused repeat keeps its block's lines: nothing is appended to it.
func TestRefusedPlanRepeatKeepsItsLine(t *testing.T) {
	d := &dropping{answers: inventory()}
	var refuse bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !refuse || r.Method == http.MethodGet {
			d.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Bronzeward-Epoch", r.Header.Get("Bronzeward-Expected-Epoch"))
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusConflict)
		fmt.Fprint(w, `{"type":"urn:bronzeward:problem:conflict","title":"Conflict","status":409,"desired":"rel_b","detail":"BWSYNTH is for the machine's Desired release"}`)
	}))
	t.Cleanup(srv.Close)
	automationContext(t, srv.URL)
	_, _, errOut := runCtl(t, "plan", "create", "--release", "rel_a", "--machine", "mch_b", "--operation", "adopt")
	words := repeatWords(errOut)
	if words == nil {
		t.Fatalf("no line:\n%s", errOut)
	}
	refuse = true
	if code, _, again := runCtl(t, words...); code != 3 || repeatWords(again) == nil {
		t.Errorf("exit %d, want the refused repeat's block with its line:\n%s", code, again)
	}
}

// An empty draft identifier takes no ETag, so no line could repeat it: it is refused before sending.
func TestEmptyDraftIsRefused(t *testing.T) {
	d := &dropping{}
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	automationContext(t, srv.URL)
	for _, args := range [][]string{{"publish", ""}, {"draft", "discard", ""}} {
		if code, _, errOut := runCtl(t, args...); code != 2 || len(d.took()) != 0 || !strings.Contains(errOut, "needs a draft identifier") {
			t.Errorf("%q: exit %d:\n%s", args, code, errOut)
		}
	}
}

// An endpoint with userinfo is refused before anything is sent, and its password is not printed.
func TestEndpointUserinfoIsRefused(t *testing.T) {
	d := &dropping{}
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	automationContext(t, srv.URL)
	const bad = "https://u:BWSYNTH-password@k.example.invalid"
	for _, args := range [][]string{
		{"cluster", "add", "--name", "a", "--endpoint", bad},
		{"cluster", "add", "--name", "a", "--endpoint=" + bad, "--endpoint", "https://k.example.invalid"},
		{"machine", "add", "--cluster", "cl_oneaaaaaaaaaaaaaaaaaaaaaaa", "--talos-node-id", "n1", "--talos-endpoint", "u:BWSYNTH-password@10.0.0.9"},
		{"cluster", "onboard", "--talosconfig", "t", "--name", "a", "--kubernetes-endpoint", bad},
		{"grant", "create", "--iss", bad, "--iss", "https://idp.example.invalid"},
	} {
		code, out, errOut := runCtl(t, args...)
		if code != 2 || len(d.took()) != 0 || !strings.Contains(errOut, "takes no userinfo") || strings.Contains(out+errOut, "BWSYNTH-password") {
			t.Errorf("%q: exit %d:\n%s", args[:2], code, errOut)
		}
	}
	// Another flag's value that reads like one of these flags is a value.
	if _, _, errOut := runCtl(t, "machine", "freeze", "mch_b", "--reason", "--endpoint=a@b"); strings.Contains(errOut, "takes no userinfo") {
		t.Errorf("a reason was read as a flag:\n%s", errOut)
	}
}

// What a command read from standard input is asked for again, and a first key the line no longer
// sends is not.
func TestOnboardInputsAreAskedForAgain(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "in"))
	if err != nil {
		t.Fatal(err)
	}
	old := stdin
	stdin = f
	t.Cleanup(func() { stdin = old; f.Close() })
	e := &env{typed: &command{words: []word{flagWord("talosconfig", f.Name()), flagWord("first-key-file", f.Name())}}}
	for _, c := range []struct {
		line []string
		want []string
	}{
		{[]string{"--first-key-file", f.Name()}, []string{"the talosconfig on standard input", "the first key on standard input"}},
		{[]string{"--skip-first-key"}, []string{"the talosconfig on standard input"}},
	} {
		if got := e.again(c.line); !slices.Equal(got, c.want) {
			t.Errorf("%q: %q, want %q", c.line, got, c.want)
		}
	}
}
