// Stored grants in the console (ginsys/bronzeward#1346, console pages §5.26): an admin grants a viewer author on one
// cluster, the viewer then starts a draft there and is not offered the control on another (ginsys/bronzeward#1404), and the
// admin revokes the grant.

import { randomBytes } from "node:crypto";
import { $, browser, expect } from "@wdio/globals";
import { FIXTURE_ISSUER, FIXTURE_PAGE } from "../auth.conf.ts";
import { absent, api, disposable, eventually, fixtureSignIn, hex, seen, writes } from "./helpers.ts";

const SERVER = /^Server .+, API revision \d+$/;
const NAV = 'nav[aria-label="Main"]';
const SCREENSHOTS = process.env["BW_SCREENSHOTS"];

// The design's screenshots are taken from this case on request, at the width the design states.
async function screenshot(name: string): Promise<void> {
  if (SCREENSHOTS === undefined) return;
  await browser.setWindowSize(1280, 1150);
  await browser.saveScreenshot(`${SCREENSHOTS}/${name}-1280.png`);
}

// A red box on the control the picture is about, then the picture; with no picture asked for, nothing.
async function marked(control: ReturnType<typeof $>, name: string): Promise<void> {
  if (SCREENSHOTS === undefined) return;
  await browser.execute((el: HTMLElement) => void (el.style.outline = "3px solid red"), await control);
  await screenshot(name);
}

