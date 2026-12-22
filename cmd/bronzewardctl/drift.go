package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"text/tabwriter"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// What a freeze stops and does not stop (operator-experience.md §2.4 and §5.8): machine show,
// drift show and the answer of machine freeze all say it in these words.
const (
	freezeStops  = "no new commitment or attempt"
	freezeLimits = "an attempt already recorded is not stopped, and an adoption can still be recorded"
	// freezeSentence is the frozen status sentence of machine show and drift show.
	freezeSentence = "Frozen: " + freezeStops + " until a warden unfreezes; " + freezeLimits + "."
)

// driftCmd is the drift noun (operator-experience.md §5.8): drift show reads one machine's open
// drift, adopt and revert end it. It offers no ignore, retry or mark-successful verb.
func (e *env) driftCmd(args []string) error {
	v, rest, err := e.verb("drift", args, verbsOf("drift")...)
	if err != nil {
		return err
	}
	switch v {
	case "show":
		return e.driftShow(rest)
	case "adopt":
		return e.driftAdopt(rest)
	}
	return e.driftRevert(rest)
}

// driftShow prints a machine's open drift: its opening and last observation with their times, the
// late landing, the Applied release it is measured against and the choices (T27). The API serves
// no opening time (api/openapi.yaml OpenDriftBody), so the time shown is that of the observation
// the record names, read from the machine's observations; every page is read, as machine show does.
func (e *env) driftShow(args []string) error {
	var cluster string
	pos, err := e.parse("drift show", args, 1, func(fs *flag.FlagSet) { fs.StringVar(&cluster, "cluster", "", "") })
	if err != nil {
		return err
	}
	return e.session(func(c *client.Client, _ *client.Response, _ *apitypes.ServerBody) error {
		id, _, err := machineByName(c, pos[0], cluster)
		if err != nil {
			return err
		}
		r, err := c.Get("/machines/" + url.PathEscape(id))
		if err != nil {
			return err
		}
		ms, err := decode[apitypes.MachineBody](c, r.Body)
		if err != nil {
			return err
		}
		if e.output == "json" || e.output == "yaml" { // the resource alone; the sentences are the table's
			return e.emit(r.Body, nil)
		}
		m := ms[0]
		var obs []apitypes.ObservationBody
		if m.OpenDrift != nil {
			// The epoch of the machine answer itself: Get may have refreshed LastEpoch past it already.
			first := r.Header.Get("Bronzeward-Epoch")
			items, err := c.List("/machines/" + url.PathEscape(id) + "/observations")
			if err != nil {
				return err
			}
			if obs, err = decode[apitypes.ObservationBody](c, items...); err != nil {
				return err
			}
			// The count of moves tells a move that came back from none: the epoch of the last answer
			// cannot (client-contracts.md §8.5).
			if c.EpochMoves() != r.Moves {
				now := c.Context.LastEpoch
				if now == first {
					return fmt.Errorf("the epoch moved and came back to %s while the drift was read; nothing is shown. Read it again with: %s",
						client.ShellWord(first), e.next("drift show "+client.ShellWord(id)))
				}
				return fmt.Errorf("the epoch changed from %s to %s while the drift was read; nothing is shown. Read it again with: %s",
					client.ShellWord(first), client.ShellWord(now), e.next("drift show "+client.ShellWord(id)))
			}
		}
		return e.emit(r.Body, func(w *tabwriter.Writer) {
			for _, l := range driftLines(c.Context, m, obs) {
				fmt.Fprintln(w, l)
			}
		})
	})
}

// noDriftWhy says why a machine with no open drift record cannot be adopted or reverted (row 1 of
// #260: "explain why unknown observations ... block changes"): an observation opens a record only
// when it differs from Applied.
func noDriftWhy(x *client.Context, machine string) string {
	return sf("Why: only a configuration read that differs from Applied opens a drift record; a read that matches it, or one that could not be read, opens none. See: %s",
		x.Command("machine observations "+client.ShellWord(machine)))
}

