package places

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/siderolabs/talos/pkg/machinery/nethelpers"
	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// The address of one network card (persistence-api.md §3.7). A machine's text states a card in the old
// interface list, v1alpha1 machine.network.interfaces, or in the newer documents, and one change writes
// the card whole in the form that the text has.

// Card is the address of one card as one change. It states the card whole: an address or a gateway that
// is not given goes.
type Card struct {
	Name      string
	Addresses []netip.Prefix
	Gateways  []netip.Addr // at most one of each family
	DHCP      bool         // DHCPv4
	// Around are the other texts that count for the machine. With the own text they say which form a
	// card gets that the own text does not state.
	Around []ingest.Sanitized
	// Documents says that the cluster's Talos version has the newer documents.
	Documents bool
}

// CardList is the key of the old interface list, which is one value.
var CardList = Key{Pointer: "/machine/network/interfaces"}

const (
	linkConfig   = "LinkConfig"
	dhcp4Config  = "DHCPv4Config"
	dhcp6Config  = "DHCPv6Config"
	vethConfig   = "VethConfig"
	aliasConfig  = "LinkAliasConfig"
	entryName    = "interface"
	entrySelects = "deviceSelector"
)

// linkKinds are the documents that set up a link, each by its name. One of them, or a DHCP document,
// anywhere in a machine's configuration switches off the DHCP that Talos runs on every card by default.
var linkKinds = []string{linkConfig, "BondConfig", "BridgeConfig", "DummyLinkConfig", "MacVLANConfig", "VLANConfig",
	"VRFConfig", "VXLANConfig", vethConfig, "WireguardConfig"}

// CardUnsupported says why a card's address cannot be changed here yet, "" where it can. own is the
// place's own text, the zero value where it has none. A text that cannot be read as settings says nothing
// here: the comparison is to tell why it cannot be read.
func CardUnsupported(own ingest.Sanitized, around []ingest.Sanitized, name string) string {
	return OpenCards(own, around).Unsupported(name)
}

// CardTexts are a machine's texts, each parsed once, so that many cards can be asked of them.
type CardTexts struct {
	own           *editor
	around, every []*editor // every is for references, which a text that cannot be read as settings still counts
}

// OpenCards parses own, the zero value where the machine has no text of its own, and around.
func OpenCards(own ingest.Sanitized, around []ingest.Sanitized) CardTexts {
	mine, _ := opened(own)
	out := CardTexts{own: mine, every: []*editor{mine}}
	for _, t := range around {
		e, ok := opened(t)
		if ok {
			out.around = append(out.around, e)
		}
		out.every = append(out.every, e)
	}
	return out
}

// Unsupported is CardUnsupported over the opened texts.
func (t CardTexts) Unsupported(name string) string { return unsupported(t.own, t.around, name) }

// opened is a text that can be read as settings; the zero value is one with no document.
func opened(t ingest.Sanitized) (*editor, bool) {
	if t.Check() != nil {
		return &editor{embedded: map[*yaml.Node]string{}}, true
	}
	e, err := open(t)
	if err != nil {
		return &editor{embedded: map[*yaml.Node]string{}}, false
	}
	return e, true
}

