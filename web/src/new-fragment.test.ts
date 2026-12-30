// @vitest-environment happy-dom
// A draft's editor of a shared fragment, reached by its address: a draft makes no new shared entry (ginsys/bronzeward#1732), so
// the editor opens on one the draft holds, at the version its revision names. An editor that stands open stays where the entry
// leaves the draft. New shared fragments are the library's own (library-fragment.test.ts).

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { DraftItem, forgetETag } from "./drafts.tsx";
import { unsaved, WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { ShellContext } from "./shell.tsx";
import { draftRoute, editLink, type Target } from "./draft-paths.ts";
import { Writes } from "./write.ts";
import { until as waitFor } from "./test-until.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const draft = (id: string, title: string, cluster: string) => ({ id, title, cluster, state: "open", revision: 3, entries: [] });
const held: Target = { kind: "fragment", name: "ntp", shared: true };
const holding = { ...draft(DRF, "workers", "cl_a"), entries: [{ kind: "fragment", name: "ntp", scope: "library", revision: "frv_mine" }] };

let box: HTMLDivElement;
let root: Root;
let answers: Record<string, unknown>;
let writes: Writes;
let submit: ReturnType<typeof vi.spyOn>;
// What the answer of the fragment list waits for: a test holds it to say when that answer lands.
let library: Promise<void>;
let asked: string[];
const read = async (path: string) => {
  asked.push(path);
  if (path === "/fragments") await library;
  return Object.hasOwn(answers, path) ? { kind: "ok", data: answers[path], ...(path === `/drafts/${DRF}` && { etag: '"5-t"' }) } : { kind: "refused", status: 404, problem: null };
};
const settle = (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true);
const reads = { client: { read }, settle, undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => null } as unknown as Reads;

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  writes = new Writes(() => "p");
  submit = vi.spyOn(writes, "submit").mockImplementation(async () => ({ kind: "unknown" }) as never);
  forgetETag(DRF);
  asked = [];
  library = Promise.resolve();
  answers = {
    "/drafts": { items: [draft(DRF, "workers", "cl_a")] },
    "/clusters": { items: [{ id: "cl_a", name: "orchard" }] },
    "/clusters/cl_a": { id: "cl_a", name: "orchard", contract: "v1.14" },
    "/fragments": { items: [] },
    "/profiles": { items: [] },
    [`/drafts/${DRF}`]: draft(DRF, "workers", "cl_a"),
  };
});
afterEach(async () => {
  unsaved.clear();
  await act(async () => root.unmount());
  box.remove();
});

const mount = (child: unknown, revision?: number, again = 0) =>
  act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["author"] as never, offline: false, ...(revision !== undefined && { revision }) } }, h(ReadsProvider, { value: again === 0 ? reads : { ...reads, again } }, child as never)))));
