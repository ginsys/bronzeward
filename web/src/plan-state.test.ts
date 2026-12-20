// What the plan list and the plan page say (docs/design/console-pages.md §5.13 and §5.14, ginsys/bronzeward#1352): the group,
// the badge and the next step of a plan, from the plan, its operation and whether its approval is current.

import { describe, expect, test } from "vitest";
import type { components } from "./api/v1";
import { awaitsFirstApply, barOf, GROUPS, resultOf, stateOf, whenOf, type Facts } from "./plan-state.ts";
import { when } from "./states.tsx";

type S = components["schemas"];

const plan = (state: string, over: Partial<S["PlanBody"]> = {}) =>
  ({ id: "pln_1", state, committedOperation: state === "committed" ? "op_1" : null, approval: state === "approved" ? "apr_1" : null, cluster: "cl_a", machine: "mch_1", release: "rel_1",
    operation: "apply-config", createdAt: "2026-11-30T11:00:00Z", expiresAt: "2026-12-01T11:00:00Z", evidence: { diff: null, validation: null, dryRun: null, baseline: null }, ...over }) as S["PlanBody"];
const op = (state: string, over: Partial<S["OperationBody"]> = {}) =>
  ({ id: "op_1", kind: "apply-config", state, createdAt: "2026-11-30T12:00:00Z", result: null, error: null, subject: { plan: "pln_1" }, ...over }) as S["OperationBody"];
const facts = (p: S["PlanBody"], operation?: S["OperationBody"] | null, current?: boolean | null): Facts => ({ plan: p, operation, current });

