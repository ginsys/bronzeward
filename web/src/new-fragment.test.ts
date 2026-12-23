// @vitest-environment happy-dom
// The New fragment page (ginsys/bronzeward#1543, step 2): a shared fragment starts from a Talos version and a name, the draft is chosen
// after, and the editor it opens is made for that version: it lists that version's documents, says so, and sends the version with Save.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { DraftItem, forgetETag } from "./drafts.tsx";
import { unsaved, WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { NewFragment, sortVersions } from "./new-fragment.tsx";
import { Sources } from "./resources.tsx";
import { ShellContext } from "./shell.tsx";
import { draftRoute, editLink, pageKey, samePage, type Target } from "./draft-paths.ts";
import { Writes } from "./write.ts";
import { until as waitFor } from "./test-until.ts";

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
// What the answer of the fragment list waits for: a test holds it to say when that answer lands.
let library: Promise<void>;
let asked: string[];
const read = async (path: string) => {
  asked.push(path);
  if (path === "/fragments") await library;
  return Object.hasOwn(answers, path) ? { kind: "ok", data: answers[path], ...(path === `/drafts/${DRF}` && { etag: '"5-t"' }) } : { kind: "refused", status: 404, problem: null };
};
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
  asked = [];
  library = Promise.resolve();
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

const mount = (child: unknown, revision?: number) =>
  act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["author"] as never, offline: false, ...(revision !== undefined && { revision }) } }, h(ReadsProvider, { value: reads }, child as never)))));
// The schema of a version is a chunk loaded when asked, so what is drawn from it appears after a wait: each step below waits
// for what it reads or presses, never for a fixed time (ginsys/bronzeward#1616).
const until = (ok: () => boolean) => waitFor(ok, box);
const chooser = () => box.querySelector('[aria-label="New document"]');
const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label);
const says = (words: string) => until(() => box.textContent!.includes(words));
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
const NAME = 'input[type="text"]';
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

  test("is written and told apart for no other editor either, so the address and the page identity agree with what is read back", () => {
    const profile: Target = { kind: "profile", name: "ntp", shared: true, contract: "v1.14" };
    expect(editLink(DRF, profile)).toBe(`/drafts/${DRF}/profile?name=ntp&shared=1`);
    expect(pageKey(DRF, { is: "entry", target: profile })).toBe(pageKey(DRF, { is: "entry", target: { ...profile, contract: undefined } }));
    const cluster: Target = { ...made, shared: false };
    expect(pageKey(DRF, { is: "entry", target: cluster })).toBe(pageKey(DRF, { is: "entry", target: { ...cluster, contract: undefined } }));
  });
});

describe("who may start one", () => {
  const sources = (shell: Record<string, unknown>) => act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { offline: false, ...shell } as never }, h(ReadsProvider, { value: reads }, h(Sources))))));
  const action = () => button("New fragment") as HTMLButtonElement | undefined;

  test("an author of the whole installation may, and one of a single cluster may not, as the choice of a draft judges it too", async () => {
    answers["/profiles"] = { items: [] };
    await sources({ roles: ["author"] });
    await until(() => action()?.disabled === false);
    await sources({ roles: [], held: ["author"], clusters: new Map([["cl_a", ["author"]]]) });
    await until(() => action()?.disabled === true);
  });
});

describe("the versions offered", () => {
  test("go by their numbers, so v1.9 comes before v1.14 and the newest is last", () => {
    expect(sortVersions(["v1.14", "v1.9", "v1.15", "v1.10"])).toEqual(["v1.9", "v1.10", "v1.14", "v1.15"]);
  });
});

