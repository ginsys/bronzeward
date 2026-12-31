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

	"github.com/ginsys/bronzeward/internal/compile"
	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
	"github.com/ginsys/bronzeward/internal/provider"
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
				"entry 1 of the old list and entry 2 of the old list. Only one is used. Take one away or give one another metric."}},
		"nothing configured": {"", nil},
		"a selector after an ignored card": {cards("{interface: eth2, ignore: true}",
			"{deviceSelector: {busPath: \"0*\"}, routes: [{gateway: 192.0.2.1}]}",
			"{deviceSelector: {busPath: \"1*\"}, routes: [{gateway: 192.0.2.2}]}"),
			[]string{"two-default-gateways: Two cards have a default gateway of the same priority (IPv4): " +
				"entry 2 of the old list and entry 3 of the old list. Only one is used. Take one away or give one another metric."}},
		"a VLAN of a long name": {cards("{interface: enp0s31f6abc, vlans: [{vlanId: 5, routes: [{gateway: 192.0.2.1}]}]}") + "---\n" + gateway("eth1", ""),
			[]string{strings.Replace(twoGatewaysSaid, "eth0 and eth1", nethelpers.VLANLinkName("enp0s31f6abc", 5)+" and eth1", 1) +
				todaySaid}},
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

// A warning that a waiting change brings does not stand today.
func TestComparisonWarnsOfAChange(t *testing.T) {
	stored := gateway("eth0", "") + "---\n" + link("eth1", "addresses: [{address: 198.51.100.10/24}]\n")
	row := waitingRow{id: "r", place: "machine", act: "set", card: "eth1", key: places.CardList,
		text: `{"addresses":["198.51.100.10/24"],"gateways":["198.51.100.1"],"dhcp":false}`}
	_, b := comparedUnit(t, storedShape{extra: stored}, row)
	if got := warned(b); !slices.Equal(got, []string{twoGatewaysSaid}) {
		t.Fatalf("%q %v", got, b.Blocked)
	}
}

