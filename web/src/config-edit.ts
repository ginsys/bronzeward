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

import { isMap, isScalar, parseAllDocuments, parseDocument, visit } from "yaml";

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

// What the documents of `text` hold once the scalar that starts at `at` holds `value`: the old tree with that one value changed.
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
  return hit ? JSON.stringify(docs.map((d) => d.toJS())) : undefined;
}

/**
 * `text` with the node of `edit` holding `value`, or undefined where nothing should be written: the text is no longer what the edit
 * read, the value cannot be written in the node's spelling, or the result would not be the same documents with that one value
 * changed (a flow context, a `%YAML 1.1` directive or anything else that reads the new spelling as other than the value).
 */
export function applyEdit(text: string, edit: Edit, value: Value): string | undefined {
  const [a, b] = edit.range;
  if (text.slice(a, b) !== edit.source) return undefined;
  const spelled = encodeScalar(value, edit.kind, edit.style);
  if (spelled === undefined) return undefined;
  const next = text.slice(0, a) + spelled + text.slice(b);
  const now = parseAllDocuments(next);
  if (!now.every((d) => d.errors.length === 0)) return undefined;
  return expectedAfter(text, a, value) === JSON.stringify(now.map((d) => d.toJS())) ? next : undefined;
}
