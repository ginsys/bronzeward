package api

import (
	"bytes"
	"net/netip"
	"reflect"
	"slices"
	"strings"

	talos "github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/nethelpers"
	"github.com/siderolabs/talos/pkg/machinery/resources/network"
	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/places"
)

// cardNotKept refuses a card whose write would not give the card what is typed, or would change something
// else.
const cardNotKept = "Writing this card would change something else of this machine's network, so it cannot be changed here yet."

// cardOrdersDiffer refuses every card of a machine whose network cards the place rules read otherwise than
// today's order does.
const cardOrdersDiffer = "The texts of this machine give its network cards differently in today's order and by their place, " +
	"so no card can be changed here yet."

// cardCheck holds writes of cards against the texts of one machine, the own text first. What the machine
// gets as they stand is composed once, for every card, with one Preview, so that a secret is the same text
// in every composition.
type cardCheck struct {
	at      places.Machine
	texts   []placedText
	preview compile.Preview

	composed, readable bool
	today, was         composedMachine
	refused            []places.Key
	kept               int // how many writes cardKeeps composed
}

// standing composes the stored texts, in today's order and by the place rules, and reports whether both can
// be read.
func (k *cardCheck) standing() bool {
	if k.composed {
		return k.readable
	}
	k.composed = true
	parts := make([]compile.Part, len(k.texts))
	for i, t := range k.texts {
		parts[i] = compile.Part{Text: t.Body, Keys: t.Keys}
	}
	var ok bool
	if k.today, ok = composedBy(&k.preview, parts); ok {
		k.was, k.refused, k.readable = machineGets(&k.preview, k.at, k.plain())
	}
	return k.readable
}

// plain is the texts as the place rules take them.
func (k *cardCheck) plain() []places.Text {
	out := make([]places.Text, len(k.texts))
	for i, t := range k.texts {
		out[i] = t.Text
	}
	return out
}

// cardKeeps says why writing c into the machine's own text would not give the card what c states, or would
// change something else of what the machine gets, "" where neither (persistence-api.md §3.7). Both sides
// are read as the comparison reads them: by the place rules, composed by Talos. Where the stored texts do
// not compose, or the row does not fit them, it has nothing to say: the comparison tells why.
func cardKeeps(k *cardCheck, c places.Card) string {
	own, unfit, err := places.Edit(k.texts[0].Body, []places.Change{{Act: places.ActSet, Key: places.CardList, Card: &c}})
	if err != nil || len(unfit) > 0 || !k.standing() {
		return ""
	}
	today, was := k.today, k.was
	// The write of the card would drop what a row cannot state, whatever is typed.
	if !cardReads(today.config, c.Name).stated() {
		return cardNotKept
	}
	// What the place rules read otherwise than today's order, as a list under a null tag, they would read
	// so on both sides.
	if today.config.RunDefaultDHCPOperators() != was.config.RunDefaultDHCPOperators() ||
		!reflect.DeepEqual(cardParts(besideCard(today.text, c)), cardParts(besideCard(was.text, c))) {
		return cardOrdersDiffer
	}
	// A row that leaves the own text as it is changes nothing: only what the card gets now is asked.
	if now := cardReads(was.config, c.Name); bytes.Equal(own.Documents(), k.texts[0].Body.Documents()) &&
		sameSet(now.addresses, c.Addresses) && sameSet(now.gateways, c.Gateways) && now.dhcp4 == c.DHCP {
		return ""
	}
	k.kept++
	plain := k.plain()
	plain[0].Body = own
	is, edited, ok := machineGets(&k.preview, k.at, plain)
	if !ok || slices.ContainsFunc(edited, func(key places.Key) bool { return !slices.Contains(k.refused, key) }) {
		return cardNotKept
	}
	before, after := cardReads(was.config, c.Name), cardReads(is.config, c.Name)
	if !sameSet(after.addresses, c.Addresses) || !sameSet(after.gateways, c.Gateways) || after.dhcp4 != c.DHCP ||
		after.dhcp6 != before.dhcp6 || is.config.RunDefaultDHCPOperators() != was.config.RunDefaultDHCPOperators() ||
		!reflect.DeepEqual(cardLast(besideCard(is.text, c), c.Name), cardLast(besideCard(was.text, c), c.Name)) {
		return cardNotKept
	}
	// Where the documents stand decides which of two routes Talos installs: another card keeps its routes,
	// but for a default route of a family whose gateway the row changes.
	changed := map[bool]bool{}
	for _, six := range []bool{false, true} {
		other := func(g netip.Addr) bool { return g.Is6() != six }
		changed[six] = !sameSet(slices.DeleteFunc(slices.Clone(before.gateways), other), slices.DeleteFunc(slices.Clone(c.Gateways), other))
	}
	now := documentRoutes(is.config)
	for key, r := range documentRoutes(was.config) {
		byDefault := key.table == nethelpers.TableMain && !key.to.IsValid()
		if r.link != c.Name && !(byDefault && changed[key.six]) && now[key] != r {
			return cardNotKept
		}
	}
	return ""
}

