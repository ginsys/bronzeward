// What the plan list and the plan page say (docs/design/console-pages.md §5.13 and §5.14, ginsys/bronzeward#1352): the group,
// the badge and the next step of a plan, from the plan, its operation and whether its approval is current
// (execution and recovery §2 and §4). Nothing here reads, and no text holds an identifier. A fact not read gives no claim.

import type { components } from "./api/v1";
import type { Bar, BarAction, Tone } from "./cluster-state.ts";
import { operationNext, operationNow } from "./operation-words.ts";
import { planPath } from "./plan.tsx";
import { withKinds } from "./problems.tsx";
import { safeText, safeWord } from "./safe.ts";
import { when } from "./states.tsx";
import { ruleWindowReading, WINDOW_CHANGE, windowReading } from "./window.ts";

type S = components["schemas"];
type Plan = S["PlanBody"];
type Operation = S["OperationBody"];

// A read's answer: undefined while it has not answered, null where it gave no body.
export type Read<T> = T | null | undefined;
// `current` is whether the plan's approval was recorded in the current epoch (approval and identity read together).
export interface Facts { plan: Plan; operation: Read<Operation>; current: boolean | null | undefined }

export type Group = "needs" | "waiting" | "ran" | "wont" | "unread";
export const GROUPS: readonly { key: Group; title: string }[] = [
  { key: "needs", title: "Needs you" }, { key: "waiting", title: "Waiting for Bronzeward" }, { key: "ran", title: "Ran" },
  { key: "wont", title: "Will not run" }, { key: "unread", title: "Not read" },
];

export interface State { group: Group; word: string; tone: Tone; next: string }
const state = (group: Group, word: string, tone: Tone, next: string): State => ({ group, word, tone, next });

const NOT_READ = state("unread", "State not read", "grey", "Not read");
const WAITS = state("needs", "Waits for approval", "amber", "A warden approves it");
const RUNNING = state("waiting", "Running", "blue", "Wait for Bronzeward");
// What an operation that has ended did, as its plan's row says it (execution and recovery §4).
const ENDED: Record<string, State> = {
  completed: state("ran", "Done", "green", "Nothing to do"),
  rejected: state("ran", "Rejected", "red", "Create a new plan"),
  failed: state("ran", "Failed", "red", "Read the machine, then create a new plan"),
  cancelled: state("ran", "Cancelled", "grey", "Create a new plan if the change is still wanted"),
};
const WILL_NOT_RUN: Record<string, State> = {
  revoked: state("wont", "Revoked", "grey", "Nothing runs from it"),
  cancelled: state("wont", "Cancelled", "grey", "Nothing runs from it"),
  expired: state("wont", "Expired", "grey", "Nothing runs from it"),
};

// The plan's state, or undefined while a read it needs has not answered. A plan is in one group.
export function stateOf({ plan: p, operation: op, current }: Facts): State | undefined {
  switch (p.state) {
    case "proposed": return WAITS;
    case "approved":
      if (current === undefined) return undefined;
      if (current === null) return NOT_READ;
      if (!current) return { ...WAITS, next: "A warden approves it again" };
      if (p.awaitsApplyStart) return state("needs", "Waits to start", "amber", "A warden starts the apply");
      // A started plan with a window: not yet open, or closed before it was committed (the plan stays approved until it expires).
      if (p.applyStart?.window?.state === "before") return state("waiting", "Waits for its window", "blue", `Its window opens ${when(p.applyStart.window.from)}; Bronzeward commits it only inside the window`);
      if (p.applyStart?.window?.state === "closed") return state("wont", "Window closed", "grey", "Nothing runs from it");
      // A plan a windowed rule approved has no start: the rule's window is the plan's applyWindow (API revision 46).
      if (p.applyWindow?.state === "before") return state("waiting", "Waits for the rule's window", "blue", `The rule's window opens ${when(p.applyWindow.from)}; Bronzeward commits it only inside the window`);
      if (p.applyWindow?.state === "closed") return state("wont", "Rule window too late", "grey", "Nothing runs from it");
      return state("waiting", "Approved", "blue", "Bronzeward runs it when its checks pass");
    case "committed":
      if (p.committedOperation === null || op === null) return NOT_READ;
      if (op === undefined) return undefined;
      if (op.state === "unresolved") return state("waiting", "Outcome unknown", "red", "Bronzeward keeps examining it");
      if (op.state === "committed" || op.state === "sending" || op.state === "verifying") return RUNNING;
      return own(ENDED, op.state) ?? unknown(op.state);
    default: return own(WILL_NOT_RUN, p.state) ?? unknown(p.state);
  }
}
// A state this client does not know claims nothing: the word as the server wrote it where that is safe text (A8 rule 6).
const unknown = (word: string) => state("unread", safeWord(word), "grey", "Not read");
const own = (table: Record<string, State>, key: string): State | undefined => (Object.hasOwn(table, key) ? table[key] : undefined);

