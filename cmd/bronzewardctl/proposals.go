package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"text/tabwriter"

	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// The proposal commands (operator-experience.md §5.11, persistence-api.md §3.2.4): list shows what the
// machines of a cluster repeat, show prints one proposal's settings through the pager of import review, and
// accept puts the proposals a person confirms into a draft. The client compares nothing and decides nothing: it
// shows what the server answers and sends the choice back with the fingerprint it read.

// maxAccepted is the most proposals one acceptance takes (persistence-api.md §3.2.4): the group of every
// machine and one for each role.
const maxAccepted = 3

func (e *env) proposalCmd(args []string) error {
	v, rest, err := e.verb("proposal", args, verbsOf("proposal")...)
	if err != nil {
		return err
	}
	switch v {
	case "list":
		return e.proposalList(rest)
	case "show":
		return e.proposalShow(rest)
	}
	return e.proposalAccept(rest)
}

// proposalSet is what a read of a cluster's proposals gave: the answer, with the epoch it was read at, and the
// names of the cluster's machines. It holds the text of the settings, so it is held in memory only.
type proposalSet struct {
	cluster apitypes.ClusterBody
	body    apitypes.ProposalsBody
	epoch   string
	moves   int
	names   map[string]string
	// namesErr is why the machine list could not be read, nil when it was: list and show then show no machine at all,
	// since a machine's identifier is not a name a person is shown beside the settings.
	namesErr error
	sel      *client.Context // the context the commands its lines name
}

// machine is a machine's name, or its address where it has none, or "a machine" where the machine list gave neither: it was
// not read, or it does not hold the machine.
func (s *proposalSet) machine(id string) string {
	if n := s.names[id]; n != "" {
		return n
	}
	return "a machine"
}

// machinesWords is a count of machines: "1 machine", "4 machines".
func machinesWords(n int) string {
	if n == 1 {
		return "1 machine"
	}
	return fmt.Sprintf("%d machines", n)
}

// readProposals reads the proposals of the cluster ref names (GET /clusters/{id}/proposals, author, human only) and
// the names of the cluster's machines. The answer is no resource a client may keep: it is read each time. Where the machine
// list cannot be read, a command that needs the names (needNames) gets that failure, and the others get the proposals with
// namesErr set. A Ctrl-C is never taken for a list that could not be read.
func readProposals(c *client.Client, command, ref string, needNames bool) (*proposalSet, error) {
	// Reading the server refuses one below client.MinRevision before any other request.
	if _, _, err := c.Server(); err != nil {
		return nil, err
	}
	cl, at, err := clusterByRef(c, ref)
	if err != nil {
		return nil, err
	}
	path := "/clusters/" + url.PathEscape(cl.Id) + "/proposals"
	r, err := c.Get(path)
	if err != nil {
		return nil, err
	}
	// An acceptance is bound to the lookup of the cluster, so that an epoch change from there on writes nothing.
	s := &proposalSet{cluster: cl, epoch: at.epoch, moves: at.moves, names: map[string]string{}, sel: c.Context}
	err = json.Unmarshal(r.Body, &s.body)
	clear(r.Body)
	if err != nil {
		return nil, fmt.Errorf("GET /api/v1%s cannot be read: %w", path, err)
	}
	if err := s.readNames(c); err != nil {
		if errors.As(err, new(*client.Interrupted)) {
			return nil, err
		}
		if needNames {
			return nil, fmt.Errorf("the names of the machines could not be read, and %s needs them; nothing was sent: %w", command, err)
		}
		s.namesErr = err
	}
	return s, nil
}

// readNames reads the names of the cluster's machines.
func (s *proposalSet) readNames(c *client.Client) error {
	items, err := c.List("/machines?limit=500")
	if err != nil {
		return err
	}
	all, err := decode[apitypes.MachineBody](c, items...)
	if err != nil {
		return err
	}
	for i, m := range all {
		if m.Cluster == s.cluster.Id {
			s.names[m.Id] = machineLabelOf(&all[i])
		}
	}
	return nil
}

// noteNames says on standard error that the machine names could not be read, when they could not: the proposals follow
// without a machine, and accepting needs the names.
func (s *proposalSet) noteNames(w io.Writer) {
	if s.namesErr != nil {
		fmt.Fprintf(w, "Machine names could not be read (%s), so no machine is named below. Run this again to show them. Accepting needs them.\n", client.Shown(s.namesErr))
	}
}

