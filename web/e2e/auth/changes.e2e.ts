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
    await expect($("main tbody tr")).toHaveText(expect.stringContaining("vm.max_map_count"));
    await expect($("main tbody tr")).toHaveText(expect.stringContaining("524288"));
    await fromTitle();
    await tabTo((f) => f.tag === "BUTTON" && f.text === "Undo", "Undo");
    await browser.keys("Enter");
    await expect($("main")).toHaveText(expect.stringContaining("No change waits in this cluster."), { wait: 30_000 });
    expect((await writes()).map((w) => w.split(" ")[0])).toEqual(["POST", "DELETE"]);
  });
});
