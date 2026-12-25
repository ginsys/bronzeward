package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// publishFake is draftFake with a publication: its operation ends in state, with the release
// rel_BWSYNTH of two machines, mch_a with an Applied release and mch_b with none, whose reviews are
// rendered and withheld. first is the type of the operation's first event; bare answers the
// publication with an operation that has no ID, and pagesRefused refuses the JSON event pages.
// replaced makes a later release mch_a's Desired one and leaves mch_b with none.
type publishFake struct {
	*draftFake
	mu           sync.Mutex
	state        string
	failCode     string // the code a failed operation carries; empty means validation-failed
	streams      int
	first        string
	bare         bool
	pagesRefused bool
	replaced     bool
	// titled gives the release the draft and publication time its title is built from.
	titled bool
	// releaseGets counts the GETs of the release.
	releaseGets int
	// machineEpoch, when not empty, is the epoch the machine answers carry: the epoch moved after
	// the release was read.
	machineEpoch string
	// goneEpoch, when not empty, makes mch_b answer 404 under that epoch, as the release's last machine.
	goneEpoch string
	goneMoved bool
	// draftEpoch, when not empty, is the epoch the draft answers carry (the release's title reads it), and
	// GET /server then answers the first epoch again: the refresh sets the epoch back.
	draftEpoch string
	// goneBack makes GET /server answer the first epoch again after that 404: the refresh sets the epoch back.
	goneBack bool
	// stall, when set, makes the event stream stall (see stallStream) under the epoch stallEpoch.
	stall      chan struct{}
	stallEpoch string
}

const (
	publishOp = `{"id":"op_BWSYNTH-pub","kind":"publish","state":%q,"subject":{"draft":"drf_BWSYNTH","draftRevision":1},` +
		`"result":%s,"error":%s,"createdAt":"2026-11-01T06:00:00Z","epoch":"ep_BWSYNTH-1","lastEvent":2}`
	rendered = "machine:\n  registries:\n    config:\n      registry.example.invalid:\n        auth:\n" +
		"          password: <redacted:registry/example-pass@1>\n  nodeLabels:\n    team: \"\"\n    tabbed: \"a\tb\"\n"
)

