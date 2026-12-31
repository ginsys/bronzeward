// @vitest-environment happy-dom
// The cluster's page and the Machines page say the same of a machine (ginsys/bronzeward#1832): one served machine
// and position, drawn on both, gives one word in one colour, for every state the pages know.

import { act, createElement as h, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { ClusterItem } from "./cluster-page.tsx";
import { badgeOf, KINDS } from "./cluster-state.ts";
import { driftPath } from "./plan.tsx";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { Machines } from "./machines.tsx";
import type { Position } from "./nextstep.tsx";
import { type Role, ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const CL = "cl_a";
const MCH = "mch_b";
const cluster = { id: CL, name: "office", endpoint: "https://192.0.2.1:6443", contract: "v1.14", talosClusterId: "tcid-office" };
const machine = {
  id: MCH, cluster: CL, name: "ash", role: "worker", hardware: { smbiosUuid: null, talosNodeId: "node-a", serial: null }, platform: "metal",
  talosEndpoint: "192.0.2.11:50000", desired: null, applied: null, pendingConvergence: false, formOnly: false, observed: null, frozen: false,
  scopeState: "normal", openDrift: null,
};
const drift = { revision: 1, observation: "obs_1", lastObservation: "obs_1", lateLanding: null };
const applied = (release: string, source = "operation") => ({ release, source, importBase: null });
const plan = (over: object = {}) => ({ id: "pln_1", state: "proposed", operation: "apply-config", release: "rel_2", approvalCurrent: null, createdAt: "", expiresAt: "", ...over });
const operation = (state: string) => ({ id: "op_1", kind: "apply-config", state, plan: "pln_1", createdAt: "" });
const position = (over: object = {}, of: object = {}): Position =>
  ({ ingestion: null, draft: null, plan: null, operation: null, rolloutHeldBy: null, hostnameHeldBy: null, step: "no-step", ...over, machine: { ...machine, ...of } }) as unknown as Position;

// One position for each state of cluster-state.ts, by its word; `null` is a position that cannot be read.
const CASES: [string, Position | null, string][] = [
  ["an unresolved operation", position({ operation: operation("unresolved") }), "Outcome unknown"],
  ["a scope in recovery", position({}, { scopeState: "pre-restore-unaccounted" }), "In recovery"],
  ["a changed machine that was adopted", position({}, { openDrift: drift, desired: "rel_1", applied: applied("rel_1", "adoption"), pendingConvergence: true }), "Changed on the machine"],
  ["a changed and frozen machine", position({}, { openDrift: drift, frozen: true }), "Changed on the machine"],
  ["a stalled import", position({ step: "import-stalled" }), "Importing"],
  ["a changed machine with a plan that waits", position({ step: "awaiting-approval", plan: plan() }, { openDrift: drift }), "Waits for approval"],
  ["an approval whose apply is not started", position({ step: "awaiting-apply", plan: plan({ state: "approved", approvalCurrent: true, awaitsApplyStart: true }) }), "Waits to start"],
  ["a paused import", position({ step: "import-paused" }), "Importing"],
  ["an import in an open draft", position({ step: "draft-to-publish", draft: { id: "drf_1", state: "open", revision: 3 } }), "Imported"],
  ["a new import over an applied release", position({ step: "draft-to-publish", draft: { id: "drf_1", state: "open", revision: 3 } }, { desired: "rel_1", applied: applied("rel_1") }), "Imported again"],
  ["a release not applied", position({}, { desired: "rel_2", applied: applied("rel_1"), pendingConvergence: true }), "Release not applied yet"],
  ["no import", position({ step: "not-handed-over" }), "Not imported"],
  ["a running import", position({ step: "import-running" }), "Importing"],
  ["a current approval", position({ step: "awaiting-dispatch", plan: plan({ state: "approved", approvalCurrent: true }) }), "Approved"],
  ["an operation in flight", position({ operation: operation("sending") }), "Applying"],
  ["an adoption whose release compiled other bytes", position({}, { desired: "rel_1", applied: applied("rel_1", "adoption"), pendingConvergence: true }), "Adopted"],
  ["nothing left", position({}, { desired: "rel_2", applied: applied("rel_2") }), "Up to date"],
  ["a freeze", position({}, { frozen: true }), "Frozen"],
  ["an applied machine with no Desired", position({}, { applied: applied("rel_1") }), "State not shown"],
  ["a position that cannot be read", null, "State not read"],
];

let root: Root;
let box: HTMLElement;
let served: Record<string, unknown>;
const reads = (): Reads => ({
  client: {
    read: async (path: string) => {
      const bare = path.includes("cursor=") ? "page2" : path.split("?")[0]!;
      // A path served as `undefined` never answers.
      if (bare in served && served[bare] === undefined) return new Promise(() => {});
      if (bare in served) return { kind: "ok", data: served[bare] };
      return { kind: "refused", status: 404, problem: null };
    },
  },
  settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => {
    if (live()) set(res);
    return false;
  },
  undropped: () => () => true,
  view: "v", again: 0, regained: 0, go: () => {}, failure: () => "FAILED",
}) as unknown as Reads;
const tick = () => act(async () => void (await new Promise((r) => setTimeout(r, 30))));
const shown = async (page: ReactNode, roles: Role[] = ["viewer"], value = reads()) => {
  await act(async () => void root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles, offline: false } }, h(ReadsProvider, { value }, page)))));
  await tick();
};
const press = async (text: string) => {
  const button = [...box.querySelectorAll("button")].find((b) => b.textContent!.endsWith(text))!;
  await act(async () => button.click());
  await tick();
};
const rows = () => [...box.querySelectorAll('[aria-label="Machines"] tbody tr')].map((r) => r.firstElementChild!.textContent);
// What a page's row says of the machine's state, and in which colour.
const said = (table: string) => {
  const cell = box.querySelector(`[aria-label="${table}"] tbody tr`)!;
  const badge = cell.querySelector(".state");
  return { word: (badge ?? cell.lastElementChild!).textContent!.replace(/^\S /, badge === null ? "$&" : ""), tone: badge?.getAttribute("data-tone") };
};

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

