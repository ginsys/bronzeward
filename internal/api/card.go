package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/id"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
)

// The address of one network card as one change (persistence-api.md §3.7): a row with `card`, whose
// text is a cardText. It is written whole, listed, compared and undone as one.

// cardText is what a card's row stores.
type cardText struct {
	Addresses []string `json:"addresses"`
	Gateways  []string `json:"gateways"`
	DHCP      bool     `json:"dhcp"`
}

// cardSeen is the member `was` of a write: what the caller read the card to have, in the words of the
// card list.
type cardSeen struct {
	Addresses *[]string `json:"addresses"`
	Gateways  textList  `json:"gateways"`
	DHCP      *bool     `json:"dhcp"`
}

// values is the addresses and gateways of w, false where a member is missing or a value is none.
func (w cardSeen) values() (addresses []netip.Prefix, gateways []netip.Addr, ok bool) {
	if w.Addresses == nil || w.DHCP == nil {
		return nil, nil, false
	}
	for _, s := range *w.Addresses {
		p, err := netip.ParsePrefix(s)
		if err != nil {
			return nil, nil, false
		}
		addresses = append(addresses, p)
	}
	for _, s := range w.Gateways {
		g, err := netip.ParseAddr(s)
		if err != nil {
			return nil, nil, false
		}
		gateways = append(gateways, g)
	}
	return addresses, gateways, true
}

// cardUnmoved refuses a write whose was is not what the stored texts give the card name (§3.7), by value
// and as sets: a write states the card whole, so it would drop what was published since it was read. The
// refusal gives what the card has as the card list does, and nothing of it where the list gives nothing.
func cardUnmoved(k *cardCheck, name string, was cardSeen) error {
	moved := refuse(http.StatusConflict, "conflict", "this card has changed since it was read; read the cards again").
		with("rule", "stale-base").with("card", name)
	if len(k.texts) == 0 || !k.standing() { // a machine with no import base has no text to hold was against
		return moved
	}
	c, has, hidden := cardHas(k, name)
	if hidden || ignored(k.today.config, name) {
		return moved
	}
	addresses, gateways, _ := was.values() // the body's check took them
	if *was.DHCP == has.DHCP && sameSet(addresses, c.Addresses) && sameSet(gateways, c.Gateways) {
		return nil
	}
	return moved.with("now", has)
}

// textList is an array of a body: nil where the member is absent, and null is no array.
type textList []string

func (l *textList) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		return errors.New("an array is not null")
	}
	return json.Unmarshal(b, (*[]string)(l))
}

// cardName is a name that a link can have.
func cardName(name string) bool {
	return name != "" && len(name) <= maxChangeDocument && utf8.ValidString(name) &&
		!strings.ContainsFunc(name, func(r rune) bool { return r == '/' || unicode.IsSpace(r) || unicode.IsControl(r) })
}

// checkCard is changeInput.check for a body that names a card.
func (in *changeInput) checkCard() error {
	switch {
	case in.Document != nil || in.Pointer != nil || in.Value.Size() > 0:
		return errors.New("card is given without document, pointer and value")
	case !cardName(*in.Card):
		return errors.New("card is the name of a network card")
	}
	// The size comes before what the act refuses, as for every other row.
	var addresses []string
	if in.Addresses != nil {
		addresses = *in.Addresses
	}
	switch err := cardTooLong(addresses, in.Gateways); {
	case err != nil:
		return err
	case in.Was != nil && !wasValid(*in.Was):
		return errors.New("was has addresses and dhcp, and gateways where the card has them")
	case in.Act != "set":
		return nil // refused in the transaction, after the checks that come first
	case in.Addresses == nil:
		return errors.New("addresses is required")
	case in.DHCP == nil:
		return errors.New("dhcp is required")
	}
	return nil
}

func wasValid(w cardSeen) bool {
	_, _, ok := w.values()
	return ok
}

// cardTooLong is the refusal of a card over the bound of a value, nil where it fits.
func cardTooLong(addresses, gateways []string) error {
	size := 0
	for _, s := range slices.Concat(addresses, gateways) {
		size += len(s) + 3
	}
	if size <= maxChangeValue {
		return nil
	}
	return refuse(http.StatusUnprocessableEntity, "validation-failed",
		fmt.Sprintf("the addresses and gateways are at most %d bytes", maxChangeValue)).with("rule", "too-long")
}

// storedCard is the card that a row's text states, where it is the text that the write stores.
func storedCard(text string) (cardText, bool) {
	var t cardText
	if json.Unmarshal([]byte(text), &t) != nil || t.Addresses == nil || t.Gateways == nil {
		return t, false
	}
	b, err := json.Marshal(t)
	return t, err == nil && string(b) == text
}

