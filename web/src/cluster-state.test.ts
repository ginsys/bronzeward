// The cluster page's states (docs/design/console-pages.md §4, ginsys/bronzeward#1352): one badge per
// machine, one next-step sentence for the cluster, and the path strip of a cluster's first time.

import { describe, expect, test } from "vitest";
import type { components } from "./api/v1";
import { readFileSync } from "node:fs";
import { ADOPTED, badgeOf, chips, clusterBar, machineBar, releaseName, rowStep, showsStrip, STEPS, titleBadge, type Facts } from "./cluster-state.ts";
import type { Position } from "./nextstep.tsx";

type S = components["schemas"];

const NAMES = ["ash", "birch", "cedar", "elm", "fir", "hazel", "larch", "maple", "oak", "rowan"];
type Over = { machine?: Partial<S["MachineBody"]> } & Partial<Omit<Position, "machine">>;
const pos = (n: number, over: Over = {}): Position => ({
  ingestion: null, draft: null, plan: null, operation: null, rolloutHeldBy: null, hostnameHeldBy: null, step: "no-step", ...over,
  machine: {
    id: `mch_${n}`, cluster: "cl_a", name: NAMES[n], role: "worker", hardware: { talosNodeId: `node${n}`, smbiosUuid: null }, platform: "metal",
    talosEndpoint: `192.0.2.${11 + n}:50000`, desired: null, applied: null, pendingConvergence: false, formOnly: false, observed: null, frozen: false,
    scopeState: "normal", openDrift: null, ...over.machine,
  },
} as Position);
const applied = (release: string, source: string) => ({ release, source, importBase: null });
const upToDate = (n: number) => pos(n, { machine: { desired: "rel_2", applied: applied("rel_2", "operation") } });
const adopted = (n: number, over: Partial<S["MachineBody"]> = {}) => pos(n, { machine: { desired: "rel_1", applied: applied("rel_1", "adoption"), ...over } });
const toAdopt = (n: number) => pos(n, { step: "draft-to-publish", draft: { id: "drf_1", state: "open", revision: 3 } });
const plan = (n: number, over: object = {}) => ({ id: `pln_${n}`, state: "proposed", operation: "apply-config", release: "rel_2", approvalCurrent: null, createdAt: "", expiresAt: "", ...over }) as Position["plan"];
const operation = (state: string) => ({ id: "op_1", kind: "apply-config", state, plan: "pln_1", createdAt: "" }) as Position["operation"];
const drift = { revision: 1, observation: "obs_1", lastObservation: "obs_1", lateLanding: null };

const draft = (id: string, title: string, state = "open", entries: unknown[] = []) => ({ id, cluster: "cl_a", title, state, revision: 3, entries }) as unknown as S["DraftBody"];
const release = (id: string, draftId: string, kinds: string[] = [], cluster = "cl_a") =>
  ({ id, cluster, draft: draftId, publishedAt: "2026-11-28T11:00:00Z", sources: kinds.map((kind) => ({ kind })) }) as unknown as S["ReleaseBody"];

const onboard = draft("drf_1", "Onboard orchard", "published");
const change = draft("drf_2", "Add time servers", "published");
const facts = (positions: (Position | undefined)[], over: Partial<Facts> = {}): Facts => ({
  cluster: "cl_a", machines: positions.map((p, i) => p?.machine ?? pos(i).machine), positions: positions.map((p) => (p === undefined ? undefined : { position: p, recovery: false })),
  drafts: [onboard, change], releases: [release("rel_1", "drf_1"), release("rel_2", "drf_2", ["fragment"])], ...over,
});
const first = (positions: (Position | undefined)[], over: Partial<Facts> = {}) => facts(positions, { drafts: [onboard], releases: [release("rel_1", "drf_1")], ...over });
const all = (make: (n: number) => Position, count = 10) => Array.from({ length: count }, (_, n) => make(n));
const bar = (f: Facts) => clusterBar(f)!;

