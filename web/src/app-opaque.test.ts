// @vitest-environment happy-dom
// The server refuses the sign-in's access token (client contracts §9.6, ginsys/bronzeward#1673), driven through the real App: a token
// that is no JWT is named as such and no new sign-in is asked for; a JWT the page reads nothing wrong with keeps the general text.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App, NOT_ACCEPTED } from "./app.tsx";
import { PENDING_KEY } from "./auth.ts";

const ownLocks = Object.getOwnPropertyDescriptor(navigator, "locks");
const ISSUER = "https://idp.example";

const json = (status: number, body: unknown, ctype = "application/json") =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": ctype, "Bronzeward-Epoch": "e1" } });
const jwt = (claims: object) => `x.${btoa(JSON.stringify(claims))}.y`;
const exp = () => Math.floor(Date.now() / 1000) + 3600;
const idToken = () => jwt({ iss: ISSUER, aud: "web", nonce: "n", sub: "s", exp: exp() });

let root: Root;
let box: HTMLElement;
let access: string;

const answer = async (url: string): Promise<Response> => {
  if (url === "/bronzeward-client.json") return json(200, { issuer: ISSUER, audience: "bw", cliClientId: "cli", webClientId: "web" });
  if (url === `${ISSUER}/.well-known/openid-configuration`) return json(200, { issuer: ISSUER, authorization_endpoint: `${ISSUER}/authorize`, token_endpoint: `${ISSUER}/token` });
  if (url === `${ISSUER}/token`) return json(200, { access_token: access, expires_in: 3600, id_token: idToken(), refresh_token: crypto.randomUUID() });
  return json(401, { type: "urn:bronzeward:problem:unauthenticated", title: "unauthenticated", status: 401 }, "application/problem+json");
};

const settle = async () => {
  for (let i = 0; i < 10; i++) await act(async () => void (await vi.advanceTimersByTimeAsync(10)));
};

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("fetch", vi.fn((url: RequestInfo | URL) => answer(String(url))));
  vi.stubGlobal("BroadcastChannel", class { onmessage = null; postMessage() {} close() {} });
  Object.defineProperty(navigator, "locks", {
    configurable: true,
    value: { request: (_name: string, _options: object, callback: () => unknown) => Promise.resolve().then(callback), query: async () => ({ held: [] }) },
  });
  (window as unknown as { happyDOM: { setURL(url: string): void } }).happyDOM.setURL("http://localhost/callback?code=c&state=st");
  sessionStorage.setItem(PENDING_KEY, JSON.stringify({ verifier: "v", state: "st", nonce: "n", returnTo: "/" }));
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
  sessionStorage.clear();
  if (ownLocks) Object.defineProperty(navigator, "locks", ownLocks);
  else Reflect.deleteProperty(navigator, "locks");
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

const shown = async () => {
  await act(async () => root.render(h(App)));
  await settle();
  const text = (id: string) => box.querySelector(`[data-testid="${id}"]`)?.textContent;
  return { status: text("status"), reading: text("reading"), buttons: [...box.querySelectorAll("button")].map((b) => b.textContent), all: box.textContent };
};

test("an access token that is no JWT is named, and no new sign-in is asked for", async () => {
  access = "SYNTH-opaque";
  const view = await shown();
  expect(view.status).toBe("Not accepted by this installation.");
  expect(view.reading).toBe("This browser's own reading: the access token is not a signed JWT; the identity provider must issue JWT access tokens to this client, and signing in again does not help.");
  expect(view.buttons).toContain("Sign in with the identity provider");
  expect(view.all).not.toContain("Sign in again");
  expect(view.all).not.toContain("SYNTH-opaque");
});

test("a JWT the page reads nothing wrong with keeps the general text", async () => {
  access = jwt({ iss: ISSUER, aud: "bw", sub: "s", exp: exp() });
  const view = await shown();
  expect(view.status).toBe(NOT_ACCEPTED);
  expect(view.reading).toBeUndefined();
});
