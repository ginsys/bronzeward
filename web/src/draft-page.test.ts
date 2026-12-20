// @vitest-environment happy-dom
// A published draft's page (docs/design/console-pages.md §5.9, ginsys/bronzeward#1352): its release found page by page, where each
// machine of it stands, the steps, the next step and "What it did", and Adopt kept only for a machine nothing is applied on.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import type { DraftPage } from "./draft-paths.ts";
import { DraftItem, forgetETag, keepETag, keptETag, settledFragment } from "./drafts.tsx";
import { unsaved, WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { NOT_SHOWN_YET, PinNote, ReleaseName } from "./publish.tsx";
import { ShellContext } from "./shell.tsx";
import { when } from "./states.tsx";
import { UNREAD_ADOPTION_REASON } from "./draft-page.tsx";
import { ADOPT_WAITS_FOR_PUBLISH, PUBLICATION_UNFINISHED, PUBLISH_WAITS_FOR_ADOPT, WAIT_MS, writeGuard } from "./handover.ts";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// Taken at import, before a case fakes the timers: the settles that let a read answer run on real time.
const realTimeout = globalThis.setTimeout;

const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const REL = "rel_a";
const imported = { kind: "import-base", machine: "mch_a", revision: "ibr_a" };
const draft = (state: string, entries: unknown[] = [imported]) => ({ id: DRF, title: "onboard office", state, revision: 3, cluster: "cl_a", entries });
const release = { id: REL, cluster: "cl_a", draft: DRF, publishedAt: "2026-12-01T10:12:00Z", machines: [{ machine: "mch_a" }, { machine: "mch_b" }], sources: [] };
const other = { ...release, id: "rel_x", draft: "drf_other", machines: [] };
const stand = (id: string, machine: Record<string, unknown> = {}, rest: Record<string, unknown> = {}) => ({
  machine: { id, desired: REL, openDrift: null, pendingConvergence: false, applied: { release: REL }, ...machine }, ingestion: null, draft: null, plan: null, operation: null, rolloutHeldBy: null, hostnameHeldBy: null, step: "no-step", ...rest,
});

let root: Root;
let box: HTMLElement;
let served: Record<string, unknown>;
// The ETag a read of a path answers with, for the cases that look at which one a page keeps.
let tags: Record<string, string> = {};
let readPaths: string[] = [];
// The shell's refresh generation, and the paths whose read never answers.
let againN = 0;
let regainedN = 0;
let hold = new Set<string>();
// The reads waiting on a held path, answered when it is released.
let waiting: (() => void)[] = [];
const release_ = (path: string) => {
  hold.delete(path);
  for (const r of waiting.splice(0)) r();
};
// The client, settle and undropped are one object each for the whole case, as the shell's are: only `again` moves.
// A new one for each case: the page's store of read bodies is kept per client.
const newClient = () => ({
  read: async (path: string) => {
    readPaths.push(path);
    if (fails(path)) return { kind: "transport" };
    if (hold.has(path)) await new Promise<void>((r) => waiting.push(r));
    if (path in served) return { kind: "ok", data: served[path], ...(path in tags && { etag: tags[path] }) };
    return { kind: "refused", status: 404, problem: null };
  },
});
let client = newClient();
// The paths whose read gets no answer (a transport failure). The shell's settle swallows such a read while `held` says the view
// keeps what it shows, so a read that does not pass `held` false is never seen to fail: this one does the same.
let fails: (path: string) => boolean = () => false;
const settle = (res: unknown, set: (r: unknown) => void, live: () => boolean, held?: () => boolean) => {
  if ((res as { kind?: string }).kind === "transport" && (held === undefined || held())) return true;
  if (live()) set(res);
  return false;
};
const undropped = () => () => true;
const reads = (): Reads => ({ client, settle, undropped, view: "v", again: againN, regained: regainedN, go: () => {}, failure: () => "FAILED" }) as unknown as Reads;
// The draft's own page, and its Publish step (ginsys/bronzeward#1542), where Adopt, Publish and Discard are.
const DRAFT_PAGE: DraftPage = { is: "draft" };
const PUBLISH_STEP: DraftPage = { is: "publish" };
const shownAt = async (state: string, page: DraftPage) => {
  served[`/drafts/${DRF}`] = draft(state);
  await act(async () => void root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false }}, h(ReadsProvider, { value: reads() }, h(DraftItem, { id: DRF, page }))))));
  await act(async () => void (await new Promise((r) => setTimeout(r, 60))));
};
const shown = (state = "published") => shownAt(state, DRAFT_PAGE);
const text = (testid: string) => box.querySelector(`[data-testid="${testid}"]`)?.textContent;
const steps = () => [...box.querySelectorAll('[data-testid="draft-steps"] li')].map((l) => `${l.textContent!.replace(/^\S+ /, "")}:${l.getAttribute("aria-current") === "step" ? "current" : l.getAttribute("data-done") === "true" ? "done" : "other"}`);
const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label);

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  readPaths = [];
  againN = 0;
  regainedN = 0;
  hold = new Set();
  tags = {};
  forgetETag(DRF);
  fails = () => false;
  waiting = [];
  client = newClient();
  unsaved.clear();
  served = {
    "/releases": { items: [other], next: "c1" },
    "/releases?cursor=c1": { items: [release], next: "c2" },
    "/releases?cursor=c2": { items: [], next: undefined },
    "/machines/mch_a/position": stand("mch_a"),
    "/machines/mch_b/position": stand("mch_b"),
  };
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

