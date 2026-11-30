package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
	"github.com/ginsys/bronzeward/internal/id"
)

// These are the standing approval rule commands (ginsys/bronzeward#1318; operator-experience.md
// §5.10, client contracts §3.2 "Writing, reading and revoking rules"): rule list, show and revoke
// here, rule create in rule_create.go. The server judges roles, fit and refusals
// (persistence-api.md §10.3.3); the client shows names and records what the person chose.

// ruleRevision is the API revision that first serves the rule routes (client-contracts.md §7 item
// 1). At that revision alone no rule approves a plan yet; skipRulesRevision (apply.go) is the first
// where one does.
const ruleRevision = 23

const noMatchingNote = "No rule approves a plan yet on this server (API revision 23)."

func (e *env) ruleCmd(args []string) error {
	v, rest, err := e.verb("rule", args, verbsOf("rule")...)
	if err != nil {
		return err
	}
	switch v {
	case "list":
		return e.ruleList(rest)
	case "show":
		return e.ruleShow(rest)
	case "create":
		return e.ruleCreate(rest)
	}
	return e.ruleRevoke(rest)
}

// ruleGate refuses a server that serves no rule routes, with both revisions named. It runs on a
// client whose GET /server was read, before any request of the command's own.
func ruleGate(c *client.Client) error {
	if c.Revision < ruleRevision {
		return ef("%s: the server serves API revision %d; bronzewardctl rule needs revision %d or later", c.Context.Where(), c.Revision, ruleRevision)
	}
	return nil
}

// ruleGateRead reads GET /server on a client a write has open, then applies ruleGate.
func ruleGateRead(c *client.Client) error {
	if _, _, err := c.Server(); err != nil {
		return err
	}
	return ruleGate(c)
}

// ruleRefused adds to a refusal what operator-experience.md §5.10 "Refusals" says of it. Which role
// or whether a person is needed is already in the client's lines under a 403. An unknown outcome is
// not a refusal and keeps its block.
func ruleRefused(err error, verb string, names *ruleNames) error {
	var u *client.Unknown
	var p *client.Problem
	if errors.As(err, &u) || !errors.As(err, &p) {
		return err
	}
	var said string
	switch p.Code() {
	case "not-found":
		said = "no such cluster, or no such rule"
	case "recovery-mode-active":
		if verb == "create" {
			said = "This server was started for recovery: no rule can be written until it is restarted normally."
		}
	case "validation-failed":
		said = "Not written."
		detail, _ := p.Doc["detail"].(string)
		if names != nil {
			said += names.knownIn(detail)
		}
	case "conflict":
		if verb == "revoke" && p.Doc["request"] == nil {
			said = ruleEnded
		}
	}
	if said == "" {
		return err
	}
	return fmt.Errorf("%w\n%s", err, said)
}

const ruleEnded = "This rule already has an end. Nothing changed."

// ruleCluster is the cluster ref names: an identifier, or a name that exactly one cluster holds.
func ruleCluster(c *client.Client, ref string) (apitypes.ClusterBody, error) {
	var x apitypes.ClusterBody
	if strings.HasPrefix(ref, "cl_") {
		err := getJSON(c, "/clusters/"+url.PathEscape(ref), &x)
		return x, err
	}
	items, err := c.List("/clusters?limit=500")
	if err != nil {
		return x, err
	}
	all, err := decode[apitypes.ClusterBody](c, items...)
	if err != nil {
		return x, err
	}
	var ids []string
	for _, cl := range all {
		if cl.Name == ref {
			x, ids = cl, append(ids, cl.Id)
		}
	}
	switch len(ids) {
	case 0:
		return x, usageError{ef("no cluster is named %s; nothing was sent", ref)}
	case 1:
		return x, nil
	}
	return x, usageError{ef("%s names %d clusters: %s; give the identifier; nothing was sent", ref, len(ids), strings.Join(ids, ", "))}
}

