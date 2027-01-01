// What the cluster page says (docs/design/console-pages.md §4, ginsys/bronzeward#1352): one badge per
// machine, the counts, one next step for the cluster and the path strip of its first time. Each is
// drawn from the machines' positions (persistence and API §9.3) and the drafts and releases the page
// reads; nothing here reads, and no text holds an identifier. A fact not read gives no claim.
// The Machines and Clusters lists draw their states from here too, so no page words a machine's state itself.

import type { components } from "./api/v1";
import { ADOPTED, adoptedPending, adoptedWords } from "./adoption.ts";
import { applyPath } from "./apply.ts";
import { machineText, sharedAddresses } from "./machines.tsx";
import { held, nextStep, type Position } from "./nextstep.tsx";
import { driftPath } from "./plan.tsx";
import { proposalsPath } from "./proposal-paths.ts";
import type { Role } from "./shell.tsx";
import { draftName, draftText, releaseTitle } from "./titles.ts";
import { when } from "./states.tsx";
import { safeWord } from "./safe.ts";

type S = components["schemas"];

// One machine's position as read, with the recovery mode of that answer; undefined while not read.
export type Seen = { position: Position; recovery: boolean } | undefined;

export interface Facts {
  cluster: string;
  machines: readonly S["MachineBody"][];
  // In the order of `machines`.
  positions: readonly Seen[];
  drafts: readonly S["DraftBody"][];
  releases: readonly S["ReleaseBody"][];
}

export type Tone = "green" | "amber" | "blue" | "red" | "grey";
type Key =
  | "unknown" | "waits" | "to-start" | "drift" | "recovery" | "import-stalled" | "import-paused" | "not-imported" | "imported" | "reimported" | "not-applied"
  | "approved" | "applying" | "importing" | "adopted" | "up-to-date" | "frozen" | "other" | "unread";
export interface Badge { key: Key; word: string; tone: Tone }

// In the order a person acts, which is also the order of the counts. `one` and `many` follow a count.
export const KINDS: readonly { key: Key; word: string; tone: Tone; one: string; many: string }[] = [
  { key: "unknown", word: "Outcome unknown", tone: "red", one: "with an unknown outcome", many: "with an unknown outcome" },
  { key: "recovery", word: "In recovery", tone: "red", one: "in recovery", many: "in recovery" },
  { key: "drift", word: "Changed on the machine", tone: "red", one: "changed on the machine", many: "changed on the machine" },
  { key: "import-stalled", word: "Importing", tone: "red", one: "import stalled", many: "imports stalled" },
  { key: "waits", word: "Waits for approval", tone: "amber", one: "waits for approval", many: "wait for approval" },
  { key: "to-start", word: "Waits to start", tone: "amber", one: "waits to start", many: "wait to start" },
  { key: "import-paused", word: "Importing", tone: "amber", one: "import waits for review", many: "imports wait for review" },
  { key: "imported", word: "Imported", tone: "amber", one: "imported", many: "imported" },
  { key: "reimported", word: "Imported again", tone: "amber", one: "with a new import to publish", many: "with a new import to publish" },
  { key: "not-applied", word: "Release not applied yet", tone: "amber", one: "release not applied yet", many: "releases not applied yet" },
  { key: "not-imported", word: "Not imported", tone: "amber", one: "not imported", many: "not imported" },
  { key: "importing", word: "Importing", tone: "blue", one: "importing", many: "importing" },
  { key: "approved", word: "Approved", tone: "blue", one: "approved", many: "approved" },
  { key: "applying", word: "Applying", tone: "blue", one: "applying", many: "applying" },
  { key: "adopted", word: "Adopted", tone: "green", one: "adopted", many: "adopted" },
  { key: "up-to-date", word: "Up to date", tone: "green", one: "up to date", many: "up to date" },
  { key: "frozen", word: "Frozen", tone: "grey", one: "frozen", many: "frozen" },
  { key: "other", word: "State not shown", tone: "grey", one: "with no state shown", many: "with no state shown" },
  { key: "unread", word: "State not read", tone: "grey", one: "not read", many: "not read" },
];
const kind = (key: Key) => KINDS.find((k) => k.key === key)!;
const badge = (key: Key): Badge => ({ key, word: kind(key).word, tone: kind(key).tone });

export { ADOPTED };

const inRecovery =(m: S["MachineBody"], recovery: boolean) => m.scopeState !== "normal" && m.scopeState !== "released" ? true : recovery && m.scopeState !== "released";

