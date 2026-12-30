// A stored configuration read as fields, for the parsed read-only view of an imported configuration
// (docs/spec/configuration-editing.md §4 items 1, 2 and 4, §5; ginsys/bronzeward#1270). The text is parsed with the
// `yaml` package and each document is read against the schema of the cluster's contract (talos-schema.ts). Nothing
// is re-encoded and nothing is sent: this module builds a tree of what the text says and the schema describes.
//
// What the schema does not describe is never dropped and never reordered. A key the schema lacks, a `$patch`
// directive, an anchor or alias, a tag other than `!bwref`, a value of another type than the schema says, a choice
// the schema does not list, and a document it cannot place each become an "other" row holding the raw lines of that
// key, in document order. Comments are never read for a field and are cut from the raw rows, so they never show. A value stored as `!bwref <name>` is the name
// only. The tree holds the stored values, so the page keeps it only as long as it keeps the text (claim.tsx).
//
// The read-only view uses no secret list: a value nobody marked is shown as text like any other (the notice above the view says
// so). The view the form edits (`edits`) cannot be built without the list of the contract (talos-secret-fields.ts) and the
// typed marks (§4 items 7 and 9): a node the list names, or a mark takes in, is a `secret` node that carries no value to show,
// an Other settings row that is or holds one has no lines, and a document of a kind with no list shows no field at all.

import { isAlias, isMap, isScalar, isSeq, Parser, parseAllDocuments, type Document, type Scalar } from "yaml";
import { encodeScalar, RESERVED_KEYS, styleOf, type Address, type Edit, type EditKind, type ReferenceAt, type Value } from "./config-edit.ts";
import { covers, markPath } from "./mark-follow.ts";
import { legacyDef, noFormReasons, placeDocument, type FormSchema, type NoFormReason } from "./talos-schema.ts";
import type { SecretFields } from "./talos-secret-fields.ts";

/**
 * What a field holds: text, a reference name, an object, a list of rows or a map of key and value rows. A text node of an editable
 * view (`edits`, below) also carries `edit`, which says where it sits in the stored text and how it is spelled.
 */
export type Node =
  | { readonly kind: "text"; readonly text: string; readonly edit?: Edit; readonly mark?: string }
  | { readonly kind: "ref"; readonly name: string }
  | SecretNode
  | { readonly kind: "object"; readonly fields: readonly Field[]; readonly add?: AddTarget }
  | { readonly kind: "list"; readonly rows: readonly Node[]; readonly edit?: RowsEdit; readonly add?: AddTarget }
  | { readonly kind: "map"; readonly rows: readonly { readonly key: string; readonly node: Node }[]; readonly edit?: RowsEdit; readonly add?: AddTarget };

/**
 * A node of the editable view whose value the form never shows: the contract's list names it, or a mark takes it in. `mark` is
 * the path that marks it. `reference` is the name where it already stores one. `at` is where the form can write a reference in
 * its place: a scalar written on one line, with no anchor and no other tag.
 */
export type SecretNode = {
  readonly kind: "secret";
  readonly listed: boolean;
  readonly marked: boolean;
  readonly mark: string;
  readonly holds: "reference" | "plain" | "other";
  readonly type: "string" | "integer" | "boolean";
  readonly reference?: string;
  readonly at?: ReferenceAt;
};

/** What the editable view is built with: the secret list of the contract, and the typed mark lines. */
export type Editable = { readonly secrets: SecretFields; readonly marks?: readonly string[] };

/**
 * Where the rows of a list or a map of an editable view sit: its address (document and path) and the offset where each row starts in
 * the text the view read, which `applyRowChange` checks before it changes anything (ginsys/bronzeward#1271, build item 4).
 */
export type RowsEdit = { readonly address: Address; readonly starts: readonly number[] };

/**
 * What the form can add at one path (build item 4b), decided from that whole path. A path the secret list names is `secret` and
 * nothing is offered below it. A new object, map or list is offered only as the way to one value or reference.
 */
export type Offer =
  | { readonly kind: "value"; readonly type: "string" | "integer" | "boolean"; readonly choices?: readonly Value[] }
  | { readonly kind: "secret"; readonly type: "string" | "integer" | "boolean" }
  | { readonly kind: "object"; readonly settings: readonly Setting[] }
  /** `entry` is what the typed key would hold: the key is part of the path, so it decides whether the key's value is a secret. */
  | { readonly kind: "map"; readonly entry: (key: string) => Offer | undefined }
  | { readonly kind: "list"; readonly item: Offer };

/** A setting the schema describes that can be added to an object: its name, the schema's help and what it takes. */
export type Setting = { readonly name: string; readonly help: string | undefined; readonly offer: Offer };

/**
 * An object, map or list of the text that takes one more setting, key or row: its address, whether a text is the one the view read
 * (`applyAdd` writes into no other; a test, so that the tree holds no copy of the text), how many rows it has, the keys it holds in
 * the text (also the ones shown raw or not at all), and what it takes.
 */
export type AddTarget = { readonly address: Address; readonly reads: (text: string) => boolean; readonly size: number; readonly keys: readonly string[]; readonly offer: Extract<Offer, { kind: "object" | "map" | "list" }> };

/** A labelled item: the key, the schema's description of it as help text, and what it holds. */
export type Field = { readonly name: string; readonly help: string | undefined; readonly node: Node };

/**
 * What the view cannot show as a field: where it is (`machine/network`, or `document`) and its raw lines. `hidden`: the editable
 * view prints no line of it, because it is or holds a secret or a marked value.
 */
export type Other = { readonly path: string; readonly lines: string; readonly hidden?: true };

/**
 * One document of the stream: its heading, its fields in document order and its Other settings in document order. `list` is set
 * in the editable view only: `partial` where the secret list does not cover every field of the kind, `none` where there is no
 * list for the kind, and then the document has no field and no row.
 */
