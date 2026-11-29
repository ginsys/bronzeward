// @vitest-environment happy-dom
// The fragment editor shows a Talos document as fields where the draft's cluster has a schema, and the text where it has none
// (docs/spec/configuration-editing.md §4 items 3 and 5 to 7, ginsys/bronzeward#1271). A mounted pane with a fake client: the
// text each Save sends, the sentence that says why there is no form, and the one held document both views read. Every value is synthetic.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { forgetETag, FORM_SECRET_NOTE, FragmentPane, keepETag, NO_SETTINGS } from "./drafts.tsx";
import { unsaved, WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const DOC = [
  "# A header comment SYNTH-HEADER",
  "version: v1alpha1",
  "machine:",
  "  #token: SYNTH-COMMENTED",
  "  type: worker # tail",
  "  token: !bwref reg/machine-token",
  "  certSANs:",
  "    - cp1.example.test",
  "  features:",
  "    diskQuotaSupport: true",
  '    nodeAddressSortAlgorithm: "v1"',
  "---",
  "apiVersion: v1alpha1",
  "kind: KubePrismConfig",
  "enabled: true",
  "port: 7445",
  "",
].join("\r\n");
const entry = { kind: "fragment", name: "cfg", head: "frg_c", base: 1, revision: "frv_c" };
const revision = (id: string, document: string) => ({ id, cluster: "cl_a", name: "cfg", layer: "role", document, declarations: { references: {}, embedded: [] }, author: "idn_a", createdAt: "2026-11-02T00:00:00Z" });
const draftOf = (state = "open") => ({ id: DRF, cluster: "cl_a", title: "t", state, revision: 3, entries: [entry] }) as never;

describe("the fragment editor as a form", () => {
  let box: HTMLDivElement;
  let root: Root;
  let writes: Writes;
  let submit: ReturnType<typeof vi.spyOn>;
  let answers: Record<string, unknown>;
  const read = vi.fn(async (path: string) => (Object.hasOwn(answers, path) ? { kind: "ok", data: answers[path] } : { kind: "refused", status: 404, problem: null }));
  // A new client for each case: the page's store of bodies is kept per client, and a cluster read in one case must not answer the next.
  let reads: Reads;
  beforeEach(() => {
    reads = { client: { read }, settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true), undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => null } as unknown as Reads;
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
    writes = new Writes(() => "p");
    submit = vi.spyOn(writes, "submit").mockImplementation(async () => ({ kind: "unknown" }) as never);
    forgetETag(DRF);
    keepETag(DRF, '"5-t"', undefined);
    answers = {
      "/fragment-revisions/frv_c": revision("frv_c", DOC),
      "/clusters/cl_a": { id: "cl_a", name: "office", endpoint: "https://10.5.0.1:6443", contract: "v1.14", talosClusterId: "tcid" },
    };
  });
  afterEach(async () => {
    unsaved.clear();
    await act(async () => root.unmount());
    box.remove();
  });
  // `fresh`: the pane of a new fragment, which has no entry.
  const mount = (draft: never = draftOf(), fresh = false) =>
    act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["author"], offline: false } }, h(ReadsProvider, { value: reads }, h(FragmentPane, { draft, entry: fresh ? undefined : (entry as never), seeChange: () => {} }))))));
  // The schema is a lazy chunk and the entry's text a read: wait for the state asserted, never a fixed time.
  const until = async (ok: () => boolean) => {
    for (let i = 0; i < 100 && !ok(); i++) await act(async () => void (await new Promise((r) => setTimeout(r, 20))));
    expect(ok()).toBe(true);
  };
  const form = () => box.querySelector('[data-testid="config-fields"]');
  const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label);
  const control = (label: string): HTMLInputElement | HTMLSelectElement => {
    const l = [...box.querySelectorAll("label")].find((x) => x.textContent === label && x.htmlFor !== "")!;
    return box.querySelector(`[id="${l.htmlFor}"]`) as HTMLInputElement;
  };
  const type = (el: Element, value: string) =>
    act(async () => {
      const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : el instanceof HTMLSelectElement ? HTMLSelectElement.prototype : HTMLInputElement.prototype;
      Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
      el.dispatchEvent(new Event(el instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }));
    });
  const area = () => box.querySelector("textarea") as HTMLTextAreaElement;
  const sentDocument = () => ((submit.mock.calls.at(-1)![0] as { spec: { body: { document: string } } }).spec.body.document);
  const ready = () => until(() => form() !== null);

  test("a cluster with a schema opens the fields, with the text one press away and no text area meanwhile", async () => {
    await mount();
    await ready();
    expect([...box.querySelectorAll("textarea")].map((t) => t.getAttribute("aria-label") ?? t.closest("label")?.textContent)).toEqual([expect.stringContaining("Marks")]);
    expect(button("Edit as text")).toBeDefined();
    expect(box.querySelector('[data-testid="no-form"]')).toBeNull();
    // Each Talos document is a heading, and the form says once that it cannot tell a secret.
    expect([...box.querySelectorAll("h4")].map((x) => x.textContent)).toContain("Document 1: v1alpha1 configuration");
    expect([...box.querySelectorAll("h4")].map((x) => x.textContent)).toContain("Document 2: KubePrismConfig");
    expect(box.querySelector('[data-testid="form-secret-note"]')!.textContent).toBe(FORM_SECRET_NOTE);
  });

  test("open and Save with no edit sends the stored text byte for byte", async () => {
    await mount();
    await ready();
    await act(async () => void button("Save")!.click());
    expect(sentDocument()).toBe(DOC);
  });

  test("an edit of each field kind changes only that node of the text Save sends", async () => {
    await mount();
    await ready();
    await type(control("type"), "controlplane");
    expect(sentOf(DOC, "type: worker", "type: controlplane")).toBeDefined();
    await act(async () => void control("diskQuotaSupport").click());
    await type(control("port"), "7446");
    await type(control("nodeAddressSortAlgorithm"), "v2");
    await act(async () => void button("Save")!.click());
    expect(sentDocument()).toBe(DOC.replace("type: worker", "type: controlplane").replace("diskQuotaSupport: true", "diskQuotaSupport: false").replace("7445", "7446").replace('"v1"', '"v2"'));
    // The comments, the header, the list, the reference and the line endings are the stored bytes.
    expect(sentDocument()).toContain("# A header comment SYNTH-HEADER");
    expect(sentDocument()).toContain("  token: !bwref reg/machine-token\r\n");
  });

  test("an edit and its undo return the stored text", async () => {
    await mount();
    await ready();
    await type(control("port"), "9");
    await type(control("port"), "7445");
    await type(control("type"), "controlplane");
    await type(control("type"), "worker");
    await act(async () => void button("Save")!.click());
    expect(sentDocument()).toBe(DOC);
  });

  test("a whole number field keeps what is typed until it is a whole number, and writes nothing meanwhile", async () => {
    await mount();
    await ready();
    await type(control("port"), "74x");
    expect(control("port").value).toBe("74x");
    expect(box.textContent).toContain("Not a whole number: this setting is unchanged.");
    expect(control("port").getAttribute("aria-invalid")).toBe("true");
    await act(async () => void button("Save")!.click());
    expect(sentDocument()).toBe(DOC);
    await type(control("port"), "7");
    expect(box.textContent).not.toContain("Not a whole number");
  });

  test("switching to the text keeps the unsaved edit, and what is typed there shows in the fields", async () => {
    await mount();
    await ready();
    await type(control("type"), "controlplane");
    await act(async () => void button("Edit as text")!.click());
    expect(form()).toBeNull();
    expect(area().value).toBe(DOC.replace("type: worker", "type: controlplane"));
    expect(button("Edit as fields")).toBeDefined();
    await type(area(), area().value.replace("7445", "8000"));
    await act(async () => void button("Edit as fields")!.click());
    expect(control("port").value).toBe("8000");
    expect(control("type").value).toBe("controlplane");
  });

  test("a reference shows as its name and has no control; a list and a one-value setting are shown, not controls", async () => {
    await mount();
    await ready();
    expect(box.textContent).toContain("Reference reg/machine-token");
    expect([...box.querySelectorAll("label")].some((l) => l.textContent === "token")).toBe(false);
    expect(box.textContent).toContain("Other settings");
    expect(box.querySelector("pre")!.textContent).toContain("certSANs:");
    expect([...box.querySelectorAll("label")].some((l) => l.textContent === "version" || l.textContent === "kind")).toBe(false);
  });

  test("every control gives the browser's spelling and fill services nothing, and no value is in an id or a placeholder", async () => {
    await mount();
    await ready();
    const inputs = [...box.querySelectorAll('[data-testid="config-fields"] input[type="text"]')];
    expect(inputs.length).toBeGreaterThan(1);
    for (const i of inputs) {
      for (const [a, v] of [["autocomplete", "off"], ["spellcheck", "false"], ["autocorrect", "off"], ["autocapitalize", "off"]] as const) expect(i.getAttribute(a)).toBe(v);
      expect(i.hasAttribute("placeholder")).toBe(false);
    }
    for (const el of box.querySelectorAll('[data-testid="config-fields"] [id]')) expect(el.id).not.toMatch(/worker|7445|example|reg\//);
  });

  test("the controls are read only while the draft is not open", async () => {
    await mount(draftOf("discarded"));
    await ready();
    for (const c of box.querySelectorAll('[data-testid="config-fields"] input, [data-testid="config-fields"] select')) expect((c as HTMLInputElement).disabled).toBe(true);
  });

  test("a cluster whose contract has no schema shows the text and one sentence that says why", async () => {
    answers["/clusters/cl_a"] = { id: "cl_a", name: "office", endpoint: "https://10.5.0.1:6443", contract: "v1.99", talosClusterId: "tcid" };
    await mount();
    await until(() => box.querySelector('[data-testid="no-form"]') !== null);
    expect(box.querySelector('[data-testid="no-form"]')!.textContent).toMatch(/^There are no fields for this cluster's contract/);
    expect(form()).toBeNull();
    expect(area().value).toBe(DOC);
    expect(button("Edit as fields")).toBeUndefined();
  });

  test("a cluster that cannot be read shows the text and one sentence", async () => {
    delete answers["/clusters/cl_a"];
    await mount();
    await until(() => box.querySelector('[data-testid="no-form"]') !== null);
    expect(box.querySelector('[data-testid="no-form"]')!.textContent).toContain("contract could not be read");
    expect(area().value).toBe(DOC);
  });

  test("a text the parser reads with an error keeps the text and writes nothing the form made", async () => {
    answers["/fragment-revisions/frv_c"] = revision("frv_c", "machine:\n  type: [unclosed\n");
    await mount();
    await until(() => box.querySelector('[data-testid="no-form"]') !== null);
    expect(box.querySelector('[data-testid="no-form"]')!.textContent).toMatch(/^The text did not parse as YAML/);
    expect(form()).toBeNull();
    expect(button("Edit as fields")).toBeUndefined();
    // Mended in the text, the fields are offered, and the text stays under the keys until the person asks for them.
    await type(area(), "machine:\n  type: worker\n");
    await until(() => button("Edit as fields") !== undefined);
    expect(form()).toBeNull();
    expect(area().value).toBe("machine:\n  type: worker\n");
    await act(async () => void button("Edit as fields")!.click());
    expect(control("type").value).toBe("worker");
  });

  test("a fragment with no settings yet is typed as text, with one sentence", async () => {
    await mount(draftOf(), true);
    await until(() => box.querySelector('[data-testid="no-form"]') !== null);
    expect(box.querySelector('[data-testid="no-form"]')!.textContent).toBe(NO_SETTINGS);
    expect(area().value).toBe("");
  });

  test("a text typed into the text area never turns into the fields under the keys, though it parses", async () => {
    await mount(draftOf(), true);
    await until(() => box.querySelector('[data-testid="no-form"]') !== null);
    await type(area(), "machine:");
    await type(area(), "machine:\n  type: worker\n");
    await until(() => button("Edit as fields") !== undefined);
    expect(form()).toBeNull();
    expect(area().value).toBe("machine:\n  type: worker\n");
  });

  test("a fragment with no version, apiVersion or kind opens with the legacy schema and is saved with no key added", async () => {
    answers["/fragment-revisions/frv_c"] = revision("frv_c", "machine:\n  type: worker\n");
    await mount();
    await ready();
    expect([...box.querySelectorAll('[data-testid="config-fields"] h4')].map((x) => x.textContent)).toEqual(["Document 1: v1alpha1 configuration"]);
    await type(control("type"), "controlplane");
    await act(async () => void button("Save")!.click());
    expect(sentDocument()).toBe("machine:\n  type: controlplane\n");
  });

  test("Revert to base puts the base text in the fields, and the Save request keeps its shape", async () => {
    answers["/fragments/frg_c"] = { id: "frg_c", revision: "frv_b", headRevision: 1 };
    answers["/fragment-revisions/frv_b"] = revision("frv_b", "machine:\n  type: controlplane\n");
    await mount();
    await ready();
    await type(control("type"), "worker");
    await act(async () => void button("Revert to base")!.click());
    await until(() => control("type")?.value === "controlplane");
    await act(async () => void button("Save")!.click());
    const spec = (submit.mock.calls.at(-1)![0] as { spec: Record<string, unknown> }).spec;
    expect(Object.keys(spec["body"] as object).sort()).toEqual(["declarations", "document", "layer", "marks"]);
    expect(spec).toMatchObject({ method: "PUT", path: `/drafts/${DRF}/fragments/cfg` });
  });
});

// The text with one replacement, undefined where it did not apply.
const sentOf = (text: string, from: string, to: string) => (text.includes(from) ? text.replace(from, to) : undefined);
