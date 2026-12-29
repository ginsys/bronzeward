// What shows a release, a plan, an operation, a draft, an import or a machine by a title instead of its
// identifier (client contracts A8 and A9): the hooks that read the bodies a title names through the page's
// own store, and the links and headings that show it. The title is the text and no identifier is shown anywhere
// (console-pages design section 6): a read that did not answer leaves the kind of thing with its date, or "name unavailable"
// where nothing else is known (a machine's failed read in a title reads "the machine" instead, so the title survives:
// A8 rule 1), and a draft title that is not safe reads "Untitled draft".

import { type ReactNode, useEffect, useSyncExternalStore } from "react";
import type { components } from "./api/v1";
import { Id, NAME_UNAVAILABLE, Ref, useReads, viewOf } from "./list.tsx";
import { machineText } from "./machines.tsx";
import { bodiesOf, genOf } from "./bodies.ts";
import { SAFE, safeWord } from "./safe.ts";
import { when } from "./states.tsx";
import { draftName, draftText, importedConfiguration, operationFallback, operationTitle, planFallback, planTitle, releaseFallback, releaseTitle, revisionSource } from "./titles.ts";
import { DELETED_RECORD, deletedName, deletionOf, NAME_NOT_READ, revisionWords, THE_MACHINE, THIS_CLUSTER } from "./words.ts";

type S = components["schemas"];

// The body at `path`, asked for through the page's store: undefined while pending or with no path, null
// when the read gave none.
export function useBody<T>(path: string | undefined): T | null | undefined {
  const { client, view, again, settle, undropped } = useReads();
  const bodies = bodiesOf(client);
  const gen = genOf(view, again);
  useEffect(() => {
    // A refusal the read meets that the shell must act on ends the page as any read's does. With no path
    // nothing is asked, and the generation still advances, so a view that asks nothing forgets as any other.
    const live = undropped();
    bodies.want(gen, path === undefined ? [] : [path], (res) => void settle(res, () => {}, live, () => false));
  }, [bodies, gen, path, settle, undropped]);
  const snapshot = () => (path === undefined ? undefined : bodies.get(gen, path));
  return useSyncExternalStore(bodies.subscribe, snapshot, snapshot) as T | null | undefined;
}

// A fragment, profile or assignment revision by its number, read once through the page's store: "a revision" until the
// read answers or where it gave none, never the identifier (console-pages design section 3).
export function RevisionNumber({ id, words = revisionWords }: { id: string; words?: (n: number | undefined) => string }) {
  const view = viewOf(id);
  const body = useBody<{ number?: number }>(view === "fragment-revisions" || view === "profile-revisions" || view === "assignment-revisions" ? `/${view}/${encodeURIComponent(id)}` : undefined);
  // An import-base revision (a provenance source can be one) has no number: it is the imported configuration.
  if (view === "import-base-revisions") return <ImportBaseRef id={id} />;
  // An identifier that is no revision's has no view to link to: say "a revision" instead.
  return view === undefined ? <>{words(undefined)}</> : <Id id={id} text={words(body?.number)} />;
}

// A revision named by what it belongs to, for a place where that is not already beside it (a provenance row, ginsys/bronzeward#1409):
// "Fragment office-labels, revision 3", "Profile base, revision 2", "Assignment of cp1, revision 2". The same read and the same link as
// `RevisionNumber`; an import-base revision and an identifier of no revision read as there. A name that is not read or not safe says so.
export function NamedRevision({ id }: { id: string }) {
  const view = viewOf(id);
  const body = useBody<{ number?: number; name?: string; machine?: string }>(view === "fragment-revisions" || view === "profile-revisions" || view === "assignment-revisions" ? `/${view}/${encodeURIComponent(id)}` : undefined);
  const machine = useMachineText(view === "assignment-revisions" ? body?.machine : undefined);
  if (view === "import-base-revisions") return <ImportBaseRef id={id} />;
  if (view === undefined) return <>{revisionWords(undefined)}</>;
  const text = view === "fragment-revisions" ? revisionSource("Fragment", body?.name, body?.number)
    : view === "profile-revisions" ? revisionSource("Profile", body?.name, body?.number)
    : view === "assignment-revisions" ? revisionSource("Assignment", machine, body?.number)
    : revisionWords(undefined);
  return <Id id={id} text={text} />;
}

const at = (kind: string, id: string | null | undefined) => (id == null ? undefined : `/${kind}/${encodeURIComponent(id)}`);

