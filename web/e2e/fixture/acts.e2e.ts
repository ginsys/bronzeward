// One act of the admin on a running fixture server, made in the browser as a person (ginsys/bronzeward#365), run by
// fixtures/scenarios/s6 and s7 mode web through fixture.conf.ts. BW_FIXTURE_ACT picks the case; the scenario judges the state the
// server ends in. Every printed line is `ACT <name>: ...` and holds page text, never a credential.
// On an operation's recovery page (BW_FIXTURE_OP names the operation):
//   account:  the accounting of the operation's attempt, the start and end observations chosen by id (BW_FIXTURE_START,
//             BW_FIXTURE_END) and the explanation in BW_FIXTURE_TEXT.
//   resolve:  the operation resolved as cancelled on the reason in BW_FIXTURE_TEXT.
//   takeover: the operation taken over on the reason in BW_FIXTURE_TEXT.
// On the console (BW_FIXTURE_MACHINE names the scope's row):
//   enter:    the entry form of a recovery start, from BW_FIXTURE_DB_BACKUP and BW_FIXTURE_DB_TAKEN, BW_FIXTURE_PROVIDER_BACKUP and
//             BW_FIXTURE_PROVIDER_TAKEN, BW_FIXTURE_STOPPED and the reason in BW_FIXTURE_TEXT (no machine).
//   scope-account: the scope's accounting on its row, with BW_FIXTURE_START, BW_FIXTURE_END and BW_FIXTURE_TEXT as above.
//   mark, release: the row's one press, its answer printed.
//   scopes:   each row of the table, printed with the machine it is for; nothing is pressed (no machine).
//   exit:     the exit form (no machine).
// On the drift and plan pages (S5; BW_FIXTURE_MACHINE names the machine; the page signs in as the human the scenario named):
//   freeze, unfreeze: the drift page's form of that name, on the reason in BW_FIXTURE_TEXT.
//   unfreeze-off: reads that the drift page's Unfreeze control is off and says what it needs. It presses nothing and records no request.
//   plan:     a plan made on the create-plan page, BW_FIXTURE_OPERATION adopt (from the release in BW_FIXTURE_RELEASE) or revert (from
//             the drift page's Plan revert link); the plan's id is printed.
//   approve:  the plan in BW_FIXTURE_PLAN approved on its page; the page's unseen-overwrite sentence is printed first.
//   start:    the apply of the approved plan in BW_FIXTURE_PLAN started on its page; the answer is printed.
import { $, $$, browser, expect } from "@wdio/globals";
import { FIXTURE_PAGE } from "../ports.ts";
import { button, choice, control, field, region, shown } from "./control.ts";
import { openState } from "./open-state.ts";

const need = (name: string) => {
  const v = process.env[name];
  if (v === undefined || v === "") throw new Error(`${name} must be set by the scenario`);
  return v;
};
const act = need("BW_FIXTURE_ACT");
const say = (line: string) => console.log(`ACT ${act}: ${line.replace(/\s+/g, " ")}`);
const OPERATION = ["account", "resolve", "takeover"];
const DRIFT = ["freeze", "unfreeze", "unfreeze-off", "plan", "approve", "start"];

// Signs the page in through the provider, then opens the act's page: the operation's recovery page, the console, or (the entry, whose
// form the shell shows on any page of a recovery start before its entry) the page the sign-in returns to.
async function open() {
  await browser.url(`${FIXTURE_PAGE}/`);
  // Before the entry the server refuses every read but the entry, so the shell shows the entry form and no identity: there is no
  // principal to wait for, and the sign-in has already returned to the page (the provider signs the fixture's person in at once).
  // The wait ends on a state that holds (open-state.ts): a Sign in button drawn for an instant before the entry form is not one.
  const probe = {
    principal: () => $('[data-testid="principal"]').isExisting(),
    entry: () => $('form[aria-label="Enter recovery"]').isExisting(),
    signin: () => $("button*=Sign in").isExisting(),
  };
  const reach = async (signinOk: boolean) => {
    try {
      return await openState(probe, { entryOk: act === "enter", signinOk, timeoutMs: 30_000, settleMs: 1_500 });
    } catch {
      // The page's own words are the diagnosis: the text is public page text, never a token.
      throw new Error(`the page showed neither a signed-in principal, a Sign in button nor (for the entry) the entry form; it said: ${(await $("body").getText()).replace(/\s+/g, " ").slice(0, 400)}`);
    }
  };
  let state = await reach(true);
  if (state === "signin") {
    await $("button*=Sign in").click();
    state = await reach(false);
  }
  if (state === "entry") {
    say("the entry form, before any identity is read");
    return;
  }
  say(`${await $('[data-testid="principal"]').getText()}; ${await $('[data-testid="roles"]').getText()}`);
  if (act === "enter" || DRIFT.includes(act)) return;
  if (OPERATION.includes(act)) {
    await browser.url(`${FIXTURE_PAGE}/recovery/operations/${need("BW_FIXTURE_OP")}`);
    const state = await $('[data-testid="recovery-operation-state"]');
    await expect(state).toBeExisting({ wait: 30_000 });
    say(`the page: ${await state.getText()}`);
  } else {
    await browser.url(`${FIXTURE_PAGE}/recovery`);
    await expect($('[data-testid="scopes"]')).toBeExisting({ wait: 30_000 });
    // A machine the server handles keeps its controls behind one line (ginsys/bronzeward#1716).
    for (const line of await $$("details.by-hand:not([open]) > summary")) await line.click();
  }
}

