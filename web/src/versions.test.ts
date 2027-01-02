// @vitest-environment happy-dom
// A cluster's Versions pages (ginsys/bronzeward#1733, persistence and API §3.8): the list, newest first, with how many
// machines run each version, and one version's places and machines. A machine's page says which version it should run
// and which it runs. The console renders no machine's own text.

import { act, createElement as h, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { ClusterItem } from "./cluster-page.tsx";
import { type Reads, ReadsProvider, RESTARTED } from "./list.tsx";
import { view } from "./resources.tsx";
import { ShellContext } from "./shell.tsx";
import { VersionRows } from "./versions.tsx";
import { DECIDE_ON_THE_CHANGE } from "./words.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const id = (prefix: string, c: string) => `${prefix}_${c.repeat(25)}a`;
const CL = id("cl", "c");
const ANNA = id("idn", "d");
const R1 = id("rel", "a");
const R2 = id("rel", "b");
const LIST = `/clusters/${CL}/versions`;
const MACHINES = `/machines?cluster=${CL}`;

const version = (number: number, release: string) => ({ release, number, publishedBy: { principal: ANNA, role: "publisher" }, publishedAt: "2026-12-07T10:12:00Z", madeBy: "publication" });
const machine = (c: string, name: string, should: number | null, runs: number | null, more: Record<string, unknown> = {}) => ({
  id: id("mch", c), cluster: CL, name, role: "worker", shouldRunVersion: should, runsVersion: runs, runsAsImported: false, openDrift: null, ...more,
});

let root: Root;
let box: HTMLElement;
// What the page's reads answer, by path; a path not served is a 404.
let served: Record<string, unknown>;

// A read served with HOLD never answers until `release` does.
const HOLD = Symbol("held");
let waiting: Map<string, (data?: unknown) => void>;
const gone = { kind: "refused", status: 404, problem: null };
const read = async (path: string) => {
  if (path.startsWith("/principals?")) {
    const want = new URL(path, "http://x").searchParams.getAll("id");
    return { kind: "ok", data: { items: want.map((w) => ({ id: w, kind: "human", display: "Anna", subject: "s", issuer: "https://idp.example.test", service: null })) } };
  }
  if (served[path] === HOLD) return new Promise((r) => waiting.set(path, (data) => r(data === undefined ? gone : { kind: "ok", data })));
  return path in served ? { kind: "ok", data: served[path] } : gone;
};
const reads: Reads = {
  client: { read } as unknown as Reads["client"],
  settle: (res, set) => (set(res as never), false),
  undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: (res) => `FAILED ${"status" in res ? res.status : res.kind}`,
};
const settle = async () => {
  for (let i = 0; i < 4; i++) await act(async () => void (await new Promise((r) => setTimeout(r, 10))));
};
const mount = async (n: ReactNode, with_: Reads = reads) => {
  await act(async () => root.render(h(ShellContext, { value: { roles: ["viewer"], offline: false, mode: "normal", recoveryMode: false } }, h(ReadsProvider, { value: with_ }, n))));
  await settle();
};
const open = (path: string) => mount(view(path, "", () => {}) as ReactNode);
const text = () => box.textContent ?? "";
const rows = () => [...box.querySelectorAll("tbody tr")].map((r) => [...r.querySelectorAll("td")].map((c) => c.textContent ?? ""));
const ran = () => rows().map((r) => [r[0], r.at(-1)]);
const link = (name: string) => [...box.querySelectorAll("a")].find((a) => a.textContent === name)?.getAttribute("href");

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  waiting = new Map();
  served = { [`/clusters/${CL}`]: { id: CL, name: "lab" } };
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
  vi.restoreAllMocks();
});