// clusterFlag is the one flag of every proposal command.
func (e *env) clusterFlag(name string, args []string, n int, extra func(*flag.FlagSet)) (string, []string, error) {
	var cluster string
	pos, err := e.parse(name, args, n, func(fs *flag.FlagSet) {
		fs.StringVar(&cluster, "cluster", "", "")
		if extra != nil {
			extra(fs)
		}
	})
	if err != nil {
		return "", nil, err
	}
	if cluster == "" {
		return "", nil, usageError{fmt.Errorf("%s needs --cluster; nothing was read", name)}
	}
	return cluster, pos, nil
}

// proposalList is proposal list: a line for each proposal and for each machine left out, and no text of any
// base. The answer is printed without its document and differences members at any depth, which -o json and
// yaml print too, so that a pipe holds no text that could hold a value nobody marked.
func (e *env) proposalList(args []string) (err error) {
	ref, _, err := e.clusterFlag("proposal list", args, 0, nil)
	if err != nil {
		return err
	}
	c, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, c.Save()) }()
	s, err := readProposals(c, "proposal list", ref, false)
	if err != nil {
		return err
	}
	s.noteNames(e.err)
	lines, err := s.listLines()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(s.body)
	if err != nil {
		return err
	}
	if raw, err = withoutText(raw); err != nil {
		return err
	}
	return e.emit(raw, func(tw *tabwriter.Writer) {
		for _, l := range lines {
			fmt.Fprintln(tw, l)
		}
	})
}

// withoutText is the answer with no member named document or differences, wherever it is: the members that
// can hold the text of a base or a place in it (compilation §6.2).
func withoutText(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var strip func(any)
	strip = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			delete(x, "document")
			delete(x, "differences")
			for _, m := range x {
				strip(m)
			}
		case []any:
			for _, m := range x {
				strip(m)
			}
		}
	}
	strip(v)
	return json.Marshal(v)
}

// who is whom a proposal is for.
func who(layer string, role string) string {
	switch {
	case layer == string(apitypes.ProposalLayerCluster):
		return "all machines"
	case role == string(apitypes.ProposalRoleControlplane):
		return "control plane machines"
	case role == string(apitypes.ProposalRoleWorker):
		return "workers"
	}
	return layer + " " + role
}

func roleOf(r *apitypes.ProposalRole) string {
	if r == nil {
		return ""
	}
	return string(*r)
}

func notOfferedRoleOf(r *apitypes.ProposalNotOfferedRole) string {
	if r == nil {
		return ""
	}
	return string(*r)
}

// settingCount is the number of settings a fragment's text holds: its scalar values, a value in a list each.
// web/src/setting-count-cases.json holds the cases both clients are tested on.
func settingCount(text string) (int, error) {
	// A fragment's text can hold several documents (the machine's and a KmsgLogConfig's): each counts.
	dec := yaml.NewDecoder(strings.NewReader(text))
	var count func(*yaml.Node) int
	count = func(n *yaml.Node) int {
		switch n.Kind {
		case 0: // no document at all
			return 0
		case yaml.DocumentNode, yaml.SequenceNode:
			// A document with no content at all (nothing between two ---) holds no setting; a value written null does.
			if n.Kind == yaml.DocumentNode && len(n.Content) == 1 && n.Content[0].Kind == yaml.ScalarNode && n.Content[0].Tag == "!!null" && n.Content[0].Value == "" {
				return 0
			}
			t := 0
			for _, c := range n.Content {
				t += count(c)
			}
			return t
		case yaml.MappingNode:
			t := 0
			for i := 1; i < len(n.Content); i += 2 {
				t += count(n.Content[i])
			}
			return t
		}
		return 1
	}
	total := 0
	for {
		var root yaml.Node
		err := dec.Decode(&root)
		if errors.Is(err, io.EOF) {
			return total, nil
		}
		if err != nil {
			return 0, err
		}
		total += count(&root)
	}
}

func settingsWords(n int) string {
	if n == 1 {
		return "1 setting"
	}
	return fmt.Sprintf("%d settings", n)
}

