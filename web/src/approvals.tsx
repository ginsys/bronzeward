// The approvals page (ginsys/bronzeward#1509): /approvals. The proposed plans of every cluster the person reads, grouped by
// cluster, each ticked or not; one press records one approval for each plan ticked, all in one act (POST /approvals), and
// where the person wants it the same press then starts each approved plan's apply (POST /plans/{id}/apply-starts). Only the
// plans listed here are sent: a plan made, replaced or changed afterwards is not among them. The logic is approvals.ts.

import { type ReactNode, useCallback, useEffect, useRef, useState } from "react";
import type { components } from "./api/v1";
import { approvable, grouped, MAX_TOGETHER, refusedPlans, startable, STRINGS } from "./approvals.ts";
import { Change } from "./change.tsx";
import { Result, startsNew, useWrites } from "./forms.tsx";
import { ListHead, Panel } from "./layout.tsx";
import { Ref, useList, usePending, viewOf } from "./list.tsx";
import { recordedReasons } from "./approval.tsx";
import { safeWord } from "./safe.ts";
import { Action, useHoldsOn, useServerRevision } from "./shell.tsx";
import { when } from "./states.tsx";
import { ClusterLink, MachineById, useMachineText } from "./titles.tsx";
import { THE_MACHINE } from "./words.ts";
import { partlyTyped, span, WINDOW_CHANGE, WINDOW_PARTIAL, WINDOW_SEND_AFTER, windowFor, type WindowInput } from "./window.ts";
import { Write } from "./write.ts";

type S = components["schemas"];
type Plan = S["PlanBody"];
const enc = encodeURIComponent;

export const APPROVALS_NOTE = "Approve the proposed plans of several clusters in one press. Each plan shows what it changes before you tick it, and one approval is recorded for each plan ticked, all together or none. Only the plans listed here are approved: a plan made or changed after this list was read is not.";

// What a notice says of a start once the page that sent it is gone (ginsys/bronzeward#1530): which plan, and the way on. The plan is
// named by its machine, as the page names it. It holds when the start was refused or is unknown, so it does not say which.
export const startAbout = (machine: string) =>
  `This is the start of the apply of the plan for ${machine}. Show current state opens the plan: if it was not started, start it there, with a window that holds.`;

function Row({ p, chosen, choose, locked, may, now, named }: { p: Plan; chosen: boolean; choose: (on: boolean) => void; locked: boolean; may: boolean; now: number; named: (plan: string, machine: string) => void }) {
  const why = approvable(p, may, now);
  // The machine's name as this row read it, kept for a notice that outlives the page: the shell's notices read nothing.
  // MachineById asks no read for an identifier that is no machine's, so neither does this.
  const machine = useMachineText(viewOf(p.machine) === "machines" ? p.machine : undefined);
  useEffect(() => {
    if (machine !== undefined) named(p.id, machine);
  }, [named, p.id, machine]);
  const overwrite = p.operation === "apply-config" && p.driftRecord != null;
  return (
    <li data-testid="approval-row" data-plan={p.id} data-ticked={chosen}>
      <label>
        <input type="checkbox" checked={chosen && why === undefined} disabled={locked || why !== undefined} onChange={(e) => choose(e.target.checked)} />{" "}
        <MachineById id={p.machine} /> {safeWord(p.operation)}, expires {when(p.expiresAt)}
      </label>{" "}
      <Ref to={`/plans/${enc(p.id)}`}>Open the plan</Ref>
      <details open>
        <summary>What it changes</summary>
        <Change p={p} />
      </details>
      {why !== undefined && <p data-testid="approval-left-out">{why}</p>}
      {overwrite && <p data-testid="approval-overwrite">{STRINGS.overwrites}</p>}
    </li>
  );
}

// A plan named in an answer: its link, and the machine and cluster it is for when the list read them.
function Named({ id, known, cluster }: { id: string; known: ReadonlyMap<string, Plan>; cluster?: string }) {
  const p = known.get(id);
  const of = p?.cluster ?? cluster;
  return (
    <>
      <Ref to={`/plans/${enc(id)}`}>Plan</Ref>
      {p !== undefined && <> for <MachineById id={p.machine} /></>}
      {of !== undefined && <> of <ClusterLink id={of} /></>}
    </>
  );
}

