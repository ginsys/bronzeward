// The administrator talosconfig from the cluster page, in a real browser under the shipped headers (persistence and API §3.4,
// ginsys/bronzeward#1481): one press downloads the file, and the page keeps none of it. A cluster is connected through the page first,
// with the two stand-in Talos nodes, so that its secrets set is held.
//
// The downloaded file holds a private key. It is read in this process only, only booleans and names are asserted of it, so that no
// failure message prints it, and it is removed after. The case takes no screenshot (retention.test.ts) and never reads the file, or
// any part of it, over WebDriver, whose log the artifact scan reads.
import { existsSync, readdirSync, readFileSync, rmSync, statSync } from "node:fs";
import { $, browser, expect } from "@wdio/globals";
import { CONTROL, FIXTURE_ISSUER } from "../auth.conf.ts";
import { downloads } from "../wdio.conf.ts";
import { disposable, fixtureSignIn, storageEmptyAfterPause } from "./helpers.ts";

const CLUSTER = "orchard";
const FILE = `talosconfig-${CLUSTER}`;
// Base64 of "-----BEGIN": every key and certificate a talosconfig holds starts so.
const PEM = "LS0tLS1CRUdJTi";

// The folder the running browser saves to, and the files of this case in it: the name the page gives, with the counter or
// the unfinished-download suffix a browser adds to it, and no other name.
const folder = () => downloads(browser.capabilities.browserName?.toLowerCase() === "safari");
// A counter is " (1)" in Chrome, "(1)" in Firefox and " 2" in Safari, and a browser may add the extension of the file's type.
const own = new RegExp(`^${FILE}( ?\\(\\d+\\)| \\d+)?(\\.(yaml|yml|txt))?(\\.(crdownload|part|download))?$`);
const present = () => (existsSync(folder()) ? readdirSync(folder()).filter((f) => own.test(f)) : []);
// Safari saves to the account's own downloads folder: what stood there before this run is not this case's to read or remove.
let before_: ReadonlySet<string> = new Set();
const downloaded = () => present().filter((f) => !before_.has(f));
const removeDownloaded = () => {
  for (const f of downloaded()) rmSync(`${folder()}/${f}`, { force: true });
};

async function connect(): Promise<void> {
  const at = await disposable("start=normal");
  expect((await fetch(`${CONTROL}/talos`, { method: "POST" })).status).toBe(200);
  await fixtureSignIn("h-importer", {}, { upstream: at });
  await $('nav[aria-label="Main"]').$("a=Machines").click();
  await $("main").$("button=Connect a cluster").click();
  await expect($("main h2")).toHaveText("Connect a cluster");
  const chosen = await browser.execute(async (issuer: string) => {
    const input = document.querySelector<HTMLInputElement>('main input[name="file"]')!;
    const r = await fetch(`${issuer}/synthetic-document?name=talosconfig`);
    const files = new DataTransfer();
    files.items.add(new File([await r.text()], "talosconfig", { type: "application/yaml" }));
    input.files = files.files;
    input.dispatchEvent(new Event("change", { bubbles: true }));
    return input.files.length === 1;
  }, FIXTURE_ISSUER);
  expect(chosen).toBe(true);
  await $('input[name="name"]').setValue(CLUSTER);
  await $("main form").$("button=Read cluster").click();
  await expect($('[data-testid="onboard-found"]')).toHaveText(expect.stringContaining("2 members"), { wait: 60_000 });
  await $("main form").$("button=Connect this cluster").click();
  await expect($('[data-testid="onboard-result"]')).toHaveText(expect.stringMatching(/^Onboarded\./), { wait: 180_000 });
}

describe("the administrator talosconfig", () => {
  before(() => {
    before_ = new Set(present());
  });
  after(removeDownloaded);

  it("is downloaded on one press, and the page keeps none of it", async function () {
    this.timeout(300_000);
    await connect();
    await $('nav[aria-label="Main"]').$("a=Clusters").click();
    await $("main").$(`a=${CLUSTER}`).click();
    const button = $("button=Download talosconfig");
    await expect(button).toBeEnabled({ wait: 30_000 });
    // Counts what the page puts on the clipboard from here on, and notes a console line that holds a key or certificate.
    await browser.execute((pem: string) => {
      const w = window as unknown as { bwClipboard: number; bwConsole: boolean };
      w.bwClipboard = 0;
      w.bwConsole = false;
      for (const m of ["debug", "error", "info", "log", "trace", "warn"] as const) {
        const real = console[m].bind(console);
        console[m] = (...args: unknown[]) => {
          if (args.some((a) => String(a).includes(pem) || (JSON.stringify(a) ?? "").includes(pem))) w.bwConsole = true;
          real(...args);
        };
      }
      const count = () => void w.bwClipboard++;
      document.addEventListener("copy", count);
      if (navigator.clipboard !== undefined) {
        navigator.clipboard.writeText = async () => count();
        navigator.clipboard.write = async () => count();
      }
    }, PEM);
    await button.click();
    await expect($('[data-testid="handout-answer"]')).toHaveText(expect.stringContaining(`Your browser was asked to save ${FILE} with your downloads.`), { wait: 60_000 });

    let name = "";
    await browser.waitUntil(async () => {
      const [first, ...more] = downloaded().filter((f) => !/\.(crdownload|part|download)$/.test(f));
      if (first === undefined || more.length > 0 || statSync(`${folder()}/${first}`).size === 0) return false;
      name = first;
      return true;
    }, { timeout: 30_000, timeoutMsg: "no single finished download appeared" });
    // Booleans only: a failed assertion prints what it compares.
    const lines = readFileSync(`${folder()}/${name}`, "utf8").split("\n").map((l) => l.trim());
    const holds = (prefix: string) => lines.some((l) => l.startsWith(prefix));
    expect(lines.includes(`context: ${CLUSTER}`)).toBe(true);
    expect([holds(`ca: ${PEM}`), holds(`crt: ${PEM}`), holds(`key: ${PEM}`)]).toEqual([true, true, true]);
    expect(holds("endpoints:")).toBe(true);
    // One press made one download: a second one, finished or not, would show by now.
    await browser.pause(3000);
    expect(downloaded().length).toBe(1);
    removeDownloaded();

    const kept = await browser.execute((pem: string) => ({
      page: document.documentElement.outerHTML.includes(pem),
      address: location.href.includes(pem),
      clipboard: (window as unknown as { bwClipboard: number }).bwClipboard,
      console: (window as unknown as { bwConsole: boolean }).bwConsole,
    }), PEM);
    expect(kept).toEqual({ page: false, address: false, clipboard: 0, console: false });
    // The control for the reads above: each sees what it looks for once it is there.
    const control = await browser.execute(async (pem: string) => {
      const mark = document.body.appendChild(document.createElement("p"));
      mark.textContent = pem;
      const page = document.documentElement.outerHTML.includes(pem);
      mark.remove();
      await navigator.clipboard.writeText("");
      console.debug({ planted: pem });
      const w = window as unknown as { bwClipboard: number; bwConsole: boolean };
      return { page, clipboard: w.bwClipboard, console: w.bwConsole };
    }, PEM);
    expect(control).toEqual({ page: true, clipboard: 1, console: true });
    await storageEmptyAfterPause();
  });
});
