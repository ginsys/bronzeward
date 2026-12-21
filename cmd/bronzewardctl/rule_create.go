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
	"time"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// rule create (operator-experience.md §5.10 "Writing a rule" and "The command"): the choices come
// from flags, the content from what a release composes or by identifier. What the rule will approve
// goes to standard error with one question; only y or yes writes it. A repeat of an unknown outcome
// gives everything by identifier and resolves nothing again (client-contracts.md §3.2 item 4).

const (
	maxRuleContent = 256
	maxRuleExpiry  = 30 * 24 * time.Hour
	ruleExpiry     = 7 * 24 * time.Hour
)

// repeated collects the values of a flag given more than once.
type repeated []string

func (r *repeated) String() string     { return "" }
func (r *repeated) Set(v string) error { *r = append(*r, v); return nil }

// ruleChoices is what rule create was asked to write.
type ruleChoices struct {
	cluster, operation, release, reason string
	allWorkers                          bool
	machines, composedBy                []string
	profiles, fragments                 []string
	expires                             int                          // seconds
	window                              *apitypes.ApprovalRuleWindow // nil for a rule that sends at once
}

// byIdentifier reports whether every revision is given by identifier, so that no release is read.
func (ch *ruleChoices) byIdentifier() bool {
	return len(ch.composedBy) == 0 && !slices.ContainsFunc(ch.profiles, func(v string) bool { return !strings.HasPrefix(v, "prv_") }) &&
		!slices.ContainsFunc(ch.fragments, func(v string) bool { return !strings.HasPrefix(v, "frv_") })
}

