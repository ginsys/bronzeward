// @vitest-environment happy-dom
// A form that chooses its cluster inside is judged on the cluster chosen (ginsys/bronzeward#1404, lead decision A): the list's
// entry button is offered for a role held on any cluster, and the form's submit follows the select, disabled with the role that may.

import { act, createElement as h, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { CreateDraft } from "./drafts.tsx";
import { RecordMachine, WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { NextBar } from "./cluster-page.tsx";
import { Handover } from "./handover.tsx";
import { Imports } from "./resources.tsx";
import { StartChange } from "./start-change.tsx";
import { ShellContext, shellRoles } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const A = "cl_aaaaaaaaaaaaaaaaaaaaaaaaaa";
const B = "cl_bbbbbbbbbbbbbbbbbbbbbbbbbb";
const MCH_B = "mch_b";
const CLUSTERS = { items: [{ id: A, name: "lab-a" }, { id: B, name: "lab-b" }], next: undefined };

let root: Root;
let box: HTMLElement;
const reads = (): Reads => ({
  client: {
    read: async (path: string) => {
      const bare = path.split("?")[0]!;
      if (bare === "/clusters") return { kind: "ok", data: CLUSTERS };
      if (bare === `/machines/${MCH_B}`) return { kind: "ok", data: { id: MCH_B, cluster: B } };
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
const settle = () => act(async () => void (await new Promise((r) => setTimeout(r, 40))));

// A person with `role` (or several) on cluster A only, and `viewer` on the installation.
const shown = async (page: ReactNode, role: "author" | "warden" | readonly ("author" | "publisher" | "warden")[]) => {
  const value = { ...shellRoles({ roles: ["viewer"], clusterRoles: [{ cluster: A, roles: ["viewer", ...(typeof role === "string" ? [role] : role)] }] } as Parameters<typeof shellRoles>[0]), offline: false };
  await act(async () => void root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value }, h(ReadsProvider, { value: reads() }, page)))));
  await settle();
};
const choose = async (cluster: string) => {
  const select = box.querySelector<HTMLSelectElement>("select[name=cluster]")!;
  await act(async () => {
    select.value = cluster;
    select.dispatchEvent(new Event("change", { bubbles: true }));
  });
};
const submit = (label: string) => [...box.querySelectorAll<HTMLButtonElement>('form button[type="submit"]')].find((b) => b.textContent === label)!;

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

describe("Create draft follows the cluster chosen", () => {
  test("author on lab-a: lab-a enables the submit, lab-b disables it with the role that may, and no cluster yet offers it", async () => {
    await shown(h(CreateDraft, {}), "author");
    expect(submit("Create draft").disabled).toBe(false);
    await choose(B);
    expect(submit("Create draft").disabled).toBe(true);
    expect(box.querySelector("form")!.textContent).toContain("Needs author");
    await choose(A);
    expect(submit("Create draft").disabled).toBe(false);
    expect(box.querySelector("form")!.textContent).not.toContain("Needs author");
  });
  test("the cluster a cluster page asked for is the one judged until the person chooses another", async () => {
    await shown(h(CreateDraft, { query: `cluster=${B}` }), "author");
    expect(box.querySelector<HTMLSelectElement>("select[name=cluster]")!.value).toBe(B);
    expect(submit("Create draft").disabled).toBe(true);
  });
});

describe("Add machine follows the cluster chosen", () => {
  test("warden on lab-a: lab-b disables the submit", async () => {
    await shown(h(RecordMachine, { query: `cluster=${A}` }), "warden");
    expect(submit("Add machine").disabled).toBe(false);
    await choose(B);
    expect(submit("Add machine").disabled).toBe(true);
  });
});

describe("the next step bar's button is judged on the cluster of the page's object", () => {
  const bar = { stage: 3, label: "Next step" as const, text: "Create a draft.", action: { to: "/drafts/new", label: "Create draft", needs: ["author"] as const, filled: true } };
  test("author on lab-a: the button opens on lab-a and is off with its reason on lab-b", async () => {
    await shown(h(NextBar, { bar: { ...bar, action: { ...bar.action, needs: ["author"] } }, cluster: A }), "author");
    expect(box.querySelector('a[href="/drafts/new"]')).not.toBeNull();
    await shown(h(NextBar, { bar: { ...bar, action: { ...bar.action, needs: ["author"] } }, cluster: B }), "author");
    expect(box.querySelector('a[href="/drafts/new"]')).toBeNull();
    expect(box.textContent).toContain("Needs author");
  });
});

describe("the repairs of the first review", () => {
  const press = () => [...box.querySelectorAll<HTMLButtonElement>("button")];
  test("adopting a draft that holds a library entry needs a publisher of the whole installation, besides the warden of its cluster", async () => {
    const drawn = (publishScope: "installation" | { cluster: string }) =>
      h(Handover, { draft: "drf_a", cluster: A, publishScope, machines: ["mch_a"], etag: () => '"1"', seeChange: () => undefined, written: () => {} });
    await shown(drawn({ cluster: A }), ["publisher", "warden"]);
    expect(press().find((b) => b.textContent === "Adopt these machines")?.disabled).toBe(false);
    await shown(drawn("installation"), ["publisher", "warden"]);
    expect(press().find((b) => b.textContent === "Adopt these machines")?.disabled).toBe(true);
    expect(box.textContent).toContain("Needs publisher");
  });
  test("editing a known library object needs an author of the whole installation; a new one is offered for a role held anywhere", async () => {
    const edit = (name: string) => h(StartChange, { target: { kind: "fragment", name, shared: true }, cluster: null, what: "ntp", label: "Edit" });
    await shown(edit("ntp"), "author");
    expect(press().find((b) => b.textContent === "Edit")?.disabled).toBe(true);
    await shown(edit(""), "author");
    expect(press().find((b) => b.textContent === "Edit")?.disabled).toBe(false);
  });
  test("Start import on an imports list pinned to a machine is judged on that machine's cluster", async () => {
    await shown(h(Imports, { query: `machine=${MCH_B}`, go: () => {} }), "warden");
    expect(press().find((b) => b.textContent === "Start import")?.disabled).toBe(true);
    await shown(h(Imports, { query: "", go: () => {} }), "warden");
    expect(press().find((b) => b.textContent === "Start import")?.disabled).toBe(false);
  });
});
