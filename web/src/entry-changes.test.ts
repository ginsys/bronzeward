// @vitest-environment happy-dom
// What an open draft's page says each entry changes, and which one another publication overtook (console design §5.9,
// ginsys/bronzeward#1355, #1352). Every answer is made up.
import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { DraftItem, forgetETag, settledFragment } from "./drafts.tsx";
import { lineDiff, revisionText, since } from "./entry-changes.tsx";
import { unsaved, WritesProvider } from "./forms.tsx";
import { readingOf } from "./published.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { ShellContext } from "./shell.tsx";
import { ADOPTION_MOVED, ASSIGNMENT_SELECTS_NOTHING, CHANGE_IN_NEW_DRAFT, CLUSTER_MOVED, DIFFERENCE_NOT_READ, NO_DIFFERENCE, NOT_FOLLOWED_SINCE, SANITIZED_NOTICE, SHARED_REMOVAL_MOVED, SINCE_NOT_READ, WHAT_IT_CHANGES } from "./words.ts";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const entry = (over: Record<string, unknown> = {}) => ({ kind: "fragment", name: "ntp", head: "frg_c", base: 2, revision: "frv_d", number: 3, ...over });
const adoption = (over: Record<string, unknown> = {}) => ({ kind: "adoption", of: "fragment", name: "ntp", head: "frg_s", base: 1, revision: "frv_d", ...over });
const revision = (id: string, document: string, version = 1) => ({ id, cluster: "cl_a", name: "ntp", number: 2, layer: "site", document, declarations: { references: { token: { kind: "string", version } }, embedded: [] }, author: "idn_a", createdAt: "2026-11-02T00:00:00Z" });
const use = (adoptionRevision: number) => ({ cluster: "cl_a", revision: "frv_p", adoptionRevision, behind: false, release: null, via: null, machines: [] });

describe("whether another publication overtook an entry", () => {
  const head = (headRevision: number) => ({ headRevision, revision: "frv_p" });
  test.each([
    ["the head is where the entry took it", entry(), head(2), null, "same"],
    ["the head moved", entry(), head(3), null, "moved"],
    ["a new entry whose name has no head", entry({ head: null, base: null }), null, null, "same"],
    ["a new entry whose name has a head now", entry({ base: null }), head(1), null, "moved"],
    ["the head was not read", entry(), undefined, null, "unread"],
    ["a shared edit over the adoption it took", entry({ scope: "library", adoptionBase: 1 }), head(2), use(1), "same"],
    ["a shared edit whose cluster's adoption moved", entry({ scope: "library", adoptionBase: 1 }), head(2), use(2), "moved"],
    ["a shared edit of a name the cluster does not follow", entry({ scope: "library", adoptionBase: null }), head(2), null, "unlisted"],
    ["a shared edit of a name no longer listed", entry({ scope: "library", adoptionBase: 1 }), head(2), null, "unlisted"],
    ["a shared removal writes no adoption", entry({ scope: "library", revision: null }), head(2), null, "same"],
    ["an adoption over the counter it took", adoption(), head(9), use(1), "same"],
    ["an adoption another publication moved", adoption(), head(2), use(2), "moved"],
    // Another draft may have adopted the name and a third stopped following it: the counter moved and no row says so.
    ["an adoption of a name the cluster does not follow", adoption({ base: null }), head(2), null, "unlisted"],
    ["an adoption over a counter that is not listed", adoption(), head(2), null, "unlisted"],
    ["an adoption of a name with no shared head", adoption({ head: null, base: null }), null, null, "same"],
    ["an adoption whose rows were not read", adoption(), head(2), undefined, "unread"],
  ] as const)("%s", (_, e, at, row, want) => expect(since(e as never, at, row as never)).toBe(want));
});

