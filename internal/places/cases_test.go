package places

import (
	"strconv"
	"strings"
)

// The cases of the rules of docs/design/way-of-working.md, "What wins". Every expected result is
// written by hand from the rules, before the function that gives it.
//
// The machine is walnut, a control plane in the groups storage and rack, unless a case says
// otherwise. A text is named by its position in the case. want says for each setting which text
// wins and what stands under it:
//
//	"1"             text 1 gives it, nothing else does
//	"1 beats 0"     text 1 wins over text 0, which gives something else
//	"1 same 0"      text 0 gives the same: it counts once, at the narrower place
//	"differ 0 1"    refused by that rule, the texts 0 and 1 being its sides; "beside 2" follows
//	                where text 2 speaks of the setting too
//
// A case names every setting that its texts hold.

type at struct {
	place string // base, all, controlplane, worker, group:<name>, machine
	own   bool
	yaml  string
}

type rulesCase struct {
	name, rule string
	worker     bool     // the machine is a worker
	groups     []string // nil for storage and rack
	texts      []at
	want       map[string]string
	by         string // the deliberate break that must make it fail, "" for a control
}

const (
	widestWins   = "widest wins"
	refusalsOff  = "refusals off"
	libraryFirst = "library beats own"
	deleteUnseen = "delete ignored"
	nullCounts   = "null taken as a value"
)

func lib(place, y string) at { return at{place: place, yaml: y} }
func own(place, y string) at { return at{place: place, own: true, yaml: y} }

func doc(kind, body string) string { return "apiVersion: v1alpha1\nkind: " + kind + "\n" + body }
func label(k, v string) string     { return doc("KubeNodeConfig", "labels:\n  "+k+": "+v+"\n") }
func link(body string) string      { return doc("LinkConfig", "name: lan0\n"+body) }
func times(list string) string     { return doc("TimeSyncConfig", "ntp:\n  servers: "+list+"\n") }
func subnets(list string) string   { return doc("KubeNetworkConfig", "podSubnets: "+list+"\n") }
func sink(v string) string         { return doc("EventSinkConfig", "endpoint: "+v+"\n") }
func web(body string) string       { return doc("ContainerConfig", "name: web\n"+body) }
func external(url string) string {
	return doc("KubeExternalManifestConfig", "name: extra\nurl: "+url+"\n")
}
func password(v string) string {
	return doc("RegistryAuthConfig", "name: mirror.example.test\npassword: "+v+"\n")
}
func service(files string) string {
	return doc("ExtensionServiceConfig", "name: probe\nconfigFiles:\n"+files)
}
func file(path, content string) string {
	return "  - mountPath: " + path + "\n    content: " + content + "\n"
}
func cards(body string) string { return "machine:\n  network:\n    interfaces:\n" + body }
func kubelet(pods string) string {
	return "machine:\n  kubelet:\n    extraConfig:\n      maxPods: " + pods + "\n"
}
func reserved(v string) string {
	return "machine:\n  kubelet:\n    extraConfig:\n      systemReserved: " + v + "\n"
}
func webhook(v string) string { return doc("KubeAuthenticationWebhookConfig", "version: "+v+"\n") }
func exempt(list string) string {
	return doc("KubeAdmissionControlConfig", "name: PodSecurity\nconfiguration:\n  exemptions:\n    namespaces: "+list+"\n")
}
func manifest(text string) string {
	return doc("KubeInlineManifestConfig", "name: token\nmanifest: |\n  apiVersion: v1\n  kind: Secret\n  stringData:\n    token: "+text+"\n")
}

const (
	reserve  = "|/machine/kubelet/extraConfig/systemReserved"
	pods     = "|/machine/kubelet/extraConfig/maxPods"
	ifaces   = "|/machine/network/interfaces"
	disk     = "KubeNodeConfig|/labels/disk"
	rack     = "KubeNodeConfig|/labels/rack"
	tier     = "KubeNodeConfig|/labels/tier"
	labels   = "KubeNodeConfig|/labels"
	mtu      = "LinkConfig/lan0|/mtu"
	up       = "LinkConfig/lan0|/up"
	ntp      = "TimeSyncConfig|/ntp"
	servers  = "TimeSyncConfig|/ntp/servers"
	subnet   = "KubeNetworkConfig|/podSubnets"
	secret   = "RegistryAuthConfig/mirror.example.test|/password"
	files    = "ExtensionServiceConfig/probe|/configFiles"
	image    = "ContainerConfig/web|/image"
	profile  = "ContainerConfig/web|/security/profile"
	access   = "ContainerConfig/web|/security/machinedAccess"
	security = "ContainerConfig/web|/security"
	address  = "KubeExternalManifestConfig/extra|/url"
	endpoint = "EventSinkConfig|/endpoint"
	version  = "KubeAuthenticationWebhookConfig|/version"
	exempted = "KubeAdmissionControlConfig/PodSecurity|/configuration/exemptions/namespaces"
	inCPU    = "/machine/kubelet/extraConfig/systemReserved/cpu"
	inMemory = "/machine/kubelet/extraConfig/systemReserved/memory"
	inline   = "KubeInlineManifestConfig/token|/manifest"
	outside  = "KubeNodeConfig|/labels/node.kubernetes.io~1exclude-from-external-load-balancers"
	wholeWeb = "ContainerConfig/web|"
	gone     = "{$patch: delete}"
	noLabels = "apiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels: " + gone + "\n"
)