export type DocView = { readonly heading: string; readonly fields: readonly Field[]; readonly other: readonly Other[]; readonly list?: "partial" | "none"; readonly add?: AddTarget };

/** A thing the view shows that a refusal can point at: a field's node, an Other settings row or a whole document. */
export type Place = Node | Other | DocView;

/**
 * The parsed view, or the first parse error: its code and line only, since the error's own message quotes the text. `listed`
 * (the editable view's) says whether the list names the node a mark path addresses, and `covered` whether that path's document is
 * one the schema places and the contract has a list for. `place` is what shows the node at those keys and indices of document
 * `doc` of the stream, or nothing where the view has no place for it.
 */
export type ConfigView =
  | { readonly ok: true; readonly docs: readonly DocView[]; readonly listed?: (mark: string) => boolean; readonly covered?: (mark: string) => boolean; readonly place?: (doc: number, at: readonly string[]) => Place | undefined }
  | { readonly ok: false; readonly code: string; readonly line: number | undefined };

// Where each Other settings row sits, as keys from its document's root. Beside the row and not in it: `Other.path` is words for a
// person, joined with no escape, so it names no one node.
const rowAt = new WeakMap<Other, readonly string[]>();

const childOf = (node: Node, t: string): Node | undefined =>
  node.kind === "object" ? node.fields.find((f) => f.name === t)?.node
  : node.kind === "list" ? (/^(0|[1-9]\d*)$/.test(t) ? node.rows[Number(t)] : undefined)
  : node.kind === "map" ? node.rows.find((r) => r.key === t)?.node
  : undefined;

// The node at `at`; else the secret node above it, which holds all under it; else the Other settings row that is or holds it; the
// document itself for its root. A path that names none of these has no place: no neighbour and no parent stands in for it.
function placeIn(view: DocView, at: readonly string[]): Place | undefined {
  // The server writes this for a key that holds a value: which key it was is not known.
  if (at.includes("<redacted>")) return undefined;
  let node: Node | undefined;
  let n = 0;
  for (; n < at.length; n++) {
    const next: Node | undefined = node === undefined ? view.fields.find((f) => f.name === at[n])?.node : childOf(node, at[n]!);
    if (next === undefined) break;
    node = next;
  }
  if (node !== undefined && (n === at.length || node.kind === "secret")) return node;
  const row = view.other.find((o) => rowAt.get(o)?.every((t, i) => at[i] === t) === true);
  return row ?? (at.length === 0 ? view : undefined);
}

export type Sch = { readonly [k: string]: unknown };
type Pairs = { readonly items: readonly { readonly key: unknown; readonly value: unknown }[] };
const isObj = (v: unknown): v is Sch => typeof v === "object" && v !== null && !Array.isArray(v);

// A depth no real configuration reaches; the schema's own definitions can refer to themselves.
const MAX_DEPTH = 16;
const REF = "!bwref";

// `comments` are the start and end offsets of every comment of the text, in order: the raw rows leave them out.
// `edits`: the view is the one the form edits (ginsys/bronzeward#1271). A single field is then a field only where an edit can
// replace it in place (see `config-edit.ts`); a list or a map is a field when every row of it is one, and carries where its rows
// sit (`doc` is the document's place in the stream, as marks count it). One row the form cannot show keeps the whole list or map
// an Other settings row of raw lines, so no row is dropped or reordered.
// `def` is the kind of the document being read, once it is placed.
type Ctx = { readonly text: string; readonly defs: Sch; readonly comments: readonly (readonly [number, number])[]; readonly edits: Editable | undefined; readonly doc: number; readonly def?: string };

// Where the comments of the text are, from the parser's own tokens, so a `#` inside a quoted value, a plain value or a block
// scalar is never taken for one.
function commentSpans(text: string): [number, number][] {
  const out: [number, number][] = [];
  const walk = (t: unknown): void => {
    if (Array.isArray(t)) return void t.forEach(walk);
    if (!isObj(t)) return;
    if (t["type"] === "comment" && typeof t["offset"] === "number" && typeof t["source"] === "string") out.push([t["offset"], t["offset"] + t["source"].length]);
    for (const v of Object.values(t)) if (typeof v === "object") walk(v);
  };
  for (const tok of new Parser().parse(text)) walk(tok);
  return out.sort((a, b) => a[0] - b[0]);
}

// The schema node a `$ref` names, with the referring node's own words (title, description) over the definition's.
export function resolve(s: unknown, defs: Sch): Sch | undefined {
  if (!isObj(s)) return undefined;
  const ref = s["$ref"];
  if (typeof ref !== "string") return s;
  if (!ref.startsWith("#/$defs/")) return undefined;
  const name = ref.slice("#/$defs/".length);
  const def = Object.hasOwn(defs, name) ? defs[name] : undefined;
  if (!isObj(def)) return undefined;
  const { $ref: _, ...own } = s;
  return { ...def, ...own };
}

const strOf = (n: unknown, k: string): string | undefined => (isObj(n) && typeof n[k] === "string" ? n[k] : undefined);
const tagOf = (n: unknown) => strOf(n, "tag");
const anchorOf = (n: unknown) => strOf(n, "anchor");
// Where a node sits in the text: its start and the end of its value.
const spanOf = (n: unknown): readonly [number, number] | undefined => {
  const r = isObj(n) ? n["range"] : undefined;
  return Array.isArray(r) && typeof r[0] === "number" && typeof r[1] === "number" ? [r[0], r[1]] : undefined;
};

