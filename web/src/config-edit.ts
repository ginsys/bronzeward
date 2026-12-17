// Form editing of one single field (docs/spec/configuration-editing.md §4 items 3 and 6; ginsys/bronzeward#1271). An edit replaces
// the text of one scalar, at the place the parser recorded, with the value written in the same spelling, and touches nothing else:
// the bytes before and after the node are unchanged by construction. The tree is never written back, because printing a tree can
// re-indent, re-quote or re-fold text nobody touched.
//
// A scalar is editable only where its source spelling is the one this module would write for its value. An edit and its undo then
// return the original bytes for every node the form can edit, by construction. A scalar that is spelled another way (`0x10`, `True`,
// an escape, a tag, a block or a multi-line scalar) is not a control: it stays an Other settings row and is edited as text.
//
// A spelling is a pure function of the value and of a *class* read from the node, and the two classes spell a value that needs quotes
// differently, so the spelling says which class wrote it. The `plain` class writes plain where it can and single quotes where it
// cannot; the `double` class always writes double quotes. A value that forces quotes, and the edit back, return the bytes the node had
// before, whatever its spelling was. The one cost: a single quoted scalar whose value needed no quotes is not a control (the plain
// class would write it plain), and shows as an Other settings row.

import { isAlias, isMap, isNode, isPair, isScalar, isSeq, Pair, parseAllDocuments, parseDocument, Scalar, visit, YAMLMap, YAMLSeq } from "yaml";

/** What a form value is: a string, a whole number or a yes or no. */
export type Value = string | number | boolean;

export type EditKind = "string" | "integer" | "boolean";
/** The spelling class of a node (see above). */
export type Style = "plain" | "double";

/**
 * One editable scalar: where it sits in the text (`range`, start and end of its value, quotes included), the text it held when the
 * tree was built (`source`), what kind of value it is, its spelling class, and the allowed values where the schema lists them.
 */
export type Edit = {
  readonly range: readonly [number, number];
  readonly source: string;
  readonly kind: EditKind;
  readonly style: Style;
  readonly choices?: readonly Value[];
};

/** The class a parsed scalar is spelled in, or undefined for a block scalar, which an edit never rewrites. */
export const styleOf = (type: unknown): Style | undefined =>
  type === "PLAIN" || type === "QUOTE_SINGLE" ? "plain" : type === "QUOTE_DOUBLE" ? "double" : undefined;

// The text, read back as the one value of a key: true where the parser reads exactly `value` from it.
function readsAs(spelled: string, value: string): boolean {
  const d = parseDocument(`k: ${spelled}`);
  if (d.errors.length > 0 || !isMap(d.contents)) return false;
  const v = d.contents.items[0]?.value;
  return isScalar(v) && v.value === value && v.tag === undefined && v.anchor === undefined;
}

// Plain is allowed for a value that reads back as itself in a block, and that holds no flow indicator, so the same spelling is also
// right inside `{a: b}` and `[a, b]`.
const FLOW = /[,[\]{}]/;
export const plainSafe = (value: string): boolean => !/[\r\n]/.test(value) && !FLOW.test(value) && readsAs(value, value);

// A string in its class. A spelling is returned only after the parser read it back as the same string, so no value is written as
// another type or as another text.
function encodeString(value: string, style: Style): string | undefined {
  if (/[\r\n]/.test(value)) return undefined;
  const spelled = style === "double" ? JSON.stringify(value) : plainSafe(value) ? value : `'${value.replace(/'/g, "''")}'`;
  return readsAs(spelled, value) ? spelled : undefined;
}

/** The text of `value` for a node of this kind and class, or undefined where it cannot be written there. */
export function encodeScalar(value: Value, kind: EditKind, style: Style): string | undefined {
  if (kind === "string") return typeof value === "string" ? encodeString(value, style) : undefined;
  if (kind === "integer") return typeof value === "number" && Number.isSafeInteger(value) ? String(value) : undefined;
  return typeof value === "boolean" ? String(value) : undefined;
}