const serve = (p: Position | null) => {
  served = {
    [`/clusters/${CL}`]: cluster, "/clusters": { items: [cluster] }, "/drafts": { items: [] }, "/releases": { items: [] },
    "/machines": { items: [p?.machine ?? machine] }, ...(p !== null && { [`/machines/${MCH}/position`]: p }),
  };
};

describe("the Machines page says of a machine what its cluster's page says", () => {
  test.each(CASES)("%s", async (_, p, word) => {
    serve(p);
    await shown(h(ClusterItem, { id: CL }));
    const cluster = said("Machines of this cluster");
    await act(async () => root.unmount());
    root = createRoot(box);
    await shown(h(Machines, { query: "", go: () => {} }));
    expect(cluster.word).toBe(word);
    expect(said("Machines")).toEqual(cluster);
  });
  // Two changed machines: each row's link is its own, and the counts name the shown rows.
  const two = (next?: string) => {
    const a = position({}, { openDrift: drift });
    const b = position({}, { id: "mch_c", name: "birch", openDrift: drift });
    served = {
      "/clusters": { items: [cluster] }, "/machines": { items: [a.machine, b.machine], ...(next !== undefined && { next }) },
      [`/machines/${MCH}/position`]: a, "/machines/mch_c/position": b,
    };
  };
  const chips = () => [...box.querySelectorAll('[aria-label="Machines by state"] button')].map((c) => c.textContent!.replace(/^\S (?=\d+ [a-z])/, ""));
  test("a changed row leads to its own machine's decision, and is counted above the list", async () => {
    two();
    await shown(h(Machines, { query: "", go: () => {} }));
    const links = [...box.querySelectorAll('[aria-label="Machines"] a')].filter((a) => a.textContent === "Decide on the change");
    expect(links.map((a) => a.getAttribute("href"))).toEqual([driftPath(MCH), driftPath("mch_c")]);
    expect(chips()).toEqual(["All 2", "2 changed on the machine"]);
  });
  test("a row shows its state while another machine's is still read, and the counts wait for both", async () => {
    two();
    served["/machines/mch_c/position"] = undefined;
    await shown(h(Machines, { query: "", go: () => {} }));
    const states = [...box.querySelectorAll('[aria-label="Machines"] tbody tr .machine-state > div:first-child')].map((d) => d.textContent!.replace(/^\S (?=Changed)/, ""));
    expect(states).toEqual(["Changed on the machine", "Reading state"]);
    expect(chips()).toEqual(["All 2"]);
  });
  test("with more pages to read, the first count says so and the row says what is counted", async () => {
    two("c1");
    await shown(h(Machines, { query: "", go: () => {} }));
    expect(chips()).toEqual(["First 2", "2 changed on the machine"]);
    expect(box.querySelector('[aria-label="Machines by state"]')!.textContent).toContain("More machines below; counts are of these.");
  });
  test("a picked count stays picked while the next page's machines are read", async () => {
    const changed = position({}, { openDrift: drift });
    const other = position({}, { id: "mch_c", name: "birch", desired: "rel_2", applied: applied("rel_2") });
    served = {
      "/clusters": { items: [cluster] }, "/machines": { items: [changed.machine, other.machine], next: "c1" },
      page2: { items: [{ ...machine, id: "mch_d", name: "cedar" }] },
      [`/machines/${MCH}/position`]: changed, "/machines/mch_c/position": other, "/machines/mch_d/position": undefined,
    };
    await shown(h(Machines, { query: "", go: () => {} }));
    await press("1 changed on the machine");
    expect(rows()).toEqual(["ash"]);
    await press("Show more");
    expect(rows()).toEqual(["ash"]);
    expect(pressed()).toBe("1 changed on the machine");
  });
  const pressed = () => box.querySelector('[aria-label="Machines by state"] [aria-pressed="true"]')!.textContent!.replace(/^\S (?=\d+ [a-z])/, "");
  // One machine changed and one up to date, the changed count picked, and the same client for every later draw, so that
  // a refresh or a menu change is all that differs between two of them.
  const picked = async () => {
    const changed = position({}, { openDrift: drift });
    const other = position({}, { id: "mch_c", name: "birch", desired: "rel_2", applied: applied("rel_2") });
    served = {
      "/clusters": { items: [cluster] }, "/machines": { items: [changed.machine, other.machine] },
      [`/machines/${MCH}/position`]: changed, "/machines/mch_c/position": other,
    };
    const client = reads();
    const draw = (again = 0, query = "") => shown(h(Machines, { query, go: () => {} }), ["viewer"], { ...client, again } as Reads);
    await draw();
    await press("1 changed on the machine");
    return { changed, draw };
  };
  test("a refresh keeps the picked count while rows are read, also with none of its state answered", async () => {
    const { draw } = await picked();
    served[`/machines/${MCH}/position`] = undefined;
    await draw(1);
    expect(pressed()).toBe("0 changed on the machine");
    expect(rows()).toEqual(["Reading state"]);
    expect(box.textContent).not.toContain("No machine matches");
  });
  test("a change of the Cluster menu keeps the picked count while the new rows are read", async () => {
    const { draw } = await picked();
    served["/machines"] = { items: [{ ...machine, id: "mch_d", name: "cedar" }] };
    served["/machines/mch_d/position"] = undefined;
    await draw(0, `cluster=${CL}`);
    expect(pressed()).toBe("0 changed on the machine");
    expect(rows()).toEqual(["Reading state"]);
  });
  test("the pick ends when every row is read and none has the state, and stays ended", async () => {
    const { changed, draw } = await picked();
    served[`/machines/${MCH}/position`] = position({}, { desired: "rel_2", applied: applied("rel_2") });
    await draw(1);
    expect(pressed()).toBe("All 2");
    expect(rows()).toEqual(["ash", "birch"]);
    served[`/machines/${MCH}/position`] = changed;
    await draw(2);
    expect(pressed()).toBe("All 2");
    expect(rows()).toEqual(["ash", "birch"]);
  });
  // The list and the position are two reads; the row says nothing beside the state that the state's own read denies.
  test.each([
    ["a freeze lifted between the two reads", { frozen: true }, position({}, { desired: "rel_2", applied: applied("rel_2") }), "Up to date"],
    ["a form-only note that a later read drops", { formOnly: true }, position({}, { desired: "rel_2", applied: applied("rel_2") }), "Up to date"],
  ])("%s", async (_, listed, p, word) => {
    served = { "/clusters": { items: [cluster] }, "/machines": { items: [{ ...p.machine, ...listed }] }, [`/machines/${MCH}/position`]: p };
    await shown(h(Machines, { query: "", go: () => {} }));
    expect(box.querySelector('[aria-label="Machines"] .machine-state')!.textContent!.replace(/^\S /, "")).toBe(word);
  });
  test("an old filter address still filters, and reads only the matching machines", async () => {
    serve(position({}, { openDrift: drift }));
    (served["/machines"] as { items: object[] }).items.push({ ...machine, id: "mch_c", name: "birch" });
    await shown(h(Machines, { query: "state=drifted", go: () => {} }));
    expect([...box.querySelectorAll('[aria-label="Machines"] tbody tr')]).toHaveLength(1);
    expect(chips()).toEqual(["All 1", "1 changed on the machine"]);
  });
  test("the cases hold every state the counts can name", () => {
    expect([...new Set(CASES.map(([, p]) => badgeOf(p === null ? undefined : { position: p, recovery: false }).key))].sort()).toEqual(KINDS.map((k) => k.key).sort());
  });
});
