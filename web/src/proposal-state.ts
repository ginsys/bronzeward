// What the page "Settings your machines share" says and sends (operator experience §5.11, ginsys/bronzeward#1385), apart from drawing it:
// the number of settings of a proposal, the words for whom it is for, why a machine or a group is left out, the name rule, the body
// of an acceptance and the confirmation. The page computes no verdict, no projection and no carve: the server serves them, and this
// file only words what it served. bronzewardctl says the same words (cmd/bronzewardctl/proposals.go).

import { isMap, isScalar, isSeq, parseAllDocuments } from "yaml";
import type { components } from "./api/v1";

type S = components["schemas"];
export type Proposal = S["Proposal"];
export type LeftOut = S["ProposalLeftOut"];
export type NotOffered = S["ProposalNotOffered"];

// The number of settings a fragment's text holds: its scalar values, each item of a list once, an empty mapping or list none.
// web/src/setting-count-cases.json holds the cases this and bronzewardctl's count are both tested on. A text that is not YAML counts none.
export function settingCount(text: string): number {
  // A fragment's text can hold several documents (the machine's and a KmsgLogConfig's): each counts.
  const docs = parseAllDocuments(text);
  if (docs.some((d) => d.errors.length > 0)) return 0;
  // A mapping counts its values, a list its items; a scalar, an alias and a missing value are one setting each.
  const count = (n: unknown): number =>
    isMap(n) ? n.items.reduce((t, pair) => t + count(pair.value), 0)
    : isSeq(n) ? n.items.reduce((t: number, item) => t + count(item), 0)
    : 1;
  // A document with no content at all (nothing between two ---) holds no setting; a value written null does.
  const bare = (c: unknown) => c === null || (isScalar(c) && c.value === null && !c.source);
  return docs.reduce((t, d) => t + (bare(d.contents) ? 0 : count(d.contents)), 0);
}

export const settingsWords = (n: number): string => (n === 1 ? "1 setting" : `${n} settings`);

// What a group's settings are common to: the title of its block (ginsys/bronzeward#1541).
export function forWhom(layer: string, role: string | null): string {
  if (layer === "cluster") return "Common to all machines";
  if (role === "controlplane") return "Common to control planes";
  if (role === "worker") return "Common to workers";
  return `${layer} ${role ?? ""}`.trim();
}

// The order of the blocks: all machines, control planes, workers.
export const groupRank = (layer: string, role: string | null): number => (layer === "cluster" ? 0 : role === "controlplane" ? 1 : role === "worker" ? 2 : 3);

// The fourth block, read only: what each machine keeps. Built only from what the server served (covers, left out, not offered).
export const STAYS_TITLE = "What stays on each machine";
export type MachineRow = { machine: string; shares: string[]; leftOut: LeftOut[] };
type Served = { proposals: readonly Proposal[]; leftOut: readonly LeftOut[]; notOffered: readonly NotOffered[] };

// One row for each machine: the titles of the blocks whose proposals cover it, and every reason it is left out. `machines` are the
// cluster's machines in the order to show; a machine only the answer names (the two reads are apart) follows them, and where the list
// could not be read (undefined) the machines the answer names are all there are, once each, in the order of the blocks.
export function machineRows(body: Served, machines: readonly string[] | undefined): MachineRow[] {
  const ranked = [...body.proposals].sort((a, b) => groupRank(a.layer, a.role) - groupRank(b.layer, b.role));
  const named = [...new Set([
    ...ranked.flatMap((p) => [...p.covers.map((c) => c.machine), ...p.leftOut.map((l) => l.machine)]),
    ...body.leftOut.map((l) => l.machine),
    ...body.notOffered.flatMap((g) => g.leftOut.map((l) => l.machine)),
  ])];
  const left = [...ranked.flatMap((p) => p.leftOut), ...body.leftOut, ...body.notOffered.flatMap((g) => g.leftOut)];
  return [...new Set([...(machines ?? []), ...named])].map((machine) => ({
    machine,
    shares: [...new Set(ranked.filter((p) => p.covers.some((c) => c.machine === machine)).map((p) => forWhom(p.layer, p.role)))],
    leftOut: left.filter((l) => l.machine === machine),
  }));
}

// What the row leaves on the machine, in words.
export function stayWords(row: MachineRow): string {
  if (row.shares.length > 0) return "Everything else in its imported configuration stays on the machine.";
  const rest = "All of its imported configuration stays on the machine.";
  return row.leftOut.length > 0 ? rest : `No proposal covers this machine. ${rest}`;
}

