package places

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"github.com/siderolabs/talos/pkg/machinery/nethelpers"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/ingest"
)

// talosReads is what Talos' own loader takes from a text for each card: its addresses, routes and DHCP,
// whatever form states them, and whether Talos still runs DHCP on cards that no text names.
func talosReads(t *testing.T, text ingest.Sanitized) string {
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

func card(name string, dhcp bool, addressesAndGateways ...string) *Card {
	c := &Card{Name: name, DHCP: dhcp, Documents: true}
	for _, s := range addressesAndGateways {
		if strings.Contains(s, "/") {
			c.Addresses = append(c.Addresses, netip.MustParsePrefix(s))
		} else {
			c.Gateways = append(c.Gateways, netip.MustParseAddr(s))
		}
	}
	return c
}

func setCard(c *Card) Change { return Change{Act: ActSet, Key: CardList, Card: c} }

const (
	worker = "version: v1alpha1\nmachine:\n  type: worker\n"
	listed = worker + "  network:\n    interfaces:\n" +
		"      - interface: eth0\n        mtu: 9000\n        dhcp: true\n        routes:\n" +
		"          - network: 10.0.0.0/8\n            gateway: 192.0.2.254\n" +
		"      - interface: eth1\n        dhcp: true\n"
	cut       = "---\napiVersion: v1alpha1\nkind: "
	documents = worker +
		cut + "LinkConfig\nname: eth0\nmtu: 9000\naddresses:\n  - address: 192.0.2.10/24\n    routePriority: 5\n" +
		"routes:\n  - gateway: 192.0.2.1\n    metric: 100\n  - destination: 10.0.0.0/8\n    gateway: 192.0.2.254\n" +
		cut + "LinkConfig\nname: eth1\naddresses:\n  - address: 198.51.100.10/24\n" +
		cut + "DHCPv4Config\nname: eth0\n"
)

// §3.7 "A card address is one row": the form that the text has, the card stated whole, and every other
// card and setting as it was.
func TestEditCard(t *testing.T) {
	const eth1 = "eth1 dhcp4\n"
	for name, c := range map[string]struct {
		own    string
		around []string
		card   *Card
		want   string
	}{
		"old list, static": {listed, nil, card("eth0", false, "192.0.2.10/24", "192.0.2.1"),
			"eth0 address 192.0.2.10/24\neth0 route 10.0.0.0/8 via 192.0.2.254\neth0 route default via 192.0.2.1\n" + eth1 + "default DHCP true"},
		"old list, a default route that goes": {worker + "  network:\n    interfaces:\n      - interface: eth0\n        cidr: 192.0.2.5/24\n" +
			"        routes:\n          - network: 0.0.0.0/0\n            gateway: 192.0.2.1\n", nil,
			card("eth0", false, "2001:db8::10/64", "2001:db8::1"),
			"eth0 address 2001:db8::10/64\neth0 route default via 2001:db8::1\ndefault DHCP true"},
		"old list, DHCP comes": {listed, nil, card("eth1", true),
			"eth0 dhcp4\neth0 route 10.0.0.0/8 via 192.0.2.254\n" + eth1 + "default DHCP true"},
		"old list, DHCPv4 goes and DHCPv6 stays": {worker + "  network:\n    interfaces:\n      - interface: eth0\n        dhcp: true\n" +
			"        dhcpOptions:\n          ipv6: true\n", nil, card("eth0", false, "192.0.2.10/32"),
			"eth0 address 192.0.2.10/32\neth0 dhcp6\ndefault DHCP true"},
		"old list, DHCPv4 comes where it was off": {worker + "  network:\n    interfaces:\n      - interface: eth0\n" +
			"        dhcpOptions:\n          ipv4: false\n", nil, card("eth0", true), "eth0 dhcp4\ndefault DHCP true"},
		"old list, DHCPv4 comes and DHCPv6 stays off": {worker + "  network:\n    interfaces:\n      - interface: eth0\n" +
			"        dhcp: false\n        dhcpOptions:\n          ipv6: true\n", nil, card("eth0", true), "eth0 dhcp4\ndefault DHCP true"},
		"nowhere and no document: the old list, so that other cards keep their DHCP": {worker, nil, card("eth1", false, "192.0.2.10/31"),
			"eth1 address 192.0.2.10/31\ndefault DHCP true"},
		"nowhere, no address and no DHCP": {worker, nil, card("eth1", false), "default DHCP true"},
		"nowhere on a cluster with no newer documents": {worker + cut + "LinkConfig\nname: eth0\n", nil,
			&Card{Name: "eth1", DHCP: true}, "eth1 dhcp4\ndefault DHCP false"},
		"documents, static": {documents, nil, card("eth0", false, "192.0.2.10/24", "192.0.2.2", "2001:db8::10/127"),
			"eth0 address 192.0.2.10/24\neth0 address 2001:db8::10/127\neth0 route 10.0.0.0/8 via 192.0.2.254\n" +
				"eth0 route default via 192.0.2.2\neth1 address 198.51.100.10/24\ndefault DHCP false"},
		"documents, DHCP alone": {documents, nil, card("eth1", true),
			"eth0 address 192.0.2.10/24\neth0 dhcp4\neth0 route 10.0.0.0/8 via 192.0.2.254\neth0 route default via 192.0.2.1\n" +
				"eth1 dhcp4\ndefault DHCP false"},
		"documents, a card with nothing": {documents, nil, card("eth0", false),
			"eth0 route 10.0.0.0/8 via 192.0.2.254\neth1 address 198.51.100.10/24\ndefault DHCP false"},
		"nowhere beside a document": {documents, nil, card("eth2", false, "203.0.113.10/24"),
			"eth0 address 192.0.2.10/24\neth0 dhcp4\neth0 route 10.0.0.0/8 via 192.0.2.254\neth0 route default via 192.0.2.1\n" +
				"eth1 address 198.51.100.10/24\neth2 address 203.0.113.10/24\ndefault DHCP false"},
		"nowhere beside a library document": {worker, []string{"apiVersion: v1alpha1\nkind: LinkConfig\nname: eth0\nmtu: 1500\n"},
			card("eth1", false, "192.0.2.10/24"), "eth1 address 192.0.2.10/24\ndefault DHCP false"},
		"a bond": {worker + cut + "BondConfig\nname: bond0\nlinks: [eth0, eth1]\nbondMode: active-backup\n", nil,
			card("bond0", false, "192.0.2.10/24"), "bond0 address 192.0.2.10/24\ndefault DHCP false"},
		"a bond that the library states": {worker, []string{"apiVersion: v1alpha1\nkind: BondConfig\nname: bond0\nlinks: [eth0]\nbondMode: active-backup\n"},
			card("bond0", true), "bond0 dhcp4\ndefault DHCP false"},
		"booleans and a table spelled another way": {worker + "  network:\n    interfaces:\n      - interface: eth0\n        dhcp: TRUE\n" +
			"        dhcpOptions:\n          ipv6: TRUE\n        routes:\n          - network: 0.0.0.0/0\n            gateway: 192.0.2.1\n" +
			"            table: MAIN\n", nil, card("eth0", false), "eth0 dhcp6\ndefault DHCP true"},
		"a default route written with nulls": {worker + cut + "LinkConfig\nname: eth0\nroutes:\n  - destination: null\n    gateway: 192.0.2.1\n    table: ~\n", nil,
			card("eth0", false), "default DHCP false"},
		"a name with a tilde": {documents, nil, card("lan~1", false, "192.0.2.10/24"),
			"eth0 address 192.0.2.10/24\neth0 dhcp4\neth0 route 10.0.0.0/8 via 192.0.2.254\neth0 route default via 192.0.2.1\n" +
				"eth1 address 198.51.100.10/24\nlan~1 address 192.0.2.10/24\ndefault DHCP false"},
		"no own text": {"", nil, card("eth0", true), "eth0 dhcp4\ndefault DHCP true"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, a := range c.around {
				c.card.Around = append(c.card.Around, storedOwn(t, a))
			}
			own := storedOwn(t, c.own)
			out, unfit, err := Edit(own, []Change{setCard(c.card)})
			if err != nil || len(unfit) > 0 {
				t.Fatalf("Edit: %v, %v", unfit, err)
			}
			if got := talosReads(t, out); got != c.want {
				t.Errorf("Talos reads\n%s\nwant\n%s\ntext:\n%s", got, c.want, out.Documents())
			}
		})
	}
}

