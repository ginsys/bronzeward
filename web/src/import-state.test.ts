// @vitest-environment happy-dom
// The next step of an import, in the imports list and on the import page (docs/design/console-pages.md §5.16, ginsys/bronzeward#1352):
// review, continue, take over, abandon. The words are built from the same rule that decides which buttons the Claim panel draws, so no
// sentence names a verb that no button does, and none leaves out one that a button does.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { offers } from "./claim.tsx";
import { WritesProvider } from "./forms.tsx";
import { IngestionItem } from "./imports.tsx";
import { importBar, nextCell, nextOf } from "./import-state.ts";
import { type Reads, ReadsProvider } from "./list.tsx";
import { Imports } from "./resources.tsx";
import { ShellContext } from "./shell.tsx";
import { StatusPage } from "./states.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const NOW = Date.parse("2026-12-10T14:00:00Z");
const PAST = "2026-12-10T13:00:00Z";
const FUTURE = "2026-12-10T15:00:00Z";
const LATER = "2026-12-10T16:00:00Z";
const AGAIN = "/ingestions/new?machine=mch_oak&draft=drf_a";
const STATES = ["held", "paused", "resumed", "released", "abandoned", "something-new"];

// Every state, both stagings, a lease and a review time each in the past and in the future.
const cases = STATES.flatMap((state) => (["encrypted", "transient"] as const).flatMap((mode) => [PAST, FUTURE].flatMap((leaseUntil) => [PAST, FUTURE].map((expiresAt) => ({ state, mode, leaseUntil, expiresAt })))));

describe("the sentence names what the buttons offer", () => {
  test.each(cases)("$state, $mode staging, lease $leaseUntil, expires $expiresAt", (b) => {
    const text = nextOf(b, NOW).text;
    const o = offers(b, NOW);
    expect(/\bcontinue\b/i.test(text), "continue").toBe(o.verbs.includes("continue"));
    expect(/\btake it over\b/i.test(text), "take over").toBe(o.verbs.includes("takeover"));
    expect(/\babandon/i.test(text), "abandon").toBe(o.verbs.includes("abandon"));
    expect(/^Review it\b/.test(text), "review").toBe(o.review);
  });
  test.each(cases)("the list's cell and the page's bar say the same: $state, $mode, $leaseUntil, $expiresAt", (b) => {
    const n = nextOf(b, NOW);
    const bar = importBar(b, NOW, AGAIN);
    expect(nextCell(b, NOW)).toBe(n.done ? "Nothing to do" : n.text);
    expect(bar.text).toBe(n.text);
    expect(bar.label).toBe(n.done ? "Nothing to do" : "Next step");
    // The only button the bar carries is Import again, for an import that ended; the claim's own actions stay in the Claim panel.
    expect(bar.action).toEqual(n.again ? { to: AGAIN, label: "Import again", needs: [], filled: false } : undefined);
    expect(n.again).toBe(!["held", "paused", "resumed", "released"].includes(b.state));
  });
  test("a released import has nothing to do; an ended or unknown one is imported again", () => {
    expect(nextOf({ state: "released", mode: "encrypted", leaseUntil: PAST, expiresAt: PAST }, NOW)).toEqual({ done: true, again: false, text: "It is released into its draft." });
    expect(nextOf({ state: "abandoned", mode: "encrypted", leaseUntil: PAST, expiresAt: PAST }, NOW).text).toBe("It ended. Import it again.");
    expect(nextOf({ state: "something-new", mode: "encrypted", leaseUntil: PAST, expiresAt: PAST }, NOW).text).toBe("It ended. Import it again.");
  });
  test("each situation has its own sentence", () => {
    const text = (state: string, mode: string, leaseUntil: string, expiresAt: string) => nextOf({ state, mode, leaseUntil, expiresAt }, NOW).text;
    expect(text("paused", "encrypted", PAST, FUTURE)).toBe("Review it, then continue or abandon it.");
    expect(text("paused", "encrypted", PAST, PAST)).toBe("Its review time has passed. Continue it, or abandon it.");
    expect(text("held", "encrypted", FUTURE, LATER)).toBe("Its run holds the claim. It can be abandoned now, and taken over once its lease lapses.");
    // The lease ends with the claim: no takeover window is left to promise.
    expect(text("held", "encrypted", FUTURE, FUTURE)).toBe("Its run holds the claim. It can be abandoned now.");
    expect(text("resumed", "encrypted", PAST, FUTURE)).toBe("Take it over, or abandon it.");
    expect(text("held", "transient", FUTURE, FUTURE)).toBe("Its run holds the claim. It can be abandoned now; transient staging cannot be taken over.");
    expect(text("held", "transient", PAST, FUTURE)).toBe("Abandon it and import again.");
  });
});

