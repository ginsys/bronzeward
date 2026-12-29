// The configuration of a cluster by place (ginsys/bronzeward#1730): a person opens a cluster, presses "Configuration" and reads for
// all machines and for the workers each setting, the fragment that gives it and which machines set it otherwise. The deployment is
// seeded with a cluster of two control planes and three workers (internal/api/e2eseed_test.go, seedPlaces). The values are synthetic.

import { $, browser, expect } from "@wdio/globals";
import { CONTROL, FIXTURE_PAGE } from "../auth.conf.ts";
import { disposable, fixtureSignIn, fromTitle, measure, type Seed, tabTo, writes } from "./helpers.ts";

const SERVER = /^Server .+, API revision \d+$/;
// The synthetic secret of the seeded fragment (buildHeld in internal/api).
const HELD = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=";

// Signs in to the seeded deployment and stands on the list of clusters.
async function clusters(seed: string, who = "h-all") {
  const at = await disposable(`start=normal&seed=${seed}`);
  const res = await fetch(`${CONTROL}/seeded`);
  expect(res.status).toBe(200);
  const { cluster } = (await res.json()) as Seed;
  expect(await fixtureSignIn(who, {}, { upstream: at })).toMatch(SERVER);
  expect(await browser.getUrl()).toContain(FIXTURE_PAGE);
  await $('nav[aria-label="Main"]').$("a=Clusters").click();
  return cluster;
}

// Opens the seeded cluster's page and presses "Configuration".
async function open(seed: string, who = "h-all") {
  const cluster = await clusters(seed, who);
  await $(`main a[href="/clusters/${cluster}"]`).click();
  await $("main .page-head").$("a=Configuration").click();
  await expect($("main h2")).toHaveText("Configuration of All machines", { wait: 30_000 });
  return cluster;
}

// A value that only cp-1's own settings give: an author reads it, a viewer's page holds it nowhere.
const OWN_VALUE = "registry.k8s.io/kube-apiserver";

const main = () => browser.execute(() => document.querySelector("main")!.textContent ?? "");

describe("the configuration of a cluster by place (#1730)", () => {
  it("right after an import it names the machines and says that each gets its own settings", async function () {
    this.timeout(240_000);
    await open("places-import");
    await expect($("main .near")).toHaveText(expect.stringContaining("No fragment gives a setting here."), { wait: 30_000 });
    await expect($("main .places")).toHaveText(expect.stringContaining("w-3"));
  });

  it("shows each setting, its fragment and the machines that set it otherwise, by keyboard too, and never a secret", async function () {
    this.timeout(240_000);
    const cluster = await open("places");
    await expect($("main .near")).toHaveText(expect.stringContaining("max-pods"), { wait: 30_000 });
    await expect($("main .near")).toHaveText(expect.stringContaining("secret, kept in OpenBao"));
    expect(await browser.getPageSource()).not.toContain(HELD); // once: the secret's row was read just above.

    // Each place is reached by Tab, and Enter opens it.
    await fromTitle();
    const workers = `/clusters/${cluster}/configuration?place=worker`;
    for (const place of ["all", "controlplane", "worker"]) await tabTo((f) => f.href === `/clusters/${cluster}/configuration?place=${place}`, place);
    await browser.keys("Enter");
    await expect($("main h2")).toHaveText("Configuration of Workers", { wait: 30_000 });
    expect(await browser.getUrl()).toContain(workers);
    await expect($("main .near")).toHaveText(expect.stringContaining("w-2"), { wait: 30_000 });

    // What all machines give is closed, and Tab and Enter open it.
    expect(await $("main details.far").getAttribute("open")).toBe(null);
    await fromTitle();
    await tabTo((f) => f.tag === "SUMMARY" && f.text.startsWith("From All machines"), "From All machines");
    await browser.keys("Enter");
    await expect($("main details.far")).toHaveAttribute("open", expect.anything());
    await expect($("main details.far")).toHaveText(expect.stringContaining("vm.max_map_count"));

    const seen = await measure();
    expect(seen.contrast).toBeGreaterThanOrEqual(4.5);
    expect(seen.small).toBe(0);
    expect(await writes()).toEqual([]); // once: both places were read and shown above, and the page has no control that writes.
  });

  it("says what cannot be read and what a publication would refuse", async function () {
    this.timeout(240_000);
    await open("places-unread");
    await expect($("main")).toHaveText(expect.stringContaining("cannot be read setting by setting"), { wait: 30_000 });
    expect(await main()).toContain("Not to be read: fragment legacy (layer override), at w-3.");
    expect(await main()).toContain("fragment rack is selected and has no revision (w-3).");
  });
});

