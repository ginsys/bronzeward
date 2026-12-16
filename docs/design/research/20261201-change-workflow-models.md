# The change workflow: from an edit to the machines, and for several clusters

| | |
|---|---|
| **Date** | 1 December 2026 |
| **Work item** | [Investigate the change workflow](https://github.com/ginsys/bronzeward/issues/1358) |
| **Contracts** | [persistence and API](../../spec/persistence-api.md) §3.1, §3.1.1, §4, §6 and §9; [compilation](../../spec/compilation.md) §6 and §7; [design](../Talos_Configuration_and_Machine_Management_Design.md) §6, §12 and §13 |
| **Decision enabled** | Which model is chosen for how a change is written, shared between clusters and followed. The investigation takes no decision itself; the answers given since, on 1 December 2026, are marked in sections 6 and 7. The owner's two are recorded as [persistence and API choices §17.73 and §17.74](../../spec/persistence-api.md#17-choices-for-owner-review), decided and not built. Nothing is built. |

## 1. Question, method and limits

In a test of the web console on 1 December 2026 the owner asked, among other things
([the work item](https://github.com/ginsys/bronzeward/issues/1358)):

- whether a draft and the release it becomes are "a single type of object that should just have a version?",
  and "how does somethign evolve from draft to release?";
- "why are they bnound to a specific cluster? what i i want some piece of config to re-use on different
  machines/clusters?";
- "what if I want to update multiple clusters? What if I updated a profile assigned to multiple machines or
  clusters?";
- "adding a fragment via a draft only makes no sense, should be able to add a fragment by itself".

Method: the specification, the server handlers and the console's source were read at commit `ea0618a4`.
**Every step count in sections 2 to 9 is counted by reading, not run.** No fixture, browser or database run was made
for them, so no count, screen or refusal text there has been observed; [section 10](#10-the-step-counts-in-a-run-on-the-fixture-16-december-2026) is a later run that counts the use cases of section 2.3 (A to D) again. The proposed-model counts of section 4 and the ten-cluster estimates stay calculations. Every size is an estimate: a rough number of changes
of at most 600 non-test lines.

Short paths in citations: PA is `docs/spec/persistence-api.md`, CC `docs/spec/compilation.md`, ER
`docs/spec/execution-recovery.md`, OE `docs/spec/operator-experience.md`, D the
[main design](../Talos_Configuration_and_Machine_Management_Design.md). A bare `.ts` or `.tsx` name is under
`web/src/`. Cluster and fragment names in examples are made up.

Not read, or read in part: ER beyond §2 and the commitment comparisons of §3.2; PA §10 beyond the start of
§10.3.3; PA §15 to §18 except choices §17.28, §17.31 and §17.33; CC beyond §6 and §7; OE beyond the shared
fragment and assignment parts of §5.4; the client contracts, wireframes and console layout; and of the server's
publication, plan and release handlers only the passages cited below.

## 2. Today

### 2.1 How a change gets from an edit to a machine

A **draft** is the one editable record of unpublished work, for one cluster. **Publishing** it builds a
**release**: the finished configuration of every machine of the cluster that has an imported configuration. A
**plan** proposes one release for one machine, a person **approves** the plan, and the server then runs it as an
**operation**.

```text
draft (open) --publish--> release --becomes "Desired"--> plan per machine --approve--> operation
```

| # | Fact | Source |
|---|---|---|
| F1 | A draft and a release belong to one cluster. A draft is published once, into one release, and then takes no edit | PA:290-297, 333-337 |
| F2 | A draft holds only its own changes. A release is built from the cluster's published fragments, profiles and assignments, with the draft's changes laid over them. Imported configuration follows another rule: for each machine the release takes the draft's import base, else the one of the machine's **applied** release. A machine with neither is not covered | PA:290-293, 1890-1896; `internal/api/pipeline.go:183-187` |
| F3 | So a published change to a fragment, profile or assignment is what every later publication of that cluster starts from, until another publication changes it; of these, a release compiles for each machine only what that machine's selection reaches. It is not copied into other open drafts. A draft entry records as its base the version published at its first save (a shared entry: at each save), and publication refuses it if that moved. So text written against an older reading is not detected today ([ginsys/bronzeward#1366](https://github.com/ginsys/bronzeward/issues/1366)). A cluster's own entry keeps the version of its **first** save, so saving it again does not repair it, and no route drops an entry: the edit has to be made again in a new draft. A shared entry records the current version again at each save | `internal/api/pipeline.go:162-163, 518-563`; `internal/api/drafts.go:343-356, 366-387`; PA:1579-1589; `drafts.tsx:891-892` |
| F4 | Publication refuses stale input when: a changed entry moved; an unchanged one the release uses moved, an assignment that appeared meanwhile included; a machine's imported configuration moved, or a machine gained one; a machine was renamed; or a machine's endpoint changed, or a newer reading of it is unusable or contradicts the one used | PA:1579-1612, 2017-2023, 2086-2088; `internal/api/publish.go:492-547`; `internal/api/publication_observation.go:111-127` |
| F5 | A fragment or profile belongs to one cluster, or to the shared library | PA:329-331, 350-354 |
| F6 | A fragment or profile first exists, and later advances, only when a cluster publishes a draft | PA:278-284, 350-354 |
| F7 | Publishing a shared change makes that draft's cluster take it. Every other cluster takes it only through an entry in its own draft | PA:370-373, 394-397 |
| F8 | A profile names exact fragment revisions. Publication refuses a release in which a **cluster's own** profile still names an old one. A published **shared** profile keeps the revisions it names when a cluster takes it, even where the fragment has moved on; a shared profile that a draft proposes must name each fragment's newest shared revision or the draft's own. Separately, a release is refused if it would build two revisions of one fragment name (`library-pin-conflict`) | PA:302-317, 450-460, 468-475, 1910-1925; `internal/api/pipeline.go:421-448, 484-516`; PA choice §17.31 |
| F9 | A shared revision holds no secret reference | PA:461-467; `internal/api/fragments.go:181-187` |
| F10 | Publication reads every covered machine first: one that cannot be read blocks the cluster's whole publication | PA:1991-2015; D:899 |
| F11 | Publication selects the release as each machine's Desired one, so earlier plans that were not yet committed can no longer run | PA:2255-2263; D:901; `internal/api/plans.go:292-295` |
| F12 | A machine's configuration difference exists only after publication: a draft is not rendered | `drafts.tsx:50`; [preview design](https://github.com/ginsys/bronzeward/issues/336) |

### 2.2 What the console adds

| # | Fact | Source |
|---|---|---|
| W1 | The fragment, profile and assignment editors start **empty** for a new draft entry, also when the typed name is already published. Each reads a revision only once the draft holds the entry. Save sends the whole text or list | `drafts.tsx:899-900, 911, 1030-1032, 1118`; `composition.tsx:114, 153-155, 225, 568, 619-621, 689` |
| W2 | The fragment, profile and assignment lists and pages have no action to edit or create one. A fragment's current text is two pages down: its revision list, then a revision | `resources.tsx:223-285, 370-377` |
| W3 | A cluster's own profile and an assignment are offered only this cluster's own names and the draft's own entries, **never a shared name, taken or not**. `bronzewardctl` resolves a taken name. The server accepts it. OE says that a cluster's profile pins the cluster's own fragments in the web | `composition.tsx:64-69, 382-400`; `shared-entries.test.ts:59-60`; `cmd/bronzewardctl/drafts.go:148-163`; PA:445-460; OE:986-988 |

W3 means that after a person takes a shared fragment in the console, the console cannot select it; the person
needs `bronzewardctl`. Where a name was selected that way, the console's list marks it "not available in this
draft" (`composition.tsx:332, 536`). It is recorded on
[the work item for starting a change from its object](https://github.com/ginsys/bronzeward/issues/1355).

### 2.3 Steps a person takes, counted by reading

Preconditions: the machines are imported and adopted, and one person holds the roles `author` (edit),
`publisher` (publish, plan) and `warden` (approve). A **press** is a button that sends something; opening pages
and ticking boxes are not counted. A **write** is one request that changes something. *n* is the number of
machines applied to.

**A. A change for one machine, in a fragment its assignment already selects.** 5 presses, 5 writes.

1. Drafts and releases, Create draft: choose the cluster, type a title, **Create** (`drafts.tsx:216-238`).
2. Open the draft. Find the fragment's current text (list, fragment, revision) and copy it (W1, W2).
3. Add fragment: type the exact name, set the layer (it starts at `role`, `drafts.tsx:446`; another layer than
   the published one is refused, PA:314-316), paste, edit, **Save** (`drafts.tsx:321, 1102-1118`). Where the text
   holds secret references or embedded documents, their declarations must be entered again too: the new editor
   starts with none, pasting adds none, and an undeclared reference is refused (`drafts.tsx:446, 1111`;
   `internal/ingest/declare.go:165-177`).
4. Publish this draft, then **Publish**, and wait (`drafts.tsx:301`; `publish.tsx:226`). Every machine of the
   cluster is read (F10).
5. Open the release, Apply this release to machines (`resources.tsx:515`), tick the machine, **Show apply**
   (one plan; `apply.ts:135`; `apply.tsx:251`), open the change and read it, then **Apply** (one approval;
   `apply.ts:163`; `apply.tsx:262`). The page does not require that the change was opened (section 3, item 2).

A *new* fragment for that machine also needs its assignment changed: choose the machine, rebuild its whole
selection from an empty list, Save (W1). If a selected profile of the cluster names the fragment, publication
refuses (F8): add a profile entry, rebuild its whole list of fragments, Save.

**B. One profile of a cluster on *n* of its machines.** To change a fragment the profile names: steps 1 to 3, then the
profile entry (rebuild the list, choose the new revision), Publish, tick the machines, Show apply, Apply. The
assignments are not touched, because they select by name. 6 presses; 4 + 2*n* writes. The server applies one
machine of a cluster at a time (`words.ts:191`; ER:405-417).

**C. One shared fragment in *K* clusters.** This assumes the name, or a shared profile that names it, is already
selected for the machines (W3).

- The first cluster: as A, with Shared (library) ticked (`drafts.tsx:1206`). Where the machines get the fragment
  through a shared profile, the same draft must also save a new revision of that profile (rebuild its list, with
  Shared ticked): one more press and one more write. Without it the machines keep the old fragment through the
  profile (F8).
- Every other cluster: Create draft, open it, Show shared names, **Adopt** the fragment, or the profile in the
  second case (`shared-names.tsx:122, 150`), **Publish**, **Show apply**, **Apply**. 5 presses; 3 + 2*n* writes.
- Ten clusters of three machines, the fragment selected directly: 50 presses and 90 writes. 60 of the writes are
  plans and approvals; 30 create drafts, save or take the change, and publish. Through one shared profile: 51
  presses and 91 writes.
- Which clusters are behind is listed on the shared fragment's page, which changes no cluster (`shared.tsx:133`;
  `words.ts:196`).
- A cluster's own profile that names the shared fragment must be saved again after each adoption (`words.ts:216`),
  which the console cannot do (W3).

**D. A change for several clusters that is not a shared name.** *K* times A. No record says that these are one
change; a draft's title is free text.

### 2.4 Which steps come from how records are stored

| Steps from the stored model or its rules | Steps only the console causes |
|---|---|
| Creating and naming an empty draft before anything can be written | Retyping a published name and pasting its old text (W1, W2) |
| Saving a profile again after its fragment changed. This is a chosen rule: otherwise a profile's content would change without anyone editing it (PA choice §17.31) | Rebuilding a profile's list, an assignment's selection or a text's declarations from nothing (W1) |
| One draft per cluster to take a shared change. That each cluster reads its own difference is the owner's decision (PA choice §17.28); the draft is what carries it | Using `bronzewardctl` to select a shared name (W3) |
| Publishing in order to see the difference at all (F12) | |
| A shared fragment cannot exist without a cluster that publishes it (F6) | |

On "why does a new draft start from scratch?": the **release** does not start from scratch (F2). The draft's list
of entries is empty because it lists changes only, and the console's editor does start empty (W1).

## 3. What stays true in every model

1. **What is reviewed is what is applied.** A plan binds the exact release artifact and its digest. The server
   never builds the configuration again when it sends it, and a changed bound value needs a new plan and approval
   (ER:134-141, 198-200; D:292, 851, 907).
2. **An approval covers only the plan it names.** One approval names one plan, which cannot change (ER:221-232;
   D:1053). The console offers each plan's change in a collapsed block and keeps Apply off until it has fetched
   every chosen plan and the change can be shown. It does **not** check that the person opened one
   (`apply.tsx:63-76, 210`). The decided, not built approval across clusters names the exact plans shown, with one
   approval each (D:915; PA:339-348). No model may let one approval cover a plan the person was not offered.
3. **No cluster gets a shared change its own plan did not show** (PA:356-366, 394-397; choice §17.28).
4. **Nobody's work should be overwritten unseen.** The draft's version check on every write, the published version
   each entry records and the stale-input checks guard part of this (PA:1568-1612; F3, F4). The base is the version
   published at the entry's first save (a shared entry: at each save), so text written against an older reading is
   not detected today ([ginsys/bronzeward#1366](https://github.com/ginsys/bronzeward/issues/1366)).
5. **One operation per machine, and one machine of a cluster at a time** at the PoC limit (ER:405-417). A
   publication that would change the assignment of a machine with an operation under way is refused
   (PA:2237-2243).
6. **Who may do what.** Editing needs `author`, and a shared entry needs it for the whole installation;
   publishing and planning need `publisher`; approving needs a person with `warden`, never automation
   (PA:394-397, 3037-3046). A standing rule that a warden wrote may approve a fitting plan for a worker machine as
   the plan is made; the console's apply page skips the rules (PA:4609-4624; `apply.ts:135`).
7. **Approving one's own work stays allowed and marked** (ER:236-247; `internal/api/approvals.go:244-285`).
8. **A secret stays in one cluster** (F9). Publication sends nothing to a machine (PA:2247-2248).

## 4. Three models, the simplest first

### 4.1 Model 1: the same records, started from the object

*What changes for a person.* Edit and New on the fragment, profile and assignment pages and lists. The editor
opens with the published text and declarations, list or selection. The person sees and chooses which draft takes
the change. Choosing sends nothing; where the choice is a new one, Save says that it also makes the draft, and one
press does both ([ginsys/bronzeward#1355](https://github.com/ginsys/bronzeward/issues/1355): a new draft only on
confirmation). A draft says what
it starts from, shows which of its entries another publication has since moved, and reads with its release as one
thing: open, then published as release N
([ginsys/bronzeward#1352](https://github.com/ginsys/bronzeward/issues/1352),
[ginsys/bronzeward#1353](https://github.com/ginsys/bronzeward/issues/1353); F1). Editing a fragment that a
profile names offers the updated profiles as visible entries of the same draft. The shared page offers "take this
in cluster X", which makes a draft with the adoption entry after one confirmation. The profile and assignment
pickers offer taken shared names.

| Case | Steps | Presses / writes |
|---|---|---|
| A | Edit, choose the draft, Save, Publish, Show apply, Apply | 4 presses; 5 writes with a new draft, 4 with an open one. Nothing to find, copy or retype |
| B | As A; the updated profile is confirmed in the same draft | 5 presses; 4 + 2*n* writes with a new draft |
| C | First cluster as A (through a shared profile: as B). Each other: Take it, Publish, Show apply, Apply | Each other cluster: 4 / 3 + 2*n*. The first, with a new draft: 4 / 3 + 2*n*, or through a shared profile 5 / 4 + 2*n* |
| D | *K* times A | |

- **Storage, publication, review, approval, roles:** unchanged. No new API route is expected (not designed). OE
  changes with it.
- **One cluster refuses:** only its publication or plan fails. The others are untouched, and nothing records that
  a larger change exists.
- **Two people change one entry:** from two drafts, the second publication is `409 stale-input` where the version
  published has moved since the entry's base, now announced on the draft page beforehand. The base is the version
  published at the entry's first save (a shared entry: at each save), so text written against an older reading is
  not detected today ([ginsys/bronzeward#1366](https://github.com/ginsys/bronzeward/issues/1366)). After a
  refusal, for a cluster's own entry that person makes the edit again in a new draft; for a shared entry, saving it
  again in the same draft records the new version (F3). Nothing merges texts. In one draft, the second write is
  refused `412` and the console's conflict view applies.
- **One cluster only:** the same as today, started from the object.
- **Pages would say:** "Edit"; "Which change takes this? An open change, or a new one"; "Starts from what is
  published now"; "Changed elsewhere since you edited: publishing will be refused"; "Also update profile X, which
  uses it".
- **Size (estimate):** 4 to 7 changes.
- **What it does not answer:** adding a fragment by itself. It still exists only once a cluster publishes it.

### 4.2 Model 2: a shared fragment or profile is versioned on its own (model 1 plus this)

*What changes for a person.* "New fragment" on the list writes to the shared library: save the text, then
**publish version N**, with no draft and no cluster. Publishing a version makes it the newest one, which the
console offers to clusters. A cluster takes a version through today's adoption entry in its own draft, and its
publication, plan and approval are unchanged. A fragment that holds a secret stays inside one cluster's change
(F9).

**Taking a version that was not published.** Today an adoption may name a saved revision that no publication
wrote; only the console limits itself to the newest (PA:485-493; `cmd/bronzewardctl/shared.go:243-283`). It has
limits, each a refusal today: the shared name must exist and not be removed; a fragment revision must have the
name's layer and hold no secret reference; and a profile revision may not name a fragment that the library has
never published (`internal/api/adoptions.go:170-207`). This model keeps the allowance and every one of those
refusals. So through the command line or the API a cluster could take such a saved version before "publish
version", and its own publication, plan and approval would still apply. Allowing only published versions would be
a **new refusal**. It is not proposed, and it would be the owner's decision.

**What a version passes before it is published.**

| Check | Today |
|---|---|
| YAML syntax, reference tags and declarations, name grammar, reserved text | Run on every fragment save (CC:1544) |
| Each document loads, on its own, with the pinned Talos library; one that does not load is refused `schema-unloadable`. A delete directive passes only where its mapping holds nothing else and is not a list entry, or as the exact document that deletes the `HostnameConfig`; other forms are refused although Talos itself may apply them | Run on every fragment save (`internal/ingest/identify.go:173-220, 249-295`; `internal/ingest/refusal.go:30`). Which unknown fields that load rejects was not established |
| No secret reference (`library-reference`) | Run on every shared fragment save (F9) |
| A published name keeps its layer | Run on every fragment save (`internal/api/fragments.go:260-268`) |
| A shared **profile**: each fragment revision it names exists in the library | Run on every shared profile save (`internal/api/drafts.go:516-554`) |
| A shared profile: each revision it names is that fragment's newest shared one, or proposed by the same draft | Run at publication (F8). **Model 2 would have to keep it** at "publish version"; with no draft, only "the newest published version" is left |
| **Proposed:** the version declares each Talos contract (the Talos configuration version) it is written for, and is checked against the schema of each before it can be published | **Not built.** A fragment declares no contract, and the PoC compiles v1.14 only (CC:1283-1286), so with one contract this is the load check above. Whether the pinned library can check a lone patch against another contract's schema was not measured |

Not checked until the first publication that composes the version for a covered machine: how it combines with a machine's imported configuration, whether
it overrides a value that configuration holds as a secret, Talos's validation of the whole result, agreement on
the Kubernetes version, the hostname checks, and clashes between profiles (CC §6 steps 5 to 8; PA:468-475).
This model makes no new rule about which cluster may take which version. A rule such as "only a version that
declares this cluster's contract" would be a new refusal and is not proposed.

**What a refusal looks like at the first publication that composes the version for a covered machine** (read from
the console's source, not seen). That publication ends as failed: no release is made, the machines' Desired release
is unchanged, and the draft stays open (`publish.tsx:140`). The publication page says "The publication failed: validation-failed", gives the
reason, says "Nothing has been sent to any machine." and names the machine (`publish.tsx:31, 39, 146`).

That is what the page can say for a refusal from **building** the configuration. It shows only the rule, the
input, the paths, the server's message and the machine, where the refusal carries them (`problems.tsx:151-170`).

- Where the refusal is about one input fragment, it names the fragment, its layer and its position.
- Where Talos refuses the whole configuration, **no fragment is named**. The page says that the machine's
  configuration as a whole did not pass Talos's validation, shows Talos's message, and lists what the draft
  changes, here the taken version, adding that the cause may be a fragment the draft does not change
  (`problems.tsx:148`; `publish.tsx:101`).
- A refusal for an **old profile pin** carries none of those fields, so the console says only that validation
  failed and that nothing was sent: no reason and no machine. For two revisions of one fragment
  (`library-pin-conflict`) it shows the rule and a next step, but not the fragment or the two sources
  (`internal/api/pipeline.go:479-501`; `publish.tsx:39`). Both fall short of what a person needs, in every model.

The ways out: change what this cluster selects, or its own profile or fragments, so that they fit the version.
Take an older revision instead, which replaces the draft's adoption entry and keeps the rest of the draft; the
console's Adopt offers the newest only (`shared-names.tsx:61`), while the command line takes a named one
(`cmd/bronzewardctl/shared.go:243-283`). Have the next version written, since a published one is not edited. Or
discard the draft, and the cluster stays where it is.

**Review of a version.** Its text, its difference from the previous version, and the clusters and machines that
use the name. No effect on a machine is reviewed here, because nothing is applied here; each cluster's plan stays
the place where the effect is reviewed. No new approval record and no new role: `author` saves, `publisher`
publishes a version.

**One refusal is weaker, and only the owner can accept that** (accepted with the answer to Q1, 1 December 2026;
section 7). Today a shared change becomes the library's newest
revision, the one the console offers to other clusters, only through a publication, which builds it wherever the
author's cluster selects it (F6, F7; PA:474-475: a profile that no covered machine selects is not built). In this
model a version no cluster can build can become the newest; the refusal moves to the first publication that composes
it for a covered machine.
Model 2 does not work without that.

**It reopens a rejected alternative.** On 25 November 2026 the owner chose that each cluster takes a shared change
through its own draft (PA choice §17.28). One of the alternatives rejected there is "a library change in a draft
of its own, which has no cluster, no release and so no plan to review". Writing and publishing a version with no
cluster brings that back for the writing step. The chosen part, that each cluster reads the change in its own
plan, stays, and no approval covers more than before.

| Case | Steps | Presses / writes |
|---|---|---|
| A | As model 1 (a cluster's own fragment is unchanged) | |
| B | With a shared profile: save and publish the fragment version, save and publish the profile version, then per cluster as C | 4 / 4 once; 4 / 3 + 2*n* per cluster |
| C | Once: Edit, Save, Publish version (through a shared profile: as B). Each cluster, the first included: Take it, Publish, Show apply, Apply | 2 / 2 once; 4 / 3 + 2*n* per cluster |
| D | As model 1 | |

- **Storage and routes:** a shared head advances without a cluster publication (replaces F6 for shared names): new
  library routes and a new transaction, version numbers, both clients, and changes to PA §3.1.1, §5, §6 and §9.
  Adoption, plan binding and approval stay. The self-approval mark counts the revisions a draft's own entries name
  (`internal/api/approvals.go:264-267`), which includes a taken one; read, not run. Today a fragment save works
  under a claim that names a draft (PA:3416-3418); whether a save without a draft needs another was not designed.
- **One cluster refuses:** the version stays published; that cluster shows the refusal and stays on its version.
- **Two people:** both start from version N: the second save or version publication is refused as stale; nothing
  merges. Two drafts of one cluster that take it: as today.
- **One cluster only:** a shared change takes more presses than in model 1. A fragment selected directly: Save,
  Publish version, Take it, Publish, Show apply, Apply (6) against 4. Through a shared profile: Save and Publish
  version for the fragment and again for the profile, then the same four (8) against 5. The console could offer
  "publish and take" from one confirmation that names every write, which saves one press: 5 against 4, or 7
  against 5. With a new draft that confirmation makes three writes (publish the version, create the draft, record
  the adoption), with an open one two (`drafts.tsx:221`; `shared-names.tsx:61-66`); they stay separate writes and
  stop at the first refusal. A cluster's own fragments are as in model 1.
- **Pages would say:** "Version 3, published; version 4 not published yet"; "Used by: cluster, version, behind or
  not"; "Take version 3 in cluster X".
- **Size (estimate):** model 1 plus 5 to 7 changes, the proposed contract check included but not sized apart.

### 4.3 Model 3: a change across clusters is one thing a person follows (on model 1 or 2)

**3a, no new record, shared names only.** The version's page lists for each cluster: behind; an open draft that
takes it; a failed publication with its reason; published as release R; plans waiting; applied on *m* of *n*
machines. The specification serves the parts: who has taken which revision (PA:517-555), open drafts and their
entries, publish operations with their errors (PA:3058-3068, 9.2), and a per-machine position. The position read
drops a plan that went stale without saying so (PA:3670), so the page would also have to read the plans. None of
this was tried. **Size (estimate):** 1 to 2 changes.

**3b, a stored "multi-cluster change".** A title and its member drafts, which may hold separate edits per cluster
(case D). It blocks nothing and grants nothing. New table, routes and both clients. **Size (estimate):** 3 to 5
changes.

- **Steps:** C: from one page, per cluster Take it, Publish, then that cluster's apply page. D (3b only): create
  the group, then per cluster the model 1 steps, found from one list.
- **Approval and roles:** unchanged. Neither has a "publish all" button. One press would move the Desired release
  of many clusters at once, and the decided confirmation across clusters is for approval only (D:915, 921). It
  would be a new decision of the owner.
- **One cluster refuses:** its row says so; the others go on. There is no all-or-nothing and no rollback.
- **Two people:** as model 1, in each cluster.
- **One cluster only:** nothing new to see.

## 5. Where each model meets other work

- **Apply queue and approval across clusters**
  ([ginsys/bronzeward#1312](https://github.com/ginsys/bronzeward/issues/1312), decided, not built). An approved
  plan that waits for a window ends with the plan's expiry (at most 7 days, D:917), and the next publication in
  that cluster stops it from running (F11). This holds in every model. One approval act over several clusters'
  plans would sit on model 3's page. Which plans wait, are scheduled or are done is a matter of that work and of
  [ginsys/bronzeward#1352](https://github.com/ginsys/bronzeward/issues/1352), not of the model.
- **Preview** ([ginsys/bronzeward#336](https://github.com/ginsys/bronzeward/issues/336)). Without it every model
  publishes before the person sees a machine's difference.
- **Turning an imported configuration into fragments**
  ([ginsys/bronzeward#918](https://github.com/ginsys/bronzeward/issues/918),
  [ginsys/bronzeward#919](https://github.com/ginsys/bronzeward/issues/919)). It creates fragments; only those
  without secrets can be shared (F9).
- **Stored grants** ([ginsys/bronzeward#1346](https://github.com/ginsys/bronzeward/issues/1346)). An `author` of
  one cluster meets the installation-wide `author` that a shared write needs.
- **Standing approval rules.** A rule lists the exact fragment and profile revisions it approves (PA:4571,
  4643-4650), so a plan with a new version waits for a person until a new rule lists it.

## 6. Recommendation

**Model 2 with 3a, built in that order after model 1's changes, and no stored multi-cluster record now.**

**Decided, 1 December 2026, not built.** The owner answered Q1 with A: a shared fragment or profile is written and
published on its own, as a version, before any cluster takes it. That is the core of model 2, with the later check
described in section 4.2. The owner answered Q2 with A: a version's page shows where each cluster stands (3a). No
change across clusters is stored (3b is not chosen now), and no button publishes in every cluster. The campaign
lead took the recommendation on Q3 and Q4, both A, and the owner may reverse either.

- Model 1 is needed whatever is chosen, and removes the retyping, copying and console detours.
- Of the three, only model 2 lets a fragment be added by itself, belonging to no cluster.
- 3a shows where each cluster stands on a shared change without a new record or any new authority.
- 3b waits until separate edits in several clusters turn out to be common in use.

Against it: short of 3b it is the largest choice; it moves one refusal later and reopens an alternative the owner
rejected; and for a shared change a person with one cluster needs one to three more presses than in model 1.

## 7. Questions for the owner

The page design ([ginsys/bronzeward#1357](https://github.com/ginsys/bronzeward/issues/1357)) draws the screens;
these questions are about how things work. Sizes are estimates.

### Q1. When can a shared setting be finished?

- DECIDED: A. The owner, 1 December 2026, 13:21 CET (choice §17.73). Not built.
- USE CASE: You write a new time-server setting that ten clusters should get.
- A (RECOMMENDED): On its own, as version 1 in the shared library. Each cluster then takes it. Cost: about 5 to 7 more changes.
- REVERSES: On 25 November you rejected "a library change in a draft of its own": no cluster, no release, no plan to review. A brings that back for the writing step. Each cluster still reads it in its own plan.
- ONE CHECK COMES LATER: Today the console offers others only a shared change that was published by a cluster, and built there if used. With A, it can offer a version that no cluster can build.
- WHY NOT A: You can finish and announce a version that no cluster can use, and learn it only when the first publication that composes it for a covered machine is refused.
- B: Only inside one cluster's change, as today. Cost: nothing more to build.
- WHY NOT B: To write a shared setting you must pick a cluster, and that cluster takes it when you publish.

### Q2. How do you see which clusters have a new version?

- DECIDED: A. The owner, 1 December 2026, 13:25 CET (choice §17.74). Not built.
- USE CASE: You raised the time-server setting to version 2.
- A (RECOMMENDED): Version 2's page shows where each cluster stands, and you take it one cluster at a time. Cost: about 1 to 2 changes.
- WHY NOT A: It cannot group separate edits that you make in several clusters.
- B: You create a named "multi-cluster change" that holds each cluster's change. Cost: about 3 to 5 changes, and one more thing to keep up.
- WHY NOT B: You must create and fill it yourself, and nothing checks that no cluster is missing.
- C: Only today's list of clusters that are behind. Cost: nothing more to build.
- WHY NOT C: It does not show which clusters are waiting, refused or applied.

### Q3. Are a draft and its release one thing on screen?

- DECIDED: A. The campaign lead took the recommendation on 1 December 2026; the owner may reverse it. Not built.
- USE CASE: You published the change that onboards your cluster, and the list of drafts still shows it.
- A (RECOMMENDED): One numbered change: open, then "published as release 7". What is stored does not change.
- WHY NOT A: The command line and the API still say draft and release, so there are two sets of words.
- B: Two lists, with clearer words and links between them.
- WHY NOT B: The same work still appears twice, which is what confused you.

### Q4. What happens to a profile when you edit its fragment?

- DECIDED: A. The campaign lead took the recommendation on 1 December 2026; the owner may reverse it. Not built.
- USE CASE: A "worker" profile of one cluster includes its logging fragment, and you edit that fragment.
- A (RECOMMENDED): The same change offers to update the profile. You see it and may leave it out. Publishing is then refused while a machine still uses the old profile.
- WHY NOT A: You confirm one more entry for every profile that uses the fragment.
- B: A profile always takes the newest fragment. Cost: a rule and the storage change.
- WHY NOT B: A profile's content changes although nobody edited the profile.
- C: As today.
- WHY NOT C: Publishing is refused until you rebuild the profile's list yourself.

### Answered by facts, not questions

- A published change to a fragment, profile or assignment is part of what every later change in that cluster starts from. An imported configuration is carried over only from a machine's applied release (F2).
- It is not copied into other open drafts (see F3, F4 and [ginsys/bronzeward#1366](https://github.com/ginsys/bronzeward/issues/1366)).
- Which draft takes an edit, and what happens with none: [ginsys/bronzeward#1355](https://github.com/ginsys/bronzeward/issues/1355) already requires that the person sees and chooses the draft, and that a new one is made only when they confirm.
- A draft becomes a release by being published, once (F1).

## 8. What runs on the fixture would add

Reading settles the choice between the models: it shows which records exist and which writes the clients send. A
run with two recorded clusters would confirm the step counts, show the real refusal texts and show W3 on screen.
It is not needed before the choice, and none was made. The work item's first acceptance criterion asks for steps
counted in such a run, so **this report does not meet it**, and the work item stays open. That was the state on
1 December 2026; [section 10](#10-the-step-counts-in-a-run-on-the-fixture-16-december-2026) is the run.

## 9. Not solved here

Page design; scheduling and the apply queue; the split of an imported configuration; a preview before
publication; deleting or hiding clusters and objects; shared fragments that hold secrets; assigning a profile to a
machine that is in no cluster.

## 10. The step counts in a run on the fixture, 16 December 2026

This section is the run that section 8 asked for and that the first acceptance criterion of
[ginsys/bronzeward#1358](https://github.com/ginsys/bronzeward/issues/1358) names. It measures only: nothing was fixed,
no model was chosen, and sections 2 to 9 stand as written, including their reading counts. Where the console now
differs from what sections 2.2 to 2.4 describe, the difference is listed in 10.4 and not edited into them.

### 10.1 What ran

- **Console and server:** both built from commit `026292a7`, with the disposable fixture
  ([fixtures/README.md](../../../fixtures/README.md)): `up`, then `s1 pass` and `s3 handover`.
- **Three clusters, one server.** `bw-fixture` is the fixture's own (control plane and worker); its machines were not walked.
  `bw-fixture-2` (one control plane node, *n* = 1) and `bw-fixture-3` (control plane and worker, *n* = 2) were made by hand
  in Docker next to it, because `up` pins one cluster per Docker daemon. Each was recorded with
  `bronzewardctl cluster onboard` and its machines were adopted as `s3 handover` adopts them. Cluster 3 was made before the
  cause in 10.4 item 5 was known, which is why the fixture's own machines were left out.
- **One person** signed in with `author`, `publisher` and `warden`, the precondition of section 2.3, in a headless browser
  driven by a script. The counted walks ran in the browser's default window; only the picture of 10.6 was taken in a window 1280 wide.
- **Presses** are counted as in section 2.3: a button that sends a write. Links, ticks, typing and the buttons that only open
  or build something on the page (Add profile, Add to profile, Show shared names, which reads the shared lists) are not counted.
  **Writes** are the requests other than GET and HEAD that the browser sent and the server answered, as method, path and
  status, recorded by a pass-through proxy between the console's host and the server. They are what the browser sent, not a
  server log: no access log was found in the server by one search of `internal` and `cmd`. The paths in 10.2 are written without the `/api/v1` prefix the browser sends
  (`web/src/request.ts:4`).
- **Setup, not counted, made through the API:** each walked machine was applied once to its Desired release before its case
  (10.4 item 5); in cluster 3 a profile `workers` that pins the fragment `s3-handover` and is selected by both machines (case B);
  a shared fragment `w172-shared` selected by name in the machines of clusters 2 and 3, and adopted by cluster 2 (case C), the
  precondition of section 2.3 C. Earlier attempts that stopped on a wrong selector, and the exploration of pages, are not counted;
  every draft they left open was discarded.

### 10.2 Counts

| Case | Walked in | Presses | Writes | Reading (section 2.3) |
|---|---|---|---|---|
| A | cluster 3, one machine (*n* = 1) | 5 | 5 | 5 and 5 |
| B | cluster 3, both machines (*n* = 2) | 6 | 8 (4 + 2*n*) | 6 and 4 + 2*n* |
| C, *K* = 2, first cluster | cluster 3, shared fragment, *n* = 2 | 5 | 7 (3 + 2*n*) | as A: 5 and 3 + 2*n* |
| C, *K* = 2, other cluster | cluster 2, adopt, *n* = 1 | 5 | 5 (3 + 2*n*) | 5 and 3 + 2*n* |
| C, *K* = 2, total | | 10 | 12 | 10 and 12 |
| D, *K* = 2 | A in cluster 3 and A in cluster 2, two drafts | 10 | 10 | *K* times A: 10 and 10 |

The totals equal the reading in every case, at *n* = 1 and *n* = 2. The steps behind them do not all equal it (10.4).

The presses, in order. **A:** Make the draft and edit, Save, Publish, Show apply, Apply. **B:** Make the draft and edit, Save
(the fragment), Save (the profile), Publish, Show apply, Apply. **C, first cluster:** as A, from the shared fragment's page.
**C, other cluster:** Create draft, Adopt `w172-shared`, Publish, Show apply, Apply. **D:** A twice.

The writes. **A:** `POST /drafts`, `PUT /drafts/{id}/fragments/{name}`, `POST /drafts/{id}/publications`, `POST /plans`,
`POST /plans/{id}/approvals`. **B:** as A with `PUT /drafts/{id}/profiles/{name}` after the fragment, and one `POST /plans` and
one approval for each machine. **C, first cluster:** as A with a plan and an approval for each of the two machines. **C, other
cluster:** `POST /drafts`, `PUT /drafts/{id}/adoptions/fragments/{name}`, `POST /drafts/{id}/publications`, `POST /plans`,
`POST /plans/{id}/approvals`. **D:** the five writes of A twice, in two drafts.

### 10.3 What stayed as read

- A publication builds one release for the cluster. Show apply reuses a ready plan and makes a plan only for a ticked machine
  whose row is not applied yet (`apply.ts:113-135`); Apply sends one approval for each plan shown, each while the page can still
  send (`apply.ts:158-163`; the buttons are `apply.tsx:284` and `apply.tsx:296`). Nothing but the plans and approvals grows
  with *n*.
- Nothing records that two clusters took one change as a unit: no stored group joins the drafts of C, or those of D, and a
  draft's title is free text. The drafts belong to different clusters, and in C one holds a fragment edit and the other an
  adoption. Each publication does record the shared revision taken, against its cluster and its release
  (`internal/api/publish.go:384-387,422-428`), so that two clusters hold the same revision can be read, but not that it was one change.
- A shared change reaches no other cluster by itself: the shared fragment's page lists each cluster that uses the name and that
  the person can read, as on the head or behind it, and changes none (`shared.tsx:129-139`, `internal/api/adoption_reads.go:32-37,58-65,102-111`;
  a cluster that does not use the name is not listed). Observed:
  the draft of cluster 2 read "Followed at revision 1, behind the shared head" until it adopted the head.

### 10.4 Differences from the reading, each with its source

1. **A change starts from the object, so most of steps 2 and 3 of A are gone, with no change in the totals.** The fragment list
   has an Edit link (`resources.tsx:263`) that opens the fragment's page with the choice of draft in place; the page's own Edit is
   a button (`resources.tsx:259`, `start-change.tsx:48-56`, `shell.tsx:119`). The form offers the open drafts or a new one, and
   one press, "Make the draft and edit" (`words.ts:292`, `start-change.tsx:122`), makes the draft and opens the editor, which
   loads the published text where the draft holds no entry for that fragment in the same scope (`drafts.tsx:1205-1207`; a draft
   that already changes it opens its own entry, `drafts.tsx:129-136,346,352-365`; the status line is `published.tsx:175`, "The editor holds what is published
   now"). Finding, copying and retyping the text, the name and the layer are gone; the edit and Save remain, and Save is still a
   counted press. None of the steps that are gone was a press, so the counts did not move. W1 and W2 no longer hold for a
   published fragment edited this way. Add fragment inside a
   draft still starts empty (observed). The link opens the choice with the object in place; the press either opens the open
   draft chosen or sends `POST /drafts` with the cluster and the title, and the created draft's editor is then opened
   (`start-change.tsx:69-74,91-95`).
   The Edit route also changes F3: the editor remembers the published revision it loaded from and the first Save of an entry,
   or each Save of a shared one, writes it as `baseRevision` (`published.tsx:106-117`, `drafts.tsx:1235-1236,1284`,
   `shared-writes.ts:15`), and the server refuses a write whose base is not the head's current revision, `409` rule
   `stale-base` (`internal/api/drafts.go:434-464`). So text written against an older reading of the published head is now
   detected at that Save. The run did not provoke the refusal. From the published draft, "Apply to machines" is a link (`draft-state.ts:125,154`,
   `drafts.tsx:428`); the release page has the same link (`release-page.tsx:91`).
2. **Editing a fragment a profile names does not offer the profile as an entry, and Publish stays on.** After Save the draft showed
   only the fragment entry. Section 4.1 describes the offer as part of model 1; it is not built. The publication was refused
   (10.5), which costs a person who publishes first one press and one write (`POST` publications, answered 202, then the operation
   failed) before the repair. The refusal is `internal/api/pipeline.go:437-446`; its words are `publish.tsx:125-131`, which the
   page shows after "The publication failed" and "Nothing has been sent to any machine" (`publish.tsx:32,48-56,190-193`).
   Section 4.2 says the console gives no reason for an old pin; it now names the profile, the fragment and the revision, so that
   sentence is out of date. Add profile opens an empty list, the route walked (`composition.tsx:420-422` draws "None" for an empty
   list): the person types the profile's name and picks the revision. Edit on a published profile that the draft does not yet hold
   loads its name and its pins instead (`composition.tsx:196,238-240`). In the counted walk of B the profile was saved before
   Publish.
3. **Shared fragments.** The shared fragment is reached by the same Edit link of the list, which opens its page with the choice in
   place; when a new draft is chosen the form also asks which cluster takes the change (an open draft keeps its own cluster, shown in
   its label; `start-change.tsx:82-118`); the editor says "Publishing the draft moves this cluster to it; no other cluster changes". The other
   cluster is reached from its own page: the Create draft link (`cluster-state.ts:132`) opens the form with that cluster chosen
   (`?cluster=`, preselected once the clusters are read, `drafts.tsx:262-273`),
   Show shared names is a button that sends no write (it opens the panel, which reads the shared lists;
   `shared-names.tsx:174-181`), and Adopt is the one press (`shared-names.tsx:146`).
4. **W3 no longer holds.** The profile editor of a draft of cluster 2, which follows `w172-shared`, offers `s3-handover (base,
   revision 2)` and `w172-shared (base, revision 3)`; the assignment editor offers `w172-shared` under layer global. The pickers
   take the followed names: the profile editor reads them with `useFollowed` and builds its options from them
   (`composition.tsx:227-228`, which `put`s each followed name at `:97`), and the assignment editor passes them to its
   profile and fragment offers (`composition.tsx:732-737,762-763`; the order is explained at `:74-80`), which is what
   [ginsys/bronzeward#1355](https://github.com/ginsys/bronzeward/issues/1355) asked for. The separate requirement of section 2.3 C,
   that a cluster's own profile naming the shared fragment is saved again after each adoption, was not walked.
5. **A machine whose configuration differs from its Applied release's artifact cannot show its change on its first apply, outside
   one exception below, so Apply stays off.** After Show apply the page said "the change of its plan cannot be shown: either the configuration could not
   be redacted, or the machine holds a configuration other than the one Bronzeward last applied, so the two cannot be compared.
   Apply stays off while this plan is listed. Open the plan to read what it records and approve it there, or untick this machine"
   (`apply.ts:48-49`, `apply.tsx:56-79`). Apply stays off because the page's `unread` flag is true while any listed plan's change is not shown, a withheld one
   included (`apply.tsx:238`), and that flag switches the Apply button off (`apply.tsx:297`); the separate line "unread plan"
   is drawn only for a plan that is neither shown, withheld nor bound to a drift record (`apply.tsx:239,296`). The withheld plan is also handed over,
   so that leaving the page does not cancel it (`apply.tsx:69-71,160-163,271`). The plan's own page said "The change
   cannot be shown" and offered Approve. The server withholds the difference, "pending convergence", unless the machine's applied
   digest is the Applied artifact's, or the release differs from the import in form only and the applied digest is the import
   base's with no drift open; even then both sides need a redacted form that pairs (`internal/api/plans.go:539-554`, explained at
   526-533). It happened on the fixture's own worker and on a worker of cluster 3 that carries no secret file. The server can
   withhold a difference for a digest mismatch, a missing redacted form or a pairing failure (`internal/api/plans.go:539-552`);
   which of the three applied on each machine was not read from a response. `s3 handover` adopts every machine with a release
   that differs in content from the import, on purpose: it carries a cluster fragment beyond the import
   (`fixtures/scenarios/s3:100-111`), which explains a digest mismatch. Whether a real adoption leaves a machine so is not read. The walks started from machines
   applied once, so the counts above are without it. A machine in this state needs the plan's own page and its Approve, which
   was not walked.

### 10.5 Refusal texts as seen

- **F8, a profile pinning an old revision.** A draft held a new revision of `s3-handover` and not the profile `workers`, which
  pins revision 3. Publish was accepted (`POST` publications, 202), and the draft page then said: "The publication failed:
  validation-failed. Nothing has been sent to any machine. Profile workers pins revision 3 of the fragment s3-handover, not the
  revision the draft leaves." The server's refusal is `pinRefusal` (`internal/api/pipeline.go:437-446,479-481`: the detail
  "Publication refused: a pin is not its fragment's revision after the draft.", with the profile, the path and the revision as
  members); the page builds the sentence from those members (`web/src/publish.tsx:128-130`).
- **The layer refusal.** Add fragment with the published name `s3-handover` at layer global, published at layer cluster. Save
  answered 422 and the page said: "Not saved. The server checked this and found it not valid. Change what it points at; the
  server's explanation follows. The server says: The fragment's name keeps the layer it was published in." with the location "At
  layer." The server's text is `internal/api/fragments.go:283` with `layerRefusal` (`:338-340`, 422 `validation-failed`, path
  `layer`); the page's frame "Not saved" is `web/src/forms.tsx:61,270`, "The server checked this and found it not valid. Change
  what it points at; the server's explanation follows." is `web/src/problems.tsx:44`, "The server says:" is
  `web/src/states.tsx:134-141`, and the location "At layer." is drawn by `where` (`web/src/drafts.tsx:959`).
- **An undeclared reference.** A new fragment whose text holds `!bwref w172-secret` with no declaration. Save answered 422 and
  the page said: "Not saved. ... The server says: compilation refused the input; the claim is abandoned." with the location
  "At doc[0]/labels/bw-w172". The words shown are the server's detail for any compilation refusal of an ingestion (`internal/api/runner.go:351-360`, which also
  sets the rule and the paths), in the same page frame as above; they do not say that the reference is undeclared. The response carries the rule
  `undeclared-name` (`internal/ingest/declare.go:174-176`, `internal/ingest/refusal.go:40`), which those words did not repeat.
  The form's own table of references says it, with a Declare control: the reference's state reads "carried, not declared"
  (`drafts.tsx:1435-1436`).

### 10.6 W3 on screen

![The profile editor of a draft of cluster 2: its fragment picker lists s3-handover and w172-shared, a shared name the cluster follows](../assets/change-workflow-w3-profile-picker.png)

The picture shows the profile editor of a draft of cluster 2 as it is now, in a window 1280 wide, cropped to the profile
panel. The fragment picker is drawn as a list, by a size, a height and a width set on that one select and nothing else on the
page, so that its options are on the screen:
`s3-handover (base, revision 2)` and `w172-shared (base, revision 3)`. **W3 no longer holds**: a shared name the cluster follows is
offered.

### 10.7 What the run does not show

One person with all three roles; *K* = 2 clusters and *n* of 1 and 2, so the ten-cluster figures of section 2.3 are still a
calculation: the 50 presses and 90 writes of direct selection follow from the formulas that held at the points run, while the
51 and 91 through a shared profile also assume a profile save in the publishing cluster that was not walked; the plan page's Approve; a shared profile; the saving of a cluster's
own profile again after an adoption; a person who publishes before saving the profile entry beyond the refusal's text; and the console after
[ginsys/bronzeward#1437](https://github.com/ginsys/bronzeward/pull/1437) and
[ginsys/bronzeward#1436](https://github.com/ginsys/bronzeward/pull/1436), which were open during the run.

### 10.8 Reproducing the run

Everything here is synthetic: cluster, fragment, profile and machine names are made up. The counting harness (a browser script and
a recording proxy) is not part of the repository; it is a measuring aid and not a prototype the decision rests on. A person counts
the same things by hand: the presses of the lists below, and the requests other than GET and HEAD that a browser's network panel
shows.

**Versions.** Commit `026292a7`. The pinned `talosctl` is `fixtures/.cache/talosctl`, version 1.14.7; `fixtures/versions.env` holds
its checksum, the Talos image and Kubernetes `1.36.2`. A `talosctl` found on a `PATH` may be another version.

**Order of the run.**

1. `fixtures/bin/up` (under `mise exec --`, as `fixtures/README.md` says), `fixtures/scenarios/s1 pass`, `fixtures/scenarios/s3 handover`.
   Cluster `bw-fixture` is recorded and adopted; its machines were not walked.
2. Clusters 2 and 3, created, onboarded and adopted as below, and each walked machine converged (see the setup writes).
3. Case A in cluster 3. It is also the first walk of D, and it ran before the profile `workers` existed: with the profile in place,
   a change to `s3-handover` alone is refused like F8.
4. The profile setup of B, converge, case B.
5. Case A in cluster 2 (the second walk of D).
6. The shared fragment setup of C, converge, case C in cluster 3 and then in cluster 2.
7. The three refusals and the picture.

**Clusters 2 and 3.** One subnet each, outside `10.55.0.0/24`, and the cluster's configuration kept out of the default Kubernetes
client file: set `KUBECONFIG` to a file of its own on the create, or the create merges its context into the default file.

```text
fixtures/.cache/talosctl cluster create docker --name bw-fixture-2 --state <dir2>/talos --image <TALOS_IMAGE> \
  --kubernetes-version <KUBERNETES_VERSION> --subnet 10.56.0.0/24 --workers 0 --talosconfig-destination <dir2>/talosconfig
fixtures/.cache/talosctl cluster create docker --name bw-fixture-3 --state <dir3>/talos --image <TALOS_IMAGE> \
  --kubernetes-version <KUBERNETES_VERSION> --subnet 10.57.0.0/24 --workers 1 --talosconfig-destination <dir3>/talosconfig
docker network connect --ip 10.56.0.11 <network of bw-fixture-2> bw-fixture-bronzeward-a
docker network connect --ip 10.57.0.11 <network of bw-fixture-3> bw-fixture-bronzeward-a
```

`bw-fixture-bronzeward-a` is the fixture's server container (`BW_A` of `fixtures/lib.sh:202`, with `FIXTURE_NAME=bw-fixture` of
`fixtures/versions.env:49`); the `docker network connect` lines give it an address on each new cluster's network, so that it can reach that
cluster's nodes.

**Onboarding**, as the fixture's person `h-importer` (a warden); `fixtures/scenarios/common.sh` sets up the context (`cli_prepare`)
and mints the person's token for each command (`ctl`):

```text
bronzewardctl --context h-importer cluster onboard --talosconfig <dir2>/talosconfig --name bw-fixture-2 \
  --endpoint 10.56.0.2:50000 --kubernetes-endpoint https://10.56.0.2:6443
bronzewardctl --context h-importer cluster onboard --talosconfig <dir3>/talosconfig --name bw-fixture-3 \
  --endpoint 10.57.0.2:50000 --kubernetes-endpoint https://10.57.0.2:6443
```

**Setup writes, not counted.** They are API writes as the fixture's people. How a request is sent (the person's token, an
`Idempotency-Key`, `If-Match` with the draft's current ETag), and how a step waits for its operation before the next one, is what
`fixtures/scenarios/common.sh` (`call`, `answers`, `fresh_author`, `etag_of_last`, `ctl`) and `fixtures/scenarios/s3`
(`publish_import`, `make_plan`, `approve_plan` and their waits) already do; the bodies are the schemas of `api/openapi.yaml`.
What those files do not hold:

- **Adoption of clusters 2 and 3**, as `s3 handover` adopts the fixture's machines: a cluster fragment `s3-handover` (label
  `bw-s3-handover: "yes"`) selected by each machine's assignment, published, then an adopt plan and an approval for each machine.
- **Converge**, for each walked machine: an `apply-config` plan of its Desired release (`plan_body` of `common.sh`) and its approval,
  then wait until the plan's operation has completed: `GET /plans/{id}` names it in `committedOperation`, and
  `GET /operations/{id}` shows `state` `completed` (the fixture's `completed`, `fixtures/scenarios/dispatch.sh:25-29`, reads the
  same two facts from the database, and `s4` allows 240 s for it, `fixtures/scenarios/s4:234`). Do not wait for "Applied is the
  Desired release": adoption writes Desired and Applied equal, with source `adoption`, before any apply-config ran
  (`internal/api/adoption.go:329-331`), so that wait can pass at once. After the first converge of a machine,
  `GET /machines/{id}` shows `applied.source` `operation` (`fixtures/scenarios/s4:261`). Done after the adoption, after the
  profile setup and after the shared setup.
- **B:** a profile `workers` that pins the head revision of cluster 3's `s3-handover`, selected by both machines of cluster 3.
- **C:** a shared (library) fragment `w172-shared`, layer global, label `bw-w172-shared: "s0"`, published from a draft of cluster 3
  and selected by name by both machines there (with the profile `workers`); cluster 2 adopts it at its head revision and selects it
  beside `s3-handover`.
- **The console sign-in** for `h-all` (author, publisher, warden; `fixtures/dev-idp:50`): the fixture's browser setup,
  `web/e2e/fixture.conf.ts`, which serves the built console and hands the page a token. The scenario that calls it sets three
  environment variables: a token minted for the person (`mint` of `fixtures/scenarios/common.sh:62`) as `BW_FIXTURE_TOKEN`, the
  server's address as `BW_FIXTURE_API` and the person's name, `h-all`, as `BW_FIXTURE_HUMAN` (`web/e2e/fixture.conf.ts:39-47`).

**The walks**, as `h-all`. A press is a button that sends a write; a link, a tick, typing, Add profile, Add to profile and Show
shared names are not presses. After a Publish succeeds, the link Apply to machines opens the apply page.

- **A**, cluster 3, the worker: the Edit link of `s3-handover` on the Fragments and profiles list; a title; **Make the draft and
  edit** (1); change the label value; **Save** (2); **Publish** (3); Apply to machines; tick the machine; **Show apply** (4);
  **Apply** (5).
- **B**, cluster 3, both machines: as A to the first **Save**; Add profile, type `workers`, choose `s3-handover` in the picker, Add
  to profile; **Save** (3); **Publish** (4); Apply to machines; tick both machines; **Show apply** (5); **Apply** (6).
- **C**, first cluster: the shared fragment's page with `?edit=1`; choose cluster 3; a title; **Make the draft and edit** (1);
  change the label value; **Save** (2); **Publish** (3); Apply to machines; tick both machines; **Show apply** (4); **Apply** (5).
- **C**, other cluster: cluster 2's page, the Create draft link; a title; **Create draft** (1); open the draft by its title; Show
  shared names; **Adopt w172-shared** (2); **Publish** (3); Apply to machines; tick the machine; **Show apply** (4); **Apply** (5).
- **D**: A in cluster 3 (step 3 of the order), then A in cluster 2, on its only machine, the control plane.

The requests of each case are the lists in 10.2. A machine takes one operation at a time, so each case waits for the operations of
the one before.

**The refusals and the picture.**

- **F8.** On cluster 3, as in A to **Save** with the profile `workers` in place and not saved again: press **Publish**. The
  publication is accepted (`POST` publications, 202) and the draft page then shows the text of 10.5.
- **The layer refusal.** In a draft of cluster 3, Add fragment, name `s3-handover`, layer global, the document
  `apiVersion: v1alpha1`, `kind: KubeNodeConfig`, `labels:` with `bw-s3-handover: "yes"` (the document `s3 handover` publishes for
  that name, `fixtures/scenarios/s3:105`), **Save**: `PUT` of the fragment answers 422. The document has to ingest cleanly first:
  the server checks the layer only after the ingestion of the document, so a document the ingestion refuses draws its own refusal
  and not this one (`internal/api/fragments.go:258-283`).
- **An undeclared reference.** Add fragment, name `w172-ref`, layer cluster, a `KubeNodeConfig` document whose `labels` hold the
  entry `bw-w172: !bwref w172-secret`, **Save**: `PUT` of the fragment answers 422.
- **The picture:** the profile editor of a draft of cluster 2 after case C, drawn as 10.6 says.
