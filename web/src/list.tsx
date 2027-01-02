// The reads every list and item view shares (client contracts §2 pagination row, §8.2 cursor-invalid
// row): cursor pages read on request or all at once, a list restarted when its cursor is refused,
// path links per resource (B3) and shortened identifiers (G23).

import { createContext, type ReactNode, useCallback, useContext, useEffect, useRef, useState } from "react";
import type { Client, ReadResult } from "./request.ts";
import { follow } from "./router.ts";
import { Empty, Loading, Status } from "./states.tsx";
import { bodiesOf, genOf } from "./bodies.ts";

export type Load<T> = { kind: "loading" } | ReadResult<T>;
export type Failed = Exclude<ReadResult<unknown>, { kind: "ok" | "discarded" }>;
// A list's read that failed after the server refused its cursor: what was read before is gone with
// the cursor (§8.2), so nothing of it stays shown.
export type Dropped = { kind: "dropped"; failed: Failed };

export interface Reads {
  client: Pick<Client, "read"> & Partial<Pick<Client, "post">>;
  // Renders a read's answer while `live`, or hands it to the shell (sign-in, revocation, offline,
  // the process's refusal); without an answer, what `held` says is shown stays under the banner,
  // and the result is true.
  settle: <T>(res: ReadResult<T>, set: (r: Load<T>) => void, live: () => boolean, held: () => boolean) => boolean;
  // `settle` as it was before a page counted its reads through it: a read that is no part of the page's counted set
  // settles here, so it is not taken for one of them.
  shell?: Reads["settle"];
  // From now, true until the shell invalidates every read in flight: the process's refusal, a new
  // epoch, a revocation or sign-out.
  undropped: () => () => boolean;
  // The client's view, path and query: an answer read under another is discarded, so a page's
  // reads start again on each change, the browser's own filters included.
  view: string;
  // Bumped each time the page reads again.
  again: number;
  // Bumped each time the offline banner ends because a read answered.
  regained: number;
  go: (to: string) => void;
  failure: (res: Failed) => ReactNode;
}
const ReadContext = createContext<Reads | undefined>(undefined);
export const ReadsProvider = ReadContext.Provider;
export const useReads = () => useContext(ReadContext)!;

// What a view shows until its read answers with data: loading, nothing for a discarded read, or the
// failure; undefined once there is data.
export function usePending(load: Load<unknown> | Dropped, what: string): ReactNode | undefined {
  const { failure } = useReads();
  if (load.kind === "loading") return <Loading what={what} />;
  if (load.kind === "discarded") return null;
  if (load.kind === "dropped") return <><Status testid="restarted">{RESTARTED}</Status>{failure(load.failed)}</>;
  return load.kind === "ok" ? undefined : failure(load);
}

export const RESTARTED = "The server no longer accepted this list's position, so it was read again from its start.";

// `extra` holds the last page's other members, such as the dependencies' lastPass.
export interface Listed<T> { items: T[]; next: string | undefined; restarted: boolean; extra?: Record<string, unknown> }
export type Page<T> = { items: T[]; next?: string };

// Reads on from `from` until it holds `least` rows or no page is left (0 reads one page, Infinity
// every page), while `going` holds: a read a newer one superseded sends no further request, though
// the answer in flight still settles. A 400 cursor-invalid drops the items read so far and restarts
// once from the first page; a failure after that is dropped, never the list read before it.
export async function readPages<T>(client: Reads["client"], path: string, query: string, from: Listed<T>, least: number, going: () => boolean = () => true): Promise<ReadResult<Listed<T>> | Dropped> {
  let { items, next } = from;
  let restarted = false;
  for (;;) {
    const q = new URLSearchParams(query);
    if (next !== undefined) q.set("cursor", next);
    const res = await client.read<Page<T>>(q.size > 0 ? `${path}?${q}` : path);
    if (res.kind === "restart" && !restarted && next !== undefined) {
      [items, next, restarted] = [[], undefined, true];
    } else if (res.kind === "ok") {
      const { items: got, next: after, ...extra } = res.data;
      [items, next] = [[...items, ...got], after];
      if (items.length >= least || next === undefined) return { kind: "ok", data: { items, next, restarted, ...(Object.keys(extra).length > 0 && { extra }) } };
    } else {
      const failed = res.kind === "restart" ? { kind: "refused" as const, status: 400, problem: res.problem } : res;
      return restarted && failed.kind !== "discarded" ? { kind: "dropped", failed } : failed;
    }
    if (!going()) return { kind: "discarded" };
  }
}

// A read's result, and whether it holds data: a read again that finds no answer keeps that data
// under the offline banner, whatever the page's other reads showed.
export function useHeld<T, X extends { kind: string } = never>(): [Load<T> | X, (r: Load<T> | X) => void, () => boolean] {
  const [load, setLoad] = useState<Load<T> | X>({ kind: "loading" });
  const has = useRef(false);
  const put = useCallback((r: Load<T> | X) => {
    has.current = r.kind === "ok";
    setLoad(r);
  }, []);
  return [load, put, useCallback(() => has.current, [])];
}

