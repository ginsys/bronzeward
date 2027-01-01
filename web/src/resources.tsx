// The read-only lists and items besides the machines (#334): sources and their revisions,
// releases, plans, operations, acts and dependencies with their releases and alerts. Every
// resource has its path (B3) and every identifier links to its view where it has one. An operation's
// timeline is operation.tsx, a machine's drift page is drift.tsx.

import { Fragment as Group, type ReactNode, useCallback, useEffect, useReducer, useRef, useState } from "react";
import type { components } from "./api/v1";
import { applyId, applyPath } from "./apply.ts";
import { ApplyForm } from "./apply.tsx";
import { ApprovalRecord, ApproveControl, RevocationReason, RevokeControl, StartControl } from "./approval.tsx";
import { Change } from "./change.tsx";
import { BaseDocument } from "./claim.tsx";
import { ThinImport } from "./thin.tsx";
import { CreateDraft, DraftItem, Drafts } from "./drafts.tsx";
import { ReleaseItem, ReleaseList } from "./release-page.tsx";

export { ReleaseItem };
import { draftRoute, pageKey } from "./draft-paths.ts";
import { LibraryFragment, NewFragment } from "./library-fragment.tsx";
import { LibraryProfile, NewProfile } from "./library-profile.tsx";
import { LibraryLists } from "./library.tsx";
import { StartChange } from "./start-change.tsx";
import { DriftItem, driftId } from "./drift.tsx";
import { RecoveryOperation, recoveryOperationId } from "./recovery-operation.tsx";
import { CancelPlan, FrozenLine, PlanNew, PlanState, PROPOSED, takeFresh } from "./plan.tsx";
import { ApprovedBy, Baseline, Closing, FollowOperation, OperationScope, PlanBadge, PlanBar, PlanTable, WhatHappened } from "./plan-page.tsx";
import { RequestRef, storedProblem } from "./problems.tsx";
import { PublishDraft } from "./publish.tsx";
import { AddCluster, RecordMachine } from "./forms.tsx";
import { OnboardCluster } from "./onboard.tsx";
import { HideCopy } from "./hidden.tsx";
import { Approvals } from "./approvals.tsx";
import { DeletionItem, DeletionList } from "./deletions.tsx";
import { GrantItem, GrantList, GrantNew } from "./grants.tsx";
import { IngestionItem, StartImport } from "./imports.tsx";
import { EmptyList, Head, Id, type Listed, More, NoIdentifiers, Ref, Scroll, useItem, useList, usePending, useReads } from "./list.tsx";
import { Who } from "./principals.tsx";
import { principalId } from "./principals.ts";
import { RecordFields } from "./record-fields.tsx";
import { MachineItem } from "./machine.tsx";
import { ClusterItem } from "./cluster-page.tsx";
import { MachineConfigurationPage } from "./configuration-machine.tsx";
import { configurationId, ConfigurationPage } from "./configuration.tsx";
import { ChangesPage } from "./changes.tsx";
import { changesId } from "./changes.ts";
import { Clusters } from "./cluster-list.tsx";
import { Filter, Machines } from "./machines.tsx";
import { OperationTimeline } from "./operation.tsx";
import { RecoveryConsole } from "./recovery.tsx";
import { ReviewItem, reviewIds, reviewPath } from "./review.tsx";
import { ruleListId, ruleNewId } from "./rule-paths.ts";
import { RuleNew } from "./rule-new.tsx";
import { RuleItem, RuleList } from "./rules.tsx";
import { proposalsId } from "./proposal-paths.ts";
import { ProposalsPage } from "./proposals.tsx";
import { scopeWords, SharedClusters } from "./shared.tsx";
import { Action } from "./shell.tsx";
import { Status, when } from "./states.tsx";
import { startedBy } from "./operation-words.ts";
import { safeText, safeWord } from "./safe.ts";
import { actWords, alertSentence, assignmentName, dependencyName, importedConfiguration, importedConfigurationTitle, operationTitle, savedTitle } from "./titles.ts";
import { ClusterLink, type Held, MachineById, Named, OperationHeading, OperationRef, PlanHeading, ReleaseHeading, ReleaseRef, RevisionNumber, useBody, useOperationTitle, useReleaseTitle, useMachineText, usePlanTitle } from "./titles.tsx";
import { firstSentence, ListHead, Note, PageHead, Panel } from "./layout.tsx";
import { nextCell } from "./import-state.ts";
import { VersionsPage, versionsRoute } from "./versions.tsx";
import { inCluster, inSection, MachineWhere, objectLink } from "./where.tsx";
import {
  AUDIT_NOTE, BUILT_FROM, CHANGES_NOTE, DEPENDENCIES_NOTE, DEPENDENCY_NOTE, DIFFERS_IN_FORM_ONLY, DRAFTS_AND_RELEASES, LIBRARY, IMPORTED_NOTE, IMPORTS_NOTE, OPEN_A_MACHINE, OPERATION_NOTE, OPERATIONS_NOTE, PLAN_NOTE,
  NAME_NOT_SHOWN, NO_ACTS, NO_DEPENDENCIES, NO_OPERATIONS, noSources, PLANS_NOTE, PLANS_NOTE_END, RELEASE_NOTE, revisionNote, revisionWords, SOURCES_NOTE, sourceNote, THE_MACHINE, versionWords, VIA_WORDS,
  SANITIZED_NOTICE,
} from "./words.ts";

type S = components["schemas"];
type Col<T> = readonly [string, (t: T) => ReactNode];

// The filter values each list route accepts.
export const PLAN_STATES = ["proposed", "approved", "committed", "revoked", "cancelled", "expired"];
export const OPERATION_STATES = ["queued", "running", "succeeded", "failed", "committed", "sending", "verifying", "completed", "rejected", "cancelled", "unresolved"];
export const OPERATION_KINDS = ["publish", "ingest", "apply-config", "adopt"];
export const INGESTION_STATES = ["held", "paused", "resumed", "released", "abandoned"];
export const DEPENDENCY_CLASSES = ["retained", "unknown", "blocked", "lost"];
const choices = (values: string[]) => values.map((v) => [v, v] as const);

export function Rows<T>({ label, cols, items, keyOf }: { label: string; cols: readonly Col<T>[]; items: readonly T[]; keyOf: (t: T) => string }) {
  return (
    <Scroll label={label}>
      <Head cols={cols.map(([h]) => h)} />
      <tbody>
        {items.map((t) => (
          <tr key={keyOf(t)}>{cols.map(([h, cell], i) => (i === 0 ? <th key={h} scope="row">{cell(t)}</th> : <td key={h}>{cell(t)}</td>))}</tr>
        ))}
      </tbody>
    </Scroll>
  );
}

const byId = (t: unknown) => (t as { id: string }).id;

// A list read a page at a time, with its empty text and, above the table, what the last page adds.
// `secondary` draws Show more as the outline button, for a page whose one filled button is its own (the console layout, §2.3).
function ListOf<T>({ label, path, query = "", cols, empty, keyOf = byId, head, secondary = false }: {
  label: string; path: string; query?: string; cols: readonly Col<T>[]; empty: ReactNode; keyOf?: (t: T) => string; head?: (l: Listed<T>) => ReactNode; secondary?: boolean;
}) {
  const [list, more, busy] = useList<T>(path, query, false);
  const pending = usePending(list, label.toLowerCase());
  if (list.kind !== "ok") return pending;
  const { items } = list.data;
  return (
    <>
      {head?.(list.data)}
      {items.length === 0 && more === undefined ? <EmptyList list={list.data} text={empty} /> : (
        <><Rows label={label} cols={cols} items={items} keyOf={keyOf} /><More list={list.data} shown={items.length} more={more} busy={busy} secondary={secondary} /></>
      )}
    </>
  );
}

