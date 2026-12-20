// What each entry of an open draft changes against what is published now, and whether a publication moved that since
// the entry took it (console design §5.9, ginsys/bronzeward#1355, #1352). The client makes the difference: it holds both
// sides. The comparison of bases is the one the server makes at publication (internal/api/publish.go checkInputs).

import { useEffect, useState } from "react";
import type { components } from "./api/v1";
import { type Changed, EntryName, isAdoption, isShared, keyOf, useEntryParts } from "./drafts.tsx";
import { LAYERS } from "./layers.ts";
import { Panel } from "./layout.tsx";
import { useSettled } from "./list.tsx";
import { safeText } from "./safe.ts";
import { StartChange } from "./start-change.tsx";
import { ADOPTION_MOVED, ASSIGNMENT_SELECTS_NOTHING, CHANGE_IN_NEW_DRAFT, CLUSTER_MOVED, DIFFERENCE_NOT_READ, NAME_NOT_SHOWN, NO_ADOPTION_DIFFERENCE, NO_DIFFERENCE, NOT_FOLLOWED_SINCE, SANITIZED_NOTICE, SHARED_LIBRARY_PIN, SHARED_MOVED, SHARED_REMOVAL_MOVED, SINCE_NOT_READ,WHAT_IT_CHANGES } from "./words.ts";

type S = components["schemas"];
type Head = { headRevision: number; revision: string | null };
type Use = S["ClusterAdoptionBody"];

/** Whether another publication moved what the entry was written over: `unlisted` where the cluster follows the name no
 *  longer, or not yet, so its counter cannot be read; `unread` where a read gave no answer. */
export type Since = "same" | "moved" | "unlisted" | "unread";

/** `head` is the head the entry names, null where the name has none; `use` is this cluster's adoption of the name, null
 *  where no adoption is listed; either is undefined where it was not read. The list leaves out a name the cluster stopped
 *  following while the server keeps its counter, so over no listed adoption nothing is claimed either way. */
export function since(e: Changed, head: Head | null | undefined, use: Use | null | undefined): Since {
  // A name with no head has nothing that could have moved.
  if (e.head === null) return "same";
  const adoption = (base: number | null | undefined): Since => (use === undefined ? "unread" : use === null ? "unlisted" : use.adoptionRevision === base ? "same" : "moved");
  if (isAdoption(e)) return adoption(e.base);
  const own = head === undefined ? "unread" : head === null || head.headRevision === e.base ? "same" : "moved";
  // A shared edit also moves the cluster's adoption, from the counter it was written from.
  const both = [own, isShared(e) && e.revision !== null ? adoption(e.adoptionBase) : "same"];
  return (["moved", "unread", "unlisted"] as const).find((s) => both.includes(s)) ?? "same";
}

/** Every line of both texts, each marked kept (space), published only (-) or this draft's (+). Past a size where the
 *  shortest script costs too much, the lines that differ are shown as one removal and one addition. */
export function lineDiff(published: string, draft: string): string {
  const lines = (t: string) => (t === "" ? [] : t.replace(/\n$/, "").split("\n"));
  const a = lines(published), b = lines(draft);
  let head = 0, tail = 0;
  while (head < a.length && head < b.length && a[head] === b[head]) head++;
  while (tail < a.length - head && tail < b.length - head && a[a.length - 1 - tail] === b[b.length - 1 - tail]) tail++;
  const x = a.slice(head, a.length - tail), y = b.slice(head, b.length - tail);
  // Never a spread into a call: a large document has more lines than a call takes arguments.
  let middle: string[] = [];
  if (x.length * y.length > 4_000_000) middle = x.map((l) => `-${l}`).concat(y.map((l) => `+${l}`));
  else {
    // common[i][j]: how many lines x from i and y from j keep.
    const common = Array.from({ length: x.length + 1 }, () => new Uint32Array(y.length + 1));
    for (let i = x.length - 1; i >= 0; i--)
      for (let j = y.length - 1; j >= 0; j--) common[i]![j] = x[i] === y[j] ? common[i + 1]![j + 1]! + 1 : Math.max(common[i + 1]![j]!, common[i]![j + 1]!);
    for (let i = 0, j = 0; i < x.length || j < y.length; ) {
      if (i < x.length && j < y.length && x[i] === y[j]) middle.push(` ${x[i++]}`), j++;
      else if (i < x.length && (j === y.length || common[i + 1]![j]! >= common[i]![j + 1]!)) middle.push(`-${x[i++]}`);
      else middle.push(`+${y[j++]}`);
    }
  }
  const kept = (l: string) => ` ${l}`;
  return a.slice(0, head).map(kept).concat(middle, a.slice(a.length - tail).map(kept)).join("\n");
}

type Body = Partial<S["FragmentRevisionBody"]> & { profiles?: string[]; fragments?: unknown };

