// ginsys/bronzeward#1353, part 3: the shared link and identifier helpers of list.tsx show no identifier on any page
// (docs/design/console-pages.md §6): a link with no text of its own says its name is unavailable, an identifier whose
// prefix no page claims says the same, and no element carries the identifier as a title. A page needs no wrapper for it.

import { createElement as h, type ReactElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, test } from "vitest";
import { Id, NAME_UNAVAILABLE, type Reads, ReadsProvider, Ref, RuleWord } from "./list.tsx";

const MCH = "mch_k2pq3rstuvwxyz234567abcdef";
const RUL = "rul_k2pq3rstuvwxyz234567abcdef";
const OTHER = "zzz_k2pq3rstuvwxyz234567abcdef";

const reads = { client: { read: async () => ({ kind: "transport" }) }, settle: () => false, undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: () => "FAILED" } as unknown as Reads;
const html = (el: ReactElement) => renderToStaticMarkup(h(ReadsProvider, { value: reads }, el));

describe("the shared helpers write no identifier", () => {
  test("a link with no text says its name is unavailable, and has no title", () => {
    const out = html(h(Ref, { to: `/machines/${MCH}` }));
    expect(out).toContain(`href="/machines/${MCH}"`);
    expect(out).toContain(`>${NAME_UNAVAILABLE}</a>`);
    expect(out).not.toContain("title=");
    expect(out.replace(`/machines/${MCH}`, "")).not.toContain("mch_");
  });

  test("a link with text keeps the text and has no title", () => {
    const out = html(h(Ref, { to: `/machines/${MCH}` }, "worker-1"));
    expect(out).toContain(">worker-1</a>");
    expect(out).not.toContain("title=");
  });

  test("an identifier whose prefix no page claims says its name is unavailable, never a shortened one", () => {
    const out = html(h(Id, { id: OTHER }));
    expect(out).toBe(NAME_UNAVAILABLE);
  });

  test("an identifier with a page is a link with no title and no identifier in its text", () => {
    const out = html(h(Id, { id: MCH }));
    expect(out).not.toContain("title=");
    expect(out.replace(`/machines/${MCH}`, "")).not.toContain("mch_");
  });

  test("the word rule links its page and is followed by no identifier", () => {
    const out = html(h(RuleWord, { id: RUL }));
    expect(out).not.toContain("title=");
    expect(out.replace(`/rules/${RUL}`, "")).not.toContain("rul_");
    expect(html(h(RuleWord, { id: OTHER }))).not.toContain("zzz_");
  });

  test("the control: the check sees an identifier that is there", () => {
    expect(html(h("span", { title: MCH }, MCH))).toContain("mch_");
  });
});