// What a change does not name stays in its place: other members of the card, of the kept address and of
// the routes that stay.
func TestEditCardKeeps(t *testing.T) {
	text := func(own string, c *Card) string {
		t.Helper()
		out, unfit, err := Edit(storedOwn(t, own), []Change{setCard(c)})
		if err != nil || len(unfit) > 0 {
			t.Fatalf("Edit: %v, %v", unfit, err)
		}
		return string(out.Documents())
	}
	got := text(documents, card("eth0", false, "192.0.2.10/24", "192.0.2.2"))
	for _, keep := range []string{"mtu: 9000", "routePriority: 5", "metric: 100", "destination: 10.0.0.0/8"} {
		if !strings.Contains(got, keep) {
			t.Errorf("%q went:\n%s", keep, got)
		}
	}
	const sourced = worker + "  network:\n    interfaces:\n      - interface: eth0\n        addresses: [192.0.2.5/24]\n" +
		"        routes:\n          - network: 0.0.0.0/0\n            gateway: 192.0.2.1\n            source: 192.0.2.5\n            metric: 7\n"
	if got := text(sourced, card("eth0", false, "192.0.2.10/24", "192.0.2.1")); strings.Contains(got, "source") || !strings.Contains(got, "metric: 7") {
		t.Errorf("a source that the card no longer has stays, or the metric went:\n%s", got)
	}
	if got := text(sourced, card("eth0", false, "192.0.2.5/24", "192.0.2.9")); !strings.Contains(got, "source: 192.0.2.5") {
		t.Errorf("a source that the card keeps went:\n%s", got)
	}
}

