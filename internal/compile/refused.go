package compile

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	coreconfig "github.com/siderolabs/talos/pkg/machinery/config/config"
	"github.com/siderolabs/talos/pkg/machinery/config/configloader"
	"github.com/siderolabs/talos/pkg/machinery/config/types/v1alpha1"
	"go.yaml.in/yaml/v3"

	"github.com/ginsys/bronzeward/internal/ingest"
)

// conflicting is a document that Talos checks against the old configuration.
type conflicting interface {
	V1Alpha1ConflictValidate(*v1alpha1.Config) error
}

// refused are the documents that Talos refuses beside an old field, each with the fields its own check
// reads. Talos's sentence does not always name the field, or names a path that is not there.
var refused = map[string][]string{
	"CRIBaseRuntimeSpecConfig":        {"machine.baseRuntimeSpecOverrides"},
	"DiscoveryIdentityConfig":         {"cluster.id", "cluster.secret"},
	"DiscoveryServiceConfig":          {"cluster.discovery"},
	"EtcdCAConfig":                    {"cluster.etcd"},
	"EtcdMemberConfig":                {"cluster.etcd"},
	"HostnameConfig":                  {"machine.network.hostname", "machine.features.stableHostname"},
	"ImageCacheConfig":                {"machine.features.imageCache"},
	"KubeAPIServerCAConfig":           {"cluster.ca"},
	"KubeAPIServerConfig":             {"cluster.apiServer", "cluster.controlPlane.localAPIServerPort"},
	"KubeAdmissionControlConfig":      {"cluster.apiServer.admissionControl"},
	"KubeAggregatorCAConfig":          {"cluster.aggregatorCA"},
	"KubeAuditPolicyConfig":           {"cluster.apiServer.auditPolicy"},
	"KubeAuthenticationWebhookConfig": {"cluster.apiServer.extraArgs"},
	"KubeAuthorizerConfig":            {"cluster.apiServer.admissionControl"},
	"KubeClusterConfig":               {"cluster.clusterName", "cluster.controlPlane.endpoint"},
	"KubeControllerManagerConfig":     {"cluster.controllerManager", "machine.controlPlane.controllerManager"},
	"KubeCoreDNSConfig":               {"cluster.coreDNS"},
	"KubeCredentialProviderConfig":    {"machine.kubelet"},
	"KubeEtcdEncryptionConfig":        {"cluster.aescbcEncryptionSecret", "cluster.secretboxEncryptionSecret"},
	"KubeFlannelCNIConfig":            {"cluster.network"},
	"KubeNetworkConfig":               {"cluster.network"},
	"KubeNodeConfig": {"machine.nodeLabels", "machine.nodeAnnotations", "machine.nodeTaints", "machine.kubelet.nodeIP",
		"machine.kubelet.registerWithFQDN", "machine.kubelet.skipNodeRegistration",
		"cluster.allowSchedulingOnControlPlanes", "cluster.allowSchedulingOnMasters"},
	"KubePrismConfig":          {"machine.features.kubePrism"},
	"KubeProxyConfig":          {"cluster.proxy"},
	"KubeSchedulerConfig":      {"cluster.scheduler", "machine.controlPlane.scheduler"},
	"KubeServiceAccountConfig": {"cluster.serviceAccount"},
	"KubeSpanConfig":           {"machine.network.kubespan"},
	"KubeTalosAPIAccessConfig": {"machine.features.kubernetesTalosAPIAccess"},
	"KubeletConfig":            {"machine.kubelet"},
	"ResolverConfig": {"machine.network.nameservers", "machine.network.searchDomains",
		"machine.network.disableSearchDomain", "machine.features.hostDNS"},
	"SeccompProfileConfig": {"machine.seccompProfiles"},
	"TimeSyncConfig":       {"machine.time.servers", "machine.time.disabled", "machine.time.bootTimeout"},
	// The field is that of the volume the document names.
	"UnattendedInstallConfig": {"machine.install"},
	"VolumeConfig":            {"machine.systemDiskEncryption"},
}

// nameRefused adds to a validation refusal which texts hold each pair Talos refuses in composed.
func nameRefused(err error, sources []Source, real []ingest.Resolved, composed []byte) error {
	var e *Error
	if !errors.As(err, &e) {
		return err
	}
	if said := refusedPairs(sources, real, composed); len(said) > 0 {
		if full := e.Message + "\n" + strings.Join(said, "\n"); !newRedactor(sources).renders(full) {
			e.Message = full
		}
	}
	return err
}

