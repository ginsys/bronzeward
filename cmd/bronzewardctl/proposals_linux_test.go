package main

import (
	"bytes"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// onProposalPty runs args on a pseudo-terminal of 60 rows by 120 columns. At the pager's key line it types q, and once the
// pager has left its screen it types answer, as a person would; nothing is typed when the command never reaches either.
// It returns the exit, what the terminal showed and what standard error got.
func onProposalPty(t *testing.T, args []string, answer string) (code int, screen, errOut string) {
	t.Helper()
	ctl, term := onPty(t, 60, 120)
	var mu sync.Mutex
	var seen []byte
	fin := make(chan struct{})
	go func() {
		defer close(fin)
		b := make([]byte, 4096)
		quit, answered := false, false
		for {
			n, err := ctl.Read(b)
			mu.Lock()
			seen = append(seen, b[:n]...)
			s := string(seen)
			mu.Unlock()
			if err != nil {
				return
			}
			switch {
			case !quit && strings.Contains(s, "space or f forward"):
				quit = true
				ctl.WriteString("q")
			case quit && !answered && strings.Contains(s, altScreenOff) && answer != "":
				answered = true
				ctl.WriteString(answer)
			}
		}
	}()
	var e bytes.Buffer
	code = run(args, term, &e)
	term.Close()
	select {
	case <-fin:
	case <-time.After(10 * time.Second):
		t.Fatal("the terminal stayed open after the command ended")
	}
	mu.Lock()
	defer mu.Unlock()
	return code, string(seen), e.String()
}

var (
	acceptArgs   = []string{"proposal", "accept", "shared-settings", "worker-settings=workers", "--cluster", "lab-a"}
	acceptedBody = `{"accept":[{"machines":["mch_1","mch_2","mch_3","mch_4"],"name":"shared-settings","proposal":"shared-settings"},` +
		`{"machines":["mch_3","mch_4"],"name":"workers","proposal":"worker-settings"}],"fingerprint":"` + proposalFingerprint + `"}`
)

// show prints the notice and the proposal's text, its covered machines and the places of a machine that would get
// different settings, and ends at the pager's quit key; it sends nothing. An unknown name lists the names offered.
func TestProposalShowOnTerminal(t *testing.T) {
	f := startProposals(t)
	code, screen, errOut := onProposalPty(t, []string{"proposal", "show", "shared-settings", "--cluster", "lab-a"}, "")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	holds(t, "the terminal", screen, "protected review", "# Proposal shared-settings: for all machines, 2 settings", "vm.max_map_count", "BWSYNTH-value",
		"Read the settings first.", "Projected means Bronzeward compared the texts",
		"#   cp-1: Projected: the same configuration as the release applied to it.", "#   worker-2: Projected",
		"#   worker-3: This machine would get different settings: the machine configuration document, machine > sysctls > BWSYNTH")
	if f.proposalsRead() != 1 || len(f.sent()) != 0 {
		t.Errorf("read %d times, sent %v", f.proposalsRead(), f.sent())
	}
	code, screen, errOut = onProposalPty(t, []string{"proposal", "show", "nosuch", "--cluster", "lab-a"}, "")
	if code != 2 || !strings.Contains(errOut, "no proposal is named nosuch in lab-a; it offers shared-settings, worker-settings; nothing was sent") || strings.Contains(screen, "BWSYNTH-value") {
		t.Errorf("an unknown name: exit %d, stderr %q, screen %q", code, errOut, screen)
	}
}

// With the machine list refused, show counts the machines a proposal covers, names none and shows no identifier.
func TestProposalShowWithoutMachineNames(t *testing.T) {
	f := startProposals(t)
	f.noMachines = true
	code, screen, errOut := onProposalPty(t, []string{"proposal", "show", "shared-settings", "--cluster", "lab-a"}, "")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	holds(t, "the terminal", screen, "#   4 machines, each projected: the same configuration as the release applied to it.",
		"#   a machine: This machine would get different settings")
	holds(t, "the notice", errOut, "Machine names could not be read")
	if strings.Contains(screen+errOut, "mch_") {
		t.Errorf("a machine identifier is shown:\n%s\n%s", screen, errOut)
	}
	// Accepting needs the names: accept says so, shows nothing and sends nothing.
	code, screen, errOut = onProposalPty(t, acceptArgs, "y\r")
	if code == 0 || screen != "" || len(f.sent()) != 0 || !strings.Contains(errOut, "the names of the machines could not be read, and proposal accept needs them; nothing was sent") {
		t.Errorf("accept: exit %d, sent %q, screen %q, stderr %q", code, f.sent(), screen, errOut)
	}
}

// A draft creation whose answer is lost leaves the outcome unknown: exit 3, the block names the read, says what running
// accept again does, and has no line that tells to repeat the request with flags proposal accept does not take.
func TestProposalDraftCreationOutcomeUnknownOnTerminal(t *testing.T) {
	f := startProposals(t)
	f.drafts, f.lostCreate = usedDraft, true
	code, _, errOut := onProposalPty(t, acceptArgs, "y\r")
	if code != 3 || len(f.sent()) != 1 {
		t.Fatalf("exit %d, sent %q, stderr %q", code, f.sent(), errOut)
	}
	holds(t, "the block", errOut, "outcome unknown", "draft list --cluster 'cl_labaaaaaaaaaaaaaaaaaaaaaaa'", "run bronzewardctl proposal accept again with the same choices",
		"picks up the empty draft", "or offers the cluster's empty draft where there is one by then", "\n  bronzewardctl --context lab proposal accept")
	// The line to run again holds the identifier: the name may be another cluster's by then.
	if line := errOut[strings.LastIndex(errOut, "bronzewardctl --context lab proposal accept"):]; !strings.Contains(line, "cl_labaaaaaaaaaaaaaaaaaaaaaaa") || strings.Contains(line, "lab-a ") || strings.Contains(line, "'lab-a'") {
		t.Errorf("the line to run again: %q", line)
	}
	if strings.Contains(errOut, "To repeat exactly") {
		t.Errorf("the generic repeat line is still there:\n%s", errOut)
	}
}

// A group that offers no proposal, where list says a machine would get different settings and points to show, can be shown:
// show gives the places, and still sends nothing.
func TestProposalShowOfAGroupWithNoProposal(t *testing.T) {
	f := startProposals(t)
	f.body = `{"cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","fingerprint":"` + proposalFingerprint + `","proposals":[],"leftOut":[],"notOffered":[` +
		`{"name":"workers-group","layer":"role","role":"worker","why":"none-covered","leftOut":[` +
		`{"machine":"mch_3","verdict":"not-same","differences":[{"kind":"","name":"","path":"/machine/sysctls/BWSYNTH-path"}]}]}]}`
	code, screen, errOut := onProposalPty(t, []string{"proposal", "show", "workers-group", "--cluster", "lab-a"}, "")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	holds(t, "the terminal", screen, "# No proposal for workers-group", "Fewer than two machines could be compared as the same",
		"#   worker-1: This machine would get different settings: the machine configuration document, machine > sysctls > BWSYNTH")
	if len(f.sent()) != 0 {
		t.Errorf("sent %v", f.sent())
	}
}

// accept shows each proposal named, says what accepting does and asks one question: only y or yes sends, one request, with
// the draft's ETag, the fingerprint read and the machines each proposal covers. Enter, n, anything else and the end of input
// send nothing, and no draft is made.
func TestProposalAcceptAnswers(t *testing.T) {
	for _, c := range []struct {
		answer string
		sends  bool
	}{{"\r", false}, {"n\r", false}, {"\x04", false}, {"yes please\r", false}, {"maybe\r", false}, {"y\r", true}, {"YES\r", true}} {
		f := startProposals(t)
		code, screen, errOut := onProposalPty(t, acceptArgs, c.answer)
		holds(t, "the terminal", screen, "# Proposal shared-settings: for all machines, 2 settings", "# Proposal worker-settings: for workers, 2 settings")
		holds(t, "the question", errOut,
			`This puts the 2 fragments, shared-settings and workers, into the empty draft "Empty one" of lab-a, takes the same settings out of the imported configuration of `+
				`cp-1, cp-2, worker-1 and worker-2, and adds the fragments to each machine's assignment. Nothing is published and nothing reaches a machine until you publish the draft `+
				`and a plan is approved. The settings become readable to everyone who can read fragments. Bronzeward projected that each of the 4 machines gets the same configuration; `+
				`that compares texts only.`, "Accept them? [y/N]: ")
		sent := f.sent()
		if c.sends {
			want := `POST /drafts/drf_empty/proposal-acceptances if-match="3-BWSYNTH" key=true epoch=ep_BWSYNTH-1 body=` + acceptedBody
			if code != 0 || len(sent) != 1 || sent[0] != want || !strings.Contains(screen, `Accepted into draft "Empty one" (drf_empty). Publish it with: bronzewardctl --context 'lab' publish 'drf_empty'`) {
				t.Errorf("%q: exit %d, sent %q, screen %q, stderr %q", c.answer, code, sent, screen, errOut)
			}
		} else if code != 2 || len(sent) != 0 {
			t.Errorf("%q: exit %d, sent %q, stderr %q; want 2 and nothing", c.answer, code, sent, errOut)
		}
		if f.proposalsRead() != 1 {
			t.Errorf("%q: read the proposals %d times", c.answer, f.proposalsRead())
		}
	}
}

// A new draft and the acceptance into it are two writes of one y: where another person signed into the context between
// them, the acceptance is not sent and the draft that was made is named (ginsys/bronzeward#1312). A renewed pair of the
// same person sends both.
func TestProposalAcceptKeepsItsSignIn(t *testing.T) {
	// A change before the first write, the one that makes the draft: nothing is sent at all.
	before := swapServer(t, &proposalFake{revision: 44, body: proposalsAnswer, drafts: usedDraft, post: acceptedAnswer}, "GET /drafts", "h-second")
	code, screen, errOut := onProposalPty(t, acceptArgs, "y\r")
	if sent := before.took(t); code == 0 || sent != "" || !strings.Contains(errOut, changedSignIn) || strings.Contains(errOut, "was created") {
		t.Errorf("before the y: exit %d, sent %q, screen %q, stderr %q", code, sent, screen, errOut)
	}
	// "" renews into a pair whose access token cannot be read: who is signed in is then unknown.
	for _, next := range []string{"h-second", "h-first", ""} {
		f := &proposalFake{revision: 44, body: proposalsAnswer, drafts: usedDraft, post: acceptedAnswer}
		s := swapServer(t, f, "POST /drafts", next)
		code, screen, errOut := onProposalPty(t, acceptArgs, "y\r")
		sent := s.took(t)
		if next == "" {
			if code == 0 || sent != "/drafts h-first" || !strings.Contains(errOut, "the access token cannot be read") ||
				!strings.Contains(errOut, "; the new draft drf_new was created") {
				t.Errorf("unreadable: exit %d, sent %q, screen %q, stderr %q", code, sent, screen, errOut)
			}
			continue
		}
		if next == "h-first" {
			if code != 0 || sent != "/drafts h-first\n/drafts/drf_new/proposal-acceptances h-first" {
				t.Errorf("the same person: exit %d, sent %q, screen %q, stderr %q", code, sent, screen, errOut)
			}
			continue
		}
		if code == 0 || sent != "/drafts h-first" || !strings.Contains(errOut, changedSignIn) ||
			!strings.Contains(errOut, "; the new draft drf_new was created and this command added nothing to it; read it with: bronzewardctl --context 'lab' draft show 'drf_new'") {
			t.Errorf("another person: exit %d, sent %q, screen %q, stderr %q", code, sent, screen, errOut)
		}
	}
}

// With no empty open draft the acceptance makes one, in the same step and after the y: an answer of n makes none. The
// draft that is used is the one a person gave, or the cluster's only empty one; of several, the person chooses.
func TestProposalAcceptDraftChoice(t *testing.T) {
	f := startProposals(t)
	f.drafts = usedDraft
	code, _, errOut := onProposalPty(t, acceptArgs, "n\r")
	if code != 2 || len(f.sent()) != 0 || !strings.Contains(errOut, "into a new draft of lab-a, takes") {
		t.Errorf("n: exit %d, sent %q, stderr %q; want 2, nothing sent and a new draft named", code, f.sent(), errOut)
	}
	code, screen, errOut := onProposalPty(t, acceptArgs, "y\r")
	sent := f.sent()
	// The new draft is bound to the epoch the proposals were read in, as the acceptance is.
	if code != 0 || len(sent) != 2 || !strings.HasPrefix(sent[0], `POST /drafts if-match= `) || !strings.Contains(sent[0], ` epoch=ep_BWSYNTH-1 body=`) || !strings.HasSuffix(sent[0], `body={"cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","title":"Share settings of lab-a"}`) ||
		!strings.HasPrefix(sent[1], `POST /drafts/drf_new/proposal-acceptances if-match="1-BWSYNTH" `) || !strings.HasSuffix(sent[1], "body="+acceptedBody) ||
		!strings.Contains(screen, `Accepted into draft "Share settings of lab-a" (drf_new).`) {
		t.Errorf("y: exit %d, sent %q, screen %q, stderr %q", code, sent, screen, errOut)
	}
	// Two empty drafts: the person chooses, before anything is shown or sent.
	f2 := startProposals(t)
	f2.drafts = emptyDraft + "," + strings.Replace(emptyDraft, "drf_empty", "drf_other", 1)
	code, screen, errOut = onProposalPty(t, acceptArgs, "y\r")
	if code != 2 || len(f2.sent()) != 0 || screen != "" || !strings.Contains(errOut, "lab-a has 2 open drafts with no entry: drf_empty, drf_other; give the one to use with --draft; nothing was sent") {
		t.Errorf("two drafts: exit %d, sent %q, screen %q, stderr %q", code, f2.sent(), screen, errOut)
	}
	// --draft names one, whatever the others hold.
	code, _, errOut = onProposalPty(t, append(acceptArgs[:len(acceptArgs):len(acceptArgs)], "--draft", "drf_empty"), "y\r")
	if sent := f2.sent(); code != 0 || len(sent) != 1 || !strings.HasPrefix(sent[0], `POST /drafts/drf_empty/proposal-acceptances `) {
		t.Errorf("--draft: exit %d, sent %q, stderr %q", code, sent, errOut)
	}
	// A draft that --draft names must be an open one of this cluster with no entry: the person is never asked to confirm
	// what the server refuses, and nothing is shown or sent.
	for _, id := range []string{"drf_used", "drf_other_cluster"} {
		f3 := startProposals(t)
		code, screen, errOut = onProposalPty(t, append(acceptArgs[:len(acceptArgs):len(acceptArgs)], "--draft", id), "y\r")
		if code != 2 || len(f3.sent()) != 0 || screen != "" || !strings.Contains(errOut, id+" is not an open draft of lab-a with no entry; give another open draft with no entry; nothing was sent") {
			t.Errorf("--draft %s: exit %d, sent %q, screen %q, stderr %q", id, code, f3.sent(), screen, errOut)
		}
	}
}

// The new draft is made under the epoch the proposals were read in: where the epoch moved while the person read the pager, the
// draft is not made, so none is left behind for the acceptance to refuse.
func TestProposalNewDraftRefusedAfterAnEpochChange(t *testing.T) {
	f := startProposals(t)
	f.drafts = usedDraft
	f.listEpoch = "ep_BWSYNTH-2" // the list of drafts is read after the proposals, and answers in another epoch
	code, _, errOut := onProposalPty(t, acceptArgs, "y\r")
	if code == 0 || len(f.sent()) != 0 || !strings.Contains(errOut, "the epoch changed") {
		t.Errorf("exit %d, sent %q, stderr %q; want a refusal and nothing sent", code, f.sent(), errOut)
	}
}

// show and accept read and write the cluster's identifier, whichever way it was given.
func TestProposalClusterByNameAndIdentifier(t *testing.T) {
	const cluster = "cl_labaaaaaaaaaaaaaaaaaaaaaaa"
	for _, given := range []string{"lab-a", cluster} {
		f := startProposals(t)
		f.drafts = usedDraft
		code, _, errOut := onProposalPty(t, []string{"proposal", "show", "shared-settings", "--cluster", given}, "")
		if code != 0 || !slices.Contains(f.reads, "/clusters/"+cluster+"/proposals") {
			t.Errorf("show %s: exit %d, read %q, stderr %q", given, code, f.reads, errOut)
		}
		args := slices.Clone(acceptArgs)
		args[len(args)-1] = given
		code, _, errOut = onProposalPty(t, args, "y\r")
		if sent := f.sent(); code != 0 || len(sent) != 2 || !strings.Contains(sent[0], `body={"cluster":"`+cluster+`"`) {
			t.Errorf("accept %s: exit %d, sent %q, stderr %q", given, code, sent, errOut)
		}
	}
}

// The cluster is looked up by name in one epoch and its proposals are read in another: nothing is written.
func TestProposalAcceptByNameRefusedAfterAnEpochChange(t *testing.T) {
	f := startProposals(t)
	f.clustersEpoch = "ep_BWSYNTH-2"
	code, _, errOut := onProposalPty(t, acceptArgs, "y\r")
	if code == 0 || len(f.sent()) != 0 || !strings.Contains(errOut, "the epoch changed") {
		t.Errorf("exit %d, sent %q, stderr %q; want a refusal and nothing sent", code, f.sent(), errOut)
	}
}

// An unknown name is refused before the pager, the draft and anything else; --no-input is refused before any read.
func TestProposalAcceptRefusedBeforeShowing(t *testing.T) {
	f := startProposals(t)
	code, screen, errOut := onProposalPty(t, []string{"proposal", "accept", "shared-settings", "nosuch", "--cluster", "lab-a"}, "y\r")
	if code != 2 || screen != "" || len(f.sent()) != 0 || !strings.Contains(errOut, "no proposal is named nosuch in lab-a; it offers shared-settings, worker-settings; nothing was sent") {
		t.Errorf("exit %d, screen %q, sent %q, stderr %q", code, screen, f.sent(), errOut)
	}
	before := len(f.read())
	code, _, errOut = onProposalPty(t, append([]string{"--no-input"}, acceptArgs...), "y\r")
	if code != 2 || len(f.read()) != before || !strings.Contains(errOut, "--no-input forbids; nothing was sent") {
		t.Errorf("--no-input: exit %d, reads %d, stderr %q", code, len(f.read())-before, errOut)
	}
}

// A refusal is said in the words of the specification, after the server's own lines, and a refusal of a first send writes
// nothing and repeats nothing.
func TestProposalRefusals(t *testing.T) {
	for _, c := range []struct{ name, post, want string }{
		{"stale", problemOf(409, "stale-input", "", ""), "These machines changed since you read the proposals, so nothing was written. Read them again with: bronzewardctl --context 'lab' proposal list --cluster 'cl_labaaaaaaaaaaaaaaaaaaaaaaa'"},
		{"draft not clean", problemOf(409, "conflict", "draft-not-clean", ""), "That draft already holds changes. Use an empty draft, or discard it."},
		{"name taken", problemOf(409, "conflict", "name-taken", `,"name":"workers"`), "A fragment with that name exists in lab-a. Choose another name: bronzewardctl --context 'lab' proposal accept 'worker-settings=<other name>' ..."},
		{"twice", problemOf(422, "validation-failed", "proposal", `,"path":"accept[1].proposal"`), "Not written: a proposal can be accepted once."},
		{"machines", problemOf(422, "validation-failed", "machines", `,"path":"accept[0].machines"`), "Not written: a proposal needs at least two of its own machines."},
		{"name", problemOf(422, "validation-failed", "name", `,"path":"accept[0].name"`), "Not written: the name is not valid or is used twice."},
		{"recovery", problemOf(409, "recovery-mode-active", "", ""), "This server was started for recovery: nothing can be accepted until it is restarted normally."},
		{"gone", problemOf(404, "not-found", "", ""), "no such cluster or draft"},
		{"forbidden", problemOf(403, "forbidden", "", ""), "(forbidden)"},
	} {
		f := startProposals(t)
		f.post = c.post
		code, _, errOut := onProposalPty(t, acceptArgs, "y\r")
		if code != 1 || !strings.Contains(errOut, c.want) || len(f.sent()) != 1 {
			t.Errorf("%s: exit %d, sent %d, stderr %q; want 1, one send and %q", c.name, code, len(f.sent()), errOut, c.want)
		}
	}
}

// A deadline of the server is a refusal, not an unknown outcome: the client's own repeats of a 503 end in "Not done" and the
// words of the specification follow, with exit 1.
func TestProposalDeadline(t *testing.T) {
	f := startProposals(t)
	f.post = problemOf(503, "dependency-unavailable", "deadline", "")
	code, _, errOut := onProposalPty(t, acceptArgs, "y\r")
	if code != 1 || !strings.Contains(errOut, "Bronzeward could not finish checking in time, so nothing was written. Try again.") || strings.Contains(errOut, "outcome unknown") {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
}

// A lost answer leaves the outcome unknown: the block names the draft's read and gives the second form with the machines
// of each proposal, the fingerprint, the cluster and the draft by identifier, and the ETag as sent.
func TestProposalAcceptOutcomeUnknownOnTerminal(t *testing.T) {
	f := startProposals(t)
	f.post = "redirect"
	code, _, errOut := onProposalPty(t, acceptArgs, "y\r")
	if code != 3 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	holds(t, "the block", errOut, "outcome unknown", "read it again with: bronzewardctl --context 'lab' draft show 'drf_empty'", `--if-match '"3-BWSYNTH"'`,
		"'shared-settings@mch_1,mch_2,mch_3,mch_4' 'worker-settings=workers@mch_3,mch_4' --cluster 'cl_labaaaaaaaaaaaaaaaaaaaaaaa' --draft 'drf_empty' --fingerprint '"+proposalFingerprint+"' --idempotency-key ")
}

// TestImportReviewRepeatsAsImportMark: import review takes no repeat flags, so the block of its mark
// prints import mark's line, which asks for the marks again and sends the same request.
func TestImportReviewRepeatsAsImportMark(t *testing.T) {
	f, _ := importSteps(t)
	f.set("held", 2, -time.Minute, "running", "", "", ev("paused", `{"type":"paused","generation":1}`))
	rec := tap(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		f.ServeHTTP(w, r)
	}))
	code, screen, errOut := onProposalPty(t, []string{"import", "review", "ing_BWSYNTH"}, "doc[0]/BWSYNTH\n\n")
	if code != 3 {
		t.Fatalf("exit %d\n%s\n%s", code, screen, errOut)
	}
	holds(t, "the block", errOut, "It asks for input again: give the marks again.", " import mark 'ing_BWSYNTH' --idempotency-key ")
	rec.again(t, errOut, "doc[0]/BWSYNTH\n\n")
}
