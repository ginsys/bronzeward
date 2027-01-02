# Console pages: what each page shows, offers and says next

> The pages that replace these, step by step, are described in [How Bronzeward will work](way-of-working.md).

| | |
| --- | --- |
| Date | 1 December 2026 |
| Status | **Proposed**, except rows 1, 3, 4, 5 and 8 of section 9 and part A of row 2 (sections 5.8 to 5.10, without the entry differences), which are built ([ginsys/bronzeward#1352](https://github.com/ginsys/bronzeward/issues/1352), [ginsys/bronzeward#1353](https://github.com/ginsys/bronzeward/issues/1353)) in look C |
| Work item | [Review every console page, ginsys/bronzeward#1357](https://github.com/ginsys/bronzeward/issues/1357) |
| Reads | `origin/main` at `9452b3af` |
| Pictures | Static renders on synthetic data (a cluster "orchard" of ten machines), not the running console |

## Contents

1. [What went wrong and what is proposed](#1-what-went-wrong-and-what-is-proposed)
2. [The whole console](#2-the-whole-console)
3. [Rules for every page](#3-rules-for-every-page)
4. [From a fresh import to the first managed change](#4-from-a-fresh-import-to-the-first-managed-change)
5. [The pages](#5-the-pages)
6. [No machine-made identifier is shown](#6-no-machine-made-identifier-is-shown)
7. [Pages merged or moved](#7-pages-merged-or-moved)
8. [Removing or hiding a cluster](#8-removing-or-hiding-a-cluster)
9. [Order of the changes](#9-order-of-the-changes)
10. [The owner's remarks, by number](#10-the-owners-remarks-by-number)
11. [Questions for the owner](#11-questions-for-the-owner)
12. [Checks and limits](#12-checks-and-limits)

## 1. What went wrong and what is proposed

The owner tried the console on a ten-machine cluster on 1 December 2026. Connecting, publishing and adopting all
succeeded, and the pages did not say so: "it's hard to understand what the exact staus is of an object", "I can't
identify what is a possible next step for this machine", "id's are bw internals, should never be shown to a user",
"don't just fix each remark … create a plan for fixes … probably also designing better pages".

The pages describe what Bronzeward stores (drafts, entries, revisions, operations). A person asks four other things.
This design makes every page answer them in this order:

1. **What is this, by a name I know?**
2. **Where does it stand?** One state, as a word, an icon and a colour.
3. **What do I do next, and where do I press?** One panel, in one place on every page.
4. **If I cannot, why not?**

No state, role, approval rule or refusal changes. No page needs a new web dependency.

## 2. The whole console

### 2.1 Navigation

The groups were Inventory, Delivery and Governance, after what is stored; Fragments and profiles sat in
Inventory beside the machines. The groups below follow what a person came to do (built in
[ginsys/bronzeward#1408](https://github.com/ginsys/bronzeward/issues/1408)):

| Group | Pages | A person looks here to |
| --- | --- | --- |
| Work | Clusters, Machines, Drafts and releases, Plans, Approve plans | see where things stand and act |
| Configuration | Library | see and change what machines get |
| Records | Operations, Dependencies, Audit, Deleted clusters, Grants (admin), Recovery (admin or in recovery) | check what happened and who may do what |

Clusters comes first and is where the root address leads: a cluster is what a person connected, and its page carries
the next step. `/` keeps working and shows the cluster list (it showed the machine list until
[ginsys/bronzeward#1408](https://github.com/ginsys/bronzeward/issues/1408), which also built these groups, in this order).

### 2.2 The page, from top to bottom

Every page has the same parts in the same places. It extends the blocks of the [console layout](console-layout.md).

1. **Where you are**: a small line of links, such as Clusters / orchard / Machines.
2. **Title and state**: the object's name, its state badge beside it, secondary actions on the right.
3. **Next step**: one bar with one sentence and at most one filled button. When nothing is left to do it says so. It is
   the only filled button of the page. Forms keep their one filled button at the end of the form.
4. **Panels**: one thing each, with its actions in its band.
5. **"What is this page?"** moves under the last panel: the next step and the one-line summaries carry what the note
   carried. This changes the layout design's placement and the client contracts' §10.4 item 6; it lands with the first
   build change that moves it. The layout design's identifier line with Copy goes (section 6).

**Built (part 1, [ginsys/bronzeward#1352](https://github.com/ginsys/bronzeward/issues/1352)):** one component draws the
line, above the title and inside the page header, so it is the first link in the Tab order. The rule is one: a page whose
object belongs to a cluster, and holds the cluster's identifier, reads `Clusters / <cluster> / <section>`; this includes
the draft page, which read "Drafts and releases" alone before. The machines of a cluster link to the Machines list
filtered to it. A page that holds no cluster names its section, and an object below a section names it last: a machine's
change names the machine, applying a release or reading its rendered configuration names the release, an imported
configuration names its machine. The rules list reads `Clusters / <cluster>`, and a rule or a new rule adds
"Standing approval rules". The line never repeats the page's own title. **The top-level lists draw no line**: Clusters,
Machines, Drafts and releases, Plans, Operations, Library, Dependencies, Audit, Deleted clusters, Grants and
Recovery are placed by the sidebar; one deletion's record names "Deleted clusters", because the cluster is gone and the
record holds none to link; the Imports list is reached from the Drafts and releases page (§5.16), stays out of the sidebar and
draws no line either. The machine page's "Imports of this machine" link opens the Imports list filtered to that machine.
Entering recovery, which the shell shows at every address before recovery
is entered, is the Recovery page itself and draws none. A fragment, profile or assignment page and its revision name "Library" only,
because a revision does not carry the identifier of the object it belongs to. A page that opens
outside the shell, and the Not found page, have no line.

**A button that approves what is shown stands after it**, never above: Approve at the end of the change it approves,
Publish on the draft's Publish step, after what it publishes (ginsys/bronzeward#1542). On an apply plan the next-step bar
then says "Read the change below, then approve it" and carries no button; the draft's bar carries links, never a button that writes. Where a plan's change cannot be shown, whatever the cause, nothing is left to read below: the bar says
so, and that a warden decides whether to approve the plan without the change, or cancels it (§5.14), except a proposed
first apply that meets the conditions of the first-apply words (§5.14), which keeps its own. Where the server names the
cause (`withheldReason`), the bar says that cause (§4). This holds even when
the entries fit in view, so that there is one rule and not two. Adopt has no
per-machine difference to read, and the sentence above its button is its confirmation
([client contracts A11](../spec/client-contracts.md#14-proposed-api-gap-issues-and-downstream-refinement)). The press
stays on the draft's Publish step, because it publishes the draft as that page read it. The cluster page's bar carries a link
to the draft's own page, labelled **Review and adopt**, whose next step opens the Publish step: the link writes nothing and does not claim to.

### 2.3 Type, density and state

| Thing | Value |
| --- | --- |
| Body text | 15 px |
| Page title | 1.5 rem |
| Panel title | 1 rem, bold |
| Table text | 0.9375 rem, rows about 34 px (today 38 to 56 px) |
| Help text | 0.8125 rem, secondary colour |
| Running text | at most 72 characters wide |

A state is always a **badge: icon, word and colour together**, never colour alone.

| Badge | Meaning | Examples |
| --- | --- | --- |
| ✓ green | nothing left to do | Up to date, Done, Kept |
| ● amber | waits for a person | Imported, Open, Waits for approval, Waits to start |
| ↻ blue | waits for Bronzeward | Approved, Running |
| ! red | failed or needs attention | Failed, Changed on the machine, Outcome unknown |
| – grey, dashed edge | over or switched off | Published, Replaced, Frozen, Cancelled |

The three new colours (amber `#f5c451`, blue `#7cc4fa`, and the amber panel `#2a2310`) are opaque, as the content
policy requires. Their contrast was not measured in a browser.

### 2.4 Lists, forms and structured configuration

- **Lists**: name first, then state badge, then the facts that tell two rows apart, then the next step. Filters are
  chips with counts. A list that mixes what waits and what is over groups them.
- **Forms**: labels in a left column, fields in one column, help under the field, one filled button at the end.
- **Configuration** is shown as sections of key and value, with a secret as a badge and never a value, and the text one
  press away. It reuses the parsed view the console already draws for an imported configuration
  ([configuration editing §5](../spec/configuration-editing.md)). **That parser reads a release's redacted text
  unchanged** (row 8, `web/src/redacted-release-parse.test.ts`): each of the six redaction tokens, as a value, a key or
  part of a longer value, stays in the view. A token in a string field gives the fields of the same text with plain
  values; a token in a field the schema types otherwise or lists values for (such as `machine.type`) moves that key to
  Other settings, shown as stored. Which fragment
  set a field is **not** shown: the server does not say ([client contracts §14, L1](../spec/client-contracts.md)).
  Two limits, neither of them redaction: the contract's schema describes few keys (for `v1alpha1.MachineConfig` only
  `type`, `token`, `ca`, `acceptedCAs`, `certSANs`, `features`, `logging` and `seccompProfiles`), so the rest shows
  under Other settings as stored, with each token a badge
  ([ginsys/bronzeward#1387](https://github.com/ginsys/bronzeward/issues/1387)); and the schema is that of the cluster's
  current contract, so a release rendered under another one shows some fields under Other settings or as text. Nothing
  is dropped either way.

### 2.5 Three looks, to choose a direction

All three show the same cluster: 8 machines up to date, one plan waiting for approval, one machine frozen. The badges
and colours are the same.

**Look A: next step first.** One column, the next step directly under the title, state badges in rows.

![Look A, cluster page at 1280 px](console-pages/new-a-cluster-1280.webp)

**Look B: overview and dense lists.** Count tiles on top, a compact table with a coloured edge per row, a "To do" list
at the side. A to-do is only something that waits for a person; a freeze is a person's choice and is none.

![Look B, cluster page at 1280 px](console-pages/new-b-cluster-1280.webp)

![Look B, plans list at 1280 px](console-pages/new-b-plans-1280.webp)

**Look C (recommended): look A with counts.** A's next-step bar, and above each table the counts as filter chips.

![Look C, cluster page at 1280 px](console-pages/new-c-cluster-1280.webp)

![Look C, plans list at 1280 px](console-pages/new-plans-1280.webp)

At 1600 px: [look C](console-pages/new-c-cluster-1600.webp), [look B](console-pages/new-b-cluster-1600.webp).

Look C is recommended: it keeps the sentence that says what to do where the eye starts, which was the owner's
complaint, and answers "is anything wrong?" with one line of counts that also filter. Against it: it shows fewer rows
at once than B, and its counts are smaller and easier to pass over than B's tiles. The other pictures use look C.

## 3. Rules for every page

- **Names, never identifiers** (section 6). Where a name is missing, unsafe or may be secret, the page shows what kind
  of thing it is and what tells it apart: "Untitled draft" with its cluster and revision, "(name not shown)", "a person
  with no name on record", or, where even the kind is not known, "a person or service not named". Never the identifier
  in its place.
- **A revision has a number.** "time-servers revision 2". Revision lists and revision bodies serve it as a `number` field on
  `GET /fragments|profiles|assignments/{id}/revisions` and `GET /{fragment|profile|assignment}-revisions/{id}`, from API
  revision 31 ([persistence and API §3.1](../spec/persistence-api.md); [ginsys/bronzeward#1353](https://github.com/ginsys/bronzeward/issues/1353)).
  From API revision 33 a body that names a revision by its identifier serves its number beside it: a head body as
  `revisionNumber` (fragment, profile and assignment heads), a release's source and a draft's source entry as `number`, and
  the revision bodies as `number`. A page that holds only a revision's identifier, where no such body is at hand, reads that
  revision once; a client that read each revision one by one to say "revision n" would cost a read per revision shown, which
  is why the bodies carry it. A head's `headRevision` is not this number: it counts the publications that moved the head, so
  it can read 1 for a name saved twice before its first publication. It stays what writes and the draft page compare
  (section 5.9) and is never shown as a revision's number. The draft's own counter, an adoption's counter and the timeline,
  plan and baseline counters are no revision's number either, and keep their words.
  Releases, plans and approval rules get no number: what they do, the machine or cluster, and the date and time name them.
- **A drawn action a person may not press** stays where it is, disabled, with the role that may: "Needs warden". The
  next step bar then says who acts: "Waits for a publisher". The console judges a control on the cluster of its object:
  the roles held on the whole installation and on that cluster count, and a role held on another cluster does not, so
  that a grant of named clusters is used where it is given and a control is disabled where it is not. An act that needs the
  role on the whole installation (writing the shared library, publishing a draft that holds a library entry, creating or
  discovering a cluster) is judged on the installation. A control with no cluster yet, such as a list's entry button
  ("Create draft", "Add machine", "Start import"), is offered for a role held on any cluster; the form it opens judges its
  submit on the cluster chosen in it. A control whose object's cluster is not read yet is judged as that entry button
  is. The server stays the boundary and refuses in words what the console offered. This is for controls only: a read that
  a role decides, such as the Talos access sign, still needs the role on the whole installation.
- **Empty** says what is missing and offers the action that fills it. **One machine** and **ten machines** use the same
  table; counts and sentences are written for one and for many ("1 machine is", "9 machines are").
- **Change model.** Pages marked **[model]** may change with the choice made for
  [ginsys/bronzeward#1358](https://github.com/ginsys/bronzeward/issues/1358) (drafts, releases, several clusters). They
  are designed here for today's model.
- A disabled, empty or refused state keeps the sentences the console has today unless this document replaces them.
- **Rows that say the same thing are one line** with a count, and the list is one press away: "10 machines:
  configuration imported, adopted now". It applies to a published draft's machines, a release's applied machines and a
  dependency's "needed by". A cluster's machine table is the list itself and stays.

### 3.1 The words that stay

Each of these stays in the console, and the page shows its sentence where a person first meets the word.

| Word | The sentence shown at its first use |
| --- | --- |
| Adopt | "Adopting records what a machine runs now as its starting point. Nothing is sent to the machine." |
| Up to date | "The applied configuration matches the selected release's, and no change made on the machine is open." |
| Release | "A release is the finished configuration of a cluster's machines, built by publishing a draft." |
| Plan | "A plan is one action on one machine. Nothing runs until it is approved." |
| Draft | "A draft collects changes to one cluster. Nothing reaches a machine from a draft." |
| Layer | "The layer decides which fragment wins where two set the same value." |
| Contract | "The Talos version family this cluster's configuration is written for." |

Each sentence is a short wording, not the rule. The rules are in the specifications
([compilation](../spec/compilation.md), [execution and recovery](../spec/execution-recovery.md),
[persistence and API](../spec/persistence-api.md)), and the change that adds a sentence to a page checks it against
them.

**Plainer words.** "Up to date" replaces "In step", which an earlier cut of this design used. For "adopt" the plainer
words are **"start managing"**, the owner's own; the design keeps "adopt", because the command line, the API and the
specifications use it, and asks (section 11, question 5). "Committed" is not shown: a plan shows what its operation
did.

## 4. From a fresh import to the first managed change

After connecting, publishing and adopting, the owner had the cluster imported, wanted to start managing it, and asked
what to do. No page says. The cluster page gets, for its first time, a **path strip** and the **next step** bar; each
machine page gets the same line for its machine.

| Stage | What the page says | Where the person presses |
| --- | --- | --- |
| 1. Connected, imports running | "n of m imports are stored. The rest are still reading." | the import that waits |
| 2. Imported, not managed | "Bronzeward holds the configuration of all 10 machines in the draft “Onboard orchard”. Adopting records what each machine runs as its starting point. Nothing is sent to a machine." | **Review and adopt**, then on the draft **Adopt these machines** |
| 3. Adopted (the strip names it **Share settings**) | "Bronzeward records what each machine runs. Adopting sent nothing. Split what you imported into shared parts: what several machines repeat becomes a fragment, and the rest stays on each machine. Or create a draft and add a fragment yourself." With one machine: "Bronzeward records what each machine runs. Adopting sent nothing. No release of this cluster uses a fragment yet. What you add is a patch on top of each machine's imported configuration. One machine has nothing to share with another." | **Split what you imported into shared parts**, which opens the proposals page (§5.11 of the operator experience specification); with one machine **Create draft** (**New fragment** once row 6 of section 9 lands). **Create draft** stays the second choice in the page's list of drafts |
| 4. Draft open | "Add a fragment and give it to the machines that should get it, then publish. Publishing sends nothing to a machine." | on the draft: **Add fragment**, **Add assignment**, then **Publish this draft** |
| 5. Released, not applied | "Read what each machine would receive, then apply. Nothing reaches a machine until a plan is approved." | **Apply to machines** |
| 6. Up to date | "On all 10 machines the applied configuration matches the selected release's, and no change made on a machine is open. Nothing is left to do." | nothing |

An adopted machine for which the server answers `pendingConvergence` true does not read as up to date, and, while
Applied is still the adoption of its selected release, no page calls it not applied or draws Apply as the filled step
([ginsys/bronzeward#1683](https://github.com/ginsys/bronzeward/issues/1683)). Its badge reads "Adopted", and the
sentence under it follows the server's answer. Where `formOnly` is true: "Same settings; the first apply replaces the
node's own text." Where it is false: "Adopting sent nothing. The release's configuration may differ from what was read from
the machine." (false also where the comparison could not decide). What the two answers mean is in
[persistence and API §9.3](../spec/persistence-api.md). On the draft and the release such a machine reads "adopted"
with that sentence, the steps read **Approve** and **Applied** "not needed", and the next step is the cluster's page;
beside applied machines both are counted ("1 applied, 9 adopted"). A machine whose release is not applied wins over
both, as before. The apply page stays reachable by an outlined control and says that adopting sent nothing to the machines.
Row 5 above is for a release published after the adoption, or over an applied machine.

**When the strip is shown.** The strip is for a cluster's first time. It shows on the cluster page while the cluster has
at most one release whose `sources` include a fragment, read from the releases the page reads anyway
(`GET /releases`, by `cluster`). Onboarding creates no fragment (stage 3), so the release of the first change is that
one, and the strip stays through stages 5 and 6. With a second such release the strip is gone and the page has the
next-step bar and the counts. Releases are not deleted, so it does not return. The count does not tell why a release
names a fragment: a warden who adopts another machine after fragments exist can publish one that does, which counts
too and can end the strip before the first change is applied, and a first change that uses no fragment does not count.

A later draft shows its own four steps, **Change, Publish, Approve, Applied**: Change and Publish from the draft's
`state`; Approve and Applied from the release built from it (`GET /releases`, by `draft`), read for each machine of the
release from `GET /machines/{id}/position` ([persistence and API §9.3](../spec/persistence-api.md)). For each machine
the first line that holds gives its reading, so a running operation comes before every other:

1. **Running:** `operation` is set and its plan (`GET /plans/{id}`) names this release; with the state `unresolved` it
   reads "Outcome unknown". This holds also after a later publication has selected another release. An operation for
   another release changes none of the lines below.
2. **Approve:** `plan` is for this release. A proposed plan, or an approved one whose `approvalCurrent` is false (its
   approval is from an earlier epoch, as after a restore), waits for a person. With `approvalCurrent` true it is
   approved.
3. **Replaced:** `machine.desired` is another release. What else the machine runs says nothing about this release's
   steps.
4. **Changed on the machine:** `machine.openDrift` is set.
5. **Applied:** `machine.pendingConvergence` is false and `machine.applied.release` is this release. Where it names
   another release, the machine reads "Nothing to apply": what is applied already matches what this release gives it.
   The same release identifier alone is not enough: after an adoption it can match while the release's configuration is
   not on the machine.
6. **Adopted:** nothing is applied but the adoption of this release, and `machine.pendingConvergence` is true. It
   reads "adopted" with the sentence above: adopting sent nothing, and no step waits for a person.
7. Else the release is not applied yet, and no plan for it waits.

A machine with no selected release (`machine.desired` null, something else applied) reads "without a selected release",
after lines 1 to 4 (a running operation, a plan for this release, another release selected and an open change on the
machine all come first) and before line 5. The server makes no apply plan for it. The draft's steps read, in this
order: both **Approve** and **Applied** read "not read" while the release, any machine's position or the plan of a
machine's operation was not read;
**Approve** is current while any machine waits for approval, has a release not applied yet or is not adopted yet; else
**Applied** is current while any machine is applying, has an unknown outcome, is approved or has an open change; else,
where at least one machine is without a selected release (the others applied, replaced or needing nothing), **Approve**
shows as waiting for a selected release and **Applied** as later, with no step current; else, where a machine reads
adopted, **Approve** and **Applied** read "not needed", with no step current.

The stage 3 sentence rests on the [compilation specification](../spec/compilation.md) ("The first composition input
is the machine's import base"), which also says what a fragment may not override.

Two things the apply step must say before the first press:

- The apply step shows what the plan says: where `withheld` is true, that the difference cannot be shown; where
  `fromFormOnly` is true, the difference and the line that the apply removes the comments. The design promises neither
  in advance. When the server withholds a difference is in
  [operator experience §5.3](../spec/operator-experience.md). **From API revision 38 the server names the cause**
  (`withheldReason`: `hidden`, `no-redacted-form`, `pending-convergence`, `unpairable`), and the apply step and the plan
  page's next step say that cause and no other, from the plan alone: no machine or position read decides the words
  (the bar reads the machine only for its name, which the page's title already reads).
  `no-redacted-form` says no redacted form exists of one of the two releases, `unpairable` that one of the two
  configurations does not parse or holds an alias so they cannot be compared, `pending-convergence` that the machine still
  runs the configuration read from the node and later differences may be shown once the first apply has converged, and
  `hidden` that a warden hid a stored copy; the first two add that nothing will make the difference readable. A plan
  bound to a drift record keeps the ordinary words for `pending-convergence`, since the machine drifted and "its first
  apply" would misdescribe it. A plan that carries no reason (an older server, or a plan stored before revision 38) or a
  value this client does not know keeps the words and the reads described next. For an adopted machine whose first apply has not converged
  (`applied.source` is `adoption`, `pendingConvergence` is true and no change on the machine is open), where the server
  withholds the difference of an apply plan that reverts no open change and has not hidden it from this reader
  (`hidden`), the page says the difference cannot be shown because the machine still runs the configuration read from
  the node, and that later differences may be shown once the first apply has converged; the plan page's next step says
  the same for a proposed plan. Convergence does not promise it: a first apply of a release with no redacted form
  leaves later differences withheld too. A difference the server shows (in form only, say) is drawn as it is. One hidden
  from this reader keeps the page's words for that cause in the change panel. One of a plan that reverts an open change
  (bound to a drift record) has no words of its own there: the panel says only that the change cannot be shown, and the
  apply step does not give it the first-apply sentence. Nor does a second proposed plan on a machine while an apply
  operation holds the machine's scope: the first apply is then being performed, and that plan is not it. The plan page
  reads the machine's position to tell the two: it draws no next step for such a plan until that read has answered, and
  where the read failed it gives the ordinary words, never the first-apply sentence. On the plan page
  every withheld difference that is not that first apply, whatever the cause, makes the next step
  say that nothing is left to read below and that a warden decides whether to approve the plan without the change, or
  cancels it; an approved plan that waits
  for approval again says the same in its own words and never the first-apply sentence, which is for a proposed plan.
  Show apply does not tell the two states apart: it gives such a plan the first-apply words too. The page states the
  machine's state, because the plan does not say why it withholds.
- A control-plane machine carries the warning the apply page already has.

After stage 6 the bar reports what is new: "2 machines were changed on the machine: adopt or revert" or "1 plan waits
for approval". Turning the imported configuration into fragments is what stage 3 leads to after adopting
([ginsys/bronzeward#1541](https://github.com/ginsys/bronzeward/issues/1541)), and a link in the page's header,
**Share settings between machines**, offers the same page once two of the cluster's machines have a release applied; it
opens the proposals of shared fragments ([ginsys/bronzeward#919](https://github.com/ginsys/bronzeward/issues/919),
[operator experience §5.11](../spec/operator-experience.md#511-sharing-settings-between-machines)). The header has
no link where the bar already opens that page, the strip keeps its six stages (the third reads **Share settings**), and a
person without `author` sees the bar's button and the link off with "needs author".

**Reads, no new route, and their cost.** For ten machines the new cluster page sends a warden **15 requests** while
there are at most 50 drafts and 50 releases (14 to anyone else, who is asked nothing about Talos access): the cluster,
its Talos access, the machine list, **one position per machine (10)**, the drafts and the releases. It reads no
fragment or profile list: what stage 3 says comes from the releases' `sources`. The page before it sent four: the
cluster, its Talos access, the machines and the drafts. Drafts and releases have no cluster filter, so the page reads every page of both, 50 to a page across all
clusters: each further 50 of either adds one request. A cluster filter on those two routes would save nothing at this
size, and one request per further 50 records of other clusters later. The ten position reads are the large part; a
cluster-wide position read would be a later API change and is not asked for here.

Other pages that read per row, with ten machines: the Library reads the item of each shared fragment, for the profiles
that hold it, and one adoptions read for each shared fragment and profile (each further page of it adds one); Plans reads one
operation per committed plan row; Dependencies one release list per dependency; the machine's configuration sections
one release review. A published draft's four steps and its release page's state on machines read one position per
machine of the release (10 for ten machines), and one plan per operation in flight.

![First state: freshly imported](console-pages/new-cluster-imported-1280.webp)

![Last state of the first time: up to date](console-pages/new-cluster-in-step-1280.webp)

Today, the same cluster:

![Today's cluster page](console-pages/today-cluster-1280.webp)

## 5. The pages

Each section: **who** comes and why; **shows**, in order; **states**; **actions** with their role; **next** step;
**empty / one / ten**; **wrong today**.

### 5.1 Clusters: `/clusters`, `/`

- **Who:** anyone, to find a cluster and see whether it needs them.
- **Shows:** name, state badge (the worst of its machines, except that a machine whose position was not read comes
  first, as in the next-step bar: "1 not read", also where another machine changed on the machine, whose count the
  cluster page still shows), machines (count), next step, Kubernetes endpoint.
- **Actions:** Connect a cluster (warden, filled), Enter a cluster by hand (warden).
- **Empty / one / ten:** "No cluster yet. Connect a cluster with its talosconfig." / one row; the root address may go
  straight to it later, not decided here / ten rows.
- **Wrong before [ginsys/bronzeward#1408](https://github.com/ginsys/bronzeward/issues/1408):** a Talos cluster ID column, no
  state, nothing says which cluster waits.
- **Built ([ginsys/bronzeward#1408](https://github.com/ginsys/bronzeward/issues/1408)):** the list reads Cluster, State,
  Machines, Next step and Kubernetes endpoint, with no contract and no Talos cluster ID (the contract stays on the cluster's
  page). State and Next step come from the cluster page's own code, `cluster-state.ts`: the state is the badge the cluster
  page shows beside the cluster's name, and the step is the first sentence of the cluster page's next-step bar, or "Nothing
  to do" where that bar says the cluster is up to date. A cluster with no machine reads "No machine recorded" and "Connect
  with a talosconfig, or add one." A row fills as its own machines answer, and a machine whose position was not read is
  counted as not read in its own cluster's row only, as on the cluster page. Where the drafts or the releases could not be
  read, every row keeps its state, count and endpoint, and its step says which read failed, as the cluster page's bar does;
  a machines read that failed shows no row, because the count needs it. `/` shows this list, Clusters is the current
  page there, and not found says "Start from Clusters." (§5.25).
- **Known limit, and its cost:** the state and the step need each machine's position, which only
  `GET /machines/{id}/position` gives, so the list reads one position for each machine of each cluster row it draws, beside
  one read of each list: the clusters, the machines, the drafts and the releases (50 to a page; a further page is a further
  request). The clusters are read a page at a time (Show more), and a row reads its own machines' positions when it is
  drawn. The table is drawn once the machines, the drafts and the releases are read, as the cluster page waits for the same
  three, so a first read of one of them that fails shows that failure in its place.
  Three clusters of ten machines cost 34 requests (with one page of each list); a hundred machines in one cluster cost at
  least 105, 100 of them positions. It was chosen over a badge drawn from the machine list's own fields, which would
  disagree with the cluster page where a plan, an import or an operation is under way. The time to a filled list is
  measured in the fixture run and recorded on the pull request. A cluster-wide position or summary read would be a later
  API change and is not asked for here.

### 5.2 One cluster: `/clusters/{id}`

- **Who:** the person who connected it; the home page of their work.
- **Shows:** path strip (first time only, section 4) and next step; counts as filter chips; Machines (name, role,
  address, state, release applied, next step); Open drafts; "About this cluster" (endpoint, contract, Talos access
  sentence) last.
- **States:** the six stages of the first time; after it "n up to date", "n wait for approval", "n changed on the
  machine", "n frozen", "recovery".
- **Actions:** the next step's button; Add machine (warden); Create draft (author); Changes; Standing approval rules;
  Administrator access: Download talosconfig and Download kubeconfig (warden).
- **Empty / one / ten:** "No machine recorded. Connect with a talosconfig, or add one." / one row / ten rows.
- **Wrong today:** a count sentence with overlapping states, a Node column, no next step. **[model]** (open drafts).
- **A plan held by a node name** is named as such in the row of a machine whose state reads Approved, with a link to
  the machine, and in the next-step bar where the bar is about approved and running plans (a state that comes first in
  the bar's order takes the bar). The machine's page carries the wait's own line
  ([client contracts A9 item 8](../spec/client-contracts.md#14-proposed-api-gap-issues-and-downstream-refinement)).
- **A drafts or releases read that failed** keeps the machines table, the state badge and the counts, which need neither
  list. The next-step bar names no step and says which read failed ("The releases of this cluster could not be read, so no
  step is named for the cluster."), the strip is not drawn, a release applied that the releases read did not return is named "a release not read", and the
  failure is shown above the table. A machines read that failed still shows no table.
- **While it loads** ([ginsys/bronzeward#1773](https://github.com/ginsys/bronzeward/issues/1773)): until the lists and
  the machines' positions are read, the bar says "Reading the next step.", the strip, where the lists say it is shown,
  has no stage, and the panels are not shown; a line says what is being read. The panels also wait for the read of the
  machines that leave a Kubernetes image unnamed, because its note stands above controls: that read ends when it is
  answered or fails, and a server without the route is not asked. So no button under the bar is offered
  before its place is final. Once shown, the panels stay through a later read, and the note keeps what it said until
  that read ends. A list read that failed ends its own wait
  only: the panels still wait for the other lists. A machines read that failed shows them, with no bar and no strip. For a warden, "Administrator access" and what stands under it are also not shown until the
  Talos access read above them has ended, a failed read included; the line says that it is checking.
- **A read again** of the machines' positions is used only once every one of them has answered, a failed read counting
  as not read: no answer of an unfinished read is shown beside older ones. A list that shows more rows ("Show more")
  keeps the answers it has and reads only the positions it has none for, those of the new rows and of any row whose read
  is still out: the rows already shown keep what they say while the others are read. A release's state on its machines
  needs only its own machines' positions, and the plans their operations name: a machine that has not answered holds
  back no other release.

### 5.3 Add a cluster: `/clusters/new`, `/clusters/onboard`

- **Who:** a warden bringing a cluster in.
- **Shows:** the two steps of Connect a cluster as today; at the end of the run: "Onboarded. Open the cluster to see where
  its machines stand. Review what was imported in the draft X, or see the machines." The sentence claims nothing of what comes
  next: the cluster page reads current state and says there (section 5.2) what the next step is, or that it names none; a run
  that recorded no cluster leaves the first link out.
- **Actions:** unchanged.

### 5.4 Machines: `/machines`, `/assignments`, `/machines/new`

- **Who:** anyone looking for one machine, or comparing them across clusters.
- **Shows:** name, cluster, role, address, state badge, release applied, **profiles**, next step. The columns Node,
  Desired, Observed leave the list; the machine page has them.
- **Actions:** Add machine (warden), Connect a cluster (warden). Add machine is one form, unchanged.
- **Empty / one / ten:** "No machine yet. Connect a cluster." / one row / ten rows, filtered by cluster and state.
- **Wrong today:** release titles repeated twice a row; "Differs in form only (comments and encoding)" as a state.

### 5.5 One machine: `/machines/{id}`

- **Who:** anyone asking "what does this machine run, and what should happen to it?"
- **Shows:** state badge; next step (from `position`, as today, in words that name the object); **What this machine
  gets** (imported configuration, profiles, fragments, with revisions); **Configuration it would receive** as sections
  with the text one press away; Now (applied, selected, last read, address, platform); History (timeline). Freeze,
  Rename and Change endpoint are secondary actions in the header.
- **States:** Not imported, Importing, Imported, Adopted, Release not applied yet, Waits for approval, Waits to start,
  Approved, Applying, Up to date, Changed on the machine, Frozen, Outcome unknown, In recovery.
- **Actions:** the next step's button; Edit what it gets (author); Freeze (author) / Unfreeze (warden); Rename, Change
  endpoint (warden); Import again (warden).
- **Wrong today:** four sentences of status text, an observations table of identifiers, the configuration only on a
  release's page, no link to its assignment.
- **Built (row 8, the configuration part):** the panel **Configuration it would receive** stands under the next-step bar
  and shows the redacted configuration of the machine's Desired release as sections of key and value, each secret a
  badge, with **Text** one press away and a link, **Open the full review**. It is read once for a Desired release and
  again when the page reads again, never for a poll tick, so a read that gave no answer shows its failure until the
  page reads again. With no Desired release it says so; a hidden or withheld
  review is its own state. "What this machine gets" (row 6) and the rest of the page are not built; the observations
  table stays, without identifiers.
  **Edit what it gets** (row 6) stands outlined under the next-step bar and opens the choice of the draft; it does not
  show what the machine gets today.
  ([1280 px](console-pages/built/config-machine-1280.png), [1600 px](console-pages/built/config-machine-1600.png))

![A machine: what it gets and the configuration as sections](console-pages/new-machine-1280.webp)

![Today](console-pages/today-machine-1280.webp)

### 5.6 A change made on the machine: `/machines/{id}/drift`

- **Who:** a person deciding what to do about a difference.
- **Shows:** since when; that the difference is shown only after an import for adoption; three choices side by side as
  today, each with its role and what it sends.
- **Actions:** Freeze, Adopt (import for adoption, warden), Plan revert (publisher). No filled button: they are equal.
- **Empty:** "No change made on the machine is open. Nothing to do." **Wrong today:** little; names and no `code` line.

### 5.7 Drafts and releases: `/changes`, `/drafts`, `/releases`

- **Who:** an author or publisher looking for work in progress, or for what was published.
- **Shows:** Drafts with chips Open (shown first), Published, Discarded, and cluster: title, cluster, state, what it
  holds, next step. Releases: title and time, cluster, who, machines, **state on machines** ("9 applied, 1 waits",
  "Replaced"), Apply.
- **Actions:** Create draft (author, filled).
- **Empty / one / ten:** "No open draft." / one row / ten rows.
- **Wrong today:** published and open drafts in one list with an identifier column; releases carry no state. **[model]**
- **Built (part B of row 2), and where it differs from the text above.** The next step of an open draft reads "Add an
  entry", "Review and adopt" or "Publish it" ("Review and adopt" only where an imported machine of the draft has nothing
  applied, "Reading" while the machines are read); a published one reads "Became" and its release, once that is found. The
  draft list reads every release only while the Published drafts are shown. The release list is read a page at a time, and the positions read are those of
  the machines of the releases shown. Its state is the machines' readings in the order a person acts, "Replaced" once
  every machine's reading is "another release selected", or "Not read". **Apply** is offered where a machine reads not applied yet,
  else the cell is a dash.

![Drafts and releases](console-pages/new-changes-1280.webp)

### 5.8 Create a draft: `/drafts/new`

- Unchanged form (cluster, title). It adds one line: "A new draft starts from what is published for the cluster. It
  changes only what you add to it." **[model]** Built: the line ends the page's note.

### 5.9 One draft: `/drafts/{id}`

- **Who:** an author collecting a change; a publisher; anyone asking "is this done?"
- **Open:** state "Open, not published"; the draft's four steps, whose first two are links to their pages; the next
  step, "Read what this draft changes on the Change step, then publish it on the Publish step"; Entries, a short list
  with each entry's name, kind, where, which machines it reaches and what it changes, and one **Open** link to the
  entry's own page. The rest is a page of its own, each with "Back to the draft" at the top
  ([ginsys/bronzeward#1542](https://github.com/ginsys/bronzeward/issues/1542), below): each entry's editor; on the
  Change step **its difference against the published text** (an imported configuration's only as below), the reach of
  the shared entries and Shared names; on the Publish step Adopt these machines, **Pins this draft leaves behind**
  (only where a fragment the draft saves is pinned at an older revision by a cluster profile), **Publish this draft**
  (publisher) and, last, Discard. An entry another publication changed since says so
  ([ginsys/bronzeward#1355](https://github.com/ginsys/bronzeward/issues/1355)), in its row.
- **The difference** is made by the client, which holds both sides. The draft's side is the entry's `revision`, read
  as the editor reads it (`GET /fragment-revisions/{id}`, `web/src/drafts.tsx:1030-1036`). The published side is the
  head's current revision (`GET /fragments/{id}`, then its revision, as "Revert to base" does,
  `web/src/drafts.tsx:1135-1139`); profiles and assignments have the same routes. All five roles may read them
  (`api/openapi.yaml`, `x-bronzeward-roles` of the three `-revisions/{id}` routes), so nobody sees one side only of a
  fragment, profile or assignment; the
  texts are the server's sanitized ones and keep their notice. An entry's `base` is a value of the head's
  `headRevision`: where
  `headRevision` differs from it, the page says the published text has moved since the draft started and compares with
  what is published now. A new entry has no published side, a removal no draft side. What each machine would receive is
  not shown before publication ([ginsys/bronzeward#1731](https://github.com/ginsys/bronzeward/issues/1731)).
- **An imported-configuration entry** is not one of those three. It has no published side, and its text comes from
  `GET /import-base-revisions/{id}/document`, which only some authors may read
  ([persistence and API §9.2](../spec/persistence-api.md)): any author for an import read from a node; for an imported
  file only its author, who continued it after review; and once the copy is hidden, only those also permitted to read
  it (§3.2.1). Opening the draft loads none of that text. To a person who may read it the entry offers **Open**, which
  shows the protected document with its notice, under the rules for protected documents
  ([configuration editing §5](../spec/configuration-editing.md),
  [client contracts §11.4](../spec/client-contracts.md)); the whole document is its difference. To anyone else the
  entry shows that it exists and who may read it.
- **Holding imports not adopted:** where an imported machine of the draft has nothing applied
  (`GET /machines`, `applied` null), the next step is **Adopt these machines** (warden on the draft's cluster), which also
  publishes, and Adopt takes those machines only. While the draft is open and holds a library entry, publishing needs a publisher of the whole installation too,
  and the button is disabled with "Needs publisher" without it.
- **Holding imports of adopted machines** (an accepted split): "Open, not published", **Publish this draft** filled, and
  no Adopt ([ginsys/bronzeward#1683](https://github.com/ginsys/bronzeward/issues/1683)). While the machines are read the
  bar says so and offers no step, and the Publish step draws neither panel; where they could not be read, or the list lacks one of
  the imported machines, Adopt stays offered beside Publish, and the bar, the list and the Publish step say that adoption
  was not read.
- **Published:** "Published <date>". The bar says which release it became and what is left: "Nothing is left to do here",
  the cluster's page where its machines were adopted, or the release where a machine is not applied yet (Apply is
  there). A sentence under the title says the draft is closed. "What it
  did": machines grouped by what happened and their state now, with the list one press away. No add, publish, adopt or
  discard. A machine of the draft that is still not adopted keeps Adopt, with the reason.
- **Discarded:** "Discarded <date>. Nothing from it was published."
- **Absent actions:** empty draft, "Nothing to publish: add an entry"; role, "Needs publisher".
- **Release link:** `DraftBody` names no release; the page finds it in `GET /releases` by `draft`.
- **Wrong today:** a published draft lists its entries as if pending and still offers "Adopt these machines"; the state
  line speaks of revisions 23 and 24. **[model]**
- **Built (part A of row 2), and where it differs from the text above.** Since ginsys/bronzeward#1542 the two bullets below
  describe the page as built before it: Publish and Discard, and the entries' differences, are no longer on the draft page
  but on its Publish and Change steps (see "Pages of the draft" below).
  - The page has the state badge, the four steps, the next-step bar, Entries (open) or "What it held" (published,
    discarded; closed by default, read only), "What it did" for a published draft, Publish this draft as a panel after the
    entries, Discard last and the note last. The state line shows no revision.
  - **The entries' differences** (part A2) are a panel under Entries, "What this draft changes", so the table stays
    one line per entry; an overtaken entry is marked in both. An imported configuration is not in it. A head is read
    once with each read of the draft. The list of adoptions leaves out a name the cluster stopped following while the
    server keeps its counter, so the page says it could not tell for an entry written over such a counter.
  - **Discarded** reads "Discarded. Nothing from it was published." with no date: `DraftBody` carries no date of a
    discard (an API limit). **Published** takes its date from the release.
  - **The release link** is found by reading the pages of `GET /releases` in turn, which has no filter, and the search
    stops at the first page that names the draft. A draft whose release is far back reads more pages, and where a page
    cannot be read the page says "The release was not read." and claims no step past Publish.
  - **An imported configuration** shows no text on this page. Under the entries it says who may read one, from persistence
    and API 9.2 (`GET /import-base-revisions/{id}/document`) and 3.2.1 ("The stored copy"): "Authors read an import taken
    from a node. An imported file is read only by the author who made it and continued its review. Once a warden hides a
    copy, only a warden or an admin reads it, and a file only if its author is one too." The import's summary does not say
    whether it came from a node or a file, so the sentence is general and no entry claims more.
  - **Adopt** is the one filled button of an open draft that holds an import of a machine with nothing applied (Publish is then outlined); a published
    draft keeps it only for a machine of its imports that records nothing applied, or whose position was not read, with the
    reason; the next step for a machine with nothing applied is to adopt it, never to apply (the server refuses an
    apply-config plan there), and a discarded draft offers no Adopt. Adopt and Publish write
    under one ETag of the draft, so one guard of the page lets one of them start, and each is off, with a sentence saying why,
    until every write the other started is settled or dismissed (a write of unknown outcome holds it). A write that moves
    the ETag, also a repeat, has the page read the entries again before Publish may send. A second press of Adopt before the
    page renders again is held by the panel itself, so two presses start one flow. The server holds the draft for as long as
    a publication of it is queued or running, so the page also reads the queued and then the running publish operations (the
    operations list, which has no filter by draft) and keeps those of this draft: on a page opened again, both buttons stay
    off, with one sentence saying a publication has not finished. While one is listed the page reads the list again two
    seconds after each read has settled, so the server's record ends the hold, whoever followed the publication and whether or not
    a read of its progress failed, and the page then reads the draft again, which may now be published. Neither button is
    offered until the list has answered once; where it cannot be read the page cannot tell and offers both buttons, and the
    server's refusal says why a write is not taken. The page does not follow the progress of a publication it did not send.
    A write of an adoption without a known outcome still keeps Publish off
    ([ginsys/bronzeward#1402](https://github.com/ginsys/bronzeward/issues/1402)). The server's own refusals are what
    protect the draft.
  - **Pins this draft leaves behind** ([ginsys/bronzeward#1444](https://github.com/ginsys/bronzeward/issues/1444)). A
    cluster profile pins fragment revisions, so saving a fragment does not move any pin, and the server refuses the
    publication after its 202 ("not the revision the draft leaves", §5.10). The issue leaves two ways open, and this is
    one design for both: before Publish the page lists each such profile and offers the move in one press, so one panel says
    which pin stops the publication and fixes it. Each entry reads "Profile <name> pins revision n of the fragment <name>.
    This draft saves revision m, so Publish is refused …", with one button, "Move the pin to revision m", whose press saves
    that profile into this draft with only that pin changed, in its place in the list. The profiles looked at are the ones
    the server checks (`checkSelections`): the cluster profiles this draft saves, which end the sentence "until the pin
    moves", and the cluster heads that an assignment of a machine of the cluster selects (the assignment as the draft leaves
    it). The page cannot read which machines a publication covers (a machine is covered when it has an import base after
    the draft), so for the second kind the sentence ends "while a machine this release covers selects the profile". The
    reads are `GET /profiles`, `GET /assignments`, `GET /assignment-revisions/{id}`, `GET /profile-revisions/{id}` and
    `GET /fragment-revisions/{id}`, made again with each read of the draft and of the page. A pin whose fragment name cannot
    be read, or a read that answers without its list, is said not to be checked, with a button to read again, never taken
    as clean. A profile that is shared or detached (the draft's copy beside the removal of its shared name), a fragment
    the draft removes and a pin that is older for a reason this draft did not cause keep what they have: the refusal
    sentences of §5.10 and no entry here. The server checks every pin of the profile it is sent, so a profile with
    several stale pins is one entry with one sentence per pin and one press, "Move the pins to revision m and revision
    k", that moves them together. The press asks for no typed value. It is off while a publication or an adoption of
    this draft runs or is not yet known not to run, and while the pins are being read again for the draft as it now
    stands, so that a list read before another change to the draft is never sent.
  - The page's own parts and every link under it show no identifier, also as hover text or where a name is not read: a link
    has no title attribute, and a name that is not read says "name unavailable". The embedded editors show a pinned revision
    as "revision n" (the number the pin's own entry or head carries, else the revision read for its name), and one whose
    number is not read as "a revision" ([ginsys/bronzeward#1353](https://github.com/ginsys/bronzeward/issues/1353)). A
    write conflict says "Someone changed this draft.", with no counter, and an entry that changed against its base says
    "changed": the base counter it compared is not a revision's number.
  - The "Rendered configuration" panel is gone: a machine's configuration exists only in a release.
- **Pages of the draft** ([ginsys/bronzeward#1542](https://github.com/ginsys/bronzeward/issues/1542)). The draft page is
  a short list; each entry editor and each step has its own address, so the leave guard, which compares addresses,
  asks about unsaved text when a person moves between them, and each page starts with **Back to the draft**.
  - `/drafts/{id}` is the list. Its Entries table reads Name, Kind, Where, **Machines**, What changes and an **Open**
    link, an entry's row ending where its editor is not offered (an adoption). The Add fragment, Add profile and Add
    assignment buttons go to the blank editor of that kind. The next step and the strip's first two steps link to
    the pages below. A closed draft keeps the four columns it had, in "What it held".
  - `/drafts/{id}/fragment`, `/profile` and `/assignment`, with the entry in the query (`name`, and `shared=1` for the
    shared library; none for a new entry), hold one editor. The old `?edit=` address opens nothing. A draft that is no
    longer open says so and opens no editor.
  - `/drafts/{id}/change` holds "What this draft changes", the reach of the shared entries and Shared names.
  - `/drafts/{id}/publish` holds Adopt these machines, the pins, Publish this draft and, last, Discard this draft.
    They stay together because they write under one ETag of the draft and share one guard in one mount (above): a
    page for each would let the two flows start side by side. `/publications/new` opens it. A published draft whose
    machines are all adopted has nothing to do there and draws the draft's own next step.
  - **Machines** comes from one read of `GET /drafts/{id}/impact` for an open draft: a fragment or profile entry names
    the machines of the cluster it reaches (ten names, then "and n more") or "no machine of this cluster"; an
    assignment or an import names its machine; an adoption says "not shown for an adoption": the read lists an
    adoption's change under the fragment or profile and the scope it changes ([persistence and API §3.1.1](../spec/persistence-api.md)),
    never as an entry of its own, so the adoption row has no machines of its own to show. An entry that the read did not list, a read that failed and a read still pending say "not read", never an
    empty cell. A draft that is not open makes no such read.
  - Three texts say what they meant: an assignment the draft adds that selects nothing reads "This assignment selects no
    profile and no fragment yet." (not the diff line "+no profiles or fragments selected"; a removal of published
    selections keeps its diff); the empty Fragments and Profiles lists point to the page's own New fragment and New
    profile buttons; and the choice of a draft is titled "choose the draft that collects this change", with the
    sentence "A change is first collected in a draft. It takes effect only when that draft is published."

![An open draft](console-pages/new-draft-open-1280.webp)

![Today's open draft](console-pages/today-draft-open-1280.webp)

![A published draft](console-pages/new-draft-published-1280.webp)

![Today's published draft](console-pages/today-draft-published-1280.webp)

### 5.10 Publishing: `/publications/new`

- The confirmation and its progress move into the draft's Publish step as its panel: read what publishing does, one
  press, watch, end on the release. The address keeps working and opens that step. A refusal names
  the entry and stays. **[model]** Built: a refusal for a profile's pin (the server names the profile and the pinned
  fragment revision) says what its own rule says, and no more. A cluster profile's pin that is not its fragment's
  revision after the draft reads "Profile <name> pins revision n of the fragment <name>, not the revision the draft
  leaves."; a detached profile's, which the server names the fragment of, "Profile <name>, which this draft detaches,
  pins revision n of the fragment <name> that the cluster's view does not hold."; a shared profile's "The shared
  profile <name> pins revision n of the fragment <name> that is neither its shared head nor proposed by this draft." The
  fragment is shown by its name, and the revision by its number, both read from the pinned revision (the number reads "a
  revision" while it is not read). The server's refusal does not say the pinned revision is older, so no sentence does.

### 5.11 One release: `/releases/{id}`

- **Who:** a publisher applying it; anyone checking what was published.
- **Shows:** title and time; state on machines (read as a draft's steps are, section 4); next step; Machines, those
  that wait by name and the applied ones
  grouped (each with "Read it" and hostname in the opened list); Built from (name, kind, revision number); Details
  (draft, who, versions).
- **Actions:** Apply to machines (publisher shows, warden applies). **Check every machine**, in the panel **Same as what
  is applied?** under Machines, for a `viewer`: one press asks the per-machine equivalence check for every machine of
  the release, at most three at a time, and a table names each machine with its answer ("Same", "Not the same" with its
  places, "Cannot tell" with the reason, or "Not read" with the failure), with a sentence under the table that counts them
  and never says all are the same unless every answer was read ([ginsys/bronzeward#1541](https://github.com/ginsys/bronzeward/issues/1541),
  [operator experience §5.11](../spec/operator-experience.md#511-sharing-settings-between-machines)).
- **Wrong today:** an Identifier row, "Publication observation" column, source revisions by date or identifier.
  **[model]**
- **Built (part B of row 2), and where it differs from the text above.** The panels are Machines, Same as what is applied?, Built from and Details,
  with the note under them. Machines lists every machine by name but the applied, nothing-to-apply and replaced ones,
  which are in a closed disclosure with their hostname or where it comes from. "Read it" is named "Read it: rendered
  configuration of" the machine. The Publication observation and Mode columns and the Publication row are gone. The
  header keeps an outlined **Apply to machines** where the next-step bar does not carry it, so a page has at most one
  filled button. A machine with no plan or operation of this release that selects another one reads "another release
  selected", without saying which release is later; one that selects none, has another release applied and no open
  change reads "without a selected release". Where the next step is adoption, **Review and adopt**, off with its reason
  for a person who is no warden, links the release's draft only where that draft imported every unadopted machine, else
  **Open the machine** links the first one's page; until the draft is read that step has no link. Under the title the
  page says that a release is the full configuration of each machine and that publishing sent nothing, and the line of
  pages above the title names the draft. Where the machines are adopted the next step is **Open the cluster** and Apply
  stays as an outlined header control.

![A release](console-pages/new-release-1280.webp)

### 5.12 Apply: `/releases/{id}/apply`, and one machine's configuration: `/releases/{id}/machines/{m}`

- **Apply:** unchanged flow (choose machines, Show apply, Apply). It names machines, shows each plan's difference or
  why there is none, and says the two things of section 4. After: "n applied, n waiting", with links.
- **Machine's configuration:** sections of key and value with Text one press away (section 2.4); provenance names
  fragments and revision numbers; next step Plan adopt or Plan apply as today, with Plan apply outlined for an adopted
  machine.
- **Built (row 8):** the sections and Text, each secret a badge, in the panel Rendered configuration
  ([1280 px](console-pages/built/config-review-1280.png), [1600 px](console-pages/built/config-review-1600.png)).
  Provenance names each source revision by what it belongs to and its number, read from the revision: "Fragment
  office-labels, revision 3", "Profile base, revision 2", "Assignment of cp1, revision 2", the same in an "overridden by"
  entry ([ginsys/bronzeward#1409](https://github.com/ginsys/bronzeward/issues/1409)). A fragment's or profile's name comes from its revision; an
  assignment's machine comes from its revision and is named by a second read, as a machine is named everywhere (its name, else its
  address, else "an unnamed machine", and "the machine" where that read fails). A name not read says "(name not read)", an unsafe one
  "(name not shown)", and an import-base source stays "imported <date>" ("Imported configuration" until its read answers); no
  identifier is shown. The other places that show
  "revision n" (a plan's assignment, a shared fragment's or profile's pages, an act's subjects) keep it: there the object is
  already named beside it, or the page is not about a source.

### 5.13 Plans: `/plans`

- **Who:** a warden looking for what waits; anyone asking what ran.
- **Shows:** groups **Needs you** (proposed; approved with an approval that is no longer current,
  [execution and recovery §2](../spec/execution-recovery.md); or approved and waiting for a warden to start its apply),
  **Waiting for Bronzeward** (approved with a current approval, the apply of a person's approval started; or committed with an operation that has not ended: `committed`, `sending`, `verifying`, or `unresolved`,
  badged "Outcome unknown"), **Ran** (committed with an operation that has ended: `completed`, `rejected`, `failed` or
  `cancelled`, with that result), **Will not run** (the plan itself revoked, cancelled or expired). A plan is in one
  group. Columns: plan, state badge, what happens next, when. A committed plan's group and result need its operation:
  one read per such row.
- **Actions:** none; "Open a machine or a release to make one."
- **Empty:** "No plan yet." **Wrong today:** bare state words, "apply-config, mode no-reboot".

![Plans](console-pages/new-plans-1280.webp)

**As built** ([ginsys/bronzeward#1352](https://github.com/ginsys/bronzeward/issues/1352), row 3; pictures in
[built](console-pages/built/README.md)):

- A fifth group, **Not read**, holds a plan whose needed read gave nothing and a plan or operation state the console does
  not know; it claims no step.
- An approved plan needs a read too: its approval and the identity's epoch (one read each, the identity once), so a page of
  50 plans adds at most 51 reads.
- The counts are those of the plans loaded, and the list says so beside Show more. A `state` in the address still filters on
  the server and shows as a line with Show all.
- No bulk read of operations exists, so one read per committed plan stays; a read that returns each committed plan's operation
  result would make it one, and is not built.

### 5.14 One plan: `/plans/{id}`, and a new plan: `/plans/new`

- **Who:** a warden to approve; the person who prepared it; anyone asking "was it done?"
- **Shows:** "Apply “Add time servers” to oak"; state; next step ("Read the change below, then approve it", or, where the
  change cannot be shown, that nothing is left to read and that a warden decides whether to approve it without the change,
  or cancels the plan, except a proposed first apply that meets the conditions of the first-apply words below, which
  keeps its own; where the plan carries a `withheldReason`, the cause it names takes the place of those words, as
  described in §4, and the bar reads the machine only for its name, which the page's title reads too);
  **What changes** (difference, or why none), with **Approve** and the line of what it records at its end; Checks;
  history; limits, route and epoch under "Details"; Cancel or Revoke last.
- **States:** Waits for approval ("A warden approves it. Nothing has been sent.") · Waits to start (an apply plan a
  person approved: "Waits for a warden to start the apply. Nothing has been sent to <machine>.") · Approved ("Waits for
  Bronzeward to run it", plus what holds it; a person's approval once its apply is started, a standing rule's at once) · for a committed plan, from its operation: Running, **Done <date>**, Failed (cause),
  Outcome unknown · Revoked, Cancelled, Expired ("Will not run", who and why).
- **Actions:** Approve (warden, after the change it approves); Start apply (warden, while the plan waits to start; the
  Details then name who started it, and when; two optional fields, a start and an end, give the start a window in the
  reader's time zone, and the plan then reads "Waits for its window" until it opens and "Window closed" when it passed
  before it was committed; a plan a windowed standing rule approved has no start, so it reads "Waits for the rule's window", says nobody
  starts it and that another route is to revoke its approval or the rule and make a plan no rule approves, and reads "Rule window too
  late" when no window opens before the plan or the rule expires); Revoke approval (warden); Cancel plan
  (publisher own, warden). A plan whose operation has ended has none of these: one that completed says "Nothing is left to
  do.", and one that was rejected, failed or cancelled says what happened and offers a new plan. No scheduling
  ([ginsys/bronzeward#1312](https://github.com/ginsys/bronzeward/issues/1312)).
- **New plan:** unchanged form, names only.
- **Wrong today:** "state committed" with no button; "Bound to", "Approval" and "Baseline" as identifiers.

![A plan that waits for approval](console-pages/new-plan-1280.webp)

![Today](console-pages/today-plan-proposed-1280.webp)

**As built** (row 3):

- The heading is the title that lists and the command line use ("Apply of oak to Add time servers, published 29 Nov, 11:05"),
  so the two clients keep one title; the state is the badge beside it.
- **Done** has no date of its own and "approved by" no time: an operation's `createdAt` is its commitment and no body serves
  an end time or the time of an approval. The page says "Committed <date>" and "approved by <person or rule>".
- A committed plan has a panel, **What happened**: when it was committed, the release it applied, the cause of a failure and a
  link to the operation. No observation or adoption record is named.
- Cancel plan and Revoke approval are not drawn once the operation has ended. The API and the command line still accept both, so
  no text says they cannot be done. Running and unresolved operations keep both.
- The page follows a committed plan's operation: it reads it when the page opens and again 5 seconds after each answer, until the
  operation has ended. The state badge, the next step, **What happened** and the two controls read that one answer, so they
  change together. A read that gives no body keeps what the page shows and the reading goes on; leaving the page stops it.
- The page draws no history panel and no epoch value (it had no history panel before; the machine's timeline holds the history).
- "Bound to" is gone, and Details has an **Assignment** row, "revision n of this machine's assignment"
  ([ginsys/bronzeward#1353](https://github.com/ginsys/bronzeward/issues/1353)); the baseline reads "Based on: imported
  configuration of oak, imported <date>" where both are read, and is left out where they are not.

### 5.15 Operations: `/operations`, `/operations/{id}`

- **Who:** a person checking what happened, or following a run.
- **Shows:** what it did in words, state badge, who started it, when; the operation page keeps its sentence, next step,
  timeline and attempts. Result and error are fields in words, not JSON.
- **Actions:** none. Recovery's actions stay on their own page.
- **Empty:** "Nothing has run yet." **Wrong today:** JSON boxes holding identifiers; epoch and last event as fields.
- **Built (row 5, part 2):** the list has four columns, What it did (the operation's title, which names its machine, plan and
  release), State, Started by and When; Kind and Subject are in that title and on the page. The page has no Epoch and no Last
  event. Result and Error are fields named from the record's keys ("appliedRelease" is "Applied release", a nested record's
  keys follow its parent's), each value said as every page says it: a thing by its name, a person by name, a time as a date, a
  yes or a no, and any other text only when it is safe text. An identifier with no name to show reads "a thing not named" or
  "a person or service not named". The record is the server's, so the walk is general and bounded: three levels, forty
  fields, the first ten items of a list and a count of the rest, and a key that is not safe text, is long, or is or holds an
  identifier reads "A field not named". An error that is a problem document (a refusal) shows only a closed "Reference for a
  bug report" with its Copy control, which copies the whole report and document; opened, it shows that text (section 6). A
  heading read before the operation is "Operation", and outside that block's report the page shows no identifier in text,
  title or label.

### 5.16 Imports: `/ingestions`, `/ingestions/new`, `/ingestions/{id}`

- **Who:** a warden importing, reviewing or continuing an import.
- **Shows:** "Import of <machine>", state badge, draft by title, next step (review, continue, take over, abandon).
- **Actions:** unchanged claim verbs and roles (warden). The protected-document pages keep their behaviour.
- **Reached from:** the machine, the draft and the cluster's next step; the list keeps its address and stays out of the
  navigation. **Wrong today:** the draft choice shows identifiers.
- **Built (next step, [ginsys/bronzeward#1352](https://github.com/ginsys/bronzeward/issues/1352)):** the list ends in a
  **Next step** column and the import page has a next-step bar under its note, with the same sentence: "Review it, then
  continue or abandon it", "Its review time has passed. Continue it, or abandon it", "Take it over, or abandon it",
  "Abandon it and import again" (a lapsed transient import), "Its run holds the claim. It can be abandoned now, and taken over once its lease lapses" (a transient one: "...; transient
  staging cannot be taken over"), "It ended.
  Import it again", and for a released import "Nothing to do" in the list and "It is released into its draft" under the
  heading **Nothing to do** on the page. The sentence is built from the rule that draws the Claim panel's buttons, so it
  tells the operator to do exactly what that panel offers now (continue, take over, abandon); a held import also says,
  as guidance and not as an instruction, that a takeover becomes possible once its lease lapses, and only where the
  lease ends before the import's own expiry. That guidance is for encrypted staging only: a transient import says
  instead that transient staging cannot be taken over. The bar replaces the page's old state sentence, so the page says it once, and
  the bar is announced as that sentence was. It has no button for a claim's action, which stays in the Claim panel; an
  import that ended has **Import again** in the bar. The state (in the heading and Details) and the draft by title stay open.

### 5.17 Imported configuration: `/import-base-revisions/{id}`

- Unchanged: parsed fields first, raw text on request. Title "Imported configuration of <machine>, <date>". Its
  identifier line goes.
- **Actions:** **Hide this copy** (warden), with what it does and a reason; a hidden copy says who hid it and when. No
  list of imported configurations exists, so the action stands on this page only.

### 5.18 Library: `/sources`, `/fragments`, `/profiles`

- **Who:** an author who wants to see, add or change a piece of configuration.
- **Shows:** the library first: its profiles (name, fragments, used in) and its fragments (name, what it sets, Talos
  version, in profiles, used in), both listed by name. "What it sets" names the first three things the fragment's current
  version sets, then how many more: a setting by its path, and a document with a kind by its kind and name. It shows no
  value, and nothing that the text only removes. Below them, the fragments, profiles and assignments that belong to one cluster. "Used in" is the
  clusters that `GET /fragments/{id}/adoptions` or `GET /profiles/{id}/adoptions` names, among those the reader may
  see; where it names none the cell says "None you may see". The names show at once. A column that needs a read of its
  own says "reading" until the answer is in and "not read" where the read failed. A fragment's profiles and a profile's
  fragments come from `heldBy` (API revision 61); a server below it shows neither column. A cluster's own profile that
  holds a library fragment is named with its cluster; one in a cluster the reader may not read is not listed.
- **Actions:** **New fragment** and **New profile** each open a page of their own, which saves into the library and
  goes through no draft. A shared fragment's page has its text, **Save** and the profiles that hold it, each library
  profile with a tick to save it with the fragment. A library profile's page has its fragments, to add, take out or move
  to their newer version, and **Save**. **Edit** on what belongs to one cluster makes or picks a draft in the same step
  and says so. Removing from the library is the command line's.
- **Empty:** the words of [persistence and API §3.1.3](../spec/persistence-api.md#313-saving-in-the-library).

![The design picture of this page, drawn under its earlier name](console-pages/new-sources-1280.webp)

### 5.19 One fragment, profile or assignment, and a revision: `/fragments/{id}`, `/profiles/{id}`, `/assignments/{id}`, `/fragment-revisions/{id}`, `/profile-revisions/{id}`, `/assignment-revisions/{id}`

- **Shows:** state ("Published", "Changed in an open draft", "Removed"); the published configuration as fields; used
  by (as section 5.18 works it out); revisions with number, time, who. A revision page is the same without actions, with "newer revision n exists".
  **Built (row 4):** a revision's list row, heading ("Fragment ntp revision 3, saved 19 Nov, 11:00"), a head's Current
  revision and a release's Built from say "revision n"; the head's Head revision row, which showed the publication counter
  next to it, is gone.
  A library fragment's and profile's pages say "version" for these, and their Details name no cluster, no scope and
  not the widest layer.
- **Actions:** **Edit** (author), filled: opens the editor on the published text, in a draft the person sees and can
  change ([ginsys/bronzeward#1355](https://github.com/ginsys/bronzeward/issues/1355)). The sanitized-text notice stays.
  **Built (row 6):** the page of a cluster's own fragment or profile, and of an assignment, has Edit, not on a removed one.
  A library fragment's and profile's pages have no Edit: they hold their own editor (section 5.18). The draft's editor
  opens filled with the published text where the draft holds no entry of it, and with the draft's text where it does,
  saying so.
- **Assignment:** the page stays at its address and is linked from the machine; the machine page is where a person
  reads and changes what a machine gets.
- **[model]**

![One fragment](console-pages/new-fragment-1280.webp)

### 5.20 A new fragment (in `/sources` and a draft)

Three parts on one page: the name, with the layer in a draft and the Talos version in the library; **choose a
document** from the Talos schema of that version, searchable, with one line each; **fill its fields** with the form the
console has. "Edit as text" stays one press away
([ginsys/bronzeward#1359](https://github.com/ginsys/bronzeward/issues/1359); the rules on secrets and references are
unchanged).

**Built (row 7):** where the fragment holds no document yet, the page shows the kinds of that Talos version in place
of the text box: every kind of the schema by name and one line, a search, and *Edit as text* one press
away. Choosing one shows the fields it requires; one press, *Add this document*, writes it. A field left empty is named
and nothing is written. Under the fields, *Add another document* does the same for a second document. A kind the form
cannot write says why and leaves the text editor. New fragment in the library asks for the Talos version and no
cluster; in a draft the version is the cluster's. The text of the fragment is not typed first
([the specification](../spec/configuration-editing.md#4-the-editing-model), item 11).

![A new fragment from a selectable schema](console-pages/new-new-fragment-1280.webp)

### 5.21 Dependencies (new address `/dependencies`) and one dependency: `/dependencies/{id}`

- **Who:** a person asking whether old releases can still be applied.
- **Shows:** "Secrets and keys outside Bronzeward that a release needs to be read and applied again." Rows: what it is
  (object name, as shown today), kept in, version, state badge, needed by; the last check time; alerts below. One
  dependency: the same facts, the releases and machines that need it, its alerts.
- **Actions:** none; a lost or blocked one says what a person does outside Bronzeward.
- **Empty:** "Nothing outside Bronzeward is needed yet." **Wrong today:** inside Fragments and profiles, with no
  sentence a person understands.

**Built (row 5, part 2):** the page is in the navigation, in the Records group after Operations, with its own
icon, and Fragments and profiles no longer holds it. Rows read What it is (the object; the version has its own column),
Kept in (the provider), Version, State (the class, with "stale: not observed recently" where it is) and Needed by (the
releases of its first page, by title, three named and the rest counted, "at least n more" where a next page exists; "no
release" when none). The State filter and the
last monitor pass stay above the table. An alert reads as the sentence it is, with the releases by title and no Identifier
column. The page and one dependency's page show no identifier in text, title or label, and a dependency that is not read
is headed "Dependency".

![Dependencies](console-pages/new-dependencies-1280.webp)

### 5.22 Audit: `/audit`

- **Shows:** when, who (with role), did what in words, to what (names), through. The Act and Request columns go.
- **Actions:** none. **Empty:** "Nothing recorded yet."
- **Built (row 5, part 2):** the columns are When, Who (the name, then the role in parentheses, else the kind), Did, To and
  Through. Did is a closed table of words for the actions the server records (`draft.publish` reads "Requested publication of a draft": an act records a request, also one the server refuses, so a write is worded as submitted or requested, never as done); a test
  reads the server's source and fails for an action with no words and for words with no action, and an action this client does
  not know is shown as the server named it, as safe text. To names each subject as every page does, a revision by its number, a person or service by name,
  and says "nothing" for an act with no subject. Through reads "the API" or "an operator command". A person or service whose name
  is not read is "a person or service not named". The page shows no identifier in text, title or label.

### 5.23 Standing approval rules: `/clusters/{id}/rules`, `/clusters/{id}/rules/new`, `/rules/{id}`

- **Shows:** a rule as "what it approves, for which machines, written <date> by <who>", state In force or Ended.
- **Actions:** Write a rule, Revoke rule (warden), unchanged. **Wrong today:** identifiers as the rule's name.
- **Window (API revision 46):** the list has a Window column and the rule's page a Window row ("every day from 22:00 until 04:00
  Europe/Brussels time", or "none: the plans it approves are not held for a window"). **Write a rule** offers, for an apply rule only, a tick
  "Commit the plans it approves only inside a daily window", off at first, with two time inputs and a time zone that starts as the
  browser's and is chosen from the zones it knows or typed; the confirmation sentence then says what the window does and that it
  cannot be changed. A window on a server below revision 46 is refused before anything is sent.

### 5.24 Recovery: `/recovery`, `/recovery/operations/{id}`

- Changes only in names: operations by what they did, machines by name, observations by time and purpose. Its layout,
  roles and confirmations stay: it is used rarely and under stress.
- **Actions** (admin): on `/recovery`, Enter recovery, account for a scope, Mark, Release, Exit recovery and Revoke
  identity; on an operation's recovery page, account for an attempt, Take over and Resolve as cancelled. The Operations
  list offers none of them (section 5.15).
- **Revoke identity** chooses the identity from a list read from `GET /identities`, people and service identities apart,
  each sorted by what is shown. A person's entry reads "<display name>, subject <subject> at <issuer>", without a display
  name "an operator with no name on record, subject <subject> at <issuer>"; a service identity's its name, quoted,
  then "responsible <person>"; the signed-in person's own says "(you)". A revoked identity is listed, marked "already
  revoked", and cannot be chosen. Neither can one whose subject, issuer or service name is not printable ASCII or has a
  space at either edge, or whose service name holds `"`: the page names the command line for it.
- **The line above the button** gives the fixed values first and the display name last, quoted, in an element of its own,
  so that a display name, which its owner chooses, cannot make the line name another: "Revokes the person with subject
  <subject> at <issuer>, shown as "<display name>". A revocation is permanent.", without a display name ending at the
  issuer. For a service identity: "Revokes the service identity "<name>", responsible: <person>. A revocation is
  permanent.", the responsible person worded under the same rule. One press, nothing typed back.
- **A display name**, in the list and in the line, cannot close its quotation, break the line or pad it: every control
  and format character (Unicode categories Cc and Cf) and line or paragraph separator is shown as a visible mark, every
  quotation mark as `'`, and a run of spaces as one; accents and other letters stay.
- **What names a target** (subject, issuer, service name) in an entry that can be chosen is never cut by the page and
  keeps its spaces, in the list too. The browser can cut off a list entry wider than the window; the line above the
  button shows it whole.
- Issuer and Subject stay beside the list for a person with no record: reading alone gives none
  ([persistence and API §10](../spec/persistence-api.md#10-authentication-and-authorization)); the form says so. On a
  server below API revision 50 the list is not offered.

### 5.25 Sign-in, `/callback`, `/signed-out`, not found

- Unchanged. Not found says "Start from Clusters".

### 5.26 Grants: `/grants`, `/grants/new`, `/grants/{id}`

The stored grants of [persistence and API §10.6](../spec/persistence-api.md#106-stored-grants). The navigation shows
Grants, under Records, to an `admin` only; anyone else with a role who opens an address reads "Grants need the
admin role.", and no grant is read. A person with no role meets the console's ordinary refusal, as on every page. The
route itself admits a `viewer` of the whole installation, so the page's own refusal is not a boundary.

- **Shows:** the list with each grant's state (Active, Revoked, Subject revoked, Earlier epoch), role, person, scope,
  reason and date, filtered by state; one grant adds who granted it (and in which role, or "with the server's
  grant-admin tool") and its end. People and clusters by name; no epoch, act or identifier.
- **Actions:** Grant a role; Revoke grant, while the grant reads Active or Subject revoked. One press each. The form
  takes the person's issuer (the signed-in person's own to start with) and subject as typed text, a role, the whole
  installation or clusters chosen by name and endpoint (`admin`: the whole installation only) and a reason, and says
  what will be recorded before the press. Revoking a `warden` or `admin` grant says that the person's standing rules on
  its clusters end with it.
- **Empty:** "No grant is stored."

### 5.27 Deleted clusters: `/deletions`, `/deletions/{id}`

The record the server keeps of each cluster an admin deleted ([persistence and API §3.6](../spec/persistence-api.md), API revision 36,
ginsys/bronzeward#1419). The navigation shows it under Records, after Audit, to every role: the route admits a `viewer`.

- **Shows:** the list, newest first (the server lists in the order it recorded them and the page reverses the whole list): the
  cluster's name, when, who deleted it (name, then role), its machines by name, the number of records that went with it and the number of places
  left in the secret store. One deletion adds what the person read before the press: the sentence "Cluster orchard was deleted, with 7 records.",
  the machines, the records by kind, each place left (the one place an identifier remains, as the secret store keeps the path) and the
  signing-key sentence. No epoch, act or identifier of the cluster or its machines is shown.
- **After a deletion:** the delete panel leaves for the deletion's record, which is read, so the answer is the same after a reload or from another
  browser. A 201 whose body cannot be read leaves for the list.
- **The clusters' list** names the five newest deletions ("orchard (deleted), 16 Dec 2026, 15:00") above its table, with a link to all of them, and
  says nothing while none was recorded. It replaces the one-shot notice that only the press itself could show.
- **A record that no longer resolves:** an act keeps the identifiers it named, so a page that names one reads the name the deletion kept
  ("orchard (deleted)", "ash (deleted)", a link to the deletion) for a cluster or machine, and "a deleted record" for any other record that did
  not resolve while a deletion exists, an approval an act names included. Only a read that answered 404 counts: a read that failed for any other
  reason, and any page where no deletion exists, keeps its own words ("name unavailable"). The deletions are read once for the page, and only
  then; the console reads the first 500 and the command line follows every page.
- **Actions:** none. **Empty:** "No cluster has been deleted."

### 5.28 Changes: `/clusters/{id}/changes`

The changes that wait ([persistence and API §3.7](../spec/persistence-api.md#37-changes-that-wait-partly-built), API revision 55,
ginsys/bronzeward#1731), reached from the cluster's page.

- **Shows:** one table, by place: All machines, Control planes, Workers, then each machine. Setting, what happens, who, when. That
  nothing is sent to a machine, that saving comes later and that a change made in a draft is not listed.
- **Actions:** **Undo** on each row (author), one press. **Empty:** "No change waits in this cluster." with a link to Configuration (API revision 56).
- **Compared** (API revision 62, any role): below the table, **What each machine would get**, one closed section per machine by
  name (`web/src/comparison.tsx`), with one line: how many settings change, **Nothing changes**, or why it is not compared or
  cannot be saved. Open, it shows each setting that a change touches: today's value and the one with the changes, each with the
  text that gives it, or what **Stays**, the same value from the same text, and the value that loses. The first machine, by name, that the changes are known to do
  something to opens by itself, else the first that is not compared or that a publication would refuse, never after the person opened or closed one. Machines are
  read a few at a time, each time the list is read, and a machine again each time the person opens it.
  An answer about other changes than the list holds shows no line and offers **Read again**, which reads the changes, the
  machines of the cluster and their answers. Where every waiting change is for
  one machine, only those machines are read, and the page says that only the machines that a change names are shown.
- **Made on:** the page Configuration (API revision 58, `author`): **Change** beside a setting, and on a machine's page
  **Remove this machine's setting**. The row shows what waits, with **Undo**. While a field holds typed text, that page can hold back a
  newer configuration answer and then offers **Read again**. It does not hold back every answer: one that hides a value from this person, for example, can come up. Then a panel can close or move, and its text can be gone or stand under another row of the same setting.
- **Adding:** **Add a setting** above the settings of that page finds one by part of its name among the settings that the
  schema of the cluster's Talos version describes (`web/src/setting-list.ts`), takes a document name or key where the setting
  needs one, and writes it with one press. A password or key, a list that holds one, a network card (which has its own
  form), a machine's role, a block
  that cannot be typed here and a kind with no secret-field list are found and not offered, each with its reason. A block
  whose settings are offered one by one has no entry of its own: its name finds them. A waiting change whose
  setting has no line stands above the settings under **Waits here**, with **Undo**.
- **Network cards** (API revision 67): on a machine's page (`web/src/cards.tsx`), read with `cards=true` only once a person
  opens them: each card's name, addresses, default gateways and DHCPv4, which texts say so (where the answer can name
  every one of them), and what waits for it, with
  **Undo**. **Change** at a card, or **Add a card** by name, opens one form that writes the card whole, starting from what
  waits or from what the card has (`author`). The form holds that one answer: where a newer one differs for the card, it
  says so, keeps the typed text, writes nothing and offers **Start again from the new values**. It writes only from
  cards read since the latest of these: a write or Undo on the page, a reconnect, a change of view. A read that fails
  keeps what was read before and says so, and one that the server refuses takes it away. Where the server says that
  a card cannot be changed, the card says why and offers no form; neither does a card whose
  waiting change's values are not shown to the person. **Change** beside a setting of a `LinkConfig` or `DHCPv4Config` document
  opens the card's form, and the old list's line opens the cards.
- **Fragments** (API revision 65): **Fragments here** above the settings (`web/src/attach.tsx`) lists, from the configuration
  reads, each fragment version that stands at the page's place and then **From other places**, with its version, `library` or
  `this cluster's`, on how many of the place's machines, and a newer version where one is. **Attach a fragment** finds one by
  part of its name. **Attach** and **Detach** (`author`) first say what the press does at the page's place and what stays at
  others, then write with one press. Where a profile brings another version, the server refuses and the page names it. The
  presses are off while the page holds a newer answer back. A waiting row is said in the line and listed under **Waits here**
  and in the table above, with the fragment's name and owner, and an attach with its version. A fragment that gives no setting
  is not listed, and one for a single machine only on that machine's page. Where a place cannot be read, the fragments that
  the server names are listed with **Detach**, one for a single machine among them.
- **Not built:** saving a change, and attaching or detaching a profile.

## 6. No machine-made identifier is shown

An identifier stays in the address bar, the API and `-o json` / `-o yaml` output. It leaves headings, lists, detail
lines, hover text, copy controls and messages of the web console. Two values an outside system gives stay, only where
nothing else tells two things apart: the identity provider's subject of a person with no display name, which an audit
needs, and a few characters of a node's own identity for two machines that would otherwise read alike in one list or
choice. One choice shows the subject and issuer of every person, Recovery's revocation (section 5.24): the act is
permanent and a person may choose their own display name. A server sentence can hold an identifier (a hostname refusal names an unnamed machine by it): the page puts
the object's kind in its place, not its name, and changes nothing else of the sentence.

One block is the exception ([ginsys/bronzeward#1675](https://github.com/ginsys/bronzeward/issues/1675)): the "Reference
for a bug report" of a refusal. It is closed at first; opened, it shows the text its Copy control copies, identifiers
included, so that a person sees what they send. A control or format character other than a line break or a tab is shown
as U+FFFD, and what Copy writes is unchanged by that. Its summary, titles and labels hold no identifier, and no other
place gains one.

**How today was counted.** Every page route was rendered on bodies generated from `api/openapi.yaml` and searched for
identifiers in text, `title` and `aria-label`: 38 of 38 routes, with an injected control that was counted. **60
route-and-place rows show an identifier as visible text, 146 as hover text and 1 in an `aria-label`.**

| Shown today | In its place |
| --- | --- |
| Identifier column (drafts, a cluster's drafts, alerts); "Identifier" detail row (release, dependency, fragment, profile, assignment) | nothing |
| Current revision, Revision (lists, pages, profile documents and pins, release sources) | "revision n" |
| Revision of a provenance row's source and its "overridden by" entry | "Fragment name, revision n", "Profile name, revision n", "Assignment of machine, revision n" |
| A draft entry's "base revision" (a `headRevision` value, not a revision's number) | nothing; section 5.9 says when the published text has moved |
| Plan: Approval, Bound to, Committed operation, Baseline | "approved by x on <date>", "assignment revision n", the operation's result, "imported <date>" |
| Machine: Import base, Observed, observations table | "imported <date>", "read <date> (purpose)" |
| Audit: Act column, Request column | nothing |
| Operation: Result and Error JSON, Subject, fallback headings | fields with names; "<kind>, <date>" |
| Rule page and rule lines | the rule's description |
| `code` lines with an identifier (machine, drift, cluster, revisions, import, recovery operation) and the nine detail lines with Copy | removed |
| Every `title` attribute holding an identifier | removed |
| Editors and pin choosers, the import's draft choice, rule form fallbacks, sentences built with a shortened identifier, fallbacks while a name is unread | the name and revision number, or the kind of thing with its date |
| A refusal's copyable fault report | the Copy control stays; the closed block shows the report's text when opened (above) |

The count covers Bronzeward's prefixed identifiers. Epochs and request IDs are not in it; they leave the ordinary view
too.

**Built.** The shared link, `Id` and rule word write no `title` and no shortened identifier; a link with no text says
"name unavailable", and a release, plan or operation whose title cannot be built says what it is and its date. The
detail line with Copy, the `Identifier` rows and columns, the `code` lines, the epoch and request numbers and the act
and attempt identifiers are gone from every page, the recovery console included, outside the report text of an opened
reference block (above); an observation and an act are no
longer named in a sentence, and an attempt only by its sequence number within its operation, which is no machine-made
identifier. `web/src/identifier-display.test.ts` holds the section's count as a test: a scan of the sources and a
mounted check of every page route, with a control that must see an injected identifier. Its one exemption is the text of
the reference block, with controls that show an identifier beside it is still seen.

**The command line still prints identifiers where a command needs one.** Some arguments already take a name (a machine,
a cluster, a fragment's or profile's path); drafts, releases, plans and operations are given by
identifier. Follow-up, one line: "Every object a command takes can be given by name or number", which needs names or
numbers the API does not have yet.

The rules [A7 to A10 of the client contracts](../spec/client-contracts.md#14-proposed-api-gap-issues-and-downstream-refinement)
are amended in the same change as this document.

## 7. Pages merged or moved

Every address keeps working.

| Today | Proposed | The old address |
| --- | --- | --- |
| Assignments list in Fragments and profiles | columns on Machines; "What this machine gets" on the machine | `/assignments` opens the Machines list; `/assignments/{id}` stays |
| Dependencies and alerts in Fragments and profiles | a Dependencies page under Records | `/dependencies` becomes the list; `/dependencies/{id}` stays |
| Publish page | a panel of the draft's Publish step | `/publications/new?draft=` opens that draft's Publish step |
| Imports list | reached from machine, draft and cluster | `/ingestions` stays |
| `/drafts`, `/releases` | one page, as today | unchanged |
| `/` shows the machine list | shows the cluster list | unchanged address |

## 8. Removing or hiding a cluster

The owner asked to remove an example cluster and everything that belongs to it. No delete exists yet. It is **not designed
here**: on 1 December 2026 the owner chose delete (option C below), and
[persistence and API §3.6](../spec/persistence-api.md#36-deleting-a-cluster) specifies it
([ginsys/bronzeward#1365](https://github.com/ginsys/bronzeward/issues/1365)).

| Option | What a person gets | Cost |
| --- | --- | --- |
| A. Hide | a cluster marked hidden leaves lists and choices; its records, audit and releases stay; it can be shown again | a stored mark, its role and audit act, every list and choice honouring it |
| B. Retire | hide, plus Bronzeward refuses new drafts, plans and applies for it and stops reading its nodes | a new state with refusals in several writes and loops; the largest of A and B |
| C. Delete | the records are gone | breaks the audit trail and what releases and approvals refer to; needs rules for shared fragments and for secrets held outside |

This plan recommended A; the owner chose C.

## 9. Order of the changes

Each change is at most 600 non-test lines; a change that grows past that is split. Sizes are estimates, not measured.

| # | Change | After it, a person can | Issue |
| --- | --- | --- | --- |
| 1 | Cluster page: path strip, counts, next step, machine state badges; the machine page's next step in the same words. Its buttons lead to what exists: Create draft and the draft page's Add fragment and Add assignment | tell what to do after an import | ginsys/bronzeward#1352 |
| 2 | State badges and next-step bar on draft and release; the draft's four steps and entry differences, Publish after them; published draft read-only with its release; draft list filters | read what a draft changes, tell open from published, and find the release | ginsys/bronzeward#1352 |
| 3 | Plan page and plan list: groups, operation result on the plan | see what waits, what ran and with what result | ginsys/bronzeward#1352 |
| 4 | Revision numbers: API field and specification; then web and command line (built) | say "revision 3" and compare | ginsys/bronzeward#1353 |
| 5 | No identifier in the web console (section 6); Audit and Operations in words; Dependencies page (built) | read every page without codes | ginsys/bronzeward#1353 |
| 6 | New and Edit from the object; Fragments and profiles page; a machine's profiles on its list and page | change configuration from what they look at | ginsys/bronzeward#1355, ginsys/bronzeward#1352 |
| 7 | New fragment as a form (built) | write a fragment without YAML | ginsys/bronzeward#1359 |
| 8 | Configuration as sections on machine and release review (built) | read what a machine gets | ginsys/bronzeward#1352 |
| 9 | Examples | learn from something recognisable | ginsys/bronzeward#1354 |

The path comes **first**: it answers the owner's immediate question, needs no API change and depends on no other row,
since its buttons use the draft editor that exists. Row 6 later points them at New fragment.
Rows 4 and 5 follow in that order because removing identifiers without numbers would leave revisions with no name.
The text of ginsys/bronzeward#1352 and ginsys/bronzeward#1353 is widened to the rows above if this plan is accepted.

## 10. The owner's remarks, by number

| # | Remark, in short | Answered in |
| --- | --- | --- |
| 1 | no full test user with every role | not a page matter: ginsys/bronzeward#1351 |
| 2 | exact status of an object is unclear | 2.3, every page |
| 3 | a plan shows no way to apply it | 5.14 |
| 4 | long names, identifiers, no next step for a machine | 5.5, 6 |
| 5 | "state committed" says nothing | 5.14 |
| 6 | how to "undraft"; what is needed to onboard further | 4, 5.9 |
| 7 | was configuration imported; a diff of applying again | 4, 5.9; the result before publishing is ginsys/bronzeward#1731, not designed here |
| 8 | a draft reads as if its imports were not done | 5.9 |
| 9 | a published draft listed as a draft; draft against release | 5.7, 5.9; one object with versions is ginsys/bronzeward#1358 |
| 10 | which plan waits, is scheduled, manual, done | 5.13; scheduling is ginsys/bronzeward#1312 |
| 11 | a new draft starts from scratch | 5.8, 5.9; the model is ginsys/bronzeward#1358 |
| 12 | turn existing configuration into fragments | 4: does not exist (ginsys/bronzeward#918, ginsys/bronzeward#919) |
| 13 | revisions are identifiers | 3 |
| 14 | examples show nothing useful | 9 row 9 |
| 15 | delete the example cluster and its records | 8 |
| 16 | fragment against profile | 5.18 |
| 17 | why bound to a cluster; reuse | the model: ginsys/bronzeward#1358 |
| 18 | create and edit a profile or fragment; revision as identifier | 5.18, 5.19, 3 |
| 19 | dependencies are identifiers and unexplained | 5.21 |
| 20 | better examples for a real cluster | 9 row 9 |
| 21 | no publish option seen on published drafts | 5.9 |
| 22 | the pages make this unclear; fix the pages | the whole document |
| 23 | how a change reaches a draft | 5.18, 5.19; the model: ginsys/bronzeward#1358 |
| 24 | no "add fragment" on the list | 5.18 |
| 25 | an assignment links profile and machine; show the profile | 5.4, 5.5 |
| 26 | assign a profile to a machine not yet configured | not designed: ginsys/bronzeward#237 |
| 27 | review every page for new, edit, save, publish, release | 5 |
| 28 | never show identifiers | 6 |
| 29 | updating several clusters | ginsys/bronzeward#1358 |
| 30 | a fragment without a draft | 5.18 (one step today); the model: ginsys/bronzeward#1358 |
| 31 | a new fragment as a form from a schema | 5.20 |
| 32 | "what do I do" after an import | 4 |

## 11. Questions for the owner

1. **Which look?** You open a cluster page with ten machines, one of which waits for you. **C (recommended)**: one
   sentence saying what to do, then a line of counts that filter, then the machines; against it, the counts are small
   and fewer rows fit than in B. **A**: the sentence and the machines, no counts; against it, you count the odd ones
   yourself. **B**: four large counts, a dense table and a "To do" list at the side; against it, the next step is a
   link at the side, which is what you could not find today.
2. **Is this the order?** The first change is the path after an import. Against it: pages you read daily keep their
   identifiers until the fourth and fifth change.
3. **Removing a cluster** (section 8): hide, retire or neither for now.
4. **The command line.** You run `bronzewardctl plan list` and then `plan show <id>`. **A (recommended)**: it keeps
   identifiers where you have to type them; against it, you asked never to see them. **B**: every object gets a name or
   number you can type; against it, drafts, releases and plans have none today, so it needs new API fields before any
   identifier can leave. **C**: tables hide identifiers and `-o json` shows them; against it, every command takes two
   steps.
5. **"Adopt" or "start managing"?** The button after an import. **Keep "Adopt" (recommended)**, with its sentence;
   against it, it is Bronzeward's word and not yours. **"Start managing"**: against it, the command line and the
   specifications say adopt, so either they change too or two words mean one thing.

## 12. Checks and limits

- **Every route has a section:** checked again at `3de2d87a`. A script took the 48 entries of `ROUTES` in
  `web/src/identifier-display.test.ts` (`/` and the routes `view` in `web/src/resources.tsx` answers, compared by hand)
  and looked each path up in the headings of section 5: none was missing, and an added made-up route was reported as
  missing. `/callback` and `/signed-out`, which `web/src/app.tsx` answers, are in 5.25. No test ties a route to a
  heading, so a route added later is not caught.
- **Renders:** headless Chrome at 1280 and 1600 px, the real Oat 1.1.0 files and `app.css`, plus the proposal's rules;
  reduced to a fixed palette. "Today" pictures are today's React components rendered to static HTML on the synthetic
  data, so they show layout and words, not live behaviour; the shell around them is written by hand. The repository
  holds 1280 px for the pages and 1600 px for the two looks, to stay within the review size limit.
- **Not measured:** contrast of the new colours in a browser, keyboard order, a screen reader, the number of reads on a
  slow link.
- **Not designed:** the change model, a preview of a draft's result, conversion of imported configuration, removing a
  cluster, scheduling.
- **Limit, stale approvals:** the plan groups of section 5.13 do not tell apart an approved plan that can no longer
  commit, for example after another plan on its machine completed. It stays under "Waiting for Bronzeward" although
  waiting cannot help; how the page finds it and says to make a new plan is not designed.
