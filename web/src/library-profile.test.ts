// @vitest-environment happy-dom
// The library's own pages for a profile (ginsys/bronzeward#1732; persistence and API §3.1.3): New profile and the Save of a
// profile's page. Neither goes through a draft, and a Save names the revision whose list the page read.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import type { components } from "./api/v1";
import { unsaved, WritesProvider } from "./forms.tsx";
import { LibraryProfile, NewProfile } from "./library-profile.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { Client } from "./request.ts";
import { SourceItem } from "./resources.tsx";
import { ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";
import { until as waitFor } from "./test-until.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

type Fragment = components["schemas"]["FragmentBody"];
type Profile = components["schemas"]["ProfileBody"];

const fragment = (name: string, revision: string | null, n: number | null): Fragment => ({
  id: `frg_${name}`, cluster: null, scope: "library", name, layer: "global", revision, revisionNumber: n, headRevision: n ?? 1, contract: "v1.14", createdAt: "2026-01-01T00:00:00Z",
});
const profile = (revision: string | null, n: number | null): Profile => ({
  id: "prf_common", cluster: null, scope: "library", name: "common", revision, revisionNumber: n, headRevision: n ?? 1, createdAt: "2026-01-01T00:00:00Z",
});
const pinned = (id: string, n: number, fragments: string[]) => ({ id, name: "common", number: n, fragments });

const json = (status: number, body: unknown, type = "application/json") => new Response(JSON.stringify(body), { status, headers: { "Content-Type": type, "Bronzeward-Epoch": "e1" } });
const refusal = (status: number, code: string, extra: Record<string, unknown> = {}) => json(status, { type: `urn:bronzeward:problem:${code}`, title: code, status, ...extra }, "application/problem+json");
const unreadable = () => new Response("{", { status: 200, headers: { "Content-Type": "application/json", "Bronzeward-Epoch": "e1" } });

let box: HTMLDivElement;
let root: Root;
let answers: Record<string, unknown>;
let replies: (Response | Error)[];
let sent: { method: string; path: string; body: unknown }[];
let writes: Writes;
let asked: string[];
const go = vi.fn();
// An answer of "pending" never comes.
const read = async (path: string) => (asked.push(path), answers[path] === "pending" ? new Promise(() => {}) : Object.hasOwn(answers, path) ? { kind: "ok", data: answers[path] } : { kind: "refused", status: 404, problem: null });
const settle = (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true);
const reads = { client: { read }, settle, undropped: () => () => true, view: "", again: 0, regained: 0, go, failure: () => null } as unknown as Reads;

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  answers = { "/fragments": { items: [fragment("ntp", "frv_ntp2", 2), fragment("dns", "frv_dns1", 1)] } };
  replies = [];
  sent = [];
  asked = [];
  const fetchMock = vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
    const path = String(url).replace("/api/v1", "");
    if (path === "/identity") return json(200, { mode: "normal" });
    sent.push({ method: init?.method ?? "GET", path, body: init?.body === undefined ? undefined : JSON.parse(String(init.body)) });
    const a = replies.length > 1 ? replies.shift()! : replies[0]!;
    if (a instanceof Error) throw a;
    return a.clone();
  });
  writes = new Writes(() => "p", async () => {});
  writes.client = new Client({ token: () => "SYNTH-token", fetch: fetchMock as unknown as typeof fetch });
});
afterEach(async () => {
  unsaved.clear();
  await act(async () => root.unmount());
  box.remove();
});

const mount = (child: unknown, shell: Record<string, unknown> = {}) =>
  act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["author"], offline: false, revision: 61, ...shell } as never }, h(ReadsProvider, { value: reads }, child as never)))));
