// Marks follow their nodes (docs/spec/configuration-editing.md §4 items 6 and 10; ginsys/bronzeward#1271, build item 4): a mark is
// `doc[n]` and a JSON Pointer, read against the text as sent, so a form edit that moves or removes a row must move the mark with
// its row, or take it out of the marks until the person confirms it, and never leave a mark that names another node. Every value is
// synthetic.

import { describe, expect, test } from "vitest";
import { parseAllDocuments } from "yaml";
import { applyRowChange, type RowChange } from "./config-edit.ts";
import { followMarks, positionChanges } from "./mark-follow.ts";

const move = (path: string[], from: number, to: number, doc = 0): RowChange => ({ kind: "move", doc, path, from, to, at: 0 });
const remove = (path: string[], index: number, doc = 0): RowChange => ({ kind: "remove", doc, path, index, at: 0 });
const removeKey = (path: string[], key: string, doc = 0): RowChange => ({ kind: "removeKey", doc, path, key, at: 0 });

const P = ["machine", "certSANs"];
const L = (i: number, rest = "") => `doc[0]/machine/certSANs/${i}${rest}`;

describe("a mark under a moved row", () => {
  test("a mark set on a row still names that row after a move", () => {
    const r = followMarks([L(0), L(1), L(2)].join("\n"), move(P, 0, 1));
    expect(r.marks).toBe([L(1), L(0), L(2)].join("\n"));
    expect(r.unconfirmed).toEqual([]);
    expect(followMarks(L(2), move(P, 2, 1)).marks).toBe(L(1));
    expect(followMarks(L(1), move(P, 2, 1)).marks).toBe(L(2));
  });

  test("a mark deeper inside the moved row follows it, with its escaped keys and its embedded tail kept", () => {
    const m = `doc[0]/machine/files/0/a~1b/c~0d`;
    expect(followMarks(m, move(["machine", "files"], 0, 1)).marks).toBe(`doc[0]/machine/files/1/a~1b/c~0d`);
    expect(followMarks(`doc[0]/o/1/contents|yaml/x/y`, move(["o"], 0, 1)).marks).toBe(`doc[0]/o/0/contents|yaml/x/y`);
  });

  test("a mark on a row not moved, on another list, in another document, or on the list itself stays as typed", () => {
    const marks = [L(2), `doc[0]/machine/other/0`, `doc[1]/machine/certSANs/0`, `doc[0]/machine/certSANs`, `doc[0]`, `doc[0]/machine/type`].join("\n");
    expect(followMarks(marks, move(P, 0, 1)).marks).toBe(marks);
  });
});

describe("a mark after a removed row", () => {
  test("a mark set on a row still names that row after a row above it is removed", () => {
    const r = followMarks([L(1), L(2), L(3)].join("\n"), remove(P, 0));
    expect(r.marks).toBe([L(0), L(1), L(2)].join("\n"));
    expect(r.unconfirmed).toEqual([]);
  });

  test("a mark above the removed row stays", () => {
    expect(followMarks(L(0), remove(P, 1)).marks).toBe(L(0));
  });

  test("a mark on a removed row leaves the marks and waits to be confirmed or removed, and a row below it moves up", () => {
    const r = followMarks([L(0), L(1, "/x"), L(2)].join("\n"), remove(P, 1));
    expect(r.marks).toBe([L(0), L(1)].join("\n"));
    expect(r.unconfirmed).toEqual([{ line: L(1, "/x"), why: "removed" }]);
  });

  test("the same text twice waits once, and the line it would collide with is the moved one", () => {
    const r = followMarks([L(1), L(1), L(2)].join("\n"), remove(P, 1));
    expect(r.marks).toBe(L(1));
    expect(r.unconfirmed).toEqual([{ line: L(1), why: "removed" }]);
  });

  test("a mark on a removed map row waits, and one on another row stays", () => {
    const r = followMarks(["doc[0]/t/k1/x", "doc[0]/t/k2", "doc[0]/t/k~1k"].join("\n"), removeKey(["t"], "k1"));
    expect(r.marks).toBe(["doc[0]/t/k2", "doc[0]/t/k~1k"].join("\n"));
    expect(r.unconfirmed).toEqual([{ line: "doc[0]/t/k1/x", why: "removed" }]);
    expect(followMarks("doc[0]/t/k~1k", removeKey(["t"], "k/k")).unconfirmed).toEqual([{ line: "doc[0]/t/k~1k", why: "removed" }]);
  });
});

