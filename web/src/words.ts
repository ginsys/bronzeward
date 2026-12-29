// The words the console shows for the things a person meets (ginsys/bronzeward#1055). A page imports a word
// from here and never writes it again, so a word Serge answers differently is one edit. Each pull request of that
// work adds only the words it renders; the operation sentences stay in operation-words.ts (client contracts A10).

import type { LAYERS } from "./layers.ts";

/** What a draft whose title is not safe text is called; its shortened identifier stands beside it where the view shows no other. */
export const UNTITLED_DRAFT = "Untitled draft";
/** The heading of a machine with no name and no address to show. */
export const UNNAMED_MACHINE_HEADING = "Unnamed machine";
/** The text standing for a machine with no name and no address, where a title or a link names it. */
export const UNNAMED_MACHINE = "an unnamed machine";
/** The control that copies an identifier or a reference. */
export const COPY = "Copy";
/** The text standing for a machine whose body has not been read yet, in a heading, and for one whose read gave no body, in a title. */
export const THE_MACHINE = "the machine";
/** The text of a cluster's link when its name has not been read, or is not safe to show; no word stands before it. */
export const THIS_CLUSTER = "This cluster";
/** What stands where a fragment's or profile's name is not safe text, so no identifier or rejected text is shown. */
export const NAME_NOT_SHOWN = "(name not shown)";
/** What stands where a server's word that is not a name (a kind, class or reason) is not safe text. */
export const NOT_SHOWN = "(not shown)";
/** What follows a server's sentence that is cut at its limit, so the cut is not read as the server's own text. */
export const CUT_SENTENCE = "… (the rest is not shown)";
/** The page that lists drafts and releases (navigation label and heading; /drafts and /releases open it too). */
export const DRAFTS_AND_RELEASES = "Drafts and releases";
/** The page that lists fragments and profiles, which the word "source" no longer names. */
export const LIBRARY = "Library";
/** The sentences a page shows under its title: what the page is, what to do here, where to go next. A part is shown only where its control is. */
export const DRAFT_NOTE = "A draft collects changes to one cluster; its entries are below.";
export const DRAFT_NOTE_OPEN = "Open a fragment, profile or assignment entry to edit it on its own page. While the draft is open you can add a fragment, a profile or an assignment, and, on the Publish step, publish it or discard it. Publishing builds a release and sends nothing to any machine.";
export const DRAFT_NOTE_START = "To adopt the machines imported into this draft, use Adopt these machines on the Publish step.";
/** What the one press of Discard draft records (operator experience §5.9: read what it records, one press, no dialog). */
export const DISCARD_SENTENCE = "Discard draft records that this draft is discarded. A discarded draft can no longer be published.";
/** The titles of the draft page's panels, the columns of its entries table and the words of the layout blocks (docs/design/console-layout.md §2 and §3.1). */
export const ABOUT_PAGE = "What is this page?";
// The label of the line of links above a page's title (docs/design/console-pages.md §2.2 item 1).
export const WHERE_YOU_ARE = "Where you are";
export const ENTRIES_TITLE = "Entries";
export const ENTRY_COLUMNS = ["Name", "Kind", "Where", "What changes"] as const;
// The Machines column of an open draft's entries (ginsys/bronzeward#1542): which machines of its cluster each entry reaches.
export const MACHINES_COLUMN = "Machines";
export const MACHINES_NOT_READ = "not read";
export const NO_MACHINE_OF_CLUSTER = "no machine of this cluster";
export const MACHINES_NOT_FOR_ADOPTION = "not shown for an adoption";
export const ENTRY_ACTION = "Action";
export const NO_EDITOR = "No editor";
export const ENTRIES_HELD = "What it held";
export const WHAT_IT_DID = "What it did";
export const DISCARD_TITLE = "Discard this draft";
export const PUBLISH_THIS_DRAFT = "Publish this draft";
export const PUBLISH_NOTE ="Publishing builds a release from this draft: it renders the configuration of every machine of the cluster whose imported configuration is in this draft or in the release applied to it, and makes the release the Desired release of those machines.";
export const MACHINE_NOTE = "This page shows where this machine stands: its status, the next step where there is one, what Bronzeward has Desired and Applied for it, what was Observed on it, and its timeline. To change its configuration,";
export const CREATE_A_DRAFT = "create a draft";
// The machine page's panel of the configuration its Desired release would give it (docs/design/console-pages.md §5.5).
export const CONFIG_IT_WOULD_RECEIVE = "Configuration it would receive";
export const NO_CONFIG_TO_RECEIVE = "No release has been published for this machine, so there is no configuration it would receive.";
export const OPEN_THE_FULL_REVIEW = "Open the full review";
export const RELEASE_NOTE = "A release is the finished configuration of the machines of one cluster, built from one draft. The page lists the machines it covers; for each, Read it opens the configuration it would receive.";
export const REVIEW_NOTE = "This is the configuration this machine would receive from this release. A secret is never shown as its value: it shows as a badge, or as redaction text where it sits inside embedded JSON.";
export const PLANS_NOTE = "A plan is one proposed action on one machine: apply a release to it, or adopt it as it is. This lists plans with their state. To make one,";
export const OPEN_A_MACHINE = "open a machine";
export const PLANS_NOTE_END = "and follow its next step.";
export const CREATE_PLAN_NOTE = "Choose what to do with this machine and release: apply-config sends the release to the machine; adopt records what the machine runs and sends nothing to it. Nothing runs until the plan is approved, and an apply-config plan a person approves is sent only once its apply is started. A standing approval rule can approve a plan as it is made.";
export const PLAN_NOTE = "This plan proposes one action on one machine, with one release. What it does, the evidence for it and its state are above.";
export const PLAN_NOTE_APPROVE = "To approve it, read the plan on this page, then press Approve. You can approve a plan you made yourself; Bronzeward records that you did. Approving does not run the plan: an apply-config plan then waits until Start apply is pressed, and Bronzeward commits a plan only after its own checks, which can refuse it.";
export const OPERATIONS_NOTE = "An operation is one run of work: publishing a draft, importing a machine's configuration, applying a release to a machine, or adopting a machine. This lists operations with their state; open one to follow its progress.";
export const OPERATION_NOTE = "This is one run of work: what it is doing, its state, its timeline and each attempt it made.";
/** The sentences of the pages off the path from a draft to an operation (ginsys/bronzeward#1055, pull request B). */
export const MACHINES_NOTE = "A machine is one node of a cluster. Open a machine to read its state. To bring in a whole cluster, use Connect a cluster; to add one machine, use Add machine.";
export const ADD_MACHINE_NOTE = "Use this to add one machine to a cluster Bronzeward has recorded. It asks for the cluster, the machine's Talos node ID, its platform and its Talos endpoint, an IP address. To bring in a whole cluster, open Clusters and use Connect a cluster.";
export const CLUSTERS_NOTE = "A cluster is a Talos cluster Bronzeward records. Open one to see its machines and its open drafts. To bring one in by reading its talosconfig, use Connect a cluster; to record one yourself, use Enter a cluster by hand.";
export const BY_HAND_NOTE = "This records an existing cluster by hand. Connect a cluster instead reads a talosconfig to find the cluster and its machines. This form asks for the cluster's name, its Kubernetes endpoint, its Talos contract and its Talos cluster ID.";
export const CLUSTER_NOTE = "This shows the machines of this cluster and the drafts open for it. A draft is a set of changes to this cluster that is not published yet; open one to see its entries.";
export const CHANGES_NOTE = "A draft is a set of changes to one cluster, open until it is published or discarded; releases are what publishing a draft built. Create a draft here, and open one to see its entries. Imports of every machine are on their own page, linked between the two lists.";
export const CREATE_DRAFT_NOTE = "A draft collects changes to one cluster. Choose the cluster and give the draft a title you will recognise. A new draft starts from what is published for the cluster. It changes only what you add to it.";
export const IMPORTS_NOTE = "An import brings one machine's configuration into a draft, read from the machine or taken from a document. This lists the imports and the draft updates, with their state; the filters narrow it. Start an import with Start import.";
export const START_IMPORT_NOTE = "Choose the machine and the draft that should receive its configuration, and whether to read it from the machine or from a document you paste or choose. Reading from the machine writes nothing to it.";
export const IMPORT_NOTE = "An import reads one machine's configuration into a draft; a draft update changes a draft and has no machine. This shows its state, the machine where there is one, the draft it fills and, once an operation has started for it, that operation's progress.";
export const IMPORTED_NOTE = "This is the configuration imported from one machine, with its size and counts. Its text is read on request, as the lines below say. The configuration a machine would receive is read on its release, under Rendered configuration.";
export const SOURCES_NOTE = "The fragments and profiles that more than one cluster can use. Below them, what belongs to one cluster. None of them is a machine's configuration: that is the release's.";
// A revision as a person says it (design console-pages §3): its number, never its identifier. A revision whose number
// is not read yet or not served (a server before API revision 33 is refused at sign-in, so only a failed read) says "a revision".
export const revisionWords = (n: number | null | undefined): string => (typeof n === "number" && n >= 1 ? `revision ${n}` : "a revision");
// A library entry's saved state is a "version" wherever its pages name it (ginsys/bronzeward#1732); a cluster's own entry
// stays a "revision" until step 4 of the way of working.
export const versionWords = (n: number | null | undefined): string => (typeof n === "number" && n >= 1 ? `version ${n}` : "a version");
const state = (library: boolean) => (library ? "version" : "revision");
export const sourceNote = (kind: string, library = false) => `This is one ${kind}, with its ${state(library)}s below. Open a ${state(library)} to read that saved state of it.`;
export const revisionNote = (kind: string, library = false) => `A ${state(library)} is one saved state of a ${kind}. This shows it as it was saved.`;
export const DEPENDENCIES_NOTE = "Secrets and keys outside Bronzeward that a release needs to be read and applied again. Each row says what the outside thing is, where it is kept, its version and state, and the releases that need it; the alerts raised for them follow.";
export const NO_DEPENDENCIES = "Nothing outside Bronzeward is needed yet.";
export const DEPENDENCY_NOTE = "A dependency is an outside thing of which Bronzeward records a version, by provider and object. Below: the releases that depend on it and the alerts raised for it.";
export const AUDIT_NOTE = "Each row is an act Bronzeward recorded: who did what, to what, and through which route. Nothing on this page changes them.";
export const NO_ACTS = "Nothing recorded yet.";
export const NO_OPERATIONS = "Nothing has run yet.";
export const THING_NOT_NAMED = "a thing not named";
export const FIELD_NOT_NAMED = "A field not named";
// Said beside the Copy control of a fault report where the browser will not copy: the report is drawn under it (ginsys/bronzeward#1675).
export const COPY_BY_HAND_REPORT = "Copy did not work here. Select the text below and copy it.";
/** The name of the region that holds a fault report's text. */
export const REPORT_TEXT = "Report text";
export const PERSON_NOT_NAMED = "a person or service not named";
// What each act the server records says, in the past tense, read against what the server records (internal/api). An act is written when the
// route's transaction commits: a route that answers 202 only queues its work, which may fail later (publish, import start, continue, takeover,
// mark), and a fragment update records a refusal it stored (draftIngest.refused). Those are worded as requested or submitted; every other
// route commits its change in the same transaction as its act, and is worded as done. the route's `action` (internal/api) or a token command's (internal/auth). A test
// reads the server's source and fails for an action with no words here and for words here with no action.
export const ACT_WORDS: Readonly<Record<string, string>> = {
  "approval.revoke": "Revoked an approval",
  "approval-rule.revoke": "Revoked a standing approval rule",
  "approval-rule.write": "Wrote a standing approval rule",
  "attempt.account": "Accounted for an attempt",
  "change.set": "Stored a change that waits",
  "change.undo": "Undid a change that waits",
  "cluster.create": "Added a cluster",
  "cluster.delete": "Deleted a cluster",
  "cluster.first-key": "Recorded a cluster's first key",
  "draft.adoption.detach": "Detached a shared name in a draft",
  "draft.adoption.remove": "Removed an adoption from a draft",
  "draft.adoption.update": "Changed an adoption in a draft",
  "draft.assignment.remove": "Removed a machine's assignment from a draft",
  "draft.assignment.update": "Changed a machine's assignment in a draft",
  "draft.create": "Created a draft",
  "draft.discard": "Discarded a draft",
  "draft.fragment.remove": "Removed a fragment from a draft",
  "library.fragment.save": "Saved a fragment in the library",
  "library.fragment.remove": "Took a fragment out of the library",
  "library.profile.save": "Saved a profile in the library",
  "library.profile.remove": "Took a profile out of the library",
  "draft.fragment.update": "Submitted a fragment to a draft",
  "draft.import-base.thin": "Thinned an imported configuration in a draft",
  "draft.profile.remove":"Removed a profile from a draft",
  "draft.proposal.accept": "Accepted shared settings into a draft",
  "draft.profile.update": "Saved a profile in a draft",
  "draft.publish": "Requested publication of a draft",
  "grant.create": "Created a grant",
  "grant.revoke": "Revoked a grant",
  "identity.revoke": "Revoked an identity",
  "import-base.hide": "Hid the stored copy of an imported configuration",
  "ingestion.abandon": "Abandoned an import",
  "ingestion.continue": "Requested the continuation of an import",
  "ingestion.mark": "Submitted marks for protected values to an import",
  "ingestion.start": "Requested an import",
  "ingestion.takeover": "Requested the takeover of an import",
  "machine.freeze": "Froze a machine",
  "machine.inventory": "Recorded a machine's inventory",
  "machine.name": "Named a machine",
  "machine.talos-endpoint": "Changed a machine's Talos endpoint",
  "machine.unfreeze": "Unfroze a machine",
  "operation.resolve": "Resolved an operation",
  "operation.takeover": "Took over an operation",
  "plan.approve": "Approved a plan",
  "plan.approve-many": "Approved several plans together",
  "plan.cancel": "Cancelled a plan",
  "plan.create": "Created a plan",
  "plan.start-apply": "Started an apply",
  "recovery.account": "Accounted for a recovery step",
  "recovery.enter": "Entered recovery mode",
  "recovery.exit": "Left recovery mode",
  "recovery.mark": "Marked a recovery scope",
  "recovery.release": "Released a recovery hold",
  "token.issue": "Issued a service token",
  "token.renew": "Renewed a service token",
  "token.rotate": "Rotated a service token",
  "token.revoke": "Revoked a service token",
};
// The route an act came through, in words.
export const VIA_WORDS: Readonly<Record<string, string>> = { api: "the API", tool: "an operator command" };
export const DRIFT_ADOPTION_NOTE = "Drift adoption reads the machine's own configuration into a draft, so that you can review what changed on it. Choose the machine and the draft that should receive the configuration. Reading it writes nothing to the machine.";
export const ENTER_RECOVERY_NOTE = "Enter recovery after a restore, to record which backups were restored. Name each restored backup, when it was taken, and when the restore stopped writes. Times are RFC 3339 with a zone.";
export const RECOVERY_NOTE = "Recovery mode is for restoring Bronzeward from a backup. This page shows whether it is on and which scopes are still in recovery. On a machine's row, Mark reads the machine and records what it supports, and Release lets a ready scope act again, one machine at a time. You can also leave recovery mode or revoke an identity.";
export const RECOVERY_ROLE_NOTE = "Marking and releasing a scope, leaving recovery mode and revoking an identity need the admin role, which you do not have.";
// What each item of a mark's `missing` list says (the command's table, cmd/bronzewardctl/recovery_scope.go).
export const MISSING_MEANING: Readonly<Record<string, string>> = {
  observation: "the restoration observation does not support the scope: it read no identity, does not follow the accounting, an operation changed after it, or it used another access version",
  identity: "the identity the node showed is not the one the machine record binds, or a later observation showed another",
  access: "the cluster's Talos access failed the dependency check",
  artifact: "the Desired release's artifact could not be decrypted for the machine; a lost key version leaves through a newly published release",
};
export const MISSING_UNKNOWN = "the server named it and this page has no text for it";
// The step after a mark, by the state it set.
export const MARK_NEXT: Readonly<Record<string, string>> = {
  ready: "Next: release the scope.",
  unresolved: "A restored operation still holds the scope. With no attempt, press Open in Recovery on its page, then Resolve as cancelled; with one, it is classified after the normal restart. Then mark the scope again.",
  blocked: "Next: fix what is missing, then mark the scope again.",
};
export const RELEASE_NOT_APPROVAL = "A release is not an approval: it approves no plan and sends nothing, and a plan still needs its own approval.";
// The recovery page of one operation (ginsys/bronzeward#365): take over, and resolve as cancelled.
export const RECOVERY_OPERATION_NOTE = "This page decides an operation whose outcome is not known. Take over moves it to the server you are talking to and sends nothing to the node. Resolve as cancelled ends an operation that has no attempt. Both need the admin role and a reason, which is the record.";
export const RECOVERY_OPERATION_ROLE_NOTE = "You do not have the admin role, so both controls are off.";
export const TAKE_OVER_TEXT = "Move the operation to this server instance, from the owner generation read from its events and attempts. The server refuses a generation that is not current, and then nothing changed.";
export const RESOLVE_TEXT = "Cancel an operation that has no attempt. This action sends nothing to the node and records no remote outcome. No recorded attempt does not prove that nothing was ever sent: after a restore the journal can lack an attempt, and nothing shows whether anything landed.";
export const RESOLVE_NO_OUTCOME = "This records no remote outcome.";
export const ACCOUNT_TEXT = "Account for an attempt whose response was lost, once its executor is stopped or the operation is taken over. It sends nothing to the node and changes no state: it records that the attempt is accounted for, so the controller or an operator can go on. Choose the two observations the settle runs between.";
export const NOT_FOUND_NOTE = "Start from Clusters.";
/** The Clusters list (docs/design/console-pages.md §5.1, ginsys/bronzeward#1408). */
export const CLUSTERS_EMPTY = "No cluster yet. Connect a cluster with its talosconfig.";
export const CLUSTER_NO_MACHINE = "No machine recorded";
export const CLUSTER_NO_MACHINE_STEP = "Connect with a talosconfig, or add one.";
export const LOADING_MACHINE_STATES = "Loading each machine's state";
export const NOTHING_TO_DO = "Nothing to do";
export const CONNECT_NOTE = "Connecting records the cluster and each machine that answers with a platform, and starts an import of each of those machines into one draft. A machine that does not answer, or reports no platform, is skipped. First you choose the talosconfig and name the cluster, then you confirm what the page found.";
/** The column of a release that counts what it is built from. */
export const BUILT_FROM = "Built from";
/** The state words of a machine. */
export const CHANGED_ON_THE_MACHINE = "Changed on the machine";
export const NOT_MANAGED_YET = "Not adopted yet";
export const LAST_READ_MATCHED = "Last read matched what was applied";
export const RELEASE_NOT_APPLIED_YET = "Release not applied yet";
/** The server's formOnly verdict (ginsys/bronzeward#1098): the same documents, keys and values, other comments and encoding. */
export const DIFFERS_IN_FORM_ONLY = "Differs in form only (comments and encoding)";
export const FORM_ONLY_NOTE = "The release has the same documents, keys and values as the configuration Bronzeward adopted from the machine. The first apply sends the release's text, without the comments of the adopted configuration.";
export const FORM_ONLY_DIFF_NOTE = "This apply removes the comments of the configuration Bronzeward adopted: the release's text carries none.";
/** The server's contentEqual verdict (ginsys/bronzeward#1557), worded as operator experience §2.4's row has it. */
export const contentEqualSentence = (release: string): string => `The selected release ${release} holds the same settings as the configuration Bronzeward applied and is written differently (quoting, say). Nothing needs applying.`;
/** The buttons and headings that record a cluster by hand and add a machine. */
export const ENTER_A_CLUSTER_BY_HAND = "Enter a cluster by hand";
export const ADD_MACHINE = "Add machine";
export const NAME_THIS_MACHINE = "Name this machine";
export const RENAME_MACHINE = "Rename machine";
export const NAME_HINT = "a hostname: lowercase letters, digits and hyphens, with dots between labels";
export const notAName = (typed: string) => `Not sent: "${typed}" is not a name the server takes; use ${NAME_HINT}.`;
// When a rename reaches the machine (client contracts A9 item 6), word for word; the command line prints the same
// sentences. The restart sentence is the "not yet confirmed" form until ginsys/bronzeward#1040's measurement picks one.
export const RENAME_REACHES = [
  "If this machine's hostname comes from its name, the new name reaches the machine only after the next release is published and a plan for it is approved and applied. Until then the machine keeps its current hostname.",
  "Whether the machine needs a restart to take the new name is not yet confirmed.",
  "On the node, the Kubernetes node name normally follows the hostname.",
] as const;
// Where a release's hostname came from (client contracts A9 item 7), word for word; the command line prints the same
// sentences. A release's hostname taken from the configuration is never shown as a value: the release records none.
export const HOSTNAME_BY_SOURCE = {
  configuration: "Hostname: set in the configuration. The machine's name does not change it.",
  none: "Hostname: not set in the configuration; the node chooses its own.",
  "legacy-stable": "Hostname: the configuration holds the legacy stable-hostname setting, so the machine's name is not used. Remove that setting to use the name.",
  unrecorded: "Hostname: not recorded for this release.",
} as const;
export const HOSTNAME_NODE_NAME = "The machine's Kubernetes node name normally follows the hostname, so it may change too.";
export const HOSTNAME_LEFT_TO_NODE = "The last release applied to it left the hostname to the node.";
export const HOSTNAME_UNREAD = "The comparison with the release last applied to this machine could not be read.";
// A9 item 8: where no node-name clash was checked. Neither names a cause or a value.
export const NODE_NOT_CHECKED_HIDDEN = "Not checked: the review hides an input to this machine's Kubernetes node name, so a clash with another machine's node name cannot be checked.";
export const NODE_NOT_CHECKED_OLD = "Not checked: this release was made before Kubernetes node names were recorded, so a clash with another machine's node name cannot be checked.";
// A9 item 8: an approved plan waits for another machine's hostname. It says "waits", never "refused" or "failed": the plan stays approved and nothing was sent.
export const HOST_WAITS_SHORT = "This plan waits for another machine's hostname.";
export const hostWaits = (holder: string, node: string, mine: string) =>
  `This plan waits. The last release applied to machine ${holder} records the Kubernetes node name ${node}, and this release gives the same name to machine ${mine}. ` +
  `This plan has sent nothing to either machine. Apply the release for machine ${holder} first, or give machine ${mine} another hostname.`;
