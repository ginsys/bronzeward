# Journey: connect a cluster

**You want** to bring a cluster the installation does not know yet under management, by giving its
talosconfig file.

**You need** the `warden` role and a person signed in, not an automation token, and the cluster's
talosconfig file. The Bronzeward server must reach TCP port 50000 of the cluster's machines, and your
endpoint's port where it names another: allow them where a firewall or a network policy stands between.

The installation reads the cluster's members through one endpoint of that file. This first read only reads: it records nothing. Words such as installation, context and role are in [the word list](terms.md).

**Which endpoints are tried.**

- A talosconfig holds contexts, and each context lists endpoints. You can name a context. With none,
  the current one is used.
- With no endpoint of your own, the context's endpoints are tried in order, and the first one that
  gives the cluster is used.
- An endpoint you give is the only one tried. It is an IP address, with the port 50000 unless you give
  one, or a DNS name. A name is looked up once. The page then says which address it resolved to. If the
  nodes' certificates do not list the name, the read is refused with a sentence that asks you to add
  the name to `machine.certSANs` of the control-plane machines, or to give the address of a
  control-plane node.
- A context that lists no endpoint and no endpoint given: the read stops and asks for an address.

**Command line:**

```bash {.bw-run .bw-db}
bronzewardctl cluster discover --talosconfig ./talosconfig --talos-context <name> --endpoint <host|ip[:port]>
```

`--talos-context` and `--endpoint` are optional. `cluster onboard` takes the same three options, and
also `--name` and `--kubernetes-endpoint`. With no `--endpoint`, the command tries the context's
endpoints in order. A silent endpoint costs up to about 15 seconds, so three silent endpoints cost
about 45 seconds. A failure of one endpoint moves on to the next, except Ctrl-C, which ends the list.

When one endpoint fails alone, the command prints that endpoint's own error. When several fail, it
prints one error that names each of them. The `text` block on this page shows the shape of the
output, read from the source. This page does not claim that a run printed it. A URL can hold a
password, so of a listed entry the command prints nothing that stands before an `@`, and no query or
fragment.

```text
no endpoint of the talosconfig gave the cluster: 10.55.0.2:50000: <error>; 10.55.0.3:50000: <error>
```

A context with no endpoint gives a usage error, "the talosconfig names no endpoint: give --endpoint
<host|ip[:port]>". A talosconfig file with nothing in it is refused with "reading the talosconfig: the
file given with --talosconfig has 0 bytes".

These commands read the cluster from your own machine, but the first key is tried by the server. When
the key cannot be tried (`503 talos-access-unavailable`), `cluster first-key` and `cluster onboard` say
"the key could not be tried at that endpoint. Nothing was stored", and name one possible cause: the
server cannot reach that machine on its Talos port. A refused key gives the same answer.

**A cluster whose control-plane nodes share a virtual IP.** A node can list the shared address beside
its own. Bronzeward records a node at its own address, in whatever order the cluster lists the nodes.
Where it cannot tell a node's own address from a shared one, it records nothing for that node and asks
you. `cluster discover` shows `?` for the address, prints no `machine add` line for that node and
names every address it listed, with whether it answered as that node. `cluster onboard` stops before
it writes anything. Run it again with one choice for each such node:

```bash
bronzewardctl cluster onboard --talosconfig ./talosconfig --name <name> --kubernetes-endpoint proposed --machine-address <node ID or hostname>=<ip>
```

The address must be one the node listed. On the web the second screen shows a choice for each such
node, with no address selected, and the button needs every choice first. A node that is already
recorded at another address than the one found is named in the result, and Bronzeward changes nothing
on it: `bronzewardctl machine set-endpoint` changes the address.

**Web.** Steps:

1. Press **Connect a cluster** on the Machines or the Clusters page. For a person without `warden`
   the button is absent or off, with the reason.
2. The page has two screens, headed "Step 1 of 2" and "Step 2 of 2". On the first, choose the
   talosconfig file and give the cluster the name it will have in Bronzeward. **Talos context:** is the
   current one when empty. **Talos endpoint:** is the context's endpoints, tried in order, when empty.
3. Before you press anything else, the page says which endpoint it will use. For a list: "The page
   will try the 3 endpoints in order, starting with 10.55.0.2:50000." For one endpoint: "The page will
   try the cluster at 10.55.0.2:50000." For a context with none: "The talosconfig's context names no
   endpoint: type the IP address of a control-plane node." For a value that the page itself holds back,
   such as a URL or a list with spaces typed as one value, it says that it will not try it, and the form to give. The
   server judges the rest, a port out of range for one, after the press.
4. Press **Read cluster**. While the page tries a list, it says where it is, for example "Trying
   10.55.0.3:50000 (2 of 3).", and shows **Stop**. Stop ends the list after the try that is running. A
   request already sent cannot be taken back. The page then says "Stopping: no other endpoint will be
   tried after this one."
5. When every endpoint fails, the page says "Nothing was recorded. No endpoint gave the cluster." and
   then each endpoint with its own answer. After a Stop it says "Stopped before trying the other
   endpoints." first. A list entry that cannot be an endpoint is not sent: its line says "the
   talosconfig lists it, but it cannot be an endpoint, so it was not tried."
6. When one gives the cluster, the second screen ("Step 2 of 2") shows the Talos version, the contract
   and the members, repeats the name you gave, and asks for the cluster's Kubernetes endpoint. The
   button **Connect this cluster** records the cluster and each member that answered and reported a
   platform, supplies the first key and imports each of those machines into one draft.
