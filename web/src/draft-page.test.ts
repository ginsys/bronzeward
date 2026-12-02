// @vitest-environment happy-dom
// A published draft's page (docs/design/console-pages.md §5.9, ginsys/bronzeward#1352): its release found page by page, where each
// machine of it stands, the steps, the next step and "What it did", and Adopt kept only for a machine nothing is applied on.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { DraftItem } from "./drafts.tsx";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { PinNote } from "./publish.tsx";
import { ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const REL = "rel_a";
const imported = { kind: "import-base", machine: "mch_a", revision: "ibr_a" };
const draft = (state: string, entries: unknown[] = [imported]) => ({ id: DRF, title: "onboard office", state, revision: 3, cluster: "cl_a", entries });
const release = { id: REL, cluster: "cl_a", draft: DRF, publishedAt: "2026-12-01T10:12:00Z", machines: [{ machine: "mch_a" }, { machine: "mch_b" }], sources: [] };
const other = { ...release, id: "rel_x", draft: "drf_other", machines: [] };
const stand = (id: string, machine: Record<string, unknown> = {}, rest: Record<string, unknown> = {}) => ({
  machine: { id, desired: REL, openDrift: null, pendingConvergence: false, applied: { release: REL }, ...machine }, ingestion: null, draft: null, plan: null, operation: null, rolloutHeldBy: null, hostnameHeldBy: null, step: "no-step", ...rest,
});

let root: Root;
let box: HTMLElement;
let served: Record<string, unknown>;
let readPaths: string[] = [];
const reads = (): Reads => ({
  client: {
    read: async (path: string) => {
      readPaths.push(path);
      if (path in served) return { kind: "ok", data: served[path] };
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
const shown = async (state = "published") => {
  served[`/drafts/${DRF}`] = draft(state);
  await act(async () => void root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false }}, h(ReadsProvider, { value: reads() }, h(DraftItem, { id: DRF }))))));
  await act(async () => void (await new Promise((r) => setTimeout(r, 60))));
};
const text = (testid: string) => box.querySelector(`[data-testid="${testid}"]`)?.textContent;
const steps = () => [...box.querySelectorAll('[data-testid="draft-steps"] li')].map((l) => `${l.textContent!.replace(/^\S+ /, "")}:${l.getAttribute("aria-current") === "step" ? "current" : l.getAttribute("data-done") === "true" ? "done" : "other"}`);
const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label);

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  readPaths = [];
  served = {
    "/releases": { items: [other], next: "c1" },
    "/releases?cursor=c1": { items: [release], next: "c2" },
    "/releases?cursor=c2": { items: [], next: undefined },
    "/machines/mch_a/position": stand("mch_a"),
    "/machines/mch_b/position": stand("mch_b"),
  };
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

describe("the release of a published draft", () => {
  test("is searched page by page and the search stops at the page that holds it", async () => {
    await shown();
    expect(readPaths.filter((p) => p.startsWith("/releases"))).toEqual(["/releases", "/releases?cursor=c1"]);
    expect(box.querySelector('[data-testid="release-line"] a')!.getAttribute("href")).toBe(`/releases/${REL}`);
    expect(text("release-line")).toMatch(/^Release: onboard office, published /);
  });
  test("an open draft reads no release, no position and no plan", async () => {
    await shown("open");
    expect(readPaths.filter((p) => p.startsWith("/releases") || p.includes("/position") || p.startsWith("/plans"))).toEqual([]);
  });
  test("is not found when every page was read and none names the draft; the bar says so and the steps claim nothing", async () => {
    served["/releases?cursor=c1"] = { items: [other], next: undefined };
    await shown();
    expect(box.querySelector("[data-testid=next-step-bar]")!.textContent).toContain("Published. No release of this draft was found.");
    expect(steps()).toEqual(["Change:done", "Publish:done", "Approve (not read):other", "Applied (not read):other"]);
    expect(box.querySelector('[data-testid="release-line"]')).toBeNull();
  });
  test("is not read when a page fails: the bar says that, and the draft keeps its badge", async () => {
    delete served["/releases"];
    await shown();
    expect(box.querySelector("[data-testid=next-step-bar]")!.textContent).toContain("Published. The release was not read.");
    expect(text("draft-state")).toMatch(/Published/);
  });
});

