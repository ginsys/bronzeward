package api

import (
	"bytes"
	"net/netip"
	"reflect"
	"slices"
	"strings"

	talos "github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/places"
)

// cardKeeps reports whether writing c into a machine's own text, the first of texts, gives the card what c
// states and changes nothing else of what the machine gets (persistence-api.md §3.7). Both sides are read
// as the comparison reads them: by the place rules, composed by Talos, with one Preview, so that a secret
// is the same text on both. Where the stored texts do not compose, or the row does not fit them, it has
// nothing to say: the comparison tells why.
func cardKeeps(at places.Machine, texts []placedText, c places.Card) bool {
	own, unfit, err := places.Edit(texts[0].Body, []places.Change{{Act: places.ActSet, Key: places.CardList, Card: &c}})
	if err != nil || len(unfit) > 0 {
		return true
	}
	plain := make([]places.Text, len(texts))
	parts := make([]compile.Part, len(texts))
	for i, t := range texts {
		plain[i], parts[i] = t.Text, compile.Part{Text: t.Body, Keys: t.Keys}
	}
	var preview compile.Preview
	today, ok := composedBy(&preview, parts)
	if !ok {
		return true
	}
	was, stored, ok := machineGets(&preview, at, plain)
	if !ok {
		return true
	}
	// What the place rules read otherwise than today's order, as a list under a null tag, they would read
	// so on both sides.
	if today.config.RunDefaultDHCPOperators() != was.config.RunDefaultDHCPOperators() ||
		!reflect.DeepEqual(cardParts(besideCard(today.text, c)), cardParts(besideCard(was.text, c))) {
		return false
	}
	plain[0].Body = own
	is, edited, ok := machineGets(&preview, at, plain)
	if !ok || slices.ContainsFunc(edited, func(k places.Key) bool { return !slices.Contains(stored, k) }) {
		return false
	}
	before, after := cardReads(was.config, c.Name), cardReads(is.config, c.Name)
	return sameSet(after.addresses, c.Addresses) && sameSet(after.gateways, c.Gateways) && after.dhcp4 == c.DHCP &&
		after.dhcp6 == before.dhcp6 && is.config.RunDefaultDHCPOperators() == was.config.RunDefaultDHCPOperators() &&
		reflect.DeepEqual(besideCard(is.text, c), besideCard(was.text, c))
}

// composedMachine is what a machine gets, as text and as Talos loads it.
type composedMachine struct {
	text   []byte
	config talos.Provider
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
	out.text = composed.Text.Documents()
	out.config, err = configloader.NewFromBytes(out.text)
	return out, err == nil
}

// cardParts is what states network cards in the documents of besideCard: the old list and every document
// beside the configuration.
func cardParts(docs []any) (out []any) {
	for _, d := range docs {
		doc, _ := d.(map[string]any)
		if doc["kind"] != nil {
			out = append(out, doc)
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
	addresses    []netip.Prefix
	gateways     []netip.Addr
	dhcp4, dhcp6 bool
}

// cardReads reads the card name in whatever form states it. An address or a gateway that does not read
// stands as the zero value, which no row states.
func cardReads(cfg talos.Provider, name string) (out cardState) {
	address := func(s string) {
		p, _ := netip.ParsePrefix(s)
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
				if n := r.Network(); n == "" || strings.HasSuffix(n, "/0") {
					g, _ := netip.ParseAddr(r.Gateway())
					out.gateways = append(out.gateways, g)
				}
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
			if d, ok := r.Destination().Get(); !ok || d.Bits() == 0 {
				g, _ := r.Gateway().Get()
				out.gateways = append(out.gateways, g)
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
			if len(doc) == 3 { // apiVersion, kind and name: the write makes such a document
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