// ruleNames reads what the identifiers of a rule stand for (client-contracts.md §3.2 item 2), each
// once. Where a read gives no name, the identifier is shown with the failure; no name is inferred.
type ruleNames struct {
	c                  *client.Client
	read               func(path string) (*client.Response, error)
	machines, clusters map[string]ruleName
	principals         map[string]ruleName
	revisions          map[string]*ruleRevisionRead
}

// ruleName is a name a read gave, or why it gave none.
type ruleName struct {
	name string
	err  error
}

func (n ruleName) of(id string) string {
	if n.err != nil {
		return unread(id, n.err)
	}
	return n.name
}

// unread is an identifier whose name could not be read, with the failure on one line.
func unread(id string, err error) string {
	return id + " (name not read: " + strings.Join(strings.Fields(err.Error()), " ") + ")"
}

// ruleRevisionRead is a fragment or profile revision as read: kind is "fragment" or "profile".
type ruleRevisionRead struct {
	id, kind, name, author, layer string
	shared                        bool
	saved                         time.Time
	pins                          []string
	err                           error
}

// label is the revision's name, or its identifier with the failure.
func (r *ruleRevisionRead) label() string {
	if r.err != nil {
		return unread(r.id, r.err)
	}
	return r.name
}

// savedAt is when the revision was saved, "-" where it was not read.
func (r *ruleRevisionRead) savedAt() string {
	if r.err != nil {
		return "-"
	}
	return minute(r.saved)
}

// newRuleNames reads names on c with read: c.Get where the command acts on the answer, c.GetOnce
// where it only shows a name.
func (e *env) newRuleNames(c *client.Client, read func(string) (*client.Response, error)) *ruleNames {
	return &ruleNames{c: c, read: read, machines: map[string]ruleName{}, clusters: map[string]ruleName{}, principals: map[string]ruleName{},
		revisions: map[string]*ruleRevisionRead{}}
}

func (n *ruleNames) get(path string, v any) error {
	r, err := n.read(path)
	if err != nil {
		return fmt.Errorf("GET /api/v1%s: %w", path, err)
	}
	if err := json.Unmarshal(r.Body, v); err != nil {
		return fmt.Errorf("GET /api/v1%s cannot be read: %w", path, err)
	}
	return nil
}

func (n *ruleNames) revision(id string) *ruleRevisionRead {
	if r, ok := n.revisions[id]; ok {
		return r
	}
	r := &ruleRevisionRead{id: id}
	n.revisions[id] = r
	switch {
	case strings.HasPrefix(id, "frv_"):
		r.kind = "fragment"
		var b apitypes.FragmentRevisionBody
		r.err = n.get("/fragment-revisions/"+url.PathEscape(id), &b)
		r.name, r.author, r.saved, r.shared, r.layer = b.Name, b.Author, b.CreatedAt, b.Cluster == nil, b.Layer
	case strings.HasPrefix(id, "prv_"):
		r.kind = "profile"
		var b apitypes.ProfileRevisionBody
		r.err = n.get("/profile-revisions/"+url.PathEscape(id), &b)
		r.name, r.author, r.saved, r.shared, r.pins = b.Name, b.Author, b.CreatedAt, b.Cluster == nil, b.Fragments
	default:
		r.kind, r.err = "unknown", errors.New("not a fragment or profile revision")
	}
	return r
}

// machineLabelOf is a machine's hostname, or its Talos endpoint where it has no name.
func machineLabelOf(m *apitypes.MachineBody) string {
	return or(m.Name, m.TalosEndpoint)
}

func (n *ruleNames) machine(id string) string {
	x, ok := n.machines[id]
	if !ok {
		var m apitypes.MachineBody
		x.err = n.get("/machines/"+url.PathEscape(id), &m)
		x.name = machineLabelOf(&m)
		n.machines[id] = x
	}
	return x.of(id)
}

func (n *ruleNames) cluster(id string) string {
	x, ok := n.clusters[id]
	if !ok {
		var cl apitypes.ClusterBody
		x.err = n.get("/clusters/"+url.PathEscape(id), &cl)
		x.name = cl.Name
		n.clusters[id] = x
	}
	return x.of(id)
}

