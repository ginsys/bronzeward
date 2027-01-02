# Persistence and API contract

This document specifies how the first milestone stores its records, commits
publications, and exposes an authenticated API, as required by
[Specify persistence and API contracts](https://github.com/ginsys/bronzeward/issues/18).
It refines the [current design](../design/Talos_Configuration_and_Machine_Management_Design.md)
§§7.2, 7.4, 7.7, 7.8, 11, 13.7 and 14.6 for the PoC profile: one PostgreSQL
server as the application database and one OpenBao node with KV v2 and Transit
as the provider
([design §7.7](../design/Talos_Configuration_and_Machine_Management_Design.md#77-poc-deployment-profile)).
Each section names the design text it refines. It is a PoC contract, not
evidence that any mechanism here has been built or measured beyond what the
cited rows show.

The evidence it rests on, abbreviated below:

| Short name | Report |
| --- | --- |
| DB | [Database semantics](../design/research/20260924-database-semantics.md) |
| DS | [Approval and dispatch safety](../design/research/20260925-dispatch-safety.md) |
| KL | [Key loss and restoration](../design/research/20260924-key-loss-restoration.md) |
| RC | [Retention and metadata classification](../design/research/20260924-retention-metadata-classification.md) |
| PC | [Provider capability comparison](../design/research/20260924-provider-capability-comparison.md) |
| E1 | [Secret ingress: extraction before persistence](../design/research/20260922-secret-ingress-extraction-before-persistence.md) |
| FR | [Feasibility evidence review](../design/research/20260925-feasibility-evidence-review.md) |

The database evidence holds for PostgreSQL 17.11 at its default isolation, one
server, synthetic load, one capture, and logical `pg_dump` snapshots only
([DB §7](../design/research/20260924-database-semantics.md#7-limits)).
Dispatch safety ran on PostgreSQL only, for one operation and mode
([DS §7](../design/research/20260925-dispatch-safety.md#7-limits)). No
investigation tested application authentication, authorization or the
operation timeline, and none tested a restore epoch
([FR §9](../design/research/20260925-feasibility-evidence-review.md#9-gaps)
items 4 and 5). §16 lists what this contract therefore claims only as
design.

Two sibling contracts share its boundaries: the
[secret ingress and compilation contract](compilation.md) (abbreviated
"compilation" below) and the
[execution and recovery contract](execution-recovery.md) ("execution and
recovery"). Both are cited by section topic and number.

Where neither the design nor the evidence decides a question, this contract
takes the most conservative option and marks it in place as
**(choice §17.n)**; §17 lists each with its alternative for owner review.
Claims resting on inference rather than a measured row say so in place.

## 1. Scope and interfaces

Design: [§7.2](../design/Talos_Configuration_and_Machine_Management_Design.md#72-relational-revision-model-and-backend-contract),
[§11](../design/Talos_Configuration_and_Machine_Management_Design.md#11-northbound-web-api),
[§13.7](../design/Talos_Configuration_and_Machine_Management_Design.md#137-poc-identity-and-approval-policy).

In scope: identifiers; entities and which records are mutable or immutable;
revisions and optimistic concurrency; transaction boundaries; the publication
protocol with provider failure and orphans; idempotency; the asynchronous
operation handle; API resources, requests, responses and errors;
authentication and per-endpoint authorization, with the acting identity, role
and self-approval mark recorded with every act; migrations; restored state; and
the recovery epoch as a persistence mechanism.

Out of scope, owned elsewhere:

- plan binding, the dispatch commitment, the operation state machine, retry
  and stop rules, drift, the post-restore recovery procedure and timeline
  semantics: execution and recovery. This contract gives those facts a storage
  shape and API routes, and states in §1.2 what it needs from them;
- ingestion, staging claims, keyed digests, composition and the release
  content handed to persistence: compilation §2–§11;
- operating, backing up and restoring the database and OpenBao: the operator
  ([design §7.7](../design/Talos_Configuration_and_Machine_Management_Design.md#77-poc-deployment-profile)
  duties 1–6; [§14.2](../design/Talos_Configuration_and_Machine_Management_Design.md#142-operator-owned-database-and-vault-services));
- the adoption workflow ([ginsys/bronzeward#22](https://github.com/ginsys/bronzeward/issues/22)
  for the import, [ginsys/bronzeward#25](https://github.com/ginsys/bronzeward/issues/25) for the
  adoption) and the edit and publication user flow
  ([ginsys/bronzeward#23](https://github.com/ginsys/bronzeward/issues/23)).

Bronzeward owns the schema, migrations and connection and transaction behavior
(design §7.2). The API process runs as the normal API component identity of
compilation §1: it holds no secret value and no plaintext input.

### 1.1 What this contract takes from compilation

- The draft transaction (compilation §3.4): the draft, its reference rows and
  the claim's `released` state in one transaction. §5 adds the idempotency and
  act records to it.
- The publication hand-off unit (compilation §11): release metadata, and per
  machine the artifact ciphertext and digest, redacted review data, provenance
  and both dependency records with the encryption dependency. §6 commits it.
- The import base as a per-machine source revision (compilation §6), with the
  baseline ciphertext and its keyed digest (compilation §2.3 step 8).
- Keyed digests under a provider-held key (compilation §4.1), which §7 uses to
  fingerprint request bodies that can hold secrets.
- Staging claims with owner generation, server-clock lease and absolute expiry,
  abandoned at recovery-mode entry (compilation §3.2–§3.5).

It needs from compilation, as cross-contract points:

1. The component of a generation path "that the database does not issue"
   (compilation §2.3 step 6) is the ingestion's claim identifier followed by a
   random value identifier (§6.4) **(choice §17.8)**.
2. The hand-off unit carries, per machine, the plaintext configuration digest
   (execution and recovery's configuration digest function, over the artifact's
   plaintext), not only the ciphertext's digest, so that the release records a
   digest stable across a second encryption (§6.2). The import base carries the
   baseline's unkeyed configuration digest next to its keyed digest.
   Compilation §2.3 step 8 and §11 hand both over (compilation choice §16.26).

### 1.2 What this contract needs from execution and recovery

1. Every fence the commitment and attempt transactions compare includes the
   current recovery epoch's identity (§12.1), read with the installation state
   row `FOR SHARE`.
2. The commitment and attempt transactions read the machine's assignment head
   `FOR SHARE`, so that a publication changing that assignment (§6.2) and a
   commitment serialize: the rule "any transaction that changes a machine's
   assignment must check that machine's coordination scope" in the
   dispatch commitment section of execution and recovery.
3. Comparison 1 of the commitment and of every attempt transaction reads the
   approval row and the approving principal's row `FOR SHARE`, so that an
   approval revocation (which locks the approval row `FOR UPDATE`) and an
   identity revocation (which locks the principal row `FOR UPDATE`) wait for it
   or precede it (T5; DS row 003).
4. Recovery-mode entry is the `admin` API act of §12.2, run as one
   transaction (T9) that also performs §12.2's persistence effects, after the
   service was started with the recovery-start flag **(choice §17.26)**.
5. The post-restore procedure re-records identity revocations made after the
   backup was taken. Automation tokens, grants and standing rules are as the
   backup had them, so a later revocation is undone, and `deniedSubjects` is
   what refuses the subject (§10.6, §12.3).
   The tool reissues no token to a service identity that `deniedSubjects`
   lists, so a reissue before the re-recording cannot revive a revoked one,
   and creates no identity under a name it lists, so one the restore removed
   is not admitted again under its name (§10.2, §10.4).
6. The operation of a plan is created by the dispatch commitment, not with the
   plan (§8.1) **(choice §17.11)**; comparison 0 ("no operation exists for this
   plan yet") is the unique index of §7.3.
7. The adoption record is the commitment of a plan with `operation: adopt`
   (§9.2), taken under the machine-scope lock like any commitment
   **(choice §17.15)**.
8. Its statement that a restore makes the next release reuse an erased
   release's identifier is dropped: identifiers here are never reissued (§2).
   Its rule that nothing is matched across a restore by identifier stays, as
   defence in depth.
9. The self-approval reasons agree with §10.5: a token's responsible human is
   also marked when the token created the plan, and "self-approval
   undetermined" never arises, because every automation identity names a
   responsible human **(choice §17.18)**.
10. The recovery epoch is a never-reissued random identity compared by
    equality (§12.1), replacing the counter incremented at entry that its
    earlier text required.

## 2. Identifiers

Design: [§4.4](../design/Talos_Configuration_and_Machine_Management_Design.md#44-identity-layers),
[§7.7](../design/Talos_Configuration_and_Machine_Management_Design.md#77-poc-deployment-profile).

A restore rewinds identifiers: after restoring a `pg_dump`, the next release
received the id of a release issued after the snapshot, with different content
([DB §4.7](../design/research/20260924-database-semantics.md#47-s7-restored-state),
row 027). Anything outside the database that held the old id (a client, a
log, a provider path) would then name a different record.

Every identifier that leaves the database is therefore generated by the
application, not by a database sequence **(choice §17.1)**:

```text
<prefix>_<26 characters>     128 bits from a cryptographic random source,
                             RFC 4648 base32, lower case, no padding

rel_fgqvcvz3ck7h7234ljgdbzsj6m
```

| Prefix | Entity | Prefix | Entity |
| --- | --- | --- | --- |
| `cl` | cluster | `pln` | plan |
| `mch` | machine (design §4.4 manager machine ID) | `apr` | approval |
| `frg`, `frv` | fragment, fragment revision | `op` | operation |
| `prf`, `prv` | profile, profile revision | `att` | attempt |
| `asg`, `asr` | assignment, assignment revision | `obs` | observation |
| `ibr` | import base revision | `idn` | principal (human or service identity) |
| `drf` | draft | `tok` | automation token |
| `rel` | release | `ing` | ingestion claim |
| `dep` | monitored dependency ([dependency monitor §2](dependency-monitor.md#2-what-is-monitored)) | `dal` | dependency alert |
| `ep` | recovery epoch | `act` | act record |
| `req` | API request | `rul` | standing approval rule (§10.3.3) |
| `grt` | stored grant (§10.6) | `cdl` | cluster deletion (§3.6) |
| `chg` | change that waits (§3.7) | `own` | own text of a version (§11) |

A collision is not checked for beyond the primary-key constraint, which refuses
it. The manager machine ID of design §4.4, a "stable UUID allocated by this
platform", is the `mch` identifier: stable and platform-allocated, with 128
random bits in this text form rather than in RFC 9562's UUID layout
**(choice §17.1)**.

Internal `bigint` sequence keys may exist for joins and ordering, but never
appear in an API payload, a URL, a cursor, a provider path or a log line. A
restore can reissue them; they are compared only inside one database state.

Revision numbers (§4) are counters and do rewind with a restore. A request
presents one as a precondition only inside a strong ETag, beside a random
token (§4.1); a response body may report one for reading, which no request
sends back **(choice §17.35)**.

## 3. Entities and records

Design: [§7.2](../design/Talos_Configuration_and_Machine_Management_Design.md#72-relational-revision-model-and-backend-contract),
[§11.2](../design/Talos_Configuration_and_Machine_Management_Design.md#112-api-resource-boundaries),
[§6.2](../design/Talos_Configuration_and_Machine_Management_Design.md#62-fragments-profiles-and-assignments).

A record is **immutable** (insert-only) or **mutable** (updated in place under a
revision, a fence or a row lock, §4). No record of either kind is deleted in the PoC: design
§7.8 item 1 derives that no release, artifact, source revision or dependency
record is deleted without a reference graph, and this contract extends that to
every table **(choice §17.9)**, with two exceptions: an adoption removal or
detachment deletes the library entry of an open draft that introduced an
adoption the cluster has no row for (§3.1.1, "One slot per name"), and the
deletion of a cluster deletes its records together (§3.6).
The only
in-place clearing is compilation's: a claim's payload is set to `NULL` on
release or abandonment.

Immutable tables carry a trigger that refuses `UPDATE` and `DELETE`, with a test
that the trigger fires **(choice §17.3)**. A source or import base revision's
rows (a fragment or import base revision's reference rows, a profile revision's
pins, an assignment revision's selections) are written in the transaction that
writes the revision, and a
trigger refuses a row for a revision already committed, so a revision's
content cannot grow after it is read. Each revision records its writer, the
full transaction ID set by the database on insert; a row whose revision has
another writer is refused, and one whose revision this transaction cannot see
is refused as a missing reference when it is inserted, not at the end of the
statement.

| Entity | Kind | Holds | Owner of semantics |
| --- | --- | --- | --- |
| Cluster | mutable, revisioned | name, endpoint, Talos cluster ID (unique, §7.3), contract, status, whether a later release saved it (§11.1) | this contract |
| WaitingChangeReference | mutable | the secret references of a waiting change's text; written by no route yet (§11.1) | this contract |
| OwnTextReference, ReleaseOwnText | immutable | the secret references of a version's own text, and the own texts a release was compiled from; written by no route yet (§11.1) | this contract |
| Machine | mutable, revisioned | `mch` id, identity key: its SMBIOS UUID or, for a machine that reports none, its Talos node ID, fixed at inventory (unique, §7.3), hardware evidence, cluster membership, an optional name, unique within the cluster (§3.5), Talos endpoint (§3.3), platform mode: `metal`, `container` or `cloud`, required at inventory with no default and fixed there, the mode its configuration validates in and its release machines record (compilation §6 step 8; choice §17.32), current freeze and recovery scope state (projected from their facts), machine revision counter (§5, T7) | this contract; freeze and scope state are execution and recovery's |
| MachineEndpointChange | immutable | a machine's previous Talos endpoint and new one, who changed it, role, epoch, time (§3.3) | this contract |
| FirstKeyAct | immutable | a cluster's first-key supply or replacement: the cluster, the kind, whether it replaced a key, the CA certificate's fingerprint, the CA key's version identity (path, version, `created_time`), who, role, epoch, time; never a value (§3.4) | this contract |
| Fragment | mutable head | name, layer, scope (a cluster or the library, §3.1), pointer to the head revision; a library head is the newest shared revision and reaches no cluster by itself | this contract |
| FragmentRevision | immutable | sanitized YAML text, canonical parsed form, declarations, reference rows, author, number (§3.1) | compilation §2, §5 |
| Profile / ProfileRevision | mutable head / immutable | ordered fragment revision ids; for a revision, its number (§3.1) | this contract |
| Assignment / AssignmentRevision | mutable head / immutable | per machine: selected profiles and fragments per layer; for a revision, its number (§3.1) | this contract |
| Adoption | mutable, head-like | one per cluster, kind (`fragment` or `profile`) and library name: the library revision the cluster compiles, an adoption counter and token (§4.1); advanced only in the publication commit of that cluster's release (§3.1, choice §17.28); a removal sets the revision to none and advances the counter, never deleting the row | this contract |
| ImportBaseRevision | immutable | a machine's sanitized imported document with references and the embedded documents the import identified (publication rebuilds the base with them, §6.1), baseline ciphertext, its keyed digest and its configuration digest, and where step 2a removed a `HostnameConfig` or a legacy hostname key, the machine name it compared and whether that document was exactly the fill's own (a removed key never is) | compilation §2.3, §6 |
| ImportCopyHide | immutable, at most one per import base revision | the hidden revision, the reason, who, role, act, epoch, time; never a value | §3.2.1 |
| Draft | mutable, revisioned | change set: entries and their base head revisions | this contract |
| Release, ReleaseMachine | immutable | the compilation §11 unit, with each machine's configuration digest (§1.1) and the name of the Transit key its artifact was encrypted under; the release covers one cluster and a set of its machines | compilation §11; this contract |
| Dependency record | immutable | effective and reproduction dependencies, encryption dependency with the key identity: the machine's key at its ciphertext's key version. Each effective dependency has a reproduction dependency of its machine at the same version and creation time, whose source is in the machine's composition and declares it at that version and generation (the `talos-ca-key` reference declares neither, compilation §5.1); indexed by its DependencyStatus identity (dependency monitor §6.1) | compilation §9 |
| DependencyStatus | mutable | last classification per provider object version and creation time, and when first seen `retained` | design §7.6, §7.8; [dependency monitor §5](dependency-monitor.md#5-state) |
| DependencyAlert | immutable | every alert the dependency monitor raises | [dependency monitor §6.2](dependency-monitor.md#62-alert-kinds) |
| DependencyMonitor | mutable singleton | the monitor's progress, last completed pass, last stall alert and last logged alert | [dependency monitor §5.1](dependency-monitor.md#51-records) |
| Staging claim | mutable, fenced | state, owner, owner generation, lease, expiry, payload, and an encrypted claim's review: `pending` or `continued`, none when not requested (compilation §3.6), and, once continued, the principal that continued it (choice §17.41); an import's source, `document` or `machine`, none for a draft update (choice §17.41); for a draft entry route, the principal and idempotency key (§7.2) | compilation §3 |
| MachineState | mutable, revisioned | Desired, Applied (with source), baseline revision; the next drift time, whose writing advances no revision of it (§5.1) | execution and recovery (Desired, Applied and Observed) |
| Instance registration | mutable | a serving process's owner identity, its lease and when its registration expires; never deleted (§5.1) | execution and recovery §3.4; this contract |
| Observation | immutable | purpose, read-start basis, machine revision, identity, assignment evidence, running version, configuration digest, health, or what could not be read | execution and recovery §4.1 |
| Plan | immutable | the binding, creator and role | execution and recovery (plan binding) |
| PlanState | mutable, revisioned | the plan's state (§8.1) with its reason, and its operation once committed | execution and recovery §2; §8.1 |
| Approval | immutable | plan (its identifier: the plan is immutable, §4.1), epoch, self-approval mark, and either the approver, role and act of a person's approval or the rule and its author of an approval by rule | execution and recovery; §10.3.3; §10.5 |
| Approval revocation, identity revocation, plan cancellation | immutable | what it names, who, role, when, epoch, reason | §10.4; execution and recovery |
| Approval rule | immutable | cluster, operation, approved revisions, every worker or named machines, expiry, reason, author, role, epoch, time, writing act; plan creation approves a plan that fits it | §10.3.3 |
| Approval rule end | immutable, at most one per rule | cause (`revocation`, `author-role-lost`, or `author-grant-revoked` with the revoked grant), time, epoch; for a revocation who, role, reason and act | §10.3.3, §10.6 |
| Operation | mutable projection, fenced | kind, state, owner, owner generation, owner epoch, lease; for `publish` and `ingest`, the last event number | §8; execution and recovery for `apply-config` and `adopt` |
| TimelineEvent | immutable | append-only entries of a machine scope (plans, operations and machine-scope facts) with the machine revision, or of a `publish` or `ingest` operation with its event number (§5, T7) | execution and recovery §4.1 |
| Attempt, Response, Accounting decision | immutable | an attempt with its owner token, route and deadlines; its response class and redacted text; an accounting's basis, decider and role | execution and recovery §3, §5 |
| Drift record | mutable projection | machine, observed digest, open or closed with the resolution that closed it; opening and closing are timeline entries | execution and recovery §6 |
| Adoption record | immutable | the adopt plan and its `completed` operation, the adopted release, the baseline digest compared, the observation relied on | execution and recovery §6.3 |
| Scope state mark, scope release, freeze, unfreeze | immutable | per machine, with epoch, identity and role | execution and recovery §6, §7 |
| Principal | mutable | human (`iss`, `sub`) or service identity (its name and responsible human); creation time; revoked flag | §10 |
| AutomationToken | mutable | token id, SHA-256 of the secret, roles, owner, expiry, epoch, revoked time | §10.2 |
| RoleGrant, RoleGrantEnd | immutable | a human's stored role and its scope; at most one end per grant | §10.6 |
| ClusterDeletion | immutable | what a deleted cluster was and who deleted it | §3.6 |
| Act | immutable | every mutating act: principal, role, action, subject, epoch, time | §10.5 |
| IdempotencyRecord | immutable | key, fingerprint, stored response | §7 |
| InstallationState, RecoveryEpoch | mutable singleton / immutable | current epoch, recovery mode; each entry with its restored backups; `lapsed_epoch`, the epochs whose grants, tokens and rules an earlier version ended (§10.6) | §12 |
| SchemaFloor | mutable singleton | the lowest program schema version the database admits | §11 |
| schema_migrations | immutable | applied migrations | §11 |

### 3.1 Sources, drafts and heads

A fragment, profile or assignment has one **head**: a mutable pointer to its
current published revision, with a head revision counter and token (§4.1).
Heads advance in the publication commit (§6.2), and a library fragment's also in
a library save (§3.1.3). Every edit, published or
not, is stored as an immutable revision first; design §7.2's "mutable drafts
remain distinct from releases" is met by the draft being the only mutable
record of unpublished work.

**Decided, not built** ([§3.8](#38-versions)): from step 4 no
draft is published and no assignment selects; versions replace both.

A head is created by the publication that first introduces its name. There is
one head per kind, name and scope (a cluster or the library; an assignment's
machine), backed by a unique index. A removal does not delete the head (§3): it
sets the head's revision pointer to none and advances its head revision, so the
releases that used it still name it, a later draft can introduce it again from
that head revision, and compilation treats it as absent.

**A revision's number.** Each fragment, profile and assignment revision has a
`number`, so that a person can say "network, revision 3" and tell which of two
revisions is newer; the identifier, random, tells neither. The database assigns it
as the revision is stored, from 1, within a series: the revisions of one fragment
or profile name in one cluster, those of one name in the library (a shared
revision has a series of its own), or those of one machine's assignment. It counts
every revision the series stores, published or not, so a series has no gap, and it
grows in the order the revisions committed: two transactions that store one
series take their numbers one after the other, the second after the first has
committed (§5 rule 5). It never changes and is never reused. A removal stores no
revision and no head or revision is deleted (§3; a cluster's deletion, §3.6,
takes a whole series with it), so a name that a removal ended
and a draft introduces again continues its series. A detachment's copy (§3.1.1) is a new
revision of the cluster's series, so it takes the cluster name's next number and
shows nothing of the shared revision's. The number is not the head's
`headRevision`, which counts the publications that moved the head: a name saved
twice since its last publication has a revision numbered two higher, and
`headRevision` has not moved. Like a head counter (§4.1), it is for reading and
no request names it: what a request names is the identifier, and a restore can
reissue a number. The revision answers carry it as `number` (API revision 31, §9.1).
A body that names a revision by its identifier carries the revision's number too, where a
client lists such bodies and would otherwise read each revision one by one (API revision 33): a
head as `revisionNumber`, a release's source and a draft's source entry as `number`, each `null`
where `revision` is. An adoption row, an impact row and a profile's pin do not carry one, and a
client that needs it reads that revision. A head's revisions are listed in the order of their
numbers, oldest first.

A **draft** belongs to one cluster. It holds entries, each naming a head (or a
new fragment, profile or assignment, whose base is "absent"), the proposed
revision (or removal) and the head revision the author edited from, its
**base**. A draft update is compilation's draft transaction: it inserts the new
immutable revision and its reference rows, sets the entry, and advances the
draft's revision (§5, T1). A draft ends `published` (by §6.2) or `discarded`;
neither state accepts further edits. While a `publish` operation for the draft
is `queued` or `running`, the draft accepts neither an update nor a discard:
both answer `409 conflict` naming the operation, so the revision the operation
is bound to cannot move under it. Once the operation fails, the draft accepts
edits again.

**The revision the author read (`baseRevision`, choice §17.78).** A base taken
from a head says what the draft was edited from only if the author had read that
head's revision. So a draft write that takes a base from a head names it: the
member `baseRevision` of a `PUT` body, or the query `baseRevision` of a
`DELETE` (§9.3), is the identifier of the revision the author read as the head's
(`frv`, `prv` or `asr`). The write takes a base when it is the draft's first of
that fragment, profile or assignment, a removal included, and, for a shared
fragment or profile, on every write (§3.1.1). It is accepted only when
`baseRevision` equals the head's current revision, and **absent means the author
read none**: right where there is no head or the head's revision was removed,
and nowhere else. Anything else is `409 conflict` with `rule: stale-base`,
naming the `draft`, the `name` or `machine`, and the `head` where there is one.
The answer gives no revision identifier of the head's: a client reads the
revision together with its content, and writes from what it read. The
comparison and the recorded base come from one read of the head, so a
publication between them cannot part them. A client that sends no
`baseRevision` can still introduce a name, and can no longer write over a
published one. A later write of an existing cluster or assignment entry takes
no base, so its `baseRevision` is not compared: the entry keeps the base it was
first written over, and publication compares that (§4.2). A detachment's copy
is the server's own read and names nothing. Without this rule a first save
written from an older reading takes the newer head as its base, and its
publication replaces the revision published in between with no report
([ginsys/bronzeward#1366](https://github.com/ginsys/bronzeward/issues/1366)).
The server checks what the client names; it cannot check that anyone looked.

A profile revision pins fragment **revisions**; an assignment revision selects
profiles and fragments by **name**, per layer, and the publication that
compiles it uses each named head's revision, which T3 holds unchanged
(§6.2). A fragment carries one of six layers, in composition order `global`,
`site`, `cluster`, `role`, `workload`, `override`: design §6.2's seven minus
machine-intrinsic, which is the import base (compilation §6). The draft's own
entry for a name decides over its head, since publication replaces the head
with it: a pin must be the revision this draft proposes for its fragment or,
with no entry for that fragment, the fragment's head revision; a selected name
must be proposed by this draft or, with no entry for it, have a head with a
revision; a name this draft removes can be neither pinned nor selected; and a
fragment selected under a layer must carry that layer. Otherwise the update is
refused `422 validation-failed`, naming the body path (compilation §7, stage
1). A fragment's name keeps its layer: once its head exists, a removed one
included, an update in another layer is refused the same way, naming `layer`.
Publication checks the same again. For a library name, "head" in these
rules is the cluster's view of it, and a pin or selection of it is checked at
publication only, over the whole draft, because the view depends on the
adoption entry and the entries that pin or select the name can be staged in
either order (§3.1.1). An assignment may select nothing (0 to
256 names in all): its revision then has no selection rows, the machine's
configuration is its import base plus the hostname fill that [compilation](compilation.md), "Which
hostname wins", defines, the same configuration as with no
assignment, and the release holds the revision so a plan can bind it **(choice
§17.47)**. A removal of a name the draft
introduces, with no head, leaves an entry whose base is absent and whose
publication creates nothing; a removal of a name with neither a head (one a
publication removed counts) nor an entry is `404`. A fragment or profile has
cluster scope (it names its draft's cluster) or library scope, which §3.1.1
defines **(choice §17.31)**.

A draft and its release cover one cluster, whatever the scope of the sources it
changes. A change to a library fragment or profile creates a new revision and
reaches no cluster by itself: each cluster adopts it in a draft of its own and
its approver sees it in the plan's redacted whole-configuration diff
(execution and recovery, plan binding) **(choice §17.28)**.

**Decided, not built** (owner, 29 and 30 November 2026,
[role rework](https://github.com/ginsys/bronzeward/issues/1312)): one approval
act may name plans of several clusters. It names the exact plans shown and
records one approval per plan (30 November 2026, 09:28 CET, typed "A"). A
draft and a release still cover one cluster and a plan one machine, each cluster
keeps its own publication, and a plan made later is not covered. It reverses one
part of "one apply, one cluster" (choice §17.28): that no confirmation spans
clusters. The reasons and the options not chosen are in
[design §12.7](../design/Talos_Configuration_and_Machine_Management_Design.md#127-application-approval-and-dispatch-boundary).
The server does none of this: this contract describes what it does today.

### 3.1.1 Shared fragments and profiles (the library scope)

A **library** fragment or profile is shared by the clusters that adopt it. Its
head is created and advanced by a publication like any head (§3.1), or by a
save, and is the newest revision written to that name. It is not any cluster's configuration.
A save with no draft and no cluster is in §3.1.3.

**The cluster's view.** A cluster compiles a library name only through its
**adoption** (§3): the library revision that cluster has taken, per kind and
name. The cluster's view of a name is its own cluster-scope head, else its
adoption, else none. Every rule of §3.1 and every step of publication that
reads "the head revision" of a name for a cluster reads the cluster's view
instead: the pin and selection checks (at publication only, for a library
name), the compilation snapshot (§6.1) and T3's check of unchanged heads
(§6.2); T1 takes no lock on a library name's view. A library head that moves
moves no adoption, so a release of cluster B made after cluster A published a
library change compiles the revision B already adopted, and B's plan diff holds
nothing of that change.

**The Talos version of a shared fragment** (API revision 47). A library fragment revision
carries a `contract`, the Talos contract it is made for, written as a cluster's contract is (`v1.14`).
It belongs to the revision, which is immutable, and a cluster's own revision has none: its cluster
decides. A write of a library fragment must name `contract` with the name's first revision, and it
must be one this server renders (`422 validation-failed`, `path: contract`, `rule: library-contract`
otherwise). A later revision of the name names the same contract or leaves it out and keeps it: another
one is `422` with `rule: library-contract-fixed`, and a fragment for another version is another
name. A write at cluster scope that names a `contract` string is `422` with `rule: cluster-contract`; a `contract` that is no string, `null` included, is a malformed member and `400 invalid-request` at either scope. A
library fragment is adopted by a cluster of any contract: nothing in an adoption, a draft or a
publication compares the two, and the compilation of the cluster's release is the check that a
document fits. A client shows "made for Talos X, this cluster is on Y" where they differ. A library
profile carries no contract.

**Two draft entries** (routes in §9.2), each valid in any open draft:

- a **library entry**: a fragment or profile with `scope: library`, proposing a
  revision or a removal from the head revision the author edited. At publication
  the library head advances (a stale base is the first form of §4.2), and the
  adoption of the draft's cluster is set to the revision written: the author's
  cluster adopts what it publishes, and sees it in its own plan diff. A removal
  writes no revision and leaves every adoption as it is. One slot holds it and the adoption entries of that name ("One slot per name", below);
- an **adoption entry**: a kind, a library name and a revision, which may be any
  existing revision of that name, an older one included. At publication the
  draft's cluster's adoption is set to it. A **removal** of an adoption stops
  the cluster using the name (below). The row stays, as a head does (§3.1): a
  removal sets its revision to none and advances its counter, so a counter is
  never reused and a later adoption continues it. The cluster's view of a row
  with no revision is none.

Like any entry, each records its bases when it is written, and no request
carries a bare counter (§4.1): the draft's `If-Match` is the request's only
precondition. **The table below is the one statement** of what each entry
records, locks and compares at publication, and of each refusal; every other
mention of these checks (§4.2, T1, T3, the commit SQL, the routes) points here.
The `422` rules listed before the table apply to every row that writes the entry
they name, at publication and, for an update-time rule, when the entry is
written; a cell lists them where it adds one or a reader of the row would
otherwise skip it.

Only the draft's own cluster is ever moved: no cluster changes without its own
adoption. A library entry, a write or a removal, needs `author`
installation-wide, in whichever cluster's draft it is written, and an adoption
entry needs `author` on the draft's cluster (§10.6, "The library").

**One slot per name.** A draft holds one entry per kind and name among the
library entries (an edit or a removal), the adoption entries, the adoption
removals and the detachments. The one written second replaces the first, as a
repeated entry of one kind already does, records its own bases and meets its own
refusals; a refused entry replaces nothing. A later entry replaces the earlier
one; one case, below, drops it instead. A replaced library edit leaves its
immutable revision unpublished, as every replaced edit does. The later entry
is validated against the published state and the copy only, by the table below, which is the one place that gives
each entry's outcome. The states it reads: the cluster's adoption row as
published (it holds a revision, or none: never adopted, removed, or only
introduced by an entry of this draft); the library head as published (it holds
a revision, is retained with none, or has no row because the draft introduces
the name); and the copy, the cluster-scope entry a detachment stages.

The earlier entry matters where it introduced something the published state
lacks: an adoption the cluster has no row for yet, which an adoption entry
introduces and so does a library edit, whether or not the name is new, or a name
with no head row, which a library edit introduces. A later adoption removal or
detachment then drops the entry that introduced the adoption (no removal is
staged, a detachment stages the copy alone, and a dropped library edit is not
published), and a later library removal of a name the draft introduced is
accepted and publishes nothing. This drop deletes the entry's row, the one
exception of §3. It happens only in an open draft, since a published or
discarded draft refuses it, and every revision stays. The acts and idempotency
records of the requests that wrote and dropped the entry stay too. The drop's
act names its action (`draft.adoption.remove` or `draft.adoption.detach`) and
the draft, a detachment's also the copy's revision, and its stored answer names
the kind and name with a null revision for the adoption; neither names the
revision the dropped entry held. After a detachment that dropped such an entry, a
later adoption removal or detachment finds no row (`404`, nothing replaced).
Over a removed adoption, a row with no revision, a staged re-adoption introduces
none: a later adoption removal is `404` and the re-adoption stays, until another
entry replaces it or the draft is discarded. A detachment's copy, an entry of its own slot (§3.1), stays staged when another
entry replaces the detachment and meets `name-in-two-scopes` while the cluster
still adopts the name after the draft.

**Rules**, each `422 validation-failed` naming the body path, and each checked
at publication over the whole draft. A rule that reads one entry and published
state is *update-time* and is also checked when that entry is written. A rule
that relates two entries of the draft is *publication-only*: a draft update is
validated alone, and the order of staging must not decide what can be staged (a
cluster profile that pins the adopted revision refuses the adoption of a newer
one, and the view, still holding the old revision, refuses the re-pin, so no
order would work):

- *publication-only:* a cluster holds a name of one kind at cluster scope or by
  adoption, never both, counted after the draft, so the entries that move a name
  between scopes are staged in either order and a detachment (below) writes both;
- *publication-only:* a cluster profile pins a library fragment at the revision
  the cluster's view gives it after the draft, so a draft that adopts a new fragment revision sets
  the profiles that pin it again, as for a cluster fragment. A library profile
  pins library fragment revisions only, each the library head or proposed by the
  draft. A library profile entry is checked alone when written: each pin names
  an existing revision of a library fragment (update-time); that it is the
  library head or proposed by the draft, over the whole draft, is
  publication-only (table below). Once
  published, the pins are part of the immutable profile revision: adopting it
  takes them as written, with no adoption of the fragments, and neither the
  snapshot (§6.1) nor T3 reads the cluster's view or rechecks them. The
  cluster's view applies to a name an assignment selects and to a pin in a
  cluster-scope profile;
- *update-time:* **a library revision carries no reference rows.** A logical secret belongs to
  one cluster and a minted name is never reused (compilation §5.1, choice
  §16.12), so a reference in a shared revision resolves in at most one cluster.
  The rule is `library-reference`; **a fragment that holds a secret stays at
  cluster scope**. This is a consequence of that choice and changes no
  credential rule. A library fragment update that carries a reference, or whose
  marks would mint one, is refused before any provider generation is created;
- *publication-only:* **a release composes one revision of each fragment
  name**, rule `library-pin-conflict`. What a release composes is each covered
  machine's selected fragments and the pins of the profiles its assignment
  selects. Two revisions of one name there, through a library profile's pin
  beside an adoption, a cluster fragment or another library profile's pin, are
  refused, naming the fragment and both sources. One revision reached twice
  composes once and is one release source, the adoption's. A profile no covered
  machine selects composes nothing, so its pins refuse nothing under this rule;
- *publication-only:* a removal of an adoption is refused when, after the draft, the cluster's view
  of the name is none and a profile pin or an assignment selection still needs
  it. The pins and selections that need a name are those of what the release
  names: the draft's own profiles, and each covered machine's assignment with the
  profiles it selects. A published profile that is none of these needs nothing,
  and a later draft that selects it is refused;
- *update-time:* an adoption entry is refused, rule `library-removed`, when the
  name's library head has no revision as published (removed by an earlier
  publication, or absent), whatever revision the entry names; publication checks
  it again against the head it then reads;
- *update-time:* an adoption entry names a library revision of its kind and
  name, in the layer the name keeps, else it is refused naming `revision`. Any
  such revision may be named, one no publication wrote included; two drafts that
  introduced one name can leave such a revision in another layer than the head's,
  and that one is refused. So is a profile revision that pins a fragment name the
  library has no head for, naming the fragment, which only a revision no
  publication wrote can: publication records each pin under its fragment's head.
  A removed head is still a head, and its pin is accepted;

A removal of a library head sets its revision pointer to none, as in §3.1: no
cluster can newly adopt the name from then (rule `library-removed`), and a
cluster's existing adoption keeps compiling the revision it names.

A library entry takes its bases again at **every** write, so every write of one,
a removal included, names the library head's current revision in
`baseRevision` (§3.1), a re-save of the draft's own text too: otherwise a second
save after another publication would take the new counter with no report.
**The adoption the author read (`adoptedRevision`, choice §17.78).** The
cluster's adoption counter is also a base: a library edit records it as
`adoptionBase`, and an adoption entry, an adoption removal and a detachment
record it as their `base`. Each of the four names the library revision the
cluster's adoption held when its author read it: the member `adoptedRevision`
of a `PUT` body (an adoption entry; a library edit, whose `baseRevision` names
the head), or the query `adoptedRevision` of a `DELETE` (an adoption removal) or
of the `POST` of a detachment (§9.3), an identifier of the kind's revision (`frv`
or `prv`). **Absent means the author read the cluster following none**: right
where the cluster has no row for the name or its row holds no revision
(never adopted, or removed), and nowhere else. Anything else than the revision
the row holds is `409 conflict` with `rule: stale-base` and `scope: adoption`,
naming the `draft`, the `name` and the shared `head` where there is one, and
giving no revision of the adoption's. For an adoption entry, an adoption
removal and a detachment it is compared before the other refusals of the entry
(`library-removed`, `404`), because what the author read is what they must learn
first. A shared edit compares the adoption before the head's `baseRevision`
(§3.1), so one whose two bases are both stale is refused for the adoption; the
refusals of its own text (a layer the name does not keep, a pin that names no
revision) come before both. The comparison and the counter recorded come from one
read of the row, so a publication between them cannot part them. A library
removal records no adoption base and takes no `adoptedRevision`; a cluster
entry takes none either. The revision, not the counter, is what is named
(§4.1), so an adoption that moved away and came back before the write is the
state its author read: the write is accepted, and records the counter it has
now. Nothing was lost by it, and the counter would report a change a person
cannot see.

| Entry | Case | Records | T3 locks and compares | Refused |
| --- | --- | --- | --- | --- |
| library entry, edit | head present | `base`: the library head counter, from the named `baseRevision`; `adoptionBase`: the draft cluster's adoption counter, or absent, from the named `adoptedRevision` | the library head and the cluster's adoption row, written, in id order; each against its own base | `409 stale-input` naming the one that moved; `422 library-reference` (update-time); `422 name-in-two-scopes` (publication-only) |
| library entry, edit | draft introduces the name | `base` and `adoptionBase` absent | inserts the head and the adoption; unique (kind, scope, name) and (cluster, kind, name) | `409 stale-input`, expected "absent"; `422 library-reference` for a revision with reference rows (update-time); `422 name-in-two-scopes` where, after the draft, the name is at cluster scope (publication-only) |
| library entry, edit | head removed | as "head present": the counter the removal left | as "head present"; it brings the name back | as "head present" |
| library entry, removal | head present | `base` only, no `adoptionBase` | the library head, written; no adoption is touched | `409 stale-input` |
| library entry, removal | head retained with no revision (an earlier publication removed it) | none | none | `404`, whichever entries the draft holds; nothing is replaced |
| library entry, removal | draft introduces the name (no head row) | `base` absent | nothing | none: a removal of a name the draft introduces publishes nothing (§3.1) |
| adoption entry | library head holds a revision | `base`: the adoption counter, or absent when the cluster never had a row, from the named `adoptedRevision` | the library head `FOR SHARE` in id order, rechecked to hold a revision; the adoption row, written; the counter against `base`. An existing adoption never reads the head again | `409 stale-input` (adoption moved); `422 library-removed` (the head has no revision as published, or lost it since the draft was staged); `422 name-in-two-scopes` and the pin rule of each cluster profile that pins the fragment (publication-only, row below) |
| adoption entry | head removed or absent as published | none | none | `422 library-removed`, when staged and again at publication |
| adoption removal | adoption holds a revision, any head state | `base`: the adoption counter, from the named `adoptedRevision` | the adoption row, written (revision none, counter advanced); the library head is not locked | `409 stale-input`; `404` when staged on a row with no revision; at publication only, `422` when, after the draft, the cluster's view of the name is none and a profile pin or selection needs it (rules above) |
| adoption removal | adoption introduced by this draft, no row yet | none | none | none from the table: the adoption entry is dropped and publication writes nothing; the publication-only `422` when, after the draft, the cluster's view of the name is none and a pin or selection needs it still applies |
| detachment | adoption holds a revision, any head state | the adoption removal's `base`, from the named `adoptedRevision`, and a cluster-scope entry's own (the server's own read of the copy, which names nothing) | the adoption row (as an adoption removal) and the cluster-scope head | `409 stale-input`; at publication only, `422 detach-pin-not-in-view` and the cluster-scope entry's own pin rule |
| detachment | adoption introduced by this draft | the cluster-scope entry's own | the cluster-scope head; the adoption entry is dropped | at publication only, `422 detach-pin-not-in-view` as in the row above, then as the cluster-scope entry |
| library profile entry, pins | each pin a library fragment | none | each pinned fragment's library head, `FOR SHARE` in id order, rechecked to be the head or proposed by the draft | `422 validation-failed`, naming the body path: when written, a pin that names no existing library revision (update-time); at publication, a pin that is neither the head nor proposed by the draft (publication-only) |
| cluster profile entry, pin of a library name | the view after the draft gives the pinned revision, or does not | none | the cluster's adoption row of the name, held unchanged at its snapshot counter; no library head | none when the view gives it; otherwise `422 validation-failed` naming the profile, the body path and the revision, at publication only, so the pin and the adoption entry are staged in either order |
| assignment entry, selection of a library name | the view after the draft holds a revision, or none | none | as the row above | none when it holds one; otherwise `422 validation-failed` naming the machine, at publication only |

**Reach, before publishing.** `GET /drafts/{id}/impact` lists, for each changed
source, the machines of the draft's cluster whose composition includes it before
or after the draft (an adoption removal reaches the machines that lose it), and
the other clusters that use the name, each with its adopted revision and marked
unchanged. A changed source is a fragment or profile entry of the draft, one item
per kind, name and scope, so a detachment gives two: the library item, which
loses, and the cluster item, which gains. An assignment or import base entry gets
no item: it names no fragment or profile and reaches no other cluster, so a
machine whose composition changes only through one is listed under no item unless
that fragment or profile has an entry of its own. The machines are those the
draft's publication would cover (§17.33), and the published composition it is
compared with is read for the same machines. Each is marked `gains` where it
composes a revision of the name at the item's scope that it did not compose
before, an edit included, `loses` where it composes the name at that scope no
more, and `keeps` where it composes what it composed, as after the removal of a
library head, which moves no adoption. Its `reason` is the first of these that
holds, in the composition after the draft, or before it for `loses`:
`assignment`, its assignment selects the name; `profile`, a cluster profile it
selects pins it; `adoption`, only the pin of a shared profile it selects brings
it. A draft that is not open is `409 conflict`.
`GET /fragments/{id}/adoptions` and `GET /profiles/{id}/adoptions` list every
cluster whose adoption of a library name holds a revision (a removed adoption
is not listed, and is not behind), with its revision, whether it is behind
the published head, the release that set it and the machines using it, and
filter by `behind=true` (§9.2). A cluster that adopted a library profile
revision pinning a fragment holds no adoption of that fragment (above) yet
compiles the pinned revision, so both reads list it for the fragment as well:
its revision is the pinned one, `adoptionRevision` is `null` and `via` names
the profile. A cluster that also holds an adoption of that fragment is listed
via the profile only where the pinned revision is not the adopted one, as a
second item, since it compiles the pin where no machine selects the name itself.
They compare with the published head, so a draft
that proposes a revision changes their answer only once it is published. Both
read the source graph and render nothing. What a machine
gets from the published state is the read by place (§3.1.2); its result
before publication is planned in ginsys/bronzeward#1731. Both count only the machines a publication would
cover, those with an import base (choice §17.33). In the published state that is
the Applied release's (§3.2), so a machine published and not yet adopted or
applied is counted by no adoptions item.

**Stopping.** A cluster stops following a library name by **detaching** it:
`POST /drafts/{id}/adoptions/{kind}/{name}/detachments` (§9.2) writes, in one
draft transaction and under one `If-Match`, a cluster-scope fragment or profile
of that name from the adopted revision's text and the removal of the adoption,
so no intermediate draft state breaks a rule above. The text is that of the
revision the cluster's published adoption holds, whatever the draft's slot
held, or, where the draft only introduced the adoption, that of the entry it
drops. A cluster fragment of that name, a removed one included, keeps its layer
(§3.1): a detachment in another layer is refused at once, `422
validation-failed` naming `layer`. Publication refuses a
detached profile `422 validation-failed` with rule `detach-pin-not-in-view`,
naming the fragment, unless the cluster's view holds each fragment the adopted profile
revision pins at the pinned revision (the cluster-scope copy is held to the
pin rule above); the author adopts those revisions first. The copy carries no
reference rows, like its source. From then on it is the cluster's own and no
library revision reaches it.

A release still covers every machine of its cluster that has an import base
(choice §17.33). An adoption entry reaches each machine of that cluster whose
composition uses the name, whether or not a draft entry names the machine.

**How the three acceptance criteria of ginsys/bronzeward#1095 are checked**, by
cases the implementing issues carry:

1. *Never applied unseen.* A compilation reads a library name only through the
   cluster's adoption. Case: publish a library change from cluster A, then
   publish a release of cluster B with no adoption entry; B's release names the
   old revision and its plan diff holds nothing of the change. Case: B's draft
   adopts the new revision; the change is in B's plan diff before any approval.
2. *Listed before publishing.* Case: with a draft that changes a library name
   (an edit, a removal or an adoption), `impact` lists the machines of this
   cluster that gain or lose it and the other clusters as unchanged, each on
   its adopted revision; once the draft is published, `adoptions?behind=true`
   lists every cluster still on an older revision. Both lists equal what a
   publication of each cluster would then compile.
3. *One apply, one cluster.* Unchanged as built: a draft, a release, a plan and
   an approval each cover one cluster (choice §17.28), so no confirmation spans
   clusters (§3.1 states what is decided and not built).

### 3.1.2 Reading a configuration by place

**Built** (ginsys/bronzeward#1730; choice §17.77): the read of a machine from API revision 54, that of a
place from 56. A person opens
a place or a machine of a cluster and reads each setting, the text that gives
it and what that text beats. Which text gives a setting, and how what is stored
today is read as places, are
[compilation §6.4](compilation.md#64-which-text-gives-a-setting).

**The route.** `GET /clusters/{id}/configuration` with exactly one of
`machine=<id>` and `place=all`, `controlplane` or `worker`; with `machine`
also [`cards=true`](#the-network-cards-of-a-machine); anything else
is `400 invalid-request`. It is a request, not an operation: it stores nothing,
records no act, opens no secret, calls no node and writes none of the answer to a
log. Every answer, refusals included, carries `Cache-Control: no-store`, and none
has an ETag. One `REPEATABLE READ` snapshot, taken under the installation state
`FOR SHARE`, reads the cluster as it stands, with no draft, and writes nothing. Any
role on the cluster reads it, a service included. An unknown cluster, or a machine
that is not the cluster's, is `404 not-found`. A snapshot that keeps meeting
another write is `503 transient-conflict`.

**A setting** in the answer:

| Member | Content |
| --- | --- |
| `document`, `pointer` | the document's kind and name, and the path in it |
| `from`, `beats`, `same` | the side that gives it, the sides that it beats, and those that say the same |
| `sides` | instead of these three, where the answer names no winner: every text that speaks of it |
| `decidedBy` | `place`: the rules of compilation §6.4. `order`: today's composition order, where the rules refuse or say otherwise. `together`: Talos made the value while it put the texts together, two documents of one text included, and no side is named as its giver. `undecided` and `withheld`: see below |
| `value`, `deleted`, `secret` | one of them for the outcome: the value as the text spells it, that the setting is absent, or that it is a secret, kept in OpenBao. None where `decidedBy` is `undecided` or `withheld`. It is what the machine gets, except where the answer says `ownTextNotRead: true`: then it is only what the fragments give, and the machine's own text can give something else |

**A side** has its `place` (`all`, `role` or `machine`), whether it is the
machine's `own` text, its `fragment`, `revision`, `layer` and, where a profile
brings it, `profile`, and one of `value`, `deleted`, `secret` and `withheld`. A
side is `secret` where its text holds a reference there, or where the pinned
machinery marks the path secret. Where a part of a value is a secret, as one entry
of a list, the whole value is `secret`. For `together` the outcome is read in the
same way from the composed result, and its `value` is spelled as in that result.

**`undecided` and `withheld` do not say that the machine gets nothing.** The
machine does get a value, or the setting is absent, as today's composition
decides. `undecided` says that this answer composed nothing: the read of the
machine tells. `withheld` says that a side is the machine's own text, which this
caller may not read: a caller who passes the check below reads which side wins.

#### One machine

| Member | Content |
| --- | --- |
| `machine` | its identifier, `name` and `role` |
| `ownText` | what the answer took from the machine's own text: `read`, its settings with their values, for a caller who passes the check below; and for any other caller `keys`, the keys that the release shows; `hidden`, nothing, since a warden hid the copy; `not-shown`, nothing, since the release has no redacted configuration. `null` without an import base |
| `ownTextNotRead` | `false` where `ownText` is `read`, and for a machine without an import base, which has no own text; else `true` |
| `readable`, `reason`, `at` | `false` with a reason of compilation §6.4 where the stored texts cannot be read as places yet, and the settings that the reason is about; `settings` is then empty. The releases of the machine stay as they are. A machine without an import base is `false` with `no-import-base` for every caller, which is no secret |
| `compared` | whether the result was composed and equals, by digest, what today's composition gives with the same made-up text for each secret |
| `settings` | in the order of the documents and paths |
| `twoForms` | each setting that stands in an old field and in its newer document, with the texts of each; `null` where the texts were not composed |
| `refused` | below |
| `release` | the `Applied` release, or `null`, and `sameTexts`: whether what the machine runs was made from the texts that this answer reads. Where an operation set `Applied`: the same import base revision, and the same fragment revisions in the same order. Where an adoption set it, the machine holds its import base as it was ([execution §6.3](execution-recovery.md#63-adopt)): the same import base revision, and no fragment in this answer. Only identifiers are compared, never a text. `false` means that what the machine runs differs from what is shown here, or can |
| `hostname` | the name that a release made now would fill in, or `null` (compilation §6 step 5a) |

**The role** is the one recorded with the import base in use (§3.2, choice
§17.49), not one read from the text. A thinned revision keeps the role of the
revision it was split from, also where the split moved `machine.type` into a
fragment, so the record counts where the text no longer says it. It can differ
from the `role` of `GET /machines`, which is that of the newest import base
revision, published or not. It decides no fragment: today an assignment gives
fragments to a machine by name. It is `null` wherever the base in use has no
recorded role, and without such a base; a role fragment then stands at the
machine's role without its name, and `place=controlplane` and `place=worker`
leave the machine out and name it in `withoutRole`. Every role reads it, as in
`GET /machines`, also for a hidden base: a hide covers the text of the copy and
not the facts recorded beside it (§3.2.1).

#### The network cards of a machine

With `machine=` and `cards=true` (API revision 67) the answer also has `cards`
and `otherCards`, read from the same snapshot. A client asks for them when a
person opens the cards, not with every page: the server may compose the machine
once more for each card. Without the parameter neither member is there. Both
are left out too where `ownText` is not `read`, and where the texts cannot be
composed.

`cards` is each card that a stored text of the machine names with a name that a
write takes, in the order of the names: `name`, and `addresses`, `gateways` and `dhcp` in the words that a
[write of the card](#the-address-of-a-network-card) takes. They are what the
stored texts give; a waiting change is not in them. Each address has its length:
one that the old list spells without it has `/32` or `/128`, as Talos takes it.
The values are left out where a stored text holds a reference for the card, and
where the own text tells Talos to leave it alone (`ignore`). `cards` is left out
where no text names a card. A VLAN that the old list spells inside a card's
entry gives no card of its own: it is listed only where something else names
it.

`unchangeable` is there where a write of what was read is refused, with the
sentence that the write answers. It is not there where the write would refuse
only a value itself, such as a gateway for a card without an address, or a
loopback address: a person types other values. A rule that holds for every
value, such as a reference for the card or a waiting change that holds the list
of network cards, refuses whatever is typed. In rare layouts, such as two gateways of one family
that only a shared text gives, another row is still taken. A client shows a card
with `unchangeable` for reading only, and names the configuration text as the way
to change it. A card without it can have `addressNote` (API revision 73): the
write takes what was read and refuses one address more, as for a card whose
address comes from a fragment for all machines. Another address in the place of
one is refused with it; DHCP can still be changed, and a gateway where the write
takes it. Where the fragment is attached to the machine itself, the write can
override it, and the card has no `addressNote`.
All addresses can still be taken away. The sentence says that the card cannot be
given another address here, names the fragments that give one, where they are
known, and says that the addresses are changed there. It rests on that one probe:
the write decides. A client shows the sentence beside the card and beside the
addresses that a person types. The CLI prints no command line for such a card
where `config card` stops or its write is refused as stale.
For the cards
that the texts name, a read first asks what was read, for at most 64 cards, and
then one address more while it has composed fewer than 64 writes; a write that
leaves the own text as it is costs no composition. A new card costs one more. So
on a machine with very many cards some can lack `addressNote`, and the write
decides.

`otherCards` is what holds for a card that no text names: `dhcp`, whether Talos
1.15 runs DHCPv4 by itself on such a physical card, and `unchangeable` where no
such card can be typed. The server answers `dhcp` from the texts alone: it does
not see what the kernel's command line or the platform sets.

#### One place

`place` composes nothing. It decides among the fragments that stand there, and
`compared` is always `false`.

- `machines`: every machine that stands at the place, with its name and role,
  also where no fragment stands there. After an import nothing is shared yet, and
  the answer says so by its empty `settings` beside its machines.
- `settings`: each with the `machines` that get it, since an assignment gives a
  fragment to a machine and not to a cluster. Machines for which the answer says
  the same of a setting share its line, whatever else they get; the others have a
  line of their own. The order in which a machine has its fragments does not show:
  they are read in the order of their layers and then of their names, so of equally
  strong ones that say the same, the first of that order is `from`, and of two
  deletes the one of the wider block (compilation §6.4, rule 3).
- A machine without an import base stands under `all`, gets nothing, and is in
  `withoutRole` of the other two places.
- `beats` names what a wider place gives, and `overriddenBy` the fragments of
  narrower places, with their machines. One that says the same is not listed
  there, nor a delete of more or less than a deleted setting; of two secrets
  nobody can tell, so that one is.
- What the rules refuse between two fragments of the place is `undecided`.
- `ownTextNotRead` is `true`: a machine's own text can give the setting too. The
  read of the machine tells.
- Where the fragments that it reads cannot be read as settings, `readable` is
  `false` with `not-settings`, and `settings` is empty. `notRead` then names each
  fragment that cannot be read by itself, and each two that cannot be read
  together, also where they stand at two places, with the machines that get
  them. Where only more than two together cannot be read, one entry lists all
  the fragments that were decided together.
  Where all could be read it is an empty list. It holds no text and no message.
- It does not say which machines cannot be read as places. It looks only at the
  fragments that it reads, not at an import base, and composes nothing. The read
  of the machine tells.

#### The profiles that stand

Both answers have `profiles` (API revision 71,
[ginsys/bronzeward#1731](https://github.com/ginsys/bronzeward/issues/1731)): each
profile that the assignment of one of the answer's machines selects, by name. An
earlier server answers without the member, and a client then cannot say which
profiles stand.

| Member | Content |
| --- | --- |
| `id` | the profile, as `attach` and `detach` name it (§3.7) |
| `name`, `revision`, `number` | the revision that the cluster holds of the name: its own profile's head before an adopted one of the library (§3.1) |
| `cluster` | the cluster whose profile it is; `null` for one of the library |
| `fragments` | what the revision pins, in its order: `fragment` (the name), `revision`, `number`, `cluster` |
| `machines` | the machines of the answer that have it: with `machine=`, that one |

It lists what is selected, not what decides: a profile whose fragments are all
beaten, or give nothing, is listed. A machine without an import base is listed
with its profiles, also where nothing else of it is read. A selected name that
the cluster holds no revision of has no line: it is in `refused` for a machine
with an import base, and for one without, whose selections are not judged,
nowhere. The member holds no text, so every role reads it whole. A change that
waits is not in it.

Both answers have `attached` too (API revision 75): by name, each fragment that
the assignment of one of the answer's machines names by itself, as `fragment`,
`revision` and `machines`, also where a profile brings it and a setting's line
names the profile alone. The rules above for a machine without an import base,
a name with no revision, roles and a change that waits hold for it too.

#### A stored text over a bound

A text that was stored before the bounds of compilation §2.3 step 2 (size written
out, what stands before its entries, nesting) may be over one. No route ends in a
server error over it (API revision 60,
[ginsys/bronzeward#1767](https://github.com/ginsys/bronzeward/issues/1767); the
bound on what stands before the entries, API revision 63,
[ginsys/bronzeward#1774](https://github.com/ginsys/bronzeward/issues/1774)):

| Where it is read | Answer |
|---|---|
| The read of a machine or of a place | `200`, `readable: false` with `not-settings`, as for a text that cannot be read as settings. The read of a place names the fragment in `notRead`. A machine or a place that does not get the text is read as before. Where only the machine's own text is over a bound, a caller who does not read that text gets what only the fragments give: no key of it is named, and there is no error and no other sign ([Who reads the machine's own text](#who-reads-the-machines-own-text)) |
| A publication | refused `422 validation-failed` with the rule `text-too-large` or `text-too-deep`, `source`, `paths` (the line), and `machine` or `fragment` and `layer` |
| The library check | counts the machine as refused and reports the rule |
| A detachment of a shared fragment | `422 validation-failed` with the rule, `paths` and `name`; no copy is stored |
| A save of a library profile that pins one | `422 validation-failed`, `rule: profile-unreadable`, naming the fragments (§3.1.3) |
| The equivalence check | `cannot-decide`, `not-composed` |
| The comparison of one machine (§3.7) | `200`, `compared: false` with `not-settings`, `unreadable: stored`; a caller who gets no value reads no name from that text. A text that counts for the place of a waiting row and not for the machine makes the row `does-not-fit` |
| The proposals | the machines that get it are not composed; the others are judged |
| A change write at a place that the text counts for | `422 validation-failed` with the rule, in the order of §3.7. The source is not named: the route names none, and the caller may not read every one |
| Thinning an import base that is over a bound | `422 validation-failed` with the rule, `machine` and `source` |
| The review of a paused ingestion whose staged document is over a bound | `422 validation-failed` with the rule; the claim is unchanged |
| The resume of an ingestion whose staged document is over a bound | the operation fails `validation-failed` with the rule; the claim is abandoned |

Hiding an import's copy and removing a cluster read no stored text, and work as
before. A fragment is repaired by saving it again, an import base by importing the
machine again.

#### Who reads the machine's own text

The accepted design gives a `viewer` which settings stand in an own fragment and
where they come from, but not their values
([Who may do what](../design/way-of-working.md#who-may-do-what)). To read the
values, the caller must hold `author` on the cluster, be a person, and pass every check
of `GET /import-base-revisions/{id}/document` (§9.2) for the import base in use:
the importer of a file import, who continued its review, and on a hidden base a
permitted reader (§3.2.1). Any other caller is not refused. The answer is made
another way, so that **a value of that text changes nothing in it beyond what the
release already shows to any role** (a text stored over a bound aside, as
above):

- Nothing is composed and `compared` is `false`. `readable`, `reason`, `at`,
  `twoForms` and `hostname` are always `null`, which means that nobody looked and
  not that all is well. Two cases are the exception, since neither comes from that
  text: a machine without an import base (`no-import-base`), and else fragments
  that alone cannot be read as settings (`not-settings`). Both are looked at before
  anything is composed, so every caller, one who may read the text included, reads
  `readable` as `false` with that `reason`, and `at` and `settings` as empty lists.
- The machine's own text is read for its keys only. A null counts here as a
  setting that it gives, as else a null could be told from a value. Each setting
  that it gives has a side that is `own` and `withheld`, with no value, no
  `secret` and no `deleted`. Where that text cannot be read as settings
  (compilation §6.4), no key is named, `ownText` is `keys`, and there is no error
  and no other sign. That no
  key is named can tell how the text is written, for example that it holds a
  `$patch` other than `delete`, and nothing else that the release does not show.
- Where a fragment speaks of that setting too, `decidedBy` is `withheld` and
  `sides` lists both, always, also where the two are equal.
- What only fragments give, as far as this caller can see, is decided among
  them, as at a place. It says what the fragments give and never what the
  machine gets: the own text can give the setting too, under a key that is not
  named here. `ownTextNotRead` is `true` for that.

**Which keys such a caller sees.** A key is more than a path: a document's name,
a label's name and a registry's host are keys. The answer names a key of the
machine's own text only where the redacted configuration of the release that
holds the import base shows the same document and path. That is the `Applied`
release, or the `Desired` one for a published split (§3.2): the import base in
use, read without a draft, is always one that a release holds. Any role reads
that configuration already (`GET /releases/{id}/machines/{m}/review`), so this
answer adds no key to it. It does add that the key stands in the machine's own
text: the accepted design gives every role that. So a key that equals a secret is not named, as the
review shows a token in its place, and neither is a key that a fragment of that
release deletes. Which keys are named can follow a value, but only as far as that
configuration shows it: in many of its fields Talos writes no key for an empty text or an empty list,
nor for a `false` in a few of its fields. On a hidden base, and where the release
has no redacted configuration, no key is named. The answer says always, and not
only when something is left out, that the machine's own text can hold more. This
filter stays if a later step narrows who reads that review.

#### What a publication would refuse

`refused` lists what a publication of the cluster as it stands, with no draft,
would refuse in the selections of the machine asked for or, for a place, of the
machines that stand there, each with the names it concerns: a fragment or
profile that an assignment selects and that has no revision; a fragment that no
longer stands in the layer it is selected in; a pin of the cluster's own profile
that is not its fragment's revision (a shared profile's pins are taken as written);
two revisions of one fragment in one machine. `refused` is answered in every case,
also where `readable` is `false`. The settings beside it are those of the texts that
are there: a name without a revision gives nothing, and a moved fragment, an old pin
and a second revision count as they stand. A machine that `refused` concerns is
never shown as complete. **An empty `refused` does not say that a
publication would pass.** A fault at another machine of the cluster also stops the
publication, and is not listed here, and neither is one fragment that two machines
use in two revisions: each machine by itself is complete. The list does not look at secrets and their versions, native
composition's refusals, validation, copies of a secret, a clash of node names, or
a draft.

#### When it is built

The route takes the next API revision (§9.1), its rows in the tables of §9.2,
§10.3.4 and §10.6, whose counts hold the operations of `api/openapi.yaml`, and its
row in §3.2.1's table of views. Tests it requires, each with a control that can
fail:

1. Two clusters that differ only in values of the import, and whose releases show
   the same keys, give a viewer the same answer, byte for byte apart from
   identifiers. The values change what an author reads: one equal to a
   fragment's, an address with fewer parts, a null, a secret where Talos parses a
   duration, and one that makes the machine unreadable. An own text that cannot be
   read as settings names no key, and is no error.
2. Each reader: `viewer`; `author` of this cluster and of another; `warden`; an
   automation token; a hidden base; a file import read by its importer and by
   another author; an import read from a node.
3. A key that equals a secret, a key that a fragment deletes, and the key of an
   empty text and of an empty list are not named to a viewer; the key of a
   `false` that the release shows is.
4. On a hidden base, the own text and a fragment give one setting differently: a
   viewer's answer has `ownTextNotRead: true` and does not say that the machine
   gets the fragment's value.
5. Each cause in `refused`; a release made from other texts; a place with machines
   and no fragment; a machine without a role.
6. Nothing stored, no act, and no value of a secret in any answer.
7. `Cache-Control: no-store` on a `200`, a `400`, a `403`, a `404` and a `503`.

### 3.1.3 Saving in the library

It is [step 3](../design/way-of-working.md#step-3-the-library-by-itself) of the
way of working (ginsys/bronzeward#1732): a person saves a library fragment or
profile with no draft and no cluster. A save moves a library head and nothing
else: no adoption, release or machine.

**Built:** `PUT` and `DELETE /library/fragments/{name}` (API revision 57), the
same two routes for a profile (API revision 59), and a fragment saved together
with profiles and `heldBy` (API revision 61), each with every check, role and
refusal of this section. **Built in `bronzewardctl`:** the reads `fragment list`, `profile list`, `show <name>` and
`uses`, and the commands `save` and `rm` that save and remove. **Built in the web console:** the Library page,
New fragment, New profile, and Save on a shared fragment's and profile's page.

#### What is stored

A save writes what a publication writes for a library entry: the revision, the
head (`head_revision` one higher, a new `etag_token`), an act and an idempotency
record. It writes no draft, staging claim, release, adoption row or OpenBao
secret, and needs no migration.

- A new fragment name gets the layer `global`; an existing head keeps its layer.
  Assignments need a layer until step 4, and nobody is asked for one.
- `contract` is as in §3.1.1: required with the first revision stored for the
  name, a draft's unpublished one counted, and kept after that.
- The revision takes the next number of the series, which drafts' unpublished
  revisions share. Numbers can skip, so no page names a number before the save.

#### The routes

| Route | Does | Answers |
| --- | --- | --- |
| `PUT /library/fragments/{name}` | saves a fragment | `201` for a new name, else `200` |
| `PUT /library/profiles/{name}` | saves a profile | `201` for a new name, else `200` |
| `DELETE /library/fragments/{name}?baseRevision=<frv>` | takes a fragment out | `204` |
| `DELETE /library/profiles/{name}?baseRevision=<prv>` | takes a profile out | `204` |

Each takes an `Idempotency-Key` (§7) and `Bronzeward-Expected-Epoch` (§9.1) and
writes one act: `library.fragment.save`, `library.profile.save`,
`library.fragment.remove` or `library.profile.remove`, naming the heads and
revisions written. None takes `If-Match`: `baseRevision` is the precondition
(§3.1). Names and sizes are limited as on the draft routes.

| Body member | Content |
| --- | --- |
| `document` | a fragment's text |
| `contract` | a fragment's, as above |
| `fragments` | a profile's pins: 1 to 256 fragment revision identifiers |
| `baseRevision` | the revision the author read as the head's; left out for a new name and for one taken out |
| `profiles` | a fragment save only, optional: each `name` and `baseRevision` of a profile that gets a new version holding the saved revision in place of the one it holds |

A fragment has no `layer`, `marks` or `declarations` member: each is an unknown
member. The answer is the head as its `GET` gives it; a fragment save adds
`profiles`, each saved profile's name, revision and number.

#### Who may

| Who | Saves and takes out with | Why |
| --- | --- | --- |
| a person | `author`, installation-wide | the design: writing in the library needs `author` for the whole installation |
| a service | `publisher`, installation-wide | before this route a service moved a library head only by a publication, so it gains nothing |

Reading stays as §10.6 has it. The act records the lowest role that admits the
caller.

#### A fragment's text

| Check, in this order, before anything is stored | Refused with `422 validation-failed` |
| --- | --- |
| ingress as a draft write runs it ([compilation §2](compilation.md)), with no marks and no declarations | compilation's rule and paths, as the draft route gives them |
| no secret reference: none written, and no secret in a field that identification knows. Compilation's `undeclared-name`, `reserved-text`, `schema-indirect`, `mark-kind`, `guard-value` and `guard-substring` are answered as this rule, as is a value identification takes out | `rule: library-reference` |
| read as settings, alone, with no refusal ([compilation §6.4](compilation.md#64-which-text-gives-a-setting)); a null alone is refused here too, and beside another document says nothing | `rule: fragment-unreadable` |
| Talos loads it | `rule: rejected` |
| its Talos version knows each field, a `$patch` aside | `rule: contract-decode` |

The last three name the document and path (a `fragment-unreadable` of a text
that cannot be read at all names the document) and never repeat the library's
own message, which can quote a value. A `$patch` outside a delete, such as one
in a list, is such a text. A kept contract that this server no longer renders is
`rule: contract`. Only a cluster shows whether a whole
configuration composes and validates.

**A refused secret leaves nothing.** The route creates no staging claim, and
identification runs before any provider write. So no revision, act, idempotency
record or OpenBao secret is left (§7.2: a refusal records nothing). The answer
holds the rule and never the value, its length or a digest of it, and no log
holds any part of the body. The fragment's `PUT` is keyed (§7.1), because its
body can hold input that was not extracted; without the digest key it answers
`503 dependency-unavailable`. A secret outside the fields that identification
knows is not found
([compilation §2.4](compilation.md#24-what-identification-does-not-promise)) and
is stored, as by a draft write today. The pages say that no secret belongs in the
library.

#### A profile

Each pin is a revision of a library fragment, and also:

- it is the fragment head's revision, or one that the profile's current revision
  holds (`rule: pin-not-head`): an older version stays, and a new one is taken
  only as the newest;
- no two pins are of one fragment name (`rule: library-pin-conflict`).

The pinned texts hold at most 4 MiB together, counted before a text is read
(`rule: profile-too-large`, path `fragments`). Pins made for different Talos
versions are accepted: a profile carries no contract, and the publication that
composes them is the check, as for adoption (§3.1.1).

**Two fragments of a profile never speak of one setting.** The pins' texts are
read by the function of compilation §6.4, each as a library text at all
machines. The save is refused, `rule: profile-overlap`, where two of them speak
of one setting: with equal or different values, lists or deletes, with a delete
against a value, or with a value against a block. The answer names the `profile`
and, for each such setting, its `document`, its `pointer` and the fragments, and
no value. A version (`version: v1alpha1`) is no setting, and an empty block
says nothing of what is inside it. A pinned text that cannot be read, or that
holds one document twice, or two that name one document in two versions, are
refused `rule: profile-unreadable`, naming them.

A setting that one fragment gives in an old Talos field and another in its newer
document is not found: the function knows no Talos field, and the publication
that composes them refuses them, as today. A profile that already breaks the rule
stays and composes as today; its next save is refused.

**A fragment saved together with profiles** is all or nothing. `profiles` names
library profiles only, at most 64, each once and each with its `baseRevision`,
or the request is `400 invalid-request`; an empty list or `null` is as none. The new text
takes the place of the one of its name in each. After the fragment's own checks
(its text, then its `baseRevision` and `contract`), each named profile, in name
order, is refused:

1. where its `baseRevision` is not its current revision, as for a profile that
   is taken out or unknown (`rule: stale-base`);
2. where it holds no revision of this fragment (`rule: profile-not-holding`);
3. where its texts, the new one included, hold more than 4 MiB
   (`rule: profile-too-large`), or those of the profiles up to it, the new one
   counted once for each, do (`rule: profiles-too-large`), both path `profiles`
   and counted before that profile's texts are read;
4. where it then breaks the rule above.

The first that fails answers, and the refusal names that `profile`. The pins a
profile keeps need not be their fragments' newest. The answer carries `profiles`
where some were named.

#### Refusals

| Refusal | When |
| --- | --- |
| `403 forbidden` | the role above is missing |
| `404 not-found` | a `DELETE` of a name with no library head, or one taken out |
| `409 conflict`, `rule: stale-base` | `baseRevision` is not the head's current revision, or is left out where the head holds one; it names the fragment or the profile |
| `422 validation-failed` | a `rule` of this section; `library-contract` and `library-contract-fixed` as §3.1.1; a pin that names no library revision, by its body path |

#### The transaction

The text's checks run outside the transaction (§5 rule 1), and so does the check
of each profile named with a fragment: a base that passes names pins that never
change, and the transaction reads every head's base again. The transaction takes,
in the order of §5 rule 5:

1. the idempotency-key lock and the installation state `FOR SHARE`;
2. in one pass in id order, the heads it moves `FOR UPDATE`, and for a profile
   save the heads of the pinned fragments `FOR SHARE`;
3. the revision-number locks, the fragment's before the profiles', in name
   order; a new name's contract is read under its lock;
4. the act-order lock, for the act and the idempotency record.

A draft or another save can store a new name's first revision, and with it the
contract, after the checks read that there was none. Where the save sends none,
it then commits nothing and is `503 transient-conflict`: the same request,
repeated, is checked against that contract. So of two first saves at the same
moment the first wins, and the other is `409 stale-base`, or that `503` whose
repeat is the `409`, or, where the two send different contracts,
`422 library-contract-fixed`.

A publication that holds an entry of the name locks the same head (§6.2). If the
save commits first, the publication finds the head moved, `409 stale-input`, and
publishes nothing; if the publication commits first, the save is `409
stale-base`. Two saves of one new name meet at the head's unique index, and the
second is `409 stale-base`. A draft's library profile entry that pins a fragment
head which a save moved is refused at publication (§3.1.1). No adoption moves, so
a publication with no library entry is not affected.

#### Taking out

A `DELETE` is a library removal (§3.1.1): the head stays with no revision.
Clusters that adopted keep their revision; nobody adopts anew. A profile that
holds a revision of the fragment keeps it, can be saved again with it, and its
text still counts for the rule. The profile's page shows it with its version,
marked "taken out of the library". No profile can newly take it. A later save of
the name, with no `baseRevision`, brings it back with its layer and contract. The
pages have no button for taking out; the command line has it.

#### Where an item is used

- A library fragment's head gains `heldBy`, on its item and on a save's answer,
  not in lists: each profile the reader may read whose current revision holds a
  revision of the name. That is every library profile, and a cluster's own where
  the reader may read that cluster; one they may not read is not listed and not
  counted. Each has `profile`, `cluster` (null for a library profile), `name`,
  `revision`, `fragmentRevision` and that revision's `number`. The list has no
  limit. A save's `profiles` takes library profiles only, so a client offers for
  it the entries whose `cluster` is null. The head's `ETag` does not move when
  `heldBy` does.
- Clusters are read as today (`GET /fragments/{id}/adoptions` and
  `/profiles/{id}/adoptions`). A cluster the reader may not read is not listed and
  not counted (choice §17.70), and a page then says "in the clusters you may
  see".

A fragment or profile of one cluster stays where it is, read with a role for that
cluster and changed in that cluster's draft. The Library page lists them apart,
each with its cluster. A library name may equal one of them: both stand, a
library save never touches the cluster's, and adopting it there meets
`name-in-two-scopes` as today.

#### What the clients show

| Where | Words |
| --- | --- |
| an empty Library | "Nothing here yet. A fragment holds a few settings, for more than one cluster. A profile holds fragments. Start with New fragment: saving it changes no machine. The settings of an imported machine stay with its cluster; they are not here." |
| New fragment | "For more than one cluster. For one cluster only, add it in a change of that cluster." |
| New profile, with no fragment | what a profile is, its name, and "Make a fragment first." |
| after a save of something no cluster uses | "No machine has changed. No cluster that you may see uses it yet. To use it, adopt it in a change of a cluster." |
| after a save of a fragment a cluster uses | "No machine has changed. A cluster keeps what it has until it takes the new version." |

The command line has `fragment save <name> --file <f>`, with `--contract`,
`--base` and `--profile <name>[=<prv>]`; `profile save <name> --fragments
<name or frv>[,...]` with `--base`; `fragment uses` and `profile uses`, which take
`--behind`; and `fragment rm` and `profile rm` with `--base` and no `--draft`. The
`--library` forms of `set` and `rm` are gone, as is `adoptions`; `adopt` and
`detach` stay. A name in `--profile` or `--fragments` is the revision the library
holds when the command reads it; a repeat gives the revisions that were sent.

#### Open drafts and the release before

- The draft routes still take a library entry, and publish it, as today and
  without the rule for profiles. A release serves what the previous release's
  clients use
  ([client contracts §7](client-contracts.md#7-compatibility-and-versioning) item
  6); these routes end with drafts, at step 4. The new command line does not write
  them. The new web client writes no new library entry there: it opens, changes and
  removes one that an open draft holds.
- Where the name was saved since, publishing such a draft is refused `409
  stale-input`. Writing the entry again names the new `baseRevision`.
- The previous command line works against the new server as before. It has no
  save.
- A new client reads the server's API revision and, against an earlier server,
  refuses a save before it sends anything, naming both revisions; the web client
  does not offer it. Such a client cannot write a library item there. A save that
  reaches an earlier server behind the same endpoint answers `404 not-found` and
  changes nothing. `uses` works there, without `heldBy`.

#### With the rest of this contract

- The fingerprint of a `DELETE` here includes `baseRevision` (§7.1), and the
  save's transaction writes an idempotency record (§7.2).
- Recovery mode accepts a save as it accepts a draft (§12.2). The previous
  release reads and writes every row a save writes (§11 rule 8).
- The routes and members take the next free API revision (§9.1) when built, with
  their rows in the tables of §9.2, §10.3.4 and §10.6; what is built has them.

#### Tests the contract requires

Each with a control that can fail.

1. A save moves the head; no draft, adoption, release or machine row changes.
2. A refused secret leaves no revision, act, record, claim or OpenBao write, and
   no value in an answer or a log.
3. Of two saves with one `baseRevision`, and of two creations of one new name,
   one is refused.
4. A save and a publication that holds a library entry of the name, held at the
   head's lock in both orders: one moves the head, the other is refused, and
   neither deadlocks.
5. A fragment save with two profiles, one of them stale, not holding the
   fragment, or breaking the rule: nothing is saved.
6. The profile rule: each case named above, and two fragments that give different
   keys of one document, which are accepted.
7. A taken-out fragment: its profile saved again, a new profile refused it, and a
   save that brings it back.
8. A person with `author` of one cluster and a service with `author` are refused;
   a service with `publisher` is not.
9. Each check of a text, an accepted value beside the refused one, and no value in
   the refusal.
10. A reader with a role on one cluster learns of no other cluster from `heldBy`
    or the adoption reads.

#### Chosen, and not chosen

| Chosen | Not chosen, and why |
| --- | --- |
| a save of its own | a draft and publication that nobody sees: they need a cluster and a release |
| rename at step 4 | a rename now: names are keys of revisions that never change, and assignments select by name until step 4 |
| equal values in a profile are refused too | only different values: allowing them later is safe, refusing them later breaks saved profiles |
| `publisher` for a service | `author`: a service could move a head that it cannot move today |
| old and new form left to the publication | finding it at the save: the check reads a composed configuration, which a profile does not have |
| no number before the save | a number read and then enforced: a refusal for a draft's unpublished revision |

### 3.2 The import base

A machine's import base (compilation §6) is not a head. It is the import base
revision of the machine's `Applied` release **(choice §17.5)**, with one
exception: a published split. Where the machine's `Desired` release is on a
thinned revision whose parent is that import base (§3.2.2), a publication
compiles on the thinned revision, applied or not **(choice §17.89)**. In order,
a publication compiles a machine on its draft's entry; else on that split; else
on the `Applied` release's import base. `Applied` changes only through a
completed operation or an adoption record (execution and recovery, Desired,
Applied and Observed), so apart from a split the import base changes only when a
release carrying a new import base becomes `Applied`. Compilation §6 names that
base the "latest accepted drift adoption"; reading it from `Applied` is this
contract's choice.

An author reads what a revision holds with `GET /import-base-revisions/{id}`
(§9.2): its machine, author and creation time, the size of its document and the
count of its references and embedded entries. The summary carries no document
text, which is source text with references, and no digest (choice §17.38). The
revision does not record the operation or ingestion that wrote it, so the
summary does not name one. The document itself is read with
`GET /import-base-revisions/{id}/document` (§9.2): to any `author` for an import
read from a node, and to the author who made the import from a file they
provided, only when that author continued its operator review (choice §17.41).
A `warden`'s hide of a copy narrows these readers
(§3.2.1).

A draft built from an import or an adoption carries its new import base
revision as an entry, so the release published from it compiles on the new
base at once: this is execution and recovery's "the sanitized document becomes
the machine's new import base, and a release compiled from it is published"
(adopt, step 2). A machine with no `Applied` has no import base; the only draft
that can cover it is one carrying an import base revision. A third way to a new
import base, thinning the `Applied` one, is built (§3.2.2, API revision 37).

**A filled hostname is released at import and adoption (choice §17.45).** Where
ingestion removed a `HostnameConfig` whose hostname equals the machine's name,
or a legacy `machine.network.hostname` key equal to it
(compilation §2.3 step 2a), the request that started it read that name and the
claim's staged payload keeps it, unchanged through a mark, a continuation and a
takeover, and the draft transaction (T1) reads the machine's name again under the machine row
`FOR SHARE` and refuses `409 stale-input`, naming the machine with the expected
and the actual name, when it is not the one ingestion used. A rename takes the
machine row `FOR NO KEY UPDATE` (§3.5), so the two are ordered. The refusal abandons
the claim and the operator ingests again.

Between an adoption's publication and its adoption record, another publication
covering the machine compiles on the old base and becomes the machine's
`Desired` (§6.2). The adopt plan binds the machine's `Desired` at its creation,
and the adoption record refuses if it has changed since (execution and
recovery, adopt, requirement 4.3). A publication before the plan is created is
therefore superseded only by a plan whose approval sees it; one after needs a
new adopt plan. The adoption record sets `Applied` and `Desired` to the adopted
release, and any plan made before the record fails the baseline comparison
afterwards (execution and recovery, comparison 2). A publication compiled on
the old base but committing after the record is refused `409 stale-input`
(§4.2).

An import base also records the machine's role **(choice §17.49)**: ingestion
reads `machine.type` from the document and stores `controlplane` or `worker`
beside it, or nothing where the document names neither (§3.2's document is
plaintext; no secret is read). A machine's `role` is the value of the newest
import base revision written for the machine, published or not (an import into a
draft that is later discarded sets it), and null for a machine with no import
base or one whose newest was imported before the value was stored. Nothing
backfills it, and a later import fills it.

### 3.2.1 Hiding a stored copy

**Decided** (owner, 30 November 2026, 09:03 CET, typed "B: a warden
hides the old copy",
[ginsys/bronzeward#1084](https://github.com/ginsys/bronzeward/issues/1084)):
a `warden` may hide an old stored copy of an imported configuration in which a
secret value was found; the act is audited, and after it only a `warden` or an
`admin` reads that copy. The value stays stored, so it must still be rotated.
Importing the machine again with the value's path marked stays the way to stop
the value in new releases. `warden` and `admin` are roles of the ladder
(§10.3.4,
[design §13.7](../design/Talos_Configuration_and_Machine_Management_Design.md#137-poc-identity-and-approval-policy)),
in which `admin` includes `warden`; where grants have a scope (§10.6), the
`warden` is one for the machine's cluster. The build therefore follows the
ladder's. Everything else in this section is *derived* from that decision or is
this contract's choice (§17.67), and where it says so, the lead's decision of 30
November 2026, 13:02 CET, which is not the owner's and which the owner may
reverse. Below, a **hidden base** is an import base revision that has a hide
record, and a **permitted reader** is a person who holds `warden`, `admin`
included. A service is never one.

**Decided, not built** ([§3.8](#who-reads-a-versions-texts)): a hide also
covers the own text and result of every version that comes from the hidden base.

**The record.** `ImportCopyHide` is immutable, and there is at most one per
import base revision: the revision, which identifies the record; the reason, text
that is not blank, of 1 to 1,024 bytes; who, with the principal's kind and role;
the act; the epoch; and the time. **One act hides one revision.** The server is
given no value, so it cannot find the other copies that hold the same one: the
operator hides each. Hiding every revision of a machine at once was not chosen,
because it would also hide the copy that a new import with the path marked
stores. No stored revision, artifact, release or plan is changed or deleted, and
no route removes a hide, which would widen who reads the copy.

**The route.** `POST /import-base-revisions/{id}/hides`, body `{reason}`:
`warden`, human only, because the decision names a person's role and the ladder
gives automation no `warden`. It takes `Idempotency-Key` and
`Bronzeward-Expected-Epoch` as every mutating route does (§7), and no
`If-Match`, since the revision it names cannot change. It reads no document, so a
permitted reader who may not read a copy's text (a file another person imported,
below) can still hide it. It answers `201` with the record. A request it cannot
accept is `400 invalid-request`; a caller without the role, and automation, are
`403 forbidden`; an unknown revision is `404 not-found`; a revision already
hidden is `409 conflict` with `rule: already-hidden`, also for the later of two
requests that race. Its act names the revision and the machine. The reason is in
no act, log line or problem document, and it must never hold the value: the
clients say so where they ask for it.

Recovery mode accepts it after entry, as it allows the acts that only remove
authority ([execution and recovery §7.5](execution-recovery.md#75-what-recovery-mode-allows);
*derived*: a hide only narrows who reads). Under the recovery-start flag before
entry it is refused like every other request (§12.2).

**The stored copy.** On a hidden base,
`GET /import-base-revisions/{id}/document` makes every check of §9.2 first, with
the same refusals, and then refuses a caller who is not a permitted reader with
`403 forbidden`, `rule: copy-hidden`. A refused request never selects the text.
**The hide only adds a refusal** (the lead's decision): "only a `warden` or an
`admin` reads that copy" is read as a limit and grants nobody a read. A hidden
copy of a file import is therefore still read by its importer alone, under choice
§17.41's conditions, and only while that person is a permitted reader. Not chosen:
reading the words as a grant of every hidden copy to every `warden`, which would
open another person's file to people §17.41 refuses.

The summary `GET /import-base-revisions/{id}` keeps its role, since it carries no
text, and gains `hidden`: `null`, or `by` and `at`, with `reason` for a
permitted reader alone.

**What is derived from the copy** (the lead's decision). This goes past the
owner's words "that copy". A release's machine review and a plan's diff show the
compiled configuration, in which a value nobody marked can stand in clear
([compilation §8.4](compilation.md#84-what-redaction-does-not-cover)), and any
role reads both. Not chosen: hiding the stored document alone, with the clients
saying that reviews and diffs still show the value, which would leave the value
readable by every role. Hiding both takes nothing from approval, because only a
`warden` approves under the ladder.

- **Release machine review.** Where the release machine's import base is a
  hidden base, a caller who is not a permitted reader gets `200` with
  `configuration: null`, the notice "a warden hid the stored copy this release
  was compiled from, so the configuration is not shown", and `provenance: []`,
  since the records hold paths and the SHA-256 of the stored text. `release`,
  `machine`, `mode` and `hostname` are answered as for any review. The answer
  also carries `hidden: true`, sent only when a hide withholds it, as a plan
  diff's does, so that a client reads the member and not the notice's text (the
  lead's decision of 30 November 2026, 22:07 CET, not the owner's, which the
  owner may reverse).
- **Plan diff.** Where the plan's machine has a hidden base in the diff's `from`
  release or in its `to` release, a caller who is not a permitted reader gets
  `evidence.diff` with `withheld: true`, `hidden: true`, `withheldReason: "hidden"` (API revision 38),
  `"unified": ""` and `fromFormOnly: false`. This covers `GET /plans/{id}`, each item of
  `GET /plans`, the `201` answer of `POST /plans` and its replay. The replay is
  checked when it is answered, an exception to answering a stored response as it
  stands (§7.2): a plan made before the hide would otherwise answer its diff
  again. The stored plan evidence is unchanged. A check that cannot run on the
  `POST /plans` answer is `500 internal-error`, whose body says the request
  committed and names it: nothing of the diff is sent, and the same key asks
  again. It is not a `503`, which says nothing was committed (§9.4).

Both checks follow the revision that a release machine records, not a list made
at the time of the hide. A release published or a plan made later on a hidden
base is covered with no new act: until a release with a new import base is
`Applied`, a publication whose draft carries no import base still compiles on
the old one, or on a published split of it (§3.2). Publication, planning,
approval, standing rules, execution and adoption read the stored records as
before.

**Every view that can show text or a value of an old import**, as the routes
stood at commit `8a539a11`:

| View | Read today at | Hide covers it |
| --- | --- | --- |
| Stored document, `GET /import-base-revisions/{id}/document`; CLI `import-base document`; the web's imported configuration, parsed and raw | `internal/api/importbase_document.go:29`; `cmd/bronzewardctl/importbase.go:63`; `web/src/claim.tsx:214` | **yes** |
| Release machine review, `GET /releases/{id}/machines/{m}/review`; the CLI and web review pages | `internal/api/releases.go:328`; `cmd/bronzewardctl/publish.go:226`; `web/src/review.tsx:228`, `web/src/host-waits.tsx:63` | **yes** |
| Plan diff: `GET /plans`, `GET /plans/{id}`, `POST /plans` and its replay; the CLI's `plan` and `apply`; the web's change evidence and apply page | `internal/api/plans.go:478`, `:506`, `:525`, `:401`; `cmd/bronzewardctl/plans.go:415`, `cmd/bronzewardctl/apply.go:286`; `web/src/change.tsx:8`, `web/src/apply.tsx:65` | **yes** |
| What one machine gets, `GET /clusters/{id}/configuration?machine=` (§3.1.2, API revision 54) | `internal/api/configuration.go` | **yes**: a caller who is no permitted reader gets no key and no value of the machine's own text |
| Import base summary: no text and no value | `internal/api/importbase.go:29` | stays readable; gains `hidden` |
| Review of a paused ingestion, `GET /ingestions/{id}/review`: the staged text of a run still open, not a stored copy | `internal/api/review.go:30` | no |
| Fragment revisions, and a draft's fragment entries: text a person wrote, into which the value may have been copied | `internal/api/sources.go:59`; `internal/api/drafts.go:102` | no: the server cannot tell that a text holds the value |
| A refused publication's message, in the operation's `error`: it can quote an authored literal as written ([compilation §8.3](compilation.md#83-redaction)) | `internal/api/reads.go:451`; `internal/api/pipeline_build.go:246` | no: the message is stored text with no tie to the revision it quotes |
| Operation events and the machine timeline: a publication or ingestion event carries no input text (§8.3), and the machine entries are served without response text or artifact digest | `internal/api/operations.go:158` | nothing to cover |
| Releases, an adopt plan's baseline, the machine and its position, observations, adoption reads, acts, and every other read of §9.2: identifiers, names, states and records of who did what, with no stored document or configuration text. A hostname or node name that a release or review shows was read from a configuration and stays shown | `internal/api/releases.go:96`; `internal/api/plans.go:153`; `internal/api/position.go:55`; `internal/api/acts.go:19` | nothing to cover |

**What the hide does not do.** It cannot recall an answer already read or a copy
a person made, and it changes nothing in the database's backups or in the secret
provider. It covers one revision: other imports of the machine, and other
machines' imports that hold the same value, as a cluster-wide value would, stay
readable until each is hidden. A later import without the path marked, a drift
adoption included, stores a new copy that is not hidden, and its stored document
and releases are read as any other's (the lead's decision: stated as a limit,
with choice §17.41 unchanged). **A restore to a backup older than the hide
removes the record**: the copy and what is derived from it read as before,
nothing detects this, and the operator hides it again.

**What the operator sees**, on the web and in the CLI, wherever a hidden answer
is shown or refused: "A warden hid this stored copy. The value is still stored:
rotate it. To keep it out of new releases, import the machine again with its path
marked." Where a client would otherwise name redaction, or a configuration that
cannot be compared, as the cause, it says the hide. A hidden diff stays
`withheld: true`, so `apply` still leaves its plan out. Both clients hide a copy:
`bronzewardctl import-base hide` and the web's imported configuration page.

The route, the `hidden` members and the `copy-hidden` rule are API revision 26
(§9.1). §16 lists the tests.

### 3.2.2 Thinning an import base

**Built: the server (API revision 37, §9.1), the command `import-base thin` and
the thinning panel of the imported configuration's page**
([ginsys/bronzeward#1374](https://github.com/ginsys/bronzeward/issues/1374)).
A person who moves shared settings out of a machine's
import base into fragments needs a thinner base beside them. The owner ordered
the equivalence check (§3.2.3) first and an assisted proposal after it (§3.2.4), with no
automatic split ([ginsys/bronzeward#861](https://github.com/ginsys/bronzeward/issues/861)),
and started this specification on 1 December 2026
([ginsys/bronzeward#918](https://github.com/ginsys/bronzeward/issues/918)). The
route below is the campaign lead's decision, not the owner's, which the owner
may reverse **(choice §17.76)**. Here the **root** of a machine is the import base
revision of its `Applied` release (§3.2), and a **thinned revision** is one this
route wrote; its **parent** is the root it was written from.

**The route.** `PUT /drafts/{id}/import-bases/{machine}`, body
`{"remove": [<path>, …]}`: `warden`, human only, with `If-Match`,
`Idempotency-Key` and `Bronzeward-Expected-Epoch` as the draft's other entry
routes take them. It answers `200` with `draft` and `entry`, the entry as
`GET /drafts/{id}` shows an import base entry: `kind`, `machine`, `revision`.
The request holds no configuration and no value: the server derives the new
document from the root, so nothing can be added or changed and no value can be
offered for comparison.

**The paths.** 1 to 256 paths in the syntax of
[compilation §2.2](compilation.md#22-addressing), always read against the root.
Each names a whole document, `doc[<n>]`, or a key of a mapping. Refused,
`422 validation-failed` with `rule: import-base` and the `path`: a path that
names no such node; one inside a list or inside an identified embedded document
(a list is removed whole or kept whole, because composition appends to lists);
one whose node holds a `!bwref` at any depth, **reading aliases as the nodes
they stand for**, so that an alias of a reference, and of a container that holds
one, is a site of that reference too, and an identified embedded document that
holds one is a site of it as well, so that **every site of every reference stays
in the base** (composition protects each site,
[compilation §8.1](compilation.md#81-provenance-by-tracer-composition)); one
that removes an anchor a kept alias uses, on a node or on the key that
carries it; one inside a node an alias stands for, which the alias would lose
too (the campaign lead's choice, 2026-12-17: it refuses more and never less, and keeps every site; a path reads a key by what it spells, an alias of a scalar key included); two paths of one request of which one
holds the other; and a removal that leaves no document. A mapping
that loses its last key stays, empty. A document with no content, nothing or a
comment alone, counts as none for this. The documents keep their order; those
with no content that stand first are not stored
([ginsys/bronzeward#1780](https://github.com/ginsys/bronzeward/issues/1780)), and
the positions in the kept declarations are renumbered. A result that would
itself be over the size or nesting bound of a stored text
([§3.1.2](#a-stored-text-over-a-bound)) is not stored: the route answers
`422 validation-failed` with the rule `text-too-large` or `text-too-deep`,
`machine` and `source`.

**Who may write.** The caller needs `warden` and must also pass the read of the
root's document (§9.2, choice §17.41, and the hide of §3.2.1). One who does not
is answered that read's refusal before any path is looked at, so the route
tells nobody whether a key exists in a document they may not read. A path is
kept nowhere: not in the revision, an act, an event, a log line or the
idempotency record's stored response. The fingerprint is the ordinary SHA-256
(§7.1): every path of a committed request names a key the stored root already
holds. Only a problem document names a path, and only to a caller who passed
the root's read.

**The thinned revision.** An immutable ImportBaseRevision of the machine that
records its parent and holds the derived document, all the parent's reference
rows, the embedded declarations of what remains, the parent's machine role, and
the `warden` as its author. It holds **no baseline ciphertext, no keyed digest,
no configuration digest and no record of a removed hostname**: no node was read
to make it, and a copied digest would let a read say that an apply changes only
the form of what the node holds. §16 lists the readers of those fields. A
release machine compiled on a thinned revision records its form-only verdict
(choice §17.48) as `false` and no content-equal record (choice §17.87). The write reads no provider, starts no ingestion and
creates no secret generation. The `warden` who writes it is its author, so a
plan that they approve is marked `authored-change` for the release that
introduced it, and `authored-reused` for a later one on it (§10.5).

**Who reads it.** Its document is read by whoever may read its parent's by §9.2
and §3.2.1, followed up to the revision an ingestion wrote. A hide on any
revision it descends from hides it, recorded before or after it was written, and
every rule of §3.2.1 about a hidden base applies to it; a hide of a thinned
revision does not hide its parent. `GET /import-base-revisions/{id}` gains
`parent`: the parent's identifier, or `null` for a revision an ingestion wrote.
It is an identifier of the API only, sent under the rule for the root's
document above: the member is left out for a caller who may not read the
parent's document. No page prints it, since no identifier is shown to a person
([ginsys/bronzeward#1357](https://github.com/ginsys/bronzeward/issues/1357)).

**The draft.** The entry takes the machine's one import base slot in the draft:
a later write replaces an earlier one, and the paths of the later one are again
read against the root, so a thinned revision that is not yet `Applied` is never
thinned further. A machine with no `Applied` is refused `409 conflict` with
`rule: no-applied`. A draft that is not open, one with a `queued` or `running`
publish operation, a stale `If-Match` and a machine of another cluster are
refused as for the draft's other entry routes. As with any import base entry, the
only way to remove it is to discard the draft.

**Publication.** For each covered machine whose draft entry is a thinned
revision, the parent must still be the machine's root, at the snapshot and again
in T3. Otherwise the publish operation fails `409 stale-input`, naming the
machine, the parent and the root now: an adoption or a completed operation
changed `Applied`, and publishing would silently undo what it brought. The draft
stays open. A client shows the draft as it was, with the entry, and says that
the configuration it was thinned from is no longer the one applied. It sees the
case before publishing too, when the entry's revision names a `parent` other than
the machine's `applied.importBase`. The person writes the entry again, which
derives from the new root, and publishes.

**Until it is applied.** Once published, the thinned base is what every later
publication of the machine compiles on (§3.2), as long as its parent is still
the machine's root and `Desired` still names it: each later release does, unless
its draft carries an import base of its own. Without this, the next publication
would compile the moved settings from the root and from the fragments at once,
and a list Talos appends to would hold them twice
([ginsys/bronzeward#1687](https://github.com/ginsys/bronzeward/issues/1687)).
When an adoption or an apply of another configuration moves the root, or an
import is published over the split and not adopted, the split no longer counts:
a publication compiles on the root, with whatever fragments the assignment still
selects. A list that they would then compose twice is refused (`list-repeated`,
compilation §6 step 7), and the draft stays open. The way on, in the same draft:
select in a fragment's place one without the entries that would then come
twice, or stop selecting it where nothing else in it is wanted.
So a machine that runs a split leaves it for an adoption and is split again
after it. Until the adoption is recorded, or the import's release is applied,
publish nothing else for this cluster: the next release would leave out the
settings that the fragments held
([ginsys/bronzeward#1696](https://github.com/ginsys/bronzeward/issues/1696)).
A later thinning replaces the earlier one whole, so until the earlier one is
applied it names that one's places too.

**While an apply runs.** While an operation holds the machine, T3 refuses a
draft with a thinned entry `409 scope-busy` (§6.2), and the draft stays open:
the operation's end can move the root, and the release would then hold a split
that no longer counts, with its fragments selected. An apply that has not
started cannot do this: its plan binds the release that was `Desired`, and is
refused once the draft is published (execution and recovery §3.2 comparison 2).

**Taking effect.** The base takes effect on the machine when a release that
carries it becomes `Applied` (§3.2). A thinned base with the moved settings in
fragments can compose the very bytes of the `Applied` artifact, so a
machine's `pendingConvergence`
(§9.3) is also `true` when its `Desired` release's import base for it is a
thinned revision other than its `Applied` release's import base. The ordinary
`apply-config` plan, approval and apply follow. A standing rule does not approve
that plan, nor the plan of a later release on the same split, because its import
base is not the `Applied` one (§10.3.3): a person approves until one is applied.
`POST /plans` refuses an `adopt` plan for a release whose import base for the
machine is a thinned revision, `409 conflict` with `rule: thinned-import-base`:
an adoption records that the node holds an imported document, and no node was
read for this one.

**Limits.** A secret cannot move into a shared fragment, because every reference
stays. What Talos does on an apply of the configuration it already runs was not
measured (execution and recovery). The tests of §13.7 cover the server and
the two clients; no execution of a thinned base on a node has been run.

### 3.2.3 The equivalence check

**Decided** (owner, 1 December 2026;
[ginsys/bronzeward#918](https://github.com/ginsys/bronzeward/issues/918)): the
check **never opens a key** (answer "A" at 14:41 CET to whether to switch to
such a check), **anyone who can read every text it compares may use it, and it
may be built now** (answer "A" at 15:00 CET to who may use the key-free check).
**Built (API revision 34, §9.1): the server, `bronzewardctl release compare` and the
review page of the web console.** Since API revision 37 a thinned revision of
§3.2.2 whose parent is the `Applied` release's import base passes the
`import-base` reason too. The rest of this section is the
campaign lead's decisions and this contract's, not the owner's, which the owner
may reverse **(choice §17.75)**.

The check compares the configuration texts of a published release with those of
a machine's `Applied` release. It composes both with a stand-in wherever a key
stands, and says whether the two results are the same
([compilation §6.2](compilation.md#62-equivalence-of-two-configurations)).
It reads, resolves and compares no secret value, makes no provider request and
dials no node.

**`same` is about the texts. It never says what the machine receives or runs.**
No value is read, no release artifact is opened or compared by digest, and
nothing the node holds is looked at. A person may wrongly trust `same` for more
than that: the owner opened the check to every reader of the texts with this risk
named. A client states it beside the verdict.

**The route.** `POST /releases/{id}/machines/{m}/equivalence-checks`: a person
who passes the reads below, never a service. No body, query, `If-Match`,
`Idempotency-Key` or `Bronzeward-Expected-Epoch`. Every answer, a refusal
included, is `Cache-Control: no-store`. An unknown release or machine, and a
release that does not cover the machine, are `404 not-found`. While the
machine's scope is pre-restore unaccounted it is refused
`409 recovery-mode-active`, as plan creation is.

**Who may ask: whoever may read every text compared.** The caller needs a role
that reads fragment revisions, which every role does, for every cluster the
releases' sources belong to where grants have a scope (§10.6). The document of
an import base is not read by every role (§9.2, choice §17.41, the hide of
§3.2.1, and §3.2.2 for a thinned one): where the machine has an `Applied`, the
caller must pass that read for the `Applied` release's import base and for the
checked release's, and is otherwise answered that read's refusal, before any
reason is decided. So a verdict and a difference's path come only from texts the
caller may already read.

**The answer**, `200`: `release`, `machine`, `applied` (the machine's `Applied`
release that was compared, or `null`) and `verdict`:

- `same`: the two compositions are equal.
- `not-same`, with `differences`, each `kind`, `name` and `path`: they differ,
  and every difference is between plain texts.
- `cannot-decide`, with `reason`. It is not a `same`. With the reason
  `key-differs` it carries `differences` too.

A difference has no member for a value. What its `kind`, `name` and `path` can
show of a secret that nobody marked is
[compilation §6.2](compilation.md#62-equivalence-of-two-configurations)'s.
The `kind` and `name` are the composed document's own `kind` and `name` members:
both are empty for the `v1alpha1` document, which has neither.

**Reasons.** The first that holds is the `reason`:

| Reason | Holds when |
| --- | --- |
| `no-applied` | the machine has no `Applied` |
| `import-base` | the release's import base for the machine is neither the `Applied` release's nor a thinned revision whose parent is it (§3.2.2) |
| `renderer` | either release records a target contract the running build does not compose (compilation §10.2) |
| `unsupported-reference` | on either side, composition would touch a key, or a reference is one a stand-in cannot stand for (compilation §6.2, "Which compositions are decided") |
| `not-composed` | a side does not compose with the stand-ins (one that holds a merge key beside a key that is not a plain string, a null key, or a document that the library would drop, never does, compilation §6 step 5), its layers set a key that a node merges otherwise than the running build's library, compilation §6.2 cannot compare the two results, a stored text of a side is over a bound (§3.1.2, API revision 60), or the deadline passes |
| `key-differs` | the two compositions differ and a differing node holds a stand-in |

The first three are decided from stored records before anything is composed.
`unsupported-reference` takes the texts and, for each side, one composition with
stand-ins, that of its import base alone, which shows each key's field
(compilation §6.2). The conditions on the texts are decided first; where that
composition fails, the reason is `not-composed`.

**Composing both.** In one transaction the server reads the caller's roles and
document reads, the machine's `Applied`, and what both releases record. Each side
is then composed from what its release records: the import base revision, the
source revisions in their order, the platform mode, the hostname source and name,
the renderer contract, and the dependency records, which name each key's version
without reading it. **Both sides are composed by the running build's machinery
module**, whichever one published them, so `same` means the same under this
server's library (compilation §6.2, choice §16.55 there). Both releases are
immutable, so nothing is read again. The
answer names the `Applied` release it compared.

**Where it runs.** In the serving process, while the request waits, within 60 s
of the start of its handler. There is no operation, job or event. No machinery
message is served. **The check writes nothing**: no verdict, reason, difference
or configuration is stored or logged, and there is no act, since the check
changes nothing and opens no secret. What authentication records for any request
stands, this one's included: it ends the approval rules of an author whose roles
lack `warden` (§10.3.3).

**Not a gate.** Nothing reads the verdict: publication, planning, approval,
standing rules and apply are unchanged by it, and a person can approve without
asking. The person who wants the answer asks; if the machine's `Applied` changes
afterwards, the answer was about the old one, and they ask again. Clients keep
the verdict out of URLs, browser storage and logs.

**What the check does not do.**

- **It says nothing about what the machine receives or runs.** It does not show
  that composing with stand-ins reproduces either release's artifact. It does not
  see drift, an apply in flight, a machine that has not converged, or a secret
  replaced at the provider under the same version after the later release was
  published.
- It runs two of a publication's own checks: this build composes the contract,
  and no key is set that a node of it merges otherwise (compilation §10.2,
  `contract-merge`). Composing itself also refuses a mapping of the rule
  `merge-key`, a null key, and a document that the library would drop, as a publication's
  does (compilation §6 step 5). It runs none of
  the others (compilation §6 steps 3, 7 and 8); both releases passed them when
  they were published.
- A secret cannot move into a shared fragment, because the thinner base keeps
  every reference (§3.2.2). Two different keys are `cannot-decide` even where
  they hold equal values, and so is a literal written where a key stood.
- **Some machines are always `cannot-decide`**: one with a reference in any
  fragment, such as a shared registry password, and one whose fragments write at
  a key of its import base, above it other than as a plain mapping, or into a
  list on the way to it (compilation §6.2, "Which compositions are decided").
- **That `same` is never wrong is argued, not proven.** The argument is a reading
  of the machinery's merge code, supported by a probe, and two ways an earlier
  rule answered `same` wrongly were found by reading (compilation §6.2).
- **It does not compare what two library versions make of one text.** A release
  another module version published is composed again under the running build's,
  so a `same` says nothing of a difference that comes from the versions alone.
  The known ones, keys a v1.14 node merges otherwise, are not decided: under a
  newer library the answer is `cannot-decide` (`not-composed`) while either of the
  two releases sets such a key twice in a way that the node and the library merge
  to different values. Where it is the checked one, another release that does not
  can be checked; where it is the `Applied` one, only applying such a release ends
  it.
  The plan's diff shows what that apply changes before the approval, except where
  the diff is withheld or both values are masked: then nothing here shows it. A
  merge difference nobody has listed can still give a wrong `same`.
- **A machine applied on a file import is checked only by a person who may read
  its document**: the one who imported it and continued its review
  (choice §17.41). Nobody else can ask about it, and nobody can where the claim
  records no source.
- E3 can refuse a refactoring that is in fact equivalent (compilation §6.2).
- Nothing here is built. The evidence is a probe of the method, with its limits
  in compilation §6.2.

### 3.2.4 Proposing shared fragments

**Built on the server since API revision 39** (ginsys/bronzeward#919,
ginsys/bronzeward#1385; choice §17.79); the console and `bronzewardctl` show and accept
proposals (operator experience §5.11, ginsys/bronzeward#1385). A person who
imported a cluster asks which settings its machines repeat, sees fragments that
would carry them with the check's verdict for each machine, and accepts some of
them into a draft. Which settings, what never moves and the projected verdict are
[compilation §6.3](compilation.md#63-proposing-shared-settings)'s
**(choice §16.44)**. **Everything here is decided by the campaign lead on
2026-12-02; the owner may reverse it.** The owner's order (check, then an
assisted proposal, no automatic split,
[ginsys/bronzeward#861](https://github.com/ginsys/bronzeward/issues/861)) is
kept: **nothing changes a base unless a person accepts**, and what is accepted
is a draft entry, which changes nothing on a machine until it is published,
planned and approved. **No key is opened**: every reference stays in the base it
stands in (§3.2.2).

**Reading proposals.** `GET /clusters/{id}/proposals`, no query, no ETag. It is a
request, not an operation, like the read by place (§3.1.2): it stores nothing, records
no act and writes none of its answer to a log; every answer, a refusal included,
is `Cache-Control: no-store`. **It has a deadline of 20 s from the start of its
handler**, below the 30 s both clients allow for response headers (client
contracts §8.4 item 8), so a read that runs to its deadline is still answered
and shown; the figure is not measured. **Only a verdict depends on the clock**: a
machine whose verdict is not decided by then is left out with the reason
`not-composed`, which the deadline caused. The groups and the fingerprint are of
stored inputs alone (below), so a deadline that passes while they are being read
is no partial answer: the read is `503 dependency-unavailable` with `rule:
deadline`, retryable, and stores nothing. A machine whose `Applied` release
records a contract the running build does not compose is `cannot-decide` with
the reason `not-composed` (compilation §6.3). An unknown cluster is `404
not-found`; while a
machine's scope is pre-restore unaccounted the machine is left out with the
reason `recovery-mode-active`.

**Who may read.** `author`, human only: a service is refused, as it may not read
a base's document (§9.2). For each machine the caller must pass every check of
`GET /import-base-revisions/{id}/document` (§9.2, choice §17.41) for the root of
its `Applied` release, a hidden one included (§3.2.1). A machine that fails them
is **left out with the reason `not-readable`**, named and never explained further:
the reason shows nothing that the revision's summary does not show to any
`author` (§9.2). The proposal is built from the roots the caller passes, so a
person reads a fragment only from texts they may already read. Where grants have
a scope (§10.6), whatever narrows the document read narrows the proposal with
no further rule.

**A machine is also left out** with the reason `release-waits` when its
`Desired` release is not its `Applied` one, with the reason `assignment-full`
when its assignment selects so many names that one fragment for each group the
machine belongs to (at most two: the group of all machines and its role's)
would take it past the 256 names one may select (§3.1), **whether or not a
proposal is offered for those groups**, so that the reason rests on stored
inputs alone, and with a verdict and reason where compilation §6.3 leaves it
out. The projection is of the `Applied` release's record, so a later change of
what a publication reads (a rename, a fragment head another draft advanced, a
first key supplied again) is not in it: the check after publication, which is
the verdict of record, can answer differently (compilation §6.3).

**The answer**, `200`:

| Member | Content |
| --- | --- |
| `cluster`, `fingerprint` | the cluster's identifier, and the ordinary SHA-256 (§7.1) of **stored inputs only**, each read from a record or from the caller's own reads and none an outcome of composing or of a deadline: for every machine it read, included or left out, the identifier of its root and of its `Applied` release, its stored role, whether its `Desired` release is its `Applied` one, its scope's recovery state, whether the caller may read its root, and the count of names its assignment selects; and each **group's** default name, layer, role and machines (the ones its settings were classed over), whether or not a proposal is offered for the group. A reason that is a function of these (`not-readable`, `release-waits`, `assignment-full`, `no-applied`, `recovery-mode-active`) is therefore in it by its inputs, and a group's text, whether it has a common leaf and whether it fits are functions of the roots and need no composing. **It holds no text and no digest of text**, since the roots fix the text, so a fingerprint a pipe keeps lets nobody test a guess about a base's content; and **it holds no verdict and no reason that composing decided**, `not-composed` for time included, so the same inputs give the same fingerprint however slow the read was. The acceptance names it |
| `proposals` | each with `name` (the default one), `layer` (`cluster` or `role`), `role` (`controlplane`, `worker` or `null`), `document` (the fragment's whole text, which holds no reference and no field the machinery marks secret: compilation §6.3), `covers` (each machine with its projected `verdict`, always `same`), and `leftOut` (each machine of the group that is not covered, with `verdict`, `reason` and, for `not-same`, `differences` as §3.2.3 gives them; and `with`, the default name of the proposal for all, where the machine is covered by that one, covered by this role's alone, and left out because the pair of both is not `same`: the verdict, reason and differences are then the pair's, and the machine is in no other way left out of the proposal for all) |
| `leftOut` | each machine in no group, with `reason`: `not-readable`, `release-waits`, `assignment-full`, `no-applied`, `recovery-mode-active`, `not-composed` |
| `notOffered` | each group with no proposal, with `why`: `one-machine`, `nothing-common`, `too-large`, or `none-covered` (fewer than two machines were `same`), and, as a proposal's has, its `leftOut`: every machine of the group that was left out, with `verdict` and `reason`. So a machine left out of a proposal that is not offered is still told why |

**`projected` is a label and a limit.** Every verdict in the answer is
**projected**: it is the check's comparison, run on the proposed result against
the machine's `Applied` release, never on a release (compilation §6.3). It says
what §3.2.3 says of `same`, that it is about texts and never what the machine
receives or runs. A client says both beside every verdict. After publication the
person asks the check itself (§3.2.3); its answer is the verdict of record.

**What the person reads, and who else will.** The `document` is shown whole
before anything is accepted. Once accepted it is a fragment, which every role
reads (§9.1, the accepted limit of
[ginsys/bronzeward#974](https://github.com/ginsys/bronzeward/issues/974)).
**No role gains a read of any import base's text:** whoever accepts passes the
document read of every root the proposal used and holds `warden`, which includes
`author`, who can write the same fragment by hand with `PUT /drafts/{id}/fragments/{name}`
(§9.2). What changes is who reads the moved text afterwards. **A secret in a
field the machinery does not mark and nothing references can be in it**
(compilation §8.4): the proposal moves it like any other common leaf, and a
client says this beside the text. A field the machinery marks secret never moves.

**Accepting.** `POST /drafts/{id}/proposal-acceptances`: `warden`, human only,
with `If-Match`, `Idempotency-Key` and `Bronzeward-Expected-Epoch` as the draft's
other entry routes take them. Body: `fingerprint` and `accept`, 1 to 3 items of
`proposal` (the answer's default `name`, each named once: a proposal selected
twice would put two copies of its fragment, which appends a list twice, and is
`422 validation-failed` with `rule: proposal`), `name` (the fragment's name,
which the person may change) and `machines` (the machines the answer showed as
covered by that proposal, at least two, each in the proposal's group, else `422`
with `rule: machines`: which machines are covered depends on composing, and so
on time, so the person's own list is what is accepted and what the rebuild
checks). It holds no configuration, no path and no value: the
server derives every entry, so nothing can be added and a refusal cannot confirm
a guess. In one transaction it:

1. reads the caller's roles and document reads, then the draft (open, the
   cluster's, its revision equal to `If-Match`, no `queued` or `running` publish
   operation);
2. makes the same groups and fragments again from the roots it now reads,
   **under the caller's own reads**, and refuses `409 stale-input`, naming the
   cluster and no text, when the fingerprint is not the one of that answer, a
   named proposal's group has no fragment that can be built (no common leaf, or
   too large: neither needs composing), or a machine named in the body is no
   longer `same` for its proposal (the rebuild composes exactly the named
   machines, **in the combination it names**: a machine in two accepted proposals
   is composed with both fragments, and is `same` only for that pair), or the
   head of a named machine's assignment is no longer the one its `Applied`
   release records (a selection written since, which the fragment's position
   would then be judged against): an
   adoption or a re-import (a new root or `Applied` release), a role change, a
   release, or a hide that narrows what this caller may read moved what was
   shown. A hide that this caller may read through changes nothing the answer
   rests on, and so does not make it stale. **The rebuild has a deadline of its
   own, 20 s from the start of its handler**, and composes only the machines the
   body names, since the fingerprint needs no composition. A
   rebuild that does not finish is answered `503 dependency-unavailable` with
   `rule: deadline`, retryable, and writes nothing: it is not a stale input,
   because nothing moved;
3. refuses `409 conflict` with `rule: draft-not-clean` when the draft holds **any
   entry at all**, and `409 conflict` with `rule: name-taken` when the cluster's
   view of a chosen name has a head, or a current profile of that view (its own
   head, or one it adopted) that the assignment of some machine of the cluster
   selects pins a revision of the name (the release would compose two revisions of it, which publication
   refuses as `library-pin-conflict`; a profile no machine selects composes
   nothing, so its pin reserves no name). A person starts from an empty draft, or
   discards one. The rule is that wide because an entry the draft already holds
   for a fragment or profile a covered machine selects, for its assignment or
   for a library name changes what is published beyond the proposal, and a later
   write to a machine's one import base slot replaces an earlier one (§3.2.2);
4. writes, all or nothing: each accepted fragment as a cluster-scope entry in its
   layer with no base (its name is new: the entry records the absence step 3
   found, so a head published since is stale at publication and is never
   overwritten), as an ordinary fragment write whose text
   holds nothing for extraction to move; for each machine the body names one
   thinned import base entry (§3.2.2), made from the union of the leaves of every
   accepted proposal that names it; and for each such machine one assignment
   entry, the selections of its current assignment plus the new fragments in
   their layers, each **first among the assignment's own fragments of its
   layer** (compilation §6.3), which is the position the verdict was made for.

A name that is not valid for a fragment or two equal names are `422
validation-failed` with `rule: name`. The answer is `200` with `draft` and
`entries` as `GET /drafts/{id}` shows them, **each fragment entry with its
`document` left out**: the idempotency record keeps the response body (§7.1),
and the proposal's text must not be stored a second time. A person reads a
fragment's text from its revision, as for any fragment. The act (§10.5) records the
accepted fragment names and the machines and holds no path and no text. A draft
that is not open, a stale `If-Match` and a cluster other than the draft's are
refused as for the draft's other entry routes. Nothing is stored beyond those
entries: no proposal, no verdict.

**After accepting.** A draft with these entries is published, planned and approved
as any other: `pendingConvergence`, the refusal of an `adopt` plan on a thinned
base, and that no standing rule approves the first apply are §3.2.2's. The
person then asks the check (§3.2.3) for each covered machine. It is not a gate:
nothing reads either verdict, and the person can approve without asking.

**What this does not do.** It opens no key and reads no node. It proposes no
profile, nothing for another cluster and no library entry. It never changes a
machine's base on its own. It does not say that a proposal is a good split, only
that its texts compose the same as the applied release's, as far as §6.2's
argument goes: a machine with a key in any fragment is never decided and is left
out, and a secret held by a reference never moves, while an unmarked one in text
does (compilation §6.3). The server's part is built, and so are its clients
(ginsys/bronzeward#1385), the check's (ginsys/bronzeward#1373) and thinning's
(ginsys/bronzeward#1374).

### 3.2.5 The document kinds a cluster's machines set

**Decided** by the campaign lead for ginsys/bronzeward#1543 (the plan's
rulings D3 and D4 and the limit of its second ruling, 21 December 2026); the
owner may reverse it. The kind chooser of a new document marks the kinds the
cluster's machines already set, so a person does not write a second document of
a kind a machine already has.

**What is stored.** An import base revision records `document_kinds`, read from
its document when it is written, by the import and by thinning alike (§3.2.2: a
thinned revision records its own document's kinds, so thinning away a whole
document removes that kind): `{"kinds": [...], "legacy": ...}`, the `kind` of
each document that has one, sorted and once each, and whether a document is the
legacy configuration: it has no `kind` and one of that configuration's own
top-level keys (`machine`, `cluster`, `debug` or `persist`). That is narrower
than the decoder's rule, which also reads `apiVersion: v1alpha1` with no `kind`
as that configuration: a document whose `kind` thinning removed marks nothing
here. A `kind`
that is not a string sets no kind; text that does not parse sets nothing and
refuses nothing. It is names only: no value, reference or document text. A revision that recorded none (one
written before the column) sets none, and nothing backfills it.

**Reading them.** `GET /clusters/{id}/document-kinds` (API revision 48), no
query, no ETag, `Cache-Control: no-store`, any role on the cluster (`viewer`
and above, a service included), whose answer is `{"kinds": [...], "legacy":
...}`: the sorted union over the cluster's machines of the kinds recorded on the
newest import base revision written for each machine, published or not, by the
rule the machine's role uses (§3.2). An unknown cluster, or an identifier that
is not a cluster's, is `404 not-found`.

**It reads no stored copy.** The route selects the recorded column and never a
`document`, so the three refusals of the document read (not the importer, not
reviewed, copy hidden; §9.2) cannot arise and none is bypassed. A copy a warden
hid still counts: a kind's name is not the document, and the hide narrows who
reads text (§3.2.1). This route gives any role on the cluster kind names, and no more.
The read by place (§3.1.2) names more keys, and only those that a release's
review shows already.

**What it does not say.** Only the machines' import bases count. A kind that a
fragment, a profile or an assignment sets is not here: it says what the
machines already have, as imported, and not what a release composes. A kind
set on a machine but not yet published counts, because the newest revision does.

#### 3.2.6 The machines that leave an image unnamed

`GET /clusters/{id}/unnamed-images` (API revision 76), no query, no ETag,
`Cache-Control: no-store`, any role on the cluster (`viewer` and above, a
service included), says which machines leave a Kubernetes image to the default
of their Talos ([compilation §10.2](compilation.md#102-pinning-and-refusals),
[ginsys/bronzeward#1212](https://github.com/ginsys/bronzeward/issues/1212)):
`{"unnamed": [{"id", "name", "images"}], "unreadable": [{"id", "name"}]}`, each
list ordered by the machine's id, `images` naming the components left unnamed.

A machine is judged on what it holds, which is what a Talos upgrade outside
Bronzeward would meet: its Applied release where an apply set it, the import
base of that release where an adoption did (an adoption sends the machine
nothing, [execution §6.3](execution-recovery.md#63-adopt)), and before either
its newest import. A name that is saved, imported or published and not
applied has not reached the machine. A machine with no release and no import has
no configuration and is in neither list. One whose configuration cannot be read,
an Applied release with no redacted configuration among them, is in
`unreadable`: it is not known to name its images. An unknown cluster, or an
identifier that is not a cluster's, is `404 not-found` to a caller with a role
everywhere; a caller whose roles are on single clusters gets `403 forbidden` for
it, as for a cluster that caller has no role on.

The read takes the redacted configuration of the release, or the sanitized text
of the import, and answers machines and component names only: no image, value or
document text. It is the same for every role on the cluster, and a hidden copy
or an unreviewed import still counts, as for §3.2.5.

### 3.3 Talos access

Design: [§7.1](../design/Talos_Configuration_and_Machine_Management_Design.md#71-responsibility-split-and-secret-ingress),
[§13.1](../design/Talos_Configuration_and_Machine_Management_Design.md#131-trust-boundaries),
[§13.2](../design/Talos_Configuration_and_Machine_Management_Design.md#132-provider-access-separation).

Reading a node needs two things: where to reach it and a credential it accepts.
They are held apart **(choice §17.29)**.

- **The endpoint is per machine, in the database.** `POST /machines` requires
  `talosEndpoint`: an IP literal (an IPv6 literal in brackets), with an
  optional port from 1 to 65535, `50000` when absent; no DNS name, scheme,
  path, user part or whitespace. A name is refused because it can resolve to
  another node between the observation that checks the node's identity and the
  attempt that sends the request, each on its own connection, and a node
  dialled without `node` metadata answers for itself. An IP address can move
  too, as a shared virtual IP does, so the attempt also compares the identity on
  the connection it sends on (execution and recovery §3.5). The endpoint is only dialled: every request
  to the node goes to it and carries no `node` or `nodes` routing metadata,
  so the node dialled answers for itself and no apid forwards it (execution
  and recovery §3.5, choice §10.9 there). Talos compares `node` metadata with
  a node's own bare addresses and refuses what a worker does not recognise
  ("no request forwarding", `internal/app/apid/pkg/director/director.go` at
  v1.13.6), so a value with a port or a DNS alias would fail there. A plan
  binds the endpoint current at its creation as its route, and every
  observation taken for that plan or its operation (execution and recovery
  §4.1) dials that route, never the machine's current endpoint, so the
  identity it reads is that of the node the request will reach. An
  observation taken for no plan, and a `source: machine` ingestion, dial the
  current endpoint; each records the endpoint it dialled.
  `POST /machines/{id}/talos-endpoints` replaces it (an address change, or one
  entered wrongly at inventory, which the identity key's index would otherwise
  leave unrecoverable): under the machine row `FOR NO KEY UPDATE` (T11), it records a
  MachineEndpointChange, an endpoint-change entry on the machine's timeline
  holding the previous and new endpoint, who and role (execution and recovery
  §4.1, read through `GET /machines/{id}/timeline`), and its act (§10.5) in one
  transaction. An endpoint outside that grammar is a malformed body,
  `400 invalid-request`, on either route, with nothing committed. It changes no existing plan, whose route stays
  the one it bound. Like inventory, it is accepted installation-wide in
  recovery mode (§12.2): it changes nothing on a machine, and a restored
  endpoint may be the one that no longer answers. The column is `NOT NULL`:
  every machine has an endpoint. **One read takes a name: `POST /discoveries`
  (§9.2).** It stores no endpoint, reads a cluster once and answers each
  member's address, so a name cannot move between a check and a request: the
  server resolves the name once under the call's deadline and the key read, the
  signing and the first reads of the cluster all go to the address it got; the
  walk then dials each member at every address the cluster's member list gives
  for it, at most eight at a time (**choice §17.46**). **An address the control-plane members
  share is not a member's own (API revision 29).** It is *shared* when a control-plane member
  reports an IP literal as the host of its cluster endpoint (`KubePrismEndpoints`) or when two
  or more members list it, an IPv4-mapped IPv6 spelling counting as the IPv4 address and a
  repeated address once. A member is told apart when it lists one address that no other member
  lists and that is not the cluster's endpoint (unless the cluster has one control-plane member),
  or exactly one of its addresses is not shared and that one answered as it; where an address
  answered in any other case the answer marks it `addressUncertain` and lists every address it
  listed with whether it answered as that member, so that a person chooses, and the walk's
  `address` is only a suggestion. The order of the list decides nothing. A first key and a machine
  keep the IP literal rule above, and no name is stored anywhere. **A name's
  certificate check is against the name, as `talosctl` does with the same
  file:** the connection goes to the address the name resolved to, and the
  node's certificate is checked against the name, not the address. The cluster's
  certificate authority is still the only trust anchor and the dial target is
  still the one address, so the check is no looser and ginsys/bronzeward#1009
  stays as it was. The cost is that a name endpoint needs the name among the
  nodes' certificate names (`machine.certSANs`, which a load balancer's or a
  virtual IP's name needs anyway for `talosctl`); where it is not, the read is
  refused as any unreachable endpoint is, and the operator adds the name to the
  control-plane machines' `certSANs` or gives a control-plane node's address,
  whose check is unchanged (the address against the node's addresses and
  `certSANs`). The members are dialled at member-list addresses with no name,
  so each is checked against its own address. Alternatives: check the resolved
  address, which refuses a name that `talosctl` accepts and was the first
  design; resolve on every dial, which brings back the move between a check
  and a request; keep the IP literal rule for the read too, which asks a person
  to look up what the talosconfig already says.
- **The credential is a certificate Bronzeward signs per use, from the
  cluster's Talos CA key held in the provider** (§3.4; reverses the
  operator-written talosconfig of the decision of 21 October 2026, design §13.2).
  Talos authorizes a client certificate signed by the cluster's own certificate
  authority, so one credential reaches every node of the cluster (design §13.1,
  "cluster-specific credentials"); a per-machine credential would be the same
  one copied. Each cluster's `os` CA is the KV v2 secret
  `secret/data/access/talos-ca/<cluster id>`, data
  `{"ca": "<certificate PEM>", "key": "<private key PEM>"}`, written only by the
  signer identity when a first key supplies it (§3.4) and replaced the same way.
  Its path is derived from the cluster's id and no request names it, so no
  request can point a read at another secret. No operator writes it with the
  provider's tooling: a first key is the only way in. No
  Bronzeward identity lists or deletes the key at this path, and none but the
  signer and the compiler (below) reads it. That is a claim about
  the path and the signer's copy, not that the value reaches no other process:
  an `os:admin` machine configuration
  read, which the ingestion and the executor make with certificates the signer
  signs for them (§3.4, "What it signs"), carries
  `machine.ca.key` in its answer. The ingestion does not extract it into a
  generation: it offers it to the signer for a match check and stores a typed
  reference to the path (compilation §2.3 step 3a, choice §17.51), the
  executor's observations and dispatches are held to the scan of compilation §15
  for the key and the client key (§16), and a leaked `os:admin` certificate can
  read the key (§3.4, "Expiry is the only revocation"). The normal API never carries a secret value (compilation §1)
  except the first-key route of §3.4, which extracts the key before anything is
  persisted (design §7.1). `internal/talos/discover` stays a read-only package with its
  own dial and source guard, and the reader of the machine configuration and the
  apply path stay out of the CLI (client contracts, "Excluded").
  Beside the CA key, the rest of the cluster's Talos secrets set is the KV v2 secret
  `secret/data/access/talos-secrets/<cluster id>`, written by the signer identity
  with the key (§3.4, "The whole secrets set"). It is a path of its own because the
  compiler reads the CA key's path and must not read the set, and no policy but
  the signer's grants it.
- **Who uses it.** The signer identity alone reads the CA key to sign, at use:
  the version the cluster's latest first-key act names, never "latest" (§3.4)
  (the compiler's read, to render the key, is the next bullet). The ingestion identity, for a `source: machine` ingestion,
  and the executor identity, for its observations and dispatch (execution and
  recovery §3.1 item 2), each ask the signer for a certificate and record the
  access's identity, never a value: the CA key's path, version and
  `created_time`, and the certificate's serial and `NotAfter`. The key version
  number alone is not an identity: deleting the path's metadata,
  or a provider restore, and writing again issues the same path and version for
  other bytes, which is why compilation §9 and dependency monitor choice §11.13
  identify a KV version by its `created_time` too. A dispatch obtains one
  certificate before its evidence observation, signed with a lifetime that
  covers the observation, the use-time check and the attempt (§3.4): that
  observation, the use-time check's record and the attempt made on that
  evidence use that one certificate and one CA key version, so a replacement of
  the key between them cannot change the credential the request carries, and a
  credential Talos refuses fails the observation before anything is committed.
  A retry gathers new evidence (execution and recovery §3.3), which obtains a
  new certificate from the key version the latest first-key act names by then,
  and the retry's attempt uses it: each certificate binds one evidence
  observation and the attempt made on it, so a key replacement recorded before
  a retry is picked up by that retry. An
  attempt made again after its attempt transaction failed obtains a certificate
  again too, with a new serial, so comparison 3 (the evidence's certificate
  serial must be the attempt's) always refuses it and the operation is observed
  again, with the new certificate, before anything is sent. An ingestion records it,
  with the endpoint dialled, as an event of its `ingest` operation (T7, read
  through `GET /operations/{id}/events`), committed once the read returns a
  version and before the node is dialled, so it is kept whether the
  ingestion then succeeds or fails; a read that returns no version records
  none, and the terminal event carries its cause. The executor records it on
  each observation and use-time check (execution and recovery §4.1). The path is disjoint from the secret generations
  under `secret/data/gen/*`, so the ingestion identity still never reads what
  it creates (compilation §1, choice §16.1 there). The dependency monitor and
  the normal API cannot read it, and the compiler reads it only as the next
  bullet says. The presence answer
  below reads only its metadata, with the access-presence identity alone; the
  metadata identity's `secret/metadata/*` grant (dependency monitor §4) reaches
  the same metadata, and the monitor requests it for the version a
  `talos-ca-key` reference pinned (compilation §6 step 3), and for no other
  version of the path (choice §17.42, choice §17.51).
- **The compiler's read, and the signer's match check** (**choice §17.51**).
  Two uses besides signing, neither of which gives an application identity a
  key at rest.
  - *The compiler* holds `read` on `secret/data/access/talos-ca/*` and no other
    capability on it: no `list`, no metadata, no write, no delete. A
    publication reads the exact version its pin recorded (compilation §6
    steps 2 and 4), only for a `talos-ca-key` reference, to place the key in
    the rendered control plane configuration, which Talos refuses without it.
    The path is built from the cluster of the machine being compiled and no
    request names it. A grant on `talos-ca/*` still reaches every cluster's
    path, so holding the compiler to its own cluster's is the application's
    bound, as it is for the signer (§3.4); tenancy stays excluded. A compiler
    without the grant, or a sealed or silent provider, fails the read and the
    publication is refused (compilation §13), with nothing published. The
    publication records the path, version and `created_time`, never a value.
  - *The signer* compares a value an ingestion offers, as PEM text byte for
    byte, with the key version the cluster's latest first-key act names, and
    answers `match`, `mismatch`, `no
    key` or `unreadable`: it returns, stores and logs no value and no digest of
    one (compilation §2.3 step 3a). It needs no further grant, since it reads
    the path already. The ingestion identity still never reads it: it hands the
    signer a value and receives a verdict.

  Which identity writes and reads each location:

  | Location | Writes | Reads |
  | --- | --- | --- |
  | `secret/data/access/talos-ca/<cluster id>` | signer (`create`, `update`; a first key) | signer (signing, match check), compiler (the render) |
  | `secret/metadata/access/talos-ca/*` | none | access-presence (presence), metadata (the version a `talos-ca-key` reference pinned) |
  | `secret/data/access/talos-secrets/<cluster id>` | signer (`create`, `update`; a first key) | signer (the version the next write is checked against; no part is used yet) |
  | `secret/data/gen/*` | ingestion (`create`, never replace) | compiler |
  | `secret/metadata/gen/*` | none | orphan-report (`list`, `read`), metadata |

  The ingestion, executor and normal API identities read none of the five, and
  no identity lists or deletes the first (the signer has neither, §3.4).
- **What it can do.** Reading a node's machine configuration needs the
  `os:admin` Talos role, as observed on the fixture (`internal/talos`
  `TestLiveRoleProbe`, Talos v1.14.5, recorded in the fixture README and the same as on v1.13.6:
  `os:reader` and `os:operator` read the version but are refused the
  `MachineConfig` resource with `PermissionDenied`). The probe reports those denials but
  asserts only that `os:admin` reads, so the claim rests on that observation
  until the probe asserts the denial code for both roles (§16). The same certificate can apply, reboot and
  reset; Talos cannot express a read-only grant for it. The bound on what
  ingestion does with it is the application's read-only Talos client, whose
  source is held to an allowlist of machinery calls by test. The executor
  holds two clients built from it: every observation, with or without a plan
  (`drift`, `restoration` and `recovery` have none), goes through the same
  read-only client, so it needs no approved plan; the client that sends a
  mutating request is used only by dispatch, after execution and recovery
  §3.1's approval check, which also gates artifact decryption (design §13.1,
  owner decision 2 October 2026). The provider cannot tell these uses apart:
  the executor can obtain a certificate from the signer at any time (it holds no
  provider read of the CA key), and the bound is the application's, as for
  ingestion.
- **What is used.** Only the cluster's CA certificate and the signed client
  certificate and key. The client dials only the endpoint chosen above (the
  machine's, or the plan's route) and sends no `node` metadata. The talosconfig
  a first key may arrive as (§3.4) is read once, for its own client certificate
  and CA certificate, and dials only the request's `endpoint`: its own endpoints
  are ignored. It is never a credential Bronzeward keeps.
- **What is kept.** The code holds the CA key in memory in these places, in
  each while it uses it and none longer: the signer, while it signs and while
  it makes the match check of an ingestion; the compiler, while it renders a
  control plane configuration (§3.3); the ingestion and the executor, in the answer of an
  `os:admin` machine configuration read, which carries `machine.ca.key`
  (above); a first-key supply, which holds the key it extracts from the
  supplied document and reads the cluster's previous key whole, the latest
  version, with the signer identity, to learn the version its check-and-set
  write names (§3.4); and a discovery (§9.2), which extracts the key from the
  supplied document and drops it with the request. It is stored in three places
  the application does not hold in clear: the signer's path in the provider, the
  encrypted baseline of an imported configuration (compilation §2.3 step 8) and
  the rendered configuration and its encrypted artifact (compilation §11). The
  signed certificate and key live only in the memory of the process
  that obtained them, for the use they were signed for: an ingestion; one observation outside a
  dispatch's evidence-and-attempt pair (`drift`, `restoration`, `recovery`
  or `completion`, which may follow the last attempt); or an evidence
  observation and the attempt made on it. A first-key supply's try at its
  endpoint and a discovery's read of a cluster use certificates signed in the
  same request from the supplied document's key, held in memory alone. A
  certificate is discarded when that use ends
  or is abandoned, and no Talos connection outlives the certificate: it is
  closed at or before `NotAfter`; a retry obtains a certificate afresh (above).
  Neither the key nor the certificate is stored in the database, logged,
  returned or quoted in an error (compilation §13), or written to a file: no
  client is given either as a file path.
- **Identity before use.** Before using a configuration read for ingestion, the
  ingestion reads the node's SMBIOS UUID, Talos node ID and Talos cluster ID
  on the same connection and compares them with the machine record (§7.3) and
  its cluster's record, the identity execution and recovery's choice §10.26
  defines. For a machine recorded by SMBIOS UUID, a different or absent UUID;
  for one recorded by Talos node ID, a different node ID or any reported
  SMBIOS UUID; for either, an identity read that fails (an error one of the three reads
  returns other than gRPC `Unavailable` or `DeadlineExceeded`; those are how a
  credential the node refuses and an endpoint that does not answer surface, so
  either code is the failure below whichever side ended the request, and a
  `systeminformation` read that succeeds with no resource is a node reporting
  none), or a node that accepts
  this credential but reports another Talos cluster ID (possible only where
  clusters share a Talos certificate authority): each fails the ingestion with
  `409 machine-identity-mismatch`, as below, and nothing read is kept. A node behind another certificate authority, or a certificate signed from
  another cluster's CA key stored at this cluster's path, is refused by the
  node (measured on Talos v1.14.5: gRPC `Unavailable`, with the TLS cause not
  isolated, and no cluster with additional accepted CAs measured), so it is
  read as a credential Talos refuses, below, and no identity check relies on it. Under a shared
  certificate authority, a certificate signed from another cluster's key
  reaches this cluster's node and reads it; the identity check then passes,
  since the node is the recorded one, and the ingestion succeeds.
  Dispatch has execution and recovery's own comparison (its §3.2
  comparison 3). The values were read with `talosctl`, not yet through the
  application's read-only client, as that choice states, and a node swapped
  between the identity read and the configuration read is the residual it
  states.
- **Failure.** An absent CA key for the cluster, one the signer cannot read, a
  provider that is sealed or does not answer, a CA key that is not a usable
  signer, a credential Talos refuses, or an endpoint that does not answer
  is the problem `503 talos-access-unavailable`, naming the cluster or machine
  and never a value or the parser's or client's own text. For an ingestion it arises after `POST /ingestions` has
  committed the claim and its `running` operation (T11; compilation §2.3
  step 0), so it ends them as a refused input does: one transaction, under
  the claim's owner check (§5.1), writes the claim `abandoned` (compilation
  §3.2) and fails the operation with this problem and its terminal event
  (§8.2). No generation, draft revision or read value is written. The
  ingestion is not retried in place, as no `ingest` operation is (§8.2): once
  the cause is repaired, the operator starts a new one. For
  dispatch, a provider-side cause (an absent, unreadable or malformed
  CA key, or a sealed or silent provider) fails the use-time check
  (execution and recovery §3.1 item 2), and a node-side cause (a credential
  Talos refuses, or a silent endpoint) fails the fresh observation (item 1);
  either way no operation is committed and nothing is dispatched, and the
  timeline keeps the evidence: the observation-started entry and the failed
  observation or use-time check (execution and recovery §4.1). A restore of the provider
  to an older snapshot can bring back a superseded CA key; if Talos no longer
  trusts that CA, reads fail the same way until a `warden` supplies the
  cluster's current first key again (§3.4).
- **Presence.** `GET /clusters/{id}/talos-access` tells a `warden` whether
  Bronzeward holds the cluster's CA key **(choice §17.42)**: a signed-in human,
  and since API revision 22 a service with `author` that also holds the `first-key` or the
  `key-replacement` permission (§10.3, §10.3.1; owner decision of 28 November
  2026 on [ginsys/bronzeward#1223](https://github.com/ginsys/bronzeward/issues/1223)).
  The `inventory` permission does not open it. The answer is the same for both:
  one of the two bodies below or a refusal, with no key material, so a key-right
  holder learns whether a version is held, the latest version and its creation
  time where one is, and one of the two fixed reasons where none is. It reads
  the metadata of the key's path, never the key, under the
  **access-presence identity** and no other: a token of its own, from the file
  the configuration's `provider.presenceTokenFile` names (mode 0600 or tighter,
  read at start) or from the pod sign-in of
  [compilation §1.1](compilation.md#11-signing-in-to-openbao). It is optional, like the signer: without it the server starts and the
  route answers `503 dependency-unavailable`. Its one policy grants `read` on
  `secret/metadata/access/talos-ca/*` and nothing else: no `list`, no
  `secret/data/*`, no other metadata path, no Transit. The signer identity is
  not used for it, because it can read the key; the ingestion, executor,
  compiler, metadata and orphan-report identities are not used either. The path
  is built from the cluster's id and no request names it (above). It answers
  from the latest version alone, which is not always the one a signing reads:
  signing reads the version the latest first-key act names (§3.4), and the two
  differ where a later version has no act, which this answer does not report. A
  cluster that does not exist is `404 not-found`. For one that does:
  - `{"present": true, "version": <n>, "createdTime": "<t>"}`: the latest
    version is neither destroyed nor soft-deleted. `version` is the
    metadata's `current_version`; `createdTime` is the `created_time` of that
    version in the metadata's `versions` map, not the secret's own
    `created_time` at the top of the answer, which differs after a replacement
    (§3.4). The rows apply in this order, as dependency monitor §3 orders
    them, and the first that matches decides: a version with `destroyed: true`
    is `latest-version-deleted`, whatever `Date` says; a version with no
    `deletion_time` is present, whatever `Date` says; only a version with a
    `deletion_time` reads the provider's `Date`, and compares it as that
    section does: before it the version is deleted, after it (a deletion
    scheduled by the path's own setting) the version is still present, and in
    the same second or with no readable `Date` the read cannot decide
    (below).
  - `{"present": false, "reason": "latest-version-deleted"}`: the latest
    version is `destroyed` or soft-deleted. Where the latest first-key act
    names that version, the signer's read at use would fail, so
    `present: true` would mislead. Where it names an earlier one (a later
    version stored with no act, §3.4), signing still reads that earlier
    version, and this answer does not say whether it can. The signer has no
    delete (§3.4), so a deletion arises only from an action in the provider
    outside Bronzeward.
  - `{"present": false, "reason": "never-written-or-removed"}`: the provider
    answers 404 with an empty `errors` list, as its KV engine does for a path
    that holds nothing. It answers a path no first key was ever stored at and a
    path whose metadata was deleted alike, with no tombstone (dependency
    monitor §3), so the answer says no more than that. A 404 with any other
    body, such as the text for a route no engine serves, says nothing about
    the key and is `503 talos-access-unavailable`.
  - `503 dependency-unavailable`: the provider is sealed or does not answer,
    or the process has no provider. `503 talos-access-unavailable`: the
    provider refused the reading identity, answered text that does not parse,
    or gave the latest version a `deletion_time` (never a destroyed version or
    one without it) in the same second as its own `Date` or with no readable
    `Date`, the last two with `Retry-After: 1`. This code now also covers
    "the presence read could not decide", so a client does not read every 503
    of it as a broken key.

  "Present" means only that the provider holds a latest version of the CA key
  that is not deleted. A key is stored only after a node accepted a
  certificate signed from it (§3.4), so a stored key was trusted when it was
  supplied; the read does not say Talos trusts it now, which the causes under
  **Failure** still report at use. The body never carries a key, a path, a
  policy, a token or the provider's own answer, and the response is
  `Cache-Control: no-store`. It is a read: it records no act (§10.5) and is not
  an operation. Who supplied the key and when is the `FirstKeyAct` (§3.4), which
  this answer does not read.

### 3.4 First keys and the Talos signer

Design: [§13.2](../design/Talos_Configuration_and_Machine_Management_Design.md#132-provider-access-separation).
Evidence: [signing locally](../design/research/20261118-local-talos-signing.md) and
[signing from a key read through a talosconfig](../design/research/20261118-local-talos-signing-extract.md),
measured on Talos v1.14.5 only.

Owner decision, 2026-11-18 17:08 CET
([#869](https://github.com/ginsys/bronzeward/issues/869)): "I think we must
support all "first keys": TALOSCONFIG, controlplane node configs, or even an ip
\+ secrets.yaml. Whatever the user provides, bw gets access and saves the
signing keys". Bronzeward holds each cluster's Talos `os` CA key (§3.3) and signs
its own admin certificates. A first key is what the operator supplies to get
there.

- **Three first keys, each ending with the CA key held.**
  1. A **control plane machine configuration** (`machine.ca.key`). The signer
     takes the CA and key from it and tries it at the request's `endpoint`
     before storing it. A worker configuration holds no key and is refused.
  2. An **endpoint and a secrets bundle** (`Certs.OS`). No client certificate
     exists, so the signer is needed from the start.
  3. A **talosconfig**. It holds a client certificate and the CA certificate but
     no CA key, so it is a way in, not a signer: onboarding with it makes one
     read of a control plane's machine configuration through it and keeps
     `machine.ca.key` from the answer (measured: the `os:admin` read returned the
     key and a certificate signed from it was accepted). That read needs
     `os:admin`: a talosconfig whose certificate is `os:reader` is refused, and
     so is a request whose `endpoint` reaches no control plane. There is no admin-only
     mode that keeps the talosconfig as the credential (owner decision, above).
- **The route.** `POST /clusters/{id}/first-keys` takes `{"kind":
  "machine-config" | "secrets-bundle" | "talosconfig", "document": "<text>",
  "endpoint": "<§3.3 grammar>"}` and answers `200` with `{"cluster", "kind",
  "caKeyVersion", "replaced", "secretsMissing"}`: the version identity of the
  stored CA key (§3.3), whether it replaced a key, and the parts of the secrets
  set the document did not hold ("The whole secrets set", below). `endpoint` is required for every kind;
  it is the only address dialled, and a talosconfig's own endpoints are ignored.
  **A key is stored only after a node accepted a certificate signed from it:**
  once the key is extracted (for a talosconfig, from the one `os:admin`
  `MachineConfig` read at the endpoint), the signer signs one short `os:reader`
  certificate from it and makes one `Version` read at the endpoint, and the key
  is written only if that read is answered. So a replacement cannot overwrite a
  working key with one Talos does not trust, and one rule holds for all three
  kinds (lead ruling RULING-20261118-2103-2, 18 November 2026, on the design
  review of this section). The cost is a reachable endpoint at supply time, so
  there is no offline first supply; onboarding needs one anyway to ingest.
  **A key of another cluster is refused on every supply.** The node that
  answers the `Version` read can belong to any cluster, so after the try is
  answered and before the write the route reads the node's Talos cluster ID on
  the same connection, as an ingestion does (§3.3, "Identity before use"), and
  compares it with the cluster record's `talosClusterId`, which every cluster
  has (§7.3). A difference is `422 validation-failed` with a `rule` of
  `first-key-cluster-mismatch`; neither id is in the answer, an event or a log
  line, nothing is written, and the stored key and its version stay as they
  were. It runs on a first supply as well as a replacement, because a first
  supply from the wrong cluster is the same defect. The same rule answers a
  document whose own cluster ID (`cluster.id`, or a bundle's `cluster.id`) is
  present and is not the cluster record's `talosClusterId`: its secrets set is
  another cluster's, even where its `os` CA is this one's. That check follows the
  try, so a document of another cluster whose CA this cluster's node refuses is
  the failed try below, `503 talos-access-unavailable`. No other part of a set
  is checked against the cluster. An
  `endpoint` missing for any kind, or outside the §3.3 grammar, is a malformed
  body, `400 invalid-request`, with nothing written. The
  document is extracted before anything is persisted (design §7.1) and is never
  stored, logged, returned or quoted in an error (compilation §13); its
  refusals give a fixed `422 validation-failed` with a `rule` of
  `first-key-unusable`, `first-key-no-ca-key`, `first-key-role-insufficient`,
  `first-key-endpoint-no-control-plane` or `first-key-cluster-mismatch`. Three of
  them need a Talos read (the configuration read for `first-key-role-insufficient`
  and `first-key-endpoint-no-control-plane`, the identity read for
  `first-key-cluster-mismatch`), so a refused read does not win by default, and each
  outcome is its own: a document that cannot be parsed, or a client that cannot
  be built from it (a talosconfig that does not parse, or a certificate
  authority, certificate or key in it that is unusable), fails before any read
  as `first-key-unusable`; an endpoint is judged by the §3.3 grammar before
  that (a malformed one is the `400` above), and a well-formed one that does
  not answer is a failed read, `503 talos-access-unavailable` below; a configuration read the node answers
  with `PermissionDenied` is `first-key-role-insufficient`; an answer that
  parses and holds no CA key, as a worker node's answer would, is
  `first-key-endpoint-no-control-plane`. Any other failed read, an answer that
  does not parse as a machine configuration, and a failed try are
  `503 talos-access-unavailable` (§3.3, failure).
  A node that refuses the signed certificate and an endpoint that does not
  answer are not told apart: Talos reports both as `Unavailable` (measured, with
  the TLS cause not isolated, §3.3), so the problem says only that the try
  failed, and the author checks the key and the endpoint. Nothing is written on
  a refusal or a failed try, and the stored key stays as it was.
  **The write is check-and-set against the version the supply read** (`0` for
  a cluster with no key): two supplies racing for one cluster cannot both win,
  and a path that moved since the read is `409 conflict` with nothing written
  and the other supply's key stored. A provider that cannot be read, a refused
  signer policy, or a server with no signer identity configured is
  `503 dependency-unavailable` with nothing stored. A write that fails any other
  way than the check-and-set refusal (unreachable, refused, or answered with
  something the client cannot read) has an unknown outcome: it is the same `503`,
  and says what a failed commit says below, that the key may have been stored
  without its act. The answer's `caKeyVersion` is the stored
  key's `version` and `createdTime`; the path is the cluster's and is not told.
  **The route is keyed (§7.1):** the document is HMACed under the digest key
  into the request's fingerprint, beside the `kind`, the `endpoint` and the
  cluster, and, like the key, is never stored, logged, returned or quoted; no
  log line, error or response carries the digest either. Three limits stay.
  **The provider write comes before the act's commit** (the act needs the
  stored version's `createdTime`, and the act is immutable), so a crash or a
  failed commit after the write leaves a stored version with no act. **That
  version is inert until a supply is recorded:** signing reads the exact
  version the cluster's latest `FirstKeyAct` names (a KV v2 read of that
  `version`), never "latest", and where that version is soft-deleted or
  destroyed the read refuses and never falls back to another. Where the
  transaction failed, the request does not say nothing was stored: its problem
  says the key may have been stored without its act, that it is not used until
  a supply is recorded, and that the caller reads
  `GET /clusters/{id}/talos-access` and supplies again; where the server still
  reads a stored key, that retry stores the next version and answers
  `replaced: true`, and its act makes it the one in use (§6.3). **Every problem that says so carries
  `keyMayBeStored: true`** (API revision 22), whatever its status and code, and
  a client reads that member before the code: a deletion of the cluster that
  commits during the request answers `404 not-found` after the write, a code
  otherwise answered before anything is stored. **For a service that retry is then a
  replacement:** the key is stored, so a holder of `first-key` alone is refused
  `403` until a person or a holder of `key-replacement` supplies the key (the
  lead's choice on [ginsys/bronzeward#1223](https://github.com/ginsys/bronzeward/issues/1223),
  28 November 2026, reversible by the owner). The alternative, counting a key
  with no recorded act as no key, would let a `first-key` token overwrite a
  stored key. A latest version newer than the
  latest act's `key_version` marks such a key; the presence read does not yet
  report it. Two kinds of problem can follow a write that stored the key,
  without the member and without saying that the key may be stored: the `500`
  of an unknown commit outcome, which says to retry with the same
  `Idempotency-Key`, and a refusal given when another request committed the
  record of that key first, such as `422 idempotency-key-reused` (below).
  `bronzewardctl` reads both as unknown outcomes
  ([client contracts §3.2](client-contracts.md#32-writes)). Two requests with
  the same `Idempotency-Key` that both pass the
  key's lookup before either commits have two outcomes, because the lookup
  comes before the provider write and the comparison that settles the second
  request comes after it. If both read the same provider version, one write
  succeeds and the other is refused by check-and-set (`409 conflict`) with
  nothing stored. If the later read sees the earlier write, both store a
  version; the second to commit finds the first's record and answers its
  replay, or `422 idempotency-key-reused` where its document differed. That
  second stored version has no act and is inert, and the first request's act is
  the one recorded. A key reused for another document by one principal is a
  client error, and the stray version takes the next supply's version number.
  That second stored version needs a human or a service that may replace: a
  service holding `first-key` alone whose read sees the earlier write is
  refused `403` before it writes (below).
  **A deleted latest version is `503`.** A latest version that is soft-deleted
  or destroyed reads as no key, so the supply writes at version `0`, which the
  provider refuses because the path has versions. After a refused write at
  version `0` the route reads the latest key once more: a key that reads was
  stored by another supply, and the answer is the `409` of a lost race;
  anything else, a failed read included, is `503 dependency-unavailable` with
  nothing stored. That is the answer to a person and to a service holding
  `first-key`; a service holding `key-replacement` alone is refused `403` for
  `first-key` before any write, since there is no readable key to replace.
  **"No key" is what the provider reads.** A path whose metadata was removed,
  or a provider restored to a snapshot from before the first supply, reads as a
  path that never held a key, whatever acts the database holds, so a
  `first-key` holder may write it again. Neither is a Bronzeward act: no
  Bronzeward identity deletes the path (§3.3).
- **The whole secrets set** (**choice §17.81**). Every first key also stores what
  its document holds of the cluster's Talos secrets, at
  `secret/data/access/talos-secrets/<cluster id>` (§3.3), one string per member:
  `clusterId`, `clusterSecret`, `bootstrapToken`, `trustdToken`,
  `aescbcEncryptionSecret`, `secretboxEncryptionSecret`, `etcdCrt` and
  `etcdKey`, `k8sCrt` and `k8sKey`, `k8sAggregatorCrt` and `k8sAggregatorKey`,
  `k8sServiceAccountKey`, and `etcdEncryptionConfig`. The `os` CA key is not
  copied into it. A certificate and its key are stored together or not at all.
  - *The source.* A secrets bundle is read as written. A control plane machine
    configuration, supplied or read through a talosconfig, is read into the set
    as Talos's own tooling builds a bundle from a configuration. Where the
    configuration holds a `KubeEtcdEncryptionConfig` document (Talos 1.14),
    `secretboxEncryptionSecret` and `aescbcEncryptionSecret` are the first key of
    each provider in the first block that encrypts `secrets`, and
    `etcdEncryptionConfig` is the document's whole configuration as YAML (every
    field but `apiVersion` and `kind`, not byte for byte), so that no key is
    dropped. A secrets bundle has no place for further keys: a bundle neither
    stores nor reports them, and a bundle supplied after a configuration names a
    new set version without that member; the older version stays in the provider
    within its version limit.
  - *Missing parts.* A part the document does not hold has no member, and the
    cluster is keyed all the same. `secretsMissing` is an array, empty when
    nothing is missing, of `cluster-id`, `cluster-secret`, `bootstrap-token`,
    `trustd-token`, `etcd-encryption-key` (no encryption key of either provider
    and no encryption document), `etcd-ca`, `kubernetes-ca`,
    `kubernetes-aggregator-ca` and `kubernetes-service-account-key`, in that
    order. A set with no member is stored too. `GET /clusters/{id}/talos-access`
    gives the same array, of the latest first-key act, and no member where there
    is no act.
  - *The order of the writes.* Every check and the two current-version reads come
    first, then the set, then the CA key, each check-and-set, so no key is stored
    without its set. A refused set write stores nothing and is answered as a
    refused key write is. An unconfirmed one is `503 dependency-unavailable`
    that says the set may have been stored, writes no key and carries no
    `keyMayBeStored`. A key write that fails after the set answers as below and
    names the set too. The act records both versions, so a supply that fails at
    either write leaves the recorded act naming the pair it recorded. A set
    version with no act is inert, and counts against the path's version limit.
  - *Upgrade.* A signer on a policy without the new path is refused at the read
    of the set's version, before any write: `503 dependency-unavailable` naming
    `secret/data/access/talos-secrets/*`.
  - No route reads or hands out the set. The kubeconfig handout (below) signs
    from its Kubernetes CA pair and uses nothing else of it. A rotation made
    outside Bronzeward leaves it stale until a first key is supplied again.
- **Authority.** A `warden` supplies and replaces a first key, with no
  approval step: a person (owner decision BW-874-first-key-authority-1,
  2026-11-18 17:41 CET: "A"; `warden` since API revision 25, §10.3.4), and since API revision 22 automation holding the
  matching permission (owner decision of 27 November 2026, §10.3.1, choice
  §17.53). The route admits a service that holds `author` and either
  `first-key` or `key-replacement`; one with neither is refused before anything
  is read. After it reads the stored key, it requires of a service `first-key`
  where no key is stored and `key-replacement` where one is, else `403
  forbidden` naming the missing permission, with nothing stored. A human needs
  `warden` only. The write is check-and-set against that same read, so a
  `first-key` supply writes only at version `0`, on a path with no version, and
  a replacement only over the version it read; a replacement therefore refuses
  a cluster with no key. A repeat of a committed request replays its answer
  before any of this (§7.2). Two `first-key` sends for one cluster leave one
  stored version and one act: where both read before either wrote, the other is
  `409`; where it read after the first one's write, it is `403` for
  `key-replacement`, and so is a concurrent duplicate of the same request, whose
  repeat after the commit replays the `200`. The extraction and the try at the
  `endpoint` come before the read, so a holder of either permission can make
  the server dial the address it names, for either state of the cluster; what a
  request may dial is unchanged
  ([ginsys/bronzeward#1009](https://github.com/ginsys/bronzeward/issues/1009)).
  Every supply and replacement is recorded in the audit trail
  as an act (§10.5) naming the author, the cluster, the kind, whether it
  replaced a key, the CA certificate's fingerprint and the key's version
  identity, never a value. The act's own row (action `cluster.first-key`,
  subject the cluster) holds who, role, epoch and time; the `FirstKeyAct` row
  beside it holds the cluster, the kind, `replaced`, the CA certificate's
  SHA-256 fingerprint, and the key's path, version and `created_time`.
- **The signer.** One component identity, the signer, writes
  `secret/data/access/talos-ca/*` and reads it to sign; it also writes
  `secret/data/access/talos-secrets/*` ("The whole secrets set", above), and
  holds nothing else (create, read and update; no list or delete). The compiler also holds `read`
  on that path, to render the key (§3.3, "The compiler's read, and the signer's
  match check"). It signs in process memory and hands the ingestion and the
  executor only a certificate and its key, and an ingestion that offers it a
  `machine.ca.key` only a verdict on the match (§3.3, "The compiler's read, and
  the signer's match check"). The key is stored per cluster under a
  path derived from the cluster's id, and the audit records are keyed by cluster,
  so that a later split by tenant selects paths without rewriting this contract.
  The PoC uses shared identities (owner decision BW-870-tenancy-identity-model-1,
  2026-11-18 19:06 CET); whether the signer identity itself splits, and what a
  split implies for paths and audit, is a question for the per-tenant design,
  which waits for a design discussion with the owner. Naming the signer
  proves no isolation inside the one process (design §13.2).
- **What it signs.** Per use, never stored: the lowest role the use needs
  (`os:reader` for an observation that does not read the machine configuration;
  `os:admin` for the configuration read of an ingestion or a drift, restoration
  or recovery observation, and for dispatch), for a lifetime that covers the use
  and no more, below a configured maximum (the value belongs to the
  implementation, which names it `talos.maxCertLifetime`, not to this
  contract). That maximum bounds the certificates signed for Bronzeward's own
  uses; a certificate handed to a person has a maximum of its own (below).
  The certificate's `NotBefore` is the
  signer's clock at signing minus a fixed allowance of 300 seconds; the node's
  clock is not read, and the allowance covers its drift. A node refused a
  certificate presented 4.1 s before its `NotBefore`, and one signed with
  `now - 1 h` was accepted ([signing locally](../design/research/20261118-local-talos-signing.md),
  §3), but skew against a real node was not measured (the fixture's node shares
  the signer's clock), so 300 s is a chosen bound and not a measured one. It is
  far above the skew of a synchronised clock and is the five minutes kubeadm
  uses for the certificates it generates and renews (`CertificateBackdate`,
  `cmd/kubeadm/app/constants/constants.go`). `NotAfter` stays measured from the
  signing instant, and the maximum lifetime applies to that span and not to
  `NotAfter` minus `NotBefore`, so back-dating adds no valid time after
  signing and a leaked certificate is usable for no longer than before. The
  value is fixed and is not a setting.
- **Handed-out certificates (the talosconfig, API revision 40; the
  kubeconfig, API revision 42; choices §17.59 and §17.82).** Design
  [§13.8](../design/Talos_Configuration_and_Machine_Management_Design.md#138-direct-operator-talos-access):
  Bronzeward hands a person an admin talosconfig and a kubeconfig. A
  handed-out certificate lives 24 hours by default and up to 1 year on request,
  within a deployment's maximum (owner decisions of 29 and 30 November 2026,
  [ginsys/bronzeward#1289](https://github.com/ginsys/bronzeward/issues/1289)
  and [ginsys/bronzeward#1312](https://github.com/ginsys/bronzeward/issues/1312)).
  The rest of this bullet is *derived*, except where it names a decision.
  - **Two maximums.** A deployment setting of its own,
    `handouts.maxLifetime`, bounds the certificates of both handouts and
    nothing else. `talos.maxCertLifetime` keeps bounding every certificate
    signed for a use of Bronzeward's own (a discovery, a first-key supply's try,
    an ingestion, an observation, a dispatch) and bounds no handout. Neither
    setting raises the other. Not chosen: one setting, which would have to
    allow up to a year for every use certificate and so loosen the bound on how
    long a leaked one opens new connections.
  - **The setting** is a whole number of seconds, above zero and at most 8760
    hours (365 days, this contract's reading of "1 year"); the server refuses to
    start with any other value. **With no setting it is 24 hours** (the lead's
    decision under the lead's mandate, 30 November 2026, 11:10 CET, not the
    owner's, and the owner may reverse it). Reason: it fails closed on a
    credential that cannot be revoked, and a longer one is a deliberate
    setting. Not chosen: 1 year, the owner's outer bound.
  - **The request** carries an optional `lifetimeSeconds`, in whole seconds as
    a plan's durations are (choice §17.37). Left out, the lifetime is 24 hours,
    or the deployment's maximum or what remains of the CA certificate where one
    of those is lower. A value outside 1 to
    31536000, or a `null`, is `400 invalid-request`. A value above the deployment's maximum
    is `422 validation-failed` with a `rule` of
    `handout-lifetime-above-maximum` and a `maximumSeconds` member: nothing is
    signed and no act is recorded. A requested lifetime is never shortened.
  - **Missing material fails closed:** a handout for a cluster whose stored
    material lacks what that handout needs signs nothing.
  - **The certificate's span.** A request equal to the maximum is accepted.
    `NotAfter` is the signing instant plus the lifetime, rounded up to the next
    whole second, so it exceeds the lifetime by under one second. The two
    seconds a use must leave below `talos.maxCertLifetime` are therefore added
    to the bound the signer is given for a handout, not taken from what was
    asked. `NotBefore` is set back by the same 300 seconds as a use
    certificate's. A certificate found lapsed once the transaction holds its
    last lock is not handed out: `503 dependency-unavailable`, nothing recorded.
  - **After the handout** the credential is used outside Bronzeward: it opens no
    connection with it and closes none, and it keeps neither the certificate
    nor its key. Nothing revokes it (below). The lifetime bounds how long a
    leaked file itself opens new connections, not a holder of an `os:admin`
    certificate who signs a longer one with it (design §13.2).
  - **The talosconfig route.** `POST /clusters/{id}/talosconfigs`, a `warden`
    of the cluster, which `admin` includes; no service, whatever its
    permissions. The body is `{}` or `{"lifetimeSeconds": n}`. `201` answers
    `talosconfig`, `cluster`, `context`, `endpoints`, `notAfter`, `serial`,
    `act` and `epoch`. The context is the cluster's name. The certificate's role
    is `os:admin`, signed from the CA key version the cluster's latest first-key
    act names. No Talos node is contacted.
  - **Endpoints** are the Talos endpoints of the machines whose served role,
    that of the newest import base revision, is `controlplane`, by machine name.
    Where none is known the list is empty and the person names one to `talosctl`
    with `-e`: no address is guessed. The file names no `nodes`.
  - **Never past the CA.** A node refuses a certificate once the CA that signed
    it has expired. One sample, Talos v1.14.6 in Docker: a CA with a four-minute
    life added to `machine.acceptedCAs` and a one-day `os:admin` certificate
    under it answered `talosctl version` before the CA's `NotAfter` and failed
    with `tls: expired certificate` after it, while the cluster's own client
    still answered. The issuing `machine.ca` was not measured. So nothing is
    signed past the CA certificate's `NotAfter` (the lead's decision, 19
    December 2026, reversible by the owner): a left-out lifetime is cut to what
    remains; a requested one beyond it is `422 validation-failed` with a `rule`
    of `handout-lifetime-outlasts-authority` and `maximumSeconds`, the whole
    seconds left; and under a CA certificate with less than one whole second
    left, expired included, the answer is `503 talos-access-unavailable`, cause
    `authority-expired`, and the remedy is to rotate the Talos CA and supply a
    first key.
  - **No usable key** is `503 talos-access-unavailable` with `cluster` and
    `cause`: `absent`, `version-gone` or `version-changed`, each repaired by
    supplying a first key, or `denied`, `malformed` or `provider-unavailable`.
    `malformed` covers a provider answer that does not parse and a stored CA
    certificate or key that cannot sign; a first key repairs the second. The
    stored certificate text must be one `CERTIFICATE` PEM block with no header
    and only white space around it: a handed-out file carries that text whole,
    so anything else in it, a key included, would go out with the file. The
    block's `BEGIN` line starts its line: a space before it is `malformed`. The
    client key follows the CA certificate's signature algorithm, so a CA signed
    with another algorithm than its own key is `malformed` too.
  - **One answer holds the key.** The idempotency record keeps `409 conflict`,
    "handed out; shown once", never the file, and a repeat under the same key
    gets that, also after the maximum was lowered. A lost answer means a new
    request under a new key, and the lost certificate stays valid until it
    expires.
  - **The record.** The act is `cluster.talosconfig-handout`, role `warden`,
    subject the cluster. Beside it an immutable row holds the CA key's path,
    version and `created_time`, the certificate's serial and `notAfter`, and
    the lifetime. No route reads the row in this revision. Deleting the cluster
    (§3.6) removes the row while the credential may still work until it
    expires; the act stays, so who handed out a file and when survive the
    deletion, and the serial and the expiry do not.
  - **Between the signing and the commit** the caller's identity and role are
    read again under the principal's lock. A revoked identity is `403
    identity-revoked`, a revoked grant `403 forbidden` and a deleted cluster
    `404`, each with no file, act, row or idempotency record. No file is
    answered before the commit is known.
  - **Recovery and freeze.** A handout is accepted in recovery mode after the
    entry (§12), so that an operator can reach nodes while a restored
    installation is examined. A freeze does not stop one, and neither does a
    key supplied again before the commit. All three are the lead's decisions of
    19 December 2026, reversible by the owner.
  - **The kubeconfig route.** `POST /clusters/{id}/kubeconfigs`, for the same
    people as the talosconfig route. The body, the two maximums, the span, the
    refusals of a lifetime, the one answer, the checks before the commit and the
    acceptance in recovery and under a freeze are the talosconfig's, with "the
    Kubernetes CA" for "the CA". `201` answers `kubeconfig`, `cluster`,
    `context`, `server`, `notAfter`, `serial`, `act` and `epoch`. The context
    and the file's cluster entry are the cluster's name. The act is
    `cluster.kubeconfig-handout`; the row beside it holds the secrets set's
    path, version and `created_time`, the serial, `notAfter` and the lifetime.
    Neither a Talos node nor the Kubernetes API server is contacted.
  - **What its certificate carries.** The certificate's group is decided:
    `system:masters` (the lead's decision of 19 December 2026, reversible by the
    owner; reasons in
    [ginsys/bronzeward#1486](https://github.com/ginsys/bronzeward/issues/1486)).
    No Kubernetes setting limits such a certificate, and only its expiry ends
    it. It is for client authentication alone, and its key follows the CA's
    algorithm. Its user name, the common name and the file's user entry, is
    `bronzeward:` and the handout's act id: the cluster's audit log shows it,
    and `GET /acts` lists the act with the person who asked. No name of a person
    goes into the cluster.
  - **The server address** is the cluster record's `endpoint` (§9.2), which a
    person set when the cluster was created and no route changes. No imported
    document and no node is read for it. It can name one control plane (a
    discovery proposes the first member's address where the members agree on
    none) or be wrong; the person then edits `server` in the file.
  - **The signer's read** answers the Kubernetes CA certificate and key, and no
    other member, of the set version the cluster's latest first-key act names,
    whose `created_time` must be the act's. A set with a member of another name,
    one that is not a non-empty string, or no Kubernetes certificate or key, is
    refused. No other identity reads the path ("The whole secrets set", above).
  - **No usable Kubernetes CA** is `503 talos-access-unavailable` with `cluster`
    and `cause`, and signs nothing. `no-kubernetes-ca`: the latest first-key act
    lists `kubernetes-ca` as missing, and a first key that holds it is the
    remedy (a secrets bundle, a control plane's machine configuration, or a
    talosconfig, where the source holds the CA key); nothing is read, and no
    older set is used. `malformed` covers a set the signer's read refuses (a
    member of another name, one that is not a non-empty string, no Kubernetes
    certificate or key), a stored certificate text that is not one
    `CERTIFICATE` block as for the talosconfig, and a certificate that is no
    CA, that states a key usage without certificate signing, or that does not
    belong to its key.
    The other causes are those of the talosconfig. The end of the Kubernetes CA
    bounds the lifetime as the Talos CA's end does, `authority-expired`
    included (**the Talos measurement above was not repeated for Kubernetes**).
  - **Not checked:** that the cluster trusts the stored Kubernetes CA. The try
    of a supply tests the `os` CA key and the node's cluster ID only, so a set
    from a wrong or old bundle, or a Kubernetes CA rotated outside Bronzeward,
    gives a file the API server refuses. The remedy is to supply a first key
    again from a current source.
- **Expiry is the only revocation, and a connection closes with it.** Nothing
  revokes one certificate: Talos has no per-certificate revocation evidenced
  (design §13.2) and a held connection answered a request after `NotAfter` in
  the one sample measured. So Bronzeward closes every Talos connection at or
  before the `NotAfter` of the certificate it was opened with, and a lifetime
  bounds only how long a leaked certificate opens new connections. A leaked
  `os:admin` certificate bounds nothing else: it can read the key. Replacing the
  CA key stops new connections under the old CA only once the cluster's Talos
  configuration no longer trusts it; that, and a held connection across it, were
  not measured.
- **Replacing a first key** is another `POST` to the same route. The old CA key
  version stays in the provider as history; a dispatch in flight keeps the
  version its evidence read (§3.3). The provider keeps a bounded number of
  versions of a path, and this specification adds no write guard or retention
  setting for it **(choice §17.51)**. **The residual, defined here once:** any
  write to the signer's path (a first-key supply, a retry or a concurrent
  duplicate) stores a version, and as many writes as the provider's version
  limit (an operator setting, ten by default in OpenBao) prune the oldest,
  including one a release records; publication then refuses and a regeneration
  fails visibly, and this specification states no recovery procedure.
- **Clusters keyed before the whole secrets set.** Owner
  decision, 30 November 2026, 09:14 CET
  ([ginsys/bronzeward#1312](https://github.com/ginsys/bronzeward/issues/1312)):
  Bronzeward stores each cluster's whole Talos secrets set when the cluster is
  first keyed, and a cluster keyed before this change must have its key
  supplied again. Asked whether a `warden` may still receive a talosconfig for
  such a cluster, the owner answered on 30 November 2026, 11:20 CET
  ([the answer](https://github.com/ginsys/bronzeward/issues/1312#issuecomment-7275465274)):
  "bronzeward is not used yet in any production context, so this question is
  irrelevant". As recorded there: until the schema froze with `v0.1.0-alpha.1`
  (§11 rule 6), a schema change recreated every database, so no cluster keyed
  before the change survives it. **Nothing is designed for such clusters**, no state on the
  cluster and no refusal of their own, and the 09:14 sentence is narrowed to
  that reading. *Derived:* this holds where the change is built before that
  freeze, and nothing here covers a later build. A cluster in use before
  the change is recorded and keyed again in the recreated database, and no
  secret is migrated into it.
  **Not designed:** any check of a supplied set's Kubernetes CA against the
  cluster, since the try of a supply tests the `os` CA key and the node's cluster
  ID only; a route for the set, or a use of it beyond the kubeconfig handout
  (above); its rotation.

### 3.5 A machine's name

A machine may carry a name, an operator's label for finding it **(choice §17.43)**. It is stored
in the database and is not part of any fragment or plan; from API revision 16, which serves the
`hostname` rule of `422 validation-failed` (§9.1), a release compiles it as the machine's hostname
where nothing sets one and records the name used (the last bullet below). It is served from API
revision 10 (§9.1), which adds `name` on a machine and on `POST /machines`, the route
`POST /machines/{id}/names`, the `name-change` timeline entry and the `name-in-use` problem code.

- **Grammar** **(choice §17.43, widened by the owner on 2026-11-21)**. A name is a hostname: one or more
  labels separated by a dot, 1 to 253 characters in all. A label is 1 to 63 characters: lowercase
  `a-z`, digits and the hyphen, neither the first nor the last character a hyphen. A name with a dot
  does not end in a dot, and its last label is not all digits, so that `10.0.0.1` is never a name;
  a name of one label has no such limit, so `42` stays valid, as it was. A name is therefore always a
  valid DNS hostname (RFC 1123), and since every identifier (§2) holds an underscore after its
  prefix and a name never does, a name never reads as an identifier. Uppercase is not folded to
  lowercase, because a stored name that differs from the typed one is a second spelling for one
  name: it is a malformed body, `400 invalid-request`, with nothing committed. The database
  enforces the same grammar as a `CHECK` on the column, so no route can store another. Every name
  stored before the grammar widened is one label and stays valid; none is rewritten. The widening
  adds no field, route or problem code, so the API revision does not change; a client built for one label
  may show the machine's address in place of a dotted name until it is updated (client contracts A9 item 1).
- **Unique within a cluster**, by a partial unique index on the machine's cluster and name over the
  machines that have one (§7.3); two clusters may use the same name. A request that would give a
  name another machine of the cluster holds is `409 name-in-use` (§9.4), a code of its own, naming
  that machine. It is not `conflict`, which on `POST /machines` already means an identity key
  that is recorded and names the existing machine (`internal/api/inventory.go:321`): a client that
  adopts the machine a `conflict` names (client contracts, `cluster onboard`) must not read a name
  clash as an existing node, and tells the two apart by the code. Where both hold, the identity
  key's `conflict` is answered first.
- **Set at inventory or replaced.** `POST /machines` takes an optional `name`.
  `POST /machines/{id}/names` replaces the name (`{"name": "<name>"}`): under the machine row
  `FOR NO KEY UPDATE` (T11), it records a `name-change` entry on the machine's timeline at the next
  machine revision, holding the previous name or none, the new name, who and role (execution and
  recovery §4.1, read through `GET /machines/{id}/timeline`), and its act (§10.5, action
  `machine.name`, the machine as subject), in one transaction. Its `201` answer holds `machine`,
  `revision`, `previousName` (`null` when there was none), `name`, `changedBy`, `role`, `act`,
  `epoch` and `at`. A machine read serves `name: null` for a machine with none. **A request that
  names the machine's own current name is `409 conflict`, and `machine` names the machine itself**:
  nothing changed, so no entry is recorded. The endpoint route refuses the same way for an endpoint
  equal to the current one (`internal/api/endpoint.go:58-64`, which §3.3 leaves unsaid). The replay of a
  request under the same `Idempotency-Key` in the same epoch returns the stored `201` (§7.2), so
  only a new key with the same name draws the `409`; a replay from an earlier epoch is `409
  conflict` as §7.2 says. The route cannot clear a name: a machine that has one keeps one, which
  leaves clients two states, no name and a name.
- **It changes nothing on a machine by itself.** No existing plan, observation or release is
  touched, and no plan is needed for the rename: publication evidence reads only `endpoint-change`
  entries (`internal/api/publication_observation.go:113`). Like the endpoint route (§3.3) and
  inventory, it is accepted installation-wide in recovery mode (§12.2). What a rename changes is
  what the next release compiles, as the next bullet says.
- **The name is the Talos hostname when nothing else sets one** (compilation §6.1, choices
  compilation §16.36 and §17.44 here). The compiler writes a machine's name as its hostname
  unless the configuration already sets one (an explicit hostname, an `auto: off` document with none, or the legacy stable-hostname feature: choice §17.44), so a machine whose hostname comes from its name takes
  a new name only from a new release and an approved plan; a release keeps the name it was
  compiled with, and a rename changes no release. The release records, per machine, where its
  hostname came from (§9.2). A publication whose snapshot read another name than the machine has
  at commit is refused `409 stale-input` (§6.2, choice §17.45), so a release never carries a name
  older than the rename that preceded it. The clients say this where they offer the rename
  (client contracts A9 item 6). The name stays a label that nothing else reads: no other hostname
  source, and no part of a fragment.
- **A name is operational data, not a principal's display name.** It is kept with the machine and,
  in its previous and new values, in the machine's append-only timeline, so a value put there
  cannot be erased, and there is no retention rule beyond that of the timeline, as for a cluster's
  name. The grammar does not stop a person's name (`annas-laptop`): operators should not put
  personal names in it. A principal's `display` is different: it is the identity provider's claim,
  refreshed by each admitted mutating request of the subject and kept apart from every record (§10, choice
  §17.40).
- **Roles.** `warden` for a person (§10.3.4); `author` and the inventory permission for a service (§10.3.1; API revision 21, human
  only before it), as inventory and the endpoint route.

### 3.6 Deleting a cluster

**Built** in the API, the command line and the web console
(ginsys/bronzeward#1418; choice §17.80); the reads of past deletions are built in
the API (API revision 36, ginsys/bronzeward#1419) and follow in the clients under
the same issue. A person who
connected a test or example cluster removes it, and the cluster and its records
are then gone. The owner chose this on 1 December 2026, 13:24:32 CET, answering
"Which kind of removal should be designed?" with "C", the option "Delete: it is
really gone". Not chosen: hiding the cluster, retiring it (hidden, with all work
on it refused), or leaving removal undesigned.

**What is deleted.** Every record that belongs to the cluster or to one of its
machines:

- the cluster, its machines and their state, timeline entries, observations,
  freezes, endpoint changes, drift records and first-key acts;
- its drafts and their entries, staging claims, import base revisions and their
  hides, and its releases;
- its plans, approvals, approval revocations and plan cancellations, operations
  and their events, attempts, accountings, adoption records and recovery
  records;
- its changes that wait (§3.7);
- its standing approval rules and their ends;
- its cluster-scope fragments, profiles, assignments and their revisions, and
  its adoptions of library names;
- the dependency records of its releases, and each dependency status, with its
  alerts, that no other cluster's dependency record refers to. A Transit key is
  shared by every cluster, so its status stays while another release refers to
  it, and an older alert on it goes on naming deleted releases, which a client
  reads as "a deleted record";
- the idempotency records that name one of its operations.

**What stays.**

- **The shared library**, whole, including what this cluster's drafts published
  first. A library revision holds no secret reference (rule `library-reference`,
  §3.1.1). Other clusters see no change; this cluster is no longer listed among
  those that use a name. Removing a library name is the library's own act
  (§3.1.1), and deletion does not do it.
- **Every act** (§10.5), unchanged. An act keeps the identifiers it named, and
  they no longer resolve; a client says "a deleted record" for one.
- **People, stored grants and their ends, and the other idempotency records.**
  A stored answer among those can name the cluster's resources; it holds no
  secret value (§15 invariant 10) and is served only as the replay of the
  request that made it (§7.2). A grant that names the cluster keeps its
  identifier and gives no role there, as a mapping that names an unknown cluster
  does (§10.6).
- Recovery epochs and exits, and the dependency monitor's own record.

**The deletion record.** The deleting transaction writes one immutable
**ClusterDeletion** (identifier prefix `cdl`): the cluster's identifier, name,
Kubernetes endpoint and Talos cluster ID, the identifier and name of each
machine, the number of records deleted of each kind, who, role, epoch, time and
the act (action `cluster.delete`, with the cluster and the deletion as
subjects). It holds no configuration and no secret value, and it is never
deleted. So a later reader can tell that the cluster existed, what it was
called, which machines it had and who deleted it (decided by the campaign lead
on 13 December 2026; the owner may reverse it). Not chosen: only who, when and
an identifier, after which nobody can tell which cluster it was; keeping
releases and approvals readable, which is hiding, not the deletion the owner
chose; rewriting older acts, which changes the audit record; one tombstone per
deleted record.

**What stays in the provider.** The owner decided on 13 December 2026, 20:53
CET, to keep the rule of design §7.8 item 1, that Bronzeward removes no provider
object, and to list what is left. So Bronzeward makes no provider request to
delete a cluster, and no part of a deletion can fail half way. Three places
therefore keep what the cluster put there: its imported secrets under
`secret/data/gen/<cluster id>/` (§6.4), its Talos signing key at
`secret/data/access/talos-ca/<cluster id>` and its secrets set at
`secret/data/access/talos-secrets/<cluster id>` (§3.3). The confirmation and the
deletion's answers name each as left for the operator to remove, data and
metadata, with their own provider access. Until then the stored signing key can
still sign an administrator's certificate for that cluster; removing it removes
Bronzeward's copy and does not make the cluster stop trusting that authority
(§3.4). The names follow from the
cluster's identifier: naming them lists nothing in the provider, unlike the
orphan report, which no route serves (§6.4). A provider write begun before the
deletion committed can land under those names after it. A first-key supply
then fails on its own transaction, with a problem that says its key and set may
have been stored (§3.4); an ingestion's generation is that of an operation already
abandoned, whose `202` was sent long before. The operator checks all three places
again after the deletion, as for any orphan (§6.4). The Transit keys are the
installation's, shared by every cluster, and a deletion does not concern them.
Not chosen: Bronzeward deletes the signing key only, or every place, each of
which gives it a delete right it does not hold today and a half-done deletion to
recover from.

**Who.** `admin`, a person only, whose role is installation-wide (§10.6). No
service and no scoped grant may delete. Not chosen: `warden`, who connects
clusters. An act that destroys records takes the top of the ladder (§10.3.4).

**What refuses it.** Only work that is running now, each `409 conflict` naming
the resource, checked after the deletion's locks are held:

- a publication queued or running;
- an ingestion running or paused (abandon it first);
- an operation `committed`, `sending` or `verifying`.

No other state of the cluster refuses it. A frozen machine, an operation whose
outcome is unknown (`unresolved`), plans and approvals that wait, drift and
recovery mode are **named in what the person reads**. Refusing on any of them
could leave a destroyed cluster undeletable. A machine that can never be
observed again may hold an `unresolved` operation that nothing can end, and
after a restore its scope stays pre-restore unaccounted, where unfreezing is
refused (§12.2) and the installation cannot leave recovery mode (execution and
recovery §7.6). Not chosen: refusing on all of them.

**Routes and confirmation.**

| Route | Result | Roles |
| --- | --- | --- |
| `GET /clusters/{id}/deletion` | 200: the number of records that would be deleted of each kind, the machines, what stays, what is left in the provider, what refuses the deletion now, and the warnings above; `404 not-found` for no such cluster | `admin`, human only |
| `POST /clusters/{id}/deletions`, no body | 201, the deletion record, with its `Location`; `404` for no such cluster; `409 conflict` as above | `admin`, human only |
| `GET /cluster-deletions[/{id}]`, the list paged, in the order the deletions were recorded, as `GET /acts` lists (§9.1; API revision 36); no filter, no ETag; the `201`'s `Location` names the record | 200, deletion records, each as the `201` answered it (the record has no `act` member); `404 not-found` for no such record; `400 cursor-invalid` for a cursor that names none | `viewer`, installation-wide |

The `POST` takes an idempotency key and the expected epoch (§7, §9.1). Its
replay answers the stored `201` although the cluster is gone. The person reads
what the `GET` answers and presses one button, or answers `[y/N]` to
`bronzewardctl cluster delete`, which shows the same. Nobody types a name or a
reason. The numbers can change between the read and the press; the refusals are
read again at the press. Not chosen: a token from the read that the press must
match, for which a cluster has no ETag (§4.1).

**The transaction.** One database transaction and no asynchronous operation. It
locks `InstallationState` `FOR UPDATE`, then the rows of the cluster, its
machines, the dependency statuses its releases refer to and its operations
`FOR UPDATE`, checks the refusals, deletes, and writes the deletion record and
the act. It takes the installation state exclusively, as identity revocation
does, so it waits for every request and job that holds it and holds new ones
off: a publication request locks its draft and no row of the cluster, so under a
shared lock one could queue work after the refusals were read, be answered
`202`, and have the deletion remove the queued operation unsaid. It alone defers the
foreign keys among the cluster's records, which refer to each other in cycles,
to its commit. A writer that reaches the cluster or a machine of it after the commit
is answered as for a resource that does not exist. A running loop (drift,
adoption, dependency monitor) that finds its row gone drops that piece of work.
A stored plan answer that a hidden stored copy withheld (§3.2.1) stays
withheld after the deletion took the hide: a plan of a deleted machine reads as
hidden to a reader who is not permitted. The immutability triggers (§3) admit a
`DELETE` only inside this transaction and
only of the records listed above; `UPDATE` and `TRUNCATE` stay refused. Not
chosen: marking records deleted and keeping them, which is hiding.

**Machines.** Bronzeward changes nothing on a machine. Each keeps running its
configuration. The same Talos cluster can be connected again, as new records
with new identifiers.

**Recovery and restore.** Once a recovery-mode entry has committed, a deletion
is accepted for every scope (§12.2). A database restored to before the deletion
holds the cluster again and neither the deletion record nor its act; an `admin`
deletes it again. If the operator has already removed the cluster's provider
objects, the restored cluster's dependencies read as lost or unknown until then
(§12.3). Not chosen: a list of deleted clusters in the deployment
configuration, as `deniedSubjects` is for people: after the entry, the restored
cluster's approvals are of an earlier epoch and authorize nothing. Its standing
rules approve again once recovery mode ends, as every restored right does
(§10.6).

**Tests the contract requires**, each with a control that can fail:

1. A cluster with records of every kind above is deleted: none of the records
   listed under "What is deleted" remains; its acts, the grants that name it and
   the other idempotency records are unchanged; the deletion record and the
   act `cluster.delete` exist; and every row of a second cluster and of the
   library is unchanged, compared by a full data dump.
2. Each refusal, and each condition that only warns, one at a time.
3. Outside the deletion transaction a `DELETE` of an immutable row is still
   refused, and inside it a row of another cluster is refused.
4. A shared Transit key's dependency status stays while another cluster's
   release refers to it, and goes with the last.
5. A failure before the commit leaves every row in place; the request can be
   sent again.
6. A deletion raced against a publication, a commitment, an attempt and an
   ingestion start: one of the two is refused and nothing is left half done.
7. The provider receives no request.
8. The role: each role below `admin` and a service holding `publisher` with
   every permission are refused; an `admin` who is a person is admitted.

### 3.7 Changes that wait (partly built)

**Partly built** (ginsys/bronzeward#1731). It is
[step 2](../design/way-of-working.md#step-2-try-a-change-and-compare-it) of the
way of working: a person changes a place of a cluster and reads, for each
machine, what it runs now and what it would get. Nothing is saved or sent; a
version comes with step 4 (ginsys/bronzeward#1733). Places, texts and which text
wins are [compilation §6.4](compilation.md#64-which-text-gives-a-setting).
The read of the cluster as it stands is
[§3.1.2](#312-reading-a-configuration-by-place).

**One list for each cluster,** shared by everybody. No publication, plan or
release reads it, and today's drafts work as before. Step 4 saves the list as a
version and takes a typed secret; [§3.8](#38-versions), not
built in this part, says what then changes here.

**What is built** (API revision 69): the table, the list, Undo, the write of a
`set`, `unset` or `leave-out` of a setting, the write of the
[address of one network card](#the-address-of-a-network-card) at a machine,
`attach` and `detach` of a fragment or a profile, and the
[comparison](#the-comparison) of the stored cluster with the cluster that has the
waiting changes, with its `warnings`. DHCP for a card at another place than a
machine, and a change by its path in a document that configures a network card (or in
`machine.network.interfaces`, or an `unset` or `leave-out` of the whole
`machine.network`) answer `422 validation-failed`, `rule: not-built`. Of the
comparison, what the machine `runs`, `published` and `configuration`
are not built, and Talos is not asked about the result, so `blocked` holds no
refusal of Talos. Of the [rules for typed values](#rules-for-typed-values),
those of one card's address are built. The web client and the command line write,
list, compare and undo changes of settings. Each also types a card's address: the web client on a
machine's page, the command line, one card at a time, with `config card`. Both
write an `attach` and a `detach` of a fragment and list such a row, and
`changes undo` takes it away. Neither writes one of a profile; both list it. A row stored before a rule exists stays: the comparison and the
typed-value rules must judge it too, and no later part may trust that a stored
row passed them.

#### What is stored

A change is one row of a new table, `waiting_change`. A cluster has at most one
row for a place and a target.

| Column | Holds |
| --- | --- |
| `id`, `cluster` | the change and its cluster |
| `place`, `machine` | `all`, `controlplane`, `worker`, or `machine` with the machine |
| `act` | `set`, `unset`, `leave-out`, `attach` or `detach` |
| `target` | for the first three, a document (kind and name) and a path, or a card's name; for the last two, a fragment or a profile |
| `text` | the typed value, after extraction, or a card's addresses, gateways and DHCPv4 choice; empty for the other acts |
| `item_revision` | the revision that `attach` names |
| `author`, `time` | who wrote the row last, and when |
| `revision` | a number from one counter of the cluster, never used twice |

#### The routes

Every answer carries `Cache-Control: no-store`. A write takes an
`Idempotency-Key` (§7) and `Bronzeward-Expected-Epoch` (§9.1) and records an act
(§10.5). The act holds the place, the act and the target, never the typed value.
The body can hold a secret, so the route is keyed (§7.1). A write answers the
row as the list gives it to that caller.

| Route | Does | Who |
| --- | --- | --- |
| `GET /clusters/{id}/changes` | the list, paged (§9.1), oldest first | any role on the cluster, a service included |
| `POST /clusters/{id}/changes` | writes a change: `201` for a new row, `200` where it replaces one | `author` on the cluster, a service included, and see the refusals |
| `DELETE /clusters/{id}/changes/{change}?baseRevision=n` | **Undo**: removes the row, whoever wrote it; `204`; `404 not-found` or `409 conflict` `rule: stale-base` as below | `author` on the cluster, a service included |
| `GET /clusters/{id}/changes/comparison?machine=<id>` | compares one machine | any role on the cluster, a service included |

The body of the `POST`:

| Member | Content |
| --- | --- |
| `place` or `machine` | exactly one: `all`, `controlplane` or `worker`, or a machine's identifier |
| `act` | as above |
| `document`, `pointer` | for `set`, `unset` and `leave-out`: the setting, as compilation §6.4 names it. A `document` with an empty kind, or an empty name after its `/`, is `400 invalid-request` |
| `card`, `addresses`, `gateways`, `dhcp` | instead of `document`, `pointer` and `value`, with `act: set`: [the address of one network card](#the-address-of-a-network-card) |
| `value` | for `set` of a setting: the value as YAML text |
| `fragment` or `profile`, `revision` | for `attach`, the identifiers of the item and of its revision, never a name: a name can stand in the cluster and in the library at once. `detach` names no revision |
| `baseRevision` | the revision of the row that the caller saw at this place and target; left out where it saw none |

#### What each act does

| Act | The page says | Result |
| --- | --- | --- |
| `set` | (typing) | the place's own text says this value |
| `unset` | Remove this machine's setting | takes out what the place's own text says; a library item at the same place then counts |
| `leave-out` | Leave it out here | the own text gets `$patch: delete`: absent here, although a wider place or the library gives it (compilation §6.4 rule 6) |
| `attach` | Attach | the item stands at the place, and every other version of that name goes from each machine of the place, wherever it stood |
| `detach` | Detach | the whole item goes from each machine of the place: a profile with all its fragments; a fragment that is also attached directly stays, and so does a version that a profile brings when its fragment is detached |

- A machine holds one item of a name: attaching the library's takes away the
  cluster's own of that name, and the other way round. `detach` takes away the
  stored versions of the item that it names, and no other of that name.
- An attached fragment stands at the place of its row, whatever its layer says.
  A revision of a shared name can be attached where an adoption could take it
  (§3.1.1), adopted or not; of the cluster's own, the revision that the head
  holds now.
- An attached profile brings every fragment that its revision pins, each at the
  place of the row. Of its own fragments, a cluster's profile can be attached
  only while each pin is what that fragment holds now.
- An attach of a profile takes away every other revision of the profile. A
  fragment that the old and the new revision both pin, and that stands at the
  place of the row, stays where it is.
- A version of a fragment stays while something still brings it: the assignment
  by its name, or a profile. What stays keeps the order in which what still
  brings it composes it.
- A machine **with no recorded role** (§3.2, choice §17.49) is in neither
  `controlplane` nor `worker`, so a row at those places does not reach it. Its
  comparison says "This machine's role is not recorded: changes at Control
  planes and Workers do not reach it.", and never "no change" while such a row
  waits.

- A place has **one own text**. The rows change it and never add a second one,
  which rule 4 of compilation §6.4 would refuse. At a machine it is the import
  base in use, which stays stored as it is; elsewhere it starts empty.
- A **card address** is one row, which states the card's addresses, default
  gateways and DHCPv4 choice whole
  ([the address of a network card](#the-address-of-a-network-card)).
- A change takes away only what is **stored**, never what another waiting change
  attaches. So the same rows give the same result in every order.
- **A row is never removed by itself.** A row that says what already stands
  stays: the comparison says that nothing changes, and Undo takes it away.
- A write to the same place and target replaces the row. Undo removes it, so
  what was there before comes back exactly.

#### The address of a network card

| Member | Content |
| --- | --- |
| `card` | the card's name. Empty, over 512 bytes, or with `/`, white space or a control character, it is `400 invalid-request` |
| `addresses` | required: each address with its prefix length, as `192.0.2.10/24`; empty for none |
| `gateways` | at most one default gateway for each address family; left out or empty for none |
| `dhcp` | required: whether DHCPv4 runs on the card. Left out it would switch DHCP off without a word |
| `was` | optional (API revision 73): what the caller read the card to have, as `addresses`, `gateways` and `dhcp`; `gateways` may be left out, as none. A `was` that is `null` counts as left out. Without `addresses` or `dhcp`, or with a value that is no address, the answer is `400 invalid-request` |

A client reads what a card has now with
[`cards=true`](#the-network-cards-of-a-machine). A form starts from the waiting
row where there is one, and else from that.

**What the caller saw.** Where no row of the card waits, `baseRevision` says
nothing about the texts, so a publication between the read and the write would
be dropped by the row without a message. With `was` the server compares what
the caller saw with what the card list answers now, by value: addresses and
gateways as sets, each by what it names and not by how it is written, and
`dhcp`. A card that the list does not name has no address, no gateway and the
`dhcp` of `otherCards`. A machine with no import base has no stored text to
compare with, and a write with `was` is refused where no row of the card waits.
Where they differ the write is `409 conflict`,
`rule: stale-base`, with `card` and, where the list would give its values,
`now` in the shape of `was`. It is judged after `overlaps`, `not-built` for the
card itself, `secret-not-here` and a text that cannot be read, and before the
typed values. Where a row of the card waits, `was` says nothing and
`baseRevision` decides. In a cluster whose contract cannot be composed, no text
is compared and the write is refused as any write of that card there. A write
without `was` is taken as before. A client asks
`apiRevision` before it sends `was`: an earlier server refuses the member. Where
a write has neither `was` nor a waiting row, or a publication follows a write
that was taken, the row still states the card whole.

The row states the card whole, so a write replaces what the place's own text
said of its addresses, default gateways and DHCPv4. A card with no address and
`dhcp: false` is taken: it is right for a member of a bond. Other routes of the
card, its other settings and DHCPv6 stay, and DHCP switched on does not switch
DHCPv6 on where it was off. A default route keeps its other members, but loses a
`source` that is not one of the typed addresses. Where only a fragment gives the
card addresses or a default route, and the row has none, the own document leaves
that list out, or the fragment's would count.

A gateway here is that of a default route in the main routing table; a route in
another table stays as it is. Two cards may both have a default gateway of one
address family: Talos 1.15 then installs only one of those with the same metric,
and the write does not refuse it, because a row is judged alone and a gateway
that moves from one card to another takes two rows.

**In which form it is written.** Talos states a card in the old list
`machine.network.interfaces`, or in documents (`LinkConfig` or another link
document, and `DHCPv4Config`).

- A card that the place's own text states keeps its form: the list where the
  list names it, else its documents.
- A card that the own text does not state goes into documents only where a
  stored text that counts for the machine already has a link document, a
  `DHCPv4Config` or a `DHCPv6Config`, and else into the list. One such document
  stops Talos from running DHCP by default on **every** card that no text states,
  so the first one on a machine could take the address from its other cards.
- A list, or a setting of the card, that the place's own text gives and that
  differs from a wider place's is refused by rule 5 of compilation §6.4: the
  comparison then says that this cannot be saved.

The write does not ask whether the machine has a card of that name. It is
refused, `422` `not-built`, after `overlaps` and before `secret-not-here`, where
it would change more than this card, or what is typed would not be what Talos
does. The refusal says which of these it is:

- a card that the own text tells Talos to leave alone (`ignore`), lists twice,
  or states both in the list and in documents;
- a VLAN that stands inside another card's entry, or the other end of a virtual
  pair (`VethConfig`), in the own text or a fragment's;
- every card, where one of those texts chooses a card by its hardware
  (`deviceSelector`) or gives one a second name (`LinkAliasConfig`);
- every card, where a fragment gives a list of cards and the own text has none:
  a first list of its own would take the fragment's cards from the machine;
- every card, where a fragment removes a link document or a DHCP document
  (`$patch: delete`);
- every card, where one of those texts writes any setting, of the network or
  not, under a tag that is not of its kind, such as `!!binary`: it cannot be
  read here;
- a card that the own text gives two default routes of one address family in the
  main routing table: a typed gateway cannot say which of them it takes;
- a card that a fragment's list names, or that a fragment sets up beside the own
  list;
- a card to whose link document a fragment gives, in `addresses` or `routes`,
  more than plain addresses and default routes with nothing but their gateway.

When the typed values are checked, the write is also refused, `422`
`not-built`, where the stored texts give the card a default route without a
gateway or with the unspecified one, an address or gateway that cannot be read,
a default route whose source is not an address of the card, or one whose
destination is of one address family and whose gateway is of the other: a row
cannot state it, so the write would drop or change it. It is refused in the same way where the machine's
stored texts with this row alone, read by the
places rules of compilation §6.4 and composed, would not give the card exactly
what is typed or would change anything else of what the machine gets, or where
those rules read today's network cards otherwise than today's order does. The
order of the documents counts, but the card's own link and `DHCPv4Config`
documents may come to stand elsewhere, but a document that lists ports or has a
peer keeps its place. Every route
that Talos 1.15 installs for another card before the write is still installed
after it, except a default route of an address family whose gateway the row
changes. Where today's texts do not compose, this is not asked: the comparison
refuses that machine. A stored row is checked the same way when it is compared,
against the texts that the waiting attaches and detaches leave.

Where a document such as `LinkConfig` and the old interface list state a route
of the same routing table, address family, destination and metric, a default
route included, the document's route counts.

A card's row is compared as one: the comparison names it at each setting that
states the card. To a caller who does not pass, it is a change of the list
`machine.network.interfaces`.

#### Who may read a machine's own text

A person who holds `author` on the cluster and passes every check of
`GET /import-base-revisions/{id}/document` (§9.2) for each import base revision
that is read. A service passes for no machine. Where this section says that a
caller **passes**, it means this.

#### Refusals of a write

The first that applies answers. Nothing is stored. A write holds the rows and
MachineStates of its machine, or of each the cluster has when it begins, so that
a hide or a publication cannot change them between two of its checks. `attach`
and `detach` then hold the item's head `FOR SHARE` to their commit, so a save, a
taking out (§3.1.3) or a publication of the name waits for them, or they wait
for it and judge the head it left. The library's two routes take no lock of a
cluster or a machine, so neither order can deadlock. An `attach` of a profile
holds the profile's head and not the heads of the fragments that it pins: a save
of a fragment of the cluster's own can follow the write, and the comparison then
says that the row does not fit.

| Answer | When | The page says |
| --- | --- | --- |
| `403 forbidden` | no `author` on the cluster | the roles that would do (§9.4) |
| `404 not-found` | no such cluster or machine; a fragment or profile that is neither this cluster's nor in the library, also where another cluster has it; a `revision` that is not that item's | not found |
| `403 forbidden`, `rule: own-text` | `set`, `unset` or `leave-out` at a machine by a caller who does not pass. One fixed answer, given before anything looks at a text | "You may not read this machine's own settings, so you cannot type here." |
| `422 validation-failed`, `rule: revision-not-current` | `attach` of a fragment or profile of the cluster's own at another revision than the head holds, a removed head included; `attach` of a profile of the cluster's own that pins a fragment of the cluster's own at another revision than that fragment's head holds, a removed head included, and the detail names the fragment | For a pin of a profile: "Save the profile with the newer version first." |
| `422 validation-failed`, `rule: library-removed` or `library-reference`, or with no rule | `attach` of a shared revision that no adoption could take (§3.1.1): a removed name, a secret reference, another layer than its name | |
| `409 conflict`, `rule: stale-base` | `baseRevision` is not the revision of the row that is there now: the row changed, went or appeared. The refusal gives the row, where there is one, as `change`, `revision`, `author` and `at` | "NAME changed this at TIME. Read it again." |
| `409 conflict`, `rule: stale-base`, with `card` | no row of the card waits and `was` is not what the [card has now](#the-address-of-a-network-card). `card` tells this from the row above; `now` is there where the values are shown | "This card has changed. It now has: ...", and a second press writes what is typed |
| `409 conflict`, `rule: overlaps` | at one place, a path that holds, or is held by, the path of another row, or a card and a setting of that card | "Undo CHANGE first." |
| `409 conflict`, `rule: overlaps` | two rows of one fragment name or of one profile name, the cluster's own and the library's counted as one, at places that share a machine. Control planes and workers share none | "Undo CHANGE first." |
| `409 conflict`, `rule: comes-with-profile` | `attach` of another version of a fragment that a profile brings to a machine of the place, judged with the waiting changes counted in: a stored profile that a waiting change replaces or detaches does not count, and one that waits to be attached does. A waiting change that the write would no longer take brings and replaces none, as in the comparison. Two profiles that bring two versions are both taken, and the comparison blocks them. The refusal gives the profile as `profile`, with `id` and `name` | "PROFILE brings it. Attach a newer PROFILE or detach it." |
| `422 validation-failed`, `rule: role-not-here` | `set`, `unset` or `leave-out` of `machine.type`, or of a block that holds it | "A machine's role is not changed here." |
| `422 validation-failed`, `rule: secret-not-here` | see [Secrets](#secrets) | "Passwords and keys cannot be typed here yet." |
| `422 validation-failed`, `rule: text-too-large` or `text-too-deep` | a stored text that counts for the place is over a bound (§3.1.2, API revision 60), and no other of them holds a reference there. The source is not named | "A stored text that counts here is too large or too deeply nested to be read, so this change cannot be checked." |
| `409 conflict`, `rule: nothing-here` | `unset` where the place's **stored** own text says nothing at or inside the setting, also where a waiting `set` does. A list or a value around the setting says nothing of the setting itself | "This place says nothing of its own here.", with Leave it out here, Detach or typing, and Undo where a change waits there. Where the own text leaves out a block around the setting: "This place leaves out BLOCK as a whole. Take that out first." |
| `422 validation-failed`, `rule: not-a-setting` | `value` is empty (`null`), is more than one document, or holds an alias, a merge key, a `$patch` or a block with something in it (each setting is a row of its own, compilation §6.4); nests more than 64 lists and blocks deep; or `pointer` names what names a document or has the step `$patch`. A value with an alias, or nested that deep, is not searched for secrets, so `secret-not-here` answers before this one only for `!bwref`. The refusal gives the pointer as `path` | "Type the value itself." |
| `422 validation-failed`, `rule: text-too-large` | `value`, stated at its setting, is over a bound of a text (compilation §2.3 step 2) (API revision 63). Such a value is not searched for secrets either: it is refused first, and `secret-not-here` answers before this one only for `!bwref` in the value or a reference in a stored text there. The refusal gives the pointer as `path` | "This value is too large to be kept at this place." |
| `422 validation-failed`, `rule: contract` | this build does not render the cluster's Talos version; nothing decodes the value, and no stored text is read | "This build cannot check values for this cluster's Talos version." |
| `422 validation-failed`, `rule: not-decodable` | a wrong type or an unknown field for the cluster's Talos version | Talos's reason, with the typed text taken out (§9.4) |
| `422 validation-failed`, a rule of [typed values](#rules-for-typed-values) | as listed there | as listed there |
| `409 conflict`, `rule: list-full` | a new row where the cluster has 1,000 | "Undo a change first." |

Before the table's order, a `document` over 512 bytes, a `pointer` over 1,024
bytes or of more than 64 steps, a `value` over 64 KiB, or a card's addresses and
gateways over 64 KiB together is `422 validation-failed`, `rule: too-long`,
whatever the act, and `rule: not-built` answers right after `404 not-found`, as
does `card-one-machine`; only a card that cannot be changed is `not-built`
later. A `value` over 512 KiB
is `400 invalid-request`: the request decoder's bound on a member that can hold
a secret. So is a `value` of at most 64 KiB with `unset` or `leave-out`.

For a version that this build does not render, `unset` answers `contract` and
never `nothing-here`, at every place.

`unset` and `leave-out` take a whole document too, with an empty `pointer`.
`leave-out` is `not-decodable` where Talos has no setting at the path for the
cluster's version, inside a list included. An own text within the bounds of
§3.1.2 that cannot be read as settings refuses no write: the comparison is to
say why it cannot be read.

A repeat of a write at a machine (§7.2) by a caller who no longer passes answers
`403 own-text` and not the stored row, which holds the value. A stored answer
holds the value it was given with, so it stays in the caller's idempotency record
after Undo and after the cluster is deleted, like any answer. `attach` and
`detach` read no machine's own text and answer none, so they ask only for
`author` on the cluster, on a repeat too.

#### Secrets

**Step 2 takes no secret.** A typed value goes through the extraction of
[compilation §2.3](compilation.md#23-pipeline), with no mark and no declared
reference.

| Case | Result |
| --- | --- |
| extraction would make a reference, or refuses what it found as one (of a value of several documents it reads the first 16); the value holds `!bwref`, as a tag or in a text, however it is written and in whichever of its documents; or a text that counts for a machine of the place holds a reference at, under or around the setting. The texts looked at are the attached fragments, the cluster's own and shared ones, those that a waiting `attach` brings to a machine of the place included, where its revision is still the one that its head holds (one with no reference is not read, so its size refuses nothing), and the import bases for which the caller passes, never another | `422` `secret-not-here` for `set`, `unset` and `leave-out`. The answer holds the rule and nothing of what was found. No generation is committed: nothing goes to OpenBao, there is no claim and no row, and no log holds the value |
| for a card: what states its addresses, routes or DHCP, in a text that counts for the machine, those that a waiting `attach` brings included (read as for a setting: only a revision that holds a reference), holds a reference. A setting whose card cannot be told (chosen by hardware, any setting where a text gives a second name, or a VLAN whose number is a reference) counts for every card, and so does every reference in a text that writes anything under a tag that is not of its kind, such as `!!binary`, or `!!null` on a list. A member that is left out, null or empty states nothing, nor does the identifier of DHCPv6 | `422` `secret-not-here`. A key elsewhere in the card stays as it is, and neither the row nor an answer holds anything of it |
| a secret typed where nothing marks it | stored as text, as in any source today ([compilation §2.4](compilation.md#24-what-identification-does-not-promise)) |

`attach` looks at no text. So a value typed first and a fragment with a
reference attached over it are both stored, and the comparison marks the value
`does-not-fit`. The other order is refused: a card typed after a waiting
`attach` that brings a reference for it is `secret-not-here`.

Step 4 takes a typed secret before it removes today's way of giving one.

#### Rules for typed values

The address rules look at typed text only. An attached text is checked by Talos
alone.

| Refused | The page says | Talos itself |
| --- | --- | --- |
| the network address (IPv4 /30 and wider, IPv6 below /127) | "This is the address of the network itself." | accepts |
| the broadcast address (IPv4 /30 and wider) | "This is the broadcast address of the network." | accepts |
| a loopback card address, gateway or shared address | "A loopback address stays inside the machine." | accepts |
| a gateway and a destination of different families | "The gateway and the destination are not of the same kind." | accepts |
| two default gateways of one family for one card | "One gateway for IPv4 and one for IPv6 at most." | accepts |
| a card address that is no address with a prefix length, or the unspecified address | "Type an address with its prefix length, as 192.0.2.10/24." | refuses some |
| a card address with an IPv4 gateway, no IPv4 address and no DHCPv4 | "This card has no IPv4 address for that gateway." | accepts |
| a fixed card address at another place than a machine. A shared virtual address of the control planes is allowed | "A fixed card address is for one machine at a time." | cannot see it |
| the same name twice in the certificate names | "This name is in the list already." | accepts |
| a device setting written `/…`, `sys/…` or with `..` | "Type the path below /sys." | refuses only an empty key |

For a card the rules are `network-address`, `broadcast-address`,
`loopback-address`, `gateway-without-address`, `gateway-twice`,
`card-one-machine` and `not-decodable`. A refusal of one address or gateway says
which by `path`, as `/addresses/1`, and holds no value. One bad address refuses
the whole write.

#### The comparison

One machine per request. The server reads the stored cluster and the cluster
with the rows applied, as compilation §6.4 reads places, in one
`REPEATABLE READ` snapshot. It stores nothing, records no act, opens no secret
and calls no node; made-up text stands for each secret. The list is one read;
reading 100 machines takes seconds (compilation §6.4), so no answer holds them
all.

| Member | Content |
| --- | --- |
| `machine` | identifier, name and role |
| `changes` | the identifier and revision of each row of a place that the machine is in; for a machine with no recorded role also each row at `controlplane` or `worker`, with `reaches: false`. Where the list differs, the answer is outdated |
| `release` | the `Applied` release, or `null`, and `sameTexts`, below |
| `compared`, `reason`, `unreadable` | `false` with `no-release`, `no-import-base`, `too-large`, `todays-order` ([where](#a-setting-that-todays-order-still-decides)) or a reason of compilation §6.4. Nothing is then compared, and the page never says "no change". `unreadable` names the side that cannot be read, `stored` or `changes`; `todays-order` names none. With `stored`, where a waiting detach or new version leaves texts that read and [no value meets a block](#a-setting-that-todays-order-still-decides), `settings` still lists every setting of what the machine would get, each with `would` and with no `stored` or `changed`, and the clients say that what changes cannot be shown ([the save](#a-machine-that-cannot-be-compared)) |
| `settings` | each setting with what is `stored`, what the machine `runs` and what it `would` get, each with `from`, `beats` and `same`, or with `sides`; `changed`, and the rows that touch it |
| `published` | every setting in which the stored cluster, without the rows, differs from what the machine `runs`, whatever `sameTexts` says: "published, not on this machine yet" |
| `blocked` | "Cannot be saved": what Talos refuses in the result and not in the stored cluster, what the place rules refuse (`kind` `place`), and each stored row that the write would no longer take (`does-not-fit`), with its `settings`, its `change` and a `message` that holds no value |
| `refused` | what a publication refuses in the machine's selections, as §3.1.2 gives it |
| `warnings` | what the result would do that a person may not expect: the table below |
| `configuration` | what the machine would get, as YAML, secrets as their names |

- `would` is the stored result, today's order of composition included, with the
  decision of the place rules at each setting where they decide the texts with
  the rows otherwise, or give what a row wrote, or where a place's own text was a
  source of the stored one and is none with the rows. So a row that does not win
  moves nothing. Settings that today's order decides have
  [rules of their own](#a-setting-that-todays-order-still-decides). A side that a
  typed row wrote says `waiting: true` and names
  no revision; a side of an attached item says `waiting: true` and names its
  fragment and revision. `would.from.profile` is the profile that brings the
  text with the rows at that text's place, and there is none where no profile
  brings it there; an attach that changes only that name, and nothing in the
  order, does not stand in the setting's `changes`.
- The settings of a row of an item are those of the texts that it attaches,
  takes away or moves in the order, and those of a text that stays but that
  another profile then brings, never of the machine's own text; a row that
  changes none of them is listed in `changes` only. The attached texts, those of
  every fragment of an attached profile, count towards the 2 MiB below.
- A row of an item that the write would no longer take stands under `blocked` as
  `does-not-fit` and is not applied. So does a `detach` that reaches the machine
  beside an `attach` of its name, which a role recorded after both were written
  can bring about.
- Where an attach leaves a machine with two versions of one fragment, because a
  profile brings one or a row at another place attaches one, it stands under
  `blocked` with `kind` `place` and that row as its `change`, once for each row
  and fragment name. The `message` names the fragment, and the profile that
  brings one of the versions where one does.
- Where rows attach two revisions of one profile that reach one machine, which a
  role recorded after both were written can bring about, each of them stands
  there the same way, and the `message` names the profile.
- Where a refusal of the place rules blocks
  ([which one does](#a-setting-that-todays-order-still-decides)), the setting
  reads `would.decidedBy: undecided` and stands under `blocked`, also where the
  typed value is the stored one. Its `change` is the first row, in the order of
  the list, whose own value or leave-out, or a text that it attaches and that
  did not stand there, takes part, a row that writes a value before one that
  leaves out. Where no row takes part, as where a
  change removes what hid the refusal, there is no `change`, and the setting's
  `changes` in `settings` list the rows that stand there. A setting below a
  refused one is not itself said to be refused, and can read as it is stored.
- A block that holds settings is neither taken from the rows nor listed, unless a
  row names it, a refusal stands at it, or a value, or a list with something in
  it, that stood there is gone. What is only left out inside a value makes no
  block of it. A listed block in which a value stays has no `would`, also where
  a leave-out stands at it; an empty block that a row writes there is shown as
  the row writes it.
- `changed` compares what Talos writes for the stored cluster and for `would`.
  Nothing, a delete and an empty list or block are the same there, and so are
  nothing and an empty text that Talos writes by itself. A setting that the place
  rules refuse reads `changed: true`: nothing is composed at it.
- A stored row is judged again, by the checks of the write and over the machines
  that the write reads: a row that the write would no longer take, a pointer of
  more than 64 steps among them, is `does-not-fit`, with no word on which machine
  or text is the reason. The other rows are compared.
- The result with the rows is written out, composed alone and read again. Where
  the finished text does not say each value that the comparison shows, says a
  value where it shows one left out, or says one that it does not show, nothing
  is compared (`differs`). An empty list, block or text that Talos writes by
  itself is no value, and a value that Talos spells otherwise where it writes
  those settings without the rest (an unquoted `123` as `"123"`) is the same
  value. So is one that Talos does not write there either, as an empty text. What
  the place rules refused stays under `blocked`.
- Where the stored texts of the rows that reach a machine total more than 2 MiB,
  nothing is compared (`too-large`, `unreadable: changes`): the rows are listed
  and their texts are not read. A caller who does not pass is held to the same
  total before an attached text is read: over it, the rows are listed in
  `changes` and `settings` holds what the typed rows touch, nothing of an item.
  So is it (`too-large`) where the own text of a
  place with its rows in it is longer than 4 MiB as it is written out: each line
  carries the indentation of its depth; and where that text is over a bound of
  compilation §2.3 step 2, also where each row alone is inside them. A page tells
  the person to undo some of the changes. Nothing stored is lost. Measured once:
  14 waiting lists of short items, 9,433 in each, just inside the bounds, were
  compared in 6 s, and the test program that did it held at most about 320 MiB of
  resident memory, 47 MiB of it before the comparison.
- `runs` is the `Applied` release read as places from the import base, the
  assignment and the fragment and profile revisions that it records. That these
  records rebuild its texts is **read, not run**, until the change that builds
  this shows it. Where an adoption set `Applied`
  ([execution and recovery §6.3](execution-recovery.md#63-adopt)), the machine
  holds the release's import base and not its fragments: `runs` is that import
  base alone, with the name that the release filled.
- `sameTexts` says whether what the machine runs was made from the texts that
  this comparison reads for the stored cluster: the same import base revision and
  the same fragment revisions in the same order. Where an adoption set `Applied`:
  the same import base revision, and no fragment among the texts read. Only
  identifiers are compared, never a text.
- Every comparison says: "Changes made on the machine outside Bronzeward are not
  in this."
- A publication or an apply can move the stored cluster while the list stays the
  same, and no member tells of it. So a page reads the comparison each time it
  shows a machine, says when it read it, and never keeps one to show later.
- A value typed at a wider place does not move a machine that says its own: it
  `would` keep its own, with the typed one under `beats`.
- An Undo can leave two versions of one fragment on a machine: detach a profile,
  attach a fragment that it brought, then undo the detach. Nothing else changes,
  and the clash stands under `blocked`.

A warning refuses nothing. Each has a `kind` and a `message` that the page and the
command show as it is. A message holds names of cards and of eviction limits, and
no other value of a setting. Where a card's name comes from a secret, the message
says no card's name. Where a text of the machine, stored or with the changes,
holds a secret as itself under a YAML anchor, on it or on a block around it, no
warning names a card, and the warning is still given.

| `kind` | When | The message |
| --- | --- | --- |
| `eviction-limits` | a list of hard eviction limits is given that does not name each of the five that the kubelet has by default, and `mergeDefaultEvictionSettings` is not `true`; or the kubelet's `eviction-hard` argument is given without one of the five, an empty one too, whatever the merge says, because the argument replaces the merged list | "This list of eviction limits switches others off: nodefs.inodesFree. Add them, or set mergeDefaultEvictionSettings to true." The five and the merging were read in Kubernetes v1.38.0. Where the kubelet's image is of no v1.38 version it says "may switch". For the argument it says "may switch" too, and ends "Add them to the eviction-hard argument of the kubelet." Where the argument comes from a secret, what it names is not known, and no warning is given. |
| `two-default-gateways` | two default gateways of one address family and one priority in the main table | "Two cards have a default gateway of the same priority (IPv4): eth0 and eth1. Only one is used. Take one away or give one another metric." |
| `no-address` | the level of an address, below, is lower with the changes than today | At level 0: "No card that leads out of the machine gets an address of its own from these settings. If the machine gets none in another way, it leaves the network." At level 1: the same first sentence, then "Talos asks for one by itself only on cards that the settings do not name." |

- The warnings read the configuration that the comparison shows as `would`,
  today's order of composition included. They read a secret as a made-up text, so a
  secret key does not stop them. `eviction-limits` and `two-default-gateways` do not
  say whether the machine's settings of today give them too. `no-address` compares
  `would` with today's configuration.
- The level of an address is what Talos 1.14 and 1.15 do with a configuration:
  - **2**: a card gets an address; or a BGP instance is configured, which can reach
    an address that stands on no card that leads out; or Talos asks by itself and
    the old interface list has no entry for a card that leads out.
  - **1**: Talos asks for an address by itself, on the cards that the settings do
    not name, and the old list has such an entry, an ignored one too.
  - **0**: neither.
- "Name", here and in the sentence of level 1, means an entry of the old interface
  list or a link document. Another document that names a card, as an
  `EthernetConfig`, does not stop Talos from asking there.
- Talos asks by itself where no link document and no DHCP document is configured.
  A card gets an address from an address of a link document, from an address or
  `dhcp` of an entry of the old list and of its VLANs, and from a DHCP document. It
  does not count where it is `lo`, a dummy or a WireGuard card, or where its link
  document says `up: false` and no link alias is configured. Talos sets the card of
  a `VLANConfig` up whatever its `up` says, so that one counts, also where the old
  list calls its name a dummy. A VLAN of the old list is down where a link document
  of its name says `up: false`. A virtual address is no card's own. An entry of the
  old list that is ignored adds nothing.
- `no-address` reads the settings alone. It does not know an address from an IPv6
  router advertisement, from the kernel's arguments or from the platform, so the
  warned machine can stay reachable.
- A card is counted as addressed, and the warning can be missing, where the
  settings cannot say: a selector of the old list or a link alias that matches no
  card, DHCP of the old list after an ignored entry of the same name, a VLAN on a
  card that is down, a member of a bond or bridge with an address of its own, and a
  veth pair with an address that leads nowhere.
  Where Talos still asks by itself and the old list has no entry, nothing says which
  cards there are, and as long as that stays so there is no warning.
- `warnings` is `[]` where there is none. It is absent where the answer shows no
  result, and where Talos does not load that configuration. With entries
  under `blocked`, the warnings are of what the comparison shows.
- A gateway is counted where a link document or the old interface list writes a
  default route. Priority is Talos's: the metric, 1024 where none or 0 is
  written. A gateway that a DHCP server gives stands in no text, so it is not
  counted. A selector of the old list counts as one card: the texts do not say
  how many cards it chooses. Two priorities that would read as the same sentence
  give one warning.

#### A setting that today's order still decides

On an imported cluster many settings are decided by the order in which today's
texts are put together, not by their place
([compilation §6.4](compilation.md#64-which-text-gives-a-setting)). The
comparison computes a change there, save in one case. It needs all three of
these at one setting:

- the texts that reach the machine, stored or with the changes, write both a
  value there (a text, number or boolean, or a list with something in it) and a
  block or a setting inside one. A leave-out or a delete is neither. All that a
  text writes counts, also what the rules refuse in it, and one text can write
  both, in a document that it holds twice;
- today's order decides at, inside or around that setting, in the stored texts
  or in what the changes of items leave of them;
- a waiting row stands at, inside or around it.

The machine is then not compared (`todays-order`): `settings` holds only that
setting and the settings that this order decides and a row meets, each with what
is `stored` and the rows, with no `would` and no `changed`. In `blocked` it lists
only a change that does not fit what the cluster holds, not what else would stop
a save. Such a clash can stand only in a free map, as the kubelet's extra
configuration or the audit policy.

| Change | What the machine `would` get |
| --- | --- |
| a newer version of an attached item, or another item of its name, at the place where the old one stands | it takes the old one's position in today's order, and the order goes on deciding. The position is the one that the machine's selections give after all waiting changes: where a detach takes away the profile that gave the old version its position, the new version stands where the remaining selection puts it. The fragments that both versions of a profile pin stand in the newer one's order. The other texts that stay follow the order in which the machine would compose them with the changes |
| the same at another place | the old one goes, as by a detach, and the item is newly attached |
| a detach | what the remaining texts say, in today's order |
| a typed value, a leave-out or a newly attached item | the place rules decide. Where it wins, it is taken. Where it does not, today's value stays. So a newly attached item does not win over the text that the machine was imported with |
| any other setting | it keeps its value |

A setting that stays with the order reads `decidedBy: order`, or `together`
where Talos put it together, and a value that was typed or attached there and
does not win stands under `beats` or `sides`.

A refusal of the place rules that the stored texts did not have blocks where a
row's own value, leave-out or attached text is a side of it. Where no row is a
side, it blocks where today's order did not decide the setting before. A refusal
of another kind than the stored one at that setting counts as one that the stored
texts did not have. Every other refusal blocks nothing: the setting stays with
today's order, and nothing at or inside it is taken, nor is a block around a
value that stays there left out or emptied. An `unset` there gives what that
order says without the value that is unset.

Where the stored texts cannot be read, they had no refusal, and what counts as
the order deciding before is read in the texts that the changed items leave. The
clash of a value and a block above is read in those texts too, and in them with
the changes: a text that a change takes away takes no part. Where it is found,
the answer is the one of the stored texts, with no settings.

At an empty block `would` can differ from a composition of the texts with the
changes: where a change writes or leaves an empty block that wins nothing else,
`would` can say nothing, and it can keep an empty block that such a composition
drops. A save writes what `would` says.

Where the texts that a change of an item leaves cannot be read, nothing is
compared, with that reason and `unreadable: changes`. Where the stored texts
cannot be read either, their reason and `unreadable: stored` stay.

#### Who gets what

| Read | A caller who passes | Every other caller (a viewer, a service, an author who does not pass) |
| --- | --- | --- |
| a row in the list | with its value, or a card's addresses, gateways and DHCPv4 choice | setting, card or item, place, author and time; no value |
| the comparison | all members above | `machine`, `changes`, `release`, `withheld: true`, and in `settings` every setting that a row touches, changed or not, taken from the rows and the library texts alone: the library's settings at or inside a row's setting, else the row's own; for a row of an item, the settings of the texts that it attaches and takes away. No values, `from`, `beats` or `same`; no `compared`, `reason`, `unreadable`, `refused`, `published`, `blocked`, `warnings` or `configuration`. The page says "not compared for you" |

For a row at another place than a machine, `author` on the cluster, as a person,
reads the value.

#### What the clients show

- The page says that saving comes with step 4.
- The cursor stays on the changed row; after Undo, on the row that came back;
  after a refusal, in the field, which keeps the typed text.
- Beside the choice of address order: "v1 sorts by the address, v2 prefers the
  smaller network; unset is v1."
- The command line has `bronzewardctl config set`, `unset`, `leave-out`,
  `attach`, `detach`, `cards` and `card`, and `changes show` and `undo`.

#### With the rest of this contract

- Recovery mode accepts a change as it accepts a draft (§12.2), and a restore
  treats one as a draft (§12.3).
- Deleting a cluster (§3.6) deletes its rows.
- The list, the write of a `set` and Undo are API revision 55, the write of
  `unset` and `leave-out` is API revision 58, the comparison is API revision 62,
  the address of a card is API revision 64, `attach` and `detach` of a fragment
  API revision 65, the comparison's `warnings` are API revision 66, their kind `no-address`
  API revision 68, `attach` and `detach` of a profile API revision 69 (§9.1). The list shows a
  machine's value under the same test as the read of its import base (§3.2.1).

#### Tests the contract requires

Each with a control that can fail.

1. Publications, plans and releases are the same with and without waiting rows.
2. Each refusal, and which one answers where two apply; no row changes.
3. A refused secret leaves no row, claim or OpenBao write, and no value in any
   log, act or answer; the act of an accepted write holds no value.
4. Two machines that differ in a hidden value and are otherwise in the same
   state, each release made from the same revisions of its machine as the other,
   give a caller who does not pass the same answer to every write, and the same
   comparison, identifiers aside.
5. Of two writes with the same `baseRevision`, one is refused.
6. The same rows, once stored, give the same comparison, whatever the order in
   which they were written.
7. A value typed over one of the import base changes the result; the stored base
   does not change.
8. `unset` beside a library item at the same place, and where the place says
   nothing; `leave-out` over a wider place and over the library.
9. A newer version attached; the profile refusal; a three-layer profile detached
   at the workers, with the control planes keeping all of it; another cluster's
   fragment; the Undo case above.
10. The comparison: a cluster just imported, with a fragment published and not
    yet applied, whose setting stands under `published`, never under `runs`;
    `sameTexts` `false`, also where only the order of the fragments differs; no
    `Applied` release; a machine that
    cannot be read; each reader of "Who gets what", with a hidden base and a
    file import.
11. Each rule for typed values and each warning, with an accepted value beside
    the refused one.
12. Deleting the cluster removes its rows.
13. A machine with no recorded role: a row at `controlplane` or `worker` does
    not reach it, and its comparison says so.

#### Chosen, and not chosen

| Chosen | Not chosen, and why |
| --- | --- |
| one list for a cluster | a list for each person: they would collide only at saving |
| a table of its own | today's draft: a publication reads it, and its assignments are per machine and need a layer |
| secrets are refused | taking them now: a second path for secrets |
| a row stays until Undo | removing a row that equals what stands: the removal would answer a guess about a hidden value |
| typing at a machine needs the right to read its text | letting every author type: `unset`, the secret refusal and the result would answer guesses about that text |
| no order among rows | the order of writing: a result that depends on it cannot be read from the list |

### 3.8 Versions

**Decided** (ginsys/bronzeward#1733). It is
[step 4](../design/way-of-working.md#step-4-save-a-version) of the way of
working: a person saves the changes that wait (§3.7) as a version, reads all
versions and goes back to one. Today's plan and approval send a version.
**Built:** the list of versions and the two numbers of a machine (API revision
70), and the read of one version (revision 72). The rest is **decided, not built**: until it is built, drafts and
publication (§3.1, §6) work as written there, and a release is made by a
publication only. Places,
and which text wins, are
[compilation §6.4](compilation.md#64-which-text-gives-a-setting).

#### A version

| Rule | Test |
| --- | --- |
| A version is a release that has places. Every release of a cluster is a version, one made before this step too | the list of a cluster with older releases holds each |
| Its number is its position among the cluster's releases, from 1, in the order of their publication times: each commit gives a later time than the cluster's last. The number is not stored. Releases made before that rule may share a time; they keep one order | releases of both kinds; later saves move no earlier number |
| A version never changes | the database refuses an update of its rows |
| A save sends nothing. The version becomes the `Desired` release of each machine it covers, as a publication does | a save creates no plan and no operation that reaches a machine |
| It covers each machine of the newest version and each machine with a waiting import | a machine never imported is in no version |
| It is compiled and committed as a publication is (§6), with its sources taken from its places | the same texts give the dependency records and refusals of a publication |
| Its release belongs to one draft of the cluster that no draft route lists or takes, so that a release still names a draft | `GET /drafts` does not list it |
| A plan still binds an assignment revision. The first save that covers a machine moves its assignment to a revision that selects nothing | a plan of an earlier release of that machine is refused after the save |

#### The two numbers of a machine

| Shown | Read from |
| --- | --- |
| should run | the number of its `Desired` release |
| runs | that same number where the machine is not pending convergence ([execution and recovery §1](execution-recovery.md)); else the number of its `Applied` release; "as imported" where an adoption set `Applied` and it is pending; nothing without `Applied` |

Nothing is sent and `Applied` is not rewritten. The content-equal verdict
(choice §17.87) compares a version's places where it compares an assignment's
selection for a publication: the same own texts, reference for reference, and
the same attached revisions. Else there is no verdict. Test: a version that
changes only a typed secret gives no machine that runs the old one the new
number.

#### What a version stores

| Stored | Holds |
| --- | --- |
| the save draft | one for each cluster |
| the mark of a saved cluster (`cluster.saved`) | set when its first save is asked for. From then no draft of it is published, and the release before this step approves none of its plans by a standing rule |
| a save's request | its operation, the base version, each waiting change it takes with its revision and author, each waiting import, the machines it covers, and those accepted without a comparison |
| a version | that a save or going back made its release, and for going back the version returned to. A release without this record was made by a publication |
| the places of a version | for `all`, `controlplane`, `worker` and each machine: the own text, sanitized, with its reference rows and the places of the settings that a change wrote in it and that still stand there (never a value); the attached revisions in order, each with the name it was shown under at the save, the profile that brings it and the machines that have it so (at a place that several machines reach, not all of them need to; a machine reads only the rows that name it); and [who wrote](#who-wrote-a-version) what stands there |
| the machines of a version | the order of the machine's texts; its result, which is either "the texts of release X" or one sanitized text with its references, where release X holds texts of its own for the machine, composed from the same import base revision, and is not this one; whether it was saved without a comparison. Its role and the import base revision that its own text comes from are those its release records |
| the shown name of a library item | empty until the item is renamed |
| references | `waiting_change_reference` and `own_text_reference`, each with its generation, which the typed CA-key reference has not. The orphan report (§6.4) counts them |
| `release_own_text` | the own texts that a release was compiled from. Its read accepts them as a source or an override |

The result of a machine is stored because the places alone do not always give it:
a setting that today's order of composition decided, or that Talos put together,
cannot be made again from them, and a comparison opens no secret.

A saved version holds a fragment revision at a place once for each reason it
stands there: by itself, and once for every profile that brings it. So a detach
of one leaves it by the others. Test: two profiles that bring one revision.

The place of a written setting can hold the name of a label or of a file, so it
follows the readers of the own text that it belongs to. A new import of a
machine leaves none of its places. Test: a saved version imported again.

A text is stored once: a machine's place with no own text of its own has its
import base as its text, and a place whose text did not change names the same
text in the next version.

#### Who wrote a version

A save removes the waiting rows that it takes, so the version keeps who wrote
them. The author of a change is the person who wrote it last, also where one
person changed a change that another typed. The self-approval mark (§10.5) of a
plan of a saved release reads these:

| Rule | Test |
| --- | --- |
| `authored-change`: the approver wrote a change, or made an import, that the save took | a typed value that another person saves and this one approves |
| `authored-reused`: the approver wrote what a place of the version holds from an earlier one, a revision attached there, or what a release named as a machine's result holds | a later version that kept the value; a fragment that another person attached |
| Who wrote a place is kept for each place, and the next version takes it over: the authors of its texts and of its list of items, those who removed something included | a detach, and an unset |
| The first save takes a place's authors from the records of the newest publication release, those who attached an item included | a first save after publications |

The mark can name a person whose text no longer stands. A mark never blocks an
approval.

**Nothing is converted.** The places of a release made before this step are read
from its records when they are asked for: its import base is the machine's own
text, and its fragments and profiles stand where compilation §6.4 places them.
No import base is ever changed.

#### Who reads a version's texts

A machine's own text in a version, and its result, come from one import base
revision: the import, also for every later version whose text comes from it,
and the new one from the version that saves a second import on. An older
version keeps the old one.

| Rule | Test |
| --- | --- |
| Where this section, §3.1.2 or §3.7 asks whether a caller may read a machine's own text of a version, the test is that of §3.7 with that revision: the importer of a file import, who continued its review, a hidden copy | each reader, for a version before and after a second import |
| Hiding that revision (§3.2.1) hides the machine's own text and result in every version that comes from it, and the release review and plan diff of their releases | hide, then each read of an older version |
| The own text of a wider place holds typed values only, and is read as a waiting row there (§3.7) | a viewer and an author |

#### The routes of versions

| Route | Does | Who |
| --- | --- | --- |
| `GET /clusters/{id}/versions` | the list, paged, newest first: release, number, author, time, and whether a save, going back or a publication made it | any role on the cluster, a service included |
| `GET /clusters/{id}/versions/{release}` | its places and machines, with each own text for a caller who [may read it](#who-reads-a-versions-texts) | the same |
| `POST /clusters/{id}/versions` | saves, or goes back: `202` with the operation, as a publication (§8) | `publisher` on the cluster, a service included |

The read of one version answers, beside the members of the list:

| Member | Content |
| --- | --- |
| `places` | `all`, `controlplane` and `worker`, each with its fragment revisions and the machines that get each one. Read for one machine, a place lists them in its composition order; one stands twice only where the orders of the machines contradict each other. A revision that only a profile's pin reaches, on no machine's assignment, is not shown |
| `machines` | each machine of the release: its name (the one it has now, not one of the time of the release), its role (as the release records it, else as its import base does), `attached` (the revisions that stand at this machine alone: a workload's and an override's, and a role's where no role is recorded), `importBase` (the revision its own text comes from, `null` unless `ownText` is `read`), `ownText` and `document` |
| `ownText` | `read`, `hidden` or `not-read`: what the configuration read (§3.1.2) says of the same revision, its other answers that give no text being `not-read`. `document` is the stored text only with `read`, and is not selected otherwise |

| Member of the `POST` | Content |
| --- | --- |
| `base` | the newest version that the caller read; left out where there is none |
| `changes` | each waiting change with its `revision`, and each waiting import: all that wait |
| `machines` | the machines that the version is to cover |
| `notCompared` | the machines accepted [without a comparison](#a-machine-that-cannot-be-compared) |
| `back` | to go back: the version to return to; then there is no `changes` |

The write takes an `Idempotency-Key` (§7) and `Bronzeward-Expected-Epoch`
(§9.1) and records an act (§10.5).

#### Saving

| Answer | When |
| --- | --- |
| `403 forbidden` | no `publisher` on the cluster |
| `409 conflict` naming the operation | a save of the cluster is queued or running |
| `409 conflict`, `rule: stale-base` | `base` is not the newest version, or `changes` or `machines` differ from what is there now |
| `409 conflict`, `rule: changes-wait` | `back` while a change or an import waits |
| `422 validation-failed`, `rule: too-large` | the waiting texts are over the bound of the comparison (§3.7): undo some of the changes |
| `422 validation-failed`, `rule: no-machine` | the version would cover no machine |
| `422 validation-failed`, `rule: not-saveable` | what the comparison puts under `blocked` (§3.7): a stored row that a write would no longer take, what the place rules refuse, what Talos refuses |
| `422 validation-failed`, `rule: not-readable` | a machine cannot be read with the changes; the answer names the machine, the reason and [the way out](#a-machine-that-cannot-be-compared) |
| `422 validation-failed`, `rule: not-compared` | a machine that is not compared is not in `notCompared` |
| as a publication | §6.1 and §6.2 |

| Rule of the commit | Test |
| --- | --- |
| it removes exactly the changes and imports that the request names, each at its revision | a row written while the save runs stays |
| it fails `409` where one of them changed or went, or another version was committed since | both cases |
| a save that fails, is refused or is interrupted keeps every row and import, and can be asked again | a restart between request and commit; OpenBao away |
| the save sets the mark of a saved cluster while it holds every `MachineState` of the cluster `FOR UPDATE`, after the machines and before the cluster row. So a draft publication, or a plan that a rule would approve, commits wholly before the mark or sees it. A publication that commits first makes the save `stale-base` | both orders, held at the lock, for a publication and for a plan |
| the save inserts its publish job already claimed, with its own server's lease, so a server of the release before never takes it. If that server dies and the lease lapses, the release before ends the job as failed with `rule: saved-cluster`, and the person saves again | a server of the release before beside a save, and a lapsed lease |
| a save that fails leaves the mark | a failed first save: no draft of the cluster is published |
| this release never runs a draft publication, a queued one included | a queued one at the update |

Test each refusal of the first table: no row, version or release changes.

#### The result of a machine

A save starts from the newest version and applies the changes as the comparison
(§3.7) computes `would`.

| Rule | Test |
| --- | --- |
| A machine of which no setting changes keeps the texts of the newest version, so its configuration has the same bytes | equal digests across a save, on data written by `v0.1.0-alpha.1`, `v0.1.0-alpha.2` and the last release before this step |
| Else its result is the finished text that the comparison writes out, and the release holds what that text composes to | the release equals `would`, setting by setting |
| A machine with a waiting import takes the imported text as its own text, and what was typed at that machine before is gone. Attached items and waiting changes of its places apply, decided by the place rules alone: there is no old order to keep | a new machine, and one imported again |
| A machine that the newest version does not hold takes an item of `all`, or of its role, where every machine of its own role in that version has that item, at that revision. Where no machine of the version has its role, or it has none, every machine that the place reaches decides. The same holds for a machine of a saved version that is imported again with another role. What it does not take is named, with the item, the place and how many of those machines have it. An item of which the machine holds another revision at its own place is not taken either: its own stays, and the item is named | detached at the workers, then a new worker, which does not take it, and a new control plane, which does; detached at one worker, then a new worker; the first worker of a cluster; another revision at the machine, then imported again with another role |
| A save never starts from the import base of the `Applied` release | import, save, change, save, all before an apply: the second version holds the imported settings (ginsys/bronzeward#1696) |

**A setting that today's order still decides** is computed as
[§3.7](#a-setting-that-todays-order-still-decides) says.

#### A machine that cannot be compared

The save judges the result **with** the changes, by the comparison's `reason`
and `unreadable` (§3.7):

| The comparison of a machine | The save |
| --- | --- |
| `no-import-base`: the machine was never imported and no import waits | it is not covered |
| `no-release`, or a new import: nothing was there before | saved as any other. It shows what the machine gets; nothing goes into `notCompared`, and rules work |
| a reason of compilation §6.4 with `unreadable: stored`, and the result reads | saved without a comparison: named in `notCompared`. The comparison shows what it would get and says that what changes cannot be shown |
| `not-composed` from the import itself, where the result is made with the real values | saved without a comparison, the same way |
| the result cannot be read (`unreadable: changes`, or stored texts that the changes leave unreadable) | refused `not-readable`, with the way below |
| `too-large` | refused `too-large` |
| `todays-order` (a value against a block, above) | not settled: the step that builds the save says it (ginsys/bronzeward#1733) |

The way out of `not-readable`:

| Reason ([compilation §6.4](compilation.md#64-which-text-gives-a-setting)) | Cause in an attached item | Cause in the machine's own text |
| --- | --- | --- |
| `secret-not-text` | detach it, or attach a version without that secret | import again without the mark |
| `not-composed` | detach it, or attach a newer version | from a mark: import again without it. Else the save reads the real values, below |
| `not-settings` | detach it, or attach a newer version | **no way in Bronzeward**: change the node outside it and import again |
| `differs` | detach it, or attach a newer version | **no way in Bronzeward**, as `not-settings`: a typed value or a setting left out changes nothing here |
| a text over a bound | detach it, or attach a smaller version | typed: Undo. Imported: as `not-settings` |

One such machine stops a save of a change that reaches it, and the refusal names
it.

| Rule for a machine saved without a comparison | Test |
| --- | --- |
| Where the import itself gives `not-composed` (identification, or Talos's joining), the save composes the result with the real values, in memory only | such an import is saved; no value is stored or logged |
| The comparison names the machine as not compared, with the reason and the changes that reach it | the answer |
| The request names it in `notCompared` | refused without it |
| No standing rule approves a plan for it while any version after the one it runs, up to the planned one, saved it without a comparison. So a plan that a person approved must apply those texts first | a fitting rule, a later save, and after a person's apply |

#### A typed secret

| Rule | Test |
| --- | --- |
| A typed value is a secret where identification knows the field, where the write says `secret: true`, or where the setting holds a secret today, marked or not: that is how one is changed | each of the three |
| "Holds a secret today" is judged from the texts that §3.7 looks at: the attached fragments, and the import bases for which the caller passes, never another. So a caller who does not pass gets the same answer, and the same row list, whatever a hidden text holds | two clusters that differ only in a secret of a hidden base |
| Where the caller does not pass, the page says beside the field that a password or key must be marked as a secret, because the server does not tell them that one is there. Without the mark such a value is stored as plain text | the page of a caller who does not pass |
| It goes through the ingress of a draft write ([compilation §2.3](compilation.md#23-pipeline)): a staging claim, one create-only generation, then a row with the sanitized text and its reference rows. The value is held in memory only | no value in the database |
| No act, log or answer holds the value, its length or a digest of it, beyond the keyed fingerprint of the idempotency record (§7.1): a change's `value` is keyed there, and `secret: true` is part of the fingerprinted body. The comparison says "a new secret", never whether it equals the old one | every output, with a marked value |
| A second value makes a new generation and removes the first one's reference rows in the same transaction; Undo removes them too. That generation is then a reported orphan, never used again | the orphan report |
| A refused or failed save leaves the row and its generation | save again |
| `!bwref` typed, a setting inside a value that is one secret, a network card whose addresses hold a secret, and a secret in the library stay refused | each |
| Writing one needs what writing that change needs (§3.7) | a caller who does not pass |

#### Going back

A person compares first: `GET /clusters/{id}/changes/comparison?machine=<id>&back=<release>`
is the comparison of §3.7, with its "Who gets what", where `would` is what going
back gives. A machine that it does not compare goes into `notCompared` of the `POST`,
as for a save.

| Rule | Test |
| --- | --- |
| The comparison and going back are refused while a change or an import waits | `changes-wait` |
| `would` is what the new version then holds | compare, go back, read |
| A new version with the places and results of the chosen one. Nothing is sent | the chosen version does not change |
| A machine imported since keeps its own place and its result of the newest version, so its configuration has the same bytes. The places `all`, `controlplane` and `worker` are the chosen version's | one added machine |
| The comparison and the answer of going back name such a machine and say that it keeps what it has now | both |
| Its shared places then no longer give its result, so the next comparison shows what the older shared settings would change on it, and the person decides there | go back, then compare |
| Where the chosen version and the newest one both hold a secret at the same place and setting, or in the same machine's result at the same setting, the newest stays | a password replaced since stays new |
| A setting that is no secret in the chosen one, or is not there, is as the chosen one says | a secret turned into text, and removed |
| A release made before this step can be chosen | back to such a release |
| An item renamed since shows its name of now where it can be changed; one taken out of the library comes back at its revision | both |

#### Renaming a library item

`POST /fragments/{id}/renames` and `POST /profiles/{id}/renames` take the new
`name` and `baseName`, the name that the caller read. Who may is who may save in
the library (§3.1.3). Only library items are renamed.

| Rule | Test |
| --- | --- |
| It changes a shown name. The stored name stays the key, so versions, rules, waiting changes and adoptions follow, and no revision is made | a rule and a waiting `attach` before and after |
| The name follows the rules of a new one, and no other library item of the kind may have it as a stored or a shown name: `409 conflict`, `rule: name-in-use` | each |
| The pages of a version, release, plan and approval show the name at the save; a release from before this step shows the stored name | a version before and after |
| The Library, Changes, Configuration, the rules and "where used" show the name of now | each |
| The release before this step knows no shown name and can create an item under one while both run, or when started again. The new server then lists both as "name held twice" and refuses a command that names it, naming both identifiers. A rename ends it | created by the earlier release |

#### Plans and rules for a version

A plan and its approval bind release, machine and import base as today. A plan
of a version is made only while that version is the machine's `Desired` release,
else `409 conflict`, `rule: not-desired`. A standing rule (§10.3.3) keeps its
other conditions and reads places in place of assignments:

| Operation | It fits when | Test |
| --- | --- | --- |
| `apply-config` | the own texts at every place that reaches the machine (all, its role, the machine, the imported text included) are those of its `Applied` release, references included; every attached revision that reaches it is in the rule's content, and at least one is attached | an own text changed at each place; a changed secret; a newer library version that the rule does not name |
| `adopt` | every attached revision that reaches the machine is in the rule's content | with and without one outside it |

#### Waiting changes and open drafts at the update

| Rule | Test |
| --- | --- |
| Waiting changes stay and are judged again. One that is refused reads `does-not-fit`, and Undo removes it | rows written by the release before |
| An open draft is read and discarded, never published or changed | each draft route |
| `check-library` (§11 rule 11) names every open draft, also of a cluster with no import base | such a cluster |
| It names each machine for which a save with no change would give another configuration digest than its newest release | a seeded difference |
| It names each machine whose imported text is `not-settings` or over a bound | such a machine |

#### Import and adoption until step 5

| Rule | Test |
| --- | --- |
| `POST /ingestions` takes no `draft`. Its commit writes the import into the save draft; it waits, Changes lists it, and Undo drops it. A later import of the machine replaces it | each |
| Adoption is as today: a plan `adopt` and its approval, after the save | drift, and a new machine |
| After an import the machine's own text holds all that the node runs, what fragments gave included. Own text wins, so a later change of a fragment or at a wider place does not reach the machine at those settings. The comparison shows both values, and the page says "This machine says this itself. Remove this machine's setting to take the other one." Nothing thins it by itself | a fragment changed after an import; then `unset` |

#### Routes that end

| Route | Answer |
| --- | --- |
| every write of a draft but discard, publication, thinning, the proposals, and `POST /ingestions` with `draft` | `409 conflict`, `rule: drafts-ended`, "Drafts ended. Change a place and save a version." |
| the reads of drafts, and discard | as today |

This is an exception to [client contracts
§7](client-contracts.md#7-compatibility-and-versioning) item 6: the previous
release's clients cannot write or publish a draft against this release. Their
reads work. The first change after the release that holds step 6 removes the
answer. Test: each route with the previous release's client.

#### Versions and the rest of this contract

- Recovery mode treats a save and going back as a publication (§12.2), and a
  restore treats a version as a release (§12.3).
- Deleting a cluster (§3.6) deletes its versions.
- The configuration read (§3.1.2) and the comparison (§3.7) read the newest
  version and not the heads.
- What takes a release's sources through its assignment takes them from a
  version's places: the content-equal verdict, the rules and "where an item is
  used".
- The schema gains tables, and columns that may be null or have a constant
  default, the shown name among them. Rules are loosened, which every row of the
  release before meets (§11 rule 8):
  - a dependency's reproduction source may name an own text;
  - in a version, an effective dependency may also be declared by an own text of
    that release, or by a fragment revision that a place of the version or the
    release that holds the machine's result has;
  - an own text's reference may be the typed one to the Talos CA key;
  - the rule that a release's sources hold one revision of a fragment name does
    not count a row that a version copied from another release, because going
    back can need two.

  The release before this step already reads the mark of a saved cluster, the
  new references and the own texts of a release, so it can run beside this one
  and be started again.
- The release before this step knows no versions. Beside a saved release, for
  the time of an update:

| What it does | Effect |
| --- | --- |
| A person approves a plan of a saved release | the mark can hold `created-plan`, `published`, `owned-automation` and `authored-reused`, never `authored-change`, and nothing for a typed value |
| The equivalence check and the proposals read a saved release | they compose it from its import base alone, and the check finds no key record at an own text |
| A person reads the configuration of a saved machine | it shows the import base in use with nothing attached: until the version is applied the one applied before, or a published split of it that the version took (§3.2), and `no-import-base` where no release of the machine was applied |
| A person accepts such a proposal | it writes a draft that cannot be published (§11.1), which the person discards. No standing rule approves a plan of the cluster |
- Routes and members take the next free API revision (§9.1) when built, with
  their rows in the tables of §9.2, §10.3.4 and §10.6.

**Not solved:** one secret cannot be given at a second place by naming it; a
fragment of one cluster cannot be edited between this step and step 6 (detach it
and type); the memory that a save of a large cluster takes is not measured
(ginsys/bronzeward#1784).

#### Chosen for versions

| Chosen | Not chosen, and why |
| --- | --- |
| a version is a release | a record with its own artifacts: a second way to apply |
| the result of each machine is stored | places alone: some settings cannot be made again from them |
| nothing is converted | rewriting releases: they are immutable, and it would open secrets |
| a typed secret waits as a reference | holding the value until the save; keeping drafts for secrets |
| a save takes all that waits | chosen rows: a state that nobody compared |
| a new machine takes what the others of its role have | every item of a place that reaches it: what was detached from all workers would come back with the next one |
| a shown name | a new head with copied revisions, or renamed stored revisions |
| a rule reads the texts | the composed result: an own change could pass as equal |
| the old routes answer `drafts-ended` | keeping them beside versions: two ways that contradict |

## 4. Revisions and optimistic concurrency

Design: [§7.2](../design/Talos_Configuration_and_Machine_Management_Design.md#72-relational-revision-model-and-backend-contract),
[§11.1](../design/Talos_Configuration_and_Machine_Management_Design.md#111-api-style).

A record the §3 table marks revisioned, and a head's head revision (§3.1),
carries an integer `revision`, incremented by every write. Every write to a
mutable record is conditional, in one of the three forms of §15 invariant 3: a
fenced `UPDATE` (§5.1), a write under a row lock the same transaction took
`FOR UPDATE` and then checked, or a compare-and-set on the revision. The
compare-and-set is the form for a revision read outside the transaction (an
`If-Match`, a draft's base, a revision an operation bound):

```sql
UPDATE draft
   SET revision = revision + 1, etag_token = $new_token, ...
 WHERE id = $id AND revision = $expected;
-- 0 rows: stale write, refused
```

This is the mechanism DB measured: 20 rounds of 8 writers holding the same
read gave 20 accepted revisions and 140 conflicts, and the control without the
revision predicate lost 140 updates
([DB §4.1](../design/research/20260924-database-semantics.md#41-s1-stale-revision-rejection),
rows 001–003).

### 4.1 ETags

A revision number a request presents as a precondition is only ever inside a
strong ETag that also carries a random token, replaced on every write
**(choice §17.2)**:

```text
ETag: "5-m3oxmlfh6phr7aigshdydcb4ji"
```

The server compares the whole value. After a restore, a record's revision 5
can be issued again with other content (DB §4.7); its token will differ, so an
ETag issued after the backup never matches a reissued revision. An ETag of the
revision the backup holds still matches the restored record, whose content it
describes; the epoch does not enter the ETag.

A response body may also report a revision number on its own: a draft's
`revision`, a draft entry's `base`, a source's `headRevision`, an operation's
or a release's `draftRevision`. It describes the record as of that response,
for reading and for ordering within one database state. No request takes a
bare revision number, so a restore that reissues one can never make it match
**(choice §17.35)**. A request that binds an immutable record names the
record's identifier, which is never reissued (§2): an approval binds its plan
by the plan's identifier in its path, and the plan's content cannot change
under it (§9.3). A draft write's `baseRevision` is such an identifier (§3.1):
the revision the author read, not the head's counter.

Mutations of a draft require `If-Match` with the draft's current ETag. A
mismatch is `412 precondition-failed`; a missing header is
`428 precondition-required`. The handler compares `If-Match` before it runs
ingestion, so a stale edit creates no provider generation, and T1 compares it
again under the draft's lock (§5). `POST /ingestions` writes its draft later,
from an `ingest` job: its T11 compares `If-Match` before it creates the
operation, which binds it, and the job's T1 compares that bound revision
instead. Heads, clusters and machines are not written
through `If-Match` by the API in the PoC: heads move by publication (§6.2) and
a library save or removal (§3.1.3), which check them themselves.

### 4.2 Concurrency conflicts in publication

Publication rejects stale input (design §7.4 step 4) in four forms, all
`409 stale-input`, which names each head, or machine, with its expected and
actual revision (the fourth, a name, with the names):

- a head the draft changes has moved since the draft's base: another
  publication changed the same fragment, profile or assignment, or introduced
  the name the draft introduces (expected "absent"); a library head and a
  cluster's adoption are heads here, each with its own counter; which entry
  compares which is the table in §3.1.1;
- a head the release uses unchanged has moved since compilation's snapshot
  (compilation §6 step 1); for a library name that head is the cluster's
  adoption. An assignment that appeared counts as such a move: a covered machine
  has an assignment head with a revision that the release neither changes nor
  used, because another publication introduced it since the snapshot (expected
  "absent"). The check holds whatever that assignment selects: the release would
  otherwise replace the machine's desired configuration without it, and could
  remove a name it selects;
- a covered machine's import base (§3.2), where the draft carries none for it,
  is no longer the import base revision the snapshot read: an adoption record
  or a completed operation changed its `Applied`, or another publication put it
  on a split or took it off one (§3.2.2), in between;
- a covered machine's name (§3.5), which compilation may have filled into the
  hostname (compilation §6.1), is no longer the name the snapshot read: a rename
  committed in between **(choice §17.45)**. The check holds for every covered
  machine, whether or not its hostname was filled, so it needs no read of the
  compiled result. Names are compared as stored, and a machine with no name at
  the snapshot and none at commit passes.

Where the draft carries a thinned import base for a covered machine (§3.2.2),
its parent is still that machine's `Applied` import base.

The second, third and fourth checks cover inputs the draft did not touch
**(choice §17.4)**: DB row 011 is exactly that case, a release committed on a
superseded source. The
author's remedy is a new draft revision from the current heads; how the edit
flow offers that is ginsys/bronzeward#23's. For a cluster or assignment entry
the draft changes, a later write keeps the entry's base (§3.1), so publishing
that draft again stays stale: the change is made again in a new draft, from the
current revision. The conflicts do not say whether the draft changes the named
source or only uses it, so both clients word both steps.

## 5. Transaction boundaries

Design: [§7.2](../design/Talos_Configuration_and_Machine_Management_Design.md#72-relational-revision-model-and-backend-contract),
[§7.4](../design/Talos_Configuration_and_Machine_Management_Design.md#74-publication-without-distributed-transactions).

Rules for every transaction:

1. **No provider or network I/O inside a transaction** **(choice §17.7)**.
   Provider calls, compilation, Talos requests and response writing happen
   between transactions. A paused server kept a publication's transaction open
   for its whole pause (DB row 059, a stall DB infers from the row's timing),
   and with it, by inference, every lock the transaction held.
2. **Lock what you check.** A value a transaction's decision depends on is
   either locked by the transaction (`FOR SHARE` to hold it, `FOR UPDATE` to
   change it) or tested in the predicate of the conditional write that acts
   on it. Each of the four PostgreSQL clauses of
   [DB §6.3](../design/research/20260924-database-semantics.md#63-criterion-3-backend-specific-limitations-and-costs)
   has a control that failed without it (rows 011, 018, 020, 026), and each is
   required here with a test that can fail (design §7.7 consequences).
3. **Default isolation, read committed.** It is the only level measured
   (DB §7). Correctness rests on rule 2, not on the isolation level.
4. **Server clock.** Leases, expiries and recorded times use the database's
   `now()`, never the caller's clock. DB's leases used the client clock and
   left skew untested (DB §7); compilation §3.2 makes the same choice for
   claims. A time that must follow a lock wait, a DependencyStatus row's
   `recorded_at` (dependency monitor §6.1), the DependencyMonitor row's
   progress (dependency monitor §6.3), a staging claim's lease and expiry,
   when created and when checked (compilation §3.5), a plan's creation time and
   so its expiry (T4), an identity revocation's time (T5c), which a plan read
   compares with that expiry (§8.1), an approval rule's writing time and so its
   expiry, a rule's recorded end and, at a plan's creation, a candidate rule's
   expiry (§10.3.3), and a publish job's lease,
   when claimed, extended and checked at completion (§5.1), is the database's `clock_timestamp()`
   read after the lock is held, since `now()` is fixed when the transaction
   began. In a request's transaction that means after the act-order lock, its
   last wait (rule 5); a lost role's end, whose transaction writes no act, is
   timed after its rule locks (T5g).
5. **Lock order.** The request's idempotency-key lock (§7.2), installation
   state, machine rows by id (each with its MachineState; T1 takes one `FOR SHARE`
   to read a name, choice §17.45; a commitment of an `apply-config` plan takes
   the cluster's rows in one pass, its own `FOR NO KEY UPDATE` at its own place in the
   order and the others `FOR SHARE`, execution and recovery §3.2 comparison 6a),
   the cluster's row as the lock of its list of waiting changes (§3.7),
   heads by id, the
   draft, the revision-number lock of the series a source revision is stored
   in (§3.1: an advisory lock the database takes as it inserts the revision and
   holds to the end of the transaction; a draft update stores one source
   revision, and proposal acceptance several, its fragments in name order and
   then its assignments by machine id, so two acceptances cannot each hold a
   lock the other waits for, unless two of the series share the lock's 32-bit
   key, and the deadlock retries below answer that one; only the act-order lock
   follows the last),
   principals by id, approval rules by id, approvals by id, plan states
   by id, then operations by id, then instance registrations by id (§5.1; a
   renewal holds no other lock, so it cannot cycle). A staging claim has no one place in this
   order: an `ingest` job's draft transaction takes its claim before machine
   rows and the draft; a draft update releases its claim after the draft; a
   transaction that holds a draft takes another claim only without waiting;
   and recovery entry takes claims after the machine rows, which cannot cycle
   with a claim transaction, since each of those holds the installation state
   `FOR SHARE` and entry takes it `FOR UPDATE` (§12.2). A write of a
   change that waits (§3.7) takes the installation state, then `FOR SHARE` the
   machine rows whose texts it reads (its machine's, or every one of the
   cluster's for a wider place) and, in a statement of its own, their
   MachineStates, so a hide, a publication or a new import base waits for it,
   then the cluster's row, by raising its change counter, before it reads the
   list, so the writes of one list run in turn. An `attach` or a `detach` then
   takes its item's head `FOR SHARE`. An Undo takes no machine row. A commitment then
   takes its cluster's rollout lock, which only commitments take (execution
   and recovery choice §10.29). The act-order lock comes last, just before the act is written, and is
   held to the end of the transaction, so acts become visible in recording
   order and a `GET /acts` cursor never passes an act that commits later
   (§10.5). The writes that carry a rule-4 time (a plan's creation, an
   identity revocation, a staging claim's lease when a request creates or
   takes over the claim) come after that lock and before the act. They update
   only rows the transaction already holds. Their inserts reference those
   rows, rows no transaction locks `FOR UPDATE`, or principals and approval
   rules held before the act-order lock: a plan's creation holds its creator's
   principal `FOR SHARE`, since an identity revocation locks it `FOR UPDATE`
   and then waits for that lock, and, for an approval by rule, the author's
   principal and the rule (§10.3.3). No new wait follows the act-order lock.
   A transaction that locks a machine row to change or serialise it takes it
   `FOR NO KEY UPDATE`, which excludes another such transaction and a
   `FOR SHARE` holder, but not the `FOR KEY SHARE` lock PostgreSQL takes for a
   row written with a foreign key to the machine. A draft's assignment entry,
   an import base revision and a staging claim are written by transactions
   that hold a fragment head or the draft by then, most without a lock on the
   machine: their inserts wait for no machine holder but a cluster deletion,
   which deletes the rows and alone takes them `FOR UPDATE` (T12). Were a
   machine's holder to take `FOR UPDATE`, such an insert would wait for it, and
   close a cycle where a publication waits for the head or the draft and the
   holder waits for something that publication holds: the machine's state, or
   another machine it covers.
   A read of an immutable row needs no lock and may come first, for
   example the plan binding that names the machine to lock. A detected
   deadlock aborts the transaction, which is retried whole, at most three
   times, then fails `503 transient-conflict` **(choice §17.7)** when it is
   the request's own transaction or a publication's T3; §14 gives the answer
   when the deadlock is in a transaction the route runs before the request's
   own. A transaction that a job or the controller runs outside any request
   is retried the same way: an `ingest` job's T1 and its other T7 and T8
   writes, a publish job's claim, lease extension, observations and failure
   recording, and the controller's transactions (execution and recovery).
   The staging claim's heartbeat and the sweep (compilation §3.3, §3.5) are
   not retried. When the retries are exhausted, or on the first deadlock in
   those two, nothing of that transaction commits and no problem names the
   deadlock; what follows is that transaction's failure path. A run stops,
   left to its lease, the sweep or a takeover (§5.1). A failed lease
   extension leaves its job running, and the next heartbeat tries again, as
   the sweep does at its next run and a polling loop at a later pass. A
   response record, whose failure path retries only a lost connection, after
   each lease, leaves the operation `sending` until a takeover moves it
   (execution and recovery §3.4).
6. **Commit-unknown is resolved by reading, not by assuming.** A connection
   error after `COMMIT` was sent leaves the outcome to the server. In DB row
   061 the release committed after the client was gone, and an idempotent
   retry keyed by name and content returned the existing release
   ([DB §4.2](../design/research/20260924-database-semantics.md#42-s2-all-or-nothing-publication)).
   Every transaction that can be retried has such a key: an idempotency key
   (§7), a natural key (§7.3) or a fence (§5.1).

The transactions this contract defines or constrains:

| # | Transaction | Locks and checks | Writes |
| --- | --- | --- | --- |
| T1 | Draft update (compilation's draft transaction) | key lock (§7.2); installation state `FOR SHARE`; for an `ingest` job that removed a filled hostname (compilation §2.3 step 2a), the machine row `FOR SHARE`, its name equal to the one the claim's staged payload keeps, else the operation fails `409 stale-input` (choice §17.45); the fragment and profile heads a profile's pins or an assignment's selections are checked against (§3.1), `FOR SHARE` in id order, a head created after this step counting as no head, a pin or selection of a library name takes no lock at update time and is checked at publication (§3.1.1); a library profile's pin is checked only to name an existing library revision; draft `FOR UPDATE`, `open`, revision equals `If-Match`, no `publish` operation for it `queued` or `running` (§3.1; draft discard in T11 checks the same); claim owner and generation in the release's conditional `UPDATE` | revision rows, reference rows, draft entry, draft revision, claim `released`, idempotency record, act. An `ingest` job's draft transaction takes no key lock and writes neither record: the `POST /ingestions` request's T11 wrote them. In place of `If-Match` it compares the draft's revision with the one the operation bound from that request's `If-Match` (§9.2); a machine whose name moved fails the operation `409 stale-input`, with its terminal event and in the owner-checked transaction that abandons its claim, as the `412` case does; a moved draft fails the operation `412 precondition-failed`, and a draft no longer `open`, compared before its revision so that a discarded draft is this case, or one with an active publication fails it `409 conflict` (naming that publication), each with its terminal event, in the owner-checked transaction that abandons its claim once the draft transaction has rolled back (§8.2). An import of a machine already in the draft replaces its draft entry. Its claim owner and generation are the operation's (§5.1), and the transaction that releases the claim also writes the operation `succeeded`, with its result and terminal event (T7), under the same owner check, so no `running` operation outlives its released claim |
| T2 | Publication request | key lock; installation state `FOR SHARE`; draft `FOR UPDATE`: a `published` draft answers `409 conflict` naming its release, otherwise `open` and revision equals `If-Match` | publish operation `queued` (or the active `publish` one, §7.3), idempotency record, act |
| T3 | Publication commit (§6.2) | as §6.2 | release rows, heads, Desired, draft `published`, operation `succeeded`, its event |
| T4 | Plan creation | key lock; installation state `FOR SHARE` (§12.2); machine row `FOR NO KEY UPDATE`, its scope not pre-restore unaccounted (§12.2); release published and covering the machine; for an `apply-config` plan, the release the machine's `Desired` (execution and recovery choice §10.24), an `Applied` to diff from, and an open drift record makes the plan a revert, which binds it and expects its observed digest (execution and recovery §2, §6.4); for an `adopt` plan, no `Applied` (§9.3) or an open drift record, which the plan binds with the baseline revision (execution and recovery choice §10.38); the machine's assignment head `FOR SHARE`, still the revision the release was compiled from for it; execution and recovery's binding checks; then, unless the request skips standing rules, an unlocked read of the rules that fit (§10.3.3), the creator's and their authors' principals `FOR SHARE` in id order, those rules `FOR SHARE` in id order, and, after the act-order lock, the newest of them still `active` at the plan's creation time | plan, plan state `proposed`, machine timeline entry, idempotency record, act; where a rule fits, also its approval, with the self-approval mark and a machine timeline entry, and the plan state `approved` |
| T5a | Approval | key lock; installation state `FOR SHARE` (§12.2); machine row `FOR NO KEY UPDATE`, its scope not pre-restore unaccounted; approver's principal, and that of the approval it replaces, `FOR SHARE` in id order, the approver not revoked; plan state `FOR UPDATE`, unexpired, and `proposed`, or `approved` by an approval from an earlier epoch | approval (unique per plan and epoch, with the self-approval mark), plan state `approved`, machine timeline entry, idempotency record, act |
| T5b | Approval revocation | key lock; installation state `FOR SHARE`; machine row `FOR NO KEY UPDATE`; the revoking human's principal `FOR SHARE`, not revoked; approval `FOR UPDATE`, which waits for a commitment or attempt holding it `FOR SHARE` (§1.2 item 3), not already revoked; plan state `FOR UPDATE` | revocation row, for any approval, after the commitment too (execution and recovery §2); plan state `revoked` only when the plan is `approved` by the named approval and, at the time read after the act-order lock (rule 4), reads neither `expired` nor `revoked` (§8.1); a plan that then reads `expired`, or `revoked` by an identity revocation or its rule's end, is written as it reads, with that reason (§8.1), and an earlier-epoch approval that a current one replaced, or a plan already terminal, keeps its state; machine timeline entry, idempotency record, act |
| T5c | Identity revocation | key lock; installation state `FOR UPDATE`, which waits for every request holding it `FOR SHARE`, an inventory among them, and holds off new ones, so no machine is inserted that the next lock misses; every machine row `FOR NO KEY UPDATE`, in id order, as T9 (rule 5); principal `FOR UPDATE`, which waits likewise | revocation row, principal `revoked`, a service identity's token revoked; an identity revocation entry (T7) on the timeline of each machine with a plan that identity approved, itself or by a rule it wrote, whose plan or operation is not terminal, read under those machine locks, naming the identity and those plans (execution and recovery §4.1); idempotency record, act |
| T5d | Token renewal (§10.3.1) | key lock; installation state `FOR SHARE`; the service identity's own principal `FOR UPDATE`, the lock T5c and the token tool take, not revoked and not listed by `deniedSubjects`, by identifier or by name (the name read from the locked row); then the caller's own token row, read under that lock: still unrevoked, unexpired and not of a lapsed epoch (§10.6), else `401`, so a renewal never replaces a token an operator issued after the request authenticated | the caller's token revoked and a new one inserted with its roles, permissions and lifetime (the partial unique index backs one valid token); the idempotency record keeps `409 conflict` "renewed; shown once" and never the token (§15 item 10); act under the service identity, `token.renew`, naming the identity, the new token and the replaced one |
| T5e | Approval rule writing (§10.3.3) | key lock; installation state `FOR SHARE` (§12.2); the cluster and every named revision and machine, read without a row lock (a revision is immutable, a machine's cluster is fixed, and a deletion, T12, takes the installation state `FOR UPDATE`); the author's principal `FOR SHARE`, not revoked | the rule, timed after the act-order lock (rule 4), idempotency record, act |
| T5f | Approval rule revocation (§10.3.3) | key lock; installation state `FOR SHARE`; the revoking human's principal `FOR SHARE`, not revoked; the rule `FOR UPDATE`; no recorded end, read by a statement after that lock | the rule's end, cause `revocation`, timed after the act-order lock, idempotency record, act |
| T5g | A lost `warden` role (§10.3.3), run before the request that showed it is routed, in a transaction of its own and only where an unlocked read found an active rule of that author | installation state `FOR SHARE`; the author's principal `FOR NO KEY UPDATE`, not revoked; the author's rules not of a lapsed epoch (§10.6) `FOR UPDATE` in id order; then, by a statement after those locks, the rules unexpired with no recorded end | an end for each, cause `author-role-lost`, of the current epoch, timed after the rule locks; no act and no idempotency record |
| T5j | Apply start (§8.1) | key lock; installation state `FOR SHARE` (§12.2); machine row `FOR NO KEY UPDATE`, its scope not pre-restore unaccounted; the starter's principal `FOR SHARE`, not revoked; plan state `FOR UPDATE`, an `apply-config` plan reading `approved` by a person's approval of the current epoch and not yet started, and unexpired at the time read after the act-order lock (rule 4); a window, if sent, ends after that time and at or before the plan's expiry | apply start (unique per approval, with its window, if any), machine timeline entry `apply-start` (with the window's `from` and `until`), idempotency record, act `plan.start-apply` naming the approval, the plan and the machine; the plan state stays `approved`. A frozen machine does not refuse it: the freeze holds the commitment (execution and recovery §3.2) |
| T5k | Approval of several plans (§8.1, choice §17.84) | T5a for each plan named, in one transaction: key lock; installation state `FOR SHARE` (§12.2); the plans' machine rows `FOR NO KEY UPDATE` in id order, each scope not pre-restore unaccounted; the approver's principal, and those of the approvals the plans' states name, `FOR SHARE` in id order, the approver not revoked; the actor's grants read again, and `warden` held on the cluster of each plan, installation-wide or by a grant; the plans' states `FOR UPDATE` in plan id order, each `proposed`, or `approved` by an approval from an earlier epoch; every expiry judged against one clock reading taken after the act-order lock (rule 4). Where any plan fails a test, the transaction approves none | one approval per plan, each with its own self-approval mark, unseen-overwrite mark and `at` (the one reading), all naming the one act; each plan state `approved`; one machine timeline entry `approval` per plan; idempotency record; one act `plan.approve-many` naming each approval, plan and machine once |
| T6 | Commitment, attempt, adoption record | execution and recovery; with §1.2 items 1–3 and 6; for an approval by rule, the author's principal in place of the approver's, and in a commitment and an adoption record the rule `FOR SHARE` between that principal and the approval, and the worker restriction (§10.3.3); a commitment also compares the committing process's epoch with the current one (§5.1); a commitment of an `apply-config` plan takes the cluster's machine rows in one pass in id order, its own `FOR NO KEY UPDATE` and the others `FOR SHARE`, and reads each other machine's `Applied` release's `nodeName` (execution and recovery §3.2 comparison 6a) | execution and recovery; the commitment creates the operation, and an adopt plan's commitment creates it in `completed` with the adoption record (§8.1); a refusal writes nothing but its refusal entry, appended after the rollback by T7 (execution and recovery §4.1) |
| T7 | Timeline append | machine row `FOR NO KEY UPDATE` for every entry in a machine scope: plan, operation or machine-scope fact; operation row `FOR UPDATE` for an entry of a `publish` or `ingest` operation; for the drift loop's observation start, the machine state's row `FOR UPDATE` directly after the machine row, before the assignment head (rule 5, §5.1) | entry at the machine's `revision_counter + 1`, or at the operation's next event number; for that start, also the machine's next drift time |
| T8 | Job claim, lease extension and completion; takeover of an `apply-config` operation; a staging claim's takeover, its pause by its owner (compilation §3.6), and its abandonment by the sweep, by a takeover with nothing to decrypt (compilation §3.4, §3.5) or by its owner after a refusal, under the owner check (compilation §2.3) | §5.1; for a takeover, its machine row `FOR NO KEY UPDATE` first (T7); for a staging claim, compilation's conditional `UPDATE` of the claim | operation owner fields; for a job's completion, also its state and terminal event (§8.2); for a takeover, also its state and the ownership-transition entry on the machine's timeline (T7); for a staging claim, the claim and its `ingest` operation together: a takeover moves the operation's owner fields with the claim's, an abandonment fails the operation with its terminal event (§8.2): `ingestion-abandoned` from the sweep or a takeover, the refusal's own problem from its owner; a pause writes the claim `paused`, ends the operation's lease with the claim's (§5.1) and writes the operation's `paused` event, and a mark refused before any provider write also its `mark-refused` event (§8.3) |
| T9 | Recovery-mode entry | key lock; installation state `FOR UPDATE`, its epoch the one the process read at its recovery start (§12.2); every machine row `FOR NO KEY UPDATE`; every live staging claim `FOR UPDATE`, in id order; the row of each `publish` or `ingest` operation it fails `FOR UPDATE` (T7), in rule 5's order | §12.2 |
| T10 | Migration | `pg_advisory_lock`, held by `migrate` for its whole run; `pg_advisory_xact_lock` in each step | §11 |
| T12 | Cluster deletion (§3.6) | key lock; installation state `FOR UPDATE`; the cluster row, its machine rows by id, the dependency statuses its releases refer to and its operations by id `FOR UPDATE`; the refusals read after those locks | the deletes, the deletion record, idempotency record, act |
| T11 | Any other API request (§9.2): inventory, draft creation and discard, ingestion start, marks, continuation, takeover and abandonment, plan cancellation, freeze and unfreeze, recovery acts other than entry, accounting decisions, resolutions, takeover requests | key lock; installation state `FOR SHARE` (§12.2); the effect's own locks in rule 5's order, as execution and recovery or compilation define the effect. Leaving recovery mode takes installation state `FOR UPDATE` instead, before it checks that every machine scope is released: it waits for an inventory request, which holds that row `FOR SHARE`, and then sees the machine that request inserted | the effect, idempotency record, act. Ingestion start writes the staging claim and its `ingest` operation `running` together, only if the serving process's epoch is the current one (§5.1), after writing abandoned a due claim whose operation holds its draft revision's natural key (§7.3, compilation §3.5); a mark or a continuation takes a `paused` claim (compilation §3.6) and moves its operation's owner fields with it, with its event, only if the serving process's epoch is the current one; an abandonment also fails the claim's `ingest` operation `ingestion-abandoned`, with its terminal event (§8.2) |
| T13 | Instance registration and renewal (§5.1) | the process's own registration row `FOR UPDATE`; no other lock | the registration |

T7 allocates every revision in a machine scope, for a plan, an operation or a
machine-scope fact alike, from one per-machine counter under the machine row's
lock, which is the machine-scope lock of this contract, so that revision order
within a scope is commit order, as execution and recovery's timeline ordering
rule requires (its §4.1). DS found that taking an observation basis as the
highest committed revision, without such a lock, is unsound under concurrent
writers ([DS §7](../design/research/20260925-dispatch-safety.md#7-limits));
this allocation removes that case. A `publish` or `ingest` operation has no
machine scope; its entries carry an event number allocated under the
operation's row lock, which orders that operation's entries for the event
stream (§8.3) and nothing else.

### 5.1 Fences and claims

Every fenced record (operation ownership, job claims, staging claims) carries
an owner, an owner generation and the epoch identity in which that generation
was issued. A takeover or claim and every owner transition are single
conditional `UPDATE`s:

```sql
-- takeover of an apply-config operation (DB §4.4 row 015),
-- after reading installation_state FOR SHARE
UPDATE operation
   SET owner = $new, owner_gen = owner_gen + 1, owner_epoch = $current_epoch,
       state = 'unresolved'
 WHERE id = $id AND owner_gen = $seen_gen AND $my_epoch = $current_epoch
   AND state IN ('committed', 'sending', 'verifying', 'unresolved');

-- an owner's own transition, after reading installation_state FOR SHARE
UPDATE operation
   SET ...
 WHERE id = $id AND owner = $me AND owner_gen = $my_gen
   AND owner_epoch = $my_epoch AND $my_epoch = $current_epoch;
```

A takeover moves a `committed`, `sending` or `verifying` operation to
`unresolved` and keeps an `unresolved` one `unresolved` under its new owner; it
never touches a terminal one. Those state semantics are execution and
recovery's (its §3.4); this contract only makes them one conditional write,
in the same transaction as the ownership-transition entry its timeline
requires (its §4.1), under the machine row's lock (T8, T7).
The ownership check is part of the write, never a prior `SELECT`: the
check-then-insert control recorded a stale attempt
([DB §4.4](../design/research/20260924-database-semantics.md#44-s4-ownership-transitions),
row 018). The epoch term is §12's: after recovery-mode entry no token issued
before it matches, whatever generation the restored row holds. Every issuance
of ownership stamps the current epoch: a takeover (of an operation or a
staging claim) and a job claim, and equally the first issuance, the
commitment's operation at generation 1 (T6) and the staging claim with its
`ingest` operation at ingestion start (T11). Each therefore also requires the
caller's own epoch to be the current one, read from `installation_state`
`FOR SHARE` in the same transaction (`$my_epoch = $current_epoch`): a process
started before a recovery-mode entry can neither take over, claim a job,
commit a dispatch nor start an ingestion after it. A process's `$my_epoch` is
the epoch it read at its start, with one exception: once the entry of the
process started with the recovery-start flag has committed, that process
adopts the epoch its entry minted as its `$my_epoch`, and keeps the epoch it
read at its start separately, for entry's once-per-start comparison (T9,
§12.2 step 1). No other process ever changes its `$my_epoch`; one started
before the entry is restarted to act again, and an API request it serves that
would issue ownership is refused `503 epoch-superseded`. Entry's own takeovers make that
comparison before entry mints the new epoch, and take over into it (§12.2
steps 1 and 5).

**Instance registrations** (execution and recovery §3.4). A serving process that runs an executor inserts one registration
under its owner identity, with its own `ingestion.lease`, before its executor
loop starts, and renews it every `ingestion.heartbeat`; until the row exists it
refuses `503` a takeover `admin` asks of it. The expiry is the lease
added to `clock_timestamp()` read after the row's lock (rule 4):

```sql
-- renewal, the row locked first; one reading judges the lapse and dates the expiry
SELECT FROM instance WHERE id = $me FOR UPDATE;
SELECT c.t, i.expires_at <= c.t AS was_lapsed
  FROM instance i, (SELECT clock_timestamp() AS t) c WHERE i.id = $me;
UPDATE instance SET expires_at = $t + lease WHERE id = $me;
```

A renewal is abandoned after one heartbeat and is not retried within itself;
the next heartbeat tries again, as the claim heartbeat does. A renewal and an
automatic takeover set `idle_in_transaction_session_timeout` to one heartbeat
for their transaction, so that the database releases the locks of a process
paused or cut off between two statements. A renewal that finds its row lapsed
discards what the loop has seen and refuses a takeover that has not yet passed
the test below. A renewal that finds no row writes it again and counts as one
that found it lapsed: only a database restored under a running process leaves
it so, which execution and recovery §7.3 step 1 forbids. A registration is
never deleted (choice §17.9), and grants no authority: every issuance of
ownership still compares the epoch.

An **automatic** takeover is the takeover above, with a test in the same
transaction. For each other owner it finds lapsed, the loop keeps the expiry it
read and the database time at which it first read it (execution and recovery
§3.4). After the machine and operation locks the takeover takes its own
registration and the owner's `FOR SHARE`, in id order:

```sql
SELECT id, expires_at, lease FROM instance
 WHERE id IN ($me, $owner) ORDER BY id FOR SHARE;
```

It proceeds only where, at a time read after those locks, the taker's row is
unexpired, and the owner either has no row, or has an expiry that has passed,
equals the one the loop kept, and was first read at least the owner's `lease`
ago. The row lock is what makes the test part of
the write (rule 2): a renewal cannot commit between the test and the `UPDATE`,
and one that committed first refuses the takeover. A takeover `admin` requests,
and recovery-mode entry's, test no registration of the owner; the server `admin`
asks still answers `503` until it has registered itself (above), which recovery-mode
entry does not require. An absent row cannot be
locked, and need not be: an owner without one never registered (execution and
recovery §3.4), unless the database was restored under it, which §7.3 step 1 of
that document forbids. The transition entry's reason is `owner-lapsed`.

**Drift claim** (execution and recovery choice §10.36). The drift loop's
observation start claims the machine, in its own transaction (T7). Directly
after the machine's lock, before the assignment head (rule 5), it locks the
machine state's row and reads `drift_due`. With all of its locks held it takes
the entry's time. Where `drift_due` is later than that time, the start records
nothing; otherwise it sets `drift_due` to that time plus `driftInterval`. So one `driftInterval` lies between two of the loop's
starts also where one waited for a lock. A start that fails rolls its claim
back. The claim advances no revision of the machine state.

A job claim re-checks eligibility in the `UPDATE`'s own predicate. For a
`publish` job, a `running` job whose lease has lapsed is eligible again
**(choice §17.12)**:

```sql
-- after reading installation_state FOR SHARE; the candidate is locked
-- first, since an UPDATE forms its new row, lease included, before it
-- waits for the row
SELECT id FROM operation
 WHERE kind = 'publish'
   AND (state = 'queued'
        OR (state = 'running' AND lease_until < clock_timestamp()))
 ORDER BY seq LIMIT 1
   FOR UPDATE;                                  -- $id
UPDATE operation
   SET state = 'running', owner = $me, owner_gen = owner_gen + 1,
       owner_epoch = $current_epoch,
       lease_until = clock_timestamp() + $lease
 WHERE id = $id
   AND (state = 'queued'
        OR (state = 'running' AND lease_until < clock_timestamp()))
   AND $my_epoch = $current_epoch;

-- lease extension, by the owner only, while the lease is still live;
-- the row is locked first, so the lease is compared after any wait for it
SELECT 1 FROM operation WHERE id = $id FOR UPDATE;
UPDATE operation
   SET lease_until = clock_timestamp() + $lease
 WHERE id = $id AND owner = $me AND owner_gen = $my_gen
   AND owner_epoch = $my_epoch AND $my_epoch = $current_epoch
   AND state = 'running' AND lease_until > clock_timestamp();
```

An `ingest` operation has no job claim: the staging claim is the single
ownership of an ingestion. `POST /ingestions` creates the operation `running`
in the transaction that creates its claim (compilation §2.3 step 0; T11),
with the claim's owner, owner generation and epoch; it is never `queued`, and
the job claim above, which selects `publish` operations only, never takes it.
Its lease is the claim's, which only the claim's owner extends (compilation
§3.3). A takeover of the claim (compilation §3.4) moves the operation's owner
fields to the claim's new owner and generation in the same transaction (T8),
conditional on the generation the takeover read, and the draft transaction (T1) compares the claim's owner and generation, as
compilation §3.2 requires. A lapsed `ingest` operation is not re-run:
compilation's claim rules decide between takeover and abandonment (§8.2).
While its claim is `paused` (compilation §3.6), the operation stays `running`
with its lease ended and no process working on it; the pause writes the
operation's lease with the claim's, and an operator's mark or continuation
moves its owner fields with the claim's, as a takeover does. The pause keeps
the claim's and the operation's owner fields and writes both leases to the
pause instant: the ended lease, not a cleared owner, is what leaves it unowned,
and the state fence refuses every later transition of that owner.

Without the re-check, 309 of 400 jobs were claimed more than once and one was
completed twice ([DB §4.5](../design/research/20260924-database-semantics.md#45-s5-queue-claims),
row 020). A claimer whose lease lapsed is superseded by the next claim, and its
late completion is refused at the newer generation, as row 021 claimed a job
after its lease expired and refused the first claimer's completion. A lapsed
lease is never extended by its old owner, and its owner never completes the job
either, even before another claim: the completion, T3 or the failure
transaction, locks the operation's row and requires the same owner predicate
with a live lease, read at that time, as compilation §3.5 fences a staging
claim. An `UPDATE` evaluates its predicate before it waits for a row and does
not evaluate it again when the holder ends without changing the row, so each
owner statement locks the row first. The claim appends the event
`{"type": "claimed", "generation": <n>}` at the generation it took (§8.3). A
publish job's lease is the deployment's `ingestion.lease`, which its owner
extends every `ingestion.heartbeat`, the timers ingestion's claims use
**(choice §17.34)**. Each serving process with a provider runs one publish
worker, which runs one job at a time to its end. It looks for an eligible job
when a publication request that process served commits, and every `heartbeat`,
so it also finds a job another process queued or one whose lease lapsed. A
worker whose claim the epoch term refuses claims nothing until its process
restarts. A process without a provider runs no worker, and its publication
route answers `503 dependency-unavailable` (§9.2). A fence coordinates
workers that use the database; it stops a stale worker's commit, not its work
outside the database (DS §7).

## 6. Publication protocol

Design: [§7.4](../design/Talos_Configuration_and_Machine_Management_Design.md#74-publication-without-distributed-transactions),
[§7.8](../design/Talos_Configuration_and_Machine_Management_Design.md#78-poc-retention-and-recovery-policy).

### 6.1 Steps

| Design §7.4 step | Where | Provider writes | Database writes |
| --- | --- | --- | --- |
| 1. Snapshot, select generations, pin | compilation §6 steps 1–2, in a read-only transaction | none: generations already exist from ingestion (compilation §2.3 step 6) | none |
| 2. Observe nodes, check dependencies, resolve, compose, validate | §6.1.1; compilation §6 steps 3–8, outside the publication transaction | none | immutable observation starts/results |
| 3. Redact, encrypt, record dependencies | compilation §8, §9, §11 | none: Transit encryption keeps no state; the compiler cannot create a key (KL §7 item 1; row 037) | none |
| 4. Atomic commit, rejecting stale input | T3, §6.2 | none | the whole release, or nothing |
| 5. Available for planning | after T3 commits | none | none; publication never authorizes dispatch |

Publication writes nothing to the provider. The only provider objects
Bronzeward creates in the PoC are ingestion's generations, created before the
draft transaction that references them (compilation §2.3). Key changes stay
with the OpenBao administrator, outside Bronzeward's roles (design §13.7
item 5).

**Step 1, the snapshot.** One read-only `REPEATABLE READ` transaction reads
the draft at the revision its operation is bound to (a draft no longer open,
or moved, is `409 conflict`, as T3 would refuse it), the cluster's contract
and the release's coverage: every machine of the cluster with an import base
after the draft (its entry, else its `Applied` release's, §3.2), each with its
assignment after the draft, or with none, compiling on its base, with its own name as its hostname where the base sets none (compilation §6.1 decision 2)
**(choice §17.33)**, and each covered machine's name, or none, as stored
**(choice §17.45)**: T3 compares against these names. For the hostname swap
check (compilation §6.1 item 6) it also reads, for each covered machine, the
`nodeName` its `Applied` release's machine record holds (§9.3), `null` (not
compared) or absent (not recorded) where the record holds none, and for an
absent one with source `machine-name` the recorded `name` it compared before the
revision; a
change of `Applied` before commit is caught where §4.2's third form applies, and
the check is otherwise as current as the snapshot. A machine with an assignment but no import base is not
covered: a draft that changes or removes its assignment is refused
`422 validation-failed` naming the machine, and a release covering no machine
is refused `422` naming the cluster. Within a layer, the profiles' pins come
first, by the assignment's profile position and then the pin's, then the
assignment's own fragments of that layer by position (compilation §6 step 1).
§3.1's pin and selection rules are checked again over every profile and
assignment the release names, changed or not: a stale pin, or a missing,
removed or wrong-layer name, is refused `422 validation-failed` naming the
profile or machine, the body path and the revision. The snapshot lists the
heads the release uses without a draft entry, which T3 holds unchanged
(§6.2): each covered machine's assignment head (one with no revision
included), its selected profiles, and the selected and pinned fragments. A
library name is listed by the draft's cluster's adoption of it, with its
counter, and not by the library head. Where the table in §3.1.1 says T3 locks a
library head (an adoption entry, a library profile entry's pins), it is a
validation lock: `FOR SHARE`, checked to hold a revision or to be the pinned
one, and no counter of it is compared with the snapshot, so it is not among the
unchanged heads of the SQL below. The pins of an
adopted library profile revision are the exception: they belong to that
immutable revision, so the recheck skips them and the snapshot lists no head
or adoption for the fragments they name (§3.1.1). A
machine never assigned has no assignment head for T3 to hold, so an
assignment first created for it after the snapshot is not detected as stale
input; the release commits with the machine compiled on its base, with its own name as its hostname where the base sets none (compilation §6.1 decision 2).

**Steps 2 and 3, the pins.** Each pinned KV version is classified once and
read once, however many sources pin it, and every pin is classified before
any is read. A pin's recorded identity is the creation time of its status
row, the one a KV version holds (dependency monitor §5.1); a classification or
read giving another refuses (compilation §6 step 3). Each status's `began` is a database
time read just before the classifications, or just before the encryptions for
the artifact key: never later than its request began, so T3's re-check (§6.2)
can only refuse more.

**Refusals.** A compilation refusal (composition, validation, contract,
Kubernetes version, ingestion's rules applied while composing) is
`422 validation-failed` naming the rule, the machine, the input and the
redacted paths and message (compilation §8.3). Where the input is a fragment
(`fragment[N]`, the Nth fragment of the machine's composition), the refusal also
carries `fragment`, the name its author gave the fragment, and `layer`; where
the name holds or spells a resolved value, so that the message would redact it,
`fragment` reads `<redacted>`. A
refusal of the base, of the cluster, or with no input carries neither, and a
client that does not read them still has the position in `input`. A message is
redacted by template and withheld where the template cannot explain it, and
the rest is searched for exact copies of resolved string values of six bytes or
more; a shorter copy, or a copy of an integer or boolean, inside an authored
literal is not detected (compilation §8.3, §8.4), so a path or message may
quote an authored literal.
Covered machines naming
different Kubernetes versions are `422` with rule `kubernetes`, as is a machine
whose configuration review is withheld (compilation §8.3), in fixed text that names
the review, since the version is read from the redacted configuration: no release
carries a withheld review. A hostname
filled from a machine's name that another machine of the release holds
explicitly is `422` with rule `hostname`, naming both machines in words, as is
a machine whose release gives it a node name that another machine's `Applied`
release still holds and its own does not (the recorded `nodeName`, §9.3; not
compared where either is `null`, or absent, which is not recorded; where the
other machine's `Applied` release has no `nodeName` recorded and its source is
`machine-name`, its recorded `name` is compared as it was before the revision,
so a release made before it keeps the protection it had)
(compilation §6.1 item 6; the release covers every machine of the cluster with
an import base, choice §17.33, so one release holds every such pair). A dependency
classified `blocked` or `lost`, or whose identity changed (a creation time
other than the recorded one, the first read's, or none), is
`422 validation-failed` naming its provider, object, version and reference.
One the provider's answer leaves `unknown` for another reason is
`503 dependency-unavailable` naming it with class `unknown`: so is a value
read or an encryption the provider refuses, finds absent or answers
unintelligibly after the classification, and an artifact key's first read
with no readable `Date`; and so is a provider that cannot be reached. The
provider's error behind such a read, encryption or unreachable provider is
logged with the operation. A stored source that ingestion's own well-formedness
checks no longer accept is the server's error (`500`), not a refusal:
persistence stores only what ingestion produced and checked, so it means the
stored text and its reference rows disagree. The publication ends there: the
operation is `failed` with `500 internal-error` on its first claim, since a claim
again would meet the same stored data. No refusal holds a value.

The publication observation check (§6.1.1) precedes these pinned-value and
compilation steps. If a provider-wide outage prevents the Talos access read,
that earlier refusal names the machine and observation, not a pinned
dependency. The dependency-specific refusals above still apply when the
publication reaches those later reads.

### 6.1.1 Publication observations

After the snapshot and before reading pinned values or compiling, the worker
obtains one fresh `publication` observation per covered machine, in machine-id
order. It uses the **executor** identity's normal Talos access, a certificate
the signer signs from the key version the cluster's latest first-key act names,
and the read-only node client (§3.3). The compiler identity makes no access
read and dials no node; its one read on the access path is the CA key at render (§3.3). This also applies to the first import -> publish -> adoption sequence;
no Applied baseline or prior observation is required.

The start names the publish operation, its owner generation, controller, epoch
and current machine endpoint; it has no plan. Both start and completion check
the current epoch and the publish operation's running owner, generation and
unexpired lease, after locking the machine. The completed observation records
the access version and identity/version results, including ordinary unread
causes. Configuration/resource-version reads remain diagnostic: publication
requires identity and running version, not a configuration or health match.
No health check is bound. A failed access read records no node values.

The reported identity must match the immutable inventory identity and Talos
cluster identity; the running minor must take the release (compilation §10.2):
it is the snapshot's target contract or a newer listed minor. A known mismatch
is `422 validation-failed`; missing or unreadable identity, version or access is
`503 dependency-unavailable`. Refusals name the machine, rule
(`publication-identity`, `publication-version` or `publication-evidence`),
observation and safe cause, never credentials, configuration or provider text.
No release or Desired change is committed on refusal; the timeline evidence
remains. An older or unlisted minor is refused before compilation. A newer one
is also tested once the machines are compiled, before encryption, with these
causes: `unnamed-image` (an image left to its default) and
`unsupported-kubernetes` (a version that the running minor does not take). They
come before the refusal of differing Kubernetes versions. T3 refuses, as
`image-name-removed`, a release that leaves unnamed an image which the
machine's newest release names.

T3, under its covered-machine locks and current operation ownership fence,
requires each supplied observation to be of that machine, purpose, operation,
owner generation, controller and epoch. It rechecks identity, access path and
version, and refuses `409 stale-input` if the endpoint changed since the start
(including changed away and back), or a completed higher-basis observation
lacks usable identity/version or contradicts them. A higher-basis observation
with matching identity and a minor that takes the release is allowed; a later completion with lower
basis cannot supersede the chosen read. There is no remote read inside T3.

Each release machine stores the chosen observation ID; the release API's
machine entry exposes `publicationObservation`. Observation responses expose
nullable `publicationGeneration`. The observation and its start are immutable.
Evidence IDs/times are excluded from the release content digest. Retrying T3
with the already built release unit returns an existing matching release and
its original evidence before stale-input checks, without another remote read.
T3 commits the release and operation success atomically. If its reply is lost
after that commit, the client reads the succeeded operation; it cannot be
claimed for another worker pass, even if a covered node is now offline (§13.3).

Every newly claimed worker pass (including ownership takeover of an unfinished
operation) obtains new observations; starts or completed reads from an
interrupted pass remain in the timeline. If T3 rolled back, no release exists
and a takeover must satisfy these fresh-read requirements. A database
transaction retry reuses that pass's built unit and reads with the same T3
checks. Fresh means started for this worker pass, not a cached-age policy.
Unrecorded remote changes after the read cannot be excluded; dispatch retains
its independent fresh evidence and contract check. This refinement does not
add upgrade support, a health binding, or authorization to mutate a node.

### 6.2 The commit transaction (T3)

```sql
BEGIN;
SELECT current_epoch FROM installation_state FOR SHARE;
  -- equals the job's owner_epoch
SELECT ... FROM machine WHERE id = ANY($covered) ORDER BY id FOR SHARE;
SELECT 1 FROM machine_state s JOIN machine m ON m.id = s.machine_id
 WHERE m.cluster_id = $cluster ORDER BY s.machine_id FOR UPDATE OF s;
  -- every machine state of the cluster, covered or not
SELECT ... FROM machine_state ...;   -- each one's import base, in a statement
                                     -- of its own (see below)
-- one pass over $changed ∪ $unchanged in id order, one row at a time:
SELECT head_revision FROM <head table> WHERE id = $head FOR UPDATE;
  -- a changed head
SELECT head_revision FROM <head table> WHERE id = $head FOR SHARE;
  -- an unchanged head; a cluster's adoption of a library name is read in this
  --   pass as a head, with its own counter (§3.1.1)
SELECT state, revision FROM draft WHERE id = $draft FOR UPDATE;
SELECT ... FROM operation WHERE id = $op FOR UPDATE;
  -- owner, owner_gen, owner_epoch are this worker's (§5.1)
SELECT id, digest FROM release
 WHERE draft_id = $draft AND draft_revision = $bound_revision;
  -- present, digests equal, and this operation already `succeeded` with
  -- that release -> COMMIT with no write and return it (a commit-unknown
  -- retry); present, digests equal, operation not yet `succeeded` -> skip to
  -- the operation's UPDATE and its event with that release; digests
  -- differ -> 409 conflict. Absent: continue.
  -- draft open, revision equals the bound draft revision
  -- $changed head revisions equal the draft's base
  -- $unchanged head revisions equal the snapshot
  -- no covered machine has an assignment head with a revision that is in
  --   neither $changed nor $unchanged: one introduced since the snapshot is
  --   409 stale-input naming the head, expected "absent" (§4.2), read under
  --   the MachineState lock
  -- each covered machine's import base, where the draft carries none,
  --   equals the snapshot's (§4.2), read under the MachineState lock
  -- each covered machine's name equals the one the snapshot read (§4.2,
  --   choice §17.45), read under the machine row's FOR SHARE lock above; a
  --   rename takes that row FOR NO KEY UPDATE (§3.5), so the two are ordered
  -- no machine of the cluster the release does not cover has an import
  --   base: one covered since the snapshot is 409 stale-input naming the
  --   machine, expected "absent"
  -- for each machine whose assignment head is in $changed:
  --   no operation on its scope is committed, sending, verifying or unresolved;
  --   in recovery mode, its scope released in the current epoch
-- each covered machine has valid publication evidence under these locks (§6.1.1)
INSERT INTO dependency_status ... ON CONFLICT DO NOTHING;
                                     -- `retained`, per provider object version
                                     -- and creation time without a row, in
                                     -- (provider_object, version, created)
                                     -- order (dependency monitor §3, §5.2); a
                                     -- KV version holds one creation time, so
                                     -- another's row is kept, not added to
SELECT created, class, recorded_at FROM dependency_status
 WHERE (provider_object, version) IN ($named) ORDER BY id FOR SHARE;
  -- every named version's rows, a concurrent publication's included: a KV
  -- row under another creation time refuses the publication 422 (identity
  -- changed, §6.1); a class other than `retained` recorded not before
  -- publication began that version's classification refuses it, as
  -- compilation §6 step 3 does (dependency monitor §5.2)
INSERT INTO release ...;             -- unique (draft_id, draft_revision);
                                     -- published by the principal that
                                     -- requested $op, in its role
INSERT INTO release_machine ...;     -- per machine: ciphertext and its digest,
                                     -- the Transit key it was encrypted under,
                                     -- configuration digest, review data, the
                                     -- compiled artifact's role (§10.3.3), the
                                     -- hostname record (source, the name used
                                     -- where it was filled, and the derived
                                     -- node name, null where it depends on a
                                     -- secret or a redacted value, or nothing
                                     -- sets it, and whether it was
                                     -- recorded; §9.3); its
                                     -- assignment revision its assignment
                                     -- source's (checked at commit); the
                                     -- Applied digest it equals in content,
                                     -- or NULL (choice §17.87)
INSERT INTO release_source ...;      -- every revision and head revision used:
                                     -- each profile pin a fragment source,
                                     -- each selected name a source with a
                                     -- revision (checked at commit); a library
                                     -- source records its scope, its adoption
                                     -- counter in place of a head revision and
                                     -- the revision adopted before this
                                     -- release, null for a first adoption or
                                     -- one after a removal; a
                                     -- fragment a library profile revision pins
                                     -- is recorded with scope library, no
                                     -- adoption counter and `previous` null,
                                     -- unless the release already names that
                                     -- revision. A release names a head once,
                                     -- except that a library fragment head may
                                     -- have one more such source for each other
                                     -- revision a profile source pins (a
                                     -- profile no covered machine selects can
                                     -- pin another than the composed one)
UPDATE <adoption> SET revision_id = ..., adoption_revision = adoption_revision + 1,
                      etag_token = ...
 WHERE cluster_id = $cluster AND kind = ... AND name = ...
   AND adoption_revision = $base;    -- $base as the §3.1.1 table records it
                                     -- (an adoption entry's base, or a
                                     -- library entry's adoptionBase, never
                                     -- both for one name); a first adoption (no
                                     -- row ever) is an INSERT,
                                     -- adoption_revision 1, unique (cluster,
                                     -- kind, name): a violation is 409
                                     -- stale-input; an adoption after a
                                     -- removal is this UPDATE from the
                                     -- removal's counter
UPDATE <adoption> SET revision_id = NULL, adoption_revision = adoption_revision + 1,
                      etag_token = ...
 WHERE cluster_id = $cluster AND kind = ... AND name = ...
   AND adoption_revision = $base;    -- per removal of an adoption (the route's
                                     -- or a detachment's): the row stays, as a
                                     -- head does (§3.1), so its counter is
                                     -- never reused; no row is 409 stale-input
  -- per machine, its reproduction dependencies and provenance records
  --   against the sources its composition names (import base, its profiles'
  --   pins, its selected fragments): each record's source among them with
  --   that source's text digest, its reference declared there at the same
  --   version, generation, encoding and kind (the one `talos-ca-key`
  --   reference of the import base declares no version, generation or
  --   encoding: it is checked for its kind, its path and the version its
  --   dependency record names, compilation §5.1, §9); every declaration with a
  --   reproduction dependency and a provenance record, both naming the same
  --   occurrences, each provenance record with exactly one outcome and
  --   stored paths (§9.3 review read), every member of each occurrence (a
  --   mapping's member count) with one outcome: one override, or output
  --   records, not counted, since two alias outputs can read the same once
  --   redacted (compilation §5.2, §8.2, §8.3, §9).
  --   A disagreement is the compiled release's defect: 500 internal-error,
  --   nothing committed
INSERT INTO dependency ...;          -- both records, each reproduction source
                                     -- the machine's import base or a release
                                     -- source's fragment revision, each
                                     -- effective one with a reproduction
                                     -- dependency of its machine at the same
                                     -- version and creation time, whose source
                                     -- is in the machine's composition and
                                     -- declares it at that version and
                                     -- generation (the `talos-ca-key`
                                     -- reference declares neither: its
                                     -- dependency names the signer's path
                                     -- and the version its record names);
                                     -- and one encryption
                                     -- dependency per machine, naming the
                                     -- machine's key at its ciphertext's key
                                     -- version (checked at commit)
UPDATE <head> SET head_revision_id = ..., head_revision = head_revision + 1,
                  etag_token = ...
 WHERE id = ... AND head_revision = $base;
                                     -- a removal sets head_revision_id = NULL
INSERT INTO <head> ...;              -- per name the draft introduces,
                                     -- head_revision 1; unique (kind, scope,
                                     -- name): a violation is 409 stale-input
UPDATE machine_state SET desired_release = $release, revision = revision + 1
 WHERE machine_id = ANY($covered);   -- rows locked above
UPDATE draft SET state = 'published', release_id = $release,
                 revision = revision + 1, etag_token = ...
 WHERE id = $draft AND state = 'open' AND revision = $bound_revision;
UPDATE operation SET state = 'succeeded', result_release = $release ...
 WHERE id = $op AND owner = $me AND owner_gen = $my_gen
   AND owner_epoch = $my_epoch;
INSERT INTO timeline_event ...;      -- T7 rules
COMMIT;
```

The locks follow rule 5's order, and the checks run after all of them. Heads
are locked in one pass by id, whatever their mode: two publications that each
change a head the other uses unchanged then meet in the same order, one waiting
for the other, where two separate passes (changed heads first, then unchanged)
could each hold one head and wait for the other's. Head identifiers carry their
kind's prefix (§2), so one id order covers every head table. The
release lookup comes first, so that a second commit for a draft revision
already published, after a commit-unknown or from a worker that superseded the
first, meets the existing release before the draft and head checks that the
first commit has made fail. Any failed comparison rolls the transaction back; a
separate transaction then records the publish operation `failed` with the error
of §9.4 and its terminal event (§8.2). `FOR SHARE` on
the unchanged heads is the clause without which DB row 011 committed a release
on a superseded source; row 010 is the same race with the lock, which made the
writer wait. Atomicity held
for an injected error, a client kill, a server kill and a network partition
with the transaction open (rows 006–008, 058, 060). Every machine state of the
cluster is locked, not only the covered ones, so the coverage (a release
covers every machine of the cluster with an import base) cannot change before
COMMIT, and the import bases are read by a statement after the lock: under
READ COMMITTED a locking read that waited re-checks only the row it locked,
not the rows joined to it, so a read in the locking statement could return an
import base committed while it waited, but miss a draft entry or a machine
covered meanwhile. Two publications seeding one KV version meet at the
version's unique index, as two introducing one name do: the second waits for
the first, keeps its row and reads its creation time. The machine-scope check is
the rule execution and recovery states for any assignment change; §1.2 item 2
makes it race-free. T3 reads the `apply-config` operations of the covered
machines after its machine and head locks, so a commitment holding either has
committed first, and refuses an assignment change on a machine whose scope one
of them holds (`committed`, `sending`, `verifying` or `unresolved`) `409
scope-busy`, naming the scope and the operation. It refuses a thinned import
base entry on such a machine the same way (§3.2.2 "While an apply runs"). A name the draft
introduces has no row to lock: two
publications introducing the same name meet at the unique index, where the
second insert waits for the first transaction and fails once it commits, so
the second publication fails `409 stale-input` with the head's expected
revision "absent" and its actual one. Publication writes only the database and
sends no mutation to a machine, and stays allowed during recovery mode (§12.2).
T3 consults recovery mode only for an assignment change: execution and
recovery refuses one, in recovery mode, on a scope not released in the current
epoch, because an attempt the restored state does not hold may still be in
flight for the old assignment. T3 reads that scope state from the machine row
it holds `FOR SHARE` and refuses `409 recovery-mode-active`, naming the scope.

The release's covered machines are selected as their `Desired` release in the
same transaction **(choice §17.6)**. Design §11.2 describes a release as
"published cluster/machine desired state" and execution and recovery defines
Desired as the release recorded as selected; neither says when it is selected.
Selection is not authorization: dispatch still needs a plan and an approval.
Every plan binds the `Desired` release current at its creation, and its
commitment compares it under the machine row's lock that T3 also holds, so a
publication leaves each covered machine's uncommitted plans unable to commit
(execution and recovery §2, §3.2 comparison 2).

The release's natural key is `(draft_id, draft_revision)`
**(choice §17.10)**. Each release machine records the plaintext configuration
digest compilation hands over (§1.1), and the release carries a content digest
over its metadata and those configuration digests, not over ciphertext. A
second commit for the same draft revision, after a commit-unknown or from a
second worker, finds that release by the lookup above (the draft's lock
serializes the two commits, and the unique key backs the lookup); it returns the existing
release if the digests match, as DB row 061 returned `existing=true`, and
otherwise fails `409 conflict`, as row 009 refused the same name with different
content.

The release's renderer and contract record (compilation §10.2) is taken
before T3, by the compiler: the contract is the cluster's, refused unless it is
on the list of supported contracts and not newer than the minor of the machinery
module the server was built with; the machinery
version and checksum are that build's own record of the module, and a build
that does not record them, or holds a replaced module, cannot publish (a server
fault, `500`: the operation is `failed`, not claimed again); the Kubernetes version is the kubelet image tag of every covered
machine's validated configuration, which must agree across them and lie in the
`SupportedWith` window of the cluster's contract. A refused contract or Kubernetes version is
`422 validation-failed`, naming the rule and the check, never the image or a path
(compilation choices §16.32 to §16.34).

### 6.3 Partial publication

Two directions, each walked in §13.2 and §13.3:

- **Provider write succeeded, database commit failed.** Two routes write the
  provider. Ingestion's generations exist and no committed draft references
  them: unused provider objects in design §7.4's sense. Nothing in the database
  refers to them, so nothing can resolve to them. A first key (§3.4) is stored at
  `access/talos-ca/<cluster>`, where `talos-access` reports the latest version.
  A failed commit leaves a stored version with no `FirstKeyAct` row naming it.
  That version is inert: signing reads the exact version the cluster's latest
  act names, never "latest". It is seen as a latest version newer than the
  latest act's `key_version`, and repaired by the next supply that reads a
  stored key and is made by a person or a holder of `key-replacement`, which
  records `replaced: true` and its act.
- **Database commit succeeded, provider state absent.** Bronzeward's order
  (provider write, then the database commit that references it) never
  produces this. A provider restored to an older snapshot does: it lost
  generations created after that snapshot
  ([PC §4](../design/research/20260924-provider-capability-comparison.md#4-the-matrix),
  row 083), and a provider older than the database fails both applying and
  regenerating the newer releases
  ([KL §3.2](../design/research/20260924-key-loss-restoration.md#32-what-each-case-showed),
  case H). The database then references an object the provider does not hold.
  The dependency monitor reads a 404, which stays `unknown`; because
  `DependencyStatus` records the dependency as `retained`, the change alerts at
  once as a regression (design §7.8 item 3;
  [RC §6.4](../design/research/20260924-retention-metadata-classification.md#64-criterion-4-provider-limits-and-the-alert-policy-the-evidence-supports)).
  Compilation refuses a dependency that is not `retained` (compilation §6
  step 3), and the release's applicability is execution and recovery's
  use-time check.

### 6.4 Orphans

An **orphan** is a provider generation under Bronzeward's generation path that
no committed reference row names. A deleted cluster's generations become orphans
(§3.6): the command below reports them, its claims being
ones the database no longer holds. The other sources are all from ingestion:

1. an ingestion refused or interrupted after compilation §2.3 step 6, whose
   claim is `abandoned`;
2. an ingestion whose draft transaction failed or was never reached;
3. a database restored to a snapshot older than the provider's, which rewinds
   away the claims and reference rows of later ingestions (KL case G shows the
   same for release records).

Each generation path is `gen/<cluster>/<claim id>/<value id>`, both components
application-generated random identifiers (§2) **(choice §17.8)**. The path is
therefore never reissued by a restore, and every orphan is attributable to the
claim that created it, or to a claim the database no longer holds.

Handling in the PoC:

- **Never deleted, never destroyed.** Design §7.8 item 1: Bronzeward removes no
  provider object, and cleanup would need the reference graph of design §7.4.
- **Never reattached.** A later ingestion mints new names (compilation §5.1);
  no orphan is adopted into a new draft, even after a restore
  removed the draft that referenced it. The input is ingested again
  (compilation §3.5) **(choice §17.8)**.
- **Reported.** The operator command `bronzeward orphans --config <file>
  [--cluster <id>]`, run on the server host as `migrate` and `token` are, reports
  orphans; no route serves them. It authenticates to the provider with the
  **orphan-report identity** and no other: a token of its own, from the file
  the configuration's `provider.reportTokenFile` names (mode 0600 or tighter,
  read at use) or from the pod sign-in of
  [compilation §1.1](compilation.md#11-signing-in-to-openbao), whose policy
  grants `read` and `list` on
  `secret/metadata/gen/*` and nothing else: no `secret/data/*`, no other
  metadata path, no Transit **(choice §17.30)**. The command lists
  `secret/metadata/gen/<cluster id>/` and then each `<claim id>/` under it,
  for the cluster given or, without `--cluster`, for every cluster directory
  `secret/metadata/gen/` lists, so that a cluster a restore removed from the
  database, its id now recorded nowhere else, is still found (source 3);
  all of this outside any transaction (rule 1 of §5), and then reads the committed
  reference rows naming those paths and the claims their claim components name
  in one statement, inside a read-only transaction, so that both come from one snapshot under read committed
  (rule 3 of §5): read apart, a draft transaction committing between the two
  reads would show a generation unreferenced and its claim `released`. The
  reference rows are those of import base and fragment revisions, of waiting
  changes and of own texts (§11.1). It
  reports each listed path that no committed reference row names and whose
  claim row does not record `held`, `resumed` or `paused`, with
  the claim's id and, where its row exists, its state, creation time and
  absolute expiry. The reference rows decide, not the claim's state: a
  `released` claim can leave an orphan (a further mark's generations created
  before an interruption at compilation §2.3 step 8, its earlier payload then
  resumed and released, compilation §3), and recovery-mode entry marks an
  earlier epoch's claims `abandoned` whatever their generations' references
  (§12.2). A claim recorded `held`, `resumed` or `paused` gives no orphan because its
  ingestion may still be in flight or under review (compilation §3.6), even past its expiry: the report goes by
  the state the row records, not by the read-time treatment of compilation
  §3.5, since a draft transaction that passed its owner check before the
  expiry may still release the claim (compilation choice §16.30). A recorded
  `abandoned` is final: the sweep and every other abandonment take the
  claim's row lock first and so follow that draft transaction. The
  unreferenced paths of a claim recorded `held`, `resumed` or `paused` that compilation
  §3.5 already treats as `abandoned`, past its absolute expiry or, for a
  `transient` claim, past its lease, are listed apart, as expired and not yet
  abandoned, with the same fields plus the claim's mode and lease, and never
  counted as orphans: with no controller running, no sweep marks such a claim
  `abandoned`, and omitting them would hide its orphans for as long as none
  runs. A claim row is committed by ingestion start (T11,
  compilation §2.3 step 0) before the first generation is created at step 6,
  so a path without one is source 3 above, or a claim this database never
  held. The report names paths, claim ids, states, modes and times only, never
  a value or custom metadata, on its output, in a log or in an error, and
  changes nothing in the provider or the database. It prints nothing until
  every listing and the statement have succeeded: a provider or database
  failure at any point exits nonzero with an error naming the failed step
  and no path, so a partial report is never printed as a complete one.

## 7. Idempotency

Design: [§11.1](../design/Talos_Configuration_and_Machine_Management_Design.md#111-api-style),
[§12.5](../design/Talos_Configuration_and_Machine_Management_Design.md#125-durable-operations-and-uncertain-outcomes).

### 7.1 The key

Every mutating request (`POST`, `PUT`, `DELETE`) carries an `Idempotency-Key`
header: 16 to 128 characters of `[A-Za-z0-9_-]`. The exceptions are two `POST`s
that only read and record nothing: `POST /discoveries` (§9.2) and the
equivalence check (§3.2.3). A missing key is
`428 idempotency-key-required` **(choice §17.9)**; design §11.1 asks for keys on
"every mutating operation that might be retried by clients or proxies", and any
of them can be.

A key is scoped to the authenticated principal: two principals may use the same
key independently. The record stores:

| Field | Content |
| --- | --- |
| `principal_id`, `key` | unique together |
| `fingerprint` | method, route template, path parameters, `If-Match` and the canonical JSON body (RFC 8785), hashed. The mutating requests with a query are the `DELETE` of a draft's fragment, profile or assignment entry, the `DELETE` of an adoption, the `POST` of a detachment, the `DELETE` of a change and the `DELETE` of a library fragment or profile. The removal of a draft's fragment or profile entry adds its `scope` when it is `library` (`scope=cluster` and no query are one request). Each removal that takes a `baseRevision` query adds it when it has one; an adoption's removal and a detachment add their `adoptedRevision` when they have one (§9.2) |
| `fingerprint_key` | for a keyed fingerprint, the digest key's identity and version (compilation §4.1); otherwise empty |
| `epoch` | the epoch identity at commit; for an entry (T9), the epoch it minted |
| `status`, `location`, `etag`, `body` | the response to replay; never a secret value (design §11.1) |
| `operation_id` | for a `202`, the operation it created |

The fingerprint is SHA-256, except for a route whose body can carry
unextracted input (a draft source update, a library fragment save, a change, an
ingestion request, a first key or a mark on a paused ingestion, whose paths can
name a secret mapping key): its fingerprint is HMAC-SHA-256 under compilation's
digest key, computed inside the ingestion package (compilation §4.1). It covers
the same parts, with the member that carries that input (`document`, a change's
`value` or a mark's `marks`) taken out of the canonical body and put after them;
a library fragment save's `baseRevision` and `contract` stay in the body. The record names the key version, and a
retry's fingerprint is recomputed under that version, not the current one, so a
rotation of the digest key does not turn a retry into
`422 idempotency-key-reused`. If the provider can no longer compute under that
version, the retry cannot be compared and is answered `422` all the same; the
client retries under a new key. T1's `If-Match` refuses a draft update that
already committed. An ingestion whose `ingest` operation is still `running` is
refused by that operation's natural key (§7.3), which names it;
once the operation succeeded its draft write moved the draft, and `If-Match`
refuses the new request, and once it failed the new request is the only one.
A draft entry that compilation refused after its claim existed committed only
its claim and the refusal's records (§7.2), so nothing refuses the new
request: it ingests afresh and, refused again, leaves a second abandoned claim
whose generations are orphans (§6.4). That is the cost of this path; the
stored refusal is not replayed under the new key.
How digests compare across a rotation is open in
compilation §4.1. An unkeyed digest of a low-entropy
secret would be an offline guessing oracle
([E1 §7](../design/research/20260922-secret-ingress-extraction-before-persistence.md#7-limits);
compilation §4.1). A request body is never stored, not even in a transaction
later rolled back: a rolled-back row still reached the write-ahead log
([E1 §4.4](../design/research/20260922-secret-ingress-extraction-before-persistence.md#44-the-forbidden-design-measured)).

### 7.2 Behavior

The record is inserted by the same transaction that commits the request's
effect (T1, T2, T4, T5a–T5f, T9 and T11 of §5), and by no other
**(choice §17.9)**, apart from the draft entry routes' refusals below. A
refused request commits no effect and no record, so a retry is evaluated afresh
against current state; since the refusal changed nothing, re-evaluating it
cannot duplicate anything. Transactions that serve
no request (T3, T6, T7, T8) write no record, and neither does a lost `warden`
role's (T5g), which is no part of the effect of the request that showed it.

Before running anything, the handler looks the key up and replays a committed
record without executing. A record whose `epoch` is not the current one is not
replayed: its response describes an act that a recovery-mode entry has since
fenced (an approval that authorizes nothing, a job that entry failed), and
executing it afresh would repeat the act without the client asking again. The
request is refused `409 conflict`, naming the stored request and its epoch,
and the client retries under a new key **(choice §17.9)**. The request's
transaction then takes, as its first statement, a transaction-scoped advisory
lock on a hash of the principal and key (`pg_advisory_xact_lock`), and looks
the key up again under it, by the same rules. A
concurrent duplicate therefore waits for the first transaction to end. The
unique index on principal and key backs the lock. The draft entry routes run
ingestion before T1, outside that lock; their claim carries the principal and
key under a partial unique index over live claims, so of two concurrent
duplicates only one creates a claim and ingests, and the other is answered as
below.

A mutating request may also carry `Bronzeward-Expected-Epoch`, the epoch its
client expects (§9.1; [client contracts](client-contracts.md#13-alternatives-and-open-choices)
decision D10, option (a)). A lookup that finds no record compares it with the
epoch the lookup read, and another is refused `412 epoch-mismatch`, naming the
current epoch; no act or idempotency record commits, and what the route
committed before that lookup stays: a draft entry's staging claim, a scope
mark's recorded observation (§9.2), or a principal row (§14). A key with a record is answered by that record
as above, so an earlier epoch's record still answers its `409`, and a request
without the header is not checked. A present header must name an epoch: an
empty one, like two, is `400 invalid-request` (§9.1), never taken as absent. The check is part of the lookup, and only a
lookup under the key's lock refuses: one without it, which may have waited on
an entry and missed a record committed ahead of it, reads again under the lock
first. The transaction's own lookup also holds its lock of the installation
state: an entry that committed before that lookup read is seen, and one that
has not waits for the request's transaction to end. Only an entry changes the epoch,
and it abandons every earlier epoch's staging claim (§12.2), so on a draft
entry route this refusal records nothing. Clients send the header on every
write except the recovery entry (client contracts §8.4). Wherever this document,
the table below included, says that a request whose key has no record executes,
ingests afresh or is answered by a staging claim, that holds only when its
`Bronzeward-Expected-Epoch` is absent or names the current epoch; otherwise a
lookup refuses it `412 epoch-mismatch`. The first lookup runs once
authentication, the route's role and human-only check (§10.3), the
recovery-start refusals (§12.2) and the request's headers, query, input, keyed
fingerprint and principal are accepted, and before every other check of its
route. A lookup runs again in a draft entry's claim transaction and in the
request's transaction, before their checks, so the same holds of each refusal
that §9.2 and §14 give for a route's own checks in those transactions, a
superseded controller's
`503 epoch-superseded` among them. The `412` precedes only those refusals. The
work a route does outside those transactions has no lookup of its own, except in
the saves of a library fragment and a library profile (§3.1.3): their
preparation looks the key up before it checks the text or the pins, and a
fragment save with `profiles` does so once more where its checks of the base,
the contract or a profile refuse, so that the `412`, or the key's record,
answers in place of that refusal. When an entry commits after the last of these
lookups, a refusal that work answers itself, before the transaction, can come
first, whatever the header names. For
example, a scope mark answers `409 recovery-mode-active` when the entry commits
before the mark reads its scope, and its observation answers
`503 epoch-superseded` when the entry commits after that read and before the
observation is recorded (§9.2); a draft entry's ingestion ends `5xx` when the
claim's heartbeat is refused, after the entry abandoned the claim, while a
generation create is still to run. Such a refusal records no act or
idempotency record, and what the route committed before it stays (§14): a
draft entry's staging claim, a scope mark's `observation-started` entry, or a
principal row. A
repeat under the same key whose header names the earlier epoch is then refused
`412 epoch-mismatch`.

The draft entry routes are also the one exception to "a refusal commits no
record", because their ingestion persists a staging claim before T1 that a
refusal does not undo. Their claim records the principal and the idempotency
key. A `4xx` refusal after the claim exists (compilation's `422`, or T1's
`412 precondition-failed`, `409` or `422 validation-failed` with
`"rule": "unknown-reference"`, §9.3) commits the
idempotency record with the refusal's response, and the act of §10.5 naming
the refused request, in the transaction that records the claim's outcome: the
claim and its provider generations persist, so the audit records who caused
them. A retry therefore replays the refusal and ingests nothing. A `5xx`
refusal records nothing; a retry ingests afresh once the earlier claim has
ended, as below. T1's `412 epoch-mismatch`, like a `5xx`, records nothing.
A retry that finds a claim for its key but no record looks at the claim's
lease (compilation §3). While the lease is live, the first request may still be
ingesting, and the retry answers `409 conflict` naming the request in progress;
the client retries later and then gets the first request's replay. Once the
lease has lapsed, the earlier attempt has ended without a commit (a `503`
inside T1, a killed handler), and the retry abandons that claim (compilation
§3.5) and ingests afresh. Each key thus holds at most one live claim, and an
abandoned claim's generations are reported as orphans (§6.4).

| Situation | Response |
| --- | --- |
| New key | executed; record committed with the effect |
| No record for the key (new, refused, rolled back or removed by a restore), `Bronzeward-Expected-Epoch` not the current epoch | `412 epoch-mismatch` naming the current epoch; the request's own transaction executes nothing, and what the route committed before the refusing lookup stays (above) |
| Same key, same fingerprint, record from the current epoch | the stored status, headers and body, with `Idempotent-Replayed: true`; nothing executes |
| Same key, record from an earlier epoch | `409 conflict` naming the stored request and its epoch; nothing executes |
| Same key, other fingerprint | `422 idempotency-key-reused` |
| Same key while the first request's transaction is open | waits on the key's lock; then replays if the first committed, or executes if it rolled back |
| Same key after the request that used it was refused | executed afresh; on a draft entry route refused after ingestion, the stored refusal replayed |
| Same key after a restore that removed the record | executed afresh (§12.4); `412 epoch-mismatch` if `Bronzeward-Expected-Epoch` names an earlier epoch |

The waiting row follows PostgreSQL's advisory-lock semantics and is not
measured for requests: DB row 013 retried the same key sequentially and got the
first operation back with `created=false`
([DB §4.3](../design/research/20260924-database-semantics.md#43-s3-unique-operation-intent)),
and the migration runners waited on a transaction-scoped advisory lock
(DB §4.6), but no row raced two requests with one key.

Records are kept for the PoC (§3). An idempotency key prevents duplicate
intent in the manager; it does not make a remote effect exactly once (design
§12.5).

### 7.3 Natural keys

Some effects also have a key of their own, which holds even when a client
retries with a new idempotency key:

| Effect | Natural key | On a second request |
| --- | --- | --- |
| Release | `(draft_id, draft_revision)` | the existing release if the digests match, else `409 conflict` (§6.2) |
| Publish operation | at most one `queued` or `running` `publish` operation per `(draft_id, draft_revision)`, by a partial unique index over `kind = 'publish'` only | the existing `publish` operation, `202` |
| Ingest operation of `POST /ingestions` | at most one `running` `ingest` operation per `(draft_id, draft_revision)` it binds, by a partial unique index over `kind = 'ingest'` only: only one of them could write that draft revision, and each would write the provider | `409 conflict` naming the existing operation |
| Operation | one per plan, by unique index on the plan, created at the commitment (§8.1) | execution and recovery's comparison 0 refuses a second commitment (DS row 009) |
| Approval | one per plan and epoch, by unique index on `(plan_id, epoch)` (design §13.7 item 3); a revoked approval makes its uncommitted plan `revoked` (§8.1), and only an unexpired plan approved in an earlier epoch is approved again, in the current one (execution and recovery §2) | `409 conflict` |
| Active operation per machine scope | partial unique index over `committed`, `sending`, `verifying`, `unresolved` | execution and recovery's refusal (DB row 012; DS row 010) |
| Active operation per rollout scope | at the PoC rollout limit of one, a partial unique index on the rollout scope over `committed`, `sending`, `verifying`, `unresolved` (execution and recovery §3.2, comparison 5); not evidenced there | execution and recovery's refusal |
| Machine | its identity key: `smbiosUuid` or `talosNodeId`, exactly one of which `POST /machines` requires, each by its own unique index across the installation | `409 conflict` naming the existing machine |
| Cluster | its `talosClusterId`, required by `POST /clusters`, by unique index across the installation | `409 conflict` naming the existing cluster |
| Machine name | its cluster and `name`, where a machine has one, by a partial unique index (§3.5) | `409 name-in-use` naming the existing machine, never `conflict`, which names a machine with the same identity key |

The publish and ingest indexes are separate, each over its own kind, so a
`publish` and an `ingest` operation bound to one draft revision never collide,
and T2 returns only a `publish` operation as the existing one.

The machine key is fixed at inventory and never changes: the operator supplies
the machine's SMBIOS UUID when it reports one (`talosctl get
systeminformation`), and otherwise its Talos node ID (`talosctl get
identity`); a body with both, or neither, is `400 invalid-request`
(execution and recovery's choice §10.26). The key makes one supplied value
one record, so one coordination scope: two inventory requests for it under
different idempotency keys cannot both commit. It is design §8.5's detection
of a duplicate SMBIOS UUID, never a merge. Design §4.4 calls hardware evidence
"not an infallible primary key": SMBIOS's nil and all-ones values are
accepted as a UUID, so a second machine reporting the value of one already
recorded, like a clone sharing a UUID, cannot be inventoried under it;
recorded under its node ID instead, it is refused at every comparison below,
since its node reports a UUID, so it cannot be used in the PoC.
A Talos node ID is an opaque string accepted as Talos prints it (44
alphanumeric characters on the nodes read for choice §10.26); it is compared
byte for byte, never normalised. The
cluster key is the Talos cluster ID the operator reads from one of its nodes
(`talosctl get info`): the padded base64 encoding of 32 bytes, in the
standard alphabet or in the URL-safe alphabet. The server stores the standard
spelling and compares that spelling byte for byte; a second cluster generated
from the same Talos secrets bundle shares it and is refused `409 conflict`.
The decision follows this paragraph. The indexes cannot catch a record entered with a
wrong value, or under the node-ID key for a machine that reports a UUID;
execution and recovery refuses either at dispatch instead. There, the node's
observed identity must match this record and its cluster's before any send
(its §3.2 comparison 3) and before a scope is `ready` after a restore (its
§7.4), so a dispatch whose evidence read shows a node that is not the recorded
machine, or a record entered with a wrong value, is refused before it sends.
A node swapped between that read and the send is a residual its choice §10.26
states.

Decision on the spelling of the cluster ID (ginsys/bronzeward#771). Talos
before v1.14 prints a new cluster ID in the URL-safe alphabet. Talos v1.14
prints it in the standard alphabet (machinery v1.14.5, `discovery_identity.go`
and the secrets bundle generator). Talos never decodes the value and uses it
only as a unique identifier. This specification states only the rule below
and makes no claim about the spelling of a cluster that was upgraded.

- The rule: `POST /clusters` and the node read accept either alphabet. Each
  converts an accepted value to the standard spelling before it is stored or
  compared. A value is accepted when it decodes to exactly 32 bytes and
  encodes back to the same text in its own alphabet. `POST /clusters` refuses
  a value that mixes the two alphabets, has the wrong length, has no padding,
  has extra padding, has non-zero padding bits or contains a line break with
  `400 invalid-request`. The node read passes such a value on as read. The
  observation then records the identity as unread with the cause
  `identity-read`, and ingestion refuses the machine with `409
  machine-identity-mismatch`.
- The checks: the cluster table and the observation table accept only the
  standard spelling. The API and the two database checks agree, so a value
  that passes the API never fails a check.
- Alternative A, accept only the standard spelling: it refuses every cluster
  ID that contains `-` or `_`, which is what Talos before v1.14 prints for most
  clusters, and it makes the operator convert the value by hand. Rejected.
- Alternative B, accept both and store the value as given: one cluster has two
  spellings, so the unique index cannot find a second registration in the other
  spelling and the identity comparison at dispatch fails for a correct record.
  Rejected.
- Chosen, alternative C, the rule above: one stored spelling keeps the unique
  index and every byte-for-byte comparison sound, and the operator pastes what
  the node printed.

## 8. Asynchronous operations

Design: [§11.1](../design/Talos_Configuration_and_Machine_Management_Design.md#111-api-style),
[§15.2](../design/Talos_Configuration_and_Machine_Management_Design.md#152-operation-timeline).

Long work is an **operation**: a durable record with an `op` identifier. A
request that starts one returns it in `202 Accepted` with
`Location: /api/v1/operations/<id>`; the identifier is generated and committed
with the idempotency record before the response is written, so a retry of the
request returns the same handle. The controller creates the operation of a
plan itself, at the dispatch commitment (§8.1).

| Kind | Created by | States |
| --- | --- | --- |
| `publish` | `POST /drafts/{id}/publications` | job states (§8.2) |
| `ingest` | `POST /ingestions` (import, drift adoption), `running` with its staging claim (§5.1), through any review pause (compilation §3.6); a mark, continuation or takeover answers with that ingestion's operation | job states (§8.2), never `queued` |
| `apply-config` | the dispatch commitment of an approved plan | execution and recovery's operation states |
| `adopt` | the commitment of an approved plan with `operation: adopt`, which records the adoption and sends nothing | created directly in `completed`, with the adoption record as its outcome (execution and recovery §6.3) |

### 8.1 Plans and their operations

A plan's operation is created by the dispatch commitment, not with the plan
**(choice §17.11)**. Until then the plan resource is the handle: design §11.1
has the client create a plan and record an approval, "the controller then
dispatches the approved plan (§12.7), and the client follows the operation it
creates", and its `GET /api/v1/operations?plan=...` answers an empty list until
the commitment and the one operation after it. Design §12.5 asks for "durable
intent before send", which the commitment's operation row is. The commitment
transaction inserts the operation, links the plan state to it and moves the
plan to `committed`; the unique index on the operation's plan (§7.3) is
execution and recovery's comparison 0, which DS row 009 exercised when it
refused a second executor on "an operation for plan A exists".

The plan's state is a mutable projection beside the immutable binding
(PlanState, §3); its semantics are execution and recovery's:

| Plan state | Entered by |
| --- | --- |
| `proposed` | plan creation (T4) |
| `approved` | the approval (T5a), or at its creation a standing rule's (T4, §10.3.3) |
| `committed` | the commitment, which creates the operation (T6); terminal for the plan |
| `revoked` | before the commitment: a revocation of the approval currently authorizing it (T5b) or of that approval's identity (T5c), or for an approval by rule the rule's end (§10.3.3); terminal |
| `cancelled` | before the commitment: a cancellation (T11); terminal |
| `expired` | before the commitment: the plan's expiry; terminal |

A cancellation and an approval revocation write the projection in their own
transaction. Expiry, a revocation of the approving identity and, for an
approval by rule of the current epoch, the rule's end (§10.3.3) are evaluated
by the server clock, the principal's `revoked` flag and the rule's records
whenever the plan is read or locked, and are written by the next transaction
that locks the plan state and commits (a refused request writes nothing);
execution and recovery's comparison 1 refuses such a plan either way. The
stored reason of a `revoked` plan is `approval-revoked`, `identity-revoked`,
`rule-revoked`, `rule-expired`, `author-role-lost` or `author-grant-revoked`
(§10.6); no read answers it.
An `approved` plan whose approval is from an earlier epoch stays `approved`
but cannot commit until a `warden` approves it again in the current epoch
(execution and recovery §2; T5a).

**A person's approval does not send an `apply-config` plan** (choice §17.83;
design §12.7). The plan reads `approved` and waits until a `warden` starts its
apply (T5j): the commitment (T6) takes an approval by a person only once an
apply start names it, and takes an approval by a standing rule with none. A
start belongs to one approval, so a plan approved again in a new epoch waits to
be started again. While it waits, the plan's `awaitsApplyStart` is `true`; its
`applyStart` member says who started it and when, and is null before that. The
plan's expiry, a revocation and a cancellation end a waiting or a started plan
alike until the commitment. A start is not withdrawn: revoke the approval or
cancel the plan. An `adopt` plan sends nothing and takes no start.

**One act may approve the plans of several clusters** (T5k; choice §17.84; design
§12.7). `POST /approvals` names the plans a person was shown, of one cluster or
many, and records one approval per plan under one act. A plan row is immutable,
so a plan's identifier is what was shown; a plan made, replaced or changed
afterwards has another identifier or another state, and is not in the act. The
person needs `warden` on the cluster of each plan, installation-wide or by a
grant (§10.6). **The act approves all of its plans or none**: where one plan
cannot be approved, because the person lacks the role on its cluster, it does
not exist, its machine's scope is pre-restore unaccounted, or its state is not
`proposed` nor `approved` by an approval of an earlier epoch (cancelled,
revoked, expired, committed or already approved in this epoch), the answer names
every such plan with its reason and writes nothing, and the person asks again
without them. Each approval carries what T5a computes for its own plan, its
self-approval mark and its unseen overwrite. The approvals do not start any
apply: a client that offers both sends each plan's start (T5j) after the act, one
act each, and a lost answer leaves each plan's state readable at
`GET /plans/{id}`. A repeat of the request with the same key (§7.2) by a person
who has since lost `warden` on a plan's cluster is refused `403 forbidden` naming
that plan, as a first request is (§10.6); a person who still holds it on every
plan gets the stored answer.

**A start may carry a window** (choice §17.85; API revision 45): `window` with
`from` and `until`, both required, `until` after `from`, each kept to the
microsecond the database stores. The controller commits the plan only from
`from` until `until`, judged at the clock the commitment reads after its locks
(rule 4); a start without a window, or with `null`, means now, as before. A
window is refused with `400 invalid-request` when one end is missing or `until`
is not after `from`, and with `409 conflict` when `until` is not in the future
at the start's own clock, read after the act-order lock, or is after the plan's
expiry (so the window never outlives the plan). A `from` that is not in the future
opens the window at once. The window is part of the start and is never
changed: a plan whose window has not opened cannot be given another, and the
old plan remains eligible for commitment when its window opens. **To change a window that has not
opened, a warden revokes the old plan's approval FIRST, then makes, approves
and starts a new plan.** If both stand, the machine takes the first to send:
the other is refused at its commitment, by comparison 4 while an operation holds
the machine's scope and by comparison 2 once that operation has moved the
machine's baseline (execution and recovery §3.2). The plan's `applyStart.window`
gives `from`, `until` and `state`: `before` (not open), `open`, or `closed`.
A plan whose window closed before its commitment is not committed or sent, and
no operation or refusal is recorded for the window; it stays `approved` until it
expires (a plan whose expiry is reached first, which a window ending at the
expiry also meets, is refused as an expired plan, as any plan is), and a new plan, with a new approval and start, is the retry. The window
bounds the commitment, as the plan's expiry does: an operation committed inside
it goes on to its attempt and send under the operation's own rules (execution
and recovery §3), and `state` reads `closed` once `until` has passed, whether
or not the plan was sent. The window is no event of its own: the controller
finds it open at its next pass, one heartbeat after the last. A pass busy with
an earlier plan's dispatch is later, so a window shorter than a pass can close
unsent, and a client gives a window many heartbeats long. A standing rule's
approval takes its window from the rule, every day, and a person's start gives
none to it (§10.3.3 "A rule's window"; API revision 46).

After `committed`, the operation carries the
state; a revocation, cancellation or expiry after it is recorded against the
plan and reaches the operation through execution and recovery's §3.3.

T5b, T5c and a cancellation do not change the operation themselves. A
`committed` operation always has an owner (§5.1), and the owner's next attempt
transaction fails comparison 1. That transaction rolls back, and a separate T6
transaction, under the machine row and operation locks, records the operation
`unresolved` with its timeline entry (execution and recovery §4, `committed` →
`unresolved`). With no attempt ever committed and none possible, the same
transaction records it `cancelled` (`unresolved` → `cancelled`), which
releases its scope. The owner holds no lease on the operation. An owner that
stops before that keeps the operation until a takeover (T8): any running
controller takes over once it has found that owner's registration lapsed for
one of the owner's leases, and `admin`
may request a takeover at any time (execution and recovery §3.4; recovery-mode
entry takes over too, its §7.2). The takeover records the operation
`unresolved`, and a new owner that runs an executor performs the same
classification. So after an owner stops, releasing the scope needs no act while
some instance runs an executor.

### 8.2 Job states

| State | Meaning |
| --- | --- |
| `queued` | Accepted; no worker holds it. A `publish` operation only. |
| `running` | A worker holds it under a fence and lease (§5.1); an `ingest` operation, the owner of its staging claim. An `ingest` operation whose claim is `paused` (compilation §3.6) is also `running`, with its lease ended and no worker: the pause is not a lapse, and only a mark, a continuation or the claim's abandonment (the operator's, absolute expiry or recovery-mode entry, compilation §3.5) moves it (§5.1). |
| `succeeded` | Terminal. `result` names the release or draft produced. |
| `failed` | Terminal. `error` is a problem document (§9.4). |

Every transaction that moves a `publish` or `ingest` operation to `succeeded`
or `failed` appends its terminal event (T7) in the same transaction, so the
event stream (§8.3) shows how it ended. That includes every abandonment below
and recovery-mode entry (T9), not only the commits of T1 and T3.

A worker whose lease lapses is superseded by the next claim; its late commit
is refused by the fence. A `publish` job is safe to run again, because its
commit is keyed by draft revision (§6.2). An `ingest` operation is not re-run:
its input was held in memory or in staging, and compilation's claim rules
decide between takeover and abandonment (compilation §3.4, §3.5). Every
transaction that writes a staging claim `abandoned` fails that claim's
`ingest` operation, if one is still `running`, with `ingestion-abandoned` in
the same transaction: the operator's abandonment (T11), an ingestion start
whose draft revision's running operation has a claim that is due (T11), the
sweep that writes a lapsed transient claim or an expired one abandoned and a takeover with
nothing to decrypt (T8; compilation §3.4, §3.5), and recovery-mode entry (T9)
**(choice §17.12)**. An owner that refuses its own ingestion (compilation
§2.3), a failed node read of a `source: machine` ingestion (§3.3) among them,
abandons its claim too, and fails the operation with that refusal's problem
in the same transaction instead.

Recovery-mode entry fails every `queued` or `running` `publish` job with
`recovery-mode-entered`, and every `running` `ingest` operation with
`ingestion-abandoned` as it abandons its claim (§12.2) **(choice §17.12)**.

### 8.3 The resource and its progress

```json
{
  "id": "op_zcfwgr7trb76z3zmsndrnk5mcm",
  "kind": "publish",
  "state": "running",
  "epoch": "ep_bqeknkmarvikuy7ofil2okekgi",
  "lastEvent": 3,
  "subject": {"draft": "drf_2rmpezm5rfx47azsgmp66z457a", "draftRevision": 7},
  "createdBy": {"principal": "idn_5u4k6llt7jsktfhcfv35xmdetu",
                "role": "publisher"},
  "createdAt": "2026-09-26T09:14:02Z",
  "result": null,
  "error": null
}
```

Progress is the operation's timeline. `GET /api/v1/operations/{id}/events`
returns it as a cursor-paginated JSON list, or as Server-Sent Events when the
request accepts `text/event-stream`. Each event's SSE `id` is
`<epoch>:<revision>`, where the revision is the entry's machine revision for
a plan operation and its event number for a `publish` or `ingest` operation
(§5, T7); either increases along one operation's events. A client resumes
with `Last-Event-ID`; an id from another epoch cannot be resumed, so the
server sends a `reset` event and the timeline from its start. The server ends
a stream no later than the `exp` of the token that opened it. A token past its
`exp` but inside the 60 seconds' skew of §10.1 opens no stream: the server
answers it `401 unauthenticated` before any read, and so it answers a first
read that the token's `exp` ends, never `503 dependency-unavailable`. The
server compares `exp` with the database's clock that verified the token (§5
rule 4), not with its own clock. The client
reconnects with `Last-Event-ID` and a fresh token, verified as any request
(§10.1), so an identity revocation, a denied subject or a changed group takes
effect on a stream within the token's lifetime. A stream that has sent nothing
for 15 seconds sends the comment line `: keep-alive`, which carries no id and
no event, so an intermediary's idle timeout longer than that does not cut it
and the client's `Last-Event-ID` still names the last event. Epochs are compared by equality only; the entry
time of each `RecoveryEpoch` row orders them for display. A plan operation's
events begin at its commitment and link its plan and approval, whose entries
are on the machine's timeline (`GET /machines/{id}/timeline`). They continue
with its attempt, response, accounting, classification, ownership-transition
and operation-state entries and, when it completes, the `Applied` change
(execution and recovery §4.1). Each JSON event is `{"id": "<epoch>:<number>",
"type", "at", "data"}`: the epoch is the one the read held, so a client's
resumption within it is by number and an id of another epoch cannot be
resumed; `type` is the entry's kind (a publish or ingest event's own type) and
`data` is the entry. A response's text and an artifact digest are not served on
the events, the machine timeline or the operation's result (choice §17.38);
the entry in the database holds them. A stream also ends once the operation is
terminal and its events are written; `unresolved` is not terminal. The
resource of an apply-config operation also lists its `attempts`, each with its
response class and code and its accounting basis once recorded, and the
operation's `subject` names its `plan` and `machine`. An `ingest`
operation's `subject` names its draft revision and its `ingestion`, the staging
claim it runs (§9.3). A machine resource's
`observed` is the latest observation that read its configuration, with the
release among its Applied and Desired whose artifact the observation matched
(`null` for neither), so Desired, Applied and Observed are three values that
agree once an operation completed. Polling the resource is always supported
(design §11.1). WebSocket is not offered in the
PoC **(choice §17.14)**.

An `ingest` operation's events are `{"type": "started"}`, written with the
operation; `{"type": "staged"}` once an encrypted claim's envelope is stored;
`{"type": "taken-over", "generation": <n>}` when a takeover (compilation §3.4)
resumes the claim at owner generation `n`; `{"type": "resume-failed", "code":
"dependency-unavailable"}` when that owner, or the run of a mark or a
continuation (compilation §3.6), cannot decrypt the envelope, the claim left
`resumed` or `held` to its lease; and one terminal event, `{"type":
"succeeded", "importBaseRevision": "<ibr identifier>"}` or `{"type": "failed",
"code": "<problem code>"}`. A takeover with nothing to decrypt writes the
failure with `"cause": "nothing-to-decrypt"`, and a failed node read writes it with the cause that
ended it: `smbios-uuid`, `node-id`, `cluster-id` or `identity-read` for a machine-identity-mismatch, and
the access causes of §3.3 for talos-access-unavailable. Only the three identity field names also appear in
the failed operation's problem document (§9.4). An ingestion under review
(compilation §3.6) adds `{"type": "paused", "generation": <n>}` each time its
claim pauses; `{"type": "marked", "generation": <n>, "paths": <count>}` when
a mark takes it; `{"type": "mark-refused", "generation": <n>, "problem":
<problem document>}` when a mark is refused before any provider write, the
problem naming the rule and the mark's position in the request, and no path
(compilation §3.6 item 4); and `{"type": "continued",
"generation": <n>}` when the operator continues it. A stream resumed with a
`Last-Event-ID` from another epoch first sends a `reset` event, with data
`{}`, then the timeline from its start. No event carries input text. The operation resource shows its stored row: an operation
whose claim a read already treats as abandoned (compilation §3.5) stays
`running` here until a sweep writes it: the next periodic sweep, or a later
one if that sweep fails or waits for a lock. An ingestion start of the same
draft revision writes it first (T11), so the natural key (§7.3) never refuses
on a claim already treated as abandoned.
The read of the operation resource locks the operation's row `FOR SHARE` only for an `apply-config` or `adopt`
operation, which shows its attempts: a transaction that moves the operation and records an attempt or its accounting
commits whole before or after that read. An `ingest` or `publish` operation shows no attempts, so its read takes no
lock and answers while a transaction that moves the operation is open; it shows the row as last committed. Whether an
operation has a plan is fixed when the row is inserted.
`GET /ingestions/{id}` reports the claim's state as read.

A `publish` operation's events are `{"type": "queued"}`, written with the
operation (T2); `{"type": "claimed", "generation": <n>}` at each job claim
(§5.1), so a job claimed again after its lease lapsed shows each generation;
and one terminal event, `{"type": "succeeded", "release": "<release
identifier>"}` (T3) or `{"type": "failed", "code": "<problem code>"}` (§6.2).
A stream resumed with a `Last-Event-ID` from another epoch first sends a
`reset` event, with data `{}`, then the timeline from its start. No event
carries input text.

## 9. API

Design: [§11](../design/Talos_Configuration_and_Machine_Management_Design.md#11-northbound-web-api),
[§13.7](../design/Talos_Configuration_and_Machine_Management_Design.md#137-poc-identity-and-approval-policy).

### 9.1 Conventions

- JSON under `/api/v1`, reached by clients over HTTPS. TLS may terminate in
  front of the server (an ingress or API gateway); the hop behind it is the
  deployment's choice: plain http on a network it protects, TLS per service,
  or encryption by the network layer. The PoC server listens on plain http.
  Unknown, repeated or differently cased request members are refused at
  every level of the body; a map member's keys are not a listed set,
  though its own contract may restrict them, and none may repeat
  **(choice §17.14)**.
- **Deprecation policy** **(choice §17.14)**: within `v1`, fields and routes
  are added, never removed or changed in meaning. A route due for removal
  answers with a `Deprecation` header for at least one minor release first. A
  breaking change is a new version prefix. The policy binds from the first
  release (§11 rule 6); before it, the role ladder (§10.3.4) changed `v1` in
  place, at revision 25 **(choice §17.66)**.
- **API revision**: a whole number, served by `GET /server` (§9.2). Revision 1
  is `v1` as of the change that added that route. Every later additive change
  within `v1` (a route, a response member, a request field, an enumeration
  value or a problem code) raises it by one in the same change and adds its row
  to the table below. A client compares the served revision with the minimum
  it declares (client contracts §7).
- **Pagination**: every collection except `GET /principals` (§9.2) takes
  `limit` (default 50, at most 500) and
  an opaque `cursor`, and answers with `next` when more remain. A cursor
  carries the epoch identity; a cursor from another epoch is
  `400 cursor-invalid` **(choice §17.14)**.
- **Redaction**: responses carry sanitized sources, reference names and
  compilation's redacted review data; never a secret value, ciphertext or
  baseline (design §11.1). Two exceptions, each answering a sanitized
  document that can still hold a value no one has marked, under `no-store`:
  `GET /ingestions/{id}/review` answers the staged one to the operator
  reviewing it (§9.3, compilation §3.6), and
  `GET /import-base-revisions/{id}/document` answers the stored one to any
  `author` for an import read from a node, and to the author who made the
  import from a file they provided and continued its review (choice §17.41),
  of a hidden copy only to those of them who hold `warden` (§3.2.1).
  **One read is an accepted limit:** `GET /fragment-revisions/{id}`
  answers a fragment's sanitized text to every role, and that text can hold a
  value no one has marked, because a fragment update ingests under a transient
  claim that no review reads before it is stored (§9.3, compilation §3.6, §2.4
  and §8.4). It is served as an ordinary read, under the accepted limit that
  marking is load-bearing, and it does not join the exceptions above. The owner
  decided it (Serge, typed 2026-11-20 11:36 CET, answering
  [ginsys/bronzeward#974](https://github.com/ginsys/bronzeward/issues/974):
  "1. Every role, limit recorded."); protecting the read is a new decision.
- Every response to an authenticated request carries `Bronzeward-Epoch` with
  the epoch identity the request read, and `Bronzeward-Recovery-Mode: true`
  while recovery mode was in effect in that read. The read is the one that
  decided the answer where one did (a write's committed transaction or the
  one that found its record, a replay, a read route's read, the lookup of a
  `412 epoch-mismatch`), and otherwise the one made once the request
  authenticated. A committed recovery entry or exit instead names what it
  leaves in place: the entry the epoch it minted, in recovery mode, and the
  exit its epoch outside recovery mode. An entry that commits after the read
  the headers report replaces the epoch they carry, so an answer that carries
  them, a refusal such as `503 epoch-superseded` included, can carry the epoch
  that entry replaced; a client confirms the epoch with
  `GET /identity` before acting on a change (client contracts §8.4 item 3). A
  `401`, a `403 identity-revoked` and the liveness probe carry neither: they
  answer a caller who has not authenticated, and the epoch is data (§10). A
  `503 dependency-unavailable` answering a failed read of the installation
  state made once the request authenticated also carries neither: it has no
  epoch to name.
- A mutating request may carry `Bronzeward-Expected-Epoch`, the epoch identity
  its client expects. When its key has no record and the header names another
  epoch, it is refused `412 epoch-mismatch` (§7.2), whose `Bronzeward-Epoch`
  and body name the current one. The header is optional; two of them, or an
  empty one, are `400 invalid-request`.
- Every answer of the API, authenticated or not, problems included, carries
  `Cache-Control: no-store` and `Bronzeward-Request-ID`, the request's
  identifier: the `instance` of a problem the request answers (§9.4) and the
  identifier its server log lines name. A replayed answer (§7.2) carries the
  identifier of the request that replays it, while a stored problem it replays
  keeps the `instance` of the request that stored it. The liveness probe
  carries neither. No answer sets a cookie or a CORS header.
- **Machine-readable description**: [`api/openapi.yaml`](../../api/openapi.yaml)
  describes every served route of §9.2 in OpenAPI 3.1 (a route this contract
  marks as not yet served is added with the change that serves it, §9.3), with its roles, human-only,
  `If-Match` and start-mode restrictions as `x-bronzeward-*` extension fields.
  `internal/api/openapi_test.go` fails when it and the server's route table
  differ in either direction, in those facts or in an operation's path
  parameters, `Idempotency-Key` and `If-Match` parameters or request body. The
  API tests validate every answer's status, headers and body on a described
  route, except an answer of the event-stream route, and the body of every
  request the server accepted, against it
  (`internal/api/openapi_response_test.go`). A route change updates it in the
  same change. Clients generate their request and response types from it with
  an OpenAPI 3.1 generator of their choosing; idempotency keys, ETags, epochs
  and token renewal stay hand-written client behavior
  ([#275](https://github.com/ginsys/bronzeward/issues/275)).

API revisions:

| Revision | Adds |
| --- | --- |
| 1 | `v1` as of `GET /server` |
| 2 | `Bronzeward-Expected-Epoch` on mutations and `412 epoch-mismatch` (§7.2) |
| 3 | `order` and `tail` on `GET /machines/{id}/timeline` (§9.2) |
| 4 | `GET /principals` (§9.2) |
| 5 | `display` on `GET /principals` (§9.2, §10) |
| 6 | `GET /machines/{id}/position` (§9.3) |
| 7 | `GET /import-base-revisions/{id}/document` (§9.2, choice §17.41) |
| 8 | `POST /clusters/{id}/first-keys` (§9.2, §3.4) |
| 9 | `serial` and `notAfter` in the `access` object of an observation (§9.2, §3.3) |
| 10 | `name` on a machine and on `POST /machines`, `POST /machines/{id}/names`, the `name-change` timeline entry and the `name-in-use` problem code (§3.5, choice §17.43) |
| 11 | `POST /discoveries`, a `POST` that only reads (§9.2) |
| 12 | `GET /clusters/{id}/talos-access` (§9.2, §3.3 "Presence") |
| 13 | `formOnly` on a machine and on an adopt plan's `baseline` evidence, `fromFormOnly` on a plan's `diff` (§9.3, choice §17.48) |
| 14 | `role` on a machine (§3.2, §9.2, choice §17.49) |
| 15 | `hostname` (`source`, and `name` for `machine-name`) on each machine of a release and its review, and the name form of `409 stale-input` of the publication check (§9.2, §3.5, §4.2, choices §17.44, §17.45) |
| 16 | the `hostname` rule of `422 validation-failed` on publication, with a release compiling a machine's name as its hostname where nothing sets one (§9.2, §3.5, compilation §6.1 item 6) |
| 17 | the name form of `409 stale-input` from the `ingest` draft transaction, with `expected` and `actual` as machine names, each a string or `null`, and `formOnly` true for a machine whose import removed the fill's own `HostnameConfig` while its name is unchanged (§4.2, choice §17.45, compilation §2.3 step 2a, §6.1 item 5) |
| 18 | `nodeName` on the `hostname` member of each machine of a release and its review, the `hostnameHeldBy` member of `GET /machines/{id}/position` and the publication comparison reading `nodeName`, together (§9.3, compilation §6.1 item 6, execution and recovery choice §10.39) |
| 19 | `scope` on a fragment, a profile and a draft's fragment and profile entries (the `scope` query on their `DELETE`), the adoption entry and detachment routes of a draft, `GET /fragments/{id}/adoptions`, `GET /profiles/{id}/adoptions` (each item's `via`), `GET /drafts/{id}/impact`, and `scope`, `previous` and `adoptionRevision` on a release's `sources`, the last two `null` for a cluster source and for a fragment a library profile revision pins (§3.1.1, §9.2, choice §17.28) |
| 20 | `POST /identity/token-renewals`, an automation renewing its own token, and the `serviceOnly` member of a `403 forbidden` for a human on it (§10.3.1, choice §17.54) |
| 21 | `POST /discoveries`, `POST /clusters`, `POST /machines`, `POST /machines/{id}/talos-endpoints` and `POST /machines/{id}/names` admit a service holding the `inventory` permission beside `author`, and are no longer human only; a service without the permission is refused `403 forbidden` with the `permission` member (§9.2, §10.3, §10.3.1). No request or response changes |
| 22 | `POST /clusters/{id}/first-keys` and `GET /clusters/{id}/talos-access` admit a service holding `author` and the `first-key` or the `key-replacement` permission, and are no longer human only; a service with neither is refused `403 forbidden` with the new `permissions` member, and a supply by one that lacks the permission the stored key calls for `403 forbidden` with `permission`. A supply over a deleted or destroyed latest key version answers `503 dependency-unavailable`, where it answered `409 conflict` (a service holding `key-replacement` alone is refused `403` there). A problem that says the key may have been stored without its act carries `keyMayBeStored: true` (§3.4, §9.2, §10.3) |
| 23 | `POST /approval-rules`, `POST /approval-rules/{id}/revocations`, `GET /approval-rules` and `GET /approval-rules/{id}`, with the rule states `revoked`, `earlier-epoch`, `expired` and `active` and the end causes `revocation` and `author-role-lost` (§9.2, §10.3.3). No rule approves a plan yet |
| 24 | `POST /plans` approves a plan that fits a standing approval rule in its creating transaction and answers it `approved`, and takes `skipStandingRules`, which creates it `proposed` whatever fits. The approval resource's `approver` is `null` for such an approval, and every approval carries `rule`, `null` or the rule's `id` and `author`; the machine's approval entry of one names `rule` and `author` in place of `principal` and `role`. A plan reads `revoked` when its rule or the rule's author ends (§10.3.3). A commitment or adoption record of one refuses a machine that is not a worker with the cause `not-a-worker`. The web client needs this revision ([client contracts §7](client-contracts.md#7-compatibility-and-versioning)) (§9.2, §10.3.3) |
| 25 | The role ladder (§10.3.4), changed in place within `v1` (choice §17.66). The role values `approver` and `recovery-admin` are gone: `warden` and `admin` replace them, in every role enumeration. Each role includes every role below it, so `GET /identity` answers the effective roles, an act records the lowest role that admits it, and each route lists every role that qualifies. The six ingestion routes that were `author`, and for a person the five inventory routes, the first-key supply and the talos-access read, need `warden`. The name `warden` replaces `approver` in words and in role members, not in the approval's `approver` member or `approvalPolicy` `one-approver`. Both clients need this revision ([client contracts §7](client-contracts.md#7-compatibility-and-versioning)) |
| 26 | Hiding a stored copy (§3.2.1): `POST /import-base-revisions/{id}/hides`; `hidden` on the import base summary, on a plan diff and on a release machine review; the document's `403 forbidden` `rule: copy-hidden` and the route's `409 conflict` `rule: already-hidden`. Both clients need this revision ([client contracts §7](client-contracts.md#7-compatibility-and-versioning)) |
| 27 | Stored grants (§10.6): `POST /grants`, `POST /grants/{id}/revocations`, `GET /grants` and `GET /grants/{id}`, with the grant states `revoked`, `subject-revoked`, `earlier-epoch` and `active` and the `409 conflict` `rule: subject-revoked`; the rule end cause and plan reason `author-grant-revoked`, and `grant` on a rule's `end`. A grant of clusters is refused `422` until revision 32 (§9.2, §10.3.3, §10.6) |
| 28 | `baseRevision` on the `PUT` of a draft's fragment, profile and assignment entries, and the `baseRevision` query on their `DELETE`; a write that takes a base from a published head is refused `409 conflict` `rule: stale-base` unless it names that head's current revision, so a client that sends none can no longer write over a published name (§3.1, choice §17.78). Both clients need this revision ([client contracts §7](client-contracts.md#7-compatibility-and-versioning)) |
| 29 | A discovered member's own address (§3.3, §9.2): `addressUncertain` and `addresses` on each member of the `POST /discoveries` answer, so that a person chooses the address of a member whose own address the walk cannot tell from one the control-plane members share. Both clients need this revision ([client contracts §7](client-contracts.md#7-compatibility-and-versioning)) |
| 30 | `adoptedRevision` on the `PUT` of a draft's adoption entry and of a shared (library) fragment or profile entry, and the `adoptedRevision` query on the `DELETE` of an adoption and the `POST` of a detachment; a write that takes the cluster's adoption counter as a base is refused `409 conflict` `rule: stale-base` `scope: adoption` unless it names the revision that adoption holds now, so a client that sends none can no longer write over an adoption another publication moved (§3.1.1, choice §17.78). Both clients need this revision ([client contracts §7](client-contracts.md#7-compatibility-and-versioning)) |
| 31 | `number` on a fragment revision, a profile revision and an assignment revision, in the lists `GET /fragments/{id}/revisions`, `GET /profiles/{id}/revisions` and `GET /assignments/{id}/revisions` and in `GET /fragment-revisions/{id}`, `GET /profile-revisions/{id}` and `GET /assignment-revisions/{id}`: the revision's number in its series, from 1, in the order the revisions committed, never changing and never reused (§3.1). No other body carried it at that revision, and a list kept its identifier order (revision 33 changes both) |
| 32 | A role on named clusters (§10.6): `POST /grants` accepts `clusters`, so a grant's `installation` is `false` and its `clusters` the named list; `GET /identity` answers `clusterRoles`, the roles held on each cluster beyond the installation-wide `roles`. The server's configuration takes a scope on each group of `auth.roles` (§10.1): the old list of group names is refused at start. The clients read `roles` as before and do not need this revision ([client contracts §7](client-contracts.md#7-compatibility-and-versioning)) |
| 33 | The number of a revision where a body names the revision by its identifier (§3.1): `revisionNumber` on a fragment, profile and assignment head, `number` on a release's source and on a draft's source entry (so also in the answer of a draft write and of a detachment's `copy`), each `null` with its `revision`; and the revisions of a head in the order of their numbers, oldest first, a cursor still the identifier of the last revision listed (a cursor that names a revision outside the head's series starts the list from its first revision, and shows nothing of that revision). An adoption row, an impact row and a profile's pins carry none: a client reads those revisions |
| 34 | The equivalence check, `POST /releases/{id}/machines/{m}/equivalence-checks` (§3.2.3): a `POST` that only reads. No other request or response changes. The clients' minimum is now above it (revision 43, the start of an apply), so neither client checks this revision on its own |
| 35 | Deleting a cluster (§3.6): `GET /clusters/{id}/deletion`, what it would delete, leave and refuse, and `POST /clusters/{id}/deletions`, both for an `admin` who is a person. A client of an earlier revision is unaffected |
| 36 | Reading past deletions (§3.6): `GET /cluster-deletions` and `GET /cluster-deletions/{id}`, the records `POST /clusters/{id}/deletions` wrote, for a `viewer` installation-wide. A client of an earlier revision is unaffected |
| 37 | Thinning an import base (§3.2.2): `PUT /drafts/{id}/import-bases/{machine}`, for a `warden` who is a person; `parent` on `GET /import-base-revisions/{id}`; `pendingConvergence` also true for a thinned `Desired` import base; `POST /plans` refuses `adopt` for a thinned one. A client of an earlier revision is unaffected |
| 38 | `withheldReason` on a withheld plan diff (§3.2.1, §9.3): `hidden`, `no-redacted-form`, `pending-convergence` or `unpairable`, left out for a shown diff and for a plan stored earlier (a plan stored earlier still reads `hidden` where a hide withholds it from the reader). A client of an earlier revision is unaffected |
| 39 | Proposing shared fragments (§3.2.4): `GET /clusters/{id}/proposals`, for an `author` who is a person, and `POST /drafts/{id}/proposal-acceptances`, for a `warden` who is a person. A client of an earlier revision is unaffected |
| 40 | Handing out an admin talosconfig (§3.4): `POST /clusters/{id}/talosconfigs`, for a `warden` who is a person; the deployment setting `handouts.maxLifetime`. A client of an earlier revision is unaffected |
| 41 | A first key keeps the cluster's whole Talos secrets set (§3.4): the answer of `POST /clusters/{id}/first-keys` and that of `GET /clusters/{id}/talos-access` gain `secretsMissing`, and a deletion's `leftInProvider` gains the set's path (§3.6). A client of an earlier revision is unaffected |
| 42 | Handing out an admin kubeconfig (§3.4): `POST /clusters/{id}/kubeconfigs`, for a `warden` who is a person; `503 talos-access-unavailable` gains the cause `no-kubernetes-ca`. A client of an earlier revision is unaffected |
| 43 | A person's approval of an `apply-config` plan no longer sends it: the plan waits until a `warden` starts its apply (`POST /plans/{id}/apply-starts`, T5j, §5). A plan gains `applyStart` and `awaitsApplyStart`, a position's plan `awaitsApplyStart`, the position step `awaiting-apply`, and the timeline the entry kind `apply-start`. A client of an earlier revision can still approve, and its plan then waits. A plan cancellation takes `onlyUnapproved` (§9.3), which both clients send when they cancel plans of their own that nobody wants. |
| 44 | Approving the plans of several clusters in one act (§8.1, T5k, choice §17.84): `POST /approvals`, for a `warden` who is a person, holding the role on the cluster of each plan it names. The act records one approval per plan and answers none where one plan cannot be approved. A client of an earlier revision is unaffected. Both clients need this revision ([client contracts §7](client-contracts.md#7-compatibility-and-versioning)) |
| 45 | A start may carry a window (§8.1, T5j, choice §17.85): `POST /plans/{id}/apply-starts` takes `window` with `from` and `until`; the controller commits the plan only inside it. A start's answer gains `window`, a plan's `applyStart` gains `window` (with its `state`: `before`, `open` or `closed`), a position's plan gains `applyWindow`, and the position gains the steps `awaiting-window` and `window-closed`. A client of an earlier revision is unaffected, and an earlier server refuses a start that names a window (an unknown member), so a window is never silently dropped: no client minimum moves |
| 46 | A standing rule may carry a daily window (§10.3.3 "A rule's window", choice §17.86): `POST /approval-rules` takes `window` with `from`, `until` and `timeZone`, and only for an `apply-config` rule; the controller commits a plan the rule approved only inside it. A rule gains `window` (`null` for none), a plan gains `applyWindow` (null unless a windowed rule approved it and it reads `approved`), and a position's plan `applyWindow` gives that window too, with the same steps `awaiting-window` and `window-closed`. A client of an earlier revision is unaffected, and an earlier server refuses a rule that names a window (an unknown member), so a window is never silently dropped: no client minimum moves |
| 47 | The Talos version of a shared fragment (§3.1.1, ginsys/bronzeward#1543): a library fragment revision carries `contract`; `PUT /drafts/{id}/fragments/{name}` with `scope: library` takes `contract`, required with the name's first revision and refused for a cluster's own fragment; a fragment head and a fragment revision answer `contract` (`null` for a cluster's own). A client that sends no `contract` is refused only when it writes a new shared name, and an earlier server refuses `contract` as an unknown member, so a contract is never silently dropped: no client minimum moves; every read member is additive |
| 48 | The document kinds a cluster's machines set (§3.2.5): `GET /clusters/{id}/document-kinds`, for any role on the cluster, answers `kinds` and `legacy` from what each machine's newest import base recorded when it was written (a new `document_kinds` column, written by the import and by thinning), names only. A client of an earlier revision is unaffected, and a client that reads it first reads `apiRevision`: an earlier server answers `404` for the route. No client minimum moves |
| 49 | A release equal in content to the `Applied` one (§9.3, choice §17.87): a machine's `pendingConvergence` is `false` where its `Desired` release's artifact differs in bytes from the `Applied` one and publication recorded that it equals it in content, and the machine gains `contentEqual`, `true` for exactly that case. A client of an earlier revision reads such a machine as not pending and does not read `contentEqual`; no client minimum moves |
| 50 | Choosing the identity to revoke (§9.2, choice §17.88, [ginsys/bronzeward#1397](https://github.com/ginsys/bronzeward/issues/1397)): `GET /identities`, every identity Bronzeward has a row for, paged, for an `admin` who is a person. A client of an earlier revision is unaffected; the web client asks it only of a server that serves it, so no client minimum moves |
| 51 | A token that lives too long says so (client contracts §9.6, [ginsys/bronzeward#1652](https://github.com/ginsys/bronzeward/issues/1652)): the `401 unauthenticated` of a token that passed the signature, issuer, audience and time checks and whose lifetime is over the maximum gains `maxTokenLifetimeSeconds`, that maximum, also for a caller with no role. A client of an earlier revision ignores the member; no client minimum moves |
| 52 | A published split is kept (§3.2, §3.2.2, choice §17.89, [ginsys/bronzeward#1687](https://github.com/ginsys/bronzeward/issues/1687)): it counts for later publications before it is applied. No route changes; the clients say so only of a server at this revision. A client of an earlier revision is unaffected, and no client minimum moves |
| 53 | Where the server's release after a restore stands (§9.2, execution and recovery §7.7, [ginsys/bronzeward#1716](https://github.com/ginsys/bronzeward/issues/1716)): `GET /recovery` gains `automatic` on the answer and on each scope in recovery mode, and `exit.automatic`. A client of an earlier revision ignores the members, and a client of this one says nothing of them where they are absent; no client minimum moves |
| 54 | What one machine gets, setting by setting (§3.1.2, [ginsys/bronzeward#1730](https://github.com/ginsys/bronzeward/issues/1730)): `GET /clusters/{id}/configuration?machine=`, for any role on the cluster. A client of an earlier revision is unaffected, and a client that reads it first reads `apiRevision`: an earlier server answers `404` for the route. No client minimum moves |
| 55 | Changes that wait, the first part (§3.7, [ginsys/bronzeward#1731](https://github.com/ginsys/bronzeward/issues/1731)): `GET` and `POST /clusters/{id}/changes` and `DELETE /clusters/{id}/changes/{change}`, and an act of one gains `change`. A client of an earlier revision is unaffected, and no client minimum moves |
| 56 | What stands at one place of a cluster (§3.1.2, [ginsys/bronzeward#1730](https://github.com/ginsys/bronzeward/issues/1730)): `GET /clusters/{id}/configuration` takes `place` in the stead of `machine`. A server of revision 54 or 55 answers `400 invalid-request` for it. A client of an earlier revision is unaffected, and no client minimum moves |
| 57 | Saving a library fragment with no draft (§3.1.3, [ginsys/bronzeward#1732](https://github.com/ginsys/bronzeward/issues/1732)): `PUT` and `DELETE /library/fragments/{name}`. A client of an earlier revision is unaffected, and a client that uses them first reads `apiRevision`: an earlier server answers `404`. No client minimum moves |
| 58 | Changes that wait, "Use the wider value" and "Leave it out here" (§3.7, [ginsys/bronzeward#1731](https://github.com/ginsys/bronzeward/issues/1731)): `POST /clusters/{id}/changes` takes the acts `unset` and `leave-out`, which an earlier server answers `422` `rule: not-built`. A `set` whose value holds a YAML alias or nests more than 64 deep, taken since revision 55, is now refused `422` `rule: not-a-setting`, and so is a change whose `pointer` has more than 64 steps, taken by revisions 55 to 57, `422` `rule: too-long`; a client of an earlier revision is otherwise unaffected, and no client minimum moves |
| 59 | Saving a library profile with no draft (§3.1.3, [ginsys/bronzeward#1732](https://github.com/ginsys/bronzeward/issues/1732)): `PUT` and `DELETE /library/profiles/{name}`. A client of an earlier revision is unaffected, and a client that uses them first reads `apiRevision`: an earlier server answers `404`. No client minimum moves |
| 60 | Bounds on a stored text (compilation §2.3 step 2, §3.1.2, [ginsys/bronzeward#1767](https://github.com/ginsys/bronzeward/issues/1767)): the rules `text-too-large` and `text-too-deep`. A text with an alias that writes out to more than 512 KiB, or one that nests more than 128 deep, is refused where it is taken, and where it is already stored the reads and writes of §3.1.2 say so instead of writing it out; no client minimum moves |
| 61 | A fragment saved together with its profiles, and who holds it (§3.1.3, [ginsys/bronzeward#1732](https://github.com/ginsys/bronzeward/issues/1732)): the optional `profiles` body member of `PUT /library/fragments/{name}`, the answer's `profiles`, and `heldBy` on a shared fragment's item and on that answer. A client of an earlier revision is unaffected, and a client that sends `profiles` first reads `apiRevision`. No client minimum moves |
| 62 | Changes that wait, the comparison of one machine (§3.7, [ginsys/bronzeward#1731](https://github.com/ginsys/bronzeward/issues/1731)): `GET /clusters/{id}/changes/comparison?machine=`, for any role on the cluster. A client of an earlier revision is unaffected, and a client that reads it first reads `apiRevision`: an earlier server answers `404` for the route. No client minimum moves |
| 63 | A bound on what stands before the entries of a text (compilation §2.3 step 2, [ginsys/bronzeward#1774](https://github.com/ginsys/bronzeward/issues/1774)): a text in which the paths of the keys and list items, with the indentation of the further lines, come to more than 4 MiB, with aliases or without, is refused `text-too-large`, and so is a value of a change that is over the bound (§3.7); where it is already stored the reads and writes of §3.1.2 say so; no client minimum moves |
| 64 | The address of a network card as one change (§3.7, [ginsys/bronzeward#1731](https://github.com/ginsys/bronzeward/issues/1731)): `POST /clusters/{id}/changes` takes `card`, `addresses`, `gateways` and `dhcp` at one machine, with the rules `card-one-machine`, `network-address`, `broadcast-address`, `loopback-address`, `gateway-without-address` and `gateway-twice`; the list gives the three for a card's row to a caller who may read them, and the comparison compares it. A client of an earlier revision is unaffected: it sends no `card`, and reads a card's row as one without a value. No client minimum moves |
| 65 | Attach and detach of a fragment as a change that waits (§3.7, [ginsys/bronzeward#1731](https://github.com/ginsys/bronzeward/issues/1731)): `POST /clusters/{id}/changes` takes `fragment` and, with `attach`, `revision`, with the refusals `revision-not-current` and `comes-with-profile`; a row of the list and the answer to a write carry `itemName` and, for `attach`, `itemRevisionNumber`, and the comparison compares it. A client of an earlier revision is unaffected: it writes no such row, and reads one as a change with no value. No client minimum moves |
| 66 | Warnings of the comparison (§3.7, [ginsys/bronzeward#1731](https://github.com/ginsys/bronzeward/issues/1731)): `GET /clusters/{id}/changes/comparison` answers `warnings` where it compares, to a caller who reads the machine's own settings. A client of an earlier revision ignores the member. No client minimum moves |
| 67 | The network cards of a machine (§3.1.2, [ginsys/bronzeward#1731](https://github.com/ginsys/bronzeward/issues/1731)): `GET /clusters/{id}/configuration?machine=&cards=true` adds `cards` and `otherCards`, and a card typed after a waiting `attach` that brings a reference for it is refused `secret-not-here`. A client reads `apiRevision` before it asks: an earlier server answers `400` for the parameter. No client minimum moves |
| 68 | The warning of the comparison that a machine loses its address (§3.7, [ginsys/bronzeward#1731](https://github.com/ginsys/bronzeward/issues/1731)): `warnings` can hold the kind `no-address`. A client shows the `message` and needs no rule for a kind that it does not know. No client minimum moves |
| 69 | Attach and detach of a profile as a change that waits (§3.7, [ginsys/bronzeward#1731](https://github.com/ginsys/bronzeward/issues/1731)): `POST /clusters/{id}/changes` takes `profile`, which an earlier server answers `422` `rule: not-built`, and `revision-not-current` also refuses a profile of the cluster's own whose pins of its own fragments are not what those hold. The comparison compares such a row. A client of an earlier revision writes no such row, and lists one as it lists a fragment's. No client minimum moves |
| 70 | The versions of a cluster, the first read (§3.8, [ginsys/bronzeward#1733](https://github.com/ginsys/bronzeward/issues/1733)): `GET /clusters/{id}/versions`, for any role on the cluster, and a machine gains `shouldRunVersion`, `runsVersion` and `runsAsImported`. A client of an earlier revision is unaffected. No client minimum moves |
| 71 | The profiles that stand at a machine or a place (§3.1.2, [ginsys/bronzeward#1731](https://github.com/ginsys/bronzeward/issues/1731)): `GET /clusters/{id}/configuration` answers `profiles`. A client of an earlier revision is unaffected. A server of an earlier revision answers without the member. No client minimum moves |
| 72 | The versions of a cluster, one of them (§3.8, [ginsys/bronzeward#1733](https://github.com/ginsys/bronzeward/issues/1733)): `GET /clusters/{id}/versions/{release}`, for any role on the cluster, with each machine's own text only for a person who may read it. An earlier server answers `404`. No client minimum moves |
| 73 | What a write of a card saw (§3.7, [ginsys/bronzeward#1731](https://github.com/ginsys/bronzeward/issues/1731)): `POST /clusters/{id}/changes` takes `was` with `card`, and refuses `409` `rule: stale-base` where no row of the card waits and the card has something else by now; an earlier server answers `400` for the member, so a client reads `apiRevision` before it sends it. A card of the card list (§3.1.2) has `addressNote` where the write refuses one address more. No client minimum moves |
| 74 | The Talos version a machine runs (§9.3, [ginsys/bronzeward#1212](https://github.com/ginsys/bronzeward/issues/1212)): a machine gains `runningTalos`. A client of an earlier revision is unaffected. A server of an earlier revision answers without the member. No client minimum moves |
| 75 | What is attached by itself at a machine or a place (§3.1.2, [ginsys/bronzeward#1731](https://github.com/ginsys/bronzeward/issues/1731)): `GET /clusters/{id}/configuration` answers `attached`. A client of an earlier revision is unaffected. A server of an earlier revision answers without the member. No client minimum moves |
| 76 | The machines that leave a Kubernetes image to the default of their Talos (§3.2.6, [ginsys/bronzeward#1212](https://github.com/ginsys/bronzeward/issues/1212)): `GET /clusters/{id}/unnamed-images`, for any role on the cluster. A client of an earlier revision is unaffected, and a client that reads it first reads `apiRevision`: an earlier server answers `404` for the route. No client minimum moves |

### 9.2 Resources and routes

"Any role" means any authenticated principal holding at least one role: every
grant confers read (design §13.7 item 2). The one exception is `GET /identity`,
the caller's own identity, served to any authenticated credential, one that
holds no role included (§10.3). A read of one resource, or of a list under it
(its revisions, observations, timeline or events), needs that role on the
resource's cluster (§10.6 "Reads and lists"); a role held installation-wide
holds on every cluster, so for it the rule changes nothing. `GET /server`,
`GET /principals` and the shared fragment and profile library, their heads and
revisions, are read with a role on any cluster. A list holds only the rows of the
clusters its reader may read, a shared head included, each page filled from
them, and a filter that names a cluster or a machine the reader may not read
gives an empty page; the adoption reads and a draft's impact leave out each other
cluster the reader may not read. `GET /acts`, `GET /recovery`, the dependency
reads and the grant reads need `viewer` installation-wide. A route marked *EaR* has its
semantics in execution and recovery; this contract fixes its route, role,
idempotency and conflict behavior. A Roles cell names the route's floor, the
lowest role it admits; every role above it on the ladder qualifies too
(§10.3.4).

A route may also name one permission (§10.3.1) in its Roles cell, as "`warden`;
a service `author` and the *inventory* permission". A human with `warden` needs
no permission; a service, which never holds `warden`, needs `author` or a role
above it and the permission.
The five inventory routes name the *inventory* permission (API revision 21), and
the first-key supply and the talos-access read name the two key permissions,
*first-key* and *key-replacement*, of which a service needs one (API revision
22).

| Route | Result | Roles |
| --- | --- | --- |
| `GET /clusters`, `/clusters/{id}`, `/machines`, `/machines/{id}`, `/machines/{id}/observations`, `/machines/{id}/timeline` | 200 | any role |
| `GET /machines/{id}/position` (where one machine stands in import, publish, plan, approve and apply, read in one snapshot; no query, no ETag, not paged; API revision 6, §9.3) | 200 | any role |
| `GET /clusters/{id}/versions` (the cluster's versions, paged, newest first, §3.8; no text; API revision 70) | 200, `Cache-Control: no-store`; `404 not-found` for no such cluster | any role |
| `GET /clusters/{id}/versions/{release}` (one version: its places and machines, §3.8; a machine's own text only for a person who may read it; API revision 72) | 200, `Cache-Control: no-store`; `404 not-found` for no such cluster or no such version of it; `400 invalid-request` for a query | any role |
| `GET /clusters/{id}/changes` (the changes that wait, paged, oldest first, §3.7; API revision 55); a value only for a caller who may read it | 200, `Cache-Control: no-store`; `404 not-found` for no such cluster | any role |
| `GET /clusters/{id}/changes/comparison?machine=…` (the stored cluster against the cluster with the changes that wait, for one machine, §3.7; no ETag; API revision 62); a value only for a caller who may read it | 200, `Cache-Control: no-store`; `404 not-found` for no such machine in the cluster | any role |
| `POST /clusters/{id}/changes` (writes a change, §3.7; keyed, §7.1; API revision 55, `unset` and `leave-out` 58, `attach` and `detach` of a fragment 65) | 201 for a new row, 200 for a replaced one; the refusals of §3.7 | `author` |
| `DELETE /clusters/{id}/changes/{change}?baseRevision=n` (Undo, §3.7; API revision 55) | 204; `404 not-found`; `409 conflict` `rule: stale-base` | `author` |
| `GET /fragments[/{id}]`, `/fragments/{id}/revisions`, `/fragment-revisions/{id}`; the same for profiles and assignments. A fragment or profile body carries `scope`, `cluster` for a cluster scope and `null` for the library (API revision 19); a library revision answers `cluster: null` too, and a release's library source answers `headRevision: null`. Each revision body carries its `number` (API revision 31, §3.1); each head body carries `revisionNumber`, the number of its `revision` (API revision 33), and a head's revisions come in the order of their numbers. A fragment revision body carries `contract`, and a fragment head body the `contract` of its `revision` (API revision 47, §3.1.1): the Talos contract a library fragment is made for, `null` for a cluster's own fragment and for a removed head | 200 | any role |
| `GET /fragments/{id}/adoptions`, `GET /profiles/{id}/adoptions` (the clusters whose adoption of a library name holds a revision, §3.1.1, so a removed adoption is not listed; API revision 19; `behind=true` keeps those whose revision is not the head's, every one once the head is removed, and any other value of `behind` is `400 invalid-request`; paged like the list reads, in the order of cluster, `via` and revision): `items`, each `cluster`, `revision` (adopted), `adoptionRevision` (the counter), `behind`, `release` (the release that set the adoption at that counter, not a later one that holds it unchanged; `null` before one is published), `via` (`null`, or for a fragment a library profile revision pins, that profile's name: the cluster has no adoption of the fragment at that revision, and one it holds at another is an item of its own, `revision` is the pinned one, `adoptionRevision` and `release` are `null`, `behind` compares the pin with the head), `machines` (the machines of that cluster with an import base, choice §17.33, whose composition holds the item's revision, through the `via` profile where it is set; the composition is read from the cluster's current assignment and profile heads, and a machine published and not yet adopted or applied has no import base there, §3.2). `404 not-found` for a cluster-scope source | 200 | any role |
| `GET /drafts/{id}/impact` (what the draft changes and reaches, before publication, §3.1.1; no ETag; API revision 19): `items`, one per fragment or profile entry of the draft, in the order of kind, name and scope, each `kind`, `name`, `scope`, `machines` (those the draft's publication would cover whose composition includes the name at that scope before or after the draft, each `machine`, `reason`, `assignment`, `profile` or `adoption`, and `change`, `gains`, `loses` or `keeps`, §3.1.1) and `otherClusters` (empty for a cluster-scope item; each other cluster that has adopted the name, or pins the fragment through an adopted library profile, with its `revision`, `via` as in the adoptions read, and `unchanged: true`). It reads sources only and renders nothing. `404 not-found` for no such draft; `409 conflict` for a draft that is not open | 200 | any role |
| `GET /drafts[/{id}]`, `/ingestions[/{id}]`, `/releases[/{id}]`, `/releases/{id}/machines/{m}/review` (a hidden base empties a machine review for most callers, `hidden: true`, §3.2.1) | 200 | any role |
| `POST /releases/{id}/machines/{m}/equivalence-checks` (whether the release composes the same configuration as the machine's `Applied` one, §3.2.3; API revision 34). A `POST` that only reads: no body, query, `Idempotency-Key` or `Bronzeward-Expected-Epoch`, and nothing is written | 200, `Cache-Control: no-store`, `release`, `machine`, `applied`, `verdict`, `reason`, `differences` | any role, human only; where the machine has an `Applied`, each import base's document read too |
| `GET /plans[/{id}]`, `/approvals/{id}`, `/operations[/{id}]`, `/operations/{id}/events`, `/acts`, `/recovery` (a hidden base withholds a plan's diff from most callers, on `POST /plans` too, §3.2.1) | 200 | any role |
| `GET /approval-rules[/{id}]` (the standing approval rules, §10.3.3; API revision 23; the list takes the filters `cluster` and `state`, is paged and is in identifier order): each rule's `id`, `cluster`, `operation`, `content`, `allWorkers`, `machines` (`null` for every worker), `window` (`null` for none, else `from`, `until` and `timeZone`; API revision 46), `expiresAt`, `reason`, `author`, `role`, `epoch`, `at`, `act`, `state` and `end`, `null` or the recorded end's `cause`, `at`, `revokedBy`, `role`, `reason`, `act` and `grant` (API revision 27), `revokedBy`, `role`, `reason` and `act` `null` for `author-role-lost` and for `author-grant-revoked`, and `grant` the revoked grant for the latter, `null` otherwise; no ETag. `404 not-found` for no such rule | 200 | any role |
| `GET /grants[/{id}]` (the stored grants, §10.6; API revision 27; the list takes the filters `principal` and `state`, is paged and is in identifier order): each grant as §10.6 "The grant resource" states it; no ETag. `404 not-found` for no such grant | 200 | `viewer`, installation-wide (§10.6) |
| `GET /cluster-deletions[/{id}]` (the records of past cluster deletions, §3.6; API revision 36; the list is paged and is in recording order; no query but `limit` and `cursor`, no ETag): each as `POST /clusters/{id}/deletions` answered it. `404 not-found` for no such record | 200 | `viewer`, installation-wide (§10.6) |
| `GET /dependencies[/{id}[/releases\|/alerts]]`, `/dependency-alerts` ([dependency monitor §7.2](dependency-monitor.md#72-read-routes)) | 200 | any role |
| `GET /identity` (the caller's own identity; no query, no ETag): `kind` (`human` or `service`); `issuer` and `subject` for a human, `service`, the service identity's name, for automation, each `null` for the other kind; `principal`, its identifier, `null` for a human with no row yet, which the read does not create (§10); `roles`, its effective roles (§10.3.4) held installation-wide, in ladder order from `viewer`, `[]` for none; `clusterRoles`, one `{cluster, roles}` for each cluster, in identifier order, where the caller holds a role that `roles` lacks, with its effective roles there, `[]` for none and for a service (API revision 32, §10.6); `expiresAt`, the token's `exp` or the automation token's expiry; `epoch`, the epoch the read held, as its `Bronzeward-Epoch`. Nothing else of the credential, its token ID and claims included | 200 | any authenticated credential, roles or none (§10.3) |
| `GET /principals?id=…` (what principal identifiers name, for display; no ETag): `items`, one entry per distinct identifier given, in the order first given: `id`; `kind`, `human`, `service` or `unknown`, the last for an identifier no row holds; `issuer`, `subject` and `display`, its display name, `null` when it has none (§10), for a human, `service`, the service identity's name, for a service, each `null` otherwise. Nothing else of the row, its revocation and responsible human included; the read records no act **(choice §17.40)** | 200 | any role |
| `GET /identities` (every identity a principal row holds, for choosing the one to revoke; paged (§9.1), in identifier order; no query but `limit` and `cursor`, no ETag; API revision 50): `items`, each `id`; `kind`, `human` or `service`; `issuer`, `subject` and `display` for a human, `display` `null` when it has none (§10); `service`, the service identity's name, and `responsible`, the identifier of its responsible human, for a service; each `null` for the other kind; and `revoked`, the row's flag. A revoked identity is listed. `revoked: false` does not say that the identity is admitted: `deniedSubjects` can refuse it (§10.4). A subject with no row is not listed (§10: a row is created by the subject's first admitted mutating request, by a grant naming the subject, by the token tool or the first-admin command, or by an identity revocation). The read records no act **(choice §17.88)** | 200, `Cache-Control: no-store` | `admin`, human only |
| `GET /server` (the version, API revision, features and start mode of the process that answered, and the read-only settings a client shows) | 200 | any role |
| `POST /clusters/{id}/first-keys` (supply or replace a cluster's first key, §3.4); synchronous, no operation | 200 with `cluster`, `kind`, `caKeyVersion` (`version` and `createdTime`), `replaced`, `secretsMissing`; an act (§10.5); `409 conflict` when the stored key changed while the supply ran, `503 dependency-unavailable` where the latest stored version is deleted or destroyed (`403` there for a service holding `key-replacement` alone, §3.4) | `warden`; a service `author` and the *first-key* or the *key-replacement* permission (§10.3.1; API revision 22): `first-key` where no key is stored, `key-replacement` where one is (§3.4) |
| `POST /clusters/{id}/talosconfigs` (hand out an admin talosconfig, §3.4; API revision 40; body `{}` or `lifetimeSeconds`); synchronous, no operation. `404 not-found` for no such cluster; `422 validation-failed` with `rule` and `maximumSeconds` for a lifetime that is not met; `503 talos-access-unavailable` with `cause` where no usable key is stored. The idempotency record keeps a `409 conflict` "handed out; shown once", which a repeat of the request answers, and never the file | 201 with `talosconfig`, `cluster`, `context`, `endpoints`, `notAfter`, `serial`, `act`, `epoch`; an act (§10.5) | `warden`, human only |
| `POST /clusters/{id}/kubeconfigs` (hand out an admin kubeconfig, §3.4; API revision 42; body `{}` or `lifetimeSeconds`); synchronous, no operation. The refusals and the idempotency record are those of the talosconfig route above, with the cause `no-kubernetes-ca` where the latest first key holds no Kubernetes CA | 201 with `kubeconfig`, `cluster`, `context`, `server`, `notAfter`, `serial`, `act`, `epoch`; an act (§10.5) | `warden`, human only |
| `GET /clusters/{id}/talos-access` (whether Bronzeward holds the cluster's Talos CA key, §3.3 "Presence"; no query, no ETag; API revision 12): `present`, and `version` and `createdTime` when present, `reason` when not; `secretsMissing` where a first-key act names a set (API revision 41); never a key, a path or a policy | 200, `Cache-Control: no-store`; `404 not-found` for no such cluster | `warden`; a service `author` and the *first-key* or the *key-replacement* permission (§10.3.1; API revision 22) |
| `GET /clusters/{id}/document-kinds` (the document kinds the cluster's machines already set, from what each machine's newest import base recorded, §3.2.5; no query, no ETag; API revision 48): `kinds`, the sorted kind names, and `legacy`, whether a document is the legacy configuration (no kind, and `machine`, `cluster`, `debug` or `persist`); names only, never document text, and it reads no stored copy | 200, `Cache-Control: no-store`; `404 not-found` for no such cluster | `viewer` on the cluster |
| `GET /clusters/{id}/unnamed-images` (the machines that leave a Kubernetes image to the default of their Talos, and those whose configuration cannot be read, §3.2.6; no query, no ETag; API revision 76): `unnamed`, each with `id`, `name` and the `images` left unnamed, and `unreadable`, each with `id` and `name`; machines and component names only, never an image or document text | 200, `Cache-Control: no-store`; `404 not-found` for no such cluster | `viewer` on the cluster |
| `GET /clusters/{id}/configuration?machine=…` (what one machine gets, setting by setting, and from where, §3.1.2; no ETag; API revision 54), or `?place=` with `all`, `controlplane` or `worker` (what stands at a place, API revision 56); exactly one of the two, and with `machine` also `cards=true` (the network cards, API revision 67): the members of §3.1.2. A caller who may not read the machine's own text is answered without its values | 200, `Cache-Control: no-store` | any role |
| `POST /ingestions` (import or drift adoption of a machine's configuration), with `If-Match` carrying the named draft's ETag, which the operation binds | 202, `ingest`, created `running` with its staging claim (§5.1) | `warden`, human only (§10.3) |
| `GET /ingestions/{id}/review` (the staged change of a paused ingestion, compilation §3.6) | 200, `Cache-Control: no-store` | `warden`, human only (§10.3) |
| `GET /import-base-revisions/{id}` (the summary of an import base revision, §3.2; no query, no ETag): `id`; `machine`; `author`, the principal that wrote it; `createdAt`; `documentBytes`, the size of its sanitized document; `references`, how many reference rows it holds; `embedded`, how many embedded entries it holds; `parent` (API revision 37, §3.2.2), `null` for a revision an ingestion wrote, the identifier of the revision it was thinned from, and left out for a caller who may not read that revision's document. No document text, no digest, no reference name and no generation path **(choice §17.38)**; the read records no act. `hidden`: `null`, or `by` and `at`, with `reason` for a permitted reader alone (§3.2.1; API revision 26) | 200, `Cache-Control: no-store` | `author`, human only (§10.3) |
| `GET /import-base-revisions/{id}/document` (the sanitized document of an import base revision, §3.2; no query, no ETag; API revision 7): `id`; `machine`; `document`, the stored text. Nothing else: no declarations, digest, baseline or generation path. Where the claim recorded the source `machine` (an import read from a node, a drift adoption included), any `author` reads it, with or without a review and whoever started or continued it: the author role may read a node's configuration. Where the source is `document` (a file a person provided), the caller must be the revision's `author` and must have continued the import after an operator review, so a second `author`, an import made without review and one continued by another author read nothing; a claim with no recorded source reads nothing for anyone (the check fails closed). The document can still hold a value no one has marked. The read records no act and the server stores and logs nothing of the answer **(choice §17.41)**. Once the revision is hidden, a caller who passes these checks must also be a permitted reader, else `403 forbidden` with `rule: copy-hidden`, and the text is not selected (§3.2.1; API revision 26) | 200, `Cache-Control: no-store`, also on every refusal; `403 forbidden` with `rule: not-the-importer` for another author of a file import or of a claim with no recorded source, whatever the review state; `409 conflict` with `rule: import-not-reviewed` for the importer when the record does not show a file import they continued themselves; `404 not-found` | `author`, human only (§10.3) |
| `POST /import-base-revisions/{id}/hides` (§3.2.1; body `reason`, 1 to 1,024 bytes, not blank; no `If-Match`; API revision 26): `revision`, `reason`, `principal`, `principalKind`, `role`, `act`, `epoch`, `at`. It reads no document. Accepted in recovery mode after entry | 201; `400 invalid-request`; `403 forbidden`; `404 not-found`; `409 conflict` with `rule: already-hidden` | `warden`, human only |
| `POST /ingestions/{id}/marks`, `/continuations`, `/takeovers` (a further mark on a paused ingestion and its continuation into the draft transaction, compilation §3.6; compilation's explicit operator recovery request, §3.4 there) | 202, the ingestion's `ingest` operation; a mark's also the owner generation it took (§9.3) | `warden`, human only (§10.3) |
| `POST /ingestions/{id}/abandonments` (an operator's abandonment, compilation §3.2, a paused ingestion's included), which fails the ingestion's `ingest` operation (§8.2) | 200 | `warden`, human only (§10.3) |
| `POST /clusters`, `POST /machines` (inventory for an existing cluster; a machine with its Talos endpoint, §3.3, and its `platform`, §3, and an optional `name`, §3.5) | 201 | `warden`; a service `author` and the *inventory* permission (§10.3.1; API revision 21) |
| `POST /machines/{id}/talos-endpoints` (replace a machine's Talos endpoint, §3.3) | 201 | `warden`; a service `author` and the *inventory* permission (§10.3.1; API revision 21) |
| `POST /machines/{id}/names` (replace a machine's name, §3.5; API revision 10) | 201 | `warden`; a service `author` and the *inventory* permission (§10.3.1; API revision 21) |
| `POST /discoveries` (find a cluster's identity and members from a first key, as `bronzewardctl cluster discover` does from a talosconfig; API revision 11). The body is a first key's (§3.4): `kind`, `document`, `endpoint`, where `endpoint` is an IP literal or a DNS name with an optional port: the server resolves a name once, under the call's deadline, and the key read, the signing and the first reads of the cluster (identity, version and member list) all go to that address, the walk then dialling each member at an address the member list gives; the node's certificate is checked against the name for those first connections, and a typed address against itself (§3.3, **choice §17.46**); the document is never stored, logged or returned, and there is no Talos context member, because a talosconfig is read at its current context. The server extracts the CA key, signs an `os:reader` certificate valid for the deadline below plus the two seconds of the signer's rounding slack (never above `talos.maxCertLifetime` less two seconds: a deployment whose maximum is shorter answers `503 dependency-unavailable`), reads the cluster with it, and drops the key, the certificate and the document with the request. It reads and writes no provider path, so it works with no signer identity configured. **It records no act, no idempotency record and no first-key row, and has no replay**: it is one of the two `POST`s that only read (the other is the equivalence check, §3.2.3), so it takes no `Idempotency-Key`, no `Bronzeward-Expected-Epoch` and no query (a query is `400 invalid-request`), because a stored act or record would keep what the route promises not to and would replay a stale member list. The server's request log line (request identifier, method, path, principal, outcome, member count) is the only trace of a call and holds no key, document, endpoint or member address. **Bounds:** the whole call has a deadline of 60 s from the start of its handler, so reading the request body and, for a talosconfig, reading its endpoint for the key are inside it, and a cluster that lists more than 128 members is refused before any member is dialled; the server already dials the endpoints a `warden` supplies (§3.4, ingestion), a service holding the inventory permission included (API revision 21), and the owner decided on 25 November 2026 that the addresses it dials stay unrestricted until a second author or a hosted setup exists ([ginsys/bronzeward#1009](https://github.com/ginsys/bronzeward/issues/1009)) | 200, `Cache-Control: no-store`, `clusterId`, `version`, `contract`, `supported`, `endpoint` (the address dialled), `kubernetesEndpoint` (the cluster's own control-plane endpoint: `https://` and the first entry of each control-plane member's `KubePrismEndpoints` resource, when at least one control-plane member answered, every one that answered has a value and all the values are equal; a member's value is an entry whose host is an IP literal with no zone that is not the unspecified address, or a DNS name of letters, digits and hyphens with no trailing dot and a last label that is not all digits (a subset of the host grammar `POST /clusters` takes for its `endpoint`, which also takes such a label), not `localhost`, with a port from 1 to 65535, and anything else is no value, a read that fails leaving the member answered; in every other case a proposal from the first control-plane member, at the address that answered or the first one listed, for the operator to replace; empty when the cluster lists no control-plane member), `members` (`nodeId`, `hostname`, `address`, `addressUncertain`, `addresses`, `role`, `smbiosUuid`, `platform`, `answered`, the last three empty or false for a member that did not answer; the `address` of a member that did not answer is its first listed address, and **`addressUncertain` is true, with `address` only the walk's suggestion and `addresses` every listed address in the order listed, each with `address` and whether it `answered` as this member, when the walk could not tell the member's own address from one the control-plane members share (§3.3; API revision 29); `addresses` is an empty array otherwise**) and `complete`. At the deadline the members read so far are answered and the rest listed `answered: false`, with `complete: false`, so a client does not read an unread member as down; only a cluster identity that was not read fails the call. `422 validation-failed` with the signer's `rule` for an unusable document, no CA key in it, or a talosconfig whose role cannot read the machine configuration (§3.4), and with `rule: too-many-members` and `limit: 128`; `503 talos-access-unavailable` for an endpoint that did not resolve (a name with no address a node can have), did not answer, did not accept the key or, for a name, did not hold the name among its certificate names, or gave no cluster identity (a refused key or name is not told apart from an unreachable endpoint) | `warden`; a service `author` and the *inventory* permission (§10.3.1; API revision 21) |
| `POST /drafts` | 201, ETag | `author` |
| `PUT` or `DELETE /drafts/{id}/fragments/{name}`, `/profiles/{name}`, `/assignments/{machine}`. The body of a fragment or profile entry may carry `scope`: `cluster` (the default) or `library` (a library entry, §3.1.1; API revision 19); a `DELETE` of a fragment or profile takes no body and selects its scope by the query parameter `scope` (`cluster`, the default, or `library`, a removal of the library head; any other value is `400 invalid-request`), `404 not-found` where that scope holds no such name. A `PUT` body's `baseRevision`, and the `baseRevision` query of a `DELETE` of any of the three, name the revision the author read (§3.1; API revision 28): an identifier of the entry's revision kind, once, else `400 invalid-request`, a `null` or empty one included; where the write takes a base from the head and it is not the head's current revision, or is absent where the head holds one, `409 conflict` with `rule: stale-base`, naming `draft`, `name` or `machine`, and `head`. The `PUT` body of a library fragment (`scope: library`) takes `contract` (API revision 47, §3.1.1): required with the name's first revision, kept by a later one; a body at cluster scope that names it is refused. The `PUT` body of a library entry (`scope: library`) also takes `adoptedRevision` (§3.1.1; API revision 30): an identifier of the entry's revision kind, once, else `400 invalid-request`, as `baseRevision`, and on a library entry alone (`400` with any other scope, and on a `DELETE`); where it is not the revision the cluster's adoption of the name holds, or is absent where it holds one, `409 conflict` with `rule: stale-base` and `scope: adoption`, naming `draft`, `name` and `head` | 200, ETag | `author`; `If-Match` |
| `PUT` or `DELETE /drafts/{id}/adoptions/{kind}/{name}`, `kind` `fragments` or `profiles` (an adoption entry, §3.1.1; API revision 19): the `PUT` body names `revision`, any existing revision of that library name, and `adoptedRevision`, the library revision the cluster's adoption held when its author read it (absent: none; API revision 30; the entry's `base` is recorded by the server from that read, §3.1.1); a `DELETE` takes `adoptedRevision` as its one query parameter, with the same meaning; `adoptedRevision` is once, an identifier of the kind's revision, else `400 invalid-request`, a `null` or empty one included, and where it is not the revision the adoption holds, `409 conflict` with `rule: stale-base` and `scope: adoption`, naming `draft`, `name` and `head`, before any other refusal of the entry; `DELETE` removes the adoption (revision none, counter advanced, recording the entry's `base`), `404 not-found` where it holds no revision, an adoption this draft introduced is dropped (the checks of each case are the table in §3.1.1), refused `422` at publication when the cluster's view of the name is then none and a pin or selection needs it; a library revision with reference rows is `422 validation-failed` with rule `library-reference` when written; an entry that makes the name both adopted and cluster-scope is refused at publication with rule `name-in-two-scopes`; a name whose library head has no revision as published is refused with rule `library-removed`, whatever revision the entry names; an adoption entry, adoption removal or detachment replaces any other entry of that kind and name in the draft, and so does a library entry (§3.1.1, "One slot per name"; §3.1.1 lists which rules are update-time and which publication-only) | 200, ETag | `author`; `If-Match` |
| `POST /drafts/{id}/adoptions/{kind}/{name}/detachments` (stop following a library name, §3.1.1; API revision 19; no body, and the query `adoptedRevision`, the library revision the cluster's adoption held when its author read it, as for an adoption removal, API revision 30): in one draft transaction writes a cluster-scope entry of that name from the adopted revision's text and the removal of the adoption; `404 not-found` where the cluster has no adoption of the name (a removed one is none; an adoption this draft introduced is dropped, §3.1.1 table); it replaces any other entry of the name in the draft (§3.1.1); `422 validation-failed` with rule `detach-pin-not-in-view` at publication, for a profile whose pins the cluster's view does not hold | 200, ETag | `author`; `If-Match` |
| `PUT /library/fragments/{name}` (saves a library fragment with no draft, §3.1.3; API revision 57; body `document`, `baseRevision`, `contract` and, from API revision 61, `profiles`, as §3.1.3 says). The route is keyed (§7.1) and takes no `If-Match` | 201 for a new name, else 200; the head as its `GET` gives it, ETag | installation-wide: `author` from a person, `publisher` from a service |
| `DELETE /library/fragments/{name}?baseRevision=` (takes a library fragment out, §3.1.3; API revision 57; no body): `404 not-found` for no such head or one taken out, `409 conflict` with `rule: stale-base` | 204 | installation-wide: `author` from a person, `publisher` from a service |
| `PUT /library/profiles/{name}` (saves a library profile with no draft, §3.1.3; API revision 59; body `fragments` and `baseRevision`). It takes no `If-Match` | 201 for a new name, else 200; the head as its `GET` gives it, ETag | installation-wide: `author` from a person, `publisher` from a service |
| `DELETE /library/profiles/{name}?baseRevision=` (takes a library profile out, §3.1.3; API revision 59; no body): `404 not-found` for no such head or one taken out, `409 conflict` with `rule: stale-base` | 204 | installation-wide: `author` from a person, `publisher` from a service |
| `GET /clusters/{id}/proposals` (which settings the cluster's machines repeat, the fragments that would carry them and each machine's projected verdict, §3.2.4; API revision 39; no query, no ETag, a deadline of 20 s): `cluster`, `fingerprint`, `proposals`, `leftOut`, `notOffered`. `404 not-found` for no such cluster; `503 dependency-unavailable` with `rule: deadline` where the stored inputs were not read in time | 200, `Cache-Control: no-store` | `author`, human only; each machine's root only where its document read passes |
| `POST /drafts/{id}/proposal-acceptances` (accept one to three proposals into an empty draft, §3.2.4; API revision 39; body `fingerprint` and `accept`): `draft` and `entries`, a fragment entry without its `document`. `422 validation-failed` with `rule` `proposal`, `name` or `machines` and the `path`; `409 stale-input`; `409 conflict` with `rule` `draft-not-clean` or `name-taken`; `503 dependency-unavailable` with `rule: deadline`; a draft that is not open, a publication running and a stale `If-Match` as for the other entry routes. Records an act that holds the fragment names and the machines and no path or text | 200, ETag | `warden`, human only; `If-Match` |
| `PUT /drafts/{id}/import-bases/{machine}` (thin the machine's `Applied` import base, §3.2.2; API revision 37; body `remove`, 1 to 256 paths): `draft` and `entry` (`kind` `import-base`, `machine`, `revision`). `422 validation-failed` with `rule: import-base` and the `path`; `409 conflict` with `rule: no-applied`; the document read's refusal first (§3.2.2); a draft that is not open, a publication running and a stale `If-Match` as for the other entry routes. Records an act that holds no path | 200, ETag | `warden`, human only; `If-Match` |
| `POST /drafts/{id}/discard` | 200 | `author`; `If-Match` |
| `POST /drafts/{id}/publications` | 202, `publish`, created `queued` (§5.1), or the one already queued or running for the draft revision (§7.3); the body is the operation resource, with its `Location`. `503 dependency-unavailable` from a process without a provider | `publisher`; `If-Match` |
| `POST /plans` with `operation: apply-config` (a plan that fits a standing approval rule is answered `approved`, unless the body's `skipStandingRules` is `true`; API revision 24, §10.3.3) | 201 | `publisher` (EaR) |
| `POST /plans` with `operation: adopt` (rules and `skipStandingRules` as above) | 201 | `publisher` (EaR; §10.3) |
| `POST /plans/{id}/cancellations` | 200 | the creating identity, as `publisher`; any other, `warden` (EaR; design §13.7 item 6) |
| `POST /plans/{id}/approvals` | 201 | `warden`, human only (EaR) |
| `POST /approvals` (approves the plans a person was shown, of one cluster or several, in one act, §8.1, T5k; API revision 44; body `plans`, 1 to 200 distinct plan identifiers, and the request's `Bronzeward-Expected-Epoch`): `act`, `at` and `approvals`, one approval body each as `POST /plans/{id}/approvals` answers, in plan identifier order, each with the act's `at`. Where any plan cannot be approved none is, and the problem names each in its `plans` member: `plan`, `reason` (`forbidden` for a cluster where the person lacks `warden`, or for a plan that does not exist to a person without `warden` installation-wide; `not-found`; `recovery-mode-active`; `conflict`, with the plan's `state`), and `cluster` and `machine` only where the person may read the cluster. The status is the most specific of `403 forbidden`, `404 not-found` and `409 conflict`; `403 identity-revoked` for an approver whose identity is revoked | 201 | `warden`, human only, on the cluster of each plan (§10.6) |
| `POST /plans/{id}/apply-starts` (starts the apply of a plan a person approved, §8.1, T5j; API revision 43; body `{}`, or `{"window":{"from","until"}}` from API revision 45, §8.1): `plan`, `approval`, `startedBy` with its `principal` and `role`, `epoch`, `at`, `window` (the one sent, or null). `400 invalid-request` for a window with one end only or with `until` not after `from`; `404 not-found` for no such plan; `409 conflict` for an `adopt` plan, a plan not `approved`, an approval of an earlier epoch, a standing rule's approval, a plan already started or expired, and a window that ends in the past or after the plan expires; `409 recovery-mode-active` for a scope not yet accounted after a restore | 201 | `warden`, human only (design §12.7) |
| `POST /approvals/{id}/revocations` | 201 | `warden` (EaR) |
| `POST /approval-rules` (writes a standing approval rule, §10.3.3; API revision 23; body `cluster`, `operation`, `content`, `allWorkers` or `machines`, `expiresInSeconds`, `reason`, and from API revision 46 `window`, §10.3.3): the rule as read, with its `Location`. `422 validation-failed` for a body §10.3.3 refuses (a window included), `404 not-found` for no such cluster, `409 recovery-mode-active` from a recovery start (§12.2) | 201 | `warden`, human only (§10.3.3) |
| `POST /approval-rules/{id}/revocations` (body `reason`, as an approval revocation's; API revision 23): `rule`, `revokedBy`, `role`, `reason`, `act`, `epoch`, `at`. `404 not-found` for no such rule, `409 conflict` for a rule with a recorded end | 201 | `warden`, human only (§10.3.3) |
| `POST /machines/{id}/freezes` | 201 | `author` (EaR) |
| `POST /machines/{id}/unfreezes` | 201 | `warden` (EaR) |
| `POST /recovery/entries`, `/recovery/exits`, `/recovery/scopes/{machine}/marks`, `/recovery/scopes/{machine}/releases` | 201 | `admin`, human only (EaR; §12) |
| `POST /recovery/accountings` (the post-restore accounting decision, covering one or more scopes) | 201 | `admin`, human only (EaR) |
| `POST /operations/{id}/attempts/{attempt}/accountings`, `/operations/{id}/takeovers`, `/operations/{id}/resolutions` | 201 | `admin`, human only (EaR) |
| `POST /identity-revocations` | 201 | `admin`, human only (§10.4) |
| `GET /clusters/{id}/deletion` (what deleting the cluster would delete, leave and refuse, §3.6; no query, no ETag; API revision 35) | 200, `Cache-Control: no-store`; `404 not-found` for no such cluster | `admin`, human only |
| `POST /clusters/{id}/deletions` (delete the cluster, §3.6; no body; API revision 35) | 201, the deletion record, `Location`; `404 not-found`; `409 conflict` naming `publication`, `ingestion` or `operation` | `admin`, human only |
| `POST /identity/token-renewals` (an automation renews its own token, §10.3.1; API revision 20; no body): the new token, shown once, with the caller's roles and permissions and the lifetime of the token it replaces, at most 90 days; the replaced token is revoked in the same transaction. `401 unauthenticated` where the caller's token is no longer the identity's valid token when the transaction reads it, `403 identity-revoked` for a revoked or denied identity. The idempotency record keeps a `409 conflict` "renewed; shown once", which a repeat of the request answers, and never the token | 201 | `viewer`, `author`, `publisher`, service only: a human is refused `403 forbidden` naming `serviceOnly` (§10.3, §10.3.1) |
| `POST /grants` (grants a role to a person, §10.6; API revision 27; body `subject`, an object of `issuer` and `subject`, `role`, `installation` or `clusters`, `reason`): the grant, with its `Location`. `422 validation-failed` and `409 conflict` with `rule: subject-revoked` as §10.6 "Routes" states; `clusters` is accepted since API revision 32. Accepted in recovery mode after entry | 201 | `admin`, human only (§10.6) |
| `POST /grants/{id}/revocations` (body `reason`, as an approval revocation's; API revision 27): `grant`, `revokedBy`, `role`, `reason`, `act`, `epoch`, `at`. `404 not-found` for no such grant, `409 conflict` for one that reads `revoked` or `earlier-epoch`. It may end standing approval rules (§10.6). Accepted in recovery mode after entry | 201 | `admin`, human only (§10.6) |

A list takes only its own filters, each at most once; any other parameter is
`400 invalid-request`. Filters combine, and each page holds only matching
items. Besides the dependency reads' own filters
([dependency monitor §7.2](dependency-monitor.md#72-read-routes)), `GET /operations` filters
by `plan`, `machine`, `state` and `kind`; `GET /plans` by `state`, the state
the plan reads as (`expired` and `revoked` included, §8.1), and `machine`;
`GET /machines` by `cluster`; and `GET /ingestions` by `state`, as a read
treats the claim (compilation §3.5), and `machine`. On these four, a non-empty
value that is not one of its kind is `400 invalid-request` and an empty value
does not filter. A draft update's claim names no machine, so a `machine`
filter never lists it.

`GET /principals` (API revision 4,
[#335](https://github.com/ginsys/bronzeward/issues/335)) is
not a paginated collection: it takes no `limit` or `cursor` and
answers no `next`. It takes only `id`, the one parameter given more than once,
from 1 to 100 times. No `id`, more than 100, a value that is not an `idn`
identifier (§2), an empty one included, or any other parameter is
`400 invalid-request`. An identifier no row holds is answered `unknown`, not
refused: a restore to an older backup loses the principals created after it
(§12.3) while a client may still hold a body that names one. A recovery start
refuses the read until its entry commits, as it refuses every request but the
liveness probe and the entry (§12.2).

`GET /machines/{id}/timeline` also takes `order`, `oldest` (the default) or
`newest`; any other value, an empty one included, is `400 invalid-request`. Its
`next` continues in the page's order, so with `newest` it names older
entries, and a cursor names its direction: one used with the other order is
`400 cursor-invalid`. Every answer also carries `tail`, a cursor in `oldest`
order naming the machine's newest entry, absent while the machine has none.
One statement reads the page and `tail`, so both come from one snapshot. A
read from `tail` answers only later entries and misses none that commit
later: T7 (§5) allocates each revision with
`UPDATE machine SET revision_counter = revision_counter + 1 ... RETURNING`,
which holds the machine row's lock to the writer's commit (`nextEntry` in
`internal/api/observe.go`, and the writers that raise the counter
themselves), so a machine's entries commit in revision order.

Every `POST`, `PUT` and `DELETE` needs an `Idempotency-Key` (§7), except the two
`POST`s that only read, `POST /discoveries` and the equivalence check (§3.2.3). There is no
route that dispatches, none that issues, rotates or lists automation tokens,
none that revokes a token except by revoking its service identity (T5c,
§10.4): those requests reach no handler and answer `404` (design §13.7 items 1
and 2). The grant routes give roles to humans only, by a grant of its own
(§10.6); no route sets a principal's or a token's roles. The review route is the one read that holds input
text: it is limited to the roles that may mark, never cached, and answers only
while the claim is `paused` (compilation §3.6) **(choice §17.36)**.

The three operation recovery requests act as the serving controller, in one
transaction that takes T11's locks in rule 5's order and writes its entry and
the act together:

- `POST /operations/{id}/takeovers` takes `generation` (the owner generation the
  requester read, at least 1) and `reason`. It performs execution and recovery
  §3.4's takeover for the serving controller: `409 conflict` when the generation
  has moved or the operation ended, `503 epoch-superseded` when the process is no
  controller. The entry names the requester, its role and the act.
- `POST /operations/{id}/attempts/{attempt}/accountings` takes `start` and `end`
  (recovery observation ids) and `facts` (at most 16 string members; `explanation`
  accounts for a changed machine-configuration resource version). It records
  §5.2's decision accounting by the requester; any condition of §5.2 that does
  not hold, and a second accounting of the attempt, is `409 conflict`.
- `POST /recovery/accountings` takes `scopes` (1 to 256, each a distinct
  `machine` with the `start` and `end` recovery observations of its settle) and
  `facts` as above, held for every scope. It records execution and recovery
  §7.3 step 1's decision: each scope's restored unaccounted attempts accounted
  under its act, then the scope's state entry. Outside recovery mode after a
  restore, a scope not pre-restore unaccounted, or any scope failing §5.2, is
  `409 conflict` naming that machine and records nothing; an observation not of
  its scope's machine, or an unknown machine, is `404 not-found`. A controller
  whose epoch an entry superseded answers `503 epoch-superseded` (§5.1) before
  these.
- `POST /recovery/scopes/{machine}/marks` takes `facts` as above and names no
  state: the evidence decides it. Before its transaction the serving controller
  takes a `restoration` observation of the machine and checks the dependencies
  that apply its `Desired` release (execution and recovery §7.3 steps 3, 4 and
  6, choice §10.20); a machine with no `Desired` release has only its Talos
  access checked. The transaction marks the scope `unresolved` while a
  non-terminal operation holds it, `blocked` naming each item missing (the
  observation when it read no identity, when a commitment or operation state
  change follows its start, or when it used another Talos access version than
  the check passed; the identity when it is not the machine record's or a later
  observation, another mark's included, read another; each failed dependency),
  and `ready` otherwise, as one
  scope state entry naming the observation and the act. The answer names the
  state moved from and to, the observation and what is missing. A scope may be
  marked again. Before the observation, an unknown machine is
  `404 not-found`, outside recovery mode or for a scope in any state other
  than `blocked`, `unresolved` or `ready` (a `normal` or released one) it is
  `409 conflict`, a scope still pre-restore unaccounted is
  `409 recovery-mode-active`, and then a controller with no executor answers
  `503 dependency-unavailable`; nothing is observed. These refusals and the
  observation's come before the transaction's lookup, so when an entry commits
  after the request's first lookup they are decided whatever the
  `Bronzeward-Expected-Epoch` names (§7.2). For example, an entry that commits
  before the mark reads its scope makes it `409 recovery-mode-active`, and one
  that commits after that read and before the observation is recorded makes
  the observation answer `503 epoch-superseded`; an observation-started entry
  it committed stays. In the transaction, its lookup refuses a mismatching
  `Bronzeward-Expected-Epoch` `412 epoch-mismatch` first (§7.2); then outside
  recovery mode it is `409 conflict`; then a controller whose epoch an entry
  committed after its observation superseded answers `503 epoch-superseded`
  (§5.1); then a marking identity revoked meanwhile is `403 identity-revoked`;
  then the scope refusals above and a `Desired` release that changed
  during the check (`409 conflict`) follow. Each of these leaves the recorded
  observation committed. The scope state entry also names the `Desired`
  release the check was for, null for none.
- `POST /recovery/scopes/{machine}/releases` takes `facts` as above and
  releases a `ready` scope in the current epoch (execution and recovery §7.3
  step 7), as one scope state entry and a scope release record naming the mark
  it rests on and the act. It checks no dependency again: every plan repeats
  the check at use time. Outside recovery mode, a scope in any other state, or
  a `Desired` release other than the one its mark's entry names is `409
  conflict`, the last asking for a new mark; a scope still pre-restore
  unaccounted is `409 recovery-mode-active`; an unknown machine is `404
  not-found`; a controller whose epoch an entry superseded answers `503
  epoch-superseded`.
- `POST /recovery/exits` takes `facts` as above and leaves recovery mode
  (execution and recovery §7.6) once every machine scope is released: it
  records the exit with its act in the current epoch and returns each scope to
  `normal`, as one scope state entry per machine. A scope not released is
  `409 conflict` naming one; outside recovery mode is `409 conflict`; a
  controller whose epoch an entry superseded answers `503 epoch-superseded`.
- `GET /recovery` answers the current epoch, whether recovery mode is in
  effect, the entry that minted the epoch (null for the installation's) with
  its restored backups, the exit that ended its recovery mode (null before
  one), and every machine's scope state. Each scope's recovery timeline is the
  scope state entries on its machine's timeline. From API revision 53, the
  exit carries `automatic: true` where the server made it; and in recovery mode
  the answer and each scope not yet `released` carry `automatic`:
  `status` (`waiting`, the server goes on by itself; `by-hand`, only a person
  goes on; `unknown`, the records, or the server asked, do not say), `reason`,
  which for `by-hand` names what the person checks, and `until` where the server
  waits for the transport deadline or an accounting's settle floor. A server
  that does not hold the current epoch answers `unknown`. The read is one
  `REPEATABLE READ` snapshot under the installation state `FOR SHARE`, as
  every read holds it, worked out from the records of §7.7; for `automatic` it
  takes no further lock, writes nothing, reads no node and no provider, and
  decides nothing.
- After an entry the server records, without a request, the accounting, mark and
  release of each scope that passes every check, and the exit once every scope
  is released (execution and recovery §7.7), under the entry's person and act,
  each scope state entry and the exit's facts with `automatic: true`.
- `GET /server` takes no query and answers the process that answered, which
  another instance's configuration may not match: `version` (the main module's
  version from the build information, unless the build sets one; `(devel)`
  when neither does), `apiRevision` (§9.1), `features` (in name order, each of
  `execution`, `ingestion` and `publication` this process has a provider for;
  `[]` without one), `startMode` (`normal`, or `recovery` under the
  recovery-start flag, after its entry too, §12.2), and, in seconds,
  `maxTokenLifetimeSeconds`, `settleFloorSeconds`,
  `maxTransportDeadlineSeconds`, `ingestionClaim` (`leaseSeconds` and
  `absoluteExpirySeconds`, null without the `ingestion` block) and
  `planDefaults` (named as a plan request names each value, `maxAttempts` a
  count), each as configured or defaulted. It serves no secret, address, path
  or configured name, and no other setting. Before a recovery start's entry
  commits it is refused as every request but the entry is (§12.2).
- `POST /operations/{id}/resolutions` takes `to` and `reason`. `to` is
  `cancelled` only, and only an `unresolved` operation with no recorded attempt
  qualifies (§4): any other state or an attempt is `409 conflict`. Its
  operation state entry records the evidence relied on (execution and recovery
  §4): no attempt recorded and the machine's latest recorded observation, if
  any. Completing or
  failing an operation by decision is not a request this API accepts, since
  absence of evidence classifies nothing (execution and recovery invariants 6
  and 11).

An adoption approval is requested as a plan with `"operation": "adopt"`, which
binds what execution and recovery's adoption section lists, is approved by a
`warden` like any plan, and whose commitment records the adoption, creating
the plan's `adopt` operation directly in `completed`, and sends nothing
**(choice §17.15)**. Its creator is a `publisher`, as for every plan
**(choice §17.22)**.

### 9.3 Examples

The examples omit `Bronzeward-Expected-Epoch`, which is optional (§9.1); a
client sends it on every write but the recovery entry (client contracts §8.4).

Publishing a draft, with a replay after a lost response:

```http
POST /api/v1/drafts/drf_2rmpezm5rfx47azsgmp66z457a/publications
Authorization: Bearer <automation token>
Idempotency-Key: 2f4c9a1e-6b0d-4d7a-9c3e-58a1f0e2b7d4
If-Match: "7-shw6tpirbqvgj3qjuv2hicf6vm"

{}

HTTP/1.1 202 Accepted
Location: /api/v1/operations/op_zcfwgr7trb76z3zmsndrnk5mcm
Bronzeward-Epoch: ep_bqeknkmarvikuy7ofil2okekgi

{"id": "op_zcfwgr7trb76z3zmsndrnk5mcm", "kind": "publish", "state": "queued", ...}

(the client lost that response and sends the same request again)

HTTP/1.1 202 Accepted
Location: /api/v1/operations/op_zcfwgr7trb76z3zmsndrnk5mcm
Idempotent-Replayed: true
```

Planning and approving, as design §11.1 illustrates, with this contract's
identifiers. The automation identity `idn_5u4k6llt7jsktfhcfv35xmdetu` creates
the plan; the approving human is its responsible human (§10.2) and authored one
of the draft's revisions, so the approval is marked with both reasons (§10.5):

```http
POST /api/v1/plans
Idempotency-Key: 9d0e7b36-1c42-4f0a-8e55-c3a7d9f1b260

{"releaseId": "rel_fgqvcvz3ck7h7234ljgdbzsj6m",
 "machine": "mch_tqhcznunhyle4hnxru5hkt35uq",
 "operation": "apply-config", "mode": "no-reboot"}

HTTP/1.1 201 Created
Location: /api/v1/plans/pln_f645lvrsgsehfn6fuboigpcawy

POST /api/v1/plans/pln_f645lvrsgsehfn6fuboigpcawy/approvals
Idempotency-Key: 5b8f2c07-3e19-4a6d-b1f4-7d20e8c93a51

{}

HTTP/1.1 201 Created
Location: /api/v1/approvals/apr_2ztr33rjgnabf5zxbwwf7c47vy

{"id": "apr_2ztr33rjgnabf5zxbwwf7c47vy",
 "plan": "pln_f645lvrsgsehfn6fuboigpcawy",
 "approver": {"principal": "idn_6woutisn7uensexh3kk2qlz6ma", "role": "warden"},
 "rule": null,
 "epoch": "ep_bqeknkmarvikuy7ofil2okekgi",
 "selfApproval": {"marked": true, "reasons": ["authored-change", "owned-automation"]},
 "unseenOverwrite": false}

GET /api/v1/plans/pln_f645lvrsgsehfn6fuboigpcawy

HTTP/1.1 200 OK

{"id": "pln_f645lvrsgsehfn6fuboigpcawy",
 "revision": 2,
 "state": "approved",
 "committedOperation": null,
 "release": "rel_fgqvcvz3ck7h7234ljgdbzsj6m",
 "machine": "mch_tqhcznunhyle4hnxru5hkt35uq",
 "operation": "apply-config", "mode": "no-reboot",
 "approval": "apr_2ztr33rjgnabf5zxbwwf7c47vy",
 "createdBy": {"principal": "idn_5u4k6llt7jsktfhcfv35xmdetu", "role": "publisher"},
 "expiresAt": "2026-09-26T21:14:02Z"}
```

`GET /approvals/{id}` answers an approval in the form its creation answered,
without an ETag: an approval is immutable. An approval by a standing rule
(§10.3.3, API revision 24) answers `approver` `null` and `rule`,
`{"id": …, "author": …}`; a person's approval answers `rule` `null`.
`unseenOverwrite` is `true` for the
approval of a revert, which overwrites a drifted configuration no reviewer has
seen (execution and recovery §6.4, choice §10.16); the approval's timeline entry
carries the same mark. The approval moved the plan's state
to its next revision, 2. `committedOperation` stays `null` until the
commitment (§8.1). The example
omits the plan's other bound values and its plan-time evidence (execution and
recovery, plan binding), which every plan body carries:

- `cluster`; `assignmentRevision`, the machine's assignment revision the
  release was compiled from, which must still be its assignment head (T4);
  `desiredRelease`, the machine's `Desired` at creation (`null` if none);
  `baselineRevision` (`null` for an `adopt` plan of a machine with no
  `Applied`); `driftRecord`, the open drift record an `adopt` plan of a
  drifted machine or a revert binds, by its opening entry's revision (`null`
  otherwise; execution and recovery §6.3, §6.4, choice §10.38); `route`, the Talos
  endpoint the plan binds (§3.3); `rolloutLimit` `1`; `approvalPolicy`
  `one-approver`; the `epoch`; `timelineRevision`, the machine revision of its
  `plan` entry; `createdAt`;
- the durations, in whole seconds: `maxObservationAgeSeconds`,
  `checkValiditySeconds` and, for an `apply-config` plan,
  `transportDeadlineSeconds` and `verificationDeadlineSeconds`, with
  `maxAttempts` (the last three `null` for an `adopt` plan);
- `evidence`: for an `apply-config` plan, `diff`, from the release of the
  machine's `Applied` (`from`) to the plan's (`to`), as a unified line diff of
  their redacted whole configurations (`unified`), where the plan's release
  holds any redaction, every changed base leaf and every base key it does not
  show written `<redacted:paired>` (compilation §8.3), or `"withheld": true` with no text when either has no
  redacted form or one that does not parse as YAML free of aliases (compilation
  writes none), or when the machine holds a configuration other than its
  `Applied` release's artifact, as an adopted machine pending convergence does
  (execution and recovery §6.3), unless the release differs from the import base in form
  only, which shows the diff and sets `fromFormOnly` (choice §17.48). A hidden base withholds
  it from a caller who is not a permitted reader, with `hidden: true` (§3.2.1). Since API
  revision 38 a withheld diff also carries `withheldReason`, one of four fixed values, so that a
  client says why and does not guess: `no-redacted-form` (either release has no redacted form), `pending-convergence`
  (the machine holds a configuration other than its `Applied` release's artifact), `unpairable` (the
  two redacted configurations do not parse as YAML free of aliases, so they cannot be paired) and
  `hidden`. Where more than one holds, the first of `hidden`, `no-redacted-form`,
  `pending-convergence`, `unpairable` is sent. It names no secret and no path. A shown diff carries
  none, and a plan stored before revision 38 is answered as stored, with no reason: a client then
  keeps its general words, except where a hide withholds it from the reader, which reads `hidden`.
  The hide is read when the plan is read, as `hidden` is, so it outranks a stored reason. `hidden`
  also names the plan of a machine a cluster's deletion removed (§3.6), whose hide records went
  with it: it says the diff is withheld by the hide rule, not that the machine ever had a hide. For an `adopt`
  plan, `baseline`, the `importBaseRevision` the release was compiled from,
  `pendingConvergence`, whether the release's artifact differs from it, which
  leaves the machine pending convergence (execution and recovery §6.3), and
  `formOnly` (choice §17.48)
  **(choice §17.38)**; for both, `validation`, the release's validation at
  publication (`result`, `at`, `contract`, `kubernetesVersion`,
  `machineryVersion`, `platformMode`), and `dryRun`, `{"available": false}`
  with a `reason`, since the API holds no Talos credential.

No plan body carries a digest: the expected pre-dispatch digest and the
digests behind `pendingConvergence` stay in the database (choice §17.38).
`state` is the plan's state, `expired` once the server clock passes
`expiresAt` (§8.1).

The creation request takes `releaseId`, `machine`, `operation` and, for an
`apply-config` plan, `mode` `no-reboot`. Each duration may be given in whole
seconds, from 1 to 604800 (seven days): `expiresInSeconds`,
`maxObservationAgeSeconds`, `checkValiditySeconds` and, for an `apply-config`
plan, `transportDeadlineSeconds` and `verificationDeadlineSeconds`, with
`maxAttempts` from 1 to 10. A value left out is the deployment's
`execution.planDefaults` value. An `adopt` plan takes no `mode`, deadlines or
attempt limit. A value out of range is `400 invalid-request` before the request
is admitted. A transport deadline above the deployment's maximum transport
deadline (execution and recovery §7.3), above the verification deadline, or
such that the node reads, `checkValiditySeconds` and `transportDeadlineSeconds`
together exceed the signer's `talos.maxCertLifetime` less two seconds (one
certificate covers a dispatch, §3.3), once the defaults are filled, is
`400 invalid-request` from the creation
transaction, after the key is looked up, so that a repeated request replays its
recorded answer whatever the deployment's values are now (§7.2)
**(choice §17.37)**.

Creating a draft, and later updating one of its fragments after five other
updates have taken the draft to revision 6. A request body that can hold a
secret value is fingerprinted with a keyed digest and never stored (§7.1); the
response carries only the sanitized document:

```http
POST /api/v1/drafts
Idempotency-Key: 0c6a55e2-8f3b-4a17-9d20-6b1e4f7a3c98

{"cluster": "cl_oxbgrzprzpvnecj5ve3jht3dha", "title": "registry mirror"}

HTTP/1.1 201 Created
Location: /api/v1/drafts/drf_2rmpezm5rfx47azsgmp66z457a
ETag: "1-ebup2hadf76apv5qcz6j6ai2q4"

{"id": "drf_2rmpezm5rfx47azsgmp66z457a",
 "cluster": "cl_oxbgrzprzpvnecj5ve3jht3dha",
 "state": "open", "revision": 1, "entries": []}

PUT /api/v1/drafts/drf_2rmpezm5rfx47azsgmp66z457a/fragments/registries
Idempotency-Key: 6f1d8b40-2a7e-4c53-b9e1-0d4c7a2f5e36
If-Match: "6-o3nj2wivrgbpbet4kq43iz4hlq"

{"layer": "cluster",
 "document": "apiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels:\n  example.test/token: <value>\n",
 "marks": ["doc[0]/labels/example.test~1token"]}

HTTP/1.1 200 OK
ETag: "7-shw6tpirbqvgj3qjuv2hicf6vm"

{"draft": "drf_2rmpezm5rfx47azsgmp66z457a",
 "entry": {"kind": "fragment", "name": "registries",
           "head": "frg_rgkebwvneg6mxhid62gec5difi", "base": 3,
           "revision": "frv_sqb745zrpl2xltek22ai7sbdue",
           "document": "apiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels:\n  example.test/token: !bwref registry/example-token\n"},
 "ingestion": "ing_iehib5tgttedjuggkawygvlnym"}
```

`<value>` stands for the value the operator submits; it appears in no stored
record or response. `DELETE` on the same route proposes the removal, with no
body; a library fragment's removal adds `?scope=library` (§9.2). `marks` are compilation §2.2 paths: the example's text holds one
document, the node's `KubeNodeConfig` document, so the label is in `doc[0]`; a
text with several documents gives each its own position.

The body's optional `declarations` member holds the compilation §5.2
declarations of the `!bwref` tags the document already carries, as
`{"references": {"<name>": {"kind", "version", "encoding"}}, "embedded":
[{"path", "format"}]}`. A marked value is extracted to a new generation under
this update's claim; a carried reference resolves to the generation of a
reference row of the draft's cluster, a fragment revision's or an import
base's, with the same name, kind and version. A fragment update cannot carry the
import base's `talos-ca-key` reference: a declaration of that kind is refused
(compilation §5.1). A carried name that matches no
such row, or rows with different generations, is `422 validation-failed` with
`"rule": "unknown-reference"` and the `"reference"` name. The update ingests
under a claim of kind `draft-update` that names the draft and stages
transiently only (compilation §3): no envelope is written, so an interrupted
update is never taken over, and its retry ingests afresh. The answer's
`document` is the sanitized text, and `ingestion` names the claim; a refusal
after the claim exists names it too. The ingestion resource of that claim has
`kind` `draft-update`, its `draft`, and `machine` and `operation` `null`.

A library entry (§3.1.1) is answered, here and by `GET /drafts/{id}`, with
`"scope": "library"`, `head` the library head or `null`, and `base` its
counter or `null`; a library edit also with `adoptionBase`, the counter of the
cluster's adoption it was written from, or `null`. A library removal has no
`adoptionBase`, and a cluster entry has neither `scope` nor `adoptionBase`. A
draft may hold a cluster entry and a library entry of one name.

An adoption entry or removal (§3.1.1) is answered, by `GET /drafts/{id}` and by
its routes, as `{"kind": "adoption", "of", "name", "head", "base",
"revision"}`: `of` is `fragment` or `profile`, `head` the library head or
`null`, `base` the cluster's adoption counter the entry was written from or
`null`, and `revision` the adopted revision, `null` for a removal. It has no
`scope` and no `adoptionBase`. `PUT` and `DELETE` answer `{"draft", "entry"}`.
A detachment answers `{"draft", "entry", "copy"}`: `entry` is the adoption's
removal and `copy` the cluster entry it wrote, as a cluster entry is answered,
with its `document` for a fragment; `GET /drafts/{id}` shows the two as those
two entries. Where the draft had only introduced the adoption, nothing is
removed: a removal or a detachment then answers `entry` as a removal with
`base` `null`, and `GET /drafts/{id}` shows no adoption entry.

A profile pins fragment revisions in order; an assignment selects profiles,
then fragments per layer, by name (§3.1). Neither body can hold a secret
value, so neither route ingests: each is a plain T1 under the SHA-256
fingerprint (§7.1). A name the draft introduces has `"head": null` and
`"base": null`; a removal has `"revision": null`. Where a write takes its base
from a published head, its body also carries `baseRevision`, the head's revision
its author read (§3.1), as `"baseRevision": "prv_…"` here; a removal carries it
as the query `?baseRevision=`, after `?scope=library&` for a shared one:

```http
PUT /api/v1/drafts/drf_2rmpezm5rfx47azsgmp66z457a/profiles/workers
Idempotency-Key: 3d5f0e9a-71c2-4b8e-a6d4-2f9c1b7e0a53
If-Match: "7-shw6tpirbqvgj3qjuv2hicf6vm"

{"fragments": ["frv_sqb745zrpl2xltek22ai7sbdue"]}

HTTP/1.1 200 OK
ETag: "8-a4kc2xq7zxgbgnmwvtqwhk3f5e"

{"draft": "drf_2rmpezm5rfx47azsgmp66z457a",
 "entry": {"kind": "profile", "name": "workers", "head": null, "base": null,
           "revision": "prv_6h2o4vzxkdyb7xg5qwsl3fjrua"}}

PUT /api/v1/drafts/drf_2rmpezm5rfx47azsgmp66z457a/assignments/mch_tqhcznunhyle4hnxru5hkt35uq
Idempotency-Key: 9b7e2c14-0f6d-4a38-8e51-c3a9d2f47b06
If-Match: "8-a4kc2xq7zxgbgnmwvtqwhk3f5e"

{"profiles": ["workers"], "fragments": {"cluster": ["registries"]}}

HTTP/1.1 200 OK
ETag: "9-pq3vylwbn4ijc5mc6z6yq2dmzi"

{"draft": "drf_2rmpezm5rfx47azsgmp66z457a",
 "entry": {"kind": "assignment", "machine": "mch_tqhcznunhyle4hnxru5hkt35uq",
           "head": "asg_kyzk4xw2xq2jtc3pnu6d5vbz3e", "base": 2,
           "revision": "asr_e7v7jq6g4e3tsx2wq5ynldkb3a"}}
```

Here `registries` must carry the `cluster` layer, as its fragment entry does. Discarding a draft takes an
empty object and answers the draft, `discarded`:

```http
POST /api/v1/drafts/drf_2rmpezm5rfx47azsgmp66z457a/discard
Idempotency-Key: 5c0a8f3e-6b14-4d7a-9e2c-71f5b8d3a046
If-Match: "9-pq3vylwbn4ijc5mc6z6yq2dmzi"

{}

HTTP/1.1 200 OK

{"id": "drf_2rmpezm5rfx47azsgmp66z457a",
 "cluster": "cl_oxbgrzprzpvnecj5ve3jht3dha", "title": "registry mirror",
 "state": "discarded", "revision": 10, "entries": [...]}
```

A draft's `entries` list its import base entries in machine order, then its
fragment, profile and assignment entries in that order, by name or machine,
each as the update route answered it. A head answers its current revision
(`null` once removed) and head revision, with `"<headRevision>-<token>"` as
its ETag (§4.1). Its `revisions` are every revision of its name, or its
machine, published or not, in the order of their numbers, oldest first (§3.1). A revision answers its
content: a fragment revision its sanitized `document`, `layer` and
`declarations` (each reference row's name with its kind, version and encoding,
never its generation path, and its `embedded` documents; the `talos-ca-key`
row has its kind only), a profile
revision its `fragments` pins in order, an assignment revision its `profiles`
and `fragments` per layer. The discarded draft moved no head, so `registries`
still answers head revision 3, the base the draft edited from, while the
draft's own revisions stay readable by id:

```http
GET /api/v1/fragments/frg_rgkebwvneg6mxhid62gec5difi

HTTP/1.1 200 OK
ETag: "3-m3oxmlfh6phr7aigshdydcb4ji"

{"id": "frg_rgkebwvneg6mxhid62gec5difi",
 "cluster": "cl_oxbgrzprzpvnecj5ve3jht3dha", "scope": "cluster",
 "name": "registries", "layer": "cluster",
 "revision": "frv_lc4wfn2tqz3mxu7h5kdo6ybvpe", "headRevision": 3,
 "createdAt": "2026-09-20T08:30:11Z"}

GET /api/v1/assignment-revisions/asr_e7v7jq6g4e3tsx2wq5ynldkb3a

HTTP/1.1 200 OK

{"id": "asr_e7v7jq6g4e3tsx2wq5ynldkb3a",
 "cluster": "cl_oxbgrzprzpvnecj5ve3jht3dha",
 "machine": "mch_tqhcznunhyle4hnxru5hkt35uq",
 "profiles": ["workers"], "fragments": {"cluster": ["registries"]},
 "author": "idn_5u4k6llt7jsktfhcfv35xmdetu",
 "createdAt": "2026-09-26T09:12:40Z"}
```

Starting an import, and reading a release and a machine:

```http
POST /api/v1/ingestions
Idempotency-Key: 8e2b1c64-5d0a-4f97-a3c8-19b7e6d4f052
If-Match: "7-shw6tpirbqvgj3qjuv2hicf6vm"

{"kind": "import", "machine": "mch_tqhcznunhyle4hnxru5hkt35uq",
 "draft": "drf_2rmpezm5rfx47azsgmp66z457a",
 "source": "machine", "staging": "transient", "marks": []}

HTTP/1.1 202 Accepted
Location: /api/v1/operations/op_f6hekztxvswfhzqoe2wbyqnbtq

{"operation": "op_f6hekztxvswfhzqoe2wbyqnbtq",
 "ingestion": "ing_4ycffhy7bf4o2w6pz5b4r75hmu"}

GET /api/v1/ingestions/ing_4ycffhy7bf4o2w6pz5b4r75hmu

HTTP/1.1 200 OK

{"id": "ing_4ycffhy7bf4o2w6pz5b4r75hmu", "kind": "import",
 "mode": "transient", "state": "held", "review": null,
 "machine": "mch_tqhcznunhyle4hnxru5hkt35uq",
 "draft": "drf_2rmpezm5rfx47azsgmp66z457a",
 "operation": "op_f6hekztxvswfhzqoe2wbyqnbtq", "ownerGeneration": 1,
 "leaseUntil": "2026-09-26T09:20:15Z", "expiresAt": "2026-09-26T09:30:00Z",
 "createdAt": "2026-09-26T09:20:00Z"}

GET /api/v1/releases/rel_fgqvcvz3ck7h7234ljgdbzsj6m

HTTP/1.1 200 OK

{"id": "rel_fgqvcvz3ck7h7234ljgdbzsj6m",
 "cluster": "cl_oxbgrzprzpvnecj5ve3jht3dha",
 "draft": "drf_2rmpezm5rfx47azsgmp66z457a", "draftRevision": 7,
 "operation": "op_xq2mbn6fwt5l4ry3hk7cdzjv4e",
 "publishedBy": {"principal": "idn_5u4k6llt7jsktfhcfv35xmdetu", "role": "publisher"},
 "publishedAt": "2026-09-26T09:14:05Z",
 "renderer": {"contract": "v1.14", "machineryVersion": "v1.14.5",
              "machineryChecksum": "h1:2rBcdYQ4m1u3oPmvbMQw3F9dZb8i0EwQnJ6y5Kx8sJ0=",
              "kubernetesVersion": "v1.36.0"},
 "sources": [{"kind": "fragment", "scope": "cluster", "head": "frg_rgkebwvneg6mxhid62gec5difi",
              "revision": "frv_sqb745zrpl2xltek22ai7sbdue", "headRevision": 4,
              "previous": null, "adoptionRevision": null}],
 "machines": [{"machine": "mch_tqhcznunhyle4hnxru5hkt35uq", "mode": "metal",
               "publicationObservation": "obs_aycy4h7xaoj2dvqjnyzjck2oka",
               "review": "/api/v1/releases/rel_fgqvcvz3ck7h7234ljgdbzsj6m/machines/mch_tqhcznunhyle4hnxru5hkt35uq/review"}]}

GET /api/v1/releases/rel_fgqvcvz3ck7h7234ljgdbzsj6m/machines/mch_tqhcznunhyle4hnxru5hkt35uq/review

HTTP/1.1 200 OK

{"release": "rel_fgqvcvz3ck7h7234ljgdbzsj6m",
 "machine": "mch_tqhcznunhyle4hnxru5hkt35uq", "mode": "metal",
 "configuration": "machine:\n  type: worker\n  token: <redacted:schema>\n  ...",
 "provenance": [{"reference": "registry/example-pass", "version": 3,
                 "source": {"revision": "frv_sqb745zrpl2xltek22ai7sbdue", "digest": "4fc8...eeb8",
                            "path": "doc[0]/machine/registries", "occurrence": 0},
                 "output": "doc[0]/machine/registries/config/<redacted>/auth/password"}]}

GET /api/v1/machines/mch_tqhcznunhyle4hnxru5hkt35uq

HTTP/1.1 200 OK

{"id": "mch_tqhcznunhyle4hnxru5hkt35uq",
 "cluster": "cl_oxbgrzprzpvnecj5ve3jht3dha",
 "hardware": {"smbiosUuid": "...", "talosNodeId": null, "serial": "..."},
 "platform": "metal",
 "talosEndpoint": "10.55.0.3:50000",
 "desired": "rel_fgqvcvz3ck7h7234ljgdbzsj6m",
 "applied": {"release": "rel_uxpkmwd6ckxmj4z75j7y2mcxb4", "source": "operation",
             "importBase": "ibr_mjw2k5nh6yb3v7r4d9qxe8fa4u"},
 "pendingConvergence": true,
 "frozen": false, "scopeState": "normal", "openDrift": null}

GET /api/v1/machines/mch_tqhcznunhyle4hnxru5hkt35uq/position

HTTP/1.1 200 OK

{"machine": {"id": "mch_tqhcznunhyle4hnxru5hkt35uq", "...": "as GET /machines/{id}",
             "desired": "rel_fgqvcvz3ck7h7234ljgdbzsj6m", "pendingConvergence": true},
 "ingestion": {"id": "ing_4ycffhy7bf4o2w6pz5b4r75hmu", "kind": "import", "state": "released",
               "draft": "drf_3fh7c2qk5p4zbrw6xjv2ldgnsa", "operation": "op_5ycqp3aw2tmvjh7rk6nbd4xe3u",
               "createdAt": "2026-11-18T09:12:04Z", "leaseLapsed": false},
 "draft": {"id": "drf_3fh7c2qk5p4zbrw6xjv2ldgnsa", "state": "published", "revision": 3},
 "plan": {"id": "pln_wzg3q6hyl7bnf5kd4xj2p7yveq", "state": "proposed", "operation": "apply-config",
          "release": "rel_fgqvcvz3ck7h7234ljgdbzsj6m", "approvalCurrent": null,
          "createdAt": "2026-11-18T10:40:31Z", "expiresAt": "2026-11-19T10:40:31Z"},
 "operation": null,
 "rolloutHeldBy": null,
 "hostnameHeldBy": null,
 "step": "awaiting-approval"}
```

A machine's `pendingConvergence` is `true` exactly when it has a `Desired`
release and no `Applied`, or a `Desired` release whose artifact's
configuration digest differs from its `Applied` digest and publication did not
record that the release equals the artifact with that digest in content (API
revision 49, below); with no `Desired` it is `false`. It compares digests,
never release identifiers: after an adoption the
`Applied` digest is the import base's (execution-recovery.md §6.3), so an
adopted machine whose release compiled other bytes is pending although
`desired` and `applied.release` name the same release. Neither digest is
served (choice §17.38). It is also `true` (§3.2.2, API revision 37) when
the `Desired` release's import base for the machine is a thinned revision other
than the `Applied` release's import base, whatever the digests.

A machine's `contentEqual` (API revision 49, choice §17.87) is `true` exactly
when its `Desired` release's artifact differs in bytes from its `Applied` one
and `release_machine.content_equal_applied`, the `Applied` configuration digest
that publication found the release equal to in content (compilation §6 step 8,
choice §16.47), equals the machine's `Applied` digest now. Then
`pendingConvergence` is `false` (the verdict needs the same import base as the
`Applied` release's, so the thinned-base clause above cannot also hold), and the machine's `Applied` release and digest, its drift record and
every read-back stay what they were. The stored digest is never served. It
follows `Applied`: when an apply moves `Applied`, the stored digest no longer
equals it, and `contentEqual` reads `false` and `pendingConvergence` is again
the comparison of digests. A `Desired` release published before the column
reads `null` there, so it is never content-equal.

A machine's `applied.importBase` is the identifier of the import base revision
of its `Applied` release (§3.2), so a client reaches that revision's summary
(`GET /import-base-revisions/{id}`, §9.2) from the machine with the one read it
already makes. Both machine reads answer it from the same join, one row per
machine, and it is an identifier only: the revision's digests stay unserved.

A machine's `openDrift` is its open drift record (execution-recovery.md §6.1,
choice §10.35), or null: `{"revision", "observation", "lastObservation",
"lateLanding"}`, the revision of its opening timeline entry, the observation
that opened it, the latest one recorded on it and the operation that latest
observation may be a late landing of, or null. Its digests are not served.

A machine's `runningTalos` (API revision 74) is `{"version", "at"}`: the Talos
version the machine answered and the time of that observation, or null where no
observation has read a version. The observation is the one of the highest basis
(execution-recovery.md §4.1) that read the version, whatever its purpose, so a
newer read that got no Talos version does not hide it, and it need not be the one that
`observed` names. It is what the machine's endpoint answered: the observation's
identity is not compared with the machine's here, so a read that another node
answered at that endpoint counts too. The read gives no judgement on the version
and starts no read of the machine. A server of an earlier revision leaves the
member out, which is not null, and the clients then show no running Talos
version and no count per minor version.

**A machine's position** (API revision 6, served since
[ginsys/bronzeward#879](https://github.com/ginsys/bronzeward/issues/879);
before it a client read the separate lists, which can disagree, operator
experience §2.3 and its gap G18,
[ginsys/bronzeward#868](https://github.com/ginsys/bronzeward/issues/868)).
`GET /machines/{id}/position` answers where one machine stands in import,
publish, plan, approve and apply, with every member read in one snapshot. A
client that drew the same answer from `GET /ingestions`, `GET /plans` and
`GET /operations` would read them at different moments, and an operation that
moves between two such reads can be missing from all of them. The route takes
no query, is not paged and carries no ETag. It is `404 not-found` for an
unknown machine, and every refusal that applies to a read applies to it
(§9.1, §12.2). The answer has these members:

| Member | Content |
| --- | --- |
| `machine` | The body `GET /machines/{id}` answers, from the same snapshot. |
| `ingestion` | The machine's newest live ingestion (`held`, `paused` or `resumed`, as a read treats the claim, so one past its expiry is `abandoned`, not live); with none live, its newest ingestion of any state; else null. Newest by `createdAt`, then identifier. Members `id`, `kind`, `state`, `draft`, `operation` and `createdAt`, as the ingestion resource names them, and `leaseLapsed`: `true` when the claim is `held` or `resumed` and its lease has lapsed at the snapshot's clock reading. A transient claim past its lease reads `abandoned`, so this is an encrypted claim whose runner stopped and which waits for a takeover or an abandonment (compilation §3.4); otherwise `false`. |
| `draft` | The draft that ingestion names, as `id`, `state` (`open`, `published` or `discarded`) and `revision`; null when `ingestion` is null. |
| `plan` | The newest plan of the machine that reads `proposed` or `approved` at the snapshot (expiry and a revoked approving identity are evaluated as for any plan read, §8.1) and that would pass comparison 2 of a commitment against the machine now (execution and recovery §3.2 item 2), newest by `createdAt`, then identifier; null when there is none. The comparison names three terms that move with the machine, and a plan whose bound value differs on any of them can never commit, so the read does not pick it: the machine's assignment revision, its baseline revision (advanced by an adoption or another operation's completion, so the second of two approved plans is dropped once the first completes) and its `Desired` release (a plan bound to no `Desired` matches a machine with none, as a first adoption does, and an `apply-config` plan is for the `Desired` release it bound). It is the plan's own bound values that are compared: an `adopt` plan's adopted `release` is free of `desired`, so a first adoption with no `Desired` still has its plan picked. The three terms explain the comparison and the comparison decides: if it gains a term the read follows it, so the read never shows a plan the commitment refuses on these grounds. A plan that went stale disappears from the answer and the step falls to the machine's own fields, `needs-plan` where that applies, without saying that an approved plan went stale; the plan still lists under `GET /plans`. A `committed` plan is never picked: its state is final and says nothing of its operation. An `adopt` plan that a refusal entry on the machine names (execution and recovery §6.3: a refused adoption ends its attempts and a new plan is the retry) is not picked either, though its state stays `approved`; a refusal entry on an `apply-config` plan does not exclude it, since that plan is attempted again. A plan the drift gate can never admit is not picked either (execution and recovery §3.2; the commitment's scope gate): while a drift record is open on the machine, only a plan that binds that record is picked (a revert or a drift adoption), and while none is open, only a plan that binds none, so an ordinary plan approved before the drift opened, or one binding a record since closed, reads as no plan and the step is `drift-open` or by the machine's own fields. Members `id`, `state`, `operation` (the plan's kind, `apply-config` or `adopt`), `release`, `approvalCurrent`, `awaitsApplyStart`, `applyWindow`, `createdAt` and `expiresAt`. `awaitsApplyStart` is `true` while a person's current approval of an `apply-config` plan waits for its start (§8.1). `applyWindow` is the window the plan's apply was started with, `from`, `until` and `state` (`before`, `open` or `closed`, at the snapshot's clock), null when the start gave none (API revision 45); for a plan a windowed standing rule approved it is the rule's occurrence open at the snapshot's clock, else the next to open, with `closed` for one that opens no earlier than the plan's or the rule's expiry (API revision 46, §10.3.3 "A rule's window"). `approvalCurrent` is `true` when the plan's approval was recorded in the current epoch, `false` when it is from an earlier one (§8.1: such a plan stays `approved` but cannot commit until approved again), and null while the plan has no approval. |
| `operation` | The `apply-config` operation that holds the machine scope (state `committed`, `sending`, `verifying` or `unresolved`), as `id`, `kind`, `state`, `plan` and `createdAt`, or null. At most one exists: the machine-scope unique index of the schema allows one. An `adopt` operation is created `completed` and never holds the scope (§8.1). |
| `rolloutHeldBy` | The operation that holds the machine's cluster rollout scope when it belongs to another machine, as `id` and `machine`, or null. At most one exists, as the rollout-scope index allows one. It says why an approved plan is not dispatched yet. |
| `hostnameHeldBy` | The other machine of the cluster whose `Applied` release holds the node name the `plan` member's release gives this machine and this machine's own `Applied` release does not (execution and recovery §3.2 comparison 6a), as `id` and `name` (null when it has none), or null. It is null unless `plan` is an `apply-config` plan, and null where either `nodeName` is null (not compared) or not recorded (§9.3). When several machines hold the name, the one with the lowest identifier. It is computed by the gate's own rule from the same snapshot, never read from a refusal entry, so it also says a plan waits before any commitment was tried. It says why an approved plan is not dispatched yet, and it names no hostname value. |
| `step` | One value of the closed list below, chosen by the first row whose facts hold. |

`step` is decided by the facts of the same answer, in this order, and the first
match wins:

| `step` | Chosen when |
| --- | --- |
| `operation-unresolved` | `operation` is not null and its `state` is `unresolved` |
| `operation-in-flight` | `operation` is not null (its `state` is `committed`, `sending` or `verifying`) |
| `awaiting-apply` | `plan.awaitsApplyStart` is `true` (API revision 43) |
| `awaiting-window` | `plan.state` is `approved`, `plan.approvalCurrent` is `true` and `plan.applyWindow.state` is `before`: the plan is started, or approved by a standing rule with a window, and waits for its window to open (API revision 45; a rule's window, API revision 46) |
| `window-closed` | `plan.state` is `approved`, `plan.approvalCurrent` is `true` and `plan.applyWindow.state` is `closed`: the window passed before the plan was committed, and it is not; for a standing rule's window, none opens before the plan or the rule expires (API revision 45; a rule's window, API revision 46) |
| `awaiting-dispatch` | `plan.state` is `approved` and `plan.approvalCurrent` is `true` |
| `awaiting-approval` | `plan` is not null (it is `proposed`, or `approved` with `approvalCurrent` `false`) |
| `import-paused` | `ingestion.state` is `paused` |
| `import-stalled` | `ingestion.state` is `held` or `resumed` and `ingestion.leaseLapsed` is `true` |
| `import-running` | `ingestion.state` is `held` or `resumed` |
| `draft-to-publish` | `ingestion.state` is `released` and `draft.state` is `open` |
| `drift-open` | `machine.openDrift` is not null |
| `needs-plan` | `machine.desired` is not null and (`machine.applied` is null or `machine.pendingConvergence` is `true`) |
| `not-handed-over` | `machine.desired` is null and `machine.applied` is null |
| `no-step` | none of the rows above. It claims nothing: not "nothing to do" and not "unchanged" (operator experience §2.3) |

Nine cases fix the order, and each has its own test in the implementing
change:

- A `committed` adopt plan whose operation is `completed`: `plan` is null (the
  plan is final) and `operation` is null (an `adopt` operation never holds the
  scope), so the machine falls through to `needs-plan` or `no-step` by its own
  fields. The plan's state never says "in flight".
- An operation that moves from `sending` to `verifying` while the read runs: the
  snapshot holds exactly one of the two states, so `operation` is never null
  while the scope is held and never names both.
- An `approved` plan from an earlier epoch: `awaiting-approval`, not
  `awaiting-dispatch`.
- An open drift record with a live drift-adoption ingestion: `import-running`,
  `import-stalled` or `import-paused`, before `drift-open`.
- An approved ordinary `apply-config` plan, current and unbound, with a drift
  record opened on the machine since: `plan` is null, so the step is `drift-open`,
  and a revert plan that binds that record is picked and reads `awaiting-apply`, `awaiting-dispatch`
  or `awaiting-approval` by its own state.
- An encrypted claim whose lease lapsed: it stays live until its absolute expiry
  (compilation §3.5), so its `state` still reads `held` or `resumed` and the step
  is `import-stalled`, never `import-running`, until a takeover or an
  abandonment changes it.
- An `approved` adopt plan whose adoption a refusal entry ended: `plan` is null,
  so the step is never `awaiting-dispatch` for work that will not run; the
  machine reads by its own fields (`needs-plan` for a machine with a `Desired`
  release and no `Applied`), and the operator makes the new plan that execution
  and recovery §6.3 requires.
- A first adoption: a machine with no `Desired` and no `Applied`, and an `approved`
  adopt plan that bound no `Desired`, with a current approval: `plan` is picked
  (its bound values equal the machine's), so the step is `awaiting-dispatch`,
  never `not-handed-over`; an adopt plan whose adopted `release` differs from the
  machine's `desired` is picked on the same ground.
- Two plans approved for one `Desired` release, one of which then commits and
  completes (it reads `committed` and the machine's baseline revision advances):
  the other still reads `approved` and bound the baseline revision from before the
  completion, so it fails the comparison, `plan` is null and the step falls to the
  machine's own fields, with nothing said of the stale plan.

`machine.frozen`, `machine.scopeState`, `rolloutHeldBy` and `hostnameHeldBy` come
from the same snapshot, so a client that says why an approved plan waits reads
one answer, and the reason depends on `plan.operation`. An `apply-config` plan is
held until its apply is started (`awaitsApplyStart`, §8.1) and until its window opens (`applyWindow`), by a frozen machine, by a `scopeState` other than `normal` or `released`
(and, in recovery mode, other than `released`; execution and recovery §7.4), by
`rolloutHeldBy` and by `hostnameHeldBy`.
An `adopt` plan is held only by the machine scope (the `operation` member) and
by the scope-state and recovery-mode rule: a freeze, another machine's
rollout holder and another machine's node name do not stop an adoption
(execution and recovery §6.3). A client
treats a `step` value it does not know as `no-step`: a later revision may add a
value (§9.1, additions are never breaking).

**Consistency.** Every member and the time-evaluated states in them (plan
expiry, a claim past its lease or its absolute expiry) come from one snapshot
and one clock reading, taken when the read starts. One `REPEATABLE READ`
transaction does this, as publication's step 1 does (§6.1); it and
`GET /recovery` (§9.2) are the read routes that leave rule 3 of §5's default. It writes nothing, but it is not
declared read-only as publication's is: it first reads the installation state
with the share lock every read takes (`SELECT … FOR SHARE`), and a read-only
transaction refuses a locking read. The snapshot starts with that first
statement, before the statement has the lock. Once it holds the lock, the epoch
cannot change under the read; where an epoch change committed while the
statement waited, the locking read fails serialization instead of reading on
with a stale snapshot, and the retry below takes a fresh one. The headers `Bronzeward-Epoch`
and `Bronzeward-Recovery-Mode` name the epoch that snapshot read (§9.1). The
read decides nothing: a client that acts on a position, creating or approving a
plan, is still held by the server's own comparisons (execution and recovery
§3), so a position that went stale costs a refusal and never a wrong write. A
serialization failure of the snapshot's transaction is retried whole, at most
three times after the first attempt, four attempts in all as rule 5 allows a
deadlock, then answers `503 transient-conflict`; no answer mixes two snapshots.

**Cost.** The route needs no new column, view or lock. Each member is one
lookup, and the two scope members use the unique indexes that enforce the
scopes. Whether the plan and ingestion lookups by machine need an index of
their own is for the implementing change to measure; this contract states no
figure. The implementing change adds the route to `api/openapi.yaml` and its
row to the revision table in the same change (§9.1).

`source` is `machine` to read the configuration from the node, at the
machine's Talos endpoint with its cluster's Talos access (§3.3), or `document`
with the text in a `document` field. `kind` is `import`, or `drift-adoption`
for a machine with an open drift record, whose source is `machine` only; with
no open record it is `409 conflict` (execution-recovery.md §6.3, choice
§10.37). The ingestion resource is its staging
claim as a read treats it (compilation §3.5): `state` is `abandoned` once the
claim is past its absolute expiry, or a transient one past its lease, whether
or not the sweep has written it. It never carries the owner string, the
payload or its digest. `POST /ingestions/{id}/abandonments` takes `{}` and
answers 200 with the resource; a claim already `released` or `abandoned`, as
a read treats it, is `409 conflict`. `POST /ingestions/{id}/takeovers` takes
`{}` and answers 202 with `{"operation": "<op identifier>", "ingestion":
"<ingestion identifier>"}` and a `Location` at the operation; a claim that is
transient, `paused`, ended as a read treats it, still leased or of an earlier
epoch is `409 conflict`, and nothing changes.

`POST /ingestions` takes an optional `"review": true` (default `false`), which
requests the operator review of compilation §3.6; with `"staging":
"transient"` it is `422 validation-failed` with `"rule":
"review-needs-encrypted-staging"`, before any claim exists. The ingestion
resource then carries `"review": "pending"` or `"continued"` (`null` when not
requested), and its `state` is `paused` while the change awaits the operator:

```http
GET /api/v1/ingestions/ing_4ycffhy7bf4o2w6pz5b4r75hmu/review

HTTP/1.1 200 OK
Cache-Control: no-store

{"ingestion": "ing_4ycffhy7bf4o2w6pz5b4r75hmu",
 "document": "machine:\n  type: worker\n  token: !bwref machine/token\n  files:\n    - path: /var/etc/agent.conf\n      content: <value>\n",
 "declarations": {"references": {"machine/token": {"kind": "string", "version": 1}},
                  "embedded": []}}

POST /api/v1/ingestions/ing_4ycffhy7bf4o2w6pz5b4r75hmu/marks
Idempotency-Key: 00000000-0000-4000-8000-000000000104

{"marks": ["doc[0]/machine/files/0/content"]}

HTTP/1.1 202 Accepted
Location: /api/v1/operations/op_f6hekztxvswfhzqoe2wbyqnbtq

{"operation": "op_f6hekztxvswfhzqoe2wbyqnbtq",
 "ingestion": "ing_4ycffhy7bf4o2w6pz5b4r75hmu",
 "generation": 2}
```

`<value>` stands for the unmarked text the review shows. The review answers
the staged sanitized document and its declarations (the draft-update body's
form), never the baseline, a generation path or the digest. A claim not
`paused`, as a read treats it, is `409 conflict`; a decryption failure is
`503 dependency-unavailable` and an integrity failure `500 internal-error`,
neither changing the claim. A mark takes 1 to 1024 compilation §2.2 paths, each
a JSON string; a path that does not parse, or is not the text that was sent
(a lone surrogate escape or malformed UTF-8, which a JSON decoder turns into
U+FFFD), or holds U+FFFD or U+0000, is `422 validation-failed` naming its
position in `marks`, never its text, before any change. `marks` is the keyed
member (§7.1), which the canonical transform that refuses such text in other
members never sees. A mark or a continuation (`{}`) on a claim not `paused`, past its
absolute expiry or of an earlier epoch is `409 conflict`, and nothing changes;
otherwise it answers 202 at once, a mark's body naming the owner generation it
took, which its run's events carry, and the ingestion's events show how the run
ends (§8.3): `paused` again, `mark-refused` with the claim `paused`,
`succeeded` after a continuation, `failed`, or `resume-failed` with the claim
`held` to its lease and the operation `running`, taken over after that lease
(compilation §3.6 item 6). A continuation whose draft moved fails the operation `412
precondition-failed`, and one whose draft is no longer `open` (a discarded
draft, whatever its revision) or has a `queued` or `running` publication fails
it `409 conflict`, each abandoning the claim (T1).

`scopeState` is `normal`, or one of
execution and recovery's recovery scope states while recovery mode is in
effect.

A release answers its renderer and contract record (compilation §10.2) and,
per source, the head, the revision the release left it at (`null`: removed)
and the head revision; per machine, the mode it was validated in and its
review route. A machine of a release also answers its `hostname`: `source`,
one of `machine-name` (filled from the machine's name), `configuration` (the
configuration sets one), `none` (nothing sets one: the configuration has no explicit
hostname, and either the machine has no name, with or without the legacy
stable-hostname feature, or its configuration says `auto: off`) or `legacy-stable` (the
configuration sets the legacy stable-hostname feature and no explicit hostname,
on a machine that has a name, so no name is used; a feature held in a secret
reference counts as set whatever its value, so the source never tells it) or `unrecorded` (a release made before revision 15,
whose hostname source was never recorded: it is no confirmed absence, and
the migration gives every such release that value by a column default, never
an `UPDATE`, since `release_machine` is immutable), and,
for `machine-name`, `name`, the name used **(choice §17.44, API revision 15)**.
The member also answers `nodeName`, a string or `null` **(execution and recovery
choice §10.39, API revision 18)**: the Kubernetes node name the release gives the machine, derived as
compilation §6.1 item 6 states it, for every `source` that sets a hostname
(`machine-name`, `configuration`). On a release made after the revision it is
`null` for a source that sets none (`none`, `legacy-stable`) and wherever any input to the name,
the hostname or the `registerWithFQDN` value that decides whether the first
label alone is used, is attributed to a secret reference (compilation §8.1) or
is a scalar the review redacts by value (compilation §8.3, the value means,
which matches a resolved secret of any length, below the six bytes that step 7
refuses as a literal). A composition whose review is withheld in whole
(compilation §8.3: a token that names a reference whose name equals a value
form) is never published: the Kubernetes version is read from the redacted
configuration, so publication refuses it, `422` with rule `kubernetes`. So
`nodeName` is non-null only where the review shows every
input to the name as a literal, never derives from a secret and is never more
than the review shows, and a `null` is never compared: `null` means **not compared**. The member is absent,
which means **not recorded**, on every release made before the revision, one
with source `unrecorded` included, and that rule comes before the value rules
above: a
`node_name_recorded` column, `NOT NULL DEFAULT false`, is set true by every
release made after it, never by an `UPDATE`, as `unrecorded` is. A reader can
so tell "not recorded, made before the revision" from "not compared, a secret
or a redacted value as an input, or nothing set";
neither is ever compared, and a release with source
`machine-name` that has no `nodeName` recorded is still compared on its
recorded `name` by publication (compilation §6.1 item 6). Any role reads it with the record, as it reads
the redacted review (route table, §9.2; a hide withholds the review's configuration and provenance, not
this record, §3.2.1): the review shows a literal hostname,
since the machinery marks no hostname secret (`pkg/machinery` v1.14.5, as read
then, and so in v1.15.0, the version the build pins), except where the path or value means redacts it,
and in that case `nodeName` is `null`, so it follows the review's
read rule and adds the same literal in derived form, never more. A later
machinery pin is a re-read of that list. The stored value
outside that enumeration is `500 internal-error`, as a provenance record is. It
is a fact about the release and never read again from the machine, whose name
may have changed since. `GET /releases` lists releases in identifier order, each as the
item read answers it. The review answers the redacted configuration and the
provenance records publication stored (compilation §8.2, §8.3, §11), never
traced again; neither to a caller a hide leaves out (§3.2.1). Each record carries §8.2's fields alone: `reference`,
`version`, `encoding` (absent when none), `member` (absent for a scalar
reference), `source` (the import base or fragment revision, or the own text
(§11.1), the SHA-256 of
its stored sanitized text as `digest`, the occurrence's redacted `path`, and
`occurrence`, its position among its source revision's occurrences, never
below 0)
and exactly one outcome, `output` (the redacted output path) or
`overriddenBy` (the overriding fragment revision or own text, and its `digest`). A stored
record with any other field, a `null`, a field name in another case, an
encoding outside compilation §5.2's enum, a reference outside its grammar or
a path that is neither a compilation §2.2 path nor `<redacted>` whole (§8.3)
is never forwarded: the read is `500 internal-error`. A configuration that could not be redacted is `null`, with a
`notice` saying so. No release read carries a ciphertext, an artifact or
configuration digest or the release digest; a release that does not cover
the machine is `404 not-found`.

Entering recovery mode, which names the restored backups (§12.2):

```http
POST /api/v1/recovery/entries
Idempotency-Key: 3a9f0d71-c6e2-4b85-8f14-72d0b5a9e6c3

{"restored": [
   {"family": "database", "backup": "pg-2026-09-25T02:00Z",
    "takenAt": "2026-09-25T02:00:00Z"},
   {"family": "provider", "backup": "bao-2026-09-25T02:30Z",
    "takenAt": "2026-09-25T02:30:00Z"}],
 "stoppedAt": "2026-09-25T03:00:00Z",
 "reason": "database restored after storage failure"}

HTTP/1.1 201 Created
Location: /api/v1/recovery
Bronzeward-Epoch: ep_53wiltmcac6xxdggvgg7zcoh5y
Bronzeward-Recovery-Mode: true
```

Recording an identity revocation (§10.4) by `admin`, naming a subject
of the configured issuer that never signed in; the operator listed it in
`deniedSubjects` first:

```http
POST /api/v1/identity-revocations
Idempotency-Key: 3f1d7c52-8a64-4e0b-b2c9-6e5a1f0d8b47

{"iss": "https://idp.example", "sub": "h-all", "reason": "left the team"}

HTTP/1.1 201 Created
Bronzeward-Epoch: ep_bqeknkmarvikuy7ofil2okekgi

{"identity": "idn_gq5mhfqgf6rkwdkelynnhahifa",
 "revokedBy": "idn_vrvke5r5apullj3n5t3dhiwbpm", "role": "admin",
 "reason": "left the team", "act": "act_e6akeffm47l5knthcpqf4ot6yi",
 "epoch": "ep_bqeknkmarvikuy7ofil2okekgi", "at": "2026-09-29T10:00:00Z",
 "deniedSubjectsListed": true,
 "note": "A database restore can remove this revocation. ..."}
```

The identity is named by `identity` (an `idn` identifier) or by `iss` and
`sub`, never both; `reason` is required. A second revocation of one identity is
`409 conflict`: a revocation is permanent.

Revoking the approval of the planning example, then cancelling another plan
that its creating automation identity no longer wants (T5b, T11):

```http
POST /api/v1/approvals/apr_2ztr33rjgnabf5zxbwwf7c47vy/revocations
Idempotency-Key: 00000000-0000-4000-8000-000000000251

{"reason": "wrong release"}

HTTP/1.1 201 Created
Bronzeward-Epoch: ep_bqeknkmarvikuy7ofil2okekgi

{"approval": "apr_2ztr33rjgnabf5zxbwwf7c47vy",
 "plan": "pln_f645lvrsgsehfn6fuboigpcawy",
 "machine": "mch_tqhcznunhyle4hnxru5hkt35uq",
 "revokedBy": "idn_vrvke5r5apullj3n5t3dhiwbpm", "role": "warden",
 "reason": "wrong release", "act": "act_q3o7vyzlgxk4bhwdj2ma5tnc6e",
 "epoch": "ep_bqeknkmarvikuy7ofil2okekgi", "at": "2026-09-26T20:31:47Z"}

POST /api/v1/plans/pln_n7gx2cbqkw4ewzr5tdvyl3oh6a/cancellations
Authorization: Bearer <automation token>
Idempotency-Key: 00000000-0000-4000-8000-000000000252

{"reason": "superseded by a newer release"}

HTTP/1.1 200 OK
Bronzeward-Epoch: ep_bqeknkmarvikuy7ofil2okekgi

{"plan": "pln_n7gx2cbqkw4ewzr5tdvyl3oh6a",
 "machine": "mch_tqhcznunhyle4hnxru5hkt35uq",
 "cancelledBy": "idn_5u4k6llt7jsktfhcfv35xmdetu", "role": "publisher",
 "reason": "superseded by a newer release", "act": "act_w5ufk2hn6yjs3dqc7lxbor4mze",
 "epoch": "ep_bqeknkmarvikuy7ofil2okekgi", "at": "2026-09-26T20:33:05Z"}
```

Both bodies carry `reason`, required, not blank and at most 1024 bytes. A
cancellation's may also carry `onlyUnapproved` (a boolean, default false; API
revision 43): with `true` only a plan that reads `proposed` is cancelled, and
one that reads `approved` or `committed` is `409 conflict` naming its `state`,
with nothing recorded. A client sends it when it cancels plans of its own that
nobody wants any more, so that it never takes back a plan somebody approved
meanwhile. Anything else is `400 invalid-request`. Neither act has a read route of its
own: the revocation answers no `Location`, and both are read through the plan
(§8.1) and the machine's timeline. The revocation is recorded for any approval
not already revoked, a second one being `409 conflict`, and moves the plan to
`revoked` only as T5b says (§5); the first plan above now reads `revoked` at
revision 3. A cancellation is recorded for a plan that reads `proposed`,
`approved` or `committed`: the first two become `cancelled`, the approval
cleared, while a committed plan keeps its state, a second cancellation of it
being `409 conflict`, and the cancellation reaches
its operation as execution and recovery §3.3 says. `role` is the role the act
was recorded under (§10.3).

### 9.4 Errors

Errors are `application/problem+json` (RFC 9457) **(choice §17.14)**. `type`
is `urn:bronzeward:problem:<code>`; `detail` names resources and paths, never a
value; `instance` is the request's identifier, also written to the server log
and sent as `Bronzeward-Request-ID` (§9.1), or, in a failed operation's
`error`, the operation's.

```json
{
  "type": "urn:bronzeward:problem:stale-input",
  "title": "An input changed after it was read",
  "status": 409,
  "detail": "Publication refused: 1 input(s) moved.",
  "instance": "op_zcfwgr7trb76z3zmsndrnk5mcm",
  "conflicts": [
    {"head": "frg_rgkebwvneg6mxhid62gec5difi", "expected": 3, "actual": 4}
  ]
}
```

A `stale-input` conflict names a head by its identifier, with head revisions
as integers: the draft's base, or the compilation snapshot's for a head used
unchanged, and the one T3 read under its lock; `"absent"` for a name the draft
introduces. An adoption (§3.1.1) is named by its shared head's identifier with
`"scope": "adoption"`, `expected` and `actual` the cluster's adoption counters;
T3 locks it at that head's place in the id order, after the head where it locks
both. It names a machine by its identifier, with import base revision
identifiers, `"absent"` where there is none. A machine whose name moved
since the snapshot (§4.2, the fourth form, **choice §17.45**) is named by its
identifier with `expected` the name the snapshot read and `actual` the name
now stored, each a string or `null` for a machine with no name on that side
(never the word `"absent"`, which the name grammar permits). A draft keeps only the base
counter, not the ETag token, so the token is not named.

| Status | Code | When |
| --- | --- | --- |
| 400 | `invalid-request`, `cursor-invalid` | malformed body (a Talos endpoint outside §3.3's grammar included), unknown field, a plan value out of range (§9.3), bad cursor |
| 401 | `unauthenticated` | no credential, or one that fails §10's token checks (a revoked or denied subject is `403 identity-revoked`); with `WWW-Authenticate: Bearer error="invalid_token"`. The one cause it names: a token that passed the signature, issuer, audience and time checks and lives longer than the server accepts carries `maxTokenLifetimeSeconds` (client contracts §9.6, API revision 51) |
| 403 | `forbidden` | no qualifying role; the body names the roles that would qualify, and for a plan's cancellation by a `publisher` that did not create it, the plan; or a service with such a role lacks the permission the route or the supply needs, and the body names it in `permission`, or in `permissions` where any one of several would do (§10.3, §3.4) |
| 403 | `identity-revoked` | the principal was revoked (§10.4) |
| 404 | `not-found` | no such resource or route |
| 409 | `stale-input` | a publication input moved, or a name the draft introduces was introduced first (§4.2); also T3 refusing missing, misbound or superseded publication evidence, including changed endpoints and higher-basis unread or contradicting observations (§6.1.1) |
| 409 | `conflict` | the resource is in a state that refuses the act (a published draft: a publication request's refusal also names its release, and the refusal of a draft update, a removal or a discard names the draft only; an update or discard of a draft with a `queued` or `running` publish operation, which the body names (§3.1); a plan that is not `proposed` and not awaiting re-approval in the current epoch, or whose expiry passed before the approval's time, the body naming the plan and its state (`expired` for the latter); a second approval in one epoch; a revocation of an approval already revoked, naming the approval; a revocation of an approval rule that has a recorded end (§10.3.3); a cancellation of a plan that reads `revoked`, `cancelled` or `expired` at the time read after the act-order lock, or of a committed plan whose cancellation is already recorded, naming the plan and that state; a draft entry retry while the first request's claim is live (§7.2); an ingestion for a draft revision that has one `running` (§7.3); an inventory request for an SMBIOS UUID or Talos node ID already recorded, naming its machine, or for a Talos cluster ID already recorded, naming its cluster (§7.3); a key whose record is from an earlier epoch (§7.2); an entry whose key has a record other than this recovery start's own entry (§12.4); a second entry in one recovery start (§12.2); a publish operation whose draft is no longer `open` at the revision it bound, naming the draft, or whose draft revision has a release with other content, naming it (§6.2); a draft write that takes a base from a head and does not name that head's current revision in `baseRevision`, with `rule: stale-base`, naming the draft, the `name` or `machine` and the `head` where there is one (§3.1); a draft write that takes the cluster's adoption counter as a base and does not name the revision that adoption holds now in `adoptedRevision`, with `rule: stale-base` and `scope: adoption`, naming the draft, the `name` and the shared `head` (§3.1.1); a publication request, or a publish operation, for a cluster that a later release saved, with `rule: saved-cluster` (§11.1)) |
| 409 | `machine-identity-mismatch` | the error of a failed `ingest` operation: its `source: machine` read reached a node whose identity key is not the machine record's or whose Talos cluster ID is not its cluster record's, whose identity read failed, or whose SMBIOS UUID is absent for a machine recorded by one or present for a machine recorded by node ID (§3.3); its claim is abandoned and nothing read is kept. The body names the machine and, when the node's identity differed, a `cause` member with the field: `smbios-uuid`, `node-id` or `cluster-id`, a closed set of field names and never a value. A failed identity read has no `cause` member |
| 409 | `ingestion-abandoned` | the error of a failed `ingest` operation whose staging claim was abandoned: by an operator's abandonment, by the sweep at the claim's absolute expiry or, under transient staging, at its lease lapse, by an ingestion start of the same draft revision once the claim is due, by a takeover with nothing to decrypt, or by recovery-mode entry (§8.2); the generations it created are orphans (§6.4) |
| 409 | `recovery-mode-entered` | the error of a failed `publish` operation that was `queued` or `running` when recovery-mode entry committed (§8.2, §12.2); nothing it compiled was published |
| 409 | `name-in-use` | a machine name that another machine of the cluster holds (`POST /machines`, `POST /machines/{id}/names`, §3.5); the body's `machine` names that machine |
| 409 | `scope-busy` | an assignment change, or a thinned import base entry (§3.2.2), while an operation holds the machine scope |
| 409 | `recovery-mode-active` | an act refused on a scope still pre-restore unaccounted, a publication changing the assignment of a scope not released in the current epoch, or any request but liveness and entry under the recovery-start flag before entry, and plan creation, approval, the writing of an approval rule or unfreezing under it after entry (§12.2); only a scope refusal's body carries a `scope` member; a refusal by the recovery-start flag concerns no scope and carries none |
| 412 | `precondition-failed` | `If-Match` does not match |
| 412 | `epoch-mismatch` | `Bronzeward-Expected-Epoch` names an epoch other than the current one and the key has no record (§7.2); the body's `epoch` names the current one; nothing of the request's own transaction was committed, while a draft entry's staging claim, a scope mark's observation or a principal row taken before the refusing lookup stays (§7.2, §9.2, §14) |
| 422 | `validation-failed` | compilation refused the input; paths and rule, never values (compilation §13). An approval rule's body that §10.3.3 refuses, its `detail` naming the member or the foreign identifier. An ingestion whose `machine.ca.key` the signer says does not match the cluster's stored key has the rule `ca-key-mismatch` and names no key (compilation §2.3 step 3a). A known publication identity or running-minor mismatch names the machine, observation, rule and safe cause (§6.1.1). Also a publication refused by T3's re-check: a version's status recorded not before publication began classifying it is not `retained` (dependency monitor §5.2); the body names its `dependency` by provider, object and version |
| 422 | `idempotency-key-reused` | same key, other request (§7.2) |
| 428 | `precondition-required`, `idempotency-key-required` | `If-Match` or `Idempotency-Key` missing |
| 500 | `internal-error` | an unexpected server failure; the body says whether anything was committed or the outcome is unknown, in which case a retry under the same `Idempotency-Key` answers it (§5 rule 6) |
| 501 | `not-implemented` | a routed §9.2 route whose handler has not landed yet: routed, authenticated and role-checked, nothing committed. PoC delivery state only; it disappears when every route has its handler |
| 503 | `dependency-unavailable` | the provider is sealed or unreachable, or the process has no provider, or no executor, that the route needs; authentication could not reach the identity provider or the database; or the database failed while the request ran: the installation-state read made once it authenticated (§9.1), its first-use principal row (§10) or the row an identity revocation records or reads for the subject it names by `iss` and `sub` (§10, §10.4), its key's lookup or its own transaction, or a connection lost or refused in a transaction its route runs before its own (§7.2); or the provider refused or could not decrypt a staged envelope for a review (§9.3). A request so answered committed nothing of its own transaction; what an earlier one committed stays (§14). A publication also uses this code for missing or unreadable identity, running version or Talos access (§6.1.1), naming the machine, observation, rule and safe cause; later compiler dependency failures name the dependency (§6.1). Publication commits no release or Desired change on refusal, but its operation, act, events and already recorded observations remain. Ingestion and dispatch Talos access failures use `talos-access-unavailable` |
| 503 | `talos-access-unavailable` | the error of a failed `ingest` operation, or the cause recorded by a dispatch's use-time check or fresh observation that failed on it (execution and recovery §3.1): the cluster's Talos CA key is absent (no first-key act names one, or the signer finds no such path; with no act, the `detail` names `POST /clusters/{id}/first-keys` as the remedy, since only that route records an act and a cluster onboarded before it needs a first key supplied), the version its latest first-key act names is gone (`version-gone`) or was written again since (`version-changed`), the key is unreadable by the signer, unreachable behind a sealed or silent provider, not a usable signer, or the certificate signed from it is refused by Talos, or the machine's Talos endpoint did not answer (§3.3); or the node answered with a machine configuration this server cannot decode, which gives the cause `machine-config-undecodable` (a document kind newer than the server's Talos machinery, or a configuration that a newer machinery no longer accepts; retrying does not help, and the `detail` says to repair the configuration with `talosctl` or to run a release whose library loads it); or, as the answer of `GET /clusters/{id}/talos-access` (§3.3, "Presence"), the read of the key's metadata could not decide: the provider refused the reading identity, answered text that does not parse, or gave the latest version (never a destroyed one, nor one with no `deletion_time`) a `deletion_time` in the same second as its own `Date` or with no readable `Date`, each of those two with `Retry-After: 1` (a client does not read every 503 of this code as a broken key); the body names the cluster or machine, never a value; an ingestion's claim is abandoned and nothing read is kept. A use-time check that fails on the access read and on another dependency at once, as under a sealed provider, reports this code; its timeline entry records each dependency's result (execution and recovery §4.1). A publication observation also retains this code in its unread values, while the publish operation reports `dependency-unavailable` under §6.1.1. It is also the answer of a talosconfig or kubeconfig handout that signed nothing (§3.4), with `cluster` and `cause`, `authority-expired` and `no-kubernetes-ca` among them |
| 503 | `transient-conflict` | deadlock retries exhausted in the request's own transaction, or serialization failure on every attempt of the position read's snapshot (§9.3), or, as the error of a failed `publish` operation, in its T3 (§5 rule 5, §6.2), or, at once and with nothing committed, for a refused machine name whose holder renamed away before the request read it (`POST /machines`, `POST /machines/{id}/names`, §3.5), a request that can be repeated; or, the same way, for a library save during which a draft or another save gave the name its contract (§3.1.3); §14 gives the answer when the deadlock is in a transaction the route runs before the request's own |
| 503 | `epoch-superseded` | the serving process started before the current epoch, so it may issue no ownership (§5.1); nothing of the request's own transaction was committed, while a draft entry's staging claim, or a scope mark's recorded observation or only its `observation-started` entry, or a principal row, committed before it stays (§7.2, §9.2, §14). Its `Bronzeward-Epoch` can name the epoch the entry replaced (§9.1) |
| 503 | `schema-mismatch` | never served: the server does not start (§11) |

An asynchronous operation that fails carries the same problem document in its
`error` field.

### 9.5 The health listener

Added by [ginsys/bronzeward#1597](https://github.com/ginsys/bronzeward/issues/1597).
The API listener may stay on a loopback address behind the server that
terminates TLS, where a probe from outside the host or pod cannot reach it.
The optional deployment setting `health.listen` (`host:port`) starts a second
listener for probes; without it nothing changes. It serves `GET` and `HEAD` of
two paths and answers `404` to every other. Neither path authenticates, reads a
request body or answers one. A request that declares a body and does not send it
is waited on for no longer than the listener's read timeout of 5 s:

| Path | `204` when | Otherwise |
| --- | --- | --- |
| `/livez` | the process is serving. It never reads the database: restarting the process does not repair a database outage | no answer |
| `/readyz` | the database answers within a fixed bound and its schema admits this program (the check `serve` makes, §11 rule 2) | `503` |

A recovery start's readiness does not wait for its entry, since it must be
reachable to take the entry; the schema check and the start condition below
apply to it as to any start. The API listener is unchanged, its own `/livez`
included, and serves no `/readyz`. The health listener is not part of `/api/v1`, so it
moves no API revision.

**Start condition.** With pod sign-in
([ginsys/bronzeward#1596](https://github.com/ginsys/bronzeward/issues/1596)),
`/readyz` also answers `503` until each identity has signed in once, and the
server retries the sign-in without exiting. After that, a sealed OpenBao or a
failed sign-in does not change readiness. With token files there is no such
condition. Beyond it, readiness does not test OpenBao,
the OIDC issuer or a Talos node, and it does not show that an executor loop is
advancing.

Once the server is told to stop, or a listener fails, it stops as §11 rule 10
says, and while the health listener still serves, `/readyz` answers `503` and
`/livez` `204` until that stop is over.

Required verification: with the database unreachable, `/livez` answers `204`
and `/readyz` `503`; with a schema the binary does not serve, `/readyz` answers
`503`; where the binary signs in, `/readyz` answers `503` while one identity
has not signed in, the process keeps running, and it stays `204` when OpenBao
is sealed afterwards; and the health listener answers `404` to every path of
`/api/v1`.
Alternatives: probes on the API listener, which a loopback address puts out of
reach; and `/readyz` on the API listener as well, which would add an
unauthenticated route that reads the database to the address clients use.

## 10. Authentication and authorization

Design: [§13.7](../design/Talos_Configuration_and_Machine_Management_Design.md#137-poc-identity-and-approval-policy),
[§13.3](../design/Talos_Configuration_and_Machine_Management_Design.md#133-enrolment-security).

Every request authenticates; there is no anonymous route besides a liveness
probe that returns no data. The separate health listener (§9.5) serves only
probes. A principal is a human, identified by the OIDC issuer and subject, or a
service identity.

A human's Principal row is created on first use by a mutating request that has
been admitted: authenticated, its role checked (§10.3), and past the checks
that need no transaction (§9.4's `400` and `428`, and the recovery-start
flag's refusals, §12.2). A read, and a request
refused before that point, creates no row; a grant naming a human creates the
row too (§10.6), as do the acts below. When an admitted request's verified
token names an `(iss, sub)` with no row, the handler inserts one in its own
short transaction before the request's transaction:
`INSERT INTO principal (kind, iss, sub) VALUES ('human', $iss, $sub) ON CONFLICT (iss, sub) DO NOTHING`,
backed by a unique index on `(iss, sub)`, then reads the row. Of two concurrent
first requests, one inserts and the other finds the committed row, so both use
one principal. The row starts unrevoked and stores no roles: roles come from
each request's token (§10.3) and from stored grants (§10.6). It records its
creation time. If the request
is then refused inside its transaction, the row stays: it names only a subject
that held a qualifying role, and grants nothing (§14). A
`deniedSubjects` entry is checked from
configuration before the insert, so a denied subject gets no row. An identity
revocation (T5c) naming an `(iss, sub)` that has never signed in creates the
row the same way, then locks it, so a revocation can precede a first sign-in.
That insert skips the `deniedSubjects` check: §10.4 has the operator list a
subject before revoking it, so the check would leave such a subject
unrecordable. The row it creates is revoked by the same request.
A service identity's row is created by the command-line tool with its token
(§10.2). The tool creates the row of the responsible human it records and of
the operator given to it the same way when they have none, with the same
`deniedSubjects` check. No human or automation principal
has an OpenBao identity (design §13.7 item 1, derived).

**A human's display name (choice §17.40).** `GET /principals` (§9.2) serves a
human's `display`, a display name taken from its own access token and kept in
the row's nullable `display` column; `name` holds a service identity's name and
stays `NULL` for a human, and `display` stays `NULL` for a service identity,
whose `service` name serves. The claim is the one `auth.oidc.displayClaim`
names (§10.1); unset, it is `name`, else `preferred_username`. Each admitted
mutating request of a human, once its row is found or created as above and
before the request's transaction, writes the claim's value in a statement of
its own:
`UPDATE principal SET display = $display WHERE id = $id AND kind = 'human' AND NOT revoked AND display IS DISTINCT FROM $display`.
The value comes only from the subject's own verified token, never from a body
or another principal's token. A claim that is missing, empty or not a string,
or holds a NUL character, which a `text` column cannot store, counts as absent:
it writes nothing and refuses nothing, so the stored name stays as it was. A read
writes nothing, so a subject who only reads keeps the name its last mutating
request carried, or none. A row created without the subject's token has no name
until the subject's own admitted mutating request: the token tool creates the
rows of the responsible human and of the operator given to it (above), and an
identity revocation creates a row it revokes at once, whose subject never signs
in again, so that row never has one (§10.4).

The statement updates no key column, so it locks the row `FOR NO KEY UPDATE`,
and only when it writes: a request whose token carries the stored name locks
nothing. That lock does not conflict with the `FOR KEY SHARE` each mutating
request takes on its own principal (§5 rule 5) or with the foreign keys that
reference the row. It waits for a transaction holding the row `FOR SHARE`
(approval, approval revocation, cancellation, the token tool's principal locks)
or `FOR UPDATE` (identity revocation, T5c), and they wait for it. It commits
before the request's own transaction begins and holds no other lock, so it adds
nothing to rule 5's order and no deadlock can include it; a revocation that
commits first leaves the row unwritten. A statement that fails answers
`503 dependency-unavailable` and the request runs no further, as after a
failed first-use insert; a row that insert created stays. If the request is then refused, the name written stays:
it is the subject's own and grants nothing (§14).

**Retention.** A display name is personal data the identity provider supplies.
It is kept only in its principal row's `display` column: no act, idempotency
record, timeline entry, operation event, log line or other body copies it, and
only `GET /principals` and `GET /identities` (§9.2) serve it, from that row. The subject's next changed
value replaces it, and it goes with the row. A restore to an older backup
brings back the name the row held then, or none for a row it lacks, until the
subject's next admitted mutating request (§12.3).

### 10.1 Humans: OIDC

Bronzeward is an OAuth 2.0 resource server. A human's client obtains a JWT
access token from the operator's identity provider and sends it as
`Authorization: Bearer`. Each request is verified on its own, and an event
stream ends no later than its token's `exp` (§8.3); Bronzeward keeps no server
session **(choice §17.16)**:

- signature against the issuer's published keys, asymmetric algorithms only
  (`none` and HMAC algorithms refused);
- `iss` equal to the configured issuer, `aud` containing the configured
  audience, `exp` and `nbf` with at most 60 seconds' skew;
- `sub` present and a non-empty string; otherwise the token is refused `401`;
- `iat` present and no later than `now()` plus the 60 seconds' skew; a token
  without it, or issued in the future, is refused;
- `exp - iat` at most the configured maximum lifetime, default 15 minutes; a
  longer-lived token is refused;
- an access token, never an ID token: a token carrying `nonce` or `at_hash`,
  even as `null`, is refused `401`, and so is one without a non-empty `jti`
  (RFC 9068 §2.2). The test identity provider marks both tokens `typ` `JWT`
  and gives them the same audience, so neither the header type nor `aud`
  tells them apart; there an ID token issued beside an access token always
  carries `at_hash`, and an access token always carries `jti`
  ([ID token record](../design/research/20261026-id-token-as-access-token.md));
- the subject is not revoked or denied (§10.4). A token that passes the
  checks above but names a revoked or denied subject is answered
  `403 identity-revoked`, not `401`.

The groups claim is mapped to roles in deployment configuration (design §13.7
item 2):

```yaml
auth:
  oidc:
    issuer: https://idp.example.test/realms/ops
    audience: bronzeward
    groupsClaim: groups
    # displayClaim: name  # unset: name, else preferred_username (§10)
    maxTokenLifetime: 15m
  roles:
    viewer: [{group: bw-viewers, installation: true}]
    author: [{group: bw-authors, installation: true}]
    publisher: [{group: bw-publishers, installation: true}]
    warden:
      - {group: bw-approvers, installation: true}
      - {group: bw-site-a, clusters: [cl_aaaaaaaaaaaaaaaaaaaaaaaaaa]}  # warden on one cluster
    admin: [{group: bw-recovery, installation: true}]
  deniedSubjects: []    # §10.4
```

`auth.roles` takes those five names and no others. Each entry names a `group`
and a scope, exactly one of `installation: true` and `clusters` (§10.6 "The
mapping"). The server refuses to start with `approver` or `recovery-admin`, and
its message names the replacement, `warden` or `admin`; there is no alias
(§10.3.4, choice §17.62). It refuses a group name written alone, as every
configuration before the scope wrote it, naming the field and both shapes that
replace it: reading it as installation-wide would keep a role the operator
never scoped.

The server reaches the identity provider over https, over plain http to its
own host, or over plain http to a host the deployment lists in
`auth.oidc.plainHTTPHosts` (bare host names, compared exactly). The rule holds
for the issuer URL, for the key set URL its discovery document advertises and
for every redirect: the keys fetched decide whose tokens verify, so listing a
host states that the network to it is protected. A discovery document or
redirect naming an unlisted plain-http host is refused. A plain-http request
goes directly to its host, never through a proxy the environment names
(`HTTP_PROXY`), which would sit on that protected path; an https request may
use one, since the proxy only tunnels its TLS.

A human's granted roles are those the token's groups map to and those of its
active stored grants (§10.6), evaluated per request; its effective roles add
every role below any of them (§10.3.4), on the whole installation or on the
clusters their scopes name (§10.6).
This answers how an identity-provider change reaches Bronzeward (design §13.7,
"not settled here"): a disabled account or a removed group takes effect when
the client's current token expires, within the configured maximum lifetime.
For immediate effect, `admin` records an identity revocation (§10.4).

### 10.2 Automation: Bronzeward-issued tokens

A service identity has at most one valid token (design §13.7 item 1)
**(choice §17.17)**:

```text
bwt_<token id>.<secret>      token id: a tok identifier (§2)
                             secret: 256 bits, base64url
```

Only `SHA-256(secret)` is stored, as design §13.3 requires of enrolment tokens.
An unsalted digest is not a guessing target at 256 bits of randomness; the
guessing concern of compilation §4.1 applies to low-entropy values. The
comparison is constant-time.

The server-side command-line tool, run by the operator with database access,
is the only way to issue, rotate or list tokens, and to revoke one without
revoking its identity; no API route does any of that (design §13.7 item 2).
The one exception, built, is an automation renewing its own token through the
API (§10.3.1, T5d, `POST /identity/token-renewals`).
An identity revocation through the API (§10.4) revokes the identity's token
with it. It:

- creates a service identity with roles drawn only from `viewer`, `author` and
  `publisher`, refusing `warden` and `admin`, and the retired `approver` and
  `recovery-admin` as unknown roles; a check constraint
  refuses them too (design §13.7 item 2). It names at least one role, and may
  name permissions beside them (§10.3.1): `inventory`, `first-key` and
  `key-replacement`, none by default, each given once; a check constraint
  refuses any other name, and a permission never stands in for a role. It refuses a name that a
  `deniedSubjects` entry lists, as the name's unique index refuses it while
  the listed identity's row exists: a restore can remove that row and free
  the name (§10.4);
- records a responsible human principal for the identity
  **(choice §17.18)**, used by §10.5;
- sets a mandatory expiry, default 30 days, at most 90 **(choice §17.17)**;
- rotates by issuing a new token and revoking the unrevoked one, expired or
  not, in the same transaction, so one token is valid at a time. The tool
  keeps the roles, and the permissions, that it is not given, reading them from
  the latest token of the identity; given a permission list it replaces the
  permissions, and `none` clears them. The reissue after a restore (§12.3) is
  such a rotation. The renewal of §10.3.1 is the same replacement run by the API for the caller's own
  identity (T5d): it gives neither, and it reads them, and the lifetime, from the caller's own token
  under the principal lock, not from the latest token. Every tool transaction
  that issues or revokes an identity's token first takes the installation
  state `FOR SHARE` (T5c takes it `FOR UPDATE`), so recovery-mode entry (T9) cannot change
  the epoch between the token's or act's epoch and the commit (rule 5's
  order). It then locks, in id order, the principal row `FOR UPDATE`, the
  lock T5c takes, and each human it records `FOR SHARE`, refusing one that
  is revoked by then; it refuses to issue a token to a revoked
  identity or to one that `deniedSubjects` lists, by identifier or by name,
  the name read from the locked row (§10.4): two
  rotations of one identity serialize, the second replacing the first's
  token, and a rotation racing an identity revocation either precedes it,
  its token then revoked by T5c, or waits and is refused. A partial unique
  index on the owner over unrevoked tokens backs the invariant;
- prints the token once, and writes an act record naming the operator as
  given to the tool.

A token of a lapsed epoch is refused `401` (§10.6, §12.3), and the
token of an identity that `deniedSubjects` lists, by identifier or by name,
is refused `403 identity-revoked` (§10.4). The name is read with the token, in
the same query. A token of a revoked or denied identity is answered that
`403`, a lapsed epoch or not.

### 10.3 Authorization

Each route names its roles (§9.2). The check runs in the request handler
before any transaction, and again inside the transaction for acts whose
validity the database must hold: an approval checks that the approver is not
revoked, with the principal row read `FOR SHARE` (T5a), and an approval
revocation and a plan's cancellation check the same of the acting principal
(T5b, T11).

When a principal holds several roles that qualify for a route, the act is
recorded under the first qualifying role in the route's listed order
**(choice §17.20)**; one person holding several roles still performs each act
under a single named role (design §13.7 item 2). The roles form the ladder of
§10.3.4: each includes every role below it, and a route lists every role that
qualifies, from its lowest up, so the act records the lowest role that admits
it.

A route may name one permission beside its roles, or several of which a service
needs any one (§9.2, §10.3.1). The check finds the first qualifying role as
above, and then, for a service, the permission:
a service that holds a role of the route and lacks the permission is refused `403
forbidden`, naming the route's roles and the permission (`permission`, or
`permissions` where any one of several would do, API revision 22), and a service
that holds the permission and no role of the route is refused for its roles, as
before. The first-key supply asks once more after it has read the stored key,
and its refusal names the one permission that read calls for (§3.4). A
permission never changes the role an act is recorded under and never stands in
for one. A human needs the role only: permissions are a service token's, and a
human holds none. A human-only route refuses a service whatever it holds, and a
service-only route, the token renewal, refuses a human whatever it holds: `403
forbidden`, naming the route's roles and `serviceOnly`.

Human-only routes refuse automation even where a role would allow it:
approval, recovery and identity revocation because automation never holds
those roles (design §13.7 item 2); and ingestion (with its marks, takeover and
abandonment), which require `warden` held by a human **(choice §17.22)**.
Inventory creation, the replacement of a machine's Talos endpoint and name, and
discovery were human only until API revision 21: they now name the inventory
permission, which admits a service that also holds `author` (§10.3.1), and a
human with `warden` (§10.3.4). The first key and the read of whether a cluster
holds one (§3.3, §3.4) were human only until API revision 22: they now name
both key permissions, either of which admits such a service.
Design §13.7 left "which role performs the privileged
ingestion that feeds an adoption" to the owner, who decided it on #20, and
names no role for inventory records. An adoption plan is a plan: a `publisher` creates it, as
every plan (design §13.7 item 2; owner decision 2a on #14), and a `warden`
approves it, as design §13.7 item 3 already says.

A plan's cancellation is checked before any transaction against `publisher`
and the roles above it, since every plan's creator is a `publisher`
(choice §17.22). Whether the caller created the plan is the handler's
check, inside its transaction: `publisher` qualifies only for the plan's
creator, and the act is recorded under the first role in the route's order
that qualifies so (choice §17.20). A `warden` therefore cancels a plan it
created as `publisher` and any other as `warden`; one whose highest role is
`publisher` and that did not create the plan is refused `403 forbidden`, naming
the plan.

`GET /identity` needs no role (decision R1 of
[#277](https://github.com/ginsys/bronzeward/issues/277), by the lead,
2026-10-22 09:50 CEST, under the owner's 2026-10-07 delegation): a credential that maps
to no role is served its own identity with no roles, and every other route
still refuses it. Without it a client could not tell "signed in, no roles"
from a wrong credential. It discloses only what concerns the caller: its own
credential and principal, never another's, and the epoch, which the role
check's `403` already carries (§9.1); it gives no role a capability. Only a
human can hold no role: an automation token names at least one, which the
`roles` check constraint of `automation_token` in
`internal/migrate/migrations/0001_schema.sql` requires (`cardinality(roles) > 0`).
Its permissions are not read here: this read shows roles only. The read records no
act, so no role is recorded for it. Only the role check is skipped: `401`,
`403 identity-revoked`, a recovery start's refusal before its entry (§12.2)
and the refusal of a lapsed token (§10.2) still apply.

Drift **Ignore** is outside PoC scope (execution and recovery, supported
values) and has no route.

### 10.3.1 Automation permissions and standing rules (decided, not built)

Owner decisions of 26 and 27 November 2026 on
[ginsys/bronzeward#1209](https://github.com/ginsys/bronzeward/issues/1209),
and of 29 November 2026 on standing rules
([ginsys/bronzeward#1225](https://github.com/ginsys/bronzeward/issues/1225)),
with their rationale and the options not chosen in design §13.9 and choices
§17.52 to §17.55. **Only the permissions, inventory, cluster key and tokens bullets below are built** (the permission
mechanism: the token column, the tool and the route check; the five inventory routes name the inventory
permission, API revision 21; the two key permissions on the first-key supply and the talos-access read, API
revision 22; the token renewal). The standing approval rules are built too: the record, its routes and
its ends (§10.3.3, API revision 23) and the approval of a plan by rule with its worker restriction (API
revision 24); `bronzewardctl rule` writes, lists and revokes a rule, and no web page does. Every other
item is decided and not built. The route table of §9.2 and the
human-only list above describe what the server does today, and the change that
builds an item below changes them in the same change. What the decisions leave
alone: automation never holding
`warden` or `admin`, human-only import and its review, human-only
recovery and identity revocation, and the server-side tool as the only way to
issue a token to an identity or revoke one. The role ladder (§10.3.4, API
revision 25) has since replaced the five roles and their rows of that time.

- **Permissions, separate from roles (choice §17.52). Built.** A service identity may
  hold permissions beside its roles, none by default. A permission names one kind
  of action. No role grants one, and holding `author` grants none. Grants stay
  installation-wide. There are three: `inventory`, `first-key` and
  `key-replacement`. They are a list on the token row, beside `roles`, which a
  check constraint limits to those names; the roles constraint is unchanged, so
  a token still names at least one role and a permission alone grants nothing.
  The token tool grants, replaces, clears and lists them (§10.2). A route names
  one, or the two key permissions of which either does, and the check of §10.3
  admits a service only with one of those it names beside a role of the route.
  A renewal copies them with the roles (below).
- **Inventory. Built (API revision 21).** A service holding the inventory permission and
  `author` may create clusters and machines, replace a machine's Talos endpoint and name,
  and discover a cluster's members from a key: `POST /clusters`, `POST /machines`,
  `POST /machines/{id}/talos-endpoints`, `POST /machines/{id}/names` and `POST /discoveries`
  name the permission beside `author` and are no longer human only. A human with `warden`
  (§10.3.4) needs no permission. The handlers did not branch on the caller's kind, so their checks
  stay as they were. The restriction of the addresses the server dials
  ([ginsys/bronzeward#1009](https://github.com/ginsys/bronzeward/issues/1009)) was looked at again
  when this was built: the owner's decision of 25 November 2026 stands (no restriction until a
  second author or a hosted setup exists), so any inventory token can start a dial, as a signed-in
  `warden` can.
- **Cluster key (choice §17.53). Built (API revision 22).** Two rights:
  `first-key` supplies a first key and works only for a cluster that has no key;
  `key-replacement` replaces a key, refuses a cluster with none, and is meant
  for a rotation job. One route takes both: it admits a service holding `author`
  and either, and after reading the stored key requires the one that read calls
  for (§3.4). A holder of either reads whether the cluster's key is held
  (`GET /clusters/{id}/talos-access`, §3.3; owner decision of 28 November 2026),
  which the `503` of an unconfirmed supply tells a caller to do.
  **The no-key-yet rule holds under a retried or duplicated upload:** a second
  send of one request, or a concurrent duplicate, stores no second version and
  replaces nothing under `first-key`, and tests of their own show it (§3.4 states
  the residual that any write stores a version, choice §17.51, which a person or
  a replacing service can still meet).
- **Tokens (choice §17.54). Built** as `POST /identity/token-renewals` (§9.2, T5d), no body,
  for `viewer`, `author` and `publisher`, service only. An automation may renew its own token through the
  API. A renewal is the rotation of §10.2 for the caller's own identity: one
  valid token at a time, the same roles and permissions and never more. The new token lives as long as
  the one it replaces (its expiry minus its issue time, never more than the 90 days of §10.2), so a
  token an operator set to 7 days renews to 7 days, and a renewal chain has no cap on its total age
  (owner choices taken by the lead, 28 November 2026, reversible by the owner). A token
  that authentication refuses (revoked, expired or of a lapsed epoch, §10.6) cannot
  renew, and neither can one the operator replaced or revoked after the request authenticated: the
  transaction reads the caller's own token under the principal lock and refuses `401` where it is no
  longer the identity's valid token. The old token is refused from the commit on, with no overlap. The
  new token is shown in the answer once; the idempotency record keeps a `409` "renewed; shown once"
  and an automation that loses the reply waits for the operator, who runs the tool. Issuing a token
  to another identity and revoking one stay with the tool.
- **Standing approval rules (choice §17.55). Built (API revisions 23 and 24).** A person with the `warden`
  role writes a rule in advance, and Bronzeward approves a plan that fits it. A
  rule covers one cluster and one kind of plan, an adoption or an apply without a
  reboot, on a worker, and only where every fragment and profile revision the
  plan composes for the machine is on the rule's list; anything else waits for a
  person. It expires after at most 30 days, is not renewed, and any `warden`
  may revoke it. An approval by rule is not an approval by a service identity:
  automation is still never `warden`. It records the rule, its author, the
  plan, the time and the epoch, as an approval record of its own kind. **A rule
  approves a send only under the worker restriction:** no rule approves, and the
  controller does not send under a rule's approval, a plan whose machine is not a
  worker. Reverts, reboots, drift adoptions, the first configuration of a machine
  from maintenance mode and every control plane change stay a person's. The
  contract is §10.3.3.
- **Selection and admission.** Whoever may edit drafts selects which machines a
  draft configures, a service identity included. A person admits each machine in
  maintenance mode until it has an authenticated channel or hardware attestation,
  and approves its first configuration. No route is specified for either; the
  Phase 2 contract (design §18.3) starts from these decisions.
- **Not part of the standing rules' build** (owner decision, 29 November 2026,
  [ginsys/bronzeward#1225](https://github.com/ginsys/bronzeward/issues/1225)):
  per-cluster limits and admission by allowed IP ranges. Neither has a route or
  a record. The run-by-run reading is §10.3.2.

### 10.3.2 An automated run, step by step

The decisions of §10.3.1 as three runs in order. A row is one step: the route
from §9.2 (a step with no route says so), the identity and right it needs, what
authorizes it, whether a person acts, and its status. **Built** means the route
is served today under the roles, permissions and *human only* marks of §9.2. **Decided, not
built** means §10.3.1 and design §13.9 decide it and §9.2 still reads
otherwise. "Automation" is a service identity with a Bronzeward-issued token
(§10.2). The permissions are `inventory`, `first-key` and `key-replacement`
(§10.3.1); a row says "the inventory permission" or "the first-key right" for
them. The server's refusal is the authority, whatever a client shows. The
status and "Person?" cells of each row say what an automation can do today.

**Run 1: bring an existing cluster under management and keep it current.**

| # | Step and route | Identity and right | Authorized by | Person? | Status; what changes |
| --- | --- | --- | --- | --- | --- |
| 1 | Discover the members from a first key: `POST /discoveries` (reads only, stores nothing, records no act) | Automation with the inventory permission | The permission | No | Built (API revision 21). The route named `author` and human only before; it names the permission and no longer refuses automation. The address limit of [ginsys/bronzeward#1009](https://github.com/ginsys/bronzeward/issues/1009) stays unrestricted by the owner's decision of 25 November 2026 |
| 2 | Record the cluster: `POST /clusters` | Automation with the inventory permission | The permission | No | Built (API revision 21). Same row change |
| 3 | Record each machine with its Talos endpoint, platform and optional name: `POST /machines`; corrections by `POST /machines/{id}/talos-endpoints` and `/names` | Automation with the inventory permission | The permission | No | Built (API revision 21). Same row change. The checks stay: a machine's hardware identity is fixed in its record, the node must match the record and its cluster, duplicate identities are refused (design §13.9) |
| 4 | Supply the first key: `POST /clusters/{id}/first-keys` | Automation with the first-key right, never the replacement right | The right; it works only for a cluster that has no key, also under a retry or a duplicate send | No | Built (API revision 22). The route was human only before; it takes either key right and requires the one the stored key calls for (§3.4). Where a key was stored and its act lost (`503`), the retry needs a person or the replacement right |
| 5 | Open a draft: `POST /drafts` | `author` | The role | No | Built |
| 6 | Import each machine's configuration into that draft: `POST /ingestions` with `If-Match` the draft's ETag; the optional review pause is `GET /ingestions/{id}/review`, `POST /ingestions/{id}/marks` and `/continuations` | A person with `warden`, signed in through the identity provider | The role; a person starts it | **Yes, each machine** | Built, and stays a person's (owner decision, 27 November 2026, 08:41 CET; `warden` since API revision 25). Automation does not ingest. Importing an already configured machine is the exception; adoption from maintenance mode (run 3) is the normal route |
| 7 | Assign the machines and edit what they use: `PUT /drafts/{id}/assignments/{machine}`, `/fragments/{name}`, `/profiles/{name}` | `author` | The role | No | Built |
| 8 | Publish: `POST /drafts/{id}/publications`, then follow `GET /operations/{id}` | `publisher` | The role. Publishing sends nothing and authorizes nothing | No | Built |
| 9 | Ask for the adoption: `POST /plans` with `operation: adopt` | `publisher` | The role | No | Built |
| 10 | Approve the adoption plan: a standing rule at its creation, or `POST /plans/{id}/approvals` | A standing rule a `warden` wrote in advance, or a `warden`, human only | The rule, for a worker whose composed revisions it all lists; else the approver | No, while the plan fits a rule (a person wrote it); a plan that fits none, a control plane's included, waits for a person | Built (API revision 24, §10.3.3). The rule approves at plan creation, so the route stays a person's; automation is still never `warden` |
| 11 | The controller records the adoption (an `adopt` operation, created `completed`, nothing sent) | The controller | The approved plan and the controller's own checks | No | Built. No client route and no client command |
| 12 | A routine change to a worker | See run 2 | | | |
| 13 | A no-reboot apply to a control plane machine, or a revert to an earlier release (a plan made on a drifted machine): `POST /plans`, approval `POST /plans/{id}/approvals` | `publisher` creates; a `warden` approves | The approver's own approval | **Yes** | Built. Stays a person's: no rule covers it (owner decision, 27 November 2026, 08:44 CET) |
| 13a | Any other apply, such as one that reboots | No plan accepts it today: an `apply-config` plan takes only `mode: no-reboot` | Not applicable | Would be a person's | Not built. Design §12.3 asks for approval of reboots, and no rule covers them |
| 14 | See drift: `GET /machines/{id}/observations`, `/machines/{id}/position`, `GET /operations` | Any role | The role | No | Built |
| 15 | Hold a machine while someone decides: `POST /machines/{id}/freezes`; lift it: `POST /machines/{id}/unfreezes` | Freeze: `author`. Unfreeze: `warden` | The role | Freeze no; unfreeze **yes** | Built |
| 16 | Accept a drifted configuration: import it as a drift adoption, `POST /ingestions` into a draft | A person with `warden` | The role | **Yes** | Built, and stays (drift keeps today's path because imports stay with people) |
| 17 | Publish and ask for the adoption, as steps 8 and 9 | `publisher` | The role | No | Built |
| 18 | Approve the drift adoption plan | `warden`, human only | The approver | **Yes** | Built, and stays a person's: no rule approves a drift adoption, since accepting drift is a judgment about a change nobody planned (owner decision, 29 November 2026) |
| 19 | Renew the automation's own token: `POST /identity/token-renewals` (no body) | The caller's own token, same roles and permissions, never more; a token that authentication refuses, or that an operator replaced or revoked since, cannot renew | Holding a valid token | No (the operator runs the tool only where the reply was lost) | Built (API revision 20). The new token lives as long as the one it replaces, at most 90 days; no overlap with the old token and no cap on a chain's total age (the lead's choices, 28 November 2026, reversible by the owner) |
| 20 | Issue a token to another identity, revoke a token, enter or leave recovery mode, release a scope, account for or resolve an operation, record an identity revocation | The server-side tool, or `admin` | The role | **Yes** | Built. People only; nothing changes (owner decisions, 27 November 2026, 09:25 and 09:32 CET) |

**Run 2: roll a routine change to the workers of an onboarded cluster.**

| # | Step and route | Identity and right | Authorized by | Person? | Status; what changes |
| --- | --- | --- | --- | --- | --- |
| 1 | Open a draft and edit it: `POST /drafts`, `PUT /drafts/{id}/profiles/{name}` and `/fragments/{name}`; optionally read `GET /drafts/{id}/impact` | `author` | The role | No | Built |
| 2 | Publish: `POST /drafts/{id}/publications` | `publisher` | The role | No | Built |
| 3 | One plan per worker: `POST /plans` with `operation: apply-config` and `mode: no-reboot` | `publisher` | The role | No | Built |
| 4 | Judge for a rule whether the plan's machine is a worker: when the plan is created and again at its commitment | The server | The restriction | No | Built (API revision 24, §10.3.3). It restricts rule approvals only |
| 5 | Approve: a standing rule at the plan's creation, or `POST /plans/{id}/approvals` | A standing rule that lists every fragment and profile revision the plan composes for the machine, or a `warden`, human only | The rule, for a no-reboot apply to a worker only; else the approver | No, while the plan fits a rule | Built (API revision 24, §10.3.3). A plan that fits no rule waits for a person: for example one that composes an unlisted revision, or changes the machine's import base |
| 6 | The controller commits and sends, then verifies; follow `GET /operations?plan={id}` and `GET /operations/{id}/events` | The controller | The approved plan and its own checks | No | Built. Dispatch is no role's and no client's |
| 7 | Withdraw a plan or its approval: `POST /plans/{id}/cancellations`; `POST /approvals/{id}/revocations` | Cancel: a `publisher` for a plan it created, or a `warden` for any plan. Revoke an approval: `warden` | The role; authorship of the plan alone authorizes nothing | Cancel by the creator no; every other act **yes** | Built |

What stays with a person in run 2: every control plane change, every apply that
is not a no-reboot apply to a worker, every revert, every plan that fits no
rule, writing and revoking a rule, and lifting a freeze. Any `warden` may
revoke any rule (§10.3.3).

**Run 3: a machine in maintenance mode (not built; Phase 2, design §18.3).**

| # | Step | Identity and right | Authorized by | Person? | Status |
| --- | --- | --- | --- | --- | --- |
| 1 | An external caller brings the machine up and reports it, and may say which machines are control plane and which are workers | Not specified | Not specified | Not specified | No route, no pending-candidate record and no call-home contract exist |
| 2 | Admit the machine | A person | The person's decision | **Yes, each machine** | Decided: no unattended admission until a machine has an authenticated channel or hardware attestation (owner decision, 27 November 2026, 08:47 CET). Admission by allowed address ranges is not decided, and is not part of the standing rules' build (owner decision, 29 November 2026) |
| 3 | Select which admitted machines are configured, using the caller's roles and profiles as input to a draft | Whoever may edit drafts, a service identity included | The `author` role | No | Decided, not built. The draft routes of run 1 exist, but an admitted machine has no record until admission is specified |
| 4 | Publish and ask for the plan | `publisher` | The role | No | Built for a machine that has a record. Whether it covers a first configuration from maintenance mode is not specified |
| 5 | Approve the first configuration | A `warden`, a person | The approver | **Yes** | Decided: no rule approves the first configuration of a machine from maintenance mode (owner decisions, 27 and 29 November 2026) |
| 6 | Apply it through the maintenance transport | Not specified | Not specified | Not specified | No contract; design §18.3 |

What is missing for run 3: the call-home or claim route and its record, the
authenticated channel or attestation that would let admission run unattended,
the route that admits a machine, the mapping from the caller's roles to profile
names, and the apply contract. The evidence on maintenance identity is still
owed in [ginsys/bronzeward#242](https://github.com/ginsys/bronzeward/issues/242).

**Where this section changes.** The human-only list lives in three places:
`internal/api/routes.go` (`human()`), the routes of §9.2 and the "Human" column
of [client contracts §3.2](client-contracts.md#32-writes). The change that
builds an item above that adds or opens a route (the standing rules' routes of
§10.3.3) changes all three and this section in one change. The permission mechanism built first changed
none of the three: no route named a permission then, so no route's human-only mark
moved. The token renewal, built since, added its one route to §9.2 and to the client
contracts, a service-only mark, and step 19 above. The inventory routes, built after
it (API revision 21), lost their human-only mark in all three and in the operator
documents, and named the inventory permission in `routes()` and the OpenAPI file's
`x-bronzeward-permission`. The two key routes, the first-key supply and the
talos-access read (API revision 22), did the same, naming both key
permissions.

### 10.3.3 Standing approval rules

**Of this section these are built:** the record of a compiled artifact's role
(the worker restriction below reads it) and, since API revision 23, the rule
record, its three routes, its states, its recorded end, a lost role included,
and the locks of writing, revoking and the lost role. **Since API revision 24 a
rule approves plans:** matching at plan creation, the approval by rule, what an
end reaches among plans and the worker restriction. `bronzewardctl rule`
writes, lists and revokes a rule
([operator experience §5.10](operator-experience.md#510-standing-approval-rules)); no web page does.
Owner decision of
29 November 2026, 13:59 CET, on
[ginsys/bronzeward#1225](https://github.com/ginsys/bronzeward/issues/1225):
twelve proposals for the points the earlier decisions left open, accepted as
written. Choice §17.55 records them, and the points they leave open that this
contract settles.

**The rule.** An immutable record with the identifier prefix `rul`:

| Field | Content |
| --- | --- |
| `cluster` | One cluster. No rule covers the installation |
| `operation` | `adopt`, or `apply-config`, which is an apply without a reboot, the only mode a plan takes |
| `content` | The approved content: 1 to 256 fragment revision (`frv`) and profile revision (`prv`) identifiers, each of the cluster or of the library. The decision's "template revisions" are fragment revisions: there is no template record |
| `allWorkers` or `machines` | Exactly one of the two: `allWorkers` `true`, or `machines`, 1 to 256 machines of the cluster |
| `expiresInSeconds` | Required, 1 to 2592000 (30 days). The server stores `expiresAt`. A rule is not renewed: a new rule is written |
| `window` | Optional, of an `apply-config` rule: `from` and `until`, each a time of day as `HH:MM`, and `timeZone`, an IANA name. The plans the rule approves are committed only inside it, every day (API revision 46, below). Absent or `null` means now |
| `reason` | Required, not blank, at most 1024 octets |

The server records the author, the role `warden`, the epoch, the time and the
writing act. A rule is never edited. Several rules may be active at once.
Writing a rule refuses `422 validation-failed` a revision or a machine that is
not of the cluster or, for a revision, of the library, a body that holds
both selectors or neither, an `allWorkers` that is not `true`, a revision or a
machine named twice, and a field outside the limits above (choice §17.56). A
cluster that does not exist is `404 not-found`. It does not judge a listed
machine's role, which is judged when a plan is matched. A recovery start refuses
writing a rule, as it refuses an approval, and serves a revocation (§12.2).

**Routes.**

| Route | Result | Roles |
| --- | --- | --- |
| `POST /approval-rules` | 201, the rule | `warden`, human only |
| `POST /approval-rules/{id}/revocations`, body `reason` | 201, the revocation | `warden`, human only |
| `GET /approval-rules[/{id}]`, filters `cluster` and `state` | 200 | any role |

Both `POST`s take an idempotency key and the expected epoch as every mutating
request does (§7, §9.1), check the principal under its row lock as an approval
does (§10.3), and write an act. A rule reads the first of these states that
holds: `revoked` (a recorded end, or its author's identity revoked or listed in
`deniedSubjects`), `earlier-epoch` (of a lapsed epoch, §10.6), `expired`, else
`active`. Any `warden` may revoke any rule, an expired one or an `earlier-epoch`
one included. A rule
takes one recorded end, a revocation or its author's lost role: a revocation of
a rule that has one is refused `409 conflict`. The rule resource carries that
end as `end`, `null` or its `cause` (`revocation` or `author-role-lost`), `at`,
`revokedBy`, `role`, `reason` and `act`, so that a lost role, which writes no
act, shows why a rule reads `revoked` (choice §17.56). A listing in
`deniedSubjects` records no end: if the entry is removed while no identity
revocation is recorded, the rule reads `active` again unless another of these
states holds.

**When a rule approves.** At plan creation, in the creating transaction (T4).
After T4's own checks, the server takes the newest rule, by writing time and
then identifier, that fits the plan; where one does, the same transaction writes
the approval and the plan is answered `approved`. Where none does, the plan is
`proposed` and waits for a person: that is no refusal and has no problem code. A
rule approves no plan that existed before it was written; the publisher creates
a new plan. No rule approves a plan of a cluster that a later release saved
(§11.1): such a plan is created `proposed`.

**Skipping the rules** (the lead's choice, §17.57). A creation whose body holds
`skipStandingRules` `true` (API revision 24) creates the plan `proposed`
whatever fits, and it waits for a person. A client that makes plans to show them
before it asks the person, or to approve them as the person, sends it, so that
the approval stays the person's: the web client's apply page, its "Adopt these
machines" button and `bronzewardctl apply` do ([client contracts
§3.2](client-contracts.md#32-writes)). Every other creation is matched, a
person's single plan creation included.

**A rule's window** (owner decision of 30 November 2026, 09:23 CET, taken up by
ginsys/bronzeward#1528; choice §17.86; API revision 46). A rule that applies a
configuration may carry `window`: `from` and `until`, each a time of day as
`HH:MM` (`00:00` to `23:59`), and `timeZone`, a name of the server's time zone
database spelled as it spells it (`Europe/Brussels`; never an abbreviation, an
offset or another case). The window repeats every day on the wall clock of that
zone. An `until` before `from` crosses midnight, and the two differ. A rule
without a window means now, as before, and the plan it approved is sent at once.
Writing refuses `422 validation-failed`, naming `window`: a member missing,
`null` or blank, a time not in that form, equal times (a window of no length), a time zone
the server does not know, and a window on an `adopt` rule, which sends nothing.
A member of another JSON type than a string, and a window that is no object, are
`400 invalid-request`, as everywhere. A window
is part of the rule and is never changed: a rule is revoked and written again.

*Judged.* One database function, `rule_window`, gives the occurrence open at an
instant, else the next to open, from the local day before it to two days after
it; the instant an occurrence ends is outside it. The controller's candidate read
takes a plan a rule approved only while its window is open, and comparison 1 of
the commitment judges it at the clock it reads after its locks (rule 4): outside
the window no operation is committed and no refusal is recorded, and the plan
stays `approved`, as for a started apply's window (§8.1). The use-time check and
the evidence observation that precede the commitment can still be recorded just
as the window closes, and a plan whose expiry is reached first is refused as
expired, as any plan is. **A clock change** is the database's
conversion of a local time: a time the zone skips (02:30 on the day clocks go
forward) is read at the offset before the change, so a window inside the skipped
hour opens an hour later on the wall clock; a time the zone repeats is read at the
offset after the change; and a window that would end before it starts because of
the change is skipped that day. Tests pin both changes of `Europe/Brussels`.

*When it is sent.* The controller finds the window open at its next pass, one
heartbeat after the last, as for a start's window (§8.1): nothing wakes it at the
opening. One operation holds a cluster at a time, and the plans go in the order
of their approval, or of their start where a person approved them, so in a long
queue a later plan can miss the window and waits for the next. A plan committed
inside the window goes on to its attempt and send at once, under the operation's
own rules, which the window does not bound.

*What a plan says.* A plan a windowed rule approved reads `applyWindow` (the plan
resource, and the position's plan): `from`, `until` and `state` of the occurrence
open now, else the next to open. `state` is `open`; `before`, where that
occurrence opens before the earlier of the plan's expiry and its rule's expiry; or
`closed`, where none does, so that the plan will never be sent. A plan that reads
`closed` stays `approved` until it reads `expired` or its rule ends it. On the
plan resource the member is `null` for any other plan, a person's approval with
its start's window included (that one is `applyStart.window`), and for a plan that
no longer reads `approved`; the position's plan gives either window. The
position's steps are `awaiting-window` and `window-closed` (§9.3).

*What a warden does next.* A plan a rule approved in the current epoch cannot be
approved again or started by a person (§8.1); one approved in an earlier epoch
can be approved again, and then is a person's. To send the change otherwise, the warden revokes that
approval (T5b) or the rule, makes a new plan that skips the rules
(`skipStandingRules`), approves it and starts it now or in a window of its own;
or writes a new rule with another window, and a new plan, which the newest rule
that fits approves. A rule written after a plan approves nothing for it.

**A rule fits a plan only when all of these hold:**

1. it names the plan's cluster and operation;
2. it is `active`;
3. it selects the machine, by `allWorkers` or by name;
4. the machine is a worker (below);
5. the plan binds no drift record, so no rule approves a revert (execution and
   recovery §6.4) or the adoption of a drifted machine;
6. every composed revision is listed (below);
7. for `apply-config`, the import base revision of the plan's release for the
   machine is that of the machine's `Applied` release, the release composes
   at least one fragment or profile revision for the machine, and no release on
   another import base was published for the machine since the `Applied` one.

Reboots, reverts, drift adoptions and every control plane change stay a
person's, and so does the first configuration of a machine from maintenance
mode, for which no route makes a plan today (§10.3.2, run 3).

**The content check.** The revisions a release composes for a machine are the
profile revisions the machine's assignment revision selects, the fragment
revisions those pin, and the fragment revisions the assignment selects itself,
each as the release resolved it (compilation §6 step 1). Every one must be in
`content`: listing a profile revision does not list the fragment revisions it
pins, and a library revision counts only where it is listed. Two inputs are
outside the list: the machine's import base, and what the compiler fills from
the machine's record. The decision names the machine's name and addresses; the
compiler fills the hostname from the name (compilation §6.1) and no address
today. The assignment revision is a selection and is not content.

An adoption may compose the import base alone and still fit: it changes nothing
on the machine, and its record compares the machine's configuration with the
baseline (execution and recovery §6.3). An apply that composes the import base
alone waits for a person. So does one whose import base is not the `Applied`
release's: a publication compiles on whatever import base its draft carries, one
written from a file an author provided included (§3.2), and plan creation
compares none for an apply, so without condition 7 a rule would send content
nobody approved. Its last part is for an import published over an applied split
(§3.2.2) and not applied: the import holds the split's settings itself, so its
draft can stop selecting their fragments, and the next release, on the `Applied`
import base again, then lacks them
([ginsys/bronzeward#1696](https://github.com/ginsys/bronzeward/issues/1696)).
A person decides until that import's release or a later one is the `Applied` one,
by an apply or an adoption. The releases are compared by `publishedAt`, which a
publication reads after it locked the cluster's machine states and always sets
later than the cluster's latest release, so it follows the order in which they
became `Desired`. After a clock that ran ahead is corrected, `publishedAt` runs
ahead until the clock catches up. A release published before this rule keeps the
time its transaction started, so among those the order can be wrong and the
check can miss an import. The condition is read at plan creation only: a release
published after the plan moves `Desired`, and the commitment refuses the plan
(execution and recovery §3.2 comparison 2). **Limit:** the check judges what the
release composes, not what changed. A release that composes only listed revisions
fits although it dropped some, or the assignment reordered its own fragments.

**The worker restriction.** A machine is a worker for a plan only where each of
these reads `worker`: the import base and the compiled artifact of the plan's
release for the machine, and, for `apply-config`, the compiled artifact of the
machine's `Applied` release. A compiled artifact's role is its `machine.type`,
read at publication as an import base's is (§3.2) and stored with the release's
machine (built): a release made before the record has none. A missing value,
`controlplane` and any other are not `worker`. The import base alone is not
enough, because a fragment can set `machine.type`. In publication tests, a
fragment that adds a control plane's fields turns a worker's import base into a
control plane artifact, and fragments that delete the type or set `init` leave
an artifact with no role; a fragment that only swaps `worker` and `controlplane`
is refused as invalid. A secret reference cannot hold the field: a compiler test
refuses such a composition. A machine's `role` as the reads serve it (§3.2) is
that of its newest import base, published or not, and decides nothing here.

The restriction binds rule approvals only, in two places: no rule fits such a
plan, and the commitment of a plan a rule approved, an adoption record included,
repeats the check and refuses it with a refusal entry (execution and recovery
§4.1) whose cause is `not-a-worker`; nothing is sent or recorded. A person's
approval is not affected: a person's no-reboot apply to a control plane machine
stays as built. The restriction covers adoption too, so a control plane's
adoption waits for a person (the lead's choice, §17.55). No rule is enabled for
a send before both places are built and tests show three things: a control plane
plan that fits a rule in every other respect is created `proposed`, a rule
approval put in place for such a plan is refused at commitment, and a person's
apply to a control plane machine still commits.

**An approval by rule** is an approval record in the same identifier space, one
per plan and epoch (design §13.7 item 3). It names the rule and the rule's
author in place of an approver and a role. It has no act: the approval is the
server's under the rule, never a person's or a service's, so `GET /acts` shows
the writing and the revocation of a rule and no act for each approval; the
creating request's act is the publisher's, as today. It keeps the plan, the
epoch and the time, and a self-approval mark computed against the rule's author
(§10.5), which never blocks. `unseenOverwrite` is `false`, since no rule
approves a revert. The approval resource answers `approver` `null` and `rule`,
`{id, author}`, and an approval by a person answers `rule` `null`. The machine's
timeline entry names the rule and the author. The plan page and the command
line's plan view say "approved by rule …, written by …". A person may revoke the
approval as any other (`POST /approvals/{id}/revocations`), with the reach of
any approval revocation.

**Ending a rule, and what the end reaches.** An end reaches an uncommitted plan:
one approved by the rule in the current epoch, with no operation, whose stored
state is `approved`. A plan stored `committed`, `revoked`, `cancelled` or
`expired` keeps its state and reason. The time of a recorded end is read on the
server clock after its transaction's last lock wait (§5 rule 4): a revocation's
after the act-order lock, a lost role's after its rule locks. An expiry's time is
`expiresAt`. An end counts only once its time is at or before the server clock
at that reading: an expiry not yet reached ends nothing. The plan reads the first
of these that holds:

1. `revoked`, `identity-revoked`: the author's identity revocation is recorded
   before the plan's expiry, or the author is listed in `deniedSubjects` with no
   revocation recorded, which counts as before it, as a revocation with no
   recorded time does (§8.1);
2. `revoked`, with the reason of the earlier of the rule's recorded end and its
   expiry, where that time is before the plan's expiry; where the two are equal,
   the recorded end's;
3. otherwise as it reads today: `expired` past its own expiry, else `approved`.

That is evaluated whenever the plan is read or locked and written by the next
transaction that locks the plan's state and commits, as an identity revocation is
(§8.1); a revocation of the approval (T5b) writes a plan that already reads
`revoked` or `expired` so with that reason.

| What ends it | The rule | Uncommitted plans | Committed operations |
| --- | --- | --- | --- |
| Revocation by a `warden` | `revoked` | `rule-revoked` | not reached |
| Its expiry | `expired` | `rule-expired` | not reached |
| The server sees that the author no longer holds `warden` | `revoked` | `author-role-lost` | not reached |
| An `admin` revokes a stored `warden` or `admin` grant of the author that covers the rule's cluster (§10.6) | `revoked` | `author-grant-revoked` | not reached |
| The author's identity revocation | `revoked` | `identity-revoked` | every later attempt is refused, as for a person's approval (execution and recovery §3.3) |
| The author listed in `deniedSubjects`, with no revocation recorded | `revoked` | `identity-revoked` | not reached until the revocation is recorded |
| Recovery-mode entry | stays `active`, and approves nothing until recovery mode ends | none: an approval of an earlier epoch authorizes nothing, and a `warden` may approve the plan again (§8.1) | no attempt, as for a person's approval |

In recovery mode no rule approves a plan, one written before the entry or after
it; a plan created then waits for a person. After recovery mode ends every rule
that reads `active` approves as before (§10.6).

A grant's revocation records that end in its own transaction (T5i), whether or
not a group mapping or another grant still gives its author `warden` (§10.6).

**A lost role** (owner decision, 29 November 2026, 15:46 CET). The roles a
human's identity provider gives are known only from the token a request presents
(§10.4, choice §17.23), so a role removed there is not seen by itself. A rule
ends when the server sees the loss: any request of its author whose effective
roles, those of its token and of its stored grants (§10.6), lack `warden`
(§10.3.4), a read or a refused request included. The server
records the end of each active rule of that author, reason `author-role-lost`, in
a transaction of its own, naming no revoking person and writing no act. An
identity revocation, or a listing in `deniedSubjects`, ends the author's rules as
the table above states. The server records the end before it routes or
role-checks the request. It first reads, without a lock, whether that author has
an active rule with no recorded end; with none it does
nothing more, and a rule that commits after that read stands until the author's
next request without the role. Where the end cannot be recorded, the request
answers `503 dependency-unavailable` and does nothing (choice §17.56). The
recording holds nothing that an act of the same author waits for (below, "Locks
and checks"). A process
in a recovery start records nothing before its entry commits (§12.2).
**The gap:** until the server sees the loss, the rule keeps approving. An author who sends no further request is not seen, and the rule
stays active until it expires, at most 30 days after its writing, or a
`warden` revokes it. To end a rule at once, revoke the rule or its author's
identity. Choice §17.23 stands for a person's approvals.

**Locks and checks.** Rule rows come after principals and before approvals in
the lock order (§5 rule 5). T4 reads the candidate rules, takes their authors'
principal rows `FOR SHARE` in id order with the creator's, then the candidates'
rows `FOR SHARE` in id order, and chooses under those locks. A revocation locks
the rule row `FOR UPDATE`, so it precedes a matching or a commitment or waits for
it. The recording of a lost role, which the unlocked read above precedes, takes
the installation state `FOR SHARE`, then locks the author's principal row `FOR
NO KEY UPDATE`, and only then reads the author's rules and locks them `FOR
UPDATE` (T5g). That principal lock conflicts with the `FOR SHARE` of a rule
being written and of an approval's or an attempt's read, with a second lost
role's lock and with an identity revocation's `FOR UPDATE`, but not with the
`FOR KEY SHARE` that an act's reference to its author takes after the act-order
lock: a `FOR UPDATE` there would let such an act wait on a lost role that waits
for a rule held by a revocation waiting for the act-order lock, a cycle and a
wait after that lock (rule 5; choice §17.56). Writing a rule holds that
principal row `FOR SHARE`, so once the recording runs, a rule being written either commits first, and is read and
ended, or waits and is written afterwards. A rule that the unlocked read did not
see, because it had not committed, is such a later rule too. A later rule exists
only on a request whose own token holds `warden`, and stands until a request
without the role is seen. A rule's expiry is judged on the server clock
read after the transaction's last lock wait (§5 rule 4): at plan creation on the
reading that gives the plan its creation time, after the act-order lock, where a
candidate expired by then is dropped for the next that fits, or none; at the
commitment and the adoption record on the reading that judges the plan's expiry.
For a rule's approval,
comparison 1 of the commitment, and requirement 2 of an adoption record, read in
place of the approver: the rule `FOR SHARE`, `active`, and its author's
principal row `FOR SHARE`, neither revoked nor listed. An attempt transaction
reads the author's principal and the approval, not the rule's revocation, expiry
or lost role, which do not reach a committed operation. The content check and the
import base condition are not repeated: the plan binds its release, and
comparison 2 refuses a changed baseline. An identity revocation (T5c) treats a
plan approved by the identity's rule as one the identity approved. A revocation
of the approval (T5b) and a plan's cancellation take no lock on the rule or its
author's principal for the reading: a lost role recorded while one runs can be
missed by it, and the plan then takes that transaction's own reason or state.
No send depends on it.

**Not built:** a command or page that writes, lists or revokes a rule.

### 10.3.4 The role ladder

The owner decided the ladder and scheduled its build (design
[§13.7, "Rework of roles and rights"](../design/Talos_Configuration_and_Machine_Management_Design.md#137-poc-identity-and-approval-policy);
[ginsys/bronzeward#1312](https://github.com/ginsys/bronzeward/issues/1312),
[ginsys/bronzeward#1334](https://github.com/ginsys/bronzeward/issues/1334)).
This section is its contract for installation-wide roles. Scoped grants, grants
that Bronzeward stores (§10.6) and what else the rework adds are not part of
it.
It is built, at API revision 25 (§9.1): §9.2, §10.1 to §10.5, the OpenAPI
description, the clients and the operator documents describe it.

**The ladder.** `viewer` < `author` < `publisher` < `warden` < `admin`. Each
role includes every role below it. `warden` replaces `approver`.
`recovery-admin` folds into `admin`. Automation may be granted `viewer`,
`author` and `publisher` only.

**Granted and effective roles.** A credential is granted roles: an automation
token stores them (§10.2), and the group mapping (§10.1) and stored grants
(§10.6) give them to a human. Its **effective roles** are the granted ones and
every role below any of them. The server expands them when it authenticates the
request, and again where a transaction reads its actor's grants again
(§10.6). The route
check, a plan's cancellation, the lost-role check (§10.3.3) and `GET
/identity` read the effective roles. `GET /identity` therefore answers them all,
in ladder order: a human granted `warden` reads `viewer`, `author`,
`publisher`, `warden`. What is stored, listed by the token tool, copied by a
rotation or a renewal and answered by a renewal stays the granted list
**(choice §17.61)**.

**The role an act records.** A route lists every role that qualifies, from its
lowest up, and choice §17.20 stays: the act records the first of them that the
effective roles hold, which is the lowest role that admits the act. So a
`warden` or an `admin` that edits a draft is recorded as `author`, one that
publishes as `publisher`, and an `admin` that approves or revokes an approval
as `warden`. The act still records the principal, so who acted is never lost.
The role field no longer tells an `admin` from a `warden` on these acts, where
before the ladder a revocation of an approval or a cancellation by a
`recovery-admin` was recorded under that role **(choice §17.60)**. Every freeze records `author`,
and every token renewal records `viewer`, whatever higher role the credential
is granted. A plan's cancellation records `publisher` when the caller created
the plan, and `warden` otherwise; a `publisher` that did not create the plan is
refused as in §10.3.

**A route with a permission.** Inventory, discovery and a cluster's key have two
floors. A human needs `warden`. A service never holds `warden`: it needs
effective `author`, so `publisher` qualifies, and the permission the route
names (§10.3.1), and its act records `author`. Such a route lists `warden` and
`admin`, with its permission (`x-bronzeward-roles` and
`x-bronzeward-permission`); the rule for a service is this paragraph and is the
same on each of them. The `roles` member of a `403 forbidden` on such a route
names `warden` and `admin` to a human, and `author` and `publisher` to a
service. Which of the two key permissions a supply needs is unchanged (§3.4).

**Every route.** The floor is the lowest role that is admitted. The table holds
every operation of [`api/openapi.yaml`](../../api/openapi.yaml), each once.
"Human only", "service only", `If-Match` and the start-mode marks of §9.2 did
not change with the ladder. The second column is what revision 24, before the
ladder, required; a route added since says that it did not exist.

| Floor | At revision 24 | Operations | Count |
| --- | --- | --- | ---: |
| `viewer` | any role | `GET /acts`, `GET /approval-rules`, `GET /approval-rules/{id}`, `GET /approvals/{id}`, `GET /assignment-revisions/{id}`, `GET /assignments`, `GET /assignments/{id}`, `GET /assignments/{id}/revisions`, `GET /clusters`, `GET /clusters/{id}`, `GET /clusters/{id}/changes`, `GET /dependencies`, `GET /dependencies/{id}`, `GET /dependencies/{id}/alerts`, `GET /dependencies/{id}/releases`, `GET /dependency-alerts`, `GET /drafts`, `GET /drafts/{id}`, `GET /drafts/{id}/impact`, `GET /fragment-revisions/{id}`, `GET /fragments`, `GET /fragments/{id}`, `GET /fragments/{id}/adoptions`, `GET /fragments/{id}/revisions`, `GET /ingestions`, `GET /ingestions/{id}`, `GET /machines`, `GET /machines/{id}`, `GET /machines/{id}/observations`, `GET /machines/{id}/position`, `GET /machines/{id}/timeline`, `GET /operations`, `GET /operations/{id}`, `GET /operations/{id}/events`, `GET /plans`, `GET /plans/{id}`, `GET /principals`, `GET /profile-revisions/{id}`, `GET /profiles`, `GET /profiles/{id}`, `GET /profiles/{id}/adoptions`, `GET /profiles/{id}/revisions`, `GET /recovery`, `GET /releases`, `GET /releases/{id}`, `GET /releases/{id}/machines/{m}/review`, `GET /server` | 47 |
| no role | no role | `GET /identity` | 1 |
| `viewer`, service only | `viewer`, `author` or `publisher`, service only | `POST /identity/token-renewals` | 1 |
| `viewer`, human only | the route did not exist (API revision 34, §3.2.3) | `POST /releases/{id}/machines/{m}/equivalence-checks` | 1 |
| `author` | `author` | `POST /drafts`, `POST /drafts/{id}/discard`, `PUT /drafts/{id}/fragments/{name}`, `DELETE /drafts/{id}/fragments/{name}`, `PUT /drafts/{id}/profiles/{name}`, `DELETE /drafts/{id}/profiles/{name}`, `PUT /drafts/{id}/assignments/{machine}`, `DELETE /drafts/{id}/assignments/{machine}`, `PUT /drafts/{id}/adoptions/{kind}/{name}`, `DELETE /drafts/{id}/adoptions/{kind}/{name}`, `POST /drafts/{id}/adoptions/{kind}/{name}/detachments`, `POST /clusters/{id}/changes`, `DELETE /clusters/{id}/changes/{change}` | 13 |
| `author` | `author`, `publisher`, `approver` or `recovery-admin` | `POST /machines/{id}/freezes` | 1 |
| `author`, human only | `author`, human only | `GET /import-base-revisions/{id}`, `GET /import-base-revisions/{id}/document` | 2 |
| `publisher` | `publisher` | `POST /drafts/{id}/publications`, `POST /plans` | 2 |
| `publisher` for its own plan, else `warden` | the creating `publisher`, `approver` or `recovery-admin` | `POST /plans/{id}/cancellations` | 1 |
| `warden`, human only | `author`, human only | `POST /ingestions`, `POST /ingestions/{id}/marks`, `POST /ingestions/{id}/continuations`, `POST /ingestions/{id}/takeovers`, `POST /ingestions/{id}/abandonments`, `GET /ingestions/{id}/review` | 6 |
| human `warden`; service `author` and *inventory* | `author`, a service also *inventory* | `POST /clusters`, `POST /machines`, `POST /machines/{id}/talos-endpoints`, `POST /machines/{id}/names`, `POST /discoveries` | 5 |
| human `warden`; service `author` and *first-key* or *key-replacement* | `author`, a service also one of the two | `POST /clusters/{id}/first-keys`, `GET /clusters/{id}/talos-access` | 2 |
| `warden` | `approver` or `recovery-admin` | `POST /approvals/{id}/revocations` | 1 |
| `warden` | `approver`; the first three human only | `POST /plans/{id}/approvals`, `POST /approval-rules`, `POST /approval-rules/{id}/revocations`, `POST /machines/{id}/unfreezes` | 4 |
| `warden`, human only | the route did not exist (API revision 26, §3.2.1) | `POST /import-base-revisions/{id}/hides` | 1 |
| `warden`, human only | the route did not exist (API revision 37, §3.2.2) | `PUT /drafts/{id}/import-bases/{machine}` | 1 |
| `author`, human only | the route did not exist (API revision 39, §3.2.4) | `GET /clusters/{id}/proposals` | 1 |
| `warden`, human only | the route did not exist (API revision 39, §3.2.4) | `POST /drafts/{id}/proposal-acceptances` | 1 |
| `warden`, human only | the route did not exist (API revision 40, §3.4) | `POST /clusters/{id}/talosconfigs` | 1 |
| `warden`, human only | the route did not exist (API revision 42, §3.4) | `POST /clusters/{id}/kubeconfigs` | 1 |
| `warden`, human only | the route did not exist (API revision 43, §8.1) | `POST /plans/{id}/apply-starts` | 1 |
| `warden`, human only | the route did not exist (API revision 44, §8.1) | `POST /approvals` | 1 |
| `admin`, human only | `recovery-admin`, human only | `POST /recovery/entries`, `POST /recovery/exits`, `POST /recovery/scopes/{machine}/marks`, `POST /recovery/scopes/{machine}/releases`, `POST /recovery/accountings`, `POST /operations/{id}/attempts/{attempt}/accountings`, `POST /operations/{id}/takeovers`, `POST /operations/{id}/resolutions`, `POST /identity-revocations` | 9 |
| `viewer` | the routes did not exist (API revision 27, §10.6) | `GET /grants`, `GET /grants/{id}` | 2 |
| `admin`, human only | the routes did not exist (API revision 27, §10.6) | `POST /grants`, `POST /grants/{id}/revocations` | 2 |
| `admin`, human only | the routes did not exist (API revision 35, §3.6) | `GET /clusters/{id}/deletion`, `POST /clusters/{id}/deletions` | 2 |
| `viewer` | the routes did not exist (API revision 36, §3.6) | `GET /cluster-deletions`, `GET /cluster-deletions/{id}` | 2 |
| `viewer` | the route did not exist (API revision 48, §3.2.5) | `GET /clusters/{id}/document-kinds` | 1 |
| `viewer` | the route did not exist (API revision 54, §3.1.2) | `GET /clusters/{id}/configuration` | 1 |
| `viewer` | the route did not exist (API revision 62, §3.7) | `GET /clusters/{id}/changes/comparison` | 1 |
| `viewer` | the route did not exist (API revision 76, §3.2.6) | `GET /clusters/{id}/unnamed-images` | 1 |
| `admin`, human only | the route did not exist (API revision 50, §9.2) | `GET /identities` | 1 |
| human `author`; service `publisher` | the routes did not exist (API revision 57, §3.1.3) | `PUT /library/fragments/{name}`, `DELETE /library/fragments/{name}` | 2 |
| human `author`; service `publisher` | the routes did not exist (API revision 59, §3.1.3) | `PUT /library/profiles/{name}`, `DELETE /library/profiles/{name}` | 2 |
| `viewer` | the route did not exist (API revision 70, §3.8) | `GET /clusters/{id}/versions` | 1 |
| `viewer` | the route did not exist (API revision 72, §3.8) | `GET /clusters/{id}/versions/{release}` | 1 |
| **All** | | | **123** |

**What a person loses.** On the thirteen operations of the three rows from
`POST /ingestions` to `GET /clusters/{id}/talos-access`, an `author` or a
`publisher` is refused; they need `warden`. They include the review of a staged
import and the read of whether a cluster's key is held, which goes with the
supply it follows **(choice §17.63)**. A drift adoption is an import, so it
needs `warden` too. The two import base reads did not move, so
their readers and the review's differ: an `author` that may not read a staged
import's review still reads the stored document of an import read from a node
**(choice §17.64)**, until a `warden` hides that copy (§3.2.1).

**What a credential gains.** No route's floor is lowered. A credential is
admitted to more only because its role now includes the roles below it:

- `publisher` gains the drafts routes and the two import base reads. So a
  person granted only `publisher` reads an import base's summary, and its
  document wherever §9.2 serves it to any `author`; who may read the document
  of a file import is unchanged (choice §17.41) **(choice §17.64)**. A
  publisher service token that was never granted `author` may edit drafts, and
  may now use a permission it holds. It could already freeze a machine.
- `warden`, which was `approver`, gains every route whose floor is `author` or
  `publisher`, and the thirteen operations above. So one person with it can
  import, write, publish, plan and approve a change; the approval is marked as
  self-approval as before (§10.5). It could already freeze a machine and cancel
  any plan.
- `admin`, which was `recovery-admin`, gains approval, the writing and
  revocation of rules, unfreeze, and every other route below its own.

**Standing rules (§10.3.3).** Writing and revoking a rule need `warden`. A
rule's author has lost the role when a request of theirs shows a token whose
effective roles lack `warden`; an `admin` therefore keeps its rules. The end's
cause stays `author-role-lost`.

**Deployment configuration.** `auth.roles` takes `viewer`, `author`,
`publisher`, `warden` and `admin`. `approver` and `recovery-admin` are not
read under another name: the server refuses to start with either, as it refuses
any unknown field, and its message names the replacement. There is no alias and
no period in which both are read **(choice §17.62)**. An operator moves a group
to `warden` or `admin` knowing that `admin` approves, which `recovery-admin`
did not. Each entry of a role names its group and a scope since API revision 32
(§10.1, §10.6 "The mapping").

**Tokens.** No token holds an old name: the tool and the `automation_token`
constraint refused `approver` and `recovery-admin` before the ladder, and
refuse `warden` and `admin` under it. `bronzeward token` answers the two old
names as unknown roles. A token's granted roles stay `viewer`, `author` and
`publisher`.

**Stored rows and the schema.** The ladder edited
`internal/migrate/migrations/0001_schema.sql` in place and added no migration
(§11 rule 6). A database made before it fails the checksum and is recreated, so
no row is converted and no stored row holds an old role name. Each role
constraint takes the new names, following the rule that an act records the
lowest role that admits it:

| What the constraint holds | Allowed under the ladder |
| --- | --- |
| an act's role, and an operation's creator's role, which take all five | `viewer`, `author`, `publisher`, `warden`, `admin` |
| a freeze; an unfreeze | `author`; `warden` |
| a person's approval, an approval's revocation, a rule, a rule's end | `warden` |
| a plan's cancellation | `publisher`, `warden` |
| identity revocation and the recovery records, which held `recovery-admin` | `admin` |
| a publication, a plan's creation | `publisher`, unchanged |
| an automation token's roles | `viewer`, `author`, `publisher`, unchanged |

The role the server writes into recovery facts and records is `admin`, where it
was `recovery-admin`. Names that say who did something, not which role a
credential holds, stay: the approval's `approver` member and the plan's
`approvalPolicy` `one-approver` **(choice §17.65)**. The same edit of the schema
file corrected its comment that said library scope is refused, which it is not
(carried from
[ginsys/bronzeward#1243](https://github.com/ginsys/bronzeward/issues/1243)).

**API revision.** The revision is 25, with its row in
§9.1's table. Every role enumeration of the API takes the new names.

**Tests the contract requires.** Each with a control that can fail.

1. For all 123 operations, from a table of floors written in the test and not
   derived from the server's route table: a human granted each single role, and
   a service granted each of `viewer`, `author` and `publisher`, with and
   without each permission. Admitted at the floor and above; refused `403` with
   the route's roles one role below. An operation missing from the test's table
   fails the test.
2. The recorded role: a `warden` and an `admin` on routes of each floor below
   their own; a cancellation of one's own and of another's plan; a service on a
   permission route records `author`.
3. The lost role: a token granted only `admin` keeps its rules, and one granted
   only `publisher` ends them.
4. The configuration refuses each old name with a message that names the
   replacement; the token tool refuses `warden`, `admin` and both old names.
5. `GET /identity` answers the effective roles in ladder order; the OpenAPI
   description and the route table agree
   (`internal/api/openapi_test.go`); each schema constraint refuses an old
   name.
6. Both clients: the words for each role, and what each role may press or run.

### 10.4 Revocation

**Identity revocation** is recorded by `admin` (design §13.7 item 4):
an immutable revocation row and the principal's `revoked` flag, in one
transaction that locks the principal row `FOR UPDATE` (T5c). From its commit:

- no commitment or attempt transaction admits an approval that identity gave,
  itself or by a rule it wrote:
  execution and recovery's comparison 1, repeated in every attempt transaction,
  refuses it, and reads the principal row `FOR SHARE` so that the revocation
  waits for it or precedes it (§1.2 item 3). An attempt already recorded is not
  reached; an operation left with an attempt in flight becomes `unresolved`
  and goes to `admin`'s accounting (execution and recovery, accounting
  a lost response). The uncommitted plans it approved read `revoked` (§8.1).
  It does not undo an apply start (T5j) by that identity: a plan another person
  approved and that identity started is still sent (choice §17.83);
- the identity cannot authenticate again: a revoked human subject is refused
  at §10.1, and a service identity's token is revoked with it
  **(choice §17.19)**. This goes beyond design §13.7 item 4, which states what
  the revocation invalidates and not whether the identity may still sign in; it
  does not contradict it. A revocation is permanent in the PoC; the person or
  service needs a new identity.

A restore can remove a revocation recorded after the backup. The deployment
configuration's `deniedSubjects` list survives a database restore, so the
operator adds the subject to that list before recording the revocation, not
after it and not after a restore: a human by `(iss, sub)`, a service identity
by its `idn` identifier and its name, both in one entry. A revocation recorded
first could be lost to a failure and a restore before the list names the
subject, leaving no trace of it. The revocation's response restates the rule,
and its `deniedSubjectsListed` is true for a service identity only if one entry
names both. The token tool's `list` (§10.2) shows each service identity's
identifier beside its name, which is where the operator reads the two for that
entry: the web client shows no identifier. A restored database that lost the revocation
then still refuses the subject before and after entry, so a revoked
`admin` can neither enter recovery mode nor act in it, and the tool
issues no token to a listed service identity, even before the lost revocation
is re-recorded (§10.2). The recovery procedure re-records the lost revocation
rows (§12.3) **(choice §17.19)**.

A service identity's name survives in the list because a restore can remove
the identity's row with its revocation: an identity created and revoked after
the backup. A human's `(iss, sub)` survives at the identity provider, so its
next request is refused by the list and its row is created again only by the
re-recorded revocation (§12.3). A service identity's row is created only by the
tool, under a new identifier, so the list's identifier alone would not refuse
an identity created again under the same name. The tool therefore refuses to
create an identity under a listed name, and authentication and the reissue
refuse an identity whose name is listed as one whose identifier is (§10.2). A
name is not reused while its identity's row exists, so in a database the
restore left alone the name check refuses no identity the identifier check
admits.

**Losing a role** without an identity revocation is not acted on for an
approval already given **(choice §17.23)**; a standing approval rule's author is
the exception, whose rules end when a request of theirs shows the `warden` role
gone (§10.3.3, "A lost role"). A human's roles are known only from the token presented
with a request, so a role removed at the identity provider is not observable
for approvals already given. Whether it should invalidate them was a question
design §13.7 left to the owner, who decided it for the PoC (choice §17.23);
the available remedies are revoking the approval or the identity.

Approval revocation is execution and recovery's; this contract records it as
an immutable row with its act, in a transaction that first locks the approval
row `FOR UPDATE`, so that it waits for a commitment or attempt transaction
reading that approval `FOR SHARE` (T5b; DS row 003). A lock read does not fire
the approval table's immutability trigger, which refuses only `UPDATE` and
`DELETE`.

### 10.5 Recording every act

Every mutating request that commits writes an **act** row in the same
transaction: act id, principal, principal kind, role exercised, action, subject
identifiers, idempotency key, request id, epoch and server time (design §13.6,
§13.7 item 2). The operation timeline references the acts that touched it. Act
rows are readable by any role (design §13.7 item 2, `viewer`'s audit read) and
are never deleted. The act of a write or an Undo of a change that waits (§3.7),
actions `change.set` and `change.undo`, also holds its place, act and target
(`change`), never its value. Every transaction that writes an act, the token tool's
included, takes the act-order lock just before it (rule 5), so acts become
visible in recording order.

The start of a plan's apply (T5j) is its own act, `plan.start-apply`, naming the
approval, the plan and the machine, also where one person approves and starts a
plan, as both clients do in one step (§8.1).

The approval of several plans (T5k) is one act, `plan.approve-many`, which
names each approval, plan and machine once and holds one approval per plan. Its
`role` is the one that admitted the request; each approval records `warden`,
the role held on its plan's cluster. The audit trail reads the plans as
approved together because they share the act. The act's time is the one read
after the act-order lock (rule 4), the time of every approval, every timeline
entry and the answer, not the start of the transaction.

One write follows no act: a lost `warden` role ends its author's approval rules
(T5g, §10.3.3), on any request of theirs, a read or a refused one included. It
is the server's own record, names no person, and changes nothing a person asked
for.

A first-key supply or replacement (§3.4) writes its act, action
`cluster.first-key` with the cluster as subject, and one **FirstKeyAct** row
in the same transaction: the cluster, the kind, whether it replaced a key, the
CA certificate's SHA-256 fingerprint, and the stored key's path, KV version
and `created_time`. The row is immutable and holds no value: no document, no
certificate, no key. Nothing is approved, so the act has no approval step.

An approval carries a **self-approval mark**, computed in the approval's
transaction, for an approval by rule against the rule's author (§10.3.3). It is
marked when any reason holds, and every reason that holds is recorded
**(choice §17.21)**:

| Reason | The approving identity | Basis |
| --- | --- | --- |
| `created-plan` | created the plan | design §13.7 item 3 |
| `published` | published the release | design §13.7 item 3, derived rule |
| `authored-change` | authored a revision the release's draft introduced | design §13.7 item 3, derived rule |
| `authored-reused` | authored a revision the release uses unchanged from an earlier release | edge case (a), left to this contract |
| `owned-automation` | is the responsible human (§10.2) of an automation identity that authored, published or planned it | edge case (b), left to this contract |

The reasons are derived from the plan's records **(choice §17.39)**. A
release contains the revisions its sources name, changed or unchanged, and the
import base revision of each machine it covers; its draft introduced the
revisions its own entries name. A contained revision the approving identity
authored is `authored-change` when the draft introduced it and
`authored-reused` otherwise, however long ago it was written (execution and
recovery choice §10.4). `owned-automation` counts an automation identity that
created the plan, published the release or authored a contained revision. The
reasons are recorded in the table's order, on the approval and on its timeline
entry. For a release that a save or going back made, [§3.8](#who-wrote-a-version)
says what it contains and what was introduced.

Both unsettled cases are marked as self-approval, the conservative reading: a
mark never blocks an approval (design §13.7 item 3 allows self-approval), and
an unmarked self-approval would hide it from the audit.

### 10.6 Stored grants

Design
[§13.7](../design/Talos_Configuration_and_Machine_Management_Design.md#137-poc-identity-and-approval-policy),
"Rework of roles and rights". Owner decision, 30 November 2026, 09:47 CET
([ginsys/bronzeward#1312](https://github.com/ginsys/bronzeward/issues/1312)):
"B: Bronzeward stores grants, but the option for extra mapping from groups from
idenmtity should remain". The roles are the ladder of that rework, each role
including those below it: `viewer`, `author`, `publisher`, `warden`, `admin`.
A scope is the whole installation or a set of clusters.

**Built** ([ginsys/bronzeward#1346](https://github.com/ginsys/bronzeward/issues/1346),
in eight code changes): the records and their schema; a request's roles
from both sources, with those a grant of clusters or a mapping of clusters gives
on each cluster read beside the installation-wide ones; the lost role reading them, judged for the
rule's own cluster; the grant routes (API revision 27) with T5h and T5i, the rule
ends of a revoked grant, the first-`admin` subcommand and both in recovery mode;
the actor's second reading in the transactions named below under "One lock covers
a principal's grants" and "Holding the lock does not by itself make a
transaction read again", judged on the cluster the route first judged; and the
cluster checks of "Checking a scoped role" on every route above `viewer`: the
check before the idempotency lookup, the recorded role on the cluster, the
library rule and the reader of a hidden copy on the plan's or the copy's cluster;
and the cluster check of every read: the reads of one resource and of the lists
under it, `GET /server`, `GET /principals` and the shared library with a role on
any cluster, the lists with a filter of their rows, and the omission of other
clusters' names in the adoption reads, a draft's impact and the refusal of a
duplicate machine identity key ("Reads and lists", "Reads for a role on any
cluster", "Other clusters' names"); the move of the epoch confirmation to
`GET /identity`; and the scope itself (API revision 32): `POST /grants` takes
`clusters`, each group of `auth.roles` carries a scope, and `GET /identity`
answers `clusterRoles`; the commands `bronzewardctl grant
create|list|show|revoke`; and the web console's Grants page for `admin`
([console pages §5.26](../design/console-pages.md#526-grants-grants-grantsnew-grantsid)).

§3.1.1, §9.2, §12.2 and §15 items
11 and 12 describe what the server does today (choice §17.68). Everything below
is *derived*, except where it names a
decision (choice §17.58).

**Records.** Both are immutable (§3).

| Record | Holds and constraints |
| --- | --- |
| RoleGrant (identifier prefix `grt`) | The subject, a human principal: a service's roles stay on its token row, which the tool writes (§10.2). The role, one of the five. The scope, exactly one of `installation` `true` and `clusters`, 1 to 256 clusters, each existing when the grant is written (a cluster deleted later, §3.6, stays named and gives no role); `admin` takes `installation` only. A reason, as an approval revocation's. Who granted it and in which role (for the first-`admin` tool below, the operator and no role), the epoch, the time and the act |
| RoleGrantEnd | At most one per grant: who revoked it and in which role, the reason, the epoch, the time and the act |

A grant has no expiry and is never edited: a change of scope is a new grant and
a revocation of the old one. Two grants may hold the same subject, role and
scope, and each is revoked on its own. A grant reads the first of these states
that holds: `revoked` (a recorded end), `subject-revoked` (its subject's
identity revoked or listed in `deniedSubjects`), `earlier-epoch` (of a lapsed
epoch, below), else `active`. Only an `active` grant gives a role. A grant that reads `active` or
`subject-revoked` can be revoked. `subject-revoked` is among them because a
subject only listed in `deniedSubjects`, with no identity revocation recorded
yet (§10.4), has grants with no end: if they could not be revoked, removing the
listing would bring them back.

**Routes.** They are in §9.2's table too.

| Route | Result | Roles |
| --- | --- | --- |
| `POST /grants`, body `subject` (`issuer` and `subject`), `role`, `installation` or `clusters`, `reason` | 201, the grant, with its `Location` | `admin`, human only |
| `POST /grants/{id}/revocations`, body `reason` | 201, the revocation | `admin`, human only |
| `GET /grants[/{id}]`, filters `principal` and `state`, the list paged | 200 | `viewer`, installation-wide |
| `GET /cluster-deletions[/{id}]`, the list paged (§3.6) | 200 | `viewer`, installation-wide |

Both `POST`s take an idempotency key and the expected epoch as every mutating
request does (§7, §9.1). A grant names its subject by issuer and subject, so
that a person can be granted a role before their first sign-in: the principal
row is created as an identity revocation creates one (§10), except that a
subject `deniedSubjects` lists gets no row. A subject that is revoked or listed
is refused `409 conflict` with a `rule` of `subject-revoked`. An issuer other
than the configured one, an empty subject, an unknown cluster, a repeated
cluster, `clusters` that is empty or names more than 256, a body with both
scopes or neither, and `admin` with `clusters` are `422 validation-failed`. A
revocation of a grant that does not exist is `404 not-found`, and of one that
reads `revoked` or `earlier-epoch` is `409 conflict`. A person who holds no role reads their own
issuer and subject from `GET /identity` and gives them to an `admin`. `subject`
is an object so that a later way of signing in can name a person in another
form.

**The grant resource** (choices of the change that built the routes, not the
owner's, and reversible). A grant answers `id`; `principal`, its subject's;
`role`; `installation`; `clusters`, `null` for an installation-wide grant;
`reason`; `grantedBy`; `grantedRole`, `null` for the subcommand's; `epoch`;
`at`; `act`; `state`; and `end`, `null` or the revocation's `revokedBy`,
`role`, `reason`, `act`, `epoch` and `at`. A revocation answers `grant` and
those six. The list's `principal` filter is an `idn` identifier, and a filter
that names no value of its kind is `400 invalid-request`. In a body,
`installation` is `true` where it is given; a role that is none of the five is
`422 validation-failed`; and a `reason` that is blank or longer than 1,024 bytes
is `400 invalid-request`, as an approval revocation's. A grant of clusters is
answered with `installation` `false` and its `clusters` in the order sent; the
clusters are looked up in T5h without a lock, and one that no row holds is named
in the `422`.

**Reading grants** (the lead's decision under the lead's mandate, 30 November
2026, not the owner's, and the owner may reverse it) needs `viewer`
installation-wide. This replaces "any role" in this section's first text: the
list names people and the clusters they hold roles on, other clusters than the
reader's included. A person reads their own roles from `GET /identity`. Not
chosen: a role on any one cluster.

**`GET /identity`** (the lead's decision, as above). `roles` stays the effective
roles (§10.3.4) held installation-wide, `[]` for none. A new member,
`clusterRoles`, lists each cluster, in identifier order, on which the person
holds a role beyond those: `cluster`, and `roles`, the effective roles there,
those held installation-wide included; `[]` where there is none, and for a
service. A cluster whose roles add nothing to `roles` is not listed, so a
cluster may be absent from the list that a grant of the same role on it, or a
mapping of one, names: a client reads one list per cluster and merges nothing.
Both sources count, the mapping's and the stored grants'. Reason: `roles` keeps its meaning for a client that
reads it. Not chosen: a scope beside each role in `roles`.

**Audit.** Each change is an act (§10.5), in the transaction that makes it:
`grant.create` and `grant.revoke`, recorded under `admin` (the tool's grant
below under no role, as a tool's act is), with the grant and the subject's
principal as subjects (owner: each change is recorded). A change
of the group mapping is a change of deployment configuration: it writes no act,
and the server records nothing about it.

**A request's roles.** For a human, evaluated on each request:

1. the **stored** set: the principal's `active` grants, none for a subject with
   no principal row;
2. the **mapped** set: the entries of the configuration's mapping whose group
   the request's token names;
3. the principal holds a role on a cluster where an entry of either set gives
   that role, or one above it, with a scope that covers the cluster. It holds a
   role installation-wide only through an entry whose scope is the
   installation.

**Taking both sets together is *derived*, a proposal for the owner to
correct:** neither source removes what the other grants. A service's roles are
its token row's, installation-wide as built, and its permissions are
unchanged. **Revoking a person ends both:** after an identity revocation
(§10.4) the subject cannot authenticate, whatever either set holds; no grant
end is written, and the person's grants read `subject-revoked`. A revoked grant
stops giving its role at the next request after the revocation commits, where a
removed group waits for the token to expire (§10.1); an event stream already
open still ends no later than its token (§8.3). Approvals already given stand
(choice §17.23). The end of a rule whose author lost the approving role
(§10.3.3, "A lost role"), `warden` on the ladder, is judged for the rule's own
cluster.

**The mapping.** Each mapping from a group to a role carries a scope (owner
decision, 30 November 2026, 09:32 CET, kept by the 09:47 one). Under
`auth.roles`, each entry of a role names a `group` and exactly one of
`installation: true` and `clusters`:

```yaml
auth:
  roles:
    admin:
      - {group: bw-admins, installation: true}
    warden:
      - {group: bw-site-a, clusters: [cl_aaaaaaaaaaaaaaaaaaaaaaaaaa]}
```

`admin` takes `installation` only, and the server refuses to start with any
other shape (API revision 32): a group name written alone, as an earlier
configuration wrote it; a key other than `group`, `installation` and
`clusters`; both scopes or neither; `installation: false`; no group;
`clusters` that is empty, longer than 256, not a list of `cl` identifiers or
repeating one; and `admin` with `clusters`. Each message names the field and the
entry (`auth.roles.warden[1]`), and a group name alone is told both shapes that
replace it. It is never read as installation-wide, so a deployment that does
not rewrite its file does not start, and none keeps or widens a role by
omission. A cluster identifier that no row holds covers nothing: only its form
is checked at start, since the database is not read then, and each request
keeps of a token's mapped clusters only those a row holds, so such an entry
gives no role on any cluster, reads nothing that a role on any cluster reads
and is not listed by `GET /identity`. `auth.roles` is read in one
path, from the parsed document and its source text, never by struct decoding, so
no way of writing the file skips a check. Every node under it is written plain:
an alias, an anchor, an explicit tag (a bare `!` included, which the parsed tree
does not keep, so each node must begin where its own value begins), a merge key
or a key that is no string is refused at start, since an alias stands for another
name than the one it is written as and a tag changes how a value is read. A bare
`!` in front of an empty value is refused too. The
file is read by lines too, so it is UTF-8 (a UTF-16 file, with or without a byte
order mark, a NUL byte and any other byte that is not UTF-8 are refused at
start), ends each line with `\n` or `\r\n` and holds no byte order mark: any
other line break (a lone carriage return, U+0085, U+2028, U+2029) or a byte
order mark, anywhere in the file, is refused at start with its line number.
**Why that input makes the position check exact.** For a file of that one kind
the parser (go.yaml.in/yaml/v3 as pinned) numbers a node's line from 1 by the
very line breaks the check splits on, and its column from 1 in characters
(code points) from the start of that line, a tab counting as one, which is how
the check indexes the same lines. A node's position is where its own written
form begins, a tag, an anchor or an alias included, so a node whose own value
does not begin there has a property written in front of it and is refused. The
divergences known are these and each is closed: a file the parser reads in
another encoding (refused above), line breaks the parser counts and a split on
`\n` does not (refused above), a node with no text of its own, an empty value,
which sits where a property in front of it begins (so a `!` there is refused),
and a literal or folded scalar, whose indicator is no value (refused as a
role, a group or a cluster). A character the parser itself rejects (a control
character, a surrogate, U+FFFE, U+FFFF) ends the load before any node exists,
and a second document is refused before the roles are read. An `auth.roles` that is empty, `~` or `null`, written with no tag, is
no roles; any other null form is refused. The `installation` key takes the YAML
boolean `true`, never a word such as `yes` or `on`. Each entry is checked once
more on the value that was read. A person's roles on a
cluster are those of every entry whose group their token names and every active
stored grant that covers it, as a union (§10.6 "A request's roles"); a token
that names a group of a scoped entry gains that role on those clusters at its
next request, and loses it when its token no longer names the group.

**Transactions**, in §5 rule 5's order. A transaction here that reads "still
`admin`" reads the actor's grants by a statement after it locks the actor's
principal, or takes the role from the request's token through the mapping.

| # | Transaction | Locks and checks | Writes |
| --- | --- | --- | --- |
| T5h | Grant writing | key lock; installation state `FOR SHARE`; the actor's and the subject's principals `FOR SHARE` in id order, neither revoked, the actor still `admin`; the named clusters, read without a lock | the grant, timed after the act-order lock, idempotency record, act |
| T5i | Grant revocation | key lock; installation state `FOR SHARE`; in id order, the actor's principal `FOR SHARE` and the subject's `FOR NO KEY UPDATE` (the stronger alone where they are one), the actor not revoked and still `admin`; the grant reading `active` or `subject-revoked`, read after those locks; for a `warden` or `admin` grant, the subject's rules on the clusters it covered, but for those of a lapsed epoch, `FOR UPDATE` in id order, then, by a statement after those locks, those unexpired with no recorded end | the grant's end and the rules' ends, timed after the act-order lock, idempotency record, act |

**One lock covers a principal's grants.** Every revocation locks the subject's
principal `FOR NO KEY UPDATE`. These transactions, which hold their actor's
principal `FOR SHARE`, read the actor's grants again by a statement after that
lock: approval, approval revocation and a plan's cancellation (§10.3), writing
and revoking a rule (§10.3.3), hiding a stored copy (§3.2.1), T5h and T5i. A
revocation therefore either committed before that read, which sees it, or waits
for the transaction. No grant row is locked, and §5 rule 5's order gains no
place. The lock is not `FOR UPDATE`, for the reason §10.3.3 gives for a lost
role. **Two `admin`s revoking each other** do not deadlock: both take the two
principal rows in id order, so the second waits on the first of them before it
holds either; after the first commits, the second reads its own grant ended and,
with no mapped `admin`, is refused `403 forbidden`.

**Holding the lock does not by itself make a transaction read again.** So these
read their actor's grants again too: identity revocation, recovery entry and
exit, a recovery scope's mark, release and accounting, an attempt's accounting,
an operation's takeover and resolution, and freeze and unfreeze (all `FOR
SHARE`; identity revocation holds it `FOR UPDATE` where the actor revokes
themself). Plan creation (`FOR SHARE`) and the lost role (`FOR NO KEY UPDATE`,
§10.3.3) hold the principal and judge the roles the request read before the
transaction. Such an act, and one of a route that takes
no such lock, can therefore commit after a grant was removed while the request
ran, as after any change of role. Neither case is tested.

**A revoked grant ends the subject's rules** (the lead's decision under the
lead's mandate, 30 November 2026, 11:10 CET, not the owner's, and the owner may
reverse it). Revoking a stored `warden` or `admin` grant ends, in the same
transaction, each standing approval rule the subject wrote, not of a lapsed
epoch, unexpired and with no recorded end, on a cluster the grant covered
(every cluster for `admin`). It does so **also where a mapping or another
stored grant still gives the role**, so replacing a grant ends the rules too,
and their author writes them again. Reason: it only tightens, and ending too
much costs writing a rule again. Not chosen: leaving the rules until the
server sees their author without the role, they expire or somebody revokes
them; a removed person may send no further request. The end at such a request
(owner decision, 29 November 2026) stays for a role lost another way. *Derived:*
the end's `cause` is `author-grant-revoked`; the rule resource's `end` names
the grant, in a member `grant` (the build's choice of name, `null` for every
other cause), and its `revokedBy`, `role`, `reason` and `act` are `null`, since
the grant's end holds them. It acts as any recorded end (§10.3.3): an uncommitted
plan the rule approved reads `revoked` with the reason `author-grant-revoked`,
and a committed operation is not reached.

**The first `admin`, and the way back.** With an identity provider, a group
mapped to `admin` gives one. For a deployment that uses stored grants alone,
and for the way back when no `admin` can act, the owner decided on
30 November 2026, 11:18 CET
([the answer](https://github.com/ginsys/bronzeward/issues/1312#issuecomment-7275430875),
option A of the question: a tool on the server may grant `admin`, at any
time):

> when you setup a test instance of bronzeward for me to look at, you also provision users, including an admin, for me. sounds like there already is a way to do that? I propose a tool that only works in the context of the bw server (like in a container kubectl exec command); could be an extra paranmeter to the servce binary, does not need a dedicated binary?
> would always work so A

- **The decision, as recorded there:** a subcommand of the server binary,
  beside `bronzeward token`. It needs the server's configuration and database
  access, works at any time, whatever grants exist, records the operator, and
  no API route does what it does.
- **The rest of this paragraph is *derived*.** The subcommand grants `admin`,
  installation-wide, and no other role, and revokes nothing: a grant is revoked
  through the API. It takes the person's OIDC subject under the configured
  issuer, a reason and the operator. Its name and flags are the build's choice:
  `bronzeward grant-admin -config <file> -subject <subject> -reason <text>
  -operator <subject>`, which prints the grant's identifier. It creates
  the principal rows of the subject and the operator where they have none and
  checks them as the token tool does (§10, §10.2): a subject or an operator
  that is revoked or listed in `deniedSubjects` is refused. Its transaction
  takes installation state `FOR SHARE` first, as every tool transaction that
  issues a token does (§10.2), then the two principals `FOR SHARE` in id order,
  and writes the grant, with the operator as who granted it and no role, and an act
  `grant.create` `via` the tool. It has no actor to read again and takes no
  idempotency key, so running it twice writes two grants.

Not chosen (the options of the question, the reasons *derived*): the tool only
while no `active` stored `admin` grant exists, which gives no way back where
the one who holds it cannot sign in; and no tool, with `admin` from the
mapping alone, which lets no deployment run on stored grants only. Making the
first person to sign in `admin` is excluded: no role is given automatically
(owner decision, the rework). Without an identity provider there is no sign-in
at all: that is the small installation, a future setup option
([ginsys/bronzeward#1332](https://github.com/ginsys/bronzeward/issues/1332)),
not designed. This section does not close it off, since a grant names a
principal and no group or token. A human principal today requires an issuer
and a subject, so that design brings its own sign-in and says how the tool
names a person there.

**Recovery mode and restore** (owner decision, 27 December 2026: a backup
restores as it was, rights included, and a `warden` assesses them after the
restore). Recovery-mode entry ends no stored grant, automation token or standing
rule. Each is as the backup had it, in recovery mode and after it. Approvals,
scope releases, fences and claims still end at an entry (§15 item 11). The
server's release (execution and recovery §7.7) rests on the entry's own act and
does not read the entering person's grants again; it stops once that person is
revoked or listed in `deniedSubjects`.

- **What happened after the backup is lost, for rights as for data.** A token,
  grant or rule revoked after the backup was taken works again, and one written
  after it is gone.
- **`deniedSubjects` is what keeps a revoked person or service out**, and it is
  set before the server starts on the restored database (§10.4): recovery mode
  can end by itself, and restored rules approve from that moment. A listed
  subject's grants give nothing, its token is refused and its rules read
  `revoked`.
- **After recovery mode ends, a restored token can create a plan that a restored
  rule approves: a worker changes with no person acting.**
- **In recovery mode no standing rule approves a plan**, one written before the
  entry or after it (§10.3.3). A token does there what its roles and permissions
  give it, inside §12.2's limits: it never approves, starts an apply, unfreezes,
  records recovery, grants or revokes.
- **Before entry** a recovery start serves the liveness probe and
  `POST /recovery/entries` only (§12.2). A restored `admin` grant, one revoked
  after the backup included, can make the entry.
- **The subcommand above may run before entry.** It writes to the database
  itself, not through the process §12.2 holds back, so its grant and act are
  recorded in the restored epoch. It is the way to make the entry where neither
  the mapping nor a restored grant gives `admin`.
- In recovery mode a revocation is accepted as every act that only removes
  authority is, and writing a grant is accepted installation-wide: it changes
  nothing on a machine, and scopes are accounted for by people who hold roles
  (§12.2).
- **What an earlier version's entry ended before the update stays ended.** The
  migration records every epoch but the one current when it runs as lapsed, and
  a row of a lapsed epoch reads `earlier-epoch` and gives, authenticates and
  approves nothing. An entry of this version lapses none.
- **During a rolling upgrade** an earlier version's server acts by its own
  rules (§11 rule 8 item 3). It refuses restored rights this version accepts.
  But it approves by a rule written after the entry, in recovery mode too,
  though it still commits no plan for a machine that is not released; its
  grant revocations and lost-role ends skip a rule written before an entry; and
  an entry it makes leaves the older rights working on this version.
- Not chosen: ending every grant, token and rule at the entry, as earlier
  versions did, so that each was written again after every restore.

**Checking a scoped role.** The paragraphs from here to "Pages and commands"
are the lead's decisions under the lead's mandate, 30 November 2026, not the
owner's, and the owner may reverse them, except where one names the owner.

**Where the check happens** (choice §17.69). The check before any transaction
(§10.3) first admits a principal that holds a role of the route installation-wide
or on some cluster, and refuses any other `403 forbidden` as today. Where the
route has a cluster (table below), the handler then reads it from the path or the
body and checks the role there: before the idempotency lookup (§7.2), before a
human's principal row is created (§10) and before any other check that reads the
resource. So a retry by a person who has lost the role on that cluster answers
`403`, not the stored answer; for an installation-wide role that is so today, and
for a scoped role it is new. A resource that does not exist is answered as today.
A route whose row below reads "none" needs its role installation-wide, `GET
/identity` and the reads under "Reads for a role on any cluster" excepted. A
transaction that reads its actor's grants again (above) judges the role on the
same cluster. A refusal on a
cluster is `403 forbidden` naming the route's roles (§9.4), which tells a person
with a role elsewhere that the identifier exists. Reason: a replay answers
without running the request's transaction body, so a check made there would
answer a person who lost the role. Not chosen: the check inside each
transaction; `404` for another cluster's resource.

**Where each of the 123 operations of §10.3.4 finds its cluster.** The route's
floor does not change; it is checked on the cluster named here.

| Cluster read from | Operations | Count |
| --- | --- | ---: |
| the path | `GET /clusters/{id}`, `POST /clusters/{id}/first-keys`, `GET /clusters/{id}/talos-access`, `GET /clusters/{id}/proposals`, `GET /clusters/{id}/document-kinds`, `GET /clusters/{id}/configuration`, `POST /clusters/{id}/talosconfigs`, `POST /clusters/{id}/kubeconfigs`, `GET /clusters/{id}/changes`, `POST /clusters/{id}/changes`, `DELETE /clusters/{id}/changes/{change}`, `GET /clusters/{id}/changes/comparison`, `GET /clusters/{id}/versions`, `GET /clusters/{id}/versions/{release}`, `GET /clusters/{id}/unnamed-images` | 15 |
| the machine | `GET /machines/{id}`, `GET /machines/{id}/observations`, `GET /machines/{id}/position`, `GET /machines/{id}/timeline`, `POST /machines/{id}/talos-endpoints`, `POST /machines/{id}/names`, `POST /machines/{id}/freezes`, `POST /machines/{id}/unfreezes`, `GET /import-base-revisions/{id}`, `GET /import-base-revisions/{id}/document`, `POST /import-base-revisions/{id}/hides` | 11 |
| the draft | `GET /drafts/{id}`, `GET /drafts/{id}/impact`, `PUT /drafts/{id}/fragments/{name}`, `DELETE /drafts/{id}/fragments/{name}`, `PUT /drafts/{id}/profiles/{name}`, `DELETE /drafts/{id}/profiles/{name}`, `PUT /drafts/{id}/assignments/{machine}`, `DELETE /drafts/{id}/assignments/{machine}`, `PUT /drafts/{id}/adoptions/{kind}/{name}`, `DELETE /drafts/{id}/adoptions/{kind}/{name}`, `POST /drafts/{id}/adoptions/{kind}/{name}/detachments`, `POST /drafts/{id}/discard`, `POST /drafts/{id}/publications`, `PUT /drafts/{id}/import-bases/{machine}`, `POST /drafts/{id}/proposal-acceptances` | 15 |
| the ingestion: the cluster its staging claim records, for an import and a draft update alike | `GET /ingestions/{id}`, `GET /ingestions/{id}/review`, `POST /ingestions/{id}/marks`, `POST /ingestions/{id}/continuations`, `POST /ingestions/{id}/takeovers`, `POST /ingestions/{id}/abandonments` | 6 |
| the release | `GET /releases/{id}`, `GET /releases/{id}/machines/{m}/review`, `POST /releases/{id}/machines/{m}/equivalence-checks` | 3 |
| the plan, or the approval's plan | `GET /plans/{id}`, `POST /plans/{id}/cancellations`, `POST /plans/{id}/approvals`, `POST /plans/{id}/apply-starts`, `GET /approvals/{id}`, `POST /approvals/{id}/revocations` | 6 |
| the rule | `GET /approval-rules/{id}`, `POST /approval-rules/{id}/revocations` | 2 |
| the operation: its draft for a `publish` or `ingest`, its own cluster for a plan's | `GET /operations/{id}`, `GET /operations/{id}/events` | 2 |
| the assignment | `GET /assignments/{id}`, `GET /assignments/{id}/revisions`, `GET /assignment-revisions/{id}` | 3 |
| the body's `cluster` | `POST /drafts`, `POST /machines`, `POST /approval-rules` | 3 |
| the body's `machine` (an ingestion's draft is of that cluster, or `422` as today) | `POST /plans`, `POST /ingestions` | 2 |
| the cluster of each plan the body names, judged in the transaction (T5k); the check before it admits a `warden` of any cluster | `POST /approvals` | 1 |
| each row listed | `GET /clusters`, `GET /machines`, `GET /drafts`, `GET /assignments`, `GET /ingestions`, `GET /releases`, `GET /plans`, `GET /operations`, `GET /approval-rules` | 9 |
| the fragment or profile; a library one has none | `GET /fragments`, `GET /fragments/{id}`, `GET /fragments/{id}/revisions`, `GET /fragment-revisions/{id}`, `GET /fragments/{id}/adoptions`, `GET /profiles`, `GET /profiles/{id}`, `GET /profiles/{id}/revisions`, `GET /profile-revisions/{id}`, `GET /profiles/{id}/adoptions` | 10 |
| none: these span clusters | `GET /dependencies`, `GET /dependencies/{id}`, `GET /dependencies/{id}/releases`, `GET /dependencies/{id}/alerts`, `GET /dependency-alerts` | 5 |
| none | `GET /identity`, `POST /identity/token-renewals`, `GET /server`, `GET /principals`, `GET /acts`, `GET /recovery`, `POST /clusters`, `POST /discoveries`, `GET /grants`, `GET /grants/{id}`, `GET /cluster-deletions`, `GET /cluster-deletions/{id}` | 12 |
| none: `admin`, which is installation-wide only | `POST /recovery/entries`, `POST /recovery/exits`, `POST /recovery/scopes/{machine}/marks`, `POST /recovery/scopes/{machine}/releases`, `POST /recovery/accountings`, `POST /operations/{id}/attempts/{attempt}/accountings`, `POST /operations/{id}/takeovers`, `POST /operations/{id}/resolutions`, `POST /identity-revocations`, `POST /grants`, `POST /grants/{id}/revocations`, `GET /clusters/{id}/deletion`, `POST /clusters/{id}/deletions`, `GET /identities` | 14 |
| none: the library spans clusters, so installation-wide only (§10.6 "The library") | `PUT /library/fragments/{name}`, `DELETE /library/fragments/{name}`, `PUT /library/profiles/{name}`, `DELETE /library/profiles/{name}` | 4 |
| **All** | | **123** |

`GET /identity` needs no role, as today. A service's roles are
installation-wide, so nothing here changes what a service may do.

**Reads and lists** (choice §17.70). A read of one cluster's resource needs the
route's floor on that cluster, whatever "any role" in §9.2 says today. A list
holds only the items the reader may read, each page filled from those; a filter
that names a cluster or a machine the reader may not read gives an empty page. A
list under one resource (its revisions, observations, timeline or events) is
refused with the resource. `GET /acts`, `GET /recovery` and the five dependency
reads need `viewer` installation-wide. Reason: a scope that did not limit reading
would show a person of one cluster every other. Not chosen: reads that ignore the
scope; filtering the dependency and alert reads row by row.

**Confirming the epoch** (choice §17.70). A person without `viewer`
installation-wide cannot read `GET /recovery`, which clients read to learn the
epoch before the scoped roles of this section, in three places: before the first
send, where a client has seen none; before a repeat, one the operator asks for
included (both
[client contracts §8.4](client-contracts.md#84-idempotency-and-ambiguous-responses)
item 3); and before acting on a change of epoch (§9.1; the web client, when a
write's answer names another epoch than one it recorded after the send,
[client contracts §8.5](client-contracts.md#85-epoch-changes)). Both clients
confirm the epoch with `GET /identity` in all three, and that is built: it needs
no server change and takes no API revision. `GET /identity` needs no role and
carries `Bronzeward-Epoch`, and the principal and epoch checks stay.
Under the recovery-start flag before the entry commits it is refused as `GET
/recovery` is (`409 recovery-mode-active`, §12.2), and it answers `401` and `503`
as every read does: a client treats these as it does today, and a confirming read
that yields no epoch sets the write aside. The two differ for a credential that
holds no role, which `GET /identity` answers: a person who has lost every role
then sends the repeat, which is refused `403 forbidden` and runs nothing. For a
credential that reads both, the two reads decide alike, since each names the
epoch of one installation-state read (§9.1). `GET /recovery` still needs
`viewer` installation-wide, so the command-line `status` command and the web's
recovery banner show what it says to such a viewer only, and show the rest
without it, which is built too. `status` shows the epoch and whether recovery
mode is on from the headers of its other answers, says that the entry and the
scopes need `viewer` on the whole installation, and in `json` and `yaml` carries
`recovery` as `null` with the epoch and the recovery mode beside it as `epoch` and
`recoveryMode`; the banner shows the recovery mode and says the same in one
sentence, and names no epoch or scope. A refusal of `GET /recovery` other than
`403 forbidden` is not this case and keeps its own handling in both.

**Reads for a role on any cluster** (owner decision, 30 November 2026, 22:16
CET,
[record](https://github.com/ginsys/bronzeward/issues/1346#issuecomment-7292243872)):
a role on any one cluster reads `GET /server`, `GET /principals`, which answers
the identifiers it is given and lists nothing, and the shared fragment and
profile library, its adoption reads included. Writing a library entry still
needs an installation-wide `author`. Not chosen: the server and the library
without the names, which would show only identifiers to a person with a role on
one cluster; installation-wide roles only, under which such a person could not
edit a draft that uses shared fragments.

**Other clusters' names** (choice §17.70). A draft impact's `otherClusters` and
an adoption read's items leave out each cluster the reader may not read, and
everything the answer says about it. The refusal of a duplicate machine identity
key (§9.4) leaves out the `machine` member where that machine's cluster is one
the caller may not read. Reason: these answers about the reader's own cluster
would otherwise describe another. Not chosen: naming them without detail.

**Creating a cluster and discovery** (choice §17.71) have no cluster yet:
`POST /clusters` and `POST /discoveries` need `warden` installation-wide from a
person (a service: as §10.3.4 says). Cost: a `warden` of one cluster cannot
discover. Not chosen: `warden` on any cluster.

**The library** (choice §17.72). A library entry, a write or a removal, needs
`author` installation-wide: it moves what every cluster may adopt. An adoption
entry, an adoption removal and a detachment need `author` on the draft's cluster
(§3.1.1). Publication moves the shared head, so a draft that holds a library
entry is published with `publisher` installation-wide; any other draft needs
`publisher` on its cluster. Not chosen: any `author` writing a library entry in
any draft, as today; `publisher` on the draft's cluster for such a draft, on the
ground that an installation-wide `author` wrote the entry. A save with no draft
(§3.1.3) needs `author` installation-wide from a person
and `publisher` installation-wide from a service.

**The role an act records** (choice §17.69). §10.3.4's rule holds on the cluster
the check used: the act records the lowest role that admits it there. A
cancellation records `publisher` where the caller created the plan and holds it
on the plan's cluster, else `warden` there. Reason: one rule, with scopes or
without. Not chosen: recording the highest role held.

**Pages and commands** (choice §17.68). `bronzewardctl grant
create|list|show|revoke`, and a Grants page for `admin`. These are names only:
their forms belong to the change that builds them. Reason: one command for each
thing the grant routes do. Not chosen: leaving the names to the build.
The commands' forms, chosen by the change that built them (the lead's, not the
owner's, and reversible): `grant create --iss <issuer> --sub <subject> --role
<role> (--installation | --cluster <cluster>...) --reason <text>`, `grant list
[--state <state>]`, `grant show <grant>` and `grant revoke <grant> --reason
<text>`; `create` and `revoke` ask y or N.

**Not designed:** a scope of an organisation or tenant, or a project, which
waits for a design discussion with the owner (design §17.2).

## 11. Migrations

Design: [§7.2](../design/Talos_Configuration_and_Machine_Management_Design.md#72-relational-revision-model-and-backend-contract),
[§14.2](../design/Talos_Configuration_and_Machine_Management_Design.md#142-operator-owned-database-and-vault-services).

The migrations are embedded in the binary, numbered, and forward-only. Each
runs as one transaction on one connection:

```sql
BEGIN;
SELECT pg_advisory_xact_lock(<constant key>);
SELECT 1 FROM schema_migrations WHERE version = $v;   -- present: skip
-- the migration's statements
INSERT INTO schema_migrations (version, name, checksum, applied_at)
VALUES ($v, $name, $checksum, now());
COMMIT;
```

This is DB's runner: a failed or killed migration left nothing of itself, and
four concurrent runners applied each version once under the lock; without the
lock, three of four failed on a catalog unique index
([DB §4.6](../design/research/20260924-database-semantics.md#46-s6-migrations),
rows 022–026).

Rules **(choice §17.24)**. Of updating without a stop
([ginsys/bronzeward#1598](https://github.com/ginsys/bronzeward/issues/1598)),
the schema versions, the floor, the update and the stop (rules 1, 2, 7, 9 and
10) are built, with the release workflow's check of rule 7. Each item of the
evidence below has a test or a CI job. The CI job `previous-release` runs
evidence 1 and the command line of evidence 2, with both releases' servers on one
database. The job `previous-release-web`
runs each release's console against the other release's server, each pairing on
databases of its own that the next release migrated, as far as the sign-in, the
machine list and one saved fragment, not the other pages.

1. Migrations run only through the explicit `migrate` command; `serve` never
   migrates. A deployment runs `migrate` before `serve` at every start of a
   server, while servers of the previous release keep serving. `migrate` holds
   an advisory lock for its whole run, so runs follow one another: each step is
   applied once, and a run that waited finds it recorded and skips it, and
   makes its checks of rule 9 against what the earlier run left. A `migrate` that finds a
   newer schema which admits its program (rule 7) changes nothing and
   succeeds.
2. `serve`, and every other command run on the server host that uses the
   database except `migrate`, refuses unless the schema admits its program
   (rule 7). An older schema, a floor above the program and an edited migration
   are each refused with a message naming the versions. `migrate` runs on an
   empty or older schema, which is what it is for; it still refuses a floor
   above its program, an edited migration and a skipped release (rule 9).
3. A migration touches no provider and dispatches nothing.
4. A migration never rewrites existing rows of an immutable table and removes
   no column or table of an immutable record. It waits for a table lock no
   longer than a bound (`lock_timeout`, 5 s, set after the advisory lock is held),
   then fails and is run again. The bound does not limit how long a step holds
   a lock: a step whose time grows with the stored rows blocks writers while
   it runs, none is designed or tested, and a release that needs one says so
   and is installed with every server stopped.
5. There is no downgrade. Undoing a migration means restoring a database
   backup, which is a restore (§12). Running the previous release again is not
   a downgrade: the schema stays as it is (rule 9).
6. The schema freezes at the first published release, pre-release or not, and
   rules 4 and 7 to 10 bind from it. That release is `v0.1.0-alpha.1`
   (24 December 2026). Until that release the schema is one
   migration, `0001_schema.sql`, edited in place: a schema change edits the
   statement that creates what it changes, and no migration alters another. A
   database that a build from before that release migrated from another version
   of that file fails the checksum comparison and is recreated; nothing upgrades
   it. Any other database that is refused over a migration's name or checksum is
   kept as it is: the build and the database do not belong together. From that
   release on, its
   migrations are never edited and every change is a new one. Tests may still
   start from an empty database, and an operator may choose to start over on a
   new database, losing what the old one holds. Owner decision, 23 December
   2026, in two answers: "A earlier rule stays in general for your tests,
   otherwise choice of the user / B for the specific deploy on the kube
   cluster"; then "A" to "Keep the data from alpha.1 on: Every database change
   ships with an upgrade step, so any user can upgrade alpha to alpha without
   losing data and without a stop. Our own tests may still start from an empty
   database. On kube you may still choose to start over." For the schema, this
   replaces the freeze point of owner decision BW-262-firstrel-1
   ([ginsys/bronzeward#262](https://github.com/ginsys/bronzeward/issues/262)).
   **The first release**, as other sections use the term, is still the first
   tag without a pre-release suffix.
7. **Versions and the floor.** A program carries two schema versions: its own,
   *n*, the highest migration it embeds, and the previous one, *p*, the *n* of
   the release published before it (the first published one has *p* = *n*). Every
   later published release adds at least one migration, an empty one if the
   schema does not change, so *n* > *p*. The release workflow refuses to make a
   tag whose *n* is not above the previous release's, or whose *p* is not that
   release's *n*. `SchemaFloor` records the
   floor, the lowest *n* that may use the database. It is a single row of its
   own that only `migrate` writes: every new connection reads it without a lock,
   and raising it does not wait for the transactions that hold
   `InstallationState`, one of which may belong to the cut-off server whose
   session the update is about to end. A schema admits a program
   when migrations 1 to *n* are recorded with matching names and checksums and
   the floor is at most *n*. Migrations above *n* are unknown to the program
   and allowed. A program therefore runs on its own schema and on any later one
   the floor still admits it to.
8. **What a release may change.** The previous release reads and writes the
   database while the new one does, and may be started again afterwards.
   1. A migration may add tables, columns that are nullable or have a constant
      default, indexes, and constraints that every row the previous release
      writes satisfies.
   2. A value the previous release cannot read (a state, a kind, an event, a
      stored format, a provider object) is read by release *r* and written no
      earlier than release *r*+1.
   3. A new restriction, such as a time window on an approval, is stored no
      earlier than the release after the one that enforces it. Otherwise a
      server of the previous release acts past it.
   4. Release *r* removes or tightens only what release *r*−1 neither reads nor
      writes.
9. **The update.** Before its first step, and also when it has no step to
   apply, `migrate` acts on its program's *p*.
   1. It refuses, changing nothing, when the database is not empty and its
      highest applied version is below *p*: a release was skipped. The operator
      stops every server, confirms that they are stopped as §12.2 describes,
      and runs `migrate --servers-stopped`.
   2. It raises the floor to *p*, if the floor is lower, and commits. An empty
      database has no server to keep out yet: its floor is written in the
      transaction that records the installation, and item 3 runs again after it.
      A program refuses to record the installation of a schema newer than its
      own, which a stopped first installation can leave.
   3. It ends every database session of a Bronzeward program whose *n* is below
      the floor, waits until those sessions are gone, and fails before its
      first step if one is not. A program names its *n* in the session's
      `application_name`, whatever the DSN says. The role `migrate` connects as
      must be able to end the servers' sessions.
   4. Every program checks the floor on each new database connection before
      its first use, and drops the connection when the floor is above its *n*.
      A server that was cut off and returns therefore writes nothing: its
      session was ended, and its next one is refused. A connection pooler
      between a server and the database must pool by session; with pooling by
      transaction these two steps do not reach the server, and it is not
      supported. A session pooler must also reset a database session when its
      client leaves, which releases the session's advisory locks; without that,
      a killed `migrate` leaves its lock held and the next run waits with no
      limit. No pooler is measured.

   One release at a time is therefore supported in both directions. After
   release *r* has migrated, servers of *r* and *r*−1 run side by side, and
   *r*−1 can be started again, also after *r* removed something (rule 8 item
   4), with no restore. Going back two releases needs a restore. Skipping any
   release, a patch release included, needs a full stop: each has its own *n*,
   so `migrate` sees every skip. The clients' compatibility is one release too
   ([client contracts §7](client-contracts.md#7-compatibility-and-versioning)
   item 6).
10. **Stopping a server.** On `SIGTERM` or `SIGINT` a server accepts no new
    request, claims no new job and starts no new send. A request already open
    that would claim an ingestion job, and has not passed the server's last check
    before its `COMMIT` when the signal comes, is answered `503`
    `dependency-unavailable`, and its transaction commits nothing. Running
    jobs are cancelled; a claim not released by then, one committing at the
    signal included, is left to its lease and the sweep
    ([compilation §3.5](compilation.md#35-expiry-abandonment-and-restoration)).
    The server waits for a send in flight and records its response, no longer
    than that attempt's transport
    deadline plus 5 seconds for the record, and then exits. An attempt already
    being recorded when the signal comes is sent. After the signal it takes no
    completion observation, and it renews its registration until the send has
    ended, so no other server takes the operation over while it is in flight. A
    second signal ends the process at once. A listener that fails, the API's or
    the health listener's, stops the server the same way and makes it exit with
    an error that names the failure. Where the other listener fails in the same
    instant, the error may name only one of the two. The whole wait is bounded by
    `execution.maxTransportDeadline` plus 15 seconds, counted once from the first
    signal or failure, and the health listener is closed last. A send it
    did not record is treated as today: the operation is unresolved after a
    takeover and is never sent again. A plan made under a higher maximum keeps
    its own deadline, so its send can outlast that bound and is then one the
    server did not record. The deployment's stop grace period exceeds that
    longest deadline by at least 30 seconds.
11. **The library check.** A release can carry another Talos library, which may
    refuse a configuration that the previous one accepted
    ([compilation §10.1](compilation.md#101-selection-the-go-machinery-in-process)).
    A refused configuration then stops every publication that composes it. The operator
    command `bronzeward check-library -config <file>`, run from the new release after
    its `migrate` and before its servers, names such configurations; no route
    serves it, and no start of a server runs it.
    1. For every cluster it compiles what the next publication would: the
       cluster as it stands, each machine on the import base that a publication
       takes with no entry for it (§3.2: a published split, else its Applied
       release's), and the same after each open draft. It takes the publication's own snapshot, pinned
       reads (§6, [compilation §6](compilation.md#6-resolution-order-and-composition))
       and compiler, under the metadata and compiler identities, and holds the
       plaintext in memory only. A machine whose Applied release was adopted, not
       applied, still runs what it was imported with. For the cluster as it stands
       the command therefore also compiles the import base of that release alone,
       with no fragment, and names it `as imported`; where the publication
       composes just that import base, or neither can be compiled (the contract, or a
       secret or source of the machine that cannot be read), it gives one result
       and says `also as imported`. Where the snapshot cannot read a source, the
       whole cluster is not checked, on one line, as item 2 says.
       A Talos CA key in an import is the one the cluster's latest first-key act
       names, as in a publication.
    2. It goes on where a publication stops, so one run names every refused
       configuration, with cluster, draft, machine and the refusal a publication
       would give. A machine whose secret cannot be read, its import included, and a
       whole cluster or draft that no publication could compose, are `not checked`,
       with the cause.
    3. It writes nothing to the database or to a secret's path, reads no node, and
       prints no secret value. Where the server signs in to the provider with its
       pod's token, so does the command. It succeeds only when nothing is refused and
       nothing is left unchecked; what item 5 names for the update to saved versions
       fails nothing, apart from a newest release that is refused or not checked.
    4. It does not cover a machine changed outside Bronzeward since its import, a
       fragment that no covered machine composes, or a configuration only the
       node refuses. Apart from such an import, and from item 5, it judges what the next publication
       gives a machine, not what the machine runs until the newest release is
       applied. It judges each machine on its own, so it does not cover what a
       publication refuses by comparing machines, or because a draft's inputs moved.
    5. It says what the update to saved versions (§3.8) changes. It names every open
       draft, also of a cluster with no import base. For each machine of a cluster's
       newest release, the version a save starts from, it composes that release's
       own texts, not the heads, as a save would (under the machine's present name and
       the cluster's latest first key), and names the machine where the configuration
       digest differs from the release's. It also names the machine whose imported text in
       that release is `not-settings` or over a bound. Where those texts cannot be
       composed and the cluster as it stands has no such line, the machine is refused
       or not checked, as item 2 says. A cluster that is already saved is not
       compared.

Evidence required of the implementation. Until a second release exists, a
test-only migration on top of the current schema stands for the next release.

1. The previous release's binary passes the database tests against the new
   schema, in CI.
2. One server of each release serves one database, and the command line and the
   console of each release work against each.
3. The previous release is started again after a migration that adds and after
   one that removes: its `migrate` changes nothing, and its server reads what
   the new one wrote.
4. A program below the floor refuses to start and is not ready.
5. A server is cut off during a write, the database is updated, and the server
   is reconnected: nothing it still writes arrives.
6. Servers starting at once apply each step once.
7. A server stopped with a send in flight records its response.
8. An update is killed at each of its steps in turn (after the floor commits,
   after the sessions are ended, and before and inside each migration) and run
   again. The end state equals that of an uninterrupted run, and servers of the
   previous release serve throughout.

DB tested the engine properties only. No v1 migration tool, online migration
of a large table or downgrade was attempted
([DB §6.2](../design/research/20260924-database-semantics.md#62-criterion-2-intent-ownership-queue-claims-migrations-restored-state)).

### 11.1 A cluster a later release saved

The next release adds saving in a cluster
([way of working](../design/way-of-working.md#the-build-order)). Rule 8 has this
release know a saved cluster before the next one writes one. **Nothing sets the
mark yet**, and no route writes a row of the three reference tables.

`cluster.saved` marks a cluster that a later release saved. This release knows
neither the shown names nor the saved items of such a cluster, so for a marked
cluster it:

- publishes no draft. A publication request is refused `409 conflict` with
  `rule: saved-cluster`. A publish operation that a server claims ends `failed`
  with that problem before anything is compiled, and the publication commit
  checks the mark again. A retry of a commit that already made its release is
  still answered with it.
- approves no plan by a standing rule (§10.3.3). A person can approve one.

For every cluster it also:

- counts the reference rows of waiting changes and of own texts in the orphan
  report (§6.4);
- reads a release in which a secret's source or override is an own text that
  the release was compiled from;
- removes the reference rows of a waiting change that a write replaces.

The release that sets the mark has two duties:

1. A save sets the mark while it holds every MachineState of the cluster
   `FOR UPDATE`, so a publication commit or a plan creation that waited for one
   sees it.
2. A save inserts its publish operation already `running` under its server's
   lease. A server of this release then takes it only when the lease has lapsed,
   and ends it `failed` as above.

A save that fails leaves the mark. This release then publishes no draft of that
cluster, although nothing was saved.

## 12. Restored state and the recovery epoch

Design: [§14.6](../design/Talos_Configuration_and_Machine_Management_Design.md#146-explicit-recovery-mode-after-restoration),
[§7.7](../design/Talos_Configuration_and_Machine_Management_Design.md#77-poc-deployment-profile),
[§7.8](../design/Talos_Configuration_and_Machine_Management_Design.md#78-poc-retention-and-recovery-policy).

A restore rewinds data, identifiers and fence generations together; a token
issued after the snapshot is issued again and passes the fence (DB §4.7, row
027). Bronzeward does not assume it can detect a rollback (design §14.6); the
operator enters recovery mode after restoring either service (design §7.7 duty
6). This section is the persistence half of that: what the epoch is, what entry
writes, and what a restored state means for each record. The procedure after
entry is execution and recovery's. The whole mechanism is design, not
evidence: no investigation exercised restoration with an epoch (DS §7; FR §9
item 4).

### 12.1 The epoch

`InstallationState` is a single row: the current epoch's identity, whether
recovery mode is in effect and the schema version; the floor is apart, in
`SchemaFloor` (§11 rule 7). `migrate` takes no lock on the row and writes it
only when the schema version changes. `RecoveryEpoch` rows are
immutable: identity, entry time, entering principal, the operator's reason and,
for an entry after a restore, each restored backup family with the backup's
identity and the time it was taken, so that the pairing duties of design §7.7
can be checked (execution and recovery, entry). The families are design §7.7
duty 1's three: `database`, `provider` and `credential-store`. An entry names
at least one, each at most once, a reason and `stoppedAt`, the time every
pre-restoration instance was stopped (execution and recovery §7.3 step 1),
which may not be in the future; the installation's own epoch, minted at
installation, has none of them.

An epoch is an **identity**: 128 random bits (§2), minted at installation and
at every recovery-mode entry, never issued again, and compared by equality
only, as execution and recovery's revision requires (§1.2 item 10)
**(choice §17.25)**. An approval, a
scope release, a fence, a claim and an automation token are valid only if the
epoch they carry is the current one. No counter orders epochs; where a reader
wants them in order, the entry time of their `RecoveryEpoch` rows orders them
for display, and decides nothing.

This answers DB §9's question. An epoch stored in the database is rewound with
it, so a counter is "greater than any value in the restored state" but can
equal an epoch issued after the snapshot and lost by the restore. A random
identity cannot repeat, so no epoch needs a source that survives the restore.
That argument is inferred, not measured. What the epoch cannot do is notice a
restore after which nobody entered recovery mode: then no new epoch exists,
and a pre-restore token reissued by the rewound fence passes, exactly as in DB
row 027. That residual is design §14.6's, and only the operator's entry closes
it.

### 12.2 Entry

Design §7.7 duty 6 has the operator enter recovery mode "before normal
startup", and design §13.7 item 5 and §14.6 give entering it to
`admin`. The two meet in execution and recovery's recovery start
**(choice §17.26)**:

- Before the restore of any backup family begins, the operator stops, or
  establishes as stopped, every controller and API process, and keeps them
  stopped until entry commits, except the single process started with the
  recovery-start flag after the restore (execution and recovery §7.2). A
  restore of OpenBao or of the credential store alone restores no database,
  so stopping processes only before they reach the restored database would
  fence nothing. This is an operator step: nothing here enforces it, and
  until entry commits the epoch fence cannot tell such a process from a
  current one.
- After a restore, the operator starts the service with a server-side
  **recovery-start flag**. The flag is process state, not database state. Under
  it the process runs no executor and no publish worker, runs no dependency monitor
  pass or watchdog until entry has committed
  ([dependency monitor §6.1](dependency-monitor.md#61-passes)), attempts no commitment or
  attempt transaction, and until entry has committed serves the liveness probe
  and `POST /recovery/entries` only. Every other request, reads, the other
  recovery routes and observation included, is refused with
  `409 recovery-mode-active`. The process then records nothing in the restored
  epoch that entry is about to fence (the server's subcommands, §10.2 and
  §10.6, write to the database themselves), and nothing is disclosed before
  entry to a credential that the restored database still accepts, such as an
  automation token revoked after the backup, which works again (§12.3).
  After entry, still under the flag and with the epoch its entry minted as its
  own (§5.1), it serves what execution and recovery's recovery start serves (observation, the recovery routes and the
  installation-wide acts of its §7.5). An ingestion among them runs: it has no
  job claim (§5.1), its run starts only when this process commits the request
  that asks for it, and entry has abandoned every earlier claim. Plan creation, approval, the writing of
  an approval rule (a rule revocation is served) and unfreezing
  are refused `409 recovery-mode-active` until the service is restarted
  without the flag. The dispatch gates therefore stay closed
  before entry, whatever the restored database says.
- Entry itself is an API act by `admin`, human only:
  `POST /recovery/entries`, whose body names each restored backup family with
  the backup's identity and age (§9.3). Only a process started with the flag
  serves it, and at most one entry commits per start (step 1 below). No
  server-side command enters recovery mode on its own: the tool of §10.2
  handles automation tokens only, and `bronzeward grant-admin` (§10.6) writes
  an `admin` grant, with which that person may make the entry.
- Once entry has committed, recovery mode and the scope gates are database
  facts that every commitment and attempt compares, so the service may be
  restarted without the flag.

Entry runs as one transaction (T9). It:

1. locks `InstallationState` `FOR UPDATE`, which waits for every transaction
   that read it `FOR SHARE`, and checks that the current epoch is still the
   one the process read when it started with the recovery-start flag;
   otherwise an entry has already committed since that start, and the request
   is refused `409 conflict` naming that entry's epoch, so two entry requests
   under different keys mint one epoch between them **(choice §17.26)**; then
   locks every machine row `FOR NO KEY UPDATE`;
2. inserts the `RecoveryEpoch` row and makes it current, and sets recovery
   mode;
3. marks every staging claim from an earlier epoch `abandoned`, clears its
   payload (compilation §3.5) and fails its `ingest` operation, if one is
   still `running`, with `ingestion-abandoned` and its terminal event (§8.2);
4. fails every `queued` or `running` `publish` job with
   `recovery-mode-entered` and its terminal event (§8.2);
5. performs execution and recovery's entry effects: it closes every machine
   scope's gate, takes over every non-terminal operation into the new epoch
   (each in `committed`, `sending` or `verifying` becomes `unresolved`), and
   marks every machine scope pre-restore unaccounted, each recorded on the
   machine's timeline (T7);
6. writes the idempotency record and the act.

From the commit, every fence and claim issued before it fails the epoch term of
§5.1, whatever generation it carries; every approval and scope release from an
earlier epoch authorizes nothing. Stored grants, automation tokens and standing
rules are unchanged (§10.6).

While recovery mode is in effect, what the API accepts depends on the act and
the scope **(choice §17.13)**:

- **Always accepted**, by the roles design §13.7 gives them: acts that only
  remove authority (approval, grant and identity revocation, plan
  cancellation, freeze) and acts that record recovery (accounting decisions, takeover
  requests, scope marks, scope release, resolutions, leaving recovery mode).
  A cluster's deletion (§3.6) is accepted too, for every
  scope, unless work is running on the cluster.
- **Accepted installation-wide**: inventory (a machine's Talos endpoint
  change included, §3.3), drafts, ingestion and
  publication. They write the database and the provider and change nothing on
  a machine; a `source: machine` ingestion reads the node, which is the
  observation design §14.6 allows. A machine inventoried after entry gets a
  scope that is pre-restore unaccounted, as entry sets every other (the
  restore may have erased an earlier inventory of it), and follows execution
  and recovery §7.4 from there. Clearing a scope `blocked` on a lost key
  version needs a new publication, followed by re-approval (design §7.7 duty
  4). Writing a grant (§10.6) is accepted too: it changes nothing on a machine,
  and scopes are accounted for by people who hold roles.
- **Accepted for every scope**: the talosconfig and the kubeconfig handout
  (§3.4; the lead's decision, 19 December 2026, reversible by the owner). Bronzeward changes
  nothing on a machine by it, and whoever holds the file can: an operator
  needs that access to examine and repair a restored installation.
- **Refused with `409 recovery-mode-active` on a scope still pre-restore
  unaccounted**: plan creation, approval, adoption plans and unfreezing.
- **Refused on every scope not released in the current epoch**: the
  commitment, the attempt and the adoption record, by execution and recovery's
  scope gate (its comparison 6 and adoption requirement 4.5), and a
  publication that changes the machine's assignment, which T3 refuses
  `409 recovery-mode-active` by execution and recovery's rule for assignment
  changes (§6.2). An approval on a scope accounted for but not yet released is
  accepted and authorizes nothing until the release.
- **A released scope is fully usable**, as execution and recovery states.

Design §14.6 "pauses mutation and automatic resumption while allowing the
observation and checks needed"; this contract reads the pause as covering
everything that can reach a machine through a scope not yet accounted for.
Reads are unaffected. Leaving recovery mode needs every scope released
(execution and recovery); since nothing refused above is needed to account for,
repair or release a scope, leaving cannot deadlock.

### 12.3 What a restored state means, record by record

For a database restored to a backup taken at time *T*:

| Record | After the restore | Consequence |
| --- | --- | --- |
| Identifiers issued after *T* | absent, never reissued (§2) | a client's handle for a lost release or operation answers `404`, never another record |
| Revision numbers issued after *T* | reissued with new tokens | an ETag issued after *T* answers `412`; one of the revision the backup holds still matches (§4.1) |
| Fence generations issued after *T* | reissued | refused after entry by the epoch term (§5.1) |
| Head advances, drafts and releases after *T* | heads rewound; drafts and releases absent | re-edited and republished; release records lost this way are KL case G |
| Staging claims | from before *T*, earlier epoch | abandoned at entry; inputs ingested again (compilation §3.5) |
| Ingestion generations after *T* | in the provider if its backup is newer | orphans (§6.4); not reattached |
| Approvals, scope releases | earlier epoch | authorize nothing; a plan needs an approval in the new epoch |
| Approval rules | as at *T* | approve nothing in recovery mode and again after it (§10.3.3). A rule or an end recorded after *T* is absent, so a rule revoked after *T* is `active` again (§10.6) |
| Idempotency records after *T* | absent | a retry executes afresh, or is refused `412 epoch-mismatch` if its `Bronzeward-Expected-Epoch` names an earlier epoch (§7.2, §12.4) |
| Idempotency records from before *T* | earlier epoch once entry commits | a retry is refused `409 conflict` (§7.2) |
| Display names written after *T* | as at *T*, or none for a row the backup lacks | rewritten by the subject's next admitted mutating request whose token carries the claim (§10) |
| Machine names written after *T* | as at *T*, or none; the `name-change` timeline entries and acts after *T* are absent | the operator renames again (§3.5) |
| Principals created after *T* | absent | `GET /principals` answers their identifiers `unknown` (§9.2); a human's row is created again, under a new identifier, by its next admitted mutating request, or, for a human `deniedSubjects` refuses, by its identity revocation, recorded or re-recorded (§10, §10.4) |
| Identity revocations after *T* | absent | re-recorded by `admin`; the subject, human or service identity, is already refused by `deniedSubjects`, and the tool reissues no token to a listed service identity (§10.2, §10.4). A service identity also created after *T* has no row to re-record a revocation on: the list keeps it refused, and the tool creates no identity under its listed name, so it is not admitted again under that name (§10.4) |
| Automation tokens | as at *T* | accepted as before **(choice §17.27)**; a token issued after *T* is absent |
| Stored grants | as at *T*; a grant or an end recorded after *T* is absent | each gives its role as before, one revoked after *T* included (§10.6) |
| Tokens revoked or rotated after *T* | valid again in the rows | accepted; only `deniedSubjects` refuses the identity (§10.4) |
| A cluster deleted after *T* (§3.6) | present again, without its deletion record or act | an `admin` deletes it again; provider objects the operator had removed read as lost or unknown |
| `DependencyStatus` | as at *T* | a dependency recorded `retained` and now answering 404 alerts at once as a regression (§6.3) |
| `DependencyAlert` after *T* | absent | their log lines remain ([dependency monitor §9](dependency-monitor.md#9-restored-state)) |
| `DependencyMonitor` | as at *T* | an alert recorded before *T* and logged after it is logged again, told apart by its `dal` (at-least-once delivery); the alerts after *T* are absent |

A restore therefore brings back what was removed after *T*, a token that a
rotation replaced included. `deniedSubjects` is the one thing outside the
database that refuses a person or a service, so the operator sets it before the
server starts on the restored database. An identity created and revoked after *T*
is not created again under its listed name (§10.4).

The provider may be restored too. The operator pairs the backups: the provider
backup no older than the database backup, the credential store matched to the
provider (design §7.8 item 5). A provider older than the database is KL case H
(§6.3); a database older than the provider is case G, whose later generations
become orphans.

### 12.4 Restore and idempotency

A request whose effect the restore removed also lost its idempotency record,
so its retry executes again. That is the intended result: the effect is gone,
and executing it again is the only way to have it. Its provider side is not
repeated: an ingestion retried after a restore mints new names and new
generations, and the first attempt's generations stay as orphans. A retry
whose `Bronzeward-Expected-Epoch` names its first attempt's epoch is refused
`412 epoch-mismatch` instead once an entry has minted a new one (§7.2), so its
client reads before deciding; a restore with no entry mints no epoch (§12.1)
and is not detected.

The one record a restore must not replay is an earlier entry. A restored
database can hold the idempotency record of a `POST /recovery/entries` from an
earlier recovery cycle; replaying it would answer `201` with no new epoch
minted and no scope closed. The process started with the recovery-start flag
remembers the epoch its own entry minted. Until it has one, an entry request
whose key has a stored record is not replayed: it is refused with
`409 conflict`, naming the stored entry and its epoch, and the operator
retries under a new key. Once this process's entry has committed, a retry of
that entry replays as usual; if the entry's reply was lost and its outcome
answered unknown, the retry that finds its record first makes the epoch the
process's own (§5.1) and ends the pre-entry gate, as the entry would have.

## 13. Worked examples

### 13.1 Concurrent edits

1. Draft `drf_2rmpezm5rfx47azsgmp66z457a` is at revision 7. Authors A and B
   both read ETag `"7-shw6tpirbqvgj3qjuv2hicf6vm"`.
2. A updates fragment `registries` with that `If-Match`. T1 locks the draft,
   finds revision 7, commits revision 8 with a new token; A gets `200` and the
   new ETag.
3. B's update carries the old ETag. The handler compares it before running
   ingestion and answers `412 precondition-failed`; nothing is persisted and no
   generation is created. Had A's commit landed while B's ingestion was
   already running, T1's own comparison would refuse B, and the generations
   B's ingestion created would be orphans of an abandoned claim (§6.4).
4. Another author's draft also changed `registries`, from head revision 3,
   and was published first: the head is now at 4.
5. A's draft is published. T3 locks the `registries` head `FOR UPDATE`, finds 4
   where the draft's base is 3, and rolls back. The operation fails with `409
   stale-input` naming `frg_rgkebwvneg6mxhid62gec5difi`, as in the §9.4
   example.
6. Had the other publication instead changed a fragment A's release uses
   unchanged, the same check would refuse it through the `FOR SHARE` read
   (§4.2). Without that lock, DB row 011 shows the release committing on the
   superseded source.

### 13.2 Provider write succeeded, database commit failed

1. A warden imports worker `mch_tqhcznunhyle4hnxru5hkt35uq`. `POST
   /ingestions` commits claim `ing_4ycffhy7bf4o2w6pz5b4r75hmu` (compilation
   §2.3 step 0) and its `ingest` operation, `running` under the claim's owner
   and generation (§5.1).
2. Extraction substitutes three values; step 6 creates three generations at
   `gen/cl_oxbgrzprzpvnecj5ve3jht3dha/ing_4ycffhy7bf4o2w6pz5b4r75hmu/<value id>`
   with `cas=0`.
3. The database connection breaks inside the draft transaction. Nothing of the
   draft is committed (DB rows 007, 058, 060 show the same for publication).
   The claim is unreleased.
4. Under transient staging the claim is abandoned at lease lapse; the sweep
   that writes the abandonment fails the operation `ingestion-abandoned` in
   the same transaction (§8.2). Under encrypted staging a takeover may resume
   it, moving the operation's owner fields with the claim (compilation §3.4;
   §5.1).
5. If it is abandoned, the three generations are orphans. The orphan report
   lists their paths under the abandoned claim. Nothing deletes them (design
   §7.8), and a new import mints new names.

A first key is not an orphan in the same sense (§3.4): the key is written
first, so a failed commit leaves a stored version with no act. The caller (a
`warden`, or a service that holds `key-replacement` for the second supply, §3.4)
supplies a first key, the provider stores version 2 over version 1, and the
transaction fails. The request answers a problem that says the key may have been
stored without its act and is not used until a supply is recorded: signing reads
version 1, the one the latest act names, and never "latest". The caller reads
`GET /clusters/{id}/talos-access`, sees version 2 where the last answered supply
named version 1, and supplies again: the next version is 3, `replaced: true`,
and its act, which names version 3, makes it the one in use.

### 13.3 Database commit succeeded, the other side failed

Two cases, both with the database ahead of what the client or the provider
knows:

- **Commit-unknown.** A `publish` worker sends `COMMIT` for T3 and loses the
  connection. The release committed, as in DB row 061. The worker cannot tell,
  so it ends that run without recording failure. The operation is already
  `succeeded` in the same transaction as the release, Desired, published draft
  and terminal event. The client following the operation sees that result and
  one release with its original publication evidence. A claim cannot select
  the succeeded operation; later node unavailability cannot change that result.
  A direct T3 retry with the retained built unit also returns the matching
  release before stale-input checks (§6.2), without new remote reads. If T3
  instead rolled back, no release exists: the running operation may be claimed
  after lease lapse, and that new pass obtains fresh observations (§6.1.1).
- **Provider behind the database.** OpenBao is restored from a snapshot older
  than generations the database references. Nothing in Bronzeward wrote this
  state. The dependency monitor reads 404 for those generations; they were
  `retained`, so it alerts at once. A publication that pins them is refused
  (compilation §6 step 3). A release that already holds their artifact may
  still apply if its key version survives, but cannot be regenerated (KL case
  H; design §7.8, guarantees kept apart).

### 13.4 Repeated requests

1. An automation client posts a publication with key
   `2f4c9a1e-6b0d-4d7a-9c3e-58a1f0e2b7d4`. T2 commits operation
   `op_zcfwgr7trb76z3zmsndrnk5mcm` and the record.
2. A proxy retries the request: the key and fingerprint match; the stored
   `202` is replayed with `Idempotent-Replayed: true`. No second operation.
3. The client retries while T2 is still open: the retry's transaction waits on
   the key's lock, then finds the committed record and replays it (not
   measured, §7.2). Had the request been a draft entry update, the second copy
   would have found the first's live claim for the key before ingesting and
   been answered `409 conflict`; a later retry replays the first's response.
4. The client reuses the key for a different draft: `422
   idempotency-key-reused`.
5. The client, having lost everything, posts again with a new key. While the
   operation is queued or running, the partial unique index on active publish
   operations returns it, `202`. After it succeeded, the draft is `published`,
   and T2 answers `409 conflict` naming the draft's release.
6. A human approves the plan twice with two keys: the second is `409
   conflict`, one approval per plan.

### 13.5 A migration

A release after the first published one; before that, there is one migration
(§11 rule 6).
Release *r* has *n* = 4 and *p* = 3, and its 4th migration adds a nullable
column. The database is at version 3 with floor 2, and servers of *r*−1 serve.

1. A new server's start runs `migrate`. It raises the floor to 3, ends the
   sessions below 3, and applies version 4.
2. A second new server starts at the same time. Its `migrate` waits for
   `pg_advisory_xact_lock`, then finds version 4 recorded and skips it (DB
   row 025).
3. Had the first run been killed inside migration 4's transaction, nothing of
   4 would exist and the next run would apply it (DB row 024).
4. The new servers serve. The old ones keep serving: version 4 is unknown to
   them and floor 3 admits them.
5. The operator goes back to *r*−1. Its `migrate` changes nothing and its
   server starts.
6. A server of *r*−2, cut off during the update, returns. Its session was
   ended, and the floor check refuses its next connection.

### 13.6 A restore to an older backup

State at backup time *T*: epoch `ep_bqeknkmarvikuy7ofil2okekgi`, release
`rel_fgqvcvz3ck7h7234ljgdbzsj6m`, operation `op_e4t4jm7vp3b5fvmbvossyj43hq`
on machine `mch_tqhcznunhyle4hnxru5hkt35uq`, owned by executor X at
generation 1.

After *T*:

1. A publication commits `rel_e7d7ysg556p667w5aausvvyrne`.
2. X is taken over by Y (generation 2) and back by X (generation 3); X holds
   token `(ep_bqeknkmarvikuy7ofil2okekgi, 3)`.
3. `admin` enters recovery mode for an unrelated reason, minting
   `ep_e3t4dznwcjg4uoahvfjk4w6kwy`, and leaves it.
4. An ingestion creates generations under claim
   `ing_4ycffhy7bf4o2w6pz5b4r75hmu`.
5. The operator adds human `idn_6woutisn7uensexh3kk2qlz6ma`'s subject to `deniedSubjects`, then `admin` revokes the identity (§10.4).

The operator stops every service instance, then restores the database from *T*
and the provider from a snapshot taken after it. The restored database names
`ep_bqeknkmarvikuy7ofil2okekgi` as current and knows nothing of
`ep_e3t4dznwcjg4uoahvfjk4w6kwy`. The operator starts one instance with the
recovery-start flag, whose dispatch gates stay closed and which refuses every
request but liveness and entry, and keeps the others stopped until entry
commits.
`admin` then records entry through the API, naming both restored
backups. Entry mints `ep_53wiltmcac6xxdggvgg7zcoh5y`, a new random identity: it
equals neither the restored epoch nor the lost one.

- `rel_e7d7ysg556p667w5aausvvyrne` answers `404`; no new release can be given
  that identifier.
- The operation is `unresolved` (entry) and its machine's scope is pre-restore
  unaccounted. If X is still running with its token, its next write carries
  `ep_bqeknkmarvikuy7ofil2okekgi`, not the current epoch, and is refused,
  whichever generation the rows now hold. With a counter alone, the next two
  takeovers would reissue generations 2 and 3, and X's token would pass, as in
  DB row 027. The operator was to stop X, or establish it as stopped, before
  the restore began and keep it stopped until entry committed (§12.2); the
  fence refuses only its database writes, and only after entry.
- A client that recorded `ep_e3t4dznwcjg4uoahvfjk4w6kwy` sees
  `ep_53wiltmcac6xxdggvgg7zcoh5y` in `Bronzeward-Epoch` and knows its events and
  cursors do not resume; a write it sends with the recorded epoch in
  `Bronzeward-Expected-Epoch` under a key with no record is refused
  `412 epoch-mismatch` (§7.2).
- The generations of step 4 are orphans; the input is ingested again.
- The revocation row of step 5 is gone, but its subject has been in
  `deniedSubjects` since step 5 (§10.4), so the human is refused before and
  after entry. The recovery procedure re-records the row; any approval they
  gave before entry authorizes nothing in any case.
- Every automation token is as the backup had it (§10.6): one revoked after *T*
  works again.
- During recovery mode an `author` edits the change that step 1 published into
  a draft again and a `publisher` publishes it, which recovery mode allows
  unless it changes the assignment of a scope not yet released (§6.2). A
  plan for `mch_tqhcznunhyle4hnxru5hkt35uq` is refused `409
  recovery-mode-active` while its scope is pre-restore unaccounted. Once the
  scope is accounted for, its restored operation resolved and the scope
  released (execution and recovery), it is fully usable: a plan, an approval in
  the new epoch and the commitment proceed there, while other scopes stay
  closed until they are released too.

## 14. Failure and rejection cases

For publication, the persisted column includes any immutable observation
starts, completed observations and their timeline entries already committed
under §6.1.1, on success, refusal, interruption or takeover. An interrupted
read can leave a start without a completed observation. "Operation, act"
also includes the operation's recorded events. A refusal commits no release
or Desired change; it does not erase earlier evidence.

| Area | Condition | Outcome | Persisted |
| --- | --- | --- | --- |
| Auth | Missing, malformed, expired, over-long or wrongly signed token | `401` | nothing |
| Auth | Revoked or denied subject; token of a lapsed epoch (§10.6) | `403 identity-revoked` for a revoked or denied subject; `401` for a token of a lapsed epoch | nothing |
| Auth | No qualifying role; automation on a human-only route | `403 forbidden` | nothing |
| Request | Missing `Idempotency-Key` or `If-Match` | `428` | nothing |
| Request | Key reused for another request | `422` | nothing |
| Request | Same key while the first is in flight | waits on the key's lock, then replays or executes; on a draft entry route whose first request still holds a live claim, `409 conflict` (§7.2) | one effect |
| Request | Entry retried with a key whose record is not this recovery start's own entry | `409 conflict` naming the stored entry (§12.4) | nothing |
| Request | Key whose record is from an earlier epoch | `409 conflict` naming the stored request and its epoch (§7.2) | nothing |
| Request | Key with no record, `Bronzeward-Expected-Epoch` naming another epoch | `412 epoch-mismatch` naming the current epoch (§7.2) | nothing; a draft entry refused in T1 leaves the claim it persisted before T1, which the entry that changed the epoch abandoned (§12.2), and that claim's generations as orphans (§6.4); a scope mark refused in its transaction leaves the restoration observation it took before it, with what that observation's transaction recorded (§9.2) |
| Request | Keyed fingerprint whose digest-key version the provider can no longer compute under | `422`; under a new key, an ingestion whose operation is still active is `409 conflict` naming it (§7.1, §7.3), and a draft entry that compilation refused after its claim existed ingests afresh (§7.1) | nothing; under the new key, a draft entry refused again leaves another abandoned claim and its orphans |
| Draft | ETag mismatch | `412` | nothing |
| Draft | A write that takes a base from a head and does not name that head's current revision in `baseRevision` (§3.1) | `409 conflict`, `rule: stale-base`; a fragment's claim abandoned, and a retry under the same key replays it (§7.2) | nothing; for a fragment, the claim row with its principal and key, the refusal's idempotency record and act, and its orphans |
| Draft | A write that takes the cluster's adoption counter as a base and does not name the revision that adoption holds now in `adoptedRevision` (§3.1.1) | `409 conflict`, `rule: stale-base`, `scope: adoption`; a shared fragment's claim abandoned, and a retry under the same key replays it (§7.2) | nothing; for a shared fragment, the claim row with its principal and key, the refusal's idempotency record and act, and its orphans |
| Draft | Update or discard while a publish operation for it is queued or running | `409 conflict` naming the operation | nothing |
| Draft | Compilation refuses the input | `422`, paths only; a retry under the same key replays it (§7.2) | claim row with its principal and key, the refusal's idempotency record and act; orphans if past compilation §2.3 step 6 |
| Draft | Database fails inside T1 | `503`; claim unreleased | claim row; orphans |
| Draft | The machine's name is not the one ingestion used when it removed a filled hostname (§3.2, compilation §2.3 step 2a) | `409 stale-input` naming the machine, expected and actual name; claim abandoned | claim row; orphans |
| Publish | A covered machine's name changed since the snapshot (§4.2) | operation `failed`, `409 stale-input` | operation, act |
| Publish | A hostname filled from a machine's name that another machine holds explicitly, or a machine's release giving it the node name that another machine's `Applied` release holds (compilation §6.1 item 6) | operation `failed`, `422 validation-failed`, rule `hostname`, naming both machines | operation, act |
| Publish | Moved head, a covered machine's import base changed (§4.2), a machine of the cluster covered since the snapshot (§6.2, expected "absent"), or T3 finds missing, misbound or superseded publication evidence (§6.1.1) | operation `failed`, `409 stale-input` | operation, act |
| Publish | A name the draft introduces was introduced by another publication first | operation `failed`, `409 stale-input` (expected "absent") | operation, act |
| Publish | Assignment change, or a thinned import base entry, while its scope is held | `failed`, `409 scope-busy` | operation, act |
| Publish | Dependency `blocked` or `lost`, or its identity changed (§6.1), a concurrent publication's seed of another KV creation time included (§6.2) | `failed`, `422 validation-failed` naming it | operation, act |
| Publish | Missing or unreadable publication identity, running version or Talos access (§6.1.1); otherwise a dependency left `unknown` (a value read or encryption refused, absent or not understood; an artifact key read with no `Date`), or provider sealed or unreachable (§6.1) | `failed`, `503 dependency-unavailable`; the early evidence refusal names machine/observation/rule/cause, a later dependency refusal names the dependency | operation, act |
| Publish | Known publication identity or running-minor mismatch, an image left unnamed for a newer node or taken away, or a Kubernetes version that a newer node does not take (§6.1.1); compilation refuses, or covered machines name different Kubernetes versions (§6.1) | `failed`, `422 validation-failed`; node evidence names machine/observation/rule/cause, compilation names rule and redacted paths | operation, act |
| Publish | Stale pin or selection; a changed assignment of a machine with no import base; no covered machine (§6.1) | `failed`, `422 validation-failed` | operation, act |
| Publish | Commit-unknown | resolved by reading the natural key | the release once, with its original evidence links; any earlier observations |
| Publish | Deadlock retries exhausted, `COMMIT` rejected (a deferred constraint), or a statement breaking an integrity constraint (a release machine whose mode is not its machine's platform, for one) | operation `failed`, `503 transient-conflict` or `500 internal-error` | operation, act |
| Publish | Compiled release disagrees with its sources' reference declarations or text digests | operation `failed`, `500 internal-error`; the clause logged | operation, act |
| Publish | A stored source ingestion's checks no longer accept, a stored platform mode no build knows, a machine's node-name claim or records that cannot be built from its compiled configuration, or a build that records no machinery module (§6.1, §6.2): an error that is a function of stored data, so every claim would meet it | operation `failed` on its first claim, `500 internal-error` with fixed text naming no value; the cause logged; the draft takes edits again | operation, act |
| Publish | An error of the database, the clock or the context while the job builds the release, a provider error that is no refusal of §6.1, a process killed before its commit | the operation stays `running`; its lease lapses and the job is claimed again (§8.2) | the other worker's result; any earlier observation starts/results |
| Publish | Worker superseded, or its lease lapsed | its commit refused by the fence; the job claimed again | the other worker's result; any earlier observation starts/results |
| Publish | New request for a draft already published | `409 conflict` naming the release | nothing |
| Plan | Second approval of a plan in one epoch | `409 conflict` | nothing |
| Plan | An `apply-config` plan for a release that is not the machine's `Desired` | `409 conflict` naming the `Desired` release | nothing |
| Plan | An `apply-config` plan for a machine with no `Applied`; an `adopt` plan for a machine with one and no open drift record; the machine's assignment head moved past the revision the release was compiled from; a release that holds no assignment revision for a machine that has no assignment at all (choice §17.47) | `409 conflict` | nothing |
| Plan | A release that does not cover the machine | `422 validation-failed` naming both | nothing |
| Plan | A duration or attempt limit out of range, or a transport deadline above the maximum or the verification deadline, or a certificate lifetime above the signer's maximum (§9.3) | `400 invalid-request` | nothing |
| Plan | Approval or identity revocation racing a commitment | the revoker waits for the commitment or precedes it (§1.2 item 3) | the revocation, after or before the commitment |
| Position | A machine's position read (§9.3) whose snapshot fails serialization on every one of four attempts (the first and three retries) | `503 transient-conflict`; never an answer built from two snapshots | nothing |
| Hidden copy (§3.2.1) | The stored document of a hidden base, read by a caller who passes the document's own checks and is not a permitted reader | `403 forbidden`, `rule: copy-hidden` | nothing |
| Hidden copy | A hide of a revision already hidden | `409 conflict`, `rule: already-hidden` | nothing |
| Recovery | Plan creation, approval, adoption plan or unfreeze on a scope still pre-restore unaccounted | `409 recovery-mode-active` | nothing |
| Recovery | Commitment, attempt or adoption record on a scope not released in the current epoch | refused by execution and recovery's scope gate | its refusal entry |
| Recovery | Publication changing the assignment of a scope not released in the current epoch | operation `failed`, `409 recovery-mode-active` (§6.2) | operation, act |
| Recovery | Any request but liveness and entry under the recovery-start flag, before entry | `409 recovery-mode-active` | nothing |
| Recovery | A second entry in one recovery start, under another key | `409 conflict` naming the epoch the first minted (§12.2) | nothing |
| Any | Deadlock retries exhausted | `503 transient-conflict` in the request's own transaction. In a transaction its route runs before that one, `500 internal-error`: a draft entry's claim transaction, or a scope mark's observation (§7.2, §9.2); the key's lookup repeated under its lock before a `412 epoch-mismatch` answers `503 dependency-unavailable` (§7.2). In a transaction a job or the controller runs outside any request, other than a publication's T3 (for the staging claim's heartbeat and the sweep, which are not retried, the first deadlock), no problem, and that transaction's failure path follows: a run is left to its lease, the sweep or a takeover; a lease extension or the sweep tries again at its next heartbeat or run, a polling loop at a later pass; a response record leaves the operation `sending` until a takeover moves it (§5 rule 5; execution and recovery §3.4) | nothing of the request's own transaction; what the route committed in an earlier one stays: a draft entry's claim and its orphans, or a scope mark's restoration observation or only its `observation-started` entry (§7.2, §9.2). Nothing of the job's or controller's transaction; what it committed in earlier ones stays |
| Migrate | Failure or kill inside a migration | migration absent; a server of this release refuses to start; servers of the previous release keep serving | earlier migrations; a raised floor |
| Startup | Schema or checksum mismatch | refuses to start | nothing |
| Restore | No recovery-mode entry after a restore | undetected (design §14.6); pre-restore tokens can pass | the residual of §12.1 |

"Nothing" is apart from a human's Principal row, which a first admitted
mutating request creates before its first lookup and every later refusal
leaves: the first lookup's `412 epoch-mismatch`, a refusal of the work its
route does before its transaction and one inside that transaction (§7.2,
§10). The display name an admitted mutating request writes before its first
lookup stays the same way (§10). It is also apart from the row an identity revocation creates, before its
transaction, for a subject that never signed in, which a refusal inside that
transaction leaves too; neither row grants anything. The `401`, `403` and
`428` rows, and the refusals under the recovery-start flag before entry,
create none.

## 15. Invariants

1. **No reissued external identifier.** No identifier that leaves the database
   comes from a database sequence.
2. **Immutable is insert-only.** Immutable tables refuse `UPDATE` and
   `DELETE`; no table is deleted from in the PoC, but for the one library
   entry of an open draft that an adoption removal or detachment drops (§3) and
   for a cluster's own records, deleted together with it (§3.6).
3. **Every write is conditional.** A mutable record changes only by a
   compare-and-set on its revision, by a fenced `UPDATE` whose predicate
   includes owner, generation and epoch, or under a row lock that the same
   transaction took `FOR UPDATE` and then checked.
4. **Lock what you check.** Every value a transaction's decision rests on is
   locked or in the predicate of the write that acts on it.
5. **No provider I/O in a transaction.**
6. **Provider first, references after.** No committed row references a
   provider object before the ingestion that created it observed the create
   succeed.
7. **One release per draft revision**, and a release is complete or absent.
8. **Heads move only by a publication (§6.2) or a library save or removal
   (§3.1.3)**, and never past a head revision other than the one the draft or
   snapshot read, or the request's `baseRevision` names.
9. **Every committed API request has an act and an idempotency record** in
   its own transaction; no refused request has either, except a draft entry
   route refused after its staging claim exists by compilation's `422` or T1's
   `412 precondition-failed`, `409` or `422` unknown reference, which commits
   both for the refusal (§7.2). Its `412 epoch-mismatch` and `5xx` refusals
   commit neither. Transactions that serve no request record timeline entries instead.
10. **No request body, secret value or ciphertext in an idempotency record, an
    act or a problem document.**
11. **Every approval, scope release, fence and claim that authorizes carries the
    current epoch**, compared by equality, and every issuance of a fence or
    claim, the first included, also requires the issuing process's own epoch to
    be current (§5.1). Automation tokens, stored grants and standing rules
    outlast an entry, and only a lapsed epoch ends them; no rule approves in
    recovery mode (§10.6).
12. **No automation principal holds `warden` or `admin`**. No route issues
    tokens, except that a route lets an automation renew its own token with the
    same rights (§10.3.1, built), and the one route that gives a role grants it
    to a human (§10.6).
13. **The server runs only on the schema it was built for.**
14. **One approval per plan and epoch, and at most one operation per plan**,
    the operation created by the dispatch commitment.
15. **Timeline order is commit order within a machine scope.**
16. **Recovery mode never blocks its own exit.** Nothing it refuses is needed to
    account for, repair or release a scope.

## 16. Verification and evidence limits

Design: [§18.1](../design/Talos_Configuration_and_Machine_Management_Design.md#181-phase-0---evidence-before-implementation-contracts),
[§18.2](../design/Talos_Configuration_and_Machine_Management_Design.md#182-phase-1---configuration-control-on-an-existing-cluster).

An implementation of this contract must show, with a control that can fail for
each (design §7.7 consequences):

- the four PostgreSQL clauses: `FOR SHARE` at publication, against DB row
  011's control; the ownership check inside the attempt's `UPDATE`, against
  row 018; the claim's eligibility re-check, against row 020; the migration
  advisory lock, against row 026;
- the epoch term: a fence token issued before a recovery-mode entry refused
  after it, with a control that drops the term and passes the token, run across
  a real `pg_dump` restore as DB row 027 was; a takeover, a job claim, a
  commitment and an ingestion start by a process started before the entry
  each refused after it, with a control that drops
  `$my_epoch = $current_epoch` (§5.1); and the recovery-start process, after
  its own entry, taking over and starting an ingestion in the new epoch;
- two requests with one idempotency key in flight together, with a control
  that drops the key lock;
- the display name (§10): a human's `display` following the configured claim
  across two admitted mutating requests with different values, unchanged by
  one whose token lacks the claim and by a read, and `null` for a service
  identity and for a row the token tool created, with a control that drops
  the refresh;
- the principals read (§9.2): a human, a service identity and an identifier
  no row holds answered in the order given, a repeated identifier answered
  once, and no `id`, 101 of them, a malformed one, an empty one and another
  parameter each refused `400 invalid-request`; after a restore to a backup
  taken before a principal's row was created, its identifier answered
  `unknown`; and a credential with no role refused, as on every any-role read;
- an approval revocation and an identity revocation each started while a
  commitment holds the approval, waiting for it (DS row 003); no unlocked
  control applies, since each revocation also takes the machine row
  `FOR UPDATE` (T5b, T5c), and an approval revocation the plan state
  `FOR UPDATE`, both of which the commitment holds, so one without the
  approval's lock still waits (execution and recovery choice §10.31);
- an identity revocation appending its entry to the timeline of every machine
  with a plan that identity approved whose plan or operation is not terminal,
  and of no other machine, and an inventory started while it waits on a
  machine row waiting for it, with a control that takes the installation state
  `FOR SHARE` (T5c);
- a lapsed `publish` job claimed again and its first worker's completion
  refused;
- leaving recovery mode racing an inventory request, refused while the new
  machine's scope is not released, with a control that reads installation
  state `FOR SHARE` and leaves;
- two concurrent rotations of one service identity, and a rotation racing its
  identity revocation, leaving at most one valid token and none after the
  revocation, with a control that drops the principal lock; a reissue after a
  restore refused for a service identity that `deniedSubjects` lists although
  the restored database lost its revocation; the creation of a service
  identity refused under a name that `deniedSubjects` lists although the
  restored database lost the listed identity's row, with no row left and a
  control without the entry; a revoked identity whose row the restore kept,
  listed by identifier and name, refused as before with its row unchanged;
  an automation token refused because its identity's name is listed; two concurrent
  inventory requests for one SMBIOS UUID under different keys, one refused,
  and the same for one Talos node ID and for one Talos cluster ID; an
  inventory body with both `smbiosUuid` and `talosNodeId`, or neither, refused;
  an inventory body without a `platform`, or with one other than `metal`,
  `container` and `cloud`, refused, and a release machine whose mode is not
  its machine's platform refused, each with its control;
- machine revisions, shared by plan, operation and machine-scope entries,
  allocated in commit order under concurrent writers to one scope, with a
  control that allocates without the lock;
- a takeover keeping an `unresolved` operation `unresolved`, and refusing a
  terminal one;
- recovery mode's per-scope refusals and allowances of §12.2, and the refusal
  of every request but liveness and entry under the recovery-start flag;
- every walk-through of §13, and every refusal of §14;
- the immutability triggers, and startup refusal on each schema mismatch;
- authentication refusals for each token defect in §10.1 and §10.2, a
  missing, empty and non-string `sub` included, and each route's role check
  against the scenarios of design §13.7;
- an event stream ended no later than its token's `exp`, and its resumption
  with `Last-Event-ID` refused under a token whose subject was revoked
  meanwhile (§8.3);
- that no request body reaches the database's data directory, write-ahead log
  or backups on the ingestion and draft routes, by the scan compilation §15
  requires;
- the operator review (compilation §3.6), each step scanned as that scan
  requires, with a synthetic unmarked sentinel in the reviewed document: a
  `review: true` request under transient staging refused before any claim,
  with a control that accepts it and must then fail; a reviewed ingestion
  `paused` with its envelope stored, its operation `running` and no draft
  revision written, with a control that runs the draft transaction and must
  then fail; the pause ending the claim's lease, with a control that keeps
  it and must then fail; an owner heartbeat on a claim set `paused` with a
  live lease refused, with a control that checks the owner but not the state
  and must then fail; the review route
  answering the document with `no-store` to a `warden` only, refused to a
  service identity and on a claim not `paused`, the sentinel absent from
  every log, problem and the database, with a control that logs the answer
  and must then fail; the review route answering `503` when the staging key
  is unavailable, and `500` for an envelope whose digest does not match and
  for a malformed envelope stored with its matching digest, the claim `paused`
  with its digest unchanged after each, with a control that abandons on an
  integrity failure as a takeover does and must then fail; a mark's and a
  continuation's run that cannot decrypt the envelope writing
  `resume-failed`, the claim `held` to its lease and the operation `running`,
  then resumed by takeover, with a control that fails the operation and must
  then fail; a mark's and a continuation's run that finds a digest mismatch,
  and one that finds a malformed envelope, abandoning the claim and failing
  its operation `500 internal-error`, with a control that pauses the claim
  again and must then fail; a mark on a mapping holding an earlier reference refused
  `mark-kind` before any provider write, the claim `paused` with its earlier
  digest, with a control that reads a reference member as a string and must
  then fail by refusing under another rule; a mark on the string of an
  identified embedded document holding an earlier reference refused
  `mark-kind` likewise, with a control that checks mappings only and must then
  fail by refusing under another rule (the embedded declaration left invalid); a mark extracting the sentinel to a new generation
  under the same claim, the claim `paused` again at the next owner
  generation with a new digest and the continuation's draft revision holding
  a reference, not the sentinel, with a control that stores the document
  unsubstituted and must then fail; that mark on an import, its new envelope
  carrying the baseline ciphertext and both baseline digests unchanged and the
  continuation's import base revision (§3) recording them, with a control that drops the
  digests from the rebuilt envelope and must then fail; that mark's `202` body, and each mark's
  and continuation's, holding no mark path, no sentinel and no staged text,
  with a control that echoes the request's marks in the body and must then
  fail; a mark
  addressing no node returning the claim `paused` with its earlier digest
  and a `mark-refused` event, with a control that abandons on every refusal
  and must then fail; a refused mark whose path holds an earlier extracted
  sentinel, and a guard hit whose staged-document path spells one, the
  sentinel absent from the event, the problem and the logs, each with a
  control that names the path and must then fail; a mark inside a declared
  embedded JSON document whose re-encoding would assemble an earlier
  extracted value from separate scalars (`public: visible` from
  `{"public": "visible"}`, which the first run's guard passes) refused
  `mark-rewrites-text` before any provider write,
  with a control that skips that check and must then fail by staging the
  earlier value in plaintext; a mark whose provider write fails after one generation
  abandoning the claim; a mark whose first generation the provider refuses
  returning the claim to `paused` with its earlier digest and a `mark-refused`
  event, with a control that abandons on every provider failure and must then
  fail; a mark path that does not parse and holds the sentinel answering `422`
  by position with the claim and its digest unchanged, the sentinel absent
  from the problem, the logs and every surface the scan above names, with a
  control that echoes the path in the problem and must then fail; a mark
  request's stored fingerprint equal to the digest key's HMAC-SHA-256 over the
  request without its marks, then the marks, each length-prefixed (§7.1), its
  record naming the key and version, a retry with the same marks replayed and
  one with other marks or another order refused `422
  idempotency-key-reused`, with a control that compares the stored
  fingerprint with an unkeyed SHA-256 of the body and must then fail; a mark's
  `202`, its `marked` event and the `paused` or `mark-refused` event that
  ends its run naming the owner generation the mark took, with a control that
  answers without it and must then fail; two marks racing one paused claim, exactly one
  taking it; a takeover of a `paused` claim refused; a mark's run killed at
  each of the steps it re-enters (§2.3 steps 3 to 7, step 6 after its first
  generation and before its last) and before it stores its new envelope, and
  a continuation's run killed before its draft transaction, every surface
  scanned after each kill as the scan above requires, each resumed by
  takeover from the stored envelope: the mark's pausing again without its
  marks, with a control that resumes the killed run's unsaved marks and must
  then fail, and the continuation's committing, with a control that records
  `continued` only as its run ends and must then fail by pausing again; a
  continuation after the draft moved failing `412` and abandoning the claim;
  a continuation while a `publish` operation for the draft is `queued`, its
  revision unchanged, failing `409` and abandoning the claim with the draft
  unchanged, with a control that compares the bound revision only and must
  then fail by writing the draft; a continuation after the draft was
  discarded, which advanced its revision, failing `409` and abandoning the
  claim with the draft still `discarded`, with a control that compares the
  revision before the state and must then fail by answering `412`;
  a `paused` claim abandoned by the operator, by the sweep at its absolute
  expiry and by recovery-mode entry, and kept `paused` across a server
  restart;
- Talos access (§3.3): the signer and the compiler alone reading
  `secret/data/access/talos-ca/<cluster id>`, and the ingestion, executor,
  metadata and normal API identities each refused it, each with a control that
  grants it the read and must then succeed; the compiler refused `list`, a
  metadata read, a write and a delete on the access path, each paired with a
  control that grants it the capability named and must then succeed; the
  compiler without its grant refused the read, a compile of a control plane
  configuration then failing and its publication refused with nothing
  published, with the control that adds the grant and must then publish; the
  signer refused
  list and delete on the access path, each with a control that grants it the
  capability named and must then succeed; the ingestion identity refused every
  `secret/data/gen/*` read; a
  `source: machine` ingestion failing `machine-identity-mismatch` with nothing
  kept against a node whose SMBIOS UUID differs, reports none for a machine
  recorded by one, or reports one for a machine recorded by node ID; whose
  node ID differs, for a machine recorded by node ID; whose Talos cluster ID
  differs; and whose identity read fails, a failed `systeminformation` read
  for a machine recorded by node ID included; with the controls that a
  machine recorded by node ID whose `systeminformation` read returns no
  resource is accepted, and that a machine recorded by SMBIOS UUID whose node
  reports a matching UUID and cluster ID but another node ID is accepted;
  each SMBIOS case against a stubbed Talos
  response, since the fixture's nodes report none (execution and recovery
  choice §10.26); each cause §3.3 lists for
  `talos-access-unavailable` (an absent CA key, the signer's read denied,
  OpenBao sealed and partitioned, a CA key that is not a usable signer
  carrying a synthetic key, a well-formed credential Talos refuses, another
  cluster's CA key, one the node does not trust, at this cluster's path, an
  endpoint that does not answer), through both readers: for an ingestion, failing with it, the
  claim `abandoned` and the operation `failed` with its terminal event and no
  generation; for dispatch, the provider-side causes failing the use-time
  check (execution and recovery §3.1 item 2) and a refused credential or a
  silent endpoint failing the fresh observation (item 1), with no operation
  committed and no mutation request sent; every observation purpose
  (`publication`, `evidence`, `completion`, `recovery`, `drift`, `restoration`) recording
  the access version it read, and on a failed access read none of the node's
  values and its cause, with a control that reuses a credential read before a
  rotation and must then be told apart by its version; for each, no part of the
  CA key or certificate in the problem, the timeline, the logs or the
  scan, with a control that passes the parser's or client's error text through
  and must then be caught; `POST /machines` and the replacement route each
  refusing `invalid-request` with nothing committed for an endpoint with a
  scheme, a path, a user part, whitespace, a DNS name, an unbracketed IPv6 literal, a port
  out of range, against IPv4 and bracketed IPv6 controls accepted; the
  endpoint change read back from the machine's timeline with both endpoints;
  the version identity recorded as path, version and
  `created_time`, with a control that deletes the path's metadata and rewrites
  it, whose new version the record must tell apart; an ingestion's access
  version and dialled endpoint read back from its `ingest` operation's events
  after a success and after a failure following the read (an unusable CA
  key, a refused credential, an identity mismatch); reads of the fixture's worker by its own endpoint with no
  `node` metadata, under an explicit port and the default port;
  an endpoint replacement from A to B after a plan was created, the plan
  still bound to A, its evidence and completion observations dialling A and
  recording it, with a control that dials the machine's current endpoint and
  must then fail, a plan created afterwards bound to B, and the change, its
  timeline entry and its act all present or all absent, with a control that resolves the
  route from the machine record at dispatch and must then fail; the same
  replacement accepted in recovery mode on a scope still pre-restore
  unaccounted; a first-key talosconfig whose contexts' `endpoints` and `nodes`
  name the fixture's other node, every later read still reaching the endpoint
  chosen with no `node` metadata; a rotation between a dispatch's evidence observation
  and its attempt, the attempt still using the version the observation used,
  with a control that reads the latest version at send and must then fail,
  and a rotation before a retry, the retry's evidence and attempt both using
  the new version, and a rotation before an attempt made again after its
  transaction failed (another version number, or the same number with another
  `created_time`), refused by comparison 3 and sent once on a new observation
  read with the new version;
  `TestLiveRoleProbe` asserting `PermissionDenied` for `os:reader` and
  `os:operator` on `MachineConfig`, with a control that probes the `os:admin`
  configuration in the `os:reader` slot and must then fail; the executor's observation client held to its read
  allowlist by test, with a control that adds a mutating call and must then
  fail, a `drift` observation succeeding with no plan, and the mutating
  client refused for a plan whose approval was revoked; and the
  CA key and the signed client key in compilation §15's scan of the database,
  logs, responses and temporary files, over successful, refused and
  interrupted ingestions, executor observations and dispatches, with a
  positive control;
- first keys and the signer (§3.4), on the fixture, synthetic inputs only: each
  of a control plane configuration, a secrets bundle and an `os:admin`
  talosconfig, each with its `endpoint`, supplied through
  `POST /clusters/{id}/first-keys`, leaving the CA key stored at
  `secret/data/access/talos-ca/<cluster id>` and a certificate signed from it
  accepted by the node, with the controls that a worker configuration, a
  configuration with no CA key (`first-key-no-ca-key`), an `os:reader`
  talosconfig (`first-key-role-insufficient`), a talosconfig request whose
  `endpoint` reaches no control plane, with control plane endpoints embedded in
  the file that are ignored (`first-key-endpoint-no-control-plane`), and a key
  of an unrelated CA supplied as a replacement of a working key
  (`503 talos-access-unavailable`, the stored key and its version unchanged),
  a talosconfig that does not parse, or whose certificate authority, certificate
  or key is unusable (`first-key-unusable`), against a well-formed endpoint that
  does not answer, a read that fails, or an answer that is not a machine
  configuration (`503 talos-access-unavailable`), and a valid key and endpoint of another
  cluster, as a first supply and as a replacement (`first-key-cluster-mismatch`,
  neither id in the answer or the log, with the control that the matching
  cluster's key is accepted)
  are each refused with nothing written, and that a certificate signed by an unrelated CA
  is refused by the node; the roles by use (`os:reader` for an observation that does not read
  the configuration, `os:admin` for the rest) and a lifetime that covers the
  use and no more, measured from the signing instant, with a `NotBefore` 300 s
  before it; no Talos connection kept past its certificate's
  `NotAfter`, with a control that holds one open past it and must then fail
  the test; every supply and replacement recorded as an act by a `warden`
  or by a permitted service, with no approval step, with a control that requires an approval and must
  then fail; the audit act and every response free of the document and the
  key, in compilation §15's scan, with a positive control; and a supply whose
  transaction fails after the provider write, or whose write the provider stored
  and answered with something unreadable, leaving the key stored with no act,
  the answer saying that it may be stored without its act and never that nothing
  was stored, and the next supply storing the following version as `replaced`
  with its act recorded;
- the cluster's CA key in an import (compilation §2.3 step 3a, §5.1; §3.3, "The
  compiler's read, and the signer's match check"), on the fixture, synthetic
  inputs only. Ingestion: a control plane configuration whose `machine.ca.key`
  is the cluster's stored key accepted with a `match` verdict, no generation
  created for it, the sanitized document holding the typed reference and no
  key, and the `ingest` operation's event holding the verdict and the key's
  path, version and `created_time`; the same key written as PEM with other line
  wrapping, another PEM type, other spacing or another trailing newline, a key
  of another cluster, and the
  stored key altered by one byte, each failing `422 validation-failed` with the rule
  `ca-key-mismatch`, the claim abandoned and nothing kept, with a control that
  replaces the comparison by an always-true one and must then fail by accepting
  them; a cluster with no stored key, a soft-deleted latest version and a
  sealed provider each failing `503 talos-access-unavailable`; a worker
  configuration offering nothing; a copy of the key elsewhere in the document
  refused by the guard (compilation §4.2), in each of its two forms (the PEM
  text and its base64 encoding, compilation §5.2); a copy of the key inside a field the
  operator marks (`machine.files[0].content`), inside a Talos-marked secret
  field and inside a marked mapping, each refused by the guard before any
  provider write, with no generation created, and with the mutation control
  that skips the payload comparison and must then create a generation holding
  the key (the control's own run is what shows the refusal is the payload
  check's); and neither the offered value nor a
  digest of it in the database, the events, the logs and the responses of
  compilation §15's scan, with a positive control. Publication: the rendered
  control plane configuration carrying the key and accepted by the pinned
  Talos machinery's validation, with the control that leaves the reference
  unresolved and must then fail validation; a first key supplied between the
  pin and the read refusing the publication with nothing published, with the
  control that pins afresh and must then publish; a regeneration of an earlier
  release after a later first key reading its recorded version and publishing,
  with the control that reads the latest act's and must then fail; an ordinary
  fragment that declares `talos-ca-key`, or overrides or deletes the reference,
  refused; and an ordinary fragment that holds an unmarked literal copy of the
  key (draft updates never hold the key, compilation §2.3 step 3a), in each of
  its two forms, refused at compilation §6 step 7 with the path only, replaced
  in a message and in the redacted configuration (compilation §8.3), and absent
  from the persisted redacted configuration, with the control that leaves the
  CA-key forms out of the value matching and must then show the copy;
- the presence read (§3.3, "Presence"), in two parts. Against the fixture's
  OpenBao, on one disposable cluster path (`TestLivePresenceIdentity`): a path
  never written answers 404 with an empty `errors` list; a stored key with two
  versions classifies as retained at `current_version` 2 with that version's
  own `created_time`, not the first one's, and the answer carries no key, with
  the administrator's data read as the control that the marker exists; a
  soft-deleted latest version classifies as soft-deleted and never retained
  (read again until the provider's own second has passed), an undeleted one as
  retained, and a destroyed one as destroyed. Against a stub provider, in the
  route's own tests (`TestTalosAccess*`): the held body with `version` and
  `createdTime`; `never-written-or-removed` and `latest-version-deleted`; a
  deletion time in the same second as the provider's `Date`, or with no
  readable `Date`, is `503 talos-access-unavailable` with `Retry-After: 1`;
  a 404 that is not an empty `errors` list, a refused policy, a body that does
  not parse and every other answer the mapping does not name are `503
  talos-access-unavailable`; a sealed or unreachable provider and a process
  with no identity configured are `503 dependency-unavailable`; a cluster that
  does not exist is `404 not-found`; a viewer, a publisher and a service token
  with no key permission are each `403 forbidden`, with a `warden` as the control; every response
  `no-store`; and in every response the planted marker, the secret's path, the
  provider's token and its raw answer appear nowhere, with a positive control
  that finds the marker where it was planted. Not measured: a path whose
  metadata was deleted (the same 404, [RC
  §4.1](../design/research/20260924-retention-metadata-classification.md#41-openbao)
  row 010), a scheduled deletion moved into the past, and a scan for the
  marker in a response built from a real OpenBao answer;
- the access-presence identity (§3.3, "Presence"), against the fixture's
  OpenBao. `TestLivePresencePolicyExact`: its token carries exactly one policy,
  whose rules, read back with the fixture's administrative token, grant `read`
  on `secret/metadata/access/talos-ca/*` and no other path or capability, with
  a control for each of nine other stanzas (a data read, a delete, a `list`,
  a generation read, a Transit key read, an encrypt, a decrypt, and `list` or
  `delete` beside the read) that must make the check fail, so the boundary
  does not rest on a list of probes. `TestLivePresenceIdentity`: the identity
  reads one cluster's key metadata, and is refused a data read of the key, a
  `list` of the key paths, a `DELETE` of the key, a generation read, a Transit
  key read, an encrypt and a decrypt, each paired with a control that grants
  the one capability and must then succeed; a write to the key's metadata is
  refused; and the ingestion, compiler, executor, signer and orphan-report
  tokens are each refused the key's metadata. Not measured one by one: a
  create, an update, a `PATCH` and the `delete`, `undelete` and `destroy`
  endpoints under the key path, which the exact policy does not grant. The
  `provider.presenceTokenFile` is read as every provider token file is, by the
  one token reader whose refusals of a group or other permission bit, a FIFO
  and a symlink are measured in its own tests;
- the orphan report (§6.4): the orphan-report identity's token carrying
  exactly one policy, whose rules, read back from the provider with the
  fixture's administrative token, grant `read` and `list` on
  `secret/metadata/gen/*` and no other path or capability, with a control
  that adds any one other stanza and must then fail, so that the boundary
  does not rest on a list of probes; the identity listing
  `secret/metadata/gen/` and `secret/metadata/gen/<cluster id>/` and a
  claim's directory under it and reading a generation's metadata, and refused
  each of: a `secret/data/gen/*` read and a `secret/data/access/talos-ca/*` read
  (`read`), a `list` of `secret/metadata/access/` (`list`) and a read of an
  access path's metadata under it (`read`), a Transit encrypt and decrypt
  (`update` on the key's `transit/encrypt/` and `transit/decrypt/` paths), and
  every change under the generation path: a `secret/data/gen/*` create
  (`create`), write to an existing generation (`update`), `PATCH` (`patch`)
  and `DELETE` of its latest version (`delete`), a metadata update
  (`update`) and a metadata delete (`delete`) under `secret/metadata/gen/*`,
  and a `secret/delete/gen/*`, `secret/undelete/gen/*` and
  `secret/destroy/gen/*` request (`update`); each refusal paired with a
  control that grants the identity the capability named beside it on that
  path alone, under which the same request must then succeed (against a
  disposable path for every change), so that a malformed probe cannot pass as
  a refusal;
  the command refusing a `provider.reportTokenFile` with group or other
  permission bits, one that is a FIFO and one that is a symlink, each before
  any provider request; no route serving the report, none of the routes
  naming it and its candidate paths answering `404` to a human and to
  automation, with a control that registers such a route and must then fail;
  and, with the file replaced
  within one run after the configuration has loaded and before the first
  provider request, the replacement token the one that reaches the provider,
  with a control that reads the file once at configuration load and must then
  fail by sending the old token;
  with two populated clusters, `--cluster <id>` listing and reporting only
  that cluster's subtree, with a control that always walks every cluster and
  must then fail;
  with two populated claim directories, the provider sealed after a
  generation in the first is listed and before the second is listed, and the
  database statement failing, each exiting nonzero with no path printed, with
  a control that prints each generation path as it is listed and must then
  fail by printing that first generation;
  the report naming an unreferenced generation of an `abandoned` claim, of a
  `released` claim and of a path whose claim row does not exist, and not the
  generations of a `held`, a `resumed` or a `paused` claim nor a referenced generation of
  an `abandoned` claim, with a control that selects by claim state alone and
  must then fail; an `abandoned` claim's generations referenced one through an
  import-base reference row and one through a fragment revision's reference
  row (once that revision's schema exists), neither reported, with a control
  that reads one kind of reference row only and must then fail; a draft transaction releasing a claim committed while the
  report runs, its generations not reported, with a control that reads the
  reference rows and the claims in two statements, commits the draft
  transaction between them and must then report them; a claim past its
  absolute expiry, still recorded `held` while a draft transaction that
  passed its owner check holds its lock and then commits, its generations not
  reported as orphans, with a control that treats the claim as `abandoned` at
  read time and must then report them; with no controller running, an
  `encrypted` claim recorded `held`, one recorded `resumed` and one recorded
  `paused`, each past its absolute expiry, and a `transient` claim past its
  lease but not its expiry, recorded `held`, their unreferenced generations
  listed as expired and not yet abandoned, with a control that omits every
  `held`, `resumed` or `paused` claim's generations and must then fail; an `encrypted` claim recorded `held` past its lease but
  not its absolute expiry (still open to takeover), its generations neither
  reported nor listed apart, with a control that treats every lapsed lease as
  abandonment and must then fail; without
  `--cluster`, the generations under a cluster directory whose cluster and
  claim rows a restore removed reported, with a control that lists only the
  clusters the database records and must then fail; a generation whose custom
  metadata holds a synthetic sentinel, the sentinel absent from the report's
  output, logs and errors, with a control that prints the provider's metadata
  response and must then fail; and the provider's versions and every table's
  rows (a full data dump compared before and after) unchanged by a run, with
  a control that records one audit row and must then fail.

Hiding a stored copy (§3.2.1; `internal/api/hides_test.go`, `TestHideCopy*`):

- **The act**: a `warden` and an `admin` hide a revision, one act and one
  record, the reason in neither the act nor a log line; an `author`, a
  `publisher` and a service are refused; a blank reason and one over the limit
  are refused; a second hide, and the later of two racing ones, answer
  `already-hidden`; a retry replays; the record refuses an update and a delete.
- **The stored copy**: a non-permitted `author` is refused `copy-hidden`
  without the text being selected, and a permitted reader reads it; on a hidden
  file import a `warden` who did not import it is still refused
  `not-the-importer`; the summary shows `hidden`, with the reason for a
  permitted reader alone; another revision of the same machine reads as before.
- **Review and diff**: a `viewer` and a service get no configuration and no
  provenance for the hidden base, a release published after the hide included,
  and the other machines of that release read as before; the diff is withheld
  when only its `from` side or only its `to` side has the hidden base, on the
  item, the list, the answer of `POST /plans` and the replay of a plan made
  before the hide; a permitted reader gets each as before.
- **Unchanged work**: publication, planning, approval by a person and by a
  rule, and adoption go through on a hidden base.

Of thinning (§3.2.2), built at API revision 37 (the tests are in
`internal/ingest/thin_test.go`, `internal/migrate/thinning_test.go` and
`internal/api/thinning_test.go`):

- **The route**: only a `warden` person is admitted; a `warden` who may not read
  the root gets the document read's refusal for an existing path, a missing one
  and one holding a reference alike, with a control that checks the paths first
  and must then fail; each path refusal, an alias of a reference and an alias of
  a container that holds one included, with a control that reads aliases as
  plain nodes and must then fail; the derived document differs from the
  root by the removed nodes only; no provider request and no generation; no path
  in any table or log line, with a control that logs one.
- **Readers**: a thinned revision is read by its parent's readers; a hide
  recorded before and one recorded after both hide it; hiding it leaves the
  parent; the summary leaves `parent` out for a caller who may not read it.
- **Publication and after**: `stale-input` when `Applied` moved before the
  snapshot and between the snapshot and T3; `pendingConvergence` `true` for a
  thinned `Desired` with the `Applied` digest, and **unchanged for an ordinary
  adoption and re-import**; an `adopt` plan refused; `formOnly` and
  `fromFormOnly` `false`; no standing rule approves the first apply.
- **A split nothing applied** (`internal/api/split_unapplied_test.go`): the next
  release composes the moved list once, with an applied split as the control;
  the import base in use as `Applied` and `Desired` move; a release that inherits
  the split reads pending though its digest is the `Applied` one; `stale-input` when
  either moves between the snapshot and T3; and a second split is refused while
  an apply runs, in each state that holds the machine.
- **The clients** (`cmd/bronzewardctl/importbase_thin_test.go`,
  `web/src/thin-tree.test.ts`, `web/src/thinning-clients.test.ts`): each submits
  the chosen paths in one write under the draft's revision, and nothing before
  the press (a repeat of a write whose outcome is unknown is the ordinary repeat
  of client contracts §11.2); neither prints an identifier of the draft's
  entries in its own words (the command prints the place in words with its path
  once, the page words only); a key holding a secret reference has no pick,
  with a control for its siblings; a draft entry of an open draft whose `parent`
  is not the machine's `applied.importBase`, or a machine with nothing applied,
  carries the notice before publishing, with controls for a parent that is the
  applied one, a `null` parent, an absent one and a draft that is no longer
  open; a `stale-input` naming a moved parent says it in words, with the step
  of another conflict in the same answer; the refusal of a path and of a
  machine with nothing applied are said in words.

The fields a thinned revision leaves empty, and who reads them today (read at
commit `9452b3af`, outside tests and fixture scripts): the baseline ciphertext,
keyed digest and digest key are written at `internal/api/runner.go:442` and read
by nothing. The import base's configuration digest is read for an adopt plan's
evidence (`internal/api/plans.go:260`, refused for a thinned base), for a plan
diff's `fromFormOnly` (`internal/api/plans.go:538`) and a machine's `formOnly`
(`internal/api/reads.go:216`), where an absent digest equals none and both read
`false`, and by the adoption record (`internal/api/adoption.go:261`), which no
refused plan reaches. Drift detection and release reviews read neither, and
there is no evidence bundle. The removed-hostname record is read for the
form-only verdict (`internal/api/pipeline.go:631`), recorded `false` here.

Of the equivalence check (§3.2.3):

- **No key is opened**: every verdict and reason with the provider unreachable
  and no provider request, with a control that resolves one value and must then
  fail.
- **Verdicts**, on two published releases: a changed plain value and a dropped
  field are `not-same`; a document moved between the base and a fragment is
  `same`, a move that changes the document order included, with a control that
  decides by a digest of each composition and must then fail on that move; a
  changed value that nothing references or marks and that is not a document's
  `name`, with no stand-in in a differing node, is `not-same`, and the answer
  holds neither its old nor its new text, tested with two sentinel texts that
  occur in no document kind, name or mapping key of either release; a CA key
  replaced by a new first-key act between the two publications is `key-differs`
  and never `same`, with a control that decides the stand-in by name and declared
  version alone and must then fail; a plain difference beside that one is
  `key-differs`; a source that holds a stand-in's form cannot make two sides
  `same`.
- **The stand-in and the reasons**, on records and sources set up for each: two
  dependency records that differ only in `created_time`, a pair no two
  publications record (compilation §6 step 3), get different stand-ins, with a
  control that leaves the creation time out and must then fail; each reason of
  §3.2.3's table, with a control that skips its test and must then fail.
- **Which compositions are decided** (compilation §6.2), tested on sources given
  to the rule directly, because a publication refuses many of them, an override
  of an import base reference among them (compilation §6 step 7): each condition
  is `unsupported-reference` where it fails, with a control that skips that
  condition and must then fail; a fragment writing a key's field, a literal of
  the key's own value there included, below it, an empty or null value at it, a
  scalar, null or list above it, any list on the way to it, and each `$patch`
  directive on the way and on the document, aliases and merge keys included, is
  refused, and a write beside it is still compared; an import base that does not
  compose alone with stand-ins is `not-composed`; the two cases an earlier rule
  got wrong are never `same` (two different `mapping` keys under one fragment
  that merges into both, and a key at a URL field over a fragment that writes
  it), nor is a list entry matched by a key's value; generated writes beside
  every key's field compose with stand-ins as they do with values once each value
  is put back, with controls where that fails.
- **Who learns it**: a person of each role who may read both import base
  documents is answered; one who may not read either gets that read's refusal,
  a hidden one included, before any reason; a service is refused; for a person
  with no approval rule to end (§10.3.3), a full data dump before and after shows
  no write, with a control that stores the verdict; the answer is `no-store`, and
  pre-restore unaccounted is refused.

Owed by the build of the proposal (§3.2.4, compilation §6.3). The server's part
is built, with tests in `internal/propose`, `internal/ingest` and
`internal/api`; the clients' bullet below is owed by the clients' build:

- **No key is opened**: every answer and every acceptance with the provider
  unreachable and no provider request, with a control that resolves one value and
  must then fail.
- **What never moves**, on generated machines: a reference site, an alias or a
  merge key of one, and a node that holds one; a field the machinery marks secret
  with no reference on it, with a control that fixes only reference sites and
  must then move it; an element of a list never moves alone; a list of plain
  scalars common to all machines moves whole, and the same list with one element
  at a reference site or in a field the machinery marks secret stays whole in
  every base, with a control that fixes every nonempty list and must then fail on
  the first case; an identified embedded document; a document's identity keys, a document kept as a
  shell. The rule for mappings (R2), with a control that classes leaf by leaf and
  must then reproduce the compiler's refusal of the certificate authority
  mapping, and over machines that classify differently, which the research note
  did not measure: every machine holds `m.x` and one holds a machine-specific
  `m.y` beside it, where `m.x` must stay in every base and no fragment may copy
  it, with a control that applies the rule per machine and must then move `m.x`
  on the others. An empty value never moves (null, `""` and a list with no
  element), a list that holds an empty value at any depth stays whole (the
  empty mapping included), with a control of a plain list that moves, a document
  whose identity key is a reference stays whole, a comment never reaches a
  fragment, and a text under 1 MiB that escapes to more is `too-large`, each with
  a control that switches the rule off and must then fail; and a document with a kind that holds a list with no element stays
  whole in every base, tested on a generated configuration (its
  `KubeAuthenticationConfig` holds `jwt: []`) with a control that switches the
  rule off and must then answer `not-same` for every machine.
- **Classes**: common to all, common to a role and own, with a control that
  classes by path alone and must then move a leaf whose value differs; one machine
  alone moves nothing; a machine with no role is in no role group; a list equal in
  a different order is not one leaf, with a control that compares lists as sets
  and must then move it; the fragments of one proposal share no leaf.
- **The verdict**: every machine a proposal covers is `same` as projected, and a
  machine that is `not-same` (an existing fragment in an earlier layer than the
  proposal's, `global` or `site`, that writes a moved leaf or appends to a moved
  list, so that the moved text now composes after it) or `cannot-decide` (a
  reference in a fragment, a contract this build does not compose) is left out with its reason,
  with a control that offers without projecting and must then cover it; leaving a
  machine out changes no other machine's verdict; a group left with one covered
  machine is not offered, and its machines are told why (`notOffered`, with
  `leftOut`). **The projection and the check agree when nothing else moved:** for
  each offered proposal accepted into an empty draft and published with no other
  change since the `Applied` release, the check answers `same` for every covered
  machine, and a mutant of the projection that answers `same` for a machine the
  check calls `not-same` is killed. **Where something else moved, the answers may
  differ, and the test records that the check's is the one shown:** a machine
  renamed, a fragment head advanced by another draft and a first key supplied
  again, each between the accept and the publication, with a control that
  returns the projection's answer after publication and must then fail. A
  `Desired` that is not the machine's `Applied` is `release-waits`; a machine
  whose assignment holds 256 or 255 names, in two groups, is `assignment-full`
  whether or not a proposal is offered for them, and one that holds 254 is not;
  a machine in one group only is `assignment-full` from 256 names. **The
  fragment stands first among the assignment's own fragments of its layer**: a
  machine that selects, in the `cluster` layer, a fragment writing a moved leaf
  differently is `same`, with a control that puts the fragment last and must then
  answer `not-same`, and accepting writes the selection in that position. **A
  machine in both the proposal for all and its role's is projected with the
  pair**: where the pair is not `same` the machine stays in the proposal for all
  and is left out of the role's alone, with `with`, and a control that projects
  each proposal alone must then cover it.
- **Who learns it**: an `author` person is answered, a `viewer`, a service and a
  caller with no `author` are refused; a machine whose root fails each check of
  the document read, a hidden one and another person's file import included, is
  left out as `not-readable` and no member of the answer holds any text of its
  root, tested with a sentinel; the answer is `no-store` and nothing is stored
  (for a person with no approval rule to end (§10.3.3), a full data dump before
  and after shows no write, with a control that stores the verdict; for one
  whose rule ends at authentication because they no longer hold `warden`, the
  only write is that end, which every request records).
- **The fingerprint and the deadlines**: **one test over every reason the answer
  can carry**, so that the class is closed and not each instance: the same inputs
  give the same fingerprint with a read that finishes at once and one that runs
  to its deadline, run once for each of `not-readable`, `release-waits`,
  `assignment-full` (at 254, 255 and 256 names), `no-applied`,
  `recovery-mode-active`, each verdict and each `notOffered.why`, including a
  group that a fast read offers as a proposal and a slow one reports as
  `none-covered`; every input of the fingerprint is a stored one, tested by a
  control that adds any outcome of composing (a verdict, a covered set, a
  `not-composed`, an offered proposal) and must then differ between the two
  reads, and by a control that puts a deadline-caused
  `not-composed`, or only the offered proposals, into it and must then answer
  `409 stale-input`; the fingerprint holds no text and no digest
  of text, tested by changing a base's text without changing its root's identifier
  in a fixture and with a control that hashes the proposals' text and must then
  differ; a comparison that overruns the 20 s deadline is `not-composed` for
  its machine, a read of stored inputs that overruns it is `503` with `rule:
  deadline` and stores nothing, and either arrives inside the clients' 30 s
  header bound; a machine whose `Applied` release records a contract the
  running build does not compose is `cannot-decide` with `not-composed`, and one
  another module version published is compared; an
  acceptance whose rebuild overruns its 20 s is `503` with `rule: deadline`,
  writes no entry and no act, with a control that answers `409 stale-input` and
  must then fail; a machine the body names that is no longer `same` is `409
  stale-input`, and a machine in no group of the proposal, or fewer than two
  machines, is `422` with `rule: machines`, with a control that takes the
  covered set from the rebuild and must then accept a cover the person was not
  shown.
- **Accepting**: only a `warden` person; a stale fingerprint after an adoption
  that changes only machine-specific settings of one machine's root, a re-import,
  a role change, a release and an assignment written since the `Applied`
  release, each `409 stale-input`, with a control that
  fingerprints the proposals alone and must then accept; a hide that narrows the
  caller's read is `409 stale-input` and a hide the caller reads through is not;
  a draft that holds any entry at all, one for a fragment a covered machine
  selects included, is `draft-not-clean`, with a control that checks only the
  covered machines' base and assignment entries and must then accept it, and a
  name with a head, or one that a profile some machine selects pins, is
  `name-taken`, with a control that a profile no machine selects pins the name
  and must then accept it; an invalid or repeated fragment name is `422`
  with `rule: name`, and a proposal selected twice under two names is `422` with
  `rule: proposal`, with a control that accepts it and must then publish a list
  twice; **all or nothing**: a failure at any one entry leaves none, with a
  control that writes entry by entry and must then leave one; the thinned base
  differs from the root by the moved leaves only, and two accepted proposals
  covering one machine write one entry holding both; the assignment keeps its
  earlier selections; a second acceptance into the same draft is refused; no path
  and no text of a proposal in any act, log line, idempotency record or table but
  the fragment revisions and the import base revisions the acceptance writes,
  tested with a sentinel and a control that logs one; **the stored idempotency
  response of an acceptance holds no fragment `document`**, tested with a
  sentinel in a fragment's text and a control that answers with the full entries
  and must then fail, and a replay returns the same text-free answer; after publication
  `pendingConvergence` and the refused `adopt` plan are §3.2.2's.
- **The clients** (operator experience §5.11, client contracts §11.1), each with
  a control that does the forbidden thing and must then fail: `proposal list`
  prints no `document` and no `differences` member (no kind, name or path) in any
  form, `-o json` and `yaml` included, tested with a sentinel in a document name
  and in a mapping key; `proposal show` refuses a standard output that is not a
  terminal and has no `-o` form; the whole text is shown before the question, in
  the command and on the page; nothing is ticked at first and the press is off
  until something is; an answer other than `y` or `yes`, and the end of input,
  writes nothing; a repeat after an unknown outcome sends the same key,
  fingerprint, names, `If-Match`, epoch and principal as printed, reads no
  proposal and shows no text (only the epoch-confirming read of client contracts
  §8.4 item 3), and refuses where one of them is missing, with a control that
  reads a fresh ETag and must then fail; **every machine reason and every
  `notOffered.why`, including those of a group that is not offered, renders its
  own sentence**, with a control that renders each as `no-applied` and one that
  swaps two reasons, each of which must then fail; the web page drops the held
  text on leaving, on `pagehide` and on sign-out; no identifier is shown to a
  person.
- **The stated limit**: an unmarked value common to all machines moves into the
  document and is shown whole, so a change that hides it from the answer is
  noticed.
- **The talosconfig handout** (§3.4): a node that trusts the CA answers
  `talosctl` through the handed-out file, over the endpoints it names; a
  publisher, a warden of another cluster and every service refused with no key
  read and nothing recorded; the lifetime at its default, at the maximum, one
  second above it, out of range and past the CA certificate's end, none of them
  shortened where one was asked; the context, the endpoints and their absence;
  the row and the act; **the private key in no table, idempotency record, log
  line or rendering**, with a control that finds the record's words and the
  row's serial by the same reads; a repeat `409`, also after the maximum was
  lowered; no file where the commit failed, and none where a grant, an identity
  or the cluster was removed between the signing and the commit; each cause of
  an unusable key with nothing signed; and a handout in recovery mode.
- **The kubeconfig handout** (§3.4): the same cases where they are its own, the
  certificate's group and name, the server from the cluster record over an
  imported document's, a set with no Kubernetes CA or a pair that does not
  match, and, on the fixture, `kubectl` using the file against the cluster's
  API server.

Evidence gaps this contract carries rather than closes:

- **Authentication and authorization**: untested by any investigation (FR §9
  item 5, SP30). §10 is design against owner policy.
- **Restore epoch**: inferred (DB §9); no row exercises restoration with an
  epoch, and DS did not exercise the epoch check its code contains (DS §7).
  Restoration is evidenced for `pg_dump` only, not physical backup or
  point-in-time recovery (DB §7).
- **Undetected restore**: a restore without recovery-mode entry is not
  detected (§12.1); design §14.6 accepts this.
- **Recovery-mode entry and executor quiescence**: the other half of FR §9
  item 4, execution and recovery's and still unmodelled.
- **Same-key concurrency**: unmeasured (§7.2).
- **Orphan listing**: PC measured listing under one generation path (row
  065); the check above measures listing at each level of the generation tree
  under the orphan-report identity's policy on the OpenBao version the fixture
  pins against a dev-mode server, and S1 the cluster and claim levels, under
  `--cluster`, against the fixture's (§6.4). No
  other OpenBao version, and no Vault, is measured.
- **Unkeyed configuration digests**: releases and import base revisions persist
  unkeyed SHA-256 digests of whole configurations (§1.1, §6.2), whose
  guessability was not assessed (compilation §4.1; execution and recovery's
  configuration digest). Such a digest is only as unguessable as the whole
  configuration it covers.
- **Migrations**: no v1 tool, online migration or downgrade was tested (DB
  §6.2); rule 1 of §11 relies on the operator stopping the service.
- **Isolation**: only read committed was measured; serializable was not
  (DB §7).
- **Ciphertext determinism**: whether Transit's ciphertext differs between two
  encryptions of the same plaintext was not checked; §6.2 does not rely on it
  either way.

## 17. Choices for owner review

Each is the most conservative option consistent with the design where the
design and evidence do not settle the question. Each is marked in place as
**(choice §17.n)**.

1. **Random application-generated identifiers; sequences never leave the
   database; the manager machine ID is a `mch` identifier** (§2).
   Alternatives: sequence ids with an epoch prefix, which still reissue within
   an epoch no one entered; for machines, an RFC 9562 UUID, as design §4.4's
   wording suggests.
2. **ETags carry a random token beside the revision** (§4.1). Alternative:
   revision numbers alone, which match again after a restore.
3. **Immutability enforced by database triggers** (§3). Alternative:
   application convention with tests.
4. **Publication checks every input head, changed or not, and each covered
   machine's import base** (§4.2).
   Alternative: check only heads the draft changes, accepting releases built on
   moved unchanged inputs.
5. **The import base is the Applied release's; no separate head** (§3.2; a
   published split is the exception, choice §17.89).
   Alternative: an import-base head advanced by the adoption record, which puts
   a persistence write into execution and recovery's transaction.
6. **Publication selects the release as Desired for its machines** (§6.2).
   Owner decision, 2026-09-27 (ginsys/bronzeward#20); design §12.6 now says
   so, and approval gates only the plan that applies the release, which binds
   the selection current at its creation (execution and recovery choice
   §10.24).
   Alternative: select at plan creation or at approval, towards which design
   §12.6's earlier "select the latest applicable approved release" pointed.
7. **No provider or network I/O inside a transaction; fixed lock order; three
   deadlock retries** (§5). Alternative: provider calls inside the
   transaction, holding its locks for the provider's latency, or a pause.
8. **Generation paths carry the claim id and a random value id; orphans are
   reported, never reattached or deleted** (§1.1, §6.4). Alternatives: a
   separate ledger written before each create; reattaching orphans on
   re-ingestion. Compilation §2.3 step 6 states the component.
9. **An idempotency key on every mutating request, recorded only with a
   committed effect, and kept; a record replayed only in its own epoch; no
   deletion of any record** (§3, §7). Alternatives: keys optional; refusals
   recorded and replayed; records expiring after a window; replay across
   epochs, whose response then describes a fenced act. Amended (the lead's
   choice, 29 November 2026, reversible by the owner): an adoption removal or
   detachment deletes the library entry of an open draft that introduced an
   adoption the cluster has no row for (§3, §3.1.1). Design §7.8 item 1 does
   not name draft entries; the extension to every table is this contract's.
   Alternative: mark the entry as dropped, which changes the schema and makes
   each reader of draft entries skip marked rows.
10. **The release's natural key is the draft revision, compared by a digest
    without ciphertext** (§6.2). Alternative: DB's release name plus content
    digest over everything.
11. **A plan's operation is created by the dispatch commitment; before it, the
    plan is the handle, with execution and recovery's states `proposed`,
    `approved`, `committed` and terminal `revoked`, `cancelled` and
    `expired`; an adopt plan's commitment creates its operation in
    `completed`** (§1.2, §8.1). Design §11.1 and §12.5 do not settle when the
    operation is created. Alternative: create it with the plan, in a
    pre-commitment state, and make the commitment its conditional transition
    to `committed`.
12. **Job states `queued`, `running`, `succeeded`, `failed`; a lapsed
    `publish` job is claimed again; an `ingest` operation is created `running`
    and owned through its staging claim, is never queued or re-run, and fails
    with every abandonment of its claim; entry fails active jobs** (§5.1,
    §8.2). Alternatives: resume jobs after recovery; an `ingest` job with its
    own job claim beside the staging claim, two fences for one ingestion.
13. **Recovery mode is per scope** (§12.2): acts that only remove authority or
    record recovery are always accepted; inventory, drafts, ingestion and
    publication are accepted installation-wide, except a publication changing
    the assignment of a scope not yet released; plan creation, approval,
    adoption plans and unfreezing are refused on a scope still pre-restore
    unaccounted; commitments, attempts and adoption records are refused on
    every scope not released in the current epoch; a released scope is fully
    usable. This reads design §14.6's
    pause as covering what can reach a machine. Alternative: refuse every
    mutation but removals of authority and recovery acts installation-wide,
    which cannot clear a scope blocked on a lost key version while exit needs
    every scope released.
14. **Problem documents with codes; a `v1` additive deprecation policy;
    unknown request fields refused; pagination of 50 by default and 500 at
    most; cursors and event ids tied to the epoch; Server-Sent Events, no
    WebSocket** (§8.3, §9). Alternatives: any other error format or policy;
    unknown fields ignored; cursors that survive a restore; WebSocket, which
    design §11.1 also allows.
15. **Adoption approval is a plan with `operation: adopt`, approved by a
    `warden`, whose commitment records the adoption** (§1.2, §9.2).
    Alternative: a separate adoption resource.
16. **OIDC access tokens verified per request, no session, 15-minute maximum
    lifetime; asymmetric signatures only, `iat` required, 60 seconds' skew**
    (§10.1). Alternative: server sessions with introspection or back-channel
    logout, which propagate disablement faster at the cost of state.
17. **One valid automation token per identity, rotated by replacement,
    mandatory expiry of 30 days by default and 90 at most** (§10.2).
    Alternatives: an overlap window during rotation; longer or no expiry.
18. **Every automation identity names a responsible human** (§10.2).
    Alternative: none, leaving edge case (b) of design §13.7 item 3
    unrecordable.
19. **Identity revocation is permanent and refuses authentication; a
    deny list in deployment configuration, naming humans and service
    identities, survives restore and blocks a token reissue** (§10.4). This
    goes beyond design §13.7 item 4, which states what a revocation
    invalidates, without contradicting it. Because identity providers usually
    keep a subject stable, a mistaken revocation locks that person out until
    they are given a new identity. Owner decision, 2026-09-27
    (ginsys/bronzeward#20): accepted with that lockout; a mistaken revocation
    is corrected by issuing a new subject, never by un-revoking. Alternative:
    revocation that only invalidates approvals, as design §13.7 item 4 states
    it, or a reversible revocation, which needs its own restore rules.
    A service identity is listed by its identifier and its name, and the
    tool creates no identity under a listed name (§10.2, §10.4;
    [#391](https://github.com/ginsys/bronzeward/issues/391)). Decided by the
    lead, 2026-10-28, under the owner's 2026-10-07 delegation; the owner may
    overrule it. Reason: it adds no policy. A restore can remove an identity
    created and revoked after the backup, row and name together, and the
    name is then free for a new identity the list's identifier does not
    refuse; listing the name makes "a revocation is permanent" hold across a
    restore as it holds without one, where the name stays bound by its unique
    index. It only tightens admission and adds no stored state. Rejected:
    (B) re-recording the lost revocation on a re-created revoked row, old
    identifier and name, which needs a new `admin` write path for a
    service with no row and its name, and leaves a window until it is
    re-recorded, while the operator needs the name anyway; (C) stating why it
    is not refused, as a deliberate new identity whose roles the operator
    chooses, which is weak because re-creating an identity the restore
    removed is a routine post-restore step and the result would differ from
    the case without a restore; refusing at the tool only, without the check
    at authentication, which leaves an identity created again before the
    name was listed admitted.
20. **With several qualifying roles, the act is recorded under the first in
    the route's order** (§10.3). Alternative: the client names its role in a
    header.
21. **Both unsettled self-approval cases are marked, each with its reason**
    (§10.5). Alternative: mark neither, or only (b).
22. **The owner's answer to the question design §13.7 left open ("which
    role performs the privileged ingestion that feeds an adoption"):
    ingestion, with its marks, takeover and abandonment, and inventory
    creation need a human `author`; a `publisher` creates adoption plans, as
    every plan, and a `warden` approves them** (§9.2, §10.3). Owner
    decision, 2026-09-27 (ginsys/bronzeward#20): no longer interim; a human
    `author` ingests and automation does not. The role ladder (§10.3.4) has
    since moved the ingestion and a person's inventory creation to `warden`. Alternatives: `publisher` for
    ingestion; a dedicated ingestion role; automation allowed. Owner decision,
    2026-11-26 (ginsys/bronzeward#1209): the inventory part is reversed for
    automation holding the inventory permission (choice §17.52); ingestion
    stays human.
23. **Losing a role does not invalidate approvals given under it** (§10.4),
    the question design §13.7 left to the owner. Owner decision, 2026-09-27
    (ginsys/bronzeward#20): accepted for the PoC, stated as a limit; the
    operator revokes the approval or the identity when someone loses the role.
    The alternative needs a directory lookup or a session to observe the loss.
24. **Migrations by explicit command while the previous release serves; a floor
    decides which programs use the database; no rewrite of immutable rows; no
    downgrade** (§11). Alternatives: stop every server for every migration,
    the earlier choice, which interrupts the service at each update; `serve`
    migrates itself, which gives the serving process the schema change; each
    removing migration declares its own floor, which lets a server two releases
    back survive a release that removes nothing; add a migration only when
    stored data changes, which leaves that server admitted after a release that
    only starts to read or enforce something; support more than one release
    apart, which delays every removal and multiplies the pairs to test. Until
    the first published release, one migration edited in place, with earlier
    databases recreated (§11 rule 6). Owner decision, 2026-10-05
    (ginsys/bronzeward#112). Alternative: a migration per change from the start,
    each altering earlier ones, which is an upgrade path no unreleased database
    needs. The schema freezes at the first published release, pre-release or
    not (owner decision, 23 December 2026, §11 rule 6). Alternative: at the
    first release without a suffix, which lets an update between pre-releases
    lose data.
25. **The epoch is a random, never-reissued 128-bit identity compared by
    equality, with no counter** (§12.1), as execution and recovery's revision
    requires (§1.2 item 10).
    Alternatives: a counter in the database, which a restore rewinds; an
    external high-water mark (for example in OpenBao or a file) checked at
    startup, which could detect some restores but adds a dependency that can
    itself be restored.
26. **A server-side recovery-start flag keeps the dispatch gates closed; entry
    still needs the `admin` API act, served only under the flag and
    committed at most once per start** (§12.2). Alternatives: entry by a
    server-side command before the service starts, which performs no role
    check and so sidesteps design §13.7 item 5; for the once-per-start rule, an
    expected epoch the client sends with the entry, which fences the same
    duplicate but lets any process enter.
27. **A restore keeps the automation tokens, stored grants and standing rules of
    the backup** (§10.6, §12.3; owner decision, 27 December 2026). Alternative,
    as earlier versions did: end them at the recovery entry, so that no
    revocation a restore removed is undone, and write each again after every
    restore.
28. **Drafts and releases cover one cluster; a library fragment or profile
    is shared, and a change to it reaches a cluster only through that
    cluster's own adoption** (§3.1, §3.1.1). Owner decision, 2026-11-25
    13:44 CET (ginsys/bronzeward#1095): "B is the only reasonable choice
    here". A change creates a new revision and moves no cluster. Each
    cluster adopts a revision in a draft of its own, which its plan's diff
    shows, so a change is never applied to a cluster whose operator has not
    seen it there. The pin is one adoption per cluster and library name, so
    assignments keep selecting by name (choice 31) and a list shows every
    cluster still on an older revision. The cost: a change reaches each
    cluster by a draft and an apply of its own, and a library revision carries
    no reference rows (compilation choice §16.12). Alternatives: a cluster
    picking up a shared change at its next publication with no draft of its
    own naming it, which applies a change nobody in that cluster read, since
    every cluster is a real one; a library change in a draft of its own, which
    has no cluster, no release and so no plan to review (chosen for the writing
    step on 1 December 2026, choice 73); one publication that
    covers every cluster using the changed fragment, which makes one apply
    cover several clusters.
    Reversed in part by the owner on 29 November 2026
    (ginsys/bronzeward#1312), decided and not built: one approval may cover one
    cluster, a set or all
    ([design §12.7](../design/Talos_Configuration_and_Machine_Management_Design.md#127-application-approval-and-dispatch-boundary)).
    The owner's answer of 30 November 2026, 09:28 CET (typed "A"), settles what
    it names: one act names the exact plans shown and records one approval per
    plan. Drafts, releases and plans stay as above, so what is reversed is only
    that no confirmation spans clusters (§3.1). This contract still describes
    what the server does.
29. **Talos access: the endpoint per machine in the database, the cluster's
    Talos CA key per cluster in the provider at a path derived from the
    cluster's id, held by the signer identity, which signs a short-lived
    certificate per use for the ingestion and executor identities** (§3.3,
    §3.4). Replaces the choice of 2026-10-02 (ginsys/bronzeward#22): an
    operator-written, provider-held talosconfig. Owner decision, 2026-11-18
    17:08 CET (ginsys/bronzeward#869): Bronzeward supports every first key
    (a control plane configuration, an endpoint with a secrets bundle, a
    talosconfig) and keeps the signing key. The reasons of the 2026-10-02
    choice stand where they still apply: the provider holds management
    credentials (design §7.1), so the key gets the provider's versions, audit
    and backup pairing, and each cluster's key stays its own. Alternatives:
    the operator-written talosconfig (a lifetime and rotation the operator
    owns, and a standing `os:admin` credential in the provider; kept as the
    decision of 21 October 2026 until the owner reversed it); one
    deployment-wide credential file named in the server's configuration,
    which keeps a credential for every cluster outside the provider and its
    backups; a credential stored per machine, which Talos does not have (one
    cluster authority signs for every node); a route that accepts the key
    through the normal API without extraction before persistence; a stored
    long-lived certificate signed once, which a short lifetime per use
    avoids holding. Executor observations, which may have no plan, use a
    read-only client and need no approval; only decryption and mutating
    requests do (§3.3; owner decision, 2026-10-02). Alternatives: a separate
    observer identity, holding the same mutation-capable credential;
    observations under the ingestion identity, which can write secret
    generations.
30. **The orphan report lists generation paths under an identity of its own,
    `read` and `list` on `secret/metadata/gen/*` only, with its own token
    file** (§6.4). Owner decision, 2026-10-03 (ginsys/bronzeward#22): a
    listing reveals random identifiers, never values, and the dependency
    monitor's metadata identity keeps its `read`-only grant (dependency
    monitor choice §11.9). Alternatives: grant the metadata identity `list`
    on `secret/metadata/gen/*`, one credential fewer but a capability the
    monitor never uses, the alternative §11.9 rejected; no listing, reporting
    abandoned claims from the database alone, which names no path (a claim
    records none, and choice 8 rejected a path ledger) and cannot see the
    orphans of a claim a restore removed.
31. **A profile pins fragment revisions; an assignment selects by name,
    each name read as the cluster's view of it; six fragment layers**
    (§3.1, §3.1.1). A profile is "an ordered list of fragment revisions"
    (design §6.2), while T3's check of unchanged heads and choice 28's
    adoption need the assignment to name sources. Pins and names are checked
    when the draft is updated and again at publication, except a pin or
    selection of a library name in a cluster-scope profile or an assignment,
    which is checked at publication only (§3.1.1). Alternatives:
    profiles naming heads too, which makes a profile's content move without
    an edit to it; assignments pinning revisions, which leaves T3's unchanged
    heads nothing to protect and an adoption no way to reach a cluster's
    machines without an edit to every assignment. Library scope is defined by
    choice 28 and §3.1.1.
32. **The operator records each machine's platform mode at inventory** (§3,
    `platform`). Compilation §6 step 8 validates "in the node's platform
    mode", and no other record holds it: a `source: document` import never
    reads the node, and a document carries no mode. The mode is fixed with
    the machine, like its identity key, and each release machine records it
    as its `mode`. Alternatives: read it from the node at each publication,
    which adds a Talos read to a step that holds no Talos access and fails
    for a document-only machine; a cluster-wide mode, which a mixed cluster
    cannot use; a default, which records a guess as a fact.
33. **A release covers every machine of its cluster that has an import
    base** (§6.1), each with its assignment after the draft, or with none,
    compiling on its base, with its own name as its hostname where the base sets none (compilation §6.1 decision 2). Design §11.2 makes a release the cluster's
    desired state, and an adoption entry reaches every machine of the
    cluster that uses the name, though no draft entry names the machine
    (choice 28). Alternatives: only the machines a draft
    entry touches, which leaves a changed fragment's other users on their old
    release; every assigned machine, refusing one without an import base,
    which blocks every publication of the cluster until each assigned machine
    is imported. Cost: each publication compiles every covered machine, and
    one machine's failing dependency refuses the cluster's publication.
34. **A publish job uses ingestion's timers** (§5.1): its lease is
    `ingestion.lease`, its owner extends it every `ingestion.heartbeat`, and
    the process's publish worker also looks for an eligible job every
    `heartbeat`. A process has one set of timers, already validated in order
    (the heartbeat shorter than the lease), and a publication, like an
    ingestion, holds its job only while it works outside the database.
    Alternatives: a publication block with its own lease and heartbeat, which
    adds configuration no PoC case tunes apart; a fixed lease with no
    extension, which a compilation of many machines can outlast, letting a
    second worker take a job the first is still building.
35. **Bodies report revision numbers for reading; a precondition takes the
    whole ETag or an immutable identifier** (§2, §4.1). A number in a body
    shows a reader where a record stands, and binding a request to it would
    let a restore that reissues the number match it falsely. So no request
    takes one: a draft write takes the draft's ETag, and an approval names its
    plan by the plan's identifier, never reissued, whose content is
    immutable. Alternatives: bodies report a number only in the ETag form,
    which needs a token on every record a body names, heads and plans
    included, for no request that would use it; an approval bound by the
    plan's state ETag, which adds nothing, since the approval is checked
    against the plan's current state under its lock and the plan it approves
    cannot change.
36. **The review route shows the staged change to the roles that may mark**
    (§9.2, compilation §3.6): `GET /ingestions/{id}/review` answers the
    sanitized document of a `paused` claim to a `warden` (`author` until API
    revision 25, §10.3.4), human only, with
    `no-store`, and records no act. The document can hold a value nobody has
    marked yet, which is what the review exists to find. Alternatives: show it
    to any role, as other reads are, which hands unmarked values to
    every role and to automation; record an act per read, which
    adds a write to a read and keeps nothing a log does not; or return it
    only in the `POST /ingestions` response, which a reviewing operator on
    another instance, or after a restart, could not read again.
37. **A plan's durations are whole seconds, each defaulting to the
    deployment's** (§9.3): a creation request may give any of them, from 1 to
    604800, and one left out is `execution.planDefaults` (24 hours expiry,
    5 minutes observation age and check validity, 1 minute transport and
    10 minutes verification deadline, 3 attempts; the transport default never
    exceeds the maximum transport deadline). The plan binds the values it was
    created with; a later configuration change moves no plan. An out-of-range
    value is `400 invalid-request`, refused before the request is admitted, as
    any malformed body is; what depends on the deployment (the defaults, the
    maximum transport deadline) is applied in the creation transaction, after
    the key lookup, so that a configuration change never turns a committed
    request's replay into a refusal. Alternatives: duration strings, a second encoding
    in an API whose other numbers are integers, with a parser's leniency as
    part of the contract; every value required, which makes each client carry
    the deployment's policy; fixed constants, which no deployment could tune
    to its machines' reboot and verification times.
38. **An adopt plan's evidence is the import base revision and whether the
    release differs from it, not a diff or digests** (§9.3, execution and
    recovery §6.3): `pendingConvergence` is `true` when the release's
    artifact digest is not the import base's configuration digest. The
    approver learns that the adoption leaves convergence to a later
    `apply-config` plan. That plan's diff is withheld while the node holds
    the import base's configuration, which has no redacted whole form, unless
    the release differs from it in form only (choice §17.48); its
    approver relies on the release's validation and this plan's evidence.
    The same holds for the import base revision's own summary
    (`GET /import-base-revisions/{id}`, §9.2): it serves the revision's size
    and counts and neither digest, nor any text of its document.
    Alternatives: the
    two digests in the body, which no read answers and which would let a
    reader confirm a guessed configuration offline; a diff from the import
    base's sanitized document, which is source text with references, not a
    redacted whole configuration, so the diff would mix two forms.
39. **Self-approval reasons come from the release's own records, recorded in
    §10.5's table order** (§10.5): a release contains its sources' revisions
    and its machines' import base revisions, and its draft's entries name the
    revisions it introduced. An approval reads them in its transaction without
    a lock: each is immutable or, once the draft is published, no longer
    written. Alternatives: count as introduced every revision the cluster's
    previous release did not contain, which turns on which release is
    "previous" and reads a revision reverted to as reused although the draft
    chose it again; record the reasons in the order found, which lets two
    equal marks differ.
40. **Clients resolve principal identifiers with one batch read, not names
    in bodies** (§9.2): `GET /principals` maps up to 100 identifiers to their
    kind and issuer, subject and display name or service name, for any role, and answers
    one no row holds as `unknown`. A client resolves the identifiers a view
    shows in requests of at most 100 identifiers each, each given once. Every role already reads the bodies that name these
    principals and the act log (§10.5), so the read adds only the issuer and
    subject or service name of principals a caller already sees by
    identifier. Alternatives: the name served
    next to each identifier in the bodies that carry one (acts, releases,
    plans, approvals, recovery entries), which changes five bodies and every
    later one, joins the principal table into each of their reads and repeats
    a name per item; a read of one identifier, a request per principal a view
    shows; the read restricted to some roles, which hides nothing those roles
    do not already read by identifier; the row's revoked flag served too,
    which is not whether the principal is refused: `deniedSubjects` refuses
    a subject whose row is unrevoked, and a restore to a backup taken before
    a revocation leaves the row unrevoked while the subject stays refused
    (§10.4, §12.3), so the member would show a refused principal as
    unrevoked, and a display needs no revocation state. A human's display
    name, owner choice BW-335-display-1, is option (b) below, the owner's
    answer of 27 October 2026: the claim `auth.oidc.displayClaim` names,
    default `name`, else `preferred_username`, kept in the row's own
    `display` column, taken only from the subject's own access token and
    refreshed by each of its admitted mutating requests in a statement of its
    own before the request's transaction (§10). It gives readable names, at a
    cost: many providers let users edit these claims, so a view could show a
    name chosen to look like someone else's, and only the subject served next
    to it identifies the human; an access token need not carry the claim, so
    the member may be `null` throughout, and a client then shows the subject;
    a row created without the subject's token has none until the subject's
    own admitted mutating request; and the refresh, written only when the
    value changed, locks the row `FOR NO KEY UPDATE`, which waits for the
    row's `FOR SHARE` and `FOR UPDATE` holders (§10) but not for rule 5's
    `FOR KEY SHARE` (§5). Alternatives: (a) issuer and subject only, with
    nothing to store or keep current and nothing a user can change, but a
    provider whose subject is an opaque number (the fixture's Zitadel issues
    one) shows people by that number; (c) names kept in a table of their own,
    maintained by an operator, which a user cannot change, but this
    specification names no source or route that fills the table; the name
    taken from a read's token too, which would make reads write; the row's
    `name` column, which holds a service identity's name and which the row's
    check keeps `NULL` for a human; and a write on every mutating request,
    which would lock the row each time whether or not the name changed.
41. **An import base's text is read by any `author` when it was read from a
    node, and otherwise only by the author who imported it from a file and
    reviewed it** (§3.2, §9.2; owner decision of ginsys/bronzeward#858, 18
    November 2026, 15:12 CET: shown only after the author reviewed it, and the
    author is the person who provided the configuration file; reversed for an
    import read from a node by the owner's decision BW-node-config-readers-1,
    21 November 2026, 20:36 CET, answer B, after BW-onboard-import-read-1 of
    17:53 CET and its correction, which reverses what ginsys/bronzeward#902
    (closed) had made the route refuse: the author role may read a node's
    configuration, whether it arrived by import or by drift adoption):
    `GET /import-base-revisions/{id}/document` answers the stored sanitized
    document, under `no-store` and recording no act, when the claim recorded
    the source `machine`, to any `author` with no review, importer or kind
    test, or when the import's source is `document`, the caller is the
    revision's `author` and that same principal continued the import's
    operator review (compilation §3.6 item 5). The readers were the same as
    those of `GET /ingestions/{id}/review`, which then showed any `author`
    the staged document of any paused claim. (Since API revision 25 the review
    needs `warden` and this read does not: choice
    §17.64. Since API revision 26 a `warden`'s hide of a copy narrows these
    readers: §3.2.1, choice §17.67.) The documents and the time are
    wider: the review shows the staged text of a claim that asked for a
    review, while it is paused, and this read shows the stored text of every
    import read from a node, reviewed or not, for as long as the revision
    exists, which the owner accepted as built by decision
    BW-node-config-stored-versions-1 (21 November 2026, 23:32 CET, answer A:
    "Every stored copy, at any time"), beside BW-node-config-readers-1. The
    change takes no API revision (§9.1): the table's
    "Adds" column names a route, a field, a header or a problem code, and this
    adds none, only who the existing route answers; the narrowing of the same
    route by ginsys/bronzeward#902 took none either. Servers of the same
    revision therefore differ on this read: one built before the change refuses
    an import read from a node that one built after it answers. A client cannot
    detect it from `GET /server` and must not assume the read works: against a
    server that still refuses, it shows the refusal as it comes. The continuer is recorded on the claim,
    `staging_claim.continued_by`, by the continuation's own `UPDATE`; the
    source, `staging_claim.source` (`document` or `machine`, as the ingestion
    request named it), by the claim's creation, because no stored fact says
    it afterwards (the operation holds no request, the idempotency
    fingerprint is a keyed digest and the staged input ends with the claim);
    nothing reads the audit log for either. The record shows a continuation, never
    that the text was read, since the review read records no act (choice
    §17.36). For a file import, another `author` is `403 forbidden`
    (`not-the-importer`) before anything of the review is revealed; the
    importer is `409 conflict` (`import-not-reviewed`) for an import made
    without review, one continued by another author and a continuation that
    predates the column; a claim that records no source cannot say what it
    read, so it reads nothing for anyone (the check fails closed: `403` for
    another `author`, `409` for the importer). The check
    selects the document only after it passes. The document can still hold a
    value nobody marked (compilation §8.4), so the clients treat it as the
    review's text (operator experience §9). Alternatives: the summary read with
    a text member, which weakens that read's no-text contract and its test;
    showing a file import to any `author`, which the owner set aside; a
    stored `connected_by` on the cluster, so that only the person who
    connected it reads a node's text, which the owner set aside for the
    simpler rule (no stored fact says who connected a cluster); a redacted whole
    form, which choice §17.38 records none of; reading the continuer from the
    `act` log, which is not an authorization source and has no index for it;
    refusing a continuation by anyone but the importer, which narrows who may
    continue another author's import and is the owner's call.
    **A value found after an import was released.** On 25 November 2026,
    12:18 CET, typed "A" (ginsys/bronzeward#1084), the owner chose no change:
    the machine is imported again with the path marked, and authors can still
    read the old copy. **Reversed in part** (owner,
    30 November 2026, 09:03 CET, typed "B: a warden hides the old copy", same
    issue): a `warden` may hide an old stored copy in which a secret value was
    found; the act is audited, and after it only a `warden` or an `admin` reads
    that copy; the value stays stored, so it must still be rotated
    ([design §11.1](../design/Talos_Configuration_and_Machine_Management_Design.md#111-api-style)).
    The contract, with every view of an old import and whether the hide covers
    it, is §3.2.1 and choice §17.67.
42. **A signed-in `warden` may learn whether Bronzeward holds a cluster's
    Talos CA key, by a metadata read under an identity of its own, the
    access-presence identity: `read` on `secret/metadata/access/talos-ca/*`
    only, with its own token file** (§3.3, "Presence"). Owner decisions,
    2026-11-18 (BW-836-credential-presence-1, 12:21 CET, ginsys/bronzeward#836:
    the server may tell, by reading metadata, never the value;
    BW-855-presence-identity-1, 15:12 CET: "a new narrow identity is the best
    option in current context"). Both were taken for the operator-written
    credential; ginsys/bronzeward#888 replaced it with the CA key held by the
    signer. The disclosure decision stands for the new path. The identity
    choice is kept because its reasons, the containment and audit of a
    request-driven path, do not depend on what the secret is; the owner may
    still revisit "current context". The
    answer is presence, the latest version and its creation time, never a key,
    a path or a policy, and "present" means only that a latest version exists
    that is not deleted, not that Talos trusts it now. The route is a
    sub-resource of the cluster, not new fields on `GET /clusters/{id}`,
    because that read is open to any role with an ETag and this one is for a
    `warden` (`author` until API revision 25, choice §17.63): a person, and since API revision 22 a service with `author` that also holds the
    `first-key` or the `key-replacement` permission (owner decision of 28
    November 2026 on ginsys/bronzeward#1223; `inventory` does not open it.
    Keeping the read for people was not taken: it leaves an automation unable to
    check what the `503` of an unconfirmed supply tells it to check).
    Alternative: the metadata identity the server already
    holds for publication and the dependency monitor, passed to the new route.
    It needs no new credential and it lost on containment and audit, not on
    protection from a compromised server, which holds that token already: the
    path is built in a request-driven route, and a bug there would read the
    metadata (versions, creation times, no values) of any secret and the state
    of any Transit key under a broad grant, where the narrow identity makes the
    provider refuse it, and the provider's audit log names the presence read
    apart from publication and monitoring. The signer identity was not
    considered: it reads the key itself. The cost of the chosen course is one
    more token file to hold and rotate. Other alternatives: the answer taken
    from the cluster's `FirstKeyAct` timeline, which needs no provider read and
    no identity, and lost because the owner decided on a metadata read, because
    an act and the provider can differ (a provider write the act never
    followed, or a key removed in the provider by an operator, the audit
    coordination point of ginsys/bronzeward#890) and because it cannot tell a
    deleted latest version from a present one; a route returning the key, which
    the rule that the normal API never carries a secret value rules out (§3.3);
    no route, which the owner's decision rules out; the presence reported inside
    `GET /clusters/{id}`, which would show it to every role. The route name
    keeps `talos-access` (§3.3 is still "Talos access"); `GET
    /clusters/{id}/first-keys` would pair with the supply route and read oddly
    as a collection.

43. **A machine has an optional stored name, unique within its cluster, set at
    inventory and replaced by a `warden`** (§3.5; gap G8 of operator experience
    §11). Owner decision, 2026-11-20 (BW-machine-name-1, ginsys/bronzeward#951;
    Serge, typed 11:33 CET in the bronzeward lead's session, answering the four
    alternatives below): "A. Stored name in the API - can optionally become the
    hostname too, or can be different?" The answer to the question is §3.5: the
    name and the Talos hostname are independent, and the name's grammar makes it
    a valid hostname so that a later specification can offer it as the
    hostname's default. **The grammar was one label until 2026-11-21, when the
    owner decided that a machine is named by its full hostname** (Serge, typed
    17:46 CET in the bronzeward lead's session: "A machine is named by it's FQDN
    hostname", and "for the talos node name, I'd prefer having the FQDN name
    shown in bronzeward"; ginsys/bronzeward#1065): the grammar of §3.5 now allows
    dots, and a machine with no name shows its address. Alternatives he had: the
    first label only, which two nodes of different domains would share. Cost: a
    node name Kubernetes derives from the first label can clash across two
    names, which compilation §6.1 item 6 now says. Serge's direction for that specification (typed 11:36
    CET: "when setting the hostname, the default could be the machine name (if
    set)") was carried by ginsys/bronzeward#976, which choices §17.44 and §17.45
    and compilation §6.1 have since decided: the independence stated here
    holds no longer for a machine whose hostname the configuration leaves
    unset. Design choices, owned by the specification and open to review: the
    route follows the endpoint replacement (§3.3), so a rename is a `warden`'s
    write (human only until API revision 21, then open to a service with the
    inventory permission) that leaves a timeline entry and an act and is accepted in
    recovery mode; the grammar is lowercase only and a name with uppercase is
    refused, never folded, so there is one spelling for one name; the route
    cannot clear a name, which leaves clients two states, at the cost that a
    machine once named stays named; and no new immutable entity is added, since
    the timeline entry and the act are the record. Alternatives: labels kept by
    each client (a file for the CLI, browser storage for the web), which splits
    one fact between devices, shows a second browser none and does not survive a
    restore; a name composed by the client from the cluster name, endpoint and a
    short node ID, which repeats what the tables show beside the identifier and
    is no name an operator chose; the hostname read from the
    rendered configuration of the applied or desired release, which has no
    value before a first publish, costs a review read for each
    machine and is not unique. A route that clears the name, or `name: null` on
    the replacement, was left out for the fewer client states. The cost of the
    chosen course is an API revision, a migration of one nullable column and a
    unique index, one write route, and titles that change when a machine is
    renamed, so a copied title is stale.

44. **A release pins the name it compiled with and records where each
    machine's hostname came from** (§3.5, §9.2; compilation §6.1, choice
    compilation §16.36). Owner direction: Serge, typed 2026-11-20 11:36 CET in
    the bronzeward lead's session, "when setting the hostname, the default could
    be the machine name (if set)" (ginsys/bronzeward#976, ruled by the
    bronzeward lead on 2026-11-21 on the plan's decisions). Design choices,
    owned by the specification and open to review: a release machine records a
    `hostname` member (`source` and, for `machine-name`, the `name` used; the
    derived `nodeName` joins it in revision 18, execution and recovery choice
    §10.39), a
    source column added `NOT NULL DEFAULT 'unrecorded'` with the default then
    dropped, so that a new release must state it and every older row reads
    `unrecorded` with no `UPDATE` (the table is immutable), and a nullable name
    column, served on the release read and its review, as API revision 15; a
    rename changes no release; "unless the configuration already sets one"
    means three cases that leave the name unused: an explicit hostname, an
    `auto: off` document with no hostname, and the legacy stable feature
    (compilation §6.1 item 2); the stable automatic hostname that the generated
    base carries is no setting and does get the fill; the provenance records keep to
    secret-reference occurrences. Alternatives: derive the source on read by
    comparing the redacted hostname with the current name, which is wrong after
    any rename; a machine member that says whether its hostname comes from its
    name, which costs a release read for each machine, the cost choice §17.43
    rejected for the name itself; extra fields on a provenance record, which the
    read refuses (§9.2). The cost is an API revision and a migration of two
    columns, one with a dropped default.
45. **A rename races neither a publication nor an ingestion**
    (§3.2, §4.2, §6.2). T3 compares each covered machine's name with the
    snapshot's, and the draft transaction of an ingestion that removed a filled
    hostname compares the machine's name with the one ingestion used, each
    `409 stale-input`. Both read the name under the machine row lock a rename
    takes `FOR UPDATE`. Alternatives: no check, which lets a release carry a
    hostname the machine no longer has a name for, and lets a removed hostname
    leave a machine with neither the old nor the new one; a retry inside the
    transaction, which hides a rename from the operator who made it. The cost is
    a refusal an operator meets only when a rename and a publication overlap.
46. **A discovery takes a name and dials the address it resolved once**
    (§3.3, §9.2). The read stores nothing and its answer names each member by
    address, so the reason for the IP literal rule (a name that moves between a
    check and a request) does not reach it, while a lookup per dial would
    bring that reason back. The server therefore resolves the name once under
    the call's deadline and gives the address to the key read, the signing
    and the first reads of the cluster; the walk's member dials keep the
    addresses the member list gives, as before. The certificate of a name
    endpoint is checked against the name, as `talosctl` does with the same
    file, while the dial stays on the resolved address: trust anchor and dial
    target are unchanged, so the check is no looser. What it adds to
    ginsys/bronzeward#1009: a lookup, by the server's resolver, of a name an
    author supplies, and a dial of the first address it gives; no address an
    author could not already name as an IP literal on this route, and no
    restriction either way. The cost: a name needs itself among the nodes'
    certificate names (`machine.certSANs`), and a name that is not there
    answers `503 talos-access-unavailable` where `talosctl` would also fail;
    a typed address keeps today's check.
47. **An assignment may select nothing; a machine is under management when a
    release holds an assignment revision for it** (§3.1, §9.2). A plan binds
    the machine's assignment revision and the plan's commitment compares it
    (execution and recovery §3.2 item 2), so a machine whose release holds none
    can never be planned: a cluster taken under management by connecting it
    (ginsys/bronzeward#1068) had imported configurations and no way to a plan.
    The update therefore accepts a body that selects nothing. Compilation reads
    the selections only, so the machine's configuration digest is the same
    with such an assignment as with none (a machine never assigned compiles on
    its base, with its own name as its hostname where the base sets none, compilation §6.1 decision 2), and the release digest differs, since it includes the
    revision. The API revision does not change: the widening adds no field,
    route or problem code (§9.1, the same reading as the name grammar widened
    in §3.5, choice §17.43). A plan for a release that holds no assignment revision for a
    machine with no assignment at all is refused `409 conflict` in words that
    say so and name the next step (a draft that adds an assignment for the
    machine, one that selects nothing is enough), where a machine whose
    assignment has a head since the release keeps the moved-head words. A
    client that sends a selecting-nothing body to an older server gets that
    server's `400`, with no revision to tell it apart. Alternatives: a plan
    that binds no assignment revision, which changes a bound value every later
    comparison reads and the NOT NULL column of the plan, for a machine that
    nothing else distinguishes; leaving the assignments to the person, which
    leaves a connected cluster one undocumented step short of its first plan
    and, as the first walk with real nodes showed, a person looking at a
    published release with nothing to plan.
48. **A release records whether it differs from the machine's imported
    configuration in form only** (§3.1, §9.3, API revision 13). A node's text
    carries comments, and every compilation re-encodes without them (compilation
    §6 step 7), so a machine adopted from its own bytes and published with
    nothing selected read "differs" although it holds the same documents,
    keys and values. Applied and drift keep meaning the bytes on the node, and
    adoption, commitment and the digest function do not change. Publication,
    which holds both plaintexts, records per machine (`release_machine.form_only`)
    that the compiled configuration and the resolved import base hold the same
    documents in the same order, every key and every value equal, secrets
    included, differing in comments, key order, indentation, quoting or flow
    style; anything the comparison cannot decide (an alias, an anchor, a merge
    key, a duplicate key, a tag outside YAML's core schema, a parse error)
    reads "differs". A machine whose import base declares an identified
    embedded document reads "differs" as well: the resolver writes that string
    back in its own encoding, so its value is not the node's. A machine whose
    import removed a hostname document that was exactly what the fill writes
    reads true while its name is the one recorded at import, and "differs" after
    a rename (compilation §6, choice §16.39). A machine whose import removed a
    document that held more than the fill writes reads "differs" (compilation
    §6). So does one whose import removed a legacy `machine.network.hostname`
    key equal to its name (compilation §2.3 step 2a): the node holds a key and
    the release sends a document, and whether that changes nothing on the node
    is unmeasured (ginsys/bronzeward#1040). A machine compiled on an own text of
    a saved version (§11) is never in form only: that text is not the import. A
    release that replaces an
    `Applied` release, rather than the adopted text, is compared with that
    release's own content, and the machine then reads not pending (choice
    §17.87). The verdict is read in three places, each with its own condition:
    the machine's `formOnly`, true while its Desired release is pending, no
    drift is open and Applied's digest is the import base's; an adopt plan's
    `baseline.formOnly`, true for a first adoption whose release is pending,
    since Applied is not yet recorded; and a plan's `diff.fromFormOnly`, which
    shows an apply-config plan's diff from the Applied release when that release
    differs from its own import base in form only, no drift is open and Applied's
    digest is that import base's (a diff that is otherwise withheld because
    Applied's digest is the import base's and not the release's artifact's). The
    machine's `formOnly` judges the Desired release and the diff the Applied
    one, so after a content-changing Desired release is published the machine's
    `formOnly` can be false while `diff.fromFormOnly` is true. The first apply still sends
    the release's text, comments omitted: the words say so, and no rule changes.
    The verdict trusts the provider's version of each secret the import pinned
    (generations are created create-only at import, and publication refuses a
    version whose recorded identity changed), and it does not prove that value is
    the node's; the baseline cannot be decrypted by any identity (compilation
    §2.3), so no comparison with it is offered. Releases published before the
    column read false. Alternatives: a compilation that reproduces the node's
    text when nothing is added, which one later fragment defeats and which drops
    a normalisation the compilation states on purpose; a normalised form in every
    comparison, which makes Applied and drift stop meaning the bytes on the node,
    the largest contract change for the same gain. Comparing a release with
    the content of an `Applied` release is choice §17.87: there the machine
    reads not pending, where here it stays pending.

49. **A machine's role is read from its import base at import and served as
    `role`** (§3.2, §9.2, API revision 14; ginsys/bronzeward#1096). The page
    that applies a change to selected machines shows whether each is a control
    plane or a worker, and no read served it: connect discovery knows it and
    stores nothing. The import base's document carries `machine.type`, so
    ingestion reads it once, stores it beside the document as a nullable
    `machine_role` of `controlplane` or `worker`, and a machine's read serves
    the value of the newest import base revision written for the machine,
    published or not. A document that names no type, a type
    other than those two, text that does not parse, or documents that name
    different types give null, and an import is never refused for it: the role
    is a label, and no machine is unusable for lacking one. Rows that exist when
    the column arrives keep null (the table refuses an update, §4.4), and a
    machine added by hand has no import base; neither is backfilled, and a later
    import fills it. The field changes no plan, approval, authorization or dispatch
    contract. Alternatives: a field set by the person, which the document
    contradicts the day the node is re-imaged; reading the type from the rendered
    configuration at each request, which parses a document per machine per read
    and cannot see an older import; a field on the machine row, which a second
    import of a machine whose type changed would have to update, and the import base
    already keeps one value per import.
50. **Refactoring an imported configuration rests on the ordinary diff and the
    approver, within the limits of the plan's diff (§9.3); a typed equivalence
    check and a thinner-base route are not adopted** (design §9.1 step 5;
    ginsys/bronzeward#918). **Superseded on 1 December 2026 by choices §17.75
    and §17.76**, which are specified and not built; until they are, what this
    choice says of the work today holds. The plan's diff is a line diff of redacted
    configurations, and it is withheld, with no text, where either has no
    redacted form or the machine holds a configuration other than its `Applied`
    release's artifact, unless the release differs from the import base in form
    only; where it is withheld the approver has no comparison and approving does
    not establish equivalence. Decided by the
    lead of the Bronzeward campaign on 24 November 2026, after specification
    reviews could not make the check disclosure-free; the owner may reverse it.
    The owner's order of 19 November 2026 (ginsys/bronzeward#861) stands: the
    check first, then an assisted proposal, and no automatic split; this choice
    defers the first step, it does not reorder them. **The rejected design,
    drafted in the review of ginsys/bronzeward#1145 and not adopted:** a
    check, run in the publish operation on plaintext, that compares the typed
    documents of the `Applied` composition and the draft's, with a draft route
    that stores a thinner import base as a subset of the current one; narrowed
    to entries the route wrote over a base read from the node, and to
    compositions that hold the same references at the same pins. **The reason:**
    the check's result, a boolean, a refusal kind or a path, is a function of
    the resolved secrets of both compositions, and no principal in this
    specification is entitled to a secret, so each wording closed one reader and
    exposed the next. The cases that remained: a mapping reference merged with a
    fragment's mapping, where the merge happens after resolution and a private
    key's presence decides equal or not; and the redaction of a difference
    path, which prints a placeholder exactly when a short guessed key matches a
    referenced secret. Earlier ones: a second author who edits fragments and
    publishes, a reader of an old failure after the `Applied` root changed, and
    a fragment that reuses a reference extracted from another author's private
    import. **What a later design starts from:** an operator role that may
    read secrets, a result served only to it, and a comparison made before
    resolution or on resolved values the reader is entitled to. Until then a
    person who refactors an imported configuration writes the fragments and a
    new import by hand, and the approver reads the ordinary diff and plan.
    Alternative: accept the leak as a residual of a single-operator PoC,
    rejected because accepting a disclosure in a specification is the owner's
    decision to make and not an editor's.
51. **The compiler reads the Talos CA key at the signer's path, and an import
    creates no generation of it** (§3.3, "The compiler's read, and the signer's match
    check"; compilation §1, §2.3 step 3a, §5.1 and choice §16.40;
    ginsys/bronzeward#889). Owner decision, 2026-11-25 11:54 CET, typed "B'".
    The compiler's grant is `read` on `secret/data/access/talos-ca/*`, beside
    its grant on `secret/data/gen/*`, because a control plane configuration
    must carry the key. The table in §3.3 states which identity writes and
    reads each location. Alternatives: keeping a second copy as a generation the compiler reads, rejected because
    the compiler's grant on `secret/data/gen/*` would then silently be a grant
    on the CA key beside the signer's own copy; resolving the reference in a
    component other than the compiler at apply time, rejected because it moves
    the copy and widens the grant on this path to that component; not
    extracting the key, rejected because adoption needs the import base to
    reproduce the imported configuration. Cost: the compiler's grant reaches
    every cluster's path under `talos-ca/*`, bounded by the application only.
    The encrypted baseline still holds the imported value (compilation §2.3
    step 8). The version limit of the signer's path is a residual, accepted and
    defined in §3.4 ("Replacing a first key"). The old create-only generation
    never had it, and design §7.8 item 1 says Bronzeward never writes a
    referenced path past its limit, so it is a stated exception to that item;
    no retention setting, write guard or grant is added, because a rare and
    visible failure does not justify a provider-setup prerequisite, a signer
    behaviour change or a new grant (lead's decision, 2026-11-25 15:59 CET,
    reversible by the owner).
52. **Automation holds separate permissions for the actions opened to it, none
    by default, with the same kind of token** (§10.3.1; design §13.9;
    ginsys/bronzeward#1209). Owner decision, 2026-11-26 23:40 CET. The names are
    `inventory`, `first-key` and `key-replacement`, a list on the token row
    beside its roles (ginsys/bronzeward#1223, the mechanism; the alternative of
    a join table or of permission names inside `roles` was not taken, because
    a rotation and a renewal then copy one row, and no role may grant one).
    Inventory is the first: automation holding it may do all of it, discovery included
    (owner decision, 2026-11-26 23:44 CET); built as API revision 21 on the five
    inventory routes (ginsys/bronzeward#1223, part B). Alternatives: the `author` role
    covers the opened actions, which would give every draft-editing token
    inventory, keys and imports at once; each permission limited to named
    clusters, which contradicts the installation-wide grants of design §13.7
    and cannot name a cluster that does not exist yet; stronger proof of the
    caller, a second authentication system with no recorded need.
53. **A first key and a replacement are two rights, and the first works only for
    a cluster with no key** (§3.4, §10.3.1). Owner decision, 2026-11-27 08:22
    CET, "B". Alternatives: people only; one right for both, where a retry loop
    could drop older versions and one token could change which key Bronzeward
    signs with silently; automation uploads and a person confirms, which still
    needs a person per cluster. Built as API revision 22 (ginsys/bronzeward#1223,
    part C) on the one supply route, which requires the right the stored key calls
    for after reading it (§3.4). Alternative not taken: a route each, which would
    leave the caller to say which of the two its upload is.
54. **An automation renews its own token through the API, with the same rights
    and never more** (§10.2, §10.3.1). Owner decision, 2026-11-27 09:25 CET,
    "B". The alternative is the previous rule, the server-side tool only, under
    which unattended automation needs a person to run the tool each time its
    token expires. The owner's record gives no other option. Built as
    `POST /identity/token-renewals` (API revision 20; lead's decisions,
    2026-11-28, reversible by the owner, ginsys/bronzeward#1224). Alternatives
    not taken: a route under `/tokens/…`, which reads as the issue and revoke
    collection the owner kept out of the API; a fixed 30-day lifetime, which
    would lengthen a token an operator set to 7 days, so the new token lives as
    long as the one it replaces, at most 90 days; an overlap of the old token,
    which would break one valid token at a time, at the price that a lost reply
    strands the automation until the operator runs the tool; a cap on a renewal
    chain's total age, which outliving one token, the stated effect, makes
    pointless. The service-only mark is the reverse of the human-only one. The
    idempotency record keeps a 409 and never the token (§15 item 10).
55. **Standing approval rules, with approved content, may approve adoption and
    a no-reboot apply to a worker** (§10.3.1; design §12.3, §13.9). Owner
    decisions, 2026-11-26 23:34 and 23:36 CET (one rule type that may also
    require approved content) and 2026-11-27 08:44 CET (the send, only with
    approved content). Alternatives: a person approves every plan; a service
    identity may approve, which reverses the 2026-09-25 decision that automation
    is never `warden` (then `approver`); one person approves many plans in one action; for
    sends, rules approve adoption only, or also reverts (rejected because a
    revert overwrites a configuration no reviewer has seen), or whatever a rule
    names (rejected because it reaches operation classes with no recovery
    evidence or that do not exist yet). Cost: a rule
    approves many wrong plans if badly written, and the approval record gains a
    kind that names a rule. **The rules' contract (§10.3.3)** is the owner's
    decision of 29 November 2026, 13:59 CET ("ginsys/bronzeward#1225 A"),
    accepting twelve proposals as written: a rule's fields; an expiry of at most
    30 days with no renewal; revocation by any `warden`, reaching the plans it
    approved that are not committed; nothing approved by a rule from before a
    restore; a stop when the author loses `warden` or the identity is revoked;
    what an approval by rule records; every composed fragment and profile
    revision listed, the import base and the name and addresses aside, shared
    revisions and adoptions included; no rule for a drift adoption or a first
    configuration from maintenance mode; no per-cluster limits or address ranges
    in this build. Points the proposals leave open were taken by the lead on 29
    November 2026, reversible by the owner:
    - every rule is worker-only, adoption included (alternative: a rule approves
      a control plane's adoption, which this section's earlier wording allowed to
      be read);
    - an apply fits only on the `Applied` release's import base (alternative: any
      import base of the machine, a file an author provided included);
    - an apply that composes the import base alone waits for a person;
    - an expired rule revokes its uncommitted plans (alternative: they stay
      valid to their own expiry);
    - a rule's revocation, expiry and lost role do not reach a committed
      operation, and the author's identity revocation does (alternative: a
      rule's revocation stops retries, beyond the proposals);
    - matching at plan creation (alternatives: a route of its own, a controller
      loop, or a check at commitment with no approval record);
    - the approval in the one approval table with no act (alternatives: a
      separate table, an act under the author, a server principal).

    **A lost role** is the owner's decision of 29 November 2026, 15:46 CET ("A"
    on ginsys/bronzeward#1225). The proposals say a rule stops at once when its
    author loses `warden`; the server cannot see a role removed at the identity
    provider (§10.4). So a rule stops when the server sees the loss, the
    identity revoked or denied or the author's next request without the role, and
    until then keeps approving, at most to its expiry or a revocation (§10.3.3).
    Alternatives not chosen: a rule approves only while its author showed the
    role in the last 24 hours, which stalls a rule when its author is away; or
    only an identity revocation or a revocation by hand stops a rule.

56. **What the rule record's build settled** (§10.3.3; the lead's choices of 29
    November 2026, reversible by the owner):
    - the rule resource carries its recorded end (alternative: the state alone,
      which would leave a lost role, with no act, unexplained);
    - the lost role reads for an active rule without a lock and takes its locks
      only where one exists (alternatives: the locking transaction on every
      request of a human without `warden`, which serializes such a person's
      requests behind their own writes; the cost of the chosen one is a rule
      committing after the read, which stands until the next such request);
    - a lost role that cannot be recorded refuses the request `503`
      (alternative: serve it and leave the rule active);
    - a recovery start refuses writing a rule, as an approval, and serves a
      revocation (alternative: both served);
    - a revision or machine named twice is `422` (alternative: kept once);
    - the lost role locks the author's principal `FOR NO KEY UPDATE`, where
      this section first said `FOR UPDATE`, which deadlocks with the author's
      own act and a revocation (alternative: every act-writing transaction takes
      the principal `FOR KEY SHARE` before the act-order lock).

57. **What the matching's build settled** (§10.3.3; the lead's choices of 29
    November 2026, reversible by the owner):
    - a plan creation may skip standing rules (`skipStandingRules`), and the
      three clients whose plans await the person's own approval do: the web apply
      page and `bronzewardctl apply`, which show them before they ask, and the
      web "Adopt these machines" button, whose one press approves them as the
      person (the owner's decision of 21 November 2026, operator experience §5.6)
      (alternative: match every creation, which approves from a press the person
      reads as a preview, or as their own approval);
    - no read answers the reason a plan reads `revoked`; it is stored and named
      by a commitment's refusal (alternative: a member of the plan resource);
    - one approval record holds either a person's approver, role and act or a
      rule and its author, the principal an approval depends on being one stored
      column (alternative: each reader choosing between two);
    - a commitment's refusal of a machine that is not a worker is comparison 1,
      an adoption record's requirement 4.2;
    - a revocation of an approval and a cancellation take no lock on the rule for
      their reading (§10.3.3).

58. **Stored grants are immutable records with at most one end, and a
    request's roles take them together with the mapped groups** (§10.6; built
    in part; the owner decided that Bronzeward stores grants and keeps the
    mapping). All of this is *derived*, and taking both sources together is a
    proposal for the owner to correct:
    - a grant is never edited or deleted (alternative: one mutable row per
      subject and role, which loses what was held before);
    - a grant outlasts a recovery-mode entry, as the restored database holds
      it (the owner's decision of 27 December 2026, §10.6; this choice first
      ended every grant at the entry, so that a restore revived no removed
      authority);
    - every revocation locks the subject's principal, the lock the actor
      re-reads already take (alternative: lock grant rows, a second mechanism
      with a new place in the lock order);
    - there is no guard on the last `admin` grant (alternative: refuse that
      revocation, which a mapping or the tool makes needless and a restore
      passes by).

    Revoking a `warden` or `admin` grant ending the subject's rules is the
    lead's decision there, and that a subcommand of the server binary grants
    `admin` is the owner's (30 November 2026, 11:18 CET).
59. **A handed-out certificate has a deployment maximum of its own** (§3.4;
    built for the talosconfig at API revision 40, the kubeconfig at 42), so the
    maximum for use certificates is not raised to allow a year (alternative: one
    setting). A request above it is refused and never shortened (alternative:
    sign the maximum instead, which gives the person a file that lapses before
    they expect). With no setting the maximum is 24 hours, the lead's decision
    there. The lead's decisions of 19 December 2026 at the build, each
    reversible by the owner: nothing is signed past the CA certificate's
    `NotAfter` (alternative: sign it, a file the node refuses early); with no
    control plane known the file has no endpoint (alternative: refuse, or the
    cluster's Kubernetes address); and a handout is accepted in recovery mode
    and under a freeze (alternative: refuse, when an operator may need the
    access most).

60. **Under the role ladder an act records the lowest role that admits it**
    (§10.3.4; the lead's decision, 30 November 2026, 11:23 CET, reversible by
    the owner). Choice §17.20 stays as it is, and the act's principal still
    says who acted. The cost: the role field no longer tells an `admin` from a
    `warden` on an approval, its revocation or a cancellation, and a freeze or
    a token renewal records the lowest role whatever is granted. Alternative:
    record the highest role the credential is granted.

61. **The server expands granted roles to effective roles and answers them**
    (§10.3.4; the recorder's choice, 30 November 2026, reversible by the
    owner): `GET /identity` lists every role a credential holds through the
    ladder, a route lists every role that qualifies, and a token keeps the
    granted list. Alternative: answer the granted roles and each route's lowest
    role, and let each client work out the ladder.

62. **The old role names are refused in the deployment configuration, with no
    alias** (§10.3.4; the lead's decision, 30 November 2026, 11:23 CET,
    reversible by the owner). The refusal loosens nothing, and it was made when
    there was no release: no released build accepted the old names. Reading
    `recovery-admin` as `admin` would give that group
    approval without anyone editing anything.
    Alternatives: read both names for a period; rename silently.

63. **For a person, reading whether a cluster's key is held needs `warden`**,
    as supplying it does (§10.3.4; the lead's decision, 30 November 2026,
    11:23 CET, reversible by the owner). The design names the supply and the
    replacement and not this read, which a caller makes for the supply (§3.3
    "Presence"). It only refuses more. Alternative: the read stays `author`'s.

64. **The two import base reads stay at `author`, human only** (§10.3.4; the
    lead's decision, 30 November 2026, 11:23 CET, reversible by the owner).
    They are reads and not an import, so the design's move of the import to
    `warden` does not reach them. A `publisher` reading them follows from the
    owner's inclusion ("publisher also has author rights", design §13.7). This
    splits two sets of readers that choice §17.41 gives as the same: the review
    goes to `warden` with the import, and the stored document of an import read
    from a node stays readable by any `author`. The split is accepted, because
    the owner decided that the author role may read a node's configuration
    (§17.41). The cost: that text can still hold a value nobody has marked
    (§9.2). A mitigation (§3.2.1, choice §17.67): a
    `warden` may hide a stored copy in which a secret value was found, after
    which an `author` no longer reads it (owner decision, 30 November 2026,
    09:03 CET,
    [ginsys/bronzeward#1084](https://github.com/ginsys/bronzeward/issues/1084#issuecomment-7272464844)).
    Alternative: raise both to `warden`.

65. **Names that say who did something keep their words** (§10.3.4; the
    recorder's choice, 30 November 2026, reversible by the owner): the
    approval's `approver` member, the plan's `approvalPolicy` `one-approver`
    and its stored value. A person who approves is still the approver.
    Alternative: rename them after the role.

66. **The ladder changes `v1` in place, at API revision 25** (§9.1, §10.3.4;
    the lead's decision, 30 November 2026, 11:23 CET, reversible by the
    owner). It removes the role values `approver` and `recovery-admin` and
    raises route floors, which §9.1's deprecation policy (choice §17.14) does
    not allow within a version. That policy binds from the first release, in
    the sense of §11 rule 6. Three reasons: the schema still changes in place
    until the first published release, which comes no later (§11 rule 6); the
    server and both clients are built from one tree, and each client's minimum
    becomes 25; and the owner said, on 30 November 2026 at 11:20 CET,
    answering a question about clusters keyed before another change,
    "bronzeward is not used yet in any production context, so this question is
    irrelevant"
    ([comment](https://github.com/ginsys/bronzeward/issues/1312#issuecomment-7275465274)).
    Alternatives: a new prefix, `/api/v2`; keep the old words on the wire and
    rename them in the clients only.

67. **A hidden copy of an import is withheld where it is read and where reviews
    and plan diffs are derived from it** (§3.2.1; the
    owner's decision of 30 November 2026 that a `warden` hides the old copy,
    choice §17.41's last paragraph). The lead's decisions, 30 November 2026,
    13:02 CET, not the owner's, and the owner may reverse them:
    - the hide covers the release machine review and the plan diff, a replayed
      plan creation included, for releases compiled from the hidden base,
      because those can show a value nobody marked to every role; it only
      tightens, and goes past the owner's words "that copy" (alternative: the
      stored document alone, with the clients saying where the value still
      shows);
    - "only a `warden` or an `admin` reads that copy" is a limit: the hide adds
      a refusal and grants no read, and choice §17.41's rule for a file import
      stands (alternative: every `warden` reads every hidden copy);
    - a later import of the machine without the path marked stores a copy that
      is not hidden, which is a stated limit with choice §17.41 unchanged
      (alternative: hiding later copies too, which needs the server to know
      which hold the value).

    This contract's own: one act hides one revision (alternative: every
    revision of the machine, which would hide the clean copy of a marked
    re-import too); both checks follow the base a release machine records
    (alternative: a list of releases made at the hide, which misses every later
    one); no route removes a hide; the route is human only, and the reason is
    served to permitted readers alone.

68. **A change that builds a part of stored grants updates what the contract
    says about that part, and the commands and page for grants are named
    here** (§10.6; built in part; the lead's decision, 30 November 2026,
    reversible by the owner, as are §17.69 to §17.72 except where they name the
    owner). Alternative: one change updates everything at the end, which leaves
    the contract wrong in between.

69. **A scoped role is checked on the resource's cluster before the idempotency
    lookup, and an act records the lowest role that admits it there** (§10.6;
    built for every route above `viewer`, not yet for reads). Alternatives: check inside each transaction, which a
    replay skips; answer `404` for another cluster's resource; record the
    highest role held.

70. **A person with roles on some clusters reads those clusters** (§10.6;
    decided, not built). Lists leave the rest out, and the audit, recovery,
    dependency and grant reads need `viewer` installation-wide. The owner
    decided on 30 November 2026, 22:16 CET, that a role on any one cluster reads
    the server information, the names behind identifiers and the shared
    library. Clients confirm the epoch with `GET /identity`, not `GET /recovery`.
    Alternatives: reads that ignore the scope; grant reads for any role; naming
    other clusters without detail; `GET /recovery` for a role on any cluster,
    which would show it other clusters' recovery records.

71. **Creating a cluster and discovery need `warden` installation-wide** (§10.6;
    built). Alternative: `warden` on any cluster.

72. **A library entry needs `author`, and the publication of a draft that holds
    one needs `publisher`, installation-wide** (§3.1.1, §10.6; built).
    Alternatives: any `author` in any draft, as before it was built; `publisher` on
    the draft's cluster for the publication.

73. **A shared fragment or profile is written and published on its own, as a
    version, before any cluster takes it** (§3.1.1; decided, not built).
    Owner decision, 1 December 2026, 13:21 CET: "A", to the question whether a
    shared setting may be written and published on its own, before any cluster
    takes it ([change-model report](../design/research/20261201-change-workflow-models.md),
    question Q1; ginsys/bronzeward#1358). It reverses one part of choice 28: the
    alternative rejected there, a library change in a draft of its own, is
    chosen for the writing step alone, which needs no cluster. The rest of choice
    28 stays: each cluster takes a version through an entry in its own draft and
    reviews it in its own plan. No approval is added or covers more, and no role
    is added. Accepted with it, as the question stated: a version that no
    cluster can build can be published, and that is learned when the first
    cluster that takes it is refused. Saving already checks that each document
    loads with Talos and that a shared revision holds no secret reference; how a
    version combines with a machine is checked only at the first publication
    that composes it for a covered machine.
    Alternative: a shared change written only inside one cluster's draft, as
    built. The routes, the storage, the version numbers and the checks made when
    a version is published are not designed here. This contract still describes
    what the server does: a library head is created and advanced by a
    publication of a cluster's draft (§3.1.1), and a fragment's also by a save
    (§3.1.3).

74. **A shared version's page shows where each cluster stands, and no change
    across clusters is stored** (§3.1.1; decided, not built). Owner decision,
    1 December 2026, 13:25 CET: "A", to the question how to see which clusters
    have a new version of a shared setting
    ([change-model report](../design/research/20261201-change-workflow-models.md),
    question Q2 and option 3a; ginsys/bronzeward#1358). As the chosen option
    was put: one page per version shows, for each cluster, behind, a change
    open, refused with its reason, released, or applied on so many of its
    machines; a person takes the version in one cluster at a time; no new
    stored record. No button publishes in every cluster: each cluster still
    publishes and approves on its own, as the question stated. Accepted with
    it: the page cannot group separate edits made in several clusters.
    Alternatives: a named change across clusters that holds each cluster's
    change (the report's option 3b, not chosen now), and only the list of the
    clusters that are behind, as built. The page, and the reads it needs, are
    not designed here. This contract still describes what the server does.

75. **The equivalence check opens no key, and whoever may read the texts it
    compares may use it** (§3.2.3; compilation §6.2; built in the server and both
    clients; ginsys/bronzeward#918). Owner decisions, 1 December 2026: at 14:41 CET, "A"
    to whether to switch to a check that never opens a key; at 15:00 CET, "A" to
    who may use that check, namely anyone who can read every compared text, with
    the check free to be built now. The owner took the second with its risk
    named: `same` is about the texts, not about what the machine receives, and
    someone may trust it for more. Choice §17.50 found nobody entitled to a
    verdict computed from secrets; this verdict is computed from none.
    **What came first, on the same day.** The owner answered at 12:10 CET that
    only a `warden` of the cluster gets the answer, for a check that compared
    resolved values and kept one rule: every value the verdict depends on is on
    the node today or the caller may already read it. Reviews found four ways its
    answer could still depend on a value that rule excluded: a replaced secret was
    resolved; a key stored in another spelling than the node holds passed as held;
    a mark could show something about a secret never applied; and while an apply
    was running or its outcome was unknown the node could hold a newer value than
    the one the check would use. The first two were repaired, the second after the
    owner chose at 13:17 CET to repair rather than switch. At 14:41 CET the owner
    switched. The warden limit and a wait for the talosconfig handout
    ([ginsys/bronzeward#1312](https://github.com/ginsys/bronzeward/issues/1312))
    went with their reason. Not chosen by the owner: repairing the comparison of
    values again; no check, which leaves the assisted proposal
    ([ginsys/bronzeward#919](https://github.com/ginsys/bronzeward/issues/919))
    unstartable; at 15:00 CET, wardens only, and keeping both limits.
    The rest is the lead's and this contract's, reversible by the owner. A
    published release is compared rather than a draft, because both sides are
    then fixed and publication changes no machine. The verdict gates nothing and
    is stored nowhere. No act records the asking, since the request changes
    nothing and opens no secret. It decides only where composition never touches a
    key, and answers `cannot-decide` otherwise (compilation §6.2, choice §16.42
    there). Until 26 December 2026 it also did where another machinery had
    composed a release (choice §16.55 there). The first rules refused the shapes
    of a reference that
    a stand-in was known to get wrong; reading found, the same day, two ways they
    answered `same` wrongly, the second in the review of the text, and the lead
    replaced them with the one structural rule and reported it to the owner. Its
    soundness is argued and not proven. Not chosen: no check, with the thinner
    base compared in the ordinary diff, which is where this goes if that argument
    fails; calling two different keys different configurations, when their values
    were not read; a verdict stored on the release or the plan, which would be
    read as a statement about the machine.

76. **A thinner import base is derived on the server from paths to remove, by a
    `warden`, after the import** (§3.2.2; server built at API revision 37;
    ginsys/bronzeward#918; the lead's decisions of 1 December 2026, reversible
    by the owner). Not chosen: a split at ingestion, which cannot serve a
    machine already imported; the author sending the thinner document, which
    stores what the author typed and lets a refusal confirm a guessed value;
    letting a reference leave the base, which loses its override protection
    (compilation §6 step 7); copying the parent's baseline digests, which would
    let a read say that an apply changes only the form of what the node holds.
    The check does not gate this write: removal only, with every reference kept,
    does.

77. **A cluster's configuration is read by place, and a caller who may not read a
    machine's own text gets an answer made without its values** (§3.1.2;
    ginsys/bronzeward#1730; built). It replaces the preview of a
    draft (ginsys/bronzeward#336), which was never built. Decided by the campaign
    lead on 28 December 2026 under the
    [way of working](../design/way-of-working.md) that the owner accepted; the
    owner may reverse it. Alternatives: refuse such a caller whole, as the preview
    did, which leaves a `viewer` nothing, while the accepted design lets a
    `viewer` see which settings stand in an own text; compose, then blank the
    values, where the winner, the reason and which sides are equal would each test
    a guess about a value; show every key of the own text, which would show one
    that the release review replaces because it equals a secret; one answer for
    all machines, which took 1.4 to 1.8 s for 100. Cost: such a caller is not
    told which side wins where the own text and a fragment give one setting, and
    a place does not name the machines that cannot be read. That no secret is
    opened is compilation choice §16.43.
78. **A draft write that takes a base names the revision its author read**
    (§3.1, [ginsys/bronzeward#1366](https://github.com/ginsys/bronzeward/issues/1366)).
    `baseRevision` is the immutable revision's identifier; absent says the author
    read none, so a client that sends nothing is refused where it would write
    over a published head. Refused when written, `409 conflict` `stale-base`,
    not `412`, which is the draft's ETag, and the answer gives no revision
    identifier a client could send back unread. Alternatives: accept the save and
    record the counter of the revision read as the base, which needs a lookup
    from a revision to the head counter it had and reports the loss only at
    publication; take the counter in the request, which §4.1 refuses (choice
    §17.35); take the head as of the draft's creation, wrong for text read before
    or after it; let a client resolve the head's revision when it writes, which
    is the same loss; keep accepting a write with no `baseRevision`, which leaves
    the loss to every script and earlier client. The server cannot check that
    anyone read what the client names.
79. **An assisted proposal shows the check's verdict before a person accepts,
    reads stored texts only where the caller may, and is accepted in one
    request** (§3.2.4; compilation §6.3 and choice §16.44;
    [ginsys/bronzeward#919](https://github.com/ginsys/bronzeward/issues/919);
    built on the server since API revision 39, as to the clients specified, not
    built). **Points (a) to (d) were decided by the campaign lead on
    2026-12-02, and (e) when the server was built; the owner may reverse
    them.** The owner's order (ginsys/bronzeward#861:
    the check, then an assisted proposal, no automatic split) is kept, and the
    check's route and text (§3.2.3, choice §17.75) are unchanged. (a) **The
    verdict is projected, before accepting.** The check compares a published
    release, and a proposal is not one; the lead read the owner's decision as
    asking for the check's answer before a person accepts, and made it the same
    comparison run on the proposed result, labelled projected, stored nowhere,
    gating nothing. The verdict of record is the check's, after publication.
    Not chosen: a verdict only after publication, which a person learns after a
    release that cannot be withdrawn and which leaves the owner's minimum, that an
    accepted proposal passes the check on every covered machine, untrue when it
    is accepted; a check that reads a draft, which reverses choice §17.75.
    (b) **Accepting is one request** that derives every entry on the server and
    refuses a draft that already holds any entry, because an entry it holds
    changes what is published beyond the proposal. Not
    chosen: a client that replays the ordinary writes, which sends it every
    removal path and lets a second acceptance replace the first one's removals in
    a machine's one import base slot (§3.2.2). (c) **One cluster, fragments only,
    no new size limit.** A library fragment reaches another cluster only through
    its own adoption (§3.1.1); a profile adds a name and a pin to what an
    assignment already selects by layer; a fragment is as large as an ordinary
    entry (1 MiB, client contracts §8.1). Not chosen: a proposal across clusters
    or of profiles. (d) **Moved text becomes readable by every role, and that is
    stated, not hidden.** A fragment is read by every role by the owner's
    decision of ginsys/bronzeward#974 (§9.1); a person who may accept could already
    read the same roots and write the same fragment by hand, so no role gains a
    read of a base's text. A field the machinery marks secret never moves; a
    secret in a field it does not mark can (compilation §8.4), and the accepter
    sees the whole text first. The lead reports this point to the owner. Not
    chosen: moving nothing that is not proven public, which proposes nothing;
    showing the text only after accepting, which cannot be reviewed. (e) **What
    the verdict is made for is exactly what accepting writes.** Two things follow.
    A machine that both the proposal for all and its role's would cover is
    projected with each alone and with both in place, and only the pair decides
    the role's proposal: a machine whose pair is not `same` is left out of the
    role's proposal alone, naming the other (`with`), and accepting both rebuilds
    that combination. Not chosen: judging each proposal alone, which offers a
    pair that is not `same` as two `same` answers; and leaving the machine out of
    both, which loses the proposal for all that was `same`. And the proposal's
    fragment is written, and projected, **first among the assignment's own
    fragments of its layer**, after the pins of the profiles in that layer. Not
    chosen: last, which lets the shared value override the machine's own and
    leaves out every machine that overrides a shared setting in that layer; and
    before the profiles' pins, which changes what a pin wins. A pin in the same
    layer or a fragment of an earlier layer that writes a moved leaf leaves the
    machine out, which is the safe answer. The proposals are derived on the
    server from stored roots, whose thinning has no cap on paths, where the
    thinning route keeps its 256 (§3.2.2): no request chooses the paths.

    The same rule holds for the cluster's adoption (§3.1.1), where the base is
    the adoption's counter and the write names the library revision that
    adoption held when read, as `adoptedRevision`: an adoption entry, an adoption
    removal, a detachment and a library edit's `adoptionBase`. **A revision, not
    the counter, is named, and the comparison is on the revision.** An adoption
    that moved to another revision and came back before the write is the state
    its author read: nothing a person saw was replaced, and the write records
    the counter the row has now, from the one read that compared it. A counter
    would refuse it, and say "changed" about a change no one can see in what the
    adoption holds. Alternatives: name the adoption's counter, which §4.1
    refuses (choice §17.35, as above); name the adoption row's ETag, which no
    read gives a client; accept the write and compare at publication alone, which
    is the loss this choice exists to stop, since the recorded base is already the
    newer one. A row with no revision, never adopted or removed, reads the same
    as no row: the author read the cluster following none.
80. **A cluster and its records are deleted together, in one transaction, by an
    `admin`** (§3.6; ginsys/bronzeward#1365, ginsys/bronzeward#1418). Two points
    are the owner's: that removal means deletion (1 December 2026), and that
    Bronzeward removes nothing in the provider and lists what is left (13
    December 2026). The rest is this contract's own, under the campaign lead's
    mandate, and the owner may reverse it. The alternatives for each point are
    in §3.6: what says the cluster existed, what refuses the deletion, the role,
    the confirmation, the single transaction, a restore and the provider.

81. **The secrets set is one secret at its own path, written by the signer with
    every first key** (§3.3, §3.4; ginsys/bronzeward#1483). That Bronzeward
    keeps each cluster's whole set is the owner's decision (30 November 2026,
    §3.4). The rest is this contract's own, under the campaign lead's mandate,
    and the owner may reverse it. Its parts: a path under `access/` that only the
    signer's policy grants; one string per member; the encryption document kept
    whole, so that no key is lost; missing parts named, never a refusal; the set
    written before the CA key; a different cluster ID in the document refused by
    the existing rule; no route and no method that returns a stored set.
    Alternatives: one bundle text at the CA key's path, which the compiler
    reads, so every publication would read the whole set; a member per part at
    the CA key's path, which has the same reach; the set as Bronzeward
    references in the database, which puts a secret's metadata where nothing
    uses it; a first key that refuses a document without the whole set, which
    refuses a worker-free talosconfig's or a short bundle's supply that keys a
    cluster today.

82. **A handed-out kubeconfig is a `system:masters` certificate under the act's
    name** (§3.4; ginsys/bronzeward#1486; the lead's decisions of 19 December
    2026, reversible by the owner). The group is the one Talos gives its own
    admin kubeconfig: it works when the cluster's role bindings are broken or
    gone, and no Kubernetes setting limits it. Alternative: a named group with a
    role binding in the cluster, which Bronzeward would have to place and keep
    in every cluster. The user name is `bronzeward:` and the act id;
    alternative: a name made from the person's identity, which can pass the 64
    characters of a common name, does not tell two handouts apart and writes
    personal data into the cluster. The server is the cluster record's
    `endpoint`; alternatives: an imported document's, one per machine and only
    after an import, or a fresh discovery's, which needs a reachable node. The
    record is a table of its own; alternative: a kind column on the
    talosconfig's, with two looser checks.
83. **A person's approval does not send; a `warden` starts the apply** (§8.1,
    T5j; ginsys/bronzeward#1487). That approving does not by itself run a plan
    is the owner's decision (30 November 2026, design §12.7). The rest is this
    contract's own, under the campaign lead's mandate, and the owner may reverse
    it. Its parts: the start is its own route and act; it names one approval, so
    a new epoch's approval is started again; a standing rule's approval needs
    none, and neither does an adoption, which sends nothing; a frozen machine may
    be started and stays held by the freeze; there is no withdrawal, since a
    revocation or a cancellation already stops the plan; and revoking the
    starter's identity does not stop a plan already started, because the
    approval, not the start, is what authorizes the send, and its approver's
    revocation stops it. Rejected: refusing a started plan whose starter was
    revoked, which makes the start a second authorization that every commitment
    and attempt would have to read and lock; a flag on the approval request,
    which keeps one act for two decisions; and a plan state `started`, which
    every reader of the state would have to learn.
84. **One act approves several plans, all or none** (§8.1, T5k;
    ginsys/bronzeward#1509). The owner decided that one act names the exact plans
    shown and records one approval per plan (design §12.7, 30 November 2026,
    09:28 CET). The rest is this contract's own, under the campaign lead's
    mandate, and the owner may reverse it. A new route, `POST /approvals`, and
    not a list on the plan's route: the set has no plan to name in its path. The
    approval's `act` stops being unique, which is the only schema change;
    alternative: a table that links an act to its approvals, which would repeat
    what the foreign key says. One transaction, so an act that fails writes
    nothing; alternative: the clients send one request per plan, which cannot
    tie the approvals together for the audit trail and leaves a half-done
    press after a lost answer. All or none, because the person confirmed the
    whole list; alternative: approve the rest, which records approvals nobody
    confirmed as a set and still needs a second press. The plan's identifier is
    what was shown, since a plan row is immutable; alternative: a revision in
    the request, which every refusal the state test makes already covers. The
    role is judged on each plan's cluster in the transaction, after the grants
    are read again, and the check before it admits a `warden` of any cluster.
    The machines are locked in id order, as in T5c, T6 and the recovery
    accounting (rule 5). The starts stay one act per plan (T5j); alternative: a
    batched start, a second set route for a smaller gain. The server does not
    refuse a plan whose diff is withheld from the person at the time of the act,
    as the single route does not; the clients list such a plan unticked with the
    reason.
85. **A start may carry a window; to change one, revoke the old plan first**
    (§8.1, T5j; ginsys/bronzeward#1514). The window is stored with the start and
    never changed, so the immutable start stays one record. Its parts: both
    ends or neither (a database check, and `400 invalid-request`); an end in the
    past or after the plan's expiry is `409 conflict`, so a window never outlives
    the plan and no second expiry exists; the start judges its ends at its own
    clock, read after the act-order lock, and the commitment judges the window
    at its own, read after its locks (rule 4); a window that closed before the
    commitment sends nothing and records nothing, and the plan stays
    `approved`; the window bounds the commitment as the expiry does, and the
    operation's attempt and send are not re-judged against it (alternative:
    a refusal at the attempt, which would leave a committed operation holding
    its scope with no outcome). Rejected: changing the
    window of a started plan, which would revoke an approval's start after the
    fact (revoking the approval and approving again is impossible, since a
    revoked plan is final, §8.1); a window on a standing rule, which the issue
    excludes; a recurring window; and a wake at `from`, since the heartbeat
    already passes the loop within seconds. A standing rule's window and a
    recurring one are taken up for rules only by choice §17.86; a start's
    window stays one interval.
86. **A standing rule may carry a daily window** (§10.3.3 "A rule's window",
    T4; ginsys/bronzeward#1528). The owner decided on 30 November 2026, 09:23
    CET, that a rule's approval means "apply now" and that rules gain apply
    windows later; this is that later change, and the lead chose its shape from
    the owner's own words, that an apply "might be approved to auto roll out in a
    time window". A rule lives up to 30 days and approves many plans, so a window
    that repeats every day, a time of day in a named zone, rolls out each night's
    plans unattended; a rule that rolls out one night is a rule that expires
    within a day. The window is stored with the rule and never changed (a rule
    is revoked and written again, so the immutable record stays one record), is
    judged by one database function on the wall clock of its zone, and bounds
    the commitment as a start's window does: nothing is sent or recorded outside
    it, and a plan whose next opening is past its own or its rule's expiry reads
    `closed` and is never sent. Rejected: one fixed interval of two instants,
    which fits a start but leaves every other day of a 30-day rule idle and sends
    no plan made after it closes; a window per cluster outside the rules; a
    change act for a written rule; a second expiry or a longer plan expiry; and a
    window on an `adopt` rule, which sends nothing. The time zone is the
    database's own name list, exactly spelt, so that a name reads one way
    everywhere; a clock change is the database's conversion, pinned by tests.

87. **A release equal in content to the `Applied` one, differing only in bytes,
    does not leave the machine pending** (§9.3, API revision 49; built on the
    server; compilation
    §6 step 8 and its choice §16.47;
    [ginsys/bronzeward#1557](https://github.com/ginsys/bronzeward/issues/1557),
    from the report of
    [ginsys/bronzeward#1538](https://github.com/ginsys/bronzeward/issues/1538)).
    The lead's decisions of 21 December 2026, reversible by the owner. Talos
    machinery v1.15 needs `go.yaml.in/yaml/v4` v4.0.0, which writes `auto: "off"`
    where the pinned release candidate wrote `auto: 'off'`. A release stores the
    digest of its bytes, so every `Applied` machine whose configuration holds
    such a scalar would read pending convergence under a release made after the
    bump, with a plan whose whole diff is a line of quoting, and each would need a
    plan and an approval to send what the node already holds. **Digests stay
    byte-based**: `Applied`, drift, `expected_digest` and every read-back mean
    what they meant. Publication records, per machine, in a new nullable column
    `release_machine.content_equal_applied` (32 bytes), the `Applied` digest the
    release was found equal to in content (compilation choice §16.47), or `NULL`:
    the verdict was not made or came out false. The machine read then follows
    one rule: where the `Desired` release's artifact differs from the
    `Applied` digest and the column equals that digest now,
    `pendingConvergence` is `false` and `contentEqual` is `true`.
    **Why not pending, where choice §17.48 kept the machine pending.** There the
    node holds the adopted bytes and the first apply sends different text (the
    comments go), so the person approves a real, if harmless, change. Here the
    node holds the `Applied` release's own content and the apply would send
    nothing the node lacks, so a plan and an approval for each machine would
    ask a person to confirm no change, for every machine at once. **What
    follows.** `Applied` stays the release it was and moves only when an apply
    moves it. `Desired` stays the new release. A plan for it can still be
    created and approved by anyone who wants the node to hold the new bytes; its
    diff from the `Applied` release is built as before from the two redacted
    configurations and may show the quoting line, which a separate change to
    the pairing of redacted text may hide (not decided here). An open drift is
    read as before: the node holds other bytes than `Applied`, the machine reads
    changed on the machine whatever `pendingConvergence` says, and a revert plan
    is the same plan. If `Applied`
    moves, the stored digest no longer matches and the machine reads pending
    from the digests again, so a release equal in content to a release that is
    no longer applied is never counted equal to its successor. A release
    published before the column reads `NULL`. **What it decides.** Equal only
    when both releases hold a redacted configuration, name the same import base
    revision, the same assignment revision and the same revision of each source
    that assignment revision selects (the profile revisions it lists, which fix
    the fragment revisions they pin, and the fragments it lists by name and
    layer), recorded the same hostname decision (its source and the name
    compilation filled), and the two redacted configurations hold the same
    documents, keys and values (compilation §6 step 8). It opens no key and decrypts nothing.
    Tokens name each reference and its pinned version; the machine's own inputs
    being the same is what makes the leaves a schema or value token covers the
    same. A machinery bump that also changes generated content reads false,
    because the new value or token is in the redacted configuration. A release
    that changes a source reads false only for the machines whose assignment
    selects it: a fragment changed for one machine leaves every other machine
    not pending. A source of the release that no assignment selects, and a head
    another machine reads, does not enter a machine's verdict. The per-machine
    inputs are read from what is stored: the assignment revision's profile and
    fragment selections (`assignment_revision_profile`,
    `assignment_revision_fragment`), the profile revision's pins
    (`profile_revision_fragment`) and each release's source rows, which hold
    exactly the sources its compilation used (§6.2).
    A machine with no `Applied` release, and one whose `Applied` is an adoption
    (its digest is the import base's, which choice §17.48 covers), record
    nothing here. **A person who wants the new bytes on the node** creates the
    plan as before. **Not chosen:** the machine stays pending and a flag says
    so, as choice §17.48 does, which keeps every plan and approval the change was
    meant to remove; the renderer identity includes the encoder, which made the
    equivalence check of that day answer `renderer` for a pair that is the same
    and gives every existing release no record; a digest over parsed content in
    place of the bytes, which changes the contract of publication, execution
    and recovery; holding the module on v4.0.0-rc.6, which holds only while
    machinery stays on v1.14; a comparison of the plaintexts, which needs the
    `Applied` artifact decrypted at publication, an identity change the owner's
    decision of 2 October 2026 keeps with the executor; a content digest stored
    with each release, which no release published before it has; the
    redacted comparison without the sources clause, which cannot tell two
    schema-redacted leaves apart; and the sources clause over every source of
    the cluster, which reads every machine pending as soon as the first release
    after a bump changes any one fragment. A client may say that the new release differs
    in encoding only, in its own words (operator experience §2.4).
88. **The identity to revoke is chosen from a list only an `admin` reads**
    (§9.2, API revision 50;
    [ginsys/bronzeward#1397](https://github.com/ginsys/bronzeward/issues/1397)).
    The web client shows no identifier, so a revocation by identity needs a read
    that lists identities. It is for an `admin` who is a person: only an `admin`
    records a revocation, and the list names identities that no act or body
    names yet. It carries `revoked` (choice §17.40 leaves it out of
    `GET /principals`, where a display needs none); it does not say whether
    `deniedSubjects` lists the identity, which the revocation's answer states.
    Alternatives: `GET /principals` without `id` as a list, one route with two
    rights and two shapes; a search by name, which needs the server to define
    matching, for the operators and automations of one installation; a name
    typed by the person and resolved at the revocation, which shows no exact
    target before the press.
89. **A published split counts for later publications, applied or not**
    (§3.2, §3.2.2, API revision 52;
    [ginsys/bronzeward#1687](https://github.com/ginsys/bronzeward/issues/1687)).
    The split and its fragments are published together and the fragments count
    at once, so the import base must too. It is read from the `Desired` release,
    only where its import base is a thinned revision of the `Applied` one, under
    the lock that already orders publications, applies and adoptions, and the
    snapshot and T3 read it with one text. Alternatives: the `Desired` release's
    import base whatever it is, which takes an import nobody adopted; an
    import-base head, choice 5's reason; refusing a publication until the split
    is applied, which makes an apply the price of any other change; carrying the
    entry into each new draft, which a draft made before the split would lack.
    Where the split no longer counts and its fragments are still selected, the
    compiler refuses the list that would appear twice (compilation §16.56).
    An undo, a thinning of no path, was built and left out: a draft holds it
    apart from the fragments it takes back, so an apply or another split in
    between published a release without a moved setting, or with a list twice.

## 18. Traceability

| Clause | Design | Evidence |
| --- | --- | --- |
| §1 scope, interfaces | §7.2, §11, §13.7 | [FR §10](../design/research/20260925-feasibility-evidence-review.md#10-recommendations) (Persistence) |
| §2 identifiers | §4.4, §7.7 | [DB §4.7](../design/research/20260924-database-semantics.md#47-s7-restored-state) row 027; [DB §9](../design/research/20260924-database-semantics.md#9-hand-off) |
| §3 entities, immutability | §4.4, §6.2, §7.2, §7.8, §11.2 | none: choices §17.3, §17.5, §17.28, §17.31, §17.32, §17.47 |
| §3.1.2 reading a configuration by place | §6.2, §11.1, §13.7 | none: choice §17.77; compilation §6.4 and its choices §16.43 and §16.60 |
| §3.2.1 hiding a stored copy | §11.1, §13.7 | none: choice §17.67 |
| §3.2.2 thinning, §3.2.3 equivalence check | §9.1, §13.7 | thinning: `internal/ingest/thin_test.go`, `internal/migrate/thinning_test.go`, `internal/api/thinning_test.go`; the check: `internal/compile/equivalence_test.go`, `internal/api/equivalence_test.go`; the level: [import analysis and equivalence](../design/research/20261118-import-analysis-and-equivalence.md); the stand-in method: the probe of compilation §6.2, not kept; choices §17.75, §17.76 |
| §3.2.4 proposing shared fragments | §9.1, §13.7 | `internal/propose/propose_test.go`, `internal/ingest/thin_test.go`, `internal/api/proposals_pure_test.go`, `internal/api/proposals_test.go`; the classes and the sizes: [import analysis and equivalence](../design/research/20261118-import-analysis-and-equivalence.md) §5.2, §5.3, §6; the fragment read by every role: choice §17.79 (d) and ginsys/bronzeward#974; choice §17.79 |
| §3.3 Talos access | §7.1, §13.1, §13.2 | `os:admin` needed to read the machine configuration: the fixture's `internal/talos` `TestLiveRoleProbe` (Talos v1.14.5, the same result as on v1.13.6); signing from a control plane configuration or a secrets bundle, a key read through an `os:admin` talosconfig, and a node accepting the signed certificate: [signing locally](../design/research/20261118-local-talos-signing.md) and [the extraction](../design/research/20261118-local-talos-signing-extract.md), Talos v1.14.5 only; revocation, CA rotation and a held connection across a CA replacement not measured; the provider grants on `secret/data/access/talos-ca/*` not measured (choice §17.29); the presence read's answers for a never-written path and a path whose metadata was deleted (HTTP 404, no tombstone) and for a soft-deleted and a destroyed latest version are [RC §4.1](../design/research/20260924-retention-metadata-classification.md#41-openbao) rows 010, 024, 021 and 022 on OpenBao 2.6.1; the access-presence identity's policy (exactly `read` on the metadata path), its refusal of a data read, a list, a delete, a generation read and the Transit calls beside the same request with the grant added, and the classification of its read for a stored, a soft-deleted, an undeleted and a destroyed latest version are measured by `TestLivePresencePolicyExact` and `TestLivePresenceIdentity` against the fixture's OpenBao (choice §17.42); §16 names what they leave unmeasured |
| §4 revisions, ETags | §7.2, §11.1 | [DB §4.1](../design/research/20260924-database-semantics.md#41-s1-stale-revision-rejection) rows 001–003; DB §4.7; bodies and bindings: choice §17.35 |
| §4.2 stale input | §7.4 step 4 | [DB §4.2](../design/research/20260924-database-semantics.md#42-s2-all-or-nothing-publication) rows 010, 011; none for the name check: choice §17.45 |
| §3.5 name and hostname, §9.2 release `hostname` | none | none: choices §17.44, §17.45; compilation §6.1 and its choices §16.36 to §16.38 |
| §3.3 discovery takes a name, §9.2 discovery `kubernetesEndpoint` | §13.1 | none for the name: choice §17.46; the check of a name against the node's certificate is tested against stand-in nodes only (a certificate that lists the name and no address is accepted for the name, and one that lists neither, or only the address, is refused), not on a real node, and the fixture's certificates list addresses only; the fixture's onboarding scenario reads the cluster endpoint through the route with a reader certificate on a real node (Talos v1.14.5), but its cluster endpoint is the control plane's own address, so it does not tell a `KubePrismEndpoints` read from the fallback: that read is not measured on a cluster with a VIP or a load balancer |
| §5 transactions | §7.2, §7.4 | DB §4.2 rows 059, 061; [DB §6.3](../design/research/20260924-database-semantics.md#63-criterion-3-backend-specific-limitations-and-costs); [DB §7](../design/research/20260924-database-semantics.md#7-limits); [DS §7](../design/research/20260925-dispatch-safety.md#7-limits) |
| §5.1 fences, claims | §7.2, §12.5 | [DB §4.4](../design/research/20260924-database-semantics.md#44-s4-ownership-transitions) rows 015–018; [DB §4.5](../design/research/20260924-database-semantics.md#45-s5-queue-claims) rows 019–021; publish job timers: choice §17.34 |
| §6 publication | §7.4, §7.8, §11.2 | DB §4.2 rows 004–011, 058–061; KL §7 item 1; choice §17.33 |
| §6.3 partial publication | §7.4, §7.6, §7.8 | [PC §4](../design/research/20260924-provider-capability-comparison.md#4-the-matrix) row 083; [KL §3.2](../design/research/20260924-key-loss-restoration.md#32-what-each-case-showed) cases G, H; [RC §6.4](../design/research/20260924-retention-metadata-classification.md#64-criterion-4-provider-limits-and-the-alert-policy-the-evidence-supports) |
| §6.4 orphans | §7.4, §7.8, §13.2 | DB §9; KL case G; PC §4 row 065; the orphan-report identity's grants and the report's selection: §16 check, the pinned OpenBao only (choice §17.30) |
| §7 idempotency | §11.1, §12.5 | [DB §4.3](../design/research/20260924-database-semantics.md#43-s3-unique-operation-intent) rows 012, 013; DB row 061; DB §4.6 (advisory lock); [E1 §7](../design/research/20260922-secret-ingress-extraction-before-persistence.md#7-limits), [E1 §4.4](../design/research/20260922-secret-ingress-extraction-before-persistence.md#44-the-forbidden-design-measured) |
| §8 operations | §11.1, §12.5, §15.2 | [DS §4.2](../design/research/20260925-dispatch-safety.md#42-ownership-loss-and-a-second-executor-criterion-2) row 009; DB §4.5 rows 020, 021 |
| §9 API | §11.1, §11.2, §13.7 | none: FR §9 item 5; the review route: choice §17.36, compilation §3.6; plan durations and adopt evidence: choices §17.37, §17.38; a release equal in content to the `Applied` one: choice §17.87, compilation choice §16.47, the [encoder report](../design/research/20261221-encoder-requote-pending-convergence.md) (ginsys/bronzeward#1538); the principals read: choice §17.40; the import base text read: choice §17.41 |
| §10 authentication, authorization | §13.1, §13.3, §13.6, §13.7 | none: FR §9 item 5; [DS §4.1](../design/research/20260925-dispatch-safety.md#41-revocation-around-the-commitment-boundary-criterion-1) row 003 for approval revocation and its lock; self-approval reasons: choice §17.39 |
| §10.3.4 the role ladder | §13.7 | none: the owner's decision on [ginsys/bronzeward#1312](https://github.com/ginsys/bronzeward/issues/1312); choices §17.60 to §17.66 |
| §11 migrations | §7.2, §14.2 | [DB §4.6](../design/research/20260924-database-semantics.md#46-s6-migrations) rows 022–026; [DB §6.2](../design/research/20260924-database-semantics.md#62-criterion-2-intent-ownership-queue-claims-migrations-restored-state) |
| §12 restored state, epoch | §7.7, §7.8, §14.6 | DB §4.7 row 027; DB §9 (inferred); [KL §7](../design/research/20260924-key-loss-restoration.md#7-recommendation) items 2, 5; FR §9 item 4 |
| §16 gaps | §18.1, §18.2 | [FR §9](../design/research/20260925-feasibility-evidence-review.md#9-gaps), FR §10 |