// Whole lines from the start of the line that holds `start` to the end of the line that holds the last character before `end`,
// without the comments: a comment line goes, and a trailing comment goes with the blank space before it. The default view hides
// comments (docs/spec/configuration-editing.md section 5), and the text shown on request keeps them.
// A block scalar ends where its own extent ends: the blank lines a keep-chomped one ("|+") holds are part of its value.
function linesOf(ctx: Ctx, start: number, end: number, exact = false): string {
  const { text } = ctx;
  const from = text.lastIndexOf("\n", start - 1) + 1;
  let to = text.charAt(end - 1) === "\n" ? end - 1 : end;
  if (!exact) {
    let e = end;
    while (e > start && /\s/.test(text.charAt(e - 1))) e--;
    const nl = text.indexOf("\n", e);
    to = nl < 0 ? text.length : nl;
  }
  const out: string[] = [];
  let at = from;
  for (const line of text.slice(from, to).split("\n")) {
    const cut = ctx.comments.find(([a]) => a >= at && a <= at + line.length);
    if (cut === undefined) out.push(line);
    else if (text.slice(at, cut[0]).trim() !== "") out.push(text.slice(at, cut[0]).trimEnd());
    at += line.length + 1;
  }
  return out.join("\n");
}

const isBlockScalar = (n: unknown): boolean => isScalar(n) && (n.type === "BLOCK_LITERAL" || n.type === "BLOCK_FOLDED");

// An anchor, an alias or a tag other than the reference tag: not shown as a field, shown raw. The reference tag is a scalar's
// alone: on a map or a list it would turn the node's own content into ordinary values, so there it is shown raw too.
const marked = (n: unknown): boolean => isAlias(n) || anchorOf(n) !== undefined || (tagOf(n) !== undefined && !(tagOf(n) === REF && isScalar(n)));

const keyOf = (k: unknown): string | undefined => (isScalar(k) && typeof k.value === "string" && anchorOf(k) === undefined && tagOf(k) === undefined ? k.value : undefined);

const hasProperties = (s: Sch | undefined): s is Sch => s !== undefined && isObj(s["properties"]) && Object.keys(s["properties"]).length > 0;

// The edit of a scalar the form may change, or undefined: its spelling must be the one an edit writes for its value, so that an edit
// and its undo return the original bytes (config-edit.ts).
function editOf(ctx: Ctx, s: Sch, node: Scalar): Edit | undefined {
  const r = spanOf(node);
  const style = styleOf(node.type);
  const v: unknown = node.value;
  if (r === undefined || style === undefined) return undefined;
  const kind: EditKind | undefined = typeof v === "string" ? "string" : typeof v === "number" ? "integer" : typeof v === "boolean" ? "boolean" : undefined;
  if (kind === undefined) return undefined;
  const source = ctx.text.slice(r[0], r[1]);
  if (encodeScalar(v as Value, kind, style) !== source) return undefined;
  const choices = Array.isArray(s["enum"]) ? (s["enum"] as Value[]).filter((c) => typeof c === typeof v) : undefined;
  return { range: r, source, kind, style, ...(choices !== undefined && { choices }) };
}

const listedAt = (ctx: Ctx, at: readonly string[]): boolean => ctx.edits !== undefined && ctx.def !== undefined && at.length > 0 && ctx.edits.secrets.secretAt(ctx.def, at) !== null;
const markedAt = (ctx: Ctx, at: readonly string[]): boolean => ctx.edits !== undefined && covers(ctx.edits.marks ?? [], markPath(ctx.doc, at));
const secretAt = (ctx: Ctx, at: readonly string[]): boolean => listedAt(ctx, at) || markedAt(ctx, at);

const keyText = (k: unknown): string => (isScalar(k) ? (k.source ?? String(k.value)) : "?");

// Whether the raw lines of a node would print a secret or a marked value: the node or any node under it is one. An alias is not
// followed, since its lines print its name only. A merge key puts the keys under it into its own map, where no path of the list
// places them, so a map that holds one counts as holding a secret.
function holdsSecret(ctx: Ctx, at: readonly string[], node: unknown): boolean {
  if (ctx.edits === undefined) return false;
  if (secretAt(ctx, at)) return true;
  if (isMap(node)) return node.items.some((p) => keyText(p.key) === "<<" || holdsSecret(ctx, [...at, keyText(p.key)], p.value));
  if (isSeq(node)) return node.items.some((n, i) => holdsSecret(ctx, [...at, String(i)], n));
  return false;
}

const isReference = (n: unknown): n is Scalar<string> => isScalar(n) && tagOf(n) === REF && typeof n.value === "string" && n.value !== "";

function secretNode(ctx: Ctx, s: Sch, node: unknown, at: readonly string[]): SecretNode {
  const reference = isReference(node) ? node.value : undefined;
  const type = s["type"] === "integer" || s["type"] === "boolean" ? s["type"] : "string";
  const r = isScalar(node) ? spanOf(node) : undefined;
  const source = r === undefined ? "" : ctx.text.slice(r[0], r[1]);
  // A reference is rewritten where only its name is spelled; a plain value where it carries no tag.
  const writable = r !== undefined && source !== "" && !source.includes("\n") && !isBlockScalar(node) && (reference === undefined ? tagOf(node) === undefined : source === reference);
  const holds = reference !== undefined ? "reference" : isScalar(node) && node.value !== null && node.value !== "" ? "plain" : "other";
  return {
    kind: "secret", listed: listedAt(ctx, at), marked: markedAt(ctx, at), mark: markPath(ctx.doc, at), holds, type,
    ...(reference !== undefined && { reference }),
    ...(writable && { at: { range: r, source, tagged: reference !== undefined } }),
  };
}