// refusedPairs is a sentence for each old field beside which a document of composed is refused, naming
// the texts that give the two. It asks each document's own check, and says nothing it does not find.
func refusedPairs(sources []Source, real []ingest.Resolved, composed []byte) []string {
	cfg, err := configloader.NewFromBytes(composed)
	if err != nil || cfg.RawV1Alpha1() == nil {
		return nil
	}
	whole, err := parseDocuments(composed)
	if err != nil {
		return nil
	}
	layers := make([][]*yaml.Node, len(real))
	for i, r := range real {
		text, err := r.Input().Bytes()
		if err != nil {
			return nil
		}
		if layers[i], err = parseDocuments(text); err != nil {
			return nil
		}
	}
	red := newRedactor(sources)
	var out []string
	for _, d := range cfg.Documents() {
		check, ok := d.(conflicting)
		if !ok || check.V1Alpha1ConflictValidate(cfg.RawV1Alpha1()) == nil {
			continue
		}
		kind, name := d.Kind(), ""
		if named, ok := d.(coreconfig.NamedDocument); ok {
			name = named.Name()
		}
		for _, field := range refused[kind] {
			if kind == "VolumeConfig" {
				field += "." + strings.ToLower(name)
			}
			holds := func(docs []*yaml.Node, ofKind string) bool {
				return slices.ContainsFunc(docs, func(n *yaml.Node) bool {
					if len(n.Content) == 0 {
						return false
					}
					root := n.Content[0]
					k, _ := documentType(root)
					switch {
					case k != ofKind:
						return false
					case ofKind == legacyKind:
						return givesOld(root, field, check)
					}
					// A text that only removes the document does not give it.
					return scalarMember(root, "$patch") != "delete" && (name == "" || scalarMember(root, "name") == name)
				})
			}
			if !holds(whole, legacyKind) {
				continue
			}
			var old, doc []string
			var oldAt, docAt []int // two texts can show one name
			for i, l := range layers {
				if holds(l, legacyKind) {
					old, oldAt = append(old, layerName(i, sources, red)), append(oldAt, i)
				}
				if holds(l, kind) {
					doc, docAt = append(doc, layerName(i, sources, red)), append(docAt, i)
				}
			}
			if len(old) == 0 || len(doc) == 0 {
				continue
			}
			said := fmt.Sprintf("the old field .%s is in %s, the %s in %s", field, strings.Join(old, ", "), kind, strings.Join(doc, ", "))
			if len(oldAt) == 1 && slices.Equal(oldAt, docAt) {
				said = fmt.Sprintf("the old field .%s and the %s: both are in %s", field, kind, old[0])
			}
			if !slices.Contains(out, said) {
				out = append(out, said)
			}
		}
	}
	return out
}

// undeleted is v without what a patch only removes: false where nothing else is there. v is changed.
func undeleted(v any) (any, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return v, true
	}
	if m["$patch"] == "delete" {
		return nil, false
	}
	written := len(m)
	for key, value := range m {
		if kept, ok := undeleted(value); ok {
			m[key] = kept
		} else {
			delete(m, key)
		}
	}
	// A mapping written empty stays: Talos refuses an empty old field too.
	return m, written == 0 || len(m) > 0
}

// givesOld is whether check refuses field of the old configuration root on its own. So which values count
// is Talos's to say: an empty field does, time sync that is not disabled does not.
func givesOld(root *yaml.Node, field string, check conflicting) bool {
	var v any
	if root.Decode(&v) != nil {
		return false
	}
	v, ok := undeleted(v)
	if !ok {
		return false
	}
	keys := strings.Split(field, ".")
	for _, key := range keys {
		m, _ := v.(map[string]any)
		if v, ok = m[key]; !ok {
			return false
		}
	}
	for _, key := range slices.Backward(keys[1:]) {
		v = map[string]any{key: v}
	}
	text, err := yaml.Marshal(map[string]any{"version": "v1alpha1", keys[0]: v})
	if err != nil {
		return false
	}
	alone, err := configloader.NewFromBytes(text)
	return err == nil && alone.RawV1Alpha1() != nil && check.V1Alpha1ConflictValidate(alone.RawV1Alpha1()) != nil
}
