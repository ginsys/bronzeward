// The plan list and the parts of the plan page that need a plan's operation or approval (docs/design/console-pages.md
// §5.13 and §5.14, ginsys/bronzeward#1352), in look C: groups with counts as filters, a state badge, one next step. What each
// says is plan-state.ts's; this file reads and draws. A committed plan's group needs its operation and an approved plan's
// needs its approval and the identity's epoch: one read each, through the titles' store (four at a time, each path once for a
// view). The plan page itself follows a committed plan's operation until it ends (`OperationScope`,
// `FollowOperation`). The text shows no identifier.

import { createContext, type ReactNode, useCallback, useContext, useEffect, useMemo, useReducer, useRef, useState } from "react";
import type { components } from "./api/v1";
import { bodiesOf, genOf } from "./bodies.ts";
import { NextBar, StateBadge } from "./cluster-page.tsx";
import { EmptyList, Head, More, Ref, Scroll, useList, usePending, useReads, useSettled } from "./list.tsx";
import { Panel } from "./layout.tsx";
import type { Position } from "./nextstep.tsx";
import { poll } from "./plan.tsx";
import { awaitsFirstApply, barOf, ended, type Facts, GROUPS, type Group, namesCause, needsApproval, needsOperation, type Read, resultOf, stateOf, whenOf } from "./plan-state.ts";
import { Who } from "./principals.tsx";
import { safeWord } from "./safe.ts";
import { Status, when } from "./states.tsx";
import { importedConfigurationTitle } from "./titles.ts";
import { machineText } from "./machines.tsx";
import { Named, PlanRef, useBody, useMachineText } from "./titles.tsx";
import { THE_MACHINE } from "./words.ts";

type S = components["schemas"];
type Plan = S["PlanBody"];
const enc = encodeURIComponent;

// The paths a plan's group is read from.
export const pathsOf = (p: Plan): string[] => [
  ...(needsOperation(p) ? [`/operations/${enc(p.committedOperation!)}`] : []),
  ...(needsApproval(p) ? [`/approvals/${enc(p.approval!)}`, "/identity"] : []),
];

// The facts of a plan from the bodies read so far: `get` answers undefined while a path is pending and null for a read that gave no body.
export function factsOf(p: Plan, get: (path: string) => unknown): Facts {
  const operation = needsOperation(p) ? (get(`/operations/${enc(p.committedOperation!)}`) as Read<S["OperationBody"]>) : p.state === "committed" ? null : undefined;
  let current: Facts["current"];
  if (p.state === "approved") {
    if (p.approval === null) current = null;
    else {
      const a = get(`/approvals/${enc(p.approval)}`) as Read<S["ApprovalBody"]>, me = get("/identity") as Read<{ epoch: string }>;
      current = a === undefined || me === undefined ? undefined : a === null || me === null ? null : a.epoch === me.epoch;
    }
  }
  return { plan: p, operation, current };
}

// Reads each path once through the page's store and draws again as an answer arrives.
function useBodies(paths: readonly string[]): ReadonlyMap<string, unknown> {
  const { client, view, again, settle, undropped } = useReads();
  const bodies = bodiesOf(client);
  const gen = genOf(view, again);
  const key = paths.join("\n");
  const [, tick] = useReducer((n: number) => n + 1, 0);
  useEffect(() => bodies.subscribe(tick), [bodies]);
  useEffect(() => {
    const live = undropped();
    bodies.want(gen, key === "" ? [] : key.split("\n"), (res) => void settle(res, () => {}, live, () => false));
  }, [bodies, gen, key, settle, undropped]);
  return new Map(paths.map((p) => [p, bodies.get(gen, p)]));
}

// The plan page's one read of a committed plan's operation, shared by the badge, the next step, the result panel and the
// controls (ginsys/bronzeward#1352). The list reads each operation once through the titles' store; a page that holds
// this scope reads the operation itself and again until it has ended, so no part of the page keeps saying "Running".
type Held = { path: string; operation: Read<S["OperationBody"]> };
const Followed = createContext<{ held: Held | undefined; put: (path: string, operation: Read<S["OperationBody"]>) => void } | undefined>(undefined);

export function OperationScope({ children }: { children: ReactNode }) {
  const [held, setHeld] = useState<Held>();
  // An answer that gave no body keeps the body the page already shows; a read the shell dropped changes nothing.
  const put = useCallback((path: string, operation: Read<S["OperationBody"]>) => {
    if (operation === undefined) return;
    setHeld((was) => (operation === null && was?.path === path && was.operation != null ? was : { path, operation }));
  }, []);
  const value = useMemo(() => ({ held, put }), [held, put]);
  return <Followed.Provider value={value}>{children}</Followed.Provider>;
}

