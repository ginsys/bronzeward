// The changes that wait in a cluster (ginsys/bronzeward#1731): a person opens a cluster, presses "Changes", reads each change and
// takes one back with Undo, by keyboard. The deployment is seeded with five changes (internal/api/e2eseed_test.go, seedWaiting).
// The values are synthetic.

import { $, $$, browser, expect } from "@wdio/globals";
import { CONTROL, FIXTURE_PAGE } from "../auth.conf.ts";
import { disposable, fixtureSignIn, fromTitle, measure, type Seed, tabTo, writes } from "./helpers.ts";

const SERVER = /^Server .+, API revision \d+$/;

describe("the changes that wait in a cluster (#1731)", () => {
  it("opens from the cluster's page, undoes each change by keyboard and then says none waits", async function () {
    this.timeout(240_000);
    const at = await disposable("start=normal&seed=places-changes");
    const res = await fetch(`${CONTROL}/seeded`);
    expect(res.status).toBe(200);
    const { cluster } = (await res.json()) as Seed;
    expect(await fixtureSignIn("h-all", {}, { upstream: at })).toMatch(SERVER);
    expect(await browser.getUrl()).toContain(FIXTURE_PAGE);
    await $('nav[aria-label="Main"]').$("a=Clusters").click();
    await $(`main a[href="/clusters/${cluster}"]`).click();
    await $("main .page-head").$("a=Changes").click();
    await expect($("main h2")).toHaveText("Changes", { wait: 30_000 });
    await expect($$("main tbody button")).toBeElementsArrayOfSize(5, { wait: 30_000 });
    await expect($("main")).toHaveText(expect.stringContaining("cp-1"), { wait: 30_000 });

    const seen = await measure();
    expect(seen.contrast).toBeGreaterThanOrEqual(4.5);
    expect(seen.small).toBe(0);

    // Tab reaches the first Undo, Enter presses it, and the focus then stands on the next one.
    await fromTitle();
    await tabTo((f) => f.tag === "BUTTON" && f.text === "Undo", "Undo");
    for (let left = 4; left >= 0; left--) {
      await browser.keys("Enter");
      await expect($$("main tbody button")).toBeElementsArrayOfSize(left, { wait: 30_000 });
      if (left > 0) await browser.waitUntil(() => browser.execute(() => document.activeElement?.textContent === "Undo"), { timeout: 30_000, timeoutMsg: "focus did not move to the next Undo" });
    }
    await expect($("main")).toHaveText(expect.stringContaining("No change waits in this cluster."));
    expect((await writes()).filter((w) => w.startsWith("DELETE "))).toHaveLength(5);
  });

  it("shows what each machine would get, and follows an undo, by keyboard", async function () {
    this.timeout(240_000);
    const at = await disposable("start=normal&seed=places-changes");
    const { cluster } = (await (await fetch(`${CONTROL}/seeded`)).json()) as Seed;
    expect(await fixtureSignIn("h-all", {}, { upstream: at })).toMatch(SERVER);
    await $('nav[aria-label="Main"]').$("a=Clusters").click();
    await $(`main a[href="/clusters/${cluster}"]`).click();
    await $("main .page-head").$("a=Changes").click();
    const machine = (name: string) => $(`//main//details[contains(@class,"machine-gets")][summary/b[text()="${name}"]]`);
    await expect($$("main details.machine-gets")).toBeElementsArrayOfSize(5, { wait: 30_000 });
    await browser.waitUntil(async () => !(await $("main .comparisons").getText()).includes("Reading..."), { timeout: 30_000, timeoutMsg: "a machine is still being read" });

    // The change at All machines that a control plane takes and a worker does not.
    const open = async (name: string) => {
      if ((await machine(name).getAttribute("open")) !== null) return;
      await fromTitle();
      await tabTo((f) => f.tag === "SUMMARY" && f.text.startsWith(name), name);
      await browser.keys("Enter");
      await expect(machine(name)).toHaveAttribute("open", expect.anything());
    };
    const line = (name: string) => machine(name).$(`.//li[contains(@class,"setting")][contains(.,"max-pods")]`);
    await open("cp-2");
    await expect(line("cp-2")).toHaveText(expect.stringContaining("With the changes: 150"));
    await open("w-1");
    await expect(line("w-1")).toHaveText(expect.stringContaining("Stays: \"200\""));
    await expect(line("w-1")).toHaveText(expect.stringContaining("a change that waits at All machines"));
    const seen = await measure();
    expect(seen.contrast).toBeGreaterThanOrEqual(4.5);
    expect(seen.small).toBe(0);

    const undo = "Undo machine.kubelet extraArgs.max-pods, All machines";
    await fromTitle();
    await tabTo((f) => f.label === undo, undo);
    await browser.keys("Enter");
    await expect($$("main tbody button")).toBeElementsArrayOfSize(4, { wait: 30_000 });
    // A setting that another change still touches is on the new answer, not on "Reading...".
    await browser.waitUntil(async () => (await machine("cp-2").getText().then((t) => t.includes("max_map_count") && !t.includes("max-pods"))), { timeout: 30_000, timeoutMsg: "cp-2 does not show the answer without the undone change" });
    await expect(machine("cp-2")).toHaveAttribute("open", expect.anything());
    expect((await writes()).map((w) => w.split(" ")[0])).toEqual(["DELETE"]);
  });

  it("changes a setting by keyboard, shows it waiting on its row, and Changes undoes it", async function () {
    this.timeout(240_000);
    const at = await disposable("start=normal&seed=places");
    const { cluster } = (await (await fetch(`${CONTROL}/seeded`)).json()) as Seed;
    expect(await fixtureSignIn("h-all", {}, { upstream: at })).toMatch(SERVER);
    await $('nav[aria-label="Main"]').$("a=Clusters").click();
    await $(`main a[href="/clusters/${cluster}"]`).click();
    await $("main .page-head").$("a=Configuration").click();
    const change = "Change machine.sysctls vm.max_map_count";
    await expect($(`main button[aria-label="${change}"]`)).toExist({ wait: 30_000 });

    // The panel opens with the focus in its field, which holds the value as it stands.
    await fromTitle();
    await tabTo((f) => f.label === change, change);
    await browser.keys("Enter");
    await expect($("main form.change input")).toBeFocused({ wait: 30_000 });
    await expect($("main form.change input")).toHaveValue("262144");
    const seen = await measure();
    expect(seen.contrast).toBeGreaterThanOrEqual(4.5);
    expect(seen.small).toBe(0);
    await browser.keys(["Control", "a"]);
    await browser.keys("524288");
    await browser.keys("Enter");
    await expect($("main .waiting")).toHaveText(expect.stringContaining("524288"), { wait: 30_000 });

    await fromTitle();
    await tabTo((f) => f.href === `/clusters/${cluster}/changes` && f.text === "Changes (1 waits)", "Changes (1 waits)");
    await browser.keys("Enter");
    await expect($$("main tbody button")).toBeElementsArrayOfSize(1, { wait: 30_000 });
    await expect($("main tbody")).toHaveText(expect.stringContaining("vm.max_map_count"));
    await expect($("main tbody")).toHaveText(expect.stringContaining("524288"));
    await fromTitle();
    await tabTo((f) => f.tag === "BUTTON" && f.text === "Undo", "Undo");
    await browser.keys("Enter");
    await expect($("main")).toHaveText(expect.stringContaining("No change waits in this cluster."), { wait: 30_000 });
    expect((await writes()).map((w) => w.split(" ")[0])).toEqual(["POST", "DELETE"]);
  });
});
