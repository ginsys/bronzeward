// The "where you are, what next" line of the machine page (ginsys/bronzeward#860) and of the release review page
// (ginsys/bronzeward#1077), worded from
// docs/spec/operator-experience.md §2.3. It is drawn from one answer and from nothing else: the `step` of
// `GET /machines/{id}/position` (ginsys/bronzeward#879), which the server decides from facts read in one
// snapshot. A step this client does not know reads as `no-step`, and `no-step` draws no line: it claims neither
// "nothing to do" nor "unchanged" (§2.3).

import type { components } from "./api/v1";
import { LINES } from "./apply.ts";
import { Ref, useItem } from "./list.tsx";
import { driftPath, planFor, planPath } from "./plan.tsx";
import { Who } from "./principals.tsx";
import { safeWord } from "./safe.ts";
import { when } from "./states.tsx";
import { span, WINDOW_CHANGE } from "./window.ts";

// A plan a windowed rule approved reads the same step as one a person started with a window: the position names no approver.
const RULE_PLAN_NOT_STARTED = "For a plan a standing rule approved, which has no start and which nobody starts: revoke its approval or the rule first, and make the new plan on the apply page, which no rule approves.";
import { DECIDE_ON_THE_CHANGE, NOT_MANAGED_YET } from "./words.ts";

export type Position = components["schemas"]["PositionBody"];

export interface Step { text: string; links: { to: string; label: string; id: string }[] }

export const NOT_MANAGED_YET_STEP =
  `${NOT_MANAGED_YET}: no Desired and no Applied configuration is recorded for this machine. Next: import its configuration. An import reads the node and writes nothing to it.`;

// What holds an approved plan, by the plan's kind (§2.3): an apply-config plan waits for a frozen machine, a scope
// state the scope-state rule refuses and another machine's rollout holder; an adopt plan waits only for the machine
// scope and the scope-state rule. In recovery mode only a `released` scope admits a plan.
export function held(p: Position, recovery = false): string[] {
  const out: string[] = [];
  const scope = p.machine.scopeState;
  if (p.plan?.operation === "apply-config" && p.machine.frozen) out.push("the machine is frozen");
  if (scope !== "normal" && scope !== "released") out.push(`the machine's scope state is ${safeWord(scope)}`);
  else if (recovery && scope !== "released") out.push("the server is in recovery mode and the machine's scope is not released");
  if (p.plan?.operation === "apply-config" && p.rolloutHeldBy !== null) out.push("another machine's operation holds the cluster's rollout scope");
  return out;
}

// The creation page for the plan the machine's state offers for its Desired release (the same choice the release
// page's plan button makes); the machine's plans where it offers none.
function needsPlanLinks(p: Position): Step["links"] {
  const m = p.machine.id;
  const kind = p.machine.desired === null ? undefined : planFor(p.machine.desired, p.machine);
  if (p.machine.desired === null || kind === undefined) return [{ to: `/plans?machine=${m}`, label: "Plans for this machine", id: m }];
  return [{ to: planPath(p.machine.desired, m, kind), label: kind === "adopt" ? "Create the adopt plan" : "Create the apply-config plan", id: m }];
}