// driftLines are the sentences of drift show for machine m, whose observations are obs.
func driftLines(x *client.Context, m apitypes.MachineBody, obs []apitypes.ObservationBody) []string {
	d := m.OpenDrift
	if d == nil {
		s := []string{sf("No open drift on machine %s.", m.Id), noDriftWhy(x, m.Id)}
		if m.Frozen {
			s = append(s, freezeSentence)
		}
		return s
	}
	seen := func(what, id string) string {
		// Raw text: the one sf below escapes it once.
		s := what + " observation " + id
		if i := slices.IndexFunc(obs, func(o apitypes.ObservationBody) bool { return o.Id == id }); i >= 0 {
			return s + " at " + when(obs[i].At)
		}
		return s + " (its time was not read)"
	}
	late := "no"
	if d.LateLanding != nil {
		late = "yes, operation " + *d.LateLanding
	}
	s := []string{
		sf("Drift opened by%s, %s. Late landing: %s.", seen("", d.Observation), seen("last seen in", d.LastObservation), late),
		sf("A configuration read differed from what Bronzeward last verified: Applied %s.", appliedRelease(m)),
		"Bronzeward cannot show what changed until it is imported for adoption.",
		sf("Choose: freeze while you decide; adopt it into a release; or revert to Desired (%s).", deref(m.Desired)),
	}
	if m.Frozen {
		s = append(s, freezeSentence)
	}
	return s
}

func appliedRelease(m apitypes.MachineBody) string {
	if m.Applied == nil {
		return "none"
	}
	return m.Applied.Release
}

