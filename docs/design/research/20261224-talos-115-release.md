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

`run/build <a|b14|b15> <directory>` makes each one; `run/probe <directory>` runs every offline
measurement and prints [`evidence/probe.txt`](../../../experiments/talos-115-release/evidence/probe.txt).
Digests in it differ between runs, because the inputs are generated with fresh keys; build A run
twice over the same inputs compares equal.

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
| Every new kind and key of v1.15 | refused when saved (`schema-unloadable`) | accepted when saved, refused at publication (`contract-decode`, or the library's validation) |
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
  keys: the v1.14 data refuses all of them and the v1.15 data accepts all of them.
- Two new values in existing places of the configuration schema: `volumeType: tmpfs` and
  `filesystemType: nfs`. The decode check reads keys and not values
  ([compilation §10.2](../../spec/compilation.md#102-pinning-and-refusals)), so the check alone does
  not refuse them for v1.14.
- Secret fields of the web console's generated list
  ([`evidence/web-secret-fields.txt`](../../../experiments/talos-115-release/evidence/web-secret-fields.txt)):
  inline data volume files, the etcd CA key, a virtual machine's cloud-init user data, the
  kubeconfig of the authentication webhook and of the authorizer, credential provider files, and a
  BGP neighbor's password.

### 3.4 The cluster's Talos API authority

The v1.15 contract makes this authority ECDSA where v1.14 made it Ed25519. Build B14's signer takes
a secrets bundle of either contract as a first key and signs a certificate that verifies against
the authority (`signer` lines in `evidence/probe.txt`). §4 has the try at a node.

## 4. Live nodes

`run/live` makes a disposable cluster of one control plane and one worker in Docker for each node
version, reads the worker's configuration, compiles it with a label fragment and the cases of §3,
and sends the results to that node. Its log is
[`evidence/live.txt`](../../../experiments/talos-115-release/evidence/live.txt). Both planted
foreign addresses were refused before any send, and each node accepted its own unchanged
configuration and refused one with a planted bad machine type.

### 4.1 The v1.14.9 node

| Sent | Result |
|---|---|
| A's label compile, applied, then read back | the same bytes |
| B14's compile of the same input, against what A applied | different bytes, **the same content** (`compile.SameContent`): the comparison of [choice §16.47](../../spec/compilation.md#16-choices-for-owner-review) holds across the library move |
| B14's label compile: dry run, apply, read back, drift read after 60 s | accepted; the same bytes each time; a planted change is reported |
| 14 new document kinds, 15 new keys in existing kinds, and the `nfs` mount, from B15 under contract v1.15 | the node refuses all of them (`not registered`, `unknown keys found during decoding`, `does not belong to FilesystemType values`); B14 under contract v1.14 had refused each at compile |
| `volumeType: tmpfs`, from B14 under contract v1.14 | **the node refuses it** (`unsupported volume type "tmpfs"`) after it passed B14's compile and decode check |
| `filesystemType: virtiofs`, `volumeType: directory`, from B14 | accepted |
| The signer's Talos API certificate, for a first key from the machine configuration and from a `talosconfig` | accepted; the same key with another cluster ID is refused |

The dry runs left the node's configuration unchanged.

### 4.2 The v1.15.0 node

| Sent | Result |
|---|---|
| B15's label compile under contract v1.15: dry run, apply, read back, drift read after 60 s | accepted; the same bytes each time; a planted change is reported |
| The same 14 new kinds, 15 new keys, both `filesystemType` values and both `volumeType` values from B15, and the default Kubernetes version 1.38.0 | all accepted |
| The signer's certificate from the ECDSA authority of this cluster, for both kinds of first key | accepted; another cluster ID is refused |
| B14 compiling this node's configuration under contract v1.14 | refused (`contract-decode`): a v1.15 node's own documents are not v1.14 ones, so the contract must follow the node's minor ([compilation §10.2](../../spec/compilation.md#102-pinning-and-refusals)) |

Two new kinds are for control plane machines only (`EtcdMemberConfig`,
`KubeAuthenticationWebhookConfig`), and two new keys sit in such a kind (`KubeFlannelCNIConfig`);
the compiler refused these four on the worker, so no node saw them. `EtcdCAConfig` was compiled
offline only.

One case compiles for v1.15 and is still refused by Bronzeward: with a
`VirtualMachineProfileConfig` document the node accepts the output, and the compiler refuses the
Kubernetes version (`the kubelet image cannot be shown`). That document has a top-level key
`machine` holding a string, and the image check reads `machine` of every document other than
`KubeletConfig` as the v1alpha1 mapping (`internal/compile/renderer.go`, `shownImage`).

## 5. Tests under the v1.15.0 library

PENDING: cluster jobs.

## 6. Decision

PENDING.

## 7. What the later packages have to do

PENDING.

## 8. Limits

- The composition gate (`experiments/c10-machinery-gate`), which compares `talosctl`'s patching with
  the in-process patcher, was not run again. It belongs to the package that moves the library.
- The live nodes are containers, with one control plane and one worker. No reboot-mode apply, no
  upgrade of a node and no JSON6902 patch.
- A new value was looked for in the schema's and the value names' lists only. A changed default,
  meaning or validation rule of an existing field is seen only where a case here composes it.