// cardLast is docs with the written card's own documents at the end: the write can move them ahead of a
// fragment's. A document that lists other links keeps its place, which decides who gets a link.
func cardLast(docs []any, name string) []any {
	var others, own []any
	for _, d := range docs {
		doc, _ := d.(map[string]any)
		kind, _ := doc["kind"].(string)
		if doc["name"] == name && places.ConfiguresCards(kind) && kind != "DHCPv6Config" &&
			doc["links"] == nil && doc["peer"] == nil {
			own = append(own, d)
		} else {
			others = append(others, d)
		}
	}
	slices.SortStableFunc(own, func(a, b any) int {
		return strings.Compare(a.(map[string]any)["kind"].(string), b.(map[string]any)["kind"].(string))
	})
	return append(others, own...)
}

// routeKey is what Talos installs one route for. Its installedRoute is the link and gateway it gets.
type routeKey struct {
	table  nethelpers.RoutingTable
	six    bool
	to     netip.Prefix // invalid for a default route
	metric uint32
}

type installedRoute struct {
	link    string
	gateway netip.Addr
}

// documentRoutes is the routes of the documents that Talos 1.15 installs: of one table, family,
// destination and metric the first document's (route_config.go of Talos). The old list needs no look: its
// cards stand by their names and a document's route counts over one of theirs, so no write moves them.
func documentRoutes(cfg talos.Provider) map[routeKey]installedRoute {
	out := map[routeKey]installedRoute{}
	for _, l := range cfg.NetworkCommonLinkConfigs() {
		for _, r := range l.Routes() {
			g, _ := r.Gateway().Get()
			to, _ := r.Destination().Get()
			key := routeKey{table: routeTable(r), six: g.Is6() || to.Addr().Is6(), metric: r.Metric().ValueOr(network.DefaultRouteMetric)}
			if to.Bits() > 0 {
				key.to = to.Masked()
			}
			if _, taken := out[key]; !taken {
				out[key] = installedRoute{l.Name(), g}
			}
		}
	}
	return out
}

// routeTable is the table of r; one that is left out or unspecified is the main table.
func routeTable(r config.NetworkRouteConfig) nethelpers.RoutingTable {
	if t := r.Table().ValueOr(nethelpers.TableMain); t != nethelpers.TableUnspec {
		return t
	}
	return nethelpers.TableMain
}

// composedMachine is what a machine gets, as text and as Talos loads it. config holds a made-up text in the
// place of each secret, where hides says so.
type composedMachine struct {
	text   []byte
	config talos.Provider
	hides  func(string) bool
}

// machineGets composes texts by the place rules. refused are the settings that the rules refuse, which
// stand in no composed text.
func machineGets(p *compile.Preview, at places.Machine, texts []places.Text) (out composedMachine, refused []places.Key, ok bool) {
	decided, err := places.Decide(at, nil, texts)
	if err != nil {
		return out, nil, false
	}
	result := decided.Lift()
	for _, f := range result.Refusals {
		refused = append(refused, f.Key)
	}
	result.Refusals = nil
	text, keys, err := result.WriteOut()
	if err != nil {
		return out, nil, false
	}
	out, ok = composedBy(p, []compile.Part{{Text: text, Keys: keys}})
	return out, refused, ok
}

