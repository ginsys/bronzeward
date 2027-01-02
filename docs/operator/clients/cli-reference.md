# bronzewardctl command reference

This page is generated from the command table of `bronzewardctl`: `mise run generate` writes it and `mise run go` fails
when it is stale. Edit `cmd/bronzewardctl/commandtable.go`, never this page. Each section is what `bronzewardctl help`
prints for that command.

## Index

```text
usage: bronzewardctl [global flags] <command> [arguments]

commands:
  help         this index, a group's leaves, or one command's flags, notes and roles
  completion   print the shell completion script for bash, zsh or fish
  context      list, use, add, remove
  version      this client's version, the server's and its API revision; version list: the versions of a cluster; version show: one version: what stands at each place and on each machine
  whoami       the identity, roles and epoch the server sees
  login        sign in to an oidc context
  logout       remove an oidc context's stored sign-in
  status       start mode, recovery mode, open drift and unresolved operations
  cluster      list, show, add, discover, first-key, onboard, talosconfig, kubeconfig, delete, deletions, deletion
  machine      list, show, timeline, observations, add, set-endpoint, rename, freeze, unfreeze
  changes      show, undo
  config       set, unset, leave-out, attach, detach, cards, card, show
  drift        show, adopt, revert
  fragment     list, show, history, save, set, rm, adopt, detach, uses
  profile      list, show, history, save, set, rm, adopt, detach, uses
  assignment   show, history, set, rm
  draft        list, show, create, discard, impact
  import       start, status, review, mark, continue, takeover, abandon
  import-base  document, thin, hide
  proposal     list, show, accept
  publish      publish a draft as a release
  release      list, show, review, compare, provenance
  plan         list, show, create, cancel, apply
  apply        apply a release to the machines you choose
  approve      approve a plan, or the plans of several clusters in one act
  approval     show, revoke
  rule         list, show, create, revoke
  operation    list, show, watch
  act          list
  recovery     status, enter, exit, scope-account, account, takeover, resolve, mark, release
  identity     revoke
  grant        list, show, create, revoke
Run bronzewardctl help <command> for a command's flags, notes and roles, and bronzewardctl help global for the global flags and the exit codes.
```

## Global flags and exit codes

```text
global flags, before or after the command:
  --context <name>      else BRONZEWARD_CONTEXT, else the current context
  -o table|json|yaml    json and yaml print the API resource unchanged, but for drift adopt, which
                        prints one object for its steps; fragment uses, which joins two answers; and fragment list
                        and profile list, which keep the library's items only
  --token-file <path>   the automation token, from an owner-only file; else the context's
                        automation.tokenFile, else the path in BRONZEWARD_TOKEN_FILE
  --token-stdin         the automation token, from standard input
  --no-input            never prompt
  -v                    name a proxy a request goes through

a write whose outcome is unknown (exit 3) prints the command line that repeats it, or that carries a
composite on, unless a value holds a control or direction character.

fragment list and profile list read every page and take no page flags. Other lists, timeline,
observations and history read one page: --limit <n>, --cursor <next>; --all reads every
page, which -o json and yaml print as one {"items": [...]}; the draft and release filters apply to the items read.

exit codes: 0 success; 1 refused or failed; 2 usage error, refused repeat or approval not
confirmed; 3 outcome unknown, or an import's lease lapsed while its operation runs;
4 a waited-for operation ended failed, rejected or cancelled; 5 operation watch's --timeout
ended with the operation not ended; 6 the output cannot be written (a full disk, say), unless
a code above applies or the server refused the request (1); 130 a read command or operation watch stopped by Ctrl-C
```

## help

```text
usage: bronzewardctl help [<command>]

this index, a group's leaves, or one command's flags, notes and roles.

help with no argument prints the index; help global prints the global flags and the exit codes;
help <group> lists the group's commands; help <group> <command> is the same text as
bronzewardctl <group> <command> --help.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

## completion

```text
usage: bronzewardctl completion bash|zsh|fish

print the shell completion script for bash, zsh or fish.

reads no server and no context. bash: source <(bronzewardctl completion bash). zsh: bronzewardctl completion zsh >
"${fpath[1]}/_bronzewardctl". fish: bronzewardctl completion fish | source. The script lists the commands, each group's
commands and each command's flags, as help shows them.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

## context

```text
usage: bronzewardctl [global flags] context <command> [arguments]

the API servers this client knows and the sign-in each uses

  context list                list the contexts
  context use                 make a context the current one
  context add                 add a context
  context remove              remove a context

Run bronzewardctl help context <command> for a command's flags, notes and roles.
```

### context list

```text
usage: bronzewardctl context list

list the contexts.

reads the client's own configuration; no server is asked.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

### context use

```text
usage: bronzewardctl context use <name>

make a context the current one.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

### context add

```text
usage: bronzewardctl context add <name> --server <url> [--certificate-authority <file>] [--automation-token-file <path>]
       bronzewardctl context add <name> --server <url> --issuer <url> --client-id <id> --audience <aud> [--scopes a,b]
                     [--oidc-certificate-authority <file>] [--oidc-token-file <path>]
       bronzewardctl context add <name> --from <url> [--server <url>] [--certificate-authority <file>] [--scopes a,b]
                     [--oidc-certificate-authority <file>] [--oidc-token-file <path>]

add a context.

--from reads the issuer, audience, CLI client ID and scopes from <url>/bronzeward-client.json.

Roles: any.

Flags: --audience, --automation-token-file, --certificate-authority, --client-id, --credential, --from, --issuer, --oidc-certificate-authority, --oidc-token-file, --scopes, --server

Global flags and exit codes: bronzewardctl help global.
```

### context remove

```text
usage: bronzewardctl context remove <name>

remove a context.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

## version

```text
usage: bronzewardctl version

this client's version, the server's and its API revision.

version list lists the versions of a cluster, which are not this client's.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

### version list

```text
usage: bronzewardctl version list --cluster <cluster>

the versions of a cluster.

--cluster is a cluster's name or ID. The newest version is first.

Roles: any.

Flags: --all, --cluster, --cursor, --limit

Global flags and exit codes: bronzewardctl help global.
```

### version show

```text
usage: bronzewardctl version show <number|release> --cluster <cluster>

one version: what stands at each place and on each machine.

names fragments. No form prints a machine's own text (it can hold a value nobody marked as secret): -o json and yaml
give each document as null, and import-base document shows one.

Roles: any.

Flags: --cluster

Global flags and exit codes: bronzewardctl help global.
```

## whoami

```text
usage: bronzewardctl whoami

the identity, roles and epoch the server sees.

also shows this client's reading of a sign-in.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

## login

```text
usage: bronzewardctl login [--device]

sign in to an oidc context.

signs in in this host's browser, or with --device on any device.

Roles: any.

Flags: --device

Global flags and exit codes: bronzewardctl help global.
```

## logout

```text
usage: bronzewardctl logout

remove an oidc context's stored sign-in.

also revokes its refresh token.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

## status

```text
usage: bronzewardctl status

start mode, recovery mode, open drift and unresolved operations.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

## cluster

```text
usage: bronzewardctl [global flags] cluster <command> [arguments]

clusters Bronzeward manages

  cluster list                list the clusters
  cluster show                show one cluster
  cluster add                 record a cluster
  cluster discover            read a cluster, print the commands that record it
  cluster first-key           supply or replace a cluster's first key
  cluster onboard             discover a cluster, record it and its machines, supply its first key, import each machine
  cluster talosconfig         write an administrator talosconfig of a cluster to a file
  cluster kubeconfig          write an administrator kubeconfig of a cluster to a file
  cluster delete              delete a cluster and its records
  cluster deletions           list the clusters that were deleted
  cluster deletion            show one deleted cluster's record

Run bronzewardctl help cluster <command> for a command's flags, notes and roles.
```

### cluster list

```text
usage: bronzewardctl cluster list

list the clusters.

Roles: any.

Flags: --all, --cursor, --limit

Global flags and exit codes: bronzewardctl help global.
```

### cluster show

```text
usage: bronzewardctl cluster show <cluster>

show one cluster.

<cluster> is an identifier or the name of one cluster. Under the table it names the machines that leave a
Kubernetes image to the default of their Talos, which an upgrade of Talos changes.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

### cluster add

```text
usage: bronzewardctl cluster add --name <name> --endpoint <https url> --contract <v1.x> --talos-cluster-id <id>

record a cluster.

--endpoint is the cluster's endpoint, an https URL. --talos-cluster-id is the Talos cluster ID the nodes report, not
Bronzeward's cluster ID (cl_...), which this command prints.

Roles: warden (an automation token needs author or publisher and the inventory permission).

Flags: --contract, --endpoint, --expect-epoch, --expect-principal, --idempotency-key, --name, --talos-cluster-id

Global flags and exit codes: bronzewardctl help global.
```

### cluster discover

```text
usage: bronzewardctl cluster discover --talosconfig <file> [--talos-context <name>] [--endpoint <host|ip[:port]>]

read a cluster, print the commands that record it.

reads the Talos nodes with your talosconfig and prints the commands that record the cluster; it writes nothing.
with no --endpoint, the context's endpoints are tried in order until one gives the cluster; a silent one costs up to
about 15 seconds, so three silent endpoints about 45. --endpoint is the only one tried.

Roles: any.

Flags: --endpoint, --talos-context, --talosconfig

Global flags and exit codes: bronzewardctl help global.
```

### cluster first-key

