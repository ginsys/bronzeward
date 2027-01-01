package api

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
	"github.com/ginsys/bronzeward/internal/places/placestest"
	"github.com/ginsys/bronzeward/internal/provider"
)

func builtContract(t *testing.T) string {
	t.Helper()
	for contract, decodes := range compile.DecodeData {
		if _, links := decodes["LinkConfig"]; links {
			return contract
		}
	}
	t.Fatal("no contract")
	return ""
}

// cardsStored is text as it is stored, false where it cannot be.
func cardsStored(text string) (ingest.Sanitized, bool) {
	decl := ingest.Declarations{References: map[string]ingest.Reference{}}
	if strings.Contains(text, "!bwref r") {
		decl.References["r"] = ingest.Reference{Kind: provider.KindString, Version: 1}
	}
	s, err := ingest.Stored(text, decl)
	return s, err == nil
}

// talosReads is what Talos reads of the machine that gets own beside library by the place rules.
func talosReads(t *testing.T, own, library ingest.Sanitized) (string, bool) {
	t.Helper()
	var texts []places.Text
	for _, placed := range stored2(own, library) {
		texts = append(texts, placed.Text)
	}
	res, err := places.Decide(places.Machine{Name: "walnut", Role: "worker"}, nil, texts)
	if err != nil || len(res.Refusals) > 0 {
		return "", false
	}
	text, keys, err := res.WriteOut()
	if err != nil {
		return "", false
	}
	var preview compile.Preview
	out, err := preview.Compose([]compile.Part{{Text: text, Keys: keys}})
	if err != nil {
		return "", false
	}
	if _, err := out.Config(); err != nil {
		return "", false
	}
	return placestest.TalosReads(t, out.Text), true
}

func checkOf(own, library ingest.Sanitized) *cardCheck {
	return &cardCheck{at: places.Machine{Name: "walnut", Role: "worker"}, texts: stored2(own, library)}
}

// decided is what the write says of row for the card name, "" where it takes it.
func decided(own, library ingest.Sanitized, name, contract string, row cardText) string {
	around := []ingest.Sanitized{library}
	if why := places.CardUnsupported(own, around, name); why != "" {
		return why
	}
	c, err := admitCard(row, name, contract, own, around)
	if err != nil {
		return err.(*refusal).detail
	}
	return cardKeeps(checkOf(own, library), c)
}