function key({ position: p, recovery }: NonNullable<Seen>): Key {
  const m = p.machine;
  if (p.operation?.state === "unresolved") return "unknown";
  if (inRecovery(m, recovery)) return "recovery";
  if (p.operation !== null) return "applying";
  // Work under way comes before an open change and a freeze, in the position's own order (persistence and API §9.3):
  // a revert's or a drift adoption's plan and import are drawn while the change is still open.
  if (p.plan !== null) return p.plan.state !== "approved" || p.plan.approvalCurrent !== true ? "waits" : p.plan.awaitsApplyStart ? "to-start" : "approved";
  if (p.step === "import-running") return "importing";
  if (p.step === "import-paused" || p.step === "import-stalled") return p.step;
  if (p.step === "draft-to-publish") return m.applied === null ? "imported" : "reimported";
  if (m.openDrift !== null) return "drift";
  if (m.frozen) return "frozen";
  if (m.applied === null) return m.desired !== null ? "imported" : "not-imported";
  if (m.pendingConvergence) return adoptedPending(m) ? "adopted" : "not-applied";
  // Done only where the position says no-step: a step this client does not know claims nothing (§2.3).
  return m.desired !== null && p.step === "no-step" ? "up-to-date" : "other";
}

export const badgeOf = (seen: Seen): Badge => badge(seen === undefined ? "unread" : key(seen));

export interface Chip extends Badge { count: number; text: string }
// `keep` is a picked count that stands, also with 0, while rows are still being read.
export function chips(f: Pick<Facts, "positions">, keep?: string): Chip[] {
  const keys = f.positions.map((s) => badgeOf(s).key);
  return KINDS.flatMap((k) => {
    const count = keys.filter((x) => x === k.key).length;
    return count === 0 && k.key !== keep ? [] : [{ ...badge(k.key), count, text: `${count} ${count === 1 ? k.one : k.many}` }];
  });
}

// The cluster's own badge: the worst state of its machines with how many are in it. A machine whose position was not
// read comes first of all, as in the next-step bar (`clusterBar`): the cluster's word never hides that something is unknown.
const WORST: readonly Tone[] = ["red", "amber", "blue", "grey", "green"];
export function titleBadge(f: Facts): { word: string; tone: Tone } | undefined {
  const counted = chips(f);
  const worst = counted.find((c) => c.key === "unread") ?? WORST.flatMap((t) => counted.filter((c) => c.tone === t))[0];
  if (worst === undefined) return undefined;
  // A word with no count speaks for every machine.
  const every = worst.count === f.machines.length;
  if (every && worst.key === "imported") return { word: "Imported, not managed yet", tone: worst.tone };
  if (every && worst.key === "up-to-date") return { word: worst.word, tone: worst.tone };
  return { word: worst.text, tone: worst.tone };
}

export function releaseName(id: string, f: Pick<Facts, "releases" | "drafts">): string {
  const r = f.releases.find((x) => x.id === id);
  if (r === undefined) return "a release not read";
  return releaseTitle(r, f.drafts.find((d) => d.id === r.draft)) ?? `a release published ${when(r.publishedAt)}`;
}

// A cluster's line of Talos versions: which one its configuration is written for, then how many of its machines run
// which minor version, newest first (`run`, the link to them), then what is not known (`rest`). A machine with no such
// member is from a server below API revision 72: the line then says nothing of the machines.
export function talosLine(contract: string, machines: readonly S["MachineBody"][]): { written: string; run?: string; rest?: string } {
  const written = `Configuration written for Talos ${safeWord(contract)}.`;
  const count = new Map<string, number>();
  let unread = 0;
  for (const { runningTalos: r } of machines) {
    if (r === undefined) return { written };
    if (r === null) unread++;
    else {
      // By the numbers, as the command line counts them: "v1.09" and "v1.9" are one minor version.
      const m = /^v(\d+)\.(\d+)/.exec(r.version);
      const minor = m === null ? safeWord(r.version) : `v${Number(m[1])}.${Number(m[2])}`;
      count.set(minor, (count.get(minor) ?? 0) + 1);
    }
  }
  if (count.size === 0) return unread === 0 ? { written } : { written, rest: "No Talos version read from its machines yet." };
  const each = [...count].sort(([a], [b]) => b.localeCompare(a, "en", { numeric: true })).map(([v, n]) => `${v} (${n})`);
  const last = each.pop()!;
  const run = `Machines run ${each.length === 0 ? last : `${each.join(", ")} and ${last}`}.`;
  return unread === 0 ? { written, run } : { written, run, rest: `Not read: ${unread}.` };
}