// notBuiltCard is the refusal of what a body with a card cannot do, at any machine, nil for none.
func notBuiltCard(in *changeInput) error {
	switch {
	case in.Act != "set":
		return refuse(http.StatusUnprocessableEntity, "validation-failed",
			"a card's address is typed or undone here, nothing else yet").with("rule", "not-built")
	case in.Machine != nil:
		return nil
	case len(*in.Addresses) > 0 || len(in.Gateways) > 0:
		return refuse(http.StatusUnprocessableEntity, "validation-failed", "A fixed card address is for one machine at a time.").
			with("rule", "card-one-machine")
	}
	return refuse(http.StatusUnprocessableEntity, "validation-failed", "DHCP is not set for more than one machine at a time yet.").
		with("rule", "not-built")
}

// parseCard reads the typed addresses and gateways and holds them to the rules for typed values (§3.7),
// in the order of the body. A refusal says which of them by its path, and holds no value.
func parseCard(t cardText) (places.Card, error) {
	c := places.Card{DHCP: t.DHCP}
	refused := func(rule, message, list string, i int) error {
		return refuse(http.StatusUnprocessableEntity, "validation-failed", message).
			with("rule", rule).with("path", "/"+list+"/"+strconv.Itoa(i))
	}
	plain := func(a netip.Addr) bool { return !a.IsUnspecified() && !a.Is4In6() && a.Zone() == "" }
	const loopback = "A loopback address stays inside the machine."
	for i, s := range t.Addresses {
		p, err := netip.ParsePrefix(s)
		if err != nil || !plain(p.Addr()) {
			return c, refused(string(ingest.TypedNotDecodable), "Type an address with its prefix length, as 192.0.2.10/24.", "addresses", i)
		}
		a := p.Addr()
		switch {
		case a.IsLoopback():
			return c, refused("loopback-address", loopback, "addresses", i)
		// A /31 and, for IPv6, a /127 hold two hosts and no address of the network itself (RFC 3021, RFC 6164).
		case (a.Is4() && p.Bits() <= 30 || a.Is6() && p.Bits() < 127) && a == p.Masked().Addr():
			return c, refused("network-address", "This is the address of the network itself.", "addresses", i)
		case a.Is4() && p.Bits() <= 30 && a == broadcast(p):
			return c, refused("broadcast-address", "This is the broadcast address of the network.", "addresses", i)
		}
		c.Addresses = append(c.Addresses, p)
	}
	for i, s := range t.Gateways {
		g, err := netip.ParseAddr(s)
		switch {
		case err != nil || !plain(g):
			return c, refused(string(ingest.TypedNotDecodable), "Type the gateway as an address, as 192.0.2.1.", "gateways", i)
		case g.IsLoopback():
			return c, refused("loopback-address", loopback, "gateways", i)
		case slices.ContainsFunc(c.Gateways, func(o netip.Addr) bool { return o.Is4() == g.Is4() }):
			return c, refused("gateway-twice", cardGatewayTwice, "gateways", i)
		case g.Is4() && !t.DHCP && !slices.ContainsFunc(c.Addresses, func(p netip.Prefix) bool { return p.Addr().Is4() }):
			return c, refused("gateway-without-address", "This card has no IPv4 address for that gateway.", "gateways", i)
		}
		c.Gateways = append(c.Gateways, g)
	}
	return c, nil
}

// broadcast is the last address of an IPv4 network.
func broadcast(p netip.Prefix) netip.Addr {
	b := p.Addr().As4()
	for i := p.Bits(); i < 32; i++ {
		b[i/8] |= 1 << (7 - i%8)
	}
	return netip.AddrFrom4(b)
}

// admitCard judges whether the address t may be typed for the card name over the texts of a machine,
// for the write and for the comparison, in the write's order of refusals. Whether the text has room for
// the card is places' to say.
func admitCard(t cardText, name, contract string, own ingest.Sanitized, around []ingest.Sanitized) (places.Card, error) {
	decodes, rendered := compile.DecodeData[contract]
	// For a version this build does not render, no stored text is read.
	switch {
	case !rendered:
		return places.Card{}, refuse(http.StatusUnprocessableEntity, "validation-failed", contractUnbuilt).
			with("rule", string(compile.RuleContract))
	case places.CardReference(append([]ingest.Sanitized{own}, around...), name):
		return places.Card{}, cardSecret()
	}
	c, err := parseCard(t)
	c.Name, c.Around = name, around
	_, links := decodes["LinkConfig"]
	_, dhcp := decodes["DHCPv4Config"]
	c.Documents = links && dhcp
	return c, err
}

// cardSecret is the refusal of a card whose texts hold a reference in what the change writes.
func cardSecret() error {
	return refuse(http.StatusUnprocessableEntity, "validation-failed", cardHoldsSecret).with("rule", string(ingest.TypedSecret))
}

