// What the draft page says (docs/design/console-pages.md §5.9, ginsys/bronzeward#1352): one badge, the draft's four
// steps and one next step, drawn from the draft's `state`, the release built from it and, for a published draft, where
// each machine of that release stands (§4). Nothing here reads; no text holds an identifier or a revision number.
// A fact not read gives no claim.

import type { components } from "./api/v1";
import { adoptedPending, adoptedWords } from "./adoption.ts";
import { applyPath } from "./apply.ts";
import { type Bar, type BarAction, type Tone, ADOPT_MEANS, APPLY_STEP } from "./cluster-state.ts";
import type { Seen } from "./cluster-state.ts";
import { publishPath } from "./draft-paths.ts";
import { driftPath } from "./plan.tsx";
import { when } from "./states.tsx";

type S = components["schemas"];
type Draft = S["DraftBody"];

export type DraftState = "open" | "published" | "discarded" | "other";
export const stateOf = (d: Pick<Draft, "state">): DraftState => (d.state === "open" || d.state === "published" || d.state === "discarded" ? d.state : "other");

// An imported configuration the draft holds. Not every one waits to be adopted: an accepted split holds thinner copies of
// the imports of machines adopted before (`ToAdopt`).
export const holdsImports = (d: Pick<Draft, "entries">) => d.entries.some((e) => (e as { kind?: unknown }).kind === "import-base");

// The machines of a draft's imports that nothing is applied on, as far as the machines were read.
export type ToAdopt = { kind: "reading" } | { kind: "unread" } | { kind: "read"; machines: readonly string[] };
const someToAdopt = (a: ToAdopt) => a.kind === "read" && a.machines.length > 0;

export function draftBadge(d: Pick<Draft, "state" | "entries">, adoption: ToAdopt = { kind: "reading" }): { word: string; tone: Tone } {
  switch (stateOf(d)) {
    case "open": return { word: holdsImports(d) && someToAdopt(adoption) ? "Open, imports not adopted" : "Open, not published", tone: "amber" };
    case "published": return { word: "Published", tone: "grey" };
    case "discarded": return { word: "Discarded", tone: "grey" };
    case "other": return { word: "State not shown", tone: "grey" };
  }
}

export const DISCARDED_LINE = "Discarded. Nothing from it was published.";
export const OPEN_STEP = "Read what this draft changes on the Change step, then publish it on the Publish step.";
export const ADOPT_STEP = `Read the entries, then adopt the machines on the Publish step. ${ADOPT_MEANS}`;
export const EMPTY_STEP = "Nothing to publish: add an entry.";
export const NOTHING_LEFT = "Nothing is left to do here.";
export const RELEASE_NOT_READ = "The release was not read.";
export const ADOPTION_UNREAD = "Whether the imported machines are adopted was not read.";
export const ADOPTION_READING = "Reading whether the imported machines are adopted.";
const ON_THE_CLUSTER = "The next step is on the cluster's page.";
export const ADOPTED_STEP = `Adopted. Adopting sent nothing. ${ON_THE_CLUSTER}`;
export const NO_RELEASE = "No release of this draft was found.";

// The release built from a published draft, as the search over the releases found it.
export type ReleaseRead = { kind: "reading" } | { kind: "unread" } | { kind: "none" } | { kind: "found"; release: S["ReleaseBody"] };

// One machine of the release against that release (design §4, lines 1 to 6): the first that holds gives the reading.
export type Reading = "unknown" | "running" | "waits" | "to-start" | "approved" | "replaced" | "unselected" | "drift" | "applied" | "nothing" | "adopted" | "not-applied" | "unadopted" | "unread";
// `words` says what an adopted machine's release is against what was read from it.
export interface Standing { machine: string; reading: Reading; operation?: string; plan?: string; words?: string }