// A control that is off while the page reads what it sends is waited for, then pressed.
async function press(form: WebdriverIO.Element, name: string) {
  const b = await button(form, name);
  await b.waitForEnabled({ timeout: 30_000, timeoutMsg: `the ${name} button stayed off for 30 s` });
  await b.click();
}
// The accounting form of an attempt or a scope: the chosen start and end, the explanation, one press.
async function account(form: WebdriverIO.Element) {
  // The form reads the machine's observations after the page is up and draws no radio until they arrive. There are many radios, so the
  // wait counts them: a single-element wait fails on a strict-selector error as soon as there is more than one.
  await browser.waitUntil(async () => (await form.$$('input[type="radio"]')).length > 0, { timeout: 30_000, interval: 500, timeoutMsg: "the accounting form listed no observation within 30 s" });
  say(`the scenario's start ${process.env["BW_FIXTURE_START"] || "<empty>"}, end ${process.env["BW_FIXTURE_END"] || "<empty>"}`);
  for (const line of await offer(form)) say(`offered: ${line}`);
  const start = await pick(form, "start", need("BW_FIXTURE_START"));
  say(`start: ${(await (await start.parentElement()).getText())}`);
  await start.click();
  const end = await pick(form, "end", need("BW_FIXTURE_END"));
  say(`end: ${(await (await end.parentElement()).getText())}`);
  await end.click();
  await (await field(form, "explanation")).setValue(need("BW_FIXTURE_TEXT"));
  say(`judgment shown: ${await (await shown(form, "settle-judgment")).getText()}`);
  await press(form, "Record accounting");
  const answer = await shown(form, "settle-answer");
  await expect(answer).toHaveText(expect.stringContaining("Recorded."), { wait: 60_000 });
  say(`answer: ${await answer.getText()}`);
}
const row = () => control($("main"), `[data-testid="scope-${need("BW_FIXTURE_MACHINE")}"]`, "the scope's row");
// A row's one-press decision: its answer is the row's own result text.
async function decide(label: string, answered: string) {
  const r = await row();
  await press(r, label);
  const answer = await shown(r, "write-result");
  await expect(answer).toHaveText(expect.stringContaining(answered), { wait: 60_000 });
  say(`answer: ${await answer.getText()}`);
}

// What the accounting form offers, as page text: each radio's group, its label and whether it is off. It is printed before any choice,
// so a run that stops says what the page showed and needs no second run to find out.
async function offer(form: WebdriverIO.Element): Promise<string[]> {
  const lines: string[] = [];
  for (const r of await form.$$('input[type="radio"]')) {
    const value = await r.getAttribute("value");
    const wanted = value === process.env["BW_FIXTURE_START"] || value === process.env["BW_FIXTURE_END"] ? " (the scenario's)" : "";
    lines.push(`${await r.getAttribute("name")} ${value} ${(await (await r.parentElement()).getText()).replace(/\s+/g, " ").slice(0, 160)}${(await r.isEnabled()) ? "" : " (off)"}${wanted}`);
  }
  return lines;
}
// The radio of a group with the wanted value, chosen only when it is drawn and on. It is waited for up to 30 s, since the form draws the
// observations as they arrive and turns a radio on or off when the server's settings and the deadline arrive; a run that stops says which
// of the two it met: not drawn, or drawn but off (the form marks one start valid).
async function pick(form: WebdriverIO.Element, group: string, value: string): Promise<WebdriverIO.Element> {
  const css = `input[type="radio"][name="${group}"][value="${value}"]`;
  const ready = async () => {
    const found = await form.$$(css);
    return found.length === 1 && (await found[0]!.isEnabled());
  };
  await browser.waitUntil(ready, { timeout: 30_000, interval: 500 }).catch(() => undefined);
  const listing = (await offer(form)).join(" | ");
  if ((await form.$$(css)).length !== 1) throw new Error(`the ${group} radio ${value} was not drawn within 30 s; the form offers: ${listing}`);
  const radio = await choice(form, group, value);
  if (!(await radio.isEnabled())) throw new Error(`the ${group} radio ${value} is drawn but off after 30 s; the form offers: ${listing}`);
  return radio;
}

