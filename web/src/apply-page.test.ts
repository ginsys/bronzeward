// @vitest-environment happy-dom
// The apply page mounted (ginsys/bronzeward#1096): an approval the server refuses for one machine says so in that
// machine's row, with the server's answer and what to press next, and leaves the other machine's row as it was.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { LINES } from "./apply.ts";
import { ApplyForm } from "./apply.tsx";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { ShellContext } from "./shell.tsx";
import { type Write, Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const REL = "rel_r";
const A = "mch_a";
const B = "mch_b";
const T0 = "2026-11-22T08:00:00Z";
const machine = (id: string) => ({ id, cluster: "cls_c", name: id, role: "worker", platform: "metal", desired: REL, applied: null, pendingConvergence: true, formOnly: false, frozen: false, openDrift: null });
const position = (id: string, plan: string) => ({
  machine: machine(id), ingestion: null, draft: null, operation: null, rolloutHeldBy: null, step: "awaiting-approval",
  plan: { id: plan, state: "proposed", operation: "apply-config", release: REL, approvalCurrent: null, createdAt: T0, expiresAt: "2026-11-23T08:00:00Z" },
});
// The position of a machine whose plan is approved and waits for the controller.
const waiting = (id: string, plan: string) => ({ ...position(id, plan), step: "awaiting-dispatch" });
const plan = (id: string, m: string) => ({ id, machine: m, release: REL, operation: "apply-config", createdBy: { principal: "prn_x", role: "publisher" }, createdAt: T0, evidence: { diff: null, validation: null, dryRun: null, baseline: null } });
const release = { id: REL, sources: [], machines: [{ machine: A }, { machine: B }] };

describe("the apply page's refused approval", () => {
  let box: HTMLDivElement;
  let root: Root;
  beforeEach(() => {
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    box.remove();
  });

  test("the refused machine says nothing was approved and what to press, and the other machine's row is unchanged", async () => {
    const served: Record<string, unknown> = {
      [`/machines/${A}`]: machine(A), [`/machines/${B}`]: machine(B),
      [`/machines/${A}/position`]: position(A, "pln_a"), [`/machines/${B}/position`]: position(B, "pln_b"),
      "/plans/pln_a": plan("pln_a", A), "/plans/pln_b": plan("pln_b", B),
    };
    const reads = {
      client: { read: vi.fn(async (path: string) => (path in served ? { kind: "ok", data: served[path], etag: '"1"' } : { kind: "refused", status: 404, problem: null })) },
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true),
      undropped: () => () => true,
      view: "", again: 0, regained: 0, go: () => {}, failure: () => null,
    } as unknown as Reads;
    const writes = new Writes(() => "p");
    const sent: string[] = [];
    vi.spyOn(writes, "submit").mockImplementation(async (w) => {
      sent.push(w.spec.path);
      w.outcome = w.spec.path === "/plans/pln_a/approvals" ? { kind: "refused", status: 409, problem: { type: "urn:bronzeward:problem:conflict", title: "Conflict", status: 409, detail: "the plan changed", instance: "req-1" }, replayed: false } : { kind: "done", status: 201, data: { id: "apr_1" }, replayed: false };
      return w.outcome;
    });
    const settled = () => act(async () => void (await new Promise((r) => setTimeout(r, 40))));
    await act(async () =>
      root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: reads }, h(ApplyForm, { release: REL, r: release as never }))))),
    );
    await settled();
    const row = (m: string) => box.querySelector(`[data-testid="apply-row"][data-machine="${m}"]`)!;
    for (const m of [A, B]) await act(async () => void row(m).querySelector<HTMLInputElement>("input[type=checkbox]")!.click());
    await settled();
    const before = row(B).textContent;
    await act(async () => void [...box.querySelectorAll("button")].find((b) => b.textContent === "Apply")!.click());
    await settled();
    expect(sent).toEqual(["/plans/pln_a/approvals", "/plans/pln_b/approvals", "/plans/pln_b/apply-starts"]);
    expect(row(A).textContent).toContain("This is in a state that does not allow the change.");
    expect(row(A).textContent).toContain(LINES.afterRefusal);
    expect(row(A).textContent).toContain("Press Show apply");
    expect(row(B).textContent).not.toContain("Nothing was approved for this machine.");
    expect(row(B).textContent).toBe(before);
  });

  test("after Apply the page says how many are applied and how many wait, each with a link to the machine", async () => {
    const served: Record<string, unknown> = {
      [`/machines/${A}`]: { ...machine(A), name: "ash" }, [`/machines/${B}`]: { ...machine(B), name: "birch" },
      [`/machines/${A}/position`]: position(A, "pln_a"), [`/machines/${B}/position`]: position(B, "pln_b"),
      "/plans/pln_a": plan("pln_a", A), "/plans/pln_b": plan("pln_b", B),
    };
    const reads = {
      client: { read: vi.fn(async (path: string) => (path in served ? { kind: "ok", data: served[path], etag: '"1"' } : { kind: "refused", status: 404, problem: null })) },
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true),
      undropped: () => () => true,
      view: "", again: 0, regained: 0, go: () => {}, failure: () => null,
    } as unknown as Reads;
    const writes = new Writes(() => "p");
    vi.spyOn(writes, "submit").mockImplementation(async (w) => {
      // The approvals land: the first machine is applied by the time it is read again, the second still waits.
      served[`/machines/${A}/position`] = { ...position(A, "pln_a"), step: "no-step", plan: null, machine: { ...machine(A), applied: { release: REL }, pendingConvergence: false } };
      served[`/machines/${B}/position`] = waiting(B, "pln_b");
      w.outcome = { kind: "done", status: 201, data: { id: "apr_1" }, replayed: false };
      return w.outcome;
    });
    const settled = () => act(async () => void (await new Promise((r) => setTimeout(r, 40))));
    await act(async () =>
      root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: reads }, h(ApplyForm, { release: REL, r: release as never }))))),
    );
    await settled();
    const row = (m: string) => box.querySelector(`[data-testid="apply-row"][data-machine="${m}"]`)!;
    for (const m of [A, B]) await act(async () => void row(m).querySelector<HTMLInputElement>("input[type=checkbox]")!.click());
    await settled();
    const summary = () => box.querySelector('[data-testid="apply-summary"]');
    expect(summary()).toBeNull();
    await act(async () => void [...box.querySelectorAll("button")].find((b) => b.textContent === "Apply")!.click());
    await settled();
    await settled();
    expect(summary()?.textContent).toBe("1 applied (ash), 1 waiting (birch).");
    expect([...summary()!.querySelectorAll("a")].map((a) => a.getAttribute("href"))).toEqual([`/machines/${A}`, `/machines/${B}`]);
  });
  test("the summary counts every chosen machine, and says nothing until each was read after the press", async () => {
    const applied = (id: string) => ({ ...position(id, "pln_a"), step: "no-step", plan: null, machine: { ...machine(id), applied: { release: REL }, pendingConvergence: false } });
    const served: Record<string, unknown> = {
      [`/machines/${A}`]: { ...machine(A), name: "ash" }, [`/machines/${B}`]: { ...machine(B), name: "birch" },
      [`/machines/${A}/position`]: applied(A), [`/machines/${B}/position`]: position(B, "pln_b"), "/plans/pln_b": plan("pln_b", B),
    };
    const held: (() => void)[] = [];
    let holding = false;
    const reads = {
      client: {
        read: vi.fn(async (path: string) => {
          if (holding && path === `/machines/${B}/position`) await new Promise<void>((r) => held.push(r));
          // A new object for each read, as the client parses each answer.
          return path in served ? { kind: "ok", data: structuredClone(served[path]), etag: '"1"' } : { kind: "refused", status: 404, problem: null };
        }),
      },
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true),
      undropped: () => () => true,
      view: "", again: 0, regained: 0, go: () => {}, failure: () => null,
    } as unknown as Reads;
    const writes = new Writes(() => "p");
    vi.spyOn(writes, "submit").mockImplementation(async (w) => {
      served[`/machines/${B}/position`] = waiting(B, "pln_b");
      holding = true;
      w.outcome = { kind: "done", status: 201, data: { id: "apr_1" }, replayed: false };
      return w.outcome;
    });
    const settled = () => act(async () => void (await new Promise((r) => setTimeout(r, 40))));
    await act(async () =>
      root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: reads }, h(ApplyForm, { release: REL, r: release as never }))))),
    );
    await settled();
    const row = (m: string) => box.querySelector(`[data-testid="apply-row"][data-machine="${m}"]`)!;
    for (const m of [A, B]) await act(async () => void row(m).querySelector<HTMLInputElement>("input[type=checkbox]")!.click());
    await settled();
    await act(async () => void [...box.querySelectorAll("button")].find((b) => b.textContent === "Apply")!.click());
    await settled();
    const summary = () => box.querySelector('[data-testid="apply-summary"]')?.textContent;
    // The approval is in, the position read after it is not: no count rests on the reading from before.
    expect(summary()).toBeUndefined();
    holding = false;
    await act(async () => held.forEach((r) => r()));
    await settled();
    expect(summary()).toBe("1 applied (ash), 1 waiting (birch).");
  });

  // The second machine's position after the press is answered by `next`. With `early`, a read of it begun before the press is
  // held until the approval is being sent.
  const pressed = async (next: () => Promise<unknown>, early = false) => {
    const served: Record<string, unknown> = {
      [`/machines/${A}`]: { ...machine(A), name: "ash" }, [`/machines/${B}`]: { ...machine(B), name: "birch" },
      [`/machines/${A}/position`]: position(A, "pln_a"), [`/machines/${B}/position`]: position(B, "pln_b"),
      "/plans/pln_a": plan("pln_a", A), "/plans/pln_b": plan("pln_b", B),
    };
    let later: (() => Promise<unknown>) | undefined;
    const reads = {
      client: {
        read: vi.fn(async (path: string) => {
          if (path === `/machines/${B}/position` && later !== undefined) return later();
          return path in served ? { kind: "ok", data: structuredClone(served[path]), etag: '"1"' } : { kind: "refused", status: 404, problem: null };
        }),
      },
      // As the shell settles: a read without answer keeps what is shown where `held` says something is.
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean, held?: () => boolean) => (((res as { kind: string }).kind !== "transport" || held?.() !== true) && live() && set(res), false),
      undropped: () => () => true,
      view: "", again: 0, regained: 0, go: () => {}, failure: () => null,
    } as unknown as Reads;
    const writes = new Writes(() => "p");
    let answerEarly: (() => void) | undefined;
    vi.spyOn(writes, "submit").mockImplementation(async (w) => {
      if (answerEarly !== undefined) {
        answerEarly();
        answerEarly = undefined;
        await new Promise((r) => setTimeout(r, 30));
      }
      served[`/machines/${A}/position`] = waiting(A, "pln_a");
      served[`/machines/${B}/position`] = waiting(B, "pln_b");
      later = next;
      w.outcome = { kind: "done", status: 201, data: { id: "apr_1" }, replayed: false };
      return w.outcome;
    });
    const settled = () => act(async () => void (await new Promise((r) => setTimeout(r, 40))));
    const draw = (again: number) => act(async () =>
      root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: { ...reads, again } }, h(ApplyForm, { release: REL, r: release as never }))))),
    );
    await draw(0);
    await settled();
    const row = (m: string) => box.querySelector(`[data-testid="apply-row"][data-machine="${m}"]`)!;
    for (const m of [A, B]) await act(async () => void row(m).querySelector<HTMLInputElement>("input[type=checkbox]")!.click());
    await settled();
    if (early) {
      later = () => new Promise<unknown>((r) => (answerEarly = () => ((later = undefined), r({ kind: "ok", data: structuredClone(position(B, "pln_b")) }))));
      await draw(1);
      await settled();
    }
    await act(async () => void [...box.querySelectorAll("button")].find((b) => b.textContent === "Apply")!.click());
    await settled();
    await settled();
    return { summary: () => box.querySelector('[data-testid="apply-summary"]')?.textContent, settled };
  };
  test("a machine whose read after the press gets no answer is counted as not read", async () => {
    const { summary } = await pressed(async () => ({ kind: "transport" }));
    expect(summary()).toBe("1 waiting (ash), 1 not read (birch).");
  });
  test("a read begun before the approvals landed does not count, though its answer is a new one", async () => {
    const answers: (() => void)[] = [];
    const { summary, settled } = await pressed(() => new Promise<unknown>((r) => answers.push(() => r({ kind: "ok", data: structuredClone(waiting(B, "pln_b")) }))), true);
    // The early answer holds the plan as it was before the approval: it is no count of anything.
    expect(summary()).toBeUndefined();
    await act(async () => answers.forEach((r) => r()));
    await settled();
    expect(summary()).toBe("2 waiting (ash, birch).");
  });

  test("a read after the press that gets no answer is not read, also where an earlier one was answered during the press", async () => {
    const { summary } = await pressed(async () => ({ kind: "transport" }), true);
    expect(summary()).toBe("1 waiting (ash), 1 not read (birch).");
  });

  // The person leaves the page while a plan is being made: the request is answered after the page is gone, and the
  // plan, which this page made and nobody saw, is cancelled by that answer. The plan a publisher prepared for B is not.
  test("a plan whose creation is answered after the person left the page is cancelled", async () => {
    const served: Record<string, unknown> = {
      [`/machines/${A}`]: machine(A), [`/machines/${B}`]: machine(B),
      [`/machines/${A}/position`]: { ...position(A, "pln_x"), step: "needs-plan", plan: null }, [`/machines/${B}/position`]: position(B, "pln_b"),
      "/plans/pln_b": plan("pln_b", B),
    };
    const reads = {
      client: { read: vi.fn(async (path: string) => (path in served ? { kind: "ok", data: served[path], etag: '"1"' } : { kind: "refused", status: 404, problem: null })) },
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true),
      undropped: () => () => true,
      view: "", again: 0, regained: 0, go: () => {}, failure: () => null,
    } as unknown as Reads;
    const writes = new Writes(() => "p");
    const sent: string[] = [];
    let answer: () => void = () => {};
    const gate = new Promise<void>((r) => (answer = r));
    vi.spyOn(writes, "submit").mockImplementation(async (w) => {
      sent.push(w.spec.path);
      if (w.spec.path === "/plans") await gate;
      w.outcome = { kind: "done", status: 201, data: { id: "pln_new" }, replayed: false };
      return w.outcome;
    });
    const settled = () => act(async () => void (await new Promise((r) => setTimeout(r, 40))));
    await act(async () =>
      root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: reads }, h(ApplyForm, { release: REL, r: release as never }))))),
    );
    await settled();
    const row = (m: string) => box.querySelector(`[data-testid="apply-row"][data-machine="${m}"]`)!;
    for (const m of [A, B]) await act(async () => void row(m).querySelector<HTMLInputElement>("input[type=checkbox]")!.click());
    await settled();
    await act(async () => void [...box.querySelectorAll("button")].find((b) => b.textContent === "Show apply")!.click());
    await settled();
    expect(sent).toEqual(["/plans"]);
    await act(async () => root.unmount());
    answer();
    await new Promise((r) => setTimeout(r, 40));
    expect(sent).toEqual(["/plans", "/plans/pln_new/cancellations"]);
  });
});