function scalar(ctx: Ctx, s: Sch, node: unknown, at: readonly string[]): Node | null {
  if (!isScalar(node)) return null;
  const v = node.value;
  const type = s["type"];
  const fits =
    type === "string" ? typeof v === "string"
    : type === "integer" ? typeof v === "number" && Number.isInteger(v)
    : type === "boolean" ? typeof v === "boolean"
    : type === undefined && Array.isArray(s["enum"]) && (typeof v === "string" || typeof v === "number" || typeof v === "boolean");
  if (!fits || (Array.isArray(s["enum"]) && !s["enum"].includes(v))) return null;
  if (!ctx.edits) return { kind: "text", text: String(v) };
  // A setting the schema allows one value for (`version`, `apiVersion`, `kind`) names what the document is: shown, never changed.
  if (Array.isArray(s["enum"]) && s["enum"].length <= 1) return { kind: "text", text: String(v) };
  const edit = editOf(ctx, s, node);
  return edit === undefined ? null : { kind: "text", text: String(v), edit, mark: markPath(ctx.doc, at) };
}

// The node a schema places at a YAML node, or null where the view cannot show it as a field. A list or map shows
// whole or not at all, so that no row is dropped and none is reordered.
function walk(ctx: Ctx, sch: unknown, node: unknown, depth: number, at: readonly string[]): Node | null {
  const s = resolve(sch, ctx.defs);
  if (depth > MAX_DEPTH || s === undefined || node === null || node === undefined) return null;
  // Before anything reads the value. A reference a mark alone takes in stays a reference: it shows its name, as ever.
  if (listedAt(ctx, at) || (markedAt(ctx, at) && !isReference(node))) return marked(node) ? null : secretNode(ctx, s, node, at);
  if (isScalar(node) && tagOf(node) === REF && anchorOf(node) === undefined) {
    return typeof node.value === "string" && node.value !== "" ? { kind: "ref", name: node.value } : null;
  }
  if (marked(node)) return null;
  for (const alt of ["oneOf", "anyOf"] as const) {
    const branches = s[alt];
    if (Array.isArray(branches)) {
      for (const b of branches) {
        const got = walk(ctx, b, node, depth + 1, at);
        if (got !== null) return got;
      }
      return null;
    }
  }
  switch (s["type"]) {
    case "array": {
      if (!isSeq(node)) return null;
      const rows: Node[] = [];
      const starts: number[] = [];
      for (const [i, item] of node.items.entries()) {
        const got = walk(ctx, s["items"], item, depth + 1, [...at, String(i)]);
        const from = spanOf(item);
        if (got === null || (ctx.edits && from === undefined)) return null;
        rows.push(got);
        starts.push(from?.[0] ?? -1);
      }
      const add = targetOf(ctx, node, at, () => {
        const item = offerAt(ctx, s["items"], [...at, String(node.items.length)], depth + 1);
        return item === undefined ? undefined : { kind: "list", item };
      });
      return { kind: "list", rows, ...(ctx.edits && { edit: { address: { doc: ctx.doc, path: at }, starts } }), ...(add && { add }) };
    }
    case "object": {
      if (!isMap(node)) return null;
      if (hasProperties(s)) {
        const fields = fieldsOf(ctx, s, node, "", null, depth + 1, at);
        if (fields === null) return null;
        const add = objectTarget(ctx, s, node, at, depth);
        return { kind: "object", fields, ...(add && { add }) };
      }
      const values = valuesOf(s);
      if (values === undefined) return null;
      const rows: { key: string; node: Node }[] = [];
      const starts: number[] = [];
      for (const pair of node.items) {
        const key = keyOf(pair.key);
        // A `$patch` directive is never a row of the map it sits in.
        const got = key === undefined || key === "$patch" ? null : walk(ctx, values, pair.value, depth + 1, [...at, key]);
        const from = spanOf(pair.key);
        if (key === undefined || got === null || (ctx.edits && from === undefined)) return null;
        rows.push({ key, node: got });
        starts.push(from?.[0] ?? -1);
      }
      const add = targetOf(ctx, node, at, () =>
        offerAt(ctx, values, [...at, ""], depth + 1) === undefined ? undefined : { kind: "map", entry: (key) => offerAt(ctx, values, [...at, key], depth + 1) },
      );
      return { kind: "map", rows, ...(ctx.edits && { edit: { address: { doc: ctx.doc, path: at }, starts } }), ...(add && { add }) };
    }
    default:
      return scalar(ctx, s, node, at);
  }
}

/**
 * A description of the schema as text. Talos's generator wrote the two characters backslash and `n` at each line break of some
 * descriptions (22 of the 896 of v1.14, among them each document kind's), and a real break everywhere else; both read as a line break.
 */
export const schemaText = (description: string): string => description.replace(/\\n/g, "\n").trim();
/** The first line that holds anything: a description's first sentence, for a list that gives each item one line. */
export const firstLine = (text: string): string => text.split("\n").map((l) => l.trim()).find((l) => l !== "") ?? "";

// The schema's description of a property: the referring node's own, else the definition's.
export const helpOf = (prop: unknown, resolved: Sch | undefined): string | undefined => {
  const d = strOf(prop, "description") ?? strOf(resolved, "description");
  return d === undefined ? undefined : schemaText(d);
};

// The schema of a map's values.
export const valuesOf = (s: Sch): Sch | undefined => {
  const v = isObj(s["additionalProperties"]) ? s["additionalProperties"] : isObj(s["patternProperties"]) ? Object.values(s["patternProperties"])[0] : undefined;
  return isObj(v) ? v : undefined;
};

// A setting that names what a document is, or that the schema allows one value for, is never added: it can change which kind,
// and so which secret list, the document is read with.
const NAMING = ["apiVersion", "kind", "version"];

