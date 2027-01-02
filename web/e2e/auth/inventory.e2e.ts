// PAGE-01, PAGE-02 (conformance/cases/) and the machines and clusters views: the fixture page
// against a disposable deployment through the injector, with synthetic clusters and machines
// recorded through the API as h-importer (a warden). The deployment has no Talos node, so W3's machine and
// observation reads with drift, releases and observations are synthetic bodies the injector
// serves in place of the server's, typed by the generated API types.
import { randomBytes } from "node:crypto";
import { $, $$, browser, expect } from "@wdio/globals";
import type { components } from "../../src/api/v1";
import { REVOKED } from "../../src/app.tsx";
import { FROZEN, HEALTH, type Observation, sentences } from "../../src/machine.tsx";
import type { Machine } from "../../src/machines.tsx";
import { EPOCH_CHANGED, TRANSPORT_FAILURE } from "../../src/request.ts";
import { EMPTY_NOTE, NO_PROVENANCE, PROVENANCE_LIMIT } from "../../src/review.tsx";
import { WITHHELD } from "../../src/states.tsx";
import { CONTROL, FIXTURE_PAGE } from "../auth.conf.ts";
import type { Faults } from "../injector.ts";
import { absent, answers, eventually, faults, fixtureSignIn as signInAt, focusSettles, fromTitle, holding, itNarrow, measure, mint, mirrored, narrow, newTab, onMain, overflows, param, release, seen, storageEmpty, tab, tabTo, where } from "./helpers.ts";

const SERVER = /^Server .+, API revision \d+$/;

// The root shows the cluster list (console pages §2.1, ginsys/bronzeward#1408), so the cases about the machine list open at `/machines`.
// The case that reads the root says so with `signInAt`.
const fixtureSignIn = (human: string, flags: Record<string, string> = {}, f: Faults = {}) => signInAt(human, flags, f, "/machines");

async function disposable(q = "start=normal"): Promise<string> {
  const res = await fetch(`${CONTROL}/disposable?${q}`, { method: "POST" });
  expect(res.status).toBe(200);
  return res.text();
}

let keys = 0;
async function write(at: string, path: string, body: object, human = "h-importer"): Promise<{ id: string }> {
  const res = await fetch(`${at}/api/v1${path}`, {
    method: "POST",
    headers: { Authorization: `Bearer ${mint(human)}`, "Content-Type": "application/json", "Idempotency-Key": `inventory-${Date.now()}-${keys++}` },
    body: JSON.stringify(body),
  });
  expect(res.status).toBe(201);
  return (await res.json()) as { id: string };
}

// Synthetic values only: a random cluster ID and documentation-range endpoints.
const cluster = (at: string, name: string) =>
  write(at, "/clusters", { name, endpoint: `https://${name}.example.test:6443`, contract: "v1.14", talosClusterId: randomBytes(32).toString("base64url") + "=" });
// The first machine `machines` records has no name, so every page names it by this address (client contracts A9).
const ADDRESS = "192.0.2.1";
async function machines(at: string, cl: string, n: number, from = 0): Promise<string[]> {
  const ids: string[] = [];
  for (let i = from; i < from + n; i++) {
    ids.push((await write(at, "/machines", { cluster: cl, talosNodeId: `synthetic-node-${i}`, platform: "metal", talosEndpoint: `192.0.2.${i % 250 + 1}:50000` })).id);
  }
  return ids.sort();
}

const rows = async () => $$("main tbody tr th a").map(async (a) => ((await a.getAttribute("href")) ?? "").split("/").pop() ?? null);
const count = () => $('[data-testid="count"]').getText();
const shows = (n: number) => browser.waitUntil(async () => (await rows()).length === n, { timeout: 20_000, timeoutMsg: `the list did not show ${n} rows` });
// The page has asked the injector for `path` at least `n` times since this sign-in.
const asked = (path: string, n: number) =>
  browser.waitUntil(async () => (await seen()).filter((p) => p === path).length >= n, { timeout: 20_000, timeoutMsg: `${path} was not asked ${n} times` });
// Read in the page on each try: one state's message replaces the element of the one before it.
const statusIs = (text: string) =>
  browser.waitUntil(async () => (await browser.execute(() => document.querySelector('[data-testid="status"]')?.textContent ?? "")) === text, { timeout: 20_000, timeoutMsg: `the status did not show ${text}` });

