// What a warden can take out of an import base when thinning it (persistence and API §3.2.2): each document of the stored stream whole,
// and each key of a mapping at any depth. A place is named in compilation §2.2's syntax, `doc[n]` and an RFC 6901 pointer, which is how
// the server reads it against the stored text. The tree holds the stored keys and no value: it is derived from the text and goes with it.
//
// This mirrors the one refusal a person can see before pressing: a key that holds a secret reference at any depth, an alias read as the
// node it stands for, is shown without a pick. Every other refusal (a place inside a list, an anchor a kept alias still uses, a reference
// an embedded document holds) is the server's, said in words after the press, because the page does not hold the declarations that decide them.
// No path goes into an attribute, an id or a title: a path can spell a key.

import { isAlias, isMap, isScalar, type Document, type Node as YamlNode, parseAllDocuments } from "yaml";
import { placeWords as keysInWords } from "./compare.tsx";
import { markPath } from "./mark-follow.ts";

/** One thing that can be taken out: a document or a key of a mapping. `holdsRef`: a secret reference is in it, so it is not offered. */
export type Place = {
  readonly path: string;
  readonly label: string;
  readonly kind: "document" | "key";
  readonly holdsRef: boolean;
  readonly children: readonly Place[];
};

/** The most paths one thinning takes (persistence and API §3.2.2). */
export const MAX_PATHS = 256;

const REF = "!bwref";
// A depth no real configuration reaches, so a deep or cyclic document never costs the page its tree.
const MAX_DEPTH = 32;

function holds(node: unknown, doc: Document, seen: Set<unknown>): boolean {
  if (node === null || typeof node !== "object" || seen.has(node)) return false;
  seen.add(node);
  const n = node as YamlNode;
  if (isAlias(n)) return holds(n.resolve(doc), doc, seen);
  if (isScalar(n)) return n.tag === REF;
  const items = (n as { items?: unknown[] }).items;
  return (items ?? []).some((i) => {
    const pair = i as { key?: unknown; value?: unknown };
    return "key" in pair ? holds(pair.key, doc, seen) || holds(pair.value, doc, seen) : holds(i, doc, seen);
  });
}

function keys(node: unknown, doc: Document, at: readonly string[], index: number, depth: number): Place[] {
  if (!isMap(node) || depth > MAX_DEPTH) return [];
  const out: Place[] = [];
  for (const p of node.items) {
    if (!isScalar(p.key)) continue;
    const key = p.key.source ?? String(p.key.value);
    const path = [...at, key];
    out.push({ path: markPath(index, path), label: key, kind: "key", holdsRef: holds(p.key, doc, new Set()) || holds(p.value, doc, new Set()), children: keys(p.value, doc, path, index, depth + 1) });
  }
  return out;
}

/** The places of a stored import base, one tree per document; empty where the text does not parse as a stream of documents. */
export function placesOf(text: string): Place[] {
  const docs = parseAllDocuments(text);
  if (docs.some((d) => d.errors.length > 0)) return [];
  return docs.map((d, i) => ({ path: markPath(i, []), label: `Document ${i + 1}`, kind: "document", holdsRef: holds(d.contents, d, new Set()), children: keys(d.contents, d, [], i, 1) }));
}

/** Whether `path` is `held` or lies under it, as the server reads a path that holds another: it refuses both in one request. */
export const under = (path: string, held: string): boolean => path === held || path.startsWith(`${held}/`);

/** The paths to send for the picks: those that no other pick holds, in the order the tree shows them. */
export function chosen(places: readonly Place[], picked: ReadonlySet<string>): string[] {
  const out: string[] = [];
  const walk = (p: Place): void => {
    if (picked.has(p.path)) return void out.push(p.path);
    p.children.forEach(walk);
  };
  places.forEach(walk);
  return out;
}

/** Why a set of picks cannot be sent, or undefined where it can: none, too many, or every document taken. */
export function pickProblem(places: readonly Place[], paths: readonly string[]): string | undefined {
  if (paths.length === 0) return "Choose at least one place to remove.";
  if (paths.length > MAX_PATHS) return `Choose at most ${MAX_PATHS} places: this thinning takes ${paths.length}.`;
  if (places.length > 0 && places.every((d) => paths.includes(d.path))) return "Every document is chosen: keep at least one.";
  return undefined;
}

/** A chosen place in words for the list of picks: "Document 1", or the keys from the document down, `machine › network in document 1`. No value, no path. */
export function pickWords(path: string): string {
  const m = /^doc\[(\d+)\](?:(\/.*))?$/.exec(path);
  if (m === null) return "a place";
  const doc = `document ${Number(m[1]) + 1}`;
  return m[2] === undefined ? `${doc[0]!.toUpperCase()}${doc.slice(1)}` : `${keysInWords(m[2])} in ${doc}`;
}