describe("the release of a published draft", () => {
  test("is searched page by page and the search stops at the page that holds it", async () => {
    await shown();
    expect(readPaths.filter((p) => p.startsWith("/releases"))).toEqual(["/releases", "/releases?cursor=c1"]);
    expect(box.querySelector('[data-testid="release-line"] a')!.getAttribute("href")).toBe(`/releases/${REL}`);
    expect(text("release-line")).toMatch(/^Release: onboard office, published /);
  });
  test("an open draft reads no release, no position and no plan", async () => {
    await shown("open");
    expect(readPaths.filter((p) => p.startsWith("/releases") || p.includes("/position") || p.startsWith("/plans"))).toEqual([]);
  });
  test("is not found when every page was read and none names the draft; the bar says so and the steps claim nothing", async () => {
    served["/releases?cursor=c1"] = { items: [other], next: undefined };
    await shown();
    expect(box.querySelector("[data-testid=next-step-bar]")!.textContent).toContain("Published. No release of this draft was found.");
    expect(steps()).toEqual(["Change:done", "Publish:done", "Approve (not read):other", "Applied (not read):other"]);
    expect(box.querySelector('[data-testid="release-line"]')).toBeNull();
  });
  test("is not read when a page fails: the bar says that, and the draft keeps its badge", async () => {
    delete served["/releases"];
    await shown();
    expect(box.querySelector("[data-testid=next-step-bar]")!.textContent).toContain("Published. The release was not read.");
    expect(text("draft-state")).toMatch(/Published/);
  });
});

describe("where the machines stand", () => {
  test("one waiting for approval leaves Approve current, and the bar names the plan to read", async () => {
    served["/machines/mch_b/position"] = stand("mch_b", { applied: null, pendingConvergence: true }, { plan: { id: "pln_b", state: "proposed", operation: "adopt", release: REL, approvalCurrent: null, createdAt: "x", expiresAt: "y" } });
    await shown();
    expect(steps()).toEqual(["Change:done", "Publish:done", "Approve:current", "Applied:other"]);
    expect(box.querySelector("[data-testid=next-step-bar]")!.textContent).toMatch(/1 plan waits for approval by a warden\./);
    expect(box.querySelector("[data-testid=next-step-bar] a")!.getAttribute("href")).toBe("/plans/pln_b");
    expect(text("what-it-did")).toBe("2 machines: 1 waits for approval, 1 applied.");
    expect(box.querySelector('section[aria-label="What it did"] details')!.hasAttribute("open")).toBe(false);
  });
  test("a machine with no selected release leaves nothing to approve: the strip says Approve waits for a selected release (ginsys/bronzeward#1352)", async () => {
    served["/machines/mch_b/position"] = stand("mch_b", { desired: null, applied: { release: "rel_other" } });
    served["/machines/mch_a/position"] = stand("mch_a", { desired: null, applied: { release: "rel_other" } });
    await shown();
    expect(steps()).toEqual(["Change:done", "Publish:done", "Approve (waits for a selected release):other", "Applied:other"]);
  });
  test("a running operation reads the plan it names, and a plan for this release makes it running", async () => {
    served["/machines/mch_b/position"] = stand("mch_b", {}, { operation: { id: "op_b", kind: "apply-config", state: "running", plan: "pln_op", createdAt: "x" } });
    served["/plans/pln_op"] = { id: "pln_op", release: REL, state: "committed" };
    await shown();
    expect(readPaths).toContain("/plans/pln_op");
    expect(steps()).toEqual(["Change:done", "Publish:done", "Approve:done", "Applied:current"]);
    expect(text("what-it-did")).toBe("2 machines: 1 applying, 1 applied.");
  });
  test("a plan that cannot be read leaves the machine not read, and the steps say so", async () => {
    served["/machines/mch_b/position"] = stand("mch_b", {}, { operation: { id: "op_b", kind: "apply-config", state: "running", plan: "pln_op", createdAt: "x" } });
    await shown();
    expect(steps()).toEqual(["Change:done", "Publish:done", "Approve (not read):other", "Applied (not read):other"]);
  });
  test("every machine applied finishes the draft: all four steps done, and the bar says nothing is left to do", async () => {
    await shown();
    expect(steps()).toEqual(["Change:done", "Publish:done", "Approve:done", "Applied:done"]);
    expect(box.querySelector("[data-testid=next-step-bar]")!.getAttribute("data-done")).toBe("true");
    expect(box.querySelector("[data-testid=next-step-bar]")!.textContent).toContain("Nothing is left to do here.");
    expect(text("what-it-did")).toBe("2 machines: 2 applied.");
  });
});

describe("a read again of the page", () => {
  test("a release read that failed is made again once the shell refreshes", async () => {
    delete served["/releases"];
    await shown();
    expect(box.querySelector("[data-testid=next-step-bar]")!.textContent).toContain("The release was not read.");
    served["/releases"] = { items: [other], next: "c1" };
    againN = 1;
    await shown();
    expect(text("release-line")).toMatch(/^Release: /);
    expect(box.querySelector("[data-testid=next-step-bar]")!.textContent).not.toContain("not read");
  });
  test("a release read that failed is also made again when the shell's offline spell ends with no refresh", async () => {
    delete served["/releases"];
    await shown();
    expect(box.querySelector("[data-testid=next-step-bar]")!.textContent).toContain("The release was not read.");
    served["/releases"] = { items: [other], next: "c1" };
    regainedN = 1;
    await shown();
    expect(text("release-line")).toMatch(/^Release: /);
  });
  test("positions read before are no claim while the refreshed ones are pending", async () => {
    await shown();
    expect(steps()).toEqual(["Change:done", "Publish:done", "Approve:done", "Applied:done"]);
    hold.add("/machines/mch_b/position");
    againN = 1;
    await shown();
    expect(steps()).toEqual(["Change:done", "Publish:done", "Approve (not read):other", "Applied (not read):other"]);
    expect(box.querySelector("[data-testid=next-step-bar]")!.textContent).toContain("Reading where each machine stands.");
  });
});

