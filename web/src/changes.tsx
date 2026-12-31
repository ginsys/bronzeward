// The page Changes of a cluster (ginsys/bronzeward#1731, persistence-api.md §3.7): the changes that wait, by place, each with
// Undo. Nothing is sent to a machine from here. A value the server did not give is said to be not shown, never empty.

import { useEffect, useId, useRef, useState } from "react";
import { useOwners } from "./attach.tsx";
import { byPlace, cardSets, type Change, CHANGES_REVISION, changesPath, itemCells, setting, what, words } from "./changes.ts";
import { Comparisons } from "./comparison.tsx";
import { configurationPath, PLACE_REVISION, shown, TITLES, Value } from "./configuration.tsx";
import { useSend, useWrites, startsNew } from "./forms.tsx";
import { PageHead } from "./layout.tsx";
import { Head, Ref, RESTARTED, Scroll, useList, usePending } from "./list.tsx";
import { type Machine, machineText, sharedAddresses } from "./machines.tsx";
import { Who } from "./principals.tsx";
import { focusLost, useGate, useServerRevision } from "./shell.tsx";
import { Refused, Status, when } from "./states.tsx";
import { inRules } from "./where.tsx";
import type { Outcome, Write, WriteSpec } from "./write.ts";

const UNSAID = "Nothing is sent to a machine. Saving comes later.";
const DRAFTS_APART = "What you change in a draft is not listed here.";
const EMPTY = "No change waits in this cluster.";
const UNREAD = "The list has not been read again yet.";
const gone = (label: string) => `Nothing was undone. This was gone already: ${label}.`;
const UNKNOWN = "It is not known whether this was undone.";
const SEE_NOTICE = "See the notice at the top of the page.";

export function ChangesPage({ cluster }: { cluster: string }) {
  const revision = useServerRevision();
  const old = revision !== undefined && revision < CHANGES_REVISION;
  return (
    <>
      <PageHead heading="Changes" where={inRules(cluster, false)}>
        <p>{UNSAID}</p>
        <p>{DRAFTS_APART} <Ref to={`/clusters/${cluster}`}>Open drafts of this cluster</Ref></p>
      </PageHead>
      {old
        ? <Status>This server serves API revision {revision}; the list of changes needs revision {CHANGES_REVISION} or later.</Status>
        : <Waiting cluster={cluster} />}
    </>
  );
}

// The change whose Undo was pressed, with its words and its row's position at the press.
type Pressed = { change: Change; label: string; index: number };

// What a change does, a `set` with its value, or what a card's row sets, where it is shown to the caller.
export function Happens({ change: c }: { change: Change }) {
  if (c.act !== "set") return <>{what(c)}</>;
  const hidden = <>Set to a value not shown to you</>;
  if (c.card === undefined) return c.value === undefined ? hidden : <>Set to <Value of={{ kind: "value", text: c.value }} /></>;
  // Each address by itself: a long list is no reason to show none of it.
  const parts = cardSets(c);
  return parts === undefined ? hidden : <>Set to {parts.map(shown).join(", ")}</>;
}

// Undo of the change as it was seen. `gone` where the server no longer holds it, `settled` after every answer.
export const undoSpec = (cluster: string, change: Change, gone: () => void, settled: () => void): WriteSpec => ({
  method: "DELETE", path: `${changesPath(cluster)}/${encodeURIComponent(change.id)}?baseRevision=${change.revision}`,
  body: undefined, resource: changesPath(cluster), settled: (o) => {
    if (o.kind === "done" || (o.kind === "refused" && o.status === 404)) gone();
    settled();
  },
});

export const staleUndo = (o: Outcome | undefined): boolean => o?.kind === "refused" && o.status === 409 && o.problem?.["rule"] === "stale-base";

// What became of an Undo. After a stale one `now` is the change as the list holds it since, `read` whether that is known.
export function UndoSaid({ w, label, read, now }: { w: Write; label: string; read: boolean; now: Change | undefined }) {
  const writes = useWrites()!;
  const o = w.outcome;
  if (o === undefined) return <Status>Undoing</Status>;
  switch (o.kind) {
    case "done": return <Status>Undone: {label}.</Status>;
    case "refused":
      if (o.status === 404) return <Status role="alert">{gone(label)}</Status>;
      if (!staleUndo(o)) return <Refused problem={o.problem} status={o.status} verb="undone" cut={o.cut === true} />;
      if (!read) return <Status role="alert">Nothing was undone: somebody changed {label}.</Status>;
      if (now === undefined) return <Status role="alert">{gone(label)}</Status>;
      return <Status role="alert">Nothing was undone: <Who id={now.author} /> changed {label} at {when(now.at)}.</Status>;
    case "not-done": return <Status role="alert">Not undone: {o.why}.</Status>;
    case "set-aside":
      if (!o.ambiguous) return <Status role="alert">Not undone: {o.why}.</Status>;
    // falls through
    default: return <Status role="alert">{UNKNOWN}{writes.notices.includes(w) && ` ${SEE_NOTICE}`}</Status>;
  }
}

