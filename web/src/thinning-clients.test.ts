// @vitest-environment happy-dom
// The clients of thinning an import base (persistence and API §3.2.2, ginsys/bronzeward#1374): the draft page says, before the press,
// that the configuration an entry was thinned from is no longer the one applied; the imported configuration page lets a warden choose
// what to remove, from the keys and never a value, and one press writes it into a draft; a refused publication or path is said in words.

import { act, createElement as h, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { DraftItem, forgetETag, keepETag } from "./drafts.tsx";
import { WritesProvider } from "./forms.tsx";
import { REVIEW_FIRST } from "./imports.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { sentence, staleWords, wordsOfCode } from "./problems.tsx";
import { type Role, ShellContext } from "./shell.tsx";
import { ThinImport, THIN_NOT_SERVED, THIN_NOTHING_APPLIED, THIN_ONLY_APPLIED } from "./thin.tsx";
import { THINNED_ENTRY, THINNED_MOVED, THINNED_NOT_READ } from "./thinned.ts";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const MCH = "mch_b";
const ROOT = "ibr_root";
const THIN = "ibr_thin";
const OLD = "ibr_old";
const entry = { kind: "import-base", machine: MCH, revision: THIN };
const machine = (applied: string | null) => ({ id: MCH, cluster: "cl_a", name: "cp1", role: "controlplane", talosEndpoint: "10.0.0.9", applied: applied === null ? null : { release: "rel_a", source: "adoption", importBase: applied } });
const summary = (id: string, parent?: string | null) => ({ id, machine: MCH, author: "idn_a", createdAt: "2026-12-10T09:30:00Z", documentBytes: 10, references: 0, embedded: 0, hidden: null, ...(parent !== undefined && { parent }) });

let root: Root;
let box: HTMLElement;
let served: Record<string, unknown>;
const reads = (): Reads => ({
  client: {
    read: async (path: string) => {
      const bare = path.split("?")[0]!;
      if (bare in served) return { kind: "ok", data: served[bare], etag: '"3-t"' };
      if (["/fragments", "/profiles", "/assignments", "/machines", "/clusters"].includes(bare) || bare.endsWith("/adoptions") || bare.endsWith("/reach")) return { kind: "ok", data: { items: [], next: undefined } };
      return { kind: "refused", status: 404, problem: null };
    },
  },
  settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => {
    if (live()) set(res);
    return false;
  },
  undropped: () => () => true,
  view: "v", again: 0, regained: 0, go: () => {}, failure: () => "FAILED",
}) as unknown as Reads;
const mount = (page: ReactNode, writes = new Writes(() => "p"), roles: Role[] = ["viewer", "author", "publisher", "warden"]) =>
  act(async () => void root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles, offline: false } }, h(ReadsProvider, { value: reads() }, page)))));
const settled = () => act(async () => void (await new Promise((r) => setTimeout(r, 30))));
const text = (e: Element | null | undefined) => e?.textContent ?? "";

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  served = {};
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

describe("the draft page, before the press", () => {
  const open = async () => {
    served[`/drafts/${DRF}`] = { id: DRF, title: "t", state: "open", revision: 3, cluster: "cl_a", entries: [entry] };
    await mount(h(DraftItem, { id: DRF }));
    await settled();
  };
  const row = () => [...box.querySelectorAll("tbody tr")].find((r) => text(r).includes("Imported configuration"))!;

  test("an entry thinned from a configuration that is no longer the applied one says so, and shows no identifier", async () => {
    served[`/import-base-revisions/${THIN}`] = summary(THIN, OLD);
    served[`/machines/${MCH}`] = machine(ROOT);
    await open();
    expect(text(row().querySelector('[data-testid="thinned-moved"]'))).toBe(THINNED_MOVED);
    expect(text(row())).not.toMatch(/ibr_|mch_/);
  });

  test("a machine with nothing applied now is the same case", async () => {
    served[`/import-base-revisions/${THIN}`] = summary(THIN, OLD);
    served[`/machines/${MCH}`] = machine(null);
    await open();
    expect(row().querySelector('[data-testid="thinned-moved"]')).not.toBeNull();
  });

  test("an entry thinned from the applied one says it is a thinner configuration, and no notice (control)", async () => {
    served[`/import-base-revisions/${THIN}`] = summary(THIN, ROOT);
    served[`/machines/${MCH}`] = machine(ROOT);
    await open();
    expect(text(row())).toContain(THINNED_ENTRY);
    expect(row().querySelector('[data-testid="thinned-moved"]')).toBeNull();
  });

  test("an entry an import wrote, and one whose parent the caller may not read, say nothing of thinning (control)", async () => {
    for (const parent of [null, undefined]) {
      served[`/import-base-revisions/${THIN}`] = summary(THIN, parent);
      served[`/machines/${MCH}`] = machine(ROOT);
      await open();
      expect(row().querySelector('[data-testid="thinned-moved"]'), String(parent)).toBeNull();
      expect(text(row())).not.toContain(THINNED_ENTRY);
      expect(text(row())).toContain("nothing");
    }
  });

  test("a draft that is no longer open carries no notice: its entry is history (control for the open one)", async () => {
    served[`/import-base-revisions/${THIN}`] = summary(THIN, OLD);
    served[`/machines/${MCH}`] = machine(ROOT);
    served[`/drafts/${DRF}`] = { id: DRF, title: "t", state: "published", revision: 3, cluster: "cl_a", entries: [entry] };
    await mount(h(DraftItem, { id: DRF }));
    await settled();
    expect(box.querySelector('[data-testid="thinned-moved"]')).toBeNull();
    expect(text(box)).toContain(THINNED_ENTRY);
  });

  test("a revision the caller may not read says nothing on its row: an ordinary draft carries no note", async () => {
    served[`/machines/${MCH}`] = machine(ROOT);
    await open();
    expect(text(row())).toContain("nothing");
    expect(text(row())).not.toContain(THINNED_NOT_READ);
    expect(row().querySelector('[data-testid="thinned-moved"]')).toBeNull();
  });

  test("a machine that could not be read is not read as current", async () => {
    served[`/import-base-revisions/${THIN}`] = summary(THIN, ROOT);
    await open();
    expect(text(row())).toContain(THINNED_NOT_READ);
    expect(text(row())).not.toContain(THINNED_ENTRY);
  });
});