// The page mounted over a served world: `served` answers reads, `answer` decides each write's outcome, `sent` lists the writes.
// `slow.ms` delays every machine position read; `calls` counts the reads of each path; `dismiss` closes the unknown
// writes (their notices dismissed) and `open` is what `writes.open` answers (the mocked submit does not track it);
// `fake` runs the page under fake timers, which `settled` then advances.
function mount(served: Record<string, unknown>, answer: (path: string) => unknown, fake = false) {
  const box = document.createElement("div");
  document.body.append(box);
  const root = createRoot(box);
  const slow = { ms: 0 };
  const slowWrite = { ms: 0 };
  const calls: Record<string, number> = {};
  const reads = {
    client: { read: vi.fn(async (path: string) => {
      calls[path] = (calls[path] ?? 0) + 1;
      if (slow.ms > 0 && path.endsWith("/position")) await new Promise((r) => setTimeout(r, slow.ms));
      return path in served ? { kind: "ok", data: served[path], etag: '"1"' } : { kind: "refused", status: 404, problem: null };
    }) },
    settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true),
    undropped: () => () => true,
    view: "", again: 0, regained: 0, go: () => {}, failure: () => null,
  } as unknown as Reads;
  const writes = new Writes(() => "p");
  const sent: string[] = [];
  const all: Write[] = [];
  const closed = new Set<Write>();
  const wire = (x: Writes) => {
    vi.spyOn(x, "submit").mockImplementation(async (w) => {
      if (slowWrite.ms > 0) await new Promise((r) => setTimeout(r, slowWrite.ms));
      sent.push(w.spec.path);
      all.push(w);
      w.outcome = answer(w.spec.path) as never;
      return w.outcome;
    });
    vi.spyOn(x, "open", "get").mockImplementation(() => all.filter((w) => w.outcome?.kind === "unknown" && !closed.has(w)));
  };
  wire(writes);
  const dismiss = () => all.forEach((w) => closed.add(w));
  const settled = () => act(async () => void (fake ? await vi.advanceTimersByTimeAsync(40) : await new Promise((r) => setTimeout(r, 40))));
  const elapse = (ms: number) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));
  const row = (m: string) => box.querySelector(`[data-testid="apply-row"][data-machine="${m}"]`)!;
  const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label)!;
  const off = (label: string) => button(label).hasAttribute("disabled") || button(label).getAttribute("aria-disabled") === "true";
  const render = async (w: Writes, again = 0) => {
    if (w !== writes) wire(w);
    await act(async () =>
      root.render(h(WritesProvider, { value: w }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: { ...reads, again } }, h(ApplyForm, { release: REL, r: release as never }))))),
    );
    await settled();
  };
  const choose = async (m: string) => {
    await act(async () => void row(m).querySelector<HTMLInputElement>("input[type=checkbox]")!.click());
    await settled();
  };
  const press = async (label: string) => {
    await act(async () => void button(label).click());
    await settled();
  };
  const stop = async () => {
    await act(async () => root.unmount());
    box.remove();
  };
  const start = () => render(writes);
  return { sent, row, button, off, start, render, writes, choose, press, stop, settled, elapse, slow, slowWrite, calls, dismiss, box, all };
}
const done = (data: unknown) => ({ kind: "done", status: 201, data, replayed: false });
const served2 = (over: Record<string, unknown> = {}): Record<string, unknown> => ({
  [`/machines/${A}`]: machine(A), [`/machines/${B}`]: machine(B),
  [`/machines/${A}/position`]: position(A, "pln_a"), [`/machines/${B}/position`]: position(B, "pln_b"),
  "/plans/pln_a": plan("pln_a", A), "/plans/pln_b": plan("pln_b", B),
  ...over,
});

