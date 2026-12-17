// @vitest-environment happy-dom
// The draft page lists the profile pins its fragment proposals leave behind and moves one in one press (ginsys/bronzeward#1444):
// a mounted panel with a fake client: what it shows, what each press sends, and what it leaves out.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { forgetETag, keepETag } from "./drafts.tsx";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { ShellContext } from "./shell.tsx";
import { PINS_UNCHECKED, StalePins } from "./stale-pins.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const MCH = "mch_k2pq3rstuvwxyz234567abcdef";
const fragment = { kind: "fragment", name: "s3-handover", head: "frv_3", base: 1, revision: "frv_4", number: 4 };
const draftOf = (entries: unknown[] = [fragment]) => ({ id: DRF, cluster: "cl_a", title: "t", state: "open", revision: 3, entries }) as never;
const frv = (id: string, name: string, number: number) => ({ id, number, cluster: "cl_a", name, layer: "global", document: "a: b\n", declarations: { references: {}, embedded: [] }, author: "idn_a", createdAt: "2026-11-02T00:00:00Z" });
const prv = (id: string, name: string, fragments: string[]) => ({ id, number: 2, cluster: "cl_a", name, fragments, author: "idn_a", createdAt: "2026-11-02T00:00:00Z" });
/** No revision identifier is text a person reads. */
const IDENTIFIER = /\b(frv|prv|asr|frg|prf|mch|drf)_/;
const PLAIN = "Profile workers pins revision 3 of the fragment s3-handover. This draft saves revision 4, so Publish is refused until the pin moves.";
const COVERED = "Profile workers pins revision 3 of the fragment s3-handover. This draft saves revision 4, so Publish is refused while a machine this release covers selects the profile.";

