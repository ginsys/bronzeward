// What the editors' Save names as read (persistence and API §3.1, baseRevision, ginsys/bronzeward#1366): a draft's first
// write of a fragment, profile or assignment, and every write of a shared one, is refused unless it names the revision
// published now. A pane names only a revision it showed: it reads the published head, draws its content and sends that
// revision, all from one state, so it can never send one the person was not shown.

import { type ReactNode, useEffect, useRef, useState } from "react";
import { useSettled } from "./list.tsx";

export type Noun = "fragment" | "profile" | "assignment";

interface Head { cluster: string | null; name?: string; machine?: string; revision: string | null; headRevision: number }

/** The published head of one source, as the pane has it: `none` where nothing is published (no head, or removed). */
export type Published<T> =
  | { state: "reading" | "failed" }
  | { state: "none"; counter: number | null }
  | { state: "shown"; counter: number; revision: string; content: T };

/** The head of `key` (a name, or a machine) in the list: a shared one is the library's, else the draft's cluster's. */
export const headOf = <H extends Head>(heads: readonly H[], key: string, shared: boolean, cluster: string): H | undefined =>
  heads.find((h) => (h.name ?? h.machine) === key && (shared ? h.cluster === null : h.cluster === cluster));

/** Reads the published head of `key` and its revision. An empty key reads nothing and is `none`. A change of `n` reads
 *  both again, and it is `reading` until the new answers are in. */
export function usePublished<T>(noun: Noun, key: string, shared: boolean, cluster: string, n: number): Published<T> {
  const read = useSettled();
  const wanting = key !== "";
  // Every page of the heads, as one read of this `n`; `items` is undefined where a page was not read.
  const [list, setList] = useState<{ n: number; items: readonly Head[] | undefined }>();
  useEffect(() => {
    if (!wanting) return;
    let live = true;
    void (async () => {
      const items: Head[] = [];
      for (let cursor: string | undefined; ; ) {
        const r = await read<{ items: Head[]; next?: string }>(cursor === undefined ? `/${noun}s` : `/${noun}s?cursor=${encodeURIComponent(cursor)}`, () => live);
        if (!live) return;
        if (r?.kind !== "ok") return setList({ n, items: undefined });
        items.push(...r.data.items);
        if (r.data.next === undefined) return setList({ n, items });
        cursor = r.data.next;
      }
    })();
    return () => void (live = false);
  }, [read, noun, n, wanting]);
  const current = list?.n === n ? list : undefined;
  const head = current?.items === undefined ? undefined : headOf(current.items, key, shared, cluster);
  const revision = head?.revision ?? null;
  const wanted = revision === null ? "" : `${revision} ${n}`;
  const [body, setBody] = useState<{ wanted: string; content: T | undefined }>();
  useEffect(() => {
    if (revision === null) return;
    let live = true;
    void read<T>(`/${noun}-revisions/${encodeURIComponent(revision)}`, () => live).then((r) => {
      if (live) setBody({ wanted, content: r?.kind === "ok" ? r.data : undefined });
    });
    return () => void (live = false);
  }, [read, noun, wanted]);
  if (!wanting) return { state: "none", counter: null };
  if (current === undefined) return { state: "reading" };
  if (current.items === undefined) return { state: "failed" };
  if (head === undefined || revision === null) return { state: "none", counter: head?.headRevision ?? null };
  if (body?.wanted !== wanted) return { state: "reading" };
  if (body.content === undefined) return { state: "failed" };
  return { state: "shown", counter: head.headRevision, revision, content: body.content };
}

/** Why the pane shows the published text: the entry is new over it, the shared head moved since the entry's text, or the
 *  server refused the last Save because the pane's reading was no longer current. */
export type Why = "new" | "moved" | "refused";

/** What a Save or Remove names as read, or why it cannot be sent yet. `view` is what the pane shows beside the text. */
export type Reading =
  | { ready: false; why: string }
  | { ready: true; base: string | undefined; view: Why | undefined };

export const notReading = (noun: Noun) => `Not sent: the published ${noun} is still being read.`;
export const notReadFailed = (noun: Noun) => `Not sent: the published ${noun} could not be read. Read it again.`;
export const READ_PUBLISHED_AGAIN = "Read the published one again";

/** `entry` is the draft's entry the pane edits, if any: a cluster entry keeps its base, so its writes name nothing; a
 *  shared one takes a new base at every write. `refused` says the last write was refused as stale. */
export function readingOf<T>(noun: Noun, entry: { base: number | null } | undefined, shared: boolean, published: Published<T>, refused: boolean): Reading {
  if (entry !== undefined && !shared) return { ready: true, base: undefined, view: undefined };
  if (published.state === "reading") return { ready: false, why: notReading(noun) };
  if (published.state === "failed") return { ready: false, why: notReadFailed(noun) };
  const base = published.state === "shown" ? published.revision : undefined;
  if (refused) return { ready: true, base, view: "refused" };
  if (entry === undefined) return { ready: true, base, view: base === undefined ? undefined : "new" };
  // The head the entry was written over, shown by the entry's own text, needs no second view.
  const counter = published.state === "shown" || published.state === "none" ? published.counter : null;
  return { ready: true, base, view: counter === entry.base ? undefined : "moved" };
}

/** Whether the pane reads the published head at all. */
export const readsPublished = (entry: object | undefined, shared: boolean) => entry === undefined || shared;

/** Whether the server refused the last write as stale, kept for the name or machine (and scope) it was sent under:
 *  `key` is what the pane stands on now, so an answer that comes after the person changed it says nothing about the
 *  new one. `sending` marks the key a write is sent under; `refuse` is the stale answer; `clear` is a done write. */
export function useRefusal(key: string) {
  const [refusedFor, setRefusedFor] = useState<string>();
  const sentUnder = useRef(key);
  return {
    refused: refusedFor === key,
    sending: () => void (sentUnder.current = key),
    refuse: () => setRefusedFor(sentUnder.current),
    clear: () => setRefusedFor(undefined),
  };
}

/** Whether a settled write's answer is the server's refusal of a revision that is no longer current. */
export const isStaleBase = (o: { kind: string; problem?: { readonly [member: string]: unknown } | null } | undefined) =>
  o?.kind === "refused" && o.problem?.["rule"] === "stale-base";

const sentence = (noun: Noun, called: string, why: Why, published: boolean) => {
  if (!published) return `The ${noun} ${called} is no longer published: it was removed after the text you wrote from.`;
  if (why === "new") return `The ${noun} ${called} is already published. Saving replaces it with what you save.`;
  if (why === "moved") return `The ${noun} ${called} changed after the text you wrote from. Compare the published one with yours, change yours if needed, then save.`;
  return `The ${noun} ${called} changed after you read it, so nothing was saved. Compare the published one with yours, change yours if needed, then save again.`;
};

export const HOLDS_PUBLISHED = "The editor holds what is published now.";

/** The published content beside the person's own, with one sentence that says why it is there. `same` says the editor
 *  holds exactly it, and then it is not drawn twice. `children` draws the content. */
export function PublishedView({ noun, called, why, published, same, children }: { noun: Noun; called: string; why: Why; published: boolean; same: boolean; children?: ReactNode }) {
  return (
    <div role="group" aria-label="Published now" data-testid="published-now">
      <p role="status">{sentence(noun, called, why, published)}{published && same && ` ${HOLDS_PUBLISHED}`}</p>
      {published && !same && (
        <>
          <h4>Published now</h4>
          {children}
        </>
      )}
    </div>
  );
}