describe("the apply page's plans and approvals", () => {
  test("Apply stays off while a plan's change could not be read", async () => {
    const served = served2();
    delete served["/plans/pln_a"];
    const p = mount(served, () => done({ id: "apr_1" }));
    await p.start();
    await p.choose(A);
    expect(p.box.querySelector('[data-testid="apply-unread"]')).not.toBeNull();
    expect(p.button("Apply").hasAttribute("disabled") || p.button("Apply").getAttribute("aria-disabled") === "true").toBe(true);
    await p.stop();
  });

  test("a machine no longer chosen has its plan cancelled, and the plan of a machine still chosen is kept", async () => {
    const none = (m: string) => ({ ...position(m, "x"), step: "needs-plan", plan: null });
    let n = 0;
    const p = mount(served2({ [`/machines/${A}/position`]: none(A), [`/machines/${B}/position`]: none(B) }), (path) => (path === "/plans" ? done({ id: `pln_made${++n}` }) : done({})));
    await p.start();
    await p.choose(A);
    await p.choose(B);
    await p.press("Show apply");
    expect(p.sent).toEqual(["/plans", "/plans"]);
    await p.choose(A);
    // The plan made for A (the first) is cancelled and the one made for B stays.
    expect(p.sent).toEqual(["/plans", "/plans", "/plans/pln_made1/cancellations"]);
    await p.stop();
  });

  test("a plan Apply was pressed for is never cancelled, when the choice changes or the person leaves", async () => {
    const p = mount(served2(), (path) => done(path.endsWith("/approvals") ? { id: "apr_1" } : {}));
    await p.start();
    await p.choose(A);
    await p.choose(B);
    await p.press("Apply");
    expect(p.sent).toEqual(["/plans/pln_a/approvals", "/plans/pln_a/apply-starts", "/plans/pln_b/approvals", "/plans/pln_b/apply-starts"]);
    await p.stop();
    expect(p.sent.filter((s) => s.endsWith("/cancellations"))).toEqual([]);
  });

  test("a plan approved and not started is only started by Apply", async () => {
    const toStart = { ...position(A, "pln_a"), step: "awaiting-apply" };
    const p = mount(served2({ [`/machines/${A}/position`]: toStart }), () => done({ id: "apr_1" }));
    await p.start();
    await p.choose(A);
    expect(p.row(A).getAttribute("data-state")).toBe("to-start");
    expect(p.row(A).textContent).toContain(LINES.toStart);
    await p.press("Apply");
    expect(p.sent).toEqual(["/plans/pln_a/apply-starts"]);
    await p.stop();
  });

  // A diff a hide withholds (persistence and API §3.2.1) names the hide, not redaction, and keeps Apply off.
  test("a hidden change says a warden hid it", async () => {
    const hidden = { ...plan("pln_a", A), evidence: { diff: { withheld: true, hidden: true, from: "rel_x", to: REL, unified: "", fromFormOnly: false }, validation: null, dryRun: null, baseline: null } };
    const p = mount(served2({ "/plans/pln_a": hidden }), () => done({ id: "apr_1" }));
    await p.start();
    await p.choose(A);
    expect(p.off("Apply")).toBe(true);
    const note = p.box.querySelector('[data-testid="apply-withheld"]')!;
    expect(note.textContent).toContain("A warden hid a stored copy it was compiled from. The value is still stored: rotate it.");
    expect(note.textContent).not.toContain("could not be redacted");
    expect(note.textContent).toContain("or ask a warden to apply it. Open the plan");
    await p.stop();
  });

  // The server withholds a plan's diff when a configuration cannot be redacted or compared: the page says so beside the
  // plan, names where to go, and keeps Apply off; a plan whose change is shown leaves Apply on.
  test("Apply stays off while a plan's change is withheld, with the way to the plan, and is on when it is shown", async () => {
    const withheld = { ...plan("pln_a", A), evidence: { diff: { withheld: true, from: "rel_x", to: REL, unified: "", fromFormOnly: false }, validation: null, dryRun: null, baseline: null } };
    const p = mount(served2({ "/plans/pln_a": withheld }), () => done({ id: "apr_1" }));
    await p.start();
    await p.choose(A);
    expect(p.off("Apply")).toBe(true);
    expect(p.box.querySelector('[data-testid="apply-unread"]')).toBeNull();
    const note = p.box.querySelector('[data-testid="apply-withheld"]')!;
    expect(note.textContent).toContain("cannot be shown: either the configuration could not be redacted");
    expect(note.textContent).toContain("if it is not wanted. Open the plan");
    expect([...note.querySelectorAll("a")].find((a) => a.textContent === "Open the plan")?.getAttribute("href")).toContain("/plans/pln_a");
    await p.choose(B);
    expect(p.off("Apply")).toBe(true);
    await p.choose(A);
    expect(p.box.querySelector('[data-testid="apply-withheld"]')).toBeNull();
    expect(p.off("Apply")).toBe(false);
    await p.stop();
  });

  // An adopted machine whose first apply has not converged runs the node's own text, which the server cannot compare with
  // a release: the page says what the person waits for, and every other withheld change keeps the two causes
  // (ginsys/bronzeward#1352).
  test("a withheld change on an adopted machine before its first apply says it waits for that apply, and Apply stays off", async () => {
    const adopted = { ...machine(A), applied: { release: "rel_x", source: "adoption", importBase: null } };
    const withheld = { ...plan("pln_a", A), evidence: { diff: { withheld: true, from: "rel_x", to: REL, unified: "", fromFormOnly: false }, validation: null, dryRun: null, baseline: null } };
    const p = mount(served2({ [`/machines/${A}`]: adopted, [`/machines/${A}/position`]: { ...position(A, "pln_a"), machine: adopted }, "/plans/pln_a": withheld }), () => done({ id: "apr_1" }));
    await p.start();
    await p.choose(A);
    expect(p.off("Apply")).toBe(true);
    const note = p.box.querySelector('[data-testid="apply-withheld"]')!;
    expect(note.textContent).toContain("the change of its plan cannot be shown: this machine still runs the configuration read from the node, and later changes may be shown once its first apply has converged.");
    expect(note.textContent).not.toContain("could not be redacted");
    expect(note.textContent).toContain("Open the plan to read what it records and approve or start it there, or untick this machine.");
    expect([...note.querySelectorAll("a")].find((a) => a.textContent === "Open the plan")?.getAttribute("href")).toContain("/plans/pln_a");
    await p.stop();
  });

  // The same adopted machine and withheld change, but the plan reverts an open change on it: the node no longer runs what was read
  // from it, so the page keeps the two causes.
  test("a withheld change of a plan bound to a drift record keeps the two causes, also on an adopted machine", async () => {
    const adopted = { ...machine(A), applied: { release: "rel_x", source: "adoption", importBase: null } };
    const withheld = { ...plan("pln_a", A), driftRecord: 7, evidence: { diff: { withheld: true, from: "rel_x", to: REL, unified: "", fromFormOnly: false }, validation: null, dryRun: null, baseline: null } };
    const p = mount(served2({ [`/machines/${A}`]: adopted, [`/machines/${A}/position`]: { ...position(A, "pln_a"), machine: adopted }, "/plans/pln_a": withheld }), () => done({ id: "apr_1" }));
    await p.start();
    await p.choose(A);
    const note = p.box.querySelector('[data-testid="apply-withheld"]')!;
    expect(note.textContent).toContain("cannot be shown: either the configuration could not be redacted");
    expect(note.textContent).not.toContain("first apply");
    await p.stop();
  });

  // The server names the cause of a withheld change (API revision 38, ginsys/bronzeward#1455): the page says that cause and no
  // other, from the plan alone, so the same plan reads the same on a machine that is not adopted.
  test.each([
    ["no-redacted-form", "cannot be shown: no redacted form exists of one of the two releases. Nothing will make it readable."],
    ["unpairable", "cannot be shown: one of the two configurations does not parse or holds an alias, so they cannot be compared. Nothing will make it readable."],
    ["pending-convergence", "cannot be shown: this machine still runs the configuration read from the node, and later changes may be shown once its first apply has converged."],
  ])("a withheld change the server names as %s says that cause, and Apply stays off", async (reason, words) => {
    const withheld = { ...plan("pln_a", A), evidence: { diff: { withheld: true, withheldReason: reason, from: "rel_x", to: REL, unified: "", fromFormOnly: false }, validation: null, dryRun: null, baseline: null } };
    const p = mount(served2({ "/plans/pln_a": withheld }), () => done({ id: "apr_1" }));
    await p.start();
    await p.choose(A);
    expect(p.off("Apply")).toBe(true);
    const note = p.box.querySelector('[data-testid="apply-withheld"]')!;
    expect(note.textContent).toContain(`the change of its plan ${words} Apply stays off while this plan is listed. Open the plan to read what it records and approve or start it there, or untick this machine.`);
    // The other causes' words, and the guess that named two, are not said.
    expect(note.textContent).not.toContain("could not be redacted");
    expect(note.textContent).not.toContain("a warden hid");
    for (const other of ["no redacted form exists", "does not parse", "first apply has converged"].filter((x) => !words.includes(x))) expect(note.textContent).not.toContain(other);
    expect([...note.querySelectorAll("a")].find((a) => a.textContent === "Open the plan")?.getAttribute("href")).toContain("/plans/pln_a");
    await p.stop();
  });
  test("a withheld change the server names as hidden keeps the hidden words", async () => {
    const hidden = { ...plan("pln_a", A), evidence: { diff: { withheld: true, hidden: true, withheldReason: "hidden", from: "rel_x", to: REL, unified: "", fromFormOnly: false }, validation: null, dryRun: null, baseline: null } };
    const p = mount(served2({ "/plans/pln_a": hidden }), () => done({ id: "apr_1" }));
    await p.start();
    await p.choose(A);
    const note = p.box.querySelector('[data-testid="apply-withheld"]')!;
    expect(note.textContent).toContain("A warden hid a stored copy it was compiled from.");
    expect(note.textContent).not.toContain("no redacted form exists");
    await p.stop();
  });
  // A drift-bound plan is pending convergence because the machine drifted, which "its first apply" would misdescribe; a value
  // this client does not know claims nothing.
  test.each([
    ["pending-convergence", 7],
    ["a-cause-from-a-later-server", null],
  ])("a withheld change with reason %s that cannot name its cause keeps the general words", async (reason, driftRecord) => {
    const withheld = { ...plan("pln_a", A), driftRecord, evidence: { diff: { withheld: true, withheldReason: reason, from: "rel_x", to: REL, unified: "", fromFormOnly: false }, validation: null, dryRun: null, baseline: null } };
    const p = mount(served2({ "/plans/pln_a": withheld }), () => done({ id: "apr_1" }));
    await p.start();
    await p.choose(A);
    const note = p.box.querySelector('[data-testid="apply-withheld"]')!;
    expect(note.textContent).toContain("cannot be shown: either the configuration could not be redacted");
    expect(note.textContent).not.toContain("first apply");
    await p.stop();
  });

  // A plan bound to a drift record overwrites a configuration no reviewer has seen: the plan page says so, and the
  // page never approves it in a batch. It is handed over to the plan page like a withheld one.
  test("Apply stays off for a plan that overwrites a drifted configuration, with the way to the plan", async () => {
    const drifted = { ...plan("pln_a", A), driftRecord: 7, evidence: { diff: { withheld: false, from: "rel_x", to: REL, unified: "-a\n+b\n", fromFormOnly: false }, validation: null, dryRun: null, baseline: null } };
    const p = mount(served2({ "/plans/pln_a": drifted }), () => done({ id: "apr_1" }));
    await p.start();
    await p.choose(A);
    expect(p.off("Apply")).toBe(true);
    const note = p.box.querySelector('[data-testid="apply-drift"]')!;
    expect(note.textContent).toContain("overwrites the drifted configuration of this machine");
    expect(note.textContent).not.toContain("drift record");
    expect(note.textContent).toContain("no reviewer has seen");
    expect([...note.querySelectorAll("a")].find((a) => a.textContent === "Open the plan")?.getAttribute("href")).toContain("/plans/pln_a");
    await p.press("Apply");
    expect(p.sent).toEqual([]);
    await p.choose(A);
    await p.choose(B);
    expect(p.box.querySelector('[data-testid="apply-drift"]')).toBeNull();
    expect(p.off("Apply")).toBe(false);
    await p.stop();
  });

  // forms.tsx's rule: a new write starts only once the last one ended or its notice was dismissed.
  test("Show apply and Apply send nothing new while a write of the page has an unknown outcome", async () => {
    const none = (m: string) => ({ ...position(m, "x"), step: "needs-plan", plan: null });
    const p = mount(served2({ [`/machines/${A}/position`]: none(A) }), (path) => (path === "/plans" ? { kind: "unknown", why: "the connection was lost", problem: null } : done({ id: "apr_1" })));
    await p.start();
    await p.choose(A);
    expect(p.off("Show apply")).toBe(false);
    await p.press("Show apply");
    expect(p.sent).toEqual(["/plans"]);
    expect(p.box.querySelector('[data-testid="apply-held"]')).not.toBeNull();
    expect(p.off("Show apply")).toBe(true);
    await p.press("Show apply");
    expect(p.sent).toEqual(["/plans"]);
    // Its notice dismissed, the page is free to start a new write.
    p.dismiss();
    await p.choose(B);
    expect(p.box.querySelector('[data-testid="apply-held"]')).toBeNull();
    expect(p.off("Show apply")).toBe(false);
    await p.stop();
  });

  test("Apply and Show apply are off while an approval of the page has an unknown outcome", async () => {
    const p = mount(served2(), (path) => (path === "/plans/pln_a/approvals" ? { kind: "unknown", why: "the connection was lost", problem: null } : done({ id: "apr_1" })));
    await p.start();
    await p.choose(A);
    await p.press("Apply");
    expect(p.sent).toEqual(["/plans/pln_a/approvals"]);
    expect(p.off("Apply")).toBe(true);
    expect(p.off("Show apply")).toBe(true);
    await p.press("Apply");
    expect(p.sent).toEqual(["/plans/pln_a/approvals"]);
    await p.stop();
  });

  // A machine's line is read from its position and no other source (ginsys/bronzeward#1159, item 1): what a write of the
  // page says is a note about the press, drawn in the same row, and it is not the machine's state. The note stays while
  // the write has not succeeded; once the person repeats the approval and it is done, the note goes.
  test("a row's state is its position's while a write of the page has an unknown outcome, and the note goes once it is repeated", async () => {
    const p = mount(served2(), (path) => (path === "/plans/pln_a/approvals" ? { kind: "unknown", why: "the connection was lost", problem: null } : done({ id: "apr_1" })));
    await p.start();
    await p.choose(A);
    await p.press("Apply");
    expect(p.row(A).getAttribute("data-state")).toBe("ready");
    expect(p.row(A).textContent).toContain(LINES.ready);
    expect(p.row(A).querySelector('[data-testid="apply-note"]')).not.toBeNull();
    p.all[0]!.outcome = done({ id: "apr_1" }) as never;
    await p.render(p.writes);
    expect(p.row(A).getAttribute("data-state")).toBe("ready");
    expect(p.row(A).querySelector('[data-testid="apply-note"]')).toBeNull();
    await p.stop();
  });

  // One press approved and then started: however the start ends, the row still says the approval was recorded.
  test.each([
    ["refused", { kind: "refused", status: 409, problem: null, replayed: false }, LINES.approvedStartRefused],
    ["not saved", { kind: "not-done", why: "every attempt was answered 503, which commits nothing", problem: null }, LINES.approvedStartRefused],
    ["unknown", { kind: "unknown", why: "the connection was lost", problem: null }, LINES.approvedStartUnknown],
  ])("a start that ends %s after this press approved keeps the approval said", async (_, end, line) => {
    const p = mount(served2(), (path) => (path === "/plans/pln_a/apply-starts" ? end : done({ id: "apr_1" })));
    await p.start();
    await p.choose(A);
    await p.press("Apply");
    expect(p.sent).toEqual(["/plans/pln_a/approvals", "/plans/pln_a/apply-starts"]);
    expect(line).toContain("Your approval was recorded");
    expect(p.row(A).querySelector('[data-testid="apply-note"]')!.textContent).toContain(line);
    await p.stop();
  });

  test("a step in progress is a note beside the position's line, not the line", async () => {
    const p = mount(served2(), () => done({ id: "apr_1" }));
    await p.start();
    await p.choose(A);
    let release: () => void = () => {};
    const gate = new Promise<void>((r) => (release = r));
    vi.spyOn(p.writes, "submit").mockImplementation(async (w) => {
      await gate;
      w.outcome = done({ id: "apr_1" }) as never;
      return w.outcome;
    });
    await act(async () => void p.button("Apply").click());
    expect(p.row(A).getAttribute("data-state")).toBe("ready");
    expect(p.row(A).querySelector('[data-testid="apply-note"]')?.textContent).toContain(LINES.approving);
    release();
    await p.settled();
    await p.stop();
  });

  // The positions are re-read only while a machine waits to start, waits or applies, for ten minutes after a press of either button
  // (ginsys/bronzeward#1159, item 3). The decision is made on the round that has just answered, so a row that was
  // ready before the press and waits after it keeps the watch going.
  describe("the rows are read again only while a machine waits to start, waits or applies", () => {
    const path = `/machines/${A}/position`;
    const afterApproval = (served: Record<string, unknown>) => (p: string) => {
      if (p.endsWith("/approvals")) served[path] = waiting(A, "pln_a");
      return done({ id: "apr_1" });
    };
    const withTimers = async (run: () => Promise<void>) => {
      vi.useFakeTimers();
      try {
        await run();
      } finally {
        vi.useRealTimers();
      }
    };
    test("a row that was ready before Apply and waits after it keeps the watch going, for ten minutes", () =>
      withTimers(async () => {
        const served = served2();
        const p = mount(served, afterApproval(served), true);
        await p.start();
        await p.choose(A);
        await p.press("Apply");
        const first = p.calls[path]!;
        // A round reads a chosen machine's position twice: for its row and for the summary under the list.
        await p.elapse(5000);
        expect(p.calls[path]).toBe(first + 2);
        await p.elapse(5000);
        expect(p.calls[path]).toBe(first + 4);
        // Still reading near the end of the ten minutes, and silent after it.
        await p.elapse(9 * 60 * 1000 + 30 * 1000);
        const near = p.calls[path]!;
        await p.elapse(15 * 1000);
        expect(p.calls[path]).toBeGreaterThan(near);
        await p.elapse(60 * 1000);
        const last = p.calls[path]!;
        await p.elapse(60 * 1000);
        expect(p.calls[path]).toBe(last);
        await p.stop();
      }));
    test("the ten minutes run from the press, not from the end of a slow batch", () =>
      withTimers(async () => {
        const served = served2();
        const p = mount(served, afterApproval(served), true);
        await p.start();
        await p.choose(A);
        p.slowWrite.ms = 3 * 60 * 1000;
        await p.press("Apply");
        await p.elapse(3 * 60 * 1000);
        // 3 min in: the batch is over and the page is reading. 9 min 40 s in: still reading.
        await p.elapse(6 * 60 * 1000 + 40 * 1000);
        const near = p.calls[path]!;
        await p.elapse(15 * 1000);
        expect(p.calls[path]).toBeGreaterThan(near);
        // Past 10 min from the press (not from the batch's end, 13 min): the last read has been made.
        await p.elapse(60 * 1000);
        const last = p.calls[path]!;
        await p.elapse(60 * 1000);
        expect(p.calls[path]).toBe(last);
        await p.stop();
      }));
    test("a row that still waits to start is read again: another warden's start or the plan's expiry shows without a press", () =>
      withTimers(async () => {
        const toStart = { ...position(A, "pln_a"), step: "awaiting-apply" };
        const p = mount(served2({ [path]: toStart }), () => done({ id: "apr_1" }), true);
        await p.start();
        await p.choose(A);
        await p.press("Apply");
        const first = p.calls[path]!;
        await p.elapse(5000);
        expect(p.calls[path]).toBe(first + 2);
        await p.stop();
      }));
    test("rows that neither wait nor apply are not read again after Apply", () =>
      withTimers(async () => {
        const p = mount(served2(), () => done({ id: "apr_1" }), true);
        await p.start();
        await p.choose(A);
        await p.press("Apply");
        const first = p.calls[path]!;
        await p.elapse(60 * 1000);
        expect(p.calls[path]).toBe(first);
        await p.stop();
      }));
    test("the watch ends when the last waiting row is done", () =>
      withTimers(async () => {
        const served = served2();
        const p = mount(served, afterApproval(served), true);
        await p.start();
        await p.choose(A);
        await p.press("Apply");
        await p.elapse(5000);
        served[path] = { ...position(A, "x"), step: "no-step", plan: null, machine: { ...machine(A), applied: { release: REL, source: "operation" }, pendingConvergence: false } };
        await p.elapse(5000);
        const last = p.calls[path]!;
        await p.elapse(60 * 1000);
        expect(p.calls[path]).toBe(last);
        await p.stop();
      }));
    test("Show apply starts the watch when a machine already waits", () =>
      withTimers(async () => {
        const p = mount(served2({ [path]: waiting(A, "pln_a") }), () => done({}), true);
        await p.start();
        await p.choose(A);
        await p.press("Show apply");
        const first = p.calls[path]!;
        await p.elapse(5000);
        expect(p.calls[path]).toBe(first + 1);
        await p.stop();
      }));
  });

  // The guarantee reaches the rest of a running batch, not only the buttons: with two machines chosen, the second item
  // of the batch is not sent after the first one's outcome is unknown.
  test("the second item of a batch is not sent after the first has an unknown outcome", async () => {
    const approvals = mount(served2(), (path) => (path === "/plans/pln_a/approvals" ? { kind: "unknown", why: "the connection was lost", problem: null } : done({ id: "apr_1" })));
    await approvals.start();
    await approvals.choose(A);
    await approvals.choose(B);
    await approvals.press("Apply");
    expect(approvals.sent).toEqual(["/plans/pln_a/approvals"]);
    await approvals.stop();
    const none = (m: string) => ({ ...position(m, "x"), step: "needs-plan", plan: null });
    const creations = mount(served2({ [`/machines/${A}/position`]: none(A), [`/machines/${B}/position`]: none(B) }), (path) => (path === "/plans" ? { kind: "unknown", why: "the connection was lost", problem: null } : done({})));
    await creations.start();
    await creations.choose(A);
    await creations.choose(B);
    await creations.press("Show apply");
    expect(creations.sent).toEqual(["/plans"]);
    await creations.stop();
  });

  // list.tsx drops a read whose effect ran again, so a poll on a clock drops every read slower than the clock: the next
  // read starts five seconds after the last one settled.
  test("the rows are read again five seconds after the last read settled, never while one is slow", async () => {
    vi.useFakeTimers();
    try {
      // The approved plan waits for the controller from the press on: only a waiting row is read again.
      const served = served2();
      const p = mount(served, (path) => (path.endsWith("/approvals") ? (served[`/machines/${A}/position`] = waiting(A, "pln_a"), done({ id: "apr_1" })) : done({ id: "apr_1" })), true);
      await p.start();
      await p.choose(A);
      await p.press("Apply");
      p.slow.ms = 7000;
      const path = `/machines/${A}/position`;
      await p.elapse(5000);
      const first = p.calls[path]!;
      await p.elapse(3000);
      // 8 s on: the read that started at 5 s took 7 s and has not settled; no second read started.
      expect(p.calls[path]).toBe(first);
      await p.elapse(5000);
      // It settled at 12 s and the next round waits until 17 s: the row's read and the summary's.
      expect(p.calls[path]).toBe(first);
      await p.elapse(5000);
      expect(p.calls[path]).toBe(first + 2);
      await p.stop();
    } finally {
      vi.useRealTimers();
    }
  });

  // A refresh by the shell starts a new round of reads that drops a slow one in flight: the count of answered reads
  // starts again, so the first fast answer of the round does not schedule the next round before the slow one answers.
  test("a refresh of the shell's reads restarts the count of a round and the pending wait", async () => {
    vi.useFakeTimers();
    try {
      // The approved plan waits for the controller from the press on: only a waiting row is read again.
      const served = served2();
      const p = mount(served, (path) => (path.endsWith("/approvals") ? (served[`/machines/${A}/position`] = waiting(A, "pln_a"), done({ id: "apr_1" })) : done({ id: "apr_1" })), true);
      await p.start();
      await p.choose(A);
      await p.press("Apply");
      p.slow.ms = 7000;
      const path = `/machines/${A}/position`;
      await p.elapse(1000);
      await p.render(p.writes, 1);
      const refreshed = p.calls[path]!;
      await p.elapse(6000);
      // 6 s after the refresh the slow read has not answered, and no replacement started.
      expect(p.calls[path]).toBe(refreshed);
      await p.elapse(3000);
      expect(p.calls[path]).toBe(refreshed);
      await p.elapse(5000);
      expect(p.calls[path]).toBe(refreshed + 2);
      await p.stop();
    } finally {
      vi.useRealTimers();
    }
  });

  // The withheld line hands the plan to the person as it is drawn: no click is needed (a new tab, a copied address and
  // a middle click fire no click event), so the page that made it does not cancel it on the way out, and says so.
  test("a plan this page made is not cancelled once its withheld line is drawn, whatever the person does next", async () => {
    const none = (m: string) => ({ ...position(m, "x"), step: "needs-plan", plan: null });
    const withheld = { ...plan("pln_new", A), evidence: { diff: { withheld: true, from: "rel_x", to: REL, unified: "", fromFormOnly: false }, validation: null, dryRun: null, baseline: null } };
    const served = served2({ [`/machines/${A}/position`]: none(A), "/plans/pln_new": withheld });
    // Once the plan exists, the machine's position names it, as the server's does.
    const p = mount(served, (path) => {
      if (path !== "/plans") return done({});
      served[`/machines/${A}/position`] = position(A, "pln_new");
      return done({ id: "pln_new" });
    });
    await p.start();
    await p.choose(A);
    await p.press("Show apply");
    await p.settled();
    const link = [...p.box.querySelectorAll('[data-testid="apply-withheld"] a')].find((a) => a.textContent === "Open the plan") as HTMLAnchorElement;
    expect(link).toBeDefined();
    expect(p.box.querySelector('[data-testid="apply-withheld"]')!.textContent).toContain("The plan stays either way: cancel it on its own page if it is not wanted.");
    // No click, no auxclick: the person leaves the page.
    await p.stop();
    expect(p.sent).toEqual(["/plans"]);
  });

  test("the plans a page made are cancelled when the person leaves, and not when its writes object is replaced", async () => {
    const none = (m: string) => ({ ...position(m, "x"), step: "needs-plan", plan: null });
    const p = mount(served2({ [`/machines/${A}/position`]: none(A) }), (path) => (path === "/plans" ? done({ id: "pln_new" }) : done({})));
    await p.start();
    await p.choose(A);
    await p.press("Show apply");
    expect(p.sent).toEqual(["/plans"]);
    await p.render(new Writes(() => "q"));
    expect(p.sent).toEqual(["/plans"]);
    await p.stop();
    expect(p.sent).toEqual(["/plans", "/plans/pln_new/cancellations"]);
  });

  test("an approval whose outcome is unknown is not said to be unapproved", async () => {
    const p = mount(served2(), (path) => (path === "/plans/pln_a/approvals" ? { kind: "unknown", why: "the connection was lost", problem: null } : done({ id: "apr_1" })));
    await p.start();
    await p.choose(A);
    await p.press("Apply");
    expect(p.row(A).textContent).not.toContain("Nothing was approved for this machine.");
    await p.stop();
  });
});