const (
	cardHoldsSecret = "Passwords and keys cannot be typed here yet."
	contractUnbuilt = "This build cannot check values for this cluster's Talos version."
	cardListHeld    = "a change that waits holds the list of network cards; undo it first"
	// cardGatewayTwice is what the write says of two gateways of one family.
	cardGatewayTwice = "One gateway for IPv4 and one for IPv6 at most."
)

// holdsCardList reports whether a waiting setting row at document and pointer holds the list of network
// cards: such a row and a card of its machine do not stand together.
func holdsCardList(document, pointer *string) bool {
	return document != nil && *document == "" && pointer != nil && places.CardList.Meets(places.Key{Pointer: *pointer})
}

// cardTexts are a machine's own text and the other texts that count for it, for a caller who passes.
func cardTexts(ctx context.Context, tx *sql.Tx, q *request, cluster, machine string) (at standingMachine, own ingest.Sanitized, around []ingest.Sanitized, err error) {
	machines, sources, err := sourcesAt(ctx, tx, q, cluster, "machine", machine)
	if err != nil {
		return at, own, nil, err
	}
	bodies, over, err := storedSources(sources)
	if err != nil {
		return at, own, nil, err
	}
	for _, m := range machines {
		at = standingMachine{snapshotMachine: m, sources: sources}
		own = bodies[m.importBase]
		for _, f := range m.fragments {
			around = append(around, bodies[f])
		}
	}
	if over != nil {
		return at, own, around, textOverBound(over) // with the texts that can be read
	}
	return at, own, around, nil
}

