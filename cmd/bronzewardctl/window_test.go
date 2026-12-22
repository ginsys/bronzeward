package main

import (
	"strings"
	"testing"
	"time"
)

// bodyOf is the body a window sends, failing the test where it cannot be written.
func bodyOf(t *testing.T, win *windowFlags) string {
	t.Helper()
	w, err := win.window()
	if err != nil {
		t.Fatal(err)
	}
	b, err := startBody(w)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The window flags give both ends or neither, in RFC 3339 or as a date and time of day in this machine's time
// zone, and refuse everything else before anything is sent (ginsys/bronzeward#1514).
func TestWindowFlags(t *testing.T) {
	for _, c := range []struct {
		name, from, until, want string
		fromSet, untilSet       bool
	}{
		{name: "neither", want: ""},
		{name: "RFC 3339", from: "2026-12-20T02:00:00+01:00", until: "2026-12-20T03:30:00+01:00", want: `{"window":{"from":"2026-12-20T01:00:00Z","until":"2026-12-20T02:30:00Z"}}`},
		{name: "one flag", from: "2026-12-20T02:00:00+01:00", want: "given together"},
		{name: "the other flag", until: "2026-12-20T02:00:00+01:00", want: "given together"},
		{name: "no time", from: "tomorrow", until: "2026-12-20T02:00:00+01:00", want: `--from "tomorrow" is no time`},
		{name: "until no time", from: "2026-12-20T02:00:00+01:00", until: "later", want: `--until "later" is no time`},
		{name: "ends first", from: "2026-12-20T03:00:00+01:00", until: "2026-12-20T02:00:00+01:00", want: "--until must be after --from"},
		{name: "ends when it starts", from: "2026-12-20T02:00:00+01:00", until: "2026-12-20T02:00:00+01:00", want: "--until must be after --from"},
		// The server cuts both ends to microseconds before it compares them.
		{name: "ends within the same microsecond", from: "2026-12-20T01:00:00.0000001Z", until: "2026-12-20T01:00:00.0000009Z", want: "--until must be after --from"},
		// A flag given with an empty value is given: it is no time, and never a start now.
		{name: "an empty --from", fromSet: true, want: "given together"},
		{name: "both empty", fromSet: true, untilSet: true, want: `--from "" is no time`},
		{name: "an empty --until", from: "2026-12-20T02:00:00+01:00", untilSet: true, want: `--until "" is no time`},
		// A year JSON cannot write once in UTC is refused, never turned into {} (a start now).
		{name: "a year past 9999", from: "2026-12-20T02:00:00+01:00", until: "9999-12-31T23:59:00-01:00", want: "cannot be written as a request"},
	} {
		wf := windowFlags{from: c.from, until: c.until, fromSet: c.fromSet, untilSet: c.untilSet}
		win, err := wf.window()
		switch {
		case c.want == "" && (err != nil || win != nil):
			t.Errorf("%s: window %v, error %v", c.name, win, err)
		case strings.HasPrefix(c.want, "{") && (err != nil || bodyOf(t, &wf) != c.want):
			t.Errorf("%s: body %s, error %v; want %s", c.name, bodyOf(t, &wf), err, c.want)
		case c.want != "" && !strings.HasPrefix(c.want, "{") && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: error %v; want %q", c.name, err, c.want)
		}
	}
	if b, err := startBody(nil); err != nil || string(b) != "{}" {
		t.Errorf("a start with no window sends %s (%v), not {}", b, err)
	}
}

// A date and time of day is read in this machine's time zone, and the words say it in that zone and in UTC.
func TestWindowLocalTime(t *testing.T) {
	zone := time.FixedZone("CET", 3600)
	old := time.Local
	time.Local = zone
	t.Cleanup(func() { time.Local = old })
	wf := windowFlags{from: "2026-12-20 02:00", until: "2026-12-20 03:30"}
	win, err := wf.window()
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"window":{"from":"2026-12-20T01:00:00Z","until":"2026-12-20T02:30:00Z"}}`; bodyOf(t, &wf) != want {
		t.Fatalf("body %s, want %s", bodyOf(t, &wf), want)
	}
	if got, want := windowWords(win.From, win.Until), "from 2026-12-20 02:00 CET (2026-12-20 01:00 UTC) until 2026-12-20 03:30 CET (2026-12-20 02:30 UTC)"; got != want {
		t.Fatalf("words %q, want %q", got, want)
	}
}

// An RFC 3339 offset that does not exist is refused: Go reads +01:60 as another instant (here, one hour later than +01:00).
func TestWindowRefusesAnOffsetThatDoesNotExist(t *testing.T) {
	control, err := time.Parse(time.RFC3339, "2026-12-20T02:00:00+01:60")
	if err != nil || !control.Equal(time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("the control: Go reads +01:60 as %v (%v)", control, err)
	}
	for _, bad := range []string{"2026-12-20T02:00:00+01:60", "2026-12-20T02:00:00-00:60", "2026-12-20T02:00:00+24:00"} {
		wf := windowFlags{from: bad, until: "2026-12-20T05:00:00Z"}
		if _, err := wf.window(); err == nil || !strings.Contains(err.Error(), "offset that does not exist") || !strings.Contains(err.Error(), "nothing was sent") {
			t.Errorf("%s: err %v; want a refusal that names the offset", bad, err)
		}
	}
	for _, good := range []string{"2026-12-20T02:00:00+01:00", "2026-12-20T02:00:00-23:59", "2026-12-20T02:00:00Z", "2026-12-20T02:00:00+05:30"} {
		wf := windowFlags{from: good, until: "2026-12-21T05:00:00Z"}
		if _, err := wf.window(); err != nil {
			t.Errorf("%s: refused: %v", good, err)
		}
	}
}

// A time the clocks skip is refused, not moved an hour forward: in Europe/Amsterdam the clocks went from 02:00 to 03:00 on
// 2027-03-28. The control is the time Go itself moves, and the times either side of the gap are taken.
func TestWindowRefusesATimeTheClocksSkip(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Amsterdam")
	if err != nil {
		t.Skipf("no time zone data: %v", err)
	}
	old := time.Local
	time.Local = zone
	t.Cleanup(func() { time.Local = old })
	if moved, _ := time.ParseInLocation(localLayout, "2027-03-28 02:15", zone); moved.Hour() != 3 {
		t.Fatalf("the control: Go reads 02:15 as %v, the gap is not in force", moved)
	}
	for _, c := range []windowFlags{
		{from: "2027-03-28 02:15", until: "2027-03-28 03:45"},
		{from: "2027-03-28 01:15", until: "2027-03-28 02:45"},
	} {
		if _, err := c.window(); err == nil || !strings.Contains(err.Error(), "does not exist in this machine's time zone") || !strings.Contains(err.Error(), "nothing was sent") {
			t.Errorf("%+v: err %v; want a refusal that names the gap", c, err)
		}
	}
	for _, c := range []windowFlags{
		{from: "2027-03-28 01:15", until: "2027-03-28 03:45"},
		{from: "2027-03-28 03:00", until: "2027-03-28 04:00"},
		{from: "2027-03-28T02:15:00Z", until: "2027-03-28T03:45:00Z"}, // a zone of its own is no case
	} {
		if _, err := c.window(); err != nil {
			t.Errorf("%+v: refused: %v", c, err)
		}
	}
}

// The line that repeats a write is read in another time zone as often as not: a window typed in local time goes into it as UTC
// instants, and a command with no window is left as it was.
func TestPutWindowWritesUTCInstants(t *testing.T) {
	zone := time.FixedZone("CET", 3600)
	old := time.Local
	time.Local = zone
	t.Cleanup(func() { time.Local = old })
	wf := windowFlags{from: "2026-12-20 02:00", until: "2026-12-20 03:30"}
	win, err := wf.window()
	if err != nil {
		t.Fatal(err)
	}
	typed := &command{name: []string{"approve"}, words: []word{argWord("pln_a"), {"start", []string{"--start"}}, flagWord("from", "2026-12-20 02:00"), flagWord("until", "2026-12-20 03:30")}}
	typed.putWindow(win)
	got := strings.Join(typed.args("ctx"), " ")
	if !strings.Contains(got, "--from 2026-12-20T01:00:00Z --until 2026-12-20T02:30:00Z") || strings.Contains(got, "02:00") {
		t.Errorf("repeat line %q; want the window as UTC instants and no local time", got)
	}
	none := &command{name: []string{"approve"}, words: []word{argWord("pln_a")}}
	none.putWindow(nil)
	if got := strings.Join(none.args("ctx"), " "); strings.Contains(got, "--from") {
		t.Errorf("a command with no window gained one: %q", got)
	}
	var missing *command
	missing.putWindow(win) // a write with no typed command is no case
}

// Seconds an accepted time carries are shown, so that a window of seconds does not read as an empty one.
func TestWindowWordsShowSeconds(t *testing.T) {
	zone := time.FixedZone("CET", 3600)
	old := time.Local
	time.Local = zone
	t.Cleanup(func() { time.Local = old })
	wf := windowFlags{from: "2026-12-20T02:00:10Z", until: "2026-12-20T02:00:50Z"}
	win, err := wf.window()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := windowWords(win.From, win.Until), "from 2026-12-20 03:00:10 CET (2026-12-20 02:00:10 UTC) until 2026-12-20 03:00:50 CET (2026-12-20 02:00:50 UTC)"; got != want {
		t.Fatalf("words %q, want %q", got, want)
	}
}

// The words a repeat line carries for a window name both ends exactly, and a start with none carries none.
func TestStartWords(t *testing.T) {
	if got := startWords(nil); len(got) != 0 {
		t.Fatalf("a start with no window carries %v", got)
	}
	wf := windowFlags{from: "2026-12-20T02:00:00+01:00", until: "2026-12-20T03:30:00+01:00"}
	win, err := wf.window()
	if err != nil {
		t.Fatal(err)
	}
	var tokens []string
	for _, w := range startWords(win) {
		tokens = append(tokens, w.tokens...)
	}
	if want := "--from 2026-12-20T01:00:00Z --until 2026-12-20T02:30:00Z"; strings.Join(tokens, " ") != want {
		t.Fatalf("repeat words %q, want %q", strings.Join(tokens, " "), want)
	}
}

// The line that repeats an unanswered start carries its window, so that repeating it never asks for an apply with none.
func TestStartRepeatLineKeepsTheWindow(t *testing.T) {
	wf := windowFlags{from: "2026-12-20T02:00:00+01:00", until: "2026-12-20T03:30:00+01:00"}
	win, err := wf.window()
	if err != nil {
		t.Fatal(err)
	}
	typed := &command{name: []string{"apply"}}
	got := strings.Join(typed.replaced("plan apply", append([]word{argWord("pln_a")}, startWords(win)...)...).args("ctx"), " ")
	if want := "--context ctx plan apply pln_a --from 2026-12-20T01:00:00Z --until 2026-12-20T02:30:00Z"; !strings.Contains(got, "plan apply") || !strings.Contains(got, "--from 2026-12-20T01:00:00Z --until 2026-12-20T02:30:00Z") {
		t.Errorf("repeat line %q; want it to carry %q", got, want)
	}
	if got := strings.Join(typed.replaced("plan apply", argWord("pln_a")).args("ctx"), " "); strings.Contains(got, "--from") {
		t.Errorf("a start with no window repeats with a window: %q", got)
	}
}

// The command a refusal names for starting a plan again carries the window, or following it would start the plan at once.
func TestPlanApplyAgainKeepsTheWindow(t *testing.T) {
	wf := windowFlags{from: "2026-12-20T02:00:00+01:00", until: "2026-12-20T03:30:00+01:00"}
	win, err := wf.window()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := planApplyAgain(labContext, "pln_a", win), "bronzewardctl --context 'lab' plan apply 'pln_a' '--from' '2026-12-20T01:00:00Z' '--until' '2026-12-20T02:30:00Z'"; got != want {
		t.Errorf("with a window %q, want %q", got, want)
	}
	if got := planApplyAgain(labContext, "pln_a", nil); got != "bronzewardctl --context 'lab' plan apply 'pln_a'" {
		t.Errorf("with none %q", got)
	}
}

// Another instance behind the endpoint may serve revision 44 where the first read showed 45: the approval of a plan for a
// windowed start is refused at its own preflight, so no plan is approved for a start that cannot follow.
func TestApplyWindowRefusedByAnInstanceBelow45(t *testing.T) {
	f := applyServer(t)
	f.revision, f.laterRevision = 45, 44
	setStdin(t, "y\n")
	code, out, errOut := runCtl(t, "apply", "rel_BWSYNTH", "--all", "--from", "2026-12-20T02:00:00+01:00", "--until", "2026-12-20T03:30:00+01:00")
	if code == 0 {
		t.Errorf("exit 0, stdout %q, stderr %q", out, errOut)
	}
	for _, p := range f.took() {
		if strings.Contains(p, "/approvals") || strings.Contains(p, "/apply-starts") {
			t.Fatalf("a plan was approved or started past a server of revision 44: %v", f.took())
		}
	}
	if !strings.Contains(errOut, "this request needs revision 45 or later; nothing was sent") {
		t.Errorf("stderr does not name the refusal:\n%s", errOut)
	}
}

// plan apply with a window is not sent to a server below revision 45, and the same start with no window is.
func TestPlanApplyWindowNeedsRevision(t *testing.T) {
	f := applyServer(t)
	f.revision = 44
	setStdin(t, "y\n")
	code, out, errOut := runCtl(t, "plan", "apply", "pln_prepared", "--from", "2026-12-20T02:00:00+01:00", "--until", "2026-12-20T03:30:00+01:00")
	if code == 0 || !strings.Contains(errOut, "the server serves API revision 44; this request needs revision 45 or later; nothing was sent") {
		t.Errorf("revision 44: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	for _, p := range f.took() {
		if strings.Contains(p, "apply-starts") {
			t.Fatalf("a window was sent to revision 44: %v", f.took())
		}
	}
}

// apply with --from and --until shows the window before its question and sends it with every start, and a
// refused window sends nothing.
func TestApplyWindow(t *testing.T) {
	f := applyServer(t)
	// A server below revision 45 is not sent a window (client contracts §7 item 1): nothing is made or sent, and a start now
	// still works on it.
	f.revision = 44
	setStdin(t, "y\n")
	code, out, errOut := runCtl(t, "apply", "rel_BWSYNTH", "--all", "--from", "2026-12-20T02:00:00+01:00", "--until", "2026-12-20T03:30:00+01:00")
	if code == 0 || out != "" || !strings.Contains(errOut, "the server serves API revision 44; a window on the start of an apply needs revision 45 or later; nothing was sent") {
		t.Errorf("revision 44: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if b := f.took(); len(b) != 0 {
		t.Fatalf("revision 44: sent %v", b)
	}
	f.revision = 45
	for _, args := range [][]string{
		{"--from", "2026-12-20T02:00:00+01:00"},
		{"--from", "2026-12-20T03:00:00+01:00", "--until", "2026-12-20T02:00:00+01:00"},
		{"--from", "", "--until", ""},
		{"--from=", "--until", "2026-12-20T02:00:00+01:00"},
	} {
		setStdin(t, "y\n")
		code, out, errOut := runCtl(t, append([]string{"apply", "rel_BWSYNTH", "--all"}, args...)...)
		if code == 0 || out != "" || errOut == "" {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, out, errOut)
		}
		if b := f.took(); len(b) != 0 {
			t.Fatalf("%v: sent %v", args, b)
		}
	}
	setStdin(t, "y\n")
	code, out, errOut = runCtl(t, "apply", "rel_BWSYNTH", "--all", "--from", "2026-12-20T02:00:00+01:00", "--until", "2026-12-20T03:30:00+01:00")
	if code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	for _, w := range []string{"Window: the controller commits the plan only from ", "(2026-12-20 01:00 UTC)", "(2026-12-20 02:30 UTC)",
		"a send begun just before the end can finish after it", "revoke the plan's approval first, then make, approve and start a new plan"} {
		if !strings.Contains(errOut, w) {
			t.Errorf("stderr has no %q:\n%s", w, errOut)
		}
	}
	// The answer says the start is recorded and the controller commits the plan inside the window.
	if !strings.Contains(out, "apply started; the controller commits it only from ") || !strings.Contains(out, "(2026-12-20 02:30 UTC)") {
		t.Errorf("stdout does not say the window of each start:\n%s", out)
	}
	const win = `{"window":{"from":"2026-12-20T01:00:00Z","until":"2026-12-20T02:30:00Z"}}`
	want := []string{`/plans {"machine":"mch_beta","mode":"no-reboot","operation":"apply-config","releaseId":"rel_BWSYNTH","skipStandingRules":true}`,
		"/plans/pln_prepared/approvals {}", "/plans/pln_prepared/apply-starts " + win, "/plans/pln_made/approvals {}", "/plans/pln_made/apply-starts " + win}
	if got := f.took(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("sent %q; want %q", got, want)
	}
}
