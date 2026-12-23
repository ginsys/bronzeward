# The included OpenBao with the static seal: restart, restore and custody

23 December 2026. Record for [ginsys/bronzeward#1610](https://github.com/ginsys/bronzeward/issues/1610).
The [deployment specification](../../spec/kubernetes-deployment.md) §6 makes `static` the second way to
unlock the included OpenBao (decision D8) and asks for a test of restart and of restore, with the evidence
and custody recorded here. It does not change the default, manual unsealing, or the proof of concept's
limits.

## Outcome

With `options/openbao-static-seal`, OpenBao 2.6.6 unlocks itself after `init`, after a pod restart and
after a Raft snapshot restore into an empty volume that holds the same key. Another key leaves it sealed.
The restored data keeps the backup's recovery key, which makes a new root token. It also brings back the
tokens of the snapshot: one revoked after the snapshot works again, and has to be revoked again.

The test also found that **a snapshot restore failed in the included OpenBao, whatever its seal**: the pod's
root filesystem is read-only and nothing was mounted at `/tmp`, where OpenBao writes the snapshot first
(`failed to create temp snapshot file: open /tmp/snapshot...: read-only file system`). The StatefulSet now
mounts an `emptyDir` there. [`openbao-setup-test.sh`](../../../scripts/test/openbao-setup-test.sh) takes the
pod's writable mounts from the manifest and restores a snapshot; it failed with that message before the
change.

## Pins and inputs

- OpenBao `ghcr.io/openbao/openbao:2.6.6@sha256:91f37e006ca5a1ea274b146c5406e2abfb67e5338267ce56c0874285879d9e2d`.
- Live run: a throwaway Talos 1.14.7 cluster in Docker (one control plane, one worker), Kubernetes 1.36.2,
  local-path volumes.
- Every key, certificate, token and value was made by the run and removed with it.

## What the component does

It adds a second configuration file, `seal.hcl`, which `bao server` reads beside `config.hcl`, and mounts
it at `/seal` with the key from Secret `bronzeward-openbao-seal` (mode 0440, the pod's group).

## Live run

The [operator page](../../operator/deployment/kubernetes-database-and-openbao.md)'s steps, in its order.
Commands the page runs inside the pod were fed to it on standard input. The run made the key with
`openssl rand -out`; the page's key commands were tried separately, with a stand-in for `kubectl`: directory
mode 700, key file mode 600 and 32 bytes, and a second run leaves the key as it was.

| Step | Observed |
| :--- | :--- |
| Key, Secret, own kustomization of `openbao` plus the component | Pod running, not ready |
| `bao operator init -recovery-shares=1 -recovery-threshold=1` | Ready with no unseal command; seal type `static`; key file mode 440, group 1000 |
| Setup by hand, then root token revoked | Namespace, mounts, keys, roles and policies created |
| Delete the pod | Ready again with no command; a value encrypted before decrypts |
| New root token with the recovery key, then close the endpoints again | Token with policy `root` |
| The page's backup command | A gzip archive |
| Delete the StatefulSet and its claim, apply again, `init` | A new, empty volume; ready |
| `bao operator raft snapshot restore -force` | Ready with no unseal command; the value decrypts; the sign-in roles are back; the new OpenBao's own root token is gone |
| Delete the pod, then a new root token with the first recovery key | Ready; token with policy `root` |

## Reproduce

[`evidence/20261223-openbao-static-seal/probe.sh`](evidence/20261223-openbao-static-seal/probe.sh) repeats
the restart, the restore, the other key and the new root token against the pinned image in Docker, with the
repository's two configuration files. It needs Docker, `openssl` and `python3` with PyYAML:

```sh
bash docs/design/research/evidence/20261223-openbao-static-seal/probe.sh
```

It also shows that a token revoked after the snapshot works again. On this change it reported 20 cases
passed, none failed. It does not run the pod's manifests; the live run
above did.

## Custody

| What | Where it is | Who can read or use it |
| :--- | :--- | :--- |
| Unseal key, 32 random bytes | Secret `bronzeward-openbao-seal`; a copy the operator keeps outside the cluster | Whoever reads Secrets, creates pods in the namespace or may `exec` into the OpenBao pod, cluster administrators, whoever holds etcd or a cluster backup with Secrets |
| Recovery key (one share) | With the operator only | Makes a new root token. It cannot unseal |
| OpenBao's data | The volume, and each Raft snapshot | Opens only with the unseal key |

- The unseal key and a copy of the data open every secret. Keep the Secret out of any backup that also
  copies the volume or a snapshot.
- Losing the unseal key loses the data and every snapshot. The recovery key does not bring it back.
- OpenBao's own [documentation](https://openbao.org/docs/configuration/seal/static/) recommends this seal
  only where a trusted outside source supplies the key. Here a person makes it and a Kubernetes Secret holds
  it.

## Limits

- One release, one node, one recovery share. No upgrade of OpenBao.
- **Not tested:** rotating the key (`previous_key`), moving between seals, a restore with the manual seal
  into an empty volume, etcd encryption at rest, and a volume class other than local-path.
- The setup test restores onto the OpenBao that made the snapshot; only this run restored into an empty
  volume.
- The setup Job was not run with this seal. It waits for an unsealed OpenBao and does not depend on how it
  was unsealed.
