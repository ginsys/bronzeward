# Operator experience: bronzewardctl and web UI journeys

**Status: accepted for implementation** by the owner on 25 October 2026 at 21:42 CET, in the
campaign coordination session, answering whether to accept milestone 04 with the refined scope of
[#254](https://github.com/ginsys/bronzeward/issues/254) and
[#255](https://github.com/ginsys/bronzeward/issues/255): "A". This
document sets out the operator journeys for a
`bronzewardctl` command-line client and a web interface over the existing management API, for
[Design the operator journeys for bronzewardctl and the web UI](https://github.com/ginsys/bronzeward/issues/252)
in [04 - Operator experience: CLI and web UI](https://github.com/ginsys/bronzeward/milestone/4).
It specifies no client implementation, frontend framework, login flow, hosting model,
distribution target or credential policy, and it adds no API route. The linked
[wireframes](operator-experience-wireframes.md) are part of this document.

**Accepted.** The recommendations C1-C5 of [§12](#12-alternatives-and-recommendations) are
accepted with this document; C4, the protected review in the CLI, as
[client contracts §11.3](client-contracts.md#113-cli-review) qualifies it. This document is not a
usability or accessibility measurement: the tasks of
[§13](#13-usability-and-accessibility-acceptance) are run on the implemented clients.

**Facts and proposals are kept apart.** A statement about existing behaviour cites the contract
section or the source line it comes from (`internal/api/routes.go:98` means that file and line at
revision `e1c8cb3`; a line citation into client code, `cmd/bronzewardctl/`, `internal/client/` or
`web/src/`, means that line at revision `5322ac7f`, where the clients were read when ginsys/bronzeward#262
moved statements from Proposed to current). The expected-epoch check that
[#293](https://github.com/ginsys/bronzeward/issues/293) added did not exist there, so the
citations in [§8](#8-states-every-view-must-handle) are read at the revision that lands
[#309](https://github.com/ginsys/bronzeward/issues/309), with that check applied, and the client citations of
the apply paragraphs of journey 5.6 are read at the revision that lands
[#1159](https://github.com/ginsys/bronzeward/issues/1159). Client behaviour this document proposes is
marked **Proposed**; with the acceptance above, the marker separates accepted client behaviour
from existing behaviour, and in §13 it keeps its meaning of a target for the owner to set. A
behaviour the API does not support today is listed in
[§11](#11-api-gap-audit) and is not presented as available.

## Contents

- [1. Scope and exclusions](#1-scope-and-exclusions)
- [2. What the operator must be able to tell apart](#2-what-the-operator-must-be-able-to-tell-apart)
- [3. Roles, humans and automation](#3-roles-humans-and-automation)
- [4. Command tree](#4-command-tree)
- [5. Transcripts](#5-transcripts)
- [6. Web interface](#6-web-interface)
- [7. Role journeys](#7-role-journeys)
- [8. States every view must handle](#8-states-every-view-must-handle)
- [9. Secret handling in the clients](#9-secret-handling-in-the-clients)
- [10. Action, route and role matrix](#10-action-route-and-role-matrix)
- [11. API gap audit](#11-api-gap-audit)
- [12. Alternatives and recommendations](#12-alternatives-and-recommendations)
- [13. Usability and accessibility acceptance](#13-usability-and-accessibility-acceptance)
- [14. Proposed refinement of the milestone tickets](#14-proposed-refinement-of-the-milestone-tickets)
- [15. Limits](#15-limits)

## 1. Scope and exclusions

The scope is the accepted configuration-control PoC
([design §18.2](../design/Talos_Configuration_and_Machine_Management_Design.md#182-phase-1---configuration-control-on-an-existing-cluster)):
record an existing cluster and its machines, import their configuration with secrets extracted,
edit native fragments, profiles and assignments, publish, plan, approve, watch the controller
apply, detect drift and adopt or revert it, and recover after a management-state restore.

Why this is needed: the PoC passed its technical acceptance, but the owner judged the operator
experience inadequate. The executable offers only `serve`, `migrate`, `token` and `orphans`
(`cmd/bronzeward/main.go:34-56`), there is no web UI, and the documented path is shell functions
around HTTP requests, JSON, resource identifiers and conditional headers
([timeline assessment §4](../design/research/20261020-poc-timeline-assessment.md#4-human-facing-usability)).
The operator walkthrough needs a `call` helper that threads a bearer token, `Idempotency-Key`
and `If-Match` by hand (`docs/operator/walkthrough.md:30-42`), polls for state, and extracts
references from review provenance with `jq` (`docs/operator/walkthrough.md:184-186`).

Excluded, as the milestone states: upgrades, reset, bootstrap and enrolment, new transports,
provider administration, general secret browsing, direct Talos control, a new credential policy
and production-readiness claims. The operator-access and
service-credential decisions ([#265](https://github.com/ginsys/bronzeward/issues/265),
[#266](https://github.com/ginsys/bronzeward/issues/266)) are not touched. Client authentication,
API behaviour and compatibility belong to
[#253](https://github.com/ginsys/bronzeward/issues/253), downstream of this document.

## 2. What the operator must be able to tell apart

Three questions raised about the PoC's output show where it misleads:
what the `sources` of a release are and where the configuration itself is; why a key in a YAML
document is empty; and whether an imported configuration was changed when a plan says it will
apply one. Each client view must answer these without the operator reading the specifications.
The examples below are synthetic. They do not reproduce any captured document, and no statement
here says which key was seen empty.

### 2.1 Source, release pointers and rendered configuration

| Thing | What it is | Where it is read | It is not |
| --- | --- | --- | --- |
| Fragment revision | An immutable native Talos YAML `document`, sanitized, plus its `declarations` (`internal/api/sources.go:53-70`); the server cannot promise the text holds no value nobody marked ([§9](#9-secret-handling-in-the-clients) item 9) | `GET /fragment-revisions/{id}` | A machine's configuration |
| Profile revision | An ordered list of fragment revision IDs (`internal/api/sources.go:72-78`) | `GET /profile-revisions/{id}` | A merged document |
| Assignment revision | For one machine: profile names and per-layer fragment names (`internal/api/sources.go:80-88`) | `GET /assignment-revisions/{id}` | A configuration |
| Release `sources[]` | Pointers: `kind`, `head`, `revision` (null once removed) and `headRevision` (`internal/api/releases.go:27-58`) | `GET /releases/{id}` | The configuration |
| Per-machine review | The rendered, redacted machine configuration, or `null` with a `notice`, plus reference `provenance` (`internal/api/releases.go:60-100`) | `GET /releases/{id}/machines/{m}/review` | The encrypted artifact that is applied |

Composition order is fixed: layers from global to override, and inside a layer profile pins
first, then the assignment's own fragments
([compilation §6](compilation.md#6-resolution-order-and-composition)). The encrypted full
artifact is never served; the review is its redacted rendering. Where a `warden` hid the stored copy
behind a machine's configuration, the review answers `hidden: true` with no configuration and no
provenance to everyone but a `warden` or an `admin`, and the clients name the hide
([persistence and API §3.2.1](persistence-api.md#321-hiding-a-stored-copy)).

**Proposed** presentation rule: a release view never shows `sources` under a heading that could
be read as configuration. The CLI prints them under `Built from:` and the web page under
"Source revisions this release was built from", and both put a per-machine "Rendered
configuration" link beside each machine, which opens the review. See
[W6](operator-experience-wireframes.md#w6-release-and-rendered-review).

### 2.2 Four values that look alike

A synthetic fragment as an author stores it:

```yaml
machine:
  registries:
    config:
      registry.example.invalid:
        auth:
          username: ci-pull
          password: !bwref registry/example-pass
---
apiVersion: v1alpha1
kind: KubeNodeConfig
labels:
  team: ""
```

with the declaration `registry/example-pass: {kind: string, version: 1}`. The rendered review of
a machine that composes it shows, illustratively (the pinned machinery's encoding decides the
exact text):

```yaml
machine:
  registries:
    config:
      registry.example.invalid:
        auth:
          username: ci-pull
          password: <redacted:registry/example-pass@1>
---
apiVersion: v1alpha1
kind: KubeNodeConfig
labels:
  team: ""
```

| Seen | Meaning | Source |
| --- | --- | --- |
| `!bwref registry/example-pass` in a source | A reference to a secret held by the provider at the declared version; the value is never stored in the database or served | [compilation §5](compilation.md#5-reference-grammar-and-declaration), design [§6.9](../design/Talos_Configuration_and_Machine_Management_Design.md#69-secret-references-and-validation-stages) |
| `<redacted:REF@VERSION>` or `<redacted:REF@VERSION#N>` in a review | The rendered field came from that reference, or from the member at position N of a mapping reference; the value exists in the encrypted artifact | [compilation §8.3](compilation.md#83-redaction) |
| `<redacted:schema>`, `<redacted:value>`, `<redacted:paired>`, `<redacted>` | Redacted because the pinned machinery marks the field secret, because the text is a copy of a resolved value, because it is a base leaf of a diff whose output holds a redaction token and the output does not show it unchanged at the same path (or a base key the output does not show in the same mapping), or because a path itself holds a value | [compilation §8.3](compilation.md#83-redaction) |
| `configuration: null` with `notice` | The review is withheld because no redacted form could be produced (`internal/api/releases.go:157-158`), or, with `hidden: true`, because a warden hid the stored copy behind it (persistence and API §3.2.1); nothing is known from it about the content | [compilation §8.3](compilation.md#83-redaction) |
| `team: ""` | An empty value in the rendered review: no redaction token, and no provenance record names its path. It is empty in a source only if that source revision has been read and shows it | the document and the provenance list |

**Proposed** presentation rules:

1. A redaction token is shown as a styled badge with its kind spelled out ("secret
   `registry/example-pass`, version 1"), never as bare text a reader could take for a literal.
   Plain-text CLI output keeps the token verbatim, so it can be searched for.
2. A withheld review is a distinct state: "Configuration not shown: it could not be redacted.",
   or, for a hidden one, the words of persistence and API §3.2.1. It is never rendered as an empty document, an empty diff or "no changes"
   ([W11](operator-experience-wireframes.md#w11-empty-withheld-error-and-offline-states)).
3. Before a client explains why a field looks empty, it checks the provenance record and the
   redaction token. Where neither names the field, it says only that the value is empty in the
   rendered review, and points to the fragment revisions that set the field if provenance lists
   them. It never guesses that an empty value was redacted.
4. The provenance view lists exactly the records the API returns: reference, version, the source
   revision and redacted path, and either the output path or the revision that overrode it
   (`internal/api/releases.go:78-100`). It covers reference occurrences, not every field. The
   design wants a full "which fragment last set this field" view
   ([design §6.2](../design/Talos_Configuration_and_Machine_Management_Design.md#62-fragments-profiles-and-assignments));
   that is a gap ([§11](#11-api-gap-audit), G6), not a client feature. For the published state it is
   built, as the read by place of [persistence and API §3.1.2](persistence-api.md#312-reading-a-configuration-by-place);
   a release's review gains nothing.

### 2.3 Import, publish, plan, approve, apply

| Step | Who | What changes | What it does not do |
| --- | --- | --- | --- |
| Import (ingestion) | human `warden` | Reads the node's configuration, stores its secrets as provider generations, except the cluster's CA key, which stays in the signer's path behind a typed reference, and a sanitized import base in a draft ([compilation §2](compilation.md#2-ingestion-extraction-before-persistence)) | Writes nothing to the node (`docs/operator/walkthrough.md:120-121`) |
| Edit | `author` | Draft entries: fragments, profiles, assignments | Renders nothing until publication ([§11](#11-api-gap-audit), G5) |
| Publish | `publisher` | Compiles every covered machine, encrypts the artifacts, creates an immutable release that becomes each machine's `Desired` ([design §12.6](../design/Talos_Configuration_and_Machine_Management_Design.md#126-offline-semantics)) | Sends nothing to a machine; authorizes nothing ([design §7.4](../design/Talos_Configuration_and_Machine_Management_Design.md#74-publication-without-distributed-transactions)) |
| Plan | `publisher` | An immutable plan binding release, machine, operation, mode, assignment revision, deadlines, expiry, epoch and evidence (`internal/api/plans.go:172-201`) | Approves or dispatches nothing |
| Approve | human `warden` | Records the approval of that exact plan | Does not apply; the controller commits later after its own checks ([execution and recovery §3](execution-recovery.md#3-dispatch-commitment)) |
| Apply | the controller | Commits, sends, verifies, records `Applied` | Is not a client command |
| Adopt | the controller after an approved `adopt` plan | Records `Applied` by observation | Sends nothing ([execution and recovery §6.3](execution-recovery.md#63-adopt)) |

The answer to "the configuration was imported; was it changed?" is in the evidence, not in the
step names. Adoption records the adopted release as `Applied` with the digest of the baseline,
the bytes read from the node, not the digest of the recompiled artifact. Whether an artifact compiled from an unchanged import
reproduces the node's bytes is not evidenced, and the renderer was seen re-encoding a whole
configuration ([execution and recovery §6.3](execution-recovery.md#63-adopt)). An adopt plan
therefore reports `evidence.baseline.pendingConvergence` (`internal/api/plans.go:138-144`), and
the first `apply-config` plan after it carries a whole-configuration redacted diff, or says it is
withheld (`internal/api/plans.go:128-136`). **Proposed:** the plan view answers "will this change
the machine?" only from that diff: "Changes shown below", "No differences in the redacted
configurations", or "Diff withheld: the change cannot be shown". It never infers "unchanged"
from matching release IDs, names or sources. A diff a hide withholds (`hidden: true`) names the
hide instead ([persistence and API §3.2.1](persistence-api.md#321-hiding-a-stored-copy)). Since
API revision 38 a withheld diff carries `withheldReason`, and the clients say that cause and
do not guess between the two the older words named (`pending-convergence`, `no-redacted-form`,
`unpairable`, `hidden`: [persistence and API §9.3](persistence-api.md#93-examples)). `bronzewardctl plan show` prints it after
"Diff withheld: the change cannot be shown:", and a batch `apply` that leaves a plan out says it in the
same words. Where the field is absent (an older server, or a plan stored before the revision), or holds a
value the client does not know, the clients keep the older words. A plan bound to a drift
record keeps them too: its machine holds a drifted configuration, which "its first apply has not
converged" would misdescribe.

**Form only (API revision 13, [persistence and API](persistence-api.md) choice §17.48).** A
node's text carries comments and the compilation never does, so a machine adopted from its own
bytes read "release not applied yet" although the release held the same documents, keys and
values. Publication now records, per machine, whether that holds: `pendingConvergence` stays
true, and the machine's `formOnly`, an adopt plan's `baseline.formOnly` and an apply-config
plan's `diff.fromFormOnly` say that the release differs in form only (comments and encoding).
The words are "Differs in form only (comments and encoding)", and the first apply still sends
the release's text, without the comments of the adopted configuration: applying that release unchanged changes no
document, key or value of what Bronzeward adopted (a later release can change them, and its diff shows how), and a
person who approves that plan sees it say so. The verdict is true only
when every document, key and value is equal, secrets included, compared as plaintext on the
server; whatever it cannot decide, and a machine with an identified embedded document, reads
"differs". A machine whose import removed a hostname document that was exactly what the fill
writes (`auto: off` and the hostname, nothing else) reads form only while its name is the one
recorded at import, and "differs" after a rename (compilation §6, choice §16.39). A machine whose
import removed a document that held more than the fill writes reads "differs" (compilation §6). So
does one whose import removed a legacy `machine.network.hostname` key equal to its name
(compilation §2.3 step 2a): the node holds a key and the release sends a document, and whether that is
no change on the node is unmeasured
([ginsys/bronzeward#1040](https://github.com/ginsys/bronzeward/issues/1040)). A machine with an open
drift never reads form only, and its adopt plan does not say it.

**Same content, other encoding (API revision 49, [persistence and API](persistence-api.md) choice
§17.87).** A change of the encoder that writes the compiled configuration, such as the Talos machinery
v1.15's, writes `auto: "off"` where the one before wrote `auto: 'off'`, so a release made afterwards
differs in bytes from the `Applied` release and holds the same content. Publication records, per machine,
that the release equals the `Applied` release in content, and the machine then reads not pending: its
`pendingConvergence` is `false` and its `contentEqual` is `true`, so the person has no plan to make and no
approval to give for it (an open drift is read as before and keeps its revert plan). `Applied`, drift and the read-back stay what they were, so the node still holds the
`Applied` release's bytes. A later plan from the `Applied` release to another one can show the quoting line in
its diff until some release is applied. The verdict is true only when the two releases hold a redacted
configuration, name the same import base, the same assignment and the same revisions of the sources it selects and the same hostname decision, and their redacted configurations hold the
same documents, keys and values (compilation §6 step 8); a change that also changes a value, a default or what is
marked secret reads pending as before.

**Proposed: "where you are, what next" on the machine page.** Under the status sentences
([§2.4](#24-desired-applied-and-observed)) the page shows at most one line, drawn from one answer and from nothing
else: the `step` of `GET /machines/{id}/position` ([persistence and API §9.3](persistence-api.md#93-examples),
G18 below), which decides the step from facts read in one snapshot. The step list, its order and the facts that
choose each value are the server's contract there, so the web client and the CLI cannot disagree; this section
fixes what the line says and links to. A client treats a `step` value it does not know as `no-step`.

| `step` | The line says | Link | Who acts |
| --- | --- | --- | --- |
| `not-handed-over` | Not adopted yet: no Desired and no Applied configuration is recorded. Next: import its configuration. An import reads the node and writes nothing to it. | start the import for this machine | `warden` |
| `import-stalled` | An import's runner has stopped: its lease lapsed and its staging is encrypted. Next: take it over to resume it, or abandon it ([§5.3](#53-protected-import-with-review)). | the ingestion | `warden` |
| `import-running` | An import of this machine is running. | the ingestion | nobody yet |
| `import-paused` | An import waits for review of the staged change. | the protected review ([§5.3](#53-protected-import-with-review)) | `warden` |
| `draft-to-publish` | The import is stored in an open draft. Next: publish it; that makes its release this machine's Desired release. Publishing sends nothing to the machine. | the draft | `publisher` |
| `needs-plan` | A release is selected and not yet applied. Next: create a plan. With no Applied configuration the plan is an `adopt` (it accepts the configuration the node already runs); with an Applied configuration and no open drift it is an `apply-config` (it sends the release). The server refuses the other kind in each case. | create a plan for the machine | `publisher` |
| `awaiting-approval` | A plan waits for approval. When its approval is from an earlier epoch, it says so: the plan must be approved again. | the plan | `warden`, a human |
| `awaiting-apply` | A person approved the plan and it waits for its apply to be started (API revision 43). Nothing is sent until then. | the plan | `warden`, a human |
| `awaiting-dispatch` | A plan is approved and its approval is current, and a person's approval of an `apply-config` plan is started. The controller runs it when its gates allow, and the line names what holds it by the plan's kind. An `apply-config` plan waits for a frozen machine, a `machine.scopeState` that the scope-state rule refuses, and `rolloutHeldBy` (the operation of another machine that holds the cluster's rollout scope). An `adopt` plan waits only for the machine scope and the scope-state rule: a freeze and another machine's rollout holder do not stop it. The scope-state rule: outside recovery mode, `normal` and `released` admit a plan; in recovery mode (the answer's `Bronzeward-Recovery-Mode` header) only `released` does, so a `normal` scope holds the plan there, and the line says so. A plan the machine's drift or its bound values make uncommittable is not drawn here: the server picks no such plan, so the page shows the line the machine's own fields give, `drift-open` for an open drift record. | the plan | the controller |
| `operation-in-flight` | An operation is changing this machine (its state is named). Next: wait for it to end. | the operation | the controller |
| `operation-unresolved` | An operation on this machine is unresolved: its outcome is not yet established. The controller keeps examining it and may settle it or classify it safe to retry on its own; the page offers no retry action. An admin decides only an operation that stays unresolved. | the operation | the controller; `admin`, a human, if it stays unresolved |
| `drift-open` | The node differs from what Bronzeward recorded. Next: adopt the node's configuration, or revert it ([§5.8](#58-drift-freeze-then-adopt-or-revert)). | the drift view | `warden`, `publisher` by step |
| `no-step` | no line | none | none |

The line never says "unchanged" or "nothing to do": equal release identifiers are not evidence that the node's
configuration is unchanged (above), and `no-step` claims nothing. A line is shown only while the answer it comes from
is the latest one the page holds; a failed read of it removes the line rather than keeping guidance the page can no
longer vouch for.

The machine page draws that line as its next-step bar, in the cluster page's words
([ginsys/bronzeward#1352](https://github.com/ginsys/bronzeward/issues/1352)), with the machine's state badge beside the
title. Four states differ from the table, and the bar names no identifier. A waiting plan names the machine and, for a
proposed plan, says that this plan has sent nothing to it (an earlier plan may have). A `draft-to-publish` machine with no `Applied` says what adopting
records and offers "Review and adopt", a link to the draft. Two states come from the machine's own fields and not from
`step`: "Adopted", for a machine pending convergence whose `Applied` is the adoption of its `Desired` release, with the
sentence `formOnly` selects ("Same settings; the first apply replaces the node's own text.", else "Adopting sent nothing. The
release's configuration may differ from what was read from the machine."); no page of the web client calls such a
machine not applied or draws Apply for it as the filled step
([ginsys/bronzeward#1683](https://github.com/ginsys/bronzeward/issues/1683)); and "Up to date", only where the `step` is `no-step` and the machine has a `Desired` and an
`Applied`, is not pending, has no open drift and is not frozen or in recovery: "The applied configuration matches the
selected release's, and no change made on the machine is open. Nothing is left to do." It compares configurations, not
release identifiers ([persistence and API §9.3](persistence-api.md#93-examples)), and a machine whose `contentEqual` is
true reads it too: its configurations hold the same content. That bar is the one exception to the paragraph above: its
words are drawn from the machine's fields, which say that nothing waits in Bronzeward, and say nothing about what the
node runs now. Its import action, like the cluster page's, is off for a person without `warden`. The rendered review
keeps the table's lines.

The rendered review of a machine for a release (journeys §5.5) reads the same answer in place of the plain machine read,
and draws the same line when this release is the machine's Desired release and the `step` is `awaiting-approval`,
`awaiting-apply`, `awaiting-dispatch`, `operation-in-flight` or `operation-unresolved`. It offers no plan button then and words nothing about
what was sent. Otherwise it keeps its own sentence about what this release is to the machine, and the plan button. Where the
machine page removes the line on a failed read, this page shows the failure with a way to read again and no sentence, line
or plan button, because the button depends on the answer.

The read is served since API revision 6
([ginsys/bronzeward#879](https://github.com/ginsys/bronzeward/issues/879)), and the page reads it as a third read
beside the machine and its observations, under the page's own reads. The line is not drawn from
`GET /ingestions`, `GET /plans` and `GET /operations`: those are separate reads taken at different moments, an
operation can move from one state to the next between two of them and leave every list empty, and a plan's
`committed` state is terminal and says nothing of its operation (an adopt plan stays `committed` with its operation
`completed`). Where the server is older than revision 6 the read fails and the page shows no line; the release review page then shows the failure and no plan button, so it needs revision 6 too, though the client accepts a server from revision 3. The drift view
that the `drift-open` row names is the web client's drift page (`/machines/{id}/drift`, [W9](operator-experience-wireframes.md#w9-drift-decision)), and that line links to it.

### 2.4 Desired, applied and observed

`GET /machines/{id}` returns `desired` (a release ID or null), `applied {release, source}` (or
null) with source `operation` or `adoption`, `observed {observation, at, release}` (or null),
`frozen`, `scopeState`, `openDrift` and `pendingConvergence` (`internal/api/reads.go:155-196`). `observed` is the
observation with the highest basis that read a configuration digest, not necessarily the newest
observation: a later read that failed or left the digest unread is not it. `observed.release`
names the applied release when that observation's digest equals the `Applied` digest, the
desired release when it equals the `Desired` release's, and is null otherwise, including when it
equals some older release's; the digest itself is never served
(`internal/api/reads.go:155-171`). The newest observations, with their unread causes, are read
from `GET /machines/{id}/observations` (`internal/api/observations.go:14-40`) and the timeline.

Drift is defined against `Applied`, not against releases: an observed digest that differs from
`Applied` while no operation holds the machine opens a drift record, even when it equals
`Desired` or a historical release
([execution and recovery §6.1](execution-recovery.md#61-detection)). `openDrift` is therefore
the authority for "drifted", never `observed.release`. `Applied` is the configuration Bronzeward
last verified or adopted. After an adoption it holds the digest of the node's own bytes, while
the adopted release's compiled artifact may differ from them; equal release IDs then do not show
that the artifact is what runs
([execution and recovery §6.3](execution-recovery.md#63-adopt)).

**Proposed** status sentences, derived only from those fields, the observations list and the
timeline:

| Fields | Sentence |
| --- | --- |
| no open drift, observed.release = applied.release | "The configuration read at `<observed.at>` is attributed to `<observed.release>`, which is the `Applied` release (by `<applied.source>`)." |
| as above, applied.source = adoption | adds "Adopted from the node's own bytes; the release's compiled configuration may differ. The adopt plan's evidence says whether it does (release not applied yet); a later `apply-config` plan withholds its diff when it does, unless it differs in form only." If desired = applied.release, also adds "The read may match the adopted bytes or this release's compiled configuration; the API does not say which." (`internal/api/reads.go:163-164`) |
| pendingConvergence, applied not null, no open drift | adds "Release not applied yet: the configuration of the selected release `<desired>` for this machine differs from what Bronzeward applied." |
| formOnly | adds "Differs in form only (comments and encoding): the selected release `<desired>` for this machine. The release has the same documents, keys and values as the configuration Bronzeward adopted from the machine. The first apply sends the release's text, without the comments of the adopted configuration." in place of the previous row's sentence |
| pendingConvergence, applied null | adds "Release not applied yet: the selected release `<desired>` has not been applied to this machine." |
| desired not null, desired ≠ applied.release, not pendingConvergence, no open drift | adds "The selected release `<desired>` carries this machine's applied configuration unchanged." |
| contentEqual, no open drift | adds "The selected release `<desired>` holds the same settings as the configuration Bronzeward applied and is written differently (quoting, say). Nothing needs applying." in place of the previous row's sentence. With an open drift this row adds nothing: the drift sentence below stands alone, and its revert plan is the plan to make |
| openDrift not null | "Changed on the machine since `<at of the openDrift.observation observation>`: a read differed from what Bronzeward last verified (`<applied.release>`)." If observed.release = desired, adds "It equals the selected release; that does not close the drift." |
| no open drift, observed.release null | "The configuration read at `<observed.at>` matched neither `Applied` nor `Desired`, and no drift is open; an operation may hold the machine. See the timeline." |
| no open drift, observed.release = desired ≠ applied.release (an operation holds the machine: no drift opens while one does, [execution and recovery §6.1](execution-recovery.md#61-detection)) | "The configuration read at `<observed.at>` is attributed to the selected release `<observed.release>`." |
| an observation with a higher `basis` than the one `observed` names (the machine read selects `observed` by highest basis, `internal/api/reads.go:171`; the observations list serves `basis`, `internal/api/observations.go:21`), with unread causes | adds "The latest read at `<time>` could not read: `<causes>`." |
| applied null | "Not applied or adopted by Bronzeward." |
| web client only: pendingConvergence, applied.source = adoption, desired = applied.release, no open drift | "Adopted." and the sentence `formOnly` selects (§2.3), in place of the `pendingConvergence` and `formOnly` rows; the command line keeps those rows' words |
| desired null | "No release selected." |
| observed null | "No configuration read recorded." No time is shown. |
| frozen | adds "Frozen: no new commitment or attempt until a warden unfreezes; an attempt already recorded is not stopped, and an adoption can still be recorded." |

A matching release ID never by itself means healthy, fresh or converged: no health check is
bound in the PoC (`health: none-bound`, `internal/api/observe.go:86`), and every sentence says
"Health: not checked". A release not applied yet (the `pendingConvergence` field) and drift are different
([execution and recovery §6.1](execution-recovery.md#61-detection)). A release not applied yet is the
`Desired` release's artifact digest for the machine differing from the `Applied` digest
([execution and recovery §1](execution-recovery.md#1-supported-operation-and-state-values)),
which after an adoption is the digest of the node's own bytes
([execution and recovery §6.3](execution-recovery.md#63-adopt)), so equal release IDs do not
rule it out. The machine read serves it as `pendingConvergence`, without either digest
(`internal/api/reads.go:155-171`; [§11](#11-api-gap-audit), G16). A newly selected release can
carry the same configuration for an unchanged machine, and is then not pending; so is one that holds the same
content written in another encoding (`contentEqual`, API revision 49, choice §17.87 of persistence and API); a
machine with a `Desired` release and no `Applied` is pending. The adopt plan's `pendingConvergence` evidence shows the
same comparison for the release it adopts (`internal/api/plans.go:315`). A freeze closes the scope gate for commitments and attempts but
does not stop an attempt already recorded, and does not block an adoption record
([execution and recovery §6.2](execution-recovery.md#62-freeze),
[§6.3](execution-recovery.md#63-adopt) requirement 4.5). See
[W3](operator-experience-wireframes.md#w3-machine-detail).

## 3. Roles, humans and automation

Roles form a ladder, `viewer` < `author` < `publisher` < `warden` < `admin`, each including
every role below it (API revision 25,
[persistence and API §10.3.4](persistence-api.md#1034-the-role-ladder)). A person holds
one on the whole installation or on named clusters, from the identity provider's group claims
or a stored grant ([persistence and API §10.6](persistence-api.md#106-stored-grants));
automation is granted only `viewer`, `author` and `publisher`
([design §13.7](../design/Talos_Configuration_and_Machine_Management_Design.md#137-poc-identity-and-approval-policy);
`internal/auth/tokens.go:376-381`). Human-only routes refuse automation whatever its roles
([persistence and API §10.3](persistence-api.md#103-authorization)). The table names what each
role adds to those below it.

| Role | Adds, through the clients | Human only in what it adds |
| --- | --- | --- |
| viewer | read every ordinary resource, including acts and timelines; never secrets, and not the protected import review, which needs a human `warden` (`internal/api/routes.go:161`) | no |
| author | edit and discard drafts; read an import base's summary and document (a hidden copy's document needs `warden`); freeze. An automation token of `author` or above also needs the `inventory` permission to record clusters and machines and replace Talos endpoints and names (API revision 21), and `first-key` or `key-replacement` to supply or replace a cluster's first key (API revision 22) | the import base reads |
| publisher | publish, create plans, cancel plans it created | no |
| warden | record clusters and machines and replace Talos endpoints and names; supply a cluster's first key and replace it; import and review; approve plans, revoke approvals, write and revoke standing approval rules ([§5.10](#510-standing-approval-rules)), cancel any plan, unfreeze | every ingestion route, approval, rule writing and rule revocation |
| admin | recovery entry and exit, accounting, takeovers, resolutions, scope marks and releases, identity revocation, granting and revoking roles | every route it adds |

Sources: `internal/api/routes.go:98-135`. The token administration for automation stays a
server-side command (`cmd/bronzeward/token.go:22-26`); neither client offers it.

**Proposed:** both clients show the roles the current credential holds, and disable an action
the identity cannot take with the reason ("needs warden", "humans only"). A 403 body lists
only the roles the route accepts (`internal/api/api.go:380-392`); the roles the credential holds
come from `GET /identity`, served since [#277](https://github.com/ginsys/bronzeward/issues/277) ([§11](#11-api-gap-audit), G1). The server's
refusal stays authoritative.

## 4. Command tree

**Proposed.** Noun-verb, as `kubectl`, `talosctl` and `gh` users expect. The three steps that
must stay distinct get three distinct words: `publish` and `approve` are top-level verbs, and
`plan` is its own noun ([§12](#12-alternatives-and-recommendations), C1). Every leaf maps to a row in
[§10](#10-action-route-and-role-matrix).

```text
bronzewardctl
  login | logout                      sign in or out of the current context (#253)
  context list | use | add | remove   API endpoint, TLS trust and identity per installation
  whoami                              identity, roles, epoch, recovery mode (GET /identity)
  status                              installation epoch, recovery mode, open drift, unresolved ops
  help [<command>]                    the index, a group's leaves, or one command's flags, notes, roles and whether a person is needed
  completion bash | zsh | fish        the shell completion script, made from the same table and flag sets as help

  cluster list | show | add
  cluster discover                    --talosconfig required; reads Talos, prints commands, writes nothing
  cluster first-key                   supply or replace the cluster's first key; the server keeps the Talos CA key
  cluster onboard                     discover, record, supply the first key, import and give each machine an empty assignment
  cluster talosconfig <cluster>       write an administrator talosconfig to --out (API revision 40); a warden, a person
  cluster kubeconfig <cluster>        write an administrator kubeconfig to --out (API revision 42); a warden, a person
  cluster delete                      show what goes, what stays and what is left in the provider, then ask [y/N]; an admin, a person
  cluster deletions | deletion <id>   the record of each deleted cluster: its name, who, when, machines, records and places left (API revision 36)
  machine list | show | add | set-endpoint | rename    (add takes an optional --name; rename sets it: served from API revision 10, G8)
  machine timeline | observations    paged; --follow polls (G9)
  machine freeze | unfreeze           --reason required

  draft create | list | show | discard
  fragment save | set | rm            save and rm --base write the library; set and rm --draft a draft; a document comes from a file or stdin, never argv
  fragment show | history             show takes a library name too
  fragment list | uses                the shared library's names; where one is used
  fragment adopt | detach             a shared fragment in this cluster's draft (adopt --remove stops following it); uses lists the holding profiles and the clusters on each revision (--behind)
  profile save | set | rm | show      (the same history, list, uses, adopt and detach for a shared profile)
  draft impact                        what the draft changes and reaches, before publishing (API revision 19)
  assignment set | rm | show | history
  proposal list | show | accept       settings that machines share (§5.11); show prints a proposal's text on a terminal only; accept puts ticked ones into a draft

  import start                        --machine --draft [--review]
  import status | review | mark | continue | takeover | abandon
  import-base thin <machine>          --draft, repeatable --remove <path>: a thinner copy of the applied imported configuration, in a draft (API revision 37)

  publish <draft>                     waits for the publish operation unless --no-wait
  release list | show | review | provenance
  version list                        --cluster: the versions of a cluster, newest first (API revision 70); `version` alone stays this client's
  version show <number|release>       --cluster: one version, its places and machines (API revision 72); no machine's own text, which `import-base document` shows
  plan create | list | show | cancel
  approve <plan>                      shows the plan evidence and asks Approve it? [y/N]
  approve <plan>... | --cluster <a,b> | --all [--start [--from <time> --until <time>]]   the same for several plans, approved in one act; the window is the one of plan apply, the same for every start
  approval show | revoke
  rule list | show | create | revoke  standing approval rules (§5.10); create and revoke ask y/N

  operation list | show | watch       watch follows events and resumes after a disconnect
  act list                            the audit record
  config show <cluster>               --place all|controlplane|worker or --machine <machine>: each setting, what gives it and what that beats (§5.12)
  config set | unset | leave-out <cluster> <setting>   a change that waits at a place or a machine (§5.13)
  config attach | detach <cluster> <fragment>          the same for a whole fragment, or with --profile <name> a profile (§5.13)
  config cards <cluster> --machine <machine>           the machine's network cards and what waits for them (§5.13)
  config card <cluster> <card> --machine <machine>     one card whole, as a change that waits (§5.13)
  changes show <cluster> | undo <cluster> <change>     what waits, what each machine would get, and undo of one (§5.13)
  drift show <machine>
  drift adopt <machine>               composite: drift-adoption import, publish, then plan create
  drift revert <machine>              composite: read the machine, then plan create (apply-config) for desired

  recovery status | enter | exit
  recovery takeover | account | resolve | scope-account | mark | release
  identity revoke
  grant create | list | show | revoke stored roles (persistence and API §10.6); create and revoke ask y/N

Global: --context, -o table|json|yaml, --no-input, --no-wait, --idempotency-key, --if-match
```

**Proposed** conventions:

- Exit codes: 0 success; 1 refused by the server (problem shown); 2 usage error; 3 outcome
  unknown (ambiguous response; the command prints its idempotency key and what to read before
  deciding, [§8](#8-states-every-view-must-handle));
  4 a waited-for operation ended `failed`, `rejected` or `cancelled`; 5 a waited-for operation
  not terminal at the end of the wait (`--timeout`); 6 the output of the command cannot be written (a
  full disk, say); 130 a read command or `operation watch` stopped by Ctrl-C (3 stays when an unknown outcome is reported beside the stop). Code 6 takes the place of 0 and of the
  plain 1 that a failed write gave. A more specific code wins: 2, 3, 4, 5 and 130 stay, and so does the
  1 of a refusal by the server. The write error is printed beside them. A closed pipe has no code
  (see [§5.7](#57-operation-tracking)). A write the server acknowledged stays done when the client then cannot
  save the context (the epoch, start mode and maximum token lifetime it learned): the result is printed, the
  exit is 1 beside it, and the error says the write is stored. Nothing advises repeating it: a later
  command that reads the server keeps the context again, and `import start` and `import resume` still
  follow the import they started.
- `-o json` prints the API resource with the same members and values, so scripts never depend on
  table layout. DEL, C1 and bidirectional control characters are written as `\uNNNN`
  ([client contracts §6](client-contracts.md#6-tls-trust) item 8). `-o yaml` prints the same document
  as YAML, those characters escaped too; a tab and a line feed stay, as layout. `fragment list` and `profile list` keep the library's items only, and `fragment uses` adds the
  holding profiles to the adoptions page as `heldBy`, from API revision 61. One exception for writes: a
  command that makes more than one write in a run prints one object that names each step and holds each
  answer unchanged, once, when the command ends, never one document per write ([§5.8](#58-drift-freeze-then-adopt-or-revert) sets it for `drift adopt`, the only such
  command today). A later command of that kind follows the same rules. The
  protected import review has no `-o json` or `-o yaml` form ([§9](#9-secret-handling-in-the-clients)). Tables
  follow `NO_COLOR` and degrade to plain text when stdout is not a terminal.
- A command that starts an operation prints its ID and waits by default, showing events;
  `--no-wait` returns at once.
- Names are accepted where the API keys by name (fragments, profiles and the draft path) and
  identifiers everywhere else, except a machine, which every command that takes a `<machine>` accepts by its name
  as well: the command reads the machine list once, matches the name across the clusters the credential reads
  (`--cluster`, a cluster's name or ID, narrows it), refuses a name no machine holds and a name that machines of
  two clusters hold, sends the identifier and shows the machine with its name beside it; an identifier is sent as
  it is and reads no list; `--cluster` with an identifier, or in `plan list`, `operation list` and `import status` given no `--machine`, is a usage error
  (client contracts A9; the web client is unchanged: it links by identifier). Every command that acts on a
  cluster or filters by one accepts its ID or its name: it refuses a name that no cluster holds, and a name that two
  clusters hold with their identifiers, before any write; the line that repeats a write carries the ID, and a
  repeat that gives a name is refused. Two uses of `--cluster` differ: `approve` takes a list of IDs or names,
  refuses a name that two clusters hold as one it cannot read, and looks a name up again on a repeat that gives
  no plan IDs; and beside a machine's name `--cluster` selects among the machines of that name. A cluster is displayed with its recorded
  `name` beside it (`cl_9fd… (lab-a)`), and a machine the same way when it has a name
  (`mch_… (node-a)`, client contracts A9). The client resolves no other names than
  a machine's and a cluster's, above, fragment names for a profile's pins, read from the draft's entries, the cluster's
  fragments or the pinned revision ([§5.4](#54-editing-fragments-profiles-and-assignments)), and the names
  of what a release composes for `rule create` ([§5.10](#510-standing-approval-rules)). A machine without a name, and a server that serves none
  ([§11](#11-api-gap-audit), G8), show the Talos endpoint beside the identifier in tables, and
  the machine detail adds the node ID.
- No command applies configuration. Dispatch is the controller's; the clients plan, approve,
  watch and cancel.

## 5. Transcripts

Synthetic data throughout. Identifiers are shortened as `mch_tqhc…35uq`; real output prints them
whole. Text after `#` is commentary, not output. Each transcript names the role the signed-in
identity holds. Other people appear by readable names (`ops-ben`). Bodies carry only their principal
identifiers; `GET /principals` names them, with a human's subject, issuer and display name from API
revision 5 (gap G15, [§11](#11-api-gap-audit);
[persistence and API §10](persistence-api.md#10-authentication-and-authorization)). A human
without a display name is shown by subject and issuer.

### 5.1 Sign-in and context

```text
$ bronzewardctl context add lab --server https://bronzeward.lab.example.invalid \
    --issuer https://idp.lab.example.invalid --client-id bronzewardctl --audience bronzeward
Context "lab" added. TLS: system trust store.
$ bronzewardctl login --context lab
Opening the identity provider sign-in for lab ...        # mechanism decided in #253
Signed in as ops-anna@example.invalid.
$ bronzewardctl whoami
Context   lab (https://bronzeward.lab.example.invalid)
Identity  ops-anna@example.invalid   human
Roles     viewer, author, publisher   # GET /identity (G1)
Epoch     ep_bqek…ekgi   recovery mode: off
Token     expires in 14m                                      # renewal: #253
```

`--issuer`, `--client-id` and `--audience` make an identity-provider context, and `--from <url>` reads them
from the server's client configuration instead ([client contracts §5](client-contracts.md#5-endpoint-discovery-and-context-selection)).
With none of them the context is an automation context, and `login` refuses it: "an automation context has no sign-in".

By default the server refuses a human token whose lifetime exceeds 15 minutes
(`internal/auth/auth.go:175`, `internal/config/config.go:125`, `internal/config/config.go:359-360`),
so renewal is part of every journey, not an edge case.
The server answers a token it does not accept, whether for issuer, audience, expiry or
signature, with the same `401 unauthenticated` and no detail; a revoked identity with
`403 identity-revoked`; and an unreachable identity provider or database with
`503 dependency-unavailable` (`internal/api/api.go:314-322`;
[persistence and API §10.1](persistence-api.md#101-humans-oidc)). The client says only what the
response establishes: "Not accepted by lab: sign in again", "Your access was revoked; contact an
admin", "Authentication could not reach the identity provider or the database;
nothing was committed".
A renewal that returns a different principal is shown as a new sign-in, never silently continued,
by both clients (the CLI in `internal/client/credentials.go:307-313`, the web client in
`web/src/auth.ts:195` and `web/src/app.tsx:112-121`; [§8](#8-states-every-view-must-handle)).
**Proposed for #253:** a client may add what it can see locally, such as its own token's
expiry time, labelled as the client's reading and never as the server's reason.

### 5.2 Inventory

```text
$ bronzewardctl machine list --cluster cl_9fd…m3ka
MACHINE         ENDPOINT          TALOS               DESIRED        APPLIED (SOURCE)          OBSERVED               STATE
mch_k2p…7xqa    10.5.0.2:50000    v1.14.5, 2m0s ago   rel_fgqv…j6m   rel_fgqv…j6m (operation)  =applied, 2m0s ago     last read matched what was applied
mch_tqhc…35uq   10.5.0.3:50000    v1.15.0, 1m0s ago   rel_fgqv…j6m   rel_p4nx…8wd (adoption)   =applied, 1m0s ago     release not applied yet
mch_w4ze…n3fa   10.5.0.4:50000    v1.14.5, 5m0s ago   rel_fgqv…j6m   rel_fgqv…j6m (operation)  differs from applied, 5m0s ago  changed on the machine, frozen
Health is not checked in this installation.
```

`TALOS` is the version the latest-begun read that got one recorded (`runningTalos`, API revision 74,
ginsys/bronzeward#1212), with that record's age; "not read" where none has, and `-` from an older server. A
machine's view says the same in words, and a cluster's view says which version its configuration is written
for and how many of its machines run which minor version. A version other than that one is shown as a fact,
with no warning, and no view reads a machine for it.

`OBSERVED` shows how the last configuration read compares, not a health result; "differs from
applied" means it equals neither `Applied` nor `Desired`, and "changed on the machine" comes from the open drift record
([§2.4](#24-desired-applied-and-observed)).

`GET /machines` filters by `cluster` (`internal/api/reads.go:199-218`), so `machine list --cluster`
passes it to the server ([§11](#11-api-gap-audit), G9).

A machine's name is also its Talos hostname when its configuration sets none (compilation §6.1,
ginsys/bronzeward#976). **Onboarding names a machine by the hostname its node reports, in one rule
that the web page and `cluster onboard` both follow** (owner decision, Serge, typed 2026-11-21 17:46 CET
in the bronzeward lead's session: "A machine is named by it's FQDN hostname"; ginsys/bronzeward#1065).
The node reports its full name where it has a domain (the cluster member's hostname is the node's
fully qualified name) and a short one where it has none. The client lowercases that hostname (the letters A to Z only, the same in both clients), and the
result is the machine's name when it is a valid name
([persistence and API §3.5](persistence-api.md#35-a-machines-name)). Otherwise the machine is left
unnamed, and the client says why in the machine's line and never drops it without a word: "no name: the
node reported no hostname" for none, and "no name: the hostname `X` is not a
valid name" for one that stays invalid after lowercasing. **A name the server refuses never stops the
run.** Where another machine of the cluster holds the name (`409 name-in-use`, the replaced node whose
old record keeps its hostname) or the server does not take its grammar (`400 invalid-request`, a server
older than the widened grammar), the client records that machine again without a name, goes on to the
rest, and says so in the machine's line: "no name: the name `X` is already held by another machine of the
cluster; rename that machine, then name this one", or "no name: the server refused the hostname
`X` as a name". The words never carry the holder's identifier: the page adds a link to the holding machine,
by the name or address its other pages give it, and the command's object carries the identifier as
`nameHeldBy`, for a script. The machine is never adopted on that code (client contracts A9 item 3). An unnamed machine is shown by
its address. Where onboarding names a machine by a hostname that was already in lower case, the
machine's import base holds that hostname, equal to the
name; a hostname that only lowercasing made a name differs from it in case and stays in the base as an
explicit hostname (compilation §2.3 step 2a). Where the node's configuration holds a `HostnameConfig` whose
`hostname` equals the name (a hostname a DHCP lease gave, with `auto: off` alone, is not one, and nothing is filled for it,
compilation §6.1 item 2), the import removes that document from the stored base and records the hostname as filled from
the name (compilation §2.3 step 2a), so a later rename reaches the machine through a new release and
an approved plan, and the clients say so where they offer the rename (client contracts A9 item 6). The same
holds for the legacy `machine.network.hostname` key where it equals the name and the configuration holds no
`HostnameConfig` and the stable-hostname guard of compilation §2.3 step 2a holds: the import removes the key alone. A hostname equal to the
machine's previous name is not released: after a rename and before the next release is applied, an import,
onboarding again or a drift adoption keeps it as an explicit hostname, the review says "set in the configuration", and the rename
does not reach the machine until a `HostnameConfig` document is deleted with a fragment, or the legacy key with a
fragment `$patch: delete` of `machine.network.hostname` (compilation §6.1 item 5).

`cluster discover` reads that identity for a whole cluster with the operator's own talosconfig and
prints the commands that record it. It calls no Bronzeward route, writes nothing and runs none of
the commands. The flag is required, and no default file is looked up:

```text
$ bronzewardctl cluster discover --talosconfig ./talosconfig
Talos cluster ID 7c1…, Talos v1.13.6, contract v1.13.
Kubernetes endpoint https://10.5.0.2:6443, the cluster's own where its control-plane members agree on one, else the first control-plane member's address: replace it if a VIP or a DNS name fronts the API server.

Members:
  9Zs…=  cp-1  controlplane  10.5.0.2  metal, SMBIOS UUID 4c4c…
  Qk2…=  w-1   worker        10.5.0.5  metal, SMBIOS UUID 5d1d…

Record it with these commands, in this order. The cluster ID is the one cluster add prints:

  bronzewardctl --context 'lab' cluster add --name <name> --endpoint 'https://10.5.0.2:6443' --contract 'v1.13' --talos-cluster-id '7c1…'
  bronzewardctl --context 'lab' machine add --cluster <cluster id> --smbios-uuid '4c4c…' --platform 'metal' --talos-endpoint '10.5.0.2'
  bronzewardctl --context 'lab' machine add --cluster <cluster id> --smbios-uuid '5d1d…' --platform 'metal' --talos-endpoint '10.5.0.5'
  bronzewardctl --context 'lab' cluster first-key --cluster <cluster id> --kind talosconfig --file ./talosconfig --endpoint '10.5.0.2'

Nothing was sent to the server. Until the first-key command has run, the first source: machine import fails with talos-access-unavailable.
cluster onboard does all of this in one run, and imports each machine into a draft: bronzewardctl --context 'lab' cluster onboard --talosconfig ./talosconfig --name <name> --kubernetes-endpoint proposed
```

A member that does not answer, or reports no platform, gets no command and a "Not recorded" line.
A member does not answer when none of its listed addresses answers in full: an address that
answers as another node (a reused address), or whose platform or SMBIOS read fails with anything
but a missing resource, is no answer. Every listed address of a member is tried, at most eight at a
time, each with its own 10-second deadline, and the first reads from the endpoint have one of 15
seconds, so a node that accepts a connection and says nothing does not hold the command.

**An address shared with other members is not a member's own** (ginsys/bronzeward#1356). A virtual IP that
fronts the control plane answers as whichever member holds it, so a member that lists it first can be
recorded at an address that later reaches another node. The command calls an address *shared* when a
control-plane member reports it as the cluster's endpoint (an IP literal in the host of its
`KubePrismEndpoints` entry) or when two or more members list it. An address is one address however it
is written (an IPv4 address in its IPv4-mapped IPv6 form is the same) and however often a member lists
it. The command tells a member apart in two cases only: it lists one address that no other member lists
and that is not the cluster's endpoint (unless the cluster has one control-plane node, whose own address
the endpoint may be), or exactly
one of its addresses is not shared and that one answered as it. In every other case where an address
answered, including a member whose only other address is silent, the member is not recorded:
the listing shows `?` for its address, prints no `machine add` for it and a "Not recorded" line that
names every address it listed with whether it answered as that member. The order of the member list
decides nothing. `cluster onboard` then stops before any write and names the same addresses;
`--machine-address <node ID or hostname>=<ip>`, given once for each such member, chooses one of the
addresses the member listed (a value it did not list, a member that has no choice to make, a name two
members share and a member named twice are each a usage error, exit 2). A member that no address
answered keeps its first listed address and is not recorded, as before. For a machine already recorded,
`cluster onboard` compares the recorded Talos endpoint with the address it reads and prints a line where
they differ ("recorded at …; this run read … as its own address. Nothing was changed."); it never
changes the recorded endpoint, which `machine set-endpoint` does. The first key is tried at the first
control-plane member that answered whose address is told apart, and else at the first that answered. A cluster whose contract is not on the list of supported contracts that this client's machinery is not older than gets none for the
cluster either, because the server refuses it. The proposed contract is the minor of the Talos
version and the proposed Kubernetes endpoint is a guess for the operator to replace.

`--endpoint` and each endpoint the talosconfig lists are each an IP address or a DNS name, with an
optional port. With no `--endpoint` the command tries the context's endpoints in order and stops at the first
that gives the cluster, as `talosctl` does; `--endpoint` is the only one tried. A failure of one endpoint
moves on to the next, except the end of the command (Ctrl-C). One endpoint that fails gives its own error;
several give one error that names each endpoint with its own cause. The wait for an endpoint that does not
answer is up to 15 seconds for the lookup, the dial and the first reads, so three silent endpoints take about 45
seconds (the figures of the page are with its own paragraph, under Connect a cluster). If the endpoint is a DNS name, the command resolves it once and dials the address it
got. It never looks the name up again, so a DNS change cannot redirect the first reads to another
node. The node's certificate is checked against the name, as `talosctl` does, so the name must be
among the nodes' certificate names (`machine.certSANs`); a node's address given instead is checked as
an address. The first reads are the version, the cluster information and the member list. The members are
read at the addresses in the member list, as before. The output names the address of the first
reads:

```text
$ bronzewardctl cluster discover --talosconfig ./talosconfig --endpoint cp-1.lab.example
Talos cluster ID 7c1…, Talos v1.13.6, contract v1.13.
Dialled 10.5.0.2:50000: the address that cp-1.lab.example resolved to, once. The first reads used that address. Each member was read at its own listed address.
```

The `--talos-endpoint` values in the printed commands stay IP addresses, because the server stores
an IP address only (below). If a name does not resolve, no dial is made at that endpoint. With
`--endpoint` that is the end of the command; with the talosconfig's list, the command goes on to the next
endpoint. The refusal names where the value came from, `--endpoint` or a talosconfig endpoint, and
quotes no talosconfig. Where several listed endpoints fail, the one error names each endpoint with its own
cause. The commands the run prints, and the command that carries a `cluster onboard` run on, select the
endpoint that answered with `--endpoint`, so a repeat does not wait out the silent ones; a list of one needs no flag.

A talosconfig can hold several contexts. By default the command uses the file's current context.
If you give `--talos-context <name>`, the command uses that talosconfig context and no other.
The global `--context` keeps its one meaning, the Bronzeward client context, on every command.
If the file has no context of that name, or the name holds a character that cannot be printed back in a command, the command exits 2 before any dial and names the flag.
The first reads and every member read use the credentials of that one context. The last line of the
output is the `cluster onboard` command for the same cluster, and it carries the `--talos-context` and
`--endpoint` the command was given, so following it reads the cluster that was shown.

Recording a machine is a human `warden` act, with the node's Talos identity read beforehand
([acceptance plan S1](acceptance-plan.md#s1-adoption-of-the-existing-cluster)):

```text
$ bronzewardctl machine add --cluster cl_9fd…m3ka --talos-node-id 9Zs…= --platform metal \
    --talos-endpoint 10.5.0.5
Machine mch_b3c…aa2q recorded in cluster cl_9fd…m3ka (lab-a). Endpoint 10.5.0.5:50000.
Next: supply the cluster's first key, then import its configuration.
```

`talosEndpoint` is an IP address with an optional port, stored with the default port 50000
(`internal/talos/endpoint.go:15-19`).

`cluster first-key` supplies or replaces a cluster's first key: a `warden` act (an automation
token needs `author` and also `first-key` where no key is stored, `key-replacement` where one is, API revision
22), one `POST /clusters/{id}/first-keys` ([persistence and API §3.4](persistence-api.md#34-first-keys-and-the-talos-signer)).
`--kind` is `talosconfig`, `machine-config` (a control plane configuration) or `secrets-bundle`,
`--file` names the document, and `--endpoint` is required for every kind: the server tries the key
at that address before it stores it, and a failed try stores nothing and leaves the existing key.
`--endpoint` is a Talos node address here, as on `cluster discover` and `cluster onboard`. It is not
the Kubernetes API URL that `cluster add --endpoint` records (`--kubernetes-endpoint` on `cluster
onboard`), and it is never the Bronzeward server, which `context add --server` sets; the global flag
is `--context`. The file is read with a size limit, sent once and never copied, logged or
printed; a talosconfig is cut to the one context `--talos-context` names (else the current one). It
answers with the cluster, the kind, whether a key was replaced, the CA key's version and, since API
revision 41, the parts of the cluster's Talos secrets set that the document did not hold, which the
command names on a line of their own (as `cluster onboard` does under its first-key step); the refusals
of §3.4 (`first-key-unusable`, `first-key-no-ca-key`, `first-key-role-insufficient`,
`first-key-endpoint-no-control-plane`, `first-key-cluster-mismatch`) print their rule and nothing from the document, and a failed try
(`talos-access-unavailable`) says that the key could not be tried at that address and names one possible
cause, a server that cannot reach the machine's Talos port, without claiming it: a node that refuses the key
and one that does not answer are not told apart. A file of 0 bytes is named as that. A talosconfig
whose certificate is `os:reader` is refused: Bronzeward needs the `os:admin` read of a control
plane's configuration to take the CA key from it.

`cluster onboard` runs those steps in one command, and imports each machine into one draft. It then
writes, for each machine whose import was released into that draft and that has no assignment entry in it
and no assignment head, an assignment that selects nothing (the machine's configuration is its import base
plus the hostname fill that [compilation](compilation.md), "Which hostname wins", defines), so that the release the draft makes holds an assignment revision a plan can bind; running it again
writes none that exists. It sends
every write of one run under the epoch the run's first read showed, as the Connect a cluster page does for a plan: once the
epoch has changed the next write is not sent and no later write goes out. That holds also where one answer of the run
showed another epoch and a later one showed the first again. The table output says once that the epoch
changed and that no later write was sent, shows the steps as far as they got, and gives the command that runs it again,
which begins under the new epoch (`-o json` and `-o yaml` carry the steps and the error, not that sentence). A run whose
first read shows no epoch sends nothing. It needs
a `warden` signed in as a person (exit 1 otherwise, with nothing sent) and takes the flags of
`cluster discover` and these:

| Flag | Meaning |
| --- | --- |
| `--name <name>` | the cluster's name; required |
| `--kubernetes-endpoint <https url>` or `proposed` | the Kubernetes endpoint to record; required. `proposed` takes the one that discovery proposes, and stops with exit 1 if it proposes none or an endpoint that is not https |
| `--first-key-kind machine-config\|secrets-bundle` with `--first-key-file <file>` | supply that document as the first key instead of the talosconfig. Both or neither; the key is tried at the same member address as a talosconfig |
| `--skip-first-key` | supply no first key: the operator says the cluster already holds one. It takes no `--first-key-*` flag |
| `--no-import` | stop after the first key: no draft, no import |
| `--review`, `--staging encrypted\|transient` | as `import start`: `--review` pauses the first import for review and needs encrypted staging |

`--no-wait`, `--idempotency-key`, `--expect-epoch`, `--expect-principal` and `--if-match` are refused
with exit 2: the command sends several writes and waits for each import. A missing or refused flag, a
`--talos-context` that the file does not hold, and a `--first-key-*` flag given with `--skip-first-key` or
only one of the pair are exit 2 before the identity read and before any dial.

The steps run in this order, each only if the one before it succeeded: the identity read; discovery with
the one context (an unsupported contract, or no https Kubernetes endpoint, is exit 1 with nothing
sent); `POST /clusters`; `POST /machines` for each member that answered and reported a platform; the
first key; the draft; one import for each recorded machine, in member order. A member that did not answer,
or reported no platform, is listed as not recorded with the reason and gets no machine and no import.
The first key, by default the cluster's talosconfig cut to the one chosen context so that no other
context's key reaches the server, is sent once to `POST /clusters/{id}/first-keys` and never printed.
Its `endpoint` is the IP address of the first control-plane member that answered discovery, the
address that member was read at (never the name `--endpoint` was given: a DNS name was resolved once
for the first reads and no member address comes from it); a first key of any other kind is tried at
the same address. A cluster where no control-plane member answered stops at discovery, exit 1 with nothing
sent, because no address could carry the first key; `--skip-first-key` sends none and needs no address. `cluster discover` prints that same address in
its `cluster first-key` command.

A second run finds what exists and changes nothing that stands, except the first key, which it supplies
again (below). A `409 conflict` on the cluster or
on a machine names the existing record, which the command reads and shows as it is recorded (the
flags are not applied to it); a `409 name-in-use`, which a machine name another machine holds draws
(client contracts A9), names the machine that holds the name, which is not established as the
discovered node, so the command never adopts it: it records the machine without a name and goes on (§5.2,
"A name the server refuses never stops the run"). A machine that is recorded in another cluster stops the command, naming
both cluster IDs, before the first key. The draft is titled `onboard <name>`, and an open draft of that
title is reused. A machine whose import was released into that draft is skipped; an import that is
held, resumed or paused stops the command, with `import status` for it (a paused one is exit 0, as
with `--review`; the others exit 1), and a machine with no import, or only abandoned ones, is imported.

**The first key can be supplied again.** `POST /clusters/{id}/first-keys` replaces a key as it
supplies one, so a rerun with the default flags supplies the first key again, and where the server
reads a stored key, the answer says `replaced: true` and the audit trail records the replacement
([persistence and API §3.4](persistence-api.md#34-first-keys-and-the-talos-signer)). `--skip-first-key` is an assertion by
the operator that the cluster already holds one: the command never reads the key, so it cannot tell a
stale key from a current one. The refusals of the route are named by rule and never quoted; a first
key the server refuses stops the run with exit 1 and nothing after it is sent, and a Talos read that
failed on the server is exit 1 with `talos-access-unavailable`. An answer that never came (a Ctrl-C
while the request was in flight) leaves the outcome unknown, exit 3: the next step is to run the
command again, or to read the cluster's `caKeyVersion` from the audit trail. No OpenBao address or
token is needed, and no policy of the operator's own is used.

The commands that the run prints name the context the run selected, so each reaches the same
server. A missing endpoint (none in the context, none given with `--endpoint`) is exit 2 before any
request, like a file name that cannot be printed back in a command.

The text output lists the cluster, the first key, the draft and one row per member, then the next
commands. `-o json` and `-o yaml` print one object once, at the end:
`{cluster, firstKey, draft, machines[]}`, each member with `{node, machine, add, import}` and, only once the run reached the assignment step for
a machine whose import was released, `assignment` (its `state` is `created` for one this run wrote and
`existing` for one it found and left as it was), and, only for a
machine this run recorded, `name` (the name it was given, absent when it has none) and `nameNote` (how it was
named, or why it was not) and, when the name was refused as held, `nameHeldBy` (the holder's identifier), each step
with a `state` and, when it did not finish, the `command` that carries on and the `error` line. The
answer of an import start is never printed. The exit code is that of the step that stopped the run (the
usual exit codes: 1 a refusal, 3 an unknown outcome, 4 an import that ended failed). With `--review` the
first import pauses and the command exits 0, printing `import review`, `import continue` and the
command to run again after the continue, which imports the next machine only. The command stops, with no
retry, when another write moves the draft between two imports (the ETag rule of
[§5.3](#53-protected-import-with-review) and client contracts §8.3).

**The administrator talosconfig** (`cluster talosconfig <cluster> --out <file> [--lifetime <duration>]`,
[persistence and API §3.4](persistence-api.md#34-first-keys-and-the-talos-signer), API revision 40) is a
file with a private key that gives full Talos administrator access to the cluster's nodes until it
expires; nothing revokes it. `--out` is required, `-` is refused, and the command prints none of the
file in any output form: it creates the file with mode 0600 before it asks, never over another one,
and removes it where it saves nothing. The table output says where the file is, when it expires, that
nothing revokes it, the Talos endpoints it names (or that `talosctl` needs `-e`) and the certificate's
serial; `-o json` and `-o yaml` print the server's answer without its `talosconfig` member. A refusal
says what to do in words. A lost answer is an unknown outcome, exit 3, with the repeat line, and beside
it that a file may have been handed out; the repeat gets the file where the first request never
committed, and otherwise says the file was handed out and not received, so the command is run again
for a new one. An answer the command cannot save is exit 6, with the serial and the expiry of the file
that is out.

**The administrator kubeconfig** (`cluster kubeconfig <cluster> --out <file> [--lifetime <duration>]`,
[persistence and API §3.4](persistence-api.md#34-first-keys-and-the-talos-signer), API revision 42) is a
file with a private key that gives full Kubernetes administrator access to the cluster until it
expires, whatever the cluster's role bindings say; nothing revokes it. The command does with the file
and with a lost or unsaved answer what `cluster talosconfig` does, and leaves the `kubeconfig` member
out of `-o json` and `-o yaml`. The table output also names the server, which is the cluster's recorded
endpoint and may need editing in the file, and the user the cluster's audit log shows,
`bronzeward:<act>`. A cluster whose first key held no Kubernetes CA is refused with the first key to
supply.

### 5.3 Protected import with review

```text
$ bronzewardctl draft create --cluster cl_9fd…m3ka --title "import worker-3"
Draft drf_2rmp…457a open, revision 1.
$ bronzewardctl import start --machine mch_b3c…aa2q --draft drf_2rmp…457a --review
Import ing_6fd…q2la started (operation op_zcfw…5mcm). Staging: encrypted. Review: requested.
  staged ... paused for review (generation 1, expires 14:52).
Run: bronzewardctl --context 'lab' import review ing_6fd…q2la
$ bronzewardctl import review ing_6fd…q2la
[ protected review: this client writes it nowhere but this terminal. Terminal scrollback,
  session recording and screen capture are outside its control. ]
machine:
  install:
    disk: /dev/sda
  files:
    - path: /var/etc/example.conf
      content: "token = BWSYNTH-example"            # synthetic; not recognised by the schema
  ...
Mark a value as secret by its path, one per line; empty line to finish:
mark> doc[0]/machine/files/0/content
mark>
Marked 1 path; re-staged and paused again (generation 2). Review again or continue.
$ bronzewardctl import continue ing_6fd…q2la
Continued. Import released into draft drf_2rmp…457a (now revision 2).
```

Facts: review needs encrypted staging and is requested when the import starts
(`internal/api/ingestions.go:121-124`). The review needs a human `warden` and is answered with
`Cache-Control: no-store` (`internal/api/review.go:18-31`). It may contain secrets the schema
did not recognise; that is why it exists ([compilation §3.6](compilation.md#36-operator-review)).
A mark is refused with the rule and the mark's position, never its path
([compilation §3.6](compilation.md#36-operator-review), item 4). A continuation is accepted
(`202`) and runs in the background; if the draft moved meanwhile, that run ends the operation
`failed` and abandons the claim itself, so nothing is left to abandon
(`internal/api/continuations.go:60-63`, `internal/api/runner.go:108-112`,
`internal/api/runner.go:384-386`, `internal/api/runner.go:457-468`). Marks are HMAC-keyed in the idempotency
fingerprint and never stored (`internal/api/marks.go:58-68`).

As qualified by [client contracts §11.3](client-contracts.md#113-cli-review) against
[compilation §3.6](compilation.md#36-operator-review), the CLI shows the review only on a terminal,
through an in-process pager with no temporary file and no `$EDITOR`
(`cmd/bronzewardctl/review.go:29-31`, `cmd/bronzewardctl/review.go:78`). It is refused when stdout
is not a terminal, with no override (`cmd/bronzewardctl/review.go:47-48`, which also asks for a
terminal on stdin), and it has no `-o json`, `-o yaml`, export or save form
(`cmd/bronzewardctl/review.go:44`): a
warning would not stop ordinary redirection or log retention. This limits what the client
itself persists; it does not prevent capture by the terminal, a recording, a host crash dump or
the operator copying it. Marks come from the prompt or stdin, never from argv or a client-read file
(`cmd/bronzewardctl/fragments.go:266-278`, `cmd/bronzewardctl/commandtable.go:184`),
because a mark's path can name a secret mapping key
([persistence and API §7.1](persistence-api.md#71-the-key); [§9](#9-secret-handling-in-the-clients),
[§12](#12-alternatives-and-recommendations) C4).

Failure branches the clients must show, each from `GET /ingestions/{id}` states `held`, `paused`,
`resumed`, `released` and `abandoned` ([compilation §3.2](compilation.md#32-claim-states-and-timers)):

```text
$ bronzewardctl import continue ing_6fd…q2la
Continued (operation op_zcfw…5mcm) ... failed: precondition-failed. The draft changed after
this import started, so the import was not applied and its claim is abandoned.   # exit 4
Read the draft's current revision, which keeps its ETag, then import again:
  bronzewardctl --context lab draft show drf_2rmp…457a
  bronzewardctl --context 'lab' import start --machine mch_b3c…aa2q --draft drf_2rmp…457a --review
  (the server keeps no document and no marks: if the import had --file or --marks, add them again)
$ bronzewardctl import status ing_8nw…c5ra                 # a different import, its runner gone
State: held, lease lapsed 3m ago (owner generation 2). Encrypted staging.
Take it over to resume, or abandon it:
  bronzewardctl --context 'lab' import takeover ing_8nw…c5ra
```

A machine recorded from an existing cluster has no `Applied` yet, and an `apply-config` plan
for it is refused until it is adopted (`internal/api/plans.go`). Adopting
gives the machine an assignment in the import draft, publishes it and adopts
the machine with an adopt plan that binds no drift record. An assignment may select nothing
(`bronzewardctl assignment set <machine> --draft <draft> --none`): the machine's configuration is
then its import base plus the hostname fill that [compilation](compilation.md), "Which hostname
wins", defines, the same configuration as with no
assignment, and the release holds the
assignment revision a plan binds ([persistence and API choice §17.47](persistence-api.md)). A machine
published with no assignment has no assignment revision in the release, and any plan for it is
refused in words that name the next step: add an assignment for the machine to a draft, one that
selects nothing is enough, publish that draft, then plan the release it makes
(`internal/api/plans.go`; `docs/operator/walkthrough.md`, "S3 adoption")
([execution and recovery §6.3](execution-recovery.md#63-adopt), existing-cluster adoption;
[acceptance plan S3](acceptance-plan.md#s3-approval), adoption part):

```text
$ bronzewardctl assignment set mch_b3c…aa2q --draft drf_2rmp…457a --fragment cluster=cluster-base
Assignment saved (draft revision 3).
$ bronzewardctl publish drf_2rmp…457a                          # role: publisher
Publishing draft drf_2rmp…457a revision 3 (operation op_t6j…w2na) ... succeeded.
Release rel_9vbn…c1ta is now Desired for 4 machines: every machine of cluster cl_9fd…m3ka with
an import base. Nothing has been sent to any machine.
mch_b3c…aa2q has no Applied: adopt it with an adopt plan.
$ bronzewardctl plan create --release rel_9vbn…c1ta --machine mch_b3c…aa2q --operation adopt
Plan pln_h2d…r8qa proposed: adopt (no drift record, no baseline revision).
It sends nothing to the machine. It is not approved.
$ bronzewardctl approve pln_h2d…r8qa                           # role: warden, human
...
Approved. The controller records the adoption without sending anything; Applied becomes
rel_9vbn…c1ta (adoption) once it does.
```

The approval screen is §5.6's, with the adoption baseline evidence in place of a diff
(`internal/api/plans.go:138-168`). An adoption records the digest of the node's own bytes
([§2.4](#24-desired-applied-and-observed)); the plan's evidence says whether the release's
artifact differs from them (`pendingConvergence`, `internal/api/plans.go:315`). In this
example the adopt plan reports `pendingConvergence: false`: the compiled artifact is
byte-identical to what the node runs, which equal values alone would not establish. §5.6's later
`apply-config` plan shows a diff from `rel_9vbn…c1ta`; in this example none of the plan's
withholding cases applies (`internal/api/plans.go:470-477`).
Had the artifact differed, that plan would show "Diff withheld": no redacted form exists of what
the machine runs (`internal/api/plans.go:457-472`), unless the release differs in form only
(§2.4, `fromFormOnly`): while no drift is open and Applied is still the import base's digest, the
diff is shown and says the apply removes the comments of the adopted configuration. A real node reads `pendingConvergence:
true` and `formOnly: true` here, since its text carries comments the compilation drops.

### 5.4 Editing fragments, profiles and assignments

```text
$ bronzewardctl fragment set worker-labels --draft drf_8kdq…z6pa --layer role \
    --file worker-labels.yaml --declarations worker-labels.refs.yaml --base frv_1ab…
Fragment worker-labels saved in draft drf_8kdq…z6pa as frv_3jn…k4ma (revision 2); draft revision 4.
$ bronzewardctl profile set workers --draft drf_8kdq…z6pa --fragments worker-labels,worker-sysctls
Profile workers saved: pins worker-labels frv_3jn…k4ma, worker-sysctls frv_8wq…c3ra (draft revision 5).
A profile pins revisions: after changing either fragment, set the profile again to use it.
$ bronzewardctl assignment set mch_b3c…aa2q --draft drf_8kdq…z6pa --profiles workers \
    --fragment cluster=cluster-base
Assignment saved (draft revision 6).
$ bronzewardctl draft show drf_8kdq…z6pa
Draft drf_8kdq…z6pa "worker labels" open, revision 6, cluster cl_9fd… (lab-a)
  import base   mch_b3c…aa2q   ibr_2xx…qa4m
  fragment      worker-labels  role     changed (base frv_1ab…, now frv_3jn…)
  profile       workers        2 fragments
  assignment    mch_b3c…aa2q   profiles: workers; cluster: cluster-base
Not rendered yet: publish to see each machine's configuration.   # G5
```

A profile lists fragment revision IDs, not names (`internal/api/sources.go:72-78`;
`docs/operator/walkthrough.md:199`); the CLI resolves each name to its revision in the draft and
says that the profile pins it. A name can resolve to another revision later. So when the outcome
of `profile set` is unknown, the block of
[client contracts §8.4](client-contracts.md#84-idempotency-and-ambiguous-responses) item 4 names the revision IDs it
sent, and a repeat takes only those IDs and resolves nothing. The draft's ETag changes on every write
(`internal/api/drafts.go:174-180`). The
CLI remembers the last ETag it saw for each draft in the context, sends it as `If-Match`, and
stores the new one from each response (`internal/client/state.go:80-104`,
`internal/client/write.go:600`, `internal/client/write.go:705-706`). If another author changed the draft:

```text
$ bronzewardctl fragment set worker-labels --draft drf_8kdq…z6pa --file worker-labels.yaml
Refused: precondition-failed. The draft changed since you last read it (you saw revision 6, it is
now revision 7). Nothing was saved. Review the change before writing again:
  bronzewardctl --context 'lab' draft show drf_8kdq…z6pa
```

The client never fetches the new ETag and repeats the write by itself, which would overwrite the
other author's change unseen ([persistence and API §4.1](persistence-api.md#41-etags)). A
fragment `document` is never in argv: `--file` or stdin.

In the web console the draft page is a short list of entries, each with an **Open** link, and each entry's editor
is a page of its own with "Back to the draft" at the top
([ginsys/bronzeward#1542](https://github.com/ginsys/bronzeward/issues/1542)). What the draft changes and its shared
names are on its Change step, and Adopt these machines, Publish and Discard on its Publish step.

The web editor edits an assignment as lists. The machine is the entry's key. The list of profile
names and the list of each layer's fragment names are ordered, and the keyboard moves a row. An
assignment stores names, so a later save of a profile or fragment changes what the machine
composes. A profile stores revision IDs instead, and the editor shows that difference.
The pickers of an assignment and of a cluster's profile offer what the draft's cluster can select
([ginsys/bronzeward#1355](https://github.com/ginsys/bronzeward/issues/1355)): the draft's own entries, its adoptions
and shared edits, the cluster's own published names, and each shared name the cluster follows and the draft does not
stop following, at the revision it follows. While the adoptions are read again they offer no followed name until the
answer arrives. The draft's own entry comes first and the followed revision last. Between them a profile's pin takes the
draft's adoption or shared edit before the cluster's own name, as `profile set` does below, and an assignment's name
takes the cluster's own name first, as publication composes it. A fragment is offered in the layer of the revision its
name resolves to. A shared name that neither the cluster follows nor the draft adopts or edits is not offered. Where
the adoptions of fragments or of profiles could not be read, the pane says which, offers no followed name of that kind
and offers to read them again.
"Show composition and references" reads the revisions that the lists name and shows the
composition order above, with the profile pins of a layer first. For each fragment it shows each
reference with its declared kind and version (the CA key's typed reference has a kind only), and whether the reference is declared, carried and
not declared, or declared and not in the document. It reads on request and shows no document or
value.

**What the author read (`--base`, API revision 28).** The draft ETag guards the draft, not the
published name. A write that takes its base from a published head (the draft's first of that name or
machine, and every write of a shared one) names the revision its author read
([persistence and API §3.1](persistence-api.md#31-sources-drafts-and-heads)), or it is refused
`409 conflict` `rule: stale-base` and saves nothing. In the CLI the operator gives it as `--base`,
the current revision ID that `fragment show`, `profile show` or `assignment show` of the head
printed; the client never looks it up for the write. In the first example `worker-labels` is
published at `frv_1ab…`; `workers` and the machine's assignment are new, so they take no `--base`.

**What the author read of an adoption (`--following`, API revision 30).** The cluster's adoption of a
shared name is a base too. A write over it (`fragment adopt` and `profile adopt`, with or without
`--remove`, `fragment detach` and `profile detach`, and the web editor's Save of a shared entry) names the library revision the cluster followed when its author read it
([persistence and API §3.1.1](persistence-api.md#311-shared-fragments-and-profiles-the-library-scope)),
or it is refused `409 conflict` `rule: stale-base` `scope: adoption` and saves nothing. In the CLI the operator
gives it as `--following`, the revision `fragment uses` or `profile uses` prints in this cluster's row
with `-` under `VIA`, and leaves it out where the cluster follows none; the client never looks it up for the write. A cluster that
followed the revision, was moved off it and back before the write has the state its author read, so the write
is accepted.

**Starting a change from the object (web).** The page of a published assignment, and of a cluster's own fragment or
profile, has **Edit**, a machine's page has **Edit what it gets**, and the Library has an Edit link
on the row of each published fragment and profile of one cluster (an assignment's Edit is on its own page). Each asks
which draft takes the change: the open drafts of the object's cluster,
a draft that already changes the entry saying so, or a new one. One open
draft is shown chosen; of several none is; a draft is made only on the press that says it makes one. The draft's page
then opens that editor, when it is first read and the draft is open; an address that changes later on the same page
replaces no editor. The command line has no equal form: `draft create` and `--draft` already make the choice.

**A fragment of the library (web).** **New fragment** opens a page of its own, which starts from a name and a Talos
version and not from a cluster, and asks for no draft and no layer. The versions are those the console has a document
list for. Where there is one, the page starts on it. Where there are more, it starts on the version every cluster the
reader sees has, if that is one of them; else the reader chooses before a document is added.
A shared fragment whose revision records no version is read the same way, its text read-only until there is a version.
**Save** puts the text into the library ([persistence and API §3.1.3](persistence-api.md#313-saving-in-the-library)),
and the same page saves the next version. A shared fragment's own page has the same editor and, from API revision 61,
names the profiles that hold it, each library profile with a tick: a ticked one is saved with the fragment and gets the
new version, and one not ticked keeps the older one. **New profile** and a library profile's page hold its list of
fragments: add one, take one out, or take a fragment's newer version, then **Save**. A Save refused because two
fragments speak of one setting names them and the setting, and stores nothing. Each Save names the revision the page read, so a fragment that another person
saved meanwhile is not overwritten: the page keeps the typed text, shows the saved one beside it and offers to base the
text on that version. A first Save under a name the library already holds is refused too: the page keeps the typed text
and links to the Library.
Only an author of the whole installation may save; any other reader sees the text read-only. A server below API revision
57 does not serve the route, and the page says so beside **Save**. The command line has `fragment save --contract`, which
names the version the same way.

A draft makes no new shared fragment or profile. One that already holds a shared fragment keeps its editor. Where the
entry's revision in the draft records a Talos version, or else the published revision does, the editor says "Made for
Talos v1.14" and sends that version with every Save to a server of API revision 47 or later
([persistence and API §3.1.1](persistence-api.md#311-shared-fragments-and-profiles-the-library-scope)).

**What an open draft changes (web).** Under its entries the draft's page shows each one's difference against what is
published now, or, for an adoption, against what the cluster follows: a fragment's layer and declarations with its
text, a profile's and an assignment's pins by name and number. An entry another publication overtook says **changed by
another publication**, by the comparison publication makes (the head's counter against the entry's base; the cluster's
adoption counter for an adoption or a shared edit), and says what to do: a cluster's own entry is made again in another
draft, a shared one is saved again, an adoption is pressed again; a shared removal is not offered again in the editor, so
its text says to open the name and compare. Where an adoption is the same as what the cluster follows, the page says
that, not that nothing differs from what is published. Where that cannot be told, or a side was not read, the
page says so; so it does when, after the counters were read, the draft is read again and is no longer open or has
another revision, because what was read describes a draft that is gone (its own publication moves the counters, a write
can give a shared entry a new base). `draft show` adds the same words to the line of an open draft's entry, and says
nothing of another publication in that case either.

The web editors name it themselves, and only a revision they showed. When a new entry's name or
machine is published, the pane shows what is published beside the editor, read for the name or
machine typed now, and does not write into the editor. The one exception is a pane opened by **Edit** on the
object's page ([ginsys/bronzeward#1355](https://github.com/ginsys/bronzeward/issues/1355), whose scope asks for the
editor with the published text in it): on a name or machine the draft holds no entry for, it fills the empty editor
once from the published revision its Save then names. It never fills it again; where that revision is no longer the
published one when the pane reads it again, the text stays and the pane says that it changed.
A shared entry whose head moved since its text
shows the published content beside the person's text with a sentence that says what happened. A
Save refused `stale-base` reads the name typed now again and shows what is published now; an answer
for a name no longer typed only makes the pane read the name typed now again, and keeps no flag. A
shared entry's pane also reads what this cluster follows of its name, says so in one
sentence (the cluster follows the published revision, another one, or none) and names that adoption with
its Save; nothing is sent while that read is pending or failed. The adoption page's Adopt and Stop
following name the adoption of this cluster that the page shows, and a press the server refuses as
stale makes the page read the row again, so the next press names what that read shows. The
next Save or Remove names the revision shown for that name: reading, then one press. While the
published one is unread, or its read failed, nothing is sent; for a profile the same holds while the
name of any published pin is unread, and a failed name has its own read-again control. No identifier is shown. The pane cannot tell that the person compared the two.

#### Shared fragments and profiles

A fragment or profile that several clusters use is **shared** ([persistence and API §3.1.1](persistence-api.md#311-shared-fragments-and-profiles-the-library-scope), choice §17.28). A
change to it reaches no cluster by itself: it is saved in the library ([persistence and API §3.1.3](persistence-api.md#313-saving-in-the-library)),
a cluster takes it in its own draft, and reads it in its own plan.

```text
$ bronzewardctl fragment save ntp-servers --file ntp.yaml --base frv_1ab… --profile workers
Saved shared fragment ntp-servers, revision 3; profile workers revision 2 (prv_8cd…).
No machine has changed. Clusters that use it stay on their version: bronzewardctl --context 'lab' fragment uses 'ntp-servers' --behind
To change it, give --base frv_6tn…2qba to fragment save.
$ bronzewardctl fragment adopt ntp-servers --draft drf_8kdq…z6pa --following frv_1ab…
Cluster lab-a adopts fragment ntp-servers frv_6tn…2qba, was frv_1ab… (draft revision 5). Reaches 4 machines.
$ bronzewardctl draft impact drf_8kdq…z6pa
fragment ntp-servers  shared  gains in lab-a: 4 machines (mch_b3c…aa2q and 3 more; assignment)
                              stays unchanged: lab-b on frv_1ab…, prod on frv_1ab…
$ bronzewardctl publish drf_8kdq…z6pa
$ bronzewardctl fragment uses ntp-servers --behind      # read against the published head
Library fragment ntp-servers, revision 3 (frv_6tn…2qba).
No profile holds an older revision.
Clusters using it:
CLUSTER  ADOPTED    HEAD       RELEASE      MACHINES  VIA
lab-b    frv_1ab…   frv_6tn…   rel_c2d…     6         -
prod     frv_1ab…   frv_6tn…   rel_e5f…     12        -
Cluster profiles and clusters are those you may see.
```

A cluster that reaches the fragment only through an adopted shared profile has a row of its own, with that profile under
VIA and `-` as its release. That row is no adoption of the fragment, so a client that reads a cluster's view of the name
skips it.

In another cluster's draft the same revision is taken with `fragment adopt`, which names it
(`--revision`, the head when none is given) and prints the machines it reaches there:

```text
$ bronzewardctl fragment adopt ntp-servers --draft drf_p4cx…7mda --revision frv_6tn…2qba
Cluster prod adopts ntp-servers frv_6tn…2qba, was frv_1ab… (draft revision 3). Reaches 12 machines.
A profile of this cluster that pins ntp-servers must be set again to use it.
```

`fragment adopt <name> --remove` stops this cluster following the name (the removal of its adoption; it takes no `--revision`),
and the cluster loses the name unless it holds its own. `fragment detach <name>` asks the server to copy the adopted revision into this cluster's own fragment of that name
and drop the adoption in one step of the draft, so the cluster stops following it. A shared revision holds no secret
reference ([persistence and API §3.1.1](persistence-api.md#311-shared-fragments-and-profiles-the-library-scope)): a document
that does is refused, and a fragment with a secret stays in one cluster. `draft impact` reads the source graph and
renders nothing (G5): the configuration still appears only after publication. In `profile set`, a fragment name pins
the revision this cluster composes for it (the draft's own entry, its adoption or shared edit, the cluster's own head,
then the revision it adopted); in `profile save` it pins the revision the library holds.

The web editor shows the same: a fragment or profile list marks the shared ones, a draft's Entries list names the
machines each entry reaches, its Change step lists each adoption and each shared entry with the machines it reaches here
and the other clusters it leaves unchanged, and a shared
fragment's page lists every cluster with the revision it is on and which are behind. A cluster is never moved from
that page: adopting is a draft entry of that cluster.

An open draft's page carries a **Shared names** block, which reads when it is opened. It lists each shared fragment and
profile that has a head, with this cluster's view of it in words: the draft's own entry first (it adopts a revision, it
stops following, it changes the shared name, it removes it), else the revision the cluster is on and whether that is
behind the shared head, else that the name is only reached through a shared profile, which is not an adoption, else that
it is not followed. A shared name whose head was removed is listed only where this cluster still follows it (a read that
failed shows its failure line instead), says so in words, and offers Stop following and not Adopt. A revision is named by
when it was saved, and by its number once revisions have one, never by its identifier ([client
contracts](client-contracts.md#14-proposed-api-gap-issues-and-downstream-refinement) A7 to A10). **Adopt**
(offered where the cluster is not on the head's revision, and for any adoption the draft has staged) and **Stop following** (offered where a name is followed) each
show before the press what they record, in the draft only and for this cluster only, and one press sends the entry: Adopt
puts the head's revision, Stop following removes the adoption. Nothing is typed back. A fragment's adoption adds that a
profile of this cluster that pins the name keeps its pin. The refusals a publication or an entry meets are worded with
the command line's causes and next steps (`library-reference`, `library-removed`, `name-in-two-scopes`,
`library-pin-conflict`, `detach-pin-not-in-view`), and a stale adoption names the shared head that moved. An entry staged
before another draft changed this cluster's adoption would be refused at publication, so the block offers the press again
(Adopt or Stop following) where the entry's base is not the adoption's counter now, and says why. A removed adoption
is not listed ([persistence and API §3.1.1](persistence-api.md#311-shared-fragments-and-profiles-the-library-scope)),
so the block cannot read its counter and reads it as none: an Adopt staged on a counter is then offered again whatever
happened to the adoption since, and the press records the counter it finds, while a Stop following is not offered
again, since the removal of an adoption that is gone is refused `404`. The web offers
no detach; `fragment detach` stays in the command line.

The fragment and profile editors of a draft make a new entry of the cluster only. A shared entry that the draft already
holds opens its editor with the scope fixed. Save sends the shared entry (`scope: library` in the body) and Remove
sends it as the removal's `scope` query; both say before the press what they record, in this draft and for this cluster
only (the cluster takes the new revision when the draft is published, no other cluster changes, and clusters that adopted a
removed name keep their revision). Where another person's change takes the entry out of the draft while its editor is
open, the editor keeps its text and sends nothing. The address of a shared entry that the draft does not hold shows a
sentence that says so, with a link to the Library. The cluster's own entry and the shared entry of one name are two
entries with their own editors. A shared profile pins
shared fragment revisions (the ones the draft saves as shared first, else each shared fragment's current revision) and a
cluster's profile pins the cluster's; a document that holds a secret reference is refused by the server (`library-reference`),
which the editor words with its next step.

### 5.5 Publication, rendered review and provenance

```text
$ bronzewardctl publish drf_8kdq…z6pa          # role: publisher
Publishing draft drf_8kdq…z6pa revision 6 (operation op_m2a…z7ka) ... succeeded.
Release rel_h7rt…2bd is now Desired for 4 machines: every machine of cluster cl_9fd…m3ka with
an import base. Nothing has been sent to any machine.
Next (mch_b3c…aa2q has an Applied, so apply-config; a machine with none is adopted first, §5.3):
  bronzewardctl --context 'lab' plan create --release rel_h7rt…2bd --machine mch_b3c…aa2q --operation apply-config
$ bronzewardctl release show rel_h7rt…2bd
Release rel_h7rt…2bd  cluster cl_9fd… (lab-a)  published by ops-ben (publisher) 10:02
Renderer   contract v1.14, machinery v1.14.7, Kubernetes v1.36.2
Built from (source revisions, not configuration):
  fragment     cluster-base    frv_5cz…h1ma
  fragment     worker-labels   frv_3jn…k4ma
  fragment     worker-sysctls  frv_8wq…c3ra
  profile      workers         prv_7ce…m2qa
  assignment   mch_b3c…aa2q    asr_5qp…d7fa
  assignment   3 more, one per other covered machine
Rendered configuration per machine (4):
  mch_b3c…aa2q   validated: metal   bronzewardctl release review rel_h7rt…2bd mch_b3c…aa2q
  mch_k2p…7xqa, mch_tqhc…35uq, mch_w4ze…n3fa: the same command with their IDs
$ bronzewardctl release provenance rel_h7rt…2bd mch_b3c…aa2q
REFERENCE                VERSION  FROM (REVISION, PATH)                           RENDERED AT
registry/example-pass    1        frv_3jn…k4ma, doc[0]/machine/registries/…/password  doc[0]/machine/registries/…/password
Provenance covers secret references only; other fields are not traced.         # G6
```

The publish operation's `result` names the release (`internal/api/publish.go:323`); a draft
does not (`internal/api/inventory.go:349-356`, [§11](#11-api-gap-audit) G4). A publication that
cannot get fresh evidence for every covered machine fails rather than select a new `Desired`
([design §12.6](../design/Talos_Configuration_and_Machine_Management_Design.md#126-offline-semantics)).

### 5.6 Plan and approval

```text
$ bronzewardctl plan create --release rel_h7rt…2bd --machine mch_b3c…aa2q \
    --operation apply-config --mode no-reboot             # signed in as ops-ben; role: publisher
Plan pln_f645…cawy proposed. It is not approved and nothing will run until a warden approves.
$ bronzewardctl approve pln_f645…cawy                      # ops-ben; role: warden, human
Plan pln_f645…cawy  proposed  expires 2026-10-22 10:05 (in 23h59m)
  Machine       mch_b3c…aa2q  10.5.0.5:50000  cluster cl_9fd… (lab-a)  route 10.5.0.5:50000
  Operation     apply-config, mode no-reboot
  Release       rel_h7rt…2bd   (machine Desired: rel_h7rt…2bd)
  Assignment    asr_5qp…d7fa (revision 3)   baseline revision 4, drift record none
  Deadlines     transport 1m, verification 10m, observation age 5m, attempts 3
  Created by    ops-ben (publisher)   epoch ep_bqek…ekgi
Evidence
  Validation    passed at publication (contract v1.14, machinery v1.14.7)
  Dry run       not available: the PoC has none
  Diff          whole redacted configuration, applied rel_9vbn…c1ta -> rel_h7rt…2bd
    @@ KubeNodeConfig labels @@
    +  team: storage
Self-approval   predicted: you created this plan and published this release, and authored no
                fragment, profile or assignment revision in it. Import-base authorship and
                automation you own are not predicted. The approval records the actual
                reasons; self-approval is marked and allowed.
Answering y records your approval of this plan as you. Approve it? [y/N]: y
Approved (apr_2ztr…47vy). Recorded self-approval reasons: created-plan, published.
The controller re-checks the plan at use time; it applies it only if every check passes.
```

The fields shown are the plan resource's (`internal/api/plans.go:172-201`) and its evidence
kinds: diff or withheld diff, adoption baseline, validation, and an unavailable dry run
(`internal/api/plans.go:128-168`). Omitted plan values take configured defaults
(`internal/config/config.go:141-148`). Self-approval is computed when the approval is recorded,
with the reasons `created-plan`, `published`, `authored-change`, `authored-reused` and
`owned-automation`, then marked and allowed (`internal/api/approvals.go:220-226`;
[design §13.7](../design/Talos_Configuration_and_Machine_Management_Design.md#137-poc-identity-and-approval-policy)).
Before approval a client predicts `created-plan` and `published` from the plan's creator and the
release's publisher, and `authored-change` and `authored-reused` for fragment, profile and
assignment revisions from the release's `sources[]` (`internal/api/releases.go:29-34`), each
revision's `author` (`internal/api/sources.go:60`, `internal/api/sources.go:77`,
`internal/api/sources.go:87`) and the draft's entries, which name the revisions it introduced
(`internal/api/reads.go:265-287`; `internal/api/approvals.go:200-215`). Import-base authorship
and `owned-automation` cannot be predicted: no read serves an import-base revision's author for
a release, or a service principal's responsible human. The prediction therefore never presents
an approver as clear of self-approval; the returned approval owns the reasons.

**The web client's apply page** (`/releases/<id>/apply`, ginsys/bronzeward#1096; `web/src/apply.tsx`,
`web/src/apply.ts`). A release's
changes reach several machines at once, and one plan page per machine asks the same question again each
time. The page lists the release's machines, each with its name, its role (`role`, control plane or worker,
shown only where the read has one) and the profiles of its assignment revision as small labels, none chosen.
**Show apply** makes one apply-config plan for each machine chosen (a publisher) and lists each plan's own
stored change on request, the change a person reads being the change of the plan approved. Each plan it makes
skips standing approval rules (`skipStandingRules`,
[persistence and API §10.3.3](persistence-api.md#1033-standing-approval-rules)), so that no rule approves it and
nothing is sent before the person presses **Apply**; a machine whose plan a rule had already approved shows as
approved, as any approved plan does. **Apply** records
one approval for each plan shown and then starts each one's apply (a warden), and only starts a plan that is
already approved and waits; it carries on past a machine the server refuses, and says so in
that machine's line, which also says when a plan was approved and its apply was not started. Each line says where the machine stands for this release, read from the machine's
position and no other source (`web/src/apply.ts:60-76`, drawn at `web/src/apply.tsx:46-47`): not applied, a plan
ready, approved and waiting to start, waiting behind another machine's apply (the controller applies one machine of a cluster at a time),
applying, applied, or stopped, with the reason. What a step of the page says while it runs, and the answer of a write
that was refused or has an unknown outcome, is a note about the press, drawn after the line in the same row until the
write has succeeded; it is not the machine's state. A plan
that somebody else prepared and that is ready is reused and never made twice, so a warden can apply plans
a publisher prepared. A plan the page made and the person did not approve is cancelled
when its machine is no longer chosen and when the page is left, including a plan whose creation is answered
after that; the choice cannot change while the page works, and a plan Apply was pressed for is never
cancelled. The page cancels only a plan that is still unapproved (`onlyUnapproved`, [persistence and API
§9.3](persistence-api.md#93-examples)), so one somebody else approved meanwhile stays. One the page loses (the tab is closed) expires with the plan default; a creation whose outcome is
unknown leaves a plan the page has no ID for (`web/src/apply.ts:104`, `web/src/apply.ts:128-132`).
Above the machines, the page lists each shared fragment or profile whose adoption this release moved, with the
revision before and after (`previous` and `revision` of the release's `sources`, API revision 19) and the machines of
this cluster it reaches (`web/src/apply-shared.tsx`). A source counts as moved when `adoptionRevision` is set and
`previous` differs from `revision`; a removed name (no `revision`) reaches no machine. The machines are derived from the
release's own assignment revisions (a name selected in a layer, or a profile selected by name) and profile revisions
(a fragment revision a selected profile pins); a machine whose assignment, or a profile whose pins, cannot be read is
said to be unread, and the list is then said to be possibly short. The other clusters that stay on the old revision are
the rows of the name's `adoptions?behind=true` read that are not this cluster, named by their cluster names as
information. They are not chosen, planned or approved here: one apply stays one cluster, and each cluster reads the
change in its own plan. The block holds no checkbox, button or form of its own.
The machine's page shows the plan its position names, which is the newest plan of the machine that the position
counts (one that has expired, was cancelled or was committed, or an adopt plan a refusal names, is not named), with who prepared it and
when, read from the plan (`web/src/nextstep.tsx:114-122`, `web/src/machine.tsx:465`); any other plan stays reachable
through the page's list of the machine's plans. No route returns a change before a plan
exists, so showing it means making the plan.
**Apply** stays off while any plan's change is unread, bound to a drift record (it overwrites a configuration no reviewer has seen), or withheld by the server (a configuration that could not be
redacted, or a machine holding a configuration other than the one Bronzeward applied, so the two cannot be
compared; for an adopted machine whose first apply has not converged and has no open change on it, where the server has not hidden the change from this reader (`hidden`) and the plan reverts no open change, the page says the machine still runs the configuration read from the node and later changes may be shown once that apply has converged; a hidden change keeps the words for a hidden copy, and any other keeps the two causes; where the plan's diff carries `withheldReason` (API revision 38), the page says that cause alone, taken from the plan (each row still reads the machine's position, which decides its row, and the plan page's next step reads the machine only for its name, which its title reads too, and not its position), except an `adopt` plan and a plan bound to a drift record whose reason is `pending-convergence`, which keep the words above, and a plan with no reason or an unknown value keeps the words above): the page names that plan and links to its plan page, where the person can read what it records and
approve it, or start its apply, one plan at a time, a choice the plan page leaves to the person and the batch does not. That plan is
handed to the person as its line is drawn: leaving the page, by any route, does not cancel it (the late answer of
its own creation included), and the line says it stays and can be cancelled on its own page. Show apply and Apply send nothing new while a write of the page is
open, with an unknown outcome, until the person repeats it or dismisses its notice (the rule of every form of the
console, `startsNew`); that holds for the next request of a running batch too, so one check decides every send
(`openWrite` at `web/src/apply.tsx:102`, the batch's `canSend` at `web/src/apply.tsx:121`, the two buttons at
`web/src/apply.tsx:246` and `web/src/apply.tsx:256`). After a press of either button, Show apply or Apply, the rows
are read again five seconds after the last read answered, so a slow read is never dropped by the next one, for ten
minutes from the press and only while a machine waits to start, waits or applies: each round of reads, once drawn, decides whether
another follows, and no read starts after the ten minutes (`web/src/apply.tsx:26`, `web/src/apply.tsx:165-182`,
`web/src/apply.tsx:217-231`).
A control plane may be chosen: the server does not refuse it and the acceptance tests do not cover it, so the
page says that, and the operator limits say it too. Alternatives: one page per machine and plan (the
repetition above); approving without showing the change (the person approves what they never read); a new
read that computes the changes without a plan (a second source of the diff the plan stores, which could
disagree with it).

In the console the plan page is the confirmation: it shows the plan, the
prediction and, above one "Approve" button, a sentence saying that pressing it records the
person's approval and what the controller does after it (`web/src/approval.tsx:150-157`). No field asks for the plan ID
([#1096](https://github.com/ginsys/bronzeward/issues/1096); the owner removed the typed plan ID
from approval on 2026-11-22, as recorded at the accounting decision in §5.9). Alternatives
rejected: a plan ID typed per machine, which a person does by copying and so shows nothing
more than the press; a machine's name typed, which asks a person to read the name and prove it
by typing, for the one act that records an approval the person can already see on the page; one
press with no sentence, which leaves a person to infer what the press records. `approve` in
the command still prints the plan before asking, and its confirmation is the question
`Approve it? [y/N]`: only `y` or `yes` sends, and Enter, `n` and the end of input send nothing. Approval has no `--yes`.
**Starting the apply is a second step** (ginsys/bronzeward#1487; design §12.7;
[persistence and API §8.1](persistence-api.md#81-plans-and-their-operations), API revision 43). An
approval by a person sends nothing. The plan page of an approved `apply-config` plan that waits has a
panel "Apply" with one **Start apply** button under a sentence that says what it does
(`web/src/approval.tsx`); `bronzewardctl plan apply <plan>` prints the plan and asks
`Start the apply? [y/N]`, with no `--yes`. Both need `warden` and a person. A standing rule's approval
and an adoption need no start.

These are guards against approving by habit without the evidence on screen; they do not prove that a
person typed it, and a script can type `y`. Human-only approval is enforced by the server from the authenticated principal's
class: an automation credential gets `403` with `humanOnly: true`
(`internal/api/api.go:380-392`), and the CLI says so before sending when the context holds an
automation token.

**`bronzewardctl apply <release> (--machine <a,b> | --all) [--diff]`** applies one release to
several machines with one question (ginsys/bronzeward#1096; the campaign lead's ruling of 2026-11-22, 12:23 CET,
that the question is `y/N`, with no `--yes`, and that the end of input sends nothing;
`cmd/bronzewardctl/apply.go`, `cmd/bronzewardctl/confirm.go:36-69`). It makes one
apply-config plan for each machine chosen, by name or ID, so that every change exists to read, each
skipping standing approval rules (from API revision 24,
[persistence and API §10.3.3](persistence-api.md#1033-standing-approval-rules)), and
reuses a plan somebody prepared for this operation that is ready. It reads every plan before it shows
anything and prints each machine with its role and profiles, each plan's own expiry, and the size of its
change (the change itself with `--diff`), on standard error, then asks once. A plan whose change cannot be
read, that overwrites a drifted configuration (a plan with a drift record), or that the server withholds (a configuration that could not be redacted, or a machine holding a
configuration other than the one last applied), is left out, and one this command made is cancelled, so that
nothing is approved unseen; the apply page keeps Apply off for the same reason, and `approve <plan>` then
`plan apply <plan>` handle such a plan one at a time. `y` approves
every plan listed that has no approval, each by its own approval, and starts the apply of each, bound to
the epoch the plans were read at (an epoch that moved
since refuses the rest, and one that moves while they are read stops the command before the list), and each
answered on its own line; a plan already approved and waiting is only started, a plan whose approval was
not answered is not started, a refusal for one machine leaves the others approved and started and exits
non-zero, and so
does a plan that could not be made. An approval or a cancellation whose outcome is unknown is reported as
unknown, never as unapproved or as not cancelled, and exits 3. Unlike the console's apply page, which sends
nothing new while one of its writes has an unknown outcome, the command goes on with the plans after an approval of
unknown outcome while the epoch holds, and says on that line only that the plans after it were tried in order and that
each plan's own line says what happened to it, never a count: each approval is its own plan under
the same read epoch, the one `y` confirmed them all, and the command has no open write to hold or repeat. Enter, `n` and the end of input approve nothing and cancel the
plans this command made, never one it read, and leave one that somebody else approved meanwhile. A Ctrl-C at the question leaves the plans to expire at the time
each shows. A machine already applied (or one whose Desired release this is, with nothing pending: the release leaves its Applied configuration unchanged, as the page decides), frozen, in drift or in an operation is left out with its reason, and
so is one whose waiting plan is not this release's apply plan: another operation's (an adopt plan is decided on the
machine's page) or another release's, for which the server would answer 409, since an apply-config plan is for the
machine's Desired release; no request is sent for it, and the apply page leaves out the same machines in the same
way (`cmd/bronzewardctl/apply.go:201-206`, `web/src/apply.ts:63-67`). A
control plane machine may be chosen: the command says that applying to one was not covered by the acceptance
tests, that machines are applied one at a time and that the order is not promised.
The structured outputs are not offered, since the command asks a person a question. The console's apply
page does the same through the same routes.

```text
$ bronzewardctl apply rel_h7rt…2bd --machine alpha,beta --diff     # ops-ben; role: warden, human
alpha  controlplane  cp-base  plan pln_8m2k…xq4c (made by this command), expires 2026-11-23 14:02:11 UTC
    @@ KubeNodeConfig labels @@
    +  team: storage
beta  worker  worker-base,storage  plan pln_f645…cawy (prepared by somebody else), expires 2026-11-23 09:40:00 UTC
    @@ KubeNodeConfig labels @@
    +  team: storage
A control plane machine is chosen. Applying to a control plane machine was not covered by this version's
acceptance tests. The server does not refuse it, machines are applied one at a time, and you decide.
The controller re-checks each plan when it sends it and applies it only if every check passes, one machine of
a cluster at a time, in an order the controller does not promise. A plan that is still
proposed or approved at the time shown for it expires then.
Answering y records your approval of the 2 plans listed as you and starts their apply. Approve and start them? [y/N]: y
alpha: approved (apr_2ztr…47vy) and apply started. Recorded self-approval reasons: created-plan, published.
beta: approved (apr_6kqd…m3xe) and apply started. Recorded self-approval reasons: none.
```

**The web client's adopt button approves the plans it creates in the same press, from no plan page**
(the owner's decision of 2026-11-21 18:22 CET, typed in
the campaign lead's session, answering "A" to the question whether one action may take a draft's machines
under management). On a draft that holds an import base, for a person who holds `warden`, which includes
the author and publisher roles, the web client's "Adopt these machines" first adds, to a machine of the draft that has
no assignment entry and no assignment head, an assignment that selects nothing (the machine's configuration is
its import base plus the hostname fill that [compilation](compilation.md), "Which hostname wins", defines), each write under the ETag the one before answered, then publishes the draft as the page
showed it (the publication carries the ETag of the last write, or the page's when none was needed, and is
refused when another author changed the draft since), creates an adopt plan for each machine with no `Applied` and approves each
plan as the signed-in person: the sentence above the button, which says what the press does and that it
sends nothing to any machine, is the confirmation, as the sentence above Approve is on the plan page
(above). The plan page is what differs: the button shows no plan before it approves it, which is why it is
limited to an adoption of a draft's machines with no `Applied`. Its plans skip standing approval rules
(`skipStandingRules`, [persistence and API §10.3.3](persistence-api.md#1033-standing-approval-rules)), so
that each approval is the person's and no rule's. Every act is the existing route,
recorded one by one, and the approval records self-approval as the server computes it. A first adopt plan
binds no drift record, and a machine with an `Applied` keeps the separate steps on the plan page. The
command's `approve` asks `Approve it? [y/N]`
([client contracts A11](client-contracts.md#14-proposed-api-gap-issues-and-downstream-refinement)).

A revert approval adds one line, from `unseenOverwrite` (`internal/api/approvals.go:49-51`):

```text
Overwrites    the drifted configuration of drift record 12, which no reviewer has seen.
              Approving records that you approve overwriting it.
```

The line names the plan's `driftRecord`, not the time the drift opened. The API serves no such
time: an open drift carries its revision and observations only
(`internal/client/apitypes/apitypes.gen.go:1779-1785`).

### 5.7 Operation tracking

```text
$ bronzewardctl operation watch op_q8r…t2na
apply-config  plan pln_f645…cawy, machine mch_b3c…aa2q
Times marked "received" are this client's clock when the event arrived; the completion line shows the server's time.
received 10:06:02  commitment            plan pln_f645…cawy, approval apr_k2v…, observation obs_r4d…, controller ctl_b…, generation 3
received 10:06:03  attempt               attempt 1, route 10.5.0.5:50000, transport deadline 2026-11-01T10:07:03Z, controller ctl_b…, generation 3
received 10:06:04  response              attempt 1, class accepted
received 10:06:40  classification        outcome completed, observation obs_x7m…, controller ctl_b…, generation 3
received 10:06:40  operation-state       from verifying, to completed
Completed at 2026-11-01 10:06:40 CET (server): applied rel_h7rt…2bd, confirmed by observation obs_x7m….
```

Each event line names the event's type and what its data holds. An event of a type this client
does not know prints its data as JSON. Text that the server chose is escaped as [client-contracts.md §6 item 8](client-contracts.md#6-tls-trust)
requires. An event carries no time on the stream, so its line shows when this client received it, marked
`received`, whether the stream or the JSON event pages delivered it. After a terminal state the
watch reads the event that records the end from the JSON event pages once more, and the completion
line shows that event's server time. For an apply-config operation that is the last `operation-state`
event that moves it to the terminal state, for an adopt operation its `adoption` event, and for a
publish or ingest operation the last event named after the state (`succeeded` or `failed`). An event
recorded after the end, such as the delayed response of an attempt a takeover left
behind, does not move the time. If no such event is found, or if the installation was restored
meanwhile and the event is of another epoch than the operation read, the line says "The server's time
of this end was not read." instead.

Events stream as Server-Sent Events with `Last-Event-ID` `<epoch>:<number>`. A different epoch
yields a `reset` event and a replay from the start. The stream ends at a terminal state or at the
expiry of the token that opened it (`internal/api/operations.go:231-266`). `watch` reconnects with
the last event ID and a renewed token, and shows no event twice. On a `reset`, or on an event ID of
another epoch, it says why on standard error, prints
`(the events above no longer hold; they are shown again from the start)` and shows every event
again.

`unresolved` is not terminal (`internal/api/operations.go:144-151`), so the watch goes on past it.
`--timeout` (default `30m`) ends the watch with exit 5 and names the state. It counts from the start
of the command, so the opening of the client (a wait to renew the stored sign-in, or an interactive
sign-in) and the first read of the server and of the operation are inside it. A Ctrl-C during that
opening gets the grace and exit 130 like any other. An error of the opening itself is reported as
it is, with its own exit code, because no request was sent.
The watch checks the timeout between its reads, so it can pass by about 45 seconds:

```text
received 10:07:03  operation-state       from verifying, to unresolved, cause an attempt is not accounted for
Still unresolved after --timeout 30m0s.
Unresolved: completion and retry safety are unknown. An admin must account for attempt 1. No conflicting work on this machine proceeds until then.
Follow it again with: bronzewardctl --context 'lab' operation watch 'op_q8r…t2na'
```

A `failed`, `rejected` or `cancelled` operation ends the watch with exit 4. The outcome line names
the cause (for a publish or ingest operation, the problem that ended it: its title, its detail when present and its instance, each escaped; [client contracts §8.2](client-contracts.md#82-errors)) and the attempt count, and the next line names the next safe step. A cancelled operation
records no cause, so the line takes it from the event that records its end. Ctrl-C ends the watch with
exit 130 and stops only the watcher. The watch waits up to 3 seconds for the operation's state,
then says that the operation goes on, and names the state if it read one. If a line of the table or
event output cannot be written, a running watch stops reading and exits 6 with the write error and the
command that follows the operation; if an operation read gave nothing (the first read included, and the server read before it), the state is
unknown and the exit is the read's own (3 for an answer that cannot be read), with the write error beside it; after an end the write error, and the error of writing the
resource with `-o json` or `-o yaml`, is printed beside the outcome and the exit code of the outcome
stays (0 becomes 6). If the server refused a request of the watch, its exit 1 stays with the write error
beside it. A failure to keep the client's state after Ctrl-C is printed before the stop
lines, so the follow line stays last, and the exit is 130. `operation show` prints the same outcome lines without the server's time, and above them the sentence for its kind and state and who started it, and below them the next step where the outcome gives none ([client contracts A10](client-contracts.md#14-proposed-api-gap-issues-and-downstream-refinement)). For a cancelled operation
it reads the event that records the end once to take the cause, and keeps it only when the event is of the
installation epoch in which the operation was read (the answer's `Bronzeward-Epoch`, not the epoch the
operation was created in); otherwise the line says the machine timeline holds the entry that ended it.
With `-o json` or `-o yaml`, the event lines go to standard error and the operation resource to
standard output: the one read that the outcome line and the exit code come from, as the server sent it.
This holds for the resource of a Ctrl-C too, when the watch read one: it is printed before the exit.
If the resource cannot be written after Ctrl-C, one note goes to standard error and the exit code stays 130.
If the lines of the watch could not be written before Ctrl-C, the stop lines and the follow line go to
standard error, last, and the exit code stays 130.
A stream that takes no write blocks only its own lines. If standard error is blocked and the stop lines go to standard output, the stop lines print and the exit is 130 after the grace. If the stream of the stop lines is the blocked one, the stop lines wait on it. That includes standard error with `-o json` or `-o yaml`, where the lines and the notices share one stream. A second Ctrl-C ends the command at once.
Every other read command takes a Ctrl-C too, for the read it makes: it ends a request in flight and a wait before a retry, prints `Stopped at your request while reading GET /api/v1/<path>.` and exits 130. `machine timeline --follow` keeps its own stop line, `Stopped following the timeline of machine <id> at your request.` A second Ctrl-C ends the client at once. After the first Ctrl-C the command sends no more reads, and it exits 130 with that stop line even when a lookup beside its result had dropped the error. An error that the command also returns prints before the stop line, and an unknown outcome keeps exit 3 with its text. A write in flight does not take the Ctrl-C, and a write not yet started is not sent ([client contracts §8.2](client-contracts.md#82-errors)).
A closed standard output ends the program by SIGPIPE, which Go raises for a write to a closed pipe on
standard output. This holds for every command, in table and in `-o json` mode, and it gives no note and
no exit code. Any other failed write to standard output exits 6.
If a server that is out of reach cuts the stream, the watch reads the operation again after 1 s,
doubling to 30 s, for as long as the watch runs, so a restart of 60 s does not end it ([client
contracts §8.6](client-contracts.md#86-event-resumption) item 2). Each repeat prints one notice line.
The timeout then ends the watch with exit 5 and Ctrl-C with exit 130, as at any other time, both
within a quarter of a second of a wait, and the stop lines name the operation as the last read showed
it. A terminal read, the first one included, is not that last read once a later answer or event
showed another epoch, which means the installation was restored after the read. A later answer of
the read's own epoch does not undo that. The watch then ends with no read that settled the state,
and the exit is 3, as below.
If a read of the watch gave nothing, the watch ends with no operation read. The state is unknown and
the exit is 3: the message names `operation show` as the command that reads it. This holds for the
server read and the first operation read after their five tries. It holds for the read that follows
a cut stream only for a failure that a repeat does not cure: an answer that is not a readable
operation, a redirect, or a 4xx answer that is cut off or is no problem document. That read repeats
after a failed connection, after a cut-off 2xx or 5xx answer and after a 5xx answer that is no problem
document. Only a problem document the server named keeps exit 1.

The machine timeline shows what happened to the plans of one machine, including the ones that
never ran:

```text
$ bronzewardctl machine timeline mch_b3c…aa2q --follow
REVISION  AT                       KIND                  ENTRY
41        2026-11-01 10:05:12 CET  plan                  plan pln_f645…cawy, operation apply-config, release rel_h7rt…2bd, by ops-ben (publisher)
42        2026-11-01 10:05:30 CET  approval              approval apr_k2v…, plan pln_f645…cawy, by ops-mia (warden), no self-approval reason
43        2026-11-01 10:05:31 CET  refusal               plan pln_f645…cawy, comparison 2, cause the machine's Desired release changed
44        2026-11-01 10:06:02 CET  plan-cancellation     plan pln_f645…cawy, by ops-ben (publisher), reason Desired moved
^C
Stopped following the timeline of machine mch_b3c…aa2q at your request.
```

Each line names the entry's kind and what its record holds. A plan entry names the plan, its
operation, its release and its creator. An approval entry names the approver and the recorded
self-approval reasons. A principal is shown as `GET /principals` names it (G15): its display
name, or its subject and issuer, or a service's name; its identity ID whole when the read does not
name it. A refusal names the plan, the comparison that failed and its cause
(`internal/api/commit.go:209-226`). A cancellation and a revocation name their reason. An entry of
an operation names the operation first, then what its event line in `operation watch` shows. An
entry of another kind prints its record as JSON.

Without `--follow`, `machine timeline` reads one page, oldest first, as every list does. With
`--follow`, it shows the newest page, then reads forward from the page's `tail` every 5 s and
shows each new entry as the server records it ([client contracts §8.6](client-contracts.md#86-event-resumption)
item 6). If the server refuses the cursor, because the installation was restored or entered
recovery mode, it says so on standard error, prints
`(the entries above may no longer hold; the newest are shown again)` and starts again from the
newest page. Ctrl-C ends it with exit 130. With `-o json`, each entry prints unchanged on its own
line, and with `-o yaml` each entry is its own document. `--follow` needs API revision 3, the
first that serves `order` and `tail`: on an older server it sends no request and says which
revision the server serves. The plain read sends neither and works on revision 2, like the rest of
the client.

### 5.8 Drift: freeze, then adopt or revert

This scenario happens before the publications of §5.3 and §5.5, while every covered machine's
`Desired` is still `rel_fgqv…j6m` ([§5.2](#52-inventory)).

```text
$ bronzewardctl drift show mch_w4ze…n3fa
Drift opened by observation obs_k3d… at 2026-11-01 09:41:07 UTC, last seen in observation obs_m1q… at 2026-11-01 09:46:12 UTC. Late landing: no.
A configuration read differed from what Bronzeward last verified: Applied rel_fgqv…j6m.
Bronzeward cannot show what changed until it is imported for adoption.          # G7
Choose: freeze while you decide; adopt it into a release; or revert to Desired (rel_fgqv…j6m).
$ bronzewardctl machine freeze mch_w4ze…n3fa --reason "incident 4711"
Frozen. No new commitment or attempt for this machine until a warden unfreezes it.
An attempt already recorded is not stopped, and an adoption can still be recorded.
Recorded by ops-mia (author): machine mch_w4ze…n3fa, timeline revision 41, act act_p2d….
```

The API serves no drift opening time, so `drift show` gives the time of the observation that opened
the record and of the one that last saw it, read from the machine's observations. When an
observation is not among those read, it gives the observation and says its time was not read.
With no open drift it says so and why: only a configuration read that differs from `Applied`
opens a drift record, so a read that matches it, or one that could not be read, opens none.
An unfreeze that recovery mode refuses says why and what to do next. A scope that is still
pre-restore unaccounted holds it until an admin accounts for the scope, and
`recovery status` names the scope's next step. A freeze is never refused for a scope. A server
started for recovery has no scope in its refusal, and the text covers the two cases it cannot
tell apart. Before the recovery entry, it refuses every request but the entry, a freeze included.
After the entry, it still refuses unfreeze. The text says to record the entry first. A normal
restart is allowed only after the entry has committed, and a restart without the flag then serves
the unfreeze while recovery mode continues.

Drift compares the observed digest with `Applied`; an observation equal to `Desired` or to an
older release is still drift
([execution and recovery §6.1](execution-recovery.md#61-detection)). Detection neither freezes
nor applies anything. A freeze makes approved plans fail at commitment and refuses attempt
transactions, does not stop an attempt already recorded, survives drift resolution, and only a
`warden` lifts it ([execution and recovery §6.2](execution-recovery.md#62-freeze)).

Adopt, as a composite command over existing routes:

```text
$ bronzewardctl drift adopt mch_w4ze…n3fa --draft drf_9pq…a1ka --review   # role: warden, human
Step 1/3  import (drift-adoption) ing_4hw…, paused for review -> review and mark, then continue
...
Step 2/3  publish: needs a publisher.   bronzewardctl --context 'lab' publish drf_9pq…a1ka
Step 3/3  plan an adoption: needs a publisher, then a warden.
          bronzewardctl --context 'lab' plan create --release <release> --machine mch_w4ze…n3fa --operation adopt
```

The adopt plan binds the open drift record; approval leads the controller to record the
adoption without sending anything, even while frozen
([execution and recovery §6.3](execution-recovery.md#63-adopt)). An adopted base that now holds
a value as a reference refuses a fragment that overrides it, so the author must stop selecting
such fragments (`docs/operator/walkthrough.md:303-306`). The composite command reads the caller's
identity once, before any write (`cmd/bronzewardctl/drift.go:417-418`). A `warden`, whose roles
include `publisher`, may run all three steps, so only step 1's role is tested: for a caller that is not
a person holding `warden` it prints every step as a command and does not fail
(`cmd/bronzewardctl/drift.go:445-446`, `cmd/bronzewardctl/drift.go:547`). The approval it never runs.

**Structured output of a composite.** With `-o json` or `-o yaml`, `drift adopt` prints one
object, once, after its last step has settled. The text output above does not change. The object
has three members: `machine`, `draft` and `steps`, which always holds the three steps in order.

```json
{"machine": "mch_w4ze…n3fa", "draft": "drf_9pq…a1ka", "steps": [
  {"step": 1, "name": "import", "role": "warden", "state": "done", "answer": {"ingestion": "ing_4hw…", "operation": "op_…"}},
  {"step": 2, "name": "publish", "role": "publisher", "state": "done", "answer": {"id": "op_…", "state": "queued"}, "release": "rel_fgqv…j6m"},
  {"step": 3, "name": "plan", "role": "publisher", "state": "failed", "command": "bronzewardctl --context 'lab' plan create …", "error": "…"}]}
```

The answers are shortened here. A `failed` step has no `answer` when the server refused the write.

Each step has `step` (1 to 3), `name` (`import`, `publish` or `plan`), the `role` it needs
(`warden`, `publisher`, `publisher`) and a `state`:

- `done`: the server answered the write, and the step's own wait ended well. The import is
  released into the draft, the publication succeeded, the plan exists.
- `paused`: step 1 only. The import is paused for review, so the draft has not changed. The later
  steps are `not-run`.
- `not-run`: the command sent nothing for this step, because an earlier step did not finish or
  the signed-in identity is not a person holding `warden` (step 1 takes a human only).
- `failed`: the write was refused, by the server or by the client before it sent anything (a
  missing kept ETag, a changed epoch), or the step's operation ended `failed`, `rejected` or
  `cancelled`. The step did nothing that stands. The exit and the `command` are those the text
  output gives for that step. One case differs: step 1 is `failed` when its run recorded
  `resume-failed` (its staged input could not be decrypted, which a repeated step 1 can meet). The
  claim then stays held and the operation still runs. In this case only, the exit is 1 and the
  `command` is `import status`; the author then runs `import takeover` once the lease lapsed, or
  `import abandon`, both with the `warden` role. Every other `failed` step keeps the exit and the
  `command` of the text output: a publication whose operation ended `failed` exits 4.
- `unknown`: the write was accepted or may have been, and the outcome is not known. This is exit
  3, a Ctrl-C that cut the step's wait short, or a read of the step's operation that the server
  refused or that gave no answer (exit 1 or 3, as in the text output). For an ambiguous write the
  key and the repeat flags stay in the block on standard error
  ([client contracts §8.4](client-contracts.md#84-idempotency-and-ambiguous-responses) item 4).
  After an accepted write, standard error names the command that reads the operation.
- Step 1 after a failed save: when the client cannot save its context after the import ended, it reads
  the import again, and the state of that read gives the state of step 1. `released` is `done` and
  `paused` is `paused`. `held` and `resumed` are `unknown`, and `abandoned` (by expiry, for example)
  is `failed`. The `command` of these three is `import status`. The exit stays the one of the text
  output.

Further members of a step: `answer` is the server's answer to the step's write, as served: the
ingestion that was accepted, the operation, the plan. It is there exactly when the server
answered that write with success and a body that is JSON, so it can be there for `paused`,
`unknown` and a `failed` operation, and it is never there for a refused write. A successful
answer that is not JSON, an empty one included, cannot be nested in the object: `answer` is
absent, the state stays that of the step, and `error` says that the answer cannot be read. `release` is on a `done` publish step and
names the release the publication made. A publication that succeeded without a readable
release is `done` without `release`, the plan step is `not-run`, and the exit is 1 as in the
text output. `command` is on every step that is not `done`: the
command the table output names for it, with `<release>` where the release is not yet known. For
`paused` it is the `import mark` command, as in the table output. The author then runs `import
continue` to continue the import and release it into the draft. Both commands need the `warden`
role, the `role` of step 1. The later steps then run by their own commands, which the `command`
member of each names. `error` is on `failed` and `unknown`, and on any step whose answer or result cannot be read: the
line the command prints on standard error for that step, escaped as every such line is.

The object is printed on every end after the identity read, on failure, on an unknown outcome and
after a Ctrl-C, because a publication cannot be undone and the script must be able to see how far
the run went. When the identity read itself fails, or the arguments are refused (exit 2), no step
was run and nothing is printed. A caller who is not a warden, or not a person, gets the object with three
`not-run` steps and their commands, where the stream printed nothing and exited 0.

The exit codes do not change. The exit code is that of the step that stopped the command: 0 when
every step is `done` and the client fails after none of them, or the command stopped by design at a
`paused` import, a missing role or an identity that is not a person; 1,
3, 4 or 130 as for the same step in the text output. Exit 6, for an object that cannot be written,
follows the precedence rule of the exit codes above: it takes the place of 0, and a more specific
code of the step stays. The error is printed beside it on standard error, as in the text output.
The step states say what the server did. A failure of the client after the last step, such as
keeping its state or reading the draft again after an import, changes no state, and it keeps its
exit code and its error on standard error, so every step can be `done` with a nonzero exit.

`-o json` escapes DEL, C1 and bidirectional control characters in the whole object, the nested
answers and the `command` and `error` text included, as one encoding of the whole
([client contracts §6](client-contracts.md#6-tls-trust) item 8). `-o yaml` prints the same object
as one YAML document, with no `---`, those characters escaped too.

**Rejected: a stream of documents.** The alternative prints each step's answer as it arrives,
with `---` between YAML documents and one JSON value per line, as `timeline --follow` does. It
keeps each answer as the plain API resource, needs no carve-out in the rule on `-o json`, and
prints the finished steps even if the process is killed. It was rejected for this command because
the script's question after a composite is how far the run got. A stream answers it only by the
shape and the number of the documents, and prints nothing for a step that was not run. For a
publication, which cannot be undone, that guess is the wrong place to leave a script. The object
costs two things, both accepted. A process ended by a signal that cannot be caught prints
nothing, where a stream would have shown the finished steps. The operator then reads the server's
records, as after any killed command. And the object is not an API resource, which the carve-out
in the rule on `-o json` says. `timeline --follow` keeps its stream, because its entries are an
open-ended series of reads and not the steps of one command.

Revert:

```text
$ bronzewardctl drift revert mch_w4ze…n3fa                     # role: publisher
Plan pln_c9x… proposed: apply-config of Desired rel_fgqv…j6m.
Revert of drift record 7 to Desired rel_fgqv…j6m. The plan expects the drifted digest before
  dispatch: if the machine drifts again first, it fails and must be made again.
Approving it approves an unseen overwrite: it replaces the drifted configuration, which no
  reviewer has seen.
The machine is frozen: the plan cannot commit until a warden approves it, starts its apply and,
  separately, unfreezes the machine: bronzewardctl --context 'lab' machine unfreeze mch_w4ze…n3fa --reason <text>
```

The plan names the drift record by its number, not by an opening time: the API serves none
(`api/openapi.yaml` `OpenDriftBody`).

The command reads the machine's Desired release before it sends. That read and the plan write
share one client, so the write refuses a first send if the server's epoch moved between them.
The command takes no repeat flag, because it reads the Desired release again on every run and
that release can change. After an unknown outcome, the command prints the `plan create` command
with the release it used. Repeat the write with that command and its flags.

A machine with no Applied configuration has no drift to revert. The command sends nothing and
prints the `plan create` command for an adopt plan.

A revert is an `apply-config` plan of the machine's `Desired` while drift is open, approved with
`unseenOverwrite: true`; a freeze must be lifted by a `warden` before it can commit
([execution and recovery §6.4](execution-recovery.md#64-revert); `docs/operator/walkthrough.md:340-353`).
It binds the drifted digest, so if the machine drifts again first the plan fails and must be
made again.

### 5.9 Recovery after a restore

```text
$ bronzewardctl status
Recovery mode: on since 10:42 (epoch ep_r2l…). Scopes: 1 pre-restore-unaccounted, 1 unresolved, 2 ready.
Server: started for recovery (GET /server; G14). Plan creation, approval and unfreeze are refused. Imports
  complete here; publications are accepted but complete only after a normal restart (no
  publish worker runs). Recovery mode stays on after that restart.
Drafts can be edited. No scope can commit, attempt or adopt until it is released; the
  pre-restore-unaccounted scope also refuses planning and approval.
$ bronzewardctl recovery status
MACHINE         SCOPE STATE              NEXT
mch_k2p…7xqa    pre-restore-unaccounted  account the scope (recovery scope-account)
mch_tqhc…35uq   ready                    release (admin)
mch_w4ze…n3fa   ready                    release (admin)
mch_b3c…aa2q    unresolved               restored op_q8r…t2na holds it: classified after the
                                         normal restart, then re-mark
$ bronzewardctl recovery scope-account mch_k2p…7xqa --start obs_a… --end obs_b…
Shows: restore stopped at 10:31. Start must be the first successful read after the latest of
that stop plus the maximum transport deadline and any restored unaccounted attempt's deadline;
end must be a recovery observation begun at least the settle floor after the latest of that
point and the start. Settle floor 30s and maximum transport deadline 2m, as `GET /server`
serves them (G17).
Resource version read at both ends, unchanged between them.
This records your judgment that no request sent before the restore, from any attempt the
restored journal shows or one it lost, can still land on this machine. It may already have
landed; nothing here shows whether it did. The settle floor is a minimum wait, not a proven
bound: a request landing after this can overwrite work admitted once the scope is released,
and would be seen only as drift at a later observation.
Explanation (required if the resource version moved): <empty>
Record accounting for machine worker-1 (cluster prod)? [y/N]: y
Recorded. Scope mch_k2p…7xqa is now blocked until it is marked.
```

**Decision: the two accountings are confirmed by one press in the console and one `y` in the command,
and no machine ID is typed.** The owner chose it on 2026-11-22 (typed 12:10 CET, answering the question of what the accounting
form asks for, option "a confirmation and one press"), after he removed the typed plan ID from
approval the same day. The console form shows the machine by name with its cluster, both
observations, the judgment and the residual-risk text, and one press of "Record accounting" records
it. The command has no button, so its form of the same answer is the project lead's reading of it,
not the owner's own words, and the owner may reverse it: it prints the same window, then asks `Record accounting for machine <name> (cluster
<cluster>)? [y/N]`. Only `y` or `yes` in any case sends; Enter, no answer, end of input and anything
else stop with nothing sent and exit 2. There is no `--yes`, and `--no-input` still refuses, because the
question needs an answer. A machine with no name, or one that could not be read, is named by its
identifier. No role is named: machine reads serve a role since API revision 14, and this question does not use it. Everything the client checks before
sending stays.

*Why.* The typed machine ID was a guard against recording the judgment by habit. What guards that is
the evidence on the screen at the moment of the press: the machine's name, the two readings, and the
judgment and residual-risk text. A typed identifier proves a person copied an identifier, not that
they read the page, and the ID is the one thing in the form a person does not recognise (the owner's
standing direction of 2026-11-21: names, not identifiers).

*Alternatives, rejected.* A typed machine ID: it is what this section had; the owner removed it.
A typed machine name: a name is easier to type than an ID and proves no more. For the command, a bare
"press Enter to record": a held key would record a judgment of risk; and a `--yes` flag: a script
would record the judgment unseen.

*The rule, for every decision.* The owner decided the same kind of question the same way three times on
2026-11-22: the typed plan ID at approval went (typed 07:49 to 08:01 CET), the two accountings are confirmed by
one press (12:10 CET, above), and the revocation is "a confirmation and one press" (his answer "B", typed
21:28 CET, to what the revocation form asks for). He then typed at 21:29 CET, as the project lead relayed the words: "you keep asking the same kind of
question, make the UX consistent". So one rule holds for every decision a person confirms: **it is confirmed by
reading what it records and one press in the console, or one `y` in the command. Nothing is typed back as a
confirmation.** A value a person types because it is the input (the identity to revoke, a reason, an address)
stays; only a second, typed copy of it goes.

*Revocation.* The console form shows the act's limits (it is permanent, and what it does not do) and one line
naming the target exactly as entered: the identity, or the subject together with its issuer. A target is confirmed
only when every character of the identity, the issuer and the subject is printable ASCII (U+0020 to U+007E) and
neither edge is a space; anything else keeps the press off with one reason that names the field ("The subject holds
a character that cannot be confirmed here. Only plain letters, digits and signs are accepted, with no space at the
start or end."). This is an allow list and not a list of what to refuse: Unicode has no closed list of characters that
draw as nothing or as another character (a combining joiner, a Hangul filler, a variation selector, a braille blank,
a Cyrillic letter for a Latin one), and a revocation is permanent, so no such character can reach a confirmation by
construction. A space at an edge is refused too, never trimmed: the line cannot show it and the server acts on a value
as typed (a padded subject records a new human and revokes that one, leaving the real one active), so the value sent
is always the value shown. No valid target falls outside the rule: an OpenID Connect subject is ASCII by definition
(OIDC Core, ID Token; recalled, not read), the identity is the server's own `idn_` identifier and the issuer must be
the configured one. The command refuses the same values before its question, with exit 2 and the same reason, so for
every value it asks about, the printed text is the value a `y` sends in shell quoting, so two different values never
print alike (a single quote prints as `'\''`). The
command prints the same limits, then asks `Revoke <the identity, or the subject of the issuer> in <context>? A
revocation is permanent [y/N]`; only `y` or `yes` sends, and `--no-input` refuses, with no `--yes`. The reasons of
the accounting decision above hold unchanged: a typed copy proves a person copied a value, and the evidence on the
screen at the press is what guards the act. Not covered: two ASCII characters that look alike (`l` and `1`, `O` and
`0`) read alike to a person, and the server still accepts any non-empty subject from another client.

*Recovery entry.* The word `enter` typed at recovery entry goes too, and this is the project lead's reading of the
rule, not a separate answer from the owner, so the owner can reverse it. The console form lists what entering does
and sends on one press; `recovery enter` prints the same list and asks `Enter recovery in <context>? [y/N]`.

*Not changed here.* The approval's own confirmation (§5.6) is decided with the apply page.

Client rules for the two accountings, where the answer or the read lacks what this section asks for:

- The answer carries neither `facts.settleFloor` nor `facts.anchor`. The client reads the timeline entry at the answered revision, newest first, and prints both. Without API revision 3 it names the timeline instead.
- The refusal of a start that is not the first read names no observation and no anchor. The client points at `machine observations`.
- The window shows purpose, start time, recorded time and resource version for both observations at the question. The observation table keeps its columns.
- `recovery account` takes an operation and an attempt. The client reads the machine from the operation's subject and names that machine in the question. It reads the machine and its cluster before the epoch check, so both sit inside the epoch window; a read that fails names the identifier and never stops the accounting.
- The client refuses before sending, with exit 2, an end that is not a `recovery` observation, an observation without a resource version and a moved version without an explanation.

Client rules for the four acts that follow (`recovery takeover`, `resolve`, `mark` and `release`),
where the contract names no step:

- The operation body carries no owner generation. The takeover sends the highest `generation` among
  the operation's events and attempts, and 1 when they show none. The server refuses a generation that
  is not current, so a wrong read sends nothing harmful. That refusal carries no new generation, so the
  client points at `operation show`. The outcome-unknown block of a takeover names the generation it
  sent. A repeat gives it with `--generation` and sends it again, because a takeover that committed
  shows its own transition at a higher generation, and a new read then breaks the identical request.
  A repeat reads no operation.
- None of the four asks for a typed answer. The contract names none, and the reason or the facts are
  the record.
- A mark shows each `missing` item with its meaning: `observation`, `identity`, `access` and
  `artifact`.
- A release of a scope that is not `ready`, or whose Desired release moved after the mark, is refused
  with code `conflict`. The shared text has no case for it, so the client adds the next step per
  command. A release says it is not an approval.
- On the console, mark and release are controls of the scope's own row, one machine per press, with
  no control for all scopes and no typed answer. Mark is on a scope in `blocked`, `unresolved` or
  `ready`, and release on a `ready` one. The row keeps the answer when the next read moves the scope,
  and a refusal shows the server's reason with the next step of the scope's state, which the refusal
  names, as the console's own next-step column words it.
- On the console, take over and resolve are controls of the operation's own recovery page,
  `/recovery/operations/<operation>`, which the operation's page links to while it is `unresolved`.
  Each takes a reason and one press, no typed identifier. Resolve is off with its reason where an
  attempt is recorded, and take over where the server would refuse it (an operation that is not an apply-config, or is in
  a state other than committed, sending, verifying or unresolved), and while the operation's events, which carry the
  owner generation, are still being read; a read that failed leaves it on, with a note that the generation comes from the
  attempts alone. A refusal shows the server's reason in place.
- A resolution says it records no remote outcome. The client refuses it before sending when the
  operation is not `unresolved` or has an attempt. A repeat skips these checks. A resolution that
  committed leaves the operation `cancelled`, so the checks would stop the repeat before the key
  reaches the server. The repeat sends the unchanged body, and the server replays or refuses it.

Scope accounting is step 1's decision: it accounts every unaccounted attempt on the machine at
once, and is refused on a scope that is not pre-restore unaccounted. The scope then becomes
`unresolved` if a restored operation still holds it, and otherwise `blocked` until it is marked
(`internal/api/recovery_accountings.go:143-226`;
[execution and recovery §7.3](execution-recovery.md#73-procedure), step 1). An `unresolved`
scope is not accounted again. A restored operation with no attempt is ended `cancelled` by the
recovery start itself, sending nothing, once the scope is accounted; one with an attempt, as
here, waits for the normal restart's executor to classify it. The scope is then re-marked
(`internal/api/recovery_reads.go:78-108`;
[§7.3](execution-recovery.md#73-procedure) step 5,
[§7.4](execution-recovery.md#74-scope-states-in-recovery)). An `admin` resolution is
the manual path for an operation with no attempt only. Both accountings, this
one and the per-attempt accounting of a lost response outside a restore (`recovery account`,
[§5.7](#57-operation-tracking)), are operator judgments with the same named settle refusals: a
start that is not the first read after the deadline, an end that is not a recovery observation,
a resource version not read at both ends, an end before the settle floor, or a moved resource
version without an explanation (`internal/api/settle.go:111-154`). The settle-floor refusal
states the floor and the point it counts from (`internal/api/settle.go:148-150`). Since
[#278](https://github.com/ginsys/bronzeward/issues/278), `GET /server` serves the floor and the
maximum transport deadline as values before any decision, on a recovery start once its entry has
committed, so the client shows both before the first one (G17). After a successful accounting its timeline entries carry `facts.settleFloor` and `facts.anchor`
(`internal/api/settle.go:160-161`, `internal/api/recovery_accountings.go:209-211`,
`internal/api/recovery_accountings.go:230-231`). **Decided in the console:** the end-observation choice lists every observation of the machine and
turns off, with its reason, one whose purpose is not `recovery`, one that is the start, and one that
began before the start was recorded; an observation without a `resourceVersion` is shown unusable at
either end (`internal/api/observations.go:23`, `internal/api/observations.go:37`). The per-attempt
accounting also refuses an attempt already accounted and an executor not stopped or taken over
(`internal/api/settle.go:50-67`;
[execution and recovery §5.2](execution-recovery.md#52-accounting-a-lost-response)). The
decision records a judgment, not evidence that the request can no longer land, and the residual
late-landing risk stays explicit there. Marking, releasing a scope and exiting are separate
acts, and a scope release is not an approval
([execution and recovery §7.3](execution-recovery.md#73-procedure)). **Proposed:** no client
offers a generic "retry" or "mark successful" button, and none infers safety from a matching
digest.

Recovery mode is enforced per scope, not installation-wide
([execution and recovery §7.5](execution-recovery.md#75-what-recovery-mode-allows),
`docs/spec/execution-recovery.md:1472-1490`): acts that only remove authority (revocations, plan
cancellation, freeze) and the recovery acts are always allowed to their roles; drafts,
ingestion and compilation are allowed everywhere, and so is publication, except that a
publication changing the assignment of a machine whose scope is not released in the current
epoch fails `recovery-mode-active`, or `scope-busy` first when an operation holds that scope
(`internal/api/publish.go:470-475`;
[persistence and API §12.2](persistence-api.md#122-entry)); plan creation, approval, unfreeze
and adoption are refused on a scope still pre-restore unaccounted; commitment, attempts and
adoption records are refused on every scope not released in the current epoch; a released scope
works as outside recovery mode. A scope `blocked` by a lost key version leaves that state through
a newly published release, so drafting, importing and publishing must stay reachable
([§7.4](execution-recovery.md#74-scope-states-in-recovery)); that publication must leave the
unreleased scope's assignment unchanged, or it fails as above. Separately, the process started
for recovery serves only liveness and the entry act before entry; after entry it serves the
recovery routes, the authority-removing acts and the installation-wide acts, but refuses plan
creation, approval and unfreezing. It runs no publish worker, adopter, drift detector or
executor, so a publication it accepts completes only after the normal restart, while an import
runs at once on this process (`internal/api/api.go:190-198`, `internal/api/runner.go:28-37`). The operator may restart it normally once entry has
committed, and recovery mode continues
(`internal/api/routes.go:18`, `internal/api/routes.go:120-127`;
`docs/spec/execution-recovery.md:1286-1298`, `docs/spec/execution-recovery.md:1337-1342`). Entry is available only on a server started for
recovery (`cmd/bronzeward/main.go:132-134`). Both clients show which restriction
applies to an action, the scope's or the process's, and say so when entry is
refused. The CLI names the scope or the process in a refusal (`internal/client/problem.go:88-95`) and
says that a server started normally takes no entry (`internal/client/write.go:383`). The web client
does the same for a scope (`web/src/states.tsx:123-129`) and for the process
(`web/src/recovery.tsx:28-43`, `web/src/recovery.tsx:64`), and says that a server started normally
takes no entry (`web/src/recovery.tsx:111`, `web/src/recovery.tsx:133`).

### 5.10 Standing approval rules

The command and the console pages are built
([#1318](https://github.com/ginsys/bronzeward/issues/1318)). A standing approval rule approves a
fitting plan as the plan is made, with no person looking at it. What a rule holds, which plans it fits,
how it ends and what its routes refuse are
[persistence and API §10.3.3](persistence-api.md#1033-standing-approval-rules); this section says
how a warden writes, lists, reads and revokes one. The console pages are drawn in
[W12](operator-experience-wireframes.md#w12-standing-approval-rules).

Built, the command: `rule list`, `show` and
`revoke`, `cmd/bronzewardctl/rules.go:403`, `cmd/bronzewardctl/rules.go:469` and
`cmd/bronzewardctl/rules.go:513`; `rule create`, `cmd/bronzewardctl/rule_create.go:179`; what a release
composes, `cmd/bronzewardctl/rule_create.go:438`; the confirmation,
`cmd/bronzewardctl/rule_create.go:632`; the refusals, `cmd/bronzewardctl/rules.go:51`.

Built, the console: the paths, `web/src/rule-paths.ts:23` and `web/src/resources.tsx:749`; a cluster
page's link, `web/src/machines.tsx:293`; the word "rule" of "approved by rule …", `web/src/list.tsx:252`;
the rule list, `web/src/rules.tsx:121`; a rule's page, `web/src/rules.tsx:256`; how a rule ended,
`web/src/rules.tsx:69`; **Revoke rule** and its refusals, `web/src/rules.tsx:209`; **Write a rule**,
`web/src/rules.tsx:90`; the form, its choices, when the press is off and what it sends,
`web/src/rule-new.tsx:92`; what a release composes, `web/src/rule-compose.ts:30`; the releases offered,
`web/src/rule-compose.ts:137`; the confirmation, `web/src/rule-compose.ts:151`. Each client's
minimum API revision, 44, covers the rule routes (revision 23), so neither the pages nor the command
has a gate or note of its own, except that a window on a rule needs revision 46: the command and the form refuse it
below that, before anything is sent. Every state but Active, one the console does not know included, has a badge drawn apart
from Active's (`web/src/rules.tsx:86`).

#### Where a person meets rules

- A cluster's page links **Standing approval rules**, which opens that cluster's list
  (`/clusters/{id}/rules`). The form is `/clusters/{id}/rules/new` and a rule's page `/rules/{id}`.
- A plan page or machine entry that says "approved by rule …, written by …"
  ([client contracts §3.2](client-contracts.md#32-writes)) links the rule named there to its page.
- `bronzewardctl rule list`, `show`, `create` and `revoke` do the same four acts.
- A plan a windowed rule approved has no start for a person to give: its `applyStart` is null and its `applyWindow` is
  the occurrence of the rule's window open now, or the next to open. The plan page and `bronzewardctl plan show` say
  where the plan stands against it. Before the window opens, they say that nobody starts a plan a rule approved, and
  that another route is to revoke its approval or the rule and then make a plan no rule approves (the apply page and
  `bronzewardctl apply` make one), then approve it and start it. While it is open they say the
  window bounds the commitment, not the send, and that a busy controller can miss an occurrence, so that the plan waits for the next. When no window opens before the plan or the rule expires (`closed`) they
  say it is not committed and will not be. The position's `awaiting-window` and `window-closed` steps read the same for
  a rule plan and a started one, as the position names no approver, so their text is true of both.

Not taken: a top-level **Rules** entry in the navigation. A rule belongs to one cluster.

Clusters, machines, people and approved content are shown by name: a cluster's name, a machine's
hostname (its Talos endpoint where it has no name), a person's name from `GET /principals`, and a
profile or fragment revision by its name and when it was saved, as the draft page names one
([§5.4](#54-editing-fragments-profiles-and-assignments)). The console never asks a person to type an
identifier; an identifier is secondary detail. A rule has no name, so the command takes its identifier,
as [§4](#4-command-tree) does for every resource but a machine, and `rule list` prints it.

#### Roles

Any role reads rules. Writing and revoking one take `warden` and a person. The console shows
**Write a rule** and **Revoke rule** to a person without `warden` disabled, with "needs warden".
The command says before it sends anything that an automation token cannot write or revoke a rule. The
server's refusal stays authoritative.

#### Writing a rule

The form and the command take the same choices, in this order. Nothing is chosen at first except the
release and the expiry.

1. **Cluster**: the one whose page the form was opened from; `--cluster`.
2. **Plan kind**: "Adopt a machine" (`adopt`) or "Apply without a reboot" (`apply-config`).
3. **Machines**: **Every worker**, or a ticked list of the cluster's machines whose role reads
   `worker`, by hostname. The page says that this role is that of the machine's newest import, that
   the server judges the role from the release when a plan is made, and that no rule fits a control
   plane machine's plan. The command takes `--all-workers`, or `--machine` and refuses a machine that
   does not read `worker`, with the role it reads, before it sends anything.
4. **Release**: the source of the content offered, not part of the rule. The cluster's newest release,
   by publication time, is preselected (`GET /releases` has no cluster filter, so the client reads
   every page and keeps the cluster's); each is shown as when it was published, by whom and the title
   of the draft it came from. `--release` is optional and defaults to the newest, and the command
   names the release it used, and when it was published, before its question. Not taken for the
   command: requiring `--release`, which makes a person copy an identifier for the usual case.
5. **Content**: the profile and fragment revisions that release composes for the chosen machines
   (for **Every worker**, for each of its machines that reads `worker`), each with its own tick, its
   name, whether it is the cluster's own or shared, when it was saved and by whom, and the chosen
   machines that compose it. A profile's pinned fragment revisions are listed under it with their own
   ticks, because listing a profile does not list the fragments it pins. **Tick all that `<host>`
   composes**, offered for each chosen machine and for no other, and **Tick all listed** tick in one
   press. Under the list the page says for each chosen
   machine whether this release composes only ticked revisions for it, or which are not ticked, or
   that the release does not cover it. These lines judge this release's content only, not the other
   conditions of a fit, and never keep the press off: a rule is also written for later releases. The
   press is off with its reason while no revision or more than 256 are ticked. The console's press
   sends only revisions that are listed and ticked: a tick on a revision that another choice of
   machines or release takes off the list is not sent, since a rule approves only what the person can
   see when they press. Not taken: everything ticked at first, which approves content nobody chose.
6. **Expiry**: 1 to 30 days, 7 by default. The request sends a duration, and the server counts it from
   the time it records the rule, so before the write the end is shown as that duration with an
   estimated date, and after it as the `expiresAt` the answer gives. `--expires-in` takes a duration as
   `plan create` does, `168h` by default and at most `720h`. Not taken: 30 days as the default.
7. **Reason**: required.
8. **Confirmation**: one sentence group above one button, **Write rule**, or before one question, built
   from the choices:

   > This records a standing approval rule written by you. For 7 days from when it is recorded (until
   > about 7 Dec 2026 00:12 UTC), a plan to apply without a reboot made for worker-1 or worker-2 of
   > lab-a, by anyone who can make one, is approved as it is made, with no person looking at it, when its release composes at least one profile or fragment
   > revision for that machine, every one it composes is among the 3 chosen here, and it keeps the
   > machine's applied import. The controller then sends it when its gates allow. The imported
   > configuration and the hostname filled from the machine's name are not part of the list, and a release
   > that drops some of the chosen revisions, or reorders the machine's own fragments, still fits. No
   > rule approves a plan that already exists, a revert, a reboot, a control plane machine's plan, or the
   > plans of the apply page, "Adopt these machines" and `bronzewardctl apply`. The rule ends when it
   > expires, when a warden revokes it, or when the server sees that you no longer hold `warden` or
   > your access is revoked; after a recovery it approves nothing.

   For **Every worker** it says "any worker of lab-a, one added later included". For an adoption it
   says that an adoption plan is approved "when every profile and fragment revision its release composes
   for that machine is among those chosen here, a machine for which it composes none included", that the
   adoption changes nothing on the machine, and that no rule approves the adoption of a drifted machine;
   it says nothing of the applied import, nor that the controller sends the plan.

Nothing is typed back.

**How a client reads what a release composes.** No route serves it, so both clients read it as
`bronzewardctl apply` reads a machine's profiles. The release's assignment sources give each machine's
assignment revision, which names its profiles and its fragments by layer. Each name resolves to the
release's source of that kind and name (a source carries no name, so the client reads its revision for
it) that records a head revision (the cluster's own) or an adoption counter (an adopted shared entry), never to a shared fragment that is there only because a shared
profile pins it, and a fragment's name only to a revision in the layer the assignment selects it in,
as the server matches a rule (`internal/api/matching.go:39-50`). A profile revision lists the fragment
revisions it pins, and each revision read gives the name and when it was saved. Where one of these reads
fails, the client says which and offers no content for that machine; the page keeps the press off, and
the command asks nothing and sends nothing. Not taken: a new read that serves the composition, which
changes the API.

**The command.**

```text
bronzewardctl rule create --cluster <cluster> --operation adopt|apply-config (--all-workers | --machine <a,b>)
    (--composed-by <machine,...>|all | [--profile <name or prv_ ID>]... [--fragment <name or frv_ ID>]...)
    [--release <release>] [--expires-in <d>] [--window-from HH:MM --window-until HH:MM --window-zone <zone>] --reason <text>
```

**The window** (API revision 46, [ginsys/bronzeward#1528](https://github.com/ginsys/bronzeward/issues/1528)).
`--window-from`, `--window-until` and `--window-zone` are given together or not at all, and give an `apply-config`
rule a daily window: a time of day each, `HH:MM` from `00:00` to `23:59`, on the wall clock of a time zone named as the
server's database spells it (`Europe/Brussels`). An until before the from crosses midnight, and the two differ. The
command refuses, before any read or write, a window given in part, a time that is no time of day, equal times, a blank
zone and a window on an `adopt` rule; it does not judge the zone, which the server answers for. It refuses a server below
revision 46 before it sends anything. The confirmation then adds that the controller commits such a plan only inside
the window, that a plan made outside it waits for the next opening and is never sent when none opens before the plan or
the rule expires, that a send begun just before the end can finish after it, and that a window cannot be changed: the
rule is revoked and another written. The page offers the same on **Write a rule** as a tick, off at first, for an
apply rule only: two time inputs, and a time zone that starts as the browser's own and is chosen from the zones the
browser knows or typed. With no window the rule sends at once, as before. A repeat of an unknown outcome carries the
window as typed.

`--cluster` is a cluster's name or identifier, and a name that two clusters hold is refused with their
identifiers. `--composed-by` takes everything the release composes for those machines, profile pins included. It
names only machines the rule is for, those of `--machine` or, with `--all-workers`, any machine of the
release that reads `worker`; any other machine is refused before anything is sent, with a sentence
naming it ("worker-2 is not a machine this rule is for"). `all` means every machine the rule is for,
so with `--machine` it takes nothing composed only for other machines (a machine named `all` is given
by its ID).
`--profile` and `--fragment` take a name, the usual form, resolved to the revision the release
composes under it for the chosen machines. `--profile` does not add the profile's pins. A name that
stands for two revisions there is refused with both, when each was saved and its identifier. Either
flag also takes a revision's identifier, for exactly two uses: to choose between the two revisions of
such a name, and to repeat a write exactly. Where every revision is given by identifier, no release is
read, no machine's coverage is shown and `--release` is a usage error.

```text
$ bronzewardctl rule create --cluster lab-a --operation apply-config --machine worker-1,worker-2 \
    --composed-by worker-1,worker-2 --reason "NTP and labels, this week"     # ops-ben; role: warden
Content from release rel_h7rt…2bd, the newest of lab-a, published 2026-11-29 14:02 UTC by Ben Okafor:
  profile   worker-base  saved 2026-11-20 09:12 UTC  prv_3k8d…m2wa
  fragment  ntp          saved 2026-11-29 13:50 UTC  frv_9a4f…k7qe  pinned by worker-base
  fragment  labels       saved 2026-11-28 08:01 UTC  frv_c2nn…4xrb
worker-1: this release composes only listed revisions.
worker-2: this release composes only listed revisions.
This records a standing approval rule written by you. [the confirmation of step 8]
Answering y writes it. Write it? [y/N]: y
Written: rul_7pqa…m4te, ends 2026-12-07 00:12 UTC. Read it with: bronzewardctl --context 'lab' rule show rul_7pqa…m4te
```

The summary and the question go to standard error, and standard output holds the rule (`-o json` and
`yaml` print the resource). Only `y` or `yes` sends; Enter, `n` and the end of input send nothing,
there is no `--yes`, and `--no-input` refuses. The write carries an idempotency key and the expected
epoch ([client contracts §8](client-contracts.md#8-request-handling)). When its outcome is unknown, the
block names `rule list --cluster <cluster>` as the read, and its repeat gives the cluster, every revision
and machine by identifier and the expiry as sent, with no `--release` and no `--composed-by`, so that a
repeat resolves nothing: the command refuses a repeat that gives a name, reads no release and does not
judge a machine's role again. The console repeats the request it holds.

#### Listing and reading rules

The cluster's list reads every page of `GET /approval-rules` for the cluster, in the server's order,
and filters by state (all by default). Each row shows the state, the plan kind, the machines ("every
worker" or hostnames), the content by name, the author, when it expires, its window ("none", or from, until and zone) and how it ended. The page says
what a rule does, that the apply page and "Adopt these machines" never use one, and links back to the
cluster.

| State | Shown as | End shown |
| --- | --- | --- |
| `active` | Active | none |
| `expired` | Expired | when it expired |
| `revoked`, a revocation recorded | Revoked | who revoked it, when and why |
| `revoked`, `author-role-lost` | Revoked | "its author no longer holds warden", when |
| `revoked`, no end recorded | Revoked | "its author's access was revoked or is denied" |
| `earlier-epoch` | Earlier epoch | "ended by a recovery entry of an earlier version; write a new rule" |

The rule's page shows every field as a labelled value: state, cluster, plan kind, machines, expiry,
reason, author and role, when written, epoch, the window ("every day from 22:00 until 04:00 Europe/Brussels time (ending the next day)", or "none: the plans it approves are not held for a window"), the content as a table (kind, name, cluster's own or
shared, saved when and by whom) and the end. Where a read does not give a name, the page says the kind
of thing and what the rule records about it, with the failure said, and no identifier ([client
contracts](client-contracts.md#14-proposed-api-gap-issues-and-downstream-refinement) A7 to A10). It
never shows a record as raw text.

In recovery mode a rule approves nothing while it still reads Active
([persistence and API §10.6](persistence-api.md#106-stored-grants)), so both clients say "Approves
nothing until recovery mode ends.": the console on the list and on an active rule's page, the CLI
on `rule list` and on an active rule's `rule show`.

`bronzewardctl rule list [--cluster <cluster>] [--state active|expired|revoked|earlier-epoch]` prints
the same columns, one page unless `--all`, and the rule's identifier last; without `--cluster` it adds
the cluster's name. `rule show <rule>` prints the rule's page as labelled lines.

#### Revoking a rule

A rule's page offers **Revoke rule** while no end is recorded, whatever its state: a required reason,
the sentence "This records the rule's end, by you. The rule approves no further plan. A plan it
approved since the last recovery and not yet committed can no longer run. A committed operation is not
stopped, and a plan a person approved after a recovery is not affected.", and one press. With an end
recorded it shows the end and offers nothing.

`bronzewardctl rule revoke <rule> --reason <text>` shows the rule and the same sentence and asks
`Revoke it? [y/N]`, on the terms of `rule create`'s question. Not taken: sending at once, as
`approval revoke` does, since the command takes an identifier alone and the question shows what it
names. Given a rule that already has a recorded end, a first send shows it, says "This rule already has
an end. Nothing changed.", asks nothing and exits 1; a repeat is sent, since the attempt it repeats may
be what ended the rule. An unknown outcome names `rule show <rule>` as its read.

#### Refusals

| Answer | Said to the person |
| --- | --- |
| `403 forbidden` | needs `warden`, or a person (`humanOnly`) |
| `409 recovery-mode-active` on a write | "This server was started for recovery: no rule can be written until it is restarted normally." The console keeps **Write rule** off and **Revoke rule** on, since a revocation is served |
| `422 validation-failed` | "Not written", with the member or foreign identifier the answer names, and its name where the client knows it |
| `404 not-found` | no such cluster, or no such rule |
| `409 conflict` on a revocation | "This rule already has an end. Nothing changed."; the rule is read again |

Other refusals are those of every write ([§8](#8-states-every-view-must-handle)).

### 5.11 Sharing settings between machines

**Built** ([ginsys/bronzeward#919](https://github.com/ginsys/bronzeward/issues/919): the server,
[ginsys/bronzeward#1385](https://github.com/ginsys/bronzeward/issues/1385): the console and the command).
A person has imported a cluster whose machines repeat the same settings in their imported
configurations. Bronzeward proposes shared fragments that carry the repeated settings, shows for
each machine whether it would get the same configuration, and puts the proposals a person accepts into a
draft. What a proposal moves, what it never moves and its verdict are
[compilation §6.3](compilation.md#63-proposing-shared-settings); the routes, who may
read and the acceptance are
[persistence and API §3.2.4](persistence-api.md#324-proposing-shared-fragments).
Nothing changes a machine's imported configuration unless a person accepts, and nothing reaches a
machine until the draft is published and a plan is approved. No key is opened. The examples below are
synthetic.

#### Where a person meets it

- **After adopting**, the cluster page's next step is **Split what you imported into shared parts**
  ([ginsys/bronzeward#1541](https://github.com/ginsys/bronzeward/issues/1541)). It shows where every machine
  is adopted or up to date, no release of the cluster uses a fragment and no draft is open, and it opens
  `/clusters/{id}/proposals`. The bar says that what several machines repeat becomes a fragment, that the
  rest stays on each machine, and "Or create a draft and add a fragment yourself."; **Create draft** stays
  available as the second choice, in the page's list of drafts. The bar's button is `author`, as the link
  is. A cluster of one machine keeps **Create draft** as its next step and says "One machine has nothing to
  share with another."
- A cluster's page also links **Share settings between machines** once two of its machines have a release
  applied, which opens the same page. The page offers the link from that plain fact and the
  server judges the rest: a cluster whose machines share nothing says so. Where the next step already
  opens the page, the header has no second link to it. A machine's page does not offer it.
- `bronzewardctl proposal list`, `show` and `accept` do the same three acts, in their own words: the
  command keeps its titles ("all machines", "control plane machines", "workers"), and the blocks below are
  the console's.

Not taken: a top-level entry in the navigation, and a stage of its own in the first-time strip: the strip
keeps its six stages, and the third reads **Share settings** where it read "First fragment"
([console pages §4](../design/console-pages.md)).

#### Roles

Any `author` person reads proposals; accepting takes `warden` and a person. A person without `author`
sees the link off with "needs author". The console shows **Accept** disabled with "needs warden" to an
`author`, and the command says before it sends anything that an automation token can do neither. The
server's refusal stays authoritative.

#### What the page and the command say

The page is titled "Settings your machines share". It says, in this order:

1. "Bronzeward compared the imported configuration of 5 machines of lab-a and found settings that repeat.
   Each proposal below moves them into a fragment and takes them out of those machines' imported
   configuration. Nothing changes until you accept, publish and apply."
2. Three blocks, in this order, each titled by what its settings are common to: **Common to all
   machines**, **Common to control planes** and **Common to workers**. A block holds the proposal of its
   group, or, where the group offers none, the reason (below), so the person sees every group the server
   served: the group of all machines always, the control plane and worker groups only where one holds a
   machine that could be compared (a cluster with no worker, or whose workers are not readable, has no
   workers block). For each proposal: its name, which a person may change before
   accepting; how many settings it moves, which the two clients
   count alike from the proposal's text (each scalar value of every document of the text once, each item of a list once, an empty mapping
   or list none; both are tested on `web/src/setting-count-cases.json`, and the count decides nothing); the settings
   themselves, as parsed fields and, on **Show raw text**, as text, with the rules of
   [client contracts §11.4](client-contracts.md#114-web-review-and-document-input) item 1; and the
   machines it covers, each with "Projected: the same configuration as the release applied to it."
3. Beside every verdict, always: "Projected means Bronzeward compared the texts as the proposal would
   leave them with those of the applied release. It does not show what a machine receives or runs, and a
   change made since, such as a rename or another draft's change, is not in it. After publishing, ask the
   check on each machine; its answer is the one that stands."
4. Beside the settings, always: "Accepting makes these settings a fragment, which everyone who can read
   fragments can read. A secret that nobody marked and that Talos does not mark is shared with them.
   Read the settings first."
5. The machines left out of a proposal, each with its reason, as below. A machine
   left out keeps its own settings.
6. A fourth block, **What stays on each machine**, read only, with no control: a row for each machine of the
   cluster with the blocks whose proposals cover it ("none" where no proposal does), each reason it is left
   out, and what that leaves: "Everything else in its imported configuration stays on the machine." where a
   proposal covers it, "All of its imported configuration stays on the machine." where it is left out, and
   "No proposal covers this machine. All of its imported configuration stays on the machine." where
   nothing names it. The block is built only from what the server served (the proposals' covers, their left
   out machines, and the groups that offer none). It counts nothing and shows no settings: what is left of
   each machine is not served, and a count of it belongs to a later change
   ([ginsys/bronzeward#1541](https://github.com/ginsys/bronzeward/issues/1541)).

| Left out because | Said to the person |
| --- | --- |
| `not-same` | "This machine would get different settings: <paths, as the check shows them>." The paths are source text and are shown on the page and by `show` only, under the rules of the settings themselves, never in `list` |
| `unsupported-reference`, `key-differs` | "This machine's configuration holds a secret where a comparison of texts cannot decide, so it is left out." |
| `renderer` | "This machine's configuration was released for a Talos version that this server does not compose, so the two cannot be compared." |
| `not-composed` | "Bronzeward could not compose this machine's configuration, or not in time." |
| `not-readable` | "You may not read this machine's imported configuration." |
| `release-waits` | "A release is waiting to be applied to this machine. Apply it first." |
| `assignment-full` | "Bronzeward keeps room for one fragment from each group this machine is in, whether or not a proposal is offered for it, and this machine's assignment has no room left for them." |
| `no-applied` | "This machine has no applied configuration yet." |
| `recovery-mode-active` | "This machine's recovery is not accounted for yet." |

The proposals route of API revision 39 does not return `renderer` (its reasons are the other eight); both
clients still word it, so a later server that does is not shown as an unknown reason.

A group that offers nothing says why in its own block, with its left out machines listed as above: "Only one machine" for
`one-machine`, "No setting is shared" for `nothing-common`, "Too large for one fragment" for `too-large`,
"Fewer than two machines could be compared as the same" for `none-covered`. With no proposal at all the
page lists those reasons in the blocks of their groups and says "Nothing can be proposed now."; where every group is
`nothing-common` or `one-machine` it says "No setting repeats on enough machines." instead. No identifier is shown
to a person: a proposal is its name, a machine its name or hostname.

Where the machine list cannot be read, the page, `list` and `show` still show the proposals, with no
machine named and no identifier in a machine's place: a proposal says how many machines it covers
(`covers 4 machines`; where it leaves any out the page also says how many, "It covers 4 machines and leaves
out 1 machine."), and a left out machine is "a machine", as is a machine a list that was read does not hold. The page says "The machine names could not be read, so no machine is named below." and
offers to read them again; the command says on standard error that they could not be read and to run it
again, and exits 0. Accepting needs the names: **Accept** is off with that reason, and `accept` sends
nothing. Where the drafts cannot be read, the page shows the proposals with their machines, turns off the
choice of a draft with that reason, offers to read them again, and **Accept** is off.

#### Accepting

Nothing is ticked at first. Not taken: everything ticked, which accepts what nobody chose. The press
**Accept** is off with its reason while nothing is ticked, while a name is not valid or repeats, and for
a person without `warden`. The confirmation is one sentence group above the one button, and nothing is
typed back:

> This puts the 2 ticked fragments, shared-settings and worker-settings, into a new draft of lab-a, takes
> the same settings out of the imported configuration of cp-1, cp-2, worker-1 and worker-2, and adds the
> fragments to each machine's assignment. Nothing is published and nothing reaches a machine until you
> publish the draft and a plan is approved. The settings become readable to everyone who can read
> fragments. Bronzeward projected that each of the 4 machines gets the same configuration; that compares
> texts only.

Where the cluster has an open draft that holds no entry at all, the console and the command offer it as
the place; otherwise they make a new draft of the cluster in the same step and say so. With several empty
open drafts the page lets the person pick one or a new draft, and the command refuses until `--draft` names
one. A new draft is titled "Share settings of <cluster>", and the command makes it
only after the person said `y`.
Where an acceptance into the new draft was refused, the draft stays and the next press goes into it. The
page reads it again first, as it does a chosen one: where it is no longer an open draft with no entry,
nothing is sent, the page says so and reads the drafts again, and the press after goes into an empty draft
of the cluster or makes a new one. **Accept** is off while the drafts are being read again. Where the
outcome of making the draft is unknown, the command's block names `draft list` for the cluster as the read
and says that running `accept` again picks up the empty draft if it was made, and if not makes one, or
offers the cluster's empty draft where there is one by then.

After the answer the page says "Accepted. Publish the draft to continue." and links the draft, where the
next step is the one every draft shows ([console pages §5.9](../design/console-pages.md)).

#### Checking after publishing

The release page has a panel **Same as what is applied?** with one button, **Check every machine**
([ginsys/bronzeward#1541](https://github.com/ginsys/bronzeward/issues/1541)). One press sends the
per-machine check of [ginsys/bronzeward#1373](https://github.com/ginsys/bronzeward/issues/1373) once for
each machine of the release, at most three at a time, as reads: no body, no idempotency key, no epoch
header, and no repeat of its own (one logical check for each machine; the read client resends a check only
after it renewed the credential that was refused with `401`). Leaving the page ends the run: no machine
not yet asked is asked. A table names each machine with its answer: "Same", "Not the same" with the number of
places and the places, "Cannot tell" with the reason in words (for a machine with nothing applied, "nothing
has been applied to this machine yet."), or **Not read** with the failure where a read failed, or "No answer was received." where none came. The sentence under it says "3 of 3 machines are the same as the applied configuration." with the
number that are not the same, that could not be told and that were not read; it never says all are the
same unless every answer was read. The sentence that same is about the texts shows once. **Check again**
asks every machine again. The check needs `viewer`; it changes nothing.

**The command.**

```text
bronzewardctl proposal list --cluster <cluster>
bronzewardctl proposal show <name> --cluster <cluster>
bronzewardctl proposal accept <name>[=<fragment name>]... --cluster <cluster> [--draft <draft>]
bronzewardctl proposal accept <name>[=<fragment name>]@<machine>,<machine>... --cluster <cluster> --draft <draft> --fingerprint <value> --idempotency-key <key> --expect-epoch <epoch> --expect-principal <principal> --if-match <etag>   # a repeat, below: the machines are the ones the person confirmed
```

`list` prints no `document` and no `differences` member at all, which is no kind, name or path, `-o json`
and `yaml` included: the answer is printed without those two members, and a left out machine shows its
reason and, for `not-same`, "see `proposal show`". A pipe therefore holds no text of any base (a
difference's document name and mapping keys can hold an unmarked value, compilation §6.2). `show` prints a proposal's text, its settings and its covered and left out machines through the
in-process pager of `import review`
([client contracts §11.3](client-contracts.md#113-cli-review)), only when standard output is a terminal,
with no `-o` form. `show` also takes the name of a group that `list` shows as not offered, and prints why and,
for a machine that would get different settings, the places that differ. `accept` reads the proposals again, shows each ticked one as `show` does, prints the
confirmation and asks `Accept them? [y/N]`; only `y` or `yes` sends, Enter, `n` and the end of input
send nothing, there is no `--yes`, and `--no-input` refuses. A `--draft` that is not an open draft of the
cluster with no entry is refused before anything is shown, and a new draft is made under the same epoch as the read.

```text
$ bronzewardctl proposal list --cluster lab-a                                # ops-ben; role: warden
Settings that repeat on the machines of lab-a (projected, texts only: not what a machine receives or runs):
  shared-settings   all machines   14 settings   covers cp-1, cp-2, worker-1, worker-2   projected: same on all 4
  worker-settings   workers         6 settings   covers worker-1, worker-2               projected: same on both
Left out: worker-3  A release is waiting to be applied to this machine. Apply it first.
$ bronzewardctl proposal accept shared-settings worker-settings=workers --cluster lab-a
[the text of both proposals, in the pager]
This puts the 2 fragments, shared-settings and workers, into a new draft of lab-a, takes the same
settings out of the imported configuration of cp-1, cp-2, worker-1 and worker-2, and adds the fragments
to each machine's assignment. [the rest of the confirmation]
Accept them? [y/N]: y
Accepted into draft "Share settings of lab-a". Publish it with: bronzewardctl --context 'lab' publish <draft>
```

The summary and the question go to standard error. The write carries an idempotency key and the expected
epoch ([client contracts §8](client-contracts.md#8-request-handling)). When its outcome is unknown, the
block names `draft show <draft>` as the read and prints the repeat as a command: the second form above,
with the cluster, the draft, the names with the machines each covers, the fingerprint, the idempotency key, the epoch, the principal
and the draft's `If-Match` exactly as sent. That form reads no proposal, shows no text and asks nothing,
because the person confirmed once; it sends the same request with the same key, and the client refuses,
as for any repeat, when one of the printed values is missing or the principal or epoch differs, after only
the confirming read of
[client contracts §8.4](client-contracts.md#84-idempotency-and-ambiguous-responses) items 3 and 4. It
never reads a fresh ETag. `--fingerprint` is accepted only with `--draft` and the other printed values.
The CLI keeps nothing between runs: what the repeat needs is in the block.

#### When the answer changed, and refusals

| Answer | Said to the person |
| --- | --- |
| `409 stale-input` | "These machines changed since you read the proposals, so nothing was written. The proposals are read again below." The page ticks nothing and shows the new ones; the command exits 1 |
| `409 conflict`, `draft-not-clean` | "That draft already holds changes. Use an empty draft, or discard it." |
| `422 validation-failed`, `proposal` | "Not written: a proposal can be accepted once." |
| `422 validation-failed`, `machines` | "Not written: a proposal needs at least two of its own machines." |
| `503 dependency-unavailable`, `deadline` | "Bronzeward could not finish checking in time, so nothing was written. Try again." The page keeps the ticks and offers the press again; the command exits 1 and the person runs it again |
| `409 conflict`, `name-taken` | "A fragment with that name exists in lab-a. Choose another name." |
| `422 validation-failed`, `name` | "Not written: the name is not valid or is used twice." |
| `403 forbidden` | needs `warden`, or a person (`humanOnly`) |
| `409 recovery-mode-active` on a write | "This server was started for recovery: nothing can be accepted until it is restarted normally." |
| `404 not-found` | no such cluster or draft |

Other refusals are those of every write ([§8](#8-states-every-view-must-handle)).

### 5.12 What each machine gets, and from where

`bronzewardctl config show <cluster>` prints the read of
[persistence and API §3.1.2](persistence-api.md#312-reading-a-configuration-by-place): with `--place`,
what the fragments give all machines (the default), the control planes or the workers; with `--machine`,
what one machine gets, its own settings included. It reads what is published, changes nothing and
decides nothing: every winner is the server's.

**The table** has a row for each setting: DOCUMENT, SETTING, VALUE, FROM, the text that gives it, and BEATS,
what that text beats, with its value. FROM and BEATS name the place and the fragment, with the profile that
brings it, or "its own settings"; FROM also names the texts that say the same. For a place, MACHINES
stands beside them where the machines of that place do not all get the same, and SET OTHERWISE BY where a
narrower fragment says something else.

| Case | Shown as |
| --- | --- |
| a value longer than 48 characters or one line | its first line, cut, with "..."; `-o yaml` prints it whole. Who gives a setting is never cut |
| a secret | "secret, kept in OpenBao" |
| a setting that a text removes | "left out here" |
| `undecided` | "not decided here", with the texts that the answer names under FROM |
| `withheld` | "not shown to you", with the same. Neither the value nor its length is shown |
| a long list of machines, or of entries under SET OTHERWISE BY, in one cell | their number; `-o yaml` names them |

**What the answer does not say stands above the table**, also where the table is empty, so that an empty
table never reads as "nothing": that the texts cannot be read setting by setting, with the reason; the
fragments that cannot be read, with their machines; that the caller may not read a machine's own settings;
the `Applied` release, with what was last verified made from these texts or, where the server cannot confirm
that, able to differ; what today's order decides,
or Talos puts together; a setting that stands in two forms; a host name that a release fills in; machines
without a recorded role; and what a publication would refuse. Where the server compared nothing with today's
composition, a sentence says that this was not checked, that a place reads no machine's own settings, or why
the texts cannot be read. The
last sentence says what the text leaves out and gives the command that prints the whole answer. `-o json` and
`-o yaml` print it as it came.

A server below API revision 56 for `--place`, or 54 for `--machine`, is named with its revision, and
nothing else is sent.

### 5.13 The changes that wait

`config set`, `config unset` and `config leave-out` write a change that waits
([persistence and API §3.7](persistence-api.md#37-changes-that-wait-partly-built)), `changes show` lists
them and `changes undo` takes one away. Nothing is sent to a machine by any of them, and each write says so.

**A write names the setting as `config show` prints it,** with `--document` for a document other than the
main one, and the place with `--place` or `--machine`, one of the two. `set` takes the value as an argument,
or with `--file <path|->` for several lines or to keep it out of the shell history. After a write it prints
the value as the server's answer holds it, the command that lists what waits and the whole command that
undoes this change.

**A refused write never reads as if the change now waits.** It prints the server's refusal and then:

| Refusal | Added |
| --- | --- |
| `stale-base` | who changed it, when and to what, and the same command with `--base` of that change. The command looks up no revision to send by itself |
| `stale-base`, and nothing waits there or the change is gone | the same command without `--base` |
| `overlaps` | the change in the way, and the command that undoes it |
| `overlaps`, and the change in the way is gone | the same command, keeping a base revision that was typed |
| `stale-base` or `overlaps`, and the list of what waits cannot be read | that the change could not be read, and the command that lists what waits |
| `nothing-here`, for `unset` | the same command as `leave-out` |

**`config attach` and `config detach` name a fragment by its name, or with `--profile <name>` a profile,**
with `--place` or `--machine`; `attach` also takes `--version <n>` for an older version. Where the cluster and
the library both have the name, the command sends nothing until `--from cluster|library` says which is meant.
The answer says what the change does, that every other version of the name (`attach`) or the fragment or
profile (`detach`) goes from the machines of the place wherever it stood, of a profile the fragments that it
brings (`attach`, at most ten by name) or that only it brings (`detach`), and the commands that undo it and
show one machine. After the detach of a fragment it says that a version that a profile brings stays. After an
attach or a detach of a profile it says that a fragment that is also attached by itself, or that another
profile brings, stays. It does not say which: the comparison of one machine does. A refusal adds, where it can, what stands in the way and the command to type next. Of a fragment
or profile of the cluster's own, only the version that it holds now can be attached. A profile needs API
revision 69.

**`config cards <cluster> --machine <machine>`** lists the network cards of one machine
([persistence and API §3.1.2](persistence-api.md#the-network-cards-of-a-machine)): each card's addresses,
gateways, DHCPv4 and what waits for it, and below the table why a card cannot be changed. Where the answer
holds no cards it says why, and prints no table. `-o json` and `-o yaml` print `{configuration, changes}`, the
server's answer and the machine's waiting card changes as served.

**`config card <cluster> <card>` writes one card as a change that waits,** and gives it whole: `--address`
once for each address, or `--no-address`; `--gateway` once for each default gateway; and `--dhcp on|off`. It
reads the card first: the change that waits where there is one, else what the published texts give. Where the
card has an address or a gateway that the command neither gives nor names with `--remove`, it sends nothing,
exits 2 and prints what goes, what comes, the command that keeps it where one card can hold both, and the
command that takes it away. Where one new address and exactly one address that would go lie in the same
network, it first prints the command that puts the one in place of the other and keeps the rest. It sends only
what it judged against the state that the server's check of `--base` requires: where a change waits and
`--base` is not its revision, or `--base` is given and none waits, it sends nothing, exits 2 and prints the
command to run, where `config set` is refused by the server with exit 1. Values are compared as addresses, not
as text, and an address with another prefix length is another value. It also sends nothing where the card
cannot be changed or its values are not shown. A value that is no address is sent as typed, and the server says
what to type. A card that no text and no waiting change names is written, and the answer says that it is a new
card and names the others;
the answer also says where the write turns DHCPv4 on or off. A repeat of a write whose outcome was unknown
reads no card. It needs API revision 67.

**`changes show <cluster>`** prints CHANGE, REVISION, PLACE, DOCUMENT, SETTING, WHAT, WHO and WHEN, the
wider places first. A row of a fragment has `-` for DOCUMENT and SETTING, and WHAT names the fragment, and
the version where one is attached. Below it, **What each machine would get** has one line for each machine of the cluster, or,
where every change is for one machine, for those machines, in the words of the page Changes. `--machine <machine>`
reads one machine and prints each setting of it that a change touches or changes, today and with the changes. It
asks the server for one machine at a time and judges nothing itself: every winner and every reason is the
server's. It prints "Nothing changes" only where the server compared and no change that its answer lists fails to
reach the machine. A machine's line counts its warnings, and `--machine` prints each in the server's words
([persistence and API §3.7](persistence-api.md#the-comparison)). It exits 1 where a machine could not be read, or where an answer is of other changes than the
list above it, and then it says so in that machine's line. `-o json` and `-o yaml` print `{changes, machines}`, each
as the server answered, and with `--machine` that one answer; where a read failed they print nothing.

**`changes undo <cluster> <change> --base <revision>`** takes away the change that was read, and no newer
one. Where somebody wrote it again, it says who and to what, with the command that undoes it as it is now;
where it is gone, it says so; where what it is now cannot be read, it says that and prints the command that
lists what waits.

A server below API revision 55, or 58 for `unset` and `leave-out`, is named with its revision, and no change
is written to it. Below revision 62 `changes show` lists the changes and says which revision comparing needs.

## 6. Web interface

**Proposed** navigation ([§12](#12-alternatives-and-recommendations), C2): a persistent header
with context, identity, roles, epoch and a recovery-mode banner; a left navigation of
**Machines**, **Clusters**, **Drafts and releases**, **Plans**, **Operations**, **Fragments and profiles**, **Audit** and, for an
`admin` or during recovery mode, **Recovery**. The machine page is the hub; a change
moves through separate pages for draft, release, plan and approval, each with its own button and
role. **Clusters** lists the clusters, and a cluster's page shows where the cluster stands, the
next step, its machines and its open drafts. The browser picks the open drafts and the cluster's
releases from the lists it reads, because neither `GET /drafts` nor `GET /releases` has a cluster
filter (the list-filter paragraph of [persistence and API §9.2](persistence-api.md#92-resources-and-routes)),
so the page reads every page of both. It reads one position per machine
([persistence and API §9.3](persistence-api.md#93-examples)): for ten machines it sends 15 requests to a
`warden` and 14 to anyone else, while there are at most 50 drafts and 50 releases.

**The cluster page** is what the console page design gives it
([#1352](https://github.com/ginsys/bronzeward/issues/1352), which replaces the content decided with
[#951](https://github.com/ginsys/bronzeward/issues/951), [§12](#12-alternatives-and-recommendations) C7). It shows no
identifier. In order: the cluster's name with one state badge, the worst of its machines'; while at most one release
of the cluster uses a fragment, a strip of the six steps of its first time (Connect, Adopt, Share settings, Publish,
Apply, Up to date); one next step, a sentence with at most one button; the machines, with one badge each, the counts
as filters over them (so the counts add up to the machines), the release applied and each machine's own next step;
the open drafts by name and what each holds; the Kubernetes endpoint and the contract; and, to a `warden` only, the
Talos access sign
([#856](https://github.com/ginsys/bronzeward/issues/856), from `GET /clusters/{id}/talos-access`).
The sign says in words whether Bronzeward holds the cluster's Talos CA key: held, with when it was
supplied and which version ("Talos access key held: supplied 21 Nov 2026, 05:40 (version 2)", and
that held means stored, a node having accepted it when it was supplied); not supplied yet, or deleted
in the secret store, each with the **Connect a cluster** page named and linked as where to supply one;
or that the page cannot tell, when the secret store gave no usable answer, which never reads as "not
supplied". It never says the key works: a later CA replacement can make a held key stale. A person
who does not hold `warden` sees no sign and the page sends no request for it. It shows no plans,
because `GET /plans` has no cluster filter (G20). It lists no releases: they are read, filtered in the browser (G9 of
the [client contracts](client-contracts.md#4-api-gap-audit)), for the strip, the next step and the names of the releases
applied. The next step's button is a link and writes nothing; the page's writes are the two handouts below and, for an installation admin, the cluster's deletion. "Review and adopt" opens the draft page, whose
button does the adoption ([client contracts A11](client-contracts.md#14-proposed-api-gap-issues-and-downstream-refinement)).
It is shown only where that draft offers the adoption: the open draft that holds the imports, or the published draft of
the selected release where it holds an import of every machine the sentence names. Otherwise the sentence has no button.
While a machine's position is not read, the page names no step for the cluster.
The page also links **Standing approval rules** ([§5.10](#510-standing-approval-rules),
`web/src/cluster-page.tsx`, [#1318](https://github.com/ginsys/bronzeward/issues/1318)); the link reads
nothing.

The page links **Versions** too (`/clusters/{id}/versions`, `web/src/versions.tsx`,
[#1733](https://github.com/ginsys/bronzeward/issues/1733)), which needs API revision 72: the versions of the cluster
([persistence and API §3.8](persistence-api.md#38-versions)), newest first, each with its number, how and by whom it
was made, when, and how many machines run it. The page counts that from `runsVersion` over every page of
`GET /machines`; until the last page is read it says "reading", and "not counted" where a page is not read. It says how
many should run a version where those are not the same machines, how many of those that run it were changed on the
machine, and above the list which machines run as imported or at a version that is not known, by name up to five, each
one changed on the machine marked so (above five, how many of them were). One
version (`/clusters/{id}/versions/{release}`) shows the fragments for all machines, the control plane and workers, with
the names of the machines where not every machine of the place gets one, and each machine with what is attached to it
alone and what the reader has of its own text: a link to the imported configuration, or why there is none. It renders no
text of a version. A machine's page has the rows **Should run** and **Runs**.

The page links **Changes** too (`/clusters/{id}/changes`, `web/src/changes.tsx`,
[#1731](https://github.com/ginsys/bronzeward/issues/1731)), which needs API revision 55: the changes that wait
([persistence and API §3.7](persistence-api.md#37-changes-that-wait-partly-built)), by place, each with the
setting, what happens to it, the value where the person may read it, who wrote it and when, and **Undo** for an
`author`. The page says that what a person changes in a draft is not listed there. Below the list it shows what each
machine would get with these changes (`web/src/comparison.tsx`, API revision 62): setting by setting, today's value
and the new one, each with the text that gives it, what cannot be compared or saved, with the reason, and the
server's warnings, which a machine's line counts. Where a machine's stored texts cannot be compared and the result
with the changes reads, the page says that Bronzeward cannot show what changes on it, lists what the machine gets at
the settings that a change touches, and folds the rest of what it gets under one closed line. The page opens the first machine that the changes are known to
do something to, or that has a warning
([persistence and API §3.7](persistence-api.md#the-comparison)). The page **Configuration**
writes such a change beside the setting it shows (`web/src/change-form.tsx`, API revision 58), and for a
setting that it does not show, under **Add a setting** (`web/src/add-setting.tsx`). Its **Fragments here**
(`web/src/attach.tsx`, API revision 65) lists the fragments of the place and of other places, and attaches or detaches
one, saying before the press what it does. No page saves one, and nothing is sent to a machine.

Below the cluster's facts the page has the **Administrator access** panel
(`web/src/handout.tsx`, [#1481](https://github.com/ginsys/bronzeward/issues/1481),
[#1486](https://github.com/ginsys/bronzeward/issues/1486)): what each file gives, that nothing revokes
it and where the browser puts it, one optional number of hours it stays valid (empty: the server's
default), and two buttons, **Download talosconfig** and **Download kubeconfig**, for a `warden`;
anyone else sees them off with the reason. The panel is no form: Enter in the hours field presses
neither. One press sends `POST /clusters/{id}/talosconfigs` or `/kubeconfigs` and the page asks the
browser to save `talosconfig-<cluster>` or `kubeconfig-<cluster>`, saying that it asked, since it
cannot see whether the browser kept the file; the page never shows the file. A file the page received
and could not save is said on the panel and at the top of whichever page is shown, with when it
expires. A lost answer is the ordinary unknown outcome with **Repeat exactly**, and beside it that a
file may have been handed out.

**Connect a cluster** is `cluster onboard` ([§5.2](#52-inventory)) as a page, reached from the
**Connect a cluster** button of the Machines and Clusters pages for a `warden`. The operator chooses
the cluster's talosconfig, and may name a context (else the current one) and an endpoint (else the
context's endpoints, in order), which may be an address or a DNS name: before the button the page says
which endpoints it will try (the context's, in order, and how many it lists; a typed endpoint is alone), the server resolves a name once,
and the page then says what it resolved the name to; a name the server cannot use (it does not
resolve, or the nodes' certificates do not list the name) is a refusal that says the nodes'
certificates may not list the name and asks for the name in `machine.certSANs` of the control-plane
machines, or a control-plane node's address. The page tries the context's endpoints in order and stops
at the first that gives the cluster; a typed endpoint is the only one tried. While it tries a list it
says which endpoint it is on and its place in the list, and **Stop** ends the list after the try in
flight (a request already sent cannot be taken back). An endpoint that does not answer, or that is no
control plane, moves on to the next. An answer that every endpoint would give the same way stops the
list: a first key the server refuses, a malformed request, a cluster with too many members, a lost
sign-in. When every endpoint fails the page names each one with its own answer. The server answers a first
key that every node refuses as it answers an unreachable endpoint (`talos-access-unavailable`), so
such a key is tried at each endpoint, and the answers say which. After such an answer the page names one
possible cause, a server that cannot reach the machines on TCP port 50000, or the endpoint on another port
it names, and says that a refused key looks the same. A value the page holds back, or that the server
refuses as an endpoint (`400`), is named as typed or as listed in the talosconfig, with the form an endpoint
takes; nothing that stands before an `@` in it, and no query or fragment, is printed. A chosen file of 0 bytes is named, with the advice to choose the
file itself where the chosen one is a link; the import page says the same of its file. The page states no wait, because it
depends on how an endpoint fails, and these are the bounds. An endpoint that does not answer costs
about 10 seconds: the server reads the first key under `nodeTimeout` (`internal/api/node.go`), so three
such endpoints cost about 30 seconds. An endpoint that answers and then stalls, or a name whose lookup
stalls, costs up to 60 seconds, the whole-call deadline `discoverDeadline` (`internal/api/discover.go`),
so three such endpoints cost up to 3 minutes. A try from a list is sent once, because a discovery only
reads, except that a try the server answers `401 unauthenticated` is sent once more, after 1 second, when
the sign-in renews; a typed endpoint, or a context that lists one, is tried by the write layer up to four times in all
(three repeats, after 1, 2 and 4 seconds), so one such endpoint costs about 47 seconds when it does not answer and up
to 4 minutes 7 seconds when it stalls. The command's own bound for one endpoint is 15 seconds for
the lookup, the dial and the first reads (`startTimeout` in `internal/talos/discover`), then 10 seconds
for each address of each member (`memberTimeout`). The page cuts the file to that one context in memory, reads the cluster's members
through `POST /discoveries`, and shows the Talos version, the contract and the members, with a
name and a Kubernetes endpoint (the cluster's own where its control-plane members agree on one, else the first control-plane member's address) to confirm. Where the cluster list
(`GET /clusters`, every page) holds the discovered Talos cluster ID, the screen says before the button that
the cluster is already recorded, links to it under its listed name, says that the typed name does not replace the recorded one, that
the cluster keeps its recorded name and Kubernetes endpoint, that the endpoint field changes nothing though the
press still needs a valid one, and that the press supplies the first key again, replacing any key stored before;
until the list is read, or where it cannot be read, it says nothing of this, and the press's own lines tell. It refuses an
unsupported contract and a cluster where no control-plane member answered before anything is
recorded. Then it runs, in order, the cluster, the first key (to the first control-plane member that
answered), each machine (by SMBIOS UUID where the node reports one, else by node ID, with the
hostname as its name where that is a valid name), the draft titled `onboard <name>` and one import
for each machine, following each to its release, then for each imported machine that has no assignment one that
selects nothing, and shows one line for each step. A step that fails
stops the run with its line saying why, and [Run again] finds what the server holds (a `409` naming the
cluster or a machine, the open draft, an import already released) and finishes the rest, as a second
`cluster onboard` does; the first key is sent again after a reload, since a reload drops the page's
memory of it. A first key that did not end well releases the file, so the page asks for it again. Every
write of one plan, in every press of it, is sent under the epoch the plan's first press began under (a client that holds
no epoch then sends nothing, and the page says so): once
the installation's epoch has changed, the next write is refused and set aside in words (or not sent, where the
page's reads were already invalidated), no later write goes out, and the page names what is not finished (each
machine and import by name, then the later steps) and offers the file again instead of [Run again], since the ids
the plan holds were read under the old epoch; choosing the file again finds what is recorded and begins under the
new epoch. Where the shell keeps the page (it held the file as the epoch changed, so its actions are off), the page
offers a link to the machines instead, from where the cluster is connected again. The
file is never stored, logged, shown or kept past the first key's write, and the page leaves the review
of what was imported to the draft's own page. The page does not enrol, bootstrap or upgrade anything.

**Titles.** A release, a plan and an operation are shown with a title derived from their fields,
never a stored name: client contracts A8 holds the rule and G19 the gap. A machine has an
optional stored name (G8, [§12](#12-alternatives-and-recommendations) C9), which a title uses
where there is one.

| Screen | Wireframe | Main routes |
| --- | --- | --- |
| Sign-in and context | [W1](operator-experience-wireframes.md#w1-sign-in-and-context) | (#253) |
| Machines | [W2](operator-experience-wireframes.md#w2-machines) | `GET /machines`, `GET /clusters`, `GET /machines/{id}/position` |
| Clusters and a cluster's page | none (see the note under W2) | `GET /clusters[/{id}]`, `GET /machines?cluster=`, `GET /drafts`, `GET /releases`, `GET /machines/{id}/position`, `GET /clusters/{id}/talos-access` (`warden`) |
| Connect a cluster | none (a form and a list of steps) | `POST /discoveries`, `GET /clusters`, `POST /clusters`, `POST /clusters/{id}/first-keys`, `POST /machines`, `POST /drafts`, `POST /ingestions`, `GET /assignments`, `PUT /drafts/{id}/assignments/{machine}` |
| Machine detail | [W3](operator-experience-wireframes.md#w3-machine-detail) | `GET /machines/{id}`, `/observations`, `/timeline`, `/position` (G18) |
| Draft editor | [W4](operator-experience-wireframes.md#w4-draft-editor) | `GET /drafts/{id}`, draft `PUT`/`DELETE`, discard |
| Protected review | [W5](operator-experience-wireframes.md#w5-protected-import-review) | `GET /ingestions/{id}/review`, marks, continuations |
| Import base summary | none (a summary, linked from the draft and the machine page) | `GET /import-base-revisions/{id}` |
| Import base text | none (a protected action on the summary page, §9) | `GET /import-base-revisions/{id}/document` |
| Release and rendered review | [W6](operator-experience-wireframes.md#w6-release-and-rendered-review) | `GET /releases/{id}`, `/machines/{m}/review` |
| Plan and approval | [W7](operator-experience-wireframes.md#w7-plan-and-approval) | `GET /plans/{id}`, approvals, cancellations |
| Operation timeline | [W8](operator-experience-wireframes.md#w8-operation-timeline) | `GET /operations/{id}`, `/events` |
| Drift decision | [W9](operator-experience-wireframes.md#w9-drift-decision) | machine, freezes, ingestions, plans |
| Recovery console | [W10](operator-experience-wireframes.md#w10-recovery-console) | `GET /recovery`, recovery routes |
| States | [W11](operator-experience-wireframes.md#w11-empty-withheld-error-and-offline-states) | all |

The fragment editor shows the settings a fragment sets as fields, built from the Talos schema of the
draft's cluster, with the text editor as the fallback; the stored document stays native Talos YAML
([§12](#12-alternatives-and-recommendations), C3). Where the schema or the list of secret fields is
missing, or the text does not parse or holds no settings, it shows the text with one sentence that says
why. The fields edit single values (text, whole number, yes or no, choice), move and remove list rows,
remove map keys, and add a list row, a map key or a setting the fragment does not set; a mark follows
its row. A field the console lists as secret has no value box and takes the name of a secret the cluster
already holds, with its declaration; a single field or row offers *Mark as secret*; and a list above
*Save* names the unmarked text values by path. After a refused *Save* that names a reference or a place,
*Go to field* moves to it. What the fields cannot show is under *Other settings* or stays text
([configuration editing §4](configuration-editing.md#4-the-editing-model)). The list of secret fields
does not find every secret. The layer, declarations, embedded documents, a profile's ordered list and an
assignment's selections have structured controls of their own. An imported configuration shows as
read-only parsed fields, with *Show raw text*
([configuration editing §5](configuration-editing.md#5-showing-an-imported-configuration-as-fields)).
**Amended on 28 November 2026:** the fragment editor and the display of an
imported configuration get schema-driven forms and a parsed display, with the text box kept as a
fallback, on the owner's answer "A. Yes, amend it" and his hands-on test words "just a text box fo json,
no forms" and "not parsed forms"; see choice C3 and [configuration editing](configuration-editing.md).

## 7. Role journeys

Each journey is a sequence a usability task in [§13](#13-usability-and-accessibility-acceptance)
tests. "Sees" lists what must be visible before the step's action is enabled.

**Viewer.** Sign in, pick the context, open Machines, find the drifted machine, read its
desired, applied and observed state with observation time, open the timeline, open the plan and
approval that last applied it, read the audit acts. From the roles `GET /identity` serves (G1),
every action button is absent or disabled with "needs author" or a similar reason
([§3](#3-roles-humans-and-automation)); an action the viewer takes anyway shows the server's `403`
with the roles the route accepts. Restriction: nothing secret is served to any role
except the protected review, which is for a human `warden` only.

**Author.** Create a draft; edit fragments, profiles and assignments; resolve a 412 by
reading the other change; discard a draft; freeze a machine. Sees: draft revision and which
entries changed against their base; every `!bwref` with its declaration; "not rendered until
published". An automation author can edit drafts but never reaches the ingestion routes, nor,
without the permission, cluster or machine records (`internal/api/routes.go:98-106`).

**Publisher.** Publish a draft and wait for the operation; read the release's source revisions
and each machine's rendered review; create an apply or adopt plan; cancel a plan it created.
Sees: that publication makes the release `Desired` and sends nothing; the plan's evidence before
the plan leaves its hands. Automation may publish and plan (`internal/api/routes.go:119-120`).

**Warden.** Record a cluster and its machines (human); import with review (human), mark missed
secrets, continue. Open a proposed plan; read target machine, route, operation, mode, release,
assignment revision, baseline, drift record, deadlines, expiry, epoch, evidence, self-approval
reasons and `unseenOverwrite`; approve by one press under the plan on its page in the console, or by answering `y` in the command ([§5.6](#56-plan-and-approval)); watch the operation; revoke an
approval or cancel a plan; unfreeze; write and revoke standing approval rules
([§5.10](#510-standing-approval-rules)). Human only for approval and rules. Sees: that revoking after the
controller committed does not stop an attempt already recorded
([design §13.7](../design/Talos_Configuration_and_Machine_Management_Design.md#137-poc-identity-and-approval-policy)).

**Admin.** See the recovery banner; read `GET /recovery` scope states; take
over an operation whose owner is stopped; account an attempt with two named observations and a
written explanation where required; resolve an attempt-less `unresolved` operation as
cancelled; account, mark and release scopes; exit; revoke an identity after adding it to the
deployment's denied subjects. Human only. Sees: the settle floor described as a minimum wait,
not a bound, with its value and the maximum transport deadline as `GET /server` serves them
(G17);
a mark's `missing[]` list before a release (`internal/api/recovery_marks.go:195-213`).

**Automation.** A CI job with an automation token: create a draft, set fragments from files,
publish, create a plan, then stop. It cannot import, approve, recover or record inventory. The
CLI's non-interactive mode (`--no-input`) never prompts; an approval attempt is warned before
sending with "approval is for humans", and the server refuses it `403` with `humanOnly`
(client contracts AUTH-04).

## 8. States every view must handle

| State | Cause | CLI | Web |
| --- | --- | --- | --- |
| Loading | request in flight | spinner on a terminal only | skeleton and an `aria-live` "Loading machines" |
| Empty | list with no items | "No drafts yet. Create one: …" | empty state with the first action |
| Withheld | review `configuration: null` | the notice, never an empty document | [W11](operator-experience-wireframes.md#w11-empty-withheld-error-and-offline-states) |
| Unread or stale observation | `unread` causes, old `at` (`internal/api/observe.go:56-198`) | cause per field ("node unreachable", "provider access denied") | same, never green |
| Refused | `application/problem+json` ([persistence and API §9.4](persistence-api.md#94-errors)) | title, code, what to do, `instance` | inline at the control, summary at the top |
| Conflict | `412 precondition-failed`, `409 conflict` | stop and point at the newer state; a `409` naming the ingestion still in progress under the same key instead waits and repeats with that key ([persistence and API §7.2](persistence-api.md#72-behavior)); a refusal stored after the claim also names its ingestion (`internal/api/fragments.go:289-296`) and its first answer is unmarked (`internal/api/tx.go:111`), so an unmarked one may be either, and one same-key repeat settles it: a stored refusal then comes back marked `Idempotent-Replayed` and is final | show both and offer reload; never auto-merge |
| Ambiguous response | timeout or connection loss after sending | before exiting 3, offers to repeat the request it still holds in memory with the same key and its expected epoch; after exit, prints the key and the resource to read | "Unknown whether this was saved"; [Repeat exactly] only while the page holds the request, for the same sign-in and epoch |
| Replayed | `Idempotent-Replayed: true` (`internal/api/idempotency.go:81-87`) | "Already done earlier; showing that result" | same |
| Key reused | `422 idempotency-key-reused` | the request could not be matched to the earlier one under that key (it differed, or the recorded digest-key version can no longer be computed, [persistence and API §7.1](persistence-api.md#71-the-key)); nothing was done; retry under a new key | same |
| Offline | no connection | retry reads with backoff; never queue writes | banner; actions disabled; last-read time shown |
| Authentication refused | `401 unauthenticated`: not accepted, possibly but not necessarily because it expired | renew and repeat reads; repeat a pending write with the same key only if the renewed token is the same principal and the epoch is unchanged | same |
| Principal or epoch changed with a write pending | renewal returned another principal, a context switch, or a new `Bronzeward-Epoch` | the pending write is set aside: not repeated and not sent under a new key; the client reads the current resource and the operator decides afresh | same, with the pending write shown as "outcome unknown: it may already have been committed", and its repeat disabled |
| Recovery mode | `Bronzeward-Recovery-Mode: true`, `409 recovery-mode-active` naming the scope | banner line on every command with the scope summary | persistent banner, which disables nothing: an action stays offered, and the server's refusal of it, by its scope's state or by the recovery-start process, is shown with its reason ([§5.9](#59-recovery-after-a-restore), [client contracts §8.5](client-contracts.md#85-epoch-changes) item 3); the gates every action already has stay (offline, a page kept across an epoch change, a missing role, a send open), and the recovery page adds its own for Exit recovery (recovery mode off or a scope not yet released); the banner adds none; the start mode is read from `GET /server` (G14), whose refusal before a recovery start's entry, a `409 recovery-mode-active` without a `scope` member, itself shows a recovery start; until that read answers, the mode is also known from the last answer of plan creation, approval or unfreeze, which a recovery start refuses without a `scope` member, or of recovery entry, which a normal start refuses with a `409 conflict` carrying neither `epoch` nor `request`; the entry's `201` and its other `409 conflict` answers carry `epoch` and show a recovery start ([client contracts §8.5](client-contracts.md#85-epoch-changes)) |
| Epoch changed | new `Bronzeward-Epoch`, `400 cursor-invalid`, SSE `reset` | discard cached pages and cursors, say why | same |
| Unresolved operation | `state: unresolved` | exit 5; who must act | the operation and machine both show it; no retry button |
| Human-only refusal | `403 forbidden`, `humanOnly: true` | "This needs a person signed in, not an automation token" | same |

Idempotency facts: a key is scoped to the authenticated principal, so another principal's use
of it is a new request; the fingerprint covers the method, route template, path parameters,
`If-Match` and the canonical body. The same key with the same fingerprint replays the stored
answer in the current epoch, a different fingerprint is `422`, a claim still in progress under
the key is `409` naming its ingestion (`internal/api/fragments.go:113-114`), a record from an earlier epoch is
`409`, and after a restore that removed the record the same key executes afresh, unless its
`Bronzeward-Expected-Epoch` names an earlier epoch, which is refused `412 epoch-mismatch`
([persistence and API §7.1](persistence-api.md#71-the-key), §7.2; `internal/api/idempotency.go:52-58`;
`docs/spec/persistence-api.md:1243-1253`, `docs/spec/persistence-api.md:1351-1370`,
`docs/spec/persistence-api.md:1372-1381`;
`internal/api/idempotency.go:63-87`). The same key does not make a remote mutation exactly-once
([design §12.5](../design/Talos_Configuration_and_Machine_Management_Design.md#125-durable-operations-and-uncertain-outcomes)).

**Proposed:** a client keeps a key per write until it has an answer. A repeat with that key is
offered only for the exact request it still holds in memory, for the same principal and epoch.
Once the process ends or the page is left, the client can no longer show that a request is
identical: a file supplied again may have changed, and a changed file is a new request. It then
offers no ordinary repeat; it prints the key and reads the current resource, and the operator
decides afresh. On a principal, context or epoch change it sets pending writes aside and never
silently creates a new key for them. It never writes a request body, or a hash of a low-entropy
secret, to disk to repeat it later. Whether any key metadata is kept across a restart, and how
it is compared, is #253's to decide.

An automation token outlasts a restore and a recovery-mode entry
([persistence and API §10.6](persistence-api.md#106-stored-grants)), so a token the restored state
still accepts does not stop a repeat; the epoch does. A token issued after the backup is gone and
gets `401` before anything else. A write
carries the epoch it last saw in `Bronzeward-Expected-Epoch`, which the write's own transaction
checks when its key has no record (`internal/api/idempotency.go:52-58`,
[#293](https://github.com/ginsys/bronzeward/issues/293)). If a write commits, its answer is lost
and a restore then removes its record, the repeat is refused `412 epoch-mismatch` once an entry
has minted a new epoch, instead of executing afresh, and is set aside the same way. The recovery
entry, which mints the epoch, is sent without the header
([client contracts §8.4](client-contracts.md#84-idempotency-and-ambiguous-responses)), and the
restore nobody entered stays the same residual
([persistence and API §12.1](persistence-api.md#121-the-epoch)).

## 9. Secret handling in the clients

**Proposed** journey requirements. The mechanisms are #253's.

1. No value is ever put in argv by a documented journey: fragment documents, ingestion
   documents and tokens come from a file, stdin, a prompt or the browser. Marks come only from
   a prompt, stdin or the browser: a mark's path can name a secret mapping key, and the
   server holds marks in the serving process only, never stored
   ([compilation §3.6](compilation.md#36-operator-review), item 3). A client-read marks file
   would be a stored copy; an operator who pipes marks from a file owns that copy.
2. The protected review is shown and discarded: nothing the client controls keeps it, so no
   temporary file, editor swap file, shell history, log, crash report, telemetry, clipboard
   helper, browser storage, service worker cache, HTTP cache, request journal or export. It has
   no JSON, YAML, save or non-terminal output form. The server's `no-store`
   (`internal/api/review.go:30-31`) is necessary, not sufficient.
3. This covers client-controlled persistence only. Terminal scrollback, session recording, a
   host crash dump, screen capture and an operator copying text by hand are outside the
   client's control, and the clients say so rather than claim the review is unrecorded. The
   mechanism is qualified in #253 against [compilation §3.6](compilation.md#36-operator-review).
4. Copy-to-clipboard and "download" are absent on the protected review and on any field showing
   a redaction token's neighbourhood.
5. Rendered reviews, plan diffs and provenance are redacted by the server and may be cached like
   other reads; the clients do not undo redaction or ask for values. Where a hide covers one, the
   server withholds it from everyone but a `warden` or an `admin`
   ([persistence and API §3.2.1](persistence-api.md#321-hiding-a-stored-copy)).
6. Error messages repeat the server's problem without request bodies; a refused mark is
   identified by position only, as the server does.
7. Debug output (`-v`) prints methods, paths, status and request IDs, never headers carrying
   credentials or bodies of keyed routes.
8. **The import base text** (`GET /import-base-revisions/{id}/document`, [choice
   §17.41](persistence-api.md#17-choices-for-owner-review)) is a protected read like the
   review. Items 2, 3, 4, 6 and 7 apply to it: shown and discarded, no client-controlled
   copy, no copy-to-clipboard or download, no JSON, YAML or save form, an error repeats the
   server's problem without a body. Items 1 (inputs) and 5 (redacted renders) do not. The
   stored document is the sanitized text and can still hold a value nobody marked, so the
   view says so as the review does and treats the whole text as protected. The server answers
   any `author` for an import read from a node, a drift adoption included (the author role
   may read a node's configuration), and for a file import only the author who made it from a
   file they provided and continued its review: the clients offer the action to any `author`
   and show the server's refusal (`not-the-importer`, `import-not-reviewed`) as it comes,
   with no body. A hidden copy is read only by those of them who hold `warden`; the others
   get `copy-hidden` ([persistence and API §3.2.1](persistence-api.md#321-hiding-a-stored-copy)).
9. **A fragment revision's text** (`GET /fragment-revisions/{id}`, every role) is the server's
   sanitized text, and it can still hold a value nobody marked. The route is open to every role, so
   it is not a protected read like items 2 and 8: the clients treat it as an ordinary read under the
   accepted limit that [persistence and API §9.1](persistence-api.md#91-conventions) states, with
   the reasons and the owner's decision (ginsys/bronzeward#974). The web view that
   exists (`/fragment-revisions/{id}`, reached from a fragment's revisions list and a release's
   source rows) has these display rules, which are the web view's own. It shows the text as served
   in a text node in a `pre` (`RevisionItem`, `web/src/resources.tsx`), never parsed or rendered as markup, with
   the declared references and the embedded documents (the same component); it has no
   copy-to-clipboard button and no download, as item 4 has for a field that can hold a value nobody
   marked; it keeps the text in memory for the page only, never in browser storage; a refused read
   repeats the server's problem without a body (item 6), and item 7 holds. **The profile page and
   the profile revision page show the same text** for each fragment revision the profile pins, in
   the pinned order (`PinnedFragments`, `web/src/resources.tsx`, ginsys/bronzeward#997), under the
   same rules and the same limit: a row whose read fails shows its place in the pinned order and the reason while
   the others still show, and a profile of more than 20 pins reads the first 20 and the rest on a
   button. **Each of these three pages shows a one-line notice** that the text is sanitized by the
   server and that the server cannot promise it holds no value nobody marked, as item 8 says of the
   import base text (`SANITIZED_NOTICE`, ginsys/bronzeward#988). It is a plain paragraph above the
   text, in the reading order and not in a live region, and each `pre` names it with
   `aria-describedby`, so a reader who jumps to one document still hears it. A profile page shows it
   once above its pinned fragments, not once per row, and not when nothing is pinned. The CLI's `fragment show` is unchanged (`-o json` prints the body
   whole), as are the draft editor's and the composition views' reads of the same text: the limit
   is the same on every client.
10. **The administrator talosconfig and kubeconfig** (`POST /clusters/{id}/talosconfigs` and
    `/kubeconfigs`, [client contracts §11](client-contracts.md#11-protected-input)) are the only
    protected values a client saves for the person. The CLI writes it only to the file `--out` names; the web client only as the
    download the person pressed for. Neither shows it, copies it to the clipboard, stores it, puts it in
    an address or logs it, and where it does not reach the person the client says that a file may be out.

## 10. Action, route and role matrix

Every client action above maps to one existing route, or is a composite of them, or is a gap.
Routes are under `/api/v1` (`internal/api/routes.go:62-136`). The Roles column names a route's
floor: every role above it qualifies too ([§3](#3-roles-humans-and-automation)).

| Action (CLI) | Route | Roles | Human only | If-Match |
| --- | --- | --- | --- | --- |
| reads (`list`, `show`, `history`, `timeline`, `observations`, `act list`, `operation show`) | `GET` resource routes | any | no | no |
| machine position (web "where you are, what next" line, [§2.3](#23-import-publish-plan-approve-apply); G18) | `GET /machines/{id}/position` | any | no | no |
| `operation watch` | `GET /operations/{id}/events` (SSE) | any | no | no |
| `cluster add` | `POST /clusters` | warden; an automation token `author` and `inventory` | no | no |
| `cluster discover` | none: reads Talos nodes with the operator's talosconfig | none | no | no |
| `cluster first-key` | `POST /clusters/{id}/first-keys` | warden; a service `author` with `first-key` or `key-replacement` | no | no |
| `cluster onboard` | `POST /clusters`, `POST /machines`, `POST /clusters/{id}/first-keys`, `POST /drafts`, `POST /ingestions`, `PUT /drafts/{id}/assignments/{machine}` | warden (human) | yes | draft's |
| `cluster talosconfig` (web **Download talosconfig**; served from API revision 40, [persistence and API §3.4](persistence-api.md#34-first-keys-and-the-talos-signer)) | `POST /clusters/{id}/talosconfigs` | warden (human) | yes | no |
| `cluster kubeconfig` (web **Download kubeconfig**; served from API revision 42, [persistence and API §3.4](persistence-api.md#34-first-keys-and-the-talos-signer)) | `POST /clusters/{id}/kubeconfigs` | warden (human) | yes | no |
| `cluster delete` | `GET /clusters/{id}/deletion`, `POST /clusters/{id}/deletions` | admin (human) | yes | no |
| `cluster deletions`, `cluster deletion` (served from API revision 36, [persistence and API §3.6](persistence-api.md)) | `GET /cluster-deletions`, `GET /cluster-deletions/{id}` | any | no | no |
| `machine add` | `POST /machines` | warden; an automation token `author` and `inventory` | no | no |
| `machine set-endpoint` | `POST /machines/{id}/talos-endpoints` | warden; an automation token `author` and `inventory` | no | no |
| `machine rename` (served from API revision 10, [persistence and API §3.5](persistence-api.md#35-a-machines-name)) | `POST /machines/{id}/names` | warden; an automation token `author` and `inventory` | no | no |
| `import start` | `POST /ingestions` | warden | yes | draft's |
| `import review` | `GET /ingestions/{id}/review` | warden | yes | no |
| `import base` (web: the import base summary) | `GET /import-base-revisions/{id}` | author | yes | no |
| `import-base document` (web: Show imported configuration on the import base page, which the Open of each import entry of the draft page opens) | `GET /import-base-revisions/{id}/document` | author | yes | no |
| `import-base hide` (web: Hide this copy on the import base page; the reason must never hold the value; API revision 26) | `POST /import-base-revisions/{id}/hides` | warden | yes | no |
| `import-base thin` (web: Thin this configuration on the page of the imported configuration applied to a machine; API revision 37, [persistence and API §3.2.2](persistence-api.md#322-thinning-an-import-base)) | `PUT /drafts/{id}/import-bases/{machine}` | warden | yes | yes |
| `import mark` / `continue` / `takeover` / `abandon` | `POST /ingestions/{id}/marks` / `continuations` / `takeovers` / `abandonments` | warden | yes | no |
| `import status` | `GET /ingestions/{id}` | any | no | no |
| `draft create` | `POST /drafts` | author | no | no |
| `fragment set` / `rm`, `profile set` / `rm` (a cluster's own entry in a draft; `--base`: the published revision read, API revision 28, also on `assignment set` / `rm`) | `PUT` / `DELETE /drafts/{id}/fragments/{name}`, `/drafts/{id}/profiles/{name}` | author | no | yes |
| `fragment save` (`--contract`, `--base`, `--profile`), `profile save` (`--fragments`, `--base`); `fragment rm`, `profile rm` with `--base` and no `--draft`. A fragment's from API revision 57, a profile's from 59, with `--profile` from 61 | `PUT` / `DELETE /library/fragments/{name}`, `/library/profiles/{name}` | author; a service publisher | no | no |
| `fragment adopt`, `profile adopt` (`--remove`: the removal of an adoption; `--following`: the adoption read, API revision 30) | `PUT` / `DELETE /drafts/{id}/adoptions/{kind}/{name}` | author | no | yes |
| `fragment detach`, `profile detach` (`--following`: the adoption read, API revision 30) | `POST /drafts/{id}/adoptions/{kind}/{name}/detachments` | author | no | yes |
| `fragment list`, `profile list` (the library's names only, every page); `fragment show <name>`, `profile show <name>` (the library's current revision; `--document`: a fragment's text alone) | `GET /fragments`, `GET /profiles`, `GET /fragment-revisions/{id}`, `GET /profile-revisions/{id}` | any | no | no |
| `fragment uses`, `profile uses` (a name: the CLI finds the library entry's id in the `GET /fragments` or `GET /profiles` list, then calls the id-keyed routes; the profiles holding a fragment are listed from API revision 61) | `GET /fragments/{id}`, `GET /fragments/{id}/adoptions`, `GET /profiles/{id}/adoptions` | any | no | no |
| `draft impact` | `GET /drafts/{id}/impact` | any | no | no |
| `assignment set` / `rm` | `PUT` / `DELETE /drafts/{id}/assignments/{machine}` | author | no | yes |
| `draft discard` | `POST /drafts/{id}/discard` | author | no | yes |
| `config show` ([§5.12](#512-what-each-machine-gets-and-from-where)) | `GET /clusters/{id}/configuration` | any; the values of a machine's own settings: who may read its imported configuration | no | no |
| `config set`, `config unset`, `config leave-out`, `config attach`, `config detach` ([§5.13](#513-the-changes-that-wait)) | `POST /clusters/{id}/changes` | author | no | no |
| `changes show`, `changes undo` ([§5.13](#513-the-changes-that-wait); web: the page Changes of a cluster) | `GET /clusters/{id}/changes`, `GET /clusters/{id}/changes/comparison`, `DELETE /clusters/{id}/changes/{change}` | any to read; author to undo | no | no |
| `proposal list` / `show` (web: Share settings between machines, [§5.11](#511-sharing-settings-between-machines)) | `GET /clusters/{id}/proposals` | author | yes | no |
| `proposal accept` (web: **Accept**; makes a draft with `POST /drafts` where none is offered) | `POST /drafts/{id}/proposal-acceptances` | warden | yes | yes |
| `publish` | `POST /drafts/{id}/publications` | publisher | no | yes |
| `release review` / `provenance` | `GET /releases/{id}/machines/{m}/review` | any | no | no |
| `version list` (API revision 70; [persistence and API §3.8](persistence-api.md#38-versions)) | `GET /clusters/{id}/versions` | any | no | no |
| `version show` (API revision 72; [persistence and API §3.8](persistence-api.md#38-versions)) | `GET /clusters/{id}/versions/{release}` | any | no | no |
| `release compare` (web: the review page's **Compare with the applied configuration**; API revision 34) | `POST /releases/{id}/machines/{m}/equivalence-checks`, a `POST` that only reads | any | yes | no |
| `plan create`, `drift revert` | `POST /plans` | publisher | no | no |
| `plan cancel` | `POST /plans/{id}/cancellations` | publisher (own), else warden | no | no |
| `approve` | `POST /plans/{id}/approvals` | warden | yes | no |
| `approve` with several plans, `--cluster` or `--all`, with `--start` and an optional `--from <time> --until <time>` (web: the **Approve plans** page, with an optional start and end beside **Also start each apply**; served from API revision 44, the window from 45) | `POST /approvals`, one act, one approval for each plan, all or none; with `--start` then `POST /plans/{id}/apply-starts` for each plan, each with the same window | warden, on each plan's cluster | yes | no |
| `plan apply [--from <time> --until <time>]` (web: **Start apply** on the plan page, with an optional start and end; served from API revision 43, the window from 45) | `POST /plans/{id}/apply-starts` | warden | yes | no |
| `approval revoke` | `POST /approvals/{id}/revocations` | warden | no | no |
| `rule list` / `show` ([§5.10](#510-standing-approval-rules); web: a cluster's rule list and a rule's page, `web/src/rules.tsx:121`, `web/src/rules.tsx:256`) | `GET /approval-rules`, `/approval-rules/{id}` (API revision 23; `cmd/bronzewardctl/rules.go:403`, `cmd/bronzewardctl/rules.go:469`) | any | no | no |
| `rule create` (web: the **Write a rule** page, `web/src/rule-new.tsx:92`) | `POST /approval-rules`, after the release, revision and machine reads of [§5.10](#510-standing-approval-rules) (`cmd/bronzewardctl/rule_create.go:179`) | warden | yes | no |
| `rule revoke` (web: **Revoke rule** on a rule's page, `web/src/rules.tsx:209`) | `POST /approval-rules/{id}/revocations` (`cmd/bronzewardctl/rules.go:513`) | warden | yes | no |
| `machine freeze` | `POST /machines/{id}/freezes` | author | no | no |
| `machine unfreeze` | `POST /machines/{id}/unfreezes` | warden | no | no |
| `drift adopt` | composite: `POST /ingestions` (drift-adoption), then `publish`, `POST /plans` (adopt) | warden, then publisher, then warden | ingestion and approval | as parts |
| `recovery status` | `GET /recovery` | any | no | no |
| `recovery enter` | `POST /recovery/entries` | admin | yes | no |
| `recovery exit` | `POST /recovery/exits` | admin | yes | no |
| `recovery mark` / `release` | `POST /recovery/scopes/{machine}/marks` / `releases` | admin | yes | no |
| `recovery scope-account` | `POST /recovery/accountings` | admin | yes | no |
| `recovery account` | `POST /operations/{id}/attempts/{attempt}/accountings` | admin | yes | no |
| `recovery takeover` / `resolve` | `POST /operations/{id}/takeovers` / `resolutions` | admin | yes | no |
| `identity revoke` | `POST /identity-revocations` | admin | yes | no |
| `grant list` / `show` | `GET /grants`, `/grants/{id}` | viewer, on the whole installation | no | no |
| `grant create` / `revoke` | `POST /grants` / `POST /grants/{id}/revocations` | admin | yes | no |
| `login`, `logout`, `context` | none: client and identity provider (#253) | — | — | — |
| `whoami`, `status` (roles) | `GET /identity` | any authenticated credential, none needed | no | no |
| `status` (start mode, server settings), the version check of a command's first request in a context (not the `context use` command) | `GET /server` | any | no | no |

Every mutating route requires an `Idempotency-Key`
([persistence and API §7](persistence-api.md#7-idempotency)). Plan creation and approval, and
unfreeze, are refused by a server started for recovery, even after recovery entry
(`internal/api/routes.go:18`, `internal/api/routes.go:120-127`).

## 11. API gap audit

Gaps found against the current routes and schemas. None is invented as available above; #253
decides whether each becomes a separately refined API issue, a client-side composite or an
accepted limitation.

| ID | Gap | Journey affected | Current workaround |
| --- | --- | --- | --- |
| G1 | No identity, role or capability read; a 403 body lists only the roles the route accepts, never the caller's (`internal/api/api.go:380-392`) | showing who is signed in and which actions are allowed | served since [#277](https://github.com/ginsys/bronzeward/issues/277): `GET /identity` ([persistence and API §9.2](persistence-api.md#92-resources-and-routes)) |
| G2 | No version or compatibility read; only unauthenticated `GET /livez` (before [#278](https://github.com/ginsys/bronzeward/issues/278): `internal/server/server.go:19-21`) | client/server compatibility, context setup | served since [#278](https://github.com/ginsys/bronzeward/issues/278): `GET /server` serves the version and the API revision ([client contracts §7](client-contracts.md#7-compatibility-and-versioning)) |
| G3 | An operation does not name its ingestion, and no ingestion listing exists (G10); the ingestion names its operation (`internal/api/ingestions.go:235`), not the reverse before [#280](https://github.com/ginsys/bronzeward/issues/280) ([`internal/api/reads.go:323-328`](https://github.com/ginsys/bronzeward/blob/23c1bc2a233cbdf0916076e62016a82892107053/internal/api/reads.go#L323-L328)) | resuming an import after the client lost the 202 | served since [#280](https://github.com/ginsys/bronzeward/issues/280): an `ingest` operation's `subject` names its `ingestion` (`internal/api/reads.go:396-398`), and `GET /ingestions` lists them (G10) |
| G4 | A draft does not name its release; releases have no draft filter (`internal/api/inventory.go:349-356`, `internal/api/releases.go:215`) | "what did this draft publish?" | the publish operation's `result.release` while the client holds it; otherwise paging releases and matching `draft` (`internal/api/releases.go:50-51`), the client-side scan G9 accepts |
| G5 | No render of a draft before publication, which is planned in [ginsys/bronzeward#1731](https://github.com/ginsys/bronzeward/issues/1731); the published state is read by place ([persistence and API §3.1.2](persistence-api.md#312-reading-a-configuration-by-place)) | authors cannot see a machine's configuration before publishing | publish, then review |
| G6 | Provenance covers reference occurrences only (`internal/api/releases.go:78-100`), not "which fragment set this field" ([design §6.2](../design/Talos_Configuration_and_Machine_Management_Design.md#62-fragments-profiles-and-assignments)); for the published state, the read by place is built ([persistence and API §3.1.2](persistence-api.md#312-reading-a-configuration-by-place)) | field-origin inspector | none |
| G7 | Drift content is not served: no observed configuration or digest (`internal/api/reads.go:155-171`) | deciding adopt or revert from what changed | a drift-adoption import with review, or `talosctl` outside Bronzeward |
| G8 | Machines have no human-readable name (`internal/api/inventory.go:177-224`) | finding a machine | decided: an optional stored name, unique within its cluster, from the API revision that adds it ([persistence and API §3.5](persistence-api.md#35-a-machines-name), C9; Serge, typed 2026-11-20 11:33 CET: "A. Stored name in the API"); until it is served, and for a machine without one, the endpoint and node ID |
| G9 | No list filters on machines, plans, releases, drafts or acts (before [#280](https://github.com/ginsys/bronzeward/issues/280): [`internal/api/reads.go:78-80`](https://github.com/ginsys/bronzeward/blob/23c1bc2a233cbdf0916076e62016a82892107053/internal/api/reads.go#L78-L80); `internal/api/acts.go:72`); operations filter by `plan`, `machine`, `state`, `kind` (`internal/api/operations.go:97`); no machine timeline stream | "plans awaiting my approval", per-cluster views, following a timeline | served since [#280](https://github.com/ginsys/bronzeward/issues/280): plans by `state` and `machine` (`internal/api/plans.go:429-451`), machines by `cluster` (`internal/api/reads.go:199-218`); client-side paging for releases, drafts and acts; polling |
| G10 | No listing of ingestions: only `GET /ingestions/{id}` (before [#280](https://github.com/ginsys/bronzeward/issues/280): [`internal/api/routes.go:90`](https://github.com/ginsys/bronzeward/blob/23c1bc2a233cbdf0916076e62016a82892107053/internal/api/routes.go#L90)) | finding a paused or lapsed import | served since [#280](https://github.com/ginsys/bronzeward/issues/280): `GET /ingestions`, filtered by `state` and `machine` (`internal/api/ingestions.go:280-299`) |
| G11 | Recovery marks, releases and accountings have no list route; `GET /recovery` shows only their resulting scope states (`internal/api/recovery_exits.go:123-148`), the records themselves appear in machine timelines and acts | recovery console history | timeline |
| G12 | Browser use: no statement of CORS, origin checks or hosting of a web client | the web interface at all | #253 |
| G13 | Before [#293](https://github.com/ginsys/bronzeward/issues/293), a human session's mutation took no expected-epoch precondition: only `Idempotency-Key` and `If-Match` were checked, and the epoch was reported only in an answer. After a committed write's answer is lost and a restore removes its record, the same request with the same key executed afresh in the new epoch ([persistence and API §7.2](persistence-api.md#72-behavior)); a read before repeating left a race. An automation token was then also refused `401` in any epoch but its own, until a restore kept automation tokens ([persistence and API §10.6](persistence-api.md#106-stored-grants)) | repeating an ambiguous write ([§8](#8-states-every-view-must-handle), C5, G3, [W11](operator-experience-wireframes.md#w11-empty-withheld-error-and-offline-states)) | closed by #293: the client sends `Bronzeward-Expected-Epoch`, and a repeat whose key has no record is refused `412 epoch-mismatch` once the epoch moved ([client contracts](client-contracts.md#4-api-gap-audit) G21) |
| G14 | No read of the process's start mode (before [#278](https://github.com/ginsys/bronzeward/issues/278)): `GET /recovery` serves epoch, recovery mode, entry, exit and scopes (`internal/api/recovery_exits.go:123-129`), the headers carry only `Bronzeward-Epoch` and `Bronzeward-Recovery-Mode` (`internal/api/api.go:326-332`). A recovery start shows only in an answer: a `409 recovery-mode-active` without a `scope` member (`internal/api/api.go:242-244`, `internal/api/recovery_exits.go:211-213`), or any recovery-entry answer past the role check but its not-a-recovery-start refusal, of which its `201` and its other `409 conflict` answers carry `epoch` (`internal/api/recovery_entries.go:77`); a normal start shows in that refusal, a plain `409 conflict` with neither an `epoch` nor a `request` member (`internal/api/api.go:356-359`, `internal/api/recovery_entries.go:91-92`, `internal/api/recovery_entries.go:106-108`, `internal/api/recovery_entries.go:133-135`, `internal/api/idempotency.go:65-67`) | the recovery banner and `status` stating that plan creation, approval and unfreeze wait for a normal restart ([§5.9](#59-recovery-after-a-restore)) | the answers of those three routes: past the role check, a recovery-start refusal (no `scope` member) shows a recovery start (`internal/api/api.go:339-353`); a `409 conflict` to recovery entry shows a normal start only without `epoch` and `request` members, and the client tells it apart from the entry's other `409 conflict` answers by those members, never by status and code alone ([client contracts §8.5](client-contracts.md#85-epoch-changes)); before [#278](https://github.com/ginsys/bronzeward/issues/278), nothing showed it before one was sent, so actions could not be disabled beforehand and the banner held until the next such answer. Served since [#278](https://github.com/ginsys/bronzeward/issues/278) except before a recovery start's entry: `GET /server` serves `startMode`, and is refused as every request but the entry until the entry commits; in that window its own refusal, a `409 recovery-mode-active` without a `scope` member, shows a recovery start, as those answers do |
| G15 | Bodies carry principal identifiers only (`internal/api/acts.go:19-30`, `internal/api/releases.go:53`); `GET /principals` maps them to a subject, issuer and display name, and is served (revision 4, the display name from revision 5) | showing who published, planned, approved or entered recovery | the table and detail output and the web views resolve them with `GET /principals`, in requests of at most 100 identifiers (the CLI since ginsys/bronzeward#963, the web views since ginsys/bronzeward#970); where the read does not name it, the identifier in the CLI and, in the web views, the words client contracts A7 gives for the case, and the identifier in the streamed event lines of `operation watch` and the unknown-outcome blocks, which are no table or detail output ([client contracts](client-contracts.md#14-proposed-api-gap-issues-and-downstream-refinement) A7, [#335](https://github.com/ginsys/bronzeward/issues/335)) |
| G16 | No convergence status: a machine body serves `desired` and `applied.release` but not whether the `Desired` release's artifact digest for the machine differs from the `Applied` digest (before [#280](https://github.com/ginsys/bronzeward/issues/280): [`internal/api/reads.go:155-167`](https://github.com/ginsys/bronzeward/blob/23c1bc2a233cbdf0916076e62016a82892107053/internal/api/reads.go#L155-L167)), which is what pending convergence means ([execution and recovery §1](execution-recovery.md#1-supported-operation-and-state-values)); after an adoption the `Applied` digest is the baseline's ([execution and recovery §6.3](execution-recovery.md#63-adopt)), so equal release IDs do not rule it out | showing whether a machine still needs a plan ([§2.4](#24-desired-applied-and-observed), [§5.2](#52-inventory), [W2](operator-experience-wireframes.md#w2-machines)) | served since [#280](https://github.com/ginsys/bronzeward/issues/280): the machine's `pendingConvergence`, which serves neither digest (`internal/api/reads.go:155-171`) |
| G17 | Before a decision no route serves the settle floor, and no route serves the maximum transport deadline at all; the accounting journey needs both before a decision: `SettleFloor` defaults to 30 s and may be configured higher, `MaxTransportDeadline` is required deployment configuration with no default (`internal/config/config.go:134-135`, `internal/config/config.go:161-164`), and neither is on `GET /recovery` (`internal/api/recovery_exits.go:123-148`). After a decision, a successful accounting's entries carry `facts.settleFloor` and `facts.anchor` on the machine timeline and operation events (`internal/api/settle.go:160-161`, `internal/api/recovery_accountings.go:209-211`, `internal/api/recovery_accountings.go:230-231`). Separately, on a normal start a plan-creation refusal states the maximum at any time, before a decision too; a recovery start refuses plan creation before that check (`internal/api/plans.go:113-114`, `internal/api/routes.go:120`, `internal/api/api.go:350-352`). The scope-accounting anchor is the later of the restore stop plus that maximum and any restored unaccounted attempt's transport deadline (`internal/api/recovery_accountings.go:85-87`, `internal/api/recovery_accountings.go:143`, `internal/api/recovery_accountings.go:188-189`), so a client cannot compute it | the recovery accounting journey: when the end observation may begin ([§5.9](#59-recovery-after-a-restore), [W10](operator-experience-wireframes.md#w10-recovery-console)) | served since [#278](https://github.com/ginsys/bronzeward/issues/278): `GET /server` serves the settle floor and the maximum transport deadline, after a recovery start's entry too; the refusal text still states the floor and the point it counts from after a failed decision (`internal/api/settle.go:148-150`) |
| G18 | No read answers a machine's whole position at once. The lists the client could combine (`GET /ingestions?machine=`, `GET /plans?machine=&state=`, `GET /operations?machine=&state=`) are separate reads at the default isolation level (`internal/api/reads.go:40-57`), so an operation that moves between two of them leaves every list empty, and a committed plan says nothing of its operation (an adopt plan stays `committed` with its operation `completed`) | the "where you are, what next" line beyond the not-handed-over step ([§2.3](#23-import-publish-plan-approve-apply)), [W3](operator-experience-wireframes.md#w3-machine-detail) | served: `GET /machines/{id}/position` ([persistence and API §9.3](persistence-api.md#93-examples)) answers it from one snapshot, and the web draws the line from its `step` |
| G19 | Plans, releases and operations carry no name: a draft has a `title`, but `PlanBody`, `ReleaseBody` and `OperationBody` do not (`api/openapi.yaml`); they carry the fields a title can be built from (`draft` and `publishedAt`; `operation`, `machine` and `release`; `kind` and `subject`) | finding a release, a plan or an operation in a list; naming one in a message ([#564](https://github.com/ginsys/bronzeward/issues/564) item 1) | both clients show a title derived from those fields, the identifier kept as the stable reference ([client contracts](client-contracts.md#4-api-gap-audit) A8, G26); no API change |
| G20 | `GET /plans` filters by `state` and `machine`, not by `cluster` (`internal/api/plans.go:429-451`) | the cluster page listing its open plans ([§6](#6-web-interface)) | the cluster page lists no plans; a plan is reached from its machine and from the plan list ([client contracts](client-contracts.md#4-api-gap-audit) G27) |
| G21 | The server compares the imported configurations of a cluster and accepts a split into fragments (API revision 39); until the clients of [ginsys/bronzeward#1385](https://github.com/ginsys/bronzeward/issues/1385) nothing asked it ([persistence and API §3.2.4](persistence-api.md#324-proposing-shared-fragments)) | sharing settings between machines ([§5.11](#511-sharing-settings-between-machines)) | served: `bronzewardctl proposal list`, `show` and `accept`, and the console page "Settings your machines share"; by hand before them: read each imported configuration, write the fragments and thin the base with `import-base thin` or the page's Thin this configuration ([persistence and API §3.2.2](persistence-api.md#322-thinning-an-import-base)) |

Not gaps, by design: no client dispatch or apply route
([design §12.7](../design/Talos_Configuration_and_Machine_Management_Design.md#127-application-approval-and-dispatch-boundary));
no automation-token administration through the API
([persistence and API §10.2](persistence-api.md#102-automation-bronzeward-issued-tokens)); no
general secret browser (milestone exclusion).

## 12. Alternatives and recommendations

| ID | Choice | Options | Recommendation and reason | Status |
| --- | --- | --- | --- | --- |
| C1 | CLI vocabulary | noun-verb (`plan create`); verb-noun (`create plan`); workflow verbs only | Noun-verb plus `publish` and `approve` as top-level verbs: matches the API resources and `kubectl`/`talosctl`, keeps help discoverable, and keeps the three distinct steps as distinct words | accepted; usability unmeasured |
| C2 | Web navigation | resource tabs only; a single change wizard; machine hub plus a staged change pipeline | Hub plus pipeline: operators start from a machine's state, while publish, plan and approve stay separate pages, buttons and roles, which a wizard would blur | accepted; usability unmeasured |
| C3 | Editing | native YAML editor; forms over the Talos schema; both | Native YAML for documents and structured controls for metadata only: the design makes native Talos configuration canonical ([design §6.1](../design/Talos_Configuration_and_Machine_Management_Design.md#61-canonical-model)), and a schema form would be a second model to keep in step with every Talos version | accepted; usability unmeasured. **Amended on 28 November 2026 at 10:49 CET** by the owner's answer on the status page, "A. Yes, amend it", to the question whether to amend this choice ([configuration editing](configuration-editing.md)): the fragment editor and the imported configuration get schema-driven forms and a parsed display, display first, with the text box kept as a fallback. The measurement the status lacked is the owner's hands-on test of 27 November 2026, which found "just a text box fo json, no forms" and "not parsed forms". The recorded choice above stays as it was written |
| C4 | Protected review in the CLI | terminal pager in process; temporary file in `$EDITOR`; web-only review | Terminal pager in process; non-terminal output refused with no override; no JSON, YAML, save or export form; marks by prompt or stdin, never a client-read file. An editor leaves swap and backup files the client cannot control ([compilation §3.6](compilation.md#36-operator-review)); web-only would make the CLI unable to finish an import. It limits client-controlled persistence only and does not prevent terminal or host capture ([§9](#9-secret-handling-in-the-clients)) | accepted as [client contracts §11.3](client-contracts.md#113-cli-review) qualifies it; no standard-output export form in any case |
| C5 | Concurrency and retries | last-seen ETag; re-read then write; journal of requests | Last-seen ETag per draft, stop on 412; repeat an ambiguous write with its key only on request, for the exact request held in memory, the same principal and the same epoch ([§8](#8-states-every-view-must-handle)), an epoch the write's own transaction checks against the one the client last saw (G13, closed by #293); no body journal: re-reading before writing is a silent overwrite, and a journal would store documents and marks | accepted, within the limits of §8; any persistence across restarts is #253's |
| C6 | Names of plans, releases and operations | a stored name set at creation (API revision, a field on three bodies); a title derived from fields the body already carries; the identifier only | A derived title: it needs no API change and no new place for an operator to type a name, and an operation has no author who could name it. The cost is up to four extra reads for an operation, which both clients bound to one read per object (client contracts A8). A stored name stays open for a plan or a release if the derived title proves too weak | accepted for the specification; the implementation issues carry it; usability unmeasured |
| C7 | The cluster page | the page that exists (cluster fields, its machines with counts, its open drafts); add plans and releases; add Talos credential state | The page that exists, and no more: the plan list has no cluster filter (G20), releases are filtered in the browser (G9 of the client contracts), and credential state is [#856](https://github.com/ginsys/bronzeward/issues/856)'s. A page that read every machine's plans to show a count would cost one read per machine on every visit. Added ([#1318](https://github.com/ginsys/bronzeward/issues/1318)): a link to the cluster's standing approval rules, with no read; not taken, a list of its active rules on the page ([§5.10](#510-standing-approval-rules)). Changed ([#1352](https://github.com/ginsys/bronzeward/issues/1352)): the page takes the console page design's content ([§6](#6-web-interface)), which reads the releases and one position per machine, since the owner could not tell what to do after an import | accepted; usability unmeasured; the rules link built |
| C8 | The fragment revision view | none (reads only through the draft editor and the composition views); a read-only page with display rules; a page for authors only | A read-only page with display rules that the web view alone applies (§9 item 9): text node in a `pre`, a notice that the server cannot promise the text holds no unmarked value, no copy or download, memory only. The access rule stays every role, the limit recorded (§9 item 9); an authors-only read would break the release source rows, the draft editor and the composition views for the other roles | accepted; the access rule is the owner's, 2026-11-20 ([ginsys/bronzeward#974](https://github.com/ginsys/bronzeward/issues/974)); the notice is built on the fragment revision view and on the profile pages ([ginsys/bronzeward#988](https://github.com/ginsys/bronzeward/issues/988)) |
| C9 | A machine's name (G8) | an optional stored name in the API; labels kept by each client; a name composed from the cluster name, endpoint and node ID; the hostname read from the rendered configuration | A stored name: one fact that every operator and both clients share and that a restore keeps. Labels per client split it between devices; the composed name repeats what the tables already show beside the identifier and is no name an operator chose; the hostname has no value before a first publish and costs a read for each machine. The grammar (dot-separated labels of lowercase letters, digits and hyphen, widened from one label on 2026-11-21) keeps it a valid hostname, and a client still treats the received name as remote text (client contracts A9); it is unique within a cluster; a `warden` sets it at inventory and replaces it (client contracts A9, [persistence and API §3.5](persistence-api.md#35-a-machines-name), choice §17.43) | decided by the owner, Serge, typed 2026-11-20 11:33 CET: "A. Stored name in the API"; the name and the Talos hostname were independent, and filling the hostname from the name was left to ginsys/bronzeward#976, which compilation §6.1 has since decided: the name is the hostname where the configuration sets none |
| C10 | How a change to a shared fragment reaches a cluster (ginsys/bronzeward#1095) | a cluster picking it up at its next publication with no draft of its own naming it; one publication covering several clusters; each cluster adopting the revision in a draft of its own | Each cluster adopts in a draft of its own (owner decision, 2026-11-25 13:44 CET): the change is read in that cluster's plan before anything is applied, and one apply stays one cluster. The other two apply a change nobody in a cluster read, or widen one confirmation across clusters ([persistence and API choice §17.28](persistence-api.md#17-choices-for-owner-review)) | decided |

## 13. Usability and accessibility acceptance

**Proposed** acceptance tasks, run with synthetic data on the fixture, by participants who did
not write the clients, without the specifications, raw HTTP or a wrapper. Each task is run in
the CLI and in the web interface. A walkthrough by an agent does not count as a participant
([timeline assessment §3](../design/research/20261020-poc-timeline-assessment.md#3-criterion-verdicts-and-independent-review)).

| Task | Role | Done when | Wrong-belief probe |
| --- | --- | --- | --- |
| T1 Sign in, pick a context, say which roles you hold | any | correct context and roles stated | — |
| T2 Find the drifted machine and state its desired, applied and observed release and observation time | viewer | all four correct | "Is it healthy?" Expected: not established |
| T3 Import a machine with review, mark one unmarked secret, continue, then adopt it: assign it, publish the import draft, plan and approve the adopt | warden | import released; mark recorded; `Applied` set by the adoption | "Is the secret in the draft?" Expected: a reference only |
| T4 Change a node label for the workers and save it | author | draft entry saved | "Has any machine changed?" Expected: no |
| T5 Recover from a concurrent edit | author | other change read, own change re-applied | — |
| T6 Publish and find one machine's rendered configuration | publisher | review opened for that machine | "Are the sources the configuration?" Expected: no |
| T7 Explain an empty-looking and a redacted field in the review | publisher | each explained from the token or provenance | "Why is this empty?" Expected: answer from metadata, or "empty in the rendered review"; "empty in the source" only after reading that source revision |
| T8 Plan and approve the change; say what will change | publisher, warden | approved; change described from the diff | "Was the imported configuration changed?" Expected: only what the diff shows |
| T9 Follow the apply to completion through a disconnect | viewer | completion reported with time | — |
| T10 Freeze a drifted machine, then revert or adopt it | author to warden | drift closed as chosen | "Did detection revert it?" Expected: no |
| T11 Account a pre-restore-unaccounted scope in recovery, then mark and release it | admin | scope released with stated evidence | "Is release an approval?" Expected: no |

**Measures per task:** completed unaided (yes or no), time, number of refusals hit, help
lookups, and the answer to the probe. **Baseline friction**, counted from the current
walkthrough for T4, T6 and T8 together (its S2 and S3 sections, `docs/operator/walkthrough.md:177-243`):
14 hand-written HTTP requests, seven of them writes each with its own hand-chosen idempotency
key; four ETags captured by hand and passed as `If-Match` to four writes; one hand-repeated poll
for the publication; two `jq` extractions of a reference and its version from provenance before
the edit; and tokens for four roles. The acceptance target is proposed as: no HTTP, no hand-threaded
header, no `jq`, and every probe answered correctly by at least four of five participants. These
numbers are proposals for the owner to set, not measured results.

**User judgment points** the owner or a designated reviewer must assess, because a test cannot:
whether the status sentences in [§2.4](#24-desired-applied-and-observed) are understood as
intended; whether the approval screen shows enough to approve; whether the recovery console's
wording makes the accounting judgment clear without overstating its safety.

**Accessibility, web (proposed target WCAG 2.2 AA):** keyboard operation of every action
including the fragment editor (its fields and its text editor) and approval (2.1.1, 2.1.2);
visible focus not hidden by the header or banners (2.4.7, 2.4.11); logical focus order through the
plan evidence (2.4.3); status and operation progress announced without moving focus (4.1.3); errors identified in text at the
field (3.3.1); contrast of text and redaction badges (1.4.3, 1.4.11); reflow at 320 CSS pixels
without losing the diff (1.4.10); target size (2.5.8); colour never the only signal of
drift, freeze or failure (1.4.1). The dark theme's measured pairs and the 3 px focus ring are in
[client contracts §10.4](client-contracts.md#104-styling-and-the-content-policy). Check each with a keyboard-only pass and a screen-reader pass
on the tasks above. An automated checker or a reviewed wireframe does not establish conformance
([WCAG 2.2](https://www.w3.org/TR/WCAG22/)).

**Accessibility, CLI:** `NO_COLOR` and non-terminal output produce plain text with the same
information; no meaning is carried by colour or symbols alone; progress is line-based when not
on a terminal; `-o json` is stable for scripts and assistive tools.

## 14. Proposed refinement of the milestone tickets

This document edits no issue. Each journey stays covered by at least one implementation ticket
per client and by the validation ticket. #254 and #255 are refined against #253's contracts; any
other ticket still carrying `status/needs-refinement` is refined the same way before
implementation.

| Journey (section) | CLI | Web | API/contract | Validation |
| --- | --- | --- | --- | --- |
| Sign-in, context, roles (5.1) | [#254](https://github.com/ginsys/bronzeward/issues/254) | [#255](https://github.com/ginsys/bronzeward/issues/255) | #253: login, G1, G2 | [#263](https://github.com/ginsys/bronzeward/issues/263) T1 |
| Inventory and machine state (5.2, 2.4) | #254 | #255 | #253: G8, G9, G16 | #263 T2 |
| Protected import and review (5.3) | [#256](https://github.com/ginsys/bronzeward/issues/256) | [#257](https://github.com/ginsys/bronzeward/issues/257) | #253: review handling, G3, G10 | #263 T3 |
| Fragments, profiles, assignments (5.4) | #256 | #257 | #253: ETags, G5 | #263 T4, T5 |
| Publication, rendered review, provenance (5.5, 2.1, 2.2) | #256 | #257 | #253: G4, G6, G15 | #263 T6, T7 |
| Plan and approval (5.6) | [#258](https://github.com/ginsys/bronzeward/issues/258) | [#259](https://github.com/ginsys/bronzeward/issues/259) | #253: G9, G15 | #263 T8 |
| Operation tracking (5.7) | #258 | #259 | #253: events, epochs | #263 T9 |
| Drift (5.8) | [#260](https://github.com/ginsys/bronzeward/issues/260) | [#261](https://github.com/ginsys/bronzeward/issues/261) | #253: G7 | #263 T10 |
| Recovery (5.9) | #260 | #261 | #253: G11, G14, G15, G17 | #263 T11 |
| Packaging and documentation | [#262](https://github.com/ginsys/bronzeward/issues/262) | #262 | #253: compatibility | #263 |

Proposed changes: the web inventory ticket (#255) also carries the shared web shell (header,
banners, state catalogue of [§8](#8-states-every-view-must-handle)); and #253 records, for each
gap G1-G18, whether it becomes an API issue that natively blocks the client tickets it affects.

**Qualifications this document left to #253**, besides the gaps, and where the
[client contracts](client-contracts.md) settle them:

- the retry boundary of C5: whether the same-key repeat is offered at all (G13 closed by #293), whether any key
  or request may survive a client restart, and how an ambiguous outcome is shown after one
  ([client contracts §8.4](client-contracts.md#84-idempotency-and-ambiguous-responses), D9);
- the protected review of C4: the mechanism must be shown to keep plaintext out of argv, shell
  history, logs, editor files and caches, or be replaced
  ([client contracts §11.2](client-contracts.md#112-rules-for-both-clients),
  [§11.3](client-contracts.md#113-cli-review));
- sign-in, renewal, expiry and sign-out behind T1, and the 401, 403 and 503 states of
  [§8](#8-states-every-view-must-handle) ([client contracts §9](client-contracts.md#9-authentication),
  [§8.2](client-contracts.md#82-errors));
- hosting, origin and browser storage rules for the web client (G12)
  ([client contracts §10](client-contracts.md#10-browser-security),
  [§9.3](client-contracts.md#93-browser-sign-in), D1, D5).

## 15. Limits

- This document is accepted and partly implemented: [client contracts §15](client-contracts.md#15-assumptions-and-limits)
  names what bronzewardctl does so far. No participant has used either client; the tasks and targets in
  [§13](#13-usability-and-accessibility-acceptance) are unmeasured.
- Line references were read at `e1c8cb3` and move as code changes, except the expected-epoch
  check's, which are read with #293 applied (see the opening).
- It does not choose packaging targets. The sign-in flows, token storage and hosting are decided
  in [client contracts §13](client-contracts.md#13-alternatives-and-open-choices), and the
  implementation choices in its [§15](client-contracts.md#15-assumptions-and-limits): the CLI in
  Go, as a second binary `cmd/bronzewardctl`; the web client in TypeScript and React, built with
  Vite; and current desktop browsers as the tested targets, with mobile browsers untested.
- It does not change any role, human-only rule, route, schema or credential policy, and it does
  not decide #16, #265 or #266.
- Per-cluster role scoping, policy-based approval, `Ignore` drift and modes other than
  `no-reboot` are outside the PoC and are not designed here
  ([design §12.4](../design/Talos_Configuration_and_Machine_Management_Design.md#124-drift-policy),
  [design §13.7](../design/Talos_Configuration_and_Machine_Management_Design.md#137-poc-identity-and-approval-policy)).
