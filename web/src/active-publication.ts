// The publication of a draft the server still holds (ginsys/bronzeward#1402): a publish operation of the draft that is queued or
// running refuses every write of the draft (409), whatever page started it. The draft's own body names none, and the operations
// list has no filter by draft, so the page reads the queued and the running publications and keeps those of this draft.

import { useEffect, useState } from "react";

import { useReads, useSettled } from "./list.tsx";

type Page = { items?: { id?: unknown; subject?: { draft?: unknown } | null }[]; next?: unknown };

const STATES = ["running", "queued"] as const;

// The id of a publication of `draft` that is queued or running, or undefined when there is none or the list could not be read:
// a page that cannot tell offers its buttons, and the server's refusal says why a write is not taken. Read again with the draft
// (`n` is the page's own count of its draft reads) and with every read the shell repeats.
export function useRecordedPublication(draft: string, n: number): string | undefined {
  const read = useSettled();
  const { again, regained, view } = useReads();
  const [op, setOp] = useState<string>();
  useEffect(() => {
    let live = true;
    void (async () => {
      let found: string | undefined;
      scan: for (const state of STATES) {
        for (let cursor: string | undefined; ; ) {
          const path = `/operations?kind=publish&state=${state}${cursor === undefined ? "" : `&cursor=${encodeURIComponent(cursor)}`}`;
          const r = await read<Page>(path, () => live);
          if (!live) return;
          if (r?.kind !== "ok" || !Array.isArray(r.data.items)) break scan;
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
    })();
    return () => {
      live = false;
    };
  }, [read, draft, n, again, regained, view]);
  return op;
}
