package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
)

// config cards and config card (persistence-api.md §3.1.2 and §3.7) list the network cards of one machine and write
// one card as a change that waits. The server's write gives the card whole, so config card reads the card first and
// sends nothing where an address or a gateway would go that the command does not name, or where it did not judge the
// card against the state that the server's check of --base requires. What it read of a card that no change waits for
// goes with the write, which the server refuses where a publication came in between.

// The API revisions that serve the write of a card, the list of a machine's cards, and the write's member `was`.
const (
	cardWriteRevision = 64
	cardReadRevision  = 67
	cardSeenRevision  = 73
)

// cardSeen is the write's member `was`: what was read of the card.
type cardSeen = struct {
	Addresses []string  `json:"addresses"`
	Dhcp      bool      `json:"dhcp"`
	Gateways  *[]string `json:"gateways,omitempty"`
}

// cardRead is what the server says of one machine's cards, and the changes of a card that wait for it.
type cardRead struct {
	body    apitypes.ConfigurationBody
	raw     json.RawMessage
	rows    []apitypes.ChangeBody
	rawRows []json.RawMessage
	at      epochBind
}

func readCards(c *client.Client, cluster, machine string) (cardRead, error) {
	out := cardRead{rows: []apitypes.ChangeBody{}, rawRows: []json.RawMessage{}}
	path := "/clusters/" + url.PathEscape(cluster) + "/configuration"
	r, err := c.Get(path + "?" + url.Values{"cards": {"true"}, "machine": {machine}}.Encode())
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(r.Body, &out.body); err != nil {
		return out, ef("%s: GET /api/v1%s cannot be read: %w", c.Context.Where(), path, err)
	}
	out.raw, out.at = r.Body, *boundTo(c, r)
	rows, raw, err := readChanges(c, cluster)
	if err != nil {
		return out, err
	}
	for i, row := range rows {
		if row.Card != nil && row.Machine != nil && *row.Machine == machine {
			out.rows, out.rawRows = append(out.rows, row), append(out.rawRows, raw[i])
		}
	}
	return out, nil
}

// row is the change that waits for the card, nil where none does.
func (r cardRead) row(card string) *apitypes.ChangeBody {
	if i := slices.IndexFunc(r.rows, func(b apitypes.ChangeBody) bool { return *b.Card == card }); i >= 0 {
		return &r.rows[i]
	}
	return nil
}

// names are the cards that a text or a waiting change names.
func (r cardRead) names() []string {
	out := each(listed(r.body.Cards), func(c apitypes.ConfigurationCard) string { return c.Name })
	for _, b := range r.rows {
		if !slices.Contains(out, *b.Card) {
			out = append(out, *b.Card)
		}
	}
	return out
}