describe("every read the page adds, failing in turn", () => {
  const bar = () => box.querySelector("[data-testid=next-step-bar]")!.textContent!;
  // No identifier of a release, machine, plan, operation, draft or cluster in any text of the page.
  const noIdentifier = () => expect(box.textContent).not.toMatch(/\b(rel|mch|pln|op|drf|cl)_/);
  test("the release search says the release was not read", async () => {
    fails = (p) => p.startsWith("/releases");
    await shown();
    expect(bar()).toContain("The release was not read.");
    // What it did says the same, and not that it is reading.
    expect(box.querySelector('section[aria-label="What it did"]')!.textContent).toContain("The release was not read.");
    expect(box.querySelector('section[aria-label="What it did"]')!.textContent).not.toContain("Reading");
    noIdentifier();
  });
  test("a release no page names says so in What it did too", async () => {
    served["/releases?cursor=c1"] = { items: [other], next: undefined };
    await shown();
    expect(box.querySelector('section[aria-label="What it did"]')!.textContent).toContain("No release of this draft was found.");
    expect(box.querySelector('section[aria-label="What it did"]')!.textContent).not.toContain("Reading");
  });
  test("a position says its machine was not read, and no step is named", async () => {
    fails = (p) => p === "/machines/mch_b/position";
    await shown();
    expect(bar()).toContain("The state of 1 machine was not read, so no step is named.");
    expect(steps()).toEqual(["Change:done", "Publish:done", "Approve (not read):other", "Applied (not read):other"]);
    noIdentifier();
  });
  test("a plan says its machine was not read, and does not stay pending", async () => {
    served["/machines/mch_b/position"] = stand("mch_b", {}, { operation: { id: "op_b", kind: "apply-config", state: "running", plan: "pln_op", createdAt: "x" } });
    served["/plans/pln_op"] = { id: "pln_op", release: REL, state: "committed" };
    fails = (p) => p === "/plans/pln_op";
    await shown();
    expect(bar()).toContain("The state of 1 machine was not read, so no step is named.");
    expect(bar()).not.toContain("Reading where each machine stands.");
    noIdentifier();
  });
  test("a machine's name that cannot be read shows no identifier in the list", async () => {
    fails = (p) => /^\/machines\/mch_[ab]$/.test(p);
    await shown();
    expect(text("what-it-did")).toBe("2 machines: 2 applied.");
    const names = [...box.querySelectorAll('section[aria-label="What it did"] li')].map((l) => l.textContent);
    // The store's own fallback for a machine whose read gave no body; "a machine" stands while the name is still pending.
    expect(names).toEqual(["the machine: applied", "the machine: applied"]);
    noIdentifier();
  });
  test("a profile pin's fragment name that cannot be read says so, and is read again after an offline spell", async () => {
    fails = (p) => p.startsWith("/fragment-revisions/");
    await act(async () => void root.render(h(ReadsProvider, { value: reads() }, h(PinNote, { pin: { profile: "edge", revision: "frv_old", kind: "cluster" } }))));
    await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
    expect(box.textContent).toBe(" Profile edge pins a revision of a fragment whose name could not be read, not the revision the draft leaves.");
    fails = () => false;
    served["/fragment-revisions/frv_old"] = { id: "frv_old", name: "ntp", number: 3, layer: "role" };
    regainedN = 1;
    await act(async () => void root.render(h(ReadsProvider, { value: reads() }, h(PinNote, { pin: { profile: "edge", revision: "frv_old", kind: "cluster" } }))));
    await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
    expect(box.textContent).toBe(" Profile edge pins revision 3 of the fragment ntp, not the revision the draft leaves.");
  });
});

describe("the release a publication made", () => {
  const show = async () => {
    await act(async () => void root.render(h(ReadsProvider, { value: reads() }, h(ReleaseName, { id: REL }))));
    await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
    return box.textContent;
  };
  test("is named neither by a title nor by an identifier while its title is not read", async () => {
    expect(await show()).toBe("the release");
    // The link's hover text is no place for the identifier either (design section 6).
    expect(box.querySelector("a")!.getAttribute("title")).toBeNull();
    expect(box.querySelector("a")!.getAttribute("href")).toBe(`/releases/${REL}`);
  });
  test("is one link, at one place, whether its title is read or not: a keyboard user's focus on it survives the answer", async () => {
    served[`/releases/${REL}`] = release;
    served[`/drafts/${DRF}`] = draft("published");
    hold.add(`/releases/${REL}`);
    await act(async () => void root.render(h(ReadsProvider, { value: reads() }, h(ReleaseName, { id: REL }))));
    await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
    const link = box.querySelector("a")!;
    expect(link.textContent).toBe("the release");
    await act(async () => release_(`/releases/${REL}`));
    await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
    expect(box.textContent).toBe(`release onboard office, published ${when(release.publishedAt)}`);
    expect(box.querySelector("a")).toBe(link);
  });
  test("is named by its title once read", async () => {
    served[`/releases/${REL}`] = release;
    served[`/drafts/${DRF}`] = draft("published");
    // The time is the host's own zone, as the console shows it: the pod runs in UTC and a developer's machine does not.
    expect(await show()).toBe(`release onboard office, published ${when(release.publishedAt)}`);
  });
});

describe("a publication refused for a profile's pin", () => {
  const pin = { profile: "edge", revision: "frv_old", kind: "cluster" as const };
  const mountPin = async () => {
    await act(async () => void root.render(h(ReadsProvider, { value: reads() }, h(PinNote, { pin }))));
    await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
    return box.textContent;
  };
  test("names the profile, the fragment by name and the pinned revision by its number", async () => {
    served["/fragment-revisions/frv_old"] = { id: "frv_old", name: "ntp", number: 3, layer: "role" };
    expect(await mountPin()).toBe(" Profile edge pins revision 3 of the fragment ntp, not the revision the draft leaves.");
  });
  test("a detached profile's refusal names its fragment itself, and a shared profile's says only its own rule", async () => {
    // The refusal carries the fragment's name, so the revision is read only for its number.
    served["/fragment-revisions/frv_old"] = { id: "frv_old", name: "ntp", number: 3, layer: "role" };
    await act(async () => void root.render(h(ReadsProvider, { value: reads() }, h(PinNote, { pin: { profile: "edge", revision: "frv_old", kind: "detached", fragment: "ntp" } }))));
    await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
    expect(box.textContent).toBe(" Profile edge, which this draft detaches, pins revision 3 of the fragment ntp that the cluster's view does not hold.");
    expect(readPaths.some((p) => p.startsWith("/fragment-revisions/"))).toBe(true);
    await act(async () => void root.render(h(ReadsProvider, { value: reads() }, h(PinNote, { pin: { profile: "edge", revision: "frv_old", kind: "shared" } }))));
    await act(async () => void (await new Promise((r) => setTimeout(r, 30))));
    expect(box.textContent).toBe(" The shared profile edge pins revision 3 of the fragment ntp that is neither its shared head nor proposed by this draft.");
  });
  test("a fragment whose name cannot be read or is not safe text is not named", async () => {
    expect(await mountPin()).toBe(" Profile edge pins a revision of a fragment whose name could not be read, not the revision the draft leaves.");
    served["/fragment-revisions/frv_old"] = { id: "frv_old", name: "a‮b" };
    await act(async () => root.unmount());
    root = createRoot(box);
    // A new client: the store of read bodies is kept per client, and would answer the first mount's 404 again.
    client = newClient();
    expect(await mountPin()).toBe(" Profile edge pins a revision of a fragment whose name could not be read, not the revision the draft leaves.");
  });
});