// The shape of a parsed node as text: every node's kind, anchor, tag and, for a scalar, the type and text of its value, so a value
// read as a boolean, a number or a timestamp is not the string it was meant to be. Aliases are named, never followed, so a recursive
// alias elsewhere in the text cannot loop or throw.
function shape(n: unknown): string {
  if (n === null || n === undefined) return "null";
  if (isAlias(n)) return `*${n.source}`;
  const head = (x: { anchor?: string; tag?: string }) => `${x.anchor ?? ""}|${x.tag ?? ""}`;
  if (isScalar(n)) {
    const v: unknown = n.value;
    return `s(${head(n)}|${v === null ? "null" : v instanceof Date ? "date" : typeof v}|${JSON.stringify(String(v))})`;
  }
  if (isMap(n)) return `m(${head(n)}|${n.items.map((p) => `${shape(p.key)}:${shape(p.value)}`).join(",")})`;
  if (isSeq(n)) return `q(${head(n)}|${n.items.map(shape).join(",")})`;
  return "?";
}

// What the documents of `text` hold, as shapes, once the scalar that starts at `at` holds `value`: the old tree with that one value
// changed.
function expectedAfter(text: string, at: number, value: Value): string | undefined {
  const docs = parseAllDocuments(text);
  let hit = false;
  for (const d of docs) {
    visit(d, {
      Scalar(_key, node) {
        if (node.range?.[0] !== at) return undefined;
        node.value = value;
        hit = true;
        return visit.BREAK;
      },
    });
    if (hit) break;
  }
  return hit ? docs.map((d) => shape(d.contents)).join("\n") : undefined;
}

// ---- Rows of lists and maps (ginsys/bronzeward#1271, build item 4) ----
//
// A row change is a splice of the lines of the rows it touches, never a print of the tree. A move swaps the whole lines of two
// neighbouring rows (each with its own indentation and its trailing comment), so a move and its reverse return the original bytes.
// A remove deletes the whole lines of the row, its own trailing comment with them; the comment lines between rows stay. The
// only row of a block collection leaves an empty `[]` or `{}` on the key's line, never a null. The same check as for a single field
// follows: the new text must parse to the old documents with that one change made to the parsed tree, or nothing is written.

/** Where a list or a map sits: its document of the stream (counted as marks count it) and the keys and indices from its root. */
export type Address = { readonly doc: number; readonly path: readonly string[] };

/**
 * One change of the rows of a list or a map. `at` is the offset where the row it names starts in the text the view read (the start
 * of a list item's value, or of a map pair's key), so a change made against another text is refused.
 */
export type RowChange =
  | (Address & { readonly kind: "move"; readonly from: number; readonly to: number; readonly at: number })
  | (Address & { readonly kind: "remove"; readonly index: number; readonly at: number })
  | (Address & { readonly kind: "removeKey"; readonly key: string; readonly at: number });

type Rows = YAMLSeq | YAMLMap;
// `key`: where the key that holds the collection starts and ends (none for a list inside a list, or a document's own map).
// `inFlow`: a collection above this one is a flow collection.
type Located = { readonly rows: Rows; readonly key: readonly [number, number] | undefined; readonly inFlow: boolean };

const INDEX = /^(0|[1-9]\d*)$/;

// The list or map at `path` of a document.
function locate(contents: unknown, path: readonly string[]): Located | undefined {
  let n: unknown = contents;
  let key: readonly [number, number] | undefined;
  let inFlow = false;
  for (const t of path) {
    if ((isMap(n) || isSeq(n)) && n.flow === true) inFlow = true;
    if (isMap(n)) {
      const pair = n.items.find((p) => isScalar(p.key) && p.key.value === t);
      if (pair === undefined) return undefined;
      const r = isScalar(pair.key) ? pair.key.range : undefined;
      key = r ? [r[0], r[1]] : undefined;
      n = pair.value;
    } else if (isSeq(n) && INDEX.test(t)) {
      n = n.items[Number(t)];
      key = undefined;
    } else return undefined;
  }
  return isSeq(n) || isMap(n) ? { rows: n, key, inFlow } : undefined;
}

// Where a row starts and ends in the text: a list item's value, or a map pair's key to the end of its value.
function span(row: unknown): readonly [number, number] | undefined {
  if (isPair(row)) {
    const k = isScalar(row.key) ? row.key.range : undefined;
    const v = isNode(row.value) ? row.value.range : undefined;
    return k && v ? [k[0], v[1]] : undefined;
  }
  const r = isNode(row) ? row.range : undefined;
  return r ? [r[0], r[1]] : undefined;
}

type Lines = { readonly start: number; readonly end: number };