// What can be added at `at`, a path that is not in the text yet. The secret list is asked first, for every path on the way down,
// so no value box is ever offered at or below a path it names. A choice between types is not offered: its value is typed as text.
function offerAt(ctx: Ctx, sch: unknown, at: readonly string[], depth: number): Offer | undefined {
  const s = resolve(sch, ctx.defs);
  if (depth > MAX_DEPTH || s === undefined) return undefined;
  const type = s["type"];
  const plain = type === "integer" || type === "boolean" ? type : "string";
  if (listedAt(ctx, at)) return { kind: "secret", type: plain };
  if (s["oneOf"] !== undefined || s["anyOf"] !== undefined) return undefined;
  const choices = Array.isArray(s["enum"]) ? (s["enum"] as Value[]) : undefined;
  if (choices !== undefined && choices.length <= 1) return undefined;
  if (type === "array") {
    const item = offerAt(ctx, s["items"], [...at, "0"], depth + 1);
    return item === undefined ? undefined : { kind: "list", item };
  }
  if (type === "object") {
    if (hasProperties(s)) {
      const settings = settingsOf(ctx, s, at, [], depth);
      return settings.length === 0 ? undefined : { kind: "object", settings };
    }
    const values = valuesOf(s);
    if (values === undefined || offerAt(ctx, values, [...at, ""], depth + 1) === undefined) return undefined;
    return { kind: "map", entry: (key) => offerAt(ctx, values, [...at, key], depth + 1) };
  }
  if (type === "string" || type === "integer" || type === "boolean") return { kind: "value", type, ...(choices !== undefined && { choices }) };
  const first = choices?.[0];
  if (type !== undefined || first === undefined) return undefined;
  return { kind: "value", type: typeof first === "number" ? "integer" : typeof first === "boolean" ? "boolean" : "string", choices: choices! };
}

// The settings of an object that its map does not hold, in the schema's order.
function settingsOf(ctx: Ctx, s: Sch, at: readonly string[], present: readonly string[], depth: number): Setting[] {
  const props = isObj(s["properties"]) ? s["properties"] : {};
  const out: Setting[] = [];
  for (const [name, prop] of Object.entries(props)) {
    if (present.includes(name) || NAMING.includes(name) || RESERVED_KEYS.includes(name)) continue;
    const offer = offerAt(ctx, prop, [...at, name], depth + 1);
    if (offer !== undefined) out.push({ name, help: helpOf(prop, resolve(prop, ctx.defs)), offer });
  }
  return out;
}

// The add target of a node of the text, or undefined: not the editable view, nothing to offer, or a map whose merge key or patch
// directive means its own keys do not name what it holds.
function targetOf(ctx: Ctx, node: unknown, at: readonly string[], offer: (keys: readonly string[]) => AddTarget["offer"] | undefined): AddTarget | undefined {
  const items = isObj(node) ? node["items"] : undefined;
  if (ctx.edits === undefined || !Array.isArray(items)) return undefined;
  const keys = isMap(node) ? node.items.map((p) => keyText(p.key)) : [];
  if (keys.some((k) => RESERVED_KEYS.includes(k))) return undefined;
  const what = offer(keys);
  return what === undefined ? undefined : { address: { doc: ctx.doc, path: at }, reads: (text) => text === ctx.text, size: items.length, keys, offer: what };
}

const objectTarget = (ctx: Ctx, s: Sch, node: unknown, at: readonly string[], depth: number): AddTarget | undefined =>
  targetOf(ctx, node, at, (keys) => {
    const settings = settingsOf(ctx, s, at, keys, depth);
    return settings.length === 0 ? undefined : { kind: "object", settings };
  });

// The fields of a map the schema describes with `properties`, in document order. A pair the view cannot show goes
// to `sink` as its raw lines, with its path; an object the schema describes nests its own pairs into the same sink.
// With no sink (a row of a list or map) the whole object cannot be shown, and the caller keeps it raw.
//
// A flow map (`{a: 1, b: 2}`) has its pairs on shared lines, so raw rows of single pairs would show their neighbours
// twice: one pair it cannot show makes the whole flow map one raw row of its parent, and what it had added to `sink` is taken back.
function fieldsOf(ctx: Ctx, s: Sch, node: Pairs & { readonly flow?: boolean }, path: string, sink: Other[] | null, depth: number, at: readonly string[]): Field[] | null {
  const props = isObj(s["properties"]) ? s["properties"] : {};
  const fields: Field[] = [];
  const kept = sink?.length ?? 0;
  for (const pair of node.items) {
    const key = keyOf(pair.key);
    const prop = key !== undefined && Object.hasOwn(props, key) ? props[key] : undefined;
    const resolved = resolve(prop, ctx.defs);
    let got: Node | null = null;
    if (prop !== undefined) {
      const nests = sink !== null && depth < MAX_DEPTH && resolved?.["type"] === "object" && hasProperties(resolved) && isMap(pair.value) && !marked(pair.value) && !secretAt(ctx, [...at, key!]);
      if (nests) {
        const inner = fieldsOf(ctx, resolved, pair.value, `${path}${key}/`, sink, depth + 1, [...at, key!]);
        const add = inner === null ? undefined : objectTarget(ctx, resolved, pair.value, [...at, key!], depth + 1);
        got = inner === null ? null : { kind: "object", fields: inner, ...(add && { add }) };
      } else {
        got = walk(ctx, prop, pair.value, depth + 1, [...at, key!]);
      }
    }
    if (key !== undefined && got !== null) {
      fields.push({ name: key, help: helpOf(prop, resolved), node: got });
      continue;
    }
    if (sink === null) return null;
    if (node.flow === true) {
      sink.length = kept;
      return null;
    }
    const from = spanOf(pair.key);
    const to = spanOf(pair.value) ?? from;
    if (from === undefined || to === undefined) continue;
    // A key that is not a plain string names no path: the whole map is asked then.
    // A merge key's own row is never printed (see holdsSecret).
    const hidden = key === undefined ? holdsSecret(ctx, at, node) : (ctx.edits !== undefined && key === "<<") || holdsSecret(ctx, [...at, key], pair.value);
    const row: Other = hidden ? { path: `${path}${key ?? "?"}`, lines: "", hidden: true } : { path: `${path}${key ?? "?"}`, lines: linesOf(ctx, from[0], to[1], isBlockScalar(pair.value)) };
    // A key that is a list or a map is written as no token, so no path may reach its row.
    if (isScalar(pair.key)) rowAt.set(row, [...at, keyText(pair.key)]);
    sink.push(row);
  }
  return fields;
}

