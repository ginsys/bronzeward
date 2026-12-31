package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
)

// The read of each network card (persistence-api.md §3.1.2). Every address is one of the documentation
// ranges (RFC 5737, RFC 3849).

// cardsRead is the two card members of the read of the machine, each as its JSON, "" where it is absent.
func (c *changeEnv) cardsRead(token string) (cards, other string) {
	t := c.t
	t.Helper()
	rec := c.do(c.api, call{method: "GET", path: prefix + "/clusters/" + c.cluster + "/configuration?cards=true&machine=" + c.machine, token: token})
	b := decode[map[string]json.RawMessage](t, rec, http.StatusOK)
	return string(b["cards"]), string(b["otherCards"])
}

// comparedSettings is the settings that the comparison of the machine gives as changed.
func (c *changeEnv) comparedSettings(token string) []string {
	t := c.t
	t.Helper()
	rec := c.do(c.api, call{method: "GET", path: prefix + "/clusters/" + c.cluster + "/changes/comparison?machine=" + c.machine, token: token})
	b := decode[comparisonBody](t, rec, http.StatusOK)
	var out []string
	for _, s := range b.Settings {
		if s.Changed != nil && *s.Changed {
			out = append(out, s.Document+s.Pointer)
		}
	}
	return out
}

// §3.1.2: each card that a stored text names, in the words that the write takes. A card that cannot be
// changed says so with the write's sentence; a reference is never shown.
func TestConfigurationCards(t *testing.T) {
	c := newChangeEnv(t, cardOwn())
	c.imported("document", "h-importer")
	importer := c.human("h-importer")

	cards, other := c.cardsRead(importer)
	want := `[{"name":"eth0","addresses":[],"gateways":[],"dhcp":true},` +
		`{"name":"eth3","unchangeable":"Passwords and keys cannot be typed here yet."},` +
		`{"name":"eth9","unchangeable":"This machine's configuration tells Talos to leave this card alone, so it cannot be changed here."},` +
		`{"name":"wg0","addresses":[],"gateways":[],"dhcp":false}]`
	if cards != want || other != `{"dhcp":true}` {
		t.Errorf("cards %s\nother %s", cards, other)
	}
	for name, token := range map[string]string{"another author": c.human("h-author"), "a service": c.robot, "a viewer": c.human("h-viewer")} {
		if cards, other := c.cardsRead(token); cards != "" || other != "" {
			t.Errorf("%s: cards %s, other %s", name, cards, other)
		}
	}
}

// §3.1.2: the cards are read only where they are asked for, and only then is a write composed for them.
func TestConfigurationCardsOnlyAsked(t *testing.T) {
	c := newChangeEnv(t, cardOwn())
	c.imported("document", "h-importer")
	importer := c.human("h-importer")
	var reads []int
	c.api = c.buildWith(deps{ing: &fakeIngester{latest: 1}}, options{cardsRead: func(n int) { reads = append(reads, n) }})
	get := func(query string) (int, map[string]json.RawMessage) {
		t.Helper()
		rec := c.do(c.api, call{method: "GET", path: prefix + "/clusters/" + c.cluster + "/configuration?" + query, token: importer})
		var body map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return rec.Code, body
	}
	_, plain := get("machine=" + c.machine)
	if plain["cards"] != nil || plain["otherCards"] != nil || len(reads) != 0 {
		t.Errorf("without cards=true: %s %s, reads %v", plain["cards"], plain["otherCards"], reads)
	}
	_, asked := get("cards=true&machine=" + c.machine)
	if asked["cards"] == nil || asked["otherCards"] == nil || len(reads) != 1 || reads[0] == 0 {
		t.Errorf("with cards=true: %s %s, reads %v", asked["cards"], asked["otherCards"], reads)
	}
	delete(asked, "cards")
	delete(asked, "otherCards")
	if a, b := marshalled(t, asked), marshalled(t, plain); a != b {
		t.Errorf("the rest of the answer:\n%s\n%s", a, b)
	}
	for _, query := range []string{"cards=false&machine=" + c.machine, "cards=&machine=" + c.machine,
		"cards=true&cards=true&machine=" + c.machine, "cards=true&place=all", "cards=true"} {
		if code, body := get(query); code != http.StatusBadRequest || string(body["type"]) != `"urn:bronzeward:problem:invalid-request"` {
			t.Errorf("%s: %d %s", query, code, body["type"])
		}
	}
}

