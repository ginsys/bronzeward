package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// approveTogether approves several plans in one act (POST /approvals, API revision 44; ginsys/bronzeward#1509). The
// plans are named, or chosen with --cluster (the proposed plans of those clusters) or --all (those of every cluster
// where the person holds warden). Each plan is shown on standard error with its self-approval prediction and, for a
// revert, the overwrite line; one question decides the act, and only y or yes sends it. A plan whose change is hidden
// or withheld is left out with its reason, and the server's answer is all or none. With --start each approved plan's
// apply is then started, one request each, as plan apply does.
func (e *env) approveTogether(c *togetherChoice) (err error) {
	if e.noInput {
		return notConfirmed{errors.New("approve asks for your y, which --no-input forbids; nothing was sent")}
	}
	if c.start && e.output != "table" {
		return usageError{errors.New("approve --start prints lines and asks a question: -o json and -o yaml are not offered with it; nothing was sent")}
	}
	cl, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = joinStoredSave(err, cl.Save()) }()
	if err := serverRead(cl); err != nil {
		return err
	}
	// A window goes only to a server that serves it (client contracts §7 item 1), before any plan is approved.
	if c.start {
		if err := windowServed(cl, c.window); err != nil {
			return err
		}
	}
	var items []*togetherItem
	var sent []string
	var who string // who confirmed: the act and every start are sent as this principal
	// With a window the act needs revision 45 at its own preflight too, or plans could be approved for starts a server
	// instance below it would refuse.
	needs := 0
	if c.start {
		needs = needsWindow(c.window)
	}
	w := &client.Write{Method: "POST", Path: "/approvals", HumanOnly: true, Repeat: c.repeat, NeedsRevision: needs, Check: "plan list --state proposed",
		Read: func(cl *client.Client) (string, error) {
			var seen []string
			for _, id := range sent {
				var now apitypes.PlanBody
				if err := getJSON(cl, "/plans/"+url.PathEscape(id), &now); err != nil {
					return "", err
				}
				seen = append(seen, sf("%s is %s, approval %s", now.Id, now.State, or(now.Approval, "none")))
			}
			return "GET /api/v1/plans shows " + strings.Join(seen, "; "), nil
		}}
	confirm := func(cl *client.Client) error {
		startMoves := cl.EpochMoves()
		ids, err := e.togetherPlans(cl, c)
		if err != nil {
			return err
		}
		if items, err = e.togetherRead(cl, ids, c.repeat != nil); err != nil {
			return err
		}
		if err := e.togetherShow(cl, items); err != nil {
			return notConfirmed{fmt.Errorf("showing the plans: %w; nothing was sent", err)}
		}
		if c.window != nil {
			if err := tf(e.err, "%s\n", togetherWindowNote(c.window, items)); err != nil {
				return notConfirmed{fmt.Errorf("showing the window: %w; nothing was sent", err)}
			}
		}
		// After the last read the act is built on, so that a restore between any two of them is caught: the act is
		// then sent under the epoch every plan was read under.
		if cl.EpochMoves() != startMoves {
			return notConfirmed{errors.New("the epoch changed while the plans were read; nothing was sent. Run approve again")}
		}
		sent = togetherSending(items)
		if len(sent) == 0 {
			return notConfirmed{errors.New("no plan can be approved in this act; nothing was sent")}
		}
		if len(sent) > maxApprovedTogether {
			return usageError{fmt.Errorf("%d plans are listed and one act approves at most %d: name the plans, or choose fewer clusters with --cluster; nothing was sent", len(sent), maxApprovedTogether)}
		}
		body, err := json.Marshal(map[string][]string{"plans": sent})
		if err != nil {
			return err
		}
		// The line that repeats this act names the plans it sent: the proposed plans --cluster or --all chose are
		// approved once the act committed, so choosing them again would find none. It carries --together, so an act
		// of one plan keeps its route: one plan alone is the single-plan command's.
		if e.typed != nil {
			again := *e.typed
			again.words = slices.Clone(e.typed.words)
			again.drop("cluster", "all", "together")
			again.putWindow(c.window)
			again.place(sent...)
			again.words = append(again.words, word{"together", []string{"--together"}})
			w.Command = again.args(cl.Context.Name)
		}
		w.Body = body
		w.ReadsFrom(cl)
		who, err = e.confirmAs(cl, sf("Answering y records your approval of %s as you, in one act. Approve %s?", plural(len(sent), "this plan", sf("these %d plans", len(sent))), plural(len(sent), "it", "them")))
		w.SentAs(who)
		return err
	}
	say := func(_ *client.Client, r *client.Response) ([]string, error) {
		var a apitypes.ApprovedTogetherBody
		if err := json.Unmarshal(r.Body, &a); err != nil || e.output != "table" {
			return nil, err
		}
		lines := []string{sf("Approved %d %s in one act (%s).", len(a.Approvals), plural(len(a.Approvals), "plan", "plans"), a.Act)}
		for _, ap := range a.Approvals {
			line := sf("%s: approval %s. Recorded self-approval reasons: %s.", ap.Plan, ap.Id, orList(ap.SelfApproval.Reasons))
			if ap.UnseenOverwrite {
				line += " It overwrites the drifted configuration, which no reviewer has seen."
			}
			lines = append(lines, line)
		}
		if !c.start {
			lines = append(lines, "Nothing is sent until a warden starts each apply: "+e.next("plan apply <plan>")+", or approve --start.")
		}
		return lines, nil
	}
	if err := e.writeWith(cl, confirm, w, say); err != nil {
		return err
	}
	if !c.start {
		return nil
	}
	return e.togetherStart(cl, items, sent, who, c.window)
}

