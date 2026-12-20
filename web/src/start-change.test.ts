// @vitest-environment happy-dom
// Starting a change from the object a person reads (ginsys/bronzeward#1355): the choice of the draft, that nothing is
// made before the press, and the editor the draft page then opens with the published text in it.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { DraftItem, editor, EMPTY, forgetETag, FRESH } from "./drafts.tsx";
import { unsaved, WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { ShellContext } from "./shell.tsx";
import { draftRoute, editLink, type Target } from "./draft-paths.ts";
import { StartChange } from "./start-change.tsx";
import { NEW_FRAGMENT_CLUSTER } from "./words.ts";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const draft = (id: string, title: string, cluster: string, entries: unknown[] = []) => ({ id, title, cluster, state: "open", revision: 3, entries });
const fragment: Target = { kind: "fragment", name: "ntp", shared: false };
const head = { id: "frg_c", name: "ntp", cluster: "cl_a", scope: "cluster", layer: "site", revision: "frv_p", revisionNumber: 2, headRevision: 2, createdAt: "2026-11-02T00:00:00Z" };
const revision = (id: string, document: string) => ({ id, cluster: "cl_a", name: "ntp", number: 2, layer: "site", document, declarations: { references: {}, embedded: [] }, author: "idn_a", createdAt: "2026-11-02T00:00:00Z" });

let box: HTMLDivElement;
let root: Root;
let answers: Record<string, unknown>;
let writes: Writes;
let submit: ReturnType<typeof vi.spyOn>;
const go = vi.fn();
// A draft's read carries its ETag, as the server's does: a write's If-Match is the one the page kept from it.
const read = async (path: string) => (Object.hasOwn(answers, path) ? { kind: "ok", data: answers[path], ...(path === `/drafts/${DRF}` && { etag: '"5-t"' }) } : { kind: "refused", status: 404, problem: null });
const client = { read };
const settle = (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true);
const undropped = () => () => true;
const reads = { client, settle, undropped, view: "", again: 0, regained: 0, go, failure: () => null } as unknown as Reads;

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  writes = new Writes(() => "p");
  submit = vi.spyOn(writes, "submit").mockImplementation(async () => ({ kind: "unknown" }) as never);
  go.mockClear();
  forgetETag(DRF);
  answers = {
    "/drafts": { items: [] },
    "/clusters": { items: [{ id: "cl_a", name: "orchard" }, { id: "cl_b", name: "lab" }] },
    "/fragments": { items: [head] },
    "/fragment-revisions/frv_p": revision("frv_p", "ntp: published\n"),
  };
});
afterEach(async () => {
  unsaved.clear();
  await act(async () => root.unmount());
  box.remove();
});

const mount = (child: unknown, roles = ["author"]) =>
  act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: roles as never, offline: false } }, h(ReadsProvider, { value: reads }, child as never)))));
const settled = () => act(async () => void (await new Promise((r) => setTimeout(r, 30))));
const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label);
const press = (label: string) => act(async () => void button(label)!.click());
const radios = () => [...box.querySelectorAll<HTMLInputElement>('input[type="radio"]')];
const labels = () => radios().map((r) => r.closest("label")!.textContent!.trim());
const chooser = (target = fragment, cluster: string | null = "cl_a") => h(StartChange, { target, cluster, what: "Change fragment ntp", label: "Edit" });
const sent = () => (submit.mock.calls[0]![0] as { spec: Record<string, unknown> }).spec;

