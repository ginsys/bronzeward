# The change workflow: from an edit to the machines, and for several clusters

| | |
|---|---|
| **Date** | 1 December 2026 |
| **Work item** | [Investigate the change workflow](https://github.com/ginsys/bronzeward/issues/1358) |
| **Contracts** | [persistence and API](../../spec/persistence-api.md) §3.1, §3.1.1, §4, §6 and §9; [compilation](../../spec/compilation.md) §6 and §7; [design](../Talos_Configuration_and_Machine_Management_Design.md) §6, §12 and §13 |
| **Decision enabled** | Which model the owner chooses for how a change is written, shared between clusters and followed. **No decision is taken here.** Nothing changes in the PoC scope, the specification or the code. |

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
**Every step count in this report is counted by reading, not run.** No fixture, browser or database run was made,
so no count, screen or refusal text here has been observed. Every size is an estimate: a rough number of changes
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
| F2 | A draft holds only its own changes. A release is built from everything already published for the cluster, with the draft's changes laid over it | PA:290-293, 1890-1896; `internal/api/pipeline.go:181-197` |
| F3 | So a published change is part of every later release. It is not copied into other open drafts: a draft entry remembers the version it was first written from, and publication refuses it if that moved | `internal/api/drafts.go:330-366`; PA:1579-1589 |
| F4 | Publication refuses stale input in four cases: a changed entry moved; an unchanged one the release uses moved; a machine's imported configuration moved; a machine was renamed | PA:1579-1612; `internal/api/publish.go:492-547` |
| F5 | A fragment or profile belongs to one cluster, or to the shared library | PA:329-331, 350-354 |
| F6 | A fragment or profile first exists, and later advances, only when a cluster publishes a draft | PA:278-284, 350-354 |
| F7 | Publishing a shared change makes that draft's cluster take it. Every other cluster takes it only through an entry in its own draft | PA:370-373, 394-397 |
| F8 | A profile names exact fragment revisions. Publication refuses a release in which a profile still names an old one | PA:302-317, 1910-1913; `internal/api/pipeline.go:437`; PA choice §17.31 |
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
   the published one is refused, PA:314-316), paste, edit, **Save** (`drafts.tsx:321, 1102-1118`).
4. Publish this draft, then **Publish**, and wait (`drafts.tsx:301`; `publish.tsx:226`). Every machine of the
   cluster is read (F10).
5. Open the release, Apply this release to machines (`resources.tsx:515`), tick the machine, **Show apply**
   (one plan; `apply.ts:135`; `apply.tsx:251`), then **Apply** (one approval; `apply.ts:163`;
   `apply.tsx:262`).

A *new* fragment for that machine also needs its assignment changed: choose the machine, rebuild its whole
selection from an empty list, Save (W1). If a selected profile names the fragment, publication refuses (F8): add a
profile entry, rebuild its whole list of fragments, Save. Whether a pasted text that already carries secret
references saves without declaring them again was not established.

**B. One profile on *n* machines of one cluster.** To change a fragment the profile names: steps 1 to 3, then the
profile entry (rebuild the list, choose the new revision), Publish, tick the machines, Show apply, Apply. The
assignments are not touched, because they select by name. 6 presses; 4 + 2*n* writes. The server applies one
machine of a cluster at a time (`words.ts:191`; ER:405-417).

**C. One shared fragment in *K* clusters.** This assumes each cluster's assignments or a shared profile already
select the name (W3).

- The first cluster: as A, with Shared (library) ticked (`drafts.tsx:1206`).
- Every other cluster: Create draft, open it, Show shared names, **Adopt** (`shared-names.tsx:122, 150`),
  **Publish**, **Show apply**, **Apply**. 5 presses; 3 + 2*n* writes.
- Ten clusters of three machines: 50 presses and 90 writes. 60 of the writes are plans and approvals; 30 create
  drafts, save or take the change, and publish.
- Which clusters are behind is listed on the shared fragment's page, which changes no cluster (`shared.tsx:133`;
  `words.ts:196`).
- A cluster's own profile that names the fragment must be saved again after each adoption (`words.ts:216`), which
  the console cannot do (W3). With a shared profile that names it, the other clusters take the profile instead.

**D. A change for several clusters that is not a shared name.** *K* times A. No record says that these are one
change; a draft's title is free text.

### 2.4 Which steps come from how records are stored

