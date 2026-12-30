package api

import (
	"encoding/base64"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/config/configloader"

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
	"github.com/ginsys/bronzeward/internal/places/placestest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// shapedText is one text with every member of a card that the change reads, each written plain unless
// shaped names it.
type shapedText struct {
	field, shape string
	env          []string // the anchors that the aliases point at
}

// spellings are the ways a member can be written; "" leaves it out.
var spellings = []string{"absent", "null", "empty", "plain", "quoted", "alias", "binary", "reference", "reference above", "null tag"}

// scalar writes the member name with the plain value v.
func (s *shapedText) scalar(name, v string) string {
	if name != s.field {
		return name + ": " + v
	}
	switch s.shape {
	case "absent":
		return ""
	case "null":
		return name + ": null"
	case "empty":
		return name + `: ""`
	case "quoted":
		return name + `: "` + v + `"`
	case "alias":
		s.env = append(s.env, "A: &a "+v)
		return name + ": *a"
	case "binary":
		return name + ": !!binary " + base64.StdEncoding.EncodeToString([]byte(v))
	case "reference":
		return name + ": !bwref r"
	}
	return name + ": " + v
}

// tagged writes the block name under a null tag where field names it, which Talos reads all the same.
func (s *shapedText) tagged(field, name, value string) string {
	if s.shape == "null tag" && s.field == field {
		return name + ": !!null " + value
	}
	return name + ": " + value
}

// list writes the member name with its items.
func (s *shapedText) list(name string, items ...string) string {
	all := name + ": [" + strings.Join(items, ", ") + "]"
	if name != s.field {
		return all
	}
	switch s.shape {
	case "absent":
		return ""
	case "null":
		return name + ": null"
	case "empty":
		return name + ": []"
	case "quoted":
		return name + `: "` + strings.Join(items, " ") + `"`
	case "alias":
		return name + ": [&b " + items[0] + ", *b]"
	case "binary":
		return name + ": !!binary " + base64.StdEncoding.EncodeToString([]byte(items[0]))
	case "reference":
		return name + ": !bwref r"
	case "null tag":
		return name + ": !!null [" + strings.Join(items, ", ") + "]"
	}
	return all
}

// block is a flow mapping of the members that are not left out.
func block(members ...string) string {
	return "{" + strings.Join(slices.DeleteFunc(members, func(m string) bool { return m == "" }), ", ") + "}"
}

// above replaces the whole member by a reference where field is one inside it.
func (s *shapedText) above(member, rendered string, inside ...string) string {
	if s.shape == "reference above" && slices.Contains(inside, s.field) {
		return member + ": !bwref r"
	}
	return rendered
}

func (s *shapedText) oldList() string {
	route := block(s.scalar("network", "0.0.0.0/0"), s.scalar("gateway", "192.0.2.1"))
	entry := block(s.scalar("interface", "eth0"), "mtu: 9000", s.scalar("dhcp", "true"), s.scalar("ignore", "false"),
		s.scalar("deviceSelector", "null"), s.list("addresses", "192.0.2.5/24"),
		s.above("routes", s.list("routes", route, "{network: 10.0.0.0/8, gateway: 192.0.2.254, metric: 5}"), "network", "gateway"))
	network := s.above("network", s.tagged("netblock", "network", "{"+s.tagged("interfaces", "interfaces", "["+entry+", {interface: eth1, addresses: [198.51.100.9/24], dhcp: true}]")+"}"),
		"interface", "dhcp", "ignore", "deviceSelector", "addresses", "routes")
	env := ""
	if len(s.env) > 0 {
		env = "  env: {" + strings.Join(s.env, ", ") + "}\n"
	}
	return "version: v1alpha1\nmachine:\n  type: worker\n" + env + "  " + network + "\n"
}

// document is a LinkConfig of eth0 beside one of eth1, without the v1alpha1 document before them.
func (s *shapedText) document() string {
	route := block(s.scalar("destination", "0.0.0.0/0"), s.scalar("gateway", "192.0.2.1"), s.scalar("table", "main"))
	lines := []string{"apiVersion: v1alpha1", "kind: LinkConfig", s.scalar("name", "eth0"), "mtu: 9000",
		s.above("addresses", s.list("addresses", block(s.scalar("address", "192.0.2.5/24"))), "address"),
		s.above("routes", s.list("routes", route, "{destination: 10.0.0.0/8, gateway: 192.0.2.254, metric: 5}"), "destination", "gateway", "table")}
	return strings.Join(slices.DeleteFunc(lines, func(l string) bool { return l == "" }), "\n") +
		"\n---\napiVersion: v1alpha1\nkind: LinkConfig\nname: eth1\naddresses: [{address: 198.51.100.9/24}]\n"
}

// rest is what Talos reads of the card name that a row does not state.
func rest(t *testing.T, text ingest.Sanitized, name string) string {
	t.Helper()
	cfg, err := configloader.NewFromBytes(text.Documents())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	if m := cfg.Machine(); m != nil {
		for _, d := range m.Network().Devices() {
			if d.Interface() != name {
				continue
			}
			if six := d.DHCP() && d.DHCPOptions().IPv6(); d.MTU() != 0 || d.Ignore() || six {
				out = append(out, fmt.Sprintf("mtu %d, ignore %v, dhcp6 %v", d.MTU(), d.Ignore(), six))
			}
			for _, r := range d.Routes() {
				if r.Network() != "" && !strings.HasSuffix(r.Network(), "/0") {
					out = append(out, fmt.Sprintf("route %s via %s metric %d", r.Network(), r.Gateway(), r.Metric()))
				}
			}
		}
	}
	for _, l := range cfg.NetworkCommonLinkConfigs() {
		if l.Name() != name {
			continue
		}
		if m, ok := l.MTU().Get(); ok {
			out = append(out, fmt.Sprintf("link mtu %d", m))
		}
		for _, r := range l.Routes() {
			if d, ok := r.Destination().Get(); ok && d.Bits() > 0 {
				metric, _ := r.Metric().Get()
				out = append(out, fmt.Sprintf("route %s metric %d", d, metric))
			}
		}
	}
	slices.Sort(out)
	return strings.Join(out, "\n")
}

// Every member that the change reads, in every spelling: a write that is taken gives the card exactly the
// row's addresses, gateway and DHCPv4 as Talos reads the composed text, and leaves everything else.
func TestEditCardSpellings(t *testing.T) {
	// composed is what the machine gets, false where it gets nothing that can be read.
	composed := func(own, library ingest.Sanitized) (ingest.Sanitized, bool) {
		t.Helper()
		keys := map[string]string{"r": "secret/r@1"}
		texts := []places.Text{{At: places.Place{Kind: places.One, Name: "walnut"}, Own: true, Body: own, Keys: keys}}
		if len(library.Documents()) > 0 {
			texts = append(texts, places.Text{At: places.Place{Kind: places.All}, Body: library, Keys: keys})
		}
		res, err := places.Decide(places.Machine{Name: "walnut", Role: "worker"}, nil, texts)
		if err != nil || len(res.Refusals) > 0 {
			return ingest.Sanitized{}, false
		}
		text, written, err := res.WriteOut()
		if err != nil {
			return ingest.Sanitized{}, false
		}
		var preview compile.Preview
		out, err := preview.Compose([]compile.Part{{Text: text, Keys: written}})
		if err != nil {
			return ingest.Sanitized{}, false
		}
		return out.Text, true
	}
	// today is what the machine gets as the texts stand, by today's order and by no code of the card's.
	today := func(own, library ingest.Sanitized) (ingest.Sanitized, bool) {
		var parts []compile.Part
		for _, t := range []ingest.Sanitized{own, library} {
			if len(t.Documents()) > 0 {
				parts = append(parts, compile.Part{Text: t, Keys: map[string]string{"r": "secret/r@1"}})
			}
		}
		var preview compile.Preview
		out, err := preview.Compose(parts)
		return out.Text, err == nil
	}
	stored := func(text string) (ingest.Sanitized, bool) {
		decl := ingest.Declarations{References: map[string]ingest.Reference{}}
		if strings.Contains(text, "!bwref r") {
			decl.References["r"] = ingest.Reference{Kind: provider.KindString, Version: 1}
		}
		s, err := ingest.Stored(text, decl)
		return s, err == nil
	}
	// The old list's route has no table in Talos.
	oldFields := []string{"interface", "addresses", "routes", "network", "gateway", "dhcp", "ignore", "deviceSelector", "interfaces", "netblock"}
	docFields := []string{"name", "addresses", "address", "routes", "destination", "gateway", "table"}
	rows := []cardText{{list(), list(), false}, {list("203.0.113.10/24"), list("203.0.113.1"), false}, {list(), list(), true}}
	taken, seen := 0, map[string]int{}
	for where, fields := range map[string][]string{"own list": oldFields, "own document": docFields, "library document": docFields} {
		for _, field := range fields {
			for _, shape := range spellings {
				s := &shapedText{field: field, shape: shape}
				var own, library string
				switch where {
				case "own list":
					own = s.oldList()
				case "own document":
					own = "version: v1alpha1\nmachine:\n  type: worker\n---\n" + s.document()
				default:
					own, library = "version: v1alpha1\nmachine:\n  type: worker\n", s.document()
				}
				name := strings.Join([]string{where, field, shape}, ", ")
				ownText, ok := stored(own)
				libraryText, libraryOK := ingest.Sanitized{}, true
				if library != "" {
					libraryText, libraryOK = stored(library)
				}
				if !ok || !libraryOK {
					seen["not a stored text"]++
					continue
				}
				if _, readable := composed(ownText, libraryText); !readable {
					seen["not read as places"]++
					continue
				}
				before, ok := today(ownText, libraryText)
				if !ok {
					seen["composes to nothing"]++
					continue
				}
				if _, err := configloader.NewFromBytes(before.Documents()); err != nil {
					seen["Talos does not load it"]++
					continue
				}
				for n, row := range rows {
					c, err := parseCard(row)
					if err != nil {
						t.Fatal(err)
					}
					c.Name, c.Documents = "eth0", true
					c.Around = []ingest.Sanitized{libraryText}
					texts := []ingest.Sanitized{ownText, libraryText}
					out, unfit, err := places.Edit(ownText, []places.Change{{Act: places.ActSet, Key: places.CardList, Card: &c}})
					if err != nil {
						t.Errorf("%s: %v", name, err)
						continue
					}
					if len(unfit) > 0 || places.CardReference(texts[:1+min(1, len(library))], "eth0") {
						seen["refused"]++
						continue
					}
					if cardKeeps(&cardCheck{at: places.Machine{Name: "walnut", Role: "worker"}, texts: stored2(ownText, libraryText)}, c) != "" {
						seen["not kept"]++
						continue
					}
					after, ok := composed(out, libraryText)
					if !ok {
						seen["left to the rules"]++
						continue
					}
					taken++
					card, others := split(placestest.TalosReads(t, after), "eth0 ")
					_, was := split(placestest.TalosReads(t, before), "eth0 ")
					var want []string
					for _, a := range c.Addresses {
						want = append(want, "eth0 address "+a.String())
					}
					for _, g := range c.Gateways {
						want = append(want, "eth0 route default via "+g.String())
					}
					if c.DHCP {
						want = append(want, "eth0 dhcp4")
					}
					stated := slices.DeleteFunc(card, func(line string) bool {
						return strings.Contains(line, " dhcp6") || strings.Contains(line, " route ") && !strings.Contains(line, " route default ")
					})
					slices.Sort(want)
					if !slices.Equal(stated, want) || !slices.Equal(others, was) || rest(t, after, "eth0") != rest(t, before, "eth0") {
						t.Errorf("%s, row %s: card %q want %q; others %q were %q; rest %q was %q", name, strconv.Itoa(n),
							stated, want, others, was, rest(t, after, "eth0"), rest(t, before, "eth0"))
					}
				}
			}
		}
	}
	t.Log("taken", taken, seen)
	// Far below the writes that are taken today, a form is refused as a whole.
	if taken < 200 {
		t.Errorf("only %d writes were taken", taken)
	}
}

// stored2 is a machine's own text and a library item beside it, where there is one.
func stored2(own, library ingest.Sanitized) []placedText {
	keys := map[string]string{"r": "secret/r@1"}
	texts := []placedText{{Text: places.Text{At: places.Place{Kind: places.One, Name: "walnut"}, Own: true, Body: own, Keys: keys}}}
	if len(library.Documents()) > 0 {
		texts = append(texts, placedText{Text: places.Text{At: places.Place{Kind: places.All}, Body: library, Keys: keys}})
	}
	return texts
}

// split parts the lines of one card from the others.
func split(read, card string) (of, others []string) {
	for _, line := range strings.Split(read, "\n") {
		if strings.HasPrefix(line, card) {
			of = append(of, line)
		} else {
			others = append(others, line)
		}
	}
	return of, others
}
