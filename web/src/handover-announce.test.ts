// @vitest-environment happy-dom
// The handover list is no live region (ginsys/bronzeward#1675): a refused write draws its reference block in the list,
// and no live region may hold that block. Each line's progress reaches the page's one status region instead.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { WritesProvider } from "./forms.tsx";
import { Handover } from "./handover.tsx";
import { type Io, NOT_PUBLISHED } from "./handover.ts";
import { type Reads, ReadsProvider } from "./list.tsx";
import { ShellContext } from "./shell.tsx";
import { StatusPage } from "./states.tsx";
import { Write, Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// Each press says what the case scripts, in place of the reads and writes of handover.ts.
const press_ = vi.hoisted(() => ({ says: (_io: Io) => {} }));
vi.mock("./handover.ts", async (real) => ({ ...(await real<typeof import("./handover.ts")>()), handOver: async (_draft: string, _machines: readonly string[], io: Io) => press_.says(io) }));

// No read answers, so a machine stays "a machine".
const noReads = { client: { read: () => new Promise(() => {}) }, settle: () => true, undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => null } as unknown as Reads;
const LIVE = "[role=status], [role=alert], [aria-live]";

const refused = (status: number) => {
  const w = new Write({ method: "POST", path: "/drafts/drf_1/publish", body: {}, resource: "/drafts/drf_1" });
  w.outcome = { kind: "refused", status, problem: { type: "urn:bronzeward:problem:forbidden", title: "Forbidden", status, instance: "req_announce" }, replayed: false };
  return w;
};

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

const mount = () =>
  act(async () =>
    root.render(h(StatusPage, null, h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: noReads }, h(Handover, { draft: "drf_1", cluster: "", machines: ["mch_a"], etag: () => '"1"', seeChange: () => undefined, written: () => {} })))))),
  );
const press = async (says: (io: Io) => void) => {
  press_.says = says;
  await act(async () => void box.querySelector("button")!.click());
};
const announced = () => [...box.querySelectorAll('[data-testid="page-status"] p')].map((p) => p.textContent);

describe("the handover list and the page's status region", () => {
  test("a refused line's reference block has no live region above it, and its state is announced once", async () => {
    await mount();
    await press((io) => io.say("mch_a", { state: "stopped", text: "", write: refused(403) }));
    const block = box.querySelector('[data-testid="handover-line"] [data-testid="request-ref"]')!;
    expect(block).not.toBeNull();
    expect(block.closest(LIVE)).toBeNull();
    // The refusal's own paragraph is an alert and announces itself: only the machine and the state stand here.
    expect(announced()).toEqual(["a machine: Stopped."]);
  });

  test("a changed line is announced once as it now is, and a removed line leaves the region", async () => {
    await mount();
    await press((io) => io.say("mch_a", { state: "working", text: "Creating the adopt plan." }));
    expect(announced()).toEqual(["a machine: Working. Creating the adopt plan."]);
    await press((io) => io.say("mch_a", { state: "done", text: "Already managed." }));
    expect(announced()).toEqual(["a machine: Done. Already managed."]);
    await press(() => {});
    expect(announced()).toEqual([]);
  });

  test("a draft changed since the press says it was not published", async () => {
    await mount();
    await press((io) => io.say("draft", { state: "stopped", text: "", write: refused(412) }));
    expect(announced()).toEqual([`Draft: Stopped. ${NOT_PUBLISHED}`]);
  });

  test("a pin note is announced with its line", async () => {
    await mount();
    await press((io) => io.say("draft", { state: "stopped", text: "The publication failed.", pin: { profile: "edge", revision: "frv_old", kind: "detached", fragment: "ntp" } }));
    expect(announced()).toEqual(["Draft: Stopped. The publication failed. Profile edge, which this draft detaches, pins a revision of the fragment ntp that the cluster's view does not hold."]);
    await press((io) => io.say("draft", { state: "done", text: "Already published." }));
    expect(announced()).toEqual(["Draft: Done. Already published."]);
  });
});