// The schema of a version is a chunk loaded when asked, so what is drawn from it appears after a wait: each step below waits
// for what it reads or presses, never for a fixed time (ginsys/bronzeward#1616).
const until = (ok: () => boolean) => waitFor(ok, box);
const says = (words: string) => until(() => box.textContent!.includes(words));
const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label);
const press = async (label: string) => {
  await until(() => button(label)?.disabled === false);
  await act(async () => void button(label)!.click());
};
const type = async (selector: string, value: string) => {
  await until(() => box.querySelector(selector) !== null);
  await act(async () => {
    const el = box.querySelector(selector)!;
    const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
};
const sent = () => (submit.mock.calls.at(-1)![0] as { spec: { method: string; path: string; body: Record<string, unknown> } }).spec;
const page = (target: Target) => h(DraftItem, { id: DRF, page: { is: "entry", target } });
const note = () => box.querySelector('[data-testid="made-for"]')?.textContent;
// A shared Save pressed before the published fragment is read answers with a note and sends nothing: this line says it is read.
const publishedRead = () => until(() => box.querySelector('[data-testid="followed-now"]') !== null);
// The draft holds the shared fragment, with its revision made for v1.14.
const holds = () => {
  answers["/drafts"] = { items: [holding] };
  answers[`/drafts/${DRF}`] = holding;
  answers["/fragment-revisions/frv_mine"] = { id: "frv_mine", name: "ntp", layer: "role", document: "machine:\n  type: worker\n", declarations: { references: {}, embedded: [] }, contract: "v1.14" };
};

describe("the address of a shared fragment's editor", () => {
  test("names no version: one an older address carries is not read", () => {
    expect(editLink(DRF, held)).toBe(`/drafts/${DRF}/fragment?name=ntp&shared=1`);
    expect(draftRoute(`/drafts/${DRF}/fragment`, "name=ntp&shared=1&contract=v1.14")?.page).toEqual({ is: "entry", target: held });
  });
});

describe("the address of a shared entry that the draft does not hold", () => {
  test.each(["fragment", "profile"] as const)("shows no editor for a %s, says so and leads to the Library", async (kind) => {
    await mount(page({ kind, name: "ntp", shared: true }));
    await says(`This draft does not hold a shared ${kind} named ntp. Shared ${kind}s are made and changed in the Library.`);
    expect(box.querySelector('a[href="/sources"]')).not.toBeNull();
    expect(box.querySelector("textarea")).toBeNull();
    expect(box.querySelector("section.editor")).toBeNull();
    expect(button("Save")).toBeUndefined();
  });

  test("opens the editor where a later read of the draft holds the entry, and keeps it where the entry leaves again", async () => {
    await mount(page(held));
    await says("This draft does not hold a shared fragment named ntp.");
    holds();
    await mount(page(held), undefined, 1);
    await until(() => box.querySelector("section.editor") !== null);
    expect(box.textContent).not.toContain("does not hold a shared fragment");
    answers[`/drafts/${DRF}`] = draft(DRF, "workers", "cl_a");
    await mount(page(held), undefined, 2);
    await until(() => box.querySelector('[data-testid="entry-gone"]') !== null);
    expect(box.querySelector("section.editor")).not.toBeNull();
  });

  test("shows the name only where it is safe text", async () => {
    await mount(page({ kind: "fragment", name: "a‮b", shared: true }));
    await says("This draft does not hold a shared fragment named (name not shown).");
    expect(box.textContent).not.toContain("‮");
  });
});

describe("the editor of a shared fragment the draft holds", () => {
  test("keeps the version its own revision names, and says where the draft's cluster is on another", async () => {
    holds();
    answers["/clusters/cl_a"] = { id: "cl_a", name: "orchard", contract: "v1.15" };
    await mount(page(held));
    await says("Made for Talos v1.14; this draft's cluster is on Talos v1.15.");
    expect(note()).toBe("Made for Talos v1.14; this draft's cluster is on Talos v1.15. Publishing adopts it for that cluster, which compiles it on its own version.");
    await press("Edit as text");
    await type("textarea", "machine:\n  type: controlplane\n");
    await publishedRead();
    await press("Save");
    expect(sent().body).toMatchObject({ scope: "library", contract: "v1.14", document: "machine:\n  type: controlplane\n" });
  });

  test("sends no version to a server below API revision 47", async () => {
    holds();
    await mount(page(held), 46);
    await press("Edit as text");
    await type("textarea", "machine:\n  type: controlplane\n");
    await publishedRead();
    await press("Save");
    expect(sent().body).toMatchObject({ scope: "library" });
    expect(sent().body).not.toHaveProperty("contract");
  });

  test("stays, with the typed text, when another person's change takes the entry out of the draft", async () => {
    holds();
    await mount(page(held));
    await press("Edit as text");
    await type("textarea", "machine:\n  type: controlplane\n");
    answers[`/drafts/${DRF}`] = { ...draft(DRF, "workers", "cl_a"), revision: 4 };
    await mount(page(held), undefined, 1);
    await says("This draft no longer holds this shared fragment, so nothing is sent from here.");
    expect(box.querySelector("textarea")!.value).toBe("machine:\n  type: controlplane\n");
    expect(box.querySelector("textarea")!.readOnly).toBe(true);
    expect(button("Save")).toBeUndefined();
    expect(unsaved.size).toBe(1);
    expect(submit).not.toHaveBeenCalled();
  });
});

describe("the editor of a cluster's own new fragment", () => {
  test("sends no version and shows no note", async () => {
    let answer!: () => void;
    library = new Promise<void>((r) => (answer = r));
    await mount(page({ kind: "fragment", name: "ntp", shared: false }));
    await until(() => button("Edit as text") !== undefined);
    expect(note()).toBeUndefined();
    await press("Edit as text");
    await type("textarea", "machine: {}\n");
    // A cluster's own fragment shows no line for the published read, and a Save before its answer sends nothing: the answer
    // is held until the text is typed, and given here.
    await until(() => asked.includes("/fragments"));
    await act(async () => answer());
    expect(note()).toBeUndefined();
    await press("Save");
    expect(sent().body).not.toHaveProperty("contract");
    expect(sent().body).not.toHaveProperty("scope");
  });
});