describe("Publish after a change the page has not shown yet", () => {
  const shown = (state = "published") => shownAt(state, PUBLISH_STEP);
  const publish = () => button("Publish")!;
  test("a held re-read of the draft keeps Publish off, and the released one turns it on", async () => {
    await shown("open");
    expect(publish().disabled).toBe(false);
    hold.add(`/drafts/${DRF}`);
    // A write's done answer keeps its ETag and has the page read the draft again, as the editors' Save does.
    await act(async () => settledFragment(DRF, () => undefined)({ kind: "done", status: 200, data: {}, replayed: false } as never, {} as never));
    await act(async () => void (await new Promise((r) => setTimeout(r, 40))));
    expect(publish().disabled).toBe(true);
    expect(text("publish-unshown")).toBe(" Publish waits until the entries are shown again after your change.");
    await act(async () => release_(`/drafts/${DRF}`));
    await act(async () => void (await new Promise((r) => setTimeout(r, 60))));
    expect(publish().disabled).toBe(false);
    expect(text("publish-unshown")).toBeUndefined();
  });
});

describe("Adopt on a published draft", () => {
  const shown = (state = "published") => shownAt(state, PUBLISH_STEP);
  test("a machine of its imports with nothing applied keeps Adopt, with the reason; one applied does not", async () => {
    served["/machines/mch_a/position"] = stand("mch_a", { applied: null, pendingConvergence: true });
    await shown();
    expect(text("unadopted-reason")).toBe("These machines are not adopted yet: nothing is recorded as applied on them.");
    expect(button("Adopt these machines")).toBeDefined();
    expect(button("Adopt these machines")!.className).toBe("outline");
  });
  test("a press that started keeps its panel, and its button is off once the machines read adopted", async () => {
    served["/machines/mch_a/position"] = stand("mch_a", { applied: null, pendingConvergence: true });
    await shown();
    expect(button("Adopt these machines")!.disabled).toBe(false);
    await act(async () => void button("Adopt these machines")!.click());
    await act(async () => void (await new Promise((r) => setTimeout(r, 60))));
    served["/machines/mch_a/position"] = stand("mch_a");
    againN = 1;
    await shown();
    expect(box.querySelector('section[aria-label="Adopt these machines"]')).not.toBeNull();
    expect(button("Adopt these machines")!.disabled).toBe(true);
  });
  test("where whether the machines are adopted is not read after a press, the button stays on to read it and act again", async () => {
    served["/machines/mch_a/position"] = stand("mch_a", { applied: null, pendingConvergence: true });
    await shown();
    await act(async () => void button("Adopt these machines")!.click());
    await act(async () => void (await new Promise((r) => setTimeout(r, 60))));
    hold.add("/machines/mch_a/position");
    againN = 1;
    await shown();
    expect(box.querySelector('section[aria-label="Adopt these machines"]')).not.toBeNull();
    expect(button("Adopt these machines")!.disabled).toBe(false);
  });
  test("one machine not read is not taken as adopted: after a press the button stays on while the others read adopted", async () => {
    served["/machines/mch_a/position"] = stand("mch_a", { applied: null, pendingConvergence: true });
    await shown();
    await act(async () => void button("Adopt these machines")!.click());
    await act(async () => void (await new Promise((r) => setTimeout(r, 60))));
    // The one machine of the draft's imports now answers nothing, and the other nine read applied.
    delete served["/machines/mch_a/position"];
    againN = 1;
    // The next-step bar is on the draft page; the Adopt panel is on the Publish step.
    await shownAt("published", DRAFT_PAGE);
    expect(box.querySelector("[data-testid=next-step-bar]")!.textContent).toContain("The state of 1 machine was not read");
    await shown();
    expect(box.querySelector('section[aria-label="Adopt these machines"]')).not.toBeNull();
    expect(button("Adopt these machines")!.disabled).toBe(false);
  });
  test("a machine whose position was not read keeps Adopt, and the reason says it was not read", async () => {
    delete served["/machines/mch_a/position"];
    await shown();
    expect(button("Adopt these machines")).toBeDefined();
    expect(button("Adopt these machines")!.disabled).toBe(false);
    expect(text("unadopted-reason")).toBe(UNREAD_ADOPTION_REASON);
  });
  test("after a failed press and a Discard the panel stays for its lines, and Adopt is off: a discarded draft cannot be adopted", async () => {
    await shown("open");
    await act(async () => void button("Adopt these machines")!.click());
    await act(async () => void (await new Promise((r) => setTimeout(r, 60))));
    expect(box.querySelector('section[aria-label="Adopt these machines"]')).not.toBeNull();
    againN = 1;
    await shown("discarded");
    expect(box.querySelector('section[aria-label="Adopt these machines"]')).not.toBeNull();
    expect(button("Adopt these machines")!.disabled).toBe(true);
  });
  test("with every machine applied there is no Adopt and no reason", async () => {
    await shown();
    expect(text("unadopted-reason")).toBeUndefined();
    expect(button("Adopt these machines")).toBeUndefined();
  });
});