```text
usage: bronzewardctl cluster first-key --cluster <cluster> --kind talosconfig|machine-config|secrets-bundle --file <file>
                     --endpoint <ip[:port]> [--talos-context <name>]

supply or replace a cluster's first key.

--cluster is a cluster's name or ID.
one request, tried at the endpoint before anything is stored; a Ctrl-C while it runs leaves the outcome unknown (exit 3).

Roles: warden (an automation token needs author or publisher and the first-key permission for a cluster with no key, or the key-replacement permission to replace one).

Flags: --cluster, --endpoint, --expect-epoch, --expect-principal, --file, --idempotency-key, --kind, --talos-context

Global flags and exit codes: bronzewardctl help global.
```

### cluster onboard

```text
usage: bronzewardctl cluster onboard --talosconfig <file> --name <name> --kubernetes-endpoint <https url>|proposed
                     [--first-key-kind machine-config|secrets-bundle --first-key-file <file> | --skip-first-key]
                     [--talos-context <name>] [--endpoint <host|ip[:port]>] [--staging encrypted|transient]
                     [--review] [--no-import] [--machine-address <node ID or hostname>=<ip>]...

discover a cluster, record it and its machines, supply its first key, import each machine.

discovers the cluster, records it and its machines, supplies its first key (the talosconfig unless --first-key-* names
another document), then imports each machine into one draft. Run it again after a failure: what exists is found, the
first key is supplied again (replacing it), and --skip-first-key skips it.
A member whose own address the command cannot tell from one shared with other members (a
virtual IP), is not recorded until you choose: the command stops before any write and names the addresses it listed.
--machine-address <node ID or hostname>=<ip> chooses one of them, once per such member.
with no --endpoint, the context's endpoints are tried in order until one gives the cluster; a silent one costs up to
about 15 seconds, so three silent endpoints about 45. --endpoint is the only one tried.

Roles: warden. Needs a person signed in, not an automation token.

Flags: --endpoint, --first-key-file, --first-key-kind, --kubernetes-endpoint, --machine-address, --name, --no-import, --review, --skip-first-key, --staging, --talos-context, --talosconfig

Global flags and exit codes: bronzewardctl help global.
```

### cluster talosconfig

```text
usage: bronzewardctl cluster talosconfig <cluster> --out <file> [--lifetime <duration>]

write an administrator talosconfig of a cluster to a file.

<cluster> is an identifier or the name of one cluster. The file holds a private key and gives full Talos administrator access to the
cluster's nodes until it expires; nothing revokes it. It goes to --out, created with mode 0600 and never over another file; the
command prints none of it. --lifetime is a duration such as 8h; without it the server's default, at most 24h. A file whose answer
was lost is not handed out again: run the command again for a new one.

Roles: warden. Needs a person signed in, not an automation token.

Flags: --expect-epoch, --expect-principal, --idempotency-key, --lifetime, --out

Global flags and exit codes: bronzewardctl help global.
```

### cluster kubeconfig

```text
usage: bronzewardctl cluster kubeconfig <cluster> --out <file> [--lifetime <duration>]

write an administrator kubeconfig of a cluster to a file.

<cluster> is an identifier or the name of one cluster. The file holds a private key and gives full Kubernetes administrator access
(system:masters), whatever the cluster's role bindings say, until it expires; nothing revokes it. Its server is the cluster's
recorded endpoint. It goes to --out, created with mode 0600 and never over another file; the command prints none of it.
--lifetime is a duration such as 8h; without it the server's default, at most 24h. A file whose answer was lost is not handed
out again: run the command again for a new one.

Roles: warden. Needs a person signed in, not an automation token.

Flags: --expect-epoch, --expect-principal, --idempotency-key, --lifetime, --out

Global flags and exit codes: bronzewardctl help global.
```

### cluster delete

```text
usage: bronzewardctl cluster delete <cluster>

delete a cluster and its records.

<cluster> is an identifier or the name of one cluster. Shows what the deletion removes, what stays, the two places in the secret store it
leaves for you to remove and what refuses it now, then asks [y/N]; there is no --yes and nothing is typed back. Bronzeward
removes nothing in the secret store and changes nothing on a machine. Repeat a write whose outcome was unknown exactly with the
command line its block prints, which gives the identifier: the server then answers the record it stored.

Roles: admin. Needs a person signed in, not an automation token.

Flags: --expect-epoch, --expect-principal, --idempotency-key

Global flags and exit codes: bronzewardctl help global.
```

### cluster deletions

```text
usage: bronzewardctl cluster deletions [--limit <n>] [--cursor <cursor> | --all]

list the clusters that were deleted.

Reads the record the server keeps of each deletion, in the order they were recorded: the cluster's name, who deleted it, when, its machines,
the number of records that went with it and the places left in the secret store. Needs API revision 36 or later.

Roles: any.

Flags: --all, --cursor, --limit

Global flags and exit codes: bronzewardctl help global.
```

### cluster deletion

```text
usage: bronzewardctl cluster deletion <deletion>

show one deleted cluster's record.

<deletion> is the identifier `cluster deletions` prints, or the one `cluster delete` answered. Needs API revision 36 or later.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

## machine

```text
usage: bronzewardctl [global flags] machine <command> [arguments]

the machines of a cluster

  machine list                list the machines
  machine show                show one machine
  machine timeline            a machine's history
  machine observations        what Bronzeward last read from a machine
  machine add                 record a machine in a cluster
  machine set-endpoint        change a machine's Talos endpoint
  machine rename              name a machine
  machine freeze              stop new commitments and attempts on a machine
  machine unfreeze            lift a machine's freeze

Run bronzewardctl help machine <command> for a command's flags, notes and roles.
```

### machine list

```text
usage: bronzewardctl machine list [--cluster <cluster>]

list the machines.

--cluster is a cluster's name or ID.

Roles: any.

Flags: --all, --cluster, --cursor, --limit

Global flags and exit codes: bronzewardctl help global.
```

### machine show

```text
usage: bronzewardctl machine show <machine> [--cluster <cluster>]

show one machine.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.

Roles: any.

Flags: --cluster

Global flags and exit codes: bronzewardctl help global.
```

### machine timeline

```text
usage: bronzewardctl machine timeline <machine> [--cluster <cluster>] [--follow] [--limit <n>]

a machine's history.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
with --follow: the newest entries, then each new one as the server records it, read every 5s; Ctrl-C stops it with
exit 130; -o json prints one entry per line, -o yaml one document per entry.

Roles: any.

Flags: --all, --cluster, --cursor, --follow, --limit

Global flags and exit codes: bronzewardctl help global.
```

### machine observations

```text
usage: bronzewardctl machine observations <machine> [--cluster <cluster>]

what Bronzeward last read from a machine.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.

Roles: any.

Flags: --all, --cluster, --cursor, --limit

Global flags and exit codes: bronzewardctl help global.
```

### machine add

```text
usage: bronzewardctl machine add --cluster <cluster> (--talos-node-id <id> | --smbios-uuid <uuid>) [--serial <s>]
                     --platform metal|container|cloud --talos-endpoint <ip>[:<port>] [--name <name>]

record a machine in a cluster.

--cluster is a cluster's name or its Bronzeward ID (cl_...), not the Talos cluster ID.
Choose how the machine is recorded: if the node reports an SMBIOS UUID (read it with `talosctl get systeminformation`),
use --smbios-uuid. If it reports none, as a container node does, use --talos-node-id (read it with `talosctl get
nodeidentity`). A machine recorded by node ID must report no SMBIOS UUID, so a node that reports one and is recorded by
node ID is refused later with machine-identity-mismatch. `bronzewardctl cluster discover` prints the right flag for each
machine it reads.
When a write's outcome was unknown, repeat it with the command line its block prints.

Roles: warden (an automation token needs author or publisher and the inventory permission).

Flags: --cluster, --expect-epoch, --expect-principal, --idempotency-key, --name, --platform, --serial, --smbios-uuid, --talos-endpoint, --talos-node-id

Global flags and exit codes: bronzewardctl help global.
```

### machine set-endpoint

```text
usage: bronzewardctl machine set-endpoint <machine> --talos-endpoint <ip>[:<port>] [--cluster <cluster>]

change a machine's Talos endpoint.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
repeat a write whose outcome was unknown with the command line its block prints.

Roles: warden (an automation token needs author or publisher and the inventory permission).

Flags: --cluster, --expect-epoch, --expect-principal, --idempotency-key, --talos-endpoint

Global flags and exit codes: bronzewardctl help global.
```

### machine rename

```text
usage: bronzewardctl machine rename <machine> --name <name> [--cluster <cluster>]

name a machine.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
repeat a write whose outcome was unknown with the command line its block prints.

Roles: warden (an automation token needs author or publisher and the inventory permission).

Flags: --cluster, --expect-epoch, --expect-principal, --idempotency-key, --name

Global flags and exit codes: bronzewardctl help global.
```

### machine freeze

```text
usage: bronzewardctl machine freeze <machine> --reason <text> [--cluster <cluster>]

stop new commitments and attempts on a machine.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
a freeze stops new commitments and attempts, not an attempt already recorded, and an adoption can still be recorded.

Roles: author.

Flags: --cluster, --expect-epoch, --expect-principal, --idempotency-key, --reason

Global flags and exit codes: bronzewardctl help global.
```

### machine unfreeze

```text
usage: bronzewardctl machine unfreeze <machine> --reason <text> [--cluster <cluster>]

lift a machine's freeze.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
a server started for recovery, or a scope still pre-restore unaccounted, refuses an unfreeze.

Roles: warden.

Flags: --cluster, --expect-epoch, --expect-principal, --idempotency-key, --reason

Global flags and exit codes: bronzewardctl help global.
```

## changes

```text
usage: bronzewardctl [global flags] changes <command> [arguments]

the changes that wait in a cluster

  changes show                the changes that wait, and what each machine would get
  changes undo                take a waiting change away

Run bronzewardctl help changes <command> for a command's flags, notes and roles.
```

### changes show

```text
usage: bronzewardctl changes show <cluster> [--machine <machine>]

the changes that wait, and what each machine would get.

