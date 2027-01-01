// The publication page (ginsys/bronzeward#342) against the disposable deployment. The deployment has
// no Talos node, so no publication can succeed on it: the server's node evidence check refuses
// every machine (internal/api/publication_observation.go). The case runs the real path that exists
// here: the draft's page links to the publication page, Publish sends the write with the kept ETag,
// the operation is followed to its end, and its end says that nothing was sent to any machine. It then
// reads the API: no release exists, no apply-config or adopt operation exists, and the machine's
// Applied release is unchanged. A second case follows a succeeded publication through the injector: the
// POST's answer and the operation's reads are synthetic bodies (the deployment cannot produce a success),
// and the page must still send nothing but the one POST. The server's own proof that a publication sends
// nothing to a machine is TestPublication, subtest "no mutation", in internal/clitest/publication_test.go.
// The cases sign in as h-publisher.
import { randomBytes } from "node:crypto";
import { $, browser, expect } from "@wdio/globals";
import { CONTROL, syntheticDocument } from "../auth.conf.ts";
import { eventually, fixtureSignIn, focusIn, focusKept, focusSettles, fromTitle, itNarrow, measure, mint, mirrored, narrow, onMain, overflows, releaseHeading, storageEmptyAfterPause, tabTo } from "./helpers.ts";

const statusRegions = () => browser.execute(() => document.querySelectorAll('[role="status"]').length);

// Synthetic identifiers of a publication the deployment cannot produce.
const OP = `op_${"w".repeat(26)}`;
const REL = `rel_${"h".repeat(26)}`;

const SERVER = /^Server .+, API revision \d+$/;
let at = "";
let cluster = "";
let machine = "";

const hex = () => randomBytes(4).toString("hex");
const writes = async (): Promise<string[][]> => ((await (await fetch(`${CONTROL}/writes`)).json()) as string[]).map((w) => w.split(" "));

// A request through the API as `human`, straight to the deployment: its answer's status, ETag and
// body, which no case prints.
async function api(human: string, method: string, path: string, body?: unknown, ifMatch?: string) {
  const auth = { Authorization: `Bearer ${mint(human)}` };
  const server = await fetch(`${at}/api/v1/server`, { headers: auth });
  const epoch = server.headers.get("Bronzeward-Epoch") ?? "";
  const r = await fetch(`${at}/api/v1${path}`, {
    method,
    headers: { ...auth, "Content-Type": "application/json", "Idempotency-Key": randomBytes(16).toString("base64url"), "Bronzeward-Expected-Epoch": epoch, ...(ifMatch !== undefined ? { "If-Match": ifMatch } : {}) },
    body: body === undefined ? null : JSON.stringify(body),
  });
  return { status: r.status, etag: r.headers.get("ETag") ?? "", body: (await r.json().catch(() => undefined)) as Record<string, unknown> | undefined };
}

// The release is named by its draft's title and the date it was published (ginsys/bronzeward#996); every
// draft here is titled "synthetic" and one word.
const releasePublished = () => expect.stringMatching(/^Publication succeeded: release synthetic \S+, published .+ was published\. Nothing has been sent to any machine\.$/);

