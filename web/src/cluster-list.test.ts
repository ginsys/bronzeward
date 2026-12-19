// The Clusters list as drawn (docs/design/console-pages.md §5.1, §5.25, §7 and §2.1, ginsys/bronzeward#1408): the state of each
// cluster, its machine count, its next step and its endpoint, the root address, the navigation order and the reads it costs.
// The page is reached through `view`, so a test that fails on the old list fails on its content and never on an import.

// @vitest-environment happy-dom
import { act, createElement as h, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { ReadsProvider, type Reads } from "./list.tsx";
import { view } from "./resources.tsx";
import { GROUPS, PAGES } from "./router.ts";
import { current, type Role, ShellContext } from "./shell.tsx";
import { NOT_FOUND_NOTE } from "./words.ts";

const ORCHARD = "cl_aaaa";
const MEADOW = "cl_bbbb";
const LAB = "cl_cccc";

const clusterBody = (id: string, name: string) => ({ id, name, endpoint: `https://${name}.example.test:6443`, contract: "v1.14", talosClusterId: `tcid-${name}` });
let n = 0;
const machine = (cluster: string, name: string, over: Record<string, unknown> = {}) => ({
  id: `mch_${name}`, cluster, name, role: "worker", hardware: { talosNodeId: `node-${name}`, smbiosUuid: null }, platform: "metal",
  talosEndpoint: `192.0.2.${++n + 10}:50000`, desired: "rel_one", applied: { release: "rel_one", source: "adoption", importBase: "ibr_one" },
  pendingConvergence: false, formOnly: false, observed: null, frozen: false, scopeState: "normal", openDrift: null, ...over,
});
const position = (m: ReturnType<typeof machine>, over: Record<string, unknown> = {}) => ({
  machine: m, ingestion: null, draft: null, plan: null, operation: null, rolloutHeldBy: null, hostnameHeldBy: null, step: "no-step", ...over,
});
const waits = { id: "pln_one", state: "proposed", operation: "apply-config", approvalCurrent: null };
const release = (id: string, cluster: string) => ({ id, cluster, draft: "drf_one", publishedAt: "2026-11-28T11:00:00Z", sources: [{ kind: "fragment" }] });

let served: Record<string, unknown>;
let asked: string[];
const ok = (data: unknown) => ({ kind: "ok", data });
const serve = (machines: ReturnType<typeof machine>[], positions: Record<string, unknown>, clusters = [clusterBody(ORCHARD, "orchard"), clusterBody(MEADOW, "meadow"), clusterBody(LAB, "lab")]) => {
  served = {
    "/clusters": { items: clusters },
    "/machines": { items: machines },
    "/drafts": { items: [] },
    "/releases": { items: [release("rel_one", MEADOW)] },
  };
  for (const m of machines) served[`/machines/${m.id}/position`] = positions[m.id] ?? position(m);
};
const reads: Reads = {
  client: {
    read: <T,>(path: string) => {
      asked.push(path);
      const data = served[path.split("?")[0]!];
      return Promise.resolve((data === undefined ? { kind: "refused", status: 404, problem: null } : ok(data)) as never) as Promise<T> as never;
    },
  },
  settle: (res, set, live) => ((res as { kind: string }).kind !== "discarded" && live() && set(res), false), undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => "failed",
};

let box: HTMLElement;
let root: Root;
beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  asked = [];
  n = 0;
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
});
afterEach(() => {
  act(() => root.unmount());
  box.remove();
});
const mount = async (e: ReactNode, roles: Role[] = ["author", "publisher", "warden"]) => {
  await act(async () => void root.render(h(ReadsProvider, { value: reads }, h(ShellContext, { value: { roles, offline: false } as never }, e))));
  for (let i = 0; i < 6; i++) await act(async () => await Promise.resolve());
};
const text = (e: Element | null | undefined) => e?.textContent?.replace(/\s+/g, " ").trim() ?? "";
const rows = () => [...box.querySelectorAll("tbody tr")].map((tr) => ({ name: text(tr.querySelector("th")), cells: [...tr.querySelectorAll("td")].map(text) }));
const row = (name: string) => rows().find((r) => r.name === name)!;
const go = () => {};
const open = (path = "/clusters") => mount(view(path, "", go) as ReactNode);

// Two machines of orchard, one of which waits for a plan's approval; one up to date machine of meadow, whose release holds a fragment.
const world = () => {
  const ash = machine(ORCHARD, "ash");
  const birch = machine(ORCHARD, "birch");
  const cedar = machine(MEADOW, "cedar");
  serve([ash, birch, cedar], { [ash.id]: position(ash, { plan: waits }) });
  return { ash, birch, cedar };
};

