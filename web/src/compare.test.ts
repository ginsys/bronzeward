// @vitest-environment happy-dom
// The comparison on the review page (persistence and API §3.2.3): the button sends one POST with no body, the answer is
// shown in words with its differences by document and place and the sentence that same is about the texts, and no
// identifier is shown.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { CompareBox, COMPARE_REVISION, documentWords, placeWords, REASON_WORDS, SAME_IS_ABOUT_TEXTS, serves } from "./compare.tsx";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { Client } from "./request.ts";
import { ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const EPOCH = "e1";
const REL = "rel_k2pq3rstuvwxyz234567abcdef";
const MCH = "mch_k2pq3rstuvwxyz234567abcdef";
const APPLIED = "rel_a2pq3rstuvwxyz234567abcdef";
let root: Root;
let box: HTMLElement;
let answers: Response[];
let sent: { method: string; path: string; body: unknown; key: string | null }[];

const reads = {
  client: { read: () => new Promise(() => {}) },
  settle: () => false, undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => "FAILED",
} as unknown as Reads;
const json = (status: number, type: string, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": type, "Bronzeward-Epoch": EPOCH } });
const ok = (body: unknown) => json(200, "application/json", body);

const writes = () => {
  const w = new Writes(() => "https://idp.invalid SYNTH-sub-1", async () => {});
  w.client = new Client({
    token: () => "SYNTH-token",
    fetch: (async (url: RequestInfo | URL, init?: RequestInit) => {
      const path = String(url).replace("/api/v1", "");
      if (path === "/identity") return json(200, "application/json", { mode: "normal" });
      const headers = new Headers(init?.headers);
      sent.push({ method: init?.method ?? "GET", path, body: init?.body === undefined ? undefined : JSON.parse(String(init.body)), key: headers.get("Idempotency-Key") });
      return answers.shift() ?? json(500, "application/problem+json", {});
    }) as typeof fetch,
  });
  return w;
};

const mount = () =>
  act(async () => {
    root.render(h(WritesProvider, { value: writes() }, h(ShellContext, { value: { roles: ["viewer"], offline: false } }, h(ReadsProvider, { value: reads }, h(CompareBox, { release: REL, machine: MCH, cluster: "" })))));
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
  test("one press sends one POST with no body, and says same with the sentence", async () => {
    answers.push(ok({ release: REL, machine: MCH, applied: APPLIED, verdict: "same" }));
    await mount();
    await press();
    expect(sent).toHaveLength(1);
    expect(sent[0]).toMatchObject({ method: "POST", path: `/releases/${REL}/machines/${MCH}/equivalence-checks`, body: undefined });
    const text = box.textContent ?? "";
    expect(text).toContain("Same as the applied configuration.");
    expect(text).toContain(SAME_IS_ABOUT_TEXTS);
    expect(text).not.toContain(APPLIED);
    expect(text).not.toContain(REL);
    expect(box.querySelector("[data-testid=compare-differences]")).toBeNull();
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

  test("a refusal is shown in the server's words, and nothing is shown as a verdict", async () => {
    answers.push(json(403, "application/problem+json", { type: "urn:bronzeward:problem:forbidden", title: "Forbidden", status: 403, detail: "only the author of this import reads its document" }));
    await mount();
    await press();
    expect(box.querySelector("[data-testid=compare-refused]")?.textContent).toContain("only the author of this import reads its document");
    expect(box.querySelector("[data-testid=compare-answer]")).toBeNull();
  });
});

describe("the words", () => {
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
});