<cluster> is an identifier or the name of one cluster. It lists the changes that wait, and then asks the server for each machine
of the cluster, one at a time, and prints one line for it; where every change that waits is for one machine, only for those machines.
--machine reads one machine, by its name or its ID (mch_...), and prints each setting of it that a change touches or changes, today
and with the changes. "Today" is what the published texts give. It exits 1 where a machine could not
be read, or where the list moved while the machines were read. -o json and -o yaml print {changes, machines} as the server answered,
and with --machine that one answer. It needs API revision 55 or later, comparing a machine 62. What you change in a draft is not listed.

Roles: any.

Flags: --machine

Global flags and exit codes: bronzewardctl help global.
```

### changes undo

```text
usage: bronzewardctl changes undo <cluster> <change> --base <revision>

take a waiting change away.

<change> and <revision> are what changes show prints in CHANGE and REVISION. A change that was written again since is not undone.
-o json and -o yaml print nothing, as the server answers with no body.

Roles: author.

Flags: --base, --expect-epoch, --expect-principal, --idempotency-key

Global flags and exit codes: bronzewardctl help global.
```

## config

```text
usage: bronzewardctl [global flags] config <command> [arguments]

what each machine gets, and from where

  config set                  set one setting, as a change that waits
  config unset                remove what a place says of a setting, as a change that waits
  config leave-out            leave a setting out at a place, as a change that waits
  config attach               attach a fragment or a profile at a place, as a change that waits
  config detach               take a fragment or a profile away from a place, as a change that waits
  config cards                the network cards of one machine, and what waits for them
  config card                 set the addresses, gateways and DHCPv4 of one network card, as a change that waits
  config show                 each setting of a machine or a place, what gives it and what that beats

Run bronzewardctl help config <command> for a command's flags, notes and roles.
```

### config set

```text
usage: bronzewardctl config set <cluster> <setting> <value> (--place all|controlplane|worker | --machine <machine>) [--document <Kind[/name]>] [--base <revision>]

set one setting, as a change that waits.

Nothing is sent to a machine: the change waits. <setting> is what the SETTING column of config show prints, and --document what its
DOCUMENT column prints; leave --document out, or give v1alpha1, for the main document. The value is written as YAML: a text that looks
like a number or true takes quotes, such as '"110"'. Give it with --file <path|->, in place of <value>, for several lines, or to keep it
out of the shell history; a value that begins with - stands after --. Where a change waits at this setting already, the command is
refused unless --base names that change's revision; the refusal says how to go on. It needs API revision 55 or later.

Roles: author.

Flags: --base, --document, --expect-epoch, --expect-principal, --file, --idempotency-key, --machine, --place

Global flags and exit codes: bronzewardctl help global.
```

### config unset

```text
usage: bronzewardctl config unset <cluster> <setting> (--place all|controlplane|worker | --machine <machine>) [--document <Kind[/name]>] [--base <revision>]

remove what a place says of a setting, as a change that waits.

Nothing is sent to a machine: the change waits. The arguments are those of config set, with no value. It needs API revision 58 or later.

Roles: author.

Flags: --base, --document, --expect-epoch, --expect-principal, --idempotency-key, --machine, --place

Global flags and exit codes: bronzewardctl help global.
```

### config leave-out

```text
usage: bronzewardctl config leave-out <cluster> <setting> (--place all|controlplane|worker | --machine <machine>) [--document <Kind[/name]>] [--base <revision>]

leave a setting out at a place, as a change that waits.

Nothing is sent to a machine: the change waits. The arguments are those of config set, with no value. It needs API revision 58 or later.

Roles: author.

Flags: --base, --document, --expect-epoch, --expect-principal, --idempotency-key, --machine, --place

Global flags and exit codes: bronzewardctl help global.
```

### config attach

```text
usage: bronzewardctl config attach <cluster> (<fragment> | --profile <name>) (--place all|controlplane|worker | --machine <machine>) [--version <n>] [--from cluster|library] [--base <revision>]

attach a fragment or a profile at a place, as a change that waits.

Nothing is sent to a machine: the change waits, and changes undo takes it away. It attaches the whole fragment, and every other
version of that name goes from each machine of the place, wherever it stood. <fragment> is a name. With --profile <name> it
attaches a profile, a set of fragments under one name, in place of a fragment. It takes the version that the fragment or profile
holds now; --version takes an older version of a library one, by the number that its history lists, while of the cluster's own only
the version it holds now can be attached. Where the cluster and the library both have the name, --from says which one is meant.
Where a change waits for this fragment or profile at this place already, --base names that change's revision.
It needs API revision 65 or later, and for a profile 69 or later.

Roles: author.

Flags: --base, --expect-epoch, --expect-principal, --from, --idempotency-key, --machine, --place, --profile, --version

Global flags and exit codes: bronzewardctl help global.
```

### config detach

```text
usage: bronzewardctl config detach <cluster> (<fragment> | --profile <name>) (--place all|controlplane|worker | --machine <machine>) [--from cluster|library] [--base <revision>]

take a fragment or a profile away from a place, as a change that waits.

Nothing is sent to a machine: the change waits, and changes undo takes it away. It takes the fragment away from each machine of the
place, wherever it stood there; a version that a profile brings stays. With --profile <name> it takes a profile away from the
machines, with the fragments that only it brings; one that is also attached by itself, or that another profile brings, stays.
changes show with --machine says what one machine would get. The arguments are those of config attach, without the one for a
version. It needs API revision 65 or later, and for a profile 69 or later.

Roles: author.

Flags: --base, --expect-epoch, --expect-principal, --from, --idempotency-key, --machine, --place, --profile

Global flags and exit codes: bronzewardctl help global.
```

### config cards

```text
usage: bronzewardctl config cards <cluster> --machine <machine>

the network cards of one machine, and what waits for them.

One line for each card that a text of the machine or a waiting change names: addresses, gateways, DHCPv4 and what waits. The values
are those of the published texts; a waiting change stands beside them. Below the table stands why a card cannot be changed here, and where another address cannot be added.
A machine's cards are shown only to a person who may read its imported configuration, for which the role author is needed and not
always enough. -o json and -o yaml print the server's answer for the machine and its waiting changes. It needs API revision 67 or later.

Roles: any.

Flags: --machine

Global flags and exit codes: bronzewardctl help global.
```

### config card

```text
usage: bronzewardctl config card <cluster> <card> --machine <machine> (--address <address/prefix>... | --no-address) [--gateway <address>...] --dhcp on|off [--remove <address or gateway>...] [--base <revision>]

set the addresses, gateways and DHCPv4 of one network card, as a change that waits.

Nothing is sent to a machine: the change waits, and changes undo takes it away. The command gives the card whole: give --address once
for each address the card is to have, and --gateway once for each default gateway, at most one for IPv4 and one for IPv6. The other
settings of the card stay, but a default route loses its source address where that address goes. It reads the card first, as the
change that waits gives it where there is one. Where the card has an address or a gateway that you do not give and do not name with
--remove, it sends nothing and prints the command that takes it away, and the command that keeps it where one card can hold both.
Where config cards says that the card cannot be given another address here, it prints no command line when it stops or when the
server refuses the write as stale, and says what to decide. A card that no text and no waiting change names is written as a
new card, and the answer says so. Where a change waits for this card
already, --base names that change's revision. Without it, or with another, the command sends nothing and exits 2, where config set is
refused by the server with exit 1. It needs API revision 67 or later.
From revision 73, where no change of the card waits, the server refuses the write if a publication gave the card something else
since it was read, and the command says what the card has now. A repeat without --base reads the card again before it sends.

Roles: author.

Flags: --address, --base, --dhcp, --expect-epoch, --expect-principal, --gateway, --idempotency-key, --machine, --no-address, --remove

Global flags and exit codes: bronzewardctl help global.
```

### config show

```text
usage: bronzewardctl config show <cluster> [--place all|controlplane|worker | --machine <machine>]

each setting of a machine or a place, what gives it and what that beats.

<cluster> is an identifier or the name of one cluster. --place reads what the fragments give all machines, the default, or the
machines of one role. --machine reads what one machine gets, by its name or its ID (mch_...). It reads what is published, with no draft,
and changes nothing. FROM is the text that gives a setting, with any that says the same, and BEATS what that text beats. Where no
single text is named, FROM lists the texts that the answer names. What the answer does not say stands above the table. The
values of a machine's own settings are shown only to a person who may read its imported configuration, for which the role author
is needed and not always enough. A long value is cut; -o yaml prints it whole. --place needs API revision 56 or later, --machine 54.

Roles: any.

Flags: --machine, --place

Global flags and exit codes: bronzewardctl help global.
```

## drift

```text
usage: bronzewardctl [global flags] drift <command> [arguments]

a machine that no longer reports what Bronzeward applied

  drift show                  the open drift of a machine
  drift adopt                 adopt the drift into a release
  drift revert                revert a machine to Desired

Run bronzewardctl help drift <command> for a command's flags, notes and roles.
```

### drift show

```text
usage: bronzewardctl drift show <machine> [--cluster <cluster>]

the open drift of a machine.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
shows its observations, late landing and the choices; the time shown is that of the observation, the API serves no
opening time. There is no ignore command.

Roles: any.

Flags: --cluster

Global flags and exit codes: bronzewardctl help global.
```

### drift adopt

```text
usage: bronzewardctl drift adopt <machine> --draft <draft> [--cluster <cluster>] [--review] [--staging encrypted|transient] [--marks]

adopt the drift into a release.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
imports the machine's configuration as a drift adoption (a warden, a person), publishes it, then creates an
adopt plan. It stops at a pause and prints the rest; it never approves. Its repeat flags
repeat the import, and an unknown later step prints the publish or plan create that repeats it; -o json and yaml print one object with the state of each step instead of the API resources.

