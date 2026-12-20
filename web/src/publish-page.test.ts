// @vitest-environment happy-dom
// The publish panel of the draft page after a 412 (client contracts §8.3): it shows the draft's state at once, with the refusal
// still shown, and keeps no ETag, so Publish sends nothing until the person reads the draft again. No revision number is shown
// (docs/design/console-pages.md §6).

import { act, type ComponentProps, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { forgetETag, keepETag, keptETag, NO_ETAG } from "./drafts.tsx";
import { unsaved, WritesProvider } from "./forms.tsx";
import { ADOPT_WAITS_FOR_PUBLISH } from "./handover.ts";
import { type Reads, ReadsProvider } from "./list.tsx";
import { CLOSED_DRAFT, PublishDraft, PublishPanel, UNSAVED_EDITOR } from "./publish.tsx";
import { ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// What the progress reader answers for a publication this page sent: a test sets it, and the real reader is not run.
const watched = vi.hoisted(() => ({ result: undefined as unknown }));
vi.mock("./progress.ts", async (orig) => ({ ...(await orig<typeof import("./progress.ts")>()), watch: async () => watched.result }));

const DRF = "drf_k2pq3rstuvwxyz234567abcdef";

// A publication refused 412 or 409 (ginsys/bronzeward#1402), or accepted and then not read to its end.
describe("a publication refused 412", () => {
  let box: HTMLDivElement;
  let root: Root;
  beforeEach(() => {
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    box.remove();
  });

  // The page over a fake draft: `draft` is what the server holds now, `held` takes the next draft read aside until it is
  // released, and every Publish press is answered `post.status` (412 unless a test says otherwise; 202 accepts it, naming an operation).
  // `spy` mounts the panel alone, over the draft as first read, with `spy` as the callback that tells the page the draft is no longer open.
  const mount = async (imports = false, spy?: () => void) => {
    forgetETag(DRF);
    const draft = { revision: 3, etag: '"1"', state: "open", imports };
    const held: { release?: () => void; next: boolean } = { next: false };
    let draftReads = 0;
    const lives: boolean[] = [];
    const go = vi.fn();
    const ops = { listed: false };
    const reads = {
      client: {
        read: vi.fn(async (path: string) => {
          // The queued and running publications the server lists: none until a test says the server accepted one.
          if (path.startsWith("/operations?")) return { kind: "ok", data: { items: ops.listed && path.includes("state=queued") ? [{ id: "op_a", subject: { draft: DRF } }] : [] } };
          if (path !== `/drafts/${DRF}`) return { kind: "refused", status: 404, problem: null };
          draftReads++;
          const answer = { kind: "ok", data: { id: DRF, title: "Add the office labels", state: draft.state, revision: draft.revision, cluster: "cl_a", entries: [{ kind: "fragment", name: "ntp", layer: "role", revision: "frv_a", head: null, base: null }, ...(draft.imports ? [{ kind: "import-base", machine: "mch_a", revision: "ibr_a" }] : [])] }, etag: draft.etag };
          if (!held.next) return answer;
          held.next = false;
          await new Promise<void>((r) => (held.release = r));
          return answer;
        }),
      },
      // What the shell is told of each read: the real one acts on a read (the offline banner) only while it is live.
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (lives.push(live()), live() && set(res), true),
      undropped: () => () => true,
      view: "", again: 0, regained: 0, go, failure: () => null,
    } as unknown as Reads;
    const writes = new Writes(() => "p");
    writes.client = { currentEpoch: "e0" } as unknown as Writes["client"];
    const sent: (string | undefined)[] = [];
    const post: { release?: () => void; next: boolean; status: number; data: unknown } = { next: false, status: 412, data: { id: "op_a" } };
    vi.spyOn(writes, "submit").mockImplementation(async (w) => {
      sent.push(w.spec.ifMatch);
      if (post.next) {
        post.next = false;
        // As the real submit does at its start: a write in flight is one of the shared writes, which a page opened again can read.
        (writes as unknown as { all: Set<typeof w> }).all.add(w);
        await new Promise<void>((r) => (post.release = r));
      }
      w.outcome = post.status === 202
        ? { kind: "done", status: 202, data: post.data, replayed: false }
        : { kind: "refused", status: post.status, problem: null, replayed: false };
      w.spec.settled?.(w.outcome, w);
      return w.outcome;
    });
    const settle = () => act(async () => void (await new Promise((r) => setTimeout(r, 40))));
    const click = (label: string) => act(async () => void [...box.querySelectorAll("button")].find((b) => b.textContent === label)!.click());
    // The shell's refresh reads the page's data again, with no write of the page's own: a new `again` under the same tree.
    let again = 0;
    const tree = () => h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: { ...reads, again } as Reads }, spy === undefined ? h(PublishDraft, { query: `draft=${DRF}` }) : h(PublishPanel, { draft: { id: DRF, title: "Add the office labels", state: "open", revision: 3, cluster: "cl_a", entries: [{ kind: "fragment", name: "ntp", layer: "role", revision: "frv_a", head: null, base: null }] } as unknown as ComponentProps<typeof PublishPanel>["draft"], primary: true, shown: true, seeChange: () => {}, started: () => {}, published: spy }))));
    await act(async () => root.render(tree()));
    if (spy !== undefined) keepETag(DRF, draft.etag, "e0");
    await settle();
    const refresh = async () => {
      again++;
      await act(async () => root.render(tree()));
      await settle();
    };
    // The step left and opened again: a new mount, with a new guard, over the same writes.
    const remount = async () => {
      await act(async () => root.unmount());
      root = createRoot(box);
      await act(async () => root.render(tree()));
      await settle();
    };
    // What the real Writes does as a write settles: tell the pages that read it.
    const notify = () => (writes as unknown as { changed(): void }).changed();
    return { draft, held, post, sent, settle, click, lives, go, refresh, remount, ops, notify, reads: () => draftReads };
  };

  test("shows the draft's state without a press, keeps the refusal and no ETag, shows no revision, and Publish then sends nothing", async () => {
    const p = await mount();
    expect(keptETag(DRF, "e0")).toBe('"1"');
    // Another author saved the draft; the first press meets the refusal.
    p.draft.revision = 5;
    p.draft.etag = '"2"';
    const before = p.reads();
    await p.click("Publish");
    await p.settle();
    expect(p.sent).toEqual(['"1"']);
    expect(p.reads()).toBe(before + 1);
    const text = box.textContent!;
    expect(text).toContain("Not published: someone changed this draft since this page read it.");
    expect(text).toContain("The draft is now: Open, not published.");
    expect(text).not.toMatch(/revision [0-9]/);
    // The re-read kept no ETag: Publish sends nothing, and the page says to read the draft again.
    expect(keptETag(DRF, "e0")).toBeUndefined();
    await p.click("Publish");
    await p.settle();
    expect(p.sent).toEqual(['"1"']);
    expect(box.querySelector('[data-testid="no-etag"]')!.textContent).toContain(NO_ETAG);
  });

  test("Publish sends nothing while the editor holds unsaved text, and says so", async () => {
    const p = await mount();
    unsaved.add("fragment ntp");
    try {
      await p.click("Publish");
      await p.settle();
      expect(p.sent).toEqual([]);
      expect(box.textContent).toContain(UNSAVED_EDITOR);
    } finally {
      unsaved.clear();
    }
    await p.click("Publish");
    await p.settle();
    expect(p.sent).toEqual(['"1"']);
  });

  test("the panel stays from the press on, also when a re-read reports the draft published before the operation was seen", async () => {
    const p = await mount();
    await p.click("Publish");
    await p.settle();
    expect(box.querySelector('section[aria-label="Publish this draft"]')).not.toBeNull();
    p.draft.state = "published";
    p.draft.etag = '"2"';
    await p.refresh();
    expect(box.textContent).toContain("Published");
    expect(box.querySelector('section[aria-label="Publish this draft"]')).not.toBeNull();
    // It stays for its answer, but a closed draft takes no further publication.
    const publish = [...box.querySelectorAll("button")].find((b) => b.textContent === "Publish")!;
    expect(publish.disabled).toBe(true);
    expect(box.querySelector('[data-testid="publish-closed"]')!.textContent).toBe(` ${CLOSED_DRAFT}`);
  });

  test("Read the draft again opens the draft's page and takes no ETag here: Publish sends under the one that page kept", async () => {
    const p = await mount();
    p.draft.etag = '"2"';
    await p.click("Publish");
    await p.settle();
    await p.click("Read the draft again");
    await p.settle();
    // This step shows none of the entries, so the newer draft is read where they are listed (ginsys/bronzeward#1542).
    // The draft's page lists every entry, an imported configuration too, which the Change step leaves out.
    expect(p.go).toHaveBeenCalledWith(`/drafts/${DRF}`);
    expect(keptETag(DRF, "e0")).toBeUndefined();
    // The draft's page keeps its own read's ETag; Publish, opened again, sends under it.
    keepETag(DRF, '"2"', "e0");
    await p.click("Publish");
    await p.settle();
    expect(p.sent).toEqual(['"1"', '"2"']);
  });

  test("a read still pending when a newer refusal is answered cannot overwrite it", async () => {
    const p = await mount();
    // The first refusal's read is slow, and says the draft is open.
    p.draft.etag = '"2"';
    p.held.next = true;
    await p.click("Publish");
    await p.settle();
    expect(box.textContent).not.toContain("The draft is now");
    // The person reads the draft again (the draft's page keeps its read's ETag), then publishes again: the second refusal's read
    // answers at once, with another state.
    p.draft.etag = '"3"';
    await p.click("Read the draft again");
    await p.settle();
    keepETag(DRF, '"3"', "e0");
    p.draft.state = "published";
    await p.click("Publish");
    await p.settle();
    expect(box.textContent).toContain("The draft is now: Published.");
    // The slow read answers last, with the older state.
    p.draft.state = "open";
    await act(async () => p.held.release!());
    await p.settle();
    expect(box.textContent).toContain("The draft is now: Published.");
    expect(box.textContent).not.toContain("The draft is now: Open");
    // The shell was told the slow read is not live, so it cannot touch the connection state either.
    expect(p.lives.at(-1)).toBe(false);
  });

  test("a publication still being sent when the step is left holds Publish when the step is opened again", async () => {
    const p = await mount(true);
    p.post.next = true;
    await p.click("Publish");
    await p.settle();
    expect(p.sent).toEqual(['"1"']);
    await p.remount();
    const publish = [...box.querySelectorAll("button")].find((b) => b.textContent === "Publish");
    expect(publish === undefined || publish.disabled).toBe(true);
    expect(box.textContent).toContain("A publication of this draft has not finished.");
    await p.click("Publish");
    await p.settle();
    expect(p.sent).toEqual(['"1"']);
    // Adopt, which publishes too, waits on the same write.
    const adopt = [...box.querySelectorAll("button")].find((b) => b.textContent === "Adopt these machines");
    expect(adopt === undefined || adopt.disabled).toBe(true);
    // The server accepts it: the write settles and leaves the shared writes before the list is read again. The hold does not end
    // there: the list is read again, shows the queued publication, and holds both flows to its end.
    p.post.status = 202;
    p.ops.listed = true;
    await act(async () => p.post.release!());
    await act(async () => p.notify());
    await p.settle();
    const after = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label);
    expect(after("Publish") === undefined || after("Publish")!.disabled).toBe(true);
    expect(after("Adopt these machines") === undefined || after("Adopt these machines")!.disabled).toBe(true);
    expect(box.textContent).toContain("A publication of this draft has not finished.");
  });

  test("a read answered after the page is gone is not live", async () => {
    const p = await mount();
    p.held.next = true;
    await p.click("Publish");
    await p.settle();
    const before = p.lives.length;
    await act(async () => root.unmount());
    await act(async () => p.held.release!());
    await p.settle();
    expect(p.lives.slice(before)).toEqual([false]);
    root = createRoot(box);
  });

  test("a 412 answered after the page is gone starts no read", async () => {
    const p = await mount();
    p.post.next = true;
    await p.click("Publish");
    await p.settle();
    const reads = p.reads();
    const before = p.lives.length;
    await act(async () => root.unmount());
    await act(async () => p.post.release!());
    await p.settle();
    expect(p.reads()).toBe(reads);
    expect(p.lives.length).toBe(before);
    root = createRoot(box);
  });

  // A publication that ended between the page's reads leaves the draft shown open; the server then refuses Publish with 409
  // ("the draft is published"), before it looks at If-Match. The page reads the draft again and shows it published.
  test("a 409 reads the draft again, keeps no ETag and shows the draft published", async () => {
    const p = await mount();
    p.post.status = 409;
    p.draft.state = "published";
    p.draft.etag = '"2"';
    const before = p.reads();
    await p.click("Publish");
    await p.settle();
    expect(p.sent).toEqual(['"1"']);
    expect(p.reads()).toBe(before + 1);
    expect(box.textContent).toContain("Published");
    expect(keptETag(DRF, "e0")).toBeUndefined();
    const publish = [...box.querySelectorAll("button")].find((b) => b.textContent === "Publish")!;
    expect(publish.disabled).toBe(true);
    expect(box.querySelector('[data-testid="publish-closed"]')!.textContent).toBe(` ${CLOSED_DRAFT}`);
  });

  test("a 409 for another state (discarded) reads the draft again too", async () => {
    const p = await mount();
    p.post.status = 409;
    p.draft.state = "discarded";
    const before = p.reads();
    await p.click("Publish");
    await p.settle();
    expect(p.reads()).toBe(before + 1);
    expect(box.textContent).toContain("Discarded");
  });

  // The panel alone, with a spy for the callback that makes the page read the draft again: it is called once for a 409 answered
  // while the panel is shown, and never for one answered after the panel is gone.
  test("a 409 tells the page the draft is no longer open, once", async () => {
    const published = vi.fn();
    const p = await mount(false, published);
    p.post.status = 409;
    await p.click("Publish");
    await p.settle();
    expect(published).toHaveBeenCalledTimes(1);
  });

  test("a 409 answered after the page is gone tells the page nothing", async () => {
    const published = vi.fn();
    const p = await mount(false, published);
    p.post.status = 409;
    p.post.next = true;
    await p.click("Publish");
    await p.settle();
    await act(async () => root.unmount());
    await act(async () => p.post.release!());
    await p.settle();
    expect(published).not.toHaveBeenCalled();
    expect(keptETag(DRF, "e0")).toBeUndefined();
    root = createRoot(box);
  });

  // The server holds Publish by its own record while an operation runs (the page's list read), and answers a press with that
  // same operation, or with 409 once it ended published: a press after an unknown end does no harm, so the page offers it.
  const publishButton = () => [...box.querySelectorAll("button")].find((b) => b.textContent === "Publish")!;

  test("Publish is offered again when the progress of an accepted publication could not be read", async () => {
    const p = await mount();
    p.post.status = 202;
    // The operation read was refused: no connectivity fault, so only the publication lock decides the button.
    watched.result = { kind: "failed", res: { kind: "refused", status: 500, problem: null } };
    await p.click("Publish");
    await p.settle();
    expect(box.querySelector('[data-testid="ended"]')).not.toBeNull();
    expect(publishButton().disabled).toBe(false);
  });

  // The press after an unread end is answered with the same operation, still running: both buttons are held again until it is read.
  test("a press after an unread end that meets the same operation holds Publish and Adopt again", async () => {
    const p = await mount(true);
    p.post.status = 202;
    watched.result = { kind: "failed", res: { kind: "refused", status: 500, problem: null } };
    await p.click("Publish");
    await p.settle();
    expect(publishButton().disabled).toBe(false);
    watched.result = new Promise(() => {});
    await p.click("Publish");
    await p.settle();
    expect(p.sent).toHaveLength(2);
    expect(publishButton().disabled).toBe(true);
    const adopt = [...box.querySelectorAll("button")].find((b) => b.textContent === "Adopt these machines")!;
    expect(adopt.disabled).toBe(true);
  });

  test("Publish is offered again when the end was read under another epoch and is not established", async () => {
    const p = await mount();
    p.post.status = 202;
    watched.result = { kind: "ended", operation: { id: "op_a", state: "succeeded" }, epoch: "e9" };
    await p.click("Publish");
    await p.settle();
    expect(box.textContent).toContain("not established");
    expect(publishButton().disabled).toBe(false);
  });

  // A publication accepted without naming its operation cannot be followed, so it is never known to have ended: Publish stays
  // locked, and Adopt, which writes under the same ETag, stays held with it.
  test("a publication accepted without naming its operation keeps Adopt held", async () => {
    const p = await mount(true);
    p.post.status = 202;
    p.post.data = {};
    await p.click("Publish");
    await p.settle();
    expect(box.querySelector('[data-testid="no-operation"]')).not.toBeNull();
    expect(publishButton().disabled).toBe(true);
    const adopt = [...box.querySelectorAll("button")].find((b) => b.textContent === "Adopt these machines")!;
    expect(adopt.disabled).toBe(true);
    expect(box.querySelector('[data-testid="handover-waiting"]')!.textContent).toContain(ADOPT_WAITS_FOR_PUBLISH);
  });

  test("Publish stays held while the accepted publication's progress is still being read", async () => {
    const p = await mount();
    p.post.status = 202;
    watched.result = new Promise(() => {});
    await p.click("Publish");
    await p.settle();
    expect(publishButton().disabled).toBe(true);
  });
});
