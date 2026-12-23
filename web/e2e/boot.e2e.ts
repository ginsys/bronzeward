// A file of the page that does not load (client contracts §7 item 6.4): the host answers 404, and the page
// reloads after a delay, at most three times, then says so (public/boot.js). The failing file is a style
// sheet added to a loaded page, as Trusted Types refuse a script added from a test.
import { $, browser, expect } from "@wdio/globals";
import { settled } from "./settle.ts";

const loseAStyleSheet = () =>
  browser.execute(() => {
    (window as { bwBefore?: true }).bwBefore = true;
    const link = document.createElement("link");
    link.rel = "stylesheet";
    link.href = "/assets/missing.css";
    document.head.append(link);
  });

describe("a page one of whose files does not load", () => {
  beforeEach(async () => {
    await browser.url("/machines?cluster=c1");
    await settled("/machines?cluster=c1");
  });
  afterEach(() => browser.execute(() => sessionStorage.clear()));

  it("reloads", async () => {
    await loseAStyleSheet();
    await browser.waitUntil(async () => !(await browser.execute(() => (window as { bwBefore?: true }).bwBefore)), {
      timeout: 15_000,
      timeoutMsg: "the page did not reload",
    });
  });

  it("says so once it has reloaded three times", async () => {
    await browser.execute(() => sessionStorage.setItem("bronzeward-boot-reloads", "3"));
    await loseAStyleSheet();
    await expect($("body > p[role=alert]")).toHaveText("Bronzeward did not load. Reload the page to try again.");
  });
});
