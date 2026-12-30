package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"unicode"
	"unicode/utf8"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/talos/discover"
)

// discoverCluster reads the cluster; tests replace it, because the CLI's tests may not link the
// stand-in node (internal/client's closure test refuses it).
var discoverCluster = discoverEach

// endpointsNote is the sentence of the help of the commands that read a cluster from a talosconfig: which
// endpoints they try, and what a silent one costs (discover's startTimeout, 15 seconds, for each endpoint).
const endpointsNote = "with no --endpoint, the context's endpoints are tried in order until one gives the cluster; a silent one costs up to\n" +
	"about 15 seconds, so three silent endpoints about 45. --endpoint is the only one tried."

// discoverTyped reads the cluster at an endpoint the person gave, and discoverListed at one the talosconfig
// lists; discoverEach's own tests replace them.
var (
	discoverTyped  = discover.Discover
	discoverListed = discover.DiscoverListed
	// A test binary records no modules, so a test gives the list itself.
	supportedContracts = discover.SupportedContracts
)

// discoverEach reads the cluster at the endpoint given with --endpoint, which is the only one tried. With none
// given it tries the context's endpoints in order and stops at the first that gives the cluster, as talosctl
// does. A discovery only reads, so every failure of one endpoint moves on to the next, except the end of the
// command (Ctrl-C), which ends the list. An endpoint that fails alone gives its own error; several give one
// error that names each with its own cause. A context that lists none is discover.ErrNoEndpoint, and one the
// file does not hold is discover.ErrUnknownContext, both before any read.
//
// The string it returns is the endpoint the commands it prints, or the run's rerun, select with --endpoint: the
// typed one; the listed one that answered when several were listed, so a repeat does not wait out the silent
// ones; "" for a list of one, which needs no flag.
func discoverEach(ctx context.Context, talosconfig []byte, contextName, endpoint string) (discover.Result, string, error) {
	if endpoint != "" {
		res, err := discoverTyped(ctx, talosconfig, contextName, endpoint)
		return res, endpoint, err
	}
	listed, err := discover.Endpoints(talosconfig, contextName)
	if err != nil {
		return discover.Result{}, "", err
	}
	if len(listed) == 0 {
		return discover.Result{}, "", discover.ErrNoEndpoint
	}
	var failed []string
	for _, ep := range listed {
		res, err := discoverListed(ctx, talosconfig, contextName, ep)
		if err == nil {
			if len(listed) == 1 {
				return res, "", nil
			}
			return res, ep, nil
		}
		if ctx.Err() != nil || len(listed) == 1 {
			return discover.Result{}, "", err
		}
		failed = append(failed, printedEndpoint(ep)+": "+err.Error())
	}
	return discover.Result{}, "", fmt.Errorf("no endpoint of the talosconfig gave the cluster: %s", strings.Join(failed, "; "))
}

// printedEndpoint is a listed entry as a failure names it, by the page's rule (web/src/onboard.ts, printed): a
// person can paste a URL that holds a password, so nothing before an at sign, no query and no fragment is printed;
// with both, nothing is, as either mark can stand inside the password.
func printedEndpoint(ep string) string {
	mark := strings.IndexAny(ep, "?#")
	if at := strings.LastIndexByte(ep, '@'); at >= 0 {
		if mark >= 0 {
			return "…"
		}
		return client.Printable("…" + ep[at:])
	}
	if mark >= 0 {
		ep = ep[:mark+1] + "…"
	}
	return client.Printable(ep)
}

// maxTalosconfig bounds the file read: a talosconfig is a few KiB.
const maxTalosconfig = 1 << 20

