import { readFileSync } from "node:fs";
import { createElement as h, type ReactElement, type ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, test } from "vitest";
import type { components } from "./api/v1";
import { CreateDraft, DraftItem } from "./drafts.tsx";
import { EmptyList, Id, type Listed, readPages, type Reads, ReadsProvider, RESTARTED, viewOf } from "./list.tsx";
import { MachineItem } from "./machine.tsx";
import { ClusterItem } from "./cluster-page.tsx";
import { Clusters } from "./cluster-list.tsx";
import { Machines } from "./machines.tsx";
import { PublishDraft } from "./publish.tsx";
import { RecoveryConsole } from "./recovery.tsx";
import { Change } from "./change.tsx";
import {
  Audit, Changes, DEPENDENCY_CLASSES, DependencyItem, klass, OPERATION_KINDS, OPERATION_STATES, OperationItem, Operations, PLAN_STATES,
  ImportBaseItem, ImportBaseRows, PlanItem, Plans, ReleaseItem, RevisionItem, seconds, SourceItem, Sources, view,
} from "./resources.tsx";

const go = () => {};
const reads: Reads = { client: { read: () => new Promise(() => {}) }, settle: () => false, undropped: () => () => true, view: "", again: 0, regained: 0, go, failure: () => null };
const html = (e: ReactNode) => renderToStaticMarkup(h(ReadsProvider, { value: reads }, e));
const at = (path: string, query = "") => view(path, query, go) as ReactElement<Record<string, unknown>> | undefined;

describe("paths (B3)", () => {
  test("each navigation page and each resource's item at its path", () => {
    const pages: [string, unknown][] = [
      ["/", Clusters], ["/machines", Machines], ["/clusters", Clusters], ["/changes", Changes], ["/plans", Plans],
      ["/operations", Operations], ["/sources", Sources], ["/audit", Audit], ["/recovery", RecoveryConsole],
    ];
    for (const [path, type] of pages) expect(at(path)?.type, path).toBe(type);
    // ginsys/bronzeward#1055: /drafts and /releases open the page that lists both.
    for (const path of ["/drafts", "/releases"]) expect(at(path)?.type, path).toBe(Changes);
    const items: [string, unknown, Record<string, unknown>][] = [
      ["/machines/mch_a", MachineItem, { id: "mch_a" }], ["/clusters/cl_a", ClusterItem, { id: "cl_a" }],
      ["/fragments/frg_a", SourceItem, { kind: "fragment", id: "frg_a" }], ["/profiles/prf_a", SourceItem, { kind: "profile", id: "prf_a" }],
      ["/assignments/asg_a", SourceItem, { kind: "assignment", id: "asg_a" }],
      ["/fragment-revisions/frv_a", RevisionItem, { kind: "fragment", id: "frv_a" }], ["/profile-revisions/prv_a", RevisionItem, { kind: "profile", id: "prv_a" }],
      ["/assignment-revisions/asr_a", RevisionItem, { kind: "assignment", id: "asr_a" }], ["/releases/rel_a", ReleaseItem, { id: "rel_a" }],
      ["/drafts/drf_a", DraftItem, { id: "drf_a", page: { is: "draft" } }], ["/drafts/drf_a/publish", DraftItem, { id: "drf_a", page: { is: "publish" } }], ["/plans/pln_a", PlanItem, { id: "pln_a" }], ["/operations/op_a", OperationItem, { id: "op_a" }], ["/dependencies/dep_a", DependencyItem, { id: "dep_a" }],
    ];
    for (const [path, type, props] of items) {
      expect(at(path)?.type, path).toBe(type);
      expect(at(path)?.props, path).toEqual(props);
    }
    expect(at("/drafts/new")?.type).toBe(CreateDraft);
    // ginsys/bronzeward#342: a publication has its own page, named by the draft in the query.
    expect(at("/publications/new", "draft=drf_a")?.type).toBe(PublishDraft);
    expect(at("/publications/new", "draft=drf_a")?.props).toEqual({ query: "draft=drf_a" });
    expect(at("/publications")).toBeUndefined();
    expect(at("/publications/pub_a")).toBeUndefined();
  });

  test("ginsys/bronzeward#1055: the page of drafts and releases and the page of fragments and profiles say so in their headings", () => {
    expect(html(h(Changes))).toContain("<h2>Drafts and releases</h2>");
    expect(html(h(Sources, { query: "", go }))).toContain("<h2>Fragments and profiles</h2>");
    expect(html(h(Sources, { query: "", go }))).not.toContain("Sources");
  });

  test("ginsys/bronzeward#1087: /fragments, /profiles and /assignments open the page of fragments and profiles, which lists all three", () => {
    for (const path of ["/fragments", "/profiles", "/assignments"]) {
      expect(at(path)?.type, path).toBe(Sources);
      const shown = html(at(path) as ReactElement);
      expect(shown, path).toContain("<h2>Fragments and profiles</h2>");
      for (const section of ["Fragments", "Profiles", "Assignments"]) expect(shown, `${path} ${section}`).toContain(`<h3>${section}</h3>`);
    }
    // An address that names no page stays one that does not: a bare kind with a trailing path, a revision list, a plural that is no kind.
    for (const path of ["/fragments/frg_a/extra", "/fragment-revisions", "/profile-revisions", "/assignment-revisions", "/fragment", "/sourcess"]) expect(at(path), path).toBeUndefined();
  });

  test("ginsys/bronzeward#517 H2: each draft's page is its own, so a move to another draft keeps none of its reads or editor", () => {
    expect(at("/drafts/drf_a")?.key).not.toBe(at("/drafts/drf_b")?.key);
  });
  test("ginsys/bronzeward#1542: another spelling of an editor's query is the same mount, so the editor keeps its text", () => {
    expect(at("/drafts/drf_a/fragment", "name=a&shared=0")?.key).toBe(at("/drafts/drf_a/fragment", "name=a")?.key);
    expect(at("/drafts/drf_a/fragment", "name=a&shared=1")?.key).not.toBe(at("/drafts/drf_a/fragment", "name=a")?.key);
  });

  test("ginsys/bronzeward#1542: each of a draft's pages and each entry's editor is its own mount", () => {
    const keys = ["/drafts/drf_a", "/drafts/drf_a/change", "/drafts/drf_a/publish"].map((p) => at(p)?.key);
    expect(new Set(keys).size).toBe(3);
    expect(at("/drafts/drf_a/fragment", "name=a")?.key).not.toBe(at("/drafts/drf_a/fragment", "name=b")?.key);
    expect(at("/drafts/drf_a/fragment", "name=a")?.props).toEqual({ id: "drf_a", page: { is: "entry", target: { kind: "fragment", name: "a", shared: false } } });
    // An address that is no page of a draft stays none.
    for (const path of ["/drafts/drf_a/other", "/drafts/drf_a/publish/x"]) expect(at(path), path).toBeUndefined();
  });

  test("anything else is not found, an object's own property names included", () => {
    for (const path of ["/recovery/operations", "/constructor", "/toString", "/drafts/drf_a/fragments", "/acts", "/sources/frg_a", "/audit/act_a", "/machines/mch_a/review", "/Machines"]) {
      expect(at(path), path).toBeUndefined();
    }
  });

  test("an identifier links to its view by its prefix; any other is shown shortened, with the whole as its title", () => {
    expect(viewOf("rel_hxrtq2bdaaaaaaaaaaaaaaaaaa")).toBe("releases");
    expect(viewOf("op_q8raaaaaaaaaaaaaaaaaaat2na")).toBe("operations");
    for (const id of ["idn_k2pqaaaaaaaaaaaaaaaaaaa7xz", "constructor_a", "workers", "_a"]) expect(viewOf(id), id).toBeUndefined();
    expect(html(h(Id, { id: "pln_f645aaaaaaaaaaaaaaaaaacawy" }))).toBe('<a href="/plans/pln_f645aaaaaaaaaaaaaaaaaacawy">name unavailable</a>');
    expect(html(h(Id, { id: "idn_k2pqaaaaaaaaaaaaaaaaaaa7xz" }))).toBe("name unavailable");
    expect(html(h(Id, { id: null, none: "removed" }))).toBe("removed");
  });
});

