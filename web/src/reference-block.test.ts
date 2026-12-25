// @vitest-environment happy-dom
// ginsys/bronzeward#1675: the opened reference block shows the text that its Copy control copies. It stays closed at
// first, its text is reachable by keyboard, and no live region announces it. Every value is synthetic.

import { act, createElement as h, type ReactElement } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import type { Line, Plan } from "./onboard.ts";
import { OnboardCluster } from "./onboard.tsx";
import { RequestRef, storedProblem } from "./problems.tsx";
import type { Problem } from "./request.ts";
import { ShellContext } from "./shell.tsx";
import { Status, StatusPage } from "./states.tsx";
import { CONNECT_THIS_CLUSTER, COPY } from "./words.ts";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// The onboarding page's own steps are replaced, so a test can move one of its result lines while the run goes on.
const steps = vi.hoisted(() => ({ onLines: undefined as ((l: Line[]) => void) | undefined }));
vi.mock("./onboard.ts", async (original) => ({
  ...(await original<typeof import("./onboard.ts")>()),
  discoverCluster: async () => ({
    ok: true,
    plan: {
      found: { clusterId: `${"AAAA".repeat(10)}AAA=`, version: "v1.14.5", contract: "v1.14", members: [], endpoint: "10.0.0.1:50000", kubernetesEndpoint: "https://10.0.0.1:6443", complete: true },
      chosen: {}, endpoint: "10.0.0.1:50000", name: "", kube: "",
    } as unknown as Plan,
  }),
  pressOnboarding: (_env: unknown, _plan: unknown, _guard: unknown, onLines: (l: Line[]) => void) => {
    steps.onLines = onLines;
    return new Promise(() => {});
  },
}));

const LIVE = "[role=status], [role=alert], [aria-live]";
const REQ = `req_${"a".repeat(26)}`;
const refusal = { type: "urn:bronzeward:problem:conflict", title: "Conflict", status: 409, detail: "a head moved", rule: "moved", instance: REQ } as unknown as Problem;
const document_ = { type: "urn:bronzeward:problem:stale-input", title: "T", status: 409, detail: "d", conflicts: [{ machine: `mch_${"b".repeat(26)}`, expected: "one", actual: "two" }] };

let root: Root;
let box: HTMLElement;
let written: string[];
beforeEach(() => {
  written = [];
  vi.stubGlobal("navigator", { clipboard: { writeText: async (t: string) => void written.push(t) } });
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
  vi.unstubAllGlobals();
});

const show = (node: ReactElement) => act(async () => root.render(h(StatusPage, null, node)));
const block = () => box.querySelector<HTMLDetailsElement>('[data-testid="request-ref"]')!;
const drawn = () => block().querySelector("pre")!;
const open = () => act(async () => void (block().open = true));
const copied = async () => {
  await act(async () => void [...block().querySelectorAll("button")].find((b) => b.textContent === COPY)!.click());
  return written.at(-1)!;
};
const stored = (doc: Record<string, unknown>) => {
  const { problem, status } = storedProblem(doc);
  return h(RequestRef, { problem, status, document: doc });
};

describe("the opened reference block shows what Copy copies", () => {
  test.each([
    ["a refusal", () => h(Status, { role: "alert", reference: h(RequestRef, { problem: refusal, status: 409 }), children: "Not saved." }), [`Request: ${REQ}`, "Rule: moved"]],
    ["a stored problem document", () => stored(document_), [`"machine": "mch_${"b".repeat(26)}"`, "Code: stale-input"]],
  ])("%s: closed at first, and once open the drawn text is the text on the clipboard", async (_, node, holds) => {
    await show(node());
    expect(block().open).toBe(false);
    await open();
    const text = await copied();
    expect(drawn().textContent).toBe(text);
    for (const line of holds) expect(text).toContain(line);
    expect(text).toContain("\n");
  });

  test("a control or format character draws as U+FFFD, while the copy keeps it; a line break and a tab stay", async () => {
    // A report line takes a server word as it is; a string of the document is left raw by JSON for these two characters.
    await show(stored({ ...document_, rule: "line\n\tfour", note: "one\u202etwo\u009bthree" }));
    await open();
    const text = await copied();
    expect(text).toContain("one\u202etwo\u009bthree");
    expect(drawn().textContent).toContain("one\ufffdtwo\ufffdthree");
    expect(drawn().textContent).toContain("Rule: line\n\tfour");
    expect(drawn().textContent).toBe(text.replaceAll("\u202e", "\ufffd").replaceAll("\u009b", "\ufffd"));
  });

  test("a carriage return before a line break is part of the line break, not a replaced character", async () => {
    await show(stored({ ...document_, rule: "first\r\nsecond" }));
    await open();
    const text = await copied();
    expect(text).toContain("Rule: first\r\nsecond");
    expect(drawn().textContent).toBe(text);
  });

  test("a long document is drawn whole", async () => {
    await show(stored({ ...document_, note: "x".repeat(5000) }));
    await open();
    expect(drawn().textContent).toBe(await copied());
    expect(drawn().textContent!.length).toBeGreaterThan(5000);
  });

  test("the text is a named region that takes the keyboard's focus", async () => {
    await show(stored(document_));
    await open();
    expect(drawn().getAttribute("role")).toBe("region");
    expect(drawn().getAttribute("aria-label")).toBe("Report text");
    expect(drawn().tabIndex).toBe(0);
  });
});

describe("no live region announces the block's text", () => {
  test("a refusal's block, closed and open, has no live ancestor, and the page's status region does not copy it", async () => {
    await show(h(Status, { reference: h(RequestRef, { problem: refusal, status: 409 }), children: "Not saved." }));
    const mirror = () => box.querySelector('[data-testid="page-status"]')!.textContent;
    for (const step of [async () => {}, open]) {
      await step();
      expect(drawn().closest(LIVE)).toBeNull();
      expect(mirror()).toBe("Not saved.");
    }
  });

  test("on the onboarding page, a result line's update announces no block", async () => {
    const reads = {
      client: { read: () => new Promise(() => {}) },
      settle: () => false, undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => null,
    } as unknown as Reads;
    await show(h(WritesProvider, { value: new Writes(() => "p") },
      h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } as never },
        h(ReadsProvider, { value: reads }, h(OnboardCluster)))));
    const settle = () => act(async () => void (await new Promise((r) => setTimeout(r, 40))));
    const submit = async (form: HTMLFormElement) => {
      await act(async () => void form.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
      await settle();
    };
    // What the two forms send: no file can be typed into a test page's file input.
    const sent: Record<string, unknown> = { file: new File(["synthetic"], "talosconfig"), name: "lab", kube: "https://10.0.0.1:6443" };
    vi.stubGlobal("FormData", class { get = (name: string) => sent[name] ?? ""; });
    await submit(box.querySelector("form")!);
    const connect = [...box.querySelectorAll("button")].find((b) => b.textContent === CONNECT_THIS_CLUSTER)!;
    await submit(connect.form!);

    const line = (detail: string): Line => ({ key: "draft", label: "Draft", state: "failed", detail, reference: { problem: refusal, status: 409 } });
    const announced = () => [...box.querySelectorAll(LIVE)].map((e) => e.textContent).join("\n");
    await act(async () => steps.onLines!([line("first")]));
    await open();
    const node = drawn();
    for (const detail of ["first", "second"]) {
      await act(async () => steps.onLines!([line(detail)]));
      expect(drawn()).toBe(node);
      expect(block().open).toBe(true);
      expect(drawn().closest(LIVE)).toBeNull();
      expect(announced()).not.toContain(REQ);
    }
    expect(box.textContent).toContain("second");
  });
});
