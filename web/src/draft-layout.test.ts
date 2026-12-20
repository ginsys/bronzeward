// @vitest-environment happy-dom
// The draft's pages as the console layout design draws them (docs/design/console-layout.md §3.1, ginsys/bronzeward#1255,
// ginsys/bronzeward#1542): the draft page is a short list, Entries as one panel with a table, each entry's editor and each step
// (Change: what the draft changes and Shared names; Publish: Adopt these machines, Publish this draft and, last, Discard this
// draft) a page of its own. Each case reads the markup a person's Tab order and the browser cases meet; the words are the
// console's own and are asserted only where the layout moves them.

import { act, createElement as h, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { type DraftPage, editLink } from "./draft-paths.ts";
import { DraftItem, settledFragment } from "./drafts.tsx";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { type Role, ShellContext } from "./shell.tsx";
import { DISCARD_SENTENCE, DRAFT_NOTE, DRAFT_NOTE_OPEN } from "./words.ts";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const MCH = "mch_b";
const draft = (state: string, entries: unknown[]) => ({ id: DRF, title: "onboard office", state, revision: 3, cluster: "cl_a", entries });
const imported = { kind: "import-base", machine: MCH, revision: "ibr_a" };
const fragment = { kind: "fragment", name: "ntp", layer: "role", revision: "frv_a", head: null, base: null };
const changed = { kind: "fragment", name: "dns", layer: "role", revision: "frv_b", head: "frv_b", base: 2 };
const removed = { kind: "profile", name: "edge", layer: "role", revision: null, head: "prv_a", base: 1 };
const adoption = { kind: "adoption", of: "fragment", name: "chrony", head: "frv_x", base: null, revision: "frv_x" };

const CHANGE: DraftPage = { is: "change" };
const PUBLISH: DraftPage = { is: "publish" };

let root: Root;
let box: HTMLElement;
let served: Record<string, unknown>;
// Every path the page read, to say what it did not read.
let readPaths: string[] = [];
// While set, the read of what the draft reaches waits for it.
let gate: Promise<void> | undefined;
// While set, the read of the draft itself waits for it, or (`draftFails`) is refused.
let draftGate: Promise<void> | undefined;
let draftFails = false;
// The shell's refresh generation: a refresh reads every page's data again.
let againN = 0;
// The address the shell shows: a move to another address and back is two more reads of the page.
let viewN = "v";
const go = vi.fn();
const reads = (): Reads => ({
  client: {
    read: async (path: string) => {
      readPaths.push(path);
      if (path.endsWith("/impact") && gate !== undefined) await gate;
      if (path === `/drafts/${DRF}` && draftGate !== undefined) await draftGate;
      if (path === `/drafts/${DRF}` && draftFails) return { kind: "refused", status: 500, problem: null };
      const bare = path.split("?")[0]!;
      if (path in served) return { kind: "ok", data: served[path] };
      if (bare in served) return { kind: "ok", data: served[bare] };
      if (["/fragments", "/profiles", "/assignments", "/machines", "/clusters"].includes(bare) || bare.endsWith("/adoptions") || bare.endsWith("/reach")) return { kind: "ok", data: { items: [], next: undefined } };
      return { kind: "refused", status: 404, problem: null };
    },
  },
  settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => {
    if (live()) set(res);
    return false;
  },
  undropped: () => () => true,
  view: viewN, again: againN, regained: 0, go, failure: () => "FAILED",
}) as unknown as Reads;
const mount = (page: ReactNode, roles: Role[] = ["viewer", "author", "publisher", "warden"]) =>
  act(async () => void root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles, offline: false } }, h(ReadsProvider, { value: reads() }, page)))));