describe("the difference", () => {
  test("marks each line kept, published only or the draft's", () => {
    expect(lineDiff("a: 1\nb: 2\nc: 3\n", "a: 1\nb: 4\nc: 3\nd: 5\n")).toBe(" a: 1\n-b: 2\n+b: 4\n c: 3\n+d: 5");
    expect(lineDiff("", "a: 1")).toBe("+a: 1");
    expect(lineDiff("a: 1", "")).toBe("-a: 1");
  });

  test("a change of a reference's version alone shows", async () => {
    const pin = async () => "";
    const before = await revisionText("fragment", revision("frv_p", "a: 1", 1) as never, pin);
    const after = await revisionText("fragment", revision("frv_d", "a: 1", 2) as never, pin);
    expect(lineDiff(before, after)).toContain("-reference token: string, version 1\n+reference token: string, version 2");
  });

  test("a document of very many lines is compared, not lost", () => {
    const many = (mark: string) => Array.from({ length: 200_000 }, (_, i) => `# ${mark}${i}`).join("\n");
    expect(lineDiff(many("a"), many("b")).split("\n")).toHaveLength(400_000);
  });

  test("a revision that selects nothing differs from no revision", async () => {
    expect(await revisionText("assignment", { profiles: [], fragments: {} }, async () => "")).toBe("no profiles or fragments selected");
  });

  test("an assignment's selections, as the API answers them (names), are lines in the layers' order", async () => {
    const asked: string[] = [];
    const text = await revisionText("assignment", { profiles: ["workers"], fragments: { cluster: ["registries"], site: ["ntp"] } }, async (id) => (asked.push(id), id));
    expect(text).toBe("profile workers\nsite fragment ntp\ncluster fragment registries");
    expect(asked).toEqual([]);
  });
});

describe("a removal the draft holds, after the name was removed by another publication too", () => {
  test("is told as a removal", () => {
    expect(readingOf("fragment", { base: 1, revision: null }, true, { state: "none", counter: 2, adopted: undefined })).toMatchObject({ view: "removal-moved" });
  });
});

let box: HTMLDivElement;
let root: Root;
let answers: Record<string, unknown>;
// Set: a read of the draft is not answered.
let hanging = false;
// Set: the first read of the draft answers only once this is released, and every later one is not answered.
let firstGate: Promise<void> | undefined;
let draftReads = 0;
// Set: runs as a path is asked, before it is answered (a publication that lands while the counters are read).
let onRead: ((path: string) => void) | undefined;
const read = async (path: string) => {
  onRead?.(path);
  if (path === `/drafts/${DRF}`) {
    if (hanging) return new Promise<never>(() => {});
    if (firstGate !== undefined && ++draftReads > 1) return new Promise<never>(() => {});
    if (firstGate !== undefined) await firstGate;
  }
  return Object.hasOwn(answers, path) ? { kind: "ok", data: answers[path], ...(path === `/drafts/${DRF}` && { etag: '"5-t"' }) } : { kind: "refused", status: 404, problem: null };
};
const settle = (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true);
const reads = { client: { read }, settle, undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => null } as unknown as Reads;
const settled = () => act(async () => void (await new Promise((r) => setTimeout(r, 50))));
// The change of each entry is the Change step's (ginsys/bronzeward#1542); the mark of the entry another publication overtook is on the
// draft page's row, so `at: "draft"` shows that page.
const page = async (entries: unknown[], state = "open", at: "change" | "draft" = "change") => {
  answers[`/drafts/${DRF}`] = { id: DRF, title: "workers", cluster: "cl_a", state, revision: 3, entries };
  await act(async () => root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["author"], offline: false } }, h(ReadsProvider, { value: reads }, h(DraftItem, { id: DRF, page: { is: at } }))))));
  await settled();
};
// The same draft shown on another of its pages, as a move between them does (the state of the draft's read is the page's own).
const show = async (at: "change" | "draft", r: Reads) => {
  await act(async () => root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["author"], offline: false } }, h(ReadsProvider, { value: r }, h(DraftItem, { id: DRF, page: { is: at } }))))));
  await settled();
};
const changes = () => [...box.querySelectorAll('[data-testid="entry-change"]')].map((e) => e.textContent!);
const rows = () => [...box.querySelectorAll('[data-testid="entries"] tbody tr')].map((e) => e.textContent!);

