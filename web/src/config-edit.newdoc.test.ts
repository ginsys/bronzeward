// A new document written at the end of a fragment's text (docs/spec/configuration-editing.md §4 item 11; ginsys/bronzeward#1359):
// the identity lines and the entries it was given, after the text as it stood, which is never reprinted. No empty or placeholder
// node is written. Every value is synthetic.

import { describe, expect, test } from "vitest";
import { parseAllDocuments } from "yaml";
import { applyNewDocument, type Entry } from "./config-edit.ts";

const head = { apiVersion: "v1alpha1", kind: "DummyLinkConfig" };
const pair = (key: string, v: string | number | boolean): Entry => ({ key, value: { scalar: v } });
const shapes = (text: string) => parseAllDocuments(text).map((d) => d.toJS());

describe("a new document of a fragment", () => {
  test("empty text takes the document alone, identity lines first", () => {
    expect(applyNewDocument("", { head, entries: [pair("name", "dummy0")] })).toBe("apiVersion: v1alpha1\nkind: DummyLinkConfig\nname: dummy0\n");
  });

  test("a blank text keeps every byte it has, its line ends included, and takes the document after it", () => {
    const body = "apiVersion: v1alpha1\nkind: DummyLinkConfig\nname: dummy0\n";
    expect(applyNewDocument("  \n\n", { head, entries: [pair("name", "dummy0")] })).toBe(`  \n\n${body}`);
    expect(applyNewDocument("  \r\n", { head, entries: [pair("name", "dummy0")] })).toBe(`  \r\n${body.replace(/\n/g, "\r\n")}`);
  });

  test("the new document reads as what was asked: a value that an older YAML reads as another type is refused", () => {
    expect(applyNewDocument("%YAML 1.1\n---\nx: true\n", { head, entries: [pair("name", "yes")] })).toBeUndefined();
    expect(applyNewDocument("x: true\n", { head, entries: [pair("name", "yes")] })).toBe("x: true\n---\napiVersion: v1alpha1\nkind: DummyLinkConfig\nname: yes\n");
  });

  test("the new lines follow the line break the text ends with, not an earlier line's", () => {
    const next = applyNewDocument("# intro\r\nname: original\n", { head, entries: [pair("name", "dummy0")] });
    expect(next).toBe("# intro\r\nname: original\n---\napiVersion: v1alpha1\nkind: DummyLinkConfig\nname: dummy0\n");
  });

  test("a text that holds a lone CR is left to the text editor, never given line breaks of another kind", () => {
    expect(applyNewDocument("# first\r# last\r", { head, entries: [pair("name", "dummy0")] })).toBeUndefined();
    expect(applyNewDocument("# first\r# last", { head, entries: [pair("name", "dummy0")] })).toBeUndefined();
    expect(applyNewDocument("# first\r\n", { head, entries: [pair("name", "dummy0")] })).toBe("# first\r\napiVersion: v1alpha1\r\nkind: DummyLinkConfig\r\nname: dummy0\r\n");
  });

  test("a value with a line or paragraph separator or NEL is refused, as the server's parser reads them as line breaks", () => {
    for (const bad of ["a" + String.fromCharCode(0x2028) + "b", "a" + String.fromCharCode(0x2029) + "b", "a\u0085b"]) expect(applyNewDocument("", { head, entries: [pair("name", bad)] })).toBeUndefined();
    expect(applyNewDocument("", { head, entries: [{ key: "links", value: { item: { scalar: "a" + String.fromCharCode(0x2028) + "b" } } }] })).toBeUndefined();
  });

  test("the identity lines are the head's: an empty one, or an entry that names one, is refused", () => {
    expect(applyNewDocument("", { head: { apiVersion: "", kind: "" }, entries: [] })).toBeUndefined();
    expect(applyNewDocument("", { head: { apiVersion: "v1alpha1", kind: "" }, entries: [] })).toBeUndefined();
    expect(applyNewDocument("", { head: null, entries: [pair("kind", "DummyLinkConfig")] })).toBeUndefined();
    expect(applyNewDocument("", { head: null, entries: [pair("apiVersion", "v1alpha1")] })).toBeUndefined();
    expect(applyNewDocument("", { head, entries: [pair("kind", "Other")] })).toBeUndefined();
  });

  test("a text of one document keeps its bytes and gains a separator and the document", () => {
    const old = "# header SYNTH\nmachine:\n  type: worker # tail\n";
    const next = applyNewDocument(old, { head, entries: [pair("name", "dummy0")] })!;
    expect(next.startsWith(old)).toBe(true);
    expect(next).toBe(`${old}---\napiVersion: v1alpha1\nkind: DummyLinkConfig\nname: dummy0\n`);
    expect(shapes(next)).toHaveLength(2);
  });

  test("a text with no final line break gets one before the separator", () => {
    const next = applyNewDocument("machine:\n  type: worker", { head, entries: [pair("name", "dummy0")] })!;
    expect(next).toBe("machine:\n  type: worker\n---\napiVersion: v1alpha1\nkind: DummyLinkConfig\nname: dummy0\n");
  });

  test("a text with CRLF line ends gets CRLF line ends", () => {
    const next = applyNewDocument("machine:\r\n  type: worker\r\n", { head, entries: [pair("name", "dummy0")] })!;
    expect(next).toBe("machine:\r\n  type: worker\r\n---\r\napiVersion: v1alpha1\r\nkind: DummyLinkConfig\r\nname: dummy0\r\n");
  });

  test("a comment-only text keeps its comment and gets the document, with no empty document before it", () => {
    const next = applyNewDocument("# only a note SYNTH\n", { head, entries: [pair("name", "dummy0")] })!;
    expect(next.startsWith("# only a note SYNTH\n")).toBe(true);
    expect(shapes(next).filter((s) => s !== null)).toEqual([{ apiVersion: "v1alpha1", kind: "DummyLinkConfig", name: "dummy0" }]);
  });

  test("a list, a number, a boolean, a reference and a value that reads as another type", () => {
    const next = applyNewDocument("", {
      head: { apiVersion: "v1alpha1", kind: "BondConfig" },
      entries: [pair("name", "123"), pair("up", true), pair("mtu", 1500), { key: "links", value: { item: { scalar: "eth0" } } }, { key: "privateKey", value: { reference: "reg/wg-key" } }],
    })!;
    expect(next).toBe("apiVersion: v1alpha1\nkind: BondConfig\nname: '123'\nup: true\nmtu: 1500\nlinks:\n  - eth0\nprivateKey: !bwref reg/wg-key\n");
    expect(shapes(next)[0]).toMatchObject({ name: "123", up: true, mtu: 1500, links: ["eth0"] });
  });

  test("the legacy document has no identity lines, and holds at least one setting", () => {
    const entry: Entry = { key: "machine", value: { key: "type", value: { scalar: "worker" } } };
    expect(applyNewDocument("apiVersion: v1alpha1\nkind: A\nname: b\n", { head: null, entries: [entry] })).toBe("apiVersion: v1alpha1\nkind: A\nname: b\n---\nmachine:\n  type: worker\n");
    expect(applyNewDocument("", { head: null, entries: [] })).toBeUndefined();
  });

  test("nothing empty or placeholder is written", () => {
    expect(applyNewDocument("", { head, entries: [pair("name", "")] })).toBeUndefined();
    expect(applyNewDocument("", { head, entries: [{ key: "links", value: { item: { scalar: "" } } }] })).toBeUndefined();
    expect(applyNewDocument("", { head, entries: [{ key: "privateKey", value: { reference: "Not A Name" } }] })).toBeUndefined();
  });

  test("a text the parser reads with an error, or a key that cannot be written, takes nothing", () => {
    expect(applyNewDocument("a: [unclosed\n", { head, entries: [pair("name", "x")] })).toBeUndefined();
    expect(applyNewDocument("", { head, entries: [pair("bad|key", "x")] })).toBeUndefined();
    expect(applyNewDocument("", { head, entries: [pair("a", "x"), pair("a", "y")] })).toBeUndefined();
  });
});