describe("a mark the page cannot address with certainty", () => {
  test("an index that is not a plain number, under the edited list, waits as typed", () => {
    for (const bad of ["01", "-", "x", "1e0", " 1"]) {
      const line = `doc[0]/machine/certSANs/${bad}`;
      const r = followMarks(`${line}\n${L(0)}`, move(P, 0, 1));
      expect(r.marks, bad).toBe(L(1));
      expect(r.unconfirmed, bad).toEqual([{ line, why: "unclear" }]);
    }
  });

  test("text that names no node of any document is left alone, since no edit can move it", () => {
    const marks = ["", "machine/certSANs/0", "doc[x]/a", "doc[0]x", "# not a path"].join("\n");
    const r = followMarks(marks, remove(P, 0));
    expect(r.marks).toBe(marks);
    expect(r.unconfirmed).toEqual([]);
  });
});

// A declaration of an embedded document names its holder by the same `doc[n]` path as a mark, so the form must not renumber or remove
// a row the declaration names (ginsys/bronzeward#1294, hosted review): positionChanges says whether a path would name another place.
describe("a path that a row change would renumber, move or remove", () => {
  const D = (i: number, rest = "") => `doc[0]/machine/certSANs/${i}${rest}`;

  test("the holder of a moved row, and the row it swaps with, are named by another place after the move", () => {
    expect(positionChanges(D(0), move(P, 0, 1))).toBe(true);
    expect(positionChanges(D(1), move(P, 0, 1))).toBe(true);
    expect(positionChanges(D(2), move(P, 0, 1))).toBe(false);
  });

  test("a row at or after a removed row is renumbered or removed, one above it is not", () => {
    expect(positionChanges(D(1), remove(P, 1))).toBe(true);
    expect(positionChanges(D(2), remove(P, 1))).toBe(true);
    expect(positionChanges(D(0), remove(P, 1))).toBe(false);
  });

  test("a holder deeper in the row, with an escaped key, is named by the row", () => {
    expect(positionChanges("doc[0]/o/1/contents", move(["o"], 0, 1))).toBe(true);
    expect(positionChanges("doc[0]/o/1/a~1b/c~0d", remove(["o"], 0))).toBe(true);
  });

  test("a removed map row is named; another key, another list, another document and the list itself are not", () => {
    expect(positionChanges("doc[0]/t/k1/x", removeKey(["t"], "k1"))).toBe(true);
    expect(positionChanges("doc[0]/t/k2", removeKey(["t"], "k1"))).toBe(false);
    expect(positionChanges("doc[0]/u/0", remove(P, 0))).toBe(false);
    expect(positionChanges("doc[1]/machine/certSANs/0", remove(P, 0))).toBe(false);
    expect(positionChanges("doc[0]/machine/certSANs", remove(P, 0))).toBe(false);
  });

  test("an index the page cannot read as a plain number, under the edited list, is taken as named", () => {
    expect(positionChanges(D(0).replace("/0", "/01"), move(P, 0, 1))).toBe(true);
  });
});

describe("blank lines and order", () => {
  test("every other line of the marks is the typed one, in its place", () => {
    const marks = `\n${L(1)}\n\ndoc[0]/machine/type\n${L(3)}\n`;
    expect(followMarks(marks, remove(P, 1)).marks).toBe(`\n\ndoc[0]/machine/type\n${L(2)}\n`);
    expect(followMarks(marks, remove(P, 0)).marks).toBe(`\n${L(0)}\n\ndoc[0]/machine/type\n${L(2)}\n`);
  });
});

// The oracle: the value a mark names, read from the tree of the text, never from the code that rewrites the mark.
const resolve = (text: string, mark: string): unknown => {
  const m = /^doc\[(\d+)\](.*)$/.exec(mark)!;
  let n: unknown = parseAllDocuments(text)[Number(m[1])]!.toJS();
  for (const t of m[2]!.split("/").slice(1)) {
    const key = t.replace(/~1/g, "/").replace(/~0/g, "~");
    n = n === null || typeof n !== "object" ? undefined : (n as Record<string, unknown>)[key];
  }
  return n;
};

