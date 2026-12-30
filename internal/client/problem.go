package client

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// Problem is a refusal the server answered with a Bronzeward problem document (RFC 9457).
type Problem struct {
	Status int
	Doc    map[string]any
	Route  string
	Where  string
	// Context is the one that was asked, for the commands a next step names.
	Context *Context
	// Subject is the signed-in subject by the client's reading, "" for automation; Reading the
	// client's own reading of a token refused 401, and Cleared what an identity-revoked answer
	// cleared (§9.6).
	Subject, Reading, Cleared string
}

// Code is the problem code: the document's type without its URN prefix.
func (p *Problem) Code() string {
	t, _ := p.Doc["type"].(string)
	return strings.TrimPrefix(t, problemPrefix)
}

// Error shows title, code, detail when present and instance, never a request body
// (client-contracts.md §8.2, journeys §8), and what the operator can do for the codes a read meets.
// Each value the server or a token chose is printable (§6 item 4).
func (p *Problem) Error() string {
	s := fmt.Sprintf("%s: %s answered %d %s (%s)", p.Where, p.Route, p.Status, p.str("title"), printable(p.Code()))
	if d := p.str("detail"); d != "" {
		s += ": " + d
	}
	s += " (instance " + p.str("instance") + ")"
	switch p.Code() {
	case "unauthenticated":
		if p.Reading != "" {
			s += "\n" + printable(p.Reading)
		} else {
			s += "\nThe automation token was not accepted: it may be revoked, rotated or expired, a restored database may not have it, or a recovery of an earlier version ended it. The operator reissues it with the server-side command."
		}
	case "identity-revoked":
		s += "\nYour access was revoked or is denied by this installation; contact an admin."
		if p.Cleared != "" {
			s += " " + printable(p.Cleared)
		} else if p.Subject == "" {
			s += " The automation token file is left as it is."
		}
	case "forbidden":
		if p.Doc["humanOnly"] == true {
			s += "\nThis needs a person signed in, not an automation token."
		}
		// A plan member makes the detail the reason, not the roles (§9.6).
		if roles, ok := p.Doc["roles"].([]any); ok && p.Doc["plan"] == nil {
			s += "\nNeeds one of the roles " + printable(fmt.Sprint(roles)) + "."
		}
		// A credential with the route's role and without its permission: the member names the permission
		// (persistence-api.md §10.3), which the roles line cannot say.
		if perm, ok := p.Doc["permission"].(string); ok {
			s += "\nThis credential lacks the permission " + printable(perm) + " this route needs."
		}
		// A route that any one of several permissions opens names them in `permissions`.
		if perms, ok := p.Doc["permissions"].([]any); ok && len(perms) > 0 {
			names := make([]string, len(perms))
			for i, perm := range perms {
				names[i] = printable(fmt.Sprint(perm))
			}
			s += "\nThis credential lacks the permissions this route needs: any one of " + strings.Join(names, ", ") + "."
		}
		if p.Subject != "" {
			s += " You are signed in as " + printable(p.Subject) + "."
		}
		s += p.ruleLine()
	case "conflict":
		s += p.ruleLine()
	case "name-in-use":
		// The machine that holds the name is a member of the answer and not of its detail (client contracts A9 item 3).
		if m := p.str("machine"); m != "" {
			s += "\nThe name is held by machine " + m + "."
		}
	case "validation-failed":
		// The rule and where in the body: a path, position or name the server gives, never a value
		// (client-contracts.md §8.2; #347). The input and the server's message are what the page gives too
		// (compilation §8.3); a run of tabs and line breaks in the message reads as one space.
		var at []string
		for _, k := range []string{"rule", "input", "path", "paths", "position", "reference", "revision", "machine", "kind", "name", "profile", "fragment", "fragments", "message"} {
			if v, ok := p.Doc[k]; ok {
				s := fmt.Sprint(v)
				if k == "message" {
					s = oneLine.ReplaceAllString(s, " ")
				}
				at = append(at, k+" "+printable(s))
			}
		}
		// The two sources of a library-pin-conflict: each names the profile, adoption or fragment that
		// pins the revision.
		if srcs, ok := p.Doc["sources"].([]any); ok {
			var named []string
			for _, x := range srcs {
				m, _ := x.(map[string]any)
				for _, k := range []string{"profile", "adoption", "fragment"} {
					if v, ok := m[k]; ok {
						text := fmt.Sprintf("%s %v", k, v)
						if rev, ok := m["revision"]; ok {
							text += fmt.Sprintf(" at %v", rev)
						}
						named = append(named, text)
					}
				}
			}
			if len(named) > 0 {
				at = append(at, "sources "+printable(strings.Join(named, " and ")))
			}
		}
		if len(at) > 0 {
			s += "\nRefused: " + strings.Join(at, ", ") + "."
		}
		// The settings two fragments of a saved profile speak of (persistence-api.md §3.1.3), one a line.
		if set, ok := p.Doc["settings"].([]any); ok && p.str("rule") == "profile-overlap" {
			for _, x := range set {
				m, _ := x.(map[string]any)
				var names []string
				if of, ok := m["fragments"].([]any); ok {
					for _, n := range of {
						names = append(names, fmt.Sprint(n))
					}
				}
				s += "\n  " + printable(fmt.Sprintf("document %v, %v: %s", m["document"], m["pointer"], strings.Join(names, ", ")))
			}
		}
	case "recovery-mode-active":
		// A scope refusal names the machine and its scope state; without a scope it is the
		// process's own restriction (§8.2, §8.5 item 1; REC-03): before its entry a recovery start
		// serves only the entry, after it every act but plan creation, approval and unfreeze.
		if scope := p.str("scope"); scope != "" {
			s += fmt.Sprintf("\nRecovery mode: the scope of machine %s is %s.", p.str("machine"), scope)
		} else {
			s += "\nRecovery mode: the server was started for recovery: it refuses plan creation, approval and unfreeze, and before its recovery entry " +
				"every request but the entry. A restriction of the process, not of one scope: record the recovery entry first, then restart the server without the flag to end it."
		}
	}
	s += p.planLines()
	switch p.str("rule") {
	case "copy-hidden":
		s += "\n" + HiddenCopy
	case "already-hidden":
		s += "\nThe copy is already hidden; nothing changed."
	}
	next := libraryNext(p.Context, p.Route, p.Code(), p.Doc)
	// A refusal of a waiting change (persistence-api.md §3.7) is worded by the command that sent it, which reads the list:
	// the shared steps would tell of a published revision.
	if next == "" && !changesRoute.MatchString(p.Route) {
		next = SharedNext(p.Context, p.Code(), p.Doc)
	}
	if next != "" {
		s += "\nNext: " + next
	}
	return s
}

