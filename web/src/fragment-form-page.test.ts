// @vitest-environment happy-dom
// The fragment editor shows a Talos document as fields where the draft's cluster has a schema, and the text where it has none
// (docs/spec/configuration-editing.md §4 items 3 and 5 to 7, ginsys/bronzeward#1271). A mounted pane with a fake client: the
// text each Save sends, the sentence that says why there is no form, and the one held document both views read. Every value is synthetic.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { forgetETag, FORM_SECRET_NOTE, FragmentPane, keepETag, MARKS_UNCONFIRMED, NO_SETTINGS, ROW_HOLDS_EMBEDDED, ROW_NOT_CHANGED } from "./drafts.tsx";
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

  test("a reference shows as its name and has no control; a setting the schema does not describe is Other settings, and a one-value setting is shown, not a control", async () => {
    await mount();
    await ready();
    expect(box.textContent).toContain("Reference reg/machine-token");
    expect([...box.querySelectorAll("label")].some((l) => l.textContent === "token")).toBe(false);
    expect(box.textContent).toContain("Other settings");
    // The second document's `enabled` is not in the schema's description of its kind: it stays raw. The list is rows now (item 4).
    expect(box.querySelector("pre")!.textContent).toContain("enabled: true");
    expect(control("certSANs 1").value).toBe("cp1.example.test");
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

  // ---- Lists and maps (ginsys/bronzeward#1271, build item 4): rows with moves and removes, and marks that follow their rows ----
  const LIST = ["machine:", "  certSANs:", "    - a.example.test # tail a", "    - b.example.test", "    - c.example.test", "  type: worker", ""].join("\n");
  const rowButton = (what: string, name: string, row: number, of: number) => box.querySelector(`button[aria-label="${what} ${name} row ${row} of ${of}"]`) as HTMLButtonElement;
  const marksArea = () => [...box.querySelectorAll("textarea")].find((t) => t.closest("label")?.textContent?.startsWith("Marks")) as HTMLTextAreaElement;
  const sentMarks = () => (submit.mock.calls.at(-1)![0] as { spec: { body: { marks: string[] | null } } }).spec.body.marks;
  const press = (b: Element | null | undefined) => act(async () => void (b as HTMLButtonElement).click());
  const withList = async (document = LIST) => {
    answers["/fragment-revisions/frv_c"] = revision("frv_c", document);
    await mount();
    await ready();
  };

  test("a list is rows of controls, each with Move up, Move down and Remove naming its row, the ends without the move off the list", async () => {
    await withList();
    expect(control("certSANs 1").value).toBe("a.example.test");
    expect(control("certSANs 3").value).toBe("c.example.test");
    expect(rowButton("Move up", "certSANs", 1, 3).disabled).toBe(true);
    expect(rowButton("Move down", "certSANs", 3, 3).disabled).toBe(true);
    for (const w of ["Move up", "Move down", "Remove"]) expect(rowButton(w, "certSANs", 2, 3).disabled, w).toBe(false);
    // A value is never in an id, a label of a button or a placeholder.
    for (const b of box.querySelectorAll('[data-testid="config-fields"] button')) expect(b.getAttribute("aria-label")).not.toMatch(/example/);
  });

  test("a move writes only the two rows, and the reverse move returns the stored text", async () => {
    await withList();
    await press(rowButton("Move down", "certSANs", 1, 3));
    await act(async () => void button("Save")!.click());
    expect(sentDocument()).toBe(LIST.replace("    - a.example.test # tail a\n    - b.example.test\n", "    - b.example.test\n    - a.example.test # tail a\n"));
  });

  test("a move and its reverse return the stored text", async () => {
    await withList();
    await press(rowButton("Move down", "certSANs", 1, 3));
    await press(rowButton("Move up", "certSANs", 2, 3));
    await act(async () => void button("Save")!.click());
    expect(sentDocument()).toBe(LIST);
  });

  test("after a move the focus stays on the moved row's own button, and on the other one where the row reached an end", async () => {
    await withList();
    await press(rowButton("Move down", "certSANs", 1, 3));
    expect(document.activeElement).toBe(rowButton("Move down", "certSANs", 2, 3));
    await press(rowButton("Move down", "certSANs", 2, 3));
    expect(document.activeElement).toBe(rowButton("Move up", "certSANs", 3, 3));
    await press(rowButton("Move up", "certSANs", 3, 3));
    await press(rowButton("Move up", "certSANs", 2, 3));
    expect(document.activeElement).toBe(rowButton("Move down", "certSANs", 1, 3));
  });

  test("a refused row change moves no focus, also when a value is typed afterwards", async () => {
    await withList("machine:\n  certSANs: [a.example.test, b.example.test # c\n  ]\n  type: worker\n");
    await act(async () => void control("type").focus());
    await press(rowButton("Remove", "certSANs", 1, 2));
    expect(document.activeElement).toBe(control("type"));
    await type(control("type"), "controlplane");
    expect(document.activeElement).toBe(control("type"));
  });

  test("a refused remove of a map row moves no focus either", async () => {
    await withList("apiVersion: v1alpha1\nkind: KubeAPIServerConfig\nenv: {K1: v1, K2: v2 # c\n  }\n");
    await act(async () => void control("K1").focus());
    await press(box.querySelector('button[aria-label="Remove env K2"]'));
    expect(box.querySelector('[data-testid="editor-note"]')!.textContent).toBe(ROW_NOT_CHANGED);
    await type(control("K1"), "v9");
    expect(document.activeElement).toBe(control("K1"));
  });

  test("a move of two identical rows moves the focus with the row", async () => {
    await withList("machine:\n  certSANs:\n    - same.example.test\n    - same.example.test\n    - other.example.test\n");
    await press(rowButton("Move down", "certSANs", 1, 3));
    expect(document.activeElement).toBe(rowButton("Move down", "certSANs", 2, 3));
  });

  test("a remove writes the text without that row, and an edit of a row's own value still changes only that value", async () => {
    await withList();
    await press(rowButton("Remove", "certSANs", 2, 3));
    await type(control("certSANs 2"), "z.example.test");
    await act(async () => void button("Save")!.click());
    expect(sentDocument()).toBe(LIST.replace("    - b.example.test\n", "").replace("c.example.test", "z.example.test"));
  });

  test("a refused row change writes nothing and says so", async () => {
    await withList("machine:\n  certSANs: [a.example.test, # gone\n    b.example.test]\n");
    await press(rowButton("Remove", "certSANs", 1, 2));
    expect(box.querySelector('[data-testid="editor-note"]')!.textContent).toBe(ROW_NOT_CHANGED);
    await act(async () => void button("Save")!.click());
    expect(sentDocument()).toBe("machine:\n  certSANs: [a.example.test, # gone\n    b.example.test]\n");
  });

  test("a map is rows of key and value with Remove, and a list of objects shows each row's own settings", async () => {
    const MAP = ["apiVersion: v1alpha1", "kind: KubeAPIServerConfig", "env:", "  K1: v1", "  K2: v2", ""].join("\n");
    await withList(MAP);
    expect(control("K2").value).toBe("v2");
    await press(box.querySelector('button[aria-label="Remove env K1"]'));
    await act(async () => void button("Save")!.click());
    expect(sentDocument()).toBe(MAP.replace("  K1: v1\n", ""));
  });

  test("a list of objects moves its rows whole", async () => {
    const MIRRORS = ["apiVersion: v1alpha1", "kind: RegistryMirrorConfig", "endpoints:", "  - url: https://m1.example.test", "    overridePath: true", "  - url: https://m2.example.test", ""].join("\n");
    await withList(MIRRORS);
    expect([...box.querySelectorAll('[role="group"][aria-label^="endpoints row"]')].map((g) => g.getAttribute("aria-label"))).toEqual(["endpoints row 1 of 2", "endpoints row 2 of 2"]);
    await press(rowButton("Move up", "endpoints", 2, 2));
    await act(async () => void button("Save")!.click());
    expect(sentDocument()).toBe(["apiVersion: v1alpha1", "kind: RegistryMirrorConfig", "endpoints:", "  - url: https://m2.example.test", "  - url: https://m1.example.test", "    overridePath: true", ""].join("\n"));
  });

  test("a mark set on a row still names that row after a move, and after a row above it is removed", async () => {
    await withList();
    await type(marksArea(), "doc[0]/machine/certSANs/2\ndoc[0]/machine/type");
    await press(rowButton("Remove", "certSANs", 1, 3));
    expect(marksArea().value).toBe("doc[0]/machine/certSANs/1\ndoc[0]/machine/type");
    await press(rowButton("Move up", "certSANs", 2, 2));
    expect(marksArea().value).toBe("doc[0]/machine/certSANs/0\ndoc[0]/machine/type");
    expect(box.querySelector('[data-testid="marks-unconfirmed"]')).toBeNull();
    await act(async () => void button("Save")!.click());
    expect(sentMarks()).toEqual(["doc[0]/machine/certSANs/0", "doc[0]/machine/type"]);
    expect(sentDocument()).toBe(LIST.replace("    - a.example.test # tail a\n    - b.example.test\n    - c.example.test\n", "    - c.example.test\n    - b.example.test\n"));
  });

  // A declaration of an embedded document names its holder by the same `doc[n]` path as a mark (ginsys/bronzeward#1294, hosted review):
  // a row change that would renumber or remove a declared row leaves the declaration naming another place, so it is refused.
  const EMB = ["apiVersion: v1alpha1", "kind: KubeAPIServerConfig", "extraArgs:", "  example:", "    - '{\"k\": \"v\"}'", "    - plain", "    - tail", ""].join("\n");
  const withEmbedded = async (...paths: string[]) => {
    answers["/fragment-revisions/frv_c"] = { ...revision("frv_c", EMB), declarations: { references: {}, embedded: paths.map((path) => ({ path, format: "json" })) } };
    await mount();
    await ready();
  };
  const sentEmbedded = () => (submit.mock.calls.at(-1)![0] as { spec: { body: { declarations: { embedded: unknown[] } | null } } }).spec.body.declarations?.embedded;
  const arg = (what: string, row: number) => rowButton(what, "extraArgs example", row, 3);

  test("a move of a row that holds a declared embedded document, or of the row it swaps with, is refused", async () => {
    await withEmbedded("doc[0]/extraArgs/example/0");
    await press(arg("Move down", 1));
    expect(box.querySelector('[data-testid="editor-note"]')!.textContent).toBe(ROW_HOLDS_EMBEDDED);
    await press(arg("Move up", 2));
    expect(box.querySelector('[data-testid="editor-note"]')!.textContent).toBe(ROW_HOLDS_EMBEDDED);
    await act(async () => void button("Save")!.click());
    expect(sentDocument()).toBe(EMB);
    expect(sentEmbedded()).toEqual([{ path: "doc[0]/extraArgs/example/0", format: "json" }]);
  });

  test("a remove of the declared row, or of a row above it, is refused; a remove below it is written, with the declaration unchanged", async () => {
    await withEmbedded("doc[0]/extraArgs/example/1");
    await press(arg("Remove", 2));
    expect(box.querySelector('[data-testid="editor-note"]')!.textContent).toBe(ROW_HOLDS_EMBEDDED);
    await press(arg("Remove", 1));
    expect(box.querySelector('[data-testid="editor-note"]')!.textContent).toBe(ROW_HOLDS_EMBEDDED);
    await press(arg("Remove", 3));
    expect(box.querySelector('[data-testid="editor-note"]')?.textContent).not.toBe(ROW_HOLDS_EMBEDDED);
    await act(async () => void button("Save")!.click());
    expect(sentDocument()).toBe(EMB.replace("    - tail\n", ""));
    expect(sentEmbedded()).toEqual([{ path: "doc[0]/extraArgs/example/1", format: "json" }]);
  });

  test("a row change in a list no declaration names is written, with the declarations unchanged", async () => {
    await withEmbedded("doc[0]/other/0");
    await press(arg("Move down", 2));
    await act(async () => void button("Save")!.click());
    expect(sentDocument()).toBe(EMB.replace("    - plain\n    - tail\n", "    - tail\n    - plain\n"));
    expect(sentEmbedded()).toEqual([{ path: "doc[0]/other/0", format: "json" }]);
  });

  test("a mark on a removed row blocks Save until it is removed, and only a Remove mark is offered for it", async () => {
    await withList();
    await type(marksArea(), "doc[0]/machine/certSANs/1/x\ndoc[0]/machine/certSANs/2");
    await press(rowButton("Remove", "certSANs", 2, 3));
    expect(marksArea().value).toBe("doc[0]/machine/certSANs/1");
    const wait = box.querySelector('[data-testid="marks-unconfirmed"]')!;
    expect(wait.textContent).toContain("doc[0]/machine/certSANs/1/x");
    expect(wait.textContent).toContain("Its row was removed.");
    expect([...wait.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Remove mark"]);
    const sends = submit.mock.calls.length;
    await act(async () => void button("Save")!.click());
    expect(submit.mock.calls.length).toBe(sends);
    expect(box.querySelector('[data-testid="editor-note"]')!.textContent).toBe(MARKS_UNCONFIRMED);
    await press([...wait.querySelectorAll("button")].find((b) => b.textContent === "Remove mark"));
    expect(box.querySelector('[data-testid="marks-unconfirmed"]')).toBeNull();
    await act(async () => void button("Save")!.click());
    expect(sentMarks()).toEqual(["doc[0]/machine/certSANs/1"]);
  });

  test("a mark the page cannot address with certainty waits, and Keep mark sends it as typed", async () => {
    await withList();
    await type(marksArea(), "doc[0]/machine/certSANs/01");
    await press(rowButton("Move down", "certSANs", 1, 3));
    expect(marksArea().value).toBe("");
    const wait = box.querySelector('[data-testid="marks-unconfirmed"]')!;
    expect(wait.textContent).toContain("The page cannot tell which row it names now.");
    await press([...wait.querySelectorAll("button")].find((b) => b.textContent === "Keep mark"));
    expect(marksArea().value).toBe("doc[0]/machine/certSANs/01\n");
    await act(async () => void button("Save")!.click());
    expect(sentMarks()).toEqual(["doc[0]/machine/certSANs/01"]);
  });

  test("Revert to base drops the marks that wait with the marks", async () => {
    answers["/fragments/frg_c"] = { id: "frg_c", revision: "frv_b", headRevision: 1 };
    answers["/fragment-revisions/frv_b"] = revision("frv_b", "machine:\n  type: controlplane\n");
    await withList();
    await type(marksArea(), "doc[0]/machine/certSANs/1");
    await press(rowButton("Remove", "certSANs", 2, 3));
    expect(box.querySelector('[data-testid="marks-unconfirmed"]')).not.toBeNull();
    await act(async () => void button("Revert to base")!.click());
    await until(() => control("type")?.value === "controlplane");
    expect(box.querySelector('[data-testid="marks-unconfirmed"]')).toBeNull();
  });

  test("the row buttons are off while the draft is not open", async () => {
    answers["/fragment-revisions/frv_c"] = revision("frv_c", LIST);
    await mount(draftOf("discarded"));
    await ready();
    for (const b of box.querySelectorAll('[data-testid="config-fields"] button')) expect((b as HTMLButtonElement).disabled).toBe(true);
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
