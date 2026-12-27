package compile

import (
	"encoding/base64"
	"slices"
	"strings"
	"testing"
	_ "unsafe" // go:linkname

	"github.com/siderolabs/talos/pkg/machinery/config/config"

	"github.com/ginsys/bronzeward/internal/ingest"
	"github.com/ginsys/bronzeward/internal/provider"
)

// As in decodegen: no public call lists the registry's kinds.

//go:linkname registryKinds github.com/siderolabs/talos/pkg/machinery/config/internal/registry.Kinds
func registryKinds() []string

//go:linkname registryNew github.com/siderolabs/talos/pkg/machinery/config/internal/registry.New
func registryNew(kind, version string) (config.Document, error)

// Where Talos itself refuses a newer document beside an old field, the refusal keeps Talos's sentence
// and names the texts that hold the two (ginsys/bronzeward#1705 point 6).
func TestCompileNamesTheTextsOfAPairTalosRefuses(t *testing.T) {
	generated := generatedBase(t)
	const node = "apiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels: {bwsynth-new: x}\n"
	for _, x := range []struct {
		name      string
		fragments []string
		said      []string
	}{
		{"the kubelet", []string{"machine:\n  kubelet: {registerWithFQDN: true}\n", node}, []string{
			"the old field .machine.kubelet is in layer-a, the KubeletConfig in the import base",
			"the old field .machine.kubelet.registerWithFQDN is in layer-a, the KubeNodeConfig in layer-b",
		}},
		{"a node label", []string{"machine:\n  nodeLabels: {bwsynth: x}\n", node}, []string{
			"the old field .machine.nodeLabels is in layer-a, the KubeNodeConfig in layer-b",
		}},
		// Talos names a path the configuration does not have here.
		{"the proxy", []string{"cluster:\n  proxy: {mode: ipvs}\n"}, []string{
			"the old field .cluster.proxy is in layer-a, the KubeProxyConfig in the import base",
		}},
		{"both forms in one text", []string{"machine:\n  nodeLabels: {bwsynth: x}\n---\n" + node}, []string{
			"the old field .machine.nodeLabels and the KubeNodeConfig: both are in layer-a",
		}},
	} {
		t.Run(x.name, func(t *testing.T) {
			in := overImport(t, generated, "machine:\n  certSANs: [bwsynth.example]\n", x.fragments...)
			e := refusal(t, in, RuleInvalid, "§")
			for _, said := range x.said {
				if !strings.Contains(e.Message, said) {
					t.Errorf("the refusal does not say %q: %s", said, e.Message)
				}
			}
		})
	}
}

// The sentence names what Talos's own check refuses and no more, only texts that give it, and only texts
// that are stored.
func TestCompileNamesOnlyWhatTalosRefuses(t *testing.T) {
	generated := generatedBase(t)
	const (
		node     = "apiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels: {bwsynth-new: x}\n"
		resolver = "apiVersion: v1alpha1\nkind: ResolverConfig\nnameservers: [{address: 192.0.2.2}]\n"
		clock    = "apiVersion: v1alpha1\nkind: TimeSyncConfig\nntp: {servers: [new.test]}\n"
		labels   = "machine:\n  nodeLabels: {bwsynth: x}\n"
	)
	for _, x := range []struct {
		name, machine string
		fragments     []string
		said, unsaid  []string
	}{
		// Talos reads the old host DNS only where the newer document sets its own.
		{"a resolver without host DNS", "", []string{
			"machine:\n  network: {nameservers: [192.0.2.1]}\n",
			"machine:\n  features: {hostDNS: {enabled: true}}\n",
			resolver,
		}, []string{"the old field .machine.network.nameservers is in layer-a, the ResolverConfig in layer-c"}, []string{"hostDNS"}},
		// Time sync that is not disabled is no conflict.
		{"time sync not disabled", "", []string{"machine:\n  time: {disabled: false, servers: [old.test]}\n", clock},
			[]string{".machine.time.servers is in layer-a"}, []string{".machine.time.disabled"}},
		// The one whole document a stored text can remove.
		{"a text that removes the document", "", []string{
			"apiVersion: v1alpha1\nkind: HostnameConfig\n$patch: delete\n",
			"apiVersion: v1alpha1\nkind: HostnameConfig\nhostname: h2\nauto: \"off\"\n",
			"machine:\n  network: {hostname: h1}\n",
		}, []string{"the old field .machine.network.hostname is in layer-c, the HostnameConfig in the import base, layer-b"}, []string{"layer-a"}},
		{"a text that only removes a part of the old field", "", []string{
			"cluster:\n  apiServer: {certSANs: [a.test]}\n",
			"cluster:\n  apiServer:\n    extraArgs: {$patch: delete}\n",
		}, []string{"the old field .cluster.apiServer is in layer-a, the KubeAPIServerConfig in the import base"}, []string{"layer-b"}},
		// The fill of a machine's name adds a document that no text holds.
		{"a named machine", "bwsynth-host", []string{"machine:\n  network: {hostname: h1}\n"}, nil, []string{"fragment["}},
	} {
		t.Run(x.name, func(t *testing.T) {
			in := overImport(t, generated, "machine:\n  certSANs: [bwsynth.example]\n", x.fragments...)
			in.Name = x.machine
			e := refusal(t, in, RuleInvalid)
			for _, said := range x.said {
				if !strings.Contains(e.Message, said) {
					t.Errorf("the refusal does not say %q: %s", said, e.Message)
				}
			}
			for _, unsaid := range x.unsaid {
				if strings.Contains(e.Message, unsaid) {
					t.Errorf("the refusal says %q: %s", unsaid, e.Message)
				}
			}
		})
	}
}

