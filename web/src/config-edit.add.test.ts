// Adding a row, a key or a setting (docs/spec/configuration-editing.md §4 items 3 and 6; ginsys/bronzeward#1271, build item 4b):
// only the new lines are written, beside the siblings, and a remove of an added row or key returns the original bytes. Every value
// is synthetic.

import { describe, expect, test } from "vitest";
import { parseAllDocuments } from "yaml";
import { applyAdd, applyRowChange, type Entry, entryPath, keyRefusal } from "./config-edit.ts";
import { buildConfigView } from "./config-tree.ts";
import { namesAdded } from "./mark-follow.ts";
import { schemaFor } from "./talos-schema.ts";
import { secretFieldsFor } from "./talos-secret-fields.ts";

type At = { range: [number, number, number]; items: { range?: [number, number, number]; key?: { range: [number, number, number] } }[] };
const node = (text: string, path: readonly string[], doc = 0): At => {
  let n: unknown = parseAllDocuments(text)[doc]!.contents;
  for (const t of path) n = (n as { get: (k: unknown, keep: boolean) => unknown }).get(/^\d+$/.test(t) ? Number(t) : t, true);
  return n as At;
};
const add = (text: string, path: string[], entry: Entry, doc = 0): string | undefined => {
  const n = node(text, path, doc);
  return applyAdd(text, { doc, path, at: n.range[0], size: n.items.length, add: entry });
};
// The remove of the last row of the collection at `path`, as the form's Remove button makes it.
const removeLast = (text: string, path: string[], doc = 0): string | undefined => {
  const n = node(text, path, doc);
  const i = n.items.length - 1;
  const it = n.items[i]!;
  return it.key !== undefined
    ? applyRowChange(text, { kind: "removeKey", doc, path, key: String((it.key as unknown as { value: string }).value), at: it.key.range[0] })
    : applyRowChange(text, { kind: "remove", doc, path, index: i, at: it.range![0] });
};
const item = (v: string): Entry => ({ item: { scalar: v } });
const pair = (key: string, v: string): Entry => ({ key, value: { scalar: v } });

