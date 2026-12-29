// Changing a setting on the page Configuration (ginsys/bronzeward#1731, persistence-api.md §3.7): the three acts, what a row
// says of a change that waits, each refusal at the field, and that a typed value reaches nothing but the write.

// @vitest-environment happy-dom
import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { type Change } from "./changes.ts";
import { leaving, unsaved, WritesProvider } from "./forms.tsx";
import { ReadsProvider, type Reads } from "./list.tsx";
import { Client } from "./request.ts";
import { view } from "./resources.tsx";
import { type Role, ShellContext } from "./shell.tsx";
import { when } from "./states.tsx";
import { until } from "./test-until.ts";
import { Writes } from "./write.ts";

const CL = "cl_aaaa";
const AT = `/clusters/${CL}/configuration`;
const LIST = `/clusters/${CL}/changes`;
const WHEN = "2026-12-20T09:12:00Z";
const TYPED = "SYNTH-TYPED-41c9";
const ANNA = `idn_${"a".repeat(26)}`;
const machines = [
  { id: "mch_1", name: "alder", role: "controlplane" },
  { id: "mch_2", name: "birch", role: "worker" },
];

const side = (pointer: string, over: object = {}) => ({ place: "all", own: false, fragment: "base", revision: "frv_base", document: "", pointer, ...over });
const line = (pointer: string, over: Record<string, unknown> = {}) => {
  const said = { document: "", pointer, value: "standard", decidedBy: "place", machines: ["mch_1", "mch_2"], overriddenBy: [], ...over } as Record<string, unknown>;
  // As the server answers, the text that gives a line says what the line says.
  return { from: side(pointer, { value: said["value"], secret: said["secret"] }), ...said };
};
const answer = (place: string, settings: object[]) => ({
  place, machines: place === "all" ? machines : machines.filter((m) => m.role === place), withoutRole: [], ownTextNotRead: true,
  readable: true, reason: null, notRead: [], compared: false, settings, refused: [],
});
const A = "/machine/sysctls/a";
const own = (pointer: string, over: object = {}) => side(pointer, { place: "machine", own: true, fragment: undefined, revision: "ibr_1", ...over });
const one = (settings: object[], over: object = {}) => ({
  machine: machines[1], ownText: "read", ownTextNotRead: false, readable: true, reason: null, at: [], compared: true, settings,
  twoForms: [], refused: [], release: null, hostname: null, ...over,
});
const change = (id: string, over: Record<string, unknown> = {}): Change => ({
  id, place: "all", act: "set", document: "", pointer: A, value: "waiting", author: ANNA, at: WHEN, revision: 7, ...over,
}) as Change;

let served: Record<string, unknown>;
let asked: string[];
let sent: { method: string; path: string; body: unknown }[];
let answers: (Response | Error | (() => Promise<Response>))[];
let writes: Writes;
let box: HTMLElement;
let root: Root;
let logged: string[];

const read = async (path: string) => {
  asked.push(path);
  if (path.startsWith("/principals?")) {
    const want = new URL(path, "http://x").searchParams.getAll("id");
    return { kind: "ok", data: { items: want.map((id) => ({ id, kind: "human", display: "Anna Example", subject: "s", issuer: "https://idp.example.test", service: null })) } };
  }
  const got = served[path];
  if (typeof got === "function") return (got as () => unknown)();
  return path in served ? { kind: "ok", data: got } : { kind: "refused", status: 404, problem: null };
};
const reads: Reads = {
  client: { read } as unknown as Reads["client"],
  settle: (res, set) => (set(res as never), false),
  undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: (res) => `FAILED ${"status" in res ? res.status : res.kind}`,
};

const json = (status: number, body: unknown, type = "application/json") => new Response(JSON.stringify(body), { status, headers: { "Content-Type": type, "Bronzeward-Epoch": "e1" } });
const refusal = (status: number, code: string, extra: Record<string, unknown> = {}) => json(status, { type: `urn:bronzeward:problem:${code}`, title: code, status, ...extra }, "application/problem+json");
const made = (over: Record<string, unknown> = {}) => json(201, change("chg_new", over));
const undone = () => new Response(null, { status: 204, headers: { "Bronzeward-Epoch": "e1" } });

const settle = async () => {
  for (let i = 0; i < 4; i++) await act(async () => void (await new Promise((r) => setTimeout(r, 10))));
};
const cluster = { id: CL, name: "orchard", endpoint: "https://192.0.2.10:6443", contract: "v1.14", talosClusterId: "tcid" };
const serve = (settings: object[], waiting: Change[] = []) => {
  served = { [`/clusters/${CL}`]: cluster, [`${AT}?place=all`]: answer("all", settings), [LIST]: { items: waiting } };
};
const serveMachine = (settings: object[], waiting: Change[] = [], over: object = {}) => {
  serve([], waiting);
  served[`${AT}?machine=mch_2`] = one(settings, over);
};
const mount = async (query = "place=all", roles: Role[] = ["viewer", "author"], revision = 58, by: Reads = reads) => {
  await act(async () => void root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles, offline: false, revision } as never }, h(ReadsProvider, { value: by }, view(AT, query, () => {}))))));
  await until(() => box.querySelector(".configuration") !== null, box);
  await settle();
};

beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  [asked, sent, answers, logged] = [[], [], [], []];
  for (const m of ["log", "info", "warn", "error", "debug"] as const) vi.spyOn(console, m).mockImplementation((...a) => void logged.push(a.join(" ")));
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  const fetchMock = vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
    const path = String(url).replace("/api/v1", "");
    if (path === "/identity") return json(200, { mode: "normal" });
    sent.push({ method: init?.method ?? "GET", path, body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined });
    const a = answers.length > 1 ? answers.shift()! : answers[0]!;
    if (a instanceof Error) throw a;
    return typeof a === "function" ? a() : a.clone();
  });
  writes = new Writes(() => "p", async () => {});
  writes.client = new Client({ token: () => "SYNTH-token", fetch: fetchMock as unknown as typeof fetch });
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
  vi.restoreAllMocks();
});

