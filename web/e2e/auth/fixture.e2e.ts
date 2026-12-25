// AUTH-02, AUTH-03, AUTH-05, AUTH-10 and AUTH-08's revocation (conformance/cases/): the fixture
// page signed in with tokens the fixture issuer mints, against a server that trusts it.
import { randomUUID } from "node:crypto";
import { $, browser, expect } from "@wdio/globals";
import { NOT_ACCEPTED, REVOKED } from "../../src/app.tsx";
import { FIXTURE_API, FIXTURE_ISSUER, FIXTURE_PAGE } from "../auth.conf.ts";
import { absent, counts, fixtureSignIn, mint, storageEmpty, where } from "./helpers.ts";

const reading = () => $('[data-testid="reading"]');
const ALL_ROLES = "viewer or author or publisher or warden or admin";

// No new sign-in follows a refusal: the provider sees no second authorization request.
async function noLoop() {
  await browser.pause(2000);
  expect((await counts()).authorize).toBe(1);
}

describe("a token the server does not accept", () => {
  const cases: [string, string | undefined][] = [
    ["expired", "This browser's own reading: the token expired at "],
    ["wrong-issuer", "This browser's own reading: the token is from "],
    ["wrong-audience", "This browser's own reading: the token is not issued for bronzeward; the identity provider needs an audience mapping."],
    ["alg-none", undefined],
    ["groups-not-array", undefined],
  ];
  for (const [defect, read] of cases) {
    it(`AUTH-02 ${defect}: 401, one renewal attempt, the browser's own reading [step quick-start-web.2] [step sign-in-and-renewal.2]`, async () => {
      expect(await fixtureSignIn("h-viewer", { defect })).toBe(NOT_ACCEPTED);
      if (read === undefined) await absent(() => reading().isExisting(), "the browser's own reading after the refusal");
      else expect(await reading().getText()).toContain(read);
      expect((await counts()).refresh).toBe(1);
      await noLoop();
      // The page offers the button that starts the sign-in again, and starts none itself (quick-start-web step 2).
      await expect($("button=Sign in with the identity provider")).toBeDisplayed();
    });
  }

  // A token that is no JWT (§9.6, ginsys/bronzeward#1673): the page's own reading, and no line asks for a new sign-in.
  it("AUTH-02 opaque: a token that is no JWT is named, and no new sign-in is asked for", async () => {
    expect(await fixtureSignIn("h-viewer", { opaque: "1" })).toBe("Not accepted by this installation.");
    expect(await reading().getText()).toBe(
      "This browser's own reading: the access token is not a signed JWT; the identity provider must issue JWT access tokens to this client, and signing in again does not help.",
    );
    expect(await $('[data-testid="problem"]').getText()).toBe("Not read. The server did not accept your sign-in.");
    expect((await counts()).refresh).toBe(1);
    await noLoop();
    await expect($("button=Sign in with the identity provider")).toBeDisplayed();
  });

  // The one cause the server names (§9.6): the page says it, and asks for no new sign-in.
  it("AUTH-02 over-lifetime: the token's lifetime, the maximum and the two settings [step quick-start-web.2] [step sign-in-and-renewal.2]", async () => {
    expect(await fixtureSignIn("h-viewer", { defect: "over-lifetime" })).toBe(
      "Not accepted: this sign-in token lives 24 hours, and this server accepts at most 15 minutes. Have the identity provider's access-token lifetime shortened to 15 minutes or less, or have the server's auth.oidc.maxTokenLifetime raised.",
    );
    expect(await $('[data-testid="problem"]').getText()).toBe("Not read. The server did not accept your sign-in.");
    await absent(() => reading().isExisting(), "the browser's own reading after the refusal");
    expect((await counts()).refresh).toBe(1);
    await noLoop();
    await expect($("button=Sign in with the identity provider")).toBeDisplayed();
  });
});

describe("a token the server refuses with 403", () => {
  it("AUTH-03: without the needed group, the route's roles are named", async () => {
    expect(await fixtureSignIn("h-viewer", { "without-group": "bw-viewers" })).toBe(`Needs ${ALL_ROLES}; you are signed in as h-viewer`);
  });

  it("AUTH-05: a revoked identity is told so, and is not signed in again", async () => {
    const res = await fetch(`${FIXTURE_API}/api/v1/identity-revocations`, {
      method: "POST",
      headers: { Authorization: `Bearer ${mint("h-recovery")}`, "Idempotency-Key": randomUUID(), "Content-Type": "application/json" },
      body: JSON.stringify({ iss: FIXTURE_ISSUER, sub: "h-author", reason: "AUTH-05" }),
    });
    // A revocation is permanent; the second browser of the run meets the first one's.
    expect([201, 409]).toContain(res.status);
    expect(await fixtureSignIn("h-author")).toBe(REVOKED);
    await noLoop();
  });

  it("AUTH-10: a subject in deniedSubjects is handled as AUTH-05", async () => {
    expect(await fixtureSignIn("h-approver")).toBe(REVOKED);
    await noLoop();
  });
});

describe("signing out", () => {
  it("AUTH-08: the sign-out button revokes the refresh token once (this provider has no end-session endpoint)", async () => {
    await fixtureSignIn("h-viewer");
    await $("button=Sign out").click();
    await browser.waitUntil(async () => (await where()) === `${FIXTURE_PAGE}/signed-out`, { timeout: 20_000, timeoutMsg: "the page did not reach the signed-out page" });
    expect((await counts()).revoke).toBe(1);
  });
});

afterEach(storageEmpty);
