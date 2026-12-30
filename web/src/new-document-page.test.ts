// @vitest-environment happy-dom
// A new fragment starts as a form (docs/spec/configuration-editing.md §4 item 11; ginsys/bronzeward#1359): with no text typed, the
// pane offers the kinds of document of the draft's cluster, one press writes the chosen document with the fields it requires, a
// second document is added the same way, and a field left empty is named with nothing written. A mounted pane with a fake client.
// Every value is synthetic.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { ADD_ALREADY_NAMED, ADD_UNREAD, forgetETag, FragmentPane, keepETag, NO_SETTINGS, notSentVersion } from "./drafts.tsx";
import { BAD_REFERENCE_PROBLEM, BAD_VERSION_PROBLEM } from "./config-fields.tsx";
import { NOT_WHOLE, SEPARATOR } from "./config-live-fields.tsx";
import { cannotWrite, emptyRequired, NEW_DOCUMENT_CONTRACT, NewDocument, textForKind, WRITE_IN_TEXT } from "./config-new-document.tsx";
import { unsaved, WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { ShellContext } from "./shell.tsx";
import { until as waitFor } from "./test-until.ts";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const draftOf = (cluster = "cl_a") => ({ id: DRF, cluster, title: "t", state: "open", revision: 3, entries: [] }) as never;

describe("a new fragment as a form", () => {
  let box: HTMLDivElement;
  let root: Root;
  let writes: Writes;
  let submit: ReturnType<typeof vi.spyOn>;
  let answers: Record<string, unknown>;
  // An answer that is a promise is the read's own answer, so a test decides when it comes and what it says.
  const read = vi.fn(async (path: string) => (answers[path] instanceof Promise ? await (answers[path] as Promise<unknown>) : Object.hasOwn(answers, path) ? { kind: "ok", data: answers[path] } : { kind: "refused", status: 404, problem: null }));
  let reads: Reads;
  beforeEach(() => {
    read.mockClear();
    reads = { client: { read }, settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true), undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => null } as unknown as Reads;
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
    writes = new Writes(() => "p");
    submit = vi.spyOn(writes, "submit").mockImplementation(async () => ({ kind: "unknown" }) as never);
    forgetETag(DRF);
    keepETag(DRF, '"5-t"', undefined);
    answers = {
      "/clusters/cl_a": { id: "cl_a", name: "office", endpoint: "https://10.5.0.1:6443", contract: "v1.14", talosClusterId: "tcid" },
      "/clusters/cl_old": { id: "cl_old", name: "old", endpoint: "https://10.5.0.2:6443", contract: "v1.99", talosClusterId: "tcid2" },
      "/clusters/cl_none": { id: "cl_none", name: "none", endpoint: "https://10.5.0.3:6443", contract: null, talosClusterId: "tcid3" },
      // The published heads, which a new name's Save reads first: none.
      "/fragments": { items: [] },
    };
  });
  afterEach(async () => {
    unsaved.clear();
    await act(async () => root.unmount());
    box.remove();
    vi.restoreAllMocks();
  });
  const mount = (draft: never = draftOf(), revision?: number, entry?: unknown, initial?: { name: string; shared: boolean }) =>
    act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["author"], offline: false, ...(revision !== undefined && { revision }) } }, h(ReadsProvider, { value: reads }, h(FragmentPane, { draft, entry: entry as never, seeChange: () => {}, ...(initial !== undefined && { initial }) }))))));
  // A shared fragment the draft holds, its text still empty, so the pane shows the chooser: a draft makes no new shared one.
  const heldShared = (contract?: string) => {
    answers["/fragment-revisions/frv_s"] = { id: "frv_s", name: "net", layer: "role", document: "", declarations: { references: {}, embedded: [] }, ...(contract !== undefined && { contract }) };
    return { kind: "fragment", name: "net", scope: "library", head: "frg_s", base: 1, revision: "frv_s", adoptionBase: null };
  };
  const until = (ok: () => boolean) => waitFor(ok, box);
  const chooser = () => box.querySelector('[data-testid="new-document"]');
  const rows = () => [...box.querySelectorAll('[data-testid="kinds"] li')];
  const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label);
  const press = (label: string) => act(async () => void button(label)!.click());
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
  const nameIt = () => type(box.querySelector("h3 input")!, "net");
  const sentDocument = () => (submit.mock.calls.at(-1)![0] as { spec: { body: { document: string; declarations: unknown } } }).spec.body;
  const status = () => box.querySelector('[data-testid="new-document"] [role="status"]')?.textContent;
  const choose = async (kind: string) => {
    await until(() => chooser() !== null);
    await act(async () => void [...box.querySelectorAll<HTMLElement>('[data-testid="kinds"] li button')].find((b) => b.textContent === kind)!.click());
  };

  // ginsys/bronzeward#1732: what is typed in a new document's fields is not in the fragment's text yet, so the pane's own
  // guard does not see it. The chooser asks by the page's words, and only while a field the person changed holds something.
  describe("leaving while a new document's fields hold something", () => {
    const fields = () => [...unsaved].includes('fragment (new) of draft "t"');
    const chooserAlone = async () => {
      await mount();
      await choose("DummyLinkConfig");
      expect(unsaved.size).toBe(0);
    };

    test("asks once a field is typed, not before, and no more once it is emptied", async () => {
      await chooserAlone();
      await type(control("name"), "dummy0");
      expect(fields()).toBe(true);
      await type(control("name"), "");
      expect(unsaved.size).toBe(0);
    });

    test("counts a choice made in a select", async () => {
      await mount();
      await choose("v1alpha1 configuration");
      expect(unsaved.size).toBe(0);
      const setting = () => [...box.querySelectorAll("select")].find((s) => s.options[0]?.textContent === "Choose a setting")!;
      await type(setting(), "machine");
      expect(unsaved.size).toBe(1);
      await type(setting(), "");
      expect(unsaved.size).toBe(0);
    });

    test("asks no more once the person goes back to the list of kinds", async () => {
      await chooserAlone();
      await type(control("name"), "dummy0");
      await press("Choose another kind");
      expect(unsaved.size).toBe(0);
    });

    // The chooser alone, so that the pane's own guard of the added text does not hide the chooser's.
    test("asks by the page's words, and no more once the document is added", async () => {
      const thing = { def: "pkg.Thing", name: "Thing", line: "A document.", head: { apiVersion: "v1alpha1", kind: "Thing" }, required: [{ name: "name", help: undefined, offer: { kind: "value" as const, type: "string" as const } }], route: { form: true as const } };
      const added = vi.fn(() => true);
      const props = { what: "a chooser", kinds: [thing], contract: "v1.14", shared: false, secrets: {} as never, disabled: false, first: true, onAdd: added, onText: () => {} };
      await act(async () => root.render(h(ShellContext, { value: { roles: ["author"], offline: false } }, h(ReadsProvider, { value: reads }, h(NewDocument, props)))));
      await choose("Thing");
      await type(control("name"), "one");
      expect([...unsaved]).toEqual(["a chooser"]);
      await press("Add this document");
      expect(added).toHaveBeenCalledTimes(1);
      expect(unsaved.size).toBe(0);
    });
  });

  test("an empty new fragment offers every kind of the cluster's contract by name and one line, and no text area for the document", async () => {
    await mount();
    await until(() => rows().length > 0);
    expect(rows()).toHaveLength(89);
    expect(rows()[0]!.textContent).toMatch(/\S/);
    expect(box.querySelector('[data-testid="no-form"]')).toBeNull();
    expect(box.textContent).not.toContain(NO_SETTINGS);
    // The marks box is the only text area; the text editor is one press away.
    expect([...box.querySelectorAll("textarea")].map((t) => t.closest("label")?.textContent)).toEqual([expect.stringContaining("Marks")]);
    expect(button("Edit as text")).toBeDefined();
    expect(box.textContent).toContain(NEW_DOCUMENT_CONTRACT("v1.14"));
  });

  // ginsys/bronzeward#1543, step 1: the form says in words who gets a fragment, what its layer does and when to share it.
  test("the fragment form says who gets a fragment before Layer and what the layer does, and offers no sharing", async () => {
    await mount();
    await until(() => rows().length > 0);
    const who = box.querySelector('[data-testid="who-gets-fragment"]');
    expect(who?.textContent).toBe("A machine gets a fragment only when its assignment selects the fragment, by name or through a profile. Saving a fragment sends it to no machine.");
    const layerLabel = [...box.querySelectorAll("label")].find((l) => l.textContent?.startsWith("Layer"))!;
    expect(who!.compareDocumentPosition(layerLabel) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(box.querySelector('[data-testid="layer-sentence"]')?.textContent).toBe("The layer is where this fragment stands in the order a machine's fragments are merged, from global first to override last; a later layer takes precedence over an earlier one. A machine can select it only in this layer, and once it is published its name keeps that layer.");
    const layers = layerLabel.querySelector("select")!;
    const use = () => box.querySelector('[data-testid="layer-use"]')?.textContent;
    const wanted = {
      global: "For defaults you want on every machine that selects it, in any cluster.",
      site: "For settings that belong to one place and are shared by the machines there.",
      cluster: "For settings every machine of this cluster takes.",
      role: "For settings of the control planes, or of the workers.",
      workload: "For settings of the machines that run one kind of workload.",
      override: "For the settings of one machine; this layer is merged last.",
    };
    expect([...layers.options].map((o) => o.value)).toEqual(Object.keys(wanted));
    for (const [layer, line] of Object.entries(wanted)) {
      await type(layers, layer);
      expect(use(), layer).toBe(line);
    }
    expect(box.querySelector('input[type="checkbox"]')).toBeNull();
    expect(box.querySelector("section.editor")!.textContent!.toLowerCase()).not.toContain("shared");
  });

  test("the kinds stand under named groups, each with its own list, and the search hides a group with no match", async () => {
    await mount();
    await until(() => rows().length === 89);
    const groups = () => [...box.querySelectorAll('[data-testid="kind-group"]')];
    expect(groups().map((g) => g.getAttribute("aria-label"))).toEqual(["Network", "Kubernetes", "Disks and volumes", "System and runtime", "Images and registries", "Discovery and SideroLink", "The whole configuration, old form"]);
    for (const g of groups()) {
      expect(g.querySelector("h5")!.textContent, g.getAttribute("aria-label")!).toBe(g.getAttribute("aria-label"));
      expect(g.querySelectorAll('[data-testid="kinds"] li').length, g.getAttribute("aria-label")!).toBeGreaterThan(0);
    }
    expect(groups().find((g) => g.getAttribute("aria-label") === "Network")!.textContent).toContain("DummyLinkConfig");
    expect(groups().find((g) => g.getAttribute("aria-label") === "Kubernetes")!.textContent).not.toContain("DummyLinkConfig");
    await type(control("Search the kinds"), "dummylink");
    expect(groups().map((g) => g.getAttribute("aria-label"))).toEqual(["Network"]);
    expect(rows()).toHaveLength(1);
  });

  test("the search narrows the list by name and by description, and says when nothing is left", async () => {
    await mount();
    await until(() => rows().length === 89);
    await type(control("Search the kinds"), "dummylink");
    expect(rows().map((r) => r.querySelector("button")!.textContent)).toEqual(["DummyLinkConfig"]);
    await type(control("Search the kinds"), "software raid");
    expect(rows().map((r) => r.querySelector("button")!.textContent)).toContain("RAIDArrayConfig");
    await type(control("Search the kinds"), "zzz-no-such-kind");
    expect(rows()).toHaveLength(0);
    expect(chooser()!.textContent).toContain("No kind matches");
  });

  test("a document is added with no text typed: choose, fill, one press, and Save sends the text", async () => {
    await mount();
    await choose("DummyLinkConfig");
    await type(control("name"), "dummy0");
    await press("Add this document");
    // The form shows the new document; the chooser is closed behind "Add another document".
    expect([...box.querySelectorAll("h4")].map((x) => x.textContent)).toContain("Document 1: DummyLinkConfig");
    expect(box.querySelector('[data-testid="kinds"]')).toBeNull();
    await nameIt();
    await act(async () => void button("Save")!.click());
    expect(sentDocument().document).toBe("apiVersion: v1alpha1\nkind: DummyLinkConfig\nname: dummy0\n");
  });

  test("a required field left empty is named, and nothing is written", async () => {
    await mount();
    await choose("VLANConfig");
    await type(control("name"), "vlan10");
    await press("Add this document");
    expect(status()).toBe(emptyRequired(["vlanID", "parent"]));
    expect(box.querySelector('[role="group"][aria-label="Add VLANConfig"]')).not.toBeNull();
    expect([...box.querySelectorAll("h4")].map((x) => x.textContent)).not.toContain("Document 1: VLANConfig");
    await type(control("parent"), "eth0");
    await type(control("vlanID"), "ten");
    await press("Add this document");
    expect(status()).toContain("whole number");
    await type(control("vlanID"), "10");
    await press("Add this document");
    await nameIt();
    await act(async () => void button("Save")!.click());
    expect(sentDocument().document).toBe("apiVersion: v1alpha1\nkind: VLANConfig\nname: vlan10\nvlanID: 10\nparent: eth0\n");
  });

  test("a required list takes its first row, and a second document is added the same way, the first one's bytes unchanged", async () => {
    await mount();
    await choose("DummyLinkConfig");
    await type(control("name"), "dummy0");
    await press("Add this document");
    const first = "apiVersion: v1alpha1\nkind: DummyLinkConfig\nname: dummy0\n";
    await press("Add another document");
    await choose("BridgeConfig");
    // The first document has a field `name` too: the new document's own is the one in its group.
    await type(box.querySelector('[data-testid="required-name"] input')!, "br0");
    await type(box.querySelector('[data-testid="required-links"] input[type="text"]')!, "eth1");
    await press("Add this document");
    await nameIt();
    await act(async () => void button("Save")!.click());
    expect(sentDocument().document).toBe(`${first}---\napiVersion: v1alpha1\nkind: BridgeConfig\nname: br0\nlinks:\n  - eth1\n`);
    expect([...box.querySelectorAll("h4")].map((x) => x.textContent)).toEqual(expect.arrayContaining(["Document 1: DummyLinkConfig", "Document 2: BridgeConfig"]));
  });

  test("a required secret takes a reference, written with its declaration in one Save", async () => {
    await mount();
    await choose("WireguardConfig");
    await type(control("name"), "wg0");
    await type(box.querySelector('[data-testid="required-privateKey"] fieldset.reference input[type="text"]')!, "reg/wg-key");
    await press("Add this document");
    await nameIt();
    await act(async () => void button("Save")!.click());
    expect(sentDocument().document).toContain("privateKey: !bwref reg/wg-key\n");
    expect(JSON.stringify(sentDocument().declarations)).toContain("reg/wg-key");
  });

  test("the legacy document's first setting can be a map value several levels down, without a render loop", async () => {
    await mount();
    await choose("v1alpha1 configuration");
    const pickLast = async (value: string) => {
      const selects = [...box.querySelectorAll("select")].filter((s) => s.options[0]?.textContent === "Choose a setting");
      await type(selects[selects.length - 1]!, value);
    };
    await pickLast("machine");
    await pickLast("logging");
    await pickLast("destinations");
    await pickLast("extraTags");
    await type(box.querySelector('[data-testid="required-start"] input[id$="-k"]')!, "environment");
    const value = () => [...box.querySelectorAll<HTMLInputElement>('[data-testid="required-start"] input[type="text"]')].at(-1)!;
    await type(value(), "production");
    await press("Add this document");
    await nameIt();
    await act(async () => void button("Save")!.click());
    expect(sentDocument().document).toBe("machine:\n  logging:\n    destinations:\n      - extraTags:\n          environment: production\n");
  });

  test("the legacy document starts from one setting, never an empty one", async () => {
    await mount();
    await choose("v1alpha1 configuration");
    await press("Add this document");
    expect(status()).toContain("setting");
    await nameIt();
    await act(async () => void button("Save")!.click());
    expect(sentDocument().document).toBe("");
  });

  test("a kind whose required field the form cannot write says so, names it, and opens the text editor", async () => {
    await mount();
    await choose("KubeStaticPodConfig");
    expect(chooser()!.textContent).toContain(textForKind("free-form", ["pod"]));
    expect(button("Add this document")).toBeUndefined();
    // One press on the kind's own button opens the text editor, so the sentence and the way meet.
    await press(WRITE_IN_TEXT);
    expect(box.querySelector("textarea[rows='16']")).not.toBeNull();
  });

  test("a required object with settings of its own that must be set is written in the text editor, never half written", async () => {
    await mount();
    await choose("VethConfig");
    expect(chooser()!.textContent).toContain(textForKind("nested", ["peer"]));
    expect(button("Add this document")).toBeUndefined();
    await press("Choose another kind");
    await choose("KubeServiceAccountConfig");
    expect(chooser()!.textContent).toContain(textForKind("nested", ["issuer"]));
  });

  test("a mark that already names the place the new document takes refuses it, and writes nothing", async () => {
    await mount();
    await until(() => rows().length > 0);
    await type(box.querySelector('textarea:not([rows="16"])')!, "doc[0]/name");
    await choose("DummyLinkConfig");
    await type(control("name"), "dummy0");
    await press("Add this document");
    expect(box.querySelector('[data-testid="editor-note"]')!.textContent).toBe(ADD_ALREADY_NAMED);
    expect([...box.querySelectorAll("h4")].map((x) => x.textContent)).not.toContain("Document 1: DummyLinkConfig");
  });

  test("a declaration the references table holds is kept when another document uses the same reference", async () => {
    await mount();
    await choose("WireguardConfig");
    await type(control("name"), "wg0");
    const reference = (name: string) => type(box.querySelector('[data-testid="required-privateKey"] fieldset.reference input[type="text"]')!, name);
    await reference("reg/k");
    await press("Add this document");
    await press("Add another document");
    await choose("WireguardConfig");
    await type(box.querySelector('[data-testid="required-name"] input')!, "wg1");
    await reference("reg/k");
    // The person raises the declared version in the table before the second document is added.
    await type(box.querySelector('input[aria-label="Version of reg/k"]')!, "2");
    await press("Add this document");
    await nameIt();
    await act(async () => void button("Save")!.click());
    expect(JSON.stringify(sentDocument().declarations)).toContain('"version":2');
  });

  test("the press writes what is in the fields at that moment: a list row typed and then changed is written as it stands, with no step before", async () => {
    await mount();
    await choose("BridgeConfig");
    await type(control("name"), "br0");
    const row = () => box.querySelector('[data-testid="required-links"] input[type="text"]')!;
    await type(row(), "eth1");
    await type(row(), "eth2");
    expect(box.querySelector('[data-testid="required-links"]')!.textContent).not.toMatch(/\bSet\b/);
    await press("Add this document");
    await nameIt();
    await act(async () => void button("Save")!.click());
    expect(sentDocument().document).toBe("apiVersion: v1alpha1\nkind: BridgeConfig\nname: br0\nlinks:\n  - eth2\n");
  });

  // ginsys/bronzeward#1443 row 1. The form already refuses a table-held version below 1 at the press (this case is a guard, not red first).
  test("a declared version the table holds at 0 refuses the press of a new document that uses the reference", async () => {
    await mount();
    await choose("WireguardConfig");
    await type(control("name"), "wg0");
    const reference = (name: string) => type(box.querySelector('[data-testid="required-privateKey"] fieldset.reference input[type="text"]')!, name);
    await reference("reg/k");
    await press("Add this document");
    await press("Add another document");
    await choose("WireguardConfig");
    await type(box.querySelector('[data-testid="required-name"] input')!, "wg1");
    await reference("reg/k");
    await type(box.querySelector('input[aria-label="Version of reg/k"]')!, "0");
    await press("Add this document");
    expect(status()).toBe(cannotWrite("privateKey", BAD_VERSION_PROBLEM));
  });

  // Row 1, red first: a version of 0 typed in the table after the document was added is what Save used to send.
  test("Save sends nothing while the references table holds a declared version below 1, and names the reference", async () => {
    await mount();
    await choose("WireguardConfig");
    await type(control("name"), "wg0");
    await type(box.querySelector('[data-testid="required-privateKey"] fieldset.reference input[type="text"]')!, "reg/k");
    await press("Add this document");
    await nameIt();
    await type(box.querySelector('input[aria-label="Version of reg/k"]')!, "0");
    await act(async () => void button("Save")!.click());
    expect(submit).not.toHaveBeenCalled();
    expect(box.querySelector('[data-testid="editor-note"]')!.textContent).toBe(notSentVersion("reg/k"));
    expect(box.querySelector('[data-testid="editor-note"]')!.textContent).toContain("reg/k");
    // The row says which box it means, whatever the name's length.
    expect(box.querySelector('input[aria-label="Version of reg/k"]')!.getAttribute("aria-invalid")).toBe("true");
    // The box takes the number back, and Save sends it.
    await type(box.querySelector('input[aria-label="Version of reg/k"]')!, "1");
    expect(box.querySelector('input[aria-label="Version of reg/k"]')!.hasAttribute("aria-invalid")).toBe(false);
    await act(async () => void button("Save")!.click());
    expect(JSON.stringify(sentDocument().declarations)).toContain('"version":1');
  });

  // Row 2, red first: a separator in a whole-number field is named as a separator.
  test("a whole-number field that holds a line separator names the separator, not a whole number", async () => {
    await mount();
    await choose("VLANConfig");
    await type(control("name"), "vlan10");
    await type(control("parent"), "eth0");
    for (const sep of [0x0085, 0x2028, 0x2029]) {
      await type(control("vlanID"), `1${String.fromCharCode(sep)}`);
      await press("Add this document");
      expect(status(), sep.toString(16)).toBe(cannotWrite("vlanID", SEPARATOR));
    }
    await type(control("vlanID"), "ten");
    await press("Add this document");
    expect(status()).toBe(cannotWrite("vlanID", NOT_WHOLE));
  });

  // Row 3, red first: the legacy document's start setting is named, as a required field is.
  test("the legacy document's start setting is named when its value holds a line separator", async () => {
    await mount();
    await choose("v1alpha1 configuration");
    const pickLast = async (value: string) => {
      const selects = [...box.querySelectorAll("select")].filter((s) => s.options[0]?.textContent === "Choose a setting");
      await type(selects[selects.length - 1]!, value);
    };
    for (const n of ["machine", "logging", "destinations", "extraTags"]) await pickLast(n);
    await type(box.querySelector('[data-testid="required-start"] input[id$="-k"]')!, "environment");
    const value = () => [...box.querySelectorAll<HTMLInputElement>('[data-testid="required-start"] input[type="text"]')].at(-1)!;
    await type(value(), `a${String.fromCharCode(0x2028)}b`);
    await press("Add this document");
    expect(status()).toBe(cannotWrite("extraTags", SEPARATOR));
  });

  test("a field that holds something that cannot be written is named with what is wrong, as an empty one is, and nothing is written", async () => {
    await mount();
    await choose("WireguardConfig");
    await type(control("name"), "wg0");
    await type(box.querySelector('[data-testid="required-privateKey"] fieldset.reference input[type="text"]')!, "Not A Name");
    await press("Add this document");
    expect(status()).toBe(cannotWrite("privateKey", BAD_REFERENCE_PROBLEM));
    expect([...box.querySelectorAll("h4")].map((x) => x.textContent)).not.toContain("Document 1: WireguardConfig");
    // A declared version the server refuses (below 1) is named too, and an unwritable separator in a plain value names its field.
    await type(box.querySelector('[data-testid="required-privateKey"] fieldset.reference input[type="text"]')!, "reg/k");
    await type(box.querySelector('[data-testid="required-privateKey"] fieldset.reference input[id$="-version"]')!, "0");
    await press("Add this document");
    expect(status()).toBe(cannotWrite("privateKey", BAD_VERSION_PROBLEM));
    await type(box.querySelector('[data-testid="required-privateKey"] fieldset.reference input[id$="-version"]')!, "1");
    await type(control("name"), `wg${String.fromCharCode(0x2028)}0`);
    await press("Add this document");
    expect(status()).toBe(cannotWrite("name", SEPARATOR));
    await type(control("name"), "wg0");
    await type(box.querySelector('[data-testid="required-privateKey"] fieldset.reference input[type="text"]')!, "Not A Name");
    // Emptied, it is empty again.
    await type(box.querySelector('[data-testid="required-privateKey"] fieldset.reference input[type="text"]')!, "");
    await press("Add this document");
    expect(status()).toBe(emptyRequired(["privateKey"]));
  });

  test("in a shared fragment a kind that needs a secret goes to the text editor, and the other clusters' versions are named", async () => {
    await mount(draftOf(), undefined, heldShared());
    await until(() => rows().length > 0);
    await choose("WireguardConfig");
    expect(chooser()!.textContent).toContain("privateKey");
    expect(button("Add this document")).toBeUndefined();
    expect(box.textContent).toContain("other clusters");
  });

  // ginsys/bronzeward#1732: the kinds are those of the version the pane reads, and the chooser names whose that version is.
  test("a shared fragment's chooser names the version the fragment is for where the fragment records one", async () => {
    await mount(draftOf(), undefined, heldShared("v1.14"));
    await until(() => rows().length > 0);
    expect(chooser()!.textContent).toContain(NEW_DOCUMENT_CONTRACT("v1.14", false));
  });

  test("a shared fragment that records no version says that the kinds are those of the draft's cluster", async () => {
    await mount(draftOf(), undefined, heldShared());
    await until(() => rows().length > 0);
    expect(chooser()!.textContent).toContain(NEW_DOCUMENT_CONTRACT("v1.14"));
  });

  test("an entry that leaves the draft keeps what a new document's fields hold, disabled, and still asks", async () => {
    const entry = heldShared("v1.14");
    const initial = { name: "net", shared: true };
    await mount({ ...(draftOf() as object), entries: [entry] } as never, undefined, entry, initial);
    await choose("DummyLinkConfig");
    await type(control("name"), "dummy0");
    await mount({ ...(draftOf() as object), revision: 4 } as never, undefined, undefined, initial);
    await until(() => box.querySelector('[data-testid="entry-gone"]') !== null);
    expect([control("name").value, control("name").disabled]).toEqual(["dummy0", true]);
    expect([button("Add this document")!.disabled, button("Choose another kind")!.disabled]).toEqual([true, true]);
    expect(box.querySelector<HTMLTextAreaElement>("textarea[rows='16']")!.readOnly).toBe(true);
    expect([...unsaved]).toHaveLength(1);
  });

  test("a removed entry that leaves the draft keeps the published version its fields were read with", async () => {
    answers["/fragments"] = { items: [{ id: "frg_s", name: "net", cluster: null, headRevision: 1, revision: "frv_p" }] };
    answers["/fragments/frg_s/adoptions"] = { items: [] };
    answers["/fragment-revisions/frv_p"] = { id: "frv_p", name: "net", layer: "role", document: "", declarations: { references: {}, embedded: [] }, contract: "v1.14" };
    const entry = { ...heldShared(), revision: null };
    const initial = { name: "net", shared: true };
    // The draft's cluster runs a version with no form, so only the published version gives one.
    await mount({ ...(draftOf("cl_old") as object), entries: [entry] } as never, undefined, entry, initial);
    await choose("DummyLinkConfig");
    await type(control("name"), "dummy0");
    await mount({ ...(draftOf("cl_old") as object), revision: 4 } as never, undefined, undefined, initial);
    await until(() => box.querySelector('[data-testid="entry-gone"]') !== null);
    expect(control("name")?.value).toBe("dummy0");
    expect([...unsaved]).toHaveLength(1);
  });

  test("a contract with no schema in the build says so and offers the text, with no chooser", async () => {
    await mount(draftOf("cl_old"));
    await until(() => box.querySelector('[data-testid="no-form"]') !== null);
    expect(box.querySelector('[data-testid="no-form"]')!.textContent).toContain("the console holds the Talos schema of other versions only");
    expect(chooser()).toBeNull();
    expect(box.querySelector("textarea[rows='16']")).not.toBeNull();
  });

  test("a cluster with no recorded contract says so and offers the text, with no chooser", async () => {
    await mount(draftOf("cl_none"));
    await until(() => box.querySelector('[data-testid="no-form"]') !== null);
    expect(chooser()).toBeNull();
    expect(box.querySelector("textarea[rows='16']")).not.toBeNull();
  });

  // ginsys/bronzeward#1801: coming back online reads the page again, and the cluster's read answers nothing until then.
  // What is typed in the pane's fields is held by the fields alone, so they must stay through it.
  describe("the page reads again", () => {
    const CLUSTER = "/clusters/cl_a";
    const asked = (path: string) => read.mock.calls.filter(([p]) => p === path).length;
    // The pane as after a read again, with the cluster's read held until the case answers it.
    const readAgain = async (entry?: unknown, draft: never = draftOf()) => {
      let answer!: (result: unknown) => void;
      answers[CLUSTER] = new Promise((resolve) => (answer = resolve));
      const before = asked(CLUSTER);
      reads = { ...reads, again: reads.again + 1 };
      await mount(draft, undefined, entry);
      await until(() => asked(CLUSTER) > before);
      return (result: unknown) => act(async () => answer(result));
    };
    const cluster = (contract = "v1.14") => ({ kind: "ok", data: { id: "cl_a", name: "office", endpoint: "https://10.5.0.1:6443", contract, talosClusterId: "tcid" } });
    const publishedAt = (contract: string) => {
      answers["/fragments"] = { items: [{ id: "frg_s", name: "net", cluster: null, headRevision: 1, revision: "frv_p" }] };
      answers["/fragments/frg_s/adoptions"] = { items: [] };
      answers["/fragment-revisions/frv_p"] = { id: "frv_p", name: "net", layer: "role", document: "", declarations: { references: {}, embedded: [] }, contract };
    };
    const focused = async (el: HTMLInputElement | HTMLSelectElement) => {
      await act(async () => el.focus());
      return el;
    };
    const stands = (el: HTMLInputElement | HTMLSelectElement, value: string) => expect([el.isConnected, el.value, document.activeElement === el]).toEqual([true, value, true]);

    test.each([
      ["a cluster's fragment", "v1.14", () => undefined],
      ["a shared fragment that records no Talos version", "v1.14", () => heldShared()],
      // Guards, green before the change too: the fragment's own version does not come from the cluster's read.
      ["a shared fragment whose entry records a version", "v1.15", () => heldShared("v1.15")],
      ["a shared fragment whose version only the published one records", "v1.15", () => (publishedAt("v1.15"), heldShared())],
    ])("keeps the chosen kind, what is typed and the focus: %s", async (_, version, held) => {
      const entry = held();
      await mount(draftOf(), undefined, entry);
      await until(() => chooser()?.textContent?.includes(version) === true);
      await choose("DummyLinkConfig");
      await type(control("name"), "dummy0");
      const field = await focused(control("name"));
      const answer = await readAgain(entry);
      stands(field, "dummy0");
      await answer(cluster());
      stands(field, "dummy0");
      expect(chooser()!.textContent).toContain(version);
    });

    test("keeps what is typed in a field of a document the fragment holds and that is not yet taken over", async () => {
      answers["/fragment-revisions/frv_c"] = { id: "frv_c", name: "net", layer: "role", document: "apiVersion: v1alpha1\nkind: DummyLinkConfig\nname: dummy0\nmtu: 1500\n", declarations: { references: {}, embedded: [] } };
      const entry = { kind: "fragment", name: "net", scope: "cluster", head: null, base: null, revision: "frv_c", adoptionBase: null };
      const number = () => box.querySelector<HTMLInputElement>('input[inputmode="numeric"]');
      await mount(draftOf(), undefined, entry);
      await until(() => number() !== null);
      await type(number()!, "15x");
      const field = await focused(number()!);
      const answer = await readAgain(entry);
      stands(field, "15x");
      await answer(cluster());
      stands(field, "15x");
    });

    test("keeps the fields where the read again fails", async () => {
      await mount();
      await choose("DummyLinkConfig");
      await type(control("name"), "dummy0");
      const field = await focused(control("name"));
      const answer = await readAgain();
      await answer({ kind: "refused", status: 503, problem: null });
      stands(field, "dummy0");
      expect(box.querySelector('[data-testid="no-form"]')).toBeNull();
    });

    test("keeps the search in the list of kinds", async () => {
      await mount();
      await until(() => chooser() !== null);
      await type(control("Search the kinds"), "dummylink");
      const field = await focused(control("Search the kinds"));
      const answer = await readAgain();
      stands(field, "dummylink");
      await answer(cluster());
      stands(field, "dummylink");
    });

    // Guards, green before the change: each fails where the kept version is not the cluster's and the version's own.
    test("another cluster never uses the fields of the one before", async () => {
      await mount();
      await choose("DummyLinkConfig");
      await type(control("name"), "dummy0");
      const field = control("name");
      answers["/clusters/cl_b"] = new Promise(() => {});
      await mount(draftOf("cl_b"));
      await until(() => asked("/clusters/cl_b") > 0);
      expect([field.isConnected, chooser()]).toEqual([false, null]);
    });

    test("another version answered for the cluster replaces the fields with that version's", async () => {
      await mount();
      await choose("DummyLinkConfig");
      await type(control("name"), "dummy0");
      const field = control("name");
      const answer = await readAgain();
      await answer(cluster("v1.15"));
      await until(() => chooser()?.textContent?.includes(NEW_DOCUMENT_CONTRACT("v1.15")) === true);
      expect(field.isConnected).toBe(false);
    });

    // Somebody else published: the Save is refused, and the pane holds nothing of the published fragment while it reads it again.
    const savedStale = async () => {
      publishedAt("v1.15");
      const entry = heldShared();
      const stale = { kind: "refused", status: 409, replayed: false, problem: { type: "urn:bronzeward:problem:conflict", title: "t", status: 409, rule: "stale-base", name: "net", head: "frg_s", draft: DRF } };
      submit.mockRestore();
      vi.spyOn(writes as unknown as { run: () => Promise<unknown> }, "run").mockResolvedValue(stale);
      await mount(draftOf(), undefined, entry);
      await until(() => chooser()?.textContent?.includes("v1.15") === true);
      await choose("DummyLinkConfig");
      await type(control("name"), "dummy0");
      const field = await focused(control("name"));
      let answer!: (result: unknown) => void;
      const heads = answers["/fragments"] as { items: object[] };
      answers["/fragments"] = new Promise((resolve) => (answer = resolve));
      const before = asked("/fragments");
      await press("Save");
      await until(() => asked("/fragments") > before);
      return { field, heads, answer: (result: unknown) => act(async () => answer(result)) };
    };

    test.each([
      ["answers", (heads: unknown) => ({ kind: "ok", data: heads })],
      ["fails", () => ({ kind: "refused", status: 503, problem: null })],
    ])("keeps the fields while a shared fragment's published one is read again after a stale-base refusal, and where that read %s", async (_, result) => {
      const { field, heads, answer } = await savedStale();
      stands(field, "dummy0");
      await answer(result(heads));
      stands(field, "dummy0");
      expect(chooser()!.textContent).toContain("v1.15");
    });

    test("uses no version of the entry's revision once a read again says the draft removes the entry", async () => {
      publishedAt("v1.14");
      const entry = heldShared("v1.15");
      await mount(draftOf(), undefined, entry);
      await until(() => chooser()?.textContent?.includes("v1.15") === true);
      await mount({ ...(draftOf() as object), revision: 4 } as never, undefined, { ...entry, revision: null });
      await until(() => chooser()?.textContent?.includes("v1.14") === true);
    });

    // The answer may name another version, so nothing of the kept fields goes into the text before it.
    test.each([
      ["is still out", false],
      ["failed", true],
    ])("adds no document from the kept fields while the published read %s", async (_, fails) => {
      const { field, answer } = await savedStale();
      if (fails) await answer({ kind: "refused", status: 503, problem: null });
      await press("Add this document");
      expect([field.isConnected, field.value, box.querySelector('[data-testid="editor-note"]')?.textContent]).toEqual([true, "dummy0", ADD_UNREAD]);
    });

    test("adds the document from the kept fields once the published read answers the same version", async () => {
      const { field, heads, answer } = await savedStale();
      await answer({ kind: "ok", data: heads });
      await press("Add this document");
      await until(() => !field.isConnected);
      expect(box.querySelector('[data-testid="editor-note"]')).toBeNull();
    });

    // Guards, green before the change: an answer that names another version, or no published fragment, ends the kept one.
    test.each([
      ["another version published meanwhile", [{ id: "frg_s", name: "net", cluster: null, headRevision: 2, revision: "frv_q" }]],
      ["the published fragment no longer there", []],
    ])("replaces the fields with the version answered: %s", async (_, items) => {
      const { field, answer } = await savedStale();
      answers["/fragment-revisions/frv_q"] = { ...(answers["/fragment-revisions/frv_p"] as object), id: "frv_q", contract: "v1.14" };
      await answer({ kind: "ok", data: { items } });
      await until(() => chooser()?.textContent?.includes("v1.14") === true);
      expect(field.isConnected).toBe(false);
    });
  });

  // ginsys/bronzeward#1543, step 1: the chooser marks the kinds the cluster's machines already set, from the server's
  // summary (persistence-api §3.2.5). A mark is the only claim made: no mark never reads as "no machine sets this kind".
  const kindsPath = (cluster = "cl_a") => `/clusters/${cluster}/document-kinds`;
  const LEGEND = "“Already set” marks a kind that a machine of this draft's cluster holds in its imported configuration. A kind with no mark may still be set, for example by a fragment.";
  const NOT_READ = "Which kinds the cluster's machines already set could not be read, so none is marked.";
  const marked = () => rows().filter((r) => r.querySelector(".badge") !== null).map((r) => r.querySelector("button")!.textContent);
  const markLine = () => box.querySelector('[data-testid="kind-marks"]')?.textContent;
  const settled = async (count = 89) => {
    await until(() => rows().length === count);
    await act(async () => {});
  };

  test("a kind a machine of the cluster sets is marked and stays usable, an unset one is not, and one line says what the mark means", async () => {
    answers[kindsPath()] = { kinds: ["DummyLinkConfig"], legacy: false };
    await mount(draftOf(), 48);
    await settled();
    expect(marked()).toEqual(["DummyLinkConfig"]);
    const badge = box.querySelector('[data-testid="kinds"] .badge')!;
    expect(badge.textContent).toBe("already set");
    const press = badge.previousElementSibling as HTMLButtonElement;
    expect([press.textContent, press.disabled]).toEqual(["DummyLinkConfig", false]);
    expect(markLine()).toBe(LEGEND);
    await act(async () => press.click());
    expect(button("Add this document")).toBeDefined();
  });

  test("the old whole configuration is marked where a machine's import holds it", async () => {
    answers[kindsPath()] = { kinds: [], legacy: true };
    await mount(draftOf(), 48);
    await settled();
    expect(marked()).toEqual(["v1alpha1 configuration"]);
  });

  test("the search narrows marked kinds as before and keeps their marks", async () => {
    answers[kindsPath()] = { kinds: ["DummyLinkConfig"], legacy: false };
    await mount(draftOf(), 48);
    await settled();
    await type(control("Search the kinds"), "dummylink");
    expect(rows()).toHaveLength(1);
    expect(marked()).toEqual(["DummyLinkConfig"]);
    await type(control("Search the kinds"), "software raid");
    expect(rows().length).toBeGreaterThan(0);
    expect(marked()).toEqual([]);
    // The line stays: it is what keeps a filtered list with no mark from reading as "nothing here is set".
    expect(markLine()).toBe(LEGEND);
  });

  test("a shared fragment made for another version than the draft's cluster shows that cluster's marks", async () => {
    answers[kindsPath("cl_old")] = { kinds: ["DummyLinkConfig"], legacy: false };
    await mount(draftOf("cl_old"), 48, heldShared("v1.14"));
    await settled();
    expect(marked()).toEqual(["DummyLinkConfig"]);
    expect(markLine()).toBe(LEGEND);
  });

  test("a read that fails marks nothing and says so; while it is out, nothing is added and every kind can be chosen", async () => {
    let answer!: (result: unknown) => void;
    answers[kindsPath()] = new Promise((resolve) => (answer = resolve));
    await mount(draftOf(), 48);
    await settled();
    expect([marked(), markLine()]).toEqual([[], undefined]);
    expect(rows().filter((r) => r.querySelector("button")!.disabled)).toEqual([]);
    await act(async () => answer({ kind: "refused", status: 404, problem: null }));
    expect(marked()).toEqual([]);
    expect(markLine()).toBe(NOT_READ);
    expect(rows()).toHaveLength(89);
    expect(rows().filter((r) => r.querySelector("button")!.disabled)).toEqual([]);
  });

  // An entry the schema gives no `kind` is listed by its definition's name (config-tree.ts), which is no document kind.
  test("an entry with no document kind is never marked, even where the answer holds its definition's name", async () => {
    answers[kindsPath()] = { kinds: ["pkg.NoKind"], legacy: true };
    const noKind = { def: "pkg.NoKind", name: "pkg.NoKind", line: "A document.", head: null, required: [], route: { form: false as const, why: "no-list" as const, names: [] } };
    const props = { kinds: [noKind], what: "a fragment", contract: "v1.14", cluster: "cl_a", shared: false, secrets: {} as never, disabled: false, first: true, onAdd: () => false, onText: () => {} };
    await act(async () => root.render(h(ShellContext, { value: { roles: ["author"], offline: false, revision: 48 } }, h(ReadsProvider, { value: reads }, h(NewDocument, props)))));
    await settled(1);
    expect([marked(), markLine()]).toEqual([[], undefined]);
  });

  // Guards, not red first: the chooser before the change shows the same.
  test("a server below API revision 48 is not asked, and the chooser is as it was", async () => {
    answers[kindsPath()] = { kinds: ["DummyLinkConfig"], legacy: true };
    await mount(draftOf(), 47);
    await settled();
    expect(read.mock.calls.map(([path]) => path)).not.toContain(kindsPath());
    expect([marked(), markLine()]).toEqual([[], undefined]);
  });

  test("an answer that names no kind of the contract adds no mark and no line", async () => {
    answers[kindsPath()] = { kinds: ["NoSuchKind"], legacy: false };
    await mount(draftOf(), 48);
    await settled();
    expect([marked(), markLine()]).toEqual([[], undefined]);
  });
});