const shown = async (state: string, entries: unknown[], at?: DraftPage, roles?: Role[]) => {
  served[`/drafts/${DRF}`] = draft(state, entries);
  await mount(h(DraftItem, { id: DRF, ...(at !== undefined && { page: at }) }), roles);
  await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
};
const panels = () => [...box.querySelectorAll("section.panel")];
const labels = () => panels().map((p) => p.getAttribute("aria-label"));
const panel = (label: string) => box.querySelector(`section.panel[aria-label="${label}"]`)!;
const text = (e: Element | null | undefined) => e?.textContent ?? "";
const before = (a: Element, b: Element) => expect(a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING, `${text(a).slice(0, 30)} before ${text(b).slice(0, 30)}`).toBeTruthy();

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  served = {};
  readPaths = [];
  gate = undefined;
  draftGate = undefined;
  draftFails = false;
  againN = 0;
  viewN = "v";
  go.mockClear();
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

describe("the draft's pages, panel by panel", () => {
  test("the draft page is a short list: Entries alone, with no editor and no step panel below it", async () => {
    await shown("open", [fragment, imported]);
    expect(labels()).toEqual(["Entries"]);
    expect(box.querySelector("textarea, section.editor")).toBeNull();
  });
  test("the Change step holds What this draft changes, then Shared names", async () => {
    await shown("open", [fragment, imported], CHANGE);
    expect(labels()).toEqual(["What this draft changes", "Shared names"]);
  });
  test("the Publish step holds Adopt these machines, Publish this draft and, last, Discard this draft", async () => {
    await shown("open", [fragment, imported], PUBLISH);
    expect(labels()).toEqual(["Adopt these machines", "Publish this draft", "Discard this draft"]);
  });
  test("a published draft shows What it did and What it held on its page, and no Entries, Shared names, Adopt, Publish or Discard", async () => {
    await shown("published", [imported]);
    expect(labels()).toEqual(["What it did", "What it held"]);
  });
  test("a published draft's Publish step has nothing to press while its release is not read: it says the release was not read, with no panel and no claim that nothing is left", async () => {
    await shown("published", [imported], PUBLISH);
    expect(labels()).toEqual([]);
    expect(text(box)).toContain("The release was not read.");
    expect(text(box)).not.toContain("Nothing is left to do here.");
  });
  test("a discarded draft shows what it held and nothing to press", async () => {
    await shown("discarded", [fragment]);
    expect(labels()).toEqual(["What it held"]);
    expect(text(box.querySelector('[data-testid="discarded-line"]'))).toBe("Discarded. Nothing from it was published.");
    await shown("discarded", [fragment], PUBLISH);
    expect(labels()).toEqual([]);
  });
  test("every panel title is an h3 in the panel's band, and the page's own title is the one h2", async () => {
    await shown("open", [fragment]);
    expect(box.querySelectorAll("h2")).toHaveLength(1);
    for (const p of panels()) expect(p.querySelector(":scope > .panel-head > h3"), p.getAttribute("aria-label")!).not.toBeNull();
    await shown("open", [fragment], PUBLISH);
    for (const p of panels()) expect(p.querySelector(":scope > .panel-head > h3"), p.getAttribute("aria-label")!).not.toBeNull();
  });
  test("a step's page links back to the draft page first; the draft page does not", async () => {
    await shown("open", [fragment]);
    expect([...box.querySelectorAll("a")].map((a) => text(a))).not.toContain("Back to the draft");
    for (const page of [CHANGE, PUBLISH]) {
      await shown("open", [fragment], page);
      const back = [...box.querySelectorAll("a")].find((a) => text(a) === "Back to the draft")!;
      expect(back.getAttribute("href")).toBe(`/drafts/${DRF}`);
      before(box.querySelector(".page-head")!, back);
    }
  });
});