// clusterDiscover reads a cluster's identity with the operator's own talosconfig and prints the
// commands that record it (operator-experience.md §5.2). It calls no Bronzeward route and writes
// nothing: the talosconfig never reaches the server (persistence-api.md choice 29). The file is
// named with --talosconfig and nowhere else is looked at, not $TALOSCONFIG, not a default file.
func (e *env) clusterDiscover(args []string) error {
	var file, endpoint, talosContext string
	if _, err := e.parse("cluster discover", args, 0, func(fs *flag.FlagSet) {
		fs.StringVar(&file, "talosconfig", "", "")
		fs.StringVar(&endpoint, "endpoint", "", "")
		fs.StringVar(&talosContext, "talos-context", "", "")
	}); err != nil {
		return err
	}
	if file == "" {
		return usageError{errors.New("cluster discover needs --talosconfig <file>: it looks in no default place")}
	}
	if e.output != "table" {
		return usageError{errors.New("cluster discover prints commands as text: use -o table")}
	}
	if unprintable(file) {
		return usageError{errors.New("--talosconfig names a file whose name holds a byte or character that cannot be printed back in the commands it prints: rename the file")}
	}
	if unprintable(talosContext) {
		return usageError{errors.New("--talos-context names a context whose name holds a byte or character that cannot be printed back in the onboarding command: rename the context")}
	}
	b, err := readTalosconfig(file)
	if err != nil {
		return err
	}
	var res discover.Result
	if err := e.cancellable("the cluster's Talos nodes", func(ctx context.Context) (err error) {
		res, endpoint, err = discoverCluster(ctx, b, talosContext, endpoint)
		return err
	}); errors.Is(err, discover.ErrUnknownContext) {
		return usageError{errors.New("--talos-context names a context that the talosconfig does not hold")}
	} else if errors.Is(err, discover.ErrNoEndpoint) {
		return usageError{errors.New("the talosconfig names no endpoint: give --endpoint <host|ip[:port]>")}
	} else if err != nil {
		return err
	}
	// The command opens no client. Its printed commands name what this run was told, whether or not a
	// context of that name exists: without the name they would reach the current one. A configuration that
	// cannot be read does not stop a command that reads only the cluster.
	cfg, err := client.LoadConfig()
	if err != nil {
		cfg = &client.Config{}
	}
	name, _ := cfg.Named(e.context)
	return e.say(discoverLines(&client.Context{Name: name}, res, file, talosContext, endpoint)...)
}

// unprintable says that a file name holds a byte or character that a command printed back cannot show.
func unprintable(file string) bool {
	return !utf8.ValidString(file) || strings.IndexFunc(file, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0
}

// readTalosconfig reads the file the operator named, at most maxTalosconfig bytes of it.
func readTalosconfig(file string) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, fmt.Errorf("reading the talosconfig: %w", unwrapPath(err))
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxTalosconfig+1))
	if err != nil || len(b) > maxTalosconfig {
		return nil, errors.New("reading the talosconfig: the file cannot be read or is not a talosconfig")
	}
	if len(b) == 0 {
		return nil, errors.New("reading the talosconfig: the file given with --talosconfig has 0 bytes")
	}
	return b, nil
}

// firstControlPlane is the address the first control-plane member that answered was read at: the
// endpoint a first key is tried at (operator-experience.md §5.2). None answered, none is given.
func firstControlPlane(res discover.Result) (string, bool) {
	return firstControlPlaneBut(res, nil)
}

// firstControlPlaneBut is firstControlPlane where a member of `chosen` (by node ID), whose address a person
// chose, still counts as one the discovery did not tell apart: a choice is no proof that the address
// answers, so a member told apart goes first whatever the order of the list.
func firstControlPlaneBut(res discover.Result, chosen map[string]bool) (string, bool) {
	// A member whose own address is not told apart gives only its suggestion: one that is told apart goes first.
	for _, uncertain := range []bool{false, true} {
		for _, m := range res.Members {
			if m.Role == "controlplane" && m.Answered && m.Address != "" && (m.Uncertain || chosen[m.NodeID]) == uncertain {
				return m.Address, true
			}
		}
	}
	return "", false
}

// endpointArg is address as the server's endpoint grammar takes it: an IPv6 literal in brackets.
func endpointArg(address string) string {
	if strings.Contains(address, ":") {
		return "[" + address + "]"
	}
	return address
}

