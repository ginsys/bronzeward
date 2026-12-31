package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
)

// The address of one network card as one change (persistence-api.md §3.7). Every address is one of the
// documentation ranges (RFC 5737, RFC 3849).

// cardOwn is a machine's own text in the old form, with a card of each kind that cannot be changed.
func cardOwn() *seededBase {
	return &seededBase{document: "version: v1alpha1\nmachine:\n  type: worker\n  env:\n    BW_X: a\n  network:\n    interfaces:\n" +
		"      - interface: eth0\n        mtu: 9000\n        dhcp: true\n" +
		"      - interface: wg0\n        wireguard:\n          privateKey: !bwref registry/pass\n" +
		"      - interface: eth3\n        routes:\n          - network: 198.51.100.0/24\n            gateway: !bwref registry/pass\n" +
		"      - interface: eth9\n        ignore: true\n",
		embedded: "[]", references: []string{"registry/pass"}}
}

// cardBody types the address of a card at place; a nil member is left out.
func cardBody(place, card string, addresses, gateways []string, dhcp any, base ...float64) string {
	b := map[string]any{"act": "set", "card": card}
	if addresses != nil {
		b["addresses"] = addresses
	}
	if gateways != nil {
		b["gateways"] = gateways
	}
	if dhcp != nil {
		b["dhcp"] = dhcp
	}
	return changeAt(place, b, base...)
}

func list(s ...string) []string { return append([]string{}, s...) }

// §3.7: the card is one row, listed with what was typed for a caller who may read it, replaced by a
// second write of the same card, and taken away by Undo. The act holds no address.
func TestChangeCard(t *testing.T) {
	c := newChangeEnv(t, cardOwn())
	c.imported("document", "h-importer")
	importer, author := c.human("h-importer"), c.human("h-author")
	// show logs a request and its answer on synthetic data.
	show := func(token, body string, status int) map[string]any {
		t.Helper()
		rec := c.post(token, body)
		t.Logf("POST changes %s\n  -> %d %s", body, rec.Code, strings.TrimSpace(rec.Body.String()))
		if status >= 400 {
			return wantProblem(t, rec, status, "conflict")
		}
		return decode[map[string]any](t, rec, status)
	}
	typed := cardBody(c.machine, "eth0", list("192.0.2.10/24"), list("192.0.2.1"), false)
	row := show(importer, typed, 201)
	got, err := json.Marshal([]any{row["card"], row["addresses"], row["gateways"], row["dhcp"], row["act"], row["place"]})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `["eth0",["192.0.2.10/24"],["192.0.2.1"],false,"set","machine"]` || row["value"] != nil || row["document"] != nil || row["pointer"] != nil {
		t.Fatalf("row %s %v", got, row)
	}
	if l := c.list(importer, ""); len(l) != 1 || fmt.Sprint(l[0]["addresses"]) != "[192.0.2.10/24]" || l[0]["value"] != nil {
		t.Errorf("list %v", l)
	}
	for name, token := range map[string]string{"another author": author, "a service": c.robot, "a viewer": c.human("h-viewer")} {
		l := c.list(token, "")
		if len(l) != 1 || l[0]["card"] != "eth0" {
			t.Fatalf("%s: list %v", name, l)
		}
		for _, m := range []string{"addresses", "gateways", "dhcp", "value"} {
			if _, ok := l[0][m]; ok {
				t.Errorf("%s: the list gives %s", name, m)
			}
		}
	}

	rev := row["revision"].(float64)
	if p := show(importer, typed, 409); p["rule"] != "stale-base" || p["change"] != row["id"] {
		t.Errorf("stale %v", p)
	}
	again := show(importer, cardBody(c.machine, "eth0", list(), nil, true, rev), 200)
	if again["id"] != row["id"] || again["dhcp"] != true || fmt.Sprint(again["addresses"], again["gateways"]) != "[] []" {
		t.Errorf("replaced %v", again)
	}
	// Another card is another row.
	other := show(importer, cardBody(c.machine, "wg0", list("2001:db8::10/64"), list("2001:db8::1"), false), 201)
	if other["id"] == row["id"] || c.rows() != 2 {
		t.Errorf("two cards: %v", other)
	}

	rec := c.do(c.api, call{method: "GET", path: prefix + "/acts?limit=500", token: c.human("h-viewer")})
	acts := decode[listPage[map[string]any]](t, rec, 200).Items
	act, err := json.Marshal(acts[len(acts)-1]["change"])
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf(`{"act":"set","card":"wg0","machine":%q,"place":"machine"}`, c.machine); string(act) != want {
		t.Errorf("act %s, want %s", act, want)
	}
	if strings.Contains(rec.Body.String(), "2001:db8") || strings.Contains(rec.Body.String(), "192.0.2.") {
		t.Errorf("an act holds an address: %s", rec.Body)
	}

	if rec := c.undo(importer, row["id"].(string), again["revision"].(float64)); rec.Code != 204 || c.rows() != 1 {
		t.Errorf("undo: %d %s", rec.Code, rec.Body)
	}
}

