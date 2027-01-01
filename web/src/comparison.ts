// What the page Changes says of the comparison of one machine (persistence-api.md §3.7 "The comparison",
// ginsys/bronzeward#1731). The server decides who wins, what changes and why something cannot be compared or saved; the page
// only says it, and judges whether an answer is of the same changes as the list above it.

import type { components } from "./api/v1";
import type { Change } from "./changes.ts";
import { UNREAD_WORDS } from "./configuration-machine.tsx";
import { UNDECIDED_BY_PLACE } from "./configuration-rows.ts";

type S = components["schemas"];
export type Comparison = S["Comparison"];
export type Compared = S["ComparisonValue"];
export type ComparedSetting = S["ComparisonSetting"];
export type Blocked = NonNullable<Comparison["blocked"]>[number];

// The first server revision that compares a machine.
export const COMPARISON_REVISION = 62;

export const comparisonPath = (cluster: string, machine: string) =>
  `/clusters/${encodeURIComponent(cluster)}/changes/comparison?machine=${encodeURIComponent(machine)}`;

export const REASON_WORDS: Record<NonNullable<Comparison["reason"]>, string> = {
  ...UNREAD_WORDS,
  "too-large": "the texts are too large to compare: undo some of the waiting changes",
  "todays-order": "the order of the texts today, not their place, decides a setting that a change touches",
};
// The texts with the changes are not set beside today's configuration: their own words where those would be untrue.
const WITH_CHANGES: Partial<typeof REASON_WORDS> = { differs: "the texts put together do not give the values they say" };

export const BLOCKED_WORDS: Record<Blocked["kind"], string> = {
  "does-not-fit": "a change does not fit what the cluster holds now",
  place: "the rules of places do not allow it",
};

// Null where the text that the line names says it already.
export const DECIDED_BY_WORDS: Record<Compared["decidedBy"], string | null> = {
  place: null,
  order: `${UNDECIDED_BY_PLACE.order}.`,
  together: `${UNDECIDED_BY_PLACE.together}.`,
  undecided: "Not decided here. Texts that speak of it:",
};

// The machines that are asked. A machine's role is not judged here: the list does not hold the role that the server uses,
// so a machine is left out only where every waiting change names one machine, and none of them it.
export function asked<M extends { id: string }>(changes: readonly Change[], machines: readonly M[]): M[] {
  if (changes.some((c) => c.machine === undefined)) return [...machines];
  const named = new Set(changes.map((c) => c.machine));
  return machines.filter((m) => named.has(m.id));
}

// Whether the answer is of other changes than the list holds. The answer lists the changes of All machines, of the machine,
// and of its role; where it records no role, of both roles.
export function outdated(a: Comparison, changes: readonly Change[]): boolean {
  const { id, role } = a.machine;
  const mine = changes.filter((c) => (c.machine !== undefined ? c.machine === id : c.place === "all" || role === null || c.place === role));
  const said = new Map(a.changes.map((c) => [c.id, c.revision]));
  return mine.length !== said.size || mine.some((c) => said.get(c.id) !== c.revision);
}

const NONE_REACHES = "No waiting change reaches it.";

const reached = (a: Comparison) => a.changes.some((c) => c.reaches);
// The changes do something to the machine that is known.
export const acts = (a: Comparison) => !a.withheld && (a.settings.some((s) => s.changed === true) || (a.blocked?.length ?? 0) > 0);
// There is something else to read: what a change does that reaches the machine is not known, or a publication would refuse
// the machine, with or without the changes.
export const unsure = (a: Comparison) => (a.refused?.length ?? 0) > 0 || (reached(a) && (a.withheld || a.compared !== true));

function notCompared(a: Comparison): string | false {
  if (a.withheld || a.compared === true) return false;
  const why = a.reason === undefined ? "the server gives no reason" : (a.unreadable === "changes" ? WITH_CHANGES[a.reason] : undefined) ?? REASON_WORDS[a.reason];
  return `Not compared: ${a.unreadable === "changes" ? "with the waiting changes, " : ""}${why}`;
}

// The one line of a machine, with the number of its warnings.
export function lineOf(a: Comparison): string {
  const n = a.warnings?.length ?? 0;
  return n === 0 ? changesOf(a) : `${changesOf(a).replace(/\.$/, "")} · ${n === 1 ? "1 warning" : `${n} warnings`}`;
}

// What the changes do to a machine. It reads "Nothing changes" only where the answer compared and found no difference.
function changesOf(a: Comparison): string {
  const unread = notCompared(a);
  const noRole = "Its role is not recorded";
  const why = a.blocked?.[0] !== undefined ? BLOCKED_WORDS[a.blocked[0].kind] : (a.refused?.length ?? 0) > 0 ? "a publication would refuse a fragment or profile" : undefined;
  const cannot = why !== undefined && `Cannot be saved: ${why}`;
  if (!reached(a)) {
    const more = [!a.machine.role && noRole, unread, cannot].filter((p) => p !== false).join(". ");
    return more === "" ? NONE_REACHES : `${NONE_REACHES} ${more}`;
  }
  if (a.withheld) return "Not compared for you";
  // Nothing is composed at a setting that the place rules refuse: the server says it changed, and no value is known.
  const changed = a.settings.filter((s) => s.changed === true && s.would?.decidedBy !== "undecided").length;
  const parts = [changed > 0 && (changed === 1 ? "1 setting changes" : `${changed} settings change`), unread, cannot].filter((p) => p !== false);
  // A change at a role is listed as not reaching where no role is recorded: the line then never reads "Nothing changes" alone.
  const whole = a.changes.every((c) => c.reaches);
  const said = parts.length > 0 ? parts.join(". ") : whole ? "Nothing changes" : "The changes that reach it change nothing";
  return whole ? said : `${said}. ${noRole}`;
}

// The settings that the page lists: those that differ, and those that a change touches and that stay.
export const listed = (a: Comparison): ComparedSetting[] => a.settings.filter((s) => s.changed === true || s.changes.length > 0);

// Where the stored texts cannot be read, the server can still say what the machine would get: nothing is set beside it.
export const onlyWould = (a: Comparison) => a.settings.some((s) => s.changed === undefined && s.stored === undefined && s.would !== undefined);
export const ONLY_WOULD_SAYS = "Bronzeward cannot show what changes on this machine, because it cannot compare it with today. This is what the machine gets with the changes:";
// Whether such a result holds no value at s, and none inside it: a block can have settings without a value of its own.
export const holdsNothing = (a: Comparison, s: ComparedSetting) => onlyWould(a) && s.would === undefined
  && !a.settings.some((x) => x.would !== undefined && x.document === s.document && x.pointer.startsWith(`${s.pointer}/`));
// What such a machine gets beside the settings listed.
export const others = (a: Comparison): ComparedSetting[] => (onlyWould(a) ? a.settings.filter((s) => s.changes.length === 0) : []);
