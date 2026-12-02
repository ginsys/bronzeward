// ginsys/bronzeward#1353, part B: a guard over the web sources, as text. No console file that is not a test shortens the identifier
// of a fragment, profile or assignment revision for display (`short(` on an expression that names one): such a place says
// "revision n" through `revisionWords`, or through `RevisionNumber` where it holds only the identifier.
//
// What this does NOT prove: it reads source text, not what a page draws. A revision shown some other way (a template string
// that interpolates an identifier directly, a `title` attribute is allowed) passes it. The mounted tests of each page assert the
// words; this file only stops the commonest regression, a new `short(…revision…)`.

import { readdirSync, readFileSync } from "node:fs";
import { describe, expect, test } from "vitest";

const dir = new URL(".", import.meta.url);
const sources = readdirSync(dir).filter((f) => /\.tsx?$/.test(f) && !/\.test\.tsx?$/.test(f) && !f.endsWith(".d.ts"));

// Revisions the console does not number as "revision n" (design: console-pages §3): an import base revision, a draft's own
// counter and the adoption, timeline, plan and baseline counters. Their files may shorten their own identifiers.
const ALLOWED = new Set(["imports.tsx"]);

describe("no console source shortens a revision identifier for display", () => {
  test("the sources were found", () => {
    expect(sources.length).toBeGreaterThan(50);
    expect(sources).toContain("resources.tsx");
  });

  test("`short(` is never applied to a revision expression, outside the allowed files", () => {
    const found: string[] = [];
    for (const f of sources) {
      if (ALLOWED.has(f)) continue;
      readFileSync(new URL(f, dir), "utf8").split("\n").forEach((line, i) => {
        if (/\bshort\([^)]*(revision|\brev\b|\bRevision\b)/.test(line)) found.push(`${f}:${i + 1}: ${line.trim()}`);
      });
    }
    expect(found).toEqual([]);
  });

  test("the control: the pattern finds what it is meant to", () => {
    const pattern = /\bshort\([^)]*(revision|\brev\b|\bRevision\b)/;
    expect(pattern.test("<code>{short(c.revision)}</code>")).toBe(true);
    expect(pattern.test("`${short(f.data.revision)}`")).toBe(true);
    expect(pattern.test("short(machine)")).toBe(false);
  });
});
