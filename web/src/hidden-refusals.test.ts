// The words of the hide's two refusals (persistence and API §3.2.1).

import { describe, expect, test } from "vitest";
import { wordsOfCode } from "./problems.tsx";
import { HIDDEN } from "./states.tsx";

describe("the hide's refusals", () => {
  test("copy-hidden says what a hidden copy says", () => {
    expect(wordsOfCode("forbidden", "copy-hidden")?.what).toBe(HIDDEN);
  });
  test("already-hidden says nothing changed", () => {
    expect(wordsOfCode("conflict", "already-hidden")?.what).toContain("already hidden");
  });
});
