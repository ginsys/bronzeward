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
	entryName    = "interface"
	entrySelects = "deviceSelector"
)

// linkKinds are the documents that set up a link, each by its name. One of them, or a DHCP document,
// anywhere in a machine's configuration switches off the DHCP that Talos runs on every card by default.
var linkKinds = []string{linkConfig, "BondConfig", "BridgeConfig", "DummyLinkConfig", "MacVLANConfig", "VLANConfig",
	"VRFConfig", "VXLANConfig", vethConfig, "WireguardConfig"}

// CardUnsupported says why a card's address cannot be changed here yet, "" where it can. own is the
// place's own text, the zero value where it has none. noGateway says that the change gives no gateway.
// A text that cannot be read as settings says nothing here: the comparison is to tell why it cannot be
// read.
func CardUnsupported(own ingest.Sanitized, around []ingest.Sanitized, name string, noGateway bool) string {
	mine, _ := opened(own)
	var others []*editor
	for _, t := range around {
		if e, ok := opened(t); ok {
			others = append(others, e)
		}
	}
	return unsupported(mine, others, name, noGateway)
}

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

func unsupported(own *editor, around []*editor, name string, noGateway bool) string {
	mine, selects := 0, false
	for _, entry := range own.entries() {
		if field(entry, entryName) == name {
			mine++
			if field(entry, "ignore") == "true" {
				return "This machine's configuration tells Talos to leave this card alone, so it cannot be changed here."
			}
		}
	}
	// Talos adds the entries of every text together: a card chosen by hardware, or a VLAN inside another
	// card's entry, can be this card whichever text holds it.
	for _, e := range append([]*editor{own}, around...) {
		for _, entry := range e.entries() {
			selects = selects || member(entry, entrySelects) != nil
			for _, v := range items(entry, "vlans") {
				var id uint16 // an entry without one is VLAN 0, and 0x0a is VLAN 10, as Talos decodes it
				if n := member(v, "vlanId"); n != nil && n.Decode(&id) != nil {
					continue
				}
				if nethelpers.VLANLinkName(field(entry, entryName), id) == name {
					return "This card is a VLAN inside another card's setting, which cannot be changed here yet."
				}
			}
		}
	}
	switch {
	case mine > 1:
		return "This machine's configuration lists this card twice, so it cannot be changed here yet."
	case mine == 0 && selects:
		return "This machine's configuration chooses a card by its hardware, not by its name, so the card cannot be changed here yet."
	}
	for _, e := range append([]*editor{own}, around...) {
		for _, d := range e.docs {
			if field(d, "kind") == vethConfig {
				if peer := member(d, "peer"); peer != nil && field(peer, "name") == name {
					return "This card is the other end of a virtual pair, which cannot be changed here yet."
				}
			}
		}
	}
	// What another text says of the card stays beside what is typed here: Talos adds the two together.
	for _, e := range around {
		listed := slices.ContainsFunc(e.entries(), func(n *yaml.Node) bool { return field(n, entryName) == name })
		if listed || mine > 0 && (e.linkDoc(name) != nil || e.document(dhcp4Config, name) != nil) {
			return "A library item also sets up this card, which cannot be changed here yet."
		}
		// A gateway of another text goes only with that text's whole list of routes.
		if gateway, other := routes(e.linkDoc(name)); noGateway && gateway && other {
			return "A library item gives this card a default route and other routes in one list, so its gateway cannot be taken away here yet."
		}
	}
	return ""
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

// routes says whether the link document d gives a default route, and whether it gives another route.
func routes(d *yaml.Node) (gateway, other bool) {
	for _, r := range items(d, "routes") {
		if _, ok := defaultRoute(r, "destination"); ok {
			gateway = true
		} else {
			other = true
		}
	}
	return gateway, other
}

// entries are the blocks of the old interface list.
func (e *editor) entries() []*yaml.Node {
	at := e.find("")
	if at < 0 || e.docs[at] == nil {
		return nil
	}
	n := e.docs[at]
	for _, step := range []string{"machine", "network", "interfaces"} {
		if n = member(n, step); n == nil {
			return nil
		}
	}
	if n.Kind != yaml.SequenceNode {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(n.Content), func(c *yaml.Node) bool { return c.Kind != yaml.MappingNode })
}

// document is the document of a kind that is named name, nil for none.
func (e *editor) document(kind, name string) *yaml.Node {
	for _, d := range e.docs {
		if d != nil && field(d, "kind") == kind && field(d, "name") == name {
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

// hasDocuments reports whether a text holds a document that switches off Talos's default DHCP.
func (e *editor) hasDocuments() bool {
	return slices.ContainsFunc(e.docs, func(d *yaml.Node) bool {
		kind := ""
		if d != nil && field(d, "$patch") != "delete" {
			kind = field(d, "kind")
		}
		return slices.Contains(linkKinds, kind) || kind == dhcp4Config || kind == dhcp6Config
	})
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
	if why := unsupported(stored, around, c.Name, len(c.Gateways) == 0); why != "" {
		return about(why)
	}
	for _, r := range e.twice {
		if r.Key.Document == "" || strings.HasSuffix(r.Key.Document, "/"+escape.Replace(c.Name)) {
			return about("a document stands more than once in this place's own text")
		}
	}
	listed := slices.ContainsFunc(stored.entries(), func(n *yaml.Node) bool { return field(n, entryName) == c.Name })
	documents := !listed && (stored.linkDoc(c.Name) != nil || stored.document(dhcp4Config, c.Name) != nil ||
		c.Documents && slices.ContainsFunc(append([]*editor{stored}, around...), (*editor).hasDocuments))
	if !documents {
		if why := e.cardEntry(c); why != "" {
			return about(why)
		}
		// The text can state the card in both forms: what the list now says stands in it alone.
		if !listed {
			return ""
		}
		if d := e.linkDoc(c.Name); d != nil {
			cardDocument(d, &Card{})
		}
		e.dropDocument(dhcp4Config, c.Name)
		return ""
	}

	kind := linkConfig
	for _, o := range append([]*editor{stored}, around...) {
		if d := o.linkDoc(c.Name); d != nil {
			kind = field(d, "kind")
			break
		}
	}
	// A list that only another text gives counts for the machine, so what the row does not have is left
	// out by name.
	given, gateway := false, false
	for _, o := range around {
		n := o.linkDoc(c.Name)
		byDefault, _ := routes(n)
		given, gateway = given || len(items(n, "addresses")) > 0, gateway || byDefault
	}
	var gone []string
	if given && len(c.Addresses) == 0 {
		gone = append(gone, "addresses")
	}
	if gateway && len(c.Gateways) == 0 {
		gone = append(gone, "routes")
	}
	d := e.document(kind, c.Name)
	switch {
	case d != nil && field(d, "$patch") == "delete":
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
		return n != nil && field(n, "$patch") != "delete"
	}))
	return ""
}

// newDocument adds a document of a kind that is named name; both are "" for the configuration itself.
func (e *editor) newDocument(kind, name string) *yaml.Node {
	id := ""
	if kind != "" {
		id = kind + "/" + escape.Replace(name)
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
		if field(d, "$patch") == "delete" {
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
		if field(n, "$patch") == "delete" {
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
		if m.Kind == yaml.MappingNode && field(m, entryName) == c.Name {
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
		if options != nil && field(options, "ipv6") == "true" && field(entry, "dhcp") != "true" {
			put(options, "ipv6", boolean(false))
		}
		put(entry, "dhcp", boolean(true))
		if options != nil && field(options, "ipv4") == "false" {
			remove(options, "ipv4")
			if len(options.Content) == 0 {
				remove(entry, "dhcpOptions")
			}
		}
	case options != nil && field(options, "ipv6") == "true" && field(entry, "dhcp") == "true":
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
			if p, err := netip.ParsePrefix(field(o, "address")); err == nil && p == a {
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
		if s, err := netip.ParseAddr(field(r, "source")); err == nil &&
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
	if r.Kind != yaml.MappingNode || !slices.Contains([]string{"", "main", "254"}, field(r, "table")) {
		return false, false
	}
	destination := field(r, to)
	if destination != "" {
		p, err := netip.ParsePrefix(destination)
		if err != nil || p.Bits() != 0 {
			return false, false
		}
		six = p.Addr().Is6()
	}
	g, err := netip.ParseAddr(field(r, "gateway"))
	return six || err == nil && g.Is6(), true
}

// cardKeys are the settings of a text that state the card name.
func cardKeys(e *editor, name string) []Key {
	var out []Key
	if slices.ContainsFunc(e.entries(), func(n *yaml.Node) bool { return field(n, entryName) == name }) {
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
	holds := func(block *yaml.Node, members ...string) bool {
		return slices.ContainsFunc(members, func(m string) bool {
			v := member(block, m)
			return v != nil && referenceIn(v)
		})
	}
	for _, t := range texts {
		e, _ := opened(t)
		for _, entry := range e.entries() {
			if field(entry, entryName) == name && holds(entry, "addresses", "cidr", "routes", "dhcp", "dhcpOptions") {
				return true
			}
		}
		if d := e.linkDoc(name); d != nil && holds(d, "addresses", "routes") {
			return true
		}
		if d := e.document(dhcp4Config, name); d != nil && referenceIn(d) {
			return true
		}
	}
	return false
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