// Two texts whose names both spell a value are two texts.
func TestRefusedPairKeepsTwoTextsApart(t *testing.T) {
	texts := []string{
		"machine:\n  env: {X: !bwref app/x}\n  nodeLabels: {a: b}\n",
		"apiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels: {c: d}\n",
	}
	sources := []Source{{}}
	for i, text := range texts {
		decl := ingest.Declarations{}
		values := map[string]provider.Value(nil)
		if i == 0 {
			decl, values = strRef("app/x"), map[string]provider.Value{"app/x": value(t, provider.KindString, compileSecret)}
		}
		s := source(t, text, decl, values)
		s.Name = compileSecret
		sources = append(sources, s)
	}
	real := []ingest.Resolved{mustResolve(t, source(t, "version: v1alpha1\n", ingest.Declarations{}, nil))}
	for _, s := range sources[1:] {
		real = append(real, mustResolve(t, s))
	}
	composed := "version: v1alpha1\nmachine: {nodeLabels: {a: b}}\n---\n" + texts[1]
	said := strings.Join(refusedPairs(sources, real, []byte(composed)), "\n")
	if strings.Contains(said, "both are in") || !strings.Contains(said, "is in ") || strings.Contains(said, compileSecret) {
		t.Fatalf("said %q", said)
	}
}