describe("where the machines stand", () => {
  test("one waiting for approval leaves Approve current, and the bar names the plan to read", async () => {
    served["/machines/mch_b/position"] = stand("mch_b", { applied: null, pendingConvergence: true }, { plan: { id: "pln_b", state: "proposed", operation: "adopt", release: REL, approvalCurrent: null, createdAt: "x", expiresAt: "y" } });
    await shown();
    expect(steps()).toEqual(["Change:done", "Publish:done", "Approve:current", "Applied:other"]);
    expect(box.querySelector("[data-testid=next-step-bar]")!.textContent).toMatch(/1 plan waits for approval by a warden\./);
    expect(box.querySelector("[data-testid=next-step-bar] a")!.getAttribute("href")).toBe("/plans/pln_b");
    expect(text("what-it-did")).toBe("2 machines: 1 waits for approval, 1 applied.");
    expect(box.querySelector('section[aria-label="What it did"] details')!.hasAttribute("open")).toBe(false);
  });
  test("a running operation reads the plan it names, and a plan for this release makes it running", async () => {
    served["/machines/mch_b/position"] = stand("mch_b", {}, { operation: { id: "op_b", kind: "apply-config", state: "running", plan: "pln_op", createdAt: "x" } });
    served["/plans/pln_op"] = { id: "pln_op", release: REL, state: "committed" };
    await shown();
    expect(readPaths).toContain("/plans/pln_op");
    expect(steps()).toEqual(["Change:done", "Publish:done", "Approve:done", "Applied:current"]);
    expect(text("what-it-did")).toBe("2 machines: 1 applying, 1 applied.");
  });
  test("a plan that cannot be read leaves the machine not read, and the steps say so", async () => {
    served["/machines/mch_b/position"] = stand("mch_b", {}, { operation: { id: "op_b", kind: "apply-config", state: "running", plan: "pln_op", createdAt: "x" } });
    await shown();
    expect(steps()).toEqual(["Change:done", "Publish:done", "Approve (not read):other", "Applied (not read):other"]);
  });
  test("every machine applied finishes the draft: all four steps done, and the bar says nothing is left to do", async () => {
    await shown();
    expect(steps()).toEqual(["Change:done", "Publish:done", "Approve:done", "Applied:done"]);
    expect(box.querySelector("[data-testid=next-step-bar]")!.getAttribute("data-done")).toBe("true");
    expect(box.querySelector("[data-testid=next-step-bar]")!.textContent).toContain("Nothing is left to do here.");
    expect(text("what-it-did")).toBe("2 machines: 2 applied.");
  });
});

describe("a publication refused for a profile's pin", () => {
  const pin = { profile: "edge", revision: "frv_old" };
  const mountPin = async () => {
    await act(async () => void root.render(h(ReadsProvider, { value: reads() }, h(PinNote, { pin }))));
    await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
    return box.textContent;
  };
  test("names the profile and the fragment by name, says another revision, and shows no revision", async () => {
    served["/fragment-revisions/frv_old"] = { id: "frv_old", name: "ntp", layer: "role" };
    expect(await mountPin()).toBe(" Profile edge pins another revision of the fragment ntp than the draft leaves.");
  });
  test("a fragment whose name cannot be read or is not safe text is not named", async () => {
    expect(await mountPin()).toBe(" Profile edge pins another revision of a fragment whose name could not be read.");
    served["/fragment-revisions/frv_old"] = { id: "frv_old", name: "a‮b" };
    await act(async () => root.unmount());
    root = createRoot(box);
    expect(await mountPin()).toBe(" Profile edge pins another revision of a fragment whose name could not be read.");
  });
});

describe("Adopt on a published draft", () => {
  test("a machine of its imports with nothing applied keeps Adopt, with the reason; one applied does not", async () => {
    served["/machines/mch_a/position"] = stand("mch_a", { applied: null, pendingConvergence: true });
    await shown();
    expect(text("unadopted-reason")).toBe("These machines are not adopted yet: nothing is recorded as applied on them.");
    expect(button("Adopt these machines")).toBeDefined();
    expect(button("Adopt these machines")!.className).toBe("outline");
  });
  test("with every machine applied there is no Adopt and no reason", async () => {
    await shown();
    expect(text("unadopted-reason")).toBeUndefined();
    expect(button("Adopt these machines")).toBeUndefined();
  });
});