describe("adding a setting on the page Configuration (#1731)", () => {
  it("finds one by part of its name and adds it, all by keyboard, and Changes undoes it", async function () {
    this.timeout(240_000);
    const cluster = await open("places");
    await expect($("main .add button")).toExist({ wait: 30_000 });
    await fromTitle();
    await tabTo((f) => f.tag === "BUTTON" && f.text === "Add a setting", "Add a setting");
    await browser.keys("Enter");
    await expect($("main .adding input[type=search]")).toBeFocused();
    await browser.keys([..."sysctl"]);
    await tabTo((f) => f.text.startsWith("SysctlConfig · params"), "the kernel settings");
    await browser.keys("Enter");
    // The cursor stands on the name that the setting needs, and Tab reaches the value.
    await expect($("main .adding").$("label*=Name").$("input")).toBeFocused();
    await browser.keys([..."net.core.somaxconn"]);
    await browser.keys("Tab");
    await browser.keys([..."1024"]);
    let seen = await measure();
    expect(seen.contrast).toBeGreaterThanOrEqual(4.5);
    expect(seen.small).toBe(0);
    await tabTo((f) => f.tag === "BUTTON" && f.text === "Add", "Add");
    await browser.keys("Enter");

    await expect($("main .waits-here")).toHaveText(expect.stringContaining("params.net.core.somaxconn"), { wait: 30_000 });
    await expect($("main .waits-here li.setting")).toBeFocused();
    seen = await measure();
    expect(seen.contrast).toBeGreaterThanOrEqual(4.5);
    expect(seen.small).toBe(0);

    await fromTitle();
    await tabTo((f) => f.href === `/clusters/${cluster}/changes` && f.text === "Changes (1 waits)", "Changes (1 waits)");
    await browser.keys("Enter");
    await expect($$("main tbody button")).toBeElementsArrayOfSize(1, { wait: 30_000 });
    await expect($("main tbody")).toHaveText(expect.stringContaining("net.core.somaxconn"));
    await fromTitle();
    await tabTo((f) => f.tag === "BUTTON" && f.text === "Undo", "Undo");
    await browser.keys("Enter");
    await expect($("main")).toHaveText(expect.stringContaining("No change waits in this cluster."), { wait: 30_000 });
  });
});

// The link to share settings comes into the header once the machines' positions are read. It moved "Configuration" from
// under a press: onto its place in a narrow window, and the whole row down at 1280 pixels.
describe("the cluster page's header (#1730)", () => {
  for (const width of [undefined, 1280]) {
    it(`keeps its buttons where they are while the machines' states come in, at ${width ?? "the driver's"} width`, async function () {
      this.timeout(240_000);
      const size = await browser.getWindowSize();
      try {
        const cluster = await clusters("places-unread");
        await browser.setWindowSize(width ?? size.width, size.height);
        await browser.execute(() => {
          const w = window as unknown as { fetch: typeof fetch; release: () => void };
          const real = w.fetch.bind(window);
          const held = new Promise<void>((done) => (w.release = done));
          w.fetch = async (input, init) => {
            if (String(input instanceof Request ? input.url : input).includes("/position")) await held;
            return real(input, init);
          };
        });
        await $(`main a[href="/clusters/${cluster}"]`).click();
        await expect($("main .page-head").$("a=Configuration")).toExist({ wait: 30_000 });
        const places = () =>
          browser.execute(() => {
            scrollTo(0, 0); // where a button stands on the page, not where the page happens to be scrolled to
            return [...document.querySelectorAll("main .page-head .actions a")]
              .filter((e) => ["Configuration", "Changes", "Standing approval rules"].includes(e.textContent ?? ""))
              .map((e) => `${e.textContent} at ${e.getBoundingClientRect().x},${e.getBoundingClientRect().y}`);
          });
        const before = await places();
        expect(before.length).toBe(3);
        await browser.execute(() => (window as unknown as { release: () => void }).release());
        await expect($("main .page-head").$("a=Share settings between machines")).toExist({ wait: 30_000 });
        expect(await places()).toEqual(before);
        const ends = await browser.execute(() =>
          [...document.querySelectorAll("main .page-head .actions a")]
            .filter((e) => e.textContent !== "Configuration" && e.textContent !== "Changes")
            .map((e) => Math.round(e.getBoundingClientRect().right)),
        );
        expect(ends.length).toBe(2);
        expect(ends[1]).toBe(ends[0]); // the link's own row ends where the row above it ends
      } finally {
        await browser.setWindowSize(size.width, size.height);
      }
    });
  }
});

