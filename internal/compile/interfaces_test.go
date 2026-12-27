package compile

import (
	"slices"
	"strings"
	"testing"
)

func oldInterface(item string) string {
	return "machine:\n  network: {interfaces: [" + item + "]}\n"
}

func linkDocument(kind, name, rest string) string {
	return "apiVersion: v1alpha1\nkind: " + kind + "\nname: " + name + "\n" + rest
}

// Talos joins the old network interfaces and the link and DHCP documents setting by setting, so one
// setting of one interface given both ways is refused (ginsys/bronzeward#1705 point 3).
func TestCompileRefusesTwoFormsOfAnInterface(t *testing.T) {
	generated := generatedBase(t)
	const eth0 = "/machine/network/interfaces/eth0"
	const vlan = "{interface: eth0, vlans: [{vlanId: 10, mtu: 1400, dhcp: true}]}"
	const bond = "{interface: bond0, bond: {mode: active-backup, interfaces: [eth1]}}"
	const bondRest = "links: [eth2]\nbondMode: active-backup\n"
	for _, x := range []struct {
		name, old, doc string
		path           string // the place refused, "" where it composes
	}{
		{"packet size", "{interface: eth0, mtu: 1400}", linkDocument("LinkConfig", "eth0", "mtu: 1300\n"), eth0 + "/mtu"},
		{"DHCPv4", "{interface: eth0, dhcp: true}", linkDocument("DHCPv4Config", "eth0", ""), eth0 + "/dhcp"},
		{"DHCPv6", "{interface: eth0, dhcp: true, dhcpOptions: {ipv6: true}}", linkDocument("DHCPv6Config", "eth0", ""), eth0 + "/dhcp"},
		{"a bond", bond, linkDocument("BondConfig", "bond0", bondRest), "/machine/network/interfaces/bond0"},
		{"a bridge", "{interface: br0, bridge: {interfaces: [eth1]}}", linkDocument("BridgeConfig", "br0", "links: [eth2]\n"), "/machine/network/interfaces/br0"},
		{"a bond made a bridge", bond, linkDocument("BridgeConfig", "bond0", "links: [eth2]\n"), "/machine/network/interfaces/bond0"},
		{"a dummy link", "{interface: dummy0, dummy: true}", linkDocument("DummyLinkConfig", "dummy0", ""), "/machine/network/interfaces/dummy0"},
		{"a VLAN", vlan, linkDocument("VLANConfig", "eth0.10", "vlanID: 10\nparent: eth0\n"), eth0 + "/vlans/10"},
		{"a VLAN's packet size", vlan, linkDocument("LinkConfig", "eth0.10", "mtu: 1300\n"), eth0 + "/vlans/10/mtu"},
		{"a VLAN's DHCPv4", vlan, linkDocument("DHCPv4Config", "eth0.10", ""), eth0 + "/vlans/10/dhcp"},
		{"an ignored interface with a link document", "{interface: eth0, ignore: true}", linkDocument("LinkConfig", "eth0", ""), eth0 + "/ignore"},
		{"an ignored interface with a DHCP document", "{interface: eth0, ignore: true, mtu: 1400}", linkDocument("DHCPv4Config", "eth0", ""), eth0 + "/ignore"},

		{"an empty bridge", "{interface: br0, bridge: {}}", linkDocument("DummyLinkConfig", "br0", ""), "/machine/network/interfaces/br0"},
		{"a VLAN ID written in hexadecimal", "{interface: eth0, vlans: [{vlanId: 0x0a, dhcp: true}]}", linkDocument("DHCPv4Config", "eth0.10", ""), eth0 + "/vlans/10/dhcp"},

		{"a VLAN without an ID, which is VLAN 0", "{interface: eth0, vlans: [{mtu: 1400}]}", linkDocument("LinkConfig", "eth0.0", "mtu: 1300\n"), eth0 + "/vlans/0/mtu"},
		{"an empty VLAN entry, which is VLAN 0 too", "{interface: eth0, vlans: [{}]}", linkDocument("DummyLinkConfig", "eth0.0", ""), eth0 + "/vlans/0"},
		{"a packet size that Talos cuts to 1400", "{interface: eth0, mtu: 4294968696}", linkDocument("LinkConfig", "eth0", "mtu: 1300\n"), eth0 + "/mtu"},
		{"a packet size of zero", "{interface: eth0, mtu: 0x0}", linkDocument("LinkConfig", "eth0", "mtu: 1300\n"), ""},
		{"DHCP beside a packet size", "{interface: eth0, dhcp: true}", linkDocument("LinkConfig", "eth0", "mtu: 1300\n"), ""},
		{"a packet size beside DHCP", "{interface: eth0, mtu: 1400}", linkDocument("DHCPv4Config", "eth0", ""), ""},
		{"the other address family", "{interface: eth0, dhcp: true}", linkDocument("DHCPv6Config", "eth0", ""), ""},
		{"DHCPv4 switched off", "{interface: eth0, dhcp: true, dhcpOptions: {ipv4: false}}", linkDocument("DHCPv4Config", "eth0", ""), ""},
		{"DHCP switched off", "{interface: eth0, dhcp: false, dhcpOptions: {ipv4: true}}", linkDocument("DHCPv4Config", "eth0", ""), ""},
		{"addresses, kept from both", "{interface: eth0, addresses: [192.0.2.2/24]}", linkDocument("LinkConfig", "eth0", "addresses: [{address: 192.0.2.3/24}]\n"), ""},
		{"a bond's packet size", bond, linkDocument("LinkConfig", "bond0", "mtu: 1300\n"), ""},
		{"another interface", "{interface: eth0, mtu: 1400, dhcp: true}", linkDocument("LinkConfig", "eth1", "mtu: 1300\n"), ""},
		{"an interface chosen by a selector", "{deviceSelector: {busPath: 00:*}, mtu: 1400}", linkDocument("LinkConfig", "eth0", "mtu: 1300\n"), ""},
	} {
		t.Run(x.name, func(t *testing.T) {
			in := overImport(t, generated, "machine:\n  certSANs: [bwsynth.example]\n", oldInterface(x.old), x.doc)
			if x.path == "" {
				if _, err := Compile(in); err != nil {
					t.Fatal(err)
				}
				return
			}
			e := refusal(t, in, RuleTwoForms, "§")
			if want := []string{"doc[0]" + x.path}; !slices.Equal(e.Paths, want) {
				t.Fatalf("paths %q, want %q", e.Paths, want)
			}
			kind, _, _ := strings.Cut(strings.TrimPrefix(x.doc, "apiVersion: v1alpha1\nkind: "), "\n")
			for _, part := range []string{"in the old form by layer-a", "in the newer document by layer-b (" + kind + ")"} {
				if !strings.Contains(e.Message, part) {
					t.Fatalf("the refusal does not say %q: %s", part, e.Message)
				}
			}
		})
	}
}

// A zero packet size changes nothing when it is merged, so a text that gives one adds no old form.
func TestCompileIgnoresAZeroPacketSize(t *testing.T) {
	own := oldInterface("{interface: eth0, mtu: 1400}") + "---\n" + linkDocument("LinkConfig", "eth0", "mtu: 1300\n")
	if _, err := Compile(overImport(t, generatedBase(t), own, oldInterface("{interface: eth0, mtu: 0x0}"))); err != nil {
		t.Fatal(err)
	}
}