// unsupported refuses every case in which writing the card would change more than this card.
func unsupported(own *editor, around []*editor, name string) string {
	mine := 0
	for _, entry := range own.entries() {
		if word(entry, entryName) == name {
			mine++
			if reads(entry, "ignore", true) {
				return "This machine's configuration tells Talos to leave this card alone, so it cannot be changed here."
			}
		}
	}
	// Talos adds the entries of every text together: a card chosen by hardware or by a second name, or a
	// VLAN inside another card's entry, can be this card whichever text holds it.
	for i, e := range append([]*editor{own}, around...) {
		who, way := "This machine's configuration", ""
		if i > 0 {
			who, way = "A library item", " Change it in that item."
		}
		if slices.ContainsFunc(e.docs, disguised) {
			return who + " writes a setting under a tag such as !!binary, which cannot be read here, so no card can be changed here yet." + way
		}
		for _, entry := range e.entries() {
			if value(entry, entrySelects) != nil {
				return who + " chooses a card by its hardware, not by its name, so no card can be changed here yet." + way
			}
			for _, v := range items(entry, "vlans") {
				var id uint16 // an entry without one is VLAN 0, and 0x0a is VLAN 10, as Talos decodes it
				if n := value(v, "vlanId"); n != nil && n.Decode(&id) != nil {
					continue
				}
				if nethelpers.VLANLinkName(word(entry, entryName), id) == name {
					return "This card is a VLAN inside another card's setting, which cannot be changed here yet."
				}
			}
		}
		for _, d := range e.docs {
			if d == nil {
				continue
			}
			switch kind := word(d, "kind"); {
			case kind == aliasConfig:
				return who + " gives a card a second name, so no card can be changed here yet." + way
			case kind == vethConfig && value(d, "peer") != nil && word(value(d, "peer"), "name") == name:
				return "This card is the other end of a virtual pair, which cannot be changed here yet."
			case i > 0 && switches(kind) && word(d, "$patch") == "delete":
				return "A library item removes a network setting, so a card cannot be changed here yet." + way
			}
		}
	}
	// A gateway typed anew cannot say which of two routes it takes, and with it which metric.
	twice := func(block *yaml.Node, to string) bool {
		var seen [2]bool
		for _, r := range items(block, "routes") {
			if six, ok := defaultRoute(r, to); ok {
				i := 0
				if six {
					i = 1
				}
				if seen[i] {
					return true
				}
				seen[i] = true
			}
		}
		return false
	}
	if twice(own.linkDoc(name), "destination") || slices.ContainsFunc(own.entries(), func(n *yaml.Node) bool {
		return word(n, entryName) == name && twice(n, "network")
	}) {
		return "This machine's configuration gives this card two default gateways of one kind, so the card cannot be changed here yet."
	}
	if mine > 1 {
		return "This machine's configuration lists this card twice, so it cannot be changed here yet."
	}
	if d := own.linkDoc(name); mine > 0 && (own.document(dhcp4Config, name) != nil || d != nil && (value(d, "addresses") != nil || value(d, "routes") != nil)) {
		return "This machine's configuration sets this card up both in its interface list and in newer documents, so the card cannot be changed here yet."
	}
	// What another text says of the card stays beside what is typed here: Talos adds the two together. A list
	// of the own text would win over another's whole, so the first one would take that one's cards.
	for _, e := range around {
		listed := slices.ContainsFunc(e.entries(), func(n *yaml.Node) bool { return word(n, entryName) == name })
		switch {
		case len(own.entries()) == 0 && len(e.entries()) > 0:
			return "A library item lists this machine's network cards, so a card cannot be changed here yet. Change it in that item."
		case listed || mine > 0 && (e.linkDoc(name) != nil || e.document(dhcp4Config, name) != nil):
			return "A library item also sets up this card, which cannot be changed here yet. Change it in that item."
		case !cardOnly(e.linkDoc(name)):
			return "A library item gives this card more than plain addresses and a plain gateway, so the card cannot be changed here yet. Change it in that item."
		}
	}
	return ""
}

// scalarTags are the tags of a value whose text is what Talos decodes; a date is read as its text.
var scalarTags = []string{"!!str", "!!int", "!!bool", "!!float", "!!null", "!!timestamp"}

// disguised reports whether n is, or holds, a node under a tag that is not of its kind, as !!binary, or
// !!null on a list: Talos then reads other than what stands there. An opened text has no alias left, and
// the place rules take no merge key and no document named by a reference.
func disguised(n *yaml.Node) bool {
	if n == nil || n.Tag == refTag {
		return false
	}
	switch n.Kind {
	case yaml.MappingNode:
		if n.ShortTag() != "!!map" {
			return true
		}
	case yaml.SequenceNode:
		if n.ShortTag() != "!!seq" {
			return true
		}
	default:
		return !slices.Contains(scalarTags, n.ShortTag())
	}
	return slices.ContainsFunc(n.Content, disguised)
}

