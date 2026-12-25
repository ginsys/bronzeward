// The parts of the one-draft page (docs/design/console-pages.md §5.9, ginsys/bronzeward#1352): the reads a published draft
// needs (its release, then where each machine of that release stands) and the badge line, the steps and "What it did". What
// each says is draft-state.ts's; drafts.tsx composes them and draws the entries and the writes.

import { useEffect, useRef, useState } from "react";
import type { components } from "./api/v1";
import { StateBadge, usePositionRound } from "./cluster-page.tsx";
import { DISCARDED_LINE, draftBadge, groups, holdsImports, NO_RELEASE, READING_WORDS, readingWords, type ReleaseRead, RELEASE_NOT_READ, stateOf, type Standing, standingOf, type Step, type ToAdopt } from "./draft-state.ts";
import { type Listed, Ref, useList, useReads, useSettled } from "./list.tsx";
import { Status, when } from "./states.tsx";
import { ClusterRef, useMachineText } from "./titles.tsx";
import { releaseTitle } from "./titles.ts";
import { CLOSED_DRAFT_LINE } from "./words.ts";

type S = components["schemas"];
type Draft = S["DraftBody"];
const enc = encodeURIComponent;

// The release built from a draft: `GET /releases` has no filter, so the pages are read in turn and the search stops at the
// first page that holds a release naming the draft. A draft whose release is far back reads more pages (a limit, stated in
// docs/design/console-pages.md §5.9). `n` read again starts the search again.
export function useRelease(draft: string, wanted: boolean, n: number): ReleaseRead {
  const read = useSettled();
  // The shell's refresh generation and its count of answers after an offline spell: a read that failed is made again once
  // the connection is back, whichever of the two the shell moves.
  const { again, regained } = useReads();
  const key = `${draft} ${n} ${again} ${regained}`;
  const [got, setGot] = useState<{ key: string; release: ReleaseRead }>();
  useEffect(() => {
    if (!wanted) return;
    let live = true;
    void (async () => {
      for (let cursor: string | undefined; ; ) {
        // `held` false: a read that got no answer is a read that failed, and the page says it was not read.
        const r = await read<{ items: S["ReleaseBody"][]; next?: string }>(cursor === undefined ? "/releases" : `/releases?cursor=${enc(cursor)}`, () => live, () => false);
        if (!live) return;
        if (r?.kind !== "ok") return setGot({ key, release: { kind: "unread" } });
        const hit = r.data.items.find((x) => x.draft === draft);
        if (hit !== undefined) return setGot({ key, release: { kind: "found", release: hit } });
        if (r.data.next === undefined) return setGot({ key, release: { kind: "none" } });
        cursor = r.data.next;
      }
    })();
    return () => void (live = false);
  }, [read, draft, wanted, n, key]);
  return !wanted || got?.key !== key ? { kind: "reading" } : got.release;
}

// The plans the machines' operations name, one read each; undefined until every read answered under this `generation`
// (the page's re-read count and the shell's refresh), null for one that failed. An answer of an earlier generation is not one.
// A longer list reads only the plans it has no answer for under the same `generation`; the answers it has stay.
export function usePlanRound(ids: readonly string[] | undefined, generation: string): Readonly<Record<string, S["PlanBody"] | null>> {
  const read = useSettled();
  const wanted = ids === undefined ? "" : [...new Set(ids)].sort().join(" ");
  const [got, setGot] = useState<{ generation: string; by: Readonly<Record<string, S["PlanBody"] | null>> }>({ generation: "", by: {} });
  // The reads this generation has begun. A longer list begins only the new ones: a read still out is not dropped and begun
  // again for it. A new generation, or the page leaving, ends them all.
  const begun = useRef({ generation: "", ids: new Set<string>() });
  useEffect(() => {
    // A new generation ends the reads of the old one even where it asks for none: the shell discards a read of a view left, so a
    // plan marked begun there must be begun again when the view comes back.
    if (begun.current.generation !== generation) begun.current = { generation, ids: new Set() };
    if (wanted === "") return;
    const mine = begun.current;
    for (const id of wanted.split(" ").filter((x) => !mine.ids.has(x))) {
      mine.ids.add(id);
      void read<S["PlanBody"]>(`/plans/${enc(id)}`, () => begun.current === mine, () => false).then((r) => {
        // A read the shell discarded gives no answer (undefined): it counts as failed, or the plans would never be complete.
        if (begun.current === mine) setGot((was) => ({ generation, by: { ...(was.generation === generation ? was.by : {}), [id]: r?.kind === "ok" ? r.data : null } }));
      });
    }
  }, [read, wanted, generation]);
  useEffect(() => () => void (begun.current = { generation: "", ids: new Set() }), []);
  return got.generation === generation ? got.by : {};
}

