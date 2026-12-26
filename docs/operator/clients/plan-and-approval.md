# Journey: plan a release for a machine, approve it, and apply it to several

**You want** to send a published release to one machine, or to several, and to have a person
approve it first. A **plan** is one proposed action on one machine: apply a release to it, or
adopt it as it is. A warden reads the plan and approves it. For an apply plan a warden then
**starts the apply**, at once or later: until then the plan is approved and waits, and nothing
is sent. An adopt plan needs no start. The one other approval is a **standing approval rule** a
warden wrote in advance: a plan that fits one is approved as it is made and needs no start (see
"Command line, one machine" below).

**You need** the `publisher` role to create a plan and a person with the `warden` role to
approve it and to start it. One operator who holds `warden`, which includes `publisher`, can do every step. An automation token can create a plan
but cannot approve one: an approval is for a human sign-in only. The release comes from
[publication](publication.md). What happens after the approval is in
[operation tracking](operation-tracking.md). Words such as plan, approval, evidence and
self-approval are in [the word list](terms.md).

The `text` blocks on this page show the shape of the output, read from the source. This page does
not claim that a run printed them.

**Creating or approving a plan sends nothing to a machine.** A person's approval of an apply plan
waits until a warden starts the apply. After the start, or after a rule's approval, the controller
checks the plan again when it is time to send it and applies it only if every check passes.

## Command line, one machine

Create the plan for one release, one machine and one operation. Publishing already printed the
command for each machine (see [publication](publication.md)).

```bash {.bw-run .bw-db}
bronzewardctl plan create --release <release> --machine <machine> --operation apply-config
```