describe("a plan is in one group, with one badge", () => {
  const cases: [string, Facts, string, string, string][] = [
    ["proposed", facts(plan("proposed")), "needs", "Waits for approval", "amber"],
    ["approved in an earlier epoch", facts(plan("approved"), undefined, false), "needs", "Waits for approval", "amber"],
    ["approved in the current epoch", facts(plan("approved"), undefined, true), "waiting", "Approved", "blue"],
    ["approved, its apply not started", facts(plan("approved", { awaitsApplyStart: true }), undefined, true), "needs", "Waits to start", "amber"],
    ["committed, operation committed", facts(plan("committed"), op("committed")), "waiting", "Running", "blue"],
    ["committed, operation sending", facts(plan("committed"), op("sending")), "waiting", "Running", "blue"],
    ["committed, operation verifying", facts(plan("committed"), op("verifying")), "waiting", "Running", "blue"],
    ["committed, operation unresolved", facts(plan("committed"), op("unresolved")), "waiting", "Outcome unknown", "red"],
    ["committed, operation completed", facts(plan("committed"), op("completed")), "ran", "Done", "green"],
    ["committed, operation rejected", facts(plan("committed"), op("rejected")), "ran", "Rejected", "red"],
    ["committed, operation failed", facts(plan("committed"), op("failed")), "ran", "Failed", "red"],
    ["committed, operation cancelled", facts(plan("committed"), op("cancelled")), "ran", "Cancelled", "grey"],
    ["revoked", facts(plan("revoked")), "wont", "Revoked", "grey"],
    ["cancelled", facts(plan("cancelled")), "wont", "Cancelled", "grey"],
    ["expired", facts(plan("expired")), "wont", "Expired", "grey"],
  ];
  test.each(cases)("%s", (_, f, group, word, tone) => {
    expect(stateOf(f)).toMatchObject({ group, word, tone });
  });

  test("an adopt plan is done when its operation is completed, as an apply plan is", () => {
    expect(stateOf(facts(plan("committed", { operation: "adopt" }), op("completed", { kind: "adopt" })))).toMatchObject({ group: "ran", word: "Done" });
  });

  test("a read that has not answered gives no state, and a read that gave no body is not read", () => {
    expect(stateOf(facts(plan("approved"), undefined, undefined))).toBeUndefined();
    expect(stateOf(facts(plan("committed"), undefined))).toBeUndefined();
    for (const f of [facts(plan("approved"), undefined, null), facts(plan("committed"), null), facts(plan("committed", { committedOperation: null }), null)]) {
      expect(stateOf(f)).toMatchObject({ group: "unread", word: "State not read", tone: "grey" });
    }
  });

  test("a plan or operation state this client does not know claims nothing: its safe word as written, else (not shown)", () => {
    expect(stateOf(facts(plan("paused")))).toMatchObject({ group: "unread", word: "paused", tone: "grey" });
    expect(stateOf(facts(plan("committed"), op("paused")))).toMatchObject({ group: "unread", word: "paused" });
    expect(stateOf(facts(plan("bad\nword")))).toMatchObject({ group: "unread", word: "(not shown)" });
    // A word that names a property of every object is still an unknown state, never a lookup.
    expect(stateOf(facts(plan("constructor")))).toMatchObject({ group: "unread", word: "constructor" });
    expect(stateOf(facts(plan("committed"), op("toString")))).toMatchObject({ group: "unread", word: "toString" });
  });

  test("a plan that waits to start says so and that nothing was sent", () => {
    expect(barOf(facts(plan("approved", { awaitsApplyStart: true }), undefined, true), "ash")!.text).toBe("Waits for a warden to start the apply. Nothing has been sent to ash.");
  });

  // ginsys/bronzeward#1514: a started plan with a window that has not opened, or that closed before the plan was sent.
  const started = (state: "before" | "open" | "closed") =>
    plan("approved", { applyStart: { window: { from: "2026-11-30T20:00:00Z", until: "2026-11-30T21:00:00Z", state } } } as Partial<S["PlanBody"]>);
  test("a plan whose window has not opened waits for it, and says how to change the window", () => {
    expect(stateOf(facts(started("before"), undefined, true))).toMatchObject({ group: "waiting", word: "Waits for its window", tone: "blue" });
    const text = barOf(facts(started("before"), undefined, true), "ash")!.text;
    expect(text).toContain("Its window has not opened: Bronzeward commits it only from ");
    expect(text).toContain("(2026-11-30 20:00 UTC) until ");
    expect(text).toContain("Nothing has been sent to ash.");
    expect(text).toContain("revoke the plan's approval first, then make, approve and start a new plan; otherwise this plan is still eligible for commitment when its window opens.");
  });
  test("a plan whose window is open reads as approved, and says the window and that it bounds the commitment", () => {
    expect(stateOf(facts(started("open"), undefined, true))).toMatchObject({ group: "waiting", word: "Approved" });
    const text = barOf(facts(started("open"), undefined, true), "ash")!.text;
    expect(text).toContain("Its window is open: Bronzeward commits it only from ");
    expect(text).toContain("(2026-11-30 21:00 UTC)");
    expect(text).toContain("A send begun just before the end can finish after it, and a busy controller can miss the whole window");
    expect(text).toContain("It is committed when its own checks pass.");
  });
  test("a plan whose window closed is not committed, and the next step is a new plan", () => {
    expect(stateOf(facts(started("closed"), undefined, true))).toMatchObject({ group: "wont", word: "Window closed", tone: "grey" });
    const bar = barOf(facts(started("closed"), undefined, true), "ash")!;
    expect(bar.text).toContain("closed before it was committed, so it is not committed");
    expect(bar.action?.label).toBe("Create a new plan");
  });

  // ginsys/bronzeward#1528: a plan a windowed rule approved has no start; its window is the plan's applyWindow, and nobody starts it.
  const ruled = (state: "before" | "open" | "closed") =>
    plan("approved", { applyStart: null, applyWindow: { from: "2026-12-21T01:00:00Z", until: "2026-12-21T03:00:00Z", state } } as Partial<S["PlanBody"]>);
  test("a plan a rule approved waits for the rule's window, and says nobody starts it", () => {
    expect(stateOf(facts(ruled("before"), undefined, true))).toMatchObject({ group: "waiting", word: "Waits for the rule's window", tone: "blue" });
    const text = barOf(facts(ruled("before"), undefined, true), "ash")!.text;
    expect(text).toContain("The rule's window has not opened: Bronzeward commits it only from ");
    expect(text).toContain("(2026-12-21 01:00 UTC) until ");
    expect(text).toContain("Nobody starts a plan a rule approved. To send it another way, revoke its approval or the rule, then make a plan no rule approves (the apply page makes one), then approve it and start it.");
    expect(text).not.toContain("window you give");
    expect(text).toContain("Nothing has been sent to ash.");
    expect(text).not.toContain("then make, approve and start a new plan");
  });
  test("a plan a rule approved in an open window says the window bounds the commitment", () => {
    expect(stateOf(facts(ruled("open"), undefined, true))).toMatchObject({ group: "waiting", word: "Approved" });
    const text = barOf(facts(ruled("open"), undefined, true), "ash")!.text;
    expect(text).toContain("The rule's window is open: Bronzeward commits it only from ");
    expect(text).toContain("A send begun just before the end can finish after it");
    expect(text).toContain("a busy controller can miss this occurrence, in which case the plan waits for the next while the plan and the rule last");
    expect(text).not.toContain("not committed.");
  });
  test("a plan no window of the rule reaches in time will not be sent, and the next step is a plan no rule approves", () => {
    expect(stateOf(facts(ruled("closed"), undefined, true))).toMatchObject({ group: "wont", word: "Rule window too late", tone: "grey" });
    const bar = barOf(facts(ruled("closed"), undefined, true), "ash")!;
    expect(bar.text).toContain("opens too late: this plan or the rule expires first, so it is not committed and will not be.");
    expect(bar.text).toContain("the apply page makes one");
    expect(bar.action).toBeUndefined();
  });

  test("every group a state can name has a title", () => {
    expect(GROUPS.map((g) => g.key)).toEqual(["needs", "waiting", "ran", "wont", "unread"]);
    expect(GROUPS.map((g) => g.title)).toEqual(["Needs you", "Waiting for Bronzeward", "Ran", "Will not run", "Not read"]);
  });
});