// A wider text that switches DHCPv4 on is answered by a delete in the own text.
func TestEditCardOverLibraryDHCP(t *testing.T) {
	c := card("eth0", false, "192.0.2.10/24")
	c.Around = []ingest.Sanitized{storedOwn(t, "apiVersion: v1alpha1\nkind: DHCPv4Config\nname: eth0\n")}
	out, unfit, err := Edit(storedOwn(t, worker), []Change{setCard(c)})
	if err != nil || len(unfit) > 0 {
		t.Fatalf("Edit: %v, %v", unfit, err)
	}
	const want = "kind: DHCPv4Config\nname: eth0\n$patch: delete\n"
	if !strings.Contains(string(out.Documents()), want) {
		t.Errorf("no delete of DHCPv4Config:\n%s", out.Documents())
	}
}

func TestEditCardOverLibraryLists(t *testing.T) {
	const (
		head      = "apiVersion: v1alpha1\nkind: LinkConfig\nname: eth0\n"
		byDefault = "routes:\n  - gateway: 192.0.2.1\n"
		addressed = head + "addresses:\n  - address: 192.0.2.5/24\n"
		at, via   = "LinkConfig/eth0|/addresses", "LinkConfig/eth0|/routes"
	)
	edit := func(own, library string, c *Card) ingest.Sanitized {
		t.Helper()
		c.Around = []ingest.Sanitized{storedOwn(t, library)}
		out, unfit, err := Edit(storedOwn(t, own), []Change{setCard(c)})
		if err != nil || len(unfit) > 0 {
			t.Fatalf("Edit: %v, %v", unfit, err)
		}
		return out
	}
	// What the machine gets, the library item at a wider place under its own text.
	decided := func(library string, out ingest.Sanitized) map[string]string {
		t.Helper()
		return gets(t, Text{At: Place{Kind: All}, Body: storedOwn(t, library)},
			Text{At: Place{Kind: One, Name: "walnut"}, Own: true, Body: out})
	}
	for name, c := range map[string]struct {
		library           string
		card              *Card
		addresses, routes bool // whether the machine is left without the library's list
	}{
		"nothing typed":           {addressed + byDefault, card("eth0", false), true, true},
		"DHCP on with no address": {addressed + byDefault, card("eth0", true), true, true},
		"a gateway goes":          {head + byDefault, card("eth0", false, "192.0.2.10/24"), false, true},
	} {
		got := decided(c.library, edit(worker, c.library, c.card))
		if (got[at] == "left out") != c.addresses || (got[via] == "left out") != c.routes {
			t.Errorf("%s: %v", name, got)
		}
	}
	// A stored text that leaves the lists out: a typed address and gateway give the two lists, and none
	// typed leaves both out as before.
	const out = worker + cut + "LinkConfig\nname: eth0\naddresses:\n  $patch: delete\nroutes:\n  $patch: delete\n"
	typed := edit(out, addressed+byDefault, card("eth0", false, "192.0.2.10/24", "192.0.2.9"))
	const want = "eth0 address 192.0.2.10/24\neth0 route default via 192.0.2.9\ndefault DHCP false"
	if got := talosReads(t, typed); got != want {
		t.Errorf("Talos reads\n%s\nwant\n%s\ntext:\n%s", got, want, typed.Documents())
	}
	none := edit(out, addressed+byDefault, card("eth0", false))
	if got := decided(addressed+byDefault, none); got[at] != "left out" || got[via] != "left out" {
		t.Errorf("none typed again: %v\n%s", got, none.Documents())
	}
}

