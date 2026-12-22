package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"regexp"
	"time"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// windowFlags are the --from and --until of a start of an apply (ginsys/bronzeward#1514): both or neither.
// Neither means now, as before.
// A flag given with an empty value is given, and is refused as no time: it never reads as an absent flag.
type windowFlags struct {
	from, until       string
	fromSet, untilSet bool
}

// flagSeen is a string flag that remembers it was set, whatever its value.
type flagSeen struct {
	value *string
	set   *bool
}

func (g flagSeen) String() string {
	if g.value == nil {
		return ""
	}
	return *g.value
}

func (g flagSeen) Set(s string) error {
	*g.value, *g.set = s, true
	return nil
}

func (w *windowFlags) flags(fs *flag.FlagSet) {
	fs.Var(flagSeen{&w.from, &w.fromSet}, "from", "")
	fs.Var(flagSeen{&w.until, &w.untilSet}, "until", "")
}

// whenLayouts are the two forms of a time: RFC 3339, whose offset is its own, and a date and time of day in
// this machine's time zone.
const localLayout = "2006-01-02 15:04"

// offsetOf reads the hours and minutes of the numeric offset that ends an RFC 3339 time; Z has none.
var offsetOf = regexp.MustCompile(`[+-](\d\d):(\d\d)$`)

func parseWhen(flagName, s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		// Go reads an offset of +01:60 as another instant; RFC 3339 allows no more than 23:59.
		if m := offsetOf.FindStringSubmatch(s); m != nil && (m[1] > "23" || m[2] > "59") {
			return time.Time{}, usageError{fmt.Errorf("--%s %q has an offset that does not exist: its hours go to 23 and its minutes to 59; nothing was sent", flagName, s)}
		}
		return t, nil
	}
	if t, err := time.ParseInLocation(localLayout, s, time.Local); err == nil {
		// A time the clocks skip (the hour a spring change leaves out) is moved forward by the parser without a word: what is read
		// back must be what was typed.
		if t.Format(localLayout) != s {
			return time.Time{}, usageError{fmt.Errorf("--%s %q does not exist in this machine's time zone: the clocks move forward over it; give another time or RFC 3339 with an offset; nothing was sent", flagName, s)}
		}
		return t, nil
	}
	return time.Time{}, usageError{fmt.Errorf("--%s %q is no time: give RFC 3339 (2026-12-20T02:00:00+01:00) or a date and time of day in this machine's time zone (2026-12-20 02:00); nothing was sent", flagName, s)}
}

// window is the window the flags give, nil when neither flag was given. It refuses, sending nothing, one flag
// without the other and an end that is not after the start; the server's own refusals (an end in the past or
// after the plan expires) are not guessed here.
func (w *windowFlags) window() (*apitypes.ApplyWindowInput, error) {
	hasFrom, hasUntil := w.fromSet || w.from != "", w.untilSet || w.until != ""
	if !hasFrom && !hasUntil {
		return nil, nil
	}
	if !hasFrom || !hasUntil {
		return nil, usageError{fmt.Errorf("--from and --until are given together, or neither for now; nothing was sent")}
	}
	from, err := parseWhen("from", w.from)
	if err != nil {
		return nil, err
	}
	until, err := parseWhen("until", w.until)
	if err != nil {
		return nil, err
	}
	// The server keeps microseconds and compares the two ends after cutting them to that (internal/api/apply_starts.go),
	// so the ends are cut here too: two instants within one microsecond are no window, and one is refused before any
	// plan is approved for it.
	from, until = from.Truncate(time.Microsecond), until.Truncate(time.Microsecond)
	if !until.After(from) {
		return nil, usageError{fmt.Errorf("--until must be after --from, to the microsecond; nothing was sent")}
	}
	win := &apitypes.ApplyWindowInput{From: from.UTC(), Until: until.UTC()}
	// An instant JSON cannot write (a year past 9999 in UTC) is refused here, before anything is sent.
	if _, err := startBody(win); err != nil {
		return nil, usageError{fmt.Errorf("the window cannot be written as a request: %v; nothing was sent", err)}
	}
	return win, nil
}

// windowRevision is the API revision that takes a window on an apply start. A client's minimum is lower, so a window
// goes only to a server that serves it (client contracts §7 item 1).
const windowRevision = 45

// needsWindow is the revision a start with this window needs: none for a start now.
func needsWindow(win *apitypes.ApplyWindowInput) int {
	if win == nil {
		return 0
	}
	return windowRevision
}