describe("the page", () => {
  test("asks a version the console has a document list for and a name, and offers no draft before the name", async () => {
    await mount(h(NewFragment));
    await says("Give the fragment a name to choose its draft.");
    expect(box.querySelector("h2, h1")!.textContent).toContain("New fragment");
    expect([...box.querySelectorAll("select option")].map((o) => o.textContent)).toEqual(["v1.14"]);
    expect(button("Choose a draft")).toBeUndefined();
    expect(box.textContent).not.toContain("Cluster (its Talos version");
  });

  test("is not offered by a server below API revision 47, which would refuse the version", async () => {
    await mount(h(NewFragment), 46);
    await says("This server serves API revision 46; a new fragment made for a Talos version needs revision 47 or later.");
    expect(box.querySelector(NAME)).toBeNull();
    await mount(h(NewFragment), 47);
    await until(() => box.querySelector(NAME) !== null);
  });

  test("a name that a shared fragment holds already offers no draft, and one that is free does", async () => {
    answers["/fragments"] = { items: [{ id: "frg_ntp", cluster: null, name: "ntp", revision: "frv_ntp", headRevision: 1 }] };
    answers["/fragments/frg_ntp/adoptions"] = { items: [] };
    answers["/fragment-revisions/frv_ntp"] = { id: "frv_ntp", name: "ntp", layer: "role", document: "machine: {}\n", declarations: { references: {}, embedded: [] }, contract: "v1.14" };
    await mount(h(NewFragment));
    await type(NAME, "ntp");
    await says("A shared fragment with this name exists already.");
    expect(button("Choose a draft")).toBeUndefined();
    await type(NAME, "chrony");
    await until(() => button("Choose a draft") !== undefined);
  });

  test("a library that cannot be read leaves the name unchecked and offers no draft", async () => {
    delete answers["/fragments"];
    await mount(h(NewFragment));
    await type(NAME, "ntp");
    await says("cannot be checked");
    expect(button("Choose a draft")).toBeUndefined();
  });

  test("the name and the version stay fixed once the choice is open, until the person asks to change them", async () => {
    answers["/drafts"] = { items: [] };
    await mount(h(NewFragment));
    await type(NAME, "ntp");
    await press("Choose a draft");
    await until(() => box.querySelector('input[name="title"]') !== null);
    expect((box.querySelector(NAME) as HTMLInputElement).readOnly).toBe(true);
    expect((box.querySelector("select") as HTMLSelectElement).disabled).toBe(true);
    expect((box.querySelector('input[name="title"]') as HTMLInputElement).value).toBe("New fragment ntp");
    await press("Change the name or version");
    expect((box.querySelector(NAME) as HTMLInputElement).readOnly).toBe(false);
    expect((box.querySelector("select") as HTMLSelectElement).disabled).toBe(false);
    expect(button("Choose a draft")).toBeDefined();
  });

  test("the name cannot be changed while the new draft is being made", async () => {
    answers["/drafts"] = { items: [] };
    submit.mockImplementation(() => new Promise(() => {}) as never);
    await mount(h(NewFragment));
    await type(NAME, "ntp");
    await press("Choose a draft");
    await until(() => button("Make the draft and edit") !== undefined);
    expect((button("Change the name or version") as HTMLButtonElement).disabled).toBe(false);
    await press("Make the draft and edit");
    expect(submit).toHaveBeenCalled();
    expect((button("Change the name or version") as HTMLButtonElement).disabled).toBe(true);
  });

  test("a name opens the choice of the draft, and the press opens the editor with the name and the version, with no write", async () => {
    await mount(h(NewFragment));
    await type(NAME, "  ntp ");
    await press("Choose a draft");
    await says("Publishing the draft moves only its cluster to what you save; no other cluster changes.");
    await press("Edit in this draft");
    expect(go).toHaveBeenCalledWith(editLink(DRF, made));
    expect(submit).not.toHaveBeenCalled();
  });

  test("a new draft asks its cluster in one word, since the version is already chosen", async () => {
    answers["/drafts"] = { items: [] };
    await mount(h(NewFragment));
    await type(NAME, "ntp");
    await press("Choose a draft");
    await until(() => [...box.querySelectorAll("label")].some((l) => l.textContent!.startsWith("Cluster:")));
    expect(box.textContent).not.toContain("Talos version decides which documents");
  });
});

