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

import { isAlias, isMap, isNode, isPair, isScalar, isSeq, parseAllDocuments, parseDocument, visit, type YAMLMap, type YAMLSeq } from "yaml";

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
type Located = { readonly rows: Rows; readonly keyEnd: number | undefined };

const INDEX = /^(0|[1-9]\d*)$/;

// The list or map at `path` of a document, and where the key that holds it ends (none for a list inside a list).
function locate(contents: unknown, path: readonly string[]): Located | undefined {
  let n: unknown = contents;
  let keyEnd: number | undefined;
  for (const t of path) {
    if (isMap(n)) {
      const pair = n.items.find((p) => isScalar(p.key) && p.key.value === t);
      if (pair === undefined) return undefined;
      keyEnd = isScalar(pair.key) ? pair.key.range?.[1] : undefined;
      n = pair.value;
    } else if (isSeq(n) && INDEX.test(t)) {
      n = n.items[Number(t)];
      keyEnd = undefined;
    } else return undefined;
  }
  return isSeq(n) || isMap(n) ? { rows: n, keyEnd } : undefined;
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
    if (at.keyEnd === undefined) return undefined;
    const m = /^[ \t]*:[ \t]*\r?\n$/.exec(text.slice(at.keyEnd, row.start));
    return m === null ? undefined : [at.keyEnd + m[0].indexOf(":") + 1, row.end, list ? " []" : " {}"];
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
