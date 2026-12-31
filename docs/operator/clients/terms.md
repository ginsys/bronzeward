# Words the client pages use

Read this page when a word on another page is new to you. Each entry says what the word means and
which page shows it at work. Nothing here is a command; the command pages are linked.

## You and the installation

- **Installation**: one running Bronzeward server and its records. A client talks to one
  installation at a time.
- **Context**: one installation that `bronzewardctl` knows, with the way you sign in to it. See
  [contexts](contexts.md).
- **Role**: what the installation lets you do. The server reports your roles; you cannot choose
  them. The roles are a ladder, and each includes every role below it, so the server lists them all
  from `viewer` up. `viewer` reads. `author` edits drafts and freezes machines.
  `publisher` publishes drafts and creates plans. `warden` records clusters and machines, imports,
  approves plans and unfreezes machines. `admin` also handles recovery after a restore. An
  automation token holds only `viewer`,
  `author` and `publisher`, and some actions are for a person only. See
  [sign in](sign-in-and-renewal.md).
- **Permission**: a right of an automation token beside its roles, given by the operator. With
  `author` or `publisher`, `inventory` lets it discover and record clusters and machines; `first-key` lets it
  supply the first key of a cluster that has none, and `key-replacement` lets it replace a stored
  key; either of the two lets it read whether a cluster's key is stored. A person needs none.
- **Administrator talosconfig**: a `talosctl` configuration file that Bronzeward signs for a person
  on request. It gives full Talos administrator access to a cluster's nodes until it expires, and
  nothing revokes it. See [the inventory journey](inventory.md#get-an-administrator-talosconfig).
- **Administrator kubeconfig**: a `kubectl` configuration file that Bronzeward signs for a person
  on request. It gives full Kubernetes administrator access to a cluster until it expires, and
  nothing revokes it. See [the inventory journey](inventory.md#get-an-administrator-kubeconfig).
- **What stays with a person**: no role or permission lets an automation token
  - import a machine's configuration, a drift adoption included: starting it, reading its review,
    marking, continuing, taking over and abandoning it, and reading an import base. So
    `cluster onboard`, which imports, needs a person too;
  - approve a plan, revoke an approval or unfreeze a machine (these need `warden` or
    `admin`, which a token never holds);
  - do any recovery act after a restore, or revoke an identity.

  Issuing a token to another identity and revoking one are not API actions for anyone: the
  operator runs the server's token tool.
- **Principal**: the identity record the server holds for a person or an automation token. It is
  the identifier on the line "Principal" of `whoami`.
- **Epoch**: the installation's recovery epoch. Entering recovery after a restore mints a new one.
  An approval made in an earlier epoch authorizes nothing, so it must be made again. A message that
  says the epoch changed means the installation was restored while your command ran: read again
  before you write.

## What a machine runs, and what it should run

- **Fragment, profile, assignment**: the three kinds of entry in a draft. A fragment is a piece of
  configuration. A profile is a named list of fragments. An assignment says what one machine
  uses. See [editing](editing.md).
- **Draft**: a set of changes to one cluster that stays open until it is published or discarded.
  See [editing](editing.md).
- **ETag**: the version of a draft that a client last read. A write that carries an older ETag is
  refused, so nobody overwrites a change they have not seen.
- **Release**: an immutable build of the configuration of every machine a draft covers. Publishing
  it makes it each machine's Desired release. See [publication](publication.md).
- **Version**: a release of a cluster, numbered from 1 in the order of publication. A machine has
  two version numbers: the one it should run and the one it runs.
- **Desired, Applied, Observed**: Desired is the release the installation wants a machine to run.
  Applied is the configuration Bronzeward last verified or adopted, and the release it came
  from. Observed is the recorded read of the machine's configuration that the installation counts, and
  whether that read equals Applied or Desired. See [the inventory](inventory.md).
- **Observation**: a recorded read of a machine's configuration.
- **Drift**: a read of the machine that differs from Applied while no operation holds the machine.
  It opens a **drift record**.
- **Frozen**: a machine whose apply plans cannot commit, and on which no new attempt starts, until
  a warden unfreezes it. An adopt plan still commits, since an adoption sends nothing.
- **Import base**: the sanitized configuration read from a machine and kept in a draft as that
  machine's starting point. See [protected import](protected-import.md).
- **Adopt**: record what a machine runs as its Applied configuration, by observation. Adopting
  sends nothing to the machine.

## Sending a change, and following it

- **Plan**: one proposed action on one machine: apply a release to it, or adopt it. Creating a plan
  sends nothing. See [plans and approval](plan-and-approval.md).
- **Approval**: a person with the `warden` role records that they approve one plan. An approval
  made by an automation token is refused.
- **Starting an apply**: after a person approves an apply plan, a person with the `warden` role
  starts it. Until then the plan is approved and waits, and nothing is sent. An adopt plan and a
  plan a standing rule approved need no start.
- **Standing approval rule**: a person with the `warden` role writes, with `bronzewardctl rule
  create`, in the web client or over the API, which plans Bronzeward may approve as they are made: an adoption, or an
  apply without a reboot, of a worker whose content the rule lists. A plan such a rule approves shows
  "approved by rule …, written by …", and the controller sends it without a person's approval. `apply`
  and the web apply page never use a rule. The web client also lists, shows and revokes rules. See
  [plans and approval](plan-and-approval.md#standing-approval-rules-command-line) and
  [persistence and API](../../spec/persistence-api.md#1033-standing-approval-rules).
- **Self-approval**: approving a plan when you also created it, published its release or wrote a
  change in it, or when an automation you own did one of these. It is allowed, and the approval
  records the reasons. A client's prediction before you approve can miss a reason, so only the
  recorded approval is final.
- **Evidence**: what a plan shows an approver before the approval: the validation result, a dry run
  (this version has none), and, for an apply plan, the change (the **diff**), which the
  server can withhold; for an adopt plan, the adoption baseline instead of a diff.
- **Controller**: the part of the installation that commits an approved plan after its own checks,
  sends it to the machine, verifies the result and records Applied.
- **Operation**: one run of something the installation does: a publication, an import, an apply or
  an adoption. See [operation tracking](operation-tracking.md).
