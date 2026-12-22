package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// notTerminal is an operation still not terminal when operation watch's --timeout ends: exit 5
// (decision T23 of #258).
type notTerminal struct{ error }

// interrupted is operation watch stopped by Ctrl-C: exit 130. The operation goes on.
type interrupted struct{ error }

// outcome is an operation's outcome lines (T23) and whether it ended well: completed or succeeded.
// last, the event that records the operation's end when read from the JSON pages, gives the server's time and a
// cancellation's cause, since a cancelled operation records neither result nor error. Only a
// completed apply-config with an applied release is reported as applied, and only an adoption as
// adopted.
func outcome(x *client.Context, o *apitypes.OperationBody, last *lastEvent) ([]string, bool) {
	stamp := ""
	if last != nil && last.At != nil {
		stamp = " at " + when(last.At.Local()) + " (server)"
	}
	plan, machine := "", ""
	if o.Subject != nil {
		plan, machine = or(o.Subject.Plan, ""), or(o.Subject.Machine, "")
	}
	state := strings.ToUpper(o.State[:min(1, len(o.State))]) + o.State[min(1, len(o.State)):]
	switch o.State {
	case "completed":
		var r struct {
			AppliedRelease string `json:"appliedRelease"`
			Observation    string `json:"observation"`
			AdoptionRecord string `json:"adoptionRecord"`
		}
		_ = remarshal(o.Result, &r)
		switch {
		case r.AppliedRelease != "":
			return []string{sf("Completed%s: applied %s, confirmed by observation %s.", stamp, r.AppliedRelease, or(&r.Observation, "none"))}, true
		case r.AdoptionRecord != "":
			return []string{sf("Completed%s: adopted; the adoption of plan %s records Applied from the node's own bytes. Nothing was sent to the machine.",
				stamp, plain(r.AdoptionRecord))}, true
		}
		return []string{sf("Completed%s, with no applied release recorded: %s", stamp, compact(o.Result))}, true
	case "succeeded":
		return []string{sf("Succeeded%s: %s", stamp, compact(o.Result))}, true
	case "failed", "rejected", "cancelled":
		var e struct {
			Cause    string `json:"cause"`
			Attempts *int   `json:"attempts"`
			Title    string `json:"title"`
			Detail   string `json:"detail"`
			Instance string `json:"instance"`
		}
		_ = remarshal(o.Error, &e)
		if e.Cause == "" && last != nil && last.Type == "operation-state" {
			var s struct{ To, Cause string }
			if json.Unmarshal(last.Data, &s) == nil && s.To == o.State {
				e.Cause = s.Cause
			}
		}
		// A failed publish or ingest operation records the problem that ended it. The client shows its title,
		// its detail when present and its instance (client-contracts.md §8.2), each escaped, and the cause
		// of an apply-config first.
		var parts []string
		for _, p := range []string{e.Cause, e.Title, e.Detail} {
			if p = plain(p); p != "" && !slices.Contains(parts, p) {
				parts = append(parts, p)
			}
		}
		cause := strings.Join(parts, ": ")
		if cause == "" {
			cause = "no cause in the operation; its machine timeline holds the entry that ended it"
		}
		if e.Instance != "" {
			cause += sf(" (instance %s)", e.Instance)
		}
		attempts := ""
		if e.Attempts != nil {
			attempts = sf(", after %d attempt%s", *e.Attempts, map[bool]string{false: "s"}[*e.Attempts == 1])
		}
		lines := []string{sf("%s%s: %s%s.", state, stamp, cause, attempts)}
		// A pair the table does not know has no next step (A10 item 3): no command is made up for it.
		if _, known := operationRow(o.Kind, o.State); known {
			if next := endNextStep(x, o.Kind, o.State, plan, machine); next != "" {
				lines = append(lines, next)
			}
		}
		return lines, false
	case "unresolved":
		return []string{unresolvedGuidance(o.Attempts)}, false
	}
	return []string{sf("Operation %s is %s.", o.Id, o.State)}, false
}