| Steps from the stored model or its rules | Steps only the console causes |
|---|---|
| Creating and naming an empty draft before anything can be written | Retyping a published name and pasting its old text (W1, W2) |
| Saving a profile again after its fragment changed. This is a chosen rule: otherwise a profile's content would change without anyone editing it (PA choice §17.31) | Rebuilding a profile's list or an assignment's selection from nothing (W1) |
| One draft per cluster to take a shared change. That each cluster reads its own difference is the owner's decision (PA choice §17.28); the draft is what carries it | Using `bronzewardctl` to select a shared name (W3) |
| Publishing in order to see the difference at all (F12) | |
| A shared fragment cannot exist without a cluster that publishes it (F6) | |

On "why does a new draft start from scratch?": the **release** does not start from scratch (F2). The draft's list
of entries is empty because it lists changes only, and the console's editor does start empty (W1).

## 3. What stays true in every model

1. **What is reviewed is what is applied.** A plan binds the exact release artifact and its digest. The server
   never builds the configuration again when it sends it, and a changed bound value needs a new plan and approval
   (ER:134-141, 198-200; D:292, 851, 907).
2. **An approval covers only what was shown.** One approval names one plan, which cannot change (ER:221-232;
   D:1053). The apply page keeps Apply off until every chosen plan's change has been read and can be shown; each
   change sits in a collapsed block (`apply.tsx:72, 210, 260-262`). The decided, not built approval across
   clusters names the exact plans shown, with one approval each (D:915; PA:339-348).
