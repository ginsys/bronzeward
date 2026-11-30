// Hiding a stored copy (persistence and API §3.2.1, ginsys/bronzeward#1084): the words wherever a
// hidden answer is shown, and the hide's form, drawn for a warden and an admin only.

import { createElement as h, type ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, test } from "vitest";
import type { components } from "./api/v1";
import { Change } from "./change.tsx";
import { HIDE_EFFECT, HIDE_REASON_NOTE, HideCopy } from "./hidden.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { ReviewBody } from "./review.tsx";
import { ShellContext, type Role } from "./shell.tsx";
import { HIDDEN, WITHHELD } from "./states.tsx";

const reads: Reads = {
  client: { read: () => new Promise(() => {}) },
  settle: () => false, undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => null,
};
const html = (e: ReactNode, roles: readonly Role[] = ["viewer", "author", "publisher", "warden"]) =>
  renderToStaticMarkup(h(ShellContext, { value: { roles, offline: false } }, h(ReadsProvider, { value: reads }, e)));
const escaped = (s: string) => renderToStaticMarkup(h("i", null, s)).slice(3, -4);

describe("a hidden copy", () => {
  test("the words are the contract's", () => {
    expect(HIDDEN).toBe("A warden hid this stored copy. The value is still stored: rotate it. To keep it out of new releases, import the machine again with its path marked.");
  });

  test("a hidden review names the hide, not redaction", () => {
    const r = { release: "rel_a", machine: "mch_a", mode: "metal", configuration: null, hidden: true, notice: "server text", hostname: { source: "none" }, provenance: [] } as components["schemas"]["ReviewBody"];
    const page = html(h(ReviewBody, { r }));
    expect(page).toContain(escaped(HIDDEN));
    expect(page).not.toContain(WITHHELD);
    expect(page).not.toContain("Provenance");
  });

  test("a hidden diff names the hide", () => {
    const p = { operation: "apply-config", evidence: { diff: { from: "rel_a", to: "rel_b", withheld: true, hidden: true, unified: "", fromFormOnly: false } } } as unknown as components["schemas"]["PlanBody"];
    expect(html(h(Change, { p }))).toContain(escaped(HIDDEN));
  });

  test("the form reads the action and the reason's limit, for a warden only", () => {
    const form = html(h(HideCopy, { id: "ibr_a", hidden: null }));
    expect(form).toContain(escaped(HIDE_EFFECT));
    expect(form).toContain(escaped(HIDE_REASON_NOTE));
    expect(form).toContain("Hide this copy");
    expect(HIDE_REASON_NOTE).toContain("never hold the value");
    expect(html(h(HideCopy, { id: "ibr_a", hidden: null }), ["viewer", "author", "publisher"])).toBe("");
  });

  test("a hidden copy says so to everybody, with its reason where served, and offers no form", () => {
    const hidden = { by: "idn_a", at: "2026-11-30T21:00:00Z", reason: "found a token" };
    const page = html(h(HideCopy, { id: "ibr_a", hidden }), ["viewer", "author"]);
    expect(page).toContain(escaped(HIDDEN));
    expect(page).toContain("found a token");
    expect(page).not.toContain("Hide this copy");
  });
});
