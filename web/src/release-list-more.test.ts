// @vitest-environment happy-dom
// ginsys/bronzeward#1352: "Show more" on the release list reads the positions of the new releases only. The releases
// already shown keep their state, and their machines' positions are not read again.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { type Reads, ReadsProvider } from "./list.tsx";
import { ReleaseList } from "./release-page.tsx";
import { ShellContext } from "./shell.tsx";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const T0 = "2026-11-22T08:00:00Z";
const machine = (id: string) => ({ id, cluster: "cls_c", name: id, role: "worker", platform: "metal", desired: null, applied: null, pendingConvergence: false, formOnly: false, frozen: false, openDrift: null });
const position = (id: string) => ({ machine: machine(id), ingestion: null, draft: null, plan: null, operation: null, rolloutHeldBy: null, hostnameHeldBy: null, step: "no-step" });
const release = (id: string, m: string) => ({ id, cluster: "cls_c", draft: null, publishedAt: T0, publishedBy: "prn_x", sources: [], machines: [{ machine: m }] });

describe("Show more on the release list", () => {
  let box: HTMLDivElement;
  let root: Root;
  beforeEach(() => {
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    box.remove();
  });

  test("reads only the new releases' machines, and the shown rows never go back to reading", async () => {
    const served: Record<string, unknown> = {
      "/releases": { items: [release("rel_1", "mch_1"), release("rel_2", "mch_2")], next: "c1" },
      "/releases?cursor=c1": { items: [release("rel_3", "mch_3")] },
      "/machines/mch_1/position": position("mch_1"), "/machines/mch_2/position": position("mch_2"), "/machines/mch_3/position": position("mch_3"),
    };
    let hold: (() => void) | undefined;
    const reading: string[] = [];
    const reads = {
      client: {
        read: vi.fn(async (path: string) => {
          reading.push(path);
          if (path === "/machines/mch_3/position") await new Promise<void>((r) => (hold = r));
          return path in served ? { kind: "ok", data: structuredClone(served[path]), etag: '"1"' } : { kind: "refused", status: 404, problem: null };
        }),
      },
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true),
      undropped: () => () => true,
      view: "", again: 0, regained: 0, go: () => {}, failure: () => null,
    } as unknown as Reads;
    const settled = () => act(async () => void (await new Promise((r) => setTimeout(r, 40))));
    await act(async () => root.render(h(ShellContext, { value: { roles: ["viewer"], offline: false } }, h(ReadsProvider, { value: reads }, h(ReleaseList)))));
    await settled();
    const states = () => [...box.querySelectorAll("tbody tr")].map((tr) => tr.querySelectorAll("td")[3]?.textContent);
    expect(states()).toHaveLength(2);
    expect(states().every((s) => s !== "reading")).toBe(true);
    const shown = states();
    reading.length = 0;
    await act(async () => void [...box.querySelectorAll("button")].find((b) => b.textContent === "Show more")!.click());
    await settled();
    // The third release is still being read; the first two keep what they said, and nothing of theirs was read again.
    expect(states()).toHaveLength(3);
    expect(states().slice(0, 2)).toEqual(shown);
    expect(reading.filter((p) => p.startsWith("/machines/"))).toEqual(["/machines/mch_3/position"]);
    await act(async () => hold!());
    await settled();
    expect(states()[2]).not.toBe("reading");
  });

  // A machine that never answers: the release of it stays at "reading", and no other release waits for it.
  const stalled = (reading: string[]) => {
    const served: Record<string, unknown> = {
      "/releases": { items: [release("rel_1", "mch_1"), release("rel_2", "mch_2")], next: "c1" },
      "/releases?cursor=c1": { items: [release("rel_3", "mch_3")] },
      "/machines/mch_1/position": position("mch_1"), "/machines/mch_3/position": position("mch_3"),
    };
    return {
      client: {
        read: vi.fn(async (path: string) => {
          reading.push(path);
          if (path === "/machines/mch_2/position") await new Promise(() => {});
          return path in served ? { kind: "ok", data: structuredClone(served[path]), etag: '"1"' } : { kind: "refused", status: 404, problem: null };
        }),
      },
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true),
      undropped: () => () => true,
      view: "", again: 0, regained: 0, go: () => {}, failure: () => null,
    } as unknown as Reads;
  };
  const settledFor = () => act(async () => void (await new Promise((r) => setTimeout(r, 40))));
  const statesOf = () => [...box.querySelectorAll("tbody tr")].map((tr) => tr.querySelectorAll("td")[3]?.textContent);

  test("a release whose machine has answered stands although another release's machine has not", async () => {
    const reading: string[] = [];
    await act(async () => root.render(h(ShellContext, { value: { roles: ["viewer"], offline: false } }, h(ReadsProvider, { value: stalled(reading) }, h(ReleaseList)))));
    await settledFor();
    expect(statesOf()).toHaveLength(2);
    expect(statesOf()[0]).not.toBe("reading");
    expect(statesOf()[1]).toBe("reading");
  });

  test("a plan read still out is not begun again when another release's machine names a plan", async () => {
    const op = (plan: string) => ({ id: `op_${plan}`, kind: "apply-config", state: "sending", plan, createdAt: T0 });
    const reading: string[] = [];
    const served: Record<string, unknown> = {
      "/releases": { items: [release("rel_1", "mch_1"), release("rel_2", "mch_2")] },
      "/machines/mch_1/position": { ...position("mch_1"), operation: op("pln_p") },
      "/machines/mch_2/position": { ...position("mch_2"), operation: op("pln_q") },
    };
    // The second machine answers only once the first plan's read was begun, and that read never answers.
    let second!: () => void;
    const late = new Promise<void>((r) => (second = r));
    const reads = {
      client: {
        read: vi.fn(async (path: string) => {
          reading.push(path);
          if (path === "/machines/mch_2/position") await late;
          if (path === "/plans/pln_p") await new Promise(() => {});
          return path in served ? { kind: "ok", data: structuredClone(served[path]), etag: '"1"' } : { kind: "refused", status: 404, problem: null };
        }),
      },
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true),
      undropped: () => () => true,
      view: "", again: 0, regained: 0, go: () => {}, failure: () => null,
    } as unknown as Reads;
    await act(async () => root.render(h(ShellContext, { value: { roles: ["viewer"], offline: false } }, h(ReadsProvider, { value: reads }, h(ReleaseList)))));
    await settledFor();
    expect(reading.filter((p) => p === "/plans/pln_p")).toHaveLength(1);
    await act(async () => second());
    await settledFor();
    expect(reading).toContain("/plans/pln_q");
    expect(reading.filter((p) => p === "/plans/pln_p")).toHaveLength(1);
  });

  test("Show more keeps the answers of a round that is not complete, and reads only the machines with none", async () => {
    const reading: string[] = [];
    await act(async () => root.render(h(ShellContext, { value: { roles: ["viewer"], offline: false } }, h(ReadsProvider, { value: stalled(reading) }, h(ReleaseList)))));
    await settledFor();
    const shown = statesOf()[0];
    reading.length = 0;
    await act(async () => void [...box.querySelectorAll("button")].find((b) => b.textContent === "Show more")!.click());
    await settledFor();
    expect(statesOf()[0]).toBe(shown);
    expect(statesOf()[2]).not.toBe("reading");
    // The first release's machine answered before the press and is not read again; the stalled one is, as it has no answer.
    expect(reading.filter((p) => p.startsWith("/machines/")).sort()).toEqual(["/machines/mch_2/position", "/machines/mch_3/position"]);
  });
});
