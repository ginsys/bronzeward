// The draft editor (ginsys/bronzeward#339; #257 B12-B14; journeys §5.4; W4, W11 "Refused" and
// "Conflict"): the Changes list of drafts, Create draft, the draft's page with its entries and the
// fragment entry, Discard draft. Every write goes through write.ts with the draft's last-seen ETag
// as If-Match (client contracts §8.3). A document is typed into a plain textarea (B12) and lives in
// this page's state only: never stored, and guarded while unsaved (§11.4).

import { parseAllDocuments } from "yaml";
import { type ReactNode, useCallback, useEffect, useMemo, useId, useReducer, useRef,useState } from "react";
import type { components } from "./api/v1";
import { AssignmentPane, ProfilePane } from "./composition.tsx";
import { type Adds, type Change, ConfigFields, focusPlace, type Places, type RowsChange, type Secrets } from "./config-fields.tsx";
import { applyAdd, applyEdit, applyNewDocument, applyReference, applyRowChange, entryPath, leafOf } from "./config-edit.ts";
import { NewDocument } from "./config-new-document.tsx";
import { EncodingSelect, KindSelect, VersionInput, versionRefused } from "./declaration.tsx";
import { followMarks, markPath, namesAdded, positionChanges, type Unconfirmed } from "./mark-follow.ts";
import { markLines, withMark } from "./marks.tsx";
import { Unmarked } from "./unmarked.tsx";
import { Form, field, NO_ASSIST, Result, startsNew, Text, unsaved, useSend, useUnsaved, useWrites } from "./forms.tsx";
import { type Parsed, useClusterContract, useParsed } from "./parsed-document.ts";
import { useRecordedPublication } from "./active-publication.ts";
import { ADOPT_WAITS_FOR_PUBLISH, NO_ETAG, PUBLICATION_UNFINISHED, PUBLISH_WAITS_FOR_ADOPT, writeGuard } from "./handover.ts";
import { Handover } from "./handover.tsx";
import { LAYERS } from "./layers.ts";
import { firstSentence, lastSentence, Note, PageHead, Panel } from "./layout.tsx";
import { type Dropped, type Listed, type Load, NoIdentifiers,Ref, Scroll, useItem, useList, usePending, useReads, useSettled } from "./list.tsx";
import type { Cluster } from "./machines.tsx";
import { type EmbeddedPath, pathAt, pathOfOffset, references, type Spot, spotOfLine, spotOfPath, spotOfReference } from "./position.ts";
import type { Problem } from "./request.ts";
import { Action, type Scope, useFocusOn, useServerRevision } from "./shell.tsx";
import { Reach, ReachedMachines } from "./shared.tsx";
import { inCluster, inSection } from "./where.tsx";
import { SharedNames } from "./shared-names.tsx";
import { Conflict, Refused, Status } from "./states.tsx";
import { DraftLink } from "./draft-link.tsx";
import { ClusterLink, ClusterOption, ClusterRef, ReleaseRef, useMachineText } from "./titles.tsx";
import { THINNED_ENTRY, THINNED_MOVED, THINNED_NOT_READ, useThinned } from "./thinned.ts";
import { safeText, safeWord } from "./safe.ts";
import { draftCalled, draftName, draftText, importedConfiguration } from "./titles.ts";
import { adoptedMember, baseMember, contractMember, removalQuery, scopeMember } from "./shared-writes.ts";
import { FollowedNow, followedSentence, isStaleBase, PublishedView, READ_PUBLISHED_AGAIN, readingOf, readsPublished, usePrefill, usePublished } from "./published.tsx";
import { changePath, type DraftPage, draftPath, editLink, publishPath, type Target } from "./draft-paths.ts";
import { type EntryFact, EntryChanges, useEntryChanges } from "./entry-changes.tsx";
import { holds, NextBar, StateBadge } from "./cluster-page.tsx";
import { adoptionOf, asksAdoption, DraftLines, IMPORT_READERS, StepsStrip, UNADOPTED_REASON, UNREAD_ADOPTION_REASON, useMachinesRead, usePublishedFacts, WhatItDid } from "./draft-page.tsx";
import { draftBadge, draftBar, draftSteps, type DraftState, holdsImports, NO_RELEASE, NOTHING_LEFT, RELEASE_NOT_READ, stateOf, type Step, type ToAdopt } from "./draft-state.ts";
import { PublishPanel } from "./publish.tsx";
import { PIN_WAITS_FOR_RUN, StalePins } from "./stale-pins.tsx";
import { BACK_TO_DRAFT, madeForOther, madeForWords, NOT_HELD_SHARED, SHARED_ARE_LIBRARY, SHARED_LEFT_DRAFT, CHANGED_BY_ANOTHER, CREATE_DRAFT_NOTE, EDITOR_CLOSED, DISCARD_SENTENCE, DISCARD_TITLE, DRAFT_HOLDS_TEXT, DRAFT_NOTE,DRAFT_NOTE_OPEN, DRAFT_NOTE_START, DRAFTS_AND_RELEASES, ENTRIES_HELD, ENTRIES_TITLE, ENTRY_ACTION, ENTRY_COLUMNS, MACHINES_COLUMN, MACHINES_NOT_FOR_ADOPTION, MACHINES_NOT_READ, NAME_NOT_SHOWN, NO_EDITOR, revisionWords, SHARED_REMOVE_SENTENCE, SHARED_SAVE_SENTENCE, WHAT_IT_DID, WHO_GETS_A_FRAGMENT, LAYER_SENTENCE, LAYER_USE } from "./words.ts";
import type { Outcome, Write } from "./write.ts";

type S = components["schemas"];
type Draft = S["DraftBody"];
type Release = S["ReleaseBody"];
type Source = S["SourceEntry"];
type Adoption = S["AdoptionEntry"];
export type Changed = Source | Adoption;
type Revision = S["FragmentRevisionBody"];
type Fragment = S["FragmentBody"];
type Declared = S["FragmentDeclarations"]["references"];
type Embedded = S["Embedded"];

export { LAYERS };
export { KINDS } from "./declaration.tsx";
export { NO_ETAG };

// §8.3: the last ETag seen per draft, in this page's memory, valid only under the epoch it was
// seen in (§8.5 item 1).
const etags = new Map<string, { etag: string; epoch: string | undefined }>();
export const keepETag = (draft: string, etag: string, epoch: string | undefined) => void etags.set(draft, { etag, epoch });
export const keptETag = (draft: string, epoch: string | undefined) => {
  const e = etags.get(draft);
  return e !== undefined && e.epoch === epoch ? e.etag : undefined;
};
export const forgetETag = (draft: string) => void etags.delete(draft);

// A write spec's settled hook that keeps a done answer's ETag for its draft, under the epoch the
// write was sent in, the one the server accepted it in. It runs when the write settles, whether
// or not the view that sent it is still shown. An answer that settles after the epoch changed
// keeps nothing: its tag is no longer valid, and a tag read since stays (§8.5 item 1).
export const keepOnDone = (draft: string | ((o: Outcome) => string | undefined), epoch: () => string | undefined) => (o: Outcome, w: Write) => {
  if (o.kind !== "done" || o.etag === undefined || w.epoch === undefined || w.epoch !== epoch()) return;
  const id = typeof draft === "string" ? draft : draft(o);
  if (id !== undefined) keepETag(id, o.etag, w.epoch);
};

// The draft pages shown now, per draft: each one's `written`, which reads that draft again.
const shownPages = new Map<string, Set<() => void>>();
export function watchWrites(draft: string, written: () => void): () => void {
  const pages = shownPages.get(draft) ?? new Set();
  shownPages.set(draft, pages.add(written));
  return () => {
    pages.delete(written);
    if (pages.size === 0 && shownPages.get(draft) === pages) shownPages.delete(draft);
  };
}

// A fragment write's settled hook: a done answer keeps its ETag and reads the draft again, also when
// the operator moved to another entry while it was in flight. Otherwise the entry shows its old
// revision under the new ETag, and a second Save overwrites the first unseen (ginsys/bronzeward#517 H3).
// The page that reads it again is the one shown when the write settles, not the one that sent it:
// the operator may have left and opened the draft again meanwhile (ginsys/bronzeward#534 C1).
export const settledFragment = (draft: string, epoch: () => string | undefined) => {
  const keep = keepOnDone(draft, epoch);
  return (o: Outcome, w: Write) => {
    keep(o, w);
    if (o.kind === "done") for (const written of [...(shownPages.get(draft) ?? [])]) written();
  };
};

// The id of a created draft, when its answer could be read and names one.
export const createdId = (data: unknown): string | undefined => {
  const id = typeof data === "object" && data !== null ? (data as { id?: unknown }).id : undefined;
  return typeof id === "string" ? id : undefined;
};

// A switch to another entry drops the editor's unsaved text: it asks first, as leaving does.
export function mayDrop(): boolean {
  if (unsaved.size === 0) return true;
  return confirm(`${[...unsaved].map((what) => `Unsaved text in ${what}: switching drops it.`).join("\n")}\nSwitch entry?`);
}

// A write's done outcome the first time it is asked for, else undefined: the page acts on each
// done write once, however often it renders after it.
type Done = Extract<Outcome, { kind: "done" }>;
const acted = new WeakSet<Write>();
export function doneOnce(w: Write | undefined): Done | undefined {
  const o = w?.outcome;
  if (w === undefined || o?.kind !== "done" || acted.has(w)) return undefined;
  acted.add(w);
  return o;
}

const enc = encodeURIComponent;
// A source entry: a fragment, profile or assignment the draft proposes, at the cluster's scope or
// the library's. An adoption entry or removal is none; Changed is either.
export const isSource = (e: Draft["entries"][number]): e is Source => e.kind !== "import-base" && e.kind !== "adoption";
export const isAdoption = (e: Draft["entries"][number]): e is Adoption => e.kind === "adoption";
export const isChange = (e: Draft["entries"][number]): e is Changed => e.kind !== "import-base";
// A shared (library) entry has a slot of its own, apart from the cluster's entry of the name: its pane saves and removes
// the shared entry (scope library), and the cluster's pane the cluster's own.
export const isShared = (e: Source) => e.scope !== undefined;
// A draft that holds a library entry moves the shared head when it is published, so its publication is judged on the
// whole installation; any other draft's on its cluster (persistence and API §10.6, "The library").
export const publishScope = (d: Pick<Draft, "entries" | "cluster">): Scope => (d.entries.some((e) => isSource(e) && isShared(e)) ? "installation" : { cluster: d.cluster });
export const SHARED_LIBRARY = "shared library";
const THIS_CLUSTER_WHERE = "this cluster";
// Whether the draft's page reads what its shared entries reach: the draft is open (the route refuses any other draft with
// a conflict) and holds an adoption, an adoption's removal or a shared entry.
export const readsReach = (d: Pick<Draft, "entries" | "state">) => d.state === "open" && d.entries.some((e) => isAdoption(e) || (isSource(e) && isShared(e)));
const nameOf = (e: Source) => e.name ?? e.machine ?? "";
export const keyOf = (e: Changed) => (isAdoption(e) ? `adoption:${e.of}:${e.name}` : `${e.kind}:${nameOf(e)}${isShared(e) ? ":library" : ""}`);
// An entry as the list names it: a fragment's or a profile's own name, and an assignment's machine as a machine is
// named everywhere (the shortened identifier until it is read).
export function useEntryParts(e: Changed): { kind: string; name: string; shared: boolean } {
  const kind = isAdoption(e) ? e.of : e.kind;
  const name = isAdoption(e) ? e.name : nameOf(e);
  const machine = useMachineText(kind === "assignment" && name !== "" ? name : undefined);
  return { kind, name: kind === "assignment" ? machine ?? "a machine" : safeText(name) ?? NAME_NOT_SHOWN, shared: isAdoption(e) || isShared(e) };
}
export function EntryName({ e }: { e: Changed }) {
  const { kind, name, shared } = useEntryParts(e);
  return <>{kind} {name}{shared && ` (${SHARED_LIBRARY})`}</>;
}

// What an entry changes against its base (journeys §5.4's draft show). An adoption entry or removal moves what this
// cluster follows, never the library, and its base is the cluster's adoption counter.
export function change(e: Changed): string {
  if (isAdoption(e)) return `this cluster ${e.revision === null ? "stops following it" : "adopts it"} (base adoption ${e.base ?? "none"})`;
  if (e.revision === null) return "removed";
  if (e.head === null) return "new";
  return "changed";
}

// The entry a fragment pane edits: the selected one, or for Add fragment the entry its Save named,
// once a draft read shows it. The pane then reads that entry's revisions and conflicts
// (ginsys/bronzeward#517 H1).
export function paneEntry(sources: Source[], selected: string | undefined, claimed: string | undefined) {
  // A claimed name is the cluster's own entry. It is compared as a name, never put into a key: a typed name holds any text.
  if ((selected === "fragment:" || selected === "profile:" || selected === "assignment:") && claimed !== undefined) return sources.find((e) => `${e.kind}:` === selected && nameOf(e) === claimed && !isShared(e));
  return sources.find((e) => keyOf(e) === selected);
}

// Whether the draft already holds an entry of this kind and name, a removed one included: a PUT to
// it would replace that entry unread (ginsys/bronzeward#517 H4).
export const inUse = (draft: Pick<Draft, "entries">, name: string, kind: "fragment" | "profile" | "assignment" = "fragment") => draft.entries.some((e) => isSource(e) && !isShared(e) && e.kind === kind && nameOf(e) === name);

// A draft's next step in the list, or for a published one the release it became (design §5.7). The step is words: the
// draft's name in the row is the one link to it.
function DraftNext({ d, adoption, releases }: { d: Draft; adoption: ToAdopt; releases?: Load<Listed<Release>> | Dropped }) {
  switch (stateOf(d)) {
    case "open": {
      if (d.entries.length === 0) return <>Add an entry</>;
      if (holdsImports(d) && adoption.kind === "reading") return <>Reading</>;
      if (holdsImports(d) && adoption.kind === "unread") return <>Review and adopt (adoption not read)</>;
      return <>{holdsImports(d) && adoption.kind === "read" && adoption.machines.length > 0 ? "Review and adopt" : "Publish it"}</>;
    }
    case "discarded": return <>Nothing</>;
    case "other": return <>None named</>;
  }
  if (releases === undefined || releases.kind === "loading") return <>Reading its release</>;
  if (releases.kind !== "ok") return <>{RELEASE_NOT_READ}</>;
  const r = releases.data.items.find((x) => x.draft === d.id);
  return r === undefined ? <>{NO_RELEASE}</> : <>Became <ReleaseRef r={r} /></>;
}

