// The words of the hide's two refusals (persistence and API §3.2.1).

import { describe, expect, test } from "vitest";
import { wordsOfCode } from "./problems.tsx";
import { HIDDEN } from "./states.tsx";

describe("the hide's refusals", () => {
  test("copy-hidden says what a hidden copy says", () => {
    expect(wordsOfCode("forbidden", "copy-hidden")?.what).toBe(HIDDEN);
  });
  // A hide adds a refusal and grants no read: a file import stays its importer's.
  test("copy-hidden promises no warden a read they did not have", () => {
    expect(wordsOfCode("forbidden", "copy-hidden")?.next).toBe("Nothing needs doing here. A warden or an admin may read it, if they could read it before.");
  });
  test("already-hidden says nothing changed", () => {
    expect(wordsOfCode("conflict", "already-hidden")?.what).toContain("already hidden");
  });
});
