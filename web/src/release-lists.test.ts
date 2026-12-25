// The draft and release lists and the release page (docs/design/console-pages.md §5.7 and §5.11, ginsys/bronzeward#1352):
// each says where its object stands and what a person can do next, from the machines' positions.

// @vitest-environment happy-dom
import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { WritesProvider } from "./forms.tsx";
import { ReadsProvider, type Reads } from "./list.tsx";
import { view } from "./resources.tsx";
import { type Role, ShellContext } from "./shell.tsx";
import { when } from "./states.tsx";
import { Writes } from "./write.ts";

const ID = /\b(cl|mch|drf|rel|pln|op|ing|ibr|asg|asr|frg|frv|idn)_[a-z0-9]+/;
const CL = "cl_aaaa";
const at = "2026-11-28T11:00:00Z";
const names = ["ash", "birch", "cedar"];

const machine = (n: number, over: object = {}) => ({
  id: `mch_${n}x`, cluster: CL, name: names[n]!, role: "worker", hardware: { talosNodeId: `node${n}`, smbiosUuid: null }, platform: "metal",
  talosEndpoint: `192.0.2.${11 + n}:50000`, desired: "rel_two", applied: { release: "rel_two", source: "operation", importBase: null },
  pendingConvergence: false, formOnly: false, observed: null, frozen: false, scopeState: "normal", openDrift: null, ...over,
});
const position = (n: number, over: object = {}, m: object = {}) => ({ machine: machine(n, m), ingestion: null, draft: null, plan: null, operation: null, rolloutHeldBy: null, hostnameHeldBy: null, step: "no-step", ...over });
const behind = { applied: { release: "rel_one", source: "adoption", importBase: "ibr_one" }, pendingConvergence: true };
const notApplied = (n: number) => position(n, { step: "needs-plan" }, behind);
const waits = (n: number) => position(n, { step: "awaiting-approval", plan: { id: `pln_${n}`, state: "proposed", operation: "apply-config", release: "rel_two", approvalCurrent: null, createdAt: at, expiresAt: at } }, behind);
const unadopted = (n: number) => position(n, { step: "needs-plan" }, { applied: null, pendingConvergence: true });
const draft = (id: string, title: string, state: string, entries: unknown[]) => ({ id, cluster: CL, title, state, revision: 7, entries });
const fragment = { kind: "fragment", name: "ntp", layer: "role", revision: "frv_a", head: null, base: null };
const imported = { kind: "import-base", machine: "mch_0x", revision: "ibr_one" };
const release = (id: string, draftId: string) => ({
  id, cluster: CL, draft: draftId, draftRevision: 7, operation: "op_pub", publishedBy: { principal: "idn_x", role: "publisher" }, publishedAt: at,
  renderer: { contract: "v1.14", machineryVersion: "v1.14.7", machineryChecksum: "h1:x", kubernetesVersion: "v1.34.2" },
  sources: [{ kind: "fragment", scope: "cluster", head: "frg_ntp", revision: "frv_a", number: 2, headRevision: 2, previous: null, adoptionRevision: null }],
  machines: names.map((n, i) => ({ machine: `mch_${i}x`, mode: "auto", review: "shown", publicationObservation: "obs_1", hostname: { source: "machine-name", name: `${n}-node` } })),
});

