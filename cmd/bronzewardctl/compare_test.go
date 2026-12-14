package main

import (
	"strings"
	"testing"
)

func compareFake(t *testing.T, revision int, answer string) *ruleFake {
	t.Helper()
	f := &ruleFake{epoch: "ep_BWSYNTH-2", revision: revision, post: answer, answers: map[string]string{}}
	f.start(t)
	return f
}

const compareHead = `{"release":"rel_BWSYNTH","machine":"mch_a","applied":"rel_APPLIED",`

// release compare says the verdict in words, never an identifier of the applied release, and the
// sentence that same is about the texts.
func TestReleaseCompareVerdicts(t *testing.T) {
	for _, c := range []struct {
		name, answer string
		want, never  []string
	}{
		{"same", compareHead + `"verdict":"same"}`, []string{"Same as the applied configuration.", sameIsAboutTexts}, []string{"rel_APPLIED", "Not the same"}},
		{"not the same", compareHead + `"verdict":"not-same","differences":[` +
			`{"kind":"","name":"","path":"/machine/network/hostname"},` +
			`{"kind":"KmsgLogConfig","name":"remote","path":""},` +
			`{"kind":"","name":"","path":"/machine/env/A~1B"}]}`,
			[]string{"Not the same as the applied configuration.", "DOCUMENT", "the machine configuration document", "machine > network > hostname",
				"KmsgLogConfig remote", "the whole document", "machine > env > A/B", sameIsAboutTexts}, []string{"rel_APPLIED"}},
		{"cannot decide, nothing applied", `{"release":"rel_BWSYNTH","machine":"mch_a","applied":null,"verdict":"cannot-decide","reason":"no-applied"}`,
			[]string{"Cannot tell whether it is the same as the applied configuration: nothing has been applied to this machine yet.", sameIsAboutTexts}, []string{"no-applied", "rel_APPLIED"}},
		{"cannot decide, keys differ", compareHead + `"verdict":"cannot-decide","reason":"key-differs","differences":[{"kind":"","name":"","path":"/machine/token"}]}`,
			[]string{"differ where a secret stands, and the check never reads its value", "Places that differ (some hold a secret, whose value the check never reads):", "machine > token"}, []string{"key-differs"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := compareFake(t, 34, c.answer)
			code, out, errOut := ruleRun(t, "", "release", "compare", "rel_BWSYNTH", "mch_a")
			if code != 0 {
				t.Fatalf("%d\n%s\n%s", code, out, errOut)
			}
			holds(t, "the output", out, c.want...)
			for _, n := range c.never {
				if strings.Contains(out, n) {
					t.Errorf("the output holds %q:\n%s", n, out)
				}
			}
			// One POST with no body and no repeat headers' worth of state: the route only reads.
			if p := f.took(); len(p) != 1 || p[0] != "/releases/rel_BWSYNTH/machines/mch_a/equivalence-checks " {
				t.Fatalf("posted %q", p)
			}
		})
	}
}

// Every reason is said in words, and each reason is told apart from the others.
func TestReleaseCompareReasonsInWords(t *testing.T) {
	seen := map[string]string{}
	for _, r := range []string{"no-applied", "import-base", "renderer", "unsupported-reference", "not-composed", "key-differs"} {
		compareFake(t, 34, `{"release":"rel_BWSYNTH","machine":"mch_a","applied":"rel_APPLIED","verdict":"cannot-decide","reason":"`+r+`"}`)
		code, out, errOut := ruleRun(t, "", "release", "compare", "rel_BWSYNTH", "mch_a")
		if code != 0 || strings.Contains(out, r) {
			t.Fatalf("%s: %d\n%s\n%s", r, code, out, errOut)
		}
		line := ""
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, "Cannot tell") {
				line = l
			}
		}
		if prev, dup := seen[line]; line == "" || dup {
			t.Fatalf("%s: line %q repeats %q", r, line, prev)
		}
		seen[line] = r
	}
}

// -o json prints the answer unchanged.
func TestReleaseCompareJSON(t *testing.T) {
	const answer = compareHead + `"verdict":"same"}`
	compareFake(t, 34, answer)
	code, out, errOut := ruleRun(t, "", "release", "compare", "rel_BWSYNTH", "mch_a", "-o", "json")
	if code != 0 || strings.TrimSpace(out) != answer {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
}

// A server below revision 34 is told so before anything is sent to the route.
func TestReleaseCompareOldServer(t *testing.T) {
	f := compareFake(t, 33, compareHead+`"verdict":"same"}`)
	code, _, errOut := ruleRun(t, "", "release", "compare", "rel_BWSYNTH", "mch_a")
	if code == 0 || !strings.Contains(errOut, "needs revision 34 or later") || len(f.took()) != 0 {
		t.Fatalf("%d %s %v", code, errOut, f.took())
	}
}

// The server's refusal is shown as it comes, and the help states what same is about.
func TestReleaseCompareRefusalAndHelp(t *testing.T) {
	compareFake(t, 34, `403 {"type":"urn:bronzeward:problem:forbidden","title":"Forbidden","status":403,"detail":"only the author of this import reads its document"}`)
	code, _, errOut := ruleRun(t, "", "release", "compare", "rel_BWSYNTH", "mch_a")
	if code == 0 || !strings.Contains(errOut, "only the author of this import reads its document") {
		t.Fatalf("%d %s", code, errOut)
	}
	if code, out, errOut := ruleRun(t, "", "help", "release", "compare"); code != 0 || !strings.Contains(out+errOut, "never what the machine receives or runs") {
		t.Fatalf("help: %d\n%s%s", code, out, errOut)
	}
}