// warnedBetween is the warnings where today's texts give today and the changed ones would.
func warnedBetween(t *testing.T, today, would string) []string {
	t.Helper()
	base := shapeBase(t, "v1.14", machine.TypeWorker)
	composed := func(extra string) compile.Composed {
		var p compile.Preview
		part := compile.Part{}
		if strings.Contains(extra, "!bwref lab/card") {
			var err error
			part.Text, err = ingest.Rebuilt(extra, ingest.Declarations{References: map[string]ingest.Reference{"lab/card": {Kind: provider.KindString, Version: 1}}})
			if err != nil {
				t.Fatal(err)
			}
			part.Keys = map[string]string{"lab/card": "gen/lab/card"}
		} else {
			part.Text = storedAs(t, extra)
		}
		c, err := p.Compose([]compile.Part{{Text: storedAs(t, base)}, part})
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
	b.warn(composed(today), decided.Lift())
	return warned(b)
}

// Two collisions say one sentence, which stands today only where both did.
func TestComparisonWarnsOfASecondCollision(t *testing.T) {
	both := func(more string) string {
		one := func(name string) string {
			return link(name, "addresses: [{address: 192.0.2.10/24}]\nroutes:\n  - {gateway: 192.0.2.1, metric: 100}\n"+more)
		}
		return one("eth0") + "---\n" + one("eth1")
	}
	second := "  - {gateway: 192.0.2.2, metric: 200}\n"
	if got := warnedBetween(t, both(""), both(second)); !slices.Equal(got, []string{twoGatewaysSaid}) {
		t.Errorf("a collision comes: %q", got)
	}
	if got := warnedBetween(t, both(second), both(second)); !slices.Equal(got, []string{twoGatewaysSaid + todaySaid}) {
		t.Errorf("both stand: %q", got)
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
	if !*b.Compared || raw != twoGatewaysSaid+todaySaid {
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
			". Add them, or set mergeDefaultEvictionSettings to true." + todaySaid
	}
	argued := func(missing string) string {
		return "eviction-limits: This list of eviction limits may switch others off: " + missing +
			". Add them to the eviction-hard argument of the kubelet." + todaySaid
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
		"an ignored entry that says dummy":    {cards("{interface: eth1, ignore: true, dummy: true}") + "---\n" + yamlDoc("DHCPv4Config", "name: eth1\n"), true},
		// Talos brings the card up and runs DHCP for the document, whatever the old list ignores.
		"DHCP on an ignored card":         {cards("{interface: eth1, ignore: true}") + "---\n" + yamlDoc("DHCPv4Config", "name: eth1\n"), true},
		"DHCP on lo":                      {yamlDoc("DHCPv4Config", "name: lo\n"), false},
		"DHCP on a dummy card":            {yamlDoc("DummyLinkConfig", "name: dummy0\n") + "---\n" + yamlDoc("DHCPv4Config", "name: dummy0\n"), false},
		"DHCP on a dummy of the old list": {cards("{interface: dummy0, dummy: true}") + "---\n" + yamlDoc("DHCPv4Config", "name: dummy0\n"), false},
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

// "This is so today already" is said of cards with plain written names alone: which card a selector or a link
// alias chooses, or a secret names, can change while the sentence stays.
func TestComparisonSaysSoTodayOfPlainNamesOnly(t *testing.T) {
	other := "{interface: eth0, routes: [{gateway: 192.0.2.2}]}"
	with := func(before, card string) string {
		return before + cards("{"+card+", routes: [{gateway: 192.0.2.1}]}", other)
	}
	selector := func(bus string) string { return "deviceSelector: {busPath: \"" + bus + "\"}" }
	alias := yamlDoc("LinkAliasConfig", "name: net0\nselector: {match: 'link.driver == \"e1000\"'}\n") + "---\n"
	for name, c := range map[string]struct {
		text  string
		plain bool
	}{
		"a plain name":    {with("", "interface: eth1"), true},
		"a selector":      {with("", selector("0000:01:*")), false},
		"a secret name":   {with("", "interface: !bwref lab/card"), false},
		"a link alias":    {with(alias, "interface: net0"), false},
		"a selector VLAN": {cards("{"+selector("0000:01:*")+", vlans: [{vlanId: 5, routes: [{gateway: 192.0.2.1}]}]}", other), false},
	} {
		for when, today := range map[string]string{"stands": c.text, "comes": cards(other)} {
			want := c.plain && when == "stands"
			if got := warnedBetween(t, today, c.text); len(got) != 1 || strings.HasSuffix(got[0], todaySaid) != want {
				t.Errorf("%s, it %s: %q", name, when, got)
			}
		}
	}
	moved := warnedBetween(t, with("", selector("0000:01:*")), with("", selector("0000:02:*")))
	if len(moved) != 1 || strings.HasSuffix(moved[0], todaySaid) {
		t.Errorf("a selector moves to another card: %q", moved)
	}
}

// An ignored entry is skipped whole, so a DHCP document on its card still gives an address, and the warning
// still shows where that document goes.
func TestComparisonWarnsBesideAnIgnoredDummy(t *testing.T) {
	ignored := cards("{interface: eth1, ignore: true, dummy: true}") + "---\n" + link("eth0", "mtu: 1400\n")
	asked := ignored + "---\n" + yamlDoc("DHCPv4Config", "name: eth1\n")
	if got := warnedBetween(t, asked, asked); len(got) != 0 {
		t.Errorf("the DHCP card stays: %q", got)
	}
	if got := warnedBetween(t, asked, ignored); len(got) != 1 || !strings.HasPrefix(got[0], "no-address: ") {
		t.Errorf("the DHCP card goes: %q", got)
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
		if got := evictionFindings(cfg, noSecret); len(got) != want || want == 1 && !strings.Contains(got[0].message, "memory.available, nodefs.available") {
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
	if got := evictionFindings(cfg, noSecret); len(got) != 1 || !strings.Contains(got[0].message, "switches others off: nodefs.available") {
		t.Errorf("%+v", got)
	}
}
