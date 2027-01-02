// The profile entry of the draft editor (ginsys/bronzeward#339; journeys §5.4; W4): an ordered list
// of the fragment revisions a profile pins, moved by keyboard. A profile lists revision ids, not
// names, so a later save of a fragment does not change it. The list lives in the fragment editor's
// `Held` as one revision id per line, so `editor` gives it the same conflict rules (B14), unsaved
// guard and unknown-outcome handling as a fragment's text, unchanged.
//
// The assignment entry (also #339) works the same way: its list lives in the editor's text as one
// `<slot> <name>` line per member, where the slot is `profile` or one of the six layers.

import { useEffect, useMemo, useReducer, useRef, useState } from "react";
import type { components } from "./api/v1";
import { change, declaredOf, doneOnce, editor, EntryGone, EMPTY, FRESH, type Held, holdsUnsaved, inUse, isShared, keptETag, NO_ETAG, rows, sendRefusal, SHARED_LIBRARY, settledFragment, staleRead, unread, WriteResult, type Initial } from "./drafts.tsx";
import { startsNew, useSend, useUnsaved, useWrites } from "./forms.tsx";
import { LAYERS } from "./layers.ts";
import { type Listed, type Load, readPages, useList, usePending, useReads, useSettled } from "./list.tsx";
import { machineOption, machineText, sharedAddresses } from "./machines.tsx";
import { draftCalled } from "./titles.ts";
import { safeText } from "./safe.ts";
import { adoptedMember, baseMember, removalQuery, scopeMember } from "./shared-writes.ts";
import { FollowedNow, followedSentence, isStaleBase, PublishedView, READ_PUBLISHED_AGAIN, readingOf, readsPublished, usePrefill, usePublished } from "./published.tsx";
import { DRAFT_HOLDS_TEXT, followedNotRead, NAME_NOT_SHOWN,READ_FOLLOWED_AGAIN, revisionWords, SHARED_PROFILE_PINS, SHARED_REMOVE_SENTENCE, SHARED_SAVE_SENTENCE, THE_MACHINE } from "./words.ts";
import { type EmbeddedPath, references } from "./position.ts";
import { Action } from "./shell.tsx";
import { Conflict, Status } from "./states.tsx";

type S = components["schemas"];
type Draft = S["DraftBody"];
type Source = S["SourceEntry"];
type Fragment = S["FragmentBody"];
type Profile = S["ProfileBody"];
type Machine = S["MachineBody"];
type Revision = S["FragmentRevisionBody"];
type Declared = S["FragmentDeclarations"]["references"];
const enc = encodeURIComponent;

export const PINS_MAX = 256;
export const PINS_STATEMENT = "A profile pins these fragment revisions. A later save of a fragment does not change the pin.";
export const NOT_CURRENT = "pin is not current";

// The pins are the editor's text: one revision id per line, and an empty list is no text.
export const PIN_NAME_NOT_READ = "a fragment whose name is not read yet";
// A Save or Remove that names the published profile waits until the person can see which fragments it pins.
export const PINS_BEING_READ = "Not sent: the names of the published pins are still being read.";
export const PINS_NOT_READ = "Not sent: the name of a published pin could not be read. Read the pin names again.";
export const READ_PIN_NAMES_AGAIN = "Read the pin names again";
export const pinsOf = (h: Held): string[] => (h.document === "" ? [] : h.document.split("\n"));
export const pinned = (base: Held, pins: string[]): Held => ({ ...base, document: pins.join("\n") });

// The list after a move of row `i` by one place; the list itself when the move leaves the list.
export function move(pins: string[], i: number, by: -1 | 1): string[] {
  const j = i + by;
  if (i < 0 || i >= pins.length || j < 0 || j >= pins.length) return pins;
  const next = [...pins];
  [next[i], next[j]] = [next[j]!, next[i]!];
  return next;
}
// A revision pinned twice would only repeat itself: adding it again changes nothing.
export const withPin = (pins: string[], revision: string) => (pins.includes(revision) ? pins : [...pins, revision]);
export const withoutPin = (pins: string[], i: number) => pins.filter((_, j) => j !== i);

export const pinRefusal = (pins: string[]) =>
  pins.length === 0 ? "Not sent: a profile pins at least one fragment revision. Remove the entry to drop the profile."
    : pins.length > PINS_MAX ? `Not sent: a profile pins at most ${PINS_MAX} fragment revisions.` : undefined;
export const profileBody = (pins: string[]) => ({ fragments: pins });

// A revision a pin can name, and what an assignment's name resolves to for the draft's cluster.
export interface Choice { name: string; revision: string; from: "draft" | "base"; number?: number }
// The revision of each shared name of one kind that the draft's cluster follows now, by name.
export type Followed = ReadonlyMap<string, string>;
export interface Adopted { fragment: Followed; profile: Followed }
const NONE: Followed = new Map();
export const NONE_ADOPTED: Adopted = { fragment: NONE, profile: NONE };

// Every name of one kind the draft's cluster can select, with the revision it resolves to (operator experience §5.4).
// The draft's own entry comes first and the revision the cluster adopted last. Between them the two orders differ: a
// pin takes the draft's adoption or shared edit before the cluster's own head, as `profile set` does; a name takes the
// cluster's own head first, as publication composes it (internal/api/pipeline.go readStates). A shared head by itself
// is none of these, and a removal takes its own source out.
function viewOf(draft: { cluster: string; entries: Draft["entries"] }, kind: "fragment" | "profile", heads: readonly (Fragment | Profile)[], followed: Followed, order: "pin" | "name"): Map<string, Choice> {
  const out = new Map<string, Choice>();
  const put = (name: string, revision: string, from: Choice["from"], number?: number | null) => void out.set(name, { name, revision, from, ...(number != null && { number }) });
  const own: Source[] = [];
  const shared: { name: string; revision: string | null; number?: number | null }[] = [];
  const stopped = new Set<string>();
  for (const e of draft.entries) {
    if (e.kind === "adoption") {
      if (e.of !== kind) continue;
      if (e.revision === null) stopped.add(e.name);
      else shared.push({ name: e.name, revision: e.revision });
    } else if (e.kind === kind) {
      const s = e as Source;
      if (s.name === undefined) continue;
      if (isShared(s)) shared.push({ name: s.name, revision: s.revision, number: s.number });
      else own.push(s);
    }
  }
  for (const [name, revision] of followed) if (!stopped.has(name)) put(name, revision, "base");
  const owned = new Set(own.map((e) => e.name));
  const fromCluster = () => {
    for (const h of heads) if (h.cluster === draft.cluster && h.revision !== null && !owned.has(h.name)) put(h.name, h.revision, "base", h.revisionNumber);
  };
  const fromShared = () => {
    for (const e of shared) if (e.revision !== null) put(e.name, e.revision, "draft", e.number);
  };
  for (const source of order === "pin" ? [fromCluster, fromShared] : [fromShared, fromCluster]) source();
  for (const e of own) if (e.revision != null) put(e.name!, e.revision, "draft", e.number);
  return out;
}
export function choices(draft: { cluster: string; entries: Draft["entries"] }, fragments: Fragment[], followed: Followed = NONE): Choice[] {
  return [...viewOf(draft, "fragment", fragments, followed, "pin").values()].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
}
// What a draft's shared profile (scope library) can pin: the revision the draft saves as shared for a fragment, else the
// shared fragment's head revision (api: updateProfile). A shared fragment the draft removes has none; a cluster's fragment
// is not offered to a shared profile, as a shared one is not offered to a cluster's.
export function libraryChoices(draft: { entries: Draft["entries"] }, fragments: Fragment[]): Choice[] {
  const held = draft.entries.filter((e): e is Source => e.kind === "fragment" && isShared(e as Source));
  const names = new Set(held.map((e) => e.name));
  const own = held.flatMap((e) => (e.revision == null || e.name === undefined ? [] : [{ name: e.name, revision: e.revision, from: "draft" as const, ...(e.number != null && { number: e.number }) }]));
  const base = fragments.flatMap((f) => (f.cluster !== null || f.revision === null || names.has(f.name) ? [] : [{ name: f.name, revision: f.revision, from: "base" as const, ...(f.revisionNumber != null && { number: f.revisionNumber }) }]));
  return [...own, ...base].sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
}
export const isCurrent = (pin: string, options: Choice[]) => options.some((c) => c.revision === pin);