// A page of the signed-in session, opened by its path.
const go = (path: string) => browser.url(`${FIXTURE_PAGE}${path}`);
// A form of the machine's drift page, once the page has drawn it.
async function driftForm(label: string) {
  await go(`/machines/${need("BW_FIXTURE_MACHINE")}/drift`);
  await expect($(`main form[aria-label="${label}"]`)).toBeExisting({ wait: 30_000 });
  return control($("main"), `form[aria-label="${label}"]`, `the ${label} form`);
}
// A drift page's decision on a reason: the answer is the page's own line for it.
async function driftDecision(label: "Freeze" | "Unfreeze", answered: string) {
  const form = await driftForm(label);
  await (await field(form, "reason")).setValue(need("BW_FIXTURE_TEXT"));
  await press(form, label);
  const answer = $(`[data-testid="${label.toLowerCase()}-answer"]`);
  await expect(answer).toHaveText(expect.stringContaining(answered), { wait: 60_000 });
  say(`answer: ${await answer.getText()}`);
}

describe(`fixture act ${act}`, () => {
  before(open);

  if (act === "account") {
    it("accounts for the attempt by decision on the chosen start and end", async function () {
      this.timeout(120_000);
      await account(await control(await region($("main"), "Account for an attempt"), 'form[aria-label="Record accounting"]', "the accounting form"));
    });
  } else if (act === "resolve" || act === "takeover") {
    const label = act === "resolve" ? "Resolve as cancelled" : "Take over";
    it(`${act === "resolve" ? "resolves the operation as cancelled" : "takes the operation over"} on a reason`, async function () {
      this.timeout(120_000);
      const form = await control(await region($("main"), label), `form[aria-label="${label}"]`, `the ${label} form`);
      await (await field(form, "reason")).setValue(need("BW_FIXTURE_TEXT"));
      await press(form, label);
      const answer = await shown($("main"), act === "resolve" ? "resolutions-answer" : "takeovers-answer");
      await expect(answer).toHaveText(expect.stringContaining(act === "resolve" ? "Resolved:" : "Taken over:"), { wait: 60_000 });
      say(`answer: ${await answer.getText()}`);
    });
  } else if (act === "enter") {
    it("enters recovery on the restored backups, the stop and a reason", async function () {
      this.timeout(120_000);
      const form = await control($("main"), 'form[aria-label="Enter recovery"]', "the entry form");
      for (const [name, env] of [["database-backup", "BW_FIXTURE_DB_BACKUP"], ["database-taken", "BW_FIXTURE_DB_TAKEN"], ["provider-backup", "BW_FIXTURE_PROVIDER_BACKUP"], ["provider-taken", "BW_FIXTURE_PROVIDER_TAKEN"], ["stoppedAt", "BW_FIXTURE_STOPPED"], ["reason", "BW_FIXTURE_TEXT"]] as const) {
        await (await field(form, name)).setValue(need(env));
      }
      await press(form, "Enter recovery");
      // The result is kept in the header, since the epoch change ends the form's own page.
      const entered = await shown($("body"), "entered");
      await expect(entered).toHaveText(expect.stringContaining("Recovery mode entered."), { wait: 60_000 });
      say(`answer: ${await entered.getText()}`);
    });
  } else if (act === "scope-account") {
    it("accounts for the scope on its row", async function () {
      this.timeout(120_000);
      await account(await control(await row(), 'form[aria-label="Record accounting"]', "the scope's accounting form"));
    });
  } else if (act === "mark") {
    it("marks the scope", async function () {
      this.timeout(120_000);
      await decide("Mark", "Scope marked");
    });
  } else if (act === "release") {
    it("releases the scope", async function () {
      this.timeout(120_000);
      await decide("Release", "Scope released");
    });
  } else if (act === "scopes") {
    it("reads the scopes table, pressing nothing", async function () {
      this.timeout(120_000);
      for (const row of await $$('[data-testid="scopes"] tr[data-testid^="scope-"]'))
        say(`row ${await row.getAttribute("data-testid")}: ${await row.getText()}`);
    });
  } else if (act === "exit") {
    it("exits recovery mode", async function () {
      this.timeout(120_000);
      const form = await control($("main"), 'form[aria-label="Exit recovery"]', "the exit form");
      await press(form, "Exit recovery");
      const answer = await shown(form, "write-result");
      await expect(answer).toHaveText(expect.stringContaining("Recovery mode left"), { wait: 60_000 });
      say(`answer: ${await answer.getText()}`);
    });
  } else if (act === "freeze" || act === "unfreeze") {
    it(`${act}s the machine on a reason`, async function () {
      this.timeout(120_000);
      await driftDecision(act === "freeze" ? "Freeze" : "Unfreeze", act === "freeze" ? "Frozen." : "Unfrozen.");
    });
  } else if (act === "unfreeze-off") {
    it("reads that the Unfreeze control is off for this human, with what it needs", async function () {
      this.timeout(120_000);
      const form = await driftForm("Unfreeze");
      const unfreeze = await button(form, "Unfreeze");
      await expect(form).toHaveText(expect.stringContaining("Needs warden"), { wait: 30_000 });
      say(`the Unfreeze form: ${await form.getText()}`);
      say(`the Unfreeze control is ${(await unfreeze.isEnabled()) ? "on" : "off"}`);
      expect(await unfreeze.isEnabled()).toBe(false);
    });
  } else if (act === "plan") {
    it("makes a plan on the create-plan page", async function () {
      this.timeout(120_000);
      const machine = need("BW_FIXTURE_MACHINE");
      const operation = need("BW_FIXTURE_OPERATION");
      if (operation === "revert") {
        await driftForm("Unfreeze");
        await (await control($("main"), "a=Plan revert", "the Plan revert link")).click();
      } else {
        await go(`/plans/new?${new URLSearchParams({ release: need("BW_FIXTURE_RELEASE"), machine, operation })}`);
      }
      await expect($("main h2")).toHaveText("Create a plan", { wait: 30_000 });
      const form = await control($("main"), 'form[aria-label="Create plan"]', "the create-plan form");
      say(`the operation offered: ${await (await control(form, "select", "the operation choice")).getValue()}`);
      await press(form, "Create plan");
      await browser.waitUntil(async () => /\/plans\/pln_[a-z2-7]+$/.test(await browser.getUrl()), { timeout: 60_000, timeoutMsg: "the plan page did not open within 60 s" });
      const plan = (await browser.getUrl()).split("/").at(-1)!;
      await expect($('[data-testid="plan-state-badge"]')).toHaveText(expect.stringContaining("Waits for approval"), { wait: 30_000 });
      say(`plan ${plan}: ${await $("main h2").getText()}, ${await $('[data-testid="plan-state-badge"]').getText()}`);
    });
  } else if (act === "approve") {
    it("approves the plan on its page", async function () {
      this.timeout(120_000);
      await go(`/plans/${need("BW_FIXTURE_PLAN")}`);
      await expect($('[data-testid="plan-state-badge"]')).toHaveText(expect.stringContaining("Waits for approval"), { wait: 30_000 });
      const unseen = $('[data-testid="unseen-overwrite"]');
      say(`unseen overwrite: ${(await unseen.isExisting()) ? await unseen.getText() : "none"}`);
      await (await control($("main"), "button=Approve", "the Approve button")).click();
      // An adopt plan is then Approved; an apply-config plan (the revert) waits for a warden to start it, which is the next act.
      await expect($('[data-testid="plan-state-badge"]')).toHaveText(expect.stringMatching(/Approved|Waits to start/), { wait: 60_000 });
      say(`approved: ${await $("main h2").getText()}, ${await $('[data-testid="plan-state-badge"]').getText()}`);
    });
  } else if (act === "start") {
    it("starts the apply on the plan's page", async function () {
      this.timeout(120_000);
      await go(`/plans/${need("BW_FIXTURE_PLAN")}`);
      await expect($('[data-testid="plan-state-badge"]')).toHaveText(expect.stringContaining("Waits to start"), { wait: 30_000 });
      await (await control($("main"), "button=Start apply", "the Start apply button")).click();
      await expect($('[data-testid="start-answer"]')).toHaveText(expect.stringContaining("Apply started"), { wait: 60_000 });
      say(`started: ${await $('[data-testid="start-answer"]').getText()}`);
    });
  } else {
    throw new Error(`BW_FIXTURE_ACT must be one of account, resolve, takeover, enter, scope-account, mark, release, scopes, exit, freeze, unfreeze, unfreeze-off, plan, approve, start, not ${act}`);
  }
});
