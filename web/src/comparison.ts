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
  "too-large": "the texts are too large to compare",
  "todays-order": "the order of the texts today, not their place, decides a setting that a change touches",
};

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

export const NONE_REACHES = "No waiting change reaches it.";
export const NOTHING_CHANGES = "Nothing changes";

// The one line of a machine. It reads "Nothing changes" only where the answer compared and found no difference.
export function lineOf(a: Comparison): string {
  if (!a.changes.some((c) => c.reaches)) return NONE_REACHES;
  if (a.withheld) return "Not compared for you";
  const changed = a.settings.filter((s) => s.changed === true).length;
  const why = a.blocked?.[0] !== undefined ? BLOCKED_WORDS[a.blocked[0].kind] : (a.refused?.length ?? 0) > 0 ? "a publication would refuse a fragment or profile" : undefined;
  const parts = [
    changed > 0 && (changed === 1 ? "1 setting changes" : `${changed} settings change`),
    a.compared !== true && `Not compared: ${a.unreadable === "changes" ? "with the waiting changes, " : ""}${a.reason === undefined ? "the server gives no reason" : REASON_WORDS[a.reason]}`,
    why !== undefined && `Cannot be saved: ${why}`,
  ].filter((p) => p !== false);
  return parts.length === 0 ? NOTHING_CHANGES : parts.join(". ");
}

// The settings that the page lists: those that differ, and those that a change touches and that stay.
export const listed = (a: Comparison): ComparedSetting[] => a.settings.filter((s) => s.changed === true || s.changes.length > 0);