// A document's apiVersion and kind as placing reads them: a key that is present is a key, with its scalar value or none.
function head(node: Pairs): { apiVersion?: unknown; kind?: unknown } {
  const h: { apiVersion?: unknown; kind?: unknown } = {};
  for (const pair of node.items) {
    const k = keyOf(pair.key);
    if (k === "apiVersion" || k === "kind") h[k] = isScalar(pair.value) ? pair.value.value : undefined;
  }
  return h;
}

function docView(ctx: Ctx, s: FormSchema, d: Document.Parsed, n: number): DocView | undefined {
  const c = d.contents;
  if (c === null) return undefined;
  // The document as raw lines. They start at the first line before the content that is not blank, a comment or the bare `---`
  // marker, because an anchor or a tag of the document's own map sits before the range of the map itself.
  const whole = (at: Ctx = ctx): DocView => {
    const r = spanOf(c);
    const doc = spanOf(d);
    if (r === undefined) return { heading: `Document ${n}`, fields: [], other: [] };
    let start = r[0];
    if (doc !== undefined && doc[0] < r[0]) {
      let at = doc[0];
      for (const line of ctx.text.slice(doc[0], r[0]).split("\n")) {
        const t = line.trim();
        if (t !== "" && t !== "---" && !t.startsWith("#")) {
          start = at;
          break;
        }
        at += line.length + 1;
      }
    }
    const row: Other = holdsSecret(at, [], c) ? { path: "document", lines: "", hidden: true } : { path: "document", lines: linesOf(ctx, start, r[1]) };
    rowAt.set(row, []);
    return { heading: `Document ${n}`, fields: [], other: [row] };
  };
  if (!isMap(c)) return whole();
  const h = head(c);
  const placed = placeDocument(s, h);
  const def = placed.form && Object.hasOwn(ctx.defs, placed.def) ? ctx.defs[placed.def] : undefined;
  if (!placed.form || !isObj(def)) return whole();
  const legacy = placed.def === legacyDef && !Object.hasOwn(h, "apiVersion") && !Object.hasOwn(h, "kind");
  const heading = legacy ? `Document ${n}: v1alpha1 configuration` : `Document ${n}: ${String(h.kind)}`;
  const coverage = ctx.edits?.secrets.coverage(placed.def);
  // No list for the kind: no field and no line of it, so that no value box can hold a secret nobody could name.
  if (coverage === "unfilled" || coverage === "unknown") return { heading, fields: [], other: [], list: "none" };
  const here: Ctx = { ...ctx, def: placed.def };
  // A root with an anchor or a tag shows raw, and is still of its kind: its row is asked with that kind.
  if (marked(c)) return whole(here);
  const other: Other[] = [];
  const fields = fieldsOf(here, def, c, "", other, 1, []);
  if (fields === null) return whole(here);
  const add = objectTarget(here, def, c, [], 1);
  return { heading, fields, other, ...(coverage === "partial" && { list: "partial" as const }), ...(add && { add }) };
}

/**
 * Where a kind of new document is written: by the form (`form`), or in the text editor, and why. `free-form`: a required field the
 * form has no way to write (an object with no described settings); `no-list`: the contract's secret list cannot say which fields of
 * the kind hold a secret, so no value box is offered; `shared-secret`: a required field is a secret, and a shared fragment holds none.
 * `names` are the fields behind the reason.
 */
export type KindRoute = { readonly form: true } | { readonly form: false; readonly why: "free-form" | "nested" | "no-list" | "shared-secret"; readonly names: readonly string[] };

// Whether a field's own schema (or its rows') has required settings of its own: the one-setting control of an add cannot collect them, so
// a document that requires such a field is not written by the form.
function needsMore(ctx: Ctx, sch: unknown, depth: number): boolean {
  const s = resolve(sch, ctx.defs);
  if (s === undefined || depth > MAX_DEPTH) return false;
  if (s["type"] === "array") return needsMore(ctx, s["items"], depth + 1);
  if (s["type"] !== "object") return false;
  // A field's own required settings all count, `version` and `kind` included: the exemption of the naming settings is the document root's.
  if (hasProperties(s)) return Array.isArray(s["required"]) && s["required"].length > 0;
  const values = valuesOf(s);
  return values !== undefined && needsMore(ctx, values, depth + 1);
}

// Whether what an offer leads to holds a secret field anywhere below it.
// A map's values are asked for one key: the list names a map's secret by `*`, which any key matches.
function holdsSecretOffer(o: Offer): boolean {
  if (o.kind === "secret") return true;
  if (o.kind === "object") return o.settings.some((s) => holdsSecretOffer(s.offer));
  if (o.kind === "list") return holdsSecretOffer(o.item);
  if (o.kind === "map") {
    const value = o.entry("key");
    return value !== undefined && holdsSecretOffer(value);
  }
  return false;
}

/**
 * One document kind a new fragment can start with (ginsys/bronzeward#1359): the kind's name and the first line of its description,
 * the `apiVersion` and `kind` that name it (`null` for the legacy document), the fields it requires in the schema's order, each as
 * what it takes. The legacy document requires nothing, and `start` offers the settings to begin it with: a document holds at
 * least one line.
 */
export type KindChoice = {
  readonly def: string;
  readonly name: string;
  readonly line: string;
  readonly head: { readonly apiVersion: string; readonly kind: string } | null;
  readonly required: readonly Setting[];
  readonly start?: Extract<Offer, { kind: "object" }>;
  readonly route: KindRoute;
};

