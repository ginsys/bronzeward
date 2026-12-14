package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/talos/discover"
)

// The tests of the address a discovered member is recorded at, where the member lists several and the
// discovery could not tell its own from one the members share (ginsys/bronzeward#1356). The stub
// discovery stands for the walk: package discover's tests cover how it decides.

// vipMembers is a two-member cluster whose control plane lists a shared address first: the walk
// suggests the shared 10.0.0.7 and cannot tell it from the member's own 10.0.0.1.
func vipMembers() discover.Result {
	res := obTwoMembers
	res.Members = slices.Clone(obTwoMembers.Members)
	res.Members[0].Address, res.Members[0].Uncertain = "10.0.0.7", true
	res.Members[0].Candidates = []discover.Candidate{{Address: "10.0.0.7", Answered: true}, {Address: "10.0.0.1", Answered: true}}
	return res
}

// TestOnboardStopsBeforeAnyWriteWhileAMemberIsUncertain: the command names the member and every address
// it listed, and records nothing, discovery apart: no cluster, no machine, no first key.
func TestOnboardStopsBeforeAnyWriteWhileAMemberIsUncertain(t *testing.T) {
	e := newOnboard(t)
	e.result = vipMembers()
	code, out, errOut := e.run()
	if code != 2 || len(e.api.writes()) != 0 {
		t.Fatalf("exit %d with %d writes; want exit 2 and none:\n%s%s", code, len(e.api.writes()), out, errOut)
	}
	for _, want := range []string{"node-1", "cp-1", "10.0.0.7", "10.0.0.1", "--machine-address 'node-1'=<ip>", "Nothing was recorded"} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}
}

// TestOnboardMachineAddressRecordsTheChosenAddress: the choice, by node ID or by hostname, is the address
// the machine is recorded at and the one the first key is tried at, not the walk's suggestion.
func TestOnboardMachineAddressRecordsTheChosenAddress(t *testing.T) {
	for _, who := range []string{"node-1", "cp-1"} {
		t.Run(who, func(t *testing.T) {
			e := newOnboard(t)
			e.result = vipMembers()
			code, out, errOut := e.run("--machine-address", who+"=10.0.0.1")
			if code != 0 {
				t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
			}
			if len(e.api.machines) != 2 || e.api.machines[0].endpoint != "10.0.0.1" {
				t.Errorf("machines %+v; want the control plane recorded at 10.0.0.1", e.api.machines)
			}
			if len(e.api.keys) != 1 || e.api.keys[0].in.Endpoint != "10.0.0.1" {
				t.Errorf("first keys %+v; want one tried at 10.0.0.1", e.api.keys)
			}
		})
	}
}

// TestOnboardChoiceDoesNotMakeAMemberTheFirstKeyEndpoint: a person's choice for the first control plane
// does not prove that address answers, so a later control plane member the discovery told apart carries
// the first key, as the web page does and the specification says (red when the choice counts as told apart).
func TestOnboardChoiceDoesNotMakeAMemberTheFirstKeyEndpoint(t *testing.T) {
	e := newOnboard(t)
	e.result = vipMembers()
	e.result.Members = append(e.result.Members, discover.Member{NodeID: "node-3", Hostname: "cp-3", Address: "10.0.0.3", Role: "controlplane",
		SMBIOSUUID: "77777777-8888-9999-aaaa-bbbbbbbbbbbb", Platform: "metal", Answered: true})
	code, out, errOut := e.run("--machine-address", "node-1=10.0.0.1")
	if code != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if len(e.api.keys) != 1 || e.api.keys[0].in.Endpoint != "10.0.0.3" {
		t.Errorf("first keys %+v; want one tried at 10.0.0.3", e.api.keys)
	}
}

