// Form editing of one single field (docs/spec/configuration-editing.md §4 items 3 and 6; ginsys/bronzeward#1271). An edit replaces
// the text of one scalar, at the place the parser recorded, with the value written in the same spelling, and touches nothing else:
// the bytes before and after the node are unchanged by construction. The tree is never written back, because printing a tree can
// re-indent, re-quote or re-fold text nobody touched.
//
// A scalar is editable only where its source spelling is the one this module would write for its value. An edit and its undo then
// return the original bytes for every node the form can edit, by construction. A scalar that is spelled another way (`0x10`, `True`,
// an escape, a tag, a block or a multi-line scalar) is not a control: it stays an Other settings row and is edited as text.

import { isMap, isScalar, parseAllDocuments, parseDocument } from "yaml";

/** What a form value is: a string, a whole number or a yes or no. */
export type Value = string | number | boolean;

export type EditKind = "string" | "integer" | "boolean";
export type Style = "plain" | "single" | "double";

/**
 * One editable scalar: where it sits in the text (`range`, start and end of its value, quotes included), the text it held when the
 * tree was built (`source`), what kind of value it is, how it is spelled, and the allowed values where the schema lists them.
 */
export type Edit = {
  readonly range: readonly [number, number];
  readonly source: string;
  readonly kind: EditKind;
  readonly style: Style;
  readonly choices?: readonly Value[];
};

/** The style a parsed scalar is spelled in, or undefined for a block scalar, which an edit never rewrites. */
export const styleOf = (type: unknown): Style | undefined =>
  type === "PLAIN" ? "plain" : type === "QUOTE_SINGLE" ? "single" : type === "QUOTE_DOUBLE" ? "double" : undefined;

// The text, read back as the one value of a key: true where the parser reads exactly `value` from it.
function readsAs(spelled: string, value: string): boolean {
  const d = parseDocument(`k: ${spelled}`);
  if (d.errors.length > 0 || !isMap(d.contents)) return false;
  const v = d.contents.items[0]?.value;
  return isScalar(v) && v.value === value && v.tag === undefined && v.anchor === undefined;
}

// A string in the style it was written in, or double quoted where that style cannot hold it. A spelling is returned only after
// the parser read it back as the same string, so no value is written as another type or as another text.
function encodeString(value: string, style: Style): string | undefined {
  if (/[\r\n]/.test(value)) return undefined;
  const candidates =
    style === "plain" ? [value, JSON.stringify(value)]
    : style === "single" ? [`'${value.replace(/'/g, "''")}'`, JSON.stringify(value)]
    : [JSON.stringify(value)];
  return candidates.find((c) => readsAs(c, value));
}

/** The text of `value` for a node of this kind spelled in this style, or undefined where it cannot be written there. */
export function encodeScalar(value: Value, kind: EditKind, style: Style): string | undefined {
  if (kind === "string") return typeof value === "string" ? encodeString(value, style) : undefined;
  if (kind === "integer") return typeof value === "number" && Number.isSafeInteger(value) ? String(value) : undefined;
  return typeof value === "boolean" ? String(value) : undefined;
}

/**
 * `text` with the node of `edit` holding `value`, or undefined where nothing should be written: the text is no longer what the edit
 * read, the value cannot be written in the node's spelling, or the result would not parse.
 */
export function applyEdit(text: string, edit: Edit, value: Value): string | undefined {
  const [a, b] = edit.range;
  if (text.slice(a, b) !== edit.source) return undefined;
  const spelled = encodeScalar(value, edit.kind, edit.style);
  if (spelled === undefined) return undefined;
  const next = text.slice(0, a) + spelled + text.slice(b);
  return parseAllDocuments(next).every((d) => d.errors.length === 0) ? next : undefined;
}
