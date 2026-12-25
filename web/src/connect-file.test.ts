// @vitest-environment happy-dom
// What a chosen file leaves on the two pages that read one (ginsys/bronzeward#1674): a note about one file goes with
// it and takes nothing else away, and the file cannot be changed while the cluster is read.

import { act, createElement as h, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { WritesProvider } from "./forms.tsx";
import { StartImport } from "./imports.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { OnboardCluster } from "./onboard.tsx";
import { ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root;
let box: HTMLElement;

const reads = {
  client: { read: async () => ({ kind: "ok", data: { items: [] } }) },
  settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => {
    if (live()) set(res);
    return false;
  },
  undropped: () => () => true,
  view: "v", again: 0, regained: 0, go: () => {}, failure: () => "FAILED",
} as unknown as Reads;

const tick = () => act(async () => void (await new Promise((r) => setTimeout(r, 30))));
const mount = async (page: ReactNode) => {
  await act(async () => {
    root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: reads }, page))));
  });
  await tick();
};
const one = <E extends Element>(css: string) => box.querySelector<E>(css);
const fileInput = () => one<HTMLInputElement>('input[type="file"]')!;
// The browser's choice of a file: the input's list, then its change event. The page reads name, size and text().
const choose = async (file: { name: string; size: number; text: () => Promise<string> }) => {
  Object.defineProperty(fileInput(), "files", { configurable: true, value: [file] });
  await act(async () => void fileInput().dispatchEvent(new Event("change", { bubbles: true })));
  await tick();
};
const empty = { name: "config.yaml", size: 0, text: async () => "" };
const said = (testid: string) => one(`[data-testid="${testid}"]`)?.textContent ?? "";
const source = async (value: string) => {
  await act(async () => one<HTMLInputElement>(`input[name="source"][value="${value}"]`)!.click());
  await tick();
};
const submit = async () => {
  await act(async () => void one("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
  await tick();
};

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

describe("the import page", () => {
  const open = () => mount(h(StartImport, { query: "source=document" }));
  test("a file's note says nothing once the source is the machine", async () => {
    await open();
    await choose(empty);
    expect(box.textContent).toContain("has 0 bytes");
    await source("machine");
    expect(box.textContent).not.toContain("has 0 bytes");
  });
  test("choosing a file or a source keeps what the press said", async () => {
    await open();
    await submit();
    expect(said("start-note")).toBe("Not sent: paste the document or choose its file.");
    await choose(empty);
    await source("machine");
    await source("document");
    expect(said("start-note")).toBe("Not sent: paste the document or choose its file.");
  });
  test("a file still being read is read when the source went to the machine and back", async () => {
    await open();
    await choose({ name: "a.yaml", size: 4, text: async () => "a: 1" });
    let done: (t: string) => void = () => {};
    await choose({ name: "b.yaml", size: 4, text: () => new Promise<string>((r) => (done = r)) });
    await source("machine");
    await source("document");
    await act(async () => done("b: 2"));
    expect(one<HTMLTextAreaElement>("textarea")!.value).toBe("b: 2");
  });
});

describe("connect a cluster", () => {
  test("the file cannot be changed while it is read", async () => {
    await mount(h(OnboardCluster, {}));
    expect(fileInput().disabled).toBe(false);
    const file = new File(["context: a"], "talosconfig");
    Object.defineProperty(file, "text", { value: () => new Promise<string>(() => {}) });
    // The form's data takes only a file the input itself holds.
    const held = new DataTransfer();
    held.items.add(file);
    fileInput().files = held.files;
    await submit();
    expect(box.textContent).toContain("Reading the cluster's nodes");
    expect(fileInput().disabled).toBe(true);
  });

  test("an endpoint typed while the cluster is read still gets its preview", async () => {
    await mount(h(OnboardCluster, {}));
    const file = new File(["x"], "talosconfig");
    const config = "context: a\ncontexts:\n  a:\n    endpoints: [10.0.0.1]\n    ca: Y2E=\n    crt: Y3J0\n    key: a2V5\n";
    // The second reading of the file is the press's, which stays in flight.
    let readings = 0;
    Object.defineProperty(file, "text", { value: () => (++readings === 2 ? new Promise<string>(() => {}) : Promise.resolve(config)) });
    const held = new DataTransfer();
    held.items.add(file);
    fileInput().files = held.files;
    await act(async () => void fileInput().dispatchEvent(new Event("change", { bubbles: true })));
    await tick();
    expect(said("onboard-endpoint")).toBe("The page will try the cluster at 10.0.0.1.");
    await submit();
    const endpoint = one<HTMLInputElement>('input[name="endpoint"]')!;
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(endpoint, "10.9.9.9");
    await act(async () => void endpoint.dispatchEvent(new Event("input", { bubbles: true })));
    await tick();
    expect(said("onboard-endpoint")).toBe("The page will try the cluster at 10.9.9.9.");
  });
});