const text = () => box.textContent ?? "";
const rows = () => [...box.querySelectorAll("li.setting")];
const row = (name = "a") => rows().find((li) => li.querySelector(".setting-name")?.textContent === name)!;
const buttons = (under: Element = row()) => [...under.querySelectorAll("button")].map((b) => b.textContent);
const button = (label: string, under: Element = row()) => [...under.querySelectorAll("button")].find((b) => b.textContent === label)!;
const form = () => row().querySelector("form")!;
const field = () => form().querySelector<HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement>("input, textarea, select")!;
const said = (name = "a") => row(name).querySelector('[data-testid="change-answer"]')?.textContent ?? "";
const press = async (b: HTMLButtonElement) => {
  await act(async () => {
    b.focus();
    b.click();
  });
  await settle();
};
const open = (name = "a") => press(button("Change", row(name)));
const submit = () => press(form().querySelector<HTMLButtonElement>('button[type="submit"]')!);
const type = async (value: string) => act(async () => {
  const f = field();
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(f), "value")!.set!.call(f, value);
  f.dispatchEvent(new Event(f instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }));
});
const body = () => sent.at(-1)!.body;

describe("what the page offers", () => {
  test("it says once that a change waits and links to Changes with how many do", async () => {
    serve([line(A)], [change("chg_1"), change("chg_2", { place: "worker" })]);
    await mount();
    expect(text().split("A change that you make here waits. No machine gets it yet: saving comes in a later step.").length).toBe(2);
    const link = [...box.querySelectorAll("a")].find((a) => a.textContent === "Changes (2 wait)")!;
    expect(link.getAttribute("href")).toBe(LIST);
    expect(buttons()).toContain("Change");
    expect(row().querySelector("form")).toBeNull();
  });

  test("every page of the list is read before a row says that nothing waits", async () => {
    serve([line(A)]);
    served[LIST] = { items: [change("chg_1", { pointer: "/machine/sysctls/other" })], next: "c1" };
    served[`${LIST}?cursor=c1`] = { items: [change("chg_2")] };
    await mount();
    expect(row().querySelector(".waiting")!.textContent).toContain("Set to waiting");
    await open();
    answers = [made()];
    await type("new");
    await submit();
    expect(body()).toMatchObject({ baseRevision: 7 });
  });

  test("a list that cannot be read is said, and no row can be changed", async () => {
    serve([line(A)]);
    delete served[LIST];
    await mount();
    expect(text()).toContain("The changes that wait could not be read, so no setting can be changed here now.");
    expect(buttons()).toEqual([]);
  });

  test("a list not read yet draws no button", async () => {
    serve([line(A)]);
    served[LIST] = () => new Promise(() => {});
    await mount();
    expect(text()).toContain("Reading the changes that wait.");
    expect(buttons()).toEqual([]);
  });

  test("without the author role there is no button and the page says why once", async () => {
    serve([line(A), line("/machine/sysctls/b")], [change("chg_1")]);
    await mount("place=all", ["viewer"]);
    expect(box.querySelectorAll("li.setting button")).toHaveLength(0);
    expect(text().split("Changing a setting needs the role author.").length).toBe(2);
    expect(row().querySelector(".waiting")!.textContent).toContain("Set to waiting");
  });

  test("a server below revision 58 leaves the page as it was, and the list is not read", async () => {
    serve([line(A)]);
    await mount("place=all", ["viewer", "author"], 57);
    expect(buttons()).toEqual([]);
    expect(text()).not.toContain("saving comes");
    expect(asked.filter((p) => p.startsWith(LIST))).toEqual([]);
  });

  test("a secret, a machine's role and a row not told have no button", async () => {
    serve([
      line("/machine/sysctls/key", { value: undefined, secret: true }),
      line("/machine/type", { value: "worker" }),
      line("/machine/sysctls/n", { value: undefined }),
    ]);
    await mount();
    expect(row("key").textContent).toContain("A password or key cannot be typed here yet.");
    expect(box.querySelectorAll("li.setting button")).toHaveLength(0);
    expect(text()).toContain("A machine's role is not changed here.");
  });

  test.each(["keys", "hidden", "not-shown"])("on a machine whose own settings are %s to the person there is no button", async (ownText) => {
    serveMachine([line(A, { from: side(A) })], [], { ownText, ownTextNotRead: true, readable: null });
    await mount("machine=mch_2");
    expect(box.querySelectorAll("li.setting button")).toHaveLength(0);
    expect(text().split("You cannot change a setting of this machine here.").length).toBe(2);
  });
});