func (f *publishFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1")
	f.mu.Lock()
	state, first, bare, pagesRefused, machineEpoch, goneEpoch, goneMoved := f.state, f.first, f.bare, f.pagesRefused, f.machineEpoch, f.goneEpoch, f.goneMoved
	goneBack, titled, draftEpoch, failCode := f.goneBack, f.titled, f.draftEpoch, f.failCode
	if failCode == "" {
		failCode = "validation-failed"
	}
	desiredA, desiredB := `"rel_BWSYNTH"`, `"rel_BWSYNTH"`
	if f.replaced {
		desiredA, desiredB = `"rel_BWSYNTH-new"`, `null`
	}
	f.mu.Unlock()
	if first == "" {
		first = "queued"
	}
	result, problem := `null`, `null`
	if state == "succeeded" {
		result = `{"release":"rel_BWSYNTH"}`
	} else {
		problem = "{\"type\":\"urn:bronzeward:problem:" + failCode + "\",\"title\":\"BWSYNTH\u009b2J\",\"status\":422}" // a raw C1 CSI
	}
	w.Header().Set("Bronzeward-Epoch", "ep_BWSYNTH-1")
	if machineEpoch != "" && strings.HasPrefix(path, "/machines/") {
		w.Header().Set("Bronzeward-Epoch", machineEpoch)
	}
	w.Header().Set("Content-Type", "application/json")
	switch {
	case draftEpoch != "" && r.Method == http.MethodGet && path == "/drafts/drf_BWSYNTH":
		w.Header().Set("Bronzeward-Epoch", draftEpoch)
		fmt.Fprint(w, `{"id":"drf_BWSYNTH","title":"BWSYNTH","state":"open","revision":1,"entries":[]}`)
	case draftEpoch != "" && path == "/server":
		fmt.Fprint(w, `{"version":"BWSYNTH","apiRevision":44,"startMode":"normal"}`)
	case r.Method == http.MethodPost && path == "/drafts/drf_BWSYNTH/publications":
		if r.Header.Get("If-Match") != f.etag() {
			f.refuse(w)
			return
		}
		f.draftFake.mu.Lock()
		f.writes = append(f.writes, "POST "+path+" if-match="+r.Header.Get("If-Match"))
		f.draftFake.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
		if bare {
			fmt.Fprint(w, `{}`)
			return
		}
		fmt.Fprintf(w, publishOp, "queued", `null`, `null`)
	case path == "/operations/op_BWSYNTH-pub/events" && r.Header.Get("Accept") == "text/event-stream":
		f.mu.Lock()
		f.streams++
		stall, stallEpoch := f.stall, f.stallEpoch
		f.mu.Unlock()
		if stall != nil {
			stallStream(w, r, stall, stallEpoch)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "id: ep_BWSYNTH-1:1\nevent: "+first+"\ndata: {}\n\n: keep-alive\n\nid: ep_BWSYNTH-1:2\nevent: "+state+"\ndata: {}\n\n")
	case path == "/operations/op_BWSYNTH-pub/events" && pagesRefused:
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"type":"urn:bronzeward:problem:forbidden","title":"BWSYNTH","status":403}`)
	case path == "/operations/op_BWSYNTH-pub/events":
		fmt.Fprintf(w, `{"items":[{"id":"ep_BWSYNTH-1:1","at":"2026-11-01T06:00:00Z","type":"queued","data":{}},`+
			`{"id":"ep_BWSYNTH-1:2","at":"2026-11-01T06:00:01Z","type":%q,"data":{}}]}`, state)
	case path == "/operations/op_BWSYNTH-pub":
		fmt.Fprintf(w, publishOp, state, result, problem)
	case path == "/releases/rel_BWSYNTH":
		f.mu.Lock()
		f.releaseGets++
		f.mu.Unlock()
		from := ""
		if titled {
			from = `"draft":"drf_BWSYNTH","publishedAt":"2026-11-19T10:00:00Z",`
		}
		fmt.Fprint(w, `{"id":"rel_BWSYNTH",`+from+`"cluster":"cl_bwsynthaaaaaaaaaaaaaaaaaaa","machines":[{"machine":"mch_a"},{"machine":"mch_b"}]}`)
	case path == "/machines/mch_a":
		fmt.Fprintf(w, `{"id":"mch_a","desired":%s,"applied":{"release":"rel_BWSYNTH-old","source":"operation"}}`, desiredA)
	case path == "/server" && goneMoved:
		if goneBack {
			w.Header().Set("Bronzeward-Epoch", "ep_BWSYNTH-1")
		} else {
			w.Header().Set("Bronzeward-Epoch", goneEpoch)
		}
		fmt.Fprint(w, `{"version":"BWSYNTH","apiRevision":44,"startMode":"normal"}`)
	case path == "/machines/mch_b" && goneEpoch != "":
		f.mu.Lock()
		f.goneMoved = true // the epoch moved: GET /server shows it from here on
		f.mu.Unlock()
		w.Header().Set("Bronzeward-Epoch", goneEpoch)
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"type":"urn:bronzeward:problem:not-found","title":"BWSYNTH","status":404}`)
	case path == "/machines/mch_b":
		fmt.Fprintf(w, `{"id":"mch_b","desired":%s,"applied":null}`, desiredB)
	case path == "/releases/rel_BWSYNTH/machines/mch_a/review":
		fmt.Fprintf(w, `{"release":"rel_BWSYNTH","machine":"mch_a","mode":"metal","configuration":%q,"provenance":[`+
			`{"reference":"registry/example-pass","version":1,"source":{"revision":"frv_BWSYNTH-a","path":"doc[0]/machine/registries/config/registry.example.invalid/auth/password","digest":"d","occurrence":0},"output":"doc[0]/machine/registries/config/registry.example.invalid/auth/password"},`+
			`{"reference":"tls/key","version":2,"member":1,"source":{"revision":"frv_BWSYNTH-b","path":"doc[0]/machine/x\u001b[2J","digest":"d","occurrence":0},"overriddenBy":{"revision":"frv_BWSYNTH-c","digest":"d"}}]}`, rendered)
	case path == "/releases/rel_BWSYNTH/machines/mch_b/review":
		fmt.Fprint(w, `{"release":"rel_BWSYNTH","machine":"mch_b","mode":"metal","configuration":null,"notice":"BWSYNTH no redacted form\u001b[2J","provenance":[]}`)
	default:
		f.draftFake.ServeHTTP(w, r)
	}
}