describe("what happens next, as the list says it", () => {
  const next = (f: Facts) => stateOf(f)!.next;
  test.each([
    ["proposed", facts(plan("proposed")), "A warden approves it"],
    ["approved earlier", facts(plan("approved"), undefined, false), "A warden approves it again"],
    ["approved now", facts(plan("approved"), undefined, true), "Bronzeward runs it when its checks pass"],
    ["running", facts(plan("committed"), op("sending")), "Wait for Bronzeward"],
    ["unresolved", facts(plan("committed"), op("unresolved")), "Bronzeward keeps examining it"],
    ["done", facts(plan("committed"), op("completed")), "Nothing to do"],
    ["rejected", facts(plan("committed"), op("rejected")), "Create a new plan"],
    ["failed", facts(plan("committed"), op("failed")), "Read the machine, then create a new plan"],
    ["cancelled operation", facts(plan("committed"), op("cancelled")), "Create a new plan if the change is still wanted"],
    ["revoked", facts(plan("revoked")), "Nothing runs from it"],
    ["not read", facts(plan("committed"), null), "Not read"],
  ])("%s", (_, f, text) => expect(next(f)).toBe(text));
});

describe("when", () => {
  test("a plan that waits says when it expires, a committed one when it was committed, a plan that will not run when it expired or was made", () => {
    expect(whenOf(facts(plan("proposed")))).toMatch(/^expires 1 Dec 2026, \d\d:\d\d$/);
    expect(whenOf(facts(plan("approved"), undefined, true))).toMatch(/^expires /);
    expect(whenOf(facts(plan("committed"), op("completed")))).toMatch(/^committed 30 Nov 2026, \d\d:\d\d$/);
    expect(whenOf(facts(plan("committed"), null))).toMatch(/^created 30 Nov 2026/);
    expect(whenOf(facts(plan("expired")))).toMatch(/^expired 1 Dec 2026/);
    expect(whenOf(facts(plan("revoked")))).toMatch(/^created 30 Nov 2026/);
  });
});

