// @vitest-environment happy-dom
// The line above a page's title: where you are (docs/design/console-pages.md §2.2 item 1, ginsys/bronzeward#1352). One case per page
// the console names: the links it draws, in order, with their addresses; and the top-level lists, which the sidebar places and which
// draw none. Each page is mounted through the console's own `view`, so the case meets what a person's address bar meets.

import { act, createElement as h, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { WritesProvider } from "./forms.tsx";
import { Where } from "./layout.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { view } from "./resources.tsx";
import { type Role, ShellContext } from "./shell.tsx";
import { WHERE_YOU_ARE } from "./words.ts";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const AT = "2026-12-10T14:02:00Z";
const LATER = "2999-01-01T00:00:00Z";
const CL = "cl_orchard";
const MCH = "mch_oak";
const REL = "rel_one";
const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const PLN = "pln_k2pq3rstuvwxyz234567abcdef";
const ING = "ing_k2pq3rstuvwxyz234567abcdef";
const IBR = "ibr_k2pq3rstuvwxyz234567abcdef";
const OP = "op_k2pq3rstuvwxyz234567abcdef";
const RUL = "rul_k2pq3rstuvwxyz234567abcdef";
const GRT = "grt_k2pq3rstuvwxyz234567abcdef";
const DEL = "cdl_k2pq3rstuvwxyz234567abcdef";
const list = (items: unknown[] = []) => ({ items, next: undefined });
const machine = { id: MCH, cluster: CL, name: "oak", role: "controlplane", hardware: { smbiosUuid: null, talosNodeId: "node-oak", serial: null }, platform: "metal", talosEndpoint: "10.5.0.2:50000", desired: REL, applied: { release: REL, source: "operation", importBase: null }, pendingConvergence: false, observed: { observation: "obs_m", at: AT, release: null }, frozen: false, scopeState: "normal", openDrift: { revision: 3, observation: "obs_k", lastObservation: "obs_m", lateLanding: null } };
const release = { id: REL, cluster: CL, publishedAt: AT, publishedBy: { principal: "p0", role: "publisher" }, draft: DRF, draftRevision: 3, operation: OP, renderer: { contract: "v1.14", machineryVersion: "1", kubernetesVersion: "1.34" }, sources: [], machines: [{ machine: MCH, mode: "no-reboot", publicationObservation: null }] };
const plan = { id: PLN, state: "proposed", expiresAt: LATER, machine: MCH, cluster: CL, route: "talos", operation: "apply-config", mode: "no-reboot", release: REL, desiredRelease: REL, assignmentRevision: null, baselineRevision: null, driftRecord: null, epoch: "e0", createdAt: AT, createdBy: { principal: "p0", role: "publisher" }, evidence: { validation: { result: "ok", at: AT, contract: "v1.14", machineryVersion: "1", kubernetesVersion: "1.34", platformMode: "metal" }, dryRun: { available: false, reason: "none" }, baseline: null, diff: null } };
const SERVED: Record<string, unknown> = {
  "/identity": { principal: "p0", epoch: "e0" },
  [`/clusters/${CL}`]: { id: CL, name: "orchard", endpoint: "https://10.5.0.1:6443", contract: "v1.14", talosClusterId: "tcid" },
  [`/machines/${MCH}`]: machine,
  [`/machines/${MCH}/position`]: { machine, ingestion: null, draft: null, plan: null, operation: null, rolloutHeldBy: null, hostnameHeldBy: null, step: "not-handed-over" },
  "/recovery": { epoch: "e0", recoveryMode: false, entry: null, exit: null, scopes: [] },
  [`/releases/${REL}`]: release,
  [`/drafts/${DRF}`]: { id: DRF, title: "Add the time servers", state: "open", revision: 3, cluster: CL, entries: [] },
  [`/plans/${PLN}`]: plan,
  [`/operations/${OP}`]: { id: OP, kind: "ingest", state: "running", epoch: "e0", lastEvent: 1, subject: { machine: MCH }, createdBy: null, createdAt: AT, result: null, error: null, attempts: [] },
  [`/ingestions/${ING}`]: { id: ING, kind: "import", mode: "encrypted", state: "paused", machine: MCH, draft: DRF, operation: OP, review: null, ownerGeneration: 1, leaseUntil: LATER, expiresAt: LATER, createdAt: AT },
  [`/import-base-revisions/${IBR}`]: { id: IBR, machine: MCH, author: "p0", createdAt: AT, documentBytes: 24, references: 0, embedded: 0, hidden: null },
  [`/import-base-revisions/${IBR}/document`]: { document: "machine:\n  hostname: synthetic\n" },
  "/fragments/frg_a": { id: "frg_a", name: "base", cluster: CL, scope: "cluster", layer: "base", revision: null, headRevision: 0, createdAt: AT },
  "/fragment-revisions/frv_a": { id: "frv_a", number: 1, cluster: CL, name: "base", layer: "base", document: "x: 1\n", declarations: { references: {}, embedded: [] }, author: "p0", createdAt: AT },
  "/dependencies/dep_a": { id: "dep_a", provider: "github", object: "owner/repo", version: 1, created: "2026-11-21", class: "release", reason: null, firstRetainedAt: null, unknownSince: null, observedFrom: AT, recordedAt: AT, stale: false },
  [`/approval-rules/${RUL}`]: { id: RUL, cluster: CL, operation: "apply-config", content: [], allWorkers: false, machines: [MCH], expiresAt: LATER, reason: "r", author: "p0", role: "warden", epoch: "e0", at: AT, act: "act_t", state: "active", end: null },
  [`/cluster-deletions/${DEL}`]: { id: DEL, name: "orchard", endpoint: "https://10.5.0.1:6443", by: "p0", role: "admin", at: AT, machines: [], records: [{ kind: "fragment-revision", count: 4 }], left: ["clusters/orchard/talos"] },
  [`/grants/${GRT}`]: { id: GRT, principal: "p0", role: "warden", installation: false, clusters: [CL], reason: "r", grantedBy: "p0", grantedRole: "admin", state: "active", end: null },
};

let root: Root;
let box: HTMLElement;
const reads = (): Reads => ({
  client: {
    read: async (path: string) => {
      const bare = path.split("?")[0]!;
      if (path in SERVED) return { kind: "ok", data: SERVED[path] };
      if (bare in SERVED) return { kind: "ok", data: SERVED[bare] };
      if (/\/(events|observations|timeline|revisions)$/.test(bare) || /^\/[a-z-]+$/.test(bare)) return { kind: "ok", data: list() };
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
const ALL: Role[] = ["viewer", "author", "publisher", "warden", "admin"];
const shown = async (page: ReactNode) => {
  await act(async () => void root.render(h(WritesProvider, { value: new Writes(() => "p0") }, h(ShellContext, { value: { roles: ALL, offline: false, principal: "p0" } }, h(ReadsProvider, { value: reads() }, page)))));
  await act(async () => void (await new Promise((r) => setTimeout(r, 60))));
};
// The links of the line above the title, in order, each as its words and its address.
const line = () => [...box.querySelectorAll(`nav[aria-label="${WHERE_YOU_ARE}"] li`)].map((li) => [li.textContent!.trim(), li.querySelector("a")?.getAttribute("href")] as const);
const open = async (path: string, query = "") => shown(view(path, query, () => {}) as ReactNode);

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
});
afterEach(() => {
  act(() => root.unmount());
  box.remove();
});

const CLUSTERS = ["Clusters", "/clusters"] as const;
const ORCHARD = ["orchard", `/clusters/${CL}`] as const;
const MACHINES_OF = ["Machines", `/machines?cluster=${CL}`] as const;
const DRAFTS_OF = ["Drafts and releases", "/changes"] as const;
const PLANS_OF = ["Plans", "/plans"] as const;

describe("every page a cluster holds names the cluster, then its section", () => {
  test("a machine: Clusters / orchard / Machines", async () => {
    await open(`/machines/${MCH}`);
    expect(line()).toEqual([CLUSTERS, ORCHARD, MACHINES_OF]);
  });
  test("a machine's change: the machine too, as the last link", async () => {
    await open(`/machines/${MCH}/drift`);
    expect(line()).toEqual([CLUSTERS, ORCHARD, MACHINES_OF, ["oak", `/machines/${MCH}`]]);
  });
  test("a draft (and the publish page, which is the draft's): Drafts and releases of the cluster", async () => {
    await open(`/drafts/${DRF}`);
    expect(line()).toEqual([CLUSTERS, ORCHARD, DRAFTS_OF]);
    await open("/publications/new", `draft=${DRF}`);
    expect(line()).toEqual([CLUSTERS, ORCHARD, DRAFTS_OF]);
  });
  test("a release: Drafts and releases of the cluster, then the draft it was published from", async () => {
    await open(`/releases/${REL}`);
    expect(line()).toEqual([CLUSTERS, ORCHARD, DRAFTS_OF, ["Draft: Add the time servers", `/drafts/${DRF}`]]);
  });
  test("applying a release, and one machine's rendered configuration: the release too, as the last link", async () => {
    await open(`/releases/${REL}/apply`);
    expect(line().slice(0, 3)).toEqual([CLUSTERS, ORCHARD, DRAFTS_OF]);
    expect(line()[3]![1]).toBe(`/releases/${REL}`);
    await open(`/releases/${REL}/machines/${MCH}`);
    expect(line().slice(0, 3)).toEqual([CLUSTERS, ORCHARD, DRAFTS_OF]);
    expect(line()[3]![1]).toBe(`/releases/${REL}`);
  });
  test("a plan, and a new plan: Plans of the cluster", async () => {
    await open(`/plans/${PLN}`);
    expect(line()).toEqual([CLUSTERS, ORCHARD, PLANS_OF]);
    await open("/plans/new", `release=${REL}&machine=${MCH}`);
    expect(line()).toEqual([CLUSTERS, ORCHARD, PLANS_OF]);
  });
  test("an imported configuration: the machine it was read from", async () => {
    await open(`/import-base-revisions/${IBR}`);
    expect(line()).toEqual([CLUSTERS, ORCHARD, MACHINES_OF, ["oak", `/machines/${MCH}`]]);
  });
  test("the standing approval rules: the list names the cluster, a rule or a new rule names the list too", async () => {
    await open(`/clusters/${CL}/rules`);
    expect(line()).toEqual([CLUSTERS, ORCHARD]);
    await open(`/rules/${RUL}`);
    expect(line()).toEqual([CLUSTERS, ORCHARD, ["Standing approval rules", `/clusters/${CL}/rules`]]);
    await open(`/clusters/${CL}/rules/new`);
    expect(line()).toEqual([CLUSTERS, ORCHARD, ["Standing approval rules", `/clusters/${CL}/rules`]]);
  });
});

describe("a page with no cluster in hand names its section", () => {
  test("a cluster, entering one by hand and connecting one: Clusters", async () => {
    await open(`/clusters/${CL}`);
    expect(line()).toEqual([CLUSTERS]);
    await open("/clusters/new");
    expect(line()).toEqual([CLUSTERS]);
    await open("/clusters/onboard");
    expect(line()).toEqual([CLUSTERS]);
  });
  test("adding a machine: Machines", async () => {
    await open("/machines/new");
    expect(line()).toEqual([["Machines", "/machines"]]);
  });
  test("creating a draft: Drafts and releases", async () => {
    await open("/drafts/new");
    expect(line()).toEqual([DRAFTS_OF]);
  });
  test("an operation: Operations", async () => {
    await open(`/operations/${OP}`);
    expect(line()).toEqual([["Operations", "/operations"]]);
  });
  test("an import and starting one: Imports", async () => {
    await open(`/ingestions/${ING}`);
    expect(line()).toEqual([["Imports", "/ingestions"]]);
    await open("/ingestions/new");
    expect(line()).toEqual([["Imports", "/ingestions"]]);
  });
  test("a fragment and a revision: Fragments and profiles", async () => {
    await open("/fragments/frg_a");
    expect(line()).toEqual([["Fragments and profiles", "/sources"]]);
    await open("/fragment-revisions/frv_a");
    expect(line()).toEqual([["Fragments and profiles", "/sources"]]);
  });
  test("a dependency: Dependencies", async () => {
    await open("/dependencies/dep_a");
    expect(line()).toEqual([["Dependencies", "/dependencies"]]);
  });
  test("an item that cannot be read still names its section, and a plan or release its section without a cluster", async () => {
    await open("/dependencies/dep_missing");
    expect(line()).toEqual([["Dependencies", "/dependencies"]]);
    await open("/plans/pln_missing");
    expect(line()).toEqual([PLANS_OF]);
    await open("/releases/rel_missing/apply");
    expect(line()).toEqual([DRAFTS_OF]);
    await open("/fragments/frg_missing");
    expect(line()).toEqual([["Fragments and profiles", "/sources"]]);
  });
  test("a machine, its change and a recovery operation that cannot be read still name their section above the error", async () => {
    await open("/machines/mch_missing");
    expect(line()).toEqual([["Machines", "/machines"]]);
    await open("/machines/mch_missing/drift");
    expect(line()).toEqual([["Machines", "/machines"]]);
    await open("/recovery/operations/op_missing");
    expect(line()).toEqual([["Recovery", "/recovery"]]);
  });
  test("a grant and a new grant: Grants", async () => {
    await open(`/grants/${GRT}`);
    expect(line()).toEqual([["Grants", "/grants"]]);
    await open("/grants/new");
    expect(line()).toEqual([["Grants", "/grants"]]);
  });
  test("one deletion: Deleted clusters, which replaces the page's own link to the list, and a deletion that is not recorded too", async () => {
    await open(`/deletions/${DEL}`);
    expect(line()).toEqual([["Deleted clusters", "/deletions"]]);
    expect([...box.querySelectorAll("a")].filter((a) => a.getAttribute("href") === "/deletions")).toHaveLength(1);
    await open("/deletions/cdl_missing");
    expect(line()).toEqual([["Deleted clusters", "/deletions"]]);
  });
  test("one operation's recovery: Recovery", async () => {
    await open(`/recovery/operations/${OP}`);
    expect(line()).toEqual([["Recovery", "/recovery"]]);
  });
});

describe("the top-level lists, which the sidebar places, draw no line", () => {
  test.each(["/clusters", "/machines", "/changes", "/plans", "/operations", "/ingestions", "/sources", "/dependencies", "/audit", "/deletions", "/grants", "/recovery"])("%s", async (path) => {
    await open(path);
    expect(box.querySelector(`nav[aria-label="${WHERE_YOU_ARE}"]`)).toBeNull();
    expect(box.querySelector(".page-head h2")).not.toBeNull();
  });
});

describe("the line itself", () => {
  test("a link that is there before the cluster's name arrives is the same element after it, so a focused link keeps its focus", async () => {
    const part = (key: string, words: string) => h("a", { key, href: `/${key}` }, words);
    const section = part("section", "Plans");
    await shown(h(Where, { trail: [section] }));
    const before = box.querySelector('a[href="/section"]')!;
    await shown(h(Where, { trail: [part("clusters", "Clusters"), part("cluster", "orchard"), part("section", "Plans")] }));
    expect(box.querySelector('a[href="/section"]')).toBe(before);
    expect(line().map(([words]) => words)).toEqual(["Clusters", "orchard", "Plans"]);
  });
  test("is a navigation landmark above the title, inside the header, and never repeats the page's own title", async () => {
    await open(`/machines/${MCH}`);
    const titles = box.querySelector(".page-head .titles")!;
    expect([...titles.children].map((c) => c.tagName.toLowerCase()).slice(0, 2)).toEqual(["nav", "h2"]);
    expect(box.querySelectorAll('[data-testid="where"]')).toHaveLength(1);
    expect(line().map(([words]) => words)).not.toContain(titles.querySelector("h2")!.textContent!.trim());
  });
  test("no identifier shows in it", async () => {
    await open(`/releases/${REL}/apply`);
    expect(box.querySelector('[data-testid="where"]')!.textContent).not.toMatch(/(cl|rel|mch|drf)_/);
  });
});