const DRAFT_CHIPS = [["open", "Open"], ["published", "Published"], ["discarded", "Discarded"], ["other", "State not shown"]] as const;

// Every release, read only while the published drafts are on view: each names the one it became.
function WithReleases({ children }: { children: (releases: Load<Listed<Release>> | Dropped) => ReactNode }) {
  const [releases] = useList<Release>("/releases", "", true);
  return <>{children(releases)}</>;
}

// The Drafts and releases page's drafts, every page read, filtered by state and cluster in the browser (#339 scope), the
// open ones first. Its filters are the toolbar row of the panel the page puts it in; Create draft is the page header's (Changes).
export function Drafts() {
  const [list] = useList<Draft>("/drafts", "", true);
  const [cluster, setCluster] = useState("");
  const [state, setState] = useState<DraftState>("open");
  const pending = usePending(list, "drafts");
  const items = list.kind === "ok" ? list.data.items : [];
  const machines = useMachinesRead(items.some(asksAdoption));
  const clusters = [...new Set(items.map((d) => d.cluster))];
  const mine = items.filter((d) => cluster === "" || d.cluster === cluster);
  const shown = mine.filter((d) => stateOf(d) === state);
  const table = (releases?: Load<Listed<Release>> | Dropped) => (
    <Scroll label="Drafts">
      <thead><tr>{["Draft", "Cluster", "State", "Holds", "Next step"].map((h) => <th key={h} scope="col">{h}</th>)}</tr></thead>
      <tbody>
        {shown.map((d) => (
          <tr key={d.id}>
            <th scope="row"><DraftLink d={d} /></th><td><ClusterLink id={d.cluster} /></td><td><StateBadge of={draftBadge(d, adoptionOf(d, machines))} /></td><td>{holds(d)}</td>
            <td><DraftNext d={d} adoption={adoptionOf(d, machines)} {...(releases !== undefined && { releases })} /></td>
          </tr>
        ))}
      </tbody>
    </Scroll>
  );
  return (
    <>
      <div className="toolbar">
        <div className="chips" role="group" aria-label="Drafts by state">
          {DRAFT_CHIPS.map(([key, word]) => {
            const count = mine.filter((d) => stateOf(d) === key).length;
            return key === "other" && count === 0 && state !== key ? null : <button key={key} type="button" className="outline chip" aria-pressed={state === key} onClick={() => setState(key)}>{word} ({count})</button>;
          })}
        </div>
        <label>Cluster:{" "}
          <select value={cluster} onChange={(e) => setCluster(e.target.value)}>
            <option value="">all</option>
            {clusters.map((c, i) => <ClusterOption key={c} id={c} n={i + 1} />)}
          </select>
        </label>
      </div>
      {pending ?? (shown.length === 0 ? <Status>No {state === "other" ? "such" : state} draft{cluster === "" ? "" : " in this cluster"}.</Status>
        : state === "published" ? <WithReleases>{table}</WithReleases> : table())}
    </>
  );
}

// What a created draft's answer says: the draft by name (with its short identifier beside "Untitled draft", as this line shows no other) and its cluster.
export function CreatedDraft({ data }: { data: unknown }) {
  const id = createdId(data);
  if (id === undefined) return <>Draft created, but the answer names no draft. Read <Ref to="/changes">the {DRAFTS_AND_RELEASES} page</Ref>.</>;
  const d = data as Draft;
  return <>Draft <Ref to={`/drafts/${id}`}>{draftName(d)}</Ref> created (<ClusterRef id={d.cluster} />).</>;
}