describe("a machine's badge is the first state that holds", () => {
  const cases: [string, Position, string, string][] = [
    ["an unresolved operation", pos(0, { operation: operation("unresolved"), machine: { frozen: true } }), "Outcome unknown", "red"],
    ["a scope in recovery", pos(0, { machine: { scopeState: "pre-restore-unaccounted", frozen: true } }), "In recovery", "red"],
    ["an operation in flight", pos(0, { operation: operation("sending"), machine: { openDrift: drift } }), "Applying", "blue"],
    ["an open change on the machine", pos(0, { machine: { openDrift: drift, frozen: true } }), "Changed on the machine", "red"],
    ["a freeze with nothing under way", pos(0, { machine: { frozen: true, desired: "rel_2", applied: applied("rel_1", "operation"), pendingConvergence: true } }), "Frozen", "grey"],
    ["a current approval", pos(0, { step: "awaiting-dispatch", plan: plan(0, { state: "approved", approvalCurrent: true }) }), "Approved", "blue"],
    ["an approval whose apply is not started", pos(0, { step: "awaiting-apply", plan: plan(0, { state: "approved", approvalCurrent: true, awaitsApplyStart: true }) }), "Waits to start", "amber"],
    ["a proposed plan", pos(0, { step: "awaiting-approval", plan: plan(0) }), "Waits for approval", "amber"],
    ["an approval from an earlier epoch", pos(0, { step: "awaiting-approval", plan: plan(0, { state: "approved", approvalCurrent: false }) }), "Waits for approval", "amber"],
    ["a running import", pos(0, { step: "import-running" }), "Importing", "blue"],
    ["a paused import", pos(0, { step: "import-paused" }), "Importing", "amber"],
    ["a stalled import", pos(0, { step: "import-stalled" }), "Importing", "red"],
    ["an import in an open draft", toAdopt(0), "Imported", "amber"],
    ["a published import nothing is applied to", pos(0, { step: "needs-plan", machine: { desired: "rel_1" } }), "Imported", "amber"],
    ["no import", pos(0, { step: "not-handed-over" }), "Not imported", "amber"],
    ["an adoption whose release compiled other bytes", adopted(0, { pendingConvergence: true }), "Adopted", "green"],
    ["a later release over an adoption", adopted(0, { desired: "rel_2", pendingConvergence: true }), "Release not applied yet", "amber"],
    ["a release over an apply", pos(0, { machine: { desired: "rel_3", applied: applied("rel_2", "operation"), pendingConvergence: true } }), "Release not applied yet", "amber"],
    ["nothing left", upToDate(0), "Up to date", "green"],
    ["an applied machine with no Desired", pos(0, { machine: { applied: applied("rel_1", "adoption") } }), "State not shown", "grey"],
  ];
  test.each(cases)("%s", (_, p, word, tone) => {
    expect(badgeOf({ position: p, recovery: false })).toMatchObject({ word, tone });
  });
  test("recovery mode puts a machine whose scope is not released in recovery, and a position not read says so", () => {
    expect(badgeOf({ position: upToDate(0), recovery: true }).word).toBe("In recovery");
    expect(badgeOf({ position: pos(0, { machine: { scopeState: "released", desired: "rel_2", applied: applied("rel_2", "operation") } }), recovery: true }).word).toBe("Up to date");
    expect(badgeOf(undefined)).toMatchObject({ word: "State not read", tone: "grey" });
  });
});