// composedBy is what Talos makes of parts in their order.
func composedBy(p *compile.Preview, parts []compile.Part) (out composedMachine, ok bool) {
	composed, err := p.Compose(parts)
	if err != nil {
		return out, false
	}
	out.text, out.hides = composed.Text.Documents(), composed.Hides
	out.config, err = composed.Config()
	return out, err == nil
}

// cardParts is what states network cards in the documents of besideCard: the old list and the documents
// that configure network cards.
func cardParts(docs []any) (out []any) {
	for _, d := range docs {
		doc, _ := d.(map[string]any)
		if kind, _ := doc["kind"].(string); kind != "" {
			if places.ConfiguresCards(kind) {
				out = append(out, doc)
			}
			continue
		}
		machine, _ := doc["machine"].(map[string]any)
		network, _ := machine["network"].(map[string]any)
		out = append(out, network["interfaces"])
	}
	return out
}

// cardState is what Talos reads of one card that a row states, and whether it runs DHCPv6, which no write
// of a row may move.
type cardState struct {
	addresses         []netip.Prefix
	gateways, sources []netip.Addr // sources of the default routes
	dhcp4, dhcp6      bool
}

// stated reports whether a row can state what s has: every address and gateway, where Talos takes the
// unspecified gateway for none, and the source of a default route only as an address of the card, because a
// write takes every other source out.
func (s cardState) stated() bool {
	own := func(a netip.Addr) bool {
		return slices.ContainsFunc(s.addresses, func(p netip.Prefix) bool { return p.Addr() == a })
	}
	return !slices.ContainsFunc(s.addresses, func(p netip.Prefix) bool { return !p.IsValid() }) &&
		!slices.ContainsFunc(s.gateways, func(g netip.Addr) bool { return !g.IsValid() || g.IsUnspecified() }) &&
		!slices.ContainsFunc(s.sources, func(a netip.Addr) bool { return !own(a) })
}

// cardReads reads the card name in whatever form states it. An address or a gateway that does not read
// stands as the zero value, which no row states; so does the gateway of an old list's route whose source
// does not read, because Talos skips that route, and the gateway of a default route whose destination is of
// the other address family, which a row would write as another route.
func cardReads(cfg talos.Provider, name string) (out cardState) {
	gateway := func(to netip.Prefix, g netip.Addr) {
		if to.IsValid() && g.IsValid() && to.Addr().Is4() != g.Is4() {
			g = netip.Addr{}
		}
		out.gateways = append(out.gateways, g)
	}
	address := func(s string) {
		p, err := netip.ParsePrefix(s)
		// The old list takes an address without a length as that one address (parseIPOrIPPrefix in
		// address_config.go of Talos 1.15).
		if a, bare := netip.ParseAddr(s); err != nil && bare == nil {
			p = netip.PrefixFrom(a, a.BitLen())
		}
		out.addresses = append(out.addresses, p)
	}
	if m := cfg.Machine(); m != nil {
		for _, d := range m.Network().Devices() {
			if d.Interface() != name {
				continue
			}
			for _, a := range d.Addresses() {
				address(a)
			}
			for _, r := range d.Routes() {
				// Talos skips a route whose destination it cannot read (route_config.go of Talos 1.15).
				to, err := netip.ParsePrefix(r.Network())
				if r.Network() != "" && (err != nil || to.Bits() != 0) {
					continue
				}
				g, _ := netip.ParseAddr(r.Gateway())
				if s := r.Source(); s != "" {
					// Talos takes the unspecified source for none.
					if source, err := netip.ParseAddr(s); err != nil {
						g = netip.Addr{}
					} else if !source.IsUnspecified() {
						out.sources = append(out.sources, source)
					}
				}
				gateway(to, g)
			}
			out.dhcp4 = out.dhcp4 || d.DHCP() && d.DHCPOptions().IPv4()
			out.dhcp6 = out.dhcp6 || d.DHCP() && d.DHCPOptions().IPv6()
		}
	}
	for _, l := range cfg.NetworkCommonLinkConfigs() {
		if l.Name() != name {
			continue
		}
		for _, a := range l.Addresses() {
			out.addresses = append(out.addresses, a.Address())
		}
		for _, r := range l.Routes() {
			if d, ok := r.Destination().Get(); (!ok || d.Bits() == 0) && routeTable(r) == nethelpers.TableMain {
				g, _ := r.Gateway().Get()
				gateway(d, g)
				if source, ok := r.Source().Get(); ok && !source.IsUnspecified() {
					out.sources = append(out.sources, source)
				}
			}
		}
	}
	for _, d := range cfg.NetworkDHCPConfigs() {
		if _, four := d.(config.NetworkDHCPv4Config); four && d.Name() == name {
			out.dhcp4 = true
		}
	}
	return out
}

