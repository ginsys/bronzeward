// @vitest-environment happy-dom
// The hide's form mounted (persistence and API §3.2.1): one press sends the reason, with nothing typed back; a blank
// reason sends nothing; and the server's refusal of a copy already hidden is shown in its words.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { WritesProvider } from "./forms.tsx";
import { HideCopy } from "./hidden.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { Client } from "./request.ts";
import { ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const EPOCH = "e1";
const IBR = "ibr_k2pq3rstuvwxyz234567abcdef";
let root: Root;
let box: HTMLElement;
let answers: Response[];
let sent: { method: string; path: string; body: unknown }[];

const reads = {
  client: { read: () => new Promise(() => {}) },
  settle: () => false, undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => "FAILED",
} as unknown as Reads;
const json = (status: number, type: string, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": type, "Bronzeward-Epoch": EPOCH } });

const writes = () => {
  const w = new Writes(() => "https://idp.invalid SYNTH-sub-1", async () => {});
  w.client = new Client({
    token: () => "SYNTH-token",
    fetch: (async (url: RequestInfo | URL, init?: RequestInit) => {
      const path = String(url).replace("/api/v1", "");
      if (path === "/identity") return json(200, "application/json", { mode: "normal" });
      sent.push({ method: init?.method ?? "GET", path, body: init?.body === undefined ? undefined : JSON.parse(String(init.body)) });
      return answers.shift() ?? json(500, "application/problem+json", {});
    }) as typeof fetch,
  });
  return w;
};

const mount = () =>
  act(async () => {
    root.render(h(WritesProvider, { value: writes() }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: reads }, h(HideCopy, { id: IBR, hidden: null })))));
  });
const press = (reason: string) =>
  act(async () => {
    const input = box.querySelector("input")!;
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, reason);
    input.dispatchEvent(new Event("input", { bubbles: true }));
    const button = [...box.querySelectorAll("button")].find((b) => b.textContent === "Hide this copy");
    expect(button, "the form's one button, Hide this copy").toBeDefined();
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

describe("the hide's form", () => {
  test("one press sends the reason, and there is nothing to type back", async () => {
    answers = [json(201, "application/json", { revision: IBR, reason: "found a token", principal: "idn_a", principalKind: "human", role: "warden", act: "act_k2pq3rstuvwxyz234567abcdef", epoch: EPOCH, at: "2026-11-30T21:00:00Z" })];
    await mount();
    expect(box.querySelectorAll("input")).toHaveLength(1);
    await press("found a token");
    expect(sent).toEqual([{ method: "POST", path: `/import-base-revisions/${IBR}/hides`, body: { reason: "found a token" } }]);
  });

  test("a blank reason sends nothing and says why", async () => {
    await mount();
    await press("   ");
    expect(sent).toEqual([]);
    expect(box.querySelector('[data-testid="hide-input"]')?.textContent).toBeTruthy();
  });

  test("a copy already hidden is refused in its words", async () => {
    answers = [json(409, "application/problem+json", { type: "urn:bronzeward:problem:conflict", title: "Conflict", status: 409, rule: "already-hidden" })];
    await mount();
    await press("found a token");
    expect(box.querySelector('[data-testid="hide-answer"]')?.textContent).toContain("This copy is already hidden, so nothing changed.");
  });
});