describe("the page header and its one filled button", () => {
  const filled = () => [...box.querySelectorAll("button, a.button")].filter((c) => !c.classList.contains("outline"));
  test("an open draft's page has its next step as the only filled control, a link to the Publish step", async () => {
    await shown("open", [fragment]);
    expect(filled().map((c) => text(c))).toEqual(["Publish this draft"]);
    expect(filled()[0]!.getAttribute("href")).toBe(`/drafts/${DRF}/publish`);
  });
  test("an open draft holding an import has Adopt these machines as the next step's link", async () => {
    await shown("open", [fragment, imported, adoption]);
    expect(filled().map((c) => text(c))).toEqual(["Adopt these machines"]);
    expect(filled()[0]!.getAttribute("href")).toBe(`/drafts/${DRF}/publish`);
  });
  test("on the Publish step an open draft with nothing to adopt has Publish in its panel as the only filled control", async () => {
    await shown("open", [fragment], PUBLISH);
    expect(filled().map((c) => text(c))).toEqual(["Publish"]);
    expect(filled()[0]!.closest('section[aria-label="Publish this draft"]')).not.toBeNull();
  });
  test("on the Publish step an open draft holding an import has Adopt these machines as the only filled control, and Publish outlined", async () => {
    await shown("open", [fragment, imported, adoption], PUBLISH);
    expect(filled().map((c) => text(c))).toEqual(["Adopt these machines"]);
    const publish = [...panel("Publish this draft").querySelectorAll("button")].find((b) => b.textContent === "Publish")!;
    expect(publish.className).toBe("outline");
  });
  test("the header keeps the state badge and the cluster, and shows no revision and no identifier", async () => {
    await shown("open", [fragment]);
    const head = box.querySelector(".page-head .titles")!;
    expect(text(head.querySelector('[data-testid="draft-state"]'))).toMatch(/^.{1,3}Open, not published/);
    expect(text(head)).not.toMatch(/revision|drf_/);
    expect(head.querySelector("small")).toBeNull();
  });
  test("a draft that is not open has no Publish", async () => {
    await shown("published", [fragment]);
    expect([...box.querySelectorAll("button, a")].some((a) => a.textContent === "Publish")).toBe(false);
  });
  test("the steps of an open draft's strip that have a page are links to it; Approve and Applied stay words", async () => {
    await shown("open", [fragment]);
    const strip = box.querySelector('[data-testid="draft-steps"]')!;
    expect([...strip.querySelectorAll("a")].map((a) => [text(a), a.getAttribute("href")])).toEqual([["Change", `/drafts/${DRF}/change`], ["Publish", `/drafts/${DRF}/publish`]]);
    expect([...strip.querySelectorAll("li")].map((li) => text(li))).toEqual(["1. Change", "2. Publish", "3. Approve", "4. Applied"]);
  });
});

describe("the note: one line and the whole note behind What is this page?", () => {
  test("an open draft's line is two literal sentences of its own note, and the full note is the three parts as before", async () => {
    await shown("open", [fragment]);
    const line = text(box.querySelector('[data-testid="page-note-line"]'));
    expect(line).toBe("A draft collects changes to one cluster; its entries are below. Publishing builds a release and sends nothing to any machine.");
    expect(DRAFT_NOTE).toContain(line.split(". ")[0]!);
    expect(DRAFT_NOTE_OPEN).toContain("Publishing builds a release and sends nothing to any machine.");
    expect(box.querySelector("details.about summary")!.textContent).toBe("What is this page?");
  });
  test("a draft that is not open shows its one sentence alone, and does not invite an edit it offers no editor for", async () => {
    await shown("discarded", []);
    expect(text(box.querySelector('[data-testid="page-note"]'))).toBe("A draft collects changes to one cluster; its entries are below.");
    expect(box.querySelector("details.about")).toBeNull();
    expect(box.textContent).not.toContain("to edit it on its own page");
  });
  test("an open draft's whole note invites the edit", async () => {
    await shown("open", [fragment]);
    expect(text(box.querySelector("details.about"))).toContain("Open a fragment, profile or assignment entry to edit it on its own page.");
  });
});

