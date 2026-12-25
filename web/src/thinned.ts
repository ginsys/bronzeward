// A draft's import base entry that is a thinned revision (persistence and API §3.2.2, "Publication"): its revision names a `parent`, the
// configuration it was thinned from. Publishing is refused when that is no longer the one applied to the machine, so the page says so
// before the press, from the two reads it already makes of an entry: the revision's summary and the machine. No identifier is shown.

import type { components } from "./api/v1";
import { useBody } from "./titles.tsx";

type S = components["schemas"];
const enc = encodeURIComponent;

/** The sentence beside a thinned entry, or a publication, whose parent is no longer the one applied. */
export const THINNED_MOVED = "The configuration it was thinned from is no longer the one applied. Thin the applied configuration again before publishing.";
/** What a thinned entry changes, whether or not its parent is still the one applied. One that undoes a split removes nothing. */
export const THINNED_ENTRY = "the imported configuration that was applied when it was thinned, less what was removed";
/** What a thinned entry says while the two reads are pending, or could not be made: never that it is current. */
export const THINNED_NOT_READ = "Whether it was thinned from the applied configuration was not read.";

/**
 * What an import base entry of a draft is: undefined while its reads are pending, "plain" for a revision an import wrote (or a caller
 * who may not read the parent's document, whose summary has no parent), "current" for a thinned one whose parent is the machine's
 * applied import base, "moved" for one whose parent is not, and "unread" for a thinned one whose machine could not be read.
 */
export function useThinned(machine: string, revision: string): "plain" | "current" | "moved" | "unread" | undefined {
  const b = useBody<S["ImportBaseSummary"]>(`/import-base-revisions/${enc(revision)}`);
  const m = useBody<S["MachineBody"]>(`/machines/${enc(machine)}`);
  if (b === undefined || m === undefined) return undefined;
  // A revision the caller may not read says nothing: every ordinary entry would carry a note otherwise. Only a thinned one whose machine
  // cannot be read is "unread".
  if (b === null) return "plain";
  if (b.parent === undefined || b.parent === null) return "plain";
  if (m === null) return "unread";
  return m.applied?.importBase === b.parent ? "current" : "moved";
}