// §3.1.2: over every spelling of a card's members, writing back what was read leaves what Talos reads as
// it was, and a new card is refused with the sentence of otherCards where that stands, and for no such
// reason where it does not.
func TestCardsOfWriteBack(t *testing.T) {
	contract := builtContract(t)
	rows := []cardText{{list("203.0.113.10/24"), list(), false}, {list(), list(), true}, {list("203.0.113.10/24"), list("203.0.113.1"), false}}
	every := map[string]bool{} // the sentences that hold for every card
	written, unchangeable, noted, others := 0, 0, 0, 0
	type newCard struct{ name, said, other string }
	var later []newCard
	for _, where := range []string{"own list", "own document", "library document", "library list"} {
		fields := []string{"interface", "addresses", "routes", "network", "gateway", "dhcp", "ignore", "deviceSelector", "interfaces", "netblock"}
		if strings.HasSuffix(where, "document") {
			fields = []string{"name", "addresses", "address", "routes", "destination", "gateway", "table"}
		}
		for _, field := range fields {
			for _, shape := range spellings {
				s := &shapedText{field: field, shape: shape, second: "addresses"}
				const worker = "version: v1alpha1\nmachine:\n  type: worker\n"
				var ownText, libraryText string
				switch where {
				case "own list":
					ownText = s.oldList()
				case "own document":
					ownText = worker + "---\n" + s.document()
				case "library document":
					ownText, libraryText = worker, s.document()
				default:
					ownText, libraryText = worker, s.oldList()
				}
				name := fmt.Sprintf("%s, %s, %s", where, field, shape)
				own, ok := cardsStored(ownText)
				library, libraryOK := ingest.Sanitized{}, true
				if libraryText != "" {
					library, libraryOK = cardsStored(libraryText)
				}
				if !ok || !libraryOK {
					continue
				}
				cards, other := cardsOf(checkOf(own, library), contract, nil, nil, false)
				if other == nil {
					continue // the texts do not compose
				}
				before, readable := talosReads(t, own, library)
				for _, card := range cards {
					if card.Unchangeable != "" {
						unchangeable++
						// Unchangeable means refused whatever is typed, with that sentence.
						for _, row := range rows {
							if said := decided(own, library, card.Name, contract, row); said != card.Unchangeable {
								t.Errorf("%s: %s: the read says %q, the write %q of %v", name, card.Name, card.Unchangeable, said, row)
							}
						}
						continue
					}
					row := cardText{*card.Addresses, *card.Gateways, *card.DHCP}
					// addressNote is what the write says of one address more, where it takes the row as read.
					if decided(own, library, card.Name, contract, row) == "" {
						more := cardText{append(slices.Clone(row.Addresses), "203.0.113.9/24"), row.Gateways, row.DHCP}
						if why := decided(own, library, card.Name, contract, more); (why != "") != (card.AddressNote != "") {
							t.Errorf("%s: %s: note %q, the write of one address more %q", name, card.Name, card.AddressNote, why)
						}
					}
					if card.AddressNote != "" {
						noted++
						// The sentence says that the addresses cannot be changed, not only that none can be added.
						other := cardText{list("203.0.113.9/24"), row.Gateways, row.DHCP}
						if decided(own, library, card.Name, contract, other) == "" {
							t.Errorf("%s: %s: note %q, and another address in its place is taken", name, card.Name, card.AddressNote)
						}
					}
					c, err := parseCard(row)
					if err != nil {
						continue // a value rule refuses what stands there: the field says so
					}
					c.Name, c.Around, c.Documents = card.Name, []ingest.Sanitized{library}, true
					out, unfit, err := places.Edit(own, []places.Change{{Act: places.ActSet, Key: places.CardList, Card: &c}})
					if err != nil || len(unfit) > 0 {
						t.Errorf("%s: %s: not written, %v %v", name, card.Name, unfit, err)
						continue
					}
					after, ok := talosReads(t, out, library)
					if readable && ok {
						written++
						if after != before {
							t.Errorf("%s: %s read and written back:\n%s\nwas:\n%s", name, card.Name, after, before)
						}
					}
				}
				for _, row := range rows {
					said := decided(own, library, "eth7", contract, row)
					if other.Unchangeable != "" {
						others++
						every[other.Unchangeable] = true
						if said != other.Unchangeable {
							t.Errorf("%s: a new card: the read says %q, the write %q", name, other.Unchangeable, said)
						}
					} else {
						later = append(later, newCard{name, said, other.Unchangeable})
					}
				}
			}
		}
	}
	for _, c := range later {
		if c.said != cardNotKept && every[c.said] {
			t.Errorf("%s: a new card is refused for %q, which the read did not say", c.name, c.said)
		}
	}
	t.Log("written back", written, "unchangeable", unchangeable, "noted", noted, "new refused", others)
	if written < 100 || unchangeable < 10 || noted < 10 || others < 10 {
		t.Error("too few cases are reached")
	}
}

