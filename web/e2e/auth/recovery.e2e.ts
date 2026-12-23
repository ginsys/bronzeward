// The recovery console's entry (ginsys/bronzeward#364): REC-02 and REC-04 (conformance/cases/) against
// a disposable recovery start. (a), the dropped 201, goes through the injector; (b), the server losing
// its own reply after the COMMIT, through the interrupt build's fault hook (ginsys/bronzeward#366).
// Every value is synthetic.
import { $, browser, expect } from "@wdio/globals";
import { Key } from "webdriverio";
import { NORMAL_START, PRE_ENTRY } from "../../src/recovery.tsx";
import { SET_ASIDE } from "../../src/states.tsx";
import { CONTROL, FIXTURE_ISSUER } from "../auth.conf.ts";
import { absent, answers, api, faults, fixtureSignIn, holding, interrupt, mint, references, release, seen, storageEmpty } from "./helpers.ts";

const result = () => $('[data-testid="write-result"]');
const entered = () => $('[data-testid="entered"]');
// Every write the injector received since the sign-in, as [method, route, key, expected epoch].
const writes = async (): Promise<string[][]> => ((await (await fetch(`${CONTROL}/writes`)).json()) as string[]).map((w) => w.split(" "));
const entries = async () => (await writes()).filter(([, route]) => route === "/recovery/entries");
const stamp = () => new Date(Date.now() - 60_000).toISOString();

// Opens the entry form on a start of the disposable deployment: the page reads the process's
// restriction (injected on a normal start) and shows the form.
async function open(start: "normal" | "recovery", human = "h-recovery"): Promise<string> {
  const started = await fetch(`${CONTROL}/disposable?start=${start}`, { method: "POST" });
  expect(started.status).toBe(200);
  const at = await started.text();
  const refuse = start === "normal" ? { processRefused: ["/server", "/identity", "/recovery"] } : {};
  // The form has a heading, so the page settles on its footer, not on the restriction's text.
  expect(await fixtureSignIn(human, {}, { upstream: at, ...refuse })).toBe("Server unknown");
  await expect($('[data-testid="status"]')).toHaveText(PRE_ENTRY);
  await expect($("main form[aria-label='Enter recovery']")).toBeExisting();
  return at;
}

// Fills the form with synthetic values; one press then sends it, with nothing typed back.
async function fill(reason: string) {
  const when = stamp();
  await $('input[name="database-backup"]').setValue("synthetic-backup-364");
  await $('input[name="database-taken"]').setValue(when);
  await $('input[name="stoppedAt"]').setValue(when);
  await $('input[name="reason"]').setValue(reason);
  expect(await $("main form").$("button=Enter recovery").isEnabled()).toBe(true);
}

