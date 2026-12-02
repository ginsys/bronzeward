// @vitest-environment happy-dom
// The machine page's "Configuration it would receive" (docs/design/console-pages.md §5.5, ginsys/bronzeward#1352 row 8): the redacted
// configuration of the machine's Desired release, as sections with the text one press away, under the next-step bar. The page polls
// its timeline every POLL_MS and reads the machine again for each answer that brings entries; the review is read once for a Desired
// release and again only when the page reads again, never for a poll tick. Every value is synthetic.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { MachineItem, POLL_MS } from "./machine.tsx";
import type { Machine } from "./machines.tsx";
import type { ReadResult } from "./request.ts";
import { ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const TEXT = ["version: v1alpha1", "machine:", "  type: worker", "  token: <redacted:schema>", "  ca:", "    crt: <redacted:registry/example-ca@3>", ""].join("\n");
const REL_A = "rel_aaaaaaaaaaaaaaaaaaaaaaaaaa";
const REL_B = "rel_bbbbbbbbbbbbbbbbbbbbbbbbbb";
const MCH = "mch_aaaaaaaaaaaaaaaaaaaaaaaaaa";

const machineOf = (desired: string | null) => ({
  id: MCH, cluster: "cl_a", name: "cp1", hardware: { smbiosUuid: null, talosNodeId: "node-a", serial: null }, platform: "metal", talosEndpoint: "192.0.2.5:50000",
  desired, applied: null, pendingConvergence: true, formOnly: false, observed: null, frozen: false, scopeState: "normal", openDrift: null,
}) as unknown as Machine;

// Real time, for the schema chunk's import and the reads' promises: the poll's timers are faked, and these waits must not be.
const realTimeout = globalThis.setTimeout;
const sleep = (ms: number) => new Promise<void>((r) => realTimeout(r, ms));

const ok = (data: unknown): ReadResult<unknown> => ({ kind: "ok", data });
const review = (release: string, over: Record<string, unknown> = {}) => ok({ release, machine: MCH, mode: "metal", configuration: TEXT, hostname: { source: "none" }, provenance: [], ...over });

describe("the machine page's configuration it would receive", () => {
  let root: Root;
  let box: HTMLElement;
  // What each path answers now, and every path read, in order.
  let desired: string | null;
  let reviewAnswer: (release: string) => ReadResult<unknown>;
  let calls: string[];
  let entries: number;
  // How late the cluster's answer is (real time): the contract of the parsed view is read from it.
  let clusterDelay: number;

  const client: Reads["client"] = {
    read: async <T,>(path: string) => {
      calls.push(path);
      if (path === `/machines/${MCH}`) return ok(machineOf(desired)) as ReadResult<T>;
      if (path === `/machines/${MCH}/position`) return ok({ machine: machineOf(desired), ingestion: null, draft: null, plan: null, operation: null, rolloutHeldBy: null, step: "needs-plan" }) as ReadResult<T>;
      if (path.includes("/observations")) return ok({ items: [] }) as ReadResult<T>;
      // Each timeline read brings one entry the page did not show, so each poll is an advance.
      if (path.includes("/timeline")) return ok({ items: [{ at: "2026-12-01T10:00:00Z", kind: "poll", epoch: "e", revision: ++entries, entry: {} }], tail: "t" }) as ReadResult<T>;
      if (path === "/clusters/cl_a" && clusterDelay > 0) await sleep(clusterDelay);
      if (path === "/clusters/cl_a") return ok({ id: "cl_a", name: "orchard", endpoint: "https://192.0.2.10:6443", contract: "v1.14", talosClusterId: "tcid" }) as ReadResult<T>;
      const m = /^\/releases\/([^/]+)\/machines\/[^/]+\/review$/.exec(path);
      if (m !== null) return reviewAnswer(m[1]!) as ReadResult<T>;
      return { kind: "refused", status: 404, problem: null } as ReadResult<T>;
    },
  };
  const settle: Reads["settle"] = (res, set, live, held) => {
    if (res.kind !== "ok" && held()) return true;
    if (live()) set(res);
    return false;
  };
  const reads = (again: number): Reads => ({ client, settle, undropped: () => () => true, view: "v", again, regained: 0, go: () => {}, failure: () => "FAILED" });
  const mount = (again = 0) =>
    act(async () => {
      root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["author"], offline: false } }, h(ReadsProvider, { value: reads(again) }, h(MachineItem, { id: MCH })))));
    });
  // Time passes for the poll (faked), then the reads it started run on real time.
  const tick = (ms: number) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)));
  const settled = () => act(async () => void (await sleep(40)));
  const reviewReads = () => calls.filter((p) => p.endsWith("/review"));
  const panel = () => box.querySelector('section[aria-label="Configuration it would receive"]');

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    desired = REL_A;
    reviewAnswer = review;
    calls = [];
    entries = 0;
    clusterDelay = 0;
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    box.remove();
    vi.useRealTimers();
  });
  const fieldsShown = async () => {
    for (let i = 0; i < 100 && box.querySelector('[data-testid="config-fields"]') === null; i++) await settled();
    expect(box.querySelector('[data-testid="config-fields"]')).not.toBeNull();
  };

  test("draws the panel under the next-step bar and above Status: fields, a badge for each secret, and a link to the full review", async () => {
    await mount();
    await fieldsShown();
    const titles = [...box.querySelectorAll("section.panel > .panel-head h3")].map((e) => e.textContent);
    expect(titles.slice(0, 2)).toEqual(["Configuration it would receive", "Status"]);
    const p = panel()!;
    expect([...p.querySelectorAll(".badge")].map((b) => b.textContent)).toEqual(["[secret, marked by the pinned machinery]", "[secret registry/example-ca, version 3]"]);
    expect(p.textContent).not.toContain("<redacted");
    const link = [...p.querySelectorAll("a")].find((a) => a.textContent === "Open the full review")!;
    expect(link.getAttribute("href")).toBe(`/releases/${REL_A}/machines/${MCH}`);
    expect(link.hasAttribute("title")).toBe(false);
    expect(reviewReads()).toEqual([`/releases/${REL_A}/machines/${MCH}/review`]);
  });

  test("an advancing poll, with the cluster's answer late, keeps the fields, the Text choice and the focused chip", async () => {
    await mount();
    await fieldsShown();
    const reading = () => box.querySelector('[data-testid="fields-status"]') !== null;
    const chip = (word: string) => [...panel()!.querySelectorAll("button")].find((b) => b.textContent === word)!;
    // The fields first: an advance leaves them, and the chips, where they are.
    clusterDelay = 150;
    await tick(POLL_MS);
    expect(reading()).toBe(false);
    expect(box.querySelector('[data-testid="config-fields"]')).not.toBeNull();
    await settled();
    await settled();
    await settled();
    await settled();
    expect(reading()).toBe(false);
    expect(box.querySelector('[data-testid="config-fields"]')).not.toBeNull();
    // Then Text, with the focus on its chip.
    await act(async () => void chip("Text").click());
    await act(async () => chip("Text").focus());
    await tick(POLL_MS);
    expect(reading()).toBe(false);
    expect(chip("Text").getAttribute("aria-pressed")).toBe("true");
    expect(document.activeElement).toBe(chip("Text"));
    for (let i = 0; i < 4; i++) await settled();
    expect(chip("Text").getAttribute("aria-pressed")).toBe("true");
    expect(document.activeElement).toBe(chip("Text"));
    expect(box.querySelector('pre[data-testid="document"]')).not.toBeNull();
    // None of this read the review again.
    expect(reviewReads()).toHaveLength(1);
  });

  test("Text is one press away and shows the served text", async () => {
    await mount();
    await fieldsShown();
    await act(async () => void [...panel()!.querySelectorAll("button")].find((b) => b.textContent === "Text")!.click());
    const pre = panel()!.querySelector('pre[data-testid="document"]')!.cloneNode(true) as HTMLElement;
    pre.querySelectorAll(".badge").forEach((b) => b.replaceWith(b.getAttribute("title")!));
    expect(pre.textContent).toBe(TEXT);
  });

  test("the review is read once across poll ticks that read the machine again, and again when Desired changes", async () => {
    await mount();
    await fieldsShown();
    const machineReads = () => calls.filter((p) => p === `/machines/${MCH}`).length;
    const before = machineReads();
    await tick(POLL_MS);
    await settled();
    await tick(POLL_MS);
    await settled();
    // The control: the polls were advances, so the page read the machine again, and the review not at all.
    expect(machineReads()).toBeGreaterThan(before);
    expect(reviewReads()).toHaveLength(1);
    desired = REL_B;
    await tick(POLL_MS);
    await settled();
    await tick(POLL_MS);
    await settled();
    expect(reviewReads()).toEqual([`/releases/${REL_A}/machines/${MCH}/review`, `/releases/${REL_B}/machines/${MCH}/review`]);
  });

  test("the review is read again when the page reads again", async () => {
    await mount(0);
    await fieldsShown();
    await mount(1);
    await settled();
    expect(reviewReads()).toEqual(Array(2).fill(`/releases/${REL_A}/machines/${MCH}/review`));
  });

  test("a read again that gave no answer keeps the configuration, and only the page's own read again reads it again, never an advance or the read's own outcome", async () => {
    await mount(0);
    await fieldsShown();
    reviewAnswer = () => ({ kind: "transport" });
    await mount(1);
    await settled();
    expect(reviewReads()).toHaveLength(2);
    expect(box.querySelector('[data-testid="config-fields"]')).not.toBeNull();
    // Advances read the machine again and the review not at all, answered or not.
    reviewAnswer = review;
    await tick(POLL_MS);
    await settled();
    await tick(POLL_MS);
    await settled();
    expect(reviewReads()).toHaveLength(2);
    await mount(2);
    await settled();
    expect(reviewReads()).toHaveLength(3);
    await settled();
    expect(reviewReads()).toHaveLength(3);
  });

  test("a Desired change and an advance landing together start one read for the new release, whether or not the last read was answered", async () => {
    await mount(0);
    await fieldsShown();
    reviewAnswer = () => ({ kind: "transport" });
    await mount(1);
    await settled();
    expect(reviewReads()).toHaveLength(2);
    reviewAnswer = review;
    desired = REL_B;
    await tick(POLL_MS);
    await settled();
    await tick(POLL_MS);
    await settled();
    // The machine read again brings Desired, in the same commit as an advance: one read for B, none besides.
    expect(reviewReads().filter((p) => p.includes(REL_B))).toHaveLength(1);
    expect(reviewReads()).toHaveLength(3);
  });

  test("a first read that gave no answer shows the page's failure, and the page's read again reads it again, once", async () => {
    reviewAnswer = () => ({ kind: "transport" });
    await mount(0);
    await settled();
    expect(panel()!.textContent).toContain("FAILED");
    expect(reviewReads()).toHaveLength(1);
    reviewAnswer = review;
    await tick(POLL_MS);
    await settled();
    await tick(POLL_MS);
    await settled();
    expect(reviewReads()).toHaveLength(1);
    await mount(1);
    await fieldsShown();
    expect(reviewReads()).toHaveLength(2);
  });

  test("with no Desired release it says there is no configuration it would receive, reads no review and offers no link", async () => {
    desired = null;
    await mount();
    await settled();
    expect(panel()!.textContent).toContain("No release has been published for this machine, so there is no configuration it would receive.");
    expect(reviewReads()).toEqual([]);
    expect(panel()!.querySelectorAll("a")).toHaveLength(0);
  });

  test("a review that cannot be read says so in the page's words and draws no fields", async () => {
    reviewAnswer = () => ({ kind: "refused", status: 404, problem: null });
    await mount();
    await settled();
    expect(panel()!.textContent).toContain("FAILED");
    expect(box.querySelector('[data-testid="config-fields"]')).toBeNull();
  });

  test("a hidden copy and a withheld configuration are their own states, and show no text", async () => {
    reviewAnswer = (r) => review(r, { hidden: true, configuration: null });
    await mount();
    await settled();
    expect(panel()!.querySelector('[data-testid="hidden-copy"]')).not.toBeNull();
    expect(box.querySelector('[data-testid="document"]')).toBeNull();
  });

  test("a withheld configuration says it could not be redacted", async () => {
    reviewAnswer = (r) => review(r, { configuration: null, notice: "no redacted form could be produced" });
    await mount();
    await settled();
    expect(panel()!.textContent).toContain("Configuration not shown: it could not be redacted.");
    expect(panel()!.textContent).not.toContain("no redacted form could be produced");
  });
});
