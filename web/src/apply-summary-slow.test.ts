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

const setup = (delay = SLOW) => {
  const served: Record<string, unknown> = {
    [`/machines/${A}`]: machine(A, "ash"), [`/machines/${B}`]: machine(B, "birch"),
    [`/machines/${A}/position`]: position(A, "ash", "pln_a", "awaiting-approval"), [`/machines/${B}/position`]: position(B, "birch", "pln_b", "awaiting-approval"),
    "/plans/pln_a": plan("pln_a", A), "/plans/pln_b": plan("pln_b", B),
  };
  // `held`: the summary's reads that were held back (the tests assert there were some, or they would prove nothing); `rows`: the rows' own position reads.
  const seen = { slow: false, held: 0, rows: 0 };
  const reads = {
    client: {
      read: vi.fn(async (path: string) => {
        if (seen.slow && path.endsWith("/position")) {
          // The summary's own reads come from usePositions (cluster-page.tsx); the rows' come from the list reads.
          if (/cluster-page\.tsx/.test(new Error().stack ?? "")) {
            seen.held++;
            if (delay > 0) await new Promise((r) => setTimeout(r, delay));
          } else seen.rows++;
        }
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
    seen.slow = true;
    w.outcome = { kind: "done", status: 201, data: { id: "apr_1" }, replayed: false };
    return w.outcome;
  });
  return { reads, writes, seen };
};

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

  const start = async (s: ReturnType<typeof setup>) => {
    await act(async () =>
      root.render(h(WritesProvider, { value: s.writes }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: s.reads }, h(ApplyForm, { release: REL, r: release as never }))))),
    );
    await advance(100);
    for (const m of [A, B]) await act(async () => void row(m).querySelector<HTMLInputElement>("input[type=checkbox]")!.click());
    await advance(100);
    await act(async () => void [...box.querySelectorAll("button")].find((b) => b.textContent === "Apply")!.click());
  };
  const advance = (ms: number) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));
  const row = (m: string) => box.querySelector(`[data-testid="apply-row"][data-machine="${m}"]`)!;
  const summary = () => box.querySelector('[data-testid="apply-summary"]')?.textContent;

  test("is drawn although its read takes longer than the wait between rounds", async () => {
    const s = setup();
    await start(s);
    // The first summary reads take longer than the wait between rounds: they are held, and the summary is not drawn meanwhile.
    await advance(3000);
    expect(s.seen.held).toBeGreaterThan(0);
    expect(summary()).toBeUndefined();
    for (let i = 0; i < 30; i++) await advance(1000);
    expect(summary()).toBe("2 waiting (ash, birch).");
  });

  // Changing the choice drops the summary and the reads it was still waiting for: the page goes on reading its rows.
  test("goes on reading the rows when the choice changes while a summary read is outstanding", async () => {
    const s = setup();
    await start(s);
    await advance(3000);
    expect(s.seen.held).toBeGreaterThan(0);
    await act(async () => void row(B).querySelector<HTMLInputElement>("input[type=checkbox]")!.click());
    const at = s.seen.rows;
    for (let i = 0; i < 20; i++) await advance(1000);
    // Two more rounds at least: each reads the position of each of the two machines once.
    expect(s.seen.rows - at).toBeGreaterThanOrEqual(4);
  });

  // A round that is over is counted once: a change of the choice during the wait for the next poll does not start that wait again.
  test("polls on its own schedule when the choice changes during the wait for the next poll", async () => {
    const s = setup(0);
    await start(s);
    let t = 0;
    let last = 0;
    let seenRows = 0;
    for (let i = 0; i < 30; i++) {
      await advance(100);
      t += 100;
      if (s.seen.rows > seenRows) (seenRows = s.seen.rows), (last = t);
    }
    // The first round is over and the page waits five seconds from its last read; three seconds in, the choice changes.
    expect(summary()).toBe("2 waiting (ash, birch).");
    expect(last).toBeLessThan(1000);
    await act(async () => void row(B).querySelector<HTMLInputElement>("input[type=checkbox]")!.click());
    const at = s.seen.rows;
    await advance(last + 5600 - t);
    expect(s.seen.rows).toBeGreaterThan(at);
  });
});