describe("Entries: one panel, one table, one action per row", () => {
  test("the columns, then a row for each entry that reads name, kind, where, which machines and what changes", async () => {
    await shown("open", [fragment, changed, removed, adoption]);
    const region = panel("Entries").querySelector('[aria-label="Entries table"]')!;
    const cols = [...region.querySelectorAll("thead th")].map((c) => text(c));
    expect(cols).toEqual(["Name", "Kind", "Where", "Machines", "What changes", "Action"]);
    const rows = [...region.querySelectorAll("tbody tr")].map((r) => [...r.children].map((c) => text(c)));
    // The reach was not served: every machine cell says so, an adoption's says it shows none (ginsys/bronzeward#1542).
    expect(rows[0]).toEqual(["ntp", "fragment", "this cluster", "not read", "new", "Open"]);
    expect(rows[1]).toEqual(["dns", "fragment", "this cluster", "not read", "changed", "Open"]);
    expect(rows[2]).toEqual(["edge", "profile", "this cluster", "not read", "removed", "Open"]);
    expect(rows[3]).toEqual(["chrony", "fragment", "shared library", "not shown for an adoption", "this cluster adopts it (base adoption none)", "No editor"]);
  });
  describe("the Machines column (ginsys/bronzeward#1542)", () => {
    const named = (id: string, name: string) => ({ id, cluster: "cl_a", name, talosEndpoint: "10.0.0.1:50000", hardware: { smbiosUuid: null, talosNodeId: null, serial: null } });
    const reach = (items: unknown[]) => (served[`/drafts/${DRF}/impact`] = { items });
    const m = (machine: string, change = "gains") => ({ machine, change, reason: "assignment" });
    const cells = () => [...panel("Entries").querySelectorAll("tbody tr")].map((r) => text(r.children[3]));
    beforeEach(() => {
      served["/machines/mch_1"] = named("mch_1", "worker-1");
      served["/machines/mch_2"] = named("mch_2", "worker-2");
      served[`/machines/${MCH}`] = named(MCH, "cp-1");
    });
    test("an entry names the machines of this cluster it reaches, by name, and one that reaches none says so", async () => {
      reach([
        { kind: "fragment", name: "ntp", scope: "cluster", machines: [m("mch_1"), m("mch_2", "keeps")], otherClusters: [] },
        { kind: "profile", name: "edge", scope: "cluster", machines: [], otherClusters: [] },
      ]);
      await shown("open", [fragment, removed]);
      expect(cells()).toEqual(["2 machines: worker-1, worker-2", "no machine of this cluster"]);
    });
    test("an entry is matched by kind, name and scope: a shared name does not take the cluster's entry of the same name", async () => {
      reach([
        { kind: "fragment", name: "ntp", scope: "library", machines: [m("mch_2")], otherClusters: [] },
        { kind: "profile", name: "ntp", scope: "cluster", machines: [m("mch_2")], otherClusters: [] },
        { kind: "fragment", name: "ntp", scope: "cluster", machines: [m("mch_1")], otherClusters: [] },
      ]);
      await shown("open", [fragment, { ...fragment, scope: "library" }]);
      expect(cells()).toEqual(["1 machine: worker-1", "1 machine: worker-2"]);
    });
    test("an assignment's row names its own machine, an import's row its machine, and an adoption's row says none is shown", async () => {
      reach([]);
      await shown("open", [{ kind: "assignment", machine: "mch_1", name: null, revision: "asr_a", head: null, base: null }, imported, adoption]);
      expect(cells()).toEqual(["worker-1", "cp-1", "not shown for an adoption"]);
    });
    test("past ten machines it names ten and says how many more", async () => {
      const many = Array.from({ length: 11 }, (_, i) => m(`mch_${i + 10}`));
      reach([{ kind: "fragment", name: "ntp", scope: "cluster", machines: many, otherClusters: [] }]);
      await shown("open", [fragment]);
      expect(cells()[0]).toMatch(/^11 machines: .* and 1 more$/);
    });
    test("a read that failed says not read, never an empty cell and never none", async () => {
      await shown("open", [fragment, { kind: "assignment", machine: "mch_1", name: null, revision: "asr_a", head: null, base: null }]);
      expect(cells()).toEqual(["not read", "worker-1"]);
    });
    test("an entry the read does not list says not read, not none", async () => {
      reach([{ kind: "fragment", name: "other", scope: "cluster", machines: [m("mch_1")], otherClusters: [] }]);
      await shown("open", [fragment]);
      expect(cells()).toEqual(["not read"]);
    });
    test("a closed draft keeps four columns and makes no read of what it reaches", async () => {
      await shown("published", [fragment]);
      expect([...panel("What it held").querySelectorAll("thead th")].map((c) => text(c))).toEqual(["Name", "Kind", "Where", "What changes", "Action"]);
      expect(readPaths.some((p) => p.endsWith("/impact"))).toBe(false);
    });
    test("while the draft is read again, the reach of the read before is not shown beside the new entries: it says not read until the new one answers", async () => {
      reach([{ kind: "fragment", name: "ntp", scope: "cluster", machines: [m("mch_1")], otherClusters: [] }]);
      await shown("open", [fragment]);
      expect(cells()).toEqual(["1 machine: worker-1"]);
      let release: () => void = () => undefined;
      gate = new Promise<void>((r) => void (release = r));
      reach([{ kind: "fragment", name: "ntp", scope: "cluster", machines: [m("mch_2")], otherClusters: [] }]);
      await act(async () => settledFragment(DRF, () => undefined)({ kind: "done", status: 200, data: {}, replayed: false } as never, {} as never));
      await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
      expect(cells()).toEqual(["not read"]);
      release();
      await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
      expect(cells()).toEqual(["1 machine: worker-2"]);
    });
    test("a refresh the shell makes, with no write of the page's own, holds back the reach of the read before in the same way", async () => {
      reach([{ kind: "fragment", name: "ntp", scope: "cluster", machines: [m("mch_1")], otherClusters: [] }]);
      await shown("open", [fragment]);
      expect(cells()).toEqual(["1 machine: worker-1"]);
      let release: () => void = () => undefined;
      gate = new Promise<void>((r) => void (release = r));
      reach([{ kind: "fragment", name: "ntp", scope: "cluster", machines: [m("mch_2")], otherClusters: [] }]);
      againN = 1;
      await shown("open", [fragment]);
      expect(cells()).toEqual(["not read"]);
      release();
      await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
      expect(cells()).toEqual(["1 machine: worker-2"]);
    });
    test("a newer impact is not shown beside the entries of an older read: not while the draft's read is pending, and not after it failed", async () => {
      reach([{ kind: "fragment", name: "ntp", scope: "cluster", machines: [m("mch_1")], otherClusters: [] }]);
      await shown("open", [fragment]);
      expect(cells()).toEqual(["1 machine: worker-1"]);
      // The impact answers first with another machine; the draft's own read is still pending.
      let release: () => void = () => undefined;
      draftGate = new Promise<void>((r) => void (release = r));
      reach([{ kind: "fragment", name: "ntp", scope: "cluster", machines: [m("mch_2")], otherClusters: [] }]);
      await act(async () => settledFragment(DRF, () => undefined)({ kind: "done", status: 200, data: {}, replayed: false } as never, {} as never));
      await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
      expect(cells()).toEqual(["not read"]);
      // The draft's read then fails: the entries stay the older read's, and so does the column's silence.
      draftFails = true;
      release();
      await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
      expect(cells()).toEqual(["not read"]);
    });
    test("going to another address and back before the impact of the other answers does not make the first visit's impact current again", async () => {
      viewN = "a";
      reach([{ kind: "fragment", name: "ntp", scope: "cluster", machines: [m("mch_1")], otherClusters: [] }]);
      await shown("open", [fragment]);
      expect(cells()).toEqual(["1 machine: worker-1"]);
      // Away and back, with the impact of both later visits held: the draft's own reads answer.
      let release: () => void = () => undefined;
      gate = new Promise<void>((r) => void (release = r));
      reach([{ kind: "fragment", name: "ntp", scope: "cluster", machines: [m("mch_2")], otherClusters: [] }]);
      viewN = "b";
      await shown("open", [fragment]);
      viewN = "a";
      await shown("open", [fragment]);
      expect(cells()).toEqual(["not read"]);
      release();
      await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
      expect(cells()).toEqual(["1 machine: worker-2"]);
    });
    test("an open draft's page reads what it reaches once", async () => {
      reach([]);
      await shown("open", [fragment]);
      expect(readPaths.filter((p) => p.endsWith("/impact"))).toHaveLength(1);
    });
  });
  test("the first column is the row header, and the action column's header word is hidden from sight but not from a screen reader", async () => {
    await shown("open", [fragment]);
    const row = panel("Entries").querySelector("tbody tr")!;
    expect(row.firstElementChild!.tagName).toBe("TH");
    expect(row.firstElementChild!.getAttribute("scope")).toBe("row");
    const last = panel("Entries").querySelector("thead th:last-child")!;
    expect(last.className).toBe("action");
    expect(last.querySelector(".sr-only")!.textContent).toBe("Action");
  });
  test("a row's Open is a secondary link to the entry's own page, named by its entry", async () => {
    await shown("open", [fragment]);
    const open = panel("Entries").querySelector<HTMLAnchorElement>("tbody a")!;
    expect(open.className).toBe("button outline");
    expect(open.getAttribute("aria-label")).toBe("Open fragment ntp");
    expect(open.getAttribute("href")).toBe(editLink(DRF, { kind: "fragment", name: "ntp", shared: false }));
    expect(open.getAttribute("aria-pressed")).toBeNull();
    expect(open.closest("td")!.className).toBe("action");
    expect(panel("Entries").querySelector("tbody button")).toBeNull();
  });
  test("a shared entry's Open names its scope, and its address carries it", async () => {
    await shown("open", [{ ...fragment, name: "kbd", scope: "library" }]);
    const open = panel("Entries").querySelector<HTMLAnchorElement>("tbody a")!;
    expect(open.getAttribute("aria-label")).toBe("Open fragment kbd (shared library)");
    expect(open.getAttribute("href")).toBe(editLink(DRF, { kind: "fragment", name: "kbd", shared: true }));
  });
  test("an entry whose name is not safe text shows no part of it, in the cell or in the link's name", async () => {
    await shown("open", [{ ...fragment, name: "a‮b" }]);
    const row = panel("Entries").querySelector("tbody tr")!;
    expect(text(row.firstElementChild)).toBe("(name not shown)");
    expect(row.querySelector("a")!.getAttribute("aria-label")).toBe("Open fragment (name not shown)");
  });
  test("Add fragment, Add profile and Add assignment are secondary buttons in the Entries band, above its table, and each goes to a blank editor's page", async () => {
    await shown("open", [fragment]);
    const band = panel("Entries").querySelector(":scope > .panel-head")!;
    const adds = [...band.querySelectorAll<HTMLButtonElement>(".actions button")];
    expect(adds.map((b) => text(b))).toEqual(["Add fragment", "Add profile", "Add assignment"]);
    expect(adds.every((b) => b.className === "outline")).toBe(true);
    before(band, panel("Entries").querySelector("table")!);
    for (const [b, kind] of [[adds[0]!, "fragment"], [adds[1]!, "profile"], [adds[2]!, "assignment"]] as const) {
      await act(async () => void b.click());
      expect(go).toHaveBeenLastCalledWith(editLink(DRF, { kind, name: "", shared: false }));
    }
  });
  test("a draft that is not open has no Add buttons and no actions in its band", async () => {
    await shown("published", [fragment]);
    expect(panel("What it held").querySelector(".panel-head .actions")).toBeNull();
    expect(panel("What it held").querySelector("tbody button")).toBeNull();
  });
  test("a closed draft's entries sit in a closed disclosure, and the row has no Open button", async () => {
    await shown("published", [fragment, changed]);
    const held = panel("What it held");
    expect(text(held.querySelector("details summary"))).toBe("2 entries");
    expect(held.querySelector("details")!.hasAttribute("open")).toBe(false);
    // The disclosure holds the entries read only: no Open button (or link named Open) in any row, open or not.
    expect([...held.querySelectorAll("button, a")].some((e) => e.textContent === "Open")).toBe(false);
    expect(held.querySelector('tbody [aria-label^="Open "]')).toBeNull();
  });
  test("a draft holding an import says who may read it, from the specification, and loads no document", async () => {
    await shown("open", [imported]);
    expect(text(box.querySelector('[data-testid="import-readers"]'))).toBe("Authors read an import taken from a node. An imported file is read only by the author who made it and continued its review. Once a warden hides a copy, only a warden or an admin reads it, and a file only if its author is one too.");
    expect(readPaths.some((p) => p.includes("/document"))).toBe(false);
  });
  test("an import is one row with one Open link to its page: no second button, no protected-document section on the draft page", async () => {
    await shown("open", [imported]);
    const row = panel("Entries").querySelector("tbody tr")!;
    expect([...row.children].map((c) => text(c))[0]).toMatch(/^Imported configuration/);
    const open = row.querySelector("a.button.outline")!;
    expect(text(open)).toBe("Open");
    expect(open.getAttribute("href")).toBe("/import-base-revisions/ibr_a");
    expect(open.getAttribute("aria-label")).toMatch(/^Open imported configuration/);
    expect(row.querySelectorAll("button, a")).toHaveLength(1);
    expect(box.querySelector('section[aria-label="Protected document"]')).toBeNull();
    expect(text(box)).not.toContain("Show imported configuration");
    expect(text(box)).not.toContain("PROTECTED DOCUMENT");
  });
});

