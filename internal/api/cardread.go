package api

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	talos "github.com/siderolabs/talos/pkg/machinery/config"
	"github.com/siderolabs/talos/pkg/machinery/config/config"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
)

// The read of each network card (persistence-api.md §3.1.2), judged as the write judges it (§3.7).

// configurationCard is a card that a stored text of the machine names, in the words that the write takes.
type configurationCard struct {
	Name string `json:"name"`
	// The values are absent where the texts hold a reference for them, and where Talos leaves the card
	// alone.
	Addresses    *[]string `json:"addresses,omitempty"`
	Gateways     *[]string `json:"gateways,omitempty"`
	DHCP         *bool     `json:"dhcp,omitempty"`
	Unchangeable string    `json:"unchangeable,omitempty"`
	// AddressNote is there where what was read is taken and one address more is not.
	AddressNote string `json:"addressNote,omitempty"`
}

// configurationOtherCards is what holds for a card that no stored text names.
type configurationOtherCards struct {
	DHCP         bool   `json:"dhcp"`
	Unchangeable string `json:"unchangeable,omitempty"`
}

// cardsChecked bounds what a read of a machine asks the write about its cards: a question can cost a
// composition, and a text can name very many cards. What was read is asked first, for this many cards,
// and then one address more while fewer compositions than this were made. Past that the write decides.
const cardsChecked = 64

// cardsOf is each card that a text of k names, and what holds for the others; nil, nil where the texts do
// not compose. brought are the texts that a waiting attach brings, and over says why one of them cannot be
// read; they give no value, only the refusal of a card. held says that a waiting row holds the list of
// cards.
func cardsOf(k *cardCheck, contract string, brought []ingest.Sanitized, over *refusal, held bool) ([]configurationCard, *configurationOtherCards) {
	if !k.standing() {
		return nil, nil
	}
	around := make([]ingest.Sanitized, 0, len(k.texts)-1)
	for _, t := range k.texts[1:] {
		around = append(around, t.Body)
	}
	// The write asks for a reference over the stored texts and those of a waiting attach together.
	stored, secrets := places.OpenCards(k.texts[0].Body, around), places.OpenCards(k.texts[0].Body, slices.Concat(around, brought))
	decodes, rendered := compile.DecodeData[contract]
	_, links := decodes["LinkConfig"]
	_, dhcp := decodes["DHCPv4Config"]
	// refused is what the write says of the card name whatever is typed.
	refused := func(name string) string {
		why := stored.Unsupported(name)
		switch {
		case held:
			return cardListHeld
		case !rendered:
			return contractUnbuilt
		case why != "":
			return why
		case secrets.Reference(name):
			return cardHoldsSecret
		case over != nil:
			return over.detail
		}
		return ""
	}
	// kept is what the write says of c itself.
	kept := func(c places.Card) string {
		c.Around, c.Documents = around, links && dhcp
		return cardKeeps(k, c)
	}

	names := cardNames(k.today, k.was)
	cards := make([]configurationCard, 0, len(names))
	asked := 0
	type asRead struct {
		card int
		c    places.Card
	}
	var takes []asRead // the cards that take what was read
	for _, name := range names {
		today, was := cardReads(k.today.config, name), cardReads(k.was.config, name)
		card := configurationCard{Name: name, Unchangeable: refused(name)}
		c, has, hidden := cardValues(k, name, today)
		var families [2]int
		for _, g := range c.Gateways {
			families[family(g)]++
		}
		if !hidden && !stored.Reference(name) && !ignored(k.today.config, name) {
			card.Addresses, card.Gateways, card.DHCP = &has.Addresses, &has.Gateways, &has.DHCP
		}
		switch {
		case card.Unchangeable != "":
		case hidden:
			card.Unchangeable = cardHoldsSecret
		case !today.stated():
			card.Unchangeable = cardNotKept
		case families[0] > 1 || families[1] > 1:
			card.Unchangeable = cardGatewayTwice
		case today.dhcp4 != was.dhcp4 || !sameSet(today.addresses, was.addresses) || !sameSet(today.gateways, was.gateways):
			card.Unchangeable = cardOrdersDiffer
		case asked < cardsChecked:
			asked++
			if card.Unchangeable = kept(c); card.Unchangeable == "" {
				takes = append(takes, asRead{len(cards), c})
			}
		}
		cards = append(cards, card)
	}
	// What was read is taken where its write leaves the own text as it is, so one address more is asked
	// too: a person types another address, not the one that is there. The card stays changeable, because
	// its gateways and DHCP can be.
	var shared []fragmentCards // composed at the first card that has an addressNote
	for _, x := range takes {
		if k.kept >= cardsChecked {
			break
		}
		if kept(oneMore(x.c)) == "" {
			continue
		}
		if shared == nil {
			shared = fragmentsAlone(k)
		}
		cards[x.card].AddressNote = addressNote(shared, cards[x.card].Name)
	}

	// A new card is asked with a name that no text holds, a waiting one included, and one address of the
	// documentation range.
	name, taken := "bw-new", secrets.Words()
	for i := 0; taken[name]; i++ {
		name = "bw-new" + strconv.Itoa(i)
	}
	other := &configurationOtherCards{DHCP: k.today.config.RunDefaultDHCPOperators(), Unchangeable: refused(name)}
	if other.Unchangeable == "" {
		other.Unchangeable = kept(places.Card{Name: name, Addresses: []netip.Prefix{netip.MustParsePrefix("192.0.2.1/24")}})
	}
	return cards, other
}

