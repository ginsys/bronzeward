package api

import (
	"slices"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"github.com/siderolabs/talos/pkg/machinery/config/validation"

	"github.com/ginsys/bronzeward/internal/places"
)

// The warnings of the comparison (persistence-api.md §3.7).

const (
	twoGatewaysSaid = "two-default-gateways: Two cards have a default gateway of the same priority (IPv4): eth0 and eth1. " +
		"Only one is used. Take one away or give one another metric."
	noAddressSaid = "no-address: No card gets an address from these settings: this machine would leave the network."
	todaySaid     = " This is so today already."
)

// warned is each warning of an answer: its kind and sentence.
func warned(b comparisonBody) []string {
	var out []string
	for _, w := range b.Warnings {
		out = append(out, w.Kind+": "+w.Message)
	}
	return out
}

func link(name, body string) string { return yamlDoc("LinkConfig", "name: "+name+"\n"+body) }

func gateway(name, more string) string {
	return link(name, "addresses: [{address: 192.0.2.10/24}]\nroutes:\n  - {gateway: 192.0.2.1"+more+"}\n")
}

func cards(entries ...string) string {
	return "version: v1alpha1\nmachine:\n  network:\n    interfaces:\n      - " + strings.Join(entries, "\n      - ") + "\n"
}

func TestComparisonWarnsOfTwoGateways(t *testing.T) {
	v6 := func(name, more string) string {
		return link(name, "addresses: [{address: \"2001:db8::10/64\"}]\nroutes:\n  - {gateway: \"2001:db8::1\""+more+"}\n")
	}
	old := func(name, more string) string {
		return "{interface: " + name + ", addresses: [192.0.2.10/24], routes: [{network: 0.0.0.0/0, gateway: 192.0.2.1" + more + "}]}"
	}
	two := []string{twoGatewaysSaid + todaySaid}
	cases := map[string]struct {
		extra string
		want  []string
	}{
		"two documents":                   {gateway("eth0", "") + "---\n" + gateway("eth1", ""), two},
		"two entries of the old list":     {cards(old("eth0", ""), old("eth1", "")), two},
		"a document and the old list":     {cards(old("eth1", "")) + "---\n" + gateway("eth0", ""), two},
		"the unwritten metric is 1024":    {gateway("eth0", "") + "---\n" + gateway("eth1", ", metric: 1024"), two},
		"the unspecified table is main":   {gateway("eth0", ", table: unspec") + "---\n" + gateway("eth1", ", table: main"), two},
		"another metric":                  {gateway("eth0", "") + "---\n" + gateway("eth1", ", metric: 2048"), nil},
		"a written 0 is unwritten":        {gateway("eth0", ", metric: 0") + "---\n" + gateway("eth1", ""), two},
		"another table":                   {gateway("eth0", "") + "---\n" + gateway("eth1", ", table: 100"), nil},
		"another family":                  {gateway("eth0", "") + "---\n" + v6("eth1", ""), nil},
		"one card in both forms":          {cards(old("eth0", "")) + "---\n" + gateway("eth0", ""), nil},
		"an ignored card of the old list": {cards(old("eth0", ""), "{interface: eth1, ignore: true, routes: [{gateway: 192.0.2.1}]}"), nil},
		"two routes that are not default": {link("eth0", "routes: [{destination: 198.51.100.0/24, gateway: 192.0.2.1}]\n") + "---\n" +
			link("eth1", "addresses: [{address: 192.0.2.10/24}]\nroutes: [{destination: 198.51.100.0/24, gateway: 192.0.2.1}]\n"), nil},
		"0 of IPv6 is 1024": {v6("eth0", ", metric: 0") + "---\n" + v6("eth1", ", metric: 1024"),
			[]string{strings.Replace(twoGatewaysSaid, "IPv4", "IPv6", 1) + todaySaid}},
		"one card with two": {link("eth0", "addresses: [{address: 192.0.2.10/24}]\nroutes: [{gateway: 192.0.2.1}, {gateway: 192.0.2.2}]\n"),
			[]string{"two-default-gateways: One card has more than one default gateway of the same priority (IPv4): eth0. " +
				"Only one is used. Take one away or give one another metric." + todaySaid}},
		"two cards chosen by a selector": {cards("{deviceSelector: {busPath: \"0*\"}, routes: [{gateway: 192.0.2.1}]}",
			"{deviceSelector: {busPath: \"1*\"}, routes: [{gateway: 192.0.2.2}]}"),
			[]string{"two-default-gateways: Two cards have a default gateway of the same priority (IPv4): " +
				"entry 1 of the old list and entry 2 of the old list. Only one is used. Take one away or give one another metric." + todaySaid}},
		"nothing configured": {"", nil},
	}
	for name, c := range cases {
		_, b := comparedUnit(t, storedShape{extra: c.extra})
		if got := warned(b); !*b.Compared || b.Warnings == nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: compared %v %q", name, *b.Compared, got)
		}
	}
}

