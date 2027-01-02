// @vitest-environment happy-dom
// ginsys/bronzeward#1353, row 5, part 3: no console page shows a machine-made identifier (docs/design/console-pages.md §6),
// guarded two ways.
//
// (a) A scan of the console's non-test sources for the ways a page puts an identifier on screen: by line, `short(`,
//     `IdentifierText`, `<Id` with no text of its own and a path in a sentence; by syntax tree, an identifier as a `title` or
//     `aria-label`, an identifier field as text and a link with no text. The allowlist below states what is let through and why.
// (b) A mounted check of every page route: each is rendered on bodies generated from api/openapi.yaml in which `id` and the
//     fields `BY_FIELD` names hold an identifier, and the text (whole, and each text node by itself), every `title` and
//     every `aria-label` are searched for an identifier. The check has positive controls: an injected identifier must be
//     seen in text, in a title and in a label.
//
// What this does NOT prove: an identifier split over two elements with words around it (neither search has it); a field
// that holds an identifier and that `BY_FIELD` does not name (it gets a word); a union outside an array, which draws its
// first variant only; a draft's assignment entry (no source entry without a name is generated); a route with no entry in
// ROUTES; a value the server builds into a sentence (the page puts the object's name in its place, and a body that holds an
// identifier in free text is not generated); an identifier drawn some other way than as text, `title` or `aria-label` (a
// `value`, a `data-*` attribute, a canvas); a read the generator has no schema for (it answers 404, so the page's "not
// read" words are what is checked there); states the generated bodies do not reach (an error, a restore).

import { readdirSync, readFileSync } from "node:fs";
import { act, createElement as h, type ReactElement, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import ts from "typescript";
import { parse } from "yaml";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { WritesProvider } from "./forms.tsx";
import { Writes } from "./write.ts";
import { type Reads, ReadsProvider } from "./list.tsx";
import type { ReadResult } from "./request.ts";
import { view } from "./resources.tsx";
import { ShellContext } from "./shell.tsx";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

// ---------------------------------------------------------------------------------------------------------------- (a)

const dir = `${import.meta.dirname}/`;
const sources = readdirSync(dir).filter((f) => /\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f) && !f.endsWith(".d.ts"));

// What the scan lets through, by file and pattern, each with its reason. A line outside this list that matches is a failure.
const ALLOWED: Record<string, { file: string; why: string }[]> = {
  // `<Id` with no `text=` shows "name unavailable" and links the page its prefix names: the fallback for a value no read names.
  "<Id": [
    { file: "titles.tsx", why: "Named's default: an identifier no view names reads \"name unavailable\"" },
    { file: "machine.tsx", why: "a timeline value that names an object no page names: \"name unavailable\", never the identifier" },
    { file: "review.tsx", why: "a machine of another prefix: \"name unavailable\"" },
  ],
};

