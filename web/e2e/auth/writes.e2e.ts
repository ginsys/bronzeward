// The first write views (ginsys/bronzeward#338) against a disposable deployment through the
// injector: AMB-01, AMB-03, AMB-05, AMB-07, AMB-08, AMB-09, AMB-12, TLS-03's write, AUTH-07's
// pending write and REC-01's scope variant (conformance/cases/), a second submit, the leave guards and each form sent by
// keyboard only. Each faulted write is "Add cluster" as h-importer (a warden), with a synthetic name and a
// random cluster ID; machines get a synthetic node ID and a documentation-range address. The
// injector's `steps` fault answers each send of the write in turn and lets the rest through; its
// epoch commits a new epoch in the deployment's database, as a recovery entry does.
import { randomBytes } from "node:crypto";
import { $, $$, browser, expect } from "@wdio/globals";
import { Key } from "webdriverio";
import { PRINCIPAL_CHANGED } from "../../src/app.tsx";
import { PRE_ENTRY, RECOVERY_START } from "../../src/recovery.tsx";
import { REPEATING, REPLAYED, SCOPE_NO_MODE, SET_ASIDE, UNKNOWN, unknown } from "../../src/states.tsx";
import { CONTROL } from "../auth.conf.ts";
import { type Faults, INJECTED_SCOPE, REDIRECTED, type Step } from "../injector.ts";
import { absent, answers, dialogsDuring, faults, fixtureSignIn, holding, mirrored, references, release, storageEmpty } from "./helpers.ts";

const SERVER = /^Server .+, API revision \d+$/;
let at = "";

// Every write the injector received since the sign-in, as [method, route, key, expected epoch].
const writes = async (): Promise<string[][]> => ((await (await fetch(`${CONTROL}/writes`)).json()) as string[]).map((w) => w.split(" "));
// The requests that reached the injector's redirect target since the sign-in.
const redirected = async () => (await (await fetch(`${CONTROL}/redirected`)).json()) as number;
// The server's answers to the write the injector passed on: the list's reads answer 200, a write never.
const writeAnswers = async () => (await answers()).filter((a) => a.startsWith("/clusters ") && a !== "/clusters 200");
const result = () => $('[data-testid="write-result"]');
const notice = () => $('[data-testid="write-notice"]');
// The page's own view of each write it sends to the API, in order: the status its fetch resolved
// with, or "failed" when the fetch rejected, as on a closed connection. Watched from before the form
// is sent. A renewal's POST to the provider is not a write.
const watch = () =>
  browser.execute(() => {
    const w = window as unknown as { seenWrites: string[]; watched?: boolean };
    w.seenWrites = [];
    if (w.watched === true) return;
    w.watched = true;
    const real = window.fetch.bind(window);
    window.fetch = async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = new URL(input instanceof Request ? input.url : String(input), location.href);
      const write = (init?.method ?? "GET") !== "GET" && url.origin === location.origin && url.pathname.startsWith("/api/v1/");
      try {
        const res = await real(input, init);
        if (write) w.seenWrites.push(String(res.status));
        return res;
      } catch (e) {
        if (write) w.seenWrites.push("failed");
        throw e;
      }
    };
  });
const seen = () => browser.execute(() => (window as unknown as { seenWrites: string[] }).seenWrites);
const sends = (n: number) => browser.waitUntil(async () => (await writes()).length >= n, { timeout: 30_000, timeoutMsg: `the page did not send the write ${n} times` });

// Signs in as h-importer on the disposable deployment and opens Add cluster from the machine list.
async function open(flags: Record<string, string> = {}): Promise<string> {
  expect(await fixtureSignIn("h-importer", flags, { upstream: at })).toMatch(SERVER);
  // once: a precondition, not an absence the page under test keeps: it reads the log the sign-in just cleared, before this case does anything.
  // The sign-in cleared the write log, and no write of an earlier case reached it since.
  expect(await writes()).toEqual([]);
  await $('nav[aria-label="Main"]').$("a=Machines").click();
  await $("main").$("button=Enter a cluster by hand").click();
  await expect($("main h2")).toHaveText("Enter a cluster by hand");
  return `synthetic-${randomBytes(4).toString("hex")}`;
}