describe("the choice of the draft", () => {
  test("an editor's address carries the entry, and back (ginsys/bronzeward#1542)", () => {
    const t: Target = { kind: "profile", name: "a b&c", shared: true };
    const [path, query] = editLink(DRF, t).split("?") as [string, string];
    expect(draftRoute(path, query)).toEqual({ draft: DRF, page: { is: "entry", target: t } });
    expect(draftRoute("/drafts/" + DRF + "/release", "")).toBeUndefined();
  });

  // ginsys/bronzeward#1542: "New profile: which draft takes this change?" never said that a change is first collected in a draft.
  test("the choice says in words that a change is first collected in a draft, under a title that asks to choose that draft", async () => {
    await mount(h(StartChange, { target: { kind: "profile", name: "", shared: false }, cluster: null, what: "New profile", label: "New profile" }));
    await press("New profile");
    await settled();
    expect(box.querySelector("form")!.getAttribute("aria-label")).toBe("New profile: choose the draft that collects this change");
    expect(box.querySelector(".panel-head h3, h3")!.textContent).toBe("New profile: choose the draft that collects this change");
    expect(box.textContent).toContain("A change is first collected in a draft. It takes effect only when that draft is published.");
    expect(box.textContent).not.toContain("which draft takes this change");
  });

  test("with no open draft nothing is made before the press, which makes one in the object's cluster", async () => {
    await mount(chooser());
    await press("Edit");
    await settled();
    expect(labels()).toEqual(["A new draft"]);
    expect(box.querySelector<HTMLInputElement>('input[name="title"]')!.value).toBe("Change fragment ntp");
    expect(submit).not.toHaveBeenCalled();
    await press("Make the draft and edit");
    expect(sent()).toMatchObject({ method: "POST", path: "/drafts", body: { cluster: "cl_a", title: "Change fragment ntp" } });
  });

  test("the one open draft of the cluster is shown chosen, and the press opens its editor without a write", async () => {
    answers["/drafts"] = { items: [draft(DRF, "workers", "cl_a"), draft("drf_b", "other", "cl_b"), { ...draft("drf_c", "old", "cl_a"), state: "published" }] };
    await mount(chooser());
    await press("Edit");
    await settled();
    expect(labels()).toEqual(["workers, cluster orchard", "A new draft"]);
    expect(radios()[0]!.checked).toBe(true);
    await press("Edit in this draft");
    expect(go).toHaveBeenCalledWith(editLink(DRF, fragment));
    expect(submit).not.toHaveBeenCalled();
  });

  test("of several open drafts none is chosen for the person, and one that already changes the entry says so", async () => {
    const changed = { kind: "fragment", name: "ntp", head: "frg_c", base: 1, revision: "frv_d", number: 3 };
    answers["/drafts"] = { items: [draft(DRF, "workers", "cl_a", [changed]), draft("drf_d", "workers", "cl_a")] };
    await mount(chooser());
    await press("Edit");
    await settled();
    expect(labels()).toEqual(["workers, cluster orchard (already changes this)", "workers, cluster orchard", "A new draft"]);
    expect(radios().some((r) => r.checked)).toBe(false);
    await press("Edit in this draft");
    expect(go).not.toHaveBeenCalled();
    await act(async () => void radios()[1]!.click());
    await press("Edit in this draft");
    expect(go).toHaveBeenCalledWith(editLink("drf_d", fragment));
  });

  test("a shared name is offered the drafts of every cluster, says that one cluster moves, and asks the new draft's", async () => {
    answers["/drafts"] = { items: [draft(DRF, "workers", "cl_a"), draft("drf_b", "other", "cl_b")] };
    await mount(chooser({ ...fragment, shared: true }, null));
    await press("Edit");
    await settled();
    expect(labels()).toEqual(["workers, cluster orchard", "other, cluster lab", "A new draft"]);
    expect(box.textContent).toContain("Publishing the draft moves only its cluster to what you save; no other cluster changes.");
    await act(async () => void radios()[2]!.click());
    expect([...box.querySelectorAll('select[name="cluster"] option')].map((o) => o.textContent)).toEqual(["choose", "orchard", "lab"]);
  });

  test("a new fragment, which has no cluster yet, asks the cluster and says that its Talos version decides the documents it can add (ginsys/bronzeward#1359)", async () => {
    await mount(chooser({ kind: "fragment", name: "", shared: false }, null));
    await press("Edit");
    await settled();
    const label = box.querySelector('select[name="cluster"]')!.closest("label")!.textContent!;
    expect(label).toContain(NEW_FRAGMENT_CLUSTER);
    expect(label).toContain("Talos version");
    // A profile holds no Talos document: its question is the cluster alone.
    await act(async () => root.unmount());
    root = createRoot(box);
    await mount(chooser({ kind: "profile", name: "", shared: false }, null));
    await press("Edit");
    await settled();
    expect(box.querySelector('select[name="cluster"]')!.closest("label")!.textContent).not.toContain("Talos version");
  });

  test("a person who is no author gets no choice, also from an address that asks for it open", async () => {
    await mount(chooser(), ["viewer"]);
    expect(button("Edit")!.disabled).toBe(true);
    // Its own instance, as a page opened by the link is: the one above keeps its closed state.
    await mount(h(StartChange, { key: "from-address", target: fragment, cluster: "cl_a", what: "Change fragment ntp", label: "Edit", opened: true }), ["viewer"]);
    await settled();
    expect(radios()).toEqual([]);
    expect(button("Edit")!.disabled).toBe(true);
  });

  test("no choice by cluster is asked before the clusters are read", async () => {
    delete answers["/clusters"];
    answers["/drafts"] = { items: [draft(DRF, "workers", "cl_a")] };
    await mount(chooser());
    await press("Edit");
    await settled();
    expect(radios()).toEqual([]);
  });

  test("once the draft is made the choice offers its editor and no second draft", async () => {
    submit.mockImplementation(async (w: unknown) => {
      (w as { outcome: unknown }).outcome = { kind: "done", status: 201, data: draft(DRF, "Change fragment ntp", "cl_a"), replayed: false, etag: '"1-t"' };
      return (w as { outcome: never }).outcome;
    });
    await mount(chooser());
    await press("Edit");
    await settled();
    await press("Make the draft and edit");
    await settled();
    expect(button("Make the draft and edit")).toBeUndefined();
    const link = [...box.querySelectorAll("a")].find((a) => a.textContent === "Open its editor")!;
    expect(link.getAttribute("href")).toBe(editLink(DRF, fragment));
    // Nothing is left to choose or send.
    expect(box.querySelector("form")).toBeNull();
    expect(radios()).toEqual([]);
  });

  test("a create answered as done with no draft named still ends the form", async () => {
    submit.mockImplementation(async (w: unknown) => {
      (w as { outcome: unknown }).outcome = { kind: "done", status: 201, data: null, replayed: false, etag: undefined };
      return (w as { outcome: never }).outcome;
    });
    await mount(chooser());
    await press("Edit");
    await settled();
    await press("Make the draft and edit");
    await settled();
    expect(button("Make the draft and edit")).toBeUndefined();
    expect(box.querySelector("form")).toBeNull();
    expect(submit).toHaveBeenCalledTimes(1);
  });

  test("the suggested title is one the server takes: at most 256 bytes", async () => {
    await mount(h(StartChange, { target: fragment, cluster: "cl_a", what: `Change what ${"é".repeat(200)} gets`, label: "Edit" }));
    await press("Edit");
    await settled();
    const title = box.querySelector<HTMLInputElement>('input[name="title"]')!.value;
    expect(new TextEncoder().encode(title).length).toBeLessThanOrEqual(256);
    expect(title.startsWith("Change what é")).toBe(true);
  });
});

