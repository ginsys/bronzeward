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
import { candidates, movedPins, proposals, selectedAssignments, type Stale, staleOf } from "./stale-pins.ts";
import { NAME_NOT_SHOWN, revisionWords } from "./words.ts";

type S = components["schemas"];
type Draft = S["DraftBody"];
const enc = encodeURIComponent;

export const PINS_TITLE = "Pins this draft leaves behind";
export const PINS_UNCHECKED = "Not every pin this draft may leave behind could be checked: a profile or the name of a fragment it pins could not be read.";
export const READ_PINS_AGAIN = "Read the pins again";
export const PIN_WAITS_FOR_RUN = "Not moved while a publication or an adoption of this draft runs.";
export const NOT_MOVED_CONFLICT = "Not moved: someone changed this draft since this page read it.";

// The refusal's own words for a profile's pin (publish.tsx pinSentence), with the effect that is true for this profile. A profile
// the draft saves is checked by the publication whatever else holds; one only a machine selects is checked while a covered
// machine selects it, and the page cannot tell which machines a publication covers.
const effect = (drafted: boolean) => (drafted ? "until the pin moves" : "while a machine this release covers selects the profile");
const said = (name: string) => safeText(name) ?? NAME_NOT_SHOWN;
export const stalePinSentence = (s: Stale) =>
  `Profile ${said(s.profile)} pins ${revisionWords(s.pinned)} of the fragment ${said(s.fragment)}. This draft saves ${revisionWords(s.proposed)}, so Publish is refused ${effect(s.drafted)}.`;

interface Found { entries: { stale: Stale; pins: string[] }[]; unchecked: boolean }

export function StalePins({ draft, seeChange, waiting }: { draft: Draft; seeChange: () => void; waiting?: string | undefined }) {
  const read = useSettled();
  const { again, regained } = useReads();
  const [retry, setRetry] = useState(0);
  const [found, setFound] = useState<Found>();
  // What the person moved, as sentences: a moved pin leaves the list, and the page says it was written.
  const [moved, setMoved] = useState<string[]>([]);

  // The pins are read again whenever the draft changes (its own write included), and with the shell's refresh.
  useEffect(() => {
    let live = true;
    const proposed = proposals(draft.entries);
    if (proposed.size === 0) {
      setFound({ entries: [], unchecked: false });
      return;
    }
    // A read of a list or a body: every page, or the one body; undefined where it did not answer with data.
    const one = async <T,>(path: string): Promise<T | undefined> => {
      const r = await read<T>(path, () => live);
      return r?.kind === "ok" ? r.data : undefined;
    };
    const all = async <T,>(path: string): Promise<T[] | undefined> => {
      const items: T[] = [];
      for (let cursor: string | undefined; ; ) {
        const page = await one<{ items: T[]; next?: string }>(cursor === undefined ? path : `${path}?cursor=${enc(cursor)}`);
        if (page === undefined) return undefined;
        items.push(...page.items);
        if (page.next === undefined || !live) return items;
        cursor = page.next;
      }
    };
    void (async () => {
      let unchecked = false;
      const [profiles, assignments] = await Promise.all([all<S["ProfileBody"]>("/profiles"), all<S["AssignmentBody"]>("/assignments")]);
      if (!live) return;
      if (profiles === undefined || assignments === undefined) return setFound({ entries: [], unchecked: true });
      const bodies = await Promise.all([...new Set(selectedAssignments(draft.entries, assignments, draft.cluster))].map((r) => one<S["AssignmentRevisionBody"]>(`/assignment-revisions/${enc(r)}`)));
      if (!live) return;
      unchecked = bodies.some((b) => b === undefined);
      const selected = new Set(bodies.flatMap((b) => b?.profiles ?? []));
      const wanted = candidates(draft.entries, profiles, draft.cluster, selected);
      const revisions = await Promise.all(wanted.map((c) => one<S["ProfileRevisionBody"]>(`/profile-revisions/${enc(c.revision)}`)));
      if (!live) return;
      // Each distinct pin's fragment name and number, once.
      const pinned = [...new Set(revisions.flatMap((r) => r?.fragments ?? []))];
      const named = new Map<string, { name: string; number?: number }>();
      await Promise.all(pinned.map(async (frv) => {
        const f = await one<S["FragmentRevisionBody"]>(`/fragment-revisions/${enc(frv)}`);
        if (f !== undefined) named.set(frv, { name: f.name, number: f.number });
      }));
      if (!live) return;
      const entries: Found["entries"] = [];
      wanted.forEach((c, i) => {
        const r = revisions[i];
        if (r === undefined) return void (unchecked = true);
        const result = staleOf(c, r.fragments, (frv) => named.get(frv), proposed);
        if (result.kind === "unread") return void (unchecked = true);
        for (const stale of result.entries) entries.push({ stale, pins: r.fragments });
      });
      setFound({ entries, unchecked });
    })();
    return () => void (live = false);
  }, [read, draft.id, draft.revision, draft.cluster, again, regained, retry]);

  if (found === undefined || (found.entries.length === 0 && !found.unchecked && moved.length === 0)) return null;
  return (
    <Panel title={PINS_TITLE} testid="stale-pins">
      {found.entries.length > 0 && (
        <ul>
          {found.entries.map(({ stale, pins }) => (
            <Move key={`${stale.profile}\n${stale.fragment}`} draft={draft} stale={stale} pins={pins} waiting={waiting} seeChange={seeChange} moved={(sentence) => setMoved((m) => [...m, sentence])} />
          ))}
        </ul>
      )}
      {waiting !== undefined && found.entries.length > 0 && <p className="muted">{waiting}</p>}
      {moved.map((m) => <Status key={m} testid="pin-moved">{m}</Status>)}
      {found.unchecked && (
        <Status testid="pins-unchecked" actions={<button type="button" onClick={() => setRetry((x) => x + 1)}>{READ_PINS_AGAIN}</button>}>{PINS_UNCHECKED}</Status>
      )}
    </Panel>
  );
}

function Move({ draft, stale, pins, waiting, seeChange, moved }: { draft: Draft; stale: Stale; pins: string[]; waiting: string | undefined; seeChange: () => void; moved: (sentence: string) => void }) {
  const writes = useWrites();
  const [w, send] = useSend();
  const [note, setNote] = useState<string | undefined>();
  const gate = useGate(["author"], { cluster: draft.cluster });
  const busy = w !== undefined && w.outcome === undefined;
  const label = `Move the pin to ${revisionWords(stale.proposed)}`;
  const o = w?.outcome;
  useEffect(() => {
    if (doneOnce(w) !== undefined) moved(`Moved the pin of profile ${said(stale.profile)} to ${revisionWords(stale.proposed)}.`);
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
      body: { ...baseMember(stale.base), ...profileBody(movedPins(pins, stale.index, stale.proposedRevision)) },
      settled: settledFragment(draft.id, () => writes?.client?.currentEpoch),
    });
  };
  return (
    <li>
      <p>{stalePinSentence(stale)}</p>
      <p>
        <button type="button" className="outline" aria-label={`${label} in profile ${said(stale.profile)}`} onClick={press} disabled={gate !== undefined || waiting !== undefined || busy}>{label}</button>
        {gate !== undefined && <span> {gate}</span>}
      </p>
      {note !== undefined && <Status>{note}</Status>}
      <WriteResult w={w} done={() => ""} conflict={<Status testid="write-result" role="alert" actions={<button type="button" onClick={() => setNote(showTheirChange(seeChange))}>Show their change</button>}>{NOT_MOVED_CONFLICT}</Status>} />
    </li>
  );
}