describe("the list's columns and what each cluster says", () => {
  test("two clusters in different states: name, state, count, next step and endpoint, with no Talos cluster ID and no contract", async () => {
    world();
    await open();
    expect([...box.querySelectorAll("thead th")].map(text)).toEqual(["Cluster", "State", "Machines", "Next step", "Kubernetes endpoint"]);
    expect(row("orchard").cells).toEqual(["! 1 waits for approval".replace("!", "●"), "2", "A plan for ash waits for approval by a warden.", "https://orchard.example.test:6443"]);
    expect(row("meadow").cells).toEqual(["✓ Up to date", "1", "Nothing to do", "https://meadow.example.test:6443"]);
    // The control: the cluster is on the page, so the absence below is not an empty render.
    expect(text(box)).toContain("orchard");
    expect(text(box)).not.toContain("tcid-orchard");
    expect(text(box)).not.toContain("v1.14");
  });
  test("the state is the worst of the machines: a change made on a machine outranks one that waits for approval", async () => {
    const ash = machine(ORCHARD, "ash");
    const birch = machine(ORCHARD, "birch", { openDrift: { id: "drf_x" } });
    serve([ash, birch], { [ash.id]: position(ash, { plan: waits }) });
    await open();
    expect(row("orchard").cells[0]).toBe("! 1 changed on the machine");
    expect(row("orchard").cells[0]).not.toContain("waits for approval");
  });
  test("a cluster with no machine says so and names how to bring one in", async () => {
    world();
    await open();
    expect(row("lab").cells).toEqual(["– No machine recorded", "0", "Connect with a talosconfig, or add one.", "https://lab.example.test:6443"]);
  });
  test("an unread machine beside one that waits: the badge and the step both say a machine was not read, as on the cluster page", async () => {
    const { birch } = world();
    delete served[`/machines/${birch.id}/position`];
    await open();
    expect(row("orchard").cells[0]).toBe("– 1 not read");
    expect(row("orchard").cells[2]).toBe("The state of 1 machine was not read, so no step is named for the cluster.");
  });
  test("a machine whose position was not read leaves that cluster's state unread and every other row as it was", async () => {
    const { ash } = world();
    delete served[`/machines/${ash.id}/position`];
    await open();
    expect(row("orchard").cells[0]).toBe("– 1 not read");
    expect(row("meadow").cells[0]).toBe("✓ Up to date");
  });
});

// A first read of the drafts or of the releases that failed (ginsys/bronzeward#1352): each row keeps its name, state, count and
// endpoint and names no step; a failed machines read still holds the whole table, because the count needs it.
describe("a first read of the drafts or releases that failed", () => {
  test.each([["/releases", "releases"], ["/drafts", "drafts"]])("%s: every row is drawn from the machines, and its step says which read failed", async (path, what) => {
    world();
    delete served[path];
    await open();
    const step = `The ${what} of this cluster could not be read, so no step is named for the cluster.`;
    expect(row("orchard").cells).toEqual(["● 1 waits for approval", "2", step, "https://orchard.example.test:6443"]);
    expect(row("meadow").cells).toEqual(["✓ Up to date", "1", step, "https://meadow.example.test:6443"]);
    // A cluster with no machine says the same as the cluster page does, not the step the page would name for it.
    expect(row("lab").cells[2]).toBe(step);
    expect(text(box)).toContain("failed");
  });
  test("a failed machines read still holds the table", async () => {
    world();
    delete served["/machines"];
    await open();
    expect(rows()).toEqual([]);
    expect(text(box)).toContain("failed");
  });
});

describe("the reads", () => {
  test("one request for each list and one position for each machine of every cluster", async () => {
    const { ash, birch, cedar } = world();
    await open();
    // Each machine's own path once: a machine read twice and another not at all would still make three.
    expect(asked.filter((p) => p.endsWith("/position")).sort()).toEqual([ash, birch, cedar].map((m) => `/machines/${m.id}/position`).sort());
    for (const list of ["/clusters", "/machines", "/drafts", "/releases", "/cluster-deletions"]) expect(asked.filter((p) => p === list), list).toHaveLength(1);
    expect(asked).toHaveLength(8);
  });
});

describe("an empty list", () => {
  test("says there is no cluster yet and offers Connect a cluster", async () => {
    serve([], {}, []);
    await open();
    expect(text(box.querySelector('[data-testid="status"]'))).toBe("No cluster yet. Connect a cluster with its talosconfig.");
    expect([...box.querySelectorAll("button, a.button")].map(text)).toContain("Connect a cluster");
    expect(asked.filter((p) => p.endsWith("/position"))).toHaveLength(0);
  });
});

describe("where a person starts", () => {
  test("the root address shows the cluster list", async () => {
    world();
    await open("/");
    expect(text(box.querySelector("h2"))).toBe("Clusters");
    expect([...box.querySelectorAll("thead th")].map(text)).toContain("Next step");
    expect(asked).not.toContain("/machines/mch_ash");
  });
  test("the navigation marks Clusters as the current page at the root", () => {
    expect(current("/")).toBe("/clusters");
    expect(current("/machines")).toBe("/machines");
  });
  test("the groups are Work, Configuration and Records, and Clusters is the first page of the first", () => {
    expect(GROUPS.map(([label]) => label)).toEqual(["Work", "Configuration", "Records"]);
    const shown = GROUPS.map(([, tos]) => PAGES.filter(([to]) => (tos as readonly string[]).includes(to)).map(([, title]) => title));
    expect(shown[0]![0]).toBe("Clusters");
    expect(shown).toEqual([["Clusters", "Machines", "Drafts and releases", "Plans", "Approve plans"], ["Fragments and profiles"], ["Operations", "Dependencies", "Audit", "Deleted clusters", "Grants", "Recovery"]]);
  });
  test("the not-found page says to start from Clusters", () => {
    expect(NOT_FOUND_NOTE).toBe("Start from Clusters.");
  });
});
