// Form editing of single fields (docs/spec/configuration-editing.md §4 items 3 and 6, ginsys/bronzeward#1271): an edit replaces the
// text of one scalar at the place the parser recorded, and nothing else. This file is the round-trip table of the spec for the
// field kinds of this build, and the measurement of whether the parser's positions are enough. Every value is synthetic.

import { describe, expect, test } from "vitest";
import { buildConfigView, type DocView, type Field, type Node, type Other } from "./config-tree.ts";
import { applyEdit, encodeScalar, type Edit, type Value } from "./config-edit.ts";
import { schemaFor, type FormSchema } from "./talos-schema.ts";

const schema = async (): Promise<FormSchema> => {
  const r = await schemaFor("v1.14");
  if (!r.form) throw new Error(`no schema: ${r.reason}`);
  return r;
};
// A list that names nothing: these cases measure the splice on every single field, secret or not. The secret view has its own cases.
const NOTHING_LISTED = { list: true as const, contract: "v1.14", secretAt: () => null, listedBelow: () => false, coverage: () => "complete" as const };
const viewOf = async (text: string) => buildConfigView(text, await schema(), { edits: { secrets: NOTHING_LISTED } });
const docsOf = async (text: string): Promise<readonly DocView[]> => {
  const v = await viewOf(text);
  if (!v.ok) throw new Error(`parse error ${v.code}`);
  return v.docs;
};

type Leaf = { readonly edit: Edit; readonly text: string };
const textNodes = (fields: readonly Field[]): Extract<Node, { kind: "text" }>[] =>
  fields.flatMap((f): Extract<Node, { kind: "text" }>[] => (f.node.kind === "text" ? [f.node] : f.node.kind === "object" ? textNodes(f.node.fields) : []));
const leavesOf = (fields: readonly Field[]): Leaf[] => textNodes(fields).flatMap((n) => (n.edit === undefined ? [] : [{ edit: n.edit, text: n.text }]));
const allLeaves = (docs: readonly DocView[]): Leaf[] => docs.flatMap((d) => leavesOf(d.fields));
const others = (docs: readonly DocView[]): Other[] => docs.flatMap((d) => d.other);
const sources = (docs: readonly DocView[]) => allLeaves(docs).map((l) => l.edit.source);

// A different value of the same kind, so that an edit really changes the text; and the value a leaf holds.
const other = (e: Edit, text: string): Value => {
  if (e.choices !== undefined) {
    const next = e.choices.find((c) => String(c) !== text);
    if (next === undefined) throw new Error("a choice of one is not editable");
    return next;
  }
  if (e.kind === "boolean") return text !== "true";
  if (e.kind === "integer") return Number(text) + 1;
  return `${text}-changed`;
};
const held = (e: Edit, text: string): Value => (e.choices !== undefined ? e.choices.find((c) => String(c) === text)! : e.kind === "boolean" ? text === "true" : e.kind === "integer" ? Number(text) : text);
const lineDiffs = (a: string, b: string) => {
  const x = a.split("\n");
  const y = b.split("\n");
  return x.length === y.length ? y.filter((line, i) => line !== x[i]).length : -1;
};

// What a Talos template looks like where it matters: a header, a commented example under a key, plain, quoted and single quoted
// values, a list, an empty list, a reference, and a second document. Every value is synthetic.
const TEMPLATE = [
  "# A header comment, as a Talos template starts",
  "version: v1alpha1",
  "debug: false # trailing comment",
  "machine:",
  "  # commented example",
  "  #token: SYNTH-COMMENTED",
  "  type: controlplane",
  "  token: !bwref reg/machine-token",
  "  certSANs:",
  "    - cp1.example.test",
  "  features:",
  "    diskQuotaSupport: true",
  '    nodeAddressSortAlgorithm: "v1"',
  "cluster:",
  "  etcd:",
  '    image: "registry.example.test/etcd:v1"',
  "    advertisedSubnets: []",
  "  adminKubeconfig:",
  "    certLifetime: 8760h",
  "---",
  "apiVersion: v1alpha1",
  "kind: HostnameConfig",
  "auto: off",
  "hostname: cp-1",
  "",
].join("\n");

