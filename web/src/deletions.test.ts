// @vitest-environment happy-dom
// ginsys/bronzeward#1419: the console reads past cluster deletions (persistence and API §3.6, console pages §5.27). The deletions' view lists
// every deletion newest first (the server lists them in the order they were recorded), one deletion says what went with the cluster
// and what is left in the secret store, the clusters' list still names a deleted cluster after a reload, and no view shows an identifier.

import { act, createElement as h, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { Clusters } from "./cluster-list.tsx";
import { DeletionItem, DeletionList } from "./deletions.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import type { ReadResult } from "./request.ts";
import { when } from "./states.tsx";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const ok = (data: unknown): ReadResult<unknown> => ({ kind: "ok", data });
const missing: ReadResult<unknown> = { kind: "refused", status: 404, problem: null };
const id = (prefix: string, c: string) => `${prefix}_${c.repeat(25)}a`;
const IDENTIFIER = /\b[a-z]{2,3}_[a-z0-9-]{8,}/;
const PRN = id("idn", "p");

const deletion = (over: Record<string, unknown>) => ({
  id: id("cdl", "1"), cluster: id("cl", "1"), name: "orchard", endpoint: "https://orchard.example.test:6443", talosClusterId: "x",
  machines: [{ id: id("mch", "1"), name: "ash" }, { id: id("mch", "2"), name: null }],
  records: [{ kind: "fragment-revision", count: 4 }, { kind: "machine", count: 2 }, { kind: "cluster", count: 1 }],
  left: [`secret/data/gen/${id("cl", "1")}/`, `secret/data/access/talos-ca/${id("cl", "1")}`, `secret/data/access/talos-secrets/${id("cl", "1")}`],
  by: PRN, role: "admin", epoch: "ep_synthetic", at: "2026-12-16T15:00:00Z", ...over,
});
// The server lists in the order it recorded them: the older deletion first.
const OLDER = deletion({});
const NEWER = deletion({
  id: id("cdl", "2"), cluster: id("cl", "2"), name: "vineyard", machines: [], records: [{ kind: "cluster", count: 1 }], left: [], at: "2026-12-16T18:30:00Z",
});

let root: Root;
let box: HTMLElement;
let answers: Record<string, ReadResult<unknown>>;
const settle: Reads["settle"] = (res, set, live, held) => {
  if (res.kind !== "ok" && held()) return true;
  if (live()) set(res);
  return false;
};
const reads = (): Reads => ({
  client: { read: async <T,>(path: string) => (answers[path] ?? answers[path.split("?")[0]!] ?? missing) as ReadResult<T> },
  settle, undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: () => "FAILED",
});
const shown = async (page: ReactNode) => {
  await act(async () => root.render(h(ReadsProvider, { value: reads() }, page)));
  await act(async () => void (await new Promise((r) => setTimeout(r, 80))));
};
const rows = () => [...box.querySelectorAll('[aria-label="Deleted clusters"] tbody tr')].map((r) => [...r.children].map((c) => c.textContent));
const attributes = () => [...box.querySelectorAll("[title], [aria-label], [href]")].flatMap((e) => [e.getAttribute("title") ?? "", e.getAttribute("aria-label") ?? ""]);

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  answers = {
    "/cluster-deletions": ok({ items: [OLDER, NEWER] }),
    "/principals": ok({ items: [{ id: PRN, kind: "human", display: "Ada Lovelace", subject: "s", issuer: "https://idp.example" }] }),
    [`/cluster-deletions/${OLDER.id}`]: ok(OLDER),
    "/clusters": ok({ items: [] }), "/machines": ok({ items: [] }), "/drafts": ok({ items: [] }), "/releases": ok({ items: [] }),
  };
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

describe("the deletions' list", () => {
  test("lists the newest deletion first, whatever order the server recorded them in", async () => {
    await shown(h(DeletionList, {}));
    expect(rows().map((r) => r[0])).toEqual(["vineyard", "orchard"]);
  });

  test("says in words who deleted each cluster and when, which machines it had and what is left", async () => {
    await shown(h(DeletionList, {}));
    expect(rows()[1]).toEqual(["orchard", when("2026-12-16T15:00:00Z"), "Ada Lovelace (admin)", "ash, a machine with no name", "7", "2"]);
    expect(rows()[0]).toEqual(["vineyard", when("2026-12-16T18:30:00Z"), "Ada Lovelace (admin)", "none", "1", "0"]);
  });

  test("says that nothing was deleted when nothing was", async () => {
    answers["/cluster-deletions"] = ok({ items: [] });
    await shown(h(DeletionList, {}));
    expect(box.textContent).toContain("No cluster has been deleted.");
  });

  test("shows no identifier in its text, titles or labels", async () => {
    await shown(h(DeletionList, {}));
    expect(box.textContent).not.toMatch(IDENTIFIER);
    for (const a of attributes()) expect(a).not.toMatch(IDENTIFIER);
  });
});

describe("one deletion", () => {
  test("says what went with the cluster and each place left in the secret store, and who deleted it and when", async () => {
    await shown(h(DeletionItem, { id: OLDER.id }));
    expect(box.querySelector("h2")!.textContent).toBe("Deleted cluster: orchard");
    const text = box.textContent!;
    expect(text).toContain("Cluster orchard was deleted, with 7 records.");
    expect(text).toContain("ash");
    expect(text).toContain("a machine with no name");
    expect(text).toContain("fragment revision: 4");
    for (const path of OLDER.left) expect(text).toContain(path);
    expect(text).toContain("Ada Lovelace (admin)");
    expect(text).toContain(when("2026-12-16T15:00:00Z"));
  });

  test("shows no identifier of its own: the places left name the cluster by the path the secret store keeps", async () => {
    await shown(h(DeletionItem, { id: OLDER.id }));
    const prose = [...box.querySelectorAll("main, p, li, dd, h2, h3, h4")].filter((e) => e.closest("code") === null && e.querySelector("code") === null).map((e) => e.textContent).join(" ");
    expect(prose).not.toMatch(IDENTIFIER);
    for (const a of attributes()) expect(a).not.toMatch(IDENTIFIER);
  });

  test("says when the server holds no such deletion", async () => {
    await shown(h(DeletionItem, { id: id("cdl", "9") }));
    expect(box.textContent).toContain("This deletion is not recorded on this server.");
  });
});

describe("the clusters' list", () => {
  test("names a deleted cluster, newest first, after a reload: it reads the record and holds no hand-over", async () => {
    await shown(h(Clusters, {}));
    const panel = box.querySelector('[aria-label="Deleted clusters"]')!;
    expect([...panel.querySelectorAll("li")].map((l) => l.textContent)).toEqual([
      `vineyard (deleted), ${when("2026-12-16T18:30:00Z")}`, `orchard (deleted), ${when("2026-12-16T15:00:00Z")}`,
    ]);
    expect(box.textContent).not.toMatch(IDENTIFIER);
  });

  test("says nothing of deletions while none was recorded", async () => {
    answers["/cluster-deletions"] = ok({ items: [] });
    await shown(h(Clusters, {}));
    expect(box.querySelector('[aria-label="Deleted clusters"]')).toBeNull();
  });
});