function Waiting({ cluster }: { cluster: string }) {
  const revision = useServerRevision();
  const [n, setN] = useState(0);
  const [list] = useList<Change>(changesPath(cluster), "", true, undefined, n);
  const [machines] = useList<Machine>("/machines", `cluster=${cluster}`, true, undefined, n);
  const pending = usePending(list, "changes");
  const machinesPending = usePending(machines, "machines");
  // The changes the server said are gone: they leave the table though the list in hand may still hold them.
  const [removed, setRemoved] = useState<ReadonlySet<string>>(new Set());
  const items = list.kind === "ok" ? list.data.items.filter((c) => !removed.has(c.id)) : [];
  // The machines of the last read that answered: a later one that fails leaves the table and the comparisons up.
  const [had, setHad] = useState<readonly Machine[]>();
  if (machines.kind === "ok" && machines.data.items !== had) setHad(machines.data.items);
  const known = had ?? [];
  const shared = sharedAddresses(known);
  const placeOf = (c: Change) => c.machine !== undefined
    ? machineText(known.find((m) => m.id === c.machine) ?? { id: c.machine }, shared)
    : (TITLES as Record<string, string>)[c.place] ?? shown(c.place);
  const groups = byPlace(items, placeOf);
  const order = groups.flatMap((g) => g.changes);
  const owners = useOwners(items);

  const [w, send] = useSend();
  const writes = useWrites()!;
  const gate = useGate(["author"], { cluster });
  const why = useId();
  const busy = w !== undefined && !startsNew(writes, w);
  const [pressed, setPressed] = useState<Pressed>();
  const o = w?.outcome;
  const now = order.findIndex((c) => c.id === pressed?.change.id);
  const stale = staleUndo(o);
  // What is read after the answer is in: the row is gone, a refused one stands at another revision, or the list cannot be read.
  const read = list.kind === "ok";
  const arrived = pressed !== undefined && o !== undefined && (stale
    ? !read || now < 0 || order[now]!.revision !== pressed.change.revision
    : (o.kind === "done" || (o.kind === "refused" && o.status === 404) ? now < 0 : true));

  const box = useRef<HTMLDivElement>(null);
  const answer = useRef<HTMLDivElement>(null);
  const moved = useRef<Outcome>(undefined);
  // The keyboard goes to the same row where it stayed, else to the row in its place, else to the answer; only where focus was lost.
  // Again where a later read takes away what was given the focus.
  const given = useRef<HTMLElement>(undefined);
  useEffect(() => {
    if (!arrived || (moved.current === o && given.current?.isConnected !== false)) return;
    moved.current = o;
    given.current = undefined;
    if (!focusLost(document.activeElement, document.body)) return;
    const buttons = [...box.current!.querySelectorAll<HTMLButtonElement>("button[data-undo]")];
    const next = buttons[now >= 0 ? now : Math.min(pressed.index, buttons.length - 1)];
    given.current = next !== undefined && !next.disabled ? next : answer.current!;
    given.current.focus();
  });

  const undo = (change: Change, label: string) => {
    setPressed({ change, label, index: order.findIndex((c) => c.id === change.id) });
    send(undoSpec(cluster, change, () => setRemoved((r) => new Set(r).add(change.id)), () => setN((x) => x + 1)));
  };

  return (
    <div ref={box}>
      <div ref={answer} tabIndex={-1} data-testid="undo-answer">{pressed !== undefined && w !== undefined && <UndoSaid w={w} label={pressed.label} read={arrived && read} now={order[now]} />}</div>
      {list.kind === "ok" && list.data.restarted && <Status testid="restarted">{RESTARTED}</Status>}
      {pending ?? (items.length === 0
        // Rows hidden here because the server said they are gone are no read of an empty list: another may wait by now.
        ? list.kind === "ok" && list.data.items.length > 0 ? <Status>{UNREAD}</Status> : <Status>{EMPTY}{(revision === undefined || revision >= PLACE_REVISION) && <> See what each machine gets today: <Ref to={configurationPath(cluster)}>Configuration</Ref></>}</Status>
        : <>
          {machinesPending}
          {gate !== undefined && <p id={why}>{gate}</p>}
          <Scroll label="Changes that wait">
            <Head cols={["Setting", "What happens", "Who", "When", "Undo"]} />
            {groups.map((g) => (
              <tbody key={g.key}>
                <tr className="place"><th scope="rowgroup" colSpan={5}>{g.machine === undefined ? g.title : <Ref to={`/machines/${g.machine}`}>{g.title}</Ref>}</th></tr>
                {g.changes.map((c) => {
                  const named = setting(c);
                  const item = itemCells(c, owners(c));
                  const label = `${shown(words(c) ?? `the change "${what(c, owners(c))}"`)}, ${g.title}`;
                  return (
                    <tr key={c.id}>
                      <th scope="row">{item?.[0] ?? (named === undefined ? "none" : <><span className="muted">{shown(named.title)}</span> {shown(named.name)}</>)}</th>
                      <td>{item?.[1] ?? <Happens change={c} />}</td>
                      <td><Who id={c.author} /></td>
                      <td>{when(c.at)}</td>
                      <td>
                        <button type="button" className="outline" data-undo aria-label={`Undo ${label}`} aria-describedby={gate === undefined ? undefined : why}
                          disabled={gate !== undefined || busy} onClick={() => undo(c, label)}>Undo</button>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            ))}
          </Scroll>
          {had !== undefined && <Comparisons cluster={cluster} changes={order} machines={known} placeOf={placeOf} read={n} readAgain={() => setN((x) => x + 1)} />}
        </>)}
    </div>
  );
}
