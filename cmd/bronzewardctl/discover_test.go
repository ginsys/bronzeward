package main

import (
	"cmp"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ginsys/bronzeward/internal/talos/discover"
)

const talosconfigMarker = "synthetic-marker-in-the-file"

// discoverFixture writes a talosconfig whose key is talosconfigMarker and replaces the discovery with
// a stub that records what it was given. The stub is the whole of Talos here: the CLI's tests do
// not link the stand-in node (the closure test would refuse it); package discover's tests cover
// the reads.
type discoverCalls struct {
	file     string
	given    []string // the endpoint of each call
	contexts []string // the context name of each call
	contents []byte
	answered string // the endpoint the stub says answered, as discoverCluster returns it
}

func discoverFixture(t *testing.T, res discover.Result, err error) *discoverCalls {
	t.Helper()
	c := &discoverCalls{file: filepath.Join(t.TempDir(), "talosconfig")}
	if werr := os.WriteFile(c.file, []byte("context: a\ncontexts:\n  a:\n    key: "+talosconfigMarker+"\n"), 0o600); werr != nil {
		t.Fatal(werr)
	}
	old := discoverCluster
	discoverCluster = func(_ context.Context, tc []byte, contextName, endpoint string) (discover.Result, string, error) {
		c.given, c.contexts, c.contents = append(c.given, endpoint), append(c.contexts, contextName), tc
		// Like discoverEach: a typed endpoint is the one named, else the stub's own answer.
		return res, cmp.Or(endpoint, c.answered), err
	}
	t.Cleanup(func() { discoverCluster = old })
	return c
}

var twoMembers = discover.Result{
	ClusterID: "c-1", Version: "v1.13.6", Contract: "v1.13", Supported: true,
	KubernetesEndpoint: "https://10.0.0.1:6443",
	Members: []discover.Member{
		{NodeID: "n1", Hostname: "cp-1", Address: "10.0.0.1", Role: "controlplane", SMBIOSUUID: "11111111-2222-3333-4444-555555555555", Platform: "metal", Answered: true},
		{NodeID: "n2", Hostname: "w-1", Address: "10.0.0.2", Role: "worker", Platform: "container", Answered: true},
	},
}

// TestClusterDiscoverRequiresTalosconfig: the flag has no default lookup. Without it the command
// is a usage error that names the flag, before anything is read or dialled, whatever the
// environment holds.
func TestClusterDiscoverNamesAFileOfNoBytes(t *testing.T) {
	c := discoverFixture(t, twoMembers, nil)
	if err := os.WriteFile(c.file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCtl(t, "cluster", "discover", "--talosconfig", c.file)
	if code != 1 || out != "" || !strings.Contains(errOut, "reading the talosconfig: the file given with --talosconfig has 0 bytes") || len(c.given) != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q, %d discoveries", code, out, errOut, len(c.given))
	}
}

func TestClusterDiscoverRequiresTalosconfig(t *testing.T) {
	c := discoverFixture(t, twoMembers, nil)
	t.Setenv("TALOSCONFIG", c.file)
	t.Setenv("HOME", filepath.Dir(c.file))
	for _, args := range [][]string{
		{"cluster", "discover"},
		{"cluster", "discover", "--endpoint", "10.0.0.1"},
		{"cluster", "discover", "--talosconfig", ""},
	} {
		code, out, errOut := runCtl(t, args...)
		if code != 2 || !strings.Contains(errOut, "--talosconfig") || out != "" {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, out, errOut)
		}
	}
	if len(c.given) != 0 {
		t.Errorf("the discovery ran %d times without --talosconfig", len(c.given))
	}
}