// joined is names as a sentence part: "a", "a and b", "a, b and c".
func joined(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// covered is the names of the machines a proposal covers.
func (s *proposalSet) covered(p *apitypes.Proposal) []string {
	var out []string
	for _, c := range p.Covers {
		out = append(out, s.machine(c.Machine))
	}
	return out
}

// projectedWords is what the verdicts of a proposal's machines say, which is the same for each.
func projectedWords(n int) string {
	if n == 2 {
		return "projected: same on both"
	}
	return fmt.Sprintf("projected: same on all %d", n)
}

// leftOutWords says why a machine is left out, in the words of operator-experience.md §5.11. The paths of a
// difference are shown only by show; list points to it.
func leftOutWords(x *client.Context, l apitypes.ProposalLeftOut, proposal, cluster string, paths bool) string {
	reason := ""
	if l.Reason != nil {
		reason = string(*l.Reason)
	}
	switch {
	case l.Verdict != nil && *l.Verdict == apitypes.ProposalLeftOutVerdictNotSame:
		if !paths {
			if proposal == "" {
				return "This machine would get different settings."
			}
			return "This machine would get different settings; see " + x.Command("proposal show "+client.ShellWord(proposal)+" --cluster "+client.ShellWord(cluster))
		}
		var places []string
		if l.Differences != nil {
			for _, d := range *l.Differences {
				places = append(places, documentWords(d)+", "+placeWords(d.Path))
			}
		}
		return "This machine would get different settings: " + strings.Join(places, "; ") + "."
	case reason == string(apitypes.ProposalLeftOutReasonUnsupportedReference), reason == string(apitypes.ProposalLeftOutReasonKeyDiffers):
		return "This machine's configuration holds a secret where a comparison of texts cannot decide, so it is left out."
	case reason == "renderer":
		return "This machine's configuration was released for a Talos version that this server does not compose, so the two cannot be compared."
	case reason == string(apitypes.ProposalLeftOutReasonNotComposed):
		return "Bronzeward could not compose this machine's configuration, or not in time."
	case reason == string(apitypes.ProposalLeftOutReasonNotReadable):
		return "You may not read this machine's imported configuration."
	case reason == string(apitypes.ProposalLeftOutReasonReleaseWaits):
		return "A release is waiting to be applied to this machine. Apply it first."
	case reason == string(apitypes.ProposalLeftOutReasonAssignmentFull):
		return "Bronzeward keeps room for one fragment from each group this machine is in, whether or not a proposal is offered for it, and this machine's assignment has no room left for them."
	case reason == string(apitypes.ProposalLeftOutReasonNoApplied):
		return "This machine has no applied configuration yet."
	case reason == string(apitypes.ProposalLeftOutReasonRecoveryModeActive):
		return "This machine's recovery is not accounted for yet."
	}
	return "Left out, reason " + reason + " (this client does not know it)."
}

// whyNotOffered says why a group offers no proposal.
func whyNotOffered(w apitypes.ProposalNotOfferedWhy) string {
	switch w {
	case apitypes.ProposalNotOfferedWhyOneMachine:
		return "Only one machine"
	case apitypes.ProposalNotOfferedWhyNothingCommon:
		return "No setting is shared"
	case apitypes.ProposalNotOfferedWhyTooLarge:
		return "Too large for one fragment"
	case apitypes.ProposalNotOfferedWhyNoneCovered:
		return "Fewer than two machines could be compared as the same"
	}
	return "No proposal, reason " + string(w) + " (this client does not know it)"
}

// listLines are the lines of proposal list.
func (s *proposalSet) listLines() ([]string, error) {
	cluster := s.cluster.Name
	b := &s.body
	lines := []string{sf("Settings that repeat on the machines of %s (projected, texts only: not what a machine receives or runs):", cluster)}
	for i := range b.Proposals {
		p := &b.Proposals[i]
		n, err := settingCount(p.Document)
		if err != nil {
			return nil, fmt.Errorf("the text of proposal %s cannot be read: %w", client.Printable(p.Name), err)
		}
		covers := s.covered(p)
		names := strings.Join(covers, ", ")
		if s.namesErr != nil {
			names = machinesWords(len(covers))
		}
		lines = append(lines, sf("  %s\t%s\t%s\tcovers %s\t%s", p.Name, who(string(p.Layer), roleOf(p.Role)), settingsWords(n), names, projectedWords(len(covers))))
		for _, l := range p.LeftOut {
			lines = append(lines, sf("    left out of %s: %s  %s", p.Name, s.machine(l.Machine), leftOutWords(s.sel, l, p.Name, s.cluster.Id, false)))
		}
	}
	if len(b.Proposals) == 0 {
		lines = append(lines, "  "+s.nothingToPropose())
	}
	for _, g := range b.NotOffered {
		lines = append(lines, sf("  Not offered: %s (%s)  %s", g.Name, who(string(g.Layer), notOfferedRoleOf(g.Role)), whyNotOffered(g.Why)))
		for _, l := range g.LeftOut {
			lines = append(lines, sf("    left out: %s  %s", s.machine(l.Machine), leftOutWords(s.sel, l, g.Name, s.cluster.Id, false)))
		}
	}
	for _, l := range b.LeftOut {
		lines = append(lines, sf("Left out: %s  %s", s.machine(l.Machine), leftOutWords(s.sel, l, "", s.cluster.Id, false)))
	}
	return lines, nil
}

// nothingToPropose is what a cluster with no proposal says.
func (s *proposalSet) nothingToPropose() string {
	if len(s.body.NotOffered) > 0 && !slices.ContainsFunc(s.body.NotOffered, func(g apitypes.ProposalNotOffered) bool {
		return g.Why != apitypes.ProposalNotOfferedWhyNothingCommon && g.Why != apitypes.ProposalNotOfferedWhyOneMachine
	}) {
		return "No setting repeats on enough machines."
	}
	return "Nothing can be proposed now."
}

const (
	proposalNote = "Projected means Bronzeward compared the texts as the proposal would leave them with those of the applied release. " +
		"It does not show what a machine receives or runs, and a change made since, such as a rename or another draft's change, is not in it. " +
		"After publishing, ask the check on each machine; its answer is the one that stands."
	sharedNote = "Accepting makes these settings a fragment, which everyone who can read fragments can read. " +
		"A secret that nobody marked and that Talos does not mark is shared with them. Read the settings first."
)

// pagerText is a proposal as the pager shows it, as its lines: what it is, its settings as text, the machines it
// covers and the machines it leaves out with the places that differ.
func (s *proposalSet) pagerText(p *apitypes.Proposal) ([]string, error) {
	n, err := settingCount(p.Document)
	if err != nil {
		return nil, fmt.Errorf("the text of proposal %s cannot be read: %w", client.Printable(p.Name), err)
	}
	lines := []string{
		fmt.Sprintf("# Proposal %s: for %s, %s", p.Name, who(string(p.Layer), roleOf(p.Role)), settingsWords(n)),
		"# " + sharedNote,
		"# " + proposalNote,
		"# The settings, as the fragment's text:",
	}
	lines = append(lines, strings.Split(strings.TrimSuffix(p.Document, "\n"), "\n")...)
	lines = append(lines, "", "# Covers:")
	if s.namesErr != nil {
		each := ""
		if len(p.Covers) > 1 {
			each = "each "
		}
		lines = append(lines, fmt.Sprintf("#   %s, %sprojected: the same configuration as the release applied to it.", machinesWords(len(p.Covers)), each))
	} else {
		for _, c := range p.Covers {
			lines = append(lines, fmt.Sprintf("#   %s: Projected: the same configuration as the release applied to it.", s.machine(c.Machine)))
		}
	}
	if len(p.LeftOut) > 0 {
		lines = append(lines, "", "# Left out, keeping their own settings:")
		for _, l := range p.LeftOut {
			lines = append(lines, fmt.Sprintf("#   %s: %s", s.machine(l.Machine), leftOutWords(s.sel, l, p.Name, s.cluster.Name, true)))
		}
	}
	return append(lines, ""), nil
}

// terminalOnly checks what show and accept need: the pager on a terminal, with no -o form, and no input that
// the prompt could not read. Nothing has been read when it refuses.
func (e *env) terminalOnly(command string) (*os.File, int, int, error) {
	if err := protectedOn(runtime.GOOS); err != nil {
		return nil, 0, 0, err
	}
	out := e.rawFile()
	switch {
	case e.output != "table":
		return nil, 0, 0, usageError{fmt.Errorf("%s has no -o json or yaml form: it shows the text of the settings on a terminal only; nothing was read", command)}
	case e.noInput || e.tokenStdin:
		return nil, 0, 0, usageError{fmt.Errorf("%s reads keys and answers from the terminal on standard input, so it takes neither --no-input nor --token-stdin; nothing was read", command)}
	case out == nil || !isTerminal(out) || !isTerminal(stdin):
		return nil, 0, 0, usageError{fmt.Errorf("%s shows the text of the settings only when standard input and standard output are a terminal, with no override; nothing was read or written", command)}
	}
	rows, cols, err := screenSize(out, command)
	if err != nil {
		return nil, 0, 0, err
	}
	return out, rows, cols, nil
}

// proposalShow is proposal show: the proposal's text, settings, covered and left out machines, through the
// in-process pager, after the protected-review notice. The text is held in memory only.
func (e *env) proposalShow(args []string) (err error) {
	ref, pos, err := e.clusterFlag("proposal show", args, 1, nil)
	if err != nil {
		return err
	}
	out, rows, cols, err := e.terminalOnly("proposal show")
	if err != nil {
		return err
	}
	c, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, c.Save()) }()
	s, err := readProposals(c, "proposal show", ref, false)
	if err != nil {
		return err
	}
	s.noteNames(e.err)
	var lines []string
	// A group that offers no proposal is named by list too, where its machines would get different settings: show gives the places.
	if g := s.group(pos[0]); g != nil && !slices.ContainsFunc(s.body.Proposals, func(p apitypes.Proposal) bool { return p.Name == pos[0] }) {
		lines = s.groupText(g)
	} else {
		p, err := s.find(pos[0])
		if err != nil {
			return err
		}
		if lines, err = s.pagerText(p); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintln(out, reviewNotice); err != nil {
		return outputFailed{err}
	}
	return e.pager(out, lines, rows, cols)
}

