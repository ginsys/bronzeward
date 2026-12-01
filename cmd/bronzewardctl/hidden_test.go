package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/client"
)

// The words of a hidden copy (persistence and API §3.2.1, "What the operator sees").
const hiddenWords = "A warden hid this stored copy. The value is still stored: rotate it. To keep it out of new releases, import the machine again with its path marked."

// hiddenReviewFake serves a review a hide withholds.
func hiddenReviewFake(t *testing.T) {
	f := &ruleFake{epoch: "ep_BWSYNTH-2", revision: 28, answers: map[string]string{
		"/releases/rel_BWSYNTH/machines/mch_a/review": `{"release":"rel_BWSYNTH","machine":"mch_a","mode":"metal","configuration":null,` +
			`"hidden":true,"notice":"a warden hid the stored copy this release was compiled from, so the configuration is not shown",` +
			`"hostname":{"source":"none"},"provenance":[]}`,
	}}
	f.start(t)
}

// release provenance names the hide, and shows no empty table as if nothing were recorded.
func TestReleaseProvenanceHidden(t *testing.T) {
	hiddenReviewFake(t)
	code, out, errOut := ruleRun(t, "", "release", "provenance", "rel_BWSYNTH", "mch_a")
	if code != 0 || !strings.Contains(out, "Provenance not shown. "+hiddenWords) || strings.Contains(out, "REFERENCE") || strings.Contains(out, "secret references only") {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
}

// release review names the hide, not redaction, for a review a hide withholds.
func TestReleaseReviewHidden(t *testing.T) {
	hiddenReviewFake(t)
	code, out, errOut := ruleRun(t, "", "release", "review", "rel_BWSYNTH", "mch_a")
	if code != 0 || !strings.Contains(out, hiddenWords) || strings.Contains(out, "could not be redacted") {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
}

// import-base hide sends the reason once, and the command's help says it must never hold the value.
func TestImportBaseHide(t *testing.T) {
	f := &ruleFake{epoch: "ep_BWSYNTH-2", revision: 28, answers: map[string]string{
		"/identity": `{"kind":"human","principal":"idn_w","roles":["warden"]}`,
	}, post: `{"revision":"ibr_BWSYNTH","reason":"found a token",` +
		`"principal":"idn_w","principalKind":"human","role":"warden","act":"act_h","epoch":"ep_BWSYNTH-2","at":"2026-11-30T21:00:00Z"}`}
	f.start(t)
	code, out, errOut := ruleRun(t, "", "import-base", "hide", "ibr_BWSYNTH", "--reason", "found a token")
	if code != 0 || !strings.Contains(out, "act_h") || !strings.Contains(out, "rotate it") {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	if p := f.took(); len(p) != 1 || p[0] != `/import-base-revisions/ibr_BWSYNTH/hides {"reason":"found a token"}` {
		t.Fatalf("posted %q", p)
	}
	if code, _, errOut := ruleRun(t, "", "import-base", "hide", "ibr_BWSYNTH"); code != 2 || len(f.took()) != 1 {
		t.Fatalf("without a reason: %d %s", code, errOut)
	}
	if code, out, errOut := ruleRun(t, "", "help", "import-base", "hide"); code != 0 || !strings.Contains(out+errOut, "never hold the value") {
		t.Fatalf("help: %d\n%s%s", code, out, errOut)
	}
}

// After an unknown outcome, the line that says how to read it again names a command this client has.
func TestImportBaseHideUnknownOutcome(t *testing.T) {
	f := &ruleFake{epoch: "ep_BWSYNTH-2", revision: 28, answers: map[string]string{
		"/identity":                          `{"kind":"human","principal":"idn_w","roles":["warden"]}`,
		"/import-base-revisions/ibr_BWSYNTH": `{"hidden":null}`,
	}, post: `500 {"type":"urn:bronzeward:problem:internal-error","title":"Internal error","status":500}`}
	f.start(t)
	code, out, errOut := ruleRun(t, "", "import-base", "hide", "ibr_BWSYNTH", "--reason", "found a token")
	if code != 3 || !regexp.MustCompile(`read it again with: bronzewardctl --context \S+ act list --all`).MatchString(out+errOut) {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
}

// A copy-hidden refusal says what a hide leaves to do.
func TestCopyHiddenRefusalWords(t *testing.T) {
	p := &client.Problem{Doc: map[string]any{"type": "urn:bronzeward:problem:forbidden", "title": "Forbidden", "status": float64(403), "rule": "copy-hidden"}}
	if got := p.Error(); !strings.Contains(got, hiddenWords) {
		t.Fatalf("%s", got)
	}
}