export const draftTitle = (d: S["DraftBody"]): string => draftText(d) ?? `${draftName(d)}, revision ${d.revision}`;

export const showsStrip = (releases: readonly S["ReleaseBody"][], cluster: string): boolean =>
  releases.filter((r) => r.cluster === cluster && r.sources.some((s) => s.kind === "fragment")).length <= 1;

export const STEPS = ["Connect", "Adopt", "Share settings", "Publish", "Apply", "Up to date"] as const;

export interface BarAction { to: string; label: string; needs: readonly Role[]; filled: boolean }
// `stage` is the strip's current step, from 1; 7 when every step is done; undefined for a state outside the steps.
// A label other than "Next step" says nothing is left to do: "Up to date" for a cluster or a machine, "Nothing to do" for a plan.
export interface Bar { stage: number | undefined; label: "Next step" | "Up to date" | "Nothing to do"; text: string; action: BarAction | undefined }

const go = (to: string, label: string, needs: readonly Role[] = []): BarAction => ({ to, label, needs, filled: true });
const say = (stage: number | undefined, text: string, action?: BarAction): Bar => ({ stage, label: "Next step", text, action });
const counted = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;
const stored = (n: number, of: number) => `${n} of ${of} ${of === 1 ? "import is" : n === 1 ? "imports is" : "imports are"} stored.`;
// Starting an import is a warden's (the import form).
const importIt = (machine: string) => go(`/ingestions/new?machine=${machine}`, "Import this machine", ["warden"]);
const notImported = (n: number) => `${counted(n, "machine is", "machines are")} not imported yet.`;
const createDraft = (cluster: string, filled: boolean): BarAction => ({ to: `/drafts/new?cluster=${encodeURIComponent(cluster)}`, label: "Create draft", needs: ["author"], filled });

export const ADOPT_MEANS = "Adopting records what each machine runs as its starting point. Nothing is sent to a machine.";
export const NO_FRAGMENT_YET = "No release of this cluster uses a fragment yet. What you add is a patch on top of each machine's imported configuration.";
// After adopting, the settings several machines repeat are proposed as fragments (ginsys/bronzeward#1541). With one machine there is nothing to share.
export const SPLIT_STEP = "Split what you imported into shared parts: what several machines repeat becomes a fragment, and the rest stays on each machine. Or create a draft and add a fragment yourself.";
export const SPLIT_LABEL = "Split what you imported into shared parts";
export const ONE_MACHINE = "One machine has nothing to share with another.";
export const OPEN_DRAFT_STEP = "Add a fragment and give it to the machines that should get it, then publish. Publishing sends nothing to a machine.";
export const APPLY_STEP = "Read what each machine would receive, then apply. Nothing reaches a machine until a plan is approved.";

// A read of the drafts or of the releases that gave no answer (not one still loading or discarded). The machines and their states need
// neither list; the cluster's step needs both, so it names none (ginsys/bronzeward#1352).
export const failedRead = (kind: string): boolean => kind !== "ok" && kind !== "loading" && kind !== "discarded";
export type Lacking = "drafts" | "releases" | "drafts and releases";
export const lacking = (drafts: string, releases: string): Lacking | undefined =>
  failedRead(drafts) ? (failedRead(releases) ? "drafts and releases" : "drafts") : failedRead(releases) ? "releases" : undefined;
export const listsNotRead = (what: Lacking): Bar => say(undefined, `The ${what} of this cluster could not be read, so no step is named for the cluster.`);
// What the cluster page's bar says until the lists and the positions answered.
export const READING_STEP: Bar = say(undefined, "Reading the next step.");