describe("the entry's editor is a page of its own", () => {
  const editorPage = (kind: "fragment" | "profile" | "assignment", name = "", shared = false): DraftPage => ({ is: "entry", target: { kind, name, shared } });
  test("a blank fragment editor is the page's one panel, below the way back to the draft, with no Entries panel and no step panel", async () => {
    await shown("open", [fragment, adoption], editorPage("fragment"));
    const editor = box.querySelector('section[aria-label="Fragment (new)"]')!;
    expect(panels()).toEqual([]);
    // The editor is drawn as a panel by its own rule (app.css, `section.editor`), not by `.panel`: that rule puts a margin on every child,
    // which sideways-scrolls the page at 320 px under a field as wide as its parent.
    expect(editor.className).toBe("editor");
    expect(editor.querySelector(":scope > h3")).not.toBeNull();
    const back = [...box.querySelectorAll("a")].find((a) => text(a) === "Back to the draft")!;
    before(back, editor);
  });
  test("an editor on a draft that is not open opens nothing, and says why", async () => {
    await shown("discarded", [fragment], editorPage("fragment", "ntp"));
    expect(box.querySelector("section.editor, textarea")).toBeNull();
    expect(text(box.querySelector('[data-testid="editor-closed"]'))).toBe("This draft is no longer open, so no entry can be opened here.");
  });
});

