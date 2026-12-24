# Talos v1.15.0: the release measured against the v1.14 contract

| | |
|---|---|
| **Date** | 24 December 2026 |
| **Work item** | [Support Talos v1.14, move to v1.15 when it is released](https://github.com/ginsys/bronzeward/issues/1212) |
| **Contract** | [compilation §10](../../spec/compilation.md#10-renderer-selection-and-compatibility-limits) |
| **Artifacts** | [`experiments/talos-115-release/`](../../../experiments/talos-115-release/README.md), evidence under [`experiments/talos-115-release/evidence/`](../../../experiments/talos-115-release/evidence/) |
| **Decision enabled** | One renderer for all supported Talos minors, or one per minor. |

## 1. Question

The library moves to `github.com/siderolabs/talos/pkg/machinery` v1.15.0 while v1.14 stays
supported (owner, 18 December 2026). Can one build, holding the v1.15.0 library, serve both
contracts, or does each minor need its own renderer?

The criterion was fixed before the first result. A renderer per minor is needed if any of these
holds and cannot be closed inside one build by a contract option, a decode rule driven by
generated data, or the comparison rule:

- (a) the v1.15.0 library's v1.14 output differs in content from the v1.14.9 library's, for an
  input the latter accepts;
- (b) a v1.14.9 node refuses, or reads back differently, output of the v1.15.0 library that passed
  the decode check;
- (c) the v1.15.0 library accepts for v1.14 something the node refuses, which a table of shapes or
  values generated from the v1.14 module cannot express;
- (d) the v1.15.0 library refuses for v1.14 an input the v1.14.9 library and the node accept.

## 2. Versions and builds

| Build | Machinery | How it is made |
|---|---|---|
| A | v1.14.9 | the product code at `5ab1fd31` |
| B14 | v1.15.0 | A, `patches/b-machinery-1150.patch` and `patches/talostest-and-ca.patch` (tests only) |
| B15 | v1.15.0 | B14 and `patches/contract-v115.patch` (a v1.15 contract entry, measurement only), with that minor's generated decode data |

`run/build <a|b14|b15> <directory>` makes each one; `run/probe <directory>` runs the composition
measurements and prints [`evidence/probe.txt`](../../../experiments/talos-115-release/evidence/probe.txt).
The probe fixes the clock and the random source, so a case's digests are the same in every run of
one library; they differ between A and B14 where the output does (§3.2).

A second set of measurements takes one input at a time. Each file of
[`inputs/`](../../../experiments/talos-115-release/inputs/), one or two documents, is added to a
v1.14 control plane's configuration with `talosctl` and judged by the commands below. `run/probe`
also compiles each file through Bronzeward's compiler under every build (cases `input-*`).

| Command | What it says | Evidence |
|---|---|---|
| `run/verdicts <talosctl dir> <dir> offline` | `talosctl validate --mode metal` of v1.14.9 and of v1.15.0 | [`evidence/verdicts-offline.txt`](../../../experiments/talos-115-release/evidence/verdicts-offline.txt) |
| `run/verdicts <talosctl dir> <dir> live` | a no-reboot dry run by a v1.14.9 node | [`evidence/verdicts-live.txt`](../../../experiments/talos-115-release/evidence/verdicts-live.txt) |
| `run/mergerules <dir>` | the keys both modules know whose two layers merge by another rule (§3.6) | [`evidence/merge-rules.txt`](../../../experiments/talos-115-release/evidence/merge-rules.txt) |
| `run/merges <talosctl dir> <dir>` | what each minor's `talosctl` keeps of two layers (§3.6) | [`evidence/merges.txt`](../../../experiments/talos-115-release/evidence/merges.txt) |
| `run/validators <dir>`, then `run/classify.py` | the functions behind the configuration checks that differ between the two modules, each with a class | [`evidence/validators.txt`](../../../experiments/talos-115-release/evidence/validators.txt) |
| `run/copy-validator <dir> <verdicts dir>` | the v1.14.9 validator copied beside v1.15.0 in one program (§6.3) | [`evidence/copy-validator.txt`](../../../experiments/talos-115-release/evidence/copy-validator.txt) |

## 3. What the library move changes offline

### 3.1 Modules

The v1.15.0 module forces `cosi-project/runtime` v1.16.5 to v1.17.1, `siderolabs/crypto` v0.6.5 to
v0.7.1 and `go.yaml.in/yaml/v4` v4.0.0-rc.6 to v4.0.0, and replaces `google/cel-go` with
`cel.dev/cel-go`, with further indirect moves
([patch](../../../experiments/talos-115-release/patches/b-machinery-1150.patch), lists in
`evidence/modules-a.txt` and `evidence/modules-b14.txt`, each from `go list -m all`).

The test build breaks in two places. One is a test helper's `cosi` call, as on the beta. The other
is **new against the beta**: `secrets.NewTalosCA` now takes a version contract, which four test
files call.

### 3.2 The same input, both libraries, contract v1.14

67 cases, one set of input bytes.

| Result | A (v1.14.9) | B14 (v1.15.0) |
|---|---|---|
| Two compositions (an inline manifest of each kind; a filled hostname) | accepted | accepted: same paths and values, one scalar quoted `"…"` where A writes `'…'`; `compile.SameContent` reads them equal |
| No `KubeletConfig` document | Kubernetes read as 1.37.1 | **refused** (`kubernetes`): the library's default is 1.38.0, outside the v1.14 window |
| 17 documents of new kinds, 17 of new keys, `nfs` with its mount | refused when saved (`schema-unloadable`) | accepted when saved, refused at publication (`contract-decode`, or the library's validation) |
| `UserVolumeConfig` `volumeType: tmpfs`, a new value in an existing key | refused (`invalid`) | **accepted** |
| `ExternalVolumeConfig` `filesystemType: nfs` without its `nfs` mount | refused when saved | refused (`invalid`) |
| Every other case | | same verdict and same bytes |

Of the three committed expected files of the rendered-configuration test, two differ under B14, by
one line each (`auto: 'off'` to `auto: "off"`). Publication already compares such releases by
content ([choice §16.47](../../spec/compilation.md#16-choices-for-owner-review)).

B14 and B15 with contract v1.14 give identical results and bytes: listing v1.15 changes nothing for
v1.14.

### 3.3 What v1.15 adds

Read from the two libraries' decode data (`run/new-in-115.py`) and from their schemas and value
names (`run/enums.py`); both listings are in `evidence/probe.txt`.

- 17 new document kinds. No kind or key is removed.
- New keys in existing kinds. The decode walk built one document for each of the 127 new kinds and
  keys and ran the decode check alone on it: the v1.14 data refuses all of them and the v1.15 data
  accepts all of them. It composes none of them.
- Two new values in existing places of the configuration schema: `volumeType: tmpfs` and
  `filesystemType: nfs`. The decode check reads keys and not values
  ([compilation §10.2](../../spec/compilation.md#102-pinning-and-refusals)), so the check alone does
  not refuse them for v1.14.
- New against beta.1: the release's v1.15 contract makes the Talos API authority ECDSA, where
  beta.1 always made it Ed25519 (§3.4), and `KubeFlannelCNIConfig` has the key `healthzPort`.
- Secret fields of the web console's generated list
  ([`evidence/web-secret-fields.txt`](../../../experiments/talos-115-release/evidence/web-secret-fields.txt)):
  inline data volume files, the etcd CA key, a virtual machine's cloud-init user data, the
  kubeconfig of the authentication webhook and of the authorizer, credential provider files, and a
  BGP neighbor's password.

### 3.4 The cluster's Talos API authority

The v1.15 contract makes this authority ECDSA where v1.14 made it Ed25519. Build B14's signer takes
a secrets bundle of either contract as a first key and signs a certificate that verifies against
the authority (`signer` lines in `evidence/probe.txt`). §4 has the try at a node.

### 3.5 The same document, judged by each library

The two libraries differ in what they accept of documents and keys that v1.14 already has, in both
directions. `run/validators` compares the functions behind the configuration checks of the two
modules, with the few declarations they use (constants, interface assertions, a role set): 280
entries differ, are new or are gone. `run/classify.py` gives each one a class by hand
([`evidence/validators.txt`](../../../experiments/talos-115-release/evidence/validators.txt)):
37 belong to a refusal that v1.14.9 does not make, 9 to an acceptance it does not give, 118 are
classed as new, and 116 change nothing in what is accepted. Runtime validation is outside these
classes: Bronzeward does not run it (`internal/compile/compile.go`). The counts are of entries, not
of inputs.

**The classing by hand was read a second time.** The 120 entries first classed as changing nothing
were each read again, and so were the merge walk's two judgements by hand (§3.6). One of them did
change what is accepted: the role set two checks read, whose functions are the same text while the
set grew. Three more add a check reached only through a new key and moved to that class. Not read:
behaviour that comes from a dependency whose version changed, among them `cel-go` (now
`cel.dev/cel-go`), `go-humanize` (1.0.1 to 1.1.0, which reads byte sizes), `siderolabs/crypto` and
the YAML library.

**Refused by the v1.15.0 library, accepted by v1.14.9** (`inputs/tight-*`): 14 inputs.

| Input | Refused because |
|---|---|
| `tight-volume-name-twice` | a `UserVolumeConfig` and an `ExternalVolumeConfig` share one name |
| `tight-service-name` | the extension service's name is not a valid service name |
| `tight-service-mount-relative` | a configuration file's mount path is not absolute and clean |
| `tight-service-mount-nested` | one mount path lies under another |
| `tight-authorizer-name` | the authorizer's name is not a DNS subdomain |
| `tight-authorizer-no-connection` | a `Webhook` authorizer has no connection |
| `tight-authorizer-kubeconfigfile` | the connection type `KubeConfigFile` |
| `tight-apiserver-token-webhook-arg` | the API server argument `authentication-token-webhook-config-file` |
| `tight-bgp-holdtime` | a BGP hold time of one second |
| `tight-container-depends-twice` | a container names one dependency twice |
| `tight-container-volume-undeclared` | a container mounts a volume no document declares |
| `tight-container-volume-readonly` | a container mounts a read-only external volume without the `ro` option; with `ro` both accept (`control-volume-readonly-ro`) |
| `tight-kubelet-reserved-root` | the kubelet enforces its memory reservation on the Talos containers' control group (checked only outside container mode) |
| `tight-volume-percentage-nan` | a size of `NaN%` |

Bronzeward's compiler shows the same split at contract v1.14: build A passes each of the 14, and
B14 refuses each, `tight-volume-percentage-nan` already when the text is saved. The probe compiles
in mode `metal`.

**Accepted by the v1.15.0 library, refused by v1.14.9** (`inputs/wide-*`). The last column is
Bronzeward's compiler at contract v1.14 with the v1.15.0 library; A refuses every one.

| Input | v1.15.0 accepts | A v1.14.9 node dry run | B14's compiler |
|---|---|---|---|
| `wide-tmpfs` | the user volume type `tmpfs` | refused | passes |
| `wide-external-nfs` | the filesystem type `nfs` | refused | refused (`contract-decode`, the `mount.nfs` key) |
| `wide-grow` | `provisioning.grow` on a whole-disk user volume | refused | passes |
| `wide-selector-system-disk`, `-boot-disk` | the volume selector names `system_disk` and `boot_disk` | refused | passes |
| `wide-selector-device-mapper`, `-kind`, `-uuid` | the disk fields `device_mapper_name`, `_kind` and `_uuid` in a selector | refused | passes |
| `wide-selector-link-vxlan`, `-mac-vlan` | the link fields `vxlan` and `mac_vlan` in a selector | refused | passes |
| `wide-container-uid` | a container's `runAs.uid` above 2147483647 | refused | passes |
| `wide-allowed-role`, `-v1alpha1` | the role `os:content-library:reader` in the `allowedRoles` of `KubeTalosAPIAccessConfig` and of `machine.features.kubernetesTalosAPIAccess`, on a control plane; `:writer` is new in the same set and was not tried | refused | passes |

The two selector fields are not in the function list: they are new fields of the protobuf messages a
selector reads (`DiskSpec` gains `device_mapper_kind`, `_name` and `_uuid`; `LinkStatusSpec` gains
`mac_vlan` and `vxlan`). A comparison of those messages found them after the function list had
missed them.

### 3.6 The same two layers, merged by each library

Bronzeward composes a base and its fragments with the library's patcher (`configpatcher.Apply`,
`internal/compile/compile.go`), so how two layers combine is the library's. The merge function and
the patcher are the same in both modules. What a key does comes from its type, its `merge` tag and
its type's `Merge` method. `run/mergerules` walks every registered kind of both modules in the order
the merge function decides these: of the 928 keys both know, 9 have another rule
([`evidence/merge-rules.txt`](../../../experiments/talos-115-release/evidence/merge-rules.txt)). It
also compares the `Merge` methods' bodies: of the methods both modules have, the two of the size
types were rewritten to copy their value, with the same written result. Two of the 9 keys, a container's
`runAs.uid` and `runAs.gid`, changed their integer type and still merge the same way.
The other seven give another result, measured by patching two layers with each minor's `talosctl`
(`run/merges`, [`evidence/merges.txt`](../../../experiments/talos-115-release/evidence/merges.txt)):

| Key | Both layers set it | v1.14.9 keeps | v1.15.0 keeps |
|---|---|---|---|
| `ContainerConfig` `args`, `entrypoint` | any two lists | both, the second appended | the second |
| `provisioning.maxSize` of `VolumeConfig`, `UserVolumeConfig`, `RawVolumeConfig`, `SwapVolumeConfig`, `LVMLogicalVolumeConfig` | a byte size, then a percentage | the byte size | the percentage |

With a percentage first, or two byte sizes, both libraries keep the same value. `run/merges`
validates both results with v1.14.9's `talosctl`, and both pass. Neither pair went through
Bronzeward's compiler or to a node, so publication and a node's verdict on them are not measured.

## 4. Live nodes

`run/live` makes a disposable cluster of one control plane and one worker in Docker for each node
version, reads the worker's configuration, compiles it with a label fragment and the cases of §3,
and sends the results to that node. Its log is
[`evidence/live.txt`](../../../experiments/talos-115-release/evidence/live.txt). Both planted
foreign addresses were refused before any send, and each node accepted its own unchanged
configuration and refused one with a planted bad machine type.

### 4.1 The v1.14.9 node

"Equal" below is equal under the product's configuration digest, which normalizes trailing
newlines (`internal/talos/digest.go`).

| Sent | Result |
|---|---|
| A's label compile, applied, then read back | equal |
| B14's compile of the same input, against what A applied | different bytes, **the same content** (`compile.SameContent`): the comparison of [choice §16.47](../../spec/compilation.md#16-choices-for-owner-review) holds across the library move |
| B14's label compile: dry run, apply, read back, drift read after 60 s | accepted; equal each time; a planted change is reported |
| 14 new document kinds, 15 cases of new keys in existing kinds, and the `nfs` mount, from B15 under contract v1.15 | the node refuses all of them (`not registered`, `unknown keys found during decoding`, `does not belong to FilesystemType values`); B14 under contract v1.14 had refused each at compile |
| `volumeType: tmpfs`, from B14 under contract v1.14 | **the node refuses it** (`unsupported volume type "tmpfs"`) after it passed B14's compile and decode check |
| `filesystemType: virtiofs`, `volumeType: directory`, from B14 | accepted |
| The signer's Talos API certificate, for a first key from the machine configuration and from a `talosconfig` | accepted; the same key with another cluster ID is refused |

The dry runs left the node's configuration unchanged.

### 4.2 The v1.15.0 node

| Sent | Result |
|---|---|
| B15's label compile under contract v1.15: dry run, apply, read back, drift read after 60 s | accepted; equal each time; a planted change is reported |
| The same 14 new kinds, 15 cases of new keys, both `filesystemType` values and both `volumeType` values from B15 | all accepted |
| B15's compile with no kubelet image set | accepted. No Kubernetes version was sent, and which image the node runs for it was not observed |
| The signer's certificate from the ECDSA authority of this cluster, for both kinds of first key | accepted; another cluster ID is refused |
| B14 compiling this node's configuration under contract v1.14 | refused (`contract-decode`): a v1.15 node's own documents are not v1.14 ones, so the contract must follow the node's minor ([compilation §10.2](../../spec/compilation.md#102-pinning-and-refusals)) |

Two new kinds are for control plane machines only (`EtcdMemberConfig`,
`KubeAuthenticationWebhookConfig`), and two new keys sit in such a kind (`KubeFlannelCNIConfig`);
the compiler refused these four on the worker, so no node saw them. Offline, a case that adds
`EtcdCAConfig` or `EtcdMemberConfig` to a v1.14 configuration is refused, because that still sets
`.cluster.etcd` (`etcd config is already set`). The passing control is the v1.15.0 library's own
control plane configuration, which holds both kinds: it compiles under contract v1.15 with a label
fragment (case `etcd-v115-generated`). No node received that compile.

One case compiles for v1.15 and is still refused by Bronzeward: with a
`VirtualMachineProfileConfig` document the node accepts the output, and the compiler refuses the
Kubernetes version (`the kubelet image cannot be shown`). That document has a top-level key
`machine` holding a string, and the image check reads `machine` of every document other than
`KubeletConfig` as the v1alpha1 mapping (`internal/compile/renderer.go`, `shownImage`).

## 5. Tests under the v1.15.0 library

Build B14, run as cluster jobs with a database and a secrets server
([`evidence/tests-b14.txt`](../../../experiments/talos-115-release/evidence/tests-b14.txt)). It
builds and passes `go vet`. Run first with the tests' inputs as committed, then `internal/api`,
`internal/clitest` and `internal/ingest` again with `patches/tests-name-v114.patch`, which makes the
tests' own configurations name contract v1.14 and Kubernetes 1.37.1 instead of taking the library's
defaults.

**Most failures come from the tests' inputs, not from the product.** The library's default
configuration now has the v1.15 layout, which the v1.14 decode check refuses.

| Package | Inputs as committed | Inputs named |
|---|---|---|
| `internal/api` | 67 tests fail | 1 fails: the certificate span below |
| `internal/clitest` | 17 tests fail, publications refused (`contract-decode`) | 3 fail: the expected transcripts say `machinery v1.14.`, the run prints `v1.15.` |
| `internal/ingest` | 1 fails: hard-coded document positions | passes |

What stays with named inputs, or does not depend on them:

| Failing tests in | Cause |
|---|---|
| `internal/talos/signer`, `internal/api` | A certificate starts 360 s before it is signed, as the [beta measurement](20261126-talos-115-beta-first-tests.md) found without reading the cause. The cause: `secrets.NewAdminCertificateAndKey` now starts a certificate one minute early itself, on top of Bronzeward's 300 s; [persistence and API §3.4](../../spec/persistence-api.md) says 300 s. The end is unchanged. |
| `internal/compile` | The rendered files and the encoder's output differ by quoting (§3.2). The library's default Kubernetes version is refused (§3.2). |
| `internal/talos` | Four new node API services are not in the list of methods: content library, hypervisor, storage pool, storage. |
| `internal/compile/secretgen` | Two new kinds redact and are not read; the test expects a v1.15 web schema asset. |
| `internal/compile/decodegen` | Two registrations name their version by a constant that the test cannot resolve. The generated decode data is complete. |

Every other package passes.

## 6. Decision

**All four criteria, (a) to (d), are met, and one renderer is kept against them.** One build holds
the newest supported library and is told the cluster's contract. It carries two things generated
per contract from the older minor's module: the table of values a schema allows (§6.4) and the list
of keys whose two layers the newer library merges differently (§6.5)
([choice §16.54](../../spec/compilation.md#16-choices-for-owner-review)). No hand-written list of
refusals and no copy of the older validator.

### 6.1 The criteria

| Criterion (§1) | Found |
|---|---|
| (a) v1.14 output differs in content | **met**: `ContainerConfig` `args` and `entrypoint`, and `provisioning.maxSize` of five volume kinds, set in two layers (§3.6). Single documents differ in quoting only, which the content comparison of choice §16.47 reads as equal |
| (b) a v1.14.9 node refuses output that passed the decode check | **met**: `tmpfs` (closed by the value table), and the inputs under (c) |
| (c) v1.15.0 accepts for v1.14 what the node refuses, and no generated table expresses it | **met**: `provisioning.grow` on a whole-disk user volume, a condition in hand-written validation with no data to generate a table from; and, outside the planned table of §6.4, the selector names `system_disk` and `boot_disk`, the selector fields `disk.device_mapper_*`, `link.mac_vlan` and `link.vxlan`, the two content-library roles (`:writer` not tried) and the container ID range |
| (d) v1.15.0 refuses for v1.14 an input that v1.14.9 and the node accept | **met**: the 14 inputs of §3.5, each accepted by v1.14.9's validator and by a dry run of the node |

For (b) and (c), the two halves were measured apart: Bronzeward's compiler with the v1.15.0 library
passes each of these inputs (§3.5), and a v1.14.9 node's dry run refuses the same input added to
its own configuration (`evidence/verdicts-live.txt`). Only the `tmpfs` output of the compiler
itself was sent to a node (§4.1). `nfs` is not among them: the decode check refuses its mount key.

All but `grow` could be generated from the v1.14.9 module, with work this report does not plan:
the selector names and fields from its selector environments and protobuf messages, if each
selector is also parsed; the roles from its role set; and the range from its `int32` types. The
planned table holds only the values a published schema names, so they stay uncovered and the node
refuses them. The range is a `runAs.uid` above 2147483647 and up to 4294967294, the highest
v1.15.0 takes. A `uid` was measured; `gid` follows from the same code
(`config/types/container/runas.go`).

**Why one renderer anyway.** A renderer per minor needs two versions of one Go module, so two
programs with secret values passing between them, which brings the plaintext boundary back
([compilation §10.1](../../spec/compilation.md#101-selection-the-go-machinery-in-process)). And
what is known to differ is refused, at publication or by the node, so that nothing known changes
silently. v1.14.9 returns from its decoding and validation checks before it changes its
configuration (`ApplyConfiguration` in
`internal/app/machined/internal/server/v1alpha1/v1alpha1_server.go`, read in the Talos source at
tag v1.14.9).

**An unknown merge difference**, one the comparison of §3.6 missed or a later release adds, gives
another content in the next release compiled from unchanged fragments, and nothing refuses it. The
plan shows it before approval only where the redacted texts differ, as a line of the diff from the
Applied release (`planDiffFrom` in `internal/api/plans.go`). Two values behind the same redaction
token compare equal, so the diff can be empty while the content changes
([compilation §6](../../spec/compilation.md#6-resolution-order-and-composition)). The diff does not
say that the library caused a line, and there is none where the diff is withheld: no redacted form,
a machine pending convergence, two sides that cannot be paired, or a hidden base
([persistence and API](../../spec/persistence-api.md), the plan's `evidence`). An adoption plan has
no diff.

### 6.2 What it costs

**One refused machine stops the whole release of its cluster**: a release covers every machine of
the cluster that has an import base, and the first compile refusal ends it
(`internal/api/pipeline_build.go`). Each cost below that refuses at publication is therefore the
cluster's, not one machine's. That is why the check of all existing configurations comes before the
library move.

**(d), inputs that can no longer be published.** A v1.14 cluster whose configuration holds one of
the 14 inputs of §3.5 can publish nothing until the input is repaired, although its node takes it.
They are accepted by v1.14.9 and refused by the v1.15.0 library; this report does not call them
defective. One of them, `tight-kubelet-reserved-root`, is refused only for a machine whose mode is
not `container`: publication judges each machine in its own mode
(`internal/api/pipeline_build.go`), and so must the check of (a). The package that moves the
library has these conditions:

- (a) before the move, every onboarded configuration of an installation can be checked against the
  new library and the merge list, and the refused ones are named with cluster, machine and rule;
- (b) the refusal at publication names the document and the rule, not only the library's sentence,
  where that sentence lacks them;
- (c) the release notes of that version list these inputs.

**(a), compositions that are refused.** For a v1.14 cluster, two layers that set one of the seven
keys of §3.6 with different results are refused (§6.5); such a cluster publishes today.

One more case is Bronzeward's own: with no kubelet image set, the library's default Kubernetes
version is 1.38.0, outside v1.14's window, and publication refuses. §7.1 closes it.

**(c), inputs that fail late.** `grow`, `system_disk`, `boot_disk`, the two selector field groups
(`disk.device_mapper_*`; `link.mac_vlan` and `link.vxlan`), the content-library role tried and the
container ID range pass publication for a v1.14 cluster and are refused at the apply (§6.6).

### 6.3 What was not chosen, with its numbers

**A renderer per minor:** above.

**The v1.14.9 validator copied into the same program**
([`evidence/copy-validator.txt`](../../../experiments/talos-115-release/evidence/copy-validator.txt)):

- It starts only with `api/`, the protobuf files and `resources/*` shared with v1.15.0; copied,
  each panics at start as registered twice.
- What is copied: 54 packages, 307 Go files, 59,591 lines, 304 files under the MPL-2.0 header,
  and a second requirement only v1.14.9 has (`github.com/google/cel-go v0.31.0`).
- The program grows from 48.7 MB to 56.4 MB.
- It accepts all 14 inputs of (d), and refuses `tmpfs`, `nfs`, `grow`, `system_disk`,
  `boot_disk`, the content-library role and the container ID.
- **It misses all five selector fields** (`disk.device_mapper_*`, `link.mac_vlan`, `link.vxlan`),
  which v1.14.9 refuses: a selector's field names come from the protobuf messages, which stay
  v1.15.0's.

It judges documents, so it does not close (a).

**A hand-written list of refusals:** the comparison of functions that was meant to find every
difference itself missed those two selector field groups (§3.5), and a list gives no sign of the
next minor's.

### 6.4 The value table

The two schemas and the two sets of value names, compared in every place both minors have, add four
values and remove none: `nfs`, `tmpfs`, `lldp` and `degraded`. Two of them, `nfs` and `tmpfs`, are
in the configuration schema. The table refuses, for a contract, the values a newer minor adds: it
is not a list of everything allowed, which would refuse values the node takes and the schema does
not list (`machine.type: init`). It is generated per contract from the minors' published schemas
and frozen like the decode data. It does not cover a value that only hand-written validation accepts
or refuses; the package that builds it has to show that no committed case is refused.

### 6.5 The merge list

- It is measured, not read from tags: for each key both minors know, a value is set and then
  another in a second layer, through each minor's own module, for every pair of the forms the key
  takes (bytes and a percentage for a size). The keys whose results differ make the list, per
  contract. §3.6 is today's list, from a walk of the types and pairs for its seven keys; the
  generator is the move package's.
- Publication refuses a composition only where two layers really set such a key and the two
  libraries' results differ: bytes over bytes stays allowed. The refusal names the machine, the
  document, the key and the layers, and no value, and says to set it in one layer.
- It holds for a v1.14 target only. It goes when the cluster's contract moves to v1.15.

### 6.6 What a refused apply looks like

Read from the code and from the node's dry-run messages; no apply of such a configuration through
Bronzeward was run. With the library at v1.15.0 and no check, a v1.14 cluster's publication and
approval succeed. Bronzeward has no dry run, so the node first sees the configuration at the apply,
and refuses it. Bronzeward classes that refusal `invalid-argument`, not `rejected`, so the
operation becomes `unresolved` (`internal/api/outcome.go`). Where a later observation shows that a
retry is safe, it is retried under its bound; it is `failed` only once a completion observation
contradicts the postconditions, and without such an observation it stays `unresolved`
(`internal/api/settle.go`,
[execution and recovery §5.1](../../spec/execution-recovery.md#51-evidence-per-outcome)). Why the
refusal is not `rejected` is
[ginsys/bronzeward#1653](https://github.com/ginsys/bronzeward/issues/1653);
the first words of every refusal the nodes gave are in
[`evidence/refusal-shapes.txt`](../../../experiments/talos-115-release/evidence/refusal-shapes.txt).

## 7. What the later packages have to do

### 7.1 Move the library to v1.15.0, v1.14 the only contract

The list holds what this measurement found. It is not complete; the package's own plan reads the
code again.

1. The module, and the two test-only calls of `patches/talostest-and-ca.patch`. `secretgen`'s test
   expects a list and an addendum for every production schema, and the web console's form registry
   must match them: give that test the module's schema as its input. A v1.15 asset cannot be
   committed yet, since `internal/compile/webschema_test.go` refuses an asset for a contract that
   is not listed.
2. The value table of §6.4 and the merge list of §6.5 with its refusal, **in the same change as the
   module, never after it**: without the first a person approves a release that no v1.14 machine
   can take, and without the second a release changes content with nobody refusing it.
3. Conditions (a), (b) and (c) of §6.2.
4. **A secrets matter, in the same change as the module, with its own test.** The newer library
   treats the file names of a secret `InlineDataVolumeConfig` as secret (its `Redact`), and
   Bronzeward compares scalar values, not mapping keys (`scalarLeaves` in
   `internal/ingest/identify.go`). Handle or refuse those names before a draft with such a volume
   can be saved. The control is a volume with `secret: true`.
5. A default Kubernetes version per contract. Where no kubelet image is set, the compiler judges and
   records the contract's default on both sides of its comparison (`renderer.go` compares the image
   it shows with the one composed). The artifact stays without an image, so the node's own patch
   release picks it, as today: a v1.14.0 or v1.14.1 node takes 1.37.0 where the release records
   v1.14.9's 1.37.1.
6. The tests that build a configuration name the contract and the Kubernetes version
   (`patches/tests-name-v114.patch` lists them).
7. The expected files of the rendered-configuration test (quoting only), the command-line
   transcripts that print the library's version, and the three follow-ups on
   `internal/compile/rendered_test.go` recorded on
   [ginsys/bronzeward#1212](https://github.com/ginsys/bronzeward/issues/1212). The encoder's v4.0.0
   fixtures already hold the new quoting.
8. The signer's certificate start time (§5).
9. The four new node API services in the list of methods, the two new redacting kinds in the
   secret-field generator, and the decode-data test's reading of a registration that names its
   version by a constant (§5).
10. The composition gate (`experiments/c10-machinery-gate`), not run here.
11. A saved draft is still not checked against the contract
    ([compilation §10.2](../../spec/compilation.md#102-pinning-and-refusals)): with the newer
    library a draft holding a v1.15 document or `tmpfs` saves, and is refused only at publication.
    Decide whether that is enough.

### 7.2 Add the v1.15 contract

The list holds what this measurement found. It is not complete; the package's own plan reads the
code again.

1. The entry in the list: Kubernetes 1.33 to 1.38, default 1.38.0. The tests that expect v1.15 to
   be refused (`internal/contract/contract_test.go`, `internal/compile/renderer_test.go`,
   `internal/api/inventory_test.go`) take another minor as their refused case, and v1.15 gets
   passing cases.
2. Its decode data, value table, rendered cases and live evidence (§4.2 is this measurement's, not
   the gate's), with a composition that holds `EtcdCAConfig` and `EtcdMemberConfig`.
3. `shownImage` reads `machine.kubelet.image` from the v1alpha1 document only, so that a
   `VirtualMachineProfileConfig` can be published (§4.2).
4. The web console's schema and secret-field files, their two registrations
   (`web/src/talos-schema.ts`, `web/src/talos-secret-fields.ts`) and the default version of the
   new-fragment form. The new secret fields are inline data volume
   files, the etcd CA key, cloud-init user data, two webhook kubeconfigs, credential provider
   files and a BGP password; the hand-kept addendum of free-text fields needs the same review for
   the new kinds.
5. The etcd CA moves out of v1alpha1 into `EtcdCAConfig`. No change to the reader of a first key was
   found to be needed: the v1.15.0 control plane's configuration holds that document, v1.15.0's
   secrets bundle reads the CA from it, and the first key extracted from that configuration was
   complete (`secretsSetMissing=[]` in [`evidence/live.txt`](../../../experiments/talos-115-release/evidence/live.txt)).
   That shows the key is present, not that its bytes are right; the package needs a test of this
   path.
6. A cluster whose contract moves from v1.14 to v1.15 gets another content from unchanged
   fragments where two layers set a key of §3.6 and the two libraries' results differ (§6.5): a
   percentage first, or two byte sizes, keeps its content. Name those machines before the contract
   changes, and drop the refusal of §6.5 for v1.15.
7. **The new default version can stop a publication.** A cluster where one machine sets the kubelet
   image to 1.37.1 and another sets none publishes under v1.14. Under v1.15 the unset image records
   1.38.0, and the release is refused: "Publication refused: the covered machines' configurations
   name different Kubernetes versions." (`internal/api/pipeline_build.go`). The check before a
   cluster's contract changes names such clusters and machines, and a regression test holds the
   case. The same check names a machine on Kubernetes 1.32, which the v1.14 window takes and the
   v1.15 window does not (the minimum rises from 1.32 to 1.33).

## 8. Limits

- The node verdicts are dry runs and applies on Docker containers, with one control plane (and one
  worker in the first lab). No reboot-mode apply, no upgrade of a node and no JSON6902 patch. A
  dry run shows that the node takes a configuration, not that it acts on it.
- The merge list (§3.6) is of keys both modules know, by their rule. Its walk follows the merge
  function's cases by hand, and only the seven keys it names were patched in two layers: a byte
  size then a percentage on all five sizes, a percentage first and two byte sizes on one of them,
  and one pair of lists for the two container keys.
- The list of differences is of functions and protobuf messages. A difference in a data table or a
  regular expression that no listed function changed with could be missing, and so could a
  difference this reading classed wrongly.
- "Retried, then `failed`" is read from the code, not run.
- The composition gate (`experiments/c10-machinery-gate`), which compares `talosctl`'s patching with
  the in-process patcher, was not run again. It belongs to the package that moves the library.