// writeCard is writeChange for a card at a machine, after the caller passed.
func writeCard(ctx context.Context, tx *sql.Tx, q *request, in *changeInput, cluster, machine, contract string, revision int64) (result, error) {
	name := *in.Card
	// The card's own row, and a setting row that holds the list: §3.7 "overlaps".
	rows, err := tx.QueryContext(ctx, `SELECT id, card, document, pointer, author, at, revision FROM waiting_change
		WHERE cluster = $1 AND machine = $2 ORDER BY revision`, cluster, machine)
	if err != nil {
		return result{}, err
	}
	defer rows.Close()
	var same *changeBody
	other := ""
	for rows.Next() {
		var b changeBody
		if err := rows.Scan(&b.ID, &b.Card, &b.Document, &b.Pointer, &b.Author, &b.At, &b.Revision); err != nil {
			return result{}, err
		}
		b.At = b.At.UTC()
		switch {
		case b.Card != nil && *b.Card == name:
			same = &b
		case other == "" && holdsCardList(b.Document, b.Pointer):
			other = b.ID
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return result{}, err
	}
	if err := unmoved(same, in.BaseRevision); err != nil {
		return result{}, err
	}
	if other != "" {
		return result{}, refuse(http.StatusConflict, "conflict", cardListHeld).with("rule", "overlaps").with("change", other)
	}
	var stands standingMachine
	var own ingest.Sanitized
	var around []ingest.Sanitized
	var over error // a stored text that cannot be read, said after what the others say
	var brought []ingest.Sanitized
	var broughtOver *refusal
	_, rendered := compile.DecodeData[contract]
	if rendered {
		stands, own, around, err = cardTexts(ctx, tx, q, cluster, machine)
		var no *refusal
		if errors.As(err, &no) {
			over, err = err, nil
		}
		if err != nil {
			return result{}, err
		}
		if brought, broughtOver, err = broughtCardTexts(ctx, tx, cluster, machine); err != nil {
			return result{}, err
		}
	}
	// A card that cannot be changed is said before anything about the values. Without the own text, what
	// the others say of it would be a guess.
	if why := places.CardUnsupported(own, around, name); why != "" && (over == nil || len(own.Documents()) > 0) {
		return result{}, refuse(http.StatusUnprocessableEntity, "validation-failed", why).with("rule", "not-built")
	}
	// A reference that is known for the card is said before a text that cannot be read. What a waiting attach
	// brings counts too: the comparison would block the row for its secret.
	if places.CardReference(slices.Concat([]ingest.Sanitized{own}, around, brought), name) {
		return result{}, cardSecret()
	}
	if over != nil {
		return result{}, over
	}
	if broughtOver != nil {
		return result{}, broughtOver
	}
	at, texts, err := storedTexts(stands)
	if err != nil {
		return result{}, err
	}
	k := &cardCheck{at: at, texts: texts}
	// Where a row waits, its revision says what the caller saw. A contract that is not rendered has no text to hold was
	// against, and admitCard refuses the write for that.
	if rendered && same == nil && in.Was != nil {
		if err := cardUnmoved(k, name, *in.Was); err != nil {
			return result{}, err
		}
	}
	c, err := admitCard(cardText{*in.Addresses, in.Gateways, *in.DHCP}, name, contract, own, around)
	if err != nil {
		return result{}, err
	}
	if len(texts) > 0 {
		if why := cardKeeps(k, c); why != "" {
			return result{}, refuse(http.StatusUnprocessableEntity, "validation-failed", why).with("rule", "not-built")
		}
	}
	stored := cardText{Addresses: []string{}, Gateways: []string{}, DHCP: c.DHCP}
	for _, a := range c.Addresses {
		stored.Addresses = append(stored.Addresses, a.String())
	}
	for _, g := range c.Gateways {
		stored.Gateways = append(stored.Gateways, g.String())
	}
	text, err := json.Marshal(stored)
	if err != nil {
		return result{}, err
	}
	b := changeBody{Place: "machine", Machine: machine, Act: in.Act, Card: &name, Author: q.principal.ID, Revision: revision}
	b.typed(string(text))
	return storeChange(ctx, tx, cluster, same, b, string(text))
}

// storeChange writes a row, a new one where same is nil, and answers it as the list gives it.
func storeChange(ctx context.Context, tx *sql.Tx, cluster string, same *changeBody, b changeBody, text string) (result, error) {
	status := http.StatusOK
	if same != nil {
		b.ID = same.ID
	} else {
		var rows int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM waiting_change WHERE cluster = $1`, cluster).Scan(&rows); err != nil {
			return result{}, err
		}
		if rows >= maxChanges {
			return result{}, refuse(http.StatusConflict, "conflict",
				fmt.Sprintf("the cluster has %d changes that wait; undo one first", rows)).with("rule", "list-full")
		}
		status, b.ID = http.StatusCreated, id.New(id.Change)
	}
	// The row takes a new text, so the secret references of its old one go (§11.1).
	if _, err := tx.ExecContext(ctx, `DELETE FROM waiting_change_reference WHERE change = $1`, b.ID); err != nil {
		return result{}, err
	}
	if err := tx.QueryRowContext(ctx, `INSERT INTO waiting_change (id, cluster, act, place, machine, document, pointer, card, text, author, at, revision,
			fragment, profile, item_revision)
		VALUES ($1, $2, $3, $4, nullif($5, ''), $6, $7, $8, $9, $10, now(), $11, $12, $13, $14)
		ON CONFLICT (cluster, place, machine, document, pointer, card, fragment, profile)
		DO UPDATE SET act = excluded.act, text = excluded.text, author = excluded.author, at = excluded.at,
			revision = excluded.revision, item_revision = excluded.item_revision
		RETURNING at`, b.ID, cluster, b.Act, b.Place, b.Machine, b.Document, b.Pointer, b.Card, text, b.Author, b.Revision,
		b.Fragment, b.Profile, b.ItemRevision).Scan(&b.At); err != nil {
		return result{}, err
	}
	b.At = b.At.UTC()
	return result{status: status, body: b, subjects: []string{cluster, b.ID}, change: actOf(b)}, nil
}

// typed puts what a set stored into the row as the list gives it.
func (b *changeBody) typed(text string) {
	if b.Card == nil {
		b.Value = &text
		return
	}
	t, ok := storedCard(text)
	if !ok {
		return // a text that the write would not store; the comparison says that it does not fit
	}
	b.Addresses, b.Gateways, b.DHCP = &t.Addresses, &t.Gateways, &t.DHCP
}

// hide takes out what was typed, for a reader who may not have it.
func (b *changeBody) hide() {
	b.Value, b.Addresses, b.Gateways, b.DHCP = nil, nil, nil, nil
}

// admittedCard is the change that a stored card row makes over the texts of a machine, the own text
// first, and whether the write would still take its value and its place.
func admittedCard(r waitingRow, contract string, check *cardCheck) (places.Change, bool, error) {
	texts := check.texts
	c := places.Change{Act: places.Act(r.act), Key: places.CardList}
	// The write stores this JSON and no other, at one machine.
	t, ok := storedCard(r.text)
	if c.Act != places.ActSet || r.place != "machine" || !cardName(r.card) || !ok || cardTooLong(t.Addresses, t.Gateways) != nil {
		return c, false, nil
	}
	var around []ingest.Sanitized
	for _, o := range texts[1:] {
		around = append(around, o.Body)
	}
	card, err := admitCard(t, r.card, contract, texts[0].Body, around)
	var no *refusal
	if errors.As(err, &no) {
		return c, false, nil
	}
	if err != nil {
		return c, false, err
	}
	c.Card = &card
	return c, cardKeeps(check, card) == "", nil
}