// A9 item 8: the machine timeline's entry for a commitment the hostname gate refused, from its `holder` and `nodeName`.
export const HOST_REFUSAL_BEFORE = "The plan could not start yet: the last release applied to machine ";
export const hostRefusalAfter = (node: string) => ` records the Kubernetes node name ${node}.`;
export const hostRefusal = (holder: string, node: string) => HOST_REFUSAL_BEFORE + holder + hostRefusalAfter(node);
export const hostnameTaken = (name: string) => `Hostname: ${name}, taken from the machine's name.`;
export const hostnameSets = (name: string) => `This release sets the machine's hostname to ${name}, taken from its name.`;
export const hostnameNowFromName = (name: string) => `This release now takes the machine's hostname from its name, ${name}, in place of the setting it had before.`;
export const hostnameLastSet = (name: string) => `The last release applied to it set ${name}.`;
export const hostnameEarlier = (used: string, now: string) => `This release used the earlier name ${used}. While its hostname comes from the machine's name, the next release will use ${now}.`;
export const hostnameUnknownSource = (source: string) => `Hostname source: ${source}`;
/** The label, heading and page name for taking an existing cluster in; it replaces "Onboard cluster". */
export const CONNECT_A_CLUSTER = "Connect a cluster";
/** Said beside the Copy control once the text is on the clipboard. */
export const COPIED = "Copied";
/** The two screens of Connect a cluster: each says which step it is and what it asks. The second screen's button differs from the page's own label. */
export const CONNECT_STEP_ONE = "Step 1 of 2: choose the talosconfig and name the cluster";
export const CONNECT_STEP_TWO = "Step 2 of 2: check what was read and connect";
export const CONNECT_THIS_CLUSTER = "Connect this cluster";
/** Under an imported configuration's text: why a worker's machine.ca.key is empty. */
export const CA_KEY_WORKER_NOTE = "The configuration of a worker shows machine.ca.key as an empty value. Talos writes it empty for a worker: only a control-plane machine holds the CA key of the cluster, and that one is shown as a reference.";
/** The empty lists of one cluster's fragments and profiles say why they are empty and what adds one (ginsys/bronzeward#1542). */
export const noSources = (kind: "fragment" | "profile") => `No cluster you may see has a ${kind} of its own yet. An import records one imported configuration for each machine, not ${kind}s. ${kind === "fragment" ? "To add one, use Add fragment on a draft's page." : "To add one, use Add profile on a draft's page."} A ${kind} in an open draft is listed here only once that draft is published.`;
export const LIBRARY_EMPTY = "Nothing here yet. A fragment holds a few settings, for more than one cluster. A profile holds fragments. Start with New fragment: saving it changes no machine. The settings of an imported machine stay with its cluster; they are not here.";
export const NONE_YOU_MAY_SEE = "None you may see";