// What settles a list's read: a dropped read hands its failure on, holds no data, so a failure
// without answer is never kept under the offline banner, and is shown as dropped.
export function settling<D>(res: ReadResult<D> | Dropped, put: (r: Load<D> | Dropped) => void, held: () => boolean): [ReadResult<D>, (r: Load<D>) => void, () => boolean] {
  return res.kind === "dropped" ? [res.failed, () => put(res), () => false] : [res, put, held];
}

// What a view that keeps its own data gives a read (W3, #443): whether it keeps data now, which a
// read without answer keeps under the banner; and, at each read that settles, whether it found no
// answer and kept the data. The view reads again through the page's own `again`.
export interface Keep { held: () => boolean; lost: (lost: boolean) => void }

// The read's own `held`, or the keeping view's; `lost` is told each settled read's outcome.
function useKeep(keep: Keep | undefined, held: () => boolean): [() => boolean, (lost: boolean) => void] {
  const k = useRef(keep);
  k.current = keep;
  return [useCallback(() => (k.current === undefined ? held() : k.current.held()), [held]), useCallback((lost: boolean) => k.current?.lost(lost), [])];
}

// Settles a read and tells `lost` its outcome, only while it is live: a read a newer one superseded
// settles late with nothing kept, and must not clear the lost mark the newer read set.
export function settleKept<T>(settle: Reads["settle"], lost: (lost: boolean) => void, res: ReadResult<T>, set: (r: Load<T>) => void, live: () => boolean, held: () => boolean): void {
  const kept = settle(res, set, live, held);
  if (live()) lost(kept);
}

// A list read from its start each time the path, query or `all` changes, showing loading, and each
// time the view changes or the page reads again, keeping what it shows until the read answers: the
// same list under a new view is still the same data, so it is read as far as it was shown. `more`
// reads on. One read at a time: while a
// start's read or a `more` is in flight, `more` waits. A read that a newer start superseded reads no
// further page and settles as not live: the shell still takes its refusal of the credentials, and
// ignores the rest. A change of `n` reads the list again from its start and keeps what it shows.
export function useList<T>(path: string, query: string, all: boolean, keep?: Keep, n = 0): [Load<Listed<T>> | Dropped, (() => void) | undefined, boolean] {
  const { client, settle, undropped, again, view } = useReads();
  const [list, put, own] = useHeld<Listed<T>, Dropped>();
  const [held, lost] = useKeep(keep, own);
  const start = useRef(0);
  const key = useRef<string | undefined>(undefined);
  // The start whose read is in flight, the first page's or a `more`'s.
  const reading = useRef<number | undefined>(undefined);
  // The rows a read again reads at least: those shown, and one more while a `more` is in flight.
  const want = useRef(0);
  const [busy, setBusy] = useState(false);
  const read = useCallback((from: Listed<T>, least: number) => {
    const n = (reading.current = start.current);
    const ok = undropped();
    setBusy(true);
    void readPages<T>(client, path, query, from, least, () => n === start.current).then((res) => {
      const live = n === start.current;
      if (live) {
        reading.current = undefined;
        setBusy(false);
        if (res.kind === "ok") want.current = res.data.items.length;
      }
      const [r, set, shows] = settling(res, put, held);
      settleKept(settle, lost, r, set, () => live && ok(), shows);
    });
  }, [client, settle, undropped, put, held, lost, path, query]);
  useEffect(() => {
    start.current++;
    // An empty path reads nothing: the caller has no use for the list as the page stands.
    if (path === "") return;
    const k = JSON.stringify([path, query, all]);
    if (key.current !== k) {
      key.current = k;
      want.current = 0;
      put({ kind: "loading" });
    }
    read({ items: [], next: undefined, restarted: false }, all ? Infinity : want.current);
    return () => void start.current++;
  }, [read, put, view, path, query, all, again, n]);
  const more = useCallback(() => {
    if (list.kind !== "ok" || reading.current === start.current) return;
    want.current = list.data.items.length + 1;
    read(list.data, 0);
  }, [read, list]);
  return [list, list.kind === "ok" && list.data.next !== undefined ? more : undefined, busy];
}

