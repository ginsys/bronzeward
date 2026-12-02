// @vitest-environment happy-dom
// A redaction token in the parsed fields is a badge and never a value (docs/design/console-pages.md §2.4, ginsys/bronzeward#1352
// row 8): the fields of a release's redacted configuration draw each token as a badge that says what it is, wherever the view puts it
// (a value, a map key, a list row, the raw lines of Other settings), and a view given no `show` draws as it did. Every value is synthetic.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { ConfigFields } from "./config-fields.tsx";
import { buildConfigView, type DocView } from "./config-tree.ts";
import { Marked } from "./redaction.tsx";
import { schemaFor } from "./talos-schema.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const TEXT = [
  "version: v1alpha1",
  "machine:",
  "  type: worker",
  "  token: <redacted:schema>",
  "  certSANs:",
  "    - <redacted:value>",
  "    - san.example.test",
  "  ca:",
  "    crt: <redacted:registry/example-ca@3>",
  "  network:",
  '    hostname: "<redacted>"',
  "cluster:",
  "  etcd:",
  "    extraArgs:",
  "      <redacted:reg/args@1#1>: <redacted:reg/args@1#2>",
  "      plain-key: plain-value",
  "",
].join("\n");

const docsOf = async (text: string): Promise<readonly DocView[]> => {
  const s = await schemaFor("v1.14");
  if (!s.form) throw new Error("no schema");
  const v = buildConfigView(text, s);
  if (!v.ok) throw new Error("parse error");
  return v.docs;
};

describe("redaction tokens in the parsed fields", () => {
  let box: HTMLDivElement;
  let root: Root;
  beforeEach(() => {
    box = document.createElement("div");
    document.body.append(box);
    root = createRoot(box);
  });
  afterEach(async () => {
    await act(async () => root.unmount());
    box.remove();
  });
  const draw = async (text: string, shown: boolean) => {
    const docs = await docsOf(text);
    await act(async () => root.render(h(ConfigFields, { docs, label: "Rendered configuration, parsed", ...(shown && { show: (t: string) => h(Marked, { text: t }) }) })));
  };
  const badges = () => [...box.querySelectorAll(".badge")].map((b) => b.textContent);

  test("each token is one badge that says what it is, wherever the view puts it: a value, a list row, a map key and its value, a raw line", async () => {
    await draw(TEXT, true);
    // In the order the view draws them: the fields of each group, then the Other settings rows.
    expect(badges()).toEqual([
      "[secret, marked by the pinned machinery]",
      "[secret, a copy of a resolved value]",
      "[secret registry/example-ca, version 3]",
      "[secret reg/args, version 1, member 1]",
      "[secret reg/args, version 1, member 2]",
      "[redacted]",
    ]);
  });

  test("no token is drawn as text: the page's text holds none of its characters, only the badges' words", async () => {
    await draw(TEXT, true);
    expect(box.textContent).not.toContain("<redacted");
    expect(box.textContent).toContain("[secret registry/example-ca, version 3]");
    expect(box.textContent).toContain("san.example.test");
    expect(box.textContent).toContain("plain-key");
  });

  test("a view given no `show` draws as before: the token is the text, and each field has its help text", async () => {
    await draw(TEXT, false);
    expect(badges()).toEqual([]);
    expect(box.textContent).toContain("<redacted:schema>");
    expect(box.querySelectorAll(".help").length).toBeGreaterThan(0);
  });

  test("`help: false` leaves out the help text of fields and groups and nothing else", async () => {
    const docs = await docsOf(TEXT);
    await act(async () => root.render(h(ConfigFields, { docs, label: "Rendered configuration, parsed", help: false })));
    expect(box.querySelectorAll(".help")).toHaveLength(0);
    expect(box.querySelectorAll("[aria-describedby]")).toHaveLength(0);
    expect(box.textContent).toContain("<redacted:schema>");
    expect(box.querySelectorAll("dt").length).toBeGreaterThan(3);
  });
});