// §3.7 "Rules for typed values", each refused value beside an accepted one, and the other refusals of a
// card. A refused write leaves nothing, also where one address of two is bad.
func TestChangeCardRefusals(t *testing.T) {
	c := newChangeEnv(t, cardOwn())
	c.imported("document", "h-importer")
	importer, author := c.human("h-importer"), c.human("h-author")
	logged := map[string]bool{}
	refused := func(name, token, body string, status int, code, rule string) map[string]any {
		t.Helper()
		rec := c.post(token, body)
		if !logged[rule] {
			logged[rule] = true
			t.Logf("POST changes %s\n  -> %d %s", body, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
		p := wantProblem(t, rec, status, code)
		if rule != "" && p["rule"] != rule {
			t.Errorf("%s: %v, want rule %s", name, p, rule)
		}
		if c.rows() != 0 {
			t.Fatalf("%s: a refused write left a row", name)
		}
		return p
	}
	accepted := func(name, body string) {
		t.Helper()
		rec := c.post(importer, body)
		if rec.Code != 201 {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
			return
		}
		row := decode[map[string]any](t, rec, 201)
		if rec := c.undo(importer, row["id"].(string), row["revision"].(float64)); rec.Code != 204 {
			t.Fatalf("%s: undo %d %s", name, rec.Code, rec.Body)
		}
	}
	at := func(address string, gateways ...string) string {
		return cardBody(c.machine, "eth0", list(address), list(gateways...), false)
	}

	for _, tc := range []struct{ rule, message, refused, accepted string }{
		{"network-address", "This is the address of the network itself.", "192.0.2.0/24", "192.0.2.1/24"},
		{"network-address", "", "192.0.2.8/30", "192.0.2.9/30"},
		{"network-address", "", "2001:db8::/64", "2001:db8::1/64"},
		{"network-address", "", "2001:db8::4/126", "2001:db8::5/126"},
		{"broadcast-address", "This is the broadcast address of the network.", "192.0.2.255/24", "192.0.2.254/24"},
		{"broadcast-address", "", "192.0.2.11/30", "192.0.2.10/30"},
		{"loopback-address", "A loopback address stays inside the machine.", "127.0.0.1/8", "192.0.2.8/31"},
		{"loopback-address", "", "::1/128", "2001:db8::/128"},
		{"not-decodable", "", "192.0.2.10", "192.0.2.10/32"},
		{"not-decodable", "", "0.0.0.0/24", "192.0.2.9/31"},
		{"not-decodable", "", "::/128", "2001:db8::/127"},
		{"not-decodable", "", "not-an-address", "2001:db8::ffff:ffff:ffff:ffff/64"},
		{"not-decodable", "", "::ffff:192.0.2.10/120", "198.51.100.10/24"},
		{"not-decodable", "", "fe80::1%eth0/64", "203.0.113.10/24"},
	} {
		p := refused(tc.refused, importer, at(tc.refused), 422, "validation-failed", tc.rule)
		if tc.message != "" && p["detail"] != tc.message {
			t.Errorf("%s: %v", tc.refused, p)
		}
		accepted(tc.accepted, at(tc.accepted))
	}
	p := refused("one bad address of two", importer, cardBody(c.machine, "eth0", list("192.0.2.10/24", "192.0.2.0/24"), nil, false),
		422, "validation-failed", "network-address")
	if p["path"] != "/addresses/1" {
		t.Errorf("path %v", p)
	}

	for _, gateway := range []string{"127.0.0.1", "::1"} {
		refused("gateway "+gateway, importer, at("192.0.2.10/24", gateway), 422, "validation-failed", "loopback-address")
	}
	for _, gateway := range []string{"192.0.2.1/24", "0.0.0.0", "gw"} {
		refused("gateway "+gateway, importer, at("192.0.2.10/24", gateway), 422, "validation-failed", "not-decodable")
	}
	accepted("a gateway of each family", cardBody(c.machine, "eth0", list("192.0.2.10/24"), list("192.0.2.1", "2001:db8::1"), false))
	refused("two IPv4 gateways", importer, at("192.0.2.10/24", "192.0.2.1", "192.0.2.2"), 422, "validation-failed", "gateway-twice")
	none := func(dhcp bool, addresses ...string) string {
		return cardBody(c.machine, "eth0", list(addresses...), list("192.0.2.1"), dhcp)
	}
	p = refused("a gateway and no address", importer, none(false), 422, "validation-failed", "gateway-without-address")
	if p["detail"] != "This card has no IPv4 address for that gateway." {
		t.Errorf("%v", p)
	}
	refused("an IPv4 gateway and an IPv6 address", importer, none(false, "2001:db8::10/64"), 422, "validation-failed", "gateway-without-address")
	accepted("a gateway with DHCP", none(true))
	accepted("no address and no DHCP", cardBody(c.machine, "eth0", list(), nil, false))

	refused("an ignored card", importer, cardBody(c.machine, "eth9", list("192.0.2.10/24"), nil, false), 422, "validation-failed", "not-built")
	accepted("a card that no entry names", cardBody(c.machine, "eth7", list("192.0.2.10/24"), nil, false))
	refused("a key in what the change writes", importer, cardBody(c.machine, "eth3", list("192.0.2.10/24"), nil, false),
		422, "validation-failed", "secret-not-here")
	accepted("a key elsewhere in the card", cardBody(c.machine, "wg0", list("192.0.2.10/24"), nil, false))

	refused("another author", author, at("192.0.2.10/24"), 403, "forbidden", "own-text")
	refused("a service", c.robot, at("192.0.2.10/24"), 403, "forbidden", "own-text")
	refused("an unknown machine", importer, cardBody(id.New(id.Machine), "eth0", list("192.0.2.10/24"), nil, false), 404, "not-found", "")
	p = refused("a fixed address at all", importer, cardBody("all", "eth0", list("192.0.2.10/24"), nil, false),
		422, "validation-failed", "card-one-machine")
	if p["detail"] != "A fixed card address is for one machine at a time." {
		t.Errorf("%v", p)
	}
	refused("a gateway at the workers", importer, cardBody("worker", "eth0", list(), list("192.0.2.1"), true), 422, "validation-failed", "card-one-machine")
	refused("DHCP alone at a place", importer, cardBody("all", "eth0", list(), nil, true), 422, "validation-failed", "not-built")
	for _, act := range []string{"unset", "leave-out"} {
		refused(act+" of a card", importer, changeAt(c.machine, map[string]any{"act": act, "card": "eth0"}), 422, "validation-failed", "not-built")
	}

	// The size is said before what the act refuses.
	long := list(slices.Repeat([]string{"192.0.2.10/24"}, 5000)...)
	refused("unset of a long list", importer, changeAt(c.machine, map[string]any{"act": "unset", "card": "eth0", "addresses": long}),
		422, "validation-failed", "too-long")

	with := func(more string) string {
		return fmt.Sprintf(`{"machine":%q,"act":"set",%s}`, c.machine, more)
	}
	for name, body := range map[string]string{
		"no dhcp":                cardBody(c.machine, "eth0", list("192.0.2.10/24"), nil, nil),
		"no addresses":           cardBody(c.machine, "eth0", nil, nil, true),
		"a card and a document":  with(`"card":"eth0","addresses":[],"dhcp":true,"document":"LinkConfig/eth0"`),
		"a card and a pointer":   with(`"card":"eth0","addresses":[],"dhcp":true,"pointer":"/machine/env/A"`),
		"a card and a value":     with(`"card":"eth0","addresses":[],"dhcp":true,"value":"x"`),
		"an empty document":      with(`"card":"eth0","addresses":[],"dhcp":true,"document":""`),
		"gateways that are null": with(`"card":"eth0","addresses":[],"dhcp":true,"gateways":null`),
		"an empty card":          with(`"card":"","addresses":[],"dhcp":true`),
		"a card with a slash":    with(`"card":"a/b","addresses":[],"dhcp":true`),
		"a card with a space":    with(`"card":"a b","addresses":[],"dhcp":true`),
		"addresses and no card":  with(`"document":"","pointer":"/machine/env/A","value":"x","addresses":[]`),
		"dhcp and no card":       with(`"document":"","pointer":"/machine/env/A","value":"x","dhcp":false`),
		"a gateway and no card":  with(`"document":"","pointer":"/machine/env/A","value":"x","gateways":[]`),
	} {
		refused(name, importer, body, 400, "invalid-request", "")
	}
}

// §3.7: the check of a card write reads a control plane, whose CA keys are references, as it reads a
// worker.
func TestChangeCardWithSecretKeys(t *testing.T) {
	const version = "version: v1alpha1\nmachine:\n  type: "
	for role, base := range map[string]*seededBase{
		"worker": {document: version + "worker\n", embedded: "[]", references: []string{}},
		"controlplane": {document: version + "controlplane\n  ca:\n    key: !bwref lab/machine-ca\ncluster:\n  ca:\n    key: !bwref lab/cluster-ca\n",
			embedded: "[]", references: []string{"lab/machine-ca", "lab/cluster-ca"}},
	} {
		t.Run(role, func(t *testing.T) {
			c := newChangeEnv(t, base)
			c.imported("document", "h-importer")
			// The other card's routes come from a fragment, so writing eth1 would move them behind its own.
			c.attach("cards", "version: v1alpha1\nmachine:\n  env:\n    BW_PASS: !bwref frag\n---\n"+
				link("eth0", "routes: [{gateway: 198.51.100.1}]\n")+"---\n"+link("eth1", "routes: [{gateway: 192.0.2.1}]\n"), "frag")
			rec := c.post(c.human("h-importer"), cardBody(c.machine, "eth1", list("192.0.2.10/24"), list("192.0.2.1"), false))
			t.Logf("POST changes\n  -> %d %s", rec.Code, rec.Body)
			if p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed"); p["detail"] != cardNotKept || c.rows() != 0 {
				t.Errorf("%v, %d rows", p, c.rows())
			}
		})
	}
}

// A library item that gives the card more than plain addresses and a plain gateway: the write is refused
// and says so.
func TestChangeCardOverLibraryRoutes(t *testing.T) {
	c := newChangeEnv(t, &seededBase{document: "version: v1alpha1\nmachine:\n  type: worker\n", embedded: "[]", references: []string{}})
	c.imported("document", "h-importer")
	c.attach("routes", "version: v1alpha1\nmachine:\n  env:\n    BW_PASS: !bwref frag\n---\napiVersion: v1alpha1\nkind: LinkConfig\n"+
		"name: eth0\nroutes:\n  - gateway: 192.0.2.1\n  - destination: 10.0.0.0/8\n    gateway: 192.0.2.254\n", "frag")
	body := cardBody(c.machine, "eth0", list("192.0.2.10/24"), list("192.0.2.1"), false)
	rec := c.post(c.human("h-importer"), body)
	t.Logf("POST changes %s\n  -> %d %s", body, rec.Code, rec.Body)
	p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed")
	if p["rule"] != "not-built" || !strings.Contains(fmt.Sprint(p["detail"]), "plain addresses") || c.rows() != 0 {
		t.Errorf("%v, %d rows", p, c.rows())
	}
}

// §3.7: a default route whose destination is of one address family and whose gateway is of the other cannot
// be stated in a card's row, which would write it back as another route. The read and the write refuse it.
func TestChangeCardOverMixedRoute(t *testing.T) {
	const worker = "version: v1alpha1\nmachine:\n  type: worker\n"
	const addresses = "[192.0.2.10/24, \"2001:db8::10/64\"]"
	for _, route := range []struct{ destination, gateway string }{{"::/0", "192.0.2.1"}, {"0.0.0.0/0", "2001:db8::1"}} {
		for form, own := range map[string]string{
			"old list": worker + "  network:\n    interfaces:\n      - interface: eth0\n        addresses: " + addresses +
				"\n        routes:\n          - network: \"" + route.destination + "\"\n            gateway: \"" + route.gateway +
				"\"\n            metric: 42\n",
			"documents": worker + "---\napiVersion: v1alpha1\nkind: LinkConfig\nname: eth0\naddresses:\n  - address: 192.0.2.10/24\n" +
				"  - address: \"2001:db8::10/64\"\nroutes:\n  - destination: \"" + route.destination + "\"\n    gateway: \"" +
				route.gateway + "\"\n    metric: 42\n",
		} {
			t.Run(form+" "+route.destination, func(t *testing.T) {
				c := newChangeEnv(t, &seededBase{document: own, embedded: "[]", references: []string{}})
				c.imported("document", "h-importer")
				importer := c.human("h-importer")
				if cards, _ := c.cardsRead(importer); !strings.Contains(cards, `"unchangeable":"`+cardNotKept+`"`) {
					t.Errorf("cards %s", cards)
				}
				rec := c.post(importer, cardBody(c.machine, "eth0", list("192.0.2.10/24", "2001:db8::10/64"), list(route.gateway), false))
				if rec.Code != http.StatusUnprocessableEntity {
					t.Fatalf("%d %s", rec.Code, rec.Body)
				}
				if p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed"); p["detail"] != cardNotKept || c.rows() != 0 {
					t.Errorf("%v, %d rows", p, c.rows())
				}
			})
		}
	}
}