// value is the one reader of a member of the network's settings: nil where it is left out or null, which
// Talos reads the same. A spelling that reads otherwise to Talos is refused before (disguised), and a
// reference is told apart by CardReference.
func value(block *yaml.Node, name string) *yaml.Node {
	if n := member(block, name); n != nil && n.ShortTag() != "!!null" {
		return n
	}
	return nil
}

// word is the text of the member of block at name, "" where there is none.
func word(block *yaml.Node, name string) string {
	if n := value(block, name); n != nil {
		return n.Value
	}
	return ""
}

// reads reports whether block gives the boolean want at name, as Talos decodes it.
func reads(block *yaml.Node, name string, want bool) bool {
	var b bool
	n := value(block, name)
	return n != nil && n.Decode(&b) == nil && b == want
}

// ConfiguresCards says whether a document of kind configures network cards.
func ConfiguresCards(kind string) bool { return switches(kind) || kind == aliasConfig }

// switches says whether a document of kind switches off the DHCP that Talos runs by default.
func switches(kind string) bool {
	return slices.Contains(linkKinds, kind) || kind == dhcp4Config || kind == dhcp6Config
}

// cardOnly reports whether the link document d gives no more in its two lists than a card's row states:
// addresses, and default routes that have nothing but their gateway. d can be nil.
func cardOnly(d *yaml.Node) bool {
	if d == nil {
		return true
	}
	for _, list := range []string{"addresses", "routes"} {
		l := value(d, list)
		if l == nil {
			continue
		}
		if l.Kind != yaml.SequenceNode {
			return false
		}
		for _, n := range l.Content {
			want, only := 1, "address"
			if list == "routes" {
				if _, byDefault := defaultRoute(n, "destination"); !byDefault {
					return false
				}
				only = "gateway"
				if value(n, "destination") != nil {
					want = 2
				}
			}
			set := 0 // a member written as null is one left out
			for i := 1; i < len(n.Content); i += 2 {
				if n.Content[i].ShortTag() != "!!null" {
					set++
				}
			}
			if set != want || value(n, only) == nil {
				return false
			}
		}
	}
	return true
}

// items are the entries of the list that block gives at name, nil for none.
func items(block *yaml.Node, name string) []*yaml.Node {
	if block != nil && block.Kind == yaml.MappingNode {
		if l := member(block, name); l != nil && l.Kind == yaml.SequenceNode {
			return l.Content
		}
	}
	return nil
}

// entries are the blocks of the old interface list.
func (e *editor) entries() []*yaml.Node {
	n, _ := e.list()
	if n == nil || n.Kind != yaml.SequenceNode {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(n.Content), func(c *yaml.Node) bool { return c.Kind != yaml.MappingNode })
}

// list is what stands where the old interface list does, and whether a reference stands for it, for one of
// its entries or for a block around it.
func (e *editor) list() (n *yaml.Node, covered bool) {
	at := e.find("")
	if at < 0 || e.docs[at] == nil {
		return nil, false
	}
	n = e.docs[at]
	for _, step := range []string{"machine", "network", "interfaces"} {
		if n = member(n, step); n == nil {
			return nil, covered
		}
		covered = covered || ingest.HoldsReference(n)
	}
	return n, covered || slices.ContainsFunc(n.Content, ingest.HoldsReference)
}

// document is the document of a kind that is named name, nil for none.
func (e *editor) document(kind, name string) *yaml.Node {
	for _, d := range e.docs {
		if d != nil && word(d, "kind") == kind && word(d, "name") == name {
			return d
		}
	}
	return nil
}

// linkDoc is the document that sets up the link name, nil for none.
func (e *editor) linkDoc(name string) *yaml.Node {
	for _, kind := range linkKinds {
		if d := e.document(kind, name); d != nil {
			return d
		}
	}
	return nil
}

// hasDocuments reports whether the texts give a document that switches off Talos's default DHCP, and the
// own text does not take it away again.
func hasDocuments(own *editor, around []*editor) bool {
	for _, e := range append([]*editor{own}, around...) {
		for _, d := range e.docs {
			if d == nil || !switches(word(d, "kind")) || word(d, "$patch") == "delete" {
				continue
			}
			if o := own.document(word(d, "kind"), word(d, "name")); o == nil || word(o, "$patch") != "delete" {
				return true
			}
		}
	}
	return false
}

