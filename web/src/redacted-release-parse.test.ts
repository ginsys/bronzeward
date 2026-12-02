// Whether the parsed read-only view reads a release's redacted rendered configuration unchanged (docs/design/console-pages.md §2.4,
// ginsys/bronzeward#1352 row 8). The document is what a release's review serves: every secret is a redaction token (compilation §8.3), a
// token can stand as a value, a mapping key or part of a longer text, and a field typed other than string can hold one. Every value is
// synthetic.

import { describe, expect, test } from "vitest";
import { buildConfigView, type DocView, type Node, type Other } from "./config-tree.ts";
import { schemaFor, type FormSchema } from "./talos-schema.ts";

const schema = async (): Promise<FormSchema> => {
  const r = await schemaFor("v1.14");
  if (!r.form) throw new Error(`no schema: ${r.reason}`);
  return r;
};

// The six forms of compilation §8.3 (the member form of the first is `#N`), and the embedded-JSON spelling, which is no token.
const TOKEN = /<redacted(?::[a-z0-9/@#-]+)?>/g;
const count = (s: string) => s.match(TOKEN)?.length ?? 0;

const nodeText = (n: Node): string => {
  switch (n.kind) {
    case "text": return n.text;
    case "ref": return n.name;
    case "secret": return "";
    case "object": return n.fields.map((f) => f.name + "\n" + nodeText(f.node)).join("\n");
    case "list": return n.rows.map(nodeText).join("\n");
    case "map": return n.rows.map((r) => r.key + "\n" + nodeText(r.node)).join("\n");
  }
};
const otherText = (o: Other): string => o.path + "\n" + o.lines;
const docText = (d: DocView): string => [d.heading, ...d.fields.map((f) => f.name + "\n" + nodeText(f.node)), ...d.other.map(otherText)].join("\n");

const DOC = [
  "version: v1alpha1",
  "machine:",
  "  type: worker",
  "  token: <redacted:schema>",
  "  certSANs:",
  "    - <redacted:value>",
  "    - san.example.test",
  "  ca:",
  "    crt: <redacted:schema>",
  "    key: <redacted:paired>",
  "  network:",
  '    hostname: "<redacted>"',
  "  install:",
  "    disk: /dev/sda",
  "    image: registry.example.test/<redacted:value>:v1",
  "    wipe: <redacted:schema>",
  "  nodeLabels:",
  "    team: \"\"",
  "    <redacted:reg/keys@1#1>: <redacted:reg/keys@1#2>",
  "  registries:",
  "    config:",
  "      registry.example.test:",
  "        auth:",
  "          username: ci-pull",
  "          password: <redacted:registry/example-pass@1>",
  "  files:",
  "    - path: /var/etc/synthetic.json",
  "      op: create",
  "      content: |",
  '        {"token":"\\u003credacted:schema\\u003e"}',
  "cluster:",
  "  token: <redacted:cluster/token@2#4>",
  "  controlPlane:",
  "    endpoint: https://192.0.2.10:6443",
  "",
].join("\n");

// The same text with every token replaced by a plain value of the field's own type: the view's reading of an unredacted document.
const PLAIN = DOC.replace('"<redacted>"', "cp-1").replace("registry.example.test/<redacted:value>:v1", "registry.example.test/img:v1").replace("wipe: <redacted:schema>", "wipe: true").replace(TOKEN, "SYNTH");

describe("a release's redacted rendered configuration, read as fields", () => {
  test("parses, and every token of the text is somewhere in the view: as a value, a key, a list row or an Other settings line", async () => {
    const v = buildConfigView(DOC, await schema());
    if (!v.ok) throw new Error(`parse error ${v.code}`);
    expect(v.docs).toHaveLength(1);
    expect(DOC.match(TOKEN)).toHaveLength(11);
    expect(count(v.docs.map(docText).join("\n"))).toBe(count(DOC));
  });

  test("a token in a field the schema lists values for (`machine.type`) moves that key to Other settings with its line, and loses no token", async () => {
    const text = "machine:\n  type: <redacted:schema>\n  token: <redacted:schema>\n";
    const v = buildConfigView(text, await schema());
    if (!v.ok) throw new Error(`parse error ${v.code}`);
    const machine = v.docs[0]!.fields.find((f) => f.name === "machine")!.node;
    if (machine.kind !== "object") throw new Error("machine is not an object");
    expect(machine.fields.map((f) => f.name)).toEqual(["token"]);
    expect(v.docs[0]!.other).toEqual([{ path: "machine/type", lines: "  type: <redacted:schema>" }]);
    expect(count(v.docs.map(docText).join("\n"))).toBe(count(text));
    // The plain value is a field: so the placement of a key can differ between the redacted text and the same text with plain values.
    const plain = buildConfigView("machine:\n  type: worker\n  token: x\n", await schema());
    if (!plain.ok) throw new Error("parse error");
    const pm = plain.docs[0]!.fields.find((f) => f.name === "machine")!.node;
    expect(pm.kind === "object" && pm.fields.map((f) => f.name)).toEqual(["type", "token"]);
  });

  test("reads it as it reads the same document with plain values where each token stands in a string field: the same fields, the same Other settings rows", async () => {
    const [red, plain] = [buildConfigView(DOC, await schema()), buildConfigView(PLAIN, await schema())];
    if (!red.ok || !plain.ok) throw new Error("parse error");
    const shape = (d: DocView) => ({ fields: d.fields.map((f) => [f.name, f.node.kind]), other: d.other.map((o) => o.path) });
    expect(shape(red.docs[0]!)).toEqual(shape(plain.docs[0]!));
    // The keys the schema does not place show their lines as stored, tokens and all.
    expect(red.docs[0]!.other.map((o) => o.path)).toContain("machine/nodeLabels");
    expect(red.docs[0]!.other.find((o) => o.path === "machine/nodeLabels")!.lines).toContain("<redacted:reg/keys@1#1>: <redacted:reg/keys@1#2>");
  });

  test("keeps the keys of the text: each line's key is shown as a field or in an Other settings row", async () => {
    const v = buildConfigView(DOC, await schema());
    if (!v.ok) throw new Error(`parse error ${v.code}`);
    const shown = v.docs.map(docText).join("\n");
    for (const key of ["version", "type", "token", "certSANs", "crt", "hostname", "disk", "image", "wipe", "nodeLabels", "team", "username", "password", "endpoint"]) {
      expect(shown, key).toContain(key);
    }
  });
});