// What a published draft and a release each are, under their titles (ginsys/bronzeward#1683).
export const CLOSED_DRAFT_LINE = "This draft is closed: it is the list of changes that became the release below.";
export const RELEASE_LINE = "The full configuration of each machine, fixed when it was published. Publishing sent nothing.";
/** The drift page (wireframe W9): its note, the sentences it says of the change, and the three choices. */
export const DRIFT_NOTE = "This page shows the change made on this machine, where one is open, and is where you freeze or unfreeze the machine. Nothing on this page is sent to the machine.";
export const DRIFT_NOTE_OPEN = "To decide the change, adopt it or revert the machine; the machine can be frozen while you decide. Each step says who may take it. A plan sends nothing until it is approved.";
export const DRIFT_NOT_SHOWN = "What changed is not shown: Bronzeward can show it only by importing the machine's configuration for adoption.";
export const DRIFT_NONE = "No change made on the machine is open. Only a configuration read that differs from what Bronzeward last verified opens one; a read that matches it, or one that could not be read, opens none. There is nothing to adopt or revert.";
export const DRIFT_FREEZE = "Freeze the machine while you decide. It gets no new commitment or attempt until a warden unfreezes it. An attempt already recorded is not stopped, and an adoption can still be recorded. Freezing needs an author; unfreezing needs a warden.";
export const DRIFT_ADOPT = "Adopt the change: import the machine's own configuration for adoption (a warden), review it, publish it as a release (a publisher), then make and approve an adopt plan (a publisher makes it, a warden approves it). Its compiled configuration may differ from the node's bytes. Starting the import sends nothing to the machine, and this page stops at its review.";
export const DRIFT_REVERT = "Revert the machine to its Desired release: make an apply-config plan (a publisher), approve it (a warden), start the apply (a warden), and unfreeze the machine first if it is frozen (a warden). Approving records that you accept overwriting a change nobody has reviewed; the machine is changed only when a warden starts the apply and the controller's checks pass. The plan records which change it was made on.";
/** The machine page's standing link to the drift page: its words follow the machine's state. */
export const DECIDE_ON_THE_CHANGE = "Decide on the change made on the machine";
export const UNFREEZE_OR_DECIDE = "Unfreeze the machine or decide on the change";
export const UNFREEZE_THE_MACHINE = "Unfreeze the machine";
export const FREEZE_THIS_MACHINE = "Freeze this machine";
/** A machine's role in a person's words (ginsys/bronzeward#1096): the API's "controlplane" is two words; a value this client does not know is shown as sent. */
export const roleWords = (role: string): string => (role === "controlplane" ? "control plane" : role);

