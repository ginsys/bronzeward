package main

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/talos/discover"
)

// uncertainChoices is the sentence that names the addresses a member listed, for the person who must
// choose one: each with whether it answered as that member.
func uncertainChoices(m discover.Member) string {
	var parts []string
	for _, c := range m.Candidates {
		answered := "did not answer"
		if c.Answered {
			answered = "answered as this member"
		}
		parts = append(parts, sf("%s (%s)", client.Printable(c.Address), answered))
	}
	return strings.Join(parts, ", ")
}

// machineChoice is one --machine-address value: the node ID or hostname and the address chosen, as typed.
type machineChoice struct {
	raw, who string
	addr     netip.Addr
}

// parseMachineAddresses reads each --machine-address <node ID or hostname>=<ip>. It is the part of the
// check that needs no server and no discovery, so it runs before the first request: a value that is no
// pair, no IP address, or an address with a zone (a node endpoint takes none) is a usage error with
// nothing sent.
func parseMachineAddresses(values []string) ([]machineChoice, error) {
	var out []machineChoice
	for _, c := range values {
		who, ip, ok := strings.Cut(c, "=")
		if !ok || who == "" || ip == "" {
			return nil, usageError{fmt.Errorf("--machine-address takes <node ID or hostname>=<ip>, not %q", client.Printable(c))}
		}
		addr, err := netip.ParseAddr(ip)
		if err != nil || addr.Zone() != "" {
			return nil, usageError{fmt.Errorf("--machine-address %q: %q is not an IP address without a zone", client.Printable(c), client.Printable(ip))}
		}
		out = append(out, machineChoice{raw: c, who: who, addr: addr.Unmap()})
	}
	return out, nil
}

// chooseAddresses applies each choice to the member it names, then refuses while a member remains whose
// own address the discovery could not tell from one the members share. A choice must be one of the
// addresses the member listed, and it names one member: a name that two members report is not taken for
// either. Nothing is sent before it returns (operator-experience.md §5.2).
func chooseAddresses(res *discover.Result, choices []machineChoice) (map[string]bool, error) {
	chosen := map[int]bool{}
	byNode := map[string]bool{} // the node IDs a person chose for
	for _, mc := range choices {
		c, who, addr, ip := mc.raw, mc.who, mc.addr, mc.addr.String()
		found := -1
		for i, m := range res.Members {
			if m.NodeID != who && m.Hostname != who {
				continue
			}
			if found >= 0 {
				return nil, usageError{fmt.Errorf("--machine-address %q names more than one member: give the node ID", client.Printable(c))}
			}
			found = i
		}
		if found < 0 {
			return nil, usageError{fmt.Errorf("--machine-address %q: no member of the cluster has that node ID or hostname", client.Printable(c))}
		}
		m := &res.Members[found]
		if chosen[found] {
			return nil, usageError{fmt.Errorf("--machine-address names member %s twice", client.Printable(m.NodeID))}
		}
		if !m.Uncertain {
			return nil, usageError{fmt.Errorf("--machine-address %q: member %s has no choice to make: its address is %s", client.Printable(c), client.Printable(m.NodeID), client.Printable(m.Address))}
		}
		listed := false
		for _, cand := range m.Candidates {
			if a, err := netip.ParseAddr(cand.Address); err == nil && a.Unmap() == addr {
				listed = true
			}
		}
		if !listed {
			return nil, usageError{fmt.Errorf("--machine-address %q: member %s did not list %s; it listed %s", client.Printable(c), client.Printable(m.NodeID), client.Printable(ip), uncertainChoices(*m))}
		}
		m.Address, m.Uncertain, chosen[found], byNode[m.NodeID] = addr.String(), false, true, true
	}
	for _, m := range res.Members {
		if m.Uncertain {
			return nil, usageError{errors.New(sf("member %s (%s) lists an address the command cannot tell is its own, not one shared with other members: %s. Choose one with --machine-address %s=<ip>. Nothing was recorded",
				client.Printable(m.NodeID), client.Printable(m.Hostname), uncertainChoices(m), client.ShellWord(m.NodeID)))}
		}
	}
	return byNode, nil
}

// endpointKey is a Talos endpoint as host:port with the default port 50000 when it has none, an IPv6 host in
// brackets: the form the server stores (persistence-api.md §3.3), so a recorded "10.0.0.1:50000" and a read
// "10.0.0.1" are one endpoint. An IPv4-mapped IPv6 host is its IPv4 address: "[::ffff:10.0.0.1]:50000" is the
// same endpoint too.
func endpointKey(e string) string {
	host, port, err := net.SplitHostPort(e)
	if err != nil {
		host, port = strings.Trim(e, "[]"), "50000"
	}
	if a, err := netip.ParseAddr(host); err == nil && a.Is4In6() {
		host = a.Unmap().String()
	}
	return net.JoinHostPort(host, port)
}

// endpointDiffers is the line for a machine recorded before this run whose Talos endpoint is not the
// address the discovery read for it, "" when they are the same. It writes nothing: a recorded endpoint is
// changed with machine set-endpoint, by a person who has read both.
func endpointDiffers(recorded string, m discover.Member) string {
	if m.Address == "" || endpointKey(recorded) == endpointKey(m.Address) {
		return ""
	}
	return sf("recorded at %s; this run read %s as its own address. Nothing was changed: machine set-endpoint changes it.", client.Printable(recorded), client.Printable(m.Address))
}
