package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// These are #258's plan commands (ginsys/bronzeward#352): plan create (decision T19), the plan
// display that plan create, plan show and approve print (T20), and plan cancel (T22).

func (e *env) planCmd(args []string) error {
	if v, rest, err := e.verb("plan", args, verbsOf("plan")...); err != nil {
		return err
	} else if v == "create" {
		return e.planCreate(rest)
	} else if v == "cancel" {
		return e.planCancel(rest)
	} else if v == "apply" {
		return e.planApply(rest)
	}
	var l listing
	var state, machine, cluster string
	f := map[string]*string{"state": &state, "machine": &machine}
	v, pos, err := e.noun("plan", args, &l, withCluster(&cluster, filters(f)))
	if err != nil {
		return err
	}
	if v == "list" {
		if err := clusterNeedsMachine(machine, cluster); err != nil {
			return err
		}
		return listResolved(e, l, machineFilter(machine, cluster, "/plans", values(f)), nil, nil,
			func(c *client.Client, ps []apitypes.PlanBody) {
				e.titlePlans(c, ps...)
				for _, p := range ps {
					e.titleRefs(c, "release", p.Release)
				}
			},
			"PLAN\tTITLE\tSTATE\tMACHINE\tOPERATION\tRELEASE\tEXPIRES", "", func(w *tabwriter.Writer, p *apitypes.PlanBody) {
				tf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", p.Id, e.titleCell("plan", p.Id), p.State, p.Machine, p.Operation, e.ref("release", p.Release), when(p.ExpiresAt))
			})
	}
	var lines []string
	return showThen(e, "/plans/"+url.PathEscape(pos[0]), func(c *client.Client, r *client.Response, p *apitypes.PlanBody) error {
		if e.output != "table" {
			return nil
		}
		var change string
		if lines, change = e.planSnapshot(c, r, p); change != "" {
			return fmt.Errorf("%s while the plan was read; nothing is shown. Read it again with: %s", change, e.next("plan show "+client.ShellWord(p.Id)))
		}
		if t := e.titleOf("plan", p.Id); t != "" {
			lines = slices.Insert(lines, 1, sf("  Title\t%s", t))
		}
		return nil
	}, func(w *tabwriter.Writer, _ *apitypes.PlanBody) { printLines(w, lines) })
}

// planSnapshot is planView of the plan answer r, or no lines and the epoch change when one falls
// between that answer and the view's last read: the view's reads then come from different
// snapshots, and its sentences could describe a state that never existed (client-contracts.md
// section 8.5). The plan answer's own epoch is compared, and so is the count of moves since that
// answer, the GET /server it called for included, so that an epoch changed and changed back is
// seen too. The title's reads are part of that snapshot, and come after the view, whose own read of
// the machine the title reuses.
func (e *env) planSnapshot(c *client.Client, r *client.Response, p *apitypes.PlanBody) ([]string, string) {
	return snapshot(c, r, func() []string {
		lines := e.planView(c, p)
		e.titlePlans(c, *p)
		return lines
	})
}

// snapshot is planSnapshot for any lines that read builds from the answer r and further reads.
func snapshot(c *client.Client, r *client.Response, read func() []string) ([]string, string) {
	first := r.Header.Get("Bronzeward-Epoch")
	lines := read()
	now := c.Context.LastEpoch
	switch {
	case first != "" && now != first:
		return nil, sf("the epoch changed from %s to %s", first, now)
	case c.EpochMoves() != r.Moves:
		return nil, sf("the epoch changed from %s and changed back", first)
	}
	return lines, ""
}

func printLines(w *tabwriter.Writer, lines []string) {
	for _, l := range lines {
		fmt.Fprintln(w, l)
	}
}

// seconds is a duration flag sent as whole seconds, and whether it was given.
type seconds struct{ n *int }