async function fill(name: string) {
  await $('input[name="name"]').setValue(name);
  await $('input[name="endpoint"]').setValue(`https://${name}.example.test:6443`);
  await $('input[name="contract"]').setValue("v1.14");
  await $('input[name="talosClusterId"]').setValue(`${randomBytes(32).toString("base64url")}=`);
}

// Opens the form, fills it, sets the faults for its sends, and submits it.
async function add(take: Step[], f: Faults = {}, flags: Record<string, string> = {}): Promise<string> {
  const name = await open(flags);
  await fill(name);
  await faults({ upstream: at, steps: { path: "/clusters", take }, ...f });
  await watch();
  await $("main form").$("button=Enter a cluster by hand").click();
  return name;
}

// One key and one reference epoch over every send, n sends in all.
async function oneWrite(n: number): Promise<{ key: string; epoch: string }> {
  const w = await writes();
  expect(w).toHaveLength(n);
  const [method, route, key, epoch] = w[0]!;
  expect([method, route]).toEqual(["POST", "/clusters"]);
  expect(key).toMatch(/^[A-Za-z0-9_-]{22}$/);
  for (const x of w) expect(x).toEqual(w[0]);
  return { key: key!, epoch: epoch! };
}

// Moves the focus to each named field with Tab only, types its value (replacing the field's own
// when `replace`), and sends the form with Enter.
async function type(values: [string, string][], replace = false) {
  const focused = () => browser.execute(() => document.activeElement?.getAttribute("name"));
  for (const [field, value] of values) {
    for (let i = 0; i < 40 && (await focused()) !== field; i++) await browser.keys("Tab");
    expect(await focused()).toBe(field);
    if (replace) await browser.keys([Key.Ctrl, "a"]);
    await browser.keys(value.split(""));
  }
  await browser.keys("Enter");
}

