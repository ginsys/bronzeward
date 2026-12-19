// The Clusters navigation entry and the cluster page's two sections (ginsys/bronzeward#859): the machines
// of a cluster by state, and its open drafts, filtered in the browser because GET /drafts has no filter.

import { createElement as h, type ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, test } from "vitest";
import type { components } from "./api/v1";
import { ReadsProvider, RESTARTED, type Reads } from "./list.tsx";
import { holds, OpenDraftsView } from "./cluster-page.tsx";
import { openDrafts, Restarted } from "./machines.tsx";
import { PAGES } from "./router.ts";

type Draft = components["schemas"]["DraftBody"];

const go = () => {};
const reads: Reads = { client: { read: () => new Promise(() => {}) }, settle: () => false, undropped: () => () => true, view: "", again: 0, regained: 0, go, failure: () => null };
const html = (e: ReactNode) => renderToStaticMarkup(h(ReadsProvider, { value: reads }, e));

const draft = (over: Partial<Draft>): Draft => ({ id: "drf_x", cluster: "cl_a", title: "t", state: "open", revision: 1, entries: [], ...over });

describe("the Clusters entry in the main navigation", () => {
  test("it comes first and goes to the cluster list (console pages §2.1)", () => {
    expect(PAGES.slice(0, 2)).toEqual([["/clusters", "Clusters"], ["/machines", "Machines"]]);
    expect(PAGES.map(([, title]) => title)).toEqual(["Clusters", "Machines", "Drafts and releases", "Plans", "Approve plans", "Operations", "Fragments and profiles", "Dependencies", "Audit", "Deleted clusters", "Grants", "Recovery"]);
  });
});

describe("a list read again from its start", () => {
  test("says so on either section, and says nothing otherwise", () => {
    const list = (restarted: boolean) => ({ items: [], next: undefined, restarted });
    expect(html(h(Restarted, { list: list(true) }))).toContain(RESTARTED.slice(RESTARTED.indexOf("so it was")));
    expect(html(h(Restarted, { list: list(false) }))).toBe("");
  });
});

describe("a cluster's open drafts", () => {
  test("keeps the open drafts of this cluster, and drops published and discarded ones and other clusters' drafts", () => {
    const all = [
      draft({ id: "drf_1" }), draft({ id: "drf_2", state: "published" }), draft({ id: "drf_3", state: "discarded" }),
      draft({ id: "drf_4", cluster: "cl_b" }), draft({ id: "drf_5", title: "second" }),
    ];
    expect(openDrafts(all, "cl_a").map((d) => d.id)).toEqual(["drf_1", "drf_5"]);
    expect(openDrafts(all, "cl_c")).toEqual([]);
  });

  test("the open drafts are listed with a link, a title and what each holds", () => {
    const entries = [{ kind: "import-base" }, { kind: "import-base" }, { kind: "fragment" }] as Draft["entries"];
    const out = html(h(OpenDraftsView, { drafts: [draft({ id: "drf_1", title: "rotate keys", revision: 3, entries })] }));
    expect(out).toContain('<a href="/drafts/drf_1">rotate keys</a>');
    expect(out).toContain("2 imported configurations, 1 other change");
    expect(out).not.toContain("No open draft");
    expect(holds(draft({}))).toBe("nothing yet");
    expect(holds(draft({ entries: [{ kind: "fragment" }, { kind: "assignment" }] as Draft["entries"] }))).toBe("2 changes");
  });

  test("no open draft is said plainly", () => {
    expect(html(h(OpenDraftsView, { drafts: [] }))).toContain("No open draft in this cluster.");
  });
});