// The pins whose name a read must still give. Nothing is asked until the cluster's fragment list
// has been read: before it ends or after it failed, every base pin looks unknown
// (ginsys/bronzeward#563).
export const unknownPins = (pins: string[], known: Map<string, string>, names: Record<string, string>, loading: boolean) =>
  loading ? [] : pins.filter((r) => !known.has(r) && names[r] === undefined);

// The pins a name and number are wanted for: the list as held, the list the person kept aside in a conflict (its
// revisions may no longer be offered once the draft changed under it), and the published pins, each once.
export const pinsToName = (held: string[], kept: string[], published: string[]) => [...new Set([...held, ...kept, ...published])];

// The shared names of one kind that a cluster follows: its row without a via in the adoptions of each library head,
// every page. A removed head is read too, since a cluster that adopted it keeps its revision. A list of heads read again,
// and a change of `again`, read the adoptions again. `now` answers for the list as it is, and is what a picker offers;
// `last` is the newest answer there is, and is what a composition on view stays with while the reads run. undefined where
// there is none, null where a read failed.
function useFollowed(kind: "fragment" | "profile", heads: readonly (Fragment | Profile)[] | undefined, cluster: string, again: number): { now: Followed | null | undefined; last: Followed | null | undefined } {
  const { client, settle, undropped } = useReads();
  // `names` is the answer for that list of heads, null where the read failed; `last` the newest answer read.
  const [got, setGot] = useState<{ heads: object; again: number; names: Followed | null; last: Followed | null }>();
  useEffect(() => {
    if (heads === undefined) return;
    let live = true;
    void (async () => {
      const names = new Map<string, string>();
      for (const h of heads) {
        if (h.cluster !== null) continue;
        const ok = undropped();
        const res = await readPages<S["ClusterAdoptionBody"]>(client, `/${kind}s/${enc(h.id)}/adoptions`, "", { items: [], next: undefined, restarted: false }, Infinity, () => live);
        let out: Load<Listed<S["ClusterAdoptionBody"]>> | undefined;
        // Held: the pane keeps what it shows, so a read with no answer raises the shell's offline banner.
        settle(res.kind === "dropped" ? res.failed : res, (r) => void (out = r), () => live && ok(), () => true);
        if (!live) return;
        // No answer set nothing: the pane says the read failed, and the composition keeps the answer it had.
        if (out === undefined) return setGot((was) => ({ heads, again, names: null, last: was?.last ?? null }));
        if (out.kind !== "ok") return setGot({ heads, again, names: null, last: null });
        for (const u of out.data.items) if (u.cluster === cluster && u.via === null) names.set(h.name, u.revision);
      }
      setGot({ heads, again, names, last: names });
    })();
    return () => void (live = false);
  }, [client, settle, undropped, kind, heads, cluster, again]);
  if (heads === undefined) return { now: undefined, last: undefined };
  return { now: got?.heads === heads && got.again === again ? got.names : undefined, last: got?.last };
}

// A name a server or an author wrote is drawn only as safe text; the raw name stays the value a request sends.
const shownAs = (name: string) => safeText(name) ?? NAME_NOT_SHOWN;

const FollowedNotRead = ({ what, again }: { what: Parameters<typeof followedNotRead>[0]; again: () => void }) => (
  <>
    <Status>{followedNotRead(what)}</Status>
    <p><button type="button" onClick={again}>{READ_FOLLOWED_AGAIN}</button></p>
  </>
);

// Whether the view is still shown: an answer that arrives later sets nothing.
function useMounted() {
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => void (mounted.current = false);
  }, []);
  return mounted;
}
// The picker's selection, or none once a draft read took that revision away.
export const stillOffered = (chosen: string, options: Choice[]) => (isCurrent(chosen, options) ? chosen : "");

