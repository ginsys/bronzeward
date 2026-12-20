// The window of an apply start (ginsys/bronzeward#1514): what the two fields mean, and the words for an instant.

import { describe, expect, test } from "vitest";
import { instant, span, WINDOW_BOTH, WINDOW_NO_TIME, WINDOW_ORDER, windowFor, windowOf, windowRefused } from "./window.ts";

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

describe("the window for the server the page talks to", () => {
  test("a server below revision 45 is refused a window, and a start now is not", () => {
    expect(windowFor("2026-12-20T02:00", "2026-12-20T03:30", 44)).toEqual({ kind: "problem", text: windowRefused(44) });
    expect(windowFor("", "", 44)).toEqual({ kind: "now" });
  });
  test("revision 45, or one not read yet, takes the window", () => {
    expect(windowFor("2026-12-20T02:00", "2026-12-20T03:30", 45).kind).toBe("window");
    expect(windowFor("2026-12-20T02:00", "2026-12-20T03:30", undefined).kind).toBe("window");
  });
  test("a problem with the fields is named before the revision is", () => {
    expect(windowFor("2026-12-20T02:00", "", 44)).toEqual({ kind: "problem", text: WINDOW_BOTH });
  });
});

describe("an instant in words", () => {
  test("it is said in this time zone and in UTC", () => {
    expect(instant("2026-12-20T01:00:00Z")).toMatch(/^2026-12-20 \d\d:\d\d \S+ \(2026-12-20 01:00 UTC\)$/);
    expect(span({ from: "2026-12-20T01:00:00Z", until: "2026-12-20T02:30:00Z" })).toMatch(/^from .*\(2026-12-20 01:00 UTC\) until .*\(2026-12-20 02:30 UTC\)$/);
  });
  // A window made from the command line in seconds must not read as an empty one.
  test("seconds are shown where the instant has them", () => {
    expect(span({ from: "2026-12-20T02:00:10Z", until: "2026-12-20T02:00:50Z" })).toMatch(/^from .*\(2026-12-20 02:00:10 UTC\) until .*\(2026-12-20 02:00:50 UTC\)$/);
  });
  // A window of a fraction of a second is valid at the server, which keeps microseconds: it must not read as 02:00 until 02:00.
  test("a fraction of a second is shown as the server holds it", () => {
    expect(span({ from: "2026-12-20T02:00:00.100Z", until: "2026-12-20T02:00:00.900000Z" })).toMatch(/^from .*\(2026-12-20 02:00:00\.1 UTC\) until .*\(2026-12-20 02:00:00\.9 UTC\)$/);
    expect(instant("2026-12-20T02:00:00.123456Z")).toContain("(2026-12-20 02:00:00.123456 UTC)");
    expect(instant("2026-12-20T02:00:00.000000Z")).toContain("(2026-12-20 02:00 UTC)");
  });
});
