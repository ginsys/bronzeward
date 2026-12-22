// @vitest-environment happy-dom
// Another tab signs out while this one has a handout in flight and a write of unknown outcome (ginsys/bronzeward#1312). Driven through
// the real App, so that its sign-out callback is what runs: nothing is saved, the other write's notice stays and it keeps no body.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, test, vi } from "vitest";
import { App } from "./app.tsx";
import { PENDING_KEY } from "./auth.ts";
import type { Message } from "./renewer.ts";
import { MIN_API_REVISION } from "./shell.tsx";
import { Write, Writes } from "./write.ts";

const ownLocks = Object.getOwnPropertyDescriptor(navigator, "locks");

const CL = `cl_${"c".repeat(25)}a`;
const ISSUER = "https://idp.example";
const FILE = "context: orchard\n";

const json = (status: number, body: unknown, ctype = "application/json") =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": ctype, "Bronzeward-Epoch": "e1" } });
const idToken = () => `x.${btoa(JSON.stringify({ iss: ISSUER, aud: "web", nonce: "n", sub: "s", exp: Math.floor(Date.now() / 1000) + 3600 }))}.y`;

let root: Root;
let box: HTMLElement;
let channel: FakeChannel | undefined;
let answerHandout: (r: Response) => void;
let saved: string[];

// The other tabs' side of this one: what they post arrives at onmessage.
class FakeChannel {
  onmessage: ((e: MessageEvent) => void) | null = null;
  constructor() {
    channel = this;
  }
  postMessage() {}
  close() {}
}

const answer = async (url: string, method: string): Promise<Response> => {
  if (url === "/bronzeward-client.json") return json(200, { issuer: ISSUER, audience: "bw", cliClientId: "cli", webClientId: "web" });
  if (url === `${ISSUER}/.well-known/openid-configuration`) return json(200, { issuer: ISSUER, authorization_endpoint: `${ISSUER}/authorize`, token_endpoint: `${ISSUER}/token` });
  if (url === `${ISSUER}/token`) return json(200, { access_token: "SYNTH-access", expires_in: 3600, id_token: idToken() });
  if (url === "/api/v1/server") return json(200, { apiRevision: MIN_API_REVISION });
  if (url === "/api/v1/identity") return json(200, { kind: "human", issuer: ISSUER, subject: "s", service: null, principal: "p", roles: ["viewer", "warden"], clusterRoles: [], expiresAt: "2030-01-01T00:00:00Z", epoch: "e1" });
  if (url === `/api/v1/clusters/${CL}` && method === "GET") return json(200, { id: CL, name: "orchard", endpoint: "https://10.0.0.1:6443", contract: "v1.11" });
  if (url === `/api/v1/clusters/${CL}/talosconfigs` && method === "POST") return new Promise((r) => (answerHandout = r));
  // The other write: its send fails, so whether it committed is unknown.
  if (url === "/api/v1/groups" && method === "POST") throw new TypeError("network");
  return json(404, { type: "urn:bronzeward:problem:not-found", title: "not found", status: 404 }, "application/problem+json");
};

const settle = async () => {
  for (let i = 0; i < 10; i++) await act(async () => void (await vi.advanceTimersByTimeAsync(10)));
};

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  vi.stubGlobal("IS_REACT_ACT_ENVIRONMENT", true);
  vi.stubGlobal("fetch", vi.fn((url: RequestInfo | URL, init?: RequestInit) => answer(String(url), init?.method ?? "GET")));
  vi.stubGlobal("BroadcastChannel", FakeChannel);
  Object.defineProperty(navigator, "locks", {
    configurable: true,
    value: { request: (_name: string, _options: object, callback: () => unknown) => Promise.resolve().then(callback), query: async () => ({ held: [] }) },
  });
  // Sign-in through the callback, which returns to the cluster's page.
  (window as unknown as { happyDOM: { setURL(url: string): void } }).happyDOM.setURL("http://localhost/callback?code=c&state=st");
  sessionStorage.setItem(PENDING_KEY, JSON.stringify({ verifier: "v", state: "st", nonce: "n", returnTo: `/clusters/${CL}` }));
  saved = [];
  vi.spyOn(location, "replace").mockImplementation(() => {});
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
    saved.push(this.download);
  });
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
  vi.restoreAllMocks();
});

test.each([
  ["another tab signs out", true],
  ["no tab signs out", false],
])("a handout answered after %s", async (_name, signOut) => {
  const submit = vi.spyOn(Writes.prototype, "submit");
  await act(async () => root.render(h(App)));
  await settle();
  const button = [...box.querySelectorAll("button")].find((b) => b.textContent === "Download talosconfig")!;
  await act(async () => button.click());
  await settle();
  const handout = submit.mock.calls[0]![0];
  const writes = submit.mock.contexts[0] as Writes;
  const released = vi.fn();
  const other = new Write({ method: "POST", path: "/groups", resource: "/groups", body: { name: "synthetic" }, once: true, released });
  await act(async () => void writes.submit(other));
  await settle();
  expect(other.outcome?.kind).toBe("unknown");
  expect(released).not.toHaveBeenCalled();
  // The other write's own notice is told from the handout's by its key.
  const notices = () => [...box.querySelectorAll('[data-testid="write-notice"]')].map((n) => n.textContent);
  expect(notices()).toContainEqual(expect.stringContaining(other.key));

  if (signOut) await act(async () => channel!.onmessage!({ data: { type: "signed-out" } satisfies Message } as MessageEvent));
  await act(async () => answerHandout(json(201, { act: "act_x", cluster: CL, context: "orchard", endpoints: [], epoch: "e1", notAfter: "2030-01-01T00:00:00Z", serial: "0a", talosconfig: FILE })));
  await settle();

  // The answer did arrive and settle the write, saved or not.
  expect(handout.outcome).toMatchObject({ kind: "done", data: { received: true, saved: !signOut } });
  expect(saved).toEqual(signOut ? [] : ["talosconfig-orchard"]);
  if (!signOut) return;
  expect(box.textContent).toContain("Signing out");
  expect(notices()).toEqual([expect.stringContaining(other.key)]);
  expect(released).toHaveBeenCalledTimes(1);
  expect(other.spec.body).toBeUndefined();
  expect(location.replace).toHaveBeenCalledWith("/signed-out");
});
