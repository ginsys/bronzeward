// The plan list as drawn (docs/design/console-pages.md §5.13, ginsys/bronzeward#1352): the groups, the counts that filter, one badge
// and one next step for each plan, the reads a page of plans costs, and a row whose read gave nothing.

// @vitest-environment happy-dom
import { act, createElement as h, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { ReadsProvider, type Reads } from "./list.tsx";
import { ApprovedBy, Baseline, Closing, FollowOperation, OperationScope, PlanBadge, PlanBar, PlanTable, WhatHappened } from "./plan-page.tsx";
import { when } from "./states.tsx";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const AT = "2026-11-30T11:00:00Z";
const ID = /\b(cl|mch|drf|rel|pln|op|apr|ing|ibr|asg|asr)_[a-z0-9]+/;
const plan = (n: number, state: string, over: object = {}) => ({
  id: `pln_${n}`, state, cluster: "cl_a", machine: "mch_a", release: "rel_one", operation: "apply-config", approval: null, committedOperation: null,
  createdAt: AT, expiresAt: "2026-12-01T11:00:00Z", evidence: { diff: null, validation: null, dryRun: null, baseline: null }, ...over,
});
const committed = (n: number) => plan(n, "committed", { committedOperation: `op_${n}` });
const approved = (n: number) => plan(n, "approved", { approval: `apr_${n}` });
const operation = (n: number, state: string, over: object = {}) => ({ id: `op_${n}`, kind: "apply-config", state, createdAt: AT, result: null, error: null, ...over });
const approval = (n: number, epoch: string) => ({ id: `apr_${n}`, plan: `pln_${n}`, approver: { principal: "p", role: "warden" }, epoch });

let served: Record<string, unknown>;
let asked: string[];
// A client of its own for each test: the titles' store is one per client.
let reads: Reads;
const freshReads = (): Reads => ({
  client: {
    read: <T,>(path: string) => {
      asked.push(path);
      const data = served[path.split("?")[0]!];
      return Promise.resolve((data === undefined ? { kind: "refused", status: 404, problem: null } : { kind: "ok", data }) as never) as Promise<T> as never;
    },
  },
  settle: (res, set, live) => (live() && set(res), false), undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => "failed",
});

let box: HTMLElement;
let root: Root;
beforeEach(() => {
  asked = [];
  reads = freshReads();
  served = {
    "/machines/mch_a": { id: "mch_a", name: "oak" },
    "/releases/rel_one": { id: "rel_one", draft: "drf_one", publishedAt: AT },
    "/drafts/drf_one": { id: "drf_one", title: "Add time servers" },
    "/identity": { principal: "p", epoch: "ep_now" },
  };
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});
const mount = async (e: ReactNode) => {
  await act(async () => void root.render(h(ReadsProvider, { value: reads }, e)));
  await act(async () => void (await new Promise((r) => setTimeout(r, 80))));
};
const table = (query = "") => h(PlanTable, { query, empty: "No plan yet." });
const rows = () => [...box.querySelectorAll("tbody tr")].map((r) => [...r.children].map((c) => c.textContent));
const chips = () => [...box.querySelectorAll("button.chip")].map((b) => b.textContent);

// One plan in each group, two in some.
const mixed = () => {
  served["/plans"] = {
    items: [plan(1, "proposed"), approved(2), approved(3), committed(4), committed(5), committed(6), plan(7, "revoked"), plan(8, "expired")],
  };
  served["/approvals/apr_2"] = approval(2, "ep_now");
  served["/approvals/apr_3"] = approval(3, "ep_before");
  served["/operations/op_4"] = operation(4, "completed", { result: { appliedRelease: "rel_one", observation: "obs_a" } });
  served["/operations/op_5"] = operation(5, "sending");
  served["/operations/op_6"] = operation(6, "failed", { error: { outcome: "failed", cause: "the node refused", observation: "obs_b", attempts: 2 } });
};

describe("the groups", () => {
  test("each plan is in one group, with its badge, what happens next and when", async () => {
    mixed();
    await mount(table());
    // The release's publication time in the zone the test runs in (the cluster's differs from a laptop's).
    const name = `Apply of oak to Add time servers, published ${when(AT)}`;
    expect(rows().map((r) => r[0] === "" ? r : [r[0]?.replace(name, "<plan>"), ...r.slice(1)])).toEqual([
      ["Needs you"],
      ["<plan>", "● Waits for approval", "A warden approves it", expect.stringMatching(/^expires /)],
      ["<plan>", "● Waits for approval", "A warden approves it again", expect.stringMatching(/^expires /)],
      ["Waiting for Bronzeward"],
      ["<plan>", "↻ Approved", "Bronzeward runs it when its checks pass", expect.stringMatching(/^expires /)],
      ["<plan>", "↻ Running", "Wait for Bronzeward", expect.stringMatching(/^committed /)],
      ["Ran"],
      ["<plan>", "✓ Done", "Nothing to do", expect.stringMatching(/^committed /)],
      ["<plan>", "! Failed", "Read the machine, then create a new plan", expect.stringMatching(/^committed /)],
      ["Will not run"],
      ["<plan>", "– Revoked", "Nothing runs from it", expect.stringMatching(/^created /)],
      ["<plan>", "– Expired", "Nothing runs from it", expect.stringMatching(/^expired /)],
    ]);
  });

  test("the counts are chips: All, then one for each group that has a plan", async () => {
    mixed();
    await mount(table());
    expect(chips()).toEqual(["All 8", "Needs you (2)", "Waiting for Bronzeward (2)", "Ran (2)", "Will not run (2)"]);
  });

  test("a chip filters the table to its group, and All shows every plan again", async () => {
    mixed();
    await mount(table());
    const chip = (text: string) => [...box.querySelectorAll<HTMLButtonElement>("button.chip")].find((b) => b.textContent === text)!;
    await act(async () => chip("Ran (2)").click());
    expect([rows().length, chip("Ran (2)").getAttribute("aria-pressed")]).toEqual([3, "true"]);
    expect(rows().map((r) => r[0])[0]).toBe("Ran");
    await act(async () => chip("All 8").click());
    expect(rows()).toHaveLength(12);
  });

  test("the text shows no identifier and no result record: a failed plan's cause is its own words", async () => {
    mixed();
    await mount(table());
    expect(box.textContent).not.toMatch(ID);
    expect(box.textContent).not.toMatch(/obs_/);
    // The control: the same reading finds an identifier that is there.
    box.querySelector("tbody td")!.textContent = " pln_x ";
    expect(box.textContent).toMatch(ID);
  });
});

describe("a plan whose read gave nothing", () => {
  test("is in a group of its own, says its state was not read and claims no step", async () => {
    mixed();
    delete served["/operations/op_5"];
    await mount(table());
    expect(chips()).toContain("Not read (1)");
    // The group comes after the four the design names, and its row claims neither a step nor a time of commitment.
    expect(rows().at(-2)).toEqual(["Not read"]);
    expect(rows().at(-1)).toEqual([expect.any(String), "– State not read", "Not read", expect.stringMatching(/^created /)]);
  });

  test("an approval whose identity read failed is not read either, never current", async () => {
    mixed();
    delete served["/identity"];
    await mount(table());
    expect(rows().filter((r) => r[1] === "– State not read")).toHaveLength(2);
    expect(box.textContent).not.toContain("Approved");
  });
});

describe("the reads of a page of plans", () => {
  test("a page of 50 committed plans reads each operation once: 50 more reads, and none for the titles' sake twice", async () => {
    served["/plans"] = { items: Array.from({ length: 50 }, (_, i) => committed(i)) };
    for (let i = 0; i < 50; i++) served[`/operations/op_${i}`] = operation(i, "completed");
    await mount(table());
    expect(asked.filter((p) => p.startsWith("/operations/"))).toHaveLength(50);
    expect(asked.filter((p) => p.startsWith("/approvals/") || p === "/identity")).toHaveLength(0);
    // The plan list, the operations and the three title reads every row shares: 1 + 50 + 3.
    expect(asked).toHaveLength(54);
  });

  test("a page of 50 approved plans reads each approval once and the identity once: 51 more reads", async () => {
    served["/plans"] = { items: Array.from({ length: 50 }, (_, i) => approved(i)) };
    for (let i = 0; i < 50; i++) served[`/approvals/apr_${i}`] = approval(i, "ep_now");
    await mount(table());
    expect(asked.filter((p) => p.startsWith("/approvals/"))).toHaveLength(50);
    expect(asked.filter((p) => p === "/identity")).toHaveLength(1);
    expect(asked.filter((p) => p.startsWith("/operations/"))).toHaveLength(0);
  });

  test("plans that wait for nothing to be read cost no read beyond the list and the titles", async () => {
    served["/plans"] = { items: [plan(1, "proposed"), plan(2, "revoked"), plan(3, "cancelled"), plan(4, "expired")] };
    await mount(table());
    expect(asked.filter((p) => /^\/(operations|approvals|identity)/.test(p))).toEqual([]);
  });
});

describe("the page's baseline and approver", () => {
  const dl = (e: ReactNode) => h("dl", null, e);
  test("the baseline is the imported configuration of the machine, by its name and day, and nothing where either is not read", async () => {
    served["/import-base-revisions/ibr_one"] = { id: "ibr_one", machine: "mch_a", createdAt: AT };
    await mount(dl(h(Baseline, { id: "ibr_one" })));
    expect(box.querySelector("dt")?.textContent).toBe("Based on");
    expect(box.querySelector("dd")?.textContent).toBe(`Imported configuration of oak, imported ${when(AT)}`);
    expect(box.textContent).not.toMatch(ID);
    // The row is left out, never filled with a stand-in: no read of the base, no machine, no day.
    for (const body of [undefined, { id: "ibr_one", machine: "mch_zzz", createdAt: AT }, { id: "ibr_one", machine: "mch_a" }]) {
      reads = freshReads();
      served["/import-base-revisions/ibr_one"] = body;
      await act(async () => root.unmount());
      root = createRoot(box);
      await mount(dl(h(Baseline, { id: "ibr_one" })));
      expect(box.querySelector("dt")).toBeNull();
    }
  });

  test("an approval says who approved it, or that a standing rule did", async () => {
    served["/approvals/apr_1"] = approval(1, "ep_now");
    await mount(h(ApprovedBy, { p: approved(1) as never }));
    expect(box.textContent).toMatch(/^approved by .+ \(warden\)$/);
    reads = freshReads();
    served["/approvals/apr_1"] = { ...approval(1, "ep_now"), approver: null, rule: { id: "rul_a", author: "p" } };
    await act(async () => root.unmount());
    root = createRoot(box);
    await mount(h(ApprovedBy, { p: approved(1) as never }));
    expect(box.textContent).toBe("approved by a standing rule");
    await act(async () => root.unmount());
    root = createRoot(box);
    await mount(h(ApprovedBy, { p: plan(2, "proposed") as never }));
    expect(box.textContent).toBe("not approved");
  });

  test("Cancel plan and Revoke approval are drawn until the plan's operation has ended", async () => {
    served["/operations/op_1"] = operation(1, "sending");
    served["/operations/op_2"] = operation(2, "completed");
    await mount(h("div", null, h(Closing, { p: committed(1) as never, children: h("p", { id: "one" }, "controls") }), h(Closing, { p: committed(2) as never, children: h("p", { id: "two" }, "controls") }), h(Closing, { p: plan(3, "proposed") as never, children: h("p", { id: "three" }, "controls") })));
    expect([...box.querySelectorAll("p")].map((p) => p.id)).toEqual(["one", "three"]);
  });

  test("a committed plan's controls wait for its operation, and stay where the operation could not be read", async () => {
    const read = reads.client.read;
    reads.client.read = ((path: string) => (path === "/operations/op_1" ? new Promise(() => {}) : read(path))) as typeof read;
    const closing = (n: number) => h(Closing, { p: committed(n) as never, children: h("p", { id: `c${n}` }, "controls") });
    await mount(closing(1));
    expect(box.querySelector("#c1")).toBeNull();
    reads.client.read = read;
    // No answer for op_2 at all: a 404 is a read that gave no body, which claims nothing, so the controls stay.
    await mount(closing(2));
    expect(box.querySelector("#c2")).not.toBeNull();
  });
});

describe("the list around the table", () => {
  test("says when the counts are of the plans shown, and offers the next page", async () => {
    served["/plans"] = { items: [plan(1, "proposed")], next: "c1" };
    await mount(table());
    expect(box.querySelector('[data-testid="chip-scope"]')?.textContent).toBe("The counts are of the plans shown.");
    expect(box.querySelector("button")?.textContent).toBe("All 1");
    expect([...box.querySelectorAll("button")].some((b) => b.textContent === "Show more")).toBe(true);
  });

  test("a list with nothing in it says so", async () => {
    served["/plans"] = { items: [] };
    await mount(table());
    expect(box.querySelector('[data-testid="status"]')?.textContent).toBe("No plan yet.");
    expect(box.querySelector("table")).toBeNull();
  });
});

// A proposed apply plan for an adopted machine whose first apply has not converged says what the person waits for
// (ginsys/bronzeward#1352), from the machine the page already reads for its title: the machine is read once.
describe("a proposed plan's next step before an adopted machine's first apply", () => {
  const bar = () => box.querySelector('[data-testid="next-step-bar"]')?.textContent;
  const withheld = { evidence: { diff: { withheld: true, from: "rel_x", to: "rel_one", unified: "", fromFormOnly: false }, validation: null, dryRun: null, baseline: null } };
  test("says this change cannot be shown and later ones can once the first apply has converged, and reads the machine once", async () => {
    served["/machines/mch_a"] = { id: "mch_a", name: "oak", applied: { release: "rel_x", source: "adoption", importBase: null }, pendingConvergence: true };
    served["/machines/mch_a/position"] = { operation: null };
    await mount(h(PlanBar, { p: plan(1, "proposed", withheld) as never }));
    expect(bar()).toContain("Waits for a warden. This change cannot be shown: the machine still runs the configuration read from the node, and later changes may be shown once this first apply has converged. Nothing has been sent to oak.");
    expect(asked.filter((p) => p === "/machines/mch_a")).toHaveLength(1);
  });
  // While another plan's apply operation holds the machine (the first apply is being performed), this plan is not that first
  // apply: it keeps the ordinary words for a withheld change, and the first-apply sentence returns for a machine nothing holds.
  test("keeps the ordinary words while an apply operation of another plan holds the machine", async () => {
    served["/machines/mch_a"] = { id: "mch_a", name: "oak", applied: { release: "rel_x", source: "adoption", importBase: null }, pendingConvergence: true };
    served["/machines/mch_a/position"] = { operation: { id: "op_9", kind: "apply-config", state: "sending", plan: "pln_other", createdAt: "2026-12-01T10:00:00Z" } };
    await mount(h(PlanBar, { p: plan(1, "proposed", withheld) as never }));
    expect(bar()).toContain("Waits for a warden. This change cannot be shown, so there is nothing to read below.");
    expect(bar()).not.toContain("once this first apply has converged");
  });
  test("keeps the first-apply sentence for a machine no apply operation holds", async () => {
    served["/machines/mch_a"] = { id: "mch_a", name: "oak", applied: { release: "rel_x", source: "adoption", importBase: null }, pendingConvergence: true };
    served["/machines/mch_a/position"] = { operation: null };
    await mount(h(PlanBar, { p: plan(1, "proposed", withheld) as never }));
    expect(bar()).toContain("once this first apply has converged");
  });
  // The position read decides which words: until it answers no next step is drawn (so no sentence is taken back), and where it
  // failed the ordinary words stand, since nothing says that no operation holds the machine (ginsys/bronzeward#1352).
  test("draws no next step while the machine's position has not answered", async () => {
    served["/machines/mch_a"] = { id: "mch_a", name: "oak", applied: { release: "rel_x", source: "adoption", importBase: null }, pendingConvergence: true };
    const read = reads.client.read;
    reads.client.read = ((path: string) => (path === "/machines/mch_a/position" ? new Promise(() => {}) : read(path))) as typeof read;
    await mount(h(PlanBar, { p: plan(1, "proposed", withheld) as never }));
    expect(bar()).toBeUndefined();
  });
  test("keeps the ordinary words where the machine's position could not be read", async () => {
    served["/machines/mch_a"] = { id: "mch_a", name: "oak", applied: { release: "rel_x", source: "adoption", importBase: null }, pendingConvergence: true };
    await mount(h(PlanBar, { p: plan(1, "proposed", withheld) as never }));
    expect(bar()).toContain("Waits for a warden. This change cannot be shown, so there is nothing to read below.");
    expect(bar()).not.toContain("once this first apply has converged");
  });
  // The same withheld change as above, so only the source of the applied configuration tells the two apart.
  test("says there is nothing to read for a machine whose applied configuration came from an operation, and keeps the ordinary words for a change that is shown", async () => {
    served["/machines/mch_a"] = { id: "mch_a", name: "oak", applied: { release: "rel_x", source: "operation", importBase: null }, pendingConvergence: true };
    await mount(h(PlanBar, { p: plan(1, "proposed", withheld) as never }));
    expect(bar()).toContain("Waits for a warden. This change cannot be shown, so there is nothing to read below. A warden decides whether to approve it without the change, or cancels the plan. Nothing has been sent to oak.");
    const shown = { evidence: { diff: { withheld: false, from: "rel_x", to: "rel_one", unified: "-a\n+b\n", fromFormOnly: false }, validation: null, dryRun: null, baseline: null } };
    await mount(h(PlanBar, { p: plan(1, "proposed", shown) as never }));
    expect(bar()).toContain("Waits for a warden. Read the change below, then approve it. Nothing has been sent to oak.");
  });
  test("an approved plan that waits to start names its machine", async () => {
    const oak = { id: "mch_a", name: "oak", applied: null, pendingConvergence: false };
    served["/approvals/apr_2"] = approval(2, "ep_now");
    await mount(h(PlanBar, { p: { ...approved(2), awaitsApplyStart: true } as never, machine: oak as never }));
    expect(bar()).toContain("Waits for a warden to start the apply. Nothing has been sent to oak.");
    // The page's approved plan reads its machine already: the bar asks for none of its own (A8 rule 2).
    expect(asked.filter((p) => p === "/machines/mch_a")).toHaveLength(0);
  });
});

// Where the server names the cause of a withheld change (API revision 38, ginsys/bronzeward#1455), the bar says that cause from the
// plan alone: the machine's record is read once, for its name, which the page's title reads anyway, and its position is not read.
describe("a proposed plan's next step where the server names why its change is withheld", () => {
  const bar = () => box.querySelector('[data-testid="next-step-bar"]')?.textContent;
  const withReason = (withheldReason: string) => ({ evidence: { diff: { withheld: true, withheldReason, from: "rel_x", to: "rel_one", unified: "", fromFormOnly: false }, validation: null, dryRun: null, baseline: null } });
  test.each([
    ["no-redacted-form", "no redacted form exists of one of the two releases. Nothing will make it readable."],
    ["unpairable", "one of the two configurations does not parse or holds an alias, so they cannot be compared. Nothing will make it readable."],
    ["pending-convergence", "the machine still runs the configuration read from the node. Later changes may be shown once its first apply has converged."],
  ])("%s says that cause with the machine's name, and does not read the machine's position", async (reason, why) => {
    // An adopted machine before its first apply would draw the first-apply words from a position read, whatever the cause.
    served["/machines/mch_a"] = { id: "mch_a", name: "oak", applied: { release: "rel_x", source: "adoption", importBase: null }, pendingConvergence: true };
    served["/machines/mch_a/position"] = { operation: null };
    await mount(h(PlanBar, { p: plan(1, "proposed", withReason(reason)) as never }));
    expect(bar()).toContain(`Waits for a warden. This change cannot be shown: ${why} A warden decides whether to approve this plan without the change, or cancels it. Nothing has been sent to oak.`);
    expect(asked).not.toContain("/machines/mch_a/position");
    // The one read of the record is the name's, which the page's title shares: the bar adds no read of its own.
    expect(asked.filter((p) => p === "/machines/mch_a")).toHaveLength(1);
  });
  // The titles' store is one per client, so each plan gets a test of its own.
  test.each([
    ["names no cause (an older server)", { evidence: { diff: { withheld: true, from: "rel_x", to: "rel_one", unified: "", fromFormOnly: false }, validation: null, dryRun: null, baseline: null } }],
    ["names one this client does not know", withReason("a-cause-from-a-later-server")],
  ])("a plan that %s still reads the machine and keeps today's words", async (_, over) => {
    served["/machines/mch_a"] = { id: "mch_a", name: "oak", applied: { release: "rel_x", source: "operation", importBase: null }, pendingConvergence: false };
    await mount(h(PlanBar, { p: plan(1, "proposed", over) as never }));
    expect(bar()).toContain("Waits for a warden. This change cannot be shown, so there is nothing to read below.");
    expect(asked).toContain("/machines/mch_a/position");
  });
});

// The plan page of a committed plan follows its operation (ginsys/bronzeward#1352): one read, shared by the badge, the next step,
// the result panel and the controls, and read again 5 s after each answer until the operation has ended.
describe("a committed plan's page follows its operation", () => {
  const page = (p: object, follow = true) => h(OperationScope, null,
    follow && h(FollowOperation, { p: p as never }),
    h(PlanBadge, { p: p as never }), h(PlanBar, { p: p as never }), h(WhatHappened, { p: p as never }),
    h(Closing, { p: p as never, children: h("button", { id: "cancel" }, "Cancel plan") }));
  const shown = () => ({
    badge: box.querySelector('[data-testid="plan-state-badge"]')?.textContent,
    nothingLeft: box.textContent?.includes("Nothing is left to do") === true,
    released: [...box.querySelectorAll("dt")].some((t) => t.textContent === "Release applied"),
    cancel: box.querySelector("#cancel") !== null,
  });
  const opReads = () => asked.filter((p) => p === "/operations/op_1").length;
  // Fake timers: the page's own 5 s wait and the store's reads both run on the test's clock.
  const run = (ms: number) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));
  beforeEach(() => void vi.useFakeTimers());
  afterEach(() => void vi.useRealTimers());

  test("the badge, the next step, the result and the controls change together when the operation ends, and the operation is read once per poll", async () => {
    served["/operations/op_1"] = operation(1, "sending");
    await act(async () => void root.render(h(ReadsProvider, { value: reads }, page(committed(1)))));
    await run(100);
    expect(shown()).toEqual({ badge: "↻ Running", nothingLeft: false, released: false, cancel: true });
    expect(opReads()).toBe(1);
    served["/operations/op_1"] = operation(1, "completed", { result: { appliedRelease: "rel_one", observation: "obs_a" } });
    await run(4800);
    expect([shown().badge, opReads()]).toEqual(["↻ Running", 1]);
    await run(300);
    expect(shown()).toEqual({ badge: "✓ Done", nothingLeft: true, released: true, cancel: false });
    expect(opReads()).toBe(2);
  });

  test("an operation that has ended is not read again", async () => {
    served["/operations/op_1"] = operation(1, "failed", { error: { outcome: "failed", cause: "the node refused", observation: "obs_b", attempts: 2 } });
    await act(async () => void root.render(h(ReadsProvider, { value: reads }, page(committed(1)))));
    await run(100);
    expect(shown().badge).toBe("! Failed");
    await run(60000);
    expect(opReads()).toBe(1);
  });

  test("a read that gave no body keeps what the page shows, and the reading goes on", async () => {
    served["/operations/op_1"] = operation(1, "sending");
    await act(async () => void root.render(h(ReadsProvider, { value: reads }, page(committed(1)))));
    await run(100);
    delete served["/operations/op_1"];
    await run(5000);
    expect([shown().badge, opReads()]).toEqual(["↻ Running", 2]);
    served["/operations/op_1"] = operation(1, "completed");
    await run(5000);
    expect([shown().badge, opReads()]).toEqual(["✓ Done", 3]);
  });

  test("an operation that has ended is not read again when a reread of the plan brings the page back", async () => {
    served["/operations/op_1"] = operation(1, "completed");
    const p = committed(1);
    await act(async () => void root.render(h(ReadsProvider, { value: reads }, page(p))));
    await run(100);
    expect([shown().badge, opReads()]).toEqual(["✓ Done", 1]);
    // The plan's reread fails: the page's parts go, the scope keeps the body. Then the plan reads again and they come back.
    await act(async () => void root.render(h(ReadsProvider, { value: reads }, page(p, false))));
    await run(100);
    await act(async () => void root.render(h(ReadsProvider, { value: reads }, page(p))));
    await run(60000);
    expect([shown().badge, opReads()]).toEqual(["✓ Done", 1]);
  });

  // The shell keeps what a page shows where a read never reached the server, and says so where the page shows nothing yet.
  const shellLike = () => {
    reads.settle = (res, set, live, held) => (live() && (res.kind === "ok" || !held?.()) && set((res.kind === "ok" ? res : { kind: "failed" }) as never), false);
  };
  const offlineFor = (path: string, times: number) => {
    const read = reads.client.read;
    let left = times;
    reads.client.read = ((p: string) => (p === path && left-- > 0 ? (asked.push(p), Promise.resolve({ kind: "offline" })) : read(p))) as typeof read;
  };

  test("a first read that never reached the server says the state was not read, then the next read shows it", async () => {
    served["/operations/op_1"] = operation(1, "sending");
    shellLike();
    offlineFor("/operations/op_1", 1);
    await act(async () => void root.render(h(ReadsProvider, { value: reads }, page(committed(1)))));
    await run(100);
    expect(shown()).toEqual({ badge: "– State not read", nothingLeft: false, released: false, cancel: true });
    await run(5000);
    expect(shown().badge).toBe("↻ Running");
  });

  test("a later read that never reached the server keeps what the page shows", async () => {
    served["/operations/op_1"] = operation(1, "sending");
    shellLike();
    await act(async () => void root.render(h(ReadsProvider, { value: reads }, page(committed(1)))));
    await run(100);
    offlineFor("/operations/op_1", 1);
    await run(5000);
    expect([shown().badge, opReads()]).toEqual(["↻ Running", 2]);
  });

  test("leaving the page stops the reading", async () => {
    served["/operations/op_1"] = operation(1, "sending");
    await act(async () => void root.render(h(ReadsProvider, { value: reads }, page(committed(1)))));
    await run(100);
    await act(async () => root.unmount());
    root = createRoot(box);
    await run(60000);
    expect(opReads()).toBe(1);
  });
});