// What a page says of an object whose read gave no body, once a cluster deletion may explain it (persistence and API §3.6,
// ginsys/bronzeward#1419). A record leaves only with its cluster, so an identifier that no longer resolves names a deleted record. The
// deletion keeps the name of its cluster and of each machine it had: that reads "orchard (deleted)" and opens the deletion; any other
// record is "a deleted record", with no link. The deletions are read only when the object's own read at `path` answered 404, once for the
// page, and say nothing while none was recorded: a read that failed for another reason (a timeout, a 5xx) keeps its own words. One page at the largest limit: a list of deleted
// clusters is small.
export const DELETIONS_PATH = "/cluster-deletions?limit=500";
export function useGone(id: string | null | undefined, path: string | undefined): { text: string; to?: string } | undefined {
  useBody(path);
  const { client, view, again } = useReads();
  const bodies = bodiesOf(client);
  const gen = genOf(view, again);
  const missing = useSyncExternalStore(bodies.subscribe, () => path !== undefined && bodies.absent(gen, path), () => false);
  const items = useBody<{ items: S["ClusterDeletionBody"][] }>(missing && id != null ? DELETIONS_PATH : undefined)?.items;
  if (!missing || id == null || items === undefined || items.length === 0) return undefined;
  const d = items.find((x) => x.cluster === id || x.machines.some((m) => m.id === id));
  const name = d === undefined ? undefined : d.cluster === id ? d.name : d.machines.find((m) => m.id === id)?.name;
  return d === undefined || name == null || !SAFE.test(name) ? { text: DELETED_RECORD } : { text: deletedName(name), to: `/deletions/${encodeURIComponent(d.id)}` };
}
// The words of `useGone`: a link to the deletion where there is one, else the words alone.
const Gone = ({ g }: { g: { text: string; to?: string } }) => (g.to === undefined ? <>{g.text}</> : <Ref to={g.to}>{g.text}</Ref>);

// The text for a machine: its name where it has a valid one, else its address, else "an unnamed machine";
// undefined while its read is pending, so a title built on it waits for it, and "the machine" where the read
// gave no body, so a title survives a failed read.
export function useMachineText(id: string | null | undefined): string | undefined {
  const m = useBody<S["MachineBody"]>(at("machines", id));
  return id == null || m === undefined ? undefined : m === null ? THE_MACHINE : machineText(m);
}

// The name of a cluster, as its read gives it; undefined while the read is pending, or when the name is not safe to show.
export function useClusterText(id: string | null | undefined): string | undefined {
  const c = useBody<S["ClusterBody"]>(at("clusters", id));
  return typeof c?.name === "string" && SAFE.test(c.name) ? c.name : undefined;
}

// A cluster as a link: its name where the read gives a safe one, preceded by the word "Cluster", else "This cluster" alone.
export function ClusterRef({ id }: { id: string }) {
  const text = useClusterText(id);
  return <>{text !== undefined && "Cluster "}<ClusterLink id={id} /></>;
}
// The same link without the word "Cluster", for a row or sentence that already has one.
export function ClusterLink({ id }: { id: string }) {
  const text = useClusterText(id);
  const gone = useGone(id, at("clusters", id));
  return text === undefined && gone !== undefined ? <Gone g={gone} /> : <Ref to={`/clusters/${encodeURIComponent(id)}`}>{text ?? THIS_CLUSTER}</Ref>;
}

// An import base as a link: "imported <date>" once its read answers, "Imported configuration" until then and where it gave none.
export function ImportBaseRef({ id }: { id: string }) {
  const b = useBody<S["ImportBaseSummary"]>(at("import-base-revisions", id));
  return <Id id={id} text={b == null ? importedConfiguration(undefined) : `imported ${when(b.createdAt)}`} />;
}

// A machine's imported configuration as a link: "Imported configuration of cp1" once the machine is read, "Imported
// configuration" until then.
export function ImportedConfigurationRef({ machine, revision }: { machine: string; revision: string }) {
  const text = useMachineText(machine);
  return <Ref to={`/import-base-revisions/${encodeURIComponent(revision)}`}>{importedConfiguration(text)}</Ref>;
}

// A machine as a link once its body is read: its name, else its address, else "an unnamed machine". Until the body arrives
// it reads "a machine", where the read gave none or for an identifier of another shape (no read) "name unavailable".
// A view that reads the machine itself passes it as `held` (its body, once read): nothing is asked.
// The view's own read of the machine: its body, null once it answered with no body (an HTTP failure), and undefined
// until it answers (a transport failure the shell holds keeps the view as it is).
export type Held = { body: S["MachineBody"] | null | undefined };
// It is the one link throughout, so the answer changes its text and replaces no element: a person's focus on it stays
// (ginsys/bronzeward#1121).
export function MachineById({ id, none = "none", held }: { id: string | null | undefined; none?: string; held?: Held }): ReactNode {
  const { asked, gone, text } = useMachineShown(id, held);
  if (id == null) return none;
  if (!asked) return <>{text}</>;
  if (gone !== undefined) return <Gone g={gone} />;
  return <Ref to={`/machines/${encodeURIComponent(id)}`}>{text}</Ref>;
}
// What `MachineById` reads, for a caller that announces a machine in the words the page shows.
export function useMachineShown(id: string | null | undefined, held?: Held) {
  const asked = id != null && viewOf(id) === "machines";
  const m = useBody<S["MachineBody"]>(asked && held === undefined ? at("machines", id) : undefined);
  const body = held === undefined ? m : held.body;
  const gone = useGone(id, asked && body === null ? at("machines", id) : undefined);
  const text = !asked ? NAME_UNAVAILABLE : gone !== undefined ? gone.text : body === undefined ? "a machine" : body === null ? NAME_UNAVAILABLE : machineText(body);
  return { asked, gone, text };
}