3. **No cluster gets a shared change its own plan did not show** (PA:356-366, 394-397; choice §17.28).
4. **Nobody's work is overwritten unseen:** the draft's version check on every write, the remembered version of
   each entry, and the stale-input checks (PA:1568-1612; F3, F4).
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
opens with the published text, list or selection. The person sees and chooses the draft, or confirms a new one in
the same press ([ginsys/bronzeward#1355](https://github.com/ginsys/bronzeward/issues/1355)). A draft says what
it starts from, shows which of its entries another publication has since moved, and reads with its release as one
thing: open, then published as release N
([ginsys/bronzeward#1352](https://github.com/ginsys/bronzeward/issues/1352),
[ginsys/bronzeward#1353](https://github.com/ginsys/bronzeward/issues/1353); F1). Editing a fragment that a
profile names offers the updated profiles as visible entries of the same draft. The shared page offers "take this
in cluster X", which makes a draft with the adoption entry after one confirmation. The profile and assignment
pickers offer taken shared names.

| Case | Steps | Presses / writes |
|---|---|---|
| A | Edit, choose the draft, Save, Publish, Show apply, Apply | 5 / 5 with a new draft; 4 / 4 with an open one. Nothing to find, copy or retype |
| B | As A; the updated profile is confirmed in the same draft | one more press / 4 + 2*n* |
| C | First cluster as A. Each other: Take it, Publish, Show apply, Apply | 4 / 3 + 2*n* per cluster |
| D | *K* times A | |

- **Storage, publication, review, approval, roles:** unchanged. No new API route is expected (not designed). OE
  changes with it.
- **One cluster refuses:** only its publication or plan fails. The others are untouched, and nothing records that
  a larger change exists.
- **Two people change one entry:** from two drafts, the second publication is `409 stale-input`, now announced on
  the draft page beforehand, and that person redoes the edit; nothing merges texts. In one draft, the second write
  is refused `412` and the console's conflict view applies.
- **One cluster only:** the same as today, started from the object.
- **Pages would say:** "Edit"; "Which change takes this? An open change, or a new one"; "Starts from what is
  published now"; "Changed elsewhere since you edited: publishing will be refused"; "Also update profile X, which
  uses it".
- **Size (estimate):** 4 to 7 changes.
- **What it does not answer:** adding a fragment by itself. It still exists only once a cluster publishes it.

### 4.2 Model 2: a shared fragment or profile is versioned on its own (model 1 plus this)

*What changes for a person.* "New fragment" on the list writes to the shared library: save the text, then
**publish version N**, with no draft and no cluster. A cluster takes a version through today's adoption entry in
its own draft, and its publication, plan and approval are unchanged. A fragment that holds a secret stays inside
one cluster's change (F9).

**What a version passes before it is published.**

| Check | Today |
|---|---|
| YAML syntax, reference tags and declarations, name grammar, reserved text | Run on every fragment save (CC:1544) |
| Each document loads, on its own, with the pinned Talos library, delete directives allowed; one that does not load is refused `schema-unloadable` | Run on every fragment save (`internal/ingest/identify.go:249-295`; `internal/ingest/refusal.go:30`). Which unknown fields that load rejects was not established |
| No secret reference (`library-reference`) | Run on every shared fragment save (F9) |
| A published name keeps its layer | Run on every fragment save (`internal/api/fragments.go:260-268`) |
| **Proposed:** the version declares each Talos contract (the Talos configuration version) it is written for, and is checked against the schema of each before it can be published | **Not built.** A fragment declares no contract, and the PoC compiles v1.14 only (CC:1283-1286), so with one contract this is the load check above. Whether the pinned library can check a lone patch against another contract's schema was not measured |

Not checked until a cluster takes the version: how it combines with a machine's imported configuration, whether
it overrides a value that configuration holds as a secret, Talos's validation of the whole result, agreement on
the Kubernetes version, the hostname checks, and clashes between profiles (CC §6 steps 5 to 8; PA:468-475).
This model makes no new rule about which cluster may take which version. A rule such as "only a version that
declares this cluster's contract" would be a new refusal and is not proposed.

**What the first cluster's refusal looks like** (read from the console's source, not seen). That cluster's
publication ends as failed: no release is made, the machines' Desired release is unchanged, and the draft stays
open (`publish.tsx:140`). The publication page says "The publication failed: validation-failed", gives the
reason, says "Nothing has been sent to any machine." and names the machine (`publish.tsx:31, 39, 146`).

- Where the refusal is about one input fragment, it names the fragment, its layer and its position
  (`problems.tsx:151-170`).
- Where Talos refuses the whole configuration, **no fragment is named**. The page says that the machine's
  configuration as a whole did not pass Talos's validation, shows Talos's message, and lists what the draft
  changes, here the taken version, adding that the cause may be a fragment the draft does not change
  (`problems.tsx:148`; `publish.tsx:101`).
- The way out: the published version is not edited. Someone writes and publishes the next version, and the cluster
  takes that one. Or the person discards the draft, and the cluster stays on its version. The console's Adopt
  takes the newest version only (`shared-names.tsx:61`).

**Review of a version.** Its text, its difference from the previous version, and the clusters and machines that
use the name. No effect on a machine is reviewed here, because nothing is applied here; each cluster's plan stays
the place where the effect is reviewed. No new approval record and no new role: `author` saves, `publisher`
publishes a version.

**One refusal is weaker, and only the owner can accept that.** Today a shared change becomes the library's newest
revision only through a publication, which builds it wherever the author's cluster selects it (F6, F7;
PA:474-475: a profile that no covered machine selects is not built). In this model a version can be published that
no cluster can build; the refusal moves to the first cluster that takes it. Model 2 does not work without that.

**It reopens a rejected alternative.** On 25 November 2026 the owner chose that each cluster takes a shared change
through its own draft (PA choice §17.28). One of the alternatives rejected there is "a library change in a draft
of its own, which has no cluster, no release and so no plan to review". Writing and publishing a version with no
cluster brings that back for the writing step. The chosen part, that each cluster reads the change in its own
plan, stays, and no approval covers more than before.

| Case | Steps | Presses / writes |
|---|---|---|
| A | As model 1 (a cluster's own fragment is unchanged) | |
| B | With a shared profile: save and publish the fragment version, save and publish the profile version, then per cluster as C | |
| C | Once: Edit, Save, Publish version. Each cluster, the first included: Take it, Publish, Show apply, Apply | 2 / 2 once; 4 / 3 + 2*n* per cluster |
| D | As model 1 | |

- **Storage and routes:** a shared head advances without a cluster publication (replaces F6 for shared names): new
  library routes and a new transaction, version numbers, both clients, and changes to PA §3.1.1, §5, §6 and §9.
  Adoption, plan binding and approval stay. The self-approval mark counts the revisions a draft's own entries name
  (`internal/api/approvals.go:264-267`), which includes a taken one; read, not run. Today a fragment save works
  under a claim that names a draft (PA:3416-3418); whether a save without a draft needs another was not designed.
- **One cluster refuses:** the version stays published; that cluster shows the refusal and stays on its version.
- **Two people:** both start from version N: the second save or version publication is refused as stale; nothing
  merges. Two drafts of one cluster that take it: as today.
- **One cluster only:** one more press (publish the version, then take it). The console could offer both from one
  confirmation that names both writes; they stay two writes and stop at the first refusal.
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

- Model 1 is needed whatever is chosen, and removes the retyping, copying and console detours.
- Of the three, only model 2 lets a fragment be added by itself, belonging to no cluster.
- 3a shows where each cluster stands on a shared change without a new record or any new authority.
- 3b waits until separate edits in several clusters turn out to be common in use.

Against it: short of 3b it is the largest choice; it moves one refusal later and reopens an alternative the owner
rejected; and a person with one cluster presses once more.

## 7. Questions for the owner

The page design ([ginsys/bronzeward#1357](https://github.com/ginsys/bronzeward/issues/1357)) draws the screens;
these questions are about how things work. Sizes are estimates.

### Q1. When can a shared setting be finished?

- USE CASE: You write a new time-server setting that ten clusters should get.
- A (RECOMMENDED): On its own, as version 1 in the shared library. Each cluster then takes it. Cost: about 5 to 7 more changes.
- REVERSES: On 25 November you rejected "a library change in a draft of its own": no cluster, no release, no plan to review. A brings that back for the writing step. Each cluster still reads it in its own plan.
- ONE CHECK COMES LATER: Today a shared change your cluster uses must build there before others can take it. With A, a version no cluster can build can be published.
- WHY NOT A: You can finish and announce a version that no cluster can use, and learn it only when the first cluster is refused.
- B: Only inside one cluster's change, as today. Cost: nothing more to build.
- WHY NOT B: To write a shared setting you must pick a cluster, and that cluster takes it when you publish.

### Q2. How do you see which clusters have a new version?

- USE CASE: You raised the time-server setting to version 2.
- A (RECOMMENDED): Version 2's page shows where each cluster stands, and you take it one cluster at a time. Cost: about 1 to 2 changes.
- WHY NOT A: It cannot group separate edits that you make in several clusters.
- B: You create a named "multi-cluster change" that holds each cluster's change. Cost: about 3 to 5 changes, and one more thing to keep up.
- WHY NOT B: You must create and fill it yourself, and nothing checks that no cluster is missing.
- C: Only today's list of clusters that are behind. Cost: nothing more to build.
- WHY NOT C: It does not show which clusters are waiting, refused or applied.

### Q3. Are a draft and its release one thing on screen?

- USE CASE: You published the change that onboards your cluster, and the list of drafts still shows it.
- A (RECOMMENDED): One numbered change: open, then "published as release 7". What is stored does not change.
- WHY NOT A: The command line and the API still say draft and release, so there are two sets of words.
- B: Two lists, with clearer words and links between them.
- WHY NOT B: The same work still appears twice, which is what confused you.

### Q4. What happens to a profile when you edit its fragment?

- USE CASE: Your "worker" profile includes the logging fragment, and you edit the logging fragment.
- A (RECOMMENDED): The same change offers to update the profile. You see it and may leave it out. Publishing is then refused while a machine still uses the old profile.
- WHY NOT A: You confirm one more entry for every profile that uses the fragment.
- B: A profile always takes the newest fragment. Cost: a rule and the storage change.
- WHY NOT B: A profile's content changes although nobody edited the profile.
- C: As today.
- WHY NOT C: Publishing is refused until you rebuild the profile's list yourself.

### Answered by facts, not questions

- A published change is part of what every later change starts from (F2).
- It is not copied into other open drafts. A draft that changed the same entry is refused at publication (F3, F4).
- Which draft takes an edit, and what happens with none: [ginsys/bronzeward#1355](https://github.com/ginsys/bronzeward/issues/1355) already requires that the person sees and chooses the draft, and that a new one is made only when they confirm.
- A draft becomes a release by being published, once (F1).

## 8. What runs on the fixture would add

Reading settles the choice between the models: it shows which records exist and which writes the clients send. A
run with two recorded clusters would confirm the step counts, show the real refusal texts and show W3 on screen.
It is not needed before the choice, and none was made. The work item's first acceptance criterion asks for steps
counted in such a run, so **this report does not meet it**, and the work item stays open.

## 9. Not solved here

Page design; scheduling and the apply queue; the split of an imported configuration; a preview before
publication; deleting or hiding clusters and objects; shared fragments that hold secrets; assigning a profile to a
machine that is in no cluster.