describe("the list of a cluster's versions", () => {
  beforeEach(() => {
    served[LIST] = { items: [version(2, R2), version(1, R1)] };
  });

  test("shows each version with its number, who made it, when and how, and no identifier", async () => {
    served[MACHINES] = { items: [] };
    await open(LIST);
    expect(rows().map((r) => r.slice(0, 2))).toEqual([["Version 2", "Made by publishing"], ["Version 1", "Made by publishing"]]);
    expect(rows()[0]![2]).toBe("Anna");
    expect(rows()[0]![3]).toContain("7 Dec 2026");
    expect(link("Version 2")).toBe(`${LIST}/${R2}`);
    expect(text()).not.toContain(R2);
    expect(text()).toContain("Each time a draft is published, the cluster gets a new version: what every imported machine of the cluster should run.");
  });

  test("counts the machines that run each version over every page of the machines", async () => {
    served[MACHINES] = { items: [machine("m", "cp1", 2, 2)], next: "n" };
    served[`${MACHINES}&cursor=n`] = { items: [machine("n", "w1", 2, 2), machine("o", "w2", 1, 1)] };
    await open(LIST);
    expect(ran()).toEqual([["Version 2", "Runs on 2 machines"], ["Version 1", "Runs on 1 machine"]]);
  });

  test("says 'reading' until the last page of the machines is read", async () => {
    served[MACHINES] = { items: [machine("m", "cp1", 2, 2)], next: "n" };
    served[`${MACHINES}&cursor=n`] = HOLD;
    await open(LIST);
    expect(ran()).toEqual([["Version 2", "reading"], ["Version 1", "reading"]]);
  });

  test("says 'not counted', never 0, where a later page of the machines is not read", async () => {
    served[MACHINES] = { items: [machine("m", "cp1", 2, 2)], next: "n" };
    await open(LIST);
    expect(ran()).toEqual([["Version 2", "not counted"], ["Version 1", "not counted"]]);
    expect(text()).toContain("FAILED 404");
  });

  test("says 'not counted', never 0, where a machine's read gives no numbers", async () => {
    // An older server answers a machine without the two members, as during an upgrade.
    const without = { shouldRunVersion: undefined, runsVersion: undefined, runsAsImported: undefined };
    served[MACHINES] = { items: [machine("m", "cp1", 2, null, { runsAsImported: true }), machine("n", "w1", 2, 2, without)] };
    await open(LIST);
    expect(ran()).toEqual([["Version 2", "not counted"], ["Version 1", "not counted"]]);
    // A summary over only the machines that give numbers would leave machines out.
    expect(text()).not.toContain("Running as imported");
    expect(text()).not.toContain("Version not known");
  });

  test("says 'reading', never a count from the old answer, while the machines are read again", async () => {
    served[MACHINES] = { items: [machine("m", "cp1", 2, null, { runsAsImported: true })] };
    await open(LIST);
    served[LIST] = { items: [version(3, id("rel", "e")), version(2, R2), version(1, R1)] };
    served[MACHINES] = HOLD;
    await mount(view(LIST, "", () => {}) as ReactNode, { ...reads, again: 1 });
    expect(ran()[0]).toEqual(["Version 3", "reading"]);
    expect(text()).not.toContain("Running as imported");
  });

  test("says 'not counted', never the old count, where reading the machines again finds no answer", async () => {
    // The shell keeps a read's old data where a read again finds no answer.
    const keeps: Reads = { ...reads, settle: (res, set, _live, held) => (res.kind !== "ok" && held() ? true : (set(res as never), false)) };
    served[MACHINES] = { items: [machine("m", "cp1", 2, 2)] };
    await mount(view(LIST, "", () => {}) as ReactNode, keeps);
    served[LIST] = { items: [version(3, id("rel", "e")), version(2, R2), version(1, R1)] };
    delete served[MACHINES];
    await mount(view(LIST, "", () => {}) as ReactNode, { ...keeps, again: 1 });
    expect(ran()[0]).toEqual(["Version 3", "not counted"]);
  });

  test("offers 'Show more' only once the machines are read, so the button does not move as counts arrive", async () => {
    served[LIST] = { items: [version(2, R2)], next: "n" };
    served[MACHINES] = HOLD;
    await open(LIST);
    const more = () => [...box.querySelectorAll("button")].map((b) => b.textContent);
    expect(more()).not.toContain("Show more");
    await act(async () => waiting.get(MACHINES)!({ items: [] }));
    await settle();
    expect(more()).toContain("Show more");
  });

  test("tells two unnamed machines at one address apart in the lines above the table", async () => {
    const at = (node: string) => ({ talosEndpoint: "192.0.2.7:50000", hardware: { talosNodeId: node } });
    served[MACHINES] = { items: [machine("m", "", null, null, at("aaaa1111")), machine("n", "", null, null, at("bbbb2222"))] };
    await open(LIST);
    const named = [...box.querySelectorAll("p a")].map((a) => a.textContent);
    expect(named).toHaveLength(2);
    expect(named[0]).toContain("192.0.2.7");
    expect(named[0]).not.toBe(named[1]);
  });

  test.each([
    ["every machine that should runs it", [machine("m", "cp1", 2, 2)], "Runs on 1 machine"],
    ["some that should do not run it yet", [machine("m", "cp1", 2, 2), machine("n", "w1", 2, 1), machine("o", "w2", 2, null)], "Runs on 1 of 3 that should"],
    ["none that should runs it yet", [machine("m", "cp1", 2, 1)], "Runs on 0 of 1 that should"],
    ["no machine runs or should run it", [machine("m", "cp1", 1, 1)], "Runs on no machine"],
    ["it runs where another version should", [machine("m", "cp1", 3, 2), machine("n", "w1", 3, 2)], "Runs on 2 machines, none should run it"],
    ["as many should run it as run it, but others", [machine("m", "cp1", 3, 2), machine("n", "w1", 2, 1)], "Runs on 1 machine, 1 should run it"],
  ])("where %s", async (_, machines, said) => {
    served[MACHINES] = { items: machines };
    await open(LIST);
    expect(ran()[0]).toEqual(["Version 2", said]);
  });

  test("says how many of the machines that run a version were changed on the machine, in the colour of that state", async () => {
    served[MACHINES] = { items: [machine("m", "cp1", 2, 2), machine("n", "w1", 2, 2, { openDrift: { revision: 1 } }), machine("o", "w2", 2, 2)] };
    await open(LIST);
    expect(ran()[0]![1]).toContain("Runs on 3 machines, ");
    const state = box.querySelector("tbody .state");
    expect(state?.textContent).toContain("1 of them changed on the machine");
    expect(state?.getAttribute("data-tone")).toBe("red");
  });

  test("says 'changed on the machine' where the one machine that runs a version was changed", async () => {
    served[MACHINES] = { items: [machine("m", "cp1", 2, 2, { openDrift: { revision: 1 } })] };
    await open(LIST);
    expect(box.querySelector("tbody .state")?.textContent).toContain("Changed on the machine".toLowerCase());
    expect(box.querySelector("tbody .state")?.textContent).not.toContain("of them");
  });

  test("puts the state beside the name of a changed machine in both lists above the table", async () => {
    const drifted = { openDrift: { revision: 1 } };
    served[MACHINES] = { items: [
      machine("m", "cp1", 2, null, { runsAsImported: true, ...drifted }), machine("n", "w1", 2, null, { runsAsImported: true }),
      machine("o", "w2", null, null, drifted),
    ] };
    await open(LIST);
    const lines = [...box.querySelectorAll("p")].map((p) => p.textContent ?? "");
    expect(lines.find((l) => l.startsWith("Running as imported:"))).toBe("Running as imported: cp1 ! Changed on the machine, w1");
    expect(lines.find((l) => l.startsWith("Version not known:"))).toBe("Version not known: w2 ! Changed on the machine");
  });

  test("names above the list the machines that run as imported and those whose version is not known", async () => {
    served[MACHINES] = { items: [machine("m", "cp1", 2, null, { runsAsImported: true }), machine("n", "w1", null, null), machine("o", "w2", 2, 2)] };
    await open(LIST);
    expect(text()).toContain("Running as imported: cp1");
    expect(text()).toContain("Version not known: w1");
    expect(link("cp1")).toBe(`/machines/${id("mch", "m")}`);
  });

  test("gives the number, with a link to the machines, where more than five run as imported", async () => {
    served[MACHINES] = { items: ["e", "f", "g", "h", "i", "j"].map((c) => machine(c, `w-${c}`, 2, null, { runsAsImported: true })) };
    await open(LIST);
    expect(text()).toContain("Running as imported: 6 machines");
    expect(link("6 machines")).toBe(`/machines?cluster=${CL}`);
    expect(box.querySelector(".state")).toBeNull();
  });

  test("says how many were changed on the machine where more than five are not named", async () => {
    served[MACHINES] = { items: ["e", "f", "g", "h", "i", "j"].map((c, i) => machine(c, `w-${c}`, 2, null, { runsAsImported: true, ...(i < 2 && { openDrift: { revision: 1 } }) })) };
    await open(LIST);
    const line = [...box.querySelectorAll("p")].find((p) => p.textContent?.startsWith("Running as imported:"));
    expect(line?.textContent).toBe("Running as imported: 6 machines, ! 2 of them changed on the machine");
  });

  test("is reached from the cluster's page, by a button after Changes", async () => {
    await mount(h(ClusterItem, { id: CL }));
    expect(link("Versions")).toBe(LIST);
    const names = [...box.querySelectorAll("a")].map((a) => a.textContent);
    expect(names.indexOf("Versions")).toBe(names.indexOf("Changes") + 1);
  });

  test("says that the machines were read again from their start, where the server refused their cursor", async () => {
    let refused = false;
    const restarting: Reads = {
      ...reads,
      client: { read: async (path: string) => (path.endsWith("cursor=n") && !refused ? ((refused = true), { kind: "restart" }) : read(path)) } as unknown as Reads["client"],
    };
    served[MACHINES] = { items: [machine("m", "cp1", 2, 2)], next: "n" };
    served[`${MACHINES}&cursor=n`] = { items: [] };
    await mount(view(LIST, "", () => {}) as ReactNode, restarting);
    expect(ran()[0]).toEqual(["Version 2", "Runs on 1 machine"]);
    expect(text()).toContain(RESTARTED);
  });

  test("says how a cluster with no version gets its first", async () => {
    served[LIST] = { items: [] };
    served[MACHINES] = { items: [] };
    await open(LIST);
    expect(text()).toContain("No version yet. Publishing a draft makes the first one.");
  });
});

