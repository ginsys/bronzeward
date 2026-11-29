// Form editing of list and map rows (docs/spec/configuration-editing.md §4 items 3, 6 and 10; ginsys/bronzeward#1271, build item 4):
// a move or a remove replaces the text of the rows it touches, at the places the parser recorded, and nothing else; a move and its
// reverse return the original bytes. Every value is synthetic.

import { describe, expect, test } from "vitest";
import { applyRowChange, type RowChange } from "./config-edit.ts";
import { parseAllDocuments } from "yaml";

const list = (text: string, doc: number, ...path: string[]) => {
  let n: unknown = parseAllDocuments(text)[doc]!.contents;
  for (const t of path) n = (n as { get: (k: unknown, keep: boolean) => unknown }).get(/^\d+$/.test(t) ? Number(t) : t, true);
  return n as { items: { range: [number, number] }[] };
};
// A row's start, as the form's view records it.
const startOf = (text: string, doc: number, path: string[], i: number) => {
  const n = list(text, doc, ...path);
  const it = n.items[i]! as { range?: [number, number]; key?: { range: [number, number] } };
  return it.key !== undefined ? it.key.range[0] : it.range![0];
};
const move = (text: string, path: string[], from: number, to: number, doc = 0): string | undefined =>
  applyRowChange(text, { kind: "move", doc, path, from, to, at: startOf(text, doc, path, from) });
const remove = (text: string, path: string[], index: number, doc = 0): string | undefined =>
  applyRowChange(text, { kind: "remove", doc, path, index, at: startOf(text, doc, path, index) });
const removeKey = (text: string, path: string[], key: string, i: number, doc = 0): string | undefined =>
  applyRowChange(text, { kind: "removeKey", doc, path, key, at: startOf(text, doc, path, i) });

const BLOCK = "machine:\n  certSANs:\n    - a.example.test # tail a\n    - b.example.test\n    - c.example.test\n  type: worker\n";
const ROWS = "d:\n  - endpoint: x.example.test\n    format: json # tail\n  - endpoint: y.example.test\n    format: text\nz: 1\n";

describe("moving a row of a list", () => {
  test("two rows of a block list swap, with their own trailing comments, and nothing else changes", () => {
    expect(move(BLOCK, ["machine", "certSANs"], 0, 1)).toBe("machine:\n  certSANs:\n    - b.example.test\n    - a.example.test # tail a\n    - c.example.test\n  type: worker\n");
    expect(move(BLOCK, ["machine", "certSANs"], 2, 1)).toBe("machine:\n  certSANs:\n    - a.example.test # tail a\n    - c.example.test\n    - b.example.test\n  type: worker\n");
  });

  test("a move and its reverse return the original bytes, on every list shape", () => {
    const cases: [string, string[]][] = [
      [BLOCK, ["machine", "certSANs"]],
      [ROWS, ["d"]],
      ["a:\r\n  - x\r\n  - y\r\nb: 1\r\n", ["a"]],
      ["a:\n  - x\n  - y", ["a"]],
      ["a: [x, y, z]\n", ["a"]],
      ["a:\n  - x\n  # between\n  - y\n", ["a"]],
    ];
    for (const [text, path] of cases) {
      const there = move(text, path, 0, 1);
      expect(there, text).toBeDefined();
      expect(there, text).not.toBe(text);
      const at = startOf(there!, 0, path, 1);
      expect(applyRowChange(there!, { kind: "move", doc: 0, path, from: 1, to: 0, at }), text).toBe(text);
    }
  });

  test("rows of maps move whole, and the comment line between rows stays where it is", () => {
    expect(move(ROWS, ["d"], 0, 1)).toBe("d:\n  - endpoint: y.example.test\n    format: text\n  - endpoint: x.example.test\n    format: json # tail\nz: 1\n");
    expect(move("a:\n  - x\n  # between\n  - y\n", ["a"], 0, 1)).toBe("a:\n  - y\n  # between\n  - x\n");
  });

  test("a flow list moves the texts of two items", () => {
    expect(move("a: [x, y, z]\nb: 1\n", ["a"], 1, 2)).toBe("a: [x, z, y]\nb: 1\n");
  });

  test("a list in the second document of a stream, and a list in a list, move by their own address", () => {
    const text = "a: 1\n---\nk:\n  - p\n  - q\n";
    expect(move(text, ["k"], 0, 1, 1)).toBe("a: 1\n---\nk:\n  - q\n  - p\n");
    expect(move("o:\n  - [a, b]\n  - [c, d]\n", ["o", "1"], 0, 1)).toBe("o:\n  - [a, b]\n  - [d, c]\n");
  });

  test("a text that is no longer the one the view read writes nothing", () => {
    const stale: RowChange = { kind: "move", doc: 0, path: ["machine", "certSANs"], from: 0, to: 1, at: startOf(BLOCK, 0, ["machine", "certSANs"], 0) };
    expect(applyRowChange(`# one more line\n${BLOCK}`, stale)).toBeUndefined();
    expect(applyRowChange(BLOCK, { ...stale, path: ["machine", "nope"] })).toBeUndefined();
    expect(applyRowChange(BLOCK, { ...stale, doc: 3 })).toBeUndefined();
    expect(applyRowChange("machine: [", stale)).toBeUndefined();
  });

  test("rows not next to each other, and a row that does not exist, are not moved", () => {
    expect(applyRowChange(BLOCK, { kind: "move", doc: 0, path: ["machine", "certSANs"], from: 0, to: 2, at: startOf(BLOCK, 0, ["machine", "certSANs"], 0) })).toBeUndefined();
    expect(applyRowChange(BLOCK, { kind: "move", doc: 0, path: ["machine", "certSANs"], from: 2, to: 3, at: startOf(BLOCK, 0, ["machine", "certSANs"], 2) })).toBeUndefined();
  });
});