// "a", "a and b", "a, b and c".
export const joined = (names: readonly string[]): string => (names.length <= 1 ? (names[0] ?? "") : `${names.slice(0, -1).join(", ")} and ${names.at(-1)}`);

// The link of a cluster's page that opens the proposals.
export const SHARE_LINK = "Share settings between machines";

export const PROJECTED ="Projected: the same configuration as the release applied to it.";
export const PROJECTED_NOTE = "Projected means Bronzeward compared the texts as the proposal would leave them with those of the applied release. It does not show what a machine receives or runs, and a change made since, such as a rename or another draft's change, is not in it. After publishing, ask the check on each machine; its answer is the one that stands.";
export const SHARED_NOTE = "Accepting makes these settings a fragment, which everyone who can read fragments can read. A secret that nobody marked and that Talos does not mark is shared with them. Read the settings first.";
export const NOTHING_CHANGES = "Nothing changes until you accept, publish and apply.";
// "1 machine", "4 machines".
export const machinesWords = (n: number): string => (n === 1 ? "1 machine" : `${n} machines`);

// `machines` is the number of the cluster's machines, or undefined where the machine list could not be read: the sentence then names none.
export const COMPARED = (machines: number | undefined, cluster: string, found: boolean) => {
  const compared = `Bronzeward compared the imported configuration of ${machines === undefined ? "the machines" : machinesWords(machines)} of ${cluster}`;
  return found
    ? `${compared} and found settings that repeat. Each proposal below moves them into a fragment and takes them out of those machines' imported configuration. ${NOTHING_CHANGES}`
    : `${compared}. ${NOTHING_CHANGES}`;
};

const SECRET_WHERE = "This machine's configuration holds a secret where a comparison of texts cannot decide, so it is left out.";

// Why a machine is left out, as the table of §5.11 says it. `places` are the places of a not-same machine's differences, as the check
// shows them: source text, so the caller shows them under the rules of the settings themselves.
export function leftOutWords(l: LeftOut, places: readonly string[]): string {
  if (l.verdict === "not-same") return `This machine would get different settings: ${places.join("; ")}.`;
  switch (l.reason) {
    case "unsupported-reference":
    case "key-differs": return SECRET_WHERE;
    case "not-composed": return "Bronzeward could not compose this machine's configuration, or not in time.";
    case "not-readable": return "You may not read this machine's imported configuration.";
    case "release-waits": return "A release is waiting to be applied to this machine. Apply it first.";
    case "assignment-full": return "Bronzeward keeps room for one fragment from each group this machine is in, whether or not a proposal is offered for it, and this machine's assignment has no room left for them.";
    case "no-applied": return "This machine has no applied configuration yet.";
    case "recovery-mode-active": return "This machine's recovery is not accounted for yet.";
  }
  // The table also names "renderer", which this API revision does not list: said as the table says it, never as a guess.
  if ((l.reason as string | undefined) === "renderer") return "This machine's configuration was released for a Talos version that this server does not compose, so the two cannot be compared.";
  return `Left out, reason ${String(l.reason)} (this console does not know it).`;
}

// Why a group offers no proposal.
export function whyNotOffered(why: NotOffered["why"]): string {
  switch (why) {
    case "one-machine": return "Only one machine";
    case "nothing-common": return "No setting is shared";
    case "too-large": return "Too large for one fragment";
    case "none-covered": return "Fewer than two machines could be compared as the same";
  }
  return `No proposal, reason ${String(why)} (this console does not know it)`;
}

// What a cluster with no proposal says: only when every group is nothing-common or one-machine does it say that no setting repeats.
export function nothingToPropose(notOffered: readonly NotOffered[]): string {
  return notOffered.length > 0 && notOffered.every((g) => g.why === "nothing-common" || g.why === "one-machine")
    ? "No setting repeats on enough machines." : "Nothing can be proposed now.";
}

// A fragment's name: 1 to 63 lowercase letters, digits and inner hyphens.
export const NAME = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;
export const NAME_RULE = "A name is 1 to 63 lowercase letters, digits and hyphens, and begins and ends with a letter or a digit.";