export function CreateDraft({ query = "" }: { query?: string }) {
  // The cluster a cluster page's [Create draft] names, chosen once the clusters are read.
  const asked = new URLSearchParams(query).get("cluster") ?? "";
  const [w, send] = useSend();
  const writes = useWrites();
  const [clusters] = useList<Cluster>("/clusters", "", true);
  const settled = keepOnDone((o) => createdId(o.kind === "done" ? o.data : null), () => writes?.client?.currentEpoch);
  const submit = (d: FormData) => send({ method: "POST", path: "/drafts", resource: "/changes", body: { cluster: field(d, "cluster"), title: field(d, "title") }, settled });
  const options = clusters.kind === "ok" ? clusters.data.items : [];
  // The operator's choice, which the submit's role is judged on; until one is made, the cluster the page was asked for.
  const [picked, choose] = useState<string>();
  const chosen = picked ?? (options.some((c) => c.id === asked) ? asked : "");
  return (
    <>
      <PageHead heading="Create draft" where={inSection("/changes")} />
      <Note line={firstSentence(CREATE_DRAFT_NOTE)} parts={[CREATE_DRAFT_NOTE]} />
      <Panel title="Create draft">
        <Form label="Create draft" scope={{ cluster: chosen }} onSubmit={submit} w={w} done={(data) => <CreatedDraft data={data} />}>
          <p>
            <label>Cluster:{" "}
              <select name="cluster" required value={chosen} onChange={(e) => choose(e.target.value)}>
                <option value="" disabled>{clusters.kind === "ok" ? "choose" : "clusters not read"}</option>
                {options.map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
              </select>
            </label>
          </p>
          <Text label="Title:" name="title" />
        </Form>
      </Panel>
    </>
  );
}

// The draft's pages (W4; ginsys/bronzeward#1542): the draft with its entries, each entry's editor, and the Change and Publish steps
// of its strip, each at an address of its own (draft-paths.ts). A page mounts for one address, so it holds nothing of another's
// editor, reads or writes. Its first read's ETag is kept; a later read only shows, so a write after another author's change is
// refused (412) instead of overwriting it unseen (§8.3). A write's own answer keeps its ETag.
const DRAFT_PAGE: DraftPage = { is: "draft" };

// What every page of one draft holds: the read, and what a write or a refused write does to it.
interface Frame {
  id: string;
  d: Draft | undefined;
  item: Load<Draft>;
  pending: ReactNode;
  n: number;
  epoch: string | undefined;
  // Set from the press of a write until the page reads the draft again: no pane sends while the entries shown are older than the ETag.
  unshown: boolean;
  // The draft as the last read answered it: nothing of an earlier read while this one runs, or after it failed.
  fresh: Draft | undefined;
  // The count of the draft's reads begun so far (a return to an earlier address is a read of its own): what a read of something beside
  // the draft is tied to, so that an answer of an earlier visit never counts for this one.
  readKey: number;
  written: () => void;
  seeChange: () => void;
  reread: () => void;
}

export function DraftItem({ id, page = DRAFT_PAGE }: { id: string; page?: DraftPage }) {
  const writes = useWrites();
  const epoch = writes?.client?.currentEpoch;
  const [n, reread] = useState(0);
  // The read number (below) is the one the read began under: useItem tells this callback as of that render, so it is carried
  // with the answer and is never taken from whichever render happens to see the answer.
  const item = useItem<Draft>(`/drafts/${enc(id)}`, undefined, n, (ok) => {
    if (ok) setAnsweredAt(readKey);
  });
  // Whether the next read's ETag is kept: the first, and one the operator asked for to see a change.
  const keep = useRef(true);
  // The Publish step opened after another page read the draft holds that read's ETag, not its own: what was reviewed there is what a
  // Publish may send, so a change since is refused (412, then "Show their change") instead of published unseen. A step opened first,
  // and a read the operator asked for, keep their own.
  const reviewed = useRef(page.is === "publish" && keptETag(id, epoch) !== undefined);
  useEffect(() => {
    if (item.kind !== "ok" || !keep.current) return;
    keep.current = false;
    if (reviewed.current) {
      reviewed.current = false;
      return;
    }
    if (item.etag !== undefined && item.data.state === "open") keepETag(id, item.etag, epoch);
  }, [item, id, epoch]);
  const pending = usePending(item, "the draft");
  const last = useRef<{ id: string; data: Draft }>(undefined);
  last.current = lastGood(last.current, id, item);
  const d = last.current?.data;
  // A write's answer keeps its ETag as it settles (keepOnDone); the page then reads the draft again.
  // Until that read shows, the entries shown are older than the ETag, so no pane sends (finding of
  // the ginsys/bronzeward#517 review: a pane opened again during that read showed the old text).
  // A newer read discards an older one (useItem), so the next one with data is the one after it.
  const [unshown, setUnshown] = useState(false);
  const written = useCallback(() => {
    setUnshown(true);
    reread((x) => x + 1);
  }, []);
  // The read that gave the data now held: a read begun since (a write's, "Show their change", the shell's refresh) has not
  // answered while the key differs, and one that failed leaves it so. What is derived from the data waits for it.
  const { again, view } = useReads();
  // A read is begun whenever that tuple changes, and a tuple met again is a read of its own: the number counts them, so a
  // way back to an earlier address cannot make older data look current.
  const tuple = `${n}|${again}|${view}`;
  const begun = useRef({ tuple, count: 0 });
  if (begun.current.tuple !== tuple) begun.current = { tuple, count: begun.current.count + 1 };
  const readKey = begun.current.count;
  const [answeredAt, setAnsweredAt] = useState<number>();
  useEffect(() => {
    if (item.kind === "ok") setUnshown(false);
  }, [item]);
  useEffect(() => watchWrites(id, written), [id, written]);
  const seeChange = () => {
    keep.current = true;
    reread((x) => x + 1);
  };
  const frame: Frame = {
    id, d, item, pending, n, epoch, unshown, written, seeChange, readKey,
    reread: () => reread((x) => x + 1),
    fresh: item.kind === "ok" && !unshown && answeredAt === readKey ? item.data : undefined,
  };
  return (
    <NoIdentifiers value>
      {page.is === "entry" ? <EntryView f={frame} target={page.target} /> : page.is === "change" ? <ChangeView f={frame} /> : page.is === "publish" ? <PublishView f={frame} /> : <DraftView f={frame} />}
    </NoIdentifiers>
  );
}

// The machines this draft holds an import of: the handover button takes them under management.
const handedOverOf = (d: Draft | undefined): string[] => d?.entries.flatMap((e) => (isChange(e) ? [] : [e.machine])) ?? [];
// The machines of a published draft whose adoption is still to be done.
const stillHeldOf = (d: Draft | undefined, unadopted: ReadonlySet<string> | undefined): string[] => (d !== undefined && stateOf(d) === "published" && unadopted !== undefined ? handedOverOf(d).filter((m) => unadopted.has(m)) : []);

type Facts = ReturnType<typeof usePublishedFacts>;

// The read's own notices: that it is still going or failed, and, when the page keeps the data read before (no answer), the press that
// reads it again, which keeps the editor and lets Save and Remove send again.
function Notices({ f }: { f: Frame }) {
  return (
    <>
      {f.pending}
      {f.unshown && f.item.kind !== "loading" && <p><button type="button" onClick={f.reread}>{READ_DRAFT_AGAIN}</button></p>}
    </>
  );
}

// The machines of `d`'s imports that are still to adopt, from one read of the machines.
function useAdoption(d: Draft | undefined): ToAdopt {
  const list = useMachinesRead(d !== undefined && asksAdoption(d));
  return d === undefined ? { kind: "reading" } : adoptionOf(d, list);
}

// The title of every page of the draft, the way back to the draft page where this is not it, and the steps of its strip: the ones
// that have a page of their own are links to it.
function Head({ f, facts, adoption, back = true }: { f: Frame; facts: Facts; adoption: ToAdopt; back?: boolean }) {
  const { d } = f;
  const state = d === undefined ? undefined : stateOf(d);
  const links: Partial<Record<Step["name"], string>> = state === "open" ? { Change: changePath(f.id), Publish: publishPath(f.id) } : stillHeldOf(d, facts.unadopted).length > 0 ? { Publish: publishPath(f.id) } : {};
  return (
    <>
      <PageHead heading={d === undefined ? "Draft" : `Draft: ${draftName(d)}`} where={d === undefined ? inSection("/changes") : inCluster(d.cluster, "/changes")}>
        {back && <p><Ref to={draftPath(f.id)}>{BACK_TO_DRAFT}</Ref></p>}
        {d !== undefined && <DraftLines d={d} release={facts.release} adoption={adoption} />}
      </PageHead>
      {d !== undefined && state !== undefined && <StepsStrip steps={draftSteps(state, facts.release, facts.standings)} links={links} />}
    </>
  );
}

// The Machines cell of an open draft's entry (ginsys/bronzeward#1542): the machines of the draft's cluster the entry reaches, from the
// one read of what the draft reaches. An assignment and an import name their own machine; an adoption has no row in that read. An entry
// the read does not list, and every entry while the read failed or is pending, says "not read": never an empty cell, never "none".
function machinesCell(e: Changed, reach: Load<S["ImpactBody"]>): ReactNode {
  if (isAdoption(e)) return MACHINES_NOT_FOR_ADOPTION;
  if (e.kind === "assignment") return <MachineText id={nameOf(e)} />;
  const it = reach.kind === "ok" ? reach.data.items.find((i) => i.kind === e.kind && i.name === nameOf(e) && (i.scope === "library") === isShared(e)) : undefined;
  return it === undefined ? MACHINES_NOT_READ : <ReachedMachines ids={it.machines.map((m) => m.machine)} />;
}
const MachineText = ({ id }: { id: string }) => <>{useMachineText(id) ?? "a machine"}</>;

// An open draft's entries read what the draft reaches once; a closed draft's, which reach nothing now, read nothing.
// The read keeps what it showed while a newer one runs, and after one that failed, so the answer counts only for the generation it
// answered under: the entries shown are the ones that generation read, and a reach from an older read would sit beside them.
function ReachingTable({ f, d, changed }: { f: Frame; d: Draft; changed: ReadonlyMap<string, EntryFact> }) {
  const [answeredAt, setAnsweredAt] = useState<number | undefined>(undefined);
  // Tied to the draft's own read count, which the impact's read begins under: a refresh, a write's re-read and a return to an earlier
  // address each count once, so no answer of an earlier visit qualifies again.
  const item = useItem<S["ImpactBody"]>(`/drafts/${enc(d.id)}/impact`, undefined, f.n, (ok) => setAnsweredAt(ok ? f.readKey : undefined));
  // The impact is of the draft as the current read gave it: while that read has not answered (or failed), the entries shown are an older
  // read's, and a newer impact beside them would name machines for entries that are not the ones it was read for.
  const reach: Load<S["ImpactBody"]> = answeredAt === f.readKey && f.fresh !== undefined ? item : { kind: "loading" };
  return <EntriesTable d={d} changed={changed} reach={reach} open />;
}

function EntriesTable({ d, changed, reach, open }: { d: Draft; changed: ReadonlyMap<string, EntryFact>; reach: Load<S["ImpactBody"]> | undefined; open: boolean }) {
  const columns = reach === undefined ? ENTRY_COLUMNS : [...ENTRY_COLUMNS.slice(0, 3), MACHINES_COLUMN, ENTRY_COLUMNS[3]];
  return (
    <Scroll label="Entries table" testid="entries">
      <thead>
        <tr>
          {columns.map((c) => <th key={c} scope="col">{c}</th>)}
          <th scope="col" className="action"><span className="sr-only">{ENTRY_ACTION}</span></th>
        </tr>
      </thead>
      <tbody>
        {d.entries.map((e) => isChange(e)
          ? <EntryRow key={keyOf(e)} draft={d.id} e={e} moved={changed.get(keyOf(e))?.since === "moved"} editable={open} machines={reach === undefined ? undefined : machinesCell(e, reach)} />
          : <ImportRow key={`import-base:${e.machine}`} machine={e.machine} revision={e.revision} open={open} machines={reach === undefined ? undefined : <MachineText id={e.machine} />} />)}
      </tbody>
    </Scroll>
  );
}

// The draft page (docs/design/console-pages.md §2.2, §5.9), which is also the Tab order: the title with its state, the draft's steps,
// the next step, a published draft's "What it did", then the Entries, each with one Open, and its Add actions in the panel's band; the
// note last. An entry's editor and the panels of the Change and Publish steps are pages of their own.
function DraftView({ f }: { f: Frame }) {
  const { d, id } = f;
  const { go } = useReads();
  const facts = usePublishedFacts(d, f.n);
  const { release, standings } = facts;
  // What each entry changes, and whether another publication overtook it (console design §5.9).
  const changed = useEntryChanges(f.fresh);
  const state = d === undefined ? undefined : stateOf(d);
  const open = state === "open";
  const adoption = useAdoption(d);
  const imports = d !== undefined && holdsImports(d);
  // An open draft's imports that are, or for all that is known are, still to adopt.
  const adopts = imports && (adoption.kind === "unread" || (adoption.kind === "read" && adoption.machines.length > 0));
  const add = (kind: Target["kind"]) => () => go(editLink(id, { kind, name: "", shared: false }));
  // Entries the page lists: an open draft's are opened on their own page, a closed draft's are only read.
  const table = d !== undefined && (
    <>
      {open ? <ReachingTable f={f} d={d} changed={changed} /> : <EntriesTable d={d} changed={changed} reach={undefined} open={false} />}
      {imports && <p className="muted" data-testid="import-readers">{IMPORT_READERS}</p>}
    </>
  );
  const stillHeld = stillHeldOf(d, facts.unadopted);
  return (
    <>
      <Head f={f} facts={facts} adoption={adoption} back={false} />
      {d !== undefined && <NextBar bar={draftBar(d, release, standings, adoption)} cluster={d.cluster} />}
      <Notices f={f} />
      {d !== undefined && (
        <>
          {state === "published" && <Panel title={WHAT_IT_DID}><WhatItDid release={release} standings={standings} /></Panel>}
          <Panel
            title={open || state === "other" ? ENTRIES_TITLE : ENTRIES_HELD}
            actions={open ? (
              <>
                <Action label="Add fragment" variant="secondary" needs={["author"]} scope={{ cluster: d.cluster }} onClick={add("fragment")} />
                <Action label="Add profile" variant="secondary" needs={["author"]} scope={{ cluster: d.cluster }} onClick={add("profile")} />
                <Action label="Add assignment" variant="secondary" needs={["author"]} scope={{ cluster: d.cluster }} onClick={add("assignment")} />
              </>
            ) : undefined}
          >
            {open || state === "other" ? table : <details><summary>{d.entries.length === 1 ? "1 entry" : `${d.entries.length} entries`}</summary>{table}</details>}
          </Panel>
          <Note
            line={open ? `${firstSentence(DRAFT_NOTE)} ${lastSentence(DRAFT_NOTE_OPEN)}` : firstSentence(DRAFT_NOTE)}
            parts={[DRAFT_NOTE, open && DRAFT_NOTE_OPEN, ((open && adopts) || stillHeld.length > 0) && DRAFT_NOTE_START]}
          />
        </>
      )}
    </>
  );
}

// One entry's editor, on a page of its own: the pane for the kind the address names, opened on the name it names (a blank one with
// none). The address opens it only on the page's first read, and only on an open draft; an editor already open stays mounted when a
// refresh reports the draft closed, so the text typed in it and its leave warning do not vanish with the draft's state. Back to the
// draft asks first while the editor holds unsaved text, as the path differs (forms.tsx `leaving`).
function EntryView({ f, target }: { f: Frame; target: Target }) {
  const { d } = f;
  const [initial] = useState<Initial | undefined>(() => (target.name === "" ? undefined : { name: target.name, shared: target.shared }));
  // The name Add fragment's last Save sent: the pane edits that entry once the draft holds it (H1).
  const [claimed, claim] = useState<string | undefined>();
  // Undecided until the first read of the draft says whether it is open: neither the editor nor the closed-draft warning shows before.
  const [opened, setOpened] = useState<boolean | undefined>(undefined);
  // Whether that read held no shared entry the address names. A draft makes no new one, so there is then nothing to edit.
  const [notHeld, setNotHeld] = useState(false);
  const applied = useRef(false);
  const selected = `${target.kind}:`;
  // The pane finds its entry by kind, name and scope, each a field of its own: an address holds any text as a name.
  const named = (sources: Source[]) => sources.find((e) => `${e.kind}:` === selected && (e.name ?? e.machine) === initial?.name && isShared(e) === initial?.shared);
  useEffect(() => {
    if (applied.current || d === undefined) return;
    applied.current = true;
    setOpened(d.state === "open");
    setNotHeld(initial?.shared === true && named(d.entries.filter(isSource)) === undefined);
  }, [d]);
  const sources = d?.entries.filter(isSource) ?? [];
  const entry = initial === undefined ? paneEntry(sources, selected, claimed) : named(sources);
  // A later read that holds the entry opens its editor, which then stays as any open one does.
  useEffect(() => {
    if (notHeld && entry !== undefined) setNotHeld(false);
  }, [notHeld, entry]);
  const noun = target.kind === "profile" ? "profile" : "fragment";
  const Pane = target.kind === "fragment" ? FragmentPane : target.kind === "profile" ? ProfilePane : AssignmentPane;
  return (
    <>
      <PageHead heading={d === undefined ? "Draft" : `Draft: ${draftName(d)}`} where={d === undefined ? inSection("/changes") : inCluster(d.cluster, "/changes")}>
        <p><Ref to={draftPath(f.id)}>{BACK_TO_DRAFT}</Ref></p>
      </PageHead>
      <Notices f={f} />
      {d !== undefined && opened === false && <Status testid="editor-closed">{EDITOR_CLOSED}</Status>}
      {d !== undefined && opened === true && (notHeld
        ? <p role="status">{NOT_HELD_SHARED(noun, safeText(initial!.name) ?? NAME_NOT_SHOWN)} {SHARED_ARE_LIBRARY(noun)} <Ref to="/sources">Library</Ref>.</p>
        : <Pane draft={d} entry={entry} seeChange={f.seeChange} claim={claim} shown={!f.unshown} initial={initial} />)}
    </>
  );
}

// The Change step: what the draft changes, what its shared entries reach, and the shared names it can stage.
function ChangeView({ f }: { f: Frame }) {
  const { d } = f;
  const facts = usePublishedFacts(d, f.n);
  const adoption = useAdoption(d);
  const changed = useEntryChanges(f.fresh);
  return (
    <>
      <Head f={f} facts={facts} adoption={adoption} />
      <Notices f={f} />
      {d !== undefined && (
        <>
          <EntryChanges d={d} facts={changed} />
          {readsReach(d) && <Reach draft={d.id} n={f.n} />}
          {stateOf(d) === "open" && <SharedNames draft={d} seeChange={f.seeChange} />}
        </>
      )}
    </>
  );
}

// The Publish step: Adopt these machines, the pins, Publish this draft and, last, Discard this draft. They stay on one page because
// they write under one ETag of the draft: the flow that is running holds the other, and the one guard they share needs one mount.
function PublishView({ f }: { f: Frame }) {
  const { d, id, n, epoch, unshown, written } = f;
  // This page shows none of the entries, so another author's change is never read in place: Show their change opens the draft's own
  // page, which reads the draft, keeps that read's ETag and lists every entry (an imported configuration too, which the Change step
  // leaves out), before anything is published under it.
  const { go } = useReads();
  const seeChange = useCallback(() => go(draftPath(id)), [go, id]);
  const facts = usePublishedFacts(d, n);
  const { unadopted, adoptionKnown } = facts;
  const state = d === undefined ? undefined : stateOf(d);
  const open = state === "open";
  const imports = d !== undefined && holdsImports(d);
  const handedOver = handedOverOf(d);
  // The publish panel stays from the press on: a re-read that reports the draft published must not unmount it while it watches.
  const [here, setHere] = useState(false);
  const pressed = useCallback(() => setHere(true), []);
  // A published draft's machines that record nothing applied keep Adopt, with the reason. A press that started keeps the
  // panel and its lines to the end, also once publishing turned the draft published and the machines read adopted. The
  // button is off only where every machine was read and none is unadopted: a machine not read is not adopted, and a press
  // reads it and acts again. The press adopts the machines it was made for, and so does a press again.
  const [pressedFor, setPressedFor] = useState<readonly string[]>();
  const adopting = pressedFor !== undefined;
  const adoption = useAdoption(d);
  // Adopt and Publish write under one ETag of this draft: the one that is running holds the other, and each tells the page when it runs.
  // Both panels take one guard at press time, before any await, so a press of Adopt and one of Publish in one frame start one flow; the panel
  // lets go once every write its flow started is settled or dismissed, and the state beside it says why the other is off.
  const [adoptRunning, setAdoptRunning] = useState(false);
  const [publishRunning, setPublishRunning] = useState(false);
  const [guard] = useState(() => writeGuard(setAdoptRunning, setPublishRunning));
  // A publication of this draft the server holds, also one this page did not send: the page opened again reads it, so both buttons
  // stay off, with one sentence, until the server says it has ended (ginsys/bronzeward#1402); the draft is then read again.
  // Neither panel is offered before the list has answered once, and a list that cannot be read offers both.
  // One rule holds both flows, whoever started the publication (this mount or an earlier one, Publish or Adopt): while any publication
  // write of this draft is still an open write of the shared writes (a step opened again is a new mount with a new guard, and the
  // server does not list the publication until it accepts it), and after it, while the server's list has not been read again.
  const writes = useWrites();
  const inFlight = writes?.open.some((w) => w.spec.method === "POST" && w.spec.path === `/drafts/${enc(id)}/publications`) ?? false;
  // The write leaves the open writes the moment it is accepted, and the list read while it was in flight did not show it: each end counts
  // once, the list is read again, and the page holds until that read has answered, so the hold passes from the write to the record.
  const ends = useRef({ was: false, count: 0 });
  if (ends.current.was && !inFlight) ends.current.count++;
  ends.current.was = inFlight;
  const listed = useRecordedPublication(id, n, written, ends.current.count);
  const held = listed.held || inFlight;
  const stillHeld = stillHeldOf(d, unadopted);
  // "Nothing is left" is said only of what was read: a published draft's release still being read, or not read, claims nothing (the
  // page's own line says which), and so do positions still being read.
  const nothingLeft = state !== "published" || (facts.release.kind === "found" && unadopted !== undefined);
  // An open draft adopts what nothing is applied on; where the machines were not read, every import, and the press reads them.
  const unadoptedImports = !imports ? [] : adoption.kind === "read" ? [...adoption.machines] : adoption.kind === "unread" ? handedOver : [];
  const adopt = pressedFor ?? (open ? unadoptedImports : stillHeld);
  // An open draft with imports draws neither panel until the machines are read.
  const known = !open || !imports || adopting || adoption.kind !== "reading";
  return (
    <>
      <Head f={f} facts={facts} adoption={adoption} />
      <Notices f={f} />
      {d !== undefined && (
        <>
          {!open && !adopting && stillHeld.length > 0 && <p data-testid="unadopted-reason">{adoptionKnown ? UNADOPTED_REASON : UNREAD_ADOPTION_REASON}</p>}
          {open && !adopting && imports && adoption.kind === "unread" && <p data-testid="unadopted-reason">{UNREAD_ADOPTION_REASON}</p>}
          {adopt.length > 0 && listed.answered && <Handover key={d.id} draft={d.id} cluster={d.cluster} publishScope={open ? publishScope(d) : { cluster: d.cluster }} machines={adopt} primary={open} eligible={(open || state === "published") && (open || !adoptionKnown || stillHeld.length > 0)} waiting={publishRunning ? ADOPT_WAITS_FOR_PUBLISH : held ? PUBLICATION_UNFINISHED : undefined} take={guard.takeAdopt} running={guard.runAdopt} started={() => setPressedFor(adopt)} etag={() => keptETag(d.id, epoch)} seeChange={() => showTheirChange(seeChange)} written={written} />}
          {open && <StalePins draft={d} n={n} seeChange={seeChange} waiting={unshown ? NOT_SENT_UNSHOWN : adoptRunning || publishRunning || !listed.answered || held ? PIN_WAITS_FOR_RUN : undefined} />}
          {(open || here) && listed.answered && (known || here) && <PublishPanel draft={d} primary={adopt.length === 0} shown={!unshown} waiting={adoptRunning ? PUBLISH_WAITS_FOR_ADOPT : held ? PUBLICATION_UNFINISHED : undefined} take={guard.takePublish} running={guard.runPublish} seeChange={seeChange} started={pressed} published={written} />}
          {open && <DiscardDraft draft={d} written={written} seeChange={seeChange} />}
          {/* A published draft draws its own next step here, so the sentence and the marked step agree. */}
          {!open && !adopting && !here && stillHeld.length === 0 && (!nothingLeft ? <WhatItDid release={facts.release} standings={facts.standings} />
            : state === "published" ? <NextBar bar={draftBar(d, facts.release, facts.standings)} cluster={d.cluster} /> : <Status>{NOTHING_LEFT}</Status>)}
        </>
      )}
    </>
  );
}

// One row of Entries (the layout design §2.5): the name, its kind, where it lives, what it changes, and one action. An adoption
// has no editor, so its row says so. The button's name carries the entry, so a list of buttons is readable by name, and the
// shared entry of a name is told from the cluster's own. Open is a link to the entry's own page (ginsys/bronzeward#1542).
function EntryRow({ draft, e, moved, editable, machines }: { draft: string; e: Changed; moved: boolean; editable: boolean; machines: ReactNode }) {
  const { kind, name, shared } = useEntryParts(e);
  return (
    <tr>
      <th scope="row">{name}</th>
      <td>{kind}</td>
      <td>{shared ? SHARED_LIBRARY : THIS_CLUSTER_WHERE}</td>
      {machines !== undefined && <td>{machines}</td>}
      <td>{change(e)}{moved && <>; <strong>{CHANGED_BY_ANOTHER}</strong></>}</td>
      <td className="action">
        {isAdoption(e)
          ? <span className="muted">{NO_EDITOR}</span>
          : !editable ? null : <Ref to={editLink(draft, { kind: e.kind, name: nameOf(e), shared })} button="outline" label={`Open ${kind} ${name}${shared ? ` (${SHARED_LIBRARY})` : ""}`}>Open</Ref>}
      </td>
    </tr>
  );
}

// The row of a machine's imported configuration: one Open, a link to the page that shows its text on request. The draft page
// mounts no protected document of its own, so it reads no text and shows no notice for it.
function ImportRow({ machine, revision, open, machines }: { machine: string; revision: string; open: boolean; machines: ReactNode }) {
  const named = importedConfiguration(useMachineText(machine));
  // Only an open draft is still to be published: a closed one's entry is history, and its parent is rightly not the applied base any more.
  const read = useThinned(machine, revision);
  const thinned = !open && read === "moved" ? "current" : read;
  return (
    <tr>
      <th scope="row">{named}</th>
      <td>import</td>
      <td>{THIS_CLUSTER_WHERE}</td>
      {machines !== undefined && <td>{machines}</td>}
      <td>
        {thinned === "plain" || thinned === undefined ? "nothing" : thinned === "unread" ? THINNED_NOT_READ : THINNED_ENTRY}
        {thinned === "moved" && <p><strong data-testid="thinned-moved">{THINNED_MOVED}</strong></p>}
      </td>
      <td className="action"><Ref to={`/import-base-revisions/${enc(revision)}`} button="outline" label={`Open ${named.charAt(0).toLowerCase()}${named.slice(1)}`}>Open</Ref></td>
    </tr>
  );
}

// A Discard's 412: the draft changed since the page read it. Show their change reads it again and
// keeps that read's ETag, so a Discard after it applies to the draft as shown (ginsys/bronzeward#517 H15).
export const NOT_DISCARDED = "Not discarded: someone changed this draft since this page read it.";
// The new ETag would also let the fragment editor's Save overwrite their change unseen, so an editor
// with unsaved text is saved or left first.
export const EDITOR_FIRST = "Not read: the fragment editor holds unsaved text. Save it or switch entries first.";
// Show their change from a refused write: reads the draft again and keeps that read's ETag, unless the editor
// holds unsaved text, which it names instead. The one callback of the discard's 412 and the handover's.
export const showTheirChange = (seeChange: () => void): string | undefined => (unsaved.size > 0 ? EDITOR_FIRST : (seeChange(), undefined));
export const DiscardRefused = ({ onShow }: { onShow: () => void }) => (
  <Status testid="write-result" role="alert" actions={<button type="button" onClick={onShow}>Show their change</button>}>{NOT_DISCARDED}</Status>
);

export function DiscardDraft({ draft, written, seeChange }: { draft: Draft; written: () => void; seeChange: () => void }) {
  const [w, send] = useSend();
  const writes = useWrites();
  const [note, setNote] = useState<string | undefined>();
  const o = w?.outcome;
  useEffect(() => {
    if (doneOnce(w) !== undefined) written();
  }, [o, w, written]);
  // A discarded draft takes no write: its ETag is forgotten as the discard settles.
  const settled = (s: Outcome) => void (s.kind === "done" && forgetETag(draft.id));
  const discard = () => {
    const ifMatch = keptETag(draft.id, writes?.client?.currentEpoch);
    setNote(ifMatch === undefined ? NO_ETAG : undefined);
    if (ifMatch !== undefined) send({ method: "POST", path: `/drafts/${enc(draft.id)}/discard`, body: {}, ifMatch, resource: `/drafts/${draft.id}`, settled });
  };
  // The last panel of the page, alone: one sentence above one outlined red button, never next to the primary (layout design §2.3).
  return (
    <Panel title={DISCARD_TITLE}>
      <p data-testid="discard-sentence">{DISCARD_SENTENCE}</p>
      <p><Action label="Discard draft" variant="destructive" needs={["author"]} scope={{ cluster: draft.cluster }} onClick={discard} busy={w !== undefined && w.outcome === undefined} /></p>
      {note !== undefined && <Status>{note}</Status>}
      <WriteResult w={w} conflict={<DiscardRefused onShow={() => setNote(showTheirChange(seeChange))} />} done={() => `Draft ${draftCalled(draft)} discarded.`} />
    </Panel>
  );
}

// What the editor holds: the text, the layer, the marks and the declarations. `unconfirmed` are marks a form edit took out of the
// marks because they no longer name the row they were set on (mark-follow.ts); Save is refused while any is held, and they are
// not part of what is saved (`same` leaves them out), so a text the editor replaces drops them with the marks.
export interface Held {
  layer: string;
  document: string;
  marks: string;
  declared: Declared;
  embedded: Embedded[];
  unconfirmed?: readonly Unconfirmed[];
}
export const EMPTY: Held = { layer: "role", document: "", marks: "", declared: {}, embedded: [] };
const fromRevision = (r: Revision): Held => ({ layer: r.layer, document: r.document, marks: "", declared: { ...r.declarations.references }, embedded: [...r.declarations.embedded] });
const same = (a: Held, b: Held) => a.layer === b.layer && a.document === b.document && a.marks === b.marks && JSON.stringify(a.declared) === JSON.stringify(b.declared) && JSON.stringify(a.embedded) === JSON.stringify(b.embedded);

// Whether the editor holds text not saved: its own, or the operator's text a conflict keeps aside.
export const holdsUnsaved = (held: Held, saved: Held, mine: Held | undefined) => !same(held, saved) || (mine !== undefined && !same(mine, saved));

// The fragment editor's text and a 412's conflict (W11 "Conflict", B14), changed only by `editor`.
// `held` is the editor's text, `saved` the entry's text as last read or saved. A conflict is
// "refused" after the 412, "asked" once Show their change read the draft again, and "theirs" once
// their text shows. Until theirs shows, `mine` is the editor's text, so nothing typed is lost; then
// it keeps the operator's text aside. `revision`: the draft revision refused at, once shown the
// draft's revision as read. `sent`: the last Save's or Remove's text, and whether their text showed
// then; that text is held only while its write is (§11.2 item 6, ginsys/bronzeward#1247), and then
// only its `marks` and whether the document `changed` since stay, for Go to field. `writes`: the
// done writes so far. Each event that answers an async request says when it
// started, so an answer older than the operator's action changes nothing. `version` counts the
// events that changed the editor's text or the conflict: Revert to base applies only at its click's.
// `awaits`: while asked, a draft read named a new revision of this entry, and only its revision read
// shows their text (ginsys/bronzeward#517 L1); once theirs, Show their change was clicked again and
// its draft read has not answered, so Copy waits; a new revision that read names then waits on
// `reading`. `sent.removes`: the write was a Remove, which saves
// the removal, not the text (H8). `reading`: the entry's newest revision is not read yet, its read
// pending or failed, whatever the conflict's phase was when it started, so Show their change waits
// for it too; only a read with text clears it. `again`: while asked, Show their change was clicked
// again and its draft read has not answered, so a revision read that answers first shows their text
// with Copy waiting (ginsys/bronzeward#534 N1).
// `own`: the revision the pane's last done Save created. The server stores its own form of the
// text sent, so the read of that revision is known by its id, not by its text.
// Without a 412, a conflict opens when a read shows another author's text or removal while the
// editor holds unsaved text, or once a Discard's Show their change adopted that read's ETag
// (ginsys/bronzeward#534 C1-C3): the typed text is kept aside, never saved over theirs unseen.
// Once their text shows, another author's later text or removal shows the same way, text typed
// since then kept aside in place of the older one (ginsys/bronzeward#551). `typed`: text was typed
// since their text showed. A done Remove also leaves the editor unlike `saved`, so the editor's
// text alone does not tell (local review).
// `sent.open`: the write may still commit, its answer not come yet. A read meanwhile may show that
// write's own change, so it opens no such conflict; another author's change refuses the write with
// a 412 instead (local review round 3). `sent.later`: such a read came: the revision it named, its
// id and text, or `removed` for another author's removal; each newer one replaces the older whole.
// If the write's last answer is neither done nor a 412, that read shows as theirs, the typed text
// kept aside (rounds 4 and 5). So does it once a Save is done, unless the read is the Save's own
// revision, or the answer or the read has no id to tell (ginsys/bronzeward#559).
export interface Clash { mine: Held; phase: "refused" | "asked" | "theirs"; revision?: number; awaits?: true; again?: true; typed?: true }
export interface Later { revision?: number; id?: string; text?: Held; removed?: true; aside?: true }
export interface Editor { held: Held; saved: Held; conflict?: Clash; sent?: { text?: Held; marks?: string; changed?: true; whileTheirs: boolean; removes?: true; open?: true; later?: Later }; writes?: number; note?: string | undefined; version?: number; reading?: true; own?: string; gone?: number }
// The pane's first state. `gone` follows the revision of a removal: a number is the revision known
// to be removed, -1 means nothing was removed yet, and unset means the pane's own done Remove saved
// EMPTY and its draft read has not shown the removal. A new fragment starts with -1, so another
// author's removal, read while its first Save is open, is held back for that Save's answer and shows
// when it is done, not dropped as the pane's own Remove (ginsys/bronzeward#559 PR review).
export const FRESH: Editor = { held: EMPTY, saved: EMPTY, gone: -1 };

// A revision read that began before a write finished may name the revision from before that write,
// since the draft refresh has not answered: it is not used (ginsys/bronzeward#559 PR review).
export const staleRead = (finishedNow: number, startedAt: number): boolean => finishedNow !== startedAt;

// The newer of two draft revisions a conflict can name: the one it already follows, or the one of a text held
// back while a write was open. A conflict never moves back to an older revision (ginsys/bronzeward#559 review).
const newest = (a: number | undefined, b: number | undefined): number | undefined => (a === undefined ? b : b === undefined ? a : Math.max(a, b));

export type EditorEvent =
  | { kind: "type"; held: Held } // the operator's edit
  | { kind: "refused" } // a write's 412
  // The write's last answer is neither done nor a 412: another refusal, nothing committed, or set
  // aside. An unknown one is not last: [Repeat exactly] may still commit it, or answer 412.
  | { kind: "failed" }
  | { kind: "at"; revision: number } // the 412's own draft read
  | { kind: "show" } // Show their change
  // The page's draft read. changed: this entry has a new revision to read; removed: the entry is a removal.
  | { kind: "draft"; revision: number; changed: boolean; removed?: true }
  | { kind: "reading"; on: boolean } // the entry's revision read starts, or is dropped for another
  // The entry's revision read, started after `since` done writes, for the draft revision that named it.
  // `id`: the revision read. `reread`: it is the revision the pane had loaded already, read again.
  | { kind: "read"; text: Held; since: number; revision?: number; id?: string; reread?: true }
  | { kind: "copy" } // Copy my text into the new revision
  | { kind: "send"; removes?: true } // a Save or Remove sends the editor's text
  | { kind: "done"; revision?: string } // that write is done; a Save's answer names the revision it created
  | { kind: "released" } // the write layer dropped that write, and no event above applies an answer to it
  | { kind: "revert"; at: number; text: Held; note: string } // Revert to base's read answers; `at`: the version at the click
  // The published text a pane opened from the object starts with. It is no change of the person's, so it counts as saved.
  | { kind: "load"; text: Held }
  | { kind: "note"; text?: string };

export const NOT_REVERTED = "Not reverted: the text changed while the base text was read, or a conflict keeps your text. Show their change first.";

// A draft read while a Save is open and their text shows: what the read held back stands for now.
// A removal replaces it whole; a read that changed only another entry moves its revision, so a
// later `failed` or done names the draft revision the conflict follows (ginsys/bronzeward#559).
function noted(s: Editor, e: EditorEvent): Editor {
  const { conflict: c, sent } = s;
  if (e.kind !== "draft" || sent?.open !== true) return s;
  // Without a conflict, the pane's own done Remove saved EMPTY and `gone` is the removal revision its
  // draft read showed. A removal at a newer revision, read while a Save is open, is another
  // author's: it is held back as a removal read with text saved is (#559 hosted review).
  if (c === undefined) return e.removed === true && same(s.saved, EMPTY) && s.gone !== undefined && e.revision > s.gone && sent.later?.removed !== true ? { ...s, sent: { ...sent, later: { revision: e.revision, removed: true } } } : s;
  if (c.phase !== "theirs" || e.revision < (c.revision ?? 0)) return s;
  // A removal at a revision the conflict follows already, with the saved text empty, is taken as the
  // pane's own done Remove read again. A draft read names no author, so this is an assumption. It
  // fails when another author removes the entry again before the pane's read of its own Remove
  // answers, with or without restoring it first: the entry is removed at that revision either way,
  // and no text is lost.
  // A removal at a newer revision is another author's (#559 local reviews 1 to 3).
  if (e.removed === true) return same(s.saved, EMPTY) && sent.later?.removed !== true && c.revision !== undefined && e.revision <= c.revision ? s : { ...s, sent: { ...sent, later: { revision: e.revision, removed: true } } };
  return sent.later === undefined || e.changed ? s : { ...s, sent: { ...sent, later: { ...sent.later, revision: e.revision } } };
}

export function editor(s: Editor, e: EditorEvent): Editor {
  const n = dropSent(s, step(noted(s, e), e), e);
  const moved = !same(s.held, n.held) || s.conflict?.phase !== n.conflict?.phase || (s.conflict !== undefined && n.conflict !== undefined && !same(s.conflict.mine, n.conflict.mine));
  return moved ? { ...n, version: (s.version ?? 0) + 1 } : n;
}

// The text a write sent goes once its answer is applied, or once the write is released with none (§11.2
// item 6). The document cannot be compared after that, so a later change of it is noted as it happens.
function dropSent(was: Editor, n: Editor, e: EditorEvent): Editor {
  const sent = n.sent;
  if (sent === undefined) return n;
  if (sent.text === undefined) return sent.changed !== true && n.held.document !== was.held.document ? { ...n, sent: { ...sent, changed: true } } : n;
  if (sent.open === true && e.kind !== "released") return n;
  const { text, ...rest } = sent;
  return { ...n, sent: { ...rest, marks: text.marks, ...(n.held.document !== text.document && { changed: true as const }) } };
}

// The `released` hook of the pane's writes. An answered write is released before the pane applies its answer
// (write.ts), and that event drops the text, a done Save's after recording it as saved; a write released with
// no answer, or an unknown one, has no such event. Made outside the pane, so it reaches no render's text.
export const releasedSent = (act: (e: EditorEvent) => void) => (w: Write) => {
  if (w.outcome === undefined || w.outcome.kind === "unknown") act({ kind: "released" });
};

function step(s: Editor, e: EditorEvent): Editor {
  const c = s.conflict;
  const at = (x: Partial<Clash>, held = s.held): Editor => ({ ...s, held, conflict: { ...c!, ...x } });
  const writes = s.writes ?? 0;
  const { conflict: _, ...ended } = s;
  // Their newer text or removal shows: text typed since the last shown is the operator's now.
  const kept = (x: Clash): Clash => {
    const { typed: _typed, ...rest } = x;
    return { ...rest, mine: x.typed === true ? s.held : x.mine };
  };
  switch (e.kind) {
    case "type":
      if (c?.phase === "theirs") return { ...s, held: e.held, conflict: { ...c, typed: true } };
      return c === undefined ? { ...s, held: e.held } : at({ mine: e.held }, e.held);
    case "refused":
      // Once their text shows, the operator's text is the editor's: a new 412 keeps that, not the
      // text the last conflict kept aside (ginsys/bronzeward#517 H6). Before, both are the same.
      return c === undefined || c.phase === "theirs" ? { ...s, ...closed(s), conflict: { mine: s.held, phase: "refused" } } : { ...s, ...closed(s) };
    case "failed": {
      // A read held back while the write was open shows now, also once their text shows: then the
      // conflict has followed every draft read since, so the newer revision names it (#551 item 2).
      const later = s.sent?.later;
      if (later === undefined || (c !== undefined && c.phase !== "theirs") || same(s.held, s.saved)) return { ...s, ...closed(s) };
      const revision = newest(later.revision, c?.revision);
      return { ...s, ...closed(s), held: s.saved, conflict: { ...(c === undefined ? { mine: s.held } : kept(c)), phase: "theirs", ...(revision !== undefined && { revision }) } };
    }
    case "at":
      return c !== undefined && c.revision === undefined ? at({ revision: e.revision }) : s;
    case "show":
      // Shown again once their text shows: Copy waits until the draft read, and the revision read it
      // starts, answer, so a newer revision cannot replace the copied text (PR review).
      return c?.phase === "refused" ? at({ phase: "asked" }) : c?.phase === "asked" ? at({ again: true }) : c?.phase === "theirs" ? at({ awaits: true }) : s;
    case "draft":
      // Another author removed this entry, which no 412 announced (C3): the removal shows, and text
      // typed since the last read or save is kept aside. The pane's own done Remove saved EMPTY,
      // and keeps the text it shows (H8).
      if (c === undefined) {
        // A read held back for the open write now stands for this draft revision: it changed only
        // another entry (ginsys/bronzeward#551 item 3).
        if (s.sent?.open === true && s.sent.later !== undefined && !e.changed && e.removed !== true) return { ...s, sent: { ...s.sent, later: { ...s.sent.later, revision: e.revision } } };
        // A newer removal read moves the revision of a removal held back (#559).
        if (e.removed === true && s.sent?.open === true && s.sent.later?.removed === true && e.revision > (s.sent.later.revision ?? 0)) return { ...s, sent: { ...s.sent, later: { revision: e.revision, removed: true } } };
        if (e.removed === true && same(s.saved, EMPTY) && s.sent?.open !== true) return e.revision > (s.gone ?? -1) ? { ...s, gone: e.revision } : s;
        if (e.removed !== true || same(s.saved, EMPTY)) return s;
        if (s.sent?.open === true) return { ...s, saved: EMPTY, sent: { ...s.sent, later: { revision: e.revision, removed: true } } };
        // The revision this removal read shows is followed too, so a newer one is told from it (#559).
        return { ...s, held: EMPTY, saved: EMPTY, gone: e.revision, ...(!same(s.held, s.saved) && { conflict: { mine: s.held, phase: "theirs" as const, revision: e.revision } }) };
      }
      if (c.phase === "refused" || e.revision < (c.revision ?? 0)) return s;
      // The draft read a repeated Show started has answered (N1).
      if (c.again === true) {
        const { again: _again, ...answered } = c;
        return step({ ...s, conflict: answered }, e);
      }
      // Their change removed this entry: their text is the removal, which no revision read shows (H7).
      if (c.phase === "asked" && e.removed === true) {
        const { awaits: _awaited, ...shown } = c;
        return { ...s, held: EMPTY, saved: EMPTY, conflict: { ...shown, phase: "theirs", revision: e.revision } };
      }
      // A revision read pending since before Show, a draft read ignored while refused started it,
      // also gives their text.
      if (c.phase === "asked" && (e.changed || s.reading === true)) return at({ revision: e.revision, awaits: true });
      // Once their text shows, another author's removal shows too, as C3 does without a conflict, and
      // ends a repeated Show's wait. Text typed since is the operator's text now (H6). The pane's own
      // done Remove saved EMPTY and keeps its text (H8). An open write's answer settles it first
      // (ginsys/bronzeward#551 item 1): the removal is held back as without a conflict, `noted` records
      // it in `sent.later`, and it shows once that write fails or a Save is done (#559).
      if (c.phase === "theirs" && e.removed === true && !same(s.saved, EMPTY)) {
        const { awaits: _awaited, ...shown } = c;
        if (s.sent?.open === true) return { ...s, saved: EMPTY, conflict: { ...shown, revision: e.revision } };
        return { ...s, held: EMPTY, saved: EMPTY, conflict: { ...kept(shown), revision: e.revision } };
      }
      // Shown again: the draft read it started ends the wait, since a newer draft read discards an
      // older one. A new revision it names is read next, and Copy waits for that read (`reading`);
      // a revision read that answers before this draft read ends nothing (round-6 review).
      if (c.phase === "theirs" && c.awaits === true) {
        const { awaits: _awaited, ...shown } = c;
        return { ...s, ...(e.changed && { reading: true as const }), conflict: { ...shown, revision: e.revision } };
      }
      // Their change left this entry as read: its saved text is theirs. A later draft read that
      // finds the awaited revision already named changes nothing.
      return c.phase === "asked" && c.awaits !== true ? at({ phase: "theirs", revision: e.revision }, s.saved) : at({ revision: e.revision });
    case "reading": {
      const { reading: _was, ...idle } = s;
      return e.on ? { ...s, reading: true } : idle;
    }
    case "read": {
      const { reading: _was, ...idle } = s;
      if (e.since !== writes) return idle;
      // The read Show asked for shows their text; any other replaces only text not typed into. One
      // that answers before Show's draft read leaves Copy waiting for that read (N1): it may name a
      // newer revision.
      if (c?.phase === "asked") {
        const { awaits, again, ...shown } = c;
        return { ...idle, saved: e.text, held: e.text, conflict: { ...shown, phase: "theirs", ...((awaits !== true || again === true) && { awaits: true as const }) } };
      }
      // Without a conflict, another author's text read while the editor holds typed text shows, and
      // the typed text is kept aside (C1, C2). Once their text shows, another author's newer text
      // shows, and text typed since is kept aside in place of the older (ginsys/bronzeward#551
      // item 2); a repeated Show still waits. The read of the pane's own done Save is not theirs,
      // and a read while a write is open waits for that write's answer. Once their text shows with
      // nothing to keep aside, the read replaces the text, as below: held back, a done write would
      // drop it (#551 local review).
      // While the pane's own Save or Remove is open, a read of a revision the pane has not read before
      // is held back until the answer, also when its text equals the saved text: a restore brings back
      // the text removed, and another author can store the saved text again. A done Remove shows it.
      // A done Save drops it only when it is the Save's own revision, which only the answer names, or
      // when neither side names one and the read has the text the Save sent (#631). The
      // Remove sends the draft's ETag as If-Match, so a revision stored before it gets a 412, not a
      // done. If the Remove is done, a new revision read now came after it; a write that fails shows
      // the text read in any case. `reread` is the revision the pane loaded already, read again; it
      // stays dropped (ginsys/bronzeward#623 review, #624).
      const unseen = e.reread !== true && s.sent?.open === true;
      const another = (s.own === undefined || e.id !== s.own) && (!same(e.text, s.saved) || unseen);
      const keeps = c === undefined ? !same(s.held, s.saved) : c.phase === "theirs" && (c.typed === true || !same(s.held, s.saved));
      if (another && keeps) {
        if (s.sent?.open === true) return { ...idle, saved: e.text, sent: { ...s.sent, later: { ...(e.revision !== undefined && { revision: e.revision }), ...(e.id !== undefined && { id: e.id }), text: e.text, aside: true } } };
        // A conflict keeps the newer of the revision it follows and the one this read names (#609).
        const revision = newest(e.revision, c?.revision);
        return { ...idle, saved: e.text, held: e.text, conflict: { ...(c === undefined ? { mine: s.held } : kept(c)), phase: "theirs", ...(revision !== undefined && { revision }) } };
      }
      // Once theirs shows, a read never ends a repeated Show's wait: only its draft read does. A newer
      // read of another author's text shows at once here, and a read held back is older than it: a
      // done Save must not show that one (ginsys/bronzeward#559 review 2).
      const shown = { ...idle, saved: e.text, held: same(s.held, s.saved) ? e.text : s.held };
      const open = s.sent;
      const later = open?.later;
      // The same text read again at a newer revision, while a Save is open, moves the read held
      // back, so a failed or done Save names that revision (#559 follow-up 3).
      if (open !== undefined && !another && later?.text !== undefined && e.revision !== undefined && e.revision > (later.revision ?? 0)) return { ...shown, sent: { ...open, later: { ...later, revision: e.revision, ...(e.id !== undefined && { id: e.id }) } } };
      // A newer accepted read moves the conflict that shows their text to its revision, also when the
      // Save that showed it is done, and also when its text is the one shown (#559 follow-up 2). The
      // pane's own revision is not theirs.
      const moved = c?.phase === "theirs" && e.revision !== undefined && e.revision > (c.revision ?? 0) && (e.id === undefined || e.id !== s.own) ? { ...shown, conflict: { ...c, revision: e.revision } } : shown;
      // While a write is open, a read of another author's text shows at once and is also held back for
      // that write's answer, with nothing typed to keep aside: a done write must not record an older text
      // as saved. A newer read replaces the older whole. Text typed after it is kept aside at done (#608, #613).
      if (!another || open?.open !== true) return moved;
      return { ...moved, sent: { ...open, later: { ...(e.revision !== undefined && { revision: e.revision }), ...(e.id !== undefined && { id: e.id }), text: e.text } } };
    }
    case "copy":
      // Only once their text shows and no read is pending: a pending one could replace the copied text.
      // Their removal stays followed: a newer one, read while the next Save is open, is told from it (#559).
      return c?.phase === "theirs" && c.awaits !== true && s.reading !== true ? { ...ended, held: c.mine, ...(same(s.saved, EMPTY) && c.revision !== undefined && { gone: c.revision }) } : s;
    case "send":
      return { ...s, sent: { text: s.held, whileTheirs: c?.phase === "theirs", open: true, ...(e.removes === true && { removes: true as const }) } };
    // Only the sent text goes (dropSent).
    case "released":
      return s;
    case "done": {
      const sent = s.sent?.text ?? s.held;
      // A Save's done: a read held back while it was open is another author's unless it is the
      // Save's own revision. With no id on the answer or the read, the texts tell: a read with the
      // text the Save sent is the Save's own, any other text is another author's (#559, #631).
      // Their text or removal shows, the editor's text aside.
      const later = s.sent?.later;
      // A Remove creates no text revision, so a text read while it was open is never its own: it shows
      // with no id to compare (#608). A removal read meanwhile ends the entry removed either way.
      const removes = s.sent?.removes === true;
      const other = later === undefined ? undefined : later.removed === true ? (removes ? undefined : EMPTY)
        : removes || (later.id === undefined || e.revision === undefined ? later.text !== undefined && !same(later.text, sent) : later.id !== e.revision) ? later.text : undefined;
      if (later !== undefined && other !== undefined) {
        const revision = newest(later.revision, c?.revision);
        const { own: _own, gone: _gone, conflict: _conflict, ...after } = s;
        // The operator's text goes aside when a removal shows, or when text was typed, before the read
        // (`aside`) or since it (the editor's text differs from the saved text). A Remove saved no text,
        // so a conflict that keeps the operator's text stays. Otherwise nothing of the operator's is lost:
        // the text read is the entry's, and the pane records it as saved (#613).
        const conflict: Clash | undefined = removes && c !== undefined ? { ...kept(c), phase: "theirs", ...(revision !== undefined && { revision }) }
          : later.removed === true || later.aside === true || !same(s.held, s.saved) ? { mine: s.held, phase: "theirs", ...(revision !== undefined && { revision }), ...(c?.awaits === true && { awaits: true as const }) } : undefined;
        return { ...after, ...closed(s), ...(e.revision !== undefined && { own: e.revision }), held: other, saved: other, writes: writes + 1, ...(conflict !== undefined && { conflict }) };
      }
      // The text the operator chose is saved: a Save sent while theirs showed, or the kept text itself.
      // A Remove saves no text, so the operator's kept text stays for Copy my text (N2).
      const ends = c === undefined || (s.sent?.removes !== true && (s.sent?.whileTheirs === true || same(c.mine, sent)));
      // A done Remove saves the removal: the text still shown is not stored anywhere (H8).
      // The removal revision `gone` follows ends with a done write: a new removal read names it again.
      const { own: _own, gone: _gone, ...after } = ends ? ended : s;
      return { ...after, ...closed(s), ...(e.revision !== undefined && { own: e.revision }), saved: s.sent?.removes === true ? EMPTY : sent, writes: writes + 1 };
    }
    case "revert":
      // Once their text shows, the reverted text is the operator's, as typed text is (#551 local review).
      if (!mayRevert(c) || e.at !== (s.version ?? 0)) return { ...s, note: NOT_REVERTED };
      return { ...s, held: e.text, note: e.note, ...(c !== undefined && { conflict: { ...c, typed: true as const } }) };
    case "note":
      return { ...s, note: e.text };
    // Only into an editor nothing was typed or sent in: it never replaces the person's text.
    case "load":
      return c === undefined && s.sent === undefined && (s.version ?? 0) === 0 && same(s.held, EMPTY) && same(s.saved, EMPTY) ? { ...s, held: e.text, saved: e.text } : s;
  }
}

// The last write's answer came: a later read is no longer possibly that write's own.
function closed(s: Editor): Pick<Editor, "sent"> {
  if (s.sent === undefined) return {};
  const { open: _open, later: _later, ...sent } = s.sent;
  return { sent };
}

// Revert to base replaces the editor's text: before their text shows, that is the operator's text
// the conflict keeps, so it waits until then.
export const mayRevert = (c: Clash | undefined) => c === undefined || c.phase === "theirs";
// Save and Remove wait the same way: once Show their change adopted the new ETag, either would
// overwrite or remove their change before it shows (ginsys/bronzeward#517 H5).
export const maySend = mayRevert;
export const NOT_SENT_CONFLICT = "Not sent: someone changed this draft. Show their change first; Save and Remove wait until their text shows.";

// Whether the pane still lacks the entry's text: the revision the draft shown names is not the
// one it read last. Until then the pane takes no edit and sends nothing, so a Save cannot replace
// text it never showed (ginsys/bronzeward#517 H9), also after a draft read named a newer revision.
// A Save of its own is no exception: after it, a Discard's Show their change can name another
// author's revision (review), so the pane reads even its own new revision before it edits again.
export const unread = (revision: string | null | undefined, loaded: string | undefined) => revision != null && revision !== loaded;
export const NOT_SENT_UNREAD = "Not sent: the entry's text is not read yet.";
// A fragment write settled and kept its ETag, but the draft read it started has not shown yet: the
// entries shown are older than that ETag, so a pane opened on them would overwrite the write unseen.
export const NOT_SENT_UNSHOWN = "Not sent: the draft is being read again after a save. Wait until it shows.";
export const READ_DRAFT_AGAIN = "Read the draft again";

// Why Save or Remove sends nothing now, if it does not send.
export const sendRefusal = (waits: boolean, conflict: Clash | undefined, shown: boolean) =>
  waits ? NOT_SENT_UNREAD : !maySend(conflict) ? NOT_SENT_CONFLICT : !shown ? NOT_SENT_UNSHOWN : undefined;

// The draft the page shows: the last read with data for this id, so a read again that fails keeps
// the editor and its unsaved text (W4); the failure shows above it.
export function lastGood<T>(last: { id: string; data: T } | undefined, id: string, item: Load<T>) {
  if (item.kind === "ok") return { id, data: item.data };
  return last?.id === id ? last : undefined;
}

// A reference's declaration: an own property only, so `constructor` is not Object's (ginsys/bronzeward#517 H17).
export const declaredOf = (declared: Declared, ref: string): Declared[string] | undefined => (Object.hasOwn(declared, ref) ? declared[ref] : undefined);

// The references table's rows: the document's references, then the declarations no reference
// uses, so an obsolete declaration can be undeclared (rule unused-declaration). The references of
// the embedded documents it declares count as the document's (ginsys/bronzeward#569).
export const rows = (document: string, declared: Declared, embedded: readonly EmbeddedPath[] = []) => {
  const refs = references(document, embedded);
  return [...refs, ...Object.keys(declared).filter((d) => !refs.includes(d))];
};

// The line of the marks field holding the n-th mark sent: Save leaves out blank lines.
export function markLine(marks: string, n: number): number | undefined {
  let seen = -1;
  const lines = marks.split("\n");
  for (let i = 0; i < lines.length; i++) if (lines[i] !== "" && ++seen === n) return i;
  return undefined;
}

// Go to field's spot for the n-th mark sent: that mark's text in the marks now shown, on the line
// the refusal names while it still holds it, so text typed since the Save moves it to no other
// mark (ginsys/bronzeward#517 H18). None once that mark is gone.
export function spotOfMark(sent: string, current: string, n: number): Spot | undefined {
  const line = markLine(sent, n);
  if (line === undefined) return undefined;
  const mark = sent.split("\n")[line]!;
  const lines = current.split("\n");
  const at = lines[line] === mark ? line : lines.indexOf(mark);
  return at < 0 ? undefined : spotOfLine(current, at);
}

// The range Go to field selects: the spot, or an empty range at the start.
export const selection = (spot: Spot | undefined): Spot => spot ?? { start: 0, end: 0 };

// Where a 422 points, as text beside the refusal: the reference, the mark's line, or the paths.
export function where(p: Problem | null, marks: string): string | undefined {
  if (p === null) return undefined;
  if (typeof p["reference"] === "string") return `Reference ${p["reference"]}.`;
  if (typeof p["position"] === "number") {
    const line = markLine(marks, p["position"]);
    return line === undefined ? `Mark ${p["position"] + 1}.` : `Mark on line ${line + 1}.`;
  }
  // A profile's or an assignment's refusal names one path; a fragment's, a list of them.
  const paths = Array.isArray(p["paths"]) ? p["paths"].filter((x): x is string => typeof x === "string") : typeof p["path"] === "string" ? [p["path"]] : [];
  return paths.length === 0 ? undefined : `At ${paths.join(", ")}.`;
}

// A write's line: 412 and 422 here, every other state as the forms show it.
export function WriteResult({ w, done, conflict, goTo, marks = "" }: { w: Write | undefined; done: (data: unknown) => ReactNode; conflict?: ReactNode; goTo?: () => void; marks?: string }) {
  const o: Outcome | undefined = w?.outcome;
  // A refusal whose answer was cut off (§8.4 item 8) has no problem to show, so it gets the status and
  // the cut-off text, as every other form shows it. A 412 still opens its conflict view below that line:
  // the editor treats every 412 as a conflict (it reads the draft again), and expects this view to show it.
  if (o?.kind === "refused" && o.cut === true) {
    return (
      <>
        <Result w={w} done={done} />
        {o.status === 412 && conflict}
      </>
    );
  }
  if (o?.kind === "refused" && o.status === 412 && conflict !== undefined) return conflict;
  if (o?.kind === "refused" && o.status === 422) {
    const at = where(o.problem, marks);
    return (
      <>
        <Refused testid="write-result" problem={o.problem} status={o.status} verb="saved" />
        {at !== undefined && <Status testid="write-where" role="alert">{at}</Status>}
        {goTo !== undefined && <button type="button" onClick={goTo}>Go to field</button>}
      </>
    );
  }
  return <Result w={w} done={done} />;
}

// The sentences of the fragment editor's form (docs/spec/configuration-editing.md §4 items 3 and 7, ginsys/bronzeward#1271).
// The form's list of secret fields does not find every secret, so it says so once, above the fields.
export const FORM_SECRET_NOTE = "Fields the console lists as secret take a reference. The list does not find every secret: mark any other value that is one.";
export const REFERENCE_HOLDS_EMBEDDED = "Not changed: an embedded document is declared at this field. Edit the text and its declaration.";
export const NO_SETTINGS = "This fragment holds no settings to show as fields yet, so there is no form. Edit the text.";
export const NOT_WRITTEN = "Not changed: that value cannot be written in this field. Edit the text.";
export const NOT_ADDED = "Not added: this cannot be written beside what the text holds here. Edit the text.";
export const ADD_ALREADY_NAMED = "Not added: a mark or a declared embedded document already names the place this would take. Remove that mark or declaration, or edit the text.";
export const ADD_UNREAD = "Not added: the published fragment is not read yet, and it may be for another Talos version.";
export const ROW_NOT_CHANGED = "Not changed: this row cannot be moved or removed here. Edit the text.";
export const ROW_HOLDS_EMBEDDED = "Not changed: an embedded document is declared at a row this change would move or renumber, and its declaration names the row by position. Edit the text and its declaration.";
/** A declaration the server refuses is not sent: the table takes a version of 0 while it is typed, and Save names the reference (ginsys/bronzeward#1443). */
export const notSentVersion = (reference: string) => `Not sent: the reference ${safeText(reference) ?? NAME_NOT_SHOWN} needs a declared version of at least 1.`;
export const MARKS_UNCONFIRMED ="Not sent: a mark no longer names the row it was set on. Remove it, or keep it where the page cannot tell, under Marks.";
export const TEXT_CHANGED = "The text changed since this Save was sent, so the page cannot tell which field the refusal means. Save again.";

/** What a pane opened from an object starts on: the name (a machine's identifier for an assignment) and its scope. */
export interface Initial { name: string; shared: boolean }

// A shared entry's editor whose entry another person's change took out of the draft (persistence-api §3.1.3): it keeps what
// it holds and sends nothing.
export function EntryGone({ noun }: { noun: "fragment" | "profile" }) {
  return <p role="status" data-testid="entry-gone">{SHARED_LEFT_DRAFT(noun)} {SHARED_ARE_LIBRARY(noun)} <Ref to="/sources">Library</Ref>.</p>;
}

// What a press in the fields does to the held text, for the draft's fragment editor and the library's (ginsys/bronzeward#1732).
export function formEdits({ held, hold, setNote, shared, parsed }: { held: Held; hold: (h: Held) => void; setNote: (text?: string) => void; shared: boolean; parsed: Parsed | undefined }) {
  // A form edit is a change of the held text, as typing is: the text of one node, and nothing else, replaced.
  const edited: Change = (edit, value) => {
    const next = applyEdit(held.document, edit, value);
    if (next === undefined) return setNote(NOT_WRITTEN);
    hold({ ...held, document: next });
  };
  // A row move or remove changes the text and the marks in one held state, so no mark outlives the row it names: each mark under a
  // moved or later row is rewritten to follow its row, and one that cannot is held back until the person decides (mark-follow.ts).
  const rowsEdited: RowsChange = (change) => {
    // A declaration of an embedded document names its row by position, as a mark does, and nothing re-addresses it: refuse a change
    // that would leave one naming another place (ginsys/bronzeward#1294).
    if (held.embedded.some((e) => positionChanges(e.path, change))) {
      setNote(ROW_HOLDS_EMBEDDED);
      return false;
    }
    const next = applyRowChange(held.document, change);
    if (next === undefined) {
      setNote(ROW_NOT_CHANGED);
      return false;
    }
    const f = followMarks(held.marks, change);
    const waiting = [...(held.unconfirmed ?? [])];
    for (const u of f.unconfirmed) if (!waiting.some((w) => w.line === u.line)) waiting.push(u);
    setNote();
    hold({ ...held, document: next, marks: f.marks, unconfirmed: waiting });
    return true;
  };
  const mark = (at: string) => hold({ ...held, marks: withMark(held.marks, at) });
  // An add writes one whole new row, key or setting, and a reference's declaration with it, in one held state. Whether its value
  // is secret is asked again here, of the whole new path, so that no value is written where the list asks for a reference. A mark or
  // a declaration of an embedded document that already names the new text refuses it, because both name a node by its position.
  const added: Adds = (target, entry, declaration) => {
    const { doc, path: at } = target.address;
    const under = entryPath(entry, target.size);
    const leaf = leafOf("key" in entry ? entry.value : entry.item);
    const view = parsed?.state === "fields" ? parsed : undefined;
    const made = markPath(doc, [...at, ...under]);
    const refused = (why: string) => {
      setNote(why);
      return false;
    };
    // A document of a kind with no list takes nothing, and a listed path no value.
    if (view?.covered?.(made) !== true || ("reference" in leaf ? shared || declaration === undefined : view.listed?.(made) !== false)) return refused(NOT_ADDED);
    if (namesAdded([...markLines(held.marks), ...held.embedded.map((e) => e.path)], markPath(doc, [...at, under[0]!]))) return refused(ADD_ALREADY_NAMED);
    const next = applyAdd(held.document, { doc, path: at, reads: target.reads, add: entry });
    if (next === undefined) return refused(NOT_ADDED);
    setNote();
    hold({ ...held, document: next, ...("reference" in leaf && { declared: { ...held.declared, [leaf.reference]: declaration! } }) });
    return true;
  };
  // A reference and its declaration are one change of the held state, so one Save sends both. The name the field held before
  // loses its declaration once the text uses it no more, because the server refuses a declaration nothing uses.
  const secrets: Secrets = {
    mark,
    shared,
    declared: (ref) => declaredOf(held.declared, ref),
    refer: (node, ref, declaration) => {
      if (held.embedded.some((e) => e.path === node.mark)) return setNote(REFERENCE_HOLDS_EMBEDDED);
      const next = applyReference(held.document, node.at, ref);
      if (next === undefined) return setNote(NOT_WRITTEN);
      const declared = { ...held.declared, [ref]: declaration };
      const was = node.at.tagged ? node.at.source : undefined;
      if (was !== undefined && was !== ref && !references(next, held.embedded).includes(was)) delete declared[was];
      setNote();
      hold({ ...held, document: next, declared });
    },
  };
  // A new document is written after the text as it stands, with the declarations its references need, in one held state (ginsys/bronzeward#1359).
  const addedDocument = (doc: Parameters<typeof applyNewDocument>[1], declared: Readonly<Record<string, Declared[string]>>) => {
    const next = applyNewDocument(held.document, doc);
    if (next === undefined || (shared && Object.keys(declared).length > 0)) {
      setNote(NOT_WRITTEN);
      return false;
    }
    // A mark and a declaration of an embedded document name a node by its document's place in the stream: one that already names the
    // place the new document takes would apply to it, so none is written there.
    const place = parseAllDocuments(next).length - 1;
    const taken = new RegExp(`^doc\\[${place}\\](/|\\||$)`);
    if ([...markLines(held.marks), ...held.embedded.map((e) => e.path)].some((p) => taken.test(p))) {
      setNote(ADD_ALREADY_NAMED);
      return false;
    }
    setNote();
    // A declaration the table already holds stays as the person set it: a name another document uses keeps one kind and version.
    const fresh = Object.fromEntries(Object.entries(declared).filter(([ref]) => !Object.hasOwn(held.declared, ref)));
    hold({ ...held, document: next, declared: { ...held.declared, ...fresh } });
    return true;
  };
  return { edited, rowsEdited, mark, added, secrets, addedDocument };
}

// The fragment entry (W4): name, layer, the fields of the document as a form or the B12 textarea, marks, and the references list with each
// `!bwref` and its declaration. Save is PUT, remove DELETE; Revert to base restores the base text
// for saving (no route drops an entry). The form is a view of the one held document: an edit replaces the text of the
// node it changes (config-edit.ts), so switching to the text keeps every unsaved edit, and the text is what Save sends.
export function FragmentPane({ draft, entry, seeChange, claim = () => {}, shown = true, initial }: { draft: Draft; entry: Source | undefined; seeChange: () => void; claim?: (name: string) => void; shown?: boolean; initial?: Initial | undefined }) {
  const writes = useWrites();
  // The API revision the server serves, which a shared Save's `contract` is sent against.
  const revision = useServerRevision();
  // Every read settles through the shell: a refusal of the credentials ends the page (H11).
  const read = useSettled();
  // A new fragment's typed name, until the pane edits the entry its Save created (H1).
  const [typed, setName] = useState(initial?.name ?? "");
  const name = entry === undefined ? typed : nameOf(entry);
  // Whether the pane was opened from the object on an entry this draft already held.
  const [openedHeld] = useState(initial !== undefined && entry !== undefined);
  // The name as a person reads it, a server's name only where it is safe text; `name` stays raw for the request and the identity.
  const called = name === "" ? "" : (safeText(name) ?? NAME_NOT_SHOWN);
  const layerHelp = useId();
  // A draft makes no new shared entry: a shared pane with no entry is one whose entry left the draft.
  const gone = entry === undefined && initial?.shared === true;
  const shared = entry === undefined ? gone : isShared(entry);
  // A library entry is written and removed by an author of the whole installation; a cluster's own by one of the draft's cluster.
  const scope: Scope = shared ? "installation" : { cluster: draft.cluster };
  // Show their change while their revision read is awaited reads it again: a failed read retries.
  const [attempt, retry] = useState(0);
  // The saved text is EMPTY for a new entry or a removal.
  // Once the last Save or Remove is done, the text it sent is saved, also for an entry new in the
  // draft, whose pane reads no revision.
  const [{ held, saved, conflict, sent, writes: done = 0, note, version = 0 }, act] = useReducer(editor, FRESH);
  const hold = (h: Held) => act({ kind: "type", held: h });
  const setNote = (text?: string) => act({ kind: "note", ...(text !== undefined && { text }) });
  const [w, send] = useSend();
  const text = useRef<HTMLTextAreaElement>(null);
  const marks = useRef<HTMLTextAreaElement>(null);
  // The fields' region takes the focus the text area would, where the form is shown.
  const region = useRef<HTMLDivElement>(null);
  // What shows each thing of the fields, for Go to field.
  const places = useRef<Places>(new WeakMap());
  // The person chose the text editor, by the switch or by typing in the text area (a text that parses while it is typed never takes
  // the text area from under the keys); and a place of the text a refusal named, to select once the text area is drawn.
  const [asText, setAsText] = useState(false);
  const [go, setGo] = useState<Spot>();
  // Save, Remove and Copy my text are disabled while they run or once they ran, so focus falls to the page
  // body (ginsys/bronzeward#896): it goes to the write's answer, and after Copy my text to the text it copied.
  const answer = useRef<HTMLDivElement>(null);
  useFocusOn(w?.outcome, answer);
  const [copied, setCopied] = useState(0);
  useFocusOn(copied, text);
  useFocusOn(copied, region);
  // The revision the pane read last, and whether the latest read failed: until it read the revision
  // the draft shown names, the pane takes no edit (H9).
  const [loaded, setLoaded] = useState<string | undefined>();
  const [failed, setFailed] = useState(false);
  // The Talos version the entry's own revision names, once read: a shared fragment opened from the draft's entries carries none in its address.
  const [entryContract, setEntryContract] = useState<string | undefined>();
  const waits = unread(entry?.revision, loaded);
  const open = draft.state === "open";
  // The published fragment, where this pane's Save or Remove has to name it (published.tsx): a new entry's name, or a
  // shared entry's. It is read for the name typed now and shown beside the editor; a stale answer reads it again.
  const [rereads, setRereads] = useState(0);
  const published = usePublished<Revision>("fragment", !gone && readsPublished(entry, shared) ? name : "", shared, draft.cluster, rereads);
  const editable = open && !waits && !gone;
  // The form: the held text read with the schema of the draft's cluster. Where there is none, the text area stays, with one sentence
  // that says why (no schema, a contract that cannot be read, a text that does not parse, a text with no settings yet).
  // A shared fragment is made for one version, whatever the draft's cluster runs (ginsys/bronzeward#1543): the one its own revision
  // in this draft names, else the one it is published for; any other entry reads the draft's cluster.
  const clusterContract = useClusterContract(draft.cluster);
  const readFor = shared ? (entryContract ?? (published.state === "shown" ? (published.content.contract ?? undefined) : undefined)) : undefined;
  // Once the entry left, the published fragment is read no more, and after a stale-base refusal it is read again: the version the
  // fields were read with stays, until an answer names another or none (ginsys/bronzeward#1801).
  const lastFor = useRef(readFor);
  const unanswered = readFor === undefined && (published.state === "reading" || published.state === "failed");
  if (!gone && !unanswered) lastFor.current = readFor;
  const madeFor = lastFor.current;
  const parsed = useParsed(held.document, madeFor ?? clusterContract, true, held.marks);
  const docs = parsed?.state === "fields" ? parsed.docs : [];
  const hasForm = docs.length > 0;
  // Once the entry left, the text area shows: read-only text can be selected and copied, a disabled field cannot.
  const form = hasForm && !asText && !gone;
  // The kinds of document the contract has, for a new document (ginsys/bronzeward#1359): where the fragment holds none yet, they
  // stand where the text box was; where it holds one, behind "Add another document".
  const kinds = useMemo(() => (parsed?.state === "fields" ? parsed.kinds?.(shared) : undefined), [parsed, shared]);
  const starting = kinds !== undefined && !hasForm && !asText && !gone;
  const contractOf = parsed?.state === "fields" ? (parsed.contract ?? "") : "";
  const why = parsed?.state === "none" ? parsed.sentence : parsed?.state === "fields" && !hasForm && !starting ? NO_SETTINGS : undefined;
  const { edited, rowsEdited, mark, added, secrets, addedDocument } = formEdits({ held, hold, setNote, shared, parsed });
  // The fields kept for a version that is not read now stay to be typed in, and nothing of them goes into the text (ginsys/bronzeward#1801).
  const addRead: typeof addedDocument = (...args) => {
    if (!unanswered || madeFor === undefined) return addedDocument(...args);
    setNote(ADD_UNREAD);
    return false;
  };
  const unconfirmed = held.unconfirmed ?? [];
  const decide =(u: Unconfirmed, keep: boolean) => hold({ ...held, marks: keep ? withMark(held.marks, u.line) : held.marks, unconfirmed: unconfirmed.filter((x) => x !== u) });
  useEffect(() => {
    if (go === undefined || text.current === null) return;
    text.current.focus();
    text.current.setSelectionRange(go.start, go.end);
    setGo(undefined);
  }, [go, asText]);
  // Guarded also once the draft no longer takes writes (discarded by another author): the text is
  // still shown, and leaving drops it.
  const what = `fragment ${called || "(new)"} of draft ${draftCalled(draft)}`;
  useUnsaved(what, holdsUnsaved(held, saved, conflict?.mine));
  // The draft revision the page shows now, for a revision read that answers later.
  const drafted = useRef(draft.revision);
  // The done writes now, for a revision read that answers after one finished.
  const finished = useRef(done);
  finished.current = done;

  useEffect(() => {
    const revision = entry?.revision;
    // A removed entry, or one that left, has no revision: the version the last one named goes with it.
    if (revision == null) return setEntryContract(undefined);
    let live = true;
    setFailed(false);
    act({ kind: "reading", on: true });
    void read<Revision>(`/fragment-revisions/${enc(revision)}`, () => live).then((r) => {
      if (!live) return;
      // A failed read leaves the revision unread: Show their change still waits for it (review).
      // A reread of the revision already loaded ends here: `reading` goes off, or Copy my text stays ignored.
      if (r?.kind !== "ok") {
        if (loaded === revision) act({ kind: "reading", on: false });
        setFailed(true);
        return setNote("The entry's revision could not be read.");
      }
      // A write finished while this read was pending: the editor drops the answer of a read that
      // began before it, and it may name the revision from before the write, since the draft refresh
      // has not answered. It is not read again at once: it fails without a note, and the draft read
      // that names the new revision reads it again (ginsys/bronzeward#559 PR review).
      if (staleRead(finished.current, done)) {
        if (loaded === revision) act({ kind: "reading", on: false });
        return setFailed(true);
      }
      setLoaded(revision);
      // The draft revision shown when the read answers: one that changed only another entry while
      // it was pending still names this text, and Copy my text compares with it (PR review).
      act({ kind: "read", text: fromRevision(r.data), since: done, revision: drafted.current, id: revision, ...(loaded === revision && { reread: true as const }) });
      setEntryContract(r.data.contract ?? undefined);
    });
    return () => {
      live = false;
      act({ kind: "reading", on: false });
    };
  }, [read, entry?.revision, attempt]);

  // Each draft read the page shows, and whether it gives this entry a new revision to read, or
  // removes it. A draft read again also reads a revision that failed again.
  const readRevision = useRef(entry?.revision);
  useEffect(() => {
    const changed = entry?.revision != null && entry.revision !== readRevision.current;
    readRevision.current = entry?.revision;
    drafted.current = draft.revision;
    act({ kind: "draft", revision: draft.revision, changed, ...(entry?.revision === null && { removed: true as const }) });
    if (!changed && failed) retry((x) => x + 1);
  }, [draft]);

  const publishedText = published.state === "shown" ? fromRevision(published.content) : undefined;
  const prefilled = usePrefill(initial !== undefined && entry === undefined && !gone, published, (r) => act({ kind: "load", text: fromRevision(r) }));
  const named = readingOf("fragment", entry, shared, published, prefilled);
  // The version a shared fragment is made for, as the note names it: the one the form is read with.
  const shownFor = madeFor;

  const o = w?.outcome;
  useEffect(() => {
    // The pane reads the name typed now again, whatever name the refused write was for.
    if (isStaleBase(o)) setRereads((x) => x + 1);
    // The settled hook reads the draft again (H3).
    const d = doneOnce(w);
    const created = (d?.data as Partial<S["SourceUpdate"]> | null | undefined)?.entry?.revision;
    if (d !== undefined) {
      // Counted at once: a revision read that answers before the next render must see this write
      // as finished, since the editor drops its answer (ginsys/bronzeward#559 hosted review).
      finished.current += 1;
      act({ kind: "done", ...(typeof created === "string" && { revision: created }) });
    }
    if (o?.kind === "refused" && o.status === 412) {
      act({ kind: "refused" });
      // For the revision shown only: this read's ETag is not kept (§8.3).
      void read<Draft>(`/drafts/${enc(draft.id)}`).then((r) => r?.kind === "ok" && act({ kind: "at", revision: r.data.revision }));
    } else if (o?.kind === "refused" || o?.kind === "not-done" || o?.kind === "set-aside") act({ kind: "failed" });
  }, [o]);
  // A dismissed unknown write leaves the registry with its outcome unchanged: no answer settles it
  // now, and a new Save may send, so it ends the open write too (PR review).
  const dismissed = o?.kind === "unknown" && writes?.open.includes(w!) !== true;
  useEffect(() => {
    if (dismissed) act({ kind: "failed" });
  }, [dismissed]);

  const path = `/drafts/${enc(draft.id)}/fragments/${enc(name)}`;
  const ifMatch = () => keptETag(draft.id, writes?.client?.currentEpoch);
  const settled = settledFragment(draft.id, () => writes?.client?.currentEpoch);
  const save = () => {
    const m = ifMatch();
    if (name === "") return setNote("Not sent: name the fragment first.");
    if (unconfirmed.length > 0) return setNote(MARKS_UNCONFIRMED);
    const refusal = sendRefusal(waits, conflict, shown);
    if (refusal !== undefined) return setNote(refusal);
    if (entry === undefined && inUse(draft, name)) return setNote(`Not sent: this draft already holds fragment ${name}. Open it from Entries to change it.`);
    if (m === undefined) return setNote(NO_ETAG);
    if (!named.ready) return setNote(named.why);
    const belowOne = Object.entries(held.declared).find(([, d]) => versionRefused(d));
    if (belowOne !== undefined) return setNote(notSentVersion(belowOne[0]));
    const lines = held.marks.split("\n").filter((l) => l !== "");
    const declarations = Object.keys(held.declared).length === 0 && held.embedded.length === 0 ? null : { references: held.declared, embedded: held.embedded };
    setNote(undefined);
    // A Save while the last write is still open sends nothing new, so its text is not the one sent.
    if (startsNew(writes!, w)) {
      act({ kind: "send" });
      if (entry === undefined) claim(name);
    }
    send({ method: "PUT", path, ifMatch: m, ingests: true, resource: `/drafts/${draft.id}`, body: { ...scopeMember(shared), ...contractMember(shared, madeFor, revision), ...baseMember(named.base), ...adoptedMember(shared, named.adopted), layer: held.layer, document: held.document, marks: lines.length === 0 ? null : lines, declarations }, settled, released: releasedSent(act) });
  };
  const remove = () => {
    const m = ifMatch();
    const refusal = sendRefusal(waits, conflict, shown);
    if (refusal !== undefined) return setNote(refusal);
    if (m === undefined) return setNote(NO_ETAG);
    if (!named.ready) return setNote(named.why);
    // Once done, the removal is saved: the text still shown is unsaved until a Save stores it (H8).
    if (startsNew(writes!, w)) act({ kind: "send", removes: true });
    send({ method: "DELETE", path: `${path}${removalQuery(shared, named.base)}`, ifMatch: m, resource: `/drafts/${draft.id}`, body: undefined, settled, released: releasedSent(act) });
  };
  // Whether the entry left the draft, for a revert whose reads answer later.
  const left = useRef(gone);
  left.current = gone;
  // The reducer applies the base text only if nothing changed the text or the conflict since the
  // click (sweep).
  const revert = async () => {
    const at = version;
    if (!mayRevert(conflict)) return setNote(NOT_REVERTED);
    if (entry?.head == null) return setNote("No base: this fragment is new in the draft.");
    const f = await read<Fragment>(`/fragments/${enc(entry.head)}`);
    if (f?.kind !== "ok") return setNote("The fragment's head could not be read.");
    if (f.data.revision === null) return setNote("No base text: the fragment's head is removed.");
    if (f.data.headRevision !== entry.base) return setNote(`No base text to restore: the published text changed since this entry's base.`);
    const r = await read<Revision>(`/fragment-revisions/${enc(f.data.revision)}`);
    if (r?.kind !== "ok") return setNote("The base revision could not be read.");
    // The text of a pane whose entry left is read-only.
    if (left.current) return;
    act({ kind: "revert", at,text: fromRevision(r.data), note: `The base text (${revisionWords(r.data.number)}) is in the editor, not saved. Save writes it as a new revision of this entry; the entry stays in the draft.` });
  };
  const marksSent = sent?.text?.marks ?? sent?.marks;
  const goTo = async () => {
    const p = o?.kind === "refused" ? o.problem : null;
    if (p === null) return;
    let spot: Spot | undefined;
    let into = text.current;
    // A path the refusal names: a position in the text that was sent.
    let path: string | undefined;
    if (typeof p["reference"] === "string") spot = spotOfReference(held.document, p["reference"], held.embedded);
    else if (typeof p["position"] === "number") {
      into = marks.current;
      spot = spotOfMark(marksSent ?? held.marks, held.marks, p["position"]);
    } else if (Array.isArray(p["paths"]) && typeof p["paths"][0] === "string") {
      path = p["paths"][0];
      spot = await spotOfPath(held.document, path);
    }
    // The form shows no text area: the focus goes to what shows the place. Where the form has none, the text opens, and the place
    // is selected once it is drawn.
    if (into === null) {
      // A path counts rows and documents, so in a changed text it can name another one: nothing moves. A reference is a name.
      const at = path !== undefined ? pathAt(path) : spot && pathOfOffset(held.document, spot.start);
      const changed = sent?.text === undefined ? sent?.changed === true : held.document !== sent.text.document;
      if (path !== undefined && at !== undefined && changed) return setNote(TEXT_CHANGED);
      // A path that names no node of the text has no place, though an Other settings row or a hidden field stands above it.
      const place = at !== undefined && spot !== undefined && parsed?.state === "fields" ? parsed.place?.(at.doc, at.tokens) : undefined;
      if (place !== undefined && focusPlace(places.current, place)) return setNote();
      setAsText(true);
      return setGo(selection(spot));
    }
    into.focus();
    // No spot selects nothing: an earlier selection would point at an unrelated field (W4).
    const at = selection(spot);
    into.setSelectionRange(at.start, at.end);
  };
  // Nothing to show or copy into once the entry left the draft: "Show their change" would replace the typed text.
  const conflictView = (role?: "alert") => !gone && conflict !== undefined && (
    <>
      <Conflict what="draft" role={role} onShow={() => {
        if (conflict.awaits === true) retry((x) => x + 1);
        act({ kind: "show" });
        seeChange();
      }} />
      {entry !== undefined && conflict.revision === draft.revision && (
        <div>
          <label>Their text <textarea readOnly value={entry.document ?? "(removed)"} rows={8} cols={60} {...NO_ASSIST} /></label>
          <label>Your text <textarea readOnly value={conflict.mine.document} rows={8} cols={60} {...NO_ASSIST} /></label>
        </div>
      )}
      <button type="button" onClick={() => { act({ kind: "copy" }); setCopied((n) => n + 1); }} disabled={conflict.phase !== "theirs" || conflict.awaits === true || waits || conflict.revision !== draft.revision}>
        Copy my text into the new revision
      </button>
    </>
  );
  const refs = rows(held.document, held.declared, held.embedded);
  const used = references(held.document, held.embedded);
  const declare = (ref: string, r: Declared[string] | undefined) => {
    const next = { ...held.declared };
    if (r === undefined) delete next[ref];
    else next[ref] = r;
    hold({ ...held, declared: next });
  };
  return (
    <section className="editor" aria-label={`Fragment ${called || "(new)"}`}>
      <h3>Fragment {entry === undefined && !gone ? <label>name <input value={name} onChange={(e) => setName(e.target.value)} readOnly={initial !== undefined} autoComplete="off" required /></label> : called}{shared && ` (${SHARED_LIBRARY})`}</h3>
      {gone ? <EntryGone noun="fragment" /> : openedHeld && <p>{DRAFT_HOLDS_TEXT}</p>}
      <p className="help" data-testid="who-gets-fragment">{WHO_GETS_A_FRAGMENT}</p>
      {shownFor !== undefined && !gone && (
        <p className="help" data-testid="made-for">
          {typeof clusterContract === "string" && clusterContract !== shownFor ? madeForOther(shownFor, clusterContract) : madeForWords(shownFor)}
        </p>
      )}
      <p>
        <label>Layer:{" "}
          <select value={held.layer} onChange={(e) => hold({ ...held, layer: e.target.value })} disabled={!editable} aria-describedby={`${layerHelp}-sentence ${layerHelp}-use`}>
            {LAYERS.map((l) => <option key={l}>{l}</option>)}
          </select>
        </label>{" "}
        {entry !== undefined ? change(entry) : !gone && "new"}{!same(held, saved) && " (unsaved)"}
      </p>
      <p className="help" id={`${layerHelp}-sentence`} data-testid="layer-sentence">{LAYER_SENTENCE}</p>
      <p className="help" id={`${layerHelp}-use`} data-testid="layer-use">{Object.hasOwn(LAYER_USE, held.layer) ? LAYER_USE[held.layer as keyof typeof LAYER_USE] : ""}</p>
      {entry?.revision === null && <Status>Removed in this draft.</Status>}
      {waits && (failed
        ? <p><button type="button" onClick={() => retry((x) => x + 1)}>Read the entry again</button></p>
        : <Status>Reading the entry's text.</Status>)}
      {/* Their text showed before the entry left: the person's own text and marks, kept aside, are in no other field. */}
      {gone && conflict?.phase === "theirs" && (
        <>
          <p><label>Your text <textarea readOnly value={conflict.mine.document} rows={8} cols={60} {...NO_ASSIST} /></label></p>
          {conflict.mine.marks !== "" && <p><label>Your marks <textarea readOnly value={conflict.mine.marks} rows={3} cols={80} {...NO_ASSIST} /></label></p>}
        </>
      )}
      {(hasForm || kinds !== undefined) && !gone && <p><button type="button" className="outline" onClick={() => setAsText((t) => !t)}>{form || starting ? "Edit as text" : "Edit as fields"}</button></p>}
      {form ? (
        <>
          <p data-testid="form-secret-note">{FORM_SECRET_NOTE}</p>
          <ConfigFields docs={docs} label={`Fields of fragment ${called || "(new)"}`} ref={region} change={edited} rows={rowsEdited} secrets={secrets} add={added} places={places.current} disabled={!editable} />
        </>
      ) : !starting && (
        <>
          {why !== undefined && <p data-testid="no-form">{why}</p>}
          <p><label>Document <textarea ref={text} value={held.document} onChange={(e) => { setAsText(true); hold({ ...held, document: e.target.value }); }} readOnly={!editable} rows={16} cols={80} {...NO_ASSIST} /></label></p>
        </>
      )}
      {/* One place for the chooser, so that what its fields hold stays, disabled, where the entry leaves and the text shows.
          The key starts it anew as the fragment gains its first document or loses its last. */}
      {kinds !== undefined && !asText && <NewDocument key={hasForm ? "more" : "first"} what={what} kinds={kinds} contract={contractOf} cluster={draft.cluster} ownVersion={madeFor !== undefined} shared={shared} secrets={secrets} disabled={!editable} first={!hasForm} onAdd={addRead} onText={() => setAsText(true)} />}
      <p><label>Marks, one path per line <textarea ref={marks} value={held.marks} onChange={(e) => hold({ ...held, marks: e.target.value })} readOnly={!editable} rows={3} cols={80} {...NO_ASSIST} /></label></p>
      {unconfirmed.length > 0 && (
        <div role="group" aria-label="Marks to confirm" data-testid="marks-unconfirmed">
          <p>A form edit took these marks out of the marks above, because the page cannot tell that they still name the row they were set on. Save waits until each is decided.</p>
          <ul>
            {unconfirmed.map((u) => (
              <li key={u.line}>
                <code>{u.line}</code> {u.why === "removed" ? "Its row was removed." : "The page cannot tell which row it names now."}{" "}
                {u.why === "unclear" && <button type="button" disabled={!editable} onClick={() => decide(u, true)}>Keep mark</button>}{" "}
                <button type="button" disabled={!editable} onClick={() => decide(u, false)}>Remove mark</button>
              </li>
            ))}
          </ul>
        </div>
      )}
      <h4>References in this document</h4>
      {refs.length === 0 ? <p>None.</p> : (
        <Scroll label="References in this document">
          <thead><tr>{["Reference", "Kind", "Version", "Encoding", "State"].map((h) => <th key={h} scope="col">{h}</th>)}</tr></thead>
          <tbody>{refs.map((ref) => <ReferenceRow key={ref} name={ref} declared={declaredOf(held.declared, ref)} used={used.includes(ref)} set={(r) => declare(ref, r)} open={editable} />)}</tbody>
        </Scroll>
      )}
      <EmbeddedList embedded={held.embedded} set={(embedded) => hold({ ...held, embedded })} open={editable} />
      {open && !gone && held.document !== "" && <Unmarked document={held.document} marks={held.marks} listed={parsed?.state === "fields" ? parsed.listed : undefined} shared={shared} mark={mark} disabled={!editable} />}
      {open && entry !== undefined && shared && <p data-testid="shared-sentence">{SHARED_SAVE_SENTENCE}{entry.revision !== null && ` ${SHARED_REMOVE_SENTENCE}`}</p>}
      {open && !gone && shared && name !== "" && <FollowedNow sentence={followedSentence("fragment", called, published)} />}
      {open && published.state === "failed" && <p><button type="button" onClick={() => setRereads((x) => x + 1)}>{READ_PUBLISHED_AGAIN}</button></p>}
      {open && named.ready && named.view !== undefined && (
        <PublishedView noun="fragment" called={called} why={named.view} published={publishedText !== undefined} same={publishedText !== undefined && same({ ...held, marks: "", unconfirmed: [] }, publishedText)}>
          {publishedText !== undefined && (
            <>
              <p>Layer: {safeWord(publishedText.layer)}</p>
              <label>Published text <textarea readOnly value={publishedText.document} rows={8} cols={60} {...NO_ASSIST} /></label>
              <PublishedDeclarations held={publishedText} />
            </>
          )}
        </PublishedView>
      )}
      {open && !gone && (
        <p>
          <Action label="Save" needs={["author"]} scope={scope} onClick={save} busy={w !== undefined && w.outcome === undefined} />{" "}
          <Action label="Revert to base" needs={["author"]} scope={{ cluster: draft.cluster }} onClick={() => void revert()} />{" "}
          {entry !== undefined && entry.revision !== null && <Action label="Remove" needs={["author"]} scope={scope} onClick={remove} />}
        </p>
      )}
      {note !== undefined && <Status testid="editor-note">{note}</Status>}
      {/* A conflict a done write kept stays shown, with its Copy my text. */}
      {!(o?.kind === "refused" && o.status === 412) && conflictView()}
      <div ref={answer} tabIndex={-1} data-testid="fragment-write">
        <WriteResult w={w} conflict={conflictView("alert") || undefined} goTo={() => void goTo()} marks={marksSent ?? ""} done={() => `Fragment ${called} ${w?.spec.method === "DELETE" ? "removed from" : "saved in"} draft ${draftCalled(draft)}.`} />
      </div>
    </section>
  );
}

function ReferenceRow({ name, declared, used, set, open }: { name: string; declared: Declared[string] | undefined; used: boolean; set: (r: Declared[string] | undefined) => void; open: boolean }) {
  const value = declared ?? { kind: "string" as const, version: 1 };
  return (
    <tr>
      <th scope="row">{name}</th>
      <td><KindSelect label={`Kind of ${name}`} value={value} set={set} disabled={!open} /></td>
      <td><VersionInput label={`Version of ${name}`} value={value} set={set} disabled={!open} /></td>
      <td><EncodingSelect label={`Encoding of ${name}`} value={value} set={set} disabled={!open} /></td>
      <td>
        {declared === undefined ? "carried, not declared" : used ? "declared" : "declared, not in the document"}{" "}
        {open && (declared === undefined ? <button type="button" onClick={() => set(value)}>Declare</button> : <button type="button" onClick={() => set(undefined)}>Undeclare</button>)}
      </td>
    </tr>
  );
}

/** The published fragment's declarations, beside its text: a Save names the published revision, so a change to a
 *  version, an encoding or an embedded document has to show too. */
function PublishedDeclarations({ held }: { held: Held }) {
  const names = Object.keys(held.declared).sort();
  return (
    <>
      <h5>Published references</h5>
      {names.length === 0 ? <p>None.</p> : (
        <ul aria-label="Published references">
          {names.map((n) => {
            const d = declaredOf(held.declared, n);
            return d === undefined ? null : <li key={n}>{safeText(n)}: {safeWord(d.kind)}{d.version !== undefined && `, version ${d.version}`}{d.encoding !== undefined && `, ${safeWord(d.encoding)}`}</li>;
          })}
        </ul>
      )}
      <h5>Published embedded documents</h5>
      {held.embedded.length === 0 ? <p>None.</p> : (
        <ul aria-label="Published embedded documents">
          {held.embedded.map((e, i) => <li key={i}>{safeText(e.path)} ({safeWord(e.format)})</li>)}
        </ul>
      )}
    </>
  );
}

function EmbeddedList({ embedded, set, open }: { embedded: Embedded[]; set: (e: Embedded[]) => void; open: boolean }) {
  const put = (i: number, e: Embedded | undefined) => set(e === undefined ? embedded.filter((_, j) => j !== i) : embedded.map((x, j) => (j === i ? e : x)));
  return (
    <>
      <h4>Embedded documents</h4>
      {embedded.length === 0 && <p>None.</p>}
      <ul aria-label="Embedded documents">
        {embedded.map((e, i) => (
          <li key={i}>
            <label>Path <input value={e.path} readOnly={!open} onChange={(x) => put(i, { ...e, path: x.target.value })} autoComplete="off" /></label>{" "}
            <select aria-label="Format" value={e.format} disabled={!open} onChange={(x) => put(i, { ...e, format: x.target.value as Embedded["format"] })}>
              <option>yaml</option><option>json</option>
            </select>{" "}
            {open && <button type="button" onClick={() => put(i, undefined)}>Remove</button>}
          </li>
        ))}
      </ul>
      {open && <button type="button" onClick={() => set([...embedded, { path: "", format: "yaml" }])}>Add embedded document</button>}
    </>
  );
}