describe("encoding a value in the spelling of the node it replaces", () => {
  test("a string keeps its style, and falls to double quotes where the style cannot hold it", () => {
    expect(encodeScalar("cp-2", "string", "plain")).toBe("cp-2");
    expect(encodeScalar("https://x.example.test:6443/a", "string", "plain")).toBe("https://x.example.test:6443/a");
    expect(encodeScalar("cp-2", "string", "double")).toBe('"cp-2"');
    // Read back as another type, as something that is not the text, or holding a flow indicator: single quoted by the plain class,
    // double quoted by the double class.
    for (const v of ["", " a", "a ", "true", "null", "~", "12", "1.5", "a #b", "- a", "*a", "&a", "!a", "@a", "{a", "[a", "a,b", "it's, a"]) {
      expect(encodeScalar(v, "string", "plain"), JSON.stringify(v)).toBe(`'${v.replace(/'/g, "''")}'`);
      expect(encodeScalar(v, "string", "double"), JSON.stringify(v)).toBe(JSON.stringify(v));
    }
  });

  test("a value with a line break, a number beyond the safe range and a wrong type are not written", () => {
    expect(encodeScalar("a\nb", "string", "plain")).toBeUndefined();
    expect(encodeScalar("a\nb", "string", "double")).toBeUndefined();
    expect(encodeScalar(2 ** 53, "integer", "plain")).toBeUndefined();
    expect(encodeScalar(1.5, "integer", "plain")).toBeUndefined();
    expect(encodeScalar("1", "integer", "plain")).toBeUndefined();
    expect(encodeScalar(1, "string", "plain")).toBeUndefined();
    expect(encodeScalar(7, "integer", "plain")).toBe("7");
    expect(encodeScalar(-7, "integer", "plain")).toBe("-7");
    expect(encodeScalar(true, "boolean", "plain")).toBe("true");
    expect(encodeScalar(false, "boolean", "plain")).toBe("false");
  });
});

describe("the tree of an editable view", () => {
  test("a field the fragment sets is a control with its range, and a list is rows with the places they start at", async () => {
    const docs = await docsOf(TEMPLATE);
    expect(sources(docs).sort()).toEqual(['"v1"', '"registry.example.test/etcd:v1"', "8760h", "controlplane", "cp-1", "false", "off", "true"].sort());
    // Item 4 (ginsys/bronzeward#1271): a list is no longer an Other settings row. Its rows are fields, and it says where they start.
    expect(others(docs).map((o) => o.lines).filter((l) => l.includes("certSANs") || l.includes("advertisedSubnets"))).toEqual([]);
    const owner = docs[0]!.fields.find((f) => f.name === "machine")!.node as Extract<Node, { kind: "object" }>;
    const sans = owner.fields.find((f) => f.name === "certSANs")!.node as Extract<Node, { kind: "list" }>;
    expect(sans.rows.map((r) => (r.kind === "text" ? r.text : "?"))).toEqual(["cp1.example.test"]);
    expect(sans.edit).toEqual({ address: { doc: 0, path: ["machine", "certSANs"] }, starts: [TEMPLATE.indexOf("cp1.example.test")] });
    const etcd = (docs[0]!.fields.find((f) => f.name === "cluster")!.node as Extract<Node, { kind: "object" }>).fields.find((f) => f.name === "etcd")!.node as Extract<Node, { kind: "object" }>;
    expect(etcd.fields.find((f) => f.name === "advertisedSubnets")!.node).toMatchObject({ kind: "list", rows: [], edit: { starts: [] } });
    expect(JSON.stringify(docs)).not.toContain("COMMENTED");
    // A reference is its name, read-only, with no edit.
    const machine = docs[0]!.fields.find((f) => f.name === "machine")!.node as Extract<Node, { kind: "object" }>;
    expect(machine.fields.find((f) => f.name === "token")!.node).toEqual({ kind: "ref", name: "reg/machine-token" });
  });

  test("a setting the schema allows one value for is shown and never a control", async () => {
    const docs = await docsOf(TEMPLATE);
    const named = textNodes(docs[1]!.fields).filter((n) => ["v1alpha1", "HostnameConfig"].includes(n.text));
    expect(named.map((n) => n.edit)).toEqual([undefined, undefined]);
    expect(textNodes(docs[0]!.fields).find((n) => n.text === "v1alpha1")!.edit).toBeUndefined();
  });

  test("without the edits option the view is the read-only one of the parsed display, with no edit on any node", async () => {
    const v = buildConfigView(TEMPLATE, await schema());
    expect(v.ok && JSON.stringify(v.docs)).not.toContain('"edit"');
    expect(v.ok && JSON.stringify(v.docs)).toContain("certSANs");
  });

  test("a scalar whose spelling the editor would not write back is an Other settings row, never a control", async () => {
    const token = async (value: string) => {
      const docs = await docsOf(`machine:\n  token: ${value}\n`);
      return { leaves: allLeaves(docs), raw: others(docs).map((o) => o.lines) };
    };
    // Each is a valid string setting, spelled so that an edit and its undo would not return the bytes.
    for (const [name, spelled] of Object.entries({ "multi-line plain": "abc\n    def", "block scalar": "|\n    abc", "tag": "!!str abc", "anchor": "&t abc", "escape": '"ab\\u0063"', "extra quotes": '"abc" ' })) {
      const r = await token(spelled);
      // `"abc" ` with a trailing space is canonical: the space is outside the range.
      expect(r.leaves.length, name).toBe(name === "extra quotes" ? 1 : 0);
      if (name !== "extra quotes") expect(r.raw.join("\n"), name).toContain("token:");
    }
    // Spelled as the editor writes it: a control.
    expect((await token("'a b: c'")).leaves.map((l) => l.text)).toEqual(["a b: c"]);
    // A single quoted value that needed no quotes is a row: the plain class would write it plain.
    const needless = await token("'abc'");
    expect(needless.leaves).toEqual([]);
    expect(needless.raw.join("\n")).toContain("token: 'abc'");
    const bool = await docsOf("machine:\n  features:\n    diskQuotaSupport: True\n");
    expect(allLeaves(bool)).toEqual([]);
    expect(others(bool).some((o) => o.lines.includes("diskQuotaSupport: True"))).toBe(true);
  });
});

