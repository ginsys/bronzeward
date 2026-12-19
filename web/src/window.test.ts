// The window of an apply start (ginsys/bronzeward#1514): what the two fields mean, and the words for an instant.

import { describe, expect, test } from "vitest";
import { instant, span, WINDOW_BOTH, WINDOW_NO_TIME, WINDOW_ORDER, windowOf } from "./window.ts";

describe("the start form's two fields", () => {
  test("neither field means apply now", () => {
    expect(windowOf("", "")).toEqual({ kind: "now" });
  });
  test("both fields make a window, sent as UTC instants", () => {
    const got = windowOf("2026-12-20T02:00", "2026-12-20T03:30");
    expect(got.kind).toBe("window");
    if (got.kind !== "window") return;
    expect(new Date(got.window.from).getTime()).toBe(new Date("2026-12-20T02:00").getTime());
    expect(got.window.until).toMatch(/Z$/);
    expect(new Date(got.window.until).getTime() - new Date(got.window.from).getTime()).toBe(90 * 60_000);
  });
  test("one field, an unreadable one and an end that is not after the start are refused with their reason", () => {
    expect(windowOf("2026-12-20T02:00", "")).toEqual({ kind: "problem", text: WINDOW_BOTH });
    expect(windowOf("", "2026-12-20T02:00")).toEqual({ kind: "problem", text: WINDOW_BOTH });
    expect(windowOf("tomorrow", "2026-12-20T02:00")).toEqual({ kind: "problem", text: WINDOW_NO_TIME });
    expect(windowOf("2026-12-20T03:00", "2026-12-20T02:00")).toEqual({ kind: "problem", text: WINDOW_ORDER });
    expect(windowOf("2026-12-20T02:00", "2026-12-20T02:00")).toEqual({ kind: "problem", text: WINDOW_ORDER });
  });
});

describe("an instant in words", () => {
  test("it is said in this time zone and in UTC", () => {
    expect(instant("2026-12-20T01:00:00Z")).toMatch(/^2026-12-20 \d\d:\d\d \S+ \(2026-12-20 01:00 UTC\)$/);
    expect(span({ from: "2026-12-20T01:00:00Z", until: "2026-12-20T02:30:00Z" })).toMatch(/^from .*\(2026-12-20 01:00 UTC\) until .*\(2026-12-20 02:30 UTC\)$/);
  });
});
