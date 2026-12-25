// Connect a cluster (ginsys/bronzeward#1001) against the disposable deployment, whose provider is
// mise run dev-bao's OpenBao (bao.ts) and whose Talos nodes are two stand-ins on loopback that
// POST /talos starts (internal/api e2enode_test.go). ONBOARD-01: a talosconfig chosen in the page onboards
// the cluster end to end, its first key stored through OpenBao and each machine imported to a release.
// ONBOARD-02: a step that fails stops the run, and the page's own [Run again] finishes the rest with
// nothing recorded twice. The file never crosses WebDriver, whose log the artifact scan reads: the page
// fetches it from the synthetic provider inside a script and makes the file from that answer, and the
// scan finds the run's canary (a comment in the file, which the cut to one context drops) in any retained
// file that kept a copy of the whole text. The os:reader the nodes' answers imply is proven against the
// stand-ins only: no case here reaches a real Talos node, and the deployment's address allow-list
// (ginsys/bronzeward#1009) may refuse loopback members once it lands.
import { $, $$, browser, expect } from "@wdio/globals";
import { CONTROL, FIXTURE_ISSUER } from "../auth.conf.ts";
import { absent, api, disposable, ENTRIES, faults, fixtureSignIn, hex, storageEmptyAfterPause } from "./helpers.ts";

const SERVER = /^Server .+, API revision \d+$/;
let at = "";

// Two stand-in nodes, a cluster of their own for each case (the control server replaces the earlier pair).
async function nodes() {
  const r = await fetch(`${CONTROL}/talos`, { method: "POST" });
  expect(r.status).toBe(200);
}

// Signs in as `human` (h-importer, or h-all for the handover) and opens the page from the machine list.
async function open(human = "h-importer") {
  expect(await fixtureSignIn(human, {}, { upstream: at })).toMatch(SERVER);
  await $('nav[aria-label="Main"]').$("a=Machines").click();
  await $("main").$("button=Connect a cluster").click();
  await expect($("main h2")).toHaveText("Connect a cluster");
}

// Chooses the synthetic talosconfig in the file field, fetched by the page: only whether a file was chosen leaves it.
async function chooseFile() {
  const ok = await browser.execute(async (issuer: string) => {
    const input = document.querySelector<HTMLInputElement>('main input[name="file"]');
    const r = await fetch(`${issuer}/synthetic-document?name=talosconfig`).catch(() => undefined);
    if (input === null || r?.ok !== true) return false;
    const files = new DataTransfer();
    files.items.add(new File([await r.text()], "talosconfig", { type: "application/yaml" }));
    input.files = files.files;
    // A script sets the files without the `change` event a person's choice fires; the form's note answers that event.
    input.dispatchEvent(new Event("change", { bubbles: true }));
    return input.files.length === 1;
  }, FIXTURE_ISSUER);
  expect(ok).toBe(true);
}

// Through the file, the read and the confirmation, to the run's start.
async function start(name: string) {
  await chooseFile();
  // Before the button, the page says which endpoint it will try: the file's, an IP address.
  await expect($('[data-testid="onboard-endpoint"]')).toHaveText(expect.stringMatching(/^The page will try the cluster at \d+\.\d+\.\d+\.\d+(:\d+)?\.$/));
  // The cluster is named beside the file, on the first screen; the second screen shows the name and asks for the endpoint.
  await $('input[name="name"]').setValue(name);
  await $("main form").$("button=Read cluster").click();
  await expect($('[data-testid="onboard-found"]')).toHaveText(expect.stringContaining("2 members"), { wait: 60_000 });
  await expect($('[data-testid="onboard-name"]')).toHaveText(name);
}

async function states(): Promise<string[]> {
  const out: string[] = [];
  for (const l of await $$('[data-testid="onboard-line"]')) out.push(`${(await l.getText()).split(":")[0]}=${await l.getAttribute("data-state")}`);
  return out;
}
const result = () => $('[data-testid="onboard-result"]');

