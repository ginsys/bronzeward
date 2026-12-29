// The answer of one place (persistence-api.md §3.1.2) as the rows and sheets of the Configuration page. The page decides
// nothing about which text wins: it only takes off a wider place's lines what the place's own machines get elsewhere.

import type { components } from "./api/v1";
import { KIND_GROUPS, kindGroup, settingHelp } from "./config-tree.ts";
import { type FormSchema, legacyDef } from "./talos-schema.ts";

type S = components["schemas"];
export type Answer = S["ConfigurationPlaceBody"];
export type Setting = S["ConfigurationPlaceSetting"];
export type Side = S["ConfigurationSide"];
export type MachineAnswer = S["ConfigurationBody"];

export type Outcome = { readonly kind: "value"; readonly text: string } | { readonly kind: "secret" | "left-out" | "undecided" | "withheld" | "not-told" };
// What one text says of a setting: a fragment, or the machine's own (`own`). `at` names the setting it speaks of where that
// is not the row's own, such as a removed block above it.
// `waiting` marks what a change that waits wrote: it has no revision.
export type Said = { readonly place: Side["place"]; readonly own?: boolean | undefined; readonly waiting?: boolean | undefined; readonly fragment?: string | undefined; readonly profile?: string | undefined; readonly revision?: string | undefined; readonly at?: string | undefined; readonly outcome: Outcome };
export type Row = {
  readonly document: string;
  readonly pointer: string;
  readonly outcome: Outcome;
  readonly from: Said | undefined;
  readonly beats: readonly Said[];
  // Every text that speaks of the setting, where the answer names no winner.
  readonly sides: readonly Said[];
  // What fragments of narrower places say otherwise, each with its machines.
  readonly otherwise: readonly (Said & { readonly machines: readonly string[] })[];
  readonly machines: readonly string[];
  // Whether the line is about fewer machines than stand at the place.
  readonly some: boolean;
  // On one machine's page: the texts that say the same as `from`, and why no place decided the line.
  readonly same?: readonly Said[];
  readonly note?: string | undefined;
};

export const settingWords = (document: string, pointer: string) => `${document || "v1alpha1"} ${pointer}`;

export const outcomeOf = (x: { value?: string; secret?: boolean; deleted?: boolean }): Outcome =>
  x.secret ? { kind: "secret" } : x.deleted ? { kind: "left-out" } : x.value === undefined ? { kind: "not-told" } : { kind: "value", text: x.value };

const said = (x: Side | S["ConfigurationOverride"], of: { document: string; pointer: string }): Said => ({
  place: x.place, own: x.own, fragment: x.fragment, profile: x.profile, revision: x.revision,
  outcome: "withheld" in x && x.withheld ? { kind: "withheld" } : outcomeOf(x),
  at: x.document === of.document && x.pointer === of.pointer ? undefined : settingWords(x.document, x.pointer),
});

// Why no place decided a line, in the command's words (`config show`).
export const UNDECIDED_BY_PLACE = {
  order: "Decided by the order in which the texts are put together today, not by their place",
  together: "Put together by Talos, so no single text is named as the one that gives it",
} as const;

// A line of one machine's page: `by` is the answer's decidedBy, `open` marks a line that no place decides.
export type MachineRow = Row & { readonly by: S["ConfigurationSetting"]["decidedBy"]; readonly open: boolean };

// The settings of one machine by where their lines stand: with the text that gives a line, and where the answer names no
// giver, at the narrowest place of the texts that speak of it.
export function machineRows(a: MachineAnswer): Record<"machine" | "role" | "all", MachineRow[]> {
  const out: Record<"machine" | "role" | "all", MachineRow[]> = { machine: [], role: [], all: [] };
  for (const s of a.settings) {
    const from = s.from === undefined ? undefined : said(s.from, s);
    const sides = (s.sides ?? []).map((x) => said(x, s));
    const places = from === undefined ? sides.map((x) => x.place) : [from.place];
    const place = places.length === 0 || places.includes("machine") ? "machine" : places.includes("role") ? "role" : "all";
    const by = s.decidedBy;
    out[place].push({
      document: s.document, pointer: s.pointer, by, open: by !== "place" && by !== "withheld", machines: [], some: false, otherwise: [],
      outcome: by === "undecided" || by === "withheld" ? { kind: by } : outcomeOf(s),
      from, sides, beats: (s.beats ?? []).map((x) => said(x, s)), same: (s.same ?? []).map((x) => said(x, s)),
      // Where the answer names no winner, the list under the line says who speaks of it, and nothing about who wins.
      note: by === "order" || by === "together" ? `${UNDECIDED_BY_PLACE[by]}.` : by === "place" ? undefined : "Texts that speak of it:",
    });
  }
  return out;
}