describe("the three acts", () => {
  test("set writes the typed value at this place, with no baseRevision where nothing waits", async () => {
    serve([line(A)]);
    await mount();
    await open();
    expect((field() as HTMLInputElement).value).toBe("standard");
    expect(document.activeElement).toBe(field());
    expect(form().textContent).toContain("For all machines.");
    await type("fast");
    served[LIST] = { items: [change("chg_new", { value: "fast" })] };
    answers = [made({ value: "fast" })];
    await submit();
    expect(sent).toEqual([{ method: "POST", path: LIST, body: { place: "all", act: "set", pointer: A, value: "fast" } }]);
    expect(row().querySelector("form")).toBeNull();
    expect(row().querySelector(".waiting")!.textContent).toContain("Set to fast");
    expect(row().querySelector(".waiting")!.textContent).toContain("Anna Example");
    await until(() => document.activeElement === button("Change"), box);
  });

  test("leave it out here writes no value, and a change that waits is named with its revision", async () => {
    serve([line(A, { document: "KubeNodeConfig", pointer: "/labels/tier" })], [change("chg_1", { document: "KubeNodeConfig", pointer: "/labels/tier", revision: 9 })]);
    await mount();
    await open("labels.tier");
    answers = [made({ act: "leave-out" })];
    await press(button("Leave it out here", row("labels.tier")));
    expect(body()).toEqual({ place: "all", act: "leave-out", document: "KubeNodeConfig", pointer: "/labels/tier", baseRevision: 9 });
  });

  test("on a machine, remove writes unset and says before what is left", async () => {
    serveMachine([line(A, { value: "mine", from: own(A), beats: [side(A, { value: "wide" })] })]);
    await mount("machine=mch_2");
    await open();
    expect(form().textContent).toContain("For birch only.");
    // The sentence stands under the buttons and describes the one that removes.
    const remove = button("Remove this machine's setting");
    const then = document.getElementById(remove.getAttribute("aria-describedby")!)!;
    expect(then.textContent).toBe("If you remove this machine's setting: it is then wide, from all machines, fragment base.");
    expect(remove.compareDocumentPosition(then) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    answers = [made({ place: "machine", machine: "mch_2", act: "unset" })];
    await press(button("Remove this machine's setting"));
    expect(body()).toEqual({ machine: "mch_2", act: "unset", pointer: A });
  });

  test.each<[string, object, Change[], string]>([
    ["no other text", { from: own(A) }, [], "no other place sets it."],
    ["one value inside the setting", { from: own(A), beats: [side(`${A}/x`, { value: "1" })] }, [], "the other lines here then decide."],
    ["the same value twice", { from: own(A), beats: [side(A, { value: "1" }), side(A, { value: "1", place: "role" })] }, [], "the other lines here then decide."],
    ["two values", { from: own(A), beats: [side(A, { value: "1" }), side(A, { value: "2", place: "role" })] }, [], "the other lines here then decide."],
    ["another change at a wider place", { from: own(A), beats: [side(A, { value: "1" })] }, [change("chg_w")], "the other lines here then decide."],
    ["a change of the block at a wider place", { from: own(A) }, [change("chg_w", { act: "leave-out", value: undefined, pointer: "/machine/sysctls" })], "the other lines here then decide."],
  ])("remove with %s", async (_, over, waiting, sentence) => {
    serveMachine([line(A, { value: "mine", ...over })], waiting);
    await mount("machine=mch_2");
    await open();
    expect(form().querySelector(".then")!.textContent).toBe(`If you remove this machine's setting: ${sentence}`);
  });

  test("remove with a wider place that leaves it out", async () => {
    serveMachine([line(A, { value: "mine", from: own(A), beats: [side(A, { deleted: true, value: undefined })] })]);
    await mount("machine=mch_2");
    await open();
    expect(form().querySelector(".then")!.textContent).toBe("If you remove this machine's setting: it is then left out, by all machines, fragment base.");
  });

  test("remove is not offered where the machine's own text does not speak of the row", async () => {
    serveMachine([line(A)]);
    await mount("machine=mch_2");
    await open();
    expect(buttons()).not.toContain("Remove this machine's setting");
  });
});

describe("each kind of field", () => {
  const label = line("/labels/tier", { document: "KubeNodeConfig" });
  test.each<[string, Record<string, unknown>, string, string, string]>([
    ["text true", label, "INPUT", "true", '"true"'],
    ["text that looks like a number", label, "INPUT", "110", '"110"'],
    ["a whole number", line("/port", { document: "KubePrismConfig", value: "7445" }), "INPUT", "7446", "7446"],
    ["yes or no", line("/debug", { value: "false" }), "SELECT", "true", "true"],
    ["a list", line("/machine/certSANs", { value: "- a.example\n" }), "TEXTAREA", "b.example\nc.example", "- b.example\n- c.example\n"],
    ["anything else", line("/x", { document: "UnknownConfig", value: "a: 1\n" }), "TEXTAREA", "a: 2\n", "a: 2\n"],
  ])("%s", async (_, setting, tag, value, sentAs) => {
    serve([setting]);
    await mount();
    await press(button("Change", rows()[0]!));
    const f = rows()[0]!.querySelector<HTMLInputElement>("form input, form textarea, form select")!;
    expect(f.tagName).toBe(tag);
    await act(async () => {
      Object.getOwnPropertyDescriptor(Object.getPrototypeOf(f), "value")!.set!.call(f, value);
      f.dispatchEvent(new Event(tag === "SELECT" ? "change" : "input", { bubbles: true }));
    });
    answers = [made()];
    await press(rows()[0]!.querySelector<HTMLButtonElement>('form button[type="submit"]')!);
    expect(body()).toMatchObject({ value: sentAs });
  });

  test("a press with nothing changed sends the value as it was read", async () => {
    serve([line(A, { value: "'110'" })]);
    await mount();
    await open();
    answers = [made()];
    await submit();
    expect(body()).toMatchObject({ value: "'110'" });
  });

  test("the field starts at the value that waits", async () => {
    serve([line(A)], [change("chg_1", { value: "later" })]);
    await mount();
    await open();
    expect((field() as HTMLInputElement).value).toBe("later");
    expect(form().textContent).toContain("A change by Anna Example waits here.");
  });

  test("what cannot be sent is said at the field, and nothing is sent", async () => {
    serve([line("/port", { document: "KubePrismConfig", value: "7445" })]);
    await mount();
    await press(button("Change", rows()[0]!));
    const f = rows()[0]!.querySelector("input")!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(f, "7.5");
      f.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await press(rows()[0]!.querySelector<HTMLButtonElement>('form button[type="submit"]')!);
    expect(rows()[0]!.textContent).toContain("Type a whole number.");
    expect(sent).toEqual([]);
    expect(document.activeElement).toBe(f);
  });
});

describe("a refusal stands at the field, which keeps the typed text", () => {
  test.each<[number, string, string, string]>([
    [403, "forbidden", "own-text", "You may not read this machine's own settings, so you cannot type here."],
    [404, "not-found", "", "no such machine in this cluster"],
    [422, "validation-failed", "not-built", "a network card is not configured here yet"],
    [422, "validation-failed", "role-not-here", "A machine's role is not changed here."],
    [422, "validation-failed", "secret-not-here", "Passwords and keys cannot be typed here yet."],
    [422, "validation-failed", "text-too-large", "A stored text that counts here is too large or too deeply nested to be read, so this change cannot be checked."],
    [409, "conflict", "nothing-here", "This place says nothing of its own here."],
    [422, "validation-failed", "not-a-setting", "Type the value itself."],
    [422, "validation-failed", "contract", "This version of Talos is not one that can be checked."],
    [422, "validation-failed", "not-decodable", "Talos cannot read this value."],
    [409, "conflict", "list-full", "the cluster has 1000 changes that wait; undo one first"],
    [422, "validation-failed", "too-long", "value is longer than 65536 bytes"],
    [400, "invalid-request", "", "the value is too long"],
  ])("%i %s %s", async (status, code, rule, detail) => {
    serve([line(A)]);
    await mount();
    await open();
    await type(TYPED);
    answers = [refusal(status, code, { rule, detail })];
    await submit();
    expect(said()).toContain("Not changed.");
    expect(said()).toContain(detail);
    expect((field() as HTMLInputElement).value).toBe(TYPED);
    expect(document.activeElement).toBe(field());
  });

  test("a change somebody changed: who and when, then another press replaces it", async () => {
    serve([line(A)], [change("chg_1")]);
    await mount();
    await open();
    await type(TYPED);
    served[LIST] = { items: [change("chg_1", { revision: 12, value: "theirs", at: "2026-12-21T10:00:00Z" })] };
    answers = [refusal(409, "conflict", { rule: "stale-base", change: "chg_1", revision: 12 })];
    await submit();
    expect(said()).toBe(`Anna Example changed this at ${when("2026-12-21T10:00:00Z")}. Read it above; press again to replace it.`);
    expect((field() as HTMLInputElement).value).toBe(TYPED);
    answers = [made()];
    await submit();
    expect(body()).toMatchObject({ baseRevision: 12, value: TYPED });
  });

  test("a change that was undone meanwhile: another press writes it anew", async () => {
    serve([line(A)], [change("chg_1")]);
    await mount();
    await open();
    served[LIST] = { items: [] };
    answers = [refusal(409, "conflict", { rule: "stale-base" })];
    await submit();
    expect(said()).toBe("Not changed: what waits here was not as shown. Press again.");
    answers = [made()];
    await submit();
    expect(body()).not.toHaveProperty("baseRevision");
  });

  test("a change in the way is named with its Undo, from the list read again", async () => {
    serve([line(A)]);
    await mount();
    await open();
    await type(TYPED);
    served[LIST] = { items: [change("chg_9", { act: "leave-out", value: undefined, pointer: "/machine/sysctls", revision: 3 })] };
    answers = [refusal(409, "conflict", { rule: "overlaps", change: "chg_9" })];
    await submit();
    expect(said()).toContain("A change that waits holds this setting or is inside it. Waiting at machine sysctls: Left out here. Undo it first.");
    served[LIST] = { items: [] };
    answers = [undone()];
    await press(button("Undo", row().querySelector('[data-testid="change-answer"]')!));
    expect(sent.at(-1)).toMatchObject({ method: "DELETE", path: `${LIST}/chg_9?baseRevision=3` });
    expect((field() as HTMLInputElement).value).toBe(TYPED);
    expect(text()).toContain("Undone: machine sysctls, All machines.");
    await until(() => document.activeElement === field(), box);
  });

  test.each<[string, string | undefined, string]>([
    ["shown", '"8"', 'Set to "8"'],
    ["not shown", undefined, "Set to a value not shown to you"],
  ])("a value set in the way, %s, is said as it is", async (_, value, happens) => {
    serve([line(A)]);
    await mount();
    await open();
    served[LIST] = { items: [change("chg_9", { value, pointer: "/machine/sysctls" })] };
    answers = [refusal(409, "conflict", { rule: "overlaps", change: "chg_9" })];
    await submit();
    expect(said()).toContain(`Waiting at machine sysctls: ${happens}. Undo it first.`);
  });

  test("a change in the way that is gone by the time the list is read", async () => {
    serve([line(A)]);
    await mount();
    await open();
    answers = [refusal(409, "conflict", { rule: "overlaps", change: "chg_9" })];
    await submit();
    expect(said()).toBe("Not changed: a change that waits was in the way. Press again.");
  });

  test("an answer that did not arrive is not called changed, and a second press sends the same", async () => {
    serve([line(A)]);
    await mount();
    await open();
    await type(TYPED);
    answers = [new Error("cut")];
    await submit();
    expect(said()).toBe("It is not known whether this was changed. See the notice at the top of the page.");
    expect((field() as HTMLInputElement).disabled || field().closest("fieldset")!.disabled).toBe(true);
    expect((field() as HTMLInputElement).value).toBe(TYPED);
  });

  test("a second press while the first is open sends nothing new", async () => {
    serve([line(A)]);
    await mount();
    await open();
    let done!: (r: Response) => void;
    answers = [() => new Promise<Response>((r) => void (done = r))];
    await type(TYPED);
    await submit();
    await act(async () => void form().requestSubmit());
    await settle();
    expect(sent).toHaveLength(1);
    expect(said()).toBe("Changing");
    await act(async () => done(made()));
    await settle();
  });
});

describe("a change that waits", () => {
  test("Undo from the row removes it and the cursor comes back to the row", async () => {
    serve([line(A)], [change("chg_1")]);
    await mount();
    served[LIST] = { items: [] };
    answers = [undone()];
    await press(button("Undo"));
    expect(sent).toEqual([{ method: "DELETE", path: `${LIST}/chg_1?baseRevision=7`, body: undefined }]);
    expect(row().querySelector(".waiting")).toBeNull();
    expect(row().textContent).toContain("Undone: machine.sysctls a, All machines.");
    await until(() => document.activeElement === button("Change"), box);
  });

  test("only a change of this page's place stands on the row", async () => {
    serve([line(A)], [change("chg_1", { place: "worker" }), change("chg_2", { place: "machine", machine: "mch_2" })]);
    await mount();
    expect(row().querySelector(".waiting")).toBeNull();
    await open();
    answers = [made()];
    await submit();
    expect(body()).not.toHaveProperty("baseRevision");
  });
});

describe("a typed value", () => {
  test("it is in no address, title, id, log or storage, and leaving asks first", async () => {
    serve([line(A)]);
    await mount();
    await open();
    expect(unsaved.size).toBe(0);
    await type(TYPED);
    const asks = vi.fn((_: string) => false);
    vi.stubGlobal("confirm", asks);
    expect(leaving(writes, "/clusters")).toBe(false);
    expect(asks.mock.calls[0]![0]).toContain("Unsaved text in the setting machine.sysctls a: leaving drops it.");
    expect(asks.mock.calls[0]![0]).not.toContain(TYPED);
    vi.unstubAllGlobals();
    answers = [refusal(422, "validation-failed", { rule: "secret-not-here", detail: "Passwords and keys cannot be typed here yet." })];
    await submit();
    const attributes = [...box.querySelectorAll("*")].flatMap((e) => ["id", "title", "href", "aria-label"].map((a) => e.getAttribute(a)));
    expect([...attributes, ...asked, ...sent.map((s) => s.path), location.href, document.title, ...logged, JSON.stringify([localStorage, sessionStorage])].join(" ")).not.toContain(TYPED);
    await press(button("Cancel"));
    expect(unsaved.size).toBe(0);
    expect(row().querySelector("form")).toBeNull();
    await open();
    expect((field() as HTMLInputElement).value).toBe("standard");
  });
});

describe("a write says what the person saw", () => {
  const send = (name: string) => press(row(name).querySelector<HTMLButtonElement>('form button[type="submit"]')!);

  test.each<[string, Change[], Record<string, unknown>]>([
    ["nothing waited", [], {}],
    ["a change waited", [change("chg_1")], { baseRevision: 7 }],
  ])("the base is taken as the panel opens, also where the list is read again since: %s", async (_, waiting, base) => {
    serve([line(A), line("/machine/sysctls/b")], waiting);
    await mount();
    await open("a");
    await open("b");
    served[LIST] = { items: [change("chg_1", { revision: 8, value: "theirs" })] };
    answers = [made({ pointer: "/machine/sysctls/b" })];
    await send("b");
    await send("a");
    expect(body()).toEqual({ place: "all", act: "set", pointer: A, value: waiting.length === 0 ? "standard" : "waiting", ...base });
  });

  test("after its own Undo the form writes anew", async () => {
    serve([line(A)], [change("chg_1")]);
    await mount();
    await open();
    served[LIST] = { items: [] };
    answers = [undone()];
    await press(button("Undo"));
    answers = [made()];
    await submit();
    expect(body()).not.toHaveProperty("baseRevision");
  });

  test("Undo waits while the row's write is open, and the write while Undo is", async () => {
    serve([line(A)], [change("chg_1")]);
    await mount();
    await open();
    let done!: (r: Response) => void;
    answers = [() => new Promise<Response>((r) => void (done = r))];
    await submit();
    expect(button("Undo").disabled).toBe(true);
    await act(async () => done(made()));
    await settle();
    await open();
    answers = [() => new Promise<Response>((r) => void (done = r))];
    await press(button("Undo"));
    expect(form().querySelector<HTMLButtonElement>('button[type="submit"]')!.disabled).toBe(true);
    await act(async () => done(undone()));
    await settle();
  });
});

describe("what is typed is not lost or sent by surprise", () => {
  test.each<[string, string]>([
    ["place=all", "place=worker"],
    ["machine=mch_2", "machine=mch_1"],
    ["place=all", "machine=mch_1"],
  ])("going from %s to %s asks first", async (from, to) => {
    serve([line(A)]);
    await mount();
    await open();
    await type(TYPED);
    const asks = vi.fn((_: string) => false);
    vi.stubGlobal("confirm", asks);
    expect(leaving(writes, `${AT}?${to}`, false, `${AT}?${from}`)).toBe(false);
    expect(leaving(writes, `${AT}?${from}`, false, `${AT}?${from}`)).toBe(true);
    expect(asks).toHaveBeenCalledTimes(1);
    vi.unstubAllGlobals();
  });

  test("closing one of two panels of one setting keeps the other's text guarded", async () => {
    serve([line(A, { machines: ["mch_1"] }), line(A, { value: "other", machines: ["mch_2"] })]);
    await mount();
    for (const i of [0, 1]) {
      await press(button("Change", rows()[i]!));
      const f = rows()[i]!.querySelector("input")!;
      await act(async () => {
        Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(f, TYPED);
        f.dispatchEvent(new Event("input", { bubbles: true }));
      });
    }
    await press(button("Cancel", rows()[0]!));
    expect(unsaved.size).toBe(1);
    await press(button("Cancel", rows()[1]!));
    expect(unsaved.size).toBe(0);
  });

  test("an open panel closes once the machine's own settings may not be read", async () => {
    serveMachine([line(A)]);
    await mount("machine=mch_2");
    await open();
    await type(TYPED);
    serveMachine([line(A)], [], { ownText: "hidden", ownTextNotRead: true, readable: null });
    await mount("machine=mch_2", ["viewer", "author"], 58, { ...reads, again: 1 });
    expect(text()).toContain("You cannot change a setting of this machine here.");
    expect(row().querySelector("form")).toBeNull();
    expect(unsaved.size).toBe(0);
    expect(sent).toEqual([]);
  });
});

test("a whole document that is shown can be left out", async () => {
  serve([line("", { document: "UnknownConfig/x", value: "{}\n" })]);
  await mount();
  await press(button("Change", rows()[0]!));
  expect(rows()[0]!.querySelector("form input, form textarea, form select")).toBeNull();
  answers = [made({ act: "leave-out" })];
  await press(button("Leave it out here", rows()[0]!));
  expect(body()).toEqual({ place: "all", act: "leave-out", document: "UnknownConfig/x", pointer: "" });
});

test("the list field says what it leaves out", async () => {
  serve([line("/machine/certSANs", { value: "- a.example\n" })]);
  await mount();
  await press(button("Change", rows()[0]!));
  expect(rows()[0]!.querySelector("form small")!.textContent).toBe(" One value on each line. Spaces around a value and empty lines are left out.");
});

test("the press after a stale base names the revision that refusal named, not a later one", async () => {
  serve([line(A), line("/machine/sysctls/b")], [change("chg_1")]);
  await mount();
  await open("a");
  served[LIST] = { items: [change("chg_1", { revision: 8 })] };
  answers = [refusal(409, "conflict", { rule: "stale-base", change: "chg_1", revision: 8 })];
  await press(row("a").querySelector<HTMLButtonElement>('form button[type="submit"]')!);
  await open("b");
  served[LIST] = { items: [change("chg_1", { revision: 9 })] };
  answers = [made({ pointer: "/machine/sysctls/b" })];
  await press(row("b").querySelector<HTMLButtonElement>('form button[type="submit"]')!);
  await press(row("a").querySelector<HTMLButtonElement>('form button[type="submit"]')!);
  expect(body()).toMatchObject({ pointer: A, baseRevision: 8 });
});

test("an Undo that was refused keeps the base the panel was opened with", async () => {
  serve([line(A)], [change("chg_1")]);
  await mount();
  await open();
  answers = [refusal(403, "forbidden", { detail: "no" })];
  await press(button("Undo"));
  answers = [made()];
  await submit();
  expect(body()).toMatchObject({ baseRevision: 7 });
});

test("an open panel closes once its row is a secret", async () => {
  serve([line(A)]);
  await mount();
  await open();
  await type(TYPED);
  serve([line(A, { value: undefined, secret: true })]);
  await mount("place=all", ["viewer", "author"], 58, { ...reads, again: 1 });
  expect(row().querySelector("form")).toBeNull();
  expect(unsaved.size).toBe(0);
  expect(sent).toEqual([]);
});

test("an Undo answered after the panel was opened leaves the cursor in the field", async () => {
  serve([line(A)], [change("chg_1")]);
  await mount();
  let done!: (r: Response) => void;
  answers = [() => new Promise<Response>((r) => void (done = r))];
  await press(button("Undo"));
  await open();
  served[LIST] = { items: [] };
  await act(async () => done(undone()));
  await settle();
  expect(document.activeElement).toBe(field());
});

test("a place that is no place and a machine of the same name are two pages", async () => {
  serve([line(A)]);
  await mount();
  await open();
  await type(TYPED);
  const asks = vi.fn((_: string) => false);
  vi.stubGlobal("confirm", asks);
  expect(leaving(writes, `${AT}?machine=mch_1`, false, `${AT}?place=mch_1`)).toBe(false);
  vi.unstubAllGlobals();
});

test("a later change than the refusal named is not offered to be replaced", async () => {
  serve([line(A)], [change("chg_1")]);
  await mount();
  await open();
  served[LIST] = { items: [change("chg_1", { revision: 9 })] };
  answers = [refusal(409, "conflict", { rule: "stale-base", change: "chg_1", revision: 8 })];
  await submit();
  expect(said()).toBe("Not changed: what waits here was not as shown. Press again.");
});

test("after a stale base, an Undo of the change makes the next press write anew", async () => {
  serve([line(A)], [change("chg_1")]);
  await mount();
  await open();
  served[LIST] = { items: [change("chg_1", { revision: 8 })] };
  answers = [refusal(409, "conflict", { rule: "stale-base", change: "chg_1", revision: 8 })];
  await submit();
  served[LIST] = { items: [] };
  answers = [undone()];
  await press(button("Undo"));
  answers = [made()];
  await submit();
  expect(body()).not.toHaveProperty("baseRevision");
});

test("a machine's page is the same page whatever place the address also names", async () => {
  serve([line(A)]);
  await mount();
  await open();
  await type(TYPED);
  expect(leaving(writes, `${AT}?machine=mch_1`, false, `${AT}?machine=mch_1&place=worker`)).toBe(true);
});

test.each<[string, string[], string[]]>([
  ["added above it", [A], ["/machine/sysctls/0", A]],
  ["removed above it", ["/machine/sysctls/0", A], [A]],
])("a reread with a setting %s keeps the row and its open panel", async (_, before, after) => {
  serve(before.map((p) => line(p)));
  await mount();
  await open();
  const parts = () => [row(), row().closest("section.sheet"), row().closest(".sheet-group"), field()];
  const held = parts();
  // The shell reads again when the browser is back online; this answer comes late.
  let answered!: () => void;
  const late = new Promise<void>((r) => void (answered = r));
  served[`${AT}?place=all`] = async () => (await late, { kind: "ok", data: answer("all", after.map((p) => line(p))) });
  await mount("place=all", ["viewer", "author"], 58, { ...reads, again: 1 });
  expect(parts().every((e, i) => e === held[i])).toBe(true);
  await act(async () => answered());
  await settle();
  expect(rows()).toHaveLength(after.length);
  expect(parts().every((e, i) => e === held[i])).toBe(true);
});

describe("a reread does not lose or move what is typed", () => {
  const HELD = "The page read a newer answer and holds it back while you type. Read again shows it now: the open fields close, and what you typed in them is gone.";
  let times = 0;
  const reread = (query = "place=all") => mount(query, ["viewer", "author"], 58, { ...reads, again: ++times });
  const serveWorker = (all: object[], worker: object[]) => {
    serve(all);
    served[`${AT}?place=worker`] = answer("worker", worker);
  };
  const b = "/machine/sysctls/b";
  const typeAt = async (under: Element, value: string) => act(async () => {
    const f = under.querySelector("input")!;
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(f, value);
    f.dispatchEvent(new Event("input", { bubbles: true }));
  });
  // The panel of `a` holds typed text while a reread adds the setting `b`.
  const held = async () => {
    serve([line(A)]);
    await mount();
    await open();
    await type(TYPED);
    serve([line(A), line(b)]);
    await reread();
  };

  test("the shown answer stays and the panel says so, with Read again", async () => {
    await held();
    expect(rows()).toHaveLength(1);
    expect(field().value).toBe(TYPED);
    expect(form().querySelector('[data-testid="status"]')!.textContent).toBe(HELD);
    expect(buttons()).toContain("Read again");
  });

  test("Read again closes the fields, shows the newer answer and leaves the cursor on the row", async () => {
    await held();
    await press(button("Read again"));
    expect(rows()).toHaveLength(2);
    expect(row().querySelector("form")).toBeNull();
    expect(unsaved.size).toBe(0);
    await until(() => document.activeElement === button("Change"), box);
  });

  test("Cancel shows the newer answer by itself", async () => {
    await held();
    await press(button("Cancel"));
    expect(rows()).toHaveLength(2);
  });

  test("a press that succeeded shows the newer answer by itself", async () => {
    await held();
    answers = [made()];
    await submit();
    expect(rows()).toHaveLength(2);
  });

  test("the text put back by hand shows the newer answer by itself, with the panel open", async () => {
    await held();
    await type("standard");
    await settle();
    expect(rows()).toHaveLength(2);
    expect(field().value).toBe("standard");
    expect(text()).not.toContain("holds it back");
  });

  test("the hold counts for the page: one of two typing panels closed still holds", async () => {
    serve([line(A), line(b)]);
    await mount();
    await open("a");
    await open("b");
    await typeAt(row("a"), TYPED);
    await typeAt(row("b"), TYPED);
    serve([line(A), line(b), line("/machine/sysctls/c")]);
    await reread();
    await press(button("Cancel", row("a")));
    expect(rows()).toHaveLength(2);
    await press(button("Cancel", row("b")));
    expect(rows()).toHaveLength(3);
  });

  test("an answer that says the same is taken and nothing is said", async () => {
    serve([line(A)]);
    await mount();
    await open();
    await type(TYPED);
    serve([line(A)]);
    await reread();
    expect(text()).not.toContain("holds it back");
  });

  test("a winner that moves to a wider place does not move the row", async () => {
    serveWorker([line(A)], [line(A, { from: side(A, { place: "role" }) })]);
    await mount("place=worker");
    await open();
    await type(TYPED);
    const section = row().closest("section.near");
    serveWorker([line(A)], []);
    await reread("place=worker");
    expect(row().closest("section.near")).toBe(section);
    expect(field().value).toBe(TYPED);
  });

  test("a machine's line that moves to another part of its page stays where it is", async () => {
    serveMachine([line(A, { value: "mine", from: own(A) })]);
    await mount("machine=mch_2");
    await open();
    await type(TYPED);
    const section = row().closest("section.near");
    serveMachine([line(A)]);
    await reread("machine=mch_2");
    expect(row().closest("section.near")).toBe(section);
    expect(field().value).toBe(TYPED);
  });

  test("with two rows of one setting the open panel does not move to the other", async () => {
    const second = line(A, { value: "other", machines: ["mch_2"] });
    serve([line(A, { machines: ["mch_1"] }), second]);
    await mount();
    await press(button("Change", rows()[1]!));
    await typeAt(rows()[1]!, TYPED);
    serve([second]);
    await reread();
    expect(rows()).toHaveLength(2);
    expect(rows()[1]!.querySelector("input")!.value).toBe(TYPED);
  });

  const hidden = { value: undefined, secret: true };
  const SECRET = "secret, kept in OpenBao";

  test.each<[string, Record<string, unknown>, string]>([
    ["is not told", { value: undefined }, "not told"],
    ["turns secret", hidden, SECRET],
  ])("an answer in which the typed row %s is shown at once, and its panel closes", async (_, over, says) => {
    serve([line(A)]);
    await mount();
    await open();
    await type("standard1");
    serve([line(A, over)]);
    await reread();
    expect(row().textContent).toContain(says);
    expect(row().querySelector("form")).toBeNull();
    expect(unsaved.size).toBe(0);
    serve([line(A, over), line(b)]);
    await reread();
    expect(rows()).toHaveLength(2);
  });

  test("another row that turns secret is shown at once, and the typed panel stays", async () => {
    serve([line(A), line(b)]);
    await mount();
    await open();
    await type(TYPED);
    serve([line(A), line(b, hidden)]);
    await reread();
    expect(row("b").textContent).toContain(SECRET);
    expect(field().value).toBe(TYPED);
  });

  test("the typed row of two of one setting turns secret while the other is secret already", async () => {
    const first = line(A, { ...hidden, machines: ["mch_1"] });
    serve([first, line(A, { value: "other", machines: ["mch_2"] })]);
    await mount();
    await press(button("Change", rows()[1]!));
    await typeAt(rows()[1]!, TYPED);
    serve([first, line(A, { ...hidden, machines: ["mch_2"] })]);
    await reread();
    expect(rows()[1]!.textContent).toContain(SECRET);
    expect(rows()[1]!.querySelector("form")).toBeNull();
  });

  test("the typed row turns secret while the other row of its setting stops being one", async () => {
    serve([line(A, { ...hidden, machines: ["mch_1"] }), line(A, { value: "other", machines: ["mch_2"] })]);
    await mount();
    await press(button("Change", rows()[1]!));
    await typeAt(rows()[1]!, TYPED);
    serve([line(A, { machines: ["mch_1"] }), line(A, { ...hidden, machines: ["mch_2"] })]);
    await reread();
    expect(rows()[1]!.textContent).toContain(SECRET);
    expect(rows()[1]!.querySelector("form")).toBeNull();
  });

  // The rule may show an answer too early and never too late: the typed row keeps its text.
  test("a machine that joins a secret row is shown at once, and the typed text stays", async () => {
    serve([line(A), line(b, { ...hidden, machines: ["mch_1"] })]);
    await mount();
    await open();
    await type(TYPED);
    serve([line(A), line(b, { ...hidden, machines: ["mch_1", "mch_2"] }), line("/machine/sysctls/c")]);
    await reread();
    expect(rows()).toHaveLength(3);
    expect(field().value).toBe(TYPED);
  });

  test("an override under a row that turns secret is shown at once", async () => {
    const over = (o: object) => line(A, { overriddenBy: [{ ...side(A, { place: "role" }), machines: ["mch_2"], ...o }] });
    serve([over({ value: "SYNTH-OVERRIDE" }), line(b)]);
    await mount();
    await open("b");
    await typeAt(row("b"), TYPED);
    expect(text()).toContain("SYNTH-OVERRIDE");
    serve([over(hidden), line(b)]);
    await reread();
    expect(text()).not.toContain("SYNTH-OVERRIDE");
  });

  test("a secret that the workers' answer held before does not end the hold", async () => {
    const worker = [line(A, { ...hidden, from: side(A, { place: "role" }), machines: ["mch_2"] })];
    serveWorker([line(A), line(b)], worker);
    await mount("place=worker");
    await open("b");
    await typeAt(row("b"), TYPED);
    const before = rows().length;
    serveWorker([line(A), line(b), line("/machine/sysctls/c")], worker);
    await reread("place=worker");
    expect(rows()).toHaveLength(before);
  });

  test("a role value that gives way to a secret of All machines is shown at once", async () => {
    const all = (o: object = {}) => line(A, { ...hidden, ...o });
    const roles = { from: side(A, { place: "role", value: "SYNTH-ROLE" }), value: "SYNTH-ROLE", machines: ["mch_2"] };
    serveWorker([all({ overriddenBy: [{ ...side(A, { place: "role", value: "SYNTH-ROLE" }), machines: ["mch_2"] }] }), line(b)], [line(A, roles)]);
    await mount("place=worker");
    expect(text()).toContain("SYNTH-ROLE");
    await open("b");
    await typeAt(row("b"), TYPED);
    serveWorker([all(), line(b)], []);
    await reread("place=worker");
    expect(text()).not.toContain("SYNTH-ROLE");
    expect(text()).toContain(SECRET);
  });

  test("a machine's value that gives way to a secret of a wider place is shown at once", async () => {
    const wide = { ...side(A), ...hidden };
    serveMachine([line(A, { value: "SYNTH-ROLE", from: side(A, { place: "role", value: "SYNTH-ROLE" }), beats: [wide], machines: ["mch_2"] }), line(b)]);
    await mount("machine=mch_2");
    expect(text()).toContain("SYNTH-ROLE");
    await open("b");
    await typeAt(row("b"), TYPED);
    serveMachine([line(A, { ...hidden, from: wide, machines: ["mch_2"] }), line(b)]);
    await reread("machine=mch_2");
    expect(text()).not.toContain("SYNTH-ROLE");
    expect(text()).toContain(SECRET);
  });

  test.each([["place=all", "not-settings"], ["machine=mch_2", "secret-not-text"]])("an answer that is no longer readable is shown at once (%s)", async (query, reason) => {
    const give = (settings: object[], over: object) => {
      if (query !== "place=all") return serveMachine(settings, [], over);
      serve([]);
      served[`${AT}?place=all`] = { ...answer("all", settings), ...over };
    };
    give([line(A, { value: "SYNTH-OLD", from: side(A, { value: "SYNTH-OLD" }), machines: ["mch_2"] }), line(b)], {});
    await mount(query);
    expect(text()).toContain("SYNTH-OLD");
    await open("b");
    await typeAt(row("b"), TYPED);
    give([], { readable: false, reason });
    await reread(query);
    expect(text()).not.toContain("SYNTH-OLD");
  });

  test.each([["stays in", true], ["leaves", false]])("a wider value that turns secret while its machine %s the role is shown at once", async (_, stays) => {
    const give = (over: object, members: boolean) => {
      serve([line(A, { ...over, machines: ["mch_2"] }), line(b)]);
      served[`${AT}?place=worker`] = { ...answer("worker", []), ...(members ? {} : { machines: [] }) };
    };
    give({ value: "SYNTH-OLD" }, true);
    await mount("place=worker");
    expect(text()).toContain("SYNTH-OLD");
    await open("b");
    await typeAt(row("b"), TYPED);
    give(hidden, stays);
    await reread("place=worker");
    expect(text()).not.toContain("SYNTH-OLD");
  });

  test("an override that another fragment replaces with a secret is shown at once", async () => {
    const over = (o: object, from: object = {}) => line(A, { overriddenBy: [{ ...side(A, { place: "role", ...from }), machines: ["mch_2"], ...o }] });
    serve([over({ value: "SYNTH-OVERRIDE" }), line(b)]);
    await mount();
    await open("b");
    await typeAt(row("b"), TYPED);
    serve([over(hidden, { fragment: "vault", revision: "frv_vault" }), line(b)]);
    await reread();
    expect(text()).not.toContain("SYNTH-OVERRIDE");
  });

  test("a setting that is secret from its first answer is shown at once, and the typed text stays", async () => {
    serve([line(A)]);
    await mount();
    await open();
    await type(TYPED);
    serve([line(A), line(b, hidden)]);
    await reread();
    expect(rows()).toHaveLength(2);
    expect(field().value).toBe(TYPED);
  });

  test("an answer that hides the machine's own settings is shown at once, and the panel closes", async () => {
    serveMachine([line(A, { value: "mine", from: own(A) })]);
    await mount("machine=mch_2");
    await open();
    await type(TYPED);
    serveMachine([line(A)], [], { ownText: "hidden", ownTextNotRead: true, readable: null });
    await reread("machine=mch_2");
    expect(text()).toContain("a warden hid them");
    expect(box.querySelector("form")).toBeNull();
  });

  test.each<[string, () => Promise<void>]>([
    ["Read again", () => press(button("Read again"))],
    ["Cancel", () => press(button("Cancel"))],
    ["a press that succeeded", async () => {
      answers = [made()];
      await submit();
    }],
  ])("after %s a row that moves leaves the cursor in the page's column", async (_, act_) => {
    serveWorker([line(A)], [line(A, { from: side(A, { place: "role" }) })]);
    await mount("place=worker");
    await open();
    await type(TYPED);
    serveWorker([line(A)], []);
    await reread("place=worker");
    await act_();
    expect(row().closest("details.far")).not.toBeNull();
    await until(() => document.activeElement === box.querySelector(".configuration > div"), box);
  });

  // Outside act, as a browser delivers it: the answer is set and not yet drawn when the character arrives.
  test("a newer answer that arrives with the first typed character is held", async () => {
    serve([line(A)]);
    await mount();
    await open();
    let give!: (v: unknown) => void;
    served[`${AT}?place=all`] = () => new Promise((r) => void (give = r));
    await reread();
    const env = globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean };
    env.IS_REACT_ACT_ENVIRONMENT = false;
    give({ kind: "ok", data: answer("all", [line(A), line(b)]) });
    for (let i = 0; i < 30; i++) await null;
    const f = field();
    Object.getOwnPropertyDescriptor(Object.getPrototypeOf(f), "value")!.set!.call(f, TYPED);
    f.dispatchEvent(new Event("input", { bubbles: true }));
    await new Promise((r) => setTimeout(r, 50));
    env.IS_REACT_ACT_ENVIRONMENT = true;
    expect(rows()).toHaveLength(1);
    // The answer had arrived.
    await press(button("Cancel"));
    expect(rows()).toHaveLength(2);
  });
});