// `n` is bumped to read the item again.
// `head` draws the title as the console layout's page header (layout.tsx); a page that is not built to the blocks yet keeps its h2.
// `actions` are the page's header actions, and `lines` the lines under its title, drawn once the item is read.
// `where` is the page's line of links above the title (where.tsx), drawn once the item is read; `unread` is the line before that and when
// the read failed, which names only the section, because that does not depend on the item.
// `keeps` says by what was read whether it stays, under the reason, where a later read fails. A library entry's page asks
// for it, for the text a person types there: the library is read with a role on any one cluster (persistence and API §10.6),
// not only on the cluster a refusal is about.
function ItemOf<T>({ path, what, title, children, n, onSettled, head = false, actions, lines, where, unread, keeps }: { path: string; what: string; title: (t: T | undefined) => ReactNode; children: (t: T) => ReactNode; n?: number; onSettled?: () => void; head?: boolean; actions?: (t: T) => ReactNode; lines?: (t: T) => ReactNode; where?: (t: T) => ReactNode; unread?: ReactNode; keeps?: (t: T) => boolean }) {
  const item = useItem<T>(path, undefined, n, onSettled);
  const pending = usePending(item, what);
  const last = useRef<T>(undefined);
  if (item.kind === "ok") last.current = item.data;
  const t = item.kind === "ok" ? item.data : last.current !== undefined && keeps?.(last.current) === true ? last.current : undefined;
  const line = t === undefined ? unread : where?.(t);
  return <>{head ? <PageHead heading={title(t)} where={line} actions={t === undefined ? undefined : actions?.(t)}>{t === undefined ? undefined : lines?.(t)}</PageHead> : <>{line}<h2>{title(t)}</h2></>}{t === undefined ? pending : <>{pending}{children(t)}</>}</>;
}

type Row = readonly [string, ReactNode];
const Fields = ({ rows, children }: { rows: readonly Row[]; children?: ReactNode }) => <dl>{rows.map(([k, v]) => <Group key={k}><dt>{k}</dt><dd>{v}</dd></Group>)}{children}</dl>;
// Each object is shown by its title (A8 rule 6).
// A principal (an identity revoked, a grant's holder) by its name, as the actor column says it; a revision by its number.
const Subjectof = ({ id }: { id: string }) => (/^(frv|prv|asr)_/.test(id) ? <RevisionNumber id={id} /> : principalId(id) ? <Who id={id} /> : <Named id={id} />);
const Ids = ({ ids, none = "none" }: { ids: readonly string[] | null; none?: string }) =>
  ids === null || ids.length === 0 ? none : ids.map((id, i) => <Group key={id}>{i > 0 && ", "}<Subjectof id={id} /></Group>);
export const by = (c: { principal: string; role: string } | null) => (c === null ? "none" : <><Who id={c.principal} /> ({safeWord(c.role)})</>);
// Who started an operation (client contracts A10): the principal that made the request, or for an apply or an
// adoption, which the controller creates itself, the controller, the plan it committed and who created that plan.
export function StartedBy({ o }: { o: S["OperationBody"] }) {
  const planId = o.createdBy === null && (o.kind === "apply-config" || o.kind === "adopt") ? o.subject?.plan : undefined;
  const plan = useBody<S["PlanBody"]>(planId === undefined ? undefined : `/plans/${encodeURIComponent(planId)}`);
  const title = usePlanTitle(planId);
  const s = startedBy(o.kind, o.createdBy, planId === undefined ? undefined : { plan: planId, creator: plan?.createdBy });
  if ("person" in s) return by(s.person);
  if ("none" in s) return "none";
  return (
    <>
      {s.controller}
      {s.plan !== undefined && <> <Ref to={`/plans/${encodeURIComponent(s.plan)}`}>{title}</Ref></>}
      {s.creator !== undefined && <> (created by {by(s.creator)})</>}
    </>
  );
}
const cap = (s: string) => s[0]!.toUpperCase() + s.slice(1);
export const seconds = (n: number | null) => (n === null ? "none" : n % 60 === 0 && n > 0 ? `${n / 60} min` : `${n} s`);

// The page's filters live in its query (B3); setting or clearing one is a navigation.
function useFilters(base: string, query: string, go: (to: string) => void) {
  const q = new URLSearchParams(query);
  const set = (k: string, v: string) => {
    const n = new URLSearchParams(query);
    if (v === "") n.delete(k);
    else n.set(k, v);
    go(n.size > 0 ? `${base}?${n}` : base);
  };
  // The query sent to the server: only the filters its list takes.
  const sent = (keys: string[]) => new URLSearchParams([...q].filter(([k]) => keys.includes(k))).toString();
  return { q, set, sent };
}

// A filter set by a link from another view, such as a machine's plans, with the way to clear it.
// Clearing it removes its button, so focus first moves on to the page's next control: a filter
// change keeps focus on the filters (WCAG 2.4.3).
function Pinned({ label, id, clear }: { label: string; id: string | null; clear: () => void }) {
  const own = useRef<HTMLParagraphElement>(null);
  if (id === null) return null;
  const all = () => {
    nextControl(own.current)?.focus();
    clear();
  };
  return <p ref={own}>{label} <Named id={id} /> <button type="button" onClick={all}>Show all</button></p>;
}