// Undefined where there is no cluster-wide fact to say anything from.
export function clusterBar(f: Facts): Bar | undefined {
  const total = f.machines.length;
  if (total === 0) return say(undefined, "No machine recorded. Connect with a talosconfig, or add one.");
  const unread = f.positions.filter((s) => s === undefined).length;
  if (unread > 0) return say(undefined, `The state of ${counted(unread, "machine", "machines")} was not read, so no step is named for the cluster.`);
  const seen = f.positions.map((s) => ({ p: s!.position, key: badgeOf(s).key }));
  const of = (...keys: Key[]) => seen.filter((x) => keys.includes(x.key)).map((x) => x.p);
  const shared = sharedAddresses(f.machines);
  const name = (p: Position) => machineText(p.machine, shared);
  const releases = f.releases.filter((r) => r.cluster === f.cluster);
  const fragments = releases.some((r) => r.sources.some((s) => s.kind === "fragment"));
  const [unknown] = of("unknown");
  if (unknown !== undefined) {
    return say(undefined, `The outcome of an operation on ${name(unknown)} is not yet established. The controller keeps examining it.`, go(`/operations/${unknown.operation!.id}`, "Open the operation"));
  }
  const recovering = of("recovery").length;
  if (recovering > 0) return say(undefined, `${counted(recovering, "machine is", "machines are")} in recovery. No step is offered here.`);
  const drifted = of("drift");
  if (drifted.length > 0) {
    return say(undefined, `${counted(drifted.length, "machine was", "machines were")} changed on the machine: adopt or revert.`, go(driftPath(drifted[0]!.machine.id), "Decide on the change"));
  }
  const unadopted = of("imported");
  const importing = of("importing", "import-paused", "import-stalled");
  // A stored import is counted from what shows one, never from what a badge leaves over: a machine nobody
  // started one for is counted on its own, whatever else holds for it.
  const stores = (p: Position) => p.step === "draft-to-publish" || p.machine.applied !== null || p.machine.desired !== null;
  const ready = seen.filter((x) => !importing.includes(x.p) && stores(x.p)).length;
  const imports = ready + importing.length;
  const unstarted = seen.filter((x) => !importing.includes(x.p) && !stores(x.p)).map((x) => x.p);
  const missing = of("not-imported");
  const stopped = of("import-stalled", "import-paused")[0];
  if (stopped !== undefined) {
    const why = stopped.step === "import-paused" ? "An import waits for review of the staged change."
      : "An import's runner has stopped: its lease lapsed and its staging is encrypted. Take it over to resume it, or abandon it.";
    return say(1, `${stored(ready, imports)} ${why}`, stopped.ingestion === null ? undefined : go(`/ingestions/${stopped.ingestion.id}`, "The import"));
  }
  const waiting = of("waits");
  const atStage = (p: Position) => (p.machine.applied === null ? 2 : 5);
  if (waiting.length > 0) {
    const p = waiting[0]!;
    if (waiting.length > 1) return say(atStage(p), `${waiting.length} plans wait for approval by a warden.`, go(`/plans/${p.plan!.id}`, "Read the first plan"));
    return say(atStage(p), waitsFor(p, name(p)), go(`/plans/${p.plan!.id}`, "Read the plan"));
  }
  const toStart = of("to-start");
  if (toStart.length > 0) {
    const p = toStart[0]!;
    if (toStart.length > 1) return say(atStage(p), `${toStart.length} approved plans wait for a warden to start the apply.`, go(`/plans/${p.plan!.id}`, "Open the first plan"));
    const why = held(p);
    return say(atStage(p), `A plan for ${name(p)} is approved and waits for a warden to start the apply. This plan has sent nothing to ${name(p)}.${why.length === 0 ? "" : ` Held now: ${why.join("; ")}.`}`, go(`/plans/${p.plan!.id}`, "Open the plan"));
  }
  if (importing.length > 0) {
    if (unstarted.length === 0) return say(1, `${stored(ready, imports)} The rest are still reading.`);
    return say(1, `${stored(ready, imports)} ${counted(importing.length, "is", "are")} still reading. ${notImported(unstarted.length)}`, importIt((missing[0] ?? unstarted[0]!).machine.id));
  }
  if (unadopted.length > 0) return adopt(f, unadopted, total);
  const running = of("approved", "applying");
  if (running.length > 0) {
    const named = running.filter(waitsForName);
    const why = running.length === 1 ? held(running[0]!) : [];
    if (running.length === 1 && named.length === 1) why.push(`the last release applied to another machine records the Kubernetes node name this plan would give ${name(running[0]!)}`);
    // Where every plan waits for a node name, the bar does not advise only to wait: another machine's release may have to be
    // applied first.
    const wait = named.length === running.length ? "" : " Wait for Bronzeward.";
    const others = running.length === 1 || named.length === 0 ? "" : ` ${named.length} of them ${named.length === 1 ? "waits" : "wait"} for another machine's hostname.`;
    return say(atStage(running[0]!), `${counted(running.length, "plan is", "plans are")} approved or running.${wait}${others}${why.length === 0 ? "" : ` Held now: ${why.join("; ")}.`}`,
      named[0] === undefined ? undefined : go(`/machines/${named[0].machine.id}`, "Open the machine"));
  }
  const behind = of("not-applied");
  if (behind.length > 0) {
    const desired = behind[0]!.machine.desired!;
    const one = behind.every((p) => p.machine.desired === desired);
    return say(5, one ? APPLY_STEP : `${APPLY_STEP} Machines have different releases selected; this opens ${releaseName(desired, f)}.`, go(applyPath(desired), "Apply to machines", ["publisher"]));
  }
  const again = of("reimported");
  if (again.length > 0) {
    const held = again[0]!.draft;
    return say(undefined, `${counted(again.length, "machine has", "machines have")} a new import in an open draft. Publishing it sends nothing to a machine.`,
      held === null ? undefined : go(`/drafts/${held.id}`, "Open the draft"));
  }
  const open = f.drafts.filter((d) => d.cluster === f.cluster && d.state === "open").at(-1);
  if (open !== undefined) {
    const written = open.entries.some((e) => (e as { kind?: unknown }).kind === "fragment");
    return say(written ? 4 : 3, OPEN_DRAFT_STEP, go(`/drafts/${open.id}`, "Open the draft"));
  }
  if (missing.length > 0) return say(1, `${notImported(missing.length)} An import reads the node and writes nothing to it.`, importIt(missing[0]!.machine.id));
  const settled = of("adopted", "up-to-date").length === total;
  if (settled && !fragments) {
    const sent = seen.every((x) => x.p.machine.applied?.source === ADOPTED) ? "Bronzeward records what each machine runs. Adopting sent nothing. " : "";
    if (total === 1) return say(3, `${sent}${NO_FRAGMENT_YET} ${ONE_MACHINE}`, createDraft(f.cluster, true));
    return say(3, `${sent}${SPLIT_STEP}`, go(proposalsPath(f.cluster), SPLIT_LABEL, ["author"]));
  }
  if (of("up-to-date").length === total) {
    // Configurations are compared, not release names: a later release can need nothing while an earlier one is Applied.
    const text = total === 1 ? "On the machine the applied configuration matches the selected release's, and no change made on it is open. Nothing is left to do."
      : `On all ${total} machines the applied configuration matches the selected release's, and no change made on a machine is open. Nothing is left to do.`;
    return { stage: 7, label: "Up to date", text, action: createDraft(f.cluster, false) };
  }
  const parts = chips(f).sort((a, b) => b.count - a.count)
    .map((c, i) => `${c.count} ${i === 0 ? (c.count === 1 ? "machine is " : "machines are ") : c.count === 1 ? "is " : "are "}${c.key === "other" ? "without a state shown" : c.word.toLowerCase()}`);
  return say(undefined, `${parts.join("; ")}.`, createDraft(f.cluster, false));
}