func (s *seconds) String() string { return "" }
func (s *seconds) Set(v string) error {
	d, err := time.ParseDuration(v)
	if err != nil || d < time.Second || d%time.Second != 0 {
		return fmt.Errorf("give a duration of whole seconds, at least 1s, such as 90s or 24h")
	}
	n := int(d / time.Second)
	s.n = &n
	return nil
}

// planCreate creates a plan (T19; POST /plans, publisher, no If-Match). An omitted value is left out
// of the body, so the server's configured default applies; --mode defaults to no-reboot for an
// apply-config plan. An adopt plan given a mode, a deadline or an attempt limit is refused before
// sending. The answer is shown through planView. A refusal names its next step, which it does not
// take.
func (e *env) planCreate(args []string) error { return e.planCreateWith("plan create", args, nil) }

// planOpts is what a composite adds to plan create: the lines extra gives for the created plan, the
// input a repeat gives where the composite resolved what the operator typed, and the epoch of the
// reads that built the request, which the write is bound to (§8.5). A nil bind leaves the write
// unbound, as plan create is.
type planOpts struct {
	extra func(*client.Client, *apitypes.PlanBody) []string
	bind  *epochBind
}

// epochBind is the epoch a read showed and the client's move count as that answer left it.
type epochBind struct {
	epoch string
	moves int
}

// boundTo is the bind of the answer r: its own epoch header, as a refresh can have moved the
// client's last epoch past it already, and its move count.
func boundTo(c *client.Client, r *client.Response) *epochBind {
	epoch := r.Header.Get("Bronzeward-Epoch")
	if epoch == "" {
		epoch = c.Context.LastEpoch
	}
	return &epochBind{epoch: epoch, moves: r.Moves}
}

// planRequest is a parsed and checked plan create: nothing has been read or sent for it.
type planRequest struct {
	in        apitypes.PlanInput
	operation string
	rp        *client.Repeat
	cluster   string // narrows a machine given by name
}

// planCreateWith is plan create, its table followed by the lines extra gives for the created plan;
// drift adopt adds its own. The flags are parsed before the client opens, as they can name the
// context.
func (e *env) planCreateWith(name string, args []string, extra func(*client.Client, *apitypes.PlanBody) []string) (err error) {
	req, err := e.planParse(name, args)
	if err != nil {
		return err
	}
	if err := repeatByID(req.in.Machine, req.rp); err != nil {
		return err
	}
	c, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, c.Save()) }()
	opts := planOpts{extra: extra}
	id, at, err := machineForWrite(c, req.in.Machine, req.cluster)
	if err != nil {
		return err
	}
	if id != req.in.Machine {
		// A name: the plan is bound to the epoch of the machine list, and a repeat is told the identifier.
		opts.bind = &at
		e.typed.identify(id, req.in.Machine)
	}
	req.in.Machine = id
	return e.planCreateOn(c, req, opts)
}

