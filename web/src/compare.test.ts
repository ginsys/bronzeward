// @vitest-environment happy-dom
// The comparison on the review page (persistence and API §3.2.3): the button sends one POST as a read, with no
// idempotency key and no epoch header and no repeat, the answer is shown in words with its differences by document and
// place and the sentence that same is about the texts, and no identifier is shown.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { CompareBox, COMPARE_REVISION, documentWords, placeWords, REASON_WORDS, SAME_IS_ABOUT_TEXTS, serves } from "./compare.tsx";
import { type Load, type Reads, ReadsProvider } from "./list.tsx";
import { CHECK_ATTEMPT_BOUND, CHECK_HEADERS_BOUND, Client, HEADERS_BOUND } from "./request.ts";
import { ShellContext } from "./shell.tsx";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const EPOCH = "e1";
const REL = "rel_k2pq3rstuvwxyz234567abcdef";
const MCH = "mch_k2pq3rstuvwxyz234567abcdef";
const APPLIED = "rel_a2pq3rstuvwxyz234567abcdef";
let root: Root;
let box: HTMLElement;
let answers: Response[];
let sent: { method: string; path: string; body: unknown; headers: Record<string, string> }[];

const json = (status: number, type: string, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": type, "Bronzeward-Epoch": EPOCH } });
const ok = (body: unknown) => json(200, "application/json", body);

const reads = (): Reads => {
  const client = new Client({
    token: () => "SYNTH-token",
    fetch: (async (url: RequestInfo | URL, init?: RequestInit) => {
      sent.push({ method: init?.method ?? "GET", path: String(url).replace("/api/v1", ""), body: init?.body, headers: Object.fromEntries(new Headers(init?.headers)) });
      return answers.shift() ?? json(500, "application/problem+json", {});
    }) as typeof fetch,
  });
  return {
    client, view: "", again: 0, regained: 0, go: () => {}, undropped: () => () => true,
    settle: (res: Load<unknown>, set: (r: Load<unknown>) => void) => (set(res), true),
    failure: (res: { kind: string }) => h("p", { "data-testid": "failure" }, `FAILED ${res.kind}`),
  } as unknown as Reads;
};

const mount = () =>
  act(async () => {
    root.render(h(ShellContext, { value: { roles: ["viewer"], offline: false } }, h(ReadsProvider, { value: reads() }, h(CompareBox, { release: REL, machine: MCH, cluster: "" }))));
  });
const press = () =>
  act(async () => {
    const button = [...box.querySelectorAll("button")].find((b) => /^Compare/.test(b.textContent ?? ""));
    expect(button, "the panel's one button").toBeDefined();
    button!.click();
    await new Promise((r) => setTimeout(r, 60));
  });

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  answers = [];
  sent = [];
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

describe("the comparison panel", () => {
  test("one press sends one POST as a read: no body, no idempotency key, no epoch header", async () => {
    answers.push(ok({ release: REL, machine: MCH, applied: APPLIED, verdict: "same" }));
    await mount();
    await press();
    expect(sent).toHaveLength(1);
    expect(sent[0]).toMatchObject({ method: "POST", path: `/releases/${REL}/machines/${MCH}/equivalence-checks`, body: undefined });
    expect(Object.keys(sent[0]!.headers).map((k) => k.toLowerCase())).not.toContain("idempotency-key");
    expect(Object.keys(sent[0]!.headers).map((k) => k.toLowerCase())).not.toContain("bronzeward-expected-epoch");
    const text = box.textContent ?? "";
    expect(text).toContain("Same as the applied configuration.");
    expect(text).toContain(SAME_IS_ABOUT_TEXTS);
    expect(text).not.toContain(APPLIED);
    expect(text).not.toContain(REL);
    expect(box.querySelector("[data-testid=compare-differences]")).toBeNull();
  });

  test("a server error is not repeated: the check is sent once", async () => {
    answers.push(json(500, "application/problem+json", { type: "urn:bronzeward:problem:internal-error", title: "x", status: 500 }), ok({ release: REL, machine: MCH, applied: APPLIED, verdict: "same" }));
    await mount();
    await press();
    expect(sent).toHaveLength(1);
    expect(box.querySelector("[data-testid=compare-answer]")).toBeNull();
    expect(box.querySelector("[data-testid=failure]")).not.toBeNull();
  });

  test("not same lists each difference by document and place", async () => {
    answers.push(ok({ release: REL, machine: MCH, applied: APPLIED, verdict: "not-same", differences: [
      { kind: "", name: "", path: "/machine/network/hostname" },
      { kind: "KmsgLogConfig", name: "remote", path: "" },
      { kind: "", name: "", path: "/machine/env/A~1B" },
    ] }));
    await mount();
    await press();
    const rows = [...box.querySelectorAll("[data-testid=compare-differences] tbody tr")].map((r) => r.textContent);
    expect(rows).toEqual([
      "the machine configuration documentmachine › network › hostname",
      "KmsgLogConfig remotethe whole document",
      "the machine configuration documentmachine › env › A/B",
    ]);
    expect(box.querySelector("[data-testid=compare-verdict]")?.textContent).toBe("Not the same as the applied configuration. They differ at:");
    expect(box.textContent).toContain(SAME_IS_ABOUT_TEXTS);
  });

  test("a cannot-decide with differences does not call them plain texts", async () => {
    answers.push(ok({ release: REL, machine: MCH, applied: APPLIED, verdict: "cannot-decide", reason: "key-differs", differences: [{ kind: "", name: "", path: "/machine/token" }] }));
    await mount();
    await press();
    expect(box.textContent).toContain("Places that differ (some hold a secret, whose value the check never reads):");
    expect(box.textContent).not.toContain("plain texts");
  });

  test("each reason is said in words, never as its code, and differently from every other", async () => {
    const seen = new Set<string>();
    for (const [reason, words] of Object.entries(REASON_WORDS)) {
      answers.push(ok({ release: REL, machine: MCH, applied: null, verdict: "cannot-decide", reason }));
      await mount();
      await press();
      const verdict = box.querySelector("[data-testid=compare-verdict]")?.textContent ?? "";
      expect(verdict, reason).toContain(words);
      expect(verdict, reason).not.toContain(reason);
      expect(seen.has(words), `${reason} repeats the words of another`).toBe(false);
      seen.add(words);
      await act(async () => root.unmount());
      root = createRoot(box);
      sent = [];
    }
    expect(seen.size).toBe(6);
  });

  test("a refusal is shown through the shell's failure view, and nothing is shown as a verdict", async () => {
    answers.push(json(403, "application/problem+json", { type: "urn:bronzeward:problem:forbidden", title: "Forbidden", status: 403, detail: "only the author of this import reads its document" }));
    await mount();
    await press();
    expect(box.querySelector("[data-testid=failure]")?.textContent).toBe("FAILED refused");
    expect(box.querySelector("[data-testid=compare-answer]")).toBeNull();
  });
});

describe("the words and the bounds", () => {
  test("the check is offered only from the revision that serves it", () => {
    expect(COMPARE_REVISION).toBe(34);
    expect(serves({ apiRevision: 33 })).toBe(false);
    expect(serves({ apiRevision: 34 })).toBe(true);
    expect(serves(null)).toBe(false);
    expect(serves(undefined)).toBe(false);
  });
  test("a document and a place are named without an identifier", () => {
    expect(documentWords({ kind: "", name: "" })).toBe("the machine configuration document");
    expect(documentWords({ kind: "HostnameConfig", name: "" })).toBe("HostnameConfig");
    expect(placeWords("")).toBe("the whole document");
    expect(placeWords("/a~0b/c")).toBe("a~b › c");
  });
  test("the check waits longer than the server's 60 s deadline, an ordinary read does not", () => {
    expect(CHECK_HEADERS_BOUND).toBeGreaterThan(60_000);
    expect(CHECK_ATTEMPT_BOUND).toBeGreaterThan(CHECK_HEADERS_BOUND);
    expect(HEADERS_BOUND).toBeLessThanOrEqual(30_000);
  });
});