describe("Shared names: its own panel on the Change step, still read only on request", () => {
  test("closed, the band holds the title and Show shared names, and no list is drawn; pressed, the lists appear in the body", async () => {
    await shown("open", [fragment], CHANGE);
    const shared = panel("Shared names");
    expect(shared.querySelector(".panel-head h3")!.textContent).toBe("Shared names");
    const show = shared.querySelector(".panel-head button")!;
    expect(text(show)).toBe("Show shared names");
    expect(show.className).toBe("outline");
    expect(shared.querySelector("ul")).toBeNull();
    await act(async () => void (show as HTMLButtonElement).click());
    await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
    expect(text(shared)).toContain("Shared fragments");
    expect(shared.querySelector(".panel-head button")).toBeNull();
  });
});

describe("Adopt these machines: its own panel on the Publish step, its button the page's filled one", () => {
  test("the sentence stays whole above the button, and the page's filled button is Adopt these machines", async () => {
    await shown("open", [imported], PUBLISH);
    const adopt = panel("Adopt these machines");
    expect(adopt.querySelector('[data-testid="handover-sentence"]')).not.toBeNull();
    const press = [...adopt.querySelectorAll("button")].find((b) => b.textContent === "Adopt these machines")!;
    expect(press.className).toBe("");
  });
});

