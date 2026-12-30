// @vitest-environment happy-dom
// The library's own pages for a fragment (ginsys/bronzeward#1732; persistence and API §3.1.3): New fragment and the Save of a
// fragment's page. Neither goes through a draft, a Save names the revision whose text the page read, and a refused Save keeps the
// typed text.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import type { components } from "./api/v1";
import { unsaved, WritesProvider } from "./forms.tsx";
import { LibraryFragment, NewFragment, sortVersions, startVersion } from "./library-fragment.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { Client } from "./request.ts";
import { SourceItem } from "./resources.tsx";
import { ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";
import { until as waitFor } from "./test-until.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

type Fragment = components["schemas"]["FragmentBody"];

const TEXT = "machine:\n  type: worker\n";
const CHANGED = "machine:\n  type: controlplane\n";
const head = (revision: string, n: number, more: Partial<Fragment> = {}): Fragment => ({
  id: "frg_ntp", cluster: null, scope: "library", name: "ntp", layer: "global", revision, revisionNumber: n, headRevision: n, contract: "v1.14", createdAt: "2026-01-01T00:00:00Z", ...more,
});
const revisionBody = (id: string, n: number, document: string) => ({ id, name: "ntp", number: n, layer: "global", document, declarations: { references: {}, embedded: [] }, contract: "v1.14" });

const json = (status: number, body: unknown, type = "application/json") => new Response(JSON.stringify(body), { status, headers: { "Content-Type": type, "Bronzeward-Epoch": "e1" } });
const refusal = (status: number, code: string, extra: Record<string, unknown> = {}) => json(status, { type: `urn:bronzeward:problem:${code}`, title: code, status, ...extra }, "application/problem+json");

const clustersOn = (...contracts: string[]) => ({ items: contracts.map((contract, i) => ({ id: `cl_${i}`, contract })) });
const TAKEN_OUT = { revision: null, revisionNumber: null, contract: null };

let box: HTMLDivElement;
let root: Root;
let answers: Record<string, unknown>;
let replies: (Response | Error)[];
let sent: { method: string; path: string; key: string | null; body: unknown }[];
let writes: Writes;
const go = vi.fn();
let asked: string[];
const read = async (path: string) => (asked.push(path), Object.hasOwn(answers, path) ? { kind: "ok", data: answers[path] } : { kind: "refused", status: 404, problem: null });
const settle = (res: unknown, set: (r: unknown) => void, live: () => boolean) => (live() && set(res), true);
const reads = { client: { read }, settle, undropped: () => () => true, view: "", again: 0, regained: 0, go, failure: () => null } as unknown as Reads;

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  answers = {
    "/fragment-revisions/frv_1": revisionBody("frv_1", 1, TEXT),
    "/fragments/frg_ntp/adoptions": { items: [] },
    "/clusters": clustersOn("v1.14"),
  };
  replies = [];
  sent = [];
  asked = [];
  go.mockClear();
  const fetchMock = vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
    const path = String(url).replace("/api/v1", "");
    if (path === "/identity") return json(200, { mode: "normal" });
    sent.push({ method: init?.method ?? "GET", path, key: new Headers(init?.headers).get("Idempotency-Key"), body: init?.body === undefined ? undefined : JSON.parse(String(init.body)) });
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

const mount = (child: unknown, shell: Record<string, unknown> = {}, reading: Reads = reads) =>
  act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["author"], offline: false, revision: 61, ...shell } as never }, h(ReadsProvider, { value: reading }, child as never)))));
const page = (of: Fragment, shell?: Record<string, unknown>) => mount(h(LibraryFragment, { head: of }), shell);
const until = (ok: () => boolean) => waitFor(ok, box);
const says = (words: string) => until(() => box.textContent!.includes(words));
const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label) as HTMLButtonElement | undefined;
const press = async (label: string) => {
  await until(() => button(label)?.disabled === false);
  await act(async () => void button(label)!.click());
};
const type = async (selector: string, value: string) => {
  await until(() => box.querySelector(selector) !== null);
  await act(async () => {
    const el = box.querySelector(selector)!;
    const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
};
const document_ = () => box.querySelector("textarea:not([readonly])") as HTMLTextAreaElement | null;
// The text of the fragment, typed in the text editor, which a new fragment opens by a press.
const write = async (text: string) => {
  await until(() => document_() !== null || button("Edit as text") !== undefined);
  if (document_() === null) await press("Edit as text");
  await type("textarea", text);
};
const version = () => box.querySelector("select") as HTMLSelectElement | null;
const choose = async (value: string) => {
  await until(() => version() !== null);
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")!.set!.call(version(), value);
    version()!.dispatchEvent(new Event("change", { bubbles: true }));
  });
};
const PUT = { method: "PUT", path: "/library/fragments/ntp" };