// The first control after `from` and outside it, else the page.
function nextControl(from: HTMLElement | null): HTMLElement | null {
  const page = from?.closest<HTMLElement>("main") ?? null;
  if (from === null || page === null) return null;
  const controls = [...page.querySelectorAll<HTMLElement>("a[href], button, input, select, textarea")];
  return controls.find((c) => !from.contains(c) && (from.compareDocumentPosition(c) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0) ?? page;
}

const CREATED: Col<{ createdAt: string }> = ["Created", (t) => when(t.createdAt)];
// A record's cluster; a shared fragment or profile has none (null).
const Owner = ({ cluster }: { cluster: string | null }) => (cluster === null ? <>shared library</> : <ClusterLink id={cluster} />);
const CLUSTER: Col<{ cluster: string | null }> = ["Cluster", (t) => <Owner cluster={t.cluster} />];
// A head's current revision, null once the head is removed.
const CURRENT: Col<{ revision: string | null; revisionNumber: number | null }> = ["Current revision", (t) => <Id id={t.revision} none="removed" text={revisionWords(t.revisionNumber)} />];
const named = (kind: string): Col<{ id: string; name: string }> => [cap(kind), (t) => <Ref to={`/${kind}s/${t.id}`}>{t.name}</Ref>];

export const FRAGMENTS: readonly Col<S["FragmentBody"]>[] = [named("fragment"), CLUSTER, ["Scope", (f) => scopeWords(f.scope)], ["Layer", (f) => f.layer], CURRENT, CREATED];
export const PROFILES: readonly Col<S["ProfileBody"]>[] = [named("profile"), CLUSTER, ["Scope", (p) => scopeWords(p.scope)], CURRENT, CREATED];
// A row's first column names the thing, "Assignment of cp1", and keeps the identifier as the link's title; the
// shortened identifier stands in until the machine is read.
function AssignmentName({ a }: { a: S["AssignmentBody"] }) {
  const machine = useMachineText(a.machine);
  return <Ref to={`/assignments/${encodeURIComponent(a.id)}`}>{machine === undefined ? "Assignment" : assignmentName(machine)}</Ref>;
}
function ImportName({ b }: { b: S["IngestionBody"] }) {
  const machine = useMachineText(b.machine);
  return <Ref to={`/ingestions/${encodeURIComponent(b.id)}`}>{machine === undefined ? "Import" : operationTitle("ingest", { machine }) ?? "Import"}</Ref>;
}
const ASSIGNMENTS: readonly Col<S["AssignmentBody"]>[] = [["Assignment", (a) => <AssignmentName a={a} />], CLUSTER, ["Machine", (a) => <MachineById id={a.machine} />], CURRENT, CREATED];

// Never a colour alone: the class and its staleness are words.
export const klass = (d: { class: string | null; stale?: boolean }) => `${safeWord(d.class) ?? "none"}${d.stale === true ? " (stale: not observed recently)" : ""}`;
// A dependency's first column names it as its page's heading does (`dependencyName`); the link carries no identifier.
function DependencyName({ d }: { d: Pick<S["DependencyBody"], "id" | "object" | "version"> }) {
  return <Ref to={`/dependencies/${encodeURIComponent(d.id)}`}>{dependencyName(d)}</Ref>;
}
// What the outside thing is, in the list: its object (the version has its own column).
function DependencyObject({ d }: { d: Pick<S["DependencyBody"], "id" | "object"> }) {
  return <Ref to={`/dependencies/${encodeURIComponent(d.id)}`}>{safeName(d.object)}</Ref>;
}
// A release by its title, as a link with no identifier; "a release" until the title is read.
function ReleaseText({ id }: { id: string }) {
  const title = useReleaseTitle(id);
  return <Ref to={`/releases/${encodeURIComponent(id)}`}>{title ?? "a release"}</Ref>;
}
const MOST_RELEASES = 3;
// What needs a dependency: the releases of its first page, by title, the first few named and the rest counted.
function NeededBy({ id }: { id: string }) {
  const list = useBody<{ items?: S["DependencyReleaseBody"][]; next?: string }>(`/dependencies/${encodeURIComponent(id)}/releases`);
  if (list === undefined) return <>reading</>;
  if (list === null) return <>not read</>;
  const items = list.items ?? [];
  if (items.length === 0) return <>no release</>;
  return <>{items.slice(0, MOST_RELEASES).map((r, i) => <Group key={r.release}>{i > 0 && ", "}<ReleaseText id={r.release} /></Group>)}{items.length > MOST_RELEASES && ` and ${list.next === undefined ? "" : "at least "}${items.length - MOST_RELEASES} more`}{items.length <= MOST_RELEASES && list.next !== undefined && " and more"}</>;
}
const DEPENDENCIES: readonly Col<S["DependencyBody"]>[] = [
  ["What it is", (d) => <DependencyObject d={d} />], ["Kept in", (d) => safeName(d.provider)], ["Version", (d) => d.version],
  ["State", klass], ["Needed by", (d) => <NeededBy id={d.id} />],
];
// An alert is a sentence: its dependency named once, as the dependency's own page is headed ("This dependency" on that
// page), then what happened (alertSentence).
function AlertText({ a, own }: { a: S["AlertBody"]; own: boolean }) {
  const s = alertSentence(a);
  if (!s.subject) return <>{s.text}</>;
  const subject = a.dependency == null || a.object == null || a.version == null ? "A dependency" : own ? "This dependency" : <DependencyName d={{ id: a.dependency, object: a.object, version: a.version }} />;
  return <>{subject} {s.text}</>;
}
// A name reads "(name not shown)" and any other word "(not shown)" (safeWord).
const safeName = (s: string) => safeText(s) ?? NAME_NOT_SHOWN;
// The server's words reach the cells through the safe-text rule: a value with a control or bidirectional character is not shown.
const alertCols = (own: boolean): readonly Col<S["AlertBody"]>[] => [
  ["Alert", (a) => <AlertText a={a} own={own} />], ["Kind", (a) => safeWord(a.kind) ?? "none"], ["Class", klass], ["Reason", (a) => safeWord(a.reason) ?? "none"],
  ["Releases", (a) => (a.releases == null || a.releases.length === 0 ? "none" : a.releases.map((r, i) => <Group key={r}>{i > 0 && ", "}<ReleaseText id={r} /></Group>))], ["Recorded", (a) => when(a.recordedAt)],
];
const ALERTS = alertCols(false);
const OWN_ALERTS = alertCols(true);
const lastPass = (l: Listed<unknown>) => {
  const at = l.extra?.["lastPass"];
  return <p data-testid="last-pass">{typeof at === "string" ? `Last completed monitor pass: ${when(at)}.` : "No monitor pass has completed yet."}</p>;
};

// An empty list of fragments or profiles says why, and where one is added: an import makes an imported configuration
// per machine, never a fragment or a profile.
const NoSources = ({ kind }: { kind: "fragment" | "profile" }) => <>{noSources(kind)}</>;

// Edit on a fragment's, profile's or assignment's page (ginsys/bronzeward#1355): a removed one has no text to start from.
function EditSource({ kind, s, opened }: { kind: Kind; s: Source; opened: boolean }) {
  const machine = useMachineText("machine" in s ? s.machine : undefined);
  const what = "machine" in s ? `Change what ${machine ?? "a machine"} gets` : `Change ${kind} ${safeName(s.name)}`;
  // A library entry is saved on its own page, never here: no draft starts from it.
  const target = { kind, name: "machine" in s ? s.machine : s.name, shared: false };
  return s.revision === null || s.cluster === null ? null : <div className="start"><StartChange target={target} cluster={s.cluster} what={what} label="Edit" opened={opened} /></div>;
}
// The list's way to the same choice: the object's page, with the choice open.
const editColumn = <T extends { id: string; revision: string | null }>(kind: "fragment" | "profile"): Col<T> =>
  ["Edit", (s) => s.revision === null ? "removed" : <Ref to={`/${kind}s/${encodeURIComponent(s.id)}?edit=1`}>Edit</Ref>];

// The Library (ginsys/bronzeward#1732): the library's own lists, then what belongs to one cluster. Both lists are read whole,
// because one list answers both.
export function Sources() {
  const { go } = useReads();
  const [fragments] = useList<S["FragmentBody"]>("/fragments", "", true);
  const [profiles] = useList<S["ProfileBody"]>("/profiles", "", true);
  const waitFragments = usePending(fragments, "fragments");
  const waitProfiles = usePending(profiles, "profiles");
  return (
    <>
      <ListHead heading={LIBRARY} note={SOURCES_NOTE} />
      <div className="start">
        <Action label="New fragment" needs={["author"]} scope="installation" variant="secondary" onClick={() => go("/fragments/new")} />{" "}
        <Action label="New profile" needs={["author"]} scope="installation" variant="secondary" onClick={() => go("/profiles/new")} />
      </div>
      {fragments.kind !== "ok" || profiles.kind !== "ok" ? (waitFragments ?? waitProfiles) : (
        <>
          <LibraryLists fragments={fragments.data.items.filter((f) => f.cluster === null)} profiles={profiles.data.items.filter((p) => p.cluster === null)} />
          {/* Each panel's name differs from its table region's, so a screen reader never meets two regions of one name. */}
          <Panel title="Fragments of one cluster" label="The fragment list">
            <OneCluster label="Fragments of one cluster" list={fragments.data} cols={[...FRAGMENTS, editColumn("fragment")]} empty={<NoSources kind="fragment" />} />
          </Panel>
          <Panel title="Profiles of one cluster" label="The profile list">
            <OneCluster label="Profiles of one cluster" list={profiles.data} cols={[...PROFILES, editColumn("profile")]} empty={<NoSources kind="profile" />} />
          </Panel>
        </>
      )}
      <Panel title="Assignments" label="The assignment list">
        <ListOf label="Assignments" path="/assignments" cols={ASSIGNMENTS} empty="No assignment recorded yet in a cluster you may see." />
      </Panel>
    </>
  );
}

function OneCluster<T extends { id: string; cluster: string | null }>({ label, list, cols, empty }: { label: string; list: Listed<T>; cols: readonly Col<T>[]; empty: ReactNode }) {
  const items = list.items.filter((t) => t.cluster !== null);
  return items.length === 0 ? <EmptyList list={list} text={empty} /> : <Rows label={label} cols={cols} items={items} keyOf={byId} />;
}

// The Dependencies page (design console-pages §5.21): the secrets and keys outside Bronzeward that a release needs, and their alerts.
export function Dependencies({ query, go }: { query: string; go: (to: string) => void }) {
  const { q, set, sent } = useFilters("/dependencies", query, go);
  const cls = q.get("class") ?? "";
  return (
    <NoIdentifiers value>
      <ListHead heading="Dependencies" note={DEPENDENCIES_NOTE} />
      {/* Each panel's name differs from its table region's, so a screen reader never meets two regions of one name. */}
      <Panel title="Outside things a release needs" label="The dependency list">
        <div className="toolbar"><Filter label="State:" value={cls} options={choices(DEPENDENCY_CLASSES)} onChange={(v) => set("class", v)} /></div>
        <ListOf label="Dependencies" path="/dependencies" query={sent(["class"])} cols={DEPENDENCIES} head={lastPass}
          empty={cls === "" ? NO_DEPENDENCIES : "No dependency in this state."} />
      </Panel>
      <Panel title="Alerts" label="The dependency alert list">
        <ListOf label="Dependency alerts" path="/dependency-alerts" cols={ALERTS} empty="No alerts raised." />
      </Panel>
    </NoIdentifiers>
  );
}

type Source = S["FragmentBody"] | S["ProfileBody"] | S["AssignmentBody"];
type Revision = { id: string; number: number; author: string; createdAt: string };
const revisionCols = (words: typeof revisionWords, head: string): readonly Col<Revision>[] => [[head, (r) => <Id id={r.id} text={words(r.number)} />], ["Author", (r) => <Who id={r.author} />], CREATED];
export const REVISIONS = revisionCols(revisionWords, "Revision");
// A library entry's saved states are "versions" on its pages (ginsys/bronzeward#1732).
const VERSIONS = revisionCols(versionWords, "Version");
type Kind = "fragment" | "profile" | "assignment";
// Cluster, scope and layer say nothing about a library entry. A layer other than the widest still stands: until step 4 a
// machine's assignment picks a fragment under its layer.
const where = (s: { cluster: string | null; scope?: string; layer?: string }) =>
  s.cluster === null ? (s.layer === undefined || s.layer === "global" ? [] : [["Layer", s.layer] as const])
    : [["Cluster", <Owner cluster={s.cluster} />] as const, ...(s.scope === undefined ? [] : [["Scope", scopeWords(s.scope)] as const]), ...(s.layer === undefined ? [] : [["Layer", s.layer] as const])];

export function SourceItem({ kind, id, opened = false }: { kind: Kind; id: string; opened?: boolean | undefined }) {
  const path = `/${kind}s/${encodeURIComponent(id)}`;
  // Counts the saves made on this page: each one reads the item, its revisions and its adoptions again.
  const [saves, saved] = useState(0);
  return (
    <ItemOf<Source> n={saves} keeps={(s) => s.cluster === null}path={path} what={`the ${kind}`} head where={() => inSection("/sources")} unread={inSection("/sources")} title={(s) => s !== undefined && "name" in s ? `${cap(kind)} ${s.name}` : cap(kind)}>
      {(s) => {
        const library = s.cluster === null && kind !== "assignment";
        const [words, one, many] = library ? [versionWords, "version", "versions"] : [revisionWords, "revision", "revisions"];
        return (
          <>
            <Note line={firstSentence(sourceNote(kind, library))} parts={[sourceNote(kind, library)]} />
            {kind === "fragment" && s.cluster === null ? <LibraryFragment key={s.id} head={s as S["FragmentBody"]} onSaved={() => saved((n) => n + 1)} />
              : kind === "profile" && s.cluster === null ? <LibraryProfile key={s.id} head={s as S["ProfileBody"]} onSaved={() => saved((n) => n + 1)} />
              : <EditSource kind={kind} s={s} opened={opened} />}
            <Panel title="Details">
              <Fields rows={[
                ...where(s),
                ...("machine" in s ? [["Machine", <MachineById id={s.machine} />] as const] : []),
                [`Current ${one}`, <Id id={s.revision} none="removed" text={words(s.revisionNumber)} />], ["Created", when(s.createdAt)],
              ]} />
            </Panel>
            {s.cluster === null && (kind === "fragment" || kind === "profile") && <SharedClusters key={saves} kind={kind} head={s.id} />}
            {kind === "profile" && (
              <Panel title={`Documents of the current ${one}`}>
                {s.revision === null ? <p>No {one} yet.</p> : <CurrentDocuments key={s.revision} id={s.revision} words={s.cluster === null ? versionWords : revisionWords} />}
              </Panel>
            )}
            {/* Each panel's name differs from its table region's, so a screen reader never meets two regions of one name. */}
            <Panel title={cap(many)} label={`The ${one} list`}>
              <ListOf<Revision> key={saves} label={cap(many)} path={`${path}/revisions`} cols={library ? VERSIONS : REVISIONS} empty={`No ${many} recorded.`} />
            </Panel>
          </>
        );
      }}
    </ItemOf>
  );
}

// The configuration a profile pins (ginsys/bronzeward#997): each pinned fragment revision's name, layer and
// document, in the pinned order. A revision lists the identifiers it pins (the server refuses a repeat), so
// a row reads its own fragment revision once; one that fails shows its identifier and the reason, and the
// others still show. The text follows the fragment revision view's display rules (operator experience §9
// item 9): a text node in a `pre`, no copy or download, held by the row only. The first 20 rows read at
// once and a button reads the rest, so a profile of 256 pins never starts 256 reads together.
const PINNED_SHOWN = 20;

// The one display rule item 9 adds (ginsys/bronzeward#988): the text of a fragment revision is the server's
// sanitized text and can still hold a value nobody marked. A page shows this once above the text, a plain
// paragraph in the reading order and not a live region (it is part of the page, not an event), and each `pre`
// points at it with `aria-describedby`, so a reader who jumps straight to one document still hears it.
export { SANITIZED_NOTICE };
const NOTICE_ID = "sanitized-notice";
const SanitizedNotice = () => <p id={NOTICE_ID} data-testid="sanitized-notice">{SANITIZED_NOTICE}</p>;

// `words` is what the profile calls a saved state, for a pinned fragment that is not read.
function PinnedFragment({ id, words }: { id: string; words: typeof versionWords }) {
  const item = useItem<S["FragmentRevisionBody"]>(`/fragment-revisions/${encodeURIComponent(id)}`);
  const pending = usePending(item, words === versionWords ? "the fragment version" : "the fragment revision");
  const f = item.kind === "ok" ? item.data : undefined;
  return (
    <div data-testid="pinned-fragment">
      <h4>{f === undefined ? <Id id={id} text={words(undefined)} /> : f.cluster === null && f.layer === "global" ? f.name : `${f.name} (${f.layer})`}</h4>
      {f === undefined ? pending : <><p><Id id={id} text={cap((f.cluster === null ? versionWords : revisionWords)(f.number))} /></p><pre data-testid="fragment-document" aria-describedby={NOTICE_ID}>{f.document}</pre></>}
    </div>
  );
}

function PinnedFragments({ ids, words }: { ids: readonly string[]; words: typeof versionWords }) {
  const [all, setAll] = useState(false);
  const shown = all ? ids : ids.slice(0, PINNED_SHOWN);
  return (
    <>
      {ids.length === 0 ? <p>No fragments pinned.</p> : <SanitizedNotice />}
      {shown.map((id) => <PinnedFragment key={id} id={id} words={words} />)}
      {shown.length < ids.length && <p><button type="button" onClick={() => setAll(true)}>Show the remaining {ids.length - shown.length}</button></p>}
    </>
  );
}

// The profile page's own documents: those of its current revision, read here so the page that was opened shows them.
function CurrentDocuments({ id, words }: { id: string; words: typeof versionWords }) {
  const item = useItem<S["ProfileRevisionBody"]>(`/profile-revisions/${encodeURIComponent(id)}`);
  const pending = usePending(item, words === versionWords ? "the profile version" : "the profile revision");
  return item.kind === "ok" ? <PinnedFragments ids={item.data.fragments} words={words} /> : pending;
}

type AnyRevision = S["FragmentRevisionBody"] | S["ProfileRevisionBody"] | S["AssignmentRevisionBody"];
const REFERENCES: readonly Col<[string, S["Reference"]]>[] = [
  ["Reference", ([name]) => name], ["Kind", ([, r]) => r.kind], ["Version", ([, r]) => r.version], ["Encoding", ([, r]) => r.encoding ?? "none"],
];

// A revision is named by its number: "Fragment network-base revision 3, saved 21 Nov 2026, 14:02", and for an
// assignment, which has no name, "Assignment of cp1 revision 2, saved ...". The kind alone stands in until it is read.
function RevisionHeading({ kind, id, r }: { kind: Kind; id: string; r: AnyRevision | undefined }) {
  const machine = useMachineText(r !== undefined && "machine" in r ? r.machine : undefined);
  const name = r !== undefined && "name" in r ? safeText(r.name) : undefined;
  // Where the name (or the machine) is not safe or not read, the kind stands in for it: the number and the day are still known.
  const what = r === undefined ? undefined : "name" in r ? name === undefined ? cap(kind) : `${cap(kind)} ${name}` : machine === undefined ? cap(kind) : assignmentName(machine);
  return <>{r === undefined || what === undefined ? `${cap(kind)} revision` : savedTitle(`${what} ${(r.cluster === null ? versionWords : revisionWords)(r.number)}`, r.createdAt)}</>;
}

export function RevisionItem({ kind, id }: { kind: Kind; id: string }) {
  return (
    <ItemOf<AnyRevision> path={`/${kind}-revisions/${encodeURIComponent(id)}`} what={`the ${kind} revision`}
      head where={() => inSection("/sources")} unread={inSection("/sources")} title={(r) => <RevisionHeading kind={kind} id={id} r={r} />}>
      {(r) => (
        <>
          <Note line={firstSentence(revisionNote(kind, r.cluster === null))} parts={[revisionNote(kind, r.cluster === null)]} />
          <Panel title="Details">
            <Fields rows={[
              ...where(r),
              ...("machine" in r ? [["Machine", <MachineById id={r.machine} />] as const] : []),
              ...("profiles" in r ? [["Profiles", r.profiles.join(", ") || "none"] as const] : []),
              ...("fragments" in r && !Array.isArray(r.fragments)
                ? [["Fragments", Object.entries(r.fragments).map(([layer, names]) => `${layer}: ${names.join(", ")}`).join("; ") || "none"] as const] : []),
              ["Author", <Who id={r.author} />], ["Created", when(r.createdAt)],
            ]} />
          </Panel>
          {"fragments" in r && Array.isArray(r.fragments) && (
            <Panel title="Fragments">
              <PinnedFragments key={r.id} ids={r.fragments} words={r.cluster === null ? versionWords : revisionWords} />
            </Panel>
          )}
          {"document" in r && (
            <>
              <Panel title="Document">
                <SanitizedNotice />
                <pre data-testid="document" aria-describedby={NOTICE_ID}>{r.document}</pre>
              </Panel>
              <Panel title="Declared references" label="The declared reference list">
                {Object.keys(r.declarations.references).length === 0 ? <p>No references declared.</p>
                  : <Rows label="Declared references" cols={REFERENCES} items={Object.entries(r.declarations.references)} keyOf={([n]) => n} />}
                <p>Embedded documents: {r.declarations.embedded.map((e) => `${e.path} (${e.format})`).join(", ") || "none"}.</p>
              </Panel>
            </>
          )}
        </>
      )}
    </ItemOf>
  );
}

// What an import base revision holds, from the one read (persistence and API §9.2): its size and
// counts, never its document text, digests or reference names (choice §17.38). The operation that
// wrote it is not recorded on the revision, so none is shown.
export const ImportBaseRows = ({ r }: { r: S["ImportBaseSummary"] }) => (
  <Panel title="Details">
    <Fields rows={[
      ["Machine", <MachineById id={r.machine} />], ["Author", <Who id={r.author} />], ["Imported", when(r.createdAt)],
      ["Document size", `${r.documentBytes} bytes`], ["References", r.references], ["Embedded documents", r.embedded],
    ]} />
    <p>No digest is shown. The configuration is read on request and shows the names of the references it holds. Any author may read an import read from a machine; an import of a file only the author who imported it and reviewed it may read. Once a warden hides it, a reader also needs the warden role, which an admin holds.</p>
  </Panel>
);

// "Imported configuration of cp1, imported 21 Nov 2026, 14:02": an import base has no number, so the day tells two of
// one machine apart. Until the machine is read, the shortened identifier stands in.
function ImportBaseHeading({ id, r }: { id: string; r: S["ImportBaseSummary"] | undefined }) {
  const machine = useMachineText(r?.machine);
  return <>{r === undefined || machine === undefined ? importedConfiguration(undefined) : importedConfigurationTitle(machine, r.createdAt)}</>;
}

export const ImportBaseItem = ({ id }: { id: string }) => (
  <ItemOf<S["ImportBaseSummary"]> path={`/import-base-revisions/${encodeURIComponent(id)}`} what="the imported configuration"
    head where={(r) => <MachineWhere machine={r.machine} below />} unread={inSection("/machines")} title={(r) => <ImportBaseHeading id={id} r={r} />}>
    {(r) => <><Note line={firstSentence(IMPORTED_NOTE)} parts={[IMPORTED_NOTE]} /><ImportBaseRows r={r} /><BaseDocument id={r.id} machine={r.machine} below={(text) => <ThinImport id={r.id} machine={r.machine} text={text} />} /><HideCopy id={r.id} machine={r.machine} hidden={r.hidden} /></>}
  </ItemOf>
);

// The imports (#340): GET /ingestions filtered by state finds paused and lapsed imports (G10), and
// by machine, as a machine's page links them.
const INGESTIONS: readonly Col<S["IngestionBody"]>[] = [
  ["Import", (b) => <ImportName b={b} />], ["State", (b) => safeWord(b.state)], ["Machine", (b) => <MachineById id={b.machine} />], ["Draft", (b) => <Named id={b.draft} />],
  ["Staging", (b) => safeWord(b.mode)], ["Lease until", (b) => (b.state === "held" || b.state === "resumed" ? when(b.leaseUntil) : "none")],
  ["Expires", (b) => when(b.expiresAt)], CREATED, ["Next step", (b) => nextCell(b, Date.now())],
];

export function Imports({ query, go }: { query: string; go: (to: string) => void }) {
  const { q, set, sent } = useFilters("/ingestions", query, go);
  // An import started from a machine's list opens the form with that machine chosen, so it is judged on the machine's cluster
  // once read; an unfiltered list, or a read not answered yet, has no cluster.
  const pinned = q.get("machine");
  const cluster = useBody<S["MachineBody"]>(pinned === null || pinned === "" ? undefined : `/machines/${encodeURIComponent(pinned)}`)?.cluster ?? "";
  // The Next step cells read the clock when drawn: a lease or review time that passes moves a sentence, so the rows are drawn again.
  const [, tick] = useReducer((x: number) => x + 1, 0);
  useEffect(() => {
    const t = setInterval(tick, 15_000);
    return () => clearInterval(t);
  }, []);
  return (
    <>
      <ListHead heading="Imports" note={IMPORTS_NOTE}
        actions={<Action label="Start import" needs={["warden"]} scope={{ cluster }} onClick={() => go(q.has("machine") ? `/ingestions/new?machine=${q.get("machine")}` : "/ingestions/new")} />} />
      <Panel title="Imports" label="The import list">
        <div className="toolbar">
          <Pinned label="Machine" id={q.get("machine")} clear={() => set("machine", "")} />
          <Filter label="State:" value={q.get("state") ?? ""} options={choices(INGESTION_STATES)} onChange={(v) => set("state", v)} />
        </div>
        <ListOf label="Imports" path="/ingestions" query={sent(["state", "machine"])} cols={INGESTIONS} secondary
          empty={q.size === 0 ? "No imports recorded yet." : "No import matches this filter."} />
      </Panel>
    </>
  );
}

// The Drafts and releases page: drafts (#339) and the imports into them, then releases.
// The page's one filled button is Create draft, in the page header; the Imports line stays between the two lists, where the note says it is.
export function Changes() {
  const { go } = useReads();
  return (
    <>
      <ListHead heading={DRAFTS_AND_RELEASES} note={CHANGES_NOTE} actions={<Action label="Create draft" needs={["author"]} scope="anywhere" onClick={() => go("/drafts/new")} />} />
      <Panel title="Drafts" label="The draft list"><Drafts /></Panel>
      <p><Ref to="/ingestions">Imports</Ref>, of every machine.</p>
      <Panel title="Releases" label="The release list">
        <ReleaseList />
      </Panel>
    </>
  );
}

// What a release's source is, by name: "Assignment of cp1" for an assignment, a fragment's or a profile's name, else the
// identifier. The identifier is the link's title; the shortened one stands in until the source is read.
function SourceName({ kind, head }: { kind: string; head: string }) {
  const path = kind === "assignment" ? "assignments" : kind === "fragment" ? "fragments" : kind === "profile" ? "profiles" : undefined;
  const body = useBody<{ machine?: string; name?: string }>(path === undefined ? undefined : `/${path}/${encodeURIComponent(head)}`);
  const machine = useMachineText(kind === "assignment" ? body?.machine : undefined);
  const text = kind === "assignment" ? (machine === undefined ? undefined : assignmentName(machine)) : body?.name === undefined ? undefined : safeText(body.name);
  return <Id id={head} text={text} />;
}
// The revision a release was built from, by its number, which the source carries; its identifier is the title.
// A shared source with no revision is the cluster's adoption removed: the shared name may well remain.
export const NO_LONGER_FOLLOWED = "no longer followed by this cluster (shared library)";
function SourceRevision({ revision, number, shared }: { revision: string | null; number: number | null; shared: boolean }) {
  return <Id id={revision} none={shared ? NO_LONGER_FOLLOWED : "removed"} text={revisionWords(number)} />;
}
export const BUILT: readonly Col<S["ReleaseSourceBody"]>[] = [
  ["Kind", (s) => safeWord(s.kind)], ["Source", (s) => <SourceName kind={s.kind} head={s.head} />], ["Revision", (s) => <SourceRevision revision={s.revision} number={s.number} shared={s.headRevision === null} />],
];
function ApplyItem({ id }: { id: string }) {
  return (
    <ItemOf<S["ReleaseBody"]> path={`/releases/${encodeURIComponent(id)}`} what="the release" head where={(r) => inCluster(r.cluster, "/changes", objectLink(id))} unread={inSection("/changes")} title={() => <>Apply release <Named id={id} /></>}
      actions={(r) => <Ref to={`/releases/${encodeURIComponent(r.id)}`}>Back to the release</Ref>}>
      {(r) => <ApplyForm release={id} r={r} />}
    </ItemOf>
  );
}

// The groups of docs/design/console-pages.md §5.13 are plan-page.tsx's. A `state` in the address still reaches the server, and the
// line below says so and clears it.
export function Plans({ query, go }: { query: string; go: (to: string) => void }) {
  const { q, set, sent } = useFilters("/plans", query, go);
  const state = q.get("state");
  return (
    <>
      <ListHead heading="Plans" note={PLANS_NOTE}> <Ref to="/machines">{OPEN_A_MACHINE}</Ref> {PLANS_NOTE_END}</ListHead>
      <Panel title="Plans" label="The plan list">
        <div className="toolbar">
          <Pinned label="Machine" id={q.get("machine")} clear={() => set("machine", "")} />
          {state !== null && state !== "" && <p>State: {safeWord(state)} <button type="button" onClick={() => set("state", "")}>Show all</button></p>}
        </div>
        <PlanTable key={sent(["state", "machine"])} query={sent(["state", "machine"])} empty={q.size === 0 ? "No plan yet." : "No plan matches this filter."} />
      </Panel>
    </>
  );
}

export function PlanItem({ id }: { id: string }) {
  // The line that answers the creation this browser just sent, shown with the plan's first view only.
  const [proposed] = useState(() => takeFresh(id));
  const [n, setN] = useState(0);
  const reread = useCallback(() => setN((x) => x + 1), []);
  const [answers, setAnswers] = useState(0);
  const settled = useCallback(() => setAnswers((x) => x + 1), []);
  // An approved plan reads its machine itself (and again at each poll): its heading and target name the
  // machine from that body and ask the titles' store for nothing (A8 rule 2).
  // `null` is a read that answered with no body: the title then says "the machine" and survives (A8 rule 1).
  const [machine, setMachine] = useState<S["MachineBody"] | null>();
  // Stable: the approved plan's reads restart whenever this changes, and every body it reports is a new object.
  const onMachine = useCallback((m: S["MachineBody"] | null) => setMachine((was) => m ?? was ?? null), []);
  const held = (p: S["PlanBody"]): Held | undefined => (p.state === "approved" ? { body: machine === null ? null : machine?.id === p.machine ? machine : undefined } : undefined);
  return (
    <OperationScope>
    <ItemOf<S["PlanBody"]> path={`/plans/${encodeURIComponent(id)}`} what="the plan" n={n} onSettled={settled} head where={(p) => inCluster(p.cluster, "/plans")} unread={inSection("/plans")} title={(p) => (p === undefined ? "Plan" : <PlanHeading p={p} {...(held(p) !== undefined && { machine: held(p)! })} />)}
      lines={(p) => <PlanBadge p={p} />}>
      {(p) => {
        const { validation: v, dryRun, baseline } = p.evidence;
        return (
          <>
            <FollowOperation p={p} />
            <PlanBar p={p} machine={held(p)?.body} />
            {proposed && p.state === "proposed" && <Status testid="plan-proposed">{PROPOSED}</Status>}
            <PlanState p={p} reread={reread} answers={answers} onMachine={onMachine} />
            <FrozenLine p={p} machine={held(p)?.body} />
            <WhatHappened p={p} />
            <Panel title="What changes"><Change p={p} /></Panel>
            <ApproveControl p={p} reread={reread} />
            <StartControl p={p} reread={reread} />
            <Panel title="Checks">
              <Fields rows={[
                ["Validation", `${safeWord(v.result)} at ${v.at} (contract ${v.contract}, machinery ${v.machineryVersion}, Kubernetes ${v.kubernetesVersion}, ${safeWord(v.platformMode)})`],
                ["Dry run", dryRun.available ? "available" : `not available (${safeWord(dryRun.reason)})`],
                ...(baseline != null && (baseline.pendingConvergence || baseline.formOnly) ? [["Baseline", [baseline.pendingConvergence && !baseline.formOnly && "the release may differ from it", baseline.formOnly && DIFFERS_IN_FORM_ONLY.toLowerCase()].filter(Boolean).join("; ")] as const] : []),
              ]}>
                {baseline != null && <Baseline id={baseline.importBaseRevision} />}
              </Fields>
            </Panel>
            <Panel title="Details" actions={<Ref to={`/operations?plan=${p.id}`}>Operations of this plan</Ref>}>
              <Fields rows={[
                ["Expires", when(p.expiresAt)],
                ["Target", <>machine <MachineById id={p.machine} {...(held(p) !== undefined && { held: held(p)! })} />, cluster <ClusterLink id={p.cluster} />, route {safeWord(p.route)}</>],
                ["Operation", p.mode === null ? safeWord(p.operation) : `${safeWord(p.operation)}, mode ${safeWord(p.mode)}`],
                ...(typeof p.assignmentRevision === "string" ? [["Assignment", <><RevisionNumber id={p.assignmentRevision} /> of this machine's assignment</>] as const] : []),
                ["Release", <><Named id={p.release} /> (the machine's Desired when planned: <Named id={p.desiredRelease} />)</>],
                ["Limits", `transport ${seconds(p.transportDeadlineSeconds)}, verification ${seconds(p.verificationDeadlineSeconds)}, observation age ${seconds(p.maxObservationAgeSeconds)}, check validity ${seconds(p.checkValiditySeconds)}, attempts ${p.maxAttempts ?? "none"}, rollout limit ${p.rolloutLimit}`],
                ["Approval", <>policy {p.approvalPolicy}; <ApprovedBy p={p} /></>],
                // From the record, so that it reads the same after a reload and to another person (ginsys/bronzeward#1487).
                ...(p.applyStart != null ? [["Apply", <>started by <Who id={p.applyStart.startedBy.principal} /> ({safeWord(p.applyStart.startedBy.role)}), {when(p.applyStart.at)}</>] as const] : []),
                ["Created", <>{when(p.createdAt)} by {by(p.createdBy)}</>],
              ]} />
            </Panel>
            <ApprovalRecord p={p} />
            {p.state === "revoked" && <RevocationReason p={p} />}
            <Closing p={p}>
              <RevokeControl p={p} reread={reread} />
              {(p.state === "proposed" || p.state === "approved" || p.state === "committed") && <CancelPlan id={p.id} cluster={p.cluster} creator={p.createdBy?.principal} reread={reread} />}
            </Closing>
            <Note line={firstSentence(PLAN_NOTE)} parts={[PLAN_NOTE]} />
          </>
        );
      }}
    </ItemOf>
    </OperationScope>
  );
}

// A subject's machine, plan, draft and import are each shown by its name or title (A8 rule 6, A9).
const Subject = ({ s }: { s: S["OperationSubject"] | null }) =>
  <Ids ids={s === null ? null : [s.machine, s.plan, s.draft, s.ingestion].filter((x) => x !== undefined)} />;
// What an operation did is its title ("Apply of worker-1 to ..."), which names its machine, plan and release.
// The title can fail to build (a draft, plan or release not read): the kind then says what ran.
function OperationWhat({ o }: { o: S["OperationBody"] }) {
  const title = useOperationTitle(o);
  return <Ref to={`/operations/${encodeURIComponent(o.id)}`}>{title ?? `Operation: ${safeWord(o.kind)}`}</Ref>;
}
const OPERATIONS: readonly Col<S["OperationBody"]>[] = [
  ["What it did", (o) => <OperationWhat o={o} />], ["State", (o) => safeWord(o.state)], ["Started by", (o) => <StartedBy o={o} />], ["When", (o) => when(o.createdAt)],
];

export function Operations({ query, go }: { query: string; go: (to: string) => void }) {
  const { q, set, sent } = useFilters("/operations", query, go);
  return (
    <NoIdentifiers value>
      <ListHead heading="Operations" note={OPERATIONS_NOTE} />
      <Panel title="Operations" label="The operation list">
        <div className="toolbar">
          <Pinned label="Machine" id={q.get("machine")} clear={() => set("machine", "")} />
          <Pinned label="Plan" id={q.get("plan")} clear={() => set("plan", "")} />
          <Filter label="Kind:" value={q.get("kind") ?? ""} options={choices(OPERATION_KINDS)} onChange={(v) => set("kind", v)} />
          <Filter label="State:" value={q.get("state") ?? ""} options={choices(OPERATION_STATES)} onChange={(v) => set("state", v)} />
        </div>
        <ListOf label="Operations" path="/operations" query={sent(["plan", "machine", "state", "kind"])} cols={OPERATIONS}
          empty={q.size === 0 ? NO_OPERATIONS : "No operation matches this filter."} />
      </Panel>
    </NoIdentifiers>
  );
}

const ATTEMPTS: readonly Col<S["AttemptBody"]>[] = [
  ["Attempt", (a) => a.number], ["At", (a) => when(a.at)], ["Route", (a) => safeWord(a.route)], ["Controller", (a) => `${a.controller}, generation ${a.generation}`],
  ["Deadlines", (a) => `transport ${when(a.transportDeadline)}, verification ${when(a.verificationDeadline)}`],
  ["Response", (a) => (a.response === null ? "none" : `${safeWord(a.response.class)} ${a.response.code} at ${when(a.response.at)}`)],
  ["Accounted", (a) => (a.accounting === null ? "no" : `${a.accounting.basis} at ${when(a.accounting.at)}`)],
];
// An error that is a problem document (a publish or an import refusal, which carries a `type`), unlike an apply's error record
// with its cause and attempts. Its words are in the outcome line; the document itself is a reference for a bug report,
// closed until opened, so its identifiers are on the page only for a person who asks for the report.
const isProblem = (e: unknown): e is Record<string, unknown> => typeof e === "object" && e !== null && typeof (e as { type?: unknown }).type === "string";
function ProblemRef({ e }: { e: Record<string, unknown> }) {
  const { problem, status } = storedProblem(e);
  return <RequestRef problem={problem} status={status} document={e} />;
}

export function OperationItem({ id }: { id: string }) {
  // The timeline bumps `n` soon after events arrive, so the state and outcome follow the operation.
  const [n, setN] = useState(0);
  const reread = useCallback(() => setN((x) => x + 1), []);
  return (
    <NoIdentifiers value>
    <ItemOf<S["OperationBody"]> path={`/operations/${encodeURIComponent(id)}`} what="the operation" n={n} head where={() => inSection("/operations")} unread={inSection("/operations")}
      title={(o) => (o === undefined ? "Operation" : <OperationHeading o={o} />)}>
      {(o) => (
        <>
          <Note line={firstSentence(OPERATION_NOTE)} parts={[OPERATION_NOTE]} />
          <OperationTimeline id={id} o={o} reread={reread} />
          <Panel title="Details">
            <Fields rows={[
              ["Kind", safeWord(o.kind)], ["State", safeWord(o.state)], ["Subject", <Subject s={o.subject} />], ["Created", <>{when(o.createdAt)} by <StartedBy o={o} /></>],
              ["Result", o.result === null ? "none" : <RecordFields v={o.result} />],
              ...(isProblem(o.error) ? [] : ([["Error", o.error === null ? "none" : <RecordFields v={o.error} />]] as const)),
            ]} />
            {isProblem(o.error) && <ProblemRef e={o.error} />}
          </Panel>
          <Panel title="Attempts">
            {(o.attempts ?? []).length === 0 ? <p>No attempt recorded.</p>
              : <Rows label="Attempts" cols={ATTEMPTS} items={o.attempts ?? []} keyOf={(a) => a.id} />}
          </Panel>
        </>
      )}
    </ItemOf>
    </NoIdentifiers>
  );
}

// An act as a sentence of columns (design console-pages §5.22): when, who (with their role, else their kind), what was done, to what, and
// through which route. The act's own identifier and its request's are not shown.
export const ACTS: readonly Col<S["ActItem"]>[] = [
  ["When", (a) => when(a.at)], ["Who", (a) => <><Who id={a.principal} /> ({safeWord(a.role) ?? safeWord(a.principalKind)})</>],
  ["Did", (a) => actWords(a.action)], ["To", (a) => <Ids ids={a.subjects} none="nothing" />], ["Through", (a) => VIA_WORDS[a.via] ?? safeWord(a.via)],
];

export function Audit() {
  return (
    <NoIdentifiers value>
      <ListHead heading="Audit" note={AUDIT_NOTE} />
      <Panel title="Acts" label="The act list"><ListOf label="Acts" path="/acts" cols={ACTS} empty={NO_ACTS} /></Panel>
    </NoIdentifiers>
  );
}

const DEPENDENT: readonly Col<S["DependencyReleaseBody"]>[] = [
  ["Release", (r) => <ReleaseText id={r.release} />], CLUSTER, ["Published", (r) => when(r.publishedAt)],
  ["Records", (r) => r.records.map((x, i) => <Group key={`${x.machine}:${x.kind}`}>{i > 0 && ", "}<MachineById id={x.machine} /> {safeWord(x.kind)}</Group>)],
];

export function DependencyItem({ id }: { id: string }) {
  const path = `/dependencies/${encodeURIComponent(id)}`;
  return (
    <NoIdentifiers value>
    <ItemOf<S["DependencyBody"]> path={path} what="the dependency" head where={() => inSection("/dependencies")} unread={inSection("/dependencies")} title={(d) => (d === undefined ? "Dependency" : dependencyName(d))}>
      {(d) => (
        <>
          <Note line={firstSentence(DEPENDENCY_NOTE)} parts={[DEPENDENCY_NOTE]} />
          <Panel title="Details">
            <Fields rows={[
              ["Kept in", safeName(d.provider)], ["Object", safeName(d.object)], ["Version", d.version], ["Created", <span title={safeWord(d.created)}>{when(d.created)}</span>],
              ["Class", klass(d)], ["Reason", safeWord(d.reason) ?? "none"], ["First retained", when(d.firstRetainedAt)], ["Unknown since", when(d.unknownSince)],
              ["Observed from", when(d.observedFrom)], ["Recorded", when(d.recordedAt)],
            ]} />
          </Panel>
          {/* Each panel's name differs from its table region's, so a screen reader never meets two regions of one name. */}
          <Panel title="Releases that depend on it" label="The dependent release list">
            <ListOf label="Dependent releases" path={`${path}/releases`} cols={DEPENDENT} keyOf={(r) => r.release} empty="No release depends on it." />
          </Panel>
          <Panel title="Alerts" label="The alert list">
            <ListOf label="Alerts" path={`${path}/alerts`} cols={OWN_ALERTS} empty="No alerts raised for it." />
          </Panel>
        </>
      )}
    </ItemOf>
    </NoIdentifiers>
  );
}

// The view at a path (B3): a navigation page, or a resource's item at /<kind>/<id>. The root is
// the machine list, the hub of the journeys (§6). An identifier is never percent-encoded; one that
// is answers 404 once the view encodes it again.
export function view(path: string, query: string, go: (to: string) => void): ReactNode | undefined {
  const review = reviewIds(path);
  if (review !== undefined) return <ReviewItem key={path} release={review[0]} machine={review[1]} />;
  const apply = applyId(path);
  if (apply !== undefined) return <ApplyItem key={path} id={apply} />;
  const drift = driftId(path);
  if (drift !== undefined) return <DriftItem key={path} id={drift} />;
  const recovering = recoveryOperationId(path);
  if (recovering !== undefined) return <RecoveryOperation key={path} id={recovering} />;
  const writing = ruleNewId(path);
  if (writing !== undefined) return <RuleNew key={path} id={writing} />;
  const rules = ruleListId(path);
  if (rules !== undefined) return <RuleList key={path} id={rules} query={query} go={go} />;
  const versioned = versionsRoute(path);
  if (versioned !== undefined) return <VersionsPage key={path} {...versioned} />;
  const configured = configurationId(path);
  if (configured !== undefined) {
    const machine = new URLSearchParams(query).get("machine");
    return machine === null ? <ConfigurationPage key={configured} cluster={configured} query={query} /> : <MachineConfigurationPage key={configured} cluster={configured} machine={machine} />;
  }
  const changing = changesId(path);
  if (changing !== undefined) return <ChangesPage key={changing} cluster={changing} />;
  const sharing = proposalsId(path);
  if (sharing !== undefined) return <ProposalsPage key={path} id={sharing} />;
  // A draft's pages (ginsys/bronzeward#1542), keyed by the page's identity, which the leave guard compares too: a move to another page,
  // editor or draft keeps none of the last one's reads, ETag or editor text (ginsys/bronzeward#517 H2), and no other spelling of an
  // address remounts an editor without asking.
  const draft = draftRoute(path, query);
  if (draft !== undefined) return <DraftItem key={pageKey(draft.draft, draft.page)} id={draft.draft} page={draft.page} />;
  const [, kind, id] = /^\/([a-z-]+)(?:\/([^/]+))?$/.exec(path === "/" ? "/clusters" : path) ?? [];
  const source = /^(fragment|profile|assignment)s$/.exec(kind ?? "")?.[1] as Kind | undefined;
  const revision = /^(fragment|profile|assignment)-revisions$/.exec(kind ?? "")?.[1] as Kind | undefined;
  // No identifier is "new": every one starts with its type's prefix.
  if (id === "new" && kind === "clusters") return <AddCluster />;
  // A fragment name is never "new" either: the page that starts a shared fragment from a Talos version (ginsys/bronzeward#1543).
  if (id === "new" && kind === "fragments") return <NewFragment />;
  // Nor is a profile name in a path: the page that starts a library profile.
  if (id === "new" && kind === "profiles") return <NewProfile />;
  // Not an identifier either: every cluster's starts with cl_.
  if (id === "onboard" && kind === "clusters") return <OnboardCluster />;
  if (id === "new" && kind === "machines") return <RecordMachine query={query} />;
  if (id === "new" && kind === "drafts") return <CreateDraft query={query} />;
  if (id === "new" && kind === "ingestions") return <StartImport query={query} />;
  if (id === "new" && kind === "publications") return <PublishDraft query={query} />;
  if (id === "new" && kind === "plans") return <PlanNew query={query} />;
  if (id === "new" && kind === "grants") return <GrantNew />;
  if (id === undefined) {
    // /fragments, /profiles and /assignments open the page that lists all three (ginsys/bronzeward#1087); a filter there moves to /sources.
    const sources = () => <Sources />;
    const pages: Record<string, () => ReactNode> = {
      machines: () => <Machines query={query} go={go} />, clusters: () => <Clusters />,
      // /drafts and /releases open the page that lists both.
      changes: () => <Changes />, drafts: () => <Changes />, releases: () => <Changes />,
      plans: () => <Plans query={query} go={go} />, approvals: () => <Approvals />, operations: () => <Operations query={query} go={go} />,
      sources, fragments: sources, profiles: sources, assignments: sources, dependencies: () => <Dependencies query={query} go={go} />, audit: () => <Audit />, deletions: () => <DeletionList />, recovery: () => <RecoveryConsole />,
      ingestions: () => <Imports query={query} go={go} />, grants: () => <GrantList query={query} go={go} />,
    };
    return kind !== undefined && Object.hasOwn(pages, kind) ? pages[kind]!() : undefined;
  }
  // Keyed by the path, so a move to another source or revision keeps none of the last one's rows: a
  // profile's pinned fragment reads, and the rest the page was asked to read (ginsys/bronzeward#997).
  if (source !== undefined) return <SourceItem key={path} kind={source} id={id} opened={new URLSearchParams(query).has("edit") || undefined} />;
  if (revision !== undefined) return <RevisionItem key={path} kind={revision} id={id} />;
  // A draft's page is keyed by its id: a move to another draft keeps none of the last one's reads,
  // ETag or editor text (ginsys/bronzeward#517 H2).
  const items: Record<string, () => ReactNode> = {
    machines: () => <MachineItem id={id} />, clusters: () => <ClusterItem key={id} id={id} />, releases: () => <ReleaseItem id={id} />, drafts: () => <DraftItem key={id} id={id} />,
    plans: () => <PlanItem key={id} id={id} />, operations: () => <OperationItem id={id} />, dependencies: () => <DependencyItem id={id} />,
    ingestions: () => <IngestionItem id={id} />, "import-base-revisions": () => <ImportBaseItem id={id} />, rules: () => <RuleItem key={id} id={id} />,
    grants: () => <GrantItem key={id} id={id} />, deletions: () => <DeletionItem key={id} id={id} />,
  };
  return kind !== undefined && Object.hasOwn(items, kind) ? items[kind]!() : undefined;
}