describe("the pins this draft leaves behind", () => {
  let box: HTMLDivElement;
  let root: Root;
  let writes: Writes;
  let submit: ReturnType<typeof vi.spyOn>;
  let answers: Record<string, unknown>;
  let failing: Set<string>;
  const read = vi.fn(async (path: string) => (!failing.has(path) && Object.hasOwn(answers, path) ? { kind: "ok", data: answers[path] } : { kind: "refused", status: failing.has(path) ? 500 : 404, problem: null }));
  const reads = { client: { read }, settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true), undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => null } as unknown as Reads;

  beforeEach(() => {
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
    writes = new Writes(() => "p");
    submit = vi.spyOn(writes, "submit").mockImplementation(async () => ({ kind: "unknown" }) as never);
    failing = new Set();
    answers = {
      "/profiles": { items: [{ id: "prf_w", name: "workers", cluster: "cl_a", scope: "cluster", revision: "prv_w", headRevision: 2 }, { id: "prf_u", name: "unused", cluster: "cl_a", scope: "cluster", revision: "prv_u", headRevision: 1 }, { id: "prf_l", name: "workers", cluster: null, scope: "library", revision: "prv_l", headRevision: 1 }] },
      "/assignments": { items: [{ id: "asg_a", cluster: "cl_a", machine: MCH, revision: "asr_1", headRevision: 1 }] },
      "/assignment-revisions/asr_1": { id: "asr_1", number: 1, cluster: "cl_a", machine: MCH, profiles: ["workers"], fragments: {}, author: "idn_a", createdAt: "2026-11-02T00:00:00Z" },
      "/profile-revisions/prv_w": prv("prv_w", "workers", ["frv_o", "frv_3"]),
      "/profile-revisions/prv_u": prv("prv_u", "unused", ["frv_3"]),
      "/profile-revisions/prv_d": prv("prv_d", "workers", ["frv_3", "frv_o"]),
      "/fragment-revisions/frv_3": frv("frv_3", "s3-handover", 3),
      "/fragment-revisions/frv_4": frv("frv_4", "s3-handover", 4),
      "/fragment-revisions/frv_o": frv("frv_o", "other", 1),
    };
    forgetETag(DRF);
    keepETag(DRF, '"5-t"', undefined);
    read.mockClear();
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    box.remove();
  });

  const mount = (draft = draftOf(), waiting?: string) =>
    act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["author"], offline: false } }, h(ReadsProvider, { value: reads }, h(StalePins, { draft, seeChange: () => {}, ...(waiting !== undefined && { waiting }) }))))));
  const settled = () => act(async () => void (await new Promise((r) => setTimeout(r, 20))));
  const shown = async (draft?: unknown, waiting?: string) => {
    await mount(draft as never, waiting);
    await settled();
  };
  const entries = () => [...box.querySelectorAll("li")].map((li) => li.querySelector("p")?.textContent);
  const moveButton = () => box.querySelector<HTMLButtonElement>("li button");
  const sent = (n = 0) => (submit.mock.calls[n]![0] as { spec: { method: string; path: string; ifMatch?: string; resource: string; body?: Record<string, unknown> } }).spec;

  test("a profile a machine selects, pinning an older revision of a fragment the draft saves, is listed with both revisions in words", async () => {
    await shown();
    expect(entries()).toEqual([COVERED]);
    expect(moveButton()!.textContent).toBe("Move the pin to revision 4");
    expect(moveButton()!.getAttribute("aria-label")).toBe("Move the pin to revision 4 in profile workers");
  });

  test("no identifier is text on the page, and no title attribute carries one", async () => {
    await shown();
    expect(box.textContent).not.toMatch(IDENTIFIER);
    expect(box.innerHTML).not.toMatch(IDENTIFIER);
  });

  test("control: a profile that already pins the revision the draft saves shows nothing at all", async () => {
    answers["/profile-revisions/prv_w"] = prv("prv_w", "workers", ["frv_o", "frv_4"]);
    await shown();
    expect(box.textContent).toBe("");
  });

  test("control: a draft that saves no fragment reads nothing and shows nothing", async () => {
    await shown(draftOf([]));
    expect(box.textContent).toBe("");
    expect(read).not.toHaveBeenCalled();
  });

  test("a profile no machine selects is not listed, and nothing of it is read, nor of the shared one of the same name", async () => {
    answers["/assignment-revisions/asr_1"] = { ...(answers["/assignment-revisions/asr_1"] as object), profiles: ["elsewhere"] };
    await shown();
    expect(entries()).toEqual([]);
    expect(box.textContent).toBe("");
    const paths = read.mock.calls.map((c) => c[0]);
    expect(paths).not.toContain("/profile-revisions/prv_w");
    expect(paths).not.toContain("/profile-revisions/prv_u");
    expect(paths).not.toContain("/profile-revisions/prv_l");
  });

  test("a machine that selects another profile lists that profile, not this one", async () => {
    answers["/assignment-revisions/asr_1"] = { ...(answers["/assignment-revisions/asr_1"] as object), profiles: ["unused"] };
    await shown();
    expect(entries()).toEqual([COVERED.replace("workers", "unused")]);
  });

  test("the profile this draft names is listed with the plain sentence, whether or not a machine selects it", async () => {
    answers["/assignment-revisions/asr_1"] = { ...(answers["/assignment-revisions/asr_1"] as object), profiles: [] };
    await shown(draftOf([fragment, { kind: "profile", name: "workers", head: "prv_w", base: 1, revision: "prv_d", number: 2 }]));
    expect(entries()).toEqual([PLAIN]);
  });

  test("one press sends one write: that profile into this draft, only that pin changed, over the head the page read", async () => {
    await shown();
    await act(async () => void moveButton()!.click());
    expect(submit).toHaveBeenCalledTimes(1);
    expect(sent()).toMatchObject({ method: "PUT", path: `/drafts/${DRF}/profiles/workers`, ifMatch: '"5-t"', resource: `/drafts/${DRF}`, body: { fragments: ["frv_o", "frv_4"], baseRevision: "prv_w" } });
    expect(Object.keys(sent().body!).sort()).toEqual(["baseRevision", "fragments"]);
  });

  test("the press on the profile this draft names names no published revision, and keeps the pin's place", async () => {
    await shown(draftOf([fragment, { kind: "profile", name: "workers", head: "prv_w", base: 1, revision: "prv_d", number: 2 }]));
    await act(async () => void moveButton()!.click());
    expect(sent().body).toEqual({ fragments: ["frv_4", "frv_o"] });
  });

  test("a pin whose fragment name cannot be read is said so, with no press and no sentence about the profile", async () => {
    failing.add("/fragment-revisions/frv_o");
    await shown();
    expect(box.textContent).toContain(PINS_UNCHECKED);
    expect(box.textContent).not.toContain("Publish is refused");
    expect(moveButton()?.textContent).not.toBe("Move the pin to revision 4");
  });

  test("while the page waits, the press is off and says why, and nothing is sent", async () => {
    await shown(undefined, "Wait for the draft.");
    expect(box.textContent).toContain("Wait for the draft.");
    expect(moveButton()!.disabled).toBe(true);
    await act(async () => void moveButton()!.click());
    expect(submit).not.toHaveBeenCalled();
  });
});
