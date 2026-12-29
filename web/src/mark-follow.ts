// Marks follow their nodes (docs/spec/configuration-editing.md §4 item 10; ginsys/bronzeward#1271, build item 4). A mark is
// `doc[<n>]` and an RFC 6901 pointer, read against the text as sent (compilation §2.2), so a form edit that moves or removes a row of
// a list or a map changes what the mark of a row below it, or in it, names. After such an edit each mark is rewritten to the row it
// was set on, or taken out of the marks until the person confirms it. The page never sends a mark that now names another node.
//
// Only a mark that can be affected is touched: a mark on another list, another map, another document, the collection itself or a
// text that names no document stays as typed. Nothing here reads a document or a value; the marks are protected input, so a path
// is never put in a message, an id or a title.

import type { RowChange } from "./config-edit.ts";

/** A mark held back, as typed: its row was removed, or the page cannot say which row it now names. */
export type Unconfirmed = { readonly line: string; readonly why: "removed" | "unclear" };

const INDEX = /^(0|[1-9]\d*)$/;
const escape = (t: string): string => t.replace(/~/g, "~0").replace(/\//g, "~1");
export { escape as escapePointer };
// `doc[n]`, then an optional pointer, then an optional embedded-document tail (`|yaml/...`), which is never read.
const MARK = /^doc\[(\d+)\](\/[^|]*)?(\|[\s\S]*)?$/;

/** The mark that names the node at `at` (keys and indices from the root) of document `doc` of the stream. */
export const markPath = (doc: number, at: readonly string[]): string => `doc[${doc}]${at.map((t) => `/${escape(t)}`).join("")}`;

/**
 * Whether one of the mark lines takes in the node at `path`: the mark of the node itself, of a node above it, or of a document
 * embedded in it. The form shows no value of such a node (configuration editing §4 item 9).
 */
export const covers = (lines: readonly string[], path: string): boolean =>
  lines.some((l) => l === path || path.startsWith(`${l}/`) || l.startsWith(`${path}|`));

/**
 * Whether a mark takes in the whole value at `path`: the mark of the node itself or of a node above it. A mark for a document
 * embedded in it takes in only a part, and the rest of the string is stored as written.
 */
export const takesWhole = (lines: readonly string[], path: string): boolean => lines.some((l) => l === path || path.startsWith(`${l}/`));

/**
 * Whether one of the paths (typed marks, declarations of embedded documents) already names something an add would create, where
 * `created` is the path of the first new node: that node, one below it or a document embedded in it, or a node above it. Such a path
 * names nothing before the add and would name the new text after it, so the add is refused (ginsys/bronzeward#1271, build item 4b).
 * An add never renumbers a row: a list takes it at the end.
 */
export const namesAdded = (paths: readonly string[], created: string): boolean =>
  covers(paths, created) || paths.some((p) => p.startsWith(`${created}/`));

type Followed = { readonly line: string } | { readonly wait: Unconfirmed["why"] };

function follow(line: string, c: RowChange): Followed {
  const m = MARK.exec(line);
  if (m === null || m[2] === undefined || m[1] !== String(Number(m[1])) || Number(m[1]) !== c.doc) return { line };
  const tokens = m[2].slice(1).split("/");
  const p = c.path.length;
  if (tokens.length <= p || !c.path.every((t, i) => tokens[i] === escape(t))) return { line };
  const t = tokens[p]!;
  if (c.kind === "removeKey") return t === escape(c.key) ? { wait: "removed" } : { line };
  if (!INDEX.test(t)) return { wait: "unclear" };
  const i = Number(t);
  let to = i;
  if (c.kind === "move") to = i === c.from ? c.to : i === c.to ? c.from : i;
  else if (i === c.index) return { wait: "removed" };
  else if (i > c.index) to = i - 1;
  if (to === i) return { line };
  tokens[p] = String(to);
  return { line: `doc[${m[1]}]/${tokens.join("/")}${m[3] ?? ""}` };
}

/**
 * Whether `change` would make `path` name another place: a row that moves or goes, a row after a removed one, or an index the page
 * cannot read. A declaration of an embedded document is named by such a path (compilation §5.4), and nothing re-addresses it, so a
 * row change that does this to one is refused (ginsys/bronzeward#1294).
 */
export function positionChanges(path: string, change: RowChange): boolean {
  const f = follow(path, change);
  return "wait" in f || f.line !== path;
}

/**
 * The typed `marks` once `change` is made to the rows of the text they address: each mark under a moved or later row at its row's
 * new place, every other line as typed and in its place, and the marks that wait (a removed row's, or one the page cannot address with
 * certainty) out of the text, once each, as typed.
 */
export function followMarks(marks: string, change: RowChange): { marks: string; unconfirmed: Unconfirmed[] } {
  const unconfirmed: Unconfirmed[] = [];
  const out: string[] = [];
  for (const line of marks.split("\n")) {
    const f = follow(line, change);
    if ("line" in f) out.push(f.line);
    else if (!unconfirmed.some((u) => u.line === line)) unconfirmed.push({ line, why: f.wait });
  }
  return { marks: out.join("\n"), unconfirmed };
}