// cardValues is what today's composed texts give the card name, which they read as today: c for the
// write to be asked about, and has in the words of the card list. hidden reports a value that is a secret
// word, which neither holds.
func cardValues(k *cardCheck, name string, today cardState) (c places.Card, has cardText, hidden bool) {
	c = places.Card{Name: name, DHCP: today.dhcp4}
	has = cardText{Addresses: []string{}, Gateways: []string{}, DHCP: today.dhcp4}
	for _, a := range today.addresses {
		s := a.String()
		switch {
		case !a.IsValid():
		case k.today.hides(s):
			hidden = true
		default: // an address that stands twice is read twice, as it stands
			c.Addresses, has.Addresses = append(c.Addresses, a), append(has.Addresses, s)
		}
	}
	for _, g := range today.gateways {
		s := g.String()
		switch {
		case !g.IsValid() || g.IsUnspecified():
		case k.today.hides(s):
			hidden = true
		case !slices.Contains(c.Gateways, g):
			c.Gateways, has.Gateways = append(c.Gateways, g), append(has.Gateways, s)
		}
	}
	return c, has, hidden
}

// cardHas is cardValues for any card name: one that no text names has no address, no gateway and the
// DHCP that otherCards gives.
func cardHas(k *cardCheck, name string) (places.Card, cardText, bool) {
	if !slices.Contains(cardNames(k.today, k.was), name) {
		dhcp := k.today.config.RunDefaultDHCPOperators()
		return places.Card{Name: name, DHCP: dhcp}, cardText{Addresses: []string{}, Gateways: []string{}, DHCP: dhcp}, false
	}
	return cardValues(k, name, cardReads(k.today.config, name))
}

// fragmentCards is what one shared text states by itself.
type fragmentCards struct {
	name string
	made composedMachine
}

// fragmentsAlone composes each shared text of k by itself, leaving out one that does not compose so.
func fragmentsAlone(k *cardCheck) []fragmentCards {
	out := make([]fragmentCards, 0, len(k.texts)-1)
	for _, t := range k.texts[1:] {
		if made, ok := composedBy(&k.preview, []compile.Part{{Text: t.Body, Keys: t.Keys}}); ok {
			out = append(out, fragmentCards{t.name, made})
		}
	}
	return out
}

