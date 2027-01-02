// @vitest-environment happy-dom
// Each machine shows the Talos version it ran when last read (API revision 74, ginsys/bronzeward#1212): on the
// Machines page, on its own page and, counted by minor version, on its cluster's page. A server of an earlier
// revision leaves the member out, and then no page says anything about it.

import { act, createElement as h, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { ClusterItem } from "./cluster-page.tsx";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { at, MachineItem } from "./machine.tsx";
import { Machines } from "./machines.tsx";
import { ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const CL = "cl_a";
const READ = "2026-01-02T03:04:05Z";
const cluster = { id: CL, name: "office", endpoint: "https://192.0.2.1:6443", contract: "v1.14", talosClusterId: "tcid-office" };
const machine = (n: number, runningTalos?: { version: string; at: string } | null) => ({
  id: `mch_${n}`, cluster: CL, name: `node-${n}`, role: "worker", hardware: { smbiosUuid: null, talosNodeId: `node-${n}`, serial: null }, platform: "metal",
  talosEndpoint: `192.0.2.${10 + n}:50000`, desired: null, applied: null, pendingConvergence: false, formOnly: false, observed: null, frozen: false,
  scopeState: "normal", openDrift: null, ...(runningTalos !== undefined && { runningTalos }),
});
const ran = (version: string) => ({ version, at: READ });

let root: Root;
let box: HTMLElement;
let served: Record<string, unknown>;
const reads = {
  client: { read: async (path: string) => {
    const data = served[path.split("?")[0]!];
    return data === undefined ? { kind: "refused", status: 404, problem: null } : { kind: "ok", data };
  } },
  settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => {
    if (live()) set(res);
    return false;
  },
  undropped: () => () => true,
  view: "v", again: 0, regained: 0, go: () => {}, failure: () => "FAILED",
} as unknown as Reads;
const shown = async (page: ReactNode) => {
  await act(async () => void root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["viewer"], offline: false } as never }, h(ReadsProvider, { value: reads }, page)))));
  await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
};
const serve = (machines: ReturnType<typeof machine>[]) => {
  served = {
    [`/clusters/${CL}`]: cluster, "/clusters": { items: [cluster] }, "/drafts": { items: [] }, "/releases": { items: [] },
    "/machines": { items: machines }, ...Object.fromEntries(machines.map((m) => [`/machines/${m.id}`, m])),
    [`/machines/${machines[0]?.id}/observations`]: { items: [] }, [`/machines/${machines[0]?.id}/timeline`]: { items: [] },
  };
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

const text = (e: Element) => e.textContent!;

test("the Machines page has a Talos column: the version with its age, not read, or a dash from an older server", async () => {
  serve([machine(1, { version: "v1.15.0", at: new Date(Date.now() - 3 * 3_600_000).toISOString() }), machine(2, null), machine(3)]);
  await shown(h(Machines, { query: "", go: () => {} }));
  const table = box.querySelector('[aria-label="Machines"] table')!;
  const column = [...table.querySelectorAll("thead th")].map(text).indexOf("Talos");
  expect(column).toBe(2);
  expect([...table.querySelectorAll("tbody tr")].map((r) => r.children[column]!.textContent)).toEqual(["v1.15.0, 3 h ago", "not read", "-"]);
});

describe("the machine page", () => {
  const page = async (m: ReturnType<typeof machine>) => {
    serve([m]);
    await shown(h(MachineItem, { id: m.id }));
    return box.querySelector('[aria-label="Machine status"]')!;
  };
  test("says the version the machine ran and when it was read", async () => {
    expect(text(await page(machine(1, ran("v1.15.0"))))).toContain(`Runs Talos v1.15.0, read at ${at(READ)}.`);
  });
  test("says when no read of it is recorded", async () => {
    expect(text(await page(machine(1, null)))).toContain("No read of its Talos version recorded.");
  });
  test("says nothing where the server does not serve it", async () => {
    expect(text(await page(machine(1)))).not.toMatch(/Runs Talos|Talos version/);
  });
});

describe("the cluster page", () => {
  const W = "Configuration written for Talos v1.14.";
  test.each([
    ["one version", [machine(1, ran("v1.14.5")), machine(2, ran("v1.14.2"))], `${W} Machines run v1.14 (2).`, "Machines run v1.14 (2)."],
    ["three versions, newest first by number", [machine(1, ran("v1.9.6")), machine(2, ran("v1.14.5")), machine(3, ran("v1.15.0-rc.1"))], `${W} Machines run v1.15 (1), v1.14 (1) and v1.9 (1).`, "Machines run v1.15 (1), v1.14 (1) and v1.9 (1)."],
    ["a minor written with a zero", [machine(1, ran("v1.09.1")), machine(2, ran("v1.9.2"))], `${W} Machines run v1.9 (2).`, "Machines run v1.9 (2)."],
    ["some not read", [machine(1, ran("v1.14.5")),machine(2, null)], `${W} Machines run v1.14 (1). Not read: 1.`, "Machines run v1.14 (1)."],
    ["none read", [machine(1, null)], `${W} No Talos version read from its machines yet.`, undefined],
    ["no machines", [], W, undefined],
    ["a server that does not serve it", [machine(1), machine(2)], W, undefined],
  ])("%s", async (_, machines, line, link) => {
    serve(machines);
    await shown(h(ClusterItem, { id: CL }));
    const panel = box.querySelector('[aria-label="Machines"]')!;
    const said = panel.querySelector('[data-testid="talos-line"]')!;
    expect(text(said)).toBe(line);
    const a = said.querySelector("a");
    expect(a === null ? undefined : [text(a), a.getAttribute("href")]).toEqual(link === undefined ? undefined : [link, `/machines?cluster=${CL}`]);
    // The sentence stands once: the row about the cluster is a name and a value.
    expect(text(box).split(W)).toHaveLength(2);
    const about = box.querySelector('[aria-label="About this cluster"]')!;
    expect([...about.querySelectorAll("dt")].map(text)).toContain("Configuration written for");
    expect([...about.querySelectorAll("dd")].map(text)).toContain("Talos v1.14");
  });
});