// §3.1.2: a route that Talos skips is not read as the card's; what a write would take out, or what no row
// states, makes the card unchangeable, and the write refuses it.
func TestCardsOfRoutes(t *testing.T) {
	const head = "version: v1alpha1\nmachine:\n  type: worker\n"
	old := func(route string) string {
		return head + "  network:\n    interfaces:\n      - interface: eth0\n        addresses: [192.0.2.10/24]\n" +
			"        routes:\n          - " + route + "\n      - interface: eth1\n        addresses: [198.51.100.10/24]\n"
	}
	const every = "network: 0.0.0.0/0\n            gateway: "
	link := func(source string) string {
		return head + "---\napiVersion: v1alpha1\nkind: LinkConfig\nname: eth0\naddresses:\n  - address: 192.0.2.10/24\n" +
			"routes:\n  - gateway: 192.0.2.1\n    source: " + source + "\n" +
			"---\napiVersion: v1alpha1\nkind: LinkConfig\nname: eth1\naddresses:\n  - address: 198.51.100.10/24\n"
	}
	contract, one := builtContract(t), []string{"192.0.2.1"}
	for name, c := range map[string]struct {
		own          string
		gateways     []string
		unchangeable string
	}{
		"a destination that Talos cannot read": {old("network: bad/0\n            gateway: 192.0.2.1"), []string{}, ""},
		"the unspecified gateway":              {old(every + "0.0.0.0"), []string{}, cardNotKept},
		"a source of its own":                  {old(every + "192.0.2.1\n            source: 192.0.2.10"), one, ""},
		"a source of another card":             {old(every + "192.0.2.1\n            source: 198.51.100.10"), one, cardNotKept},
		"a source that Talos cannot read":      {old(every + "192.0.2.1\n            source: here"), []string{}, cardNotKept},
		"a source of another card, documents":  {link("198.51.100.10"), one, cardNotKept},
		"the unspecified source":               {old(every + "192.0.2.1\n            source: 0.0.0.0"), one, ""},
		"the unspecified source, documents":    {link("0.0.0.0"), one, ""},
	} {
		own, ok := cardsStored(c.own)
		if !ok {
			t.Fatal(name, "not stored")
		}
		cards, _ := cardsOf(checkOf(own, ingest.Sanitized{}), contract, nil, nil, false)
		if len(cards) != 2 || cards[0].Unchangeable != c.unchangeable || !slices.Equal(*cards[0].Gateways, c.gateways) {
			t.Errorf("%s: %q %v", name, cards[0].Unchangeable, *cards[0].Gateways)
			continue
		}
		row := cardText{list("192.0.2.10/24"), list(c.gateways...), false}
		if got := decided(own, ingest.Sanitized{}, "eth0", contract, row); got != c.unchangeable {
			t.Errorf("%s: the write says %q", name, got)
		}
	}
}

// §3.1.2: a name that no write takes is no card.
func TestCardsOfNamesThatAWriteTakes(t *testing.T) {
	own, ok := cardsStored("version: v1alpha1\nmachine:\n  type: worker\n  network:\n    interfaces:\n" +
		"      - interface: bad name\n        dhcp: true\n      - interface: eth0\n        dhcp: true\n")
	if !ok {
		t.Fatal("not stored")
	}
	cards, _ := cardsOf(checkOf(own, ingest.Sanitized{}), builtContract(t), nil, nil, false)
	if len(cards) != 1 || cards[0].Name != "eth0" {
		t.Errorf("%+v", cards)
	}
}

// §3.1.2: a card with two gateways of one family shows both and reads as unchangeable with the sentence
// that the write of both answers, and the write refuses either of them alone: from the machine's own text,
// and from a shared one.
func TestCardsOfTwoGateways(t *testing.T) {
	const head = "version: v1alpha1\nmachine:\n  type: worker\n"
	contract := builtContract(t)
	for family, g := range map[string][3]string{
		"IPv4": {"192.0.2.1", "192.0.2.2", "192.0.2.10/24"}, "IPv6": {"2001:db8::1", "2001:db8::2", "2001:db8::10/64"},
	} {
		link := "apiVersion: v1alpha1\nkind: LinkConfig\nname: eth0\naddresses:\n  - address: " + g[2] +
			"\nroutes:\n  - gateway: " + g[0] + "\n  - gateway: " + g[1] + "\n    metric: 100\n"
		bare, bareOK := cardsStored(head)
		own, ownOK := cardsStored(head + "---\n" + link)
		shared, sharedOK := cardsStored(link)
		if !bareOK || !ownOK || !sharedOK {
			t.Fatal("not stored")
		}
		for from, texts := range map[string][2]ingest.Sanitized{"own": {own, {}}, "shared": {bare, shared}} {
			cards, _ := cardsOf(checkOf(texts[0], texts[1]), contract, nil, nil, false)
			if len(cards) != 1 || cards[0].Unchangeable == "" || !slices.Equal(*cards[0].Gateways, g[:2]) {
				t.Fatalf("%s, %s: %+v", family, from, cards)
			}
			both := cardText{list(g[2]), list(g[0], g[1]), false}
			if got := decided(texts[0], texts[1], "eth0", contract, both); got != cards[0].Unchangeable {
				t.Errorf("%s, %s: the read says %q, typing both: %q", family, from, cards[0].Unchangeable, got)
			}
			for _, gateway := range g[:2] {
				row := cardText{list(g[2]), list(gateway), false}
				if got := decided(texts[0], texts[1], "eth0", contract, row); got != cards[0].Unchangeable {
					t.Errorf("%s, %s: the read says %q, typing %s: %q", family, from, cards[0].Unchangeable, gateway, got)
				}
			}
		}
		// Two plain routes of a shared text stop no write by themselves: the write of both is what answers.
		plain, ok := cardsStored(strings.Replace(link, "    metric: 100\n", "", 1))
		if !ok {
			t.Fatal("not stored")
		}
		cards, _ := cardsOf(checkOf(bare, plain), contract, nil, nil, false)
		both := cardText{list(g[2]), list(g[0], g[1]), false}
		if got := decided(bare, plain, "eth0", contract, both); len(cards) != 1 || cards[0].Unchangeable != got {
			t.Errorf("%s, plain: typing both: %q, read %+v", family, got, cards)
		}
	}
}

