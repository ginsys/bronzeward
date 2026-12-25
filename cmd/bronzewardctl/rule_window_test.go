package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// The apply window of a standing rule (ginsys/bronzeward#1528, API revision 46): rule create gives it with
// --window-from, --window-until and --window-zone, all three or none, and rule list and rule show print it.

const windowSentence = "The controller commits such a plan only inside this window, every day from 02:00 until 04:00 Europe/Brussels time; " +
	"a plan made outside it waits for the next opening, and is never sent when none opens before the plan or this rule expires. " +
	"A send begun just before the end can finish after it. A window cannot be changed: revoke the rule and write another."

// windowArgs is rule create for worker-1 and worker-2 with a daily window.
func windowArgs(more ...string) []string {
	return createArgs(slices.Concat([]string{"--composed-by", "worker-1,worker-2", "--window-from", "02:00", "--window-until", "04:00",
		"--window-zone", "Europe/Brussels"}, more)...)
}

// TestRuleCreateWindow: the three flags become the request's window, the confirmation says what it does, and a
// server below revision 46 refuses it before anything is read or sent. A rule with none is sent as before.
func TestRuleCreateWindow(t *testing.T) {
	f := newRuleFake()
	f.revision = 46
	f.start(t)
	code, _, errOut := ruleRun(t, "y\n", windowArgs()...)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	holds(t, "standard error", errOut, applyConfirmation, windowSentence)
	want := `/approval-rules {"cluster":"cl_labaaaaaaaaaaaaaaaaaaaaaaa","content":["prv_base","frv_ntp","frv_labels","frv_ntp2"],"expiresInSeconds":604800,` +
		`"machines":["mch_1","mch_2"],"operation":"apply-config","reason":"NTP and labels, this week",` +
		`"window":{"from":"02:00","timeZone":"Europe/Brussels","until":"04:00"}}`
	if got := f.took(); len(got) != 1 || got[0] != want {
		t.Errorf("posts %v, want %s", got, want)
	}

	f = newRuleFake()
	f.revision = 46
	f.start(t)
	code, _, errOut = ruleRun(t, "y\n", createArgs("--composed-by", "worker-1,worker-2")...)
	if code != 0 || strings.Contains(errOut, "window") || strings.Contains(f.took()[0], "window") {
		t.Errorf("a rule with no window: exit %d, posts %v: %s", code, f.took(), errOut)
	}

	f = newRuleFake()
	f.revision = 45
	f.start(t)
	code, _, errOut = ruleRun(t, "y\n", windowArgs()...)
	if code != 2 || len(f.took()) != 0 {
		t.Errorf("revision 45: exit %d, posts %v", code, f.took())
	}
	holds(t, "standard error", errOut, "the server serves API revision 45; a window on a rule needs revision 46 or later; nothing was sent")
	for _, q := range f.requests() {
		if strings.Contains(q, "/clusters") || strings.Contains(q, "/machines") || strings.Contains(q, "/releases") {
			t.Errorf("a refused window read %s", q)
		}
	}
}

// TestRuleCreateWindowUsage: a window given in part, a time that is no time of day, a window of no length, a blank
// zone and a window on an adoption are refused before anything is read or sent. The zone is not judged: the server
// knows its own time zone database.
func TestRuleCreateWindowUsage(t *testing.T) {
	apply := []string{"rule", "create", "--cluster", "lab-a", "--operation", "apply-config", "--machine", "worker-1", "--composed-by", "all", "--reason", "r"}
	adopt := []string{"rule", "create", "--cluster", "lab-a", "--operation", "adopt", "--all-workers", "--composed-by", "all", "--reason", "r"}
	full := []string{"--window-from", "02:00", "--window-until", "04:00", "--window-zone", "Europe/Brussels"}
	with := func(base []string, flag, value string) []string {
		a := slices.Concat(base, full)
		a[slices.Index(a, flag)+1] = value
		return a
	}
	const together = "--window-from, --window-until and --window-zone are given together, or none for a rule that sends at once; nothing was sent"
	for _, c := range []struct {
		name, want string
		args       []string
	}{
		{"from only", together, slices.Concat(apply, []string{"--window-from", "02:00"})},
		{"zone only", together, slices.Concat(apply, []string{"--window-zone", "Europe/Brussels"})},
		{"no zone", together, slices.Concat(apply, full[:4])},
		{"blank zone", "--window-zone is blank", with(apply, "--window-zone", "  ")},
		{"empty zone", "--window-zone is blank", with(apply, "--window-zone", "")},
		{"a control character in the zone", "--window-zone holds a control character", with(apply, "--window-zone", "Europe/Brus\tsels")},
		{"one digit hour", `--window-from "2:00" is no time of day: give HH:MM, 00:00 to 23:59; nothing was sent`, with(apply, "--window-from", "2:00")},
		{"hour 24", `--window-until "24:00" is no time of day`, with(apply, "--window-until", "24:00")},
		{"minute 60", `--window-from "02:60" is no time of day`, with(apply, "--window-from", "02:60")},
		{"seconds", `--window-from "02:00:00" is no time of day`, with(apply, "--window-from", "02:00:00")},
		{"no length", "--window-from and --window-until must differ; nothing was sent", with(apply, "--window-until", "02:00")},
		{"an adoption", "a window applies to apply-config rules only; nothing was sent", slices.Concat(adopt, full)},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newRuleFake()
			f.revision = 46
			f.start(t)
			code, out, errOut := ruleRun(t, "y\n", c.args...)
			if code != 2 || out != "" || len(f.took()) != 0 || len(f.requests()) != 0 {
				t.Errorf("exit %d, stdout %q, posts %v, requests %v", code, out, f.took(), f.requests())
			}
			holds(t, "standard error", errOut, c.want)
		})
	}
	// A time zone the client cannot judge goes to the server, which answers for its own database.
	f := newRuleFake()
	f.revision = 46
	f.start(t)
	if code, _, errOut := ruleRun(t, "y\n", slices.Concat(apply, []string{"--window-from", "02:00", "--window-until", "04:00", "--window-zone", "Mars/Olympus"})...); code != 0 {
		t.Errorf("an unknown zone is not the client's to refuse: exit %d: %s", code, errOut)
	}
}

