// Standing approval rules in the console (ginsys/bronzeward#1318, operator experience §5.10): one rule written, listed
// and revoked against a seeded deployment whose machine reads worker and whose release composes a profile, the two
// fragments it pins and a fragment of the machine's own (internal/api/e2eseed_test.go, seedRules).

import { $, $$, browser, expect } from "@wdio/globals";
import { CONTROL, FIXTURE_PAGE } from "../auth.conf.ts";
import { absent, api, disposable, fixtureSignIn, type Seed, writes } from "./helpers.ts";

const SERVER = /^Server .+, API revision \d+$/;

describe("standing approval rules (#1318)", () => {
  let at = "";
  let seed: Pick<Seed, "cluster" | "machine">;

  before(async () => {
    at = await disposable("start=normal&seed=rules");
    const res = await fetch(`${CONTROL}/seeded`);
    expect(res.status).toBe(200);
    seed = (await res.json()) as Seed;
  });

  it("an approver writes a rule from what the release composes, reads it in the list and revokes it", async function () {
    this.timeout(180_000);
    expect(await fixtureSignIn("h-all", {}, { upstream: at })).toMatch(SERVER);
    expect(await browser.getUrl()).toContain(FIXTURE_PAGE);
    await $('nav[aria-label="Main"]').$("a=Clusters").click();
    await $(`main a[href="/clusters/${seed.cluster}"]`).click();
    await $("main").$("a=Standing approval rules").click();
    await expect($("main")).toHaveText(expect.stringContaining("No standing approval rule for this cluster. Every plan waits for a person."), { wait: 20_000 });
    // The empty list offers the control twice, in the page's header and under its note: the header's is pressed.
    await $("main .page-head").$("a=Write a rule").click();
    await expect($("main h2")).toHaveText(expect.stringContaining("Write a standing approval rule"), { wait: 20_000 });

    await $('main input[name="operation"][value="apply-config"]').click();
    await $('main input[name="machines"][value="some"]').click();
    await $(`main input[name="machine"][value="${seed.machine}"]`).click();
    // The four revisions the release composes for the machine, none ticked, and the press off.
    await expect($$('main input[name="content"]')).toBeElementsArrayOfSize(4, { wait: 30_000 });
    // once: read after the four rows are on the page, before anything ticks one.
    expect(await $$('main input[name="content"]:checked').length).toBe(0);
    await expect($("main").$("button=Write rule")).toBeDisabled();
    await $("main").$("button=Tick all listed").click();
    await expect($('[data-testid="rule-coverage"]')).toHaveText(expect.stringMatching(/: this release composes only ticked revisions\.$/));
    await $('main input[name="reason"]').setValue("synthetic rule");
    await expect($('[data-testid="rule-sentence"]')).toHaveText(expect.stringContaining("among the 4 chosen here"));
    await $("main").$("button=Write rule").click();
    await expect($('[data-testid="write-result"]')).toHaveText(expect.stringMatching(/^Rule written\. It ends .+\. Read the rule\.$/), { wait: 30_000 });
    const listedRules = await api(at, "h-viewer", "GET", `/approval-rules?cluster=${seed.cluster}`);
    expect(listedRules.status).toBe(200);
    const items = listedRules.body!["items"] as { id: string; state: string; content: string[]; machines: string[] }[];
    expect(items.map((r) => [r.state, r.content.length, r.machines])).toEqual([["active", 4, [seed.machine]]]);
    const rule = items[0]!.id;

    await $('[data-testid="write-result"]').$("a=Read the rule").click();
    await expect($("main h2")).toHaveText(expect.stringContaining("Standing approval rule · cluster"), { wait: 20_000 });
    await $('main form[aria-label="Revoke rule"] input[name="reason"]').setValue("synthetic end");
    await $("main").$("button=Revoke rule").click();
    await expect($('[data-testid="revoke-answer"]')).toHaveText(expect.stringContaining("Revocation recorded by"), { wait: 30_000 });
    // The rule is read again: once its end shows, nothing is offered to revoke.
    await expect($("main")).toHaveText(expect.stringContaining("synthetic end"), { wait: 20_000 });
    await absent(() => $('main form[aria-label="Revoke rule"]').isExisting(), "the Revoke rule form");

    await $("main").$("a=Rules of this cluster").click();
    await expect($("main table tbody tr th")).toHaveText("Revoked", { wait: 20_000 });
    // once: read after the revocation's answer and the list that shows its state.
    expect((await writes()).filter((w) => w.startsWith("POST "))).toEqual(["POST /approval-rules", `POST /approval-rules/${rule}/revocations`]);
  });
});