// A title wants the body it is built on: held, as a list row holds it, or read by its identifier.
function useOwn<T>(kind: string, id: string | undefined, held: T | undefined): T | undefined {
  const read = useBody<T>(held === undefined ? at(kind, id) : undefined);
  return held ?? read ?? undefined;
}

export function useReleaseTitle(id: string | undefined, held?: S["ReleaseBody"]): string | undefined {
  const r = useOwn("releases", id, held);
  const d = useBody<S["DraftBody"]>(at("drafts", r?.draft));
  return r === undefined ? undefined : releaseTitle(r, d);
}

// The names of up to three releases a sentence mentions, for a builder that returns text: each is its title once its read
// answers, else "(name not read)".
export function useReleaseNames(a?: string | null, b?: string | null, c?: string | null): (id: string) => string {
  const titles = new Map<string, string | undefined>([[a ?? "", useReleaseTitle(a ?? undefined)], [b ?? "", useReleaseTitle(b ?? undefined)], [c ?? "", useReleaseTitle(c ?? undefined)]]);
  return (id) => titles.get(id) ?? NAME_NOT_READ;
}

export function usePlanTitle(id: string | undefined, held?: S["PlanBody"], machineHeld?: Held): string | undefined {
  const p = useOwn("plans", id, held);
  const release = useReleaseTitle(p?.release);
  const read = useMachineText(machineHeld === undefined ? p?.machine : undefined);
  const machine = machineHeld === undefined ? read : machineHeld.body === undefined || p === undefined ? undefined : machineHeld.body === null ? THE_MACHINE : machineText(machineHeld.body);
  return p === undefined || machine === undefined ? undefined : planTitle(p, machine, release);
}

export function useOperationTitle(o: S["OperationBody"] | undefined): string | undefined {
  const s = o?.subject ?? undefined;
  const draft = useBody<S["DraftBody"]>(o?.kind === "publish" ? at("drafts", s?.draft) : undefined);
  const ingestion = useBody<S["IngestionBody"]>(o?.kind === "ingest" ? at("ingestions", s?.ingestion) : undefined);
  const machine = useMachineText(ingestion?.machine);
  const plan = usePlanTitle(o?.kind === "apply-config" || o?.kind === "adopt" ? s?.plan : undefined);
  if (o === undefined) return undefined;
  if (o.kind !== "ingest") return operationTitle(o.kind, { draft: draftName(draft), plan });
  // An import's machine is on its ingestion, which the subject names: no ingestion named, no answer
  // from it or no machine on it is an import with no machine to name.
  if (s?.ingestion == null) return operationTitle("ingest", {});
  if (ingestion === undefined || (ingestion?.machine != null && machine === undefined)) return undefined;
  return operationTitle("ingest", { machine });
}

const Titled = ({ text, what, fallback, tail = "" }: { text: string | undefined; what: string; fallback: string; tail?: string }) =>
  <>{text === undefined ? fallback : `${what}: ${text}${tail}`}</>;

// A link to an object the view names by its identifier: the title as the text where there is one, else "name unavailable".
// `path` is its read: where that answered 404 it may be a deleted record (`useGone`), and the words say so in place of the link.
const NamedLink = ({ id, text, path }: { id: string; text: string | undefined; path?: string | undefined }) => {
  const gone = useGone(id, text === undefined ? path : undefined);
  return gone === undefined ? <Ref to={`/${viewOf(id)}/${encodeURIComponent(id)}`}>{text}</Ref> : <Gone g={gone} />;
};