// endNextStep is the next safe step after an operation that ended without success, "" for a pair with none.
func endNextStep(x *client.Context, kind, state, plan, machine string) string {
	switch {
	case state == "cancelled":
		// plan show is no way on: a plan whose operation was cancelled before any attempt stays committed,
		// and plan show then points back at this operation. The operation holds the machine and neither the
		// release nor the operation of a new plan, so those two stay bare placeholders. The machine is the
		// server's text and stays one quoted word. This comes before the missing-plan fallback: the new
		// plan needs no plan to name.
		machineWord := "<machine>"
		if machine != "" {
			machineWord = client.ShellWord(machine)
		}
		return sf("Nothing more is sent for this plan. Create a new plan: %s", createWords(x, "<release>", machineWord, "<operation>"))
	case plan == "", machine == "" && state != "rejected":
		// Without a plan, or without the machine the last case names, there is no command to give: the
		// next step is the one the pair's table gives (A10), never a line that sends the reader back to the
		// operation they are reading.
		return operationNextStep(kind, state)
	case state == "rejected":
		return sf("The node refused the configuration as invalid, so it applied nothing. Review the plan's release before a new plan: %s", x.Command("plan show "+client.ShellWord(plan)))
	}
	return sf("Nothing more is sent for this plan. Read what the machine runs before a new plan: %s", x.Command("machine show "+client.ShellWord(machine)))
}

// remarshal decodes v, an API union held as a generated type, into out.
func remarshal(v, out any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

// eventLine is one event's line: the time this client received it (now), marked as such, its type
// and what its data says. An unknown type prints its data raw.
func eventLine(ev client.Event, now time.Time) string {
	stamp := "received " + now.Format("15:04:05")
	var d map[string]any
	dec := json.NewDecoder(bytes.NewReader(ev.Data))
	dec.UseNumber() // a number keeps its digits: float64 would round 9007199254740993
	_ = dec.Decode(&d)
	return sf("%s  %-20s  %s", stamp, plain(ev.Type), eventText(ev.Type, d, ev.Data))
}

// plain is text the server chose, escaped so that none reaches the terminal as itself
// (client-contracts.md §6 item 8).
func plain(s string) string { return client.Printable(s) }

// eventText says what an event's data holds, by its type; an unknown type's data prints raw.
func eventText(typ string, d map[string]any, raw json.RawMessage) string {
	if text, known := eventFields(typ, d); known {
		return text
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // a number keeps its digits: float64 would round 9007199254740993
	if dec.Decode(&v) != nil || dec.More() {
		return plain(string(raw))
	}
	return compact(v) // JSON escapes every control character
}

// field is d's member k as plain text, or "" when it is absent or null.
func field(d map[string]any, k string) string {
	if v, ok := d[k]; ok && v != nil {
		return plain(fmt.Sprint(v))
	}
	return ""
}

// fields joins the members of d that parts name, as label and member pairs, skipping the absent.
func fields(d map[string]any, parts ...string) string {
	var kept []string
	for i := 0; i+1 < len(parts); i += 2 {
		if v := field(d, parts[i+1]); v != "" {
			kept = append(kept, parts[i]+v)
		}
	}
	return strings.Join(kept, ", ")
}

// eventFields says what the data of an operation event of a plan's operation holds, by its type,
// which is also its machine timeline entry's kind; known is false for any other type.
func eventFields(typ string, d map[string]any) (text string, known bool) {
	join := func(parts ...string) string { return fields(d, parts...) }
	switch typ {
	case "commitment":
		return join("plan ", "plan", "approval ", "approval", "observation ", "observation", "controller ", "controller", "generation ", "generation"), true
	case "attempt":
		return join("attempt ", "number", "route ", "route", "transport deadline ", "transportDeadline", "controller ", "controller", "generation ", "generation"), true
	case "refusal":
		if s := hostRefusalText(d); s != "" {
			// The sentence stands where the server's cause did.
			return strings.Join(slices.DeleteFunc([]string{join("plan ", "plan"), s, join("observation ", "observation")}, func(p string) bool { return p == "" }), ", "), true
		}
		return join("plan ", "plan", "comparison ", "comparison", "cause ", "cause", "observation ", "observation"), true
	case "use-time-check":
		return join("result ", "result", "plan ", "plan", "controller ", "controller"), true
	case "response":
		return join("attempt ", "number", "class ", "class", "code ", "code"), true
	case "accounting":
		return join("attempt ", "attempt", "basis ", "basis", "class ", "class", "decided by ", "decidedBy", "role ", "role"), true
	case "classification":
		return join("outcome ", "outcome", "observation ", "observation", "controller ", "controller", "generation ", "generation"), true
	case "ownership-transition":
		return join("from ", "from", "to ", "to", "generation ", "generation", "reason ", "reason", "requested by ", "requestedBy"), true
	case "operation-state":
		return join("from ", "from", "to ", "to", "comparison ", "comparison", "cause ", "cause", "decided by ", "decidedBy"), true
	case "adoption":
		return join("plan ", "plan", "approval ", "approval", "observation ", "observation", "controller ", "controller"), true
	case "applied-change":
		return join("from ", "from", "to ", "to", "source ", "source"), true
	}
	return "", false
}
