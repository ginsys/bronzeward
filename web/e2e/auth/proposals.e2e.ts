// Sharing settings between machines in the console (ginsys/bronzeward#1385, operator experience §5.11): a warden opens the page from the
// cluster's page, reads the proposals, renames one, ticks it and accepts it, and the draft holds the fragment. The deployment is seeded
// with a cluster of four machines applied from one release, whose imported configurations repeat settings (internal/api/e2eseed_test.go,
// seedProposals). The settings are synthetic; the case reads no proposal text, so no document reaches the WebDriver log.

import { $, $$, browser, expect } from "@wdio/globals";
import { CONTROL, FIXTURE_PAGE } from "../auth.conf.ts";
import { api, disposable, fixtureSignIn, hex, type Seed, writes } from "./helpers.ts";

const SERVER = /^Server .+, API revision \d+$/;

describe("sharing settings between machines (#1385)", () => {
  let at = "";
  let seed: Pick<Seed, "cluster" | "release">;

  before(async () => {
    at = await disposable("start=normal&seed=proposals");
    const res = await fetch(`${CONTROL}/seeded`);
    expect(res.status).toBe(200);
    seed = (await res.json()) as Seed;
  });

  it("a warden reads the proposals, renames one, ticks it, accepts it, and the draft holds the fragment", async function () {
    this.timeout(240_000);
    expect(await fixtureSignIn("h-all", {}, { upstream: at })).toMatch(SERVER);
    expect(await browser.getUrl()).toContain(FIXTURE_PAGE);
    await $('nav[aria-label="Main"]').$("a=Clusters").click();
    await $(`main a[href="/clusters/${seed.cluster}"]`).click();
    // The seeded release carries a fragment, so the cluster's next step is not the one after adopting (that step is the component
    // tests' case, ginsys/bronzeward#1541) and the header link opens the page.
    await $("main .page-head").$("a=Share settings between machines").click();
    await expect($("main h2")).toHaveText("Settings your machines share", { wait: 20_000 });
    await expect($('[data-testid="proposals-stays"] h3')).toHaveText("What stays on each machine", { wait: 60_000 });

    // What the page says first, and that nothing is ticked: Accept is off.
    await expect($('[data-testid="proposals-intro"]')).toHaveText(expect.stringMatching(/^Bronzeward compared the imported configuration of 4 machines of .+ and found settings that repeat\./), { wait: 60_000 });
    await expect($$('[data-testid="proposal"]')).toBeElementsArrayOfSize({ gte: 2 });
    expect(await $$('main input[name="proposal"]:checked').length).toBe(0);
    await expect($("main").$("button=Accept")).toBeDisabled();
    await expect($('[data-testid="accept-off"]')).toHaveText("To accept: tick at least one proposal.");

    // Rename the first proposal's fragment and tick it: the sentence names it, and Accept is on.
    const first = $$('main input[name="proposal"]')[0]!;
    const proposal = await first.getValue();
    const name = `shared-${hex()}`;
    await $(`main input[name="name-${proposal}"]`).setValue(name);
    await first.click();
    await expect($('[data-testid="accept-sentence"]')).toHaveText(expect.stringContaining(name));
    await expect($("main").$("button=Accept")).toBeEnabled();
    await $("main").$("button=Accept").click();
    await expect($('[data-testid="proposals-accepted"]')).toHaveText(expect.stringContaining("Accepted. Publish the draft to continue."), { wait: 60_000 });

    // A new draft was made and the acceptance went into it, each once.
    expect((await writes()).filter((w) => w.startsWith("POST "))).toEqual(["POST /drafts", expect.stringMatching(/^POST \/drafts\/drf_[a-z0-9]+\/proposal-acceptances$/)]);
    const listed = await api(at, "h-viewer", "GET", "/drafts");
    expect(listed.status).toBe(200);
    const drafts = listed.body!["items"] as { id: string; cluster: string; title: string; state: string; entries: { kind: string; name?: string }[] }[];
    const made = drafts.filter((d) => d.cluster === seed.cluster && d.title.startsWith("Share settings of "));
    expect(made).toHaveLength(1);
    expect(made[0]!.state).toBe("open");
    expect(made[0]!.entries.filter((e) => e.kind === "fragment").map((e) => e.name)).toContain(name);

    // The link opens that draft, where the next step is the one every draft shows.
    await $('[data-testid="proposals-accepted"]').$("a=Open the draft").click();
    await expect($("main")).toHaveText(expect.stringContaining(name), { wait: 30_000 });
  });

  // One press checks every machine of the seeded release against its applied configuration (ginsys/bronzeward#1541).
  it("the release page checks every machine of the release with one press and tabulates the answers", async function () {
    this.timeout(240_000);
    await browser.url(`${FIXTURE_PAGE}/releases/${seed.release}`);
    await expect($("main h2")).toHaveText(expect.stringMatching(/^Release: /), { wait: 30_000 });
    await $("main").$("button=Check every machine").click();
    await expect($('[data-testid="check-all-summary"]')).toHaveText(expect.stringMatching(/^\d+ of 4 machines are the same as the applied configuration\./), { wait: 120_000 });
    await expect($$('[data-testid="check-all"] tbody tr')).toBeElementsArrayOfSize(4);
    // once: the summary above shows only once the run is over, so no row is still on its way to an answer.
    await expect($('[data-testid="check-all"]')).not.toHaveText(expect.stringContaining("Checking"));
    // once: same moment; every machine was read, where a server that answered none would still give a summary and four rows.
    await expect($('[data-testid="check-all"]')).not.toHaveText(expect.stringContaining("Not read"));
    await expect($("main").$("button=Check again")).toBeEnabled();
  });
});