// `plans` maps a plan id to its body, or null where that read failed.
export function standingOf(machine: string, seen: Seen, release: string, plans: Readonly<Record<string, S["PlanBody"] | null | undefined>>): Standing {
  if (seen === undefined) return { machine, reading: "unread" };
  const p = seen.position;
  const m = p.machine;
  if (p.operation !== null) {
    const plan = plans[p.operation.plan];
    if (plan === undefined || plan === null) return { machine, reading: "unread" };
    if (plan.release === release) return { machine, reading: p.operation.state === "unresolved" ? "unknown" : "running", operation: p.operation.id };
  }
  if (p.plan !== null && p.plan.release === release) {
    const reading = p.plan.state !== "approved" || p.plan.approvalCurrent !== true ? "waits" : p.plan.awaitsApplyStart ? "to-start" : "approved";
    return { machine, reading, plan: p.plan.id };
  }
  if (m.desired !== null && m.desired !== release) return { machine, reading: "replaced" };
  if (m.openDrift !== null) return { machine, reading: "drift" };
  // With no release selected nothing was compared with this one, and the server makes no apply plan for it (plans.go:292-298).
  if (m.desired === null && m.applied !== null && m.applied.release !== release) return { machine, reading: "unselected" };
  if (!m.pendingConvergence && m.applied !== null) return { machine, reading: m.applied.release === release ? "applied" : "nothing" };
  // No Applied configuration at all: the server refuses an apply-config plan there ("adopt it first", internal/api/plans.go:296-298),
  // so the machine is told apart from one that only has a release to apply, and its step is adoption.
  if (m.applied === null) return { machine, reading: "unadopted" };
  if (m.applied.release === release && adoptedPending(m)) return { machine, reading: "adopted", words: adoptedWords(m) };
  return { machine, reading: "not-applied" };
}

export const READING_WORDS: Record<Reading, string> = {
  unknown: "outcome unknown", running: "applying", waits: "waits for approval", "to-start": "waits to start", approved: "approved", replaced: "another release selected", unselected: "without a selected release",
  drift: "changed on the machine", applied: "applied", nothing: "nothing to apply", adopted: "adopted", "not-applied": "not applied yet", unadopted: "not adopted yet", unread: "not read",
};
const ORDER = Object.keys(READING_WORDS) as Reading[];
// "9 applied, 1 waits for approval", in the order a person acts.
export function groups(s: readonly Standing[]): { reading: Reading; machines: readonly string[] }[] {
  return ORDER.flatMap((r) => { const machines = s.filter((x) => x.reading === r).map((x) => x.machine); return machines.length === 0 ? [] : [{ reading: r, machines }]; });
}

// `blocked`: nothing to do on the step until something else happens (a machine with no selected release has no plan to approve).
// `unneeded`: an adoption left nothing to approve or apply.
export type Mark = "done" | "current" | "later" | "unread" | "blocked" | "unneeded";
export interface Step { name: "Change" | "Publish" | "Approve" | "Applied"; mark: Mark }
const NAMES = ["Change", "Publish", "Approve", "Applied"] as const;
const steps = (...marks: Mark[]): Step[] => NAMES.map((name, i) => ({ name, mark: marks[i]! }));

// Standings undefined: not read yet. The steps past Publish then claim nothing.
export function draftSteps(state: DraftState, release: ReleaseRead, standings: readonly Standing[] | undefined): Step[] {
  if (state === "open") return steps("current", "later", "later", "later");
  if (state !== "published") return [];
  if (release.kind !== "found" || standings === undefined || standings.some((s) => s.reading === "unread")) return steps("done", "done", "unread", "unread");
  const is = (...r: Reading[]) => standings.some((s) => r.includes(s.reading));
  if (is("waits", "not-applied", "unadopted")) return steps("done", "done", "current", "later");
  // A plan that waits to be started is approved: what is left is its apply.
  if (is("running", "unknown", "approved", "to-start", "drift")) return steps("done", "done", "done", "current");
  // Only machines with no selected release are left: no plan can be made for them, so there is nothing to approve yet.
  if (is("unselected")) return steps("done", "done", "blocked", "later");
  if (is("adopted")) return steps("done", "done", "unneeded", "unneeded");
  return steps("done", "done", "done", "done");
}