// What the deployment holds for the cluster of `name`: its id, machines and the state of each machine's imports.
async function recorded(name: string) {
  const clusters = ((await api(at, "h-author", "GET", "/clusters")).body!["items"] as { id: string; name: string }[]).filter((c) => c.name === name);
  const id = clusters[0]?.id ?? "";
  const machines = id === "" ? [] : ((await api(at, "h-author", "GET", `/machines?cluster=${id}`)).body!["items"] as { id: string }[]);
  const imports: string[] = [];
  for (const m of machines) for (const i of (await api(at, "h-author", "GET", `/ingestions?machine=${m.id}`)).body!["items"] as { state: string }[]) imports.push(i.state);
  const drafts = ((await api(at, "h-author", "GET", "/drafts")).body!["items"] as { id: string; cluster: string; title: string }[]).filter((d) => d.cluster === id && d.title === `onboard ${name}`);
  // The machines of the cluster that the draft holds an assignment entry for or that hold an assignment head.
  const entries = drafts[0] === undefined ? [] : ((await api(at, "h-author", "GET", `/drafts/${drafts[0].id}`)).body!["entries"] as { kind: string; machine?: string }[]);
  const held = new Set(entries.filter((e) => e.kind === "assignment").map((e) => e.machine));
  for (const a of (await api(at, "h-author", "GET", "/assignments")).body!["items"] as { machine: string }[]) held.add(a.machine);
  return { clusters: clusters.length, machines: machines.length, imports, drafts: drafts.length, assigned: machines.filter((m) => held.has(m.id)).length };
}