describe("the fill", () => {
  const load = { kind: "load" as const, text: { ...EMPTY, document: "published" } };

  test("fills an editor nothing was done in", () => {
    expect(editor(FRESH, load).held.document).toBe("published");
  });

  test("never one the person typed in and emptied again", () => {
    const typed = editor(FRESH, { kind: "type", held: { ...EMPTY, document: "mine" } });
    const cleared = editor(typed, { kind: "type", held: EMPTY });
    expect(editor(cleared, load).held.document).toBe("");
  });
});

describe("the editor a draft page opens on", () => {
  const page = (target: Target) => h(DraftItem, { id: DRF, page: { is: "entry", target } });
  const area = () => box.querySelector("textarea") as HTMLTextAreaElement;
  const asText = async () => {
    if (button("Edit as text") !== undefined) await press("Edit as text");
  };

  test("starts with the published text, which is not an unsaved change, and saves over the revision it showed", async () => {
    answers[`/drafts/${DRF}`] = draft(DRF, "workers", "cl_a");
    await mount(page(fragment));
    await settled();
    await asText();
    expect(area().value).toBe("ntp: published\n");
    expect(box.textContent).not.toContain("(unsaved)");
    expect(box.textContent).toContain("The editor holds what is published now.");
    expect((box.querySelector("h3 input") as HTMLInputElement).readOnly).toBe(true);
    await press("Save");
    expect(sent()).toMatchObject({ method: "PUT", path: `/drafts/${DRF}/fragments/ntp`, ifMatch: '"5-t"', body: { baseRevision: "frv_p", layer: "site", document: "ntp: published\n" } });
  });

  test("a removed head after the fill is said, and the text stays", async () => {
    answers[`/drafts/${DRF}`] = draft(DRF, "workers", "cl_a");
    submit.mockImplementation(async (w: unknown) => {
      (w as { outcome: unknown }).outcome = { kind: "refused", status: 409, problem: { type: "urn:bronzeward:problem:conflict", title: "Conflict", status: 409, rule: "stale-base" } };
      return (w as { outcome: never }).outcome;
    });
    await mount(page(fragment));
    await settled();
    await asText();
    answers["/fragments"] = { items: [{ ...head, revision: null, headRevision: 3 }] };
    await press("Save");
    await settled();
    expect(area().value).toBe("ntp: published\n");
    expect(box.textContent).toContain("is no longer published");
  });

  test("a shared name the draft removes shows what is published before a Save can name it", async () => {
    const removed = { kind: "fragment", name: "ntp", scope: "library", head: "frg_s", base: 2, adoptionBase: null, revision: null, number: null };
    answers[`/drafts/${DRF}`] = draft(DRF, "workers", "cl_a", [removed]);
    answers["/fragments"] = { items: [{ ...head, id: "frg_s", cluster: null, scope: "library" }] };
    answers["/fragments/frg_s/adoptions"] = { items: [] };
    await mount(page({ ...fragment, shared: true }));
    await settled();
    expect(box.querySelector('[data-testid="published-now"]')!.textContent).toContain("is already published");
  });

  test("a removal whose published head has moved since says that it moved", async () => {
    const removed = { kind: "fragment", name: "ntp", scope: "library", head: "frg_s", base: 1, adoptionBase: null, revision: null, number: null };
    answers[`/drafts/${DRF}`] = draft(DRF, "workers", "cl_a", [removed]);
    answers["/fragments"] = { items: [{ ...head, id: "frg_s", cluster: null, scope: "library" }] };
    answers["/fragments/frg_s/adoptions"] = { items: [] };
    await mount(page({ ...fragment, shared: true }));
    await settled();
    // A removal has no text of its own to compare.
    expect(box.querySelector('[data-testid="published-now"]')!.textContent).toContain("changed after this draft removed it");
    expect(box.querySelector('[data-testid="published-now"]')!.textContent).not.toContain("you wrote");
  });

  test("a name with the key's separator opens no other entry", async () => {
    const shared = { kind: "fragment", name: "ntp", scope: "library", head: "frg_s", base: 2, adoptionBase: null, revision: "frv_d", number: 3 };
    answers[`/drafts/${DRF}`] = draft(DRF, "workers", "cl_a", [shared]);
    answers["/fragment-revisions/frv_d"] = revision("frv_d", "ntp: of the draft\n");
    await mount(page({ kind: "fragment", name: "ntp:library", shared: false }));
    await settled();
    expect(box.querySelector("h3")!.textContent).not.toContain("shared library");
    expect(box.textContent).not.toContain("ntp: of the draft");
  });

  test("Add on the draft page goes to a blank editor's own page, which opens a name that is typed and not read only (ginsys/bronzeward#1542)", async () => {
    answers[`/drafts/${DRF}`] = draft(DRF, "workers", "cl_a");
    await mount(h(DraftItem, { id: DRF }));
    await settled();
    expect(box.querySelector("textarea")).toBeNull();
    await press("Add fragment");
    expect(go).toHaveBeenCalledWith(editLink(DRF, { kind: "fragment", name: "", shared: false }));
    await mount(page({ kind: "fragment", name: "", shared: false }));
    await settled();
    const name = box.querySelector("h3 input") as HTMLInputElement;
    expect([name.value, name.readOnly]).toEqual(["", false]);
    expect([...box.querySelectorAll("a")].map((a) => a.textContent)).toContain("Back to the draft");
  });

  test("an address opens no editor on a draft that is closed", async () => {
    answers[`/drafts/${DRF}`] = { ...draft(DRF, "workers", "cl_a"), state: "discarded" };
    await mount(page(fragment));
    await settled();
    expect(box.querySelector("textarea")).toBeNull();
  });

  test("an address that changes on the same page leaves the open editor, which names what it saves", async () => {
    answers[`/drafts/${DRF}`] = draft(DRF, "workers", "cl_a");
    answers["/fragments"] = { items: [head, { ...head, id: "frg_m", name: "motd", revision: "frv_m" }] };
    await mount(page(fragment));
    await settled();
    await mount(page({ ...fragment, name: "motd" }));
    await settled();
    await asText();
    expect(area().value).toBe("ntp: published\n");
    expect((box.querySelector("h3 input") as HTMLInputElement).value).toBe("ntp");
  });

  test("on an entry the draft already holds, the editor holds the draft's text and says so", async () => {
    answers[`/drafts/${DRF}`] = draft(DRF, "workers", "cl_a", [{ kind: "fragment", name: "ntp", head: "frg_c", base: 2, revision: "frv_d", number: 3 }]);
    answers["/fragment-revisions/frv_d"] = revision("frv_d", "ntp: of the draft\n");
    await mount(page(fragment));
    await settled();
    await asText();
    expect(area().value).toBe("ntp: of the draft\n");
    expect(box.textContent).toContain("the editor holds the draft's text");
  });

  test("a machine's assignment starts with what is published for it", async () => {
    answers[`/drafts/${DRF}`] = draft(DRF, "workers", "cl_a");
    answers["/assignments"] = { items: [{ id: "asg_1", cluster: "cl_a", machine: "mch_1", revision: "asr_p", revisionNumber: 1, headRevision: 1, createdAt: "2026-11-02T00:00:00Z" }] };
    answers["/assignment-revisions/asr_p"] = { id: "asr_p", number: 1, profiles: ["workers"], fragments: {} };
    answers["/profiles"] = { items: [] };
    answers["/machines?cluster=cl_a"] = { items: [] };
    await mount(page({ kind: "assignment", name: "mch_1", shared: false }));
    await settled();
    expect([...box.querySelectorAll('ol[aria-label="Profiles"] li')].map((l) => l.textContent!.split(" ")[0])).toEqual(["workers"]);
    expect(box.textContent).not.toContain("(unsaved)");
  });
});
