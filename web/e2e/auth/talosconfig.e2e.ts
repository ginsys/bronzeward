// The administrator talosconfig and kubeconfig from the cluster page, in a real browser under the shipped headers (persistence and
// API §3.4, ginsys/bronzeward#1481 and #1486): one press downloads each file, and the page keeps none of it. A cluster is connected
// through the page first, with the two stand-in Talos nodes, so that its secrets set is held.
//
// A downloaded file holds a private key. It is read in this process only, only booleans and names are asserted of it, so that no
// failure message prints it, and it is removed after. The case takes no screenshot (retention.test.ts) and never reads a file, or
// any part of it, over WebDriver, whose log the artifact scan reads.
import { existsSync, readdirSync, readFileSync, rmSync, statSync } from "node:fs";
import { $, browser, expect } from "@wdio/globals";
import { Key } from "webdriverio";
import { CONTROL, FIXTURE_ISSUER } from "../auth.conf.ts";
import { downloads } from "../wdio.conf.ts";
import { disposable, fixtureSignIn, storageEmptyAfterPause } from "./helpers.ts";

// A name per run: Safari saves to the account's own downloads folder, where only this run's two file names are this case's.
const CLUSTER = `orchard-${Date.now().toString(36)}`;
type Kind = "talosconfig" | "kubeconfig";
// Base64 of "-----BEGIN": every key and certificate either file holds starts so.
const PEM = "LS0tLS1CRUdJTi";
const UNFINISHED = /\.(crdownload|part|download)$/;

// The folder the running browser saves to, and the files of this case in it: the name the page gives, with the counter or
// the unfinished-download suffix a browser adds to it, and no other name.
const folder = () => downloads(browser.capabilities.browserName?.toLowerCase() === "safari");
// A counter is " (1)" in Chrome, "(1)" in Firefox and " 2" in Safari, and a browser may add the extension of the file's type.
const own = (kinds: string) => new RegExp(`^(${kinds})-${CLUSTER}( ?\\(\\d+\\)| \\d+)?(\\.(yaml|yml|txt))?(\\.(crdownload|part|download))?$`);
const downloaded = (kinds = "talosconfig|kubeconfig") => (existsSync(folder()) ? readdirSync(folder()).filter((f) => own(kinds).test(f)) : []);
// Recursive: Safari's unfinished download is a directory.
const removeDownloaded = () => {
  for (const f of downloaded()) rmSync(`${folder()}/${f}`, { recursive: true, force: true });
};

async function connect(): Promise<void> {
  const at = await disposable("start=normal");
  expect((await fetch(`${CONTROL}/talos?kubernetes-ca`, { method: "POST" })).status).toBe(200);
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

// Presses a kind's button and returns the lines of the one file that press downloaded, which is removed.
async function download(kind: Kind): Promise<string[]> {
  await $(`button=Download ${kind}`).click();
  await expect($("main")).toHaveText(expect.stringContaining(`Your browser was asked to save ${kind}-${CLUSTER} with your downloads.`), { wait: 60_000 });
  let name = "";
  await browser.waitUntil(async () => {
    const [first, ...more] = downloaded(kind).filter((f) => !UNFINISHED.test(f));
    if (first === undefined || more.length > 0 || statSync(`${folder()}/${first}`).size === 0) return false;
    name = first;
    return true;
  }, { timeout: 30_000, timeoutMsg: `no single finished ${kind} download appeared` });
  const lines = readFileSync(`${folder()}/${name}`, "utf8").split("\n").map((l) => l.trim());
  // One press made one download: a second one, finished or not, would show by now.
  await browser.pause(3000);
  // Every administrator file of this run, of either kind: the press made this one and no other.
  expect(downloaded()).toEqual(downloaded(kind));
  expect(downloaded(kind).length).toBe(1);
  removeDownloaded();
  return lines;
}

describe("the administrator talosconfig and kubeconfig", () => {
  // After a failed case too, and once no browser is still writing.
  after(async () => {
    await browser.waitUntil(() => Promise.resolve(!downloaded().some((f) => UNFINISHED.test(f))), { timeout: 10_000 }).catch(() => false);
    removeDownloaded();
  });

  it("are each downloaded on one press, and the page keeps none of them", async function () {
    this.timeout(300_000);
    await connect();
    await $('nav[aria-label="Main"]').$("a=Clusters").click();
    await $("main").$(`a=${CLUSTER}`).click();
    // Shown once the Talos access read above it has ended (ginsys/bronzeward#1773).
    await expect($("button=Download talosconfig")).toBeDisplayed({ wait: 30_000 });
    await expect($("button=Download talosconfig")).toBeEnabled();
    await expect($("button=Download kubeconfig")).toBeEnabled();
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

    // Enter in the hours field is neither button: nothing is asked for, and the page stays.
    const address = await browser.getUrl();
    await $('input[name="hours"]').click();
    await browser.keys(Key.Enter);
    await browser.pause(3000);
    expect([downloaded().length, await browser.getUrl()]).toEqual([0, address]);
    // once: a press draws the answer's "Asking for the file." in its own render (web/src/handout.tsx), and the pause above outlasts it.
    expect(await $('[data-testid="handout-answer"]').isExisting()).toBe(false);

    for (const kind of ["talosconfig", "kubeconfig"] as const) {
      const lines = await download(kind);
      // Booleans only: a failed assertion prints what it compares.
      const holds = (prefix: string) => lines.some((l) => l.replace(/^- /, "").startsWith(prefix));
      expect(lines.some((l) => l === `context: ${CLUSTER}` || l === `current-context: ${CLUSTER}`)).toBe(true);
      if (kind === "talosconfig") {
        expect([holds(`ca: ${PEM}`), holds(`crt: ${PEM}`), holds(`key: ${PEM}`), holds("endpoints:")]).toEqual([true, true, true, true]);
      } else {
        expect([holds(`certificate-authority-data: ${PEM}`), holds(`client-certificate-data: ${PEM}`), holds(`client-key-data: ${PEM}`), holds("server: https://")]).toEqual([true, true, true, true]);
      }
    }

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
