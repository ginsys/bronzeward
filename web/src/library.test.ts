// @vitest-environment happy-dom
// The Library page (ginsys/bronzeward#1732; persistence and API §3.1.3): the library's own lists with what holds and uses each
// name, and below them what belongs to one cluster.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { Sources } from "./resources.tsx";
import { ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";
import { until as waitFor } from "./test-until.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const head = (id: string, name: string, cluster: string | null, more: Record<string, unknown> = {}) => ({
  id, name, cluster, scope: cluster === null ? "library" : "cluster", layer: "global", revision: `frv_${name}`, revisionNumber: 1, headRevision: 1, contract: "v1.14", createdAt: "2026-01-01T00:00:00Z", ...more,
});
const EMPTY_WORDS = "Nothing here yet. A fragment holds a few settings, for more than one cluster. A profile holds fragments. Start with New fragment: saving it changes no machine. The settings of an imported machine stay with its cluster; they are not here.";

let box: HTMLDivElement;
let root: Root;
let answers: Record<string, unknown>;
// Paths whose answer does not come.
let held: Set<string>;
let asked: string[];
const read = async (path: string) => {
  asked.push(path);
  if (held.has(path)) await new Promise(() => {});
  return Object.hasOwn(answers, path) ? { kind: "ok", data: answers[path] } : { kind: "refused", status: 404, problem: null };
};
const settle = (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true);
const reads = { client: { read }, settle, undropped: () => () => true, view: "", again: 0, regained: 0, go: vi.fn(), failure: () => null } as unknown as Reads;

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  held = new Set();
  asked = [];
  answers = { "/fragments": { items: [] }, "/profiles": { items: [] }, "/assignments": { items: [] }, "/clusters/cl_a": { id: "cl_a", name: "orchard" } };
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

const mount = (revision = 61) =>
  act(async () => root.render(h(WritesProvider, { value: new Writes(() => "p") }, h(ShellContext, { value: { roles: ["author"], offline: false, revision } as never }, h(ReadsProvider, { value: reads }, h(Sources))))));
const until = (ok: () => boolean) => waitFor(ok, box);
const table = (label: string) => box.querySelector(`section[aria-label="${label}"] table`);
const row = (panel: string, name: string) => [...(table(panel)?.querySelectorAll("tbody tr") ?? [])].find((tr) => tr.querySelector("th")!.textContent!.startsWith(name));
const cells = (panel: string, name: string) => [...(row(panel, name)?.querySelectorAll("td") ?? [])].map((c) => c.textContent);
const FRAGMENTS = "The library fragment list";
const PROFILES = "The library profile list";

const library = () => {
  answers["/fragments"] = { items: [head("frg_ntp", "ntp", null), head("frg_dns", "dns", null), head("frg_own", "own-fragment", "cl_a")] };
  answers["/profiles"] = { items: [head("prf_common", "common", null), head("prf_own", "own-profile", "cl_a")] };
  answers["/fragments/frg_ntp"] = head("frg_ntp", "ntp", null, { heldBy: [{ profile: "prf_common", cluster: null, name: "common", revision: "prv_1", fragmentRevision: "frv_ntp", number: 1 }] });
  answers["/fragments/frg_dns"] = head("frg_dns", "dns", null, { heldBy: [] });
  answers["/fragments/frg_ntp/adoptions"] = { items: [{ cluster: "cl_a", revision: "frv_ntp", via: "common" }] };
  answers["/fragments/frg_dns/adoptions"] = { items: [] };
  answers["/profiles/prf_common/adoptions"] = { items: [{ cluster: "cl_a", revision: "prv_1", via: null }] };
  answers["/fragment-revisions/frv_ntp"] = { id: "frv_ntp", document: "machine:\n  time:\n    servers:\n      - private-value.example.test\n" };
  answers["/fragment-revisions/frv_dns"] = { id: "frv_dns", document: "apiVersion: v1alpha1\nkind: DummyLinkConfig\nname: dummy0\n" };
};

