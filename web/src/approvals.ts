// The approvals page's logic (ginsys/bronzeward#1509; operator experience §5.6): which plans of the list may be ticked, how they
// group by cluster, and what a refused act says of each plan it names. No React here.

import type { components } from "./api/v1";
import type { Problem } from "./request.ts";

type Plan = components["schemas"]["PlanBody"];

// The most plans one act approves; the server refuses a longer list (persistence-api.md T5k).
export const MAX_TOGETHER = 200;

export const STRINGS = {
  none: "No plan is waiting for approval.",
  choose: "Tick at least one plan.",
  alsoStart: "Also start each apply",
  windowHelp: "Used only with Also start each apply. Leave both empty to start each apply now. To have each plan committed only inside a window, give a start and an end in your time zone; the end must be in the future and no later than the earliest expiry of the ticked plans that are started (an adoption sends nothing, so it is not started). The window bounds when Bronzeward commits each plan; a send begun just before the end can finish after it, and a busy controller can miss the whole window, which leaves the plan not committed.",
  started: "Apply started. Bronzeward checks the plan again and applies it only if every check passes.",
  noneApproved: "No plan was approved: a refused act records nothing.",
  overwrites: "Overwrites the drifted configuration of this machine, which no reviewer has seen. Approving records that you approve overwriting it.",
  overwritesRecorded: "Recorded that you approve overwriting the drifted configuration, which no reviewer has seen.",
  noWarden: "Needs warden on this cluster.",
  expired: "Expired: it can no longer be approved.",
  hidden: "Its change is hidden from you, so it is left unticked. Open the plan to read what it records.",
  withheld: "Its change cannot be shown, so it is left unticked: the configuration could not be redacted, or the machine holds a configuration other than the one Bronzeward last applied. Open the plan to read what it records.",
  tooMany: `One act approves at most ${MAX_TOGETHER} plans. Untick some; they stay listed for the next act.`,
  sentence: (n: number) =>
    n === 0
      ? "Pressing Approve records nothing until a plan is ticked."
      : `Pressing Approve records your approval of the ${n} plan${n === 1 ? "" : "s"} ticked, as you, in one act. All are approved or none. Nothing is sent to a machine unless you also ask to start the apply.`,
} as const;

// Why a plan of the list cannot be ticked, or undefined when it can. A person never approves a change they could not see.
export function approvable(p: Plan, may: boolean, now: number): string | undefined {
  if (!may) return STRINGS.noWarden;
  if (p.state !== "proposed") return `It is ${p.state}, and only a proposed plan is approved.`;
  if (new Date(p.expiresAt).getTime() <= now) return STRINGS.expired;
  const d = p.evidence.diff;
  if (d?.hidden === true) return STRINGS.hidden;
  if (d?.withheld === true) return STRINGS.withheld;
  return undefined;
}

// Whether an approved plan has an apply to start: an adoption sends nothing.
export const startable = (p: Plan): boolean => p.operation === "apply-config";

// The plans by cluster, in the order of the list; the plans of a cluster in the order of the list too.
export function grouped(items: readonly Plan[]): { cluster: string; plans: Plan[] }[] {
  const out = new Map<string, Plan[]>();
  for (const p of items) out.set(p.cluster, [...(out.get(p.cluster) ?? []), p]);
  return [...out].map(([cluster, plans]) => ({ cluster, plans }));
}

const REASONS: Record<string, string> = {
  forbidden: "you do not hold warden on its cluster",
  "not-found": "it does not exist, or you cannot read it",
  "recovery-mode-active": "a recovery of this installation is in progress",
  conflict: "it can no longer be approved",
};

// What a refused act says of each plan it names, from the problem's `plans` member (persistence-api.md §9.2).
export function refusedPlans(problem: Problem | null): { plan: string; cluster?: string; text: string }[] {
  const plans = problem?.["plans"];
  if (!Array.isArray(plans)) return [];
  return plans.flatMap((x: unknown) => {
    if (typeof x !== "object" || x === null) return [];
    const r = x as { plan?: unknown; cluster?: unknown; reason?: unknown; state?: unknown };
    if (typeof r.plan !== "string") return [];
    const reason = typeof r.reason === "string" ? (REASONS[r.reason] ?? "it was refused") : "it was refused";
    const state = typeof r.state === "string" ? ` (${r.state})` : "";
    return [{ plan: r.plan, ...(typeof r.cluster === "string" && { cluster: r.cluster }), text: `${reason}${state}.` }];
  });
}
