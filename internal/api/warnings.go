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
	warnNoAddress = "no-address"
	warnGateways  = "two-default-gateways"
	warnEviction  = "eviction-limits"
)

// warn gives the warnings of what the comparison shows as would, one for each sentence. Where Talos does not
// load it, the answer has no warnings member. A warning says nothing of whether it is so today: a sentence
// about cards can read the same and be about other routes.
func (b *comparisonBody) warn(today compile.Composed, would places.Result, secrets []string) {
	text, keys, err := would.WriteOut()
	if err != nil {
		return
	}
	var preview compile.Preview
	is, ok := composedBy(&preview, []compile.Part{{Text: text, Keys: keys}})
	if !ok {
		return
	}
	b.Warnings = []comparisonWarning{}
	if was, err := today.Config(); err == nil {
		if level := addressLevel(is.config); level < addressLevel(was) {
			b.Warnings = append(b.Warnings, comparisonWarning{Kind: warnNoAddress, Message: noAddress[level]})
		}
	}
	hides := func(v string) bool { return is.hides(v) || slices.Contains(secrets, v) }
	b.Warnings = append(b.Warnings, gatewayFindings(is.config, hides)...)
	b.Warnings = append(b.Warnings, evictionFindings(is.config, hides)...)
}

const noAddressFirst = "No card that leads out of the machine gets an address of its own from these settings. "

// noAddress is the sentence of each level that a machine can fall to (addressLevel).
var noAddress = [2]string{
	noAddressFirst + "If the machine gets none in another way, it leaves the network.",
	noAddressFirst + "Talos asks for one by itself only on cards that the settings do not name.",
}

// addressLevel says what a card that leads out gets from these settings: 2, an address, or Talos asks by
// itself and the old list names no such card; 1, Talos asks by itself, on the cards that the settings do not
// name; 0, neither. It reads the settings alone, and counts a card as addressed where they cannot say
// (persistence-api.md §3.7).
func addressLevel(cfg talos.Provider) int {
	if len(cfg.NetworkBGPInstanceConfigs()) > 0 { // BGP can reach an address that stands on no card that leads out
		return 2
	}
	inside, down, vlanDoc := map[string]bool{"lo": true}, map[string]bool{}, map[string]bool{}
	for _, l := range cfg.NetworkCommonLinkConfigs() {
		up := l.Up().ValueOr(true)
		switch l.(type) {
		case config.NetworkDummyLinkConfig, config.NetworkWireguardConfig:
			inside[l.Name()] = true
		case config.NetworkVLANConfig: // Talos sets its card up whatever it says, a VLAN also where the old list says dummy
			up, vlanDoc[l.Name()] = true, true
		}
		// With a link alias two names can be one card, and the later document decides.
		down[l.Name()] = !up && len(cfg.NetworkLinkAliasConfigs()) == 0
	}
	asks := func(on bool, o config.DHCPOptions) bool { return on && (o.IPv4() || o.IPv6()) }
	named := false // an entry of the old list is for a card that leads out
	for _, d := range devices(cfg) {
		name := d.Interface() // empty where a selector chooses the card
		if d.Ignore() {       // Talos does not ask on it, and it adds nothing
			named = named || name != "lo"
			continue
		}
		if name == "lo" || d.Dummy() || d.WireguardConfig() != nil {
			if name != "" && !vlanDoc[name] {
				inside[name] = true
			}
			continue
		}
		if inside[name] {
			continue
		}
		named = true
		if !down[name] && (len(d.Addresses()) > 0 || asks(d.DHCP(), d.DHCPOptions())) ||
			slices.ContainsFunc(d.Vlans(), func(v config.Vlan) bool {
				return !down[nethelpers.VLANLinkName(name, v.ID())] && (len(v.Addresses()) > 0 || asks(v.DHCP(), v.DHCPOptions()))
			}) {
			return 2
		}
	}
	counts := func(name string) bool { return !inside[name] && !down[name] }
	if slices.ContainsFunc(cfg.NetworkCommonLinkConfigs(), func(l config.NetworkCommonLinkConfig) bool {
		return counts(l.Name()) && len(l.Addresses()) > 0
	}) || slices.ContainsFunc(cfg.NetworkDHCPConfigs(), func(d config.NetworkDHCPConfig) bool { return counts(d.Name()) }) {
		return 2
	}
	switch {
	case !cfg.RunDefaultDHCPOperators():
		return 0
	case named:
		return 1
	}
	return 2
}

