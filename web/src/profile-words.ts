// What a press on a profile says before it (ginsys/bronzeward#1731): which fragments come, go and change. The page is
// profiles.tsx.

import type { components } from "./api/v1";
import { safeWord } from "./safe.ts";

// One fragment revision that a profile pins.
export type Pin = components["schemas"]["ConfigurationProfileFragment"];

// A list of names is said in full up to this many, else by how many there are.
const NAMED = 5;

const and = (all: readonly string[]) => (all.length < 2 ? all.join("") : `${all.slice(0, -1).join(", ")} and ${all.at(-1)}`);
const names = (pins: readonly Pin[]) => (pins.length > NAMED ? `${pins.length} fragments` : and(pins.map((p) => safeWord(p.fragment))));

export const withFragments = (pins: readonly Pin[]): string =>
  pins.length === 0 ? "with no fragment" : pins.length > NAMED ? `with ${names(pins)}` : `with the fragment${pins.length > 1 ? "s" : ""} ${names(pins)}`;

// What changes from one version's pins to another's, by fragment name; "" where the names and their versions are the same.
export function changed(was: readonly Pin[], is: readonly Pin[]): string {
  const before = new Map(was.map((p) => [p.fragment, p]));
  const comes = is.filter((p) => !before.has(p.fragment));
  const goes = was.filter((p) => !is.some((q) => q.fragment === p.fragment));
  const changes = is.filter((p) => before.has(p.fragment) && before.get(p.fragment)!.revision !== p.revision);
  // A version of the other owner is said as whose it is, since the two count their versions apart.
  const to = (p: Pin) => `${p.cluster === before.get(p.fragment)!.cluster ? "" : p.cluster === null ? "the library's " : "this cluster's "}version ${p.number}`;
  return [
    comes.length > 0 && `${names(comes)} ${comes.length > 1 ? "come" : "comes"}`,
    goes.length > 0 && `${names(goes)} ${goes.length > 1 ? "go" : "goes"}`,
    changes.length > NAMED ? `${changes.length} fragments change version`
      : changes.length > 0 && and(changes.map((p, i) => `${safeWord(p.fragment)} ${i === 0 ? "changes " : ""}to ${to(p)}`)),
  ].filter(Boolean).join(", ");
}