Roles: warden. Needs a person signed in, not an automation token.

Flags: --cluster, --draft, --expect-epoch, --expect-principal, --idempotency-key, --if-match, --marks, --review, --staging

Global flags and exit codes: bronzewardctl help global.
```

### drift revert

```text
usage: bronzewardctl drift revert <machine> [--cluster <cluster>]

revert a machine to Desired.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
creates an apply-config plan of Desired, bound to the open drift record. It reads the machine first and takes no repeat
flag: an unknown outcome prints the plan create that repeats it. A machine with no Applied configuration is pointed at an adopt plan, and nothing is sent.

Roles: publisher.

Flags: --cluster

Global flags and exit codes: bronzewardctl help global.
```

## fragment

```text
usage: bronzewardctl [global flags] fragment <command> [arguments]

configuration fragments

  fragment list               the shared library's fragments
  fragment show               show a fragment by name, or a head or revision
  fragment history            a fragment's revisions
  fragment save               save a shared fragment in the library
  fragment set                set a fragment in a draft
  fragment rm                 take a shared fragment out of the library, or a cluster's own out in a draft
  fragment adopt              adopt a shared fragment in a draft
  fragment detach             copy an adopted fragment into the cluster and stop following it
  fragment uses               where a shared fragment is used

Run bronzewardctl help fragment <command> for a command's flags, notes and roles.
```

### fragment list

```text
usage: bronzewardctl fragment list

the shared library's fragments.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

### fragment show

```text
usage: bronzewardctl fragment show <name> [--document]
       bronzewardctl fragment show <head or revision ID>

show a fragment by name, or a head or revision.

with a name: the library's current revision, and its text. --document prints the text alone, for a file to edit.

Roles: any.

Flags: --document

Global flags and exit codes: bronzewardctl help global.
```

### fragment history

```text
usage: bronzewardctl fragment history <head ID>

a fragment's revisions.

Roles: any.

Flags: --all, --cursor, --limit

Global flags and exit codes: bronzewardctl help global.
```

### fragment save

```text
usage: bronzewardctl fragment save <name> --file <path or -> [--contract <vX.Y>] [--base <frv_ ID>] [--profile <name or name=prv_ ID>]...

save a shared fragment in the library.

saves the shared fragment at once: no draft, no cluster, and no machine changes. The text comes from a file, or - for
standard input. --contract is the Talos version the fragment is made for, as a cluster names it (v1.14): the first
revision of a name needs it, and a later one names the same version or leaves it out.
--base is the revision ID you read, as `show <name>` or the last save printed it. Leave it out for a new name and for
one taken out. A save that names another revision is refused, so what another person saved is not overwritten.
--profile saves a library profile with the fragment, all or nothing: its current revision with the new text in place of
the old. Give it once for each profile; a repeat gives <name>=<prv_ ID> as the outcome-unknown block printed it.
fragment save runs on Linux only. Saving takes author on the whole installation, and a service takes publisher there; repeat a save with the
outcome-unknown block's flags.

Roles: author (a service: publisher).

Flags: --base, --contract, --expect-epoch, --expect-principal, --file, --idempotency-key, --profile

Global flags and exit codes: bronzewardctl help global.
```

### fragment set

```text
usage: bronzewardctl fragment set <name> --draft <draft> --layer <layer> --file <path or -> [--declarations <path>]
                     [--marks] [--base <frv_ ID>] [--ingest-wait <duration>]

set a fragment in a draft.

the document comes from a file, or - for standard input; --marks reads one mark per line from a prompt or standard input
until an empty line. fragment set runs on Linux only. A repeat waits while the first request still ingests, for
--ingest-wait (2m) or the server's claim lease, whichever is longer.
--base is the revision ID whose content you read, the current one show printed for the head. It is required where the
write would be the draft's first of that name or machine and something is published
there; leave it out where nothing is. A write that names another revision, or none where one is needed, is refused,
so a change published since you read is not overwritten; the refusal names the head.
A write to a draft sends the ETag of the last draft show or write of that draft, or --if-match <etag>; if the draft
changed since, it saves nothing and says so. Draft writes take author; repeat one with the outcome-unknown block's flags,
--if-match included.

Roles: author.

Flags: --base, --declarations, --draft, --expect-epoch, --expect-principal, --file, --idempotency-key, --if-match, --ingest-wait, --layer, --marks

Global flags and exit codes: bronzewardctl help global.
```

### fragment rm

```text
usage: bronzewardctl fragment rm <name> --base <frv_ ID>
       bronzewardctl fragment rm <name> --draft <draft> [--base <frv_ ID>]

take a shared fragment out of the library, or a cluster's own out in a draft.

without --draft: takes the shared fragment out of the library at once. No machine changes, and clusters that adopted it
and profiles that hold it keep their revision. --base is then required, and -o json and yaml print nothing.
With --draft: removes the cluster's own fragment in that draft.
--base is the revision ID whose content you read, the current one show printed for the head. It is required where the
write would be the draft's first of that name or machine and something is published
there; leave it out where nothing is. A write that names another revision, or none where one is needed, is refused,
so a change published since you read is not overwritten; the refusal names the head.
A write to a draft sends the ETag of the last draft show or write of that draft, or --if-match <etag>; if the draft
changed since, it saves nothing and says so. Draft writes take author; repeat one with the outcome-unknown block's flags,
--if-match included.

Roles: author (out of the library, a service: publisher).

Flags: --base, --draft, --expect-epoch, --expect-principal, --idempotency-key, --if-match

Global flags and exit codes: bronzewardctl help global.
```

### fragment adopt

```text
usage: bronzewardctl fragment adopt <name> --draft <draft> [--revision <frv_ ID>] [--following <frv_ ID>]
       bronzewardctl fragment adopt <name> --draft <draft> --remove [--following <frv_ ID>]

adopt a shared fragment in a draft.

the draft's cluster takes the shared fragment at --revision, the head's revision when none is given, and prints the machines it
reaches. --remove stops following it, and the cluster loses the name unless it holds its own. A profile of this cluster that pins the name keeps its pin: set it again to use the new revision.
--following is the revision ID of the shared name that this cluster follows, as `uses` prints it in the
cluster's row with - under VIA; leave it out where the whole `uses <name>` list has no such row. It must be the
revision the cluster holds now: a write that names another one, or none where one is held, is refused, so an
adoption changed since you read it is not replaced; the refusal names the shared head.
A write to a draft sends the ETag of the last draft show or write of that draft, or --if-match <etag>; if the draft
changed since, it saves nothing and says so. Draft writes take author; repeat one with the outcome-unknown block's flags,
--if-match included.

Roles: author.

Flags: --draft, --expect-epoch, --expect-principal, --following, --idempotency-key, --if-match, --remove, --revision

Global flags and exit codes: bronzewardctl help global.
```

### fragment detach

```text
usage: bronzewardctl fragment detach <name> --draft <draft> [--following <frv_ ID>]

copy an adopted fragment into the cluster and stop following it.

one step of the draft: the adopted revision becomes the cluster's own fragment of that name.
--following is the revision ID of the shared name that this cluster follows, as `uses` prints it in the
cluster's row with - under VIA; leave it out where the whole `uses <name>` list has no such row. It must be the
revision the cluster holds now: a write that names another one, or none where one is held, is refused, so an
adoption changed since you read it is not replaced; the refusal names the shared head.
A write to a draft sends the ETag of the last draft show or write of that draft, or --if-match <etag>; if the draft
changed since, it saves nothing and says so. Draft writes take author; repeat one with the outcome-unknown block's flags,
--if-match included.

Roles: author.

Flags: --draft, --expect-epoch, --expect-principal, --following, --idempotency-key, --if-match

Global flags and exit codes: bronzewardctl help global.
```

### fragment uses

```text
usage: bronzewardctl fragment uses <name> [--behind]

where a shared fragment is used.

lists the profiles whose current revision holds it, and each cluster with the revision it is on, the shared head's revision,
the release that set it and its machines. --behind lists only what is not on the current revision, everything once it is
taken out. From API revision 61 the server lists the profiles. A cluster that reaches the
name only through an adopted shared profile is listed with that profile under VIA. A page of clusters is --limit, --cursor or --all.

Roles: any.

Flags: --all, --behind, --cursor, --limit

Global flags and exit codes: bronzewardctl help global.
```

## profile

```text
usage: bronzewardctl [global flags] profile <command> [arguments]

profiles of fragments

  profile list                the shared library's profiles
  profile show                show a profile by name, or a head or revision
  profile history             a profile's revisions
  profile save                save a shared profile in the library
  profile set                 set a profile in a draft
  profile rm                  take a shared profile out of the library, or a cluster's own out in a draft
  profile adopt               adopt a shared profile in a draft
  profile detach              copy an adopted profile into the cluster and stop following it
  profile uses                where a shared profile is used

Run bronzewardctl help profile <command> for a command's flags, notes and roles.
```

### profile list

```text
usage: bronzewardctl profile list

the shared library's profiles.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

### profile show

```text
usage: bronzewardctl profile show <name, head ID or revision ID>

show a profile by name, or a head or revision.

with a name: the library's current revision, and what it pins.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

### profile history

```text
usage: bronzewardctl profile history <head ID>

a profile's revisions.

Roles: any.

Flags: --all, --cursor, --limit

Global flags and exit codes: bronzewardctl help global.
```

### profile save