// defaultGateway is one default route with a gateway in the main table. secret says that the card's name
// comes from a secret.
type defaultGateway struct {
	card    string
	gateway netip.Addr
	secret  bool
}

// gatewayFindings names the default gateways that Talos keys as one route, of which one is installed: by
// its RouteID, with its default metric. Talos's own validation says this of link documents alone, so the
// old list is read here too. A gateway that a DHCP server gives stands in no text and is not counted.
func gatewayFindings(cfg talos.Provider, hides func(string) bool) []comparisonWarning {
	routes := map[string][]defaultGateway{} // by the key of the route, which starts with the family
	add := func(card string, secret bool, g netip.Addr, metric uint32) {
		family := nethelpers.FamilyInet4
		if g.Is6() {
			family = nethelpers.FamilyInet6
		}
		key := network.RouteID(nethelpers.TableMain, family, netip.Prefix{}, metric)
		if r := (defaultGateway{card, g, secret}); !slices.Contains(routes[key], r) {
			routes[key] = append(routes[key], r)
		}
	}
	for _, l := range cfg.NetworkCommonLinkConfigs() {
		for _, r := range l.Routes() {
			g, has := r.Gateway().Get()
			if to, _ := r.Destination().Get(); has && to.Bits() <= 0 && routeTable(r) == nethelpers.TableMain {
				add(l.Name(), hides(l.Name()), g, r.Metric().ValueOr(network.DefaultRouteMetric))
			}
		}
	}
	old := func(card string, secret bool, list []config.Route) {
		for _, r := range list {
			g, err := netip.ParseAddr(r.Gateway())
			if to := r.Network(); err != nil || to != "" && !strings.HasSuffix(to, "/0") {
				continue
			}
			metric := r.Metric()
			if metric == 0 {
				metric = network.DefaultRouteMetric
			}
			add(card, secret, g, metric)
		}
	}
	for i, d := range devices(cfg) {
		if d.Ignore() {
			continue
		}
		name, secret := d.Interface(), hides(d.Interface())
		if name == "" { // a card that a selector chooses
			name = fmt.Sprintf("entry %d of the old list", i+1)
		}
		old(name, secret, d.Routes())
		for _, v := range d.Vlans() {
			vlan := fmt.Sprintf("%s.%d", name, v.ID())
			if d.Interface() != "" {
				vlan = nethelpers.VLANLinkName(name, v.ID())
			}
			old(vlan, secret, v.Routes())
		}
	}
	var out []comparisonWarning
	said := map[string]bool{}
	for _, key := range slices.Sorted(maps.Keys(routes)) {
		if len(routes[key]) < 2 {
			continue
		}
		var cards []string
		secret := false
		for _, r := range routes[key] {
			cards, secret = append(cards, r.card), secret || r.secret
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
		if !said[message] { // two priorities of the same cards read as one sentence
			said[message] = true
			out = append(out, comparisonWarning{Kind: warnGateways, Message: message})
		}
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

// hardEvictionDefaults are the limits that the kubelet of Kubernetes v1.38.0 has by default
// (pkg/kubelet/eviction/defaults_linux.go). A list that is given switches off those that it does not name.
var hardEvictionDefaults = []string{"memory.available", "nodefs.available", "nodefs.inodesFree", "imagefs.available", "imagefs.inodesFree"}

// evictionReadIn is the minor version that hardEvictionDefaults and their merging were read in.
const evictionReadIn = "v1.38."

func evictionFindings(cfg talos.Provider, hides func(string) bool) []comparisonWarning {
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
	return []comparisonWarning{{Kind: warnEviction,
		Message: fmt.Sprintf("This list of eviction limits %s others off: %s. %s", verb, missing, remedy)}}
}