describe("the machines", () => {
  it("the first page is the cluster list: each cluster with its state, count and next step, and the root marks Clusters current [step quick-start-web.4]", async () => {
    const at = await disposable();
    // Three states: a machine recorded and never imported, a frozen machine, and no machine at all.
    const [a, b] = [await cluster(at, "lab-a"), await cluster(at, "lab-b")];
    await cluster(at, "lab-c");
    await machines(at, a.id, 1);
    const [frozen] = await machines(at, b.id, 1, 1);
    await write(at, `/machines/${frozen}/freezes`, { reason: "synthetic incident" });
    expect(await signInAt("h-viewer", {}, { upstream: at })).toMatch(SERVER);
    await expect($("main h2")).toHaveText("Clusters", { wait: 20_000 });
    expect(await where()).toBe(`${FIXTURE_PAGE}/`);
    expect(await $('nav[aria-label="Main"]').$("a=Clusters").getAttribute("aria-current")).toBe("page");
    expect(await $$("main thead th").map((th) => th.getText())).toEqual(["Cluster", "State", "Machines", "Next step", "Kubernetes endpoint"]);
    // Each row's state and step come from its machines' positions, read for the row.
    const cells = async (name: string) => $("main tbody").$(`a=${name}`).parentElement().parentElement().$$("td").map((td) => td.getText());
    await browser.waitUntil(async () => !(await $("main").getText()).includes("Loading each machine's state"), { timeout: 20_000, timeoutMsg: "a row was still reading its machines" });
    expect(await cells("lab-a")).toEqual([expect.stringContaining("1 not imported"), "1", expect.stringContaining("not imported yet"), "https://lab-a.example.test:6443"]);
    expect(await cells("lab-b")).toEqual([expect.stringContaining("1 frozen"), "1", expect.stringContaining("frozen"), "https://lab-b.example.test:6443"]);
    expect(await cells("lab-c")).toEqual([expect.stringContaining("No machine recorded"), "0", "Connect with a talosconfig, or add one.", "https://lab-c.example.test:6443"]);
    await $("main tbody").$("a=lab-a").click();
    await expect($("main h2")).toHaveText("lab-a");
  });

  it("empty: a deployment with no machine says so, as a status message [step quick-start-web.4]", async () => {
    const at = await disposable();
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at })).toMatch(SERVER);
    await expect($('[data-testid="status"]')).toHaveText("No machines recorded yet.");
    expect(await $('[data-testid="status"]').getAttribute("role")).toBeNull();
    expect(await mirrored()).toContain("No machines recorded yet.");
    await expect($("main h2")).toHaveText("Machines");
  });

  it("W2: endpoint, node ID and state per machine; the state filter in the browser, the cluster filter on the server, both in the query [step quick-start-web.4] [step inventory-1.1] [step inventory-1.2] [step inventory-1.4]", async () => {
    const at = await disposable();
    const [a, b] = [await cluster(at, "lab-a"), await cluster(at, "lab-b")];
    const ids = await machines(at, a.id, 3);
    const other = await machines(at, b.id, 1, 3);
    await write(at, `/machines/${ids[0]}/freezes`, { reason: "synthetic incident" });
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at })).toMatch(SERVER);
    await shows(4);
    expect(await count()).toBe("Showing 4 of 4.");
    // Each row's state is its machine's position, read after the list.
    await browser.waitUntil(async () => !(await $("main").getText()).includes("Reading state"), { timeout: 20_000, timeoutMsg: "a row was still reading its state" });
    const row = await $(`a[href$="/${ids[0]}"]`).parentElement().parentElement().$$("td").map((td) => td.getText());
    expect(row).toEqual([expect.stringMatching(/^192\.0\.2\.\d+:50000$/), "not read", expect.stringMatching(/^node synthetic-node-\d$/), "none", "none", "none", expect.stringMatching(/^\S Frozen/)]);
    await $("label*=State").$("select").selectByAttribute("value", "frozen");
    await shows(1);
    expect(await rows()).toEqual([ids[0]]);
    expect(await count()).toBe("Showing 1 of 4.");
    expect(await param("state")).toBe("frozen");
    await $("label*=Cluster").$("select").selectByVisibleText("lab-b");
    await expect($('[data-testid="status"]')).toHaveText("No machine matches this filter.", { wait: 20_000 });
    await $("label*=State").$("select").selectByAttribute("value", "");
    await shows(1);
    expect(await rows()).toEqual(other);
    expect(await param("cluster")).toBe(b.id);
    expect(await answers()).toContain(`/machines?cluster=${b.id} 200`);
    await expect($("main")).toHaveText(expect.stringContaining("Health is not checked."));
  });

  it("links: a machine's path opens its item, in the page, after a reload and after sign-in in a new tab [step inventory-1.3]", async () => {
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    const [id] = await machines(at, cl.id, 1);
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at })).toMatch(SERVER);
    await $(`a[href$="/${id}"]`).click();
    await expect($("main h2")).toHaveText(`Machine ${ADDRESS}`);
    expect(await where()).toBe(`${FIXTURE_PAGE}/machines/${id}`);
    // A machine just recorded has no Desired and no Applied: the page says it is not adopted and offers the import.
    await expect($('[data-testid="next-step"]')).toHaveText(expect.stringContaining("Not adopted yet"), { wait: 20_000 });
    // This sign-in is a viewer: the bar's button is off and names the role an import needs.
    await expect($('[data-testid="next-step"]').$("button=Import this machine")).toBeDisabled();
    await expect($('[data-testid="next-step"]')).toHaveText(expect.stringContaining("Needs warden"));
    // The line above the title names the cluster, then the Machines list of it (ginsys/bronzeward#1352).
    // The cluster's name is a read of its own: wait for it before asserting the sequence.
    await expect($('nav[aria-label="Where you are"]').$("a=lab-a")).toBeDisplayed({ wait: 20_000 });
    expect(await $('nav[aria-label="Where you are"]').$$("a").map((a) => a.getText())).toEqual(["Clusters", "lab-a", "Machines"]);
    await $('nav[aria-label="Where you are"]').$("a=lab-a").click();
    await expect($("main h2")).toHaveText("lab-a");
    // The Clusters entry of the main navigation lists the clusters, and a cluster's page shows its machines, with one
    // next step, and its open drafts (ginsys/bronzeward#1352).
    await nav("Clusters");
    await (await listed("a=lab-a")).click();
    await expect($("main h2")).toHaveText("lab-a");
    await expect($("main").$("h3=Machines (1)")).toBeDisplayed({ wait: 20_000 });
    await expect($("main").$("h3=Open drafts")).toBeDisplayed();
    await expect($('[data-testid="next-step-bar"]')).toHaveText(expect.stringContaining("1 machine is not imported yet."), { wait: 20_000 });
    await expect($(`main table a[href="/machines/${id}"]`)).toBeDisplayed();
    // A new tab on the path takes this tab's sign-in (B1); over WebDriver BiDi newWindow does not
    // switch to it.
    const first = await browser.getWindowHandle();
    await newTab(`${FIXTURE_PAGE}/machines/${id}`);
    await expect($("main h2")).toHaveText(`Machine ${ADDRESS}`, { wait: 20_000 });
    expect(await where()).toBe(`${FIXTURE_PAGE}/machines/${id}`);
    await browser.closeWindow();
    await browser.switchToWindow(first);
    // Loaded with no other tab open, the page signs in again (the token is in memory only) and
    // returns to the path (B2).
    await browser.url(`${FIXTURE_PAGE}/clusters/${cl.id}`);
    await expect($("main h2")).toHaveText("lab-a", { wait: 20_000 });
    expect(await where()).toBe(`${FIXTURE_PAGE}/clusters/${cl.id}`);
  });

  // inventory.md, the first web steps list, step 3: a person with the `warden` role also sees the cluster's Talos access line.
  // What the line says is the secret store's answer, which this deployment's store may refuse (the injector never replaces a
  // refusal): the case reads that the line is there for a warden, and that it is not for an author on the same page.
  async function clusterPage(human: string) {
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    expect(await fixtureSignIn(human, {}, { upstream: at })).toMatch(SERVER);
    await nav("Clusters");
    await (await listed("a=lab-a")).click();
    await expect($("main h2")).toHaveText("lab-a");
    await expect($("main").$("h3=Machines (0)")).toBeDisplayed({ wait: 20_000 });
  }

  it("a cluster's page shows a warden the Talos access line [step inventory-1.3]", async () => {
    await clusterPage("h-importer");
    // Each sentence the line can say (web/src/talosaccess.tsx) names the key; the one for a read still under way does not.
    await expect($('[data-testid="talos-access"]')).toHaveText(expect.stringMatching(/Talos access key (held|not supplied|was deleted)|Cannot tell whether the Talos access key/), { wait: 20_000 });
  });

  it("a cluster's page shows an author no Talos access line [step inventory-1.3]", async () => {
    await clusterPage("h-author");
    // The page is loaded (its Machines heading was awaited) and the warden's case above shows the line on the same page.
    await absent(() => $('[data-testid="talos-access"]').isExisting(), "the Talos access line for an author");
  });

  // inventory.md, the second web steps list, step 1: the button is off for a person without `warden`, with the reason.
  it("Add machine is off for a viewer, with its reason [step inventory-2.1]", async () => {
    const at = await disposable();
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at })).toMatch(SERVER);
    await expect($("main").$("button=Add machine")).toBeDisabled({ wait: 20_000 });
    await expect($("main")).toHaveText(expect.stringContaining("Needs warden"));
  });

  it("a delayed answer after a filter change is not rendered", async () => {
    const at = await disposable();
    const [a, b] = [await cluster(at, "lab-a"), await cluster(at, "lab-b")];
    await machines(at, a.id, 2);
    const late = await machines(at, b.id, 1, 2);
    // The unfiltered list is held 6 s; the filtered one answers at once.
    expect((await fetch(`${CONTROL}/next?human=h-viewer`)).ok).toBe(true);
    await faults({ upstream: at, hold: { path: "/machines", query: "", ms: 6000 } });
    await browser.url(`${FIXTURE_PAGE}/machines`);
    await $("label*=Cluster").$("select").$("option=lab-b").waitForExist({ timeout: 20_000 });
    await $("label*=Cluster").$("select").selectByVisibleText("lab-b");
    await shows(1);
    await browser.waitUntil(async () => (await answers()).includes("/machines 200"), { timeout: 20_000, timeoutMsg: "the held answer did not arrive" });
    await browser.pause(500);
    expect(await rows()).toEqual(late);
    expect(await count()).toBe("Showing 1 of 1.");
  });

  it("a state filter changed while the list is read reads it again under the new filter", async () => {
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    const ids = await machines(at, cl.id, 2);
    await write(at, `/machines/${ids[1]}/freezes`, { reason: "synthetic incident" });
    // The list's answers are held until released. From one state filter to another the server's
    // query and the read of every page stay the same; only the view changes, and the client
    // discards the answer read under the old one, so the list is asked again before any answers.
    expect((await fetch(`${CONTROL}/next?human=h-viewer`)).ok).toBe(true);
    await faults({ upstream: at, held: "/machines" });
    await browser.url(`${FIXTURE_PAGE}/machines?state=pending`);
    await asked("/machines", 1);
    await statusIs("Loading machines");
    await $("label*=State").$("select").selectByAttribute("value", "frozen");
    await asked("/machines", 2);
    await release();
    await shows(1);
    expect(await rows()).toEqual([ids[1]]);
    expect(await count()).toBe("Showing 1 of 2.");
  });

  it("a refresh keeps the list shown: a read again without answer leaves it under the offline banner", async () => {
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    const ids = await machines(at, cl.id, 2);
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at })).toMatch(SERVER);
    await shows(2);
    // Every row's state is read before the faults are set, so no answer of that round comes after.
    await browser.waitUntil(async () => !(await $("main tbody").getText()).includes("Reading state"), { timeoutMsg: "the rows' states were not read" });
    // The online event reads every resource again: the list's read finds no answer, and the
    // identity's, the cluster filter's and the rows' answers are held until after, so none ends the banner.
    await faults({ upstream: at, redirect: "/machines", held: ["/identity", "/clusters", ...ids.map((id) => `/machines/${id}/position`)] });
    await browser.execute(() => void dispatchEvent(new Event("online")));
    await $('[data-testid="offline"]').waitForExist({ timeout: 10_000 });
    expect(await rows()).toEqual(ids);
    await absent(() => $('[data-testid="status"]').isExisting(), "a status line while the list is kept under the banner");
    await faults({ upstream: at });
    await release();
  });

  it("each list keeps its own data: the machine list's first read without answer is disconnected, though the cluster filter's answered", async () => {
    const at = await disposable();
    await cluster(at, "lab-a");
    // The machine list's read is held until the cluster filter shows its answer, then finds none.
    expect((await fetch(`${CONTROL}/next?human=h-viewer`)).ok).toBe(true);
    await faults({ upstream: at, redirect: "/machines", held: "/machines" });
    await browser.url(`${FIXTURE_PAGE}/machines`);
    await asked("/machines", 1);
    await $("label*=Cluster").$("select").$("option=lab-a").waitForExist({ timeout: 20_000 });
    await release();
    await statusIs(TRANSPORT_FAILURE);
    await absent(() => $('[data-testid="offline"]').isExisting(), "the offline banner after a first read with no answer");
  });

  it("a cluster filter in the query stays shown while the clusters are not read, and their read without answer is shown", async () => {
    const at = await disposable();
    const [a, b] = [await cluster(at, "lab-a"), await cluster(at, "lab-b")];
    const [id] = await machines(at, a.id, 1);
    await machines(at, b.id, 1, 1);
    // A deep link filtered to lab-a; the cluster filter's read is held, then finds no answer.
    expect((await fetch(`${CONTROL}/next?human=h-viewer`)).ok).toBe(true);
    await faults({ upstream: at, redirect: "/clusters", held: "/clusters" });
    await browser.url(`${FIXTURE_PAGE}/machines?cluster=${a.id}`);
    await asked("/clusters", 1);
    await shows(1);
    expect(await rows()).toEqual([id]);
    const select = $("label*=Cluster").$("select");
    expect(await select.getValue()).toBe(a.id);
    await release();
    await statusIs(TRANSPORT_FAILURE);
    expect(await select.getValue()).toBe(a.id);
    expect(await rows()).toEqual([id]);
  });

  it("a refresh holds Show more: while the list is read again, no next page is read", async () => {
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    await machines(at, cl.id, 60);
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at })).toMatch(SERVER);
    await shows(50);
    // The online event reads the list again, held until released; the 50 rows stay shown.
    await faults({ upstream: at, held: "/machines" });
    await browser.execute(() => void dispatchEvent(new Event("online")));
    await asked("/machines", 2);
    await expect($("button=Show more")).toBeDisabled();
    await browser.execute(() => document.querySelector<HTMLButtonElement>('[data-testid="count"] button')!.click());
    await release();
    await expect($("button=Show more")).toBeEnabled({ wait: 10_000 });
    expect((await seen()).filter((p) => p === "/machines")).toHaveLength(2);
    expect(await count()).toBe("Showing 50; more pages to read. Show more");
  });

  it("a revocation on a next page a refresh superseded still ends the page", async () => {
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    await machines(at, cl.id, 60);
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at })).toMatch(SERVER);
    await shows(50);
    // The next page is held and then refused identity-revoked; the online event's newer reads
    // answer first, so only the superseded read carries the revocation.
    await faults({ upstream: at, held: "/machines", revoked: "/machines" });
    await $("button=Show more").click();
    await asked("/machines", 2);
    await faults({ upstream: at });
    await browser.execute(() => void dispatchEvent(new Event("online")));
    // The read again is the third list request and the second first-page answer.
    await asked("/machines", 3);
    await browser.waitUntil(async () => (await answers()).filter((a) => a === "/machines 200").length === 2, { timeout: 20_000, timeoutMsg: "the newer list read did not answer" });
    await release();
    await statusIs(REVOKED);
    await absent(() => $('[data-testid="principal"]').isExisting(), "the principal after the revocation");
  });
});