// TestPublication checks publish (T18 of #256): the kept ETag sent, the wait through the progress
// reader with the events on standard error, the release and each machine's next step named, the
// ETag forgotten once published, --no-wait, a failed publication, and -o json printing the answer
// unchanged; then release review and provenance.
func TestPublication(t *testing.T) {
	f := &publishFake{draftFake: &draftFake{rev: 1, state: "open"}, state: "succeeded"}
	srv := httptest.NewServer(f)
	defer srv.Close()
	automationContext(t, srv.URL)
	var stderr string // the last step's standard error
	step := func(name string, args []string, code int, out, errText string, absent ...string) string {
		t.Helper()
		var o, e bytes.Buffer
		got := run(args, &o, &e)
		stderr = e.String()
		if got != code || !strings.Contains(o.String(), out) || !strings.Contains(e.String(), errText) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want %d, %q, %q", name, got, o.String(), e.String(), code, out, errText)
		}
		for _, a := range absent {
			if strings.Contains(o.String(), a) {
				t.Errorf("%s: stdout %q holds %q", name, o.String(), a)
			}
		}
		return o.String()
	}
	pub := []string{"publish", "drf_BWSYNTH"}
	step("publish before a read", pub, 1, "", "Read the draft first")
	step("draft show", []string{"draft", "show", "drf_BWSYNTH"}, 0, "drf_BWSYNTH", "")
	step("publish", pub, 0, "Publishing draft drf_BWSYNTH revision 1 (operation op_BWSYNTH-pub).\n"+
		"Publication succeeded: release rel_BWSYNTH is now Desired for 2 machines. Nothing has been sent to any machine.\n"+
		"  mch_a has Applied release rel_BWSYNTH-old: plan an apply-config:\n"+
		"    bronzewardctl --context 'lab' plan create --release 'rel_BWSYNTH' --machine 'mch_a' --operation 'apply-config'\n"+
		"  mch_b has no Applied release: adopt it with an adopt plan:\n"+
		"    bronzewardctl --context 'lab' plan create --release 'rel_BWSYNTH' --machine 'mch_b' --operation 'adopt'\n", "  queued\n  succeeded\n")
	if w := f.took(); len(w) != 1 || w[0] != `POST /drafts/drf_BWSYNTH/publications if-match="1-BWSYNTH"` {
		t.Errorf("sent %q; want one publication with the kept ETag", w)
	}
	step("the published draft's ETag is forgotten", pub, 1, "", "Read the draft first")

	step("an ETag kept after the last one was forgotten", []string{"draft", "show", "drf_BWSYNTH"}, 0, "drf_BWSYNTH", "")
	f.streams = 0
	step("--no-wait", append(pub, "--no-wait"), 0, "Nothing has been sent to any machine. Follow it with: bronzewardctl --context 'lab' operation show op_BWSYNTH-pub", "",
		"Publication succeeded")
	if f.streams != 0 {
		t.Errorf("--no-wait opened %d streams", f.streams)
	}
	f.mu.Lock()
	f.state = "failed"
	f.mu.Unlock()
	step("a failed publication exits 4", pub, 4, "Publishing draft", `publication operation op_BWSYNTH-pub failed: {"type":"urn:bronzeward:problem:validation-failed",`+
		`"title":"BWSYNTH\x9b2J","status":422}; nothing was sent to any machine`, "Publication succeeded")
	if strings.Contains(stderr, "\u009b") {
		t.Errorf("a failed publication: stderr %q holds the raw C1 control", stderr)
	}
	// §8.2: a publication ended by recovery-mode entry names the table row's next step.
	f.mu.Lock()
	f.failCode = "recovery-mode-entered"
	f.mu.Unlock()
	step("a publication ended by recovery-mode entry names its next step", pub, 4, "", "nothing was sent to any machine. Wait for the recovery to finish, then publish again.", "Publication succeeded")
	f.mu.Lock()
	f.failCode = ""
	f.mu.Unlock()
	if out := step("-o json prints the answer unchanged", append(pub, "-o", "json"), 4, "", "failed"); out != fmt.Sprintf(publishOp, "queued", `null`, `null`)+"\n" {
		t.Errorf("-o json printed %q", out)
	}
	f.mu.Lock()
	f.pagesRefused, f.first = true, "queued\x1b[2J"
	f.mu.Unlock()
	step("a failed publication whose last events cannot be read still exits 4", pub, 4, "", "publication operation op_BWSYNTH-pub failed")
	if !strings.Contains(stderr, "  queued\\x1b[2J\n") || strings.Contains(stderr, "\x1b") || !strings.Contains(stderr, "the operation's last events were not shown") {
		t.Errorf("stderr %q; want the event type escaped and the unread events named", stderr)
	}
	f.mu.Lock()
	f.pagesRefused, f.first, f.bare = false, "", true
	f.mu.Unlock()
	step("--no-wait on an operation with no ID", append(pub, "--no-wait"), 1, "Publishing draft drf_BWSYNTH revision ?.",
		"the publication was accepted without naming its operation", "(operation", "Follow it with")
	f.mu.Lock()
	f.bare, f.state, f.replaced = false, "succeeded", true
	f.mu.Unlock()
	step("draft show again", []string{"draft", "show", "drf_BWSYNTH"}, 0, "drf_BWSYNTH", "")
	step("a release no longer Desired, for another release or for none, gets no plan", pub, 0,
		"Publication succeeded: release rel_BWSYNTH was published for 2 machines, but it is no longer Desired for 2 of them. Nothing has been sent to any machine.\n"+
			"  mch_a has Desired release rel_BWSYNTH-new, not this one: plan nothing for it from this release.\n"+
			"  mch_b has no Desired release: plan nothing for it from this release.\n", "", "is now Desired for", "another release", "plan an", "adopt it")

	step("review: line by line, the token kept and the tab escaped", []string{"release", "review", "rel_BWSYNTH", "mch_a"}, 0,
		"Release rel_BWSYNTH, machine mch_a, validated: metal\n"+strings.ReplaceAll(rendered, "\t", `\x09`), "", "\t")
	step("review withheld: the notice, escaped, and no document", []string{"release", "review", "rel_BWSYNTH", "mch_b"}, 0,
		"Configuration not shown: it could not be redacted.\nServer notice: BWSYNTH no redacted form\\x1b[2J\n", "", "machine:", "configuration", "\x1b")
	if out := step("review -o json", []string{"release", "review", "rel_BWSYNTH", "mch_b", "-o", "json"}, 0, "", ""); !strings.Contains(out, `"configuration":null`) {
		t.Errorf("-o json printed %q", out)
	}
	step("provenance: exactly the records served, a path's control character escaped", []string{"release", "provenance", "rel_BWSYNTH", "mch_a"}, 0,
		"registry/example-pass  1        frv_BWSYNTH-a, doc[0]/machine/registries/config/registry.example.invalid/auth/password  doc[0]/machine/registries/config/registry.example.invalid/auth/password\n"+
			"tls/key#1              2        frv_BWSYNTH-b, doc[0]/machine/x\\x1b[2J                                                  overridden by frv_BWSYNTH-c\n"+
			"Provenance covers secret references only; other fields are not traced.\n", "", "\x1b")
	step("provenance with none", []string{"release", "provenance", "rel_BWSYNTH", "mch_b"}, 0,
		"Provenance covers secret references only; other fields are not traced.", "", "registry")

	// The epoch moves after the release was read: the machines' answers are of another snapshot, so no
	// next step is shown (client-contracts.md section 8.5). The publication itself succeeded.
	f.mu.Lock()
	f.replaced, f.machineEpoch = false, "ep_BWSYNTH-2"
	f.mu.Unlock()
	step("draft show before the moved publish", []string{"draft", "show", "drf_BWSYNTH"}, 0, "drf_BWSYNTH", "")
	step("an epoch change between the release and a machine shows no next step", pub, 0,
		"Publication succeeded: release rel_BWSYNTH was published for 2 machines. Nothing has been sent to any machine.\n"+
			"  The epoch changed from 'ep_BWSYNTH-1' to 'ep_BWSYNTH-2' while the machines were read, so no next step is shown. Read them again with: bronzewardctl --context 'lab' release show 'rel_BWSYNTH'\n"+
			"Review a machine's rendered configuration: bronzewardctl --context 'lab' release review rel_BWSYNTH <machine>\n",
		"", "plan an", "adopt it", "is now Desired", "no Desired")

	// The change shows first in the failed read of the release's last machine: the advice built for
	// the machine before it is of the earlier snapshot too.
	f.mu.Lock()
	f.machineEpoch, f.goneEpoch = "", "ep_BWSYNTH-2"
	f.mu.Unlock()
	step("draft show before the failed publish", []string{"draft", "show", "drf_BWSYNTH"}, 0, "drf_BWSYNTH", "")
	step("an epoch change shown by a failed machine read shows no next step", pub, 0,
		"Publication succeeded: release rel_BWSYNTH was published for 2 machines. Nothing has been sent to any machine.\n"+
			"  The epoch changed from 'ep_BWSYNTH-1' to 'ep_BWSYNTH-2' while the machines were read, so no next step is shown. Read them again with: bronzewardctl --context 'lab' release show 'rel_BWSYNTH'\n",
		"", "plan an", "adopt it", "is now Desired", "cannot be read")

	// The failed read shows the new epoch and the refresh after it answers the first one again: the
	// client's last epoch equals the release's, and only the moves count shows the change.
	f.mu.Lock()
	f.goneMoved, f.goneBack = false, true
	f.mu.Unlock()
	step("draft show before the flapping publish", []string{"draft", "show", "drf_BWSYNTH"}, 0, "drf_BWSYNTH", "")
	step("an epoch set back after a failed machine read shows no next step", pub, 0,
		"Publication succeeded: release rel_BWSYNTH was published for 2 machines. Nothing has been sent to any machine.\n"+
			"  The epoch changed and changed back from 'ep_BWSYNTH-1' while the machines were read, so no next step is shown. Read them again with: bronzewardctl --context 'lab' release show 'rel_BWSYNTH'\n",
		"", "plan an", "adopt it", "is now Desired", "cannot be read")
}

