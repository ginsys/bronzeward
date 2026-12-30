# A cluster on Talos v1.15: tests and a run on disposable nodes

| | |
|---|---|
| **Date** | 30 December 2026 |
| **Work item** | [Support Talos v1.15](https://github.com/ginsys/bronzeward/issues/1212) |
| **Contract** | [configuration editing](../../spec/configuration-editing.md), [compilation §10](../../spec/compilation.md#10-renderer-selection-and-compatibility-limits) |
| **Decision enabled** | Whether a person can add a cluster on Talos v1.15 and manage its configuration. |

The [release report](20261224-talos-115-release.md) measured what Talos v1.15.0 changes. This one
records the checks of the change that takes v1.15 as a cluster's contract.

## 1. Checks in the repository

| What | Test |
|---|---|
| The list holds v1.14 and v1.15, with their Kubernetes windows and defaults | `TestSupportedHoldsV114AndV115`, `TestContracts`, `TestContractDefaultKubernetes`, `TestKubernetesVersionV115` |
| Each supported contract has its decode data | `TestDecodeDataCoversTheSupportedContracts` |
| v1.15 renders its cases; the v1.14 rendered files are unchanged | `TestRendered` |
| The generated v1.15 list of secret values names its credentials | `TestV115ListNamesItsCredentials` |
| A new shared fragment preselects a version only where there is one answer | the cases of `library-fragment.test.ts` with two versions |

The generated files for v1.14 are byte for byte the same as before the change.

## 2. The run on disposable nodes

Talos v1.15.0 (`ghcr.io/siderolabs/talos:v1.15.0@sha256:07e884678628418eb209d0345b7163bc71613cfc174ee3efd0fa36ba3608373d`)
with `talosctl` v1.15.0 and Kubernetes v1.38.0, one control plane and one worker in Docker, in the
repository fixture. The fixture's version pins were changed in a throwaway copy only; CI stays on
v1.14.7. The server was built at the commit under review. All keys were made for the run.

| Step | Observed |
|---|---|
| Add the cluster and import both machines by the command line | Both machines imported; the cluster shows contract v1.15 |
| Review the control plane's configuration | No private key in the text; the etcd CA key of `EtcdCAConfig` shows as a secret reference |
| Compare the stored etcd CA key with the node's, by SHA-256 | Equal, in the cluster's secrets set and in the import's reference |
| Save a v1.15 shared fragment with a `WorkloadResourceConfig`, adopt it, publish | Release published; both machines validated |
| Adopt the worker, then apply the release in no-reboot mode | Completed; boot ID unchanged; the kubelet's system reservation is the fragment's 256 MiB |
| Change the reservation with `talosctl`, with a 15 s drift interval | No open drift before the change; a drift record after it |
| Supply another cluster's secrets bundle as first key | Refused (503); nothing stored |

A separate disposable worker on v1.15.0 ran `kubelet:v1.37.1` as its configuration named. After an
applied configuration that named no kubelet image, it ran `kubelet:v1.38.0`, the default
Bronzeward gives a v1.15 cluster.

## 3. Limits

- One control plane and one worker in containers: no disk, install or reboot behaviour was measured.
- Every apply was in no-reboot mode.
- The run does not change an existing cluster from v1.14 to v1.15 and does not upgrade a node.
  Both stay open in [ginsys/bronzeward#1212](https://github.com/ginsys/bronzeward/issues/1212).
- `InlineDataVolumeConfig` stays refused.
