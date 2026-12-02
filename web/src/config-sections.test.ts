// @vitest-environment happy-dom
// A release's redacted configuration as sections of key and value, the text one press away (docs/design/console-pages.md §2.4, §5.5,
// §5.12; ginsys/bronzeward#1352 row 8). The fields are the parsed view of an imported configuration, drawn with each redaction token as
// a badge; Text is the served text as it was served. Every value is synthetic.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { ConfigSections } from "./config-sections.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// The schema is a lazy chunk. Here it always arrives late, so the reading state can be seen, and no case passes on a fixed wait: each
// waits for the state it asserts (`until`).
vi.mock("./talos-schema.ts", async (importOriginal) => {
  const real = await importOriginal<typeof import("./talos-schema.ts")>();
  return { ...real, schemaFor: async (contract: string | null | undefined) => (await new Promise((r) => setTimeout(r, 150)), real.schemaFor(contract)) };
});

const TEXT = [
  "version: v1alpha1",
  "machine:",
  "  type: worker",
  "  token: <redacted:schema>",
  "  certSANs:",
  "    - san.example.test",
  "  ca:",
  "    crt: <redacted:registry/example-ca@3>",
  "  network:",
  "    hostname: cp-1",
  "    nameservers: <redacted:value>",
  "",
].join("\n");

describe("the configuration as sections", () => {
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

  const serve = (contract: string | null = "v1.14") => {
    const served: Record<string, unknown> = {
      "/machines/mch_a": { id: "mch_a", cluster: "cl_a", name: "cp1", role: "worker", hardware: {} },
      ...(contract === null ? {} : { "/clusters/cl_a": { id: "cl_a", name: "orchard", endpoint: "https://192.0.2.10:6443", contract, talosClusterId: "tcid" } }),
    };
    return {
      client: { read: vi.fn(async (path: string) => (path in served ? { kind: "ok", data: served[path], etag: undefined } : { kind: "refused", status: 404, problem: null })) },
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true),
      undropped: () => () => true,
      view: "", again: 0, regained: 0, go: () => {},
      failure: () => null,
    } as unknown as Reads;
  };
  const mount = (text: string, reads: Reads) => act(async () => root.render(h(ReadsProvider, { value: reads }, h(ConfigSections, { text, machine: "mch_a", label: "Configuration of cp1" }))));
  const until = async (done: () => boolean) => {
    for (let i = 0; i < 50 && !done(); i++) await act(async () => void (await new Promise((r) => setTimeout(r, 20))));
    expect(done()).toBe(true);
  };
  const chip = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label)!;
  const press = (label: string) => act(async () => void chip(label).click());

  test("shows the fields first: a heading per object, a key and its value for each field, and a secret as a badge, never as text", async () => {
    await mount(TEXT, serve());
    await until(() => box.querySelector('[data-testid="config-fields"]') !== null);
    expect([...box.querySelectorAll("h4,h5,h6")].map((e) => e.textContent)).toEqual(["Document 1: v1alpha1 configuration", "machine", "ca", "Other settings"]);
    const keys = [...box.querySelectorAll("dt")].map((e) => e.textContent);
    expect(keys).toEqual(expect.arrayContaining(["type", "token", "certSANs", "crt"]));
    expect([...box.querySelectorAll(".badge")].map((e) => e.textContent)).toEqual(["[secret, marked by the pinned machinery]", "[secret registry/example-ca, version 3]", "[secret, a copy of a resolved value]"]);
    expect(box.textContent).not.toContain("<redacted");
    expect(box.querySelector('[data-testid="document"]')).toBeNull();
    // Only the configuration is read here: no schema help text stands under a field.
    expect(box.querySelectorAll(".help")).toHaveLength(0);
  });

  test("Fields is pressed to start with, Text is one press away, and the text is the served text, each badge standing for its token", async () => {
    await mount(TEXT, serve());
    await until(() => box.querySelector('[data-testid="config-fields"]') !== null);
    expect([chip("Fields").getAttribute("aria-pressed"), chip("Text").getAttribute("aria-pressed")]).toEqual(["true", "false"]);
    await press("Text");
    expect([chip("Fields").getAttribute("aria-pressed"), chip("Text").getAttribute("aria-pressed")]).toEqual(["false", "true"]);
    expect(box.querySelector('[data-testid="config-fields"]')).toBeNull();
    const pre = box.querySelector('pre[data-testid="document"]')!.cloneNode(true) as HTMLElement;
    pre.querySelectorAll(".badge").forEach((b) => b.replaceWith(b.getAttribute("title")!));
    expect(pre.textContent).toBe(TEXT);
    await press("Fields");
    expect(box.querySelector('[data-testid="config-fields"]')).not.toBeNull();
    expect(box.querySelector('[data-testid="document"]')).toBeNull();
  });

  test("names no fragment, revision or source for a field: the server does not say which set it", async () => {
    await mount(TEXT, serve());
    await until(() => box.querySelector('[data-testid="config-fields"]') !== null);
    expect(box.querySelectorAll("a")).toHaveLength(0);
    expect(box.textContent!.toLowerCase()).not.toMatch(/fragment|revision|source/);
  });

  test("says why there are no fields, and shows the text, where the cluster's contract cannot be read", async () => {
    await mount(TEXT, serve(null));
    await until(() => box.querySelector('[data-testid="no-fields"]') !== null);
    expect(box.querySelector('[data-testid="no-fields"]')!.textContent).toBe("The cluster's contract could not be read, so there are no fields. The text is shown.");
    expect(box.querySelector('pre[data-testid="document"]')).not.toBeNull();
    expect([...box.querySelectorAll("button")].map((b) => b.textContent)).toEqual([]);
  });

  test("says it is reading the fields until the schema arrives, and has no chips then", async () => {
    await mount(TEXT, serve());
    expect(box.querySelector('[data-testid="fields-status"]')!.textContent).toBe("Reading the fields.");
    expect([...box.querySelectorAll("button")]).toHaveLength(0);
  });
});
