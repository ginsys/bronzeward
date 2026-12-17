// The pins a draft's fragment proposals leave behind (ginsys/bronzeward#1444). A publication is refused where a cluster profile pins a
// fragment revision that is not the fragment's revision after the draft (internal/api/pipeline.go checkSelections), for each profile
// the draft names and each profile a covered machine's assignment selects. This module is that rule on what the console reads: it
// holds no request and no markup, so each part is one function of its inputs. The shared and the detached profile keep their own
// refusals (publish.tsx pinSentence) and are not looked at here.

/** The members of a draft entry, a head or a revision body that the rule reads. */
export interface EntryLike { kind: string; of?: string | undefined; name?: string | undefined; machine?: string | undefined; scope?: string | undefined; revision?: string | null | undefined; number?: number | null | undefined }
export interface Proposal { revision: string; number?: number }
/** A profile revision the rule reads: the draft's own, or the head a machine selects (`base`, the revision a write names). */
export interface Candidate { profile: string; revision: string; drafted: boolean; base?: string }
/** One pin the draft leaves behind: the profile, the fragment by its name, both revisions' numbers, and the pin's place. */
export interface Stale { profile: string; fragment: string; pinned?: number; proposed?: number; proposedRevision: string; index: number; drafted: boolean; base?: string }
export type Staleness = { kind: "stale"; entries: Stale[] } | { kind: "unread"; profile: string };

const own = (e: EntryLike) => e.scope === undefined;

/** What the draft saves of each cluster fragment, by name: a shared fragment and a removal are none. */
export function proposals(entries: readonly EntryLike[]): Map<string, Proposal> {
  const out = new Map<string, Proposal>();
  for (const e of entries) {
    if (e.kind === "fragment" && own(e) && e.name !== undefined && typeof e.revision === "string") out.set(e.name, { revision: e.revision, ...(typeof e.number === "number" && { number: e.number }) });
  }
  return out;
}

/** The assignment revision of each machine of the cluster after the draft: the draft's entry where it has one (a removal selects none), else the head. */
export function selectedAssignments(entries: readonly EntryLike[], heads: readonly { machine: string; cluster: string; revision: string | null }[], cluster: string): string[] {
  const drafted = new Map<string, string | null>();
  for (const e of entries) if (e.kind === "assignment" && e.machine !== undefined) drafted.set(e.machine, e.revision ?? null);
  const out: string[] = [];
  const seen = new Set<string>();
  for (const h of heads) {
    if (h.cluster !== cluster) continue;
    seen.add(h.machine);
    const revision = drafted.has(h.machine) ? drafted.get(h.machine) : h.revision;
    if (typeof revision === "string") out.push(revision);
  }
  for (const [machine, revision] of drafted) if (!seen.has(machine) && typeof revision === "string") out.push(revision);
  return out;
}

/** The profile revisions to read, as the draft leaves them: each cluster profile the draft saves, and each cluster head a machine selects that the draft does not name.
 * A profile whose shared name the draft stops following is a detachment (its copy pins shared revisions): it keeps the refusal of its own and is not listed. */
export function candidates(entries: readonly EntryLike[], heads: readonly { name: string; cluster: string | null; revision: string | null }[], cluster: string, selected: ReadonlySet<string>): Candidate[] {
  const out: Candidate[] = [];
  const named = new Set<string>();
  const unfollowed = new Set(entries.filter((e) => e.kind === "adoption" && e.of === "profile" && e.revision === null && e.name !== undefined).map((e) => e.name));
  for (const e of entries) {
    if (e.kind !== "profile" || !own(e) || e.name === undefined) continue;
    named.add(e.name);
    if (typeof e.revision === "string" && !unfollowed.has(e.name)) out.push({ profile: e.name, revision: e.revision, drafted: true });
  }
  for (const h of heads) {
    if (h.cluster === cluster && typeof h.revision === "string" && !named.has(h.name) && selected.has(h.name)) out.push({ profile: h.name, revision: h.revision, drafted: false, base: h.revision });
  }
  return out;
}

/** The pins of one profile revision that the draft leaves behind, or that the profile's pins cannot be told for because a fragment's name is not read. */
export function staleOf(c: Candidate, pins: readonly string[], read: (revision: string) => { name: string; number?: number } | undefined, proposed: ReadonlyMap<string, Proposal>): Staleness {
  const entries: Stale[] = [];
  for (const [index, pin] of pins.entries()) {
    const pinned = read(pin);
    if (pinned === undefined) return { kind: "unread", profile: c.profile };
    const want = proposed.get(pinned.name);
    if (want === undefined || want.revision === pin) continue;
    entries.push({ profile: c.profile, fragment: pinned.name, ...(pinned.number !== undefined && { pinned: pinned.number }), ...(want.number !== undefined && { proposed: want.number }), proposedRevision: want.revision, index, drafted: c.drafted, ...(c.base !== undefined && { base: c.base }) });
  }
  return { kind: "stale", entries };
}

/** The list one press sends: each pin of `moves` replaced in its place (the server checks every pin of a profile, so a profile's stale pins move together), and a revision the list then holds twice kept once. */
export function movedAll(pins: readonly string[], moves: readonly { index: number; revision: string }[]): string[] {
  const next = pins.map((p, i) => moves.find((m) => m.index === i)?.revision ?? p);
  return next.filter((p, i) => next.indexOf(p) === i);
}