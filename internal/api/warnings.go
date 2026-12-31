package api

import (
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	talos "github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"github.com/siderolabs/talos/pkg/machinery/nethelpers"
	"github.com/siderolabs/talos/pkg/machinery/resources/network"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
)

// comparisonWarning says what a machine would get that a person may not expect. It refuses nothing. Its
// message holds names of cards and of eviction limits, and no other value of a setting.
type comparisonWarning struct {
	Kind        string             `json:"kind"`
	Message     string             `json:"message"`
	StandsToday bool               `json:"standsToday"`
	Settings    []configurationKey `json:"settings"`
	Changes     []string           `json:"changes"`
}

const (
	warnGateways  = "two-default-gateways"
	warnEviction  = "eviction-limits"
	warnNoAddress = "no-address"
)

// finding is a warning of one configuration. same tells it from the others of its kind, and about picks
// the settings of the answer that it reads.
type finding struct {
	kind, same, message string
	about               func(comparisonSetting) bool
}

// warn gives the warnings of the two configurations that the comparison shows: today's, as Talos composed
// it, and would. Where Talos does not load one of them, the answer has no warnings member.
func (b *comparisonBody) warn(today ingest.Sanitized, would places.Result) {
	text, keys, err := would.WriteOut()
	if err != nil {
		return
	}
	var preview compile.Preview
	is, ok := composedBy(&preview, []compile.Part{{Text: text, Keys: keys}})
	was, err := configloader.NewFromBytes(today.Documents())
	if !ok || err != nil {
		return
	}
	texts := []ingest.Sanitized{today, text}
	stood := map[string]bool{}
	for _, f := range append(gatewayFindings(was, texts), evictionFindings(was)...) {
		stood[f.kind+f.same] = true
	}
	found := append(gatewayFindings(is.config, texts), evictionFindings(is.config)...)
	// A machine that no card gives an address today is reached by something that no text shows.
	if addressed(was) && !addressed(is.config) {
		found = append(found, finding{kind: warnNoAddress,
			message: "No card gets an address from these settings: this machine would leave the network.",
			about: func(s comparisonSetting) bool {
				kind, _, _ := strings.Cut(s.Document, "/")
				card := places.ConfiguresCards(kind) || strings.HasPrefix(s.Pointer, places.CardList.Pointer)
				return card && s.Changed != nil && *s.Changed
			}})
	}
	b.Warnings = []comparisonWarning{}
	for _, f := range found {
		w := comparisonWarning{Kind: f.kind, Message: f.message, StandsToday: stood[f.kind+f.same],
			Settings: []configurationKey{}, Changes: []string{}}
		if w.StandsToday {
			w.Message += " This is so today already."
		}
		for _, s := range b.Settings {
			if f.about(s) {
				w.Settings = append(w.Settings, s.configurationKey)
				w.Changes = append(w.Changes, s.Changes...)
			}
		}
		slices.Sort(w.Changes)
		w.Changes = slices.Compact(w.Changes)
		b.Warnings = append(b.Warnings, w)
	}
}

// defaultGateway is one default route with a gateway in the main table.
type defaultGateway struct {
	card    string
	gateway netip.Addr
}

// gatewayFindings names the default gateways that Talos keys as one route, of which one is installed: by
// its RouteID, with its default metric. Talos's own validation says this of link documents alone, so the
// old list is read here too. A gateway that a DHCP server gives stands in no text and is not counted.
func gatewayFindings(cfg talos.Provider, texts []ingest.Sanitized) []finding {
	routes := map[string][]defaultGateway{} // by the key of the route, which starts with the family
	add := func(card string, g netip.Addr, metric uint32) {
		family := nethelpers.FamilyInet4
		if g.Is6() {
			family = nethelpers.FamilyInet6
		}
		key := network.RouteID(nethelpers.TableMain, family, netip.Prefix{}, metric)
		if r := (defaultGateway{card, g}); !slices.Contains(routes[key], r) {
			routes[key] = append(routes[key], r)
		}
	}
	for _, l := range cfg.NetworkCommonLinkConfigs() {
		for _, r := range l.Routes() {
			g, has := r.Gateway().Get()
			if to, _ := r.Destination().Get(); has && to.Bits() <= 0 && routeTable(r) == nethelpers.TableMain {
				add(l.Name(), g, r.Metric().ValueOr(network.DefaultRouteMetric))
			}
		}
	}
	old := func(card string, list []config.Route) {
		for _, r := range list {
			g, err := netip.ParseAddr(r.Gateway())
			if to := r.Network(); err != nil || to != "" && !strings.HasSuffix(to, "/0") {
				continue
			}
			metric := r.Metric()
			if metric == 0 {
				metric = network.DefaultRouteMetric
			}
			add(card, g, metric)
		}
	}
	for i, d := range devices(cfg) {
		name := d.Interface()
		if name == "" { // a card that a selector chooses
			name = fmt.Sprintf("entry %d of the old list", i+1)
		}
		old(name, d.Routes())
		for _, v := range d.Vlans() {
			old(fmt.Sprintf("%s.%d", name, v.ID()), v.Routes())
		}
	}
	var out []finding
	said := map[string]bool{}
	for _, key := range slices.Sorted(maps.Keys(routes)) {
		if len(routes[key]) < 2 {
			continue
		}
		var cards []string
		for _, r := range routes[key] {
			cards = append(cards, r.card)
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
			message = fmt.Sprintf("One card has more than one default gateway of the same priority (%s): %s.", family, cards[0])
		case 2:
			message = fmt.Sprintf("Two cards have a default gateway of the same priority (%s): %s and %s.", family, cards[0], cards[1])
		default:
			message = fmt.Sprintf("Cards %s and %s have a default gateway of the same priority (%s).",
				strings.Join(cards[:n-1], ", "), cards[n-1], family)
		}
		message += " Only one is used. Take one away or give one another metric."
		if said[message] {
			continue
		}
		said[message] = true
		var about []places.Key
		for _, card := range cards {
			about = append(about, places.CardKeys(card, texts...)...)
		}
		out = append(out, finding{kind: warnGateways, same: message, message: message, about: func(s comparisonSetting) bool {
			k := places.Key(s.configurationKey)
			return (k == places.CardList || k.Pointer == "/routes") && slices.Contains(about, k)
		}})
	}
	return out
}