/** The legacy document's name in a list, as its heading in the form calls it. */
export const LEGACY_NAME = "v1alpha1 configuration";

/** The heading of a kind whose package no group names, so a later Talos version's new package is listed and never lost. */
export const OTHER_KINDS = "Other kinds";
/**
 * The chooser's groups (ginsys/bronzeward#1543), in the order shown, each with the schema packages it holds. A kind's `def` is
 * `<package>.<Name>`, the package Talos itself puts it in, so no kind is placed by hand.
 */
const GROUP_PACKAGES: readonly (readonly [string, readonly string[]])[] = [
  ["Network", ["network"]],
  ["Kubernetes", ["k8s"]],
  ["etcd", ["etcd"]],
  ["Disks and volumes", ["block", "storage"]],
  ["System and runtime", ["runtime", "hardware", "extensions", "security", "container"]],
  ["Virtual machines", ["hypervisor"]],
  ["Images and registries", ["cri"]],
  ["Discovery and SideroLink", ["cluster", "siderolink"]],
  ["The whole configuration, old form", ["v1alpha1"]],
];
export const KIND_GROUPS: readonly string[] = [...GROUP_PACKAGES.map(([title]) => title), OTHER_KINDS];
/** The group a kind stands in, from the package its `def` names. */
export function kindGroup(def: string): string {
  const pkg = def.split(".")[0] ?? "";
  return GROUP_PACKAGES.find(([, packages]) => packages.includes(pkg))?.[0] ?? OTHER_KINDS;
}

// The server takes no InlineDataVolumeConfig (compilation.md §2.3 step 2): its file names can be secret.
const REFUSED_DEF = "block.InlineDataVolumeConfigV1Alpha1";

/**
 * Every document kind of the schema's top-level choice that the server takes, in the schema's order, whatever it takes to write: a
 * kind the form cannot write stays in the list, with the reason (`route`), so the list is the schema's and not the form's. What a required field takes is
 * decided by `offerAt` from its whole path, as for an add, so a listed secret takes a reference only and nothing is offered below it.
 */