// situations are the rows of the table under "What wins", in its order. The last row, a setting in
// an old Talos field and in the newer document, needs the compiler's table of the two forms and is
// tested where stored state is read.
var situations = []rulesCase{
	{name: "workers 110, storage 200: a machine in storage", rule: "the narrower place wins", worker: true,
		texts: []at{own("worker", kubelet("110")), own("group:storage", kubelet("200"))},
		want:  map[string]string{pods: "1 beats 0"}, by: widestWins},
	{name: "workers 110, storage 200: another worker", rule: "a group counts for its members only", worker: true, groups: []string{"rack"},
		texts: []at{own("worker", kubelet("110")), own("group:storage", kubelet("200"))},
		want:  map[string]string{pods: "0"}},
	{name: "storage attaches 9000 and types 1500", rule: "at one place what is typed there wins",
		texts: []at{lib("group:storage", link("mtu: 9000\n")), own("group:storage", link("mtu: 1500\n"))},
		want:  map[string]string{mtu: "1 beats 0"}, by: libraryFirst},
	{name: "storage's fragment asks a size, walnut types another", rule: "a value counts at the place where it is typed",
		texts: []at{lib("group:storage", label("disk", `"450"`)), own("machine", label("disk", `"300"`))},
		want:  map[string]string{disk: "1 beats 0"}, by: widestWins},
	{name: "one fragment at workers and at storage", rule: "it counts once, at the narrower place", worker: true,
		texts: []at{lib("worker", kubelet("110")), lib("group:storage", kubelet("110"))},
		want:  map[string]string{pods: "1 same 0"}, by: widestWins},
	{name: "walnut in two groups that differ", rule: "refused, both sides named",
		texts: []at{lib("group:storage", label("disk", `"450"`)), own("group:rack", label("disk", `"200"`))},
		want:  map[string]string{disk: "differ 0 1"}, by: refusalsOff},
	{name: "two attached fragments at one place differ", rule: "refused, both sides named",
		texts: []at{lib("all", label("disk", `"450"`)), lib("all", label("disk", `"200"`))},
		want:  map[string]string{disk: "differ 0 1"}, by: refusalsOff},
	{name: "time servers differ at two places", rule: "refused, also when one is narrower",
		texts: []at{lib("all", times("[a.example.test]")), own("machine", times("[b.example.test]"))},
		want:  map[string]string{servers: "lists 0 1"}, by: refusalsOff},
}

