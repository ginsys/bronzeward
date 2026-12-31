package places

import (
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/nethelpers"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places/placestest"
)

var talosReads = placestest.TalosReads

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
		"library's route with a metric":   {worker, lib(link + "routes:\n  - gateway: 192.0.2.1\n    metric: 9\n"), "eth0", "more than plain"},
		"library's address with more":     {worker, lib(link + "addresses:\n  - address: 192.0.2.5/24\n    routePriority: 9\n"), "eth0", "more than plain"},
		"library leaves a list out":       {worker, lib(link + "addresses:\n  $patch: delete\n"), "eth0", "more than plain"},
		"library's plain lists and more":  {worker, lib(link + "mtu: 9000\naddresses:\n  - address: 192.0.2.5/24\nroutes:\n  - destination: 0.0.0.0/0\n    gateway: 192.0.2.1\n"), "eth0", ""},
		"library removes a document":      {worker, lib(link + "$patch: delete\n"), "eth1", "removes a network setting"},
		"own removes a document":          {worker + cut + "LinkConfig\nname: eth9\n$patch: delete\n", nil, "eth1", ""},
		"own alias":                       {worker + cut + alias, nil, "eth0", "second name"},
		"library's alias":                 {worker, lib("apiVersion: v1alpha1\nkind: " + alias), "eth0", "second name"},
		"list and addresses in documents": {list("      - interface: eth0\n") + cut + "LinkConfig\nname: eth0\naddresses:\n  - address: 192.0.2.5/24\n", nil, "eth0", "both"},
		"list and a DHCP document":        {list("      - interface: eth0\n") + cut + "DHCPv4Config\nname: eth0\n", nil, "eth0", "both"},
		"list and a bare document":        {list("      - interface: eth0\n") + cut + "LinkConfig\nname: eth0\nmtu: 9000\n", nil, "eth0", ""},
		"a selector that is null":         {list("      - interface: eth0\n        deviceSelector: null\n"), nil, "eth0", ""},
		"library's lists that are null":   {worker, lib(link + "mtu: 9000\naddresses: null\nroutes: ~\n"), "eth0", ""},
		"a card named like a date":        {list("      - interface: eth0\n      - interface: 2026-12-30\n"), nil, "eth0", ""},
		"two default gateways of one kind": {worker + "  network:\n    interfaces:\n      - interface: eth0\n        routes:\n" +
			"          - gateway: 192.0.2.1\n          - gateway: 192.0.2.2\n", nil, "eth0", "two default gateways"},
		"two default gateways in a document": {worker + cut + "LinkConfig\nname: eth0\nroutes:\n  - gateway: 192.0.2.1\n" +
			"  - destination: 0.0.0.0/0\n    gateway: 192.0.2.2\n", nil, "eth0", "two default gateways"},
		"a default gateway of each kind": {worker + cut + "LinkConfig\nname: eth0\nroutes:\n  - gateway: 192.0.2.1\n" +
			"  - gateway: 2001:db8::1\n", nil, "eth0", ""},
		"an encoded name over a VLAN": {list("      - interface: !!binary ZXRoMA==\n        vlans:\n          - vlanId: 10\n" +
			"            dhcp: true\n"), nil, "eth0.10", "under a tag"},
		"an encoded route source": {list("      - interface: eth0\n        routes:\n          - network: 0.0.0.0/0\n" +
			"            gateway: 192.0.2.1\n            source: !!binary MTkyLjAuMi41\n"), nil, "eth0", "under a tag"},
		"an encoded address": {worker + cut + "LinkConfig\nname: eth0\naddresses:\n  - address: !!binary MTkyLjAuMi41LzI0\n" +
			"    scope: host\n", nil, "eth0", "under a tag"},
		"an encoded gateway": {worker + cut + "LinkConfig\nname: eth0\nroutes:\n  - gateway: !!binary MjAwMTpkYjg6OjE=\n" +
			"    metric: 50\n", nil, "eth0", "under a tag"},
		"an encoded file content": {worker + "  files:\n    - path: /var/hello\n      op: create\n" +
			"      content: !!binary aGVsbG8=\n", nil, "eth0", "This machine's configuration writes a setting under a tag"},
		"a library's encoded file content": {listed, lib(worker + "  files:\n    - path: /var/hello\n      op: create\n" +
			"      content: !!binary aGVsbG8=\n"), "eth0", "A library item writes a setting under a tag"},
		"a secret reference":                  {worker + "  env: {A: !bwref r}\n  network:\n    interfaces:\n      - interface: eth0\n", nil, "eth0", ""},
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
	// The other end of a virtual pair states its addresses in the pair's document.
	pair := storedOwn(t, "apiVersion: v1alpha1\nkind: VethConfig\nname: veth0\npeer:\n  name: veth1\n  addresses:\n    - address: !bwref a\n")
	if !CardReference([]ingest.Sanitized{pair}, "veth1") || CardReference([]ingest.Sanitized{pair}, "veth2") {
		t.Error("the reference of a virtual pair's other end")
	}
	// Which card an other end named by a reference is cannot be told: with addresses or routes it counts for
	// every card.
	for text, want := range map[string]bool{
		"addresses:\n    - address: 192.0.2.5/24\n": true,
		"routes:\n    - gateway: 192.0.2.1\n":       true,
		"mtu: 1400\n":                               false,
	} {
		pair = storedOwn(t, "apiVersion: v1alpha1\nkind: VethConfig\nname: veth0\npeer:\n  name: !bwref a\n  "+text)
		if got := CardReference([]ingest.Sanitized{pair}, "eth0"); got != want {
			t.Errorf("an other end named by a reference, %q: %v", text, got)
		}
	}
}