```text
usage: bronzewardctl profile save <name> --fragments <name or frv_ ID>[,...] [--base <prv_ ID>]

save a shared profile in the library.

saves the shared profile at once: no draft, no cluster, and no machine changes. A fragment name pins the revision the
library holds now; a revision ID pins that one, which is the newest or one the profile holds now.
--base is the revision ID you read, as `show <name>` or the last save printed it. Leave it out for a new name and for
one taken out. A save that names another revision is refused, so what another person saved is not overwritten.
Saving takes author on the whole installation, and a service takes publisher there; repeat a save with the
outcome-unknown block's flags.

Roles: author (a service: publisher).

Flags: --base, --expect-epoch, --expect-principal, --fragments, --idempotency-key

Global flags and exit codes: bronzewardctl help global.
```

### profile set

```text
usage: bronzewardctl profile set <name> --draft <draft> --fragments <name or frv_ ID>[,...] [--base <prv_ ID>]

set a profile in a draft.

a fragment name pins the revision this cluster composes for it: the draft's own or adopted entry, else the cluster's own
head revision, else the revision the cluster adopted.
--base is the revision ID whose content you read, the current one show printed for the head. It is required where the
write would be the draft's first of that name or machine and something is published
there; leave it out where nothing is. A write that names another revision, or none where one is needed, is refused,
so a change published since you read is not overwritten; the refusal names the head.
A write to a draft sends the ETag of the last draft show or write of that draft, or --if-match <etag>; if the draft
changed since, it saves nothing and says so. Draft writes take author; repeat one with the outcome-unknown block's flags,
--if-match included.

Roles: author.

Flags: --base, --draft, --expect-epoch, --expect-principal, --fragments, --idempotency-key, --if-match

Global flags and exit codes: bronzewardctl help global.
```

### profile rm

```text
usage: bronzewardctl profile rm <name> --base <prv_ ID>
       bronzewardctl profile rm <name> --draft <draft> [--base <prv_ ID>]

take a shared profile out of the library, or a cluster's own out in a draft.

without --draft: takes the shared profile out of the library at once. No machine changes, and clusters that adopted it
keep their revision. --base is then required, and -o json and yaml print nothing.
With --draft: removes the cluster's own profile in that draft.
--base is the revision ID whose content you read, the current one show printed for the head. It is required where the
write would be the draft's first of that name or machine and something is published
there; leave it out where nothing is. A write that names another revision, or none where one is needed, is refused,
so a change published since you read is not overwritten; the refusal names the head.
A write to a draft sends the ETag of the last draft show or write of that draft, or --if-match <etag>; if the draft
changed since, it saves nothing and says so. Draft writes take author; repeat one with the outcome-unknown block's flags,
--if-match included.

Roles: author (out of the library, a service: publisher).

Flags: --base, --draft, --expect-epoch, --expect-principal, --idempotency-key, --if-match

Global flags and exit codes: bronzewardctl help global.
```

### profile adopt

```text
usage: bronzewardctl profile adopt <name> --draft <draft> [--revision <prv_ ID>] [--following <prv_ ID>]
       bronzewardctl profile adopt <name> --draft <draft> --remove [--following <prv_ ID>]

adopt a shared profile in a draft.

the draft's cluster takes the shared profile at --revision, the head's revision when none is given, and prints the machines it
reaches. --remove stops following it.
--following is the revision ID of the shared name that this cluster follows, as `uses` prints it in the
cluster's row with - under VIA; leave it out where the whole `uses <name>` list has no such row. It must be the
revision the cluster holds now: a write that names another one, or none where one is held, is refused, so an
adoption changed since you read it is not replaced; the refusal names the shared head.
A write to a draft sends the ETag of the last draft show or write of that draft, or --if-match <etag>; if the draft
changed since, it saves nothing and says so. Draft writes take author; repeat one with the outcome-unknown block's flags,
--if-match included.

Roles: author.

Flags: --draft, --expect-epoch, --expect-principal, --following, --idempotency-key, --if-match, --remove, --revision

Global flags and exit codes: bronzewardctl help global.
```

### profile detach

```text
usage: bronzewardctl profile detach <name> --draft <draft> [--following <prv_ ID>]

copy an adopted profile into the cluster and stop following it.

one step of the draft: the adopted revision becomes the cluster's own profile of that name.
It changes no machine's selection: to take a profile away from machines, use config detach (help config detach).
--following is the revision ID of the shared name that this cluster follows, as `uses` prints it in the
cluster's row with - under VIA; leave it out where the whole `uses <name>` list has no such row. It must be the
revision the cluster holds now: a write that names another one, or none where one is held, is refused, so an
adoption changed since you read it is not replaced; the refusal names the shared head.
A write to a draft sends the ETag of the last draft show or write of that draft, or --if-match <etag>; if the draft
changed since, it saves nothing and says so. Draft writes take author; repeat one with the outcome-unknown block's flags,
--if-match included.

Roles: author.

Flags: --draft, --expect-epoch, --expect-principal, --following, --idempotency-key, --if-match

Global flags and exit codes: bronzewardctl help global.
```

### profile uses

```text
usage: bronzewardctl profile uses <name> [--behind]

where a shared profile is used.

lists each cluster with the revision it is on, the shared head's revision,
the release that set it and its machines. --behind lists only what is not on the current revision, everything once it is
taken out. A page of clusters is --limit, --cursor or --all.

Roles: any.

Flags: --all, --behind, --cursor, --limit

Global flags and exit codes: bronzewardctl help global.
```

## assignment

```text
usage: bronzewardctl [global flags] assignment <command> [arguments]

what configuration each machine is assigned

  assignment show             show an assignment head or revision
  assignment history          an assignment's revisions
  assignment set              assign configuration to a machine in a draft
  assignment rm               remove a machine's assignment from a draft

Run bronzewardctl help assignment <command> for a command's flags, notes and roles.
```

### assignment show

```text
usage: bronzewardctl assignment show <head or revision ID>

show an assignment head or revision.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

### assignment history

```text
usage: bronzewardctl assignment history <head ID>

an assignment's revisions.

Roles: any.

Flags: --all, --cursor, --limit

Global flags and exit codes: bronzewardctl help global.
```

### assignment set

```text
usage: bronzewardctl assignment set <machine> --draft <draft> [--cluster <cluster>] [--profiles <name>[,...]]
                     [--fragment <layer>=<name>[,...]]... [--base <asr_ ID>]

assign configuration to a machine in a draft.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
the layer is global, site, cluster, role, workload or override. --none instead selects nothing, so the machine's
configuration is its import base, with its own name as its hostname where the base sets none (compilation §6.1 decision 2).
--base is the revision ID whose content you read, the current one show printed for the head. It is required where the
write would be the draft's first of that name or machine and something is published
there; leave it out where nothing is. A write that names another revision, or none where one is needed, is refused,
so a change published since you read is not overwritten; the refusal names the head.
A write to a draft sends the ETag of the last draft show or write of that draft, or --if-match <etag>; if the draft
changed since, it saves nothing and says so. Draft writes take author; repeat one with the outcome-unknown block's flags,
--if-match included.

Roles: author.

Flags: --base, --cluster, --draft, --expect-epoch, --expect-principal, --fragment, --idempotency-key, --if-match, --none, --profiles

Global flags and exit codes: bronzewardctl help global.
```

### assignment rm

```text
usage: bronzewardctl assignment rm <machine> --draft <draft> [--cluster <cluster>] [--base <asr_ ID>]

remove a machine's assignment from a draft.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
--base is the revision ID whose content you read, the current one show printed for the head. It is required where the
write would be the draft's first of that name or machine and something is published
there; leave it out where nothing is. A write that names another revision, or none where one is needed, is refused,
so a change published since you read is not overwritten; the refusal names the head.
A write to a draft sends the ETag of the last draft show or write of that draft, or --if-match <etag>; if the draft
changed since, it saves nothing and says so. Draft writes take author; repeat one with the outcome-unknown block's flags,
--if-match included.

Roles: author.

Flags: --base, --cluster, --draft, --expect-epoch, --expect-principal, --idempotency-key, --if-match

Global flags and exit codes: bronzewardctl help global.
```

## draft

```text
usage: bronzewardctl [global flags] draft <command> [arguments]

drafts: changes gathered before a publish

  draft list                  list the drafts
  draft show                  show a draft
  draft create                start a draft
  draft discard               discard a draft
  draft impact                what a draft changes and reaches before it is published

Run bronzewardctl help draft <command> for a command's flags, notes and roles.
```

### draft list

```text
usage: bronzewardctl draft list [--cluster <cluster>]

list the drafts.

--cluster is a cluster's name or ID.

Roles: any.

Flags: --all, --cluster, --cursor, --limit

Global flags and exit codes: bronzewardctl help global.
```

### draft show

```text
usage: bronzewardctl draft show <draft>

show a draft.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

### draft create

```text
usage: bronzewardctl draft create --cluster <cluster> --title <title>

start a draft.

--cluster is a cluster's name or ID.

Roles: author.

Flags: --cluster, --expect-epoch, --expect-principal, --idempotency-key, --title

Global flags and exit codes: bronzewardctl help global.
```

### draft discard

```text
usage: bronzewardctl draft discard <draft>

discard a draft.

A write to a draft sends the ETag of the last draft show or write of that draft, or --if-match <etag>; if the draft
changed since, it saves nothing and says so. Draft writes take author; repeat one with the outcome-unknown block's flags,
--if-match included.

Roles: author.

Flags: --expect-epoch, --expect-principal, --idempotency-key, --if-match

Global flags and exit codes: bronzewardctl help global.
```

### draft impact

```text
usage: bronzewardctl draft impact <draft>

what a draft changes and reaches before it is published.

lists, for each fragment or profile entry of the draft, the machines of the draft's cluster that gain, lose or keep a revision,
and the other clusters that stay unchanged. It renders nothing: the configuration appears only after publication.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

## import

```text
usage: bronzewardctl [global flags] import <command> [arguments]

imports of a machine's configuration into a draft

  import start                import a machine's configuration into a draft
  import status               one import's state, or a list
  import review               read a paused import's staged document
  import mark                 mark values as secret
  import continue             continue an import paused for review
  import takeover             take over an import whose lease lapsed
  import abandon              abandon an import