// group is the group of the name that offers no proposal, or nil.
func (s *proposalSet) group(name string) *apitypes.ProposalNotOffered {
	for i := range s.body.NotOffered {
		if s.body.NotOffered[i].Name == name {
			return &s.body.NotOffered[i]
		}
	}
	return nil
}

// groupText is a group that offers no proposal as the pager shows it: why, and the machines it leaves out with the places that differ.
func (s *proposalSet) groupText(g *apitypes.ProposalNotOffered) []string {
	lines := []string{fmt.Sprintf("# No proposal for %s (%s): %s", g.Name, who(string(g.Layer), notOfferedRoleOf(g.Role)), whyNotOffered(g.Why))}
	if len(g.LeftOut) > 0 {
		lines = append(lines, "", "# Left out, keeping their own settings:")
		for _, l := range g.LeftOut {
			lines = append(lines, fmt.Sprintf("#   %s: %s", s.machine(l.Machine), leftOutWords(s.sel, l, g.Name, s.cluster.Name, true)))
		}
	}
	return append(lines, "")
}

// find is the proposal of the name, or a usage error that lists the names offered.
func (s *proposalSet) find(name string) (*apitypes.Proposal, error) {
	var offered []string
	for i := range s.body.Proposals {
		if s.body.Proposals[i].Name == name {
			return &s.body.Proposals[i], nil
		}
		offered = append(offered, s.body.Proposals[i].Name)
	}
	if len(offered) == 0 {
		return nil, usageError{ef("no proposal is named %s: %s of %s offers none now; nothing was sent", name, "the cluster", s.cluster.Name)}
	}
	return nil, usageError{ef("no proposal is named %s in %s; it offers %s; nothing was sent", name, s.cluster.Name, strings.Join(offered, ", "))}
}