// Our rule and Talos's own validation name the same pairs of documents.
func TestComparisonGatewaysAsTalos(t *testing.T) {
	for _, more := range []string{"", ", metric: 1024", ", metric: 2048", ", metric: 0", ", table: 100"} {
		extra := gateway("eth0", "") + "---\n" + gateway("eth1", more)
		cfg, err := configloader.NewFromBytes([]byte(extra))
		if err != nil {
			t.Fatal(err)
		}
		talos, err := cfg.Validate(containerMode{}, validation.WithLocal())
		if err != nil {
			t.Log(err) // the documents alone are no whole configuration; the warnings come all the same
		}
		_, b := comparedUnit(t, storedShape{extra: extra})
		says := slices.ContainsFunc(talos, func(w string) bool { return strings.Contains(w, "only one of them") })
		if says != (len(b.Warnings) == 1) {
			t.Errorf("%q: Talos %q, the comparison %q", more, talos, warned(b))
		}
	}
}

type containerMode struct{}

func (containerMode) String() string        { return "metal" }
func (containerMode) RequiresInstall() bool { return true }
func (containerMode) InContainer() bool     { return false }

// A warning that a waiting change brings names that change and the settings, and does not stand today.
func TestComparisonWarnsOfAChange(t *testing.T) {
	stored := gateway("eth0", "") + "---\n" + link("eth1", "addresses: [{address: 198.51.100.10/24}]\n")
	row := waitingRow{id: "r", place: "machine", act: "set", card: "eth1", key: places.CardList,
		text: `{"addresses":["198.51.100.10/24"],"gateways":["198.51.100.1"],"dhcp":false}`}
	_, b := comparedUnit(t, storedShape{extra: stored}, row)
	if got := warned(b); !slices.Equal(got, []string{twoGatewaysSaid}) {
		t.Fatalf("%q %v", got, b.Blocked)
	}
	w := b.Warnings[0]
	want := []configurationKey{{Document: "LinkConfig/eth0", Pointer: "/routes"}, {Document: "LinkConfig/eth1", Pointer: "/routes"}}
	if w.StandsToday || !slices.Equal(w.Changes, []string{"r"}) || !slices.Equal(w.Settings, want) {
		t.Errorf("%+v", w)
	}

	row = waitingRow{id: "r", place: "machine", act: "set",
		key: places.Key{Document: "KubeletConfig", Pointer: "/config/evictionHard/memory.available"}, text: "1Gi"}
	_, b = comparedUnit(t, storedShape{}, row)
	want = []configurationKey{{Document: "KubeletConfig", Pointer: "/config/evictionHard/memory.available"}}
	if len(b.Warnings) != 1 || !slices.Equal(b.Warnings[0].Changes, []string{"r"}) || !slices.Equal(b.Warnings[0].Settings, want) {
		t.Errorf("%+v %v", b.Warnings, b.Blocked)
	}

	row = waitingRow{id: "r", place: "machine", act: "set", card: "eth0", key: places.CardList,
		text: `{"addresses":[],"gateways":[],"dhcp":false}`}
	_, b = comparedUnit(t, storedShape{extra: link("eth0", "addresses: [{address: 192.0.2.10/24}]\n")}, row)
	want = []configurationKey{{Document: "LinkConfig/eth0", Pointer: "/addresses"}}
	if len(b.Warnings) != 1 || !slices.Equal(b.Warnings[0].Changes, []string{"r"}) || !slices.Equal(b.Warnings[0].Settings, want) {
		t.Errorf("%+v %v", b.Warnings, b.Blocked)
	}
}

func TestComparisonWarnsOfEvictionLimits(t *testing.T) {
	kubelet := func(body string) string { return yamlDoc("KubeletConfig", body) }
	limits := func(more string) string {
		return kubelet("config:\n  evictionHard: {memory.available: 1Gi" + more + "}\n")
	}
	const rest = ", nodefs.available: 10%, nodefs.inodesFree: 5%, imagefs.available: 15%"
	said := func(verb, missing string) string {
		return "eviction-limits: This list of eviction limits " + verb + " others off: " + missing +
			". Add them, or set mergeDefaultEvictionSettings to true." + todaySaid
	}
	const four = "nodefs.available, nodefs.inodesFree, imagefs.available, imagefs.inodesFree"
	image := "image: ghcr.io/siderolabs/kubelet:v1.38.0\n"
	cases := map[string]struct {
		extra string
		want  []string
	}{
		"one limit, another version":  {limits(""), []string{said("may switch", four)}},
		"four limits":                 {limits(rest), []string{said("may switch", "imagefs.inodesFree")}},
		"the five":                    {limits(rest + ", imagefs.inodesFree: 5%"), nil},
		"merged with the defaults":    {kubelet("config:\n  mergeDefaultEvictionSettings: true\n  evictionHard: {memory.available: 1Gi}\n"), nil},
		"an empty list":               {kubelet("config:\n  evictionHard: {}\n"), nil},
		"none":                        {"", nil},
		"the version it was read in":  {limits("") + image, []string{said("switches", four)}},
		"the argument of the kubelet": {kubelet("extraArgs:\n  eviction-hard: \"memory.available<1Gi\"\n" + image), []string{said("may switch", four)}},
	}
	for name, c := range cases {
		_, b := comparedUnit(t, storedShape{extra: c.extra})
		if got := warned(b); !*b.Compared || !slices.Equal(got, c.want) {
			t.Errorf("%s: compared %v %q", name, *b.Compared, got)
		}
	}
}