// people reads who each of ids is, those not read yet, in requests of at most principalReads. Unlike
// preload it reads in every output format, since a question goes to standard error in each, and it
// keeps why a name was not given.
func (n *ruleNames) people(ids ...string) {
	var want []string
	for _, s := range ids {
		if _, read := n.principals[s]; read || slices.Contains(want, s) {
			continue
		}
		if err := id.MustHave(s, id.Principal); err != nil { // the route would refuse it, and the whole read with it
			n.principals[s] = ruleName{err: err}
			continue
		}
		want = append(want, s)
	}
	for chunk := range slices.Chunk(want, principalReads) {
		var got struct {
			Items []apitypes.PrincipalBody `json:"items"`
		}
		path := "/principals?" + url.Values{"id": chunk}.Encode()
		r, err := n.c.GetOnce(path)
		if err == nil {
			err = json.Unmarshal(r.Body, &got)
		}
		none := errors.New("GET /api/v1/principals gives no name for it")
		if err != nil {
			none = fmt.Errorf("GET /api/v1/principals: %w", err)
		}
		for _, s := range chunk {
			n.principals[s] = ruleName{err: none}
		}
		for i := range got.Items {
			p := &got.Items[i]
			if text := principalText(p, p.Id); err == nil && text != p.Id && slices.Contains(chunk, p.Id) {
				n.principals[p.Id] = ruleName{name: text}
			}
		}
	}
}

// person is who the principal s is.
func (n *ruleNames) person(s string) string {
	n.people(s)
	return n.principals[s].of(s)
}

// knownIn names each identifier text holds that was read with a name.
func (n *ruleNames) knownIn(text string) string {
	var said string
	for id, r := range n.revisions {
		if r.err == nil && strings.Contains(text, id) {
			said += sf(" %s is %s.", id, r.name)
		}
	}
	for id, m := range n.machines {
		if m.err == nil && strings.Contains(text, id) {
			said += sf(" %s is %s.", id, m.name)
		}
	}
	return said
}

// selection is the machines of a rule: every worker, or each by name.
func (n *ruleNames) selection(r *apitypes.ApprovalRuleBody) string {
	if r.AllWorkers {
		return "every worker"
	}
	var names []string
	if r.Machines != nil {
		for _, m := range *r.Machines {
			names = append(names, n.machine(m))
		}
	}
	return strings.Join(names, ", ")
}