// §3.7 "Secrets": what a waiting attach brings for a card counts also where it states the card as a VLAN
// inside another card's entry, and where a second name of it stands in another text than the reference.
func TestChangeCardReferenceByAnotherWay(t *testing.T) {
	const head = "version: v1alpha1\nmachine:\n  env:\n    BW_PASS: !bwref frag\n"
	c := newChangeEnv(t, &seededBase{document: "version: v1alpha1\nmachine:\n  type: worker\n", embedded: "[]", references: []string{}})
	c.imported("document", "h-importer")
	importer := c.human("h-importer")
	c.attach("named", head+"---\napiVersion: v1alpha1\nkind: LinkConfig\nname: net0\naddresses:\n  - address: !bwref frag\n", "frag")
	refused := func(card string) {
		t.Helper()
		rec := c.post(importer, cardBody(c.machine, card, list("192.0.2.10/24"), nil, false))
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: %d %s", card, rec.Code, rec.Body)
		}
		if p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed"); p["rule"] != "secret-not-here" {
			t.Errorf("%s: %v", card, p)
		}
	}
	c.waitingFragment(importer, "vlan", "version: v1alpha1\nmachine:\n  network:\n    interfaces:\n      - interface: eth0\n        vlans:\n"+
		"          - vlanId: 10\n            addresses: [!bwref uplink]\n")
	refused("eth0.10")
	c.waitingFragment(importer, "tagged", "version: v1alpha1\nmachine:\n  network:\n    interfaces:\n      - interface: eth5\n"+
		"        addresses: !!null [!bwref uplink]\n")
	refused("eth5")
	c.waitingFragment(importer, "second", "version: v1alpha1\nmachine:\n  env:\n    BW_KEY: !bwref uplink\n"+
		"---\napiVersion: v1alpha1\nkind: LinkAliasConfig\nname: net0\nselector:\n  match: link.permanent_addr != ''\n")
	refused("eth7")
}