// measured are the cases of the measurement (docs/design/research/20261227-settings-by-place.md),
// each with the winner in place of the composed value. Its four on the delete of a block are in deletes.
var measured = []rulesCase{
	{name: "single value, two places", rule: "the narrowest wins",
		texts: []at{lib("group:storage", label("disk", `"500"`)), lib("all", label("disk", `"450"`))},
		want:  map[string]string{disk: "0 beats 1"}, by: widestWins},
	{name: "single value, three places", rule: "the narrowest wins",
		texts: []at{own("machine", label("disk", "m")), lib("controlplane", label("disk", "cp")), lib("all", label("disk", "all"))},
		want:  map[string]string{disk: "0 beats 1 2"}, by: widestWins},
	{name: "own against library at one place", rule: "own wins",
		texts: []at{own("machine", label("disk", `"512"`)), lib("machine", label("disk", `"1024"`))},
		want:  map[string]string{disk: "0 beats 1"}, by: libraryFirst},
	{name: "own taken out", rule: "the library value stands",
		texts: []at{lib("machine", label("disk", `"1024"`))}, want: map[string]string{disk: "0"}},
	{name: "two groups differ", rule: "equally narrow and different: refused",
		texts: []at{lib("group:storage", label("disk", `"450"`)), lib("group:rack", label("disk", `"200"`))},
		want:  map[string]string{disk: "differ 0 1"}, by: refusalsOff},
	{name: "two groups differ, and the machine has a value", rule: "the narrower value wins",
		texts: []at{own("machine", label("disk", `"300"`)), lib("group:storage", label("disk", `"450"`)), lib("group:rack", label("disk", `"200"`))},
		want:  map[string]string{disk: "0 beats 1 2"}, by: widestWins},
	{name: "two library fragments at one place differ", rule: "refused",
		texts: []at{lib("all", label("disk", `"450"`)), lib("all", label("disk", `"200"`))},
		want:  map[string]string{disk: "differ 0 1"}, by: refusalsOff},

	{name: "0 over a number", rule: "0 is a value",
		texts: []at{own("machine", link("mtu: 0\n")), lib("all", link("mtu: 9000\n"))},
		want:  map[string]string{mtu: "0 beats 1"}, by: widestWins},
	{name: "empty text over a map value", rule: "empty text is a value",
		texts: []at{own("machine", label("rack", `""`)), lib("all", label("rack", "r1"))},
		want:  map[string]string{rack: "0 beats 1"}, by: widestWins},
	{name: "a document's own setting called version", rule: "a setting, not the document's identity",
		texts: []at{own("machine", webhook("v1beta1")), lib("all", webhook("v1"))},
		want:  map[string]string{version: "0 beats 1"}, by: widestWins},
	{name: "empty text over a text field", rule: "empty text is a value",
		texts: []at{own("machine", sink(`""`)), lib("all", sink("192.0.2.9:4000"))},
		want:  map[string]string{endpoint: "0 beats 1"}, by: widestWins},
	{name: "false over true", rule: "false is a value",
		texts: []at{own("machine", link("up: false\n")), lib("all", link("up: true\n"))},
		want:  map[string]string{up: "0 beats 1"}, by: widestWins},
	{name: "null over a value", rule: "a null says nothing: the wider value stays, and the block is an empty one",
		texts: []at{own("machine", label("rack", "null")), lib("all", label("rack", "r1"))},
		want:  map[string]string{labels: "0", rack: "1"}, by: nullCounts},
	{name: "a yes/no the narrower text leaves out", rule: "nothing narrower says it: the wider yes stays",
		texts: []at{own("machine", web("image: reg.example.test/web:2\nsecurity:\n  profile: restricted\n")),
			lib("all", web("image: reg.example.test/web:1\nsecurity:\n  machinedAccess: true\n"))},
		want: map[string]string{image: "0 beats 1", profile: "0", access: "1"}, by: widestWins},
	{name: "an address with fewer parts over one with more", rule: "the narrower address, whole",
		texts: []at{own("machine", external("https://example.test")), lib("all", external("https://example.test/a.yaml?v=1"))},
		want:  map[string]string{address: "0 beats 1"}, by: widestWins},

	{name: "list at one place", rule: "as written",
		texts: []at{own("machine", times("[a.example.test]"))}, want: map[string]string{servers: "0"}},
	{name: "same list at two places", rule: "it counts once",
		texts: []at{own("machine", times("[a.example.test]")), lib("all", times("[a.example.test]"))},
		want:  map[string]string{servers: "0 same 1"}, by: widestWins},
	{name: "own list against library list at one place", rule: "own only",
		texts: []at{own("machine", times("[a.example.test]")), lib("machine", times("[b.example.test]"))},
		want:  map[string]string{servers: "0 beats 1"}, by: libraryFirst},
	{name: "a list at a place over the generated base's", rule: "the base's lists give way, whole",
		texts: []at{own("machine", exempt("[apps]")), lib("base", exempt("[kube-system]"))},
		want:  map[string]string{exempted: "0 beats 1"}, by: widestWins},
	{name: "different added lists at two places", rule: "refused",
		texts: []at{lib("group:storage", times("[b.example.test]")), lib("all", times("[a.example.test]"))},
		want:  map[string]string{servers: "lists 0 1"}, by: refusalsOff},
	{name: "different replaced lists at two places", rule: "refused",
		texts: []at{own("machine", subnets("[10.2.0.0/16]")), lib("all", subnets("[10.1.0.0/16]"))},
		want:  map[string]string{subnet: "lists 0 1"}, by: refusalsOff},
	{name: "replaced list, own against library", rule: "own only",
		texts: []at{own("machine", subnets("[10.2.0.0/16]")), lib("machine", subnets("[10.1.0.0/16]"))},
		want:  map[string]string{subnet: "0 beats 1"}, by: libraryFirst},
	{name: "keyed list, different entries at two places", rule: "one list: refused",
		texts: []at{lib("controlplane", service(file("/a", "x"))), lib("all", service(file("/b", "y")))},
		want:  map[string]string{files: "lists 0 1"}, by: refusalsOff},
	{name: "keyed list, same at two places", rule: "it counts once, in whatever order its keys are written",
		texts: []at{own("machine", service(file("/a", "x"))), lib("all", service("  - content: x\n    mountPath: /a\n"))},
		want:  map[string]string{files: "0 same 1"}, by: widestWins},
	{name: "keyed list, own against library", rule: "own only",
		texts: []at{own("machine", service(file("/a", "x"))), lib("machine", service(file("/b", "y")))},
		want:  map[string]string{files: "0 beats 1"}, by: libraryFirst},
	{name: "network cards with VLANs, two places", rule: "one list: refused",
		texts: []at{lib("controlplane", cards("      - interface: eth0\n        vlans:\n          - vlanId: 10\n")),
			lib("all", cards("      - interface: eth0\n        mtu: 9000\n"))},
		want: map[string]string{ifaces: "lists 0 1"}, by: refusalsOff},

	{name: "named document, different settings", rule: "both",
		texts: []at{own("machine", link("up: true\n")), lib("all", link("mtu: 9000\n"))},
		want:  map[string]string{up: "0", mtu: "1"}},
	{name: "named document, same setting", rule: "the narrowest wins",
		texts: []at{own("machine", link("mtu: 1500\n")), lib("all", link("mtu: 9000\n"))},
		want:  map[string]string{mtu: "0 beats 1"}, by: widestWins},
	{name: "delete over a value", rule: "the narrower absent wins",
		texts: []at{own("machine", label("rack", gone)), lib("all", label("rack", "r1"))},
		want:  map[string]string{rack: "0 beats 1"}, by: deleteUnseen},
	{name: "delete of a setting the base holds", rule: `absent; a "/" inside a key is one key`,
		texts: []at{own("machine", label("node.kubernetes.io/exclude-from-external-load-balancers", gone)),
			lib("base", label("node.kubernetes.io/exclude-from-external-load-balancers", `""`))},
		want: map[string]string{outside: "0 beats 1"}, by: deleteUnseen},
	{name: "value over a delete", rule: "the narrower value wins",
		texts: []at{own("machine", label("rack", "r2")), lib("all", label("rack", gone))},
		want:  map[string]string{rack: "0 beats 1"}, by: widestWins},
	{name: "secret reference at two places", rule: "the narrower reference",
		texts: []at{own("machine", password("!bwref second")), lib("all", password("!bwref first"))},
		want:  map[string]string{secret: "0 beats 1"}, by: widestWins},
	{name: "same list holding a reference, two places", rule: "it counts once",
		texts: []at{own("machine", times("[!bwref first]")), lib("all", times("[!bwref first]"))},
		want:  map[string]string{servers: "0 same 1"}, by: widestWins},
	{name: "embedded document at two places", rule: "the narrower document, whole",
		texts: []at{own("machine", manifest("!bwref second")), lib("all", manifest("!bwref first"))},
		want:  map[string]string{inline: "0 beats 1"}, by: widestWins},
}