// choice is one proposal a person accepts: the proposal, the name of its fragment and the machines it covers
// (by identifier).
type choice struct {
	proposal, name string
	machines       []string
}

// parseChoice reads one <name>[=<fragment name>] or, for a repeat, <name>[=<fragment name>]@<machine>,<machine>.
func parseChoice(arg string) (c choice, hasMachines bool, err error) {
	head, machines, hasMachines := strings.Cut(arg, "@")
	c.proposal, c.name, _ = strings.Cut(head, "=")
	if c.name == "" {
		c.name = c.proposal
	}
	if c.proposal == "" || strings.Contains(c.name, "=") {
		return c, hasMachines, usageError{ef("%s is not <proposal>[=<fragment name>]; nothing was sent", arg)}
	}
	if hasMachines {
		c.machines = commaList(machines)
	}
	return c, hasMachines, nil
}

// acceptFlags are what proposal accept reads.
type acceptFlags struct {
	cluster, draft, fingerprint string
	rf                          repeatFlags
}

// proposalAccept is proposal accept: it reads the proposals again, shows each ticked one, prints what accepting
// does and asks one question; only y or yes writes. A repeat of an unknown outcome gives the machines and the
// fingerprint and reads and asks nothing, since the person confirmed once.
func (e *env) proposalAccept(args []string) (err error) {
	var f acceptFlags
	pos, err := e.parse("proposal accept", args, anyArgs, func(fs *flag.FlagSet) {
		fs.StringVar(&f.cluster, "cluster", "", "")
		fs.StringVar(&f.draft, "draft", "", "")
		fs.StringVar(&f.fingerprint, "fingerprint", "", "")
		f.rf.flags(fs)
	})
	if err != nil {
		return err
	}
	refuse := func(format string, a ...any) error { return usageError{ef(format+"; nothing was sent", a...)} }
	if f.cluster == "" {
		return refuse("proposal accept needs --cluster")
	}
	if len(pos) == 0 || len(pos) > maxAccepted {
		return refuse("proposal accept takes one to %d proposals, each <name> or <name>=<fragment name>, and %d were given", maxAccepted, len(pos))
	}
	var chosen []choice
	repeats := 0
	for _, a := range pos {
		c, with, err := parseChoice(a)
		if err != nil {
			return err
		}
		if with {
			repeats++
		}
		chosen = append(chosen, c)
	}
	rp, err := f.rf.repeat(true)
	if err != nil {
		return err
	}
	switch {
	case repeats != 0 && repeats != len(chosen):
		return refuse("give the machines of every proposal (<name>@<machine>,<machine>) or of none")
	case repeats == 0 && (rp != nil || f.fingerprint != ""):
		return refuse("--fingerprint, --idempotency-key, --expect-epoch, --expect-principal and --if-match belong to a repeat, which gives the machines of each proposal (<name>@<machine>,<machine>)")
	case repeats == 0:
		return e.acceptFirst(f, chosen)
	}
	return e.acceptRepeat(f, chosen, rp)
}