describe("the versions offered", () => {
  test("go by their numbers, so v1.9 comes before v1.14 and the newest is last", () => {
    expect(sortVersions(["v1.14", "v1.9", "v1.15", "v1.10"])).toEqual(["v1.9", "v1.10", "v1.14", "v1.15"]);
  });
});

describe("the version a shared fragment starts on", () => {
  const two = ["v1.14", "v1.15"];
  test("is the only one the console knows, whatever the clusters have", () => {
    for (const inUse of [undefined, [], ["v1.15"], ["v1.14", "v1.15"]]) expect(startVersion(["v1.14"], inUse)).toBe("v1.14");
  });
  test("is the one version every cluster the reader sees has", () => {
    expect(startVersion(two, ["v1.14"])).toBe("v1.14");
    expect(startVersion(two, ["v1.15", "v1.15"])).toBe("v1.15");
  });
  test.each([
    ["two versions are in use", ["v1.14", "v1.15"]],
    ["the reader sees no cluster", []],
    ["the clusters are not read", undefined],
    ["the console has no document list for the version in use", ["v1.13"]],
    ["one cluster of two has such a version", ["v1.14", "v1.13"]],
  ])("is none where %s", (_, inUse) => {
    expect(startVersion(two, inUse)).toBe("");
  });
});

