package compile

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/siderolabs/talos/pkg/machinery/kernel"
	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// RuleTwoForms refuses a setting that one text gives in the old form and another in a newer document:
// the node would not get both as written (compilation.md §6 step 7).
const RuleTwoForms Rule = "two-forms"

// pair is settings of a field of the old configuration that Talos marks as deprecated, and the newer
// document that gives the same.
type pair struct {
	old   string // the field, dot-separated
	under string // what follows a setting's name in the old form
	doc   string // the newer document's kind
	// inOld and inDoc are the settings that the field's value and a document give: by what makes two of
	// them one setting, the name as written. A setting named "" is the list as a whole.
	inOld, inDoc func(*yaml.Node) map[string]string
	advice       string
}

const (
	takeOneOff = "take one of the two off"
	wholeList  = "the old list is not used at all: write the entries you need from it into the newer document, " +
		"then take the old list off"
	// A KubeAuthorizerConfig holds one authorizer, not the list.
	everyAuthorizer = "the old list is not used at all: write each authorizer you need from it as a " +
		"KubeAuthorizerConfig of its own, then take the old list off"
	unusedDocument = "the newer document is not used beside the old API server section: take it off, or move the " +
		"whole section to a KubeAPIServerConfig"
)

var pairs = append([]pair{
	{old: "machine.udev.rules", doc: "UdevRulesConfig", inOld: whole, inDoc: whole, advice: wholeList},
	{old: "cluster.acceptedCAs", doc: "KubeAPIServerCAConfig", inOld: whole, inDoc: whole, advice: wholeList},
	{old: "cluster.apiServer.authorizationConfig", doc: "KubeAuthorizerConfig", inOld: whole, inDoc: whole, advice: everyAuthorizer},
	{old: "cluster.apiServer", doc: "KubeAuthenticationConfig", inOld: whole, inDoc: whole, advice: unusedDocument},
	{old: "machine.sysctls", doc: "SysctlConfig", inOld: eachMember(kernelPath(kernel.Sysctl)), inDoc: inMember("params", kernelPath(kernel.Sysctl))},
	{old: "machine.sysfs", doc: "SysfsConfig", inOld: eachMember(kernelPath(kernel.Sysfs)), inDoc: inMember("params", kernelPath(kernel.Sysfs))},
	{old: "machine.env", doc: "EnvironmentConfig", inOld: eachMember(asWritten), inDoc: inMember("variables", asWritten)},
	{old: "machine.registries.mirrors", doc: "RegistryMirrorConfig", inOld: eachMember(asWritten), inDoc: documentName(asWritten)},
	{old: "machine.registries.config", under: "auth", doc: "RegistryAuthConfig", inOld: holding("auth"), inDoc: documentName(asWritten)},
	{old: "machine.registries.config", under: "tls", doc: "RegistryTLSConfig", inOld: holding("tls"), inDoc: documentName(asWritten)},
	{old: "machine.kernel.modules", doc: "KernelModuleConfig", inOld: listed("name", asWritten), inDoc: documentName(asWritten)},
	{old: "machine.files", doc: "EtcFileConfig", inOld: listed("path", path.Clean), inDoc: documentName(underEtc)},
}, interfacePairs()...)