const texts = (sel: string) => $$(sel).map((el) => el.getText());
const timelineReads = async (id: string) => (await answers()).filter((a) => a.startsWith(`/machines/${id}/timeline`)).length;

describe("the machine detail (W3)", () => {
  it("the §2.4 sentences, each observation's unread causes and the timeline, never a healthy state", async () => {
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    const [id] = await machines(at, cl.id, 1);
    await write(at, `/machines/${id}/freezes`, { reason: "synthetic incident" });
    // Synthetic reads: the drift opened by obs_k, observed (highest basis that read the digest)
    // obs_m equal to the selected release, and a later read obs_p that could not read.
    const rel = (c: string) => `rel_${c.repeat(26)}`;
    const obs = (c: string, basis: number, at: string, unread: Observation["unread"] = {}): Observation => ({
      id: `obs_${c.repeat(26)}`, machine: id!, basis, revision: basis + 1, purpose: "scheduled", publicationGeneration: null, plan: null,
      operation: null, endpoint: "192.0.2.1:50000", controller: `ctl_${"c".repeat(26)}`, startedAt: at, at, access: null, smbiosUuid: null,
      talosNodeId: "synthetic-node-0", talosClusterId: null, assignmentEvidence: null, runningVersion: null, resourceVersion: null, health: null, unread,
    });
    const k = obs("k", 2, "2026-10-26T08:41:00Z");
    const m1 = obs("m", 4, "2026-10-26T08:46:00Z");
    const p = obs("p", 5, "2026-10-26T08:51:00Z", { configDigest: { code: "unreachable", cause: "node unreachable" } });
    const machine: Machine = {
      id: id!, cluster: cl.id, name: null, role: null, hardware: { smbiosUuid: null, talosNodeId: "synthetic-node-0", serial: null }, platform: "metal", talosEndpoint: "192.0.2.1:50000",
      desired: rel("b"), applied: { release: rel("a"), source: "operation", importBase: null }, pendingConvergence: true, formOnly: false, contentEqual: false, shouldRunVersion: 2, runsVersion: 1, runsAsImported: false, runningTalos: null,
      observed: { observation: m1.id, at: m1.at, release: rel("b") }, frozen: true, scopeState: "normal",
      openDrift: { revision: 3, observation: k.id, lastObservation: m1.id, lateLanding: null },
    };
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at, bodies: { [`/machines/${id}`]: machine, [`/machines/${id}/observations`]: { items: [k, m1, p] } } })).toMatch(SERVER);
    await $(`a[href$="/${id}"]`).click();
    await expect($("main h2")).toHaveText(`Machine ${ADDRESS}`);
    // The sentences of the observations come with their read, after the machine's: wait for all of them.
    const want = sentences(machine, [p, m1, k]);
    await browser.waitUntil(async () => (await $$('[data-testid="sentences"] li').length) === want.length, { timeout: 20_000, timeoutMsg: `the sentences did not all appear (${want.length} expected)` });
    const said = await texts('[data-testid="sentences"] li');
    expect(said).toEqual(want);
    expect(said[0]).toMatch(new RegExp(`^Changed on the machine since 2026-10-2\\d \\d\\d:\\d\\d: a read differed from what Bronzeward last verified \\(\\(name not read\\)\\)\\.$`));
    expect(said).toContain("It equals the selected release; that does not close the drift.");
    expect(said).toEqual(expect.arrayContaining([expect.stringMatching(/^The latest read at 2026-10-2\d \d\d:\d\d could not read: configDigest \(node unreachable\)\.$/)]));
    // The observed read's attribution is shown under the open drift too (#423 C5).
    expect(await $('[data-testid="observed"]').getText()).toMatch(new RegExp(`^read at 2026-10-2\\d \\d\\d:\\d\\d: attributed to name unavailable$`));
    expect(said.at(-1)).toBe(HEALTH);
    // once: `said` is the snapshot asserted equal to the expected sentences above; the release-not-applied-yet sentence is not stated while the drift is open (§2.4).
    expect(said.join(" ")).not.toContain("Release not applied yet");
    expect(await texts('[data-testid="observations"] tbody tr td:last-child')).toEqual(["configDigest (node unreachable)", "nothing", "nothing"]);
    // The principal is the identity Bronzeward recorded for h-importer, named by GET /principals (G23).
    await expect($('[data-testid="timeline"]')).toHaveText(expect.stringMatching(/freeze (you|an operator with no name on record, subject h-\S+ at \S+) author "synthetic incident"/), { wait: 20_000 });
    await absent(async () => /healthy|converged/i.test(await $("main").getText()), "a health or convergence word while the drift is open");
  });

  it("a machine never read: the absent fields said so, without a time; the timeline polled every 5 s or slower while shown", async function () {
    this.timeout(90_000);
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    const [id] = await machines(at, cl.id, 1);
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at })).toMatch(SERVER);
    await $(`a[href$="/${id}"]`).click();
    await expect($("main h2")).toHaveText(`Machine ${ADDRESS}`);
    expect(await texts('[data-testid="sentences"] li')).toEqual(["No configuration read recorded.", "Not applied or adopted by Bronzeward.", "No release selected.", HEALTH]);
    await expect($("main")).toHaveText(expect.stringContaining("No observation recorded."));
    // A freeze made outside the page reaches the shown timeline by a poll.
    await write(at, `/machines/${id}/freezes`, { reason: "synthetic poll check" });
    await expect($('[data-testid="timeline"]')).toHaveText(expect.stringContaining('"synthetic poll check"'), { wait: 20_000 });
    const before = await timelineReads(id!);
    await browser.pause(11_000);
    const polled = (await timelineReads(id!)) - before;
    expect(polled).toBeGreaterThanOrEqual(1);
    expect(polled).toBeLessThanOrEqual(3);
    // Off screen, no more polls.
    await $('nav[aria-label="Main"]').$("a=Machines").click();
    await expect($("main h2")).toHaveText("Machines");
    await browser.pause(1000); // a poll sent just before leaving is still answered
    const left = await timelineReads(id!);
    await browser.pause(6_000);
    expect(await timelineReads(id!)).toBe(left);
  });

  it("#423 C4: Back/Forward to the same machine under another query while a timeline poll is in flight keeps the timeline polled", async function () {
    this.timeout(90_000);
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    const [id] = await machines(at, cl.id, 1);
    const path = `/machines/${id}/timeline`;
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at })).toMatch(SERVER);
    await $(`a[href$="/${id}"]`).click();
    await expect($("main h2")).toHaveText(`Machine ${ADDRESS}`);
    await expect($("main")).toHaveText(expect.stringContaining("No timeline entry recorded."));
    // The next poll is held; once the injector holds it, the view moves while it is in flight, so
    // the client discards its answer.
    await faults({ upstream: at, held: path });
    await browser.waitUntil(async () => (await holding()).includes(path), { timeout: 20_000, timeoutMsg: "no timeline poll was held" });
    await browser.execute((to: string) => {
      history.pushState(null, "", to);
      dispatchEvent(new PopStateEvent("popstate"));
    }, `/machines/${id}?from=c4`);
    await expect($("main h2")).toHaveText(`Machine ${ADDRESS}`);
    await faults({ upstream: at });
    await release();
    // The timeline still polls under the new view.
    const after = await timelineReads(id!);
    await browser.pause(11_000);
    expect((await timelineReads(id!)) - after).toBeGreaterThanOrEqual(1);
  });

  it("#443: a read without answer after a kept failure keeps the data under the banner; the answer that ends it reads the machine again once", async function () {
    this.timeout(90_000);
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    const [id] = await machines(at, cl.id, 1);
    const path = `/machines/${id}`;
    const machineReads = async () => (await seen()).filter((p) => p === path).length;
    // The injected 404, as Refused shows it.
    const refused = "Not read. This does not exist on this server.";
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at })).toMatch(SERVER);
    await $(`a[href$="/${id}"]`).click();
    await expect($('[data-testid="sentences"]')).toBeExisting({ wait: 20_000 });
    // A read again the server refuses: its failure above the machine kept.
    await faults({ upstream: at, missing: path });
    await browser.execute(() => void dispatchEvent(new Event("online")));
    await expect($("main")).toHaveText(expect.stringContaining(refused), { wait: 20_000 });
    // The next read finds no answer; every other read is held, so none ends the banner first.
    await faults({ upstream: at, redirect: path, held: ["/identity", `${path}/observations`, `${path}/timeline`, `${path}/position`] });
    await browser.execute(() => void dispatchEvent(new Event("online")));
    await $('[data-testid="offline"]').waitForExist({ timeout: 20_000 });
    const shown = await $("main").getText();
    expect(shown.split("Not read.").length - 1).toBe(1);
    expect(shown).toContain(refused);
    await absent(async () => (await $("main").getText()).includes(TRANSPORT_FAILURE), "the transport failure line beside the offline banner");
    expect(await $('[data-testid="sentences"]').isExisting()).toBe(true);
    // The held answers end the banner; W3 then reads the machine again, once, and shows its answer.
    const before = await machineReads();
    await faults({ upstream: at });
    await release();
    await $('[data-testid="offline"]').waitForExist({ timeout: 20_000, reverse: true });
    await browser.waitUntil(async () => (await machineReads()) === before + 1, { timeout: 20_000, timeoutMsg: "W3 did not read the machine again" });
    await eventually(async () => !(await $("main").getText()).includes(refused), "the refusal gone once W3 read the machine again", 20_000);
    await absent(async () => (await $("main").getText()).includes(refused), "the refusal after W3 read the machine again");
    await browser.pause(6_000);
    expect(await machineReads()).toBe(before + 1);
  });

  it("#375: the timeline's newest page first, never the whole timeline; Load older appends the older page and is gone at its start [step operation-tracking.4]", async function () {
    this.timeout(120_000);
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    const [id] = await machines(at, cl.id, 1);
    // More entries than the server's 50-entry page: freezes and unfreezes, each with its step.
    // h-all unfreezes: the deployment denies h-approver (AUTH-10).
    for (let i = 0; i < 30; i++) {
      await write(at, `/machines/${id}/freezes`, { reason: `synthetic step ${2 * i}` });
      await write(at, `/machines/${id}/unfreezes`, { reason: `synthetic step ${2 * i + 1}` }, "h-all");
    }
    const all = await fetch(`${at}/api/v1/machines/${id}/timeline?limit=500`, { headers: { Authorization: `Bearer ${mint("h-viewer")}` } });
    const total = ((await all.json()) as { items: unknown[] }).items.length;
    expect(total).toBeGreaterThan(50);
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at })).toMatch(SERVER);
    await $(`a[href$="/${id}"]`).click();
    await expect($("main h2")).toHaveText(`Machine ${ADDRESS}`);
    const entries = () => $$('[data-testid="timeline"] tbody tr');
    await browser.waitUntil(async () => (await entries().length) === 50, { timeout: 20_000, timeoutMsg: "the timeline did not show its newest page" });
    const steps = async () => (await texts('[data-testid="timeline"] tbody tr td:last-child')).map((t) => /synthetic step (\d+)/.exec(t)?.[1]).filter((s) => s !== undefined).map(Number);
    const newest = await steps();
    expect(newest[0]).toBe(59);
    expect(newest).toEqual([...newest].sort((x, y) => y - x));
    // One request read that page, newest first; the polls read on from its tail, not from the start.
    const reads = (await answers()).filter((a) => a.startsWith(`/machines/${id}/timeline`));
    expect(reads[0]).toBe(`/machines/${id}/timeline?order=newest 200`);
    expect(reads.slice(1).every((a) => /\?cursor=\S+ 200$/.test(a))).toBe(true);
    await $("button=Load older").click();
    await browser.waitUntil(async () => (await entries().length) === total, { timeout: 20_000, timeoutMsg: "Load older did not append the older page" });
    const shown = await steps();
    expect(shown.slice(0, newest.length)).toEqual(newest);
    expect(shown).toEqual([...shown].sort((x, y) => y - x));
    expect(shown.at(-1)).toBe(0);
    expect((await answers()).filter((a) => a.startsWith(`/machines/${id}/timeline?order=newest&cursor=`))).toHaveLength(1);
    await absent(() => $("button=Load older").isExisting(), "Load older at the timeline's start");
  });

  it("#424 item 2: a poll with new timeline entries reads the machine and its observations again; the Frozen line and the Observed row follow", async function () {
    this.timeout(90_000);
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    const [id] = await machines(at, cl.id, 1);
    const obs = (c: string, basis: number, when: string): Observation => ({
      id: `obs_${c.repeat(26)}`, machine: id!, basis, revision: basis + 1, purpose: "scheduled", publicationGeneration: null, plan: null,
      operation: null, endpoint: "192.0.2.1:50000", controller: `ctl_${"c".repeat(26)}`, startedAt: when, at: when, access: null, smbiosUuid: null,
      talosNodeId: "synthetic-node-0", talosClusterId: null, assignmentEvidence: null, runningVersion: null, resourceVersion: null, health: null, unread: {},
    });
    const [m1, m2] = [obs("m", 2, "2026-10-26T08:46:00Z"), obs("n", 3, "2026-10-26T08:51:00Z")];
    const machine = (o: Observation, frozen: boolean): Machine => ({
      id: id!, cluster: cl.id, name: null, role: null, hardware: { smbiosUuid: null, talosNodeId: "synthetic-node-0", serial: null }, platform: "metal", talosEndpoint: "192.0.2.1:50000",
      desired: null, applied: null, pendingConvergence: false, formOnly: false, contentEqual: false, shouldRunVersion: null, runsVersion: null, runsAsImported: false, runningTalos: null, observed: { observation: o.id, at: o.at, release: null }, frozen, scopeState: "normal", openDrift: null,
    });
    const bodies = (o: Observation[], frozen: boolean) => ({ [`/machines/${id}`]: machine(o[0]!, frozen), [`/machines/${id}/observations`]: { items: o } });
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at, bodies: bodies([m1], false) })).toMatch(SERVER);
    await $(`a[href$="/${id}"]`).click();
    await expect($("main h2")).toHaveText(`Machine ${ADDRESS}`);
    // The sentences come with their own read, after the machine's: with none shown yet, the Frozen line would be absent for any reason.
    await browser.waitUntil(async () => (await texts('[data-testid="sentences"] li')).length > 0, { timeout: 20_000, timeoutMsg: "the sentences did not appear" });
    await absent(async () => (await texts('[data-testid="sentences"] li')).includes(FROZEN), "the Frozen line before the freeze");
    const observedAtStart = await $('[data-testid="observed"]').getText();
    expect(observedAtStart).toContain("read at ");
    const reads = async () => (await answers()).filter((a) => a === `/machines/${id} 200`).length;
    const before = await reads();
    // The first timeline read must end before the freeze: a first read that already holds it is no advance.
    const timelineRead = async () => (await $('[data-testid="timeline"]').isExisting()) || (await $("main").getText()).includes("No timeline entry recorded.");
    await browser.waitUntil(timelineRead, { timeout: 20_000, timeoutMsg: "the first timeline read did not end" });
    // A freeze recorded outside the page, and a later read, reach the page by the timeline's poll.
    await faults({ upstream: at, bodies: bodies([m2, m1], true) });
    await write(at, `/machines/${id}/freezes`, { reason: "synthetic re-read check" });
    await expect($('[data-testid="timeline"]')).toHaveText(expect.stringContaining('"synthetic re-read check"'), { wait: 20_000 });
    await browser.waitUntil(async () => (await texts('[data-testid="sentences"] li')).includes(FROZEN), { timeout: 20_000, timeoutMsg: "the Frozen line did not follow the timeline" });
    // The Observed field moved to the newer read (m2, five minutes after m1): the same text would mean the page kept the old one.
    await browser.waitUntil(async () => {
      const now = await $('[data-testid="observed"]').getText();
      return now.startsWith("read at ") && now !== observedAtStart;
    }, { timeout: 20_000, timeoutMsg: "the Observed field did not follow the newer read" });
    // The observations are a read of their own: their answer can arrive after the machine's.
    await browser.waitUntil(async () => (await texts('[data-testid="observations"] tbody tr')).length === 2, { timeout: 20_000, timeoutMsg: "the observations did not follow the machine" });
    expect((await reads()) - before).toBeGreaterThanOrEqual(1);
    // The timeline went on polling, not read anew.
    expect((await answers()).filter((a) => a.startsWith(`/machines/${id}/timeline?order=newest`))).toHaveLength(1);
  });
});