/** The apply page (ginsys/bronzeward#1096): /releases/<id>/apply. */
export const APPLY_NOTE = "Choose the machines of this release to change, then press Show apply: it makes one plan for each machine and shows what each plan changes. Apply then records your approval of those plans and starts their apply. A machine you leave out stays as it is and can be applied later from this page.";
export const APPLY_SENTENCE = "Pressing Apply records your approval of each plan shown above and starts its apply; a plan already approved is only started. The controller re-checks each plan when it sends it and applies it only if every check passes, one machine of a cluster at a time, in an order the controller does not promise. A plan that is still proposed or approved at the time shown for it expires then. Approval is for a human sign-in only.";
export const CONTROL_PLANE_NOTE = "A control plane machine is chosen. Applying to a control plane machine was not covered by this version's acceptance tests. The server does not refuse it, machines are applied one at a time, and you decide.";
export const NO_ROLE_NOTE = "A machine imported before its role was stored shows none until it is imported again.";
/** Shared fragments and profiles (ginsys/bronzeward#1193): the draft page's reach block and the shared page. */
export const SHARED_REACH_NOTE = "A shared entry reaches no other cluster by itself: each cluster takes it in its own draft and reads it in its own plan. This shows what the draft's entries change for the machines of this cluster, and which other clusters stay as they are. It renders no configuration.";
export const SHARED_PAGE_NOTE = "A change to a shared fragment or profile reaches no cluster by itself. This page changes no cluster: a cluster takes a version when it adopts it in its own draft. A cluster marked behind is on an older version than the shared head.";
/** The apply page's shared block (ginsys/bronzeward#1193): what the release moved, here, and the other clusters as information. */
export const APPLY_SHARED_NOTE = "This release moved the shared names below for this cluster. Other clusters are named for information only: nothing here chooses, plans or approves anything for them, because one apply is for one cluster. Each cluster takes a shared change in its own draft and reads it in its own plan.";
export const APPLY_SHARED_UNKNOWN = "Some machines could not be read, so the list may be short.";
export const APPLY_SHARED_UNREAD = "Which machines it reaches could not be read.";
export const APPLY_SHARED_NONE_BEHIND = "No other cluster is behind it.";
/** Shared names on the draft page (ginsys/bronzeward#1193): adopting one and stopping to follow it, in this draft only. */
export const SHARED_NAMES_NOTE = "A shared fragment or profile is followed by the clusters that adopt it. Adopting or stopping to follow records an entry in this draft: nothing changes for this cluster until the draft is published, and no other cluster changes.";
export const adoptSentence = (kind: string, name: string) => `Adopt records in this draft that this cluster follows the shared ${kind} ${name} at its current revision.`;
export const stopSentence = (kind: string, name: string) => `Stop following records in this draft that this cluster no longer follows the shared ${kind} ${name}. The cluster loses the name unless it holds its own.`;
/** A shared name whose head was removed (persistence-api §3.1.1): a cluster's existing adoption keeps the revision it names, and only Stop following ends it. */
export const REMOVED_NAME_NOTE = "The shared name was removed from the library: this cluster keeps this revision until it stops following it.";
/** An entry staged before this cluster's adoption changed (another draft changed it first): publication would refuse it, and pressing again records the current one. */
export const AGAIN_ADOPT = "The cluster's adoption may have changed since this was staged: Adopt again to record the current one.";
export const AGAIN_STOP = "The cluster's adoption changed since this was staged: Stop following again to record the current one.";
/** The shared choice of the fragment and profile editors: what Save and Remove record for a shared entry, in this draft only. */
export const SHARED_CHOICE = "Shared (library)";
// The fragment form in plain words (ginsys/bronzeward#1543, docs/spec/configuration-editing.md §4 item 11). Reach comes from the assignments
// (persistence-api §3.1), never from the fragment: no sentence below says a fragment targets machines.
/** Who gets a fragment, before the layer: the assignment selects it, so saving it sends it nowhere. */
export const WHO_GETS_A_FRAGMENT = "A machine gets a fragment only when its assignment selects the fragment, by name or through a profile. Saving a fragment sends it to no machine.";
/** What the layer does: the merge order of design §6.2, and the rules that a name keeps its layer and is selected only in it (persistence-api §3.1). */
export const LAYER_SENTENCE = "The layer is where this fragment stands in the order a machine's fragments are merged, from global first to override last; a later layer takes precedence over an earlier one. A machine can select it only in this layer, and once it is published its name keeps that layer.";
/** When to use each layer (design §6.2 and §20.4). Every line begins "For": the layers are a convention for who it is meant for, and no layer enforces an audience. */
export const LAYER_USE: Readonly<Record<(typeof LAYERS)[number], string>> = {
  global: "For defaults you want on every machine that selects it, in any cluster.",
  site: "For settings that belong to one place and are shared by the machines there.",
  cluster: "For settings every machine of this cluster takes.",
  role: "For settings of the control planes, or of the workers.",
  workload: "For settings of the machines that run one kind of workload.",
  override: "For the settings of one machine; this layer is merged last.",
};
/** When to share a fragment, before the box (persistence-api §3.1.1): a cluster takes a shared fragment only by adopting it, or a shared profile that pins it. */
export const SHARED_FRAGMENT_SENTENCE = "Share it when more than one cluster should use the same text. A cluster takes a shared fragment only by adopting it, or a shared profile that pins it, and publishing it moves only this draft's cluster. A shared fragment holds no secret.";
// The New fragment page (ginsys/bronzeward#1543, step 2): a shared fragment starts from a Talos version, not from a cluster.
export const NEW_FRAGMENT_HEADING = "New fragment";
export const NEW_FRAGMENT_NOTE = "For more than one cluster. For one cluster only, add it in a change of that cluster.";
export const NEW_FRAGMENT_VERSION = "Talos version (it decides which documents you can add):";
export const NEW_FRAGMENT_NAME = "Name:";
export const NEW_FRAGMENT_NO_VERSION = "This web console has no document list for any Talos version, so a fragment cannot be started here.";
// Saving in the library (persistence-api §3.1.3, ginsys/bronzeward#1732).
export const LIBRARY_NO_SECRET = "No secret belongs in the library.";
export const LIBRARY_STORED_NOTHING = "The server stored nothing. Your text stays on this page until you leave it.";
export const LIBRARY_FIRST_NAME = "Give the fragment a name first.";
export const LIBRARY_BAD_NAME = "A name has 1 to 63 of the letters a to z, digits and hyphens, and does not start or end with a hyphen.";
export const LIBRARY_FIRST_SETTING = "Add a setting first.";
export const LIBRARY_UNCHANGED = "No change to save.";
export const libraryNeedsRevision = (serves: number, needs: number) => `This server serves API revision ${serves}; saving in the library needs revision ${needs} or later.`;
export const librarySaved = (name: string, version: number | null) => `${name} saved${version === null ? "" : ` as version ${version}`}. No machine has changed.`;
export const LIBRARY_NOT_USED = "No cluster uses it yet. To use it, adopt it in a change of a cluster.";
export const LIBRARY_USED = "A cluster keeps what it has until it takes the new version.";
export const LIBRARY_NAME_EXISTS = "The library holds a fragment with this name already. Choose another name, or change that one.";
export const LIBRARY_TEXT_NOT_READ = "The text could not be read.";
export const LIBRARY_THEIR_TEXT = "The saved text now:";
export const libraryBase = (version: number | null) => (version === null ? "Save my text anyway" : `Base my text on version ${version}`);
export const LIBRARY_TAKEN_OUT = "This fragment was taken out of the library.";
export const libraryProfileKeeps = (version: number) => `holds version ${version} and keeps it when you save.`;
export const libraryProfileTakes = (version: number) => `holds version ${version} and gets your change when you save.`;
export const libraryProfileSaved = (name: string, version: number) => `${name} saved as version ${version} too.`;
export const LIBRARY_HOLDERS = "Profiles that hold it";
export const LIBRARY_NONE_TICKED = "A save takes at most 64 profiles with it. More hold this version, so none is ticked.";
export const LIBRARY_TOO_MANY = "A save takes at most 64 profiles with it. Clear some ticks.";
// New profile and a profile's Save (ginsys/bronzeward#1732, part 2).
export const NEW_PROFILE_HEADING = "New profile";
export const NEW_PROFILE_NOTE = "A profile holds fragments, for more than one cluster. Saving it changes no machine.";
export const LIBRARY_FIRST_PROFILE_NAME = "Give the profile a name first.";
export const LIBRARY_FIRST_FRAGMENT = "Add a fragment first.";
export const LIBRARY_PROFILE_NAME_EXISTS = "The library holds a profile with this name already. Choose another name, or change that one.";
export const LIBRARY_PROFILE_STORED_NOTHING = "The server stored nothing. Your list stays on this page until you leave it.";
export const LIBRARY_PROFILE_TAKEN_OUT = "This profile was taken out of the library.";
export const LIBRARY_LIST_NOT_READ = "The fragments could not be read.";
export const LIBRARY_PIN_NOT_READ = "a fragment whose name is not read yet";
export const LIBRARY_NONE_TO_ADD = "No other fragment of the library to add.";
export const LIBRARY_MAKE_FIRST = "Make a fragment first.";
export const LIBRARY_NAMED_HERE = "(the refusal names this one)";
export const LIBRARY_THEIR_LIST = "The saved fragments now:";
export const libraryListBase = (version: number | null) => (version === null ? "Save my list anyway" : `Base my list on version ${version}`);
export const LIBRARY_TAKE_ONE_OUT = "Take one of them out.";
export const LIBRARY_CHANGE_OR_CLEAR = "Change the setting here, or clear that profile's tick.";
export const libraryOneSetting = (fragments: readonly string[], sheet: string, setting: string, then: string) => `${fragments.join(" and ")} speak of one setting: ${sheet}, ${setting}. ${then}`;
export const NEW_FRAGMENT_TAKEN = "A shared fragment with this name exists already. To change it, open it from the Fragments list; to make a new one, choose another name.";
/** The editor of a shared fragment says which version its documents are for. */
export const madeForWords = (made: string) => `Made for Talos ${made}. The documents you can add are those of that version.`;
/** Where the version of a shared fragment is not the one of the draft's cluster: said, never refused (persistence-api §3.1.1). */
export const madeForOther = (made: string, cluster: string) => `Made for Talos ${made}; this draft's cluster is on Talos ${cluster}. Publishing adopts it for that cluster, which compiles it on its own version.`;
// The marks of the new-document chooser (ginsys/bronzeward#1543, persistence-api §3.2.5): only a mark says something, its absence does not.
export const KIND_SET = "already set";
export const KIND_SET_LEGEND = "“Already set” marks a kind that a machine of this draft's cluster holds in its imported configuration. A kind with no mark may still be set, for example by a fragment.";
export const KIND_SET_NOT_READ = "Which kinds the cluster's machines already set could not be read, so none is marked.";
// The pages of a draft (ginsys/bronzeward#1542): each entry's editor and each step has a page of its own.
export const BACK_TO_DRAFT = "Back to the draft";
export const EDITOR_CLOSED = "This draft is no longer open, so no entry can be opened here.";
// Starting a change from an object (ginsys/bronzeward#1355).
export const WHICH_DRAFT = "choose the draft that collects this change";
export const STARTS_IN_A_DRAFT = "A change is first collected in a draft. It takes effect only when that draft is published.";
/** An assignment the draft adds that selects no profile and no fragment: told in words, not as a diff line (ginsys/bronzeward#1542). */
export const ASSIGNMENT_SELECTS_NOTHING = "This assignment selects no profile and no fragment yet.";
export const SHARED_MOVES_ONE = "Publishing the draft moves only its cluster to what you save; no other cluster changes.";
export const ALREADY_CHANGES = "already changes this";
export const NEW_DRAFT_CHOICE = "A new draft";
/** A new fragment's cluster question: the cluster's Talos version decides which documents the fragment can hold (ginsys/bronzeward#1359). */
export const NEW_FRAGMENT_CLUSTER = "Cluster (its Talos version decides which documents you can add):";
export const EDIT_IN_DRAFT = "Edit in this draft";
export const MAKE_AND_EDIT = "Make the draft and edit";
export const DRAFT_MADE = "Draft made.";
export const OPEN_ITS_EDITOR = "Open its editor";
export const WHAT_IT_CHANGES = "What this draft changes";
export const NO_DIFFERENCE = "No difference from what is published.";
export const NO_ADOPTION_DIFFERENCE = "No difference from what this cluster follows.";
export const DIFFERENCE_NOT_READ = "The change was not read.";
export const SINCE_NOT_READ = "Whether it changed since this draft took it was not read.";
export const CHANGED_BY_ANOTHER = "changed by another publication";
export const CLUSTER_MOVED = "Changed by another publication. Publishing this draft now is refused. Make the change again in a new draft.";
export const SHARED_MOVED = "Changed by another publication. Publishing this draft now is refused. Open it, compare, save again.";
export const SHARED_REMOVAL_MOVED = "Changed by another publication. Publishing this draft now is refused. The removal is not offered again here; open the name to compare.";
export const ADOPTION_MOVED ="Changed by another publication. Publishing this draft now is refused. Press Adopt or Stop following again.";
export const CHANGE_IN_NEW_DRAFT = "Make the change again";
export const NOT_FOLLOWED_SINCE = "This cluster does not follow it now. Publishing is refused if another publication changed that since this draft took it.";
export const SHARED_LIBRARY_PIN = "shared library";
export const SANITIZED_NOTICE = "This text is sanitized by the server, which cannot promise it holds no value nobody marked.";
export const DRAFT_HOLDS_TEXT = "This draft already changes it: the editor holds the draft's text, not the published one.";

