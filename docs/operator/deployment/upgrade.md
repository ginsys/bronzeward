# Upgrade and rollback

**Upgrade the server first, then the clients.** From the first published release on, an
[update without a stop](#update-without-a-stop) is the normal way, one release at a time, and going
back one release needs no restore. It is tested in CI, and ran on throwaway clusters, between published releases
and to locally built ones, and back ([How far this is tested](#update-without-a-stop)). Before that release, and in the cases listed
there, [stop every server](#upgrade-the-server).

## Why this order

Within `/api/v1` a newer server keeps serving older clients. Fields and routes are only added, and a
route due for removal carries a `Deprecation` header for at least one minor release first
([client contracts §7](../../spec/client-contracts.md#7-compatibility-and-versioning)). The
reverse is not safe. A client declares the lowest API revision it needs and reads `GET /server`
before any write. Against an older server it refuses with both revisions named, and sends nothing
(case COMP-01 of [§12](../../spec/client-contracts.md#12-shared-conformance-cases)).
`bronzewardctl version` and the web footer show the client's version and the server's, with its API
revision.

## Upgrade the server

With the [Kubernetes ResourceSet](kubernetes.md) you change the version in one place, `spec.ref.tag` of the
`OCIRepository` `bronzeward`; the rules below about backups, one release at a time and stops still hold. A
`spec.ref.digest` set there wins over the tag, so [change it too](kubernetes.md#the-three-objects-you-write).

The steps below stop every server; [Update without a stop](#update-without-a-stop) says when that is
needed.

Migrations change the schema, only through `migrate`
([persistence and API §11](../../spec/persistence-api.md#11-migrations)). `serve` refuses a schema
that is older than its binary's or no longer admits it.

0. If you upgrade across API revision 32, rewrite `auth.roles` first: each group becomes
   `{group: <name>, installation: true}`, or `{group: <name>, clusters: [cl_...]}` for a role on named
   clusters ([Identities and roles](../README.md#identities-and-roles)). The new binary refuses a file
   that lists group names alone.
1. Take matched backups of the three things [recovery](../recovery.md#before-you-need-it) names:
   PostgreSQL, the OpenBao node and the credential store holding provider tokens, with the OpenBao
   backup taken no earlier than the database one. Check that you can restore them: beyond one
   release, they are the only way back ([below](#roll-back)).

   The [included database](kubernetes-database-and-openbao.md#the-database) has no backup unless you
   gave it one, with the manifests' `postgres-backup` option or the ResourceSet's
   [backup parameters](kubernetes-parameters.md#adding-a-backup-later). Without one, dump it yourself:

   ```sh
   db=$(kubectl -n bronzeward get pod -l cnpg.io/cluster=bronzeward-db,cnpg.io/instanceRole=primary -o name)
   kubectl -n bronzeward exec "$db" -c postgres -- pg_dump -Fc -d bronzeward >bronzeward.dump
   kubectl -n bronzeward exec -i "$db" -c postgres -- pg_restore -f /dev/null <bronzeward.dump
   ```

   Use the namespace of the installation that you update where it is not `bronzeward`.
   The last command reads the whole dump and fails on a cut one. It does not show that a restore
   works. The dump holds every record: keep it as you keep a backup.
2. Stop every instance. A stopping server waits for a send in flight
   ([Stopping a server](../recovery.md#stopping-a-server)), so let each one exit by itself.
3. Run the new binary's `bronzeward migrate -config bronzeward.yaml`. It prints
   `the schema is at version N and admits this binary, at N`.
4. If the release notes say that the Talos library changed, or that this release refuses a text that an older one
   took, [check the stored configurations](#check-the-stored-configurations).
5. Start every instance on the new binary.
6. Upgrade the CLI and the web files ([hosting](hosting.md)). Render the `Caddyfile` again from the
   new `headers.json`, or take the release's.

**If `migrate` refuses over a migration's name or checksum**, this build and the database do not
belong together. Change nothing in the database. First check that you run a published release,
[verified as on the install page](../clients/install.md#verify-a-release). Only a database that a
build from before `v0.1.0-alpha.1`, the first published release, made has to be created again, and
its contents are then lost: until that release the schema was one migration, edited in place
([§11](../../spec/persistence-api.md#11-migrations) item 6). If you do not know which build made
your database, keep it and [ask in an issue](https://github.com/ginsys/bronzeward/issues).

From `v0.1.0-alpha.1` on, pre-releases included, a release adds migrations and never edits one, so
an upgrade keeps your data. You may still choose to start over on a new database; what the old one
holds is then lost.

## Update without a stop

The normal way from the first published release on. During it, servers of both releases run side by
side on one database, as several servers of one release can
([ginsys/bronzeward#1597](https://github.com/ginsys/bronzeward/issues/1597)). The rules are
[§11](../../spec/persistence-api.md#11-migrations) rules 7 to 10.

**How far this is tested.** In CI, which takes as the previous release the highest release tag on an
earlier commit; without one, one source tree stands for both. On a throwaway cluster, once: from
`v0.1.0-alpha.1` to a locally built release with a test-only migration and back, under a request loop. One of 241
API reads failed during the update and is not explained; none of 156 did during the rollback
([record](../../design/research/20261224-kube-shape-rehearsal.md#several-pods-an-update-and-a-rollback)).
The update between two published releases, from `v0.1.0-alpha.1` to `v0.1.0-alpha.2`, ran once, on a cluster in use
with one replica: 18 page requests about 5 seconds apart, all answered `200`; the older server served for two minutes
on the migrated database with no error in its log. That run says nothing about going back.
The update from `v0.1.0-alpha.2` to `v0.1.0-alpha.3` ran once too, on a cluster in use with one server pod
(31 December 2026): 30 page requests during the change, all answered `200`; the check of the stored configurations,
run as a Job before it, checked 20 and refused none; the older server served for 13 minutes on the migrated database.
On a throwaway cluster, without a gateway, `v0.1.0-alpha.2` was also updated to a build of `main` and taken back
([record](../../design/research/20261224-kube-shape-rehearsal.md#the-update-to-the-next-release)). At each of the
four replacements of the pod under load, one request on a connection held open from before it got no answer.
On another throwaway cluster, with two server pods, the published `v0.1.0-alpha.2` was updated to the published
`v0.1.0-alpha.3`, taken back and updated again, each time by the tag of a package whose signature the cluster
checked. No read failed and two pods were ready in every sample. Of 429 saves over a held connection, 2 got no
answer, one at the update and one at the update again: neither was stored, and each failed within 0.03 seconds
instead of waiting
([record](../../design/research/20261224-kube-shape-rehearsal.md#the-update-between-two-published-releases)).

**A save with no answer** during a replacement: first read whether it was stored. If it was not, send the same
request again with the same `Idempotency-Key`. Where `bronzewardctl` reports `outcome unknown`, do what it
prints.

**With the Kubernetes manifests of `v0.1.0-alpha.1`, replacing the pods can fail a few requests** with `503`:
a gateway still sends to a pod that is stopping. Later manifests let both containers wait 10 seconds before they
stop. Behind a Cilium 1.20.5 gateway with two replicas, 20 restarts failed 33 of 1757 requests without the wait and
none of 3832 with it. One replica is replaced the same way (`maxSurge: 1`), so it has the same defect; only two
replicas were measured.

1. Take the backups of step 1 above. If the release notes say that the Talos library changed, or that this release
   refuses a text that an older one took, [check the stored configurations](#check-the-stored-configurations) while
   the old servers run.
2. Replace the servers one at a time. Each new server runs `migrate`, then `serve`. A database lock
   makes each migration run once, however many start together. Keep a configuration file per
   release: a server refuses a setting it does not know.
3. Go one release at a time.
4. Upgrade the CLI after the servers. A console page that was open keeps working. While servers
   of both releases serve, loading the console can fail: the page tries again a few times, then
   shows an error. It loads once the previous release's servers have stopped. Replace servers one
   at a time (Kubernetes `maxSurge: 1`, `maxUnavailable: 0`), so this lasts only for the rollout.

To go back one release, start the previous release's servers the same way, with that release's
configuration file, without the settings only the newer one knows. No restore is needed, and
nothing written is lost, also when the new release removed something. Do not restore a backup to
undo an update of one release.

A server more than one release behind the database is refused: it does not start, and one that was
cut off and returns answers `503` on [`/readyz`](../README.md#health-probes).

Do not start an update while recovery mode is on: end recovery first. While both releases serve, a
server of the previous release acts by its own rules, and one that ended grants, tokens and rules at
a recovery entry can still approve a plan by a new rule in recovery mode. What such a release's
entry had already ended stays ended after the update: write it again.

A stop is still needed:

- from any build made before the first published release: the schema was edited in place until then
  (above), and an older build may not register for running beside another server;
- to skip a release, a patch release included: `migrate` refuses. Stop every server, confirm it,
  and run `migrate --servers-stopped`;
- to go back two releases or more, which is a restore (below);
- after a restore, which starts one server in recovery mode;
- for a release whose notes say so.

The database role `migrate` connects as must be able to end the servers' database sessions. A
connection pooler must pool by session, not by transaction, and must reset a database session when
its client leaves (PgBouncer does, with `server_reset_query`, `DISCARD ALL` by default). The reset
releases the session's advisory locks: without it a killed `migrate` leaves its lock held, and the
next run waits with no limit. No pooler is [measured](../limits.md). Set the servers' stop grace
period at least 30 seconds longer than the longest apply attempt
(`execution.maxTransportDeadline`), so that a server records a send before it exits.

## Check the stored configurations

For an update from `v0.1.0-alpha.1`, read also
[the update to the Talos v1.15 library](#the-update-to-the-talos-v115-library).

`v0.1.0-alpha.3` refuses some texts that `v0.1.0-alpha.2` took, so run this check for that update too.

A newer Talos library, or a newer release by its own rules, can refuse a configuration that the older one accepted.
Nothing changes on a machine then, but every publication that composes that configuration fails until it is repaired.
The new server says so only when it meets it, so ask before you replace the servers. Run the **new**
release's binary, with the server's configuration file, after its `migrate`:

```sh
bronzeward migrate -config bronzeward.yaml
bronzeward check-library -config bronzeward.yaml
```

It compiles what each cluster's next publication would, as the cluster stands and after each open draft,
what an adopted machine was imported with, if nothing was applied to it since, and what each cluster's newest
release composes. It changes no configuration. The servers of the previous release may keep running. The last
line counts, and the command fails unless the second and third numbers are 0. The first counts the
configurations judged, each machine of a newest release among them:

- `refused:` names the cluster, the draft if it is one, the machine and the reason. Repair it with the
  previous release's servers, started again if you stopped them: publish and apply a corrected
  configuration, or correct the draft. Then check again. After an update that skipped a
  release those servers no longer start: [restore the backup](#roll-back), repair there, and update again.
  Where you have replaced the servers already: in
  [one run](../../design/research/20261224-kube-shape-rehearsal.md#the-update-to-the-next-release), with a text
  nested too deep that the previous release had published, the new servers refused to publish an unrelated change
  of that cluster until the fragment was replaced, and they published the replacement, written in a draft with the
  refused revision as `--base`. Other refusals were not tried this way.
- `refused:` with `as imported` is about what an adopted machine still runs. With the previous release's
  servers, publish a configuration in which the refused value is gone or replaced, apply it to the machine,
  and check again. A fragment may already replace the value; then publish again and apply. If only a published
  split takes it out, apply that release, or put the split in the new draft too: the previous release does not
  carry it over. `also as imported` means that the next publication is refused for the same reason.
- `not checked:` names what it could not judge and why: a secret that cannot be read, or a cluster or draft
  that cannot be composed. Clear the cause, and check again.
- `refused:` or `not checked:` with `as its newest release composes it` is about the texts of that release,
  where the next publication has no such line. Where the cause is outside the texts, such as a provider that
  cannot be reached, clear it. Otherwise publish the cluster once with the previous release's servers. Then
  check again. The new release must still hold the machine. One that was neither adopted nor applied to gets
  into it only with an import for it in the draft: without one, the publication can leave it out without a word.

A `note:` line fails nothing. It says what the update to saved versions changes, and the last number counts
these lines:

- **An open draft**, with its title. After the update it can only be read and discarded. Publish it or discard
  it before you replace the servers. A draft that somebody opens after the check is not named.
- **Another configuration**: a version saved with no change gives the machine another configuration than its
  newest release. The machine was renamed or got a new first key since that release, or the new Talos library
  writes the same texts another way. Read the machine's first plan after the update before you approve it.
- **An imported text that cannot be read as settings**, or is over a size or nesting bound. After the update a
  change that reaches this machine is refused. Change the node outside Bronzeward and import it again.

A save starts from the newest release. So a fragment or profile that you saved and did not publish is not
taken with it: publish it before the update, or attach the newer version after it.

The servers of either release can also discard a draft that is refused or not checked; after an update that skipped
a release, only the new ones start.

Apart from such an import and the newest release, the check judges what the next publication gives a machine,
not what the machine runs. The two differ where an older release than the newest is applied to a machine. A change made on a
machine itself since its import is not seen either. A hostname document that the import took out is judged
with the machine's present name. If the new library cannot load what a machine runs, the new server cannot
read its configuration until it is repaired on the machine or you [go back](#roll-back). Nothing on the
machine changes.

The check also names a machine whose next release would hold a list of its imported configuration twice
(`list-repeated`). Before you update, publish with a selection that gives no entry of that list a second time, as
[protected import](../clients/protected-import.md#move-shared-settings-out-thin-the-applied-import-base) says.

It also names a machine whose stored texts clash (`two-forms`): one gives a setting in the old form of the
Talos configuration, and another gives the same setting in a newer document that Talos accepts beside it.
The answer names the setting and both texts. Before you update, take one of the two off and publish. A
network interface is compared by its name only: if you choose interfaces by a device selector, or use link
aliases, alternative names or a virtual IP, check those yourself.

Not covered either: a fragment no machine uses, and what a publication refuses by comparing machines or
because a draft's inputs moved.

**On Kubernetes**, run it as a Job made from the running Deployment, so that it has the server's own
configuration, Secrets and service account. It needs [jq](https://jqlang.org/). `NEW` is the new release's
server image. The commands use the namespace `bronzeward`; in another one, change it in each of them. The first
block only writes the Job to a file and prints it:

```sh
NEW='ghcr.io/ginsys/bronzeward:<version>'
kubectl -n bronzeward get deployment bronzeward -o json | jq --arg new "$NEW" '
  {"app.kubernetes.io/name": "bronzeward-check-library"} as $labels
  | {apiVersion: "batch/v1", kind: "Job", metadata: {name: "bronzeward-check-library", labels: $labels},
     spec: {backoffLimit: 0, activeDeadlineSeconds: 1800, ttlSecondsAfterFinished: 86400,
       template: {metadata: {labels: $labels}, spec: (.spec.template.spec
         | del(.affinity.podAntiAffinity)
         | .restartPolicy = "Never"
         | (.initContainers[] | select(.name == "migrate")).image = $new
         | .containers |= [.[] | select(.name == "server")
           | .image = $new
           | .command = ["/bronzeward", "check-library", "-config", "/etc/bronzeward/bronzeward.yaml"]
           | del(.ports, .livenessProbe, .readinessProbe, .lifecycle)])}}}' >check-library.json
kubectl -n bronzeward create --dry-run=client -o yaml -f check-library.json
```

**Creating the Job migrates the database**, as the update itself does, so take the backups first. The servers of
the previous release keep running. Read the file, then create the Job and read its answer:

```sh
kubectl -n bronzeward create -f check-library.json
kubectl -n bronzeward logs -f job/bronzeward-check-library --pod-running-timeout=5m
```

- Its init containers are the server's: `prepare` collects the certificate authorities, and `migrate` runs from
  the new image. While they run, the log command answers `waiting to start: PodInitializing`; a kubectl that stops
  there instead of trying again needs the command repeated. If it stays so, read their logs:
  `kubectl -n bronzeward logs job/bronzeward-check-library -c migrate`, or `-c prepare`.
- If the check refuses something, the previous release's servers keep running on the migrated database. That is
  supported for one release ([Update without a stop](#update-without-a-stop)), so there is time for the repair.
- It is for an update of one release. When a release is skipped, `migrate` refuses in the Job and changes nothing.
  **Finish the update to one release before you check the next:** once this Job has migrated the database, the
  next release's Job is not refused, and it can cut off servers that still run the release before this one.
- It reads the configuration file that the running servers use. If the new release does not accept that file,
  `migrate` says so and changes nothing.
- It is not tried again after a failure, and Kubernetes begins to stop it after 30 minutes. A day
  after its end Kubernetes may remove it, with its pod's log. To check again sooner, first delete it:
  `kubectl -n bronzeward delete job bronzeward-check-library`.
- If Flux applies this Job, remove `ttlSecondsAfterFinished`: Flux creates a removed Job again, so the check runs
  again.
- Its label is its own, so the Service sends it no request. Bronzeward's manifests hold no network policy. If
  you have one, see whether its selector also matches `app.kubernetes.io/name: bronzeward-check-library`; this pod
  must reach DNS, PostgreSQL and OpenBao. Do not give the Job the server's label instead.
- The check's answer names clusters, drafts with their titles, machines, fragments and the paths of secrets, and quotes values that are not
  secret. It holds no secret value. An error about the configuration file itself, from either program, names lines
  and fields, and can name a group, a cluster or an address from that file: read it before you share it.

The Job was validated against the Kubernetes schemas, made from both the plain manifests and the
ResourceSet's. It ran once on a cluster in use, without the volumes the two programs do not use and without
`ttlSecondsAfterFinished`: 22 seconds, `20 checked, 0 refused, 0 not checked` (an earlier release, which counted
no newest release and printed no fourth number). On a throwaway cluster it also named a
text that only the new version refuses
([record](../../design/research/20261224-kube-shape-rehearsal.md#the-update-to-the-next-release)).

### The update to the Talos v1.15 library

`v0.1.0-alpha.2` brings the Talos library v1.15.0, which Bronzeward reads and checks configurations with. Your
machines stay on Talos v1.14, and in `v0.1.0-alpha.2` v1.14 stays the only Talos version a cluster can have. The update itself
changes nothing on a machine. In `v0.1.0-alpha.3` a cluster can have Talos v1.14 or v1.15, and an existing cluster
cannot be changed from v1.14 to v1.15.

Run the [library check](#check-the-stored-configurations) first. It names each stored configuration that the
new release refuses. Repair them with your present servers, and run the check again after each repair.

The new release refuses the things below, which the old library accepts. The list is not complete. Each repair
given here was checked with both libraries. It was validated, not applied to a machine.

| In your configuration | Write this instead |
|---|---|
| A `UserVolumeConfig` or `ExistingVolumeConfig` and an `ExternalVolumeConfig` with one name. Repair it before the update, see below. | Give the `ExternalVolumeConfig` another name. Change what uses it by that name or by its path under `/var/mnt`. |
| An `ExtensionServiceConfig` with a `name` that holds more than `a-z`, `0-9`, `-` and `_` | The name of the extension service, which holds only those characters. |
| An extension service's configuration file with a `mountPath` such as `etc/x`, `/etc/./x` or `/etc/x/` | The shortest path from `/`, such as `/etc/x`: no `.` or `..` part, no `//`, no `/` at the end, and no second file on that path. |
| Two `mountPath`s of one service, one under the other, such as `/etc/a` and `/etc/a/b` | Two paths beside each other, such as `/etc/a` and `/etc/b`. |
| A `KubeAuthorizerConfig` with a `name` such as `Bad_Name` | A name such as `bad-name`. |
| A `KubeAuthorizerConfig` of type `Webhook` with `connectionInfo.type: KubeConfigFile` | No replacement before Talos v1.15. See below. |
| The API server argument `authentication-token-webhook-config-file` in a `KubeAPIServerConfig` | Remove it, and every other `authentication-token-webhook-` argument, once you know that nobody signs in through that webhook. See below. |
| A `BGPInstanceConfig` neighbor with a `holdTime` such as `1s` or `3500ms` | `0s`, or whole seconds from `3s` to `65535s`. |
| A container that names one container twice in `dependsOn.containers` | Name it once. |
| A container mount that names a read-only external or existing volume, without the `ro` option | Add `ro` to that mount's `options`. If `rw` is there, `ro` takes its place. |
| A volume size of `NaN%`. Repair it before the update, see below. | A real size, such as `100%`. |
| A document with a `kind` or a `name` and nothing else but a `version`, without an `apiVersion`. It was saved, and no release held it. | Write a complete document, with `apiVersion`, `kind` and its fields and no `version` line, or remove it. |
| A key written `~`, `null` or `!!null` in a mapping where it was saved, such as `machine.sysctls`. No release held its entry. A delete directive under a null key is refused too; write the key in quotes, which deletes the same entry. | Write the key in quotes if you mean that text, or remove the entry. |

**Repair two of them before the update.** With one name for two volumes, or with a size of `NaN%`, the new
library cannot load the configuration at all. The new server then cannot read a machine that runs it, so
Bronzeward cannot apply a repair to it. The library check reads no machine: look at each machine's own
configuration for these two with `talosctl`, before you replace the servers. If you find one after the update,
[go back](#roll-back), or repair the configuration on the machine with `talosctl`.

**An authorizer that needs a kubeconfig file** has no replacement before Talos v1.15. `InClusterConfig` is none:
both libraries accept it, but the API server does not start with it. **Do not just remove the authorizer:** it
decides who may do what. Look first at what the webhook allows and refuses today. The API server asks the
authorizers in the order of their documents. A webhook that is not the last can refuse what a later authorizer
allows, and without it those requests pass. If you need it, stay on your present
Bronzeward release.

**The token webhook argument:** if anyone signs in that way, stay on your present Bronzeward release.

**Lists in two layers.** For a container's `args` and `entrypoint`, a v1.14 machine adds a later list to the
earlier one, and the new library replaces it. Keep the whole list in one layer; the imported configuration of a
machine counts as a layer.

**What changes without a refusal:**

- A few settings that a v1.14 machine refuses now pass publication and fail at the apply, such as `grow` on a
  whole-disk user volume, or a volume selector that names `system_disk`.
- A machine whose configuration was split into fragments can show "pending" after the next publication,
  although you changed nothing. The new library writes some values with quotes. An apply clears it and changes
  no setting.

## Roll back

There is no downgrade ([§11](../../spec/persistence-api.md#11-migrations) item 5): the schema stays
as it is. To go back one release, start the previous release's servers, as
[Update without a stop](#update-without-a-stop) says. Before you go back to `v0.1.0-alpha.2`, check that no
cluster is set to Talos v1.15: that release knows only v1.14, and going back with such a cluster is not tested.
To go back further, or across a schema change
between builds made before the first published release, restore the backup of step 1:

1. Stop every instance.
2. Restore the database from step 1, and OpenBao or the credential store only from the same matched
   set, as
   [Recovery: restoring from a backup](../recovery.md#restoring-from-a-backup) describes.
3. Start one instance of the older binary with `serve -recovery-start`, and follow that page to the
   end. A restore always enters recovery mode. Everything after the backup is lost, and each
   machine is accounted before normal service resumes.

Bronzeward adds no migration tooling. A client rolls back by installing the older client, as long
as the server still serves the API revision it needs.