// card writes c into the text, or says why the text has no room for it. stored is the own text as it
// stands: the form is chosen from the stored texts alone, so that the order of the changes says nothing.
func (e *editor) card(c *Card, stored *editor) string {
	var around []*editor
	for _, t := range c.Around {
		if o, ok := opened(t); ok {
			around = append(around, o)
		}
	}
	about := func(why string) string { return "card " + c.Name + ": " + why }
	if why := unsupported(stored, around, c.Name); why != "" {
		return about(why)
	}
	for _, r := range e.twice {
		if r.Key.Document == "" || strings.HasSuffix(r.Key.Document, "/"+c.Name) {
			return about("a document stands more than once in this place's own text")
		}
	}
	listed := slices.ContainsFunc(stored.entries(), func(n *yaml.Node) bool { return word(n, entryName) == c.Name })
	documents := !listed && (stored.linkDoc(c.Name) != nil || stored.document(dhcp4Config, c.Name) != nil ||
		c.Documents && hasDocuments(stored, around))
	if !documents {
		if why := e.cardEntry(c); why != "" {
			return about(why)
		}
		return ""
	}

	kind := linkConfig
	for _, o := range append([]*editor{stored}, around...) {
		if d := o.linkDoc(c.Name); d != nil {
			kind = word(d, "kind")
			break
		}
	}
	// A list that only another text gives counts for the machine, so what the row does not have is left
	// out by name.
	var gone []string
	for list, typed := range map[string]int{"addresses": len(c.Addresses), "routes": len(c.Gateways)} {
		if typed == 0 && slices.ContainsFunc(around, func(o *editor) bool { return len(items(o.linkDoc(c.Name), list)) > 0 }) {
			gone = append(gone, list)
		}
	}
	slices.Sort(gone)
	d := e.document(kind, c.Name)
	switch {
	case d != nil && word(d, "$patch") == "delete":
		return about(kind + " is left out as a whole by this place's own text")
	case d == nil && (len(c.Addresses) > 0 || len(c.Gateways) > 0 || !c.DHCP || len(gone) > 0):
		d = e.newDocument(kind, c.Name)
	}
	if d != nil {
		cardDocument(d, c)
		for _, list := range gone {
			if member(d, list) == nil {
				put(d, list, deletion())
			}
		}
	}
	e.cardDHCP(c, slices.ContainsFunc(around, func(o *editor) bool {
		n := o.document(dhcp4Config, c.Name)
		return n != nil && word(n, "$patch") != "delete"
	}))
	return ""
}

// newDocument adds a document of a kind that is named name; both are "" for the configuration itself.
func (e *editor) newDocument(kind, name string) *yaml.Node {
	id := ""
	if kind != "" {
		id = kind + "/" + name // as documentID names it: the name stands as it is
	}
	d := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, s := range ingest.DocumentHead(id) {
		d.Content = append(d.Content, str(s))
	}
	e.docs = append(e.docs, d)
	return d
}

func (e *editor) dropDocument(kind, name string) {
	if d := e.document(kind, name); d != nil {
		e.docs[slices.Index(e.docs, d)] = nil
	}
}

// cardDHCP writes the DHCPv4 choice as the newer documents state it. given says that another text
// switches DHCPv4 on for the card.
func (e *editor) cardDHCP(c *Card, given bool) {
	d := e.document(dhcp4Config, c.Name)
	switch {
	case c.DHCP && d == nil:
		e.newDocument(dhcp4Config, c.Name)
	case c.DHCP:
		if word(d, "$patch") == "delete" {
			drop(d, member(d, "$patch"))
		}
	case given:
		if d == nil {
			d = e.newDocument(dhcp4Config, c.Name)
		}
		put(d, "$patch", str("delete"))
	default:
		e.dropDocument(dhcp4Config, c.Name)
	}
}