Run bronzewardctl help import <command> for a command's flags, notes and roles.
```

### import start

```text
usage: bronzewardctl import start --machine <machine> --draft <draft> [--cluster <cluster>] [--file <path or ->] [--staging encrypted|transient]
                     [--review] [--marks] [--no-wait]

import a machine's configuration into a draft.

--machine is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
imports the machine's configuration, or with --file a document, into the draft, sending its kept ETag or --if-match. It
waits until the import pauses for review or ends.

Roles: warden. Needs a person signed in, not an automation token.

Flags: --cluster, --draft, --expect-epoch, --expect-principal, --file, --idempotency-key, --if-match, --machine, --marks, --no-wait, --review, --staging

Global flags and exit codes: bronzewardctl help global.
```

### import status

```text
usage: bronzewardctl import status [<ingestion>]
       bronzewardctl import status [--state <s>] [--machine <machine>] [--cluster <cluster>]

one import's state, or a list.

--machine is a machine's name or its ID (mch_...); --cluster narrows a name two clusters hold.
one import's state, lease and next steps, or a list: --state paused or held finds imports to continue or take over.

Roles: any.

Flags: --all, --cluster, --cursor, --limit, --machine, --state

Global flags and exit codes: bronzewardctl help global.
```

### import review

```text
usage: bronzewardctl import review <ingestion>

read a paused import's staged document.

only on a terminal, in a pager (space or f forward, b back, q quit) that writes nothing else; then marks from the prompt.

Roles: warden. Needs a person signed in, not an automation token.

Global flags and exit codes: bronzewardctl help global.
```

### import mark

```text
usage: bronzewardctl import mark <ingestion> [--no-wait]

mark values as secret.

marks values as secret by their paths, one per line from the prompt or standard input, never an argument. It waits until the
import pauses again.

Roles: warden. Needs a person signed in, not an automation token.

Flags: --expect-epoch, --expect-principal, --idempotency-key, --no-wait

Global flags and exit codes: bronzewardctl help global.
```

### import continue

```text
usage: bronzewardctl import continue <ingestion> [--no-wait]

continue an import paused for review.

waits until the import pauses again or ends.

Roles: warden. Needs a person signed in, not an automation token.

Flags: --expect-epoch, --expect-principal, --idempotency-key, --no-wait

Global flags and exit codes: bronzewardctl help global.
```

### import takeover

```text
usage: bronzewardctl import takeover <ingestion> [--no-wait]

take over an import whose lease lapsed.

waits until the import pauses again or ends.

Roles: warden. Needs a person signed in, not an automation token.

Flags: --expect-epoch, --expect-principal, --idempotency-key, --no-wait

Global flags and exit codes: bronzewardctl help global.
```

### import abandon

```text
usage: bronzewardctl import abandon <ingestion>

abandon an import.

Roles: warden. Needs a person signed in, not an automation token.

Flags: --expect-epoch, --expect-principal, --idempotency-key

Global flags and exit codes: bronzewardctl help global.
```

## import-base

```text
usage: bronzewardctl [global flags] import-base <command> [arguments]

the stored configuration an import started from

  import-base document        the stored document of an import base
  import-base thin            write a thinner import base of a machine into a draft
  import-base hide            hide the stored copy of an import base

Run bronzewardctl help import-base <command> for a command's flags, notes and roles.
```

### import-base document

```text
usage: bronzewardctl import-base document <import base revision>

the stored document of an import base.

any author may read it for an import read from a node; for a file import only the author who made it and continued its
review. Once the copy is hidden, the reader also needs the warden role. Only on a terminal, in the same pager as
import review; no marks prompt.

Roles: author. Needs a person signed in, not an automation token.

Global flags and exit codes: bronzewardctl help global.
```

### import-base thin

```text
usage: bronzewardctl import-base thin <machine> --draft <draft> [--cluster <cluster>] --remove <path>...

write a thinner import base of a machine into a draft.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
starts from the imported configuration of the machine's applied release and removes each --remove place, a whole document
(doc[1]) or a key of a mapping (doc[0]/machine/network), one to 256 times, written as in compilation §2.2 with ~1 for a / in a key.
A key that holds a secret reference, or a place inside a list, is refused. The paths are not stored or logged by the server or this
command; a shell may keep them in its history. The thinned configuration takes effect when a release that carries it is applied;
if another imported configuration is applied before you publish, publishing is refused and the thinning is written again. It needs API
revision 37. From API revision 52, later releases of the machine keep a published thinning, applied or not, until another
imported configuration replaces it.
The write sends the ETag of the last draft show or write of that draft, or --if-match <etag>; if the draft changed since, it saves
nothing and says so. This write takes warden, not author; repeat one with the outcome-unknown block's flags, --if-match included.

Roles: warden. Needs a person signed in, not an automation token.

Flags: --cluster, --draft, --expect-epoch, --expect-principal, --idempotency-key, --if-match, --remove

Global flags and exit codes: bronzewardctl help global.
```

### import-base hide

```text
usage: bronzewardctl import-base hide <import base revision> --reason <text>

hide the stored copy of an import base.

for a stored copy in which a secret value was found: only a warden or an admin reads it afterwards, and the releases and
plan diffs compiled from it. The value stays stored: rotate it. The reason must never hold the value. Nothing removes a hide.

Roles: warden. Needs a person signed in, not an automation token.

Flags: --expect-epoch, --expect-principal, --idempotency-key, --reason

Global flags and exit codes: bronzewardctl help global.
```

## proposal

```text
usage: bronzewardctl [global flags] proposal <command> [arguments]

shared settings the machines of a cluster repeat

  proposal list               list the settings the machines of a cluster repeat
  proposal show               show the text of a proposal
  proposal accept             put proposals into a draft as shared fragments

Run bronzewardctl help proposal <command> for a command's flags, notes and roles.
```

### proposal list

```text
usage: bronzewardctl proposal list --cluster <cluster>

list the settings the machines of a cluster repeat.

needs API revision 39. Compares the stored imported configurations of the cluster's machines and offers shared fragments for what repeats,
with each machine's projected verdict: texts only, never what a machine receives or runs. It prints no document and no differences
member, -o json and yaml included, so a pipe holds no text of any base; a machine whose settings differ shows "see proposal show".

Roles: author. Needs a person signed in, not an automation token.

Flags: --cluster

Global flags and exit codes: bronzewardctl help global.
```

### proposal show

```text
usage: bronzewardctl proposal show <proposal> --cluster <cluster>

show the text of a proposal.

shows the settings the proposal moves as text, the machines it covers and those it leaves out, with the places that differ, through
the pager of import review, only when standard input and output are a terminal. It has no -o form and takes neither --no-input nor
--token-stdin. Accepting makes the settings a fragment that everyone who can read fragments can read: read them first.

Roles: author. Needs a person signed in, not an automation token.

Flags: --cluster

Global flags and exit codes: bronzewardctl help global.
```

### proposal accept

```text
usage: bronzewardctl proposal accept <proposal>[=<fragment name>]... --cluster <cluster> [--draft <draft>]

put proposals into a draft as shared fragments.

reads the proposals again, shows each one named (one to three) in the pager, prints what accepting does and asks Accept them? [y/N]:
only y or yes sends. There is no --yes, and --no-input refuses. The proposals go into --draft, else the cluster's one open draft with no entry,
else a new draft of the cluster. Nothing is published and nothing reaches a machine until the draft is published and a plan is approved.
A repeat of an unknown outcome gives the machines of each proposal and what the outcome-unknown block printed:
proposal accept <proposal>[=<fragment name>]@<machine>,<machine>... --cluster <cluster ID> --draft <draft> --fingerprint <value>
--idempotency-key <key> --expect-epoch <epoch> --expect-principal <principal> --if-match <etag>; it reads no proposal and asks nothing.

Roles: warden. Needs a person signed in, not an automation token.

Flags: --cluster, --draft, --expect-epoch, --expect-principal, --fingerprint, --idempotency-key, --if-match

Global flags and exit codes: bronzewardctl help global.
```

## publish

```text
usage: bronzewardctl publish <draft> [--no-wait]

publish a draft as a release.

sends the draft's kept ETag or --if-match, waits for the publication and names the release and each machine's plan create
command. Nothing is sent to any machine.

Roles: publisher.

Flags: --expect-epoch, --expect-principal, --idempotency-key, --if-match, --no-wait

Global flags and exit codes: bronzewardctl help global.
```

## release

```text
usage: bronzewardctl [global flags] release <command> [arguments]

releases: published configuration

  release list                list the releases
  release show                show a release
  release review              a machine's rendered, redacted configuration in a release
  release compare             whether a release composes the same configuration as the one applied to a machine
  release provenance          the secret references a machine's configuration was built from

Run bronzewardctl help release <command> for a command's flags, notes and roles.
```

### release list

```text
usage: bronzewardctl release list [--cluster <cluster>] [--draft <draft>]

list the releases.

--cluster is a cluster's name or ID.

Roles: any.

Flags: --all, --cluster, --cursor, --draft, --limit

Global flags and exit codes: bronzewardctl help global.
```

### release show

```text
usage: bronzewardctl release show <release>

show a release.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

### release review

```text
usage: bronzewardctl release review <release> <machine> [--cluster <cluster>]

a machine's rendered, redacted configuration in a release.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
where a warden hid the stored copy behind it, only a warden or an admin gets the configuration and its provenance.

Roles: any.

Flags: --cluster

Global flags and exit codes: bronzewardctl help global.
```

### release compare

