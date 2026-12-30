package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
)

// §3.7: a card write is taken only where the card gets what the row states and the machine gets nothing
// else than before.
func TestCardKeeps(t *testing.T) {
	const (
		worker = "version: v1alpha1\nmachine:\n  type: worker\n"
		cut    = "---\napiVersion: v1alpha1\nkind: "
		link   = "apiVersion: v1alpha1\nkind: LinkConfig\nname: eth0\n"
	)
	cards := func(entries string) string { return worker + "  network:\n    interfaces:\n" + entries }
	static := cardText{list("192.0.2.10/24"), list("192.0.2.1"), false}
	address := cardText{list("192.0.2.10/24"), list(), false}
	dhcp := cardText{list(), list(), true}
	for name, c := range map[string]struct {
		own, library string
		row          cardText
		want         string
	}{
		"an old list": {cards("      - interface: eth0\n        mtu: 9000\n        dhcp: true\n        routes:\n" +
			"          - network: 10.0.0.0/8\n            gateway: 192.0.2.254\n      - interface: eth1\n        dhcp: true\n"), "", static, ""},
		"documents": {worker + cut + "LinkConfig\nname: eth0\nmtu: 9000\naddresses:\n  - address: 192.0.2.5/24\n" +
			"routes:\n  - gateway: 192.0.2.254\n    metric: 100\n  - destination: 10.0.0.0/8\n    gateway: 192.0.2.254\n" +
			cut + "LinkConfig\nname: eth1\naddresses:\n  - address: 198.51.100.10/24\n" +
			cut + "DHCPv4Config\nname: eth0\nrouteMetric: 50\n", "", static, ""},
		"documents, DHCP stays with its settings": {worker + cut + "DHCPv4Config\nname: eth0\nrouteMetric: 50\n", "", dhcp, ""},
		"nowhere": {worker, "", static, ""},
		"link documents of two texts": {worker + cut + "LinkConfig\nname: eth2\nmtu: 9000\n",
			"apiVersion: v1alpha1\nkind: LinkConfig\nname: eth1\nmtu: 1500\n", static, ""},
		"a registry that the two orders read differently": {worker + cut + "RegistryMirrorConfig\nname: docker.io\n" +
			"endpoints:\n  - url: https://own.example\n", "apiVersion: v1alpha1\nkind: RegistryMirrorConfig\nname: docker.io\n" +
			"endpoints:\n  - url: https://library.example\n", static, ""},
		"DHCPv4 comes and DHCPv6 stays off": {cards("      - interface: eth0\n        dhcp: false\n" +
			"        dhcpOptions:\n          ipv6: true\n"), "", dhcp, ""},
		"DHCPv4 goes and DHCPv6 stays": {cards("      - interface: eth0\n        dhcp: true\n" +
			"        dhcpOptions:\n          ipv6: true\n"), "", address, ""},
		"a library's second list": {worker, "version: v1alpha1\nmachine:\n  env: {A: a}\n---\n" +
			cards("      - interface: eth1\n        addresses: [198.51.100.9/24]\n"), address, cardNotKept},
		"a library's link document twice": {worker, link + "mtu: 9000\n---\n" + link +
			"addresses:\n  - address: 203.0.113.5/24\nroutes:\n  - gateway: 203.0.113.1\n", address, cardNotKept},
		"two lists that the two orders read differently": {cards("      - interface: eth1\n        mtu: 9000\n"),
			cards("      - interface: eth1\n        mtu: 1400\n"), address, cardOrdersDiffer},
		"stored texts that do not compose": {worker, "apiVersion: v1alpha1\nkind: LinkConfig\nname: eth5\nnosuch: 1\n", static, ""},
	} {
		t.Run(name, func(t *testing.T) {
			read := func(text string) ingest.Sanitized {
				s, err := ingest.Stored(text, ingest.Declarations{References: map[string]ingest.Reference{}})
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			library := ingest.Sanitized{}
			if c.library != "" {
				library = read(c.library)
			}
			card, err := parseCard(c.row)
			if err != nil {
				t.Fatal(err)
			}
			card.Name, card.Documents, card.Around = "eth0", true, []ingest.Sanitized{library}
			texts := stored2(read(c.own), library)
			if got := cardKeeps(&cardCheck{at: places.Machine{Name: "walnut", Role: "worker"}, texts: texts}, card); got != c.want {
				t.Errorf("answered %q, want %q", got, c.want)
			}
		})
	}
}

// Kept addresses and gateways are matched by what they are, not by how they are spelled, so their other
// settings stay.
func TestCardKeepsAnotherSpelling(t *testing.T) {
	own, err := ingest.Stored("version: v1alpha1\nmachine:\n  type: worker\n---\napiVersion: v1alpha1\nkind: LinkConfig\n"+
		"name: eth0\naddresses:\n  - address: 2001:DB8:0:0:0:0:0:5/64\n    scope: host\n    routePriority: 5\n"+
		"routes:\n  - gateway: 2001:db8::1\n    metric: 50\n", ingest.Declarations{References: map[string]ingest.Reference{}})
	if err != nil {
		t.Fatal(err)
	}
	card, err := parseCard(cardText{list("2001:db8::5/64"), list("2001:db8::2"), false})
	if err != nil {
		t.Fatal(err)
	}
	card.Name, card.Documents, card.Around = "eth0", true, []ingest.Sanitized{{}}
	check := &cardCheck{at: places.Machine{Name: "walnut", Role: "worker"}, texts: stored2(own, ingest.Sanitized{})}
	if why := cardKeeps(check, card); why != "" {
		t.Fatal(why)
	}
	edited, unfit, err := places.Edit(own, []places.Change{{Act: places.ActSet, Key: places.CardList, Card: &card}})
	if err != nil || len(unfit) > 0 {
		t.Fatal(unfit, err)
	}
	plain := check.plain()
	plain[0].Body = edited
	got, _, ok := machineGets(&check.preview, check.at, plain)
	for _, want := range []string{"scope: host", "routePriority: 5", "metric: 50", "gateway: 2001:db8::2"} {
		if !ok || !strings.Contains(string(got.text), want) {
			t.Errorf("no %q in\n%s", want, got.text)
		}
	}
}

// A stored row that is not what the write stores gives no member of a card, and is not taken again.
func TestCardRowNotWritten(t *testing.T) {
	name := "eth0"
	b := changeBody{Card: &name}
	b.typed("null")
	if b.Addresses != nil || b.Gateways != nil || b.DHCP != nil {
		t.Errorf("a null row is listed with members: %v %v %v", b.Addresses, b.Gateways, b.DHCP)
	}
	var many []string
	for i := range 6000 {
		many = append(many, fmt.Sprintf("10.%d.%d.1/24", i/250, i%250))
	}
	text, err := json.Marshal(cardText{many, list(), false})
	if err != nil {
		t.Fatal(err)
	}
	own, err := ingest.Stored("version: v1alpha1\nmachine:\n  type: worker\n", ingest.Declarations{References: map[string]ingest.Reference{}})
	if err != nil {
		t.Fatal(err)
	}
	small, err := json.Marshal(cardText{many[:3], list(), false})
	if err != nil {
		t.Fatal(err)
	}
	at := places.Machine{Name: "walnut", Role: "worker"}
	for _, c := range []struct {
		text []byte
		fits bool
	}{{small, true}, {text, false}} {
		row := waitingRow{act: "set", place: "machine", card: name, text: string(c.text)}
		if _, fits, err := admittedCard(row, "v1.14", &cardCheck{at: at, texts: stored2(own, ingest.Sanitized{})}); fits != c.fits || err != nil {
			t.Errorf("a row of %d bytes: fits %v, %v", len(c.text), fits, err)
		}
	}
}