// maxApprovedTogether is the most plans one act approves; the server refuses a longer list (persistence-api.md T5k).
const maxApprovedTogether = 200

// togetherChoice is what the command line asked for.
type togetherChoice struct {
	plans    []string
	clusters string
	all      bool
	start    bool
	window   *apitypes.ApplyWindowInput // the window every start gets (ginsys/bronzeward#1514); nil starts each apply now
	repeat   *client.Repeat
}

// togetherItem is one plan of the act: what was read of it, and why it is left out (empty when it is sent).
type togetherItem struct {
	plan apitypes.PlanBody
	why  string
}

func (it *togetherItem) send() bool { return it.why == "" }

// togetherPlans is the plans the act is asked about: the ones named, or the proposed plans of the chosen clusters
// where the person holds warden.
func (e *env) togetherPlans(cl *client.Client, c *togetherChoice) ([]string, error) {
	if len(c.plans) > 0 {
		// A plan named twice is one plan: the route takes distinct identifiers, and the limit counts plans.
		var named []string
		for _, id := range c.plans {
			if !slices.Contains(named, id) {
				named = append(named, id)
			}
		}
		return named, nil
	}
	var id apitypes.IdentityBody
	if err := getJSON(cl, "/identity", &id); err != nil {
		return nil, err
	}
	clusterItems, _, _, err := cl.ListBound("/clusters?limit=500")
	if err != nil {
		return nil, err
	}
	clusters, err := decode[apitypes.ClusterBody](cl, clusterItems...)
	if err != nil {
		return nil, err
	}
	// A warden or admin installation-wide holds the role on every cluster; otherwise only on the clusters a grant names.
	held := map[string]bool{}
	for _, r := range id.Roles {
		if r == "warden" || r == "admin" {
			for _, k := range clusters {
				held[k.Id] = true
			}
		}
	}
	for _, g := range id.ClusterRoles {
		for _, r := range g.Roles {
			if r == "warden" || r == "admin" {
				held[g.Cluster] = true
			}
		}
	}
	want := map[string]bool{}
	if !c.all {
		for _, ref := range strings.Split(c.clusters, ",") {
			ref = strings.TrimSpace(ref)
			var found []string
			for _, k := range clusters {
				if k.Id == ref || k.Name == ref {
					found = append(found, k.Id)
				}
			}
			if len(found) != 1 {
				return nil, usageError{fmt.Errorf("--cluster %s: no readable cluster has that name or ID; nothing was sent", client.Printable(ref))}
			}
			if !held[found[0]] {
				return nil, usageError{fmt.Errorf("--cluster %s: you do not hold warden on it; nothing was sent", client.Printable(ref))}
			}
			want[found[0]] = true
		}
	}
	planItems, _, _, err := cl.ListBound("/plans?state=proposed&limit=500")
	if err != nil {
		return nil, err
	}
	plans, err := decode[apitypes.PlanBody](cl, planItems...)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, p := range plans {
		if held[p.Cluster] && (c.all || want[p.Cluster]) {
			ids = append(ids, p.Id)
		}
	}
	if len(ids) == 0 {
		return nil, notConfirmed{errors.New("there is no proposed plan on a cluster you may approve for; nothing was sent")}
	}
	return ids, nil
}

