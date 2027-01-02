// The configuration of a cluster by place (ginsys/bronzeward#1730): a person opens a cluster, presses "Configuration" and reads for
// all machines and for the workers each setting, the fragment that gives it and which machines set it otherwise. The deployment is
// seeded with a cluster of two control planes and three workers (internal/api/e2eseed_test.go, seedPlaces). The values are synthetic.

import { $, browser, expect } from "@wdio/globals";
import { CONTROL, FIXTURE_PAGE } from "../auth.conf.ts";
import { api, disposable, faults, fixtureSignIn, fromTitle, measure, type Seed, tabTo, writes } from "./helpers.ts";

const SERVER = /^Server .+, API revision \d+$/;
// The synthetic secret of the seeded fragment (buildHeld in internal/api).
const HELD = "AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=";

// The deployment that the running case signed in to.
let deployed = "";

// Signs in to the seeded deployment and stands on the list of clusters.
async function clusters(seed: string, who = "h-all") {
  const at = await disposable(`start=normal&seed=${seed}`);
  deployed = at;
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
    expect(await writes()).toEqual([]); // once: both places were read and shown above, and nothing on the page was pressed.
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

describe("attaching and detaching a fragment on the page Configuration (#1731)", () => {
  it("says what each press does, names the fragment in what waits and on Changes, and gives the way out of a refusal", async function () {
    this.timeout(240_000);
    await open("places");
    // The library holds a fragment of the same name as one of the cluster's own.
    const shared = await api(deployed, "h-publisher", "PUT", "/library/fragments/gpu", { contract: "v1.14", document: "machine:\n  nodeLabels:\n    shelf: shared\n" });
    expect(shared.status).toBeLessThan(300);
    const at = async (place: string) => {
      await $("main .places > ul").$(`a*=${place}`).click();
      await expect($("main h2")).toHaveText(`Configuration of ${place}`, { wait: 30_000 });
      // At least one line: a place lists several fragments, and a single element refuses the second.
      await expect($$("main section.fragments li.fragment")).toBeElementsArrayOfSize({ gte: 1 }, { wait: 30_000 });
    };
    await at("Workers");
    await expect($("main section.fragments")).toHaveText(expect.stringContaining("From other places"));

    // A machine's page lists what that machine has for itself, and needs no line about where else to look.
    await $("main .places").$("a=w-2").click();
    await expect($("main h2")).toHaveText("Configuration of w-2", { wait: 30_000 });
    await expect($("main section.fragments")).toHaveText(expect.stringContaining("gpu"), { wait: 30_000 });
    expect(await $("main section.fragments").getText()).not.toContain("listed on that machine's page"); // once: the list was read just above.
    await at("Workers");
    await expect($("main section.fragments")).toHaveText(expect.stringContaining("A fragment that stands at one machine only is listed on that machine's page."));

    await $(`main button[aria-label="Detach platform (this cluster's)"]`).click();
    await expect($("main .press")).toHaveText(expect.stringContaining("platform (this cluster's) goes from every worker, wherever it stands now. It stays on 2 control planes."));
    const seen = await measure();
    expect(seen.contrast).toBeGreaterThanOrEqual(4.5);
    expect(seen.small).toBe(0);
    await $("main .press").$("button=Detach").click();
    await expect($("main .waits-here")).toHaveText(expect.stringContaining("Detaches fragment platform (this cluster's)"), { wait: 30_000 });

    await $("main section.fragments").$("button=Attach a fragment").click();
    await $("main .finding input").setValue("gp");
    await expect($("main .finding")).toHaveText(expect.stringContaining("library"), { wait: 30_000 });
    await $("main .finding").$("button*=this cluster's").click();
    await expect($("main .press")).toHaveText(expect.stringContaining("gpu version 1 (this cluster's) comes to every worker."));
    await $("main .press").$("button=Attach").click();
    await expect($("main .waits-here")).toHaveText(expect.stringContaining("Attaches fragment gpu version 1 (this cluster's)"), { wait: 30_000 });

    // The row at the workers is in the way of the same fragment at all machines.
    await at("All machines");
    await $(`main button[aria-label="Detach platform (this cluster's)"]`).click();
    await $("main .press").$("button=Detach").click();
    await expect($("main .press")).toHaveText(expect.stringContaining("Undo it first."), { wait: 30_000 });
    await $("main .press").$("button=Undo that change").click();
    await expect($("main .press")).toHaveText(expect.stringContaining("Undone:"), { wait: 30_000 });

    await $("main").$("a*=Changes (").click();
    await expect($("main tbody")).toHaveText(expect.stringContaining("Attaches version 1 (this cluster's)"), { wait: 30_000 });
    await expect($("main tbody")).toHaveText(expect.stringContaining("Fragment gpu"));
    await $("main tbody button").click();
    await expect($("main")).toHaveText(expect.stringContaining("No change waits in this cluster."), { wait: 30_000 });
  });

  it("lists with Detach what the server names as unreadable where a place cannot be read", async function () {
    this.timeout(120_000);
    await open("places-unread");
    await $("main .places > ul").$("a*=Workers").click();
    await expect($("main section.fragments")).toHaveText(expect.stringContaining("Other fragments cannot be listed now."), { wait: 30_000 });
    await expect($("main section.fragments")).toHaveText(expect.stringContaining("stands at w-3"));
    expect(await $(`main button[aria-label^="Attach legacy"]`).isExisting()).toBe(false); // once: the line was read just above.
    await $(`main button[aria-label="Detach legacy (this cluster's)"]`).click();
    await $("main .press").$("button=Detach").click();
    await expect($("main .waits-here")).toHaveText(expect.stringContaining("Detaches fragment legacy (this cluster's)"), { wait: 30_000 });
  });
});

describe("attaching and detaching a profile on the page Configuration (#1731)", () => {
  it("shows what stands from the server's own read, takes the newer version, detaches one, and names the profile in a refusal", async function () {
    this.timeout(240_000);
    await open("places-profiles");
    // A newer tuning, and a profile base that holds it: the page has a newer version to offer.
    const tuning = await api(deployed, "h-publisher", "PUT", "/library/fragments/tuning", { contract: "v1.14", document: "machine:\n  nodeLabels:\n    tuned: \"yes\"\n" });
    expect(tuning.status).toBeLessThan(300);
    const base = (await api(deployed, "h-all", "GET", "/profiles")).body!["items"] as { name: string; revision: string }[];
    const newer = await api(deployed, "h-publisher", "PUT", "/library/profiles/base", { fragments: [tuning.body!["revision"]], baseRevision: base.find((p) => p.name === "base")!.revision });
    expect(newer.status).toBeLessThan(300);

    await $("main .places > ul").$("a*=Workers").click();
    await expect($("main h2")).toHaveText("Configuration of Workers", { wait: 30_000 });
    const section = $("main section.profiles");
    await expect(section).toHaveText(expect.stringContaining("Newer: version 2"), { wait: 30_000 });
    await expect(section).toHaveText(expect.stringContaining("Brings tuning version 1 (library)."));
    await expect(section).toHaveText(expect.stringContaining("on 2 of 3 machines"));

    // The profile that stands holds another version of tuning, so the server refuses the fragment and names the profile.
    await $("main section.fragments").$("button=Attach a fragment").click();
    await $("main .finding input").setValue("tun");
    await expect($("main .finding")).toHaveText(expect.stringContaining("library"), { wait: 30_000 });
    await $("main .finding").$("button*=tuning").click();
    await $("main .press").$("button=Attach").click();
    await expect($("main .press")).toHaveText(expect.stringContaining("Not changed: profile base brings it."), { wait: 30_000 });
    await $("main .press").$("button=Show profile base").click();
    expect(await browser.execute(() => document.activeElement?.textContent ?? "")).toContain("base");
    await $("main .press").$("button=Cancel").click();

    await $(`main button[aria-label="Attach profile base (library), version 2"]`).click();
    await expect($("main .press")).toHaveText(expect.stringContaining("Profile base version 2 (library) comes to every worker."), { wait: 30_000 });
    const seen = await measure();
    expect(seen.contrast).toBeGreaterThanOrEqual(4.5);
    expect(seen.small).toBe(0);
    await $("main .press").$("button=Attach").click();
    await expect($("main .waits-here")).toHaveText(expect.stringContaining("Attaches profile base version 2 (library)"), { wait: 30_000 });

    await $(`main button[aria-label="Detach profile storage (library)"]`).click();
    await expect($("main .press")).toHaveText(expect.stringContaining("Profile storage (library) goes from every worker"), { wait: 30_000 });
    await $("main .press").$("button=Detach").click();
    await expect($("main .waits-here")).toHaveText(expect.stringContaining("Detaches profile storage (library)"), { wait: 30_000 });

    await $("main").$("a*=Changes (").click();
    await expect($("main tbody")).toHaveText(expect.stringContaining("Profile base"), { wait: 30_000 });
    await expect($("main tbody")).toHaveText(expect.stringContaining("Profile storage"));
  });
});

describe("the network cards of one machine (#1731)", () => {
  it("shows what each card has, refuses a wrong address beside its field, and changes a card, which Changes undoes", async function () {
    this.timeout(240_000);
    const cluster = await open("places-cards");
    await press(cluster, "cp-1");
    await $("main .cards").$("button=Show network cards").click();
    const cards = $("main .cards");
    await expect(cards).toHaveText(expect.stringContaining("192.0.2.10/24"), { wait: 30_000 });
    await expect($("main .cards").$("li.card*=eth0")).toHaveText(expect.stringContaining("192.0.2.10/24 · IPv4 gateway 192.0.2.1 · no IPv6 gateway · DHCPv4 off"));
    await expect($("main .cards").$("li.card*=eth1")).toHaveText(expect.stringContaining("no fixed address · no IPv4 gateway · no IPv6 gateway · DHCPv4 on"));
    await expect($("main .cards").$("li.card*=management-uplink-rack-seven")).toHaveText(expect.stringContaining("192.0.2.40/24, 192.0.2.41/24, 2001:db8::40/64 · no IPv4 gateway · no IPv6 gateway · DHCPv4 off"));
    await expect($("main .cards").$("li.card*=eth5")).toHaveText(expect.stringContaining("192.0.2.66/26 · DHCPv4 off"));
    await expect(cards).toHaveText(expect.stringContaining("Set by: one machine, fragment links"));
    await expect(cards).toHaveText(expect.stringContaining("A fragment gives this card more than plain addresses and a plain gateway, so the card cannot be changed here yet. Change it in that fragment."));
    let seen = await measure();
    expect(seen.contrast).toBeGreaterThanOrEqual(4.5);
    expect(seen.small).toBe(0);

    // The form starts with what the card has.
    const eth0 = () => $("main .cards").$("li.card*=eth0");
    await eth0().$("button=Change").click();
    await expect(eth0().$("textarea")).toBeFocused();
    await expect(eth0().$("textarea")).toHaveValue("192.0.2.10/24");
    await expect(eth0().$("label*=Gateway IPv4").$("input")).toHaveValue("192.0.2.1");

    await eth0().$("textarea").setValue("192.0.2.300/24");
    await eth0().$("button=Change").click();
    await expect(eth0()).toHaveText(expect.stringContaining("Line 1: Type an address with its prefix length"), { wait: 30_000 });
    seen = await measure();
    expect(seen.contrast).toBeGreaterThanOrEqual(4.5);
    expect(seen.small).toBe(0);
    await eth0().$("button=Cancel").click();

    const eth1 = () => $("main .cards").$("li.card*=eth1");
    await eth1().$("button=Change").click();
    const addresses = () => eth1().$("textarea");
    await expect(addresses()).toBeFocused();
    await addresses().setValue("192.0.2.20/24");
    await eth1().$("label*=Gateway IPv4").$("input").setValue("192.0.2.254");
    await eth1().$("label*=Off").$("input").click();
    await eth1().$("button=Change").click();
    await expect(eth1()).toHaveText(expect.stringContaining("Waits:"), { wait: 30_000 });
    await expect($("main .waits-here")).toHaveText(expect.stringContaining("Network card eth1"));

    await $("main").$("a*=Changes (1 waits)").click();
    await expect($("main tbody")).toHaveText(expect.stringContaining("eth1"), { wait: 30_000 });
    // eth1 was given a second default gateway, and the comparison says that one.
    await expect($("main .comparisons")).toHaveText(expect.stringContaining("Two cards have a default gateway of the same priority (IPv4): eth0 and eth1."), { wait: 60_000 });
    await $("main tbody").$("button=Undo").click();
    await expect($("main")).toHaveText(expect.stringContaining("No change waits in this cluster."), { wait: 30_000 });
  });

  it("refuses a write over values that are gone, says what the card has now, and keeps what was typed", async function () {
    this.timeout(240_000);
    const cluster = await open("places-cards");
    const { machine } = (await (await fetch(`${CONTROL}/seeded`)).json()) as Seed;
    await press(cluster, "cp-1");
    // The page is handed an outdated card list, eth1 without DHCPv4. The disposable deployment has no node that a
    // publication could ask, so the server stays as it is and the page is the one that is behind.
    const route = `/clusters/${cluster}/configuration`;
    const real = (await api(deployed, "h-author", "GET", `${route}?machine=${machine}&cards=true`)).body!;
    const cards = (real["cards"] as Record<string, unknown>[]).map((c) => (c["name"] === "eth1" ? { ...c, dhcp: false } : c));
    await faults({ upstream: deployed, bodies: { [route]: { ...real, cards } } });
    await $("main .cards").$("button=Show network cards").click();
    const eth1 = () => $("main .cards").$("li.card*=eth1");
    await eth1().$("button=Change").waitForExist({ timeout: 30_000 });
    await eth1().$("button=Change").click();
    await eth1().$("textarea").setValue("192.0.2.20/24");
    await faults({ upstream: deployed });
    await eth1().$("button=Change").click();
    await expect(eth1()).toHaveText(expect.stringContaining("Not changed. eth1 has changed since you opened the form. It now has: no fixed address · no IPv4 gateway · no IPv6 gateway · DHCPv4 on."), { wait: 30_000 });
    await expect(eth1().$("textarea")).toHaveValue("192.0.2.20/24");
    // The refusal is said before the cards are read again, and until then nothing can be pressed.
    await eth1().$("button=Change").waitForEnabled({ timeout: 30_000 });
    await eth1().$("button=Change").click();
    await expect(eth1()).toHaveText(expect.stringContaining("Waits:"), { wait: 30_000 });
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
              .filter((e) => ["Configuration", "Changes", "Versions", "Standing approval rules"].includes(e.textContent ?? ""))
              .map((e) => `${e.textContent} at ${e.getBoundingClientRect().x},${e.getBoundingClientRect().y}`);
          });
        const before = await places();
        expect(before.length).toBe(4);
        await browser.execute(() => (window as unknown as { release: () => void }).release());
        await expect($("main .page-head").$("a=Share settings between machines")).toExist({ wait: 30_000 });
        expect(await places()).toEqual(before);
        const ends = await browser.execute(() =>
          [...document.querySelectorAll("main .page-head .actions a")]
            .filter((e) => !["Configuration", "Changes", "Versions"].includes(e.textContent ?? ""))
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
    expect(await writes()).toEqual([]); // once: the page was read and shown above, and nothing on it was pressed.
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
    expect(await writes()).toEqual([]); // once: the page was read and shown above, and nothing on it was pressed.
  });
});