const counted = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;
// A reading's words for `n` machines.
export const readingWords = (r: Reading, n: number): string =>
  r === "waits" && n > 1 ? "wait for approval" : r === "to-start" && n > 1 ? "wait to start" : READING_WORDS[r];

// Where a release's machines stand, as one badge: "9 applied, 1 waits for approval", or "Replaced" once every one of them
// has another release selected.
export function releaseState(standings: readonly Standing[]): { word: string; tone: Tone } {
  if (standings.length === 0) return { word: "No machine", tone: "grey" };
  const is = (...r: Reading[]) => standings.some((s) => r.includes(s.reading));
  if (is("unread")) return { word: "Not read", tone: "grey" };
  if (standings.every((s) => s.reading === "replaced")) return { word: "Replaced", tone: "grey" };
  return {
    word: groups(standings).map((g) => `${g.machines.length} ${readingWords(g.reading, g.machines.length)}`).join(", "),
    tone: is("unknown", "drift") ? "red" : is("waits", "to-start", "not-applied", "unadopted", "unselected") ? "amber" : is("running", "approved") ? "blue" : "green",
  };
}

const open =(to: string, label: string, needs: BarAction["needs"] = []): BarAction => ({ to, label, needs, filled: true });
const say = (text: string, action?: BarAction): Bar => ({ stage: undefined, label: "Next step", text, action });

// A draft's one next step. The press of Publish and of Adopt is on the Publish step's page (ginsys/bronzeward#1542), so an
// open draft's bar links to that page.
export function draftBar(d: Pick<Draft, "id" | "state" | "entries">, release: ReleaseRead, standings: readonly Standing[] | undefined, adoption: ToAdopt = { kind: "reading" }): Bar {
  switch (stateOf(d)) {
    case "other": return say("This draft's state is not one this page knows, so no step is named.");
    case "discarded": return say(NOTHING_LEFT);
    case "open":
      if (d.entries.length === 0) return say(EMPTY_STEP);
      if (holdsImports(d) && adoption.kind === "reading") return say(ADOPTION_READING);
      // Machines that were not read keep Adopt, whose press reads them again.
      return holdsImports(d) && (adoption.kind === "unread" || someToAdopt(adoption)) ? say(adoption.kind === "unread" ? `${ADOPTION_UNREAD} ${ADOPT_STEP}` : ADOPT_STEP, open(publishPath(d.id), "Adopt these machines", ["warden"])) : say(OPEN_STEP, open(publishPath(d.id), "Publish this draft", ["publisher"]));
  }
  if (release.kind === "reading") return say("Published. Reading its release.");
  if (release.kind === "unread") return say(`Published. ${RELEASE_NOT_READ}`);
  if (release.kind === "none") return say(`Published. ${NO_RELEASE}`);
  // The Publish step offers Adopt for the machines this draft imported, so the bar names it only where the draft holds every unadopted
  // one; a machine imported by an earlier draft is adopted on its own page.
  const imported = new Set(d.entries.flatMap((e) => (e.kind === "import-base" && "machine" in e ? [e.machine] : [])));
  const here = standings?.every((s) => s.reading !== "unadopted" || imported.has(s.machine)) !== false;
  const published = `Published ${when(release.release.publishedAt)}.`;
  const bar = releaseBar(release.release, standings, published, here ? "below" : "machine");
  // Only the release offers Apply; its draft links it (ginsys/bronzeward#1683).
  if (bar.action?.to !== applyPath(release.release.id)) return bar;
  const behind = standings!.filter((s) => s.reading === "not-applied").length;
  return say(`${published} ${counted(behind, "machine is", "machines are")} not applied yet. Apply is on the release.`, open(`/releases/${encodeURIComponent(release.release.id)}`, "Open the release"));
}