`<machine>` is the machine's name or its ID (see [the inventory](inventory.md)).
`--operation` is `apply-config` or `adopt`. An `apply-config` plan sends the release; its only
mode is `no-reboot`. An `adopt` plan records what the machine runs as its starting point and sends
nothing, and it takes no `--mode`, deadline or attempt flags. Leave a limit out to use the
configured default. The [reference](cli-reference.md#plan-create) lists the limits.

The command prints the plan: its state, its expiry, the machine, the release and the machine's
Desired release at creation, the assignment and any drift record, the limits, who created it, and
the **evidence**. The evidence is the validation result, a dry run (this version has none:
"Dry run: not available"), and the **diff**, the whole redacted configuration with the changed
lines marked. Where a warden [hid a stored copy](protected-import.md#a-secret-found-after-the-import-hide-the-stored-copy)
behind either side of the change, only a warden or an admin sees the diff; a publisher who is
neither, the plan's creator included, is told of the hide instead, here, on the web and in `apply`.
A new apply plan reads "It is not approved and nothing runs until a warden approves, then starts
the apply." (an adopt plan's line ends at "approves").
Read it with `plan show <plan>`, list plans with `plan list`, and stop an unwanted one with
`plan cancel <plan> --reason "<why>"`.

**A standing rule may approve the plan as it is made.** Where an approval rule fits it
([persistence and API §10.3.3](../../spec/persistence-api.md#1033-standing-approval-rules)), the
plan prints as approved, "by rule ..., written by ...", and no person is asked: the controller acts
on it when its gates allow, and sends an apply plan's release to the machine. Cancel it before that
if it is not wanted. A rule fits a worker only. After you publish another imported configuration for a
machine that already has an applied one, no rule approves its apply plans until that release or a later
one is applied, or recorded by an adoption: a person approves that one. Before you update Bronzeward, apply
or adopt such an import, because a rule can miss one that was published before the update. Where you
can do neither, because you published again after the import, the newest release is built on the applied
configuration, not on the import: read it with `bronzewardctl apply <release> --machine <machine> --diff` or
on the web apply page, and approve it there. Where a setting is missing in it, answer no instead, import and
publish again, and apply that release before you publish anything else for the cluster. `apply`, the web
apply page and "Adopt these machines" never use a rule; `plan create` and the web "Create plan" form can be
approved by one.

An approved plan can wait for another machine's hostname: the last release applied to that
machine records the Kubernetes node name this plan's release gives its own machine. `plan show`
and the machine's page then say "This plan waits." and name both machines, the node name and
what to do: apply the release for the other machine first, or give this machine another hostname.
The plan stays approved and nothing was sent. Where the page cannot show the node name it says
"This plan waits for another machine's hostname." The machine's timeline records each held start as
"The plan could not start yet: the last release applied to machine <a> records the Kubernetes node
name <n>."

```bash {.bw-run .bw-db}
bronzewardctl plan show <plan>
bronzewardctl approve <plan>
```

`approve` prints the plan again, with a prediction of the **self-approval** it will record, and
then asks:

```text
Answering y records your approval of this plan as you. Approve it? [y/N]:
```

Only `y` or `yes` sends the approval. Enter, `n` and the end of input send nothing. There is no
`--yes`, and `--no-input` refuses the command. These are guards against approving by habit
without the evidence on screen. They do not prove that a person typed the answer. The server
enforces the human-only rule: an automation token is refused, and the client says so before it
sends.

After `y` the command prints "Approved (<approval>). Recorded self-approval reasons: <reasons>."
and, for an apply plan, "Nothing is sent until a warden starts the apply: bronzewardctl --context
<context> plan apply <plan>". For an adopt plan it says the controller records the adoption without sending
anything.

**Start the apply** when you want the release sent:

```bash {.bw-run .bw-db}
bronzewardctl plan apply <plan>
```

`plan apply` prints the plan and asks:

```text
Answering y starts the apply of this plan as you. Start the apply? [y/N]:
```

It takes `y` on the same terms as `approve`, needs `warden` and a person signed in, and prints
"Apply started (approval <approval>)." A plan that waits shows "Not applied: it waits for a warden
to start the apply." and keeps its expiry: start it before then, or make a new plan.

**Start it inside a time window** with `--from` and `--until`, given together: the controller then
commits the plan only inside the window. Each is RFC 3339 (`2026-12-20T02:00:00+01:00`) or a date and
time of day in this machine's time zone (`2026-12-20 02:00`). The command shows the window in local
time and in UTC before it asks, and refuses one end alone, an end that is not after the start, a
time of day the clocks skip (the hour a spring change leaves out), and (from the server) an end in
the past or after the plan's expiry. The line that repeats a lost act names the window as UTC
instants, so it means the same in any time zone. The controller commits the plan
only while the window is open, when it reaches the plan and the plan's own checks pass; it
promises no time for that, and a busy controller can miss the whole window. A plan it did not
commit before the window passed is not committed: `plan show` then says so, and the way on is a
new plan. The window bounds the commitment, not the send: once the plan is committed, its
attempts go on under their own checks (a cancellation or a revoked approval can still stop them)
and can finish a few minutes past the end of the window. A window
cannot be changed. To change one that has not
opened, revoke the plan's approval first (`bronzewardctl approval revoke <approval> --reason <text>`),
then make, approve and start a new plan; otherwise the old plan is still eligible for commitment when its window opens.
A server of API revision 44 does not take a window: both clients refuse one before sending anything, and a start with no window still works on it. A flag given with an empty value is refused, never read as no window. `apply` and `approve --start`
take the same two flags and give every start in the act the same window; `approve` refuses them
without `--start`. Where the answer to a start is lost, the line the command prints to repeat it
carries the window as the same UTC instants, so the repeat asks for the window typed first and
never for an apply with no window.

**Self-approval is allowed and marked.** If you created the plan, published the release, or wrote
a fragment, profile or assignment revision in it, the approval records that reason (`created-plan`,
`published`, `authored-change`, `authored-reused`). A reason for automation you own
(`owned-automation`) or for the import base cannot be predicted before you approve, so the
prediction never shows you as clear of it.

## Command line, several machines

`apply` makes one apply-config plan for each machine you choose, shows every change when you pass
`--diff` (without it, only the number of lines of each change), and asks one question for all of
them.

Name the machines:

```bash {.bw-run .bw-db}
bronzewardctl apply <release> --machine <machine>,<machine> --diff
```

Or choose every machine of the release:

```bash {.bw-run .bw-db}
bronzewardctl apply <release> --all --diff
```

Each machine is named by name or ID. `--diff` prints each plan's change. The command prints, for
each machine, its role, its profiles, its plan with its expiry, and whether this command made the
plan or somebody else prepared it. A plan somebody prepared and that is ready is reused, never
made twice. A plan already approved that waits for its start is marked "(approved, waits to
start)". It then asks:

```text
Answering y records your approval of the 2 plans listed as you and starts their apply. Approve and start them? [y/N]:
```

`y` approves every plan listed, each by its own approval, starts the apply of each, and prints one
line per machine. A plan already approved and waiting for its start is listed as such and is only
started. A refusal for one machine leaves the others approved and started, and the command exits
non-zero; where a plan was approved and its start refused, the line says that the
approval was recorded and names `plan show <plan>`, which reads where the plan stands. Enter, `n` and the end of input approve and start nothing, and the plans this
command made are cancelled, except one somebody else approved meanwhile. `-o json` and
`-o yaml` are not offered, since the command asks a person a question.

The command leaves a machine out, with its reason, and never approves it unseen:

| Reason printed | What to do |
|---|---|
| "applied: this release is what the machine runs" | Nothing to do. |
| "approved already: the controller sends it when its gates allow" | Wait; follow it in [operation tracking](operation-tracking.md). |
| "This plan waits. The last release applied to machine <a> records the Kubernetes node name <n>, and this release gives the same name to machine <b>. ..." | Nothing was sent. Apply the release for machine <a> first, or give machine <b> another hostname. |
| "applying: its operation is in progress" | Wait. |
| "stopped: the machine is frozen; a warden can unfreeze it" | A warden unfreezes the machine first. |
| "stopped: the machine changed since Bronzeward last verified it; decide on the drift first" | Decide on it in [the drift journey](drift.md). |
| "stopped: an operation on this machine is unresolved; open it with bronzewardctl --context <context> operation list" | Read the operation. After a restore, [recovery](recovery-after-restore.md) settles it. |
| "stopped: the plan waiting for this machine is not an apply plan; open it with bronzewardctl --context <context> plan show <plan>" | Decide that plan on its own. |
| "stopped: the change of its plan cannot be shown ... it is left out" | The command says why: "one of the two releases has no redacted form, and nothing will make it readable", "one of the two configurations does not parse or holds an alias, and nothing will make it readable", "the machine still runs the configuration read from the node, so there is nothing to compare; later changes may be shown once its first apply has converged", or that a warden hid a stored copy. A server that does not say (an older one) leaves the general words: the configuration could not be redacted, or the machine holds a configuration other than the one Bronzeward last applied. A plan somebody else prepared stays: read it with `plan show` and approve it alone with `approve` (and start it with `plan apply`), or leave the machine out. A plan this command made is cancelled: make a new one with `plan create`, approve it and start it, or leave the machine out. |
| "stopped: the change of its plan could not be read (<reason>), so it is left out" | Try again; read the plan with `plan show`. |
| "stopped: its plan overwrites the drifted configuration of drift record <n>, which no reviewer has seen; it is left out." | The plan is bound to a drift record. A plan somebody else prepared stays: approve it alone with `approve`, or leave the machine out. A plan this command made is cancelled: make a new one with `plan create`, or leave the machine out. The drift record is in [the drift journey](drift.md). |
| "not a machine of release <release>: <names>; nothing was sent" | A name you gave is not covered by this release. |

If you choose a control plane machine, the command says: "A control plane machine is chosen.
Applying to a control plane machine was not covered by this version's acceptance tests. The server
does not refuse it, machines are applied one at a time, and you decide." The controller applies
one machine of a cluster at a time, in an order it does not promise.

## Approve the plans of several clusters in one act

**You want** to read the proposed plans of more than one cluster together and approve them with one
answer. **You need** `warden` on each cluster the plans belong to, or `admin`, and a person's
sign-in. This is for plans that exist already: `apply` above makes plans for one release, and this
approves plans that anybody made.

**Command line.** `approve` takes several plans, the clusters you choose, or every cluster where you
hold `warden`:

```text
bronzewardctl approve <plan> <plan> <plan>
bronzewardctl approve --cluster <cluster>,<cluster>
bronzewardctl approve --all
bronzewardctl approve --all --start
```

A cluster is named by name or ID. With `--cluster` or `--all` the command lists the proposed plans of
those clusters. It shows each plan on standard error as `approve` shows one plan: what it changes, the
predicted self-approval and, for a plan that overwrites a drifted configuration, the line that says so.
Then it asks one question:

```text
Answering y records your approval of these 3 plans as you, in one act. Approve them? [y/N]:
```

Only `y` or `yes` sends. Enter, `n` and the end of input send nothing. One approval is recorded for
each plan, all in one act, so the audit trail (`act list`, action `plan.approve-many`) shows that
they were given together. Only the plans shown are sent: a plan made or changed after the list was
read is not approved, and a plan that can no longer be approved is named in the refusal. One act
approves at most 200 plans: with more listed, the command sends nothing and tells you to name the
plans or choose fewer clusters.

**All or none.** If one plan cannot be approved (it expired, was cancelled, was approved already, is
from another epoch, or you lack `warden` on its cluster), the server approves none of them and
answers with each plan it refused, and the command prints one line for each: the plan, the reason
and, where the answer gives them, its cluster and machine (only for a plan you may read) and the
state it reads as. Nothing is half done. Run the command again after
you read that plan. If the answer was lost, the line the command prints to repeat the act names the
plans it sent, also when you chose them with `--all` or `--cluster`, and carries `--together`, which
keeps an act of one plan on the route of acts. Run as printed, it sends those
plans again although they may read approved by now, and the server answers from its record, or
refuses (`idempotency-key-reused`) when the list is not the one the key was used for. If the first
attempt never committed, the repeat approves the plans for the first time. Read
`plan show <plan>` for each plan, then run the command again.

**A change you cannot see is left out.** A plan whose change cannot be shown, such as the first
apply to a machine over the configuration read from the node, or whose change a warden hid, is
listed as left out, with its reason, and is not sent. Approve it on its own: `approve <plan>` shows
the same warning as before and asks. This is the command's rule, not the server's: the server
accepts an approval of such a plan, so a client that is not this one can send it.

**Also start the apply.** `--start` sends one `plan apply` request for each approved apply plan
after the act, so the same answer both approves and starts. An adoption sends nothing, so it has no
start. If the answer to the act is lost, nothing is started: `plan show <plan>` reads each plan's
state, and `plan apply <plan>` starts one that is approved.

**Web client.** The page **Approve plans**, under Work, lists the proposed plans of the clusters you
read, grouped by cluster, each unticked, each with what it changes shown under it. A plan you cannot approve is listed and cannot be ticked,
with the reason beside it. So is a plan whose change cannot be shown (a first apply over a
configuration read from the node, or a hidden change): approve it on its own plan page, with the
warning that page already shows. A plan that overwrites a drifted
configuration says so. Tick the plans, tick **Also start each apply** if you want the start, give the
start and end fields (in your time zone) if the controller is to commit each apply only inside a
window (a send begun just before the end can finish after it), and press
**Approve N plans**. The page then lists each approval with its recorded self-approval reasons, or,
when the server refused, each plan it refused and that none was approved. A window the fields do not
make (one end only, an end not after the start, or a time the clocks skip) is refused before the act, so nothing is approved.
A window the server refuses (an end in the past or after a plan's expiry) shows per plan after the approval, which stands: start it again with a window that holds.
If you leave the page (for example while a lost answer to the approval is repeated) and a start is then refused or left unknown, the refusal shows as a notice at the top of every page instead, naming the plan by its machine, until you dismiss it. **Show current state** opens the plan, where you can start it again.
After an act the plans it approved leave the list, so a later act cannot tick one again. One act
takes at most 200 plans: with more ticked, the button stays off and the page says so.

## Standing approval rules, command line

A **standing approval rule** approves a fitting plan as it is made, with no person looking at it.
Writing and revoking one take the `warden` role and a person signed in; any role reads rules. The
web client writes, lists, shows and revokes rules (below).

In the web client, a cluster's page links **Standing approval rules**: the cluster's list, with a
filter by state. A row's ▸ opens the rule's page, which shows the approved content by name and, while
the rule has no recorded end, a reason field and **Revoke rule** under the sentence that says what
the revocation records. Where a plan or a machine's timeline says "approved by rule …", the word
"rule" opens that page.

**Write a rule**, on the list, opens the form. Choose the plan kind, and the machines: every worker,
or ticked workers by hostname. The page offers what the cluster's newest release, or another you
pick, composes for those machines, with nothing ticked. Tick the profile and fragment revisions one
by one, or with **Tick all that** *machine* **composes** or **Tick all listed**; a profile's tick
does not tick the fragments it pins. Under the list the page says for each machine whether this
release composes only ticked revisions for it. Set the number of days (7 unless changed, at most 30)
and a reason, read the sentence of what the rule records, and press **Write rule**. Only revisions
that are listed and ticked are sent. While a read of what the release composes has failed, the press
stays off.

**A window for the rule.** A rule for an apply can carry a daily window, so that the plans it
approves are committed only inside it. On the form, tick **Commit the plans it approves only inside a
daily window**, give the two times of day and a time zone (it starts as your browser's; the server
refuses a name it does not know). A close time before the open time crosses midnight. A plan the
rule approves outside the window waits for the next opening, and is never sent when none opens before the plan or
the rule expires. The window bounds the commitment, not the send: a plan committed inside it is sent at once, even if the window closes
while it is sent, and a busy controller can miss an occurrence, in which case the plan waits for the next while the plan and the rule last. A window cannot be changed: revoke
the rule and write another. A plan a windowed rule approved has no start for you to give: its page says when the
rule's window opens, and that to send it another way you revoke its approval or the rule, then make a plan no rule approves (the
apply page, or `bronzewardctl apply`), then approve it and start it. A server below
API revision 46 refuses a window, before anything is sent. An adoption rule takes none.

On the command line:

```text
bronzewardctl rule create --cluster <cluster> --operation apply-config --machine <machine>,<machine> \
    --composed-by all --reason "<why>"
bronzewardctl rule list --cluster <cluster>
bronzewardctl rule show <rule>
bronzewardctl rule revoke <rule> --reason "<why>"
```

A rule names workers only: `--machine` names them, `--all-workers` takes every worker, one added
later included. Its content is a list of profile and fragment revisions. `--composed-by` takes all
that a release composes for the machines you name (`all` for every machine of the rule); `--profile`
and `--fragment` pick revisions by name or ID, and a profile picked that way does not add the
fragments it pins. The release is the cluster's newest unless `--release` names one. The rule lasts
seven days unless `--expires-in` says otherwise, at most 30 days (`720h`). `--window-from`,
`--window-until` and `--window-zone`, given together, give an apply rule its daily window, for
example `--window-from 22:00 --window-until 04:00 --window-zone Europe/Brussels`; `rule list` and
`rule show` print it, and a rule with none sends at once.

Before it writes, `rule create` prints the content and what the rule will approve, then asks. Where
it reads the content from a release (`--composed-by`, or a name), it also prints, for each machine,
whether that release composes only listed revisions for it; with every revision given by ID it reads
no release and prints no such line.

```text
Answering y writes it. Write it? [y/N]:
```

Only `y` or `yes` writes the rule. There is no `--yes`, and `--no-input` refuses. `rule revoke`
shows the rule and what its end records, then asks "Revoke it? [y/N]:" on the same terms. A revoked
rule approves no further plan. A plan it approved since the last recovery and not yet committed can
no longer run. A committed operation is not stopped, and a plan a person approved after a recovery is
not affected. The [reference](cli-reference.md#rule-create) lists the flags,
and [operator experience §5.10](../../spec/operator-experience.md#510-standing-approval-rules) the
rest.

## Web client

**One plan.** The release page lists its machines, each with a **Read it** link to its rendered
configuration.
Under "Next step" on that rendered page, **Plan adopt** or **Plan apply** opens the plan form and
sends nothing.

<!-- bw-web-steps: plan-and-approval-1 -->

1. In the form "Create plan", choose the operation: "apply-config (send this release, mode
   no-reboot)" or "adopt (records what the machine runs; sends nothing to it)". Leave a limit
   blank to use the default.
2. Press **Create plan**. It needs `publisher`. The plan page shows the plan's state and its next
   step, then what changes (the diff, or that a warden hid the stored copy behind it), its checks
   and its details.
3. As a warden, read the plan page. Above the one **Approve** button it says: "Pressing
   Approve records your approval of this plan." and what the controller does next, and "Approval is
   for a human sign-in only." No field asks you to type anything back. Press **Approve**.
4. An approved apply plan waits and sends nothing. Its page has a panel with one **Start apply**
   button under "This plan is approved. Pressing Start apply tells Bronzeward to apply it now."
   It needs `warden` and a person signed in. After the press the page's details name who started
   the apply, and when. Leave both fields empty to apply now. To have the controller commit the plan
   only inside a window, fill both "Apply from" and "until" before the press (your time zone; the
   end is in the future and no later than the plan's expiry); the answer and the plan page then say
   the window in your time zone and in UTC. A time the clocks skip (the hour a spring change leaves
   out) is refused, not moved, and so is a time typed only in part. A window cannot be changed: to change one that has not opened, revoke the plan's approval first, then make, approve
   and start a new plan, or the old plan is still eligible for commitment when its window opens. A plan whose window
   closed before it was committed is not committed, and its page offers **Create a new plan**. The
   window bounds the commitment, not the send: once the plan is committed, its attempts go on
   under their own checks (a cancellation can still stop them) and can finish a few minutes past
   the end, and a busy controller can miss the whole window.
5. **Cancel plan** takes a reason of 1 to 1024 bytes. After the controller commits a plan,
   cancelling ends the operation only while no attempt is recorded.

**Where a plan stands.** The **Plans** list groups plans as **Needs you** (proposed, approved and
waiting for its start, or approved in an earlier epoch and so to be approved again),
**Waiting for Bronzeward** (approved and started, or
committed with an operation still running or unresolved), **Ran** (committed with an operation that
ended, with its result) and **Will not run** (revoked, cancelled or expired). The counts above the
table filter the groups, and count the plans shown. A plan whose state could not be read is under
**Not read**, with no step named. The page of a plan whose operation completed says "Nothing is left
to do." The page of one whose operation was rejected, failed or cancelled says what happened and
offers **Create a new plan**. Neither offers **Cancel plan** or **Revoke approval** once the
operation has ended; the API and the command line still accept both. The time beside a plan that
ran is when it was committed, not when it finished: no read serves that.

**Several machines.** On the release page choose **Apply to machines**.

<!-- bw-web-steps: plan-and-approval-2 -->

1. Tick the machines to change. None is chosen for you. Each line shows the machine's name, its
   role and its profiles, and where it stands for this release: "Not applied yet.", "Adopted." with
   what the release is against what was read from the machine (adopting sent nothing; if every machine
   reads so, the page says to apply only when you want this release on the machines), "A plan is
   ready. It is not approved.", "Approved. It waits for a warden to start the apply.", "Approved. It waits behind another
   machine's apply", "This plan waits for another machine's
   hostname.", "Applying:
   the operation is in progress.", "Applied: this release is what the machine runs." or a
   "Stopped:" line with its reason.
2. Press **Show apply**. It needs `publisher` and makes one plan for each machine you ticked. The
   page lists each plan's change, or that a warden hid the stored copy behind it from a reader who
   is not a warden. A publisher can prepare the plans, and a warden, whose roles
   include publisher, then presses Apply on the same plans.
3. Read the changes, then press **Apply**. It needs `warden`. The sentence above it says that
   pressing Apply records your approval of each plan shown and starts its apply (a plan already
   approved is only started), and what the controller does next.
   The page carries on past a machine the server refuses and says so on that machine's line.
4. **Apply** stays off while any plan's change is unread, bound to a drift record, or withheld by
   the server. The page names that plan, says why the change cannot be shown (no redacted form of
   a release, a configuration that does not parse or holds an alias, a machine that still runs the
   configuration read from the node, or a copy a warden hid) and links to it. Open it, read it, and approve it there
   one plan at a time, or untick the machine. A plan the page made and you did not approve is
   cancelled when you untick its machine or leave the page, with one exception: a plan the page
   handed over to you because its change is withheld or bound to a drift record stays either way.
   Cancel it on its own page with **Cancel plan** if you do not want it. A plan you pressed Apply
   for is never cancelled, and neither is one somebody else approved meanwhile.

**A release that moved a shared name.** Above the machines, the page lists each shared fragment or
profile whose adoption the release moved, from the revision before to the one after, and the
machines of this cluster it reaches. It also names the other clusters still on an older revision,
for information only: this page chooses, plans and approves nothing for them, because one apply is
for one cluster. Each of those clusters reads the change in its own plan.

**Adopting a draft's machines.** The Publish step of an open draft that holds the import of a machine with no
Applied configuration has a panel
"Adopt these machines" with one button of the same name, on the draft's **Publish** step. The button is filled while the draft is open, because
adopting comes before publishing a draft that holds an import, and outlined once the draft is published. The sentence above it reads: "Adopting
records what each machine runs as its starting point. This adds an assignment that selects nothing
for each machine that has none, publishes the draft, then creates an adopt plan for each machine
and approves each plan as you, recorded as your own approval. It sends nothing to any machine. A
change you apply later keeps its own plan and approval." The button needs the warden role, which
includes author and publisher; without it the page says "Needs the warden role. The separate steps stay:
publish this draft, then on each machine's release page plan the adopt, then approve each plan."
It acts only on a machine with no Applied configuration; a machine that has one is left, and the
line says "Left as it is: this machine already has an applied configuration, so its changes keep
their own steps." If the draft editor holds text you have not saved, the press sends nothing and
says so. A second press after a closed page continues from the recorded state and repeats no step.
The import journey that leads to it is in [import and adopt](protected-import.md).

**After adopting.** The pages read "Adopted" and offer the cluster's page as the next step. Apply stays on the
release page as an outlined button. A draft that only splits imports of adopted machines into shared parts is
published with **Publish this draft**; it offers no Adopt. Its release reads "not applied yet" and offers Apply.

**The plan list.** The page **Plans** lists plans with their state, machine, operation and release.

![The Plans page of the web client, signed in with the author, publisher and approver roles. The
table lists two plans, "Adopt of 10.55.0.2 to S1 import" and "Adopt of 10.55.0.3 to S1 import", each
in state "committed", with operation "adopt", created 24 Nov 2026, 06:40 and expiring 25 Nov 2026,
06:40. Taken on the participant fixture at revision 454b5609, with synthetic names.](images/plan-and-approval-1.png)

This screenshot shows the list with two committed adopt plans. It does not show a plan that waits
for approval, the **Approve** button or a diff: no screenshot of those states was taken. It was
taken on 30 November 2026 or earlier, before the role ladder, so its header shows the earlier role
names; the header now lists `viewer`, `author`, `publisher` and `warden` for such a person.

## What can go wrong

| What you see | Why, and what to do |
|---|---|
| `Needs one of the roles [publisher warden admin].` or `[warden admin]`, and `You are signed in as ...` | You lack the role for that step. Ask for it. |
| "This needs a person signed in, not an automation token." | An approval needs a human sign-in. Sign in as a person. |
| "Plan the machine's Desired release instead: bronzewardctl plan create ..." | The release is not the machine's Desired release. Plan the one named. |
| "The machine has no Desired release: publish a release that covers it first." | Publish first. |
| "Adopt the machine with an adopt plan, which records what the machine runs as its starting point and sends nothing: ..." | The machine has no Applied configuration; adopt before you apply. |
| "Add an assignment for the machine to a draft, one that selects nothing is enough: bronzewardctl assignment set <machine> --draft <draft> --none. Publish that draft, then plan the release it makes." | The machine has no assignment. See [editing](editing.md). |
| "Publish a release from the machine's current assignment, then plan that release." | The assignment moved after the release was made. |
| "Expired: it can no longer be approved or committed. Create a new plan: ..." | The plan passed its expiry. Create a new one. Likewise after "Cancelled" and "Revoked". |
| "This approval is from before the last recovery entry and authorizes nothing; a warden may approve again" | The installation was restored after the approval. A warden approves again. |
| "stopped: the answer is not y or yes; nothing was sent" | You answered something else. Nothing happened; run the command again. |
| "approve asks for your y, which --no-input forbids; nothing was sent" | Run it without `--no-input`. |
| "the epoch changed while the plans were read, so nothing was approved; run apply again" | The installation was restored while `apply` read. Run it again. |
| "approve takes plans, or --cluster <a,b>, or --all, one of them; nothing was sent" | Give plans, or `--cluster`, or `--all`. |
| "no plan can be approved in this act; nothing was sent" | Every plan listed was left out. Read each reason. |
| The server refuses the act and names plans with `forbidden`, `not-found` or `conflict` | None was approved. Read the plans named, then run the command again without them. |
| "Not approved: the apply page was left or its selection changed." | The web page cancelled a plan it made and you did not approve. |
| "Nothing was approved for this machine. Press Show apply to read where it stands now: a plan that changed or expired is made again." | The server refused that machine. Press Show apply again. |

## What the result does and does not show

- A created plan shows that the server accepted it and validated the release for that machine. It
  shows nothing about the machine.
- An approval records who approved which plan, with any self-approval reasons. It starts no
  operation and does not show that the machine will accept the configuration.
- The controller applies a plan only if its own checks pass when it sends it. A plan that is still
  proposed or approved at the time shown for it expires then. Whether it was applied is read in
  [operation tracking](operation-tracking.md).
- The revert of a drifted configuration has an extra approval line that says the approver
  approves overwriting a configuration nobody reviewed. That belongs to [the drift journey](drift.md).

Next: [follow the operation the controller makes from the approved plan](operation-tracking.md). A release you still
need to make is in [publication](publication.md).