// planParse reads and checks plan create's flags.
func (e *env) planParse(name string, args []string) (*planRequest, error) {
	var in apitypes.PlanInput
	var operation, cluster string
	var expires, age, validity, transport, verification seconds
	var mode, attempts given
	var rf repeatFlags
	if _, err := e.parse(name, args, 0, func(fs *flag.FlagSet) {
		fs.StringVar(&in.ReleaseId, "release", "", "")
		fs.StringVar(&in.Machine, "machine", "", "")
		fs.StringVar(&cluster, "cluster", "", "")
		fs.StringVar(&operation, "operation", "", "")
		fs.Var(&mode, "mode", "")
		fs.Var(&expires, "expires-in", "")
		fs.Var(&age, "max-observation-age", "")
		fs.Var(&validity, "check-validity", "")
		fs.Var(&transport, "transport-deadline", "")
		fs.Var(&verification, "verification-deadline", "")
		fs.Var(&attempts, "max-attempts", "")
		rf.flags(fs)
	}); err != nil {
		return nil, err
	}
	in.Operation = apitypes.PlanInputOperation(operation)
	switch {
	case in.ReleaseId == "" || in.Machine == "":
		return nil, usageError{errors.New("plan create needs --release and --machine")}
	case !in.Operation.Valid():
		return nil, usageError{errors.New("--operation: give apply-config or adopt")}
	case in.Operation == apitypes.PlanInputOperationAdopt && (mode.set || transport.n != nil || verification.n != nil || attempts.set):
		return nil, usageError{errors.New("an adopt plan takes no --mode, --transport-deadline, --verification-deadline or --max-attempts; nothing was sent")}
	case in.Operation == apitypes.PlanInputOperationApplyConfig:
		m := apitypes.PlanInputModeNoReboot
		if mode.set && apitypes.PlanInputMode(mode.v) != m {
			return nil, usageError{errors.New("--mode: an apply-config plan takes no-reboot, its only mode")}
		}
		in.Mode = &m
	}
	if attempts.set {
		n, err := strconv.Atoi(attempts.v)
		if err != nil || n < 1 {
			return nil, usageError{errors.New("--max-attempts: give a whole number, at least 1")}
		}
		in.MaxAttempts = &n
	}
	in.ExpiresInSeconds, in.MaxObservationAgeSeconds, in.CheckValiditySeconds = expires.n, age.n, validity.n
	in.TransportDeadlineSeconds, in.VerificationDeadlineSeconds = transport.n, verification.n
	rp, err := rf.repeat(false)
	if err != nil {
		return nil, err
	}
	return &planRequest{in: in, operation: operation, rp: rp, cluster: cluster}, nil
}

// planCreateOn sends a parsed plan create on a client already open, which the caller saves. A
// composite that read on the client passes the bind of the read the request was built from.
func (e *env) planCreateOn(c *client.Client, req *planRequest, opts planOpts) error {
	extra, in, operation := opts.extra, req.in, req.operation
	body, _ := json.Marshal(in)
	// The write layer escapes each line of its answer whole, tabs included, so the plan view, whose
	// cells planView escaped, is printed here, after the write, in its columns.
	var view []string
	send := &client.Write{Method: http.MethodPost, Path: "/plans", Body: body, Repeat: req.rp,
		Check: "plan list --machine " + client.ShellWord(in.Machine),
		Read: func(c *client.Client) (string, error) {
			return find(c, "/plans?"+url.Values{"machine": {in.Machine}}.Encode(), "proposed plan for this release and operation", func(p apitypes.PlanBody) string {
				same := p.Release == in.ReleaseId && p.Operation == operation && p.State == "proposed"
				return map[bool]string{true: "the proposed plan " + p.Id + " for this release and operation"}[same]
			})
		}}
	if opts.bind != nil {
		send.ReadsAt(opts.bind.epoch, opts.bind.moves)
	}
	err := e.writeWith(c, nil, send, func(c *client.Client, r *client.Response) ([]string, error) {
		var p apitypes.PlanBody
		if err := json.Unmarshal(r.Body, &p); err != nil || e.output != "table" {
			return nil, err
		}
		var change string
		// The extra lines read further, so they belong to the snapshot the epoch checks cover.
		if view, change = snapshot(c, r, func() []string {
			v := e.planView(c, &p)
			if extra != nil {
				v = append(v, extra(c, &p)...)
			}
			return v
		}); change != "" {
			// The plan was created, which stands; only the view of it is not shown.
			view = []string{sf("Plan %s was created for machine %s, operation %s.", p.Id, p.Machine, p.Operation),
				sf("  %s while the plan was read, so it is not shown. Read it again with: ", change) + e.next("plan show "+client.ShellWord(p.Id))}
		}
		return nil, nil
	})
	if next := createRefusalNext(c.Context, err, in.ReleaseId, in.Machine); next != "" && !errors.As(err, new(*client.Unknown)) {
		return fmt.Errorf("%w\n%s", err, next)
	}
	if view == nil {
		return err
	}
	// The plan was created: its view shows even when saving the context failed after the answer.
	w, flush := e.newTable()
	printLines(w, view)
	return errors.Join(flush(), err)
}