describe("the read-only views", () => {
  test("the dependencies' lastPass is kept from the last page read; a plain page keeps nothing more", async () => {
    const start: Listed<number> = { items: [], next: undefined, restarted: false };
    const one = (data: unknown) => ({ read: <T,>() => Promise.resolve({ kind: "ok", data } as const as { kind: "ok"; data: T }) });
    expect(await readPages(one({ items: [1], lastPass: "2026-10-26T08:00:00Z" }), "/dependencies", "", start, true))
      .toEqual({ kind: "ok", data: { items: [1], next: undefined, restarted: false, extra: { lastPass: "2026-10-26T08:00:00Z" } } });
    expect(await readPages(one({ items: [1] }), "/fragments", "", start, true)).toStrictEqual({ kind: "ok", data: { items: [1], next: undefined, restarted: false } });
  });

  test("an empty list read again from its start still says it restarted (PAGE-02)", () => {
    const empty = (restarted: boolean) => html(h(EmptyList, { list: { items: [], next: undefined, restarted }, text: "No plans created yet." }));
    // The markup escapes the notice's apostrophe; its end has none.
    const notice = RESTARTED.slice(RESTARTED.indexOf("so it was"));
    expect(empty(true)).toContain(notice);
    expect(empty(true)).toContain("No plans created yet.");
    expect(empty(false)).not.toContain(notice);
  });

  test("a dependency's class and staleness are words, never a colour alone", () => {
    expect(klass({ class: "retained", stale: false })).toBe("retained");
    expect(klass({ class: "unknown", stale: true })).toBe("unknown (stale: not observed recently)");
    expect(klass({ class: null })).toBe("none");
  });

  test("a plan's change: the diff, withheld, absent, and an adoption that sends nothing", () => {
    const plan = (over: Partial<components["schemas"]["PlanBody"]>, diff: components["schemas"]["PlanDiff"] | null) =>
      ({ operation: "apply-config", evidence: { diff, validation: {}, dryRun: { available: false, reason: "none" } }, ...over }) as components["schemas"]["PlanBody"];
    const diff = { from: "rel_a", to: "rel_b", withheld: false, unified: "-team: a\n+team: <b>storage</b>", fromFormOnly: false };
    expect(html(h(Change, { p: plan({}, diff) }))).toContain('<pre class="diff" data-testid="diff" tabindex="0" aria-label="Change">-team: a\n+team: &lt;b&gt;storage&lt;/b&gt;</pre>');
    expect(html(h(Change, { p: plan({}, { ...diff, fromFormOnly: true }) }))).toContain("<p>This apply removes the comments of the configuration Bronzeward adopted: the release&#x27;s text carries none.</p>");
    expect(html(h(Change, { p: plan({}, { ...diff, unified: "", fromFormOnly: true }) }))).toContain("No differences in the redacted configurations");
    expect(html(h(Change, { p: plan({}, { ...diff, withheld: true }) }))).toBe("<p>The change cannot be shown.</p>");
    expect(html(h(Change, { p: plan({}, null) }))).toBe("<p>No change recorded.</p>");
    expect(html(h(Change, { p: plan({ operation: "adopt" }, null) }))).toBe("<p>Sends nothing. Records the machine&#x27;s current configuration as applied.</p>");
  });

  test("limits in minutes when whole, else in seconds", () => {
    expect([seconds(60), seconds(600), seconds(90), seconds(0), seconds(null)]).toEqual(["1 min", "10 min", "90 s", "0 s", "none"]);
  });

  test("the filter values are the ones the server accepts", () => {
    const go = (file: string, name: string) => {
      const src = readFileSync(new URL(`../../internal/api/${file}`, import.meta.url), "utf8");
      const list = new RegExp(`${name}\\s*=\\s*\\[\\]string\\{([^}]*)\\}`).exec(src)?.[1] ?? "";
      return [...list.matchAll(/"([^"]+)"/g)].map((m) => m[1]);
    };
    expect(PLAN_STATES).toEqual(go("plans.go", "planStates"));
    expect(OPERATION_STATES).toEqual(go("operations.go", "operationStates"));
    expect(OPERATION_KINDS).toEqual(go("operations.go", "operationKinds"));
    expect(DEPENDENCY_CLASSES).toEqual(go("dependencies.go", "dependencyClasses"));
  });
});