// Reads the operation of a committed plan, and reads it again 5 s after each answer until it has ended (`poll`, plan.tsx:
// the timer starts only when the last read settled). Draws nothing.
export function FollowOperation({ p }: { p: Plan }) {
  const scope = useContext(Followed);
  const settled = useSettled();
  const [round, setRound] = useState(0);
  const timer = useMemo(() => poll(() => setRound((n) => n + 1)), []);
  useEffect(() => timer.stop, [timer]);
  const path = needsOperation(p) ? `/operations/${enc(p.committedOperation!)}` : undefined;
  const put = scope?.put;
  // The scope outlives this component: a reread of the plan that failed leaves the operation's last body behind, and a body that
  // ended needs no further read when the page comes back.
  const kept = scope?.held;
  const held = kept !== undefined && kept.path === path ? kept.operation : undefined;
  const over = ended(held);
  // Whether the page already shows a body for this operation. Without one, a read that never reached the server says so, as
  // the shell does for any first read; with one, the shell keeps what is shown.
  const shown = held != null;
  const shownNow = useRef(shown);
  shownNow.current = shown;
  useEffect(() => {
    timer.stop();
    if (path === undefined || put === undefined || over) return;
    let live = true;
    void (async () => {
      const res = await settled<S["OperationBody"]>(path, () => live, () => shownNow.current);
      if (!live) return;
      const operation = res === undefined ? undefined : res.kind === "ok" ? res.data : null;
      put(path, operation);
      if (!ended(operation)) timer.settled();
    })();
    return () => void (live = false);
  }, [path, round, settled, timer, put, over]);
  return null;
}

export function usePlanFacts(p: Plan): Facts {
  const scope = useContext(Followed);
  const followed = scope !== undefined && needsOperation(p);
  const got = useBodies(pathsOf(p).filter((path) => !(followed && path.startsWith("/operations/"))));
  const own = followed ? `/operations/${enc(p.committedOperation!)}` : undefined;
  return factsOf(p, (path) => (path === own ? (scope!.held?.path === own ? scope!.held.operation : undefined) : got.get(path)));
}

// /plans: the groups, the counts that filter, and for each plan its name, state, what happens next and when. The first
// answer waits for every read; a plan a later page adds sits in "Reading" until its own reads answer.
export function PlanTable({ query, empty }: { query: string; empty: string }) {
  const [list, more, busy] = useList<Plan>("/plans", query, false);
  const pending = usePending(list, "plans");
  const items = list.kind === "ok" ? list.data.items : [];
  const got = useBodies(items.flatMap(pathsOf));
  const [filter, setFilter] = useState<Group>();
  const settledOnce = useRef(false);
  if (list.kind !== "ok") return pending;
  const rows = items.map((p) => {
    const f = factsOf(p, (path) => got.get(path));
    return { p, f, s: stateOf(f) };
  });
  if (rows.every((r) => r.s !== undefined)) settledOnce.current = true;
  if (!settledOnce.current && rows.length > 0) return <Status>Loading each plan's state</Status>;
  const count = (g: Group | "reading") => rows.filter((r) => (r.s?.group ?? "reading") === g).length;
  const groups = [...GROUPS, { key: "reading" as const, title: "Reading" }].filter((g) => count(g.key) > 0);
  const shown = groups.some((g) => g.key === filter) ? filter : undefined;
  const chip = (key: Group | undefined, text: string) => (
    <button key={key ?? "all"} type="button" className="outline chip" aria-pressed={shown === key} onClick={() => setFilter(key)}>{text}</button>
  );
  if (items.length === 0 && more === undefined) return <EmptyList list={list.data} text={empty} />;
  return (
    <>
      <div className="chips" role="group" aria-label="Plans by group">
        {chip(undefined, `All ${rows.length}`)}
        {groups.filter((g): g is { key: Group; title: string } => g.key !== "reading").map((g) => chip(g.key, `${g.title} (${count(g.key)})`))}
      </div>
      {more !== undefined && <p className="muted" data-testid="chip-scope">The counts are of the plans shown.</p>}
      <Scroll label="Plans">
        <Head cols={["Plan", "State", "What happens next", "When"]} />
        {groups.filter((g) => shown === undefined || g.key === shown).map((g) => (
          <tbody key={g.key}>
            <tr><th scope="rowgroup" colSpan={4}>{g.title}</th></tr>
            {rows.filter((r) => (r.s?.group ?? "reading") === g.key).map(({ p, f, s }) => (
              <tr key={p.id}>
                <th scope="row"><PlanRef p={p} /></th>
                <td>{s === undefined ? "Reading its state" : <StateBadge of={s} />}</td>
                <td>{s?.next ?? ""}</td>
                <td>{s === undefined ? "" : whenOf(f)}</td>
              </tr>
            ))}
          </tbody>
        ))}
      </Scroll>
      <More list={list.data} shown={items.length} more={more} busy={busy} />
    </>
  );
}

