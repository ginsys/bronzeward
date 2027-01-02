# A cluster that moves to a newer Talos version

How a cluster that Bronzeward manages on Talos v1.14 becomes a v1.15 cluster. It builds on
[steps 4 to 6 of the way of working](way-of-working.md#step-4-save-a-version) and changes none of them.
Work item: [ginsys/bronzeward#1212](https://github.com/ginsys/bronzeward/issues/1212).

Two words, used throughout:

- The **cluster's version** is the Talos version that Bronzeward writes the cluster's configuration for.
  The pages call it "Talos contract" today.
- The **running version** is what a machine answered when Bronzeward last read it.

A person moves the machines with `talosctl`. Bronzeward never does. The cluster's version changes only
when a person says so, after the machines.

## What happens, in order

| What the person does | What the pages and commands say |
| --- | --- |
| **1. Prepares.** Opens the cluster's page, presses **Move to Talos v1.15** and reads the list on top. Nothing has to be upgraded yet. | The machines that leave a Kubernetes image unnamed: name the version, save, and send it to each before it is upgraded. The machines on a Kubernetes that v1.15 does not take: upgrade Kubernetes outside Bronzeward to a version that both Talos versions take, then import them again and save, before upgrading them. The settings that name a v1.14 installer. |
| **2. Upgrades one machine** with `talosctl upgrade`. | The machine: "Runs Talos v1.15.0". The cluster: "Configuration written for v1.14. Machines run v1.15 (1) and v1.14 (4)." A version that Bronzeward does not support, such as v1.16, stays refused. |
| **3. Goes on working** for hours or days: changes, saves, sends. | Everything works as before, on both kinds of machine. A setting that only v1.15 knows is refused: "not known in Talos v1.14". |
| **4. Upgrades the rest.** | The counts move. The move page lists the machines that still run v1.14 or cannot be read. |
| **5. Moves the cluster.** On the move page, reads **What each machine would get**, then presses **Save as Talos v1.15**. | Before the press: "Nothing is sent." After it, the version list has a line "Talos v1.14 to v1.15". Machines that need a send show it as after any save. |
| **6. Uses v1.15.** | Its settings are offered. A shared fragment made for v1.14 still attaches, and the page says that the two differ ([way of working](way-of-working.md)). |

The command line shows the same two versions for a cluster and for a machine, and prints the same
refusals with the same machine names.

## The rules

**A machine takes the cluster's version or a newer one.** Bronzeward saves for, and sends to, a machine
that runs the cluster's version or a newer version that Bronzeward supports. Publication and apply do
this since [ginsys/bronzeward#1858](https://github.com/ginsys/bronzeward/pull/1858), with the conditions
on Kubernetes below. Not chosen: keeping the exact match and asking people not to change anything while
they upgrade. A publication reads every machine, so from the first upgrade to the last nothing could be
published, and nothing could be applied to an upgraded machine.

This holds because a v1.15.0 machine takes v1.14 configuration, reads it back the same and shows no
drift: [measured](#what-this-rests-on) on a worker and a control plane in containers.

**The Kubernetes version is named in the settings, and sent, first.** A machine whose configuration names no
kubelet image gets a newer kubelet from the Talos upgrade itself. Its Kubernetes changes without
anybody asking, and the kubelet can then be newer than the API server, which Kubernetes does not
support. A v1.15 machine without an image runs 1.38.0
([measured](research/20261230-talos-115-clusters.md#2-the-run-on-disposable-nodes)), while a v1.14
release records 1.37.1 for it. A control plane's API server, controller manager, scheduler and proxy
images have the same default: where the field is empty, the Talos library fills in its own Kubernetes
version (read in `pkg/machinery/config/types/v1alpha1`, not measured on a node). So Bronzeward names
every machine that leaves one of these unnamed, on the move page before the first upgrade and on the
cluster's page afterwards. The person names the version and sends it to each machine before upgrading
it: a name that waits, or is saved and not sent, has not reached the machine.

A control plane component that is switched off needs no name
([compilation §10.2](../spec/compilation.md#102-pinning-and-refusals)).

Two refusals on a save keep the names. A save that leaves one of these images unnamed for a machine
that runs a newer version than the cluster's is refused. Not chosen: refusing it also for an unnamed
machine on the cluster's version while another is newer, because that machine runs the image that its
saved version records. Whatever a machine runs, a save that takes away a name which the machine's
newest saved version has is refused: changing the Kubernetes version stays free, only taking it away is
refused, also on a cluster that never moves. A send has its own test: a saved version that
leaves one unnamed is not sent to a machine that runs a newer version than that saved version was
written for, also after the cluster has moved. Not chosen: recording the default of the version that each machine runs, because a
release would then depend on a read that is old after the next upgrade. Not chosen either: a stored
mark that a cluster was moved, because the running versions and the newest saved version say enough.

**Moving is its own act, like going back.** It saves a version with the same settings and the new
cluster's version. It is refused while a change or an import waits, also one that arrives while the
move runs: nothing written for v1.14 is left waiting under v1.15. The cluster's version changes in that
save and in nothing else. Whoever may save may move. Not chosen: a waiting change, because every
other waiting value would have to be judged against one of two versions.

**Going back keeps the cluster's version.** An older version's settings are saved for the version the
cluster has now. Not chosen: taking the older version's Talos version too, because undoing one setting
would then silently undo the move.

**Moving back is the same act**, to v1.14.

### What stops a move

Each line names the machine, and nothing is changed.

| The move is refused when | What the person does |
| --- | --- |
| a machine runs an older version than the target, or cannot be read | upgrades it, or brings it back |
| a change or an import waits | saves it, or undoes it |
| a machine's Kubernetes version is outside the target's: v1.15 does not take 1.32 | upgrades Kubernetes first, outside Bronzeward, to a version both take, and imports the machines again |
| a machine leaves a Kubernetes image unnamed, or machines would come to different Kubernetes versions | names the version the cluster runs, for all machines |
| the target version refuses a setting | changes or removes the setting |

A setting that names a v1.14 installer image is listed and does not stop the move: a later installation
would use that image, and only the person knows whether that matters.

The two versions also combine two layers differently for a few keys
([ginsys/bronzeward#1212](https://github.com/ginsys/bronzeward/issues/1212)). No separate check is
needed. Under v1.14 Bronzeward already refuses a combination where the two results differ
([compilation §10.2](../spec/compilation.md#102-pinning-and-refusals)), and the move page's comparison
shows any other difference.

### Going back and moving back

- Going back to a version from before the Kubernetes images were named is refused, naming the
  machines, because it takes the names away. The person changes the single settings instead.
- Going back to a version whose Kubernetes version v1.15 does not take is refused while a machine runs
  v1.15, also after moving back: the running version counts, not only the cluster's. The machines go
  back to v1.14 with `talosctl` first.
- Moving back is refused where a setting is one that only v1.15 knows.
- A machine whose import holds v1.15 documents, such as one **installed new** with v1.15 configuration,
  cannot be saved for v1.14. While Bronzeward holds that import as the machine's base there is no way
  back, and before the move it stops every save. A machine that is not imported is outside the save and
  stops nothing. To add a machine before the move, generate its configuration for v1.14
  (`talosctl gen config --talos-version v1.14`). Where such an import already waits, undo it, move, and
  import again.

### If an upgrade changes the configuration

Whether `talosctl upgrade` leaves a machine's configuration as it was is **not measured**. If it does
not, the machine shows drift after the upgrade, as after any change outside Bronzeward. The person
imports it again. If Bronzeward cannot save that import for v1.14, the person undoes it, moves the
cluster when every machine is upgraded, and imports it then.

## A machine that stays behind

One machine is off, broken, or stays on v1.14 for a month.

| | The move is refused (recommended) | The person confirms, and that machine gets nothing |
| --- | --- | --- |
| The other machines | go on as before, under v1.14; only v1.15-only settings wait | move to v1.15 |
| The machine left behind | still gets changes | gets no change, no fix, until it is upgraded |
| A broken or dead machine | changes nothing, see below | does not help: a save still has to read it |
| Bronzeward needs | nothing new | versions that cover a machine and cannot be sent to it, shown on every page |

Refusing costs little, because a cluster on v1.14 goes on working with upgraded machines. The other
choice cuts one machine off from every change.

A machine that cannot be read already stops every publication today, and will stop every save, with or
without a move: a publication reads each machine it covers. The remedy is to bring it back or to take
it out of the cluster, which is [step 12](way-of-working.md#step-12-add-replace-and-take-out-machines).

## Build order

Each step is one pull request with its own use. Line numbers below are of commit `945755d0a`.

### A. Show what each machine runs

- **Use:** a person sees which machines are upgraded.
- **Reads:** `observation.running_version`. No new table or column.
- **Routes:** `GET /machines` and `GET /machines/{id}` gain the running version and the time of the
  read. The machine pages and the command line show them. The cluster's page and `bronzewardctl cluster
  show` count the machines from `GET /machines`; `GET /clusters/{id}` gains nothing.
- **To settle in the build:** which observation counts; what shows for a machine that was never read;
  the counts on the cluster's page.

### B. Accept a newer machine

- **Use:** an upgraded machine no longer stops the cluster.
- **Changes:** the version test of a publication (`internal/api/publication_observation.go:73` and
  `:118`) and of an apply (`internal/api/commit.go:458`, also used when an operation is settled). No
  table; the one new route is named below. A release still records the cluster's version.
- **Specification:** [compilation §10.2](../spec/compilation.md#102-pinning-and-refusals),
  [persistence and API §6.1.1](../spec/persistence-api.md#611-publication-observations) and
  [execution and recovery §1](../spec/execution-recovery.md#1-supported-operation-and-state-values)
  state the rule for a newer machine since ginsys/bronzeward#1858.
- **Also:** a new route, `GET /clusters/{id}/unnamed-images`, by which the cluster's page and
  `bronzewardctl cluster show` name the machines that leave a Kubernetes image unnamed, and a
  publication and an apply refuse them as said above. Both also refuse a release whose Kubernetes
  version is outside what the machine's running Talos takes, so a version saved before the upgrade is
  held back.
- **To settle in the build:**
  - where the names are computed, and the test for an unnamed control plane image (the kubelet's is
    `KubeletImageUnset`);
  - that an apply makes both tests on the newest read, also a read after the plan was committed, at
    dispatch and on a retry (`internal/api/attempt.go:247`, `internal/api/commit.go:461`);
  - the refusal's words for a machine that is older. A server of the release before, beside this one,
    still asks for the same version.

### C. Move the cluster

- **Use:** the cluster becomes a v1.15 cluster.
- **Needs:** [step 4](way-of-working.md#step-4-save-a-version) and step B.
- **Routes:** `GET /clusters/{id}/changes/comparison` takes a target version, as it takes `back`.
  `POST /clusters/{id}/versions` takes a target version and no changes
  ([persistence and API §3.8](../spec/persistence-api.md#38-versions)). The version list says the move.
- **Tables:** `cluster.contract`, written only by that save's commit; the save's request holds the
  target; `release.contract` already records each version's.
- **To settle in the build:**
  - how the move's commit is ordered with a change's and an import's, so that neither passes the other:
    an import's commit takes no lock on the cluster's row today (`internal/api/runner.go:394`);
  - the command's name, and what a page reads while a move is queued;
  - that a machine whose configuration does not change is not asked to be sent again;
  - a test that moves a cluster with an imported v1.14 machine and compares the result on a v1.15 node.

## Not covered

- Upgrading a machine, and changing the Kubernetes version.
- A version after v1.15, and `InlineDataVolumeConfig`.
- Rewriting shared fragments for v1.15.
- Taking out a machine.

## What this rests on

**A v1.15.0 machine with v1.14 configuration**
([the run, and how to repeat it](research/20270101-talos-115-takes-v114-config.md)), measured on a disposable cluster in Docker: one control
plane and one worker on the v1.15.0 node image that
[`versions.env`](../../experiments/talos-115-release/versions.env) pins, created by `talosctl` v1.14.9,
so their configuration had the v1.14 layout (`cluster.etcd`, no `EtcdCAConfig` document). Each node's
own configuration was the import base, and a fragment added one node label. Bronzeward's compiler, at
commit `945755d0a`, made the output for v1.14 and for v1.15; each was sent with Bronzeward's applier in
`no-reboot` mode after a dry run. Each node took both, and Bronzeward's drift check, which ignores
trailing newlines, and its content comparison matched at once and after 60 seconds; a planted change was
reported. The two outputs of the same input were equal byte for byte. Not measured: `talosctl upgrade` itself, a machine with disks and an installer, and settings
beyond that label.

The behaviour at commit `945755d0a`, before ginsys/bronzeward#1858:

| Fact | Where |
| --- | --- |
| The cluster's version is written when the cluster is added, and nothing changes it | `internal/api/inventory.go:179`; the only other update of `cluster` is `internal/api/changes.go:212` |
| A publication covers every machine that has an import | `internal/api/pipeline.go:181` |
| It refuses a machine that cannot be read, or runs another minor version | `internal/api/publication_observation.go:90` and `:105` |
| An apply refuses another minor version than the release's | `internal/api/commit.go:336` |
| Machines that come to different Kubernetes versions stop a publication | `internal/api/pipeline_build.go:80` |
| Each release records its version | `internal/api/publish.go:410` |
| Saving a version is decided and not built | [persistence and API §3.8](../spec/persistence-api.md#38-versions) |
