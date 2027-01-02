package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"
)

// What a write of a card saw of it, `was`, and what the read says of another address (persistence-api.md
// §3.1.2 and §3.7). Every address is one of the documentation ranges (RFC 5737, RFC 3849).

// wasHead is a machine's own text in the old form up to its list of cards.
const wasHead = "version: v1alpha1\nmachine:\n  type: worker\n  network:\n    interfaces:\n"

const (
	wasEth0 = "      - interface: eth0\n        addresses: [192.0.2.10/24, 2001:db8::10/64]\n" +
		"        routes:\n          - network: 0.0.0.0/0\n            gateway: 192.0.2.1\n"
	wasEth1 = "      - interface: eth1\n        addresses: [192.0.2.20/24]\n"
)

// ownNow gives the machine's own text anew, as a publication would.
func (c *changeEnv) ownNow(text string) {
	t := c.t
	t.Helper()
	mustExec(t, c.db, `ALTER TABLE import_base_revision DISABLE TRIGGER immutable_rows`)
	mustExec(t, c.db, `UPDATE import_base_revision SET document = $1 WHERE id = $2`, text, c.applied.ibr)
	mustExec(t, c.db, `ALTER TABLE import_base_revision ENABLE TRIGGER immutable_rows`)
}

// withWas is body with the member was.
func withWas(t *testing.T, body string, was any) string {
	t.Helper()
	var b map[string]any
	if err := json.Unmarshal([]byte(body), &b); err != nil {
		t.Fatal(err)
	}
	b["was"] = was
	return marshalled(t, b)
}