// The warnings read what the comparison shows: where today's order decides, not what the places alone give.
func TestComparisonWarnsByTodaysOrder(t *testing.T) {
	merge := func(v string) string {
		return yamlDoc("KubeletConfig", "config:\n  mergeDefaultEvictionSettings: "+v+"\n")
	}
	limits := "  evictionHard: {memory.available: 1Gi}\n"
	gone := link("eth1", "$patch: delete\n")
	cases := map[string]struct {
		extra, fragment string
		warns           bool
	}{
		"today's order switches the merge off": {merge("true") + limits, merge("false"), true},
		"today's order switches the merge on":  {merge("false") + limits, merge("true"), false},
		"today's order adds the second card":   {gone + "---\n" + gateway("eth0", ""), gateway("eth1", ""), true},
	}
	for name, c := range cases {
		_, b := comparedUnit(t, storedShape{extra: c.extra, fragments: []shapeText{{"cluster", c.fragment}}})
		if !*b.Compared || (len(b.Warnings) == 1) != c.warns {
			t.Errorf("%s: compared %v %q", name, *b.Compared, warned(b))
		}
	}
}

func TestComparisonWarnsOfNoAddress(t *testing.T) {
	addressed := link("eth0", "addresses: [{address: 192.0.2.10/24}]\n")
	bare := link("eth0", "mtu: 1400\n")
	// The card eth0 with neither an address nor DHCP.
	emptied := []waitingRow{{id: "r", place: "machine", act: "set", card: "eth0", key: places.CardList,
		text: `{"addresses":[],"gateways":[],"dhcp":false}`}}
	cases := map[string]struct {
		extra string
		rows  []waitingRow
		want  []string
	}{
		"the only address goes": {addressed, emptied, []string{noAddressSaid}},
		"it stood so before":    {bare, nil, nil},
		"an address stays":      {addressed, nil, nil},
		"nothing configured":    {"", nil, nil},
	}
	for name, c := range cases {
		_, b := comparedUnit(t, storedShape{extra: c.extra}, c.rows...)
		if got := warned(b); !*b.Compared || !slices.Equal(got, c.want) {
			t.Errorf("%s: compared %v %q", name, *b.Compared, got)
		}
	}
}

// What counts as a card that gets an address: one that leads out.
func TestAddressed(t *testing.T) {
	cases := map[string]struct {
		text string
		want bool
	}{
		"nothing configured, DHCP by default": {cards("{interface: eth0, mtu: 1400}"), true},
		"a document stops the default DHCP":   {link("eth0", "mtu: 1400\n"), false},
		"a document with an address":          {link("eth0", "addresses: [{address: 192.0.2.10/24}]\n"), true},
		"a DHCP document":                     {yamlDoc("DHCPv6Config", "name: eth0\n"), true},
		"lo":                                  {link("lo", "addresses: [{address: 192.0.2.10/24}]\n"), false},
		"a dummy card":                        {yamlDoc("DummyLinkConfig", "name: dummy0\naddresses: [{address: 192.0.2.10/24}]\n"), false},
		"DHCP of the old list":                {cards("{interface: eth0, dhcp: true}") + "---\n" + link("eth1", "mtu: 1400\n"), true},
		"a VLAN of the old list":              {cards("{interface: eth0, vlans: [{vlanId: 5, addresses: [192.0.2.10/24]}]}") + "---\n" + link("eth1", "mtu: 1400\n"), true},
		"an ignored card":                     {cards("{interface: eth0, ignore: true, addresses: [192.0.2.10/24]}") + "---\n" + link("eth1", "mtu: 1400\n"), false},
		"a dummy of the old list":             {cards("{interface: dummy0, dummy: true, addresses: [192.0.2.10/24]}") + "---\n" + link("eth1", "mtu: 1400\n"), false},
	}
	for name, c := range cases {
		cfg, err := configloader.NewFromBytes([]byte(c.text))
		if err != nil {
			t.Fatal(name, err)
		}
		if got := addressed(cfg); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// A machine of the old form has its limits under machine.kubelet.
func TestEvictionLimitsOfTheOldForm(t *testing.T) {
	cfg, err := configloader.NewFromBytes([]byte("version: v1alpha1\nmachine:\n  type: worker\n  kubelet:\n" +
		"    image: ghcr.io/siderolabs/kubelet:v1.38.0\n    extraConfig:\n      evictionHard: {memory.available: 1Gi}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := evictionFindings(cfg); len(got) != 1 || !strings.Contains(got[0].message, "switches others off: nodefs.available") {
		t.Errorf("%+v", got)
	}
}