7. When the cluster is already recorded, the second screen says so instead, with a link to the
   recorded cluster. The name you gave does not replace the recorded one: the cluster keeps its
   recorded name and Kubernetes endpoint. The endpoint field changes nothing, but the press still needs
   a valid one there.
   **Connect this cluster** supplies the cluster's first key again, replacing any key stored before,
   records each member not yet recorded that answered and reported a platform, and imports each machine
   into one draft; an import already in that open draft is not made again. This is how you finish a run
   that a failure stopped. The page learns this from the cluster list. Until that list is read, or when
   it cannot be read, the screen reads as for a new cluster, and the result lines say `existing` for
   the cluster.

**When the page cannot go on.**

- **The file has 0 bytes.** The page says so when you choose it: "The browser read nothing from
  `<name>`: it has 0 bytes. If it is a link to another file, choose that file itself."
- **A value is no endpoint.** After the press, the page names the value, and says whether you typed it
  or the talosconfig lists it. It asks for one IP address or DNS name, for example `10.55.0.2` (an IPv6
  address in square brackets), with no `https://` and no list. A URL can hold a password, so the page
  prints nothing that stands before an `@`, and no query or fragment.
- **No machine answers.** The page shows the server's answer, and then one possible cause: a closed
  network, because the server must reach the machines on TCP port 50000, and also the endpoint's port
  where it names another. A machine that refuses the key gives the same answer, so the page does not say
  which it is.

**When the list moves on, and when it stops.** An endpoint that does not answer, or whose node is no
control plane, moves on to the next. An answer that every endpoint would give the same way stops the
list: a first key the server refuses, a malformed request, a cluster with too many members, or a lost
sign-in. The server answers a first key that every node refuses as it answers an endpoint that does not
answer. So such a key is tried at each endpoint, and the page adds "Every node that refuses the first
key gives the same answer as for an endpoint that does not answer, so read each answer above."

**How long it takes.** The page states no wait, because it depends on how an endpoint fails.

| What the endpoint does | On the page | In the command |
|---|---|---|
| Does not answer | about 10 seconds each, so three take about 30 seconds | up to about 15 seconds each |
| Answers and then stalls, or its name lookup stalls | up to 60 seconds each, so three take up to 3 minutes | not stated here |

The page sends a try from a list once. The one exception: a try answered `401 unauthenticated` is
sent once more, after 1 second, when the sign-in renews, and the list then goes on. An endpoint you give, or a context that lists only one, is
tried up to four times in all: three repeats, after 1, 2 and 4 seconds. One such endpoint then takes about 47 seconds
when it does not answer, and up to 4 minutes 7 seconds when it stalls.

The steps that run after the cluster is read are not written here yet.

## Delete a test cluster

**You want** to remove a cluster you connected as a test or an example. The cluster and its records
are then gone.

**You need** the `admin` role and a person signed in, not an automation token.

**What goes.** The cluster, its machines, and every record that belongs to them: drafts, releases,
plans, approvals, operations, observations, freezes and drift records. The preview counts each kind.

**What stays.** The shared library, every act (the identifiers an act names no longer resolve), people
and grants, the idempotency records of other requests, and the recovery and dependency monitor records.
Bronzeward changes nothing on a machine. Each machine keeps running its configuration. You can connect
the same Talos cluster again. It then gets new records.

**What is left in the secret store, for you to remove.** Bronzeward makes no request to the secret
store. Three places stay there:

- `secret/data/gen/<cluster id>/`: the secrets imported from the cluster.
- `secret/data/access/talos-ca/<cluster id>`: the cluster's stored Talos signing key.
- `secret/data/access/talos-secrets/<cluster id>`: the cluster's stored Talos secrets set, which holds
  its Kubernetes and etcd authority keys among other secrets. A cluster first keyed before API
  revision 41 has none.

Remove all of them yourself, data and metadata, with your own access to the secret store. Until you
remove the signing key, it can still sign an administrator's certificate for that cluster. Removing
them removes Bronzeward's copies. It does not make the cluster stop trusting those authorities.

**What refuses it.** Only work that is running now: a publication that is queued or running, an
ingestion that is running or paused (abandon it first), and an operation that is committed, sending or
verifying. The refusal names the resource. The preview also names what does not refuse: a frozen
machine, an operation whose outcome is unknown, plans that wait, open drift and recovery mode. The
numbers can change between the preview and your answer, so the server checks the refusals again when you
answer.

**Command line:**

```bash
bronzewardctl cluster delete <cluster>
```

`<cluster>` is the identifier or the name of one cluster. The command prints the preview and asks
`[y/N]`. Only `y` or `yes` sends the deletion. Nothing is typed back, and there is no `--yes`. It then
prints the deletion record and the two places left in the secret store. When the outcome is unknown, run
the command again with the flags it printed, and give the identifier.

**Web.** Steps:

1. Open the cluster. For a person without the `admin` role the **Delete cluster** button is absent.
2. Press **Delete cluster**. The page shows the preview: what goes, what stays, the two places left in
   the secret store, what refuses the deletion now and what it only names.
3. Press **Delete this cluster** once. A refusal shows the resource it names, and the cluster stays.
4. After the deletion the page opens the deletion's record. It says the cluster was deleted and names the
   two places left in the secret store.

**Read it again later.** The server keeps the record, so you can read it after a reload, from another
browser or from the command line. Every role can read it. In the web console, open **Deleted clusters**
under Records: it lists the deletions, newest first, and the list of clusters names the latest ones. On the
command line, `bronzewardctl cluster deletions` lists them and `bronzewardctl cluster deletion <deletion>`
shows one. Both need a server at API revision 36 or later. A page that names a cluster or machine that was
deleted shows its name followed by "(deleted)", and any other record that no longer exists as "a deleted
record".

Next: [read the inventory](inventory.md).