// unwrapPath is err without the file path's directory noise: the operating system's own text.
func unwrapPath(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// discoverLines is the listing and the commands that record it. A member that did not answer, or
// reported no platform, has no command: its identity or platform would be a guess. An unsupported
// contract has none for the cluster either, because the server would refuse it.
func discoverLines(x *client.Context, res discover.Result, file, talosContext, override string) []string {
	out := []string{sf("Talos cluster ID %s, Talos %s, contract %s.", res.ClusterID, res.Version, res.Contract)}
	if res.ResolvedFrom != "" {
		out = append(out, sf("Dialled %s: the address that %s resolved to, once. The first reads used that address. Each member was read at its own listed address.", res.Endpoint, res.ResolvedFrom))
	}
	if res.KubernetesEndpoint != "" {
		out = append(out, sf("Kubernetes endpoint %s, the cluster's own where its control-plane members agree on one, else the first control-plane member's address: replace it if a VIP or a DNS name fronts the API server.", res.KubernetesEndpoint))
	} else {
		out = append(out, "No control-plane member gave an API server port: give the Kubernetes endpoint yourself.")
	}
	var table strings.Builder
	tw := tabwriter.NewWriter(&table, 0, 4, 2, ' ', 0)
	for _, m := range res.Members {
		what := "did not answer"
		switch {
		case m.Answered && m.Platform == "":
			what = "answered, reported no platform"
		case m.Answered && m.SMBIOSUUID != "":
			what = sf("%s, SMBIOS UUID %s", m.Platform, m.SMBIOSUUID)
		case m.Answered:
			what = sf("%s, node ID %s", m.Platform, m.NodeID)
		}
		address := m.Address
		if m.Uncertain {
			address, what = "?", "its own address is not told apart from a shared one"
		}
		_ = tf(tw, "  %s\t%s\t%s\t%s\t%s\n", m.NodeID, m.Hostname, m.Role, address, what)
	}
	tw.Flush()
	out = append(out, "", "Members:")
	out = append(out, strings.Split(strings.TrimRight(table.String(), "\n"), "\n")...)
	if !res.Supported {
		return append(out, "", sf("Not recorded: contract %s is not one this client supports (supported: %s), so the server would refuse the cluster.", res.Contract, strings.Join(supportedContracts(), ", ")))
	}
	endpoint := "<https url>"
	if res.KubernetesEndpoint != "" {
		endpoint = client.ShellWord(res.KubernetesEndpoint)
	}
	out = append(out, "", "Record it with these commands, in this order. The cluster ID is the one cluster add prints:", "",
		"  "+x.Command("cluster add --name <name> --endpoint "+endpoint+" --contract "+client.ShellWord(res.Contract)+" --talos-cluster-id "+client.ShellWord(res.ClusterID)))
	var notRecorded []string
	for _, m := range res.Members {
		key := "--talos-node-id " + client.ShellWord(m.NodeID)
		if m.SMBIOSUUID != "" {
			key = "--smbios-uuid " + client.ShellWord(m.SMBIOSUUID)
		}
		switch {
		case m.Uncertain:
			notRecorded = append(notRecorded, sf("%s (%s) lists an address the command cannot tell is its own, not one shared with other members: %s. Choose one, then add it with machine add --talos-endpoint <that address>; cluster onboard takes --machine-address %s=<that address>.",
				m.NodeID, m.Hostname, uncertainChoices(m), client.ShellWord(m.NodeID)))
		case !m.Answered:
			notRecorded = append(notRecorded, sf("%s (%s) did not answer. Add it with machine add once it answers.", m.NodeID, m.Hostname))
		case m.Platform == "":
			notRecorded = append(notRecorded, sf("%s (%s) answered but reported no platform. Add it with machine add once it answers.", m.NodeID, m.Hostname))
		default:
			out = append(out, "  "+x.Command("machine add --cluster <cluster id> "+key+" --platform "+client.ShellWord(m.Platform)+" --talos-endpoint "+client.ShellWord(endpointArg(m.Address))))
		}
	}
	selection := ""
	if talosContext != "" {
		selection += " --talos-context " + client.ShellWord(talosContext)
	}
	if override != "" {
		selection += " --endpoint " + client.ShellWord(override)
	}
	if address, ok := firstControlPlane(res); ok {
		first := "cluster first-key --cluster <cluster id> --kind talosconfig --file " + client.ShellWord(file) + " --endpoint " + client.ShellWord(endpointArg(address))
		if talosContext != "" {
			first += " --talos-context " + client.ShellWord(talosContext)
		}
		out = append(out, "  "+x.Command(first))
	} else {
		out = append(out, "", "Not recorded: the first key. No control-plane member answered, so no address can carry it; run cluster discover again once one does.")
	}
	for _, n := range notRecorded {
		out = append(out, "", "Not recorded: "+n)
	}
	return append(out, "", "Nothing was sent to the server. Until the first-key command has run, the first source: machine import fails with talos-access-unavailable.",
		"cluster onboard does all of this in one run, and imports each machine into a draft: "+x.Command("cluster onboard --talosconfig "+client.ShellWord(file)+selection+
			" --name <name> --kubernetes-endpoint proposed"))
}
