# Old Talos configuration fields: when and how to convert them

26 December 2026. Record for [ginsys/bronzeward#1704](https://github.com/ginsys/bronzeward/issues/1704).
Talos v1.14.9 and v1.15.0, and the machinery library at both versions. Nothing was built or changed.

## In plain words

1. Talos, the system on each machine, never rewrites its stored settings from the old form to the new one.
2. Both forms can sit side by side. Talos refuses some such mixes and accepts others without a word.
3. In some of the accepted ones, the new setting silently replaces the whole old list.
4. Converting is not only a change of spelling: some new settings have different defaults. A converted
   control-plane machine can lose the mark that keeps ordinary workloads off it, unless that mark is written out.
5. Some old settings have no new place at all, such as extra folders given to the Kubernetes control plane.
6. Bronzeward shows its refusals only at publication, not when a piece is saved, and says nothing about
   the silent mixes.
7. The Talos library has no converter, so Bronzeward would need its own list of old and new settings.
8. Recommendation: convert only when a person asks, one fragment at a time, showing what would change.
9. This lets the owner decide whether to build that action. Until then Bronzeward keeps the old form.

**A statement in the issue is false.** It quotes the Talos documentation: unless noted, a deprecated field
and its new document are mutually exclusive. The library accepts both together for `extraHostEntries`,
`sysctls`, `sysfs`, `env`, `registries`, `interfaces`, `kernel.modules`, `udev.rules`, `files`, `disks`,
`pods`, `inlineManifests`, `extraManifests`, `apiServer.authorizationConfig`, `acceptedCAs`, the CRI
customization file and `seccompProfiles`.

## How it was measured

- **Library runs** ([probes](https://github.com/ginsys/bronzeward/tree/main/experiments/talos-old-fields)):
  for each old setting, load the old form, the new document and both; compare what every accessor returns
  (the interface through which a node reads either form), and validate. `run <name>` below is a case in the
  saved output.
- **Source**, cited as `path:line` in `siderolabs/talos` at v1.15.0 unless another tag is named.
- **Not measured:** no live node. A setting a node reads by another route is marked unknown.

## 1. Does Talos rewrite a stored configuration itself?

**No.** A node keeps the bytes it received.

| Moment | What happens | v1.15.0 | v1.14.9 |
|---|---|---|---|
| Apply | stores the received bytes | `internal/app/machined/internal/server/v1alpha1/v1alpha1_server.go:303-341` | same file `:297-311` |
| Store to disk | writes `Bytes()`, which returns the source bytes | `persistence.go:162-185`, `pkg/machinery/config/container/container.go:1240-1251` | `persistence.go:164-175`, `container.go:1110-1120` |
| Boot | loads the stored bytes | `acquire.go:217-229`, `:467`, `:564`, `:667`, `:814` | `acquire.go:219`, `:225`, `:467`, `:564`, `:667`, `:814` |
| Upgrade | hands the same bytes to the installer | `install.go:283`, `internal/app/lifecycle/container.go:153` | `install.go:282` |

Neither `internal/app` nor `cmd/installer` encodes a configuration again at either tag (searched for
`EncodeBytes(`, `EncodeString(` and `encoder.NewEncoder`; the same search finds the calls that store the
configuration).

Client tools do send changed configurations: `talosctl patch`, `edit` and `upgrade-k8s`. `upgrade-k8s`
reads the stored configuration, patches the images and applies it, and picks the old or new form of each
patch by which one is already there (`pkg/machinery/config/generate/stdpatches/guess.go:23-60`). It changes
bytes and keeps the form.

## 2. The deprecated fields

86 fields are marked deprecated at v1.15.0 and 84 at v1.14.9 (`seccompProfiles` and `cluster.etcd` are new
in v1.15). `go run experiments/talos-old-fields/fieldcount.go <checkout>` lists them; the schema leaves out
those and two undocumented fields that carry no mark (`features.rbac`, `features.apidCheckExtKeyUsage`).

**Both** says what the library does with the old field and the new document together:

- **refused**: validation error.
- **new wins**: accepted; the new value replaces the old one for the same key or name, silently.
- **replaces list**: accepted; the new document replaces the whole old list, silently.
- **both kept**: accepted; both are configured.
- **accepted, ?**: accepted; what the node then does is unknown.
- **none**: there is no new document.

**Restart** concerns the rewrite itself. Applying a configuration never reboots a node
(`v1alpha1_server.go:267-277`; v1.14.9 `:240-243`), so **no** means the node reads the same values before and
after. **unknown** means something differs, or is read by a route that was not followed.

| Old field | New document and field | Both | Same after a rewrite? | Restart | Source |
|---|---|---|---|---|---|
| `.persist` | none | none | ignored by Talos | no | mark: not supported |
| `.machine.controlPlane` | `KubeControllerManagerConfig`, `KubeSchedulerConfig` | refused | as its two children | no | runs below |
| `.machine.controlPlane.controllerManager` | `KubeControllerManagerConfig.enabled` | refused | yes; only the image of the switched-off part differs | no | run `controlPlane.controllerManager` |
| `.machine.controlPlane.scheduler` | `KubeSchedulerConfig.enabled` | refused | yes; same note | no | run `controlPlane.scheduler` |
| `.machine.kubelet` | `KubeletConfig`, `KubeNodeConfig`, `KubeCredentialProviderConfig` | refused | as its children | unknown | runs below |
| `.machine.kubelet.image` | `KubeletConfig.image` (required) | refused | only if `disableManifestsDirectory` was already true: the new document always has it true | unknown | runs `kubelet.image`, `complete.kubelet` |
| `.machine.kubelet.clusterDNS` | `KubeletConfig.clusterDNS` | refused | same condition | unknown | run `kubelet.clusterDNS` |
| `.machine.kubelet.extraArgs` | `KubeletConfig.extraArgs` | refused | same condition | unknown | run `kubelet.extraArgs` |
| `.machine.kubelet.extraMounts` | none | refused | **no**: cannot be written | unknown | run `kubelet.extraMounts` |
| `.machine.kubelet.extraConfig` | `KubeletConfig.config` | refused | same condition as `image` | unknown | run `kubelet.extraConfig` |
| `.machine.kubelet.defaultRuntimeSeccompProfileEnabled` | `KubeletConfig.defaultRuntimeSeccompProfileEnabled` | refused | same condition | unknown | run `kubelet.defaultRuntimeSeccompProfileEnabled` |
| `.machine.kubelet.registerWithFQDN` | `KubeNodeConfig.registerWithFQDN` | refused | only with the taint written (see below) | unknown | run `kubelet.registerWithFQDN` |
| `.machine.kubelet.nodeIP` | `KubeNodeConfig.nodeIP` | refused | same condition | unknown | run `kubelet.nodeIP` |
| `.machine.kubelet.skipNodeRegistration` | `KubeNodeConfig.skipNodeRegistration` | refused | same condition | unknown | run `kubelet.skipNodeRegistration` |
| `.machine.kubelet.disableManifestsDirectory` | none; always true | refused | yes if it was true; **no** if false | unknown | run `complete.kubelet` |
| `.machine.pods` | `KubeStaticPodConfig.pod` | both kept | internal name changes (`default-p` to `p`); effect unknown | unknown | run `pods` |
| `.machine.network` | the network documents below | per child | as its children | unknown | runs below |
| `.machine.network.hostname` | `HostnameConfig.hostname`, `auto: off` | refused | yes: a static name wins over the automatic one | no | run `hostname`; `controllers/network/hostname_config.go:106-124` |
| `.machine.network.interfaces` | `LinkConfig` and the other link documents | new wins; addresses both kept | unknown; only addresses and MTU tried | unknown | run `interfaces`; `controllers/network/link_config.go:257-258` |
| `.machine.network.nameservers` | `ResolverConfig.nameservers` | refused | yes | no | run `nameservers` |
| `.machine.network.searchDomains` | `ResolverConfig.searchDomains.domains` | refused | yes | no | run `searchDomains` |
| `.machine.network.extraHostEntries` | `StaticHostConfig` (`name`, `hostnames`) | both kept | yes | no | run `extraHostEntries` |
| `.machine.network.kubespan` | `KubeSpanConfig` | refused | yes | no | run `kubespan` |
| `.machine.network.disableSearchDomain` | `ResolverConfig.searchDomains.disableDefault` | refused | yes | no | run `disableSearchDomain` |
| `.machine.disks` | `UserVolumeConfig` | accepted, ? | **no**: old partitions are found by number, new volumes by label `u-<name>` or whole disk, and mount at `/var/mnt/<name>` | unknown | run `disks`; `controllers/block/user_disk_config.go:173-203`, `.../volumeconfig/user_volumes.go:45-105` |
| `.machine.install` | `UnattendedInstallConfig` | refused | unknown | unknown | run `install` |
| `.machine.install.extraKernelArgs` | none | none | cannot be written | unknown | mark: build the installer image |
| `.machine.install.extensions` | none | none | cannot be written | unknown | mark: build the installer image |
| `.machine.install.bootloader` | none | none | it never worked | no | mark |
| `.machine.files` | `EtcFileConfig` (under `/etc` only), `CRICustomizationConfig` | accepted, ? | **no** for files under `/var`; the CRI file yes, under another name than `customization`; an `/etc` file replaces instead of appending | unknown | runs `files`, `files.cri`; `v1alpha1_sequencer_tasks.go:575-622`, `pkg/machinery/config/types/runtime/etc_file.go:142-187` |
| `.machine.env` | `EnvironmentConfig.variables` | new wins | yes | no | run `env`; `internal/pkg/environment/environment.go:37-48` |
| `.machine.time` | `TimeSyncConfig` (`ntp.servers`, `enabled`, `bootTimeout`) | refused | yes | no | runs `time.servers`, `time.disabled`, `time.bootTimeout` |
| `.machine.sysctls` | `SysctlConfig.params` | new wins, per key | yes | no | run `sysctls` |
| `.machine.sysfs` | `SysfsConfig.params` | new wins, per key | yes | no | run `sysfs` |
| `.machine.registries` | `RegistryMirrorConfig`, `RegistryAuthConfig`, `RegistryTLSConfig` | new wins, per host | yes | no | runs `registries.mirrors`, `.auth`, `.tls` |
| `.machine.systemDiskEncryption` | `VolumeConfig` (`STATE`, `EPHEMERAL`) `.encryption` | refused | unknown | unknown | run `systemDiskEncryption` |
| `.machine.features.stableHostname` | `HostnameConfig.auto: stable` | refused | yes | no | run `stableHostname` |
| `.machine.features.kubernetesTalosAPIAccess` | `KubeTalosAPIAccessConfig` | refused | yes | no | run `features.kubernetesTalosAPIAccess` |
| `.machine.features.kubePrism` | `KubePrismConfig.port` | refused | yes | no | run `features.kubePrism` |
| `.machine.features.hostDNS` | `ResolverConfig.hostDNS` | refused | yes | no | run `hostDNS` |
| `.machine.features.imageCache` | `ImageCacheConfig.local.enabled` | refused | yes | no | run `imageCache` |
| `.machine.udev` | `UdevRulesConfig` | replaces list | as `udev.rules` | no | run `udev.rules` |
| `.machine.udev.rules` | `UdevRulesConfig.rules` | replaces list | yes | no | run `udev.rules` |
| `.machine.kernel` | `KernelModuleConfig` | new wins | as its children | no | run `kernel.modules` |
| `.machine.kernel.modules` | `KernelModuleConfig`, one per module | new wins, per module | yes | no | run `kernel.modules`; `controllers/runtime/kernel_module_config.go:94-104` |
| `.machine.kernel.modules[].name` | `KernelModuleConfig.name` | new wins | yes | no | run `kernel.modules` |
| `.machine.kernel.modules[].parameters` | `KernelModuleConfig.parameters` | new wins | yes | no | run `kernel.modules` |
| `.machine.seccompProfiles` | `SeccompProfileConfig` (v1.15) | same name refused, other name both kept | yes; no new document at v1.14.9 | no | run `seccompProfiles` |
| `.machine.baseRuntimeSpecOverrides` | `CRIBaseRuntimeSpecConfig.overrides` | refused | yes | no | run `baseRuntimeSpecOverrides` |
| `.machine.nodeLabels` | `KubeNodeConfig.labels` | refused | **no** unless the taint is written | unknown | runs `nodeLabels`, `complete.nodeLabels+default taint` |
| `.machine.nodeAnnotations` | `KubeNodeConfig.annotations` | refused | same condition | unknown | run `nodeAnnotations` |
| `.machine.nodeTaints` | `KubeNodeConfig.taints` | refused | same condition | unknown | run `nodeTaints` |
| `.cluster.id` | `DiscoveryIdentityConfig.clusterID` | refused | yes | no | run `cluster.id+secret` |
| `.cluster.secret` | `DiscoveryIdentityConfig.clusterSecret` | refused | yes | no | run `cluster.id+secret` |
| `.cluster.controlPlane` | `KubeClusterConfig.endpoint` | refused | yes | no | run `clusterName+endpoint` |
| `.cluster.controlPlane.localAPIServerPort` | `KubeAPIServerConfig.apiPort` | refused | **no**: brings the API server differences below | unknown | run `localAPIServerPort` |
| `.cluster.clusterName` | `KubeClusterConfig.clusterName` | refused | yes | no | run `clusterName+endpoint` |
| `.cluster.network` | `KubeNetworkConfig` and `KubeFlannelCNIConfig` | refused | yes only with both documents written | unknown | runs `network`, `network.cni.flannel`, `complete.network+flannel` |
| `.cluster.aescbcEncryptionSecret` | `KubeEtcdEncryptionConfig.config` | refused | unknown; key name `key1` and order must be kept | unknown | run `aescbcEncryptionSecret`; `controllers/k8s/internal/k8stemplates/apiserver.go:53-75` |
| `.cluster.secretboxEncryptionSecret` | `KubeEtcdEncryptionConfig.config` | refused | unknown; key name `key2`, listed first | unknown | run `secretboxEncryptionSecret`; same file |
| `.cluster.ca` | `KubeAPIServerCAConfig.issuingCA` | refused | yes | no | run `cluster.ca` |
| `.cluster.acceptedCAs` | `KubeAPIServerCAConfig.acceptedCAs` | replaces list | yes | no | run `cluster.acceptedCAs` |
| `.cluster.aggregatorCA` | `KubeAggregatorCAConfig.issuingCA` | refused | yes | no | run `aggregatorCA` |
| `.cluster.serviceAccount` | `KubeServiceAccountConfig.issuer` | refused | yes | no | run `serviceAccount` |
| `.cluster.apiServer` | `KubeAPIServerConfig` | refused | **no**: see below; `extraVolumes` cannot be written | unknown | run `apiServer`; `pkg/machinery/config/types/k8s/apiserver.go:57-115` |
| `.cluster.apiServer.admissionControl` | `KubeAdmissionControlConfig` | refused | yes | no | run `apiServer.admissionControl` |
| `.cluster.apiServer.auditPolicy` | `KubeAuditPolicyConfig.configuration` | refused | yes | no | run `apiServer.auditPolicy` |
| `.cluster.apiServer.authorizationConfig` | `KubeAuthorizerConfig` | replaces list | yes while `.cluster.apiServer` stays; once that is converted too, `Node` and `RBAC` must be written | no | run `apiServer.authorizationConfig`; `controllers/k8s/control_plane.go:213-232` |
| `.cluster.controllerManager` | `KubeControllerManagerConfig` | refused | yes, except `extraVolumes`, which cannot be written | unknown | run `controllerManager`; `.../types/k8s/controller_manager.go:53-91` |
| `.cluster.proxy` | `KubeProxyConfig` | refused | **no**: a configuration file is switched on | unknown | run `proxy` |
| `.cluster.scheduler` | `KubeSchedulerConfig` | refused | yes, except `extraVolumes`, which cannot be written | unknown | run `scheduler`; `v1alpha1_types.go:1146` has the old field, the new document none |
| `.cluster.discovery` | `DiscoveryServiceConfig` | refused | as its children | unknown | run `discovery.service` |
| `.cluster.discovery.enabled` | the document's presence | refused | internal name changes (`legacy` to `default`); effect unknown | unknown | run `discovery.service` |
| `.cluster.discovery.registries` | `DiscoveryServiceConfig` | refused | as its children | unknown | run `discovery.service` |
| `.cluster.discovery.registries.kubernetes` | none | none | cannot be written | unknown | run `discovery.kubernetes` |
| `.cluster.discovery.registries.service` | `DiscoveryServiceConfig` | refused | as `enabled` | unknown | run `discovery.service` |
| `.cluster.discovery.registries.service.disabled` | leave the document out | unknown | unknown; not tried | unknown | mark |
| `.cluster.discovery.registries.service.endpoint` | `DiscoveryServiceConfig.endpoint` | refused | as `enabled` | unknown | run `discovery.service` |
| `.cluster.etcd` | `EtcdCAConfig`, `EtcdMemberConfig` (v1.15) | refused | yes with both written, `EtcdMemberConfig.image` included; no new document at v1.14.9 | no | runs `etcd.ca`, `etcd.member` |
| `.cluster.etcd.subnet` | `EtcdMemberConfig.advertisedSubnets` (v1.15) | refused | **no**: etcd then also listens only there | unknown | run `etcd.subnet` |
| `.cluster.coreDNS` | `KubeCoreDNSConfig` | refused | yes | no | run `coreDNS` |
| `.cluster.extraManifests` | `KubeExternalManifestConfig.url` | both kept | internal name changes (the URL to the given name); effect unknown | unknown | run `extraManifests+headers` |
| `.cluster.extraManifestHeaders` | `KubeExternalManifestConfig.headers` | both kept | as `extraManifests` | unknown | run `extraManifests+headers` |
| `.cluster.inlineManifests` | `KubeInlineManifestConfig` | both kept | yes | no | run `inlineManifests` |
| `.cluster.allowSchedulingOnMasters` | `KubeNodeConfig`, without the taint | refused | yes | no | run `allowSchedulingOnMasters` |
| `.cluster.allowSchedulingOnControlPlanes` | `KubeNodeConfig`, without the taint | refused | yes | no | run `allowSchedulingOnControlPlanes` |

Row count, which prints nothing when the table lists exactly the marked fields:

```bash
diff <(rg -o -r '$1' '^D\t(\S+)' experiments/talos-old-fields/evidence/fields-v1.15.0.txt | sort) \
     <(rg -o -r '$1' '^\| `(\.[^`]+)`' docs/design/research/20261226-talos-old-config-fields.md | sort)
```

### Defaults a rewrite drops or adds

What the old form implied and the new document does not, unless written:

| Converting | Changes unless written | Can it be written? |
|---|---|---|
| anything into `KubeNodeConfig` | the control-plane taint `node-role.kubernetes.io/control-plane: NoSchedule` is **gone** | yes, under `taints` |
| anything into `KubeletConfig` | the image must be named; the manifests directory is switched off | image yes; the directory no |
| the API server | `Node` and `RBAC` authorizers are no longer added | yes, two `KubeAuthorizerConfig` documents |
| the API server | startup probes on; authentication configuration on; a `ca-roots` volume is added; image must be named | probes yes (`startupProbes: false`); authentication and `ca-roots` no; image yes |
| the API server, controller manager, scheduler | `extraVolumes` are **gone** | no |
| `proxy` | a configuration file is used | no |
| `cluster.network` | flannel settings are gone without `KubeFlannelCNIConfig` | yes |
| `cluster.etcd` | the member image is not filled in; `subnet` no longer leaves listening open | image yes; listening not tried |

The new API server document fixes the volume, the authentication configuration and the authorizer
injection in code: `pkg/machinery/config/types/k8s/apiserver.go:283-322`. Only the settings that have their own
deprecation mark have a row in the table above; a setting inside one of them that has no new field was not
searched for beyond these.

## 3. An old-form machine and a new-form fragment, in Bronzeward

Runs through the compile path, both layer orders and both kinds of base (imported old form, generated new
form), target contract v1.14.

| Pair | What Bronzeward does | What it says |
|---|---|---|
| excluding: time servers | refused at publication | `compile: refused (invalid): ... time servers cannot be specified in both v1alpha1 and new-style configuration` |
| precedence: one sysctl key in both | accepted; the new form wins whatever the layer order | nothing |
| combining: two sysctl keys | accepted; both applied | nothing |
| seccomp, library v1.14.9 | refused | `"SeccompProfileConfig" "v1alpha1": not registered` |
| seccomp, library v1.15.0, two names | refused | `compile: refused (contract-decode) ...: a Talos v1.14 node cannot decode this configuration: unknown document kind SeccompProfileConfig` |
| seccomp, library v1.15.0, same name | refused | `compile: refused (invalid): ... already declared in .machine.seccompProfiles` |

- **Not before save.** A fragment holding both forms of one setting loads without error. The refusal comes
  when a release is built, as `Publication refused: the configuration was refused (<rule>).`
  (`internal/api/pipeline_build.go:264-295`).
- **Silent override.** With one sysctl key in both forms, the node reads the new value while the review shows
  both texts, records no provenance for the change and gives no warning. Tracked as
  [ginsys/bronzeward#1705](https://github.com/ginsys/bronzeward/issues/1705).
- **With the single flow proposed in
  [ginsys/bronzeward#1686](https://github.com/ginsys/bronzeward/issues/1686):** the proposal to treat an old
  field and its new document as one setting, and to refuse a clash naming both places, is not yet accepted.
  Where the table says anything but **refused**, the library will not do that refusal; Bronzeward would.

## 4. When should Bronzeward offer a rewrite?

| Alternative | Cost and risk |
|---|---|
| Never | Nothing to build. A person who writes a new-form fragment over an imported old-form machine meets refusals or silent overrides, and converts by hand with the table above. |
| Automatically at import or publication | Changes configuration nobody asked to change; several rows differ or are unknown. Against the rule that Bronzeward keeps the form it read. |
| With a Talos update | Two changes at once, so a fault has two possible causes. Old forms still work at v1.15.0, so nothing forces it. |
| On request, per machine | A shared fragment would have to be split to convert it for one machine. |
| On request, per cluster, all layers | One large change to review. |
| **On request, per fragment** | A list of old and new settings to keep for each Talos version, and a comparison of what a node reads. |

**Recommendation: on request, per fragment.** Offer it only when every machine that uses the fragment runs a
Talos version that can read the new documents. Write out the defaults listed above, refuse the rows marked
"cannot be written", and show the rows marked unknown to the person before anything is saved.

Bronzeward's existing comparison does not serve as the check: it compares the typed documents
(`internal/compile/equivalence.go:72`), so a change of form reads as not the same. The check needed is one of
what the node reads, as the probe here does.

## 5. Can the library do the rewrite?

**No.** At both tags, no function in `pkg/machinery/config` or `cmd/talosctl` turns a v1alpha1 configuration
into the new documents (searched for function names holding `migrate`, `convert`, `multidoc`, `fromv1alpha1`
or `upgradeconfig`; the search finds other converters, such as `patchFromV1Alpha1`, which only encodes a
patch). The library gives three usable parts: constructors for each new document, one interface that reads
either form, and `VersionContract` methods that say from which Talos version a document is understood
(`pkg/machinery/config/contract.go:233-377`). The table of old fields, new documents and defaults would be
Bronzeward's to keep and to check at each library update.

## Limits

- No live node and no cluster. Runtime effects of the changed internal names (static pods, discovery,
  manifests), of disks, files, install and system disk encryption are unknown.
- Each run tried one representative value per setting. Interface settings other than addresses and MTU were
  not tried.
- The accessor comparison sees only what the library's shared interface returns.