// commaList is the values of a comma-separated flag, each once, in the order given.
func commaList(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func once(list []string) []string {
	var out []string
	for _, s := range list {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// ruleParse reads and checks rule create's flags: nothing has been read or sent for them.
func (e *env) ruleParse(args []string) (*ruleChoices, *client.Repeat, error) {
	var ch ruleChoices
	var machines, composedBy string
	var profiles, fragments repeated
	var reason given
	var expires seconds
	var rf repeatFlags
	var wf ruleWindowFlags
	if _, err := e.parse("rule create", args, 0, func(fs *flag.FlagSet) {
		wf.flags(fs)
		fs.StringVar(&ch.cluster, "cluster", "", "")
		fs.StringVar(&ch.operation, "operation", "", "")
		fs.BoolVar(&ch.allWorkers, "all-workers", false, "")
		fs.StringVar(&machines, "machine", "", "")
		fs.StringVar(&composedBy, "composed-by", "", "")
		fs.Var(&profiles, "profile", "")
		fs.Var(&fragments, "fragment", "")
		fs.StringVar(&ch.release, "release", "", "")
		fs.Var(&expires, "expires-in", "")
		fs.Var(&reason, "reason", "")
		rf.flags(fs)
	}); err != nil {
		return nil, nil, err
	}
	ch.machines, ch.composedBy = commaList(machines), commaList(composedBy)
	ch.profiles, ch.fragments, ch.reason = once(profiles), once(fragments), reason.v
	ch.expires = int(ruleExpiry / time.Second)
	if expires.n != nil {
		ch.expires = *expires.n
	}
	refuse := func(format string, a ...any) error { return usageError{ef(format+"; nothing was sent", a...)} }
	// The printed input of a repeat escapes a control character, so it could not give the same request
	// again; no name or identifier holds one.
	for _, f := range []struct {
		name   string
		values []string
	}{{"--cluster", []string{ch.cluster}}, {"--machine", ch.machines}, {"--profile", ch.profiles}, {"--fragment", ch.fragments}} {
		if slices.ContainsFunc(f.values, func(v string) bool { return client.Printable(v) != v }) {
			return nil, nil, refuse("%s holds a control character", f.name)
		}
	}
	switch {
	case ch.cluster == "":
		return nil, nil, refuse("rule create needs --cluster")
	case ch.operation != string(apitypes.ApprovalRuleInputOperationAdopt) && ch.operation != string(apitypes.ApprovalRuleInputOperationApplyConfig):
		return nil, nil, refuse("--operation: give adopt or apply-config")
	case ch.allWorkers == (len(ch.machines) > 0):
		return nil, nil, refuse("give --all-workers or --machine, one of them")
	case (len(ch.composedBy) > 0) == (len(ch.profiles)+len(ch.fragments) > 0):
		return nil, nil, refuse("give --composed-by, or --profile and --fragment, one of the two ways")
	}
	var err error
	if ch.window, err = wf.window(ch.operation); err != nil {
		return nil, nil, err
	}
	if err := ruleReason(ch.reason); err != nil {
		return nil, nil, err
	}
	if ch.expires > int(maxRuleExpiry/time.Second) {
		return nil, nil, refuse("--expires-in: at most 720h")
	}
	if slices.ContainsFunc(ch.profiles, func(v string) bool { return strings.HasPrefix(v, "frv_") }) {
		return nil, nil, refuse("--profile takes a name or a prv_ ID")
	}
	if slices.ContainsFunc(ch.fragments, func(v string) bool { return strings.HasPrefix(v, "prv_") }) {
		return nil, nil, refuse("--fragment takes a name or a frv_ ID")
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return nil, nil, err
	}
	// A name resolved now can stand for another revision or machine than the first attempt took, and
	// a changed body executes where that attempt left no record (§8.4 item 4).
	if rp != nil && (!strings.HasPrefix(ch.cluster, "cl_") || slices.ContainsFunc(ch.machines, func(m string) bool { return !isMachineID(m) }) ||
		!ch.byIdentifier() || ch.release != "" || expires.n == nil) {
		return nil, nil, refuse("a repeat of rule create gives the cluster, the machines and the content by identifier and --expires-in, as the outcome-unknown block printed them, without --release and --composed-by")
	}
	if ch.byIdentifier() {
		if ch.release != "" {
			return nil, nil, refuse("every revision is given by identifier, so no release is read: leave out --release")
		}
		if err := ruleCount(len(ch.profiles) + len(ch.fragments)); err != nil {
			return nil, nil, err
		}
	}
	return &ch, rp, nil
}

// ruleCount checks the number of revisions of a rule.
func ruleCount(n int) error {
	switch {
	case n == 0:
		return usageError{errors.New("no revision is chosen: a rule lists at least one; nothing was sent")}
	case n > maxRuleContent:
		return usageError{fmt.Errorf("a rule holds at most %d revisions, and %d are chosen; nothing was sent", maxRuleContent, n)}
	}
	return nil
}

// ruleDraft is a rule as it is about to be written: the choices resolved to identifiers, and what the
// summary says of them.
type ruleDraft struct {
	cluster  string   // identifier
	machines []string // identifiers, nil for every worker
	content  []string // profile revisions, then fragment revisions
	// release is the release the content was read from, nil when every revision was given by
	// identifier; newest says that the client chose it.
	release  *apitypes.ReleaseBody
	newest   bool
	coverage []string
}

// ruleCreate is rule create.
func (e *env) ruleCreate(args []string) (err error) {
	ch, rp, err := e.ruleParse(args)
	if err != nil {
		return err
	}
	if e.noInput {
		return notConfirmed{errors.New("rule create asks for your y, which --no-input forbids; nothing was sent")}
	}
	var names *ruleNames
	w := &client.Write{Method: http.MethodPost, Path: "/approval-rules", Repeat: rp, HumanOnly: true, Check: "rule list", NeedsRevision: ruleWindowNeeds(ch.window)}
	prep := func(c *client.Client) error {
		if err := serverRead(c); err != nil {
			return err
		}
		if err := ruleWindowServed(c, ch.window); err != nil {
			return err
		}
		moves := c.EpochMoves()
		names = e.newRuleNames(c, c.Get)
		d, err := ruleResolve(names, ch, rp != nil)
		if err != nil {
			return err
		}
		in := apitypes.ApprovalRuleInput{Cluster: d.cluster, Content: d.content, ExpiresInSeconds: ch.expires,
			Operation: apitypes.ApprovalRuleInputOperation(ch.operation), Reason: ch.reason, Window: ch.window}
		if ch.allWorkers {
			in.AllWorkers = &ch.allWorkers
		} else {
			in.Machines = &d.machines
		}
		if w.Body, err = json.Marshal(in); err != nil {
			return err
		}
		w.Check = "rule list --cluster " + client.ShellWord(d.cluster)
		ruleRepeat(e.typed, ch, d)
		w.Read = func(c *client.Client) (string, error) {
			return find(c, "/approval-rules?"+url.Values{"cluster": {d.cluster}}.Encode(), "rule of this operation with this reason", func(r apitypes.ApprovalRuleBody) string {
				same := r.Reason == ch.reason && string(r.Operation) == ch.operation
				return map[bool]string{true: "the rule " + r.Id + " of this operation with this reason"}[same]
			})
		}
		lines := append(ruleSummary(names, d), ruleSentence(names, ch, d, time.Now()))
		if c.EpochMoves() != moves {
			return notConfirmed{errors.New("the epoch changed while the content was read, so nothing is shown and nothing was sent; run the command again")}
		}
		if err := e.showAsked(lines); err != nil {
			return err
		}
		w.ReadsFrom(c)
		return e.confirmWrite(c, w, "Answering y writes it. Write it?")
	}
	c, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = joinStoredSave(err, c.Save()) }()
	err = e.writeWith(c, prep, w, func(_ *client.Client, r *client.Response) ([]string, error) {
		var x apitypes.ApprovalRuleBody
		if err := json.Unmarshal(r.Body, &x); err != nil || e.output != "table" {
			return nil, err
		}
		return []string{sf("Written: %s, ends %s. Read it with: bronzewardctl rule show ", x.Id, minute(x.ExpiresAt)) + client.ShellWord(x.Id)}, nil
	})
	return ruleRefused(err, "create", names)
}

// ruleRepeat puts into the command what an exact repeat gives in place of what was typed: every cluster,
// machine and revision by identifier and the expiry as sent (§5.10 "The command").
func ruleRepeat(cmd *command, ch *ruleChoices, d *ruleDraft) {
	cmd.drop("release", "composed-by")
	cmd.set("cluster", d.cluster)
	if ch.allWorkers {
		cmd.drop("machine")
	} else {
		cmd.set("machine", strings.Join(d.machines, ","))
	}
	var fragments, profiles []string
	for _, id := range d.content {
		if strings.HasPrefix(id, "prv_") {
			profiles = append(profiles, id)
		} else {
			fragments = append(fragments, id)
		}
	}
	cmd.set("fragment", fragments...)
	cmd.set("profile", profiles...)
	cmd.set("expires-in", (time.Duration(ch.expires) * time.Second).String())
}

// ruleResolve turns the choices into identifiers, refusing before anything is written what the
// reads show cannot be meant. A repeat gave identifiers and is not judged again.
func ruleResolve(n *ruleNames, ch *ruleChoices, repeat bool) (*ruleDraft, error) {
	d := &ruleDraft{cluster: ch.cluster}
	if !repeat {
		cl, err := ruleCluster(n.c, ch.cluster)
		if err != nil {
			return nil, err
		}
		d.cluster = cl.Id
		n.clusters[cl.Id] = ruleName{name: cl.Name}
	}
	if repeat {
		d.machines = ch.machines
		d.content = append(slices.Clone(ch.profiles), ch.fragments...)
		return d, nil
	}
	byID := ch.byIdentifier()
	var machines []apitypes.MachineBody // the cluster's
	if !ch.allWorkers || !byID {
		items, err := n.c.List("/machines?limit=500")
		if err != nil {
			return nil, err
		}
		all, err := decode[apitypes.MachineBody](n.c, items...)
		if err != nil {
			return nil, err
		}
		for _, m := range all {
			if m.Cluster == d.cluster {
				machines = append(machines, m)
				n.machines[m.Id] = ruleName{name: machineLabelOf(&m)}
			}
		}
	}
	var chosen []apitypes.MachineBody
	for _, ref := range ch.machines {
		m := findMachine(machines, ref)
		switch {
		case m == nil:
			return nil, usageError{ef("%s is not a machine of cluster %s; nothing was sent", ref, n.cluster(d.cluster))}
		case m.Role == nil || *m.Role != apitypes.MachineBodyRoleWorker:
			role := "no role"
			if m.Role != nil {
				role = string(*m.Role)
			}
			return nil, usageError{ef("%s reads %s, not worker: a rule names workers only; nothing was sent", machineLabelOf(m), role)}
		}
		if !slices.Contains(d.machines, m.Id) {
			d.machines, chosen = append(d.machines, m.Id), append(chosen, *m)
		}
	}
	if byID {
		d.content = append(slices.Clone(ch.profiles), ch.fragments...)
		return d, nil
	}
	rel, newest, err := ruleRelease(n, ch.release, d.cluster)
	if err != nil {
		return nil, err
	}
	d.release, d.newest = rel, newest
	covered := func(id string) bool {
		return slices.ContainsFunc(rel.Machines, func(m apitypes.ReleaseMachineBody) bool { return m.Machine == id })
	}
	if ch.allWorkers {
		// For every worker, the content is that of the release's machines that read worker.
		for _, rm := range rel.Machines {
			if m := findMachine(machines, rm.Machine); m != nil && m.Role != nil && *m.Role == apitypes.MachineBodyRoleWorker {
				chosen = append(chosen, *m)
			}
		}
	}
	composed, err := compose(n, rel, chosen)
	if err != nil {
		return nil, err
	}
	var content []string
	if len(ch.composedBy) > 0 {
		from := chosen
		if !slices.Equal(ch.composedBy, []string{"all"}) {
			from = nil
			for _, ref := range ch.composedBy {
				m := findMachine(chosen, ref)
				switch {
				case m == nil:
					return nil, usageError{ef("%s is not a machine this rule is for; nothing was sent", ref)}
				case !covered(m.Id):
					return nil, usageError{ef("release %s does not cover %s, so it composes nothing for it; nothing was sent", rel.Id, machineLabelOf(m))}
				}
				from = append(from, *m)
			}
		}
		for _, m := range from {
			content = append(content, composed[m.Id]...)
		}
	} else {
		for _, want := range []struct {
			kind, flag string
			refs       []string
		}{{"profile", "--profile", ch.profiles}, {"fragment", "--fragment", ch.fragments}} {
			for _, ref := range want.refs {
				id, err := composedName(n, composed, chosen, want.kind, want.flag, ref)
				if err != nil {
					return nil, err
				}
				content = append(content, id)
			}
		}
	}
	content = once(content)
	// Profiles first, then fragments, each in the order chosen: the order a repeat's flags can give again.
	for _, kind := range []string{"prv_", "frv_"} {
		for _, id := range content {
			if strings.HasPrefix(id, kind) {
				d.content = append(d.content, id)
			}
		}
	}
	if err := ruleCount(len(d.content)); err != nil {
		return nil, err
	}
	for _, m := range chosen {
		d.coverage = append(d.coverage, coverageLine(n, machineLabelOf(&m), covered(m.Id), composed[m.Id], d.content))
	}
	return d, nil
}

// findMachine is the machine of list that ref names, by identifier or by name.
func findMachine(list []apitypes.MachineBody, ref string) *apitypes.MachineBody {
	for i, m := range list {
		if m.Id == ref || !isMachineID(ref) && m.Name != nil && *m.Name == ref {
			return &list[i]
		}
	}
	return nil
}

// ruleRelease is the release content is read from: the one named, which must be the cluster's, else
// the cluster's newest by publication time. GET /releases has no cluster filter, so every page is read.
func ruleRelease(n *ruleNames, id, cluster string) (*apitypes.ReleaseBody, bool, error) {
	if id != "" {
		var rel apitypes.ReleaseBody
		if err := getJSON(n.c, "/releases/"+url.PathEscape(id), &rel); err != nil {
			return nil, false, err
		}
		if rel.Cluster != cluster {
			return nil, false, usageError{ef("release %s is not a release of cluster %s; nothing was sent", id, n.cluster(cluster))}
		}
		return &rel, false, nil
	}
	items, err := n.c.List("/releases?limit=500")
	if err != nil {
		return nil, false, err
	}
	all, err := decode[apitypes.ReleaseBody](n.c, items...)
	if err != nil {
		return nil, false, err
	}
	var newest *apitypes.ReleaseBody
	for i, r := range all {
		if r.Cluster == cluster && (newest == nil || r.PublishedAt.After(newest.PublishedAt) || r.PublishedAt.Equal(newest.PublishedAt) && r.Id > newest.Id) {
			newest = &all[i]
		}
	}
	if newest == nil {
		return nil, false, usageError{ef("cluster %s has no release to read content from; give revisions by identifier; nothing was sent", n.cluster(cluster))}
	}
	return newest, true, nil
}

// compose is what rel composes for each of machines, matched as the server matches a rule
// (internal/api/matching.go, composedSQL): the assignment revision's profiles, each profile
// revision's pinned fragments, and the assignment's own fragments, a name standing for the release's
// source of that kind and name that is the cluster's own or an adopted shared one, a fragment's in
// the layer the assignment selects it in. A machine the release does not cover composes nothing. A
// read that fails is named, and no content of that machine is offered.
func compose(n *ruleNames, rel *apitypes.ReleaseBody, machines []apitypes.MachineBody) (map[string][]string, error) {
	assignments := map[string]apitypes.AssignmentRevisionBody{}
	var lost []error // assignment reads that failed: whose assignment they were is not known
	for _, s := range rel.Sources {
		if s.Kind != "assignment" || s.Revision == nil {
			continue
		}
		var a apitypes.AssignmentRevisionBody
		if err := n.get("/assignment-revisions/"+url.PathEscape(*s.Revision), &a); err != nil {
			lost = append(lost, err)
			continue
		}
		assignments[a.Machine] = a
	}
	// source is the revisions of the release's sources of kind that name and layer stand for.
	source := func(kind, name, layer string) ([]*ruleRevisionRead, error) {
		var hits []*ruleRevisionRead
		var failed []error
		for _, s := range rel.Sources {
			own := s.Scope == "cluster" || s.AdoptionRevision != nil
			if s.Kind != kind || s.Revision == nil || kind == "fragment" && !own {
				continue
			}
			switch r := n.revision(*s.Revision); {
			case r.err != nil:
				failed = append(failed, r.err)
			case r.name == name && (kind != "fragment" || r.layer == layer):
				hits = append(hits, r)
			}
		}
		switch {
		case len(hits) > 0:
			return hits, nil
		case len(failed) > 0:
			return nil, errors.Join(failed...)
		}
		return nil, fmt.Errorf("release %s names no source of the %s %s", rel.Id, kind, name)
	}
	out := map[string][]string{}
	var errs []error
	for _, m := range machines {
		if !slices.ContainsFunc(rel.Machines, func(r apitypes.ReleaseMachineBody) bool { return r.Machine == m.Id }) {
			continue
		}
		a, ok := assignments[m.Id]
		if !ok {
			if len(lost) > 0 {
				errs = append(errs, ef("%s: %w", machineLabelOf(&m), errors.Join(lost...)))
			}
			continue
		}
		var items []string
		var failed []error
		pin := func(id string) {
			if r := n.revision(id); r.err != nil {
				failed = append(failed, r.err)
			} else {
				items = append(items, id)
			}
		}
		for _, name := range a.Profiles {
			hits, err := source("profile", name, "")
			if err != nil {
				failed = append(failed, err)
				continue
			}
			for _, p := range hits {
				items = append(items, p.id)
				for _, f := range p.pins {
					pin(f)
				}
			}
		}
		for _, layer := range []string{"global", "site", "cluster", "role", "workload", "override"} {
			for _, name := range a.Fragments[layer] {
				hits, err := source("fragment", name, layer)
				if err != nil {
					failed = append(failed, err)
					continue
				}
				for _, f := range hits {
					items = append(items, f.id)
				}
			}
		}
		if len(failed) > 0 {
			errs = append(errs, ef("%s: %w", machineLabelOf(&m), errors.Join(failed...)))
			continue
		}
		out[m.Id] = once(items)
	}
	if len(errs) > 0 {
		return nil, ef("what release %s composes cannot be read, so nothing was sent:\n%w", rel.Id, errors.Join(errs...))
	}
	return out, nil
}

// composedName is the revision ref stands for: itself when it is an identifier, else the one
// revision of kind the release composes under that name for the chosen machines.
func composedName(n *ruleNames, composed map[string][]string, chosen []apitypes.MachineBody, kind, flagName, ref string) (string, error) {
	if strings.HasPrefix(ref, "prv_") || strings.HasPrefix(ref, "frv_") {
		return ref, nil
	}
	var hits []*ruleRevisionRead
	for _, m := range chosen {
		for _, id := range composed[m.Id] {
			if r := n.revision(id); r.kind == kind && r.name == ref && !slices.Contains(hits, r) {
				hits = append(hits, r)
			}
		}
	}
	switch len(hits) {
	case 0:
		return "", usageError{ef("the release composes no %s named %s for the chosen machines; nothing was sent", kind, ref)}
	case 1:
		return hits[0].id, nil
	}
	var each []string
	for _, r := range hits {
		each = append(each, r.id+" (saved "+r.savedAt()+")")
	}
	count := fmt.Sprint(len(hits))
	if len(hits) == 2 {
		count = "two"
	}
	return "", usageError{ef("%s stands for %s revisions: %s; give one by its ID with %s; nothing was sent", ref, count, strings.Join(each, ", "), flagName)}
}

// coverageLine says whether the release composes only listed revisions for a machine. It judges this
// release's content alone, and never keeps the question from being asked.
func coverageLine(n *ruleNames, machine string, covered bool, composed, listed []string) string {
	if !covered {
		return sf("%s: this release does not cover it.", machine)
	}
	if len(composed) == 0 {
		return sf("%s: this release composes no profile or fragment revision for it.", machine)
	}
	var missing []string
	for _, id := range composed {
		if !slices.Contains(listed, id) {
			r := n.revision(id)
			missing = append(missing, r.label()+" (saved "+r.savedAt()+")")
		}
	}
	if len(missing) == 0 {
		return sf("%s: this release composes only listed revisions.", machine)
	}
	return sf("%s: not listed: %s.", machine, strings.Join(missing, ", "))
}

// ruleSummary is the release, the chosen revisions, each profile followed by the chosen fragments it
// pins, and the coverage lines.
func ruleSummary(n *ruleNames, d *ruleDraft) []string {
	var head string
	if rel := d.release; rel == nil {
		head = "Content:"
	} else {
		of := " of "
		if d.newest {
			of = ", the newest of "
		}
		head = sf("Content from release %s%s%s, published %s by %s:", rel.Id, of, n.cluster(d.cluster), minute(rel.PublishedAt), n.person(rel.PublishedBy.Principal))
	}
	var rows, done []string
	row := func(id, pinnedBy string) {
		if slices.Contains(done, id) {
			return
		}
		done = append(done, id)
		r := n.revision(id)
		line := sf("  %s\t%s\tsaved %s\t%s", r.kind, r.label(), r.savedAt(), id)
		if pinnedBy != "" {
			line += sf("  pinned by %s", pinnedBy)
		}
		rows = append(rows, line)
	}
	for _, id := range d.content {
		if p := n.revision(id); p.kind == "profile" {
			row(id, "")
			for _, f := range p.pins {
				if slices.Contains(d.content, f) {
					row(f, p.label())
				}
			}
		}
	}
	for _, id := range d.content {
		row(id, "")
	}
	return slices.Concat([]string{head}, rows, d.coverage)
}

// ruleSentence is the one sentence group the question follows (§5.10 "Writing a rule" step 8), built
// from the choices.
func ruleSentence(n *ruleNames, ch *ruleChoices, d *ruleDraft, now time.Time) string {
	cluster := n.cluster(d.cluster)
	machines := "any worker of " + cluster + ", one added later included"
	if !ch.allWorkers {
		var each []string
		for _, id := range d.machines {
			each = append(each, n.machine(id))
		}
		if last := len(each) - 1; last > 0 {
			each = []string{strings.Join(each[:last], ", ") + " or " + each[last]}
		}
		machines = strings.Join(each, "") + " of " + cluster
	}
	chosen := "the revision chosen here"
	if len(d.content) > 1 {
		chosen = fmt.Sprintf("among the %d chosen here", len(d.content))
	}
	lasts := time.Duration(ch.expires) * time.Second
	kind := "a plan to apply without a reboot"
	when := "when its release composes at least one profile or fragment revision for that machine, every one it composes is " + chosen +
		", and it keeps the machine's applied import. The controller then sends it when its gates allow."
	if ch.window != nil {
		when += " " + ruleWindowSentence(ch.window)
	}
	if ch.operation == string(apitypes.ApprovalRuleInputOperationAdopt) {
		kind = "a plan to adopt a machine"
		when = "when every profile and fragment revision its release composes for that machine is " + chosen +
			", a machine for which it composes none included. The adoption changes nothing on the machine, and no rule approves the adoption of a drifted machine."
	}
	return sf("This records a standing approval rule written by you. For %s from when it is recorded (until about %s), %s made for %s, "+
		"by anyone who can make one, is approved as it is made, with no person looking at it, %s The imported configuration and the hostname "+
		"filled from the machine's name are not part of the list, and a release that drops some of the chosen revisions, or reorders the "+
		"machine's own fragments, still fits. No rule approves a plan that already exists, a revert, a reboot, a control plane machine's plan, "+
		"or the plans of the apply page, \"Adopt these machines\" and bronzewardctl apply. The rule ends when it expires, when a warden "+
		"revokes it, or when the server sees that you no longer hold warden or your access is revoked; after a recovery it approves nothing.",
		lasting(lasts), now.Add(lasts).UTC().Format("2 Jan 2006 15:04 UTC"), kind, machines, when)
}

// lasting is a rule's life in words: whole days, else the duration without its zero parts.
func lasting(d time.Duration) string {
	const day = 24 * time.Hour
	switch {
	case d == day:
		return "1 day"
	case d%day == 0:
		return fmt.Sprintf("%d days", d/day)
	}
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}