// An item read each time its path changes, showing loading, and each time the view changes or the
// page reads again, keeping what it shows until the read answers. A change of `n` reads it again.
// `onSettled` is told each time a read settles while it is live, whatever it found, a read the shell
// kept the old data for included; a read a newer one superseded does not tell it (ginsys/bronzeward#820). It is the one the
// page had when the read began, not the latest one, and is told whether the read answered, so a caller can tie what it
// derives to the read that gave the data.
export function useItem<T>(path: string, keep?: Keep, n = 0, onSettled?: (answered: boolean) => void): Load<T> {
  const { client, settle, undropped, again, view } = useReads();
  const [item, put, own] = useHeld<T>();
  const [held, lost] = useKeep(keep, own);
  const key = useRef<string | undefined>(undefined);
  const told = useRef(onSettled);
  told.current = onSettled;
  useEffect(() => {
    const ok = undropped();
    let live = true;
    const mine = told.current;
    if (key.current !== path) {
      key.current = path;
      put({ kind: "loading" });
    }
    void client.read<T>(path).then((res) => {
      // The body the page reads is the one a title built on this object uses, and is read no more.
      if (res.kind === "ok" && live && ok()) bodiesOf(client).offer(genOf(view, again), path, res.data);
      settleKept(settle, lost, res, put, () => live && ok(), held);
      if (live && ok()) mine?.(res.kind === "ok");
    });
    return () => void (live = false);
  }, [client, settle, undropped, put, held, lost, view, path, again, n]);
  return item;
}

// A one-off read a view starts itself, settled through the shell as every page read is: a refusal of
// the credentials ends the page, the process's refusal shows the state before the entry, and a read
// without answer shows the offline banner, the view's own text kept (ginsys/bronzeward#517 H11). It
// answers the read's result while `live` and not invalidated by the shell; otherwise undefined.
export async function settledRead<T>(reads: Pick<Reads, "client" | "settle" | "undropped">, path: string, live: () => boolean = () => true, held: () => boolean = () => true): Promise<Load<T> | undefined> {
  const ok = reads.undropped();
  const res = await reads.client.read<T>(path);
  let out: Load<T> | undefined;
  reads.settle(res, (r) => void (out = r), () => live() && ok(), held);
  return out;
}
// settledRead for a POST that only reads (the equivalence check): the same settling through the shell.
export async function settledPost<T>(reads: Pick<Reads, "client" | "settle" | "undropped">, path: string, live: () => boolean = () => true, held: () => boolean = () => true): Promise<Load<T> | undefined> {
  const ok = reads.undropped();
  const res = await reads.client.post!<T>(path);
  let out: Load<T> | undefined;
  reads.settle(res, (r) => void (out = r), () => live() && ok(), held);
  return out;
}
export function useSettled() {
  const { client, settle, undropped } = useReads();
  return useCallback(<T,>(path: string, live?: () => boolean, held?: () => boolean) => settledRead<T>({ client, settle, undropped }, path, live, held), [client, settle, undropped]);
}

const AT_ONCE = 4;

// A list's items, every page of it, else the body; null where it was not read.
async function whole(read: ReturnType<typeof useSettled>, path: string, live: () => boolean): Promise<unknown> {
  const items: unknown[] = [];
  for (let cursor: string | undefined; ; ) {
    const r = await read<{ items?: unknown[]; next?: string }>(cursor === undefined ? path : `${path}?cursor=${encodeURIComponent(cursor)}`, live);
    if (!live() || r?.kind !== "ok") return null;
    if (r.data.items === undefined) return r.data;
    items.push(...r.data.items);
    if (r.data.next === undefined) return items;
    cursor = r.data.next;
  }
}

// What each path answers, absent while it is read, and a way to read one path again, without its old answer. What was read
// before stays up while it is read again, except where `of` changes: those answers are of something else.
export function useEachAgain(paths: readonly string[], of = ""): readonly [ReadonlyMap<string, unknown>, (path: string) => void] {
  const read = useSettled();
  const { again, view } = useReads();
  const [held, setHeld] = useState<{ of: string; got: ReadonlyMap<string, unknown> }>({ of, got: new Map() });
  if (held.of !== of) setHeld({ of, got: new Map() });
  const now = useRef(of);
  now.current = of;
  // The last time each path was asked: an answer to an earlier one is not taken.
  const last = useRef(new Map<string, number>());
  const take = useCallback(async (path: string, live: () => boolean) => {
    const turn = (last.current.get(path) ?? 0) + 1;
    last.current.set(path, turn);
    // A superseded read is not live: the shell takes nothing of it but a refusal of the credentials.
    const latest = () => live() && last.current.get(path) === turn;
    const body = await whole(read, path, latest);
    if (latest()) setHeld((h) => ({ of: h.of, got: new Map(h.got).set(path, body) }));
  }, [read]);
  const key = paths.join("\n");
  useEffect(() => {
    let live = true;
    const left = key === "" ? [] : key.split("\n");
    const worker = async () => {
      for (let path = left.shift(); path !== undefined && live; path = left.shift()) await take(path, () => live);
    };
    for (let i = 0; i < AT_ONCE; i++) void worker();
    return () => void (live = false);
  }, [take, key, of, again, view]);
  // A read that a person started ends with the view that showed it.
  const gone = useRef(false);
  useEffect(() => {
    gone.current = false;
    return () => void (gone.current = true);
  }, []);
  const reread = useCallback((path: string) => {
    const at = now.current;
    setHeld((h) => ({ of: h.of, got: new Map([...h.got].filter(([p]) => p !== path)) }));
    void take(path, () => !gone.current && now.current === at);
  }, [take]);
  return [held.got, reread];
}