describe("the thinning panel on the imported configuration page", () => {
  const TEXT = "machine:\n  token: !bwref talos/token\n  network:\n    hostname: cp1\n  time: {}\ncluster:\n  name: orchard\n---\nkind: Extra\nname: example\n";
  let submit: ReturnType<typeof vi.spyOn>;
  const show = async (applied: string | null, roles?: Role[], id = ROOT, revision: number | null = 37) => {
    if (revision !== null) served["/server"] = { version: "t", apiRevision: revision, startMode: "normal" };
    served[`/machines/${MCH}`] = machine(applied);
    served["/drafts"] = { items: [{ id: DRF, title: "t", state: "open", revision: 3, cluster: "cl_a", entries: [] }, { id: "drf_other", title: "o", state: "open", revision: 1, cluster: "cl_other", entries: [] }] };
    served[`/drafts/${DRF}`] = { id: DRF, title: "t", state: "open", revision: 3, cluster: "cl_a", entries: [] };
    const writes = new Writes(() => "p");
    submit = vi.spyOn(writes, "submit").mockImplementation(async () => ({ kind: "unknown" }) as never);
    forgetETag(DRF);
    await mount(h(ThinImport, { id, machine: MCH, text: TEXT }), writes, roles);
    await settled();
  };
  const panel = () => box.querySelector('section[aria-label="Thin this configuration"]');
  const boxFor = (label: string) => [...box.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')].find((i) => text(i.closest("label")).includes(label));
  const click = (el: Element | null | undefined) => act(async () => void (el as HTMLElement).click());

  test("it lists documents and keys by name, never a value, and a key holding a secret reference has no choice", async () => {
    await show(ROOT);
    expect(panel()).not.toBeNull();
    expect(text(panel())).toContain("Document 1");
    expect(text(panel())).not.toMatch(/orchard|cp1|talos\/token/);
    const tree = box.querySelector('[data-testid="thin-places"]')!;
    // Documents are open to their keys on request; the first key level is there once the document is opened.
    await act(async () => void ((tree.querySelector("details") as HTMLDetailsElement).open = true));
    await act(async () => void tree.querySelector("details")!.dispatchEvent(new Event("toggle")));
    expect(boxFor("machine")).toBeUndefined();
    expect(text(tree)).toContain("holds a secret reference, stays");
    expect(boxFor("cluster")).not.toBeUndefined();
  });

  test("one press sends the chosen places under the draft's ETag, to the draft chosen, and nothing before it", async () => {
    await show(ROOT);
    await click(boxFor("Document 2"));
    // The picks are listed in words, never as a path.
    expect(text(box.querySelector('[data-testid="thin-picks"]'))).toBe("Document 2");
    expect(text(box.querySelector('[data-testid="thin-count"]'))).toBe("1 place chosen.");
    expect(submit).not.toHaveBeenCalled();
    const select = box.querySelector<HTMLSelectElement>('select[name="draft"]')!;
    // Only the open drafts of the machine's cluster are offered.
    expect([...select.options].map((o) => o.value).filter((v) => v !== "")).toEqual([DRF]);
    await act(async () => void ((select.value = DRF), select.dispatchEvent(new Event("change", { bubbles: true }))));
    await act(async () => void box.querySelector("form")!.requestSubmit());
    await settled();
    expect(submit).toHaveBeenCalledTimes(1);
    const spec = (submit.mock.calls[0]![0] as { spec: Record<string, unknown> }).spec;
    expect(spec).toMatchObject({ method: "PUT", path: `/drafts/${DRF}/import-bases/${MCH}`, body: { remove: ["doc[1]"] }, ifMatch: '"3-t"', resource: `/drafts/${DRF}` });
  });

  test("nothing chosen sends nothing and says so", async () => {
    await show(ROOT);
    const select = box.querySelector<HTMLSelectElement>('select[name="draft"]')!;
    await act(async () => void ((select.value = DRF), select.dispatchEvent(new Event("change", { bubbles: true }))));
    await act(async () => void box.querySelector("form")!.requestSubmit());
    await settled();
    expect(submit).not.toHaveBeenCalled();
    expect(text(box.querySelector('[data-testid="thin-note"]'))).toContain("at least one");
  });

  test("a configuration that is not the applied one is not thinned from here, and the page says why", async () => {
    await show("ibr_other");
    expect(text(box.querySelector('[data-testid="thin-not-applied"]'))).toContain(THIN_ONLY_APPLIED);
    expect(box.querySelector("form")).toBeNull();
  });

  test("a machine that was read and has nothing applied says so, and is not called unread", async () => {
    await show(null);
    expect(text(box.querySelector('[data-testid="thin-not-applied"]'))).toContain(THIN_NOTHING_APPLIED);
    expect(box.querySelector('[data-testid="thin-unread"]')).toBeNull();
  });

  test("a server below revision 37 does not serve thinning: the panel says so and offers no write (control: 37 offers it)", async () => {
    await show(ROOT, undefined, ROOT, 36);
    expect(text(box.querySelector('[data-testid="thin-not-served"]'))).toBe(THIN_NOT_SERVED);
    expect(box.querySelector("form")).toBeNull();
    await act(async () => root.unmount());
    root = createRoot(box);
    await show(ROOT, undefined, ROOT, 37);
    expect(box.querySelector('[data-testid="thin-not-served"]')).toBeNull();
    expect(box.querySelector("form")).not.toBeNull();
  });

  test("a server that was not read shows no panel", async () => {
    await show(ROOT, undefined, ROOT, null);
    expect(panel()).toBeNull();
  });

  test("after a 412 the next press sends nothing and says to review the draft first; another tag read releases it", async () => {
    await show(ROOT);
    await click(boxFor("Document 2"));
    const press = async () => {
      const select = box.querySelector<HTMLSelectElement>('select[name="draft"]')!;
      await act(async () => void ((select.value = DRF), select.dispatchEvent(new Event("change", { bubbles: true }))));
      await act(async () => void box.querySelector("form")!.requestSubmit());
      await settled();
    };
    await press();
    expect(submit).toHaveBeenCalledTimes(1);
    const sent = submit.mock.calls[0]![0] as { spec: { ifMatch: string; settled: (o: unknown, w: unknown) => void } };
    // The server answers that the draft moved on: the tag that was sent is refused.
    sent.spec.settled({ kind: "refused", status: 412, problem: null }, { epoch: undefined });
    await press();
    expect(submit).toHaveBeenCalledTimes(1);
    expect(text(box.querySelector('[data-testid="thin-note"]'))).toBe(REVIEW_FIRST);
    // The draft's page reads it again and keeps another tag: the next press is sent under it.
    keepETag(DRF, '"4-t"', undefined);
    await press();
    expect(submit).toHaveBeenCalledTimes(2);
    expect((submit.mock.calls[1]![0] as { spec: { ifMatch: string } }).spec.ifMatch).toBe('"4-t"');
  });

  test("nobody below warden is shown the panel", async () => {
    await show(ROOT, ["viewer", "author", "publisher"]);
    expect(panel()).toBeNull();
  });
});

describe("what a refused publication or path says", () => {
  const stale = { conflicts: [{ machine: "mch_b", parent: OLD, root: ROOT }] };

  test("a publication refused for a moved parent says it in words, with no identifier", () => {
    const w = staleWords(stale)!;
    expect(w.what).toContain("no longer the one applied");
    expect(w.next).toContain("thin it again");
    expect(`${w.what} ${w.next}`).not.toMatch(/ibr_|mch_/);
  });

  test("it is told after another conflict's step, and a conflict of another kind says nothing of thinning (control)", () => {
    const both = staleWords({ conflicts: [{ head: "frg_a", expected: 1, actual: 2 }, ...stale.conflicts] })!;
    expect(both.what).toContain("Another publication changed");
    expect(both.what).toContain("thinned from");
    // The thinning is told for the draft that is published, never as a step before the other conflict's.
    expect(both.next).toContain("In the draft you publish, also thin");
    expect(staleWords({ conflicts: [{ head: "frg_a", expected: 1, actual: 2 }] })!.what).not.toContain("thinned");
  });

  test("a refused place is said with no path, and a machine with nothing applied is told what to do", () => {
    const w = wordsOfCode("validation-failed", "import-base")!;
    expect(w.what).toContain("cannot be removed");
    expect(w.next).toContain("Choose again");
    expect(wordsOfCode("conflict", "no-applied")!.what).toContain("Nothing has been applied");
    expect(sentence({ type: "urn:bronzeward:problem:validation-failed", title: "Validation failed", status: 422, instance: "r", rule: "import-base", path: "doc[0]/machine/token" } as never)).not.toContain("doc[0]");
  });
});

// Keep the kept-ETag helpers in the import list: the panel relies on them.
void keepETag;