const rowOf = (s: Setting, machines: readonly string[], standing: number): Row => ({
  document: s.document, pointer: s.pointer, machines, some: machines.length < standing,
  outcome: s.decidedBy === "undecided" ? { kind: "undecided" } : outcomeOf(s),
  from: s.from === undefined ? undefined : said(s.from, s),
  beats: (s.beats ?? []).map((x) => said(x, s)),
  sides: (s.sides ?? []).map((x) => said(x, s)),
  otherwise: s.overriddenBy.map((x) => ({ ...said(x, s), machines: x.machines })),
});

export const placeRows = (a: Answer): Row[] => a.settings.map((s) => rowOf(s, s.machines, a.machines.length));

// What `all` gives at the machines of a role's place: from each of its lines the machines go that a fragment of the role
// overrides, and those for which the role has a line of the same setting (it says the same, which `overriddenBy` leaves out)
// or, for a setting that is left out, one that leaves out a block around it, which `overriddenBy` leaves out too.
export function widerRows(all: Answer, role: Answer): Row[] {
  const members = new Set(role.machines.map((m) => m.id));
  return all.settings.flatMap((s) => {
    const taken = new Set([
      // A setting inside the line's block replaces only itself: the block's line stays, with that setting named on it.
      ...s.overriddenBy.filter((o) => o.place === "role" && !o.pointer.startsWith(`${s.pointer}/`)).flatMap((o) => o.machines),
      ...role.settings.filter((r) => r.document === s.document && (r.pointer === s.pointer || (s.deleted && r.deleted && s.pointer.startsWith(`${r.pointer}/`)))).flatMap((r) => r.machines),
    ]);
    const machines = s.machines.filter((id) => members.has(id) && !taken.has(id));
    if (machines.length === 0) return [];
    const overriddenBy = s.overriddenBy.flatMap((o) => {
      const at = o.machines.filter((id) => machines.includes(id));
      return at.length > 0 ? [{ ...o, machines: at }] : [];
    });
    return [rowOf({ ...s, overriddenBy }, machines, members.size)];
  });
}

export type Named = Row & { readonly name: string; readonly help: string | undefined };
export type Sheet = { readonly title: string; readonly rows: readonly Named[] };
export type Group = { readonly group: string; readonly sheets: readonly Sheet[] };

const unescaped = (s: string) => s.replaceAll("~1", "/").replaceAll("~0", "~");

// A setting's name: the sheet it stands on and its name there. The old form is one document for everything, so there a
// sheet is a block, such as machine.kubelet.
export function settingName(document: string, pointer: string) {
  const slash = document.indexOf("/");
  const kind = unescaped(slash < 0 ? document : document.slice(0, slash));
  const path = pointer.split("/").slice(1).map(unescaped);
  const block = document !== "" ? [] : path.slice(0, path.length > 1 ? Math.min(2, path.length - 1) : 1);
  const title = document === ""
    ? block.join(".") || "v1alpha1"
    : slash < 0 ? kind : `${kind} ${document.slice(slash + 1)}`;
  return { kind, path, title, name: path.slice(block.length).join(".") || path.join(".") || "the whole document" };
}

// A sheet per document.
export function sheets(rows: readonly Row[], schema: FormSchema | undefined): Group[] {
  const groups = new Map<string, Map<string, Sheet["rows"][number][]>>();
  for (const row of rows) {
    const { kind, path, title, name } = settingName(row.document, row.pointer);
    const found = schema && settingHelp(schema, kind, path);
    const group = kindGroup(kind === "" ? legacyDef : found?.def ?? "");
    const of = groups.get(group) ?? new Map<string, Sheet["rows"][number][]>();
    groups.set(group, of);
    of.set(title, [...(of.get(title) ?? []), { ...row, name, help: found?.help }]);
  }
  return KIND_GROUPS.flatMap((group) => {
    const of = groups.get(group);
    return of === undefined ? [] : [{ group, sheets: [...of].map(([title, rows]) => ({ title, rows })) }];
  });
}
