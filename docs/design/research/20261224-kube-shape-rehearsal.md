# Rehearsing an install from the published release

24, 25 and 31 December 2026 and 1 January 2027. Record for [ginsys/bronzeward#1612](https://github.com/ginsys/bronzeward/issues/1612). Before
Bronzeward is installed on a cluster in use, the release `v0.1.0-alpha.1` was installed from its published
artifact on a throwaway cluster, in the same shape: a PostgreSQL and an OpenBao the deployment does not own, an
HTTPS route through a gateway, and sign-in against Zitadel. No cluster in use was touched. In that rehearsal
Bronzeward managed a Talos cluster only in the [last part](#an-apply-whose-pod-is-deleted), a second throwaway
one.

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
| Replacing pods under load behind the gateway | `v0.1.0-alpha.1`'s manifests failed some requests; `main`'s none |
| Removal, and a new database | passed |
| First start of an included database | `v0.1.0-alpha.1`'s manifests restarted `migrate` when the database was slow; the repaired ones, now on `main`, did not |
| Install, route, command-line sign-in and both restores, run once more from the kept command files | passed |
| Deleting the pod that runs an apply | taken over, completed after an admin's decision, sent once |
| [Two pods behind one Service](#two-pods-behind-one-service): sign-in, writes, an operation's events | both pods answered; a stream on one showed the other's write |
| [What the route adds](#what-the-route-adds), and a long event stream | no cookie, CORS header or authentication; open after 20 minutes |
| [Included OpenBao after removal](#the-included-openbao-after-removal), restarted and unsealed by hand | same marker, secret versions and key versions |
| [Update between two published releases](#the-update-between-two-published-releases), back and forward again | passed; no read failed, two saves lost at the replacements |
| [Restore with the included database and OpenBao](#restoring-both-included-parts) | passed |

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

These files are evidence of what the lab ran, on a cluster made for it and deleted after. They are not a
procedure: they lack waits and checks. On your cluster follow the operator pages.

The released client was checked as [Verify a release](../../operator/clients/install.md#verify-a-release) says, repository and ref included, and by its attestation; a check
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
with a second login whose policies are OpenBao's `default` and one that may only read snapshots (the lab gave both
logins one password), and a second record was added. Bronzeward was stopped, and the database cluster, the
OpenBao release and all their volumes were deleted. Both were created again, empty, and restored: `pg_restore` for the database; for OpenBao an `init` under the same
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
made before it. PostgreSQL does not start where nothing was committed or rolled back after the target time;
the lab's script wrote a record after it, the kept command files do not.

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

The second release was `main` with a test-only migration on top, built locally and unsigned, as `v0.1.0-alpha.2`. An update between two published releases had not run then.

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
| the same, with `preStop.sleep.seconds: 10` on both containers | 3832 | 0 |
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

## Two pods, the route, and OpenBao after removal

On 25 December, another installation of `v0.1.0-alpha.1` on a new throwaway cluster of two nodes, with a Cilium
1.20.5 Gateway, the included PostgreSQL 17.11 and the included OpenBao 2.6.6
([versions](evidence/20261224-kube-shape-rehearsal/third/versions.txt)). The identity provider was the
repository's test provider. `secretStore.setup` was left at its default, `manual`, and OpenBao's root token was
kept for the readings below (a real installation revokes it). For the long stream, `oidc.maxTokenLifetime` was
set to `24h` and `ingestion.absoluteExpiry` to `2h`.

The programs that made the output below are in
[`third/programs/`](evidence/20261224-kube-shape-rehearsal/third/programs/), as they ran with only the lab's name,
the machine's paths and the files' names changed, so they do not run unedited; where a later edit means a kept
program is not the one that made an output, it says so below. The script that set the cluster up is not kept. It
made the cluster with the `talosctl cluster create docker` command of
[`slow-init-cluster.sh`](../../../scripts/test/slow-init-cluster.sh) (a control plane and a worker) and
[`cluster-patch.yaml`](evidence/20261224-kube-shape-rehearsal/cluster-patch.yaml), with no registry, because the
release was pulled as published; installed Cilium 1.20.5 with its Gateway API and L2 announcements; made one
Gateway as [`gateway.yaml`](evidence/20261224-kube-shape-rehearsal/commands/gateway.yaml) does, but at
10.74.0.200 and with one HTTPS listener that names no host, so that the second route's own host name attached to it;
and ran the test provider behind Caddy. `versions.sh` read the versions.

### Two pods behind one Service

The pod that answered a request was read from the gateway: Envoy counts requests per endpoint, and the counters of
both nodes' Envoys were added up before and after each step (a `whoami` step is two requests); the output keeps
the pods whose counters rose, not the readings. As a check on the counters, some requests were made to be
refused: the server logs a refusal with its request ID, and each was in the log of the pod whose counter had
risen.

- **One replica:** every counted request went to the one pod, so the check failed as it should
  ([output](evidence/20261224-kube-shape-rehearsal/third/two-pods-control.txt)).
- **Two replicas:** the released client signed in by the device flow and made six `whoami` calls; a cluster, a
  machine and a draft were created through the API, and a worker's configuration was imported with a review, which
  pauses the import. The event stream of that operation was served by one pod, and the request that continued the
  import went to the other. The stream then showed `continued` and `succeeded` and ended. Each pod answered 12
  counted requests ([output](evidence/20261224-kube-shape-rehearsal/third/two-pods.txt)).

A control plane's configuration holds the cluster's CA key, and its import was refused
(`talos-access-unavailable`) because this made-up cluster had no first key
([output](evidence/20261224-kube-shape-rehearsal/third/import-refused.txt)); that is why a worker's was used.
The parameters are in [`objects.yaml`](evidence/20261224-kube-shape-rehearsal/third/objects.yaml);
`replicas` was set to 2 after the one-replica check.

`two-pods.py control` and `two-pods.py run` made the two outputs. The one-replica output predates an edit to one word
that `two-pods.py` looks for in the client's answer to `context add`. The refused import's lines were cut by
`import-refused.sh` from an earlier run of `stream-hold.py`, which read `controlplane.yaml` and kept the file's
cluster ID, so the kept `stream-hold.py` is not the version that made them.

### What the route adds

Six requests were sent through the gateway and from a pod straight to the Service: a static page, `GET
/api/v1/identity` with and without a token, a list, a CORS preflight and a cross-origin read
([output](evidence/20261224-kube-shape-rehearsal/third/route.txt)). Status and body were the same, request IDs
apart. The gateway added `x-envoy-upstream-service-time` and set `server: envoy`. It added no cookie, no CORS
header and no authentication. A [second route](evidence/20261224-kube-shape-rehearsal/third/route-control-object.yaml)
made to add all three, and to end a request after 30 s, was reported for each of the three
([output](evidence/20261224-kube-shape-rehearsal/third/route-control.txt)).

The time limits in the gateway's generated configuration were `timeout: 0s` and `maxStreamDuration: 0s` (no
total time), `streamIdleTimeout: 300s` and `idleTimeout: 60s`
([lines](evidence/20261224-kube-shape-rehearsal/third/gateway-timeouts.txt), counted without the objects they sit
in). An event stream of a paused import was held for 20 minutes, longer than each limit set, and was still open
when the reader closed it
([output](evidence/20261224-kube-shape-rehearsal/third/stream.txt)). The server sends a keep-alive every 15 s, so
the idle limits say nothing about a stream that is silent. Through the second route a stream ended at 31 s, at
that route's 30 s limit, with the import still paused
([output](evidence/20261224-kube-shape-rehearsal/third/stream-control.txt)). The token on that stream was the
route's own, made as [the route](evidence/20261224-kube-shape-rehearsal/third/route-control-object.yaml) was
applied, seconds before the stream opened, by the test provider, which gives such a token
[five minutes](../../../fixtures/oidc/issuer/issuer.go). Both streams were HTTP/1.1.

`direct-client-pod.sh` made the pod that asks the Service. `route-compare.py installed bronzeward.rehearsal.test
443` gave the first comparison; `route-control.py` applied the second route (its object is written out from that
program), and `route-compare.py control control.rehearsal.test 443` gave the second. `gateway-timeouts.sh` read the
limits. `stream-hold.py installed bronzeward.rehearsal.test 1200` and `stream-hold.py control control.rehearsal.test
120` held the streams; `lab.py` gained the client's container settings while the first was held, which
`stream-hold.py` does not use.

### The included OpenBao after removal

The three objects were deleted. OpenBao's StatefulSet, Service, ServiceAccount, two ConfigMaps, claim and TLS
Secret stayed, as did the database cluster, its claim and its pod
([objects](evidence/20261224-kube-shape-rehearsal/third/removal.txt)). Then OpenBao's pod and the database's were
deleted, and both came back as new pods. OpenBao was sealed; one unseal by hand, with the key from its
initialisation, opened it ([status](evidence/20261224-kube-shape-rehearsal/third/openbao-unseal.txt)).

Read before the removal and after the restart, these were the same: the cluster ID, the namespace, the mounts and
sign-in methods by their UUIDs, the policy texts' digests, the Transit key versions, the version numbers and
creation times of the stored secrets (their values were not compared), the value of one marker secret and the
text a Transit decryption returned (the ciphertext is not kept)
([before](evidence/20261224-kube-shape-rehearsal/third/openbao-before.json),
[after](evidence/20261224-kube-shape-rehearsal/third/openbao-after.json)). A secret added between two earlier
reads showed in their comparison ([difference](evidence/20261224-kube-shape-rehearsal/third/openbao-control.diff)).
The row counts of five of the database's tables were the same as well
([rows](evidence/20261224-kube-shape-rehearsal/third/database-rows.txt)). Bronzeward was not installed again on
what stayed.

The readings came from `openbao-read.py prepare`, `openbao-read.py read before` and, after the restart, `read after`;
the check of the comparison was `read control-before`, `marker rehearsal-control-marker`, `read control-after` and
`diff -u` of the two files. `object-lists.sh before`, `removed` and `restarted` listed the objects,
`database-rows.sh` counted the rows before and after, both joined under one heading per reading, and
`openbao-unseal.sh` did the unseal.

## The update to the next release

31 December 2026. Before the release after `v0.1.0-alpha.2`: what the update to it does, on one throwaway cluster
(Talos v1.14.7 in Docker, Kubernetes v1.36.2, a control plane and a worker that Bronzeward also managed), installed
from the ResourceSet with the included database and OpenBao. No gateway: a NodePort to the pod. The installed
release was the published `v0.1.0-alpha.2`, its images by digest and its deployment artifact copied unsigned. The
new one was `main` at `dcfc4a8fa` with `internal/migrate/previous` set to 2, the change that comes with this
record; it was named `v0.1.0-alpha.3` inside the lab only and is not a release.

| Part | Result |
| :--- | :--- |
| The update under load, by the guide's [update without a stop](../../operator/deployment/upgrade.md#update-without-a-stop) | passed; one save lost when the old pod went |
| Back to `v0.1.0-alpha.2` on the new database, then forward again | passed |
| The [check of stored configurations](../../operator/deployment/upgrade.md#check-the-stored-configurations) as a Job | it named a text that the new version refuses, and passed without it |
| [Two database pods](#two-database-pods): update, switchover, primary deleted during an apply | passed; refusals for about 4 s at the switchover |

A program read the list of clusters every 0.2 s on a new connection, saved one fragment every second over a kept
connection, and sampled the Deployment's ready replicas ([program](evidence/20261224-kube-shape-rehearsal/next-release/programs/load.py),
[results](evidence/20261224-kube-shape-rehearsal/next-release/load.txt)). Its controls: a read without a token was
counted as failed, and the server scaled to none for 10 s failed 7 reads and 1 save.

**The update.** 695 reads, none failed; 140 saves, one failed; all 132 samples of the Deployment, about one a
second, showed a ready replica. The old pod was gone
47 s after the version changed. Migrations 3 (`waiting_change`) and 4 (`saved_cluster`) ran. The digest of each
node's machine configuration and of the release rows was the same before and after
([output](evidence/20261224-kube-shape-rehearsal/next-release/update.txt),
[program](evidence/20261224-kube-shape-rehearsal/next-release/programs/snap.sh)); one setting changed on the worker
changed its digest.

**One request at each replacement of the pod.** In each of the four replacements under load, one request on the
connection held open from before it got no answer, 9.5 to 10.7 s after the sampled count went back to one replica.
In the first run the old pod was seen gone in that second. The likely reading, not shown, is that the connection
closes when the old pod's 10 s wait before stopping ends. The old server container's log, followed to its end, has
no line for the request ([logs](evidence/20261224-kube-shape-rehearsal/next-release/old-pods.txt)); the web
container's was not read. A person sees an error and presses again; in the first run that save was not stored. No
gateway was in front.

**The way back.** The version was set to `v0.1.0-alpha.2` again, with no restore. Its `migrate` applied nothing and
admitted the schema, version 4. It listed clusters, machines, releases and drafts, reviewed a release, made a plan
(not run) and published a draft. 4022 reads, none failed; 807 saves, one failed. A change that the new servers had
left waiting (a shared fragment attached) was the same row while the old ones served and published, and the new
ones listed it again afterwards ([output](evidence/20261224-kube-shape-rehearsal/next-release/way-back.txt)).
Forward again: 547 reads, none failed, and one read of the draft lost. All 109 saves there answered `409`, so
nothing was measured about saving: the fragment the program saves had been published, and the program did not name
its revision.

**The check of stored configurations** had [run once](../../operator/deployment/upgrade.md#check-the-stored-configurations)
on a cluster in use, where it refused nothing. Here the guide's
commands ran as written, with the image and the kubeconfig changed
([output](evidence/20261224-kube-shape-rehearsal/next-release/check.txt)). With `v0.1.0-alpha.2` still serving, it
had published a `KubeletConfig` fragment whose `config` nests 130 deep, which `main` refuses. The Job named the
cluster, the machine, the fragment, its layer and revision (`text-too-deep`), and failed. After the update the new
server still reviewed that release and planned an apply of it (not run), refused to publish an unrelated change,
naming the fragment, and published once the fragment was replaced in a draft. A first try used an invalid cluster
domain in an open draft: the Job named it, but `v0.1.0-alpha.2` also refuses to publish it, so it shows no
difference between the two. With that draft discarded the Job found nothing and succeeded. Over both of those runs
of the Job, 296 reads and 60 saves all succeeded.

### Two database pods

`database.instances: "2"` at installation, then `synchronous: {method: any, number: 1, dataDurability: preferred}`
set by hand on the CloudNativePG `Cluster`, and still set after the last run. Both instances were on one node
([output](evidence/20261224-kube-shape-rehearsal/next-release/database.txt)).

- **The update under load** again: 690 reads, none failed; 138 saves, one failed.
- **A planned switchover** (`kubectl cnpg promote`): 6 reads, 1 save and 4 reads of the draft answered `503`,
  `nothing was committed`, over about 4 s. 5.5 s passed between two successful reads and 6 s between two successful
  saves. The server was not restarted.
- **The primary force deleted during an apply.** A TCP relay held the node's answer
  ([program](evidence/20261224-kube-shape-rehearsal/next-release/programs/relay.py)); one ordinary apply had first
  added the relay's address to the node's certificate. The answer was let through 2 s after the deletion, while the
  database refused connections: the server's log has refusals at 11:19:10 and still at 11:19:26 (UTC), and it renewed
  its registration at 11:19:27. The server could not record the answer, kept it, tried again every 15 s and recorded
  it 30 s later. The operation ended `completed` with nothing for a person to do, and the node got one
  apply request. The server's pod stayed; [losing it during a send](#an-apply-whose-pod-is-deleted) ends otherwise.

## The update between two published releases

31 December 2026. `v0.1.0-alpha.2`, installed from its published package, was updated to the published
`v0.1.0-alpha.3` by the guide's [update without a stop](../../operator/deployment/upgrade.md#update-without-a-stop),
taken back, and updated again. One throwaway cluster (Talos v1.14.7 in Docker, Kubernetes v1.36.2, a control plane
and a worker that Bronzeward also managed), with Flux 2.10.2, Flux Operator 0.65.0, CloudNativePG 1.31.0
(PostgreSQL 17.11), the included OpenBao 2.6.6 and two server pods, both on the worker. No gateway: a NodePort to
the pods. The identity provider was the repository's test provider.

The `OCIRepository` had the guide's [`verify` block](../../operator/deployment/kubernetes.md#the-three-objects-you-write),
and each change of version was its `spec.ref.tag` alone. The cluster accepted the signature of both packages, and
refused both under a block that names another workflow
([output](evidence/20261224-kube-shape-rehearsal/published-update/signature.txt)). Before the update, the database
dump of the guide's step 1 was read whole by `pg_restore`, where a cut dump failed, and an OpenBao snapshot was
taken ([output](evidence/20261224-kube-shape-rehearsal/published-update/backup.txt)). The source object, the patch of
each change, the NodePort and where the pods ran are in the
[set-up](evidence/20261224-kube-shape-rehearsal/published-update/setup.txt).

The guide's [check of the stored configurations](../../operator/deployment/upgrade.md#check-the-stored-configurations)
was not run. The guide as it stood asked for it only where the Talos library changed, which it did not; this change
also asks for it where a release refuses older texts, as `v0.1.0-alpha.3` does.

The client of `v0.1.0-alpha.3` was also verified from its release page by the
[install guide's five steps](../../operator/clients/install.md#verify-a-release)
([output](evidence/20261224-kube-shape-rehearsal/published-update/client-release.txt)).

A program read the list of clusters every 0.2 s on a new connection, saved one fragment of a draft every second
over a kept connection, and sampled the Deployment about once a second
([program](evidence/20261224-kube-shape-rehearsal/published-update/programs/load.py)). Here a request with no
answer counts as failed. The `.tsv` files beside each result keep the pod samples and every request that did not
succeed, with their times. The last column is the time from the tag's change until a look every 2 s found both new
pods ready.

| Change of version | Reads, failed | Saves, failed | Samples with fewer than two pods ready | Time |
| :--- | :--- | :--- | :--- | ---: |
| [`v0.1.0-alpha.2` to `v0.1.0-alpha.3`](evidence/20261224-kube-shape-rehearsal/published-update/load-update.txt) | 727, none | 146, one | none of 136 | 54 s |
| [Back to `v0.1.0-alpha.2`](evidence/20261224-kube-shape-rehearsal/published-update/load-back.txt) | 699, none | 142, none | none of 120 | 50 s |
| [To `v0.1.0-alpha.3` again](evidence/20261224-kube-shape-rehearsal/published-update/load-forward.txt) | 701, none | 141, one | none of 122 | 48 s |

As controls, a read without a token was counted as refused in each. With the Deployment scaled to zero, and back to
two 10 s later, the program counted two reads of the list, one save and one read of the draft without an answer, and
12 samples with no ready pod
([output](evidence/20261224-kube-shape-rehearsal/published-update/load-control.txt)).

**The two failed saves** got no answer on the held connection, each failing within 0.03 s, and a read of the draft
showed that neither was stored. They came 7 to 13 s after an old pod began to stop. The likely reading, not shown, is that the connection
closes when that pod's 10 s wait before stopping ends.

**What stayed.** The SHA-256 of each node's machine configuration, read from the node, and of the rows of the
release tables was the same [before](evidence/20261224-kube-shape-rehearsal/published-update/machines-before.txt),
[after the update](evidence/20261224-kube-shape-rehearsal/published-update/machines-after-update.txt),
[after the way back](evidence/20261224-kube-shape-rehearsal/published-update/machines-after-back.txt) and
[after the update again](evidence/20261224-kube-shape-rehearsal/published-update/machines-after-forward.txt); one
setting changed on the worker ([command output](evidence/20261224-kube-shape-rehearsal/published-update/control-setting.txt))
[changed its digest](evidence/20261224-kube-shape-rehearsal/published-update/machines-control.txt).
The update [ran migrations](evidence/20261224-kube-shape-rehearsal/published-update/migrate-update.txt) 3
(`waiting_change`) and 4 (`saved_cluster`). On the way back the `migrate` of `v0.1.0-alpha.2`
[applied nothing](evidence/20261224-kube-shape-rehearsal/published-update/migrate-back.txt) and admitted the schema at
version 4, with no restore.

**A change that waits**, a node label stored with `v0.1.0-alpha.3` by `config set`
([output](evidence/20261224-kube-shape-rehearsal/published-update/waiting-stored.txt)), was
[the same row](evidence/20261224-kube-shape-rehearsal/published-update/waiting-back.txt) while `v0.1.0-alpha.2`
served, whose client cannot show it, and was
[listed again](evidence/20261224-kube-shape-rehearsal/published-update/waiting-forward.txt) after the update again.

**The first attempt** ran the update and the way back. Its load program, this run's own, had two faults: it sent no
`Idempotency-Key`, so every save was [refused](evidence/20261224-kube-shape-rehearsal/published-update/first-attempt/refusal.txt),
and it sampled no pods. Its 730 and 700 reads of the list all succeeded, one read of the draft got no answer each way,
the configurations were unchanged and the waiting change stayed
([output](evidence/20261224-kube-shape-rehearsal/published-update/first-attempt/)). The set-up and all three changes
were then run again from nothing: every number in the table is from that second attempt. The node refused the first
setting tried for the digest control, which then ran with another.

## Restoring both included parts

1 January 2027, on a throwaway Talos cluster of two nodes. The published `v0.1.0-alpha.4` was installed with the
ResourceSet, Flux set to verify its signature: the included database with both backup parameters, the included
OpenBao under the static seal, and an S3 store outside the cluster over plain HTTP
([what was applied](evidence/20261224-kube-shape-rehearsal/restore-included/installed.yaml),
[versions](evidence/20261224-kube-shape-rehearsal/restore-included/restore.txt)). Both nodes were imported and
adopted, one person got a grant and one change was left waiting. Then: a base backup, a record, the list of what
must come back, an OpenBao snapshot at a noted time, and a second record. Both volumes were deleted with Flux
running and nothing suspended.

**What followed the loss** ([output](evidence/20261224-kube-shape-rehearsal/restore-included/loss.txt)). OpenBao got
a new, empty volume at once. The database did not: its `Cluster` read
`Cluster is unrecoverable and needs manual intervention` for the three minutes it was left. Once that `Cluster` was
deleted, Flux made an empty database; it read as healthy, and after the Bronzeward pod was replaced it held a new
installation. Its log could not be archived (`Expected empty archive`), and its own base backup failed and
left the old one usable.

**The restore**, in the order of the [operator page](../../operator/deployment/kubernetes-database-and-openbao.md#restoring-both-included-parts),
came back with ([output](evidence/20261224-kube-shape-rehearsal/restore-included/restore.txt),
[the `Cluster`](evidence/20261224-kube-shape-rehearsal/restore-included/database.yaml)):

- the record made before the snapshot, and not the one made after it;
- 73 of 74 tables identical to the list; the one that differs holds the running server's lease;
- the release, its rendered configuration for both machines and the waiting change byte for byte, and both nodes'
  own configurations unchanged;
- both machines released by the server, recovery mode ended by itself, a normal start and one new publication;
- log archiving and a base backup under the new `serverName`, the old archive kept.

A `kubectl patch` of a Kustomization's `suspend` was taken back by the ResourceSet; `flux suspend` held.

| Control | Result |
| :--- | :--- |
| A record made after the last archived log, in a restore with no target time | absent; the three made before it were there |
| The comparison with one byte changed | failed |
| OpenBao restored under a wrong seal key | the command exited 0; OpenBao stayed sealed and its pod not ready |
| The files searched for the lab's tokens and keys before those were deleted, with one planted | none found; the planted one found. This search's output was not kept |
| The kept files searched for [token and key shapes](evidence/20261224-kube-shape-rehearsal/restore-included/scan.txt), with a made-up one added | none found; the added one found |

Not shown: a new Kubernetes cluster; TLS to the store; the Shamir or transit seal; two database pods; a gateway;
stopping Bronzeward while its database is unrecoverable (it was stopped after the empty one had been made); a
second restore, from the new `serverName`; retention; keeping others out of OpenBao while it is restored. The lab
ran its own scripts, and the page marks or words as not run what it adds to them: the list of removed people and
`grant-admin`, the settings taken from a saved `Cluster`, the check of the store before the delete, the system
identifier query, the wait for the Deployment and the snapshot's time file. The snapshot command with that file was
run against stand-ins for `kubectl` and `date`: a command that failed, an output that was no gzip and a `date` that
failed left the old snapshot and time.

## Limits

- Throwaway clusters only, and mostly one run of each result. The install, OpenBao's set-up and the HTTPS route ran
  on several installations; the route controls under [Controls](#controls) ran on the first, and
  [a later run](#what-the-route-adds) had its own. The lab's scripts typed the commands, on the first cluster partly a
  person's hand, and a headless browser did the sign-in.
- `kube-proxy` ran beside Cilium: deleting its configuration document did not turn it off, and it ran at another
  version (v1.37.1) than the cluster.
- All private authorities. OpenBao and the identity provider with public certificates and a private database
  authority were not run.
- [The later run](#two-pods-behind-one-service) does not show pods on two nodes answering.
- **Not run:** adding a database backup to a `Cluster` that has none; a graceful stop during a send; an apply
  over a slow or cut network; Bronzeward over a Talos cluster in use.
- [The update to the next release](#the-update-to-the-next-release): one run of each, two machines of synthetic
  data, one database pod except where two are named, and both of those on one node. No gateway, no node loss or
  network cut, and no update from one signed artifact to another.
- [The update between two published releases](#the-update-between-two-published-releases): the numbers are from one
  run in each direction and forward again, after the first attempt's update and way back. Two machines of synthetic
  data, one database pod, both server pods on one node, no gateway. The guide's check of the stored configurations
  was not run, nor going back to `v0.1.0-alpha.2` with a Talos v1.15 cluster stored by `v0.1.0-alpha.3`.

The files in [`evidence/20261224-kube-shape-rehearsal/`](evidence/20261224-kube-shape-rehearsal/) are the runs'
own, with `SHA256SUMS`. Paths on the machine read `WORK`, `LAB`, `REPO` or `OUT`, `/ctl` is the client's directory
inside its container, the lab's names read `rehearsal`, and device sign-in codes read `XXXX-XXXX`. The IDs that the
runs generated (Zitadel's project, clients and people, OpenBao's cluster) and their private addresses are left in.
`run.log` is the printed output of the lab's steps; some blocks are in it twice, with the same times, which is one
run printed twice and not a second run.