// devices is the entries of the old interface list that Talos reads.
func devices(cfg talos.Provider) []config.Device {
	if cfg.Machine() == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(cfg.Machine().Network().Devices()), config.Device.Ignore)
}

// addressed reports whether some card that leads out gets an address: a written one, or one that DHCP gives,
// which Talos also asks for by itself where no document configures a card.
func addressed(cfg talos.Provider) bool {
	if cfg.RunDefaultDHCPOperators() || len(cfg.NetworkDHCPConfigs()) > 0 {
		return true
	}
	for _, l := range cfg.NetworkCommonLinkConfigs() {
		switch l.(type) {
		case config.NetworkDummyLinkConfig, config.NetworkWireguardConfig:
			continue
		}
		if l.Name() != "lo" && len(l.Addresses()) > 0 {
			return true
		}
	}
	dhcp := func(on bool, o config.DHCPOptions) bool { return on && (o.IPv4() || o.IPv6()) }
	return slices.ContainsFunc(devices(cfg), func(d config.Device) bool {
		if d.Dummy() || d.Interface() == "lo" || d.WireguardConfig() != nil {
			return false
		}
		return len(d.Addresses()) > 0 || dhcp(d.DHCP(), d.DHCPOptions()) || slices.ContainsFunc(d.Vlans(), func(v config.Vlan) bool {
			return len(v.Addresses()) > 0 || dhcp(v.DHCP(), v.DHCPOptions())
		})
	})
}

// hardEvictionDefaults are the limits that the kubelet of Kubernetes v1.38.0 has by default
// (pkg/kubelet/eviction/defaults_linux.go). A list that is given switches off those that it does not name.
var hardEvictionDefaults = []string{"memory.available", "nodefs.available", "nodefs.inodesFree", "imagefs.available", "imagefs.inodesFree"}

// evictionReadIn is the minor version that hardEvictionDefaults and their merging were read in.
const evictionReadIn = "v1.38."

func evictionFindings(cfg talos.Provider) []finding {
	k := cfg.K8sKubeletConfig()
	if k == nil {
		return nil
	}
	given, argument := map[string]bool{}, false
	for _, a := range k.ExtraArgs()["eviction-hard"] {
		for _, limit := range strings.Split(a, ",") {
			if name, _, ok := strings.Cut(limit, "<"); ok {
				given[strings.TrimSpace(name)], argument = true, true
			}
		}
	}
	if list, ok := k.ExtraConfig()["evictionHard"].(map[string]any); ok && !argument {
		for name := range list {
			given[name] = true
		}
	}
	missing := strings.Join(slices.DeleteFunc(slices.Clone(hardEvictionDefaults), func(n string) bool { return given[n] }), ", ")
	if merged, _ := k.ExtraConfig()["mergeDefaultEvictionSettings"].(bool); merged || len(given) == 0 || missing == "" {
		return nil
	}
	// What the argument does, and what another version does, was not read.
	verb, tag := "may switch", k.Image()
	tag, _, _ = strings.Cut(tag, "@")
	if _, tag, _ = strings.Cut(tag[strings.LastIndex(tag, "/")+1:], ":"); !argument && strings.HasPrefix(tag, evictionReadIn) {
		verb = "switches"
	}
	return []finding{{kind: warnEviction, same: missing,
		message: fmt.Sprintf("This list of eviction limits %s others off: %s. Add them, or set mergeDefaultEvictionSettings to true.", verb, missing),
		about: func(s comparisonSetting) bool {
			return slices.ContainsFunc([]string{"/evictionHard", "/mergeDefaultEvictionSettings", "/eviction-hard"},
				func(member string) bool { return strings.Contains(s.Pointer, member) })
		}}}
}
