// The window of an apply start (ginsys/bronzeward#1514): what the two fields mean, and the words for an instant.

import { afterAll, beforeAll, describe, expect, test } from "vitest";
import { instant, partlyTyped, span, WINDOW_BOTH, WINDOW_GAP, WINDOW_NO_TIME, WINDOW_ORDER, windowFor, windowOf, windowRefused, ruleWindowOf, ruleWindowReading, ruleWindowRefused, RULE_WINDOW_FROM, RULE_WINDOW_SAME, RULE_WINDOW_UNTIL, RULE_WINDOW_ZONE } from "./window.ts";

describe("the start form's two fields", () => {
  test("neither field means apply now", () => {
    expect(windowOf("", "")).toEqual({ kind: "now" });
  });
  // A field typed in part holds no value, and the browser says so by validity.badInput; a field it has no word for is not one.
  test("a field typed in part is told from one that is empty", () => {
    const field = (badInput: boolean) => ({ validity: { badInput } }) as never;
    expect(partlyTyped(field(true), field(true))).toBe(true);
    expect(partlyTyped(field(false), field(true))).toBe(true);
    expect(partlyTyped(field(false), field(false))).toBe(false);
    expect(partlyTyped(null, undefined)).toBe(false);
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

// A time the clocks skip is refused, not moved an hour forward: in Europe/Amsterdam the clocks went from 02:00 to 03:00 on 2027-03-28.
describe("a time inside a spring clock change", () => {
  const was = process.env.TZ;
  beforeAll(() => { process.env.TZ = "Europe/Amsterdam"; });
  afterAll(() => { if (was === undefined) delete process.env.TZ; else process.env.TZ = was; });
  test("a time that does not exist in the zone is refused, at either end", () => {
    expect(new Date("2027-03-28T02:15").getHours()).toBe(3); // the control: Date moves it, so the zone is really in force
    expect(windowOf("2027-03-28T02:15", "2027-03-28T02:45")).toEqual({ kind: "problem", text: WINDOW_GAP });
    expect(windowOf("2027-03-28T01:15", "2027-03-28T02:45")).toEqual({ kind: "problem", text: WINDOW_GAP });
    expect(windowOf("2027-03-28T01:15", "2027-03-28T03:45")).toMatchObject({ kind: "window" });
  });
  test("a time that exists, before and after the gap, is a window", () => {
    expect(windowOf("2027-03-28T01:30", "2027-03-28T03:00").kind).toBe("window");
    expect(windowOf("2027-03-28T03:00", "2027-03-28T04:00").kind).toBe("window");
  });
  test("a text with a zone of its own is no case", () => {
    expect(windowOf("2027-03-28T01:15:00Z", "2027-03-28T03:45:00Z").kind).toBe("window");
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

describe("the rule form's window (ginsys/bronzeward#1528)", () => {
  const zone = "Europe/Brussels";
  test("off means a rule that sends at once, whatever the fields hold", () => {
    expect(ruleWindowOf(false, "", "", "", 46)).toEqual({ kind: "none" });
    expect(ruleWindowOf(false, "02:00", "04:00", zone, 44)).toEqual({ kind: "none" });
  });
  test("on takes two times of day and a zone, and a window may cross midnight", () => {
    expect(ruleWindowOf(true, "02:00", "04:00", zone, 46)).toEqual({ kind: "window", window: { from: "02:00", until: "04:00", timeZone: zone } });
    expect(ruleWindowOf(true, "22:00", "04:00", zone, 46)).toMatchObject({ kind: "window" });
  });
  test("a field not given, two equal times and a blank zone are named", () => {
    expect(ruleWindowOf(true, "", "04:00", zone, 46)).toEqual({ kind: "problem", text: RULE_WINDOW_FROM });
    expect(ruleWindowOf(true, "02:00", "", zone, 46)).toEqual({ kind: "problem", text: RULE_WINDOW_UNTIL });
    expect(ruleWindowOf(true, "02:00", "02:00", zone, 46)).toEqual({ kind: "problem", text: RULE_WINDOW_SAME });
    expect(ruleWindowOf(true, "02:00", "04:00", "  ", 46)).toEqual({ kind: "problem", text: RULE_WINDOW_ZONE });
  });
  test("a server below revision 46 refuses it before anything is sent; a revision not read yet is no refusal", () => {
    expect(ruleWindowOf(true, "02:00", "04:00", zone, 45)).toEqual({ kind: "problem", text: ruleWindowRefused(45) });
    expect(ruleWindowOf(true, "02:00", "04:00", zone, undefined)).toMatchObject({ kind: "window" });
  });
  test("a rule plan's window reads as the rule's, not as a start", () => {
    const w = (state: "before" | "open" | "closed") => ({ from: "2026-12-21T01:00:00Z", until: "2026-12-21T03:00:00Z", state });
    expect(ruleWindowReading(w("before"))).toMatch(/^The rule's window has not opened: .*Nobody starts a plan a rule approved\./);
    expect(ruleWindowReading(w("before"))).toContain("make a plan no rule approves (the apply page makes one), then approve it and start it.");
    expect(ruleWindowReading(w("before"))).not.toContain("window you give");
    expect(ruleWindowReading(w("open"))).toContain("A send begun just before the end can finish after it");
    expect(ruleWindowReading(w("open"))).toContain("the plan waits for the next while the plan and the rule last");
    expect(ruleWindowReading(w("open"))).not.toContain("not committed");
    expect(ruleWindowReading(w("closed"))).toContain("will not be");
  });
});