// createRefusalNext is the next step T19 names for plan creation's conflicts (internal/api/plans.go):
// a release that is not the machine's Desired, a machine with no Applied, a machine with no assignment
// at all, and an assignment moved since publication. It is "" for any other answer.
func createRefusalNext(x *client.Context, err error, release, machine string) string {
	var p *client.Problem
	if !errors.As(err, &p) || p.Code() != "conflict" {
		return ""
	}
	detail, _ := p.Doc["detail"].(string)
	switch {
	case strings.Contains(detail, "is for the machine's Desired release"):
		if d, _ := p.Doc["desired"].(string); d != "" {
			return "Plan the machine's Desired release instead: " + createLine(x, d, machine, "apply-config")
		}
		return "The machine has no Desired release: publish a release that covers it first."
	case strings.Contains(detail, "has no Applied configuration"):
		return "Adopt the machine with an adopt plan, which records what the machine runs as its starting point and sends nothing: " + createLine(x, release, machine, "adopt")
	case strings.Contains(detail, "the machine has no assignment"):
		return "Add an assignment for the machine to a draft, one that selects nothing is enough: " +
			x.Command("assignment set "+client.ShellWord(machine)+" --draft <draft> --none") + ". Publish that draft, then plan the release it makes."
	case strings.Contains(detail, "assignment has moved since the release was compiled"):
		return "Publish a release from the machine's current assignment, then plan that release. The assignment's history: " +
			x.Command("machine timeline "+client.ShellWord(machine))
	}
	return ""
}

// createLine is the plan create command for release, machine and operation; the client never
// sends it by itself.
func createLine(x *client.Context, release, machine, operation string) string {
	return createWords(x, client.ShellWord(release), client.ShellWord(machine), client.ShellWord(operation))
}

// createWords is the plan create command from three shell words that are already quoted. A caller that
// has no value for a flag passes a bare placeholder such as <release>; a value the server chose is passed
// through client.ShellWord, as createLine does.
func createWords(x *client.Context, release, machine, operation string) string {
	return x.Command("plan create --release " + release + " --machine " + machine + " --operation " + operation)
}