func TestEditCardOrder(t *testing.T) {
	for _, own := range []string{worker, listed, documents} {
		a, b := card("eth0", false, "192.0.2.20/24"), card("eth5", true)
		one, _ := edited(t, own, setCard(a), setCard(b))
		two, _ := edited(t, own, setCard(b), setCard(a))
		if one != two {
			t.Errorf("the order of two cards changes the text:\n%s\n%s", one, two)
		}
	}
}

// Whatever form states the card and whatever a library item gives, a write that is taken leaves every
// other card as the machine had it, and Talos's default DHCP on or off as it was. Both are read from the
// composed text.
func TestEditCardLeavesOthers(t *testing.T) {
	const link = "apiVersion: v1alpha1\nkind: LinkConfig\nname: "
	list := func(entry string) string { return worker + "  network:\n    interfaces:\n      - " + entry + "\n" }
	owns := map[string]string{
		"list": listed, "documents": documents, "neither": worker,
		"both":            listed + cut + "DHCPv4Config\nname: eth0\n",
		"a removed one":   worker + cut + "LinkConfig\nname: eth5\n$patch: delete\n",
		"a list of other": list("interface: eth7\n        dhcp: true"),
	}
	libraries := []string{"", list("interface: eth1\n        addresses: [198.51.100.9/24]"), list("interface: eth0\n        dhcp: true"),
		link + "eth1\naddresses:\n  - address: 198.51.100.9/24\n", link + "eth0\naddresses:\n  - address: 192.0.2.5/24\nroutes:\n  - gateway: 192.0.2.9\n",
		link + "eth0\nroutes:\n  - destination: 10.0.0.0/8\n    gateway: 192.0.2.254\n", link + "eth0\nmtu: 9000\n", link + "eth5\nmtu: 9000\n",
		"apiVersion: v1alpha1\nkind: DHCPv4Config\nname: eth0\n", "apiVersion: v1alpha1\nkind: DHCPv4Config\nname: eth1\n",
		link + "eth5\n$patch: delete\n", list("deviceSelector:\n          driver: virtio\n        dhcp: true"),
		"apiVersion: v1alpha1\nkind: LinkAliasConfig\nname: uplink\nselector:\n  match: link.driver == \"virtio\"\n"}
	// others is what Talos reads of every card but name, under the places' rules. Where the rules refuse,
	// nothing is composed, and refused are the documents that they name.
	others := func(own, library ingest.Sanitized, name string, at Place) (read string, refused []string) {
		t.Helper()
		texts := []Text{{At: Place{Kind: One, Name: "walnut"}, Own: true, Body: own}}
		if len(library.Documents()) > 0 {
			texts = append(texts, Text{At: at, Body: library})
		}
		res, err := Decide(Machine{Name: "walnut", Role: "worker"}, nil, texts)
		if err != nil {
			return "", []string{err.Error()}
		}
		for _, r := range res.Refusals {
			refused = append(refused, r.Key.Document)
		}
		if len(refused) > 0 {
			return "", refused
		}
		text, keys, err := res.WriteOut()
		if err != nil {
			return "", []string{err.Error()}
		}
		var preview compile.Preview
		composed, err := preview.Compose([]compile.Part{{Text: text, Keys: keys}})
		if err != nil {
			return "", []string{err.Error()}
		}
		return strings.Join(slices.DeleteFunc(strings.Split(talosReads(t, composed.Text), "\n"),
			func(line string) bool { return strings.HasPrefix(line, name+" ") }), "\n"), nil
	}
	compared := 0
	for form, own := range owns {
		for _, library := range libraries {
			for _, at := range []Place{{Kind: All}, {Kind: One, Name: "walnut"}} {
				for _, c := range []*Card{card("eth0", false, "203.0.113.10/24", "203.0.113.1"), card("eth0", false), card("eth0", true), card("eth2", true)} {
					c.Around = []ingest.Sanitized{storedOwn(t, library)}
					out, unfit, err := Edit(storedOwn(t, own), []Change{setCard(c)})
					if err != nil {
						t.Fatal(err)
					}
					before, refused := others(storedOwn(t, own), c.Around[0], c.Name, at)
					if len(refused) > 0 || len(unfit) > 0 {
						continue
					}
					compared++
					after, refused := others(out, c.Around[0], c.Name, at)
					// A wider item that gives the written card another address is for the rules to refuse.
					ofCard := func(document string) bool { return strings.HasSuffix(document, "Config/"+c.Name) }
					if len(refused) > 0 && !slices.ContainsFunc(refused, func(d string) bool { return !ofCard(d) }) {
						continue
					}
					if after != before || len(refused) > 0 {
						t.Errorf("%s, card %s dhcp %v at %v over\n%s\nothers were\n%s\nand are\n%s %v\ntext:\n%s",
							form, c.Name, c.DHCP, at, library, before, after, refused, out.Documents())
					}
				}
			}
		}
	}
	if compared < 100 {
		t.Errorf("only %d writes were taken and compared", compared)
	}
	t.Logf("compared %d writes", compared)
}

