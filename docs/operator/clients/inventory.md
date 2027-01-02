# Journey: read the inventory, and record one machine

**You want** to see which clusters and machines the installation knows, how each machine's
configuration compares with what was applied, and to record one machine that is missing.

**You need** at least one role to read: `viewer`, `author`, `publisher`, `warden` or
`admin`. A credential with none is refused. Recording a machine needs the `warden` role; an
automation token, which never holds it, needs `author` and the `inventory` permission.

A cluster the installation does not know yet comes first: [connect it](connect-a-cluster.md).

Words such as Desired, Applied, Observed, drift and frozen are in [the word list](terms.md); the
table "Read the columns" below also says what each column shows.

## Read the machines

**Command line.** Each list shows one page. `--all` reads every page, and `--cluster` limits the machine
list to one cluster, given by its ID (the first column of `cluster list`; a name is refused here). [Contexts](contexts.md) and the
[reference](cli-reference.md#machine-list) hold the flags.

```bash {.bw-run}
bronzewardctl cluster list
bronzewardctl machine list
```

```text
CLUSTER  NAME  ENDPOINT  CONTRACT  TALOS CLUSTER ID
MACHINE  ENDPOINT  TALOS  DESIRED  APPLIED (SOURCE)  OBSERVED  STATE
Health is not checked in this installation.
```

With nothing recorded, the lists print their column names and no rows, and the machine list adds
"Health is not checked in this installation." With machines recorded, each row looks like this
(shortened identifiers; the dots are not output). The `text` blocks on this page show the shape of
the output, read from the source. This page does not claim that a run printed them.

```text
MACHINE        ENDPOINT         TALOS             DESIRED       APPLIED (SOURCE)          OBSERVED           STATE
mch_k2p…7xqa   10.55.0.2:50000  v1.14.5, 2m0s ago  rel_fgqv…j6m  rel_fgqv…j6m (operation)  =applied, 2m0s ago  last read matched what was applied
mch_w4ze…n3fa  10.55.0.3:50000  v1.14.5, 5m0s ago  rel_fgqv…j6m  rel_fgqv…j6m (operation)  differs from applied, 5m0s ago  changed on the machine, frozen
```

The command line prints the age as a duration with seconds, such as `2m0s ago`, and prints `-` in
the State column when no state applies. The web page words a machine's state as described below.

**Web.** Steps:

<!-- bw-web-steps: inventory-1 -->

1. Open **Machines** in the left navigation (the first page after you sign in is **Clusters**). The page lists
   one row for each machine: machine, endpoint, Talos, node, desired, applied (source), observed and state.
2. Narrow the list with the **Cluster:** and **State:** menus. The state menu offers "Changed on the
   machine", "Frozen", "Release not applied yet", "Last read matched what was applied" and "Not
   adopted yet". The counts above the list, such as "1 changed on the machine", narrow it too. On a
   changed row, press **Decide on the change**.
3. Press a machine's name to open it, and **Clusters** in the navigation to see the clusters: name,
   state (the worst state of its machines), machine count, next step and Kubernetes endpoint. A
   cluster's page shows its machines and its open drafts, then **About this cluster** with its
   endpoint and the Talos version its configuration is written for. Above the machines it says that
   version again, with how many machines run which version; the sentence "Machines run …" opens the
   Machines page for that cluster. Under its machines it names those that leave a Kubernetes image to
   the default of their Talos, which [an upgrade of Talos changes](../limits.md#behaviour-to-know). A
   person with the `warden` role also sees the cluster's **Talos access** line.
4. The page ends with "Health is not checked."

## Read the columns, and what they do not establish

| Column | It says | It does not establish |
|---|---|---|
| Talos | the Talos version the machine's endpoint answered to the latest-begun read that got one, and how long ago that was recorded; "not read" where none did | that the machine runs it now |
| Desired | the release the installation wants this machine to run | that anything was sent to the machine |
| Applied (source) | the release the installation recorded as applied, and how it got there (an operation, or an adoption) | that the machine still runs it |
| Observed | how the last configuration read compares: "= applied", "= desired" or "differs from the release applied", and how long ago | that the machine is healthy. It compares configuration only. |
| State | the state that the cluster's page shows for the machine, such as "Changed on the machine" (an open drift record), "Release not applied yet", "Adopted" (the selected release is the adopted one: adopting sent nothing) or "Up to date". "Frozen" also stands beside another state, and "Differs in form only (comments and encoding)" under it | that the machine is healthy. The **State:** menu filters on recorded facts, so a row that it finds can show another state |

A read that "differs from the release applied" equals neither the applied nor the desired release. With
no applied release it says "differs from the release desired", and with neither release "nothing to
compare with". The command line says "differs from applied", "differs from desired" or `-`. Where the state is
"Changed on the machine", the open drift record holds the difference: the machine's page and `bronzewardctl
status` show it. A read can also differ with no such record, for example while an operation holds the machine or
where there is no release to compare with. A match is never a health result, and a time such as "5m ago" is the
age of the last read, not the age of the machine.

`machine show` also has a line "Versions" with two numbers of the cluster's
[versions](publication.md). **Should run** is the version of the Desired release. **Runs** is that
same number where no release waits to be applied, and else the number of the applied release. It
reads "as imported" where a release waits to be applied on an adopted machine that nothing was
applied to since, and "not known" where Bronzeward has applied and adopted nothing. Neither number
says that the machine was read just now.

## The Talos version a machine runs

A read of a machine asks for its Talos version. Bronzeward shows the one from the read that began
latest and got a version, with the time that read was recorded: a later read that got none leaves
both as they were.

- `machine show`, and the machine's web page, say "Runs Talos v1.14.5, read at <date and time>.",
  or "No read of its Talos version recorded."
- `machine list`, and the **Machines** web page, have the Talos column.
- `cluster show`, and the cluster's web page, say for example "Configuration written for Talos v1.14.
  Machines run v1.15 (1) and v1.14 (4).". Where some machines have a recorded version and two have
  none, "Not read: 2." follows. Where the cluster has machines and none has a recorded version, the
  second sentence is "No Talos version read from its machines yet." A cluster with no machine has
  the first sentence alone.

These commands and pages start no read of a machine. A machine is read when Bronzeward adopts,
applies or publishes for it, and on its checks for drift, so the time beside a version can be old. A
newer read that got no Talos version keeps the older version. A version other than the one the
configuration is written for is shown as it is, with no warning. With a server from before this, the
clients leave out the running Talos version and the counts per minor version. `cluster show -o json`
answers the cluster alone, without the counts.

Read one machine and its history with `machine show`, `machine observations` and `machine
timeline`. Every command that takes a `<machine>` accepts its name as well as its ID. The
command reads the machine list once and matches the name across the clusters you can read.
`--cluster` (a cluster's name or ID) narrows that match: a name that two clusters hold is refused
without it. An ID is sent as it is, and `--cluster` given with an ID is a usage error. So are
`plan list`, `operation list` and `import status` given `--cluster` and no `--machine`. The web
pages link machines by ID.

## Record one machine

Use this for a machine that is not recorded yet in a cluster that is. Recording a machine is a
`warden` act. The node's own identity must be read first: `--smbios-uuid` where the node reports
one, else `--talos-node-id` (the reference says how to read each from the node, and that a node
that reports a UUID and is recorded by node ID is refused later).

**Command line:**

```bash {.bw-run .bw-db}
bronzewardctl machine add --cluster <cluster> --talos-node-id <node id> --platform metal --talos-endpoint 10.55.0.3
```

```text
Machine <name or ID> recorded in cluster <ID> (<name>). Endpoint 10.55.0.3:50000.
Next: supply the cluster's first key (cluster first-key), then import its configuration.
```

The endpoint is an IP address, with the port 50000 unless you give one.

**Web.** Steps:

<!-- bw-web-steps: inventory-2 -->

1. Open **Machines** and press **Add machine**. The button is absent or off for a person without
   `warden`, with the reason.
2. Choose the cluster. Fill in **Talos node ID:**, **Platform:** and **Talos endpoint:**.
3. Press the form's **Add machine** button. The form then says "Machine" and the machine's name
   as a link, "recorded in cluster" and its identifier, the endpoint, and the next step; it does
   not open the machine's page. Press the link to open it. A refusal shows in the same place.

A recorded machine is not yet managed: it has no desired or applied release. The web list shows "Not
imported" for it; the command line shows `-` in the State column. Recording does not read or
change the node.

## Refusals you can meet

- A person without `warden` is refused with the roles the route needs: "Needs one of the roles
  [warden admin]." The command line adds "You are signed in as `<name>`."
- An automation token that holds `author` and lacks the `inventory` permission is refused: "This
  credential lacks the permission inventory this route needs." An operator grants it with the
  server-side token command (`-permissions inventory`).
- A name another machine holds is refused as `name-in-use`; the line names the machine that holds it.

This page has no screenshot of its own. The Machines list as a viewer sees it, with two machines
and no drift flag, is in the [web quick start](quick-start-web.md). A list with a changed-on-the-machine
flag, and the Clusters list with a cluster in it, were not captured.

## Get an administrator talosconfig

A person with the `warden` role of a cluster, or `admin`, can have Bronzeward sign an administrator
talosconfig for it, for `talosctl`. An automation token cannot.

**The file gives full Talos administrator access to the cluster's nodes until it expires, and nothing
revokes it.** Keep it as you keep a private key, ask for no longer than you need, and delete it when
you are done. Bronzeward keeps no copy: each file it hands out is signed anew and recorded in the
audit trail, and a lost request that is repeated is not handed the same file twice.

**Command line:**

```bash
bronzewardctl cluster talosconfig <cluster> --out ./talosconfig --lifetime 8h
talosctl --talosconfig ./talosconfig --nodes <node address> version
```

`--out` is required and names a file that does not exist; the command creates it readable by you
alone and prints none of it. Without `--lifetime` the certificate lasts the server's default, at most
24 hours. Where the output says the file names no Talos address, give one to `talosctl` with `-e`.
The [reference](cli-reference.md#cluster-talosconfig) holds the flags.

**Web:** open **Clusters**, press the cluster's name, and in **Administrator access** give the
hours, or leave them empty, and press **Download talosconfig**. The page asks your browser to save
`talosconfig-<cluster>` where it saves downloads, readable as your browser makes its downloads:
move it somewhere private. The page cannot see whether the browser kept it: where the file is not
there, press the button again. The Enter key in the hours field presses neither button.

Where the answer is lost, or the file cannot be saved, the command and the page say that a file may
have been handed out. It stays valid until it expires. Ask again for a new one.

A refusal says what to do: a lifetime above the server's maximum or past the end of the cluster's CA
certificate is refused, never shortened; a cluster whose key Bronzeward does not hold needs a
[first key](connect-a-cluster.md) again.

## Get an administrator kubeconfig

A person with the `warden` role of a cluster, or `admin`, can have Bronzeward sign an administrator
kubeconfig for it, for `kubectl`. An automation token cannot.

**The file gives full Kubernetes administrator access to the cluster until it expires, whatever the
cluster's role bindings say, and nothing revokes it.** Its certificate is of the group
`system:masters`. Keep it and delete it as you do a talosconfig above; the same holds for the
lifetime, for a lost answer and for the refusals of a lifetime.

**Command line:**

```bash
bronzewardctl cluster kubeconfig <cluster> --out ./kubeconfig --lifetime 8h
kubectl --kubeconfig ./kubeconfig get nodes
```

The [reference](cli-reference.md#cluster-kubeconfig) holds the flags. **Web:** the same panel,
**Administrator access**, has **Download kubeconfig**, which saves `kubeconfig-<cluster>`.

The file's `server` is the endpoint recorded for the cluster. Where your machine cannot reach it,
edit `server` in the file; the new address must be one the API server's certificate names.

The cluster's audit log shows the user as `bronzeward:` and the id of the handout's act, which
Bronzeward's audit trail lists with the person who asked.

Bronzeward signs the file from the cluster's Kubernetes CA. Where the cluster's
[first key](connect-a-cluster.md) did not hold it, the refusal says to supply one that does: a
secrets bundle, a control plane machine configuration or a talosconfig.

Next: [edit fragments, profiles and assignments](editing.md).
