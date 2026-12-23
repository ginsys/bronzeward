// A file of the page that does not load as it starts (client contracts §7 item 6.4): the page reloads after
// a delay, three times, then says so (public/boot.js). The driver aborts the page's own style sheet, so the
// failure is one of a real start, across real reloads; the application still runs without it. Aborting a
// request needs WebDriver BiDi, which safaridriver lacks: there the case is skipped, and the unit test of
// boot.js is what holds.
import { $, browser, expect } from "@wdio/globals";

describe("a page one of whose files does not load", () => {
  before(function () {
    if (!browser.isBidi) this.skip();
  });

  it("reloads three times, then says so, and starts afresh once the file is back", async () => {
    const styles = await browser.mock("**/assets/*.css");
    styles.abort();
    try {
      await browser.url("/machines?cluster=c1");
      const alert = $("body > p[role=alert]");
      // Three delays of 5 s; the alert appears only on the load after the third.
      await alert.waitForExist({ timeout: 45_000 });
      await expect(alert).toHaveText("Bronzeward did not load. Reload the page to try again.");
      expect(await browser.execute(() => sessionStorage.getItem("bronzeward-boot-reloads"))).toBe("3");
    } finally {
      await styles.restore();
    }
    await browser.refresh();
    await browser.waitUntil(async () => (await browser.execute(() => sessionStorage.getItem("bronzeward-boot-reloads"))) === null, {
      timeoutMsg: "a load that got every file kept the count",
    });
    await expect($("body > p[role=alert]")).not.toExist();
  });
});
