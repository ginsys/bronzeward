// @vitest-environment happy-dom
// ginsys/bronzeward#1733: a list that was read further with "Show more" keeps as many rows when it is read again.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { type Reads, ReadsProvider, useList } from "./list.tsx";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function Probe({ query }: { query: string }) {
  const [list, more] = useList<number>("/clusters", query, false);
  return h("div", null, h("p", null, list.kind === "ok" ? list.data.items.join(",") : list.kind), h("button", { type: "button", onClick: more }, "Show more"));
}

describe("a list that is read again", () => {
  let box: HTMLDivElement;
  let root: Root;
  let served: Record<string, unknown>;
  let asked: string[];
  // Held answers: a path here waits until its entry is called.
  let held: Map<string, (() => void) | null>;
  let reads: Reads;
  beforeEach(() => {
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
    served = { "/clusters": { items: [1, 2], next: "c1" }, "/clusters?cursor=c1": { items: [3, 4], next: "c2" }, "/clusters?cursor=c2": { items: [5] }, "/clusters?name=a": { items: [7], next: "c3" } };
    asked = [];
    held = new Map();
    reads = {
      client: {
        read: async (path: string) => {
          asked.push(path);
          const answer = structuredClone(served[path]);
          if (held.has(path)) await new Promise<void>((r) => held.set(path, r));
          return { kind: "ok", data: answer };
        },
      },
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), false),
      undropped: () => () => true,
      view: "first", again: 0, regained: 0, go: () => {}, failure: () => null,
    } as unknown as Reads;
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    box.remove();
  });

  const settled = () => act(async () => void (await new Promise((r) => setTimeout(r, 20))));
  const show = async (view = "first", query = "") => {
    await act(async () => root.render(h(ReadsProvider, { value: { ...reads, view } }, h(Probe, { query }))));
    await settled();
  };
  const more = async () => {
    await act(async () => void box.querySelector("button")!.click());
    await settled();
  };
  const rows = () => box.querySelector("p")!.textContent;

  test("keeps the rows that were shown", async () => {
    await show();
    await more();
    expect(rows()).toBe("1,2,3,4");
    asked = [];
    await show("second");
    expect(rows()).toBe("1,2,3,4");
    expect(asked).toEqual(["/clusters", "/clusters?cursor=c1"]);
  });

  test("ends without another request where fewer rows are left than were shown", async () => {
    await show();
    await more();
    served["/clusters"] = { items: [2] };
    asked = [];
    await show("second");
    expect(rows()).toBe("2");
    expect(asked).toEqual(["/clusters"]);
  });

  test("includes the page that Show more was reading", async () => {
    await show();
    held.set("/clusters?cursor=c1", null);
    await more();
    const first = held.get("/clusters?cursor=c1")!;
    held.delete("/clusters?cursor=c1");
    await show("second");
    await act(async () => first());
    await settled();
    expect(rows()).toBe("1,2,3,4");
  });

  test("reads one page where that page holds no row", async () => {
    served["/clusters?name=b"] = { items: [], next: "c9" };
    served["/clusters?name=b&cursor=c9"] = { items: [9] };
    await show("first", "name=b");
    expect(asked).toEqual(["/clusters?name=b"]);
  });

  test("starts at one page for another query", async () => {
    await show();
    await more();
    asked = [];
    await show("first", "name=a");
    expect(rows()).toBe("7");
    expect(asked).toEqual(["/clusters?name=a"]);
  });
});