// machineFreeze records a freeze or an unfreeze (operator-experience.md §10: POST
// /machines/{id}/freezes for author and above; POST
// /machines/{id}/unfreezes for warden and above). The reason is a flag of 1 to 1024 bytes
// (ReasonInput). An unfreeze that a scope or the process refuses says why.
func (e *env) machineFreeze(verb string, args []string) error {
	var reason given
	var rf repeatFlags
	var cluster string
	pos, err := e.parse("machine "+verb, args, 1, func(fs *flag.FlagSet) {
		fs.Var(&reason, "reason", "")
		fs.StringVar(&cluster, "cluster", "", "")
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
	body, _ := json.Marshal(apitypes.ReasonInput{Reason: reason.v})
	var label string
	err = e.writeNamed(pos[0], cluster, rp, nil, func(id string) *client.Write {
		m := url.PathEscape(id)
		label = givenLabel(pos[0], id)
		return &client.Write{Method: http.MethodPost, Path: "/machines/" + m + "/" + verb + "s", Body: body, Repeat: rp,
			Check: "machine timeline " + client.ShellWord(id), Read: freezeRead(m)}
	},
		func(c *client.Client, r *client.Response) ([]string, error) {
			var x apitypes.FreezeBody
			if err := json.Unmarshal(r.Body, &x); err != nil {
				return nil, err
			}
			e.preload(c, x.Principal)
			lines := []string{"Unfrozen. The freeze no longer stops a commitment or an attempt for this machine.",
				"Unfreezing approves and commits nothing. An attempt already recorded was not stopped by the freeze, and an adoption could still be recorded."}
			if x.Frozen {
				// "An attempt ..." is freezeLimits with its capital.
				lines = []string{"Frozen. No new commitment or attempt for this machine until a warden unfreezes it.", "An" + freezeLimits[2:] + "."}
			}
			return append(lines, sf("Recorded by %s (%s): machine %s, timeline revision %d, act %s.", e.who(x.Principal), x.Role, label, x.Revision, x.Act)), nil
		})
	return whyBlocked(err, verb)
}

// freezeRead is the read that tells, after a freeze whose outcome is unknown, whether it landed.
// The machine's frozen flag cannot tell this write from another one's, so the newest timeline
// entry is shown with it, where the server serves the order (API revision 3).
func freezeRead(m string) func(*client.Client) (string, error) {
	return func(c *client.Client) (string, error) {
		path := "/machines/" + m
		var x apitypes.MachineBody
		if err := getJSON(c, path, &x); err != nil {
			return "", err
		}
		s := sf("GET /api/v1%s shows frozen %t", path, x.Frozen)
		pg, err := c.Page(path+"/timeline?order=newest&limit=1", "")
		if err != nil {
			return "", err
		}
		es, err := decode[apitypes.TimelineEntry](c, pg.Items...)
		if err != nil || len(es) == 0 {
			return s, err
		}
		return s + sf("; its newest timeline entry is revision %d, %s at %s: %s", es[0].Revision, es[0].Kind, when(es[0].At), compact(es[0].Entry)), nil // s was escaped by its own sf
	}
}

// whyBlocked adds to a refusal by recovery mode the reason and the next step (row 1 of #260: say
// why held scopes block changes). verb is "freeze" or "unfreeze". The same code carries the scope's
// refusal, which has a scope member, and the process's, which has none (client-contracts.md §8.2);
// problem.go prints which one it is, and this adds why. Any other error is returned as it is.
//
// The server refuses a freeze for no scope, and an unfreeze only while the scope is
// pre-restore-unaccounted (internal/api/freeze.go:72), so that is the one scope with a reason of
// the client's own. The process's refusal is the same code before and after the recovery entry, so
// its text covers both: a normal restart is allowed only once the entry has committed
// (execution-recovery.md §7.2).
func whyBlocked(err error, verb string) error {
	var p *client.Problem
	if err == nil || !errors.As(err, &p) || p.Code() != "recovery-mode-active" {
		return err
	}
	if scope, _ := p.Doc["scope"].(string); scope != "" {
		more := []string{"Next: " + p.Context.Command("recovery status") + " names the next step of each scope."}
		if verb == "unfreeze" && scope == "pre-restore-unaccounted" {
			more = append([]string{"Why: a restore can erase the record of a request sent to this machine, and a request sent before the restore may still land. " +
				"Until an admin accounts for the scope, unfreezing is refused."}, more...)
		}
		return &client.Blocked{Err: err, More: more}
	}
	return &client.Blocked{Err: err, More: []string{
		"Why: a server started for recovery refuses every request but the recovery entry until the entry is recorded. After the entry it still refuses unfreezing, plan creation and approval.",
		"Next: if the recovery entry is not recorded yet, record it with recovery enter. Then restart the server without the recovery flag and repeat this command."}}
}

// driftRevert is T30: T19's plan create of the machine's Desired as apply-config, which binds the
// open drift record and expects its drifted digest before dispatch (internal/api/plans.go). It
// reads the machine and sends the plan create on one client, so the write is bound to the epoch of
// that read (§8.5). With no open drift record, no Desired or no Applied it refuses before sending,
// naming the plan create that fits. It takes no repeat flags: a repeat would read Desired again,
// which may have changed, so the outcome-unknown block names plan create with the release read.
func (e *env) driftRevert(args []string) (err error) {
	var rf repeatFlags
	var cluster string
	pos, err := e.parse("drift revert", args, 1, withCluster(&cluster, rf.flags))
	if err != nil {
		return err
	}
	if len(rf.args()) > 0 {
		return usageError{errors.New("drift revert reads the machine's Desired release again, and it may have changed, so it cannot repeat a write; nothing was sent. " +
			"Repeat through plan create, with the release and the flags the outcome-unknown block printed")}
	}
	c, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, c.Save()) }()
	if _, _, err := c.Server(); err != nil {
		return err
	}
	m, lookup, err := machineByName(c, pos[0], cluster)
	if err != nil {
		return err
	}
	label := givenLabel(pos[0], m)
	path := "/machines/" + url.PathEscape(m)
	r, err := c.Get(path)
	if err != nil {
		return err
	}
	var x apitypes.MachineBody
	if err := json.Unmarshal(r.Body, &x); err != nil {
		return fmt.Errorf("GET /api/v1%s cannot be read: %w", path, err)
	}
	// Without an Applied configuration the server refuses an apply-config plan (internal/api/plans.go),
	// so the machine is handed over with an adopt plan first.
	switch {
	case x.Desired == nil:
		op := "apply-config"
		if x.Applied == nil {
			op = "adopt"
		}
		return notSent{fmt.Errorf("machine %s has no Desired release to revert to; nothing was sent. Publish a release that covers it, then: %s",
			label, createWords(c.Context, "<release>", client.ShellWord(m), client.ShellWord(op)))}
	case x.Applied == nil:
		return notSent{fmt.Errorf("machine %s has no Applied configuration, so it has no drift to revert; nothing was sent. Adopt it with an adopt plan: %s",
			label, createLine(c.Context, *x.Desired, m, "adopt"))}
	case x.OpenDrift == nil:
		return notSent{fmt.Errorf("machine %s has no open drift record; nothing was sent. To apply its Desired release without a revert: %s",
			label, createLine(c.Context, *x.Desired, m, "apply-config"))}
	}
	req, err := e.planParse("drift revert", []string{"--release", *x.Desired, "--machine", m, "--operation", "apply-config"})
	if err != nil {
		return err
	}
	// The write is bound to this machine answer's own epoch and move count, not to the client's last
	// ones: a refresh inside the read can have moved them past it (§8.5).
	bind := boundTo(c, r)
	if m != pos[0] {
		// A name was resolved: the write is bound to the lookup's epoch, so an epoch that moved after it refuses the
		// plan, as in every write by name.
		bind = &lookup
	}
	// drift revert has no repeat of its own: its write is plan create's.
	e.typed = e.typed.replaced("plan create", flagWord("release", *x.Desired), flagWord("machine", m), flagWord("operation", "apply-config"))
	return e.planCreateOn(c, req, planOpts{extra: revertLines, bind: bind})
}