/** A revision as the lines a person compares: what it declares as well as its text, since publication resolves what is
 *  declared; a profile's pins by name and number, which `pin` reads, an assignment's selections by name. */
export async function revisionText(kind: "fragment" | "profile" | "assignment", r: Body, pin: (id: string) => Promise<string>): Promise<string> {
  if (kind === "fragment") {
    const refs = Object.entries(r.declarations?.references ?? {}).sort(([a], [b]) => (a < b ? -1 : 1))
      .map(([name, d]) => `reference ${name}: ${d.kind}${d.version === undefined ? "" : `, version ${d.version}`}${d.encoding === undefined ? "" : `, ${d.encoding}`}`);
    const embedded = (r.declarations?.embedded ?? []).map((d) => `embedded ${d.format} at ${d.path}`);
    return [`layer: ${r.layer}`, ...refs, ...embedded, r.document ?? ""].join("\n");
  }
  // A revision that selects nothing is a line of its own, told apart from no revision at all.
  if (kind === "profile") return (await Promise.all((r.fragments as string[]).map(async (id) => `fragment ${await pin(id)}`))).join("\n") || "no fragments pinned";
  // An assignment selects profiles and fragments by name, so there is nothing to read for them.
  const named = (n: string) => safeText(n) ?? NAME_NOT_SHOWN;
  const profiles = (r.profiles ?? []).map((n) => `profile ${named(n)}`);
  const layers = LAYERS.flatMap((layer) => ((r.fragments as Record<string, string[]>)[layer] ?? []).map((n) => `${layer} fragment ${named(n)}`));
  return [...profiles, ...layers].join("\n") || NOTHING_SELECTED;
}
/** The one line an assignment that selects nothing reads as: told apart from no revision, which reads as "". */
const NOTHING_SELECTED = "no profiles or fragments selected";

/** `difference` is undefined where a side was not read, "" where the two sides are alike. `selectsNothing` is set for an
 *  assignment the draft adds that selects nothing, which is told in words and not as the one line it would add. */
export interface EntryFact { since: Since; difference: string | undefined; selectsNothing?: true }

/** The facts of every entry that changes something, of the draft as this read answered it: `d` is undefined while the
 *  draft is read again or that read failed, and facts of an earlier read are never shown. None for a closed one. */
export function useEntryChanges(d: S["DraftBody"] | undefined): ReadonlyMap<string, EntryFact> {
  const read = useSettled();
  const [got, setGot] = useState<{ of: S["DraftBody"]; facts: ReadonlyMap<string, EntryFact> }>();
  useEffect(() => {
    if (d === undefined || d.state !== "open") return;
    let live = true;
    const alive = () => live;
    // One read of each path for this read of the draft: entries share pins and heads.
    const asked = new Map<string, Promise<unknown>>();
    const body = <T,>(path: string): Promise<T | undefined> => {
      let answer = asked.get(path);
      if (answer === undefined) asked.set(path, (answer = read<T>(path, alive).then((r) => (r?.kind === "ok" ? r.data : undefined))));
      return answer as Promise<T | undefined>;
    };
    const useOf = async (of: string, head: string): Promise<Use | null | undefined> => {
      for (let cursor: string | undefined; ; ) {
        const path = `/${of}s/${encodeURIComponent(head)}/adoptions`;
        const page = await body<{ items: Use[]; next?: string }>(cursor === undefined ? path : `${path}?cursor=${encodeURIComponent(cursor)}`);
        if (page === undefined) return undefined;
        const row = page.items.find((u) => u.cluster === d.cluster && u.via === null);
        if (row !== undefined) return row;
        if (page.next === undefined) return null;
        cursor = page.next;
      }
    };
    const fact = async (e: Changed): Promise<EntryFact> => {
      const kind = isAdoption(e) ? e.of : e.kind;
      // An adoption is compared with what the cluster follows, never with the shared head.
      const head = e.head === null || isAdoption(e) ? null : await body<Head>(`/${kind}s/${encodeURIComponent(e.head)}`);
      const follows = isAdoption(e) || (isShared(e) && e.revision !== null);
      const use = !follows ? null : e.head === null ? null : await useOf(kind, e.head);
      const pin = async (id: string) => {
        const view = id.startsWith("prv_") ? "profile" : "fragment";
        const r = await body<{ name?: string; number?: number; cluster?: string | null }>(`/${view}-revisions/${encodeURIComponent(id)}`);
        if (r === undefined) throw new Error("not read");
        return `${safeText(r.name ?? "") ?? NAME_NOT_SHOWN} revision ${r.number}${r.cluster === null ? ` (${SHARED_LIBRARY_PIN})` : ""}`;
      };
      // An adoption changes what this cluster follows; every other entry what is published.
      const before = isAdoption(e) ? (use === undefined ? undefined : (use?.revision ?? null)) : head === undefined ? undefined : (head?.revision ?? null);
      const side = async (id: string | null) => {
        if (id === null) return "";
        const r = await body<Body>(`/${kind}-revisions/${encodeURIComponent(id)}`);
        return r === undefined ? undefined : revisionText(kind, r, pin).catch(() => undefined);
      };
      const [was, is] = before === undefined ? [undefined, undefined] : await Promise.all([side(before), side(e.revision)]);
      const difference = was === undefined || is === undefined ? undefined : was === is ? "" : lineDiff(was, is);
      // Nothing published and nothing selected: the line "+no profiles or fragments selected" is no change a person can read.
      const selectsNothing = kind === "assignment" && !isAdoption(e) && was === "" && is === NOTHING_SELECTED;
      return { since: since(e, head, use), difference, ...(selectsNothing && { selectsNothing: true as const }) };
    };
    const entries = d.entries.filter((e): e is Changed => e.kind !== "import-base");
    // One entry that cannot be worked out leaves the others theirs.
    const unread: EntryFact = { since: "unread", difference: undefined };
    void Promise.all(entries.map(async (e) => [keyOf(e), await fact(e).catch(() => unread)] as const)).then(async (facts) => {
      // This draft's own publication, or a write to it, moves what was read above and leaves the draft as it was read
      // out of date: only a draft still open at the revision read vouches for the counters.
      const now = await body<S["DraftBody"]>(`/drafts/${encodeURIComponent(d.id)}`);
      const same = now !== undefined && now.state === "open" && now.revision === d.revision;
      if (live) setGot({ of: d, facts: new Map(same ? facts : facts.map(([key]) => [key, unread] as const)) });
    });
    return () => void (live = false);
  }, [read, d]);
  return d !== undefined && got?.of === d ? got.facts : NO_FACTS;
}
const NO_FACTS: ReadonlyMap<string, EntryFact> = new Map();