```text
usage: bronzewardctl release compare <release> <machine> [--cluster <cluster>]

whether a release composes the same configuration as the one applied to a machine.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
needs API revision 34. It reads the stored texts only and opens no secret, so same is about the texts and never what the machine receives or runs;
where the machine has an applied release it asks a person who may read the imported configuration, and where a warden hid
the stored copy only a warden or an admin gets an answer; with nothing applied the answer is that, to any role.

Roles: any.

Flags: --cluster

Global flags and exit codes: bronzewardctl help global.
```

### release provenance

```text
usage: bronzewardctl release provenance <release> <machine> [--cluster <cluster>]

the secret references a machine's configuration was built from.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
where a warden hid the stored copy behind it, only a warden or an admin gets the configuration and its provenance.

Roles: any.

Flags: --cluster

Global flags and exit codes: bronzewardctl help global.
```

## plan

```text
usage: bronzewardctl [global flags] plan <command> [arguments]

plans: what to send to a machine

  plan list                   list the plans
  plan show                   show a plan, its evidence and what can be done next
  plan create                 create a plan for a machine
  plan cancel                 cancel a plan
  plan apply                  start the apply of an approved plan

Run bronzewardctl help plan <command> for a command's flags, notes and roles.
```

### plan list

```text
usage: bronzewardctl plan list [--state <s>] [--machine <machine>] [--cluster <cluster>]

list the plans.

--machine is a machine's name or its ID (mch_...); --cluster narrows a name two clusters hold.

Roles: any.

Flags: --all, --cluster, --cursor, --limit, --machine, --state

Global flags and exit codes: bronzewardctl help global.
```

### plan show

```text
usage: bronzewardctl plan show <plan>

show a plan, its evidence and what can be done next.

where a warden hid a stored copy behind the change, only a warden or an admin sees the diff.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

### plan create

```text
usage: bronzewardctl plan create --release <release> --machine <machine> [--cluster <cluster>] --operation apply-config|adopt [--mode no-reboot]
                     [--expires-in <d>] [--max-observation-age <d>] [--check-validity <d>]
                     [--transport-deadline <d>] [--verification-deadline <d>] [--max-attempts <n>]

create a plan for a machine.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
a duration is in whole seconds, such as 90s or 24h; an omitted value takes the server's default. An adopt plan takes no
mode, deadline or attempt limit. The plan is not approved and nothing runs until a warden approves it and, for
apply-config, starts its apply, unless a standing approval rule fits it: the rule then approves it as it is made, and
the controller acts on it when its gates allow.
where a warden hid a stored copy behind the change, only a warden or an admin sees the diff.

Roles: publisher.

Flags: --check-validity, --cluster, --expect-epoch, --expect-principal, --expires-in, --idempotency-key, --machine, --max-attempts, --max-observation-age, --mode, --operation, --release, --transport-deadline, --verification-deadline

Global flags and exit codes: bronzewardctl help global.
```

### plan cancel

```text
usage: bronzewardctl plan cancel <plan> --reason <text>

cancel a plan.

a cancelled plan cannot be committed; a committed plan's operation ends only while no attempt is recorded, and an attempt
already recorded is not stopped.

Roles: publisher (its own plan), else warden.

Flags: --expect-epoch, --expect-principal, --idempotency-key, --reason

Global flags and exit codes: bronzewardctl help global.
```

### plan apply

```text
usage: bronzewardctl plan apply <plan> [--from <time> --until <time>]

start the apply of an approved plan.

prints the plan on standard error, then asks Start the apply? [y/N] and sends only on y or yes, on the terminal or as one
line of standard input. Enter, n and the end of input send nothing. There is no --yes, and --no-input refuses. A plan a
person approved is sent only once its apply is started; a standing rule's approval and an adopt plan need no start. It
does not wait for the operation. --from and --until, given together, give the start a window: the controller commits the plan
only inside it; a send begun just before the end can finish after it, and a busy controller can miss the whole window. Each is RFC 3339 or a date and time of day in this machine's time zone (2026-12-20 02:00); the question shows
both local time and UTC. The window ends in the future and by the plan's expiry. A window cannot be changed: to change one that
has not opened, revoke the plan's approval first (approval revoke), then make, approve and start a new plan; otherwise the old
plan is still eligible for commitment when its window opens. A plan the controller did not commit before its window passed is not committed.

Roles: warden. Needs a person signed in, not an automation token.

Flags: --expect-epoch, --expect-principal, --from, --idempotency-key, --until

Global flags and exit codes: bronzewardctl help global.
```

## apply

```text
usage: bronzewardctl apply <release> (--machine <a,b> | --all) [--diff] [--from <time> --until <time>]

apply a release to the machines you choose.

makes one apply-config plan for each machine chosen, by name or ID, or --all of the release's machines, prints each machine with
its role, profiles and plan expiry, and with --diff each plan's change, on standard error, then asks Approve and start them? [y/N]
and approves and starts every plan listed only on y or yes; a plan approved already that waits for its start is only started.
A plan whose change cannot be read, that is withheld, or that overwrites a drifted configuration is left out. Enter, n and the
end of input send no approval and no apply start, and cancel the plans this command made and nobody approved meanwhile; a plan somebody else prepared is never cancelled here. A Ctrl-C at
the question leaves the plans to expire at the time each shows. A machine already applied, frozen, in drift, in an operation or with
another operation's plan waiting is left out with its reason.
There is no --yes, --no-input refuses, and -o json and -o yaml are not offered. It does not wait for the operations.
--from and --until, given together, give every start the same window, as plan apply does: the controller commits each plan only inside it.

Roles: warden. Needs a person signed in, not an automation token.

Flags: --all, --diff, --from, --machine, --until

Global flags and exit codes: bronzewardctl help global.
```

## approve

```text
usage: bronzewardctl approve (<plan>... | --cluster <a,b> | --all) [--start [--from <time> --until <time>]] [--together]

approve a plan, or the plans of several clusters in one act.

prints the plan and the predicted self-approval on standard error, then asks Approve it? [y/N] and sends only on y or yes,
on the terminal or as one line of standard input. Enter, n and the end of input send nothing. There is no --yes, and
--no-input refuses. An approval starts no operation, so approve does not wait. A plan for a machine's configuration is
sent only once a warden also starts its apply, with plan apply.
Several plans, --cluster (the proposed plans of those clusters, by name or ID) or --all (those of every cluster where you hold warden)
are shown together, each with its self-approval prediction, then approved in one act with one approval each: all or none. A plan whose
change is hidden or withheld is left out with its reason. Only the plans shown are approved; one that can no longer be approved is named in the refusal and none is approved.
--start also starts each approved plan's apply, one request each, after the approval. With --start, --from and --until, given together,
give every start the same window, as plan apply does: the controller commits each plan only inside it. They are refused without --start.
--together sends even one plan as an act of its own, as several plans are: the line that repeats a lost act carries it.

Roles: warden. Needs a person signed in, not an automation token.

Flags: --all, --cluster, --expect-epoch, --expect-principal, --from, --idempotency-key, --start, --together, --until

Global flags and exit codes: bronzewardctl help global.
```

## approval

```text
usage: bronzewardctl [global flags] approval <command> [arguments]

approvals of plans

  approval show               show an approval
  approval revoke             revoke an approval

Run bronzewardctl help approval <command> for a command's flags, notes and roles.
```

### approval show

```text
usage: bronzewardctl approval show <approval>

show an approval.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

### approval revoke

```text
usage: bronzewardctl approval revoke <approval> --reason <text>

revoke an approval.

a revocation ends an uncommitted approval and undoes no commitment; an attempt already recorded is not stopped.

Roles: warden.

Flags: --expect-epoch, --expect-principal, --idempotency-key, --reason

Global flags and exit codes: bronzewardctl help global.
```

## rule

```text
usage: bronzewardctl [global flags] rule <command> [arguments]

standing approval rules: what may be approved with no person looking

  rule list                   list the standing approval rules
  rule show                   show a standing approval rule
  rule create                 write a standing approval rule
  rule revoke                 revoke a standing approval rule

Run bronzewardctl help rule <command> for a command's flags, notes and roles.
```

### rule list

```text
usage: bronzewardctl rule list [--cluster <cluster>] [--state active|expired|revoked|earlier-epoch]

list the standing approval rules.

--cluster is a cluster's name or ID. One page unless --all.

Roles: any.

Flags: --all, --cluster, --cursor, --limit, --state

Global flags and exit codes: bronzewardctl help global.
```

### rule show

```text
usage: bronzewardctl rule show <rule>

show a standing approval rule.

<rule> is a rule's ID (rul_...), which rule list prints.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

### rule create

```text
usage: bronzewardctl rule create --cluster <cluster> --operation adopt|apply-config (--all-workers | --machine <a,b>)
                     (--composed-by <machine,...>|all | [--profile <name or prv_ ID>]... [--fragment <name or frv_ ID>]...)
                     [--release <release>] [--expires-in <d>]
                     [--window-from HH:MM --window-until HH:MM --window-zone <zone>] --reason <text>

write a standing approval rule.

--cluster and --machine are names or IDs; a rule names machines that read worker only.
--composed-by takes everything the release composes for those machines, profile pins included; all is every machine the
rule is for. --profile and --fragment take the name the release composes for the chosen machines, or a revision's ID;
--profile adds no pins. The release is the cluster's newest unless --release. --expires-in is 168h unless given, at most
720h. Prints the content and what the rule will approve on standard error, then asks Write it? [y/N] and writes only on
y or yes. There is no --yes, and --no-input refuses. A repeat of an unknown outcome gives everything by identifier, as
printed. --window-from, --window-until and --window-zone, given together, give an apply-config rule a daily window: a time
of day each, HH:MM, on the wall clock of a time zone as the server's database spells it (Europe/Brussels); an until before
the from crosses midnight. The controller commits the plans the rule approves only inside it, and a send begun just before
the end can finish after it. With none, the rule sends at once. A window cannot be changed: revoke the rule and write another.