// revertLines say what the created revert binds and what it needs before it can commit.
func revertLines(c *client.Client, p *apitypes.PlanBody) []string {
	if p.DriftRecord == nil {
		return []string{"This plan binds no drift record: the drift closed before it was created, so it is an ordinary apply-config, not a revert."}
	}
	lines := []string{
		sf("Revert of drift record %d to Desired %s. The plan expects the drifted digest before dispatch: if the machine drifts again first, it fails and must be made again.",
			*p.DriftRecord, p.Release),
		"Approving it approves an unseen overwrite: it replaces the drifted configuration, which no reviewer has seen.",
	}
	var m apitypes.MachineBody
	if err := getJSON(c, "/machines/"+url.PathEscape(p.Machine), &m); err != nil {
		return append(lines, "Whether the machine is frozen cannot be read: "+pr(err.Error()))
	}
	if m.Frozen {
		lines = append(lines, "The machine is frozen: the plan cannot commit until a warden approves it, starts its apply and, separately, unfreezes the machine: "+
			c.Context.Command("machine unfreeze "+client.ShellWord(p.Machine)+" --reason <text>"))
	}
	return lines
}

// driftAdopt is T29's composite over existing routes, its steps numbered as journeys §5.8: 1 the
// import of #349 as a drift-adoption (warden, a person), 2 publish (publisher), 3 the adopt plan
// create (publisher), which binds the open drift record, then the approval (warden), which it
// never runs. A warden's roles include publisher (§10.3.4), so the warden that may run step 1 may
// run steps 2 and 3. Step 1 does not run unless GET /identity serves warden for a person; after it,
// the command stops at the first step it cannot run, an import paused for review or a step not
// succeeding, and prints that step and each later one as its command with its role. Its repeat
// flags repeat step 1; a later step is repeated by its own command.
func (e *env) driftAdopt(args []string) (err error) {
	var draft, staging, cluster string
	var review, marks bool
	var rf repeatFlags
	pos, err := e.parse("drift adopt", args, 1, func(fs *flag.FlagSet) {
		fs.StringVar(&cluster, "cluster", "", "")
		fs.StringVar(&draft, "draft", "", "")
		fs.StringVar(&staging, "staging", "encrypted", "")
		fs.BoolVar(&review, "review", false, "")
		fs.BoolVar(&marks, "marks", false, "")
		rf.flags(fs)
	})
	if err != nil {
		return err
	}
	if draft == "" {
		return usageError{errors.New("drift adopt needs --draft")}
	}
	// The repeat flags and the staging and review rules of the import are checked before any role
	// guidance, so that a caller without the warden role gets the usage error a warden would get.
	rp, err := rf.repeat(true)
	if err != nil {
		return err
	}
	if err := checkStaging(staging, review); err != nil {
		return err
	}
	m := pos[0]
	if m == "" {
		return usageError{errors.New("drift adopt needs a machine")}
	}
	// The command resolves a name itself and hands step 1 the identifier, so the refusal of a repeat by name is here.
	if err := repeatByID(m, rp); err != nil {
		return err
	}
	// --marks has no input to read from when the read of the marks would refuse: --no-input with
	// standard input a terminal or taken by the token, or the token on standard input with no
	// controlling terminal. Ingest refuses it after sending nothing, so it is refused here with the
	// same rule, before any request, and a refusal prints nothing in json and yaml (§5.8, the arguments
	// refused).
	if marks {
		if err := e.checkMarksInput(); err != nil {
			return err
		}
	}
	// -o json and yaml print one object for the three steps, once, whatever ends the command after the
	// identity read (operator-experience.md §5.8, "Structured output of a composite"), a failed save of
	// that read included: no step ran then, and the object has three not-run steps. It is the first
	// deferred call, so it runs last, after the client was saved. Before the read, and when the read
	// itself fails, nothing was run and nothing is printed.
	co := newCollector(m, draft)
	label := m // what a line calls the machine: its identifier with its name beside it, once a name is resolved
	var id apitypes.IdentityBody
	read := false
	defer func() {
		e.collect = nil
		if read && e.output != "table" {
			if perr := e.printComposite(co.object()); perr != nil {
				if err == nil {
					err = perr
				} else {
					// A step's own failure keeps its exit (§5.8): the write failure is only named.
					fmt.Fprintf(e.err, "bronzewardctl: %s\n", client.Shown(perr))
				}
			}
		}
	}()
	if err = e.session(func(c *client.Client, _ *client.Response, _ *apitypes.ServerBody) error {
		if err := getJSON(c, "/identity", &id); err != nil {
			return err
		}
		// A name is resolved once, here, and the three steps carry the identifier: each step has its own client,
		// so the lookup binds none of them, which is `import start --machine mch_...` typed by hand.
		machineID, _, err := machineByName(c, m, cluster)
		if err != nil {
			return err
		}
		if machineID != m {
			e.typed.identify(machineID, m)
		}
		label, m = givenLabel(m, machineID), machineID
		co.obj.Machine = m
		// Set with read, so the object printed after a failed save of this client names the context too.
		co.sel, read = e.sel, true
		return nil
	}); err != nil {
		return err
	}
	e.collect = co
	from := func(n int, release string) []string {
		var l []string
		for i := n; i <= 3; i++ {
			l = append(l, adoptStep(e.sel, i, m, draft, release)...)
		}
		return l
	}
	if !slices.Contains(id.Roles, apitypes.IdentityBodyRolesWarden) || id.Kind != "human" {
		return e.say(append([]string{"Not run: step 1 needs a warden signed in as a person. The steps:"}, from(1, "")...)...)
	}
	importArgs := append([]string{"--machine", m, "--draft", draft, "--staging", staging}, rf.args()...)
	if review {
		importArgs = append(importArgs, "--review")
	}
	if marks {
		importArgs = append(importArgs, "--marks")
	}
	if err := e.say(sf("Step 1/3  import (drift-adoption) of machine %s into draft %s", label, draft)); err != nil {
		return err
	}
	co.begin(1)
	c, a, err := e.ingest("drift adopt", "drift-adoption", importArgs)
	// A client that could not save its context after the import ended well or paused leaves the state of
	// the import to be read: it is read here as after any follow, so a paused import stays paused. Only
	// the object needs that state; the table output stays as it was and prints the later steps (§5.8).
	var lost saveFailed
	if err != nil && !(e.output != "table" && errors.As(err, &lost) && c != nil && a.Ingestion != "") {
		co.settle(1, err)
		return errors.Join(err, e.say(append([]string{"The later steps:"}, from(2, "")...)...))
	}
	// The read can show another epoch, which this client keeps, as ingest saved its own before it; a
	// failed read leaves the steps unrun, so they are printed.
	b, bind, err := readIngestionBound(c, a.Ingestion)
	saved := c.Save()
	if saved == nil && lost.afterEnd.error != nil {
		saved = lost
	}
	// The step's state is what the server answered: a failed read leaves it unknown, and a client that
	// cannot save changes no state (§5.8, the exit codes).
	switch {
	case err != nil:
		// The import was accepted and its state is not read: the command is the one the table output
		// names, a read of it, never the drift adopt repeat, which would write again (§5.8, the command).
		co.settle(1, err)
		co.command(1, e.next("import status "+client.ShellWord(a.Ingestion)))
	case b.State == "released":
		co.settle(1, nil)
	case b.State == "paused":
		co.pause(b.Id)
	default:
		// Held, resumed or abandoned: the import changed after the follow ended, so it is not paused.
		co.reread(b.Id, b.State, saved)
	}
	if err != nil || saved != nil {
		// A failed read leaves the state unknown; a read that worked and a save that did not leaves it known.
		head := "The import was accepted, but its state is not known. Read it with: " + e.next("import status "+pr(a.Ingestion))
		if err == nil {
			head = "The import was accepted and is " + pr(b.State) + ", but the context could not be saved, so no later step ran. Read it with: " + e.next("import status "+pr(a.Ingestion))
		}
		return errors.Join(err, saved, e.say(append([]string{head, "The later steps, once it is released into the draft:"}, from(2, "")...)...))
	}
	if b.State != "released" {
		return e.say(append([]string{"Mark values while it is paused: " + e.next("import mark "+client.ShellWord(b.Id)),
			"Once the import is continued and released into the draft, the later steps:"}, from(2, "")...)...)
	}
	if err := e.say("Step 2/3  publish draft " + draft + ": it publishes the whole draft"); err != nil {
		return err
	}
	// The publication follows the read of the import, so it is bound to the epoch and move count of that
	// answer (§8.5): an epoch that changed, even if it came back, while the import was read means the
	// state read was given under another epoch. Nothing is sent then. The same client carries on, and
	// is saved once, at the end, so no earlier client writes an older epoch over it.
	defer func() { err = errors.Join(err, c.Save()) }()
	// An unknown outcome of this write names the publish command, never drift adopt: the repeat flags it
	// prints are this publication's, and drift adopt would give them to the import of step 1.
	co.begin(2)
	e.typed = e.typed.replaced("publish", argWord(draft))
	release, err := e.publishDraftOn(c, bind, draft, nil, "", false)
	co.settle(2, err)
	if err != nil {
		// A refusal the client makes because the epoch moved or the draft's ETag is gone sends nothing, so
		// step 2 runs again. Any other error, a failed preflight read included, leaves the outcome to the
		// block it carries, and names the step after it.
		if errors.As(err, new(client.NotSent)) {
			return errors.Join(err, e.say(append([]string{"Step 2 again:"}, from(2, "")...)...))
		}
		return errors.Join(err, e.say(append([]string{"The later step:"}, from(3, "")...)...))
	}
	co.release(release)
	if err := e.say("Step 3/3  plan an adoption of release " + pr(release)); err != nil {
		return err
	}
	co.begin(3)
	// The plan is created on the publication's client, bound to the epoch and move count the publication
	// left it at: its terminal read stood (restoredRead), and the release comes from that read (§8.5).
	// One client is also saved once, at the end, so no earlier client writes an older epoch over it.
	req, err := e.planParse("drift adopt", []string{"--release", release, "--machine", m, "--operation", "adopt"})
	if err == nil {
		e.typed = e.typed.replaced("plan create", flagWord("release", release), flagWord("machine", m), flagWord("operation", "adopt"))
		err = e.planCreateOn(c, req, planOpts{extra: adoptLines, bind: &epochBind{epoch: c.Context.LastEpoch, moves: c.EpochMoves()}})
	}
	co.settle(3, err)
	if errors.As(err, new(*client.Unknown)) {
		return err // its block repeats step 3 with its key; the command without one would send a second plan
	}
	if err != nil {
		return errors.Join(err, e.say(append([]string{"Step 3 again:"}, from(3, release)...)...))
	}
	return nil
}