describe("a form edit replaces the text of one node and nothing else (spec §4 item 6)", () => {
  test("one edit per field kind changes only the lines of that node, and keeps its quotes", async () => {
    const docs = await docsOf(TEMPLATE);
    const seen = new Set<string>();
    for (const l of allLeaves(docs)) {
      const next = applyEdit(TEMPLATE, l.edit, other(l.edit, l.text));
      expect(next, l.edit.source).toBeDefined();
      const [a, b] = l.edit.range;
      expect(next!.slice(0, a)).toBe(TEMPLATE.slice(0, a));
      expect(next!.endsWith(TEMPLATE.slice(b))).toBe(true);
      expect(lineDiffs(TEMPLATE, next!)).toBe(1);
      seen.add(l.edit.choices !== undefined ? "choice" : l.edit.kind);
    }
    expect([...seen].sort()).toEqual(["boolean", "choice", "string"]);
    const find = (src: string) => allLeaves(docs).find((l) => l.edit.source === src)!;
    expect(applyEdit(TEMPLATE, find('"v1"').edit, "v2")).toBe(TEMPLATE.replace('"v1"', '"v2"'));
    expect(applyEdit(TEMPLATE, find('"registry.example.test/etcd:v1"').edit, "r/e:2")).toBe(TEMPLATE.replace('"registry.example.test/etcd:v1"', '"r/e:2"'));
    expect(applyEdit(TEMPLATE, find("controlplane").edit, "worker")).toBe(TEMPLATE.replace("controlplane", "worker"));
  });

  test("an edit and its undo return the original bytes, on every editable field", async () => {
    for (const text of [TEMPLATE, TEMPLATE.replaceAll("\n", "\r\n"), "machine:\r\n  type: worker # tail\r\n  token: abc\r\n"]) {
      for (const l of allLeaves(await docsOf(text))) {
        const changed = applyEdit(text, l.edit, other(l.edit, l.text))!;
        const back = allLeaves(await docsOf(changed)).find((x) => x.edit.range[0] === l.edit.range[0]);
        expect(back, l.edit.source).toBeDefined();
        expect(applyEdit(changed, back!.edit, held(l.edit, l.text)), l.edit.source).toBe(text);
      }
    }
  });

  test("a value that forces quotes, and the edit back, return the bytes the node had, whatever its spelling was", async () => {
    // Each original spelling of the one value `abc`, and of a value that needs its quotes.
    for (const original of ["abc", '"abc"', "'true'", '"true"', '"a: b"', "'a: b'"]) {
      const text = `machine:\n  token: ${original} # tail\n`;
      const [l] = allLeaves(await docsOf(text));
      expect(l, original).toBeDefined();
      for (const detour of ["true", "null", "12", "a: b", "it's", " padded", "a #b", "x,y", "[z]", "yes", ""]) {
        const away = applyEdit(text, l!.edit, detour);
        expect(away, `${original} to ${JSON.stringify(detour)}`).toBeDefined();
        const [now] = allLeaves(await docsOf(away!));
        expect(now!.text).toBe(detour);
        expect(applyEdit(away!, now!.edit, l!.text), `${original} to ${JSON.stringify(detour)} and back`).toBe(text);
      }
    }
  });

  test("a spelling that the place it sits in would read as other than the value is not written", async () => {
    // In a flow map a comma ends the value: it is quoted, and the map keeps its one key.
    const flow = "machine: {token: abc}\n";
    const [f] = allLeaves(await docsOf(flow));
    expect(applyEdit(flow, f!.edit, "abc, injected")).toBe("machine: {token: 'abc, injected'}\n");
    // Under `%YAML 1.1` the plain word `yes` is a boolean: nothing is written.
    const old = "%YAML 1.1\n---\nmachine:\n  token: abc\n";
    const [o] = allLeaves(await docsOf(old));
    expect(applyEdit(old, o!.edit, "yes")).toBeUndefined();
    expect(applyEdit(old, o!.edit, "abd")).toBe(old.replace("abc", "abd"));
    // ... and so is a timestamp, which that version reads as a date, not as the string typed.
    expect(applyEdit(old, o!.edit, "2001-01-01T00:00:00.000Z")).toBeUndefined();
    const plain = "machine:\n  token: abc\n";
    const [p] = allLeaves(await docsOf(plain));
    expect(applyEdit(plain, p!.edit, "2001-01-01T00:00:00.000Z")).toBe(plain.replace("abc", "2001-01-01T00:00:00.000Z"));
  });

  test("a recursive alias elsewhere in the text does not make an edit throw, in the same document or in another", async () => {
    for (const text of ["machine:\n  token: abc\nother: &a [*a]\n", "machine:\n  token: abc\n---\nother: &a [*a]\n"]) {
      const [l] = allLeaves(await docsOf(text));
      expect(l, text).toBeDefined();
      expect(() => applyEdit(text, l!.edit, "abd")).not.toThrow();
      expect(applyEdit(text, l!.edit, "abd")).toBe(text.replace("abc", "abd"));
    }
  });

  test("an edit refuses where the text is no longer what the edit read, and where the value cannot be written", async () => {
    const [l] = allLeaves(await docsOf("machine:\n  type: worker\n"));
    expect(applyEdit("machine:\n  type: other\n", l!.edit, "controlplane")).toBeUndefined();
    const [t] = allLeaves(await docsOf("machine:\n  token: abc\n"));
    expect(applyEdit("machine:\n  token: abc\n", t!.edit, "a\nb")).toBeUndefined();
  });

  test("a fragment with no version, apiVersion or kind opens with the legacy schema, and the saved text gains no key", async () => {
    const text = "machine:\n  type: worker\n";
    const docs = await docsOf(text);
    expect(docs[0]!.heading).toBe("Document 1: v1alpha1 configuration");
    const next = applyEdit(text, allLeaves(docs)[0]!.edit, "controlplane");
    expect(next).toBe("machine:\n  type: controlplane\n");
    expect(/version|apiVersion|kind/.test(next!)).toBe(false);
  });

  test("a stream keeps every other document byte for byte, and a document the schema cannot place is a raw row", async () => {
    const text = "machine:\n  type: worker\n---\napiVersion: v1alpha1\nkind: NoSuchDocumentKind\nname: a\n---\napiVersion: v1alpha1\nkind: HostnameConfig\nhostname: cp-1\n";
    const docs = await docsOf(text);
    expect(docs.length).toBe(3);
    expect(docs[1]!.fields).toEqual([]);
    expect(docs[1]!.other[0]!.lines).toContain("NoSuchDocumentKind");
    const l = allLeaves(docs).find((x) => x.text === "cp-1")!;
    expect(applyEdit(text, l.edit, "cp-2")).toBe(text.replace("cp-1", "cp-2"));
  });

  test("a document the parser reads with an error has no tree, so nothing can be edited", async () => {
    expect((await viewOf("machine:\n  type: [unclosed\n")).ok).toBe(false);
  });
});