describe("the Library", () => {
  test("says what it is for where it holds nothing", async () => {
    await mount();
    await until(() => box.textContent!.includes(EMPTY_WORDS));
    expect(table(FRAGMENTS)).toBeNull();
    expect(box.querySelector("h2")!.textContent).toBe("Library");
  });

  test("lists each profile with its fragments, each fragment with its profiles, and the clusters that use them", async () => {
    library();
    await mount();
    await until(() => cells(PROFILES, "common").join("|") === "ntp|orchard");
    await until(() => cells(FRAGMENTS, "ntp").join("|") === "machine.time.servers|v1.14|common|orchard");
    await until(() => cells(FRAGMENTS, "dns").join("|") === "DummyLinkConfig dummy0|v1.14|None you may see|None you may see");
    expect(row(FRAGMENTS, "own-fragment")).toBeUndefined();
    expect(row("The fragment list", "own-fragment")).toBeDefined();
    expect(row("The profile list", "own-profile")).toBeDefined();
    expect(box.textContent).not.toContain(EMPTY_WORDS);
  });

  test("lists both by name, rows and names inside a row, whatever order the server answers in", async () => {
    library();
    const held_ = (...profiles: [string, string][]) => profiles.map(([profile, name]) => ({ profile, cluster: null, name, revision: "prv_1", fragmentRevision: "frv_ntp", number: 1 }));
    answers["/profiles"] = { items: [head("prf_rack", "rack", null), head("prf_common", "common", null)] };
    answers["/profiles/prf_rack/adoptions"] = { items: [] };
    answers["/fragments/frg_ntp"] = head("frg_ntp", "ntp", null, { heldBy: held_(["prf_rack", "rack"], ["prf_common", "common"]) });
    answers["/fragments/frg_dns"] = head("frg_dns", "dns", null, { heldBy: held_(["prf_common", "common"]) });
    await mount();
    await until(() => cells(PROFILES, "common")[0] === "dns, ntp");
    await until(() => cells(FRAGMENTS, "ntp")[2] === "common, rack");
    const names = (panel: string) => [...table(panel)!.querySelectorAll("tbody th")].map((th) => th.textContent);
    expect(names(PROFILES)).toEqual(["common", "rack"]);
    expect(names(FRAGMENTS)).toEqual(["dns", "ntp"]);
  });

  test("names a cluster's own profile that holds a library fragment, with its cluster", async () => {
    library();
    answers["/fragments/frg_dns"] = head("frg_dns", "dns", null, { heldBy: [{ profile: "prf_own", cluster: "cl_a", name: "own-profile", revision: "prv_2", fragmentRevision: "frv_dns", number: 1 }] });
    await mount();
    await until(() => cells(FRAGMENTS, "dns")[2] === "own-profile of orchard");
  });

  test("shows the names at once, says reading until a row's read is in, and not read where it failed", async () => {
    library();
    held.add("/fragments/frg_ntp/adoptions");
    delete answers["/fragments/frg_dns"];
    delete answers["/fragments/frg_dns/adoptions"];
    await mount();
    await until(() => cells(FRAGMENTS, "dns").join("|") === "DummyLinkConfig dummy0|v1.14|not read|not read");
    expect(cells(FRAGMENTS, "ntp").at(-1)).toBe("reading");
    await until(() => cells(PROFILES, "common")[0] === "not read");
  });

  test("asks a server below API revision 61 for no holders and lists the fragments flat", async () => {
    library();
    await mount(60);
    await until(() => cells(FRAGMENTS, "ntp").join("|") === "machine.time.servers|v1.14|orchard");
    expect(cells(PROFILES, "common")).toEqual(["orchard"]);
    expect(asked).not.toContain("/fragments/frg_ntp");
  });

  test("says what each fragment sets by the names alone: the first three, then how many more", async () => {
    library();
    answers["/fragment-revisions/frv_ntp"] = { id: "frv_ntp", document: "version: v1alpha1\nmachine:\n  nodeLabels:\n    example.test/rack: s3cret-a\n  sysctls:\n    net.core.somaxconn: s3cret-b\n  time:\n    disabled: true\n    servers: [s3cret-c]\n---\napiVersion: v1alpha1\nkind: DummyLinkConfig\nname: dummy0\n" };
    await mount();
    await until(() => cells(FRAGMENTS, "ntp")[0] === "machine.nodeLabels.example.test/rack, machine.sysctls.net.core.somaxconn, machine.time.disabled and 2 more");
    expect(box.textContent).not.toContain("s3cret");
  });

  test("names nothing a text only removes: a deleted document, a deleted block, and a document that holds only deletes", async () => {
    library();
    answers["/fragment-revisions/frv_ntp"] = { id: "frv_ntp", document: "apiVersion: v1alpha1\nkind: HostnameConfig\n$patch: delete\n---\napiVersion: v1alpha1\nkind: KubeNodeConfig\nlabels:\n  example.test/rack:\n    $patch: delete\n---\nmachine:\n  nodeLabels:\n    example.test/zone:\n      $patch: delete\n  time:\n    disabled: true\n    servers: null\n  sysctls: null\n" };
    answers["/fragment-revisions/frv_dns"] = { id: "frv_dns", document: "apiVersion: v1alpha1\nkind: HostnameConfig\n$patch: delete\n" };
    await mount();
    await until(() => cells(FRAGMENTS, "ntp")[0] === "machine.time.disabled");
    await until(() => cells(FRAGMENTS, "dns")[0] === "nothing");
  });

  test("shows no name that could reorder the line, and says where a text was not read or cannot be", async () => {
    library();
    answers["/fragment-revisions/frv_ntp"] = { id: "frv_ntp", document: "machine:\n  nodeLabels:\n    \"a\\u202eb\": x\n" };
    delete answers["/fragment-revisions/frv_dns"];
    await mount();
    await until(() => cells(FRAGMENTS, "ntp")[0] === "(name not shown)");
    await until(() => cells(FRAGMENTS, "dns")[0] === "not read");
    answers["/fragment-revisions/frv_ntp"] = { id: "frv_ntp", document: "machine: [\n" };
    await act(async () => root.unmount());
    root = createRoot(box);
    await mount();
    await until(() => cells(FRAGMENTS, "ntp")[0] === "not shown");
  });

  test("offers New fragment to an author of the whole installation only", async () => {
    await mount();
    const action = () => [...box.querySelectorAll("button")].find((b) => b.textContent === "New fragment");
    await until(() => action()?.disabled === false);
  });
});