// Stage 2: what holds the imports of the machines not adopted yet, an open draft or a release, for the
// first of them and every machine that shares it. The press is the draft page's (client contracts A11).
function adopt(f: Facts, unadopted: readonly Position[], total: number): Bar {
  const holder = (p: Position) => (p.step === "draft-to-publish" ? p.draft?.id : p.machine.desired) ?? undefined;
  const first = holder(unadopted[0]!);
  const n = unadopted.filter((p) => holder(p) === first).length;
  const whom = n === total ? (n === 1 ? "the machine" : `all ${n} machines`) : `${n} of ${total} machines`;
  const draft = f.drafts.find((d) => d.id === first);
  const release = f.releases.find((r) => r.id === first);
  const where = draft !== undefined ? `the draft “${draftTitle(draft)}”` : `the release “${releaseName(first ?? "", f)}”`;
  // The draft page adopts the machines its own draft imported (client contracts A11): a release published from a later
  // draft may have none of them, and then the bar names no link: each machine's own page makes its adopt plan.
  const offering = draft ?? f.drafts.find((d) => d.id === release?.draft);
  const offers = offering !== undefined && unadopted.filter((p) => holder(p) === first)
    .every((p) => offering.entries.some((e) => (e as { kind?: unknown }).kind === "import-base" && (e as { machine?: unknown }).machine === p.machine.id));
  return say(2, `Bronzeward holds the configuration of ${whom} in ${where}. ${ADOPT_MEANS}`,
    offering !== undefined && (draft !== undefined || offers) ? go(`/drafts/${offering.id}`, "Review and adopt", ["warden"]) : undefined);
}