func TestClusterDiscoverEndpointWhenTheFileNamesNone(t *testing.T) {
	c := discoverFixture(t, discover.Result{}, discover.ErrNoEndpoint)
	code, out, errOut := runCtl(t, "cluster", "discover", "--talosconfig", c.file)
	if code != 2 || !strings.Contains(errOut, "--endpoint") || out != "" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

// TestClusterDiscoverTalosContext: --talos-context reaches the discovery as given, and no flag reaches
// it as the empty name, which is the file's current context. The global --context is the Bronzeward
// context and never reaches it. A name the file does not hold is a usage error that names the flag.
func TestClusterDiscoverTalosContext(t *testing.T) {
	c := discoverFixture(t, twoMembers, nil)
	for _, args := range [][]string{
		{"cluster", "discover", "--talosconfig", c.file, "--context", "server-side"},
		{"cluster", "discover", "--talosconfig", c.file, "--talos-context", "prod"},
	} {
		if code, _, errOut := runCtl(t, args...); code != 0 {
			t.Fatalf("%v: exit %d, stderr %q", args, code, errOut)
		}
	}
	if len(c.contexts) != 2 || c.contexts[0] != "" || c.contexts[1] != "prod" {
		t.Errorf("the discovery was given contexts %q, want an empty name and \"prod\"", c.contexts)
	}
	c = discoverFixture(t, discover.Result{}, discover.ErrUnknownContext)
	code, out, errOut := runCtl(t, "cluster", "discover", "--talosconfig", c.file, "--talos-context", "nope")
	if code != 2 || !strings.Contains(errOut, "--talos-context") || out != "" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func TestClusterDiscoverPrintsCommands(t *testing.T) {
	automationContext(t, "http://127.0.0.1:1") // the context the printed commands name
	c := discoverFixture(t, twoMembers, nil)
	code, out, errOut := runCtl(t, "cluster", "discover", "--talosconfig", c.file, "--endpoint", "10.0.0.1:50000")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if len(c.given) != 1 || c.given[0] != "10.0.0.1:50000" || !strings.Contains(string(c.contents), talosconfigMarker) {
		t.Fatalf("the discovery was given endpoints %q and %d bytes of the file", c.given, len(c.contents))
	}
	for _, want := range []string{
		"Talos cluster ID c-1, Talos v1.13.6, contract v1.13",
		"bronzewardctl --context 'lab' cluster add --name <name> --endpoint 'https://10.0.0.1:6443' --contract 'v1.13' --talos-cluster-id 'c-1'",
		"bronzewardctl --context 'lab' machine add --cluster <cluster id> --smbios-uuid '11111111-2222-3333-4444-555555555555' --platform 'metal' --talos-endpoint '10.0.0.1'",
		"bronzewardctl --context 'lab' machine add --cluster <cluster id> --talos-node-id 'n2' --platform 'container' --talos-endpoint '10.0.0.2'",
		"bronzewardctl --context 'lab' cluster first-key --cluster <cluster id> --kind talosconfig --file '" + c.file + "' --endpoint '10.0.0.1'",
		"Nothing was sent to the server.",
		"talos-access-unavailable",
		"bronzewardctl --context 'lab' cluster onboard --talosconfig '" + c.file + "' --endpoint '10.0.0.1:50000' --name <name> --kubernetes-endpoint proposed",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, talosconfigMarker) || strings.Contains(out, "OpenBao") {
		t.Error("the output holds the talosconfig's key or names the retired secret store")
	}
	// A second discovery of the same cluster prints the same.
	if _, again, _ := runCtl(t, "cluster", "discover", "--talosconfig", c.file, "--endpoint", "10.0.0.1:50000"); again != out {
		t.Errorf("a second discovery prints:\n%s\nthe first printed:\n%s", again, out)
	}
}

// TestClusterDiscoverNamesTheResolvedAddress: when the endpoint was a DNS name, the output names the
// address that was dialled and the name it came from, and passes the name on unchanged. With an IP
// literal there is no such line.
func TestClusterDiscoverNamesTheResolvedAddress(t *testing.T) {
	res := twoMembers
	res.Endpoint, res.ResolvedFrom = "172.31.104.11:50000", "aquarak.office.ginsys.net"
	c := discoverFixture(t, res, nil)
	code, out, errOut := runCtl(t, "cluster", "discover", "--talosconfig", c.file, "--endpoint", "aquarak.office.ginsys.net")
	if code != 0 || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if len(c.given) != 1 || c.given[0] != "aquarak.office.ginsys.net" {
		t.Errorf("the discovery was given endpoints %q", c.given)
	}
	if want := "Dialled 172.31.104.11:50000: the address that aquarak.office.ginsys.net resolved to, once. The first reads used that address. Each member was read at its own listed address."; !strings.Contains(out, want) {
		t.Errorf("no %q in:\n%s", want, out)
	}
	ip := discoverFixture(t, twoMembers, nil)
	if _, out, _ := runCtl(t, "cluster", "discover", "--talosconfig", ip.file, "--endpoint", "10.0.0.1"); strings.Contains(out, "Dialled") {
		t.Errorf("an IP literal prints a resolution line:\n%s", out)
	}
}

// TestClusterDiscoverRecordsNoMemberItCannotName: a member that did not answer, one that reported
// no platform, and an unsupported contract each get no command.
func TestClusterDiscoverRecordsNoMemberItCannotName(t *testing.T) {
	automationContext(t, "http://127.0.0.1:1") // the context the printed commands name
	res := twoMembers
	res.Members = append(append([]discover.Member(nil), res.Members...),
		discover.Member{NodeID: "n3", Hostname: "w-2", Address: "10.0.0.3", Role: "worker"},
		discover.Member{NodeID: "n4", Hostname: "w-3", Address: "10.0.0.4", Role: "worker", Answered: true})
	c := discoverFixture(t, res, nil)
	_, out, _ := runCtl(t, "cluster", "discover", "--talosconfig", c.file)
	for _, want := range []string{"n3", "did not answer", "n4", "reported no platform"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if strings.Count(out, "bronzewardctl --context 'lab' machine add") != 2 {
		t.Errorf("machine add lines for members that cannot be named:\n%s", out)
	}

	res.Contract, res.Supported = "v1.16", false
	discoverFixture(t, res, nil)
	listContracts(t)
	_, out, _ = runCtl(t, "cluster", "discover", "--talosconfig", c.file)
	want := "Not recorded: contract v1.16 is not one this client supports (supported: v1.14, v1.15), so the server would refuse the cluster."
	if strings.Contains(out, "bronzewardctl --context 'lab' cluster add") || strings.Contains(out, "cluster first-key") || !strings.Contains(out, want) {
		t.Errorf("an unsupported contract:\n%s", out)
	}
}

// listContracts stands in for the list of the client's own build, which a test binary cannot read.
func listContracts(t *testing.T) {
	t.Helper()
	was := supportedContracts
	supportedContracts = func() []string { return []string{"v1.14", "v1.15"} }
	t.Cleanup(func() { supportedContracts = was })
}

// TestClusterDiscoverFirstKeyCommand: the first-key command names the address the first control-plane
// member that answered was read at, skipping a control-plane member that did not answer and every
// worker, and carries --talos-context as given. With no control-plane member answering there is no
// command, and the output says so.
func TestClusterDiscoverFirstKeyCommand(t *testing.T) {
	automationContext(t, "http://127.0.0.1:1") // the context the printed commands name
	res := twoMembers
	res.Members = []discover.Member{
		{NodeID: "w0", Hostname: "w-0", Address: "10.0.0.9", Role: "worker", Platform: "metal", Answered: true},
		{NodeID: "n0", Hostname: "cp-0", Address: "10.0.0.7", Role: "controlplane"},
		{NodeID: "n1", Hostname: "cp-1", Address: "fd00::1", Role: "controlplane", SMBIOSUUID: "11111111-2222-3333-4444-555555555555", Platform: "metal", Answered: true},
		{NodeID: "n2", Hostname: "cp-2", Address: "10.0.0.2", Role: "controlplane", Platform: "metal", Answered: true},
	}
	c := discoverFixture(t, res, nil)
	_, out, _ := runCtl(t, "cluster", "discover", "--talosconfig", c.file, "--talos-context", "prod")
	want := "bronzewardctl --context 'lab' cluster first-key --cluster <cluster id> --kind talosconfig --file '" + c.file + "' --endpoint '[fd00::1]' --talos-context 'prod'"
	if !strings.Contains(out, want) || strings.Count(out, "cluster first-key") != 1 {
		t.Errorf("no %q, once, in:\n%s", want, out)
	}

	res.Members = []discover.Member{{NodeID: "n0", Hostname: "cp-0", Address: "10.0.0.7", Role: "controlplane"},
		{NodeID: "w0", Hostname: "w-0", Address: "10.0.0.9", Role: "worker", Platform: "metal", Answered: true}}
	discoverFixture(t, res, nil)
	_, out, _ = runCtl(t, "cluster", "discover", "--talosconfig", c.file)
	if strings.Contains(out, "bronzewardctl --context 'lab' cluster first-key") || !strings.Contains(out, "Not recorded: the first key. No control-plane member answered") {
		t.Errorf("no control-plane member answered:\n%s", out)
	}
}

// TestClusterDiscoverWritesNothing: no request reaches a server, no context is needed, and a
// failure carries neither the file's key nor an exit code of a usage error.
func TestClusterDiscoverWritesNothing(t *testing.T) {
	var requests atomic.Int32 // a server the context would reach; it must see no request
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests.Add(1) }))
	t.Cleanup(srv.Close)
	automationContext(t, srv.URL)
	c := discoverFixture(t, discover.Result{}, os.ErrPermission)
	code, out, errOut := runCtl(t, "cluster", "discover", "--talosconfig", c.file)
	if code != 1 || out != "" || strings.Contains(errOut, talosconfigMarker) {
		t.Errorf("a failed discovery: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	discoverFixture(t, twoMembers, nil)
	runCtl(t, "cluster", "discover", "--talosconfig", c.file)
	if requests.Load() != 0 {
		t.Errorf("%d requests reached the server", requests.Load())
	}
	if code, _, errOut := runCtl(t, "cluster", "discover", "--talosconfig", filepath.Join(t.TempDir(), "absent")); code != 1 || strings.Contains(errOut, talosconfigMarker) {
		t.Errorf("an absent file: exit %d, stderr %q", code, errOut)
	}
	if code, _, errOut := runCtl(t, "-o", "json", "cluster", "discover", "--talosconfig", c.file); code != 2 || !strings.Contains(errOut, "table") {
		t.Errorf("-o json: exit %d, stderr %q", code, errOut)
	}
}

// TestClusterDiscoverBracketsAnIPv6Endpoint: the server's endpoint grammar takes an IPv6 literal
// only in brackets, so the printed machine add names the member's address that way.
func TestClusterDiscoverBracketsAnIPv6Endpoint(t *testing.T) {
	res := twoMembers
	res.Members = []discover.Member{
		{NodeID: "n1", Hostname: "cp-1", Address: "fd00::1", Role: "controlplane", Platform: "metal", Answered: true},
	}
	c := discoverFixture(t, res, nil)
	_, out, _ := runCtl(t, "cluster", "discover", "--talosconfig", c.file)
	if want := "--talos-endpoint '[fd00::1]'"; !strings.Contains(out, want) {
		t.Errorf("no %q in:\n%s", want, out)
	}
}

// TestClusterDiscoverRefusesAFileNameItCannotQuote: a name with a control character would print as
// a different file in a printed command, so the command refuses it before it reads anything.
func TestClusterDiscoverRefusesAFileNameItCannotQuote(t *testing.T) {
	c := discoverFixture(t, twoMembers, nil)
	odd := filepath.Join(filepath.Dir(c.file), "talos\tconfig")
	if err := os.Rename(c.file, odd); err != nil {
		t.Skipf("the file system takes no such name: %v", err)
	}
	code, out, errOut := runCtl(t, "cluster", "discover", "--talosconfig", odd)
	if code != 2 || out != "" || !strings.Contains(errOut, "--talosconfig") || len(c.given) != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q, %d discoveries", code, out, errOut, len(c.given))
	}
}

// TestClusterDiscoverRefusesAFileNameThatIsNotUTF8: a name with an invalid byte prints as another
// name in a printed command, so it is refused like a name with a control character.
func TestClusterDiscoverRefusesAFileNameThatIsNotUTF8(t *testing.T) {
	c := discoverFixture(t, twoMembers, nil)
	odd := filepath.Join(filepath.Dir(c.file), "talos\xffconfig")
	if err := os.Rename(c.file, odd); err != nil {
		t.Skipf("the file system takes no such name: %v", err)
	}
	code, out, errOut := runCtl(t, "cluster", "discover", "--talosconfig", odd)
	if code != 2 || out != "" || !strings.Contains(errOut, "--talosconfig") || len(c.given) != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q, %d discoveries", code, out, errOut, len(c.given))
	}
}

