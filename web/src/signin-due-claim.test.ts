// @vitest-environment happy-dom
// While the page is held for the sign-in (client contracts §9.3 item 1, ginsys/bronzeward#1247) the
// claim's own clock drops no editor either: the expiry check needs no request, so holding the
// requests alone would not keep a typed mark. A mounted claim with a fake client; synthetic values.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test } from "vitest";
import { Claim } from "./claim.tsx";
import { unsaved, WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const END = Date.parse("2026-11-01T08:00:00Z");
const b = { id: "ing_k2pq3rstuvwxyz234567abcdef", state: "paused", mode: "encrypted", leaseUntil: "2026-11-01T07:00:00Z", expiresAt: new Date(END).toISOString(), ownerGeneration: 1 } as never;

let box: HTMLDivElement;
let root: Root;
const reads = { client: { read: async () => ({ kind: "ok", data: { document: "version: v1alpha1\nmachine:\n  token: SYNTH-token\n" } }) }, settle: (res: unknown, set: (r: unknown) => void) => (set(res), true), undropped: () => () => true, failure: () => null, go: () => {} } as unknown as Reads;
const mount = (now: number, due: boolean) =>
  act(async () => root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false, due } }, h(ReadsProvider, { value: reads }, h(Claim, { b, again: () => {}, now }))))));
const button = (label: string) => [...box.querySelectorAll("button")].find((x) => x.textContent === label);

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
});
afterEach(async () => {
  unsaved.clear();
  await act(async () => root.unmount());
  box.remove();
});

// The review is open, and the page is then rendered past the claim's expiry.
async function openReview() {
  await mount(END - 60_000, false);
  await act(async () => button("Review import")!.click());
  expect(box.querySelector('[data-testid="review-text"]')).not.toBeNull();
}

test("held for the sign-in, a claim that passes its expiry keeps the open review and its marks list", async () => {
  await openReview();
  await mount(END - 30_000, true);
  const marks = [...box.querySelectorAll("textarea")].find((a) => !a.readOnly)!;
  await mount(END + 60_000, true);
  expect(box.querySelector('[data-testid="review-text"]')).not.toBeNull();
  expect([...box.querySelectorAll("textarea")].includes(marks)).toBe(true);
});

// The positive control: the same renders with nothing held drop the review, as before.
test("not held, the review goes once the claim passes its expiry", async () => {
  await openReview();
  await mount(END + 60_000, false);
  expect(box.querySelector('[data-testid="review-text"]')).toBeNull();
});