describe("the counts", () => {
  test("one badge per machine, so the counts add up to the total, in the order a person acts", () => {
    const f = facts([...all(upToDate, 8), pos(8, { step: "awaiting-approval", plan: plan(8) }), pos(9, { machine: { frozen: true } })]);
    expect(chips(f).map((c) => [c.text, c.count])).toEqual([["1 waits for approval", 1], ["8 up to date", 8], ["1 frozen", 1]]);
    expect(chips(f).reduce((n, c) => n + c.count, 0)).toBe(10);
  });
  test("the title badge is the worst state with its count", () => {
    expect(titleBadge(facts([...all(upToDate, 9), pos(9, { step: "awaiting-approval", plan: plan(9) })]))).toMatchObject({ word: "1 waits for approval", tone: "amber" });
    expect(titleBadge(facts(all(upToDate)))).toMatchObject({ word: "Up to date", tone: "green" });
    expect(titleBadge(first(all(toAdopt)))).toMatchObject({ word: "Imported, not managed yet", tone: "amber" });
    expect(titleBadge(facts([upToDate(0), pos(1, { machine: { openDrift: drift } })]))).toMatchObject({ word: "1 changed on the machine", tone: "red" });
    expect(titleBadge(facts([]))).toBeUndefined();
  });
  test("a machine whose position was not read comes first of all, as in the next-step bar, whatever else holds (ginsys/bronzeward#1352)", () => {
    const waits = pos(1, { step: "awaiting-approval", plan: plan(1) });
    const drifted = pos(1, { machine: { openDrift: drift } });
    const unreadBeside = (other: Position) => facts([upToDate(0), other, undefined]);
    expect(titleBadge(unreadBeside(waits))).toMatchObject({ word: "1 not read", tone: "grey" });
    expect(titleBadge(unreadBeside(drifted))).toMatchObject({ word: "1 not read", tone: "grey" });
    // The drift is still counted: the chips and the machine's own row say it.
    expect(chips(unreadBeside(drifted)).map((c) => c.text)).toContain("1 changed on the machine");
    expect(badgeOf({ position: drifted, recovery: false }).word).toBe("Changed on the machine");
    // The bar says the same as the badge, which is the point.
    expect(bar(unreadBeside(drifted)).text).toBe("The state of 1 machine was not read, so no step is named for the cluster.");
    // Nothing unread: the order is the one a person acts in.
    expect(titleBadge(facts([upToDate(0), waits, pos(2, { machine: { openDrift: drift } })]))).toMatchObject({ word: "1 changed on the machine", tone: "red" });
  });
  test("the title says the cluster is not managed yet only where that holds for every machine", () => {
    expect(titleBadge(first([toAdopt(0), adopted(1)]))).toMatchObject({ word: "1 imported", tone: "amber" });
  });
  test("a mix that holds a state with no name still reads as a sentence", () => {
    const odd = pos(1, { machine: { applied: applied("rel_1", "adoption") } });
    expect(clusterBar(facts([upToDate(0), odd]))!.text).toBe("1 machine is up to date; 1 is without a state shown.");
  });
});