// Whether the parser's recorded positions are enough for every single field kind, measured on a document of every kind the pinned
// schema places: one synthetic document each, holding one value for every single field the schema describes.
type Sch = { readonly [k: string]: unknown };
const isObj = (v: unknown): v is Sch => typeof v === "object" && v !== null && !Array.isArray(v);

function synth(defs: Sch, node: unknown, key: string, depth: number): string[] | undefined {
  let s = isObj(node) ? node : undefined;
  const ref = s?.["$ref"];
  if (typeof ref === "string") s = { ...(defs[ref.replace("#/$defs/", "")] as Sch), ...Object.fromEntries(Object.entries(s!).filter(([k]) => k !== "$ref")) };
  if (s === undefined) return undefined;
  if (Array.isArray(s["enum"]) && s["enum"].length > 0) return [`${key}: ${JSON.stringify(s["enum"][0])}`];
  if (s["type"] === "string") return [`${key}: synth-${key}`];
  if (s["type"] === "integer") return [`${key}: 7`];
  if (s["type"] === "boolean") return [`${key}: true`];
  if (s["type"] === "object" && isObj(s["properties"]) && depth < 4) {
    const body = Object.entries(s["properties"]).flatMap(([k, v]) => synth(defs, v, k, depth + 1)?.map((l) => `  ${l}`) ?? []);
    return body.length === 0 ? undefined : [`${key}:`, ...body];
  }
  return undefined;
}

