// @vitest-environment happy-dom
// ginsys/bronzeward#1353, row 5, part 2: the Operations list and page (design docs/design/console-pages.md §5.15): what each
// operation did in words, its state, who started it and when; Result and Error as named fields, not JSON; no epoch, no last event
// and no identifier in text, title or label.

import { act, createElement as h, type ReactElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { type Reads, ReadsProvider } from "./list.tsx";
import type { ReadResult } from "./request.ts";
import { OperationItem, Operations } from "./resources.tsx";
import { when } from "./states.tsx";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ok = (data: unknown): ReadResult<unknown> => ({ kind: "ok", data });
const missing: ReadResult<unknown> = { kind: "refused", status: 404, problem: null };
const at = "2026-11-19T10:00:00Z";
const OP = "op_k2pq3rstuvwxyz234567abcdefg";
const PLN = "pln_k2pq3rstuvwxyz234567abcdef";
const REL = "rel_k2pq3rstuvwxyz234567abcdef";
const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const MCH = "mch_k2pq3rstuvwxyz234567abcdef";
const IDENTIFIER = /\b[a-z]{2,3}_[a-z0-9-]{8,}/;

const operation = (over: Record<string, unknown> = {}) => ({
  id: OP, kind: "apply-config", state: "succeeded", epoch: "ep_k2pq3rstuvwxyz234567abcdef", lastEvent: 7, subject: { plan: PLN, machine: MCH },
  result: { appliedRelease: REL, attemptsMade: 2, rebooted: false, note: "all good" }, error: null, createdBy: { principal: "idn_k2pq3rstuvwxyz234567abcdea", role: "warden" },
  createdAt: at, attempts: [], ...over,
});

let root: Root;
let box: HTMLElement;
let answers: Record<string, ReadResult<unknown>>;
const settle: Reads["settle"] = (res, set, live, held) => {
  if (res.kind !== "ok" && held()) return true;
  if (live()) set(res);
  return false;
};
const reads = (): Reads => ({
  client: { read: async <T,>(path: string) => (path.startsWith("/principals") ? answers["/principals"] : answers[path] ?? answers[path.split("?")[0]!] ?? missing) as ReadResult<T> },
  settle, undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: () => "FAILED",
});
const mount = async (view: ReactElement) => {
  await act(async () => root.render(h(ReadsProvider, { value: reads() }, view)));
  await act(async () => void (await new Promise((r) => setTimeout(r, 80))));
};
const text = () => box.textContent ?? "";
// The page's text without the reference block's, the one place a report is printed (problems.tsx RequestRef).
const outsideReport = () => {
  const rest = box.cloneNode(true) as HTMLElement;
  rest.querySelectorAll('[data-testid="request-ref"] pre').forEach((e) => e.remove());
  return rest.textContent ?? "";
};
const attributes = () => [...box.querySelectorAll("[title], [aria-label]")].flatMap((e) => [e.getAttribute("title") ?? "", e.getAttribute("aria-label") ?? ""]);
const fields = () => Object.fromEntries([...box.querySelectorAll("dt")].map((dt) => [dt.textContent, dt.nextElementSibling?.textContent]));

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  answers = {
    "/operations": ok({ items: [operation()] }),
    [`/operations/${OP}`]: ok(operation()),
    [`/plans/${PLN}`]: ok({ id: PLN, state: "committed", cluster: "cl_a", machine: MCH, release: REL, operation: "apply-config" }),
    [`/releases/${REL}`]: ok({ id: REL, cluster: "cl_a", draft: DRF, draftRevision: 3, operation: OP, publishedBy: null, publishedAt: at, renderer: {}, sources: [], machines: [] }),
    [`/drafts/${DRF}`]: ok({ id: DRF, title: "Add the office labels" }),
    [`/machines/${MCH}`]: ok({ id: MCH, name: "worker-1" }),
    "/principals": ok({ items: [{ id: "idn_k2pq3rstuvwxyz234567abcdea", kind: "human", display: "Ada Lovelace", subject: "s", issuer: "https://idp.example" }] }),
  };
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

describe("the Operations list", () => {
  test("says what each operation did, its state, who started it and when", async () => {
    await mount(h(Operations, { query: "", go: () => {} }));
    expect([...box.querySelectorAll('[aria-label="Operations"] thead th')].map((c) => c.textContent)).toEqual(["What it did", "State", "Started by", "When"]);
    const row = [...box.querySelectorAll('[aria-label="Operations"] tbody tr')].map((r) => [...r.children].map((c) => c.textContent))[0]!;
    expect(row[0]).toContain("worker-1");
    expect(row.slice(1)).toEqual(["succeeded", "Ada Lovelace (warden)", when(at)]);
  });

  test("shows no identifier in text, titles or labels", async () => {
    await mount(h(Operations, { query: "", go: () => {} }));
    expect(text()).not.toMatch(IDENTIFIER);
    for (const a of attributes()) expect(a).not.toMatch(IDENTIFIER);
  });

  test("an empty list says nothing has run yet", async () => {
    answers["/operations"] = ok({ items: [] });
    await mount(h(Operations, { query: "", go: () => {} }));
    expect(text()).toContain("Nothing has run yet.");
  });
});

describe("one operation's page", () => {
  test("has no epoch and no last event, and its result as named fields, not JSON", async () => {
    await mount(h(OperationItem, { id: OP }));
    const f = fields();
    expect(Object.keys(f)).not.toContain("Epoch");
    expect(Object.keys(f)).not.toContain("Last event");
    expect(f["Applied release"]).toBe("Add the office labels, published " + when(at));
    expect(f["Attempts made"]).toBe("2");
    expect(f["Rebooted"]).toBe("no");
    expect(f["Note"]).toBe("all good");
    expect(box.querySelector("pre")).toBeNull();
    expect(text()).not.toContain("{");
  });

  test("an error record is named fields too, its cause in words", async () => {
    answers[`/operations/${OP}`] = ok(operation({ state: "failed", result: null, error: { cause: "the node did not answer", code: "transport-failed", attempts: [1, 2, 3] } }));
    await mount(h(OperationItem, { id: OP }));
    const f = fields();
    expect(f["Cause"]).toBe("the node did not answer");
    expect(f["Code"]).toBe("transport-failed");
    expect(f["Attempts"]).toBe("1, 2, 3");
    expect(f["Result"]).toBe("none");
  });

  test("an identifier in a result is shown by its name or as not named, never as itself", async () => {
    answers[`/operations/${OP}`] = ok(operation({ result: { appliedRelease: REL, stray: "idn_zzzzzzzzzzzzzzzzzzzzzzzzza", nested: { machine: MCH } } }));
    await mount(h(OperationItem, { id: OP }));
    expect(text()).not.toMatch(IDENTIFIER);
    for (const e of box.querySelectorAll("[title], [aria-label]")) expect(e.outerHTML.slice(0, 200)).not.toMatch(IDENTIFIER);
    expect(fields()["Stray"]).toBe("a person or service not named");
    expect(fields()["Nested machine"]).toBe("worker-1");
  });

  test("a value that is not safe text is not shown", async () => {
    answers[`/operations/${OP}`] = ok(operation({ result: { note: "bad‮word" } }));
    await mount(h(OperationItem, { id: OP }));
    expect(fields()["Note"]).toBe("(not shown)");
  });

  test("a problem document stored as the error is printed in the closed reference block's text and nowhere else, and stays copyable", async () => {
    const problem = { type: "urn:bronzeward:problem:conflict", title: "Conflict", status: 409, detail: `the draft ${DRF} closed`, instance: "req_k2pq3rstuvwxyz234567abcdef" };
    answers[`/operations/${OP}`] = ok(operation({ state: "failed", result: null, error: problem }));
    await mount(h(OperationItem, { id: OP }));
    const ref = box.querySelector('[data-testid="request-ref"]')!;
    expect(ref).not.toBeNull();
    expect(ref.hasAttribute("open")).toBe(false);
    expect(ref.querySelector("ul")).toBeNull();
    expect(ref.querySelector("button")?.textContent).toMatch(/copy/i);
    expect(ref.querySelector("pre")!.textContent).toContain(`"detail": "the draft ${DRF} closed"`);
    expect(outsideReport()).not.toMatch(IDENTIFIER);
  });

  test("a key that is an identifier, hostile or long is a field not named, and a list of fields is bounded", async () => {
    const many = Object.fromEntries(Array.from({ length: 60 }, (_, i) => [`field${i}`, i]));
    answers[`/operations/${OP}`] = ok(operation({ result: { [MCH]: "ok", "bad\u202Ekey": 1, ["k".repeat(80)]: 2, ...many } }));
    await mount(h(OperationItem, { id: OP }));
    expect(text()).not.toMatch(IDENTIFIER);
    expect(text()).not.toContain("\u202E");
    expect(text()).not.toContain("k".repeat(80));
    expect(text()).toContain("A field not named");
    expect([...box.querySelectorAll("dl.record > dt")].length).toBeLessThanOrEqual(42);
    expect(text()).toContain("and more fields not shown");
  });

  test("arrays are bounded: the first few elements and how many more, and nesting stops at three levels", async () => {
    const deep = [[[[[[1]]]]]];
    answers[`/operations/${OP}`] = ok(operation({ result: { items: Array.from({ length: 100 }, (_, i) => i), deep, objects: Array.from({ length: 30 }, (_, i) => ({ n: i })) } }));
    await mount(h(OperationItem, { id: OP }));
    expect(fields()["Items"]).toBe("0, 1, 2, 3, 4, 5, 6, 7, 8, 9, and 90 more");
    expect(Object.keys(fields()).some((k) => k.split(" ").length > 6)).toBe(false);
    expect(text()).toContain("and 20 more not shown");
  });

  test("an operation whose title cannot be built still says what it did, by its kind", async () => {
    answers["/operations"] = ok({ items: [operation({ subject: { plan: "pln_zzzzzzzzzzzzzzzzzzzzzzzzzz" } })] });
    delete answers[`/plans/${PLN}`];
    await mount(h(Operations, { query: "", go: () => {} }));
    const first = box.querySelector('[aria-label="Operations"] tbody tr')!.children[0]!.textContent;
    expect(first).not.toBe("name unavailable");
    expect(first).toBe("Operation: apply-config");
    expect(first).not.toMatch(IDENTIFIER);
  });

  test("an identifier inside a sentence of a value is replaced and the sentence stays", async () => {
    answers[`/operations/${OP}`] = ok(operation({ result: { note: `Published release ${REL} for ${MCH}` } }));
    await mount(h(OperationItem, { id: OP }));
    expect(fields()["Note"]).toBe("Published release a thing not named for a thing not named");
    expect(text()).not.toMatch(IDENTIFIER);
  });

  test("an identifier in a sentence is replaced in upper case and with a trailing word too", async () => {
    answers[`/operations/${OP}`] = ok(operation({ result: { note: "Release REL_AAAAAAAAAAAAAAAAAAAAAAAAAA and rel_aaaaaaaaaaaaaaaaaaaaaaaaaa_suffix" } }));
    await mount(h(OperationItem, { id: OP }));
    expect(fields()["Note"]).toBe("Release a thing not named and a thing not named_suffix");
    expect(text()).not.toMatch(/rel_|REL_/i);
  });

  test("an underscore before an identifier is a delimiter, not a letter of it", async () => {
    answers[`/operations/${OP}`] = ok(operation({ result: { note: "Release _rel_aaaaaaaaaaaaaaaaaaaaaaaaaa_ is unavailable, and (rel_aaaaaaaaaaaaaaaaaaaaaaaaaa)." } }));
    await mount(h(OperationItem, { id: OP }));
    expect(text()).not.toMatch(/rel_|REL_/i);
    expect(fields()["Note"]).toContain("is unavailable, and (a thing not named).");
  });

  test("the fault report copies the whole report and the stored document, and draws what it copies in the block's text", async () => {
    const written: string[] = [];
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText: async (t: string) => void written.push(t) } });
    const problem = { type: "urn:bronzeward:problem:stale-input", title: "Stale input", status: 409, conflicts: [{ head: "frg_k2pq3rstuvwxyz234567abcdef", expected: 3, actual: 5 }] };
    answers[`/operations/${OP}`] = ok(operation({ state: "failed", result: null, error: problem }));
    await mount(h(OperationItem, { id: OP }));
    const button = box.querySelector('[data-testid="request-ref"] button') as HTMLButtonElement;
    await act(async () => button.click());
    expect(written).toHaveLength(1);
    expect(written[0]).toContain("Code: stale-input");
    expect(written[0]).toContain('"conflicts"');
    expect(written[0]).toContain("frg_k2pq3rstuvwxyz234567abcdef");
    expect(box.querySelector('[data-testid="request-ref"] pre')!.textContent).toBe(written[0]);
    expect(outsideReport()).not.toMatch(IDENTIFIER);
  });

  test("one that is not read is headed by the kind alone, never an identifier", async () => {
    delete answers[`/operations/${OP}`];
    await mount(h(OperationItem, { id: OP }));
    expect(box.querySelector("h2")?.textContent).toBe("Operation");
    expect(text()).not.toMatch(IDENTIFIER);
  });
});