describe("the next step of a cluster", () => {
  test("no machine", () => {
    expect(bar(facts([]))).toMatchObject({ text: "No machine recorded. Connect with a talosconfig, or add one.", action: undefined });
  });

  test("stage 1: imports still reading", () => {
    expect(bar(first([toAdopt(0), pos(1, { step: "import-running" })]))).toMatchObject({ stage: 1, text: "1 of 2 imports is stored. The rest are still reading.", action: undefined });
  });

  test("a paused import is the one to open", () => {
    const p = pos(1, { step: "import-paused", ingestion: { id: "ing_1", kind: "import", state: "paused", draft: "drf_1", operation: null, createdAt: "", leaseLapsed: false } });
    expect(bar(first([toAdopt(0), p]))).toMatchObject({ stage: 1, text: "1 of 2 imports is stored. An import waits for review of the staged change.", action: { to: "/ingestions/ing_1", label: "The import" } });
  });

  test("stage 2: imported into an open draft, for ten, for one and for a part", () => {
    expect(bar(first(all(toAdopt), { drafts: [draft("drf_1", "Onboard orchard")] }))).toMatchObject({
      stage: 2,
      text: "Bronzeward holds the configuration of all 10 machines in the draft “Onboard orchard”. Adopting records what each machine runs as its starting point. Nothing is sent to a machine.",
      action: { to: "/drafts/drf_1", label: "Review and adopt", needs: ["warden"], filled: true },
    });
    expect(bar(first([toAdopt(0)], { drafts: [draft("drf_1", "Onboard orchard")] })).text).toContain("the configuration of the machine in the draft “Onboard orchard”.");
    expect(bar(first([toAdopt(0), adopted(1)], { drafts: [draft("drf_1", "Onboard orchard")] })).text).toContain("the configuration of 1 of 2 machines in the draft");
  });

  test("stage 2: the import is published and nothing is adopted yet", () => {
    const published = (n: number) => pos(n, { step: "needs-plan", machine: { desired: "rel_1" } });
    const imports = draft("drf_1", "Onboard orchard", "published", [{ kind: "import-base", machine: "mch_0" }, { kind: "import-base", machine: "mch_1" }]);
    const b = bar(first(all(published, 2), { drafts: [imports] }));
    expect(b.text).toContain("the configuration of all 2 machines in the release “Onboard orchard, published ");
    expect(b.action).toMatchObject({ to: "/drafts/drf_1", label: "Review and adopt" });
  });

  // The draft page adopts only the machines its own draft imported: a later release's draft may hold none of them.
  test("stage 2: a selected release whose draft does not hold every import gets the sentence and no link", () => {
    const published = (n: number) => pos(n, { step: "needs-plan", machine: { desired: "rel_2" } });
    const assignments = draft("drf_2", "Assign", "published", [{ kind: "assignment", machine: "mch_0" }]);
    const partial = draft("drf_2", "Assign", "published", [{ kind: "import-base", machine: "mch_0" }]);
    for (const d of [assignments, partial]) {
      const b = bar(first(all(published, 2), { drafts: [onboard, d], releases: [release("rel_2", "drf_2")] }));
      expect(b.text).toContain("Bronzeward holds the configuration of all 2 machines in the release “Assign, published ");
      expect(b.action).toBeUndefined();
    }
  });

  // pendingConvergence compares configuration digests, never release identifiers (persistence and API §9.3).
  test("an older Applied release with the selected release's configuration is not called the selected release applied", () => {
    const same = pos(0, { machine: { desired: "rel_2", applied: applied("rel_1", "operation"), pendingConvergence: false } });
    expect(bar(facts([same])).text).toBe("On the machine the applied configuration matches the selected release's, and no change made on it is open. Nothing is left to do.");
    expect(machineBar({ position: same, recovery: false }, "ash")!.text).toBe("The applied configuration matches the selected release's, and no change made on the machine is open. Nothing is left to do.");
  });

  // The value is the schema's own: a made-up one passed every test here once.
  test("an adoption is told by the source the database stores", () => {
    const schema = readFileSync(`${import.meta.dirname}/../../internal/migrate/migrations/0001_schema.sql`, "utf8");
    const stored = /applied_source\s+text CHECK \(applied_source IN \(([^)]*)\)\)/.exec(schema)![1]!;
    expect(stored.split(",").map((v) => v.trim().replaceAll("'", ""))).toContain(ADOPTED);
    expect(badgeOf({ position: adopted(0, { pendingConvergence: true }), recovery: false }).word).toBe("Adopted");
  });

  // ginsys/bronzeward#1541: after adopting, the next step leads to the page of settings the machines share.
  test("stage 3: every machine adopted, nothing but the import published, the next step opens the share page", () => {
    expect(bar(first(all((n) => adopted(n))))).toMatchObject({
      stage: 3,
      text: "Bronzeward records what each machine runs. Adopting sent nothing. Split what you imported into shared parts: what several machines repeat becomes a fragment, and the rest stays on each machine. Or create a draft and add a fragment yourself.",
      action: { to: "/clusters/cl_a/proposals", label: "Split what you imported into shared parts", needs: ["author"], filled: true },
    });
    expect(bar(first(all((n) => adopted(n, { pendingConvergence: true })))).stage).toBe(3);
    expect(bar(first(all((n) => adopted(n), 2)))).toMatchObject({ action: { to: "/clusters/cl_a/proposals" } });
  });

  test("stage 3: one machine has nothing to share with another, so Create draft stays the step and says why", () => {
    expect(bar(first([upToDate(0)]))).toMatchObject({
      stage: 3,
      text: "No release of this cluster uses a fragment yet. What you add is a patch on top of each machine's imported configuration. One machine has nothing to share with another.",
      action: { to: "/drafts/new?cluster=cl_a", label: "Create draft", needs: ["author"], filled: true },
    });
    expect(bar(first([adopted(0)])).text).toMatch(/^Bronzeward records what each machine runs\. Adopting sent nothing\. No release of this cluster uses a fragment yet/);
  });

  test("the strip names step 3 for what it now offers, sharing settings", () => {
    expect(STEPS[2]).toBe("Share settings");
  });

  test("stage 4: a draft is open", () => {
    const empty = draft("drf_3", "Time");
    expect(bar(first(all((n) => adopted(n)), { drafts: [onboard, empty] }))).toMatchObject({
      stage: 3,
      text: "Add a fragment and give it to the machines that should get it, then publish. Publishing sends nothing to a machine.",
      action: { to: "/drafts/drf_3", label: "Open the draft" },
    });
    expect(bar(first(all((n) => adopted(n)), { drafts: [draft("drf_3", "Time", "open", [{ kind: "fragment" }])] })).stage).toBe(4);
  });

  test("stage 5: released and not applied", () => {
    const behind = (n: number) => adopted(n, { desired: "rel_2", pendingConvergence: true });
    expect(bar(facts(all(behind)))).toMatchObject({
      stage: 5,
      text: "Read what each machine would receive, then apply. Nothing reaches a machine until a plan is approved.",
      action: { to: "/releases/rel_2/apply", label: "Apply to machines", needs: ["publisher"] },
    });
  });

  test("stage 6: up to date, with Create draft outlined", () => {
    expect(bar(facts(all(upToDate)))).toMatchObject({
      stage: 7, label: "Up to date",
      // The comparison is of configurations, not of release names (persistence and API §9.3).
      text: "On all 10 machines the applied configuration matches the selected release's, and no change made on a machine is open. Nothing is left to do.",
      action: { label: "Create draft", filled: false },
    });
    expect(bar(facts([upToDate(0)])).text).toBe("On the machine the applied configuration matches the selected release's, and no change made on it is open. Nothing is left to do.");
  });

  test("waiting plans, one and many", () => {
    const waits = (n: number) => pos(n, { step: "awaiting-approval", plan: plan(n) });
    // Only this plan: an earlier one may well have been sent to the machine.
    expect(bar(facts([upToDate(0), waits(8)]))).toMatchObject({ text: "A plan for oak waits for approval by a warden. This plan has sent nothing to oak.", action: { to: "/plans/pln_8", label: "Read the plan" } });
    expect(bar(facts([waits(0), waits(1)]))).toMatchObject({ text: "2 plans wait for approval by a warden.", action: { to: "/plans/pln_0", label: "Read the first plan" } });
    const stale = pos(8, { step: "awaiting-approval", plan: plan(8, { state: "approved", approvalCurrent: false }) });
    expect(bar(facts([stale])).text).toBe("A plan for oak waits for approval by a warden. Its approval is from an earlier epoch: it must be approved again.");
  });

  test("approved and applying wait for Bronzeward, with what holds one plan", () => {
    const behind = { desired: "rel_2", applied: applied("rel_1", "adoption"), pendingConvergence: true };
    const approved = (n: number, over: Over = {}) => pos(n, { step: "awaiting-dispatch", plan: plan(n, { state: "approved", approvalCurrent: true }), machine: behind, ...over });
    expect(bar(facts([approved(0), approved(1)]))).toMatchObject({ stage: 5, text: "2 plans are approved or running. Wait for Bronzeward.", action: undefined });
    expect(bar(facts([approved(0, { rolloutHeldBy: { id: "op_9", machine: "mch_9" } })])).text).toBe("1 plan is approved or running. Wait for Bronzeward. Held now: another machine's operation holds the cluster's rollout scope.");
  });

  test("a plan held by a node name says so, not only that it waits", () => {
    const behind = { desired: "rel_2", applied: applied("rel_1", "adoption"), pendingConvergence: true };
    const approved = (n: number, over: Over = {}) => pos(n, { step: "awaiting-dispatch", plan: plan(n, { state: "approved", approvalCurrent: true }), machine: behind, ...over });
    const holder = { id: "mch_9", cluster: "cl_a", name: "rowan", talosEndpoint: "192.0.2.20:50000" } as unknown as Position["hostnameHeldBy"];
    const named = (n: number) => approved(n, { hostnameHeldBy: holder });
    expect(bar(facts([named(8)]))).toMatchObject({
      text: "1 plan is approved or running. Held now: the last release applied to another machine records the Kubernetes node name this plan would give oak.",
      action: { to: "/machines/mch_8", label: "Open the machine" },
    });
    expect(bar(facts([approved(0), named(8)]))).toMatchObject({ text: "2 plans are approved or running. Wait for Bronzeward. 1 of them waits for another machine's hostname.", action: { to: "/machines/mch_8" } });
    expect(bar(facts([named(0), named(8)])).text).toBe("2 plans are approved or running. 2 of them wait for another machine's hostname.");
    expect(rowStep({ position: named(8), recovery: false })).toEqual({ text: "Waits for another machine's hostname", to: "/machines/mch_8" });
    expect(rowStep({ position: approved(8), recovery: false })).toEqual({ text: "Wait for Bronzeward" });
  });

  test("what needs a person's attention comes first", () => {
    const changed = (n: number) => pos(n, { machine: { openDrift: drift } });
    const waits = pos(5, { step: "awaiting-approval", plan: plan(5) });
    expect(bar(facts([changed(0), changed(1), waits]))).toMatchObject({ stage: undefined, text: "2 machines were changed on the machine: adopt or revert.", action: { to: "/machines/mch_0/drift", label: "Decide on the change" } });
    expect(bar(facts([changed(0)])).text).toBe("1 machine was changed on the machine: adopt or revert.");
    expect(bar(facts([changed(0), pos(8, { operation: operation("unresolved") })]))).toMatchObject({
      text: "The outcome of an operation on oak is not yet established. The controller keeps examining it.", action: { to: "/operations/op_1", label: "Open the operation" },
    });
    expect(bar(facts([changed(0), pos(1, { machine: { scopeState: "blocked" } })]))).toMatchObject({ text: "1 machine is in recovery. No step is offered here.", action: undefined });
  });

  test("a machine with no import", () => {
    expect(bar(facts([upToDate(0), pos(1, { step: "not-handed-over" })]))).toMatchObject({
      text: "1 machine is not imported yet. An import reads the node and writes nothing to it.", action: { to: "/ingestions/new?machine=mch_1", label: "Import this machine" },
    });
  });

  test("a mix with nothing to press counts the machines and never says nothing is left", () => {
    const b = bar(facts([...all(upToDate, 9), pos(9, { machine: { frozen: true } })]));
    expect(b).toMatchObject({ text: "9 machines are up to date; 1 is frozen.", action: { label: "Create draft", filled: false } });
  });

  test("a position not read leaves the bar without a claim about the whole cluster", () => {
    const b = bar(facts([upToDate(0), undefined]));
    expect(b).toMatchObject({ stage: undefined, text: "The state of 1 machine was not read, so no step is named for the cluster.", action: undefined });
  });
});