// The whole lines of a block row: from the start of its first line, which holds only its dash (a list) or its indentation (a map),
// to the end of its last line, before the line break, where only a comment may follow the value.
function lines(text: string, [s, e]: readonly [number, number], list: boolean): Lines | undefined {
  const start = text.lastIndexOf("\n", s - 1) + 1;
  if (!(list ? /^[ \t]*-[ \t]*$/ : /^[ \t]*$/).test(text.slice(start, s))) return undefined;
  let t = e;
  while (t > s && (text.charAt(t - 1) === "\n" || text.charAt(t - 1) === "\r")) t--;
  const nl = text.indexOf("\n", t);
  let end = nl < 0 ? text.length : nl;
  if (end > t && text.charAt(end - 1) === "\r") end--;
  return /^[ \t]*(#.*)?$/.test(text.slice(t, end)) ? { start, end } : undefined;
}

type Splice = readonly [number, number, string];

function spliceOf(text: string, c: RowChange, at: Located): Splice | undefined {
  const { rows } = at;
  const items: readonly unknown[] = rows.items;
  const list = isSeq(rows);
  const spans = items.map(span);
  const index = c.kind === "removeKey" ? items.findIndex((p) => isPair(p) && isScalar(p.key) && p.key.value === c.key) : c.kind === "remove" ? c.index : c.from;
  const mine = spans[index];
  if (mine === undefined || mine[0] !== c.at) return undefined;
  // A comment inside a flow collection can sit after an item or its separator, which belongs to no whole line of a row: such a
  // collection is left to the text, so no comment is left behind on another row.
  if (rows.flow === true && (!rows.range || text.slice(rows.range[0], rows.range[1]).includes("#"))) return undefined;
  if (c.kind === "move") {
    const lo = Math.min(c.from, c.to);
    const a = spans[lo];
    const b = spans[lo + 1];
    if (!list || Math.abs(c.from - c.to) !== 1 || a === undefined || b === undefined) return undefined;
    const [x, y] = rows.flow === true ? [{ start: a[0], end: a[1] }, { start: b[0], end: b[1] }] : [lines(text, a, true), lines(text, b, true)];
    if (x === undefined || y === undefined) return undefined;
    return [x.start, y.end, text.slice(y.start, y.end) + text.slice(x.end, y.start) + text.slice(x.start, x.end)];
  }
  if (index < 0 || index >= items.length) return undefined;
  if (rows.flow === true) {
    const n = items.length;
    const [from, to] = n === 1 ? mine : index < n - 1 ? [mine[0], spans[index + 1]![0]] : [spans[index - 1]![1], mine[1]];
    return [from, to, ""];
  }
  const row = lines(text, mine, list);
  if (row === undefined) return undefined;
  if (items.length === 1) {
    // The only row: the key's line keeps the key and says the collection is empty.
    if (at.key === undefined) return undefined;
    const m = /^[ \t]*:[ \t]*\r?\n$/.exec(text.slice(at.key[1], row.start));
    return m === null ? undefined : [at.key[1] + m[0].indexOf(":") + 1, row.end, list ? " []" : " {}"];
  }
  if (row.end < text.length) return [row.start, text.charAt(row.end) === "\r" ? row.end + 2 : row.end + 1, ""];
  // The last row of a text with no final line break takes the line break before it.
  if (row.start === 0) return undefined;
  return [text.charAt(row.start - 2) === "\r" ? row.start - 2 : row.start - 1, row.end, ""];
}

// What the documents of `text` are once `c` is made to the parsed tree: the new text must read as this.
function expectedRows(text: string, c: RowChange): string | undefined {
  const docs = parseAllDocuments(text);
  const at = locate(docs[c.doc]?.contents, c.path);
  if (at === undefined) return undefined;
  const items = at.rows.items as unknown[];
  if (c.kind === "move") [items[c.from], items[c.to]] = [items[c.to], items[c.from]];
  else items.splice(c.kind === "remove" ? c.index : items.findIndex((p) => isPair(p) && isScalar(p.key) && p.key.value === c.key), 1);
  return docs.map((d) => shape(d.contents)).join("\n");
}

/**
 * `text` with the change made to its rows, or undefined where nothing should be written: the text is not the one the view read, the
 * rows are not laid out in lines the splice can take whole, or the result would not be the same documents with that one change. A
 * failure of the check is a refusal, never an exception.
 */
export function applyRowChange(text: string, c: RowChange): string | undefined {
  try {
    const docs = parseAllDocuments(text);
    if (!docs.every((d) => d.errors.length === 0)) return undefined;
    const at = locate(docs[c.doc]?.contents, c.path);
    if (at === undefined) return undefined;
    const cut = spliceOf(text, c, at);
    if (cut === undefined) return undefined;
    const next = text.slice(0, cut[0]) + cut[2] + text.slice(cut[1]);
    const now = parseAllDocuments(next);
    if (!now.every((d) => d.errors.length === 0)) return undefined;
    return expectedRows(text, c) === now.map((d) => shape(d.contents)).join("\n") ? next : undefined;
  } catch {
    return undefined;
  }
}

// ---- A new row, key or setting (ginsys/bronzeward#1271, build item 4b) ----
//
// An add inserts the lines of one new list item or map pair beside its siblings: after the last row of a block collection, or behind
// the last item of a flow one. A list takes its new row at the end only, so no row is renumbered. The new item or pair is whole when
// it is written: it ends in one value or reference, with whatever new objects, maps or lists lead to it, so no empty or placeholder
// node reaches the text. An empty `[]` or `{}` that ends its key's line is opened into block lines, which is what a remove of the
// only row writes back; any other empty collection is filled where it stands. The same check follows: the new text must parse to the
// old documents with exactly that node added.

/** One new pair of a map, or one new item of a list. */
export type Entry = { readonly key: string; readonly value: NewValue } | { readonly item: NewValue };
/** What a new pair or item holds: a value, a reference by its name, or a new map or list with its one entry. */
export type NewValue = { readonly scalar: Value } | { readonly reference: string } | Entry;
/**
 * One add: the collection at `path` takes `add`. `reads` says whether a text is the whole text the view that offered the add read,
 * so an add made against any other text is refused.
 */
export type AddChange = Address & { readonly reads: (text: string) => boolean; readonly add: Entry };

/** The keys no add writes: a merge key and a patch directive change what the map means. */
export const RESERVED_KEYS: readonly string[] = ["<<", "$patch"];

/** Why a typed key cannot be added to a map that holds `present`, or undefined. */
export type KeyRefusal = "empty" | "spaces" | "characters" | "bar" | "reserved" | "duplicate";
export function keyRefusal(key: string, present: readonly string[]): KeyRefusal | undefined {
  if (key === "") return "empty";
  // A line break, another control character or a Unicode line separator: no mark line names such a key, or YAML breaks the line.
  if (/[\p{Cc}\p{Zl}\p{Zp}]/u.test(key)) return "characters";
  if (key !== key.trim()) return "spaces";
  // "|" starts an embedded document's path, so no mark could name the node.
  if (key.includes("|")) return "bar";
  if (RESERVED_KEYS.includes(key)) return "reserved";
  return present.includes(key) ? "duplicate" : undefined;
}

/** The keys and indices an entry adds under a collection: the first is `first` for a list, which is its old length. */
export function entryPath(add: Entry, first: number): string[] {
  const out: string[] = [];
  let v: NewValue = add;
  let index = first;
  while ("key" in v || "item" in v) {
    out.push("key" in v ? v.key : String(index));
    v = "key" in v ? v.value : v.item;
    index = 0;
  }
  return out;
}

/** The value or reference an entry ends in. */
export const leafOf = (v: NewValue): { readonly scalar: Value } | { readonly reference: string } =>
  "key" in v ? leafOf(v.value) : "item" in v ? leafOf(v.item) : v;

/** A line or paragraph separator and NEL read as line breaks to the server's parser, not to this one: no add writes them. */
export const UNWRITABLE = /[\p{Zl}\p{Zp}\u0085]/u;

// A value as it is written: a string in the plain class (quoted where plain would read as anything else), never empty.
function spellValue(v: NewValue): string | undefined {
  if ("reference" in v) return validReference(v.reference) ? `!bwref ${v.reference}` : undefined;
  if (!("scalar" in v) || v.scalar === "") return undefined;
  if (typeof v.scalar === "string" && UNWRITABLE.test(v.scalar)) return undefined;
  return encodeScalar(v.scalar, typeof v.scalar === "string" ? "string" : typeof v.scalar === "number" ? "integer" : "boolean", "plain");
}

// A key is a string whatever it looks like: `123` or `true` is quoted.
const spellKey = (key: string): string | undefined => (keyRefusal(key, []) === undefined ? encodeScalar(key, "string", "plain") : undefined);

// The block lines of an entry, from its own column: two spaces more for each level below it.
function blockLines(e: Entry): string[] | undefined {
  const v = "key" in e ? e.value : e.item;
  const key = "key" in e ? spellKey(e.key) : "";
  if (key === undefined) return undefined;
  if ("scalar" in v || "reference" in v) {
    const spelled = spellValue(v);
    return spelled === undefined ? undefined : [`${"key" in e ? `${key}:` : "-"} ${spelled}`];
  }
  const inner = blockLines(v);
  if (inner === undefined) return undefined;
  if ("key" in e) return [`${key}:`, ...inner.map((l) => `  ${l}`)];
  return [`- ${inner[0]}`, ...inner.slice(1).map((l) => `  ${l}`)];
}

function flowText(e: Entry): string | undefined {
  const v = "key" in e ? e.value : e.item;
  let value: string | undefined;
  if ("scalar" in v || "reference" in v) value = spellValue(v);
  else {
    const inner = flowText(v);
    value = inner === undefined ? undefined : "key" in v ? `{${inner}}` : `[${inner}]`;
  }
  if (!("key" in e) || value === undefined) return value;
  const key = spellKey(e.key);
  return key === undefined ? undefined : `${key}: ${value}`;
}

const column = (text: string, at: number): number => at - (text.lastIndexOf("\n", at - 1) + 1);

function addSplice(text: string, c: AddChange, at: Located): Splice | undefined {
  const { rows } = at;
  const items: readonly unknown[] = rows.items;
  const list = isSeq(rows);
  const range = rows.range;
  if (!range || list !== "item" in c.add) return undefined;
  // A map with a merge key or a patch directive holds settings its own keys do not name.
  if (!list && items.some((p) => isPair(p) && isScalar(p.key) && RESERVED_KEYS.includes(String(p.key.value)))) return undefined;
  if (rows.flow === true) {
    // As for a move or a remove: a comment inside a flow collection leaves it to the text.
    if (text.slice(range[0], range[1]).includes("#")) return undefined;
    const written = flowText(c.add);
    if (written === undefined) return undefined;
    const opens = items.length === 0 && !at.inFlow && at.key !== undefined && text.slice(at.key[1], range[0]) === ": " && /^(\r?\n|$)/.test(text.slice(range[1])) && range[1] - range[0] === 2;
    if (!opens) {
      // A `#` in a flow collection, a comment or not, leaves it to the text for a remove, so none is put there.
      if (written.includes("#")) return undefined;
      if (items.length === 0) return [range[0] + 1, range[0] + 1, written];
      const last = span(items[items.length - 1]);
      return last === undefined ? undefined : [last[1], last[1], `, ${written}`];
    }
    const block = blockLines(c.add);
    if (block === undefined) return undefined;
    const eol = lineBreak(text, range[1]);
    const indent = " ".repeat(column(text, at.key![0]) + 2);
    return [at.key![1] + 1, range[1], block.map((l) => eol + indent + l).join("")];
  }
  const first = span(items[0]);
  const last = span(items[items.length - 1]);
  const block = blockLines(c.add);
  if (first === undefined || last === undefined || block === undefined) return undefined;
  // The column the siblings stand at: the dash of a list, the key of a map (which can follow a list item's dash).
  const before = text.slice(first[0] - column(text, first[0]), first[0]);
  if (!(list ? /^ *-[ \t]+$/ : /^[ \t]*(-[ \t]+)*$/).test(before)) return undefined;
  const indent = " ".repeat(list ? before.indexOf("-") : before.length);
  // The end of the last row's last line, a comment of that line included.
  let end = last[1];
  while (end > last[0] && /\s/.test(text.charAt(end - 1))) end--;
  const nl = text.indexOf("\n", end);
  const to = nl < 0 ? text.length : text.charAt(nl - 1) === "\r" ? nl - 1 : nl;
  const eol = lineBreak(text, end);
  return [to, to, block.map((l) => eol + indent + l).join("")];
}

// The line break the text uses at `at`: that of the line there, else of the line before it.
function lineBreak(text: string, at: number): "\n" | "\r\n" {
  let nl = text.indexOf("\n", at);
  if (nl < 0) nl = text.lastIndexOf("\n", at);
  return nl > 0 && text.charAt(nl - 1) === "\r" ? "\r\n" : "\n";
}

// The node the parsed tree gains: the same shapes a parse of the new lines must give.
function newNode(v: NewValue): unknown {
  if ("key" in v) {
    const m = new YAMLMap();
    m.items.push(new Pair(new Scalar(v.key), newNode(v.value)));
    return m;
  }
  if ("item" in v) {
    const s = new YAMLSeq();
    s.items.push(newNode(v.item));
    return s;
  }
  if ("scalar" in v) return new Scalar(v.scalar);
  const ref = new Scalar(v.reference);
  ref.tag = "!bwref";
  return ref;
}

function expectedAdd(text: string, c: AddChange): string | undefined {
  const docs = parseAllDocuments(text);
  const at = locate(docs[c.doc]?.contents, c.path);
  if (at === undefined) return undefined;
  (at.rows.items as unknown[]).push("key" in c.add ? new Pair(new Scalar(c.add.key), newNode(c.add.value)) : newNode(c.add.item));
  return docs.map((d) => shape(d.contents)).join("\n");
}

/**
 * `text` with the new item or pair of `c` written beside its siblings, or undefined where nothing should be written: the text is not
 * the one the view read, a key or value cannot be written, the collection is not laid out so that lines can go beside its rows, or
 * the result would not be the same documents with that one node added. A failure of the check is a refusal, never an exception.
 */
export function applyAdd(text: string, c: AddChange): string | undefined {
  try {
    if (!c.reads(text)) return undefined;
    const docs = parseAllDocuments(text);
    if (!docs.every((d) => d.errors.length === 0)) return undefined;
    const at = locate(docs[c.doc]?.contents, c.path);
    if (at === undefined) return undefined;
    const cut = addSplice(text, c, at);
    if (cut === undefined) return undefined;
    const next = text.slice(0, cut[0]) + cut[2] + text.slice(cut[1]);
    const now = parseAllDocuments(next);
    if (!now.every((d) => d.errors.length === 0)) return undefined;
    return expectedAdd(text, c) === now.map((d) => shape(d.contents)).join("\n") ? next : undefined;
  } catch {
    return undefined;
  }
}

// ---- A new document at the end of the text (ginsys/bronzeward#1359) ----

/**
 * One new document: the `apiVersion` and `kind` that name it (`null` for the legacy document, which carries neither) and the pairs it
 * starts with, each ending in a value or a reference. A document holds at least one line: the legacy one needs an entry.
 */
export type DocumentToAdd = { readonly head: { readonly apiVersion: string; readonly kind: string } | null; readonly entries: readonly Entry[] };

/**
 * `text` with the document written after it, or undefined where nothing should be written: a document of the text does not parse,
 * a pair cannot be spelled (an empty value, a key that cannot be written or is there twice, a reference that is no name), the
 * document would be empty, or the result would not be the same documents with one more. The text before is never reprinted: it is
 * the first part of the result, byte for byte, and the document follows a `---` line with the text's own line break. A text that
 * holds no document yet (blank, or only comments) takes the document with no separator.
 */
export function applyNewDocument(text: string, doc: DocumentToAdd): string | undefined {
  try {
    const before = parseAllDocuments(text);
    if (!before.every((d) => d.errors.length === 0)) return undefined;
    if (doc.head === null && doc.entries.length === 0) return undefined;
    // The identity lines are the head's alone: an entry never names them, so a legacy document cannot carry half an identity.
    const keys: string[] = ["apiVersion", "kind"];
    const lines: string[] = [];
    const expected = new YAMLMap();
    if (doc.head !== null) {
      if (doc.head.apiVersion === "" || doc.head.kind === "") return undefined;
      const version = encodeScalar(doc.head.apiVersion, "string", "plain");
      const kind = encodeScalar(doc.head.kind, "string", "plain");
      if (version === undefined || kind === undefined) return undefined;
      lines.push(`apiVersion: ${version}`, `kind: ${kind}`);
      expected.items.push(new Pair(new Scalar("apiVersion"), new Scalar(doc.head.apiVersion)), new Pair(new Scalar("kind"), new Scalar(doc.head.kind)));
    }
    for (const e of doc.entries) {
      if (!("key" in e) || keys.includes(e.key)) return undefined;
      const block = blockLines(e);
      if (block === undefined) return undefined;
      keys.push(e.key);
      lines.push(...block);
      expected.items.push(new Pair(new Scalar(e.key), newNode(e.value)));
    }
    // A lone CR is a line break to some parsers and not to others, so a text that holds one is left to the text editor.
    if (/\r(?!\n)/.test(text)) return undefined;
    // The line break the text ends its last line with, as an add beside a row takes it: an earlier line's different break does not decide.
    const eol = text.lastIndexOf("\n") > 0 && text.charAt(text.lastIndexOf("\n") - 1) === "\r" ? "\r\n" : "\n";
    const body = lines.join(eol) + eol;
    const held = before.filter((d) => d.contents !== null);
    const ends = text === "" || /\n$/.test(text);
    // A text that holds no document yet (blank or only comments) keeps every byte it has and takes the document after it, with no separator.
    const next = held.length === 0 ? text + (ends ? "" : eol) + body : `${text}${ends ? "" : eol}---${eol}${body}`;
    const now = parseAllDocuments(next);
    if (!now.every((d) => d.errors.length === 0)) return undefined;
    const have = now.filter((d) => d.contents !== null);
    // The new document reads as exactly what was asked, value types included (a `%YAML 1.1` directive reads `yes` as a boolean), and the old ones as they were.
    const same = held.map((d) => shape(d.contents)).join("\n") === have.slice(0, held.length).map((d) => shape(d.contents)).join("\n");
    return have.length === held.length + 1 && same && shape(have[have.length - 1]!.contents) === shape(expected) ? next : undefined;
  } catch {
    return undefined;
  }
}

// ---- A reference in place of a secret field's text (ginsys/bronzeward#1271, build item 5b) ----

/**
 * Where a reference can be written: the scalar's `range` and the text it held. `tagged`: it is a reference already, so the range
 * is its name alone and the tag stands before it.
 */
export type ReferenceAt = { readonly range: readonly [number, number]; readonly source: string; readonly tagged: boolean };

// The name grammar of compilation §5.1.
const NAME = /^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\/[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$/;
export const validReference = (name: string): boolean => NAME.test(name);

/**
 * `text` with `!bwref <name>` at `at`, or undefined where nothing should be written: the name is outside the grammar, the text is
 * not the one the view read, or the result would not be the same documents with that one node now a reference.
 */
export function applyReference(text: string, at: ReferenceAt, name: string): string | undefined {
  try {
    const [a, b] = at.range;
    if (!validReference(name) || text.slice(a, b) !== at.source) return undefined;
    const next = text.slice(0, a) + (at.tagged ? name : `!bwref ${name}`) + text.slice(b);
    const docs = parseAllDocuments(text);
    let hit = false;
    for (const d of docs) {
      visit(d, {
        Scalar(_key, node) {
          if (node.range?.[0] !== a) return undefined;
          node.value = name;
          node.tag = "!bwref";
          hit = true;
          return visit.BREAK;
        },
      });
      if (hit) break;
    }
    const now = parseAllDocuments(next);
    if (!hit || !now.every((d) => d.errors.length === 0)) return undefined;
    return docs.map((d) => shape(d.contents)).join("\n") === now.map((d) => shape(d.contents)).join("\n") ? next : undefined;
  } catch {
    return undefined;
  }
}

/**
 * `text` with the node of `edit` holding `value`, or undefined where nothing should be written: the text is no longer what the edit
 * read, the value cannot be written in the node's spelling, or the result would not be the same documents with that one value
 * changed (a flow context, a `%YAML 1.1` directive or anything else that reads the new spelling as other than the value). Whatever
 * goes wrong in the check is a refusal, never an exception.
 */
export function applyEdit(text: string, edit: Edit, value: Value): string | undefined {
  try {
    const [a, b] = edit.range;
    if (text.slice(a, b) !== edit.source) return undefined;
    const spelled = encodeScalar(value, edit.kind, edit.style);
    if (spelled === undefined) return undefined;
    const next = text.slice(0, a) + spelled + text.slice(b);
    const now = parseAllDocuments(next);
    if (!now.every((d) => d.errors.length === 0)) return undefined;
    return expectedAfter(text, a, value) === now.map((d) => shape(d.contents)).join("\n") ? next : undefined;
  } catch {
    return undefined;
  }
}