// notCompared are the other deprecated fields. A new one of the pinned library fails the test that
// reads this table, until it is added here or to pairs.
var notCompared = []string{
	// Talos adds the entries of both forms together.
	"machine.pods", "cluster.inlineManifests", "cluster.extraManifests", "cluster.extraManifestHeaders",
	// Talos refuses the newer document beside the field, and its refusal names neither text yet. Network
	// interfaces are under machine.network too: Talos accepts their documents, and pairs compares them.
	"machine.controlPlane", "machine.kubelet", "machine.network", "machine.install", "machine.time",
	"machine.systemDiskEncryption", "machine.seccompProfiles", "machine.baseRuntimeSpecOverrides",
	"machine.nodeLabels", "machine.nodeAnnotations", "machine.nodeTaints",
	"machine.features.stableHostname", "machine.features.kubernetesTalosAPIAccess", "machine.features.kubePrism",
	"machine.features.hostDNS", "machine.features.imageCache",
	"cluster.id", "cluster.secret", "cluster.controlPlane", "cluster.clusterName", "cluster.network",
	"cluster.aescbcEncryptionSecret", "cluster.secretboxEncryptionSecret", "cluster.ca", "cluster.aggregatorCA",
	"cluster.serviceAccount", "cluster.controllerManager", "cluster.proxy", "cluster.scheduler", "cluster.discovery",
	"cluster.etcd", "cluster.coreDNS", "cluster.allowSchedulingOnMasters", "cluster.allowSchedulingOnControlPlanes",
	"cluster.apiServer.admissionControl", "cluster.apiServer.auditPolicy",
	// Parts of a kernel module, which is compared by its name above.
	"machine.kernel.modules.name", "machine.kernel.modules.parameters",
	// No newer document gives the same, or none that a name matches.
	"persist", "machine.disks",
}

// gives is whether a text says something at n: a null, an empty collection and a delete say nothing.
func gives(n *yaml.Node) bool {
	if n == nil {
		return false
	}
	switch n = unalias(n); n.Kind {
	case yaml.ScalarNode:
		return n.ShortTag() != "!!null"
	case yaml.MappingNode:
		if d := members(n)["$patch"]; d != nil && d.Value == "delete" {
			return false
		}
		for i := 1; i < len(n.Content); i += 2 {
			if gives(n.Content[i]) {
				return true
			}
		}
		return false
	}
	return slices.ContainsFunc(n.Content, gives)
}

// memberOf is n's member at key, nil where it says nothing.
func memberOf(n *yaml.Node, key string) *yaml.Node {
	if v := members(n)[key]; gives(v) {
		return v
	}
	return nil
}

func whole(*yaml.Node) map[string]string { return map[string]string{"": ""} }

// eachMember is the settings of a mapping, one for each member.
func eachMember(as func(string) string) func(*yaml.Node) map[string]string {
	return func(n *yaml.Node) map[string]string {
		out := map[string]string{}
		for name, v := range members(n) {
			if gives(v) {
				out[as(name)] = name
			}
		}
		return out
	}
}

// holding is the members of a mapping that hold part.
func holding(part string) func(*yaml.Node) map[string]string {
	return func(n *yaml.Node) map[string]string {
		out := map[string]string{}
		for name, v := range members(n) {
			if gives(v) && memberOf(v, part) != nil {
				out[name] = name
			}
		}
		return out
	}
}

// listed is the settings of a list, one for each item, named by its member key.
func listed(key string, as func(string) string) func(*yaml.Node) map[string]string {
	return func(n *yaml.Node) map[string]string {
		out := map[string]string{}
		for _, item := range unalias(n).Content {
			if name := scalarMember(item, key); gives(item) && name != "" {
				out[as(name)] = name
			}
		}
		return out
	}
}

// inMember is the settings of a document's mapping at key.
func inMember(key string, as func(string) string) func(*yaml.Node) map[string]string {
	return func(n *yaml.Node) map[string]string {
		if v := memberOf(n, key); v != nil {
			return eachMember(as)(v)
		}
		return nil
	}
}

// documentName is the one setting of a document that its name gives.
func documentName(as func(string) string) func(*yaml.Node) map[string]string {
	return func(n *yaml.Node) map[string]string {
		name := scalarMember(n, "name")
		return map[string]string{as(name): name}
	}
}

func asWritten(s string) string { return s }

func underEtc(name string) string { return path.Join("/etc", name) }

// kernelPath is the file a parameter of prefix is written to: two spellings of one are one setting.
func kernelPath(prefix string) func(string) string {
	return func(name string) string { return (&kernel.Param{Key: prefix + "." + name}).Path() }
}

// settingID is one setting of pairs[pair].
type settingID struct {
	pair int
	key  string
}

// forms is which forms of a setting a stream gives, and where the old one is.
type forms struct {
	old, doc bool
	at       ingest.Path
}