// The position's own order (persistence and API §9.3): work under way comes before an open change on the machine.
describe("a machine's state follows the position's order", () => {
  const word = (p: Position) => badgeOf({ position: p, recovery: false }).word;
  const current = plan(0, { state: "approved", approvalCurrent: true });
  test("an approved or waiting plan and an import come before a change made on the machine and before a freeze", () => {
    expect(word(pos(0, { step: "awaiting-dispatch", plan: current, machine: { openDrift: drift } }))).toBe("Approved");
    expect(word(pos(0, { step: "awaiting-approval", plan: plan(0), machine: { openDrift: drift } }))).toBe("Waits for approval");
    expect(word(pos(0, { step: "import-paused", machine: { openDrift: drift } }))).toBe("Importing");
    expect(word(pos(0, { step: "awaiting-approval", plan: plan(0), machine: { frozen: true } }))).toBe("Waits for approval");
  });
  test("an import of a managed machine in an open draft is not up to date: the draft is what to publish", () => {
    const again = pos(0, { step: "draft-to-publish", draft: { id: "drf_3", state: "open", revision: 1 }, machine: { desired: "rel_2", applied: applied("rel_2", "operation") } });
    expect(word(again)).toBe("Imported again");
    expect(rowStep({ position: again, recovery: false })).toEqual({ text: "Publish its draft", to: "/drafts/drf_3" });
    expect(bar(facts([upToDate(1), again]))).toMatchObject({ text: "1 machine has a new import in an open draft. Publishing it sends nothing to a machine.", action: { to: "/drafts/drf_3", label: "Open the draft" } });
  });
  test("a frozen machine nobody imported is not counted as a stored import", () => {
    const frozen = pos(1, { machine: { frozen: true } });
    expect(bar(first([pos(0, { step: "import-running" }), frozen])).text).toBe("0 of 1 import is stored. 1 is still reading. 1 machine is not imported yet.");
  });
  test("up to date needs a position that says no-step: a step this client does not know claims nothing", () => {
    expect(word(upToDate(0))).toBe("Up to date");
    expect(word(pos(0, { step: "a-later-step" as Position["step"], machine:{ desired: "rel_2", applied: applied("rel_2", "operation") } }))).toBe("State not shown");
    expect(word(pos(0, { step: "needs-plan", machine: { desired: "rel_2", applied: applied("rel_2", "operation") } }))).toBe("State not shown");
  });
  test("a plan that waits to start under a step this client does not know draws no bar", () => {
    const later = pos(0, { step: "a-later-step" as Position["step"], plan: plan(0, { state: "approved", approvalCurrent: true, awaitsApplyStart: true }) });
    expect(machineBar({ position: later, recovery: false }, "ash")).toBeUndefined();
  });
  test("an import running beside a machine nobody started says which is which, and offers the one to start", () => {
    expect(bar(first([pos(0, { step: "import-running" }), pos(1, { step: "not-handed-over" })]))).toMatchObject({
      stage: 1, text: "0 of 1 import is stored. 1 is still reading. 1 machine is not imported yet.",
      action: { to: "/ingestions/new?machine=mch_1", label: "Import this machine", needs: ["warden"] },
    });
  });
  test("importing needs a warden, on the cluster page and the machine page", () => {
    const none = pos(1, { step: "not-handed-over" });
    expect(bar(facts([upToDate(0), none])).action?.needs).toEqual(["warden"]);
    expect(machineBar({ position: none, recovery: false }, "birch")?.action).toMatchObject({ label: "Import this machine", needs: ["warden"] });
  });
  test("an adopted machine pending its release keeps the link that makes the plan", () => {
    const pending = pos(0, { step: "needs-plan", machine: { desired: "rel_1", applied: applied("rel_1", "adoption"), pendingConvergence: true } });
    expect(machineBar({ position: pending, recovery: false }, "ash")).toMatchObject({ text: "Adopting sent nothing. The release's configuration may differ from what was read from the machine.", action: { label: "Create the apply-config plan", filled: false } });
  });
});