// acceptBody is the body of the acceptance.
func acceptBody(fingerprint string, chosen []choice) ([]byte, error) {
	in := apitypes.ProposalAcceptInput{Fingerprint: fingerprint}
	for _, c := range chosen {
		in.Accept = append(in.Accept, struct {
			Machines []string `json:"machines"`
			Name     string   `json:"name"`
			Proposal string   `json:"proposal"`
		}{Machines: c.machines, Name: c.name, Proposal: c.proposal})
	}
	return json.Marshal(in)
}

// acceptRepeat sends the acceptance an outcome-unknown block printed, as printed (client-contracts.md §8.4).
func (e *env) acceptRepeat(f acceptFlags, chosen []choice, rp *client.Repeat) error {
	refuse := func(format string, a ...any) error { return usageError{ef(format+"; nothing was sent", a...)} }
	switch {
	case !isClusterID(f.cluster) || f.draft == "" || f.fingerprint == "":
		return refuse("a repeat of proposal accept gives the cluster by its ID, --draft and --fingerprint, as the outcome-unknown block printed them")
	case rp == nil:
		return refuse("a repeat needs --idempotency-key, --expect-epoch, --expect-principal and --if-match, each as the outcome-unknown block printed it")
	}
	for _, c := range chosen {
		if len(c.machines) < 2 || slices.ContainsFunc(c.machines, func(m string) bool { return !isMachineID(m) }) {
			return refuse("a repeat gives the machines of %s by their IDs, at least two, as the outcome-unknown block printed them", c.proposal)
		}
	}
	body, err := acceptBody(f.fingerprint, chosen)
	if err != nil {
		return err
	}
	return e.write(e.acceptWrite(f.draft, f.rf.ifMatch.v, body, rp, f.cluster, chosen, f.fingerprint),
		func(c *client.Client, r *client.Response) ([]string, error) { return e.accepted(c, r, f.draft, "") })
}

// acceptWrite is the acceptance as a write to the draft.
func (e *env) acceptWrite(draft, ifMatch string, body []byte, rp *client.Repeat, cluster string, chosen []choice, fingerprint string) *client.Write {
	w := &client.Write{Method: http.MethodPost, Path: "/drafts/" + url.PathEscape(draft) + "/proposal-acceptances", Body: body, Draft: draft, IfMatch: ifMatch,
		Repeat: rp, HumanOnly: true, Check: "draft show " + client.ShellWord(draft), Read: entryRead(draft, "", "")}
	words := make([]string, len(chosen))
	for i, c := range chosen {
		name := c.proposal
		if c.name != c.proposal {
			name += "=" + c.name
		}
		words[i] = name + "@" + strings.Join(c.machines, ",")
	}
	e.typed.place(words...)
	e.typed.set("cluster", cluster)
	e.typed.set("draft", draft)
	e.typed.set("fingerprint", fingerprint)
	return w
}

// accepted says what was written and what is next.
func (e *env) accepted(c *client.Client, r *client.Response, draft, title string) ([]string, error) {
	if et := r.Header.Get("ETag"); et != "" {
		keep(e, c, draft, et)
	}
	of := "draft " + draft
	if title != "" {
		of = "draft \"" + title + "\" (" + draft + ")"
	}
	return []string{sf("Accepted into %s. Publish it with: %s", of, e.next("publish "+client.ShellWord(draft)))}, nil
}