describe("the editor of a new shared fragment", () => {
  const page = (target: Target) => h(DraftItem, { id: DRF, page: { is: "entry", target } });
  const note = () => box.querySelector('[data-testid="made-for"]')?.textContent;
  const layer = () => ([...box.querySelectorAll("select")].find((s) => [...s.options].some((o) => o.textContent === "role")) as HTMLSelectElement | undefined)?.value;

  // A shared Save pressed before the published fragment is read answers with a note and sends nothing: this line says it is read.
  const publishedRead = () => until(() => box.querySelector('[data-testid="followed-now"]') !== null);

  test("lists the documents of its own version, says so, and sends the version with the first Save", async () => {
    await mount(page(made));
    await until(() => note() !== undefined);
    expect(note()).toBe("Made for Talos v1.14. The documents you can add are those of that version.");
    expect(layer()).toBe("role");
    await until(() => chooser() !== null);
    await press("Edit as text");
    await type("textarea", "machine:\n  type: worker\n");
    await publishedRead();
    await press("Save");
    expect(sent()).toMatchObject({ method: "PUT", path: `/drafts/${DRF}/fragments/ntp`, body: { scope: "library", layer: "role", contract: "v1.14", document: "machine:\n  type: worker\n" } });
  });

  test("sends no version to a server below API revision 47, whatever the address says", async () => {
    await mount(page(made), 46);
    await until(() => chooser() !== null);
    await press("Edit as text");
    await type("textarea", "machine:\n  type: worker\n");
    await publishedRead();
    await press("Save");
    expect(sent().body).toMatchObject({ scope: "library" });
    expect(sent().body).not.toHaveProperty("contract");
  });

  test("reopened from the draft's entries, with no version in its address, it keeps the version its own revision names", async () => {
    answers["/clusters/cl_a"] = { id: "cl_a", name: "orchard", contract: "v1.15" };
    answers["/drafts"] = { items: [{ ...draft(DRF, "workers", "cl_a"), entries: [{ kind: "fragment", name: "ntp", scope: "library", revision: "frv_mine" }] }] };
    answers[`/drafts/${DRF}`] = (answers["/drafts"] as { items: unknown[] }).items[0];
    answers["/fragment-revisions/frv_mine"] = { id: "frv_mine", name: "ntp", layer: "role", document: "machine:\n  type: worker\n", declarations: { references: {}, embedded: [] }, contract: "v1.14" };
    await mount(page({ kind: "fragment", name: "ntp", shared: true }));
    await says("Made for Talos v1.14; this draft's cluster is on Talos v1.15.");
    expect(note()).toBe("Made for Talos v1.14; this draft's cluster is on Talos v1.15. Publishing adopts it for that cluster, which compiles it on its own version.");
    await press("Edit as text");
    await type("textarea", "machine:\n  type: controlplane\n");
    await publishedRead();
    await press("Save");
    expect(sent().body).toMatchObject({ scope: "library", contract: "v1.14", document: "machine:\n  type: controlplane\n" });
  });

  test("opened for a new fragment whose name a shared fragment holds, it says so and takes no Save", async () => {
    answers["/fragments"] = { items: [{ id: "frg_ntp", cluster: null, name: "ntp", revision: "frv_ntp", headRevision: 1 }] };
    answers["/fragments/frg_ntp/adoptions"] = { items: [] };
    answers["/fragment-revisions/frv_ntp"] = { id: "frv_ntp", name: "ntp", layer: "role", document: "machine: {}\n", declarations: { references: {}, embedded: [] }, contract: "v1.14" };
    await mount(page(made));
    await until(() => box.querySelector('[data-testid="name-taken"]') !== null && button("Save") !== undefined);
    expect(box.querySelector('[data-testid="name-taken"]')?.textContent).toContain("A shared fragment with this name exists already.");
    expect((button("Save") as HTMLButtonElement | undefined)?.disabled).toBe(true);
  });

  test("opened on a published shared fragment, with no version in its address, it is made for the version that fragment names", async () => {
    answers["/clusters/cl_a"] = { id: "cl_a", name: "orchard", contract: "v1.15" };
    answers["/fragments"] = { items: [{ id: "frg_ntp", cluster: null, name: "ntp", revision: "frv_ntp", headRevision: 1 }] };
    answers["/fragments/frg_ntp/adoptions"] = { items: [] };
    answers["/fragment-revisions/frv_ntp"] = { id: "frv_ntp", name: "ntp", layer: "role", document: "machine:\n  type: worker\n", declarations: { references: {}, embedded: [] }, contract: "v1.14" };
    await mount(page({ kind: "fragment", name: "ntp", shared: true }));
    await says("Made for Talos v1.14; this draft's cluster is on Talos v1.15.");
    expect(note()).toBe("Made for Talos v1.14; this draft's cluster is on Talos v1.15. Publishing adopts it for that cluster, which compiles it on its own version.");
  });

  test("says where the draft's cluster is on another version, and still lists the documents of the fragment's own", async () => {
    answers["/clusters/cl_a"] = { id: "cl_a", name: "orchard", contract: "v1.15" };
    await mount(page(made));
    await says("Made for Talos v1.14; this draft's cluster is on Talos v1.15.");
    expect(note()).toBe("Made for Talos v1.14; this draft's cluster is on Talos v1.15. Publishing adopts it for that cluster, which compiles it on its own version.");
    await until(() => chooser() !== null);
  });

  test("a cluster's own new fragment sends no version and shows no note", async () => {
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