describe("cursor pages", () => {
  it("PAGE-01: a list over three pages shows every item once, in order", async function () {
    this.timeout(120_000);
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    const ids = await machines(at, cl.id, 120);
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at })).toMatch(SERVER);
    await shows(50);
    expect(await count()).toBe("Showing 50; more pages to read. Show more");
    // One page at a time: while the next page is read (held until released), Show more is disabled
    // and a second click reads nothing.
    await faults({ upstream: at, held: "/machines" });
    await $("button=Show more").click();
    await asked("/machines", 2);
    await expect($("button=Show more")).toBeDisabled();
    await browser.execute(() => document.querySelector<HTMLButtonElement>('[data-testid="count"] button')!.click());
    await faults({ upstream: at });
    await release();
    await shows(100);
    expect((await answers()).filter((a) => a.startsWith("/machines?cursor="))).toHaveLength(1);
    await $("button=Show more").click();
    await shows(120);
    expect(await rows()).toEqual(ids);
    expect(await count()).toBe("Showing 120 of 120.");
    // The state filter reads every page first.
    await $("label*=State").$("select").selectByAttribute("value", "not-handed-over");
    await expect($('[data-testid="count"]')).toHaveText("Showing 120 of 120.", { wait: 20_000 });
    expect(await rows()).toEqual(ids);
  });

  it("PAGE-02: a cursor used after a recovery entry is refused 400 cursor-invalid; the list restarts and the change is shown", async function () {
    this.timeout(120_000);
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    const ids = await machines(at, cl.id, 60);
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at })).toMatch(SERVER);
    await shows(50);
    // The same database under a recovery start, and its entry (synthetic values only).
    expect(await disposable("start=recovery&keep")).toBe(at);
    const now = new Date(Date.now() - 60_000).toISOString();
    const entry = await fetch(`${at}/api/v1/recovery/entries`, {
      method: "POST",
      headers: { Authorization: `Bearer ${mint("h-recovery")}`, "Content-Type": "application/json", "Idempotency-Key": `page-02-${Date.now()}-entry` },
      body: JSON.stringify({ restored: [{ family: "database", backup: "synthetic-backup-page-02", takenAt: now }], stoppedAt: now, reason: "PAGE-02 synthetic restore" }),
    });
    expect(entry.status).toBe(201);
    await $("button=Show more").click();
    await expect($('[data-testid="epoch-changed"]')).toHaveText(`${EPOCH_CHANGED}.`, { wait: 20_000 });
    await shows(50);
    expect(await rows()).toEqual(ids.slice(0, 50));
    // The list's own reads; each row's position is read beside them.
    expect((await answers()).filter((a) => /^\/machines[? ]/.test(a))).toEqual(["/machines 200", expect.stringMatching(/^\/machines\?cursor=\S+ 400$/), "/machines 200"]);
    expect(await count()).toBe("Showing 50; more pages to read. Show more");
  });
});

