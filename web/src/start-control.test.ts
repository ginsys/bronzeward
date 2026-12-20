// @vitest-environment happy-dom
// The Start apply control of the plan page (ginsys/bronzeward#1514): its two window fields, and what a press does with them.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { StartControl } from "./approval.tsx";
import { WritesProvider } from "./forms.tsx";
import { ShellContext } from "./shell.tsx";
import { WINDOW_PARTIAL } from "./window.ts";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const FAR = new Date(Date.now() + 24 * 3600 * 1000).toISOString();
const PLAN = { id: "pln_a", cluster: "cls_a", state: "approved", operation: "apply-config", awaitsApplyStart: true, expiresAt: FAR };

describe("the Start apply control", () => {
  let box: HTMLDivElement;
  let root: Root;
  let sent: { path: string; body: unknown }[];
  beforeEach(async () => {
    sent = [];
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
    const writes = new Writes(() => "p");
    vi.spyOn(writes, "submit").mockImplementation(async (w) => {
      sent.push({ path: w.spec.path, body: w.spec.body });
      w.outcome = { kind: "done", status: 201, data: {}, replayed: false } as typeof w.outcome;
      w.spec.settled?.(w.outcome!, w);
      return w.outcome!;
    });
    const shell = { roles: ["viewer", "author", "publisher", "warden"], offline: false, revision: 45 };
    await act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: shell as never }, h(StartControl, { p: PLAN as never, reread: () => {} })))));
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    box.remove();
  });
  const field = (name: string) => box.querySelector<HTMLInputElement>(`input[type=datetime-local][name=${name}]`)!;
  const press = async () => {
    await act(async () => void [...box.querySelectorAll("button")].find((b) => b.textContent === "Start apply")!.click());
    await act(async () => void (await new Promise((r) => setTimeout(r, 40))));
  };
  const partly = (name: string, badInput: boolean) => Object.defineProperty(field(name), "validity", { value: { badInput }, configurable: true });

  // A datetime-local field typed in part holds no value, so two of them read as "apply now": the browser says so by `validity.badInput`.
  test("fields typed in part are refused, and nothing is started", async () => {
    partly("from", true);
    partly("until", true);
    expect(field("from").value).toBe("");
    await press();
    expect(sent).toEqual([]);
    expect(box.querySelector('[data-testid="start-window-input"]')!.textContent).toBe(WINDOW_PARTIAL);
    // One field alone is refused the same way.
    partly("until", false);
    await press();
    expect(sent).toEqual([]);
  });

  test("the control: with neither field typed in part, empty fields start the apply now", async () => {
    partly("from", false);
    partly("until", false);
    await press();
    expect(sent).toEqual([{ path: "/plans/pln_a/apply-starts", body: {} }]);
  });
});