describe("the recovery entry (#364)", () => {
  it("REC-02: an entry sent to a normal start is read as one: 409 conflict without an epoch", async () => {
    const at = await open("normal");
    await fill("REC-02 synthetic restore");
    // The injected refusal stood for the restriction; the entry itself reaches the normal start.
    await faults({ upstream: at });
    await $("main form").$("button=Enter recovery").click();
    // The refusal says the start is normal, so the restriction the page showed is stale: the shell
    // reads again, finds the server and leaves the state before the entry, and the header keeps why.
    await expect(entered()).toHaveText(expect.stringContaining(NORMAL_START), { wait: 20_000 });
    // With the refusal's own problem (§8.2), kept after the form went: its request number is in the reference.
    await browser.waitUntil(async () => (await references()).length > 0, { timeout: 20_000, timeoutMsg: "the refusal's reference was not kept" });
    await expect($("main h2")).toHaveText("Clusters", { wait: 20_000 });
    await absent(async () => (await $("body").getText()).includes(PRE_ENTRY), "the pre-entry text after the shell read again");
    const sent = await entries();
    expect(sent).toHaveLength(1);
    // The entry is sent without the epoch header (§8.4 item 3), the first send included.
    expect(sent[0]![3]).toBe("undefined");
  });

  it("REC-02: an entry sent to a recovery start whose entry committed under another key is read as one: 409 conflict with an epoch", async () => {
    const at = await open("recovery");
    const when = stamp();
    const first = await fetch(`${at}/api/v1/recovery/entries`, {
      method: "POST",
      headers: { Authorization: `Bearer ${mint("h-recovery")}`, "Content-Type": "application/json", "Idempotency-Key": `rec-02-${Date.now()}-other` },
      body: JSON.stringify({ restored: [{ family: "database", backup: "synthetic-backup-rec-02", takenAt: when }], stoppedAt: when, reason: "REC-02 synthetic restore" }),
    });
    expect(first.status).toBe(201);
    const { epoch } = (await first.json()) as { epoch: string };
    // The page still shows the form it read before: it sends under its own key.
    await fill("REC-02 second");
    await $("main form").$("button=Enter recovery").click();
    // The refusal carries the epoch, so §8.5 moves the page off the entry form to the recovery
    // state at that epoch: read as a recovery start, never as a normal one.
    await expect($('[data-testid="recovery"]')).toHaveText(expect.stringContaining("Recovery mode"), { wait: 20_000 });
    await absent(async () => (await $("body").getText()).includes(NORMAL_START), "the normal-start text after the move to the recovery state");
    // The form is gone with the move, so the header keeps the refusal: its reading and its problem.
    await expect(entered()).toHaveText(expect.stringContaining("An entry is already recorded on this server, under another request."));
    await browser.waitUntil(async () => (await references()).length > 0, { timeout: 20_000, timeoutMsg: "the refusal's reference was not kept" });
    const sent = await entries();
    expect(sent).toHaveLength(1);
    expect(sent[0]![3]).toBe("undefined");
  });

  it("REC-04 (a): the 201 dropped after the commit: repeated under the same key, no epoch check, the minted epoch shown", async function () {
    this.timeout(60_000);
    const at = await open("recovery");
    await fill("REC-04 synthetic restore");
    await faults({ upstream: at, steps: { path: "/recovery/entries", take: ["commit-drop"] } });
    await $("main form").$("button=Enter recovery").click();
    // The result is kept in the header, since the epoch change ended the form's own page.
    await expect(entered()).toHaveText(expect.stringContaining("Recovery mode entered."), { wait: 30_000 });
    const sent = await entries();
    expect(sent).toHaveLength(2);
    // One key over both sends, and no epoch header on either (§8.4 item 3).
    expect(sent[1]).toEqual(sent[0]);
    expect(sent[0]![2]).toMatch(/^[A-Za-z0-9_-]{22}$/);
    expect(sent[0]![3]).toBe("undefined");
    // The first send committed before its answer was dropped; the repeat was replayed.
    expect((await answers()).filter((a) => a.startsWith("/recovery/entries "))).toEqual(["/recovery/entries 201", "/recovery/entries 201"]);
    expect(await entered().getText()).not.toMatch(/ep_/); // once: the entry's text was read whole above, and the page never draws an epoch.
    // Not set aside, though the epoch changed under the write.
    await absent(async () => (await $("body").getText()).includes(SET_ASIDE), "the set-aside text after the epoch changed under the write");
  });

  it("REC-04 (b): the server loses its own reply after the commit: the 500 is repeated under the same key, no epoch check, the minted epoch shown", async function () {
    this.timeout(60_000);
    await open("recovery");
    await fill("REC-04 (b) synthetic restore");
    // The interrupt build commits the entry, then answers 500 with the outcome unknown (ginsys/bronzeward#366).
    await interrupt("recovery-entry-commit lose-reply");
    await $("main form").$("button=Enter recovery").click();
    await expect(entered()).toHaveText(expect.stringContaining("Recovery mode entered."), { wait: 30_000 });
    const sent = await entries();
    expect(sent).toHaveLength(2);
    // One key over both sends, and no epoch header on either (§8.4 item 3).
    expect(sent[1]).toEqual(sent[0]);
    expect(sent[0]![2]).toMatch(/^[A-Za-z0-9_-]{22}$/);
    expect(sent[0]![3]).toBe("undefined");
    // The first send committed and the server lost its answer; the repeat was replayed.
    expect((await answers()).filter((a) => a.startsWith("/recovery/entries "))).toEqual(["/recovery/entries 500", "/recovery/entries 201"]);
    expect(await entered().getText()).not.toMatch(/ep_/); // once: the entry's text was read whole above, and the page never draws an epoch.
    await absent(async () => (await $("body").getText()).includes(SET_ASIDE), "the set-aside text after the lost reply was repeated");
  });

  it("an entry pressed with a restored backup missing sends nothing and says what is missing", async () => {
    await open("recovery");
    const when = stamp();
    await $('input[name="stoppedAt"]').setValue(when);
    await $('input[name="reason"]').setValue("incomplete synthetic restore");
    await $("main form").$("button=Enter recovery").click();
    await expect($('[data-testid="entry-input"]')).toHaveText("Name at least one restored backup.", { wait: 5_000 });
    await browser.pause(1_000);
    // once: read after the 1 s pause that follows the press.
    expect(await entries()).toEqual([]);
    // once: read after the 1 s pause that follows the press.
    expect(await $("body").getText()).not.toContain("Recovery mode entered");
  });

  it("the exit with no scope in recovery is sent once, and the console reads again once, not in a loop", async () => {
    const at = await open("recovery");
    const when = stamp();
    const made = await fetch(`${at}/api/v1/recovery/entries`, {
      method: "POST",
      headers: { Authorization: `Bearer ${mint("h-recovery")}`, "Content-Type": "application/json", "Idempotency-Key": `rec-364-${Date.now()}-exit` },
      body: JSON.stringify({ restored: [{ family: "database", backup: "synthetic-backup-exit", takenAt: when }], stoppedAt: when, reason: "exit synthetic restore" }),
    });
    expect(made.status).toBe(201);
    expect(await fixtureSignIn("h-recovery", {}, { upstream: at })).toMatch(/^Server .+, API revision \d+$/);
    await $('nav[aria-label="Main"]').$("a=Recovery").click();
    const exit = $("main form[aria-label='Exit recovery']");
    await expect(exit).toBeExisting({ wait: 20_000 });
    expect(await exit.$("button=Exit recovery").isEnabled()).toBe(true);
    const reads = async () => (await seen()).filter((p) => p === "/recovery").length;
    // Hold the console's next poll, so one read is in flight when the exit completes.
    await faults({ upstream: at, held: "/recovery" });
    await browser.waitUntil(async () => (await holding()).includes("/recovery"), { timeout: 15_000, timeoutMsg: "the poll was not held" });
    const inflight = await reads();
    await exit.$("button=Exit recovery").click();
    await expect(exit.$('[data-testid="write-result"]')).toHaveText(expect.stringContaining("Recovery mode left"), { wait: 20_000 });
    // The exit's refresh waits for the read in flight: no second read overlaps it.
    await browser.pause(1_500);
    expect(await reads()).toBe(inflight);
    await faults({ upstream: at });
    await release();
    // Once it settles the refresh reads at once, well before a poll is due, and only once: no loop.
    await browser.waitUntil(async () => (await reads()) === inflight + 1, { timeout: 3_000, timeoutMsg: "the console did not read again after the exit" });
    await browser.pause(3_000);
    expect(await reads()).toBe(inflight + 1);
    expect((await writes()).filter(([, route]) => route === "/recovery/exits")).toHaveLength(1);
  });

  it("the exit and the revocation stay off for a role without admin, and the page says why", async () => {
    const at = await open("recovery");
    const when = stamp();
    const made = await fetch(`${at}/api/v1/recovery/entries`, {
      method: "POST",
      headers: { Authorization: `Bearer ${mint("h-recovery")}`, "Content-Type": "application/json", "Idempotency-Key": `rec-364-${Date.now()}-roles` },
      body: JSON.stringify({ restored: [{ family: "database", backup: "synthetic-backup-roles", takenAt: when }], stoppedAt: when, reason: "roles synthetic restore" }),
    });
    expect(made.status).toBe(201);
    // Another sign-in, as a viewer: recovery mode is on, so the page is in the navigation.
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at })).toMatch(/^Server .+, API revision \d+$/);
    await $('nav[aria-label="Main"]').$("a=Recovery").click();
    await expect($("main h2")).toHaveText("Recovery");
    const exit = $("main form[aria-label='Exit recovery']");
    const revoke = $("main form[aria-label='Revoke identity']");
    await expect(exit).toBeExisting({ wait: 20_000 });
    for (const [form, label] of [[exit, "Exit recovery"], [revoke, "Revoke identity"]] as const) {
      // once: disabled by role in the same `Action` element as its reason (web/src/shell.tsx:53-62), so it cannot pass early.
      expect(await form.$(`button=${label}`).isEnabled()).toBe(false);
      expect(await form.getText()).toContain("Needs admin");
    }
    // once: no step has clicked or submitted yet, and the page sends a write only from a submit.
    // Nothing was sent by the page.
    expect((await writes()).filter(([, route]) => route !== "/recovery/entries")).toEqual([]);
    // The role gate also stops a submit that skips the disabled button, the form filled.
    await fillRevocation({ iss: FIXTURE_ISSUER, sub: "h-viewer-revokee", reason: "viewer synthetic revocation" });
    await browser.execute(() => document.querySelector<HTMLFormElement>("main form[aria-label='Revoke identity']")!.requestSubmit());
    await browser.pause(1_000);
    // once: read after the 1 s pause that follows the forced submit.
    expect((await writes()).filter(([, route]) => route !== "/recovery/entries")).toEqual([]);
    // once: read after the 1 s pause that follows the forced submit.
    expect(await revoke.$('[data-testid="write-result"]').isExisting()).toBe(false);
  });

  it("a revocation submitted without a reason sends nothing, the disabled button bypassed", async () => {
    await openRevocation("revocation-unconfirmed");
    await fillRevocation({ iss: FIXTURE_ISSUER, sub: "h-revokee-unconfirmed", reason: "" });
    // once: the gate follows the typed fields synchronously (revocationConfirmation in web/src/recovery.tsx), so the read cannot pass early.
    expect(await $("main form[aria-label='Revoke identity']").$("button=Revoke identity").isEnabled()).toBe(false);
    await browser.execute(() => document.querySelector<HTMLFormElement>("main form[aria-label='Revoke identity']")!.requestSubmit());
    await browser.pause(1_000);
    // once: read after the 1 s pause that follows the forced submit.
    expect(await revocations()).toEqual([]);
    // once: read after the 1 s pause that follows the forced submit.
    expect(await $("body").getText()).not.toContain("Revoked ");
  });

  it("a revocation by issuer and subject is sent once and revokes that subject; one by a chosen identity reaches that identity, not the signed-in human", async function () {
    this.timeout(60_000);
    const at = await openRevocation("revocation-targets");
    const sub = "h-publisher";
    // A second person with a record, for the choice by name (ginsys/bronzeward#1397): a grant gives a subject that never
    // signed in its row. The list is read again after the first revocation, so it holds both. The fixture issuer mints
    // tokens only for its own people, and each start has a fresh database: h-viewer has no record until the grant.
    const chosen = "h-viewer";
    const granted = await api(at, "h-recovery", "POST", "/grants", { subject: { issuer: FIXTURE_ISSUER, subject: chosen }, role: "viewer", installation: true, reason: "synthetic grantee" });
    expect(granted.status).toBe(201);
    await fillRevocation({ iss: FIXTURE_ISSUER, sub, reason: "synthetic revocation by subject" });
    const form = $("main form[aria-label='Revoke identity']");
    // One press sends it, so the line before it names the subject and the issuer as entered, and says it is permanent.
    await expect(form.$('[data-testid="revocation-line"]')).toHaveText(`Revokes the subject ${sub} of the issuer ${FIXTURE_ISSUER}. A revocation is permanent.`);
    // The page names the revoked identity by its name, never by its identifier.
    const identity = (human: string) => fetch(`${at}/api/v1/identity`, { headers: { Authorization: `Bearer ${mint(human)}` } });
    // The identity the act names as its subject is the one revoked: the acts before and after the revocation tell it.
    const subjects = async () => ((await api(at, "h-recovery", "GET", "/acts")).body!["items"] as { subjects: string[] }[]).flatMap((a) => a.subjects.filter((x) => x.startsWith("idn_")));
    const before = new Set(await subjects());
    await form.$("button=Revoke identity").click();
    await expect(form.$('[data-testid="write-result"]')).toHaveText(expect.stringContaining("Revoked "), { wait: 20_000 });
    const named = (await subjects()).find((x) => !before.has(x))!;
    expect(named).toBeDefined();
    expect(await form.$('[data-testid="write-result"]').getText()).not.toContain(named); // once: the result was read whole above, and the page prints no identifier.
    await expect(form.$('[data-testid="write-result"]')).toHaveText(expect.stringContaining("auth.deniedSubjects lists it: no"));
    expect(await revocations()).toHaveLength(1);
    // The subject is the one revoked: its next request is refused as revoked, the caller's is not.
    expect((await identity(sub)).status).toBe(403);
    expect((await identity("h-recovery")).status).toBe(200);
    // By name: the list marks the one just revoked, which cannot be chosen again, and offers the other.
    const entry = (subject: string) => `an operator with no name on record, subject ${subject} at ${FIXTURE_ISSUER}`;
    const revokedEntry = form.$(`option=${entry(sub)} (already revoked)`);
    await revokedEntry.waitForExist({ timeout: 20_000 });
    expect(await revokedEntry.isEnabled()).toBe(false); // once: the entry was waited for, and it is drawn disabled or not at all.
    await clearRevocation(["Issuer", "Subject"]);
    await form.$("select").selectByVisibleText(entry(chosen));
    await form.$("label*=Reason").$("input").setValue("synthetic revocation by identity");
    // The form reads the choice alone: the cleared issuer and subject are gone from its state too.
    await browser.waitUntil(async () => form.$("button=Revoke identity").isEnabled(), { timeout: 5_000, timeoutMsg: "the revocation by identity stayed off" });
    await expect(form.$('[data-testid="revocation-line"]')).toHaveText(`Revokes the person with subject ${chosen} at ${FIXTURE_ISSUER}. A revocation is permanent.`);
    await form.$("button=Revoke identity").click();
    await browser.waitUntil(async () => (await answers()).filter((a) => a.startsWith("/identity-revocations ")).length === 2, { timeout: 20_000, timeoutMsg: "the revocation by identity was not answered" });
    expect((await answers()).filter((a) => a.startsWith("/identity-revocations "))).toEqual(["/identity-revocations 201", "/identity-revocations 201"]);
    // The chosen identity is the one revoked, not the caller's.
    expect((await identity(chosen)).status).toBe(403);
    expect((await identity("h-recovery")).status).toBe(200);
  });
});