// refusedRows is one synthetic pair for each field of refused, after the inputs of
// experiments/talos-old-fields.
var refusedRows = []struct{ kind, field, old, doc string }{
	{"VolumeConfig", "machine.systemDiskEncryption.state", "machine: {systemDiskEncryption: {state: {provider: luks2, keys: [{nodeID: {}, slot: 0}]}}}", "name: STATE\nencryption: {provider: luks2, keys: [{nodeID: {}, slot: 0}]}"},
	{"DiscoveryIdentityConfig", "cluster.id", "cluster: {id: synthetic-id}", "clusterID: synthetic-id"},
	{"DiscoveryIdentityConfig", "cluster.secret", "cluster: {secret: c3ludGhldGlj}", "clusterID: synthetic-id"},
	{"DiscoveryServiceConfig", "cluster.discovery", "cluster: {discovery: {}}", "name: default\nendpoint: \"https://d.test\""},
	{"CRIBaseRuntimeSpecConfig", "machine.baseRuntimeSpecOverrides", "machine: {baseRuntimeSpecOverrides: {process: {noNewPrivileges: true}}}", "overrides: {process: {noNewPrivileges: true}}"},
	{"ImageCacheConfig", "machine.features.imageCache", "machine: {features: {imageCache: {localEnabled: false}}}", "local: {enabled: true}"},
	{"SeccompProfileConfig", "machine.seccompProfiles", "machine: {seccompProfiles: [{name: one.json, value: {defaultAction: SCMP_ACT_LOG}}]}", "name: one.json\nprofile: {defaultAction: SCMP_ACT_LOG}"},
	{"EtcdCAConfig", "cluster.etcd", "cluster: {etcd: {image: \"example.test/etcd:v3\"}}", ""},
	{"EtcdMemberConfig", "cluster.etcd", "cluster: {etcd: {image: \"example.test/etcd:v3\"}}", ""},
	{"KubeAdmissionControlConfig", "cluster.apiServer.admissionControl", "cluster: {apiServer: {admissionControl: [{name: PodSecurity, configuration: {kind: PodSecurityConfiguration}}]}}", "name: PodSecurity\nconfiguration: {kind: PodSecurityConfiguration}"},
	{"KubeAggregatorCAConfig", "cluster.aggregatorCA", "cluster: {aggregatorCA: {crt: CRT, key: c3ludGhldGlj}}", ""},
	{"KubeAPIServerConfig", "cluster.apiServer", "cluster: {apiServer: {certSANs: [a.test]}}", ""},
	{"KubeAPIServerConfig", "cluster.controlPlane.localAPIServerPort", "cluster: {controlPlane: {localAPIServerPort: 7443}}", ""},
	{"KubeAPIServerCAConfig", "cluster.ca", "cluster: {ca: {crt: CRT, key: c3ludGhldGlj}}", ""},
	{"KubeAuditPolicyConfig", "cluster.apiServer.auditPolicy", "cluster: {apiServer: {auditPolicy: {apiVersion: audit.k8s.io/v1, kind: Policy}}}", "configuration: {apiVersion: audit.k8s.io/v1, kind: Policy}"},
	{"KubeAuthenticationWebhookConfig", "cluster.apiServer.extraArgs", "cluster: {apiServer: {extraArgs: {authentication-token-webhook-version: v1}}}", ""},
	{"KubeAuthorizerConfig", "cluster.apiServer.admissionControl", "cluster: {apiServer: {admissionControl: [{name: PodSecurity, configuration: {kind: PodSecurityConfiguration}}]}}", "name: node\ntype: Node"},
	{"KubeClusterConfig", "cluster.clusterName", "cluster: {clusterName: c}", ""},
	{"KubeClusterConfig", "cluster.controlPlane.endpoint", "cluster: {controlPlane: {endpoint: \"https://cp.test:6443\"}}", ""},
	{"KubeControllerManagerConfig", "cluster.controllerManager", "cluster: {controllerManager: {image: \"example.test/cm:v1.36.0\"}}", ""},
	{"KubeControllerManagerConfig", "machine.controlPlane.controllerManager", "machine: {controlPlane: {controllerManager: {disabled: true}}}", ""},
	{"KubeCoreDNSConfig", "cluster.coreDNS", "cluster: {coreDNS: {image: \"example.test/coredns:v1\"}}", ""},
	{"KubeCredentialProviderConfig", "machine.kubelet", "machine: {kubelet: {image: \"example.test/kubelet:v1.36.0\"}}", "configuration: {apiVersion: kubelet.config.k8s.io/v1, kind: CredentialProviderConfig}"},
	{"KubeEtcdEncryptionConfig", "cluster.aescbcEncryptionSecret", "cluster: {aescbcEncryptionSecret: c3ludGhldGlj}", ""},
	{"KubeEtcdEncryptionConfig", "cluster.secretboxEncryptionSecret", "cluster: {secretboxEncryptionSecret: c3ludGhldGlj}", ""},
	{"KubeFlannelCNIConfig", "cluster.network", "cluster: {network: {dnsDomain: c.test}}", ""},
	{"KubeletConfig", "machine.kubelet", "machine: {kubelet: {image: \"example.test/kubelet:v1.36.0\"}}", ""},
	{"KubePrismConfig", "machine.features.kubePrism", "machine: {features: {kubePrism: {enabled: false}}}", "port: 7445"},
	{"KubeNetworkConfig", "cluster.network", "cluster: {network: {dnsDomain: c.test}}", ""},
	{"KubeNodeConfig", "machine.nodeLabels", "machine: {nodeLabels: {a: b}}", ""},
	{"KubeNodeConfig", "machine.nodeAnnotations", "machine: {nodeAnnotations: {a: b}}", ""},
	{"KubeNodeConfig", "machine.nodeTaints", "machine: {nodeTaints: {a: \"b:NoSchedule\"}}", ""},
	{"KubeNodeConfig", "machine.kubelet.nodeIP", "machine: {kubelet: {nodeIP: {validSubnets: [192.0.2.0/24]}}}", ""},
	{"KubeNodeConfig", "machine.kubelet.registerWithFQDN", "machine: {kubelet: {registerWithFQDN: true}}", ""},
	{"KubeNodeConfig", "machine.kubelet.skipNodeRegistration", "machine: {kubelet: {skipNodeRegistration: true}}", ""},
	{"KubeNodeConfig", "cluster.allowSchedulingOnControlPlanes", "cluster: {allowSchedulingOnControlPlanes: false}", ""},
	{"KubeNodeConfig", "cluster.allowSchedulingOnMasters", "cluster: {allowSchedulingOnMasters: true}", ""},
	{"KubeProxyConfig", "cluster.proxy", "cluster: {proxy: {mode: ipvs}}", ""},
	{"KubeSchedulerConfig", "cluster.scheduler", "cluster: {scheduler: {image: \"example.test/sched:v1.36.0\"}}", ""},
	{"KubeSchedulerConfig", "machine.controlPlane.scheduler", "machine: {controlPlane: {scheduler: {disabled: true}}}", ""},
	{"KubeServiceAccountConfig", "cluster.serviceAccount", "cluster: {serviceAccount: {key: c3ludGhldGlj}}", ""},
	{"KubeTalosAPIAccessConfig", "machine.features.kubernetesTalosAPIAccess", "machine: {features: {kubernetesTalosAPIAccess: {enabled: false}}}", ""},
	{"HostnameConfig", "machine.network.hostname", "machine: {network: {hostname: h1}}", "hostname: h2\nauto: \"off\""},
	{"HostnameConfig", "machine.features.stableHostname", "machine: {features: {stableHostname: true}}", "auto: stable"},
	{"KubeSpanConfig", "machine.network.kubespan", "machine: {network: {kubespan: {enabled: true}}}", "enabled: true"},
	{"ResolverConfig", "machine.network.nameservers", "machine: {network: {nameservers: [192.0.2.1]}}", "nameservers: [{address: 192.0.2.1}]"},
	{"ResolverConfig", "machine.network.searchDomains", "machine: {network: {searchDomains: [old.test]}}", ""},
	{"ResolverConfig", "machine.network.disableSearchDomain", "machine: {network: {disableSearchDomain: true}}", ""},
	{"ResolverConfig", "machine.features.hostDNS", "machine: {features: {hostDNS: {enabled: true}}}", "hostDNS: {enabled: true}"},
	{"TimeSyncConfig", "machine.time.servers", "machine: {time: {servers: [old.test]}}", ""},
	{"TimeSyncConfig", "machine.time.disabled", "machine: {time: {disabled: true}}", ""},
	{"TimeSyncConfig", "machine.time.bootTimeout", "machine: {time: {bootTimeout: 5m}}", ""},
	{"UnattendedInstallConfig", "machine.install", "machine: {install: {disk: /dev/sda}}", ""},
}