let served: Record<string, unknown>;
let box: HTMLElement;
let root: Root;
const reads: Reads = {
  client: {
    read: <T,>(path: string) => {
      const data = served[path.split("?")[0]!];
      return Promise.resolve((data === undefined ? { kind: "refused", status: 404, problem: null } : { kind: "ok", data }) as never) as Promise<T> as never;
    },
  },
  // As the shell settles (shell.tsx): a discarded answer is never handed on.
  settle: (res, set, live) => ((res as { kind: string }).kind !== "discarded" && live() && set(res), false), undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => "failed",
};
const positions = (...by: object[]) => by.forEach((p, i) => (served[`/machines/mch_${i}x/position`] = p));
beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  served = {
    [`/clusters/${CL}`]: { id: CL, name: "orchard" },
    "/clusters": { items: [{ id: CL, name: "orchard" }] },
    "/drafts": { items: [draft("drf_one", "Onboard orchard", "published", [imported]), draft("drf_two", "Add time servers", "published", [fragment]), draft("drf_new", "Office labels", "open", [fragment]), draft("drf_old", "Another pool", "discarded", [fragment])] },
    "/releases": { items: [release("rel_one", "drf_one"), release("rel_two", "drf_two")] },
    "/releases/rel_one": release("rel_one", "drf_one"),
    "/releases/rel_two": release("rel_two", "drf_two"),
    "/drafts/drf_one": draft("drf_one", "Onboard orchard", "published", [imported]),
    "/drafts/drf_two": draft("drf_two", "Add time servers", "published", [fragment]),
  };
  names.forEach((_, i) => (served[`/machines/mch_${i}x`] = machine(i)));
  positions(position(0), position(1), position(2));
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});
const settle = () => act(async () => void (await new Promise((r) => setTimeout(r, 40))));
const mount = async (path: string, roles: Role[] = ["viewer", "author", "publisher", "warden"]) => {
  await act(async () => void root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles, offline: false } as never }, h(ReadsProvider, { value: { ...reads, client: { ...reads.client } } }, view(path, "", () => {}))))));
  for (let i = 0; i < 3; i++) await settle();
};
const table = (label: string) => box.querySelector(`[aria-label="${label}"] table`);
const rows = (label: string) => [...(table(label)?.querySelectorAll("tbody tr") ?? [])].map((r) => [...r.children].map((c) => c.textContent!.replace(/^[✓●↻!–] /, "")));
const heads = (label: string) => [...(table(label)?.querySelectorAll("thead th") ?? [])].map((c) => c.textContent);
const chip = (text: string) => [...box.querySelectorAll("button.chip")].find((b) => b.textContent === text) as HTMLButtonElement | undefined;
const press = async (text: string) => act(async () => void chip(text)!.click());
const links = () => [...box.querySelectorAll("a")].map((a) => [a.textContent, a.getAttribute("href")]);
const bar = () => box.querySelector('[data-testid="next-step-bar"] p')?.textContent;
const barLink = () => box.querySelector('[data-testid="next-step-bar"] a');

describe("the draft list", () => {
  test("open drafts are shown first, each with its state, what it holds and its next step, and no revision", async () => {
    await mount("/changes");
    expect(heads("Drafts")).toEqual(["Draft", "Cluster", "State", "Holds", "Next step"]);
    expect(chip("Open (1)")?.getAttribute("aria-pressed")).toBe("true");
    expect(rows("Drafts")).toEqual([["Office labels", "orchard", "Open, not published", "1 change", "Publish it"]]);
    // One link per row leads to the draft, its name: the next step is words.
    expect(links().filter(([, href]) => href === "/drafts/drf_new")).toHaveLength(1);
  });
  test("a published draft says which release it became; a discarded one that nothing is left", async () => {
    await mount("/changes");
    await press("Published (2)");
    expect(rows("Drafts").map((r) => [r[0], r[2], r[4]])).toEqual([
      ["Onboard orchard", "Published", `Became Onboard orchard, published ${when(at)}`],
      ["Add time servers", "Published", `Became Add time servers, published ${when(at)}`],
    ]);
    await press("Discarded (1)");
    expect(rows("Drafts").map((r) => [r[0], r[2], r[4]])).toEqual([["Another pool", "Discarded", "Nothing"]]);
  });
  test("with no open draft the list says so, and a draft with imports or no entry names its own step", async () => {
    served["/drafts"] = { items: [draft("drf_two", "Add time servers", "published", [fragment])] };
    await mount("/changes");
    expect(box.textContent).toContain("No open draft.");
  });
  test("a draft that holds imports is adopted, an empty one takes an entry first", async () => {
    served["/drafts"] = { items: [draft("drf_one", "Onboard orchard", "open", [imported]), draft("drf_new", "Office labels", "open", [])] };
    served["/machines"] = { items: [{ id: imported.machine, applied: null }] };
    await mount("/changes");
    expect(rows("Drafts").map((r) => r[4])).toEqual(["Review and adopt", "Add an entry"]);
  });
});