const revocations = async () => (await writes()).filter(([, route]) => route === "/identity-revocations");

// A recovery start with its entry made outside the page, signed in as h-recovery on the Recovery
// page. `tag` keeps the entry's key apart from the other tests'.
async function openRevocation(tag: string): Promise<string> {
  const at = await open("recovery");
  const when = stamp();
  const made = await fetch(`${at}/api/v1/recovery/entries`, {
    method: "POST",
    headers: { Authorization: `Bearer ${mint("h-recovery")}`, "Content-Type": "application/json", "Idempotency-Key": `rec-364-${Date.now()}-${tag}` },
    body: JSON.stringify({ restored: [{ family: "database", backup: `synthetic-backup-${tag}`, takenAt: when }], stoppedAt: when, reason: `${tag} synthetic restore` }),
  });
  expect(made.status).toBe(201);
  expect(await fixtureSignIn("h-recovery", {}, { upstream: at })).toMatch(/^Server .+, API revision \d+$/);
  await $('nav[aria-label="Main"]').$("a=Recovery").click();
  await expect($("main form[aria-label='Revoke identity']")).toBeExisting({ wait: 20_000 });
  return at;
}

// Fills the revocation form by issuer and subject; a field given empty is left alone.
async function fillRevocation(v: { iss: string; sub: string; reason: string }) {
  const form = $("main form[aria-label='Revoke identity']");
  if (v.iss !== "") await form.$("label*=Issuer").$("input").setValue(v.iss);
  if (v.sub !== "") await form.$("label*=Subject").$("input").setValue(v.sub);
  if (v.reason !== "") await form.$("label*=Reason").$("input").setValue(v.reason);
}

// Empties the inputs with the keys a person uses: the driver's own clear sends no input event in
// Chrome, so the form's state would keep the old value.
async function clearRevocation(labels: string[]) {
  for (const label of labels) {
    const input = $("main form[aria-label='Revoke identity']").$(`label*=${label}`).$("input");
    await input.click();
    await browser.keys([Key.Ctrl, "a"]);
    await browser.keys("Backspace");
    expect(await input.getValue()).toBe("");
  }
}

afterEach(storageEmpty);
