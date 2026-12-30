// What the editors' Save names as read (persistence and API §3.1, baseRevision, ginsys/bronzeward#1366): a draft's first
// write of a fragment, profile or assignment, and every write of a shared one, is refused unless it names the revision
// published now. A pane names only a revision it showed: it reads the published head, draws its content and sends that
// revision, all from one state, so it can never send one the person was not shown.

import { type ReactNode, useEffect, useState } from "react";
import { useSettled } from "./list.tsx";

export type Noun = "fragment" | "profile" | "assignment";

interface Head { id: string; cluster: string | null; name?: string; machine?: string; revision: string | null; headRevision: number }

/** A cluster's use of a shared head, as `GET /{kind}s/{id}/adoptions` lists it: a row with a `via` is no adoption. */
interface Use { cluster: string; revision: string; via: string | null }

/** The published head of one source, as the pane has it: `none` where nothing is published (no head, or removed). A shared
 *  name also carries `adopted`, the library revision this draft's cluster's adoption holds (undefined: it holds none),
 *  read in the same state as the head, since a shared Save names both. */
export type Published<T> =
  | { state: "reading" | "failed" }
  | { state: "none"; counter: number | null; adopted: string | undefined }
  | { state: "shown"; counter: number; revision: string; content: T; adopted: string | undefined };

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
    // As for the adoption below: a list held from before a key was wanted again is not the current one.
    return () => {
      live = false;
      setList(undefined);
    };
  }, [read, noun, n, wanting]);
  const current = list?.n === n ? list : undefined;
  const head = current?.items === undefined ? undefined : headOf(current.items, key, shared, cluster);
  const revision = head?.revision ?? null;
  const wanted = revision === null ? "" : `${revision} ${n}`;
  // A shared head's adoption by this cluster, read for the head found now (a removed head is still a head, and a cluster
  // that follows it keeps its revision). `uses` is undefined where a page was not read.
  const adoptionOf = shared && head !== undefined ? `${head.id} ${n}` : "";
  const [adoption, setAdoption] = useState<{ wanted: string; uses: readonly Use[] | undefined }>();
  useEffect(() => {
    if (adoptionOf === "" || head === undefined) return;
    let live = true;
    void (async () => {
      const uses: Use[] = [];
      for (let cursor: string | undefined; ; ) {
        const path = `/${noun}s/${encodeURIComponent(head.id)}/adoptions`;
        const r = await read<{ items: Use[]; next?: string }>(cursor === undefined ? path : `${path}?cursor=${encodeURIComponent(cursor)}`, () => live);
        if (!live) return;
        if (r?.kind !== "ok") return setAdoption({ wanted: adoptionOf, uses: undefined });
        uses.push(...r.data.items);
        if (r.data.next === undefined) return setAdoption({ wanted: adoptionOf, uses });
        cursor = r.data.next;
      }
    })();
    // A key read again starts as "reading": the answer held for it before is the adoption as it was then, and an entry that
    // left the draft and came back would otherwise show it as the current one while the new read is in flight.
    return () => {
      live = false;
      setAdoption(undefined);
    };
  }, [read, noun, adoptionOf]);
  const [body, setBody] = useState<{ wanted: string; content: T | undefined }>();
  useEffect(() => {
    if (revision === null) return;
    let live = true;
    void read<T>(`/${noun}-revisions/${encodeURIComponent(revision)}`, () => live).then((r) => {
      if (live) setBody({ wanted, content: r?.kind === "ok" ? r.data : undefined });
    });
    return () => void (live = false);
  }, [read, noun, wanted]);
  if (!wanting) return { state: "none", counter: null, adopted: undefined };
  if (current === undefined) return { state: "reading" };
  if (current.items === undefined) return { state: "failed" };
  // Only for the head found now: an answer for a name no longer typed is another `adoptionOf` and is not read here.
  let adopted: string | undefined;
  if (adoptionOf !== "") {
    if (adoption?.wanted !== adoptionOf) return { state: "reading" };
    if (adoption.uses === undefined) return { state: "failed" };
    adopted = adoption.uses.find((u) => u.cluster === cluster && u.via === null)?.revision;
  }
  if (head === undefined || revision === null) return { state: "none", counter: head?.headRevision ?? null, adopted };
  if (body?.wanted !== wanted) return { state: "reading" };
  if (body.content === undefined) return { state: "failed" };
  return { state: "shown", counter: head.headRevision, revision, content: body.content, adopted };
}