// §3.7: where no change waits, a write that names what it saw is refused once the stored texts give the
// card something else, by value, and the refusal says what the card has now.
func TestChangeCardWas(t *testing.T) {
	base := wasHead + wasEth0 + wasEth1
	c := newChangeEnv(t, &seededBase{document: base, embedded: "[]", references: []string{}})
	c.imported("document", "h-importer")
	importer, author := c.human("h-importer"), c.human("h-author")

	seen := cardText{list("192.0.2.10/24", "2001:db8::10/64"), list("192.0.2.1"), false}
	typed := cardBody(c.machine, "eth0", list("192.0.2.11/24"), list("192.0.2.1"), false)
	// taken writes body and takes the row away again.
	taken := func(t *testing.T, body string) {
		t.Helper()
		row := decode[map[string]any](t, c.post(importer, body), http.StatusCreated)
		if rec := c.undo(importer, row["id"].(string), row["revision"].(float64)); rec.Code != http.StatusNoContent {
			t.Fatalf("undo %d %s", rec.Code, rec.Body)
		}
	}
	// refused writes body, wants the card to be another now, and answers what the refusal says it has.
	refused := func(t *testing.T, card, body string) string {
		t.Helper()
		p := wantProblem(t, c.post(importer, body), http.StatusConflict, "conflict")
		if p["rule"] != "stale-base" || p["card"] != card || p["change"] != nil || c.rows() != 0 {
			t.Fatalf("problem %v, %d rows", p, c.rows())
		}
		return marshalled(t, p["now"])
	}

	for _, x := range []struct {
		name, text string
		was        cardText
		now        string // "" where the write is taken
	}{
		{"nothing published", base, seen, ""},
		{"the same values in another order", wasHead + wasEth1 + "      - interface: eth0\n        addresses: [2001:db8::10/64, 192.0.2.10/24]\n" +
			"        routes:\n          - network: 0.0.0.0/0\n            gateway: 192.0.2.1\n", seen, ""},
		{"the same values written another way", base,
			cardText{list("2001:0DB8:0:0:0:0:0:10/64", "192.0.2.10/24"), list("192.0.2.1"), false}, ""},
		{"another card only", wasHead + wasEth0 + "      - interface: eth1\n        addresses: [192.0.2.99/24]\n", seen, ""},
		{"an address added", wasHead + "      - interface: eth0\n        addresses: [192.0.2.10/24, 2001:db8::10/64, 198.51.100.5/24]\n" +
			"        routes:\n          - network: 0.0.0.0/0\n            gateway: 192.0.2.1\n" + wasEth1, seen,
			`{"addresses":["192.0.2.10/24","2001:db8::10/64","198.51.100.5/24"],"dhcp":false,"gateways":["192.0.2.1"]}`},
		{"an address removed", wasHead + "      - interface: eth0\n        addresses: [192.0.2.10/24]\n" +
			"        routes:\n          - network: 0.0.0.0/0\n            gateway: 192.0.2.1\n" + wasEth1, seen,
			`{"addresses":["192.0.2.10/24"],"dhcp":false,"gateways":["192.0.2.1"]}`},
		{"an address moved to another card", wasHead + "      - interface: eth0\n        addresses: [192.0.2.10/24]\n" +
			"        routes:\n          - network: 0.0.0.0/0\n            gateway: 192.0.2.1\n" +
			"      - interface: eth1\n        addresses: [192.0.2.20/24, 2001:db8::10/64]\n", seen,
			`{"addresses":["192.0.2.10/24"],"dhcp":false,"gateways":["192.0.2.1"]}`},
		{"DHCPv4 switched on", wasHead + "      - interface: eth0\n        dhcp: true\n        addresses: [192.0.2.10/24, 2001:db8::10/64]\n" +
			"        routes:\n          - network: 0.0.0.0/0\n            gateway: 192.0.2.1\n" + wasEth1, seen,
			`{"addresses":["192.0.2.10/24","2001:db8::10/64"],"dhcp":true,"gateways":["192.0.2.1"]}`},
		{"another gateway", wasHead + "      - interface: eth0\n        addresses: [192.0.2.10/24, 2001:db8::10/64]\n" +
			"        routes:\n          - network: 0.0.0.0/0\n            gateway: 192.0.2.2\n" + wasEth1, seen,
			`{"addresses":["192.0.2.10/24","2001:db8::10/64"],"dhcp":false,"gateways":["192.0.2.2"]}`},
	} {
		t.Run(x.name, func(t *testing.T) {
			c.t = t
			c.ownNow(x.text)
			body := withWas(t, typed, x.was)
			if x.now == "" {
				taken(t, body)
				return
			}
			if now := refused(t, "eth0", body); now != x.now {
				t.Errorf("now %s, want %s", now, x.now)
			}
			// The second write, which saw what the refusal says, is taken; so is one that names nothing.
			var now cardText
			if err := json.Unmarshal([]byte(x.now), &now); err != nil {
				t.Fatal(err)
			}
			taken(t, withWas(t, typed, now))
			taken(t, typed)
			taken(t, withWas(t, typed, nil)) // "was": null is read as left out
		})
	}
	c.t = t

	t.Run("a card that no text named", func(t *testing.T) {
		c.t = t
		c.ownNow(base)
		_, other := c.cardsRead(importer)
		var others configurationOtherCards
		if err := json.Unmarshal([]byte(other), &others); err != nil {
			t.Fatal(err)
		}
		body := withWas(t, cardBody(c.machine, "eth7", list("192.0.2.30/24"), nil, false),
			cardText{list(), list(), others.DHCP})
		taken(t, body)
		c.ownNow(base + "      - interface: eth7\n        addresses: [192.0.2.31/24]\n")
		if now, want := refused(t, "eth7", body), `{"addresses":["192.0.2.31/24"],"dhcp":false,"gateways":[]}`; now != want {
			t.Errorf("now %s, want %s", now, want)
		}
	})
	c.t = t

	// A machine with no import base has no stored text to hold was against, so a write that names it is refused.
	t.Run("a machine with no import base", func(t *testing.T) {
		rec := c.do(c.api, machineCall(c.human("h-importer"), "k-machine-nobase-01234", c.cluster, "2c6b7d2f-3e4a-4f60-9b0c-1d2e3f4a5b6c"))
		nobase := decode[machineBody](t, rec, http.StatusCreated).ID
		c.t = t
		p := wantProblem(t, c.post(importer, withWas(t, cardBody(nobase, "eth0", list("192.0.2.30/24"), nil, false), seen)), http.StatusConflict, "conflict")
		if p["rule"] != "stale-base" || p["card"] != "eth0" || p["now"] != nil || c.rows() != 0 {
			t.Errorf("problem %v, %d rows", p, c.rows())
		}
	})
	c.t = t

	// A contract that this build cannot render has no text to hold was against: the write says that instead.
	t.Run("a contract that this build cannot render", func(t *testing.T) {
		c.t = t
		mustExec(t, c.db, `UPDATE cluster SET contract = 'v1.99' WHERE id = $1`, c.cluster)
		defer mustExec(t, c.db, `UPDATE cluster SET contract = $1 WHERE id = $2`, builtContract(t), c.cluster)
		p := wantProblem(t, c.post(importer, withWas(t, typed, seen)), http.StatusUnprocessableEntity, "validation-failed")
		if p["rule"] != "contract" || c.rows() != 0 {
			t.Errorf("problem %v, %d rows", p, c.rows())
		}
	})
	c.t = t

	c.ownNow(base)
	other := cardText{list("203.0.113.1/24"), list(), true}
	// Only a caller who reads the own text is told anything of the card.
	if p := wantProblem(t, c.post(author, withWas(t, typed, other)), http.StatusForbidden, "forbidden"); p["rule"] != "own-text" || p["now"] != nil {
		t.Errorf("a caller who does not pass: %v", p)
	}
	for name, body := range map[string]string{
		"an address that is none": withWas(t, typed, map[string]any{"addresses": []string{"x"}, "dhcp": false}),
		"a gateway that is none":  withWas(t, typed, map[string]any{"addresses": []string{}, "gateways": []string{"x"}, "dhcp": false}),
		"no addresses":            withWas(t, typed, map[string]any{"dhcp": false}),
		"no dhcp":                 withWas(t, typed, map[string]any{"addresses": []string{}}),
		"no card":                 withWas(t, set(c.machine, "", "/machine/env/BW_X", "v"), seen),
	} {
		if p := wantProblem(t, c.post(importer, body), http.StatusBadRequest, "invalid-request"); c.rows() != 0 {
			t.Errorf("%s: %v, %d rows", name, p, c.rows())
		}
	}
	// Where a change waits, the row's revision says what was seen, whatever was says.
	row := decode[map[string]any](t, c.post(importer, typed), http.StatusCreated)
	p := wantProblem(t, c.post(importer, withWas(t, typed, seen)), http.StatusConflict, "conflict")
	if p["rule"] != "stale-base" || p["change"] != row["id"] || p["card"] != nil || p["now"] != nil {
		t.Errorf("a row that waits: %v", p)
	}
	rev := row["revision"].(float64)
	decode[map[string]any](t, c.post(importer, withWas(t, cardBody(c.machine, "eth0", list("192.0.2.12/24"), nil, false, rev), other)), http.StatusOK)
}