// A DHCP choice can be changed back: the delete that switching it off wrote is the own text's.
func TestEditCardDHCPAgain(t *testing.T) {
	library := storedOwn(t, "apiVersion: v1alpha1\nkind: DHCPv4Config\nname: eth0\n")
	own := storedOwn(t, worker)
	for _, dhcp := range []bool{false, true} {
		c := card("eth0", dhcp, "192.0.2.10/24")
		c.Around = []ingest.Sanitized{library}
		out, unfit, err := Edit(own, []Change{setCard(c)})
		if err != nil || len(unfit) > 0 {
			t.Fatalf("Edit: %v, %v", unfit, err)
		}
		if got := strings.Contains(string(out.Documents()), "$patch: delete"); got == dhcp {
			t.Errorf("DHCP %v: a delete stands: %v\n%s", dhcp, got, out.Documents())
		}
		own = out
	}
}

func TestCardUnsupported(t *testing.T) {
	list := func(entries string) string { return worker + "  network:\n    interfaces:\n" + entries }
	lib := func(body string) []string { return []string{body} }
	const (
		link  = "apiVersion: v1alpha1\nkind: LinkConfig\nname: eth0\n"
		alias = "LinkAliasConfig\nname: uplink\nselector:\n  match: link.driver == \"virtio\"\n"
	)
	for name, c := range map[string]struct {
		own    string
		around []string
		card   string
		why    string // part of the reason, "" where the card can be changed
	}{
		"listed":                             {listed, nil, "eth0", ""},
		"another is left":                    {list("      - interface: eth9\n        ignore: true\n"), nil, "eth0", ""},
		"ignored":                            {list("      - interface: eth0\n        ignore: true\n"), nil, "eth0", "leave this card alone"},
		"selector":                           {list("      - deviceSelector:\n          hardwareAddr: \"aa:*\"\n        dhcp: true\n"), nil, "eth0", "by its hardware"},
		"selector, named":                    {list("      - deviceSelector:\n          hardwareAddr: \"aa:*\"\n      - interface: eth0\n"), nil, "eth0", "by its hardware"},
		"nested VLAN":                        {list("      - interface: eth0\n        vlans:\n          - vlanId: 10\n"), nil, "eth0.10", "VLAN"},
		"VLAN's parent":                      {list("      - interface: eth0\n        vlans:\n          - vlanId: 10\n"), nil, "eth0", ""},
		"VLAN document":                      {worker + cut + "VLANConfig\nname: eth0.10\nvlanID: 10\nparent: eth0\n", nil, "eth0.10", ""},
		"veth peer":                          {worker + cut + "VethConfig\nname: veth0\npeer:\n  name: veth1\n", nil, "veth1", "virtual pair"},
		"veth":                               {worker + cut + "VethConfig\nname: veth0\npeer:\n  name: veth1\n", nil, "veth0", ""},
		"listed twice":                       {list("      - interface: eth0\n      - interface: eth0\n"), nil, "eth0", "twice"},
		"library lists it":                   {listed, lib(list("      - interface: eth0\n        dhcp: true\n")), "eth0", "also sets up"},
		"library lists, own does not":        {worker, lib(list("      - interface: eth1\n        dhcp: true\n")), "eth0", "lists this machine's"},
		"library and own list":               {listed, lib(list("      - interface: eth5\n        dhcp: true\n")), "eth0", ""},
		"library document beside the list":   {listed, lib("apiVersion: v1alpha1\nkind: LinkConfig\nname: eth0\nmtu: 9000\n"), "eth0", "library"},
		"library document beside a document": {documents, lib("apiVersion: v1alpha1\nkind: LinkConfig\nname: eth0\nmtu: 9000\n"), "eth0", ""},
		"no own text":                        {"", nil, "eth0", ""},
		"library's default route":            {worker, lib("apiVersion: v1alpha1\nkind: LinkConfig\nname: eth0\nroutes:\n  - gateway: 192.0.2.1\n"), "eth0", ""},
		"library's default route and another": {worker, lib("apiVersion: v1alpha1\nkind: LinkConfig\nname: eth0\nroutes:\n" +
			"  - gateway: 192.0.2.1\n  - destination: 10.0.0.0/8\n    gateway: 192.0.2.254\n"), "eth0", "more than plain"},
		"library's route with a metric":       {worker, lib(link + "routes:\n  - gateway: 192.0.2.1\n    metric: 9\n"), "eth0", "more than plain"},
		"library's address with more":         {worker, lib(link + "addresses:\n  - address: 192.0.2.5/24\n    routePriority: 9\n"), "eth0", "more than plain"},
		"library leaves a list out":           {worker, lib(link + "addresses:\n  $patch: delete\n"), "eth0", "more than plain"},
		"library's plain lists and more":      {worker, lib(link + "mtu: 9000\naddresses:\n  - address: 192.0.2.5/24\nroutes:\n  - destination: 0.0.0.0/0\n    gateway: 192.0.2.1\n"), "eth0", ""},
		"library removes a document":          {worker, lib(link + "$patch: delete\n"), "eth1", "removes a network setting"},
		"own removes a document":              {worker + cut + "LinkConfig\nname: eth9\n$patch: delete\n", nil, "eth1", ""},
		"own alias":                           {worker + cut + alias, nil, "eth0", "second name"},
		"library's alias":                     {worker, lib("apiVersion: v1alpha1\nkind: " + alias), "eth0", "second name"},
		"list and addresses in documents":     {list("      - interface: eth0\n") + cut + "LinkConfig\nname: eth0\naddresses:\n  - address: 192.0.2.5/24\n", nil, "eth0", "both"},
		"list and a DHCP document":            {list("      - interface: eth0\n") + cut + "DHCPv4Config\nname: eth0\n", nil, "eth0", "both"},
		"list and a bare document":            {list("      - interface: eth0\n") + cut + "LinkConfig\nname: eth0\nmtu: 9000\n", nil, "eth0", ""},
		"a selector that is null":             {list("      - interface: eth0\n        deviceSelector: null\n"), nil, "eth0", ""},
		"library's lists that are null":       {worker, lib(link + "mtu: 9000\naddresses: null\nroutes: ~\n"), "eth0", ""},
		"an encoded name":                     {list("      - interface: !!binary ZXRoMA==\n"), nil, "ZXRoMA==", "cannot be read here"},
		"an encoded destination":              {worker + cut + "LinkConfig\nname: eth0\nroutes:\n  - destination: !!binary MC4wLjAuMC8w\n    gateway: 192.0.2.1\n", nil, "eth0", "cannot be read here"},
		"library's encoded name":              {worker, lib("apiVersion: v1alpha1\nkind: LinkConfig\nname: !!binary ZXRoMA==\n"), "eth0", "cannot be read here"},
		"a null tag on the list":              {worker + "  network:\n    interfaces: !!null [{interface: eth1}]\n", nil, "eth0", "cannot be read here"},
		"a text tag on the list":              {worker + "  network:\n    interfaces: !!str [{interface: eth1}]\n", nil, "eth0", "cannot be read here"},
		"a null tag on the network":           {worker + "  network: !!null {interfaces: [{interface: eth1}]}\n", nil, "eth0", "cannot be read here"},
		"a map tag on a list":                 {worker + cut + "LinkConfig\nname: eth0\naddresses: !!map [{address: 192.0.2.5/24}]\n", nil, "eth0", "cannot be read here"},
		"a card named like a date":            {list("      - interface: eth0\n      - interface: 2026-12-30\n"), nil, "eth0", ""},
		"the network as an alias":             {worker + "  env: &n {interfaces: [{interface: eth0}]}\n  network: *n\n", nil, "eth0", ""},
		"ignored, spelled another way":        {list("      - interface: eth0\n        ignore: TRUE\n"), nil, "eth0", "leave this card alone"},
		"library chooses by hardware":         {worker, lib(list("      - deviceSelector:\n          hardwareAddr: \"aa:*\"\n")), "eth0", "by its hardware"},
		"library chooses, own names the card": {listed, lib(list("      - deviceSelector:\n          hardwareAddr: \"aa:*\"\n")), "eth0", "by its hardware"},
		"library's nested VLAN":               {worker, lib(list("      - interface: eth0\n        vlans:\n          - vlanId: 10\n")), "eth0.10", "VLAN"},
		"VLAN ID spelled another way":         {list("      - interface: eth0\n        vlans:\n          - vlanId: 0x0a\n"), nil, "eth0.10", "VLAN"},
		"VLAN of a long parent": {list("      - interface: enx001122334455\n        vlans:\n          - vlanId: 100\n"), nil,
			nethelpers.VLANLinkName("enx001122334455", 100), "VLAN"},
	} {
		t.Run(name, func(t *testing.T) {
			var around []ingest.Sanitized
			for _, a := range c.around {
				around = append(around, storedOwn(t, a))
			}
			why := CardUnsupported(storedOwn(t, c.own), around, c.card)
			if c.why == "" && why != "" || c.why != "" && !strings.Contains(why, c.why) {
				t.Errorf("why = %q, want %q", why, c.why)
			}
			ch := card(c.card, true)
			ch.Around = around
			_, unfit, err := Edit(storedOwn(t, c.own), []Change{setCard(ch)})
			if err != nil || (len(unfit) > 0) != (c.why != "") {
				t.Errorf("Edit: unfit %v, %v", unfit, err)
			}
		})
	}
}

