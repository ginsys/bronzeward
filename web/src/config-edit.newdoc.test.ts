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
    expect(applyNewDocument("  \n\n", { head, entries: [pair("name", "dummy0")] })).toBe("apiVersion: v1alpha1\nkind: DummyLinkConfig\nname: dummy0\n");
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