describe("the path strip is for a cluster's first time", () => {
  test("it shows with at most one release of this cluster that uses a fragment", () => {
    const r = (id: string, kinds: string[], cluster?: string) => release(id, "drf_1", kinds, cluster);
    expect(showsStrip([], "cl_a")).toBe(true);
    expect(showsStrip([r("rel_1", ["assignment"]), r("rel_2", ["fragment", "fragment"])], "cl_a")).toBe(true);
    expect(showsStrip([r("rel_2", ["fragment"]), r("rel_3", ["fragment"], "cl_b"), r("rel_4", ["profile"])], "cl_a")).toBe(true);
    expect(showsStrip([r("rel_2", ["fragment"]), r("rel_3", ["fragment"])], "cl_a")).toBe(false);
  });
});

describe("a release is named without its identifier", () => {
  test("by its draft's title and date, else by its kind and date", () => {
    expect(releaseName("rel_2", facts([]))).toMatch(/^Add time servers, published /);
    expect(releaseName("rel_2", facts([], { drafts: [draft("drf_2", "a\nb")] }))).toMatch(/^Untitled draft, published /);
    expect(releaseName("rel_2", facts([], { drafts: [] }))).toMatch(/^a release published /);
    expect(releaseName("rel_9", facts([]))).toBe("a release not read");
  });
});