// TestClusterDiscoverHintKeepsTheSelection: the onboarding command the output ends with carries the
// --talos-context and --endpoint the discovery was given, so following it reads the same cluster.
func TestClusterDiscoverHintKeepsTheSelection(t *testing.T) {
	automationContext(t, "http://127.0.0.1:1") // the context the printed commands name
	c := discoverFixture(t, twoMembers, nil)
	code, out, errOut := runCtl(t, "cluster", "discover", "--talosconfig", c.file, "--talos-context", "prod", "--endpoint", "10.0.0.1:50000")
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	var hint string
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, "bronzewardctl --context 'lab' cluster onboard --talosconfig") {
			hint = l
		}
	}
	for _, want := range []string{"--talos-context 'prod'", "--endpoint '10.0.0.1:50000'"} {
		if !strings.Contains(hint, want) {
			t.Errorf("the onboarding hint %q lacks %q", hint, want)
		}
	}
}

// TestClusterDiscoverRefusesATalosContextItCannotQuote: a context name with a control character cannot be
// printed back in the onboarding command, so it is exit 2 before any discovery.
func TestClusterDiscoverRefusesATalosContextItCannotQuote(t *testing.T) {
	c := discoverFixture(t, twoMembers, nil)
	code, out, errOut := runCtl(t, "cluster", "discover", "--talosconfig", c.file, "--talos-context", "prod\tblue")
	if code != 2 || !strings.Contains(errOut, "--talos-context") || out != "" || len(c.contexts) != 0 {
		t.Errorf("exit %d, stdout %q, stderr %q, %d discoveries; want 2, the flag named and no discovery", code, out, errOut, len(c.contexts))
	}
}

// TestClusterDiscoverPrintsTheEndpointThatAnswered: with no --endpoint and several listed, the onboarding
// command printed at the end selects the endpoint that answered, so it does not wait out the ones that did not.
func TestClusterDiscoverPrintsTheEndpointThatAnswered(t *testing.T) {
	c := discoverFixture(t, twoMembers, nil)
	c.answered = "10.0.0.2"
	code, out, errOut := runCtl(t, "cluster", "discover", "--talosconfig", c.file)
	if code != 0 || errOut != "" || !strings.Contains(out, "cluster onboard --talosconfig '"+c.file+"' --endpoint '10.0.0.2' --name <name>") {
		t.Errorf("exit %d, stderr %q, stdout %q; want the onboard command to carry --endpoint '10.0.0.2'", code, errOut, out)
	}
}