// Adopt and Publish write under one ETag of one draft: the one that runs holds the other (the finding of the last review).
describe("Adopt and Publish on an open draft hold each other", () => {
  const mount = async (writes: Writes) => {
    served[`/drafts/${DRF}`] = draft("open");
    await act(async () => void root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: reads() }, h(DraftItem, { id: DRF, page: PUBLISH_STEP }))))));
    await act(async () => void (await new Promise((r) => setTimeout(r, 60))));
  };
  const publish = () => button("Publish")!;
  const adopt = () => button("Adopt these machines")!;
  const pause = (ms = 60) => act(async () => void (await new Promise((r) => setTimeout(r, ms))));

  test("while an adoption runs Publish is off with its reason, and it stays off until the entries are read again", async () => {
    await mount(new Writes(() => "p"));
    expect(publish().disabled).toBe(false);
    expect(text("publish-waiting")).toBeUndefined();
    // The press's first read waits, so the adoption is running.
    hold.add(`/drafts/${DRF}`);
    await act(async () => void adopt().click());
    await pause();
    expect(publish().disabled).toBe(true);
    expect(text("publish-waiting")).toBe(` ${PUBLISH_WAITS_FOR_ADOPT}`);
    // The press ends (its next read finds no assignment list and stops); the draft's ETag may have moved under it, so the
    // entries shown are older than the ETag: Publish stays off until the page has read the draft again.
    await act(async () => {
      release_(`/drafts/${DRF}`);
      hold.add(`/drafts/${DRF}`);
    });
    await pause();
    expect(publish().disabled).toBe(true);
    expect(text("publish-waiting")).toBeUndefined();
    expect(text("publish-unshown")).toBe(" Publish waits until the entries are shown again after your change.");
    await act(async () => release_(`/drafts/${DRF}`));
    await pause();
    expect(publish().disabled).toBe(false);
    expect(text("publish-unshown")).toBeUndefined();
  });

  // One page's write layer with a sending client: `answer` is what each request gets, `sent` the requests that went out.
  const sending = (answer: (method: string) => Promise<unknown>) => {
    const writes = new Writes(() => "p", async () => {});
    const sent: string[] = [];
    writes.client = {
      currentEpoch: "e1",
      attempt: async (method: string, path: string) => {
        sent.push(`${method} ${path}`);
        return answer(method);
      },
    } as never;
    keepETag(DRF, '"t1"', "e1");
    return { writes, sent };
  };
  const done = (etag: string) => ({ status: 200, headers: new Headers({ "Bronzeward-Epoch": "e1", ETag: etag }), data: {} });

  test("two presses in one frame start one flow, Adopt first", async () => {
    // Adopt's draft read is held, so the press is running when Publish is pressed in the same frame.
    const a = sending(() => new Promise(() => {}));
    await mount(a.writes);
    hold.add(`/drafts/${DRF}`);
    await act(async () => {
      adopt().click();
      publish().click();
    });
    await pause();
    expect(a.sent).toEqual([]);
    expect(publish().disabled).toBe(true);
  });
  test("two presses in one frame start one flow, Publish first: only the publication goes out and the adoption reads nothing", async () => {
    const a = sending(() => new Promise(() => {}));
    await mount(a.writes);
    const before = readPaths.filter((p) => p === `/drafts/${DRF}`).length;
    await act(async () => {
      publish().click();
      adopt().click();
    });
    await pause();
    expect(a.sent).toEqual([`POST /drafts/${DRF}/publications`]);
    expect(readPaths.filter((p) => p === `/drafts/${DRF}`).length).toBe(before);
    expect(adopt().disabled).toBe(true);
  });
  test("an adoption write whose outcome is unknown keeps Publish refused after the entries are read again, and a repeat that succeeds has them read again first", async () => {
    // The assignment write gets no answer: the press ends with it unknown, and the write stays open.
    // The epoch read answers; the assignment write does not.
    let answer: (method: string) => Promise<unknown> = async (method) => (method === "GET" ? done('"t1"') : undefined);
    const a = sending((method) => answer(method));
    served["/assignments"] = { items: [], next: undefined };
    await mount(a.writes);
    await act(async () => void adopt().click());
    await pause(200);
    expect(a.sent.filter((s) => s.startsWith("PUT "))).not.toEqual([]);
    expect(a.writes.open.length).toBe(1);
    // The draft was read again after the press, and Publish is still off: the write may yet commit and move the ETag.
    expect(publish().disabled).toBe(true);
    expect(text("publish-waiting")).toBe(` ${PUBLISH_WAITS_FOR_ADOPT}`);
    // A repeat that succeeds moves the ETag: the entries are read again before Publish may send.
    answer = async () => done('"t2"');
    hold.add(`/drafts/${DRF}`);
    await act(async () => void a.writes.submit(a.writes.open[0]!));
    await pause();
    expect(a.writes.open.length).toBe(0);
    expect(publish().disabled).toBe(true);
    expect(text("publish-waiting")).toBeUndefined();
    expect(text("publish-unshown")).toBe(" Publish waits until the entries are shown again after your change.");
    await act(async () => release_(`/drafts/${DRF}`));
    await pause();
    expect(publish().disabled).toBe(false);
  });

  test("while a publication is sent Adopt is off with its reason", async () => {
    const writes = new Writes(() => "p");
    writes.client = { currentEpoch: "e1", attempt: () => new Promise(() => {}) } as never;
    keepETag(DRF, '"t1"', "e1");
    await mount(writes);
    expect(adopt().disabled).toBe(false);
    expect(text("handover-waiting")).toBeUndefined();
    await act(async () => void publish().click());
    await pause();
    expect(adopt().disabled).toBe(true);
    expect(text("handover-waiting")).toBe(` ${ADOPT_WAITS_FOR_PUBLISH}`);
  });
});

// The guard that keeps an Adopt and a Publish press of one frame to one flow holds for as long as the flow runs.
describe("the guard between Adopt and Publish", () => {
  test("a flow that reports itself running again still holds the other", () => {
    const g = writeGuard(() => {}, () => {});
    expect(g.takeAdopt()).toBe(true);
    // An effect's cleanup reports it stopped before the next run reports it running.
    g.runAdopt(false);
    g.runAdopt(true);
    expect(g.takePublish()).toBe(false);
    g.runAdopt(false);
    expect(g.takePublish()).toBe(true);
  });
});