// tokens parts a setting's place where it is more than one step under the field. No name holds it.
const tokens = "\x00"

// formsOf is the settings of pairs that stream gives, in either form.
func formsOf(stream []byte) (map[settingID]forms, error) {
	nodes, err := parseDocuments(stream)
	if err != nil {
		return nil, fidelity()
	}
	out := map[settingID]forms{}
	for doc, d := range nodes {
		if len(d.Content) == 0 || !gives(d.Content[0]) {
			continue
		}
		root := d.Content[0]
		kind, _ := documentType(root)
		for i, p := range pairs {
			switch kind {
			case legacyKind:
				at := strings.Split(p.old, ".")
				v := root
				for _, key := range at {
					if v = memberOf(v, key); v == nil {
						break
					}
				}
				if v == nil {
					continue
				}
				for key, name := range p.inOld(v) {
					f := out[settingID{i, key}]
					f.old, f.at = true, ingest.Path{Doc: doc, Pointer: slices.Clone(at)}
					for _, token := range append(strings.Split(name, tokens), p.under) {
						if token != "" {
							f.at.Pointer = append(f.at.Pointer, token)
						}
					}
					out[settingID{i, key}] = f
				}
			case p.doc:
				for key := range p.inDoc(root) {
					f := out[settingID{i, key}]
					f.doc = true
					out[settingID{i, key}] = f
				}
			}
		}
	}
	return out, nil
}

// clash is one setting that two texts give in two forms: the sources that give each.
type clash struct {
	pair     int
	at       ingest.Path
	old, doc []int
}

// clashes are the settings that composed holds in both forms, where one source gives the old form and
// not the newer one and another gives the newer one. A source that gives both has said both on purpose,
// as an import of a running machine can, and what a later source removes is not in composed.
func clashes(real []ingest.Resolved, composed []byte) ([]clash, error) {
	both, err := formsOf(composed)
	if err != nil {
		return nil, err
	}
	for s, f := range both {
		if !f.old || !f.doc {
			delete(both, s)
		}
	}
	if len(both) == 0 {
		return nil, nil
	}
	layers := make([]map[settingID]forms, len(real))
	for i, r := range real {
		text, err := r.Input().Bytes()
		if err != nil {
			return nil, fidelity()
		}
		if layers[i], err = formsOf(text); err != nil {
			return nil, err
		}
	}
	var out []clash
	for s, f := range both {
		c := clash{pair: s.pair, at: f.at}
		for i, l := range layers {
			switch x := l[s]; {
			case x.doc:
				c.doc = append(c.doc, i)
			case x.old:
				c.old = append(c.old, i)
			}
		}
		if len(c.old) > 0 && len(c.doc) > 0 {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b clash) int { return cmp.Compare(a.at.String(), b.at.String()) })
	return out, nil
}

// twoFormsRefusal refuses the clashes of composed, each named by the old form's path, the newer
// document and the sources of both, never a value (§8.3).
func twoFormsRefusal(sources []Source, real []ingest.Resolved, composed []byte) error {
	found, err := clashes(real, composed)
	if err != nil || len(found) == 0 {
		return err
	}
	red := newRedactor(sources)
	named := func(layers []int) string {
		var names []string
		for _, i := range layers {
			names = append(names, layerName(i, sources, red))
		}
		return strings.Join(names, ", ")
	}
	e := &Error{Rule: RuleTwoForms}
	var said []string
	last := 0
	for _, c := range found {
		p := pairs[c.pair]
		at := red.path(c.at.String())
		e.Paths = append(e.Paths, at)
		last = max(last, slices.Max(c.old), slices.Max(c.doc))
		said = append(said, fmt.Sprintf("%s is set in the old form by %s and in the newer document by %s (%s): %s",
			at, named(c.old), named(c.doc), p.doc, cmp.Or(p.advice, takeOneOff)))
	}
	e.Paths = slices.Compact(e.Paths) // both address families of DHCP are one place
	e.Input = inputName(last)
	e.say("a setting is given in the old form and again in a newer document", said, red)
	return e
}
