import { readdirSync, readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { expect, test } from "vitest";
import { authSpecs, halves } from "./auth-shards.ts";

const auth = fileURLToPath(new URL("./auth/", import.meta.url));
// two-releases needs the versions of two builds and runs only by name (auth.conf.ts excludes it).
const onDisk = readdirSync(auth)
  .filter((f) => f.endsWith(".e2e.ts") && f !== "two-releases.e2e.ts")
  .map((f) => f.slice(0, -".e2e.ts".length))
  .sort();

// Apart from two-releases, a file in neither half would run in no CI job. driver-controls is the one
// file that both halves run.
test("the two halves run every AUTH spec file once, and driver-controls in both", () => {
  expect(Object.keys(halves)).toEqual(["1", "2"]);
  const controls = "./driver-controls.e2e.ts";
  expect([...authSpecs(undefined, "1"), ...authSpecs(undefined, "2")].sort()).toEqual(
    [controls, controls, ...onDisk.map((n) => `./auth/${n}.e2e.ts`)].sort(),
  );
});

// A half that the job's matrix leaves out would run nowhere.
test("the browser-auth job runs both halves", () => {
  const ci = readFileSync(fileURLToPath(new URL("../../.github/workflows/ci.yml", import.meta.url)), "utf8");
  expect(ci).toContain(`shard: [${Object.keys(halves).join(", ")}]\n`);
  expect(ci).toContain("BW_SHARD: ${{ matrix.shard }}\n");
});

test("BW_SHARD picks a half and BW_SPECS wins over it", () => {
  expect(authSpecs(undefined, undefined)).toEqual(["./driver-controls.e2e.ts", "./auth/*.e2e.ts"]);
  expect(authSpecs(undefined, "")).toEqual(authSpecs(undefined, undefined));
  expect(authSpecs(undefined, "2")).toEqual(["./driver-controls.e2e.ts", ...(halves["2"] ?? []).map((s) => `./auth/${s}.e2e.ts`)]);
  expect(authSpecs("shell,rules", "1")).toEqual(["./auth/shell.e2e.ts", "./auth/rules.e2e.ts"]);
  expect(() => authSpecs(undefined, "3")).toThrow("BW_SHARD=3");
});