// The server holds the draft while a publication of it is queued or running (409 on a draft write), whatever page is open: a page
// opened again reads that and keeps Publish and Adopt off, with the words, until the publication has ended (ginsys/bronzeward#1402).
describe("a publication the server still holds, on a page opened again", () => {
  const RUNNING = "/operations?kind=publish&state=running";
  const QUEUED = "/operations?kind=publish&state=queued";
  const op = (state: string, draftId: string = DRF) => ({ id: `opr_${state}`, kind: "publish", state, epoch: "e1", lastEvent: 1, subject: { draft: draftId, draftRevision: 3 }, createdBy: null, createdAt: "2026-12-14T08:00:00Z", result: null, error: null });
  const none = { items: [], next: undefined };
  let writes = new Writes(() => "p");
  // The poll's timer is faked, so a wait of WAIT_MS costs no real time; the settles that let a read answer stay on real time.
  beforeEach(() => {
    writes = new Writes(() => "p");
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  });
  afterEach(() => void vi.useRealTimers());
  const render = () => act(async () => void root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: reads() }, h(DraftItem, { id: DRF, page: PUBLISH_STEP }))))));
  const mount = async (state = "open") => {
    served[`/drafts/${DRF}`] = draft(state);
    served[RUNNING] ??= none;
    served[QUEUED] ??= none;
    await render();
    await act(async () => void (await new Promise((r) => realTimeout(r, 60))));
  };
  const publish = () => button("Publish")!;
  const adopt = () => button("Adopt these machines")!;
  const pause = (ms = 60) => act(async () => void (await new Promise((r) => realTimeout(r, ms))));
  // Time passes for the poll (faked), then the reads it started settle on real time.
  const later = async (ms: number) => {
    await act(async () => void (await vi.advanceTimersByTimeAsync(ms)));
    await pause();
  };

  test("with none held, both buttons are on and no sentence is shown", async () => {
    await mount();
    expect(readPaths).toContain(RUNNING);
    expect(readPaths).toContain(QUEUED);
    expect(publish().disabled).toBe(false);
    expect(adopt().disabled).toBe(false);
    expect(text("publish-waiting")).toBeUndefined();
    expect(text("handover-waiting")).toBeUndefined();
  });
  test("a running publication of this draft holds both, with the sentence", async () => {
    served[RUNNING] = { items: [op("running")], next: undefined };
    await mount();
    expect(publish().disabled).toBe(true);
    expect(adopt().disabled).toBe(true);
    expect(text("publish-waiting")).toBe(` ${PUBLICATION_UNFINISHED}`);
    expect(text("handover-waiting")).toBe(` ${PUBLICATION_UNFINISHED}`);
  });
  test("a queued one holds both too", async () => {
    served[QUEUED] = { items: [op("queued")], next: undefined };
    await mount();
    expect(publish().disabled).toBe(true);
    expect(adopt().disabled).toBe(true);
  });
  test("the list is read to its last page: the draft's publication on the second page holds both", async () => {
    served[RUNNING] = { items: [op("running", "drf_other")], next: "c1" };
    served[`${RUNNING}&cursor=c1`] = { items: [op("running")], next: undefined };
    await mount();
    expect(publish().disabled).toBe(true);
    expect(adopt().disabled).toBe(true);
  });
  test("a publication of another draft holds neither", async () => {
    served[RUNNING] = { items: [op("running", "drf_other")], next: undefined };
    served[QUEUED] = { items: [op("queued", "drf_other")], next: undefined };
    await mount();
    expect(publish().disabled).toBe(false);
    expect(adopt().disabled).toBe(false);
  });
  // The read is an extra of the page: where it cannot be read the page offers both, and the server's 409 says why a write is refused.
  test("a list that cannot be read holds neither", async () => {
    fails = (p) => p.startsWith("/operations");
    await mount();
    expect(readPaths.filter((p) => p.startsWith("/operations")).length).toBeGreaterThan(0);
    expect(publish().disabled).toBe(false);
    expect(adopt().disabled).toBe(false);
  });
  test("a later read that finds none lets both go", async () => {
    served[RUNNING] = { items: [op("running")], next: undefined };
    await mount();
    expect(publish().disabled).toBe(true);
    served[RUNNING] = none;
    againN++;
    await render();
    await pause();
    expect(publish().disabled).toBe(false);
    expect(adopt().disabled).toBe(false);
  });
  // One rule, whoever started it: while a publication write of this draft is open, and until the list has been read again once it is
  // accepted, both flows are held. The server answers a second publication of a draft revision with the first one's operation and
  // refuses every other write of the draft while one is queued or running, so a flow that came back too soon costs a 409, never a
  // second publication.
  describe("a publication this page sent holds both flows, whoever started it", () => {
    const sentPaths: string[] = [];
    let accept: (() => void) | undefined;
    // The write layer answers a publication POST when `accept` runs, 202 naming an operation.
    const sending = () => {
      sentPaths.length = 0;
      writes.client = {
        currentEpoch: "e1",
        attempt: (_method: string, path: string) => {
          sentPaths.push(path);
          return new Promise((r) => (accept = () => r({ status: 202, data: { id: "opr_queued" }, headers: new Headers({ "Bronzeward-Epoch": "e1" }) })));
        },
      } as never;
      keepETag(DRF, '"t1"', "e1");
    };
    // The page left and opened again: a new mount, a new guard, the same writes.
    const reopen = async () => {
      await act(async () => root.unmount());
      root = createRoot(box);
      await render();
      await pause();
    };
    const bothHeld = () => {
      expect(publish()?.disabled ?? true, "Publish is held").toBe(true);
      expect(adopt()?.disabled ?? true, "Adopt is held").toBe(true);
    };
    test("Publish pressed on an earlier mount", async () => {
      sending();
      await mount();
      await act(async () => void publish().click());
      await pause();
      expect(sentPaths).toContain(`/drafts/${DRF}/publications`);
      await reopen();
      bothHeld();
      expect(text("publish-waiting") ?? text("handover-waiting")).toBe(` ${PUBLICATION_UNFINISHED}`);
    });
    test("Adopt pressed on an earlier mount", async () => {
      sending();
      served["/assignments"] = { items: [] };
      await mount();
      // The machine holds an assignment, so the press goes straight to the publication; the page reads the draft again to show it.
      served[`/drafts/${DRF}`] = draft("open", [imported, { kind: "assignment", machine: "mch_a", revision: "asr_a" }]);
      againN++;
      await render();
      await pause();
      await act(async () => void adopt().click());
      await pause();
      expect(sentPaths).toContain(`/drafts/${DRF}/publications`);
      await reopen();
      bothHeld();
      // The reopened Adopt reports its own run, so Publish says the adoption holds it; Adopt says the publication does.
      expect(text("publish-waiting")).toBe(` ${PUBLISH_WAITS_FOR_ADOPT}`);
      expect(text("handover-waiting")).toBe(` ${PUBLICATION_UNFINISHED}`);
    });
    test("accepted before the list shows it: both stay held, on the mount that sent it and on a reopened one, until the list is read", async () => {
      sending();
      await mount();
      await act(async () => void publish().click());
      await pause();
      await reopen();
      // The server accepts it; the list the page read while it was in flight did not show it, and the next read does.
      served[QUEUED] = { items: [op("queued")], next: undefined };
      await act(async () => accept!());
      await pause();
      bothHeld();
      expect(readPaths.filter((p) => p === QUEUED).length).toBeGreaterThan(1);
    });
  });
  // A publication that moves from queued to running between the two reads is missed by one that reads running first.
  test("the queued list is read before the running one", async () => {
    await mount();
    expect(readPaths.indexOf(QUEUED)).toBeGreaterThanOrEqual(0);
    expect(readPaths.indexOf(QUEUED)).toBeLessThan(readPaths.indexOf(RUNNING));
  });
  test("neither button is offered before the list has answered once", async () => {
    hold.add(QUEUED);
    await mount();
    expect(button("Publish")).toBeUndefined();
    expect(button("Adopt these machines")).toBeUndefined();
    await act(async () => release_(QUEUED));
    await pause();
    expect(publish().disabled).toBe(false);
    expect(adopt().disabled).toBe(false);
  });
  // The page's own follow of a publication may fail or end early: the server's record is what ends the hold.
  test("the list is read again while a publication is recorded, and both go when the server says it ended", async () => {
    served[RUNNING] = { items: [op("running")], next: undefined };
    await mount();
    expect(publish().disabled).toBe(true);
    served[RUNNING] = none;
    await later(WAIT_MS + 400);
    expect(publish().disabled).toBe(false);
    expect(adopt().disabled).toBe(false);
  });
  // The publication may have committed: the draft is read again, and Publish waits until its entries are shown.
  test("when the server stops listing the publication, the draft is read again and Publish waits for it", async () => {
    served[RUNNING] = { items: [op("running")], next: undefined };
    await mount();
    const drafts = () => readPaths.filter((p) => p === `/drafts/${DRF}`).length;
    const before = drafts();
    served[RUNNING] = none;
    hold.add(`/drafts/${DRF}`);
    await later(WAIT_MS + 400);
    expect(drafts()).toBe(before + 1);
    expect(publish().disabled).toBe(true);
    expect(text("publish-unshown")).toBe(` ${NOT_SHOWN_YET}`);
    await act(async () => release_(`/drafts/${DRF}`));
    await pause();
    expect(publish().disabled).toBe(false);
  });
  // A read that fails says nothing of the publication: both are offered, the page asks again, and a later read that shows it gone
  // has the draft read again (it may be published by then).
  test("a poll that fails offers both, and the draft is read again once a later read shows the publication gone", async () => {
    served[RUNNING] = { items: [op("running")], next: undefined };
    await mount();
    expect(publish().disabled).toBe(true);
    const drafts = () => readPaths.filter((p) => p === `/drafts/${DRF}`).length;
    const before = drafts();
    fails = (p) => p.startsWith("/operations");
    await later(WAIT_MS + 400);
    expect(publish().disabled).toBe(false);
    expect(adopt().disabled).toBe(false);
    expect(drafts()).toBe(before);
    fails = () => false;
    served[RUNNING] = none;
    await later(WAIT_MS + 400);
    // The page's read. The comparison of each entry with what is published (and the draft read it makes) belongs to the draft page and
    // the Change step, which show the entries' changes; the Publish step shows none and makes no second read (ginsys/bronzeward#1542).
    expect(drafts()).toBe(before + 1);
  });
  // A scan that is slower than the poll must not be replaced by the next: a replaced scan never answers, so the hold would never end.
  test("the next scan starts after the last one has settled, never beside it", async () => {
    served[RUNNING] = { items: [op("running")], next: undefined };
    await mount();
    const queued = () => readPaths.filter((p) => p === QUEUED).length;
    const before = queued();
    hold.add(QUEUED);
    // The first advance starts the scan; the second runs past a second poll, which a scan arming its replacement at its start would take.
    await later(WAIT_MS + 300);
    expect(queued() - before).toBe(1);
    await later(WAIT_MS * 2);
    expect(queued() - before).toBe(1);
  });

  // Two presses before the page renders again: the panel's own `running` has not changed yet, so the guard decides.
  test("two presses of Adopt in one frame start one flow", async () => {
    await mount();
    hold.add(`/drafts/${DRF}`);
    const before = readPaths.filter((p) => p === `/drafts/${DRF}`).length;
    await act(async () => {
      adopt().click();
      adopt().click();
    });
    await pause();
    expect(readPaths.filter((p) => p === `/drafts/${DRF}`).length - before).toBe(1);
  });
  test("an Adopt pressed again after its flow ended starts a new one", async () => {
    await mount();
    const reads_ = () => readPaths.filter((p) => p === `/drafts/${DRF}`).length;
    await act(async () => void adopt().click());
    await pause(200);
    const first = reads_();
    expect(first).toBeGreaterThan(0);
    expect(adopt().disabled).toBe(false);
    await act(async () => void adopt().click());
    await pause(200);
    expect(reads_()).toBeGreaterThan(first);
  });
});

