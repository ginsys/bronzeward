// The publication of a draft the server still holds (ginsys/bronzeward#1402): a publish operation of the draft that is queued or
// running refuses every write of the draft (409), whatever page started it. The draft's own body names none, and the operations
// list has no filter by draft, so the page reads the queued and the running publications and keeps those of this draft.

import { useEffect, useRef, useState } from "react";

import { WAIT_MS } from "./handover.ts";
import { useReads, useSettled } from "./list.tsx";

type Page = { items?: { id?: unknown; subject?: { draft?: unknown } | null }[]; next?: unknown };

// Queued first: a publication that starts running between the two reads is then seen by the second, and one that is queued when
// the first runs is seen by it. Running first would miss a publication that moves from queued to running between them.
const STATES = ["queued", "running"] as const;

export type Recorded = {
  // True while the server lists a publication of the draft as queued or running. It is false when there is none and when the list
  // could not be read: a page that cannot tell offers its buttons, and the server's refusal says why a write is not taken.
  held: boolean;
  // The list has answered once for this draft, rightly or not: until then the page offers neither Publish nor Adopt.
  answered: boolean;
};

// Read with the draft (`n` is the page's own count of its draft reads) and with every read the shell repeats; while a publication
// is listed, again WAIT_MS after each read has settled, so the server's record ends the hold whoever followed the publication.
// `ended` is told when a listed publication is no longer listed, for the page to read the draft again: it may now be published.
// `after` counts the events that make an earlier answer old (a publication this page sent has just been accepted, so the list that
// did not show it is not the list that will): the list is read again and the page holds both flows until it has answered under it.
export function useRecordedPublication(draft: string, n: number, ended: () => void, after = 0): Recorded {
  const read = useSettled();
  const { again, regained, view } = useReads();
  const [held, setHeld] = useState(false);
  const [answeredFor, setAnsweredFor] = useState<string>();
  const [settledAfter, setSettledAfter] = useState(after);
  const [tick, setTick] = useState(0);
  const was = useRef({ draft, held: false });
  const tell = useRef(ended);
  tell.current = ended;
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    void (async () => {
      let found = false;
      let unread = false;
      scan: for (const state of STATES) {
        for (let cursor: string | undefined; ; ) {
          const path = `/operations?kind=publish&state=${state}${cursor === undefined ? "" : `&cursor=${encodeURIComponent(cursor)}`}`;
          const r = await read<Page>(path, () => live);
          if (!live) return;
          if (r?.kind !== "ok" || !Array.isArray(r.data.items)) {
            unread = true;
            break scan;
          }
          if (r.data.items.some((o) => o?.subject?.draft === draft)) {
            found = true;
            break scan;
          }
          if (typeof r.data.next !== "string" || r.data.next === "") break;
          cursor = r.data.next;
        }
      }
      // A read that failed says nothing of the publication: the page offers its buttons, as ruled, and remembers what it knew, so
      // that it asks again, and reads the draft again once a read shows the publication gone.
      const before = was.current.draft === draft && was.current.held;
      const known = unread ? before : found;
      was.current = { draft, held: known };
      setHeld(found);
      setAnsweredFor(draft);
      setSettledAfter(after);
      if (before && !found && !unread) tell.current();
      if (known) timer = setTimeout(() => setTick((x) => x + 1), WAIT_MS);
    })();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [read, draft, n, again, regained, view, tick, after]);
  const answered = answeredFor === draft;
  // A read that is still to answer after the event `after` counts holds the page as a listed publication does: it is not known yet
  // whether the publication the event accepted is listed, and the buttons stay off without the panels being taken away.
  return { held: answered && (held || settledAfter !== after), answered };
}