// §3.7 "Secrets": a card can be stated under another name than its own, or as a VLAN inside another card's
// entry. A reference in what states its addresses, routes or DHCP is found there, and one elsewhere is not.
func TestCardReferenceByAnotherWay(t *testing.T) {
	const list = worker + "  network:\n    interfaces:\n      - interface: eth0\n"
	const chosen = worker + "  network:\n    interfaces:\n      - deviceSelector:\n          busPath: \"00:1f\"\n"
	const alias = cut + "LinkAliasConfig\nname: net0\nselector:\n  match: link.permanent_addr != ''\n"
	for _, tc := range []struct {
		name, card, text string
		want             bool
	}{
		{"a VLAN's address", "eth0.10", list + "        vlans:\n          - vlanId: 10\n            addresses: [!bwref a]\n", true},
		{"a VLAN's address, its number as Talos reads it", "eth0.10", list + "        vlans:\n          - vlanId: 0x0a\n            addresses: [!bwref a]\n", true},
		{"a VLAN's route", "eth0.10", list + "        vlans:\n          - vlanId: 10\n            routes: [{network: 0.0.0.0/0, gateway: !bwref a}]\n", true},
		{"a VLAN's DHCP", "eth0.10", list + "        vlans:\n          - vlanId: 10\n            dhcp: !bwref a\n", true},
		{"another VLAN", "eth0.11", list + "        vlans:\n          - vlanId: 10\n            addresses: [!bwref a]\n", false},
		{"the VLAN's own card", "eth0", list + "        vlans:\n          - vlanId: 10\n            addresses: [!bwref a]\n", false},
		{"a VLAN's shared address", "eth0.10", list + "        vlans:\n          - vlanId: 10\n            vip:\n              ip: !bwref a\n", false},
		{"a VLAN's number", "eth7", list + "        vlans:\n          - vlanId: !bwref a\n            addresses: [192.0.2.5/24]\n", true},
		{"a VLAN's number, no address", "eth7", list + "        vlans:\n          - vlanId: !bwref a\n            mtu: 1400\n", false},
		{"a VLAN's number, its addresses left out", "eth7", list + "        vlans:\n          - vlanId: !bwref a\n            addresses: null\n", false},
		{"a VLAN's number, an empty list", "eth7", list + "        vlans:\n          - vlanId: !bwref a\n            routes: []\n", false},
		{"an other end named by a reference, no address", "eth7", worker + cut + "VethConfig\nname: veth0\npeer:\n  name: !bwref a\n  addresses: null\n", false},
		{"DHCPv6's identifier", "eth7", chosen + "        dhcpOptions: {duidv6: !bwref a}\n", false},
		{"an option of DHCP", "eth7", chosen + "        dhcpOptions: {duidv6: x, routeMetric: !bwref a}\n", true},
		{"the options of DHCP as a whole", "eth7", chosen + "        dhcpOptions: !bwref a\n", true},
		{"the VLANs as a whole", "eth7", list + "        vlans: !bwref a\n", true},
		{"one VLAN as a whole", "eth7", list + "        vlans:\n          - !bwref a\n", true},
		{"a card chosen by hardware", "eth7", chosen + "        addresses: [!bwref a]\n", true},
		{"a VLAN of a card chosen by hardware", "eth7", chosen + "        vlans:\n          - vlanId: 10\n            routes: [{gateway: !bwref a}]\n", true},
		{"a key of a card chosen by hardware", "eth7", chosen + "        addresses: [192.0.2.5/24]\n        wireguard:\n          privateKey: !bwref a\n", false},
		{"an entry of a second name", "eth7", list + "        addresses: [!bwref a]\n" + alias, true},
		{"a document of a second name", "eth7", worker + cut + "LinkConfig\nname: net0\nroutes:\n  - gateway: !bwref a\n" + alias, true},
		{"DHCP of a second name", "eth7", worker + cut + "DHCPv4Config\nname: net0\nrouteMetric: !bwref a\n" + alias, true},
		{"an other end of a second name", "eth7", worker + cut + "VethConfig\nname: veth0\npeer:\n  name: net0\n  addresses:\n    - address: !bwref a\n" + alias, true},
		{"a key beside a second name", "eth7", list + "        addresses: [192.0.2.5/24]\n      - interface: wg0\n        wireguard:\n          privateKey: !bwref a\n" + alias, false},
		{"a key in a document beside a second name", "eth7", worker + cut + "WireguardConfig\nname: wg0\nprivateKey: !bwref a\n" + alias, false},
		{"a shared address", "eth0", worker + cut + "HCloudVIPConfig\nname: 192.0.2.9\nlink: eth0\napiToken: !bwref a\n", false},
		{"the second of two link documents", "eth0", worker + cut + "LinkConfig\nname: eth0\nmtu: 1400\n" + cut + "BondConfig\nname: eth0\naddresses:\n  - address: !bwref a\n", true},
	} {
		if got := CardReference([]ingest.Sanitized{storedOwn(t, tc.text)}, tc.card); got != tc.want {
			t.Errorf("%s: CardReference(%s) = %v", tc.name, tc.card, got)
		}
	}
	// The second name and what it states can stand in two texts.
	stated := storedOwn(t, worker+cut+"LinkConfig\nname: net0\naddresses:\n  - address: !bwref a\n")
	named := storedOwn(t, "apiVersion: v1alpha1\nkind: LinkAliasConfig\nname: net0\nselector:\n  match: link.permanent_addr != ''\n")
	if !CardReference([]ingest.Sanitized{named, stated}, "eth7") {
		t.Error("a second name of another text")
	}
	// A text that waits can write what Talos reads otherwise than it stands, as a name in base64, which
	// unsupported refuses only in a stored one. ZXRoMA== is eth0, MTA= is 10.
	const address = "        addresses: [!bwref a]\n"
	const interfaces = worker + "  network:\n    interfaces:\n"
	for _, tc := range []struct{ name, card, text string }{
		{"a card's name in base64", "eth0", interfaces + "      - interface: !!binary ZXRoMA==\n" + address},
		{"a parent's name in base64", "eth0.10", interfaces + "      - interface: !!binary ZXRoMA==\n        vlans:\n          - vlanId: 10\n            addresses: [!bwref a]\n"},
		// Talos loads no number written in base64 or in quotes, so a number is read as it stands.
		{"a VLAN's number in hexadecimal", "eth0.10", list + "        vlans:\n          - vlanId: 0x0a\n            addresses: [!bwref a]\n"},
		{"a document's kind in base64", "eth0", worker + "---\napiVersion: v1alpha1\n!!binary a2luZA==: !!binary TGlua0NvbmZpZw==\nname: eth0\naddresses:\n  - address: !bwref a\n"},
		{"a second name's kind in base64", "eth0", worker + "---\napiVersion: v1alpha1\nkind: !!binary TGlua0FsaWFzQ29uZmln\nname: net0\n" +
			cut + "LinkConfig\nname: net1\naddresses:\n  - address: !bwref a\n"},
		{"a member's name in base64", "eth0", list + "        !!binary YWRkcmVzc2Vz: [!bwref a]\n"},
		{"a document's name in base64", "eth0", worker + cut + "LinkConfig\nname: !!binary ZXRoMA==\naddresses:\n  - address: !bwref a\n"},
		{"an other end's name in base64", "eth0", worker + cut + "VethConfig\nname: veth0\npeer:\n  name: !!binary ZXRoMA==\n  addresses:\n    - address: !bwref a\n"},
		{"a card's name quoted", "eth0", interfaces + "      - interface: \"eth0\"\n" + address},
		{"a card's name through an anchor", "eth0", "version: v1alpha1\nmachine:\n  env:\n    BW_CARD: &n eth0\n  network:\n    interfaces:\n      - interface: *n\n" + address},
	} {
		if !CardReference([]ingest.Sanitized{storedOwn(t, worker), storedOwn(t, tc.text)}, tc.card) {
			t.Errorf("%s: CardReference(%s) = false", tc.name, tc.card)
		}
	}
	// A member that is left out, null or empty states nothing of a row.
	for _, member := range []string{"addresses", "cidr", "routes", "dhcpOptions"} {
		for _, empty := range []string{"null", "[]", "{}"} {
			text := list + "        vlans:\n          - vlanId: !bwref a\n            " + member + ": " + empty + "\n"
			if CardReference([]ingest.Sanitized{storedOwn(t, text)}, "eth7") {
				t.Errorf("a VLAN's number, %s: %s", member, empty)
			}
		}
	}
	for text, want := range map[string]bool{"dhcp: null": false, "dhcp: false": true, "dhcpOptions: {duidv6: x}": false} {
		if got := CardReference([]ingest.Sanitized{storedOwn(t, list+"        vlans:\n          - vlanId: !bwref a\n            "+text+"\n")}, "eth7"); got != want {
			t.Errorf("a VLAN's number, %s: %v", text, got)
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
