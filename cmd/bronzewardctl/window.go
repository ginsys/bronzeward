package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"time"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// windowFlags are the --from and --until of a start of an apply (ginsys/bronzeward#1514): both or neither.
// Neither means now, as before.
type windowFlags struct{ from, until string }

func (w *windowFlags) flags(fs *flag.FlagSet) {
	fs.StringVar(&w.from, "from", "", "")
	fs.StringVar(&w.until, "until", "", "")
}

// whenLayouts are the two forms of a time: RFC 3339, whose offset is its own, and a date and time of day in
// this machine's time zone.
const localLayout = "2006-01-02 15:04"

func parseWhen(flagName, s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	if t, err := time.ParseInLocation(localLayout, s, time.Local); err == nil {
		return t, nil
	}
	return time.Time{}, usageError{fmt.Errorf("--%s %q is no time: give RFC 3339 (2026-12-20T02:00:00+01:00) or a date and time of day in this machine's time zone (2026-12-20 02:00); nothing was sent", flagName, s)}
}

// window is the window the flags give, nil when neither flag was given. It refuses, sending nothing, one flag
// without the other and an end that is not after the start; the server's own refusals (an end in the past or
// after the plan expires) are not guessed here.
func (w *windowFlags) window() (*apitypes.ApplyWindowInput, error) {
	if w.from == "" && w.until == "" {
		return nil, nil
	}
	if w.from == "" || w.until == "" {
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
	if !until.After(from) {
		return nil, usageError{fmt.Errorf("--until must be after --from; nothing was sent")}
	}
	return &apitypes.ApplyWindowInput{From: from.UTC(), Until: until.UTC()}, nil
}

// startBody is the body of POST /plans/{id}/apply-starts for a window, {} for none.
func startBody(win *apitypes.ApplyWindowInput) []byte {
	if win == nil {
		return []byte("{}")
	}
	b, err := json.Marshal(apitypes.ApplyStartInput{Window: win})
	if err != nil {
		return []byte("{}")
	}
	return b
}

// whenWords is an instant in this machine's time zone and in UTC, so that a person who typed local time reads
// what was understood.
func whenWords(t time.Time) string {
	return t.In(time.Local).Format("2006-01-02 15:04 MST") + " (" + t.UTC().Format("2006-01-02 15:04 UTC") + ")"
}

// windowWords is the window said as the confirmation and the answer say it.
func windowWords(from, until time.Time) string {
	return "from " + whenWords(from) + " until " + whenWords(until)
}

// windowNote is the line shown before the question when the start has a window: what it makes the controller
// do, and that it cannot be changed afterwards.
func windowNote(win *apitypes.ApplyWindowInput) string {
	return "Window: the controller sends the plan only " + windowWords(win.From, win.Until) +
		". A window cannot be changed afterwards: to change one that has not opened, revoke the plan's approval first, then make, approve and start a new plan; otherwise the old plan still sends when its window opens."
}

// windowState says where a started plan stands against its window, and what to do about it.
func windowState(w *apitypes.PlanApplyWindow, approval string) string {
	span := windowWords(w.From, w.Until)
	switch w.State {
	case apitypes.PlanApplyWindowStateBefore:
		return "Its window has not opened: the controller sends it only " + span + ". A window cannot be changed: to change it, revoke the approval first (bronzewardctl approval revoke " +
			client.ShellWord(approval) + " --reason <text>), then make, approve and start a new plan; otherwise this plan still sends when its window opens."
	case apitypes.PlanApplyWindowStateOpen:
		return "Its window is open: the controller sends it only " + span + "."
	case apitypes.PlanApplyWindowStateClosed:
		return "Its window closed before it was sent, so it is not sent: " + span + ". Make, approve and start a new plan to apply it."
	}
	return sf("Its window %s is in state %s, which this client does not know.", span, w.State)
}
