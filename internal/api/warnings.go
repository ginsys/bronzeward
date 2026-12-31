package api

import (
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	talos "github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/nethelpers"
	"github.com/siderolabs/talos/pkg/machinery/resources/network"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/places"
)

// comparisonWarning says what a machine would get that a person may not expect. It refuses nothing. Its
// message holds names of cards and of eviction limits, and no other value of a setting.
type comparisonWarning struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

const (
	warnGateways  = "two-default-gateways"
	warnEviction  = "eviction-limits"
	warnNoAddress = "no-address"
)

// finding is a warning of one configuration. same tells it from the others of its kind, and times counts
// the collisions that say it. unnamed says that a card of it has no plain written name, so the same
// sentence can be about another card: it is never taken for the warning of another configuration.
type finding struct {
	kind, same, message string
	times               int
	unnamed             bool
}

// warn gives the warnings of the two configurations that the comparison shows: today's, as Talos composed
// it, and would. Where Talos does not load one of them, the answer has no warnings member.
func (b *comparisonBody) warn(today compile.Composed, would places.Result) {
	text, keys, err := would.WriteOut()
	if err != nil {
		return
	}
	var preview compile.Preview
	is, ok := composedBy(&preview, []compile.Part{{Text: text, Keys: keys}})
	was, err := today.Config()
	if !ok || err != nil {
		return
	}
	stood := map[string]int{}
	for _, f := range append(gatewayFindings(was, today.Hides), evictionFindings(was, today.Hides)...) {
		if !f.unnamed {
			stood[f.kind+f.same] = f.times
		}
	}
	found := append(gatewayFindings(is.config, is.hides), evictionFindings(is.config, is.hides)...)
	// A machine that no card gives an address today is reached by something that no text shows.
	if addressed(was) && !addressed(is.config) {
		found = append(found, finding{kind: warnNoAddress, times: 1,
			message: "No card gets an address from these settings: this machine would leave the network."})
	}
	b.Warnings = []comparisonWarning{}
	for _, f := range found {
		if !f.unnamed && stood[f.kind+f.same] >= f.times {
			f.message += " This is so today already."
		}
		b.Warnings = append(b.Warnings, comparisonWarning{Kind: f.kind, Message: f.message})
	}
}

// defaultGateway is one default route with a gateway in the main table. secret says that the card's name
// comes from a secret, chosen that a selector picks the card.
type defaultGateway struct {
	card           string
	gateway        netip.Addr
	secret, chosen bool
}

// gatewayFindings names the default gateways that Talos keys as one route, of which one is installed: by
// its RouteID, with its default metric. Talos's own validation says this of link documents alone, so the
// old list is read here too. A gateway that a DHCP server gives stands in no text and is not counted.
func gatewayFindings(cfg talos.Provider, hides func(string) bool) []finding {
	routes := map[string][]defaultGateway{} // by the key of the route, which starts with the family
	add := func(card string, secret, chosen bool, g netip.Addr, metric uint32) {
		family := nethelpers.FamilyInet4
		if g.Is6() {
			family = nethelpers.FamilyInet6
		}
		key := network.RouteID(nethelpers.TableMain, family, netip.Prefix{}, metric)
		if r := (defaultGateway{card, g, secret, chosen}); !slices.Contains(routes[key], r) {
			routes[key] = append(routes[key], r)
		}
	}
	for _, l := range cfg.NetworkCommonLinkConfigs() {
		for _, r := range l.Routes() {
			g, has := r.Gateway().Get()
			if to, _ := r.Destination().Get(); has && to.Bits() <= 0 && routeTable(r) == nethelpers.TableMain {
				add(l.Name(), hides(l.Name()), false, g, r.Metric().ValueOr(network.DefaultRouteMetric))
			}
		}
	}
	old := func(card string, secret, chosen bool, list []config.Route) {
		for _, r := range list {
			g, err := netip.ParseAddr(r.Gateway())
			if to := r.Network(); err != nil || to != "" && !strings.HasSuffix(to, "/0") {
				continue
			}
			metric := r.Metric()
			if metric == 0 {
				metric = network.DefaultRouteMetric
			}
			add(card, secret, chosen, g, metric)
		}
	}
	for i, d := range devices(cfg) {
		if d.Ignore() {
			continue
		}
		name, secret, chosen := d.Interface(), hides(d.Interface()), d.Interface() == ""
		if chosen { // a card that a selector chooses
			name = fmt.Sprintf("entry %d of the old list", i+1)
		}
		old(name, secret, chosen, d.Routes())
		for _, v := range d.Vlans() {
			vlan := fmt.Sprintf("%s.%d", name, v.ID())
			if d.Interface() != "" {
				vlan = nethelpers.VLANLinkName(name, v.ID())
			}
			old(vlan, secret, chosen, v.Routes())
		}
	}
	var out []finding
	said := map[string]int{} // where a sentence stands in out
	for _, key := range slices.Sorted(maps.Keys(routes)) {
		if len(routes[key]) < 2 {
			continue
		}
		var cards []string
		secret, unnamed := false, len(cfg.NetworkLinkAliasConfigs()) > 0 // a link alias is a selector's name
		for _, r := range routes[key] {
			cards, secret, unnamed = append(cards, r.card), secret || r.secret, unnamed || r.secret || r.chosen
		}
		slices.Sort(cards)
		cards = slices.Compact(cards)
		family := "IPv4"
		if routes[key][0].gateway.Is6() {
			family = "IPv6"
		}
		var message string
		switch n := len(cards); n {
		case 1:
			message = fmt.Sprintf("One card has more than one default gateway of the same priority (%s)", family)
		case 2:
			message = fmt.Sprintf("Two cards have a default gateway of the same priority (%s)", family)
		default:
			message = fmt.Sprintf("Several cards have a default gateway of the same priority (%s)", family)
		}
		// A name that comes from a secret is not said, and then no name is.
		switch n := len(cards); {
		case secret:
			message += "."
		case n == 1:
			message += ": " + cards[0] + "."
		case n == 2:
			message += ": " + cards[0] + " and " + cards[1] + "."
		default:
			message = fmt.Sprintf("Cards %s and %s have a default gateway of the same priority (%s).",
				strings.Join(cards[:n-1], ", "), cards[n-1], family)
		}
		message += " Only one is used. Take one away or give one another metric."
		if i, ok := said[message]; ok {
			out[i].times++
			out[i].unnamed = out[i].unnamed || unnamed
			continue
		}
		said[message] = len(out)
		out = append(out, finding{kind: warnGateways, same: message, message: message, times: 1, unnamed: unnamed})
	}
	return out
}