describe("a row or a key of a list or a map the text holds", () => {
  const cases: [string, string, string[], Entry, string][] = [
    ["a block list", "a:\n  - x\nb: 1\n", ["a"], item("y"), "a:\n  - x\n  - y\nb: 1\n"],
    ["a block list at its key's column", "a:\n- x\nb: 1\n", ["a"], item("y"), "a:\n- x\n- y\nb: 1\n"],
    ["a block list whose last row has a comment", "a:\n  - x # tail\n  # after\nb: 1\n", ["a"], item("y"), "a:\n  - x # tail\n  - y\n  # after\nb: 1\n"],
    ["a block list at the end of the text", "a:\n  - x\n", ["a"], item("y"), "a:\n  - x\n  - y\n"],
    ["a text with no final line break", "a:\n  - x", ["a"], item("y"), "a:\n  - x\n  - y"],
    ["a text with CRLF line ends", "a:\r\n  - x\r\nb: 1\r\n", ["a"], item("y"), "a:\r\n  - x\r\n  - y\r\nb: 1\r\n"],
    ["CRLF with no final line break", "a:\r\n  - x", ["a"], item("y"), "a:\r\n  - x\r\n  - y"],
    ["a block map", "m:\n  K1: v1\n  K2: v2\nb: 1\n", ["m"], pair("K3", "v3"), "m:\n  K1: v1\n  K2: v2\n  K3: v3\nb: 1\n"],
    ["a map that follows a list item's dash", "l:\n  - name: a\n    port: 1\nb: 1\n", ["l", "0"], pair("tier", "edge"), "l:\n  - name: a\n    port: 1\n    tier: edge\nb: 1\n"],
    ["a list of objects", "l:\n  - name: a\n    port: 1\nb: 1\n", ["l"], { item: { key: "name", value: { scalar: "c" } } }, "l:\n  - name: a\n    port: 1\n  - name: c\nb: 1\n"],
    ["a flow list", "a: [x, y]\nb: 1\n", ["a"], item("z"), "a: [x, y, z]\nb: 1\n"],
    ["a flow list with a trailing comma", "a: [x, y,]\n", ["a"], item("z"), "a: [x, y, z,]\n"],
    ["a flow map", "m: {K1: v1}\n", ["m"], pair("K2", "v2"), "m: {K1: v1, K2: v2}\n"],
    ["an empty list at its key's line end", "a: []\nb: 1\n", ["a"], item("x"), "a:\n  - x\nb: 1\n"],
    ["an empty map at its key's line end", "o:\n  m: {}\nb: 1\n", ["o", "m"], pair("K", "v"), "o:\n  m:\n    K: v\nb: 1\n"],
    ["an empty list with CRLF", "a: []\r\nb: 1\r\n", ["a"], item("x"), "a:\r\n  - x\r\nb: 1\r\n"],
    ["an empty list with no final line break", "a: []", ["a"], item("x"), "a:\n  - x"],
    ["an empty list of a list item's key", "l:\n  - a: []\n", ["l", "0", "a"], item("x"), "l:\n  - a:\n      - x\n"],
    ["an empty list with a comment on its line", "a: [] # c\n", ["a"], item("x"), "a: [x] # c\n"],
    ["an empty list spelled with a space inside", "a: [ ]\n", ["a"], item("x"), "a: [x ]\n"],
    ["an empty list two spaces after its colon", "a:  []\n", ["a"], item("x"), "a:  [x]\n"],
    ["an empty list inside a flow map", "{a: [],\n b: 1}\n", ["a"], item("x"), "{a: [x],\n b: 1}\n"],
    ["an empty list inside a flow map that breaks its line", "{b: 1, a: []\n}\n", ["a"], item("x"), "{b: 1, a: [x]\n}\n"],
  ];
  test.each(cases)("%s", (_, text, path, entry, want) => {
    expect(add(text, path, entry)).toBe(want);
  });
  test.each(cases)("%s: a remove of the new row returns the original bytes", (_, text, path, entry, want) => {
    expect(removeLast(want, path)).toBe(text);
  });

  test("the second document of a stream takes the row, and the first is unchanged", () => {
    expect(add("a:\n  - x\n---\na:\n  - y\n", ["a"], item("z"), 1)).toBe("a:\n  - x\n---\na:\n  - y\n  - z\n");
  });

  test("a row goes before the end marker of its document", () => {
    expect(add("a:\n  - x\n...\n", ["a"], item("y"))).toBe("a:\n  - x\n  - y\n...\n");
  });
});

describe("a setting the fragment does not set, with the objects, maps and lists that lead to it", () => {
  test("a value beside the settings of an object", () => {
    expect(add("machine:\n  type: worker\nb: 1\n", ["machine"], pair("token", "synthetic"))).toBe("machine:\n  type: worker\n  token: synthetic\nb: 1\n");
  });
  test("an absent parent chain is written in block lines, two spaces a level", () => {
    const chain: Entry = { key: "features", value: { key: "rbac", value: { scalar: true } } };
    expect(add("machine:\n  type: worker\n", ["machine"], chain)).toBe("machine:\n  type: worker\n  features:\n    rbac: true\n");
  });
  test("a new list under a new key, and a new row that is a new object", () => {
    const chain: Entry = { key: "peers", value: { item: { key: "name", value: { scalar: "a" } } } };
    expect(add("x: 1\n", [], chain)).toBe("x: 1\npeers:\n  - name: a\n");
  });
  test("a list inside a list, and a map under a row", () => {
    expect(add("l:\n  - - a\n", ["l"], { item: { item: { scalar: "b" } } })).toBe("l:\n  - - a\n  - - b\n");
    expect(add("l:\n  - a: 1\n", ["l"], { item: { key: "m", value: { key: "K", value: { scalar: "v" } } } })).toBe("l:\n  - a: 1\n  - m:\n      K: v\n");
  });
  test("the same chain inside a flow map stays in flow form", () => {
    const chain: Entry = { key: "features", value: { key: "sans", value: { item: { scalar: "a" } } } };
    expect(add("{type: worker}\n", [], chain)).toBe("{type: worker, features: {sans: [a]}}\n");
  });
  test("a reference is written with its tag", () => {
    expect(add("name: r\n", [], { key: "password", value: { reference: "reg/pass" } })).toBe("name: r\npassword: !bwref reg/pass\n");
    expect(add("name: r\n", [], { key: "password", value: { reference: "Reg Pass" } })).toBeUndefined();
  });
  test("a whole number and a yes or no are written as themselves", () => {
    expect(add("a: 1\n", [], { key: "port", value: { scalar: 7445 } })).toBe("a: 1\nport: 7445\n");
    expect(add("a: 1\n", [], { key: "on", value: { scalar: false } })).toBe("a: 1\non: false\n");
  });
});

