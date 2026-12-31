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

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/places"
	"github.com/ginsys/bronzeward/internal/provider"
)

// The warnings of the comparison (persistence-api.md §3.7).

const (
	twoGatewaysSaid = "two-default-gateways: Two cards have a default gateway of the same priority (IPv4): eth0 and eth1. " +
		"Only one is used. Take one away or give one another metric."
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