// §3.7: an address of the old list without a length is that one address, as Talos takes it, in the read
// and in the write's check alike.
func TestCardBareAddress(t *testing.T) {
	own, ok := cardsStored("version: v1alpha1\nmachine:\n  type: worker\n  network:\n    interfaces:\n" +
		"      - interface: eth0\n        addresses: [192.0.2.11, \"2001:db8::11\"]\n")
	if !ok {
		t.Fatal("not stored")
	}
	cards, _ := cardsOf(checkOf(own, ingest.Sanitized{}), builtContract(t), nil, nil, false)
	if len(cards) != 1 || cards[0].Unchangeable != "" || !slices.Equal(*cards[0].Addresses, []string{"192.0.2.11/32", "2001:db8::11/128"}) {
		t.Fatalf("%+v", cards)
	}
	// Whatever is typed over it is judged by what is typed: the bare spelling moves no answer.
	for _, row := range []cardText{{list("192.0.2.11/32"), list(), false}, {list("192.0.2.12/24"), list(), false}, {list(), list(), true}} {
		if why := decided(own, ingest.Sanitized{}, "eth0", builtContract(t), row); why != "" {
			t.Errorf("%v: %s", row, why)
		}
	}
}

// §3.1.2: the read asks what was read for at most cardsChecked cards, then one address more while fewer
// than cardsChecked compositions were made, and one new card. A write that leaves the own text as it is
// costs no composition.
func TestCardsOfChecksSoMany(t *testing.T) {
	of := func(setting string) ([]configurationCard, int) {
		text := "version: v1alpha1\nmachine:\n  type: worker\n  network:\n    interfaces:\n"
		for i := range cardsChecked + 2 {
			text += fmt.Sprintf("      - interface: c%02d\n        "+setting+"\n", i, i+1)
		}
		text += "        ignore: true\n"
		own, ok := cardsStored(text)
		if !ok {
			t.Fatal("not stored")
		}
		k := checkOf(own, ingest.Sanitized{})
		cards, _ := cardsOf(k, builtContract(t), nil, nil, false)
		if len(cards) != cardsChecked+2 {
			t.Fatalf("%d cards", len(cards))
		}
		return cards, k.kept
	}
	// An address without a length is written back with one, so each takes a composition.
	cards, composed := of("addresses: [192.0.2.%d]")
	if composed != cardsChecked+1 {
		t.Errorf("%d compositions", composed)
	}
	// What was read took every composition, so no card was asked about one address more.
	if i := slices.IndexFunc(cards, func(c configurationCard) bool { return c.AddressNote != "" }); i >= 0 {
		t.Errorf("%+v", cards[i])
	}
	// Past the number a card still has its values, and what its texts say against it.
	if past := cards[cardsChecked]; past.Unchangeable != "" || past.DHCP == nil || *past.DHCP {
		t.Errorf("%+v", past)
	}
	if last := cards[cardsChecked+1]; !strings.Contains(last.Unchangeable, "leave this card alone") || last.DHCP != nil {
		t.Errorf("%+v", last)
	}
	// A list as the write spells it, its address with a length, stands as it is: one address more is composed
	// for each card, and the new card.
	if _, composed := of("addresses:\n          - 192.0.2.%d/24"); composed != cardsChecked+1 {
		t.Errorf("%d compositions of cards that are written as they stand", composed)
	}
}
