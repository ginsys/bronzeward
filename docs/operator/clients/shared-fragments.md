# Journey: share a fragment between clusters

A **fragment** is a named piece of Talos configuration, written as text. A **profile** is a named
list of fragments, each at one fixed revision. The shared copy of either one lives in the
**library**. Saving it there makes a new **revision**. A cluster uses a shared fragment or profile
only after a draft of that cluster **adopts** it and the draft is published.

**You want** one fragment, or one profile, that several clusters use, without any cluster receiving
a change it has not read. Editing a draft is [another journey](editing.md), publishing is
[a third](publication.md), and applying is [a fourth](plan-and-approval.md). Other words of the guide
are in [the word list](terms.md).

**You need** the `author` role on the whole installation to save in the library (a service needs
`publisher` there), and `author` on the cluster to adopt in its draft. You need the `publisher` role to publish. Reading needs at least one role.
A fragment that holds a secret cannot be shared: it stays in one cluster.

The rules this page rests on:

- Saving in the library changes no machine and no cluster.
- A cluster takes a newer revision only when its own draft adopts it.
- A profile keeps the fragment revision it holds until the profile is saved again.
- Before you publish, `draft impact` lists the machines of your cluster that gain, lose or keep a
  revision, and the other clusters that stay on their revision. After you publish,
  `fragment uses` lists the clusters you may see that use the name, a page at a time (`--all`
  for every page), and with `--behind` those that are not on the library's current revision.
- One apply is for one cluster. Nothing on this page chooses, plans or approves anything for a
  second cluster.

To see which text gives a machine each value, and what that text beats, read
[why a machine has another value](configuration.md).

## Command line

The blocks below run in order. Flags are in the [reference](cli-reference.md#fragment-save).

Save a new fragment, and a profile that holds it. `--contract` is the Talos version the fragment is
made for. The first revision of a name needs it; a later one names the same version or leaves it
out. `fragment save` runs on Linux only.

```bash {.bw-run .bw-db}
bronzewardctl fragment save ntp --file ntp.yaml --contract v1.14
bronzewardctl profile save base --fragments ntp
bronzewardctl fragment list
```

Then a cluster adopts the fragment in a draft of its own, selects it for a machine and publishes.
Each further cluster does the same with its own draft.

```bash {.bw-run .bw-db}
bronzewardctl fragment adopt ntp --draft <draft>
bronzewardctl assignment set <machine> --draft <draft> --fragment global=ntp --base <asr_ ID>
bronzewardctl draft impact <draft>
bronzewardctl publish <draft>
```

The machine here already has a published assignment, so `assignment set` names the revision you
read (`--base <asr_ ID>`, the current revision `assignment show` prints). Leave `--base` out where
the machine has no published assignment. `assignment set` replaces what the machine selects, so name
there every profile and fragment it is to keep.

To change the fragment, read its current text. The command also prints the revision ID of that
text. Add `> ntp.yaml` to write the text to the file.

```bash {.bw-run .bw-db}
bronzewardctl fragment show ntp --document
```

Change the file, then save it. `--base` is the revision ID you read. A save without it, or with an
older one, saves nothing, so what another person saved meanwhile is not overwritten. `--profile`
saves the profile with the new revision in the same step, all or nothing. Give it once for each
profile.

```bash {.bw-run .bw-db}
bronzewardctl fragment save ntp --file ntp.yaml --base <frv_ ID> --profile base
```

The cluster is still on the revision it adopted. List who is behind:

```bash {.bw-run .bw-db}
bronzewardctl fragment uses ntp --behind
```

It takes the newer revision in a new draft. `--following` is the revision it follows now, which
`fragment uses ntp --all` prints in the cluster's row with `-` under `VIA`.

```bash {.bw-run .bw-db}
bronzewardctl fragment adopt ntp --draft <draft> --following <frv_ ID>
bronzewardctl draft impact <draft>
bronzewardctl publish <draft>
```

To take a profile or a fragment out of the library, name the revision you read. No machine changes.
A cluster that adopted it keeps its revision, and a profile that holds the fragment keeps it too.
To bring a name back, save it again without `--base`.

```bash {.bw-run .bw-db}
bronzewardctl profile show base
bronzewardctl profile rm base --base <prv_ ID>
bronzewardctl fragment show ntp
bronzewardctl fragment rm ntp --base <frv_ ID>
```

`fragment rm` and `profile rm` with `--draft` do something else: they remove the cluster's own
fragment or profile in that draft.

`fragment adopt` prints the machines of the draft's cluster it reaches. `--revision <frv_ ID>`
adopts an older revision than the newest. `--remove` stops following the name, and `fragment detach`
copies the adopted revision into the cluster as its own fragment and stops following. Each of the
three takes `--following <frv_ ID>`, the revision `fragment uses <name> --all` prints in your cluster's row
with `-` under `VIA`, and is refused where your cluster follows another revision now; leave it out
where your cluster follows none, as in the first `fragment adopt` above. A profile of
your cluster that pins the name keeps its pin: set it again to use the new revision. `profile adopt`,
`profile detach` and `profile uses` do the same for a shared profile.

A draft can still hold a shared entry, for example one written by an earlier web console or
`bronzewardctl`. `fragment save` and `fragment rm` leave it as it is. `fragment adopt`, with or
without `--remove`, and `fragment detach` with that draft and name can replace or drop it. The same
holds for `profile save`, `profile rm`, `profile adopt` and `profile detach`. Open it on the
draft's page in the web console to change or remove it, or publish or discard the draft. Where the
name was saved in the library since, publishing is refused: discard the draft and make the
cluster's changes in a new one.

## Web

To save a shared fragment:

<!-- bw-web-steps: shared-fragments-1 -->

1. Open **Library** in the navigation. It lists the shared profiles and fragments. Press
   **New fragment**.
2. Type the **Name:** and choose the **Talos version**. The page chooses it for you where the list
   has only one, or where every cluster that you see has the same one and the list has it. Under
   **Choose a document**, press a kind, such as **DummyLinkConfig**, fill in its fields and press
   **Add this document**. Press **Save**. The page says which version it saved, and that no machine
   has changed.
3. To make a profile of it, press **New profile** on the **Library**. Type the **Name:**, press
   **Add** beside the fragment and press **Save**. The save needs API revision 59.
4. To change the fragment, open its name from the **Library**. Change a field, or press
   **Edit as text** and change the text. Press **Save**.
   The page says the new version. From API revision 61, **Profiles that hold it** names each profile
   with the version it holds. A ticked library profile is saved with the fragment; clear its tick
   and it keeps the older version.

No secret belongs in the library. Where the server refuses your text, it stores nothing, and the text
stays on the page until you leave it.

To use a shared entry in a cluster:

<!-- bw-web-steps: shared-fragments-2 -->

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
- The web steps that use a shared entry in a cluster have a browser case each against recorded
  server answers, not against a server with two clusters.

Next: [apply the release](plan-and-approval.md).