Roles: warden. Needs a person signed in, not an automation token.

Flags: --all-workers, --cluster, --composed-by, --expect-epoch, --expect-principal, --expires-in, --fragment, --idempotency-key, --machine, --operation, --profile, --reason, --release, --window-from, --window-until, --window-zone

Global flags and exit codes: bronzewardctl help global.
```

### rule revoke

```text
usage: bronzewardctl rule revoke <rule> --reason <text>

revoke a standing approval rule.

shows the rule and what its end records on standard error, then asks Revoke it? [y/N] and sends only on y or yes. There
is no --yes, and --no-input refuses. A rule that already has an end is not revoked again.

Roles: warden. Needs a person signed in, not an automation token.

Flags: --expect-epoch, --expect-principal, --idempotency-key, --reason

Global flags and exit codes: bronzewardctl help global.
```

## operation

```text
usage: bronzewardctl [global flags] operation <command> [arguments]

operations: what a plan did

  operation list              list the operations
  operation show              show an operation
  operation watch             follow an operation until it ends

Run bronzewardctl help operation <command> for a command's flags, notes and roles.
```

### operation list

```text
usage: bronzewardctl operation list [--plan <id>] [--machine <machine>] [--cluster <cluster>] [--state <s>] [--kind <k>]

list the operations.

--machine is a machine's name or its ID (mch_...); --cluster narrows a name two clusters hold.

Roles: any.

Flags: --all, --cluster, --cursor, --kind, --limit, --machine, --plan, --state

Global flags and exit codes: bronzewardctl help global.
```

### operation show

```text
usage: bronzewardctl operation show <operation>

show an operation.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

### operation watch

```text
usage: bronzewardctl operation watch <operation> [--timeout <d>]

follow an operation until it ends.

prints one line per event until the operation ends, then its outcome; it goes on past unresolved. --timeout (30m) ends the
watch, not the operation, with exit 5; Ctrl-C stops only the watch, with exit 130.

Roles: any.

Flags: --timeout

Global flags and exit codes: bronzewardctl help global.
```

## act

```text
usage: bronzewardctl [global flags] act <command> [arguments]

the audit record

  act list                    list the audit record

Run bronzewardctl help act <command> for a command's flags, notes and roles.
```

### act list

```text
usage: bronzewardctl act list

list the audit record.

Roles: any.

Flags: --all, --cursor, --limit

Global flags and exit codes: bronzewardctl help global.
```

## recovery

```text
usage: bronzewardctl [global flags] recovery <command> [arguments]

recovery after a restore

  recovery status             the epoch, recovery mode, entry and exit, and each scope's next step
  recovery enter              enter recovery
  recovery exit               leave recovery
  recovery scope-account      account every unaccounted attempt of a machine after a restore
  recovery account            account one attempt whose response was lost
  recovery takeover           make the serving controller own an operation
  recovery resolve            end an unresolved operation that has no attempt
  recovery mark               record what the evidence supports for a machine
  recovery release            release a ready scope

Run bronzewardctl help recovery <command> for a command's flags, notes and roles.
```

### recovery status

```text
usage: bronzewardctl recovery status

the epoch, recovery mode, entry and exit, and each scope's next step.

Roles: any.

Global flags and exit codes: bronzewardctl help global.
```

### recovery enter

```text
usage: bronzewardctl recovery enter --restored family=<f>,backup=<id>,taken-at=<time> [--restored ...]
                     --stopped-at <time> --reason <text>

enter recovery.

on a server started for recovery; sent only after a y. A repeat of an unknown outcome takes --idempotency-key
and --expect-principal, no epoch. Times are RFC 3339.

Roles: admin. Needs a person signed in, not an automation token.

Flags: --expect-principal, --idempotency-key, --reason, --restored, --stopped-at

Global flags and exit codes: bronzewardctl help global.
```

### recovery exit

```text
usage: bronzewardctl recovery exit [--fact name=value]...

leave recovery.

once every scope is released.

Roles: admin. Needs a person signed in, not an automation token.

Flags: --expect-epoch, --expect-principal, --fact, --idempotency-key

Global flags and exit codes: bronzewardctl help global.
```

### recovery scope-account

```text
usage: bronzewardctl recovery scope-account <machine> --start <observation> --end <observation> [--explanation <text>] [--cluster <cluster>]

account every unaccounted attempt of a machine after a restore.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
shows the window and the risk, and is sent only when y is answered to the question that names the machine.

Roles: admin. Needs a person signed in, not an automation token.

Flags: --cluster, --end, --expect-epoch, --expect-principal, --explanation, --idempotency-key, --start

Global flags and exit codes: bronzewardctl help global.
```

### recovery account

```text
usage: bronzewardctl recovery account <operation> <attempt> --start <observation> --end <observation> [--explanation <text>]

account one attempt whose response was lost.

the same window, risk and question as scope-account.

Roles: admin. Needs a person signed in, not an automation token.

Flags: --end, --expect-epoch, --expect-principal, --explanation, --idempotency-key, --start

Global flags and exit codes: bronzewardctl help global.
```

### recovery takeover

```text
usage: bronzewardctl recovery takeover <operation> --reason <text>

make the serving controller own an operation.

makes the serving controller the owner of a non-terminal operation; sends nothing to the node. A repeat of an unknown
outcome also takes --generation as printed.

Roles: admin. Needs a person signed in, not an automation token.

Flags: --expect-epoch, --expect-principal, --generation, --idempotency-key, --reason

Global flags and exit codes: bronzewardctl help global.
```

### recovery resolve

```text
usage: bronzewardctl recovery resolve <operation> --reason <text>

end an unresolved operation that has no attempt.

ends an unresolved operation with no attempt as cancelled and records no remote outcome. A repeat of an unknown outcome
sends the same body without the state checks.

Roles: admin. Needs a person signed in, not an automation token.

Flags: --expect-epoch, --expect-principal, --idempotency-key, --reason

Global flags and exit codes: bronzewardctl help global.
```

### recovery mark

```text
usage: bronzewardctl recovery mark <machine> [--fact name=value]... [--cluster <cluster>]

record what the evidence supports for a machine.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
records the state the evidence supports: ready, blocked or unresolved.

Roles: admin. Needs a person signed in, not an automation token.

Flags: --cluster, --expect-epoch, --expect-principal, --fact, --idempotency-key

Global flags and exit codes: bronzewardctl help global.
```

### recovery release

```text
usage: bronzewardctl recovery release <machine> [--fact name=value]... [--cluster <cluster>]

release a ready scope.

<machine> is a machine's name or its ID (mch_...). A name that two clusters hold needs --cluster, a cluster's name or ID, or the ID.
a release is not an approval.

Roles: admin. Needs a person signed in, not an automation token.

Flags: --cluster, --expect-epoch, --expect-principal, --fact, --idempotency-key

Global flags and exit codes: bronzewardctl help global.
```

## identity

```text
usage: bronzewardctl [global flags] identity <command> [arguments]

identities of people and services

  identity revoke             revoke an identity

Run bronzewardctl help identity <command> for a command's flags, notes and roles.
```

### identity revoke

```text
usage: bronzewardctl identity revoke (--identity <id> | --iss <iss> --sub <sub>) --reason <text>

revoke an identity.

permanent; names the identity (or the subject and its issuer), then sends only after a y.

Roles: admin. Needs a person signed in, not an automation token.

Flags: --expect-epoch, --expect-principal, --idempotency-key, --identity, --iss, --reason, --sub

Global flags and exit codes: bronzewardctl help global.
```

## grant

```text
usage: bronzewardctl [global flags] grant <command> [arguments]

roles given to people, on the whole installation or on named clusters

  grant list                  list the grants with their state
  grant show                  show one grant
  grant create                grant a role to a person
  grant revoke                revoke a grant

Run bronzewardctl help grant <command> for a command's flags, notes and roles.
```

### grant list

```text
usage: bronzewardctl grant list [--state active|revoked|subject-revoked|earlier-epoch]

list the grants with their state.

needs viewer on the whole installation. One page unless --all.

Roles: viewer.

Flags: --all, --cursor, --limit, --state

Global flags and exit codes: bronzewardctl help global.
```

### grant show

```text
usage: bronzewardctl grant show <grant>

show one grant.

needs viewer on the whole installation. <grant> is a grant's ID (grt_...), which grant list prints.

Roles: viewer.

Global flags and exit codes: bronzewardctl help global.
```

### grant create

```text
usage: bronzewardctl grant create --iss <iss> --sub <sub> --role viewer|author|publisher|warden|admin
                     (--installation | --cluster <cluster> [--cluster <cluster>]...) --reason <text>

grant a role to a person.

the person is named by their issuer and subject, which whoami shows them; they need not have signed in.
--cluster is a cluster's name or ID, once per cluster; admin takes --installation only.
Prints what will be granted on standard error, then asks Grant it? [y/N] and sends only on y or yes. There is
no --yes, and --no-input refuses.

Roles: admin. Needs a person signed in, not an automation token.

Flags: --cluster, --expect-epoch, --expect-principal, --idempotency-key, --installation, --iss, --reason, --role, --sub

Global flags and exit codes: bronzewardctl help global.
```

### grant revoke

```text
usage: bronzewardctl grant revoke <grant> --reason <text>

revoke a grant.

shows the grant and what its end records on standard error, then asks Revoke it? [y/N] and sends only on y or
yes. There is no --yes, and --no-input refuses. Revoking a warden or admin grant also ends the standing approval
rules that person wrote on the clusters it covered.

Roles: admin. Needs a person signed in, not an automation token.

Flags: --expect-epoch, --expect-principal, --idempotency-key, --reason

Global flags and exit codes: bronzewardctl help global.
```