// The read-only lists and items: the deployment's own empty lists and acts; sources, a release, a
// plan, an operation and a dependency as synthetic bodies (no publication runs on it), typed by the
// generated API types.
type S = components["schemas"];
const sid = (prefix: string, c: string) => `${prefix}_${c.repeat(26)}`;
const T0 = "2026-10-26T08:30:00Z";
function synthetic(cl: string, machine: string) {
  const author = sid("idn", "a");
  const frg: S["FragmentBody"] = { id: sid("frg", "f"), cluster: cl, scope: "cluster", name: "registries", layer: "cluster", revision: sid("frv", "r"), revisionNumber: 3, contract: null, headRevision: 3, createdAt: T0 };
  const frv: S["FragmentRevisionBody"] = {
    id: frg.revision!, number: 3, cluster: cl, name: "registries", layer: "cluster", contract: null, author, createdAt: T0,
    document: `machine:\n  registries:\n    config:\n      registry.example.test:\n        auth: {username: "${"x".repeat(120)}"}\n`,
    declarations: { references: { "registry/example-pass": { kind: "string", version: 1 } }, embedded: [] },
  };
  const rel: S["ReleaseBody"] = {
    id: sid("rel", "h"), cluster: cl, draft: sid("drf", "d"), draftRevision: 2, operation: sid("op", "p"), publishedBy: { principal: author, role: "publisher" }, publishedAt: T0,
    renderer: { contract: "v1.13", machineryVersion: "v1.13.6", machineryChecksum: "sha256:synthetic", kubernetesVersion: "v1.34.1" },
    sources: [{ kind: "fragment", scope: "cluster", head: frg.id, revision: frv.id, number: 3, headRevision: 3, previous: null, adoptionRevision: null }],
    machines: [{ machine, mode: "metal", review: "redacted", publicationObservation: sid("obs", "o"), hostname: { source: "none" } }],
  };
  const plan: S["PlanBody"] = {
    id: sid("pln", "q"), revision: 1, state: "proposed", committedOperation: null, approval: null, applyStart: null, awaitsApplyStart: false, applyWindow: null, cluster: cl, machine, release: rel.id, operation: "apply-config",
    mode: "no-reboot", assignmentRevision: sid("asr", "s"), desiredRelease: rel.id, baselineRevision: 4, driftRecord: null, route: "192.0.2.1:50000",
    maxObservationAgeSeconds: 300, checkValiditySeconds: 120, transportDeadlineSeconds: 60, verificationDeadlineSeconds: 600, maxAttempts: 3, rolloutLimit: 1,
    approvalPolicy: "one-approver", createdBy: { principal: author, role: "publisher" }, epoch: "ep_synthetic", timelineRevision: 7, createdAt: T0, expiresAt: "2026-10-27T08:30:00Z",
    evidence: {
      diff: { from: sid("rel", "g"), to: rel.id, withheld: false, unified: "--- applied\n+++ release\n machine:\n   nodeLabels:\n+    team: storage\n", fromFormOnly: false },
      validation: { result: "passed", at: "publication", contract: "v1.13", kubernetesVersion: "v1.34.1", machineryVersion: "v1.13.6", platformMode: "metal" },
      dryRun: { available: false, reason: "the PoC has none" },
    },
  };
  const op: S["OperationBody"] = {
    id: sid("op", "w"), kind: "apply-config", state: "unresolved", epoch: "ep_synthetic", lastEvent: 4, subject: { plan: plan.id, machine },
    createdBy: { principal: author, role: "warden" }, createdAt: T0, result: null, error: null,
    attempts: [{
      id: sid("att", "t"), number: 1, controller: "ctl-b", generation: 3, route: "192.0.2.1:50000", observation: sid("obs", "o"), transportDeadline: "2026-10-26T08:32:00Z",
      verificationDeadline: "2026-10-26T08:41:00Z", at: "2026-10-26T08:31:00Z", revision: 8, classification: null, response: null, accounting: null,
    }],
  };
  const dep: S["DependencyBody"] = {
    id: sid("dep", "e"), provider: "openbao", object: "registry/example-pass", version: 1, created: T0, class: "unknown", reason: "provider unreachable",
    firstRetainedAt: T0, unknownSince: "2026-10-26T08:40:00Z", observedFrom: "2026-10-26T08:40:00Z", recordedAt: "2026-10-26T08:41:00Z", stale: true,
  };
  const alert: S["AlertBody"] = {
    id: sid("dal", "l"), kind: "class-change", dependency: dep.id, provider: "openbao", object: dep.object, version: 1, created: T0, class: "unknown",
    reason: "provider unreachable", releases: [rel.id], deletion: null, observedFrom: dep.observedFrom, answerDate: null, epoch: "ep_synthetic", recordedAt: dep.recordedAt,
  };
  const page = <T,>(...items: T[]) => ({ items });
  const bodies: Record<string, unknown> = {
    "/fragments": page(frg), [`/fragments/${frg.id}`]: frg, [`/fragments/${frg.id}/revisions`]: page(frv), [`/fragment-revisions/${frv.id}`]: frv,
    "/releases": page(rel), [`/releases/${rel.id}`]: rel, "/plans": page(plan), [`/plans/${plan.id}`]: plan, "/operations": page(op), [`/operations/${op.id}`]: op,
    "/dependencies": { ...page(dep), lastPass: T0 } satisfies S["DependencyPage"], [`/dependencies/${dep.id}`]: dep, "/dependency-alerts": page(alert),
    [`/dependencies/${dep.id}/releases`]: page<S["DependencyReleaseBody"]>({ release: rel.id, cluster: cl, publishedAt: T0, records: [{ machine, kind: "effective" }] }),
    [`/dependencies/${dep.id}/alerts`]: page(alert),
  };
  return { frg, frv, rel, plan, op, dep, bodies };
}

