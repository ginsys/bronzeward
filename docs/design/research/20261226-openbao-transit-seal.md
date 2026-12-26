# The included OpenBao with the transit seal: restart, loss, restore and custody

26 December 2026. Record for [ginsys/bronzeward#1613](https://github.com/ginsys/bronzeward/issues/1613).
The [deployment specification](../../spec/kubernetes-deployment.md) §6 allows the included OpenBao to unlock
itself through another OpenBao (decision D8, option B) and asks for a test of restart and of restore, with
the evidence and custody recorded here. It does not change the default, manual unsealing, or the proof of
concept's limits.

## Outcome

With `options/openbao-transit-seal`, OpenBao 2.6.6 unlocks itself after `init`, after a pod restart and
after a Raft snapshot restore into an empty volume, as long as the other OpenBao is reachable and unsealed
and the token in the Secret lives. It needs no person and no unseal key in the cluster.

When it cannot unlock, the server ends, and Kubernetes starts it again until the cause is gone: the other
OpenBao unreachable or sealed, or the token revoked, expired or run out. A running OpenBao stays unsealed
when the other one stops or the token is gone; only its next restart fails.

**The token is the weak point, and it fails quietly.** OpenBao 2.6.6 renews it, but logs nothing when a
renewal fails or when the policy does not allow one. A token cut off from the other OpenBao for longer than
its period is gone, and nothing says so until the seal's health check warns or the next restart fails. The
[operator page](../../operator/deployment/kubernetes-database-and-openbao.md) therefore has the person keep
the token's accessor and read its remaining life on the other OpenBao.

## Pins and inputs

- OpenBao `ghcr.io/openbao/openbao:2.6.6@sha256:91f37e006ca5a1ea274b146c5406e2abfb67e5338267ce56c0874285879d9e2d`,
  both servers. Its transit wrapper is `github.com/openbao/go-kms-wrapping/wrappers/transit/v2` 2.8.0.
- Live run: a throwaway Talos 1.14.7 cluster in Docker (one control plane, one worker), Kubernetes 1.36.2,
  local-path volumes.
- Every key, certificate, token and value was made by the run and removed with it.

## What the component does

It adds `seal.hcl`, which `bao server` reads beside `config.hcl`, mounts it at `/seal`, with the other
OpenBao's authority where it is private, and gives the pod one variable, `VAULT_TRANSIT_SEAL_TOKEN`, from
Secret `bronzeward-openbao-transit`. Two points the code of 2.6.6 decides:

- `tls_ca_cert` has to be set. Without TLS settings the wrapper's client takes `BAO_CACERT`, which the pod
  sets to its own authority, and refuses the other server. The probe shows it.
- `VAULT_TOKEN` would also open the seal, but every `bao` command run in the pod would then use that token
  instead of the one signed in with. `VAULT_TRANSIT_SEAL_TOKEN` is read by the seal only.

## Live run

The [operator page](../../operator/deployment/kubernetes-database-and-openbao.md)'s own command blocks, with
its kustomization of `openbao` plus the component and a private authority for the other server. The other
OpenBao ran in a second namespace of the same cluster. Commands the page runs inside the pod were fed to it
on standard input.

| Step | Observed |
| :--- | :--- |
| Key and policy, token into its Secret, CA Secret, own kustomization | Pod running, not ready |
| `bao operator init -recovery-shares=1 -recovery-threshold=1` | Ready with no unseal command; seal type `transit` |
| `bao token lookup -accessor` | `period` 768h, `ttl` 767h59m47s, `last_renewal_time` set |
| Delete the pod | Ready again with no command; a value written before reads |
| Seal the other OpenBao, delete the pod | Not ready, restarting; the log says `Vault is sealed` |
| Unseal the other, nothing done here | Ready (5 s later, early in the restart backoff) |
| Revoke the token, delete the pod | `invalid accessor`; restarting with `permission denied` |
| The page's new token: step 2 again over the dead one, delete the pod | Ready; the value reads |
| Step 2 once more over the working token, delete the pod, then revoke the old one and delete the pod | Ready both times; the value reads |
| Step 2 run with shell tracing on | No token in the trace; with the block's `set +x` taken out, five lines held it |
| Step 2 with a kubeconfig that does not exist | Exit 1, no accessor printed |
| A wrong `address` edited into the ConfigMap, delete the pod, then edit it back | Restarting with `no such host`; ready after |
| The page's backup command | A gzip archive |
| Delete the StatefulSet and its claim, apply again, `init` | A new, empty volume; ready |
| `bao operator raft snapshot restore -force`, then delete the pod | Ready with no command both times; the value reads with the first root token |

## Reproduce

[`evidence/20261226-openbao-transit-seal/probe.sh`](evidence/20261226-openbao-transit-seal/probe.sh) runs two
servers at the pinned image in Docker, with the repository's `config.hcl` and `seal.hcl`. It needs Docker,
`openssl` and `python3` with PyYAML and takes about 20 minutes:

```sh
bash docs/design/research/evidence/20261226-openbao-transit-seal/probe.sh
```

On this change it reported 55 cases passed, none failed, the last of them that no volume of the run is left. Beyond the live run it shows:

| Case | Observed |
| :--- | :--- |
| Only public authorities against a private one | `x509: certificate signed by unknown authority` |
| The other key rotated, then a restart | Unlocks |
| The other OpenBao stopped, this one running | Stays unsealed |
| Restart while the other is unreachable | Exit 1, `Error configuring seal "transit"` |
| Stopped for longer than the token had left | Token gone; does not open |
| Running past the period | Token renewed; a restart opens |
| The other gone for 20 s and back before the token ran out | Token kept |
| Cut off for longer than the period | Token gone, still unsealed, nothing logged about a renewal; next restart fails |
| A policy without `auth/token/renew-self` | Opens; runs out, with nothing logged about a renewal |
| No `tls_ca_cert`, the pod's own `BAO_CACERT` | `x509: certificate signed by unknown authority` |
| No `tls_ca_cert`, `BAO_CACERT` with the other authority too | The server runs: `BAO_CACERT` decides the trust |
| A token running past its period | Time left stays above a fifth of it (lowest seen: 11 s of 40 s) |
| Token revoked while running | Within 11 minutes: `failed to encrypt seal health test value` |
| Another Transit key | Sealed: `failed to decrypt keys from storage` |

The probe uses periods of seconds where a deployment has days. It does not run the pod's manifests; the live
run did.

## Custody

| What | Where it is | Who can read or use it |
| :--- | :--- | :--- |
| Transit key | In the other OpenBao and its backups; not exportable as the page creates it | Whoever administers the other OpenBao |
| Token | Secret `bronzeward-openbao-transit` | Whoever reads Secrets, creates pods in the namespace or may `exec` into the OpenBao pod, cluster administrators, whoever holds etcd or a cluster backup with Secrets |
| Token accessor | With the operator | Whoever may look up or revoke tokens by accessor on the other OpenBao; it gives no access |
| Recovery key (one share) | With the operator only | Makes a new root token. It cannot unseal |
| OpenBao's data | The volume, and each Raft snapshot | Opens only with the Transit key |

- A token with a copy of the data and a network path to the other OpenBao opens every secret. Unlike the
  static seal's key, it can be revoked, and its use can be audited there.
- Losing the other OpenBao's data, or the key, loses this one's data and every snapshot. The recovery key does
  not bring it back.
- A lost or dead token loses nothing: a new one replaces it.
- The two servers must not depend on each other to unlock.

## Limits

- One release of OpenBao on both sides, one node each. No upgrade of OpenBao; 2.7 moves seals into plugins.
- **Not tested:** the ResourceSet path on a cluster (its output is checked by the render tests), a `namespace`
  or `tls_server_name` setting against a server, client certificates, plain HTTP, seal migration, the setup
  Job with this seal, and a volume class other than local-path.
- Nothing watches the token. A person, or their monitoring of the other OpenBao, has to.
- The other OpenBao's availability, backup and audit are its owner's.
