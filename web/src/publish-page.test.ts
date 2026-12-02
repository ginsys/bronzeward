// @vitest-environment happy-dom
// The publish panel of the draft page after a 412 (client contracts §8.3): it shows the draft's state at once, with the refusal
// still shown, and keeps no ETag, so Publish sends nothing until the person reads the draft again. No revision number is shown
// (docs/design/console-pages.md §6).

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { forgetETag, keptETag, NO_ETAG } from "./drafts.tsx";
import { unsaved, WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { CLOSED_DRAFT, PublishDraft, UNSAVED_EDITOR } from "./publish.tsx";
import { ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const DRF = "drf_k2pq3rstuvwxyz234567abcdef";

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
  // released, and every Publish press is answered 412.
  const mount = async () => {
    forgetETag(DRF);
    const draft = { revision: 3, etag: '"1"', state: "open" };
    const held: { release?: () => void; next: boolean } = { next: false };
    let draftReads = 0;
    const lives: boolean[] = [];
    const reads = {
      client: {
        read: vi.fn(async (path: string) => {
          if (path !== `/drafts/${DRF}`) return { kind: "refused", status: 404, problem: null };
          draftReads++;
          const answer = { kind: "ok", data: { id: DRF, title: "Add the office labels", state: draft.state, revision: draft.revision, cluster: "cl_a", entries: [{ kind: "fragment", name: "ntp", layer: "role", revision: "frv_a", head: null, base: null }] }, etag: draft.etag };
          if (!held.next) return answer;
          held.next = false;
          await new Promise<void>((r) => (held.release = r));
          return answer;
        }),
      },
      // What the shell is told of each read: the real one acts on a read (the offline banner) only while it is live.
      settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (lives.push(live()), live() && set(res), true),
      undropped: () => () => true,
      view: "", again: 0, regained: 0, go: () => {}, failure: () => null,
    } as unknown as Reads;
    const writes = new Writes(() => "p");
    writes.client = { currentEpoch: "e0" } as unknown as Writes["client"];
    const sent: (string | undefined)[] = [];
    const post: { release?: () => void; next: boolean } = { next: false };
    vi.spyOn(writes, "submit").mockImplementation(async (w) => {
      sent.push(w.spec.ifMatch);
      if (post.next) {
        post.next = false;
        await new Promise<void>((r) => (post.release = r));
      }
      w.outcome = { kind: "refused", status: 412, problem: null, replayed: false };
      w.spec.settled?.(w.outcome, w);
      return w.outcome;
    });
    const settle = () => act(async () => void (await new Promise((r) => setTimeout(r, 40))));
    const click = (label: string) => act(async () => void [...box.querySelectorAll("button")].find((b) => b.textContent === label)!.click());
    await act(async () =>
      root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["viewer", "author", "publisher", "warden"], offline: false } }, h(ReadsProvider, { value: reads }, h(PublishDraft, { query: `draft=${DRF}` }))))),
    );
    await settle();
    return { draft, held, post, sent, settle, click, lives, reads: () => draftReads };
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
    await p.click("Read the draft again");
    await p.settle();
    expect(box.textContent).toContain("Published");
    expect(box.querySelector('section[aria-label="Publish this draft"]')).not.toBeNull();
    // It stays for its answer, but a closed draft takes no further publication.
    const publish = [...box.querySelectorAll("button")].find((b) => b.textContent === "Publish")!;
    expect(publish.disabled).toBe(true);
    expect(box.querySelector('[data-testid="publish-closed"]')!.textContent).toBe(` ${CLOSED_DRAFT}`);
  });

  test("Read the draft again keeps the new ETag, so Publish sends under it", async () => {
    const p = await mount();
    p.draft.etag = '"2"';
    await p.click("Publish");
    await p.settle();
    await p.click("Read the draft again");
    await p.settle();
    expect(keptETag(DRF, "e0")).toBe('"2"');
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
    // The person reads the draft again, then publishes again: the second refusal's read answers at once, with another state.
    p.draft.etag = '"3"';
    await p.click("Read the draft again");
    await p.settle();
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
});
