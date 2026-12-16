// The arguments every Chrome and Edge session of the harness starts with (ginsys/bronzeward#1438).
import { describe, expect, it } from "vitest";
import { chromiumArgs } from "./chromium-args.ts";

describe("chromiumArgs", () => {
  it("keeps the browser off the desktop's password wallet, headless or not", () => {
    expect(chromiumArgs(true)).toEqual(["--password-store=basic", "--headless=new"]);
    expect(chromiumArgs(false)).toEqual(["--password-store=basic"]);
  });
});