// The pickers of an assignment and of a cluster's profile (ginsys/bronzeward#1355).
export const followedNotRead = (what: "fragments" | "profiles" | "profiles and fragments") => `Which shared ${what} this cluster follows was not read, so none of those is offered.`;
export const READ_FOLLOWED_AGAIN = "Read the followed names again";
export const SHARED_SAVE_SENTENCE ="Save records a shared revision in this draft. Publishing the draft moves this cluster to it; no other cluster changes.";
export const SHARED_REMOVE_SENTENCE = "Remove records, in this draft, that the shared name leaves the library. Clusters that adopted it keep their revision.";
export const SHARED_PROFILE_PINS = "A shared profile pins shared fragment revisions: the ones this draft saves as shared first, else each shared fragment's current revision.";
export const ADOPT_PIN_NOTE = "A profile of this cluster that pins the name keeps its pin: set it again to use the new revision.";
export const APPLY_NEEDS_PUBLISHER = "Show apply makes the plans, which needs the publisher role. A publisher can prepare them and a warden can then apply them from this page.";
// Standing approval rules (operator experience §5.10, wireframe W12).
export const RULES_LINK = "Standing approval rules";
export const RULES_NOTE = "A rule approves a fitting plan as it is made, with no person looking at it. The apply page and \"Adopt these machines\" never use one.";
export const NO_RULE = "No standing approval rule for this cluster. Every plan waits for a person.";
export const NO_RULE_MATCHES = "No rule matches this filter.";
export const REVOKE_RULE = "This records the rule's end, by you. The rule approves no further plan. A plan it approved since the last recovery and not yet committed can no longer run. A committed operation is not stopped, and a plan a person approved after a recovery is not affected.";
export const RULE_ENDED = "This rule already has an end. Nothing changed.";
// The Grants pages (console pages §5.26); what a write records is said in the command line's words (bronzewardctl grant).
export const GRANTS_NEED_ADMIN = "Grants need the admin role.";
export const GRANTS_NOTE = "A grant gives a person a role on the whole installation or on named clusters, beside the roles the group mapping gives. It has no expiry and is never edited: to change one, revoke it and grant again.";
export const NO_GRANT = "No grant is stored.";
export const NO_GRANT_MATCHES = "No grant has this state.";
export const GRANT_NOT_FOUND = "No grant at this address.";
export const REVOKE_GRANT = "This records the grant's end, by you. The roles another grant or a group mapping gives are not touched.";
export const GRANT_ENDED = "This grant gives nothing already; nothing more was recorded.";
export const GRANT_NOT_WRITTEN = "No grant was written.";
export const GRANT_INCOMPLETE = "Give the person, the role, the scope and a reason to see what will be recorded.";
export const ADMIN_ON_INSTALLATION = "admin is granted on the whole installation only.";
export const GRANT_PERSON_MISSING = "Give the person's issuer and subject.";
export const notConfirmable = (what: "issuer" | "subject") => `The ${what} holds a character that cannot be confirmed here. Only plain letters, digits and signs are accepted, with no space at the start or end.`;
export const RULE_NOT_FOUND = "No such cluster, or no such rule.";
export const RULE_NOT_WRITTEN = "Not written.";
export const NAME_NOT_READ = "(name not read)";
export const WRITE_A_RULE = "Write a rule";
// Said of an active rule while the installation is in recovery mode, as the CLI says it (cmd/bronzewardctl/rules.go).
export const RULE_WAITS_FOR_RECOVERY = "Approves nothing until recovery mode ends.";
export const RULE_RECOVERY_START ="This server was started for recovery: no rule can be written until it is restarted normally.";
export const WRITE_RULE_NOTE = "Choose what may be approved without you. Nothing is chosen at first except the release and the expiry.";
export const RULE_ROLE_NOTE = "The role shown is that of each machine's newest import. The server judges it from the release when a plan is made. No rule fits a control plane machine's plan.";
export const RULE_NO_RELEASE = "This cluster has no release to read content from.";
export const RULE_SENTENCE_LATER = "Choose a plan kind, machines and content to see what the rule records.";