/** A pane opened by Edit from the object starts with the published text (operator experience §5.4,
 *  ginsys/bronzeward#1355): the editor is filled once, from the published revision a write then names. Answers that
 *  revision once it did, so a later publication is shown beside the text and never written into the editor. */
export function usePrefill<T>(wanted: boolean, published: Published<T>, load: (content: T) => void): string | undefined {
  const [from, setFrom] = useState<string>();
  useEffect(() => {
    if (!wanted || from !== undefined || published.state !== "shown") return;
    load(published.content);
    setFrom(published.revision);
  }, [wanted, published.state]);
  return from;
}

/** Why the pane shows the published text: the entry is new over it, or the shared head moved since the entry's text. */
export type Why = "new" | "moved" | "removal-moved";

/** What a Save or Remove names as read, or why it cannot be sent yet. `view` is what the pane shows beside the text. */
export type Reading =
  | { ready: false; why: string }
  | { ready: true; base: string | undefined; view: Why | undefined; adopted: string | undefined };

export const notReading = (noun: Noun) => `Not sent: the published ${noun} is still being read.`;
export const notReadFailed = (noun: Noun) => `Not sent: the published ${noun} could not be read. Read it again.`;
export const READ_PUBLISHED_AGAIN = "Read the published one again";

/** `entry` is the draft's entry the pane edits, if any: a cluster entry keeps its base, so its writes name nothing; a
 *  shared one takes a new base at every write. It reads only what the pane shows now, for the name typed now. */
export function readingOf<T>(noun: Noun, entry: { base: number | null; revision?: string | null } | undefined, shared: boolean, published: Published<T>, filled?: string): Reading {
  if (entry !== undefined && !shared) return { ready: true, base: undefined, view: undefined, adopted: undefined };
  if (published.state === "reading") return { ready: false, why: notReading(noun) };
  if (published.state === "failed") return { ready: false, why: notReadFailed(noun) };
  const base = published.state === "shown" ? published.revision : undefined;
  // A shared write also names the adoption the pane read, which a cluster's own write never takes a base from.
  const adopted = shared && (published.state === "shown" || published.state === "none") ? published.adopted : undefined;
  // A pane filled from a published revision says when that revision is no longer the published one, a removal included.
  if (entry === undefined) return { ready: true, base, view: filled !== undefined && base !== filled ? "moved" : base === undefined ? undefined : "new", adopted };
  // The head the entry was written over, shown by the entry's own text, needs no second view.
  const counter = published.state === "shown" || published.state === "none" ? published.counter : null;
  // A removal the draft holds has no text of its own, so what is published is shown before a write names it.
  return { ready: true, base, view: counter !== entry.base ? (entry.revision === null ? "removal-moved" : "moved") : entry.revision === null && base !== undefined ? "new" : undefined, adopted };
}

/** What this cluster follows of the shared name the pane read, in one sentence: the adoption a shared Save names. */
export function followedSentence(noun: Noun, called: string, published: Published<unknown>): string | undefined {
  if (published.state !== "shown" && published.state !== "none") return undefined;
  if (published.adopted === undefined) return `This cluster does not follow the shared ${noun} ${called}. Saving makes it follow what you save.`;
  if (published.state === "shown" && published.adopted === published.revision) return `This cluster follows the published shared ${noun} ${called}. Saving moves it to what you save.`;
  return `This cluster follows another revision of the shared ${noun} ${called} than the published one. Saving moves it to what you save.`;
}

/** Whether the pane reads the published head at all. */
export const readsPublished = (entry: object | undefined, shared: boolean) => entry === undefined || shared;

/** Whether a settled write's answer is the server's refusal of a revision that is no longer current. */
export const isStaleBase = (o: { kind: string; problem?: { readonly [member: string]: unknown } | null } | undefined) =>
  o?.kind === "refused" && o.problem?.["rule"] === "stale-base";

/** The sentence of followedSentence, once the pane has read what this cluster follows. */
export function FollowedNow({ sentence }: { sentence: string | undefined }) {
  return sentence === undefined ? null : <p role="status" data-testid="followed-now">{sentence}</p>;
}

const sentence = (noun: Noun, called: string, why: Why, published: boolean) => {
  if (!published) return why === "removal-moved" ? `Another publication removed the ${noun} ${called} too.` : `The ${noun} ${called} is no longer published: it was removed after the text you wrote from.`;
  if (why === "new") return `The ${noun} ${called} is already published. Saving replaces it with what you save.`;
  if (why === "removal-moved") return `The ${noun} ${called} changed after this draft removed it.`;
  return `The ${noun} ${called} changed after the text you wrote from. Compare the published one with yours, change yours if needed, then save.`;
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