describe("New fragment", () => {
  test("starts on the one version every cluster the reader sees has", async () => {
    answers["/clusters"] = clustersOn("v1.15", "v1.15");
    await mount(h(NewFragment));
    await until(() => version()?.value === "v1.15");
    expect([...box.querySelectorAll("option")].map((o) => o.value)).toEqual(["v1.14", "v1.15"]);
  });

  test("starts on no version where the clusters differ, and offers no text until one is chosen", async () => {
    answers["/clusters"] = clustersOn("v1.14", "v1.15");
    await mount(h(NewFragment));
    await until(() => asked.includes("/clusters"));
    expect(version()!.value).toBe("");
    expect(button("Save")).toBeUndefined();
    await type('input[type="text"]', "ntp");
    expect([...unsaved]).toEqual(["fragment (new) of the library"]);
    await choose("v1.15");
    await until(() => button("Save") !== undefined);
  });

  test("leaves the choice to the person where the clusters' read fails", async () => {
    delete answers["/clusters"];
    await mount(h(NewFragment));
    await until(() => asked.includes("/clusters"));
    expect(version()!.value).toBe("");
    await choose("v1.14");
    await until(() => button("Save") !== undefined);
  });

  test("keeps what the person chose when the clusters answer afterwards", async () => {
    let answer!: (res: unknown) => void;
    const late = { ...reads, client: { read: (path: string) => (path === "/clusters" ? new Promise((r) => (answer = r)) : read(path)) } } as unknown as Reads;
    await mount(h(NewFragment), {}, late);
    await choose("v1.14");
    await act(async () => answer({ kind: "ok", data: clustersOn("v1.15") }));
    expect(version()!.value).toBe("v1.14");
  });

  test("reads the clusters once, however often the page reads again", async () => {
    await mount(h(NewFragment));
    await until(() => version()?.value === "v1.14");
    await mount(h(NewFragment), {}, { ...reads, again: 1 });
    expect(asked.filter((p) => p === "/clusters")).toHaveLength(1);
  });

  test("reads the clusters no more once the person has chosen", async () => {
    answers["/clusters"] = clustersOn("v1.14", "v1.15");
    await mount(h(NewFragment));
    await until(() => asked.includes("/clusters"));
    await choose("v1.15");
    asked.length = 0;
    await mount(h(NewFragment), {}, { ...reads, again: 1 });
    expect(asked).not.toContain("/clusters");
  });

  test("says beside the choice why a reader who may not author can save nothing", async () => {
    answers["/clusters"] = clustersOn("v1.14", "v1.15");
    await mount(h(NewFragment), { roles: [] });
    await says("Needs author");
    expect(version()!.disabled).toBe(true);
    expect(version()!.value).toBe("");
  });

  test("saves in the library with a name, a version and a text, no base and no layer, and says what that did", async () => {
    replies = [json(201, head("frv_1", 1))];
    await mount(h(NewFragment));
    await says("For more than one cluster. For one cluster only, add it in a change of that cluster.");
    await says("No secret belongs in the library.");
    expect(box.textContent).not.toContain("draft");
    await write(TEXT);
    await says("Give the fragment a name first.");
    expect(button("Save")!.disabled).toBe(true);
    await type('input[type="text"]', "ntp");
    await press("Save");
    await says("ntp saved as version 1. No machine has changed. No cluster that you may see uses it yet. To use it, adopt it in a change of a cluster.");
    expect(sent).toMatchObject([{ ...PUT, body: { document: TEXT, contract: "v1.14" } }]);
    expect(Object.keys(sent[0]!.body as object)).toEqual(["document", "contract"]);
    await until(() => box.querySelector('a[href="/fragments/frg_ntp"]') !== null);
    expect(unsaved.size).toBe(0);
  });

  test("a name the library holds already is said, and the text stays", async () => {
    replies = [refusal(409, "conflict", { rule: "stale-base", name: "ntp" })];
    await mount(h(NewFragment));
    await type('input[type="text"]', "ntp");
    await write(TEXT);
    await press("Save");
    await says("The library holds a fragment with this name already.");
    expect(document_()!.value).toBe(TEXT);
    expect(box.querySelector('a[href="/sources"]')).not.toBeNull();
  });

  test("after its save it is that fragment: no change to save, and a later stale base shows the saved text", async () => {
    replies = [json(201, head("frv_1", 1)), refusal(409, "conflict", { rule: "stale-base", name: "ntp" })];
    answers["/fragments/frg_ntp"] = head("frv_3", 3);
    answers["/fragment-revisions/frv_3"] = revisionBody("frv_3", 3, "machine: {}\n");
    await mount(h(NewFragment));
    await type('input[type="text"]', "ntp");
    await write(TEXT);
    await press("Save");
    await says("No change to save.");
    await write(CHANGED);
    await press("Save");
    await until(() => button("Base my text on version 3") !== undefined);
    expect(box.textContent).not.toContain("The library holds a fragment with this name already.");
  });

  test("stays that fragment after a later save whose answer cannot be read", async () => {
    replies = [json(201, head("frv_1", 1)), new Response("{", { status: 200, headers: { "Content-Type": "application/json", "Bronzeward-Epoch": "e1" } })];
    await mount(h(NewFragment));
    await type('input[type="text"]', "ntp");
    await write(TEXT);
    await press("Save");
    await says("No change to save.");
    await write(CHANGED);
    await press("Save");
    await says("but its answer could not be read");
    expect((box.querySelector('input[type="text"]') as HTMLInputElement).readOnly).toBe(true);
    expect((box.querySelector("select") as HTMLSelectElement).disabled).toBe(true);
    expect(box.querySelector('a[href="/fragments/frg_ntp"]')).not.toBeNull();
  });

  test("a typed name alone is unsaved work", async () => {
    await mount(h(NewFragment));
    await type('input[type="text"]', "ntp");
    expect([...unsaved]).toEqual(["fragment ntp of the library"]);
  });

  test("a first save whose answer cannot be read leaves no unsaved name", async () => {
    replies = [new Response("{", { status: 200, headers: { "Content-Type": "application/json", "Bronzeward-Epoch": "e1" } })];
    await mount(h(NewFragment));
    await type('input[type="text"]', "ntp");
    await write(CHANGED);
    await press("Save");
    await says("but its answer could not be read");
    await until(() => unsaved.size === 0);
  });

  test("an empty text is not sent", async () => {
    await mount(h(NewFragment));
    await type('input[type="text"]', "ntp");
    await says("Add a setting first.");
    expect(button("Save")!.disabled).toBe(true);
    expect(sent).toEqual([]);
  });

  test.each(["machine: {}", "Ntp", "-ntp", "ntp.a", "a".repeat(64)])("a name the server cannot take goes into no request: %s", async (name) => {
    await mount(h(NewFragment));
    await write(TEXT);
    await type('input[type="text"]', name);
    await says("A name has 1 to 63 of the letters a to z, digits and hyphens, and does not start or end with a hyphen.");
    expect(button("Save")!.disabled).toBe(true);
    expect(sent).toEqual([]);
  });

  test("keeps the name and the version as they were sent while the save has no answer", async () => {
    replies = [new Error("offline")];
    await mount(h(NewFragment));
    await type('input[type="text"]', "ntp");
    await write(TEXT);
    await press("Save");
    await says("See the notice at the top of the page");
    expect((box.querySelector('input[type="text"]') as HTMLInputElement).readOnly).toBe(true);
    expect((box.querySelector("select") as HTMLSelectElement).disabled).toBe(true);
  });

  test("a reader of the whole installation's library types no name and no version", async () => {
    await mount(h(NewFragment), { roles: [] });
    await says("Needs author");
    expect((box.querySelector('input[type="text"]') as HTMLInputElement).readOnly).toBe(true);
    expect((box.querySelector("select") as HTMLSelectElement).disabled).toBe(true);
  });
});

