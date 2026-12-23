// A file of the page that does not load as it starts (client contracts §7 item 6.4): the page reloads after
// a delay, three times, then says so (public/boot.js). The host serves the built files from disk, so the
// page's own style sheet is moved aside: a real 404 at a real start, across real reloads, in every browser.
// The application still runs without it, and /signed-out is the page that navigates nowhere by itself.
import { readdirSync, renameSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { $, browser, expect } from "@wdio/globals";

describe("a page one of whose files does not load", () => {
  it("reloads three times, then says so, and starts afresh once the file is back", async () => {
    // A packaged run serves a copy of the bundle, which wdio.conf.ts names.
    const assets = `${process.env["BW_SERVED_DIST"] ?? fileURLToPath(new URL("../dist", import.meta.url))}/assets`;
    const styles = readdirSync(assets).filter((f) => f.endsWith(".css")).map((f) => `${assets}/${f}`);
    expect(styles.length).toBeGreaterThan(0);
    for (const f of styles) renameSync(f, `${f}.aside`);
    try {
      await browser.url("/signed-out");
      const alert = $("body > p[role=alert]");
      // Three delays of 5 s; the alert appears only on the load after the third.
      await alert.waitForExist({ timeout: 45_000 });
      await expect(alert).toHaveText("Bronzeward did not load. Reload the page to try again.");
      expect(await browser.execute(() => sessionStorage.getItem("bronzeward-boot-reloads"))).toBe("3");
    } finally {
      for (const f of styles) renameSync(`${f}.aside`, f);
    }
    await browser.refresh();
    await browser.waitUntil(async () => (await browser.execute(() => sessionStorage.getItem("bronzeward-boot-reloads"))) === null, {
      timeoutMsg: "a load that got every file kept the count",
    });
    await expect($("body > p[role=alert]")).not.toExist();
  });
});
