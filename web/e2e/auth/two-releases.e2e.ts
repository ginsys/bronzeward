// Evidence 2 of persistence-api.md §11 for the web console (ginsys/bronzeward#1598): the console of
// one release against the server of another, on a database the next release migrated. The script
// scripts/ci/previous-release-web.sh runs it twice, the previous release's tree on the next
// server, and this tree on the previous server; it is not part of the default run (auth.conf.ts).
// It signs in on both deployments, lists machines and saves a fragment; the other pages are not run.
import { randomBytes } from "node:crypto";
import { $, browser, expect } from "@wdio/globals";
import { CONTROL, FIXTURE_API } from "../auth.conf.ts";
import { expectedVersions, versionsLine } from "../two-releases.ts";
import { disposable, draftOfPage, faults, fixtureSignIn, hex, mint, putDocument } from "./helpers.ts";

let at = "";

// A write through the API as `human`, straight to the deployment at `base`: the created record's id.
async function create(base: string, path: string, body: object, human = "h-importer"): Promise<string> {
  const res = await fetch(`${base}/api/v1${path}`, {
    method: "POST",
    headers: { Authorization: `Bearer ${mint(human)}`, "Content-Type": "application/json", "Idempotency-Key": randomBytes(16).toString("base64url") },
    body: JSON.stringify(body),
  });
  expect(res.status).toBe(201);
  return ((await res.json()) as { id: string }).id;
}

// A cluster with one machine, recorded on the deployment at `base`.
async function recorded(base: string): Promise<{ cluster: string; name: string; machine: string }> {
  const name = `two-releases-${hex()}`;
  const cluster = await create(base, "/clusters", { name, endpoint: `https://${name}.example.test:6443`, contract: "v1.14", talosClusterId: `${randomBytes(32).toString("base64url")}=` });
  const machine = await create(base, "/machines", { cluster, talosNodeId: `synthetic-node-${hex()}`, platform: "metal", talosEndpoint: "192.0.2.7:50000" });
  return { cluster, name, machine };
}

// Signs in, opens the machine list and checks the footer names the two builds under test.
async function signedInOn(human: string, upstream: string | undefined, machine: string) {
  const { client, server } = expectedVersions(process.env);
  const said = await fixtureSignIn(human, {}, upstream === undefined ? {} : { upstream }, "/machines");
  expect(said.startsWith(`Server ${server}, API revision `)).toBe(true);
  await expect($("footer")).toHaveText(expect.stringContaining(`Client ${client}.`));
  await expect($(`main tbody a[href$="/${machine}"]`)).toBeDisplayed();
}

describe("two releases", () => {
  before(async () => {
    at = await disposable("start=normal");
  });

  it("the sign-in and the machine list, on the deployment of the plain server build", async () => {
    const { machine } = await recorded(FIXTURE_API);
    await signedInOn("h-viewer", undefined, machine);
    const { client, server } = expectedVersions(process.env);
    console.log(versionsLine(client, server));
  });

  it("the sign-in and the machine list, on the deployment of the interrupt build", async () => {
    const { machine } = await recorded(at);
    await signedInOn("h-viewer", at, machine);
  });

  it("a draft is created and one fragment saved", async () => {
    const { name: cluster, machine } = await recorded(at);
    await signedInOn("h-author", at, machine);
    await $('nav[aria-label="Main"]').$("a=Drafts and releases").click();
    await $("main").$("button=Create draft").click();
    await expect($("main h2")).toHaveText("Create draft");
    await $('select[name="cluster"]').selectByVisibleText(cluster);
    const title = `synthetic ${hex()}`;
    await $('input[name="title"]').setValue(title);
    await $("main form").$("button=Create draft").click();
    await expect($('[data-testid="write-result"]')).toHaveText(expect.stringContaining(`Draft ${title} created (`), { wait: 20_000 });
    await $('[data-testid="write-result"]').$(`a=${title}`).click();
    await expect($("main h2")).toHaveText(`Draft: ${title}`);
    await $("main").$("button=Add fragment").click();
    const name = `saved-${hex()}`;
    const pane = () => $('main section[aria-label^="Fragment"]');
    await pane().$("label*=name").$("input").setValue(name);
    await putDocument(name);
    const draft = await draftOfPage();
    await faults({ upstream: at, steps: { path: `/drafts/${draft}/fragments/${name}`, take: [] } });
    await pane().$("button=Save").click();
    await expect(pane().$('[data-testid="write-result"]')).toHaveText(expect.stringContaining(`Fragment ${name} saved in draft`), { wait: 30_000 });
    expect((await (await fetch(`${CONTROL}/writes`)).json() as string[]).some((w) => w.startsWith(`PUT /api/v1/drafts/${draft}/fragments/${name} `))).toBe(true);
  });
});