describe("the draft list's filters", () => {
  test("the chosen state keeps its chip when the cluster chosen has no such draft", async () => {
    served["/drafts"] = { items: [draft("drf_new", "Office labels", "open", [fragment]), { ...draft("drf_odd", "Odd one", "held", [fragment]), cluster: "cl_b" }] };
    await mount("/changes");
    await press("State not shown (1)");
    const cluster = box.querySelector("select") as HTMLSelectElement;
    await act(async () => {
      cluster.value = CL;
      cluster.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(chip("State not shown (0)")?.getAttribute("aria-pressed")).toBe("true");
  });
});

describe("the release list", () => {
  test("a plan read that is discarded does not leave the list reading", async () => {
    positions(position(0), position(1), position(2, { step: "operation-in-flight", operation: { id: "op_a", kind: "apply-config", state: "sending", plan: "pln_x", createdAt: at } }));
    served["/plans/pln_x"] = undefined;
    const read = reads.client.read;
    reads.client.read = ((path: string) => (path === "/plans/pln_x" ? Promise.resolve({ kind: "discarded" }) : read(path))) as typeof read;
    await mount("/changes");
    reads.client.read = read;
    expect(rows("Releases").map((r) => r[4])).toEqual(["Not read", "Not read"]);
  });

  test("each release says where its machines stand, and offers Apply only where one is not applied", async () => {
    positions(position(0), position(1), waits(2));
    await mount("/changes");
    expect(heads("Releases")).toEqual(["Release", "Cluster", "Published by", "Machines", "State on machines", "Apply"]);
    const state = rows("Releases").map((r) => [r[0]!.split(",")[0], r[4], r[5]]);
    expect(state).toEqual([["Onboard orchard", "Replaced", "—"], ["Add time servers", "1 waits for approval, 2 applied", "—"]]);
  });
  test("a machine not applied yet has Apply in the release's row", async () => {
    positions(position(0), notApplied(1), notApplied(2));
    await mount("/changes");
    expect(rows("Releases")[1]!.slice(4)).toEqual(["1 applied, 2 not applied yet", "Apply"]);
    expect(links()).toContainEqual(["Apply", "/releases/rel_two/apply"]);
  });
});

describe("the release page", () => {
  test("a plan that waits: the state, the next step, and the machines that wait by name; the applied ones grouped", async () => {
    positions(position(0), position(1), waits(2));
    await mount("/releases/rel_two");
    expect(box.querySelector('[data-testid="release-state"]')?.textContent).toContain("1 waits for approval, 2 applied");
    expect(bar()).toBe("1 plan waits for approval by a warden.");
    expect(barLink()?.getAttribute("href")).toBe("/plans/pln_2");
    expect(rows("Machines to act on")).toEqual([["cedar", "waits for approval", "Read it"]]);
    expect(box.querySelector('a[aria-label="Read it: rendered configuration of cedar"]')?.getAttribute("href")).toBe("/releases/rel_two/machines/mch_2x");
    const held = box.querySelector("details:has([aria-label='Machines with nothing to do'])") as HTMLDetailsElement;
    expect(held.open).toBe(false);
    expect(held.querySelector("summary")?.textContent).toBe("2 machines with nothing to do");
    expect(rows("Machines with nothing to do")).toEqual([["ash", "applied", "ash-node", "Read it"], ["birch", "applied", "birch-node", "Read it"]]);
    expect(box.textContent).not.toContain("Publication observation");
    expect([...box.querySelectorAll("dt")].map((d) => d.textContent)).toEqual(["Cluster", "Published", "Draft", "Versions"]);
    expect(box.textContent).not.toMatch(ID);
  });
  test("a machine not applied: the bar carries the one Apply, and the header has no second one", async () => {
    positions(position(0), position(1), notApplied(2));
    await mount("/releases/rel_two");
    expect(bar()).toBe("Read what each machine would receive, then apply. Nothing reaches a machine until a plan is approved.");
    expect(links().filter(([t]) => t === "Apply to machines")).toEqual([["Apply to machines", "/releases/rel_two/apply"]]);
  });
  test("with nothing to apply the header keeps Apply, and the bar says nothing is left", async () => {
    await mount("/releases/rel_two");
    expect(bar()).toBe("Nothing is left to do here.");
    expect(links().filter(([t]) => t === "Apply to machines")).toEqual([["Apply to machines", "/releases/rel_two/apply"]]);
    expect(box.querySelector("a.outline, a.button.outline")?.textContent).toBe("Apply to machines");
  });
  test("a machine not adopted is adopted on the release's draft, where that draft imported it", async () => {
    served["/drafts/drf_two"] = draft("drf_two", "Add time servers", "published", [{ ...imported, machine: "mch_2x" }]);
    positions(position(0), position(1), unadopted(2));
    await mount("/releases/rel_two");
    expect(bar()).toBe("1 machine is not adopted yet.");
    expect(barLink()?.textContent).toBe("Review and adopt");
    // Adopt is on the draft's Publish step (ginsys/bronzeward#1542).
    expect(barLink()?.getAttribute("href")).toBe("/drafts/drf_two/publish");
  });
  // Desired can go back to an older release (an adoption), so no sentence says which was published later.
  test("a release no machine has selected says another one is, and claims nothing about which is later", async () => {
    await mount("/releases/rel_one");
    expect(box.querySelector('[data-testid="release-state"]')?.textContent).toContain("Replaced");
    expect(bar()).toBe("Another release is selected on every machine. Nothing is left to do here.");
  });
  test("a machine with no selected release and another release applied is not said to have nothing to apply", async () => {
    positions(position(0), position(1), position(2, {}, { desired: null, applied: { release: "rel_one", source: "operation", importBase: null } }));
    await mount("/releases/rel_two");
    expect(rows("Machines to act on")).toEqual([["cedar", "without a selected release", "Read it"]]);
    // The server makes no apply plan for a release the machine does not select, so no Apply is offered as the next step.
    expect(bar()).toBe("1 machine has no release selected, so nothing can be applied to it.");
    expect(barLink()).toBeNull();
  });
  test("the bar has no adoption link while the draft is read, so none is swapped for another", async () => {
    served["/drafts/drf_two"] = draft("drf_two", "Add time servers", "published", [{ ...imported, machine: "mch_2x" }]);
    positions(position(0), position(1), unadopted(2));
    const read = reads.client.read;
    let answer = () => {};
    reads.client.read = (async (path: string) => {
      if (path === "/drafts/drf_two") await new Promise<void>((r) => (answer = r));
      return read(path);
    }) as typeof read;
    await mount("/releases/rel_two");
    reads.client.read = read;
    expect(bar()).toBe("1 machine is not adopted yet.");
    expect(barLink()).toBeNull();
    await act(async () => answer());
    await settle();
    expect(barLink()?.textContent).toBe("Review and adopt");
  });
  test("an unadopted machine whose import the release's draft does not hold is adopted from its own page", async () => {
    served["/drafts/drf_two"] = draft("drf_two", "Add time servers", "published", [fragment]);
    positions(position(0), position(1), unadopted(2));
    await mount("/releases/rel_two");
    expect(bar()).toBe("1 machine is not adopted yet. A machine's own page makes its adopt plan.");
    expect(barLink()?.textContent).toBe("Open the machine");
    expect(barLink()?.getAttribute("href")).toBe("/machines/mch_2x");
  });
  test("the hostname of a machine is its name, or where it comes from", async () => {
    const r = release("rel_two", "drf_two");
    served["/releases/rel_two"] = { ...r, machines: [r.machines[0]!, { ...r.machines[1]!, hostname: { source: "configuration", nodeName: "birch" } }, { ...r.machines[2]!, hostname: { source: "none" } }] };
    await mount("/releases/rel_two");
    expect(rows("Machines with nothing to do").map((x) => x[2])).toEqual(["ash-node", "set in the configuration", "left to the node"]);
  });
  test("the Read it link is named by its visible words and the machine", async () => {
    await mount("/releases/rel_two");
    expect(box.querySelector('a[aria-label="Read it: rendered configuration of ash"]')?.textContent).toBe("Read it");
  });
  test("a machine that was not read gets no step named", async () => {
    delete served["/machines/mch_2x/position"];
    await mount("/releases/rel_two");
    expect(bar()).toBe("The state of 1 machine was not read, so no step is named.");
    expect(box.querySelector('[data-testid="release-state"]')?.textContent).toContain("Not read");
  });
});