// An editor holds text the person typed; a refresh that reports the draft closed must not take it away with its leave warning.
describe("an editor with typed text when the draft closes", () => {
  const fragment = { kind: "fragment", name: "ntp", layer: "role", revision: "frv_a", head: null, base: null };
  const pause = (ms = 60) => act(async () => void (await new Promise((r) => setTimeout(r, ms))));
  const type = (el: HTMLTextAreaElement, value: string) => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  };
  // The profile and assignment editors stay too: what each adds under the entries (its headings) is still there after a close.
  const profile = { kind: "profile", name: "edge", layer: "role", revision: "prv_a", head: null, base: null };
  const assignment = { kind: "assignment", machine: "mch_a", name: null, revision: "asr_a", head: null, base: null };
  const headings = () => [...box.querySelectorAll("h2, h3")].map((e) => e.textContent);
  // The editor's own page: the address names the entry (an assignment's name is its machine), as Open's link does.
  const editorPage = (kind: "fragment" | "profile" | "assignment", name: string): DraftPage => ({ is: "entry", target: { kind, name, shared: false } });
  for (const [kind, entry, name] of [["profile", profile, "edge"], ["assignment", assignment, "mch_a"]] as const) {
    test(`the ${kind} editor stays mounted when a refresh reports the draft published`, async () => {
      served[`/drafts/${DRF}`] = draft("open", [entry]);
      served["/fragments"] = { items: [], next: undefined };
      served["/profiles"] = { items: [], next: undefined };
      served["/machines"] = { items: [], next: undefined };
      await act(async () => void root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: reads() }, h(DraftItem, { id: DRF, page: editorPage(kind, name) }))))));
      await pause();
      const opened = headings().filter((x) => x !== "Draft: onboard office");
      expect(opened.length).toBeGreaterThan(0);
      served[`/drafts/${DRF}`] = draft("published", [entry]);
      await act(async () => settledFragment(DRF, () => undefined)({ kind: "done", status: 200, data: {}, replayed: false } as never, {} as never));
      await pause();
      for (const x of opened) expect(headings()).toContain(x);
    });
  }
  for (const closed of ["published", "discarded"]) {
    test(`stays mounted, keeps its text and its leave warning when a refresh reports the draft ${closed}`, async () => {
      served[`/drafts/${DRF}`] = draft("open", [fragment]);
      served["/fragments"] = { items: [], next: undefined };
      await act(async () => void root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: reads() }, h(DraftItem, { id: DRF, page: editorPage("fragment", "ntp") }))))));
      await pause();
      const editor = box.querySelector("textarea") as HTMLTextAreaElement;
      expect(editor).not.toBeNull();
      await act(async () => type(editor, "server pool.ntp.org iburst"));
      expect(unsaved.size).toBeGreaterThan(0);
      // Another session published (or discarded) the draft: the page reads it again.
      served[`/drafts/${DRF}`] = draft(closed, [fragment]);
      await act(async () => settledFragment(DRF, () => undefined)({ kind: "done", status: 200, data: {}, replayed: false } as never, {} as never));
      await pause();
      // The editor's page carries no state line: the draft's closing is not said there, and the editor is neither replaced nor unmounted.
      expect(text("editor-closed")).toBeUndefined();
      expect(box.querySelector("textarea")).toBe(editor);
      expect((box.querySelector("textarea") as HTMLTextAreaElement).value).toBe("server pool.ntp.org iburst");
      expect(unsaved.size).toBeGreaterThan(0);
    });
  }
});