// togetherRead reads each plan and leaves out one an approval must not take unseen: a change that is hidden or
// withheld. A plan that is no longer proposed is left out too, with its state, except in a repeat of an act whose
// answer was lost: its plans are sent as they were named, and the server answers from its record under the key, or
// refuses a list that is not the one the key was used for.
func (e *env) togetherRead(cl *client.Client, ids []string, repeat bool) ([]*togetherItem, error) {
	var items []*togetherItem
	for _, id := range ids {
		it := &togetherItem{}
		if err := getJSON(cl, "/plans/"+url.PathEscape(id), &it.plan); err != nil {
			return nil, err
		}
		p := &it.plan
		d := p.Evidence.Diff
		switch {
		case p.State != "proposed" && !repeat:
			it.why = "it is " + p.State + ", and only a proposed plan is approved"
		case d != nil && d.Hidden != nil && *d.Hidden:
			it.why = "its change is hidden: " + client.HiddenCopy
		case d != nil && d.Withheld:
			if cause := client.WithheldCause(d, p.DriftRecord != nil); cause != "" {
				it.why = "its change cannot be shown: " + cause
			} else {
				it.why = "its change cannot be shown: the configuration could not be redacted, or the machine holds a configuration other than the one Bronzeward last applied"
			}
		}
		items = append(items, it)
	}
	return items, nil
}

// togetherSending is the plans this act sends, in the order they were given.
func togetherSending(items []*togetherItem) []string {
	var ids []string
	for _, it := range items {
		if it.send() {
			ids = append(ids, it.plan.Id)
		}
	}
	return ids
}

// togetherShow prints each plan on standard error: its display, the self-approval prediction and the overwrite line,
// or the reason it is left out. Standard output stays empty until the act is answered.
func (e *env) togetherShow(cl *client.Client, items []*togetherItem) error {
	tw := tabwriter.NewWriter(e.err, 0, 0, 2, ' ', tabwriter.StripEscape)
	var first error
	keep := func(err error) {
		if err != nil && first == nil {
			first = err
		}
	}
	for _, it := range items {
		p := &it.plan
		if !it.send() {
			keep(tf(tw, "Left out\t%s (machine %s): %s.\n", p.Id, p.Machine, it.why))
			keep(tw.Flush())
			continue
		}
		view := e.planView(cl, p)
		view = view[:len(view)-1] // its one state line points at the single approve command
		printLines(tw, view)
		keep(tw.Flush())
		printLines(tw, e.predict(cl, p))
		if p.Operation == "apply-config" && p.DriftRecord != nil {
			keep(tf(tw, "Overwrites\tthe drifted configuration of drift record %d, which no reviewer has seen.\n", *p.DriftRecord))
			fmt.Fprintln(tw, "\tApproving records that you approve overwriting it.")
		}
		keep(tw.Flush())
	}
	return first
}

// togetherWindowNote is windowNote for an act, which says the window covers the apply-config plans only when the act
// holds an adoption: an adoption sends nothing, so it has no start and no window.
func togetherWindowNote(win *apitypes.ApplyWindowInput, items []*togetherItem) string {
	note := windowNote(win)
	for _, it := range items {
		if it.plan.Operation != "apply-config" {
			return strings.Replace(note, "Window: the controller commits the plan only", "Window: the controller commits each apply-config plan only", 1) +
				" A plan to adopt sends nothing, so it has no start and this window does not apply to it."
		}
	}
	return note
}

// togetherStart starts the apply of each plan the act approved, as plan apply does, one request each under the epoch
// of the act's answer, and carries on past a refusal; the error is every refusal. An adoption has no apply to start.
func (e *env) togetherStart(cl *client.Client, items []*togetherItem, approved []string, who string, win *apitypes.ApplyWindowInput) error {
	body, err := startBody(win)
	if err != nil {
		return fmt.Errorf("the window cannot be written as a request: %w; no apply was started, and the approvals stand", err)
	}
	epoch, moves := cl.Context.LastEpoch, cl.EpochMoves()
	var errs []error
	for _, it := range items {
		p := &it.plan
		if !slices.Contains(approved, p.Id) {
			continue
		}
		if p.Operation != "apply-config" {
			tf(e.out, "%s: an adoption sends nothing, so it has no apply to start.\n", p.Id)
			continue
		}
		if err := e.applyWrite(cl, p.Id, "apply-starts", "plan apply", who, epoch, moves, body, win, func([]byte) error { return nil }); err != nil {
			// A block of unknown outcome carries its own repeat command, and text added to it would flatten the block.
			var u *client.Unknown
			if errors.As(err, &u) {
				errs = append(errs, fmt.Errorf("%s: %w", p.Id, err))
			} else {
				// The command it names carries the window, or it would start the plan at once.
				errs = append(errs, fmt.Errorf("%s: %w; its approval stands, start it with %s", p.Id, err, planApplyAgain(cl.Context, p.Id, win)))
			}
			continue
		}
		if win == nil {
			tf(e.out, "%s: apply started.\n", p.Id)
		} else {
			tf(e.out, "%s: apply started; the controller commits it only %s.\n", p.Id, windowWords(win.From, win.Until))
		}
	}
	return errors.Join(errs...)
}

// plural is one for a count of one and many otherwise.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
