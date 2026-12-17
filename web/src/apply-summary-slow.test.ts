// @vitest-environment happy-dom
// ginsys/bronzeward#1352: the apply page's summary reads the positions itself. A round of the page's reads is over only when
// the summary's reads have answered too, so a summary read slower than the wait between rounds is never superseded by the
// next round, and the summary does not stay at its last complete round (here: none) for as long as the machines wait.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { ApplyForm } from "./apply.tsx";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const REL = "rel_r";
const A = "mch_a";
const B = "mch_b";
const T0 = "2026-11-22T08:00:00Z";
const machine = (id: string, name: string) => ({ id, cluster: "cls_c", name, role: "worker", platform: "metal", desired: REL, applied: null, pendingConvergence: true, formOnly: false, frozen: false, openDrift: null });
const position = (id: string, name: string, plan: string, step: string) => ({
  machine: machine(id, name), ingestion: null, draft: null, operation: null, rolloutHeldBy: null, step,
  plan: { id: plan, state: step === "awaiting-approval" ? "proposed" : "approved", operation: "apply-config", release: REL, approvalCurrent: step === "awaiting-approval" ? null : true, createdAt: T0, expiresAt: "2026-11-23T08:00:00Z" },
});
const plan = (id: string, m: string) => ({ id, machine: m, release: REL, operation: "apply-config", createdBy: { principal: "prn_x", role: "publisher" }, createdAt: T0, evidence: { diff: null, validation: null, dryRun: null, baseline: null } });
const release = { id: REL, sources: [], machines: [{ machine: A }, { machine: B }] };
const SLOW = 7000;

describe("the apply summary with a slow position read", () => {
  let box: HTMLDivElement;
  let root: Root;
  beforeEach(() => {
    vi.useFakeTimers();
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    box.remove();
    vi.useRealTimers();
  });

  test("is drawn although its read takes longer than the wait between rounds", async () => {
    const served: Record<string, unknown> = {
      [`/machines/${A}`]: machine(A, "ash"), [`/machines/${B}`]: machine(B, "birch"),
      [`/machines/${A}/position`]: position(A, "ash", "pln_a", "awaiting-approval"), [`/machines/${B}/position`]: position(B, "birch", "pln_b", "awaiting-approval"),
      "/plans/pln_a": plan("pln_a", A), "/plans/pln_b": plan("pln_b", B),
    };
    let slow = false;
    const reads = {
      client: {
        read: vi.fn(async (path: string) => {
          // The summary's own reads come from usePositions (cluster-page.tsx); the rows' come from the list reads.
          if (slow && path.endsWith("/position") && /cluster-page\.tsx/.test(new Error().stack ?? "")) await new Promise((r) => setTimeout(r, SLOW));
          return path in served ? { kind: "ok", data: structuredClone(served[path]), etag: '"1"' } : { kind: "refused", status: 404, problem: null };
        }),
      },
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true),
      undropped: () => () => true,
      view: "", again: 0, regained: 0, go: () => {}, failure: () => null,
    } as unknown as Reads;
    const writes = new Writes(() => "p");
    vi.spyOn(writes, "submit").mockImplementation(async (w) => {
      served[`/machines/${A}/position`] = position(A, "ash", "pln_a", "awaiting-dispatch");
      served[`/machines/${B}/position`] = position(B, "birch", "pln_b", "awaiting-dispatch");
      slow = true;
      w.outcome = { kind: "done", status: 201, data: { id: "apr_1" }, replayed: false };
      return w.outcome;
    });
    const advance = (ms: number) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));
    await act(async () =>
      root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: reads }, h(ApplyForm, { release: REL, r: release as never }))))),
    );
    await advance(100);
    const row = (m: string) => box.querySelector(`[data-testid="apply-row"][data-machine="${m}"]`)!;
    for (const m of [A, B]) await act(async () => void row(m).querySelector<HTMLInputElement>("input[type=checkbox]")!.click());
    await advance(100);
    await act(async () => void [...box.querySelectorAll("button")].find((b) => b.textContent === "Apply")!.click());
    for (let i = 0; i < 30; i++) await advance(1000);
    expect(box.querySelector('[data-testid="apply-summary"]')?.textContent).toBe("2 waiting (ash, birch).");
  });
});