// acceptFirst is the first form: read, show, confirm, write.
func (e *env) acceptFirst(f acceptFlags, chosen []choice) (err error) {
	if e.noInput {
		return notConfirmed{errors.New("proposal accept asks for your y, which --no-input forbids; nothing was sent")}
	}
	out, rows, cols, err := e.terminalOnly("proposal accept")
	if err != nil {
		return err
	}
	c, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = joinStoredSave(err, c.Save()) }()
	s, err := readProposals(c, "proposal accept", f.cluster, true)
	if err != nil {
		return err
	}
	var text []string
	machines := map[string]bool{}
	var ordered []string
	var names []string
	for i := range chosen {
		p, err := s.find(chosen[i].proposal)
		if err != nil {
			return err
		}
		chosen[i].machines = nil
		for _, cv := range p.Covers {
			chosen[i].machines = append(chosen[i].machines, cv.Machine)
			if !machines[cv.Machine] {
				machines[cv.Machine] = true
				ordered = append(ordered, s.machine(cv.Machine))
			}
		}
		names = append(names, chosen[i].name)
		lines, err := s.pagerText(p)
		if err != nil {
			return err
		}
		text = append(text, lines...)
	}
	draft, etag, title, err := e.acceptDraft(c, s, f)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintln(out, reviewNotice); err != nil {
		return outputFailed{err}
	}
	if err := e.pager(out, text, rows, cols); err != nil {
		return err
	}
	slices.Sort(ordered)
	where := "a new draft of " + s.cluster.Name
	if draft != "" {
		where = `the empty draft "` + client.Quoted(title) + `" of ` + s.cluster.Name
	}
	frags := "fragments"
	if len(chosen) == 1 {
		frags = "fragment"
	}
	if err := e.showAsked([]string{sf("This puts the %d %s, %s, into %s, takes the same settings out of the imported configuration of %s, and adds the %s to each machine's assignment. "+
		"Nothing is published and nothing reaches a machine until you publish the draft and a plan is approved. "+
		"The settings become readable to everyone who can read fragments. "+
		"Bronzeward projected that each of the %d machines gets the same configuration; that compares texts only.",
		len(chosen), frags, joined(names), where, joined(ordered), frags, len(ordered))}); err != nil {
		return err
	}
	who, err := e.confirmAs(c, "Accept them?")
	if err != nil {
		return err
	}
	made := draft == ""
	// What this command says to run again names the cluster by identifier: the name may be another's by then.
	e.typed.set("cluster", s.cluster.Id)
	if made {
		if draft, etag, err = e.newDraft(c, s, who); err != nil {
			return draftUnknown(err, e.contextArgs(c))
		}
		title = "Share settings of " + s.cluster.Name
	}
	body, err := acceptBody(s.body.Fingerprint, chosen)
	if err != nil {
		return err
	}
	w := e.acceptWrite(draft, etag, body, nil, s.cluster.Id, chosen, s.body.Fingerprint)
	w.ReadsAt(s.epoch, s.moves)
	w.SentAs(who)
	err = e.writeWith(c, nil, w, func(c *client.Client, r *client.Response) ([]string, error) { return e.accepted(c, r, draft, title) })
	if made && errors.As(err, new(client.NotSent)) {
		return fmt.Errorf("%w; the new draft %s was created and this command added nothing to it; read it with: %s",
			err, client.Printable(draft), c.Context.Command("draft show "+client.ShellWord(draft)))
	}
	return proposalRefused(err, s, chosen)
}

// acceptDraft is the draft the proposals go into and its ETag as read now: the one --draft names, else the
// cluster's only open draft with no entry. With none it is "", and the acceptance makes a new draft; with several the
// person chooses.
func (e *env) acceptDraft(c *client.Client, s *proposalSet, f acceptFlags) (draft, etag, title string, err error) {
	read := func(id string) (string, string, string, error) {
		r, err := c.Get("/drafts/" + url.PathEscape(id))
		if err != nil {
			return "", "", "", err
		}
		var d apitypes.DraftBody
		if err := json.Unmarshal(r.Body, &d); err != nil {
			return "", "", "", ef("GET /api/v1/drafts/%s cannot be read: %w", url.PathEscape(id), err)
		}
		// One --draft names may be another cluster's, closed or not empty: the person is not asked to confirm what the server refuses.
		if d.Cluster != s.cluster.Id || d.State != "open" || len(d.Entries) != 0 {
			return "", "", "", usageError{ef("%s is not an open draft of %s with no entry; give another open draft with no entry; nothing was sent", d.Id, s.cluster.Name)}
		}
		return d.Id, r.Header.Get("ETag"), d.Title, nil
	}
	if f.draft != "" {
		if f.rf.ifMatch.set {
			return "", "", "", usageError{errors.New("--if-match belongs to a repeat; nothing was sent")}
		}
		return read(f.draft)
	}
	items, err := c.List("/drafts?limit=500")
	if err != nil {
		return "", "", "", err
	}
	all, err := decode[apitypes.DraftBody](c, items...)
	if err != nil {
		return "", "", "", err
	}
	var empty []string
	for _, d := range all {
		if d.Cluster == s.cluster.Id && d.State == "open" && len(d.Entries) == 0 {
			empty = append(empty, d.Id)
		}
	}
	switch len(empty) {
	case 0:
		return "", "", "", nil
	case 1:
		return read(empty[0])
	}
	return "", "", "", usageError{ef("%s has %d open drafts with no entry: %s; give the one to use with --draft; nothing was sent", s.cluster.Name, len(empty), strings.Join(empty, ", "))}
}