// sameSet reports whether a and b hold the same values; Talos installs one that stands twice once.
func sameSet[T comparable](a, b []T) bool {
	in := func(l []T) func(T) bool { return func(v T) bool { return !slices.Contains(l, v) } }
	return !slices.ContainsFunc(a, in(b)) && !slices.ContainsFunc(b, in(a))
}

// besideCard is the composed documents without what a row of c states: the addresses, default routes and
// DHCP of that card. The DHCPv6 of the old list is read by cardReads, because a write can spell it anew.
func besideCard(text []byte, c places.Card) []any {
	var out []any
	decoder := yaml.NewDecoder(bytes.NewReader(text))
	for {
		var doc map[string]any
		if decoder.Decode(&doc) != nil {
			return out // the end: Talos wrote the text, so it decodes
		}
		switch kind, _ := doc["kind"].(string); {
		case kind == "":
			dropEntry(doc, c.Name)
		case doc["name"] != c.Name || kind == "DHCPv6Config":
		case kind == "DHCPv4Config" && !c.DHCP:
			continue
		default:
			delete(doc, "addresses")
			dropDefaultRoutes(doc, "destination")
			// apiVersion, kind and name are left of a document that the write makes.
			if rest, _ := filled(doc).(map[string]any); len(rest) == 3 {
				continue
			}
		}
		if v := filled(doc); v != nil {
			out = append(out, v)
		}
	}
}

// dropEntry takes what a row states out of the old list's entries of the card name.
func dropEntry(doc map[string]any, name string) {
	machine, _ := doc["machine"].(map[string]any)
	network, _ := machine["network"].(map[string]any)
	entries, _ := network["interfaces"].([]any)
	var kept []any
	for _, e := range entries {
		if entry, ok := e.(map[string]any); ok && entry["interface"] == name {
			delete(entry, "addresses")
			delete(entry, "cidr")
			delete(entry, "dhcp")
			if options, ok := entry["dhcpOptions"].(map[string]any); ok {
				delete(options, "ipv4")
				delete(options, "ipv6")
			}
			dropDefaultRoutes(entry, "network")
			if filled(entry); len(entry) == 1 {
				continue
			}
		}
		kept = append(kept, e)
	}
	if network != nil {
		network["interfaces"] = kept
	}
}

// dropDefaultRoutes takes the default routes out of block; to names a route's destination.
func dropDefaultRoutes(block map[string]any, to string) {
	routes, _ := block["routes"].([]any)
	if routes == nil {
		return
	}
	block["routes"] = slices.DeleteFunc(routes, func(v any) bool {
		r, ok := v.(map[string]any)
		destination, _ := r[to].(string)
		table := r["table"]
		return ok && (destination == "" || strings.HasSuffix(destination, "/0")) &&
			(table == nil || table == "main" || table == "unspec")
	})
}

// filled is v without the empty blocks and lists in it, nil where nothing is left.
func filled(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, m := range t {
			if f := filled(m); f != nil {
				t[k] = f
			} else {
				delete(t, k)
			}
		}
		if len(t) == 0 {
			return nil
		}
	case []any:
		var out []any
		for _, m := range t {
			if f := filled(m); f != nil {
				out = append(out, f)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	return v
}