describe("what is written for a key and a value", () => {
  test.each([
    ["123", "'123'"],
    ["true", "'true'"],
    ["null", "'null'"],
    ["~", "'~'"],
    ["a: b", "'a: b'"],
    ["#x", "'#x'"],
    ["a,b", "'a,b'"],
    ["*", "'*'"],
    ["example.test/role", "example.test/role"],
  ])("the key %s is a string, spelled %s", (key, spelled) => {
    expect(add("m:\n  k: v\n", ["m"], pair(key, "x"))).toBe(`m:\n  k: v\n  ${spelled}: x\n`);
  });

  test("a value that would read as another type is quoted", () => {
    expect(add("a:\n  - x\n", ["a"], item("true"))).toBe("a:\n  - x\n  - 'true'\n");
  });

  test("an empty value, a value with a line break and a number past 2^53 are not written", () => {
    expect(add("a:\n  - x\n", ["a"], item(""))).toBeUndefined();
    expect(add("a:\n  - x\n", ["a"], item("y\nz"))).toBeUndefined();
    expect(add("a:\n  - 1\n", ["a"], { item: { scalar: 2 ** 53 } })).toBeUndefined();
  });

  test.each([
    ["", "empty"],
    [" a", "spaces"],
    ["a ", "spaces"],
    ["a\nb", "characters"],
    ["a\tb", "characters"],
    ["a\u2028b", "characters"],
    ["a|b", "bar"],
    ["<<", "reserved"],
    ["$patch", "reserved"],
    ["K1", "duplicate"],
  ] as const)("the key %j is refused (%s) and nothing is written", (key, why) => {
    expect(keyRefusal(key, ["K1"])).toBe(why);
    expect(add("m:\n  K1: v\n", ["m"], pair(key, "x"))).toBeUndefined();
  });

  test("a key the map holds in another spelling is not written twice", () => {
    expect(add("m:\n  'K1': v\n", ["m"], pair("K1", "x"))).toBeUndefined();
  });
});