// newDraft makes the draft the proposals go into (POST /drafts) and returns it with its ETag.
func (e *env) newDraft(c *client.Client, s *proposalSet, who string) (draft, etag string, err error) {
	in := apitypes.DraftInput{Cluster: s.cluster.Id, Title: "Share settings of " + s.cluster.Name}
	body, _ := json.Marshal(in)
	w := &client.Write{Method: http.MethodPost, Path: "/drafts", Body: body,
		Check: "draft list --cluster " + client.ShellWord(in.Cluster),
		Read: func(c *client.Client) (string, error) {
			return find(c, "/drafts", "open draft with this title in this cluster", func(d apitypes.DraftBody) string {
				return map[bool]string{true: "the open draft " + d.Id + " with this title in this cluster"}[d.Cluster == in.Cluster && d.Title == in.Title && d.State == "open"]
			})
		}}
	// The draft is made in the epoch the proposals were read in: a change since refuses it, and no draft is left behind.
	w.ReadsAt(s.epoch, s.moves)
	w.SentAs(who)
	r, err := c.Send(w)
	if err != nil {
		return "", "", err
	}
	var d apitypes.DraftBody
	if err := json.Unmarshal(r.Body, &d); err != nil {
		return "", "", ef("POST /api/v1/drafts: the answer cannot be read: %w", err)
	}
	return d.Id, r.Header.Get("ETag"), nil
}

// proposalRefused adds to a refusal what operator-experience.md §5.11 says of it. Which role or whether a person
// is needed is already in the client's lines under a 403. An unknown outcome is not a refusal and keeps its block.
// draftUnknownError is the block of a draft creation whose outcome is unknown, with the recovery of proposal accept in
// place of the line that tells to repeat the request: that line names flags proposal accept does not take, and nothing of
// the acceptance was sent.
type draftUnknownError struct {
	u       *client.Unknown
	command []string // proposal accept as typed
}

func (d draftUnknownError) Unwrap() error { return d.u }

func (d draftUnknownError) Error() string { return strings.Join(d.Lines(), "\n") }

func (d draftUnknownError) Lines() []string {
	ls := d.u.Lines()
	line := "  " + client.CommandLine(d.command)
	if client.Unprintable(d.command...) {
		line = "No command line can be printed: a value holds a control or direction character."
	}
	return append(ls[:len(ls)-1],
		"If the draft was made, run bronzewardctl proposal accept again with the same choices: it picks up the empty draft (with several empty drafts, give one with --draft).",
		"If it was not made, the same command makes one, or offers the cluster's empty draft where there is one by then.",
		line)
}

// draftUnknown gives an unknown outcome of the draft's creation its own words; any other error is returned as it is.
func draftUnknown(err error, command []string) error {
	var u *client.Unknown
	if errors.As(err, &u) {
		return draftUnknownError{u, command}
	}
	return err
}

func proposalRefused(err error, s *proposalSet, chosen []choice) error {
	cluster := s.cluster.Name
	var u *client.Unknown
	var p *client.Problem
	if errors.As(err, &u) || !errors.As(err, &p) {
		return err
	}
	rule, _ := p.Doc["rule"].(string)
	var said string
	switch {
	case p.Code() == "stale-input":
		said = sf("These machines changed since you read the proposals, so nothing was written. Read them again with: %s", p.Context.Command("proposal list --cluster "+client.ShellWord(s.cluster.Id)))
	case p.Code() == "conflict" && rule == "draft-not-clean":
		said = "That draft already holds changes. Use an empty draft, or discard it."
	case p.Code() == "conflict" && rule == "name-taken":
		said = sf("A fragment with that name exists in %s. Choose another name: %s", cluster, p.Context.Command("proposal accept "+nameForm(chosen, p.Doc["name"])))
	case p.Code() == "validation-failed" && rule == "proposal":
		said = "Not written: a proposal can be accepted once."
	case p.Code() == "validation-failed" && rule == "machines":
		said = "Not written: a proposal needs at least two of its own machines."
	case p.Code() == "validation-failed" && rule == "name":
		said = "Not written: the name is not valid or is used twice."
	case p.Code() == "dependency-unavailable" && rule == "deadline":
		said = "Bronzeward could not finish checking in time, so nothing was written. Try again."
	case p.Code() == "recovery-mode-active":
		said = "This server was started for recovery: nothing can be accepted until it is restarted normally."
	case p.Code() == "not-found":
		said = "no such cluster or draft"
	}
	if said == "" {
		return err
	}
	return fmt.Errorf("%w\n%s", err, said)
}

// nameForm is the command line that gives the proposal of a refused name another one: `<proposal>=<other>`.
func nameForm(chosen []choice, name any) string {
	for _, c := range chosen {
		if n, _ := name.(string); n == c.name {
			return client.ShellWord(c.proposal+"=<other name>") + " ..."
		}
	}
	return "<proposal>=<other name> ..."
}