// TestOnboardMachineAddressRefusals: each refused choice is exit 2 naming the flag, before any write.
func TestOnboardMachineAddressRefusals(t *testing.T) {
	for _, c := range []struct{ name, value, want string }{
		{"no equals sign", "node-1", "<node ID or hostname>=<ip>"},
		{"not an address", "node-1=cp-1", "not an IP address"},
		{"an address the member did not list", "node-1=10.0.0.9", "did not list 10.0.0.9"},
		{"a member that is not in the cluster", "node-9=10.0.0.1", "no member"},
		{"a member with no choice to make", "node-2=10.0.0.2", "no choice to make"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newOnboard(t)
			e.result = vipMembers()
			code, out, errOut := e.run("--machine-address", c.value)
			if code != 2 || !strings.Contains(errOut, c.want) || !strings.Contains(errOut, "--machine-address") || len(e.api.writes()) != 0 {
				t.Errorf("exit %d, stdout %q, stderr %q, %d writes; want exit 2 naming the flag and %q, no write", code, out, errOut, len(e.api.writes()), c.want)
			}
		})
	}
	t.Run("one member twice", func(t *testing.T) {
		e := newOnboard(t)
		e.result = vipMembers()
		code, _, errOut := e.run("--machine-address", "node-1=10.0.0.1", "--machine-address", "cp-1=10.0.0.7")
		if code != 2 || !strings.Contains(errOut, "twice") || len(e.api.writes()) != 0 {
			t.Errorf("exit %d, stderr %q, %d writes; want exit 2 naming the member twice, no write", code, errOut, len(e.api.writes()))
		}
	})
}

// TestOnboardMachineAddressSyntaxIsCheckedBeforeAnyRequest: a value that is no pair, no IP address, or an
// address with a zone is exit 2 before the identity read and the discovery, the requests that would
// otherwise fail first on an unreachable server. A zoned address would pass a listing check and fail the
// machine write after the cluster was recorded.
func TestOnboardMachineAddressSyntaxIsCheckedBeforeAnyRequest(t *testing.T) {
	for _, value := range []string{"node-1", "node-1=not-an-ip", "=10.0.0.1", "node-1=", "node-1=fe80::1%eth0"} {
		t.Run(value, func(t *testing.T) {
			e := newOnboard(t)
			e.result = vipMembers()
			code, out, errOut := e.run("--machine-address", value)
			if code != 2 || !strings.Contains(errOut, "--machine-address") || e.requests() != 0 {
				t.Errorf("exit %d, stdout %q, stderr %q, %d requests; want exit 2 naming the flag and no request at all", code, out, errOut, e.requests())
			}
		})
	}
}

// TestOnboardMachineAddressTakesAMappedSpelling: the address chosen is compared as the address it reaches.
func TestOnboardMachineAddressTakesAMappedSpelling(t *testing.T) {
	e := newOnboard(t)
	e.result = vipMembers()
	code, out, errOut := e.run("--machine-address", "node-1=::ffff:10.0.0.1")
	if code != 0 || e.api.machines[0].endpoint != "10.0.0.1" {
		t.Errorf("exit %d, stdout %q, stderr %q, machines %+v; want node-1 recorded at 10.0.0.1", code, out, errOut, e.api.machines)
	}
}

// TestOnboardRerunKeepsTheChoice: the rerun command a failed run prints carries --machine-address, so
// running it again chooses the same address.
func TestOnboardRerunKeepsTheChoice(t *testing.T) {
	a := onboardArgs{file: "t", name: "lab", kube: "https://k:6443", staging: "encrypted", machineAddr: []string{"node-1=10.0.0.1"}}
	if got := a.rerun(&env{}, false); !strings.Contains(got, "--machine-address 'node-1=10.0.0.1'") {
		t.Errorf("rerun %q lacks the choice", got)
	}
}

