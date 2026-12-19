// @vitest-environment happy-dom
// The administrator talosconfig on the cluster page (persistence and API §3.4, ginsys/bronzeward#1481): a warden's one press saves the file
// the server signed and keeps none of it, and every case where the person may not have the file says that one may be out.

import { act, createElement as h, Fragment, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { signInEnds } from "./app.tsx";
import { WriteNotices, WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { Client } from "./request.ts";
import { type Role, ShellContext } from "./shell.tsx";
import { AdminAccess, handoutSettled, HandoutNotices, KEEP_URL_MS } from "./handout.tsx";
import { handoutLongest } from "./words.ts";
import { type Outcome, Write, Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const CL = `cl_${"c".repeat(25)}a`;
const WARDEN: Role[] = ["viewer", "author", "publisher", "warden"];
// Assembled at run time, so that no scan reads it as a key.
const MARKER = ["PLANTED", "HANDOUT", "KEY"].join("-");
const FILE = `context: orchard\ncontexts:\n  orchard:\n    key: ${MARKER}\n`;
const NOT_AFTER = "2026-12-20T03:00:00Z";

const json = (status: number, body: unknown, headers: Record<string, string> = {}, ctype = "application/json") =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": ctype, "Bronzeward-Epoch": "e1", ...headers } });
const handed = (more: Record<string, unknown> = {}) =>
  json(201, { act: "act_x", cluster: CL, context: "orchard", endpoints: ["10.0.0.2:50000"], epoch: "e1", notAfter: NOT_AFTER, serial: "0a1b", talosconfig: FILE, ...more });
const refusal = (status: number, code: string, extra: Record<string, unknown> = {}, headers: Record<string, string> = {}) =>
  json(status, { type: `urn:bronzeward:problem:${code}`, title: code, status, ...extra }, headers, "application/problem+json");
const replayed = () => refusal(409, "conflict", {}, { "Idempotent-Replayed": "true" });
const lost = () => Promise.reject(new TypeError("network"));

let root: Root;
let box: HTMLElement;
let writes: Writes;
let client: Client;
let revision: number;
let posts: unknown[];
let paths: string[];
let answer: () => Response | Promise<Response>;
let saved: { name: string; blob: Blob }[];
let revoked: string[];
let clickFails: boolean;
let held: Reads;
let blobs: Map<string, Blob>;

const reads = (): Reads => ({
  client: {} as Reads["client"],
  settle: (res, set) => (set(res as never), false),
  undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: () => null,
});
const settle = async () => {
  for (let i = 0; i < 6; i++) await act(async () => void (await vi.advanceTimersByTimeAsync(10)));
};
const page = (panel: boolean, roles: Role[]): ReactNode =>
  h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles, offline: false, apiRevision: revision } }, h(ReadsProvider, { value: held },
    h(Fragment, null, h(WriteNotices, { go: () => {} }), h(HandoutNotices), panel ? h(AdminAccess, { cluster: CL, name: "orchard" }) : null))));
