package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ginsys/bronzeward/internal/client"
)

// thinFake serves what import-base thin and draft show read and write: a server of the given API revision, a warden who is a
// person, machine cp1 (mch_1) in cluster cl_labaaaaaaaaaaaaaaaaaaaaaaa, a draft with one import base entry, and the thinning route.
type thinFake struct {
	mu          sync.Mutex
	revision    int
	put         string // the answer of the thinning; a leading three-digit status is the status
	entry       string // the draft's import base entry revision
	parent      string // the entry's parent in the summary, "" for null, "-" for absent, "!" for a revision the caller may not read
	machineDown bool   // the machine read is refused
	applied     string // the machine's applied import base, "" for none
	writes      []string
	reads       []string
}

func (f *thinFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	w.Header().Set("Bronzeward-Epoch", "ep_BWSYNTH-1")
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodGet {
		b, _ := io.ReadAll(r.Body)
		f.writes = append(f.writes, fmt.Sprintf("%s %s if-match=%s body=%s", r.Method, path, r.Header.Get("If-Match"), b))
	} else {
		f.reads = append(f.reads, path)
	}
	switch {
	case path == "/server":
		fmt.Fprintf(w, `{"version":"BWSYNTH","apiRevision":%d,"startMode":"normal"}`, f.revision)
	case path == "/identity":
		fmt.Fprint(w, `{"kind":"human","principal":"idn_w","roles":["warden"]}`)
	case path == "/machines":
		fmt.Fprint(w, `{"items":[{"id":"mch_1","name":"cp1","role":"controlplane","cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","talosEndpoint":"10.0.0.9"}]}`)
	case path == "/machines/mch_1" && f.machineDown:
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"type":"urn:bronzeward:problem:forbidden","title":"Forbidden","status":403}`)
	case path == "/machines/mch_1":
		applied := "null"
		if f.applied != "" {
			applied = `{"release":"rel_x","source":"adoption","importBase":"` + f.applied + `"}`
		}
		fmt.Fprintf(w, `{"id":"mch_1","name":"cp1","role":"controlplane","cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","talosEndpoint":"10.0.0.9","applied":%s}`, applied)
	case path == "/drafts/drf_BWSYNTH":
		w.Header().Set("ETag", `"3-BWSYNTH"`)
		fmt.Fprintf(w, `{"id":"drf_BWSYNTH","cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","title":"BWSYNTH","state":"open","revision":3,"entries":[{"kind":"import-base","machine":"mch_1","revision":%q}]}`, f.entry)
	case strings.HasPrefix(path, "/import-base-revisions/") && f.parent == "!":
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"type":"urn:bronzeward:problem:forbidden","title":"Forbidden","status":403}`)
	case strings.HasPrefix(path, "/import-base-revisions/"):
		parent := ""
		switch f.parent {
		case "":
			parent = `,"parent":null`
		case "-":
		default:
			parent = `,"parent":"` + f.parent + `"`
		}
		fmt.Fprintf(w, `{"id":%q,"machine":"mch_1","author":"idn_w","createdAt":"2026-12-10T09:30:00Z","documentBytes":10,"references":0,"embedded":0,"hidden":null%s}`,
			strings.TrimPrefix(path, "/import-base-revisions/"), parent)
	case r.Method == http.MethodPut && path == "/drafts/drf_BWSYNTH/import-bases/mch_1":
		w.Header().Set("ETag", `"4-BWSYNTH"`)
		body, status := f.put, http.StatusOK
		if code, rest, found := strings.Cut(body, " "); found && len(code) == 3 && code[0] >= '4' {
			status, body = int(code[0]-'0')*100+int(code[1]-'0')*10+int(code[2]-'0'), rest
			w.Header().Set("Content-Type", "application/problem+json")
		}
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	default:
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"type":"urn:bronzeward:problem:not-found","title":"Not Found","status":404}`)
	}
}

func (f *thinFake) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.writes...)
}

func (f *thinFake) read() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.reads...)
}

const thinned = `{"draft":"drf_BWSYNTH","entry":{"kind":"import-base","machine":"mch_1","revision":"ibr_BWSYNTH-thin"}}`

func startThin(t *testing.T, revision int, put string) *thinFake {
	t.Helper()
	f := &thinFake{revision: revision, put: put, entry: "ibr_BWSYNTH-thin", applied: "ibr_BWSYNTH-root"}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	automationContext(t, srv.URL)
	return f
}

// import-base thin sends the paths as given, in the order given, with the draft's ETag, and says what went in words with the path
// beside it once, and never an identifier.
func TestImportBaseThin(t *testing.T) {
	f := startThin(t, 44, thinned)
	code, out, errOut := ruleRun(t, "", "import-base", "thin", "cp1", "--draft", "drf_BWSYNTH", "--if-match", `"3-BWSYNTH"`,
		"--remove", "doc[0]/machine/network", "--remove", "doc[1]", "--remove", "doc[0]/machine/env/A~1B")
	if code != 0 {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	holds(t, "the output", out,
		"Thinned the imported configuration of cp1 in draft drf_BWSYNTH (draft revision 4). Removed:",
		"machine > network in document 1 (doc[0]/machine/network)",
		"document 2 (doc[1])",
		"machine > env > A/B in document 1 (doc[0]/machine/env/A~1B)",
		"a server at API revision 52 or later keeps it in later releases of the machine, applied or not, until another imported configuration replaces it",
		"is refused and the thinning is written again")
	if strings.Contains(out+errOut, "ibr_") {
		t.Errorf("an identifier is shown:\n%s\n%s", out, errOut)
	}
	want := `PUT /drafts/drf_BWSYNTH/import-bases/mch_1 if-match="3-BWSYNTH" body={"remove":["doc[0]/machine/network","doc[1]","doc[0]/machine/env/A~1B"]}`
	if got := f.sent(); len(got) != 1 || got[0] != want {
		t.Errorf("sent %q, want %q", got, want)
	}
}

// --keep-all sends an empty list, never null, and says what is left to do.
func TestImportBaseThinKeepAll(t *testing.T) {
	f := startThin(t, 52, thinned)
	code, out, errOut := ruleRun(t, "", "import-base", "thin", "cp1", "--draft", "drf_BWSYNTH", "--if-match", `"3-BWSYNTH"`, "--keep-all")
	if code != 0 {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	holds(t, "the output", out, "Draft drf_BWSYNTH holds the whole applied imported configuration of cp1 again (draft revision 4).",
		"In the same draft, take back what every split since the applied configuration changed in the machine's fragments, then publish.", "Once a split is applied, this brings nothing back")
	want := `PUT /drafts/drf_BWSYNTH/import-bases/mch_1 if-match="3-BWSYNTH" body={"remove":[]}`
	if got := f.sent(); len(got) != 1 || got[0] != want {
		t.Errorf("sent %q, want %q", got, want)
	}
}

// An undo with nothing to undo is refused in the server's words, which say what to do.
func TestImportBaseThinKeepAllRefused(t *testing.T) {
	startThin(t, 52, `409 {"type":"urn:bronzeward:problem:conflict","title":"Conflict","status":409,"instance":"req_BWSYNTH","rule":"no-split","machine":"mch_1",`+
		`"detail":"No published split of this machine waits for an apply, so there is nothing to undo. If the split is applied, leave its fragments as they are and discard this draft."}`)
	code, out, errOut := ruleRun(t, "", "import-base", "thin", "cp1", "--draft", "drf_BWSYNTH", "--if-match", `"3-BWSYNTH"`, "--keep-all")
	if code == 0 || out != "" {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	holds(t, "the refusal", errOut, "there is nothing to undo", "leave its fragments as they are and discard this draft")
}

// The count and the presence of the paths are checked before anything is sent: one to 256.
func TestImportBaseThinUsage(t *testing.T) {
	f := startThin(t, 44, thinned)
	many := []string{"import-base", "thin", "cp1", "--draft", "drf_BWSYNTH", "--if-match", `"3-BWSYNTH"`}
	for i := 0; i < 257; i++ {
		many = append(many, "--remove", fmt.Sprintf("doc[0]/k%d", i))
	}
	for name, args := range map[string][]string{
		"no path":       {"import-base", "thin", "cp1", "--draft", "drf_BWSYNTH"},
		"both":          {"import-base", "thin", "cp1", "--draft", "drf_BWSYNTH", "--remove", "doc[1]", "--keep-all"},
		"no draft":      {"import-base", "thin", "cp1", "--remove", "doc[1]"},
		"an empty path": {"import-base", "thin", "cp1", "--draft", "drf_BWSYNTH", "--remove", ""},
		"257 paths":     many,
		"no machine":    {"import-base", "thin", "--draft", "drf_BWSYNTH", "--remove", "doc[1]"},
		"a second name": {"import-base", "thin", "cp1", "cp2", "--draft", "drf_BWSYNTH", "--remove", "doc[1]"},
	} {
		if code, out, errOut := ruleRun(t, "", args...); code != 2 || out != "" {
			t.Errorf("%s: %d\n%s\n%s", name, code, out, errOut)
		}
	}
	if got := f.sent(); len(got) != 0 {
		t.Errorf("sent %q", got)
	}
	// Exactly 256 is sent.
	if code, out, errOut := ruleRun(t, "", many[:len(many)-2]...); code != 0 {
		t.Errorf("256 paths: %d\n%s\n%s", code, out, errOut)
	}
}

// A refused path is said in words with the path beside it, and the next step is named.
func TestImportBaseThinRefusedPath(t *testing.T) {
	startThin(t, 44, `422 {"type":"urn:bronzeward:problem:validation-failed","title":"Validation failed","status":422,"instance":"req_BWSYNTH",`+
		`"detail":"a path cannot be removed from this import base","rule":"import-base","path":"doc[0]/machine/token"}`)
	code, out, errOut := ruleRun(t, "", "import-base", "thin", "cp1", "--draft", "drf_BWSYNTH", "--if-match", `"3-BWSYNTH"`, "--remove", "doc[0]/machine/token")
	if code == 0 {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	holds(t, "the refusal", errOut, "Refused: rule import-base, path doc[0]/machine/token.", "Next: ", "The place machine > token in document 1 cannot go", "names nothing in the applied imported configuration now", "holds a secret reference")
	if n := strings.Count(errOut, "doc[0]/machine/token"); n != 1 {
		t.Errorf("the path is shown %d times, want once:\n%s", n, errOut)
	}
}

// A stale-input refusal of a publication names the thinned configuration, in words, and the way on.
func TestStaleInputThinned(t *testing.T) {
	doc := map[string]any{"conflicts": []any{map[string]any{"machine": "mch_1", "parent": "ibr_old", "root": "ibr_new"}}}
	got := client.SharedNext(nil, "stale-input", doc)
	for _, want := range []string{"no longer the one applied", "import-base thin", "publish again"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "ibr_") || strings.Contains(got, "mch_1") {
		t.Errorf("an identifier is shown: %q", got)
	}
	// A moved source in the same answer is not hidden by the thinning's step: both are told.
	both := client.SharedNext(nil, "stale-input", map[string]any{"conflicts": []any{
		map[string]any{"head": "frg_x", "expected": 1, "actual": 2},
		map[string]any{"machine": "mch_1", "parent": "ibr_old", "root": "ibr_new"},
	}})
	for _, want := range []string{"another publication changed a source", "no longer the one applied", "import-base thin"} {
		if !strings.Contains(both, want) {
			t.Errorf("both conflicts: %q lacks %q", both, want)
		}
	}
	// The thinning is written again in the draft that is published, after the other conflict's plan, never before it.
	if i, j := strings.Index(both, "another publication changed a source"), strings.Index(both, "in the draft you publish, write the thinning again"); i < 0 || j < i {
		t.Errorf("the thinning step is not told for the published draft, after the other plan: %q", both)
	}
	// Control: a stale input that names no thinned configuration says nothing of one.
	if got := client.SharedNext(nil, "stale-input", map[string]any{"conflicts": []any{map[string]any{"head": "frg_x", "expected": 1, "actual": 2}}}); strings.Contains(got, "thinned") {
		t.Errorf("another conflict says %q", got)
	}
}

// draft show says, beside a thinned entry, that the configuration it was thinned from is no longer the one applied, and only then.
func TestDraftShowThinnedEntry(t *testing.T) {
	const notice = "the configuration it was thinned from is no longer the one applied; write the thinning again before publishing"
	for _, c := range []struct {
		name, parent, applied string
		says, unread, down    bool
	}{
		{"parent is the applied one", "ibr_BWSYNTH-root", "ibr_BWSYNTH-root", false, false, false},
		{"parent is not the applied one", "ibr_BWSYNTH-old", "ibr_BWSYNTH-root", true, false, false},
		{"nothing applied now", "ibr_BWSYNTH-old", "", true, false, false},
		{"not a thinned revision", "", "ibr_BWSYNTH-root", false, false, false},
		{"the parent is not shown to this caller", "-", "ibr_BWSYNTH-root", false, false, false},
		// An ordinary draft read by a caller who may not read the revision carries no note on its row.
		{"the revision is not served to this caller", "!", "ibr_BWSYNTH-root", false, false, false},
		// An entry known to be thinned whose machine cannot be read says that it could not be compared.
		{"a thinned entry whose machine is not read", "ibr_BWSYNTH-old", "ibr_BWSYNTH-root", false, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := startThin(t, 44, thinned)
			f.parent, f.applied, f.machineDown = c.parent, c.applied, c.down
			code, out, errOut := ruleRun(t, "", "draft", "show", "drf_BWSYNTH")
			if code != 0 {
				t.Fatalf("%d\n%s\n%s", code, out, errOut)
			}
			if got := strings.Contains(out, notice); got != c.says {
				t.Errorf("notice shown %t, want %t:\n%s", got, c.says, out)
			}
			if got := strings.Contains(out, "was not read"); got != c.unread {
				t.Errorf("not-read note shown %t, want %t:\n%s", got, c.unread, out)
			}
		})
	}
}
