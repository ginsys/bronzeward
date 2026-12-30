// @vitest-environment happy-dom
// The fragment and profile editors on a cluster's own entry and on a shared one the draft holds (ginsys/bronzeward#1193
// part 6b-2, ginsys/bronzeward#1732): a mounted pane with a fake client, the request each Save and Remove sends, the sentence
// before the press, and the refusals before any send.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { AssignmentPane, ProfilePane } from "./composition.tsx";
import { forgetETag, FragmentPane, keepETag } from "./drafts.tsx";
import { unsaved, WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const entry = (over: Record<string, unknown>) => ({ kind: "fragment", name: "ntp", head: "frg_c", base: 1, revision: "frv_c", ...over });
const sharedFragment = entry({ scope: "library", head: "frg_s", adoptionBase: null, revision: "frv_s" });
const draftOf = (entries: unknown[], state = "open") => ({ id: DRF, cluster: "cl_a", title: "t", state, revision: 3, entries }) as never;
const head = (id: string, name: string, cluster: string | null, revision: string) => ({ id, name, cluster, revision, scope: cluster === null ? "library" : "cluster", layer: "global", headRevision: 1, createdAt: "2026-11-02T00:00:00Z" });

const revision = (id: string) => ({ id, cluster: null, name: "ntp", layer: "global", document: "ntp: pool\n", declarations: { references: {}, embedded: [] }, author: "idn_a", createdAt: "2026-11-02T00:00:00Z" });
const answers: Record<string, unknown> = {
  "/fragment-revisions/frv_c": revision("frv_c"),
  "/fragment-revisions/frv_s": { id: "frv_s", cluster: null, name: "ntp", layer: "global", document: "ntp: pool\n", declarations: { references: {}, embedded: [] }, author: "idn_a", createdAt: "2026-11-02T00:00:00Z" },
  "/fragment-revisions/frv_u": { ...revision("frv_u"), name: "a‮b" },
  "/fragments": { items: [head("frg_L1", "ntp-servers", null, "frv_L1"), head("frg_L2", "motd", null, "frv_L2"), head("frg_L3", "x‮y", null, "frv_L3"), head("frg_C1", "dns", "cl_a", "frv_C1")] },
  "/profiles": { items: [] },
  "/fragments/frg_L1/adoptions": { items: [] },
  "/fragments/frg_L2/adoptions": { items: [] },
  "/fragments/frg_L3/adoptions": { items: [] },
};
const follows = (cluster: string, revision: string) => ({ cluster, revision, adoptionRevision: 1, behind: false, release: null, via: null, machines: [] });

describe("the scope of the draft's editors", () => {
  let box: HTMLDivElement;
  let root: Root;
  let writes: Writes;
  let submit: ReturnType<typeof vi.spyOn>;
  const read = vi.fn(async (path: string) => (Object.hasOwn(answers, path) ? { kind: "ok", data: answers[path] } : { kind: "refused", status: 404, problem: null }));
  const reads = { client: { read }, settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true), undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => null } as unknown as Reads;
  beforeEach(() => {
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
    writes = new Writes(() => "p");
    submit = vi.spyOn(writes, "submit").mockImplementation(async () => ({ kind: "unknown" }) as never);
    forgetETag(DRF);
    keepETag(DRF, '"5-t"', undefined);
  });
  afterEach(async () => {
    unsaved.clear();
    await act(async () => root.unmount());
    box.remove();
  });
  const claim = vi.fn();
  const mount = (pane: unknown) =>
    act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["author"], offline: false } }, h(ReadsProvider, { value: reads }, pane as never)))));
  const settled = () => act(async () => void (await new Promise((r) => setTimeout(r, 20))));
  const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label);
  const type = (el: Element, value: string) =>
    act(async () => {
      const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
      Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
      el.dispatchEvent(new Event("input", { bubbles: true }));
    });
  const field = (selector: string) => box.querySelector(selector)!;
  const sent = (n = 0) => (submit.mock.calls[n]![0] as { spec: Record<string, unknown> }).spec;
  const fragmentPane = (draft: never, e?: unknown) => h(FragmentPane, { draft, entry: e as never, seeChange: () => {}, claim });

  test("a new fragment offers no shared choice: it is saved as the cluster's own and claims its plain name", async () => {
    claim.mockClear();
    await mount(fragmentPane(draftOf([])));
    expect(box.querySelector('input[type="checkbox"]')).toBeNull();
    expect(box.textContent!.toLowerCase()).not.toContain("shared");
    await type(field("label input[autocomplete]"), "ntp");
    await type(field("textarea"), "ntp: pool\n");
    await act(async () => void button("Save")!.click());
    expect(sent()).toMatchObject({ method: "PUT", path: `/drafts/${DRF}/fragments/ntp`, ifMatch: '"5-t"', body: { layer: "role", document: "ntp: pool\n", marks: null, declarations: null } });
    expect(Object.hasOwn(sent().body as object, "scope")).toBe(false);
    expect(claim).toHaveBeenCalledWith("ntp");
  });

  // A draft holds no shared entry that the person can make: one it holds leaves only by another person's adoption change
  // (persistence-api §3.1.3). The pane then keeps what was typed, and nothing is sent from it.
  const held = { name: "ntp", shared: true };
  const gonePane = (draft: never, e?: unknown) => h(FragmentPane, { draft, entry: e as never, seeChange: () => {}, claim, initial: held });
  const revised = (entries: unknown[], at: number) => ({ id: DRF, cluster: "cl_a", title: "t", state: "open", revision: at, entries }) as never;

  test("an open shared editor whose entry leaves the draft keeps the typed text read-only, sends nothing and overwrites nothing", async () => {
    const kept = answers["/fragments"];
    // A published fragment of the name: a pane with no entry would fill itself from it, over what was typed.
    answers["/fragments"] = { items: [head("frg_s", "ntp", null, "frv_s")] };
    answers["/fragments/frg_s/adoptions"] = { items: [] };
    try {
      await mount(gonePane(draftOf([sharedFragment]), sharedFragment));
      await settled();
      await act(async () => void button("Edit as text")?.click());
      await type(field("textarea"), "ntp: mine\n");
      await mount(gonePane(revised([], 4)));
      await settled();
      expect(box.querySelector('[data-testid="entry-gone"]')!.textContent).toBe("This draft no longer holds this shared fragment, so nothing is sent from here. Shared fragments are made and changed in the Library.");
      expect(box.querySelector('[data-testid="entry-gone"] a')!.getAttribute("href")).toBe("/sources");
      const text = box.querySelector("textarea")!;
      expect([text.value, text.readOnly]).toEqual(["ntp: mine\n", true]);
      expect(box.querySelector("h3")!.textContent).toBe("Fragment ntp (shared library)");
      expect(box.querySelector("h3 input")).toBeNull();
      expect(["Save", "Remove", "Revert to base"].filter((l) => button(l) !== undefined)).toEqual([]);
      expect(box.querySelector('[data-testid="shared-sentence"]')).toBeNull();
      expect(box.querySelector('[data-testid="followed-now"]')).toBeNull();
      expect(box.textContent).not.toContain("This draft already changes it");
      expect(box.textContent).not.toContain("Publishing adopts it");
      expect([...unsaved]).toHaveLength(1);
      expect(submit).not.toHaveBeenCalled();
    } finally {
      answers["/fragments"] = kept;
      delete answers["/fragments/frg_s/adoptions"];
    }
  });

  test("the entry back in a later read makes the editor work again, the typed text kept", async () => {
    await mount(gonePane(draftOf([sharedFragment]), sharedFragment));
    await settled();
    await act(async () => void button("Edit as text")?.click());
    await type(field("textarea"), "ntp: mine\n");
    await mount(gonePane(revised([], 4)));
    await settled();
    await mount(gonePane(revised([sharedFragment], 5), sharedFragment));
    await settled();
    expect(box.querySelector('[data-testid="entry-gone"]')).toBeNull();
    expect((box.querySelector("textarea") as HTMLTextAreaElement).value).toBe("ntp: mine\n");
    expect(button("Save")).toBeDefined();
  });

  // After "Show their change" the field holds their text and the person's own is kept aside, with no button left to show it.
  test("an entry that leaves while their change shows leaves the person's own text on the page", async () => {
    submit.mockImplementation(async (w: unknown) => {
      (w as { outcome: unknown }).outcome = { kind: "refused", status: 412, problem: null, replayed: false, cut: false };
      return (w as { outcome: never }).outcome;
    });
    const theirs = { ...sharedFragment, revision: "frv_t" };
    answers[`/drafts/${DRF}`] = { id: DRF, cluster: "cl_a", title: "t", state: "open", revision: 4, entries: [theirs] };
    answers["/fragment-revisions/frv_t"] = { ...revision("frv_t"), document: "ntp: theirs\n" };
    try {
      await mount(gonePane(draftOf([sharedFragment]), sharedFragment));
      await settled();
      await act(async () => void button("Edit as text")?.click());
      const boxOf = (label: string) => [...box.querySelectorAll("label")].find((l) => l.textContent!.startsWith(label))!.querySelector("textarea")!;
      await type(field("textarea"), "ntp: mine\n");
      await type(boxOf("Marks"), "/ntp\n");
      await act(async () => void button("Save")!.click());
      await settled();
      await act(async () => void button("Show their change")!.click());
      await mount(gonePane(revised([theirs], 4), theirs));
      await settled();
      expect((box.querySelector("textarea") as HTMLTextAreaElement).value).toBe("ntp: theirs\n");
      await mount(gonePane(revised([], 5)));
      await settled();
      expect([boxOf("Your text").value, boxOf("Your text").readOnly]).toEqual(["ntp: mine\n", true]);
      expect([boxOf("Your marks").value, boxOf("Your marks").readOnly]).toEqual(["/ntp\n", true]);
      expect(["Save", "Show their change", "Copy my text into the new revision"].filter((l) => button(l) !== undefined)).toEqual([]);
    } finally {
      delete answers[`/drafts/${DRF}`];
      delete answers["/fragment-revisions/frv_t"];
    }
  });

  test("a revert still reading when the entry leaves does not write over the typed text", async () => {
    answers["/fragments/frg_s"] = { id: "frg_s", revision: "frv_s", headRevision: 1 };
    let answer!: () => void;
    const gate = new Promise<void>((r) => (answer = r));
    const plain = read.getMockImplementation()!;
    read.mockImplementation(async (path: string) => {
      if (path === "/fragments/frg_s") await gate;
      return plain(path);
    });
    try {
      await mount(gonePane(draftOf([sharedFragment]), sharedFragment));
      await settled();
      await act(async () => void button("Edit as text")?.click());
      await type(field("textarea"), "ntp: mine\n");
      await act(async () => void button("Revert to base")!.click());
      await mount(gonePane(revised([], 4)));
      await settled();
      answer();
      await settled();
      expect((box.querySelector("textarea") as HTMLTextAreaElement).value).toBe("ntp: mine\n");
    } finally {
      read.mockImplementation(plain);
      delete answers["/fragments/frg_s"];
    }
  });

  // Guard, green before the change: the draft keeps a removal of a name it introduced as an entry with no revision.
  test("the person's own Remove keeps the editor, the answer and the sentence that it is removed", async () => {
    submit.mockImplementation(async (w: unknown) => {
      (w as { outcome: unknown }).outcome = { kind: "done", status: 200, data: {}, replayed: false, etag: '"6-t"' };
      return (w as { outcome: never }).outcome;
    });
    const introduced = { ...sharedFragment, head: null, base: null };
    await mount(gonePane(draftOf([introduced]), introduced));
    await settled();
    await act(async () => void button("Remove")!.click());
    await mount(gonePane(revised([{ ...introduced, revision: null }], 4), { ...introduced, revision: null }));
    await settled();
    expect(box.textContent).toContain("Removed in this draft.");
    expect(box.querySelector('[data-testid="entry-gone"]')).toBeNull();
    expect(box.querySelector('[data-testid="fragment-write"]')!.textContent).toContain('Fragment ntp removed from draft "t".');
  });

  test("an opened shared entry keeps its scope: Save sends it, Remove sends the scope query, and both are said before the press", async () => {
    await mount(fragmentPane(draftOf([sharedFragment]), sharedFragment));
    await settled();
    expect(box.querySelector("h3")!.textContent).toContain("shared library");
    expect(box.querySelector('input[type="checkbox"]')).toBeNull();
    expect(box.querySelector('[data-testid="shared-sentence"]')!.textContent).toContain("Remove records, in this draft, that the shared name leaves the library. Clusters that adopted it keep their revision.");
    await act(async () => void button("Save")!.click());
    expect(sent(0)).toMatchObject({ method: "PUT", path: `/drafts/${DRF}/fragments/ntp`, ifMatch: '"5-t"', body: { scope: "library" } });
    // A pane of its own for the Remove: the Save above is still unanswered in this one.
    await act(async () => root.unmount());
    root = createRoot(box);
    submit.mockClear();
    await mount(fragmentPane(draftOf([sharedFragment]), sharedFragment));
    await settled();
    await act(async () => void button("Remove")!.click());
    expect(sent(0)).toMatchObject({ method: "DELETE", path: `/drafts/${DRF}/fragments/ntp?scope=library`, ifMatch: '"5-t"' });
    expect(sent(0)["body"]).toBeUndefined();
  });

  test("an opened shared entry's name is shown only as safe text, in its heading and its label, while the request keeps the raw name", async () => {
    const odd = entry({ name: "a‮b", scope: "library", head: "frg_s", adoptionBase: null, revision: "frv_u" });
    await mount(fragmentPane(draftOf([odd]), odd));
    await settled();
    expect(box.querySelector("h3")!.textContent).toContain("(name not shown)");
    expect(box.textContent).not.toContain("‮");
    expect(box.querySelector("section")!.getAttribute("aria-label")).toBe("Fragment (name not shown)");
    // The write answers done: the message says it by the same safe name, though the request kept the raw one.
    submit.mockImplementation(async (w: unknown) => {
      (w as { outcome: unknown }).outcome = { kind: "done", status: 200, data: {}, replayed: false, etag: '"6-t"' };
      return (w as { outcome: never }).outcome;
    });
    await act(async () => void button("Remove")!.click());
    expect(sent(0)["path"]).toBe(`/drafts/${DRF}/fragments/${encodeURIComponent("a‮b")}?scope=library`);
    // Any render after the answer reads it; a keystroke is one.
    await type(field("textarea"), "x");
    expect(box.querySelector('[data-testid="fragment-write"]')!.textContent).toContain("Fragment (name not shown) removed from draft");
    expect(box.textContent).not.toContain("‮");
  });

  test("a cluster entry's Remove sends no query", async () => {
    const own = entry({});
    await mount(fragmentPane(draftOf([own]), own));
    await settled();
    await act(async () => void button("Remove")!.click());
    expect(sent(0)).toMatchObject({ method: "DELETE", path: `/drafts/${DRF}/fragments/ntp` });
    expect(box.querySelector('[data-testid="shared-sentence"]')).toBeNull();
  });

  test("a draft that holds the shared name takes a cluster's own fragment of that name, and no second one of the cluster's", async () => {
    await mount(fragmentPane(draftOf([sharedFragment])));
    await type(field("label input[autocomplete]"), "ntp");
    await type(field("textarea"), "a: 1\n");
    await act(async () => void button("Save")!.click());
    expect(submit).toHaveBeenCalledTimes(1);
    await act(async () => root.unmount());
    root = createRoot(box);
    submit.mockClear();
    await mount(fragmentPane(draftOf([entry({})])));
    await type(field("label input[autocomplete]"), "ntp");
    await type(field("textarea"), "a: 1\n");
    await act(async () => void button("Save")!.click());
    expect(submit).not.toHaveBeenCalled();
    expect(box.textContent).toContain("Not sent: this draft already holds fragment ntp. Open it from Entries to change it.");
  });

  // ginsys/bronzeward#1355: a shared name the cluster follows is one of the choices, in both pickers.
  describe("a shared name in the pickers", () => {
    const kept = { ...answers };
    beforeEach(() => {
      Object.assign(answers, {
        "/fragments/frg_L1/adoptions": { items: [follows("cl_a", "frv_a")] },
        "/fragments/frg_L2/adoptions": { items: [follows("cl_b", "frv_b"), { ...follows("cl_a", "frv_via"), via: "prf_x" }] },
        "/fragment-revisions/frv_a": { ...revision("frv_a"), name: "ntp-servers", layer: "site", number: 4 },
        "/profiles": { items: [head("prf_L1", "edge", null, "prv_L1"), head("prf_L2", "lab", null, "prv_L2")] },
        "/profiles/prf_L1/adoptions": { items: [follows("cl_a", "prv_a")] },
        "/profiles/prf_L2/adoptions": { items: [] },
        "/machines?cluster=cl_a": { items: [] },
      });
    });
    afterEach(() => {
      for (const k of Object.keys(answers)) if (!Object.hasOwn(kept, k)) delete answers[k];
      Object.assign(answers, kept);
    });
    const options = (label: string) => [...box.querySelectorAll(`select[aria-label="${label}"] option`)].map((o) => o.textContent);

    test("an assignment offers the adopted profile and the adopted fragment in its revision's layer", async () => {
      await mount(h(AssignmentPane, { draft: draftOf([]), entry: undefined, seeChange: () => {}, claim }));
      await settled();
      expect(options("Add to Profiles")).toEqual(["choose", "edge"]);
      expect(options("Add to Layer site")).toEqual(["choose", "ntp-servers"]);
      // dns is the cluster's own fragment; motd is followed by another cluster, and here only through a profile's pin.
      expect(options("Add to Layer global")).toEqual(["choose", "dns"]);
    });

    test("a cluster profile offers the adopted fragment's followed revision", async () => {
      await mount(h(ProfilePane, { draft: draftOf([]), entry: undefined, seeChange: () => {}, claim }));
      await settled();
      const offered = [...box.querySelectorAll("select option")].map((o) => o.textContent);
      expect(offered).toEqual(["choose", "dns (base, a revision)", "ntp-servers (base, revision 4)"]);
    });

    test("a pin of a followed revision is not called stale, also where the adoption read fails", async () => {
      const profileEntry = { kind: "profile", name: "workers", head: "prf_c", base: 1, revision: "prv_c", number: 1 };
      Object.assign(answers, { "/profile-revisions/prv_c": { id: "prv_c", name: "workers", number: 1, fragments: ["frv_a"] } });
      await mount(h(ProfilePane, { draft: draftOf([profileEntry]), entry: profileEntry as never, seeChange: () => {}, claim }));
      await settled();
      expect(box.textContent).toContain("ntp-servers revision 4");
      expect(box.textContent).not.toContain("pin is not current");
      await act(async () => root.unmount());
      root = createRoot(box);
      delete answers["/fragments/frg_L1/adoptions"];
      await mount(h(ProfilePane, { draft: draftOf([profileEntry]), entry: profileEntry as never, seeChange: () => {}, claim }));
      await settled();
      expect(box.textContent).toContain("Which shared fragments this cluster follows was not read");
      expect(box.textContent).not.toContain("pin is not current");
    });

    const assignment = (draft: never) => h(AssignmentPane, { draft, entry: undefined, seeChange: () => {}, claim });

    test("a list read again reads the adoptions again, so a name no longer followed is no longer offered", async () => {
      const render = (again: number) => act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["author"], offline: false } }, h(ReadsProvider, { value: { ...reads, again } }, assignment(draftOf([])))))));
      await render(0);
      await settled();
      expect(options("Add to Layer site")).toEqual(["choose", "ntp-servers"]);
      answers["/fragments/frg_L1/adoptions"] = { items: [] };
      await render(1);
      await settled();
      expect(options("Add to Layer site")).toEqual(["choose"]);
    });

    test("a followed name with a bidirectional control is never drawn as it is", async () => {
      Object.assign(answers, { "/fragments/frg_L3/adoptions": { items: [follows("cl_a", "frv_u")] }, "/fragment-revisions/frv_u": { ...revision("frv_u"), name: "x‮y", layer: "role" } });
      await mount(assignment(draftOf([])));
      await settled();
      expect(options("Add to Layer role")).toEqual(["choose", "(name not shown)"]);
      const select = box.querySelector('select[aria-label="Add to Layer role"]') as HTMLSelectElement;
      await act(async () => {
        Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")!.set!.call(select, "x‮y");
        select.dispatchEvent(new Event("change", { bubbles: true }));
      });
      await act(async () => void button("Add to layer role")!.click());
      expect(box.textContent).toContain("(name not shown)");
      expect(box.textContent).not.toContain("‮");
      expect([...box.querySelectorAll("[aria-label]")].map((e) => e.getAttribute("aria-label")).join("|")).not.toContain("‮");
    });

    test("a draft no longer open still says that a read failed, and reads again", async () => {
      delete answers["/fragments/frg_L1/adoptions"];
      await mount(assignment(draftOf([], "discarded")));
      await settled();
      expect(box.textContent).toContain("Which shared fragments this cluster follows was not read");
      expect(button("Read the followed names again")).toBeDefined();
    });

    const under = (value: Reads, pane: unknown) => h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["author"], offline: false } }, h(ReadsProvider, { value }, pane as never)));

    // As the shell settles (shell.tsx): a read with no answer under a view that keeps what it holds raises the offline
    // banner and sets nothing.
    const offline = () => {
      const kept: boolean[] = [];
      const settle = (res: { kind: string }, set: (r: unknown) => void, live: () => boolean, held: () => boolean) => {
        if (res.kind !== "transport") return reads.settle(res as never, set as never, live, held);
        kept.push(held());
        if (live() && !held()) set(res);
        return held();
      };
      return { kept, value: { ...reads, settle } as unknown as Reads };
    };
    const unanswered = (of: (path: string) => boolean) => {
      const answer = read.getMockImplementation()!;
      read.mockImplementation(async (path: string) => (of(path) ? ({ kind: "transport" } as never) : answer(path)));
      return () => void read.mockImplementation(answer);
    };

    test("an adoption read with no answer raises the offline banner, and the pane says what was not read", async () => {
      const { kept, value } = offline();
      const restore = unanswered((path) => path === "/fragments/frg_L1/adoptions");
      await act(async () => root.render(under(value, assignment(draftOf([])))));
      await settled();
      restore();
      expect(kept).toEqual([true]);
      expect(box.textContent).toContain("Which shared fragments this cluster follows was not read");
    });

    const assigned = { kind: "assignment", machine: "mch_1", head: "asg_1", base: 1, revision: "asr_1", number: 1 };
    const showComposition = async (value: Reads) => {
      Object.assign(answers, { "/assignment-revisions/asr_1": { id: "asr_1", number: 1, profiles: [], fragments: { site: ["ntp-servers"] } } });
      const pane = h(AssignmentPane, { draft: draftOf([assigned]), entry: assigned as never, seeChange: () => {}, claim });
      await act(async () => root.render(under(value, pane)));
      await settled();
      await act(async () => void button("Show composition and references")!.click());
      await settled();
      expect(box.querySelector('ol[aria-label="Composition order"]')!.textContent).toContain("site ntp-servers");
      return pane;
    };

    test("an unanswered read of the adoptions again keeps the composition on view", async () => {
      const { value } = offline();
      const pane = await showComposition(value);
      const restore = unanswered((path) => path.endsWith("/adoptions"));
      await act(async () => root.render(under({ ...value, again: 1 }, pane)));
      await settled();
      restore();
      expect(box.textContent).not.toContain("changed after this was read");
      expect(box.querySelector('ol[aria-label="Composition order"]')).not.toBeNull();
      // The pane says itself which names it does not offer, and reads them again on the press.
      expect(box.textContent).toContain("Which shared profiles and fragments this cluster follows was not read");
      expect(button("Read the followed names again")).toBeDefined();
    });

    test("while the adoptions are read again, no followed name is offered to pick", async () => {
      const pane = h(ProfilePane, { draft: draftOf([]), entry: undefined, seeChange: () => {}, claim });
      const offered = () => [...box.querySelectorAll("select option")].map((o) => o.textContent).join("|");
      await act(async () => root.render(under(reads, pane)));
      await settled();
      expect(offered()).toContain("ntp-servers");
      const answer = read.getMockImplementation()!;
      read.mockImplementation((path: string) => (path.endsWith("/adoptions") ? new Promise<never>(() => {}) : answer(path)));
      await act(async () => root.render(under({ ...reads, again: 1 } as never, pane)));
      await settled();
      read.mockImplementation(answer);
      expect(offered()).not.toContain("ntp-servers");
      expect(offered()).toContain("dns");
    });

    test("a cluster profile of a draft no longer open also says that a read failed, and reads again", async () => {
      delete answers["/fragments/frg_L1/adoptions"];
      await mount(h(ProfilePane, { draft: draftOf([], "discarded"), entry: undefined, seeChange: () => {}, claim }));
      await settled();
      expect(box.textContent).toContain("Which shared fragments this cluster follows was not read");
      expect(button("Read the followed names again")).toBeDefined();
    });

    test("a composition is not called changed while the adoptions are only being read again", async () => {
      const pane = await showComposition(reads);
      const answer = read.getMockImplementation()!;
      read.mockImplementation((path: string) => (path.endsWith("/adoptions") ? new Promise<never>(() => {}) : answer(path)));
      await act(async () => root.render(under({ ...reads, again: 1 } as never, pane)));
      await settled();
      read.mockImplementation(answer);
      expect(box.textContent).not.toContain("changed after this was read");
      expect(box.querySelector('ol[aria-label="Composition order"]')).not.toBeNull();
    });

    test("a later page whose position is refused is read again from the first", async () => {
      const answer = read.getMockImplementation()!;
      read.mockImplementation(async (path: string) => {
        if (path !== "/fragments/frg_L1/adoptions?cursor=c1") return answer(path);
        answers["/fragments/frg_L1/adoptions"] = { items: [follows("cl_a", "frv_a")] };
        return { kind: "restart", problem: {} } as never;
      });
      answers["/fragments/frg_L1/adoptions"] = { items: [], next: "c1" };
      await mount(assignment(draftOf([])));
      await settled();
      read.mockImplementation(answer);
      expect(options("Add to Layer site")).toEqual(["choose", "ntp-servers"]);
    });

    test("where an adoption read fails, the pane says so and reads again on the press", async () => {
      delete answers["/fragments/frg_L1/adoptions"];
      await mount(h(AssignmentPane, { draft: draftOf([]), entry: undefined, seeChange: () => {}, claim }));
      await settled();
      expect(box.textContent).toContain("Which shared fragments this cluster follows was not read, so none of those is offered.");
      expect(options("Add to Profiles")).toEqual(["choose", "edge"]);
      expect(options("Add to Layer site")).toEqual(["choose"]);
      answers["/fragments/frg_L1/adoptions"] = { items: [follows("cl_a", "frv_a")] };
      await act(async () => void button("Read the followed names again")!.click());
      await settled();
      expect(options("Add to Layer site")).toEqual(["choose", "ntp-servers"]);
    });
  });

  const options = () => [...box.querySelectorAll("select option")].map((o) => o.textContent ?? "").join("|");
  const pinFirst = async (revision: string) => {
    const select = box.querySelector("select") as HTMLSelectElement;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")!.set!.call(select, revision);
      select.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await act(async () => void button("Add to profile")!.click());
  };

  test("a new profile offers no shared choice, offers the cluster's fragments and sends no scope", async () => {
    await mount(h(ProfilePane, { draft: draftOf([]), entry: undefined, seeChange: () => {}, claim }));
    await settled();
    expect(box.querySelector('input[type="checkbox"]')).toBeNull();
    expect(box.querySelector("h3")!.textContent).not.toContain("shared");
    expect(options()).toContain("dns");
    expect(options()).not.toContain("ntp-servers");
    await type(field("label input[autocomplete]"), "edge");
    await pinFirst("frv_C1");
    await act(async () => void button("Save")!.click());
    expect(sent()).toMatchObject({ method: "PUT", path: `/drafts/${DRF}/profiles/edge`, body: { fragments: ["frv_C1"] } });
    expect(Object.hasOwn(sent().body as object, "scope")).toBe(false);
    expect(claim).toHaveBeenLastCalledWith("edge");
  });

  // Guard, green before the change: a shared profile the draft holds keeps its scope.
  test("a held shared profile offers shared fragments only and saves them under the scope", async () => {
    const shared = { kind: "profile", name: "edge", scope: "library", head: "prf_s", base: 1, revision: "prv_s", adoptionBase: null };
    answers["/profile-revisions/prv_s"] = { id: "prv_s", name: "edge", number: 1, fragments: [] };
    try {
      await mount(h(ProfilePane, { draft: draftOf([shared]), entry: shared as never, seeChange: () => {}, claim }));
      await settled();
      expect(box.textContent).toContain("A shared profile pins shared fragment revisions");
      expect(options()).toContain("ntp-servers");
      expect(options()).toContain("motd");
      expect(options()).not.toContain("dns");
      // A shared fragment named with a bidirectional control is offered as "(name not shown)", never by the raw name.
      expect(options()).toContain("(name not shown)");
      expect(box.textContent).not.toContain("‮");
      await pinFirst("frv_L1");
      await act(async () => void button("Save")!.click());
      expect(sent()).toMatchObject({ method: "PUT", path: `/drafts/${DRF}/profiles/edge`, body: { scope: "library", fragments: ["frv_L1"] } });
    } finally {
      delete answers["/profile-revisions/prv_s"];
    }
  });

  test("an open shared profile editor whose entry leaves the draft keeps its list and sends nothing", async () => {
    const shared = { kind: "profile", name: "edge", scope: "library", head: "prf_s", base: 1, revision: "prv_s", adoptionBase: null };
    answers["/profile-revisions/prv_s"] = { id: "prv_s", name: "edge", number: 1, fragments: [] };
    const pane = (entries: unknown[], at: number, e?: unknown) => h(ProfilePane, { draft: { id: DRF, cluster: "cl_a", title: "t", state: "open", revision: at, entries } as never, entry: e as never, seeChange: () => {}, claim, initial: { name: "edge", shared: true } });
    try {
      await mount(pane([shared], 3, shared));
      await settled();
      await pinFirst("frv_L1");
      await mount(pane([], 4));
      await settled();
      expect(box.querySelector('[data-testid="entry-gone"]')!.textContent).toBe("This draft no longer holds this shared profile, so nothing is sent from here. Shared profiles are made and changed in the Library.");
      expect(box.querySelector('ol[aria-label="Pinned fragment revisions"]')!.textContent).toContain("ntp-servers");
      expect([...box.querySelectorAll("button")].filter((b) => !b.disabled).map((b) => b.textContent)).toEqual([]);
      expect([button("Save"), button("Remove"), box.querySelector('[data-testid="shared-sentence"]')]).toEqual([undefined, undefined, null]);
      expect([...unsaved]).toHaveLength(1);
      expect(submit).not.toHaveBeenCalled();
    } finally {
      delete answers["/profile-revisions/prv_s"];
    }
  });

  test("a profile that leaves while their change shows leaves the person's own list on the page", async () => {
    submit.mockImplementation(async (w: unknown) => {
      (w as { outcome: unknown }).outcome = { kind: "refused", status: 412, problem: null, replayed: false, cut: false };
      return (w as { outcome: never }).outcome;
    });
    const shared = { kind: "profile", name: "edge", scope: "library", head: "prf_s", base: 1, revision: "prv_s", adoptionBase: null };
    const theirs = { ...shared, revision: "prv_t" };
    answers["/profile-revisions/prv_s"] = { id: "prv_s", name: "edge", number: 1, fragments: [] };
    answers["/profile-revisions/prv_t"] = { id: "prv_t", name: "edge", number: 2, fragments: ["frv_L2"] };
    answers[`/drafts/${DRF}`] = { id: DRF, cluster: "cl_a", title: "t", state: "open", revision: 4, entries: [theirs] };
    const pane = (entries: unknown[], at: number, e?: unknown) => h(ProfilePane, { draft: { id: DRF, cluster: "cl_a", title: "t", state: "open", revision: at, entries } as never, entry: e as never, seeChange: () => {}, claim, initial: { name: "edge", shared: true } });
    try {
      await mount(pane([shared], 3, shared));
      await settled();
      await pinFirst("frv_L1");
      await act(async () => void button("Save")!.click());
      await settled();
      await act(async () => void button("Show their change")!.click());
      await mount(pane([theirs], 4, theirs));
      await settled();
      expect(box.querySelector('ol[aria-label="Pinned fragment revisions"]')!.textContent).toContain("motd");
      await mount(pane([], 5));
      await settled();
      expect(box.querySelector('ol[aria-label="Your pins"]')!.textContent).toContain("ntp-servers");
      expect(["Save", "Show their change", "Copy my text into the new revision"].filter((l) => button(l) !== undefined)).toEqual([]);
    } finally {
      for (const path of ["/profile-revisions/prv_s", "/profile-revisions/prv_t", `/drafts/${DRF}`]) delete answers[path];
    }
  });
});