// addressNote says that the card name cannot be given another address here, and where its addresses are
// changed: in the fragments that give it one, by name where shared shows them. The probe asks for one address
// more; another address in the place of one is refused with it (TestCardsOfWriteBack). All of them can still be
// taken away.
func addressNote(shared []fragmentCards, name string) string {
	var from []string
	for _, f := range shared {
		if len(cardReads(f.made.config, name).addresses) > 0 && !slices.Contains(from, f.name) {
			from = append(from, f.name)
		}
	}
	const refused = "This card cannot be given another address here"
	switch len(from) {
	case 0:
		return refused + ". Change its addresses in the fragment that gives them."
	case 1:
		return refused + ": the fragment " + from[0] + " gives its addresses. Change them in that fragment."
	}
	return refused + ": the fragments " + strings.Join(from, " and ") + " give its addresses. Change them in those fragments."
}

// oneMore is c with one address more, the first that it does not hold from 192.0.2.1 on.
func oneMore(c places.Card) places.Card {
	a := netip.MustParseAddr("192.0.2.1")
	for slices.ContainsFunc(c.Addresses, func(p netip.Prefix) bool { return p.Addr() == a }) {
		a = a.Next()
	}
	c.Addresses = append(slices.Clone(c.Addresses), netip.PrefixFrom(a, 24))
	return c
}

func family(a netip.Addr) int {
	if a.Is6() {
		return 1
	}
	return 0
}

// cardNames is the names of the cards that the composed texts name, in order. Today's order and the place
// rules are both asked: the rules leave out what they refuse.
func cardNames(composed ...composedMachine) []string {
	var out []string
	for _, c := range composed {
		if m := c.config.Machine(); m != nil {
			for _, d := range m.Network().Devices() {
				out = append(out, d.Interface())
			}
		}
		for _, l := range c.config.NetworkCommonLinkConfigs() {
			out = append(out, l.Name())
		}
		for _, d := range c.config.NetworkDHCPConfigs() {
			out = append(out, d.Name())
		}
		out = slices.DeleteFunc(out, c.hides) // a name that is a reference
	}
	slices.Sort(out)
	return slices.DeleteFunc(slices.Compact(out), func(name string) bool { return !cardName(name) })
}

// ignored reports whether the old list tells Talos to leave the card name alone.
func ignored(cfg talos.Provider, name string) bool {
	m := cfg.Machine()
	return m != nil && slices.ContainsFunc(m.Network().Devices(), func(d config.Device) bool { return d.Interface() == name && d.Ignore() })
}

// cardListHeldAt reports whether a row that waits at the machine holds the list of network cards, which
// refuses the write of every card.
func cardListHeldAt(ctx context.Context, tx *sql.Tx, cluster, machine string) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT document, pointer FROM waiting_change WHERE cluster = $1 AND machine = $2`, cluster, machine)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	held := false
	for rows.Next() {
		var document, pointer *string
		if err := rows.Scan(&document, &pointer); err != nil {
			return false, err
		}
		held = held || holdsCardList(document, pointer)
	}
	return held, errors.Join(rows.Err(), rows.Close())
}

// broughtCardTexts is the texts that waiting rows attach to the machine and that hold a reference: a
// card's write is refused for what they hold of it too. over says that one of them cannot be read.
func broughtCardTexts(ctx context.Context, tx *sql.Tx, cluster, machine string) (bodies []ingest.Sanitized, over *refusal, err error) {
	r, _, roles, err := clusterRoles(ctx, tx, cluster)
	if err != nil {
		return nil, nil, err
	}
	attached, err := attachedAt(ctx, tx, cluster, "machine", machine, roles)
	if err != nil || len(attached) == 0 {
		return nil, nil, err
	}
	sources, err := r.readRevisions(slices.Compact(attached))
	if err != nil {
		return nil, nil, err
	}
	read, tooBig, err := storedSources(sources)
	if err != nil {
		return nil, nil, err
	}
	for _, revision := range attached {
		if body, ok := read[revision]; ok {
			bodies = append(bodies, body)
		}
	}
	if tooBig != nil {
		over = textOverBound(tooBig)
	}
	return bodies, over, nil
}

// clusterContract is the Talos version contract of the cluster.
func clusterContract(ctx context.Context, tx *sql.Tx, cluster string) (contract string, err error) {
	err = tx.QueryRowContext(ctx, `SELECT contract FROM cluster WHERE id = $1`, cluster).Scan(&contract)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return contract, err
}