// cardEntry writes the card into the old interface list.
func (e *editor) cardEntry(c *Card) string {
	at := e.find("")
	if at < 0 {
		e.newDocument("", "")
		at = len(e.docs) - 1
	}
	n := e.docs[at]
	for i, step := range []string{"machine", "network", "interfaces"} {
		if word(n, "$patch") == "delete" {
			return "this place's own text leaves out the network as a whole"
		}
		child := member(n, step)
		if child == nil || child.ShortTag() == "!!null" {
			child = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			if i == 2 {
				child = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			}
			put(n, step, child)
		}
		n = child
	}
	if n.Kind != yaml.SequenceNode {
		return "this place's own text gives no list of network cards there"
	}
	var entry *yaml.Node
	for _, m := range n.Content {
		if m.Kind == yaml.MappingNode && word(m, entryName) == c.Name {
			entry = m
		}
	}
	if entry == nil {
		entry = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{str(entryName), str(c.Name)}}
		n.Content = append(n.Content, entry)
		n.Style = 0
	}
	remove(entry, "cidr") // the older spelling of one address
	var addresses []*yaml.Node
	for _, a := range c.Addresses {
		addresses = append(addresses, str(a.String()))
	}
	putList(entry, "addresses", addresses)
	cardRoutes(entry, "network", c)

	options := member(entry, "dhcpOptions")
	switch {
	case c.DHCP:
		// Switching DHCP on does not switch DHCPv6 on where it was off.
		if options != nil && reads(options, "ipv6", true) && !reads(entry, "dhcp", true) {
			put(options, "ipv6", boolean(false))
		}
		put(entry, "dhcp", boolean(true))
		if options != nil && reads(options, "ipv4", false) {
			remove(options, "ipv4")
			if len(options.Content) == 0 {
				remove(entry, "dhcpOptions")
			}
		}
	case options != nil && reads(options, "ipv6", true) && reads(entry, "dhcp", true):
		put(options, "ipv4", boolean(false)) // DHCPv6 stays
	case member(entry, "dhcp") != nil:
		put(entry, "dhcp", boolean(false))
	}
	return ""
}

// cardDocument writes the addresses and gateways into a link document. An address that stays keeps its
// other members.
func cardDocument(d *yaml.Node, c *Card) {
	old := items(d, "addresses")
	var addresses []*yaml.Node
	for _, a := range c.Addresses {
		item := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: []*yaml.Node{str("address"), str(a.String())}}
		for _, o := range old {
			if p, err := netip.ParsePrefix(word(o, "address")); err == nil && p == a {
				item = o
			}
		}
		addresses = append(addresses, item)
	}
	putList(d, "addresses", addresses)
	cardRoutes(d, "destination", c)
}

// cardRoutes makes the default routes of a card the gateways of c, and keeps every other route. to is
// the member that names a route's destination. A default route that stays keeps its other members, but
// not a source address that the card no longer has.
func cardRoutes(block *yaml.Node, to string, c *Card) {
	var out []*yaml.Node
	rest := slices.Clone(c.Gateways)
	for _, r := range items(block, "routes") {
		six, ok := defaultRoute(r, to)
		if !ok {
			out = append(out, r)
			continue
		}
		i := slices.IndexFunc(rest, func(g netip.Addr) bool { return g.Is6() == six })
		if i < 0 {
			continue
		}
		put(r, "gateway", str(rest[i].String()))
		rest = slices.Delete(rest, i, i+1)
		if s, err := netip.ParseAddr(word(r, "source")); err == nil &&
			!slices.ContainsFunc(c.Addresses, func(p netip.Prefix) bool { return p.Addr() == s }) {
			remove(r, "source")
		}
		out = append(out, r)
	}
	for _, g := range rest {
		r := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		if to == "network" {
			every := netip.PrefixFrom(netip.IPv4Unspecified(), 0)
			if g.Is6() {
				every = netip.PrefixFrom(netip.IPv6Unspecified(), 0)
			}
			put(r, to, str(every.String()))
		}
		put(r, "gateway", str(g.String()))
		out = append(out, r)
	}
	putList(block, "routes", out)
}

