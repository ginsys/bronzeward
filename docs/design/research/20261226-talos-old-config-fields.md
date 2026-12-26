# Old Talos configuration fields: when and how to convert them

26 December 2026. Record for [ginsys/bronzeward#1704](https://github.com/ginsys/bronzeward/issues/1704).
Talos v1.14.9 and v1.15.0, and the machinery library at both versions. Nothing was built or changed.

## In plain words

1. Talos, the system on each machine, never rewrites its stored settings from the old form to the new one.
2. Both forms can sit side by side. Talos refuses some such mixes and accepts others.
3. In some accepted ones, the new setting silently replaces the whole old list.
4. Converting can change things: a control-plane machine can lose its name tag, or disk wiping turns on.
5. Some old settings have no new place, such as extra folders for the Kubernetes control plane.
6. The tables list what was read or tried. They are no recipe: compare every machine before and after.
7. Bronzeward reports an old/new clash at publication or in its library check. The silent mix tried got no warning.
8. The Talos library has no converter, so Bronzeward would need its own list.
9. Recommendation: convert only when a person asks, and save only after comparing every affected machine.
10. This lets the owner decide whether to build that.

**A statement in the issue is false.** It quotes the Talos documentation: unless noted, a deprecated field
and its new document are mutually exclusive. The library reports no conflict between the two for
`extraHostEntries`, `sysctls`, `sysfs`, `env`, `registries`, `interfaces`, `kernel.modules`, `udev.rules`,
`files`, `disks`, `pods`, `inlineManifests`, `extraManifests`, `apiServer.authorizationConfig`,
`acceptedCAs`, the CRI customization file and `seccompProfiles` with a different name.

## How it was measured

- **Library runs** ([probes](https://github.com/ginsys/bronzeward/tree/main/experiments/talos-old-fields)):
  for each old setting, load the old form, the new document and both; validate; and compare what the
  accessors return (the interface through which a node reads either form). `run <name>` below is a case in
  the saved output. One or a few values were tried per setting; `persist` is not set by the probe.
- **Source**, cited as `path:line` in `siderolabs/talos` at v1.15.0 unless another tag is named.
- **Not measured:** no live node and no running service.

## 1. Does Talos rewrite a stored configuration itself?

**No.** A node keeps the bytes it received.

| Moment | What happens | v1.15.0 | v1.14.9 |
|---|---|---|---|
| Apply | keeps the received bytes; `try` mode does not store them | `internal/app/machined/internal/server/v1alpha1/v1alpha1_server.go:303-341` | same file `:297-311` |
| Store to disk | writes `Bytes()`, which returns the source bytes | `persistence.go:162-185`, `pkg/machinery/config/container/container.go:1240-1251` | `persistence.go:164-175`, `container.go:1110-1120` |
| Boot | loads the stored bytes | `acquire.go:217-229`, `:467`, `:564`, `:667`, `:814` | `acquire.go:219`, `:225`, `:467`, `:564`, `:667`, `:814` |
| Upgrade | hands the same bytes to the installer | `install.go:283`, `internal/app/lifecycle/container.go:153` | `install.go:282` |

A loaded configuration is read-only and keeps its source (`pkg/machinery/config/configloader/configloader.go:48-51`).
A search of `internal/app` and `cmd/installer` for `EncodeBytes(`, `EncodeString(` and `encoder.NewEncoder`
finds one unrelated call at each tag (`controllers/network/hostname_config.go`, a hostname in base 36).

Client tools do send changed configurations: `talosctl patch`, `edit` and `upgrade-k8s`. `upgrade-k8s`
patches the **active** configuration and applies it (`pkg/cluster/kubernetes/patch.go:30-60`), so it can
replace a change that was only staged. It picks the old or new form of each patch by which one is already
there (`pkg/machinery/config/generate/stdpatches/guess.go:12-60`): it changes bytes and keeps the form.

## 2. The deprecated fields

86 fields are marked deprecated at v1.15.0 and 84 at v1.14.9 (`seccompProfiles` and `cluster.etcd` are new
in v1.15). `go run experiments/talos-old-fields/fieldcount.go <checkout>` lists them; the schema leaves out
those and two undocumented fields that carry no mark (`features.rbac`, `features.apidCheckExtKeyUsage`).

**Both** says what the library does with the old field and the new document together:

- **refused**: validation error. The exact condition is under
  [When Talos refuses both forms](#when-talos-refuses-both-forms).
- **new wins**: accepted; the new value replaces the old one for the same key or name.
- **replaces list**: accepted; the new document replaces the whole old list.
- **both kept**: accepted; both are configured.
- **accepted, ?**: accepted; what the node then does is unknown.
- **none**: there is no new document.

No accepted pair gives a warning about the clash. Talos warns that an old field is deprecated only for
`files`, `baseRuntimeSpecOverrides`, `seccompProfiles`, `install.extensions` and the interface `cidr` key
(`types/v1alpha1/v1alpha1_validation.go:97-107`, `:314-315`, `:862`).

**Same after a rewrite?** A **yes** holds only for what the cell names, which is what was tried. For any
other value or combination, compare. A switched-off setting can need the document left out.

**Restart** concerns applying the rewrite to an installed node. There, applying never reboots a node by
itself (`v1alpha1_server.go:267-277`; v1.14.9 `:240-243`). On a node that is not installed yet, an
`UnattendedInstallConfig` starts an install as soon as it is active and can then reboot the node
(`controllers/runtime/unattended_install.go:185-199`, `:340-345`, `:435-440`). **none expected** means the source gives no reason for a
component to see a change with what was tried; it is inferred, not observed, and for `hostname`, `env` and
`install` it does not rest on identical compared values. **unknown** means something
differs, or is read by a route that was not followed.

**This table is an inventory of what was read or tried, not a conversion recipe.** Each of three reviews found
further conditions, so more are likely. A tool must compare what every affected machine reads and show each
difference.

| Old field | New document and field | Both | Same after a rewrite? | Restart | Source |
|---|---|---|---|---|---|
| `.persist` | none | none | `true` can be dropped; `false` is refused today | none expected | `types/v1alpha1/v1alpha1_validation.go:349-351` |
| `.machine.controlPlane` | `KubeControllerManagerConfig`, `KubeSchedulerConfig` | refused, see `KubeControllerManagerConfig`, `KubeSchedulerConfig` | as its two children | unknown | rows below |
| `.machine.controlPlane.controllerManager` | `KubeControllerManagerConfig.enabled` | refused, see `KubeControllerManagerConfig` | `disabled: true`: yes, only the unused image differs; otherwise not always: compare, and write `image` | unknown | run `controlPlane.controllerManager` |
| `.machine.controlPlane.scheduler` | `KubeSchedulerConfig.enabled` | refused, see `KubeSchedulerConfig` | same as above | unknown | run `controlPlane.scheduler` |
| `.machine.kubelet` | `KubeletConfig`, `KubeNodeConfig`, `KubeCredentialProviderConfig` | refused, see `KubeletConfig`, `KubeNodeConfig`, `KubeCredentialProviderConfig` | as its children | unknown | rows below |
| `.machine.kubelet.image` | `KubeletConfig.image` (required) | refused, see `KubeletConfig` | for the image tried, only if `disableManifestsDirectory` was already true: the new document always has it true | unknown | runs `kubelet.image`, `complete.kubelet` |
| `.machine.kubelet.clusterDNS` | `KubeletConfig.clusterDNS` | refused, see `KubeletConfig` | for one address, on the same condition | unknown | run `kubelet.clusterDNS` |
| `.machine.kubelet.extraArgs` | `KubeletConfig.extraArgs` | refused, see `KubeletConfig` | for one argument, on the same condition | unknown | run `kubelet.extraArgs` |
| `.machine.kubelet.extraMounts` | none | refused, see `KubeletConfig` | **no**: cannot be written | unknown | run `kubelet.extraMounts` |
| `.machine.kubelet.extraConfig` | `KubeletConfig.config` | refused, see `KubeletConfig` | for one setting, on the same condition as `image` | unknown | run `kubelet.extraConfig` |
| `.machine.kubelet.defaultRuntimeSeccompProfileEnabled` | `KubeletConfig.defaultRuntimeSeccompProfileEnabled` | refused, see `KubeletConfig` | for `true`, on the same condition | unknown | run `kubelet.defaultRuntimeSeccompProfileEnabled` |
| `.machine.kubelet.registerWithFQDN` | `KubeNodeConfig.registerWithFQDN` | refused, see `KubeNodeConfig` | for `true`; on a control plane only with the label and taint (below) | unknown | run `kubelet.registerWithFQDN` |
| `.machine.kubelet.nodeIP` | `KubeNodeConfig.nodeIP` | refused, see `KubeNodeConfig` | for one subnet, on the same condition | unknown | run `kubelet.nodeIP` |
| `.machine.kubelet.skipNodeRegistration` | `KubeNodeConfig.skipNodeRegistration` | refused, see `KubeNodeConfig` | for `true`, on the same condition | unknown | run `kubelet.skipNodeRegistration` |
| `.machine.kubelet.disableManifestsDirectory` | none; always true | refused, see `KubeletConfig` | yes if it was true; **no** if false | unknown | run `complete.kubelet` |
| `.machine.pods` | `KubeStaticPodConfig.pod` | both kept; one result per name | **no** with a new name (tried: `p` for `default-p`); from source and not tried, the old internal name `<namespace>-<pod name>` (`default` for a part that is missing) keeps it; over 253 characters that name is refused | unknown | run `pods`; `types/v1alpha1/v1alpha1_k8s_bridge.go:584-602`, `types/k8s/static_pod.go:108-111`, `controllers/k8s/static_pod_config.go:74-81` |
| `.machine.network` | the network documents below | per child | as its children | unknown | rows below |
| `.machine.network.hostname` | `HostnameConfig.hostname`, `auto: off` | refused, see `HostnameConfig` | yes for one name with `auto: off`: a static name wins over the automatic one | none expected | run `hostname`; `controllers/network/hostname_merge.go:24-34` |
| `.machine.network.interfaces` | `LinkConfig` and the other link documents | new wins; addresses both kept | **no**: any link or DHCP document stops automatic DHCP on every unmentioned interface | unknown | run `interfaces`; `container.go:754-762`, `controllers/network/operator_config.go:290-325`, `address_config.go:108-128`, `:227-249`, `link_config.go:443-447` |
| `.machine.network.nameservers` | `ResolverConfig.nameservers` | refused, see `ResolverConfig` | yes for one address | none expected | run `nameservers` |
| `.machine.network.searchDomains` | `ResolverConfig.searchDomains.domains` | refused, see `ResolverConfig` | yes for one domain | none expected | run `searchDomains` |
| `.machine.network.extraHostEntries` | `StaticHostConfig` (`name`, `hostnames`) | both kept | yes for one entry | none expected | run `extraHostEntries` |
| `.machine.network.kubespan` | `KubeSpanConfig` | refused, see `KubeSpanConfig` | yes for `enabled: true` with `mtu: 1400` | none expected | run `kubespan` |
| `.machine.network.disableSearchDomain` | `ResolverConfig.searchDomains.disableDefault` | refused, see `ResolverConfig` | yes for `true` | none expected | run `disableSearchDomain` |
| `.machine.disks` | `UserVolumeConfig` | accepted, ? | **no**: old partitions are found by number, new volumes by label `u-<name>` or whole disk; they mount at `/var/mnt/<name>` and, unless `mount.secure: false` is written, with `noexec` and `nosuid` | unknown | run `disks`; `controllers/block/user_disk_config.go:173-203`, `:244-253`, `.../volumeconfig/user_volumes.go:45-105`, `:399-404`, `types/block/user_volume_config.go:719-724` |
| `.machine.install` | `UnattendedInstallConfig` | refused, see `UnattendedInstallConfig` | **no**: write the image, the disk selector and `wipe`; see the defaults below. From source, not run: an upgrade staged before the rewrite whose restart comes after it is lost without a message (start removes the staged tags, and the install step is skipped), so restart first, or go back to the old form and stage it again | none expected on an installed node, but a staged upgrade is then lost; installs, and may reboot, on one that is not | run `install`; `v1alpha1_sequencer_tasks.go:1531-1535`, `controllers/runtime/unattended_install.go:250-251`, `:284-292`, `cmd/installer/cmd/installer/install.go:76-98`, `v1alpha1_state.go:205-221`, `v1alpha1_sequencer.go:158-172` |
| `.machine.install.extraKernelArgs` | none | none | cannot be written | unknown | mark: build the installer image |
| `.machine.install.extensions` | none | none | cannot be written | unknown | mark: build the installer image |
| `.machine.install.bootloader` | none | none | it never worked | none expected | mark |
| `.machine.files` | `EtcFileConfig` (under `/etc` only), `CRICustomizationConfig` | accepted, ? | **no** for appending to a file (the new document only holds whole contents), for files under `/var`, and for `/etc` files that Talos manages (`hosts`, `ssl/`, `cri/`, `kubernetes/` and more); see the CRI file below | unknown | runs `files`, `files.cri`; `v1alpha1_sequencer_tasks.go:527-552`, `:575-622`, `types/runtime/etc_file.go:72-86`, `:142-187` |
| `.machine.env` | `EnvironmentConfig.variables` | accepted, ?: both entries are passed on, the old one first; which one a program reads was not traced | yes for one variable | none expected | run `env`; `internal/pkg/environment/environment.go:37-49` |
| `.machine.time` | `TimeSyncConfig` (`ntp.servers`, `enabled`, `bootTimeout`) | refused, see `TimeSyncConfig` | yes for one NTP server, `disabled: true` and `bootTimeout: 5m`; a `/dev/ptp…` entry goes to `ptp.devices`, and a list mixing the two cannot be written | none expected | runs `time.servers`, `time.disabled`, `time.bootTimeout`; `types/network/time_sync.go:143-166` |
| `.machine.sysctls` | `SysctlConfig.params` | new wins, per key | yes for one key | none expected | run `sysctls` |
| `.machine.sysfs` | `SysfsConfig.params` | new wins, per key | yes for one key | none expected | run `sysfs` |
| `.machine.registries` | `RegistryMirrorConfig`, `RegistryAuthConfig`, `RegistryTLSConfig` | new wins, per host | yes for one mirror, one login and one TLS switch | none expected | runs `registries.mirrors`, `.auth`, `.tls` |
| `.machine.systemDiskEncryption` | `VolumeConfig` (`STATE`, `EPHEMERAL`) `.encryption` | refused, see `VolumeConfig` | unknown | unknown | run `systemDiskEncryption` |
| `.machine.features.stableHostname` | `true`: `HostnameConfig.auto: stable`; `false`: write nothing | refused, see `HostnameConfig` | `true`: yes for Talos; **no** in Bronzeward for a named machine, which then gets the machine's name instead of the stable one | unknown | run `stableHostname`; `types/network/hostname.go:127-166`, `internal/compile/hostname.go:233-239` |
| `.machine.features.kubernetesTalosAPIAccess` | `KubeTalosAPIAccessConfig` | refused, see `KubeTalosAPIAccessConfig` | enabled: yes for one role and namespace; disabled: write nothing, the document has no off switch | none expected | run `features.kubernetesTalosAPIAccess`; `types/k8s/talos_api_access.go:114-121`, `types/v1alpha1/v1alpha1_k8s_bridge.go:672-682` |
| `.machine.features.kubePrism` | `KubePrismConfig.port` | refused, see `KubePrismConfig` | enabled: yes for port 7445 (the old default), written out; disabled: write nothing | none expected | run `features.kubePrism`; `types/k8s/kubeprism.go:132-139`, `types/v1alpha1/v1alpha1_features.go:37-52` |
| `.machine.features.hostDNS` | `ResolverConfig.hostDNS` | refused, see `ResolverConfig` | yes for all three switches on | none expected | run `hostDNS` |
| `.machine.features.imageCache` | `ImageCacheConfig.local.enabled` | refused, see `ImageCacheConfig` | yes for `localEnabled: true` | none expected | run `imageCache` |
| `.machine.udev` | `UdevRulesConfig` | replaces list | as `udev.rules` | none expected | run `udev.rules` |
| `.machine.udev.rules` | `UdevRulesConfig.rules` | replaces list | yes for one rule | none expected | run `udev.rules` |
| `.machine.kernel` | `KernelModuleConfig` | new wins | as its children | none expected | run `kernel.modules` |
| `.machine.kernel.modules` | `KernelModuleConfig`, one per module | new wins, per module | yes for one module with one parameter | none expected | run `kernel.modules`; `controllers/runtime/kernel_module_config.go:94-104` |
| `.machine.kernel.modules[].name` | `KernelModuleConfig.name` | new wins | yes for one module | none expected | run `kernel.modules` |
| `.machine.kernel.modules[].parameters` | `KernelModuleConfig.parameters` | new wins | yes for one parameter | none expected | run `kernel.modules` |
| `.machine.seccompProfiles` | `SeccompProfileConfig` (v1.15) | same name refused, see `SeccompProfileConfig`; other name both kept | yes for one profile; no new document at v1.14.9 | none expected | run `seccompProfiles` |
| `.machine.baseRuntimeSpecOverrides` | `CRIBaseRuntimeSpecConfig.overrides` | refused, see `CRIBaseRuntimeSpecConfig` | yes for one override | none expected | run `baseRuntimeSpecOverrides` |
| `.machine.nodeLabels` | `KubeNodeConfig.labels` | refused, see `KubeNodeConfig` | for one label: **no** unless a control plane's own label and taint are also written | unknown | runs `nodeLabels`, `complete.nodeLabels+default label and taint` |
| `.machine.nodeAnnotations` | `KubeNodeConfig.annotations` | refused, see `KubeNodeConfig` | for one annotation, on the same condition | unknown | run `nodeAnnotations` |
| `.machine.nodeTaints` | `KubeNodeConfig.taints` | refused, see `KubeNodeConfig` | for one taint, on the same condition | unknown | run `nodeTaints` |
| `.cluster.id` | `DiscoveryIdentityConfig.clusterID` | refused, see `DiscoveryIdentityConfig` | yes for one value; not alone while the old service discovery is on (see below) | none expected | run `cluster.id+secret` |
| `.cluster.secret` | `DiscoveryIdentityConfig.clusterSecret` | refused, see `DiscoveryIdentityConfig` | yes for one value; not alone while the old service discovery is on (see below) | none expected | run `cluster.id+secret` |
| `.cluster.controlPlane` | `KubeClusterConfig.endpoint`; the whole section goes, a port to `KubeAPIServerConfig` | refused, see `KubeClusterConfig`, `KubeAPIServerConfig` | yes for one endpoint with no `localAPIServerPort`; with one, **no** (see the next row); the name and an old service account must move in the same change | none expected without a port; unknown with one | run `clusterName+endpoint`; `types/k8s/cluster.go:101-107`, `v1alpha1_validation.go:405-422` |
| `.cluster.controlPlane.localAPIServerPort` | `KubeAPIServerConfig.apiPort` | refused, see `KubeAPIServerConfig` | **no**: brings the API server differences below | unknown | run `localAPIServerPort`; `types/k8s/apiserver.go:217-228` |
| `.cluster.clusterName` | `KubeClusterConfig.clusterName` | refused, see `KubeClusterConfig` | yes for one name, with the endpoint | none expected | run `clusterName+endpoint` |
| `.cluster.network` | `KubeNetworkConfig`; `KubeFlannelCNIConfig` only for Flannel | refused, see `KubeNetworkConfig`, `KubeFlannelCNIConfig` | for the subnets and argument tried, Flannel: yes with both documents, both subnet lists (old defaults `10.244.0.0/16`, `10.96.0.0/12`), `backendType: vxlan` and `backendPort: 4789` written, the Flannel one on control planes only; `none` or `custom`: write no Flannel document, and custom manifest URLs need their own document; otherwise not always: compare | unknown | runs `network`, `complete.network+flannel`; `v1alpha1_k8s_bridge.go:248-261`, `v1alpha1_clusterconfig.go:132-140`, `:192-222`, `types/k8s/flannel.go:171-173`, `:259` |
| `.cluster.aescbcEncryptionSecret` | `KubeEtcdEncryptionConfig.config` | refused, see `KubeEtcdEncryptionConfig` | unknown; see below | unknown | run `aescbcEncryptionSecret`; `controllers/k8s/internal/k8stemplates/apiserver.go:41-83` |
| `.cluster.secretboxEncryptionSecret` | `KubeEtcdEncryptionConfig.config` | refused, see `KubeEtcdEncryptionConfig` | unknown; see below | unknown | run `secretboxEncryptionSecret`; same file |
| `.cluster.ca` | `KubeAPIServerCAConfig`: `issuingCA` with a key, `acceptedCAs` for a certificate alone (workers) | refused, see `KubeAPIServerCAConfig` | yes for one CA with its key | none expected | run `cluster.ca`; `v1alpha1_k8s_bridge.go:45-63`, `types/meta/certificate_key.go:30-36` |
| `.cluster.acceptedCAs` | `KubeAPIServerCAConfig.acceptedCAs` | replaces list; also refused, see `KubeAPIServerCAConfig` | yes for one certificate | none expected | run `cluster.acceptedCAs` |
| `.cluster.aggregatorCA` | `KubeAggregatorCAConfig.issuingCA` | refused, see `KubeAggregatorCAConfig` | yes for one CA with its key | none expected | run `aggregatorCA` |
| `.cluster.serviceAccount` | `KubeServiceAccountConfig.issuer` | refused, see `KubeServiceAccountConfig` | yes for one key, with `issuerURL` set to the cluster endpoint | none expected | run `serviceAccount`; `types/v1alpha1/v1alpha1_k8s_bridge.go:330-391` |
| `.cluster.apiServer` | `KubeAPIServerConfig` | refused, see `KubeAPIServerConfig` | **no**: see below; `extraVolumes`, `--oidc-signing-algs` and authorization modes other than `Node`, `RBAC` and `Webhook` (such as `ABAC`) cannot be written; authentication, authorization and `--oidc-*` arguments move to other documents | unknown | run `apiServer`; `types/k8s/apiserver.go:57-115`, `:179-194`, `types/k8s/authorization.go:203-224`, `controllers/k8s/control_plane_final.go:256-263` |
| `.cluster.apiServer.admissionControl` | `KubeAdmissionControlConfig` | refused, see `KubeAdmissionControlConfig` | yes for one plugin | none expected | run `apiServer.admissionControl` |
| `.cluster.apiServer.auditPolicy` | `KubeAuditPolicyConfig.configuration` | refused, see `KubeAuditPolicyConfig` | yes for one policy | none expected | run `apiServer.auditPolicy` |
| `.cluster.apiServer.authorizationConfig` | `KubeAuthorizerConfig` | replaces list; also refused, see `KubeAuthorizerConfig` | yes for one `Node` authorizer while `.cluster.apiServer` stays; once that moves, write the list as the node has it now: `Node` first and `RBAC` second, each only where it is missing; at v1.15.0 a webhook connection of type `KubeConfigFile` must become an embedded kubeconfig (v1.14.9 has no such field; not tried) | none expected | run `apiServer.authorizationConfig`; `types/k8s/authorization.go:241-285`, `controllers/k8s/control_plane.go:213-232` |
| `.cluster.controllerManager` | `KubeControllerManagerConfig` | refused, see `KubeControllerManagerConfig` | for one argument, only with `image` written; `extraVolumes` cannot be written | unknown | run `controllerManager`; `types/k8s/controller_manager.go:53-91`, `:138` |
| `.cluster.proxy` | `KubeProxyConfig` | refused, see `KubeProxyConfig` | **no**: a configuration file is switched on; write `image` | unknown | run `proxy`; `types/k8s/proxy.go:155-164` |
| `.cluster.scheduler` | `KubeSchedulerConfig` | refused, see `KubeSchedulerConfig` | for one argument, only with `image` written; `extraVolumes` cannot be written | unknown | run `scheduler`; `types/k8s/scheduler.go:161-169`, `:53-103`, `:232-235` |
| `.cluster.discovery` | `DiscoveryServiceConfig` | refused, see `DiscoveryServiceConfig` | as its children | unknown | run `discovery.service` |
| `.cluster.discovery.enabled` | the document's presence | refused, see `DiscoveryServiceConfig` | **no**: Kubernetes-based discovery stops unless it was disabled | unknown | run `discovery.service`; `controllers/cluster/config.go:96-101` |
| `.cluster.discovery.registries` | `DiscoveryServiceConfig` | refused, see `DiscoveryServiceConfig` | as its children | unknown | run `discovery.service` |
| `.cluster.discovery.registries.kubernetes` | none | none | cannot be written | unknown | run `discovery.kubernetes`; `types/v1alpha1/v1alpha1_discoveryconfig.go:67-70` |
| `.cluster.discovery.registries.service` | `DiscoveryServiceConfig` | refused, see `DiscoveryServiceConfig` | as `enabled` | unknown | run `discovery.service` |
| `.cluster.discovery.registries.service.disabled` | leave the document out | refused, see `DiscoveryServiceConfig` | unknown; not tried | unknown | `types/cluster/discovery_service.go:152-158` |
| `.cluster.discovery.registries.service.endpoint` | `DiscoveryServiceConfig.endpoint` (required; write the default if unset) | refused, see `DiscoveryServiceConfig` | as `enabled` | unknown | run `discovery.service`; `types/cluster/discovery_service.go:116-118` |
| `.cluster.etcd` | `EtcdCAConfig` and `EtcdMemberConfig` (v1.15) | refused, see `EtcdCAConfig`, `EtcdMemberConfig` | yes with both for the CA, image, argument and subnets tried, except `subnet`; an empty member image keeps the Talos default; no new document at v1.14.9 | unknown | runs `etcd.ca`, `etcd.member`; `types/etcd/member.go:179-185` |
| `.cluster.etcd.subnet` | `EtcdMemberConfig.advertisedSubnets` (v1.15) | refused, see `EtcdCAConfig`, `EtcdMemberConfig` | **no**: etcd then listens only there and on `127.0.0.1` | unknown | run `etcd.subnet` |
| `.cluster.coreDNS` | `KubeCoreDNSConfig` | refused, see `KubeCoreDNSConfig` | yes for one image | none expected | run `coreDNS` |
| `.cluster.extraManifests` | `KubeExternalManifestConfig.url` | both kept; one result per name | unknown: the name, chosen now, decides order | unknown | run `extraManifests+headers`; `controllers/k8s/control_plane.go:598-610`, `controllers/k8s/extra_manifest.go:146-147`, `controllers/k8s/manifest_apply.go:132-134` |
| `.cluster.extraManifestHeaders` | `KubeExternalManifestConfig.headers` | both kept | as `extraManifests`; every new document needs the headers, also one made from a custom CNI URL | unknown | run `extraManifests+headers`; `types/v1alpha1/v1alpha1_clusterconfig.go:132-145`, `v1alpha1_k8s_bridge.go:627-634` |
| `.cluster.inlineManifests` | `KubeInlineManifestConfig` | both kept; one result per name | yes for one manifest | none expected | run `inlineManifests` |
| `.cluster.allowSchedulingOnMasters` | `KubeNodeConfig`: `true` without the taint, `false` with it | refused | **no** unless the control-plane label is written | unknown | run `allowSchedulingOnMasters` |
| `.cluster.allowSchedulingOnControlPlanes` | `KubeNodeConfig`: `true` without the taint, `false` with it | refused | same condition | unknown | run `allowSchedulingOnControlPlanes` |

Row count, which prints nothing when the table lists exactly the marked fields:

```bash
diff <(rg -o -r '$1' '^D\t(\S+)' experiments/talos-old-fields/evidence/fields-v1.15.0.txt | sort) \
     <(rg -o -r '$1' '^\| `(\.[^`]+)`' docs/design/research/20261226-talos-old-config-fields.md | sort)
```

### What a rewrite drops or adds

The old form implies these; the new document does not.

| Converting | Changes unless written | Can it be written? |
|---|---|---|
| anything into `KubeNodeConfig`, on a control plane | the label `node-role.kubernetes.io/control-plane: ""` is **gone** | yes, under `labels` |
| the same, where scheduling on control planes is off | the taint `node-role.kubernetes.io/control-plane: NoSchedule` is **gone** | yes, under `taints`; never on workers |
| `install` without `wipe` | disk wiping turns **on** (`types/runtime/unattended_install.go:215-220`) | yes, `provisioning.wipe: false` |
| `install` with legacy BIOS support | it is **gone** at the next upgrade | no |
| `install` with `grubUseUKICmdline` off | it is forced on | no |
| any interface | automatic DHCP and automatic link bring-up stop on unmentioned interfaces (`controllers/network/link_config.go:145-204`) | yes, a `LinkConfig` with `up: true` and a DHCP document for each |
| `install` without an image | the image comes from the machine's Image Factory schematic, the install fails where there is none, and the node does not reboot unless `reboot: true` is set | yes, `installer.image` (old default: the metal installer) |
| `disks` into `UserVolumeConfig` | mounts become `noexec`, `nosuid`, `nodev` | yes, `mount.secure: false` |
| `stableHostname` with a named machine and no explicit hostname, in Bronzeward | the hostname becomes the machine's name | no |
| `cluster.network` without subnet lists or a Flannel backend | the new documents are refused | yes, write the old defaults |
| anything into `KubeletConfig` | the image must be named; the manifests directory is switched off | image yes; the directory no |
| the API server | `Node` and `RBAC` authorizers are no longer added | yes, by writing the whole list the node has now (see `authorizationConfig` above) |
| the API server | startup probes on; authentication configuration on; a `ca-roots` volume is added | probes yes (`startupProbes: false`); the other two no |
| API server, controller manager, scheduler, proxy | the default image is no longer filled in; writing one pins it | yes |
| API server, controller manager, scheduler | `extraVolumes` are **gone** | no |
| `proxy` | a configuration file is used | no |
| discovery | Kubernetes-based discovery stops | no |
| `cluster.network` with Flannel | Flannel settings are gone without `KubeFlannelCNIConfig` | yes |
| the CRI customization file | the merge order changes if another customization, or a `.part` file on the node, sorts between the old and new name (`controllers/files/cri_config.go:183-207`) | the old name is reserved |
| the encryption secrets | for `secrets` the old form lists `secretbox` key `key2` if that secret is set, then `aescbc` key `key1` if that one is set, then `identity`; the first one listed writes new records | yes: list the same ones, in that order |

The new API server document fixes the volume, the authentication configuration and the authorizer
injection in code (`types/k8s/apiserver.go:283-322`). Only settings with their own deprecation mark have a
row in the first table; settings inside them without a new field were not searched for exhaustively.

### When Talos refuses both forms

Each new document that refuses an old setting does so in one function, `V1Alpha1ConflictValidate`, called for
every document beside an old configuration (`pkg/machinery/config/container/validate.go:110-119`). There are
34 such functions at v1.15.0 and 30 at v1.14.9 (the four marked v1.15 are new); the 30 check the same
conditions at both. Lines are under `pkg/machinery/config/types/` at v1.15.0.

| Document | Refused when the old configuration has | Line |
|---|---|---|
| `VolumeConfig` | the document is `STATE` or `EPHEMERAL`, its `encryption` has a provider other than `none` (an empty block counts as `none`), and `.machine.systemDiskEncryption` has that same volume | `block/volume_config.go:397-403`, `:462-479`, `v1alpha1/v1alpha1_provider.go:1665-1682` |
| `DiscoveryIdentityConfig` | `.cluster.id` or `.cluster.secret` is not empty | `cluster/discovery_identity.go:151-158` |
| `DiscoveryServiceConfig` | `.cluster.discovery` is there, whatever it holds | `cluster/discovery_service.go:152-158` |
| `CRIBaseRuntimeSpecConfig` | `.machine.baseRuntimeSpecOverrides` is set | `cri/base_runtime_spec.go:110-116` |
| `ImageCacheConfig` | `.machine.features.imageCache` is there, also switched off | `cri/image_cache.go:89-95` |
| `SeccompProfileConfig` (v1.15) | `.machine.seccompProfiles` has a profile of the same name | `cri/seccomp_profile.go:127-135` |
| `EtcdCAConfig` (v1.15) | `.cluster.etcd` is there | `etcd/ca.go:132-134`, `:171-177` |
| `EtcdMemberConfig` (v1.15) | `.cluster.etcd` is there | `etcd/member.go:169-171`, `etcd/ca.go:171-177` |
| `KubeAdmissionControlConfig` | `.cluster.apiServer.admissionControl` has an entry | `k8s/admission_control.go:142-148` |
| `KubeAggregatorCAConfig` | `.cluster.aggregatorCA` is set | `k8s/aggregator_ca.go:130-138` |
| `KubeAPIServerConfig` | `.cluster.apiServer` is there, or `.cluster.controlPlane.localAPIServerPort` is not `0` | `k8s/apiserver.go:217-229` |
| `KubeAPIServerCAConfig` | `.cluster.ca` is set | `k8s/apiserver_ca.go:128-136` |
| `KubeAuditPolicyConfig` | `.cluster.apiServer.auditPolicy` is not empty | `k8s/audit_policy.go:93-100` |
| `KubeAuthenticationWebhookConfig` (v1.15) | a `.cluster.apiServer.extraArgs` key starts with `authentication-token-webhook-` | `k8s/authentication_webhook.go:164-176` |
| `KubeAuthorizerConfig` | `.cluster.apiServer.admissionControl` has an entry | `k8s/authorization.go:279-285` |
| `KubeClusterConfig` | `.cluster.clusterName` is not empty, or `.cluster.controlPlane.endpoint` is set | `k8s/cluster.go:115-127` |
| `KubeControllerManagerConfig` | `.cluster.controllerManager` or `.machine.controlPlane.controllerManager` is there | `k8s/controller_manager.go:153-164` |
| `KubeCoreDNSConfig` | `.cluster.coreDNS` is there | `k8s/coredns.go:84-90` |
| `KubeCredentialProviderConfig` | `.machine.kubelet` is there | `k8s/credential_provider.go:129-135` |
| `KubeEtcdEncryptionConfig` | either encryption secret under `.cluster` is not empty | `k8s/etcd_encryption.go:148-154` |
| `KubeFlannelCNIConfig` | `.cluster.network` is there | `k8s/flannel.go:193-199` |
| `KubeletConfig` | `.machine.kubelet` is there | `k8s/kubelet.go:164-170` |
| `KubePrismConfig` | `.machine.features.kubePrism` is there, also switched off | `k8s/kubeprism.go:132-140` |
| `KubeNetworkConfig` | `.cluster.network` is there | `k8s/network.go:314-320` |
| `KubeNodeConfig` | any of `nodeLabels`, `nodeAnnotations`, `nodeTaints`, `kubelet.nodeIP`, `kubelet.registerWithFQDN`, `kubelet.skipNodeRegistration` or either scheduling flag is set | `k8s/node.go:185-223` |
| `KubeProxyConfig` | `.cluster.proxy` is there | `k8s/proxy.go:189-195` |
| `KubeSchedulerConfig` | `.cluster.scheduler` or `.machine.controlPlane.scheduler` is there | `k8s/scheduler.go:182-193` |
| `KubeServiceAccountConfig` | `.cluster.serviceAccount` is set | `k8s/service_account.go:177-185` |
| `KubeTalosAPIAccessConfig` | `.machine.features.kubernetesTalosAPIAccess` is there, also switched off | `k8s/talos_api_access.go:114-122` |
| `HostnameConfig` | `.machine.network.hostname` is not empty, or `.machine.features.stableHostname` is `true` | `network/hostname.go:157-167` |
| `KubeSpanConfig` | `.machine.network.kubespan` is there | `network/kubespan.go:218-226` |
| `ResolverConfig` | `searchDomains` is set (also empty); `nameservers` has at least one valid IP address (an entry that is no address is skipped); `disableSearchDomain` is `true`; or the document sets something in `hostDNS` and the old config has a `hostDNS` block | `network/resolver.go:295-315`, `v1alpha1/v1alpha1_network_bridge.go:53-70`, `:109-115` |
| `TimeSyncConfig` | `.machine.time` has `disabled: true`, a server in `servers` or a non-zero `bootTimeout` | `network/time_sync.go:193-213` |
| `UnattendedInstallConfig` | `.machine.install` is there | `runtime/unattended_install.go:188-194` |

This set does not cover other validations, which can refuse a result of a rewrite without a clash:

- across documents (`container/validate.go:487-498`, `:563-649`): discovery needs a cluster ID and secret,
  KubeSpan needs discovery; where a Kubernetes API server CA is configured, a cluster configuration is
  required, and on a control plane etcd encryption too; `EtcdMemberConfig` needs `EtcdCAConfig`;
- the old configuration's own: while the old service discovery is on, `.cluster.id` and `.cluster.secret` are
  required there, so the identity cannot move alone (`types/v1alpha1/v1alpha1_validation.go:575-581`);
- each new document's own: `KubeClusterConfig` needs both `clusterName` and `endpoint`
  (`types/k8s/cluster.go:101-107`).

### What a worker refuses

A worker refuses these documents altogether (`pkg/machinery/config/container/validate.go:633-649`): API
server, controller manager, scheduler, proxy, CoreDNS, Flannel, admission control, audit policy,
authentication, authentication webhook, authorizer, etcd encryption, service account, aggregator CA, Talos API
access, etcd CA and etcd member. A shared fragment with their old form cannot be converted for workers.

## 3. An old-form machine and a new-form fragment, in Bronzeward

Runs through the compile path at contract v1.14, on an old-form and a new-form generated base. Each pair ran
as two fragments in both layer orders, and as one side in the machine's base with the other in a fragment,
both directions. At contract v1.14 a `SeccompProfileConfig` in the base is refused on its own, so that
direction shows nothing about the pair.

| Pair | What Bronzeward does | What it says |
|---|---|---|
| excluding: time servers | refused at publication | `compile: refused (invalid): ... time servers cannot be specified in both v1alpha1 and new-style configuration` |
| precedence: one sysctl key in both | accepted; the new form wins whichever side holds it | nothing |
| combining: two sysctl keys | accepted; both applied | nothing |
| seccomp, library v1.14.9 | the new document is refused | `"SeccompProfileConfig" "v1alpha1": not registered` |
| seccomp, library v1.15.0, two names | refused | `compile: refused (contract-decode) ...: a Talos v1.14 node cannot decode this configuration: unknown document kind SeccompProfileConfig` |
| seccomp, library v1.15.0, same name | refused | `compile: refused (invalid): ... already declared in .machine.seccompProfiles` |

- **Not before save.** A fragment holding both forms of one setting loads without error; the clash is
  refused when a release is built, as `Publication refused: the configuration was refused (<rule>).`
  (`internal/api/pipeline_build.go:264-295`). The operator's `check-library` command also compiles stored
  configurations and open drafts and prints refusals without publishing (`internal/api/librarycheck.go:26-33`).
  A document that the pinned library does not know is different:
  the save path loads each document alone and refuses it as `schema-unloadable`
  (`internal/ingest/identify.go:249-273`; read, not run).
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
| Never | Nothing to build. A person who writes a new-form fragment over an imported old-form machine meets refusals or silent overrides, and converts by hand with the tables above. |
| Automatically at import or publication | Changes configuration nobody asked to change; many rows differ or are unknown. |
| With a Talos update | Two changes at once, so a fault has two possible causes. Old forms still work at v1.15.0, so nothing forces it. |
| On request, per machine | A shared fragment would have to be split to convert it for one machine. |
| On request, per cluster, all layers | One large change to review. |
| **On request, per fragment, checked per machine** | A list of old and new settings for each Talos version, and a comparison of what each affected machine reads. |

**Recommendation: on request, starting from one fragment.** The fragment alone does not decide whether the
rewrite is possible:

- Compose and validate every machine that uses it, before and after. Some settings must move together with
  settings in other layers (endpoint and service account; `KubeNodeConfig` with the old node fields it refuses).
  Then show all the changes and save them together.
- A control plane and a worker need different results (label, taint, certificate, documents a worker
  refuses), so a fragment shared by both may have to be split.
- Every machine must run a Talos version that decodes the new documents. The compile step checks them
  against the cluster's recorded Talos contract (`contract-decode`), and publication checks that each machine
  runs that minor (`internal/api/publication_observation.go:102-107`).
- Save only when each machine reads the same, or the person has seen each difference. Refuse what cannot be
  written.

Bronzeward's existing comparison does not serve as that check: it compares the typed documents
(`internal/compile/equivalence.go:72`), so a change of form reads as not the same. The check needed is one of
what the node reads, as the probe here does, extended to what the probe cannot see.

## 5. Can the library do the rewrite?

**No.** At both tags, no function in `pkg/machinery/config` or `cmd/talosctl` turns a v1alpha1 configuration
into the new documents (searched for function names holding `migrate`, `convert`, `multidoc`, `fromv1alpha1`
or `upgradeconfig`; the search finds other converters, such as `patchFromV1Alpha1`, which only encodes a
patch). The library gives constructors for each new document and one interface that reads either form. Its
`VersionContract` methods say which forms a Talos version should be given
(`pkg/machinery/config/contract.go:233-377`), not every document it can decode. The list of old fields, new
documents, conditions and defaults would be Bronzeward's to keep and to check at each library update.

## Limits

- No live node and no cluster. Effects on running services, and on disks, files, install and system disk
  encryption, are not observed.
- The comparison reads the accessors that take no argument (and volume settings for `STATE` and
  `EPHEMERAL`), to a fixed depth. A setting read another way is not seen.
- The field probe validates in metal mode without requiring an install section, on a bare configuration
  whose own error (no machine CA) is ignored. The old forms used for `kubespan`, `discovery.*`,
  `cluster.ca` and `acceptedCAs` do not validate on their own (a sibling setting is missing; the saved output
  prints each error), so for them only the comparison and the clash, or its absence, are shown.
- Each run tried one or a few values per setting.