describe("the rendered configuration panel is gone: a machine's configuration exists only in a release", () => {
  test("no panel and no not-rendered line on an open draft", async () => {
    await shown("open", [fragment]);
    expect(box.querySelector('[data-testid="not-rendered"]')).toBeNull();
    expect(labels()).not.toContain("Rendered configuration");
  });
});

describe("Discard this draft: the last panel of the Publish step, one sentence above one outlined red button", () => {
  test("it is last, alone in its panel, and the one press behaviour is unchanged", async () => {
    await shown("open", [fragment, imported], PUBLISH);
    const last = panels().at(-1)!;
    expect(last.getAttribute("aria-label")).toBe("Discard this draft");
    expect(text(last.querySelector('[data-testid="discard-sentence"]'))).toBe(DISCARD_SENTENCE);
    const buttons = [...last.querySelectorAll("button")];
    expect(buttons.map((b) => text(b))).toEqual(["Discard draft"]);
    expect(buttons[0]!.className).toBe("outline");
    expect(buttons[0]!.getAttribute("data-variant")).toBe("danger");
    before(last.querySelector('[data-testid="discard-sentence"]')!, buttons[0]!);
  });
  test("it is never next to the primary: Publish comes before Discard, and the sentence above Discard is its own", async () => {
    await shown("open", [fragment], PUBLISH);
    before(panel("Publish this draft"), panel("Discard this draft"));
  });
  test("the draft page has no Discard", async () => {
    await shown("open", [fragment]);
    expect(box.querySelector('section[aria-label="Discard this draft"]')).toBeNull();
    expect([...box.querySelectorAll("button")].some((b) => text(b) === "Discard draft")).toBe(false);
  });
});