// planView is T20's plan display: every PlanBody field, the machine and cluster reads, the
// evidence, the expiry with the time left by this client's clock, and the state lines. A read it
// cannot make is named in its line, never guessed.
func (e *env) planView(c *client.Client, p *apitypes.PlanBody) []string {
	e.preload(c, p.CreatedBy.Principal)
	var m apitypes.MachineBody
	mErr := getJSON(c, "/machines/"+url.PathEscape(p.Machine), &m)
	if e.output == "table" {
		// The plan's title names this machine: it is read once for the command, whether the read answered
		// or failed (client contracts A8 rule 2).
		var held *apitypes.MachineBody
		if mErr == nil {
			held = &m
		}
		e.holdBody(titlePath("machines", p.Machine), held)
		e.holdBody(titlePath("plans", p.Id), p)
	}
	// The releases and the operation the plan names are shown with their titles (ginsys/bronzeward#1017).
	e.titleRefs(c, "release", p.Release, or(p.DesiredRelease, ""), or(m.Desired, ""))
	if d := p.Evidence.Diff; d != nil {
		e.titleRefs(c, "release", d.From, d.To)
	}
	e.titleRefs(c, "operation", or(p.CommittedOperation, ""))
	var cl apitypes.ClusterBody
	var cluster string
	if err := getJSON(c, "/clusters/"+url.PathEscape(p.Cluster), &cl); err != nil {
		cluster = sf("%s (unread: %v)", p.Cluster, err)
	} else {
		cluster = sf("%s (%s)", p.Cluster, cl.Name)
	}
	// The sign is the unrounded time's: a plan with 20 seconds left is not expired, though the
	// minutes shown round to 0.
	until := time.Until(p.ExpiresAt)
	expiry := sf("expires %s (in %s by this client's clock)", when(p.ExpiresAt), until.Round(time.Minute))
	if until <= 0 {
		expiry = sf("expired %s (%s ago by this client's clock)", when(p.ExpiresAt), (-until).Round(time.Minute))
	}
	endpoint, desired := "endpoint unread", sf("unread: %v", mErr)
	if mErr == nil {
		endpoint, desired = pr(m.TalosEndpoint), pr(or(e.refp("release", m.Desired), "none"))
	}
	// The assignment revision with its number, where the read answers; its identifier alone where it does not.
	assignment := p.AssignmentRevision
	var ar apitypes.AssignmentRevisionBody
	if getJSON(c, "/assignment-revisions/"+url.PathEscape(p.AssignmentRevision), &ar) == nil {
		assignment = numbered(assignment, &ar.Number)
	}
	what := sf(", mode %s", or(p.Mode, "none"))
	if p.Operation == "adopt" {
		what = ": records Applied from the node's own bytes and sends nothing to the machine"
	}
	// Every cell is escaped as it is built (sf, pr), so the tabs that separate the columns are the
	// only control characters in these lines.
	lines := []string{
		sf("Plan %s\t%s\t", p.Id, p.State) + expiry,
		sf("  Machine\t%s  ", p.Machine) + endpoint + "\tcluster " + cluster + sf(", route %s", p.Route),
		sf("  Operation\t%s", p.Operation) + what,
		sf("  Release\t%s\tmachine Desired: %s at plan creation, ", e.ref("release", p.Release), or(e.refp("release", p.DesiredRelease), "none")) + desired + " now",
		sf("  Assignment\t%s\tbaseline revision %s, drift record %s", assignment, orInt(p.BaselineRevision, "none"), orInt(p.DriftRecord, "none")),
		sf("  Limits\ttransport %s, verification %s, observation age %ds, check validity %ds, attempts %s, rollout %d",
			secs(p.TransportDeadlineSeconds), secs(p.VerificationDeadlineSeconds), p.MaxObservationAgeSeconds, p.CheckValiditySeconds,
			orInt(p.MaxAttempts, "-"), p.RolloutLimit),
		sf("  Created by\t%s (%s)\tepoch %s, %s, plan revision %d, timeline revision %d", e.who(p.CreatedBy.Principal), p.CreatedBy.Role,
			p.Epoch, when(p.CreatedAt), p.Revision, p.TimelineRevision),
		sf("  Approval\t%s\tpolicy %s, committed operation %s", or(p.Approval, "none"), p.ApprovalPolicy, or(e.refp("operation", p.CommittedOperation), "none")),
	}
	ev := p.Evidence
	val := ev.Validation
	lines = append(lines, "Evidence", sf("  Validation\t%s at %s (contract %s, machinery %s, Kubernetes %s, %s)", val.Result, val.At,
		val.Contract, val.MachineryVersion, val.KubernetesVersion, val.PlatformMode))
	if ev.DryRun.Available {
		lines = append(lines, "  Dry run\tavailable")
	} else {
		lines = append(lines, "  Dry run\tnot available: "+pr(ev.DryRun.Reason))
	}
	if b := ev.Baseline; b != nil {
		pending := "no: the release's compiled configuration is byte-identical to the node's"
		switch {
		case b.FormOnly:
			pending = "yes, in form only (comments and encoding): the release's compiled configuration has the same documents, keys and values as the configuration Bronzeward adopted from the machine. The first apply sends the release's text, without the comments of the adopted configuration"
		case b.PendingConvergence:
			pending = "yes: the release's compiled configuration differs from the node's, which the adoption records; a later apply-config plan withholds its diff"
		}
		lines = append(lines, "  Baseline\timport base "+pr(b.ImportBaseRevision)+", the node's own bytes", "  Release not applied yet\t"+pending)
	}
	switch d := ev.Diff; {
	case d == nil:
	case d.Withheld:
		why := "the change cannot be shown"
		if d.Hidden != nil && *d.Hidden {
			why = client.HiddenCopy
		} else if cause := client.WithheldCause(d, p.DriftRecord != nil); cause != "" {
			why += ": " + cause
		}
		lines = append(lines, sf("  Diff\tDiff withheld: %s (%s -> %s)", why, e.ref("release", d.From), e.ref("release", d.To)))
	case d.Unified == "":
		lines = append(lines, sf("  Diff\tNo differences in the redacted configurations (%s -> %s)", e.ref("release", d.From), e.ref("release", d.To)))
		if d.FromFormOnly {
			lines = append(lines, commentsLine)
		}
	default:
		lines = append(lines, sf("  Diff\tChanges shown below: the whole redacted configuration, %s -> %s", e.ref("release", d.From), e.ref("release", d.To)))
		if d.FromFormOnly {
			lines = append(lines, commentsLine)
		}
		for _, l := range strings.Split(strings.TrimSuffix(d.Unified, "\n"), "\n") {
			lines = append(lines, "    "+client.Printable(l))
		}
	}
	return append(lines, e.stateLines(c, p, m, mErr)...)
}