const nav = async (title: string) => {
  await $('nav[aria-label="Main"]').$(`a=${title}`).click();
  await expect($("main h2")).toHaveText(title);
};
const loaded = () => browser.waitUntil(async () => !(await texts('main [data-testid="status"]')).some((t) => t.startsWith("Loading")), { timeout: 20_000, timeoutMsg: "a list was still loading" });
// A cluster's link in the list, once its rows have read their machines' states: the table is laid out again as they arrive, and a
// click on a link that moves can land beside it.
const listed = async (selector: string) => {
  const link = $("main tbody").$(selector);
  await expect(link).toBeExisting({ wait: 20_000 });
  await browser.waitUntil(async () => !(await $("main").getText()).includes("Loading each machine's state"), { timeout: 20_000, timeoutMsg: "a row was still reading its machines" });
  return link;
};


describe("the read-only lists and items", () => {
  it("empty lists are status messages; the audit lists the acts of real writes, principals named", async () => {
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at })).toMatch(SERVER);
    await nav("Library");
    await loaded();
    expect(await texts('main [data-testid="status"]')).toEqual(expect.arrayContaining([expect.stringMatching(/^No cluster you may see has a fragment of its own yet\. .* use Add fragment on a draft's page\./), expect.stringMatching(/^No cluster you may see has a profile of its own yet\. .* use Add profile on a draft's page\./), "No assignment recorded yet in a cluster you may see."]));
    // The dependencies moved to their own page (ginsys/bronzeward#1353).
    await nav("Dependencies");
    await loaded();
    expect(await texts('main [data-testid="status"]')).toEqual(expect.arrayContaining(["Nothing outside Bronzeward is needed yet.", "No alerts raised."]));
    await expect($('[data-testid="last-pass"]')).toHaveText(/^(Last completed monitor pass: .+|No monitor pass has completed yet)\.$/);
    for (const [page, empty] of [["Drafts and releases", "No releases published yet."], ["Plans", "No plan yet."], ["Operations", "Nothing has run yet."]] as const) {
      await nav(page);
      // Changes shows the drafts list's own status too, before the releases list's.
      await browser.waitUntil(async () => (await texts('main [data-testid="status"]')).includes(empty), { timeout: 20_000, timeoutMsg: `${page} did not show ${empty}` });
    }
    await nav("Audit");
    const row = $(`//main//tbody/tr[.//a[normalize-space()="lab-a"]]`);
    await expect(row).toHaveText(expect.stringContaining("Added a cluster"));
    // The names read answers after the row is drawn (G23): the cell shows the shortened identifier until then.
    await browser.waitUntil(async () => (await row.$$("td").map((td) => td.getText())).some((t) => /^(you|an operator with no name on record, subject h-\S+ at \S+) \(\w+\)$/.test(t)), { timeout: 20_000, timeoutMsg: "the audit row's Principal cell never showed the principal's name" });
  });

  it("keyboard only: every focus visible, the skip link, a filter, and each identifier's link opens its item at its path", async () => {
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    const [m] = await machines(at, cl.id, 1);
    const s = synthetic(cl.id, m!);
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at, bodies: s.bodies })).toMatch(SERVER);
    await fromTitle();
    expect((await tab(true)).text).toBe("Skip to the page");
    await browser.keys("Enter");
    await focusSettles(onMain, "the new page");
    // T2: from the skipped-to list, the machine and its three values. Each Tab walk waits for the
    // page's lists: a page shows its title before they arrive, and a Tab from a main that holds no
    // link yet leaves the page (ginsys/bronzeward#532).
    await loaded();
    await tabTo((f) => f.href?.endsWith(`/${m}`) === true, "the machine");
    await browser.keys("Enter");
    await expect($("main h2")).toHaveText(`Machine ${ADDRESS}`);
    await focusSettles(onMain, "the new page");
    await expect($("main dl")).toHaveText(expect.stringContaining("Desired"));
    // T1: Sign out is on the way to the navigation.
    await fromTitle();
    expect(await tabTo((f) => f.text === "Library", "the Sources link")).toContain("Sign out");
    await browser.keys("Enter");
    await expect($("main h2")).toHaveText("Library");
    await focusSettles(onMain, "the new page");
    expect(await where()).toBe(`${FIXTURE_PAGE}/sources`);
    await loaded();
    await tabTo((f) => f.href?.endsWith(`/${s.frg.id}`) === true, "the fragment");
    await browser.keys("Enter");
    await expect($("main h2")).toHaveText("Fragment registries");
    expect(await where()).toBe(`${FIXTURE_PAGE}/fragments/${s.frg.id}`);
    await loaded();
    await tabTo((f) => f.href?.endsWith(`/${s.frv.id}`) === true && f.tag === "A", "the revision");
    await browser.keys("Enter");
    await expect($("main h2")).toHaveText(expect.stringMatching(/^Fragment registries revision \d+, saved /));
    await expect($('[data-testid="document"]')).toHaveText(expect.stringContaining("registry.example.test"));
    await expect($("main")).toHaveText(expect.stringContaining("registry/example-pass"));
    // The sanitized-text notice (ginsys/bronzeward#988, operator experience §9 item 9) is a paragraph that comes
    // before the document in the reading order, and the document is described by it.
    await expect($('[data-testid="sanitized-notice"]')).toHaveText("This text is sanitized by the server, which cannot promise it holds no value nobody marked.");
    expect(
      await browser.execute(() => {
        const note = document.querySelector('[data-testid="sanitized-notice"]')!;
        const text = document.querySelector('[data-testid="document"]')!;
        return { tag: note.tagName, first: (note.compareDocumentPosition(text) & Node.DOCUMENT_POSITION_FOLLOWING) !== 0, describes: text.getAttribute("aria-describedby") === note.id };
      }),
    ).toEqual({ tag: "P", first: true, describes: true });
    // A group chip set by keyboard filters the plan list (the count chips replaced the State select, ginsys/bronzeward#1352).
    await nav("Plans");
    await loaded();
    await tabTo((f) => f.tag === "BUTTON" && f.text.startsWith("Needs you"), "the Needs you chip");
    await browser.keys("Enter");
    await expect($('button.chip[aria-pressed="true"]')).toHaveText(expect.stringContaining("Needs you"), { wait: 10_000 });
    const seen = await measure();
    expect(seen.contrast).toBeGreaterThanOrEqual(4.5);
    expect(seen.small).toBe(0);
  });

  it("a release, a plan, its operations and a dependency, each from its link, with their records [step publication.3] [step operation-tracking.1]", async () => {
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    const [m] = await machines(at, cl.id, 1);
    const s = synthetic(cl.id, m!);
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at, bodies: s.bodies })).toMatch(SERVER);
    await nav("Drafts and releases");
    await $(`a[href$="/${s.rel.id}"]`).click();
    await expect($("main h2")).toHaveText(expect.stringMatching(/^Release, published /));
    await expect($("main")).toHaveText(expect.stringContaining("Built from"));
    await expect($("main")).toHaveText(expect.stringContaining("contract v1.13 · machinery v1.13.6 · Kubernetes v1.34.1"));
    await expect($$(`main a[href$="/${s.frg.id}"]`)).toBeElementsArrayOfSize(1);
    // The machine's own link, the link to its rendered configuration (ginsys/bronzeward#342), and the next step's
    // "Open the machine": it is not adopted yet (ginsys/bronzeward#1352).
    await expect($$(`main a[href$="/${m}"]`)).toBeElementsArrayOfSize(3);
    await nav("Plans");
    await $(`a[href$="/${s.plan.id}"]`).click();
    // No release or machine is readable here, so the title cannot be built: the heading is the kind of thing, and the state is the badge.
    await expect($("main h2")).toHaveText("Plan");
    await expect($('[data-testid="plan-state-badge"]')).toHaveText(expect.stringContaining("Waits for approval"));
    await expect($('[data-testid="diff"]')).toHaveText(expect.stringContaining("+    team: storage"));
    await expect($("main")).toHaveText(expect.stringContaining("transport 1 min, verification 10 min, observation age 5 min, check validity 2 min, attempts 3, rollout limit 1"));
    await $("a=Operations of this plan").click();
    await expect($("main h2")).toHaveText("Operations");
    expect(await param("plan")).toBe(s.plan.id);
    // The page shows no identifier, so the filtered plan is named, or says its name is unavailable, never by its identifier.
    await expect($("main")).toHaveText(expect.stringMatching(/Plan .+ Show all/));
    // Show all removes its own button: focus moves on to the next filter, not to the page's start.
    await $("button=Show all").click();
    await browser.waitUntil(async () => (await param("plan")) === null, { timeoutMsg: "Show all kept the plan filter" });
    expect(await browser.execute(() => document.activeElement?.closest("label")?.textContent?.trim().split(/\s/)[0])).toBe("Kind:");
    await $('[aria-label="Operations"] tbody a').click();
    await expect($("main h2")).toHaveText(expect.stringContaining("Operation: apply-config, unresolved"));
    await expect($$("main tbody tr")).toBeElementsArrayOfSize(1);
    expect((await answers()).some((a) => a.startsWith(`/operations?plan=${s.plan.id} `))).toBe(true);
    await nav("Dependencies");
    await expect($('[data-testid="last-pass"]')).toHaveText(/^Last completed monitor pass: .+\.$/);
    await expect($('[aria-label="Dependencies"] tbody tr')).toHaveText(expect.stringContaining("unknown (stale: not observed recently)"));
    // No identifier is shown, so a dependency is found by its object: the table's link is its own, the alert's row has a longer one.
    await $('[aria-label="Dependencies"] tbody').$("a=registry/example-pass").click();
    await expect($("main h2")).toHaveText("Dependency registry/example-pass, version 1");
    await expect($$(`main a[href$="/releases/${s.rel.id}"]`)).toBeElementsArrayOfSize(2);
    await expect($("main")).toHaveText(expect.stringContaining("class-change"));
  });

  itNarrow("reflow at 320 CSS pixels: no page scrolls sideways; only a table scrolls on its own", async () => {
    const at = await disposable();
    // The longest valid name (128 bytes, no space to wrap at) is an option of the cluster filter.
    const long = `${"a".repeat(63)}.${"b".repeat(62)}.c`;
    const cl = await cluster(at, long);
    const [m] = await machines(at, cl.id, 1);
    const s = synthetic(cl.id, m!);
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at, bodies: s.bodies })).toMatch(SERVER);
    await narrow(async () => {
      await expect($("main tbody tr")).toBeExisting();
      // The clusters are a read of their own: measure once the long option is in the filter.
      await expect($(`main option[value="${cl.id}"]`)).toHaveElementProperty("text", long);
      expect(["machines", await overflows()]).toEqual(["machines", 0]);
      // A machine's page (built to the console layout blocks, ginsys/bronzeward#1263), by the link of its row: the page header's four links
      // wrap under the title, and the panels, the forms and the tables must not widen the page.
      await $(`a[href$="/${m}"]`).click();
      await expect($("main h2")).toHaveText(`Machine ${ADDRESS}`);
      await expect($("main").$("h3=Timeline (newest first)")).toBeDisplayed({ wait: 20_000 });
      await loaded();
      expect(["the machine", await overflows()]).toEqual(["the machine", 0]);
      // The Clusters list and a cluster's page (built to the console layout blocks, ginsys/bronzeward#1257): the panels, the Details grid
      // and the page header's actions must not widen the page either.
      await nav("Clusters");
      await expect($("main h2")).toHaveText("Clusters");
      await loaded();
      expect(["the clusters", await overflows()]).toEqual(["the clusters", 0]);
      await (await listed(`a[href$="/${cl.id}"]`)).click();
      await expect($("main").$("h3*=Machines (")).toBeDisplayed({ wait: 20_000 });
      await loaded();
      expect(["the cluster", await overflows()]).toEqual(["the cluster", 0]);
      // The lists that are not read through an item below (built to the console layout blocks, ginsys/bronzeward#1259): the page header, the
      // toolbar row and the panels must not widen the page either. Imports has no navigation link: it is the link on Drafts and releases.
      for (const page of ["Drafts and releases", "Audit"]) {
        await nav(page);
        await loaded();
        expect([page, await overflows()]).toEqual([page, 0]);
      }
      await nav("Drafts and releases");
      await $("main").$("a=Imports").click();
      await expect($("main h2")).toHaveText("Imports");
      await loaded();
      expect(["Imports", await overflows()]).toEqual(["Imports", 0]);
      for (const [page, item, title] of [["Plans", `a[href$="/${s.plan.id}"]`, "Plan"], ["Library", `a[href$="/${s.frg.id}"]`, "Fragment"], ["Operations", '[aria-label="Operations"] tbody a', "Operation"]] as const) {
        await nav(page);
        await loaded();
        expect([page, await overflows()]).toEqual([page, 0]);
        await $(item).click();
        await expect($("main h2")).toHaveText(expect.stringContaining(title));
        await loaded();
        expect([item, await overflows()]).toEqual([item, 0]);
      }
      await nav("Library");
      await $(`a[href$="/${s.frg.id}"]`).click();
      await $(`main tbody a[href$="/${s.frv.id}"]`).click();
      await expect($('[data-testid="document"]')).toBeExisting();
      expect(["the fragment revision", await overflows()]).toEqual(["the fragment revision", 0]);
      // A dependency's page (built to the console layout blocks, ginsys/bronzeward#1263), by its link in the dependencies table:
      // its Details grid and its two tables in their panels must not widen the page.
      await nav("Dependencies");
      await loaded();
      expect(["Dependencies", await overflows()]).toEqual(["Dependencies", 0]);
      await $('[aria-label="Dependencies"] tbody').$("a=registry/example-pass").click();
      await expect($("main h2")).toHaveText(expect.stringContaining("Dependency"));
      await loaded();
      expect(["the dependency", await overflows()]).toEqual(["the dependency", 0]);
    });
  });
});