export const useEach = (paths: readonly string[], of = "") => useEachAgain(paths, of)[0];

// No page shows an identifier (docs/design/console-pages.md §6): a link has no title attribute, and a name that is not
// read says so in words, never as the identifier. Quiet is on everywhere; the context stays only until the code that
// still asks it is gone.
const Quiet = createContext(true);
export const NoIdentifiers = Quiet.Provider;
export const useQuiet = () => useContext(Quiet);
export const NAME_UNAVAILABLE = "name unavailable";

// A resource's own path, opened in the page or, with the browser's own handling, in a new tab.
// `button` draws the link as Oat's button (a.button), filled or, with "outline", the secondary one: the markup, the route and the
// keyboard are the link's own. The caller gives the text; a link given none says its name is unavailable.
export function Ref({ to, children, button, label, current }: { to: string; children?: ReactNode; button?: "filled" | "outline"; label?: string; current?: boolean }) {
  const { go } = useReads();
  const className = button === undefined ? undefined : button === "outline" ? "button outline" : "button";
  return <a href={to} {...(className === undefined ? {} : { className })} {...(label === undefined ? {} : { "aria-label": label })} {...(current === true && { "aria-current": "page" as const })} onClick={(e) => follow(e, go, to)}>{children ?? NAME_UNAVAILABLE}</a>;
}

// The view each identifier prefix links to; any other identifier says its name is unavailable.
const VIEWS: Record<string, string> = {
  cl: "clusters", drf: "drafts", mch: "machines", frg: "fragments", frv: "fragment-revisions", prf: "profiles", prv: "profile-revisions",
  asg: "assignments", asr: "assignment-revisions", rel: "releases", pln: "plans", op: "operations", dep: "dependencies",
  ing: "ingestions", ibr: "import-base-revisions", rul: "rules", cdl: "deletions",
};
export const viewOf = (id: string) => {
  const prefix = id.slice(0, Math.max(id.indexOf("_"), 0));
  return Object.hasOwn(VIEWS, prefix) ? VIEWS[prefix] : undefined;
};

// `text` is the link's text once the name is known. A caller whose text arrives after a read passes it here in every
// state: the link is then one element before and after, and keeps the focus a person put on it.
export function Id({ id, none = "none", text }: { id: string | null | undefined; none?: string; text?: ReactNode }) {
  if (id == null) return none;
  const view = viewOf(id);
  return view === undefined ? NAME_UNAVAILABLE : <Ref to={`/${view}/${encodeURIComponent(id)}`}>{text}</Ref>;
}

// The rule an approval names (wireframe W7): the word "rule" links its page.
export const RuleWord = ({ id }: { id: string }) => (viewOf(id) === "rules" ? <Ref to={`/rules/${encodeURIComponent(id)}`}>rule</Ref> : <>rule</>);

export const Head = ({ cols }: { cols: readonly string[] }) => <thead><tr>{cols.map((c) => <th key={c} scope="col">{c}</th>)}</tr></thead>;

// A table that scrolls on its own at narrow widths instead of the page (WCAG 1.4.10), reachable
// by keyboard to scroll.
export const Scroll = ({ label, testid, children }: { label: string; testid?: string; children: ReactNode }) => (
  <div className="scroll" role="region" aria-label={label} tabIndex={0}><table data-testid={testid}>{children}</table></div>
);

// A list with nothing in it, which still says when it was read again from its start (PAGE-02).
export const EmptyList = ({ list, text }: { list: Listed<unknown>; text: ReactNode }) => (
  <>{list.restarted && <Status testid="restarted">{RESTARTED}</Status>}<Empty text={text} /></>
);

// The count, the next page on request (one at a time), and the restart notice.
// `secondary` draws Show more as the outline button, for a page whose one filled button is its own (the console layout, §2.3).
export function More({ list, shown, more, busy, secondary = false }: { list: Listed<unknown>; shown: number; more: (() => void) | undefined; busy: boolean; secondary?: boolean }) {
  return (
    <>
      {list.restarted && <Status testid="restarted">{RESTARTED}</Status>}
      <p data-testid="count">
        {more === undefined ? `Showing ${shown} of ${list.items.length}.` : `Showing ${shown}; more pages to read.`}{" "}
        {more !== undefined && <button type="button" {...(secondary && { className: "outline" })} onClick={more} disabled={busy}>Show more</button>}
      </p>
    </>
  );
}
