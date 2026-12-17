// @vitest-environment happy-dom
// ginsys/bronzeward#1352: the Imports list's "Next step" cells read the clock when they are drawn, so a lease that lapses while
// the list stays open changes the sentence without a read of the list.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { type Reads, ReadsProvider } from "./list.tsx";
import { Imports } from "./resources.tsx";
import { ShellContext } from "./shell.tsx";
import { WritesProvider } from "./forms.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

describe("the Imports list's next step", () => {
  let box: HTMLDivElement;
  let root: Root;
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-12-17T10:00:00Z"));
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    box.remove();
    vi.useRealTimers();
  });

  test("moves when a transient import's lease lapses, with no read of the list", async () => {
    const ingestion = { id: "ing_1", state: "held", mode: "transient", machine: "mch_a", draft: "drf_x", operation: null, ownerGeneration: 1, leaseUntil: "2026-12-17T10:00:20Z", expiresAt: "2026-12-17T11:00:00Z", createdAt: "2026-12-17T09:00:00Z" };
    const served: Record<string, unknown> = { "/ingestions": { items: [ingestion] } };
    const read = vi.fn(async (path: string) => (path in served ? { kind: "ok", data: structuredClone(served[path]), etag: '"1"' } : { kind: "refused", status: 404, problem: null }));
    const reads = {
      client: { read },
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true),
      undropped: () => () => true,
      view: "", again: 0, regained: 0, go: () => {}, failure: () => null,
    } as unknown as Reads;
    const next = () => [...box.querySelectorAll("tbody tr")].map((tr) => [...tr.querySelectorAll("td")].at(-1)?.textContent);
    await act(async () =>
      root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["viewer", "warden"], offline: false } }, h(ReadsProvider, { value: reads }, h(Imports, { query: "", go: () => {} }))))),
    );
    await act(async () => void (await vi.advanceTimersByTimeAsync(100)));
    expect(next()).toEqual(["Its run holds the claim. It can be abandoned now; transient staging cannot be taken over."]);
    const listReads = read.mock.calls.filter(([p]) => p.startsWith("/ingestions")).length;
    await act(async () => void (await vi.advanceTimersByTimeAsync(40_000)));
    expect(next()).toEqual(["Abandon it and import again."]);
    expect(read.mock.calls.filter(([p]) => p.startsWith("/ingestions")).length).toBe(listReads);
  });
});