// What a plan's reads are for: an operation of a committed plan, the approval of an approved one.
export const needsOperation = (p: Plan) => p.state === "committed" && p.committedOperation !== null;
export const needsApproval = (p: Plan) => p.state === "approved" && p.approval !== null;
// The operation has ended: the plan has nothing left to cancel or revoke on its page.
export const ended = (op: Read<Operation>) => op != null && own(ENDED, op.state) !== undefined;

// The time a plan's row shows. The operation's `createdAt` is its commitment, not its end.
export function whenOf({ plan: p, operation: op }: Facts): string {
  if (p.state === "proposed" || p.state === "approved") return `expires ${when(p.expiresAt)}`;
  if (p.state === "committed" && op != null) return `committed ${when(op.createdAt)}`;
  if (p.state === "expired") return `expired ${when(p.expiresAt)}`;
  return `created ${when(p.createdAt)}`;
}

const TERMINAL: Record<string, (p: Plan) => string> = {
  expired: (p) => `Expired at ${when(p.expiresAt)}. Nothing runs from it.`,
  cancelled: () => "Cancelled. Nothing runs from it.",
  revoked: () => "Revoked: its approval, the approving identity or the rule that approved it ended. Nothing runs from it.",
};

const newPlan = (p: Plan): BarAction => ({ to: planPath(p.release, p.machine, p.operation === "adopt" ? "adopt" : "apply-config"), label: "Create a new plan", needs: ["publisher"], filled: false });
const say = (text: string, action?: BarAction): Bar => ({ stage: undefined, label: "Next step", text, action });

// An adopted machine whose first apply has not converged runs the node's own text (`applied.source` is "adoption", as the
// database stores it), which the server cannot redact and compare with a release, so it withholds the change of an apply
// plan (internal/api/plans.go, `planDiffFrom`). The page says the case from the machine, not from a cause the plan names.
// An open change on the machine ends it: the node no longer runs what was read from it.
export const awaitsFirstApply = (m: Pick<S["MachineBody"], "applied" | "pendingConvergence" | "openDrift"> | null | undefined): boolean =>
  m != null && m.applied?.source === "adoption" && m.pendingConvergence && m.openDrift == null;

// Why the server withheld a plan's change, when it says so and this client knows the value (API revision 38, persistence and
// API §3.2.1). A reason that is absent (an older server, or a plan stored before the revision) or unknown claims nothing: the
// page then reads the machine and says what it said before.
export type Reason = NonNullable<S["PlanDiff"]["withheldReason"]>;
const REASONS: readonly string[] = ["hidden", "no-redacted-form", "pending-convergence", "unpairable"] satisfies readonly Reason[];
export function reasonOf(d: S["PlanDiff"] | null | undefined): Reason | undefined {
  const r: unknown = d?.withheld === true ? d.withheldReason : undefined;
  return typeof r === "string" && REASONS.includes(r) ? (r as Reason) : undefined;
}
// A revert of an open change is pending convergence because the machine drifted, which "its first apply" would misdescribe: it
// keeps the ordinary sentence, and an adopt plan has its own words.
export const namesCause = (p: Plan): Reason | undefined => {
  const r = p.operation === "adopt" ? undefined : reasonOf(p.evidence.diff);
  return r === "pending-convergence" && p.driftRecord != null ? undefined : r;
};

// The cause, in the sentence "This change cannot be shown<lead>: <why>. <then>". The `then` is what the cause means for what comes next.
const CAUSES: Record<Reason, { lead: string; why: string; then: string }> = {
  "pending-convergence": { lead: "", why: "the machine still runs the configuration read from the node", then: "Later changes may be shown once its first apply has converged." },
  "no-redacted-form": { lead: "", why: "no redacted form exists of one of the two releases", then: "Nothing will make it readable." },
  unpairable: { lead: "", why: "one of the two configurations does not parse or holds an alias, so they cannot be compared", then: "Nothing will make it readable." },
  hidden: { lead: " to you", why: "a warden hid a stored copy it was compiled from", then: "A warden may read it." },
};

