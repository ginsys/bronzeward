// What the draft page says (docs/design/console-pages.md §5.9, ginsys/bronzeward#1352): the badge, the four steps and the one
// next step, from the draft's state, its release and where each machine of the release stands.

import { describe, expect, test } from "vitest";
import { ADOPT_STEP, draftBadge, draftBar, draftSteps, EMPTY_STEP, groups, NO_RELEASE, NOTHING_LEFT, OPEN_STEP, type ReleaseRead, RELEASE_NOT_READ, type Reading, stateOf, type Standing, standingOf } from "./draft-state.ts";

const REL = "rel_a";
const imp = { kind: "import-base", machine: "mch_a", revision: "ibr_a" };
const frag = { kind: "fragment", name: "ntp", layer: "role", revision: "frv_a", head: null, base: null };
const d = (state: string, entries: unknown[] = [frag]) => ({ id: "drf_a", state, entries }) as never;
const found: ReleaseRead = { kind: "found", release: { id: REL, draft: "drf_a", publishedAt: "2026-12-01T10:12:00Z", machines: [] } as never };
const st = (reading: Reading, machine = "mch_a", extra: Partial<Standing> = {}): Standing => ({ machine, reading, ...extra });

// A position with what the readings read: `m` overrides the machine's own fields.
const position = (over: { operation?: unknown; plan?: unknown; m?: Record<string, unknown> } = {}) => ({
  position: {
    machine: { id: "mch_a", desired: REL, openDrift: null, pendingConvergence: false, applied: { release: REL }, ...over.m },
    operation: over.operation ?? null, plan: over.plan ?? null,
  },
  recovery: false,
}) as never;
const planOf = (release: string) => ({ id: "pln_a", release }) as never;

describe("the badge", () => {
  test("each state has its word and tone, and a state this page does not know claims nothing", () => {
    expect(draftBadge(d("open"))).toEqual({ word: "Open, not published", tone: "amber" });
    expect(draftBadge(d("open", [imp]), { kind: "read", machines: ["mch_a"] })).toEqual({ word: "Open, imports not adopted", tone: "amber" });
    // Nothing is claimed of an import before the machines are read, or of one already adopted.
    expect(draftBadge(d("open", [imp])).word).toBe("Open, not published");
    expect(draftBadge(d("open", [imp]), { kind: "read", machines: [] }).word).toBe("Open, not published");
    expect(draftBadge(d("published"))).toEqual({ word: "Published", tone: "grey" });
    expect(draftBadge(d("discarded"))).toEqual({ word: "Discarded", tone: "grey" });
    expect(draftBadge(d("bad\u202Estate"))).toEqual({ word: "State not shown", tone: "grey" });
    expect(stateOf({ state: "frozen" })).toBe("other");
  });
});