// The plan page's badge, beside its title, once what it needs is read.
export function PlanBadge({ p }: { p: Plan }) {
  const s = stateOf(usePlanFacts(p));
  return s === undefined ? null : <p data-testid="plan-state-badge"><StateBadge of={s} /></p>;
}

// The plan page's one next step. A proposed plan's and a plan's that waits to start name the machine. A proposed plan's bar reads
// it; an approved plan's page reads it already and passes what it read in `machine` (A8 rule 2: undefined while pending, null for
// a read that gave no body). The other states ask the titles' store for nothing.
export function PlanBar({ p, machine: approved }: { p: Plan; machine?: S["MachineBody"] | null | undefined }) {
  const f = usePlanFacts(p);
  const names = p.state === "proposed" || p.awaitsApplyStart;
  const proposed = useMachineText(p.state === "proposed" ? p.machine : undefined);
  const machine = p.state === "proposed" ? proposed : approved === undefined ? undefined : approved === null ? THE_MACHINE : machineText(approved);
  // Where the server names the cause of a withheld change, the words come from the plan and only the machine's name is read: the
  // reads below say it from the machine's state, for a plan that names none (an older server, or one stored before revision 38).
  const named = namesCause(p) !== undefined;
  // The same path the text above asks for: the titles' store reads it once.
  const body = useBody<S["MachineBody"]>(p.state === "proposed" && !named ? `/machines/${enc(p.machine)}` : undefined);
  // An apply operation that holds the machine's scope is performing the first apply: this plan is not that first apply, so it keeps the ordinary words.
  // The first-apply words need a position read that answered and names no operation: a pending read draws no bar (no sentence to take back), a failed one the ordinary words.
  const held = useBody<Position>(p.state === "proposed" && !named ? `/machines/${enc(p.machine)}/position` : undefined);
  const first = awaitsFirstApply(body);
  const bar = names && (machine === undefined || (first && held === undefined)) ? undefined : barOf(f, machine ?? THE_MACHINE, first && held != null && held.operation == null);
  return bar === undefined ? null : <NextBar bar={bar} cluster={p.cluster} />;
}

// What a committed plan's operation did, as facts: when it was committed, the release it applied, its cause, and the operation.
export function WhatHappened({ p }: { p: Plan }) {
  const { operation: op } = usePlanFacts(p);
  if (op == null) return null;
  const r = resultOf(op);
  return (
    <Panel title="What happened">
      <dl>
        <dt>Committed</dt><dd>{when(op.createdAt)}</dd>
        {r.release !== undefined && <><dt>Release applied</dt><dd><Named id={r.release} /></dd></>}
        {r.cause !== undefined && <><dt>Cause</dt><dd>{r.cause}</dd></>}
        <dt>Operation</dt><dd><Ref to={`/operations/${enc(op.id)}`}>Open the operation</Ref></dd>
      </dl>
    </Panel>
  );
}

// Cancel plan and Revoke approval last, and not for a plan whose operation has ended: nothing is left to cancel or revoke
// (the API and the command line still accept both).
// A committed plan's controls wait for its operation's read: drawn first, they would go again once it read as ended.
export function Closing({ p, children }: { p: Plan; children: ReactNode }) {
  const { operation } = usePlanFacts(p);
  return (needsOperation(p) && operation === undefined) || ended(operation) ? null : <>{children}</>;
}

// Who approved: the person, or "a standing rule".
export function ApprovedBy({ p }: { p: Plan }) {
  const a = useBody<S["ApprovalBody"]>(p.approval === null ? undefined : `/approvals/${enc(p.approval)}`);
  if (p.approval === null) return "not approved";
  if (a === undefined) return "reading the approval";
  if (a === null) return "not read";
  return a.approver == null ? <>approved by a standing rule</> : <>approved by <Who id={a.approver.principal} /> ({safeWord(a.approver.role)})</>;
}

// The imported configuration the plan's baseline came from, by its machine and day; nothing where either is not read.
export function Baseline({ id }: { id: string }) {
  const b = useBody<{ machine?: string; createdAt?: string }>(`/import-base-revisions/${enc(id)}`);
  const machine = useMachineText(b?.machine);
  if (b == null || b.createdAt === undefined || machine === undefined || machine === THE_MACHINE) return null;
  return <><dt>Based on</dt><dd><Ref to={`/import-base-revisions/${enc(id)}`}>{importedConfigurationTitle(machine, b.createdAt)}</Ref></dd></>;
}