describe("what is refused", () => {
  test.each([
    ["a flow list with a comment", "a: [x, # c\n  y]\n", ["a"], item("z")],
    ["a map that holds a merge key", "m:\n  <<: {a: 1}\n  b: 2\n", ["m"], pair("c", "3")],
    ["a map that holds a patch directive", "m:\n  $patch: delete\n  b: 2\n", ["m"], pair("c", "3")],
    ["a pair into a list", "a:\n  - x\n", ["a"], pair("k", "v")],
    ["an item into a map", "m:\n  k: v\n", ["m"], item("x")],
    ["a block text kept with its last blank lines", "m:\n  k: |+\n    t\n\nb: 1\n", ["m"], pair("c", "3")],
  ] as [string, string, string[], Entry][])("%s", (_, text, path, entry) => {
    expect(add(text, path, entry)).toBeUndefined();
  });

  // A flow collection that holds a `#` is left to the text by Remove, so an add that would put one there could not be undone.
  test.each([
    ["a value into a flow list", "a: [x]\n", ["a"], item("x#y")],
    ["a key into a flow map", "m: {k: v}\n", ["m"], pair("a#b", "x")],
    ["a value into an empty flow list that stays flow", "a: [ ]\n", ["a"], item("x#y")],
    ["a new chain into a flow map", "{k: v}\n", [], { key: "m", value: { key: "n", value: { scalar: "x#y" } } }],
  ] as [string, string, string[], Entry][])("a `#` is not added: %s", (_, text, path, entry) => {
    expect(add(text, path, entry)).toBeUndefined();
  });

  test("a `#` goes into an empty list that opens into block lines, and Remove takes it away", () => {
    expect(add("a: []\n", ["a"], item("x#y"))).toBe("a:\n  - x#y\n");
    expect(removeLast("a:\n  - x#y\n", ["a"])).toBe("a: []\n");
  });

  test("a view takes no add in a document of a kind with no secret list, or one the schema does not place", async () => {
    const text = "apiVersion: v1alpha1\nkind: KubeSpanEndpoints\n---\nmachine:\n  type: worker\n---\napiVersion: v9\nkind: Unknown\n";
    const secrets = await secretFieldsFor("v1.14");
    const schema = await schemaFor("v1.14");
    if (!secrets.list || !schema.form) throw new Error("no list or schema");
    const v = buildConfigView(text, schema, { edits: { secrets } });
    if (!v.ok) throw new Error(v.code);
    expect(v.covered!("doc[0]/extraAnnouncedEndpoints/0")).toBe(false);
    expect(v.covered!("doc[1]/machine/token")).toBe(true);
    expect(v.covered!("doc[2]/x")).toBe(false);
    expect(v.covered!("doc[3]/x")).toBe(false);
  });

  test("an add made against another text of the same shape is refused", () => {
    const n = node("a:\n  - x\n", ["a"]);
    const change = { doc: 0, path: ["a"], at: n.range[0], size: 1, read: "a:\n  - x\n", add: item("y") };
    expect(applyAdd("a:\n  - z\n", change)).toBeUndefined();
  });

  test("an add made against another text is refused", () => {
    const n = node("a:\n  - x\n", ["a"]);
    const change = { doc: 0, path: ["a"], at: n.range[0], size: 1, add: item("y") };
    expect(applyAdd("zz: 1\na:\n  - x\n", change)).toBeUndefined();
    expect(applyAdd("a:\n  - x\n  - w\n", change)).toBeUndefined();
  });

  test("a text that does not parse, and a path the text lacks, take nothing", () => {
    expect(applyAdd("a: [\n", { doc: 0, path: [], at: 0, size: 1, add: pair("k", "v") })).toBeUndefined();
    expect(applyAdd("a: 1\n", { doc: 0, path: ["b"], at: 0, size: 0, add: pair("k", "v") })).toBeUndefined();
  });
});

describe("the paths an add creates", () => {
  test("a list takes the new row at its old length, and what is new below it starts at 0", () => {
    expect(entryPath({ item: { key: "sans", value: { item: { scalar: "x" } } } }, 2)).toEqual(["2", "sans", "0"]);
    expect(entryPath({ key: "k", value: { scalar: "x" } }, 5)).toEqual(["k"]);
  });

  test.each([
    ["doc[0]/a/2", true],
    ["doc[0]/a/2/b", true],
    ["doc[0]/a/2|yaml/b", true],
    ["doc[0]/a", true],
    ["doc[0]", true],
    ["doc[0]/a/1", false],
    ["doc[0]/a/20", false],
    ["doc[0]/a/3", false],
    ["doc[1]/a/2", false],
  ])("a mark %s names what an add of doc[0]/a/2 would create: %s", (mark, names) => {
    expect(namesAdded([mark], "doc[0]/a/2")).toBe(names);
  });
});
