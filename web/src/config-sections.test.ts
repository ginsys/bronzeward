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
// `schema.done` counts the schema reads that have answered, so a case can wait for a parse to complete and not for a time.
const schema = vi.hoisted(() => ({ done: 0 }));
vi.mock("./talos-schema.ts", async (importOriginal) => {
  const real = await importOriginal<typeof import("./talos-schema.ts")>();
  return {
    ...real,
    schemaFor: async (contract: string | null | undefined) => {
      await new Promise((r) => setTimeout(r, 150));
      const found = await real.schemaFor(contract);
      schema.done++;
      return found;
    },
  };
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
  // Whether the cluster can be read: the contract of the parsed view comes from it.
  let clusterDown: boolean;
  beforeEach(() => {
    clusterDown = false;
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    box.remove();
  });

  // `slow`: how long the cluster's answer takes, so that a read of the contract can be seen pending.
  const serve = (contract: string | null = "v1.14", slow = 0) => {
    const served: Record<string, unknown> = {
      "/machines/mch_a": { id: "mch_a", cluster: "cl_a", name: "cp1", role: "worker", hardware: {} },
      "/machines/mch_b": { id: "mch_b", cluster: "cl_a", name: "cp2", role: "worker", hardware: {} },
      ...(contract === null ? {} : { "/clusters/cl_a": { id: "cl_a", name: "orchard", endpoint: "https://192.0.2.10:6443", contract, talosClusterId: "tcid" } }),
    };
    return {
      client: { read: vi.fn(async (path: string) => {
        if (slow > 0 && path === "/clusters/cl_a") await new Promise((r) => setTimeout(r, slow));
        if (clusterDown && path === "/clusters/cl_a") return { kind: "refused", status: 404, problem: null };
        return path in served ? { kind: "ok", data: served[path], etag: undefined } : { kind: "refused", status: 404, problem: null };
      }) },
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true),
      undropped: () => () => true,
      view: "", again: 0, regained: 0, go: () => {},
      failure: () => null,
    } as unknown as Reads;
  };
  const mount = (text: string, reads: Reads, machine = "mch_a") => act(async () => root.render(h(ReadsProvider, { value: reads }, h(ConfigSections, { text, machine, label: "Configuration of cp1" }))));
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

  // A page's advance bumps the read count its bodies are read under, so the machine and the cluster are undefined until read again
  // and the parsed view reads again for a moment (ginsys/bronzeward#1390, the hosted reviews of web/src/config-sections.tsx).
  describe("while the parsed view reads again for the same text and machine", () => {
    const reading = () => box.querySelector('[data-testid="fields-status"]') !== null;
    const readAgain = (r: Reads, again: number) => ({ ...r, again }) as Reads;
    const fields = () => box.querySelector('[data-testid="config-fields"]');
    // The refreshed parse is complete when its schema read has answered; one more turn lets the page draw it.
    const parsedAgain = async (since: number) => {
      await until(() => schema.done > since);
      await act(async () => void (await new Promise((r) => setTimeout(r, 20))));
    };

    test("the fields stay, then are the fields again from the refreshed parse, never the reading state", async () => {
      const r = serve("v1.14", 80);
      await mount(TEXT, r);
      await until(() => fields() !== null);
      const before = fields()!.textContent;
      const since = schema.done;
      await mount(TEXT, readAgain(r, 1));
      expect(reading()).toBe(false);
      expect(fields()!.textContent).toBe(before);
      expect(chip("Fields").getAttribute("aria-pressed")).toBe("true");
      // Not yet refreshed: the schema read of the new parse is still to answer.
      expect(schema.done).toBe(since);
      await parsedAgain(since);
      expect(reading()).toBe(false);
      expect(fields()!.textContent).toBe(before);
    });

    test("a state that replaces the fields (no fields) ends them: a later read again does not bring them back", async () => {
      const r = serve("v1.14", 40);
      await mount(TEXT, r);
      await until(() => fields() !== null);
      clusterDown = true;
      await mount(TEXT, readAgain(r, 1));
      await until(() => box.querySelector('[data-testid="no-fields"]') !== null);
      expect(fields()).toBeNull();
      expect([...box.querySelectorAll("button")]).toHaveLength(0);
      // The contract is read again with nothing held: the reading state shows, and never the fields from before.
      clusterDown = false;
      const since = schema.done;
      await mount(TEXT, readAgain(r, 2));
      expect(reading()).toBe(true);
      expect(fields()).toBeNull();
      expect([...box.querySelectorAll("button")]).toHaveLength(0);
      await parsedAgain(since);
      expect(fields()).not.toBeNull();
    });

    test("the Text choice and the focus on its chip stay", async () => {
      const r = serve("v1.14", 80);
      await mount(TEXT, r);
      await until(() => box.querySelector('[data-testid="config-fields"]') !== null);
      await press("Text");
      await act(async () => chip("Text").focus());
      expect(document.activeElement).toBe(chip("Text"));
      await mount(TEXT, readAgain(r, 1));
      expect(reading()).toBe(false);
      expect(chip("Text").getAttribute("aria-pressed")).toBe("true");
      expect(box.querySelector('pre[data-testid="document"]')).not.toBeNull();
      expect(document.activeElement).toBe(chip("Text"));
      await new Promise((res) => setTimeout(res, 300));
      expect(chip("Text").getAttribute("aria-pressed")).toBe("true");
      expect(document.activeElement).toBe(chip("Text"));
    });

    test("a changed machine or a changed text never shows the fields held for the old one", async () => {
      const r = serve("v1.14", 80);
      await mount(TEXT, r);
      await until(() => box.querySelector('[data-testid="config-fields"]') !== null);
      // Another machine: its contract is not read yet, so nothing of the first one's fields stays.
      await mount(TEXT, readAgain(r, 1), "mch_b");
      expect(reading()).toBe(true);
      expect(box.querySelector('[data-testid="config-fields"]')).toBeNull();
      await until(() => box.querySelector('[data-testid="config-fields"]') !== null);
      // The same machine read again with another text: the held fields are for the old text.
      await mount(`${TEXT}  # another text\ncluster:\n  clusterName: other\n`, readAgain(r, 2), "mch_b");
      expect(reading()).toBe(true);
      expect(box.querySelector('[data-testid="config-fields"]')).toBeNull();
    });
  });
});