// What the act answered: one approval for each plan, with the reasons recorded, then what each start did.
function Answer({ approval, starts, known }: { approval: Write | undefined; starts: readonly { plan: string; w: Write }[]; known: ReadonlyMap<string, Plan> }) {
  const refused = approval?.outcome?.kind === "refused" ? refusedPlans(approval.outcome.problem) : [];
  return (
    <div data-testid="approvals-answer" tabIndex={-1}>
      <Result w={approval} done={(data) => {
        const b = data as S["ApprovedTogetherBody"];
        return (
          <>
            Approved {b.approvals.length} plan{b.approvals.length === 1 ? "" : "s"} in one act, {when(b.at)}.
            <ul>{b.approvals.map((a) => <li key={a.id} data-testid="approval-given"><Named id={a.plan} known={known} />: {recordedReasons(a)}{a.unseenOverwrite && ` ${STRINGS.overwritesRecorded}`}</li>)}</ul>
          </>
        );
      }} />
      {refused.length > 0 && (
        <ul data-testid="approval-refused">
          {refused.map((r) => <li key={r.plan}><Named id={r.plan} known={known} {...(r.cluster !== undefined && { cluster: r.cluster })} />: {r.text}</li>)}
          <li>{STRINGS.noneApproved}</li>
        </ul>
      )}
      {starts.length > 0 && (
        <ul data-testid="approval-starts">
          {starts.map(({ plan, w }) => <li key={plan}><Named id={plan} known={known} />: <Result w={w} done={(data) => {
            const s = data as S["ApplyStartBody"];
            return s.window == null ? STRINGS.started : `Apply started. Bronzeward commits the plan only ${span(s.window)}, and checks the plan again first. ${WINDOW_SEND_AFTER}`;
          }} /></li>)}
        </ul>
      )}
    </div>
  );
}