describe("a mark names the same value after any run of row moves and removes", () => {
  // Every row holds a value no other row holds, so the value names the row.
  const TEXT = [
    "machine:",
    "  certSANs:",
    ...[0, 1, 2, 3, 4].map((i) => `    - san-${i}.example.test`),
    "  files:",
    ...[0, 1, 2].flatMap((i) => [`    - path: /f${i}`, `      content: body-${i}`]),
    "  env:",
    "    K0: v0",
    "    K1: v1",
    "    K2: v2",
    "---",
    "list:",
    ...[0, 1, 2].map((i) => `  - doc2-${i}`),
    "",
  ].join("\n");
  const leaves = (text: string): string[] => {
    const out: string[] = [];
    const walk = (n: unknown, at: string) => {
      if (Array.isArray(n)) n.forEach((x, i) => walk(x, `${at}/${i}`));
      else if (n !== null && typeof n === "object") for (const [k, v] of Object.entries(n)) walk(v, `${at}/${k.replace(/~/g, "~0").replace(/\//g, "~1")}`);
      else out.push(at);
    };
    parseAllDocuments(text).forEach((d, i) => walk(d.toJS(), `doc[${i}]`));
    return out;
  };
  const lists: [number, string[]][] = [[0, ["machine", "certSANs"]], [0, ["machine", "files"]], [1, ["list"]]];
  // The list at `path`, and where each of its rows starts, as the form's view records it.
  const rowsOf = (text: string, doc: number, path: string[]) => {
    let x: unknown = parseAllDocuments(text)[doc]!.contents;
    for (const t of path) x = (x as { get: (k: string, keep: boolean) => unknown }).get(t, true);
    return (x as { items: { range: [number, number] }[] }).items.map((i) => i.range[0]);
  };

  test("two hundred seeded runs of up to eight edits", () => {
    let seed = 20261129;
    const next = (n: number) => ((seed = (seed * 1103515245 + 12345) % 2147483648) >> 8) % n;
    let held = 0;
    let moved = 0;
    let shifted = 0;
    for (let run = 0; run < 200; run++) {
      let text = TEXT;
      const all = leaves(TEXT);
      const was = new Map(all.map((m) => [m, resolve(TEXT, m)]));
      // Each mark and the line it is now: a line leaves the marks when it waits.
      let live = all.map((m) => ({ orig: m, now: m }));
      for (let step = 0; step < 8; step++) {
        const [doc, path] = lists[next(lists.length)]!;
        const starts = rowsOf(text, doc, path);
        if (starts.length === 0) continue;
        const pick = next(starts.length);
        const change: RowChange =
          next(2) === 0 || starts.length < 2
            ? { kind: "remove", doc, path, index: pick, at: starts[pick]! }
            : { kind: "move", doc, path, from: pick, to: pick === 0 ? 1 : pick === starts.length - 1 ? pick - 1 : next(2) === 0 ? pick - 1 : pick + 1, at: starts[pick]! };
        const t2 = applyRowChange(text, change);
        if (t2 === undefined) continue;
        const f = followMarks(live.map((x) => x.now).join("\n"), change);
        const waiting = new Set(f.unconfirmed.map((u) => u.line));
        const kept = live.filter((x) => !waiting.has(x.now));
        const after = f.marks === "" ? [] : f.marks.split("\n");
        expect(after.length, `run ${run} step ${step}`).toBe(kept.length);
        live = kept.map((x, i) => ({ orig: x.orig, now: after[i]! }));
        text = t2;
        held += f.unconfirmed.length;
        if (change.kind === "move") moved++;
        shifted += live.filter((x) => x.orig !== x.now).length;
      }
      // Every mark still in the marks names the value it was set on.
      for (const x of live) expect(resolve(text, x.now), `run ${run}: ${x.orig} -> ${x.now}`).toBe(was.get(x.orig));
    }
    // The oracle was exercised: rows moved, rows were removed under marks, and marks changed their text.
    expect(moved).toBeGreaterThan(100);
    expect(held).toBeGreaterThan(100);
    expect(shifted).toBeGreaterThan(1000);
    // CPU work, 2.5 s alone and 6 s beside the rest of the suite on a loaded host: over the 5 s default (ginsys/bronzeward#1121).
  }, 30_000);
});