// Presses a machine's name on the page by place.
async function press(cluster: string, name: string) {
  await $("main .places").$(`a=${name}`).click();
  await expect($("main h2")).toHaveText(`Configuration of ${name}`, { wait: 30_000 });
  expect(await browser.getUrl()).toContain(`/clusters/${cluster}/configuration?machine=`);
}

describe("the configuration of one machine (#1730)", () => {
  it("right after an import it shows the machine's own settings, by keyboard too, and never a secret", async function () {
    this.timeout(240_000);
    const cluster = await open("places-import");
    await fromTitle();
    await tabTo((f) => f.href?.startsWith(`/clusters/${cluster}/configuration?machine=`) === true && f.text === "cp-1", "cp-1");
    await browser.keys("Enter");
    await expect($("main h2")).toHaveText("Configuration of cp-1", { wait: 30_000 });
    await expect($("main .near")).toHaveText(expect.stringContaining("its own settings"), { wait: 30_000 });
    await expect($("main .near")).toHaveText(expect.stringContaining("secret, kept in OpenBao"));
    await expect($("main .near")).toHaveText(expect.stringContaining(OWN_VALUE));
    const seen = await measure();
    expect(seen.contrast).toBeGreaterThanOrEqual(4.5);
    expect(seen.small).toBe(0);
    expect(await writes()).toEqual([]); // once: the page was read and shown above, and it has no control that writes.
  });

  it("says which setting today's order decides, and does not leave it in a closed section", async function () {
    this.timeout(240_000);
    const cluster = await open("places-order");
    await press(cluster, "cp-1");
    await expect($("main")).toHaveText(expect.stringContaining("Decided by the order in which the texts are put together today, not by their place: KubeNetworkConfig /dnsDomain."), { wait: 30_000 });
    const all = $("main").$("details*=From All machines");
    await expect(all).toHaveAttribute("open", expect.anything());
    await expect(all).toHaveText(expect.stringContaining("office.example.test"));
    await expect(all).toHaveText(expect.stringContaining("its own settings"));
    await expect(all).toHaveText(expect.stringContaining("secret, kept in OpenBao"));
    expect(await browser.getPageSource()).not.toContain(HELD); // once: the seeded secret's row was read just above.
  });

  it("names why a machine cannot be read, and is reached from the machine's page", async function () {
    this.timeout(240_000);
    const cluster = await open("places-unread");
    await press(cluster, "w-3");
    await expect($("main")).toHaveText(expect.stringContaining("This machine cannot be read setting by setting: a text cannot be read as settings."), { wait: 30_000 });
    await $("main").$("a=Page of this machine").click();
    await $("main .page-head").$("a=Configuration").click();
    await expect($("main h2")).toHaveText("Configuration of w-3", { wait: 30_000 });
  });

  it("shows a viewer what the server answers, and no hint of who wins on a setting of its own", async function () {
    this.timeout(240_000);
    const cluster = await open("places", "h-viewer");
    await press(cluster, "cp-1");
    await expect($("main")).toHaveText(expect.stringContaining("You may not read this machine's own settings."), { wait: 30_000 });
    await expect($("main .near")).toHaveText(expect.stringContaining("not shown to you"));
    expect(await $("main .near").$$("s").length).toBe(0); // once: the section's withheld row was read just above.
    expect(await browser.getPageSource()).not.toContain(OWN_VALUE); // once: the section's withheld row was read just above.
    expect(await writes()).toEqual([]); // once: the page was read and shown above, and it has no control that writes.
  });
});
