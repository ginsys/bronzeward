// @vitest-environment happy-dom
// The live fields of a new document (docs/spec/configuration-editing.md §4 item 11; ginsys/bronzeward#1359): what a map field reports
// as its key changes. A key whose value the form has no control for reports nothing, so no value the person cannot see is written
// under it. Synthetic offers only.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import type { Adding } from "./config-fields.tsx";
import { type Live, LiveOffer } from "./config-live-fields.tsx";
import type { Offer } from "./config-tree.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const adding: Adding = { add: () => false, secrets: { mark: () => {}, refer: () => {}, declared: () => undefined, shared: false }, disabled: false };
// A map that takes a string under `text`, a whole number under `number`, and nothing the form can write under any other key.
const offer: Offer = { kind: "map", entry: (key) => (key === "text" ? { kind: "value", type: "string" } : key === "number" ? { kind: "value", type: "integer" } : undefined) };

describe("a map field of a new document", () => {
  let box: HTMLDivElement;
  let root: Root;
  let report: ReturnType<typeof vi.fn<(s: Live) => void>>;
  beforeEach(() => {
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
    report = vi.fn();
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    box.remove();
  });
  const type = (el: Element, value: string) =>
    act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, value);
      el.dispatchEvent(new Event("input", { bubbles: true }));
    });
  const last = () => report.mock.calls.at(-1)![0];
  const mount = () => act(async () => root.render(h(LiveOffer, { offer, name: "settings", adding, report })));
  const key = () => box.querySelector('input[id$="-k"]')!;
  const value = () => box.querySelectorAll<HTMLInputElement>('input[type="text"]')[1]!;

  test("reports the pair once a key and its value are there", async () => {
    await mount();
    await type(key(), "number");
    await type(value(), "34");
    expect(last()).toEqual({ value: { key: "number", value: { scalar: 34 } } });
  });

  test("a key with no value control reports nothing, whatever was typed under the key before", async () => {
    await mount();
    await type(key(), "number");
    await type(value(), "34");
    await type(key(), "unsupported");
    expect(box.querySelectorAll('input[type="text"]')).toHaveLength(1);
    expect(last()).toBeUndefined();
  });

  test("a key that is emptied reports nothing too", async () => {
    await mount();
    await type(key(), "text");
    await type(value(), "hello");
    expect(last()).toEqual({ value: { key: "text", value: { scalar: "hello" } } });
    await type(key(), "");
    expect(last()).toBeUndefined();
  });
});