// defaultRoute reports whether a route of the main table takes every destination, and whether of IPv6,
// as Talos reads it.
func defaultRoute(r *yaml.Node, to string) (six, ok bool) {
	if r.Kind != yaml.MappingNode {
		return false, false
	}
	// No table, and the unspecified one, are the main table, whose number Talos also takes.
	if t := word(r, "table"); t != "" && t != "254" {
		if table, err := nethelpers.RoutingTableString(t); err != nil || table != nethelpers.TableMain && table != nethelpers.TableUnspec {
			return false, false
		}
	}
	destination := word(r, to)
	if destination != "" {
		p, err := netip.ParsePrefix(destination)
		if err != nil || p.Bits() != 0 {
			return false, false
		}
		six = p.Addr().Is6()
	}
	g, err := netip.ParseAddr(word(r, "gateway"))
	return six || err == nil && g.Is6(), true
}

// cardKeys are the settings of a text that state the card name.
func cardKeys(e *editor, name string) []Key {
	var out []Key
	if slices.ContainsFunc(e.entries(), func(n *yaml.Node) bool { return word(n, entryName) == name }) {
		out = append(out, CardList)
	}
	if d := e.linkDoc(name); d != nil {
		id := documentID(d)
		switch {
		case onlyNames(d, id):
			out = append(out, Key{Document: id})
		default:
			for _, m := range []string{"addresses", "routes"} {
				if member(d, m) != nil {
					out = append(out, Key{Document: id, Pointer: "/" + m})
				}
			}
		}
	}
	if d := e.document(dhcp4Config, name); d != nil {
		out = append(out, Key{Document: documentID(d)})
	}
	return out
}

// CardKeys are the settings that state the card name in any of texts.
func CardKeys(name string, texts ...ingest.Sanitized) []Key {
	var out []Key
	for _, t := range texts {
		e, _ := opened(t)
		out = append(out, cardKeys(e, name)...)
	}
	slices.SortFunc(out, Key.compare)
	return slices.Compact(out)
}

// CardReference reports whether one of texts holds a reference in what states the addresses, routes or
// DHCP of the card name. The rest of the card's blocks stays as it is, so a key there is no matter.
func CardReference(texts []ingest.Sanitized, name string) bool {
	return len(texts) > 0 && OpenCards(texts[0], texts[1:]).Reference(name)
}

// Reference is CardReference over the opened texts.
func (t CardTexts) Reference(name string) bool {
	every := t.asRead()
	// Under a second name, in whichever text it stands, what any setting states can be this card's.
	aliased := slices.ContainsFunc(every, func(e *editor) bool {
		return slices.ContainsFunc(e.docs, func(d *yaml.Node) bool { return d != nil && word(d, "kind") == aliasConfig })
	})
	return slices.ContainsFunc(every, func(e *editor) bool { return e.reference(name, aliased) })
}

// Mentions reports whether one of the texts holds name, as a key or a value of whatever.
func (t CardTexts) Mentions(name string) bool {
	var holds func(n *yaml.Node) bool
	holds = func(n *yaml.Node) bool {
		return n != nil && (n.Kind == yaml.ScalarNode && n.Value == name || slices.ContainsFunc(n.Content, holds))
	}
	return slices.ContainsFunc(t.asRead(), func(e *editor) bool { return slices.ContainsFunc(e.docs, holds) })
}

// asRead is every text as Talos reads it: a scalar or a key written in base64 stands decoded. The names,
// kinds and numbers that a card is told by are compared over this, in a waiting text as in a stored one.
func (t CardTexts) asRead() []*editor {
	var read func(n *yaml.Node) *yaml.Node
	read = func(n *yaml.Node) *yaml.Node {
		if n == nil {
			return nil
		}
		out := *n
		var s string
		if n.Kind == yaml.ScalarNode && n.ShortTag() == "!!binary" && n.Decode(&s) == nil {
			out.Tag, out.Value = "!!str", s
		}
		out.Content = make([]*yaml.Node, len(n.Content))
		for i, c := range n.Content {
			out.Content[i] = read(c)
		}
		return &out
	}
	every := make([]*editor, len(t.every))
	for i, e := range t.every {
		every[i] = &editor{}
		for _, d := range e.docs {
			every[i].docs = append(every[i].docs, read(d))
		}
	}
	return every
}