describe("an open draft's page", () => {
  beforeEach(() => {
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
    forgetETag(DRF);
    hanging = false;
    firstGate = undefined;
    draftReads = 0;
    onRead = undefined;
    answers = {
      "/fragments/frg_c": { headRevision: 2, revision: "frv_p" },
      "/fragment-revisions/frv_p": revision("frv_p", "ntp: published\n"),
      "/fragment-revisions/frv_d": revision("frv_d", "ntp: draft\n"),
    };
  });
  afterEach(async () => {
    unsaved.clear();
    await act(async () => root.unmount());
    box.remove();
  });

  test("shows each entry's change against what is published", async () => {
    await page([entry()]);
    expect(box.textContent).toContain(WHAT_IT_CHANGES);
    expect(box.querySelector("pre.diff")!.textContent).toContain("-ntp: published\n+ntp: draft");
    expect(changes()[0]).not.toContain(CLUSTER_MOVED);
    await page([entry()], "open", "draft");
    expect(rows()[0]).not.toContain("another publication");
  });

  test("says which entry another publication overtook, and offers to make it again elsewhere", async () => {
    answers["/fragments/frg_c"] = { headRevision: 3, revision: "frv_p" };
    await page([entry()], "open", "draft");
    expect(rows()[0]).toContain("changed by another publication");
    expect(changes()).toEqual([]);
    await page([entry()]);
    expect(rows()).toEqual([]);
    expect(changes()[0]).toContain(CLUSTER_MOVED);
    expect([...box.querySelectorAll("button")].map((b) => b.textContent)).toContain(CHANGE_IN_NEW_DRAFT);
  });

  test("an adoption is compared with what this cluster follows", async () => {
    answers["/fragments/frg_s"] = { headRevision: 4, revision: "frv_head" };
    answers["/fragments/frg_s/adoptions"] = { items: [use(2)] };
    await page([adoption()]);
    expect(changes()[0]).toContain(ADOPTION_MOVED);
    expect(box.querySelector("pre.diff")!.textContent).toContain("-ntp: published\n+ntp: draft");
  });

  // ginsys/bronzeward#1542: a new assignment that selects nothing is told in words, not as the diff line "+no profiles or fragments selected".
  describe("an assignment that selects nothing", () => {
    const assignment = (over: Record<string, unknown> = {}) => ({ kind: "assignment", machine: "mch_a", name: null, head: null, base: null, revision: "asr_a", ...over });
    test("with nothing published says so in a sentence, and draws no diff line", async () => {
      answers["/assignment-revisions/asr_a"] = { profiles: [], fragments: {} };
      await page([assignment()]);
      expect(changes()[0]).toContain(ASSIGNMENT_SELECTS_NOTHING);
      expect(ASSIGNMENT_SELECTS_NOTHING).toBe("This assignment selects no profile and no fragment yet.");
      expect(box.querySelector("pre.diff")).toBeNull();
      expect(box.textContent).not.toContain("no profiles or fragments selected");
    });
    test("over a published assignment that selected something keeps the removal as a diff", async () => {
      answers["/assignments/asg_h"] = { headRevision: 1, revision: "asr_p" };
      answers["/assignment-revisions/asr_p"] = { profiles: ["workers"], fragments: {} };
      answers["/assignment-revisions/asr_a"] = { profiles: [], fragments: {} };
      await page([assignment({ head: "asg_h", base: 1 })]);
      expect(box.querySelector("pre.diff")!.textContent).toContain("-profile workers");
      expect(changes()[0]).not.toContain(ASSIGNMENT_SELECTS_NOTHING);
    });
    test("an assignment that selects a profile still draws its addition", async () => {
      answers["/assignment-revisions/asr_a"] = { profiles: ["workers"], fragments: {} };
      await page([assignment()]);
      expect(box.querySelector("pre.diff")!.textContent).toBe("+profile workers");
      expect(changes()[0]).not.toContain(ASSIGNMENT_SELECTS_NOTHING);
    });
  });

  // The editor offers no Remove for an entry that already is a removal, and no way to start the change again elsewhere
  // for a shared name, so the sentence names neither.
  test("an overtaken shared removal names no button that is not there", async () => {
    answers["/fragments/frg_c"] = { headRevision: 3, revision: "frv_p" };
    await page([entry({ scope: "library", revision: null, number: null })]);
    expect(changes()[0]).toContain("Changed by another publication. Publishing this draft now is refused. The removal is not offered again here; open the name to compare.");
    expect(changes()[0]).not.toContain("remove it again");
    expect(changes()[0]).toContain(SHARED_REMOVAL_MOVED);
  });

  test("an adoption of what the cluster follows says that, not that nothing differs from what is published", async () => {
    answers["/fragments/frg_s"] = { headRevision: 4, revision: "frv_head" };
    answers["/fragments/frg_s/adoptions"] = { items: [use(1)] };
    // The entry adopts the revision the cluster follows; the shared head is another one.
    await page([adoption({ revision: "frv_p" })]);
    expect(changes()[0]).toContain("No difference from what this cluster follows.");
    expect(changes()[0]).not.toContain("from what is published");
  });

  test.each([
    ["published by this very publication", { state: "published", revision: 3 }],
    ["written to meanwhile", { state: "open", revision: 4 }],
  ])("says nothing was read for a draft %s while the counters were read", async (_, later) => {
    // The draft's own publication, or a write to it, lands as the head is read: the entries read first no longer describe it.
    onRead = (path) => {
      if (path !== "/fragments/frg_c") return;
      answers["/fragments/frg_c"] = { headRevision: 3, revision: "frv_p" };
      answers[`/drafts/${DRF}`] = { ...(answers[`/drafts/${DRF}`] as object), ...later };
    };
    await page([entry()]);
    expect(changes()[0]).toContain(SINCE_NOT_READ);
    expect(changes()[0]).toContain(DIFFERENCE_NOT_READ);
    expect(changes()[0]).not.toContain(CLUSTER_MOVED);
    expect(rows()[0] ?? "").not.toContain("another publication");
  });

  test("never stays silent where a side was not read", async () => {
    delete answers["/fragments/frg_c"];
    await page([entry()]);
    expect(changes()[0]).toContain(SINCE_NOT_READ);
    expect(changes()[0]).toContain(DIFFERENCE_NOT_READ);
  });

  test("an entry that says what is published says so", async () => {
    answers["/fragment-revisions/frv_d"] = revision("frv_d", "ntp: published\n");
    await page([entry()]);
    expect(changes()[0]).toContain(NO_DIFFERENCE);
  });

  test("says nothing it cannot tell of a name the cluster does not follow", async () => {
    answers["/fragments/frg_s"] = { headRevision: 4, revision: "frv_head" };
    answers["/fragments/frg_s/adoptions"] = { items: [] };
    await page([adoption({ base: null })]);
    expect(changes()[0]).toContain(NOT_FOLLOWED_SINCE);
    await page([adoption({ base: null })], "open", "draft");
    expect(rows()[0]).not.toContain("another publication");
  });

  test("shows no facts of an earlier read while the draft is read again", async () => {
    answers["/fragments/frg_c"] = { headRevision: 3, revision: "frv_p" };
    await page([entry()]);
    expect(changes()[0]).toContain(CLUSTER_MOVED);
    // A write of the draft settles, and the read that follows it has not answered.
    hanging = true;
    await act(async () => settledFragment(DRF, () => "p")({ kind: "done", status: 200, data: {}, replayed: false, etag: '"6-t"' } as never, { epoch: "p" } as never));
    await settled();
    expect(changes()).toEqual([]);
    await show("draft", reads);
    expect(rows()[0]).not.toContain("another publication");
  });

  test("shows none either while the shell reads the draft again, or after that read failed", async () => {
    answers["/fragments/frg_c"] = { headRevision: 3, revision: "frv_p" };
    await page([entry()]);
    expect(changes()[0]).toContain(CLUSTER_MOVED);
    hanging = true;
    const again = { ...reads, again: 1 } as unknown as Reads;
    await act(async () => root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["author"], offline: false } }, h(ReadsProvider, { value: again }, h(DraftItem, { id: DRF, page: { is: "change" } }))))));
    await settled();
    expect(changes()).toEqual([]);
    await show("draft", again);
    expect(rows()[0]).not.toContain("another publication");
  });

  test("shows none when the address goes back to the one the old data was read at, while the new read has not answered", async () => {
    answers["/fragments/frg_c"] = { headRevision: 3, revision: "frv_p" };
    const at = (view: string) => act(async () => root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["author"], offline: false } }, h(ReadsProvider, { value: { ...reads, view } as unknown as Reads }, h(DraftItem, { id: DRF, page: { is: "change" } }))))));
    await page([entry()]);
    expect(changes()[0]).toContain(CLUSTER_MOVED);
    hanging = true;
    await at("elsewhere");
    await settled();
    expect(changes()).toEqual([]);
    await at("");
    await settled();
    expect(changes()).toEqual([]);
  });

  test("shows none for a response that lands in the same render as a refresh", async () => {
    answers["/fragments/frg_c"] = { headRevision: 3, revision: "frv_p" };
    answers[`/drafts/${DRF}`] = { id: DRF, title: "workers", cluster: "cl_a", state: "open", revision: 3, entries: [entry()] };
    let release!: () => void;
    firstGate = new Promise<void>((r) => (release = r));
    const at = (view: string) => root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["author"], offline: false } }, h(ReadsProvider, { value: { ...reads, view } as unknown as Reads }, h(DraftItem, { id: DRF, page: { is: "change" } })))));
    await act(async () => at("a"));
    await settled();
    expect(changes()).toEqual([]);
    // The refresh and the first response arrive together.
    await act(async () => {
      at("b");
      release();
    });
    await settled();
    expect(changes()).toEqual([]);
    expect(rows()[0] ?? "").not.toContain("another publication");
  });

  test("keeps the sanitized text's notice with the difference", async () => {
    await page([entry()]);
    const notice = box.querySelector('[data-testid="sanitized-notice"]')!;
    expect(notice.textContent).toBe(SANITIZED_NOTICE);
    expect(box.querySelector("pre.diff")!.getAttribute("aria-describedby")).toBe(notice.id);
  });

  test("one entry that cannot be worked out leaves the others theirs", async () => {
    answers["/profiles/prf_c"] = { headRevision: 2, revision: "prv_p" };
    // A revision body without its pins.
    answers["/profile-revisions/prv_p"] = { id: "prv_p", number: 1, cluster: "cl_a", name: "workers" };
    answers["/profile-revisions/prv_d"] = { id: "prv_d", number: 2, cluster: "cl_a", name: "workers" };
    await page([entry({ kind: "profile", name: "workers", head: "prf_c", revision: "prv_d" }), entry()]);
    expect(changes()[0]).toContain(DIFFERENCE_NOT_READ);
    expect(changes()[1]).toContain("+ntp: draft");
  });

  test("reads each path once for one read of the draft, and no head of an adoption's name", async () => {
    const asked: string[] = [];
    const pins = (id: string) => ({ id, number: 1, cluster: "cl_a", name: "workers", fragments: ["frv_p"] });
    answers["/profiles/prf_c"] = { headRevision: 2, revision: "prv_p" };
    answers["/profile-revisions/prv_p"] = pins("prv_p");
    answers["/profile-revisions/prv_d"] = pins("prv_d");
    answers["/fragments/frg_s/adoptions"] = { items: [use(1)] };
    const counting = { ...reads, client: { read: (path: string) => (asked.push(path), read(path)) } } as unknown as Reads;
    answers[`/drafts/${DRF}`] = { id: DRF, title: "workers", cluster: "cl_a", state: "open", revision: 3, entries: [entry({ kind: "profile", name: "workers", head: "prf_c", revision: "prv_d" }), adoption()] };
    await act(async () => root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["author"], offline: false } }, h(ReadsProvider, { value: counting }, h(DraftItem, { id: DRF, page: { is: "change" } }))))));
    await settled();
    expect(asked.filter((p) => p === "/fragment-revisions/frv_p")).toHaveLength(1);
    expect(asked).not.toContain("/fragments/frg_s");
  });

  test("a closed draft compares nothing", async () => {
    answers["/fragments/frg_c"] = { headRevision: 3, revision: "frv_p" };
    await page([entry()], "discarded");
    expect(box.textContent).not.toContain(WHAT_IT_CHANGES);
    expect(box.textContent).not.toContain("another publication");
  });
});