// cardsUnread says why an answer without otherCards holds no cards.
func cardsUnread(b apitypes.ConfigurationBody) []string {
	var t configTable
	switch {
	case b.OwnText != nil && *b.OwnText == apitypes.ConfigurationBodyOwnTextHidden:
		t.say("You may not read this machine's own settings: a warden hid them, so its network cards are not shown.")
	case b.OwnText != nil && *b.OwnText != apitypes.ConfigurationBodyOwnTextRead:
		t.say("You may not read this machine's own settings, so its network cards are not shown.")
	default:
		if b.Readable != nil && !*b.Readable {
			t.say("This machine cannot be read setting by setting: %s.", unreadWords(b.Reason))
		}
		refusedLines(&t, each(b.Refused, func(f apitypes.ConfigurationFault) refusedPart {
			return refusedPart{string(f.Cause), f.Fragment, f.Layer, f.Profile, f.Revision, f.Sources, ""}
		}))
		if len(t.lines) == 0 {
			t.say("The server gives no network cards for this machine.")
		}
	}
	return t.lines
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func (e *env) configCards(args []string) error {
	var machine given
	pos, err := e.parse("config cards", args, 1, func(fs *flag.FlagSet) { fs.Var(&machine, "machine", "") })
	if err != nil {
		return err
	}
	if machine.v == "" {
		return refusedArgs("config cards needs --machine with a machine's name or its ID")
	}
	return e.session(func(c *client.Client, _ *client.Response, srv *apitypes.ServerBody) error {
		if srv.ApiRevision < cardReadRevision {
			return refusedArgs("the server serves API revision %d; reading the network cards needs revision %d or later", srv.ApiRevision, cardReadRevision)
		}
		cluster, _, err := clusterByRef(c, pos[0])
		if err != nil {
			return err
		}
		within := cluster.Id
		if isMachineID(machine.v) {
			within = ""
		}
		id, _, err := machineByName(c, machine.v, within)
		if err != nil {
			return err
		}
		r, err := readCards(c, cluster.Id, id)
		if err != nil {
			return err
		}
		if e.output == "json" || e.output == "yaml" {
			both, err := json.Marshal(struct {
				Configuration json.RawMessage   `json:"configuration"`
				Changes       []json.RawMessage `json:"changes"`
			}{r.raw, r.rawRows})
			if err != nil {
				return err
			}
			return e.emit(both, nil)
		}
		next := c.Context.Command("config card " + client.ShellWord(cluster.Id) + " <card> --machine " + client.ShellWord(id))
		return e.emit(r.raw, func(w *tabwriter.Writer) {
			writeCards(w, sf("Network cards of machine %s, in cluster %s.", machineLabel(r.body.Machine.Id, r.body.Machine.Name), cluster.Name), next, r)
		})
	})
}

// writeCards prints the cards, then what the server says of each that cannot be changed. A waiting change stands
// beside the values of the texts, which do not hold it.
func writeCards(w *tabwriter.Writer, head, next string, r cardRead) {
	fmt.Fprintln(w, head)
	waits := func(name string) string {
		b := r.row(name)
		if b == nil {
			return "-"
		}
		return sf("%s (%s, revision %d)", changeWords(*b, true), b.Id, b.Revision)
	}
	other := r.body.OtherCards
	if other == nil {
		for _, l := range cardsUnread(r.body) {
			fmt.Fprintln(w, l)
		}
		for _, b := range r.rows { // what waits can be undone, and its revision is what --base names
			fmt.Fprintln(w, client.Printable(sf("Waits for %s: %s", *b.Card, waits(*b.Card))))
		}
		return
	}
	values := func(l *[]string) string {
		switch {
		case l == nil:
			return "not shown"
		case len(*l) == 0:
			return "none"
		}
		return strings.Join(*l, ", ")
	}
	var rows [][]string
	var why []string
	for _, x := range listed(r.body.Cards) {
		dhcp := "not shown"
		if x.Dhcp != nil {
			dhcp = onOff(*x.Dhcp)
		}
		rows = append(rows, []string{x.Name, values(x.Addresses), values(x.Gateways), dhcp, waits(x.Name)})
		if x.Unchangeable != nil {
			why = append(why, sf("%s cannot be changed here: %s", x.Name, *x.Unchangeable))
		}
		if x.AddressNote != nil {
			why = append(why, sf("%s: %s", x.Name, *x.AddressNote))
		}
	}
	for _, name := range r.names()[len(rows):] { // a new card that only a waiting change names
		rows = append(rows, []string{name, "-", "-", "-", waits(name)})
	}
	if len(rows) == 0 {
		fmt.Fprintln(w, "No text of this machine names a network card.")
	} else {
		fmt.Fprintln(w, "\nCARD\tADDRESSES\tGATEWAYS\tDHCPV4\tWAITS")
		for _, row := range rows {
			fmt.Fprintln(w, strings.Join(each(row, client.Printable), "\t"))
		}
		fmt.Fprintln(w)
	}
	for _, l := range why {
		fmt.Fprintln(w, l)
	}
	switch {
	case other.Unchangeable != nil:
		fmt.Fprintln(w, sf("No card that no text names can be typed: %s", *other.Unchangeable))
	case other.Dhcp:
		fmt.Fprintln(w, "On a physical card that no text names, Talos runs DHCPv4 by itself.")
	default:
		fmt.Fprintln(w, "On a physical card that no text names, Talos does not run DHCPv4 by itself.")
	}
	fmt.Fprintln(w, "To change one: "+next+" (--address <address/prefix> | --no-address) [--gateway <address>] --dhcp on|off")
}

// sameNetValue reports that two typed or served values are one address with its length, or one gateway, however each is
// written. A value that does not parse is no other value.
func sameNetValue(a, b string) bool {
	if p, err := netip.ParsePrefix(a); err == nil {
		q, err := netip.ParsePrefix(b)
		return err == nil && p == q
	}
	g, err := netip.ParseAddr(a)
	h, other := netip.ParseAddr(b)
	return err == nil && other == nil && g == h
}

// without are the values of all that none of the lists holds.
func without(all []string, lists ...[]string) []string {
	held := slices.Concat(lists...)
	var out []string
	for _, v := range all {
		if !slices.ContainsFunc(held, func(o string) bool { return sameNetValue(v, o) }) {
			out = append(out, v)
		}
	}
	return out
}

// typedCard is the card as the command line gives it.
type typedCard struct {
	name                        string
	addresses, gateways, remove []string
	dhcp                        bool
}

// decodable reports that every address and gateway parses. One that does not is sent as typed, and the server says
// what to type; nothing can wait of it.
func (t typedCard) decodable() bool {
	return !slices.ContainsFunc(t.addresses, func(s string) bool { _, err := netip.ParsePrefix(s); return err != nil }) &&
		!slices.ContainsFunc(t.gateways, func(s string) bool { _, err := netip.ParseAddr(s); return err != nil })
}

// cardWas is what was read of a card before its write; seen is nil where a change of the card waits.
type cardWas struct {
	seen  *cardSeen
	dhcp  *bool
	isNew bool
	names []string
	note  string // what the list says of a card that cannot be given another address
}

// cardNote is the note that the list gives the card, or nothing.
func cardNote(r cardRead, name string) string {
	for _, x := range listed(r.body.Cards) {
		if x.Name == name && x.AddressNote != nil {
			return *x.AddressNote
		}
	}
	return ""
}

// noCardLine stands where no command line is printed: what the person decides and where the values are read.
const noCardLine = "No command is printed for this card: decide whether to keep what the shared fragment gives or to take it away, " +
	"read the values in the list of this machine's network cards, and type the command yourself."

// cardSaid are the command lines that go on from a stop or a refusal. A card with a note gets none of them: which
// write the server takes there follows the fragments' own lists, which a command line does not know.
func cardSaid(name, note string, lines ...string) []string {
	if note == "" {
		return lines
	}
	return []string{sf("%s: %s", name, note), noCardLine}
}

// cardGuard judges the typed card against what the server's write would replace: the change that waits, whether or not
// --base names it, else what the texts give. The server takes a write only where --base is the revision of the change
// that waits, or is left out where none does, and a revision is never given twice. So nothing is sent but what was
// judged against the state that the write must find. asTyped is the command before names became identifiers; the
// lines printed from it carry no flag of a repeat. waits is given by a repeat, which judges by the texts alone
// while a change of the card waits: its lines name that change.
func (e *env) cardGuard(c *client.Client, asTyped command, r cardRead, t typedCard, base given, waits *apitypes.ChangeBody) (cardWas, error) {
	was := cardWas{names: r.names()}
	nothing := func(lines ...string) error {
		return withLines(notSent{errors.New(lines[0])}, append(lines[1:], "Nothing was sent."))
	}
	row := r.row(t.name)
	// line is the command as typed with edit made to it, and with --base naming what waits, or without it.
	line := func(edit func(*command)) string {
		e.typed = &asTyped
		return e.retyped(c, func(cmd *command) {
			cmd.drop(repeatOnly...)
			cmd.drop("base")
			if row != nil {
				cmd.set("base", strconv.Itoa(row.Revision))
			}
			edit(cmd)
			if waits != nil { // the run of the line is judged by what waits, so it removes only what that holds
				cmd.set("base", strconv.Itoa(waits.Revision))
				held := slices.Concat(listed(waits.Addresses), listed(waits.Gateways))
				cmd.words = slices.DeleteFunc(cmd.words, func(w word) bool {
					return w.flag == "remove" && len(without([]string{w.value()}, held)) > 0
				})
			}
		})
	}
	unnamed := row != nil && base.v != strconv.Itoa(row.Revision)
	undone := "" // --base is given and no change waits: the card is judged by the texts, and nothing is sent
	if row == nil && base.set {
		undone = sf("No change of %s waits, so there is none at revision %s to replace.", t.name, base.v)
	}
	var addresses, gateways []string
	of := ""
	was.note = cardNote(r, t.name)
	// said are the command lines that go on from this stop.
	said := func(lines ...string) []string { return cardSaid(t.name, was.note, lines...) }
	asIs := func(*command) {}
	switch {
	case row != nil:
		if row.Addresses == nil || row.Gateways == nil || row.Dhcp == nil {
			return was, nothing(sf("The change that waits for %s has a value not shown to you, so this command cannot tell what it would take away.", t.name))
		}
		addresses, gateways, was.dhcp, of = *row.Addresses, *row.Gateways, row.Dhcp, " in the change that waits"
	case r.body.OtherCards == nil:
		return was, nothing(cardsUnread(r.body)...)
	default:
		i := slices.IndexFunc(listed(r.body.Cards), func(x apitypes.ConfigurationCard) bool { return x.Name == t.name })
		if i < 0 {
			if why := r.body.OtherCards.Unchangeable; why != nil {
				return was, nothing(sf("%s cannot be typed: %s", t.name, *why))
			}
			was.isNew, was.dhcp = true, &r.body.OtherCards.Dhcp
			break
		}
		x := listed(r.body.Cards)[i]
		if x.Unchangeable != nil {
			return was, nothing(sf("%s cannot be changed here: %s", t.name, *x.Unchangeable))
		}
		if x.Addresses == nil || x.Gateways == nil || x.Dhcp == nil {
			return was, nothing(sf("The values of %s are not shown, so this command cannot tell what it would take away.", t.name))
		}
		addresses, gateways, was.dhcp = *x.Addresses, *x.Gateways, x.Dhcp
	}
	if row == nil {
		seen := append([]string{}, gateways...) // an empty list is sent as one
		was.seen = &cardSeen{Addresses: append([]string{}, addresses...), Dhcp: *was.dhcp, Gateways: &seen}
	}
	for _, v := range without(t.remove, addresses, gateways) {
		return was, nothing(sf("%s has no %s to remove%s.", t.name, v, of))
	}
	goneAddresses, goneGateways := without(addresses, t.addresses, t.remove), without(gateways, t.gateways, t.remove)
	if len(goneAddresses)+len(goneGateways) == 0 {
		if undone != "" {
			return was, nothing(append([]string{undone}, said("To write it: "+line(asIs))...)...)
		}
		if !unnamed {
			return was, nil
		}
		first := sf("A change of %s waits already, at revision %d.", t.name, row.Revision)
		if base.set {
			first = sf("The change that waits for %s is at revision %d, not %s.", t.name, row.Revision, base.v)
		}
		changed := sf("%s changed this at %s: ", e.who(row.Author), row.At.Format(time.RFC3339)) + client.Printable(changeWords(*row, true)) + "."
		return was, nothing(append([]string{first, changed}, said("To replace it: "+line(asIs))...)...)
	}
	gateway := func(g string) string { return "gateway " + g }
	words := func(a, g []string, none string) string {
		return joinedOr(append(slices.Clone(a), each(g, gateway)...), none)
	}
	more := []string{
		"Goes: " + words(without(addresses, t.addresses), without(gateways, t.gateways), "nothing"),
		"Comes: " + words(without(t.addresses, addresses), without(t.gateways, gateways), "nothing"),
	}
	// A command that keeps values is printed only where the server takes them together with what is typed.
	both := slices.Concat(t.gateways, goneGateways)
	var lines []string
	keeping := func(label string, stays []string, removed ...string) {
		all := slices.Concat(t.addresses, stays)
		if sharedAddress(t.addresses, stays) || !gatewaysFit(all, both, t.dhcp) {
			return
		}
		lines = append(lines, label+line(func(cmd *command) {
			if len(all) > 0 { // else --no-address stays, as typed
				cmd.drop("no-address")
				cmd.set("address", all...)
			}
			cmd.set("gateway", both...)
			if len(removed) > 0 {
				cmd.set("remove", slices.Concat(t.remove, removed)...)
			}
		}))
	}
	if typed, old, ok := inPlace(without(t.addresses, addresses), goneAddresses); ok {
		keeping(sf("To put %s in place of %s and keep the rest: ", typed, old), without(goneAddresses, []string{old}), old)
	}
	keeping("To keep what it has: ", goneAddresses)
	remove := slices.Concat(t.remove, goneAddresses, goneGateways)
	lines = append(lines, "To take them away: "+line(func(cmd *command) { cmd.set("remove", remove...) }))
	more = append(more, said(lines...)...)
	more = append([]string{sf("%s has %s%s that this command does not name, so the write would take it away.",
		t.name, words(goneAddresses, goneGateways, ""), of)}, more...)
	if undone != "" {
		more = append([]string{undone}, more...)
	}
	if waits != nil {
		more = append([]string{sf("A change of %s waits, at revision %d: ", t.name, waits.Revision) +
			client.Printable(changeWords(*waits, true)) + "."}, more...)
	}
	return was, nothing(more...)
}

func joinedOr(words []string, none string) string {
	if len(words) == 0 {
		return none
	}
	return strings.Join(words, ", ")
}

// inPlace is the one new address and the one address that would go which lie in the same network: a person who
// types the first nearly always means it instead of the second. False where no pair does, or more than one.
func inPlace(comes, goes []string) (typed, old string, ok bool) {
	pairs := 0
	for _, n := range comes {
		for _, g := range goes {
			p, err := netip.ParsePrefix(n)
			q, other := netip.ParsePrefix(g)
			if err == nil && other == nil && p.Masked() == q.Masked() {
				typed, old, pairs = n, g, pairs+1
			}
		}
	}
	return typed, old, pairs == 1
}

// sharedAddress reports an address that stands in both lists, with whatever lengths.
func sharedAddress(a, b []string) bool {
	return slices.ContainsFunc(a, func(x string) bool {
		p, err := netip.ParsePrefix(x)
		return err == nil && slices.ContainsFunc(b, func(y string) bool {
			q, err := netip.ParsePrefix(y)
			return err == nil && p.Addr() == q.Addr()
		})
	})
}

// gatewaysFit reports that the server takes these gateways beside these addresses: at most one of each family, and an
// IPv4 one only on a card with an IPv4 address or DHCPv4.
func gatewaysFit(addresses, gateways []string, dhcp bool) bool {
	var four, six int
	for _, s := range gateways {
		if g, err := netip.ParseAddr(s); err == nil && g.Is4() {
			four++
		} else if err == nil {
			six++
		}
	}
	return four <= 1 && six <= 1 && (four == 0 || dhcp || slices.ContainsFunc(addresses, func(s string) bool {
		p, err := netip.ParsePrefix(s)
		return err == nil && p.Addr().Is4()
	}))
}

func (e *env) configCard(args []string) (err error) {
	const name = "config card"
	var machine, dhcp, base given
	var addresses, gateways, remove repeated
	var noAddress bool
	var rf repeatFlags
	pos, err := e.parse(name, args, anyArgs, func(fs *flag.FlagSet) {
		fs.Var(&machine, "machine", "")
		fs.Var(&addresses, "address", "")
		fs.BoolVar(&noAddress, "no-address", false, "")
		fs.Var(&gateways, "gateway", "")
		fs.Var(&dhcp, "dhcp", "")
		fs.Var(&remove, "remove", "")
		fs.Var(&base, "base", "")
		rf.flags(fs)
	})
	if err != nil {
		return err
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return err
	}
	switch {
	case len(pos) != 2:
		return refusedArgs("%s takes a cluster and a card, got %d argument(s)", name, len(pos))
	case machine.v == "":
		return refusedArgs("%s needs --machine with a machine's name or its ID", name)
	case dhcp.v != "on" && dhcp.v != "off":
		return refusedArgs("%s needs --dhcp on or --dhcp off", name)
	case noAddress == (len(addresses) > 0):
		return refusedArgs("%s takes --address, once for each address, or --no-address for a card with no fixed address", name)
	case slices.ContainsFunc(slices.Concat(pos[1:], addresses, gateways, remove, []string{machine.v}), func(s string) bool { return !utf8.ValidString(s) || client.Unprintable(s) }):
		return refusedArgs("the card, an address, a gateway or the machine holds what a command line cannot carry unchanged")
	}
	on := dhcp.v == "on"
	t := typedCard{pos[1], addresses, gateways, remove, on}
	for _, v := range remove {
		if len(without([]string{v}, addresses, gateways)) == 0 {
			return refusedArgs("--remove %s and the same value with --address or --gateway contradict each other", v)
		}
	}
	typed := append([]string{}, addresses...) // an empty list is sent as one: the card has no fixed address
	in := apitypes.ChangeInput{Act: "set", Card: &t.name, Addresses: &typed, Dhcp: &on}
	if len(gateways) > 0 {
		list := []string(gateways)
		in.Gateways = &list
	}
	if base.set {
		n, err := revisionNumber(base.v)
		if err != nil {
			return refusedArgs("--base is the revision that config cards prints for the waiting change")
		}
		in.BaseRevision = &n
		base.v = strconv.Itoa(n)
	}
	ref := pos[0]
	if err := repeatByClusterID(ref, rp); err != nil {
		return err
	}
	if err := repeatByID(machine.v, rp); err != nil {
		return err
	}
	c, err := e.open()
	if err != nil {
		return err
	}
	defer func() { err = joinStoredSave(err, c.Save()) }()
	asTyped := *e.typed
	asTyped.words = slices.Clone(asTyped.words)
	// A repeat reads only after its own checks, below (§8.4 item 4).
	began := 0 // the server's revision when the command began
	if rp == nil {
		_, srv, err := c.Server()
		if err != nil {
			return err
		}
		began = srv.ApiRevision
		if srv.ApiRevision < cardReadRevision {
			return refusedArgs("the server serves API revision %d; config card reads the card before it writes it, which needs revision %d or later", srv.ApiRevision, cardReadRevision)
		}
	}
	var at epochBind
	cluster := ref
	if !isClusterID(ref) {
		cl, read, err := clusterByRef(c, ref)
		if err != nil {
			return err
		}
		cluster, at = cl.Id, read
		e.typed.positional(ref, cluster)
	}
	where, err := e.writePlace(c, &in, given{}, machine, cluster, &at)
	if err != nil {
		return err
	}
	// judge reads the cards, judges the typed card against them and puts what it read in the body. A repeat judges
	// against the texts alone: a change that waits for the card is probably the one that its first send wrote.
	var was cardWas
	judge := func() error {
		r, err := readCards(c, cluster, *in.Machine)
		if err != nil {
			return err
		}
		if at.epoch == "" {
			at = r.at
		}
		var waits *apitypes.ChangeBody
		if rp != nil {
			if row := r.row(t.name); row != nil {
				kept := *row // the deletion below overwrites the row in place
				waits = &kept
			}
			r.rows = slices.DeleteFunc(r.rows, func(b apitypes.ChangeBody) bool { return *b.Card == t.name })
		}
		if was, err = e.cardGuard(c, asTyped, r, t, base, waits); err != nil {
			return err
		}
		// The revision is read here, just before the write: a server upgraded since the command began takes was. One that
		// has gone back since then is still sent was, which the send below refuses to do without.
		_, srv, err := c.Server()
		if err != nil {
			return err
		}
		if max(began, srv.ApiRevision) >= cardSeenRevision {
			in.Was = was.seen
		}
		return nil
	}
	if rp == nil && t.decodable() {
		if err := judge(); err != nil {
			return err
		}
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	w := &client.Write{Method: http.MethodPost, Path: "/clusters/" + url.PathEscape(cluster) + "/changes", Body: body, Repeat: rp,
		NeedsRevision: cardWriteRevision, Check: "changes show " + client.ShellWord(cluster)}
	// A server that serves an earlier revision by the time of the send refuses the member was.
	needsSeen := func() {
		if in.Was != nil {
			w.NeedsRevision = cardSeenRevision
		}
	}
	needsSeen()
	if rp == nil && at.epoch != "" {
		w.ReadsAt(at.epoch, at.moves)
	}
	seeCard := c.Context.Command("config cards " + client.ShellWord(cluster) + " --machine " + client.ShellWord(*in.Machine))
	// With --base the first send said nothing of the texts, and the repeat is the request as it was.
	var prep func(*client.Client) error
	if !base.set && t.decodable() {
		w.Rerun = "It reads the card again before it sends, and can then stop and send nothing. To run it again:"
	}
	if rp != nil && !base.set && t.decodable() {
		prep = func(c *client.Client) error {
			if err := judge(); err != nil {
				return withLines(err, []string{"Whether the first send arrived is not known. See the card and what waits: " + seeCard})
			}
			needsSeen()
			w.Body, err = json.Marshal(in)
			return err
		}
	}
	machineID := *in.Machine
	err = e.writeWith(c, prep, w, func(c *client.Client, r *client.Response) ([]string, error) {
		var b apitypes.ChangeBody
		if err := json.Unmarshal(r.Body, &b); err != nil {
			return nil, err
		}
		set := "set to a value not shown to you"
		if b.Addresses != nil && b.Dhcp != nil {
			set = lowerFirst(changeWords(b, true))
			switch {
			case was.dhcp == nil || *was.dhcp == *b.Dhcp:
			case was.isNew && *was.dhcp:
				set += " (on a physical card that no text names, it was on)"
			default:
				set += sf(" (it was %s)", onOff(*was.dhcp))
			}
		}
		lines := []string{sf("Waits at %s: %s, %s.", where, rowWords(b), set)}
		if was.isNew {
			lines = append(lines, sf("No text of %s names %s: this is a new card.", machine.v, t.name),
				"The cards that there are: "+joinedOr(others(was.names, t.name), "none")+".")
		}
		return append(lines, savesLater,
			"See what waits: "+c.Context.Command("changes show "+client.ShellWord(cluster)+" --machine "+client.ShellWord(machineID)),
			"Undo it: "+undoLine(c, cluster, b.Id, b.Revision)), nil
	})
	var u *client.Unknown
	if errors.As(err, &u) && u.Reused {
		return withLines(errors.New("The first send arrived: the server holds this key for a request that differs from this one. Nothing more was written."),
			[]string{"See the card and what waits: " + seeCard})
	}
	// The list is read again for the note: a publication can have given the card one since it was judged.
	note := func() (string, string) {
		if r, unread := readCards(c, cluster, machineID); unread == nil {
			return t.name, cardNote(r, t.name)
		}
		return t.name, was.note
	}
	return e.writeRefused(c, err, cluster, "set", given{}, true, note)
}

// cardNowWords are the values of a card as a refusal gives them.
func cardNowWords(now map[string]any) string {
	list := func(member, before string) (out []string) {
		values, _ := now[member].([]any)
		for _, v := range values {
			out = append(out, before+fmt.Sprint(v))
		}
		return out
	}
	dhcp, _ := now["dhcp"].(bool)
	return joinedOr(append(list("addresses", ""), list("gateways", "gateway ")...), "no address") + ", DHCP " + onOff(dhcp)
}

// others is names without one of them, compared as text.
func others(names []string, name string) []string {
	return slices.DeleteFunc(slices.Clone(names), func(s string) bool { return s == name })
}