describe("the write views (#338)", () => {
  before(async () => {
    const res = await fetch(`${CONTROL}/disposable?start=normal`, { method: "POST" });
    expect(res.status).toBe(200);
    at = await res.text();
  });

  it("the harness commits a new epoch only in the disposable deployment", async () => {
    // The page is open, on the fixture deployment, so the storage check after each case reads it.
    expect(await fixtureSignIn("h-viewer")).toMatch(SERVER);
    await faults({});
    const refused = await fetch(`${CONTROL}/epoch`, { method: "POST" });
    expect([refused.status, await refused.text()]).toEqual([500, expect.stringContaining("only in this run's disposable deployment")]);
  });

  it("AMB-01: a connection dropped before the server saw the write is repeated with the same key, and done", async () => {
    const name = await add(["drop"]);
    await expect(result()).toHaveText(expect.stringContaining(`Cluster ${name} recorded.`), { wait: 20_000 });
    await absent(async () => (await result().getText()).includes(REPLAYED), "the replayed sentence in the result");
    // The page met a closed connection, not an answer, then the repeat's 201.
    expect(await seen()).toEqual(["failed", "201"]);
    // Only the repeat reached the server: the drop came before it saw the write.
    expect(await writeAnswers()).toEqual(["/clusters 201"]);
    const { key } = await oneWrite(2);
    // The drop showed the unknown notice, so it shows the result until dismissed (B11).
    expect(await notice().getText()).toContain(`Saved (the server answered 201). Key ${key}`);
    await notice().parentElement().$("button=Dismiss").click();
    await absent(() => notice().isExisting(), "the notice after Dismiss");
  });

  it("AMB-03: a 500 internal-error after the commit is repeated with the same key; the replayed result is shown", async () => {
    const name = await add(["commit-500"]);
    await expect(result()).toHaveText(expect.stringContaining(`${REPLAYED} Cluster ${name} recorded.`), { wait: 20_000 });
    await oneWrite(2);
    // The first send committed (its 201 replaced by the 500), and the repeat was replayed.
    expect(await writeAnswers()).toEqual(["/clusters 201", "/clusters 201"]);
  });

  it("AMB-08: a write answered 503 dependency-unavailable each time is repeated 3 times with the same key, then not done", async function () {
    this.timeout(60_000);
    await add(["503", "503", "503", "503"]);
    const said = "Not saved: every attempt was answered 503, which commits nothing.";
    await expect(result()).toHaveText(expect.stringContaining(said), { wait: 30_000 });
    // The fixed sentence, then the last answer's problem in words with the injector's detail; its code and instance are copied, not printed.
    const text = await result().getText();
    expect([text.slice(0, said.length), text.slice(said.length)]).toEqual([said, " Something the server depends on is not available or not set up. Try again in a moment; if it keeps happening, ask an administrator. The server says: injected."]);
    expect((await references()).join("\n")).not.toContain("req-injected"); // once: the reference block is only a Copy control, drawn with the refusal above it.
    await oneWrite(4);
    await absent(() => notice().isExisting(), "a notice after every attempt was answered 503");
  });

  it("AMB-09: a write dropped after the commit, each repeat answered 503, is unknown with its key and resource, never not done", async function () {
    this.timeout(60_000);
    await add(["commit-drop", "503", "503", "503"]);
    await expect(notice()).toHaveText(expect.stringContaining(unknown("the server answered 503")), { wait: 30_000 });
    const { key } = await oneWrite(4);
    expect(await seen()).toEqual(["failed", "503", "503", "503"]);
    // The first send committed before its answer was dropped; the 503s reached no server.
    expect(await writeAnswers()).toEqual(["/clusters 201"]);
    expect(await notice().getText()).toContain(`Key ${key}, POST /api/v1/clusters. To learn the outcome, read /clusters.`);
    await absent(async () => (await result().getText()).includes("Not saved"), "a not-saved result after an unknown outcome");
  });

  it("TLS-03: a write that meets a refused redirect each time is repeated with the same key, then unknown, never not done", async function () {
    this.timeout(60_000);
    await add(["redirect", "redirect", "redirect", "redirect"]);
    // Unknown from the first refused send on, while the automatic repeats still run (B11).
    await expect(notice()).toHaveText(expect.stringContaining(REPEATING), { wait: 30_000 });
    expect(await notice().getText()).toContain(UNKNOWN);
    await sends(4);
    // once: the matcher waits for the repeating text to end after the fourth send was seen above, and no send is left to draw it again.
    await expect(notice()).not.toHaveText(expect.stringContaining(REPEATING), { wait: 30_000 });
    expect(await notice().getText()).toContain(UNKNOWN);
    const { key } = await oneWrite(4);
    expect(await notice().getText()).toContain(`Key ${key}`);
    // once: the notice's whole text is drawn in one render from the write's outcome (web/src/forms.tsx:57-79), and the repeating text awaited gone above is part of it.
    expect(await notice().getText()).not.toContain(REDIRECTED);
    // No send followed the redirect to its target, and none reached the server.
    expect(await redirected()).toBe(0);
    await absent(async () => (await writeAnswers()).length > 0, "a server answer to a write that met a refused redirect");
    // Positive control: the same redirect, met by a fetch that follows redirects, reaches the target
    // and is counted, so the zero above is the page's refusal. Nothing is forwarded to the server.
    await faults({ upstream: at, steps: { path: "/clusters", take: ["redirect"] } });
    const status = await browser.execute(async () => (await fetch("/api/v1/clusters", { method: "POST", body: "{}" })).status);
    expect(status).toBe(200);
    expect(await redirected()).toBe(1);
  });

  it("AMB-05: a write dropped after the commit, then a new epoch, is set aside unrepeated; the resource read shows it", async () => {
    const name = await add(["commit-drop-epoch"]);
    await expect(notice()).toHaveText(expect.stringContaining(SET_ASIDE), { wait: 20_000 });
    await oneWrite(1);
    expect(await seen()).toEqual(["failed"]);
    // The write committed before its answer was dropped.
    expect(await writeAnswers()).toEqual(["/clusters 201"]);
    // once: the set-aside notice draws "Repeat exactly" disabled in the same element as its text (web/src/states.tsx), so it cannot render later.
    expect(await notice().parentElement().$("button=Repeat exactly").isEnabled()).toBe(false);
    // The notice's own way out asks nothing; a link elsewhere still does (the leave guard's case).
    const asked: string[] = [];
    const answer = (d: { message: () => string; dismiss: () => Promise<void> }) => void (asked.push(d.message()), d.dismiss());
    browser.on("dialog", answer);
    try {
      await notice().parentElement().$("button=Show current state").click();
      await expect($("main")).toHaveText(expect.stringContaining(name), { wait: 20_000 });
    } finally {
      browser.off("dialog", answer);
    }
    // once: the leave guard asks with a synchronous confirm in the click's own navigation (web/src/forms.tsx:102), so a dialog is recorded before the awaited text shows.
    expect(asked).toEqual([]);
  });

  it("AMB-07: a new epoch after the confirming read meets the earlier epoch's record: 409, set aside, no new key", async () => {
    await add(["commit-drop", "epoch"]);
    await expect(notice()).toHaveText(expect.stringContaining(SET_ASIDE), { wait: 20_000 });
    // The record the first attempt left, by its request and epoch (§8.4 item 7), in the reference.
    await browser.waitUntil(async () => (await references()).length > 0, { timeout: 20_000, timeoutMsg: "the reference block was not kept" });
    expect((await references()).join("\n")).not.toContain("Earlier record"); // once: the reference block is only a Copy control, drawn with the refusal above it.
    await oneWrite(2);
    expect(await seen()).toEqual(["failed", "409"]);
    expect(await writeAnswers()).toEqual(["/clusters 201", "/clusters 409"]);
  });

  it("AMB-12: as AMB-07 with no record of the first attempt: the repeat carries its epoch and is refused 412, set aside", async () => {
    await add(["drop", "epoch"]);
    await expect(notice()).toHaveText(expect.stringContaining(SET_ASIDE), { wait: 20_000 });
    await oneWrite(2);
    expect(await seen()).toEqual(["failed", "412"]);
    expect(await writeAnswers()).toEqual(["/clusters 412"]);
  });

  it("REC-01 (scope): a write refused 409 recovery-mode-active with a scope names that scope and says nothing about the start mode; sent once", async () => {
    await add(["scope-refused"]);
    await expect(result()).toHaveText(expect.stringContaining(`This applies to one part of the installation only. ${SCOPE_NO_MODE}`), { wait: 20_000 });
    const text = await result().getText();
    expect(text).toMatch(/^Not saved\. The server refuses this until a recovery is finished\./);
    // once: the text of the awaited result itself, drawn from a refused outcome that is final, as the line below reads it.
    expect(text).not.toContain(INJECTED_SCOPE);
    expect((await references()).join("\n")).not.toContain(`Scope: ${INJECTED_SCOPE}`); // once: the reference block is only a Copy control, drawn with the refusal above it.
    // once: the text of the awaited result itself, drawn from a refused outcome that is final (web/src/forms.tsx:196-204).
    expect(text).not.toMatch(/started for recovery|recovery start/i);
    // One send, never repeated: a definite refusal, so no notice either. It reached no server.
    await oneWrite(1);
    expect(await seen()).toEqual(["409"]);
    await absent(async () => (await writeAnswers()).length > 0, "a server answer to a write refused with a scope");
    await absent(() => notice().isExisting(), "a notice after a definite refusal");
    // A server refusal is announced as an alert, and no status message carries its text
    // (ginsys/bronzeward#815).
    expect(await result().getAttribute("role")).toBe("alert");
    // The region is clipped, so its text is read as text content, never as visible text.
    await absent(async () => (await mirrored()).some((line) => line.includes("Not saved")), "the refusal text in the status region");
    // The scope's refusal showed the page no recovery start: no banner, no start-mode text.
    await absent(() => $('[data-testid="recovery"]').isExisting(), "the recovery banner after a scope's refusal");
    await absent(async () => {
      const body = await $("body").getText();
      return body.includes(RECOVERY_START) || body.includes(PRE_ENTRY);
    }, "the start-mode text after a scope's refusal");
    // Positive control: the process's refusal of the same write, without a scope member, does show
    // the start mode. This server started normally, so the banner never shows; the shell shows its
    // pre-entry view in place of the page (§8.5 item 1). The shell reads /server again as soon as
    // that view replaces it, so /server is refused too, or the answer would end the view at once.
    await faults({ upstream: at, processRefused: ["/clusters", "/server"] });
    await $("main form").$("button=Enter a cluster by hand").click();
    await browser.waitUntil(async () => {
      for (const el of await $$('[data-testid="status"]')) if ((await el.getText().catch(() => "")).includes(PRE_ENTRY)) return true;
      return false;
    }, { timeout: 20_000, timeoutMsg: "the process's refusal did not show the pre-entry view" });
  });

  it("AUTH-07: a renewal for another subject while the write is pending sets it aside", async function () {
    this.timeout(90_000);
    // expires_in 24 s: the renewal comes 12 s after the sign-in, while the write's answer is held.
    await add(["commit-drop"], { heldAnswered: "/clusters" }, { rotate: "1", lifetime: "24", "renew-as": "h-publisher" });
    await browser.waitUntil(async () => (await holding()).includes("/clusters"), { timeout: 20_000, timeoutMsg: "the write was not held" });
    // Held only once the server answered it, so the write committed before the renewal below.
    expect(await writeAnswers()).toEqual(["/clusters 201"]);
    await expect($('[data-testid="status"]')).toHaveText(PRINCIPAL_CHANGED, { wait: 30_000 });
    // Set aside while its answer is still held: the notice shows at once, with no dismissal.
    await expect(notice()).toHaveText(expect.stringContaining(SET_ASIDE), { wait: 20_000 });
    await absent(() => notice().parentElement().$("button=Dismiss").isExisting(), "Dismiss while the answer is held");
    await release();
    // Settled: the notice can now be dismissed, so no repeat can still be scheduled.
    await notice().parentElement().$("button=Dismiss").waitForExist({ timeout: 20_000 });
    // Sent once: a browser that sends the write again by itself meets the server's replay.
    await oneWrite(1);
    expect(await notice().getText()).toContain(SET_ASIDE);
    // The held answer was dropped: the page met a closed connection.
    expect(await seen()).toEqual(["failed"]);
  });

  it("a second submit while the write is in flight sends nothing new", async () => {
    const name = await add([], { held: "/clusters" });
    await browser.waitUntil(async () => (await holding()).includes("/clusters"), { timeout: 20_000, timeoutMsg: "the write was not held" });
    // once: busy disables the button (web/src/shell.tsx:53-58), so an early read fails rather than passes.
    expect(await $("main form").$("button=Enter a cluster by hand").isEnabled()).toBe(false);
    // A second submit event of the same form, its button disabled or not: the form sends nothing new.
    await browser.execute(() => document.querySelector<HTMLFormElement>("main form")!.requestSubmit());
    await browser.pause(500);
    expect(await writes()).toHaveLength(1);
    // once: the submit above ignores the button, so a button enabled during the hold fails nothing there; busy disables it (web/src/shell.tsx:53-58), so an early read fails rather than passes.
    expect(await $("main form").$("button=Enter a cluster by hand").isEnabled()).toBe(false);
    await release();
    await expect(result()).toHaveText(expect.stringContaining(`Cluster ${name} recorded.`), { wait: 20_000 });
    await oneWrite(1);
  });

  it("the leave guard asks before the page moves on from a write with no answer, Back included, and the write stays", async () => {
    await add([], { held: "/clusters" });
    await browser.waitUntil(async () => (await holding()).includes("/clusters"), { timeout: 20_000, timeoutMsg: "the write was not held" });
    const { key } = await oneWrite(1);
    const asked = await dialogsDuring(false, () => $('nav[aria-label="Main"]').$("a=Machines").click(), "no leave dialog");
    await expect($("main h2")).toHaveText("Enter a cluster by hand");
    // Back to the machine list: refused, the page and its address stay on the form, and the
    // history returns to the form's own entry rather than adding one.
    const entry = JSON.stringify(await browser.execute(() => history.state));
    asked.push(...(await dialogsDuring(false, () => browser.back(), "no leave dialog on Back")));
    await browser.waitUntil(async () => JSON.stringify(await browser.execute(() => history.state)) === entry, { timeout: 10_000, timeoutMsg: "the history did not return to the form's entry" });
    expect(asked).toHaveLength(2);
    for (const a of asked) expect(a).toContain(`Sent, with no answer yet. Key ${key}, POST /api/v1/clusters.`);
    await expect($("main h2")).toHaveText("Enter a cluster by hand");
    expect(new URL(await browser.getUrl()).pathname).toBe("/clusters/new");
    await release();
    await expect(result()).toHaveText(expect.stringContaining("recorded."), { wait: 20_000 });
  });

  // WebDriver accepts the browser's own leave dialog of a reload, so the case reads the guard's
  // answer to an unload event and then reloads: the pending write is dropped, never repeated.
  it("a reload with a write pending is guarded, and drops the write", async () => {
    await add([], { held: "/clusters" });
    await browser.waitUntil(async () => (await holding()).includes("/clusters"), { timeout: 20_000, timeoutMsg: "the write was not held" });
    const guarded = () => browser.execute(() => !dispatchEvent(new Event("beforeunload", { cancelable: true })));
    expect(await guarded()).toBe(true);
    await browser.refresh();
    // Edge can return from the refresh while its old browsing context still answers, or is
    // already gone ("Cannot find context"): either is the page before the reload, so not yet.
    await browser.waitUntil(async () => (await guarded().catch(() => true)) === false, { timeout: 20_000, timeoutMsg: "the reloaded page still guards a write" });
    await release();
    // Longer than the three repeats' 1 + 2 + 4 s.
    await browser.pause(8_000);
    await oneWrite(1);
    // once: read after the 8 s pause above, which outlasts the three repeats.
    expect(await notice().isExisting()).toBe(false);
  });

  it("keyboard only: the form is filled and sent without the pointer", async () => {
    const name = await open();
    await faults({ upstream: at });
    await type([["name", name], ["endpoint", `https://${name}.example.test:6443`], ["contract", "v1.14"], ["talosClusterId", `${randomBytes(32).toString("base64url")}=`]]);
    await expect(result()).toHaveText(expect.stringContaining(`Cluster ${name} recorded.`), { wait: 20_000 });
    await oneWrite(1);
  });

  it("keyboard only: Record machine and Change endpoint are filled and sent without the pointer [step inventory-2.2] [step inventory-2.3]", async () => {
    const name = await add([]);
    await expect(result()).toHaveText(expect.stringContaining(`Cluster ${name} recorded.`), { wait: 20_000 });
    await $('nav[aria-label="Main"]').$("a=Machines").click();
    await $("main").$("button=Add machine").click();
    await expect($("main h2")).toHaveText("Add machine");
    // The cluster is chosen by typing its name into the list, the platform left at metal.
    const [ip, next] = [`192.0.2.${1 + randomBytes(1)[0]! % 254}`, `198.51.100.${1 + randomBytes(1)[0]! % 254}`];
    await type([["cluster", name], ["talosNodeId", `synthetic-node-${randomBytes(4).toString("hex")}`], ["talosEndpoint", ip]]);
    await expect(result()).toHaveText(expect.stringContaining(`Endpoint ${ip}:50000. Next: supply the cluster's first key with bronzewardctl cluster first-key`), { wait: 20_000 });
    await result().$(`a[href*="/machines/"]`).click();
    await expect($("main h2")).toHaveText(expect.stringContaining("Machine "));
    await type([["talosEndpoint", next]], true);
    await expect(result()).toHaveText(expect.stringContaining(`Endpoint changed from ${ip}:50000 to ${next}:50000`), { wait: 20_000 });
    const w = await writes();
    expect(w.map(([m, r]) => `${m} ${r}`)).toEqual(["POST /clusters", "POST /machines", expect.stringMatching(/^POST \/machines\/[^/]+\/talos-endpoints$/)]);
    expect(new Set(w.map((x) => x[2])).size).toBe(3);
  });
});

afterEach(storageEmpty);