describe("removing a row", () => {
  test("a row of a block list goes with its own lines and its trailing comment, the first, a middle and the last", () => {
    expect(remove(BLOCK, ["machine", "certSANs"], 0)).toBe("machine:\n  certSANs:\n    - b.example.test\n    - c.example.test\n  type: worker\n");
    expect(remove(BLOCK, ["machine", "certSANs"], 1)).toBe("machine:\n  certSANs:\n    - a.example.test # tail a\n    - c.example.test\n  type: worker\n");
    expect(remove(BLOCK, ["machine", "certSANs"], 2)).toBe("machine:\n  certSANs:\n    - a.example.test # tail a\n    - b.example.test\n  type: worker\n");
  });

  test("a row of maps goes with all its lines", () => {
    expect(remove(ROWS, ["d"], 0)).toBe("d:\n  - endpoint: y.example.test\n    format: text\nz: 1\n");
  });

  test("the last row of a text with no final newline takes the newline before it, and CRLF is kept", () => {
    expect(remove("a:\n  - x\n  - y", ["a"], 1)).toBe("a:\n  - x");
    expect(remove("a:\r\n  - x\r\n  - y\r\nb: 1\r\n", ["a"], 0)).toBe("a:\r\n  - y\r\nb: 1\r\n");
    expect(remove("a:\r\n  - x\r\n  - y", ["a"], 1)).toBe("a:\r\n  - x");
  });

  test("the only row leaves an empty list, not a null", () => {
    expect(remove("a:\n  - x\nb: 1\n", ["a"], 0)).toBe("a: []\nb: 1\n");
    expect(remove("a: [x]\nb: 1\n", ["a"], 0)).toBe("a: []\nb: 1\n");
  });

  test("an item of a flow list goes with one separator", () => {
    expect(remove("a: [x, y, z]\n", ["a"], 0)).toBe("a: [y, z]\n");
    expect(remove("a: [x, y, z]\n", ["a"], 1)).toBe("a: [x, z]\n");
    expect(remove("a: [x, y, z]\n", ["a"], 2)).toBe("a: [x, y]\n");
  });

  test("a row with a comment line of its own between its lines goes whole; a comment line between rows stays", () => {
    expect(remove("a:\n  - x\n  # between\n  - y\n", ["a"], 1)).toBe("a:\n  - x\n  # between\n");
  });

  test("a row of a map goes by its key, and the only pair leaves an empty map", () => {
    const text = "t:\n  k1: v1 # c\n  k2: v2\nu: 1\n";
    expect(removeKey(text, ["t"], "k1", 0)).toBe("t:\n  k2: v2\nu: 1\n");
    expect(removeKey(text, ["t"], "k2", 1)).toBe("t:\n  k1: v1 # c\nu: 1\n");
    expect(removeKey("t:\n  k1: v1\nu: 1\n", ["t"], "k1", 0)).toBe("t: {}\nu: 1\n");
    expect(removeKey("t: {k1: v1, k2: v2}\n", ["t"], "k2", 1)).toBe("t: {k1: v1}\n");
  });

  test("a flow list with a comment anywhere in it is not changed, so no comment is left behind on another row", () => {
    expect(remove("a: [x, # gone\n  y]\n", ["a"], 0)).toBeUndefined();
    expect(remove("a: [a.example.test, b.example.test # b comment\n]\n", ["a"], 1)).toBeUndefined();
    expect(move("a: [a.example.test, b.example.test # b comment\n]\n", ["a"], 0, 1)).toBeUndefined();
    expect(move("a: [x, # c\n y]\n", ["a"], 0, 1)).toBeUndefined();
    // A hash inside a quoted item is no comment, but the list is left to the text all the same: the check is by the character.
    expect(remove("a: ['a #b', c]\n", ["a"], 1)).toBeUndefined();
  });
});

describe("a result that is not the old documents with that one change is not written", () => {
  // Found by a seeded run of some twenty thousand row layouts, checked against the values of the documents: the splice of these
  // texts parses, and reads as other documents than the old ones with that one change. The form never offers them (a list with such
  // an item stays one row of raw lines), so this is the function refusing on its own.
  test("an explicit-key entry or a pair in a flow list is not removed or moved by its text alone", () => {
    const text = "a: {k: [? z,\n  x], j: 1}\n";
    expect(remove(text, ["a", "k"], 0)).toBeUndefined();
    expect(move(text, ["a", "k"], 0, 1)).toBeUndefined();
    expect(remove("a: [\n  {m: 1}, ? z, ~,\n  k: v\n]\n", ["a"], 1)).toBeUndefined();
  });

  test("a move that puts an alias before its anchor is not written", () => {
    expect(move("a: [&an v, *an]\n", ["a"], 0, 1)).toBeUndefined();
    expect(remove("a: [&an v, *an]\n", ["a"], 0)).toBeUndefined();
  });
});

describe("nothing outside the rows changes", () => {
  test("every other line of the text is the stored one, after each move and remove", () => {
    const text = `# header\nversion: v1alpha1\n${BLOCK}cluster:\n  etcd:\n    advertisedSubnets:\n      - 10.0.0.0/8\n      - 10.1.0.0/16\n`;
    const path = ["machine", "certSANs"];
    const after = [move(text, path, 0, 1)!, remove(text, path, 2)!];
    for (const t of after) {
      expect(t.startsWith("# header\nversion: v1alpha1\nmachine:\n  certSANs:\n")).toBe(true);
      expect(t.endsWith("  type: worker\ncluster:\n  etcd:\n    advertisedSubnets:\n      - 10.0.0.0/8\n      - 10.1.0.0/16\n")).toBe(true);
    }
  });
});