func marshalled(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// §3.1.2: what is read of a card, written back, changes nothing; a card that reads as unchangeable is
// refused with the same sentence, and so is a new card where otherCards says so.
func TestConfigurationCardsWriteBack(t *testing.T) {
	const worker = "version: v1alpha1\nmachine:\n  type: worker\n"
	const cut = "---\napiVersion: v1alpha1\nkind: "
	list := func(entries string) string { return worker + "  network:\n    interfaces:\n" + entries }
	for name, own := range map[string]string{
		"old list": list("      - interface: eth0\n        mtu: 9000\n        addresses: [192.0.2.10/24, 192.0.2.11/32]\n" +
			"        routes:\n          - network: 0.0.0.0/0\n            gateway: 192.0.2.1\n            metric: 100\n" +
			"      - interface: eth1\n        dhcp: true\n        dhcpOptions:\n          routeMetric: 50\n"),
		"documents": worker + cut + "LinkConfig\nname: eth0\naddresses:\n  - address: 192.0.2.10/24\n  - address: 2001:db8::10/64\n" +
			"routes:\n  - gateway: 192.0.2.1\n    metric: 100\n  - gateway: 2001:db8::1\n" +
			cut + "DHCPv4Config\nname: eth1\nrouteMetric: 50\n",
		"a default route without a gateway": list("      - interface: eth0\n        addresses: [192.0.2.10/24]\n" +
			"        routes:\n          - network: 0.0.0.0/0\n"),
		"a card chosen by its hardware": list("      - interface: eth0\n        dhcp: true\n" +
			"      - deviceSelector:\n          busPath: \"00:1f\"\n        dhcp: true\n"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newChangeEnv(t, &seededBase{document: own, embedded: "[]"})
			c.imported("document", "h-importer")
			importer := c.human("h-importer")
			cards, other := c.cardsRead(importer)
			var read []configurationCard
			var others configurationOtherCards
			if err := json.Unmarshal([]byte(cards), &read); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(other), &others); err != nil {
				t.Fatal(err)
			}
			if len(read) == 0 {
				t.Fatal("no card")
			}
			// write types body and answers the sentence of its refusal, "" where it is taken; a taken row
			// goes again after it was compared.
			write := func(body string, compare bool) string {
				t.Helper()
				rec := c.post(importer, body)
				if rec.Code != http.StatusCreated {
					p := wantProblem(t, rec, http.StatusUnprocessableEntity, "validation-failed")
					detail, _ := p["detail"].(string)
					return detail
				}
				row := decode[map[string]any](t, rec, http.StatusCreated)
				if compare {
					if changed := c.comparedSettings(importer); len(changed) > 0 {
						t.Errorf("%s changes %v", body, changed)
					}
				}
				if rec := c.undo(importer, row["id"].(string), row["revision"].(float64)); rec.Code != http.StatusNoContent {
					t.Fatalf("undo %d %s", rec.Code, rec.Body)
				}
				return ""
			}
			for _, card := range read {
				if card.Unchangeable != "" {
					got := write(cardBody(c.machine, card.Name, []string{"192.0.2.20/24"}, nil, false), false)
					if got != card.Unchangeable {
						t.Errorf("%s: unchangeable %q, the write says %q", card.Name, card.Unchangeable, got)
					}
					continue
				}
				if got := write(cardBody(c.machine, card.Name, *card.Addresses, *card.Gateways, *card.DHCP), true); got != "" {
					t.Errorf("%s: what was read is refused: %s", card.Name, got)
				}
			}
			got := write(cardBody(c.machine, "eth7", []string{"192.0.2.20/24"}, nil, false), false)
			if got != others.Unchangeable {
				t.Errorf("a new card: the read says %q, the write %q", others.Unchangeable, got)
			}
		})
	}
}

// §3.1.2: while a change that waits holds the list of cards, every card says what its write answers.
func TestConfigurationCardsBehindAWaitingList(t *testing.T) {
	c := newChangeEnv(t, &seededBase{document: "version: v1alpha1\nmachine:\n  type: worker\n  network:\n    interfaces:\n" +
		"      - interface: eth0\n        dhcp: true\n", embedded: "[]", references: []string{}})
	c.imported("document", "h-importer")
	importer := c.human("h-importer")
	decode[map[string]any](t, c.post(importer, set(c.machine, "", "/machine/network", "{}")), http.StatusCreated)
	p := wantProblem(t, c.post(importer, cardBody(c.machine, "eth0", list("192.0.2.10/24"), nil, false)), http.StatusConflict, "conflict")

	cards, other := c.cardsRead(importer)
	var read []configurationCard
	var others configurationOtherCards
	if err := errors.Join(json.Unmarshal([]byte(cards), &read), json.Unmarshal([]byte(other), &others)); err != nil {
		t.Fatal(err)
	}
	if len(read) != 1 || read[0].Unchangeable != p["detail"] || others.Unchangeable != p["detail"] {
		t.Errorf("the write says %q; cards %s, other %s", p["detail"], cards, other)
	}
}

