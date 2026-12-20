// @vitest-environment happy-dom
// The approvals page mounted (ginsys/bronzeward#1509): the proposed plans of several clusters, one approval for each plan
// ticked in one act, the apply started on request only, and a refused act naming each plan it refused.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { Approvals, startAbout } from "./approvals.tsx";
import { refusedPlans, STRINGS } from "./approvals.ts";
import { WriteNotices, WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import type { Client } from "./request.ts";
import { ShellContext } from "./shell.tsx";
import { THE_MACHINE } from "./words.ts";
import { WINDOW_PARTIAL } from "./window.ts";
import { type Write, Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// A page of 201 rows takes a minute under a loaded host, so the page reads a limit of 4 here; the real limit is checked below.
vi.mock("./approvals.ts", async (original) => ({ ...(await original<typeof import("./approvals.ts")>()), MAX_TOGETHER: 4 }));

const FAR = new Date(Date.now() + 24 * 3600 * 1000).toISOString();
const plan = (id: string, cluster: string, machine: string, over: Record<string, unknown> = {}) => ({
  id, cluster, machine, state: "proposed", operation: "apply-config", driftRecord: null, expiresAt: FAR,
  evidence: { diff: { withheld: false, hidden: false } }, ...over,
});
const PLANS = [
  plan("pln_a1", "cls_a", "mch_a1"),
  plan("pln_a2", "cls_a", "mch_a2", { operation: "adopt" }),
  plan("pln_b1", "cls_b", "mch_b1"),
  plan("pln_b2", "cls_b", "mch_b2", { evidence: { diff: { withheld: true, hidden: false } } }),
  plan("pln_c1", "cls_c", "mch_c1", { driftRecord: 7 }),
];
const approved = (ids: string[]) => ({
  act: "act_x", at: "2026-12-19T20:00:00Z",
  approvals: ids.map((p, i) => ({ id: `apr_${i}`, plan: p, approver: { principal: "prn_x", role: "warden" }, selfApproval: { marked: false, reasons: [] }, unseenOverwrite: p === "pln_c1" })),
});

describe("the approvals page", () => {
  let box: HTMLDivElement;
  let root: Root;
  // The writes of the page mounted last and the write its last press sent.
  let pageWrites: Writes;
  let lastWrite: Write | undefined;
  // The API revision the shell read from the server; undefined before it reads one.
  let served: number | undefined;
  // When set, the apply starts wait for it.
  let startGate: Promise<void> | undefined;
  // The names the machines read answers with, by identifier; a machine not named here has no read.
  let machineNames: Record<string, string>;
  // Every path the page's reads were asked for.
  let readPaths: string[];
  // When set, the starts go through the real write layer and a client that answers each with `startAnswer` (undefined: no answer
  // at all), so the notices the layer keeps can be read; the approval is always answered by the outcome given to `mount`.
  let realStarts: boolean;
  let startAnswer: unknown;
  beforeEach(() => {
    machineNames = {};
    readPaths = [];
    realStarts = false;
    startAnswer = undefined;
    startGate = undefined;
    lastWrite = undefined;
    served = undefined;
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    box.remove();
  });

  const mount = async (outcome: (path: string, body: unknown) => unknown, clusters?: Map<string, string[]>, items: unknown[] = PLANS) => {
    const reads = {
      client: {
        read: vi.fn(async (path: string) => {
          readPaths.push(path);
          if (path.startsWith("/plans")) return { kind: "ok", data: { items }, etag: '"1"' };
          const named = machineNames[path.replace("/machines/", "")];
          return path.startsWith("/machines/") && named !== undefined ? { kind: "ok", data: { id: path.slice(10), name: named }, etag: '"1"' } : { kind: "refused", status: 404, problem: null };
        }),
      },
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true),
      undropped: () => () => true,
      view: "", again: 0, regained: 0, go: () => {}, failure: () => null,
    } as unknown as Reads;
    const writes = new Writes(() => "p", async () => {});
    pageWrites = writes;
    const sent: { path: string; body: unknown }[] = [];
    const real = writes.submit.bind(writes);
    if (realStarts) {
      writes.client = {
        currentEpoch: "e1",
        attempt: async (_m: string, path: string) => (path === "/identity" ? { status: 200, headers: new Headers({ "Bronzeward-Epoch": "e1" }), data: {} } : startAnswer),
      } as unknown as Client;
    }
    vi.spyOn(writes, "submit").mockImplementation(async (w) => {
      lastWrite = w;
      sent.push({ path: w.spec.path, body: w.spec.body });
      if (realStarts && w.spec.path.endsWith("/apply-starts")) return real(w);
      w.outcome = outcome(w.spec.path, w.spec.body) as typeof w.outcome;
      // As the real writes do, tell the write's owner each outcome it settles on, before the submit returns.
      w.spec.settled?.(w.outcome!, w);
      // A start can be held open, as a slow server holds it.
      if (startGate !== undefined && w.spec.path.endsWith("/apply-starts")) await startGate;
      return w.outcome!;
    });
    const shell = { ...(clusters === undefined ? { roles: ["viewer", "author", "publisher", "warden"], offline: false } : { roles: ["viewer"], clusters, offline: false }), ...(served !== undefined && { revision: served }) };
    await act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: shell as never }, h(ReadsProvider, { value: reads }, h(Approvals, {}))))));
    await act(async () => void (await new Promise((r) => setTimeout(r, 40))));
    return sent;
  };
  const row = (id: string) => box.querySelector(`[data-testid="approval-row"][data-plan="${id}"]`)!;
  const tick = (id: string) => act(async () => void row(id).querySelector<HTMLInputElement>("input[type=checkbox]")!.click());
  const press = async (label: string) => {
    await act(async () => void [...box.querySelectorAll("button")].find((b) => b.textContent === label)!.click());
    await act(async () => void (await new Promise((r) => setTimeout(r, 40))));
  };
  const done = (path: string, body: unknown) =>
    path === "/approvals" ? { kind: "done", status: 201, data: approved((body as { plans: string[] }).plans), replayed: false } : { kind: "done", status: 201, data: {}, replayed: false };

  test("lists the plans of every cluster unticked, leaves out a withheld change and says where a plan overwrites a drifted configuration", async () => {
    await mount(done);
    expect(box.querySelectorAll('[data-testid="approval-row"]').length).toBe(5);
    expect([...box.querySelectorAll<HTMLInputElement>('[data-testid="approval-row"] input')].map((i) => i.checked)).toEqual([false, false, false, false, false]);
    expect(row("pln_b2").querySelector("input")!.disabled).toBe(true);
    expect(row("pln_b2").textContent).toContain("cannot be shown");
    expect(row("pln_c1").textContent).toContain(STRINGS.overwrites);
    expect(row("pln_a1").textContent).not.toContain(STRINGS.overwrites);
    expect(box.textContent).toContain(STRINGS.choose);
  });

  test("a plan of a cluster where the person is no warden is listed and cannot be ticked", async () => {
    await mount(done, new Map([["cls_a", ["viewer", "warden"]]]));
    expect(row("pln_a1").querySelector("input")!.disabled).toBe(false);
    expect(row("pln_b1").querySelector("input")!.disabled).toBe(true);
    expect(row("pln_b1").textContent).toContain(STRINGS.noWarden);
  });

  test("one press sends one act naming exactly the plans ticked, and no start unless asked", async () => {
    const sent = await mount(done);
    await tick("pln_a1");
    await tick("pln_b1");
    await tick("pln_c1");
    await press("Approve 3 plans");
    expect(sent).toEqual([{ path: "/approvals", body: { plans: ["pln_a1", "pln_b1", "pln_c1"] } }]);
    expect(box.querySelectorAll('[data-testid="approval-given"]').length).toBe(3);
    expect(box.textContent).toContain("Approved 3 plans in one act");
    // Each approval names the machine and cluster of its plan, read from the list that showed it.
    expect(box.querySelector('[data-testid="approval-given"]')!.textContent).toMatch(/^Plan for .+ of .+: /);
    expect(box.textContent).toContain(STRINGS.overwritesRecorded);
    // What the act approved is unticked, so a second press sends nothing it already did.
    expect([...box.querySelectorAll<HTMLInputElement>('[data-testid="approval-row"] input')].filter((i) => i.checked)).toEqual([]);
    expect(box.querySelector('[data-testid="approvals-choose"]')).not.toBeNull();
  });

  // The list does not read again after a write, so a plan the act approved would stay listed as proposed and tickable, and a
  // later act that ticked it would be refused.
  test("the plans an act approved are no longer listed, and a later act names only the others", async () => {
    const sent = await mount(done);
    await tick("pln_a1");
    await tick("pln_b1");
    await press("Approve 2 plans");
    expect(row("pln_a1")).toBeNull();
    expect(row("pln_b1")).toBeNull();
    expect(box.querySelectorAll('[data-testid="approval-row"]').length).toBe(3);
    // The answer still names what was approved.
    expect(box.querySelectorAll('[data-testid="approval-given"]').length).toBe(2);
    await tick("pln_c1");
    await press("Approve 1 plan");
    expect(sent.map((s) => s.body)).toEqual([{ plans: ["pln_a1", "pln_b1"] }, { plans: ["pln_c1"] }]);
  });

  test("the plans a repeated act approved are no longer listed either", async () => {
    const sent = await mount((path) => (path === "/approvals" ? { kind: "unknown", why: "the answer was lost", problem: null } : { kind: "done", status: 201, data: {}, replayed: false }));
    await tick("pln_a1");
    await tick("pln_b1");
    await press("Approve 2 plans");
    expect(row("pln_a1")).not.toBeNull();
    // [Repeat exactly] settles the same write as done, and the writes tell the page.
    await act(async () => {
      lastWrite!.outcome = { kind: "done", status: 201, data: approved(["pln_a1", "pln_b1"]), replayed: true };
      (pageWrites as unknown as { changed(): void }).changed();
    });
    expect(row("pln_a1")).toBeNull();
    expect(row("pln_b1")).toBeNull();
    expect(sent.length).toBe(1);
  });

  // A lost answer to the approval, repeated: the repeat settles after the press returned, and the starts the act asked for, with
  // their window, follow it all the same, once each.
  test("a repeated approval whose answer was lost sends the starts, with the window, once", async () => {
    const sent = await mount((path) => (path === "/approvals" ? { kind: "unknown", why: "the answer was lost", problem: null } : { kind: "done", status: 201, data: {}, replayed: false }));
    await tick("pln_a1");
    await tick("pln_b1");
    await alsoStart();
    await fill("from", "2026-12-20T02:00");
    await fill("until", "2026-12-20T03:30");
    await press("Approve 2 plans");
    expect(sent.map((s) => s.path)).toEqual(["/approvals"]);
    await act(async () => {
      lastWrite!.outcome = { kind: "done", status: 201, data: approved(["pln_a1", "pln_b1"]), replayed: true };
      lastWrite!.spec.settled?.(lastWrite!.outcome, lastWrite!);
      (pageWrites as unknown as { changed(): void }).changed();
    });
    const window = { from: new Date("2026-12-20T02:00").toISOString(), until: new Date("2026-12-20T03:30").toISOString() };
    expect(sent.map((s) => [s.path, s.body])).toEqual([
      ["/approvals", { plans: ["pln_a1", "pln_b1"] }],
      ["/plans/pln_a1/apply-starts", { window }],
      ["/plans/pln_b1/apply-starts", { window }],
    ]);
    await act(async () => {
      (pageWrites as unknown as { changed(): void }).changed();
    });
    expect(sent.length).toBe(3);
  });

  // The page was left after the unknown answer (Show current state), and the repeat settles later: the starts belong to the approval, not to the page.
  test("a repeated approval settled after the page was left still sends the starts, once", async () => {
    const sent = await mount((path) => (path === "/approvals" ? { kind: "unknown", why: "the answer was lost", problem: null } : { kind: "done", status: 201, data: {}, replayed: false }));
    await tick("pln_a1");
    await tick("pln_b1");
    await alsoStart();
    await press("Approve 2 plans");
    const approval = lastWrite!;
    await act(async () => root.unmount());
    root = createRoot(box);
    await act(async () => {
      approval.outcome = { kind: "done", status: 201, data: approved(["pln_a1", "pln_b1"]), replayed: true };
      approval.spec.settled?.(approval.outcome, approval);
      approval.spec.settled?.(approval.outcome, approval);
    });
    expect(sent.map((s) => s.path)).toEqual(["/approvals", "/plans/pln_a1/apply-starts", "/plans/pln_b1/apply-starts"]);
  });

  // ginsys/bronzeward#1530: a start the page is gone from cannot be answered on the page, so the shell's notice carries the answer.
  describe("a start answered after the page was left", () => {
    const conflict = { type: "urn:bronzeward:problem:conflict", title: "Conflict", status: 409, detail: "the window ends in the past", instance: "req-9" };
    const lost = (path: string) => (path === "/approvals" ? { kind: "unknown", why: "the answer was lost", problem: null } : { kind: "done", status: 201, data: {}, replayed: false });
    // The shell's notices, rendered apart from the page as the shell renders them in its header.
    const notices = async () => {
      const bar = document.createElement("div");
      document.body.append(bar);
      const r = createRoot(bar);
      await act(async () => r.render(h(WritesProvider, { value: pageWrites }, h(ShellContext, { value: { roles: ["warden"], offline: false } as never }, h(WriteNotices, { go: () => {} })))));
      const text = bar.textContent ?? "";
      await act(async () => r.unmount());
      bar.remove();
      return text;
    };
    // The approval is lost, the page is left, and the repeat settles it: its start is sent from nowhere on screen.
    const leaveAndRepeat = async () => {
      await tick("pln_a1");
      await alsoStart();
      await press("Approve 1 plan");
      const approval = lastWrite!;
      await act(async () => root.unmount());
      root = createRoot(box);
      await act(async () => {
        approval.outcome = { kind: "done", status: 201, data: approved(["pln_a1"]), replayed: true };
        approval.spec.settled?.(approval.outcome, approval);
      });
      await act(async () => void (await new Promise((r) => setTimeout(r, 40))));
    };

    test("a start refused shows a notice that names the plan and the refusal", async () => {
      machineNames = { mch_a1: "cp1" };
      realStarts = true;
      startAnswer = { status: 409, headers: new Headers(), data: conflict };
      await mount(lost);
      await leaveAndRepeat();
      expect(lastWrite!.spec.path).toBe("/plans/pln_a1/apply-starts");
      expect(pageWrites.notices).toEqual([lastWrite]);
      const text = await notices();
      expect(text).toContain(startAbout("cp1"));
      expect(text).toContain("Not saved. This is in a state that does not allow the change.");
      expect(text).toContain("The server says: the window ends in the past.");
      expect(text).toContain("Show current state");
    });

    test("a start left unknown shows the notice with the plan named", async () => {
      machineNames = { mch_a1: "cp1" };
      realStarts = true;
      startAnswer = undefined;
      await mount(lost);
      await leaveAndRepeat();
      expect(pageWrites.notices).toEqual([lastWrite]);
      const text = await notices();
      expect(text).toContain(startAbout("cp1"));
      expect(text).toContain("Check the current state before you do it again.");
    });

    test("a machine whose read gave no name is called the machine, never by its identifier", async () => {
      realStarts = true;
      startAnswer = { status: 409, headers: new Headers(), data: conflict };
      await mount(lost);
      await leaveAndRepeat();
      const text = await notices();
      expect(text).toContain(startAbout(THE_MACHINE));
      expect(text).not.toContain("mch_a1");
    });

    // MachineById asks no read for an identifier that is no machine's, so the name kept for the notice asks none either.
    test("a plan whose machine identifier is no machine's causes no machine read", async () => {
      await mount(done, undefined, [plan("pln_z1", "cls_a", "odd-1"), plan("pln_z2", "cls_a", "mch_z2")]);
      expect(readPaths).toContain("/machines/mch_z2");
      expect(readPaths.filter((p) => p.startsWith("/machines/odd"))).toEqual([]);
    });

    test("a start that was done shows no notice", async () => {
      realStarts = true;
      startAnswer = { status: 201, headers: new Headers({ "Bronzeward-Epoch": "e1" }), data: { plan: "pln_a1", window: null } };
      await mount(lost);
      await leaveAndRepeat();
      expect(lastWrite!.spec.path).toBe("/plans/pln_a1/apply-starts");
      expect(pageWrites.notices).toEqual([]);
    });

    // The control: the page still shown answers the start itself, and the shell says nothing more.
    test("a start refused while the page is still shown is read on the page, with no notice", async () => {
      machineNames = { mch_a1: "cp1" };
      realStarts = true;
      startAnswer = { status: 409, headers: new Headers(), data: conflict };
      await mount(done);
      await tick("pln_a1");
      await alsoStart();
      await press("Approve 1 plan");
      expect(lastWrite!.spec.path).toBe("/plans/pln_a1/apply-starts");
      expect(box.querySelector('[data-testid="approval-starts"]')!.textContent).toContain("the window ends in the past");
      expect(pageWrites.notices).toEqual([]);
      expect(await notices()).toBe("");
    });
  });

  // The repeat settles while the page is shown and its first start is slow: the page is busy until the starts are sent, so a second act
  // cannot overlap them and clear their list.
  test("a repeated approval keeps the page busy while its starts are sent", async () => {
    const sent = await mount((path) => (path === "/approvals" ? { kind: "unknown", why: "the answer was lost", problem: null } : { kind: "done", status: 201, data: {}, replayed: false }));
    await tick("pln_a1");
    await alsoStart();
    await press("Approve 1 plan");
    let release!: () => void;
    startGate = new Promise<void>((r) => (release = r));
    await act(async () => {
      lastWrite!.outcome = { kind: "done", status: 201, data: approved(["pln_a1"]), replayed: true };
      lastWrite!.spec.settled?.(lastWrite!.outcome, lastWrite!);
    });
    // The rows are locked and nothing can be ticked for a second act while the start is in flight.
    expect(row("pln_c1").querySelector("input")!.disabled).toBe(true);
    expect(sent.map((s) => s.path)).toEqual(["/approvals", "/plans/pln_a1/apply-starts"]);
    await act(async () => release());
    await act(async () => void (await new Promise((r) => setTimeout(r, 20))));
    expect(row("pln_c1").querySelector("input")!.disabled).toBe(false);
  });

  test("each row shows what its plan changes before it is ticked", async () => {
    await mount(done, undefined, [plan("pln_d1", "cls_a", "mch_d1", { evidence: { diff: { withheld: false, hidden: false, unified: "-old\n+new", from: "cfg_1", to: "rel_1" } } })]);
    expect(row("pln_d1").querySelector('[data-testid="diff"]')!.textContent).toBe("-old\n+new");
    expect(row("pln_d1").querySelector("details")!.open).toBe(true);
  });

  test("a ticked plan that expires meanwhile is shown unticked and is not counted", async () => {
    const soon = new Date(Date.now() + 60_000).toISOString();
    await mount(done, undefined, [plan("pln_e1", "cls_a", "mch_e1", { expiresAt: soon }), plan("pln_e2", "cls_a", "mch_e2")]);
    await tick("pln_e1");
    await tick("pln_e2");
    const later = vi.spyOn(Date, "now").mockReturnValue(Date.now() + 120_000);
    try {
      await act(async () => void [...box.querySelectorAll("label")].find((l) => l.textContent?.includes(STRINGS.alsoStart))!.querySelector("input")!.click());
      expect(row("pln_e1").querySelector("input")!.checked).toBe(false);
      expect([...box.querySelectorAll("button")].some((b) => b.textContent === "Approve 1 plan")).toBe(true);
    } finally {
      later.mockRestore();
    }
  });

  test("the limit of one act is the 200 plans the server accepts", async () => {
    expect((await vi.importActual<typeof import("./approvals.ts")>("./approvals.ts")).MAX_TOGETHER).toBe(200);
  });

  // The page reads its limit as 4 here (see the mock above), so the case needs five rows and not 201.
  test("more plans ticked than one act approves cannot be pressed, and says so", async () => {
    const many = Array.from({ length: 5 }, (_, i) => plan(`pln_m${i}`, "cls_a", `mch_m${i}`));
    const sent = await mount(done, undefined, many);
    await act(async () => void box.querySelectorAll<HTMLInputElement>('[data-testid="approval-row"] input').forEach((i) => i.click()));
    const button = [...box.querySelectorAll("button")].find((b) => b.textContent === "Approve 5 plans")!;
    expect(button.disabled).toBe(true);
    expect(box.querySelector('[data-testid="approvals-too-many"]')!.textContent).toBe(STRINGS.tooMany);
    await act(async () => void button.click());
    expect(sent).toEqual([]);
  });

  test("with Also start each apply, each approved apply-config plan is started and an adoption is not", async () => {
    const sent = await mount(done);
    await tick("pln_a1");
    await tick("pln_a2");
    await act(async () => void [...box.querySelectorAll("label")].find((l) => l.textContent?.includes(STRINGS.alsoStart))!.querySelector("input")!.click());
    await press("Approve 2 plans");
    expect(sent.map((s) => s.path)).toEqual(["/approvals", "/plans/pln_a1/apply-starts"]);
    expect(box.querySelectorAll('[data-testid="approval-starts"] li').length).toBe(1);
  });

  // The window of every start (ginsys/bronzeward#1514, criterion 5): the same two fields as the plan page's start control.
  const field = (name: string) => box.querySelector<HTMLInputElement>(`input[type=datetime-local][name=${name}]`)!;
  const fill = (name: string, value: string) =>
    act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(field(name), value);
      field(name).dispatchEvent(new Event("input", { bubbles: true }));
    });
  const alsoStart = () => act(async () => void [...box.querySelectorAll("label")].find((l) => l.textContent?.includes(STRINGS.alsoStart))!.querySelector("input")!.click());

  test("the window fields are off until the start is asked for", async () => {
    await mount(done);
    expect(field("from").disabled).toBe(true);
    expect(field("until").disabled).toBe(true);
    expect(box.textContent).toContain(STRINGS.windowHelp);
    await alsoStart();
    expect(field("from").disabled).toBe(false);
  });

  test("with a window, each approved apply-config plan is started with it, and the answer says it", async () => {
    const answer = (path: string, body: unknown) =>
      path.endsWith("/apply-starts") ? { kind: "done", status: 201, data: { approval: "apr_0", window: (body as { window?: unknown }).window }, replayed: false } : done(path, body);
    const sent = await mount(answer);
    await tick("pln_a1");
    await tick("pln_b1");
    await alsoStart();
    await fill("from", "2026-12-20T02:00");
    await fill("until", "2026-12-20T03:30");
    await press("Approve 2 plans");
    const window = { from: new Date("2026-12-20T02:00").toISOString(), until: new Date("2026-12-20T03:30").toISOString() };
    expect(sent.map((s) => [s.path, s.body])).toEqual([
      ["/approvals", { plans: ["pln_a1", "pln_b1"] }],
      ["/plans/pln_a1/apply-starts", { window }],
      ["/plans/pln_b1/apply-starts", { window }],
    ]);
    expect(box.querySelector('[data-testid="approval-starts"]')!.textContent).toContain("Bronzeward commits the plan only from ");
    expect(box.querySelector('[data-testid="approval-starts"]')!.textContent).toContain("a busy controller can miss the whole window");
  });

  test("a window the fields do not make is refused before the act, and nothing is approved", async () => {
    const sent = await mount(done);
    await tick("pln_a1");
    await alsoStart();
    await fill("from", "2026-12-20T02:00");
    await press("Approve 1 plan");
    expect(sent).toEqual([]);
    expect(box.querySelector('[data-testid="approvals-window-input"]')!.textContent).toBe("Give both a start and an end, or neither to apply now.");
    await fill("until", "2026-12-20T01:00");
    await press("Approve 1 plan");
    expect(sent).toEqual([]);
    expect(box.querySelector('[data-testid="approvals-window-input"]')!.textContent).toBe("The end must be after the start.");
  });

  // A datetime-local field typed in part holds no value, so two of them read as "apply now": the browser says so by `validity.badInput`.
  test("fields typed in part are refused before the act, and nothing is approved or started", async () => {
    const sent = await mount(done);
    await tick("pln_a1");
    await alsoStart();
    const partly = (name: string) => Object.defineProperty(field(name), "validity", { value: { badInput: true }, configurable: true });
    partly("from");
    partly("until");
    expect(field("from").value).toBe("");
    await press("Approve 1 plan");
    expect(sent).toEqual([]);
    expect(box.querySelector('[data-testid="approvals-window-input"]')!.textContent).toBe(WINDOW_PARTIAL);
    // One field alone typed in part is refused the same way, whatever the other holds.
    Object.defineProperty(field("until"), "validity", { value: { badInput: false }, configurable: true });
    await press("Approve 1 plan");
    expect(sent).toEqual([]);
    // The control: with neither field partly typed the same press goes through, as a start with no window.
    Object.defineProperty(field("from"), "validity", { value: { badInput: false }, configurable: true });
    await press("Approve 1 plan");
    expect(sent.map((s) => s.path)).toEqual(["/approvals", "/plans/pln_a1/apply-starts"]);
  });

  test("a server below revision 45 is not sent a window, and nothing is approved", async () => {
    served = 44;
    const sent = await mount(done);
    await tick("pln_a1");
    await alsoStart();
    await fill("from", "2026-12-20T02:00");
    await fill("until", "2026-12-20T03:30");
    await press("Approve 1 plan");
    expect(sent).toEqual([]);
    expect(box.querySelector('[data-testid="approvals-window-input"]')!.textContent).toContain("serves API revision 44; a window on the start of an apply needs revision 45 or later");
    // With no window the same server is sent the start as before.
    await fill("from", "");
    await fill("until", "");
    await press("Approve 1 plan");
    expect(sent.map((s) => s.path)).toEqual(["/approvals", "/plans/pln_a1/apply-starts"]);
  });

  test("filled fields without the start option send no window and no start", async () => {
    const sent = await mount(done);
    await tick("pln_a1");
    await alsoStart();
    await fill("from", "2026-12-20T02:00");
    await fill("until", "2026-12-20T03:30");
    await alsoStart();
    await press("Approve 1 plan");
    expect(sent.map((s) => s.path)).toEqual(["/approvals"]);
  });

  test("a refused act names each plan it refused with its cluster, says none was approved, and starts nothing", async () => {
    const problem = {
      type: "urn:bronzeward:problem:conflict", title: "Conflict", status: 409, detail: "1 of 2 plans cannot be approved", instance: "req-1",
      plans: [{ plan: "pln_b1", cluster: "cls_b", machine: "mch_b1", reason: "conflict", state: "approved" }],
    };
    const sent = await mount((path) => (path === "/approvals" ? { kind: "refused", status: 409, problem, replayed: false } : { kind: "done", status: 201, data: {}, replayed: false }));
    await tick("pln_a1");
    await tick("pln_b1");
    await act(async () => void [...box.querySelectorAll("label")].find((l) => l.textContent?.includes(STRINGS.alsoStart))!.querySelector("input")!.click());
    await press("Approve 2 plans");
    expect(sent.map((s) => s.path)).toEqual(["/approvals"]);
    const refused = box.querySelector('[data-testid="approval-refused"]')!;
    expect(refused.textContent).toContain("it can no longer be approved (approved).");
    expect(refused.textContent).toContain(STRINGS.noneApproved);
    expect(box.querySelector('[data-testid="approval-given"]')).toBeNull();
  });
});

describe("what a refused act says of each plan", () => {
  test("reads the problem's plans member and ignores a malformed one", () => {
    expect(refusedPlans(null)).toEqual([]);
    expect(refusedPlans({ plans: "x" } as never)).toEqual([]);
    expect(refusedPlans({ plans: [{ plan: "pln_x", cluster: "cls_x", reason: "forbidden" }, 5, { reason: "conflict" }, { plan: "pln_y", reason: "not-found" }] } as never)).toEqual([
      { plan: "pln_x", cluster: "cls_x", text: "you do not hold warden on its cluster." },
      { plan: "pln_y", text: "it does not exist, or you cannot read it." },
    ]);
  });
});
