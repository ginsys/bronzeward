// @vitest-environment happy-dom
// Deleting a cluster from the console (persistence and API §3.6, ginsys/bronzeward#1418): the cluster page offers [Delete cluster]
// to an admin only, shows what the preview answers, sends the deletion on the one press, shows a refusal with the resource it names,
// and after the 201 leaves for the clusters' list, which says the cluster was deleted and what is left in the secret store.

import { act, createElement as h, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { Clusters } from "./cluster-list.tsx";
import { DeleteCluster } from "./cluster-delete.tsx";
import { handOverDeleted, noticeOf, takeDeleted } from "./cluster-deleted.ts";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { Client } from "./request.ts";
import { type Role, ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const id = (prefix: string, c: string) => `${prefix}_${c.repeat(25)}a`;
const CL = id("cl", "c");
const GEN = `secret/data/gen/${CL}/`;
const CA = `secret/data/access/talos-ca/${CL}`;
const ADMIN: Role[] = ["viewer", "author", "publisher", "warden", "admin"];
const WARDEN: Role[] = ["viewer", "author", "publisher", "warden"];

const preview = (more: Record<string, unknown> = {}) => ({
  cluster: CL, name: "orchard", endpoint: "https://orchard.example.test:6443", talosClusterId: "x",
  machines: [{ id: id("mch", "m"), name: "ash" }, { id: id("mch", "n"), name: null }],
  records: [{ kind: "fragment-revision", count: 4 }, { kind: "machine", count: 2 }, { kind: "cluster", count: 1 }],
  left: [GEN, CA], stays: ["shared-library", "acts"],
  refusals: [{ kind: "operation", id: id("op", "o"), machine: id("mch", "m") }], warnings: [{ kind: "frozen-machine", machine: id("mch", "m") }], ...more,
});
const record = () => ({
  id: id("cdl", "d"), cluster: CL, name: "orchard", endpoint: "https://orchard.example.test:6443", talosClusterId: "x", machines: [], left: [GEN, CA],
  records: [{ kind: "fragment-revision", count: 4 }, { kind: "machine", count: 2 }, { kind: "cluster", count: 1 }],
  by: id("idn", "b"), role: "admin" as const, epoch: "ep_synthetic", at: "2026-12-16T15:00:00Z",
});

let root: Root;
let box: HTMLElement;
let served: Record<string, unknown>;
let asked: string[];
let went: string[];
let sent: { method: string; path: string; body: unknown }[];
let answers: Response[];
let writes: Writes;
let held: Reads;

const read = async (path: string) => {
  asked.push(path);
  return path in served ? { kind: "ok", data: served[path] } : { kind: "refused", status: 404, problem: null };
};
const reads = (): Reads => ({
  client: { read } as unknown as Reads["client"],
  settle: (res, set) => (set(res as never), false),
  undropped: () => () => true, view: "v", again: 0, regained: 0, go: (to: string) => void went.push(to), failure: (res) => `FAILED ${"status" in res ? res.status : res.kind}`,
});
const settle = async () => {
  for (let i = 0; i < 4; i++) await act(async () => void (await new Promise((r) => setTimeout(r, 10))));
};
const mount = async (n: ReactNode, roles: Role[] = ADMIN) => {
  held ??= reads();
  await act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles, offline: false } }, h(ReadsProvider, { value: held }, n)))));
  await settle();
};
const text = () => box.textContent!;
const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label);
const press = async (el: HTMLElement) => {
  await act(async () => el.click());
  await settle();
};

const json = (status: number, body: unknown, ctype = "application/json") => new Response(JSON.stringify(body), { status, headers: { "Content-Type": ctype, "Bronzeward-Epoch": "e1" } });
const refusal = (status: number, code: string, extra: Record<string, unknown> = {}) => json(status, { type: `urn:bronzeward:problem:${code}`, title: code, status, ...extra }, "application/problem+json");

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  [asked, sent, answers, went] = [[], [], [], []];
  held = undefined as unknown as Reads;
  takeDeleted();
  served = { [`/clusters/${CL}/deletion`]: preview() };
  const fetchMock = vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
    const path = String(url).replace("/api/v1", "");
    if (path === "/identity") return json(200, { mode: "normal" });
    sent.push({ method: init?.method ?? "GET", path, body: init?.body === undefined ? undefined : JSON.parse(String(init.body)) });
    return answers.shift()!;
  });
  writes = new Writes(() => "p", async () => {});
  writes.client = new Client({ token: () => "SYNTH-token", fetch: fetchMock as unknown as typeof fetch });
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

