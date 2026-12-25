# Rehearsing an install from the published release

24 and 25 December 2026. Record for [ginsys/bronzeward#1612](https://github.com/ginsys/bronzeward/issues/1612). Before
Bronzeward is installed on a cluster in use, the release `v0.1.0-alpha.1` was installed from its published
artifact on a throwaway cluster, in the same shape: a PostgreSQL and an OpenBao the deployment does not own, an
HTTPS route through a gateway, and sign-in against Zitadel. No cluster in use was touched. The only Talos cluster
Bronzeward managed was a second throwaway one, in the [last part](#an-apply-whose-pod-is-deleted).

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
| Two replicas, an update to another release and a rollback | passed but for one failed request, not explained |
| Replacing pods under load | `v0.1.0-alpha.1`'s manifests failed some requests; `main`'s none |
| Removal, and a new database | passed |
| First start of an included database | `v0.1.0-alpha.1`'s manifests restarted `migrate` when the database was slow; the repaired ones, now on `main`, did not |
| The command files for install, route, command-line sign-in and both restores, run as written | passed |
| Deleting the pod that runs an apply | taken over, completed after an admin's decision, sent once |

One gap in Bronzeward: where the provider's tokens live longer than `maxTokenLifetime`, neither client said so
on a first sign-in ([below](#sign-in-against-a-provider-as-it-ships)); `main` has since gained that. Three things were missing from the operator pages: what a
provider token that outlives the limit looks like, the first admin on Kubernetes, and the CA bundle after a
database rebuild. All are added with this record.

## What ran

The [evidence files](evidence/20261224-kube-shape-rehearsal/) keep what came out.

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
  are [`objects.yaml`](evidence/20261224-kube-shape-rehearsal/objects.yaml); the images that ran, Bronzeward's two
  by digest, are in [`images.txt`](evidence/20261224-kube-shape-rehearsal/images.txt).
- The lab's HTTPS endpoints had certificates from one authority made for the run; CloudNativePG made its own.
  `caBundleSecret` held both.
- [Sign-in against a provider as it ships](#sign-in-against-a-provider-as-it-ships) and
  [A backup to an object store](#a-backup-to-an-object-store) ran later on 24 December on another cluster made
  the same way, installed again from the same release. Their output is in
  [`second/`](evidence/20261224-kube-shape-rehearsal/second/).
- OpenBao was set up with `setup.sh` from a clone of the release tag, first `--dry-run`, then for real. The login
  was a `userpass` user with the policies `default` and `bw-setup-rights`, the second loaded from
  [`operator-rights.hcl`](../../../deploy/kubernetes/options/openbao-setup/operator-rights.hcl), and the root
  token had been revoked.

### The commands

The first runs' commands are not kept. On 25 December the parts above were run once more, on a new cluster, from
the files in [`commands/`](evidence/20261224-kube-shape-rehearsal/commands/) and from the published `v0.1.0-alpha.1`, in this order. The controls, the
token readings and [Sign-in against a provider as it ships](#sign-in-against-a-provider-as-it-ships) have no such
files; neither do the console sign-in, the records made before each loss and the check of which survived, which the
lab's scripts did. Of these records, only the lists taken after the restores are kept for this run. What `3a-admin.sh` printed is
not kept.

| Part | Files, in order | What the pages already say |
| :--- | :--- | :--- |
| PostgreSQL and an OpenBao of its own | `1a-services.sh` | |
| Release files, OpenBao's login and policies | `1b-clone.sh`, `1b-login.sh` | [Your own OpenBao](../../operator/deployment/kubernetes.md#your-own-openbao) |
| Install and set-up | `1c-install.sh`, `1d-setup.sh` | [The three objects you write](../../operator/deployment/kubernetes.md#the-three-objects-you-write) |
| HTTPS route | `2-route.sh` | |
| Sign-in and first admin | `3a-signin.sh`, `3a-admin.sh` | [Contexts](../../operator/clients/contexts.md) |
| Backups, loss, restore | `3b-backup.sh`, `3b-loss.sh`, `3b-restore.sh` | [Restoring from a backup](../../operator/recovery.md#restoring-from-a-backup) |
| Recovery | `recovery-start.sh`, `3b-entry.sh`, `recovery-exit.sh` | the same |
| Object store, restore to a time | `3c-archive.sh`, `3c-time.sh`, `3c-wal.sh`, `3c-restore.sh`, `recovery-start.sh`, `3c-entry.sh`, `recovery-exit.sh` | |

They expect, in one directory: the `.yaml` files of `commands/`, [`objects.yaml`](evidence/20261224-kube-shape-rehearsal/objects.yaml) and
[`openbao.yaml`](evidence/20261224-kube-shape-rehearsal/openbao.yaml) with your names and addresses; `ca.crt` with the certificate and key pairs
`openbao`, `web` and `gateway`; the files `db-password`, `admin-password` and `s3-secret`, each from
`openssl rand -hex 24`, and `seal-key`, from `openssl rand -hex 32`, all without the newline, made under
`umask 077`. In the environment:
`VERSION`, `APP_HOST`, `CA` (the authority's file), `TOKEN_FILE`, `SUBJECT` (your `sub` at the provider), `S3_KEY`,
and `BAO_ADDR` and `BAO_CACERT` for `bao`. Set no other `BRONZEWARD_*`, `BAO_*`, `VAULT_*` or `BW_*` variable but
`BAO_TLS_SERVER_NAME`, where OpenBao's address is not the name in its certificate: the client, `bao` and `setup.sh`
each read some. The logins overwrite `~/.vault-token`: save one you want to keep. Install the client first, as
[Verify a release](../../operator/clients/install.md#verify-a-release) says. `3a-signin.sh` names
`--oidc-token-file`, for a machine with no credential store. They are what a lab ran, not a hardened procedure: both OpenBao logins have one password, and the
recovery keys of `init` are thrown away.

Run them in one `bash` shell with `set -euo pipefail`: later files use variables that earlier ones
set, and without it a failed step does not stop the deletions after it. Before you reuse them:

- `3b-loss.sh` deletes every claim in `db` and `openbao`, `3c-restore.sh` every claim in `db`. Both wait for the
  pods to go and do not check that the Deployment shows 0 replicas, which
  [A confirmed stop](../../spec/kubernetes-deployment.md#a-confirmed-stop) asks for.
- `3c-restore.sh` records the first `Backup` it finds, and ran with one. With more, the recovery entry may not
  name the one CloudNativePG restored from.
- `3c-time.sh` takes the restore target as a whole second: run it at least a second after the last write you need.
- `3a-signin.sh` makes its context current only where none is. Otherwise run `bronzewardctl context use lab`
  before its `login`.
- The recovery parts need an `admin` by group, because a recovery entry ends the grant `3a-admin.sh` makes. The
  lab's person was in `bw-recovery`, which `objects.yaml` gives `admin`.

The released client was checked as that page says, repository and ref included, and by its attestation; a check
naming another repository was refused ([output](evidence/20261224-kube-shape-rehearsal/release/client-release-check.txt)). In the object store part the recovery entry now names the backup and its
time ([`run-barman-backup.txt`](evidence/20261224-kube-shape-rehearsal/commands/run-barman-backup.txt),
[`run-recovery-entries.txt`](evidence/20261224-kube-shape-rehearsal/commands/run-recovery-entries.txt)). Two weaker steps of the first runs stay as
they were: the client's signature was checked without the repository and ref, and
[`barman-status.txt`](evidence/20261224-kube-shape-rehearsal/second/barman-status.txt) shows the restore target where the backup's name and time
belong. One part of this run was cut short by the lab's `kubectl` asking before a delete, and was run again whole (that output is not kept).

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
with a second login whose policy may only read snapshots (the lab gave both logins one password), and a second record
was added. Bronzeward was stopped, and the database cluster, the OpenBao release and all their volumes were deleted.
Both were created again, empty, and restored: `pg_restore` for the database; for OpenBao an `init` under the same
static seal key, then `bao operator raft snapshot restore -force`.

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

Signing in again cannot help, because the new token has the same lifetime. The command line of that release has its
own message for this where the limit it last read from the server is shorter than the token's lifetime. On a first
sign-in it had read none, because the server refused that read too.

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
there and the second was not. OpenBao was not touched, and the restored cluster was not set to archive again. The
store was reached over plain HTTP; TLS to a store was not run. The groups action, removed for the part above, was
put back first, so the person who went through recovery had `admin` from a group: a recovery entry ends every grant
made before it.

## Failed first attempt, and the lab's own faults

The first attempt to create the cluster did not come up, because of the lab's own machine configuration patch: it
turned off the network plugin and `kube-proxy` with the `cluster.network` and `cluster.proxy` keys, which talosctl
1.14.7 refuses beside the documents it generates
([`attempt1-patch.yaml`](evidence/20261224-kube-shape-rehearsal/attempt1-patch.yaml),
[`attempt1-validate.txt`](evidence/20261224-kube-shape-rehearsal/attempt1-validate.txt)). The next attempt, with
[`cluster-patch.yaml`](evidence/20261224-kube-shape-rehearsal/cluster-patch.yaml), came up.

[`run.log`](evidence/20261224-kube-shape-rehearsal/run.log) also keeps the lab steps that failed and were run
again: a wait for a pod not created yet, the OpenBao CA not named inside the pod, a `kubectl` confirmation prompt,
an apply conflict, and a made-up Talos cluster ID of the wrong form.

In the later run the lab's faults were: a too short S3 bucket name, which stopped archiving with
`InvalidBucketName` ([`barman-first-try.txt`](evidence/20261224-kube-shape-rehearsal/second/barman-first-try.txt));
a wrong API path in one script; and a browser step that failed on an element it did not find
([`second/run.log`](evidence/20261224-kube-shape-rehearsal/second/run.log)).

## Several pods, an update and a rollback

The second release was `main` with a test-only migration on top, built locally and unsigned, as `v0.1.0-alpha.2`. An update between two published releases has not run.

- With `replicas: 2` both pods were [ready endpoints](evidence/20261224-kube-shape-rehearsal/release/two-endpoints.txt) of the Service.
- **Update under a request loop.** 241 reads of `/api/v1/clusters` and as many of `/`: one API read answered `503`,
  the rest 200 ([summary](evidence/20261224-kube-shape-rehearsal/release/loop-update-summary.txt)). A pod had been deleted by hand during that
  update; the kept files do not order the two, or say who answered, so it is not explained.
- While the new release's pod was not ready, a deleted pod of the old release was replaced on the old
  configuration ([pods](evidence/20261224-kube-shape-rehearsal/release/mid-update-pods.txt)).
- **Rollback.** 156 reads of each, all 200. The old release served with the schema left at the new version
  ([after the update](evidence/20261224-kube-shape-rehearsal/release/migrate-after-update.txt),
  [after the rollback](evidence/20261224-kube-shape-rehearsal/release/migrate-after-rollback.txt)).
- **A new database.** The old database's token was refused with `401`; after
  `grant-admin` a new token was accepted, and the old database's row counts had not changed
  ([before](evidence/20261224-kube-shape-rehearsal/release/old-database-before.txt), [after](evidence/20261224-kube-shape-rehearsal/release/old-database-after.txt)). One read right after
  both pods reported ready answered `503` from the gateway; neither server logged it.
- **Removal**, `kubectl delete -f objects.yaml`: the PostgreSQL and the OpenBao outside the deployment kept
  running, the route answered 404 and the database's row counts did not change
  ([before](evidence/20261224-kube-shape-rehearsal/release/new-database-rows.txt), [after](evidence/20261224-kube-shape-rehearsal/release/new-database-after-removal.txt)). What stays in the namespace is in
  [`after-removal.txt`](evidence/20261224-kube-shape-rehearsal/release/after-removal.txt).

## Failed requests while pods are replaced

Two replicas behind a Cilium 1.20.5 gateway, one API read about every 0.1 s, 20 replacements by `rollout restart`
in each run:

| Manifests | Requests | Not 200 |
| :--- | ---: | ---: |
| `v0.1.0-alpha.1`'s | 1656 | 36 |
| the same | 1757 | 33 |
| the same, with `preStop.sleep: 10` on both containers | 3832 | 0 |
| `main` at `bd564b796`, which has that wait | 3868 | 0 |

The failures were `503` from the gateway, which still sent to a pod being deleted: connection refused, no route
or a connect timeout. The first run's output is not kept: its two figures are from the lab's notes, 34 of its 36
had a gateway line and 2 did not, at the run's cut, and what is said of the gateway rests on the later runs. Kept
are the
[second and third runs](evidence/20261224-kube-shape-rehearsal/update-load/summary.txt) and
[`main`'s](evidence/20261224-kube-shape-rehearsal/update-load/repaired-summary.txt).

## The included database's first start

The install waits for the included database before the application. `v0.1.0-alpha.1`'s manifests called the
database ready before CloudNativePG's cluster was, so where the cluster was slow, `migrate` failed with
`connection refused` and was restarted ([why](evidence/20261224-kube-shape-rehearsal/included-db/why-migrate.txt)):

| Database start | Manifests | Database `Kustomization` ready | `migrate` restarts |
| :--- | :--- | :--- | ---: |
| normal | before the repair | 27 s before the cluster | 0 |
| normal | repaired | 4 s after | 0 |
| storage held 75 s | before the repair | 91 s before | 4 |
| storage held 75 s | repaired | 2 s after | 0 |
| never (a storage class that does not exist) | repaired | `False`, `HealthCheckFailed` after 9 min | application not applied |

The repair is on `main` ([ginsys/bronzeward#1663](https://github.com/ginsys/bronzeward/pull/1663)); a run of
`main` at `bd564b796` showed 4 s and no restart. After removal of the three objects the database cluster, its
claim and its pod stayed, with 69 tables before and after. These runs used locally built images and manifests.

## An apply whose pod is deleted

On 25 December, on another installation of `v0.1.0-alpha.1` made by the files `1a` to `3a`, Bronzeward managed a
second throwaway Talos cluster (one control plane, one worker, Talos 1.14.7). The worker's Talos endpoint was set to
a small TCP relay in front of it. Armed, the relay passed the apply request on and held everything the node sent
back, until it was disarmed, which was after the takeover. The commands are in
[`7-apply-with-a-deleted-pod.txt`](evidence/20261224-kube-shape-rehearsal/commands/7-apply-with-a-deleted-pod.txt), with that run's IDs; the pages are
[Connect a cluster](../../operator/clients/connect-a-cluster.md),
[Plan and approval](../../operator/clients/plan-and-approval.md) and
[Interrupted operations](../../operator/recovery.md#interrupted-operations). The output is in
[`apply-with-a-deleted-pod/`](evidence/20261224-kube-shape-rehearsal/apply-with-a-deleted-pod/).

- A first change of a node label, with nothing held, was applied and completed.
- A second change was held: the operation was `sending` with one attempt. Bronzeward was scaled to two pods, and
  the pod that was sending was force deleted some 20 s after the request. The lab saw no container of it left
  (the kept files show neither the deletion's time nor that check).
- The other pod took over, 55 s after the request: `sending` to `unresolved`, generation 2, reason `owner-lapsed`
  ([timeline](evidence/20261224-kube-shape-rehearsal/apply-with-a-deleted-pod/worker-timeline.txt)).
- It did not complete by itself, because no answer had been recorded. After the transport deadline, 2 minutes here,
  an admin ran `recovery account` for the attempt with two observations, and the new owner completed the operation from a read of
  the node 2 s later ([operation](evidence/20261224-kube-shape-rehearsal/apply-with-a-deleted-pod/held-apply.txt)).
  No health check was bound (`none-bound`), so completed says the node has the configuration, not that it is
  healthy.
- **Nothing was sent twice.** The worker's `apid` log has two `ApplyConfiguration` requests, one for each change
  ([log](evidence/20261224-kube-shape-rehearsal/apply-with-a-deleted-pod/worker-apid-apply.txt)).
- **Drift reads with two pods**, `execution.driftInterval: 1m`: each machine was read once a minute, all reads after
  the deletion by one of the two. The worker had no drift read while its operation was open (its reads then were
  the recovery's and, at the end, the completion's), and the control plane's reads had one gap of 94 s across the
  deletion.

What the relay does not show: a held answer is not a slow or cut network, and not a paused or crashed node; the node
had the whole request at once. A pod stopped gracefully during a send, which waits for the answer up to the deadline
([Stopping a server](../../operator/recovery.md#stopping-a-server)), was not run.

## Limits

- Throwaway clusters only, and mostly one run of each result. The install, OpenBao's set-up and the HTTPS route ran
  on several installations, only the first with the route's controls. The lab's scripts typed the commands, on the first cluster partly a
  person's hand, and a headless browser did the sign-in.
- `kube-proxy` ran beside Cilium: deleting its configuration document did not turn it off, and it ran at another
  version (v1.37.1) than the cluster.
- All private authorities. OpenBao and the identity provider with public certificates and a private database
  authority were not run.
- **Not run:** an update between two published releases; the backup options of the included database and
  OpenBao; a restart of OpenBao after removal; a graceful stop during a send; an apply over a slow or cut network;
  Bronzeward over a Talos cluster in use.

The files in [`evidence/20261224-kube-shape-rehearsal/`](evidence/20261224-kube-shape-rehearsal/) are the runs'
own, with `SHA256SUMS`. Paths on the machine read `WORK`, `LAB`, `REPO` or `OUT`, `/ctl` is the client's directory
inside its container, the lab's names read `rehearsal`, and device sign-in codes read `XXXX-XXXX`. The IDs that the
runs generated (Zitadel's project, clients and people, OpenBao's cluster) and their private addresses are left in.
`run.log` is the printed output of the lab's steps; some blocks are in it twice, with the same times, which is one
run printed twice and not a second run.
