// Package placestest reads a text as Talos does, for the tests of what a change writes.
package placestest

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/config/configloader"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// TalosReads is what Talos' own loader takes from a text for each card: its addresses, routes and DHCP,
// whatever form states them, and whether Talos still runs DHCP on cards that no text names.
func TalosReads(t *testing.T, text ingest.Sanitized) string {
	t.Helper()
	cfg, err := configloader.NewFromBytes(text.Documents())
	if err != nil {
		t.Fatalf("Talos does not load the edited text: %v\n%s", err, text.Documents())
	}
	route := func(card, destination, gateway string) string {
		if destination == "" || strings.HasSuffix(destination, "/0") {
			destination = "default"
		}
		return fmt.Sprintf("%s route %s via %s", card, destination, gateway)
	}
	var out []string
	if m := cfg.Machine(); m != nil {
		for _, d := range m.Network().Devices() {
			for _, a := range d.Addresses() {
				out = append(out, d.Interface()+" address "+a)
			}
			for _, r := range d.Routes() {
				out = append(out, route(d.Interface(), r.Network(), r.Gateway()))
			}
			if d.DHCP() && d.DHCPOptions().IPv4() {
				out = append(out, d.Interface()+" dhcp4")
			}
			if d.DHCP() && d.DHCPOptions().IPv6() {
				out = append(out, d.Interface()+" dhcp6")
			}
		}
	}
	for _, l := range cfg.NetworkCommonLinkConfigs() {
		for _, a := range l.Addresses() {
			out = append(out, l.Name()+" address "+a.Address().String())
		}
		for _, r := range l.Routes() {
			destination, gateway := "", ""
			if d, ok := r.Destination().Get(); ok {
				destination = d.String()
			}
			if g, ok := r.Gateway().Get(); ok {
				gateway = g.String()
			}
			out = append(out, route(l.Name(), destination, gateway))
		}
	}
	for _, d := range cfg.NetworkDHCPConfigs() {
		kind := " dhcp6"
		if _, ok := d.(config.NetworkDHCPv4Config); ok {
			kind = " dhcp4"
		}
		out = append(out, d.Name()+kind)
	}
	slices.Sort(out)
	return strings.Join(append(out, fmt.Sprintf("default DHCP %v", cfg.RunDefaultDHCPOperators())), "\n")
}