// An untitled draft is "Untitled draft" with its cluster beside it, which tells two of them apart.
function NamedDraft({ id }: { id: string }) {
  const body = useBody<S["DraftBody"]>(at("drafts", id));
  return <><NamedLink id={id} text={draftName(body)} path={at("drafts", id)} />{body != null && draftText(body) === undefined && <> (<ClusterRef id={body.cluster} />)</>}</>;
}
// A cluster filter's option: the cluster's name where the read gives a safe one, else the kind of thing with its place in the
// list, so that two clusters whose names are not read are told apart.
export function ClusterOption({ id, n }: { id: string; n: number }) {
  return <option value={id}>{useClusterText(id) ?? `a cluster ${n} ${NAME_NOT_READ}`}</option>;
}
// A release, plan or operation named by its identifier is read; where its body loaded but its title cannot be built, the link says
// what it is and its date, and only an object not read says "name unavailable".
function NamedRelease({ id }: { id: string }) {
  const read = useBody<S["ReleaseBody"]>(at("releases", id));
  const r = read ?? undefined;
  return <NamedLink id={id} text={useReleaseTitle(id, r) ?? (r === undefined ? undefined : releaseFallback(r))} path={at("releases", id)} />;
}
function NamedPlan({ id }: { id: string }) {
  const read = useBody<S["PlanBody"]>(at("plans", id));
  const p = read ?? undefined;
  return <NamedLink id={id} text={usePlanTitle(id, p) ?? (p === undefined ? undefined : planFallback(p))} path={at("plans", id)} />;
}
// An operation named by its identifier has no body in hand: it is read, then its subject's.
function NamedOperation({ id }: { id: string }) {
  const read = useBody<S["OperationBody"]>(at("operations", id));
  const o = read ?? undefined;
  return <NamedLink id={id} text={useOperationTitle(o) ?? (o === undefined ? undefined : operationFallback(o))} path={at("operations", id)} />;
}
// A cluster's deletion, as an act's subject: "Deletion of orchard", a link to the record.
function NamedDeletion({ id }: { id: string }) {
  const d = useBody<S["ClusterDeletionBody"]>(at("cluster-deletions", id));
  return <NamedLink id={id} text={d == null || !SAFE.test(d.name) ? undefined : deletionOf(d.name)} />;
}
// An approval an act names has no page: "name unavailable", or the words of a deleted record where its read answered 404.
function NamedApproval({ id }: { id: string }) {
  const gone = useGone(id, at("approvals", id));
  return gone === undefined ? <>{NAME_UNAVAILABLE}</> : <Gone g={gone} />;
}
// An import is titled as its operation is: "Import of <machine>", or "Import" where it names no machine.
function NamedImport({ id }: { id: string }) {
  const i = useBody<S["IngestionBody"]>(at("ingestions", id));
  const machine = useMachineText(i?.machine);
  return <NamedLink id={id} text={i == null || (i.machine != null && machine === undefined) ? undefined : operationTitle("ingest", { machine })} path={at("ingestions", id)} />;
}

// An object a view names by its identifier, by the view its prefix names: a machine, release, plan,
// operation, draft, import or cluster shows its title, any other identifier as `Id` shows it. Each body is read
// once through the page's store.
export function Named({ id, none = "none" }: { id: string | null | undefined; none?: string }): ReactNode {
  if (id == null) return none;
  switch (viewOf(id)) {
    case "machines": return <MachineById id={id} />;
    case "clusters": return <ClusterLink id={id} />;
    case "releases": return <NamedRelease id={id} />;
    case "plans": return <NamedPlan id={id} />;
    case "operations": return <NamedOperation id={id} />;
    case "drafts": return <NamedDraft id={id} />;
    case "ingestions": return <NamedImport id={id} />;
    case "deletions": return <NamedDeletion id={id} />;
    default: return id.startsWith("apr_") ? <NamedApproval id={id} /> : <Id id={id} />;
  }
}

export const ReleaseRef = ({ r }: { r: S["ReleaseBody"] }) => <Ref to={at("releases", r.id)!}>{useReleaseTitle(r.id, r) ?? releaseFallback(r)}</Ref>;
export const PlanRef = ({ p }: { p: S["PlanBody"] }) => <Ref to={at("plans", p.id)!}>{usePlanTitle(p.id, p) ?? planFallback(p)}</Ref>;
export const OperationRef = ({ o }: { o: S["OperationBody"] }) => <Ref to={at("operations", o.id)!}>{useOperationTitle(o) ?? operationFallback(o)}</Ref>;

export const ReleaseHeading = ({ r }: { r: S["ReleaseBody"] }) =>
  <Titled what="Release" text={useReleaseTitle(r.id, r)} fallback={releaseFallback(r)} />;
// The plan page's heading is its title alone, with no identifier; its state is the badge beside it (docs/design/console-pages.md §5.14).
export const PlanHeading = ({ p, machine }: { p: S["PlanBody"]; machine?: Held }) => <>{usePlanTitle(p.id, p, machine) ?? "Plan"}</>;
export const OperationHeading = ({ o }: { o: S["OperationBody"] }) =>
  <Titled what="Operation" text={useOperationTitle(o)} tail={` (${safeWord(o.kind)}, ${safeWord(o.state)})`} fallback={`Operation: ${safeWord(o.kind)}, ${safeWord(o.state)}, ${when(o.createdAt)}`} />;
