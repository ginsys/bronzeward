package api

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"github.com/siderolabs/talos/pkg/machinery/config/machine"
	"github.com/siderolabs/talos/pkg/machinery/config/validation"
	"github.com/siderolabs/talos/pkg/machinery/nethelpers"

	"github.com/ginsys/bronzeward/internal/client/apitypes"
	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
	"github.com/ginsys/bronzeward/internal/provider"
)

// The warnings of the comparison (persistence-api.md §3.7).

const (
	twoGatewaysSaid = "two-default-gateways: Two cards have a default gateway of the same priority (IPv4): eth0 and eth1. " +
		"Only one is used. Take one away or give one another metric."
)

// warned is each warning of an answer: its kind and sentence. A kind that the API description does not name
// is marked, so that no test takes it for the warning.
func warned(b comparisonBody) []string {
	var out []string
	for _, w := range b.Warnings {
		said := w.Kind + ": " + w.Message
		if !apitypes.ComparisonWarningKind(w.Kind).Valid() {
			said = "not in the API description: " + said
		}
		out = append(out, said)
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
	two := []string{twoGatewaysSaid}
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
			[]string{strings.Replace(twoGatewaysSaid, "IPv4", "IPv6", 1)}},
		"one card with two": {link("eth0", "addresses: [{address: 192.0.2.10/24}]\nroutes: [{gateway: 192.0.2.1}, {gateway: 192.0.2.2}]\n"),
			[]string{"two-default-gateways: One card has more than one default gateway of the same priority (IPv4): eth0. " +
				"Only one is used. Take one away or give one another metric."}},
		"two cards chosen by a selector": {cards("{deviceSelector: {busPath: \"0*\"}, routes: [{gateway: 192.0.2.1}]}",
			"{deviceSelector: {busPath: \"1*\"}, routes: [{gateway: 192.0.2.2}]}"),
			[]string{"two-default-gateways: Two cards have a default gateway of the same priority (IPv4): " +
				"entry 1 of the old list and entry 2 of the old list. Only one is used. Take one away or give one another metric."}},
		"nothing configured": {"", nil},
		"a selector after an ignored card": {cards("{interface: eth2, ignore: true}",
			"{deviceSelector: {busPath: \"0*\"}, routes: [{gateway: 192.0.2.1}]}",
			"{deviceSelector: {busPath: \"1*\"}, routes: [{gateway: 192.0.2.2}]}"),
			[]string{"two-default-gateways: Two cards have a default gateway of the same priority (IPv4): " +
				"entry 2 of the old list and entry 3 of the old list. Only one is used. Take one away or give one another metric."}},
		"a VLAN of a long name": {cards("{interface: enp0s31f6abc, vlans: [{vlanId: 5, routes: [{gateway: 192.0.2.1}]}]}") + "---\n" + gateway("eth1", ""),
			[]string{strings.Replace(twoGatewaysSaid, "eth0 and eth1", nethelpers.VLANLinkName("enp0s31f6abc", 5)+" and eth1", 1)}},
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

// A waiting change brings its warning.
func TestComparisonWarnsOfAChange(t *testing.T) {
	stored := gateway("eth0", "") + "---\n" + link("eth1", "addresses: [{address: 198.51.100.10/24}]\n")
	row := waitingRow{id: "r", place: "machine", act: "set", card: "eth1", key: places.CardList,
		text: `{"addresses":["198.51.100.10/24"],"gateways":["198.51.100.1"],"dhcp":false}`}
	_, b := comparedUnit(t, storedShape{extra: stored}, row)
	if got := warned(b); !slices.Equal(got, []string{twoGatewaysSaid}) {
		t.Fatalf("%q %v", got, b.Blocked)
	}
}

const (
	noAddressSaid = "no-address: No card that leads out of the machine gets an address of its own from these settings. " +
		"If the machine gets none in another way, it leaves the network."
	namedOnlySaid = "no-address: No card that leads out of the machine gets an address of its own from these settings. " +
		"Talos asks for one by itself only on cards that the settings do not name."
)

// warnedBetween is the warnings where today's texts give today and the changed ones would.
func warnedBetween(t *testing.T, today, would string) []string {
	t.Helper()
	base := shapeBase(t, "v1.14", machine.TypeWorker)
	composed := func(extra string) compile.Composed {
		var p compile.Preview
		c, err := p.Compose([]compile.Part{{Text: storedAs(t, base)}, {Text: storedAs(t, extra)}})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	after := composed(would)
	decided, err := places.Decide(places.Machine{Name: "m", Role: "worker"}, nil, []places.Text{{Body: after.Text, Keys: after.Keys}})
	if err != nil {
		t.Fatal(err)
	}
	var b comparisonBody
	b.warn(composed(today), decided.Lift(), false)
	return warned(b)
}

// Each step down between the three levels of an address warns, and nothing else does.
func TestComparisonWarnsOfNoAddress(t *testing.T) {
	const (
		asks    = "version: v1alpha1\nmachine: {}\n" // level 2: Talos asks on every card
		written = "addresses: [{address: 192.0.2.10/24}]\n"
	)
	addressed, bare := link("eth0", written), link("eth0", "mtu: 1400\n") // levels 2 and 0
	named := cards("{interface: eth0, mtu: 1400}")                        // level 1
	for name, c := range map[string]struct {
		today, would string
		want         []string
	}{
		"2 to 0":                           {addressed, bare, []string{noAddressSaid}},
		"2 to 1":                           {asks, named, []string{namedOnlySaid}},
		"1 to 0":                           {named, bare, []string{noAddressSaid}},
		"1 to 1":                           {named, cards("{interface: eth1, mtu: 1400}"), nil},
		"0 to 0":                           {bare, bare, nil},
		"0 to 2":                           {bare, addressed, nil},
		"a WireGuard address stays":        {addressed, bare + "---\n" + yamlDoc("WireguardConfig", "name: wg0\n"+written), []string{noAddressSaid}},
		"a WireGuard entry takes no DHCP":  {asks, cards("{interface: wg0, wireguard: {listenPort: 51820}, addresses: [192.0.2.10/24]}"), nil},
		"the address is deleted":           {addressed, addressed + "---\n" + link("eth0", "$patch: delete\n") + "---\n" + bare, []string{noAddressSaid}},
		"ignored and listed, then no card": {cards("{interface: eth0, ignore: true}"), bare, []string{noAddressSaid}},
		// The first link document stops Talos's own DHCP on every card.
		"a WireGuard document alone":   {asks, yamlDoc("WireguardConfig", "name: wg0\n"+written), []string{noAddressSaid}},
		"an mtu in a document for one": {asks, bare, []string{noAddressSaid}},
	} {
		if got := warnedBetween(t, c.today, c.would); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// The level of each way that Talos gives a card an address or takes it away. An address from a router
// advertisement or from the platform stands in no text.
func TestAddressLevel(t *testing.T) {
	const written = "addresses: [{address: 192.0.2.10/24}]\n"
	// The entries of the old list, beside a document that stops the default DHCP.
	listed := func(entries ...string) string { return cards(entries...) + "---\n" + link("eth9", "mtu: 1400\n") }
	docs := func(d ...string) string { return strings.Join(d, "---\n") }
	const ignore = "{interface: eth0, ignore: true}"
	bare := link("eth0", "mtu: 1400\n")
	down := link("eth0", "up: false\n"+written)
	vip := yamlDoc("Layer2VIPConfig", "name: 192.0.2.5\nlink: eth0\n")
	alias := yamlDoc("LinkAliasConfig", "name: net0\nselector: {match: \"true\"}\n")
	bond := yamlDoc("BondConfig", "name: bond0\nlinks: [eth0]\nbondMode: active-backup\n")
	vlan := yamlDoc("VLANConfig", "name: eth0.5\nvlanID: 5\nparent: eth0\n"+written)
	dummy := yamlDoc("DummyLinkConfig", "name: dummy0\n")
	dhcp := func(name string) string { return yamlDoc("DHCPv4Config", "name: "+name+"\n") }
	for name, c := range map[string]struct {
		text string
		want int
	}{
		"1: no settings of cards":              {"version: v1alpha1\nmachine: {}\n", 2},
		"2: a bare document":                   {bare, 0},
		"2: a WireGuard document":              {yamlDoc("WireguardConfig", "name: wg0\n"+written), 0},
		"3: an entry that names a card":        {cards("{interface: eth0, mtu: 1400}"), 1},
		"4: an address of a document":          {link("eth0", written), 2},
		"4: on a card that the old list skips": {cards(ignore) + "---\n" + link("eth0", written), 2},
		"5: the card is down":                  {down, 0},
		"5: down, with DHCP":                   {docs(link("eth0", "up: false\n"), dhcp("eth0")), 0},
		"5: down, in the old list too":         {cards("{interface: eth0, addresses: [192.0.2.10/24]}") + "---\n" + link("eth0", "up: false\n"), 0},
		"5: down, with a link alias":           {docs(down, alias), 2},
		"6: an address of the old list":        {listed("{interface: eth0, addresses: [192.0.2.10/24]}"), 2},
		"6: of a VLAN of it":                   {listed("{interface: eth0, vlans: [{vlanId: 5, addresses: [192.0.2.10/24]}]}"), 2},
		"7: an ignored entry":                  {cards("{interface: eth0, ignore: true, addresses: [192.0.2.10/24]}"), 1},
		"7: an ignored entry, documents":       {listed("{interface: eth0, ignore: true, addresses: [192.0.2.10/24]}"), 0},
		"7: DHCP after it, not followed":       {listed(ignore, "{interface: eth0, dhcp: true}"), 2},
		"8: DHCP of the old list":              {listed("{interface: eth0, dhcp: true}"), 2},
		"8: DHCP of a VLAN":                    {listed("{interface: eth0, vlans: [{vlanId: 5, dhcp: true}]}"), 2},
		"8: DHCP of neither family":            {listed("{interface: eth0, dhcp: true, dhcpOptions: {ipv4: false, ipv6: false}}"), 0},
		"9: a DHCP document":                   {dhcp("eth0"), 2},
		"9: on a card that the old list skips": {cards(ignore) + "---\n" + dhcp("eth0"), 2},
		"10: a VLAN on a card that is down":    {docs(link("eth0", "up: false\n"), vlan), 2},
		"11: a member of a bond":               {docs(link("eth0", written), bond), 2},
		"12: a virtual address":                {docs(bare, vip), 0},
		"12: one of the old list":              {cards("{interface: eth0, vip: {ip: 192.0.2.5}}"), 1},
		"13: lo":                               {link("lo", written), 0},
		"13: a dummy document":                 {yamlDoc("DummyLinkConfig", "name: dummy0\n"+written), 0},
		"13: DHCP on lo":                       {dhcp("lo"), 0},
		"13: DHCP on a dummy card":             {docs(dummy, dhcp("dummy0")), 0},
		"13: a dummy of the old list":          {listed("{interface: dummy0, dummy: true, addresses: [192.0.2.10/24]}"), 0},
		"13: DHCP on such a card":              {cards("{interface: dummy0, dummy: true}") + "---\n" + dhcp("dummy0"), 0},
		"13: only a dummy in the old list":     {cards("{interface: dummy0, dummy: true}"), 2},
		"13: only lo in the old list":          {cards("{interface: lo, addresses: [192.0.2.10/24]}"), 2},
		"13: an ignored entry that says dummy": {cards("{interface: eth1, ignore: true, dummy: true}") + "---\n" + dhcp("eth1"), 2},
		"14: a selector":                       {listed("{deviceSelector: {busPath: \"0*\"}, addresses: [192.0.2.10/24]}"), 2},
		"16: a BGP instance":                   {docs(bare, yamlDoc("BGPInstanceConfig", "name: main\n")), 2},
		"18: a kernel argument, not read":      {"version: v1alpha1\nmachine: {install: {extraKernelArgs: [ip=dhcp]}}\n---\n" + bare, 0},
		"20: a VLAN document that says down":   {yamlDoc("VLANConfig", "name: eth0.5\nvlanID: 5\nparent: eth0\nup: false\n"+written), 2},
		"21: a VLAN of the old list, set down": {docs(cards("{interface: eth0, vlans: [{vlanId: 5, dhcp: true}]}"), link("eth0.5", "up: false\n")), 0},
		"22: an old dummy, a VLAN's name":      {docs(cards("{interface: eth0.5, dummy: true}"), vlan), 2},
	} {
		cfg, err := configloader.NewFromBytes([]byte(c.text))
		if err != nil {
			t.Fatal(name, err)
		}
		if got := addressLevel(cfg); got != c.want {
			t.Errorf("%s: level %d, not %d", name, got, c.want)
		}
	}
}

// Two priorities of the same cards are one sentence.
func TestComparisonWarnsOncePerSentence(t *testing.T) {
	one := func(name string) string {
		return link(name, "addresses: [{address: 192.0.2.10/24}]\nroutes:\n  - {gateway: 192.0.2.1, metric: 100}\n  - {gateway: 192.0.2.2, metric: 200}\n")
	}
	_, b := comparedUnit(t, storedShape{extra: one("eth0") + "---\n" + one("eth1")})
	if got := warned(b); !slices.Equal(got, []string{twoGatewaysSaid}) {
		t.Errorf("%q", got)
	}
}

var caKey = regexp.MustCompile(`(ca:\n\s+crt: \S+\n\s+key: )\S+`)

// referred is a comparison of a control plane whose CA keys are references, as an imported one is, with each
// value that put names standing as a reference too.
func referred(t *testing.T, s storedShape, put map[string]string) (string, comparisonBody) {
	t.Helper()
	m := s.build(t, shapeBase(t, "v1.14", machine.TypeControlPlane))
	src := m.sources["ibr"]
	if n := len(caKey.FindAllString(src.document, -1)); n < 2 {
		t.Fatalf("%d CA keys", n)
	}
	src.declarations, src.generations = ingest.Declarations{References: map[string]ingest.Reference{}}, map[string]string{}
	refer := func(name string, kind provider.Kind) string {
		r := ingest.Reference{Kind: kind}
		if kind != provider.KindCAKey { // the CA key's reference has no version
			r.Version = 1
		}
		src.declarations.References[name], src.generations[name] = r, "gen/"+name
		return "!bwref " + name
	}
	// The first is machine.ca.key, where the CA key's own reference stands.
	n := 0
	src.document = caKey.ReplaceAllStringFunc(src.document, func(at string) string {
		before := caKey.FindStringSubmatch(at)[1]
		if n++; n == 1 {
			return before + refer(ingest.CAKeyName, provider.KindCAKey)
		}
		return before + refer(fmt.Sprintf("lab/ca-%d", n), provider.KindString)
	})
	for value, name := range put {
		src.document = strings.ReplaceAll(src.document, value, refer(name, provider.KindString))
	}
	m.sources["ibr"] = src
	b := comparisonBody{Settings: []comparisonSetting{}, Blocked: []comparisonBlocked{}, Compared: new(bool)}
	if err := b.compare(m, "v1.14", nil, waitingItems{}, noReferences); err != nil {
		t.Fatal(err)
	}
	return strings.Join(warned(b), "\n"), b
}

// The warnings read a text that holds references, and no message holds what stands for one.
func TestComparisonWarnsWithReferences(t *testing.T) {
	two := gateway("eth0", "") + "---\n" + gateway("eth1", "")
	raw, b := referred(t, storedShape{extra: two}, nil)
	if !*b.Compared || raw != twoGatewaysSaid {
		t.Errorf("secret keys: compared %v %q %q", *b.Compared, b.Reason, raw)
	}
	raw, b = referred(t, storedShape{extra: cards("{interface: cardx, routes: [{gateway: 192.0.2.1}]}",
		"{interface: eth1, routes: [{gateway: 192.0.2.2}]}")}, map[string]string{"cardx": "lab/card"})
	want := "two-default-gateways: Two cards have a default gateway of the same priority (IPv4). " +
		"Only one is used. Take one away or give one another metric."
	if !*b.Compared || raw != want {
		t.Errorf("a card named by a secret: compared %v %q %q", *b.Compared, b.Reason, raw)
	}
	// What a secret argument names is not known, so nothing is said of it.
	argument := yamlDoc("KubeletConfig", "extraArgs:\n  eviction-hard: LIMITS\n")
	raw, b = referred(t, storedShape{extra: argument}, map[string]string{"LIMITS": "lab/limits"})
	if !*b.Compared || raw != "" {
		t.Errorf("an argument from a secret: compared %v %q %q", *b.Compared, b.Reason, raw)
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
			". Add them, or set mergeDefaultEvictionSettings to true."
	}
	argued := func(missing string) string {
		return "eviction-limits: This list of eviction limits may switch others off: " + missing +
			". Add them to the eviction-hard argument of the kubelet."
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
		"the argument of the kubelet": {kubelet("extraArgs:\n  eviction-hard: \"memory.available<1Gi\"\n" + image), []string{argued(four)}},
		"the argument over a merge": {kubelet("extraArgs:\n  eviction-hard: \"memory.available<1Gi\"\nconfig:\n  mergeDefaultEvictionSettings: true\n"),
			[]string{argued(four)}},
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

// A setting that today's order decides takes a waiting value where its place wins, and the warnings read
// what it then says.
func TestComparisonWarnsOfAChangeAtTodaysOrder(t *testing.T) {
	const at = "/config/mergeDefaultEvictionSettings"
	merge := func(v string) string {
		return yamlDoc("KubeletConfig", "config:\n  mergeDefaultEvictionSettings: "+v+"\n")
	}
	shape := storedShape{extra: merge("false") + "  evictionHard: {memory.available: 1Gi}\n", fragments: []shapeText{{"cluster", merge("true")}}}
	if _, b := comparedUnit(t, shape); !*b.Compared || len(b.Warnings) != 0 {
		t.Fatalf("today: compared %v %q", *b.Compared, warned(b))
	}
	raw, b := comparedUnit(t, shape, waitingRow{id: "r", place: "machine", act: "set",
		key: places.Key{Document: "KubeletConfig", Pointer: at}, text: "false"})
	i := slices.IndexFunc(b.Settings, func(s comparisonSetting) bool { return s.Document == "KubeletConfig" && s.Pointer == at })
	if !*b.Compared || i < 0 || b.Settings[i].Stored.DecidedBy != "order" || b.Settings[i].Would.DecidedBy != "place" ||
		len(b.Warnings) != 1 || b.Warnings[0].Kind != warnEviction {
		t.Errorf("compared %v %q %q\n%s", *b.Compared, b.Reason, warned(b), raw)
	}
}

// An argument that names no limit switches all five off where Talos passes it: an empty item of a list is a
// flag with no value, an empty scalar is no flag (machinery meta.Args.ToMap). The comparison reads no empty
// value, so the configuration is given to the check as Talos loads it.
func TestEvictionLimitsOfAnEmptyArgument(t *testing.T) {
	for value, want := range map[string]int{`[""]`: 1, `""`: 0} {
		cfg, err := configloader.NewFromBytes([]byte(yamlDoc("KubeletConfig", "extraArgs:\n  eviction-hard: "+value+"\n")))
		if err != nil {
			t.Fatal(err)
		}
		if got := evictionFindings(cfg, noSecret); len(got) != want || want == 1 && !strings.Contains(got[0].Message, "memory.available, nodefs.available") {
			t.Errorf("%s: %+v", value, got)
		}
	}
}

func noSecret(string) bool { return false }

// A machine of the old form has its limits under machine.kubelet.
func TestEvictionLimitsOfTheOldForm(t *testing.T) {
	cfg, err := configloader.NewFromBytes([]byte("version: v1alpha1\nmachine:\n  type: worker\n  kubelet:\n" +
		"    image: ghcr.io/siderolabs/kubelet:v1.38.0\n    extraConfig:\n      evictionHard: {memory.available: 1Gi}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := evictionFindings(cfg, noSecret); len(got) != 1 || !strings.Contains(got[0].Message, "switches others off: nodefs.available") {
		t.Errorf("%+v", got)
	}
}
