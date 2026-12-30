// What the page Changes of a cluster says and in what order (ginsys/bronzeward#1731): the page's address, a setting's name, what a
// change does and the changes by place. The page is changes.tsx.

import type { components } from "./api/v1";
import { settingName } from "./configuration-rows.ts";
import { byName } from "./machine-name.ts";

export type Change = components["schemas"]["ChangeBody"];

// The first server revision with the list of changes that wait.
export const CHANGES_REVISION = 55;
export const changesPath = (cluster: string) => `/clusters/${encodeURIComponent(cluster)}/changes`;
export const changesId = (path: string): string | undefined => /^\/clusters\/([^/]+)\/changes$/.exec(path)?.[1];

// The setting as the Configuration page names it, in its two parts: the sheet's name and the setting's on it. A card's row
// types no one setting: the card names it. Undefined for a change that attaches or detaches.
export function setting(c: Change): { readonly title: string; readonly name: string } | undefined {
  if (c.card !== undefined) return { title: "Network card", name: c.card };
  if (c.document === undefined || c.pointer === undefined) return undefined;
  const { title, name } = settingName(c.document, c.pointer);
  return { title, name };
}

export const words = (c: Change): string | undefined => {
  const s = setting(c);
  return s === undefined ? undefined : `${s.title} ${s.name}`;
};

// What a card's row sets, undefined where the server did not give it.
export function cardSets(c: Change): readonly string[] | undefined {
  if (c.addresses === undefined || c.dhcp === undefined) return undefined;
  const at = c.addresses.length === 0 ? ["no fixed address"] : c.addresses;
  return [...at, ...(c.gateways ?? []).map((g) => `gateway ${g}`), `DHCP ${c.dhcp ? "on" : "off"}`];
}

// What happens to the setting; a `set` is said by the page, with its value.
export function what(c: Change): string {
  const taken = c.fragment !== undefined ? "a fragment" : "a profile";
  switch (c.act) {
    // Not "uses the wider value": a setting only this place says is absent afterwards, and a library item here may count.
    case "unset": return "Removes this place's own setting";
    case "leave-out": return "Left out here";
    case "attach": return `Attaches ${taken}`;
    case "detach": return `Detaches ${taken}`;
    default: return "A change this page cannot describe";
  }
}

const WIDER_FIRST: readonly string[] = ["all", "controlplane", "worker", "machine"];

export type PlaceGroup = { readonly key: string; readonly title: string; readonly machine: string | undefined; readonly changes: readonly Change[] };

// The changes of each place, the wider places first and then each machine by its title; within a place by setting name.
export function byPlace(changes: readonly Change[], titleOf: (c: Change) => string): PlaceGroup[] {
  const groups = new Map<string, Change[]>();
  // A change written again between two pages is read twice; the later page holds what it says now.
  for (const c of new Map(changes.map((c) => [c.id, c])).values()) {
    const key = c.machine ?? c.place;
    groups.set(key, [...(groups.get(key) ?? []), c]);
  }
  const rank = (g: PlaceGroup) => WIDER_FIRST.indexOf(g.changes[0]!.place);
  return [...groups]
    .map(([key, of]): PlaceGroup => ({
      key, title: titleOf(of[0]!), machine: of[0]!.machine,
      changes: [...of].sort((a, b) => byName(words(a) ?? "", words(b) ?? "")),
    }))
    .sort((a, b) => rank(a) - rank(b) || byName(a.title, b.title));
}
