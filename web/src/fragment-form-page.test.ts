// @vitest-environment happy-dom
// The fragment editor shows a Talos document as fields where the draft's cluster has a schema, and the text where it has none
// (docs/spec/configuration-editing.md §4 items 3 and 5 to 7, ginsys/bronzeward#1271). A mounted pane with a fake client: the
// text each Save sends, the sentence that says why there is no form, and the one held document both views read. Every value is synthetic.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { ADD_ALREADY_NAMED, forgetETag, FORM_SECRET_NOTE, FragmentPane, keepETag, MARKS_UNCONFIRMED, NO_SETTINGS, ROW_HOLDS_EMBEDDED, ROW_NOT_CHANGED } from "./drafts.tsx";
import { ADD_NEEDS_VALUE, ADD_NOT_WHOLE, ADD_SEPARATOR, KEY_REFUSALS } from "./config-add.tsx";
import { unsaved, WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { ShellContext } from "./shell.tsx";
import { BAD_REFERENCE_NAME, NO_KIND_LIST, PARTIAL_LIST, SHARED_NO_SECRET } from "./config-fields.tsx";
import { NO_SECRET_LIST } from "./parsed-document.ts";
import * as secretList from "./talos-secret-fields.ts";
import { until as waitFor } from "./test-until.ts";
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
const revision = (id: string, document: string, layer = "role") => ({ id, cluster: "cl_a", name: "cfg", layer, document, declarations: { references: {}, embedded: [] }, author: "idn_a", createdAt: "2026-11-02T00:00:00Z" });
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
    vi.restoreAllMocks();
  });
  // `fresh`: the pane of a new fragment, which has no entry.
  const mount = (draft: never = draftOf(), fresh = false) =>
    act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["author"], offline: false } }, h(ReadsProvider, { value: reads }, h(FragmentPane, { draft, entry: fresh ? undefined : (entry as never), seeChange: () => {} }))))));
  // The schema is a lazy chunk and the entry's text a read: wait for the state asserted, never a fixed time.
  const until = (ok: () => boolean) => waitFor(ok, box);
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

  // ginsys/bronzeward#1543, step 1: an existing fragment's form says who gets it and what its layer does, and offers no sharing.
  test("an existing fragment's form says who gets it and what its layer does, with the sentence for its own layer and none on sharing", async () => {
    await mount();
    await ready();
    expect(box.querySelector('[data-testid="who-gets-fragment"]')?.textContent).toContain("A machine gets a fragment only when its assignment selects the fragment");
    expect(box.querySelector('[data-testid="layer-sentence"]')?.textContent).toContain("from global first to override last");
    expect(box.querySelector('[data-testid="layer-use"]')?.textContent).toBe("For settings of the control planes, or of the workers.");
    expect(box.querySelector('[data-testid="shared-fragment-sentence"]')).toBeNull();
  });

  // A held layer outside the six (the server accepts only the six) shows no line and never throws: "__proto__" once returned Object.prototype.
  test("a held layer that is no layer name shows no line for it and renders", async () => {
    answers["/fragment-revisions/frv_c"] = revision("frv_c", DOC, "__proto__");
    await mount();
    await ready();
    expect(box.querySelector('[data-testid="layer-use"]')?.textContent).toBe("");
    expect(box.querySelector('[data-testid="layer-sentence"]')).not.toBeNull();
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

  // A new fragment starts with the kinds of document to choose from (ginsys/bronzeward#1359, new-document-page.test.ts); the text is one press away.
  test("a fragment with no settings yet offers the kinds, and its text, one press away, says that it has none", async () => {
    await mount(draftOf(), true);
    await until(() => box.querySelector('[data-testid="new-document"] [data-testid="kinds"]') !== null);
    expect(box.querySelector('[data-testid="no-form"]')).toBeNull();
    await act(async () => void button("Edit as text")!.click());
    expect(box.querySelector('[data-testid="no-form"]')!.textContent).toBe(NO_SETTINGS);
    expect(area().value).toBe("");
  });

  test("a text typed into the text area never turns into the fields under the keys, though it parses", async () => {
    await mount(draftOf(), true);
    await until(() => button("Edit as text") !== undefined);
    await act(async () => void button("Edit as text")!.click());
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
    // Mark as secret has no aria-label: its name is its text, and its field's label describes it.
    for (const b of box.querySelectorAll('[data-testid="config-fields"] button')) expect(b.getAttribute("aria-label") ?? b.textContent).not.toMatch(/example/);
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

  // ---- Secret fields (ginsys/bronzeward#1271, build item 5b): a reference control and never a value box, Mark as secret, and the
  // list of the other text values before Save ----
  const SENTINEL = "SYNTH-SENTINEL-VALUE";
  const REG = ["apiVersion: v1alpha1", "kind: RegistryAuthConfig", "name: registry.example.test", "username: !bwref reg/user", `password: ${SENTINEL} # tail`, ""].join("\n");
  const KEYS = [
    "apiVersion: v1alpha1", "kind: RawVolumeConfig", "name: raw", "encryption:", "  provider: luks2", "  keys:",
    "    - slot: 0", "      static:", `        passphrase: ${SENTINEL}-A`, "    - slot: 1", "      static:", `        passphrase: ${SENTINEL}-B`, "",
  ].join("\n");
  const open = async (document: string, references: Record<string, unknown> = {}) => {
    answers["/fragment-revisions/frv_c"] = { ...revision("frv_c", document), declarations: { references, embedded: [] } };
    await mount();
    await ready();
  };
  type Body = { document: string; marks: string[] | null; declarations: { references: Record<string, unknown> } | null };
  const sentBody = () => (submit.mock.calls.at(-1)![0] as { spec: { body: Body } }).spec.body;
  const save = () => press(button("Save"));
  const secrets = () => [...box.querySelectorAll('[data-testid="secret-field"]')] as HTMLElement[];
  const within = (el: Element, label: string) => {
    const l = [...el.querySelectorAll("label")].find((x) => x.textContent === label)!;
    return el.querySelector(`[id="${l.htmlFor}"]`) as HTMLInputElement | HTMLSelectElement;
  };
  const buttonIn = (el: Element, label: string) => [...el.querySelectorAll("button")].find((b) => b.textContent === label) as HTMLButtonElement | undefined;
  const refer = async (el: Element, name: string) => {
    await type(within(el, "Reference name"), name);
    await press(buttonIn(el, "Use this reference"));
  };
  // Every place a stored value must not reach outside the text editor: an input's value, any attribute, browser storage.
  const leaks = (needle: string) => {
    const found: string[] = [];
    for (const el of box.querySelectorAll("*")) {
      if (el instanceof HTMLTextAreaElement) continue;
      for (const a of el.getAttributeNames()) if (el.getAttribute(a)!.includes(needle)) found.push(`${el.tagName} ${a}`);
      if ((el instanceof HTMLInputElement || el instanceof HTMLSelectElement) && el.value.includes(needle)) found.push(`${el.tagName} value`);
    }
    if (JSON.stringify({ ...localStorage }).includes(needle) || JSON.stringify({ ...sessionStorage }).includes(needle)) found.push("storage");
    return found;
  };

  test("a listed field has no value box: a plain value is neither in a control nor printed, logged or sent apart from the text", async () => {
    const logs = (["log", "info", "warn", "error", "debug"] as const).map((m) => vi.spyOn(console, m));
    await open(REG);
    expect(secrets().length).toBe(2);
    expect([...box.querySelectorAll("label")].some((l) => l.textContent === "password")).toBe(false);
    expect(box.querySelector('[data-testid="config-fields"]')!.textContent).not.toContain(SENTINEL);
    expect(leaks(SENTINEL)).toEqual([]);
    expect(JSON.stringify(logs.flatMap((l) => l.mock.calls))).not.toContain(SENTINEL);
    expect(submit).not.toHaveBeenCalled();
    await save();
    expect(sentDocument()).toBe(REG);
    const spec = (submit.mock.calls.at(-1)![0] as { spec: Record<string, unknown> }).spec;
    expect(JSON.stringify({ ...spec, body: { ...(spec["body"] as object), document: "" } })).not.toContain(SENTINEL);
  });

  test("a listed field in a list row has no value box, and neither has a row under a listed path", async () => {
    await open(KEYS);
    expect(secrets().length).toBe(2);
    expect(form()!.textContent).not.toContain(SENTINEL);
    expect(leaks(SENTINEL)).toEqual([]);
  });

  test("a map row under a listed path has no value box", async () => {
    await open(["apiVersion: v1alpha1", "kind: KubeNodeConfig", "annotations:", `  example.test/note: ${SENTINEL}`, "labels:", "  tier: edge", ""].join("\n"));
    expect(secrets().length).toBe(1);
    expect(form()!.textContent).not.toContain(SENTINEL);
    expect(leaks(SENTINEL)).toEqual([]);
    expect(control("tier").value).toBe("edge");
  });

  test.each([
    ["a block file content", ["apiVersion: v1alpha1", "kind: ExtensionServiceConfig", "name: svc", "configFiles:", "  - mountPath: /etc/x", "    content: |", `      ${SENTINEL}`, ""]],
    ["a free-form object under a listed path", ["apiVersion: v1alpha1", "kind: KubeEtcdEncryptionConfig", "config:", "  resources:", `    - secret: ${SENTINEL}`, ""]],
    ["a list kept raw by one row, holding a listed field", ["apiVersion: v1alpha1", "kind: RawVolumeConfig", "name: raw", "encryption:", "  keys:", "    - static:", `        passphrase: ${SENTINEL}`, "    - unknownKey: 1", ""]],
    ["a flow map that holds a listed field", [`{apiVersion: v1alpha1, kind: RegistryAuthConfig, name: x, password: ${SENTINEL}, extra: 1}`, ""]],
    ["a document kept raw whole, holding a listed field", ["--- !x", "apiVersion: v1alpha1", "kind: RegistryAuthConfig", `password: ${SENTINEL}`, ""]],
    ["a merge key that brings a listed field", ["apiVersion: v1alpha1", "kind: RegistryAuthConfig", "<<:", `  password: ${SENTINEL}`, ""]],
    ["a merge key inside a document kept raw whole", [`{apiVersion: v1alpha1, kind: RegistryAuthConfig, <<: {password: ${SENTINEL}}}`, ""]],
    ["a tagged root of a kind with no list", ["--- !x", "apiVersion: v1alpha1", "kind: KubeSpanEndpoints", "extraAnnouncedEndpoints:", `  - ${SENTINEL}`, ""]],
  ])("the form prints no value of %s", async (_, lines) => {
    await open(lines.join("\n"));
    expect(form()!.textContent).not.toContain(SENTINEL);
    expect(leaks(SENTINEL)).toEqual([]);
  });

  test("Use this reference writes the tag and the declaration together in one Save", async () => {
    await open(REG, { "reg/user": { kind: "string", version: 1 } });
    expect(secrets()[0]!.textContent).toContain("Reference reg/user");
    await refer(secrets()[1]!, "reg/pass");
    await save();
    expect(sentBody().document).toBe(REG.replace(SENTINEL, "!bwref reg/pass"));
    expect(sentBody().declarations!.references).toEqual({ "reg/user": { kind: "string", version: 1 }, "reg/pass": { kind: "string", version: 1 } });
  });

  test("renaming a reference moves its declaration, and the old name is left undeclared only where the text uses it no more", async () => {
    await open(REG, { "reg/user": { kind: "string", version: 1 } });
    await refer(secrets()[0]!, "reg/other");
    await save();
    expect(sentBody().document).toBe(REG.replace("reg/user", "reg/other"));
    expect(Object.keys(sentBody().declarations!.references)).toEqual(["reg/other"]);
  });

  test("renaming a reference and renaming it back returns the stored text and declarations", async () => {
    await open(REG, { "reg/user": { kind: "string", version: 1 } });
    await refer(secrets()[0]!, "reg/other");
    await refer(secrets()[0]!, "reg/user");
    await save();
    expect(sentBody().document).toBe(REG);
    expect(sentBody().declarations!.references).toEqual({ "reg/user": { kind: "string", version: 1 } });
  });

  test("a name that is declared already keeps its declaration when it is used for another field", async () => {
    await open(REG, { "reg/user": { kind: "string", version: 3, encoding: "base64" } });
    await refer(secrets()[1]!, "reg/user");
    await save();
    expect(sentBody().declarations!.references).toEqual({ "reg/user": { kind: "string", version: 3, encoding: "base64" } });
  });

  test("a declaration changed in the table after the name was typed is not put back by the control", async () => {
    await open(REG, { "reg/user": { kind: "string", version: 1 } });
    await type(within(secrets()[1]!, "Reference name"), "reg/user");
    await type(within(secrets()[1]!, "Version"), "2");
    await type(box.querySelector('input[aria-label="Version of reg/user"]')!, "5");
    await press(buttonIn(secrets()[1]!, "Use this reference"));
    await save();
    expect(sentBody().declarations!.references["reg/user"]).toEqual({ kind: "string", version: 5 });
  });

  test("a field under a key no mark can address offers no Mark as secret", async () => {
    await open(["apiVersion: v1alpha1", "kind: KubeAPIServerConfig", "env:", "  plain: v1", '  "a|b": v2', '  "c\\nd": v3', ""].join("\n"));
    const rows = [...form()!.querySelectorAll('[role="group"][aria-label^="env "]')];
    expect(rows.map((r) => buttonIn(r, "Mark as secret") !== undefined)).toEqual([true, false, false]);
  });

  test("the list before Save counts every value under a key it cannot mark", async () => {
    await open(["machine:", "  type: worker", "  nodeLabels:", '    "a|b":', "      x: one", "      y: two", ""].join("\n"));
    expect(unmarked().textContent).toContain('cannot be marked here: 2.');
    expect(listedPaths()).toEqual(["doc[0]/machine/type"]);
  });

  test("the control declares the chosen version and encoding, and says where a new value is entered", async () => {
    await open(REG);
    const pass = secrets()[1]!;
    expect(pass.textContent).toContain("A new secret value is not entered here");
    await type(within(pass, "Version"), "3");
    await type(within(pass, "Encoding"), "base64");
    await refer(pass, "reg/pass");
    await save();
    expect(sentBody().declarations!.references["reg/pass"]).toEqual({ kind: "string", version: 3, encoding: "base64" });
  });

  test("a name outside the grammar writes nothing", async () => {
    await open(REG);
    for (const bad of ["", "Reg/Pass", "reg/", "/reg", "reg pass", "-reg", "reg_1"]) await refer(secrets()[1]!, bad);
    expect(secrets()[1]!.textContent).toContain(BAD_REFERENCE_NAME);
    await save();
    expect(sentBody().document).toBe(REG);
    expect(sentBody().declarations).toBeNull();
  });

  test("a shared fragment offers no reference control and no Mark as secret", async () => {
    answers["/fragment-revisions/frv_c"] = revision("frv_c", REG);
    const shared = { ...entry, scope: "library" };
    await act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["author"], offline: false } }, h(ReadsProvider, { value: reads }, h(FragmentPane, { draft: draftOf(), entry: shared as never, seeChange: () => {} }))))));
    await ready();
    expect(secrets()[1]!.textContent).toContain(SHARED_NO_SECRET);
    expect(button("Use this reference")).toBeUndefined();
    expect(button("Mark as secret")).toBeUndefined();
  });

  const sanRow = (n: number, of = 3) => box.querySelector(`[role="group"][aria-label="certSANs row ${n} of ${of}"]`)!;

  test("Mark as secret adds the field's path once, and the field then has no value box", async () => {
    await open(LIST);
    await press(buttonIn(sanRow(2), "Mark as secret"));
    expect(marksArea().value).toBe("doc[0]/machine/certSANs/1\n");
    expect(buttonIn(sanRow(2), "Mark as secret")).toBeUndefined();
    expect(sanRow(2).querySelector("input")).toBeNull();
    expect(form()!.textContent).not.toContain("b.example.test");
    expect(leaks("b.example.test")).toEqual([]);
    await save();
    expect(sentMarks()).toEqual(["doc[0]/machine/certSANs/1"]);
    expect(sentDocument()).toBe(LIST);
  });

  test("a mark made on a row follows it through a move, and blocks Save once the row is removed", async () => {
    await open(LIST);
    await press(buttonIn(sanRow(2), "Mark as secret"));
    await press(rowButton("Move down", "certSANs", 2, 3));
    expect(marksArea().value).toBe("doc[0]/machine/certSANs/2\n");
    expect(form()!.textContent).not.toContain("b.example.test");
    await press(rowButton("Remove", "certSANs", 3, 3));
    const sends = submit.mock.calls.length;
    await save();
    expect(submit.mock.calls.length).toBe(sends);
    expect(box.querySelector('[data-testid="editor-note"]')!.textContent).toBe(MARKS_UNCONFIRMED);
  });

  test("a typed mark hides the value in the fields and in Other settings, and removing the line brings it back", async () => {
    await open(["machine:", "  type: worker", "  unknown:", `    note: ${SENTINEL}`, "  certSANs:", `    - ${SENTINEL}-san`, ""].join("\n"));
    expect(form()!.textContent).toContain(SENTINEL);
    await type(marksArea(), "doc[0]/machine/unknown/note\ndoc[0]/machine/certSANs");
    expect(form()!.textContent).not.toContain(SENTINEL);
    expect(leaks(SENTINEL)).toEqual([]);
    await type(marksArea(), "");
    expect(control("certSANs 1").value).toBe(`${SENTINEL}-san`);
  });

  test("a contract whose secret list does not load shows the text editor and its sentence, never a value box", async () => {
    vi.spyOn(secretList, "secretFieldsFor").mockResolvedValue({ list: false, reason: "asset-missing", contract: "v1.14" });
    answers["/fragment-revisions/frv_c"] = revision("frv_c", REG);
    await mount();
    await until(() => box.querySelector('[data-testid="no-form"]') !== null);
    expect(box.querySelector('[data-testid="no-form"]')!.textContent).toBe(NO_SECRET_LIST);
    expect(form()).toBeNull();
    expect(area().value).toBe(REG);
    expect(button("Edit as fields")).toBeUndefined();
  });

  test("no field shows while the list is still loading", async () => {
    vi.spyOn(secretList, "secretFieldsFor").mockReturnValue(new Promise(() => {}));
    answers["/fragment-revisions/frv_c"] = revision("frv_c", REG);
    await mount();
    for (let i = 0; i < 20; i++) await act(async () => void (await new Promise((r) => setTimeout(r, 20))));
    expect(form()).toBeNull();
    expect(area().value).toBe(REG);
  });

  const unmarked = () => box.querySelector('[data-testid="unmarked"]') as HTMLElement;
  const listedPaths = () => [...unmarked().querySelectorAll("li code")].map((c) => c.textContent);

  test("the list before Save names each unmarked text value by its path alone, and flags a listed field that holds a plain value", async () => {
    await open(REG);
    expect(listedPaths()).toEqual(["doc[0]/name", "doc[0]/password"]);
    expect(unmarked().textContent).not.toContain(SENTINEL);
    expect(unmarked().textContent).not.toContain("registry.example.test");
    const [name, password] = [...unmarked().querySelectorAll("li")];
    expect(password!.textContent).toContain("listed secret field");
    expect(name!.textContent).not.toContain("listed secret field");
    expect(unmarked().textContent).toContain("does not find every secret");
    // It sits above Save, in the text editor too.
    expect(unmarked().compareDocumentPosition(button("Save")!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    await press(button("Edit as text"));
    expect(listedPaths()).toEqual(["doc[0]/name", "doc[0]/password"]);
    await press(buttonIn([...unmarked().querySelectorAll("li")][1]!, "Mark as secret"));
    expect(listedPaths()).toEqual(["doc[0]/name"]);
    expect(marksArea().value).toBe("doc[0]/password\n");
  });

  // A mark for a document embedded in a string takes in part of that string only: the rest is stored as written, so the list names
  // the value (ginsys/bronzeward#1271, the gap ginsys/bronzeward#1299 left). The form still shows no value of it.
  test("a string marked only for a document embedded in it stays in the list, said to be marked in part, and the form keeps hiding it", async () => {
    await open(["machine:", "  type: worker", "  certSANs:", `    - '{"k": "v", "rest": "${SENTINEL}"}'`, ""].join("\n"));
    await type(marksArea(), "doc[0]/machine/certSANs/0|json/k");
    expect(listedPaths()).toEqual(["doc[0]/machine/type", "doc[0]/machine/certSANs/0"]);
    const row = [...unmarked().querySelectorAll("li")][1]!;
    expect(row.textContent).toContain("marked in part");
    expect(buttonIn(row, "Mark as secret")).toBeUndefined();
    expect(unmarked().textContent).not.toContain(SENTINEL);
    expect(form()!.textContent).not.toContain(SENTINEL);
    expect(leaks(SENTINEL)).toEqual([]);
    // The mark of the whole value takes it out of the list.
    await type(marksArea(), "doc[0]/machine/certSANs/0|json/k\ndoc[0]/machine/certSANs/0");
    expect(listedPaths()).toEqual(["doc[0]/machine/type"]);
  });

  test("the list names every value of a large fragment", async () => {
    await open(["machine:", "  certSANs:", ...Array.from({ length: 300 }, (_, i) => `    - h${i}.example.test`), ""].join("\n"));
    expect(listedPaths().length).toBe(300);
    expect(unmarked().textContent).toContain("300");
  });

  test("a text that does not parse says its values cannot be listed", async () => {
    answers["/fragment-revisions/frv_c"] = revision("frv_c", "machine:\n  type: [unclosed\n");
    await mount();
    await until(() => box.querySelector('[data-testid="no-form"]') !== null);
    expect(unmarked().textContent).toContain("cannot be listed");
    expect(unmarked().querySelector("li")).toBeNull();
  });

  test("a partial kind says the list does not cover every field, and no sentence says the list is complete", async () => {
    await open("apiVersion: v1alpha1\nkind: KubeAPIServerConfig\nenv:\n  K1: v1\n");
    expect(form()!.textContent).toContain(PARTIAL_LIST);
    expect(box.textContent).not.toMatch(/complete/i);
    expect(control("K1").value).toBe("v1");
  });

  test("a complete kind carries no coverage sentence", async () => {
    await open(REG);
    expect(form()!.textContent).not.toContain(PARTIAL_LIST);
    expect(box.textContent).not.toMatch(/complete/i);
  });

  test("a kind with no list shows no field and no value box, only the sentence", async () => {
    await open(`apiVersion: v1alpha1\nkind: KubeSpanEndpoints\nextraAnnouncedEndpoints:\n  - ${SENTINEL}\n`);
    expect(form()!.textContent).toContain(NO_KIND_LIST);
    expect(form()!.querySelector("input")).toBeNull();
    expect(form()!.textContent).not.toContain(SENTINEL);
  });

  // ---- Adds (ginsys/bronzeward#1271, build item 4b): a row, a key, a setting; the secret decision from the whole new path ----
  const adder = (title: string) => box.querySelector(`[data-testid="add"] [role="group"][aria-label="${title}"]`) as HTMLElement;
  const labelled = (el: Element, label: string) => [...el.querySelectorAll("label")].some((l) => l.textContent === label);
  const addIn = (el: Element) => press(buttonIn(el, "Add"));
  const NODE = ["apiVersion: v1alpha1", "kind: KubeNodeConfig", "labels:", "  tier: edge", "annotations: {}", ""].join("\n");

  // One Save per case: the fake client leaves a Save open, and the pane sends no second one meanwhile.
  test("a row added to a list is the only change Save sends", async () => {
    await withList();
    const a = adder("Add a row to certSANs");
    expect(a.closest("details")!.open).toBe(false);
    const before = listedPaths();
    await type(within(a, "Value"), "d.example.test");
    // Nothing is written before the press: the list of the held text's values is as it was.
    expect(listedPaths()).toEqual(before);
    await addIn(a);
    expect(control("certSANs 4").value).toBe("d.example.test");
    // The control starts again for the next row, with the focus on its title.
    expect((within(adder("Add a row to certSANs"), "Value") as HTMLInputElement).value).toBe("");
    expect(document.activeElement).toBe(adder("Add a row to certSANs").closest("details")!.querySelector("summary"));
    await save();
    expect(sentDocument()).toBe(LIST.replace("    - c.example.test\n", "    - c.example.test\n    - d.example.test\n"));
  });

  test("an added row that is removed again leaves the stored text", async () => {
    await withList();
    await type(within(adder("Add a row to certSANs"), "Value"), "d.example.test");
    await addIn(adder("Add a row to certSANs"));
    await press(rowButton("Remove", "certSANs", 4, 4));
    await save();
    expect(sentDocument()).toBe(LIST);
  });

  test("an empty value is not written", async () => {
    await withList();
    await addIn(adder("Add a row to certSANs"));
    expect(adder("Add a row to certSANs").textContent).toContain(ADD_NEEDS_VALUE);
    await save();
    expect(sentDocument()).toBe(LIST);
  });

  // ginsys/bronzeward#1443 row 2, red first: a separator in a whole-number value is named as a separator.
  test("a whole-number value that holds a line separator names the separator, not a whole number", async () => {
    await open("apiVersion: v1alpha1\nkind: WireguardConfig\nname: wg0\n");
    const a = adder("Add a setting to document 1");
    await type(within(a, "Setting"), "mtu");
    for (const sep of [0x0085, 0x2028, 0x2029]) {
      await type(within(a, "Value"), `1${String.fromCharCode(sep)}`);
      await addIn(a);
      expect(a.textContent, sep.toString(16)).toContain(ADD_SEPARATOR);
    }
    await type(within(a, "Value"), "ten");
    await addIn(a);
    expect(a.textContent).toContain(ADD_NOT_WHOLE);
    expect(a.textContent).not.toContain(ADD_SEPARATOR);
  });

  test("a map takes its key first, and a refused key shows no box for a value", async () => {
    await open(NODE);
    const a = adder("Add a key to labels");
    expect(labelled(a, "Value")).toBe(false);
    for (const [key, why] of [["tier", "duplicate"], ["<<", "reserved"], ["$patch", "reserved"], ["a|b", "bar"], [" a", "spaces"]] as const) {
      await type(within(a, "Key"), key);
      expect(a.textContent, key).toContain(KEY_REFUSALS[why]);
      expect(labelled(a, "Value"), key).toBe(false);
      expect(buttonIn(a, "Add"), key).toBeUndefined();
    }
    await type(within(a, "Key"), "123");
    await type(within(a, "Value"), "x");
    await addIn(a);
    await save();
    expect(sentDocument()).toBe(NODE.replace("  tier: edge\n", "  tier: edge\n  '123': x\n"));
  });

  test("a key that makes the path a listed one takes a reference only, and what was typed as a value is dropped", async () => {
    // The files of the legacy document are not in this schema, so the map under a listed path is the annotations one.
    await open(NODE);
    const a = adder("Add a key to annotations");
    await type(within(a, "Key"), "example.test/note");
    expect(labelled(a, "Value")).toBe(false);
    expect(labelled(a, "Reference name")).toBe(true);
    expect(buttonIn(a, "Add")).toBeUndefined();
    await type(within(a, "Reference name"), "reg/note");
    await press(buttonIn(a, "Add this reference"));
    await save();
    expect(sentBody().document).toBe(NODE.replace("annotations: {}", "annotations:\n  example.test/note: !bwref reg/note"));
    expect(sentBody().declarations!.references).toEqual({ "reg/note": { kind: "string", version: 1 } });
  });

  test("an absent listed setting takes a reference only, and one press writes it with its declaration", async () => {
    await open("machine:\n  type: worker\n");
    const a = adder("Add a setting to machine");
    await type(within(a, "Setting"), "token");
    expect(labelled(a, "Value")).toBe(false);
    expect(buttonIn(a, "Add")).toBeUndefined();
    // Nothing is written yet: the table of the held text's references is empty.
    expect(box.textContent).toContain("References in this documentNone.");
    await type(within(a, "Reference name"), "reg/token");
    await press(buttonIn(a, "Add this reference"));
    await save();
    expect(sentBody().document).toBe("machine:\n  type: worker\n  token: !bwref reg/token\n");
    expect(sentBody().declarations!.references).toEqual({ "reg/token": { kind: "string", version: 1 } });
  });

  test("a value typed for one setting is gone when a listed one is picked, and back again", async () => {
    await open("apiVersion: v1alpha1\nkind: WireguardConfig\nmtu: 1400\n");
    const a = adder("Add a setting to document 1");
    await type(within(a, "Setting"), "name");
    await type(within(a, "Value"), SENTINEL);
    await type(within(a, "Setting"), "privateKey");
    expect(labelled(a, "Value")).toBe(false);
    expect(leaks(SENTINEL)).toEqual([]);
    await type(within(a, "Setting"), "name");
    expect((within(a, "Value") as HTMLInputElement).value).toBe("");
  });

  test("the settings offered are those the text does not hold, also not one shown under Other settings, and no naming one", async () => {
    await open("apiVersion: v1alpha1\nkind: RegistryAuthConfig\nname: !x tagged\n");
    const options = [...(within(adder("Add a setting to document 1"), "Setting") as HTMLSelectElement).options].map((o) => o.value);
    expect(options).not.toContain("name");
    expect(options).not.toContain("apiVersion");
    expect(options).not.toContain("kind");
    expect(options).toContain("password");
  });

  test("an absent chain of objects is written whole by one press, down to its value", async () => {
    await open("machine:\n  type: worker\n");
    const a = adder("Add a setting to machine");
    await type(within(a, "Setting"), "features");
    // No empty object is written for the pick: the fields show no group for it.
    expect([...form()!.querySelectorAll("h6")].map((x) => x.textContent)).not.toContain("features");
    const inner = [...a.querySelectorAll("label")].filter((l) => l.textContent === "Setting")[1]!;
    await type(a.querySelector(`[id="${inner.htmlFor}"]`)!, "diskQuotaSupport");
    await press(within(a, "Value"));
    await addIn(a);
    await save();
    expect(sentDocument()).toBe("machine:\n  type: worker\n  features:\n    diskQuotaSupport: true\n");
  });

  test("a row of a list of objects is made of one setting, and a listed one inside it takes a reference only", async () => {
    await open(["apiVersion: v1alpha1", "kind: RawVolumeConfig", "name: raw", "encryption:", "  provider: luks2", "  keys:", "    - slot: 0", ""].join("\n"));
    const a = adder("Add a row to keys");
    await type(within(a, "Setting"), "static");
    const inner = [...a.querySelectorAll("label")].filter((l) => l.textContent === "Setting")[1]!;
    await type(a.querySelector(`[id="${inner.htmlFor}"]`)!, "passphrase");
    expect(labelled(a, "Value")).toBe(false);
    await type(within(a, "Reference name"), "reg/key");
    await press(buttonIn(a, "Add this reference"));
    await save();
    expect(sentBody().document).toContain("    - slot: 0\n    - static:\n        passphrase: !bwref reg/key\n");
  });

  test("a mark or a declared embedded document that already names the new place refuses the add", async () => {
    for (const mark of ["doc[0]/machine/certSANs/3", "doc[0]/machine/certSANs/3/x", "doc[0]/machine/certSANs/3|yaml/a"]) {
      await withList();
      await type(marksArea(), mark);
      await type(within(adder("Add a row to certSANs"), "Value"), "d.example.test");
      await addIn(adder("Add a row to certSANs"));
      expect(box.querySelector('[data-testid="editor-note"]')!.textContent, mark).toBe(ADD_ALREADY_NAMED);
      await save();
      expect(sentDocument(), mark).toBe(LIST);
      expect(sentMarks(), mark).toEqual([mark]);
      await act(async () => root.unmount());
      root = createRoot(box);
    }
    // A declaration of an embedded document alone refuses it too.
    answers["/fragment-revisions/frv_c"] = { ...revision("frv_c", LIST), declarations: { references: {}, embedded: [{ path: "doc[0]/machine/certSANs/3", format: "json" }] } };
    await mount();
    await ready();
    await type(within(adder("Add a row to certSANs"), "Value"), "d.example.test");
    await addIn(adder("Add a row to certSANs"));
    expect(box.querySelector('[data-testid="editor-note"]')!.textContent).toBe(ADD_ALREADY_NAMED);
    await save();
    expect(sentDocument()).toBe(LIST);
    expect(sentEmbedded()).toEqual([{ path: "doc[0]/machine/certSANs/3", format: "json" }]);
  });

  test("a mark of a row further past the end names nothing the add makes, and stays as typed", async () => {
    await withList();
    await type(marksArea(), "doc[0]/machine/certSANs/9");
    await type(within(adder("Add a row to certSANs"), "Value"), "d.example.test");
    await addIn(adder("Add a row to certSANs"));
    await save();
    expect(sentDocument()).toContain("    - d.example.test\n");
    expect(sentMarks()).toEqual(["doc[0]/machine/certSANs/9"]);
  });

  test("a shared fragment adds no listed field, and offers no reference control for it", async () => {
    answers["/fragment-revisions/frv_c"] = revision("frv_c", "machine:\n  type: worker\n");
    const shared = { ...entry, scope: "library" };
    await act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["author"], offline: false } }, h(ReadsProvider, { value: reads }, h(FragmentPane, { draft: draftOf(), entry: shared as never, seeChange: () => {} }))))));
    await ready();
    const a = adder("Add a setting to machine");
    await type(within(a, "Setting"), "token");
    expect(a.textContent).toContain(SHARED_NO_SECRET);
    expect(labelled(a, "Reference name")).toBe(false);
    expect(labelled(a, "Value")).toBe(false);
  });

  test("a kind with no list offers no add, and a partly covered one keeps its sentence beside the add", async () => {
    await open("apiVersion: v1alpha1\nkind: KubeSpanEndpoints\n");
    expect(box.querySelector('[data-testid="add"]')).toBeNull();
    await act(async () => root.unmount());
    root = createRoot(box);
    await open("apiVersion: v1alpha1\nkind: KubeAPIServerConfig\nenv:\n  K1: v1\n");
    expect(form()!.textContent).toContain(PARTIAL_LIST);
    expect(adder("Add a key to env")).not.toBeNull();
  });

  test("the add controls are off while the draft is not open", async () => {
    answers["/fragment-revisions/frv_c"] = revision("frv_c", NODE);
    await mount(draftOf("discarded"));
    await ready();
    const controls = [...box.querySelectorAll('[data-testid="add"] input, [data-testid="add"] select, [data-testid="add"] button')];
    expect(controls.length).toBeGreaterThan(0);
    for (const el of controls) expect((el as HTMLInputElement).disabled).toBe(true);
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

  test.each(["Save", "Remove"])("%s asks to be told when its write is released, so the pane drops what it recorded (§11.2 item 6)", async (label) => {
    await mount();
    await ready();
    // The pane's own buttons: a list row of the fields has a Remove of its own.
    const own = [...button("Save")!.closest("p")!.querySelectorAll("button")].find((b) => b.textContent === label)!;
    await act(async () => void own.click());
    const spec = (submit.mock.calls.at(-1)![0] as { spec: Record<string, unknown> }).spec;
    expect(spec).toMatchObject({ method: label === "Save" ? "PUT" : "DELETE" });
    expect(spec["released"]).toEqual(expect.any(Function));
  });

  // ---- Go to the problem (ginsys/bronzeward#1271, build item 6): one press from a refused Save to the field it is about ----
  const GOTO = [
    "machine:",
    "  type: worker",
    "  token: !bwref reg/machine-token",
    "  certSANs:",
    "    - a.example.test",
    "    - b.example.test",
    "    - c.example.test",
    "  zzz:",
    "    inner: !bwref reg/in-other",
    "---",
    "apiVersion: v1alpha1",
    "kind: KubePrismConfig",
    "port: 7445",
    "---",
    "apiVersion: v9",
    "kind: Nope",
    "x: 1",
    "---",
    "apiVersion: v1alpha1",
    "kind: KubeAPIServerConfig",
    "env:",
    "  FIRST: !bwref reg/twice",
    "  SECOND: !bwref reg/twice",
    '  CFG: "{\\"k\\": \\"v\\"}"',
    "",
  ].join("\n");
  // A Save that the server refuses with `problem`, and the button that follows.
  const refuse = async (problem: Record<string, unknown>, document = GOTO) => {
    submit.mockRestore();
    const outcome = { kind: "refused", status: 422, replayed: false, problem: { type: "urn:bronzeward:problem:validation-failed", title: "t", status: 422, ...problem } };
    vi.spyOn(writes as unknown as { run: () => Promise<unknown> }, "run").mockImplementation(async () => outcome);
    await open(document);
    await save();
    await until(() => button("Go to field") !== undefined);
  };
  const goToField = () => press(button("Go to field"));
  const focused = () => document.activeElement as HTMLElement;
  const otherRow = (path: string) => [...box.querySelectorAll('[data-testid="config-fields"] ul.other > li')].find((li) => li.querySelector("code")!.textContent === path)!;
  const sectionOf = (heading: string) => [...box.querySelectorAll('[data-testid="config-fields"] h4, [data-testid="config-fields"] h5')].find((x) => x.textContent === heading)!.closest("section")!;
  const noteText = () => box.querySelector('[data-testid="editor-note"]')?.textContent;
  const CHANGED = "The text changed since this Save was sent, so the page cannot tell which field the refusal means. Save again.";

  test.each([
    ["a text field takes the focus", "doc[0]/machine/type", () => control("type")],
    ["a field of the second document", "doc[1]/port", () => control("port")],
    ["a list row's control", "doc[0]/machine/certSANs/1", () => control("certSANs 2")],
    ["a map row's control", "doc[3]/env/CFG", () => control("CFG")],
    ["a path into an embedded document, to the field that holds it", "doc[3]/env/CFG|json/k", () => control("CFG")],
    ["a listed field's reference name box", "doc[0]/machine/token", () => within(secrets()[0]!, "Reference name")],
    ["a list", "doc[0]/machine/certSANs", () => box.querySelector('ol[aria-label="certSANs"]')],
    ["a map", "doc[3]/env", () => box.querySelector('dl[aria-label="env"]')],
    ["an object", "doc[0]/machine", () => sectionOf("machine")],
    ["an Other settings row", "doc[0]/machine/zzz", () => otherRow("machine/zzz")],
    ["a place under an Other settings row", "doc[0]/machine/zzz/inner", () => otherRow("machine/zzz")],
    ["a document", "doc[1]", () => sectionOf("Document 2: KubePrismConfig")],
    ["a document shown raw", "doc[2]", () => otherRow("document")],
    ["a place in a document shown raw", "doc[2]/x", () => otherRow("document")],
  ] as const)("Go to field in the form moves the focus to %s", async (_, path, target) => {
    await refuse({ rule: "reserved-text", paths: [path] });
    await goToField();
    expect(form()).not.toBeNull();
    expect(focused()).toBe(target());
  });

  test("a listed field that takes no reference control gets the focus as a block, and its value stays hidden", async () => {
    await refuse({ rule: "reserved-text", paths: ["doc[0]/password"] }, ["apiVersion: v1alpha1", "kind: RegistryAuthConfig", "name: registry.example.test", "password: |", `  ${SENTINEL}`, ""].join("\n"));
    await goToField();
    expect(focused()).toBe(secrets()[0]);
    expect(form()!.textContent).not.toContain(SENTINEL);
    expect(leaks(SENTINEL)).toEqual([]);
  });

  test("a place under a marked map gets the focus as the block that hides it", async () => {
    await refuse({ rule: "reserved-text", paths: ["doc[3]/env/CFG"] });
    await type(marksArea(), "doc[3]/env");
    await goToField();
    expect(focused().getAttribute("data-testid")).toBe("secret-field");
  });

  test("a hidden Other settings row gets the focus and still prints no line", async () => {
    await refuse({ rule: "reserved-text", paths: ["doc[0]/machine/zzz/inner"] }, ["machine:", "  zzz:", `    inner: ${SENTINEL}`, ""].join("\n"));
    await type(marksArea(), "doc[0]/machine/zzz/inner");
    await goToField();
    expect(focused()).toBe(otherRow("machine/zzz"));
    expect(focused().textContent).not.toContain(SENTINEL);
    expect(leaks(SENTINEL)).toEqual([]);
  });

  test.each([
    ["a path", { rule: "reserved-text", paths: ["doc[0]/machine/?"] }],
    ["a reference", { rule: "unknown-reference", reference: "reg/right" }],
  ] as const)("a key that is a list shares no place with the key \"?\", for %s", async (_, problem) => {
    await refuse(problem, ["machine:", "  ? [a, b]", "  : first", '  "?": !bwref reg/right', ""].join("\n"));
    await goToField();
    expect(focused().querySelector("pre")!.textContent).toContain('"?": !bwref reg/right');
  });

  test.each([
    ["under a key that is a list", ["machine:", "  ? [a, b]", "  : !bwref reg/right", ""]],
    ["under a key spelled like another key beside it", ["machine:", "  1: !bwref reg/first", '  "1": !bwref reg/right', ""]],
  ] as const)("a reference %s opens the text with its place selected", async (_, lines) => {
    await refuse({ rule: "unknown-reference", reference: "reg/right" }, lines.join("\n"));
    await goToField();
    expect(form()).toBeNull();
    expect(area().value.slice(area().selectionStart, area().selectionEnd)).toBe("!bwref reg/right");
  });

  test("of several paths the first is used", async () => {
    await refuse({ rule: "guard-value", paths: ["doc[1]/port", "doc[0]/machine/type"] });
    await goToField();
    expect(focused()).toBe(control("port"));
  });

  test("a reference goes to the field of its first use", async () => {
    await refuse({ rule: "unknown-reference", reference: "reg/twice" });
    await goToField();
    // A row that holds a reference shows its name, so the row itself takes the focus.
    expect(focused().textContent).toContain("Reference reg/twice");
    expect(focused().getAttribute("aria-label")).toBe("env FIRST");
  });

  test.each([
    ["on a listed field, to its reference name box", "reg/machine-token", () => within(secrets()[0]!, "Reference name")],
    ["inside an Other settings row, to that row", "reg/in-other", () => otherRow("machine/zzz")],
  ] as const)("a reference %s", async (_, reference, target) => {
    await refuse({ rule: "unknown-reference", reference });
    await goToField();
    expect(focused()).toBe(target());
  });

  test.each([
    ["a path that names no node", { paths: ["doc[0]/machine/nothing"] }],
    ["a path under a text field", { paths: ["doc[0]/machine/type/under"] }],
    ["a path under a listed field that names no node", { paths: ["doc[0]/machine/token/deeper"] }],
    ["a path under an Other settings row that names no node", { paths: ["doc[0]/machine/zzz/missing"] }],
    ["a path in a document shown raw that names no node", { paths: ["doc[2]/missing"] }],
    ["a path to a document that is not there", { paths: ["doc[7]/x"] }],
    ["a redacted token", { paths: ["doc[0]/machine/<redacted>"] }],
    ["a redacted token under an Other settings row", { paths: ["doc[0]/machine/zzz/<redacted>"] }],
    ["a redacted token under a listed field", { paths: ["doc[0]/machine/token/<redacted>"] }],
    ["a redacted token in a document shown raw", { paths: ["doc[2]/<redacted>"] }],
    ["a redacted path", { paths: ["<redacted>"] }],
    ["a name instead of a path", { paths: ["reg/unused"] }],
    ["an empty list of paths", { paths: [] }],
    ["a rule alone", {}],
    ["a member of the request", { path: "layer" }],
    ["a reference the text does not hold", { reference: "reg/gone" }],
  ] as const)("Go to field opens the text where the form has no place: %s", async (_, problem) => {
    await refuse({ rule: "bad-path", ...problem });
    await goToField();
    expect(form()).toBeNull();
    expect(focused()).toBe(area());
    expect([area().selectionStart, area().selectionEnd]).toEqual([0, 0]);
  });

  test("a mark position goes to its line of the marks box, and the form stays", async () => {
    await refuse({ rule: "mark-unaddressed", position: 1 });
    await type(marksArea(), "doc[0]/machine/type\ndoc[0]/machine/nope");
    await save();
    await goToField();
    expect(form()).not.toBeNull();
    expect(focused()).toBe(marksArea());
    expect(marksArea().value.slice(marksArea().selectionStart, marksArea().selectionEnd)).toBe("doc[0]/machine/nope");
  });

  test.each([
    ["moved", () => press(rowButton("Move down", "certSANs", 1, 3))],
    ["removed", () => press(rowButton("Remove", "certSANs", 1, 3))],
    ["added", async () => {
      await press(button("Edit as text"));
      await type(area(), area().value.replace("    - a.example.test\n", "    - new.example.test\n    - a.example.test\n"));
      await press(button("Edit as fields"));
    }],
  ] as const)("after a row was %s since the Save, a path moves nothing and the page says to save again", async (_, change) => {
    await refuse({ rule: "guard-value", paths: ["doc[0]/machine/certSANs/1"] });
    await change();
    const before = control("type");
    await act(async () => void before.focus());
    await goToField();
    expect(form()).not.toBeNull();
    expect(focused()).toBe(before);
    expect(noteText()).toBe(CHANGED);
  });

  test("a change to the marks box alone leaves the path good", async () => {
    await refuse({ rule: "guard-value", paths: ["doc[0]/machine/certSANs/1"] });
    await type(marksArea(), "doc[0]/machine/type");
    await goToField();
    expect(focused()).toBe(control("certSANs 2"));
  });

  test("a reference is found by its name in the text now held", async () => {
    await refuse({ rule: "unknown-reference", reference: "reg/twice" });
    await press(box.querySelector('button[aria-label="Remove env FIRST"]'));
    await goToField();
    expect(focused().getAttribute("aria-label")).toBe("env SECOND");
  });

  test("a field of a draft that takes no more writes gets the focus as its row", async () => {
    await refuse({ rule: "reserved-text", paths: ["doc[0]/machine/type"] });
    await mount(draftOf("discarded"));
    await goToField();
    expect(focused()).not.toBe(document.body);
    expect(focused().contains(control("type"))).toBe(true);
  });

  test("Go to field adds only its focus attributes to the fields, no path or name, and takes them away when the focus leaves", async () => {
    await refuse({ rule: "unknown-reference", reference: "reg/in-other" });
    const attributes = () => [...form()!.querySelectorAll("*")].flatMap((el) => el.getAttributeNames().map((a) => `${el.tagName} ${a}=${el.getAttribute(a)}`));
    const before = attributes();
    await goToField();
    expect(focused()).toBe(otherRow("machine/zzz"));
    const after = attributes();
    expect(after.length).toBe(before.length + 2);
    expect(after.filter((a) => !before.includes(a))).toEqual(["LI data-place=", "LI tabindex=-1"]);
    await act(async () => void control("type").focus());
    expect(attributes()).toEqual(before);
  });

  test("in the text view Go to field selects the place in the text, also after a change", async () => {
    await refuse({ rule: "guard-value", paths: ["doc[0]/machine/certSANs/1"] });
    await press(button("Edit as text"));
    await type(area(), `# typed since\n${area().value}`);
    await goToField();
    expect(focused()).toBe(area());
    expect(area().value.slice(area().selectionStart, area().selectionEnd)).toBe("b.example.test");
  });
});

// The text with one replacement, undefined where it did not apply.
const sentOf = (text: string, from: string, to: string) => (text.includes(from) ? text.replace(from, to) : undefined);