// A published draft's facts: its release and where each machine of it stands. `unadopted` are the machines read to record no
// Applied configuration; `adoptionKnown` says every machine was read, so a machine not read is never taken as adopted.
export function usePublishedFacts(d: Draft | undefined, n: number): { release: ReleaseRead; standings: readonly Standing[] | undefined; unadopted: ReadonlySet<string> | undefined; adoptionKnown: boolean } {
  const release = useRelease(d?.id ?? "", d !== undefined && stateOf(d) === "published", n);
  const { again, regained } = useReads();
  const found = release.kind === "found" ? release.release : undefined;
  const { seen, of } = useStandings(found === undefined ? undefined : [found], `${n} ${again} ${regained}`);
  if (found === undefined || seen === undefined) return { release, standings: undefined, unadopted: undefined, adoptionKnown: false };
  // A machine whose position was not read is not taken as adopted either: it keeps Adopt, which reads it again.
  const unadopted = new Set([...seen].filter(([, s]) => s === undefined || s.position.machine.applied === null).map(([id]) => id));
  return { release, standings: of(found), unadopted, adoptionKnown: [...seen.values()].every((s) => s !== undefined) };
}

// Where the machines of `releases` stand: one position read for each distinct machine, and one for each plan an operation
// names. They are read again for each `generation`, and an answer of an earlier one claims nothing (the steps would otherwise
// rest on what was true before). `seen` is undefined until every position answered, `of` until the plans did too.
export function useStandings(releases: readonly S["ReleaseBody"][] | undefined, generation: string) {
  const ids = releases === undefined ? undefined : [...new Set(releases.flatMap((r) => r.machines.map((m) => m.machine)))];
  // The positions as they answer: a release stands on its own machines, so one that stalls holds back no other release.
  const round = usePositionRound(ids, generation, undefined, true);
  const { view } = useReads();
  const planOf = (id: string) => round?.[id]?.position.operation?.plan;
  // The plans are read again with the positions, for a view change as for a new generation (the positions' own stamp).
  const plans = usePlanRound(ids?.flatMap((id) => planOf(id) ?? []), `${generation} ${view}`);
  const seen = ids === undefined || round === undefined || ids.some((id) => !(id in round)) ? undefined : new Map(ids.map((id) => [id, round[id]]));
  return {
    seen,
    // A release stands as soon as its own machines and their plans answered: a longer list never takes that back.
    of: (r: S["ReleaseBody"]): readonly Standing[] | undefined => (round === undefined || r.machines.some((m) => !(m.machine in round) || ((p) => p !== undefined && !(p in plans))(planOf(m.machine))) ? undefined : r.machines.map((m) => standingOf(m.machine, round[m.machine], r.id, plans))),
  };
}

// Every machine, for the open drafts that hold an import: which of them nothing is applied on. Read only where one does.
export const asksAdoption = (d: Pick<Draft, "state" | "entries">) => stateOf(d) === "open" && holdsImports(d);
export const useMachinesRead = (wanted: boolean) => useList<S["MachineBody"]>(wanted ? "/machines" : "", "", true)[0];

// The machines of `d`'s imports that are still to adopt. A list that lacks one of them says nothing about it.
export function adoptionOf(d: Pick<Draft, "entries">, list: ReturnType<typeof useMachinesRead>): ToAdopt {
  if (list.kind === "loading" || list.kind === "discarded") return { kind: "reading" };
  if (list.kind !== "ok") return { kind: "unread" };
  const held = new Map((list.data as Listed<S["MachineBody"]>).items.map((m) => [m.id, m]));
  const imported = d.entries.flatMap((e) => (e.kind === "import-base" && "machine" in e ? [e.machine] : []));
  if (imported.some((id) => !held.has(id))) return { kind: "unread" };
  return { kind: "read", machines: imported.filter((id) => held.get(id)!.applied === null) };
}