// Deleting a cluster (persistence and API §3.6, ginsys/bronzeward#1418). The server answers codes, and these are their words; the
// command line's `cluster delete` (cmd/bronzewardctl/cluster_delete.go) says the same.
export const DELETE_CLUSTER = "Delete cluster";
export const DELETE_THIS_CLUSTER = "Delete this cluster";
export const DELETE_CLUSTER_NOTE = "Read what the deletion removes and what stays, then press once. Nobody types a name or a reason.";
export const DELETE_MACHINES_KEEP_RUNNING = "The machines keep running their configuration; Bronzeward changes nothing on them. The same Talos cluster can be connected again, as new records.";
export const DELETE_GOES = "Deleted with the cluster, by kind of record:";
export const DELETE_STAYS_HEAD = "Stays:";
export const DELETE_STAYS: Readonly<Record<string, string>> = {
  "shared-library": "the shared library, whole",
  "acts": "every act, unchanged: the identifiers an act names no longer resolve",
  "people-and-grants": "people, stored grants and their ends",
  "other-idempotency-records": "the idempotency records of other requests",
  "recovery-and-monitor-records": "recovery epochs and exits, and the dependency monitor's record",
};
export const DELETE_LEFT = "Left in the secret store for you to remove, data and metadata, with your own access to it:";
export const DELETE_SIGNING_KEY = "Until you remove the stored signing key, it can still sign an administrator's certificate for that cluster; removing it removes Bronzeward's copy and does not make the cluster stop trusting that authority.";
export const DELETE_REFUSED_NOW = "The server refuses the deletion while this work runs, and checks again when you press:";
export const DELETE_REFUSALS: Readonly<Record<string, string>> = {
  "publication": "a publication is queued or running",
  "ingestion": "an ingestion is running or paused; abandon it first",
  "operation": "an operation is committed, sending or verifying",
};
export const DELETE_NAMED = "Named here, and not a reason to stop:";
export const DELETE_WARNINGS: Readonly<Record<string, string>> = {
  "frozen-machine": "a machine is frozen",
  "unresolved-operation": "an operation's outcome is unknown",
  "waiting-plan": "a plan waits to be approved or run",
  "open-drift": "a machine has open drift",
  "recovery-mode": "the server is in recovery mode",
};
export const DELETE_NAMELESS_MACHINE = "a machine with no name";
export const deleteWord = (words: Readonly<Record<string, string>>, code: string) => words[code] ?? code;
export const DELETED_UNREAD = "The cluster was deleted. The server's record of it could not be read.";
export const deletedNotice =(name: string, records: number) => `Cluster ${name} was deleted, with ${records} records.`;