describe("Undo and what another panel or refusal says", () => {
  test("Undo of the waiting change keeps a refusal that has nothing to do with it", async () => {
    serve([line(A)], [change("chg_1")]);
    await mount();
    await open();
    answers = [refusal(422, "validation-failed", { rule: "not-decodable", detail: "Talos cannot read this value." })];
    await submit();
    served[LIST] = { items: [] };
    answers = [undone()];
    await press(button("Undo"));
    expect(said()).toContain("Talos cannot read this value.");
  });

  test("Undo from a second row of the setting costs the first panel no refused press", async () => {
    serve([line(A, { machines: ["mch_1"] }), line(A, { value: "other", machines: ["mch_2"] })], [change("chg_1")]);
    await mount();
    await press(button("Change", rows()[0]!));
    served[LIST] = { items: [] };
    answers = [undone()];
    await press(button("Undo", rows()[1]!));
    answers = [made()];
    await press(rows()[0]!.querySelector<HTMLButtonElement>('form button[type="submit"]')!);
    expect(body()).not.toHaveProperty("baseRevision");
  });

  test("a value refused on this page does not bring back the base of before a stale-base refusal", async () => {
    serve([line(A, { value: "{a: 1}\n" })], [change("chg_1", { value: "{a: 2}\n" })]);
    await mount();
    await open();
    served[LIST] = { items: [change("chg_2", { revision: 9 })] };
    answers = [refusal(409, "conflict", { rule: "stale-base", change: "chg_2", revision: 9 })];
    await submit();
    await type("  ");
    await submit();
    expect(said()).toBe("Type a value.");
    served[LIST] = { items: [] };
    answers = [undone()];
    await press(button("Undo"));
    answers = [made()];
    await type("{a: 3}");
    await submit();
    expect(body()).not.toHaveProperty("baseRevision");
  });

  test("the answer to a write of before does not change the base of a panel opened since", async () => {
    let times = 0;
    const reread = () => mount("place=all", ["viewer", "author"], 58, { ...reads, again: ++times });
    serve([line(A), line("/machine/sysctls/b")], [change("chg_1")]);
    await mount();
    await open();
    let give!: (r: Response) => void;
    answers = [() => new Promise<Response>((r) => void (give = r))];
    await submit();
    await open("b");
    await act(async () => {
      const f = row("b").querySelector("input")!;
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(f, TYPED);
      f.dispatchEvent(new Event("input", { bubbles: true }));
    });
    serve([line(A), line("/machine/sysctls/b"), line("/machine/sysctls/c")], [change("chg_1")]);
    await reread();
    await press(button("Read again", row("b")));
    await open();
    await act(async () => give(refusal(409, "conflict", { rule: "stale-base", change: "chg_1", revision: 8 })));
    await settle();
    answers = [made()];
    await submit();
    expect(body()).toMatchObject({ pointer: A, baseRevision: 7 });
  });

  test("Undo from a second row of the change that a refusal named costs no further refused press", async () => {
    serve([line(A, { machines: ["mch_1"] }), line(A, { value: "other", machines: ["mch_2"] })], [change("chg_1")]);
    await mount();
    await press(button("Change", rows()[0]!));
    served[LIST] = { items: [change("chg_2", { revision: 9 })] };
    answers = [refusal(409, "conflict", { rule: "stale-base", change: "chg_2", revision: 9 })];
    const send = () => press(rows()[0]!.querySelector<HTMLButtonElement>('form button[type="submit"]')!);
    await send();
    served[LIST] = { items: [] };
    answers = [undone()];
    await press(button("Undo", rows()[1]!));
    answers = [made()];
    await send();
    expect(body()).not.toHaveProperty("baseRevision");
  });
});