// What is wrong with the names of the ticked proposals, by proposal: a name that is not valid or that another ticked one repeats.
export function nameProblems(picked: readonly { proposal: string; name: string }[]): ReadonlyMap<string, string> {
  const out = new Map<string, string>();
  for (const p of picked) {
    if (!NAME.test(p.name)) out.set(p.proposal, NAME_RULE);
    else if (picked.some((o) => o.proposal !== p.proposal && o.name === p.name)) out.set(p.proposal, "Another ticked proposal has this name.");
  }
  return out;
}

// The body of one acceptance: the fingerprint of the read, and for each ticked proposal its default name, the fragment's name and the
// machines the person was shown (the machines that proposal covers in that read).
export const MAX_ACCEPTED = 3;
export function acceptBody(fingerprint: string, picked: readonly { proposal: Proposal; name: string }[]): S["ProposalAcceptInput"] {
  return { fingerprint, accept: picked.map((p) => ({ proposal: p.proposal.name, name: p.name, machines: p.proposal.covers.map((c) => c.machine) })) };
}

export const draftTitle = (cluster: string) => `Share settings of ${cluster}`;

// The one sentence group above Accept. `where` says the draft: an empty one that is offered, or a new one that is made.
export function confirmation(p: { names: readonly string[]; where: string; machines: readonly string[] }): string {
  const frag = p.names.length === 1 ? "fragment" : "fragments";
  return `This puts the ${p.names.length} ticked ${frag}, ${joined(p.names)}, into ${p.where}, takes the same settings out of the imported configuration of ${joined(p.machines)}, and adds the ${frag} to each machine's assignment. `
    + "Nothing is published and nothing reaches a machine until you publish the draft and a plan is approved. "
    + "The settings become readable to everyone who can read fragments. "
    + `Bronzeward projected that each of the ${p.machines.length} machines gets the same configuration; that compares texts only.`;
}

// A read the page needs for accepting could not be read: the proposals stay, with counts where a machine would be named, and only
// the draft choice is off where the drafts could not be read.
export const NAMES_UNREAD = "The machine names could not be read, so no machine is named below.";
export const NAMES_OFF = "the machine names could not be read; read them again";
export const DRAFTS_UNREAD = "The draft choice is off: the drafts could not be read.";
export const DRAFTS_OFF = "the drafts could not be read; read them again";
// While the list is read again it still shows the old drafts, so a choice made from it could miss one.
export const DRAFTS_READING = "the drafts are being read again";
// What one proposal covers and leaves out, as counts.
export const coversCount = (covers: number, leftOut: number): string =>
  `It covers ${machinesWords(covers)}${leftOut > 0 ? ` and leaves out ${machinesWords(leftOut)}` : ""}.`;

export const ACCEPTED = "Accepted. Publish the draft to continue.";
export const NOTHING_TICKED = "tick at least one proposal";
export const TOO_MANY = `tick at most ${MAX_ACCEPTED} proposals`;
export const DRAFT_GONE = "That draft cannot be used now, so nothing was written. The drafts are read again below.";
export const STALE_INPUT = "These machines changed since you read the proposals, so nothing was written. The proposals are read again below.";
export const DRAFT_NOT_CLEAN = "That draft already holds changes. Use an empty draft, or discard it.";
export const NAME_TAKEN = (cluster: string) => `A fragment with that name exists in ${cluster}. Choose another name.`;
export const NOT_ONCE = "Not written: a proposal can be accepted once.";
export const NEEDS_TWO = "Not written: a proposal needs at least two of its own machines.";
export const BAD_NAME = "Not written: the name is not valid or is used twice.";
export const DEADLINE = "Bronzeward could not finish checking in time, so nothing was written. Try again.";
export const RECOVERY = "This server was started for recovery: nothing can be accepted until it is restarted normally.";

// What §5.11 says of a refusal of the acceptance, by its code and rule; undefined where the page says only what every write says.
export function refusedWords(code: string, rule: string | undefined, cluster: string): string | undefined {
  if (code === "stale-input") return STALE_INPUT;
  if (code === "conflict" && rule === "draft-not-clean") return DRAFT_NOT_CLEAN;
  if (code === "conflict" && rule === "name-taken") return NAME_TAKEN(cluster);
  if (code === "validation-failed" && rule === "proposal") return NOT_ONCE;
  if (code === "validation-failed" && rule === "machines") return NEEDS_TWO;
  if (code === "validation-failed" && rule === "name") return BAD_NAME;
  if (code === "dependency-unavailable" && rule === "deadline") return DEADLINE;
  if (code === "recovery-mode-active") return RECOVERY;
  return undefined;
}
