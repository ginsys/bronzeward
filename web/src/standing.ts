// The fragments that stand (ginsys/bronzeward#1731), as the configuration reads name them: each fragment revision that a
// line speaks of, the beaten ones too, and those that a read cannot read. The page is attach.tsx. A fragment that gives no
// setting is in no line, and one of a single machine only in that machine's own answer.

import type { components } from "./api/v1";
import { type Answer, type MachineAnswer, type Side } from "./configuration-rows.ts";

// The kind of place that a fragment stands at, which its layer decides.
export type Kind = Side["place"];

export interface Stood {
  readonly name: string;
  readonly revision: string;
  readonly kind: Kind;
  readonly machines: ReadonlySet<string>;
  // The machines that have it by itself, whether or not a profile brings it to them too.
  readonly direct: ReadonlySet<string>;
  // Each profile that brings it, with the machines that it brings it to.
  readonly profiles: ReadonlyMap<string, ReadonlySet<string>>;
  // A read names it among the texts that it cannot read.
  readonly unread: boolean;
}

const kindOfLayer = (layer: string): Kind => (layer === "role" ? "role" : layer === "workload" || layer === "override" ? "machine" : "all");

export type Attached = components["schemas"]["ConfigurationAttached"];

// What is attached by itself at the answer's machines. A server before the member leaves it out, whatever the generated
// type says.
export const attachedIn = (a: Answer | MachineAnswer): readonly Attached[] | undefined => (a as { attached?: Attached[] }).attached;

export function standing(answers: readonly (Answer | MachineAnswer)[]): Stood[] {
  const found = new Map<string, { name: string; revision: string; kind: Kind; machines: Set<string>; direct: Set<string>; profiles: Map<string, Set<string>>; unread: boolean }>();
  const add = (name: string, revision: string, kind: Kind, profile: string | undefined, machines: readonly string[], unread = false) => {
    const s = found.get(revision) ?? { name, revision, kind, machines: new Set<string>(), direct: new Set<string>(), profiles: new Map<string, Set<string>>(), unread: false };
    found.set(revision, s);
    s.unread ||= unread;
    for (const m of machines) s.machines.add(m);
    if (profile === undefined) for (const m of machines) s.direct.add(m);
    else s.profiles.set(profile, new Set([...(s.profiles.get(profile) ?? []), ...machines]));
  };
  for (const a of answers) {
    for (const line of a.settings) {
      const machines = "machine" in a ? [a.machine.id] : (line as Answer["settings"][number]).machines;
      for (const x of [line.from, ...(line.beats ?? []), ...(line.same ?? []), ...(line.sides ?? [])]) {
        if (x?.fragment !== undefined && x.revision !== undefined) add(x.fragment, x.revision, x.place, x.profile, machines);
      }
    }
    if ("notRead" in a) for (const n of a.notRead) for (const f of n.fragments) add(f.fragment, f.revision, kindOfLayer(f.layer), undefined, n.machines, true);
  }
  // A line names the profile alone where a fragment is both brought and attached by itself. Where the server says what is
  // attached, that alone decides; before it, a side with no profile is all there is to go by.
  if (answers.every((a) => attachedIn(a) !== undefined)) {
    for (const s of found.values()) s.direct = new Set(answers.flatMap((a) => attachedIn(a)!).filter((x) => x.revision === s.revision).flatMap((x) => x.machines));
  }
  return [...found.values()];
}

// One fragment's line on the page of a place: whether it stands at that place itself, and how many of the page's machines
// have it.
export interface Line {
  readonly stood: Stood;
  readonly here: boolean;
  readonly on: number;
}

export const linesAt = (stood: readonly Stood[], place: Kind, machines: readonly string[]): Line[] =>
  stood.map((s) => ({ stood: s, here: s.kind === place, on: machines.filter((m) => s.machines.has(m)).length }))
    .filter((l) => l.on > 0)
    .sort((a, b) => Number(b.here) - Number(a.here) || a.stood.name.localeCompare(b.stood.name) || a.stood.revision.localeCompare(b.stood.revision));