// The profile entry (W4): name, the pins in order with Move up, Move down and Remove, and an Add
// control. Save is PUT, Remove DELETE.
export function ProfilePane({ draft, entry, seeChange, claim = () => {}, shown = true, initial }: { draft: Draft; entry: Source | undefined; seeChange: () => void; claim?: (name: string) => void; shown?: boolean; initial?: Initial | undefined }) {
  const writes = useWrites();
  const read = useSettled();
  const [typed, setName] = useState(initial?.name ?? "");
  const name = entry === undefined ? typed : (entry.name ?? "");
  // Whether the pane was opened from the object on an entry this draft already held.
  const [openedHeld] = useState(initial !== undefined && entry !== undefined);
  // The name as a person reads it, a server's name only where it is safe text; `name` stays raw for the request and the identity.
  const called = name === "" ? "" : (safeText(name) ?? NAME_NOT_SHOWN);
  // A draft makes no new shared entry: a shared pane with no entry is one whose entry left the draft.
  const gone = entry === undefined && initial?.shared === true;
  const shared = entry === undefined ? gone : isShared(entry);
  const [attempt, retry] = useState(0);
  const [{ held, saved, conflict, writes: done = 0, note }, act] = useReducer(editor, FRESH);
  const hold = (pins: string[]) => act({ kind: "type", held: pinned(held, pins) });
  const setNote = (text?: string) => act({ kind: "note", ...(text !== undefined && { text }) });
  const [w, send] = useSend();
  const [loaded, setLoaded] = useState<string | undefined>();
  const [failed, setFailed] = useState(false);
  const waits = unread(entry?.revision, loaded);
  const open = draft.state === "open";
  const editable = open && !waits && !gone;
  const unsavedList = holdsUnsaved(held, saved, conflict?.mine);
  useUnsaved(`profile ${called || "(new)"} of draft ${draftCalled(draft)}`, unsavedList);
  const drafted = useRef(draft.revision);
  // The done writes now, for a revision read that answers after one finished (as in the fragment pane).
  const finished = useRef(done);
  finished.current = done;

  // The pins the draft can name, and the names of the pins it cannot.
  const [fragments] = useList<Fragment>("/fragments", "", true);
  const listed = fragments.kind === "ok";
  // A cluster's profile can also pin a shared fragment its cluster follows; a shared profile pins shared heads.
  const [followTry, followAgain] = useState(0);
  const followed = useFollowed("fragment", listed && !shared ? fragments.data.items : undefined, draft.cluster, followTry).now;
  const options = shared ? libraryChoices(draft, listed ? fragments.data.items : []) : choices(draft, listed ? fragments.data.items : [], followed ?? undefined);
  const [names, setNames] = useState<Record<string, string>>({});
  // The number of a pinned revision: from the choice that holds it, else from the revision body read for its name.
  const [nums, setNums] = useState<Record<string, number>>({});
  const pins = pinsOf(held);
  const known = new Map(options.map((c) => [c.revision, c.name]));
  const numberOf = (revision: string) => options.find((c) => c.revision === revision)?.number ?? nums[revision];
  const label = (revision: string) => safeText(known.get(revision) ?? (names[revision] || PIN_NAME_NOT_READ)) ?? NAME_NOT_SHOWN;
  // The published profile, where this pane's Save or Remove has to name it (published.tsx).
  const [rereads, setRereads] = useState(0);
  const published = usePublished<S["ProfileRevisionBody"]>("profile", !gone && readsPublished(entry, shared) ? name : "", shared, draft.cluster, rereads);
  const publishedPins = published.state === "shown" ? published.content.fragments : undefined;
  const prefilled = usePrefill(initial !== undefined && entry === undefined && !gone, published, (r) => act({ kind: "load", text: pinned(EMPTY, r.fragments) }));
  const named = readingOf("profile", entry, shared, published, prefilled);
  // A published pin is named, never shown by its identifier: one whose name is not read says so.
  const nameOfPin = (revision: string) => known.get(revision) ?? names[revision];
  const publishedLabel = (revision: string) => {
    const n = nameOfPin(revision);
    return n === undefined || n === "" ? PIN_NAME_NOT_READ : (safeText(n) ?? NAME_NOT_SHOWN);
  };
  const publishedNote = (revision: string) => (pins.includes(revision) ? "" : pins.some((p) => nameOfPin(p) !== undefined && nameOfPin(p) === nameOfPin(revision)) ? " (another revision than in your list)" : " (not in your list)");
  // A followed revision comes with no name of its own and no number: its body is read once for the number.
  const unnumbered = options.flatMap((c) => (c.number === undefined && names[c.revision] === undefined ? [c.revision] : []));
  const lookup = [...new Set([...unknownPins(pinsToName(pins, conflict === undefined ? [] : pinsOf(conflict.mine), publishedPins ?? []), known, names, !listed), ...unnumbered])].join(",");
  // The published pins the person has to compare: until every name is read, nothing that names this profile is sent.
  const pinNames = readsPublished(entry, shared) ? (publishedPins ?? []).map(nameOfPin) : [];
  const pinsNotRead = pinNames.some((n) => n === "");
  const pinsWhy = pinsNotRead ? PINS_NOT_READ : pinNames.some((n) => n === undefined) ? PINS_BEING_READ : undefined;
  const readPinNamesAgain = () => {
    // Only a name whose read failed is asked again: a read still in flight is left to answer, not restarted.
    for (const [r, v] of Object.entries(names)) if (v === "") asked.current.delete(r);
    setNames((n) => Object.fromEntries(Object.entries(n).filter(([, v]) => v !== "")));
  };
  // Each uncached pin is asked for once, on its own: an answer changes `lookup` and restarts this
  // effect, which must not ask again for a pin whose read is still in flight.
  const asked = useRef(new Set<string>());
  const mounted = useMounted();
  useEffect(() => {
    for (const r of lookup === "" ? [] : lookup.split(",")) {
      if (asked.current.has(r)) continue;
      asked.current.add(r);
      void read<S["FragmentRevisionBody"]>(`/fragment-revisions/${encodeURIComponent(r)}`, () => mounted.current).then((x) => {
        if (!mounted.current) return;
        setNames((n) => ({ ...n, [r]: x?.kind === "ok" ? x.data.name : "" }));
        if (x?.kind === "ok") setNums((n) => ({ ...n, [r]: x.data.number }));
      });
    }
  }, [read, lookup]);

  useEffect(() => {
    const revision = entry?.revision;
    if (revision == null) return;
    let live = true;
    setFailed(false);
    act({ kind: "reading", on: true });
    void read<S["ProfileRevisionBody"]>(`/profile-revisions/${encodeURIComponent(revision)}`, () => live).then((r) => {
      if (!live) return;
      if (r?.kind !== "ok") {
        if (loaded === revision) act({ kind: "reading", on: false });
        setFailed(true);
        return setNote("The entry's revision could not be read.");
      }
      // A write finished while this read was pending: the editor drops its answer, so the revision stays unread
      // and the draft read that names the new revision reads it again (ginsys/bronzeward#559 review).
      if (staleRead(finished.current, done)) {
        if (loaded === revision) act({ kind: "reading", on: false });
        return setFailed(true);
      }
      setLoaded(revision);
      act({ kind: "read", text: pinned(EMPTY, r.data.fragments), since: done, revision: drafted.current, id: revision, ...(loaded === revision && { reread: true as const }) });
    });
    return () => {
      live = false;
      act({ kind: "reading", on: false });
    };
  }, [read, entry?.revision, attempt]);

  const readRevision = useRef(entry?.revision);
  useEffect(() => {
    const changed = entry?.revision != null && entry.revision !== readRevision.current;
    readRevision.current = entry?.revision;
    drafted.current = draft.revision;
    act({ kind: "draft", revision: draft.revision, changed, ...(entry?.revision === null && { removed: true as const }) });
    if (!changed && failed) retry((x) => x + 1);
  }, [draft]);

  const o = w?.outcome;
  useEffect(() => {
    const d = doneOnce(w);
    const created = (d?.data as Partial<S["SourceUpdate"]> | null | undefined)?.entry?.revision;
    if (d !== undefined) {
      finished.current += 1;
      act({ kind: "done", ...(typeof created === "string" && { revision: created }) });
    }
    if (o?.kind === "refused" && o.status === 412) {
      act({ kind: "refused" });
      void read<Draft>(`/drafts/${encodeURIComponent(draft.id)}`).then((r) => r?.kind === "ok" && act({ kind: "at", revision: r.data.revision }));
    } else if (o?.kind === "refused" || o?.kind === "not-done" || o?.kind === "set-aside") act({ kind: "failed" });
    // The pane reads the name typed now again, whatever name the refused write was for.
    if (isStaleBase(o)) setRereads((x) => x + 1);
  }, [o]);
  const dismissed = o?.kind === "unknown" && writes?.open.includes(w!) !== true;
  useEffect(() => {
    if (dismissed) act({ kind: "failed" });
  }, [dismissed]);

  const path = `/drafts/${encodeURIComponent(draft.id)}/profiles/${encodeURIComponent(name)}`;
  const ifMatch = () => keptETag(draft.id, writes?.client?.currentEpoch);
  const settled = settledFragment(draft.id, () => writes?.client?.currentEpoch);
  const save = () => {
    const m = ifMatch();
    if (name === "") return setNote("Not sent: name the profile first.");
    const refusal = sendRefusal(waits, conflict, shown);
    if (refusal !== undefined) return setNote(refusal);
    if (entry === undefined && inUse(draft, name, "profile")) return setNote(`Not sent: this draft already holds profile ${name}. Open it from Entries to change it.`);
    const bad = pinRefusal(pins);
    if (bad !== undefined) return setNote(bad);
    if (m === undefined) return setNote(NO_ETAG);
    if (!named.ready) return setNote(named.why);
    if (pinsWhy !== undefined) return setNote(pinsWhy);
    setNote(undefined);
    if (startsNew(writes!, w)) {
      act({ kind: "send" });
      if (entry === undefined) claim(name);
    }
    send({ method: "PUT", path, ifMatch: m, resource: `/drafts/${draft.id}`, body: { ...scopeMember(shared), ...baseMember(named.base), ...adoptedMember(shared, named.adopted), ...profileBody(pins) }, settled });
  };
  const remove = () => {
    const m = ifMatch();
    const refusal = sendRefusal(waits, conflict, shown);
    if (refusal !== undefined) return setNote(refusal);
    if (m === undefined) return setNote(NO_ETAG);
    if (!named.ready) return setNote(named.why);
    if (pinsWhy !== undefined) return setNote(pinsWhy);
    if (startsNew(writes!, w)) act({ kind: "send", removes: true });
    send({ method: "DELETE", path: `${path}${removalQuery(shared, named.base)}`, ifMatch: m, resource: `/drafts/${draft.id}`, body: undefined, settled });
  };

  // After a move the focus stays on the moved row's button, or on the other one at the end of the list.
  const buttons = useRef(new Map<string, HTMLButtonElement>());
  const focus = useRef<{ revision: string; by: -1 | 1 }>(undefined);
  useEffect(() => {
    const f = focus.current;
    if (f === undefined) return;
    focus.current = undefined;
    const mine = buttons.current.get(`${f.revision}:${f.by}`);
    (mine !== undefined && !mine.disabled ? mine : buttons.current.get(`${f.revision}:${-f.by}`))?.focus();
  });
  const shift = (i: number, by: -1 | 1) => {
    focus.current = { revision: pins[i]!, by };
    hold(move(pins, i, by));
  };

  const yourList = () => conflict !== undefined && (
    <div>
      <h4>Your list</h4>
      <ol aria-label="Your pins">{pinsOf(conflict.mine).map((r) => <li key={r}>{label(r)} {revisionWords(numberOf(r))}</li>)}</ol>
    </div>
  );
  const [chosen, setPick] = useState("");
  const free = options.filter((c) => !pins.includes(c.revision));
  // A revision the list no longer offers (a draft read replaced it) is not chosen any more.
  const pick = stillOffered(chosen, free);
  const add = () => {
    if (pick === "") return;
    hold(withPin(pins, pick));
    setPick("");
  };
  // Nothing to show or copy into once the entry left the draft: "Show their change" would replace the person's list.
  const conflictView = (role?: "alert") => !gone && conflict !== undefined && (
    <>
      <Conflict what="draft" role={role} onShow={() => {
        if (conflict.awaits === true) retry((x) => x + 1);
        act({ kind: "show" });
        seeChange();
      }} />
      {conflict.revision === draft.revision && yourList()}
      <button type="button" onClick={() => act({ kind: "copy" })} disabled={conflict.phase !== "theirs" || conflict.awaits === true || waits || conflict.revision !== draft.revision}>
        Copy my text into the new revision
      </button>
    </>
  );
  const pending = usePending(fragments, "fragments");
  return (
    <section className="editor" aria-label={`Profile ${called || "(new)"}`}>
      <h3>Profile {entry === undefined && !gone ? <label>name <input value={name} onChange={(e) => setName(e.target.value)} readOnly={initial !== undefined} autoComplete="off" required /></label> : <>{called}{shared && ` (${SHARED_LIBRARY})`}</>}</h3>
      {gone ? <EntryGone noun="profile" /> : openedHeld && <p>{DRAFT_HOLDS_TEXT}</p>}
      <p>{entry !== undefined ? change(entry) : !gone && "new"}{unsavedList && " (unsaved)"}</p>
      <p>{shared ? SHARED_PROFILE_PINS : PINS_STATEMENT}</p>
      {entry?.revision === null && <Status>Removed in this draft.</Status>}
      {waits && (failed
        ? <p><button type="button" onClick={() => retry((x) => x + 1)}>Read the entry again</button></p>
        : <Status>Reading the entry's text.</Status>)}
      <h4>Pinned fragment revisions, in order</h4>
      {pins.length === 0 ? <p>None.</p> : (
        <ol aria-label="Pinned fragment revisions">
          {pins.map((r, i) => (
            <li key={r}>
              {label(r)} {revisionWords(numberOf(r))}{listed && (shared || followed != null) && !isCurrent(r, options) && ` ${NOT_CURRENT}`}{" "}
              <button type="button" ref={(b) => void (b === null ? buttons.current.delete(`${r}:-1`) : buttons.current.set(`${r}:-1`, b))} aria-label={`Move up ${label(r)}`} disabled={!editable || i === 0} onClick={() => shift(i, -1)}>Move up</button>{" "}
              <button type="button" ref={(b) => void (b === null ? buttons.current.delete(`${r}:1`) : buttons.current.set(`${r}:1`, b))} aria-label={`Move down ${label(r)}`} disabled={!editable || i === pins.length - 1} onClick={() => shift(i, 1)}>Move down</button>{" "}
              <button type="button" aria-label={`Remove ${label(r)} from the list`} disabled={!editable} onClick={() => hold(withoutPin(pins, i))}>Remove from list</button>
            </li>
          ))}
        </ol>
      )}
      {open && (
        <p>
          <label>Fragment:{" "}
            <select value={pick} onChange={(e) => setPick(e.target.value)} disabled={!editable}>
              <option value="">choose</option>
              {free.map((c) => <option key={c.revision} value={c.revision}>{safeText(c.name) ?? NAME_NOT_SHOWN} ({c.from === "draft" ? "this draft" : "base"}, {revisionWords(numberOf(c.revision))})</option>)}
            </select>
          </label>{" "}
          <button type="button" onClick={add} disabled={!editable || pick === ""}>Add to profile</button>
        </p>
      )}
      {open && pending}
      {!shared && followed === null && <FollowedNotRead what="fragments" again={() => followAgain((x) => x + 1)} />}
      {open && entry !== undefined && shared && <p data-testid="shared-sentence">{SHARED_SAVE_SENTENCE}{entry.revision !== null && ` ${SHARED_REMOVE_SENTENCE}`}</p>}
      {open && !gone && shared && name !== "" && <FollowedNow sentence={followedSentence("profile", called, published)} />}
      {open && published.state === "failed" && <p><button type="button" onClick={() => setRereads((x) => x + 1)}>{READ_PUBLISHED_AGAIN}</button></p>}
      {open && pinsNotRead &&<p><button type="button" onClick={readPinNamesAgain}>{READ_PIN_NAMES_AGAIN}</button></p>}
      {open && named.ready && named.view !== undefined && (
        <PublishedView noun="profile" called={called} why={named.view} published={publishedPins !== undefined} same={publishedPins !== undefined && publishedPins.join("\n") === held.document}>
          <ol aria-label="Published pins">{(publishedPins ?? []).map((r) => <li key={r}>{publishedLabel(r)}{publishedNote(r)}</li>)}</ol>
        </PublishedView>
      )}
      {open && !gone && (
        <p>
          <Action label="Save" needs={["author"]} scope={shared ? "installation" : { cluster: draft.cluster }} onClick={save} busy={w !== undefined && w.outcome === undefined} />{" "}
          {entry !== undefined && entry.revision !== null && <Action label="Remove" needs={["author"]} scope={shared ? "installation" : { cluster: draft.cluster }} onClick={remove} />}
        </p>
      )}
      {note !== undefined && <Status testid="editor-note">{note}</Status>}
      {!(o?.kind === "refused" && o.status === 412) && conflictView()}
      {/* Their list showed before the entry left: the person's own, kept aside, is in no other place. */}
      {gone && conflict?.phase === "theirs" && yourList()}
      <WriteResult w={w} conflict={conflictView("alert") || undefined} done={() => `Profile ${called} ${w?.spec.method === "DELETE" ? "removed from" : "saved in"} draft ${draftCalled(draft)}.`} />
    </section>
  );
}

// ---- The assignment entry (W4) ----

export const ASSIGNMENT_MAX = 256;
export const ASSIGNMENT_STATEMENT = "An assignment selects profiles and fragments of a machine by name. A later save of one of them changes what the machine composes.";
export const NOT_OFFERED = "not available in this draft";
export const SLOTS = ["profile", ...LAYERS] as const;
export type Slot = (typeof SLOTS)[number];
export type Layer = (typeof LAYERS)[number];
export type Lists = Record<Slot, string[]>;
export const noLists = (): Lists => ({ profile: [], global: [], site: [], cluster: [], role: [], workload: [], override: [] });
const isLayer = (x: string): x is Layer => (LAYERS as readonly string[]).includes(x);

// The text the editor holds: one `<slot> <name>` line per member, profiles first, then the layers in
// composition order. No member is no text.
export function listsOf(h: Held): Lists {
  const lists = noLists();
  for (const line of h.document === "" ? [] : h.document.split("\n")) {
    const i = line.indexOf(" ");
    const slot = line.slice(0, i) as Slot;
    if (i > 0 && SLOTS.includes(slot)) lists[slot].push(line.slice(i + 1));
  }
  return lists;
}
export const withLists = (base: Held, lists: Lists): Held => ({ ...base, document: SLOTS.flatMap((s) => lists[s].map((n) => `${s} ${n}`)).join("\n") });
export function fromRevision(r: Pick<S["AssignmentRevisionBody"], "profiles" | "fragments">): Lists {
  const lists = noLists();
  lists.profile = [...r.profiles];
  for (const l of LAYERS) lists[l] = Object.hasOwn(r.fragments, l) ? [...r.fragments[l]!] : [];
  return lists;
}

const total = (l: Lists) => SLOTS.reduce((n, s) => n + l[s].length, 0);
// An empty layer is left out: a layer that is sent lists at least one fragment.
export const assignmentBody = (l: Lists) => ({
  profiles: l.profile,
  fragments: Object.fromEntries(LAYERS.filter((x) => l[x].length > 0).map((x) => [x, l[x]])),
});

// What an empty list means, shown where it is empty: an assignment that selects nothing is valid.
export const EMPTY_ASSIGNMENT = "Nothing is selected: the machine's configuration is its import base, with its own name as its hostname where the base sets none. If the machine already has selections, Save removes them from its next release.";

// Why Save sends nothing for this list, if it does not (api: updateAssignment). An empty list is sent.
export function assignmentRefusal(l: Lists): string | undefined {
  const n = total(l);
  if (n > ASSIGNMENT_MAX) return `Not sent: an assignment selects at most ${ASSIGNMENT_MAX} profiles and fragments in all.`;
  const twice = (names: string[]) => names.find((x, i) => names.indexOf(x) !== i);
  const p = twice(l.profile);
  if (p !== undefined) return `Not sent: profile ${shownAs(p)} is selected twice.`;
  const f = twice(LAYERS.flatMap((x) => l[x]));
  return f === undefined ? undefined : `Not sent: fragment ${shownAs(f)} is selected twice.`;
}

// The profiles an assignment can name (viewOf).
export function profileOffers(draft: Pick<Draft, "cluster" | "entries">, profiles: Profile[], followed: Followed = NONE): string[] {
  return [...viewOf(draft, "profile", profiles, followed, "name").keys()].sort();
}

// The fragments a layer can name: only fragments of that layer. The layer is that of the revision the name resolves to,
// from `layers` by revision id, else from the head that is at it; one whose layer is not read yet is left out.
export function fragmentOffers(draft: Pick<Draft, "cluster" | "entries">, fragments: Fragment[], layers: Record<string, string>, followed: Followed = NONE): Record<Layer, string[]> {
  const out: Record<Layer, string[]> = { global: [], site: [], cluster: [], role: [], workload: [], override: [] };
  for (const c of viewOf(draft, "fragment", fragments, followed, "name").values()) {
    const layer = Object.hasOwn(layers, c.revision) ? layers[c.revision]! : (fragments.find((f) => f.revision === c.revision)?.layer ?? "");
    if (isLayer(layer)) out[layer].push(c.name);
  }
  for (const l of LAYERS) out[l].sort();
  return out;
}

// The machines of the draft's cluster that the draft holds no assignment for.
export const machineOffers = (draft: Pick<Draft, "cluster" | "entries">, machines: Machine[]) =>
  machines.filter((m) => m.cluster === draft.cluster && !inUse(draft, m.id, "assignment"));

// Composition order (operator-experience §5.4): layers from global to override; inside a layer the
// profile pins first, in profile order, then the assignment's own fragments.
export interface Composed { layer: Layer; name: string; revision: string; via: string | undefined }
// A revision is composed once, at its first position, as the server composes it.
export function compose(profiles: { name: string; pins: { name: string; revision: string; layer: string }[] }[], own: { layer: Layer; name: string; revision: string }[]): Composed[] {
  const seen = new Set<string>();
  return LAYERS.flatMap((layer) => [
    ...profiles.flatMap((p) => p.pins.filter((x) => x.layer === layer).map((x) => ({ layer, name: x.name, revision: x.revision, via: p.name }))),
    ...own.filter((x) => x.layer === layer).map((x) => ({ layer, name: x.name, revision: x.revision, via: undefined })),
  ]).filter((c) => !seen.has(c.revision) && seen.add(c.revision));
}

// The revision a name resolves to (viewOf): what a composition reads.
export function revisionOf(draft: Pick<Draft, "cluster" | "entries">, profiles: Profile[], fragments: Fragment[], kind: "profile" | "fragment", name: string, adopted: Adopted = NONE_ADOPTED) {
  return viewOf(draft, kind, kind === "profile" ? profiles : fragments, adopted[kind], "name").get(name)?.revision;
}
// What a composition read depends on: the lists and the revisions their names resolve to now. A
// result belongs to the same key, so a change of either one makes it stale.
export const sourceKey = (draft: Pick<Draft, "cluster" | "entries">, lists: Lists, profiles: Profile[], fragments: Fragment[], adopted: Adopted = NONE_ADOPTED) =>
  [...lists.profile.map((n) => `profile ${n} ${revisionOf(draft, profiles, fragments, "profile", n, adopted) ?? "-"}`),
    ...LAYERS.flatMap((l) => lists[l].map((n) => `${l} ${n} ${revisionOf(draft, profiles, fragments, "fragment", n, adopted) ?? "-"}`))].join("\n");

// What a fragment revision does with each reference: its name, its declaration, and the state.
// Never a value, and never the document.
export interface RefState { name: string; declared: Declared[string] | undefined; state: "declared" | "carried, not declared" | "declared, not in the document" }
export function referenceStates(document: string, declared: Declared, embedded: readonly EmbeddedPath[] = []): RefState[] {
  const used = references(document, embedded);
  return rows(document, declared, embedded).map((name) => {
    const d = declaredOf(declared, name);
    return { name, declared: d, state: d === undefined ? "carried, not declared" : used.includes(name) ? "declared" : "declared, not in the document" };
  });
}

export interface Composition { order: Composed[]; revisions: Record<string, Revision> }

// One line per reference of each distinct revision in the order, or one "no references" line. The
// rows are a function of the completed composition alone: the pane computes them once per
// composition, not on the renders that the read counter causes.
export function referenceLines(c: Composition): { key: string; text: string }[] {
  return [...new Set(c.order.map((x) => x.revision))].flatMap((id) => {
    const f = c.revisions[id]!;
    const refs = referenceStates(f.document, f.declarations.references, f.declarations.embedded);
    return refs.length === 0
      ? [{ key: id, text: `${shownAs(f.name)}: no references` }]
      : refs.map((r) => ({ key: `${id} ${r.name}`, text: `${shownAs(f.name)} ${r.name}: ${r.declared === undefined ? "no declaration" : `${r.declared.kind}, version ${r.declared.version}`}, ${r.state}` }));
  });
}

// Show reads its own sources, so it needs the profile and fragment lists and nothing else. A layer
// read of a revision the list does not name limits only what the pickers offer.
export const showable = (profiles: { kind: string }, fragments: { kind: string }) => profiles.kind === "ok" && fragments.kind === "ok";

// The result a repeated Show leaves on view: the one before when a read had no answer (the offline
// banner speaks) and this one only has an error to give, otherwise this one.
export interface Shown { key: string; value: Composition | string }
export const shownResult = (before: Shown | undefined, now: Shown, unanswered: boolean): Shown =>
  unanswered && typeof now.value === "string" && before !== undefined ? before : now;
// Reads what the order needs, one read at a time: the revision of each profile, the fragment
// revisions it pins, and the revision of each fragment the assignment selects. The text of a failure
// when a read gives none.
export async function readComposition(
  draft: Pick<Draft, "cluster" | "entries">, lists: Lists, profiles: Profile[], fragments: Fragment[],
  get: <T>(path: string) => Promise<T | undefined>, adopted: Adopted = NONE_ADOPTED,
): Promise<Composition | string> {
  const revisions: Record<string, Revision> = {};
  const fragment = async (id: string) => {
    if (!Object.hasOwn(revisions, id)) {
      const r = await get<Revision>(`/fragment-revisions/${enc(id)}`);
      if (r === undefined) return undefined;
      revisions[id] = r;
    }
    return revisions[id];
  };
  const used: Parameters<typeof compose>[0] = [];
  for (const name of lists.profile) {
    const id = revisionOf(draft, profiles, fragments, "profile", name, adopted);
    if (id == null) return `Profile ${shownAs(name)} has no revision to read.`;
    const p = await get<S["ProfileRevisionBody"]>(`/profile-revisions/${enc(id)}`);
    if (p === undefined) return `The revision of profile ${shownAs(name)} could not be read.`;
    const pins: Parameters<typeof compose>[0][number]["pins"] = [];
    for (const r of p.fragments) {
      const f = await fragment(r);
      if (f === undefined) return `A fragment revision that profile ${shownAs(name)} pins could not be read.`;
      pins.push({ name: f.name, revision: f.id, layer: f.layer });
    }
    used.push({ name, pins });
  }
  const own: Parameters<typeof compose>[1] = [];
  for (const layer of LAYERS) {
    for (const name of lists[layer]) {
      const id = revisionOf(draft, profiles, fragments, "fragment", name, adopted);
      if (id == null) return `Fragment ${shownAs(name)} has no revision to read.`;
      const f = await fragment(id);
      if (f === undefined) return `The revision of fragment ${shownAs(name)} could not be read.`;
      if (f.layer !== layer) return `Fragment ${shownAs(name)} is in layer ${f.layer}, not ${layer}. Remove it from the list and add it again.`;
      own.push({ layer, name, revision: f.id });
    }
  }
  return { order: compose(used, own), revisions };
}

// One section of the list (the profiles, or one layer): rows with Move up, Move down and Remove, and
// a picker for what the section can still take. After a move the focus stays on the moved row's
// button, or on the other one at the end of the list.
function Members({ slot, names, offers, ready, open, editable, change: set }: { slot: Slot; names: string[]; offers: string[]; ready: boolean; open: boolean; editable: boolean; change: (next: string[]) => void }) {
  const title = slot === "profile" ? "Profiles" : `Layer ${slot}`;
  const buttons = useRef(new Map<string, HTMLButtonElement>());
  const focus = useRef<{ name: string; by: -1 | 1 }>(undefined);
  useEffect(() => {
    const f = focus.current;
    if (f === undefined) return;
    focus.current = undefined;
    const mine = buttons.current.get(`${f.name}:${f.by}`);
    (mine !== undefined && !mine.disabled ? mine : buttons.current.get(`${f.name}:${-f.by}`))?.focus();
  });
  const [chosen, setPick] = useState("");
  const free = offers.filter((n) => !names.includes(n));
  const pick = free.includes(chosen) ? chosen : "";
  const ref = (n: string, by: -1 | 1) => (b: HTMLButtonElement | null) => void (b === null ? buttons.current.delete(`${n}:${by}`) : buttons.current.set(`${n}:${by}`, b));
  return (
    <>
      <h4>{title}, in order</h4>
      {names.length === 0 ? <p>None.</p> : (
        <ol aria-label={title}>
          {names.map((n, i) => (
            <li key={n}>
              {shownAs(n)}{ready && !offers.includes(n) && ` ${NOT_OFFERED}`}{" "}
              <button type="button" ref={ref(n, -1)} aria-label={`Move up ${slot} ${shownAs(n)}`} disabled={!editable || i === 0} onClick={() => { focus.current = { name: n, by: -1 }; set(move(names, i, -1)); }}>Move up</button>{" "}
              <button type="button" ref={ref(n, 1)} aria-label={`Move down ${slot} ${shownAs(n)}`} disabled={!editable || i === names.length - 1} onClick={() => { focus.current = { name: n, by: 1 }; set(move(names, i, 1)); }}>Move down</button>{" "}
              <button type="button" aria-label={`Remove ${slot} ${shownAs(n)} from the list`} disabled={!editable} onClick={() => set(withoutPin(names, i))}>Remove from list</button>
            </li>
          ))}
        </ol>
      )}
      {open && (
        <p>
          <label>{slot === "profile" ? "Profile:" : "Fragment:"}{" "}
            <select aria-label={`Add to ${title}`} value={pick} onChange={(e) => setPick(e.target.value)} disabled={!editable}>
              <option value="">choose</option>
              {free.map((n) => <option key={n} value={n}>{shownAs(n)}</option>)}
            </select>
          </label>{" "}
          <button type="button" disabled={!editable || pick === ""} onClick={() => { set(withPin(names, pick)); setPick(""); }}>Add to {slot === "profile" ? "profiles" : `layer ${slot}`}</button>
        </p>
      )}
    </>
  );
}

// The assignment entry (W4): the machine, the profiles in order, the six layers' fragments in order,
// and on request the composition order and the references. Save is PUT, Remove DELETE.
export function AssignmentPane({ draft, entry, seeChange, claim = () => {}, shown = true, initial }: { draft: Draft; entry: Source | undefined; seeChange: () => void; claim?: (name: string) => void; shown?: boolean; initial?: Initial | undefined }) {
  const writes = useWrites();
  const read = useSettled();
  const mounted = useMounted();
  const [typed, setMachine] = useState(initial?.name ?? "");
  const machine = entry === undefined ? typed : (entry.machine ?? "");
  // Whether the pane was opened from the object on an entry this draft already held.
  const [openedHeld] = useState(initial !== undefined && entry !== undefined);
  const [attempt, retry] = useState(0);
  const [{ held, saved, conflict, writes: done = 0, note }, act] = useReducer(editor, FRESH);
  const lists = listsOf(held);
  const hold = (next: Lists) => act({ kind: "type", held: withLists(held, next) });
  const setNote = (text?: string) => act({ kind: "note", ...(text !== undefined && { text }) });
  const [w, send] = useSend();
  const [loaded, setLoaded] = useState<string | undefined>();
  const [failed, setFailed] = useState(false);
  const waits = unread(entry?.revision, loaded);
  const open = draft.state === "open";
  const editable = open && !waits;
  const unsavedList = holdsUnsaved(held, saved, conflict?.mine);
  const drafted = useRef(draft.revision);
  const finished = useRef(done);
  finished.current = done;

  // What the lists can offer. A fragment the draft holds has the layer of its revision, read once.
  const [profiles] = useList<Profile>("/profiles", "", true);
  const [fragments] = useList<Fragment>("/fragments", "", true);
  const [machines] = useList<Machine>("/machines", new URLSearchParams({ cluster: draft.cluster }).toString(), true);
  // The machine's name and address are in the list the page reads already (A9): no read of its own.
  const found = machines.kind === "ok" ? machines.data.items.find((m) => m.id === machine) : undefined;
  const called = machine === "" ? "(new)" : found === undefined ? THE_MACHINE : machineText(found, sharedAddresses(machines.kind === "ok" ? machines.data.items : []));
  useUnsaved(`assignment ${called} of draft ${draftCalled(draft)}`, unsavedList);
  const [layers, setLayers] = useState<Record<string, string>>({});
  const asked = useRef(new Set<string>());
  // A layer read that failed is asked again by the next draft read or by the button: the fragment
  // stays out of the pickers meanwhile. Show does not wait for it: it reads its own sources.
  const [layerFailed, setLayerFailed] = useState<Record<string, true>>({});
  const [layerTry, tryLayers] = useState(0);
  // The shared names this cluster follows, of both kinds.
  const [followTry, followAgain] = useState(0);
  const followedProfiles = useFollowed("profile", profiles.kind === "ok" ? profiles.data.items : undefined, draft.cluster, followTry);
  const followedFragments = useFollowed("fragment", fragments.kind === "ok" ? fragments.data.items : undefined, draft.cluster, followTry);
  // The pickers offer what was read for the lists as they are; the composition keeps the newest answer while one is read.
  const adopted: Adopted = { profile: followedProfiles.now ?? NONE_ADOPTED.profile, fragment: followedFragments.now ?? NONE_ADOPTED.fragment };
  const composedWith: Adopted = { profile: followedProfiles.last ?? NONE_ADOPTED.profile, fragment: followedFragments.last ?? NONE_ADOPTED.fragment };
  const followFailed = followedProfiles.now === null || followedFragments.now === null;
  const followRead = followedProfiles.now != null && followedFragments.now != null;
  // The revisions whose layer the fragment pickers need: the draft's own and the followed ones.
  const layered = [...new Set([
    ...draft.entries.flatMap((e) => ((e.kind === "fragment" || (e.kind === "adoption" && e.of === "fragment")) && e.revision != null ? [e.revision] : [])),
    ...composedWith.fragment.values(),
  ])];
  useEffect(() => {
    for (const r of layered) {
      if (asked.current.has(r)) continue;
      asked.current.add(r);
      void read<Revision>(`/fragment-revisions/${enc(r)}`, () => mounted.current).then((x) => {
        if (!mounted.current) return;
        if (x?.kind === "ok") return setLayers((l) => ({ ...l, [r]: x.data.layer }));
        asked.current.delete(r);
        setLayerFailed((f) => ({ ...f, [r]: true }));
      });
    }
  }, [read, draft.entries, followedFragments.last, layerTry]);
  const layersRead = layered.every((r) => layers[r] !== undefined);
  // Only a revision a picker needs now, whose last read failed, offers the button.
  const layersFailed = layered.some((r) => layers[r] === undefined && layerFailed[r] === true);
  const ready = showable(profiles, fragments) && followRead && layersRead;
  const profileList = profiles.kind === "ok" ? profiles.data.items : [];
  const fragmentList = fragments.kind === "ok" ? fragments.data.items : [];
  const forProfiles = profileOffers(draft, profileList, adopted.profile);
  const forLayers = fragmentOffers(draft, fragmentList, layers, adopted.fragment);

  // The published assignment, which a new entry's Save has to name (published.tsx). An existing entry keeps its base.
  const [rereads, setRereads] = useState(0);
  const published = usePublished<S["AssignmentRevisionBody"]>("assignment", readsPublished(entry, false) ? machine : "", false, draft.cluster, rereads);
  const publishedLists = published.state === "shown" ? fromRevision(published.content) : undefined;
  const prefilled = usePrefill(initial !== undefined && entry === undefined, published, (r) => act({ kind: "load", text: withLists(EMPTY, fromRevision(r)) }));
  const named = readingOf("assignment", entry, false, published, prefilled);

  useEffect(() => {
    const revision = entry?.revision;
    if (revision == null) return;
    let live = true;
    setFailed(false);
    act({ kind: "reading", on: true });
    void read<S["AssignmentRevisionBody"]>(`/assignment-revisions/${enc(revision)}`, () => live).then((r) => {
      if (!live) return;
      if (r?.kind !== "ok") {
        if (loaded === revision) act({ kind: "reading", on: false });
        setFailed(true);
        return setNote("The entry's revision could not be read.");
      }
      if (staleRead(finished.current, done)) {
        if (loaded === revision) act({ kind: "reading", on: false });
        return setFailed(true);
      }
      setLoaded(revision);
      act({ kind: "read", text: withLists(EMPTY, fromRevision(r.data)), since: done, revision: drafted.current, id: revision, ...(loaded === revision && { reread: true as const }) });
    });
    return () => {
      live = false;
      act({ kind: "reading", on: false });
    };
  }, [read, entry?.revision, attempt]);

  const readRevision = useRef(entry?.revision);
  useEffect(() => {
    const changed = entry?.revision != null && entry.revision !== readRevision.current;
    readRevision.current = entry?.revision;
    drafted.current = draft.revision;
    act({ kind: "draft", revision: draft.revision, changed, ...(entry?.revision === null && { removed: true as const }) });
    if (!changed && failed) retry((x) => x + 1);
  }, [draft]);

  const o = w?.outcome;
  useEffect(() => {
    const d = doneOnce(w);
    const created = (d?.data as Partial<S["SourceUpdate"]> | null | undefined)?.entry?.revision;
    if (d !== undefined) {
      finished.current += 1;
      act({ kind: "done", ...(typeof created === "string" && { revision: created }) });
    }
    if (o?.kind === "refused" && o.status === 412) {
      act({ kind: "refused" });
      void read<Draft>(`/drafts/${enc(draft.id)}`).then((r) => r?.kind === "ok" && act({ kind: "at", revision: r.data.revision }));
    } else if (o?.kind === "refused" || o?.kind === "not-done" || o?.kind === "set-aside") act({ kind: "failed" });
    // The pane reads the machine chosen now again, whatever machine the refused write was for.
    if (isStaleBase(o)) setRereads((x) => x + 1);
  }, [o]);
  const dismissed = o?.kind === "unknown" && writes?.open.includes(w!) !== true;
  useEffect(() => {
    if (dismissed) act({ kind: "failed" });
  }, [dismissed]);

  const path = `/drafts/${enc(draft.id)}/assignments/${enc(machine)}`;
  const ifMatch = () => keptETag(draft.id, writes?.client?.currentEpoch);
  const settled = settledFragment(draft.id, () => writes?.client?.currentEpoch);
  const save = () => {
    const m = ifMatch();
    if (machine === "") return setNote("Not sent: choose the machine first.");
    const refusal = sendRefusal(waits, conflict, shown);
    if (refusal !== undefined) return setNote(refusal);
    if (entry === undefined && inUse(draft, machine, "assignment")) return setNote("Not sent: this draft already holds an assignment for this machine. Open it from Entries to change it.");
    const bad = assignmentRefusal(lists);
    if (bad !== undefined) return setNote(bad);
    if (m === undefined) return setNote(NO_ETAG);
    if (!named.ready) return setNote(named.why);
    setNote(undefined);
    if (startsNew(writes!, w)) {
      act({ kind: "send" });
      if (entry === undefined) claim(machine);
    }
    send({ method: "PUT", path, ifMatch: m, resource: `/drafts/${draft.id}`, body: { ...baseMember(named.base), ...assignmentBody(lists) }, settled });
  };
  const remove = () => {
    const m = ifMatch();
    const refusal = sendRefusal(waits, conflict, shown);
    if (refusal !== undefined) return setNote(refusal);
    if (m === undefined) return setNote(NO_ETAG);
    if (startsNew(writes!, w)) act({ kind: "send", removes: true });
    send({ method: "DELETE", path, ifMatch: m, resource: `/drafts/${draft.id}`, body: undefined, settled });
  };

  // Show composition and references: on request, one read at a time. The result belongs to the list
  // and the revisions its names resolved to when it was read.
  const [reads, setReads] = useState<number | undefined>();
  const [result, setResult] = useState<{ key: string; value: Composition | string } | undefined>();
  const nowKey = sourceKey(draft, lists, profileList, fragmentList, composedWith);
  const show = () => {
    const key = nowKey;
    setReads(0);
    // A read with no answer at all went to the shell's offline banner: it shows nothing here.
    let unanswered = false;
    const get = async <T,>(p: string) => {
      const r = await read<T>(p, () => mounted.current);
      if (mounted.current) setReads((n) => (n ?? 0) + 1);
      if (r === undefined) unanswered = true;
      return r?.kind === "ok" ? r.data : undefined;
    };
    void readComposition(draft, lists, profileList, fragmentList, get, composedWith).then((value) => {
      if (!mounted.current) return;
      setReads(undefined);
      setResult((before) => shownResult(before, { key, value }, unanswered));
    });
  };
  const composed = result?.key === nowKey && typeof result.value !== "string" ? result.value : undefined;
  // Every input of the rows (each revision's document and declarations) is in the completed
  // composition, which is never changed after it is set: the rows follow it, not the read counter.
  const refLines = useMemo(() => composed === undefined ? [] : referenceLines(composed), [composed]);

  const conflictView = (role?: "alert") => conflict !== undefined && (
    <>
      <Conflict what="draft" role={role} onShow={() => {
        if (conflict.awaits === true) retry((x) => x + 1);
        act({ kind: "show" });
        seeChange();
      }} />
      {conflict.revision === draft.revision && (
        <div>
          <h4>Your list</h4>
          <ul aria-label="Your list">{SLOTS.flatMap((s) => listsOf(conflict.mine)[s].map((n) => <li key={`${s} ${n}`}>{s} {shownAs(n)}</li>))}</ul>
        </div>
      )}
      <button type="button" onClick={() => act({ kind: "copy" })} disabled={conflict.phase !== "theirs" || conflict.awaits === true || waits || conflict.revision !== draft.revision}>
        Copy my text into the new revision
      </button>
    </>
  );
  const pendingMachines = usePending(machines, "machines");
  const pendingProfiles = usePending(profiles, "profiles");
  const pendingFragments = usePending(fragments, "fragments");
  const chooseable = machineOffers(draft, machines.kind === "ok" ? machines.data.items : []);
  const sharedOffers = sharedAddresses(chooseable);
  return (
    <section className="editor" aria-label={`Assignment ${called}`}>
      <h3>
        Assignment{" "}
        {entry === undefined ? (
          <label>machine{" "}
            <select value={typed} onChange={(e) => setMachine(e.target.value)} disabled={initial !== undefined} required>
              <option value="">choose</option>
              {chooseable.map((m) => <option key={m.id} value={m.id}>{machineOption(m, sharedOffers)}</option>)}
            </select>
          </label>
        ) : called}
      </h3>
      <p>{entry === undefined ? "new" : change(entry)}{unsavedList && " (unsaved)"}</p>
      <p>{ASSIGNMENT_STATEMENT}</p>
      {openedHeld && <p>{DRAFT_HOLDS_TEXT}</p>}
      {editable && entry?.revision !== null && total(lists) === 0 && <p>{EMPTY_ASSIGNMENT}</p>}
      {entry?.revision === null && <Status>Removed in this draft.</Status>}
      {waits && (failed
        ? <p><button type="button" onClick={() => retry((x) => x + 1)}>Read the entry again</button></p>
        : <Status>Reading the entry's text.</Status>)}
      {layersFailed && (
        <p><button type="button" onClick={() => { setLayerFailed({}); tryLayers((x) => x + 1); }}>Read the fragment layers again</button></p>
      )}
      <Members slot="profile" names={lists.profile} offers={forProfiles} ready={ready} open={open} editable={editable} change={(next) => hold({ ...lists, profile: next })} />
      {LAYERS.map((l) => (
        <Members key={l} slot={l} names={lists[l]} offers={forLayers[l]} ready={ready} open={open} editable={editable} change={(next) => hold({ ...lists, [l]: next })} />
      ))}
      {open && entry === undefined && pendingMachines}
      {open && pendingProfiles}
      {open && pendingFragments}
      {followFailed && <FollowedNotRead what={followedProfiles.now !== null ? "fragments" : followedFragments.now !== null ? "profiles" : "profiles and fragments"} again={() => followAgain((x) => x + 1)} />}
      {open && published.state === "failed" && <p><button type="button" onClick={() => setRereads((x) => x + 1)}>{READ_PUBLISHED_AGAIN}</button></p>}
      {open && named.ready && named.view !== undefined && (
        <PublishedView noun="assignment" called={`of ${called}`} why={named.view} published={publishedLists !== undefined} same={publishedLists !== undefined && withLists(EMPTY, publishedLists).document === held.document}>
          {publishedLists !== undefined && total(publishedLists) === 0
            ? <p>Nothing is selected.</p>
            : <ul aria-label="Published selection">{publishedLists !== undefined && SLOTS.flatMap((s) => publishedLists[s].map((n) => <li key={`${s} ${n}`}>{s} {safeText(n) ?? NAME_NOT_SHOWN}</li>))}</ul>}
        </PublishedView>
      )}
      {open && (
        <p>
          <Action label="Save" needs={["author"]} scope={{ cluster: draft.cluster }} onClick={save} busy={w !== undefined && w.outcome === undefined} />{" "}
          {entry !== undefined && entry.revision !== null && <Action label="Remove" needs={["author"]} scope={{ cluster: draft.cluster }} onClick={remove} />}
        </p>
      )}
      {note !== undefined && <Status testid="editor-note">{note}</Status>}
      {!(o?.kind === "refused" && o.status === 412) && conflictView()}
      <WriteResult w={w} conflict={conflictView("alert") || undefined} done={() => `Assignment of machine ${called} ${w?.spec.method === "DELETE" ? "removed from" : "saved in"} draft ${draftCalled(draft)}.`} />
      <h4>Composition and references</h4>
      <p>
        <button type="button" onClick={show} disabled={!showable(profiles, fragments) || !followRead || reads !== undefined || total(lists) === 0}>Show composition and references</button>
        {reads !== undefined && ` Reads done: ${reads}.`}
      </p>
      {result !== undefined && result.key !== nowKey && <Status>The list or a revision it names changed after this was read. Show it again.</Status>}
      {result?.key === nowKey && typeof result.value === "string" && <Status testid="composition-note">{result.value}</Status>}
      {composed !== undefined && (
        <>
          <ol aria-label="Composition order">
            {composed.order.map((c, i) => <li key={i}>{c.layer} {shownAs(c.name)} {revisionWords(composed.revisions[c.revision]?.number)} {c.via === undefined ? "from this assignment" : `pinned by profile ${shownAs(c.via)}`}</li>)}
          </ol>
          <ul aria-label="Reference states">
            {refLines.map((l) => <li key={l.key}>{l.text}</li>)}
          </ul>
        </>
      )}
    </section>
  );
}
