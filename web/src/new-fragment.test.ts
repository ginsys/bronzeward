// @vitest-environment happy-dom
// The New fragment page (ginsys/bronzeward#1543, step 2): a shared fragment starts from a Talos version and a name, the draft is chosen
// after, and the editor it opens is made for that version: it lists that version's documents, says so, and sends the version with Save.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { DraftItem, forgetETag } from "./drafts.tsx";
import { unsaved, WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { NewFragment } from "./new-fragment.tsx";
import { ShellContext } from "./shell.tsx";
import { draftRoute, editLink, pageKey, samePage, type Target } from "./draft-paths.ts";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const draft = (id: string, title: string, cluster: string) => ({ id, title, cluster, state: "open", revision: 3, entries: [] });
const made: Target = { kind: "fragment", name: "ntp", shared: true, contract: "v1.14" };

let box: HTMLDivElement;
let root: Root;
let answers: Record<string, unknown>;
let writes: Writes;
let submit: ReturnType<typeof vi.spyOn>;
const go = vi.fn();
const read = async (path: string) => (Object.hasOwn(answers, path) ? { kind: "ok", data: answers[path], ...(path === `/drafts/${DRF}` && { etag: '"5-t"' }) } : { kind: "refused", status: 404, problem: null });
const settle = (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true);
const reads = { client: { read }, settle, undropped: () => () => true, view: "", again: 0, regained: 0, go, failure: () => null } as unknown as Reads;

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  writes = new Writes(() => "p");
  submit = vi.spyOn(writes, "submit").mockImplementation(async () => ({ kind: "unknown" }) as never);
  go.mockClear();
  forgetETag(DRF);
  answers = {
    "/drafts": { items: [draft(DRF, "workers", "cl_a")] },
    "/clusters": { items: [{ id: "cl_a", name: "orchard" }] },
    "/clusters/cl_a": { id: "cl_a", name: "orchard", contract: "v1.14" },
    "/fragments": { items: [] },
    [`/drafts/${DRF}`]: draft(DRF, "workers", "cl_a"),
  };
});
afterEach(async () => {
  unsaved.clear();
  await act(async () => root.unmount());
  box.remove();
});

const mount = (child: unknown) =>
  act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["author"] as never, offline: false } }, h(ReadsProvider, { value: reads }, child as never)))));
