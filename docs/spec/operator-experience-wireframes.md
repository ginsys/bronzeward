# Operator experience: web wireframes

**Status: accepted for implementation** with the
[operator experience journeys](operator-experience.md) (see their status). Low-fidelity
wireframes for the web journeys in that document. They fix content, order and which
action is available to which role. They do not fix layout, styling, framework or wording beyond
the labels that carry meaning. All data is synthetic; identifiers are shortened as `mch_tqhc…35uq`.
Other people appear by readable names (`ops-ben`). Bodies carry only principal identifiers;
`GET /principals` ([gap G15](operator-experience.md#11-api-gap-audit)) names them, with a human's
subject, issuer and display name from API revision 5
([persistence and API §10](persistence-api.md#10-authentication-and-authorization)). A human
without a display name is shown by subject and issuer.

Conventions: `[Button]` is an action; `[Button]~` is shown disabled with its reason;
`(•)` is a status badge whose text carries the meaning, never its colour alone; `▸` opens a
detail. Every screen has the [header](#header-on-every-screen) and the state variants of
[W11](#w11-empty-withheld-error-and-offline-states).

## Header on every screen

```text
+------------------------------------------------------------------------------------------+
| Bronzeward   Context: lab ▾  Signed in as Anna Example.  Roles: viewer, author, publisher |
|                                                                   [Sign out]              |
+------------------------------------------------------------------------------------------+
| RECOVERY MODE since 10:42, epoch ep_r2l…. 4 of 4 scopes not released: none can commit.   |  <- only in recovery mode
| Drafts editable. Recovery-start server: no plans; publications wait for restart. [Open]  |
+------------------------------------------------------------------------------------------+
| Machines | Clusters | Drafts and releases | Plans | Operations                           |
| Fragments and profiles | Audit | Recovery                                                |
+------------------------------------------------------------------------------------------+
```

The header says who is signed in by name, from the identity provider's userinfo answer ("Signed in
as a person" when it gives none, never the subject number; [client contracts §9.3](client-contracts.md#93-browser-sign-in)
item 6), and shows the roles that `GET /identity` serves
([gap G1](operator-experience.md#11-api-gap-audit)). It shows no epoch: the recovery banner names it
where it matters. An action the roles do not allow is disabled,
and the server's refusal stays authoritative. A read of `GET /identity` that fails after a good one
(a refusal other than the two below, or a `503` after its retries) keeps the header
and the page, so the page keeps its unsaved text ([client contracts §11.4](client-contracts.md#114-web-review-and-document-input)),
and shows the failure above the page. A refusal that ends the session (unauthenticated, revoked)
still ends the page. The process-level `409 recovery-mode-active` refusal without `scope` also
replaces the page and its unsaved text: the page shows the state before the recovery entry. The recovery banner states the
scope summary and, while the server runs as started for recovery, that plan creation, approval
and unfreeze wait for its normal restart and that accepted publications complete only then;
imports complete on it. The client reads that start mode from `GET /server`
([gap G14](operator-experience.md#11-api-gap-audit)). Before a recovery start's entry that read
is refused with a `409 recovery-mode-active` without a `scope` member, which itself shows a
recovery start. Until the read answers, the client also learns the mode from answers: plan creation, approval and unfreeze are refused on a recovery
start without a `scope` member, and recovery entry on a normal one with a `409 conflict` that
carries neither `epoch` nor `request`; the entry's other `409 conflict` answers carry `epoch`
and show a recovery start. The line reflects the last such answer and is
corrected by the next one. It never disables actions recovery mode allows
([§5.9](operator-experience.md#59-recovery-after-a-restore)): an action is disabled only on a
scope whose state refuses it, with that reason.

The read-only lists sit under the navigation as follows. Drafts and releases lists the releases; the drafts
list joins it with the draft editor. Fragments and profiles lists fragments, profiles, assignments, the monitored
dependencies with the last completed monitor pass, and the dependency alerts. Audit lists the
acts. Each resource opens at its own path: `/fragments/{id}` with its revisions, `/fragment-revisions/{id}`
and likewise for profiles and assignments, `/releases/{id}`, `/plans/{id}`, `/operations/{id}`
and `/dependencies/{id}` with its releases and alerts. The plan list filters by state and
machine and the operation list by plan, machine, state and kind, in the query; a machine's
detail links to its plans and operations, and a plan to its operations.

## W1. Sign-in and context

```text
+---------------------------------------------+
| Sign in to Bronzeward                        |
|                                              |
| Installation   lab  (bronzeward.lab.exa…)  ▾ |
|                                              |
| [Sign in with the identity provider]         |   <- flow decided in #253
|                                              |
| Signed out: your session ended at 10:15.     |   <- after expiry or sign-out
+---------------------------------------------+
```

Refusal variants, each saying only what the server's answer establishes: `401` ("Not accepted
by this installation. Sign in again."), whatever the cause, since the server does not say
whether issuer, audience, expiry or signature failed; `403 identity-revoked` ("Your access was
revoked or is denied by this installation; contact an admin."); `503` ("Authentication could not reach the identity provider or the database; nothing was
committed"); and, from
`GET /identity` (gap G1), no roles ("You are signed in but hold no Bronzeward role"). A local
reading, such as "your token expired at 10:15 by this browser's clock", is labelled as the
client's own.

The signed-out page, `/signed-out`, where the provider's end-session returns the browser, shows
"You are signed out of Bronzeward." and a link to sign in. It reads nothing, holds no data and
starts no sign-in by itself ([client contracts §9.7](client-contracts.md#97-sign-out-and-cache-clearing)
item 2).

## W2. Machines

```text
Machines                          Cluster: all ▾   State: all ▾   [Add machine] [Enter a cluster by hand]  (warden, human)
[All 4] [1 changed on the machine] [1 release not applied yet] [1 not imported] [1 up to date]
+------------+----------------+-------------+--------------------------+-------------------------------------------+-----------------------------+
| Machine    | Endpoint       | Desired     | Applied (source)         | Observed                                  | State                       |
+------------+----------------+-------------+--------------------------+-------------------------------------------+-----------------------------+
| mch_k2p…7x | 10.5.0.2:50000 | rel_fgqv…   | rel_fgqv… (operation)    | = applied, 2 min ago                      | (•) Up to date              |
| mch_tqhc…35| 10.5.0.3:50000 | rel_fgqv…   | rel_p4nx… (adoption)     | = applied, 1 min ago                      | (•) Release not applied yet |
| mch_w4ze…n3| 10.5.0.4:50000 | rel_fgqv…   | rel_fgqv… (operation)    | differs from the release applied, 5 min ago | (•) Changed on the machine  |
|            |                |             |                          |                                           | Decide on the change        |
|            |                |             |                          |                                           | (•) Frozen                  |
| mch_b3c…aa | 10.5.0.5:50000 | none        | none                     | —                                         | (•) Not imported            |
+------------+----------------+-------------+--------------------------+-------------------------------------------+-----------------------------+
The server filters by cluster; the browser filters by state over all pages (gap G9). Showing 4 of 4. Health is not checked.
```

All four rows are at one moment: just after `mch_b3c…aa2q` was recorded
([§5.2](operator-experience.md#52-inventory)), before its import and adoption
([§5.3](operator-experience.md#53-protected-import-with-review)), so it has no `Desired` and no
`Applied` yet.

[Enter a cluster by hand] opens the form of `cluster add`
([journeys §10](operator-experience.md#10-action-route-and-role-matrix)). (2026-11-01, lead
ruling: #338 found no wireframe placing Enter a cluster by hand; Machines is the hub and already reads
`GET /clusters`.) The Clusters entry of the navigation lists the clusters (name, Kubernetes
endpoint, contract and Talos cluster ID, with [Enter a cluster by hand]; since ginsys/bronzeward#1408 the list shows name, state, machine count, next step and Kubernetes endpoint). A cluster's page shows its endpoint and contract,
then **Machines**: the count of machines and, per state badge above, how many carry it (a machine
can carry several), with one row per machine (machine, endpoint, node, state), or "No machines
recorded in this cluster."; then **Open drafts**: one row per open draft of the cluster (draft,
title, revision), or "No open draft in this cluster." No wireframe draws it; the states of
[W11](#w11-empty-withheld-error-and-offline-states) apply to each of its two reads. It also links
**Standing approval rules** ([W12](#w12-standing-approval-rules)).

## W3. Machine detail

```text
Machine mch_w4ze…n3fa   cluster cl_9fd… (lab-a)   10.5.0.4:50000   node 9Zs…=   metal
+-------------------------------------------------------------------------------------------+
| (•) Changed on the machine since 09:41: a read differed from what Bronzeward last         |
|     verified (rel_fgqv…).                                                                 |
|     Opened by obs_k3d…, last seen 09:46. Late landing: no.                                 |
| (•) Frozen: no new commitment or attempt until a warden unfreezes. An attempt already     |
|     recorded is not stopped; an adoption can still be recorded.                           |
+-------------------------------------------------------------------------------------------+
| Desired    rel_fgqv…j6m  ▸ rendered configuration                                         |
| Applied    rel_fgqv…j6m  verified by operation op_d5s… at 08:56                           |
| Observed   read at 09:46 (obs_m1q…): matches neither Applied nor Desired                  |
|            Latest read 09:51 (obs_p8w…): configuration not read, node unreachable         |
|            Health: not checked (none bound in the PoC)                                    |
| Scope      normal                                                                         |
+-------------------------------------------------------------------------------------------+
| [Unfreeze the machine or decide on the change] -> W9                                      |
+-------------------------------------------------------------------------------------------+
| Timeline (newest first)                                            [Load older]           |
|  09:51  observation   drift    obs_p8w…   configuration not read: node unreachable        |
|  09:46  observation   drift    obs_m1q…   configuration differs from applied              |
|  09:44  freeze        ops-anna (author)  "incident 4711"                                  |
|  09:41  observation   drift    obs_k3d…   drift opened                                    |
|  08:56  operation     apply-config completed  op_d5s…  ▸                                  |
| Observations ▸   Plans ▸   Releases covering this machine ▸                               |
+-------------------------------------------------------------------------------------------+
```

`Observed` is the highest-basis observation that read the configuration digest, which need not
be the newest one; the newest read and its unread causes come from the observations list.
Observation rows with unread parts show each field with its cause ("configDigest (node
unreachable)"), because the API gives several fields the same cause, and never a healthy badge.
The `Observed` row keeps its attribution under an open drift too, where the sentences speak of the
drift. The web client shows each time with its date, since the page covers the machine's whole
history. "Changed on the machine" comes from the open drift record, which compares
with `Applied`; an observation equal to `Desired` or an older release is still drift. With no
`Applied`, `Desired` or observation the row says so ("Not applied or adopted by Bronzeward",
"No release selected", "No configuration read recorded") and shows no time. The status
sentences are those of [§2.4](operator-experience.md#24-desired-applied-and-observed). One line
under them, not drawn, names the next step. Its wording and link for each `step` of
`GET /machines/{id}/position` are in
[§2.3](operator-experience.md#23-import-publish-plan-approve-apply).

The timeline opens on its newest page and polls on from its tail, as
[client contracts §8.6](client-contracts.md#86-event-resumption) item 6 has it, and a poll with
new entries reads the machine and its observations again, one such read at a time. "Load older"
reads the page before the oldest entry shown and is gone once the machine's first entry is shown.

The machine page has no freeze, unfreeze or revert control. It has one standing link to the drift page
([W9](#w9-drift-decision)), shown for every machine, and its words follow the machine's state: "Decide on the
change made on the machine" where an open drift is recorded, "Unfreeze the machine or decide on the change" where
it is recorded and the machine is frozen, "Unfreeze the machine" where the machine is frozen with no open drift, and
"Freeze this machine" where it is neither. The drift sentence and the frozen sentence stay plain text beside it, and the
next-step line links to the same page where its step is `drift-open`. Decided 2026-11-22 (ginsys/bronzeward#363): the
controls live on the drift page only, so that one place holds them and each is drawn with its steps and the role each
needs. Rejected: a second row of buttons on the machine page, which would put the same controls in two places, with
two sets of role reasons and refusal lines to keep alike, and would offer a revert with none of the steps W9 draws
beside it.

## W4. Draft editor

```text
Drafts and releases › Draft drf_8kdq…z6pa "worker labels"   open, revision 6   cluster cl_9fd… (lab-a)
+------------------------------+----------------------------------------------------------------------------+
| Entries                      | Fragment worker-labels                                                     |
|  import base  mch_b3c… ibr_… | Layer: role ▾   changed: base frv_1ab… (unsaved)                           |
|  fragment worker-labels  *   | [Edit as text]                                                             |
|  fragment cluster-base       | Fields the console lists as secret take a reference. The list does not     |
|  profile  workers            | find every secret: mark any other value that is one.                       |
|  assignment mch_b3c…         |                                                                            |
| [Add fragment] [Add profile] | Document 1: v1alpha1 configuration                                         |
|                              |  The list does not cover every field of this kind of document.             |
|                              |  machine                                                                   |
|                              |   type      [worker ▾]  [Mark as secret]                                   |
|                              |   token     Reference cluster/example-token                                |
|                              |             Reference for token                                            |
|                              |               Name a secret this cluster already holds. A new              |
|                              |               secret value is not entered here: write it in the text       |
|                              |               editor and mark it.                                          |
|                              |               Reference name [cluster/example-token]                       |
|                              |               Kind [string ▾]  Version [1]  Encoding [none ▾]              |
|                              |               [Use this reference]                                         |
|                              |   certSANs  [node-a.example.com] [Mark as secret]                          |
|                              |               [Move up]~ [Move down] [Remove]                              |
|                              |             [192.0.2.10] [Mark as secret]                                  |
|                              |               [Move up] [Move down]~ [Remove]                              |
|                              |             ▸ Add a row to certSANs                                        |
|                              |   ▸ Add a setting to machine                                               |
|                              |  ▸ Add a setting to document 1                                             |
|                              |  Other settings (edited as text)                                           |
|                              |   machine/sysctls                                                          |
|                              |       sysctls:                                                             |
|                              |         vm.max_map_count: "262144"                                         |
|                              |   machine/registries                                                       |
|                              |       Not shown: it holds a secret or a marked value. Edit it as text.     |
|                              |                                                                            |
|                              | Document 2: KubeNodeConfig                                                 |
|                              |  apiVersion  v1alpha1                                                      |
|                              |  kind        KubeNodeConfig                                                |
|                              |  labels      team  [storage] [Mark as secret] [Remove]                     |
|                              |              ▸ Add a key to labels                                         |
|                              |  ▸ Add a setting to document 2                                             |
|                              |                                                                            |
|                              | Marks, one path per line  [                              ]                 |
|                              | References in this document                                                |
|                              |  Reference               Kind      Version  Encoding  State                |
|                              |  cluster/example-token   string ▾  [1]      none ▾    declared [Undeclare] |
|                              |  registry/example-pass   string ▾  [1]      none ▾    declared [Undeclare] |
|                              | Embedded documents   None.   [Add embedded document]                       |
|                              | Text values not marked as secret                                           |
|                              |  Save stores these 5 text values as written unless you mark them.          |
|                              |  Numbers and yes or no values are not listed. The page's list of           |
|                              |  secret fields does not find every secret.                                 |
|                              |   doc[0]/machine/type                       [Mark as secret]               |
|                              |   doc[0]/machine/certSANs/0                 [Mark as secret]               |
|                              |   doc[0]/machine/certSANs/1                 [Mark as secret]               |
|                              |   doc[0]/machine/sysctls/vm.max_map_count   [Mark as secret]               |
|                              |   doc[1]/labels/team                        [Mark as secret]               |
|                              | [Save]  [Revert to base]  [Remove]                      (author)           |
|                              | After a refused Save that names a reference or a path:                     |
|                              |   the refusal   [Go to field]                                              |
+------------------------------+----------------------------------------------------------------------------+
| Not rendered yet. A machine's configuration exists only after publication (gap G5).                       |
| [Publish] (publisher)        [Discard draft] (author)                                                     |
+-----------------------------------------------------------------------------------------------------------+
```

The wireframe shows what the draft page holds. Where each part sits (Publish this draft in the page header, Add fragment in the
Entries panel, Discard draft alone in the last panel) is drawn by the [console layout design](../design/console-layout.md).

Fragment entry: the layer, and the document as fields or as text. Above the layer a sentence says who gets a fragment
(only a machine whose assignment selects it), and under it a sentence says what the layer does, with a line for the chosen
layer. The kinds of a new document stand under group headings.
The drawing shows the fields. Where the draft's
cluster has a Talos schema and a list of secret fields, and the text parses and holds settings, the entry opens as
fields; otherwise it shows the text with one sentence that says why. [Edit as text] and [Edit as fields] switch
between two views of one held text, so an unsaved edit survives the switch. Each document shows the settings its
text sets, in groups, each with the schema's description. A single field is a control. A list is rows with
[Move up], [Move down] and [Remove], and the focus stays on a moved row. A map is rows of key and value with
[Remove], and a key is not renamed. An add control under a document, object, list or map adds one setting, row or
key. A field the console lists as secret shows no value box and no value: it takes the name of a secret the cluster
already holds, with its kind, version and encoding. [Mark as secret] on a single field or row adds its path to the
marks, and a marked field shows no value either. A shared fragment offers neither the reference control nor
[Mark as secret]. What the fields cannot show is under Other settings or stays in the text, and an Other settings row
that holds a listed or marked value prints no line. The marks, the references, the embedded documents and the list
of unmarked text values above [Save] show in both views. A mark follows its row through a move or a removal in the
fields; a mark whose row was removed, or that the page cannot place, waits under the marks, and [Save] sends nothing
until each is decided. After a refused [Save] that names a reference or a place in the text, [Go to field] moves, in
the fields, to the field or the Other settings row, and opens the text with the place selected where the fields have
none; in the text it selects the place.
[Configuration editing §4](configuration-editing.md#4-the-editing-model) says what the fields write, what stays text
and when a changed text moves nothing. Where the text below speaks of the editor's text, it is that one held text in
either view. A conflict shows Their text beside Your text, as text.

Profile entry: an ordered list of fragment revisions with [Move up], [Move down] and [Remove from
list] buttons per row, operable by keyboard. After a move, the focus stays on the moved row. The
pane says "A profile pins these fragment revisions. A later save of a fragment does not change the
pin." [Add profile] opens a new profile, and [Add to profile] adds the revision chosen in the
list. That list offers the draft's own revision of each fragment, and for a fragment the draft
holds no entry for, its head revision in the cluster. A pin that is no longer one of these shows
"pin is not current", and a Save that sends it gets a `422` that names its path, never a
revision. A profile pins 1 to 256 revisions, each once. [Save] and [Remove] follow the same `412`
rules as the fragment entry.

Assignment entry: the machine, the profile names in order, and the fragment names of each of the
six layers in order, from global to override. Each list has the same [Move up], [Move down] and
[Remove from list] buttons as the profile entry. [Add assignment] opens a new assignment and offers
the machines of the draft's cluster that the draft holds no assignment for, each as its short ID
and Talos endpoint. [Add to profiles] adds a profile that the draft holds or that the cluster
has a head revision for. The picker of a layer offers only the fragments of that layer. An
assignment selects 0 to 256 names in all, each profile once and each fragment once. An assignment
that selects nothing is valid: the machine's configuration is its import base plus the hostname fill that [compilation](compilation.md), "Which hostname wins", defines, and an empty
list says so, and says that a Save removes the selections of a machine that already has some. A name that is
no longer available shows "not available in this draft", and a Save that sends it gets a `422`
that names its path. [Show composition and references] reads on demand, one read at a time, and
counts the reads. It lists the composition order and the state of each reference of each
fragment: declared, carried and not declared, or declared and not in the document. It shows names,
kinds and versions, never a document or a value. [Save] and [Remove] follow the same `412` rules
as the fragment entry.

On a `412`
the editor keeps the unsaved text, shows "Someone changed this draft (revision 7). Your text is
not saved." and offers [Show their change] and [Copy my text into the new revision], never an
automatic overwrite. [Copy my text into the new revision], [Save] and [Remove] wait until
[Show their change] put their text in the editor. If the entry has a new revision, only the read
of that revision puts their text there. If their change removed the entry, their text is empty.
A second `412` after their text shows keeps the editor's text at that moment as the operator's
text. If [Show their change] is clicked again, [Copy my text into the new revision] waits until the
draft read that it starts answers. After [Remove], the conflict keeps the operator's text for [Copy
my text into the new revision].

A draft read can show another author's change to the entry without a `412`. Examples are the read
after [Show their change] on a Discard's `412`, and the read after a Save that ended while the
operator left the draft and opened it again. Their text, or the removal, then goes into the
editor in the same way. Text typed since the last read or save is kept for [Copy my text into the
new revision], and is never saved over their change unseen. A read that arrives before the
pane's own Save or Remove has its answer can show that write's own change. Such a read opens no
conflict and keeps the editor's text. If another author changed the entry before the write, that
write gets a `412`. If the write's last answer is neither done nor a `412`, the change that read
showed goes into the editor as theirs, and the typed text is kept for [Copy my text into the new
revision]. A done Save does the same, unless that read shows the revision that the Save created.
The answer to the Save names that revision. If the answer or the read names no revision, the text
tells: a read with the text that the Save sent stays the Save's own, and a read with other text
shows as theirs. A done Remove shows any text that such a read named, because a Remove
creates no text revision. While the pane's own Save or Remove has no answer, a read of a revision
that the pane has not read before counts as another author's change, also when its text equals the
saved text. A read again of the revision that the pane already shows does not. When nothing was typed
since the last read or save, a read of another author's text shows at once. A done write keeps
that text as the entry's text, with no conflict and no unsaved text. Text typed after that read is
kept for [Copy my text into the new revision]. An unknown outcome is not the last answer while
[Repeat exactly] can still send the write.

The same rule applies after their text shows. If a later read shows another author's newer text,
or their removal, the editor shows that change. Text typed since their text showed is kept for
[Copy my text into the new revision]. The pane's own Remove keeps its text, and a read of the
pane's own Save opens nothing. A removal that such a read shows while the pane's own Save or
Remove has no answer yet is held back in the same way. If that write fails, the editor shows the
removal. A done Save shows it too. A done Remove shows a newer text of theirs, read while it had
no answer, and keeps the operator's text for [Copy my text into the new revision].

[Add fragment] refuses a name that the draft already holds, a removed entry included, and points
to that entry in the list. Once the new fragment is saved, the pane edits the entry that it
created.

Until the pane read the revision that the draft shown names, the pane shows "Reading the entry's
text.", takes no edit and sends nothing. This also applies when a later draft read names a newer
revision, the revision of the pane's own Save included. If that read fails, the pane offers [Read the entry again]. A draft read again also reads
it again. A read that began before a write finished counts as failed, because it may name the revision from before that write. While a `412` waits for [Show their change], a failed revision read keeps it waiting. After [Remove], the draft stores the removal: the text still in the editor is
unsaved, and leaving or switching entries asks first.

[Sign out] asks first while an editor holds unsaved text. When the installation's epoch changes,
a page that holds unsaved text stays shown while the shell reads the server and the identity
again. It also stays if one of those reads gets no answer or a server error, with that failure
shown above it. Its actions stay disabled until the operator opens another page, so it sends
nothing. The operator can copy the text out, then open the page again.

After a Save or Remove is done, the draft page shown at that moment reads the draft again. Until that read shows, [Save] and
[Remove] send nothing, also in an entry the operator opened again meanwhile. If that read fails,
the page offers [Read the draft again], which keeps the editor's text.

[Revert to base] puts the base revision's text in the editor, not saved. Save then writes it as
a new revision of the entry, and the entry stays in the draft. (2026-11-01, lead ruling: no route
drops a draft entry; Revert to base restores the base text for saving, and the saved entry is a
new revision whose content equals the base). After a `412`, [Revert to base] waits until
[Show their change] put their text in the editor: until then the editor holds the operator's text
that the conflict keeps.

A `412` on [Discard draft] shows "Not discarded: someone changed this draft since this page read
it." and offers [Show their change]. While an editor holds unsaved text, that button reads nothing
and asks the operator to save the text or switch entries first.

The editor lists a reference whose name is quoted, or stands on the line after its `!bwref` tag.
The editor also lists a name that follows one anchor (`!bwref &e x/foo`), but only where the scalar
clearly ends; for any other shape with an anchor it lists nothing, and the server's check decides.
A stream that starts with a byte order mark lists no value after an anchor.
The cases are listed in the comment above `anchoredContinues` in `web/src/position.ts`.
It also lists a name in a block scalar on one content line, if strip chomping (`|-` or `>-`) drops
the line break after it or that line ends the document. A double-quoted name that continues after
an escaped line break is listed too. A CRLF, a carriage return alone, and U+0085, U+2028 and
U+2029 each count as one line break, as the server reads them. A block scalar is not listed where
the server refuses the document: content that is not indented past its key (also after a sequence
dash), or a blank line with a tab in or after the scalar. A block scalar with an indentation
indicator is not listed either. The server still checks that reference. A key that follows the tag
is not its name.

A plain `!bwref` value can go on to the next line. The editor reads that line as part of the value,
and lists nothing, in these cases. In block context the line must be indented past its parent. Then
a line that starts with `,`, `]` or `}` is text. A line that starts with `- `, `? ` or holds a key
(`k: v`) is text where the parent line shows a plain key, a quoted key with no quote character inside
or a dash. Under a compact parent such as `- - ` or `- k:` a `- ` or `? ` line is text only when it is more indented than the compact collection, whose column is that of the key after the indicators (`- k:` gives 2), or of the last indicator when only properties follow. At that column or left of it, the line ends the value. A quoted key
with a doubled or escaped quote (`'a''b': !bwref x/foo`) is not read as a parent, so such a line still
ends the value and the editor lists a name where the server lists none. A tab after the colon is a blank like a space. A tab after a dash is not: the server refuses the document. One anchor between the parent and the tag (`k: &e !bwref x/foo`, `- &e !bwref x/foo`) or after the colon or dash of the parent line (`k: &e`, then the tag on the next line) changes nothing: the parent is still the key or the dash. A space or a tab may follow that anchor on a key line and on a dash line. Two anchors make the server refuse the document. A line of Unicode spaces is text, not blank. A line that
starts with a no-break space has text at column 0, so it is no indentation. A tag that starts its own line is read against the
line above only where that line is a plain or quoted key with nothing after its colon, or a lone dash. Under a compact
parent such as `- k:` a next line that is a sibling key (`y: v`), or a sequence entry at the column of the collection or left of it, ends the value, and
an ordinary indented line goes on. A key line that is more indented than the holder goes on too, with or without an anchor. The holder is the key, at the column after the dash for `- k:`, or the dash itself for a lone `- `. The server refuses such a document, so the editor lists nothing. A key line at the dash column of a lone dash whose parent key is less indented (`a:`, then `  - !bwref x/foo`, then `  j: v`), and a value indicator line in a flow mapping, are known limits: the editor lists the name and the server refuses the document. Where the dash stands at the column of its parent key (`a:`, then `- !bwref x/foo`, then `j: v`), the key line belongs to the enclosing mapping, the server accepts the document and the editor is right. A line that holds only an anchor is no parent: the key above it is. An anchor before the tag on its own line (`&e !bwref x/foo`) is no text: the
parent is the line above, as for the tag alone. A byte order mark at the start of the stream is no text
and no column. A root scalar is a tag on the line of `---`, or the first text of a
document, with only anchors and blanks before it, also when an anchor stands on a line of its own. It goes on at every next line with text, also at column 0, and a
line that starts with `- ` or `? ` is text there. A key line after it makes the server refuse the document. In flow context
the indent does not count. The next line is text unless it starts with `,`, `]`, `}` or `: `. A line that
starts with `?`, `[` or `{` also ends the scalar for go-yaml, which then refuses the document. The editor
reads such a line as text, so it goes on and lists nothing, as for a refused document. The
editor skips blank lines between. A `---` or `...` marker and a directive line each end the value.

The owner decided (BW-606-tag-handles-1, 4 November 2026) that the editor reads a tag the way the
server's parser does. This is option A of the
[tag handle record](../design/research/20261104-tag-handle-resolution.md). The editor resolves the
tag through the `%TAG` directives of its document, and the directives end with that document. It
lists a reference for every spelling that resolves to `!bwref`: the plain form, the verbatim form
`!<!bwref>`, a handle prefix that holds part of the name, and a percent escape. A tag that resolves
to another tag, such as `!!bwref`, is not a reference. Option B, to accept the gap, closes nothing.
Option C, the verbatim form alone, leaves the prefix split and the percent escape open, which is how
the six separate fixes of #598 went.

The editor accepts `%YAML 1.1` only, as the server's parser does. A document lists nothing when the
parser refuses it in one of the shapes named here. The last paragraph of this section states what
remains open. The parser refuses a directive line it cannot read, a `%YAML` line or a `%TAG` handle given twice, a directive line or a `---` or `...` marker inside an open flow collection, and
directives with no `---` after them. A directive line in the first column after block content ends
the document and opens the directives of the next one. That line also ends a plain value, so an
indented line after it does not continue the value. The parser also refuses content after `...`
that has no `---`, which includes text on the `...` line itself, a handle that the document does not declare, a bad percent escape, and a tag that
a character outside the tag characters ends, such as `!bwref}`. It also refuses a node with two
tags, with an anchor between them or not. The two tags can stand in two block lines: the first line
holds a tag and no content, and the next line with text is more indented. Blank lines and comment
lines between them do not matter. A tag before a key in that next line belongs to the key, so the
document stays valid. It refuses a `%` where a token
starts, such as an indented `%` line after a quoted scalar or a `%` after a closing quote, bracket or
alias. It refuses a `---` or `...` marker in the first column of a quoted
scalar. In a flow collection a plain scalar ends at `?`, and a `?` right after a scalar, with no
comma, is an error: the parser refuses it. The parser then refuses the whole stream. The editor blanks only the document with the
fault, so the other documents of the stream still list. A line that starts with `%` inside a quoted
scalar or a block scalar is text, not a directive. It is text too when a plain scalar goes on over
the line break inside a flow collection, as in `[a` followed by a `%YAML 1.2` line, because the
parser ends that scalar at a marker or a comment only. A comment, a quote, a comma or a tag before
the line makes it a directive again. A marker in the first column of a quoted scalar is not text:
the document that holds it lists nothing, and the editor still reads the line as quoted text.

This list of refused shapes is not complete. The editor can still list a name in a document that the
parser refuses, in shapes that this specification does not name. The server's check decides such a
document. The [tag handle record](../design/research/20261104-tag-handle-resolution.md), section
"Sweep of set S8", counts 85,552 documents of that kind in set S8, in which the scanner on main still
listed a name when the record was written. It gives no later count. This specification does not
decide whether to close the gap in code.

If the operator edited the marks after a refusal,
[Go to field] finds the refused line where it is now. If that line is gone, it focuses the marks field and selects nothing.

## W5a. Import start and import page

Decision B15 gives these two pages no layout, and this note records the one that was built. This
wireframes document stays authoritative for the review in W5.

```text
Start import                              Import ing_6fd…q2la: paused
Machine  [mch_b3c… (192.0.2.7)  v]        State, kind, staging, machine, draft, operation,
Draft    [Fix the NTP servers   v] [Create draft]   review, owner generation, lease, expiry
Source   (o) Read from the machine        What this state allows (one line)
         ( ) A document, pasted or from a file
         Document (YAML) [ ... ]          Progress of operation op_zcf…fw5m
Staging  (o) Encrypted  ( ) Transient     1. started
[x] Pause for review before the draft     2. paused (generation 1)
    changes (encrypted staging only)      Paused for review (expires 14:52).
Marks, one path per line [ ... ]
[Start import]
```

The start page sends the draft's ETag as `If-Match`, read once when the page holds none. The text
of a document and the marks live in the page's memory only and are emptied when the start has any
outcome. The import page follows the operation as the progress reader of client contracts §8.6
does. It stops at a terminal state, a pause, a `resume-failed` event, or a lease that has lapsed.
Controls to continue, take over or abandon belong to W5 and to the pages that follow it.

## W5. Protected import review

```text
+-------------------------------------------------------------------------------------------+
| PROTECTED REVIEW  Import ing_6fd…q2la  machine mch_b3c…  paused, generation 1             |
| This may contain secrets nothing has recognised yet. This page stores none of it; screen  |
| capture and copying by hand are outside its control.                                      |
| Review expires 14:52 (in 38 min).                                                         |
+-------------------------------------------------------------------------------------------+
| doc[0]                                                                                    |
|   machine.install.disk: /dev/sda                                                          |
|   machine.files[0].content: "token = BWSYNTH-example"           [Mark as secret]          |
|   machine.ca.key: !bwref talos/ca-key (matches the cluster's stored key)                  |
+-------------------------------------------------------------------------------------------+
| Marked in this session: doc[0]/machine/files/0/content                                    |
| [Send marks]   [Continue import]   [Abandon import]                                       |
+-------------------------------------------------------------------------------------------+
```

No copy, download, print styling or browser history entry for this view; it is fetched on
demand and cleared on leaving the page. A refused mark says "The mark was not applied: it was
refused (validation-failed, rule mark-kind, the mark at position 0 (the first is 0))" and never echoes the path. "Continue" ends with "The draft changed after this
import started; the import was not applied and is abandoned" when the draft moved, and offers
[Import again] against the draft's current revision; the claim is already abandoned.

## W6. Release and rendered review

```text
Release rel_h7rt…2bd   cluster cl_9fd… (lab-a)   published 10:02 by ops-ben (publisher)
Renderer: contract v1.14 · machinery v1.14.7 · Kubernetes v1.36.2
+-------------------------------------------------------------------------------------------+
| Source revisions this release was built from (these are not configuration)               |
|   fragment    cluster-base    frv_5cz…h1ma  ▸                                             |
|   fragment    worker-labels   frv_3jn…k4ma  ▸                                             |
|   fragment    worker-sysctls  frv_8wq…c3ra  ▸                                             |
|   profile     workers         prv_7ce…m2qa  ▸                                             |
|   assignment  mch_b3c…        asr_5qp…d7fa  ▸   (+3 more, one per covered machine)        |
+-------------------------------------------------------------------------------------------+
| Rendered configuration per machine (4 covered)                                            |
|   mch_b3c…aa2q  validated: metal  [Open rendered configuration]  [Plan apply] (publisher) |
|   mch_k2p…7xqa · mch_tqhc…35uq · mch_w4ze…n3fa   (same actions per row)                   |
+-------------------------------------------------------------------------------------------+

Rendered configuration: mch_b3c…aa2q in rel_h7rt…2bd (redacted)
  Hostname                                                  <- a heading of its own, above the configuration
  Hostname: node-a, taken from the machine's name.          <- A9 item 7: the sentence of the release's hostname source
  machine:
    registries: … auth:
      username: ci-pull
      password: [secret registry/example-pass, version 1]      <- badge for <redacted:registry/example-pass@1>
  ---
  apiVersion: v1alpha1
  kind: KubeNodeConfig
  labels:
    team: storage
  Provenance (secret references only)
    registry/example-pass v1  from frv_3jn…k4ma doc[0]/…/password  -> doc[0]/…/password
```

Withheld variant: the rendered panel reads only "Configuration not shown: it could not be
redacted." with no document area. It is never an empty editor.

For a machine with no `Applied`, such as one just imported from an existing cluster, the row
offers [Plan adopt] instead of [Plan apply]: an `apply-config` plan is refused until
the machine is adopted
([§5.3](operator-experience.md#53-protected-import-with-review)).

## W7. Plan and approval

Shown signed in as ops-ben (warden), who created the plan and published the
release, as in [§5.6](operator-experience.md#56-plan-and-approval).

```text
Plan pln_f645…cawy   (•) Proposed — not approved, nothing will run   expires in 23 h 59 min
+-------------------------------------------------------------------------------------------+
| Target      machine mch_b3c…aa2q · 10.5.0.5:50000 · cluster cl_9fd… (lab-a)               |
|             route 10.5.0.5:50000                                                          |
| Operation   apply-config, mode no-reboot                                                  |
| Release     rel_h7rt…2bd (the machine's Desired)                                          |
| Bound to    assignment asr_5qp…d7fa · baseline revision 4 · drift record none · epoch …   |
| Limits      transport 1 min · verification 10 min · observation age 5 min · attempts 3   |
| Created by  ops-ben (publisher)                                                           |
+-------------------------------------------------------------------------------------------+
| Evidence                                                                                  |
|  Validation  passed at publication (contract v1.14)                                       |
|  Dry run     not available (the PoC has none)                                             |
|  Change      whole redacted configuration, applied rel_9vbn… -> rel_h7rt…                 |
|              KubeNodeConfig labels.team: (absent) -> storage                              |
+-------------------------------------------------------------------------------------------+
| (•) Self-approval, predicted: you created this plan and published this release, and you   |
|     authored no fragment, profile or assignment revision in it. Import-base authorship    |
|     and automation you own are not predicted. The approval records the actual reasons.    |
|     Allowed and marked.                                                                   |
| Pressing Approve records your approval of this plan. The controller re-checks the plan    |
| at use time; it applies it only if every check passes.   [Approve]  (warden, human)       |
| [Cancel plan] (creator publisher, else warden)                                            |
+-------------------------------------------------------------------------------------------+
```

Variants: diff withheld ("The change cannot be shown"); adopt plan shows "Sends nothing.
Records the machine's current configuration as applied" and the `pendingConvergence` result;
revert shows "(•) Overwrites the drifted configuration, which no reviewer has seen"; approved
shows the approval with its recorded self-approval reasons,
[Revoke approval] and "Revoking after the controller commits does not stop an attempt already
recorded"; expired, cancelled and revoked are terminal badges with their reason. Where a standing
rule approved the plan, the word "rule" in "approved by rule …, written by …" links to the rule's
page ([W12](#w12-standing-approval-rules)).

## W8. Operation timeline

```text
Operation op_q8r…t2na   apply-config   (•) Unresolved — outcome unknown
machine mch_b3c… · plan pln_f645… · attempt 1 of 3
+-------------------------------------------------------------------------------------------+
| 10:06:02  committed     controller ctl-b, generation 3                                    |
| 10:06:03  sending       route 10.5.0.5:50000                                              |
| 10:07:03  no response before the transport deadline                                       |
| 10:07:03  unresolved    An admin must account for attempt 1.                              |
|                         No conflicting work on this machine proceeds until then.          |
+-------------------------------------------------------------------------------------------+
| Live: connected (resumes after a drop)   [Open in Recovery] (admin)                       |
+-------------------------------------------------------------------------------------------+
```

There is no retry button. A stream reset after a restore replaces the list with "The
installation was restored; events replayed from the start".

## W9. Drift decision

```text
Change on the machine: Machine lab-a-cp1                                          (•) Frozen
Opened by the read at 2026-11-01 09:41, last seen in the read at 2026-11-01 09:46. Late landing: no.
What changed is not shown: Bronzeward can show it only by importing it (gap G7).
+-----------------------------+-------------------------------+-----------------------------+
| Freeze                      | Adopt                         | Revert                      |
| Stop new commitments and    | Record the node's bytes as    | Put Desired rel_fgqv… back. |
| attempts while you decide.  | Applied for a newly published | Overwrites the change.      |
| Does not stop an attempt    | release. Its compiled bytes   | 1 Plan apply-config         |
| already recorded.           | may differ: the adopt plan    |   (publisher)               |
| (•) already frozen          | reports pendingConvergence.   | 2 Approve  (warden)         |
|                             | 1 Import it for adoption,     | 3 Unfreeze (warden)         |
|                             |   review and mark  (warden)   |                             |
|                             | 2 Publish  (publisher)        |                             |
|                             | 3 Plan adopt, approve         |                             |
|                             | Sends nothing to the machine. |                             |
| [Unfreeze] (warden)         | [Start adoption]              | [Plan revert]               |
+-----------------------------+-------------------------------+-----------------------------+
```

The page is `/machines/{id}/drift`, reached from the machine page ([W3](#w3-machine-detail)), and it says where to go
next: a note under the title and a link back to the machine. Its first lines are the record in words. The API serves no
drift opening time, so each time is that of the observation that opened the record and of the one that last saw it, read
from the machine's observations, with its date; an observation the page does not hold has no time, and the line says
so. A late landing names the operation it may be the late result of. A newer read that could not read is told with its
causes, as the machine page tells it. No identifier is link text or a first column: the machine's identifier is the
detail line's. The page draws each choice with its steps and the role each step needs; a control without its role is
disabled with the reason ("Needs warden"), and a send forced past it shows the server's 403 and what the route
accepts. [Freeze] and [Unfreeze] take a reason of 1 to 1024 bytes. [Start adoption] opens the import wizard as a drift
adoption of this machine, and the page goes no further than the wizard's review. [Plan revert] opens the create-plan
page with the machine's Desired release and apply-config, and the server binds the open drift record to the plan. A
refusal is shown where it happened, in the words the other pages use for it: a scope's refusal names the scope and says
nothing about the start mode, and a server started for recovery refuses the process-wide way (a freeze before the
recovery entry, an unfreeze until the server is restarted normally), without a scope. The plan page of a revert on a
frozen machine says that the freeze holds the plan and links back here for the unfreeze.

With no open drift the page says so and why (only a read that differs from Applied opens one) and draws no adoption or
revert choice, since there is nothing to adopt or revert. It still offers [Freeze] to a machine that is not frozen, and
[Unfreeze] to a frozen machine, with the sentence that the machine is frozen: a machine frozen while its drift closed,
or frozen by hand, reaches its unfreeze from the machine page's standing link.

## W10. Recovery console

```text
Recovery   (•) Recovery mode on since 10:42   epoch ep_r2l…   entry by ops-carl
Restored: database backup taken 10:20; stopped at 10:31
Server started for recovery (as GET /server reports; G14): plan creation, approval and
unfreeze wait for its normal restart; publications it accepts complete only after that
restart. Imports complete on it.
+------------+--------------------------+--------------------------------------+------------------+
| Machine    | Scope state              | Next step                            | Decision         |
+------------+--------------------------+--------------------------------------+------------------+
| worker-1   | pre-restore-unaccounted  | Account the scope.                   | [Account scope]  |
| worker-2   | ready                    | Release the scope. A release is not  | [Mark] [Release] |
|            |                          | an approval.                         |                  |
| worker-3   | ready                    | Release the scope. A release is not  | [Mark] [Release] |
|            |                          | an approval.                         |                  |
| worker-4   | unresolved               | An operation holds it: classified    | [Mark]           |
|            |                          | after the normal restart, then mark  |                  |
+------------+--------------------------+--------------------------------------+------------------+
The form below is on the row of a pre-restore-unaccounted scope, in its Decision column; it is the command's
`recovery scope-account` in the console. Each observation is a choice with its purpose, when it began,
when it was recorded and its resource version; one that cannot be the start or the end is off, with the
reason after it ("its purpose is completion, not recovery", "it began before the start observation was
recorded", "it read no machine-configuration resource version"). Where the page can name the deadline the settle
counts from, the Start choice marks the one observation the server accepts, the first after the deadline that
read one of identity, running version and configuration, and gives each other its reason; where it cannot (a
scope whose machine has more than eight apply operations, or one that could not be read) it says the server
decides. A server refusal shows in place with
the next step of its cause (the table of `recovery scope-account`).
Mark and Release are one press for one machine, with no control for all scopes. The answer stays in
the row: "Scope marked blocked, was blocked (act …). Missing identity: the identity the node showed is
not the one the machine record binds, or a later observation showed another. Next: fix what is
missing, then mark the scope again." or "Scope released, was ready (act …). A release is not an
approval: it approves no plan and sends nothing, and a plan still needs its own approval."
| [Exit recovery]~ 4 scopes not released (ready is not released)                            |
| Drafts, imports and publication remain available: a scope blocked by a lost key leaves    |
| that state through a newly published release that leaves unreleased scopes' assignments   |
| unchanged; one that changes them fails recovery-mode-active, or scope-busy first where an |
| operation holds the scope.  [Open Drafts and releases]                                    |
+-------------------------------------------------------------------------------------------+

Account scope mch_k2p…7xqa (pre-restore unaccounted)
  Restore stopped      10:31
  Start observation    [obs_a… ▾]  must be the first successful read after the latest of the
                                   stop plus the maximum transport deadline and any restored
                                   unaccounted attempt's transport deadline
  End observation      [obs_b… ▾]  recovery observations only; must begin at least the
                                   settle floor after the latest of that point and the start.
                                   Settle floor 30s, maximum transport deadline 2m, as
                                   GET /server serves them (G17).
  Resource version     read at both ends, unchanged between them
  Explanation          [______________]  required if the resource version moved
  This records your judgment that no request sent before the restore, from any attempt the
  restored journal shows or one it lost, can still land. It may already have landed; nothing
  here shows whether it did. The settle floor is a minimum wait, not a proven bound: a later
  landing can overwrite work admitted after release, and would be seen only as drift at a
  later observation.
  Machine worker-1, cluster prod.                                [Record accounting]

Recovery of the operation: apply-config on worker-1 (unresolved)      /recovery/operations/op_…
Decides an operation whose outcome is not known. Take over moves it to this server and sends
nothing to the node. Resolve as cancelled ends an operation with no attempt. Both need the
admin role and a reason, which is the record.   [Back to the operation]
State: unresolved. Machine worker-1. No attempt is recorded. Owner generation read: 3.
Take over
  Move the operation to this server instance, from the owner generation read from its events
  and attempts. The server refuses a generation that is not current, and then nothing changed.
  Reason (at most 1024 bytes) [______________]   [Take over]
Resolve as cancelled
  Cancel an operation that has no attempt. This action sends nothing to the node and records no
  remote outcome. No recorded attempt does not prove that nothing was ever sent: after a restore
  the journal can lack an attempt, and nothing shows whether anything landed.
  Reason (at most 1024 bytes) [______________]   [Resolve as cancelled]
  With an attempt recorded: "1 attempt is recorded, and the request may have landed: an attempt
  is accounted for, not cancelled." The control is off.
```

## W11. Empty, withheld, error and offline states

```text
Empty:      No drafts yet. A draft collects changes before they are published. [Create draft]
Withheld:   Configuration not shown: it could not be redacted.
Unread:     Observed: not read at 09:46 — node unreachable; provider access denied.
Refused:    Not saved. The server checked this and found it not valid. Change what it points
            at; the server's explanation follows. The server says: "registry/x" has no
            declaration. [Go to field]
            ▸ Reference for a bug report   (closed; opens to the status, code, rule, scope and
              request number, with [Copy])
            One sentence per problem code, then its next step; the code, the rule, the scope and
            the request number are in the reference, never in the sentence. A `409
            recovery-mode-active` with a `scope` member adds "This applies to one part of the
            installation only. This answer says nothing about the start mode."
Conflict:   Someone changed this draft (revision 7). Your text is not saved. [Show their change]
Unknown:    Unknown whether this was saved: the connection dropped. Check the current state
            before you do it again. [Repeat exactly]
            (same request, same key; offered only while this page holds the request,
            for the same sign-in and last-seen epoch; otherwise [Show current state]; the notice
            never says to try again)
Set aside:  Your sign-in or the installation's epoch changed. A change with an unknown
            outcome is pending: it may already have been committed. It was not repeated,
            and repeating it stays disabled. [Show current state]
Offline:    Offline since 10:12. Showing data read at 10:11. Actions are disabled.
Human only: This action needs a person signed in; automation tokens cannot approve.
Not accepted: Not accepted by this installation. Sign in again. [Sign in again] — text
            you have not sent is kept on this page.
```

Every state text is announced as a status message without moving focus, and every badge has
its text in the accessible name ([§13](operator-experience.md#13-usability-and-accessibility-acceptance)).

## W12. Standing approval rules

Built ([journeys §5.10](operator-experience.md#510-standing-approval-rules)). Desktop width. Shown signed in as ops-ben (warden); identifiers are secondary.

The list, `/clusters/{id}/rules`:

```text
Standing approval rules · cluster lab-a                                      [Write a rule]  (warden, human)
A rule approves a fitting plan as it is made, with no person looking at it. The apply page and "Adopt these
machines" never use one.  ← lab-a                                                        State: all ▾
+---------------------+----------------------+--------------------+-----------------------------+----------------+----------------+----------------------------+
| State               | Plan kind            | Machines           | Approved content            | Author         | Expires        | End                        |
+---------------------+----------------------+--------------------+-----------------------------+----------------+----------------+----------------------------+
| (•) Active          | Apply without reboot | worker-1, worker-2 | worker-base, ntp, labels  ▸ | Ben Okafor     | 7 Dec 00:12    | —                          |
| (•) Revoked         | Adopt a machine      | every worker       | worker-base, ntp          ▸ | Ben Okafor     | 12 Dec 09:00   | by Anna Example, 29 Nov    |
| (•) Expired         | Apply without reboot | worker-1           | labels                    ▸ | Anna Example   | 20 Nov 17:30   | expired 20 Nov             |
| (•) Earlier epoch   | Apply without reboot | every worker       | ntp                       ▸ | Anna Example   | 2 Dec 11:00    | before recovery: write new |
+---------------------+----------------------+--------------------+-----------------------------+----------------+----------------+----------------------------+
Showing 4 of 4. Empty: "No standing approval rule for this cluster. Every plan waits for a person." [Write a rule]
```

▸ opens the rule's page. A person without `warden` sees `[Write a rule]~ needs warden`; on a
recovery-start server, `[Write a rule]~` with the reason of
[§5.10](operator-experience.md#refusals).

The form, `/clusters/{id}/rules/new`:

```text
Write a standing approval rule · cluster lab-a                                                  ← Rules
Choose what may be approved without you. Nothing is chosen at first except the release and the expiry.
+-- 1. Plan kind ---------------------------------------------------------------------------------------+
|  ( ) Adopt a machine      (•) Apply without a reboot                                                  |
+-- 2. Machines ----------------------------------------------------------------------------------------+
|  ( ) Every worker, one added later included       (•) These workers:                                  |
|      [x] worker-1     [x] worker-2     [ ] worker-3                                                   |
|  The role shown is that of each machine's newest import. The server judges it from the release when   |
|  a plan is made. No rule fits a control plane machine's plan.                                         |
+-- 3. Content, from release ---------------------------------------------------------------------------+
|  Release  [ published 29 Nov 14:02 by Ben Okafor, from draft "ntp servers" ▾ ]   (newest)            |
|  Tick   Kind       Name           Scope    Saved                      Composed for                   |
|  [x]    profile    worker-base    shared   20 Nov 09:12 Anna Example  worker-1, worker-2             |
|  [x]      fragment ntp            shared   29 Nov 13:50 Ben Okafor    worker-1, worker-2  (pinned)   |
|  [x]    fragment   labels         cluster  28 Nov 08:01 Ben Okafor    worker-2                        |
|  [ ]    fragment   sysctls        cluster  27 Nov 07:00 Anna Example  worker-2                        |
|  [Tick all that worker-1 composes] [Tick all that worker-2 composes] [Tick all listed]                |
|  worker-1: this release composes only ticked revisions.                                               |
|  worker-2: not ticked: sysctls (saved 27 Nov 07:00).                                                  |
+-- 4. Expiry and reason -------------------------------------------------------------------------------+
|  Ends [ 7 ] days (1 to 30) after it is recorded: about 7 Dec 2026 00:12 UTC                           |
|  Reason     [ NTP and labels, this week                                                             ] |
+-- 5. What this records -------------------------------------------------------------------------------+
|  This records a standing approval rule written by you. For 7 days from when it is recorded (until    |
|  about 7 Dec 2026 00:12 UTC), a plan … (the whole text of journeys §5.10 step 8)                     |
|                                                                        [Write rule]  (warden, human)  |
+-------------------------------------------------------------------------------------------------------+
```

`[Write rule]~` while a choice is missing, with the reason ("tick at least one revision", "choose a
machine", "write a reason").

A rule's page, `/rules/{id}`:

```text
Standing approval rule · cluster lab-a   (•) Active — approves fitting plans until 7 Dec 00:12      ← Rules
+---------------------------------------------------------------------------------------------------+
| Plan kind   Apply without a reboot              Machines   worker-1, worker-2                     |
| Author      Ben Okafor (warden)                 Written    30 Nov 2026 00:12 UTC                  |
| Expires     7 Dec 2026 00:12 UTC                Reason     NTP and labels, this week              |
| End         none                                Epoch      ep_r2l…                                |
+-- Approved content -------------------------------------------------------------------------------+
| Kind       Name           Scope     Saved                                                         |
| profile    worker-base    shared    20 Nov 09:12 by Anna Example                                  |
| fragment   ntp            shared    29 Nov 13:50 by Ben Okafor                                    |
| fragment   labels         cluster   28 Nov 08:01 by Ben Okafor                                    |
| ▸ Identifiers                                                                                     |
+-- Revoke -----------------------------------------------------------------------------------------+
| Reason  [                                                                                       ] |
| This records the rule's end, by you. The rule approves no further plan. A plan it approved since |
| the last recovery and not yet committed can no longer run. A committed operation is not stopped,  |
| and a plan a person approved after a recovery is not affected.                                    |
|                                                               [Revoke rule]  (warden, human)      |
+---------------------------------------------------------------------------------------------------+
```

With an end recorded, **End** reads who, when and why, or "its author no longer holds warden", and
the Revoke panel is absent.