// The fragment texts are the server's sanitized ones and keep their notice (console design §5.9).
const NOTICE_ID = "entry-changes-notice";
const isFragment = (e: Changed) => (isAdoption(e) ? e.of : e.kind) === "fragment";

function EntryChange({ e, fact, draft, cluster }: { e: Changed; fact: EntryFact; draft: string; cluster: string }) {
  const { kind, name, shared } = useEntryParts(e);
  const moved = isAdoption(e) ? ADOPTION_MOVED : !shared ? CLUSTER_MOVED : e.revision === null ? SHARED_REMOVAL_MOVED : SHARED_MOVED;
  return (
    <div data-testid="entry-change">
      <h4><EntryName e={e} /></h4>
      {fact.since === "moved" && <p role="status">{moved}</p>}
      {fact.since === "unread" && <p role="status">{SINCE_NOT_READ}</p>}
      {fact.since === "unlisted" && <p>{NOT_FOLLOWED_SINCE}</p>}
      {/* A cluster entry keeps its base, so this draft cannot take the change again: another one can. */}
      {fact.since === "moved" && !shared && !isAdoption(e) && (
        <div className="start"><StartChange target={{ kind: e.kind, name: e.name ?? e.machine ?? "", shared: false }} cluster={cluster} except={draft} what={`Change ${kind} ${name} again`} label={CHANGE_IN_NEW_DRAFT} variant="secondary" /></div>
      )}
      {fact.selectsNothing === true ? <p>{ASSIGNMENT_SELECTS_NOTHING}</p>
        : fact.difference === undefined ? <p>{DIFFERENCE_NOT_READ}</p>
        : fact.difference === "" ? <p>{isAdoption(e) ? NO_ADOPTION_DIFFERENCE : NO_DIFFERENCE}</p>
        : <pre className="diff" tabIndex={0} aria-label={`Change of ${kind} ${name}`} {...(isFragment(e) && { "aria-describedby": NOTICE_ID })}>{fact.difference}</pre>}
    </div>
  );
}

/** The panel of an open draft's page: under each entry's name, whether it was overtaken and what it changes. */
export function EntryChanges({ d, facts }: { d: S["DraftBody"]; facts: ReadonlyMap<string, EntryFact> }) {
  const entries = d.entries.filter((e): e is Changed => e.kind !== "import-base" && facts.has(keyOf(e)));
  return entries.length === 0 ? null : (
    <Panel title={WHAT_IT_CHANGES}>
      {entries.some((e) => isFragment(e) && facts.get(keyOf(e))!.difference) && <p id={NOTICE_ID} className="muted" data-testid="sanitized-notice">{SANITIZED_NOTICE}</p>}
      {entries.map((e) => <EntryChange key={keyOf(e)} e={e} fact={facts.get(keyOf(e))!} draft={d.id} cluster={d.cluster} />)}
    </Panel>
  );
}