// An approved apply plan another machine's hostname holds (client contracts A9 item 8; hostWaitsText names the same case).
const waitsForName = (p: Position) => p.hostnameHeldBy != null && p.plan?.operation === "apply-config" && p.plan.state === "approved";

const waitsFor = (p: Position, name: string) =>
  `A plan for ${name} waits for approval by a warden. ${p.plan!.approvalCurrent === false ? "Its approval is from an earlier epoch: it must be approved again." : `This plan has sent nothing to ${name}.`}`;

export const MACHINE_UP_TO_DATE = "The applied configuration matches the selected release's, and no change made on the machine is open. Nothing is left to do.";

// A machine page's bar. The sentence is the position's own (nextstep.tsx), except where the cluster page
// has words for the same state, and for the two states the position names no step for. Undefined says nothing.
export function machineBar(seen: Seen, name: string): Bar | undefined {
  if (seen === undefined) return undefined;
  const p = seen.position;
  switch (badgeOf(seen).key) {
    case "waits": return say(undefined, waitsFor(p, name), go(`/plans/${p.plan!.id}`, "Read the plan"));
    case "to-start": {
      const waiting = nextStep(p, seen.recovery);
      if (waiting === undefined) break; // a step a later API revision added claims nothing (§2.3)
      return say(undefined, waiting.text, go(`/plans/${p.plan!.id}`, "Open the plan"));
    }
    case "adopted": {
      if (p.step !== "no-step" && p.step !== "needs-plan") break;
      const plan = nextStep(p, seen.recovery)?.links[0];
      // An apply stays reachable and is not put forward.
      return say(undefined, rowStep(seen).text, plan === undefined ? undefined : { ...go(plan.to, plan.label), filled: false });
    }
    case "up-to-date": if (p.step === "no-step") return { stage: undefined, label: "Up to date", text: MACHINE_UP_TO_DATE, action: undefined }; break;
    case "imported": if (p.step === "draft-to-publish" && p.draft !== null) return say(undefined, `Bronzeward holds the configuration of ${name} in an open draft. ${ADOPT_MEANS}`, go(`/drafts/${p.draft.id}`, "Review and adopt", ["warden"])); break;
  }
  const step = nextStep(p, seen.recovery);
  const link = step?.links[0];
  if (step === undefined) return undefined;
  return say(undefined, step.text, link === undefined ? undefined : p.step === "not-handed-over" ? importIt(p.machine.id) : go(link.to, link.label));
}

// A machine's own next step, for its row.
export function rowStep(seen: Seen): { text: string; to?: string } {
  const p = seen?.position;
  const m = p?.machine;
  switch (badgeOf(seen).key) {
    case "unknown": return { text: "Open the operation", to: `/operations/${p!.operation!.id}` };
    case "recovery": return { text: "In recovery; no step is offered here" };
    case "drift": return { text: "Decide on the change", to: driftPath(m!.id) };
    case "import-stalled":
    case "import-paused": return p!.ingestion === null ? { text: "Open the machine" } : { text: "Open the import", to: `/ingestions/${p!.ingestion.id}` };
    case "waits": return { text: "Approve the plan", to: `/plans/${p!.plan!.id}` };
    case "to-start": return { text: "Start the apply", to: `/plans/${p!.plan!.id}` };
    case "imported": return { text: "Adopt it" };
    case "reimported": return p!.draft === null ? { text: "Publish its draft" } : { text: "Publish its draft", to: `/drafts/${p!.draft.id}` };
    case "not-applied": return { text: "Apply the release", to: applyPath(m!.desired!) };
    case "not-imported": return { text: "Import it", to: `/ingestions/new?machine=${m!.id}` };
    case "importing": return { text: "Wait for the import" };
    case "approved":
    case "applying": return waitsForName(p!) ? { text: "Waits for another machine's hostname", to: `/machines/${m!.id}` } : { text: "Wait for Bronzeward" };
    case "adopted": return { text: adoptedWords(m!) };
    case "up-to-date": return { text: "Nothing to do" };
    case "frozen": return { text: "Frozen; a warden can unfreeze" };
    case "other": return { text: "None named" };
    case "unread": return { text: "Not read" };
  }
}