// waitingFragment attaches, as a change that waits, a fragment that holds text and the reference uplink.
func (c *changeEnv) waitingFragment(token, name, text string) {
	t := c.t
	t.Helper()
	frv := id.New(id.FragmentRevision)
	tx, err := c.db.Begin() // a revision takes its references only before it commits
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, tx, `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at)
		VALUES ($1, $2, $3, 'site', $4, $5, '[]', now())`, frv, c.cluster, name, text, c.seed)
	mustExec(t, tx, `INSERT INTO fragment_reference (revision, name, kind, version, generation) VALUES ($1, 'uplink', 'string', 1, $2)`,
		frv, "gen/"+c.cluster+"/"+id.New(id.Ingestion)+"/v")
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	decode[map[string]any](t, c.post(token, attach(c.machine, libItem{c.fragmentHead(name, "site", frv, 1), frv})), http.StatusCreated)
}

// §3.1.2: otherCards is asked with a name that stands in no text, a waiting one included.
func TestConfigurationCardsNewCardName(t *testing.T) {
	c := newChangeEnv(t, cardOwn())
	c.imported("document", "h-importer")
	importer := c.human("h-importer")
	c.waitingFragment(importer, "pair", "apiVersion: v1alpha1\nkind: VethConfig\nname: veth0\npeer:\n  name: bw-new\n"+
		"  addresses:\n    - address: !bwref uplink\n")
	if _, other := c.cardsRead(importer); other != `{"dhcp":true}` {
		t.Errorf("other cards %s", other)
	}
}

