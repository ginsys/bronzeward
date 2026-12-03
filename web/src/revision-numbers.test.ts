// @vitest-environment happy-dom
// ginsys/bronzeward#1353, part B: wherever the console names a fragment, profile or assignment revision it says "revision n"
// (the number the server serves, API revision 33), never the identifier. The places themselves are asserted in their own pages'
// tests; this file holds the formatter, the one component that reads a number on demand, and the places no other file mounts.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { type Reads, ReadsProvider } from "./list.tsx";
import type { ReadResult } from "./request.ts";
import { ACTS } from "./resources.tsx";
import { Conflict } from "./states.tsx";
import { RevisionNumber } from "./titles.tsx";
import { revisionWords } from "./words.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ok = (data: unknown): ReadResult<unknown> => ({ kind: "ok", data });
const missing: ReadResult<unknown> = { kind: "refused", status: 404, problem: null };
const FRV = "frv_k2pq3rstuvwxyz234567abcdef";
const PRV = "prv_k2pq3rstuvwxyz234567abcdef";
const ASR = "asr_k2pq3rstuvwxyz234567abcdef";

describe("revisionWords", () => {
  test("a number from 1 is `revision n`", () => {
    expect(revisionWords(1)).toBe("revision 1");
    expect(revisionWords(12)).toBe("revision 12");
  });
  test("no number, or one that is no revision's, is `a revision`, never an identifier or `revision 0`", () => {
    for (const n of [undefined, null, 0, -1, Number.NaN, "3" as unknown as number]) expect(revisionWords(n), String(n)).toBe("a revision");
  });
});

describe("RevisionNumber reads the number of a revision the page holds only an identifier of", () => {
  let root: Root;
  let box: HTMLElement;
  let answers: Record<string, ReadResult<unknown>>;
  let asked: string[];
  const reads = (): Reads => ({
    client: { read: async <T,>(path: string) => { asked.push(path); return (answers[path] ?? missing) as ReadResult<T>; } },
    settle: (res, set, live, held) => {
      if (res.kind !== "ok" && held()) return true;
      if (live()) set(res);
      return false;
    },
    undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: () => null,
  });
  const show = async (id: string) => {
    await act(async () => root.render(h(ReadsProvider, { value: reads() }, h(RevisionNumber, { id }))));
    await act(async () => void (await new Promise((r) => setTimeout(r, 60))));
    return box.textContent;
  };

  beforeEach(() => {
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
    asked = [];
    answers = {};
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    box.remove();
  });

  test.each([["fragment", FRV, "fragment-revisions"], ["profile", PRV, "profile-revisions"], ["assignment", ASR, "assignment-revisions"]])("a %s revision reads as its number, its identifier only the title", async (_, id, view) => {
    answers[`/${view}/${id}`] = ok({ id, number: 7 });
    expect(await show(id)).toBe("revision 7");
    expect(box.querySelector("[title]")).toBeNull();
    expect(asked).toEqual([`/${view}/${id}`]);
  });

  test("a read that gives no body, or none with a number, says `a revision`", async () => {
    expect(await show(FRV)).toBe("a revision");
    answers[`/fragment-revisions/${FRV}`] = ok({ id: FRV });
    expect(await show(FRV)).toBe("a revision");
    expect(box.textContent).not.toContain(FRV.slice(0, 12));
  });

  test.each(["rel_k2pq3rstuvwxyz234567abcdef", "xyz_k2pq3rstuvwxyz234567abcdef", "nounderscore"])("an identifier that is no revision's (%s) reads nothing and says `a revision`", async (id) => {
    expect(await show(id)).toBe("a revision");
    expect(asked).toEqual([]);
  });

  test("an import-base revision, which has no number, keeps its link and reads as the imported configuration", async () => {
    // A provenance source can be an import-base revision (compilation §8.2): it must not read `a revision` for ever.
    expect(await show("ibr_k2pq3rstuvwxyz234567abcdef")).toBe("Imported configuration");
    expect(box.querySelector("a")?.getAttribute("href")).toBe("/import-base-revisions/ibr_k2pq3rstuvwxyz234567abcdef");
    expect(asked).toEqual(["/import-base-revisions/ibr_k2pq3rstuvwxyz234567abcdef"]);
  });

  test("an act's subjects that are revisions read as their numbers, the other subjects as they were", async () => {
    answers[`/fragment-revisions/${FRV}`] = ok({ id: FRV, number: 4 });
    answers[`/assignment-revisions/${ASR}`] = ok({ id: ASR, number: 2 });
    const subjects = ACTS.find(([name]) => name === "To")![1];
    await act(async () => root.render(h(ReadsProvider, { value: reads() }, subjects({ subjects: [FRV, ASR] } as never))));
    await act(async () => void (await new Promise((r) => setTimeout(r, 60))));
    expect(box.textContent).toBe("revision 4, revision 2");
  });
});

describe("a write conflict names no counter", () => {
  test("`Someone changed this draft.` carries no `(revision n)`: the draft's counter is not a revision number", () => {
    const box = document.createElement("div");
    const root = createRoot(box);
    act(() => root.render(h(Conflict, { what: "draft", onShow: () => {} })));
    expect(box.textContent).toContain("Someone changed this draft. Your text is not saved.");
    expect(box.textContent).not.toMatch(/\(revision/);
    act(() => root.unmount());
  });
});