// added are inputs the measurement did not try.
var added = []rulesCase{
	{name: "null over a value in a free-form map", rule: "a null says nothing",
		texts: []at{own("machine", kubelet("null")), lib("all", kubelet("110"))},
		want:  map[string]string{strings.TrimSuffix(pods, "/maxPods"): "0", pods: "1"}, by: nullCounts},
	{name: "null beside a refused pair", rule: "it is no third side",
		texts: []at{lib("all", label("disk", `"450"`)), lib("all", label("disk", "null")), lib("all", label("disk", `"200"`))},
		want:  map[string]string{labels: "1", disk: "differ 0 2"}, by: nullCounts},
	{name: "number against the same text", rule: "110 and \"110\" are two values",
		texts: []at{lib("group:storage", kubelet("110")), lib("group:rack", kubelet(strconv.Quote("110")))},
		want:  map[string]string{pods: "differ 0 1"}, by: refusalsOff},
	{name: "an empty block under a wider setting in it", rule: "an empty block is a setting and takes nothing away",
		texts: []at{own("machine", web("security: {}\n")), lib("all", web("security:\n  profile: restricted\n"))},
		want:  map[string]string{security: "0", profile: "1"}},
	{name: "own at a wider place against a library list at a narrower one", rule: "own wins at its own place only: refused",
		texts: []at{own("all", times("[a.example.test]")), lib("machine", times("[b.example.test]"))},
		want:  map[string]string{servers: "lists 0 1"}, by: refusalsOff},
}