// The rendered review of a machine of a release (ginsys/bronzeward#342). The deployment has no Talos node, so no
// release exists on it: the release, the review and the machine are synthetic bodies the injector serves.
describe("the rendered review of a release's machine", () => {
  const DOC = [
    "machine:", "  registries:", "    config:", "      registry.example.test:", "        auth:", "          username: ci-pull",
    "          password: <redacted:registry/example-pass@1>", "  nodeLabels:", '    team: ""', "  token: <redacted:schema>",
  ].join("\n");
  async function served(over: Partial<S["ReviewBody"]> = {}, applied: Machine["applied"] = null, human = "h-viewer") {
    const at = await disposable();
    const cl = await cluster(at, "lab-a");
    const [m] = await machines(at, cl.id, 1);
    const s = synthetic(cl.id, m!);
    const path = reviewOf(s.rel.id, m!);
    const review: S["ReviewBody"] = {
      release: s.rel.id, machine: m!, mode: "metal", configuration: DOC, hostname: { source: "none" },
      provenance: [{ reference: "registry/example-pass", version: 1, member: null, source: { revision: s.frv.id, digest: "sha256:synthetic", path: "doc[0]/machine/registries/config/registry.example.test/auth/password", occurrence: 0 }, output: "doc[0]/machine/registries/config/registry.example.test/auth/password" }],
      ...over,
    };
    const machine: Machine = {
      id: m!, cluster: cl.id, name: null, role: null, hardware: { smbiosUuid: null, talosNodeId: "synthetic-node-0", serial: null }, platform: "metal", talosEndpoint: "192.0.2.1:50000",
      desired: s.rel.id, applied, pendingConvergence: true, formOnly: false, contentEqual: false, shouldRunVersion: null, runsVersion: null, runsAsImported: false, runningTalos: null, observed: null, frozen: false, scopeState: "normal", openDrift: null,
    };
    expect(await fixtureSignIn(human, {}, { upstream: at, bodies: { ...s.bodies, [path]: review, [`/machines/${m}`]: machine, [`/machines/${m}/position`]: { machine, ingestion: null, draft: null, plan: null, operation: null, rolloutHeldBy: null, step: "needs-plan" } } })).toMatch(SERVER);
    return { s, m: m! };
  }
  const reviewOf = (rel: string, machine: string) => `/releases/${rel}/machines/${machine}/review`;
  // From the Changes list to the release, and from its covered machines to the machine's review.
  async function open(rel: string, m: string) {
    await nav("Drafts and releases");
    await $(`a[href$="/${rel}"]`).click();
    await expect($("main h2")).toHaveText(expect.stringMatching(/^Release, published /));
    await $("main").$(`a[aria-label="Read it: rendered configuration of ${ADDRESS}"]`).click();
    await expect($("main h2")).toHaveText(`Rendered configuration of ${ADDRESS} in this release`);
  }

  it("T6, T7: a redaction token is a badge with its kind in words, an empty value stays empty, provenance and the next step are served [step publication.4]", async () => {
    const { s, m } = await served();
    await open(s.rel.id, m);
    expect(await where()).toBe(`${FIXTURE_PAGE}/releases/${s.rel.id}/machines/${m}`);
    // The fields come first (docs/design/console-pages.md §2.4): the contract's schema places `token`, and the rest of `machine` shows
    // as the raw lines of Other settings. Each secret is a badge in either, and no token is drawn as text.
    await expect($('[data-testid="config-fields"]')).toHaveText(expect.stringContaining('team: ""'));
    expect(await texts("main .config-fields .badge")).toEqual(["[secret, marked by the pinned machinery]", "[secret registry/example-pass, version 1]"]);
    // once: the fields are drawn in one render from the served review (web/src/config-sections.tsx), and the same element's text was awaited above.
    await expect($('[data-testid="config-fields"]')).not.toHaveText(expect.stringContaining("<redacted"));
    // once: the text is drawn only after the Text press, and the fields element was awaited above, so the text area has had its turn.
    await expect($('[data-testid="document"]')).not.toBeExisting();
    // The text is one press away, as it was served, each token a badge.
    await $("main").$("button=Text").click();
    await expect($('[data-testid="document"]')).toHaveText(expect.stringContaining('team: ""'));
    expect(await texts("main pre .badge")).toEqual(["[secret registry/example-pass, version 1]", "[secret, marked by the pinned machinery]"]);
    // once: the document's text is drawn in one render from the served review (web/src/config-sections.tsx), and the same element's text was awaited above.
    await expect($('[data-testid="document"]')).not.toHaveText(expect.stringContaining("<redacted"));
    await expect($("main")).toHaveText(expect.stringContaining(EMPTY_NOTE));
    await expect($('[data-testid="provenance"]')).toHaveText(expect.stringContaining("registry/example-pass"));
    await expect($('[data-testid="provenance"]')).toHaveText(expect.stringContaining("doc[0]/machine/registries/config/registry.example.test/auth/password"));
    await expect($("main")).toHaveText(expect.stringContaining(PROVENANCE_LIMIT));
    await expect($('[data-testid="next-step"]')).toHaveText(expect.stringContaining("Adopt it first (an adopt plan)"));
    // once: the case opens pages and clicks links only, and the page sends a write only from a submit.
    // The page reads and sends nothing: no write left the browser.
    expect(await (await fetch(`${CONTROL}/writes`)).json()).toEqual([]);
  });

  it("the machine page shows the configuration it would receive as fields, a secret as a badge, the text one press away and a link to the full review [step publication.4]", async () => {
    const { s, m } = await served();
    await browser.url(`${FIXTURE_PAGE}/machines/${m}`);
    const panel = 'section[aria-label="Configuration it would receive"]';
    await expect($(`${panel} [data-testid="config-fields"]`)).toBeExisting({ wait: 20_000 });
    expect(await texts(`${panel} .badge`)).toEqual(["[secret, marked by the pinned machinery]", "[secret registry/example-pass, version 1]"]);
    // once: the panel's fields are drawn in one render from the served review (web/src/config-sections.tsx), and their element was awaited above.
    await expect($(panel)).not.toHaveText(expect.stringContaining("<redacted"));
    await $(panel).$("button=Text").click();
    await expect($(`${panel} [data-testid="document"]`)).toHaveText(expect.stringContaining('team: ""'));
    await expect($(panel).$("a=Open the full review")).toHaveAttribute("href", expect.stringContaining(`/releases/${s.rel.id}/machines/${m}`));
    // once: the case opens a page and presses chips, and the page sends a write only from a submit.
    expect(await (await fetch(`${CONTROL}/writes`)).json()).toEqual([]);
  });

  it("Plan adopt, on the Next step of a machine with no Applied configuration, opens the plan form for this release and machine and sends nothing [step publication.4]", async () => {
    const { s, m } = await served({}, null, "h-publisher");
    await open(s.rel.id, m);
    await $("main").$("button=Plan adopt").click();
    await expect($("main h2")).toHaveText("Create a plan", { wait: 20_000 });
    expect([await param("release"), await param("machine"), await param("operation")]).toEqual([s.rel.id, m, "adopt"]);
    // once: the case presses no submit, and the page sends a write only from a submit.
    expect(await (await fetch(`${CONTROL}/writes`)).json()).toEqual([]);
  });

  it("a machine with an Applied configuration is told an apply-config plan sends the release [step publication.4]", async () => {
    const { s, m } = await served({}, { release: `rel_${"a".repeat(26)}`, source: "operation", importBase: null });
    await open(s.rel.id, m);
    await expect($('[data-testid="next-step"]')).toHaveText(expect.stringContaining("An apply-config plan sends this release to it"));
  });

  it("a withheld review is a state of its own: no document area, no empty-value note", async () => {
    const { s, m } = await served({ configuration: null, notice: "no redacted form could be produced", provenance: [] });
    await open(s.rel.id, m);
    await expect($('main [data-testid="status"]')).toHaveText(WITHHELD);
    // once: the withheld state, the missing document area and the missing note are drawn by one expression (web/src/review.tsx:160), and the status it draws was awaited above.
    await expect($('[data-testid="document"]')).not.toBeExisting();
    // once: the same render as the line above.
    await expect($("main")).not.toHaveText(expect.stringContaining(EMPTY_NOTE));
    await expect($("main")).toHaveText(expect.stringContaining(NO_PROVENANCE));
  });

  it("keyboard only: Tab reaches the review link and Enter opens it; contrast and target size hold on the page", async () => {
    const { s, m } = await served();
    await nav("Drafts and releases");
    await loaded();
    await tabTo((f) => f.href?.endsWith(`/${s.rel.id}`) === true, "the release");
    await browser.keys("Enter");
    await expect($("main h2")).toHaveText(expect.stringMatching(/^Release, published /));
    await focusSettles(onMain, "the new page");
    await loaded();
    // The link shows the shortened identifier until the machine's read answers.
    await expect($("main").$(`a[aria-label="Read it: rendered configuration of ${ADDRESS}"]`)).toBeExisting({ wait: 20_000 });
    await tabTo((f) => f.label === `Read it: rendered configuration of ${ADDRESS}`, "the review link");
    await browser.keys("Enter");
    await expect($("main h2")).toHaveText(`Rendered configuration of ${ADDRESS} in this release`);
    await focusSettles(onMain, "the new page");
    await expect($('[data-testid="config-fields"]')).toBeExisting({ wait: 20_000 });
    await loaded();
    const seen = await measure();
    expect(seen.contrast).toBeGreaterThanOrEqual(4.5);
    expect(seen.small).toBe(0);
  });

  itNarrow("reflow at 320 CSS pixels: neither the release nor its review scrolls the page sideways", async () => {
    const { s, m } = await served();
    await narrow(async () => {
      await nav("Drafts and releases");
      await $(`a[href$="/${s.rel.id}"]`).click();
      await expect($("main h2")).toHaveText(expect.stringMatching(/^Release, published /));
      await loaded();
      expect(["the release", await overflows()]).toEqual(["the release", 0]);
      await $("main").$(`a[aria-label="Read it: rendered configuration of ${ADDRESS}"]`).click();
      await expect($('[data-testid="config-fields"]')).toBeExisting({ wait: 20_000 });
      await loaded();
      expect(["the review", await overflows()]).toEqual(["the review", 0]);
    });
  });
});

afterEach(storageEmpty);
