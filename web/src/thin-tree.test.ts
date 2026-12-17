import { describe, expect, test } from "vitest";
import { chosen, MAX_PATHS, pickProblem, pickWords, placesOf, under, type Place } from "./thin-tree.ts";

const STREAM = [
  "machine:",
  "  token: !bwref talos/token",
  "  network:",
  "    hostname: cp1",
  "    nameservers:",
  "      - 1.1.1.1",
  "  env:",
  "    A/B: x",
  "    c~d: y",
  "  shared: &keep",
  "    a: b",
  "  use: *keep",
  "cluster:",
  "  name: orchard",
  "---",
  "kind: Extra",
  "name: example",
  "",
].join("\n");

const all = (ps: readonly Place[]): Place[] => ps.flatMap((p) => [p, ...all(p.children)]);
const find = (ps: readonly Place[], path: string) => all(ps).find((p) => p.path === path);

describe("placesOf", () => {
  const places = placesOf(STREAM);

  test("names each document and each key of a mapping in the syntax the server reads", () => {
    expect(places.map((d) => d.path)).toEqual(["doc[0]", "doc[1]"]);
    expect(places.map((d) => d.label)).toEqual(["Document 1", "Document 2"]);
    const paths = all(places).map((p) => p.path);
    expect(paths).toContain("doc[0]/machine/network");
    expect(paths).toContain("doc[0]/machine/network/hostname");
    expect(paths).toContain("doc[1]/kind");
    // A / and a ~ in a key are escaped as RFC 6901 says, and the label is the key as it is.
    expect(find(places, "doc[0]/machine/env/A~1B")?.label).toBe("A/B");
    expect(find(places, "doc[0]/machine/env/c~0d")?.label).toBe("c~d");
  });

  test("goes through mappings only: a list has no places inside it", () => {
    expect(find(places, "doc[0]/machine/network/nameservers")?.children).toEqual([]);
    expect(all(places).some((p) => p.path.startsWith("doc[0]/machine/network/nameservers/"))).toBe(false);
  });

  test("a place that holds a secret reference is marked, and so is everything above it, never its siblings", () => {
    const held = (path: string) => find(places, path)?.holdsRef;
    expect(held("doc[0]/machine/token")).toBe(true);
    expect(held("doc[0]/machine")).toBe(true);
    expect(held("doc[0]")).toBe(true);
    expect(held("doc[0]/machine/network")).toBe(false);
    expect(held("doc[0]/cluster")).toBe(false);
    expect(held("doc[1]")).toBe(false);
  });

  test("an alias is read as the node it stands for", () => {
    const text = "a: &r !bwref x/y\nb: *r\nc: plain\n";
    const ps = placesOf(text);
    expect(find(ps, "doc[0]/b")?.holdsRef).toBe(true);
    expect(find(ps, "doc[0]/c")?.holdsRef).toBe(false);
  });

  test("text that is not a stream of documents has no places", () => {
    expect(placesOf("a: [unclosed\n")).toEqual([]);
    expect(placesOf("")).toEqual([]);
  });

  test("no value is held: every label is a key or a document name", () => {
    expect(JSON.stringify(places)).not.toContain("1.1.1.1");
    expect(JSON.stringify(places)).not.toContain("orchard");
  });
});

describe("chosen and pickProblem", () => {
  const places = placesOf(STREAM);

  test("a pick under another pick is not sent twice", () => {
    const picked = new Set(["doc[0]/machine/network", "doc[0]/machine/network/hostname", "doc[1]/kind"]);
    expect(chosen(places, picked)).toEqual(["doc[0]/machine/network", "doc[1]/kind"]);
    expect(under("doc[0]/machine/network/hostname", "doc[0]/machine/network")).toBe(true);
    // Control: a sibling whose name starts the same way is not under it.
    expect(under("doc[0]/machine/networks", "doc[0]/machine/network")).toBe(false);
  });

  test("none, too many, and every document are problems; one place is not", () => {
    expect(pickProblem(places, [])).toContain("at least one");
    const many = Array.from({ length: MAX_PATHS + 1 }, (_, i) => `doc[0]/k${i}`);
    expect(pickProblem(places, many)).toContain(`at most ${MAX_PATHS}`);
    expect(pickProblem(places, many.slice(0, MAX_PATHS))).toBeUndefined();
    expect(pickProblem(places, ["doc[0]", "doc[1]"])).toContain("keep at least one");
    expect(pickProblem(places, ["doc[0]"])).toBeUndefined();
    expect(pickProblem(places, ["doc[0]/machine/network"])).toBeUndefined();
  });
});

describe("pickWords", () => {
  test("says a document, and a key by the keys down to it, with no path syntax", () => {
    expect(pickWords("doc[1]")).toBe("Document 2");
    expect(pickWords("doc[0]/machine/network")).toBe("machine › network in document 1");
    expect(pickWords("doc[0]/machine/env/A~1B")).toBe("machine › env › A/B in document 1");
    expect(pickWords("doc[0]/machine/network")).not.toMatch(/doc\[|~/);
    // Control: a path that is not in the syntax says nothing of itself.
    expect(pickWords("somewhere else")).toBe("a place");
  });
});