// minute is a time as the rule commands print it: to the minute, in UTC.
func minute(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 MST") }

// ruleState is a rule's state as shown; one this client does not know is shown as received.
func ruleState(s apitypes.ApprovalRuleBodyState) string {
	switch s {
	case apitypes.ApprovalRuleBodyStateActive:
		return "Active"
	case apitypes.ApprovalRuleBodyStateExpired:
		return "Expired"
	case apitypes.ApprovalRuleBodyStateRevoked:
		return "Revoked"
	case apitypes.ApprovalRuleBodyStateEarlierEpoch:
		return "Earlier epoch"
	}
	return string(s)
}

func ruleKind(op apitypes.ApprovalRuleBodyOperation) string {
	switch op {
	case apitypes.ApprovalRuleBodyOperationAdopt:
		return "Adopt a machine"
	case apitypes.ApprovalRuleBodyOperationApplyConfig:
		return "Apply without a reboot"
	}
	return string(op)
}

// end is how a rule ended, as §5.10's table says it; a cause this client does not know is shown as
// received. The text is remote text, which the caller's tf or sf escapes.
func (n *ruleNames) end(r *apitypes.ApprovalRuleBody) string {
	if x := r.End; x != nil {
		switch x.Cause {
		case apitypes.ApprovalRuleEndCauseRevocation:
			by := "somebody the answer does not name"
			if x.RevokedBy != nil {
				by = n.person(*x.RevokedBy)
			}
			return fmt.Sprintf("by %s, %s: %s", by, minute(x.At), or(x.Reason, "no reason given"))
		case apitypes.ApprovalRuleEndCauseAuthorRoleLost:
			return "its author no longer holds approver, " + minute(x.At)
		}
		return string(x.Cause) + ", " + minute(x.At)
	}
	switch r.State {
	case apitypes.ApprovalRuleBodyStateRevoked:
		return "its author's access was revoked or is denied"
	case apitypes.ApprovalRuleBodyStateExpired:
		return "expired " + minute(r.ExpiresAt)
	case apitypes.ApprovalRuleBodyStateEarlierEpoch:
		return "written before the recovery; write a new rule"
	}
	return "none"
}

// rulePeople are the principals a rule names.
func rulePeople(r *apitypes.ApprovalRuleBody) []string {
	ids := []string{r.Author}
	if r.End != nil && r.End.RevokedBy != nil {
		ids = append(ids, *r.End.RevokedBy)
	}
	return ids
}

// ruleLines is a rule as labelled lines: rule show, and what rule revoke asks about. Each cell is
// escaped as it is built, so the tabs between the columns are the only control characters.
func ruleLines(n *ruleNames, r *apitypes.ApprovalRuleBody) []string {
	people := rulePeople(r)
	for _, id := range r.Content {
		if x := n.revision(id); x.err == nil {
			people = append(people, x.author)
		}
	}
	n.people(people...)
	lines := []string{
		sf("Rule %s", r.Id),
		sf("  State\t%s", ruleState(r.State)),
		sf("  Cluster\t%s", n.cluster(r.Cluster)),
		sf("  Plan kind\t%s", ruleKind(r.Operation)),
		sf("  Machines\t%s", n.selection(r)),
		sf("  Expires\t%s", minute(r.ExpiresAt)),
		sf("  Reason\t%s", r.Reason),
		sf("  Author\t%s (%s)", n.person(r.Author), r.Role),
		sf("  Written\t%s", minute(r.At)),
		sf("  Epoch\t%s", r.Epoch),
		sf("  End\t%s", n.end(r)),
		"Approved content",
		"  KIND\tNAME\tSCOPE\tSAVED",
	}
	for _, id := range r.Content {
		x := n.revision(id)
		scope, saved := "-", "-"
		if x.err == nil {
			scope, saved = "the cluster's own", minute(x.saved)+" by "+n.person(x.author)
			if x.shared {
				scope = "shared"
			}
		}
		lines = append(lines, sf("  %s\t%s\t%s\t%s", x.kind, x.label(), scope, saved))
	}
	lines = append(lines, "Identifiers", sf("  Rule\t%s", r.Id), sf("  Cluster\t%s", r.Cluster))
	if r.Machines != nil {
		var ms []string
		for _, id := range *r.Machines {
			if x := n.machines[id]; x.err == nil {
				id += " (" + x.name + ")"
			}
			ms = append(ms, id)
		}
		lines = append(lines, sf("  Machines\t%s", strings.Join(ms, ", ")))
	}
	lines = append(lines, sf("  Content\t%s", strings.Join(r.Content, ", ")), sf("  Author\t%s", r.Author), sf("  Act\t%s", r.Act))
	if x := r.End; x != nil && x.RevokedBy != nil {
		lines = append(lines, sf("  Revoked by\t%s, act %s", *x.RevokedBy, or(x.Act, "none")))
	}
	return lines
}

// ruleList is rule list [--cluster] [--state]: one page unless --all, in the server's order.
func (e *env) ruleList(args []string) error {
	var l listing
	var cluster, state string
	if _, err := e.paged("rule list", args, 0, &l, filters(map[string]*string{"cluster": &cluster, "state": &state})); err != nil {
		return err
	}
	return e.session(func(c *client.Client, _ *client.Response, _ *apitypes.ServerBody) error {
		if err := ruleGate(c); err != nil {
			return err
		}
		q := url.Values{}
		if cluster != "" {
			cl, err := ruleCluster(c, cluster)
			if err != nil {
				return ruleRefused(err, "list", nil)
			}
			q.Set("cluster", cl.Id)
		}
		if state != "" {
			q.Set("state", state)
		}
		raw, items, next, err := l.read(c, "/approval-rules", q, nil)
		if err != nil {
			return ruleRefused(err, "list", nil)
		}
		rules, err := decode[apitypes.ApprovalRuleBody](c, items...)
		if err != nil {
			return err
		}
		var rows []string
		if e.output == "table" {
			n := e.newRuleNames(c, c.GetOnce)
			var people []string
			for i := range rules {
				people = append(people, rulePeople(&rules[i])...)
			}
			n.people(people...)
			for i := range rules {
				r := &rules[i]
				var content []string
				for _, id := range r.Content {
					content = append(content, n.revision(id).label())
				}
				row := sf("%s\t%s\t%s\t%s\t%s\t%s\t%s\t", ruleState(r.State), ruleKind(r.Operation), n.selection(r), strings.Join(content, ", "),
					n.person(r.Author), minute(r.ExpiresAt), n.end(r))
				if cluster == "" {
					row += sf("%s\t", n.cluster(r.Cluster))
				}
				rows = append(rows, row+sf("%s", r.Id))
			}
		}
		note := c.Revision == ruleRevision
		if note && e.output != "table" {
			tf(e.err, "%s\n", noMatchingNote)
		}
		return e.emit(raw, func(w *tabwriter.Writer) {
			switch {
			case len(rules) == 0 && (next != "" || l.cursor != ""):
				fmt.Fprintln(w, "None on this page.")
			case len(rules) == 0:
				fmt.Fprintln(w, "None found.")
			case cluster == "":
				fmt.Fprintln(w, "STATE\tPLAN KIND\tMACHINES\tCONTENT\tAUTHOR\tEXPIRES\tEND\tCLUSTER\tRULE")
			default:
				fmt.Fprintln(w, "STATE\tPLAN KIND\tMACHINES\tCONTENT\tAUTHOR\tEXPIRES\tEND\tRULE")
			}
			printLines(w, rows)
			more(w, next)
			if note {
				fmt.Fprintln(w, noMatchingNote)
			}
		})
	})
}

// ruleShow is rule show <rule>: every field as a labelled line.
func (e *env) ruleShow(args []string) error {
	pos, err := e.parse("rule show", args, 1, nil)
	if err != nil {
		return err
	}
	return e.session(func(c *client.Client, _ *client.Response, _ *apitypes.ServerBody) error {
		if err := ruleGate(c); err != nil {
			return err
		}
		r, err := c.Get("/approval-rules/" + url.PathEscape(pos[0]))
		if err != nil {
			return ruleRefused(err, "show", nil)
		}
		v, err := decode[apitypes.ApprovalRuleBody](c, r.Body)
		if err != nil {
			return err
		}
		var lines []string
		if e.output == "table" {
			var change string
			if lines, change = snapshot(c, r, func() []string { return ruleLines(e.newRuleNames(c, c.GetOnce), &v[0]) }); change != "" {
				return ef("%s while the rule was read; nothing is shown. Read it again with: rule show %s", change, client.ShellWord(pos[0]))
			}
		}
		note := c.Revision == ruleRevision
		if note && e.output != "table" {
			tf(e.err, "%s\n", noMatchingNote)
		}
		return e.emit(r.Body, func(w *tabwriter.Writer) {
			printLines(w, lines)
			if note {
				fmt.Fprintln(w, noMatchingNote)
			}
		})
	})
}

// showAsked prints lines on standard error before a question. A failure is returned: a person is
// never asked about what was not shown.
func (e *env) showAsked(lines []string) error {
	tw := tabwriter.NewWriter(e.err, 0, 0, 2, ' ', 0)
	printLines(tw, lines)
	if err := tw.Flush(); err != nil {
		return notConfirmed{fmt.Errorf("showing what would be recorded: %w; nothing was sent", err)}
	}
	return nil
}

const revokeRuleSentence = "This records the rule's end, by you. The rule approves no further plan. A plan it approved since the last recovery " +
	"and not yet committed can no longer run. A committed operation is not stopped, and a plan a person approved after a recovery is not affected."

// ruleRevoke is rule revoke <rule> --reason: the rule and what its end records go to standard error,
// then one question. With an end already recorded a first send asks nothing; a repeat is sent, since
// the attempt it repeats may be what ended the rule.
func (e *env) ruleRevoke(args []string) (err error) {
	var reason given
	var rf repeatFlags
	pos, err := e.parse("rule revoke", args, 1, func(fs *flag.FlagSet) {
		fs.Var(&reason, "reason", "")
		rf.flags(fs)
	})
	if err != nil {
		return err
	}
	if err := ruleReason(reason.v); err != nil {
		return err
	}
	if e.noInput {
		return notConfirmed{errors.New("rule revoke asks for your y, which --no-input forbids; nothing was sent")}
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return err
	}
	c, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = joinStoredSave(err, c.Save()) }()
	path := "/approval-rules/" + url.PathEscape(pos[0])
	body, _ := json.Marshal(apitypes.ReasonInput{Reason: reason.v})
	w := &client.Write{Method: http.MethodPost, Path: path + "/revocations", Body: body, Repeat: rp, HumanOnly: true,
		Check: "rule show " + client.ShellWord(pos[0]),
		Read: func(c *client.Client) (string, error) {
			var now apitypes.ApprovalRuleBody
			err := getJSON(c, path, &now)
			end := "none"
			if now.End != nil {
				end = string(now.End.Cause)
			}
			return sf("GET /api/v1%s shows state %s, end %s", path, now.State, end), err
		}}
	// shown reads the rule and prints it on standard error, as one epoch's reads.
	shown := func(c *client.Client) (*apitypes.ApprovalRuleBody, error) {
		r, err := c.Get(path)
		if err != nil {
			return nil, err
		}
		v, err := decode[apitypes.ApprovalRuleBody](c, r.Body)
		if err != nil {
			return nil, err
		}
		if v[0].Id != pos[0] {
			return nil, ef("GET /api/v1%s answered rule %s; nothing is shown and nothing was sent", path, v[0].Id)
		}
		lines, change := snapshot(c, r, func() []string { return ruleLines(e.newRuleNames(c, c.GetOnce), &v[0]) })
		if change != "" {
			return nil, notConfirmed{ef("%s while the rule was read; nothing is shown and nothing was sent", change)}
		}
		return &v[0], e.showAsked(lines)
	}
	err = e.writeWith(c, func(c *client.Client) error {
		if err := ruleGateRead(c); err != nil {
			return err
		}
		r, err := shown(c)
		if err != nil {
			return err
		}
		if rp == nil && r.End != nil {
			return errors.New(ruleEnded)
		}
		if err := e.showAsked([]string{revokeRuleSentence}); err != nil {
			return err
		}
		w.ReadsFrom(c)
		return e.confirmYes("Revoke it?")
	}, w, func(c *client.Client, r *client.Response) ([]string, error) {
		var x apitypes.ApprovalRuleRevocationBody
		if err := json.Unmarshal(r.Body, &x); err != nil || e.output != "table" {
			return nil, err
		}
		by := e.newRuleNames(c, c.GetOnce).person(x.RevokedBy)
		return []string{sf("Revocation of rule %s recorded by %s (%s), act %s.", x.Rule, by, x.Role, x.Act)}, nil
	})
	var p *client.Problem
	if !errors.As(err, new(*client.Unknown)) && errors.As(err, &p) && p.Code() == "conflict" && p.Doc["request"] == nil {
		// The rule is read again, so the end that refused this one is shown.
		if _, serr := shown(c); serr != nil {
			tf(e.err, "the rule cannot be read again: %v\n", serr)
		}
	}
	return ruleRefused(err, "revoke", nil)
}

// ruleReason checks --reason: 1 to 1024 bytes, not blank (persistence-api.md §10.3.3).
func ruleReason(reason string) error {
	if strings.TrimSpace(reason) == "" || len(reason) > 1024 {
		return usageError{errors.New("--reason: give a reason of 1 to 1024 bytes, not blank; nothing was sent")}
	}
	return nil
}