// §3.7 "Secrets": a key elsewhere in the list stays the same reference and stops nothing; one in what the
// change writes does.
func TestCardReference(t *testing.T) {
	const own = worker + "  network:\n    interfaces:\n      - interface: eth0\n        addresses: [192.0.2.5/24]\n" +
		"      - interface: wg0\n        wireguard:\n          privateKey: !bwref wgkey\n"
	stored := storedOwn(t, own)
	out, unfit, err := Edit(stored, []Change{setCard(card("eth0", false, "192.0.2.10/24"))})
	if err != nil || len(unfit) > 0 {
		t.Fatalf("Edit: %v, %v", unfit, err)
	}
	if !strings.Contains(string(out.Documents()), "privateKey: !bwref wgkey") || out.Declarations().References["wgkey"].Version != 1 {
		t.Errorf("the reference elsewhere in the list changed:\n%s", out.Documents())
	}
	for name, want := range map[string]bool{"eth0": false, "wg0": false} {
		if got := CardReference([]ingest.Sanitized{stored}, name); got != want {
			t.Errorf("CardReference(%s) = %v", name, got)
		}
	}
	for name, text := range map[string]string{
		"in the list":       worker + "  network:\n    interfaces:\n      - interface: eth0\n        addresses: [!bwref a]\n",
		"in a route":        worker + "  network:\n    interfaces:\n      - interface: eth0\n        routes:\n          - gateway: !bwref a\n",
		"in a document":     worker + cut + "LinkConfig\nname: eth0\naddresses:\n  - address: !bwref a\n",
		"for the list":      worker + "  network:\n    interfaces: !bwref a\n",
		"for a card's name": worker + "  network:\n    interfaces:\n      - interface: !bwref a\n",
		"for the network":   worker + "  network: !bwref a\n",
		"for an entry":      worker + "  network:\n    interfaces:\n      - !bwref a\n",
	} {
		if !CardReference([]ingest.Sanitized{storedOwn(t, text)}, "eth0") {
			t.Errorf("%s: no reference found", name)
		}
	}
}

func TestCardKeys(t *testing.T) {
	got := CardKeys("eth0", storedOwn(t, documents), storedOwn(t, listed))
	want := []Key{CardList, {Document: "DHCPv4Config/eth0"}, {Document: "LinkConfig/eth0", Pointer: "/addresses"},
		{Document: "LinkConfig/eth0", Pointer: "/routes"}}
	slices.SortFunc(want, Key.compare)
	if !slices.Equal(got, want) {
		t.Errorf("CardKeys = %v, want %v", got, want)
	}
}