// TestRuleListShowWindow: the list has a WINDOW column and show a Window row, naming the zone, for a rule with a
// window and saying that a rule with none sends at once.
func TestRuleListShowWindow(t *testing.T) {
	windowed := strings.Replace(ruleBody("rul_win", "active", "null", `["mch_1","mch_2"]`), `"act":"act_w",`,
		`"act":"act_w","window":{"from":"22:00","until":"04:00","timeZone":"Europe/Brussels"},`, 1)
	plain := ruleBody("rul_now", "active", "null", `["mch_1"]`)
	f := newRuleFake()
	f.answers["/approval-rules"] = `{"items":[` + windowed + `,` + plain + `]}`
	f.answers["/approval-rules/rul_win"] = windowed
	f.answers["/approval-rules/rul_now"] = plain
	f.start(t)
	code, out, errOut := ruleRun(t, "", "rule", "list")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 3 {
		t.Fatalf("table:\n%s", out)
	}
	holds(t, "header", lines[0], "EXPIRES", "WINDOW", "END")
	holds(t, "windowed row", lines[1], "22:00-04:00 Europe/Brussels", "rul_win")
	holds(t, "plain row", lines[2], "none", "rul_now")
	_, out, _ = ruleRun(t, "", "rule", "show", "rul_win")
	holds(t, "show", out, "Window", "every day from 22:00 until 04:00 Europe/Brussels time (ending the next day)")
	_, out, _ = ruleRun(t, "", "rule", "show", "rul_now")
	holds(t, "show without a window", out, "Window", "none: the plans it approves are not held for a window")
}

// TestTogetherWindowNote: the note an act prints says its window covers the apply-config plans only when the act holds
// an adoption, which has no start (ginsys/bronzeward#1528, a prose item of ginsys/bronzeward#1514).
func TestTogetherWindowNote(t *testing.T) {
	win := &apitypes.ApplyWindowInput{From: time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC), Until: time.Date(2026, 12, 20, 2, 30, 0, 0, time.UTC)}
	item := func(op string) *togetherItem {
		var it togetherItem
		it.plan.Operation = op
		return &it
	}
	only := togetherWindowNote(win, []*togetherItem{item("apply-config")})
	holds(t, "apply-config only", only, "Window: the controller commits the plan only from ")
	if strings.Contains(only, "adopt") {
		t.Errorf("an act of apply-config plans mentions adoptions: %s", only)
	}
	both := togetherWindowNote(win, []*togetherItem{item("apply-config"), item("adopt")})
	holds(t, "with an adoption", both, "Window: the controller commits each apply-config plan only from ",
		"A plan to adopt sends nothing, so it has no start and this window does not apply to it.")
}

// A windowed write carries its own revision need: a server that answered 46 to the first read and answers 45 at the write's own
// check still has the request refused before it goes out. Without the need on the write, the POST would be sent.
func TestRuleCreateWindowWriteChecksRevision(t *testing.T) {
	f := newRuleFake()
	f.revision, f.revisionLater = 46, 45
	f.start(t)
	code, _, errOut := ruleRun(t, "y\n", windowArgs()...)
	if code == 0 || len(f.took()) != 0 {
		t.Errorf("exit %d, posts %v: a lower revision at the write was not refused", code, f.took())
	}
	holds(t, "standard error", errOut, "the server serves API revision 45; this request needs revision 46 or later; nothing was sent")
}
