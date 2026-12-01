package main

import (
	"errors"
	"fmt"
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

// chooseAddresses applies each --machine-address <node ID or hostname>=<ip> to the member it names, then
// refuses while a member remains whose own address the discovery could not tell from one the members
// share. A choice must be one of the addresses the member listed, and it names one member: a name that
// two members report is not taken for either. Nothing is sent before it returns (operator-experience.md
// §5.2).
func chooseAddresses(res *discover.Result, choices []string) error {
	chosen := map[int]bool{}
	for _, c := range choices {
		who, ip, ok := strings.Cut(c, "=")
		if !ok || who == "" || ip == "" {
			return usageError{fmt.Errorf("--machine-address takes <node ID or hostname>=<ip>, not %q", client.Printable(c))}
		}
		addr, err := netip.ParseAddr(ip)
		if err != nil {
			return usageError{fmt.Errorf("--machine-address %q: %q is not an IP address", client.Printable(c), client.Printable(ip))}
		}
		found := -1
		for i, m := range res.Members {
			if m.NodeID != who && m.Hostname != who {
				continue
			}
			if found >= 0 {
				return usageError{fmt.Errorf("--machine-address %q names more than one member: give the node ID", client.Printable(c))}
			}
			found = i
		}
		if found < 0 {
			return usageError{fmt.Errorf("--machine-address %q: no member of the cluster has that node ID or hostname", client.Printable(c))}
		}
		m := &res.Members[found]
		if chosen[found] {
			return usageError{fmt.Errorf("--machine-address names member %s twice", client.Printable(m.NodeID))}
		}
		if !m.Uncertain {
			return usageError{fmt.Errorf("--machine-address %q: member %s has no choice to make: its address is %s", client.Printable(c), client.Printable(m.NodeID), client.Printable(m.Address))}
		}
		listed := false
		for _, cand := range m.Candidates {
			if a, err := netip.ParseAddr(cand.Address); err == nil && a == addr {
				listed = true
			}
		}
		if !listed {
			return usageError{fmt.Errorf("--machine-address %q: member %s did not list %s; it listed %s", client.Printable(c), client.Printable(m.NodeID), client.Printable(ip), uncertainChoices(*m))}
		}
		m.Address, m.Uncertain, chosen[found] = addr.String(), false, true
	}
	for _, m := range res.Members {
		if m.Uncertain {
			return usageError{errors.New(sf("member %s (%s) lists several addresses and the command cannot tell which is its own: %s. Choose one with --machine-address %s=<ip>. Nothing was recorded",
				client.Printable(m.NodeID), client.Printable(m.Hostname), uncertainChoices(m), client.ShellWord(m.NodeID)))}
		}
	}
	return nil
}

// endpointDiffers is the line for a machine recorded before this run whose Talos endpoint is not the
// address the discovery read for it, "" when they are the same. It writes nothing: a recorded endpoint is
// changed with machine set-endpoint, by a person who has read both.
func endpointDiffers(recorded string, m discover.Member) string {
	if m.Address == "" || recorded == endpointArg(m.Address) || recorded == m.Address {
		return ""
	}
	return sf("recorded at %s; this run read %s as its own address. Nothing was changed: machine set-endpoint changes it.", client.Printable(recorded), client.Printable(m.Address))
}