// §3.1.2: a card has addressNote where the write takes what was read and refuses one address more, and
// only there; it names the fragment that gives the card an address.
func TestCardsOfAnotherAddress(t *testing.T) {
	contract := builtContract(t)
	const plain = "version: v1alpha1\nmachine:\n  env:\n    BW_X: a\n"
	const worker = "version: v1alpha1\nmachine:\n  type: worker\n"
	const link = "---\napiVersion: v1alpha1\nkind: LinkConfig\nname: eth0\n"
	const name = "      - interface: eth0\n"
	const named = "This card cannot be given another address here: the fragment links gives its addresses. " +
		"Change them in that fragment."
	for x, c := range map[string]struct{ own, library, note string }{
		"the machine\u0027s own": {worker + link + "addresses: [{address: 192.0.2.10/24}]\n", plain, ""},
		"a shared document":      {worker, worker + link + "addresses: [{address: 198.51.100.5/24}]\n", named},
		"both":                   {worker + link + "addresses: [{address: 192.0.2.10/24}]\n", worker + link + "addresses: [{address: 198.51.100.5/24}]\n", ""}, // unchangeable as a whole
		"a shared gateway only":  {worker + link + "addresses: [{address: 192.0.2.10/24}]\n", worker + link + "routes: [{gateway: 192.0.2.254}]\n", ""},
		"the probed address":     {worker + link + "addresses: [{address: 192.0.2.1/24}]\n", plain, ""},
		"a shared list":          {wasHead + name + "        mtu: 9000\n", wasHead + name + "        addresses: [198.51.100.5/24]\n", ""},
	} {
		own, ok1 := cardsStored(c.own)
		library, ok2 := cardsStored(c.library)
		if !ok1 || !ok2 {
			t.Fatalf("%s: not stored", x)
		}
		k := checkOf(own, library)
		k.texts[1].name = "links"
		cards, _ := cardsOf(k, contract, nil, nil, false)
		i := slices.IndexFunc(cards, func(c configurationCard) bool { return c.Name == "eth0" })
		if i < 0 || cards[i].Addresses == nil {
			t.Fatalf("%s: %+v", x, cards)
		}
		card := cards[i]
		if card.AddressNote != c.note {
			t.Errorf("%s: note %q, want %q; unchangeable %q", x, card.AddressNote, c.note, card.Unchangeable)
		}
		if card.Unchangeable != "" {
			continue
		}
		more := cardText{append(slices.Clone(*card.Addresses), "203.0.113.9/24"), *card.Gateways, *card.DHCP}
		if why := decided(own, library, "eth0", contract, more); (why != "") != (card.AddressNote != "") {
			t.Errorf("%s: note %q, the write of one address more %q", x, card.AddressNote, why)
		}
		other := cardText{list("203.0.113.9/24"), *card.Gateways, *card.DHCP}
		if why := decided(own, library, "eth0", contract, other); card.AddressNote != "" && why == "" {
			t.Errorf("%s: note %q, and another address in its place is taken", x, card.AddressNote)
		}
	}
}
