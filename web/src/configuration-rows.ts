// The answer of one place (persistence-api.md §3.1.2) as the rows and sheets of the Configuration page. The page decides
// nothing about which text wins: it only takes off a wider place's lines what the place's own machines get elsewhere.

import type { components } from "./api/v1";
import { KIND_GROUPS, kindGroup, settingHelp } from "./config-tree.ts";
import { type FormSchema, legacyDef } from "./talos-schema.ts";

type S = components["schemas"];
export type Answer = S["ConfigurationPlaceBody"];
export type Setting = S["ConfigurationPlaceSetting"];
export type Side = S["ConfigurationSide"];

export type Outcome = { readonly kind: "value"; readonly text: string } | { readonly kind: "secret" | "left-out" | "undecided" | "not-told" };
// What one fragment says of a setting. `at` names the setting it speaks of where that is not the row's own, such as a
// removed block above it.
export type Said = { readonly place: Side["place"]; readonly fragment?: string | undefined; readonly profile?: string | undefined; readonly revision: string; readonly at?: string | undefined; readonly outcome: Outcome };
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
};

export const settingWords = (document: string, pointer: string) => `${document || "v1alpha1"} ${pointer}`;

const outcomeOf = (x: { value?: string; secret?: boolean; deleted?: boolean }): Outcome =>
  x.secret ? { kind: "secret" } : x.deleted ? { kind: "left-out" } : x.value === undefined ? { kind: "not-told" } : { kind: "value", text: x.value };

const said = (x: Side | S["ConfigurationOverride"], of: Setting): Said => ({
  place: x.place, fragment: x.fragment, profile: x.profile, revision: x.revision, outcome: outcomeOf(x),
  at: x.document === of.document && x.pointer === of.pointer ? undefined : settingWords(x.document, x.pointer),
});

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

export type Sheet = { readonly title: string; readonly rows: readonly (Row & { readonly name: string; readonly help: string | undefined })[] };
export type Group = { readonly group: string; readonly sheets: readonly Sheet[] };

const unescaped = (s: string) => s.replaceAll("~1", "/").replaceAll("~0", "~");

// A sheet per document. The old form is one document for everything, so there a sheet is a block, such as machine.kubelet.
export function sheets(rows: readonly Row[], schema: FormSchema | undefined): Group[] {
  const groups = new Map<string, Map<string, Sheet["rows"][number][]>>();
  for (const row of rows) {
    const slash = row.document.indexOf("/");
    const kind = unescaped(slash < 0 ? row.document : row.document.slice(0, slash));
    const path = row.pointer.split("/").slice(1).map(unescaped);
    const block = row.document !== "" ? [] : path.slice(0, path.length > 1 ? Math.min(2, path.length - 1) : 1);
    const title = row.document === ""
      ? block.join(".") || "v1alpha1"
      : slash < 0 ? kind : `${kind} ${row.document.slice(slash + 1)}`;
    const found = schema && settingHelp(schema, kind, path);
    const group = kindGroup(kind === "" ? legacyDef : found?.def ?? "");
    const name = path.slice(block.length).join(".") || path.join(".") || "the whole document";
    const of = groups.get(group) ?? new Map<string, Sheet["rows"][number][]>();
    groups.set(group, of);
    of.set(title, [...(of.get(title) ?? []), { ...row, name, help: found?.help }]);
  }
  return KIND_GROUPS.flatMap((group) => {
    const of = groups.get(group);
    return of === undefined ? [] : [{ group, sheets: [...of].map(([title, rows]) => ({ title, rows })) }];
  });
}
