// The field a setting is typed in on Configuration (ginsys/bronzeward#1731), and the YAML the page sends for what stands in
// it. A person never writes quotes: text stays text. Where nothing is changed, the value goes back as it was read.

import { isScalar, isSeq, parseDocument } from "yaml";
import { plainSafe, UNWRITABLE } from "./config-edit.ts";
import type { PlainType, Takes } from "./config-tree.ts";
import { safeLines } from "./safe.ts";

export type Field = {
  readonly kind: "choice" | "whole" | "text" | "lines" | "list" | "yaml";
  // What stands in the field when it opens.
  readonly text: string;
  // The value as read, sent as it is where the field is left alone.
  readonly from: string | undefined;
  readonly options?: readonly string[];
  // The kind of the value, or of a list's items.
  readonly type?: PlainType["type"];
};

export type Typed = { readonly yaml: string } | { readonly refused: string };

// The scalar's text as the field shows it, undefined where a field of this type cannot hold it as it is spelled.
function held(node: unknown, type: PlainType["type"]): string | undefined {
  if (!isScalar(node) || node.tag !== undefined || node.anchor !== undefined) return undefined;
  const v = node.value;
  if (type === "string") return typeof v === "string" && safeLines(v) === v && !v.includes("\r") ? v : undefined;
  if (typeof v !== (type === "integer" ? "number" : "boolean") || node.source !== String(v)) return undefined;
  return type === "integer" && !Number.isSafeInteger(v) ? undefined : String(v);
}

// What the server's YAML reader can take for a yes or no, a number or a time where this page's reader reads a text.
const NOT_TEXT = /^(?:yes|no|on|off|y|n)$|^[-+]?\.?\d[\d_]*(?:\.[\d_]*)?(?:e[-+]?\d[\d_]*)?$|^[-+]?0[box][\da-f_]+$/i;
const DATE = /^\d{4}-\d\d?-\d\d?(?:$|[t ]\d\d?:\d)/i;
const notText = (v: string) => NOT_TEXT.test(v) || DATE.test(v);
// The server drops underscores only where it reads a number, in what starts with a digit, a sign or a point; a time is
// read with them.
const unspaced = (v: string) => (/^[-+.\d]/.test(v) ? v.replace(/_/g, "") : v);
const textual = (node: unknown): boolean =>
  isScalar(node) && typeof node.value === "string" && node.value !== "" && !(node.type === "PLAIN" && (NOT_TEXT.test(unspaced(node.value)) || DATE.test(node.value)));

// The field of the value `from` (undefined where there is none or it is not shown) at a setting that takes `takes`
// (undefined where the schema does not say).
export function fieldFor(takes: Takes | undefined, from: string | undefined): Field {
  // A value that cannot be shown as it is starts no field: an edit would send the stand-ins for what is hidden.
  if (from !== undefined && safeLines(from) !== from) return { kind: "yaml", text: "", from: undefined };
  const doc = from === undefined ? undefined : parseDocument(from);
  const node = doc !== undefined && doc.errors.length === 0 ? doc.contents : undefined;
  const yaml: Field = { kind: "yaml", text: from ?? "", from };
  // Where the schema says nothing, a shown text or list of texts decides; an empty or absent value decides nothing.
  if (takes === undefined) {
    if (textual(node)) return fieldFor({ type: "string" }, from);
    return isSeq(node) && node.items.length > 0 && node.items.every(textual) ? fieldFor({ type: "list", item: { type: "string" } }, from) : yaml;
  }
  if (takes.type === "list") {
    const type = takes.item.type;
    let items: (string | undefined)[] = [];
    if (from !== undefined) {
      if (!isSeq(node) || node.tag !== undefined || node.anchor !== undefined) return yaml;
      items = node.items.map((i) => held(i, type));
    }
    // A line is one item, without the spaces around it.
    if (!items.every((i) => i !== undefined && i !== "" && i === i.trim() && !i.includes("\n"))) return yaml;
    return { kind: "list", text: items.join("\n"), from, type };
  }
  const { type, choices } = takes;
  const text = from === undefined ? "" : held(node, type);
  if (text === undefined) return yaml;
  const options = choices?.map(String) ?? (type === "boolean" ? ["true", "false"] : undefined);
  if (options !== undefined) return from === undefined || options.includes(text) ? { kind: "choice", text, from, options, type } : yaml;
  if (type === "integer") return { kind: "whole", text, from, type };
  return { kind: text.includes("\n") ? "lines" : "text", text, from, type };
}

// Plain only where the text starts with a letter or a slash, holds no control character and reads back as itself; else
// double-quoted, so that no list of what must be quoted can miss one. JSON leaves DEL and the C1 controls as they are.
function spell(value: string, type: PlainType["type"]): string | undefined {
  if (type !== "string") return value;
  if (UNWRITABLE.test(value)) return undefined;
  if (/^[A-Za-z/]/.test(value) && !/\p{Cc}/u.test(value) && !notText(value) && plainSafe(value)) return value;
  return JSON.stringify(value).replace(/[\x7f-\x9f]/g, (c) => `\\u00${c.charCodeAt(0).toString(16)}`);
}

const NOTHING = "Type a value.";

export function typed(field: Field, text: string): Typed {
  if (field.from !== undefined && text === field.text) return { yaml: field.from };
  const type = field.type ?? "string";
  const written = (v: string | undefined): Typed => (v === undefined ? { refused: "This text holds a line separator, which cannot be written here." } : { yaml: v });
  if (field.kind === "yaml") return text.trim() === "" ? { refused: NOTHING } : { yaml: text };
  // An empty text or list is a value only where the person emptied one.
  if (text === "" && field.from === undefined) return { refused: field.kind === "choice" ? "Choose a value." : NOTHING };
  if (field.kind === "list") {
    const items = text.split("\n").map((l) => l.trim()).filter((l) => l !== "");
    if (type === "integer" && !items.every(whole)) return { refused: "Type one whole number on each line." };
    const spelled = items.map((i) => spell(i, type));
    if (spelled.some((i) => i === undefined)) return written(undefined);
    return { yaml: spelled.length === 0 ? "[]" : spelled.map((i) => `- ${i}\n`).join("") };
  }
  if (field.kind === "whole") return whole(text.trim()) ? { yaml: text.trim() } : { refused: text.trim() === "" ? NOTHING : "Type a whole number." };
  if (field.kind === "choice" && text === "") return { refused: "Choose a value." };
  return written(spell(text, type));
}

const whole = (t: string): boolean => /^-?(0|[1-9]\d*)$/.test(t) && Number.isSafeInteger(Number(t));