// TestPublicationNamesTheReleaseByItsTitle: the result line of publish and the header of release review
// follow the release's identifier with its title (ginsys/bronzeward#1017); -o json prints the answer unchanged.
func TestPublicationNamesTheReleaseByItsTitle(t *testing.T) {
	f := &publishFake{draftFake: &draftFake{rev: 1, state: "open"}, state: "succeeded", titled: true}
	srv := httptest.NewServer(f)
	defer srv.Close()
	automationContext(t, srv.URL)
	title := "rel_BWSYNTH (BWSYNTH, published " + when(titleAt) + ")"
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"draft", "show", "drf_BWSYNTH"}, "drf_BWSYNTH"},
		{[]string{"publish", "drf_BWSYNTH"}, "Publication succeeded: release " + title + " is now Desired for 2 machines."},
		{[]string{"release", "review", "rel_BWSYNTH", "mch_a"}, "Release " + title + ", machine mch_a, validated: metal"},
	} {
		f.mu.Lock()
		before := f.releaseGets
		f.mu.Unlock()
		var o, e bytes.Buffer
		if code := run(c.args, &o, &e); code != 0 || !strings.Contains(o.String(), c.want) {
			t.Errorf("%v: exit %d, stdout %q, stderr %q; want %q", c.args, code, o.String(), e.String(), c.want)
		}
		f.mu.Lock()
		got := f.releaseGets - before
		f.mu.Unlock()
		if c.args[0] == "publish" && got != 1 {
			t.Errorf("publish read the release %d times; want once, its title is built on that read", got)
		}
	}
	var o, e bytes.Buffer
	if code := run([]string{"release", "review", "rel_BWSYNTH", "mch_a", "-o", "json"}, &o, &e); code != 0 || strings.Contains(o.String(), "BWSYNTH, published") {
		t.Errorf("-o json: exit %d, stdout %q, stderr %q", code, o.String(), e.String())
	}
}

// The reads of the release's title are part of the machines' snapshot: an epoch that moves during
// them, and that the refresh sets back, leaves no next step (client contracts section 8.5).
func TestPublicationEpochMovesDuringTheReleaseTitle(t *testing.T) {
	f := &publishFake{draftFake: &draftFake{rev: 1, state: "open"}, state: "succeeded", titled: true}
	srv := httptest.NewServer(f)
	defer srv.Close()
	automationContext(t, srv.URL)
	var o, e bytes.Buffer
	if code := run([]string{"draft", "show", "drf_BWSYNTH"}, &o, &e); code != 0 {
		t.Fatalf("draft show: exit %d, stderr %q", code, e.String())
	}
	f.mu.Lock()
	f.draftEpoch = "ep_BWSYNTH-2"
	f.mu.Unlock()
	o.Reset()
	e.Reset()
	code := run([]string{"publish", "drf_BWSYNTH"}, &o, &e)
	if code != 0 || !strings.Contains(o.String(), "The epoch changed and changed back from 'ep_BWSYNTH-1' while the machines were read, so no next step is shown.") ||
		strings.Contains(o.String(), "plan an") {
		t.Errorf("exit %d, stdout %q, stderr %q; want the change named and no next step", code, o.String(), e.String())
	}
}