describe("the plan page's next step", () => {
  const bar = (f: Facts) => barOf(f, "oak")!;
  const cannot = "Waits for a warden. This change cannot be shown, so there is nothing to read below. A warden decides whether to approve it without the change, or cancels the plan. Nothing has been sent to oak.";
  test("a proposed plan says a warden approves it after reading the change, and has no button", () => {
    const b = bar(facts(plan("proposed")));
    expect(b).toMatchObject({ label: "Next step", action: undefined });
    expect(b.text).toBe("Waits for a warden. Read the change below, then approve it. Nothing has been sent to oak.");
  });
  test("a proposed apply plan whose change is withheld for an adopted machine before its first apply has converged says later changes may be shown once it has (ginsys/bronzeward#1352)", () => {
    const diff = (over: object) => ({ evidence: { diff: { from: "rel_0", to: "rel_1", unified: "", fromFormOnly: false, withheld: true, ...over }, validation: null, dryRun: null, baseline: null } }) as unknown as Partial<S["PlanBody"]>;
    const b = barOf(facts(plan("proposed", diff({}))), "oak", true)!;
    expect(b).toMatchObject({ label: "Next step", action: undefined });
    expect(b.text).toBe("Waits for a warden. This change cannot be shown: the machine still runs the configuration read from the node, and later changes may be shown once this first apply has converged. Nothing has been sent to oak.");
    // A plan of another kind and a change the server shows (in form only, say) keep the ordinary words.
    const ordinary = "Waits for a warden. Read the change below, then approve it. Nothing has been sent to oak.";
    expect(barOf(facts(plan("proposed", { ...diff({}), operation: "adopt" })), "oak", true)!.text).toBe(ordinary);
    expect(barOf(facts(plan("proposed", diff({ withheld: false, unified: "-a\n+b\n", fromFormOnly: true }))), "oak", true)!.text).toBe(ordinary);
    // Any other withheld change says there is nothing to read and what the person can do instead (ginsys/bronzeward#1352): another
    // machine, a change a warden hid (which the first apply does not make visible) and a revert of an open change on the machine.
    expect(barOf(facts(plan("proposed", diff({}))), "oak", false)!.text).toBe(cannot);
    expect(barOf(facts(plan("proposed", diff({ hidden: true }))), "oak", true)!.text).toBe(cannot);
    expect(barOf(facts(plan("proposed", { ...diff({}), driftRecord: 7 })), "oak", true)!.text).toBe(cannot);
  });
  test("an approval from an earlier epoch whose change is withheld says there is nothing to read, and what can be done", () => {
    const withheld = { evidence: { diff: { from: "rel_0", to: "rel_1", unified: "", fromFormOnly: false, withheld: true }, validation: null, dryRun: null, baseline: null } } as unknown as Partial<S["PlanBody"]>;
    const shown = { evidence: { diff: { from: "rel_0", to: "rel_1", unified: "-a\n+b\n", fromFormOnly: false, withheld: false }, validation: null, dryRun: null, baseline: null } } as unknown as Partial<S["PlanBody"]>;
    expect(bar(facts(plan("approved", withheld), undefined, false)).text).toBe("Waits for a warden. Its approval is from an earlier epoch and this change cannot be shown, so there is nothing to read below. A warden decides whether to approve it again without the change, or cancels the plan.");
    expect(bar(facts(plan("approved", shown), undefined, false)).text).toBe("Waits for a warden. Its approval is from an earlier epoch: read the change below, then approve it again.");
  });
  // The server names why a change is withheld (API revision 38, ginsys/bronzeward#1455): the bar says that cause, from the plan
  // alone, and no other.
  describe("a withheld change whose cause the server names", () => {
    const withReason = (withheldReason: unknown, over: Partial<S["PlanBody"]> = {}) =>
      ({ evidence: { diff: { from: "rel_0", to: "rel_1", unified: "", fromFormOnly: false, withheld: true, withheldReason }, validation: null, dryRun: null, baseline: null }, ...over }) as unknown as Partial<S["PlanBody"]>;
    const causes: [string, string, string][] = [
      ["pending-convergence", "the machine still runs the configuration read from the node. Later changes may be shown once its first apply has converged.", ""],
      ["no-redacted-form", "no redacted form exists of one of the two releases. Nothing will make it readable.", ""],
      ["unpairable", "one of the two configurations does not parse or holds an alias, so they cannot be compared. Nothing will make it readable.", ""],
      ["hidden", "a warden hid a stored copy it was compiled from. A warden may read it.", " to you"],
    ];
    const phrases = ["still runs the configuration", "no redacted form", "does not parse", "a warden hid"];
    test.each(causes)("%s, on a proposed plan, with the machine's own name",(reason, why, lead) => {
      const b = barOf(facts(plan("proposed", withReason(reason))), "oak")!;
      expect(b).toMatchObject({ label: "Next step", action: undefined });
      expect(b.text).toBe(`Waits for a warden. This change cannot be shown${lead}: ${why} A warden decides whether to approve this plan without the change, or cancels it. Nothing has been sent to oak.`);
      // The other causes' words are not said, and neither are the guesses the page made without a cause.
      for (const other of phrases.filter((x) => !why.includes(x))) expect(b.text).not.toContain(other);
      expect(b.text).not.toContain("so there is nothing to read below");
    });
    test.each(causes)("%s, on an approval from an earlier epoch", (reason, why, lead) => {
      expect(bar(facts(plan("approved", withReason(reason)), undefined, false)).text).toBe(`Waits for a warden. Its approval is from an earlier epoch. This change cannot be shown${lead}: ${why} A warden decides whether to approve it again without the change, or cancels the plan.`);
    });
    test("a plan with no reason, an unknown one, or a reason on a change that is shown keeps today's words", () => {
      expect(barOf(facts(plan("proposed", withReason(undefined))), "oak")!.text).toBe(cannot);
      expect(barOf(facts(plan("proposed", withReason("a-cause-from-a-later-server"))), "oak")!.text).toBe(cannot);
      expect(barOf(facts(plan("proposed", withReason("constructor"))), "oak")!.text).toBe(cannot);
      const shown = { evidence: { diff: { from: "rel_0", to: "rel_1", unified: "-a\n+b\n", fromFormOnly: false, withheld: false, withheldReason: "unpairable" }, validation: null, dryRun: null, baseline: null } } as unknown as Partial<S["PlanBody"]>;
      expect(barOf(facts(plan("proposed", shown)), "oak")!.text).toBe("Waits for a warden. Read the change below, then approve it. Nothing has been sent to oak.");
    });
    // A revert of an open change is pending convergence because the machine drifted, which "its first apply" misdescribes.
    test("pending convergence on a plan bound to a drift record keeps today's words", () => {
      expect(barOf(facts(plan("proposed", withReason("pending-convergence", { driftRecord: 7 } as never))), "oak")!.text).toBe(cannot);
    });
    test("an adopt plan keeps its own words", () => {
      expect(barOf(facts(plan("proposed", withReason("no-redacted-form", { operation: "adopt" }))), "oak")!.text).toBe("Waits for a warden. Read the change below, then approve it. Nothing has been sent to oak.");
    });
  });
  test("an adopted machine awaits its first apply only while its applied configuration came from the adoption, has not converged and has no open change", () => {
    const m = (source: string, pendingConvergence: boolean, openDrift: unknown = null) => ({ applied: { release: "rel_1", source, importBase: null }, pendingConvergence, openDrift }) as Pick<S["MachineBody"], "applied" | "pendingConvergence" | "openDrift">;
    expect(awaitsFirstApply(m("adoption", true))).toBe(true);
    expect(awaitsFirstApply(m("adoption", false))).toBe(false);
    expect(awaitsFirstApply(m("operation", true))).toBe(false);
    expect(awaitsFirstApply(m("adoption", true, { revision: 1 }))).toBe(false);
    expect(awaitsFirstApply({ applied: null, pendingConvergence: true, openDrift: null })).toBe(false);
    expect(awaitsFirstApply(null)).toBe(false);
    expect(awaitsFirstApply(undefined)).toBe(false);
  });
  test("an approval from an earlier epoch says it must be approved again", () => {
    expect(bar(facts(plan("approved"), undefined, false)).text).toBe("Waits for a warden. Its approval is from an earlier epoch: read the change below, then approve it again.");
  });
  test("an approved plan waits for Bronzeward, and claims no more than that: a frozen machine is said by its own line", () => {
    const b = bar(facts(plan("approved"), undefined, true));
    expect(b).toMatchObject({ label: "Next step", action: undefined, text: "Bronzeward commits it when its own checks pass." });
    expect(b.text).not.toMatch(/nothing is left/i);
  });
  test("a running operation is worded by the operation's own sentence and next step", () => {
    expect(bar(facts(plan("committed"), op("sending"))).text).toBe("A request is in flight, or its outcome is unknown. Wait for the controller.");
  });
  test("an unresolved operation links the operation, and says nothing is done", () => {
    const b = bar(facts(plan("committed"), op("unresolved")));
    expect(b.text).toBe("The controller keeps examining it and may settle it on its own.");
    expect(b.action).toMatchObject({ to: "/operations/op_1", label: "Open the operation", needs: [] });
  });
  test("a finished plan says nothing is left to do, with no button", () => {
    const b = bar(facts(plan("committed"), op("completed")));
    expect(b).toMatchObject({ label: "Nothing to do", action: undefined });
    expect(b.text).toBe("Nothing is left to do. The machine's Applied configuration is updated.");
  });
  test("an adopt plan that is done says what an adoption did", () => {
    expect(bar(facts(plan("committed", { operation: "adopt" }), op("completed", { kind: "adopt" }))).text).toBe(
      "Nothing is left to do. The machine's running configuration is recorded as Applied, by observation. Nothing was sent.");
  });
  test.each([["rejected", "The machine was not changed. Correct the release and create a new plan."], ["failed", "The machine may have been changed wrongly or not changed at all; its Applied configuration was not updated. Read the machine's drift and observations, then create a new plan."]])(
    "an operation that %s says what happened and offers a new plan", (state, text) => {
      const b = bar(facts(plan("committed"), op(state)));
      expect(b.text).toBe(text);
      expect(b.action).toMatchObject({ label: "Create a new plan", needs: ["publisher"], filled: false });
      expect(b.action!.to).toBe("/plans/new?release=rel_1&machine=mch_1&operation=apply-config");
    });
  test.each([
    ["revoked", "Revoked: its approval, the approving identity or the rule that approved it ended. Nothing runs from it."],
    ["cancelled", "Cancelled. Nothing runs from it."],
    ["expired", `Expired at ${when("2026-12-01T11:00:00Z")}. Nothing runs from it.`],
  ])("the %s plan will not run and offers a new plan", (state, text) => {
    const b = bar(facts(plan(state)));
    expect(b.text).toBe(text);
    expect(b.action).toMatchObject({ label: "Create a new plan" });
  });
  test("a read that has not answered claims nothing, and one that gave none or a state not known names no step", () => {
    expect(barOf(facts(plan("committed"), undefined), "oak")).toBeUndefined();
    const none = { label: "Next step", action: undefined, text: "No step is named: what this plan's state means was not read." };
    expect(bar(facts(plan("committed"), null))).toMatchObject(none);
    expect(bar(facts(plan("approved"), undefined, null))).toMatchObject(none);
    expect(bar(facts(plan("paused")))).toMatchObject(none);
    expect(bar(facts(plan("committed"), op("paused")))).toMatchObject(none);
  });
});