describe("where one machine stands against the release (design §4, lines 1 to 6)", () => {
  const plans = { op_plan: planOf(REL) };
  const op = (state: string) => ({ id: "op_a", plan: "op_plan", state });
  test("a running operation whose plan names this release comes before every other line; unresolved reads as outcome unknown", () => {
    expect(standingOf("mch_a", position({ operation: op("running"), plan: { release: REL, state: "proposed" } }), REL, plans).reading).toBe("running");
    expect(standingOf("mch_a", position({ operation: op("unresolved") }), REL, plans)).toMatchObject({ reading: "unknown", operation: "op_a" });
  });
  test("an operation for another release changes none of the lines below", () => {
    expect(standingOf("mch_a", position({ operation: op("running") }), REL, { op_plan: planOf("rel_other") }).reading).toBe("applied");
  });
  test("an operation whose plan was not read is not read", () => {
    expect(standingOf("mch_a", position({ operation: op("running") }), REL, { op_plan: null }).reading).toBe("unread");
    expect(standingOf("mch_a", position({ operation: op("running") }), REL, {}).reading).toBe("unread");
  });
  test("a proposed plan, or an approval from an earlier epoch, waits; a current approval is approved", () => {
    expect(standingOf("mch_a", position({ plan: { id: "p", release: REL, state: "proposed", approvalCurrent: null } }), REL, {})).toMatchObject({ reading: "waits", plan: "p" });
    expect(standingOf("mch_a", position({ plan: { id: "p", release: REL, state: "approved", approvalCurrent: false } }), REL, {}).reading).toBe("waits");
    expect(standingOf("mch_a", position({ plan: { id: "p", release: REL, state: "approved", approvalCurrent: true } }), REL, {}).reading).toBe("approved");
    expect(standingOf("mch_a", position({ plan: { id: "p", release: "rel_other", state: "proposed" }, m: { applied: null, pendingConvergence: true } }), REL, {}).reading).toBe("unadopted");
  });
  test("another release selected is replaced, whatever else the machine runs", () => {
    expect(standingOf("mch_a", position({ m: { desired: "rel_other" } }), REL, {}).reading).toBe("replaced");
  });
  test("an open change on the machine comes before applied", () => {
    expect(standingOf("mch_a", position({ m: { openDrift: { id: "d" } } }), REL, {}).reading).toBe("drift");
  });
  test("applied needs no pending convergence and this release; another release applied reads nothing to apply", () => {
    expect(standingOf("mch_a", position(), REL, {}).reading).toBe("applied");
    expect(standingOf("mch_a", position({ m: { applied: { release: "rel_other" } } }), REL, {}).reading).toBe("nothing");
    expect(standingOf("mch_a", position({ m: { pendingConvergence: true } }), REL, {}).reading).toBe("not-applied");
    expect(standingOf("mch_a", position({ m: { applied: null } }), REL, {}).reading).toBe("unadopted");
  });
  test("a position not read is not read", () => {
    expect(standingOf("mch_a", undefined, REL, {}).reading).toBe("unread");
  });
});

describe("the four steps", () => {
  const marks = (state: string, release: ReleaseRead, s: readonly Standing[] | undefined) => draftSteps(stateOf({ state }), release, s).map((x) => `${x.name}:${x.mark}`);
  test("an open draft is at Change; a discarded one has no steps", () => {
    expect(marks("open", { kind: "reading" }, undefined)).toEqual(["Change:current", "Publish:later", "Approve:later", "Applied:later"]);
    expect(marks("discarded", { kind: "reading" }, undefined)).toEqual([]);
    expect(marks("frozen", { kind: "reading" }, undefined)).toEqual([]);
  });
  test("a published draft whose release or machines were not read claims nothing past Publish", () => {
    const unread = ["Change:done", "Publish:done", "Approve:unread", "Applied:unread"];
    expect(marks("published", { kind: "unread" }, undefined)).toEqual(unread);
    expect(marks("published", found, undefined)).toEqual(unread);
    expect(marks("published", found, [st("applied"), st("unread", "mch_b")])).toEqual(unread);
  });
  test("a machine waiting for approval or with no plan leaves Approve current", () => {
    expect(marks("published", found, [st("applied"), st("waits", "mch_b")])).toEqual(["Change:done", "Publish:done", "Approve:current", "Applied:later"]);
    expect(marks("published", found, [st("not-applied")])).toEqual(["Change:done", "Publish:done", "Approve:current", "Applied:later"]);
  });
  test("a machine with no selected release leaves nothing to approve: Approve waits for a selection, and Applied is later (ginsys/bronzeward#1352)", () => {
    const waitsForSelection = ["Change:done", "Publish:done", "Approve:blocked", "Applied:later"];
    expect(marks("published", found, [st("unselected")])).toEqual(waitsForSelection);
    expect(marks("published", found, [st("applied"), st("unselected", "mch_b"), st("replaced", "mch_c")])).toEqual(waitsForSelection);
    // A person can still act on a plan or an adoption elsewhere in the release, and an operation under way is Applied's.
    expect(marks("published", found, [st("unselected"), st("waits", "mch_b")])).toEqual(["Change:done", "Publish:done", "Approve:current", "Applied:later"]);
    expect(marks("published", found, [st("unselected"), st("unadopted", "mch_b")])).toEqual(["Change:done", "Publish:done", "Approve:current", "Applied:later"]);
    expect(marks("published", found, [st("unselected"), st("running", "mch_b")])).toEqual(["Change:done", "Publish:done", "Approve:done", "Applied:current"]);
  });
  test("an approved or running plan, an unknown outcome or an open change leaves Applied current", () => {
    for (const r of ["approved", "running", "unknown", "drift"] as const) expect(marks("published", found, [st(r)]), r).toEqual(["Change:done", "Publish:done", "Approve:done", "Applied:current"]);
  });
  test("every machine applied, replaced or needing nothing finishes the draft, also with no machine", () => {
    expect(marks("published", found, [st("applied"), st("replaced", "mch_b"), st("nothing", "mch_c")])).toEqual(["Change:done", "Publish:done", "Approve:done", "Applied:done"]);
    expect(marks("published", found, [])).toEqual(["Change:done", "Publish:done", "Approve:done", "Applied:done"]);
  });
});