const PATTERNS: [string, RegExp][] = [
  ["short(", /\bshort\(/],
  ["IdentifierText", /\bIdentifierText\b/],
  ["<Id", /<Id\s(?![^>]*\btext=)/],
  ["a path in a sentence", /\b[Rr]ead \$\{(?:to|path|resource)\}/],
];

// The JSX shapes are read from the syntax tree: a line scan misses a tag over several lines and cannot tell an attribute from text.
const FIELD = /^(driftRecord|observation|lastObservation|epoch|act|attempt|adoptionRecord|baselineRevision)$/;
// The member an expression reads, written `x.name` or `x["name"]`.
const member = (e: ts.Expression) => (ts.isPropertyAccessExpression(e) ? e.name.text : ts.isElementAccessExpression(e) && ts.isStringLiteralLike(e.argumentExpression) ? e.argumentExpression.text : "");
const isField = (e: ts.Expression) => FIELD.test(member(e));
const isId = (e: ts.Expression) => member(e) === "id" || (ts.isIdentifier(e) && e.text === "id");
// What an expression can put on screen: itself, a template's parts and a choice's sides, never a call's arguments.
const drawn = (e: ts.Expression): ts.Expression[] => {
  if (ts.isParenthesizedExpression(e) || ts.isNonNullExpression(e)) return drawn(e.expression);
  if (ts.isTemplateExpression(e)) return e.templateSpans.flatMap((s) => drawn(s.expression));
  if (ts.isConditionalExpression(e)) return [...drawn(e.whenTrue), ...drawn(e.whenFalse)];
  if (!ts.isBinaryExpression(e)) return [e];
  const op = e.operatorToken.kind;
  if (op === ts.SyntaxKind.AmpersandAmpersandToken) return drawn(e.right);
  return op === ts.SyntaxKind.QuestionQuestionToken || op === ts.SyntaxKind.BarBarToken || op === ts.SyntaxKind.PlusToken ? [...drawn(e.left), ...drawn(e.right)] : [];
};
const attributes = (tag: ts.JsxOpeningLikeElement) => tag.attributes.properties.filter(ts.isJsxAttribute);
// What draws nothing: no value, undefined, null, false or an empty text, braced or not.
const blank = (e: ts.Node | undefined): boolean =>
  e === undefined || (ts.isJsxExpression(e) ? blank(e.expression)
    : (ts.isStringLiteralLike(e) && e.text === "") || e.kind === ts.SyntaxKind.NullKeyword || e.kind === ts.SyntaxKind.FalseKeyword || (ts.isIdentifier(e) && e.text === "undefined"));
const emptyRef = (tag: ts.JsxOpeningLikeElement) =>
  tag.tagName.getText() === "Ref" && blank(attributes(tag).find((a) => a.name.getText() === "children")?.initializer) &&
  (ts.isJsxSelfClosingElement(tag) || tag.parent.children.every((c) => (ts.isJsxText(c) ? c.containsOnlyTriviaWhiteSpaces : ts.isJsxExpression(c) && blank(c))));

const shapes = ({ name, text }: { name: string; text: string }): string[] => {
  const source = ts.createSourceFile(name, text, ts.ScriptTarget.Latest, true, name.endsWith(".tsx") ? ts.ScriptKind.TSX : ts.ScriptKind.TS);
  const out: string[] = [];
  const hit = (node: ts.Node, label: string) => out.push(`${name}:${source.getLineAndCharacterOfPosition(node.getStart()).line + 1}: ${label}: ${node.getText().slice(0, 100)}`);
  const visit = (node: ts.Node) => {
    if ((ts.isJsxOpeningElement(node) || ts.isJsxSelfClosingElement(node)) && emptyRef(node)) hit(node, "a link with no text");
    if (ts.isJsxExpression(node) && node.expression !== undefined) {
      if (ts.isJsxAttribute(node.parent)) {
        const attr = node.parent.name.getText();
        // `title` is a prop of this console's own components too, so only a DOM element's is hover text.
        const shown = attr === "aria-label" || (attr === "title" && /^[a-z]/.test(node.parent.parent.parent.tagName.getText()));
        if (shown && drawn(node.expression).some((e) => isId(e) || isField(e))) hit(node.parent, `${attr} with an identifier`);
      } else if ((ts.isJsxElement(node.parent) || ts.isJsxFragment(node.parent)) && drawn(node.expression).some((e) => isField(e) || member(e) === "id")) hit(node, "an identifier field as text");
    }
    ts.forEachChild(node, visit);
  };
  visit(source);
  return out;
};

const scan = (patterns: [string, RegExp][], files: { name: string; text: string }[]) => {
  const found: string[] = [];
  for (const { name, text } of files) {
    text.split("\n").forEach((line, i) => {
      if (/^\s*(\/\/|\*|\/\*)/.test(line)) return;
      for (const [label, re] of patterns) {
        if (!re.test(line)) continue;
        if (ALLOWED[label]?.some((a) => a.file === name)) continue;
        found.push(`${name}:${i + 1}: ${label}: ${line.trim().slice(0, 100)}`);
      }
    });
  }
  return found;
};

describe("(a) no console source writes an identifier for display", () => {
  const files = sources.map((name) => ({ name, text: readFileSync(`${dir}${name}`, "utf8") }));

  test("the sources were found", () => {
    expect(files.length).toBeGreaterThan(50);
    expect(sources).toContain("resources.tsx");
  });

  test("no source holds a pattern or a JSX shape outside the allowlist", () => {
    expect([...scan(PATTERNS, files), ...files.flatMap(shapes)]).toEqual([]);
  });

  test("the control: every pattern finds the line it is meant to", () => {
    const sample = [
      "<code>{short(c.revision)}</code>", "<IdentifierText id={x} />", "<td><Id id={a.act} /></td>", "const d = `could not be read. Read ${to}`;",
    ].map((text, i) => ({ name: `sample${i}.tsx`, text }));
    const hits = scan(PATTERNS, sample).map((f) => f.split(": ")[1]);
    expect(new Set(hits)).toEqual(new Set(PATTERNS.map(([label]) => label)));
  });

  test.each([
    ["title with an identifier", "<span title={d.id}>x</span>"],
    ["title with an identifier", "<span title={id}>x</span>"],
    ["title with an identifier", "<span title={p.data.driftRecord}>x</span>"],
    ["title with an identifier", "<span title={`Drift ${p.driftRecord}`}>x</span>"],
    ["aria-label with an identifier", "<button aria-label={`Open ${m.id}`}>x</button>"],
    ["aria-label with an identifier", "<Row aria-label={m.lastObservation ?? name} />"],
    ["an identifier field as text", "<p>of drift record { p.data.driftRecord }, which</p>"],
    ["an identifier field as text", "<p>epoch = {p.epoch}</p>"],
    ["an identifier field as text", "<p>id = {p.id}</p>"],
    ["an identifier field as text", "<p>{p[\"epoch\"]}</p>"],
    ["title with an identifier", "<span title={p[\"epoch\"]}>x</span>"],
    ["a link with no text", "<p>Machine <Ref to={`/machines/${m.id}`} /> recorded</p>"],
    ["a link with no text", "<Ref\n  to={`/machines/${m.id}`}\n/>"],
    ["a link with no text", "<Ref to={to}>\n</Ref>"],
    ["a link with no text", "<Ref to={to} children={undefined}></Ref>"],
    ["a link with no text", "<Ref to={to} children={ '' } />"],
    ["a link with no text", "<Ref to={to}>{false}</Ref>"],
    ["a link with no text", "<Ref to={to}>{/* a comment */}</Ref>"],
  ])("the control, a JSX shape: %s in %j", (label, text) => {
    expect(shapes({ name: "sample.tsx", text: `const a = ${text};` }).map((f) => f.split(": ")[1])).toEqual([label]);
  });

  test("the control: what draws no identifier is let through", () => {
    const text = "const a = <p title={when(a)}><Id id={x} text={name} /> {safe(t)} <Named id={p.observation} /> <input value={p.epoch} /> <input value = { p.epoch } /> <Panel title={id} /> <Ref to={to}>{name}</Ref> <Ref to={to} children={name} />{p.epoch !== undefined && <b>read</b>}</p>;";
    expect(shapes({ name: "ok.tsx", text })).toEqual([]);
  });
});

// ---------------------------------------------------------------------------------------------------------------- (b)

type Schema = { $ref?: string; type?: string | string[]; enum?: unknown[]; format?: string; oneOf?: Schema[]; anyOf?: Schema[]; allOf?: Schema[];
  properties?: Record<string, Schema>; const?: unknown; pattern?: string; items?: Schema; additionalProperties?: boolean | Schema };
type Spec = { paths: Record<string, { get?: { responses?: Record<string, { content?: Record<string, { schema?: Schema }> }> } }>; components: { schemas: Record<string, Schema> } };

const spec = parse(readFileSync(`${dir}../../api/openapi.yaml`, "utf8")) as Spec;
const SEED = "k2pq3rstuvwxyz234567abcdef";
// An underscore is a word character, so the boundary is a letter or digit: an identifier between underscores is still one.
const IDENTIFIER = /(?<![a-z0-9])[a-z]{2,3}_[a-z2-7]{26}(?![a-z0-9])/i;

// The prefix a field's identifier carries, by the field's name; the own identifier by the first segment of the path.
const BY_FIELD: Record<string, string> = {
  cluster: "cl", machine: "mch", draft: "drf", release: "rel", desired: "rel", desiredRelease: "rel", appliedRelease: "rel", from: "rel", to: "rel",
  plan: "pln", operation: "op", observation: "obs", ingestion: "ing", importBase: "ibr", importBaseRevision: "ibr", revision: "frv", head: "frg",
  principal: "idn", author: "idn", publishedBy: "idn", decidedBy: "idn", requestedBy: "idn", resolvedBy: "idn", createdBy: "idn", approvedBy: "idn", revokedBy: "idn",
  act: "act", epoch: "ep", dependency: "dep", assignment: "asg", approval: "apr", assignmentRevision: "asr", baselineRevision: "asr", driftRecord: "obs",
  clusters: "cl", responsible: "idn", grant: "grt", grantedBy: "idn",subjects: "mch", enteredBy: "idn", exitedBy: "idn", lastObservation: "obs", rule: "rul", adoptionRecord: "adr", attempt: "att", start: "obs", end: "obs", record: "obs", request: "req", pinnedBy: "prv", profile: "prf", fragment: "frg",
};
const OWN: Record<string, string> = {
  machines: "mch", clusters: "cl", drafts: "drf", releases: "rel", plans: "pln", operations: "op", dependencies: "dep", ingestions: "ing", observations: "obs",
  "import-base-revisions": "ibr", "approval-rules": "rul", fragments: "frg", profiles: "prf", assignments: "asg", "fragment-revisions": "frv",
  "profile-revisions": "prv", "assignment-revisions": "asr", grants: "grt", approvals: "apr", "dependency-alerts": "alt", identity: "idn", principals: "idn", identities: "idn",
};
const id = (prefix: string) => `${prefix}_${SEED}`;

const deref = (s: Schema | undefined): Schema | undefined => {
  let cur = s;
  while (cur?.$ref !== undefined) cur = cur.$ref.split("/").slice(1).reduce<unknown>((o, k) => (o as Record<string, unknown>)[k], spec) as Schema;
  return cur;
};

function gen(schema: Schema | undefined, key: string, own: string, depth = 0): unknown {
  const s = deref(schema);
  if (s === undefined || depth > 8) return null;
  const pick = [...(s.oneOf ?? []), ...(s.anyOf ?? [])].find((x) => deref(x)?.type !== "null");
  if (pick !== undefined) return gen(pick, key, own, depth + 1);
  if (s.allOf !== undefined) return Object.assign({}, ...s.allOf.map((x) => gen(x, key, own, depth + 1)));
  // A fixed value: without it a union's `kind` is null and a page takes the item for another variant.
  if (s.const !== undefined) return s.const;
  if (s.enum !== undefined) return s.enum.find((e) => e !== null) ?? null;
  const t = Array.isArray(s.type) ? s.type.find((x) => x !== "null") : s.type;
  if (t === "object" || s.properties !== undefined) {
    const out: Record<string, unknown> = {};
    const versionItem = s === spec.components.schemas.VersionItem || s === spec.components.schemas.VersionPlaceItem;
    for (const [k, v] of Object.entries(s.properties ?? {})) {
      // Some fields are not what their name says elsewhere: a plan's `operation` is the request's word, an import entry's
      // `revision` is an import base revision, and a version item's `fragment` and `profile` are names.
      const fixed = s === spec.components.schemas.PlanBody && k === "operation" ? "apply-config"
        : s === spec.components.schemas.DraftEntry && k === "revision" ? id("ibr")
          : versionItem && (k === "fragment" || k === "profile") ? "alpha-1" : undefined;
      const value = fixed ?? gen(v, k, own, depth + 1);
      if (value !== undefined) out[k] = value;
    }
    if (typeof s.additionalProperties === "object") out["a"] = gen(s.additionalProperties, "a", own, depth + 1);
    return out;
  }
  // A list of a union holds one item of each variant, so that a page draws its row for each.
  const variants = t === "array" ? (deref(s.items)?.oneOf?.filter((x) => deref(x)?.type !== "null") ?? []) : [];
  if (variants.length > 1) return variants.map((x) => gen(x, key, own, depth + 1));
  if (t === "array") return depth <= 1 ? [gen(s.items, key, own, depth + 1), gen(s.items, key, own, depth + 1)] : [gen(s.items, key, own, depth + 1)];
  if (t === "integer" || t === "number") return 3;
  if (t === "boolean") return false;
  if (t === "string") {
    // A cursor is absent: a list is whole at its first page, or a read would page for ever.
    if (key === "next" || key === "older" || key === "tail" || key === "cursor") return undefined;
    if (s.format === "date-time" || /(At|Deadline|created|expires|lastPass|at)$/.test(key)) return "2026-11-19T10:00:00Z";
    if (key === "id") return id(own);
    // A rule window's two ends are times of day (their pattern says so), whatever the field is called elsewhere.
    if (s.pattern === "^([01][0-9]|2[0-3]):[0-5][0-9]$") return "02:00";
    if (Object.hasOwn(BY_FIELD, key)) return id(BY_FIELD[key]!);
    if (key === "name") return "alpha-1";
    if (key === "title") return "A title";
    return "alpha";
  }
  return null;
}

// The 200 body of a GET path as the generator builds it; undefined where the spec has no GET answer for the path.
function body(path: string): unknown {
  const [p = ""] = path.split("?");
  const exact = spec.paths[p];
  const template = Object.keys(spec.paths).find((k) => new RegExp(`^${k.replace(/\{[^}]+\}/g, "[^/]+")}$`).test(p));
  const schema = (exact ?? (template === undefined ? undefined : spec.paths[template]))?.get?.responses?.["200"]?.content?.["application/json"]?.schema;
  if (schema === undefined) return undefined;
  const own = OWN[p.split("/")[1] ?? ""] ?? "xxx";
  const out = gen(schema, "", own);
  const last = p.split("/").pop() ?? "";
  if (out !== null && typeof out === "object" && !Array.isArray(out) && /^[a-z]{2,3}_/.test(last) && "id" in out) (out as { id: string }).id = last;
  return out;
}

const REL = id("rel"), MCH = id("mch"), CL = id("cl"), DRF = id("drf"), OP = id("op"), PLN = id("pln"), DEP = id("dep"), ING = id("ing");
const IBR = id("ibr"), RUL = id("rul"), FRG = id("frg"), PRF = id("prf"), ASG = id("asg"), FRV = id("frv"), PRV = id("prv"), ASR = id("asr"), GRT = id("grt");

// Every page route of the console: [path, query]. The count is the design's, and the test below pins it.
const ROUTES: [string, string][] = [
  ["/", ""], ["/machines", ""], ["/clusters", ""], ["/changes", ""], ["/drafts", ""], ["/releases", ""], ["/plans", ""], ["/operations", ""],
  ["/sources", ""], ["/fragments", ""], ["/profiles", ""], ["/assignments", ""], ["/dependencies", ""], ["/audit", ""], ["/recovery", ""], ["/ingestions", ""],
  ["/clusters/new", ""], ["/clusters/onboard", ""], ["/machines/new", ""], ["/drafts/new", ""], ["/ingestions/new", ""], ["/publications/new", `draft=${DRF}`],
  ["/plans/new", `release=${REL}&machine=${MCH}&operation=apply-config`],
  [`/machines/${MCH}`, ""], [`/clusters/${CL}`, ""], [`/releases/${REL}`, ""], [`/drafts/${DRF}`, ""], [`/plans/${PLN}`, ""], [`/operations/${OP}`, ""],
  [`/dependencies/${DEP}`, ""], [`/ingestions/${ING}`, ""], [`/import-base-revisions/${IBR}`, ""], [`/rules/${RUL}`, ""],
  [`/fragments/${FRG}`, ""], [`/profiles/${PRF}`, ""], [`/assignments/${ASG}`, ""],
  [`/fragment-revisions/${FRV}`, ""], [`/profile-revisions/${PRV}`, ""], [`/assignment-revisions/${ASR}`, ""],
  [`/releases/${REL}/machines/${MCH}`, ""], [`/releases/${REL}/apply`, ""], [`/machines/${MCH}/drift`, ""],
  [`/recovery/operations/${OP}`, ""], [`/clusters/${CL}/rules`, ""], [`/clusters/${CL}/rules/new`, ""],
  ["/grants", ""], ["/grants/new", ""], [`/grants/${GRT}`, ""],
  [`/clusters/${CL}/versions`, ""], [`/clusters/${CL}/versions/${REL}`, ""],
];

let root: Root;
let box: HTMLElement;

const settle: Reads["settle"] = (res, set, live, held) => {
  if (res.kind !== "ok" && held()) return true;
  if (live()) set(res);
  return false;
};
const missing: ReadResult<unknown> = { kind: "refused", status: 404, problem: null };
const reads = (): Reads => ({
  client: { read: async <T,>(path: string) => { const b = body(path); return (b === undefined ? missing : { kind: "ok", data: b }) as ReadResult<T>; } },
  settle, undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: () => "FAILED",
});
// The revision draws the Versions pages (72) and the Recovery page's choice of an identity (50), so both are searched.
const shell = { roles: ["admin", "warden", "publisher", "reader"], offline: false, principal: id("idn"), revision: 72 } as never;
// A form page needs the writes of the shell; nothing is sent here.
const writes = new Writes(() => "p");
const mount = (node: ReactNode) => act(async () => root.render(h(ShellContext, { value: shell }, h(WritesProvider, { value: writes }, h(ReadsProvider, { value: reads() }, node as ReactElement)))));
const settled = () => act(async () => void (await new Promise((r) => setTimeout(r, 120))));

// The one place a page draws an identifier (ginsys/bronzeward#1675): the text of an opened reference block, which is what its Copy
// control copies. Its text alone is left out of the text searched; its summary, titles and labels are searched like any other.
const REPORT = ':scope > pre[aria-label="Report text"]';

const texts = (n: Node): string[] => (n.nodeType === 3 ? [n.textContent ?? ""] : [...n.childNodes].flatMap(texts));

// Where an identifier is on screen: its text, every title and every aria-label. What is returned names the place and the value.
const seen = (el: Element): string[] => {
  const out: string[] = [];
  const rest = el.cloneNode(true) as Element;
  const blocks = [...rest.querySelectorAll('[data-testid="request-ref"]')];
  blocks.forEach((block) => block.querySelector(REPORT)?.remove());
  // Both searches are needed. In the joined text the next element's words run on to an identifier that ends an element, so
  // it does not stand as a word of its own: each text node is read by itself. An identifier split over two elements is in
  // no one node: the joined text has it.
  const found = [rest.textContent ?? "", ...texts(rest)].map((t) => t.match(IDENTIFIER)).find((m) => m !== null);
  if (found) out.push(`text: ${found[0]}`);
  for (const e of el.querySelectorAll("[title], [aria-label]")) {
    for (const a of ["title", "aria-label"]) {
      const v = e.getAttribute(a);
      if (v !== null && IDENTIFIER.test(v)) out.push(`${a}: ${v.match(IDENTIFIER)![0]}`);
    }
  }
  return out;
};

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

describe("(b) no page route shows an identifier in its text, titles or labels", () => {
  test("the generated bodies hold identifiers where a page would show one (the fixtures' control)", () => {
    const m = body(`/machines/${MCH}`) as { id: string; cluster: string; desired: string };
    expect([m.id, m.cluster, m.desired].every((v) => IDENTIFIER.test(v))).toBe(true);
    const list = body("/machines") as { items: { id: string }[] };
    expect(list.items.length).toBe(2);
    expect(IDENTIFIER.test(list.items[0]!.id)).toBe(true);
    expect(body("/not-a-path")).toBeUndefined();
  });

  // Each of these fields held a plain word before the generator knew it (a review found them): a page that prints one straight
  // through is then caught by the mounted check. A field named here that no generated body holds fails the test, so a rename shows.
  test("the fields the generator once missed hold identifiers", () => {
    const found = new Map<string, string[]>();
    const walk = (v: unknown, key: string) => {
      if (Array.isArray(v)) v.forEach((x) => walk(x, key));
      else if (v !== null && typeof v === "object") for (const [k, x] of Object.entries(v)) walk(x, k);
      else if (typeof v === "string") found.set(key, [...(found.get(key) ?? []), v]);
    };
    for (const path of ["/acts", "/recovery", `/machines/${MCH}`, "/machines"]) walk(body(path), "");
    for (const key of ["subjects", "enteredBy", "exitedBy", "lastObservation"]) {
      const values = found.get(key) ?? [];
      expect(values.length, key).toBeGreaterThan(0);
      expect(values.every((x) => IDENTIFIER.test(x)), key).toBe(true);
    }
  });

  test("a plan's operation is a word, and a draft holds each kind of entry, its import with identifiers", () => {
    expect((body(`/plans/${PLN}`) as { operation: string }).operation).toBe("apply-config");
    expect((body(`/ingestions/${ING}`) as { operation: string }).operation).toBe(OP);
    const { entries } = body(`/drafts/${DRF}`) as { entries: { kind: string; machine?: string; revision?: string }[] };
    expect(entries.map((e) => e.kind)).toEqual(["import-base", "fragment", "adoption"]);
    expect([entries[0]!.machine, entries[0]!.revision]).toEqual([MCH, IBR]);
  });

  test("the check's control: an identifier injected in text, in a title and in a label is seen in each", async () => {
    await mount(h("div", null, h("p", null, `Machine _${MCH}_ `), h("a", { href: "/", title: CL }, "x"), h("button", { "aria-label": `Open ${ING}` }, "y")));
    expect(seen(box)).toEqual([`text: ${MCH}`, `title: ${CL}`, `aria-label: ${ING}`]);
  });

  test.each([
    ["a reference block's text", h("details", { "data-testid": "request-ref" }, h("pre", { "aria-label": "Report text" }, MCH)), []],
    ["a second preformatted text in a block", h("details", { "data-testid": "request-ref" }, h("pre", { "aria-label": "Report text" }, "x"), h("pre", null, MCH)), [`text: ${MCH}`]],
    ["a summary that the Copy control follows", h("details", { "data-testid": "request-ref" }, h("summary", null, MCH), h("button", null, "Copy")), [`text: ${MCH}`]],
    ["its summary", h("details", { "data-testid": "request-ref" }, h("summary", null, MCH)), [`text: ${MCH}`]],
    ["a preformatted text in its summary", h("details", { "data-testid": "request-ref" }, h("summary", null, h("pre", null, MCH))), [`text: ${MCH}`]],
    ["a label on its text", h("details", { "data-testid": "request-ref" }, h("pre", { "aria-label": MCH })), [`aria-label: ${MCH}`]],
    ["a preformatted text outside a block", h("div", null, h("pre", null, MCH)), [`text: ${MCH}`]],
    ["a paragraph another paragraph's words follow", h("div", null, h("p", null, `Machine ${MCH}`), h("p", null, "changed")), [`text: ${MCH}`]],
    ["two elements that split it, with nothing after them", h("div", null, h("span", null, MCH.slice(0, 8)), h("span", null, MCH.slice(8))), [`text: ${MCH}`]],
  ])("the exemption's control: an identifier in %s", async (_, node, found) => {
    await mount(node);
    expect(seen(box)).toEqual(found);
  });

  test("the routes are the design's 38 plus the root, the three of Grants and the two of Versions, each once", () => {
    expect(new Set(ROUTES.map(([p, q]) => `${p}?${q}`)).size).toBe(ROUTES.length);
    expect(ROUTES.length).toBe(50);
  });

  for (const [path, query] of ROUTES) {
    test(`${path.replace(/[a-z]{2,3}_[a-z2-7]{26}/g, "<id>")}${query === "" ? "" : "?…"} shows no identifier, and draws a page`, async () => {
      const node = view(path, query, () => {});
      expect(node, `no view at ${path}`).toBeDefined();
      await mount(node);
      await settled();
      expect((box.textContent ?? "").length).toBeGreaterThan(10);
      expect(seen(box)).toEqual([]);
    });
  }
});
