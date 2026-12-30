// @vitest-environment happy-dom
// A Save names the published revision the pane showed (ginsys/bronzeward#1366): a mounted fragment, profile or assignment
// pane with a fake client, what it shows of the published head, what each Save and Remove sends, and the refusals.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { AssignmentPane, PINS_BEING_READ, PINS_NOT_READ, ProfilePane, READ_PIN_NAMES_AGAIN } from "./composition.tsx";
import { forgetETag, FragmentPane, keepETag } from "./drafts.tsx";
import { unsaved, WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { staleWords } from "./problems.tsx";
import { notReading, notReadFailed, READ_PUBLISHED_AGAIN } from "./published.tsx";
import { ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const MCH = "mch_k2pq3rstuvwxyz234567abcdef";
const draftOf = (entries: unknown[] = []) => ({ id: DRF, cluster: "cl_a", title: "t", state: "open", revision: 3, entries }) as never;
const head = (name: string, cluster: string | null, revision: string | null, headRevision = 1) => ({ id: `frg_${name}`, name, cluster, revision, revisionNumber: 3, headRevision, scope: cluster === null ? "library" : "cluster", layer: "global", createdAt: "2026-11-02T00:00:00Z" });
const fragmentRevision = (id: string, document: string) => ({ id, cluster: "cl_a", name: "ntp", layer: "global", document, declarations: { references: {}, embedded: [] }, author: "idn_a", createdAt: "2026-11-02T00:00:00Z" });
/** A cluster's use of a shared head, as `GET /fragments/{id}/adoptions` lists it. */
const use = (cluster: string, revision: string, via: string | null) => ({ cluster, revision, via, adoptionRevision: 3, behind: false, release: null, machines: [] });
/** No revision identifier is text a person reads. */
const IDENTIFIER = /\b(frv|prv|asr)_/;

describe("a Save names the published revision the pane showed", () => {
  let box: HTMLDivElement;
  let root: Root;
  let writes: Writes;
  let submit: ReturnType<typeof vi.spyOn>;
  let answers: Record<string, unknown>;
  /** Paths whose answer waits until `release` is called, and paths that fail. */
  let held: Map<string, (() => void)[]>;
  let failing: Set<string>;
  const read = vi.fn(async (path: string) => {
    if (held.has(path)) await new Promise<void>((r) => held.get(path)!.push(r));
    return !failing.has(path) && Object.hasOwn(answers, path) ? { kind: "ok", data: answers[path] } : { kind: "refused", status: failing.has(path) ? 500 : 404, problem: null };
  });
  const reads = { client: { read }, settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true), undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => null } as unknown as Reads;

  beforeEach(() => {
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
    writes = new Writes(() => "p");
    submit = vi.spyOn(writes, "submit").mockImplementation(async () => ({ kind: "unknown" }) as never);
    held = new Map();
    failing = new Set();
    answers = {
      "/fragments": { items: [head("ntp", "cl_a", "frv_new", 2), head("ntp", "cl_other", "frv_elsewhere"), head("ntp", null, "frv_lib", 4), head("gone", "cl_a", null, 3), head("ntp-servers", "cl_a", "frv_servers", 1)] },
      // The shared ntp, which this cluster follows at the published revision and another cluster at an older one.
      "/fragments/frg_ntp/adoptions": { items: [use("cl_a", "frv_lib", null), use("cl_other", "frv_old", null)] },
      "/fragment-revisions/frv_new": fragmentRevision("frv_new", "ntp: published\n"),
      "/fragment-revisions/frv_servers": fragmentRevision("frv_servers", "ntp: servers\n"),
      "/fragment-revisions/frv_lib": fragmentRevision("frv_lib", "ntp: library\n"),
      "/fragment-revisions/frv_mine": fragmentRevision("frv_mine", "ntp: mine\n"),
      "/profiles": { items: [{ id: "prf_a", name: "workers", cluster: "cl_a", scope: "cluster", revision: "prv_new", headRevision: 2 }] },
      "/profile-revisions/prv_new": { id: "prv_new", cluster: "cl_a", name: "workers", fragments: ["frv_new"], author: "idn_a", createdAt: "2026-11-02T00:00:00Z" },
      "/assignments": { items: [{ id: "asg_a", cluster: "cl_a", machine: MCH, revision: "asr_new", headRevision: 2 }] },
      "/assignment-revisions/asr_new": { id: "asr_new", cluster: "cl_a", machine: MCH, profiles: ["workers"], fragments: { role: ["ntp"] }, author: "idn_a", createdAt: "2026-11-02T00:00:00Z" },
      [`/machines?cluster=cl_a`]: { items: [{ id: MCH, cluster: "cl_a", name: "worker-1", platform: "metal", talosEndpoints: ["https://m.example.test"] }] },
    };
    forgetETag(DRF);
    keepETag(DRF, '"5-t"', undefined);
  });
  afterEach(async () => {
    unsaved.clear();
    await act(async () => root.unmount());
    box.remove();
  });

  const mount = (pane: unknown) =>
    act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["author"], offline: false } }, h(ReadsProvider, { value: reads }, pane as never)))));
  const settled = () => act(async () => void (await new Promise((r) => setTimeout(r, 20))));
  const release = (path: string) => {
    const waiting = held.get(path) ?? [];
    held.delete(path);
    waiting.forEach((r) => r());
    return settled();
  };
  const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label);
  const press = async (label: string) => {
    await act(async () => void button(label)!.click());
    await settled();
  };
  const type = async (el: Element, value: string) => {
    await act(async () => {
      const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : el instanceof HTMLSelectElement ? HTMLSelectElement.prototype : HTMLInputElement.prototype;
      Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
      el.dispatchEvent(new Event(el instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }));
    });
    await settled();
  };
  const nameField = () => box.querySelector("label input[autocomplete]")!;
  const editorText = () => box.querySelector("textarea")!.value;
  const view = () => box.querySelector('[data-testid="published-now"]');
  const note = () => box.querySelector('[data-testid="editor-note"]')?.textContent;
  const sent = (n = 0) => (submit.mock.calls[n]![0] as { spec: { path: string; body?: Record<string, unknown> } }).spec;
  const seen = () => box.textContent + [...box.querySelectorAll("textarea")].map((t) => t.value).join("");
  const fragmentPane = (entry?: unknown) => h(FragmentPane, { draft: draftOf(entry === undefined ? [] : [entry]), entry: entry as never, seeChange: () => {}, claim: () => {} });

  test("nothing is sent while the published head is unread, and a name with no published text sends no revision", async () => {
    held.set("/fragment-revisions/frv_new", []);
    await mount(fragmentPane());
    await type(nameField(), "ntp");
    await press("Save");
    expect(submit).not.toHaveBeenCalled();
    expect(note()).toBe(notReading("fragment"));
    await release("/fragment-revisions/frv_new");
    await press("Save");
    expect(sent().body).toMatchObject({ baseRevision: "frv_new", document: "" });
  });

  test.each(["motd", "gone"])("%s has nothing published: nothing is shown and the Save names no revision", async (name) => {
    await mount(fragmentPane());
    await type(nameField(), name);
    await type(box.querySelector("textarea")!, "a: b\n");
    await press("Save");
    expect(view()).toBeNull();
    expect(Object.hasOwn(sent().body!, "baseRevision")).toBe(false);
  });

  test("a failed read of the published head blocks the Save until it is read again", async () => {
    failing.add("/fragment-revisions/frv_new");
    await mount(fragmentPane());
    await type(nameField(), "ntp");
    await press("Save");
    expect(submit).not.toHaveBeenCalled();
    expect(note()).toBe(notReadFailed("fragment"));
    failing.clear();
    await press(READ_PUBLISHED_AGAIN);
    await press("Save");
    expect(sent().body).toMatchObject({ baseRevision: "frv_new" });
  });

  test("the published text of the name typed is shown beside the editor, which it never writes into", async () => {
    await mount(fragmentPane());
    await type(nameField(), "ntp");
    expect(editorText()).toBe("");
    expect(view()!.textContent).toContain("The fragment ntp is already published.");
    expect(view()!.querySelector("textarea")!.value).toBe("ntp: published\n");
    expect(unsaved.size).toBe(0);
    await type(nameField(), "ntp-servers");
    expect(editorText()).toBe("");
    expect(view()!.querySelector("textarea")!.value).toBe("ntp: servers\n");
    expect(seen()).not.toMatch(IDENTIFIER);
  });

  test("a name that starts with a published one: the Save names only the revision shown for the name typed", async () => {
    await mount(fragmentPane());
    await type(nameField(), "ntp");
    await type(box.querySelector("textarea")!, "ntp: mine\n");
    await type(nameField(), "ntp-servers");
    expect(editorText()).toBe("ntp: mine\n");
    await press("Save");
    expect(sent().body).toMatchObject({ baseRevision: "frv_servers", document: "ntp: mine\n" });
    expect(sent().path).toBe(`/drafts/${DRF}/fragments/ntp-servers`);
  });

  test("while the published text of the name typed is being read, nothing is sent, and then it names that one", async () => {
    held.set("/fragment-revisions/frv_servers", []);
    await mount(fragmentPane());
    await type(nameField(), "ntp");
    await type(nameField(), "ntp-servers");
    await press("Save");
    expect(submit).not.toHaveBeenCalled();
    expect(note()).toBe(notReading("fragment"));
    await release("/fragment-revisions/frv_servers");
    await press("Save");
    expect(sent().body).toMatchObject({ baseRevision: "frv_servers" });
  });

  test("typed text is never replaced: the published text is shown beside it, and the Save names what was shown", async () => {
    await mount(fragmentPane());
    await type(box.querySelector("textarea")!, "ntp: typed\n");
    await type(nameField(), "ntp");
    expect(editorText()).toBe("ntp: typed\n");
    expect(view()!.querySelector("textarea")!.value).toBe("ntp: published\n");
    expect(seen()).not.toMatch(IDENTIFIER);
    await press("Save");
    expect(sent().body).toMatchObject({ baseRevision: "frv_new", document: "ntp: typed\n" });
  });

  test("a shared entry whose head has not moved names it with no second view", async () => {
    const entry = { kind: "fragment", name: "ntp", scope: "library", head: "frg_ntp", base: 4, adoptionBase: null, revision: "frv_mine" };
    await mount(fragmentPane(entry));
    await settled();
    expect(view()).toBeNull();
    await press("Save");
    expect(sent().body).toMatchObject({ scope: "library", baseRevision: "frv_lib", document: "ntp: mine\n" });
  });

  // A shared Save also names the adoption of this cluster the pane read (persistence and API §3.1.1, adoptedRevision), and says
  // in words what that is; a Remove writes no adoption and names none.
  describe("a shared entry also names the adoption of this cluster", () => {
    const entry = { kind: "fragment", name: "ntp", scope: "library", head: "frg_ntp", base: 4, adoptionBase: 3, revision: "frv_mine" };
    const followed = () => box.querySelector('[data-testid="followed-now"]')?.textContent;

    test("the Save names the revision this cluster follows, and the pane says so without an identifier", async () => {
      await mount(fragmentPane(entry));
      await settled();
      expect(followed()).toContain("This cluster follows the published shared fragment ntp.");
      expect(seen()).not.toMatch(IDENTIFIER);
      await press("Save");
      expect(sent().body).toMatchObject({ scope: "library", baseRevision: "frv_lib", adoptedRevision: "frv_lib" });
    });

    test("a cluster on another revision names that one, and a cluster that follows none names none", async () => {
      answers["/fragments/frg_ntp/adoptions"] = { items: [use("cl_a", "frv_older", null)] };
      await mount(fragmentPane(entry));
      await settled();
      expect(followed()).toContain("follows another revision of the shared fragment ntp");
      await press("Save");
      expect(sent().body).toMatchObject({ adoptedRevision: "frv_older" });
      await act(async () => root.unmount());
      root = createRoot(box);
      submit.mockClear();
      // A row with a via is no adoption, and another cluster's row is none of this cluster's.
      answers["/fragments/frg_ntp/adoptions"] = { items: [use("cl_a", "frv_pinned", "prf_edge"), use("cl_other", "frv_old", null)] };
      await mount(fragmentPane(entry));
      await settled();
      expect(followed()).toContain("This cluster does not follow the shared fragment ntp.");
      await press("Save");
      expect(Object.hasOwn(sent().body!, "adoptedRevision")).toBe(false);
    });

    test("nothing is sent while the adoption is unread, and then the Save names it", async () => {
      held.set("/fragments/frg_ntp/adoptions", []);
      await mount(fragmentPane(entry));
      await press("Save");
      expect(submit).not.toHaveBeenCalled();
      expect(note()).toBe(notReading("fragment"));
      await release("/fragments/frg_ntp/adoptions");
      await press("Save");
      expect(sent().body).toMatchObject({ adoptedRevision: "frv_lib" });
    });

    test("a failed read of the adoption blocks the Save and the Remove until it is read again, and a Remove names no adoption", async () => {
      failing.add("/fragments/frg_ntp/adoptions");
      await mount(fragmentPane(entry));
      await settled();
      await press("Save");
      await press("Remove");
      expect(submit).not.toHaveBeenCalled();
      expect(note()).toBe(notReadFailed("fragment"));
      failing.clear();
      await press(READ_PUBLISHED_AGAIN);
      await press("Remove");
      expect(sent().path).toBe(`/drafts/${DRF}/fragments/ntp?scope=library&baseRevision=frv_lib`);
    });

    test("a refused stale Save reads the head and the adoption again, and the next Save names what that read shows", async () => {
      // The first write is refused as the server refuses a Save over an adoption that moved; the second is let through.
      submit.mockRestore();
      const bodies: Record<string, unknown>[] = [];
      vi.spyOn(writes as unknown as { run: (w: { spec: { body: Record<string, unknown> } }) => Promise<unknown> }, "run").mockImplementation(async (w) => {
        bodies.push(w.spec.body);
        return bodies.length === 1
          ? { kind: "refused", status: 409, replayed: false, problem: { type: "urn:bronzeward:problem:conflict", title: "t", status: 409, rule: "stale-base", scope: "adoption", name: "ntp", head: "frg_ntp", draft: DRF } }
          : { kind: "unknown" };
      });
      await mount(fragmentPane(entry));
      await settled();
      // Another publication moves this cluster's adoption after the pane read it.
      answers["/fragments/frg_ntp/adoptions"] = { items: [use("cl_a", "frv_mid", null)] };
      await press("Save");
      await settled();
      expect(bodies[0]).toMatchObject({ adoptedRevision: "frv_lib" });
      expect(box.textContent).toContain("This cluster's adoption of the shared name changed since this page read it.");
      expect(followed()).toContain("follows another revision of the shared fragment ntp");
      await press("Save");
      expect(bodies[1]).toMatchObject({ adoptedRevision: "frv_mid" });
    });

    // The entry leaves the draft and comes back: the adoption held from before is as it was then, so it must not make the
    // Save ready while the read is still out.
    test("an entry that left the draft and came back sends nothing until its adoption is read again", async () => {
      const pane = (e?: typeof entry) => h(FragmentPane, { draft: draftOf(e === undefined ? [] : [e]), entry: e as never, seeChange: () => {}, claim: () => {}, initial: { name: "ntp", shared: true } });
      await mount(pane(entry));
      await settled();
      await mount(pane());
      answers["/fragments/frg_ntp/adoptions"] = { items: [use("cl_a", "frv_mid", null)] };
      held.set("/fragments/frg_ntp/adoptions", []);
      await mount(pane(entry));
      await settled();
      await press("Save");
      expect(submit).not.toHaveBeenCalled();
      expect(note()).toBe(notReading("fragment"));
      await release("/fragments/frg_ntp/adoptions");
      await press("Save");
      expect(sent().body).toMatchObject({ scope: "library", adoptedRevision: "frv_mid" });
    });

    test("an entry that left the draft and came back sends nothing until the published list is read again", async () => {
      const pane = (e?: typeof entry) => h(FragmentPane, { draft: draftOf(e === undefined ? [] : [e]), entry: e as never, seeChange: () => {}, claim: () => {}, initial: { name: "ntp", shared: true } });
      await mount(pane(entry));
      await settled();
      await mount(pane());
      held.set("/fragments", []);
      await mount(pane(entry));
      await settled();
      await press("Save");
      expect(submit).not.toHaveBeenCalled();
      expect(note()).toBe(notReading("fragment"));
      await release("/fragments");
      await press("Save");
      expect(sent().body).toMatchObject({ scope: "library" });
    });
  });

  test.each(["Save", "Remove"])("a shared entry whose head moved shows the published text, and the next %s names it", async (label) => {
    const entry = { kind: "fragment", name: "ntp", scope: "library", head: "frg_ntp", base: 3, adoptionBase: null, revision: "frv_mine" };
    await mount(fragmentPane(entry));
    await settled();
    expect(view()!.textContent).toContain("The fragment ntp changed after the text you wrote from.");
    expect(view()!.querySelector("textarea")!.value).toBe("ntp: library\n");
    expect(editorText()).toBe("ntp: mine\n");
    expect(seen()).not.toMatch(IDENTIFIER);
    await press(label);
    if (label === "Save") expect(sent().body).toMatchObject({ baseRevision: "frv_lib", document: "ntp: mine\n" });
    else expect(sent().path).toBe(`/drafts/${DRF}/fragments/ntp?scope=library&baseRevision=frv_lib`);
  });

  test("an existing cluster entry keeps its base: its Save and Remove name nothing and read no head", async () => {
    read.mockClear();
    await mount(fragmentPane({ kind: "fragment", name: "ntp", head: "frg_ntp", base: 1, revision: "frv_mine" }));
    await settled();
    await press("Save");
    expect(Object.hasOwn(sent().body!, "baseRevision")).toBe(false);
    expect(read.mock.calls.map((c) => c[0])).not.toContain("/fragments");
  });

  test("a refused stale Save shows what is published now beside the text, and the next Save names it", async () => {
    submit.mockRestore();
    const bodies: Record<string, unknown>[] = [];
    vi.spyOn(writes as unknown as { run: (w: { spec: { body: Record<string, unknown> } }) => Promise<unknown> }, "run").mockImplementation(async (w) => {
      bodies.push(w.spec.body);
      return bodies.length === 1
        ? { kind: "refused", status: 409, replayed: false, problem: { type: "urn:bronzeward:problem:conflict", title: "t", status: 409, rule: "stale-base", name: "ntp", head: "frg_ntp", draft: DRF } }
        : { kind: "unknown" };
    });
    await mount(fragmentPane());
    await type(nameField(), "ntp");
    // Another author publishes between the pane's reading and the press.
    answers["/fragments"] = { items: [head("ntp", "cl_a", "frv_newer", 3)] };
    answers["/fragment-revisions/frv_newer"] = fragmentRevision("frv_newer", "ntp: newer\n");
    await press("Save");
    await settled();
    expect(box.textContent).toContain("Someone changed this since the text you wrote from.");
    // The editor is as the person left it: the newer text is beside it.
    expect(editorText()).toBe("");
    expect(view()!.querySelector("textarea")!.value).toBe("ntp: newer\n");
    expect(box.querySelector('[data-testid="published-now"]')!.textContent).not.toMatch(IDENTIFIER);
    await press("Save");
    expect(bodies.map((b) => b["baseRevision"])).toEqual(["frv_new", "frv_newer"]);
  });

  test("a new profile entry shows the published pins by name and names their revision", async () => {
    await mount(h(ProfilePane, { draft: draftOf(), entry: undefined, seeChange: () => {} }));
    await type(nameField(), "workers");
    expect(view()!.textContent).toContain("The profile workers is already published.");
    expect(view()!.querySelector('ol[aria-label="Published pins"]')!.textContent).toContain("ntp");
    expect(box.querySelector('ol[aria-label="Pinned fragment revisions"]')).toBeNull();
    expect(unsaved.size).toBe(0);
    expect(view()!.textContent).not.toMatch(IDENTIFIER);
    // A profile needs a pin: the person adds one, and the Save names the revision shown for the name typed.
    // The choice and the pin say the revision by its number, which the fragment's head carries; no identifier is shown.
    expect(box.querySelector("select")!.textContent).toContain("ntp (base, revision 3)");
    await type(box.querySelector("select")!, "frv_new");
    await press("Add to profile");
    expect(box.querySelector('ol[aria-label="Pinned fragment revisions"]')!.textContent).toContain("ntp revision 3");
    expect(box.querySelector('ol[aria-label="Pinned fragment revisions"]')!.textContent).not.toMatch(IDENTIFIER);
    await press("Save");
    expect(sent().body).toEqual({ baseRevision: "prv_new", fragments: ["frv_new"] });
  });

  describe("a published pin whose name is not read", () => {
    const profileWithUnknownPin = async () => {
      answers["/profile-revisions/prv_new"] = { id: "prv_new", cluster: "cl_a", name: "workers", fragments: ["frv_old"], author: "idn_a", createdAt: "2026-11-02T00:00:00Z" };
      answers["/fragment-revisions/frv_old"] = fragmentRevision("frv_old", "ntp: old\n");
      await mount(h(ProfilePane, { draft: draftOf(), entry: undefined, seeChange: () => {} }));
      await type(nameField(), "workers");
      await type(box.querySelector("select")!, "frv_new");
      await press("Add to profile");
    };

    test("Save and Remove wait for the name, then name the published revision", async () => {
      held.set("/fragment-revisions/frv_old", []);
      await profileWithUnknownPin();
      await press("Save");
      expect(submit).not.toHaveBeenCalled();
      expect(note()).toBe(PINS_BEING_READ);
      await release("/fragment-revisions/frv_old");
      await press("Save");
      expect(sent().body).toEqual({ baseRevision: "prv_new", fragments: ["frv_new"] });
    });

    test("a name that cannot be read blocks the Save until it is read again", async () => {
      failing.add("/fragment-revisions/frv_old");
      await profileWithUnknownPin();
      await press("Save");
      expect(submit).not.toHaveBeenCalled();
      expect(note()).toBe(PINS_NOT_READ);
      failing.clear();
      await press(READ_PIN_NAMES_AGAIN);
      await press("Save");
      expect(sent().body).toMatchObject({ baseRevision: "prv_new" });
    });

    // The control asks for the names that failed: a name whose read is still in flight is left to answer, not asked twice.
    test("reading the failed names again leaves a name still being read alone", async () => {
      answers["/profile-revisions/prv_new"] = { id: "prv_new", cluster: "cl_a", name: "workers", fragments: ["frv_old", "frv_older"], author: "idn_a", createdAt: "2026-11-02T00:00:00Z" };
      answers["/fragment-revisions/frv_old"] = fragmentRevision("frv_old", "ntp: old\n");
      answers["/fragment-revisions/frv_older"] = fragmentRevision("frv_older", "ntp: older\n");
      failing.add("/fragment-revisions/frv_old");
      held.set("/fragment-revisions/frv_older", []);
      await mount(h(ProfilePane, { draft: draftOf(), entry: undefined, seeChange: () => {} }));
      await type(nameField(), "workers");
      await type(box.querySelector("select")!, "frv_new");
      await press("Add to profile");
      const asks = (path: string) => read.mock.calls.filter((c) => c[0] === path).length;
      expect(asks("/fragment-revisions/frv_older")).toBe(1);
      failing.clear();
      const failedBefore = asks("/fragment-revisions/frv_old");
      await press(READ_PIN_NAMES_AGAIN);
      expect(asks("/fragment-revisions/frv_old")).toBe(failedBefore + 1);
      expect(asks("/fragment-revisions/frv_older")).toBe(1);
      await release("/fragment-revisions/frv_older");
      await press("Save");
      expect(sent().body).toMatchObject({ baseRevision: "prv_new" });
    });
  });

  test("a new assignment entry shows the published selection beside an empty one and names its revision", async () => {
    await mount(h(AssignmentPane, { draft: draftOf(), entry: undefined, seeChange: () => {} }));
    await settled();
    await type(box.querySelector("select")!, MCH);
    expect(view()!.textContent).toContain("is already published.");
    expect(view()!.textContent).not.toMatch(IDENTIFIER);
    expect(unsaved.size).toBe(0);
    await press("Save");
    expect(sent().body).toMatchObject({ baseRevision: "asr_new" });
  });

  test("the published declarations show beside the text, so a change to one is seen before the Save names it", async () => {
    answers["/fragment-revisions/frv_new"] = { ...fragmentRevision("frv_new", "ntp: same\n"), declarations: { references: { token: { kind: "string", version: 2, encoding: "base64" } }, embedded: [{ path: "data", format: "json" }] } };
    await mount(fragmentPane());
    await type(box.querySelector("textarea")!, "ntp: same\n");
    await type(nameField(), "ntp");
    const list = view()!.querySelector('ul[aria-label="Published references"]')!;
    expect(list.textContent).toBe("token: string, version 2, base64");
    expect(view()!.querySelector('ul[aria-label="Published embedded documents"]')!.textContent).toBe("data (json)");
    expect(seen()).not.toMatch(IDENTIFIER);
  });

  test("a Save that is done keeps its text on screen while the draft is read again", async () => {
    submit.mockRestore();
    vi.spyOn(writes as unknown as { run: () => Promise<unknown> }, "run").mockImplementation(async () => ({ kind: "done", status: 200, replayed: false, data: { entry: { revision: "frv_mine" } } }));
    await mount(fragmentPane());
    await type(nameField(), "ntp");
    await type(box.querySelector("textarea")!, "ntp: typed\n");
    await press("Save");
    await settled();
    expect(editorText()).toBe("ntp: typed\n");
  });

  const stale = { kind: "refused", status: 409, replayed: false, problem: { type: "urn:bronzeward:problem:conflict", title: "t", status: 409, rule: "stale-base", name: "ntp", head: "frg_ntp", draft: DRF } };

  test("a stale answer that comes after the name changed only makes the pane read the name typed now again: nothing outlives the name it came from", async () => {
    submit.mockRestore();
    let end!: (o: unknown) => void;
    const bodies: Record<string, unknown>[] = [];
    const run = vi.spyOn(writes as unknown as { run: (w: { spec: { body: Record<string, unknown> } }) => Promise<unknown> }, "run").mockImplementation((w) => {
      bodies.push(w.spec.body);
      return bodies.length === 1 ? new Promise((r) => void (end = r)) : Promise.resolve({ kind: "unknown" });
    });
    await mount(fragmentPane());
    await type(nameField(), "ntp");
    await press("Save");
    // The person goes on to another name and presses Save: the write still out is the only one.
    await type(nameField(), "motd");
    await press("Save");
    expect(run).toHaveBeenCalledTimes(1);
    await act(async () => end(stale));
    await settled();
    expect(editorText()).toBe("");
    expect(view()).toBeNull();
    await press("Save");
    expect(run).toHaveBeenCalledTimes(2);
    expect(Object.hasOwn(bodies[1]!, "baseRevision")).toBe(false);
  });

  test("coming back to a name whose Save was refused shows what is published now, and the Save names it", async () => {
    submit.mockRestore();
    const bodies: Record<string, unknown>[] = [];
    vi.spyOn(writes as unknown as { run: (w: { spec: { body: Record<string, unknown> } }) => Promise<unknown> }, "run").mockImplementation(async (w) => {
      bodies.push(w.spec.body);
      return bodies.length === 1 ? stale : { kind: "unknown" };
    });
    await mount(fragmentPane());
    await type(nameField(), "ntp");
    answers["/fragments"] = { items: [head("ntp", "cl_a", "frv_newer", 3)] };
    answers["/fragment-revisions/frv_newer"] = fragmentRevision("frv_newer", "ntp: newer\n");
    await press("Save");
    await type(nameField(), "motd");
    expect(view()).toBeNull();
    await type(nameField(), "ntp");
    expect(view()!.querySelector("textarea")!.value).toBe("ntp: newer\n");
    await press("Save");
    expect(bodies.map((b) => b["baseRevision"])).toEqual(["frv_new", "frv_newer"]);
  });
});

describe("a publication refusal that names both an adoption and a source", () => {
  const both = { conflicts: [{ scope: "adoption", head: "frg_a", expected: 1, actual: 2 }, { head: "frg_b", expected: 1, actual: 2 }] };
  test("gives the step for each, so that one never hides the other", () => {
    const w = staleWords(both)!;
    expect(w.what).toContain("The shared name moved after this draft was read");
    expect(w.what).toContain("Another publication changed a fragment, profile or assignment this publication needs.");
    // One plan: a changed source needs a new draft, and the adoption is made in the draft that is published.
    expect(w.next).toContain("adopt the shared name again in the draft you publish");
    expect(w.next).toContain("make that change again in a new draft");
    expect(w.next).not.toContain("in this draft and publish that");
  });
  test("a refusal of one kind keeps its own words", () => {
    expect(staleWords({ conflicts: [both.conflicts[0]] })!.what).not.toContain("Another publication");
    expect(staleWords({ conflicts: [both.conflicts[1]] })!.what).not.toContain("shared name moved");
    expect(staleWords({ conflicts: [] })).toBeUndefined();
  });
});