// ginsys/bronzeward#857: the summary of an import base revision, from the one read at its path.
describe("the import base summary (ginsys/bronzeward#857)", () => {
  const ibr = "ibr_2xxaaaaaaaaaaaaaaaaaaaqa4m";
  const summary: components["schemas"]["ImportBaseSummary"] = { id: ibr, machine: "mch_b3caaaaaaaaaaaaaaaaaaaaa2q", author: "idn_k2pqaaaaaaaaaaaaaaaaaaa7xz", createdAt: "2026-11-18T09:00:00Z", documentBytes: 1234, references: 2, embedded: 1, hidden: null };

  test("its path is its view, and an identifier with the prefix links to it", () => {
    expect(at(`/import-base-revisions/${ibr}`)?.type).toBe(ImportBaseItem);
    expect(at(`/import-base-revisions/${ibr}`)?.props).toEqual({ id: ibr });
    expect(at("/import-base-revisions")).toBeUndefined();
    expect(viewOf(ibr)).toBe("import-base-revisions");
    expect(html(h(Id, { id: ibr }))).toBe(`<a href="/import-base-revisions/${ibr}">name unavailable</a>`);
  });

  test("it is loading until the read answers (§8)", () => {
    const out = html(h(ImportBaseItem, { id: ibr }));
    expect(out).toContain("Imported configuration");
    expect(out).toContain("Loading the imported configuration");
  });

  test("it shows the size and counts, and nothing of the document, a digest or a reference", () => {
    // A read that wrongly carried the text or a digest must still not reach the page: the rows name their fields.
    const wrong = { ...summary, document: "machine:\n  hostname: bw-sentinel-text", configurationDigest: "ab".repeat(32), baselineDigest: "cd".repeat(32), names: ["registry/secret-name"] };
    const out = html(h(ImportBaseRows, { r: wrong }));
    // The identifier is on the page header's detail line (group-c3-layout.test.ts), and the day is "Imported".
    for (const s of ["Machine", "Author", "Imported", "Document size", "1234 bytes", "References", "Embedded documents"]) expect(out).toContain(s);
    for (const s of ["bw-sentinel-text", "ab".repeat(32), "cd".repeat(32), "registry/secret-name", "Digest</dt>"]) expect(out).not.toContain(s);
    expect(out).toContain("No digest is shown. The configuration is read on request and shows the names of the references it holds.");
    expect(out).toContain("Any author may read an import read from a machine; an import of a file only the author who imported it and reviewed it may read. Once a warden hides it, a reader also needs the warden role, which an admin holds.");
  });
});