const settled = () => act(async () => void (await new Promise((r) => setTimeout(r, 30))));
// The schema of a version is a chunk loaded when asked, so a list drawn from it appears after a wait.
const until = async (ready: () => boolean) => {
  for (let i = 0; i < 100 && !ready(); i++) await act(async () => void (await new Promise((r) => setTimeout(r, 20))));
  expect(ready()).toBe(true);
};
const chooser = () => box.querySelector('[aria-label="New document"]');
const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label);
const press = (label: string) => act(async () => void button(label)!.click());
const type = (el: Element, value: string) =>
  act(async () => {
    const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
const sent = () => (submit.mock.calls.at(-1)![0] as { spec: { method: string; path: string; body: Record<string, unknown> } }).spec;

describe("the address of a shared fragment's editor", () => {
  test("carries the version of a new shared fragment, and says it is another editor than the same name at another version", () => {
    const [path, query] = editLink(DRF, made).split("?") as [string, string];
    expect(query).toBe("name=ntp&shared=1&contract=v1.14");
    expect(draftRoute(path, query)).toEqual({ draft: DRF, page: { is: "entry", target: made } });
    const other = editLink(DRF, { ...made, contract: "v1.15" });
    expect(samePage(new URL(`http://x${editLink(DRF, made)}`), new URL(`http://x${other}`))).toBe(false);
    expect(pageKey(DRF, { is: "entry", target: made })).not.toBe(pageKey(DRF, { is: "entry", target: { ...made, contract: "v1.15" } }));
  });

  test("is kept for no other editor: a cluster's own fragment takes its cluster's version, and a profile has none", () => {
    expect(editLink(DRF, { ...made, shared: false })).toBe(`/drafts/${DRF}/fragment?name=ntp`);
    expect(draftRoute(`/drafts/${DRF}/fragment`, "name=ntp&contract=v1.14")?.page).toEqual({ is: "entry", target: { kind: "fragment", name: "ntp", shared: false } });
    expect(draftRoute(`/drafts/${DRF}/profile`, "name=ntp&shared=1&contract=v1.14")?.page).toEqual({ is: "entry", target: { kind: "profile", name: "ntp", shared: true } });
  });
});

describe("the page", () => {
  test("asks a version the console has a document list for and a name, and offers no draft before the name", async () => {
    await mount(h(NewFragment));
    await settled();
    expect(box.querySelector("h2, h1")!.textContent).toContain("New fragment");
    expect([...box.querySelectorAll("select option")].map((o) => o.textContent)).toEqual(["v1.14"]);
    expect(button("Choose a draft")).toBeUndefined();
    expect(box.textContent).toContain("Give the fragment a name to choose its draft.");
    expect(box.textContent).not.toContain("Cluster (its Talos version");
  });

  test("a name opens the choice of the draft, and the press opens the editor with the name, the layer and the version, with no write", async () => {
    await mount(h(NewFragment));
    await settled();
    await type(box.querySelector('input[type="text"]')!, "  ntp ");
    await press("Choose a draft");
    await settled();
    expect(box.textContent).toContain("Publishing the draft moves only its cluster to what you save; no other cluster changes.");
    await press("Edit in this draft");
    expect(go).toHaveBeenCalledWith(editLink(DRF, made));
    expect(submit).not.toHaveBeenCalled();
  });

  test("a new draft asks its cluster in one word, since the version is already chosen", async () => {
    answers["/drafts"] = { items: [] };
    await mount(h(NewFragment));
    await settled();
    await type(box.querySelector('input[type="text"]')!, "ntp");
    await press("Choose a draft");
    await settled();
    expect([...box.querySelectorAll("label")].some((l) => l.textContent!.startsWith("Cluster:"))).toBe(true);
    expect(box.textContent).not.toContain("Talos version decides which documents");
  });
});

describe("the editor of a new shared fragment", () => {
  const page = (target: Target) => h(DraftItem, { id: DRF, page: { is: "entry", target } });
  const note = () => box.querySelector('[data-testid="made-for"]')?.textContent;

  test("lists the documents of its own version, says so, and sends the version with the first Save", async () => {
    await mount(page(made));
    await settled();
    expect(note()).toBe("Made for Talos v1.14. The documents you can add are those of that version.");
    await until(() => chooser() !== null);
    await press("Edit as text");
    await type(box.querySelector("textarea")!, "machine:\n  type: worker\n");
    await press("Save");
    expect(sent()).toMatchObject({ method: "PUT", path: `/drafts/${DRF}/fragments/ntp`, body: { scope: "library", contract: "v1.14", document: "machine:\n  type: worker\n" } });
  });

  test("says where the draft's cluster is on another version, and still lists the documents of the fragment's own", async () => {
    answers["/clusters/cl_a"] = { id: "cl_a", name: "orchard", contract: "v1.15" };
    await mount(page(made));
    await settled();
    expect(note()).toBe("Made for Talos v1.14; this draft's cluster is on Talos v1.15. Publishing adopts it for that cluster, which compiles it on its own version.");
    await until(() => chooser() !== null);
  });

  test("a cluster's own new fragment sends no version and shows no note", async () => {
    await mount(page({ kind: "fragment", name: "ntp", shared: false }));
    await settled();
    expect(note()).toBeUndefined();
    await press("Edit as text");
    await type(box.querySelector("textarea")!, "machine: {}\n");
    await press("Save");
    expect(sent().body).not.toHaveProperty("contract");
    expect(sent().body).not.toHaveProperty("scope");
  });
});
