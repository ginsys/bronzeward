// Approving the plans of several clusters in one act in the console (ginsys/bronzeward#1509, operator experience §5.6): a warden
// reads the proposed plans of two clusters on the Approve plans page, ticks plans of both and presses once. A plan cancelled after
// the list was read refuses the whole act and is named, and none is approved; with the list read again, the same press approves
// both plans in one act. The deployment is seeded with two clusters and three plans (internal/api/e2eseed_test.go, seedApprovals).
// Every value is synthetic.

import { $, $$, browser, expect } from "@wdio/globals";
import { api, disposable, fixtureSignIn, writes } from "./helpers.ts";

const SERVER = /^Server .+, API revision \d+$/;
const NAV = 'nav[aria-label="Main"]';
const SCREENSHOTS = process.env["BW_SCREENSHOTS"];

// The design's pictures are taken from this case on request, at the width the design states.
async function screenshot(name: string): Promise<void> {
  if (SCREENSHOTS === undefined) return;
  await browser.setWindowSize(1280, 1150);
  await browser.saveScreenshot(`${SCREENSHOTS}/${name}-1280.png`);
}

type Listed = { id: string; cluster: string; machine: string; state: string };

describe("approving the plans of several clusters in one act (#1509)", () => {
  let at = "";
  let plans: Listed[] = [];

  const proposed = async () => {
    const res = await api(at, "h-viewer", "GET", "/plans?state=proposed&limit=500");
    expect(res.status).toBe(200);
    return (res.body!["items"] as Listed[]).slice().sort((x, y) => x.id.localeCompare(y.id));
  };
  const row = (id: string) => $(`[data-testid="approval-row"][data-plan="${id}"]`);
  const posts = async () => (await writes()).filter((w) => w.startsWith("POST "));

  before(async () => {
    at = await disposable("start=normal&seed=approvals");
    plans = await proposed();
    expect(plans).toHaveLength(3);
    expect(new Set(plans.map((p) => p.cluster)).size).toBe(2);
  });

  it("lists the plans of both clusters, each unticked, with the press off until one is ticked", async function () {
    this.timeout(180_000);
    expect(await fixtureSignIn("h-all", {}, { upstream: at })).toMatch(SERVER);
    await $(NAV).$("a=Approve plans").click();
    await expect($("main h2")).toHaveText(expect.stringContaining("Approve plans"), { wait: 20_000 });
    await expect($$('[data-testid="approval-row"]')).toBeElementsArrayOfSize(3, { wait: 30_000 });
    expect(await $$('[data-testid="approval-row"] input:checked').length).toBe(0);
    await expect($('[data-testid="approvals-choose"]')).toHaveText("Tick at least one plan.");
    await screenshot("approvals-list");
  });

  it("a plan cancelled after the list was read refuses the whole act, names the plan, and approves none", async function () {
    this.timeout(180_000);
    // The first cluster holds one plan, the second two: tick the first's and one of the second's, and cancel the second's.
    const second = plans.filter((p) => plans.filter((q) => q.cluster === p.cluster).length === 2);
    const first = plans.find((p) => !second.includes(p))!;
    const cancelled = second[1]!;
    for (const p of [first, cancelled]) await row(p.id).$("input[type=checkbox]").click();
    await expect($("main").$("button=Approve 2 plans")).toBeEnabled();
    // Out of the page, after the list was read.
    const gone = await api(at, "h-all", "POST", `/plans/${cancelled.id}/cancellations`, { reason: "synthetic: cancelled after the list was read" });
    expect(gone.status).toBe(200);
    await $("main").$("button=Approve 2 plans").click();
    await expect($('[data-testid="approval-refused"]')).toHaveText(expect.stringContaining("it can no longer be approved (cancelled)."), { wait: 30_000 });
    await expect($('[data-testid="approval-refused"]')).toHaveText(expect.stringContaining("No plan was approved"));
    expect(await $$('[data-testid="approval-given"]').length).toBe(0);
    expect(await posts()).toEqual(["POST /approvals"]);
    expect((await proposed()).map((p) => p.id)).toContain(first.id);
    await screenshot("approvals-refused");
  });

  it("with the list read again, one press approves the plans of both clusters in one act", async function () {
    this.timeout(180_000);
    await browser.refresh();
    const left = await proposed();
    expect(left).toHaveLength(2);
    expect(new Set(left.map((p) => p.cluster)).size).toBe(2);
    await expect($$('[data-testid="approval-row"]')).toBeElementsArrayOfSize(2, { wait: 30_000 });
    for (const p of left) await row(p.id).$("input[type=checkbox]").click();
    await expect($('[data-testid="approvals-sentence"]')).toHaveText(expect.stringContaining("ticked, as you, in one act"));
    await screenshot("approvals-ticked");
    await $("main").$("button=Approve 2 plans").click();
    await expect($('[data-testid="approvals-answer"]')).toHaveText(expect.stringContaining("Approved 2 plans in one act"), { wait: 30_000 });
    await expect($$('[data-testid="approval-given"]')).toBeElementsArrayOfSize(2);
    await screenshot("approvals-approved");
    // once: the answer above is the committed act's, so the list read now is read after the approvals are stored
    expect(await proposed()).toHaveLength(0);
    const approved = await api(at, "h-viewer", "GET", "/plans?state=approved&limit=500");
    expect((approved.body!["items"] as Listed[]).map((p) => p.id).sort()).toEqual(left.map((p) => p.id).sort());
  });
});
