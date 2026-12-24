import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { binPath } from "./children.ts";
import { expectedVersions, logProblems, versionsLine } from "./two-releases.ts";

// ginsys/bronzeward#1598: a run of two releases must start the builds it names, and fail when its log
// does not show every case passing against them.

// A run of two releases has these set while it builds, and so while it runs these cases.
beforeEach(() => {
  vi.stubEnv("BW_SERVE_DIR", undefined);
  vi.stubEnv("BW_MIGRATE_DIR", undefined);
});
afterEach(() => vi.unstubAllEnvs());

test("BW_SERVE_DIR and BW_MIGRATE_DIR move the two server builds, and nothing else", () => {
  expect(binPath("/r/", "bronzeward")).toBe("/r/bin/bronzeward");
  vi.stubEnv("BW_SERVE_DIR", "/serve");
  vi.stubEnv("BW_MIGRATE_DIR", "/migrate");
  expect(binPath("/r/", "bronzeward")).toBe("/serve/bronzeward");
  expect(binPath("/r/", "bronzeward-interrupt")).toBe("/serve/bronzeward-interrupt");
  expect(binPath("/r/", "bronzeward", "migrate")).toBe("/migrate/bronzeward");
  expect(binPath("/r/", "webhost")).toBe("/r/bin/webhost");
});

test("both expected versions are required", () => {
  expect(() => expectedVersions({})).toThrow("BW_EXPECT_CLIENT_VERSION");
  expect(() => expectedVersions({ BW_EXPECT_CLIENT_VERSION: "v1" })).toThrow("BW_EXPECT_SERVER_VERSION");
  expect(expectedVersions({ BW_EXPECT_CLIENT_VERSION: "v1", BW_EXPECT_SERVER_VERSION: "v2" })).toEqual({ client: "v1", server: "v2" });
});

const log = (...tail: string[]) => ["[chrome 1.0 linux #0-0] Running: chrome on linux", `two releases: console v1, server v2`, ...tail]
  .map((l) => (l.startsWith("[") ? l : `[chrome 1.0 linux #0-0] ${l}`)).join("\n");

test("a run of three passing cases against the named versions has no problem", () => {
  expect(logProblems(log("3 passing (10s)"), "v1", "v2")).toEqual([]);
});

test.each([
  ["a skipped case", ["2 passing (9s)", "1 skipped"], 'want one "3 passing", found 2'],
  ["a failed case", ["3 passing (9s)", "1 failing"], "cases failing"],
  ["a pending case", ["3 passing (9s)", "1 pending"], "cases pending"],
  ["no case at all", [], 'want one "3 passing", found none'],
])("%s fails the run", (_name, tail, problem) => {
  expect(logProblems(log(...tail), "v1", "v2")).toContain(problem);
});

test("other versions than the named ones fail the run", () => {
  expect(logProblems(log("3 passing (10s)"), "v1", "v3")).toEqual([`no line "${versionsLine("v1", "v3")}"`]);
});