// adoptStep is drift adopt's step n as its commands, each with the role it needs; release is ""
// until step 2 names it.
func adoptStep(x *client.Context, n int, m, draft, release string) []string {
	// A release not yet named is a bare placeholder, which the reader replaces; a named one is quoted.
	word := "<release>"
	if release != "" {
		word = client.ShellWord(release)
	}
	switch n {
	case 1:
		return []string{"Step 1/3  import (drift-adoption): a warden, signed in as a person.",
			"          " + x.Command("drift adopt "+client.ShellWord(m)+" --draft "+client.ShellWord(draft)+" --review")}
	case 2:
		return []string{"Step 2/3  publish, which publishes the whole draft: a publisher.", "          " + x.Command("publish "+client.ShellWord(draft))}
	}
	return []string{"Step 3/3  plan an adoption: a publisher, then a warden.", "          " + createWords(x, word, client.ShellWord(m), client.ShellWord("adopt")),
		"          " + x.Command("approve <plan>")}
}

// adoptLines say what the created adopt plan binds and what its approval leads to; the approval
// itself is always left to a warden's approve.
func adoptLines(c *client.Client, p *apitypes.PlanBody) []string {
	bound := "This plan binds no drift record."
	if p.DriftRecord != nil {
		bound = fmt.Sprintf("This plan binds drift record %d.", *p.DriftRecord)
	}
	return []string{bound + " drift adopt never approves: a warden runs " + c.Context.Command("approve "+client.ShellWord(p.Id)),
		"Approval leads the controller to record the adoption without sending anything, even while the machine is frozen.",
		"The adopted base holds each marked value as a reference: a fragment that overrides such a value refuses publication, so stop selecting it."}
}
