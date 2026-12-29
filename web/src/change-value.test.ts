// The field a setting is typed in and the YAML the page sends for what stands in it (ginsys/bronzeward#1731).

import { describe, expect, test } from "vitest";
import { parseDocument } from "yaml";
import { fieldFor, typed } from "./change-value.ts";
import type { Takes } from "./config-tree.ts";

const string: Takes = { type: "string" };
const integer: Takes = { type: "integer" };
const boolean: Takes = { type: "boolean" };
const choice: Takes = { type: "string", choices: ["none", "iptables", "true"] };
const list: Takes = { type: "list", item: { type: "string" } };
const read = (yaml: string | undefined): unknown => parseDocument(yaml!).toJS();

describe("what a person types as text reaches the server as that text", () => {
  test.each(["standard", "/var/lib/x", "true", "false", "null", "110", "-3", "1.10", "0b101", "1_000", "2026-01-01", ".inf", "~", "<<", "=", "a: b", "a #b", "[x]", "!bw", "'q'", "  spaced ", "two\nlines\n", ""])("%j", (value) => {
    const field = fieldFor(string, '"old"');
    const sent = typed(field, value);
    expect(sent).toHaveProperty("yaml");
    expect(read((sent as { yaml: string }).yaml)).toBe(value);
  });

  test("plain only where it starts with a letter or a slash and reads back; else double-quoted", () => {
    const field = fieldFor(string, "x");
    const sent = (v: string) => (typed(field, v) as { yaml: string }).yaml;
    expect([sent("standard"), sent("/var/lib"), sent("true"), sent("110"), sent("~"), sent("<<")]).toEqual(["standard", "/var/lib", '"true"', '"110"', '"~"', '"<<"']);
  });

  test("a line separator, which no YAML text can hold as it is, is refused", () => {
    expect(typed(fieldFor(string, "x"), "a\u2028b")).toHaveProperty("refused");
  });
});

describe("each kind starts at the value and sends it back unchanged", () => {
  test.each<[string, Takes | undefined, string, string, string]>([
    ["text", string, "standard", "text", "standard"],
    ["quoted number as text", string, '"110"', "text", "110"],
    ["block text", string, "|\n  a\n  b\n", "lines", "a\nb\n"],
    ["whole number", integer, "110", "whole", "110"],
    ["yes or no", boolean, "true", "choice", "true"],
    ["choice", choice, "iptables", "choice", "iptables"],
    ["list", list, "- ntp.example\n- time.example\n", "list", "ntp.example\ntime.example"],
    ["empty list", list, "[]", "list", ""],
    ["block of settings", undefined, "a: 1\n", "yaml", "a: 1\n"],
    ["a text the schema does not describe", undefined, '"110"', "text", "110"],
  ])("%s", (_, takes, shown, kind, text) => {
    const field = fieldFor(takes, shown);
    expect([field.kind, field.text]).toEqual([kind, text]);
    expect(typed(field, field.text)).toEqual({ yaml: shown });
  });

  test.each<[string, Takes, string]>([
    ["a plain number where text is taken", string, "110"],
    ["a hexadecimal number", integer, "0x10"],
    ["yes where yes or no is taken", boolean, "yes"],
    ["a value that is none of the choices", choice, "nft"],
    ["a list with a block in it", list, "- a: 1\n"],
    ["a tagged value", string, "!!str 110"],
    ["a character that is not shown", string, "a\u202eb"],
  ])("%s is shown as YAML", (_, takes, shown) => {
    expect(fieldFor(takes, shown).kind).toBe("yaml");
  });

  test("a character that is not shown does not reach the field", () => {
    expect(fieldFor(string, "a\u202eb").text).not.toContain("\u202e");
  });
});

// Where the schema says nothing, the shown value decides, read as the server's YAML reader reads it.
describe("a setting the schema does not describe", () => {
  test("a sysctl shown as text goes back as text", () => {
    const field = fieldFor(undefined, '"1"');
    expect([field.kind, field.text]).toEqual(["text", "1"]);
    expect(typed(field, "0")).toEqual({ yaml: '"0"' });
  });

  test.each(["yes", "No", "on", "OFF", "y", "n"])("a typed %s stays text", (value) => {
    expect(typed(fieldFor({ type: "string" }, undefined), value)).toEqual({ yaml: `"${value}"` });
  });

  test("a list of texts gets the list field", () => {
    const field = fieldFor(undefined, "- time.example\n- 192.0.2.7\n");
    expect([field.kind, field.text]).toEqual(["list", "time.example\n192.0.2.7"]);
    expect(typed(field, "a.example")).toEqual({ yaml: "- a.example\n" });
  });

  test.each(["standard", "/var/lib/x", "192.0.2.7", '"yes"', "'110'", "|\n  a\n  b\n", "2026-1widget", "2026-12-29-a", "2026-12-29 tomorrow", "2026-12-2_9", "o_n"])("%j is text", (shown) => {
    expect(["text", "lines"]).toContain(fieldFor(undefined, shown).kind);
  });

  test("a list of texts with an underscore in them stays a list of texts", () => {
    expect(fieldFor(undefined, "- o_n\n").kind).toBe("list");
  });

  test.each(["1", "1.5", "true", "yes", "No", "ON", "off", "y", "N", "1_000", "0b101", "2026-01-01", "2026-12-29T10:00:00Z", "1e1_0", "1e_10", "2026-12-29 10:00:00", '""', "[]", "- 1\n", "- on\n", "- ''\n", "a: 1\n", "!!str x", undefined])("%j gets the YAML box", (shown) => {
    expect(fieldFor(undefined, shown).kind).toBe("yaml");
  });
});

describe("a new value", () => {
  test("a whole number, a choice, a list and YAML are written as their kind", () => {
    expect(typed(fieldFor(integer, undefined), " 42 ")).toEqual({ yaml: "42" });
    expect(typed(fieldFor(boolean, undefined), "false")).toEqual({ yaml: "false" });
    expect(typed(fieldFor(choice, undefined), "true")).toEqual({ yaml: '"true"' });
    expect(read((typed(fieldFor(list, undefined), "a\n\n 110 \n") as { yaml: string }).yaml)).toEqual(["a", "110"]);
    expect(read((typed(fieldFor(list, "- a\n"), "") as { yaml: string }).yaml)).toEqual([]);
    expect(typed(fieldFor(undefined, undefined), "a: 1")).toEqual({ yaml: "a: 1" });
  });

  test.each<[Takes | undefined, string, string]>([
    [integer, "1.5", "Type a whole number."],
    [integer, "", "Type a value."],
    [boolean, "", "Choose a value."],
    [list, "", "Type a value."],
    [string, "", "Type a value."],
    [undefined, "  ", "Type a value."],
  ])("nothing or the wrong kind is not sent", (takes, text, refused) => {
    expect(typed(fieldFor(takes, undefined), text)).toEqual({ refused });
  });
});

test.each<[string, string]>([
  ["a\u0007b", '"a\\u0007b"'],
  ["a\u007fb", '"a\\u007fb"'],
  ["a\u009fb", '"a\\u009fb"'],
])("a control character is written as its escape: %j", (value, yaml) => {
  expect(typed(fieldFor({ type: "string" }, undefined), value)).toEqual({ yaml });
});

test.each<[string, Takes | undefined]>([["a text", { type: "string" }], ["no schema", undefined]])("a value that cannot be shown as it is does not start the field: %s", (_, takes) => {
  expect(fieldFor(takes, '"a\u202eb"')).toEqual({ kind: "yaml", text: "", from: undefined });
});