describe("the pinned schema: one synthetic document of every kind it places", () => {
  test("every single field of every kind round-trips by position", async () => {
    const sch = await schema();
    const defs = sch.schema.$defs as unknown as Sch;
    const count = { kinds: 0, fields: 0, controls: 0, shown: 0, rows: 0 };
    const seen = new Set<string>();
    for (const { $ref } of sch.schema.oneOf) {
      const def = defs[$ref.replace("#/$defs/", "")] as Sch;
      const props = (isObj(def["properties"]) ? def["properties"] : {}) as Sch;
      const lines = Object.entries(props).flatMap(([k, v]) => synth(defs, v, k, 0) ?? []);
      if (lines.length === 0) continue;
      const text = `${lines.join("\n")}\n`;
      const v = await viewOf(text);
      expect(v.ok, `${$ref}: parses`).toBe(true);
      if (!v.ok) continue;
      count.kinds++;
      const nodes = v.docs.flatMap((d) => textNodes(d.fields));
      count.fields += lines.filter((l) => /^\s*[\w-]+: /.test(l)).length;
      count.controls += nodes.filter((n) => n.edit !== undefined).length;
      count.shown += nodes.filter((n) => n.edit === undefined).length;
      count.rows += others(v.docs).length;
      for (const l of allLeaves(v.docs)) {
        seen.add(l.edit.choices !== undefined ? "choice" : l.edit.kind);
        const changed = applyEdit(text, l.edit, other(l.edit, l.text));
        expect(changed, `${$ref} ${l.edit.source}`).toBeDefined();
        const [a, b] = l.edit.range;
        expect(changed!.slice(0, a)).toBe(text.slice(0, a));
        expect(changed!.endsWith(text.slice(b))).toBe(true);
        const now = await viewOf(changed!);
        const back = now.ok ? allLeaves(now.docs).find((x) => x.edit.range[0] === a) : undefined;
        expect(back, `${$ref} reparse`).toBeDefined();
        expect(applyEdit(changed!, back!.edit, held(l.edit, l.text)), `${$ref} undo`).toBe(text);
      }
    }
    // Every single field the synthetic documents hold is a control or a shown one-value setting: none is lost, none is raw.
    console.info(`positions measured: ${JSON.stringify(count)} kinds seen ${[...seen].sort().join(",")}`);
    expect(count.kinds).toBeGreaterThan(60);
    expect(count.controls + count.shown).toBe(count.fields);
    expect(count.rows).toBe(0);
    expect([...seen].sort()).toEqual(["boolean", "choice", "integer", "string"]);
  }, 30_000);
});
