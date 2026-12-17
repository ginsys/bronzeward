// @vitest-environment happy-dom
// ginsys/bronzeward#1352: the plans a list's machines name are read once for each generation. A generation that asks for none
// still ends the reads of the one before, so a read the shell discarded with its view is begun again when the view returns.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { usePlanRound } from "./draft-page.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function Probe({ ids, generation }: { ids: readonly string[]; generation: string }) {
  return h("p", { "data-testid": "answered" }, Object.keys(usePlanRound(ids, generation)).join(" "));
}

describe("usePlanRound", () => {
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

  test("begins a plan again when its generation returns after one that asked for none", async () => {
    const reading: string[] = [];
    const reads = {
      // The first read of the plan never answers, as a read the shell discarded with its view.
      client: { read: vi.fn((path: string) => (reading.push(path), reading.length === 1 ? new Promise(() => {}) : Promise.resolve({ kind: "ok", data: { id: "pln_p" }, etag: '"1"' }))) },
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true),
      undropped: () => () => true,
      view: "", again: 0, regained: 0, go: () => {}, failure: () => null,
    } as unknown as Reads;
    const show = (ids: readonly string[], generation: string) => act(async () => root.render(h(ReadsProvider, { value: reads }, h(Probe, { ids, generation }))));
    await show(["pln_p"], "a");
    await show([], "b");
    await show(["pln_p"], "a");
    await act(async () => void (await new Promise((r) => setTimeout(r, 20))));
    expect(reading).toEqual(["/plans/pln_p", "/plans/pln_p"]);
    expect(box.querySelector('[data-testid="answered"]')?.textContent).toBe("pln_p");
  });
});