// The next step of a release, from where each of its machines stands. `lead` opens the sentence where the page's title does
// not say it. `adopt` says where the unadopted machines are adopted: on this page (the release's draft, which has Adopt
// below), on the release's draft, which imported all of them, or each on its own page; "pending" while the draft is read,
// so no link is drawn that would be swapped for another under a person's focus.
export function releaseBar(r: S["ReleaseBody"], standings: readonly Standing[] | undefined, lead: string, adopt: "below" | "draft" | "machine" | "pending"): Bar {
  const after = (text: string) => (lead === "" ? text : `${lead} ${text}`);
  if (standings === undefined) return say(after("Reading where each machine stands."));
  const of = (...k: Reading[]) => standings.filter((s) => k.includes(s.reading));
  const unread = of("unread").length;
  if (unread > 0) return say(after(`The state of ${counted(unread, "machine", "machines")} was not read, so no step is named.`));
  const [unknown] = of("unknown");
  if (unknown !== undefined) return say(after(`The outcome of an operation on ${counted(of("unknown").length, "machine", "machines")} is not yet established. The controller keeps examining it.`), open(`/operations/${unknown.operation}`, "Open the operation"));
  const drifted = of("drift");
  if (drifted.length > 0) return say(after(`${counted(drifted.length, "machine was", "machines were")} changed on the machine: adopt or revert.`), open(driftPath(drifted[0]!.machine), "Decide on the change"));
  const waiting = of("waits");
  if (waiting.length > 0) return say(after(`${counted(waiting.length, "plan waits", "plans wait")} for approval by a warden.`), open(`/plans/${waiting[0]!.plan}`, waiting.length > 1 ? "Read the first plan" : "Read the plan"));
  const toStart = of("to-start");
  if (toStart.length > 0) return say(after(`${counted(toStart.length, "approved plan waits", "approved plans wait")} for a warden to start the apply.`), open(`/plans/${toStart[0]!.plan}`, toStart.length > 1 ? "Open the first plan" : "Open the plan"));
  const running = of("running", "approved");
  if (running.length > 0) return say(after(`${counted(running.length, "plan is", "plans are")} approved or running. Wait for Bronzeward.`));
  const unadopted = of("unadopted").length;
  if (unadopted > 0) {
    const not = `${counted(unadopted, "machine is", "machines are")} not adopted yet`;
    if (adopt === "below") return say(after(`${not}: adopt ${unadopted === 1 ? "it" : "them"} on the Publish step.`), open(publishPath(r.draft), "Adopt these machines", ["warden"]));
    if (adopt === "pending") return say(after(`${not}.`));
    if (adopt === "draft") return say(after(`${not}.`), open(publishPath(r.draft), "Review and adopt", ["warden"]));
    return say(after(`${not}. A machine's own page makes its adopt plan.`), open(`/machines/${of("unadopted")[0]!.machine}`, "Open the machine"));
  }
  if (of("not-applied").length > 0) return say(after(APPLY_STEP), open(applyPath(r.id), "Apply to machines", ["publisher"]));
  const unselected = of("unselected").length;
  if (unselected > 0) return say(after(`${counted(unselected, "machine has", "machines have")} no release selected, so nothing can be applied to ${unselected === 1 ? "it" : "them"}.`));
  const replaced = of("replaced").length;
  const all = replaced > 0 && replaced === standings.length;
  // Desired can go back to an older release (an adoption), so the sentence does not say which release is later.
  const other = replaced === 0 ? "" : `Another release is selected on ${all ? "every machine" : counted(replaced, "machine", "machines")}. `;
  const adopted = of("adopted").length;
  if (adopted > 0) {
    const text = adopted === standings.length ? ADOPTED_STEP : `${adopted} of ${standings.length} machines ${adopted === 1 ? "is" : "are"} adopted. ${ON_THE_CLUSTER}`;
    return say(after(`${other}${text}`), open(`/clusters/${encodeURIComponent(r.cluster)}`, "Open the cluster"));
  }
  return { stage: undefined, label: all ? "Nothing to do" : "Up to date", text: after(`${other}${NOTHING_LEFT}`), action: undefined };
}