// The line for a position, or undefined for `no-step` and for a value this client does not know.
export function nextStep(p: Position, recovery = false): Step | undefined {
  const m = p.machine.id;
  const ing = p.ingestion === null ? [] : [{ to: `/ingestions/${p.ingestion.id}`, label: "The import", id: p.ingestion.id }];
  const op = p.operation === null ? [] : [{ to: `/operations/${p.operation.id}`, label: "The operation", id: p.operation.id }];
  const plan = p.plan === null ? [] : [{ to: `/plans/${p.plan.id}`, label: "The plan", id: p.plan.id }];
  switch (p.step) {
    case "not-handed-over":
      return { text: NOT_MANAGED_YET_STEP, links: [{ to: `/ingestions/new?machine=${m}`, label: "Import this machine", id: m }] };
    case "import-stalled":
      return { text: "An import's runner has stopped: its lease lapsed and its staging is encrypted. Next: take it over to resume it, or abandon it.", links: ing };
    case "import-running":
      return { text: "An import of this machine is running.", links: ing };
    case "import-paused":
      return { text: "An import waits for review of the staged change.", links: ing };
    case "draft-to-publish":
      return {
        text: "The import is stored in an open draft. Next: publish it; that makes its release this machine's Desired release. Publishing sends nothing to the machine.",
        links: p.draft === null ? [] : [{ to: `/drafts/${p.draft.id}`, label: "The draft", id: p.draft.id }],
      };
    case "needs-plan":
      return {
        text: "A release is selected and not yet applied. Next: create a plan. With no Applied configuration the plan is an adopt (it accepts the configuration the node already runs); with an Applied configuration and no open drift it is an apply-config (it sends the release). The server refuses the other kind in each case.",
        links: needsPlanLinks(p),
      };
    case "awaiting-approval":
      return {
        text: p.plan?.approvalCurrent === false ? "A plan waits for approval. Its approval is from an earlier epoch: the plan must be approved again." : "A plan waits for approval.",
        links: plan,
      };
    case "awaiting-apply": {
      const why = held(p, recovery);
      return {
        text: "A plan is approved. It waits for a warden to start the apply, and nothing has been sent." + (why.length === 0 ? "" : ` Held now: ${why.join("; ")}.`),
        links: plan,
      };
    }
    case "awaiting-window": {
      const why = held(p, recovery);
      return {
        text: `A plan is approved with a window that has not opened, so nothing has been sent. ${p.plan?.applyWindow == null ? "" : `${span(p.plan.applyWindow)}. `}${WINDOW_CHANGE} ${RULE_PLAN_NOT_STARTED}` +
          (why.length === 0 ? "" : ` Held now: ${why.join("; ")}.`),
        links: plan,
      };
    }
    case "window-closed":
      return {
        text: `A plan is approved, but its window has passed, or none opens before the plan or the rule that approved it expires, so it is not committed. ${p.plan?.applyWindow == null ? "" : `${span(p.plan.applyWindow)}. `}Next: make a new plan (the apply page makes one no rule approves), approve it and start its apply.`,
        links: plan,
      };
    case "awaiting-dispatch": {
      const why = held(p, recovery);
      const w = p.plan?.applyWindow;
      return {
        text: "A plan is approved and its approval is current." + (w?.state === "open" ? ` Its window is open: ${span(w)}, and the controller commits it only while the window is open.` : "") +
          " The controller runs it when its gates allow." + (why.length === 0 ? "" : ` Held now: ${why.join("; ")}.`),
        links: plan,
      };
    }
    case "operation-in-flight":
      return { text: `An operation is changing this machine (${p.operation == null ? "in flight" : safeWord(p.operation.state)}). Next: wait for it to end.`, links: op };
    case "operation-unresolved":
      return {
        text: "An operation on this machine is unresolved: its outcome is not yet established. The controller keeps examining it and may settle it or classify it safe to retry on its own. This page offers no retry action; an admin decides only an operation that stays unresolved.",
        links: op,
      };
    case "drift-open":
      return { text: "The node differs from what Bronzeward recorded. Next: adopt the node's configuration, or revert it.", links: [{ to: driftPath(m), label: DECIDE_ON_THE_CHANGE, id: m }] };
    default:
      return undefined; // no-step, or a step a later API revision added
  }
}

export function NextStepLine({ step }: { step: Step | undefined }) {
  if (step === undefined) return null;
  return (
    <p data-testid="next-step">
      {step.text}{" "}
      {step.links.map((l, i) => <span key={l.to}>{i > 0 && " · "}<Ref to={l.to}>{l.label}</Ref></span>)}
    </p>
  );
}

export const NextStep = ({ position, recovery = false }: { position: Position | undefined; recovery?: boolean | undefined }) =>
  <NextStepLine step={position === undefined ? undefined : nextStep(position, recovery)} />;

// Who prepared the plan the position names, and when (ginsys/bronzeward#1159): the position carries the plan's identifier
// and not its creator, so the plan is read. It is the machine page's answer for a plan nobody here can name the
// identifier of (a creation whose outcome was unknown); a plan whose read never answered draws nothing. The component
// is keyed by the plan, so a position that moves to another plan never shows the first plan's preparer.
export function PlanPreparedBy({ position }: { position: Position | undefined }) {
  return position?.plan != null ? <PreparedBy key={position.plan.id} id={position.plan.id} /> : null;
}
function PreparedBy({ id }: { id: string }) {
  const p = useItem<components["schemas"]["PlanBody"]>(`/plans/${encodeURIComponent(id)}`);
  if (p.kind !== "ok" || p.data.createdBy == null) return null;
  return <p data-testid="next-step-by">{LINES.preparedBy} <Who id={p.data.createdBy.principal} /> on {when(p.data.createdAt)}.</p>;
}
