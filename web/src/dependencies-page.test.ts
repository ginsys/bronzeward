// @vitest-environment happy-dom
// ginsys/bronzeward#1353, row 5, part 2: the Dependencies page (design docs/design/console-pages.md §5.21): what each outside
// thing is, where it is kept, its version and state, and what needs it, in words, with no identifier in text, title or aria-label.

import { act, createElement as h, type ReactElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { type Reads, ReadsProvider } from "./list.tsx";
import type { ReadResult } from "./request.ts";
import { Dependencies, DependencyItem } from "./resources.tsx";
import { when } from "./states.tsx";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ok = (data: unknown): ReadResult<unknown> => ({ kind: "ok", data });
const missing: ReadResult<unknown> = { kind: "refused", status: 404, problem: null };
const at = "2026-11-19T10:00:00Z";
const DEP = "dep_k2pq3rstuvwxyz234567abcdef";
const DEP2 = "dep_zzzzzzzzzzzzzzzzzzzzzzzzzz";
const REL = "rel_k2pq3rstuvwxyz234567abcdef";
const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const CL = "cl_k2pq3rstuvwxyz234567abcdef";
const MCH = "mch_k2pq3rstuvwxyz234567abcdef";
// Any prefixed identifier of the console: two or three lower-case letters, an underscore, and the rest of one.
const IDENTIFIER = /\b[a-z]{2,3}_[a-z0-9-]{8,}/;

const dependency = (id: string, object: string, over: Record<string, unknown> = {}) => ({
  id, provider: "openbao", object, version: 3, created: at, class: "retained", reason: null, firstRetainedAt: at, unknownSince: null,
  observedFrom: at, recordedAt: at, stale: false, ...over,
});
const alert = (over: Record<string, unknown> = {}) => ({
  id: "alt_k2pq3rstuvwxyz234567abcdef", kind: "lost", dependency: DEP, provider: "openbao", object: "transit/key-1", version: 3, created: at, class: "lost",
  reason: "absent", releases: [REL], deletion: null, observedFrom: at, answerDate: at, epoch: "ep_a", recordedAt: at, ...over,
});

let root: Root;
let box: HTMLElement;
let answers: Record<string, ReadResult<unknown>>;
let asked: string[];

const settle: Reads["settle"] = (res, set, live, held) => {
  if (res.kind !== "ok" && held()) return true;
  if (live()) set(res);
  return false;
};
const freshReads = (): Reads => ({
  client: {
    read: async <T,>(path: string) => {
      asked.push(path);
      return (answers[path] ?? answers[path.split("?")[0]!] ?? missing) as ReadResult<T>;
    },
  },
  settle, undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: () => "FAILED",
});
const mount = (view: ReactElement) => act(async () => root.render(h(ReadsProvider, { value: freshReads() }, view)));
const settled = () => act(async () => void (await new Promise((r) => setTimeout(r, 80))));
const text = () => box.textContent ?? "";
const attributes = () => [...box.querySelectorAll("[title], [aria-label]")].flatMap((e) => [e.getAttribute("title") ?? "", e.getAttribute("aria-label") ?? ""]);
const rows = () => [...box.querySelectorAll('[aria-label="Dependencies"] tbody tr')].map((r) => [...r.children].map((c) => c.textContent));

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  asked = [];
  answers = {
    "/dependencies": ok({ items: [dependency(DEP, "transit/key-1"), dependency(DEP2, "transit/key-2", { class: "lost", stale: true })], lastPass: at }),
    [`/dependencies/${DEP}/releases`]: ok({ items: [{ release: REL, cluster: CL, publishedAt: at, records: [{ machine: MCH, kind: "digest" }] }] }),
    [`/dependencies/${DEP2}/releases`]: ok({ items: [] }),
    [`/releases/${REL}`]: ok({ id: REL, cluster: CL, draft: DRF, draftRevision: 3, operation: "op_k2pq3rstuvwxyz234567abcdef", publishedBy: null, publishedAt: at, renderer: {}, sources: [], machines: [] }),
    [`/drafts/${DRF}`]: ok({ id: DRF, title: "Add the office labels" }),
    [`/machines/${MCH}`]: ok({ id: MCH, name: "worker-1" }),
    [`/clusters/${CL}`]: ok({ id: CL, name: "office" }),
    "/dependency-alerts": ok({ items: [alert()] }),
  };
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

describe("the Dependencies page", () => {
  test("says what the list is for, and each row what the outside thing is, where it is kept, its version, state and what needs it", async () => {
    await mount(h(Dependencies, { query: "", go: () => {} }));
    await settled();
    expect(box.querySelector("h2")?.textContent).toBe("Dependencies");
    expect(text()).toContain("Secrets and keys outside Bronzeward that a release needs to be read and applied again.");
    const head = [...box.querySelectorAll('[aria-label="Dependencies"] thead th')].map((c) => c.textContent);
    expect(head).toEqual(["What it is", "Kept in", "Version", "State", "Needed by"]);
    expect(rows()[0]).toEqual(["transit/key-1", "openbao", "3", "retained", "Add the office labels, published " + when(at)]);
    expect(rows()[1]).toEqual(["transit/key-2", "openbao", "3", "lost (stale: not observed recently)", "no release"]);
    expect(text()).toContain(`Last completed monitor pass: ${when(at)}.`);
  });

  test("shows no identifier in its text, titles or labels, alerts included", async () => {
    await mount(h(Dependencies, { query: "", go: () => {} }));
    await settled();
    expect(text()).not.toMatch(IDENTIFIER);
    for (const a of attributes()) expect(a).not.toMatch(IDENTIFIER);
    expect(box.querySelector('[aria-label="Dependency alerts"] thead')?.textContent).not.toContain("Identifier");
    expect(text()).toContain("is lost: the provider no longer has this version.");
  });

  test("Needed by names the first three releases and says at least how many remain when there is a next page", async () => {
    const release = (n: number) => ({ release: `rel_k2pq3rstuvwxyz234567abcde${n}`, cluster: CL, publishedAt: at, records: [] });
    for (let n = 0; n < 5; n++) answers[`/releases/rel_k2pq3rstuvwxyz234567abcde${n}`] = ok({ id: `rel_k2pq3rstuvwxyz234567abcde${n}`, cluster: CL, draft: DRF, draftRevision: 3, operation: "op_a", publishedBy: null, publishedAt: at, renderer: {}, sources: [], machines: [] });
    answers[`/dependencies/${DEP}/releases`] = ok({ items: [0, 1, 2, 3, 4].map(release), next: "cursor" });
    await mount(h(Dependencies, { query: "", go: () => {} }));
    await settled();
    expect(rows()[0]![4]).toMatch(/and at least 2 more$/);
    answers[`/dependencies/${DEP}/releases`] = ok({ items: [0, 1, 2, 3, 4].map(release) });
    await mount(h(Dependencies, { query: "", go: () => {} }));
    await settled();
    expect(rows()[0]![4]).toMatch(/ and 2 more$/);
    answers[`/dependencies/${DEP}/releases`] = ok({ items: [0].map(release), next: "cursor" });
    await mount(h(Dependencies, { query: "", go: () => {} }));
    await settled();
    expect(rows()[0]![4]).toMatch(/ and more$/);
  });

  test("an empty list says nothing outside Bronzeward is needed yet", async () => {
    answers["/dependencies"] = ok({ items: [], lastPass: null });
    await mount(h(Dependencies, { query: "", go: () => {} }));
    await settled();
    expect(text()).toContain("Nothing outside Bronzeward is needed yet.");
  });

  test("a read that fails says so and names no identifier", async () => {
    answers["/dependencies"] = missing;
    await mount(h(Dependencies, { query: "", go: () => {} }));
    await settled();
    expect(text()).not.toMatch(IDENTIFIER);
  });
});

describe("one dependency's page", () => {
  test("has no Identifier row and is headed by what it is", async () => {
    answers[`/dependencies/${DEP}`] = ok(dependency(DEP, "transit/key-1"));
    answers[`/dependencies/${DEP}/alerts`] = ok({ items: [alert()] });
    await mount(h(DependencyItem, { id: DEP }));
    await settled();
    expect(box.querySelector("h2")?.textContent).toBe("Dependency transit/key-1, version 3");
    expect([...box.querySelectorAll("dt")].map((d) => d.textContent)).not.toContain("Identifier");
    expect(text()).not.toMatch(IDENTIFIER);
    for (const a of attributes()) expect(a).not.toMatch(IDENTIFIER);
  });

  test("one that is not read is headed by the kind alone, never a shortened identifier", async () => {
    await mount(h(DependencyItem, { id: DEP }));
    await settled();
    expect(box.querySelector("h2")?.textContent).toBe("Dependency");
    expect(text()).not.toMatch(IDENTIFIER);
  });
});
