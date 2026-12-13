// @vitest-environment happy-dom
// Starting a change from the object a person reads (ginsys/bronzeward#1355): the choice of the draft, that nothing is
// made before the press, and the editor the draft page then opens with the published text in it.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { DraftItem, forgetETag } from "./drafts.tsx";
import { unsaved, WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { ShellContext } from "./shell.tsx";
import { editLink, StartChange, type Target, targetOf } from "./start-change.tsx";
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
const read = async (path: string) => (Object.hasOwn(answers, path) ? { kind: "ok", data: answers[path] } : { kind: "refused", status: 404, problem: null });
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
  test("a draft page's address carries the editor, and back", () => {
    const t: Target = { kind: "profile", name: "a b&c", shared: true };
    expect(targetOf(editLink(DRF, t).split("?")[1]!)).toEqual(t);
    expect(targetOf("edit=release")).toBeUndefined();
    expect(targetOf("")).toBeUndefined();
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

  test("a person who is no author gets no choice", async () => {
    await mount(chooser(), ["viewer"]);
    expect(button("Edit")!.disabled).toBe(true);
  });
});

describe("the editor a draft page opens on", () => {
  const page = (start: Target) => h(DraftItem, { id: DRF, start });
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