// §3.7 "Secrets" comes before a stored text that cannot be read.
func TestChangeCardOverDeepText(t *testing.T) {
	c := newChangeEnv(t, cardOwn())
	c.imported("document", "h-importer")
	c.attach("deep", "version: v1alpha1\nmachine:\n  env:\n    BW_PASS: !bwref frag\n    BW_DEEP: "+
		strings.Repeat("[", 300)+strings.Repeat("]", 300)+"\n", "frag")
	importer := c.human("h-importer")
	// The card that Talos leaves alone is refused as such before both.
	for card, rule := range map[string]string{"eth9": "not-built", "eth3": "secret-not-here", "eth0": "text-too-deep"} {
		rec := c.post(importer, cardBody(c.machine, card, list("192.0.2.10/24"), nil, false))
		t.Logf("POST changes, card %s -> %d %s", card, rec.Code, rec.Body)
		if p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed"); p["rule"] != rule {
			t.Errorf("card %s: %v, want rule %s", card, p, rule)
		}
	}
}

// §3.7 "overlaps": a setting row that holds the old list and a card of the machine do not stand
// together, in either order.
func TestChangeCardOverlaps(t *testing.T) {
	// No reference stands in this list: one would refuse the write of the block around it.
	c := newChangeEnv(t, &seededBase{document: "version: v1alpha1\nmachine:\n  type: worker\n  network:\n    interfaces:\n" +
		"      - interface: eth0\n        dhcp: true\n", embedded: "[]", references: []string{}})
	c.imported("document", "h-importer")
	importer := c.human("h-importer")
	block := set(c.machine, "", "/machine/network", "{}")
	typed := cardBody(c.machine, "eth0", list("192.0.2.10/24"), nil, false)
	for _, order := range [][]string{{block, typed}, {typed, block}} {
		first := decode[map[string]any](t, c.post(importer, order[0]), 201)
		p := wantProblem(t, c.post(importer, order[1]), 409, "conflict")
		if p["rule"] != "overlaps" || p["change"] != first["id"] {
			t.Errorf("%v", p)
		}
		if rec := c.undo(importer, first["id"].(string), first["revision"].(float64)); rec.Code != 204 {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
	}
}

// cardRow stores a card's row at the machine, as the write stores it or as an older rule once did.
func (e comparisonEnv) cardRow(card, text string) string {
	e.t.Helper()
	change := id.New(id.Change)
	e.human("h-author")
	mustExec(e.t, e.db, `INSERT INTO waiting_change (id, cluster, act, place, machine, card, text, author, at, revision)
		VALUES ($1, $2, 'set', 'machine', $3, $4, $5, $6, now(),
		(SELECT coalesce(max(revision), 0) + 1 FROM waiting_change WHERE cluster = $2))`,
		change, e.cluster, e.machine, card, text, e.principalOf("h-author"))
	return change
}

// §3.7 "The comparison": a card change on a machine that states the card in the old list, in the newer
// documents, or nowhere, and a stored row that no longer fits.
func TestComparisonCard(t *testing.T) {
	const (
		typed   = `{"addresses":["192.0.2.10/24"],"gateways":["192.0.2.1"],"dhcp":false}`
		oldList = "version: v1alpha1\nmachine:\n  network:\n    interfaces:\n      - interface: eth0\n        mtu: 9000\n        dhcp: true\n"
		list    = " /machine/network/interfaces"
	)
	imported := func(extra string) string { return importedText(t, generatedConfig(t, "1.37.1"), extra) }
	documents := yamlDoc("LinkConfig", "name: eth0\nmtu: 9000\n") + "---\n" + yamlDoc("DHCPv4Config", "name: eth0\n")
	for name, c := range map[string]struct {
		own, fragment string
		row           string
		changed       []string
		blocked       string // part of the one reason for "Cannot be saved", "" for none
	}{
		"old list":  {oldList, comparisonFragment(), typed, []string{list}, ""},
		"documents": {documents, comparisonFragment(), typed, []string{"DHCPv4Config/eth0 ", "LinkConfig/eth0 /addresses", "LinkConfig/eth0 /routes"}, ""},
		"DHCP on in documents": {yamlDoc("LinkConfig", "name: eth0\nmtu: 9000\n"), comparisonFragment(),
			`{"addresses":[],"gateways":[],"dhcp":true}`, []string{"DHCPv4Config/eth0 "}, ""},
		"a library's address and gateway typed away": {documents, comparisonFragment() + "---\n" +
			yamlDoc("LinkConfig", "name: eth0\naddresses:\n  - address: 192.0.2.5/24\nroutes:\n  - gateway: 192.0.2.1\n"),
			`{"addresses":[],"gateways":[],"dhcp":true}`, []string{"LinkConfig/eth0 /addresses", "LinkConfig/eth0 /routes"}, ""},
		"neither": {"version: v1alpha1\nmachine:\n  env: {A: a}\n", comparisonFragment(), typed, []string{list}, ""},
		"a library list for another card": {"version: v1alpha1\nmachine:\n  env: {A: a}\n",
			"version: v1alpha1\nmachine:\n  network:\n    interfaces:\n      - interface: eth1\n        dhcp: true\n", typed, nil, "lists this machine's network cards"},
		"an address that the rules refuse": {oldList, comparisonFragment(), `{"addresses":["192.0.2.0/24"],"gateways":[],"dhcp":false}`, nil,
			"card eth0: this change does not fit"},
		"a text that is no card change": {oldList, comparisonFragment(), `{"addresses":"x"}`, nil, "card eth0: this change does not fit"},
		"a row without its DHCP choice": {oldList, comparisonFragment(), `{"addresses":[],"gateways":[]}`, nil, "card eth0: this change does not fit"},
		"a row with more after it":      {oldList, comparisonFragment(), `{"addresses":[],"gateways":[],"dhcp":false}{}`, nil, "card eth0: this change does not fit"},
		"a row with a member twice":     {oldList, comparisonFragment(), `{"addresses":[],"gateways":[],"dhcp":true,"dhcp":false}`, nil, "card eth0: this change does not fit"},
		"a row that is null":            {oldList, comparisonFragment(), `null`, nil, "card eth0: this change does not fit"},
		"a card that cannot be changed": {"version: v1alpha1\nmachine:\n  network:\n    interfaces:\n      - deviceSelector:\n          driver: virtio\n        dhcp: true\n",
			comparisonFragment(), typed, nil, "chooses a card by its hardware"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newComparisonEnv(t, imported(c.own), c.fragment, "")
			change := e.cardRow("eth0", c.row)
			raw, b := e.compare(e.human("h-importer"))
			t.Logf("GET comparison -> %s", raw)
			if c.blocked == "" {
				if b.Compared == nil || !*b.Compared || len(b.Blocked) != 0 {
					t.Fatalf("%s", raw)
				}
			} else if len(b.Blocked) != 1 || !strings.Contains(b.Blocked[0].Message, c.blocked) || strings.Contains(b.Blocked[0].Message, "192.0.2.") {
				t.Fatalf("%s", raw)
			}
			if c.changed == nil {
				return
			}
			got := b.changed()
			slices.Sort(got)
			if !slices.Equal(got, c.changed) {
				t.Errorf("changed %q, want %q\n%s", got, c.changed, raw)
			}
			for _, s := range b.Settings {
				if s.Changed != nil && *s.Changed && !slices.Equal(s.Changes, []string{change}) {
					t.Errorf("%s %s names %v", s.Document, s.Pointer, s.Changes)
				}
				if s.Changed != nil && !*s.Changed && s.Pointer == "/mtu" && len(s.Changes) != 0 {
					t.Errorf("a setting that the change leaves names it: %v", s)
				}
			}
		})
	}
	// An import base is kept as written, so a zero metric can stand in it, which Talos leaves out of
	// what it composes. The document that goes with DHCP off is then named all the same.
	t.Run("DHCP off where its document says only a zero metric", func(t *testing.T) {
		own := imported(yamlDoc("LinkConfig", "name: eth0\nmtu: 9000\n")) + "---\n" +
			yamlDoc("DHCPv4Config", "name: eth0\nrouteMetric: 0\n")
		e := newComparisonEnv(t, own, comparisonFragment(), "")
		e.cardRow("eth0", `{"addresses":[],"gateways":[],"dhcp":false}`)
		raw, b := e.compare(e.human("h-importer"))
		if got := b.changed(); !slices.Contains(got, "DHCPv4Config/eth0 ") {
			t.Errorf("changed %q\n%s", got, raw)
		}
	})
}

// A card's row stands at one machine: one at a wider place does not fit.
func TestComparisonCardAtAPlace(t *testing.T) {
	e := newComparisonEnv(t, comparisonImport(t, "a"), comparisonFragment(), "")
	change := e.cardRow("eth0", `{"addresses":[],"gateways":[],"dhcp":true}`)
	mustExec(t, e.db, `UPDATE waiting_change SET place = 'all', machine = NULL WHERE id = $1`, change)
	raw, b := e.compare(e.human("h-importer"))
	if len(b.Blocked) != 1 || !strings.Contains(b.Blocked[0].Message, "card eth0: this change does not fit") {
		t.Errorf("%s", raw)
	}
}

// A caller who may not read the machine's own text learns that a change waits, and no address.
func TestComparisonCardWithheld(t *testing.T) {
	e := newComparisonEnv(t, comparisonImport(t, "a"), comparisonFragment(), "")
	change := e.cardRow("eth0", `{"addresses":["192.0.2.10/24"],"gateways":[],"dhcp":false}`)
	raw, b := e.compare(e.human("h-viewer"))
	if !b.Withheld || len(b.Changes) != 1 || b.Changes[0].ID != change || strings.Contains(raw, "192.0.2.") {
		t.Errorf("%s", raw)
	}
}