export function Approvals(): ReactNode {
  const writes = useWrites()!;
  const holds = useHoldsOn("warden");
  const revision = useServerRevision();
  const [list] = useList<Plan>("/plans", "state=proposed", true);
  const pending = usePending(list, "plans");
  const [chosen, setChosen] = useState<ReadonlySet<string>>(new Set());
  const [start, setStart] = useState(false);
  // The window every start gets (ginsys/bronzeward#1514): the two datetime-local fields, and what is wrong with them.
  const [from, setFrom] = useState("");
  const [until, setUntil] = useState("");
  const fromField = useRef<HTMLInputElement>(null);
  const untilField = useRef<HTMLInputElement>(null);
  const [note, setNote] = useState<string | undefined>();
  const [busy, setBusy] = useState(false);
  const [approval, setApproval] = useState<Write>();
  const [starts, setStarts] = useState<readonly { plan: string; w: Write }[]>([]);
  // The plans an act approved: the list does not read again after a write, so they stay in it as proposed, and a later act
  // that ticked one would be refused. They are left off the page; the answer still names them.
  const [gone, setGone] = useState<ReadonlySet<string>>(new Set());
  const sent = useRef<readonly string[]>([]);
  // The epoch of the reads the list was drawn from: the act is sent under it, so a recovery between the read and the
  // press refuses the act instead of approving plans nobody looked at under the new epoch.
  const shownAt = useRef<string | undefined>(undefined);
  const live = useRef(true);
  // Every plan the list has shown, so the answer still names a plan the list no longer holds once it is approved.
  const seen = useRef(new Map<string, Plan>());
  // The machine each plan listed is named by, as text: a notice of a start sent after the page was left says which plan it was for.
  const machines = useRef(new Map<string, string>());
  const named = useCallback((plan: string, machine: string) => void machines.current.set(plan, machine), []);
  useEffect(() => {
    live.current = true;
    return () => void (live.current = false);
  }, []);
  // What an act approved is no longer to be ticked or listed, whether the press or a [Repeat exactly] of it was answered:
  // pressing again sends nothing it already did.
  useEffect(() => {
    if (approval?.outcome?.kind !== "done") return;
    setChosen(new Set());
    setGone((was) => new Set([...was, ...sent.current]));
  }, [approval, approval?.outcome?.kind]);
  const read = list.kind === "ok" ? list.data.items : undefined;
  for (const p of read ?? []) seen.current.set(p.id, p);
  useEffect(() => {
    if (read !== undefined) shownAt.current = writes.client?.currentEpoch;
  }, [read, writes]);
  if (list.kind !== "ok" || read === undefined) return <><ListHead heading="Approve plans" note={APPROVALS_NOTE} />{pending}</>;

  const items = read.filter((p) => !gone.has(p.id));
  const now = Date.now();
  const byId = new Map(items.map((p) => [p.id, p]));
  const picked = items.filter((p) => chosen.has(p.id) && approvable(p, holds(p.cluster), now) === undefined);
  const held = approval !== undefined && !startsNew(writes, approval);
  const choose = (id: string, on: boolean) => setChosen((was) => new Set(on ? [...was, id] : [...was].filter((x) => x !== id)));
  const press = async () => {
    const ids = picked.map((p) => p.id);
    // A start with a window the fields do not make is refused before the act, so no plan is approved for a start that cannot follow.
    // A field typed in part reads as empty, so two of them would read as "apply now": the browser's own word for it is asked first.
    const input: WindowInput = !start ? { kind: "now" } : partlyTyped(fromField.current, untilField.current) ? { kind: "problem", text: WINDOW_PARTIAL } : windowFor(from, until, revision);
    setNote(input.kind === "problem" ? input.text : undefined);
    if (input.kind === "problem") return;
    sent.current = ids;
    // The starts the act asks for belong to its approval write, not to this page: they are sent once when that write is answered, whether the
    // press read the answer or a [Repeat exactly] of a lost answer settled it later, after the page was left. The window is the one the fields made now.
    const todo = start ? ids.filter((x) => startable(byId.get(x)!)) : [];
    const body = input.kind === "window" ? { window: input.window } : {};
    let running: Promise<void> | undefined;
    const begin = () =>
      (running ??= (async () => {
        for (const id of todo) {
          // Once the page is gone nothing here shows the start's answer, so its notice says which plan it was for and what to do (ginsys/bronzeward#1530).
          const s = new Write({
            method: "POST", path: `/plans/${enc(id)}/apply-starts`, body, resource: `/plans/${id}`,
            about: () => (live.current ? undefined : startAbout(machines.current.get(id) ?? THE_MACHINE)),
          });
          if (live.current) setStarts((was) => [...was, { plan: id, w: s }]);
          await writes.submit(s);
        }
      })());
    setBusy(true);
    setStarts([]);
    const w = new Write({
      method: "POST", path: "/approvals", body: { plans: ids }, resource: "/plans", ...(shownAt.current !== undefined && { epoch: shownAt.current }),
      // A repeat that settles after the press returned starts the applies on the page that is still shown: busy until they are sent, so
      // no second act overlaps them and none of them is listed under it.
      settled: (o) => {
        if (o.kind !== "done" || todo.length === 0) return;
        if (live.current) setBusy(true);
        void begin().then(() => live.current && setBusy(false));
      },
    });
    setApproval(w);
    await writes.submit(w);
    if (w.outcome?.kind === "done" && todo.length > 0) await begin();
    if (live.current) setBusy(false);
  };
  const groups = grouped(items);
  return (
    <>
      <ListHead heading="Approve plans" note={APPROVALS_NOTE} />
      {items.length === 0 && <p data-testid="approvals-none">{STRINGS.none}</p>}
      {groups.map((g) => (
        <Panel key={g.cluster} title={<ClusterLink id={g.cluster} />} label={`Plans of cluster ${g.cluster}`}>
          <ul className="approval-rows" aria-label="Proposed plans">
            {g.plans.map((p) => <Row key={p.id} p={p} chosen={chosen.has(p.id)} choose={(on) => choose(p.id, on)} locked={busy || held} may={holds(p.cluster)} now={now} named={named} />)}
          </ul>
        </Panel>
      ))}
      {items.length > 0 && (
        <Panel title="Approve">
          <p><label><input type="checkbox" checked={start} disabled={busy || held} onChange={(e) => setStart(e.target.checked)} /> {STRINGS.alsoStart}</label></p>
          <p>{STRINGS.windowHelp} {WINDOW_CHANGE}</p>
          <p>
            <label>Apply from <input type="datetime-local" name="from" ref={fromField} value={from} disabled={!start || busy || held} onChange={(e) => setFrom(e.target.value)} /></label>{" "}
            <label>until <input type="datetime-local" name="until" ref={untilField} value={until} disabled={!start || busy || held} onChange={(e) => setUntil(e.target.value)} /></label>
          </p>
          {note !== undefined && <p role="alert" data-testid="approvals-window-input">{note}</p>}
          <p data-testid="approvals-sentence">{STRINGS.sentence(picked.length)}</p>
          <p><Action label={picked.length === 1 ? "Approve 1 plan" : `Approve ${picked.length} plans`} needs={["warden"]} scope="anywhere" onClick={() => void press()} busy={busy || held || picked.length === 0 || picked.length > MAX_TOGETHER} /></p>
          {picked.length === 0 && <p data-testid="approvals-choose">{STRINGS.choose}</p>}
          {picked.length > MAX_TOGETHER && <p data-testid="approvals-too-many">{STRINGS.tooMany}</p>}
        </Panel>
      )}
      <Answer approval={approval} starts={starts} known={seen.current} />
    </>
  );
}