// changesRoute is a route of a cluster's waiting changes.
var changesRoute = regexp.MustCompile(`^[A-Z]+ /api/v1/clusters/[^/?]+/changes($|[/?])`)

// refusedPlanReasons say what a reason of a refused act (POST /approvals; persistence-api.md §9.2) means for its plan.
var refusedPlanReasons = map[string]string{
	"forbidden":            "you do not hold warden on its cluster",
	"not-found":            "it does not exist, or you cannot read it",
	"recovery-mode-active": "a recovery of this installation is in progress",
	"conflict":             "it can no longer be approved",
}

// planLines names each plan a refused act lists in its `plans` member (ginsys/bronzeward#1509), with its cluster and
// machine where the server names them, why it was refused and the state it reads as. Each value is escaped.
func (p *Problem) planLines() string {
	list, _ := p.Doc["plans"].([]any)
	var s string
	for _, x := range list {
		m, _ := x.(map[string]any)
		str := func(k string) string { v, _ := m[k].(string); return printable(v) }
		plan, reason := str("plan"), str("reason")
		if plan == "" || reason == "" {
			continue
		}
		s += "\nPlan " + plan
		if c := str("cluster"); c != "" {
			s += " of cluster " + c
		}
		if mc := str("machine"); mc != "" {
			s += " for machine " + mc
		}
		if why, ok := refusedPlanReasons[reason]; ok {
			s += ": " + why
		} else {
			s += ": refused (" + reason + ")"
		}
		if st := str("state"); st != "" {
			s += " (" + st + ")"
		}
		s += "."
	}
	return s
}

// HiddenCopy is what the operator is told wherever a hidden answer is shown or refused
// (persistence-api.md §3.2.1).
const HiddenCopy = "A warden hid this stored copy. The value is still stored: rotate it. To keep it out of new releases, import the machine again with its path marked."

// WithheldCause says why a plan's change is withheld, from the diff's own withheldReason
// (persistence-api.md §3.2.1, API revision 38). It is empty for a reason that is absent (an older
// server, or a plan stored before the field) or one this client does not know, and the caller then
// keeps its general words. A hidden diff is told by HiddenCopy, which the caller picks first. A
// plan bound to a drift record (a revert) is pending convergence because the machine drifted, not
// because its first apply is yet to converge, so it keeps the general words too.
func WithheldCause(d *apitypes.PlanDiff, driftBound bool) string {
	if d == nil || d.WithheldReason == nil {
		return ""
	}
	switch *d.WithheldReason {
	case apitypes.PlanDiffWithheldReasonHidden:
		return HiddenCopy
	case apitypes.PlanDiffWithheldReasonPendingConvergence:
		if driftBound {
			return ""
		}
		return "the machine still runs the configuration read from the node, so there is nothing to compare; later changes may be shown once its first apply has converged"
	case apitypes.PlanDiffWithheldReasonNoRedactedForm:
		return "one of the two releases has no redacted form, and nothing will make it readable"
	case apitypes.PlanDiffWithheldReasonUnpairable:
		return "one of the two configurations does not parse or holds an alias, and nothing will make it readable"
	}
	return ""
}

// oneLine is a run of the whitespace Talos wraps its errors in.
var oneLine = regexp.MustCompile(`[\t\n\r]+`)

// ruleLine names the rule the server refused by, when its answer carries one: a refusal that has
// two causes, such as the import base text's not-the-importer and import-not-reviewed, is told
// apart by it. The rule is a name the server chose, escaped like every part from the server.
func (p *Problem) ruleLine() string {
	if r := p.str("rule"); r != "" {
		return "\nRefused: rule " + r + "."
	}
	return ""
}

// Lines are the lines of the answer. Every part from the server is escaped when it is added, so a line
// feed in the text is one of the client's own.
func (p *Problem) Lines() []string { return strings.Split(p.Error(), "\n") }

func (p *Problem) str(k string) string { s, _ := p.Doc[k].(string); return printable(s) }

// Host is the server's host and port, as a trust failure names it.
func (x *Context) Host() string {
	if u, err := url.Parse(x.Server); err == nil {
		return u.Host
	}
	return x.Server
}
