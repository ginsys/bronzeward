# Do Talos v1.15 nodes with v1.14 configuration take Bronzeward's output?

Measured on 1 January 2027 for [the move of a cluster to v1.15](../talos-version-move.md)
([ginsys/bronzeward#1212](https://github.com/ginsys/bronzeward/issues/1212)). **Yes**, on a control plane
and a worker in containers, for the v1.14 output and for the v1.15 output of the same input.

## What was pinned

- Node image: Talos v1.15.0, and `talosctl` v1.14.9 and v1.15.0, all by digest in
  [`versions.env`](../../../experiments/talos-115-release/versions.env), which also sets the Kubernetes
  version (v1.36.2).
- Bronzeward's Talos reader, applier and compiler: the code of commit `945755d0a`.
- `talosctl` v1.14.9 created the cluster, so the nodes ran v1.15.0 with configuration of the v1.14
  layout (the control plane's had no `EtcdCAConfig` document).

## Input

Synthetic. Each node's own generated configuration was the import base. One fragment added one node
label, `node.example.test/probe: synthetic-one`; the value `synthetic-two` served as the planted change.

## How to repeat it

It needs Docker on the same machine (the probe dials the containers' addresses), the repository's Go
toolchain, the two `talosctl` binaries and a free `10.57.0.0/24`.
From the root of the repository:

```sh
work=$(mktemp -d)
TALOSCTL_14=/path/to/talosctl-v1.14.9 TALOSCTL_15=/path/to/talosctl-v1.15.0 \
  mise exec -- experiments/talos-115-v114-config/run "$work"
```

The [script](../../../experiments/talos-115-v114-config/run) takes Bronzeward's code and the version pins
from commit `945755d0a`, whatever is checked out. It checks both binaries against their pins,
creates the cluster, runs the
[probe](../../../experiments/talos-115-v114-config/probe/node_probe_test.go.in) and destroys the cluster.
It fails when the two outputs differ, and a control shows that two different outputs are reported. Every apply is in `no-reboot` mode, after a dry run of the same bytes. The work
directory holds the configuration and keys of the destroyed cluster: delete it afterwards.

## What came out

Run again on 2 January 2027, with the script as it is now, with the same results. The same on both
nodes:

| Step | Result |
| --- | --- |
| Dry run of the node's own configuration | accepted |
| Dry run with machine type `bogus` planted | refused: `unknown machine type "bogus"` |
| v1.14 output against v1.15 output of the same input | equal byte for byte |
| Apply the v1.14 output | accepted |
| Read back, at once and after 60 s | drift check and content comparison match |
| Apply the v1.15 output | accepted |
| Read back, at once and after 60 s | drift check and content comparison match |
| Apply a changed label, compare with the earlier output | reported as different |

The lines behind one row, from the worker:

```text
probe compile contract=v1.14 sha256=dc23a575…  kubernetes=v1.36.2 kubeletImageUnset=false
probe compile contract=v1.15 sha256=dc23a575…  kubernetes=v1.36.2 kubeletImageUnset=false
probe apply class=accepted code=OK text="the node accepted the configuration in no-reboot mode"
probe observe version=v1.15.0 same=true sameContent=true
```

## What it does not show

- `talosctl upgrade` was not run. Whether it leaves a node's configuration as it was is not known.
- Containers have no system disk and no installer.
- One added label. No other setting was changed, and drift was read twice, at once and after 60 seconds.
- The kubelet image was named in the input (`kubeletImageUnset=false`). Nothing here measures what an
  unnamed Kubernetes image becomes.
