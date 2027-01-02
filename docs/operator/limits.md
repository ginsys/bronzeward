# Limits of this version

Bronzeward controls the configuration of an existing cluster, within the limits below. It makes no
production-readiness claim. The authoritative lists are the acceptance plan's
[§8 Not covered](../spec/acceptance-plan.md#8-not-covered-by-the-poc) and
[§9 Limits](../spec/acceptance-plan.md#9-limits).

## The profile and versions

One profile, selected in [design §7.7](../design/Talos_Configuration_and_Machine_Management_Design.md):
PostgreSQL, and OpenBao KV v2 with Transit, both run by you, each as a single instance. No other
database or provider is supported.

The fixture pins, in [`fixtures/versions.env`](../../fixtures/versions.env):

| Component | Version |
|---|---|
| Talos | v1.14.7 |
| Kubernetes | 1.36.2 |
| OpenBao | 2.6.6, by digest |
| PostgreSQL | `postgres:17-alpine`, by digest |

Its cluster is one control plane and one worker, in containers: no reboot, no disks, no installer.
Results hold for that topology only. A cluster can also have Talos v1.15; the fixture does not run it, and [one run on disposable nodes](../design/research/20261230-talos-115-clusters.md) records what was tested there. Results recorded before the move to v1.14.5 are from Talos v1.13.6 and say so; results recorded before the move to v1.14.7 are from v1.14.5 and say so; the fixture now runs v1.14.7.

## Not covered

- Enrolling new machines, resetting or reusing them, and bootstrapping a cluster.
- Upgrades. Bronzeward never upgrades Talos, and the Upgrade/LifecycleClient path is deferred, so the
  E3 compatibility evidence is not complete E3
  ([specification review §8](../design/research/20260927-poc-specification-review.md)).
- Changing the Talos version of an existing cluster in Bronzeward. A machine of a v1.14 cluster can run
  v1.15: [what Bronzeward then asks](#behaviour-to-know). A real upgrade of a machine has not been tested
  with Bronzeward yet. [The design of the change](../design/talos-version-move.md) says how the change of
  the cluster's version is to work.
- Remote transports, and recovery of a managed cluster's etcd.
- Applying to a control plane: the acceptance tests applied only to worker machines, and applying to a
  control plane machine was not covered by them. The console's apply page labels each machine as a control
  plane or a worker and lets you choose a control plane; it says this limit when you do, and the server does
  not refuse it. Machines are applied one at a time, in an order the controller does not promise. A plan
  that is still proposed or approved at its expiry time, by default 24 hours after it was made, expires then;
  the apply page shows each plan's own expiry.
- Any apply mode but `no-reboot`, and a rollout of more than one machine at a time.
- A bounded `Ignore` drift policy.
- SQLite, MySQL and MariaDB; replicated or pooled PostgreSQL or OpenBao; physical backups and
  point-in-time restore.

## Behaviour to know

- **A machine may run a newer Talos version than its cluster.** Bronzeward publishes for it and applies
  to it when its configuration names the Kubernetes images: the kubelet, and on a control plane also the
  API server, controller manager, scheduler and proxy that are switched on. Name them and apply before
  you upgrade the machine, because Talos fills an unnamed image with its own newer version. A
  cluster's page and `bronzewardctl cluster show` name the machines that leave one unnamed, judged on
  what each holds: what was last applied, or the import that was last adopted, whichever came later,
  and before both its newest import. It also
  refuses a Kubernetes version that the machine's Talos does not take. An older machine, or a version
  that Bronzeward does not support, is refused as before. A name that a machine's last published
  configuration has cannot be taken away; you can change its version. Where that published
  configuration cannot be shown, Bronzeward knows none of its names and does not refuse.
- **Where Bronzeward cannot tell which images a machine's configuration names, check them on the
  machine** before you upgrade its Talos. An imported configuration with a YAML merge key is one such
  case. `talosctl -n <address> get machineconfig v1alpha1 -o jsonpath='{.spec}'`
  prints the configuration in use, with its secrets: do not paste or keep the output. The kubelet's
  image is `machine.kubelet.image`,
  or `image` in the `KubeletConfig` document. On a control plane also look at
  `cluster.apiServer.image`, `cluster.controllerManager.image`, `cluster.scheduler.image` and
  `cluster.proxy.image`, or `image` in the `KubeAPIServerConfig`, `KubeControllerManagerConfig`,
  `KubeSchedulerConfig` and `KubeProxyConfig` documents. A later version, published and applied for
  another reason, can make the configuration readable to Bronzeward again.
- **Read the running Kubernetes version before you name one after a Talos upgrade.** A machine that you
  upgraded without a named kubelet runs a newer one. The refusal names a version that is not read from
  the machine: at publication, the one that the machines of the draft name, or the default of the
  cluster's Talos version; at apply, the one that the release records. Following it can move that
  machine's kubelet back.
- **A stored text has three limits.** A text with YAML aliases writes out to at most 512 KiB; the
  paths of all keys and list items of any text, with the indentation of its further lines, come to
  at most 4 MiB, so a very long list is refused too; and lists and blocks nest at most 128 deep. A
  text over one is refused with `text-too-large` or `text-too-deep`
  ([compilation §2.3](../spec/compilation.md#23-pipeline), step 2). A text within them can still
  make the server use much memory: the most measured, for 170,000 entries under `machine.certSANs`
  (332 KiB of text), was about 410 MiB.
- **Losing a role does not withdraw approvals.** An approval stays valid after its approver leaves
  the group that gave them `warden`. Revoke the approval (`POST /approvals/{id}/revocations`) or the identity
  (`POST /identity-revocations`) when someone loses the role. A standing approval rule is the
  exception: it ends, with the plans it approved that are not committed, when a request of its author
  shows the role gone; until then it keeps approving, so revoke the rule to end it at once
  ([persistence and API](../spec/persistence-api.md#1033-standing-approval-rules)).
- **Identity revocation is permanent.** A revoked subject is refused for good, including on
  retries. A mistaken revocation is corrected only by giving that person a new subject at the
  identity provider.
- **The configuration digest is unkeyed.** Bronzeward records a plain SHA-256 of each whole machine
  configuration. For a configuration without generated key material, that digest lets anyone who
  can read it test guesses of the configuration offline. This was accepted when the proof of concept
  was built and has not been assessed further.
- **No late-landing bound.** A request that was sent but whose response was lost may still land
  later; a measured one landed 26 to 28 s after its send. No upper bound was adopted, so accounting
  for such an attempt stays an `admin` decision after the settle floor. A later landing is
  found as drift only if it leaves the configuration different from Applied
  ([recovery](recovery.md#account-for-an-attempt-with-no-response)).
- **A hide withholds, it does not erase.** A hidden copy's value stays stored and in backups, stays
  in fragment text and refused-publication messages that quote it, and answers already read are not
  recalled. A restore to before the hide removes it, and nothing reports that
  ([protected import](clients/protected-import.md#a-secret-found-after-the-import-hide-the-stored-copy)).
- **Leak scanning is exact-copy.** The checks that no secret value leaked look for exact copies of
  each value only.
- **A credential in a field that Talos does not mark is not hidden by itself.** It is stored as text
  and shown in the review and the diff, unless you mark the value as secret
  ([editing](clients/editing.md)). The diff may also hide an older value beside a redacted one. A
  form shows the value too, except in a field that the web client lists as secret. This holds for
  v1.14 and v1.15. Two examples:
  - a password or token written in the user information or the query string of the `url` of a
    `KubeExternalManifestConfig`, or of an entry of `cluster.externalCloudProvider.manifests`;
  - a value of an environment variable: in the `env` of a `KubeAPIServerConfig`,
    `KubeControllerManagerConfig` or `KubeSchedulerConfig`, in the `configuration` of a
    `KubeCredentialProviderConfig`, in the `environment` of an `ExtensionServiceConfig` or a
    `ContainerConfig`, in the `variables` of an `EnvironmentConfig`, or in `machine.env`.

  Where the document has `headers`, as a `KubeExternalManifestConfig` does, put the download's
  credential there and mark it: the form takes no plain value in a header, but a header written in
  the text editor without a mark is shown like any other value. A shared fragment holds no secret:
  keep such a value in a cluster's own fragment.
- **A scenario shows only the paths it drove.**

## Gaps the specification review recorded

The specification review's §10 lists the contracts that were open when it was written, with their
owners ([specification review](../design/research/20260927-poc-specification-review.md)). Some have
been filled since.