describe("stored grants (#1346)", () => {
  let at = "";
  const clusters: { id: string; name: string }[] = [];
  let grant = "";

  const signIn = async (human: string) => expect(await fixtureSignIn(human, {}, { upstream: at })).toMatch(SERVER);
  // The console's own form for a draft of `cluster`, the cluster chosen.
  const draftForm = async (cluster: string) => {
    await $(NAV).$("a=Drafts and releases").click();
    await $("main").$("button=Create draft").click();
    await $('main select[name="cluster"]').selectByVisibleText(cluster);
  };
  // A draft of `cluster`, asked for through that form.
  const startDraft = async (cluster: string, title: string) => {
    await draftForm(cluster);
    await $('main input[name="title"]').setValue(title);
    await $("main form").$("button=Create draft").click();
  };
  // A cluster's own page, by the navigation.
  const clusterPage = async (cluster: { id: string; name: string }) => {
    await $(NAV).$("a=Clusters").click();
    await $(`main a[href="/clusters/${cluster.id}"]`).click();
    await expect($("main h2")).toHaveText(expect.stringContaining(cluster.name), { wait: 20_000 });
  };

  before(async () => {
    at = await disposable("start=normal");
    for (const short of ["lab-a", "lab-b"]) {
      const name = `${short}-${hex()}`;
      const made = await api(at, "h-importer", "POST", "/clusters", { name, endpoint: `https://${name}.example.test:6443`, contract: "v1.14", talosClusterId: `${randomBytes(32).toString("base64url")}=` });
      expect(made.status).toBe(201);
      clusters.push({ id: made.body!["id"] as string, name });
    }
  });

  it("an admin grants author on one cluster from the Grants page, and reads it in the list", async function () {
    this.timeout(180_000);
    await signIn("h-admin");
    await $(NAV).$("a=Grants").click();
    await expect($("main")).toHaveText(expect.stringContaining("No grant is stored."), { wait: 20_000 });
    await $("main .page-head").$("a=Grant a role").click();
    await expect($('main input[name="issuer"]')).toHaveValue(FIXTURE_ISSUER, { wait: 20_000 });
    await $('main input[name="subject"]').setValue("h-viewer");
    await $('main select[name="role"]').selectByAttribute("value", "author");
    await $('main input[name="scope"][value="clusters"]').click();
    await $(`main input[name="cluster"][value="${clusters[0]!.id}"]`).click();
    await $('main input[name="reason"]').setValue("synthetic on call");
    await expect($('[data-testid="grant-sentence"]')).toHaveText(expect.stringContaining(`on cluster ${clusters[0]!.name} (https://${clusters[0]!.name}.example.test:6443).`), { wait: 20_000 });
    await screenshot("grant-new");
    await $("main").$("button=Grant role").click();
    await expect($('[data-testid="write-result"]')).toHaveText(expect.stringMatching(/^Granted: .+ holds author on cluster lab-a-[0-9a-f]+\. Read the grant\.$/), { wait: 30_000 });
    const listed = await api(at, "h-viewer", "GET", "/grants");
    const items = listed.body!["items"] as { id: string; role: string; clusters: string[]; state: string }[];
    expect(items.map((g) => [g.role, g.clusters, g.state])).toEqual([["author", [clusters[0]!.id], "active"]]);
    grant = items[0]!.id;

    await $(NAV).$("a=Grants").click();
    await expect($("main table tbody tr th")).toHaveText("Active", { wait: 20_000 });
    await expect($("main table tbody tr")).toHaveText(expect.stringContaining(`cluster ${clusters[0]!.name}`), { wait: 20_000 });
    await screenshot("grants-list");
    await $(`main a[href="/grants/${grant}"]`).click();
    await expect($("main h2")).toHaveText(expect.stringContaining("Grant of author to "), { wait: 20_000 });
    await expect($("main dl")).toHaveText(expect.stringContaining("synthetic on call"), { wait: 20_000 });
    await screenshot("grant");
    // once: read after the grant's answer and the reads that name it.
    expect((await writes()).filter((w) => w.startsWith("POST "))).toEqual(["POST /grants"]);
  });

  it("the viewer starts a draft on the granted cluster, is offered no control on the other, and sees no Grants", async function () {
    this.timeout(180_000);
    await signIn("h-viewer");
    await absent(() => $(NAV).$("a=Grants").isExisting(), "the Grants entry");
    await browser.url(`${FIXTURE_PAGE}/grants`);
    // Read in one step in the page: the reload signs in again, and Firefox keeps an element of the document before
    // that redirect, which then is gone. The alert is required visible, as textContent would also read hidden text.
    await eventually(
      () => browser.execute(() => [...document.querySelectorAll('main [role="alert"]')].some((a) => (a.textContent ?? "").includes("Grants need the admin role.") && (a as HTMLElement).checkVisibility())),
      "the visible refusal on /grants", 20_000);
    // once: the requests the injector received since this sign-in, read after the refusal shows; none is a read of grants.
    expect((await seen()).filter((p) => p.startsWith("/grants"))).toEqual([]);

    await signIn("h-viewer");
    // The granted cluster's page offers Create draft, the other's offers it off, with the role that may.
    await clusterPage(clusters[0]!);
    await expect($("main").$("button=Create draft")).toBeEnabled({ wait: 20_000 });
    await clusterPage(clusters[1]!);
    await expect($("main").$("button=Create draft")).toBeDisabled({ wait: 20_000 });
    await expect($("main")).toHaveText(expect.stringContaining("Needs author"), { wait: 20_000 });
    await marked($("main").$("button=Create draft"), "cluster-other-disabled");

    await startDraft(clusters[0]!.name, "synthetic granted");
    await expect($('[data-testid="write-result"]')).toHaveText(expect.stringContaining("synthetic granted"), { wait: 30_000 });
    // The form's submit follows the cluster chosen: on the other cluster it is off, and nothing is sent.
    await draftForm(clusters[1]!.name);
    await expect($("main form").$("button=Create draft")).toBeDisabled({ wait: 20_000 });
    await expect($("main form")).toHaveText(expect.stringContaining("Needs author"), { wait: 20_000 });
    expect((await writes()).filter((w) => w === "POST /drafts")).toEqual(["POST /drafts"]);
    const drafts = (await api(at, "h-all", "GET", "/drafts")).body!["items"] as { cluster: string }[];
    expect(drafts.map((d) => d.cluster)).toEqual([clusters[0]!.id]);
  });

  it("the admin revokes the grant with a reason, and the viewer's control is disabled again", async function () {
    this.timeout(180_000);
    await signIn("h-admin");
    await $(NAV).$("a=Grants").click();
    await $(`main a[href="/grants/${grant}"]`).click();
    await $('main form[aria-label="Revoke grant"] input[name="reason"]').setValue("synthetic off call");
    await $("main").$("button=Revoke grant").click();
    await expect($('[data-testid="revoke-answer"]')).toHaveText(expect.stringContaining("Revocation recorded by"), { wait: 30_000 });
    await expect($("main dl")).toHaveText(expect.stringContaining("synthetic off call"), { wait: 20_000 });
    await absent(() => $('main form[aria-label="Revoke grant"]').isExisting(), "the Revoke grant form");

    await signIn("h-viewer");
    await $(NAV).$("a=Drafts and releases").click();
    await $("main").$("button=Create draft").click();
    await expect($("main").$("button=Create draft")).toBeDisabled({ wait: 20_000 });
  });
});