describe("a fragment's page", () => {
  test("opens its saved text and saves over the revision it read, then over the one the answer names", async () => {
    replies = [json(200, head("frv_2", 2)), json(200, head("frv_3", 3))];
    await page(head("frv_1", 1));
    await until(() => button("Edit as text") !== undefined);
    await says("No change to save.");
    await write(CHANGED);
    await press("Save");
    await says("ntp saved as version 2.");
    await write(TEXT);
    await press("Save");
    await says("ntp saved as version 3.");
    expect(sent).toMatchObject([
      { ...PUT, body: { document: CHANGED, contract: "v1.14", baseRevision: "frv_1" } },
      { ...PUT, body: { document: TEXT, contract: "v1.14", baseRevision: "frv_2" } },
    ]);
  });

  test("reads the fragment and its revision list again after a save, so the panels name the new version", async () => {
    answers["/fragments/frg_ntp"] = head("frv_1", 1);
    answers["/fragments/frg_ntp/revisions"] = { items: [] };
    replies = [json(200, head("frv_2", 2))];
    await mount(h(SourceItem, { kind: "fragment", id: "frg_ntp" }));
    await says("version 1");
    await write(CHANGED);
    const listed = () => asked.filter((p) => p.startsWith("/fragments/frg_ntp/revisions")).length;
    const before = listed();
    answers["/fragments/frg_ntp"] = head("frv_2", 2);
    await press("Save");
    await says("Current versionversion 2");
    await until(() => listed() > before);
    expect(document_()!.value).toBe(CHANGED);
  });

  test("says that a cluster keeps what it has, where one uses the name", async () => {
    answers["/fragments/frg_ntp/adoptions"] = { items: [{ cluster: "cl_a", revision: "frv_1" }] };
    replies = [json(200, head("frv_2", 2))];
    await page(head("frv_1", 1));
    await write(CHANGED);
    await press("Save");
    await says("ntp saved as version 2. No machine has changed. A cluster keeps what it has until it takes the new version.");
  });

  test("keeps the text it holds when a later read of the fragment names another revision", async () => {
    await page(head("frv_1", 1));
    await write(CHANGED);
    answers["/fragment-revisions/frv_9"] = revisionBody("frv_9", 9, "machine: {}\n");
    await page(head("frv_9", 9));
    expect(document_()!.value).toBe(CHANGED);
    replies = [refusal(409, "conflict", { rule: "stale-base", name: "ntp" })];
    await press("Save");
    expect(sent[0]!.body).toMatchObject({ baseRevision: "frv_1" });
  });

  test("a stale base keeps the text, shows the saved one beside it, and saves over that one once the person says so", async () => {
    replies = [refusal(409, "conflict", { rule: "stale-base", name: "ntp" }), json(200, head("frv_4", 4))];
    answers["/fragments/frg_ntp"] = head("frv_3", 3);
    answers["/fragment-revisions/frv_3"] = revisionBody("frv_3", 3, "machine: {}\n");
    await page(head("frv_1", 1));
    await write(CHANGED);
    await press("Save");
    await says("The server stored nothing. Your text stays on this page until you leave it.");
    await until(() => button("Base my text on version 3") !== undefined);
    expect((box.querySelector("textarea[readonly]") as HTMLTextAreaElement).value).toBe("machine: {}\n");
    expect(document_()!.value).toBe(CHANGED);
    await press("Base my text on version 3");
    await press("Save");
    await says("ntp saved as version 4.");
    expect(sent[1]!.body).toMatchObject({ document: CHANGED, baseRevision: "frv_3" });
  });

  test.each([
    ["a saved text", revisionBody("frv_3", 3, "machine: {}\n"), head("frv_3", 3), "Base my text on version 3"],
    ["nothing, where it was taken out", undefined, head("frv_1", 1, { revision: null, revisionNumber: null }), "Save my text anyway"],
  ])("basing the text on %s lets the person save the text they opened again", async (_, theirs, now, label) => {
    replies = [refusal(409, "conflict", { rule: "stale-base", name: "ntp" })];
    answers["/fragments/frg_ntp"] = now;
    if (theirs !== undefined) answers["/fragment-revisions/frv_3"] = theirs;
    await page(head("frv_1", 1));
    await write(CHANGED);
    await press("Save");
    await press(label);
    await write(TEXT);
    expect(button("Save")!.disabled).toBe(false);
    expect([...unsaved]).toEqual(["fragment ntp of the library"]);
  });

  test("keeps the typed text where a later read of the fragment is refused, under the reason", async () => {
    answers["/fragments/frg_ntp"] = head("frv_1", 1);
    const item = () => h(SourceItem, { kind: "fragment", id: "frg_ntp" });
    const failing = { ...reads, failure: () => "the read was refused" } as unknown as Reads;
    await mount(item(), {}, failing);
    await write(CHANGED);
    delete answers["/fragments/frg_ntp"];
    await mount(item(), {}, { ...failing, again: 1 });
    await says("the read was refused");
    expect(document_()?.value).toBe(CHANGED);
  });

  test("shows nothing of a cluster's own fragment once a later read of it is refused", async () => {
    answers["/fragments/frg_ntp"] = head("frv_1", 1, { cluster: "cl_a", scope: "cluster" });
    const item = () => h(SourceItem, { kind: "fragment", id: "frg_ntp" });
    const failing = { ...reads, failure: () => "the read was refused" } as unknown as Reads;
    await mount(item(), {}, failing);
    await says("revision 1");
    delete answers["/fragments/frg_ntp"];
    await mount(item(), {}, { ...failing, again: 1 });
    await says("the read was refused");
    expect(box.textContent).not.toContain("revision 1");
    expect(box.textContent).not.toContain("Details");
  });

  test.each([
    [422, "validation-failed", "library-reference"],
    [422, "validation-failed", "fragment-unreadable"],
    [422, "validation-failed", "rejected"],
    [422, "validation-failed", "contract-decode"],
    [422, "validation-failed", "contract"],
    [422, "validation-failed", "library-contract-fixed"],
    [403, "forbidden", undefined],
  ])("a %i %s %s keeps the typed text and says that nothing was stored", async (status, code, rule) => {
    replies = [refusal(status, code, { ...(rule !== undefined && { rule }), paths: ["doc[0]/machine/type"] })];
    await page(head("frv_1", 1));
    await write(CHANGED);
    await press("Save");
    await says("The server stored nothing.");
    expect(box.textContent).toContain("Not saved.");
    if (status === 422) expect(box.textContent).toContain("doc[0]/machine/type");
    expect(document_()!.value).toBe(CHANGED);
  });

  test("a save with no answer keeps the text, sends nothing new on a second press, and is repeated under its key", async () => {
    replies = [new Error("offline")];
    await page(head("frv_1", 1));
    await write(CHANGED);
    await press("Save");
    await says("See the notice at the top of the page");
    const first = sent.length;
    await press("Save");
    expect(sent.length).toBe(first);
    await act(async () => void (await writes.submit(writes.notices[0]!)));
    expect(sent.length).toBeGreaterThan(first);
    expect(new Set(sent.map((s) => s.key)).size).toBe(1);
    expect(sent.every((s) => (s.body as { document: string }).document === CHANGED)).toBe(true);
    expect(document_()!.value).toBe(CHANGED);
  });

  test("a save repeated after more typing leaves the later text unsaved", async () => {
    replies = [new Error("offline")];
    await page(head("frv_1", 1));
    await write(CHANGED);
    await press("Save");
    await says("See the notice at the top of the page");
    await write(TEXT + "debug: true\n");
    await press("Save");
    replies = [json(200, head("frv_2", 2))];
    await act(async () => void (await writes.submit(writes.notices[0]!)));
    await says("saved as version 2");
    expect(sent.every((s) => (s.body as { document: string }).document === CHANGED)).toBe(true);
    expect([...unsaved]).toEqual(["fragment ntp of the library"]);
    expect(button("Save")!.disabled).toBe(false);
  });

  test("a save whose answer is cut off still reads the fragment again", async () => {
    answers["/fragments/frg_ntp"] = head("frv_1", 1);
    answers["/fragments/frg_ntp/revisions"] = { items: [] };
    replies = [new Response("{", { status: 200, headers: { "Content-Type": "application/json", "Bronzeward-Epoch": "e1" } })];
    await mount(h(SourceItem, { kind: "fragment", id: "frg_ntp" }));
    await write(CHANGED);
    answers["/fragments/frg_ntp"] = head("frv_2", 2);
    await press("Save");
    await says("Current versionversion 2");
  });

  test("names the holders the last read of the fragment names, not the ones a save answered", async () => {
    const holder = { profile: "prf_own", cluster: null, name: "own", revision: "prv_2", fragmentRevision: "frv_1", number: 1 };
    answers["/fragments/frg_ntp"] = head("frv_1", 1, { heldBy: [holder] });
    answers["/fragments/frg_ntp/revisions"] = { items: [] };
    replies = [json(200, head("frv_2", 2, { heldBy: [holder] }))];
    await mount(h(SourceItem, { kind: "fragment", id: "frg_ntp" }));
    await says("own holds version 1");
    // A heading that is a panel's direct child is drawn as that panel's title bar.
    expect([...box.querySelectorAll(".panel > h3")].map((h) => h.textContent)).not.toContain("Profiles that hold it");
    await write(CHANGED);
    answers["/fragments/frg_ntp"] = head("frv_2", 2, { heldBy: [] });
    await press("Save");
    await says("Current versionversion 2");
    await says("None you may see.");
    expect(box.textContent).not.toContain("own holds version 1");
  });

  test("a reader who is offline still reads the text read-only", async () => {
    await page(head("frv_1", 1), { roles: [], offline: true });
    await press("Edit as text");
    expect((box.querySelector("textarea") as HTMLTextAreaElement).readOnly).toBe(true);
  });

  test("leaving with typed text is asked about, and not once it is saved", async () => {
    replies = [json(200, head("frv_2", 2))];
    await page(head("frv_1", 1));
    await until(() => button("Edit as text") !== undefined);
    expect(unsaved.size).toBe(0);
    await write(CHANGED);
    expect([...unsaved]).toEqual(["fragment ntp of the library"]);
    await press("Save");
    await says("saved as version 2");
    expect(unsaved.size).toBe(0);
  });

  test("a refused secret stays in its box and reaches no address, log, title, id or browser storage", async () => {
    const TYPED = "synthetic-typed-value";
    const logs = (["log", "info", "warn", "error", "debug"] as const).map((m) => vi.spyOn(console, m).mockImplementation(() => {}));
    replies = [refusal(422, "validation-failed", { rule: "library-reference", paths: ["doc[0]/machine/token"] })];
    await page(head("frv_1", 1));
    await write(`machine:\n  token: ${TYPED}\n`);
    await press("Save");
    await says("The server stored nothing.");
    expect(document_()!.value).toContain(TYPED);
    expect(location.href).not.toContain(TYPED);
    expect(document.title).not.toContain(TYPED);
    for (const e of box.querySelectorAll("*")) for (const a of e.attributes) expect(a.value).not.toContain(TYPED);
    expect(JSON.stringify([{ ...localStorage }, { ...sessionStorage }])).not.toContain(TYPED);
    for (const spy of logs) {
      expect(JSON.stringify(spy.mock.calls)).not.toContain(TYPED);
      spy.mockRestore();
    }
    expect([...unsaved].join()).not.toContain(TYPED);
  });

  test("without an installation-wide author the text reads and nothing is typed or sent", async () => {
    await page(head("frv_1", 1), { roles: [] });
    await says("Needs author");
    expect(button("Save")!.disabled).toBe(true);
    await press("Edit as text");
    expect((box.querySelector("textarea") as HTMLTextAreaElement).readOnly).toBe(true);
    expect(sent).toEqual([]);
  });

  test("a server below API revision 57 takes no save, and the page says which it needs", async () => {
    await page(head("frv_1", 1), { revision: 56 });
    await write(CHANGED);
    await says("This server serves API revision 56; saving in the library needs revision 57 or later.");
    expect(button("Save")!.disabled).toBe(true);
    expect(sent).toEqual([]);
  });

  const holder = (name: string, fragmentRevision: string, number: number, cluster: string | null = null) => ({ profile: `prf_${name}`, cluster, name, revision: `prv_${name}`, fragmentRevision, number });
  const tick = (name: string) => box.querySelector(`input[aria-label="Save ${name} with it"]`) as HTMLInputElement | null;

  test("ticks the library profiles that hold the version read, and no other", async () => {
    answers["/fragment-revisions/frv_2"] = revisionBody("frv_2", 2, TEXT);
    await page(head("frv_2", 2, { heldBy: [holder("common", "frv_2", 2), holder("old", "frv_1", 1), holder("own", "frv_2", 2, "cl_a")] }));
    await says("common holds version 2 and gets your change when you save.");
    await says("old holds version 1 and keeps it when you save.");
    expect(tick("common")!.checked).toBe(true);
    expect(tick("old")!.checked).toBe(false);
    expect(tick("own")).toBeNull();
    expect(box.textContent).toContain("own of ");
    expect(box.querySelector('a[href="/profiles/prf_common"]')).not.toBeNull();
  });

  test("saves the ticked profiles with the fragment, each over the revision read, and says what was saved", async () => {
    replies = [json(200, { ...head("frv_2", 2), profiles: [{ name: "old", revision: "prv_9", number: 4 }] })];
    await page(head("frv_1", 1, { heldBy: [holder("common", "frv_1", 1), holder("old", "frv_0", 1)] }));
    await write(CHANGED);
    await act(async () => tick("common")!.click());
    await act(async () => tick("old")!.click());
    await says("common holds version 1 and keeps it when you save.");
    await press("Save");
    await says("old saved as version 4 too.");
    expect(sent[0]!.body).toEqual({ document: CHANGED, contract: "v1.14", baseRevision: "frv_1", profiles: [{ name: "old", baseRevision: "prv_old" }] });
  });

  test("a refused profile is named at its row with the setting, and the saved text is not shown", async () => {
    replies = [refusal(422, "validation-failed", { rule: "profile-overlap", profile: "common", settings: [{ document: "", pointer: "/machine/time/servers", fragments: ["ntp", "dns"] }] })];
    const onSaved = vi.fn();
    await mount(h(LibraryFragment, { head: head("frv_1", 1, { heldBy: [holder("common", "frv_1", 1)] }), onSaved }));
    await write(CHANGED);
    await press("Save");
    await says("(the refusal names this one)");
    await says("ntp and dns speak of one setting: machine.time, servers. Change the setting here, or clear that profile's tick.");
    // It explains the refusal, so it stands with it.
    expect(box.querySelector('[data-testid="library-write"] ul[aria-label="Settings two fragments speak of"]')).not.toBeNull();
    expect(onSaved).toHaveBeenCalled();
    expect(document_()!.value).toBe(CHANGED);
  });

  test("the ticks cannot be changed while a save is open", async () => {
    replies = [new Error("synthetic: the answer is lost")];
    await page(head("frv_1", 1, { heldBy: [holder("common", "frv_1", 1)] }));
    await write(CHANGED);
    await press("Save");
    await until(() => tick("common")!.disabled);
  });

  test("after a refused stale profile the ticks stay as sent, and the next Save uses the profile's new revision", async () => {
    replies = [refusal(409, "conflict", { rule: "stale-base", name: "common", profile: "common" })];
    await page(head("frv_1", 1, { heldBy: [holder("common", "frv_1", 1)] }));
    await write(CHANGED);
    await press("Save");
    await says("(the refusal names this one)");
    // Someone moved the profile to another version of the fragment: the page read it again.
    await page(head("frv_1", 1, { heldBy: [{ ...holder("common", "frv_0", 1), revision: "prv_new" }] }));
    expect(tick("common")!.checked).toBe(true);
    await press("Save");
    await until(() => sent.length === 2);
    expect(sent[1]!.body).toEqual({ document: CHANGED, contract: "v1.14", baseRevision: "frv_1", profiles: [{ name: "common", baseRevision: "prv_new" }] });
  });

  test("a profile first seen after a refused Save is not ticked, so the next Save leaves it", async () => {
    replies = [refusal(409, "conflict", { rule: "stale-base", name: "common", profile: "common" })];
    await page(head("frv_1", 1, { heldBy: [holder("common", "frv_1", 1)] }));
    await write(CHANGED);
    await press("Save");
    await says("(the refusal names this one)");
    await page(head("frv_1", 1, { heldBy: [holder("common", "frv_1", 1), holder("late", "frv_1", 1)] }));
    expect(tick("late")!.checked).toBe(false);
    await press("Save");
    await until(() => sent.length === 2);
    expect((sent[1]!.body as { profiles: { name: string }[] }).profiles.map((p) => p.name)).toEqual(["common"]);
  });

  test("a profile that moved is read again and leaves the fragment's text and base alone", async () => {
    replies = [refusal(409, "conflict", { rule: "stale-base", name: "common", profile: "common" })];
    const onSaved = vi.fn();
    await mount(h(LibraryFragment, { head: head("frv_1", 1, { heldBy: [holder("common", "frv_1", 1)] }), onSaved }));
    await write(CHANGED);
    await press("Save");
    await says("(the refusal names this one)");
    expect(onSaved).toHaveBeenCalled();
    expect(asked).not.toContain("/fragments/frg_ntp");
    expect(box.querySelector("textarea[readonly]")).toBeNull();
  });

  test("ticks none where more than one save takes hold the version, and a save takes no more", async () => {
    await page(head("frv_1", 1, { heldBy: Array.from({ length: 65 }, (_, i) => holder(`p${i}`, "frv_1", 1)) }));
    await write(CHANGED);
    await says("More hold this version, so none is ticked.");
    expect(box.querySelectorAll("input:checked")).toHaveLength(0);
    for (const e of box.querySelectorAll<HTMLInputElement>('input[type="checkbox"]')) await act(async () => e.click());
    await says("Clear some ticks.");
    expect(button("Save")!.disabled).toBe(true);
  });

  test("a fragment taken out of the library reads no cluster", async () => {
    await page(head("frv_1", 1, TAKEN_OUT));
    await says("This fragment was taken out of the library.");
    expect(asked).not.toContain("/clusters");
  });

  test("keeps the typed text and its version where the fragment is taken out while the page is open", async () => {
    await page(head("frv_1", 1));
    await write(CHANGED);
    await page(head("frv_1", 1, TAKEN_OUT));
    expect(document_()?.value).toBe(CHANGED);
    expect(version()).toBeNull();
    expect(asked).not.toContain("/clusters");
  });

  test("a fragment whose revision records no version is read-only until there is one", async () => {
    answers["/clusters"] = clustersOn("v1.14", "v1.15");
    await page(head("frv_1", 1, { contract: null }));
    await until(() => asked.includes("/clusters") && box.querySelector("textarea[readonly]") !== null);
    expect(button("Save")).toBeUndefined();
    await choose("v1.15");
    await until(() => button("Save") !== undefined);
  });

  test("a fragment taken out of the library says so and has no text to change", async () => {
    await page(head("frv_1", 1, { revision: null, revisionNumber: null }));
    await says("This fragment was taken out of the library.");
    expect(button("Save")).toBeUndefined();
  });
});
