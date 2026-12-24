import { readFileSync } from "node:fs";
import { describe, expect, test } from "vitest";
import { tooLong } from "./auth.ts";
import { sentence } from "./problems.tsx";

const { cases } = JSON.parse(readFileSync(new URL("./lifetime-cases.json", import.meta.url), "utf8")) as { cases: { lives: number; max: number; says: string }[] };
const part = (v: object) => btoa(JSON.stringify(v)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
const token = (claims: object) => `${part({ alg: "ES256" })}.${part(claims)}.c2ln`;
const refusal = (more: object) => ({ type: "urn:bronzeward:problem:unauthenticated", title: "Unauthenticated", status: 401, ...more });

describe("a token that lives too long", () => {
  test("the sign-in refusal names the token's lifetime, the maximum and the two settings", () => {
    expect(cases.length).toBeGreaterThan(0);
    for (const c of cases) expect(tooLong(token({ iat: 1000, exp: 1000 + c.lives }), refusal({ maxTokenLifetimeSeconds: c.max }))).toBe(c.says);
  });

  test("without the server's maximum or a readable lifetime nothing is said", () => {
    const read = token({ iat: 1000, exp: 87400 });
    expect(tooLong(read, refusal({}))).toBeUndefined();
    expect(tooLong(read, undefined)).toBeUndefined();
    expect(tooLong("not-a-token", refusal({ maxTokenLifetimeSeconds: 900 }))).toBeUndefined();
    expect(tooLong(token({ exp: 87400 }), refusal({ maxTokenLifetimeSeconds: 900 }))).toBeUndefined();
  });

  test("its refusal does not ask the person to sign in again", () => {
    expect(sentence(refusal({}))).toBe("The server did not accept your sign-in. Sign in again.");
    expect(sentence(refusal({ maxTokenLifetimeSeconds: 900 }))).toBe("The server did not accept your sign-in.");
  });
});
