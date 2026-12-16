// [Delete cluster] on the cluster page (persistence and API §3.6, console pages §5.2, ginsys/bronzeward#1418). An admin reads what
// the deletion removes, what stays, what is left in the secret store and what refuses it now, and presses once: nobody types a name
// or a reason. The page offers it to an admin only, and the server judges the role. The numbers can change between the read and the
// press, so the server reads the refusals again at the press. After the 201 the page leaves for the clusters' list, which says it.

import { type ReactNode, useEffect, useRef, useState } from "react";
import type { components } from "./api/v1";
import { handOverDeleted, noticeOf, recordNotice } from "./cluster-deleted.ts";
import { Result, startsNew, useSend, useWrites } from "./forms.tsx";
import { Panel } from "./layout.tsx";
import { useItem, usePending, useReads } from "./list.tsx";
import { safeSentence, safeWord } from "./safe.ts";
import { Action, useFocusOn, useRoles } from "./shell.tsx";
import {
  DELETE_CLUSTER, DELETE_CLUSTER_NOTE, DELETE_GOES, DELETE_LEFT, DELETE_MACHINES_KEEP_RUNNING, DELETE_NAMED, DELETE_NAMELESS_MACHINE, DELETE_REFUSALS,
  DELETE_REFUSED_NOW, DELETE_SIGNING_KEY, DELETE_STAYS, DELETE_STAYS_HEAD, DELETE_THIS_CLUSTER, DELETE_WARNINGS, DELETED_UNREAD, deleteWord, deletedNotice,
} from "./words.ts";

type S = components["schemas"];
type Preview = S["DeletionPreviewBody"];
type Resource = S["DeletionResource"];

const enc = encodeURIComponent;

const List = ({ items }: { items: readonly ReactNode[] }) => <ul>{items.map((x, i) => <li key={i}>{x}</li>)}</ul>;
const Resources = ({ words, of }: { words: Readonly<Record<string, string>>; of: readonly Resource[] }) => <List items={of.map((r) => safeSentence(deleteWord(words, r.kind)))} />;

// What the preview answers, in words and with no identifier: the machines by name, the records by kind, and the places left.
function Reading({ p }: { p: Preview }) {
  return (
    <>
      <p>{DELETE_MACHINES_KEEP_RUNNING}</p>
      <h4>Machines ({p.machines.length})</h4>
      <List items={p.machines.map((m) => (m.name === null || m.name === "" ? DELETE_NAMELESS_MACHINE : safeWord(m.name)))} />
      <h4>{DELETE_GOES}</h4>
      <List items={p.records.map((r) => `${safeWord(r.kind).replaceAll("-", " ")}: ${r.count}`)} />
      <h4>{DELETE_STAYS_HEAD}</h4>
      <List items={p.stays.map((s) => safeSentence(deleteWord(DELETE_STAYS, s)))} />
      <p>{DELETE_LEFT}</p>
      <List items={p.left.map((path) => <code>{safeSentence(path)}</code>)} />
      <p>{DELETE_SIGNING_KEY}</p>
      {p.refusals.length > 0 && <><p role="alert">{DELETE_REFUSED_NOW}</p><Resources words={DELETE_REFUSALS} of={p.refusals} /></>}
      {p.warnings.length > 0 && <><p>{DELETE_NAMED}</p><Resources words={DELETE_WARNINGS} of={p.warnings} /></>}
    </>
  );
}

function Confirm({ cluster, close }: { cluster: string; close: () => void }) {
  const { go } = useReads();
  const writes = useWrites()!;
  const read = useItem<Preview>(`/clusters/${enc(cluster)}/deletion`);
  const pending = usePending(read, "what the deletion would remove");
  const [w, send] = useSend();
  const answer = useRef<HTMLDivElement>(null);
  useFocusOn(w?.outcome, answer);
  const o = w?.outcome;
  // The 201 is the end: the cluster is gone whether or not its record could be read. The list is told from the record, or from the
  // preview the person pressed on where the answer was unreadable, and the page leaves for it.
  const done = o?.kind === "done";
  // What the person pressed on: a reread of the preview after the press may be refused once the cluster is gone.
  const pressedOn = useRef<Preview>(undefined);
  useEffect(() => {
    if (!done) return;
    const said = recordNotice(o?.kind === "done" ? o.data : undefined) ?? (pressedOn.current === undefined ? undefined : noticeOf(pressedOn.current));
    if (said !== undefined) handOverDeleted(said);
    go("/clusters");
  }, [done]); // eslint-disable-line react-hooks/exhaustive-deps -- once, when the 201 arrives
  const open = w !== undefined && !startsNew(writes, w);
  const busy = open || done || read.kind !== "ok";
  const press = () => {
    if (read.kind === "ok") pressedOn.current = read.data;
    send({ method: "POST", path: `/clusters/${enc(cluster)}/deletions`, body: undefined, resource: `/clusters/${enc(cluster)}` });
  };
  return (
    <>
      {pending}
      {read.kind === "ok" && <Reading p={read.data} />}
      <div ref={answer} tabIndex={-1} data-testid="delete-answer">
        <Result w={w} done={(data) => { const n = recordNotice(data); return n === undefined ? DELETED_UNREAD : deletedNotice(safeWord(n.name), n.records); }} />
      </div>
      <p>
        <Action label={DELETE_THIS_CLUSTER} variant="destructive" needs={["admin"]} scope="installation" busy={busy} onClick={press} />{" "}
        <button type="button" className="outline" onClick={close} disabled={open || done}>Cancel</button>
      </p>
    </>
  );
}

// The panel at the foot of the cluster page: a person without the admin role sees nothing of it.
export function DeleteCluster({ cluster }: { cluster: string }) {
  const [open, setOpen] = useState(false);
  if (!useRoles().includes("admin")) return null;
  return (
    <Panel title="Delete this cluster" label="Delete cluster">
      {open ? <Confirm cluster={cluster} close={() => setOpen(false)} /> : (
        <>
          <p>{DELETE_CLUSTER_NOTE}</p>
          <p><Action label={DELETE_CLUSTER} variant="destructive" needs={["admin"]} scope="installation" onClick={() => setOpen(true)} /></p>
        </>
      )}
    </Panel>
  );
}
