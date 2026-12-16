// The Chrome and Edge capabilities of wdio.conf.ts, read from its own config with no browser started
// (ginsys/bronzeward#1438): a local run must never open the desktop's password wallet.
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const LEGS = ["chrome", "chrome-previous", "edge", "edge-previous"];
const KEYS = ["BW_WEB_CANARY", "BW_BROWSERS", "BW_BROWSER_PROFILES", "BW_HEADED"];

describe("wdio.conf.ts capabilities", () => {
  const saved = Object.fromEntries(KEYS.map((k) => [k, process.env[k]]));
  let profiles: string;

  beforeEach(() => {
    // The profile directory is the test's own, so that importing the config makes none of its own.
    profiles = mkdtempSync(`${tmpdir()}/bw-wdio-capabilities-`);
    process.env["BW_WEB_CANARY"] = "BWSYNTH-capabilities-test";
    process.env["BW_BROWSERS"] = LEGS.join(",");
    process.env["BW_BROWSER_PROFILES"] = profiles;
    delete process.env["BW_HEADED"];
    vi.resetModules();
  });

  afterEach(() => {
    for (const k of KEYS) {
      if (saved[k] === undefined) delete process.env[k];
      else process.env[k] = saved[k];
    }
    rmSync(profiles, { recursive: true, force: true });
  });

  async function chromiumArgsOfEachLeg(): Promise<Record<string, string[]>> {
    const { config } = await import("./wdio.conf.ts");
    const capabilities = config.capabilities as WebdriverIO.Capabilities[];
    expect(capabilities).toHaveLength(LEGS.length);
    return Object.fromEntries(capabilities.map((c, i) => {
      const options = c.browserName === "chrome" ? c["goog:chromeOptions"] : c["ms:edgeOptions"];
      return [LEGS[i]!, options?.args ?? []];
    }));
  }

  it("starts every Chrome and Edge leg with the basic password store, headless", async () => {
    const args = await chromiumArgsOfEachLeg();
    for (const leg of LEGS) expect(args[leg], leg).toEqual(["--password-store=basic", "--headless=new"]);
  });

  it("starts every Chrome and Edge leg with the basic password store, headed", async () => {
    process.env["BW_HEADED"] = "1";
    const args = await chromiumArgsOfEachLeg();
    for (const leg of LEGS) expect(args[leg], leg).toEqual(["--password-store=basic"]);
  });
});
