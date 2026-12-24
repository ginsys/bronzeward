# Rehearsing an install from the published release

24 December 2026. Record for [ginsys/bronzeward#1612](https://github.com/ginsys/bronzeward/issues/1612). Before
Bronzeward is installed on a cluster in use, the release `v0.1.0-alpha.1` was installed from its published
artifact on a throwaway cluster, in the same shape: a PostgreSQL and an OpenBao the deployment does not own, an
HTTPS route through a gateway, and sign-in against Zitadel. No cluster in use was touched, and no Talos cluster
was imported.

## Outcome

| Part | Result |
| :--- | :--- |
| Install from the published artifact, OpenBao set up by the release's script | passed |
| HTTPS route | passed |
| Sign-in from the command line and the console, first admin, roles | passed |
| Backup, loss of both services, restore, recovery | passed |
| Sign-in with Zitadel's default token lifetime | refused; at first sign-in neither client named the cause |
| Sign-in with no groups action | passed |
| Database backup to an object store, restore to a chosen time | passed |

One gap in Bronzeward: where the provider's tokens live longer than `maxTokenLifetime`, neither client said so
on a first sign-in ([below](#sign-in-against-a-provider-as-it-ships)). Three things were missing from the operator pages: what a
provider token that outlives the limit looks like, the first admin on Kubernetes, and the CA bundle after a
database rebuild. All are added with this record.

## What ran

The [evidence files](evidence/20261224-kube-shape-rehearsal/) keep what came out, and
[`scripts/`](evidence/20261224-kube-shape-rehearsal/scripts/) what was run ([in this order](#the-scripts-and-their-order)).

- One Talos 1.14.7 cluster in Docker: one control plane, one worker, Kubernetes 1.36.2, Cilium 1.20.5 with its
  gateway controller, Gateway API 1.6.3, Flux 2.10.2, Flux Operator 0.65.0.
- PostgreSQL 17.12 under CloudNativePG 1.31.0, one instance, in a namespace of its own. To Bronzeward it is an
  external database.
- OpenBao 2.7.4 (chart 0.30.9): three raft pods, static seal, TLS, one address in front
  ([`openbao.yaml`](evidence/20261224-kube-shape-rehearsal/openbao.yaml)).
- Zitadel v4.21.0 outside the cluster, with the groups action of the test fixtures.
- Bronzeward from `oci://ghcr.io/ginsys/bronzeward/deploy`, `v0.1.0-alpha.1`, digest
  `sha256:48d962eee6317e470045621b54c2709eafd01ff8114389d44ff67821b4a3645c`, with the signature `verify` block of
  the [Kubernetes page](../../operator/deployment/kubernetes.md#the-three-objects-you-write). The three objects
  are [`objects.yaml`](evidence/20261224-kube-shape-rehearsal/objects.yaml); the image digests that ran are in
  [`images.txt`](evidence/20261224-kube-shape-rehearsal/images.txt).
- The lab's endpoints had certificates from one authority made for the run; CloudNativePG made its own.
  `caBundleSecret` held both.
- The parts from [Sign-in against a provider as it ships](#sign-in-against-a-provider-as-it-ships) on ran later
  the same day on another cluster made the same way, installed again from the same release. Their output is in
  [`second/`](evidence/20261224-kube-shape-rehearsal/second/).
- OpenBao was set up with `setup.sh` from a clone of the release tag, first `--dry-run`, then for real. The login
  was a `userpass` user with the policies `default` and `bw-setup-rights`, the second loaded from
  [`operator-rights.hcl`](../../../deploy/kubernetes/options/openbao-setup/operator-rights.hcl), and the root
  token had been revoked.

## The scripts and their order

These are the scripts as they ran on 24 December 2026, kept as evidence. They are not a supported way to install:
the [Kubernetes page](../../operator/deployment/kubernetes.md) is the place to install from.

The [scripts](evidence/20261224-kube-shape-rehearsal/scripts/) are kept as run, except for the paths, the labels
and two database passwords: machine paths became `LAB_DIR` and `REPO`, the lab's names read `rehearsal`, labels of
the work plan left the comments, and the identity provider's database passwords read as the synthetic password of
its people. Each is
as it last ran; `p2.sh`, `p3a.sh`, `idp.sh`, `fetch.sh` and `collect.sh` changed between the two clusters. The
copies were not run again after these changes.

They need Linux on amd64 (the downloads are amd64 builds) with Docker, the subnet `10.73.0.0/24` and the loopback
port 19222 free, more than 12 GiB of available memory (the cluster takes 2 GiB and 8 GiB), 15 GB of free disk and a
5-minute load under 20. `REPO` is a checkout of this repository with the tag `v0.1.0-alpha.1` and its `mise` tools,
`LAB_DIR` an empty directory. `mise` must also provide `bao`, the OpenBao command line, which the repository's
`mise.toml` does not list. They call `kubectl`, `helm`, `jq`, `curl`, `openssl`, `git`, `python3`, `node`, `gh`,
`cosign`, `certutil` and Google Chrome.

1. `fetch.sh`, `get-ctl.sh`: the pinned downloads, and the released command-line client, verified.
2. `up.sh`, which calls `idp.sh`: the cluster, its operators, Cilium, the certificates and Zitadel.
3. `p1a.sh`, `p1b.sh`: PostgreSQL and OpenBao, then the install and `setup.sh`.
4. First cluster: `p1c.sh` (controls of the install), `p2.sh` and `p2b.sh` (route), `chrome.sh` (left running),
   `p3a.sh` (client contexts), `p3c.sh` (first admin), `p3d.sh` (audience), `p3b-backup.sh` and `p3b-restore.sh`.
   The device approvals, the console sign-in and its screenshot were driven by hand with `ctl.sh`, `signin.sh` and
   `cdp.mjs`.
5. Second cluster: `p2.sh setup`, `ca-check.sh`, `chrome.sh`, `p3a.sh`; `signin-a.sh` and `signin-a-log.sh` (token
   lifetime); `signin-b.sh`, `grant-console.sh`, `grant-fill.sh` and `grant-after.sh` (no groups action);
   `barman.sh` (object store). `grant-console.sh` ends with an error: its last click looks for a button where the
   page has a link. The link was then followed by hand, `cdp.mjs click "a[href='/grants/new']"`, and `grant-fill.sh`
   ran on that form.
6. `collect.sh`, then `down.sh`: the evidence is read out, then the lab is removed. The object store's data under
   `LAB_DIR` stays.

`env.sh` holds the names and addresses; `device.sh`, `idp-api.sh`, `aud.py`, `openbao.yaml` and `patch.yaml` are
what the others call or apply.

## Controls

Each line is what was changed, and what was seen.

- OpenBao not yet set up: not `Available` after 90 s, the server logging `status=404 class=unavailable`. After the
  set-up the same pod became ready.
- The server's memory request changed: a new pod.
- The active OpenBao pod deleted: another became active, and Bronzeward had the same pod and was ready.
- The Bronzeward pod deleted: ready again, all six identities signed in to OpenBao.
- An egress [policy](evidence/20261224-kube-shape-rehearsal/network-policy.yaml) with DNS, port 5432 to the
  database's namespace, port 8200 to OpenBao's and port 8443 to the identity provider's address, and no rule
  for any Talos address: a new pod was ready.
- The OpenBao rule removed from that policy and the pod deleted: the new one was not ready within 90 s, sign-in
  `status=0`. The rule put back: ready by itself.
- `https://` answered 200, `/api/v1/identity` 401, plain `http://` 404.
- A wrong authority in `internalTLSCAConfigMap`: 503. The right one back: 200.
- The label that admits the namespace to the gateway removed: still 200. After the Gateway was annotated: 404,
  `NotAllowedByListeners`. The label put back and the Gateway annotated again: 200.
- A person with no role: 403. `grant-admin` in the server's pod: the same call succeeded and `admin` was listed.
  The command is in the [deployment specification](../../spec/kubernetes-deployment.md).
- `oidc.audience` set to another ID: 401. The right one back: accepted. The command line said "Not accepted …
  sign in again" from its own reading of the token; the server gave no reason.

## Sign-in and tokens

The command-line client is a Zitadel application of type Native with the device code grant; the console's is a User
Agent application. `bronzewardctl login --device` was approved in a headless browser. The console was signed in
too: [`web-grants.png`](evidence/20261224-kube-shape-rehearsal/web-grants.png) is its page of grants, the lab's
host name blacked out.

Two access tokens of the command-line application were read, one requested with the scope
`urn:zitadel:iam:org:project:id:<project ID>:aud` and one without. Both carried the same audience: the
command-line client's ID, the console client's ID and the project ID
([`token-audiences.txt`](evidence/20261224-kube-shape-rehearsal/token-audiences.txt)). So in Zitadel v4.21.0 a
client application in the same project got the project ID without asking. Do not rely on that.

## Backup and restore

A cluster record was added, the database was dumped with `pg_dump -Fc`, then an OpenBao raft snapshot was taken
with a login that may only read snapshots, and a second record was added. Bronzeward was stopped, and the database
cluster, the OpenBao release and all their volumes were deleted. Both were created again, empty, and restored:
`pg_restore` for the database; for OpenBao an `init` under the same static seal key, then
`bao operator raft snapshot restore -force`.

`caBundleSecret` was written again with the rebuilt CloudNativePG cluster's authority. Bronzeward was then
started with `recoveryStart: true`, refused `GET /api/v1/server` with `409 recovery-mode-active`, took the recovery entry,
started normally and left recovery mode. The record made before the backups was there; the one made after was
gone. No machine was onboarded, so there were no machine scopes to release.

## Sign-in against a provider as it ships

**Token lifetime.** Zitadel was set to its default access token lifetime of 12 hours
([`a-provider-lifetimes.json`](evidence/20261224-kube-shape-rehearsal/second/a-provider-lifetimes.json)), with
Bronzeward at its default `maxTokenLifetime` of 15 minutes:

- `bronzewardctl login --device` reported success, and the next call answered `401 No valid credential
  (unauthenticated)`, then "Not accepted … sign in again".
- The console said "Not accepted by this installation. Sign in again."
- With `oidc.maxTokenLifetime: 12h` the command line's sign-in already there was accepted, with no new device
  approval. The console, signed in afresh, was accepted too.
- With the server back at 15 minutes the call was refused again, and the server's log named the cause:
  `unauthenticated: lifetime over 15m0s`.

Signing in again cannot help, because the new token has the same lifetime. The command line has its own
message for this where the limit it last read from the server is shorter than the token's lifetime. On a first
sign-in it has read none, because the server refuses that read too.

**No groups action.** The action was removed and its service stopped. Two people signed in; each got `403 No
qualifying role`, and the console said to ask someone who has the right role. `grant-admin` in the server's pod
made the first one `admin`. That admin granted the second `viewer` on the console's Grants page, and the second
person's `whoami` then listed `viewer`.

**CA bundle.** The server's `SSL_CERT_FILE` held 120 certificates: all 118 of the image's own file, plus
CloudNativePG's authority (`CN=pg`) and the lab's
([`ca-bundle.txt`](evidence/20261224-kube-shape-rehearsal/second/ca-bundle.txt)). So a private authority in
`caBundleSecret` is added to the public roots, not put in their place.

## A backup to an object store

The database got the [Barman Cloud plugin](https://github.com/cloudnative-pg/plugin-barman-cloud) v0.16.0, with
cert-manager v1.22.0, and archived to an S3 store (versitygw v1.12.0) outside the cluster
([`objectstore.yaml`](evidence/20261224-kube-shape-rehearsal/second/objectstore.yaml)). A `ScheduledBackup` with
`immediate: true` completed. A cluster record was added, a time noted, a second record added, and the archive
waited for. Bronzeward was stopped, and the database cluster and its volume were deleted. A new cluster was
restored from the store to the noted time
([`pg-restored.yaml`](evidence/20261224-kube-shape-rehearsal/second/pg-restored.yaml)), its authority written
into `caBundleSecret`, and Bronzeward went through the recovery entry and exit as above. The first record was
there and the second was not. OpenBao was not touched, and the restored cluster was not set to archive again.

## Failed first attempt, and the lab's own faults

The first cluster did not come up, because of the lab's own machine configuration patch: it turned off the network
plugin and `kube-proxy` with the `cluster.network` and `cluster.proxy` keys, which talosctl 1.14.7 refuses beside
the documents it generates
([`attempt1-patch.yaml`](evidence/20261224-kube-shape-rehearsal/attempt1-patch.yaml),
[`attempt1-validate.txt`](evidence/20261224-kube-shape-rehearsal/attempt1-validate.txt)). The second cluster, with
[`cluster-patch.yaml`](evidence/20261224-kube-shape-rehearsal/cluster-patch.yaml), came up.

[`run.log`](evidence/20261224-kube-shape-rehearsal/run.log) also keeps the lab steps that failed and were run
again: a wait for a pod not created yet, the OpenBao CA not named inside the pod, a `kubectl` confirmation prompt,
an apply conflict, and a made-up Talos cluster ID of the wrong form.

In the later run the lab's faults were: a too short S3 bucket name, which stopped archiving with
`InvalidBucketName` ([`barman-first-try.txt`](evidence/20261224-kube-shape-rehearsal/second/barman-first-try.txt));
a wrong API path in one script; and a browser step that failed on an element it did not find
([`second/run.log`](evidence/20261224-kube-shape-rehearsal/second/run.log)).

## Limits

- One run of each part, on throwaway clusters. The lab's scripts typed the commands, on the first cluster partly a
  person's hand, and a headless browser did the sign-in.
- `kube-proxy` ran beside Cilium: deleting its configuration document did not turn it off, and it ran at another
  version (v1.37.1) than the cluster.
- All private authorities. OpenBao and the identity provider with public certificates and a private database
  authority were not run.
- **Not run:** two replicas, an update and a rollback; removal; the included database and OpenBao, and their
  backup options; an apply whose pod is deleted; any Talos cluster under Bronzeward.

The files in [`evidence/20261224-kube-shape-rehearsal/`](evidence/20261224-kube-shape-rehearsal/) are the run's
own, with `SHA256SUMS`. Paths on the machine read `WORK`, `LAB`, `REPO` or `OUT`, `/ctl` is the client's directory
inside its container, the lab's names read `rehearsal`, and device sign-in codes read `XXXX-XXXX`. `run.log` is
the printed output of the lab's steps.