describe("the ETag a page keeps when a step opens (ginsys/bronzeward#1542)", () => {
  test("the Publish step keeps the ETag the draft was reviewed under, so a change since is refused instead of published unseen", async () => {
    keepETag(DRF, '"t1"', undefined);
    tags[`/drafts/${DRF}`] = '"t2"';
    await shownAt("open", PUBLISH_STEP);
    expect(keptETag(DRF, undefined)).toBe('"t1"');
  });
  test("the draft page and the Change step take the ETag they read, since they show what is read", async () => {
    for (const page of [DRAFT_PAGE, { is: "change" } as DraftPage]) {
      keepETag(DRF, '"t1"', undefined);
      tags[`/drafts/${DRF}`] = '"t2"';
      await shownAt("open", page);
      expect(keptETag(DRF, undefined)).toBe('"t2"');
      // A page of the app mounts for its own address: the next one starts from nothing.
      await act(async () => void root.render(null));
    }
  });
  test("the Publish step opened with no ETag kept takes the one it reads", async () => {
    tags[`/drafts/${DRF}`] = '"t2"';
    await shownAt("open", PUBLISH_STEP);
    expect(keptETag(DRF, undefined)).toBe('"t2"');
  });
});

describe("an editor's page of an open draft never shows the closed-draft warning, not even for a frame (ginsys/bronzeward#1542)", () => {
  test("the warning is not in the page at any commit while the draft's first read lands", async () => {
    const seen: string[] = [];
    const watch = new MutationObserver((records) => {
      for (const r of records) for (const n of r.addedNodes) if ((n as Element).querySelector?.('[data-testid="editor-closed"]') ?? (n as Element).getAttribute?.("data-testid") === "editor-closed") seen.push("editor-closed");
    });
    watch.observe(box, { childList: true, subtree: true });
    served["/fragments"] = { items: [], next: undefined };
    await shownAt("open", { is: "entry", target: { kind: "fragment", name: "ntp", shared: false } });
    watch.disconnect();
    expect(seen).toEqual([]);
    expect(box.querySelector('[data-testid="editor-closed"]')).toBeNull();
  });
  test("a closed draft still shows it", async () => {
    served["/fragments"] = { items: [], next: undefined };
    await shownAt("published", { is: "entry", target: { kind: "fragment", name: "ntp", shared: false } });
    expect(box.querySelector('[data-testid="editor-closed"]')).not.toBeNull();
  });
});

describe("the Publish step says nothing is left only of what was read (ginsys/bronzeward#1542)", () => {
  const NOTHING = "Nothing is left to do here.";
  test("a published draft whose release is still being read claims nothing", async () => {
    hold.add("/releases");
    await shownAt("published", PUBLISH_STEP);
    expect(box.textContent).not.toContain(NOTHING);
    release_("/releases");
  });
  test("a published draft whose release was not read claims nothing either", async () => {
    fails = (p) => p.startsWith("/releases");
    await shownAt("published", PUBLISH_STEP);
    expect(box.textContent).not.toContain(NOTHING);
  });
  test("a published draft whose release list names none says so, and no machine position was read: it claims nothing", async () => {
    served["/releases"] = { items: [], next: undefined };
    await shownAt("published", PUBLISH_STEP);
    expect(box.textContent).toContain("No release of this draft was found.");
    expect(box.textContent).not.toContain(NOTHING);
  });
  test("a published draft whose machines are all adopted says nothing is left", async () => {
    await shownAt("published", PUBLISH_STEP);
    expect(box.textContent).toContain(NOTHING);
  });
});