describe("the two numbers of a machine", () => {
  const said = async (more: Record<string, unknown>) => {
    const m = { ...machine("m", "cp1", 3, 3), desired: R2, applied: { release: R1, source: "operation" }, pendingConvergence: false, ...more };
    await mount(h("dl", null, h(VersionRows, { m: m as never })));
    return [...box.querySelectorAll("dl > *")].map((e) => e.textContent);
  };

  test("says which version the machine should run and which it runs, each a link", async () => {
    expect(await said({ shouldRunVersion: 3, runsVersion: 2, pendingConvergence: true })).toEqual(["Should run", "Version 3", "Runs", "Version 2"]);
    expect([...box.querySelectorAll("a")].map((a) => a.getAttribute("href"))).toEqual([`${LIST}/${R2}`, `${LIST}/${R1}`]);
  });

  test("links the Desired release's version where the machine is not pending", async () => {
    await said({});
    expect([...box.querySelectorAll("a")].map((a) => a.getAttribute("href"))).toEqual([`${LIST}/${R2}`, `${LIST}/${R2}`]);
  });

  test("says beside 'Runs' that the machine was changed, in the state's word and colour, with the link to decide", async () => {
    const got = await said({ openDrift: { revision: 1 }, frozen: false });
    expect(got[3]).toContain("Version 3");
    expect(got[3]).toContain("Changed on the machine");
    expect(box.querySelector("dd .state")?.getAttribute("data-tone")).toBe("red");
    expect(link(DECIDE_ON_THE_CHANGE)).toBe(`/machines/${id("mch", "m")}/drift`);
  });

  test("links the Applied release's version where the machine has no Desired release", async () => {
    expect(await said({ shouldRunVersion: null, runsVersion: 2, desired: null })).toEqual(["Should run", "no version", "Runs", "Version 2"]);
    expect([...box.querySelectorAll("a")].map((a) => a.getAttribute("href"))).toEqual([`${LIST}/${R1}`]);
  });

  test("says 'as imported', 'not known' and 'no version' where there is no number", async () => {
    expect(await said({ runsVersion: null, runsAsImported: true })).toEqual(["Should run", "Version 3", "Runs", "as imported"]);
    expect(await said({ shouldRunVersion: null, runsVersion: null, desired: null, applied: null })).toEqual(["Should run", "no version", "Runs", "not known"]);
  });

  test("shows neither row where the server gives no numbers", async () => {
    expect(await said({ shouldRunVersion: undefined, runsVersion: undefined })).toEqual([]);
  });
});