describe("the cluster page's Delete cluster", () => {
  test("is offered to an admin and to nobody below", async () => {
    await mount(h(DeleteCluster, { cluster: CL }), WARDEN);
    expect(text()).not.toContain("Delete");
    expect(box.querySelectorAll("button").length).toBe(0);
    await mount(h(DeleteCluster, { cluster: CL }), ADMIN);
    expect(button("Delete cluster")).toBeDefined();
    // The preview is read when the action is pressed, not before.
    expect(asked).toEqual([]);
  });

  test("shows what the preview answers, in words and with no identifier but the two places left", async () => {
    await mount(h(DeleteCluster, { cluster: CL }));
    await press(button("Delete cluster")!);
    expect(asked).toEqual([`/clusters/${CL}/deletion`]);
    for (const want of ["Machines (2)", "ash", "a machine with no name", "fragment revision: 4", "cluster: 1", "the shared library, whole", "every act, unchanged",
      GEN, CA, "can still sign an administrator's certificate", "an operation is committed, sending or verifying", "a machine is frozen", "Delete this cluster"]) {
      expect(text(), want).toContain(want);
    }
    const rest = text().replaceAll(GEN, "").replaceAll(CA, "");
    expect(rest).not.toMatch(/(?<![a-z0-9])[a-z]{2,3}_[a-z2-7]{26}(?![a-z0-9])/i);
    expect(sent).toEqual([]);
  });

  test("sends one deletion on the one press and leaves for the list, which says it once", async () => {
    answers.push(json(201, record()));
    await mount(h(DeleteCluster, { cluster: CL }));
    await press(button("Delete cluster")!);
    expect(sent).toEqual([]);
    await press(button("Delete this cluster")!);
    expect(sent).toEqual([{ method: "POST", path: `/clusters/${CL}/deletions`, body: undefined }]);
    expect(went).toEqual(["/clusters"]);
    expect(button("Delete this cluster")!.disabled).toBe(true);
    // The list takes the record once.
    held = undefined as unknown as Reads;
    served = { "/clusters": { items: [] }, "/machines": { items: [] }, "/drafts": { items: [] }, "/releases": { items: [] } };
    await mount(h(Clusters));
    expect(box.querySelector('[data-testid="cluster-deleted"]')!.textContent).toContain("Cluster orchard was deleted, with 7 records.");
    expect(text()).toContain(GEN);
    expect(text()).toContain(CA);
    await mount(h("div", {}, h(Clusters)));
    expect(box.querySelector('[data-testid="cluster-deleted"]')).toBeNull();
  });

  test("shows a refusal with the resource it names, sends nothing more and stays", async () => {
    answers.push(refusal(409, "conflict", { detail: "an operation is committed, sending or verifying: op_named", operation: "op_named" }));
    await mount(h(DeleteCluster, { cluster: CL }));
    await press(button("Delete cluster")!);
    await press(button("Delete this cluster")!);
    expect(sent.length).toBe(1);
    expect(text()).toContain("op_named");
    expect(went).toEqual([]);
    expect(takeDeleted()).toBeUndefined();
    // The cluster stays: the press is offered again.
    expect(button("Delete this cluster")!.disabled).toBe(false);
  });

  test("cancel closes the preview and sends nothing", async () => {
    await mount(h(DeleteCluster, { cluster: CL }));
    await press(button("Delete cluster")!);
    await press(button("Cancel")!);
    expect(button("Delete this cluster")).toBeUndefined();
    expect(button("Delete cluster")).toBeDefined();
    expect(sent).toEqual([]);
  });

  test("a 201 whose record cannot be read is still the end: no second deletion is offered, and the list is told from the preview", async () => {
    answers.push(new Response("<<not json", { status: 201, headers: { "Content-Type": "application/json", "Bronzeward-Epoch": "e1" } }));
    await mount(h(DeleteCluster, { cluster: CL }));
    await press(button("Delete cluster")!);
    await press(button("Delete this cluster")!);
    expect(sent.length).toBe(1);
    expect(went).toEqual(["/clusters"]);
    expect(button("Delete this cluster")!.disabled).toBe(true);
    expect(takeDeleted()).toEqual({ name: "orchard", records: 7, left: [GEN, CA] });
  });

  test("a 201 of the wrong shape is no crash: the page leaves, the list is told from the preview, and Cancel cannot reopen the panel", async () => {
    answers.push(json(201, {}));
    await mount(h(DeleteCluster, { cluster: CL }));
    await press(button("Delete cluster")!);
    // The preview is refused once the cluster is gone: what the person pressed on is what the list is told from.
    await press(button("Delete this cluster")!);
    served = {};
    expect(sent.length).toBe(1);
    expect(went).toEqual(["/clusters"]);
    expect(text()).toContain("The cluster was deleted. The server's record of it could not be read.");
    expect(button("Cancel")!.disabled).toBe(true);
    expect(button("Delete this cluster")!.disabled).toBe(true);
    expect(takeDeleted()).toEqual({ name: "orchard", records: 7, left: [GEN, CA] });
  });

  test("the list says nothing when no cluster was deleted, and takes a hand-over only once", async () => {
    handOverDeleted(noticeOf(record()));
    expect(takeDeleted()).toEqual({ name: "orchard", records: 7, left: [GEN, CA] });
    expect(takeDeleted()).toBeUndefined();
  });
});