// The plan page's one next step. Approve stands after the change it approves (§2.2), so the bar for a plan that waits
// carries no button. `firstApply`: the plan is an apply plan for a machine that awaits its first apply. Undefined while a
// read has not answered.
export function barOf(f: Facts, machine: string, firstApply = false): Bar | undefined {
  const s = stateOf(f);
  if (s === undefined) return undefined;
  const { plan: p, operation: op } = f;
  if (s.group === "unread") return say("No step is named: what this plan's state means was not read.");
  if (s.group === "needs" && p.awaitsApplyStart) return say(`Waits for a warden to start the apply. Nothing has been sent to ${machine}.`);
  if (s.group === "needs") {
    // Only where the server withheld the change itself, no hide from this reader is the cause and the plan is no revert of an
    // open change: a change it shows, or a node that changed since, needs no such sentence.
    const d = p.evidence.diff;
    // The server named the cause: say it, from the plan alone.
    const cause = namesCause(p);
    if (cause !== undefined) {
      const c = CAUSES[cause], why = `This change cannot be shown${c.lead}: ${c.why}. ${c.then}`;
      return say(p.state === "proposed" ? `Waits for a warden. ${why} A warden decides whether to approve this plan without the change, or cancels it. Nothing has been sent to ${machine}.`
        : `Waits for a warden. Its approval is from an earlier epoch. ${why} A warden decides whether to approve it again without the change, or cancels the plan.`);
    }
    if (p.state === "proposed" && firstApply && p.operation === "apply-config" && p.driftRecord == null && d?.withheld === true && d.hidden !== true) return say(`Waits for a warden. This change cannot be shown: the machine still runs the configuration read from the node, and later changes may be shown once this first apply has converged. Nothing has been sent to ${machine}.`);
    // Whatever withheld the change, there is nothing to read below it: say what a warden can do instead (an adopt plan shows its own words).
    if (p.operation !== "adopt" && d?.withheld === true) {
      return say(p.state === "proposed" ? `Waits for a warden. This change cannot be shown, so there is nothing to read below. A warden decides whether to approve it without the change, or cancels the plan. Nothing has been sent to ${machine}.`
        : "Waits for a warden. Its approval is from an earlier epoch and this change cannot be shown, so there is nothing to read below. A warden decides whether to approve it again without the change, or cancels the plan.");
    }
    return say(p.state === "proposed" ? `Waits for a warden. Read the change below, then approve it. Nothing has been sent to ${machine}.`
      : "Waits for a warden. Its approval is from an earlier epoch: read the change below, then approve it again.");
  }
  const ruled = p.state === "approved" ? p.applyWindow : null;
  // No "Create a new plan" button: it opens ordinary creation, which a standing rule may approve again; the text names the apply page.
  if (ruled?.state === "closed") return say(`${ruleWindowReading(ruled)} Nothing runs from it.`);
  const win = p.state === "approved" ? p.applyStart?.window : undefined;
  if (win?.state === "closed") return say(`${windowReading(win)} Nothing runs from it. Make a new plan, approve it and start its apply.`, newPlan(p));
  if (s.group === "wont") return say(TERMINAL[p.state]!(p), newPlan(p));
  if (win?.state === "before") return say(`${windowReading(win)} Nothing has been sent to ${machine}. ${WINDOW_CHANGE}`);
  if (ruled?.state === "before") return say(`${ruleWindowReading(ruled)} Nothing has been sent to ${machine}.`);
  // No claim that nothing is left to do: a frozen machine holds an approved plan until a warden unfreezes it, which the page's own line says.
  if (p.state === "approved" && win?.state === "open") return say(`${windowReading(win)} It is committed when its own checks pass.`);
  if (p.state === "approved" && ruled?.state === "open") return say(`${ruleWindowReading(ruled)} It is committed when its own checks pass.`);
  if (p.state === "approved") return say("Bronzeward commits it when its own checks pass.");
  if (op == null) return undefined;
  const now = operationNow(op.kind, op.state), next = operationNext(op.kind, op.state);
  if (op.state === "unresolved") return say(now, { to: `/operations/${encodeURIComponent(op.id)}`, label: "Open the operation", needs: [], filled: true });
  if (s.group === "waiting") return say(next === undefined ? now : `${now} ${next}`);
  if (op.state === "completed") return { stage: undefined, label: "Nothing to do", text: `Nothing is left to do. ${now}`, action: undefined };
  return say(next === undefined ? now : `${now} ${next}`, ended(op) ? newPlan(p) : undefined);
}

// What the operation did, for the plan page: its cause as safe text, and the release it applied.
export function resultOf(op: Operation): { cause: string | undefined; release: string | undefined } {
  const err = op.error as { cause?: unknown } | null;
  const result = op.result as { appliedRelease?: unknown } | null;
  return {
    cause: typeof err?.cause === "string" ? safeText(withKinds(err.cause.trim())) : undefined,
    release: typeof result?.appliedRelease === "string" ? result.appliedRelease : undefined,
  };
}
