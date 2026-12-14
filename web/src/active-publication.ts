// The publication of a draft the server still holds (ginsys/bronzeward#1402): a publish operation of the draft that is queued or
// running refuses every write of the draft (409), whatever page started it. The draft's own body names none, and the operations
// list has no filter by draft, so the page reads the queued and the running publications and keeps those of this draft.

import { useEffect, useState } from "react";

import { WAIT_MS } from "./handover.ts";
import { useReads, useSettled } from "./list.tsx";

type Page = { items?: { id?: unknown; subject?: { draft?: unknown } | null }[]; next?: unknown };

// Queued first: a publication that starts running between the two reads is then seen by the second, and one that is queued when
// the first runs is seen by it. Running first would miss a publication that moves from queued to running between them.
const STATES = ["queued", "running"] as const;

export type Recorded = {
  // The id of a publication of the draft that is queued or running, or undefined when there is none or the list could not be read:
  // a page that cannot tell offers its buttons, and the server's refusal says why a write is not taken.
  op: string | undefined;
  // The list has answered once for this draft, rightly or not: until then the page offers neither Publish nor Adopt.
  answered: boolean;
};

// Read with the draft (`n` is the page's own count of its draft reads), with every read the shell repeats, and every WAIT_MS for
// as long as a publication is recorded: the hold ends when the server says the publication has, however the page followed it.
export function useRecordedPublication(draft: string, n: number): Recorded {
  const read = useSettled();
  const { again, regained, view } = useReads();
  const [op, setOp] = useState<string>();
  const [answeredFor, setAnsweredFor] = useState<string>();
  const [tick, setTick] = useState(0);
  useEffect(() => {
    let live = true;
    void (async () => {
      let found: string | undefined;
      scan: for (const state of STATES) {
        for (let cursor: string | undefined; ; ) {
          const path = `/operations?kind=publish&state=${state}${cursor === undefined ? "" : `&cursor=${encodeURIComponent(cursor)}`}`;
          const r = await read<Page>(path, () => live);
          if (!live) return;
          if (r?.kind !== "ok" || !Array.isArray(r.data.items)) {
            found = undefined;
            break scan;
          }
          const hit = r.data.items.find((o) => o?.subject?.draft === draft && typeof o.id === "string" && o.id !== "");
          if (hit !== undefined) {
            found = hit.id as string;
            break scan;
          }
          if (typeof r.data.next !== "string" || r.data.next === "") break;
          cursor = r.data.next;
        }
      }
      setOp(found);
      setAnsweredFor(draft);
    })();
    return () => {
      live = false;
    };
  }, [read, draft, n, again, regained, view, tick]);
  useEffect(() => {
    if (op === undefined) return;
    const t = setTimeout(() => setTick((x) => x + 1), WAIT_MS);
    return () => clearTimeout(t);
  }, [op, tick]);
  const answered = answeredFor === draft;
  return { op: answered ? op : undefined, answered };
}
