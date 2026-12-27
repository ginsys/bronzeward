package compile

import (
	"strconv"

	"github.com/siderolabs/talos/pkg/machinery/nethelpers"
	"go.yaml.in/yaml/v3"
)

// interfacePairs are the settings of the old network interfaces that a link or DHCP document of the same
// name gives too. Talos joins the two forms setting by setting: addresses and routes are kept from both.
// Both are matched by the name as written, never by a device selector or a link alias.
func interfacePairs() []pair {
	const old = "machine.network.interfaces"
	// The documents that say what a link is. A LinkConfig configures a link that is there.
	kinds := []string{"BondConfig", "BridgeConfig", "DummyLinkConfig", "MacVLANConfig", "VLANConfig", "VRFConfig",
		"VXLANConfig", "VethConfig", "WireguardConfig"}
	links := append([]string{"LinkConfig"}, kinds...)
	var out []pair
	add := func(docs []string, under, advice string, inOld func(*yaml.Node, bool) bool, inDoc func(*yaml.Node) bool) {
		for _, doc := range docs {
			out = append(out, pair{old: old, under: under, doc: doc, inOld: oldLinks(inOld), inDoc: documentLinks(inDoc), advice: advice})
		}
	}
	always := func(*yaml.Node) bool { return true }
	add(links, "mtu", "",
		func(link *yaml.Node, _ bool) bool { return packetSize(link) },
		packetSize)
	add(kinds, "", "both say what kind of link it is: take one of the two off",
		func(link *yaml.Node, vlan bool) bool {
			return vlan || there(link, "bond") || there(link, "bridge") || there(link, "wireguard") || isTrue(link, "dummy")
		}, always)
	// Talos replaces the old DHCP client of a family with the document's.
	add([]string{"DHCPv4Config"}, "dhcp", "",
		func(link *yaml.Node, _ bool) bool { return dhcpOn(link, "ipv4", true) }, always)
	add([]string{"DHCPv6Config"}, "dhcp", "",
		func(link *yaml.Node, _ bool) bool { return dhcpOn(link, "ipv6", false) }, always)
	for _, doc := range append(links, "DHCPv4Config", "DHCPv6Config") {
		out = append(out, pair{old: old, under: "ignore", doc: doc, inOld: ignoredLinks, inDoc: documentLinks(always),
			advice: "the document configures the link although the old list ignores it: take one of the two off"})
	}
	return out
}

// oldLinks is the interfaces and VLANs of the old list that give accepts, by link name. Talos skips an
// ignored interface with its VLANs, so it gives none. A VLAN is matched by the link name a document gives
// it, and placed under its interface, so that each part of its path is one a refusal can redact.
func oldLinks(give func(link *yaml.Node, vlan bool) bool) func(*yaml.Node) map[string]string {
	return func(list *yaml.Node) map[string]string {
		out := map[string]string{}
		for _, item := range unalias(list).Content {
			name := scalarMember(item, "interface")
			if !gives(item) || name == "" || isTrue(item, "ignore") {
				continue
			}
			if give(item, false) {
				out[name] = name
			}
			vlans := members(item)["vlans"]
			if vlans == nil || unalias(vlans).Kind != yaml.SequenceNode {
				continue
			}
			for _, v := range unalias(vlans).Content {
				// Talos makes a link for an empty entry too.
				if unalias(v).Kind != yaml.MappingNode || scalarMember(v, "$patch") == "delete" {
					continue
				}
				// Decoded as Talos decodes it: 0x0a is VLAN 10.
				var id uint16 // an entry without one is VLAN 0
				if n := memberOf(v, "vlanId"); n != nil && n.Decode(&id) != nil {
					continue
				}
				if give(v, true) {
					out[nethelpers.VLANLinkName(name, id)] = name + tokens + "vlans" + tokens + strconv.Itoa(int(id))
				}
			}
		}
		return out
	}
}

func ignoredLinks(list *yaml.Node) map[string]string {
	out := map[string]string{}
	for _, item := range unalias(list).Content {
		if name := scalarMember(item, "interface"); gives(item) && name != "" && isTrue(item, "ignore") {
			out[name] = name
		}
	}
	return out
}

// documentLinks is the links a document configures that give accepts: its own, and a VethConfig's peer.
func documentLinks(give func(*yaml.Node) bool) func(*yaml.Node) map[string]string {
	return func(n *yaml.Node) map[string]string {
		out := map[string]string{}
		for _, link := range []*yaml.Node{n, memberOf(n, "peer")} {
			if link == nil {
				continue
			}
			if name := scalarMember(link, "name"); name != "" && give(link) {
				out[name] = name
			}
		}
		return out
	}
}

// packetSize is whether link says a packet size: zero is none, in either form.
func packetSize(link *yaml.Node) bool {
	var mtu int
	n := memberOf(link, "mtu")
	return n != nil && n.Decode(&mtu) == nil && uint32(mtu) != 0 //nolint:gosec // cut as Talos cuts it
}

// there is whether n has the block at key, an empty one too: Talos makes the link for `bridge: {}`.
func there(n *yaml.Node, key string) bool {
	v := members(n)[key]
	if v == nil {
		return false
	}
	v = unalias(v)
	return v.ShortTag() != "!!null" && scalarMember(v, "$patch") != "delete"
}

// boolMember is n's boolean at key, and whether n says it.
func boolMember(n *yaml.Node, key string) (value, said bool) {
	if v := memberOf(n, key); v != nil && v.Decode(&value) == nil {
		return value, true
	}
	return false, false
}

func isTrue(n *yaml.Node, key string) bool {
	v, _ := boolMember(n, key)
	return v
}

// dhcpOn is whether an old interface or VLAN runs the DHCP client of family.
func dhcpOn(link *yaml.Node, family string, byDefault bool) bool {
	if !isTrue(link, "dhcp") {
		return false
	}
	if options := memberOf(link, "dhcpOptions"); options != nil {
		if v, said := boolMember(options, family); said {
			return v
		}
	}
	return byDefault
}