const mount = async (roles: Role[] = WARDEN, panel = true) => {
  await act(async () => root.render(page(panel, roles)));
  await settle();
};
const text = () => box.textContent!;
const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label);
const press = async (label: string) => {
  await act(async () => button(label)!.click());
  await settle();
};
const byTestid = (id: string) => [...box.querySelectorAll(`[data-testid="${id}"]`)].map((e) => e.textContent!);
// A response that arrives when the test says so.
const later = () => {
  let give!: (r: Response) => void;
  const promise = new Promise<Response>((r) => (give = r));
  return { promise, give };
};
// The page holds the file nowhere: not in its markup, not in any write it kept.
const holdsNoFile = () => {
  expect(document.body.innerHTML).not.toContain(MARKER);
  expect(JSON.stringify([...writes.notices, ...writes.open].map((w) => w.outcome))).not.toContain(MARKER);
};

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  [revision, posts, saved, revoked, clickFails, answer] = [40, [], [], [], false, () => handed()];
  paths = [];
  held = reads();
  blobs = new Map();
  let n = 0;
  vi.spyOn(URL, "createObjectURL").mockImplementation((b) => {
    const url = `blob:synthetic/${++n}`;
    blobs.set(url, b as Blob);
    return url;
  });
  vi.spyOn(URL, "revokeObjectURL").mockImplementation((u) => void revoked.push(u));
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
    if (clickFails) throw new Error("the browser refused the download");
    saved.push({ name: this.download, blob: blobs.get(this.href)! });
  });
  const fetchMock = vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
    if (String(url).endsWith("/identity")) return json(200, { mode: "normal" });
    posts.push(JSON.parse(String(init!.body)));
    paths.push(new URL(String(url), location.href).pathname);
    return answer();
  });
  writes = new Writes(() => "p", async () => {});
  client = new Client({ token: () => "SYNTH-token", fetch: fetchMock as unknown as typeof fetch });
  writes.client = client;
});
afterEach(async () => {
  await act(async () => client.endWrites());
  await act(async () => root.unmount());
  box.remove();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("the cluster page's administrator talosconfig", () => {
  test("is off without warden, with the reason", async () => {
    await mount(["viewer", "author", "publisher"]);
    expect(button("Download talosconfig")!.disabled).toBe(true);
    expect(text()).toContain("warden");
  });

  test("says an older server does not serve it, and offers nothing", async () => {
    revision = 39;
    await mount();
    expect(text()).toContain("needs API revision 40 or later");
    expect(button("Download talosconfig")).toBeUndefined();
  });

  test("saves the answer's file on one press and keeps none of it", async () => {
    await mount();
    expect(text()).toContain("Nothing revokes it");
    await press("Download talosconfig");
    expect(posts).toEqual([{}]);
    expect(saved.map((s) => s.name)).toEqual(["talosconfig-orchard"]);
    expect(await saved[0]!.blob.text()).toBe(FILE);
    expect(byTestid("handout-answer")[0]).toContain("Your browser was asked to save talosconfig-orchard with your downloads. It expires 20 Dec 2026");
    expect(text()).not.toContain("names no Talos address");
    holdsNoFile();
  });

  test("sends the hours as seconds, and says when the file names no address", async () => {
    answer = () => handed({ endpoints: [] });
    await mount();
    box.querySelector<HTMLInputElement>('input[name="hours"]')!.value = "8";
    await press("Download talosconfig");
    expect(posts).toEqual([{ lifetimeSeconds: 28800 }]);
    expect(text()).toContain("The file names no Talos address: give one to talosctl with -e.");
  });

  test.each([
    ["after its time", async () => void (await act(async () => void (await vi.advanceTimersByTimeAsync(KEEP_URL_MS))))],
    ["when the page is hidden", async () => void dispatchEvent(new Event("pagehide"))],
    ["when the sign-in ends", async () => void (await act(async () => client.endWrites()))],
    // Twice: the app's ending runs again on pagehide.
    ["when another tab signs out", async () => void (await act(async () => (signInEnds(writes), signInEnds(writes))))],
  ])("revokes the object URL %s, never in the click's own tick", async (_, event) => {
    await mount();
    await press("Download talosconfig");
    expect(saved.length).toBe(1);
    expect(revoked).toEqual([]);
    await event();
    expect(revoked).toEqual(["blob:synthetic/1"]);
  });

  test("says a file is out when the browser will not take it, and releases the write", async () => {
    clickFails = true;
    const written = (["debug", "error", "info", "log", "trace", "warn"] as const).map((m) => vi.spyOn(console, m));
    await mount();
    await press("Download talosconfig");
    // Without printing what was logged: a failure message must not hold the file either.
    expect(written.some((s) => s.mock.calls.some((args) => args.some((a) => String(a).includes(MARKER) || (JSON.stringify(a) ?? "").includes(MARKER))))).toBe(false);
    const said = "The talosconfig of cluster orchard was handed out and not saved. It stays valid until 20 Dec 2026";
    expect(byTestid("handout-answer")[0]).toContain(said);
    expect(byTestid("handout-notice")[0]).toContain(said);
    expect(revoked).toEqual(["blob:synthetic/1"]);
    expect(writes.open).toEqual([]);
    holdsNoFile();
    await press("Dismiss");
    expect(byTestid("handout-notice")).toEqual([]);
  });

  // The rendered page cannot show what a kept answer holds, so the settle step is asked directly.
  test.each([
    ["saved", false, false, true],
    ["refused by the browser", true, false, false],
    ["arriving after the page was hidden", false, true, false],
  ])("drops the file from an answer %s", (_, fails, released, wasSaved) => {
    clickFails = fails;
    const data: Record<string, unknown> = { talosconfig: FILE };
    handoutSettled("talosconfig", "orchard")({ kind: "done", data } as Outcome, { key: "k-direct", released, sentThrough: client } as unknown as Write);
    expect(data).toEqual({ saved: wasSaved, received: true });
  });

  test.each([
    ["the page was hidden", () => writes.forget()],
    ["the sign-in ended", () => client.endWrites()],
    ["another tab signed out", () => signInEnds(writes)],
  ])("saves nothing that arrives after %s", async (_, end) => {
    const wait = later();
    answer = () => wait.promise;
    await mount();
    await press("Download talosconfig");
    await act(async () => end());
    wait.give(handed());
    await settle();
    expect(saved).toEqual([]);
    expect(blobs.size).toBe(0);
    holdsNoFile();
  });

  test.each([false, true])("saves for a person who moved to another page, and says a failure there (%s)", async (fails) => {
    const wait = later();
    answer = () => wait.promise;
    clickFails = fails;
    await mount();
    await press("Download talosconfig");
    await mount(WARDEN, false);
    wait.give(handed());
    await settle();
    expect(saved.length).toBe(fails ? 0 : 1);
    expect(byTestid("handout-notice").length).toBe(fails ? 1 : 0);
    holdsNoFile();
  });

  test("after a lost answer, [Repeat exactly] given a file the browser will not save says it reached the page", async () => {
    answer = lost;
    await mount();
    await press("Download talosconfig");
    answer = () => handed();
    clickFails = true;
    await press("Repeat exactly");
    expect(byTestid("write-notice")[0]).toContain("reached this page, but your browser did not save it");
    expect(byTestid("write-notice")[0]).not.toContain("you did not receive it");
    expect(saved).toEqual([]);
    holdsNoFile();
  });

  test.each([
    ["saves the file the repeat is given", () => handed(), "Your browser was asked to save the file.", 1],
    ["says a file was handed out where the repeat is refused", replayed, "you did not receive it", 0],
  ])("after a lost answer says a file may be out; [Repeat exactly] %s", async (_, then, line, files) => {
    answer = lost;
    await mount();
    await press("Download talosconfig");
    expect(byTestid("write-notice")[0]).toContain("A file may have been handed out; it stays valid until it expires and nothing revokes it.");
    // The audit lists handouts; the cluster's record does not.
    expect(byTestid("write-notice")[0]).toContain("read /audit");
    expect(saved).toEqual([]);
    answer = then;
    await press("Repeat exactly");
    expect(byTestid("write-notice")[0]).toContain(line);
    expect(byTestid("write-notice")[0]).not.toContain("Not saved");
    expect(saved.length).toBe(files);
    holdsNoFile();
  });

  test.each([
    ["a lifetime above the maximum", () => refusal(422, "validation-failed", { rule: "handout-lifetime-above-maximum", maximumSeconds: 86400 }), "The longest this server hands out is 24 hours."],
    ["a lifetime past the CA's end", () => refusal(422, "validation-failed", { rule: "handout-lifetime-outlasts-authority", maximumSeconds: 5400 }), "the longest it can give now is 1 hour 30 minutes; this page asks in whole hours, so give at most 1."],
    ["a lifetime past the CA's end by seconds", () => refusal(422, "validation-failed", { rule: "handout-lifetime-outlasts-authority", maximumSeconds: 3659 }), "the longest it can give now is 1 hour 59 seconds; this page asks in whole hours, so give at most 1."],
    ["no key held", () => refusal(503, "talos-access-unavailable", { cause: "absent" }), "Connect a cluster page"],
    ["a lapsed CA", () => refusal(503, "talos-access-unavailable", { cause: "authority-expired" }), "rotate the Talos CA"],
    ["a replayed handout", replayed, "you did not receive it. It stays valid until it expires and nothing revokes it. Press Download talosconfig again for a new one."],
  ])("says what to do about %s", async (_, then, says) => {
    answer = then;
    await mount();
    await press("Download talosconfig");
    expect(text()).toContain(says);
    expect(saved).toEqual([]);
  });

  test("keeps the missing-epoch defect and a replay's reference", async () => {
    answer = () => new Response(JSON.stringify({ talosconfig: FILE, notAfter: NOT_AFTER, endpoints: [] }), { status: 201, headers: { "Content-Type": "application/json" } });
    await mount();
    await press("Download talosconfig");
    expect(byTestid("handout-answer")[0]).toContain("Bronzeward-Epoch");
    answer = () => refusal(409, "conflict", { instance: "urn:bronzeward:request:req_planted" }, { "Idempotent-Replayed": "true" });
    await press("Download talosconfig");
    // The identifier itself is copied, never drawn (problems.tsx RequestRef).
    expect(byTestid("request-ref").length).toBe(1);
  });

  test("leaves a draft fragment that is named talosconfigs to the common words", async () => {
    await mount(WARDEN, false);
    const spec = { method: "PUT" as const, path: "/drafts/drf_a/fragments/talosconfigs", resource: "/drafts/drf_a", body: {} };
    answer = lost;
    const w = new Write(spec);
    await act(async () => void writes.submit(w));
    await settle();
    expect(byTestid("write-notice")[0]).not.toContain("A file may have been handed out");
  });

  test("does not call a 201 with no readable file saved", async () => {
    answer = () => new Response("{", { status: 201, headers: { "Content-Type": "application/json", "Bronzeward-Epoch": "e1" } });
    await mount();
    await press("Download talosconfig");
    expect(byTestid("handout-answer")[0]).toContain("handed out and not saved. It stays valid until it expires");
    expect(saved).toEqual([]);
  });

  // HTML submits a form on Enter in a text field, also a form with no submit button: with two files, no default is honest.
  test("keeps the hours field out of a form, so that Enter sends nothing", async () => {
    await mount();
    expect(box.querySelector('input[name="hours"]')!.closest("form")).toBeNull();
    expect(box.querySelector('input[name="hours"]')!.closest('[role="group"]')!.getAttribute("aria-label")).toBe("Administrator access");
  });

  test("sends nothing for hours the field refuses", async () => {
    await mount();
    box.querySelector<HTMLInputElement>('input[name="hours"]')!.value = "0";
    await press("Download talosconfig");
    expect(posts).toEqual([]);
  });

  test("says a lifetime in the singular where a unit is one", () => {
    expect(handoutLongest(3661)).toBe("1 hour 1 minute 1 second; this page asks in whole hours, so give at most 1");
    expect(handoutLongest(7322)).toBe("2 hours 2 minutes 2 seconds; this page asks in whole hours, so give at most 2");
  });
});

describe("the cluster page's administrator kubeconfig", () => {
  const kube = () =>
    json(201, { act: "act_k", cluster: CL, context: "orchard", server: "https://10.0.0.2:6443", epoch: "e1", notAfter: NOT_AFTER, serial: "0a1c", kubeconfig: FILE });
  beforeEach(() => {
    [revision, answer] = [42, kube];
  });

  test("saves the answer's file on one press and keeps none of it", async () => {
    await mount();
    expect(text()).toContain("full Kubernetes administrator access to this cluster whatever its own role bindings say");
    await press("Download kubeconfig");
    expect(paths).toEqual([`/api/v1/clusters/${CL}/kubeconfigs`]);
    expect(posts).toEqual([{}]);
    expect(saved.map((s) => s.name)).toEqual(["kubeconfig-orchard"]);
    expect(await saved[0]!.blob.text()).toBe(FILE);
    expect(byTestid("handout-answer")[0]).toContain("Your browser was asked to save kubeconfig-orchard with your downloads.");
    expect(byTestid("handout-answer")[0]).toContain("The file's server is https://10.0.0.2:6443");
    holdsNoFile();
  });

  test("drops the file from the answer once the download is started", () => {
    const data: Record<string, unknown> = { kubeconfig: FILE };
    handoutSettled("kubeconfig", "orchard")({ kind: "done", data } as Outcome, { key: "k-kube", released: false, sentThrough: client } as unknown as Write);
    expect(data).toEqual({ saved: true, received: true });
  });

  test("is not offered by a server below revision 42, and the talosconfig still is", async () => {
    revision = 41;
    await mount();
    expect(text()).toContain("needs API revision 42 or later");
    expect(button("Download kubeconfig")).toBeUndefined();
    expect(button("Download talosconfig")).toBeDefined();
  });

  test.each([
    ["no Kubernetes CA held", () => refusal(503, "talos-access-unavailable", { cause: "no-kubernetes-ca" }), "Supply a first key that holds the Kubernetes CA"],
    ["a lapsed CA", () => refusal(503, "talos-access-unavailable", { cause: "authority-expired" }), "rotate the Kubernetes CA"],
    ["a lifetime past the CA's end", () => refusal(422, "validation-failed", { rule: "handout-lifetime-outlasts-authority", maximumSeconds: 7200 }), "The cluster's Kubernetes CA certificate ends first"],
    ["a replayed handout", replayed, "Press Download kubeconfig again for a new one."],
  ])("says what to do about %s", async (_, then, says) => {
    answer = then;
    await mount();
    await press("Download kubeconfig");
    expect(text()).toContain(says);
    expect(byTestid("handout-advice").join()).not.toContain("Talos CA");
    expect(saved).toEqual([]);
  });

  test("says which file is out when the browser will not take it", async () => {
    clickFails = true;
    await mount();
    await press("Download kubeconfig");
    expect(byTestid("handout-notice")[0]).toContain("The kubeconfig of cluster orchard was handed out and not saved.");
    expect(byTestid("handout-notice")[0]).toContain("Press Download kubeconfig for a new one.");
    holdsNoFile();
  });

  test("after a lost answer says a file may be out, and names the kubeconfig's button when the repeat is refused", async () => {
    answer = lost;
    await mount();
    await press("Download kubeconfig");
    expect(byTestid("write-notice")[0]).toContain("A file may have been handed out; it stays valid until it expires and nothing revokes it.");
    answer = replayed;
    await press("Repeat exactly");
    expect(byTestid("write-notice")[0]).toContain("Press Download kubeconfig again");
  });
});