// windowServed refuses a window on a server below windowRevision, from the revision GET /server last showed.
func windowServed(c *client.Client, win *apitypes.ApplyWindowInput) error {
	if n := needsWindow(win); n > c.Revision {
		return usageError{fmt.Errorf("the server serves API revision %d; a window on the start of an apply needs revision %d or later; nothing was sent", c.Revision, n)}
	}
	return nil
}

// startBody is the body of POST /plans/{id}/apply-starts for a window, {} for none.
func startBody(win *apitypes.ApplyWindowInput) ([]byte, error) {
	if win == nil {
		return []byte("{}"), nil
	}
	return json.Marshal(apitypes.ApplyStartInput{Window: win})
}

// startWords are the window's flags as a repeat line carries them, so that a repeated start asks for the same window and never
// for an apply with none. Both ends are written in UTC, which names the instant exactly.
func startWords(win *apitypes.ApplyWindowInput) []word {
	if win == nil {
		return nil
	}
	return []word{
		{"from", []string{"--from", win.From.UTC().Format(time.RFC3339Nano)}},
		{"until", []string{"--until", win.Until.UTC().Format(time.RFC3339Nano)}},
	}
}

// putWindow writes the window's two ends into the command as UTC instants, where the command was typed in this machine's time
// zone: the line that repeats the write is read in another zone as often as not, and the same words must name the same instants.
func (c *command) putWindow(win *apitypes.ApplyWindowInput) {
	if c == nil || win == nil {
		return
	}
	for _, w := range startWords(win) {
		c.set(w.flag, w.tokens[1])
	}
}

// planApplyAgain is the command a refusal names for starting a plan again. It carries the window, or it would start the
// plan at once.
func planApplyAgain(x *client.Context, plan string, win *apitypes.ApplyWindowInput) string {
	window := ""
	for _, w := range startWords(win) {
		for _, t := range w.tokens {
			window += " " + client.ShellWord(t)
		}
	}
	return x.Command("plan apply " + client.ShellWord(plan) + window)
}

// whenWords is an instant in this machine's time zone and in UTC, so that a person who typed local time reads
// what was understood. Seconds are shown where the instant has them: a window of seconds reads as one.
func whenWords(t time.Time) string {
	layout := "2006-01-02 15:04"
	switch {
	case t.Nanosecond() != 0:
		layout = "2006-01-02 15:04:05.999999999"
	case t.Second() != 0:
		layout = "2006-01-02 15:04:05"
	}
	return t.In(time.Local).Format(layout+" MST") + " (" + t.UTC().Format(layout+" UTC") + ")"
}

// windowWords is the window said as the confirmation and the answer say it.
func windowWords(from, until time.Time) string {
	return "from " + whenWords(from) + " until " + whenWords(until)
}

// windowNote is the line shown before the question when the start has a window: what it makes the controller
// do, and that it cannot be changed afterwards.
func windowNote(win *apitypes.ApplyWindowInput) string {
	return "Window: the controller commits the plan only " + windowWords(win.From, win.Until) + "; " + windowCaveat +
		". A window cannot be changed afterwards: to change one that has not opened, revoke the plan's approval first, then make, approve and start a new plan; otherwise the old plan is still eligible for commitment when its window opens."
}

// windowCaveat is what the window does not promise: it bounds the commitment, as the plan's expiry does (persistence and API §17
// decision 85). The controller reaches the plan when it can, so a busy one can miss the whole window, and a send that began
// before the end is not stopped by it.
const windowCaveat = "a send begun just before the end can finish after it, and a busy controller can miss the whole window, which leaves the plan not committed"

// windowState says where a started plan stands against its window, and what to do about it.
func windowState(x *client.Context, w *apitypes.PlanApplyWindow, approval string) string {
	span := windowWords(w.From, w.Until)
	switch w.State {
	case apitypes.PlanApplyWindowStateBefore:
		return "Its window has not opened: the controller commits it only " + span + ". A window cannot be changed: to change it, revoke the approval first (" +
			x.Command("approval revoke "+client.ShellWord(approval)+" --reason <text>") + "), then make, approve and start a new plan; otherwise this plan is still eligible for commitment when its window opens."
	case apitypes.PlanApplyWindowStateOpen:
		return "Its window is open: the controller commits it only " + span + "; " + windowCaveat + "."
	case apitypes.PlanApplyWindowStateClosed:
		return "Its window closed before it was committed, so it is not committed: " + span + ". Make, approve and start a new plan to apply it."
	}
	return sf("Its window %s is in state %s, which this client does not know.", span, w.State)
}
