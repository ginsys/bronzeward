// The draft page's list of the profile pins its fragment proposals leave behind, before Publish (ginsys/bronzeward#1444; console
// design §5.9). Publication refuses a cluster profile that pins an older revision of a fragment the draft saves, and only says so
// after its 202. Each entry here names the profile, the fragment and both revisions, and one press saves that profile into this
// draft with only that pin changed. The rule is stale-pins.ts; this file reads what it needs and sends the press.

import { useEffect, useState } from "react";
import type { components } from "./api/v1";
import { profileBody } from "./composition.tsx";
import { doneOnce, keptETag, NO_ETAG, settledFragment, showTheirChange, WriteResult } from "./drafts.tsx";
import { useSend, useWrites } from "./forms.tsx";
import { Panel } from "./layout.tsx";
import { useReads, useSettled } from "./list.tsx";
import { safeText } from "./safe.ts";
import { useGate } from "./shell.tsx";
import { baseMember } from "./shared-writes.ts";
import { Status } from "./states.tsx";
import { candidates, movedAll, proposals, selectedAssignments, type Stale, staleOf } from "./stale-pins.ts";
import { NAME_NOT_SHOWN, revisionWords } from "./words.ts";

type S = components["schemas"];
type Draft = S["DraftBody"];
const enc = encodeURIComponent;

export const PINS_TITLE = "Pins this draft leaves behind";
export const PINS_UNCHECKED = "Not every pin this draft may leave behind could be checked: a profile or the name of a fragment it pins could not be read.";
export const READ_PINS_AGAIN = "Read the pins again";
export const PIN_WAITS_FOR_RUN = "Not moved until the page knows that no publication or adoption of this draft is running.";
export const READING_PINS = "Not moved while the page reads the pins again.";
export const NOT_MOVED_CONFLICT = "Not moved: someone changed this draft since this page read it.";

// The refusal's own words for a profile's pin (publish.tsx pinSentence), with the effect that is true for this profile. A profile
// the draft saves is checked by the publication whatever else holds; one only a machine selects is checked while a covered
// machine selects it, and the page cannot tell which machines a publication covers.
const effect = (drafted: boolean) => (drafted ? "until the pin moves" : "while a machine this release covers selects the profile");
const said = (name: string) => safeText(name) ?? NAME_NOT_SHOWN;
export const stalePinSentence = (s: Stale) =>
  `Profile ${said(s.profile)} pins ${revisionWords(s.pinned)} of the fragment ${said(s.fragment)}. This draft saves ${revisionWords(s.proposed)}, so Publish is refused ${effect(s.drafted)}.`;

/** The stale pins of one profile revision, and the whole list of that revision's pins a press sends. */
interface Group { stales: Stale[]; pins: string[] }
interface Found { groups: Group[]; unchecked: boolean; key: string }