// Each row is a pair that Talos refuses, and each field of the table has a row.
func TestEveryRefusedPairIsNamed(t *testing.T) {
	covered := map[string][]string{}
	crt := base64.StdEncoding.EncodeToString([]byte(certificate(t, generatedBase(t))))
	for _, row := range refusedRows {
		covered[row.kind] = append(covered[row.kind], row.field)
		t.Run(row.kind+" "+row.field, func(t *testing.T) {
			text := "version: v1alpha1\n" + strings.ReplaceAll(row.old, "CRT", crt) + "\n---\napiVersion: v1alpha1\nkind: " + row.kind + "\n" + row.doc + "\n"
			s := source(t, text, ingest.Declarations{}, nil)
			s.Name = "layer-a"
			said := refusedPairs([]Source{{}, s}, []ingest.Resolved{mustResolve(t, s)}, []byte(text))
			want := "the old field ." + row.field + " and the " + row.kind + ": both are in "
			if !slices.ContainsFunc(said, func(s string) bool { return strings.HasPrefix(s, want) }) {
				t.Fatalf("said %q, want one starting %q", said, want)
			}
		})
	}
	for kind, fields := range refused {
		for _, f := range fields {
			// The volume's own name ends its field.
			if kind == "VolumeConfig" {
				f += ".state"
			}
			if !slices.Contains(covered[kind], f) {
				t.Errorf("no row for %s beside %s", kind, f)
			}
		}
	}
}

// The table has every document of the pinned library that refuses an old field: a library with another
// fails here.
func TestRefusedPairsTableHasEveryDocument(t *testing.T) {
	var kinds, named []string
	for _, kind := range registryKinds() {
		version := "v1alpha1"
		if kind == legacyKind {
			version = ""
		}
		d, err := registryNew(kind, version)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		// The assertion Talos makes of each document of a configuration.
		if _, ok := d.(conflicting); ok {
			kinds = append(kinds, kind)
		}
	}
	for kind := range refused {
		named = append(named, kind)
	}
	slices.Sort(kinds)
	slices.Sort(named)
	if !slices.Equal(kinds, named) {
		t.Fatalf("the library's documents %q, the table's %q", kinds, named)
	}
}
