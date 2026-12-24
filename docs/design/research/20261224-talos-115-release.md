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
| `internal/clitest` | 17 tests fail, publications refused (`contract-decode`) | 3 fail: the transcripts print `machinery v1.14` |
| `internal/ingest` | 1 fails: hard-coded document positions | passes |

What stays with named inputs, or does not depend on them:

| Failing tests in | Cause |
|---|---|
| `internal/talos/signer`, `internal/api` | **New against the beta.** `secrets.NewAdminCertificateAndKey` now starts a certificate one minute early itself. On top of Bronzeward's 300 s, a certificate starts 6 minutes before it is signed; [persistence and API §3.4](../../spec/persistence-api.md) says 300 s. The end is unchanged. |
| `internal/compile` | The rendered files and the encoder's fixtures differ by quoting (§3.2). With no kubelet image set the Kubernetes version is refused (§3.2). |
| `internal/talos` | Four new node API services are not in the list of methods: content library, hypervisor, storage pool, storage. |
| `internal/compile/secretgen` | Two new kinds redact and are not read; the test expects a v1.15 web schema asset. |
| `internal/compile/decodegen` | Two registrations name their version by a constant that the test cannot resolve. The generated decode data is complete. |

Every other package passes.

## 6. Decision

**One renderer serves every supported minor:** one build with the newest supported library, told
the cluster's contract ([choice §16.54](../../spec/compilation.md#16-choices-for-owner-review)).

| Criterion | Found | Closed inside the one build by |
|---|---|---|
| (a) v1.14 output differs in content | not found: two compositions differ in quoting only | the content comparison of choice §16.47, which exists |
| (b), (c) output the node refuses passes the checks | one value: `volumeType: tmpfs` | a table of allowed values per contract, generated from that minor's module |
| (d) an input refused that A and the node accept | one: no kubelet image set, and the library's default Kubernetes version is outside v1.14's window | a default Kubernetes version held with the contract's window |

None needs a second renderer. The alternative, a renderer per minor, needs two versions of one Go
module, so two binaries with secret values passing between them
([compilation §10.1](../../spec/compilation.md#101-selection-the-go-machinery-in-process)); nothing
measured asks for it.

### 6.1 The value check

The two schemas and the two sets of value names, compared in every place both minors have, add four
values and remove none: `nfs`, `tmpfs`, `lldp` and `degraded`. Two of them, `nfs` and `tmpfs`, are
in the configuration schema. `nfs` cannot be used under v1.14 anyway: its mount key is refused by
the decode check, and the value without the key by validation. `tmpfs` alone passes.

A check for that one value would close today's gap. **A generated table is recommended instead**:
the next minor brings its own values, and a hand-written check gives no sign of them. The table is
generated per contract from the minor's published schema, frozen like the decode data; v1.14's
schema already lists `directory`, `disk` and `partition` for `volumeType`. It does not cover a
value that only hand-written validation accepts or refuses. A schema list that leaves out a value
the node takes would refuse it, which fails closed; the package that builds the table has to show
that no committed case is refused.

### 6.2 What a `tmpfs` value would do without the check

It cannot happen today: the v1.14.9 library refuses the value when composing, so nothing is
published. With the library at v1.15.0 and no check, a v1.14 cluster's publication and approval
succeed. Bronzeward has no dry run, so the node first sees the configuration at the apply, and
refuses it. Bronzeward counts a refusal as `rejected` only where the node's message starts as an
error of the `v1alpha1.Config` document (`internal/talos/apply.go`, `validationShape`); this one
names a `UserVolumeConfig`, so it is classed `invalid-argument`, the node's message is withheld,
and the operation is `unresolved` until a completion observation shows that the node did not change
([execution and recovery §5.1](../../spec/execution-recovery.md#51-evidence-per-outcome)).
This is read from the code and from the node's dry-run message; no apply of it through Bronzeward
was run.

The narrow match is deliberate, on the safe side, and no change to it is proposed. A refusal that
names a document other than `v1alpha1.Config` ending `unresolved` until an observation is known
behaviour (read from the code, not run), which the library move must not make more common.

## 7. What the later packages have to do

### 7.1 Move the library to v1.15.0, v1.14 the only contract

1. The module, and the two test-only calls of `patches/talostest-and-ca.patch`.
2. The value check of §6.1, **in the same change as the module, never after it**: without it a
   person approves a release that no v1.14 machine can take.
3. A default Kubernetes version per contract, used where no kubelet image is set.
4. The tests that build a configuration name the contract and the Kubernetes version
   (`patches/tests-name-v114.patch` lists them).
5. The expected files of the rendered-configuration test and the encoder's v4.0.0 fixtures
   (quoting only), the command-line transcripts that print the library's version, and the three
   follow-ups on `internal/compile/rendered_test.go` recorded on
   [ginsys/bronzeward#1212](https://github.com/ginsys/bronzeward/issues/1212).
6. The signer's certificate start time (§5).
7. The four new node API services in the list of methods, the two new redacting kinds in the
   secret-field generator, the web schema asset the generator's test reads, and the decode-data
   test's reading of a registration that names its version by a constant (§5).
8. The composition gate (`experiments/c10-machinery-gate`), not run here.
9. A saved draft is still not checked against the contract
   ([compilation §10.2](../../spec/compilation.md#102-pinning-and-refusals)): with the newer
   library a draft holding a v1.15 document or `tmpfs` saves, and is refused only at publication.
   Decide whether that is enough.

### 7.2 Add the v1.15 contract

1. The entry in the list: Kubernetes 1.33 to 1.38, default 1.38.0.
2. Its decode data, value table, rendered cases and live evidence (§4.2 is this measurement's, not
   the gate's).
3. `shownImage` reads `machine.kubelet.image` from the v1alpha1 document only, so that a
   `VirtualMachineProfileConfig` can be published (§4.2).
4. The web console's schema and secret-field files. The new secret fields are inline data volume
   files, the etcd CA key, cloud-init user data, two webhook kubeconfigs, credential provider
   files and a BGP password; the hand-kept addendum of free-text fields needs the same review for
   the new kinds.
5. The etcd CA moves out of v1alpha1 into `EtcdCAConfig`. Whether anything reads it from the old
   place was not examined.

## 8. Limits

- The composition gate (`experiments/c10-machinery-gate`), which compares `talosctl`'s patching with
  the in-process patcher, was not run again. It belongs to the package that moves the library.
- The live nodes are containers, with one control plane and one worker. No reboot-mode apply, no
  upgrade of a node and no JSON6902 patch.
- A new value was looked for in the schema's and the value names' lists only. A changed default,
  meaning or validation rule of an existing field is seen only where a case here composes it.