// The past deletions' view (persistence and API §3.6, ginsys/bronzeward#1419). A cluster or machine a deletion names keeps its name there, so a
// page that names one after it is gone reads "orchard (deleted)"; anything else that no longer resolves, once a deletion exists, is "a deleted record".
export const DELETIONS_NOTE = "Each row is a cluster an administrator deleted: who deleted it, when, what went with it and what is left in the secret store. The record keeps the cluster's and its machines' names after they are gone.";
export const NO_DELETIONS = "No cluster has been deleted.";
export const DELETION_NOT_FOUND = "This deletion is not recorded on this server.";
export const DELETED_CLUSTERS = "Deleted clusters";
export const ALL_DELETED_CLUSTERS = "All deleted clusters";
export const DELETED_RECORD = "a deleted record";
export const deletedName = (name: string) => `${name} (deleted)`;
export const deletionOf = (name: string) => `Deletion of ${name}`;

// The administrator talosconfig and kubeconfig (persistence and API §3.4, ginsys/bronzeward#1481 and #1486): each file holds a private key,
// the server keeps no copy and revokes none, so every case where the person may not have the file says that one may be out.
export type HandoutKind = "talosconfig" | "kubeconfig";
export const HANDOUT_PANEL = "Administrator access";
export const HANDOUT_BUTTON: Readonly<Record<HandoutKind, string>> = { talosconfig: "Download talosconfig", kubeconfig: "Download kubeconfig" };
export const HANDOUT_WHAT: Readonly<Record<HandoutKind, string>> = {
  talosconfig: "A talosconfig file with a private key that gives full Talos administrator access to this cluster's nodes until it expires. Nothing revokes it.",
  kubeconfig: "A kubeconfig file with a private key that gives full Kubernetes administrator access to this cluster whatever its own role bindings say, until it expires. Nothing revokes it. Its server is the cluster's recorded endpoint: where your machine cannot reach it, edit server in the file to an address the API server's certificate names. The cluster's audit log names the user bronzeward and the handout's act, which the Audit page lists with who asked.",
};
export const HANDOUT_WHERE = "Your browser saves a file where it saves downloads: keep it secret and delete it when you are done.";
export const HANDOUT_HOURS = "Hours it stays valid:";
export const HANDOUT_HOURS_HINT = "Empty: the server's default, at most 24 hours.";
export const HANDOUT_ASKING = "Asking for the file.";
export const HANDOUT_NO_ENDPOINT = "The file names no Talos address: give one to talosctl with -e.";
export const handoutServer = (server: string) => `The file's server is ${server}.`;
export const HANDOUT_MAY_EXIST = "A file may have been handed out; it stays valid until it expires and nothing revokes it.";
export const handoutNotReceived = (kind: HandoutKind) =>
  `A file was handed out for this request and you did not receive it. It stays valid until it expires and nothing revokes it. Press ${HANDOUT_BUTTON[kind]} again for a new one.`;