// devices is the entries of the old interface list, those that Talos ignores included.
func devices(cfg talos.Provider) []config.Device {
	if cfg.Machine() == nil {
		return nil
	}
	return cfg.Machine().Network().Devices()
}

// addressed reports whether some card that leads out gets an address: a written one, or one that DHCP gives,
// which Talos also asks for by itself where no document configures a card.
func addressed(cfg talos.Provider) bool {
	if cfg.RunDefaultDHCPOperators() {
		return true
	}
	inside := map[string]bool{"lo": true} // the cards that lead nowhere out
	for _, l := range cfg.NetworkCommonLinkConfigs() {
		switch l.(type) {
		case config.NetworkDummyLinkConfig, config.NetworkWireguardConfig:
			inside[l.Name()] = true
			continue
		}
		if l.Name() != "lo" && len(l.Addresses()) > 0 {
			return true
		}
	}
	dhcp := func(on bool, o config.DHCPOptions) bool { return on && (o.IPv4() || o.IPv6()) }
	for _, d := range devices(cfg) {
		if d.Ignore() { // Talos skips the whole entry
			continue
		}
		if d.Dummy() || d.WireguardConfig() != nil {
			inside[d.Interface()] = true
		}
		if inside[d.Interface()] {
			continue
		}
		if len(d.Addresses()) > 0 || dhcp(d.DHCP(), d.DHCPOptions()) || slices.ContainsFunc(d.Vlans(), func(v config.Vlan) bool {
			return len(v.Addresses()) > 0 || dhcp(v.DHCP(), v.DHCPOptions())
		}) {
			return true
		}
	}
	return slices.ContainsFunc(cfg.NetworkDHCPConfigs(), func(d config.NetworkDHCPConfig) bool { return !inside[d.Name()] })
}

// hardEvictionDefaults are the limits that the kubelet of Kubernetes v1.38.0 has by default
// (pkg/kubelet/eviction/defaults_linux.go). A list that is given switches off those that it does not name.
var hardEvictionDefaults = []string{"memory.available", "nodefs.available", "nodefs.inodesFree", "imagefs.available", "imagefs.inodesFree"}

// evictionReadIn is the minor version that hardEvictionDefaults and their merging were read in.
const evictionReadIn = "v1.38."

func evictionFindings(cfg talos.Provider, hides func(string) bool) []finding {
	k := cfg.K8sKubeletConfig()
	// What an argument from a secret names is not known, so nothing is said of the limits.
	if k == nil || slices.ContainsFunc(k.ExtraArgs()["eviction-hard"], hides) {
		return nil
	}
	// The kubelet's argument replaces the whole list of its configuration, the merged defaults with it, also
	// where it is empty (component-base, LangleSeparatedMapStringString.Set).
	given, argument := map[string]bool{}, len(k.ExtraArgs()["eviction-hard"]) > 0
	for _, a := range k.ExtraArgs()["eviction-hard"] {
		for _, limit := range strings.Split(a, ",") {
			if name, _, ok := strings.Cut(limit, "<"); ok {
				given[strings.TrimSpace(name)] = true
			}
		}
	}
	if list, ok := k.ExtraConfig()["evictionHard"].(map[string]any); ok && !argument {
		for name := range list {
			given[name] = true
		}
	}
	missing := strings.Join(slices.DeleteFunc(slices.Clone(hardEvictionDefaults), func(n string) bool { return given[n] }), ", ")
	merged, _ := k.ExtraConfig()["mergeDefaultEvictionSettings"].(bool)
	if missing == "" || !argument && (merged || len(given) == 0) {
		return nil
	}
	// What the argument does, and what another version does, was not read.
	verb, remedy, tag := "may switch", "Add them, or set mergeDefaultEvictionSettings to true.", k.Image()
	tag, _, _ = strings.Cut(tag, "@")
	if _, tag, _ = strings.Cut(tag[strings.LastIndex(tag, "/")+1:], ":"); !argument && strings.HasPrefix(tag, evictionReadIn) {
		verb = "switches"
	}
	if argument {
		remedy = "Add them to the eviction-hard argument of the kubelet."
	}
	return []finding{{kind: warnEviction, same: missing, times: 1,
		message: fmt.Sprintf("This list of eviction limits %s others off: %s. %s", verb, missing, remedy)}}
}