describe("the next step", () => {
  test("an open draft links to its Publish step; one holding an import links to Adopt there; an empty one says nothing is to publish and links nowhere", () => {
    expect(draftBar(d("open"), { kind: "reading" }, undefined)).toMatchObject({ text: OPEN_STEP, action: { to: "/drafts/drf_a/publish", label: "Publish this draft", needs: ["publisher"] } });
    expect(draftBar(d("open", [frag, imp]), { kind: "reading" }, undefined, { kind: "read", machines: ["mch_a"] })).toMatchObject({ text: ADOPT_STEP, action: { to: "/drafts/drf_a/publish", label: "Adopt these machines", needs: ["warden"] } });
    expect(draftBar(d("open", []), { kind: "reading" }, undefined)).toMatchObject({ text: EMPTY_STEP, action: undefined });
    expect(OPEN_STEP).toBe("Read what this draft changes on the Change step, then publish it on the Publish step.");
    expect(EMPTY_STEP).toBe("Nothing to publish: add an entry.");
  });
  test("a discarded draft has nothing left to do, and a state not known names no step", () => {
    expect(draftBar(d("discarded"), { kind: "reading" }, undefined).text).toBe(NOTHING_LEFT);
    expect(draftBar(d("frozen"), { kind: "reading" }, undefined).action).toBeUndefined();
  });
  test("a published draft whose release is not found or not read says so, and names no step", () => {
    expect(draftBar(d("published"), { kind: "unread" }, undefined).text).toBe(`Published. ${RELEASE_NOT_READ}`);
    expect(draftBar(d("published"), { kind: "none" }, undefined).text).toBe(`Published. ${NO_RELEASE}`);
    expect(draftBar(d("published"), { kind: "reading" }, undefined).action).toBeUndefined();
  });
  test("a published draft gives the date and the first thing that waits, in the order a person acts", () => {
    const published = /^Published \d{1,2} Dec 2026, \d\d:\d\d\./;
    expect(draftBar(d("published"), found, undefined).text).toMatch(/Reading where each machine stands\.$/);
    expect(draftBar(d("published"), found, [st("applied"), st("unread", "mch_b")]).text).toMatch(/The state of 1 machine was not read, so no step is named\.$/);
    const unknown = draftBar(d("published"), found, [st("unknown", "mch_a", { operation: "op_a" })]);
    expect(unknown.action).toMatchObject({ to: "/operations/op_a", label: "Open the operation" });
    expect(draftBar(d("published"), found, [st("drift", "mch_a")]).action?.label).toBe("Decide on the change");
    const waiting = draftBar(d("published"), found, [st("waits", "mch_a", { plan: "pln_a" }), st("not-applied", "mch_b")]);
    expect(waiting.text).toMatch(published);
    expect(waiting.text).toMatch(/1 plan waits for approval by a warden\.$/);
    expect(waiting.action).toMatchObject({ to: "/plans/pln_a", label: "Read the plan" });
    expect(draftBar(d("published"), found, [st("waits", "mch_a", { plan: "pln_a" }), st("waits", "mch_b", { plan: "pln_b" })]).text).toMatch(/2 plans wait for approval by a warden\.$/);
    expect(draftBar(d("published"), found, [st("running"), st("approved", "mch_b")]).text).toMatch(/2 plans are approved or running\. Wait for Bronzeward\.$/);
    const apply = draftBar(d("published"), found, [st("not-applied")]);
    expect(apply.text).toMatch(/1 machine is not applied yet\. Apply is on the release\./);
    expect(apply.action).toMatchObject({ to: `/releases/${REL}`, label: "Open the release" });
  });
  // The server refuses an apply-config plan for a machine with no Applied configuration ("adopt it first", internal/api/plans.go:296-298),
  // so a machine nothing is applied on is led to adoption, never to the apply flow.
  test("a machine with no Applied configuration is led to adoption, not to Apply (internal/api/plans.go:296-298)", () => {
    const held = [imp, { ...imp, machine: "mch_b" }];
    const one = draftBar(d("published", held), found, [st("unadopted")]);
    expect(one.text).toMatch(/1 machine is not adopted yet: adopt it on the Publish step\.$/);
    expect(one.action).toMatchObject({ to: "/drafts/drf_a/publish", label: "Adopt these machines", needs: ["warden"] });
    expect(draftBar(d("published", held), found, [st("unadopted"), st("unadopted", "mch_b")]).text).toMatch(/2 machines are not adopted yet: adopt them on the Publish step\.$/);
    // Adoption comes before an apply for another machine.
    const both = draftBar(d("published", held), found, [st("not-applied"), st("unadopted", "mch_b")]);
    expect(both.text).toMatch(/not adopted yet/);
    expect(both.action?.label).toBe("Adopt these machines");
    expect(draftSteps("published", found, [st("unadopted")]).map((x) => x.mark)).toEqual(["done", "done", "current", "later"]);
  });
  // The Publish step offers Adopt only for the machines this draft imported, so a release's machine that an earlier draft imported is
  // sent to its own page: the bar never names a step that would say there is nothing to do.
  test("an unadopted machine another draft imported is led to its own page, not to this draft's Publish step", () => {
    const bar = draftBar(d("published", [imp]), found, [st("unadopted"), st("unadopted", "mch_b")]);
    expect(bar.text).toMatch(/2 machines are not adopted yet\. A machine's own page makes its adopt plan\.$/);
    expect(bar.action).toMatchObject({ to: "/machines/mch_a", label: "Open the machine" });
    expect(draftBar(d("published", [imp]), found, [st("unadopted"), st("unselected", "mch_b")]).action).toMatchObject({ to: "/drafts/drf_a/publish" });
  });
  // Approval is done for a plan that waits for a warden to start it: the step in hand is the apply, unless another machine
  // still waits for its approval.
  test("a plan approved and not started leaves the Approve step done, and a machine still to approve keeps it current", () => {
    expect(draftSteps("published", found, [st("to-start")]).map((x) => x.mark)).toEqual(["done", "done", "done", "current"]);
    expect(draftSteps("published", found, [st("to-start"), st("waits", "mch_b")]).map((x) => x.mark)).toEqual(["done", "done", "current", "later"]);
  });
  test("a finished draft says nothing is left to do, and a machine a later release replaced is counted", () => {
    expect(draftBar(d("published"), found, [st("applied")])).toMatchObject({ label: "Up to date", action: undefined });
    expect(draftBar(d("published"), found, [st("applied")]).text).toMatch(new RegExp(`${NOTHING_LEFT}$`));
    expect(draftBar(d("published"), found, [st("replaced"), st("applied")]).text).toMatch(/Another release is selected on 1 machine\. Nothing is left to do here\.$/);
    // Where no machine has it selected, no count is said and the release is not called up to date.
    expect(draftBar(d("published"), found, [st("replaced")])).toMatchObject({ label: "Nothing to do" });
    expect(draftBar(d("published"), found, [st("replaced")]).text).toMatch(/Another release is selected on every machine\. Nothing is left to do here\.$/);
  });
  test("no sentence holds a revision number or an identifier", () => {
    const all = [draftBar(d("open"), { kind: "reading" }, undefined), draftBar(d("published"), found, [st("waits", "mch_a", { plan: "pln_a" })]), draftBar(d("published"), found, [st("applied")])];
    for (const b of all) expect(b.text).not.toMatch(/revision|pln_|rel_|mch_|op_/);
  });
});

describe("what it did", () => {
  test("machines are grouped by reading in the order a person acts", () => {
    const g = groups([st("applied", "a"), st("waits", "b"), st("applied", "c"), st("unknown", "d")]);
    expect(g.map((x) => [x.reading, x.machines])).toEqual([["unknown", ["d"]], ["waits", ["b"]], ["applied", ["a", "c"]]]);
  });
});
