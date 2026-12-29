# Journey: share a fragment between clusters

**You want** one fragment, or one profile, that several clusters use, without any cluster receiving
a change it has not read. The shared copy lives in a **library**. A cluster follows it by
**adopting** it in a draft of its own, and the change then appears in that cluster's own plan, the
same as any other change. Editing a draft is [another journey](editing.md), publishing is
[a third](publication.md), and applying is [a fourth](plan-and-approval.md). Other words of the guide
are in [the word list](terms.md).

**You need** the `author` role to edit and adopt in a draft, and the `publisher` role to publish
it. Reading needs at least one role. A fragment that holds a secret cannot be shared: it stays in
one cluster.

The rules this page rests on:

- Publishing a shared fragment moves **your cluster** to the new revision and no other cluster.
- Another cluster reads the change only when its own draft adopts it. Until then its releases keep
  the revision it had adopted, and its plans hold nothing of the newer one.
- Before you publish, `draft impact` lists the machines of your cluster that gain, lose or keep a
  revision, and the other clusters that stay on their revision. After you publish,
  `fragment uses` lists the clusters you may see that use the name, a page at a time (`--all`
  for every page), and with `--behind` those that are not on the library's current revision.
- One apply is for one cluster. Nothing on this page chooses, plans or approves anything for a
  second cluster.

To see which text gives a machine each value, and what that text beats, read
[why a machine has another value](configuration.md).

## Command line

The blocks below run in order. The first is cluster A, which publishes the shared fragment
`ntp` from a draft whose machine is imported. The second is cluster B, which adopts it, selects it
for a machine and publishes. Flags are in the [reference](cli-reference.md#fragment-set).
`--contract` is the Talos version the shared fragment is made for. The first revision of a shared name needs
it; a later revision of the name names the same version or leaves it out.

```bash {.bw-run .bw-db}
bronzewardctl fragment set ntp --draft <draft> --layer global --file ntp.yaml --library --contract v1.14
bronzewardctl draft impact <draft>
bronzewardctl publish <draft>
```

```bash {.bw-run .bw-db}
bronzewardctl fragment adopt ntp --draft <draft>
bronzewardctl assignment set <machine> --draft <draft> --fragment global=ntp --base <asr_ ID>
bronzewardctl draft impact <draft>
bronzewardctl publish <draft>
```

B's machine already has a published assignment here, so its `assignment set` names the revision
you read (`--base <asr_ ID>`, the current revision `assignment show` prints). Leave `--base` out
where the machine has no published assignment.

Later, cluster A changes the shared fragment in a new draft. `draft impact` lists cluster B as
staying on its revision, and publishing moves A and no other cluster. The fragment is published
now, so the write names the revision your new text was written from. A write without `--base`, or
with an older one, saves nothing, so a change someone else published meanwhile is not
overwritten, and its refusal names the fragment's head ID. `bronzewardctl fragment show <head ID>`
prints the current revision ID and the command that shows that revision's text: change that text,
and give the revision ID as `--base`.

Cluster A also follows `ntp`, and publishing the change moves it to the new revision, so the write
names the revision A follows as well: `--following <frv_ ID>`, the revision `fragment uses ntp --all`
prints in A's row with `-` under `VIA`. A write without `--following`, or with an older one, saves nothing, so an adoption of
A that another publication moved meanwhile is not replaced. Leave `--following` out where the cluster
follows no revision of the name.

```bash {.bw-run .bw-db}
bronzewardctl fragment set ntp --draft <draft> --layer global --file ntp.yaml --library --base <frv_ ID> --following <frv_ ID>
bronzewardctl draft impact <draft>
bronzewardctl publish <draft>
```

Any cluster can now list who is behind. B is listed until its own draft adopts the new revision.

```bash {.bw-run .bw-db}
bronzewardctl fragment uses ntp --behind
```

`fragment adopt` prints the machines of the draft's cluster it reaches. `--revision <frv_ ID>`
adopts an older revision than the head. `--remove` stops following the name, and `fragment detach`
copies the adopted revision into the cluster as its own fragment and stops following. Each of the
three takes `--following <frv_ ID>`, the revision `fragment uses <name> --all` prints in your cluster's row
with `-` under `VIA`, and is refused where your cluster follows another revision now; leave it out
where your cluster follows none, as in the first `fragment adopt` above. A profile of
your cluster that pins the name keeps its pin: set it again to use the new revision. `profile set`,
`profile adopt`, `profile detach` and `profile uses` do the same for a shared profile.

## Web

Steps:

<!-- bw-web-steps: shared-fragments -->

1. Open a draft and its **Change** step, then its **Shared names** panel, and press **Show shared names** in the panel's title bar. Each shared
   fragment and profile shows what this cluster uses of it: the revision it follows and whether
   that is behind the library's.
2. Read **What the shared entries reach** on the draft's **Change** step. For each shared entry of the draft it
   lists the machines of this cluster that gain, lose or keep a revision, and the other clusters
   that stay as they are.
3. Open a shared fragment or profile from the lists. Its page shows **Clusters using this fragment**
   with the revision each is on and whether it is behind the library's. The page changes no
   cluster.

Beside a name, **Adopt** records in this draft that the cluster follows it at its current revision,
and **Stop following** records that it no longer does. Each says what it records before the press,
and nothing changes for any machine until the draft is published.

When a release moves a shared name, [the apply page](plan-and-approval.md) lists it above the
machines, with the machines of this cluster it reaches, and names the other clusters behind it as
information only.

## What this page does not establish

- The command blocks run against a disposable server with a stand-in for each Talos node. They
  show that the commands do what this page says on the server; they do not apply a release made
  from an adoption to a real node. That run has not been made.
- A shared change is never applied to a cluster that has not adopted it. The page shows that this
  holds in the plans of the cluster, which is where an operator reads it; it does not read what a
  machine runs.
- The web steps have a browser case each against recorded server answers, not against a server with
  two clusters.

Next: [apply the release](plan-and-approval.md).
