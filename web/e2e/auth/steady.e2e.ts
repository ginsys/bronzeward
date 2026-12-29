// What a person can press on a cluster's page stands where it will stay, from the moment it is shown (ginsys/bronzeward#1773).
import { $, browser, expect } from "@wdio/globals";
import { CONTROL, FIXTURE_PAGE } from "../auth.conf.ts";
import { api, disposable, faults, holding, itNarrow, release } from "./helpers.ts";

const LONG = "production-workloads-frankfurt-datacentre-one-cluster";
const WIDTHS = [1280, 780];
const ADD = "Add machine";
const DRAFT = "Create draft";
const DOWNLOAD = "Download talosconfig";

// Everything a person can press or type in that is shown, with its place in the document; a repeated name is numbered.
const places = () => browser.execute(() => {
  const at: Record<string, string> = {};
  const seen: Record<string, number> = {};
  for (const e of document.querySelectorAll<HTMLElement>("main :is(a, button, summary, input)")) {
    if (e.getClientRects().length === 0) continue;
    const r = e.getBoundingClientRect();
    const name = e.textContent || e.getAttribute("name") || e.tagName;
    const n = (seen[name] = (seen[name] ?? 0) + 1);
    at[n === 1 ? name : `${name} #${n}`] = `${Math.round(r.x)},${Math.round(r.y + scrollY)}`;
  }
  return at;
});
const text = () => $("main").getText();

describe("the cluster page's buttons stay where they are", () => {
  let at: string;
  let cluster: { id: string; name: string };
  let positions: string[];
  before(async function () {
    this.timeout(120_000);
    at = await disposable("seed=proposals&start=normal");
    cluster = ((await api(at, "h-all", "GET", "/clusters")).body as { items: { id: string; name: string }[] }).items[0]!;
    const machines = (await api(at, "h-all", "GET", `/machines?cluster=${cluster.id}`)).body as { items: { id: string }[] };
    positions = machines.items.map((m) => `/machines/${m.id}/position`);
  });

  for (const what of ["positions", "machines", "drafts", "releases", "Talos access"]) {
    for (const long of [false, true]) {
      itNarrow(`while the ${what} is read, ${long ? "a long" : "a short"} name`, async function () {
        this.timeout(120_000);
        // The Talos access line is the warden's (h-all is one), inside the panels; the rest is read before them.
        const talos = what === "Talos access";
        const held = what === "positions" ? positions : talos ? [`/clusters/${cluster.id}/talos-access`] : [`/${what}`];
        const bodies = long ? { [`/clusters/${cluster.id}`]: { ...cluster, name: LONG } } : {};
        const before = await browser.getWindowSize();
        const moved: string[] = [];
        try {
          for (const width of WIDTHS) {
            await browser.setViewport({ width, height: 900 });
            expect((await fetch(`${CONTROL}/next?human=h-all`)).ok).toBe(true);
            await faults({ upstream: at, held, bodies });
            await browser.url("about:blank");
            await browser.url(`${FIXTURE_PAGE}/clusters/${cluster.id}`);
            await browser.waitUntil(async () => (await holding()).some((p) => held.includes(p)), { timeout: 30_000, timeoutMsg: `the ${what} read was not held` });
            // Everything that was not held has answered once the loading line stays and the header is drawn.
            await $(talos ? '[data-testid="cluster-state"]' : "main .page-head .actions").waitForExist({ timeout: 30_000 });
            await browser.pause(1_000);
            const early = await places();
            expect(await text()).toContain(talos ? "Checking whether" : "Loading");
            await faults({ upstream: at, bodies });
            await release();
            await browser.waitUntil(async () => {
              const now = await places();
              return ADD in now && DRAFT in now && DOWNLOAD in now;
            }, { timeout: 30_000, timeoutMsg: `${ADD}, ${DRAFT} and ${DOWNLOAD} were not shown after the ${what} was read` });
            await $('[data-testid="cluster-state"]').waitForExist({ timeout: 30_000 });
            // The Talos access line has answered too: it is what stands above the download buttons.
            await browser.waitUntil(async () => /Talos access key (held|not supplied|was deleted)|Cannot tell whether/.test(await text()), { timeout: 30_000, timeoutMsg: "the Talos access line did not answer" });
            const late = await places();
            moved.push(...Object.entries(early).filter(([name, was]) => late[name] !== was).map(([name, was]) => `${width}: ${name} from ${was} to ${late[name]}`));
            // Something was there to compare.
            expect(Object.keys(early)).toContain("Configuration");
          }
          // once: each place was read after the reads answered and the page showed what it had held back.
          expect(moved).toEqual([]);
        } finally {
          await browser.setWindowSize(before.width, before.height);
          await faults({ upstream: at });
          await release();
        }
      });
    }
  }
});