// The state, the cluster and, as the state needs it, the discard sentence or the release.
export function DraftLines({ d, release, adoption }: { d: Draft; release: ReleaseRead; adoption: ToAdopt }) {
  const state = stateOf(d);
  return (
    <>
      <p data-testid="draft-state"><StateBadge of={draftBadge(d, adoption)} /> <ClusterRef id={d.cluster} />.</p>
      {state === "discarded" && <p data-testid="discarded-line">{DISCARDED_LINE}</p>}
      {state === "published" && release.kind === "found" && <p>{CLOSED_DRAFT_LINE}</p>}
      {state === "published" && release.kind === "found" && (
        <p data-testid="release-line">Release: <Ref to={`/releases/${enc(release.release.id)}`}>{releaseTitle(release.release, d) ?? `a release published ${when(release.release.publishedAt)}`}</Ref></p>
      )}
    </>
  );
}

// A step of the strip that has a page of its own (ginsys/bronzeward#1542) is a link to it.
export function StepsStrip({ steps, links = {} }: { steps: readonly Step[]; links?: Partial<Record<Step["name"], string>> }) {
  if (steps.length === 0) return null;
  return (
    <ol className="path" aria-label="Steps of this draft" data-testid="draft-steps">
      {steps.map((s, i) => (
        <li key={s.name} {...(s.mark === "current" && { "aria-current": "step" as const })} data-done={s.mark === "done"}>{s.mark === "done" ? "✓" : `${i + 1}.`} {links[s.name] === undefined ? s.name : <Ref to={links[s.name]!}>{s.name}</Ref>}{s.mark === "unread" && " (not read)"}{s.mark === "blocked" && " (waits for a selected release)"}{s.mark === "unneeded" && " (not needed)"}</li>
      ))}
    </ol>
  );
}

// A machine as a link by its name, and "a machine" until the name is read or where its read failed: never its identifier
// (design §6; the whole identifier stays out of the link, as the rest of this page's links).
function MachineName({ id }: { id: string }) {
  const text = useMachineText(id);
  return <Ref to={`/machines/${enc(id)}`}>{text ?? "a machine"}</Ref>;
}

// A machine's reading, and for an adopted one what its release is against what was read from it.
export const standingWords = (s: Standing): string => (s.words === undefined ? READING_WORDS[s.reading] : `${READING_WORDS[s.reading]}. ${s.words}`);

// What publishing did: the machines of the release grouped by where they stand, the list one press away.
export function WhatItDid({ release, standings }: { release: ReleaseRead; standings: readonly Standing[] | undefined }) {
  // Where the release was not read or none names the draft, no machine is read: say so, never that it is reading.
  if (release.kind === "unread") return <Status>{RELEASE_NOT_READ}</Status>;
  if (release.kind === "none") return <Status>{NO_RELEASE}</Status>;
  if (release.kind === "reading") return <Status>Reading its release.</Status>;
  if (standings === undefined) return <Status>Reading where each machine stands.</Status>;
  if (standings.length === 0) return <Status>The release covers no machine.</Status>;
  return (
    <>
      <p data-testid="what-it-did">{standings.length === 1 ? "1 machine" : `${standings.length} machines`}: {groups(standings).map((g) => `${g.machines.length} ${readingWords(g.reading, g.machines.length)}`).join(", ")}.</p>
      <details>
        <summary>The machines</summary>
        <ul>{standings.map((s) => <li key={s.machine}><MachineName id={s.machine} />: {standingWords(s)}</li>)}</ul>
      </details>
    </>
  );
}

// What a person who cannot read an imported configuration is told, from the specification as it stands (persistence and API
// §9.2 `GET /import-base-revisions/{id}/document`, §3.2.1 "The stored copy"). The summary does not say whether the copy came
// from a node or a file, so the sentence is general and no entry claims more.
export const IMPORT_READERS = "Authors read an import taken from a node. An imported file is read only by the author who made it and continued its review. Once a warden hides a copy, only a warden or an admin reads it, and a file only if its author is one too.";

export const UNADOPTED_REASON = "These machines are not adopted yet: nothing is recorded as applied on them.";
export const UNREAD_ADOPTION_REASON = "Whether these machines are adopted was not read, so Adopt stays available; a press reads them again.";