// stateLines say what a plan's state means and what can be done next (T20). An approved plan's
// approval is read for its epoch; an uncommitted one is checked against the machine and its
// assignment, a prediction the controller's commitment settles.
func (e *env) stateLines(c *client.Client, p *apitypes.PlanBody, m apitypes.MachineBody, mErr error) []string {
	again := "Create a new plan: " + createLine(c.Context, p.Release, p.Machine, p.Operation)
	switch p.State {
	case "proposed":
		then := ""
		if p.Operation == "apply-config" {
			then = ", then starts the apply"
		}
		return []string{"It is not approved and nothing runs until a warden approves" + then + ": " + e.next("approve "+client.ShellWord(p.Id))}
	case "committed":
		op := or(p.CommittedOperation, "?")
		return []string{sf("Committed: operation %s. Follow it with: ", e.ref("operation", op)) + e.next("operation watch "+client.ShellWord(op))}
	case "expired":
		return []string{"Expired: it can no longer be approved or committed. " + again}
	case "revoked":
		return []string{"Revoked: its approval, the approving identity or the rule that approved it ended, so it cannot be committed. " + again}
	case "cancelled":
		return []string{"Cancelled: it cannot be committed. " + again}
	case "approved":
	default:
		return []string{sf("State %s: this client does not know it.", p.State)}
	}
	// Each read stands on its own: one that fails is named, and the others still give their lines.
	var lines []string
	var a apitypes.ApprovalBody
	if p.Approval == nil {
		lines = append(lines, "Approved, but the plan names no approval.")
	} else if err := getJSON(c, "/approvals/"+url.PathEscape(*p.Approval), &a); err != nil {
		lines = append(lines, sf("Approved by %s, which cannot be read: %v", *p.Approval, err))
		if p.ApplyWindow != nil {
			// The plan's own answer carries the rule's window, only the rule's name is unread. But a plan keeps that window after a
			// recovery entry, when its earlier approval authorizes nothing: the window is stated only where the plan was made in the
			// current epoch, so that its approval, made after it, cannot be from an earlier one.
			if p.Epoch == c.Context.LastEpoch {
				lines = append(lines, ruleWindowState(c.Context, p.ApplyWindow, *p.Approval, ""))
			} else {
				lines = append(lines, sf("The plan carries a rule window, but it was made in epoch %s and its approval cannot be read, so whether the approval still authorizes it is not known.", p.Epoch))
			}
		}
		if p.AwaitsApplyStart { // the plan's own answer says it, whatever the approval read gave
			lines = append(lines, "Not applied: it waits for a warden to start the apply.", startHint+e.next("plan apply "+client.ShellWord(p.Id)))
		}
	} else if e.preload(c, approvalPrincipal(&a)); a.Epoch != c.Context.LastEpoch { // the names read counts: it may show a newer epoch
		return []string{sf("Approved by %s in epoch %s. This approval is from before the last recovery entry and authorizes nothing; "+
			"a warden may approve again: ", e.approvedBy(&a), a.Epoch) + e.next("approve "+client.ShellWord(p.Id)), again}
	} else if p.AwaitsApplyStart {
		lines = append(lines, sf("Approved by %s as %s. Not applied: it waits for a warden to start the apply.", e.approvedBy(&a), a.Id),
			startHint+e.next("plan apply "+client.ShellWord(p.Id)))
	} else {
		started := ""
		if s := p.ApplyStart; s != nil {
			e.preload(c, s.StartedBy.Principal)
			started = sf(" Apply started by %s, %s.", e.who(s.StartedBy.Principal), s.At.UTC().Format("2006-01-02 15:04:05 MST"))
		}
		lines = append(lines, sf("Approved by %s as %s.%s Not committed: the controller commits it only if its own checks pass; plan show then names the operation.",
			e.approvedBy(&a), a.Id, started))
		if s := p.ApplyStart; s != nil && s.Window != nil {
			lines = append(lines, windowState(c.Context, s.Window, a.Id))
		} else if a.Rule != nil && p.ApplyWindow != nil {
			lines = append(lines, ruleWindowState(c.Context, p.ApplyWindow, a.Id, a.Rule.Id))
		}
	}
	var stale, unread []string
	// An approved apply-config plan that waits for another machine's hostname says so (A9 item 8); the position is the
	// server's own answer for it.
	if p.Operation == "apply-config" {
		var pos apitypes.PositionBody
		if err := getJSON(c, "/machines/"+url.PathEscape(p.Machine)+"/position", &pos); err != nil {
			unread = append(unread, sf("the machine's position cannot be read: %v", err))
		} else if w := hostnameWaits(c, &pos, p.Id); w != "" {
			lines = append(lines, w)
		}
	}
	if mErr != nil {
		unread = append(unread, sf("the machine cannot be read: %v", mErr))
	} else {
		if or(m.Desired, "") != or(p.DesiredRelease, "") {
			stale = append(stale, sf("the machine's Desired is now %s", or(m.Desired, "none")))
		}
		if m.OpenDrift == nil && p.DriftRecord != nil || m.OpenDrift != nil && (p.DriftRecord == nil || *p.DriftRecord != m.OpenDrift.Revision) {
			open := "none"
			if m.OpenDrift != nil {
				open = strconv.Itoa(m.OpenDrift.Revision)
			}
			stale = append(stale, "the machine's open drift record is "+open+", not the plan's")
		}
	}
	if head, err := assignmentHead(c, p.Machine); err != nil {
		unread = append(unread, sf("the assignment cannot be read: %v", err))
	} else if head != p.AssignmentRevision {
		stale = append(stale, sf("the machine's assignment is now at %s", or(&head, "none")))
	}
	if len(stale) > 0 {
		lines = append(lines, "Predicted stale, by this client's reads: "+strings.Join(stale, "; ")+
			". The controller will refuse its commitment, so it cannot run. "+again)
	}
	if len(unread) > 0 {
		return append(lines, "Whether it is stale is not fully predicted: "+strings.Join(unread, "; "))
	}
	if len(stale) > 0 {
		return lines
	}
	return append(lines, "A change of the machine's baseline revision is served by no read: the controller's refusal shows it on the timeline: "+
		e.next("machine timeline "+client.ShellWord(p.Machine)))
}

