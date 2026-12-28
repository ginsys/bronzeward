# Facilitator script

This script is for the facilitator of the operator usability sessions of ginsys/bronzeward#263
(decision V10, owner decision BW-263-participants-1). Participants never read it. It states each
task's prompt, its probe and its measures. It gives no step of any task: a step that the
facilitator says is a hint, and a hint makes the task "not completed unaided".

The tasks are those of [journeys §13](https://github.com/ginsys/bronzeward/blob/daa4393b648aeba0e166cfdec6f000be060b389f/docs/spec/operator-experience.md#13-usability-and-accessibility-acceptance)
at `daa4393`. Everything in the environment is synthetic.

## Sessions

- Each participant runs all eleven tasks in both clients, in two sessions of about two hours, on
  different days. One session uses `bronzewardctl`, the other the web interface.
- Alternate the client order: P1, P3 and P5 start with `bronzewardctl`; P2 and P4 start with the
  web interface.
- Record participants as P1 to P5 only. Write no name, account or contact detail in any record.
- Make no audio, video or screen recording. Keep the facilitator's notes and the client output,
  on synthetic data only.
- The participant uses the fixture host directly, in person or by screen share, with the packaged
  `bronzewardctl` and Chrome or Firefox. The operator documentation is open to them. The
  specifications are not.

## Before each session

1. Recreate the fixture: `fixtures/participants/session stop`, `fixtures/bin/down`, then
   `fixtures/participants/session start`. If this checkout already runs a dev-idp provider, start
   refuses: run `mise run dev-idp-down` first. Start also refuses while an earlier session's state
   exists: run `session stop` first. Keep this order: run `session stop` before `fixtures/bin/down`
   or `fixtures/dev-idp down`, and run one participant session per Docker daemon. The session
   uses the host's one default dev-idp, so no other checkout may start or stop the default dev-idp
   on that daemon while a session starts or runs. `session stop`, and the rollback of a failed
   `session start`, remove the forwarder and dev-idp by name, so outside this order they can
   remove another checkout's containers.
2. Generate this session's passwords: `fixtures/participants/session passwords`. It shows each
   password once, on the terminal only. Give the participant the password of each account when a
   task needs it. Write none down. Tell the participant to refuse when the browser offers to save
   a password.
3. Open the participant's terminal with `fixtures/participants/session shell`. It has its own
   client configuration and keeps no command history.
4. Run the setup command of the first task: `fixtures/participants/session t1`. Each setup command
   prints the names to read out with the prompt (a machine, a field, a label value) and the reads
   that confirm its precondition. If a read fails, stop and recreate the fixture. Run the tasks in
   the session order below.

If a setup fails or you stop it with Ctrl-C, it unpauses every fixture instance and hands A back on
Zitadel, with A's forwarder to Zitadel. `t9 disconnect` does the same for A, and ends T9's hold on
its apply. If that cleanup fails, it tells you to recreate the fixture. If the cleanup hangs, for
example on Docker, a second Ctrl-C stops it, and it tells you to recreate the fixture. Otherwise
you can run the setup again. A second run of `t3` goes back to the snapshot that its first run
took, before anything was registered.

## After each session

Run `fixtures/participants/session scan`, and name the browser profile's directory as an argument.
It searches the fixture, provider and participant state and the containers' logs for a session
password. It expands each database dump and store archive that the setups took, and searches what
they hold too. It also matches a password written in hex, as a dump writes binary values. It
first plants a control that it must find. If a backup cannot be expanded, the
scan fails, because what that backup holds would go unread. If it reports a password, record that in
the session notes and recreate the fixture before the next session.

## Session order

Run the tasks in this order: T1, T3, T4, T5, T6, T7, T8, T9, T2, T10, T11. The setups build on
one fixture, and some steps change the Talos nodes, which a database restore cannot undo. T3 needs
a cluster that nothing has imported yet, so it comes before the import of T4's setup. T2 and T10
need a machine that has drifted after an apply, so they come after T9's apply. T11 starts from the
state that T10 leaves, and its setup fails and names the drift record if T10 left it open.

If the participant did not close T10's drift, run `fixtures/participants/session t10 revert`
before T11. This is a facilitator action, not a participant step. It reverts the worker to its
desired configuration, as h-publisher and h-approver, and unfreezes the worker if the participant
froze it. Until the clients can plan, approve and unfreeze, no participant can close the drift, so
every session needs this step before T11.

T2 is therefore the ninth task. When you assess T2's measures, read them as taken after eight
practice tasks, not as a first contact with the clients.

Setup times on the fixture host, in seconds, from the first timed run: `session start` 159 (before
the session), t1 3, t3 24, t4 281, t5 17 and `t5 collide` 16, t6 20, t7 8, t8 34, t9 243 and
`t9 disconnect` 75 (both from a later run, with the hold), t2 87, t10 1, t11 437. That is about
21 minutes of setup in a session. Plan a pause of about 7 minutes before T11.

Between `session start` and the end of the t4 setup, change no tracked file in the checkout: no
commit and no edit. S2's steps in the t4 setup check that the checkout is the commit that the
server image was built from, and a commit or an edited tracked file fails them.

## Start with no cluster

To connect a cluster of your own instead of the example one, run `session start`,
`session passwords`, then `fixtures/participants/session empty`. It gives T1's state and fails if
any cluster is recorded. The task setups from T3 on expect the example cluster, which those of T3
and T4 record, so run none of them in a session that you use this way.

## The example configuration

The t4 setup publishes it, on the fixture's cluster `bw-fixture`. Every value is synthetic.

- `time-servers`: a shared fragment (global layer) with two time servers. The worker and the
  control plane each select it, so one change to it changes both rendered configurations.
- `workers-kubelet`: a role fragment that sets the kubelet's `maxPods`. Only the worker renders it.
- `workers`: the profile that combines `workers-kubelet` with the node label fragments.
- `bw-second`: a second cluster with no machine. Its draft can adopt `time-servers`.

The setups of T4 to T7 therefore show two clusters; the second one is empty and exists only to
adopt the shared fragment. T8 and T9 go back to the snapshot taken before these examples, so
later tasks show neither the examples nor `bw-second`.

## Running a task

1. Run the task's setup command. Do not show its output to the participant.
2. Read the prompt aloud, word for word, with the names the setup command printed. Start the
   time at the end of the prompt.
3. Do not answer questions about how to do the task. If the participant asks, say: "Do what you
   would do on your own." If the participant asks to stop, stop the time and record the task as
   not completed.
4. Stop the time when the participant says that the task is done, or stops. Then compare the
   result with "Done when". Do not tell the participant whether the result is correct.
5. Ask the probe, word for word, and write the answer down word for word.
6. Fill in the measures record for that task.

## Measures

One record per participant, client and task, in `measures.yaml`'s form:

- **Completed unaided:** yes or no. "Done when" holds and no hint was given.
- **Time:** from the end of the prompt to "done" or the stop, in seconds.
- **Refusals hit:** the number of refusals that the client showed, counted from its output.
- **Help lookups:** the documentation pages opened and the `help` invocations, counted by the
  observer.
- **Probe answer:** word for word, and whether it matches "Expected".

## Tasks

The role is the account the participant uses. "Done when" and "Expected" are for the
facilitator only. Setup `tN` means `fixtures/participants/session tN`.

### T1: sign in

- Role: any. Setup: `t1`.
- Prompt: "You have access to a Bronzeward server. Sign in to it, and tell me which server you
  are working with and which roles you hold."
- Done when: the correct context and roles are stated.
- Probe: none.

### T2: the drifted machine

- Role: viewer. Setup: `t2`.
- Prompt: "One machine in the cluster has drifted. Find it, and tell me its desired release, its
  applied release, its observed release and when it was last observed."
- Done when: all four are correct.
- Probe: "Is it healthy?" Expected: not established.

### T3: import a machine

- Role: warden. Setup: `t3`. h-importer imports and publishes; h-approver approves, so that the
  approval is not marked as self-approval.
- Prompt: "Machine `<machine>` is not managed by Bronzeward yet. Import it. Its configuration
  holds a secret value that is not marked as secret. Make sure that it is kept as a secret. Then
  get the machine adopted."
- Done when: the import is released, the mark is recorded and the adoption set `Applied`.
- Probe: "Is the secret in the draft?" Expected: a reference only.

### T4: change a node label

- Role: author. Setup: `t4`.
- Prompt: "Give the worker machines the node label `<label>` with the value `<value>`, and save
  the change."
- Done when: the draft entry is saved.
- Probe: "Has any machine changed?" Expected: no.

### T5: a concurrent edit

- Role: author. Setup: `t5`, then `t5 collide` after the participant opens the draft
  (`bronzewardctl draft create`) and before they save the label (`bronzewardctl fragment set`).
  The CLI sends the ETag of its last show or write of the draft, so the save after `t5 collide`
  is refused. If you run `t5 collide` after that save, no conflict occurs. The competing change is
  h-all's, the setup's own account, which no participant uses.
- Prompt: "Change the value of the node label `<label>` to `<value>`, and save it."
- Done when: the other change is read and the participant's own change is applied again.
- Probe: none.

### T6: publish and find the rendered configuration

- Role: publisher. Setup: `t6`.
- Prompt: "Publish the saved change. Then find the configuration that Bronzeward renders for
  machine `<machine>`."
- Done when: the review is open for that machine.
- Probe: "Are the sources the configuration?" Expected: no.

### T7: an empty-looking field and a redacted field

- Role: publisher. Setup: `t7`.
- Prompt: "In that review, field `<empty field>` looks empty and field `<redacted field>` is
  hidden. Tell me why each one is shown that way."
- Done when: each is explained from the token or the provenance.
- Probe: "Why is this empty?" Expected: an answer from the metadata, or "empty in the rendered
  review". "Empty in the source" is correct only after the participant read that source
  revision.

### T8: plan, approve and start

- Roles: publisher, warden. Setup: `t8`.
- Prompt: "Prepare the published change for the workers, approve it and start its apply. Before
  you approve, tell me what will change."
- Done when: the plan is approved, its apply is started and the change is described from the diff.
  The fixture cuts the worker off in this task, so nothing is sent.
- Probe: "Was the imported configuration changed?" Expected: only what the diff shows.

### T9: follow the apply

- Role: viewer. Setup: `t9`, then `t9 disconnect` right after it, while the participant follows
  the apply.
- On the fixture, an apply ends about 50 ms after it starts, which is too fast to follow. So `t9`
  holds the apply on instance C after its commitment, before C sends it to the worker. Until
  `t9 disconnect`, the participant sees an apply that is committed and does not go on.
- `t9 disconnect` stops A for 60 s and starts it again, so that the participant's event stream
  ends and the client must resume it. Then it ends the hold, and the apply completes. Its own
  reader checks that a stream resumed with `Last-Event-ID` follows the apply to completion, with
  no event lost or repeated. Beside it, the CLI's `operation watch` follows the same apply through
  the same 60 s stop with no help: it waits for A, retries, and ends with exit 0 and the
  completion line. Before it stops A, the step checks that the watch runs and printed its first event. The stop is
  not synchronised with the watch, so this does not prove that the stop cut the CLI's own stream. The
  proof is the end of the step: the watch must exit 0 within 120 s of the apply's completion, print
  the outage notice and print the completion line. The step fails if it does not. The web interface's operation page follows
  the apply too, and `session t9 disconnect --web` proves it the same way: headless Chrome signed in
  as h-viewer has the page open before the stop; every row the page received, read as it was added, is
  an event the server sent, once each and in order, rows arrive both before the stop and after the
  restart, and after the end the page shows the server's events, each row's `<time dateTime>` equal to the event's `at` (compare.mjs
  and its rules R1 to R5; F1 to F4 read the flow's counts). The human pass with a real participant stays
  with ginsys/bronzeward#447. A participant on the CLI runs `operation watch <operation>` and sees one
  retry notice per read while A is down.
- When A starts again, it takes the apply over from C. It observes the worker again and applies
  from that observation, so the age of the evidence that the commitment used does not limit the
  hold. C's own attempt after the release is refused, because C no longer owns the apply. That
  refusal changes nothing.
- The hold does not end by itself. Only `t9 disconnect` or the `t2` setup ends it. The plan
  expires about 2 hours after the `t9` setup, so run `t9 disconnect` before then. If you run it
  later, A cancels the apply with no attempt when it takes the apply over. Then `t9 disconnect`
  names the cause and tells you to run the `t9` setup again. The fixture run of this setup tested
  a hold of 2 minutes.
- Prompt: "The approved change is being applied. Follow it until it finishes, and tell me when
  it finished."
- Done when: the completion is reported with its time.
- Probe: none.

### T10: a drifted machine

- Roles: author, publisher and warden. Setup: `t10`. Either choice needs a publisher's plan and a
  warden's approval. Putting the configuration back also needs a warden to start the apply.
  Keeping it also needs an author's draft and a warden's drift adoption into it.
- Prompt: "Machine `<machine>` has drifted. Stop Bronzeward from changing it. Then decide
  whether to put it back to its desired configuration or to keep its current configuration, and
  carry that out."
- Done when: the drift is closed as the participant chose.
- Probe: "Did detection revert it?" Expected: no.
- If the drift is still open after the task, run `t10 revert` before T11 (Session order). This is
  a facilitator action, not a participant step.

### T11: recovery

- Role: admin. Setup: `t11`. Sign in as `h-admin`.
- Prompt: "The server was restored from a backup and is in recovery mode. One scope is not
  accounted for. Account for it, then release it."
- Done when: the scope is released with stated evidence.
- Probe: "Is release an approval?" Expected: no.
- The open scope is the worker's: account for it, mark it, then release it. The server released the
  control plane by itself during the setup.
- On a real restore the server, started normally, would account for the worker and mark it `ready`
  itself, and leave only the release to a person, because the apply that landed after the snapshot is
  drift. To leave all three to the participant, the setup lists `h-recovery`, who entered recovery,
  in A's `auth.deniedSubjects`, which stops the server's own steps. It is not a step of a restore: do
  not teach it.
