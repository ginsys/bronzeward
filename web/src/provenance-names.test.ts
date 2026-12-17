// @vitest-environment happy-dom
// ginsys/bronzeward#1409: a release review's provenance table names the fragment, profile or assignment each source revision
// belongs to, and says "revision n" after it (console-pages design section 5.12). A name that is not read, or not safe, says so;
// no identifier is shown anywhere in the table. The other places that show "revision n" keep it (revision-numbers.test.ts).

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import type { components } from "./api/v1";
import { type Reads, ReadsProvider } from "./list.tsx";
import type { ReadResult } from "./request.ts";
import { ReviewBody } from "./review.tsx";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

type Review = components["schemas"]["ReviewBody"];
const ok = (data: unknown): ReadResult<unknown> => ({ kind: "ok", data });
const missing: ReadResult<unknown> = { kind: "refused", status: 404, problem: null };
const FRV_A = "frv_k2pq3rstuvwxyz234567abcdea";
const FRV_B = "frv_k2pq3rstuvwxyz234567abcdeb";
const PRV = "prv_k2pq3rstuvwxyz234567abcdea";
const ASR = "asr_k2pq3rstuvwxyz234567abcdea";
const IBR = "ibr_k2pq3rstuvwxyz234567abcdea";
const MCH = "mch_k2pq3rstuvwxyz234567abcdea";

const record = (revision: string, over: Record<string, unknown> = {}) => ({
  reference: "registry/example-pass", version: 1, member: null,
  source: { revision, digest: "sha256:0", path: "doc[0]/machine/token", occurrence: 0 }, output: "doc[0]/machine/token", ...over,
});
const review = (provenance: unknown[]): Review => ({ release: "rel_k2pq3rstuvwxyz234567abcdea", machine: MCH, mode: "metal", configuration: "a: b", provenance } as Review);

describe("the provenance table names the source of each revision", () => {
  let root: Root;
  let box: HTMLElement;
  let answers: Record<string, ReadResult<unknown>>;
  let asked: string[];
  const reads = (): Reads => ({
    client: { read: async <T,>(path: string) => (asked.push(path), (answers[path] ?? missing) as ReadResult<T>) },
    settle: (res, set, live, held) => {
      if (res.kind !== "ok" && held()) return true;
      if (live()) set(res);
      return false;
    },
    undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: () => null,
  });
  const cells = async (provenance: unknown[], column: number) => {
    await act(async () => root.render(h(ReadsProvider, { value: reads() }, h(ReviewBody, { r: review(provenance) }))));
    await act(async () => void (await new Promise((r) => setTimeout(r, 60))));
    return [...box.querySelectorAll(`[data-testid="provenance"] tbody tr td:nth-child(${column})`)].map((c) => c.textContent);
  };

  beforeEach(() => {
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
    asked = [];
    answers = {
      [`/fragment-revisions/${FRV_A}`]: ok({ id: FRV_A, number: 3, name: "registry-auth" }),
      [`/fragment-revisions/${FRV_B}`]: ok({ id: FRV_B, number: 1, name: "office-labels" }),
      [`/profile-revisions/${PRV}`]: ok({ id: PRV, number: 2, name: "worker-base" }),
      [`/assignment-revisions/${ASR}`]: ok({ id: ASR, number: 4, machine: MCH }),
      [`/machines/${MCH}`]: ok({ id: MCH, name: "cp1" }),
    };
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    box.remove();
  });

  test("a fragment, a profile and an assignment source read as their name and revision number", async () => {
    expect(await cells([record(FRV_A), record(FRV_B), record(PRV), record(ASR)], 3)).toEqual([
      "Fragment registry-auth, revision 3", "Fragment office-labels, revision 1", "Profile worker-base, revision 2", "Assignment of cp1, revision 4",
    ]);
  });

  test("an overridden-by entry names the overriding revision's source the same way", async () => {
    expect(await cells([record(FRV_A, { output: undefined, overriddenBy: { revision: FRV_B, digest: "sha256:1" } })], 5)).toEqual(["overridden by Fragment office-labels, revision 1"]);
  });

  test("a source whose read gave no body says its name is not read, never an identifier", async () => {
    answers = {};
    expect(await cells([record(FRV_A), record(PRV), record(ASR)], 3)).toEqual([
      "Fragment (name not read), a revision", "Profile (name not read), a revision", "Assignment (name not read), a revision",
    ]);
    // The three reads were asked and refused, so the words come from a failed read and not from a read never made.
    expect(asked).toEqual(expect.arrayContaining([`/fragment-revisions/${FRV_A}`, `/profile-revisions/${PRV}`, `/assignment-revisions/${ASR}`]));
  });

  test("a name that is not safe text says it is not shown, and the revision number stays", async () => {
    answers[`/fragment-revisions/${FRV_A}`] = ok({ id: FRV_A, number: 3, name: "bad\u202Ename" });
    expect(await cells([record(FRV_A)], 3)).toEqual(["Fragment (name not shown), revision 3"]);
  });

  test("an assignment whose machine was not read is the assignment of `the machine`", async () => {
    delete answers[`/machines/${MCH}`];
    expect(await cells([record(ASR)], 3)).toEqual(["Assignment of the machine, revision 4"]);
  });

  test("an import-base source is still the imported configuration, and an identifier of no revision is `a revision`", async () => {
    answers[`/import-base-revisions/${IBR}`] = ok({ id: IBR, createdAt: "2026-11-21T14:02:00Z" });
    const got = await cells([record(IBR), record("rel_k2pq3rstuvwxyz234567abcdea")], 3);
    expect(got[0]).toMatch(/^imported /);
    expect(got[1]).toBe("a revision");
  });

  test("each source stays a link to its revision, and no identifier is in the table's text, `title` or `aria-label`", async () => {
    await cells([record(FRV_A, { overriddenBy: { revision: FRV_B, digest: "sha256:1" } }), record(PRV), record(ASR)], 3);
    const table = box.querySelector('[data-testid="provenance"]')!;
    expect(table.querySelector(`a[href="/fragment-revisions/${FRV_A}"]`)).not.toBeNull();
    expect(table.querySelector(`a[href="/fragment-revisions/${FRV_B}"]`)).not.toBeNull();
    expect(table.querySelector(`a[href="/profile-revisions/${PRV}"]`)).not.toBeNull();
    expect(table.querySelector(`a[href="/assignment-revisions/${ASR}"]`)).not.toBeNull();
    expect(table.querySelector("[title]")).toBeNull();
    expect(table.textContent).not.toMatch(/\b(frv|prv|asr|ibr|mch|rel)_/);
    for (const el of table.querySelectorAll("[aria-label]")) expect(el.getAttribute("aria-label")).not.toMatch(/\b(frv|prv|asr|ibr|mch|rel)_/);
  });
});