// assignmentHead is the revision of machine's assignment head, "" when it has none or it was
// removed. Every page is read: the API serves no machine filter for assignments.
func assignmentHead(c *client.Client, machine string) (string, error) {
	items, err := c.List("/assignments")
	if err != nil {
		return "", err
	}
	for _, raw := range items {
		var a apitypes.AssignmentBody
		if err := json.Unmarshal(raw, &a); err != nil {
			return "", fmt.Errorf("GET /api/v1/assignments: an item cannot be read: %w", err)
		}
		if a.Machine == machine {
			return or(a.Revision, ""), nil
		}
	}
	return "", nil
}

// getJSON reads path into v.
func getJSON(c *client.Client, path string, v any) error {
	r, err := c.Get(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(r.Body, v); err != nil {
		return fmt.Errorf("GET /api/v1%s cannot be read: %w", path, err)
	}
	return nil
}

// planCancel records a plan's cancellation (T22; POST /plans/{id}/cancellations, publisher for its
// own plan, warden, admin). The reason is not protected, so it is a flag; 1 to 1024
// bytes (ReasonInput). The plan is read after the answer, which does not say what the cancellation
// stopped: a proposed or approved plan becomes cancelled; a committed one stays committed, and its
// operation ends only while no attempt is recorded.
func (e *env) planCancel(args []string) error {
	var reason given
	var rf repeatFlags
	pos, err := e.parse("plan cancel", args, 1, func(fs *flag.FlagSet) {
		fs.Var(&reason, "reason", "")
		rf.flags(fs)
	})
	if err != nil {
		return err
	}
	if len(reason.v) < 1 || len(reason.v) > 1024 {
		return usageError{errors.New("--reason: give a reason of 1 to 1024 bytes; nothing was sent")}
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return err
	}
	plan := pos[0]
	path := "/plans/" + url.PathEscape(plan)
	body, _ := json.Marshal(apitypes.ReasonInput{Reason: reason.v})
	return e.write(&client.Write{Method: http.MethodPost, Path: path + "/cancellations", Body: body, Repeat: rp,
		Check: "plan show " + client.ShellWord(plan),
		Read: func(c *client.Client) (string, error) {
			var p apitypes.PlanBody
			err := getJSON(c, path, &p)
			return "GET /api/v1" + path + " shows state " + p.State, err
		}}, func(c *client.Client, r *client.Response) ([]string, error) {
		var x apitypes.CancellationBody
		if err := json.Unmarshal(r.Body, &x); err != nil || e.output != "table" {
			return nil, err
		}
		e.preload(c, x.CancelledBy)
		lines := []string{sf("Cancellation of plan %s recorded by %s (%s), act %s.", x.Plan, e.who(x.CancelledBy), x.Role, x.Act)}
		var p apitypes.PlanBody
		var err error
		// A restore between the answer and the read can undo the cancellation, so the read says what
		// it stopped only from the answer's epoch (client-contracts.md section 8.5).
		if _, change := snapshot(c, r, func() []string {
			// The title of the committed operation reads more, inside the snapshot, so an epoch that moves
			// during those reads is seen too.
			if err = getJSON(c, path, &p); err == nil && p.State == "committed" {
				e.holdBody(titlePath("plans", p.Id), &p)
				e.titleRef(c, "operation", or(p.CommittedOperation, "?"))
			}
			return nil
		}); change != "" {
			return append(lines, sf("%s after the cancellation was recorded, so whether it still stands is not known. Read the plan with: ", change)+
				e.next("plan show "+client.ShellWord(plan)), cancelLimits), nil
		}
		if err != nil {
			return append(lines, sf("The plan cannot be read: %v", err), cancelLimits), nil
		}
		if p.State != "committed" {
			return append(lines, "The plan is "+p.State+": it cannot be committed."), nil
		}
		op := or(p.CommittedOperation, "?")
		return append(lines, sf("The plan stays committed to operation %s. ", e.ref("operation", op))+cancelLimits,
			"Follow it with: "+e.next("operation watch "+client.ShellWord(op))), nil
	})
}

// commentsLine is the plan view's line for a diff taken from a release that differs from the adopted configuration in form only.
const commentsLine = "  Comments\tThe configuration Bronzeward adopted from the machine has comments that the release's text does not carry; this apply removes those comments"

// cancelLimits is what a cancellation of a committed plan does not do (journeys §8,
// internal/api/attempt.go:362-366).
const cancelLimits = "A cancellation ends a committed plan's operation only while no attempt is recorded; it does not stop an attempt already recorded."