describe("the publication page (#342)", () => {
  before(async () => {
    const res = await fetch(`${CONTROL}/disposable?start=normal`, { method: "POST" });
    expect(res.status).toBe(200);
    at = await res.text();
    const name = `synthetic-${hex()}`;
    const c = await api("h-importer", "POST", "/clusters", { name, endpoint: `https://${name}.example.test:6443`, contract: "v1.14", talosClusterId: `${randomBytes(32).toString("base64url")}=` });
    expect(c.status).toBe(201);
    cluster = c.body!["id"] as string;
    const m = await api("h-importer", "POST", "/machines", { cluster, talosNodeId: `synthetic-node-${hex()}`, platform: "metal", talosEndpoint: `192.0.2.${1 + randomBytes(1)[0]! % 254}` });
    expect(m.status).toBe(201);
    machine = m.body!["id"] as string;
  });

  it("Publish sends the draft's kept ETag, follows the operation to its end, and sends nothing to any machine [step publication.1] [step publication.2]", async function () {
    this.timeout(180_000);
    const d = await api("h-author", "POST", "/drafts", { cluster, title: `synthetic ${hex()}` });
    expect(d.status).toBe(201);
    const id = d.body!["id"] as string;
    const name = `pub-${hex()}`;
    const f = await api("h-author", "PUT", `/drafts/${id}/fragments/${name}`, { layer: "role", document: syntheticDocument(name), marks: null, declarations: null }, d.etag);
    expect(f.status).toBe(200);
    expect(await fixtureSignIn("h-publisher", {}, { upstream: at })).toMatch(SERVER);
    await $('nav[aria-label="Main"]').$("a=Drafts and releases").click();
    await $(`main a[href$="/${id}"]`).click();
    await expect($("main h2")).toHaveText(expect.stringContaining("synthetic"));
    // The publish panel is on the draft's Publish step (ginsys/bronzeward#1542): open it from the steps, then press.
    await $("main").$("a=Publish").click();
    await expect($("main").$("button=Publish")).toBeExisting({ wait: 20_000 });
    await $("main").$("button=Publish").click();
    // The server accepts the write (202, which needs the kept ETag as If-Match) and the operation fails
    // at its node evidence check: the page names the operation, then says nothing was sent.
    await expect($('[data-testid="write-result"]')).toHaveText("Publishing this draft.", { wait: 60_000 });
    await expect($('[data-testid="ended"]')).toHaveText(expect.stringMatching(/^The publication (failed|rejected)(: .+)?\. Nothing has been sent to any machine\.( The machine it names: .+\.)?$/), { wait: 120_000 });
    // The operation failed and left the draft open, so Publish is available again.
    await expect($("main").$("button=Publish")).toBeEnabled({ wait: 20_000 });
    expect((await writes()).filter(([m]) => m === "POST").map(([, r]) => r)).toEqual([`/drafts/${id}/publications`]);
    // Nothing reached any machine: no release, no apply-config or adopt operation, no Applied release.
    const releases = await api("h-viewer", "GET", "/releases");
    expect(releases.status).toBe(200);
    // once: an API body read after the publication operation ended (awaited above), the only thing that could create a release.
    expect(releases.body!["items"]).toEqual([]);
    const ops = await api("h-viewer", "GET", "/operations");
    expect(ops.status).toBe(200);
    // once: an API body read after the publication operation ended (awaited above), the only thing that could create an operation.
    expect((ops.body!["items"] as { kind: string }[]).filter((o) => o.kind === "apply-config" || o.kind === "adopt")).toEqual([]);
    const m = await api("h-viewer", "GET", `/machines/${machine}`);
    expect(m.status).toBe(200);
    expect(m.body!["applied"]).toBeNull();
  });

  // A draft with one fragment, so its revision is 2, and the synthetic bodies of its succeeded publication.
  async function staged(title: string) {
    const d = await api("h-author", "POST", "/drafts", { cluster, title });
    expect(d.status).toBe(201);
    const id = d.body!["id"] as string;
    const name = `pub-${hex()}`;
    const f = await api("h-author", "PUT", `/drafts/${id}/fragments/${name}`, { layer: "role", document: syntheticDocument(name), marks: null, declarations: null }, d.etag);
    expect(f.status).toBe(200);
    return id;
  }
  const succeeded = (id: string) => {
    const at0 = "2026-11-11T22:00:00Z";
    const accepted = { id: OP, kind: "publish", state: "queued", epoch: "ep_synthetic", lastEvent: 0, subject: { draft: id, draftRevision: 2 }, createdBy: null, createdAt: at0, result: null, error: null };
    const release = {
      id: REL, cluster, draft: id, draftRevision: 2, operation: OP, publishedBy: { principal: "h-publisher", role: "publisher" }, publishedAt: at0,
      renderer: { contract: "v1.14", machineryVersion: "synthetic", machineryChecksum: "synthetic", kubernetesVersion: "synthetic" }, sources: [], machines: [],
    };
    return {
      [`/drafts/${id}/publications`]: accepted,
      [`/operations/${OP}`]: { ...accepted, state: "succeeded", lastEvent: 1, result: { release: REL } },
      [`/operations/${OP}/events`]: { items: [] },
      [`/releases/${REL}`]: release,
    };
  };

  it("a succeeded publication, served by the injector, names its release and sends nothing but the one POST [step publication.1] [step publication.2]", async function () {
    this.timeout(180_000);
    const id = await staged(`synthetic ${hex()}`);
    const bodies = succeeded(id);
    expect(await fixtureSignIn("h-publisher", {}, { upstream: at, bodies })).toMatch(SERVER);
    await $('nav[aria-label="Main"]').$("a=Drafts and releases").click();
    await $(`main a[href$="/${id}"]`).click();
    await expect($("main h2")).toHaveText(expect.stringContaining("Draft: "), { wait: 20_000 });
    await $("main").$("a=Publish").click();
    await expect($("main").$("button=Publish")).toBeExisting({ wait: 20_000 });
    await $("main").$("button=Publish").click();
    await expect($('[data-testid="write-result"]')).toHaveText("Publishing this draft.", { wait: 60_000 });
    await expect($('[data-testid="ended"]')).toHaveText(releasePublished(), { wait: 120_000 });
    // The release link carries no identifier, so it is found in the end line, by its href.
    await expect($(`[data-testid="ended"] a[href="/releases/${REL}"]`)).toBeExisting();
    // A published draft takes no second write: Publish stays disabled.
    await expect($("main").$("button=Publish")).toBeDisabled();
    // The page sent the one POST and reads: no apply-config, adopt or other write came from the client.
    expect((await writes()).map(([m, r]) => `${m} ${r}`)).toEqual([`POST /drafts/${id}/publications`]);
  });

  it("the cluster's Versions page lists a version and opens its places, served by the injector, and writes nothing [step publication.5]", async function () {
    this.timeout(180_000);
    const version = { release: REL, number: 1, publishedBy: { principal: "h-publisher", role: "publisher" }, publishedAt: "2026-11-11T22:00:00Z", madeBy: "publication" };
    const fragment = { fragment: "synthetic-ntp", revision: `frv_${"f".repeat(26)}`, revisionNumber: 1, profile: null, machines: [machine] };
    const bodies = {
      [`/clusters/${cluster}/versions`]: { items: [version] },
      [`/clusters/${cluster}/versions/${REL}`]: {
        ...version,
        places: [{ place: "all", items: [fragment] }, { place: "controlplane", items: [] }, { place: "worker", items: [] }],
        machines: [{ machine, name: "cp-1", role: "controlplane", importBase: null, ownText: "not-read", document: null, attached: [] }],
      },
    };
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at, bodies })).toMatch(SERVER);
    await $('nav[aria-label="Main"]').$("a=Clusters").click();
    await $(`main a[href="/clusters/${cluster}"]`).click();
    await $("main").$("a=Versions").click();
    // The machine is the deployment's own, which no release covers.
    await expect($('section[aria-label="The version list"]')).toHaveText(expect.stringContaining("Runs on no machine"), { wait: 20_000 });
    await $("main").$("a=Version 1").click();
    await expect($('section[aria-label="All machines"]')).toHaveText(expect.stringContaining("synthetic-ntp, version 1"), { wait: 20_000 });
    await expect($('section[aria-label="Machines"]')).toHaveText(expect.stringContaining("You may not read it."));
    // once: the last page is shown (awaited above), and neither page has anything that writes.
    expect(await writes()).toEqual([]);
  });

  // The page's answer to Publish: the accepted line and what follows it. Publish stays disabled once the
  // write is accepted, so a keyboard user's focus must move here and not fall to the body (2.4.3).
  const ANSWER = '[data-testid="publish-answer"]';

  it("keyboard only (T3): the draft page's Publish and the release link are reached and operated, focus follows the new content", async function () {
    this.timeout(180_000);
    const id = await staged(`synthetic ${hex()}`);
    expect(await fixtureSignIn("h-publisher", {}, { upstream: at, bodies: succeeded(id) })).toMatch(SERVER);
    await fromTitle();
    await tabTo((f) => f.text === "Drafts and releases", "the Drafts and releases link");
    await browser.keys("Enter");
    await expect($("main h2")).toHaveText("Drafts and releases");
    await focusSettles(onMain, "the new page");
    await tabTo((f) => f.href?.endsWith(`/${id}`) === true, "the draft's link");
    await browser.keys("Enter");
    await expect($("main h2")).toHaveText(expect.stringContaining("synthetic"));
    await focusSettles(onMain, "the new page");
    // The draft page's steps lead to the Publish step, where the button is (ginsys/bronzeward#1542).
    await tabTo((f) => f.tag === "A" && f.text === "Publish", "the Publish step");
    await browser.keys("Enter");
    await expect($("main").$("button=Publish")).toBeExisting({ wait: 20_000 });
    await focusSettles(onMain, "the Publish step");
    await tabTo((f) => f.tag === "BUTTON" && f.text === "Publish", "Publish");
    await browser.keys("Enter");
    await expect($('[data-testid="write-result"]')).toHaveText("Publishing this draft.", { wait: 60_000 });
    // The accepted line is a status, announced without moving focus; the button that had focus is now disabled.
    await eventually(async () => (await mirrored()).some((t) => t.includes("Publishing this draft")), "the accepted line mirrored");
    // once: the busy state and the accepted line come from one operation in one render (the publish panel of web/src/publish.tsx), so the button is already disabled here.
    expect(await $("main").$("button=Publish").isEnabled()).toBe(false);
    await focusSettles(focusKept, "the page, not the body");
    await focusSettles(() => focusIn(ANSWER), "the answer");
    await expect($('[data-testid="ended"]')).toHaveText(releasePublished(), { wait: 120_000 });
    await focusSettles(() => focusIn(ANSWER), "the answer after the end");
    expect(await statusRegions()).toBe(1);
    const seen = await measure();
    expect(seen.contrast).toBeGreaterThanOrEqual(4.5);
    expect(seen.small).toBe(0);
    // On to the release, by keyboard: the next Tab leaves the answer, and the link opens the release's page.
    await tabTo((f) => f.tag === "A" && f.text.startsWith("synthetic "), "the release link");
    await browser.keys("Enter");
    await releaseHeading(REL);
    await expect($("main").$("h3=Machines (0)")).toBeExisting({ wait: 20_000 });
    await focusSettles(onMain, "the new page");
    expect((await writes()).map(([m, r]) => `${m} ${r}`)).toEqual([`POST /drafts/${id}/publications`]);
  });

  itNarrow("320 CSS pixels: the publication page with a long draft title, its accepted line, its end and the release page do not scroll the page sideways", async function () {
    this.timeout(180_000);
    const id = await staged(`synthetic w${"x".repeat(119)}`);
    expect(await fixtureSignIn("h-publisher", {}, { upstream: at, bodies: succeeded(id) })).toMatch(SERVER);
    await narrow(async () => {
      await $('nav[aria-label="Main"]').$("a=Drafts and releases").click();
      // The driver cannot press a link wider than its scroll box (its click point falls outside the box), so the link's own click handler is run.
      const link = $(`main a[href$="/${id}"]`);
      await link.waitForExist({ timeout: 20_000 });
      await link.scrollIntoView({ block: "center", inline: "start" });
      await browser.execute((e: HTMLElement) => e.click(), (await link) as unknown as HTMLElement);
      await expect($("main h2")).toHaveText(expect.stringContaining("Draft: "), { wait: 20_000 });
      expect(["the draft page", await overflows()]).toEqual(["the draft page", 0]);
      await $("main").$("a=Publish").click();
      await expect($("main").$("button=Publish")).toBeExisting({ wait: 20_000 });
      expect(["the Publish step", await overflows()]).toEqual(["the Publish step", 0]);
      await $("main").$("button=Publish").click();
      await expect($('[data-testid="write-result"]')).toHaveText("Publishing this draft.", { wait: 60_000 });
      expect(["the accepted line", await overflows()]).toEqual(["the accepted line", 0]);
      await expect($('[data-testid="ended"]')).toHaveText(releasePublished(), { wait: 120_000 });
      expect(["the end", await overflows()]).toEqual(["the end", 0]);
      await $(`[data-testid="ended"] a[href="/releases/${REL}"]`).click();
      await releaseHeading(REL);
      // The heading shows while the release loads: wait for its tables, then measure.
      await expect($("main").$("h3=Machines (0)")).toBeExisting({ wait: 20_000 });
      expect(["the release", await overflows()]).toEqual(["the release", 0]);
    });
  });
});

afterEach(storageEmptyAfterPause);
