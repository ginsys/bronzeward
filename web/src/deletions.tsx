// The past deletions of clusters (persistence and API §3.6, console pages §5.27, ginsys/bronzeward#1419): the list, newest first, and one
// deletion with what went with the cluster, who deleted it, and what it left in the secret store. The server keeps the record and
// serves it to every role; the pages show names and no identifier. The delete panel (cluster-delete.tsx) leaves for the record after
// the 201, and the clusters' list names the deletions after a reload: the record is read, never handed over.

import { Fragment as Group } from "react";
import type { components } from "./api/v1";
import { PageHead, Panel } from "./layout.tsx";
import { EmptyList, Head, Ref, Scroll, useItem, useList, usePending } from "./list.tsx";
import { PageNote } from "./page-note.tsx";
import { Who } from "./principals.tsx";
import { safeSentence, safeWord } from "./safe.ts";
import { Status, when } from "./states.tsx";
import { inSection } from "./where.tsx";
import {
  ALL_DELETED_CLUSTERS, DELETE_LEFT, DELETE_NAMELESS_MACHINE, DELETE_SIGNING_KEY, DELETED_CLUSTERS, DELETION_NOT_FOUND, deletedName, deletedNotice, DELETIONS_NOTE,
  NO_DELETIONS,
} from "./words.ts";

type Deletion = components["schemas"]["ClusterDeletionBody"];

const enc = encodeURIComponent;
export const deletionPath = (id: string) => `/deletions/${enc(id)}`;

// A 201's body is a deletion where it carries its identifier and its name, else it is not read.
export const readDeletion = (data: unknown): Deletion | undefined => {
  const d = data as Partial<Deletion> | null;
  const entries = (xs: unknown, ok: (x: Record<string, unknown>) => boolean) => Array.isArray(xs) && xs.every((x) => typeof x === "object" && x !== null && ok(x as Record<string, unknown>));
  return typeof d === "object" && d !== null && typeof d.id === "string" && typeof d.name === "string"
    && entries(d.records, (r) => typeof r["kind"] === "string" && typeof r["count"] === "number")
    && entries(d.machines, (m) => typeof m["id"] === "string" && (m["name"] === null || typeof m["name"] === "string"))
    && Array.isArray(d.left) && d.left.every((l) => typeof l === "string") ? (d as Deletion) : undefined;
};

const recordsOf = (d: Deletion) => d.records.reduce((n, r) => n + r.count, 0);
const machineName = (m: Deletion["machines"][number]) => (m.name === null || m.name === "" ? DELETE_NAMELESS_MACHINE : safeWord(m.name));
const kindOf = (kind: string) => safeWord(kind).replaceAll("-", " ");
// The server lists them in the order it recorded them: this is what a person reads first.
const newestFirst = (items: readonly Deletion[]) => [...items].reverse();

const COLUMNS = ["Cluster", "Deleted", "By", "Machines", "Records", "Places left"];

function Row({ d }: { d: Deletion }) {
  return (
    <tr>
      <th scope="row"><Ref to={deletionPath(d.id)}>{safeWord(d.name)}</Ref></th>
      <td>{when(d.at)}</td>
      <td><Who id={d.by} /> ({safeWord(d.role)})</td>
      <td>{d.machines.length === 0 ? "none" : d.machines.map(machineName).join(", ")}</td>
      <td>{recordsOf(d)}</td>
      <td>{d.left.length}</td>
    </tr>
  );
}

// Every deletion, every page of them: a list of deleted clusters is small, and the page reverses it whole.
export function DeletionList() {
  const [list] = useList<Deletion>("/cluster-deletions", "", true);
  let body = usePending(list, "the deletions");
  if (list.kind === "ok") {
    const items = newestFirst(list.data.items);
    body = items.length === 0 ? <EmptyList list={list.data} text={NO_DELETIONS} /> : (
      <>
        <Scroll label={DELETED_CLUSTERS}>
          <Head cols={COLUMNS} />
          <tbody>{items.map((d) => <Row key={d.id} d={d} />)}</tbody>
        </Scroll>
        <p>Showing {items.length} of {items.length}.</p>
      </>
    );
  }
  return (
    <>
      <PageHead heading={DELETED_CLUSTERS} />
      <PageNote parts={[DELETIONS_NOTE]} />
      <Panel title={DELETED_CLUSTERS} label="The deletion list">{body}</Panel>
    </>
  );
}

// One deletion: what the person pressed on, said once, and kept.
export function DeletionItem({ id }: { id: string }) {
  const item = useItem<Deletion>(`/cluster-deletions/${enc(id)}`);
  const pending = usePending(item, "the deletion");
  const d = item.kind === "ok" ? item.data : undefined;
  return (
    <>
      <PageHead heading={d === undefined ? "Deleted cluster" : `Deleted cluster: ${safeWord(d.name)}`} where={inSection("/deletions")} />
      {pending}
      {item.kind === "refused" && item.status === 404 && <Status role="alert">{DELETION_NOT_FOUND}</Status>}
      {d !== undefined && (
        <>
          <Panel title="What was deleted">
            <p>{deletedNotice(safeWord(d.name), recordsOf(d))}</p>
            <h4>Machines ({d.machines.length})</h4>
            <ul>{d.machines.map((m, i) => <li key={i}>{machineName(m)}</li>)}</ul>
            <h4>Records, by kind</h4>
            <ul>{d.records.map((r) => <li key={r.kind}>{kindOf(r.kind)}: {r.count}</li>)}</ul>
          </Panel>
          <Panel title="Left in the secret store">
            <p>{DELETE_LEFT}</p>
            <ul>{d.left.map((path) => <li key={path}><code>{safeSentence(path)}</code></li>)}</ul>
            <p>{DELETE_SIGNING_KEY}</p>
          </Panel>
          <Panel title="Details">
            <dl>
              <Group><dt>Kubernetes endpoint</dt><dd>{safeSentence(d.endpoint)}</dd></Group>
              <Group><dt>Deleted by</dt><dd><Who id={d.by} /> ({safeWord(d.role)})</dd></Group>
              <Group><dt>Deleted</dt><dd>{when(d.at)}</dd></Group>
            </dl>
          </Panel>
        </>
      )}
    </>
  );
}

// The clusters' list names the newest deletions, so a deleted cluster is still said after a reload: a few lines and a link to all of
// them, and nothing while none was recorded.
const SHOWN = 5;
export function PastDeletions() {
  const [list] = useList<Deletion>("/cluster-deletions", "", true);
  if (list.kind !== "ok" || list.data.items.length === 0) return null;
  const items = newestFirst(list.data.items);
  return (
    <Panel title={DELETED_CLUSTERS} label={DELETED_CLUSTERS} testid="past-deletions">
      <ul>{items.slice(0, SHOWN).map((d) => <li key={d.id}><Ref to={deletionPath(d.id)}>{deletedName(safeWord(d.name))}</Ref>, {when(d.at)}</li>)}</ul>
      <p><Ref to="/deletions">{ALL_DELETED_CLUSTERS}</Ref></p>
    </Panel>
  );
}