// TestOnboardExistingMachineAtAnotherAddress: a machine recorded earlier at an address the discovery
// does not read for it is named in the output, and nothing is written to it.
func TestOnboardExistingMachineAtAnotherAddress(t *testing.T) {
	e := newOnboard(t)
	if code, out, errOut := e.run(); code != 0 {
		t.Fatalf("first run: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	before := len(e.api.writes())
	e.result = vipMembers()
	e.result.Members[0].Address, e.result.Members[0].Uncertain = "10.0.0.7", false // the walk now reads the shared address as its own
	code, out, errOut := e.run("--skip-first-key")
	if code != 0 {
		t.Fatalf("second run: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if later := e.api.writes()[before:]; strings.Join(later, ",") != "POST /clusters,POST /machines,POST /machines" {
		t.Errorf("second run's writes %q; want the three refused creates only", later)
	}
	if !strings.Contains(out, "recorded at 10.0.0.1; this run read 10.0.0.7") || strings.Count(out, "recorded at") != 1 {
		t.Errorf("stdout lacks the one endpoint line:\n%s", out)
	}
	if e.api.machines[0].endpoint != "10.0.0.1" {
		t.Errorf("the recorded endpoint is now %q; nothing may change it", e.api.machines[0].endpoint)
	}
}

// TestEndpointDifferingNeedsARealDifference: the server stores an endpoint as host:port with the default port
// 50000, so a recorded "10.0.0.1:50000" is the address the discovery reads as "10.0.0.1", and the same holds
// for IPv6 in brackets; only another host or another port is a difference (red when the forms are compared as typed).
func TestEndpointDifferingNeedsARealDifference(t *testing.T) {
	for _, c := range []struct {
		recorded, address string
		differs           bool
	}{
		{"10.0.0.1:50000", "10.0.0.1", false},
		{"10.0.0.1", "10.0.0.1", false},
		{"[fd00::1]:50000", "fd00::1", false},
		{"[fd00::1]", "fd00::1", false},
		{"fd00::1", "fd00::1", false},
		{"[::ffff:10.0.0.1]:50000", "10.0.0.1", false},
		{"10.0.0.1:50000", "::ffff:10.0.0.1", false},
		{"[::ffff:10.0.0.1]:50000", "10.0.0.7", true},
		{"10.0.0.1:50001", "10.0.0.1", true},
		{"10.0.0.7:50000", "10.0.0.1", true},
		{"[fd00::2]:50000", "fd00::1", true},
	} {
		if got := endpointDiffers(c.recorded, discover.Member{Address: c.address}) != ""; got != c.differs {
			t.Errorf("recorded %q, read %q: differs %v, want %v", c.recorded, c.address, got, c.differs)
		}
	}
}

// TestClusterDiscoverGivesNoMachineAddForAnUncertainMember: the listing shows the member as undecided with
// every address it listed, prints no ready machine add for it, and takes the first key to a control-plane
// member that is told apart where there is one.
func TestClusterDiscoverGivesNoMachineAddForAnUncertainMember(t *testing.T) {
	res := vipMembers()
	res.Members = append(res.Members, discover.Member{NodeID: "n3", Hostname: "cp-2", Address: "10.0.0.3", Role: "controlplane", Platform: "metal", Answered: true})
	c := discoverFixture(t, res, nil)
	code, out, errOut := runCtl(t, "cluster", "discover", "--talosconfig", c.file)
	if code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if strings.Contains(out, "--talos-node-id 'node-1'") || strings.Contains(out, "--smbios-uuid 11111111-2222-3333-4444-555555555555") {
		t.Errorf("a machine add line for the member whose address is not told apart:\n%s", out)
	}
	for _, want := range []string{"Not recorded: node-1 (cp-1) lists an address the command cannot tell is its own", "10.0.0.7 (answered as this member)", "10.0.0.1 (answered as this member)", "--machine-address 'node-1'=<that address>"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if !strings.Contains(out, "--endpoint '10.0.0.3'") {
		t.Errorf("the first key is not taken to the control-plane member that is told apart:\n%s", out)
	}
}