// mixed are the cases of a value or a list at a path where another text has a block with settings in
// it. No finished text can hold both. A side at another path than the setting's is named with its path.
var mixed = []rulesCase{
	{name: "a value at a narrower place than a block", rule: "refused, both sides named",
		texts: []at{own("machine", reserved("none")), lib("all", reserved("{cpu: 1, memory: 1Gi}"))},
		want:  map[string]string{reserve: "block 0 1(" + inCPU + ") 1(" + inMemory + ")"}, by: refusalsOff},
	{name: "a block at a narrower place than a value", rule: "refused, both sides named",
		texts: []at{own("machine", reserved("{cpu: 1}")), lib("all", reserved("none"))},
		want:  map[string]string{reserve: "block 0(" + inCPU + ") 1"}, by: refusalsOff},
	{name: "a list at a narrower place than a block", rule: "refused, both sides named",
		texts: []at{own("machine", reserved("[a]")), lib("all", reserved("{cpu: 1}"))},
		want:  map[string]string{reserve: "block 0 1(" + inCPU + ")"}, by: refusalsOff},
	{name: "an own value and a library block at one place", rule: "own wins: the block is gone, and shown",
		texts: []at{own("machine", reserved("none")), lib("machine", reserved("{cpu: 1}"))},
		want:  map[string]string{reserve: "0 beats 1(" + inCPU + ")"}, by: libraryFirst},
	{name: "an own block and a library value at one place", rule: "own wins: the value is gone, and shown",
		texts: []at{own("machine", reserved("{cpu: 1}")), lib("machine", reserved("none"))},
		want:  map[string]string{reserve + "/cpu": "0 beats 1(" + strings.TrimPrefix(reserve, "|") + ")"}, by: libraryFirst},
	{name: "an own block hides a library value, and a wider place fills the block too", rule: "the hidden value refuses nothing",
		texts: []at{own("machine", reserved("{cpu: 1}")), lib("machine", reserved("none")), lib("all", reserved("{memory: 1Gi}"))},
		want:  map[string]string{reserve + "/cpu": "0 beats 1(" + strings.TrimPrefix(reserve, "|") + ")", reserve + "/memory": "2"}, by: libraryFirst},
	{name: "a value under a delete, and a narrower block", rule: "what a delete took away refuses nothing",
		texts: []at{lib("all", reserved("none")), lib("controlplane", reserved(gone)), own("machine", reserved("{cpu: 1}"))},
		want:  map[string]string{reserve: "1 beats 0", reserve + "/cpu": "2 beats 1"}, by: deleteUnseen},
	{name: "a value, and a block that a narrower place deletes", rule: "what a delete took away refuses nothing",
		texts: []at{lib("all", reserved("{cpu: 1}")), lib("controlplane", reserved(gone)), own("machine", reserved("none"))},
		want:  map[string]string{reserve: "2 beats 1", reserve + "/cpu": "1 beats 0"}, by: deleteUnseen},
}

