package main

import (
	"flag"
	"fmt"
	"regexp"
	"strings"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// The apply window of a standing rule (ginsys/bronzeward#1528, persistence and API §10.3.3 "A rule's window"): a time of
// day, from and until, on the wall clock of a named time zone, every day. The plans the rule approves are committed only
// inside it. A client does zone arithmetic nowhere: the server gives the instants a plan waits for.

// ruleWindowRevision is the API revision that takes a window on a rule. A client's minimum is lower, so a window goes only
// to a server that serves it (client contracts §7 item 1).
const ruleWindowRevision = 46

// ruleWindowFlags are --window-from, --window-until and --window-zone of rule create: all three, or none for a rule that
// sends at once. A flag given with an empty value is given, and is refused: it never reads as an absent flag.
type ruleWindowFlags struct {
	from, until, zone          string
	fromSet, untilSet, zoneSet bool
}

func (w *ruleWindowFlags) flags(fs *flag.FlagSet) {
	fs.Var(flagSeen{&w.from, &w.fromSet}, "window-from", "")
	fs.Var(flagSeen{&w.until, &w.untilSet}, "window-until", "")
	fs.Var(flagSeen{&w.zone, &w.zoneSet}, "window-zone", "")
}

// timeOfDay is HH:MM, 00:00 to 23:59, as the server reads it.
var timeOfDay = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// window is the window the flags give, nil when none was given. It refuses, sending nothing, a window given in part, a
// time that is no time of day, equal times, and a window on an adoption. The zone is not judged beyond being given: the
// server knows its own time zone database, and answers for it.
func (w *ruleWindowFlags) window(operation string) (*apitypes.ApprovalRuleWindow, error) {
	hasFrom, hasUntil, hasZone := w.fromSet || w.from != "", w.untilSet || w.until != "", w.zoneSet || w.zone != ""
	if !hasFrom && !hasUntil && !hasZone {
		return nil, nil
	}
	if !hasFrom || !hasUntil || !hasZone {
		return nil, usageError{fmt.Errorf("--window-from, --window-until and --window-zone are given together, or none for a rule that sends at once; nothing was sent")}
	}
	if strings.TrimSpace(w.zone) == "" {
		return nil, usageError{fmt.Errorf("--window-zone is blank: give a time zone name such as Europe/Brussels; nothing was sent")}
	}
	if client.Printable(w.zone) != w.zone {
		return nil, usageError{fmt.Errorf("--window-zone holds a control character; nothing was sent")}
	}
	for _, t := range []struct{ flag, value string }{{"window-from", w.from}, {"window-until", w.until}} {
		if !timeOfDay.MatchString(t.value) {
			return nil, usageError{fmt.Errorf("--%s %q is no time of day: give HH:MM, 00:00 to 23:59; nothing was sent", t.flag, t.value)}
		}
	}
	if w.from == w.until {
		return nil, usageError{fmt.Errorf("--window-from and --window-until must differ; nothing was sent")}
	}
	if operation == string(apitypes.ApprovalRuleInputOperationAdopt) {
		return nil, usageError{fmt.Errorf("a window applies to apply-config rules only; nothing was sent")}
	}
	return &apitypes.ApprovalRuleWindow{From: w.from, Until: w.until, TimeZone: w.zone}, nil
}

// ruleWindowServed refuses a window on a server below ruleWindowRevision, from the revision GET /server last showed.
func ruleWindowServed(c *client.Client, win *apitypes.ApprovalRuleWindow) error {
	if win != nil && c.Revision < ruleWindowRevision {
		return usageError{fmt.Errorf("the server serves API revision %d; a window on a rule needs revision %d or later; nothing was sent", c.Revision, ruleWindowRevision)}
	}
	return nil
}

// ruleWindowWords is a rule's window said once: every day, in the zone's own time.
func ruleWindowWords(w *apitypes.ApprovalRuleWindow) string {
	next := ""
	if w.Until < w.From {
		next = " (ending the next day)"
	}
	return fmt.Sprintf("every day from %s until %s %s time%s", w.From, w.Until, w.TimeZone, next)
}

// ruleWindowLine is the window in a rule's detail.
func ruleWindowLine(w *apitypes.ApprovalRuleWindow) string {
	if w == nil {
		return "none: the plans it approves are not held for a window"
	}
	return ruleWindowWords(w)
}

// ruleWindowCell is the window in a table row.
func ruleWindowCell(w *apitypes.ApprovalRuleWindow) string {
	if w == nil {
		return "none"
	}
	return w.From + "-" + w.Until + " " + w.TimeZone
}

// ruleWindowSentence is what the confirmation adds for a rule with a window.
func ruleWindowSentence(w *apitypes.ApprovalRuleWindow) string {
	return fmt.Sprintf("The controller commits such a plan only inside this window, every day from %s until %s %s time; "+
		"a plan made outside it waits for the next opening, and is never sent when none opens before the plan or this rule expires. "+
		"A send begun just before the end can finish after it. A window cannot be changed: revoke the rule and write another.",
		w.From, w.Until, w.TimeZone)
}

// ruleWindowCaveat: a plan a rule approved that a busy controller misses in one occurrence waits for the next, while the plan and the
// rule last (persistence-api §10.3.3); a plan a person started has one window and no next.
const ruleWindowCaveat = "a send begun just before the end can finish after it, and a busy controller can miss this occurrence, in which case the plan waits for the next while the plan and the rule last"

// ruleWindowNeeds is the API revision a rule create with this window needs, for the write's own check against the server it reaches.
func ruleWindowNeeds(w *apitypes.ApprovalRuleWindow) int {
	if w == nil {
		return 0
	}
	return ruleWindowRevision
}

// ruleWindowElsewhere is how a person sends a plan a rule approved by another route: nobody starts it, so its approval or the
// rule is revoked and a plan no rule approves is made.
func ruleWindowElsewhere(x *client.Context, approval, rule string) string {
	revoke := "revoke its approval (" + x.Command("approval revoke "+client.ShellWord(approval)+" --reason <text>") + ")"
	if rule == "" { // the approval could not be read, so the rule's name is not known
		revoke += " or the rule that approved it"
	} else {
		revoke += " or the rule (" + x.Command("rule revoke "+client.ShellWord(rule)+" --reason <text>") + ")"
	}
	return revoke + ", then make a plan that no rule approves with " + x.Command("apply")
}

// ruleWindowState says where a plan a windowed rule approved stands against the rule's window, which the server gives as the
// occurrence open now or the next to open, and what a person can do about it.
func ruleWindowState(x *client.Context, w *apitypes.PlanApplyWindow, approval, rule string) string {
	span := windowWords(w.From, w.Until)
	switch w.State {
	case apitypes.PlanApplyWindowStateBefore:
		return "The rule's window has not opened: the controller commits this plan only " + span + " (the window repeats every day). " +
			"Nobody starts a plan a rule approved. To send it another way, " + ruleWindowElsewhere(x, approval, rule) + "."
	case apitypes.PlanApplyWindowStateOpen:
		return "The rule's window is open: the controller commits this plan only " + span + "; " + ruleWindowCaveat + "."
	case apitypes.PlanApplyWindowStateClosed:
		return "The rule's next window, " + span + ", opens too late: this plan or the rule expires first, so it is not committed and will not be. " +
			"To send it, " + ruleWindowElsewhere(x, approval, rule) + ", or write a rule with another window and make a new plan."
	}
	return sf("The rule's window %s is in state %s, which this client does not know.", span, w.State)
}