let root: Root;
let box: HTMLElement;
const MCH = "mch_oak";
const ING = "ing_k2pq3rstuvwxyz234567abcdef";
const DRF = "drf_k2pq3rstuvwxyz234567abcdef";
const OP = "op_k2pq3rstuvwxyz234567abcdef";
const ingestion = (id: string, state: string, over: Record<string, unknown> = {}) => ({
  id, kind: "import", mode: "encrypted", state, machine: MCH, draft: DRF, operation: OP, review: null, ownerGeneration: 1,
  leaseUntil: new Date(Date.now() + 600_000).toISOString(), expiresAt: new Date(Date.now() + 900_000).toISOString(), createdAt: "2026-12-10T14:02:00Z", ...over,
});
const served: Record<string, unknown> = {};
const reads = (): Reads => ({
  client: {
    read: async (path: string) => {
      const bare = path.split("?")[0]!;
      if (bare in served) return { kind: "ok", data: served[bare] };
      if (/\/(events|observations|timeline)$/.test(bare)) return { kind: "ok", data: { items: [], next: undefined } };
      return { kind: "refused", status: 404, problem: null };
    },
  },
  settle: (res: unknown, set: (r: unknown) => void, live: () => boolean) => {
    if (live()) set(res);
    return false;
  },
  undropped: () => () => true,
  view: "v", again: 0, regained: 0, go: () => {}, failure: () => "FAILED",
}) as unknown as Reads;
const shown = async (page: ReturnType<typeof h>) => {
  await act(async () => void root.render(h(WritesProvider, { value: new Writes(() => "p0") }, h(ShellContext, { value: { roles: ["viewer", "warden"], offline: false, principal: "p0" } }, h(ReadsProvider, { value: reads() }, h(StatusPage, { children: page }))))));
  await act(async () => void (await new Promise((r) => setTimeout(r, 60))));
};

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
});
afterEach(() => {
  act(() => root.unmount());
  box.remove();
});

describe("where a person meets it", () => {
  test("the imports list ends in a Next step column, one sentence per import", async () => {
    const lapsed = new Date(Date.now() - 60_000).toISOString();
    served["/machines/mch_oak"] = { id: MCH, cluster: "cl_a", name: "oak", role: "controlplane", hardware: {}, platform: "metal", talosEndpoint: "10.0.0.1:50000" };
    served["/ingestions"] = { items: [ingestion("ing_a", "paused"), ingestion("ing_b", "released"), ingestion("ing_c", "held", { leaseUntil: lapsed }), ingestion("ing_d", "abandoned")], next: undefined };
    await shown(h(Imports, { query: "", go: () => {} }));
    const heads = [...box.querySelectorAll("thead th")].map((th) => th.textContent);
    expect(heads.at(-1)).toBe("Next step");
    const rows = [...box.querySelectorAll("tbody tr")].map((tr) => [...tr.querySelectorAll("td")].at(-1)!.textContent);
    expect(rows).toEqual(["Review it, then continue or abandon it.", "Nothing to do", "Take it over, or abandon it.", "It ended. Import it again."]);
  });
  test("the import page shows the sentence once, as a next-step bar under the note and above the details", async () => {
    served[`/ingestions/${ING}`] = ingestion(ING, "paused");
    await shown(h(IngestionItem, { id: ING }));
    const bar = box.querySelector('[data-testid="import-next-step"]')!;
    expect(bar.querySelector("h3")!.textContent).toBe("Next step");
    expect(bar.querySelector("p")!.textContent).toBe("Review it, then continue or abandon it.");
    expect(bar.querySelector("a, button")).toBeNull();
    // No second sentence says the same: the state's old line is gone, and the claim's own words stay in the Claim panel.
    expect(box.querySelector('[data-testid="allowed"]')).toBeNull();
    // The sentence is on the page once as the bar's text; its other copy is the live region's, which is hidden.
    const said = (root: Element) => (root.textContent!.match(/Review it, then continue or abandon it\./g) ?? []).length;
    expect(said(bar)).toBe(1);
    expect(said(box) - said(box.querySelector('[data-testid="page-status"]')!)).toBe(1);
    // The sentence is announced, as the state alert it replaces was (4.1.3).
    expect(box.querySelector('[data-testid="page-status"]')!.textContent).toContain("Review it, then continue or abandon it.");
    expect(box.querySelector("details.about")!.compareDocumentPosition(bar) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(bar.compareDocumentPosition(box.querySelector("section.panel, .panel")!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });
  test("a paused import past its review time: the bar and the Claim panel agree that there is nothing to review", async () => {
    served[`/ingestions/${ING}`] = ingestion(ING, "paused", { expiresAt: new Date(Date.now() - 1000).toISOString() });
    await shown(h(IngestionItem, { id: ING }));
    expect(box.querySelector('[data-testid="import-next-step"] p')!.textContent).toBe("Its review time has passed. Continue it, or abandon it.");
    expect([...box.querySelectorAll("button")].map((x) => x.textContent)).not.toContain("Review import");
  });
  test("an ended import offers Import again in the bar, to its machine and draft, and says its state once", async () => {
    served[`/ingestions/${ING}`] = ingestion(ING, "abandoned");
    await shown(h(IngestionItem, { id: ING }));
    const bar = box.querySelector('[data-testid="import-next-step"]')!;
    expect(bar.querySelector("p")!.textContent).toBe("It ended. Import it again.");
    expect(bar.querySelector("a")!.textContent).toBe("Import again");
    expect(bar.querySelector("a")!.getAttribute("href")).toBe(`/ingestions/new?machine=${MCH}&draft=${DRF}`);
    expect([...box.querySelectorAll("a")].filter((a) => a.textContent === "Import again")).toHaveLength(1);
  });
  test("a released import says there is nothing to do", async () => {
    served[`/ingestions/${ING}`] = ingestion(ING, "released");
    await shown(h(IngestionItem, { id: ING }));
    const bar = box.querySelector('[data-testid="import-next-step"]')!;
    expect(bar.querySelector("h3")!.textContent).toBe("Nothing to do");
    expect(bar.getAttribute("data-done")).toBe("true");
    expect(box.querySelector('[data-testid="allowed"]')).toBeNull();
  });
});