describe("one version", () => {
  const FRG = id("frv", "f");
  const FRG2 = id("frv", "g");
  const IBR = id("ibr", "i");
  const OWN = "machine:\n  network:\n    hostname: synthetic-own-text\n";
  const m = (c: string) => id("mch", c);
  const item = (fragment: string, revision: string, machines: string[], profile: string | null = null) => ({ fragment, revision, revisionNumber: 3, profile, machines });
  const covered = (c: string, name: string, role: string, ownText: string, attached: unknown[] = []) => ({
    machine: m(c), name, role, ownText, importBase: ownText === "read" ? IBR : null, document: ownText === "read" ? OWN : null, attached,
  });
  const detail = (more: Record<string, unknown> = {}) => ({
    ...version(2, R2),
    places: [
      { place: "all", items: [item("ntp", FRG, [m("m"), m("n"), m("o")]), item("logging", FRG2, [m("n")], "base")] },
      { place: "controlplane", items: [] },
      { place: "worker", items: [item("labels", FRG, [m("n"), m("o")])] },
    ],
    machines: [
      covered("m", "cp1", "controlplane", "read"),
      covered("n", "w1", "worker", "hidden", [{ fragment: "disk", revision: FRG2, revisionNumber: 1, profile: null }]),
      covered("o", "w2", "worker", "not-read"),
    ],
    ...more,
  });
  const section = (name: string) => box.querySelector(`section[aria-label="${name}"]`)?.textContent ?? "";
  const show = async (more: Record<string, unknown> = {}) => {
    served[`${LIST}/${R2}`] = detail(more);
    await open(`${LIST}/${R2}`);
  };

  test("shows the three places, each fragment with its revision, and the machines where not all of the place get it", async () => {
    await show();
    expect(box.querySelector("h2")?.textContent).toBe("Version 2");
    expect(section("All machines")).toContain("ntp, version 3");
    expect(section("All machines")).not.toContain("ntp, version 3, only");
    expect(section("All machines")).toContain("logging, version 3 from profile base, only w1");
    expect([...box.querySelectorAll("section h3")].slice(0, 3).map((h) => h.textContent)).toEqual(["All machines", "Control planes", "Workers"]);
    expect(section("Control planes")).toContain("Nothing is attached here.");
    expect(section("Workers")).toContain("labels, version 3");
    expect(section("Workers")).not.toContain("only");
    expect(link("ntp, version 3")).toBe(`/fragment-revisions/${FRG}`);
    // A release whose title is not read is linked all the same, and no identifier stands on the page.
    expect(link("this version's release")).toBe(`/releases/${R2}`);
    expect(text()).not.toContain(R2);
  });

  test("links the release by its title", async () => {
    served[`/releases/${R2}`] = { id: R2, draft: id("drf", "h"), publishedAt: "2026-12-07T10:12:00Z" };
    served[`/drafts/${id("drf", "h")}`] = { title: "Add NTP" };
    served[`${LIST}/${R2}`] = detail();
    // A client of its own: titles are kept per client, and an earlier case found no release.
    await mount(view(`${LIST}/${R2}`, "", () => {}) as ReactNode, { ...reads, client: { read } as unknown as Reads["client"] });
    const title = box.querySelector("small a");
    expect(title?.textContent).toContain("Add NTP, published 7 Dec 2026");
    expect(title?.getAttribute("href")).toBe(`/releases/${R2}`);
    expect(text()).not.toContain(R2);
  });

  test("shows each machine with what stands on it alone and what the reader has of its own text", async () => {
    await show();
    expect(rows()).toEqual([
      ["cp1", "control plane", "nothing", "Imported configuration of cp1"],
      ["w1", "worker", "disk, version 1", "A warden hid the stored copy."],
      ["w2", "worker", "nothing", "You may not read it."],
    ]);
    expect(link("Imported configuration of cp1")).toBe(`/import-base-revisions/${IBR}`);
    expect(box.innerHTML).not.toContain("synthetic-own-text");
  });

  test("names two unnamed machines of one address apart, the same way in a place's line and in the table", async () => {
    const at = (c: string, node: string) => ({ ...machine(c, "", 2, 2), talosEndpoint: "192.0.2.7:50000", hardware: { talosNodeId: node } });
    served[MACHINES] = { items: [at("n", "aaaa1111"), at("o", "bbbb2222")] };
    await show({ machines: [covered("n", "", "worker", "read"), covered("o", "", "worker", "not-read")] });
    const named = rows().map((r) => r[0]);
    expect(named).toEqual(["192.0.2.7 (node aaaa1111)", "192.0.2.7 (node bbbb2222)"]);
    expect(section("All machines")).toContain(`logging, version 3 from profile base, only ${named[0]}`);
    expect(link(`Imported configuration of ${named[0]}`)).toBe(`/import-base-revisions/${IBR}`);
  });

  test("says where no machine of the version stands at a place, and where a version covers none", async () => {
    await show({ places: [{ place: "all", items: [] }, { place: "controlplane", items: [] }, { place: "worker", items: [] }], machines: [] });
    expect(section("Workers")).toContain("No machine of this version stands here.");
    expect(text()).toContain("This version covers no machine.");
  });
});