export function documentKinds(schema: FormSchema, secrets: SecretFields, shared: boolean): KindChoice[] {
  const defs = schema.schema.$defs as unknown as Sch;
  const offered = schema.schema.oneOf.map(({ $ref }) => $ref.replace(/^#\/\$defs\//, "")).filter((def) => def !== REFUSED_DEF);
  return offered.map((def): KindChoice => {
    const s: Sch = isObj(defs[def]) ? defs[def] : {};
    const props = isObj(s["properties"]) ? s["properties"] : {};
    const one = (p: string, v: string) => (isObj(props[p]) && Array.isArray(props[p]["enum"]) && typeof props[p]["enum"][0] === "string" ? (props[p]["enum"][0] as string) : v);
    const legacy = def === legacyDef;
    const kind = legacy ? "" : one("kind", "");
    const line = firstLine(schemaText(strOf(s, "description") ?? ""));
    const base = { def, name: legacy ? LEGACY_NAME : kind || def, line: line === "" ? def : line };
    const ctx: Ctx = { text: "", defs, comments: [], edits: { secrets }, doc: 0, def };
    const coverage = secrets.coverage(def);
    if (!legacy && kind === "") return { ...base, head: null, required: [], route: { form: false, why: "no-list", names: [] } };
    const head = legacy ? null : { apiVersion: one("apiVersion", "v1alpha1"), kind };
    if (coverage === "unfilled" || coverage === "unknown") return { ...base, head, required: [], route: { form: false, why: "no-list", names: [] } };
    const need = Array.isArray(s["required"]) ? s["required"] : [];
    const required: Setting[] = [];
    const free: string[] = [];
    const nested: string[] = [];
    const secret: string[] = [];
    for (const name of Object.keys(props)) {
      if (!need.includes(name) || NAMING.includes(name)) continue;
      const offer = offerAt(ctx, props[name], [name], 1);
      if (offer === undefined) free.push(name);
      else {
        if (needsMore(ctx, props[name], 1)) nested.push(name);
        if (shared && holdsSecretOffer(offer)) secret.push(name);
        required.push({ name, help: helpOf(props[name], resolve(props[name], defs)), offer });
      }
    }
    const route: KindRoute =
      free.length > 0 ? { form: false, why: "free-form", names: free }
      : nested.length > 0 ? { form: false, why: "nested", names: nested }
      : secret.length > 0 ? { form: false, why: "shared-secret", names: secret }
      : { form: true };
    const settings = legacy ? settingsOf(ctx, s, [], [], 1) : [];
    return { ...base, head, required, ...(legacy && settings.length > 0 && { start: { kind: "object" as const, settings } }), route };
  });
}

/**
 * For a setting of a document of `kind` ("" is the legacy document), reached by the names of `path`: the kind's definition
 * and the schema's description of the setting. Both are undefined where the schema does not describe them.
 */
export function settingHelp(schema: FormSchema, kind: string, path: readonly string[]): { def: string | undefined; help: string | undefined } {
  const { def, prop, defs } = propAt(schema, kind, path);
  return { def, help: path.length === 0 ? undefined : helpOf(prop, resolve(prop, defs)) };
}

// The kind's definition and the schema of the setting at `path` in it.
function propAt(schema: FormSchema, kind: string, path: readonly string[]): { def: string | undefined; prop: unknown; defs: Sch } {
  const defs = schema.schema.$defs as unknown as Sch;
  const def = kind === "" ? legacyDef : schema.schema.oneOf.map(({ $ref }) => $ref.replace(/^#\/\$defs\//, ""))
    .find((name) => schema.schema.$defs[name]?.properties?.["kind"]?.enum?.includes(kind));
  let prop: unknown = def === undefined ? undefined : defs[def];
  for (const name of path) {
    const s = resolve(prop, defs);
    const props = s?.["properties"];
    prop = s === undefined ? undefined
      : isObj(props) && Object.hasOwn(props, name) ? props[name]
      : s["type"] === "array" ? s["items"] : valuesOf(s);
  }
  return { def, prop, defs };
}

export type PlainType = { readonly type: "string" | "integer" | "boolean"; readonly choices?: readonly Value[] };
export type Takes = PlainType | { readonly type: "list"; readonly item: PlainType };

const branch = (s: Sch | undefined, type: string): boolean => Array.isArray(s?.["oneOf"]) && s["oneOf"].some((o) => isObj(o) && o["type"] === type);

const either = (s: Sch | undefined): boolean => branch(s, "string") && branch(s, "integer");

const scalarOf = (s: Sch | undefined): PlainType | undefined => {
  // One text or a list of texts takes a text here; a list that stands there is read as it is.
  if (branch(s, "string") && !either(s)) return { type: "string" };
  if (s === undefined || s["oneOf"] !== undefined || s["anyOf"] !== undefined) return undefined;
  const type = s["type"];
  const choices = Array.isArray(s["enum"]) && s["enum"].length > 1 ? (s["enum"] as Value[]) : undefined;
  return type === "string" || type === "integer" || type === "boolean" ? { type, ...(choices !== undefined && { choices }) } : undefined;
};

/**
 * What the setting at `path` of a document of `kind` takes, where the schema says it is a plain value or a list of them.
 * "yaml" where it says a number or a text, such as a port or a range of ports: only YAML keeps the two apart, whatever
 * stands there.
 */
export function takesAt(schema: FormSchema, kind: string, path: readonly string[]): Takes | "yaml" | undefined {
  const { prop, defs } = propAt(schema, kind, path);
  const s = path.length === 0 ? undefined : resolve(prop, defs);
  const items = s?.["type"] === "array" ? resolve(s["items"], defs) : undefined;
  if (either(s) || either(items)) return "yaml";
  if (s?.["type"] !== "array") return scalarOf(s);
  const item = scalarOf(items);
  return item === undefined ? undefined : { type: "list", item };
}

/**
 * The text as fields, or its first parse error. `schema` is the schema of the cluster's contract (`schemaFor`). A
 * stream is a list of documents, each placed by its own `apiVersion` and `kind`.
 */
export function buildConfigView(text: string, schema: FormSchema, options: { readonly edits?: Editable } = {}): ConfigView {
  const parsed = parseAllDocuments(text);
  for (const d of parsed) {
    const e = d.errors[0];
    if (e !== undefined) return { ok: false, code: e.code, line: e.linePos?.[0].line };
  }
  const edits = options.edits;
  const ctx: Ctx = { text, defs: schema.schema.$defs as unknown as Sch, comments: commentSpans(text), edits, doc: 0 };
  const docs: DocView[] = [];
  // A document with no content is not shown, so a document's place in the stream is not its place in `docs`.
  const byIndex = new Map<number, DocView>();
  parsed.forEach((d, i) => {
    const v = docView({ ...ctx, doc: i }, schema, d, i + 1);
    if (v === undefined) return;
    docs.push(v);
    byIndex.set(i, v);
  });
  if (edits === undefined) return { ok: true, docs };
  // The kind of each document by its place in the stream, for the paths of the list before Save.
  const kinds = parsed.map((d) => {
    const placed = isMap(d.contents) ? placeDocument(schema, head(d.contents)) : undefined;
    return placed?.form === true ? placed.def : undefined;
  });
  const listed = (mark: string): boolean => {
    const m = /^doc\[(\d+)\]((?:\/[^|]*)?)$/.exec(mark);
    const def = m === null ? undefined : kinds[Number(m[1])];
    return def !== undefined && m![2] !== "" && edits.secrets.secretAt(def, m![2]!.slice(1).split("/").map((t) => t.replace(/~1/g, "/").replace(/~0/g, "~"))) !== null;
  };
  const covered = (mark: string): boolean => {
    const m = /^doc\[(\d+)\]\//.exec(mark);
    const def = m === null ? undefined : kinds[Number(m[1])];
    const reach = def === undefined ? "unknown" : edits.secrets.coverage(def);
    return reach === "complete" || reach === "partial";
  };
  const place = (doc: number, at: readonly string[]): Place | undefined => {
    const view = byIndex.get(doc);
    return view === undefined ? undefined : placeIn(view, at);
  };
  return { ok: true, docs, listed, covered, place };
}

/** Why the view shows no fields: a reason of the schema reader, or that the cluster's contract could not be read. */
export const noFieldsReasons = [...noFormReasons, "contract-unread"] as const;
export type NoFieldsReason = NoFormReason | "contract-unread";

const words: Readonly<Record<NoFieldsReason, string>> = {
  "no-contract": "This cluster has no recorded contract, so there are no fields. The text is shown.",
  "unsupported-contract": "There are no fields for this cluster's contract: the console holds the Talos schema of other versions only. The text is shown.",
  "asset-missing": "The Talos schema of this cluster's contract could not be loaded, so there are no fields. The text is shown.",
  unplaceable: "The Talos schema of this contract does not describe this document, so there are no fields. The text is shown.",
  "contract-unread": "The cluster's contract could not be read, so there are no fields. The text is shown.",
};

/** The one sentence of the raw view when there are no fields; unlike the editor's, it asks for nothing to be edited. */
export const noFieldsWords = (reason: NoFieldsReason): string => words[reason];

/** The one sentence when the text does not parse: the code and the line, never the parser's own message, which quotes the text. */
export const noParseWords = (v: { readonly code: string; readonly line: number | undefined }): string =>
  `The text did not parse as YAML (${v.code}${v.line === undefined ? "" : `, line ${v.line}`}), so there are no fields. The text is shown.`;