describe("the Tab order is the markup order (client contracts §10.4 item 6)", () => {
  // The first control of each name, or the last where `last` names it (the strip's Publish is a link before the panel's button).
  const order = (names: string[], wanted: string[], last: string[] = ["summary"]) => {
    const at = (n: string) => (last.includes(n) ? names.lastIndexOf(n) : names.indexOf(n));
    const found = wanted.map(at);
    expect(found.every((i) => i > -1), `${wanted} in ${names}`).toBe(true);
    expect(found).toEqual([...found].sort((a, b) => a - b));
  };
  const tabbable = () => [...box.querySelectorAll<HTMLElement>("a[href], button:not(:disabled), summary")].map((e) => (e.tagName === "SUMMARY" ? "summary" : text(e)));
  test("the draft page: the steps, the next step, the Add buttons, the first Open, and the note's disclosure last", async () => {
    await shown("open", [fragment, imported]);
    order(tabbable(), ["Change", "Publish", "Adopt these machines", "Add fragment", "Add profile", "Add assignment", "Open", "summary"]);
    await shown("open", [fragment]);
    order(tabbable(), ["Change", "Publish", "Publish this draft", "Add fragment", "Add profile", "Add assignment", "Open", "summary"]);
  });
  test("the Change step: the way back, then Show shared names", async () => {
    await shown("open", [fragment, imported], CHANGE);
    order(tabbable(), ["Back to the draft", "Show shared names"]);
  });
  test("the Publish step: the way back, then Adopt these machines, Publish and Discard draft", async () => {
    await shown("open", [fragment, imported], PUBLISH);
    order(tabbable(), ["Back to the draft", "Adopt these machines", "Publish", "Discard draft"], ["Publish"]);
  });
});
