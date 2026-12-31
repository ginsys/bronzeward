# Operator guide

How to build, configure and start Bronzeward, and where to go next. The
[walkthrough](walkthrough.md) then takes one existing cluster through adoption, publication,
approval, a safe apply and drift handling.

Bronzeward is not claimed to be ready for production. Its releases are pre-releases
(`v0.N.0-alpha.M`). The supported scope is
[design §18.2](../design/Talos_Configuration_and_Machine_Management_Design.md#182-phase-1---configuration-control-on-an-existing-cluster),
and the [acceptance plan](../spec/acceptance-plan.md) defines what must be checked.

The guide has three parts:

- **Operator clients**: `bronzewardctl` and the web interface. Start with [install](clients/install.md),
  then [contexts and TLS trust](clients/contexts.md), then a quick start for the
  [command line](clients/quick-start-cli.md) or the [web interface](clients/quick-start-web.md).
  The journeys follow: [sign in and renewal](clients/sign-in-and-renewal.md),
  [connect a cluster](clients/connect-a-cluster.md),
  [the inventory](clients/inventory.md),
  [why a machine has another value](clients/configuration.md), [editing](clients/editing.md),
  [sharing a fragment between clusters](clients/shared-fragments.md),
  [protected import](clients/protected-import.md), [publication](clients/publication.md),
  [plans and approval](clients/plan-and-approval.md),
  [operation tracking](clients/operation-tracking.md),
  [decide on a change made on a machine](clients/drift.md) and
  [recover after a restore](clients/recovery-after-restore.md). When a client cannot reach or use the
  server, see [client troubleshooting](clients/client-troubleshooting.md). The
  [command reference](clients/cli-reference.md) of `bronzewardctl` is generated from its command
  table. Six of the client pages carry a screenshot taken on the participant fixture; each page
  says which state it shows and which it does not.
- **Deployment**: [hosting](deployment/hosting.md) (TLS, routing, the web files and the
  client-configuration file), the [identity provider](deployment/identity-provider.md) (Zitadel),
  and [upgrade and rollback](deployment/upgrade.md). For a Kubernetes deployment the
  [database and OpenBao](deployment/kubernetes-database-and-openbao.md) manifests work; Bronzeward
  itself does not run from them yet ([specification](../spec/kubernetes-deployment.md)). The
  [ResourceSet](deployment/kubernetes.md) that installs all of it, with its
  [parameters](deployment/kubernetes-parameters.md), is built; only a first install has run, on a throwaway
  cluster.
- **Server administration**: this page (build, configuration, migration, tokens), the
  [walkthrough](walkthrough.md), [recovery](recovery.md) with its external prerequisites,
  [limits](limits.md) and [troubleshooting](troubleshooting.md).

## The profile

Bronzeward supports one deployment profile
([design §7.7](../design/Talos_Configuration_and_Machine_Management_Design.md#77-poc-deployment-profile)):

- PostgreSQL as the database (evidence on 17.11), one server;
- OpenBao KV v2 and Transit as the secret and artifact-encryption provider (evidence on 2.6.1),
  one node, one unseal share;
- Talos clusters reached directly through each node's Talos API (design baseline v1.14.7; a cluster's Talos version is v1.14 or v1.15; the fixture runs v1.14.7, and v1.15 was tested in [one run on disposable nodes](../design/research/20261230-talos-115-clusters.md); a node label applied in no-reboot mode is evidenced as active on the v1.14.5 fixture and no other class is, ginsys/bronzeward#714).

No other database or provider is supported. Several Bronzeward instances can share one database: that is
tested in CI, and two pods behind one Service were measured on a throwaway cluster
([record](../design/research/20261224-kube-shape-rehearsal.md#two-pods-behind-one-service)). Two database
pods with synchronous replication, on one node, had one planned switchover and one lost primary during an apply
([record](../design/research/20261224-kube-shape-rehearsal.md#two-database-pods)); the loss of a node or a network
is unmeasured, and so is replication of OpenBao. A failover to a database that lacks the last commits is a restore:
Bronzeward does not assume that it can detect it, so
[start in recovery mode](recovery.md#restoring-from-a-backup) after one. One OpenBao failover was measured on a
throwaway cluster, with Bronzeward's readiness read only after it
([record](../design/research/20261224-kube-shape-rehearsal.md#controls)). Auto-unseal is unmeasured apart from
unlocking after initialisation, restart and restore with the
[Kubernetes static seal](deployment/kubernetes-database-and-openbao.md#unlocking-by-itself-the-static-seal).
A server that
stops or restarts in the middle of an apply leaves it for a running server, or its replacement, to
take over. That server waits until the stopped one's registration has expired, one
`ingestion.lease` after its last renewal (after its registration, where it never renewed), and then
one more lease counted from when it first sees it expired. Both are the stopped server's lease. A
replacement started hours later still waits that second one after it starts. A recovery start
registers nothing, so what it left is taken over with no wait. You run,
secure and back up PostgreSQL, OpenBao and the store holding Bronzeward's provider tokens yourself
(design §7.7, "Operator responsibilities").

A server logs two lines about its own registration.
`instance registration: not confirmed; trying again at the next heartbeat: <cause>` says that one write
of it, the first or a renewal, was not confirmed. The server tries again at its next
`ingestion.heartbeat`, and one such line asks nothing of you. A line that repeats at every heartbeat
says that no write is confirmed: look at the database now, because the other line appears only once a
renewal succeeds again.
`instance registration: it had lapsed; renewed` is the line to act on: when the server renewed its
registration, it found it already expired, or gone, as after a database restore. Look for a database that
was slow or unreachable, or a server that was paused. Where the database is slow only at times, a longer `ingestion.lease` lets more renewals in a row go unconfirmed
before the registration lapses. It costs time: a stopped server's work is taken over later, and a step
that failed is tried again later. It must stay shorter than `ingestion.absoluteExpiry`. Each try is cut
off after one `ingestion.heartbeat`, so where every renewal takes longer than that, a longer lease alone
does not help. Raise the heartbeat too, and keep the lease several times as long; the server then also
looks for work less often.

## Two ways to run it

- **The disposable fixture** ([`fixtures/`](../../fixtures/README.md)): a two-node Talos cluster,
  PostgreSQL, OpenBao, an OIDC issuer with synthetic humans and three server instances, all in
  Docker on one Linux host. Every secret is synthetic. This is the environment the walkthrough is
  written for, and the one a reviewer should use.
- **Your own deployment**: the same binary and configuration file against your own services. Each
  walkthrough step ends with a note on what differs.

## Build

Prerequisites: Go at the version `mise.toml` pins, and [mise](https://mise.jdx.dev/) (or run the
`go build` lines below yourself). The fixture needs more; see
[its prerequisites](../../fixtures/README.md#prerequisites).

```sh
mise trust            # once per fresh checkout: mise refuses an untrusted mise.toml
mise run build        # bin/bronzeward and bin/oidc-fixture
# without mise, the same two builds:
go build -o bin/bronzeward ./cmd/bronzeward
go build -o bin/oidc-fixture ./fixtures/oidc
```

`bin/bronzeward` is the server and its operator commands: `serve`, `migrate`,
[`check-library`](deployment/upgrade.md#check-the-stored-configurations), `token`, `grant-admin`, `orphans`
and `version`. Each but `version` takes `-config <file>`.

## Configure

Start from [`examples/bronzeward.yaml`](../../examples/bronzeward.yaml), whose comments name each
setting and its contract. The DSN carries a password, so make your copy readable only by the user
that runs Bronzeward before filling it in:

```sh
install -m 600 examples/bronzeward.yaml bronzeward.yaml
```

The blocks:

| Block | What you set |
|---|---|
| `listen` | The address to serve on. Plain HTTP: terminate TLS in front of it. Port `0` takes a free port, which `serve` reports when it starts (see [Migrate, then serve](#migrate-then-serve)). |
| `health` | Optional. `listen` (`host:port`, such as `:8082`) starts a second listener for [health probes](#health-probes). |
| `database.dsn` | Your PostgreSQL DSN, with credentials. |
| `auth.oidc` | Your identity provider's issuer, the audience, the groups claim, the claim a person's display name is read from (default `name`, else `preferred_username`), the longest token lifetime accepted (default 15 minutes). |
| `auth.roles` | Which groups grant `viewer`, `author`, `publisher`, `warden` and `admin`, each on the whole installation or on named clusters ([Identities and roles](#identities-and-roles)). |
| `auth.deniedSubjects` | Subjects refused from configuration, which survives a database restore; list a subject here before revoking it: a human as `{iss: ..., sub: ...}`, a service identity as `{identity: idn_..., name: ...}`, both in one entry (persistence API §10.4). |
| `execution` | `maxTransportDeadline` (required), and the defaults a plan binds when its request leaves a value out. |
| `provider` | OpenBao's address, its namespace (`namespace`, default `bronzeward`), the four Transit key names, and one token file per identity or, on Kubernetes, `kubernetesAuth` ([pod sign-in](#pod-sign-in)). Without it, ingestion and publication answer `503`. |
| `ingestion` | Required with `provider`: this instance's name and the claim and job timers. |

OpenBao needs KV v2 at `secret/`, Transit at `transit/`, the four Transit keys, and one policy per
identity (with token files, `bw-token-self` too), all inside one namespace. The fixture's policies are the reference:
[`fixtures/openbao/policies`](../../fixtures/openbao/policies), described in
[OpenBao keys and policies](../../fixtures/README.md#openbao-keys-and-policies). Each identity gets
its OpenBao token in one of two ways, the same for all of them: from a token file, or on Kubernetes
by [pod sign-in](#pod-sign-in). A token file is mode 0600 and named by an absolute path.

**Token lifetime.** This part, up to Pod sign-in, is about token files. Bronzeward renews the tokens
it reads from them ([compilation §1.1.1](../spec/compilation.md#111-renewing-file-tokens)). Give
each token a **periodic** lifetime, which renewal can hold for as long as the server runs, and the
`bw-token-self` policy
([`bw-token-self.hcl`](../../fixtures/openbao/policies/bw-token-self.hcl)) beside its identity's one.
It grants a token lookup and renewal of itself, nothing else. Create each identity's token in
Bronzeward's namespace, with a root token or `sudo` on the creation path:

```sh
BAO_NAMESPACE=bronzeward bao token create -orphan -period=768h \
  -policy=bw-executor -policy=bw-token-self -no-default-policy
```

A server that was down, or cut off from OpenBao, for almost 32 days renews again on return. A period
above the server's maximum lifetime is cut to it. Without `-orphan`, OpenBao revokes the token when
the token that created it expires or is revoked. The output holds the token, for the file, and its
accessor. Keep the accessor: `BAO_NAMESPACE=bronzeward bao token lookup -accessor <accessor>` shows
when the token expires. A periodic token lives as long as anyone renews it, so revoke a leaked one
by its accessor (`bao token revoke -accessor <accessor>`) and replace it.

**What the log says.** One line each time a token's status changes, and one a day while it is not
`renewed`: `openbao token: identity=… status=… http=… expires=…`. It is the only place renewal shows;
readiness does not follow it.

| `status` | Meaning |
|---|---|
| `renewed` | The last renewal held the token's lifetime. |
| `ending` | The token has an end that renewal cannot move, the `expires` time. Replace it before then. |
| `expired` | That time has passed. |
| `denied` | OpenBao answered `403`: the token lacks `bw-token-self`, was revoked, or was dead at start. |
| `unavailable` | OpenBao did not answer the check, or answered an error; a sealed one answers `503`. |
| `unreadable` | The file cannot be read, or is not mode 0600 or tighter. The token already held stays in use. |

A token from before renewal keeps working until it expires: without `bw-token-self` it reads
`denied`, and an ordinary token with the default lifetime that has the policy reads `ending` from its
first renewal, with its end in the line, which is a real end and not a fault.

**Replacing tokens.** Write the new token to a file beside the old one (mode 0600) and rename it over
that identity's file. No restart is needed: the server reads the file at each check, at most an hour
apart, and when OpenBao refuses a call.

**The orphan report's token** is renewed only when `bronzeward orphans` runs, so a periodic one left
unused for longer than its period is dead at the next run. Where the report runs rarely, create a
short token for the run (`-ttl=1h` in place of `-period`, the same two policies) and write it to the
file, or renew the periodic one by hand inside each period
(`bao token renew -accessor <accessor>`).

#### Pod sign-in

With `provider.kubernetesAuth` no OpenBao token is stored. Each identity signs in to OpenBao's
Kubernetes auth method with the pod's ServiceAccount token, and signs in again when OpenBao refuses
a call. [Compilation §1.1](../spec/compilation.md#11-signing-in-to-openbao) holds the whole
contract.

1. In Bronzeward's namespace, enable the Kubernetes auth method and let OpenBao call the Kubernetes
   TokenReview API, as OpenBao's Kubernetes auth documentation describes.
2. Write one role per identity, each with that identity's policy and no other:

   ```sh
   BAO_NAMESPACE=bronzeward bao write auth/kubernetes/role/bw-executor \
     bound_service_account_names=bronzeward bound_service_account_namespaces=bronzeward \
     audience=bronzeward-openbao token_policies=bw-executor token_no_default_policy=true \
     token_ttl=1h token_max_ttl=1h
   ```

3. Give the pod a projected ServiceAccount token for the audience `bronzeward-openbao`, valid 600 s.
4. Configure Bronzeward, with no `*TokenFile` key:

   ```yaml
   provider:
     kubernetesAuth:
       tokenFile: /var/run/secrets/bronzeward-openbao/token
       roles:
         ingestion: bw-ingestion
         compiler: bw-compiler
         metadata: bw-metadata
         executor: bw-executor
         signer: bw-signer                # optional
         presence: bw-presence            # optional
         orphanReport: bw-orphan-report   # `bronzeward orphans` needs it
   ```

The server signs its identities in at start and tries again every 5 seconds until each has signed
in, so a sealed or refusing OpenBao does not end it. Until each has, the
[health listener](#health-probes) answers `503` to `/readyz`; after that, a sealed or refusing OpenBao
does not change readiness. `orphanReport` is not one of them: it signs in
when `bronzeward orphans` runs. Its log has one line each time an identity's sign-in outcome changes, with
the class `signed-in`, `denied` (the role or the pod token was refused) or `unavailable`.

**The namespace.** Every request goes to the namespace in `provider.namespace`, sent as the
`X-Vault-Namespace` header (OpenBao 2.3 or later). When the setting is absent the namespace is
`bronzeward`. You create the namespace, its two mounts, the four keys, the policies, and the tokens
or, for pod sign-in, the roles yourself; Bronzeward creates none of them, and a namespace that does not exist makes every provider
request fail. A nested name such as `ops/bronzeward` is allowed. A name with a leading, trailing or
doubled `/`, a `.` or `..` part, or a `%`, `#`, `?`, `\`, space or control character is refused when
the configuration loads. To use OpenBao's root namespace, write `namespace: ""`: that is how to run
against an OpenBao without namespaces, and it is what the fixture and `mise run dev-bao` need,
because they mount `secret/` and `transit/` in the root. An existing deployment that keeps its
mounts in the root namespace must add `namespace: ""` when it upgrades, because the default changed
from the root to `bronzeward`.

Each cluster's Talos CA key reaches OpenBao through Bronzeward, never by your own write: a person
with the `warden` role, or automation holding a key permission (below), supplies the cluster's first key, and the
signer identity stores it (persistence API §3.4). A person onboards a cluster with one command:

```sh
bronzewardctl cluster onboard --talosconfig ./talosconfig --name <name> --kubernetes-endpoint <https url>
```

`cluster onboard` records the cluster and its machines, supplies the first key, imports each
machine and gives each an assignment that selects nothing. `cluster first-key` supplies or replaces the key alone, and the cluster's id is the `cl_...`
identifier Bronzeward returns when the cluster is recorded (walkthrough, S1).

**The secrets set.** With the CA key, a first key stores the rest of the cluster's Talos secrets
set at `secret/data/access/talos-secrets/<cluster id>` (persistence API §3.4). No route reads it
and nothing uses it yet. The answer names the parts the document did not hold; supplying a first
key again stores a new set. A secrets bundle has no place for further etcd encryption keys, so a
bundle supplied after a control plane configuration stores a set without them: supply a control
plane configuration when the cluster has further encryption keys.

**Upgrading.** Add `create`, `read` and `update` on `secret/data/access/talos-secrets/*` to the
signer's policy ([`bw-signer.hcl`](../../fixtures/openbao/policies/bw-signer.hcl)). Until then a
first-key supply is refused `503` before it stores anything.

## Migrate, then serve

```sh
bin/bronzeward migrate -config bronzeward.yaml
bin/bronzeward serve -config bronzeward.yaml  # runs until stopped
```

From another shell:

```sh
curl -i http://127.0.0.1:8080/livez           # 204 once serving
```

`serve` binds its listen address first, before it opens the database, and prints one line on standard
output: `listening on <host:port>`. The address is the one the kernel bound, so `listen: 127.0.0.1:0`
reports the port it took and `listen: :0` reports `[::]:<port>`. An address that is taken ends `serve`
with an error naming it, before any database work. The reported address is bound, not ready: the
kernel accepts connections while `serve` opens the database, and `/livez` answers `204` only once
`serve` is serving.

`migrate` is the only way the schema changes. It applies the binary's migrations, records the
installation epoch on first use, and prints
`the schema is at version N and admits this binary, at M`. `serve` refuses a schema that is older
than its own or no longer admits it. [Upgrade and rollback](deployment/upgrade.md) says when
`migrate` runs beside serving servers and when every server stops first.

`serve -recovery-start` is only for starting after a database or provider restore. It is
covered with recovery, not here.

### Health probes

With `health: {listen: ":8082"}`, `serve` also listens there and prints a second line,
`health on <host:port>`. The listener answers `GET` and `HEAD`, without a token:

| Path | `204` when | Otherwise |
|---|---|---|
| `/livez` | the process is serving; the database is not read | no answer |
| `/readyz` | the database answers within 2 seconds with a schema this binary serves and, with pod sign-in, each identity has signed in once | `503` |

Every other path is `404`, and the API listener has no `/readyz`. A recovery start does not wait for
its entry to be ready; the schema check and the sign-ins still apply. Once `serve` is told to stop, or
its API listener fails, `/readyz` answers `503` and `/livez` `204` until the
[stop](recovery.md#stopping-a-server) is over, a wait for a send included. Readiness says nothing about
your identity provider, a Talos node or whether an apply is moving.

## Identities and roles

**Humans** authenticate with a JWT from your identity provider, sent as
`Authorization: Bearer <token>` on every request. Their roles come from the groups claim through
`auth.roles`. `warden` and `admin` are held only by humans.

Each entry of a role names a group and where it gives the role, on the whole installation or on
named clusters:

```yaml
auth:
  roles:
    viewer: [{group: bw-viewers, installation: true}]
    warden:
      - {group: bw-approvers, installation: true}
      - {group: bw-site-a, clusters: [cl_aaaaaaaaaaaaaaaaaaaaaaaaaa]}  # warden on this cluster only
    admin: [{group: bw-recovery, installation: true}]
```

The roles are written plain: no tags, anchors, aliases or merge keys, and `installation` is `true`.
The file is UTF-8, ends each line with `\n` or `\r\n` and has no byte order mark; the server refuses
a file in another encoding (a UTF-16 file included), with another line break (a lone carriage return)
or with a byte order mark, naming the line where it has one.
`admin` takes `installation: true` only. A person whose token names `bw-site-a` is a `warden` of that
cluster and holds nothing on the others. The cluster identifiers are the `cl_...` ones Bronzeward
returns when a cluster is recorded. A cluster that does not exist yet covers nothing, and adding a
cluster to an entry is a configuration change that takes effect when the server restarts.

The five roles are a ladder, `viewer` < `author` < `publisher` < `warden` < `admin`, and each
includes every role below it, so a group is mapped to the highest role it needs. `viewer` reads.
`author` edits drafts, freezes a machine and reads an import base. `publisher` publishes, creates
plans and cancels its own. `warden` records clusters and machines, supplies cluster keys, imports,
approves, writes standing approval rules, cancels any plan and unfreezes. `admin` does the
recovery acts and revokes identities, and everything a `warden` does
([persistence and API §10.3.4](../spec/persistence-api.md#1034-the-role-ladder)).

**From a configuration that lists group names alone.** Before API revision 32, `auth.roles` took
`viewer: [bw-viewers]`. The server now refuses that file at start and names the entry
(`auth.roles.viewer[0]`) and the two shapes that replace it. Rewrite every group as
`{group: bw-viewers, installation: true}` to keep exactly the role it had. Nothing is read as
installation-wide for you, so a file you have not rewritten never starts, and no role is kept or
widened by accident. Do this before you replace the binary (the [upgrade](deployment/upgrade.md)
page), and keep the old file for a rollback.

**From an installation with the earlier role names.** `auth.roles` no longer takes `approver` or
`recovery-admin`: the server refuses to start with either, and its message names the replacement.
Move the groups of `approver` to `warden`, and those of `recovery-admin` to `admin`, knowing that
`admin` also approves, which `recovery-admin` did not. A person who imported, recorded inventory or
supplied keys as `author` now needs `warden`. The schema was edited in place, so a database made by
an earlier build is refused and has to be created again; its contents are lost
([upgrade](deployment/upgrade.md#upgrade-the-server)).

**Automation** uses a token Bronzeward issues. The token tool talks to the database directly, so
run it on the server host:

```sh
bin/bronzeward token issue -config bronzeward.yaml -name ci -roles author,publisher \
  -responsible <human subject> -operator <your subject>
bin/bronzeward token list -config bronzeward.yaml
bin/bronzeward token rotate -config bronzeward.yaml -identity <idn_...> -operator <your subject>
bin/bronzeward token revoke -config bronzeward.yaml -identity <idn_...> -operator <your subject>
```

`issue` and `rotate` print the token once, on stdout. Roles are `viewer`, `author` and
`publisher`. A token lives 30 days unless `-expires` says otherwise, at most 2160h.

A token may also hold permissions, which no role grants and none of which a token has unless
you give it: `inventory`, `first-key` and `key-replacement`. Add `-permissions inventory,first-key`
to `issue` or `rotate`; every token still needs a role. `rotate` keeps the roles and permissions
it is not given, and `-permissions none` clears them. `list` shows them in its `PERMISSIONS`
column, a dash for none. Each takes effect beside `author`, which `publisher` includes: `inventory` opens discovery and the
cluster and machine records, `first-key` the supply of a cluster's first key, and
`key-replacement` its replacement (persistence API §3.4); either key permission also opens the
read of whether a cluster's key is stored. Give `key-replacement` to a rotation job, not to the
job that onboards clusters. What stays with a person is listed in
[the client words](clients/terms.md).

**Stored grants.** Besides the group mapping, an `admin` gives a person a role that Bronzeward
stores and takes it back ([persistence and API §10.6](../spec/persistence-api.md#106-stored-grants)).
A grant covers the whole installation or one to 256 named clusters (each existing, none twice;
`admin` takes the whole installation only). The person is named by their issuer and subject, which
`bronzewardctl whoami` shows them, and need not have signed in:

```sh
bronzewardctl grant create --iss <issuer> --sub <subject> --role author --cluster lab-a --reason "on call"
bronzewardctl grant list
bronzewardctl grant revoke <grant> --reason "off call"
```

`create` and `revoke` show what they will record and ask y or N. `list` and `show` need `viewer` on
the whole installation. The routes are `POST /api/v1/grants`,
`POST /api/v1/grants/{id}/revocations`, `GET /api/v1/grants` and `GET /api/v1/grants/{id}`. In the
web console an `admin` does the same on the Grants page, under Records. A person who holds a role
on some clusters only finds the controls enabled everywhere; the server refuses, in words, an act on
a cluster where they do not hold it.
`GET /api/v1/identity` shows a person their own roles, and for each cluster where a grant or the
mapping gives more than they hold on the whole installation, a `clusterRoles` entry. Revoking a
`warden` or `admin` grant also ends the standing approval rules that person wrote on the clusters it
covered.

Where no group maps to `admin`, or no `admin` can act, grant the role on the server host. Like the
token tool, the command talks to the database directly:

```sh
bin/bronzeward grant-admin -config bronzeward.yaml -subject <their subject> \
  -reason "first admin" -operator <your subject>
```

It grants `admin` for the whole installation and no other role, and it revokes nothing: revoke a
grant through the API. It cannot check who `-operator` is; it records the subject you give. It works
at any time, before a recovery-mode entry too, and each run writes another grant. A recovery-mode
entry keeps the grants, so after a restore of the database you need it only where your grant was made
after the [moment restored to](recovery.md#restoring-from-a-backup).

## Start the fixture

```sh
fixtures/bin/up            # about two minutes once images are cached
fixtures/bin/bw migrate    # before any instance starts: serve refuses an unmigrated database
fixtures/bin/inject start A
fixtures/bin/inject start B
fixtures/bin/inject start C
fixtures/bin/seed          # the automation identity; its token goes to fixtures/.state/automation-token
curl -i http://127.0.0.1:28080/livez
```

What `up` makes, from [`fixtures/versions.env`](../../fixtures/versions.env):

| Service | Host address |
|---|---|
| Instance A (the one the walkthrough calls) | `http://127.0.0.1:28080` |
| Instance B | `http://127.0.0.1:28081` |
| Instance C (the interruption build) | `http://127.0.0.1:28082` |
| PostgreSQL | `127.0.0.1:25432` |
| OpenBao | `http://127.0.0.1:28200` |
| Talos control plane, worker | `10.55.0.2`, `10.55.0.3` (on the Docker network) |

The OIDC issuer is not published. Tokens are minted offline from its key with the image's `oidc`
binary, as the walkthrough shows. Its synthetic humans are `h-author`, `h-publisher` and
`h-viewer`, each holding the role it names, `h-importer`, `h-approver` and `h-warden`, all
`warden`, `h-recovery` and `h-admin`, both `admin`, and `h-all`, granted `author`, `publisher` and
`warden`. `h-warden` holds what `h-approver` holds, and `h-admin` what `h-recovery` holds.
`h-importer` and `h-approver` are separate so that what `h-importer` imports never marks
`h-approver`'s approval of it as a self-approval. The
[test identity provider](../../fixtures/README.md#test-identity-provider) has the same users and
also `h-none`, which holds no role. A minted token lives five minutes.

`fixtures/bin/down` removes everything, including `fixtures/.state/`. Copy out what you want to
keep first.

## Next

- The [walkthrough](walkthrough.md): adopt the fixture's cluster, publish, approve, apply and handle
  drift.
- [Recovery](recovery.md): stop a server, settle an interrupted operation, restore the database or
  OpenBao.
- [Limits](limits.md): what this version covers, what it does not, and its known gaps.
- [Troubleshooting](troubleshooting.md): read a refusal and a machine's timeline.