// stated is the member of block at name where it can state something: not left out, null or empty, and of
// DHCP's options not DHCPv6's identifier, which is all that the form does not write.
func stated(block *yaml.Node, name string) *yaml.Node {
	v := value(block, name)
	if v != nil && name == "dhcpOptions" && v.Kind == yaml.MappingNode {
		v = &yaml.Node{Kind: v.Kind, Tag: v.Tag, Content: slices.Clone(v.Content)}
		remove(v, "duidv6")
	}
	if v == nil || v.Kind != yaml.ScalarNode && len(v.Content) == 0 {
		return nil
	}
	return v
}

// reference reports whether this text holds a reference in what states the addresses, routes or DHCPv4 of
// the card name: its entry of the old list, a VLAN inside another card's entry, the link documents, its
// DHCPv4 document or the other end of a virtual pair. Where it cannot be told which card a setting states,
// as for a card chosen by its hardware, it counts for every card.
func (e *editor) reference(name string, aliased bool) bool {
	holds := func(block *yaml.Node, members ...string) bool {
		return slices.ContainsFunc(members, func(m string) bool {
			v := stated(block, m)
			return v != nil && referenceIn(v)
		})
	}
	named := func(block *yaml.Node) bool { return aliased || word(block, "name") == name }
	if _, covered := e.list(); covered {
		return true
	}
	states := []string{"addresses", "cidr", "routes", "dhcp", "dhcpOptions"}
	for _, entry := range e.entries() {
		// Which card an entry named by a reference is cannot be told.
		if holds(entry, entryName) {
			return true
		}
		every := aliased || value(entry, entrySelects) != nil
		if (every || word(entry, entryName) == name) && (holds(entry, states...) || holds(entry, "ignore")) {
			return true
		}
		vlans := member(entry, "vlans")
		if vlans == nil {
			continue
		}
		if ingest.HoldsReference(vlans) || slices.ContainsFunc(vlans.Content, ingest.HoldsReference) {
			return true
		}
		for _, v := range items(entry, "vlans") {
			if holds(v, "vlanId") {
				if slices.ContainsFunc(states, func(m string) bool { return stated(v, m) != nil }) {
					return true
				}
				continue
			}
			var id uint16 // as unsupported reads it
			if n := value(v, "vlanId"); n != nil && n.Decode(&id) != nil {
				continue
			}
			if (every || nethelpers.VLANLinkName(word(entry, entryName), id) == name) && holds(v, states...) {
				return true
			}
		}
	}
	return slices.ContainsFunc(e.docs, func(d *yaml.Node) bool {
		if d == nil {
			return false
		}
		kind := word(d, "kind")
		if slices.Contains(linkKinds, kind) && named(d) && holds(d, "addresses", "routes") {
			return true
		}
		if kind == dhcp4Config && named(d) && referenceIn(d) {
			return true
		}
		// The other end of a virtual pair states its addresses and routes in the pair's document. Which card
		// an other end named by a reference is cannot be told.
		peer := value(d, "peer")
		return kind == vethConfig && peer != nil && (named(peer) && holds(peer, "addresses", "routes") ||
			holds(peer, "name") && (stated(peer, "addresses") != nil || stated(peer, "routes") != nil))
	})
}

func boolean(b bool) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(b)}
}

// remove takes a member out of a block, by its name.
func remove(block *yaml.Node, key string) {
	if v := member(block, key); v != nil {
		drop(block, v)
	}
}

// putList sets a list of a block, and takes the member out where the list is empty: an empty list is one
// that another place's list would differ from.
func putList(block *yaml.Node, key string, items []*yaml.Node) {
	if len(items) == 0 {
		remove(block, key)
		return
	}
	put(block, key, &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: items})
}
