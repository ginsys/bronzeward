// @vitest-environment happy-dom
// The addresses of a draft's pages (ginsys/bronzeward#1542): the draft, each entry's editor, and the Change and Publish steps. An
// editor and a step have a path of their own, so the in-app leave guard, which compares paths only, asks before unsaved text is dropped.

import { afterEach, describe, expect, test, vi } from "vitest";
import { changePath, draftPath, draftRoute, editLink, pageKey, publishPath, samePage, type Target } from "./draft-paths.ts";
import { leaving, unsaved } from "./forms.tsx";
import { Writes } from "./write.ts";

const DRF = `drf_${"k".repeat(25)}a`;
const NAMES = ["ntp", "a b&c", "x/y", "100%", "ünï", "a?b#c", "..", "constructor", "a+b=c"];

afterEach(() => {
  unsaved.clear();
  vi.unstubAllGlobals();
});

const split = (link: string): [string, string] => {
  const [path = "", query = ""] = link.split("?");
  return [path, query];
};

describe("the addresses of a draft's pages", () => {
  test("the draft and each step have a path of their own", () => {
    expect(draftPath(DRF)).toBe(`/drafts/${DRF}`);
    expect(draftRoute(draftPath(DRF), "")).toEqual({ draft: DRF, page: { is: "draft" } });
    expect(draftRoute(changePath(DRF), "")).toEqual({ draft: DRF, page: { is: "change" } });
    expect(draftRoute(publishPath(DRF), "")).toEqual({ draft: DRF, page: { is: "publish" } });
  });

  test.each(["fragment", "profile", "assignment"] as const)("an editor of kind %s reads back, whatever the name holds", (kind) => {
    for (const name of NAMES) for (const shared of [false, true]) {
      const t: Target = { kind, name, shared };
      const [path, query] = split(editLink(DRF, t));
      expect(path).toBe(`/drafts/${DRF}/${kind}`);
      expect(draftRoute(path, query)).toEqual({ draft: DRF, page: { is: "entry", target: t } });
    }
  });

  test("a blank editor (a new fragment or profile) carries no name and is not shared", () => {
    const [path, query] = split(editLink(DRF, { kind: "fragment", name: "", shared: false }));
    expect(query).toBe("");
    expect(draftRoute(path, query)).toEqual({ draft: DRF, page: { is: "entry", target: { kind: "fragment", name: "", shared: false } } });
  });

  test("any other shape is not a draft page", () => {
    for (const path of [
      "/drafts", "/drafts/", `/drafts/${DRF}/`, `/drafts/${DRF}/other`, `/drafts/${DRF}/change/more`, `/drafts/${DRF}/fragment/x`,
      "/drafts/frg_aaaaaaaaaaaaaaaaaaaaaaaaaa", "/drafts/notanid", `/drafts/${DRF.replace("_", "%5F")}x`, `/drafts/${DRF}%2Ffragment`, `/clusters/${DRF}/publish`,
      `/drafts/%E0%A4%A/publish`,
    ]) expect([path, draftRoute(path, "")]).toEqual([path, undefined]);
  });

  test("the old query address of the draft page opens no editor", () => {
    expect(draftRoute(draftPath(DRF), "edit=fragment&name=ntp")).toEqual({ draft: DRF, page: { is: "draft" } });
  });
});

describe("the leave guard on the editor's page", () => {
  const writes = () => new Writes(() => ({ kind: "human", subject: "s", roles: [], clusterRoles: {}, issuer: "i", service: null, principal: null, expiresAt: "", epoch: "e" }) as never);

  test("Back to the draft asks while the editor holds unsaved text", () => {
    const ask = vi.fn((_: string) => false);
    vi.stubGlobal("confirm", ask);
    vi.stubGlobal("location", new URL(`https://bw.invalid${split(editLink(DRF, { kind: "fragment", name: "ntp", shared: false }))[0]}`));
    unsaved.add("fragment ntp of draft x");
    expect(leaving(writes(), draftPath(DRF))).toBe(false);
    expect(ask).toHaveBeenCalledTimes(1);
    expect(ask.mock.calls[0]![0]).toContain("Unsaved text in fragment ntp of draft x");
  });

  test("a jump from one fragment's editor to another's by history asks, because the other editor remounts and drops the text", () => {
    const ask = vi.fn((_: string) => false);
    vi.stubGlobal("confirm", ask);
    const a = editLink(DRF, { kind: "fragment", name: "a", shared: false });
    const b = editLink(DRF, { kind: "fragment", name: "b", shared: false });
    vi.stubGlobal("location", new URL(`https://bw.invalid${b}`));
    unsaved.add("fragment b of draft x");
    // Back or Forward names the page left in `from`; it carries the query.
    expect(leaving(writes(), a, false, b)).toBe(false);
    expect(ask).toHaveBeenCalledTimes(1);
    // The same editor again, and the shared entry of the same name, are told apart as well.
    expect(leaving(writes(), b, false, b)).toBe(true);
    expect(leaving(writes(), editLink(DRF, { kind: "fragment", name: "b", shared: true }), false, b)).toBe(false);
    expect(ask).toHaveBeenCalledTimes(2);
  });

  test("an editor's identity is one for the guard and the mount: another spelling of the same query is the same page, another name or scope is not", () => {
    const at = (q: string) => draftRoute(`/drafts/${DRF}/fragment`, q)!;
    const key = (q: string) => pageKey(DRF, at(q).page);
    expect(key("name=ntp&shared=0")).toBe(key("name=ntp"));
    expect(key("shared=0&name=ntp")).toBe(key("name=ntp"));
    expect(key("name=ntp&shared=1")).not.toBe(key("name=ntp"));
    expect(key("name=dns")).not.toBe(key("name=ntp"));
    expect(pageKey(DRF, draftRoute(`/drafts/${DRF}/profile`, "name=ntp")!.page)).not.toBe(key("name=ntp"));
    // The guard agrees with the mount.
    const url = (q: string) => new URL(`https://bw.invalid/drafts/${DRF}/fragment?${q}`);
    expect(samePage(url("name=ntp&shared=0"), url("name=ntp"))).toBe(true);
    expect(samePage(url("name=ntp"), url("name=dns"))).toBe(false);
    // The draft page, the Change step and the Publish step are one page each, whatever the query.
    expect(pageKey(DRF, { is: "publish" })).toBe(pageKey(DRF, { is: "publish" }));
    expect(pageKey(DRF, { is: "publish" })).not.toBe(pageKey(DRF, { is: "change" }));
  });

  test("the query-only address this replaces asked nothing, which is why it is not the editor's page", () => {
    const ask = vi.fn(() => false);
    vi.stubGlobal("confirm", ask);
    vi.stubGlobal("location", new URL(`https://bw.invalid/drafts/${DRF}?edit=fragment&name=ntp`));
    unsaved.add("fragment ntp of draft x");
    expect(leaving(writes(), draftPath(DRF))).toBe(true);
    expect(ask).not.toHaveBeenCalled();
  });
});