export function StalePins({ draft, seeChange, waiting, n = 0 }: { draft: Draft; seeChange: () => void; waiting?: string | undefined; n?: number }) {
  const read = useSettled();
  const { again, regained } = useReads();
  const [retry, setRetry] = useState(0);
  const [found, setFound] = useState<Found>();
  // What the person moved, as sentences: a moved pin leaves the list, and the page says it was written.
  const [moved, setMoved] = useState<string[]>([]);
  // What a reading was made for: the draft as the page holds it, and each reread of it (the page's own `n`, the shell's refresh, a retry).
  // A list read for another key is held back from the press, because its pins may be a list the draft has since changed.
  const key = [draft.id, draft.revision, draft.cluster, n, again, regained, retry].join(" ");

  useEffect(() => {
    let live = true;
    const proposed = proposals(draft.entries);
    if (proposed.size === 0) {
      setFound({ groups: [], unchecked: false, key });
      return;
    }
    // A read of a list or a body: every page, or the one body; undefined where it did not answer with an object (a `null` body is none).
    const one = async <T,>(path: string): Promise<T | undefined> => {
      const r = await read<T>(path, () => live);
      return r?.kind === "ok" && typeof r.data === "object" && r.data !== null ? r.data : undefined;
    };
    const all = async <T,>(path: string): Promise<T[] | undefined> => {
      const items: T[] = [];
      for (let cursor: string | undefined; ; ) {
        const page = await one<{ items: T[]; next?: string }>(cursor === undefined ? path : `${path}?cursor=${enc(cursor)}`);
        if (page === undefined || !Array.isArray(page.items)) return undefined;
        items.push(...page.items);
        if (page.next === undefined || !live) return items;
        cursor = page.next;
      }
    };
    void (async () => {
      let unchecked = false;
      const [profiles, assignments] = await Promise.all([all<S["ProfileBody"]>("/profiles"), all<S["AssignmentBody"]>("/assignments")]);
      if (!live) return;
      if (profiles === undefined || assignments === undefined) return setFound({ groups: [], unchecked: true, key });
      const bodies = await Promise.all([...new Set(selectedAssignments(draft.entries, assignments, draft.cluster))].map((r) => one<S["AssignmentRevisionBody"]>(`/assignment-revisions/${enc(r)}`)));
      if (!live) return;
      // A body that answers without its list is as unread as one that did not answer.
      unchecked = bodies.some((b) => b === undefined || !Array.isArray(b.profiles));
      const selected = new Set(bodies.flatMap((b) => (b !== undefined && Array.isArray(b.profiles) ? b.profiles : [])));
      const wanted = candidates(draft.entries, profiles, draft.cluster, selected);
      const bodiesOf = await Promise.all(wanted.map((c) => one<S["ProfileRevisionBody"]>(`/profile-revisions/${enc(c.revision)}`)));
      if (!live) return;
      const revisions = bodiesOf.map((r) => (r !== undefined && Array.isArray(r.fragments) ? r : undefined));
      // Each distinct pin's fragment name and number, once.
      const pinned = [...new Set(revisions.flatMap((r) => r?.fragments ?? []))];
      const named = new Map<string, { name: string; number?: number }>();
      await Promise.all(pinned.map(async (frv) => {
        const f = await one<S["FragmentRevisionBody"]>(`/fragment-revisions/${enc(frv)}`);
        if (f !== undefined && typeof f.name === "string") named.set(frv, { name: f.name, number: f.number });
      }));
      if (!live) return;
      const groups: Group[] = [];
      wanted.forEach((c, i) => {
        const r = revisions[i];
        if (r === undefined) return void (unchecked = true);
        const result = staleOf(c, r.fragments, (frv) => named.get(frv), proposed);
        if (result.kind === "unread") return void (unchecked = true);
        if (result.entries.length > 0) groups.push({ stales: result.entries, pins: r.fragments });
      });
      setFound({ groups, unchecked, key });
    })();
    return () => void (live = false);
  }, [read, key]);

  if (found === undefined || (found.groups.length === 0 && !found.unchecked && moved.length === 0)) return null;
  // A press waits for the page's own reasons, and for the reading of the draft as it now stands.
  const holding = waiting ?? (found.key === key ? undefined : READING_PINS);
  return (
    <Panel title={PINS_TITLE} testid="stale-pins">
      {found.groups.length > 0 && (
        <ul>
          {found.groups.map((g) => (
            <Move key={g.stales[0]!.profile} draft={draft} group={g} waiting={holding} seeChange={seeChange} moved={(sentence) => setMoved((m) => [...m, sentence])} />
          ))}
        </ul>
      )}
      {holding !== undefined && found.groups.length > 0 && <p className="muted">{holding}</p>}
      {moved.map((m) => <Status key={m} testid="pin-moved">{m}</Status>)}
      {found.unchecked && (
        <Status testid="pins-unchecked" actions={<button type="button" onClick={() => setRetry((x) => x + 1)}>{READ_PINS_AGAIN}</button>}>{PINS_UNCHECKED}</Status>
      )}
    </Panel>
  );
}

// One press per profile: the server checks every cluster pin of a profile it is sent, so a profile with two stale pins moves both at once.
function Move({ draft, group, waiting, seeChange, moved }: { draft: Draft; group: Group; waiting: string | undefined; seeChange: () => void; moved: (sentence: string) => void }) {
  const { stales, pins } = group;
  const stale = stales[0]!;
  const writes = useWrites();
  const [w, send] = useSend();
  const [note, setNote] = useState<string | undefined>();
  const gate = useGate(["author"], { cluster: draft.cluster });
  const busy = w !== undefined && w.outcome === undefined;
  const target = stales.map((s) => revisionWords(s.proposed)).join(" and ");
  const label = stales.length === 1 ? `Move the pin to ${target}` : `Move the pins to ${target}`;
  const o = w?.outcome;
  useEffect(() => {
    if (doneOnce(w) !== undefined) moved(`Moved ${stales.length === 1 ? "the pin" : "the pins"} of profile ${said(stale.profile)} to ${target}.`);
  }, [o, w]);
  const press = () => {
    const ifMatch = keptETag(draft.id, writes?.client?.currentEpoch);
    if (ifMatch === undefined) return setNote(NO_ETAG);
    setNote(undefined);
    send({
      method: "PUT",
      path: `/drafts/${enc(draft.id)}/profiles/${enc(stale.profile)}`,
      ifMatch,
      resource: `/drafts/${draft.id}`,
      body: { ...baseMember(stale.base), ...profileBody(movedAll(pins, stales.map((s) => ({ index: s.index, revision: s.proposedRevision })))) },
      settled: settledFragment(draft.id, () => writes?.client?.currentEpoch),
    });
  };
  return (
    <li>
      {stales.map((s) => <p key={s.index}>{stalePinSentence(s)}</p>)}
      <p>
        <button type="button" className="outline" aria-label={`${label} in profile ${said(stale.profile)}`} onClick={press} disabled={gate !== undefined || waiting !== undefined || busy}>{label}</button>
        {gate !== undefined && <span> {gate}</span>}
      </p>
      {note !== undefined && <Status>{note}</Status>}
      <WriteResult w={w} done={() => ""} conflict={<Status testid="write-result" role="alert" actions={<button type="button" onClick={() => setNote(showTheirChange(seeChange))}>Show their change</button>}>{NOT_MOVED_CONFLICT}</Status>} />
    </li>
  );
}