describe("what the operation did", () => {
  test("a completed apply names the release it applied, and shows no observation", () => {
    const r = resultOf(op("completed", { result: { appliedRelease: "rel_9", observation: "obs_1" } as never }));
    expect(r).toEqual({ cause: undefined, release: "rel_9" });
  });
  test("a failed or rejected operation carries its cause as safe text and nothing else of its error", () => {
    expect(resultOf(op("failed", { error: { outcome: "failed", cause: "a completion observation contradicts the postconditions", observation: "obs_1", attempts: 2 } as never })).cause)
      .toBe("a completion observation contradicts the postconditions");
    expect(resultOf(op("rejected", { error: { outcome: "rejected", cause: "bad\nline", attempts: 1 } as never })).cause).toBeUndefined();
  });
  // ginsys/bronzeward#1399: a cause is a server sentence, so an identifier in it reads as its kind.
  test("a cause that holds an identifier names its kind", () => {
    expect(resultOf(op("failed", { error: { outcome: "failed", cause: "machine mch_k2pq3rstuvwxyz234567abcdef holds the node name" } as never })).cause)
      .toBe("machine a machine holds the node name");
  });
  test("an adoption result names no release", () => {
    expect(resultOf(op("completed", { kind: "adopt", result: { adoptionRecord: "ado_1" } as never })).release).toBeUndefined();
  });
});
