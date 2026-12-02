// The plan list and the parts of the plan page that need a plan's operation or approval (docs/design/console-pages.md
// §5.13 and §5.14, ginsys/bronzeward#1352), in look C: groups with counts as filters, a state badge, one next step. What each
// says is plan-state.ts's; this file reads and draws. A committed plan's group needs its operation and an approved plan's
// needs its approval and the identity's epoch: one read each, through the titles' store (four at a time, each path once for a
// view). The text shows no identifier.

import { type ReactNode, useEffect, useReducer, useRef, useState } from "react";
import type { components } from "./api/v1";
import { bodiesOf, genOf } from "./bodies.ts";
import { NextBar, StateBadge } from "./cluster-page.tsx";
import { EmptyList, Head, More, Ref, Scroll, useList, usePending, useReads } from "./list.tsx";
import { Panel } from "./layout.tsx";
import { barOf, ended, type Facts, GROUPS, type Group, needsApproval, needsOperation, type Read, resultOf, stateOf, whenOf } from "./plan-state.ts";
import { Who } from "./principals.tsx";
import { safeWord } from "./safe.ts";
import { Status, when } from "./states.tsx";
import { importedConfigurationTitle } from "./titles.ts";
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

export function usePlanFacts(p: Plan): Facts {
  const got = useBodies(pathsOf(p));
  return factsOf(p, (path) => got.get(path));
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

// The plan page's one next step. Only a proposed plan's names its machine, so only it reads the machine: an approved plan's page
// reads it already (A8 rule 2), and the other states ask the titles' store for nothing.
export function PlanBar({ p }: { p: Plan }) {
  const f = usePlanFacts(p);
  const machine = useMachineText(p.state === "proposed" ? p.machine : undefined);
  const bar = p.state === "proposed" && machine === undefined ? undefined : barOf(f, machine ?? THE_MACHINE);
  return bar === undefined ? null : <NextBar bar={bar} />;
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
        <dt>Operation</dt><dd><Ref to={`/operations/${enc(op.id)}`} id={op.id} plain>Open the operation</Ref></dd>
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
  return <><dt>Based on</dt><dd><Ref to={`/import-base-revisions/${enc(id)}`} id={id} plain>{importedConfigurationTitle(machine, b.createdAt)}</Ref></dd></>;
}