// §3.7: a reference that is known for a card is said before a text that cannot be read, whether the
// reference or that text waits.
func TestChangeCardReferenceBeforeBound(t *testing.T) {
	deep := "version: v1alpha1\nmachine:\n  env:\n    BW_DEEP: " + strings.Repeat("[", 300) + strings.Repeat("]", 300) + "\n"
	c := newChangeEnv(t, cardOwn())
	c.imported("document", "h-importer")
	importer := c.human("h-importer")
	frv := id.New(id.FragmentRevision)
	tx, err := c.db.Begin() // a revision takes its references only before it commits
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, tx, `INSERT INTO fragment_revision (id, cluster, name, layer, document, author, embedded, created_at)
		VALUES ($1, $2, 'uplink', 'site', $3, $4, '[]', now())`, frv, c.cluster,
		"version: v1alpha1\nmachine:\n  network:\n    interfaces:\n      - interface: eth0\n        addresses: [!bwref uplink]\n", c.seed)
	mustExec(t, tx, `INSERT INTO fragment_reference (revision, name, kind, version, generation) VALUES ($1, 'uplink', 'string', 1, $2)`,
		frv, "gen/"+c.cluster+"/"+id.New(id.Ingestion)+"/v")
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	decode[map[string]any](t, c.post(importer, attach(c.machine, libItem{c.fragmentHead("uplink", "site", frv, 1), frv})), http.StatusCreated)
	c.attach("deep", deep+"    BW_PASS: !bwref frag\n", "frag")
	for card, rule := range map[string]string{"eth0": "secret-not-here", "eth1": "text-too-deep"} {
		p := wantProblem(t, c.post(importer, cardBody(c.machine, card, list("192.0.2.10/24"), nil, false)),
			http.StatusUnprocessableEntity, "validation-failed")
		if p["rule"] != rule {
			t.Errorf("card %s: %v, want rule %s", card, p, rule)
		}
	}
}

// §3.7: a secret that a waiting attach brings for a card counts for its write, and the read says so.
func TestChangeCardBehindAWaitingAttach(t *testing.T) {
	imported := importedText(t, comparisonImport(t, "mine"), yamlDoc("LinkConfig", "name: eth0\nmtu: 9000\n"))
	e := &itemEnv{comparisonEnv: newComparisonEnv(t, imported, comparisonFragment(), "")}
	e.api = e.buildWith(deps{ing: &fakeIngester{latest: 1}}, options{})
	frv := e.revision(false, "uplink", "cluster", "version: v1alpha1\nmachine:\n  network:\n    interfaces:\n"+
		"      - interface: eth0\n        addresses: [not-a-real-secret]\n",
		ingest.Path{Pointer: []string{"machine", "network", "interfaces", "0", "addresses", "0"}})
	author := e.human("h-author")
	cards := func() string {
		t.Helper()
		rec := e.do(e.api, call{method: "GET", path: prefix + "/clusters/" + e.cluster + "/configuration?cards=true&machine=" + e.machine, token: author})
		return string(decode[map[string]json.RawMessage](t, rec, http.StatusOK)["cards"])
	}
	const free = `[{"name":"eth0","addresses":[],"gateways":[],"dhcp":false}]`
	if got := cards(); got != free {
		t.Fatalf("before the attach: %s", got)
	}
	e.stored(attach(e.machine, libItem{e.head(false, "uplink", "cluster", frv), frv}))

	e.refused("a card over an attached reference", author, cardBody(e.machine, "eth0", list("192.0.2.10/24"), nil, false),
		422, "secret-not-here")
	e.stored(cardBody(e.machine, "eth1", list("192.0.2.11/24"), nil, false))
	want := `[{"name":"eth0","addresses":[],"gateways":[],"dhcp":false,"unchangeable":"` + cardHoldsSecret + `"}]`
	if got := cards(); got != want {
		t.Errorf("behind the attach: %s", got)
	}
}