describe("Connect a cluster (#1001)", () => {
  // A deployment of its own for each case: the stand-in nodes carry the same cluster ID and machine
  // identities each time, so a second case on one deployment would find the first's records.
  beforeEach(async () => {
    at = await disposable("start=normal");
  });

  it("ONBOARD-01: a talosconfig chosen in the page records the cluster, supplies its first key and imports each machine to a release, and the page keeps no copy of the file", async function () {
    this.timeout(240_000);
    await nodes();
    await open();
    const name = `synthetic-${hex()}`;
    await start(name);
    await $("main form").$("button=Connect this cluster").click();
    await expect(result()).toHaveText(expect.stringMatching(/^Onboarded\./), { wait: 180_000 });
    expect(await states()).toEqual([
      `Cluster ${name}=done`, "First key=done", "Machine cp-1=done", "Machine w-1=done", "Draft onboard " + name + "=done", "Import cp-1=done", "Import w-1=done", "Assignment cp-1=done", "Assignment w-1=done",
    ]);
    expect(await recorded(name)).toEqual({ clusters: 1, machines: 2, imports: ["released", "released"], drafts: 1, assigned: 2 });
    // The file's key is in no part of the page, and nothing is kept in storage, IndexedDB or caches.
    // A file with no key to look for reads as shown, so the check cannot pass by finding nothing to compare.
    await absent(() => browser.execute(async (issuer: string) => {
      const text = await (await fetch(`${issuer}/synthetic-document?name=talosconfig`)).text();
      const key = /^\s*key: (\S+)/m.exec(text)?.[1];
      return key === undefined || key.length < 20 ? true : document.documentElement.outerHTML.includes(key);
    }, FIXTURE_ISSUER), "the file's key in the page");
    await storageEmptyAfterPause();
    // The draft page lists each machine's imported configuration as one row with one Open link, to the page that shows the text
    // on request (ginsys/bronzeward#1070, and the layout design of ginsys/bronzeward#1255: the draft page itself holds no
    // protected document). Only a boolean crosses WebDriver: the text is there, and the page says a value found in it cannot be
    // marked on this import.
    await result().$('a[href^="/drafts/"]').click();
    await expect($("main h2")).toHaveText(expect.stringContaining("Draft: "));
    // The draft also holds each machine's assignment, whose Open is a link to its own editor page (ginsys/bronzeward#1542): the
    // imports are the links to an imported configuration.
    const opens = $$(`${ENTRIES} a[href^="/import-base-revisions/"]`);
    await expect(opens).toBeElementsArrayOfSize(2);
    await absent(() => $('section[aria-label="Protected document"]').isExisting(), "a protected document on the draft page");
    await opens[0]!.click();
    await $('section[aria-label="Protected document"]').$("button=Show imported configuration").click();
    // The default view is the parsed fields (an onboarded cluster's contract is the one the server renders, so it has a schema); the text is one press away.
    await $('[data-testid="config-fields"]').waitForExist({ timeout: 20_000 });
    await $('section[aria-label="Protected document"]').$("button=Show raw text").click();
    await $('[data-testid="review-text"]').waitForExist({ timeout: 20_000 });
    expect(await browser.execute(() => (document.querySelector<HTMLTextAreaElement>('[data-testid="review-text"]')?.value ?? "").length > 0)).toBe(true);
    await expect($('[data-testid="hide-note"]')).toHaveText(expect.stringContaining("cannot be marked on this import"));
    await $("button=Close imported configuration").click();
    await storageEmptyAfterPause();
  });

  it("ONBOARD-02: a refused draft stops the run after the cluster, the first key and the machines, and [Run again] finishes it with nothing recorded twice", async function () {
    this.timeout(240_000);
    await nodes();
    await open();
    const name = `synthetic-${hex()}`;
    await start(name);
    await faults({ upstream: at, steps: { path: "/drafts", take: ["scope-refused"] } });
    await $("main form").$("button=Connect this cluster").click();
    await expect(result()).toHaveText(expect.stringContaining(`Stopped at Draft onboard ${name}`), { wait: 120_000 });
    expect(await states()).toEqual([`Cluster ${name}=done`, "First key=done", "Machine cp-1=done", "Machine w-1=done", `Draft onboard ${name}=failed`]);
    await $("main").$("button=Run again").click();
    await expect(result()).toHaveText(expect.stringMatching(/^Onboarded\./), { wait: 180_000 });
    expect(await recorded(name)).toEqual({ clusters: 1, machines: 2, imports: ["released", "released"], drafts: 1, assigned: 2 });
    await storageEmptyAfterPause();
  });

  // The server here is the real one, so the page's words for its 400 and 503 are held to what it answers.
  it("ONBOARD-04: an empty file, a value that is no endpoint and a port nothing listens on are each said in words, and nothing is recorded (ginsys/bronzeward#1674)", async function () {
    this.timeout(240_000);
    await nodes();
    await open();
    const note = () => $('[data-testid="onboard-note"]');
    const press = () => $("main form").$("button=Read cluster").click();
    await browser.execute(() => {
      const input = document.querySelector<HTMLInputElement>('main input[name="file"]')!;
      const files = new DataTransfer();
      files.items.add(new File([], "talosconfig"));
      input.files = files.files;
      input.dispatchEvent(new Event("change", { bubbles: true }));
    });
    const empty = "The browser read nothing from talosconfig: it has 0 bytes. If it is a link to another file, choose that file itself.";
    await expect($('[data-testid="onboard-endpoint"]')).toHaveText(empty);
    await $('input[name="name"]').setValue("refused");
    await press();
    await expect(note()).toHaveText(`Nothing was recorded. ${empty}`);
    // A readable file takes the place of the empty one and says nothing of it.
    await chooseFile();
    await expect($('[data-testid="onboard-endpoint"]')).toHaveText(expect.stringMatching(/^The page will try the cluster at /));
    await expect(note()).not.toBeExisting(); // once: the alert goes in the change that drew the preview waited for above
    const endpoint = $('input[name="endpoint"]');
    for (const [typed, said] of [
      ["https://10.55.0.2", "Nothing was recorded. The endpoint you typed, https://10.55.0.2, cannot be an endpoint, so it was not tried. Give one IP address or DNS name"],
      ["10.55.0.2,10.55.0.3", "Nothing was recorded. The server refused the endpoint you typed, 10.55.0.2,10.55.0.3. Give one IP address or DNS name"],
      // Port 1 of loopback: nothing listens there, so the connection is refused.
      ["127.0.0.1:1", "One possible cause is a closed network: the Bronzeward server must reach the machines on TCP port 50000"],
    ] as const) {
      await endpoint.setValue(typed);
      await press();
      await expect(note()).toHaveText(expect.stringContaining(said), { wait: 60_000 });
    }
    expect((await recorded("refused")).clusters).toBe(0);
  });

  it("ONBOARD-03 (ginsys/bronzeward#1066): the draft page's [Adopt these machines], pressed as the one-person identity, publishes the draft and creates and approves one adopt plan per machine, the approval marked as the person's own", async function () {
    this.timeout(300_000);
    await nodes();
    await open("h-all");
    const name = `synthetic-${hex()}`;
    await start(name);
    await $("main form").$("button=Connect this cluster").click();
    await expect(result()).toHaveText(expect.stringMatching(/^Onboarded\./), { wait: 180_000 });
    // The result has two links, the draft and the machines list: the draft's is the one this journey opens.
    await result().$('a[href^="/drafts/"]').click();
    await expect($("main h2")).toHaveText(expect.stringContaining("Draft: "));
    // Adopt these machines is on the draft's Publish step (ginsys/bronzeward#1542), reached from the steps of the draft page.
    await $("main").$("a=Publish").click();
    await expect($("main").$("button=Adopt these machines")).toBeExisting({ wait: 20_000 });
    // The sentence above the button says what the press does, and that it sends nothing to any machine.
    await expect($('[data-testid="handover-sentence"]')).toHaveText(expect.stringContaining("It sends nothing to any machine."));
    await $("main").$("button=Adopt these machines").click();
    // Connect gave each machine an assignment that selects nothing, so the publication makes a release a plan can
    // bind: the whole handover runs here, in every browser, and a draft line that stops fails the case.
    const draftLine = () => $$('[data-testid="handover-line"]')[0]!;
    await browser.waitUntil(async () => ["done", "stopped"].includes((await draftLine().getAttribute("data-state")) ?? ""), { timeout: 240_000, timeoutMsg: "the draft's handover line did not settle" });
    // The line's own text rides in the comparison, so a stop reads in the failure.
    expect(`${await draftLine().getAttribute("data-state")}: ${await draftLine().getText()}`).toMatch(/^done: /);
    const id = ((await api(at, "h-all", "GET", "/clusters")).body!["items"] as { id: string; name: string }[]).find((c) => c.name === name)!.id;
    const drafts = ((await api(at, "h-all", "GET", "/drafts")).body!["items"] as { cluster: string; state: string }[]).filter((d) => d.cluster === id);
    const machines = (await api(at, "h-all", "GET", `/machines?cluster=${id}`)).body!["items"] as { id: string }[];
    expect(machines).toHaveLength(2);
    const plansOf = async (m: string) => (await api(at, "h-all", "GET", `/plans?machine=${m}`)).body!["items"] as { operation: string; state: string; approval: string | null }[];
    // One line for the draft and one for each machine, each ending done or waiting on the controller; one
    // adopt plan per machine, approved, its approval marked as the person's own.
    expect(drafts.map((d) => d.state)).toEqual(["published"]);
    await browser.waitUntil(async () => {
      const lines = await $$('[data-testid="handover-line"]');
      if (lines.length !== 3) return false;
      for (const l of lines) if (!["done", "waiting"].includes((await l.getAttribute("data-state")) ?? "")) return false;
      return true;
    }, { timeout: 240_000, timeoutMsg: "the handover lines did not settle to done or waiting" });
    for (const m of machines) {
      const plans = await plansOf(m.id);
      expect(plans.map((p) => p.operation)).toEqual(["adopt"]);
      expect(plans[0]!.state).not.toBe("proposed");
      const approval = (await api(at, "h-all", "GET", `/approvals/${plans[0]!.approval}`)).body!["selfApproval"] as { marked: boolean };
      expect(approval.marked).toBe(true);
      // Each machine is named from its node's hostname and the stand-in node's text sets none, so its release writes a HostnameConfig document the adopted configuration lacks (compilation.md §6 step 5a): the release differs in content, not in form only (the comments of ginsys/bronzeward#1098 differ too). Import's equality rule (compilation.md §2.3 step 2a) removes nothing here, since there is no HostnameConfig to remove, so this stays false after it; a node that does set its hostname equal to its name reads form only (the Go tests of the compile and API packages hold that case).
      const plan = (await api(at, "h-all", "GET", `/plans?machine=${m.id}`)).body!["items"] as { evidence: { baseline: { pendingConvergence: boolean; formOnly: boolean } } }[];
      expect(plan[0]!.evidence.baseline).toMatchObject({ pendingConvergence: true, formOnly: false });
    }
  });
});
