package main

import (
	"strings"
	"testing"
	"time"
)

// The window flags give both ends or neither, in RFC 3339 or as a date and time of day in this machine's time
// zone, and refuse everything else before anything is sent (ginsys/bronzeward#1514).
func TestWindowFlags(t *testing.T) {
	for _, c := range []struct {
		name, from, until, want string
	}{
		{"neither", "", "", ""},
		{"RFC 3339", "2026-12-20T02:00:00+01:00", "2026-12-20T03:30:00+01:00", `{"window":{"from":"2026-12-20T01:00:00Z","until":"2026-12-20T02:30:00Z"}}`},
		{"one flag", "2026-12-20T02:00:00+01:00", "", "given together"},
		{"the other flag", "", "2026-12-20T02:00:00+01:00", "given together"},
		{"no time", "tomorrow", "2026-12-20T02:00:00+01:00", `--from "tomorrow" is no time`},
		{"until no time", "2026-12-20T02:00:00+01:00", "later", `--until "later" is no time`},
		{"ends first", "2026-12-20T03:00:00+01:00", "2026-12-20T02:00:00+01:00", "--until must be after --from"},
		{"ends when it starts", "2026-12-20T02:00:00+01:00", "2026-12-20T02:00:00+01:00", "--until must be after --from"},
	} {
		wf := windowFlags{from: c.from, until: c.until}
		win, err := wf.window()
		switch {
		case c.want == "" && (err != nil || win != nil):
			t.Errorf("%s: window %v, error %v", c.name, win, err)
		case strings.HasPrefix(c.want, "{") && (err != nil || string(startBody(win)) != c.want):
			t.Errorf("%s: body %s, error %v; want %s", c.name, startBody(win), err, c.want)
		case c.want != "" && !strings.HasPrefix(c.want, "{") && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: error %v; want %q", c.name, err, c.want)
		}
	}
	if string(startBody(nil)) != "{}" {
		t.Errorf("a start with no window sends %s, not {}", startBody(nil))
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
	if want := `{"window":{"from":"2026-12-20T01:00:00Z","until":"2026-12-20T02:30:00Z"}}`; string(startBody(win)) != want {
		t.Fatalf("body %s, want %s", startBody(win), want)
	}
	if got, want := windowWords(win.From, win.Until), "from 2026-12-20 02:00 CET (2026-12-20 01:00 UTC) until 2026-12-20 03:30 CET (2026-12-20 02:30 UTC)"; got != want {
		t.Fatalf("words %q, want %q", got, want)
	}
}

// apply with --from and --until shows the window before its question and sends it with every start, and a
// refused window sends nothing.
func TestApplyWindow(t *testing.T) {
	f := applyServer(t)
	for _, args := range [][]string{
		{"--from", "2026-12-20T02:00:00+01:00"},
		{"--from", "2026-12-20T03:00:00+01:00", "--until", "2026-12-20T02:00:00+01:00"},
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
	code, out, errOut := runCtl(t, "apply", "rel_BWSYNTH", "--all", "--from", "2026-12-20T02:00:00+01:00", "--until", "2026-12-20T03:30:00+01:00")
	if code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	for _, w := range []string{"Window: the controller sends the plan only from ", "(2026-12-20 01:00 UTC)", "(2026-12-20 02:30 UTC)",
		"revoke the plan's approval first, then make, approve and start a new plan"} {
		if !strings.Contains(errOut, w) {
			t.Errorf("stderr has no %q:\n%s", w, errOut)
		}
	}
	const win = `{"window":{"from":"2026-12-20T01:00:00Z","until":"2026-12-20T02:30:00Z"}}`
	want := []string{`/plans {"machine":"mch_beta","mode":"no-reboot","operation":"apply-config","releaseId":"rel_BWSYNTH","skipStandingRules":true}`,
		"/plans/pln_prepared/approvals {}", "/plans/pln_prepared/apply-starts " + win, "/plans/pln_made/approvals {}", "/plans/pln_made/apply-starts " + win}
	if got := f.took(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("sent %q; want %q", got, want)
	}
}