const until = (ok: () => boolean) => waitFor(ok, box);
const says = (words: string) => until(() => box.textContent!.includes(words));
const button = (label: string) => [...box.querySelectorAll("button")].find((b) => (b.getAttribute("aria-label") ?? b.textContent) === label) as HTMLButtonElement | undefined;
const press = async (label: string) => {
  await until(() => button(label)?.disabled === false);
  await act(async () => void button(label)!.click());
};
const typeName = async (value: string) => {
  await until(() => box.querySelector('input[type="text"]') !== null);
  await act(async () => {
    const el = box.querySelector('input[type="text"]')!;
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
};
const inProfile = () => [...box.querySelectorAll('ul[aria-label="Fragments in this profile"] li')].map((li) => li.firstChild!.textContent);
const PUT = { method: "PUT", path: "/library/profiles/common" };
// The page of the profile `common`, whose version 1 holds ntp's first version.
const page = async (fragments: string[] = ["frv_ntp1"], shell?: Record<string, unknown>) => {
  answers["/profile-revisions/prv_1"] = pinned("prv_1", 1, fragments);
  answers["/fragment-revisions/frv_ntp1"] = { id: "frv_ntp1", name: "ntp", number: 1 };
  await mount(h(LibraryProfile, { head: profile("prv_1", 1) }), shell);
};

describe("New profile", () => {
  test("saves the added fragments in their order, with no base, and links to the profile", async () => {
    replies = [json(201, profile("prv_1", 1))];
    await mount(h(NewProfile));
    await says("Give the profile a name first.");
    await typeName("common");
    await says("Add a fragment first.");
    await press("Add ntp");
    await press("Add dns");
    expect(inProfile()).toEqual(["ntp", "dns"]);
    await press("Save");
    await says("common saved as version 1.");
    expect(sent).toEqual([{ ...PUT, body: { fragments: ["frv_ntp2", "frv_dns1"] } }]);
    await until(() => box.querySelector('a[href="/profiles/prf_common"]') !== null);
    expect(unsaved.size).toBe(0);
  });

  test("stays that profile after a later save whose answer cannot be read", async () => {
    replies = [json(201, profile("prv_1", 1)), unreadable()];
    await mount(h(NewProfile));
    await typeName("common");
    await press("Add ntp");
    await press("Save");
    await says("No change to save.");
    await press("Add dns");
    await press("Save");
    await says("but its answer could not be read");
    expect((box.querySelector('input[type="text"]') as HTMLInputElement).readOnly).toBe(true);
    expect(box.querySelector('a[href="/profiles/prf_common"]')).not.toBeNull();
  });

  test("a typed name alone is unsaved work", async () => {
    await mount(h(NewProfile));
    await typeName("common");
    expect([...unsaved]).toEqual(["profile common of the library"]);
  });

  test("a first save whose answer cannot be read leaves no unsaved name", async () => {
    replies = [unreadable()];
    await mount(h(NewProfile));
    await typeName("common");
    await press("Add ntp");
    await press("Save");
    await says("but its answer could not be read");
    await until(() => unsaved.size === 0);
  });

  test("an empty library says to make a fragment first", async () => {
    answers["/fragments"] = { items: [] };
    await mount(h(NewProfile));
    await says("Make a fragment first.");
    expect(box.textContent).not.toContain("No other fragment of the library to add.");
  });

  test.each(["Common", "-common", "a".repeat(64)])("a name the server cannot take goes into no request: %s", async (name) => {
    await mount(h(NewProfile));
    await typeName(name);
    await press("Add ntp");
    await says("A name has 1 to 63 of the letters");
    expect(button("Save")!.disabled).toBe(true);
    expect(sent).toEqual([]);
  });

  test("a name the library holds already is said, and the list stays", async () => {
    replies = [refusal(409, "conflict", { rule: "stale-base", name: "common" })];
    await mount(h(NewProfile));
    await typeName("common");
    await press("Add ntp");
    await press("Save");
    await says("The library holds a profile with this name already.");
    expect(inProfile()).toEqual(["ntp"]);
  });
});

describe("a profile's page", () => {
  test("names the version it holds and offers the newer one, and saves over the revision it read", async () => {
    replies = [json(200, profile("prv_2", 2))];
    await page();
    await says("ntp, version 1");
    await says("No change to save.");
    await press("Take version 2 of ntp");
    await says("ntp, version 2");
    await press("Save");
    await says("common saved as version 2.");
    expect(sent).toEqual([{ ...PUT, body: { fragments: ["frv_ntp2"], baseRevision: "prv_1" } }]);
    expect(unsaved.size).toBe(0);
  });

  test("a fragment taken out of the list is offered again, and an empty list saves nothing", async () => {
    await page();
    await press("Take ntp out");
    await says("Nothing yet.");
    await says("Add a fragment first.");
    expect(button("Add ntp")).toBeDefined();
    expect([...unsaved]).toEqual(["profile common of the library"]);
  });

  test("a refused overlap names the setting and both fragments, never a value, and keeps the list", async () => {
    replies = [refusal(422, "validation-failed", { rule: "profile-overlap", profile: "common", settings: [{ document: "", pointer: "/machine/time/servers", fragments: ["ntp", "dns"] }] })];
    await page();
    await press("Add dns");
    await press("Save");
    await says("ntp and dns speak of one setting: machine.time, servers. Take one of them out.");
    expect(box.querySelector('[data-testid="library-write"] ul[aria-label="Settings two fragments speak of"]')).not.toBeNull();
    await says("The server stored nothing. Your list stays on this page until you leave it.");
    expect(inProfile()).toEqual(["ntp", "dns"]);
  });

  test("a refused pin names the row and reads the fragments again, so the newer version is offered", async () => {
    replies = [refusal(422, "validation-failed", { rule: "pin-not-head", profile: "common", path: "fragments[0]", revision: "frv_dns1" })];
    await page();
    await press("Add dns");
    answers["/fragments"] = { items: [fragment("ntp", "frv_ntp2", 2), fragment("dns", "frv_dns2", 2)] };
    answers["/fragment-revisions/frv_dns1"] = { id: "frv_dns1", name: "dns", number: 1 };
    await press("Save");
    await says("(the refusal names this one)");
    await until(() => button("Take version 2 of dns") !== undefined);
  });

  test("a stale base shows the saved list, and saves over it once the person says so", async () => {
    replies = [refusal(409, "conflict", { rule: "stale-base", name: "common" }), json(200, profile("prv_4", 4))];
    answers["/profiles/prf_common"] = profile("prv_3", 3);
    answers["/profile-revisions/prv_3"] = pinned("prv_3", 3, ["frv_dns1"]);
    await page();
    await press("Take version 2 of ntp");
    await press("Save");
    await until(() => box.querySelector('ul[aria-label="Saved fragments"]') !== null);
    expect(box.querySelector('ul[aria-label="Saved fragments"]')!.textContent).toBe("dns (version 1)");
    expect(inProfile()).toEqual(["ntp"]);
    await press("Base my list on version 3");
    await press("Save");
    await says("common saved as version 4.");
    expect(sent[1]!.body).toEqual({ fragments: ["frv_ntp2"], baseRevision: "prv_3" });
  });

  test("the saved list is not taken as the base before it is named, and its names are read again on request", async () => {
    replies = [refusal(409, "conflict", { rule: "stale-base", name: "common" })];
    answers["/profiles/prf_common"] = profile("prv_3", 3);
    answers["/profile-revisions/prv_3"] = pinned("prv_3", 3, ["frv_old"]);
    await page();
    await press("Take version 2 of ntp");
    await press("Save");
    await until(() => button("Base my list on version 3") !== undefined);
    await says("a fragment whose name is not read yet");
    expect(button("Base my list on version 3")!.disabled).toBe(true);
    answers["/fragment-revisions/frv_old"] = { id: "frv_old", name: "dns", number: 1 };
    await press("Read the names again");
    await until(() => button("Base my list on version 3")?.disabled === false);
  });

  test("Take version keeps the focus on its row", async () => {
    await page();
    await press("Take version 2 of ntp");
    await until(() => document.activeElement === button("Take ntp out"));
  });

  test("a removal with no Add button to go to leaves the focus on the list's heading", async () => {
    await page(["frv_gone"]);
    await press("Take a fragment whose name is not read yet out");
    await until(() => document.activeElement?.textContent === "In this profile");
  });

  test("a removal beside a pin that is not named leaves the focus on the list's heading, as nothing is offered", async () => {
    await page(["frv_ntp1", "frv_gone"]);
    await press("Take ntp out");
    await until(() => document.activeElement?.textContent === "In this profile");
  });

  test("a pinned fragment that is not read is a version, not a revision", async () => {
    answers["/profiles/prf_common"] = profile("prv_1", 1);
    answers["/profiles/prf_common/revisions"] = { items: [] };
    answers["/profiles/prf_common/adoptions"] = { items: [] };
    answers["/profile-revisions/prv_1"] = pinned("prv_1", 1, ["frv_gone"]);
    answers["/fragment-revisions/frv_gone"] = "pending";
    await mount(h(SourceItem, { kind: "profile", id: "prf_common" }));
    await until(() => box.querySelector('[data-testid="pinned-fragment"] h4') !== null);
    expect(box.querySelector('[data-testid="pinned-fragment"] h4')!.textContent).toBe("a version");
    await until(() => box.querySelector('[data-testid="pinned-fragment"]')!.textContent!.includes("the fragment version"));
  });

  test("a pinned revision that cannot be read is said so, offers nothing to add, and is read again on request", async () => {
    answers["/profile-revisions/prv_1"] = pinned("prv_1", 1, ["frv_ntp1"]);
    await mount(h(LibraryProfile, { head: profile("prv_1", 1) }));
    await says("a fragment whose name is not read yet");
    expect(button("Add dns")).toBeUndefined();
    answers["/fragment-revisions/frv_ntp1"] = { id: "frv_ntp1", name: "ntp", number: 1 };
    await press("Read the names again");
    await says("ntp, version 1");
    expect(button("Add dns")).toBeDefined();
  });

  test("without an installation-wide author nothing is added, taken out or sent", async () => {
    await page(["frv_ntp1"], { roles: [] });
    await says("Needs author");
    for (const label of ["Take ntp out", "Take version 2 of ntp", "Add dns", "Save"]) expect(button(label)!.disabled).toBe(true);
    expect(box.querySelector('a[href="/fragments/new"]')).toBeNull();
    expect(sent).toEqual([]);
  });

  test("a server below API revision 59 takes no save, and the page says which it needs", async () => {
    await page(["frv_ntp1"], { revision: 58 });
    await press("Add dns");
    await says("This server serves API revision 58; saving in the library needs revision 59 or later.");
    expect(button("Save")!.disabled).toBe(true);
    expect(sent).toEqual([]);
  });
});