// deletes are the cases of "$patch: delete". A delete of a setting, a block or a document says
// "absent" for everything inside it, with the strength of the text it stands in; then the two rules
// decide for each setting inside, as for any value. Everything that a delete took away is shown:
//
//   - nothing stays inside: one line for the block or document, which lists what it beats, each
//     with its own path: "0 beats 1(/labels/rack)";
//   - something stays: its line ("1 beats 0", the delete being text 0), and a line for each other
//     setting that the delete beat ("0 beats 2"). The block has a line
//     only for what the delete beat at the block itself.
var deletes = []rulesCase{
	{name: "delete of a block that a wider place fills", rule: "absent with everything in it",
		texts: []at{own("machine", noLabels), lib("all", label("rack", "r1"))},
		want:  map[string]string{labels: "0 beats 1(/labels/rack)"}, by: deleteUnseen},
	// The measurement's program refuses this one. Own beats library here as for any value.
	{name: "delete of a block and a setting in it at one place", rule: "own wins: the block is gone",
		texts: []at{own("machine", noLabels), lib("machine", label("rack", "r1"))},
		want:  map[string]string{labels: "0 beats 1(/labels/rack)"}, by: libraryFirst},
	{name: "a library delete of a block and an own setting in it at one place", rule: "own wins: the setting stays",
		texts: []at{lib("machine", noLabels), own("machine", label("rack", "r1"))},
		want:  map[string]string{rack: "1 beats 0"}, by: libraryFirst},
	{name: "equally strong, one deletes a block and one sets in it", rule: "refused, both sides named",
		texts: []at{lib("group:storage", noLabels), lib("group:rack", label("rack", "r1"))},
		want:  map[string]string{rack: "deleted 0 1"}, by: refusalsOff},
	// The measurement's program refuses this one too. The narrower place wins here as for any value.
	{name: "setting inside a block that a wider place deletes", rule: "the narrower setting stays, alone",
		texts: []at{lib("all", noLabels), own("machine", label("rack", "r1")), lib("base", label("disk", "d1"))},
		want:  map[string]string{rack: "1 beats 0", disk: "0 beats 2"}, by: widestWins},
	{name: "all set three labels, workers delete the block, the machine sets one", rule: "one stays, two are shown as absent", worker: true,
		texts: []at{lib("all", doc("KubeNodeConfig", "labels:\n  rack: r1\n  disk: d1\n  tier: t1\n")), lib("worker", noLabels), own("machine", label("rack", "r2"))},
		want:  map[string]string{rack: "2 beats 0 1", disk: "1 beats 0", tier: "1 beats 0"}, by: deleteUnseen},
	{name: "two groups differ inside a block that the machine deletes", rule: "the delete counts first: not refused",
		texts: []at{own("machine", noLabels), lib("group:storage", label("disk", `"450"`)), lib("group:rack", label("disk", `"200"`))},
		want:  map[string]string{labels: "0 beats 1(/labels/disk) 2(/labels/disk)"}, by: deleteUnseen},
	{name: "two groups give two lists inside a block that the machine deletes", rule: "the delete counts first: not refused",
		texts: []at{own("machine", doc("TimeSyncConfig", "ntp: "+gone+"\n")), lib("group:storage", times("[a.example.test]")), lib("group:rack", times("[b.example.test]"))},
		want:  map[string]string{ntp: "0 beats 1(/ntp/servers) 2(/ntp/servers)"}, by: deleteUnseen},
	{name: "a narrower delete over a wider list", rule: "a delete is not a list: the narrower wins",
		texts: []at{own("machine", times(gone)), lib("all", times("[a.example.test]"))},
		want:  map[string]string{servers: "0 beats 1"}, by: deleteUnseen},
	{name: "a narrower list over a wider delete", rule: "a delete is not a list: the narrower wins",
		texts: []at{own("machine", times("[a.example.test]")), lib("all", times(gone))},
		want:  map[string]string{servers: "0 beats 1"}, by: widestWins},
	{name: "a delete takes an empty block, and a narrower setting in it stays", rule: "the block has a line of its own for what the delete beat there",
		texts: []at{lib("all", web("security: {}\n")), lib("controlplane", web("security: "+gone+"\n")), own("machine", web("security:\n  profile: restricted\n"))},
		want:  map[string]string{security: "1 beats 0", profile: "2 beats 1"}, by: deleteUnseen},
	{name: "delete of what nothing holds", rule: "no error, and it beats nothing",
		texts: []at{own("machine", noLabels)},
		want:  map[string]string{labels: "0"}, by: deleteUnseen},
	{name: "delete of a block only the base holds", rule: "absent with everything in it",
		texts: []at{own("machine", noLabels), lib("base", doc("KubeNodeConfig", "labels:\n  rack: r1\n  disk: d1\n"))},
		want:  map[string]string{labels: "0 beats 1(/labels/disk) 1(/labels/rack)"}, by: deleteUnseen},
	{name: "a delete inside a block that a narrower place deletes", rule: "both say absent: it counts once",
		texts: []at{own("machine", noLabels), lib("all", label("rack", gone))},
		want:  map[string]string{labels: "0 same 1(/labels/rack)"}, by: deleteUnseen},
	{name: "delete of a document that a wider place fills", rule: "absent with everything in it",
		texts: []at{own("machine", web("$patch: delete\n")), lib("all", web("image: reg.example.test/web:1\n"))},
		want:  map[string]string{wholeWeb: "0 beats 1(/image)"}, by: deleteUnseen},
	{name: "setting in a document that a wider place deletes", rule: "the narrower setting stays, alone",
		texts: []at{lib("controlplane", web("$patch: delete\n")), own("machine", web("image: reg.example.test/web:2\n")), lib("all", web("security:\n  profile: restricted\n"))},
		want:  map[string]string{image: "1 beats 0", profile: "0 beats 2"}, by: widestWins},
}