describe("a row's next step", () => {
  test("what the person does for this machine", () => {
    const step = (p: Position) => rowStep({ position: p, recovery: false });
    expect(step(upToDate(0))).toEqual({ text: "Nothing to do" });
    expect(step(toAdopt(0))).toEqual({ text: "Adopt it" });
    expect(step(pos(8, { step: "awaiting-approval", plan: plan(8) }))).toEqual({ text: "Approve the plan", to: "/plans/pln_8" });
    expect(step(pos(0, { machine: { frozen: true } }))).toEqual({ text: "Frozen; a warden can unfreeze" });
    expect(step(adopted(0, { pendingConvergence: true, formOnly: true })).text).toBe("Same settings; the first apply replaces the node's own text.");
    expect(step(adopted(0, { pendingConvergence: true })).text).toBe("Adopting sent nothing. The release's configuration may differ from what was read from the machine.");
    expect(step(adopted(0, { desired: "rel_2", pendingConvergence: true }))).toEqual({ text: "Apply the release", to: "/releases/rel_2/apply" });
    expect(step(pos(0, { step: "not-handed-over" }))).toEqual({ text: "Import it", to: "/ingestions/new?machine=mch_0" });
    expect(step(pos(0, { machine: { openDrift: drift } }))).toEqual({ text: "Decide on the change", to: "/machines/mch_0/drift" });
  });
});
