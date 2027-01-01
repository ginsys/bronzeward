# Recovery: stops, interrupted operations and restores

What to do when an apply is cut off part-way, and when the database, OpenBao or the credential
store is restored from a backup. It uses the [walkthrough's setup](walkthrough.md#setup-for-the-commands-below), plus one
more token:

```sh
recovery=$(mint h-recovery)
```

Every write here is `admin`, human-only, and needs an `Idempotency-Key` of 16 to 128
characters of `[A-Za-z0-9_-]`; a shorter key gets `400 invalid-request`. The reads accept any role
and need no key. The full contracts
are [execution and recovery](../spec/execution-recovery.md) and
[persistence and API §12](../spec/persistence-api.md). The same journey as an operator reads it in
the clients, step by step, is [recover after a restore](clients/recovery-after-restore.md).

## Before you need it

[Design §7.7](../design/Talos_Configuration_and_Machine_Management_Design.md) makes these yours, and
nothing in Bronzeward checks them:

- Back up three things: PostgreSQL, the OpenBao node, and the credential store holding provider
  tokens.
- Keep the OpenBao unseal share apart from every backup. Without it OpenBao stays sealed: `serve`
  still starts and answers reads, but compilation, execution and provider-dependent recovery fail.
- Before recording any identity revocation, add its subject to `auth.deniedSubjects`, and leave it
  there: a human by `iss` and `sub`, a service identity by its `identity` and its `name`
  (`bronzeward token list` shows both). A restore can erase the revocation, and a service identity's
  row with it; it does not rewind the list.
- Take the OpenBao backup no earlier than the database backup it pairs with, and keep the
  credential store's backup matched to them.
- While a database backup that names a Transit key version may still be restored, keep that
  version decryptable. Restrict delete, destroy and trim on keys and secrets.
- After restoring any of the three, start in recovery mode (below) before any normal start, and
  name each restored one in the entry.

Write down when each backup was taken. The recovery entry asks for it.

## Stopping a server

`serve` stops on `SIGINT` or `SIGTERM`. It accepts no new request and starts no new send, and gives
in-flight requests 10 seconds; a request still open after that makes it exit 1. A request already
open that would start an ingestion job, and has not passed the server's last check before it
commits, is answered `503` and starts none. Running ingestion jobs are cancelled; a claim they have not released lapses as after any
stop. The server does wait for a send to a machine in flight and records the answer, no longer than
that attempt's transport deadline
(plus 5 seconds for the record). The whole stop is over at most `execution.maxTransportDeadline`
plus 15 seconds after the signal, so give a supervisor's stop period at least 30 seconds more than
that deadline. A plan made while the deadline was higher keeps its own, longer one: a send of it can
outlast that bound and then has no recorded answer. A second signal ends the process at once.
A listener that fails stops the server the same way, with that bound counted from the failure, and
`serve` then exits with an error.

A send the machine accepted leaves its operation `verifying`; no completion observation is taken
after the signal. Other operations keep the state the answer or its absence gave them. A running
server takes over every unfinished one once it has seen the stopped server's registration lapsed for
one of its own `ingestion.lease` periods; a server started as the replacement waits the same,
counted from its own start at the earliest. The takeover moves each to `unresolved` and keeps its
machine's scope held. The new owner then reads the node. Where the acceptance of a send was
recorded, the operation completes only if its reads show the expected result, and otherwise stays
pending or fails. A send with no recorded answer waits for a decision, as below. A stop never
clears an operation by itself.

## Interrupted operations

An apply-config operation moves `committed`, `sending`, `verifying`, then `completed`. When its
owner disappears, the instance that takes it over moves it to `unresolved`. `unresolved` is not an
end state. It leaves as `completed`, `failed` or `rejected` when the outcome is read from the node,
as `sending` when a retry is known to be safe, or as `cancelled` by your decision. Until then no
other operation on that machine can start.

On the fixture, `fixtures/scenarios/s6 run` cuts an operation off at each point. Instance C carries
the interruption seam, and B takes over. What you see at each point once B has taken over:

| Cut off | You see | Who settles it |
|---|---|---|
| Before commitment | No operation; the plan is still approved | The next executor commits it, once its apply is started |
| After commitment, before an attempt | `unresolved`, no attempt (`attempts` is `null`) | Taken over and retried by the server |
| After an attempt was recorded, no response | `unresolved`, an attempt with no response | You: account for the attempt |
| While verifying | `unresolved`, an attempt with a response | The server, from a new observation |

### Read it first

Lists hold at most 500 items per page, and the timeline is oldest first, so what you need is often
past the first page. `items` follows `next` and prints every item, one per line. It fails, rather
than stopping early, on any page that is not a list, such as a refusal:

```sh
items() {   # items <path> <token>
  local page next=
  while :; do
    page=$(call GET "$1?limit=500${next:+&cursor=$next}" "$2") || return
    jq -e '.items | arrays' <<<"$page" >/dev/null || { printf 'items: %s\n' "$page" >&2; return 1; }
    jq -c '.items[]' <<<"$page"
    next=$(jq -r '.next // empty' <<<"$page")
    [ -n "$next" ] || return 0
  done
}

op=<operation id>
call GET /operations/$op "$viewer" | jq '{state, attempts}'     # attempts is null before the first
items "/machines/$machine_w/timeline" "$viewer" | jq -c '{revision, at, kind, entry}'
```

The timeline says who committed, which attempts were made, and every ownership transition. See
[reading the timeline](troubleshooting.md#reading-the-timeline).

### Take it over

A running server takes over what a stopped owner left, with no call from you, after the wait that
[Stopping a server](#stopping-a-server) gives. To move an
operation to the instance you are talking to, take it over from its current generation: the one in
the operation's last `ownership-transition` timeline entry, or in its `commitment` entry (1) if it
was never taken over. An automatic takeover or a recovery entry has usually moved it past 1
already.

```sh
gen=$(set -o pipefail; items "/machines/$machine_w/timeline" "$viewer" | jq -es --arg op "$op" '[.[] |
  select((.kind == "commitment" or .kind == "ownership-transition") and .entry.operation == $op) |
  .entry.generation] | last') &&
  call POST /operations/$op/takeovers "$recovery" "{\"generation\": $gen, \"reason\": \"the owner was stopped\"}" \
    recovery-takeover-1 | jq '{state, generation}'   # unresolved, generation $gen + 1
```

A stale generation, or an operation already `completed`, `failed`, `rejected` or `cancelled`, gets
`409 conflict`.

With `bronzewardctl`, a person signed in as `admin` runs
`recovery takeover <operation> --reason <text>`. The operation body has no owner generation. The
command reads the operation and its events, and sends the highest `generation` that either shows,
or 1 if they show none. The server refuses a generation that is not current, so a wrong read sends
nothing harmful. In that case the command names `operation show` as the next step. If the answer
is lost, the command prints the generation it sent. You repeat it with that value as
`--generation`, together with the other repeat flags it printed. The command
sends nothing to the node. It asks for no typed answer, because the reason is the record.

### Account for an attempt with no response

An attempt is recorded before its request is sent. With no response, nobody knows whether the
request left, or whether it landed. Bronzeward does not guess. You decide, from two observations of the machine:

- `start`: the first observation, begun after the attempt's transport deadline, that read anything
  from the node. It must be that one, not a later one, and it must have a `resourceVersion`; if the
  first read lacks one, the server refuses the decision. No later observation can then serve as the
  start, so for that settle no decision can be recorded today, and what an operator does in that case
  is not decided yet.
- `end`: a `recovery` observation, with a `resourceVersion`, begun after `start` was recorded (its
  `at`) and at least the settle floor (`execution.settleFloor`, 30 s by default) after the latest
  of the transport deadline, the last takeover, and `start`'s `at`. The server takes `recovery`
  observations itself, one per settle floor.

```sh
items "/machines/$machine_w/observations" "$viewer" |    # listed by id: sorted by start (basis) here
  jq -sc 'sort_by(.basis)[] | {id, basis, purpose, startedAt, at, resourceVersion, unread}'
call POST /operations/$op/attempts/$attempt/accountings "$recovery" \
  "$(jq -nc --arg s "$start" --arg e "$end" '{start: $s, end: $e, facts: {explanation: "the node was cut off"}}')" \
  recovery-accounting-1
```

If the resource version moved between the two, say why in `facts.explanation`. The server refuses
a pair that does not meet these rules with `409 conflict` and names the rule. Once accounted, the
server retries or settles the operation. The settle floor is a floor, not a bound: a measured
late landing came 26 to 28 s after its send, and no upper bound was adopted
([late-landing report](../design/research/20261016-late-landing.md)). A request that lands later
still is found as drift only if it leaves the node's configuration different from Applied; one that
reapplies what Applied already records leaves no trace.

With `bronzewardctl`, a person signed in as `admin` records the same decision with
`recovery account <operation> <attempt> --start <observation> --end <observation>`. The command
reads the operation, the observations of its machine, and the settle floor from `GET /server`. It
exits 2 and sends nothing in four cases: the end is not a `recovery` observation, the start has no
resource version, the end has none, or the version moved and `--explanation` is missing. Then it
shows the window, the settle floor and the risk. It then asks `Record accounting for machine <name>
(cluster <cluster>)? [y/N]` and sends the decision only when you answer `y` or `yes`; nothing is
typed back. Each named refusal of the server gets one next step. The answer shows the settle floor
and the anchor that the server recorded, read from the timeline.

In the web interface the recovery page of the operation, `/recovery/operations/<operation>`, has
an "Account for an attempt" section for each attempt with no accounting. It shows the machine by
name, the settle floor and the maximum transport deadline, and the machine's observations twice:
once to choose the start, once to choose the end. An observation that cannot be the start or the
end is off, with the reason. The start is the first observation after the deadline that read at
least one of identity, running version and configuration: where the page can name that deadline,
it marks that one "the first read after the deadline" and gives every other its reason ("it began
at or before the transport deadline", "it read none of identity, running version and
configuration", "it is not the first read after the transport deadline"). For an attempt the
deadline is the attempt's own transport deadline. For a scope on the console it is the later of
the stop plus the maximum transport deadline and the transport deadline of each attempt of the
machine that no accounting covers, which the page reads from the machine's apply operations; where
the machine has more than eight of them, or one cannot be read, the page names no start and says
the server decides. Where that first read read no machine-configuration resource version, the page marks no start and says that the server accepts only that read and refuses it without a version, so no start can be recorded for this settle. The server stays the judge and its refusal still shows. "Read the observations
again" reads them again without losing what
you chose or typed: use it when the settle floor asks you to wait for a later observation. The
sentence above the button says what the decision records: your
judgment that no copy of the request can still land, and that nothing shows whether it did. One
press on "Record accounting" sends it. Nothing is typed back. The form sends nothing in the same
four cases as the command, and a moved version needs an explanation. A named refusal of the server
shows in place with its next step.

### Cancel it

When the outcome cannot be read and no attempt was made, cancel the operation:

```sh
call POST /operations/$op/resolutions "$recovery" '{"to": "cancelled", "reason": "never sent"}' recovery-resolution-1 | jq .state
```

Only `cancelled` is accepted, only from `unresolved`, and only when the operation has no attempt.

`bronzewardctl recovery resolve <operation> --reason <text>` sends the same request. It reads the
operation first. It exits 1 and sends nothing if the operation is not `unresolved` or has an
attempt. The output states that the resolution records no remote outcome. The command asks for no
typed answer.

## Restoring from a backup

A restore of the database takes it back to one moment, the moment restored to, and forgets what
happened after that moment:

- a backup put back without a log: the moment of the backup, as on the fixture;
- a backup with its write-ahead log replayed to the end: the end of the archived log;
- a backup with the log replayed to a chosen time: that time.

Operations that were in flight at that moment look in flight again, and identities revoked after it
look valid. Recovery mode stops anything from acting on that until each machine is checked.
`fixtures/scenarios/s7 run` is the reference run.

The short way is steps 1 to 5: restore, record one entry, and the server releases each machine that
passes its checks and then ends recovery mode. Step 6, by hand, is only for a machine that stays
closed.

### 1. Stop every instance, then restore

Stop every `serve` process and note the time. Restore what was lost from matched backups: PostgreSQL,
OpenBao, the credential store, or several of them. Where the database and OpenBao that the Kubernetes
deployment includes both lost their volumes,
[restoring both included parts](deployment/kubernetes-database-and-openbao.md#restoring-both-included-parts)
gives every step.
On the fixture, with backups taken earlier by `inject db-snapshot <name>` and
`inject bao-snapshot <name>`:

```sh
fixtures/bin/inject kill B                       # and every other running instance
stopped_at=$(date -u +%Y-%m-%dT%H:%M:%SZ)
fixtures/bin/inject db-restore <name>
fixtures/bin/inject bao-restore <name>
```

Before the first server start on the restored database, put every person and service identity
removed after the moment restored to in `auth.deniedSubjects`. The restore brought back their grants,
tokens and standing rules as they were at that moment, and erased their later revocations: until you
record a revocation again, this list is the only thing that keeps them out. A service identity
created after that moment is gone too, row and all; its entry's `name` keeps
`bronzeward token issue` from creating it again under that name.

The order matters: as soon as the recovery instance runs, a restored `admin` grant can record the
entry (step 3), one you took away later included, so a removed admin who can still sign in could do
that before you. List also a person who only lost an `admin` grant after that moment. The list
refuses that person everything, so after the entry
[revoke the grant](README.md#identities-and-roles) again and take the person off the list. The normal
restart of [step 5](#5-restart-normally) reads the shorter list; a restart with `-recovery-start` would
wait for a new entry.

Recording the entry (step 3) needs `admin`. Where your own admin role was granted after the moment
restored to, run [`grant-admin`](README.md#identities-and-roles) on the server now.

### 2. Start one instance in recovery mode

```sh
bin/bronzeward serve -config bronzeward.yaml -recovery-start     # fixture: fixtures/bin/inject start B-recovery
```

Until the entry is recorded it answers everything except `/livez` and the entry with
`409 recovery-mode-active`; a `204` from `/livez` does not mean the entry is recorded. It runs no executor, publisher, adopter or drift loop, and it never
accepts a plan, an approval or an unfreeze, even after the entry.

### 3. Record the entry

Name each restored backup, when it was taken, and when you stopped the servers. A backup is your
identifier; the scripts use the file name and its SHA-256.

```sh
A=http://127.0.0.1:$SERVER_B_PORT     # from here on, every call goes to the recovery instance
call POST /recovery/entries "$recovery" "$(jq -nc --arg s "$stopped_at" '{
  restored: [{family: "database", backup: "pg-t.dump sha256:...", takenAt: "2026-10-18T08:00:00Z"},
             {family: "provider", backup: "bao-t.snap sha256:...", takenAt: "2026-10-18T08:00:05Z"}],
  stoppedAt: $s, reason: "database and OpenBao restored"}')" recovery-entry-1 |
  jq '{previousEpoch, epoch, machines, operations}'
```

With `bronzewardctl`, a person signed in as `admin` records the entry on the recovery
instance. The command states what the entry does, then asks `Enter recovery in <context>? [y/N]` and sends it only when you answer `y` or `yes`. There
is no `--yes`, and `--no-input` sends nothing. It reads the process as started for recovery or
normally from the answer.

```sh
bronzewardctl recovery enter --stopped-at 2026-10-18T08:10:00Z --reason "database and OpenBao restored" \
  --restored family=database,backup=pg-t.dump,taken-at=2026-10-18T08:00:00Z \
  --restored family=provider,backup=bao-t.snap,taken-at=2026-10-18T08:00:05Z
```

If the answer is lost, the command prints the key and principal of the request, and no epoch,
because the entry is sent without one. Repeat it with `--idempotency-key` and `--expect-principal`.
`recovery status` shows the epoch, the mode and each scope's next step. The CLI does not restore a
backup, edit `auth.deniedSubjects` or reissue a token.

The families are `database`, `provider` and `credential-store`. The entry starts a new epoch. A
process started before it may issue no more ownership: its commitments, takeovers, job claims,
ingestions, marks and recovery acts get `503 epoch-superseded`, though it may still answer reads.
Restart every such process. The entry also:

- takes over every apply-config operation in flight, which becomes `unresolved`;
- fails every queued or running publication job (`recovery-mode-entered`) and every running
  ingestion (`ingestion-abandoned`), abandoning every live import claim. These do not resume:
  submit them again once the scope allows;
- moves every machine's scope to `pre-restore-unaccounted`.

It keeps the role grants, automation tokens and standing rules that the database holds
([persistence and API §10.6](../spec/persistence-api.md#106-stored-grants)). A rule approves
nothing until recovery mode ends.

### 4. While the server releases the machines

After the entry the server works through the machines itself. It releases a machine when no restored
operation or attempt holds it, its recorded identity answers, its configuration did not change
between the reads and is the one `Applied` explains, and its artifact and Talos access check. A
drift record open or closed since the entry, or a read since the entry that found another identity,
leaves the machine to you, also where it matches again now. It takes several minutes. A missing or
unreachable dependency the server tries again until it passes; bringing it back is yours. Once every
machine is released it ends recovery mode by itself. All of this rests on the entry, not on your
grants; revoking the person who entered, or listing them in `auth.deniedSubjects`, stops it.

Watch it with `bronzewardctl recovery status`, or on the **Recovery** page. Each machine says whether
the server goes on by itself or the machine is yours (`by hand`), with the reason and the next step.
After a restore of the database, a machine you added after the moment restored to is not there: add
it again.

Meanwhile, through the recovery instance, which accepts no plan and no approval:

- Re-record every revocation the restore erased (`POST /identity-revocations`, or `bronzewardctl
  identity revoke`, which states that a revocation is permanent, adds no `auth.deniedSubjects`
  entry and reissues no token, and sends only after you answer `y`). Keep every removed subject
  in `auth.deniedSubjects`, including the ones you just added: the list survives a later restore,
  which could erase the revocation again. A service identity created after that moment has no record
  to revoke (`404`): keeping it in the list is enough.

Where you restored the database, check what it brought back: `bronzewardctl grant list`,
`bronzewardctl rule list` and `bronzeward token list`. A grant, rule or token revoked after the
moment restored to is no longer revoked, and one made after it is gone. Make them what should be in
force now. Where you restored only OpenBao or the credential store, they are still current: skip this.

- Creating a rule waits for the restart of step 5: the recovery instance refuses it.
- `bronzeward token list` needs `-config` for this installation, and `grant list` and `rule list`
  show one page unless you add `--all`.
- Without `-roles` and `-permissions`, `bronzeward token rotate` copies those of the newest token
  of that service identity in the restored database, which can be more than the service should
  hold: name both (`-permissions none` for none).

The server's checks do not cover the provider references or the backup pairing
([step 6](#6-by-hand-a-machine-that-stays-closed), "Check dependencies"): those stay yours.

### 5. Restart normally

Stop the recovery instance and start the instances without the flag. Restart even where recovery
mode has already ended: the recovery instance never accepts a plan, and runs no executor or publish
worker. Where recovery mode is still on, no plan commits on a machine that is not released, and the
server goes on releasing. The normal restart is what settles a restored operation that has an
attempt and runs any publication you queued. Without it, such an operation stays `unresolved`, its
scope can never be released, and the exit is refused. It also ends a restored operation with no
attempt recorded, and the server then takes that machine on by itself, unless `recovery status` gives another reason. A queued publication that changes a machine's
assignment fails with `409 recovery-mode-active` while that machine's scope is not released.
Release that scope before this restart, as s7 does with the worker, or submit the publication again
after the release.

```sh
bin/bronzeward serve -config bronzeward.yaml     # fixture: fixtures/bin/inject kill B-recovery, then inject start B
```

### 6. By hand: a machine that stays closed

Account for it, mark it and release it, for each machine that `recovery status` shows as `by hand`.
One held by a restored open operation reads `by hand` too, but after the normal restart the server
goes on by itself once that operation has ended: take this step for it if you do not want to wait,
if the operation stays `unresolved`, or if the status then gives another reason.
Each machine goes `pre-restore-unaccounted`, then `unresolved` or `blocked`, then `ready`, then
`released`. `GET /recovery` shows every scope's state. Start from the state it is in: a machine the
server already accounted is `blocked` or `ready`, takes no second accounting (`409`) and goes on at
item 2.

1. **Account.** With the same two-observation rule as above, the first read after the stop plus the
   maximum transport deadline, and a recovery read a settle floor later. One decision can cover
   several machines.

   ```sh
   call POST /recovery/accountings "$recovery" "$(jq -nc --arg m "$machine_w" --arg s "$start" --arg e "$end" \
     '{scopes: [{machine: $m, start: $s, end: $e}], facts: {}}')" recovery-accounting-scopes | jq .scopes
   ```

   `bronzewardctl recovery scope-account <machine> --start <observation> --end <observation>`
   records the decision for one machine. It shows the time the restore stopped, the settle floor and
   the maximum transport deadline. It also shows the risk: the decision is your judgment, a request
   sent before the restore can already have landed, and a late request can overwrite work after the
   release. The command then asks `Record accounting for machine <name> (cluster <cluster>)? [y/N]`
   and sends the decision only when you answer `y` or `yes`. Run it again for each further machine.

   In the web interface the console's row of a `pre-restore-unaccounted` scope holds the same
   form as the attempt's: the machine by name, the floor and the deadline, the two choices of
   observations with the reason an observation is off, the explanation where the version moved,
   the sentence that says what the decision records, and one "Record accounting" press. Nothing is
   typed back. The answer names the state the scope is now in and the next step.

   A scope a restored operation still holds is `unresolved`; otherwise `blocked` until marked. A
   restored operation with no attempt is then cancelled by the server, sending nothing. One with an
   attempt is classified by the normal instance's executor from an observation after the
   accounting: `completed`, `failed`, or `unresolved` until you resolve it. It is never retried.
2. **Check dependencies.** A mark checks only the machine, its Desired artifact and Talos access;
   the rest is yours ([execution and recovery §7.3](../spec/execution-recovery.md#73-procedure) step 3). Check
   that every provider reference releases need is still retained, that the backups were paired
   (OpenBao no earlier than the database), and that the decryption and credentials each scope needs
   work under the recovery identities, which must not be able to create a Transit key. Stop and
   name what is missing. After the normal restart, list what the monitor does not hold retained:

   ```sh
   items /dependencies "$viewer" | jq -c 'select(.class != "retained" or .stale) | {id, provider, object, class, reason, stale}'
   ```

3. **Mark.** The server observes the machine. `ready` with `missing: []` means it can be
   released. `blocked` names what is missing, such as an observation of an unreachable node.

   ```sh
   call POST /recovery/scopes/$machine_w/marks "$recovery" '{"facts": {}}' recovery-mark-worker | jq '{state, missing}'
   ```

   If the node's configuration digest is not what the restored Applied explains, the mark opens a
   drift record, even when it matches a restored release's artifact. Handle it once the scope is
   released, as in [S5](walkthrough.md#s5-drift-adopted-or-reverted).

   `bronzewardctl recovery mark <machine> [--fact name=value]` sends the same request. The state
   is the server's, not yours. The output shows each item of `missing` with its meaning:

   | Item | Meaning |
   | --- | --- |
   | `observation` | The restoration observation does not support the scope. It read no identity, it does not follow the accounting, an operation changed after it, or it used another access version. |
   | `identity` | The identity that the node showed is not the one the machine record binds, or a later observation showed another. |
   | `access` | The cluster's Talos access failed the dependency check. |
   | `artifact` | The Desired release's artifact could not be decrypted for the machine. A newly published release replaces a lost key version. |

   Mark the scope again after you fix what is missing. A scope that is still
   `pre-restore-unaccounted` is refused, and the command names `recovery scope-account` as the next
   step.
4. **Release.** Only a `ready` scope whose dependencies you checked; anything else is `409 conflict`.

   ```sh
   call POST /recovery/scopes/$machine_w/releases "$recovery" '{"facts": {}}' recovery-release-worker | jq .state
   ```

   `bronzewardctl recovery release <machine> [--fact name=value]` sends the same request. A release
   is not an approval. It approves no plan and sends nothing to the node. A plan still needs its own
   approval. The server refuses a scope that is not `ready` with `409 conflict`, and also one whose
   Desired release moved after the mark. The command names `recovery mark` as the next step in both
   cases. Neither command asks for a typed answer.

   The client has no retry, no "mark successful" and no batch form. Any other verb under
   `recovery` is unknown, and a second machine argument is a usage error.

### 7. Exit by hand

The server ends recovery mode by itself, also after you released the last machine yourself. It does
not where there is no machine at all, or where the person who entered was revoked or listed in
`auth.deniedSubjects`. The command below is for those two cases. In the second one, `$recovery`
is refused: use the token of another `admin`.

```sh
call POST /recovery/exits "$recovery" '{"facts": {}}' recovery-exit-first | jq .scopes
```

`bronzewardctl recovery exit` does the same and, when it is refused, names the first scope not
released. The exit is refused with `409 conflict` while any scope is unreleased. Restored operations are never
retried. An approval recorded before the entry is refused at commitment (`the approval is of an
earlier epoch`): plan and approve again.

## The web console

The web interface has a **Recovery** page at `/recovery`. A person with the `admin` role
sees it in the navigation. Every other role sees it while recovery mode is on, and its controls are
off with the reason `Needs admin`.

The page shows the epoch, the mode, the entry, the exit and the start mode. It lists each scope with
its state, its next step and its decision controls, and it reads the state again every 5 seconds.

These actions are on the web:

- **Mark** is on the row of a scope in `blocked`, `unresolved` or `ready`. One press reads the
  machine and records what the evidence supports, as `recovery mark` does. The answer stays in the
  row: the state it set, each item of `missing` with its meaning, and the next step.
- **Release** is on the row of a `ready` scope. One press releases that scope only. The answer says
  that a release is not an approval. A scope that is not `ready`, or whose Desired release moved
  after the mark, is refused with the server's reason and the next step. No control acts on more
  than one machine.
- **Take over** and **Resolve as cancelled** are on the operation's own recovery page,
  `/recovery/operations/<operation>`. The operation's page links to it with **Open in Recovery**
  while the operation is `unresolved`. Each takes a reason, which is the record, and one press.
  Take over sends the highest generation the operation's events and attempts show, as the command
  does, and the server refuses a generation that is not current. Take over is off, with its reason,
  for an operation the server would refuse (not an apply-config, or not committed, sending,
  verifying or unresolved), and while the events are still being read. If the events cannot be
  read, Take over stays on, uses the attempts alone and says so. Resolve as cancelled is off with
  its reason where an attempt is recorded, and says that it records no remote outcome. Neither
  sends anything to the node.

- **Enter recovery** is on the page the web interface shows when the server was started for
  recovery and has no entry yet. It takes one to three restored backups, the time the restore
  stopped writes, and a reason. It lists what entering does, then sends on one press. If the answer is lost, the
  page repeats the entry with the same key. After a reload the page cannot repeat it. Read
  `GET /recovery` to see if the entry was recorded.
- **Exit recovery** stays off until every scope is released. The state `ready` is not released.
- **Revoke identity** takes an identity you choose by name (a person with subject and issuer, a
  service identity with its responsible person), or the issuer and subject of a person with no
  record, and a reason. Reading alone gives a person no record. It sends only after one press,
  under a line that names the chosen identity, or the subject and its issuer as you entered them. A
  revocation is permanent. It adds no `auth.deniedSubjects`
  entry and it issues no token again.

These steps stay outside the browser: the restores, the `auth.deniedSubjects` edit, the restarts and
the token rotation. The page links to them.