// several are cases of more than two sides, where one rule must not hide another or lose a side.
var several = []rulesCase{
	{name: "single values over a list of the base", rule: "the base's list makes no list of them: the narrowest wins",
		texts: []at{lib("base", reserved("[]")), lib("all", reserved("a")), own("machine", reserved("b"))},
		want:  map[string]string{reserve: "2 beats 0 1"}, by: widestWins},
	{name: "an empty block over a wider list", rule: "one list differs from no other: the narrower wins",
		texts: []at{lib("all", reserved("[a]")), own("machine", reserved("{}"))},
		want:  map[string]string{reserve: "1 beats 0"}, by: widestWins},
	{name: "an empty block over a value and a block", rule: "the empty block takes neither away: refused",
		texts: []at{lib("all", reserved("a")), lib("controlplane", reserved("{cpu: 1}")), own("machine", reserved("{}"))},
		want:  map[string]string{reserve: "block 0 1(" + inCPU + ") beside 2"}, by: refusalsOff},
	{name: "a value over a block in which two groups differ", rule: "the value and both groups are the sides",
		texts: []at{lib("group:storage", reserved("{cpu: 1}")), lib("group:rack", reserved("{cpu: 2}")), own("machine", reserved("a"))},
		want:  map[string]string{reserve: "block 0(" + inCPU + ") 1(" + inCPU + ") 2"}, by: refusalsOff},
	{name: "two places give a value where a third gives a block", rule: "all three are sides",
		texts: []at{lib("all", reserved("a")), lib("controlplane", reserved("a")), own("machine", reserved("{cpu: 1}"))},
		want:  map[string]string{reserve: "block 0 1 2(" + inCPU + ")"}, by: refusalsOff},
	{name: "two groups differ over a value of the base", rule: "the base's value is named beside them",
		texts: []at{lib("base", label("disk", "a")), lib("group:storage", label("disk", "b")), lib("group:rack", label("disk", "c"))},
		want:  map[string]string{disk: "differ 1 2 beside 0"}, by: refusalsOff},
	{name: "a group deletes and a group sets, over a value of the base", rule: "the base's value is named beside them",
		texts: []at{lib("base", label("disk", "a")), lib("group:storage", label("disk", gone)), lib("group:rack", label("disk", "c"))},
		want:  map[string]string{disk: "deleted 1 2 beside 0"}, by: refusalsOff},
	{name: "own hides a delete at one of two groups that disagree", rule: "the hidden delete is no side, and is named beside them",
		texts: []at{own("group:storage", label("disk", "a")), lib("group:storage", label("disk", gone)), lib("group:rack", label("disk", gone))},
		want:  map[string]string{disk: "deleted 0 2 beside 1"}, by: refusalsOff},
	{name: "own hides a library block, and a wider block refuses the own value", rule: "the hidden side is named beside them",
		texts: []at{own("machine", reserved("a")), lib("machine", reserved("{cpu: 1}")), lib("all", reserved("{memory: 1Gi}"))},
		want:  map[string]string{reserve: "block 0 2(" + inMemory + ") beside 1(" + inCPU + ")"}, by: refusalsOff},
	{name: "a delete of a setting under a delete of its document", rule: "both say absent, and it is named",
		texts: []at{lib("all", label("rack", gone)), lib("controlplane", doc("KubeNodeConfig", "$patch: delete\n")), own("machine", label("disk", "d"))},
		want:  map[string]string{disk: "2 beats 1", rack: "1 same 0"}, by: deleteUnseen},
	{name: "own value over a library delete of a wider block", rule: "own wins at the block, and the delete counts inside it",
		texts: []at{own("machine", reserved("a")), lib("machine", reserved(gone)), lib("all", reserved("{cpu: 1}"))},
		want:  map[string]string{reserve: "0 beats 1", "|" + inCPU: "1 beats 2"}, by: deleteUnseen},
	{name: "a value over two lists of one place", rule: "they are no two places: the narrower wins",
		texts: []at{lib("all", reserved("[a]")), lib("all", reserved("[b]")), own("machine", reserved("c"))},
		want:  map[string]string{reserve: "2 beats 0 1"}, by: widestWins},
	{name: "two lists at one place", rule: "equally strong, and they differ",
		texts: []at{lib("all", reserved("[a]")), lib("all", reserved("[b]"))},
		want:  map[string]string{reserve: "differ 0 1"}, by: refusalsOff},
	{name: "two equally strong deletes, one of the block around the other", rule: "the wider block's is named",
		texts: []at{lib("base", reserved("{cpu: 1}")), lib("all", reserved("{cpu: "+gone+"}")), lib("all", reserved(gone)), own("machine", reserved("{memory: 1Gi}"))},
		want:  map[string]string{"|" + inCPU: "2 beats 0 same 1", "|" + inMemory: "3 beats 2"}, by: deleteUnseen},
	{name: "two lists over a delete inside", rule: "the delete has its own line",
		texts: []at{lib("base", reserved("{cpu: "+gone+"}")), lib("all", reserved("[a]")), lib("controlplane", reserved("[b]"))},
		want:  map[string]string{reserve: "lists 1 2", "|" + inCPU: "0"}, by: refusalsOff},
	{name: "a narrower delete inside a wider one", rule: "it has its own line, as it beats what the wider one does not",
		texts: []at{lib("all", reserved(gone)), lib("controlplane", reserved("{cpu: 1}")), own("machine", reserved("{cpu: "+gone+"}"))},
		want:  map[string]string{reserve: "0", "|" + inCPU: "2 beats 1 same 0"}, by: widestWins},
	{name: "one text gives a setting twice, under a narrower text", rule: "refused, as the text does not say which it means",
		texts: []at{lib("all", label("disk", "a")+"---\n"+label("disk", "b")), own("machine", label("disk", "c"))},
		want:  map[string]string{"KubeNodeConfig|": "twice 0 0", disk: "differ 0 0 beside 1"}, by: refusalsOff},
	{name: "one text sets and deletes a setting, under a narrower text", rule: "refused, as the text does not say which it means",
		texts: []at{lib("all", label("disk", "a")+"---\n"+label("disk", gone)), own("machine", label("disk", "c"))},
		want:  map[string]string{"KubeNodeConfig|": "twice 0 0", disk: "deleted 0 0 beside 1"}, by: refusalsOff},
	{name: "one text gives a setting twice, under an own value over the block", rule: "refused, as the text does not say which it means",
		texts: []at{lib("machine", reserved("{cpu: 1}")+"---\n"+reserved("{cpu: 2}")), own("machine", reserved("a"))},
		want:  map[string]string{"|": "twice 0 0", reserve: "1 beats 0(" + inCPU + ")", "|" + inCPU: "differ 0 0"}, by: refusalsOff},
	{name: "one text sets and deletes a setting, under an own value over the block", rule: "refused, as the text does not say which it means",
		texts: []at{lib("machine", reserved("{cpu: 1}")+"---\n"+reserved("{cpu: "+gone+"}")), own("machine", reserved("a"))},
		want:  map[string]string{"|": "twice 0 0", reserve: "1 beats 0(" + inCPU + ")", "|" + inCPU: "deleted 0 0"}, by: refusalsOff},
	{name: "one text sets a setting and deletes its block, under an own value over the block", rule: "refused, as the text does not say which it means",
		texts: []at{lib("machine", reserved("{cpu: 1}")+"---\n"+reserved(gone)), own("machine", reserved("a"))},
		want:  map[string]string{"|": "twice 0 0", reserve: "1 beats 0 0(" + inCPU + ")", "|" + inCPU: "deleted 0 0"}, by: refusalsOff},
	{name: "one text gives a value and deletes its block, under an own setting in the block", rule: "refused at the block, and the delete counts inside it",
		texts: []at{lib("all", reserved("{cpu: 1}")), lib("machine", reserved("a")+"---\n"+reserved(gone)), own("machine", reserved("{memory: 1Gi}"))},
		want:  map[string]string{"|": "twice 1 1", reserve: "deleted 1 1", "|" + inCPU: "1 beats 0", "|" + inMemory: "2 beats 1 1(" + reserve[1:] + ")"}, by: refusalsOff},
	{name: "a delete inside a block that a value refuses", rule: "the refusal does not touch it: it has its own line",
		texts: []at{lib("all", reserved("a")), lib("controlplane", reserved("{cpu: 1}")), own("machine", reserved("{memory: "+gone+"}"))},
		want:  map[string]string{reserve: "block 0 1(" + inCPU + ")", "|" + inMemory: "2"}, by: refusalsOff},
	{name: "refusals of two rules", rule: "both, in the order of the keys",
		texts: []at{lib("all", doc("KubeNodeConfig", "labels: {disk: a, rack: a}\n")), lib("all", doc("KubeNodeConfig", "labels: {disk: {b: c}, rack: b}\n"))},
		want:  map[string]string{disk: "block 0 1(/labels/disk/b)", rack: "differ 0 1"}, by: refusalsOff},
}