// A repeat's file reached this page and the browser would not take it.
export const handoutNotSavedHere = (kind: HandoutKind) =>
  `A file was handed out for this request and reached this page, but your browser did not save it. It stays valid until it expires and nothing revokes it. Press ${HANDOUT_BUTTON[kind]} again for a new one.`;
// The page cannot see whether the browser kept a download, so it says only that it asked.
export const HANDOUT_REPEAT_SAVED = "Your browser was asked to save the file.";
export const handoutSaved = (kind: HandoutKind, file: string, until: string) =>
  `Your browser was asked to save ${file} with your downloads. It expires ${until}. Nothing revokes it: keep it secret and delete it when you are done. If the file is not there, press ${HANDOUT_BUTTON[kind]} again.`;
export const handoutNotSaved = (kind: HandoutKind, cluster: string, until: string | undefined) =>
  `The ${kind} of cluster ${cluster} was handed out and not saved. It stays valid ${until === undefined ? "until it expires" : `until ${until}`}; nothing revokes it. Press ${HANDOUT_BUTTON[kind]} for a new one.`;
export const HANDOUT_SUPPLY_KEY = "Supply a first key for this cluster on the Connect a cluster page, then ask again.";
export const HANDOUT_SUPPLY_KUBERNETES_CA = "Supply a first key that holds the Kubernetes CA, then ask again: a talosconfig on the Connect a cluster page, or a secrets bundle or a control plane machine configuration with bronzewardctl cluster first-key.";
export const HANDOUT_STORE = "Bronzeward could not read the cluster's key from the secret store: check the store and the server's access to it.";
// The certificate authority that signs each file's certificate.
const HANDOUT_CA: Readonly<Record<HandoutKind, string>> = { talosconfig: "Talos", kubeconfig: "Kubernetes" };
export const handoutCaExpired = (kind: HandoutKind) =>
  `The cluster's ${HANDOUT_CA[kind]} CA certificate has expired: rotate the ${HANDOUT_CA[kind]} CA, then supply a first key.`;
const unit = (n: number, word: string) => (n === 1 ? `1 ${word}` : `${n} ${word}s`);
export const handoutLongest = (seconds: number) => {
  if (seconds < 3600) return "less than an hour, which this page cannot ask for: use bronzewardctl with --lifetime";
  const [h, m, s] = [Math.floor(seconds / 3600), Math.floor((seconds % 3600) / 60), Math.floor(seconds % 60)];
  const hours = unit(h, "hour");
  if (m === 0 && s === 0) return hours;
  const rest = `${m === 0 ? "" : ` ${unit(m, "minute")}`}${s === 0 ? "" : ` ${unit(s, "second")}`}`;
  return `${hours}${rest}; this page asks in whole hours, so give at most ${h}`;
};
export const handoutAboveMaximum = (seconds: number) => `The longest this server hands out is ${handoutLongest(seconds)}.`;
// This check moves with the clock, so it says nothing of an earlier attempt that got no answer.
export const handoutOutlasts = (kind: HandoutKind, seconds: number) =>
  `The cluster's ${HANDOUT_CA[kind]} CA certificate ends first: the longest it can give now is ${handoutLongest(seconds)}. If an answer was lost before this one, the Audit page shows whether a file was handed out; it needs the installation-wide viewer role, so ask someone who has it.`;
