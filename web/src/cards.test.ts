// The network cards on the Configuration page of a machine (ginsys/bronzeward#1731, persistence-api.md §3.1.2 and §3.7):
// what each card has and which text says it, the one form that writes a card, and what stands where no card can be typed.

// @vitest-environment happy-dom
import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { type Change } from "./changes.ts";
import { WritesProvider } from "./forms.tsx";
import { ReadsProvider, type Reads } from "./list.tsx";
import { Client } from "./request.ts";
import { view } from "./resources.tsx";
import { type Role, ShellContext } from "./shell.tsx";
import { until } from "./test-until.ts";
import { Writes } from "./write.ts";

const CL = "cl_aaaa";
const AT = `/clusters/${CL}/configuration`;
const LIST = `/clusters/${CL}/changes`;
const ONE = `${AT}?machine=mch_2`;
const CARDS = `${ONE}&cards=true`;
const ANNA = `idn_${"a".repeat(26)}`;
const LINKS = "/machine/network/interfaces";
const machines = [
  { id: "mch_1", name: "alder", role: "controlplane" },
  { id: "mch_2", name: "birch", role: "worker" },
];

const side = (document: string, pointer: string, over: object = {}) => ({ place: "all", own: false, fragment: "base", revision: "frv_base", document, pointer, ...over });
const own = (document: string, pointer: string) => side(document, pointer, { place: "machine", own: true, fragment: undefined, revision: "ibr_1" });
const line = (document: string, pointer: string, over: Record<string, unknown> = {}) => ({
  document, pointer, value: "x", decidedBy: "place", from: side(document, pointer), ...over,
});
const one = (settings: object[], over: object = {}) => ({
  machine: machines[1], ownText: "read", ownTextNotRead: false, readable: true, reason: null, at: [], compared: true, settings,
  twoForms: [], refused: [], release: null, hostname: null, ...over,
});
const card = (name: string, over: object = {}) => ({ name, addresses: ["192.0.2.10/24"], gateways: ["192.0.2.1"], dhcp: false, ...over });
const change = (id: string, over: Record<string, unknown> = {}): Change => ({
  id, place: "machine", machine: "mch_2", act: "set", card: "eth0", addresses: ["192.0.2.11/24"], gateways: [], dhcp: false,
  author: ANNA, at: "2026-12-20T09:12:00Z", revision: 7, ...over,
}) as unknown as Change;

let served: Record<string, unknown>;
let asked: string[];
let sent: { method: string; path: string; body: unknown }[];
let answers: Response[];
let writes: Writes;
let box: HTMLElement;
let root: Root;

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
const refusal = (detail: string, extra: Record<string, unknown>) =>
  json(422, { type: "urn:bronzeward:problem:validation-failed", title: "validation-failed", status: 422, detail, ...extra }, "application/problem+json");
const made = () => json(201, change("chg_new"));

const settle = async () => {
  for (let i = 0; i < 4; i++) await act(async () => void (await new Promise((r) => setTimeout(r, 10))));
};
// The machine's own answer, and the one that also gives the cards.
const serve = (cards: object[] | undefined, settings: object[] = [], waiting: Change[] = [], other: object = { dhcp: false }) => {
  served = {
    [`/clusters/${CL}`]: { id: CL, name: "orchard", endpoint: "https://192.0.2.10:6443", contract: "v1.14", talosClusterId: "tcid" },
    [`${AT}?place=all`]: { place: "all", machines, withoutRole: [], ownTextNotRead: true, readable: true, reason: null, notRead: [], compared: false, settings: [], refused: [] },
    [ONE]: one(settings),
    [CARDS]: one(settings, { ...(cards !== undefined && { cards }), otherCards: other }),
    [LIST]: { items: waiting },
  };
};
const mount = async (query = "machine=mch_2", roles: Role[] = ["viewer", "author"], revision = 67) => {
  await act(async () => void root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles, offline: false, revision } as never }, h(ReadsProvider, { value: reads }, view(AT, query, () => {}))))));
  await until(() => box.querySelector(".configuration") !== null, box);
  await settle();
};

beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  [asked, sent, answers] = [[], [], []];
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  const fetchMock = vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
    const path = String(url).replace("/api/v1", "");
    if (path === "/identity") return json(200, { mode: "normal" });
    sent.push({ method: init?.method ?? "GET", path, body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined });
    return (answers.length > 1 ? answers.shift()! : answers[0]!).clone();
  });
  writes = new Writes(() => "p", async () => {});
  writes.client = new Client({ token: () => "SYNTH-token", fetch: fetchMock as unknown as typeof fetch });
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
  vi.restoreAllMocks();
});

const section = () => box.querySelector<HTMLElement>('section[aria-label="Network cards"]')!;
const item = (name: string) => [...section().querySelectorAll<HTMLElement>("li.card")].find((li) => li.querySelector("b")!.textContent === name)!;
const button = (label: string, under: Element = section()) => [...under.querySelectorAll("button")].find((b) => b.textContent === label)!;
const press = async (b: HTMLButtonElement) => {
  await act(async () => {
    b.focus();
    b.click();
  });
  await settle();
};
const show = async () => press(button("Show network cards"));
const form = () => section().querySelector("form")!;
const addresses = () => form().querySelector("textarea")!;
const input = (label: string) => [...form().querySelectorAll("label")].find((l) => l.firstChild!.textContent === label || l.textContent === label)!.querySelector("input")!;
const dhcp = (word: "On" | "Off") => input(word);
const type = async (field: HTMLInputElement | HTMLTextAreaElement, value: string) => {
  await act(async () => {
    Object.getOwnPropertyDescriptor(Object.getPrototypeOf(field), "value")!.set!.call(field, value);
    field.dispatchEvent(new Event("input", { bubbles: true }));
  });
};
// The page reads again, as after a reconnect, or under `over`.
let regained = 0;
const newer = async (over: Partial<Reads> = { again: ++regained }, revision = 67) => {
  await act(async () => void root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["viewer", "author"], offline: false, revision } as never }, h(ReadsProvider, { value: { ...reads, ...over } }, view(AT, "machine=mch_2", () => {}))))));
  await settle();
};
const submit = async (label = "Change") => press(button(label, form()));
const change1 = async (name: string) => press(button("Change", item(name)));
const values = () => ({ addresses: addresses().value, v4: input("Gateway IPv4").value, v6: input("Gateway IPv6").value, dhcp: dhcp("On").checked });
const body = () => sent.at(-1)!.body;
const saidAt = (of: Element) => [...of.querySelectorAll('[role="alert"]')].map((e) => e.textContent);

describe("the cards of a machine", () => {
  test("are read only when a person opens them, and the page says that it reads them", async () => {
    serve([card("eth0")]);
    await mount();
    expect(asked).not.toContain(CARDS);
    let answer!: () => void;
    const data = served[CARDS];
    served[CARDS] = () => new Promise((r) => void (answer = () => r({ kind: "ok", data })));
    await show();
    expect(section().textContent).toContain("Loading the network cards");
    await act(async () => answer());
    await settle();
    expect(item("eth0")).toBeDefined();
  });

  test("a read that fails offers Read again and never an empty list", async () => {
    serve([card("eth0")]);
    await mount();
    const data = served[CARDS];
    delete served[CARDS];
    await show();
    expect(section().textContent).toContain("FAILED 404");
    expect(section().querySelector("li.card")).toBeNull();
    expect(button("Add a card")).toBeUndefined();
    served[CARDS] = data;
    await press(button("Read again"));
    expect(item("eth0")).toBeDefined();
  });

  test("need revision 67 of the server", async () => {
    serve([card("eth0")]);
    await mount("machine=mch_2", ["author"], 66);
    expect(section().textContent).toContain("This server serves API revision 66; reading the network cards needs revision 67 or later.");
    expect(button("Show network cards")).toBeUndefined();
  });

  test("each with its addresses, both gateways, DHCP and the texts that say so", async () => {
    const list = "- interface: eth1\n  dhcp: true\n";
    serve(
      [card("eth0"), card("eth1", { addresses: [], gateways: [], dhcp: true }), card("eth2", { addresses: ["2001:db8::10/64"], gateways: ["2001:db8::1"] })],
      [
        line("LinkConfig/eth0", "/addresses"),
        line("LinkConfig/eth0", "/routes", { from: own("LinkConfig/eth0", "/routes") }),
        line("LinkConfig/eth0", "/mtu", { from: side("LinkConfig/eth0", "/mtu", { fragment: "other" }) }),
        line("", LINKS, { value: list }),
        // A part whose giver the answer does not name: no words rather than a guess.
        line("LinkConfig/eth2", "/addresses"),
        line("LinkConfig/eth2", "/routes", { from: undefined, decidedBy: "together", sides: [side("LinkConfig/eth2", "/routes")] }),
      ],
    );
    await mount();
    await show();
    expect(item("eth0").querySelector(".has")!.textContent).toBe("192.0.2.10/24 · IPv4 gateway 192.0.2.1 · no IPv6 gateway · DHCPv4 off");
    expect(item("eth0").querySelector(".by")!.textContent).toBe("Set by: all machines, fragment base; its own settings");
    expect(item("eth1").querySelector(".has")!.textContent).toBe("no fixed address · no IPv4 gateway · no IPv6 gateway · DHCPv4 on");
    expect(item("eth1").querySelector(".by")!.textContent).toBe("Set by: all machines, fragment base");
    expect(item("eth2").querySelector(".has")!.textContent).toBe("2001:db8::10/64 · no IPv4 gateway · IPv6 gateway 2001:db8::1 · DHCPv4 off");
    expect(item("eth2").querySelector(".by")).toBeNull();
  });

  test("a list that does not name the card is not said to set it", async () => {
    serve([card("eth0")], [line("", LINKS, { value: "- interface: eth9\n" })]);
    await mount();
    await show();
    expect(item("eth0").querySelector(".by")).toBeNull();
  });

  test("one that cannot be changed gives the server's reason under the text that sets it, with nothing to type", async () => {
    const why = "A fragment also sets up this card, which cannot be changed here yet. Change it in that fragment.";
    const secret = "Passwords and keys cannot be typed here yet.";
    serve([card("eth0", { unchangeable: why }), { name: "eth3", unchangeable: secret }], [line("LinkConfig/eth0", "/addresses")]);
    await mount();
    await show();
    expect(item("eth0").querySelector(".by")!.textContent).toBe("Set by: all machines, fragment base");
    expect(item("eth0").querySelector(".note")!.textContent).toBe(why);
    expect(button("Change", item("eth0"))).toBeUndefined();
    // Values that the server does not give are not drawn as none.
    expect(item("eth3").querySelector(".has")).toBeNull();
    expect(item("eth3").querySelector(".note")!.textContent).toBe(secret);
    expect(item("eth3").querySelector("button")).toBeNull();
  });

  test("one that cannot be changed shows every gateway given, and says no gateway or address is absent", async () => {
    const why = "This card has more than one gateway.";
    serve([card("eth0", { gateways: ["192.0.2.1", "192.0.2.254"], unchangeable: why }), card("eth1", { gateways: [], unchangeable: why }),
      card("eth2", { addresses: [], gateways: [], unchangeable: why })]);
    await mount();
    await show();
    expect(item("eth0").querySelector(".has")!.textContent).toBe("192.0.2.10/24 · IPv4 gateway 192.0.2.1, 192.0.2.254 · DHCPv4 off");
    expect(item("eth1").querySelector(".has")!.textContent).toBe("192.0.2.10/24 · DHCPv4 off");
    expect(item("eth2").querySelector(".has")!.textContent).toBe("DHCPv4 off");
  });

  test("one whose name cannot be shown is not changed here", async () => {
    serve([card("e".repeat(301))]);
    await mount();
    await show();
    expect(button("Change", item("(not shown)"))).toBeUndefined();
    expect(item("(not shown)").querySelector(".note")!.textContent).toBe("The name of this card cannot be shown here, so it cannot be changed here.");
  });

  test("one that takes no other address says so before anybody types, and again beside the addresses", async () => {
    const note = "This card cannot be given another address here: the fragment links gives its addresses. Change them in that fragment.";
    serve([card("eth0", { addressNote: note })]);
    await mount();
    await show();
    expect([...item("eth0").querySelectorAll(".note")].map((p) => p.textContent)).toEqual([note]);
    await change1("eth0");
    expect([...item("eth0").querySelectorAll(".note")].map((p) => p.textContent)).toEqual([note, note]);
    expect(addresses().disabled).toBe(false);
  });

  test("a person who may not type reads them", async () => {
    serve([card("eth0")]);
    await mount("machine=mch_2", ["viewer"]);
    await show();
    expect(item("eth0").querySelector("button")).toBeNull();
    expect(button("Add a card")).toBeUndefined();
  });
});

describe("the form of a card", () => {
  test("starts with what the card has and says what one press does", async () => {
    serve([card("eth0", { addresses: ["192.0.2.10/24", "2001:db8::10/64"], gateways: ["192.0.2.1", "2001:db8::1"] })]);
    await mount();
    await show();
    await change1("eth0");
    expect(values()).toEqual({ addresses: "192.0.2.10/24\n2001:db8::10/64", v4: "192.0.2.1", v6: "2001:db8::1", dhcp: false });
    expect(form().textContent).toContain("Sets eth0 of birch to what stands here. An address or gateway that you leave out is taken away. It waits; no machine gets it.");
    // Each DHCP choice has its round button before its word.
    expect([...form().querySelectorAll(".choice label")].map((l) => [l.firstChild!.nodeName, l.textContent!.trim()])).toEqual([["INPUT", "Off"], ["INPUT", "On"]]);
    expect(document.activeElement).toBe(addresses());
    expect(Number(addresses().rows)).toBe(4);
  });

  type Typed = { addresses?: string; v4?: string; v6?: string; dhcp?: "On" | "Off" };
  test.each<[string, object, Typed, object]>([
    ["a fixed address to DHCP", {}, { addresses: "", v4: "", dhcp: "On" }, { addresses: [], gateways: [], dhcp: true }],
    ["DHCP to a fixed address", { addresses: [], gateways: [], dhcp: true }, { addresses: "192.0.2.10/24", v4: "192.0.2.1", dhcp: "Off" },
      { addresses: ["192.0.2.10/24"], gateways: ["192.0.2.1"], dhcp: false }],
    ["a second address", {}, { addresses: "192.0.2.10/24\n\n 192.0.2.20/24 " }, { addresses: ["192.0.2.10/24", "192.0.2.20/24"], gateways: ["192.0.2.1"], dhcp: false }],
    ["an IPv6 gateway alone", {}, { addresses: "2001:db8::10/64", v4: " ", v6: "2001:db8::1" }, { addresses: ["2001:db8::10/64"], gateways: ["2001:db8::1"], dhcp: false }],
  ])("writes %s", async (_, has, typed, written) => {
    serve([card("eth0", has)]);
    await mount();
    await show();
    await change1("eth0");
    if (typed.addresses !== undefined) await type(addresses(), typed.addresses);
    if (typed.v4 !== undefined) await type(input("Gateway IPv4"), typed.v4);
    if (typed.v6 !== undefined) await type(input("Gateway IPv6"), typed.v6);
    if (typed.dhcp !== undefined) await press(dhcp(typed.dhcp) as unknown as HTMLButtonElement);
    served[LIST] = { items: [change("chg_new", written as Record<string, unknown>)] };
    answers = [made()];
    await submit();
    expect(sent).toEqual([{ method: "POST", path: LIST, body: { machine: "mch_2", act: "set", card: "eth0", ...written } }]);
    expect(section().querySelector("form")).toBeNull();
    expect(item("eth0").querySelector(".waiting")!.textContent).toContain("Waits: Set to");
    await until(() => document.activeElement === button("Change", item("eth0")), box);
  });

  test("moves a gateway to another card in two writes", async () => {
    serve([card("eth0"), card("eth1", { addresses: ["192.0.2.20/24"], gateways: [] })]);
    await mount();
    await show();
    await change1("eth0");
    await type(input("Gateway IPv4"), "");
    const left = change("chg_1", { addresses: ["192.0.2.10/24"] });
    served[LIST] = { items: [left] };
    answers = [made()];
    await submit();
    await change1("eth1");
    await type(input("Gateway IPv4"), "192.0.2.1");
    served[LIST] = { items: [left, change("chg_2", { card: "eth1", addresses: ["192.0.2.20/24"], gateways: ["192.0.2.1"], revision: 8 })] };
    await submit();
    expect(sent.map((s) => (s.body as { card: string; gateways: string[] }))).toMatchObject([{ card: "eth0", gateways: [] }, { card: "eth1", gateways: ["192.0.2.1"] }]);
    // Both waiting rows stand, the gateway under the card that it moved to.
    expect(item("eth0").querySelector(".waiting")!.textContent).not.toContain("192.0.2.1,");
    expect(item("eth0").querySelector(".waiting")!.textContent).toContain("Set to 192.0.2.10/24, DHCPv4 off");
    expect(item("eth1").querySelector(".waiting")!.textContent).toContain("192.0.2.1,");
  });

  test("starts from the change that waits, names its revision, and Undo takes it away", async () => {
    serve([card("eth0")], [], [change("chg_1", { revision: 9 })]);
    await mount();
    await show();
    expect(item("eth0").querySelector(".waiting")!.textContent).toContain("Waits: Set to 192.0.2.11/24, DHCPv4 off, by Anna Example");
    await change1("eth0");
    expect(values()).toEqual({ addresses: "192.0.2.11/24", v4: "", v6: "", dhcp: false });
    expect(form().textContent).toContain("It takes the place of the change that waits.");
    answers = [made()];
    await submit();
    expect(body()).toMatchObject({ card: "eth0", baseRevision: 9 });
    served[LIST] = { items: [] };
    answers = [new Response(null, { status: 204, headers: { "Bronzeward-Epoch": "e1" } })];
    await press(button("Undo", item("eth0")));
    expect(sent.at(-1)).toMatchObject({ method: "DELETE", path: `${LIST}/chg_1?baseRevision=9` });
    expect(item("eth0").querySelector(".waiting")).toBeNull();
    expect(section().textContent).toContain("Undone: Network card eth0, birch.");
  });

  test.each<[string, string, string, string]>([
    ["/addresses/1", "Gateway IPv4", "Addresses", "Line 3: This is the broadcast address of the network."],
    ["/gateways/0", "Gateway IPv6", "Gateway IPv6", "This is the broadcast address of the network."],
  ])("says a refusal of %s beside the field that holds it", async (path, _, beside, sentence) => {
    serve([card("eth0", { addresses: [], gateways: [] })]);
    await mount();
    await show();
    await change1("eth0");
    await type(addresses(), "192.0.2.10/24\n\n192.0.2.255/24");
    await type(input("Gateway IPv6"), "2001:db8::1");
    answers = [refusal("This is the broadcast address of the network.", { rule: "broadcast-address", path })];
    await submit();
    const field = beside === "Addresses" ? addresses().closest("label")! : input(beside).closest("label")!;
    expect(saidAt(field.parentElement!)).toEqual([sentence]);
    expect(addresses().value).toBe("192.0.2.10/24\n\n192.0.2.255/24");
  });

  test("says a refusal without a field under the buttons", async () => {
    serve([card("eth0")]);
    await mount();
    await show();
    await change1("eth0");
    answers = [refusal("This card is listed twice.", { rule: "not-built" })];
    await submit();
    expect(saidAt(form().parentElement!).join()).toContain("This card is listed twice.");
  });

  test.each<[string, () => void, string, object]>([
    ["another text gives it an address more", () => serve([card("eth0", { addresses: ["192.0.2.10/24", "192.0.2.20/24"] })]),
      "192.0.2.10/24, 192.0.2.20/24 · IPv4 gateway 192.0.2.1", { addresses: ["192.0.2.10/24", "192.0.2.20/24"], gateways: ["192.0.2.1"] }],
    ["a change of it now waits", () => serve([card("eth0")], [], [change("chg_1", { addresses: ["192.0.2.11/24"], gateways: [] })]),
      "Set to 192.0.2.11/24, DHCPv4 off", { addresses: ["192.0.2.11/24"], gateways: [], baseRevision: 7 }],
  ])("holds what it opened on when %s, and writes nothing until the person starts again", async (_, moves, has, written) => {
    serve([card("eth0")]);
    await mount();
    await show();
    await change1("eth0");
    await type(input("Gateway IPv6"), "2001:db8::1");
    moves();
    await newer();
    expect(values()).toEqual({ addresses: "192.0.2.10/24", v4: "192.0.2.1", v6: "2001:db8::1", dhcp: false });
    expect(saidAt(form())).toEqual([expect.stringContaining("This card has changed since you opened the form. It now has: ")]);
    expect(saidAt(form())[0]).toContain(has);
    answers = [made()];
    expect(button("Change", form()).disabled).toBe(true);
    await act(async () => void form().dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
    await settle();
    expect(sent).toEqual([]);
    await press(button("Start again from the new values", form()));
    expect(saidAt(form())).toEqual([]);
    expect(input("Gateway IPv6").value).toBe("");
    await submit();
    expect(body()).toMatchObject(written);
  });

  test("offers none where a waiting change's values are not shown, and says why", async () => {
    serve([card("eth0")], [], [change("chg_1", { addresses: undefined, gateways: undefined, dhcp: undefined })]);
    await mount();
    await show();
    expect(button("Change", item("eth0"))).toBeUndefined();
    expect(item("eth0").querySelector(".note")!.textContent).toBe("A change of this card waits whose values are not shown to you, so it cannot be changed here.");
  });

  test.each<[string, string, string]>([
    ["Gateway IPv4", "2001:db8::1", "Type an IPv4 gateway here. An IPv6 gateway goes under Gateway IPv6."],
    ["Gateway IPv6", "192.0.2.1", "Type an IPv6 gateway here. An IPv4 gateway goes under Gateway IPv4."],
  ])("refuses the other family under %s", async (field, typed, sentence) => {
    serve([card("eth0", { gateways: [] })]);
    await mount();
    await show();
    await change1("eth0");
    await type(input(field), typed);
    answers = [made()];
    await submit();
    expect(saidAt(input(field).closest("label")!.parentElement!)).toEqual([sentence]);
    expect(sent).toEqual([]);
  });

  test("reads the cards again after a write and after an Undo", async () => {
    serve([card("eth0")], [], [change("chg_1")]);
    await mount();
    await show();
    const reads = () => asked.filter((p) => p === CARDS).length;
    const before = reads();
    await change1("eth0");
    answers = [made()];
    await submit();
    expect(reads()).toBe(before + 1);
    served[LIST] = { items: [] };
    answers = [new Response(null, { status: 204, headers: { "Bronzeward-Epoch": "e1" } })];
    await press(button("Undo", item("eth0")));
    expect(reads()).toBe(before + 2);
  });

  test("says after a write that another change was first, and writes again only from its values", async () => {
    serve([card("eth0")]);
    await mount();
    await show();
    await change1("eth0");
    served[LIST] = { items: [change("chg_1")] };
    answers = [json(409, { type: "urn:bronzeward:problem:conflict", title: "conflict", status: 409, detail: "Another change waits.", rule: "stale-base", change: "chg_1", revision: 7 }, "application/problem+json"), made()];
    await submit();
    expect(saidAt(form().parentElement!)).toEqual([expect.stringContaining("Not changed. This card has changed since you opened the form.")]);
    await press(button("Start again from the new values", form()));
    expect(addresses().value).toBe("192.0.2.11/24");
    await submit();
    expect(body()).toMatchObject({ baseRevision: 7 });
  });

  const changedSince = (name: string, now: object | undefined) =>
    json(409, { type: "urn:bronzeward:problem:conflict", title: "conflict", status: 409, detail: "Changed since it was read.", rule: "stale-base", card: name, now }, "application/problem+json");
  const OPENED = { addresses: ["192.0.2.10/24"], gateways: ["192.0.2.1"], dhcp: false };

  test("says what it was opened on from revision 73, and no such thing under a change that waits", async () => {
    serve([card("eth0")]);
    await mount("machine=mch_2", ["author"], 73);
    await show();
    await change1("eth0");
    await type(addresses(), "192.0.2.11/24");
    answers = [made()];
    await submit();
    expect(body()).toEqual({ machine: "mch_2", act: "set", card: "eth0", addresses: ["192.0.2.11/24"], gateways: ["192.0.2.1"], dhcp: false, was: OPENED });
    served[LIST] = { items: [change("chg_1")] };
    await newer({ again: ++regained }, 73);
    await change1("eth0");
    await submit();
    expect(body()).not.toHaveProperty("was");
  });

  test("keeps the typed text where the server says the card has something else, and writes it on the next press", async () => {
    serve([card("eth0")]);
    await mount("machine=mch_2", ["author"], 73);
    await show();
    await change1("eth0");
    await type(input("Gateway IPv6"), "2001:db8::1");
    const now = { addresses: ["192.0.2.10/24", "192.0.2.20/24"], gateways: ["192.0.2.1"], dhcp: false };
    serve([card("eth0", now)]);
    answers = [changedSince("eth0", now), made()];
    await submit();
    expect(saidAt(form())).toEqual(["Not changed. eth0 has changed since you opened the form. It now has: 192.0.2.10/24, 192.0.2.20/24 · IPv4 gateway 192.0.2.1 · no IPv6 gateway · DHCPv4 off. Press Change again to write what stands here."]);
    expect(values()).toEqual({ addresses: "192.0.2.10/24", v4: "192.0.2.1", v6: "2001:db8::1", dhcp: false });
    expect(box.querySelector('[data-testid="change-answer"]')!.textContent).toBe("");
    await submit();
    expect(body()).toMatchObject({ addresses: ["192.0.2.10/24"], gateways: ["192.0.2.1", "2001:db8::1"], was: now });
    expect(section().querySelector("form")).toBeNull();
  });

  test("writes nothing over a change that somebody else made to wait since the refusal", async () => {
    serve([card("eth0")]);
    await mount("machine=mch_2", ["author"], 73);
    await show();
    await change1("eth0");
    serve([card("eth0")], [], [change("chg_1")]);
    answers = [changedSince("eth0", { ...OPENED, addresses: ["192.0.2.20/24"] })];
    await submit();
    expect(saidAt(form())).toEqual([expect.stringContaining("Not changed. This card has changed since you opened the form. It now has: ")]);
    expect(button("Change", form()).disabled).toBe(true);
    await forceSubmit();
    expect(sent).toHaveLength(1);
  });

  test("says on the second press that it saw the values that its sentence named, where the card reads as before again", async () => {
    serve([card("eth0")]);
    await mount("machine=mch_2", ["author"], 73);
    await show();
    await change1("eth0");
    const now = { ...OPENED, addresses: ["192.0.2.20/24"] };
    answers = [changedSince("eth0", now), made()];
    await submit();
    await submit();
    expect(body()).toMatchObject({ was: now });
  });

  test("adds a card that exists by now on the second press", async () => {
    serve([card("eth0")]);
    await mount("machine=mch_2", ["author"], 73);
    await show();
    await press(button("Add a card"));
    await type(input("Name"), "eth7");
    await type(addresses(), "192.0.2.30/24");
    const now = { addresses: ["192.0.2.40/24"], gateways: [], dhcp: false };
    serve([card("eth0"), card("eth7", now)]);
    answers = [changedSince("eth7", now), made()];
    await submit("Add");
    expect(saidAt(form())).toEqual([expect.stringContaining("eth7 has changed since you opened the form. It now has: 192.0.2.40/24")]);
    expect((sent[0]!.body as { was: object }).was).toEqual({ addresses: [], gateways: [], dhcp: false });
    await submit("Add");
    expect(body()).toMatchObject({ card: "eth7", addresses: ["192.0.2.30/24"], was: now });
  });

  test("adds nothing over a change that somebody else made to wait since the refusal", async () => {
    serve([card("eth0")]);
    await mount("machine=mch_2", ["author"], 73);
    await show();
    await press(button("Add a card"));
    await type(input("Name"), "eth7");
    await type(addresses(), "192.0.2.30/24");
    const now = { addresses: ["192.0.2.40/24"], gateways: [], dhcp: false };
    serve([card("eth0"), card("eth7", now)], [], [change("chg_1", { card: "eth7" })]);
    answers = [changedSince("eth7", now)];
    await submit("Add");
    await submit("Add");
    expect(sent).toHaveLength(1);
    expect(saidAt(form())).toContainEqual("This card is listed above. Change it there.");
  });

  test.each([false, true])("sends a corrected card again after the server refused a field of the second press; a change made to wait: %s", async (waiting) => {
    serve([card("eth0")]);
    await mount("machine=mch_2", ["author"], 73);
    await show();
    await press(button("Add a card"));
    await type(input("Name"), "eth7");
    await type(addresses(), "192.0.2.30/24");
    const now = { addresses: ["192.0.2.40/24"], gateways: [], dhcp: false };
    serve([card("eth0"), card("eth7", now)]);
    answers = [changedSince("eth7", now), refusal("This is the broadcast address of the network.", { rule: "broadcast-address", path: "/addresses/0" }), made()];
    await submit("Add");
    await submit("Add");
    if (waiting) {
      serve([card("eth0"), card("eth7", now)], [], [change("chg_1", { card: "eth7" })]);
      await newer({ again: ++regained }, 73);
    }
    await type(addresses(), "192.0.2.31/24");
    await submit("Add");
    if (waiting) {
      expect(sent).toHaveLength(2);
      expect(saidAt(form())).toContainEqual("This card is listed above. Change it there.");
    } else {
      expect(sent).toHaveLength(3);
      expect(body()).toMatchObject({ card: "eth7", addresses: ["192.0.2.31/24"], was: now });
      expect(section().querySelector("form")).toBeNull();
    }
  });

  test("says nothing of the refused card once another name is typed, and sends that name as a card that no text names", async () => {
    serve([card("eth0")]);
    await mount("machine=mch_2", ["author"], 73);
    await show();
    await press(button("Add a card"));
    await type(input("Name"), "eth7");
    await type(addresses(), "192.0.2.30/24");
    const now = { addresses: ["192.0.2.40/24"], gateways: [], dhcp: false };
    serve([card("eth0"), card("eth7", now)]);
    answers = [changedSince("eth7", now), made()];
    await submit("Add");
    await type(input("Name"), "eth9");
    expect(saidAt(form().parentElement!)).toEqual([]);
    await submit("Add");
    expect(body()).toMatchObject({ card: "eth9", was: { addresses: [], gateways: [], dhcp: false } });
  });

  test("says that the card changed where the refusal gives no values, and nothing of a change that waits", async () => {
    serve([card("eth0")]);
    await mount("machine=mch_2", ["author"], 73);
    await show();
    await change1("eth0");
    await type(input("Gateway IPv6"), "2001:db8::1");
    answers = [changedSince("eth0", undefined)];
    await submit();
    expect(saidAt(form().parentElement!)).toEqual(["Not changed. This card has changed since you opened the form. Read the page again."]);
    expect(values()).toMatchObject({ v6: "2001:db8::1" });
  });

  const gone = () => new Response(null, { status: 204, headers: { "Bronzeward-Epoch": "e1" } });
  const lost = (status: number) => () => ({ kind: "refused", status, problem: null });
  // A form on eth0 with typed text, and a change that waits at eth1, whose Undo makes the page read again.
  const openBesideAWaitingCard = async () => {
    serve([card("eth0"), card("eth1", { addresses: ["192.0.2.20/24"], gateways: [] })], [], [change("chg_1", { card: "eth1" })]);
    await mount();
    await show();
    await change1("eth0");
    await type(input("Gateway IPv6"), "2001:db8::1");
    answers = [gone()];
  };
  const undoBeside = async () => {
    served[LIST] = { items: [] };
    await press(button("Undo", item("eth1")));
  };
  const forceSubmit = async () => {
    await act(async () => void form().dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
    await settle();
  };
  const NOT_READ = "The network cards could not be read again. What stands here was read before.";

  test("keeps its text where the cards cannot be read again, says so, and writes nothing until they are", async () => {
    await openBesideAWaitingCard();
    const data = served[CARDS];
    served[CARDS] = lost(503);
    await undoBeside();
    expect(input("Gateway IPv6").value).toBe("2001:db8::1");
    expect(saidAt(section())).toContain(NOT_READ);
    expect(button("Change", form()).disabled).toBe(true);
    await forceSubmit();
    expect(sent.map((s) => s.method)).toEqual(["DELETE"]);
    served[CARDS] = data;
    await press(button("Read again"));
    expect(saidAt(section())).not.toContain(NOT_READ);
    expect(input("Gateway IPv6").value).toBe("2001:db8::1");
    expect(button("Change", form()).disabled).toBe(false);
  });

  test("writes nothing while the cards are still being read again", async () => {
    await openBesideAWaitingCard();
    served[CARDS] = () => new Promise(() => {});
    await undoBeside();
    expect(button("Change", form()).disabled).toBe(true);
    await forceSubmit();
    expect(sent.map((s) => s.method)).toEqual(["DELETE"]);
  });

  test.each<[string, () => Partial<Reads>]>([
    ["the page reads again, as after a reconnect", () => ({ again: ++regained })],
    ["the view changes", () => ({ view: "w" })],
  ])("writes nothing before the cards are read where %s", async (_, over) => {
    serve([card("eth0")]);
    await mount();
    await show();
    await change1("eth0");
    await type(input("Gateway IPv6"), "2001:db8::1");
    served[CARDS] = () => new Promise(() => {});
    answers = [made()];
    await newer(over());
    expect(button("Change", form()).disabled).toBe(true);
    await forceSubmit();
    expect(sent).toEqual([]);
  });

  test("shows none of what was read before where the server then refuses the cards", async () => {
    await openBesideAWaitingCard();
    served[CARDS] = lost(404);
    await undoBeside();
    expect(section().querySelector("form")).toBeNull();
    expect(section().querySelector("li.card")).toBeNull();
    expect(section().textContent).not.toContain("192.0.2.10");
    expect(section().textContent).toContain("FAILED 404");
  });

  test("stays as it is where the changes that wait cannot be read again", async () => {
    serve([card("eth0")], [], [change("chg_1", { card: "eth7" })]);
    await mount();
    await show();
    await change1("eth7");
    await type(input("Gateway IPv6"), "2001:db8::1");
    served[LIST] = lost(503);
    await newer();
    expect(input("Gateway IPv6").value).toBe("2001:db8::1");
    expect(saidAt(form())).toEqual([]);
    expect(button("Change", form()).disabled).toBe(true);
  });

  test("keeps the card that is being added where the changes that wait cannot be read again", async () => {
    serve([card("eth0")]);
    await mount();
    await show();
    await press(button("Add a card"));
    await type(input("Name"), "eth7");
    served[LIST] = lost(503);
    await newer();
    expect(input("Name").value).toBe("eth7");
    expect(button("Add", form()).disabled).toBe(true);
  });

  test("keeps its text where the change that it opened on is undone", async () => {
    serve([card("eth0")], [], [change("chg_1", { card: "eth7" })]);
    await mount();
    await show();
    await change1("eth7");
    await type(input("Gateway IPv6"), "2001:db8::1");
    served[LIST] = { items: [] };
    answers = [gone()];
    await press(button("Undo", item("eth7")));
    expect(input("Gateway IPv6").value).toBe("2001:db8::1");
    expect(saidAt(form())).toEqual([expect.stringContaining("This card has changed since you opened the form. It now has: no fixed address")]);
    expect(button("Change", form()).disabled).toBe(true);
  });

  test("says that the texts give something else now under a change that still waits", async () => {
    serve([card("eth0")], [], [change("chg_1")]);
    await mount();
    await show();
    await change1("eth0");
    serve([card("eth0", { addresses: ["192.0.2.10/24", "192.0.2.20/24"] })], [], [change("chg_1")]);
    await newer();
    expect(saidAt(form())[0]).toContain("Without the change that waits it has: 192.0.2.10/24, 192.0.2.20/24 ");
    expect(button("Change", form()).disabled).toBe(true);
    await press(button("Start again from the new values", form()));
    expect(addresses().value).toBe("192.0.2.11/24");
    expect(button("Change", form()).disabled).toBe(false);
  });

  test("closes once the values that it opened on are hidden", async () => {
    serve([card("eth0")]);
    await mount();
    await show();
    await change1("eth0");
    served[CARDS] = one([], { cards: [{ name: "eth0", unchangeable: "Passwords and keys cannot be typed here yet." }], otherCards: { dhcp: false } });
    await newer();
    expect(section().querySelector("form")).toBeNull();
    expect(box.innerHTML).not.toContain("192.0.2.10");
  });
});

describe("a card that no text names", () => {
  test("is added by its name, starting with what Talos does for it", async () => {
    serve([card("eth0")], [], [], { dhcp: true });
    await mount();
    await show();
    await press(button("Add a card"));
    expect(form().textContent).toContain("Talos runs DHCPv4 by itself on a card that no text names.");
    expect(dhcp("On").checked).toBe(true);
    expect(document.activeElement).toBe(input("Name"));
    await type(input("Name"), "eth7");
    await type(addresses(), "192.0.2.30/24");
    served[LIST] = { items: [change("chg_new", { card: "eth7" })] };
    answers = [made()];
    await submit("Add");
    expect(body()).toEqual({ machine: "mch_2", act: "set", card: "eth7", addresses: ["192.0.2.30/24"], gateways: [], dhcp: true });
    expect(item("eth7").querySelector(".waiting")).not.toBeNull();
  });

  test.each([["", "Type the card's name."], ["eth0", "This card is listed above. Change it there."]])("is not written under the name %j", async (name, sentence) => {
    serve([card("eth0")]);
    await mount();
    await show();
    await press(button("Add a card"));
    await type(input("Name"), name);
    await submit("Add");
    expect(saidAt(form())).toEqual([sentence]);
    expect(sent).toEqual([]);
  });

  test("is added again under its name after its Undo", async () => {
    serve([card("eth0")], [], [change("chg_1", { card: "eth7" })]);
    await mount();
    await show();
    served[LIST] = { items: [] };
    answers = [new Response(null, { status: 204, headers: { "Bronzeward-Epoch": "e1" } })];
    await press(button("Undo", item("eth7")));
    await press(button("Add a card"));
    await type(input("Name"), "eth7");
    answers = [made()];
    await submit("Add");
    expect(sent.at(-1)).toMatchObject({ method: "POST", body: { card: "eth7" } });
  });

  test("that only waits offers no Change where no such card can be changed", async () => {
    const why = "A fragment gives a card a second name, so no card can be changed here yet.";
    serve([], [], [change("chg_1", { card: "eth7" })], { dhcp: false, unchangeable: why });
    await mount();
    await show();
    expect(button("Change", item("eth7"))).toBeUndefined();
    expect(item("eth7").querySelector(".note")!.textContent).toBe(why);
  });

  test("cannot be added where the server says so, and no list is no card", async () => {
    serve(undefined, [], [], { dhcp: false, unchangeable: "A fragment gives a card a second name, so no card can be changed here yet." });
    await mount();
    await show();
    expect(section().textContent).toContain("No text names a card.");
    expect(section().textContent).toContain("A fragment gives a card a second name");
    expect(button("Add a card")).toBeUndefined();
  });
});

describe("a card elsewhere on the page", () => {
  test("waits under Waits here by its name, with one Undo, before the cards are opened", async () => {
    serve([card("eth0")], [], [change("chg_1")]);
    await mount();
    const waits = box.querySelector('section[aria-label="Waits here"]')!;
    expect(waits.textContent).toContain("Network card eth0: Set to 192.0.2.11/24, DHCPv4 off, by Anna Example");
    expect([...waits.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Undo"]);
  });

  test("an Undo under Waits here that did not take does not keep a change that somebody else removed", async () => {
    serve([card("eth0")], [], [change("chg_1")]);
    await mount();
    const waits = () => box.querySelector('section[aria-label="Waits here"]')!;
    answers = [refusal("The change cannot be undone now.", { rule: "not-built" })];
    await press(button("Undo", waits()));
    served[LIST] = { items: [] };
    await newer();
    expect(waits().textContent).not.toContain("Set to 192.0.2.11/24");
    expect(waits().textContent).toContain("The change cannot be undone now.");
  });

  test("Change at a card's setting waits for the changes that wait, then opens the form", async () => {
    serve([card("eth0")], [line("LinkConfig/eth0", "/addresses", { from: own("LinkConfig/eth0", "/addresses") })]);
    let answer!: () => void;
    served[LIST] = () => new Promise((r) => void (answer = () => r({ kind: "ok", data: { items: [] } })));
    await mount();
    await press(button("Change", box.querySelector("li.setting")!));
    expect(section().querySelector("form")).toBeNull();
    await act(async () => answer());
    await settle();
    expect(values().addresses).toBe("192.0.2.10/24");
    expect(document.activeElement).toBe(addresses());
  });

  test("Change at a card's setting opens the card's form", async () => {
    serve([card("eth0")], [line("LinkConfig/eth0", "/addresses", { from: own("LinkConfig/eth0", "/addresses") })]);
    await mount();
    const row = box.querySelector("li.setting")!;
    expect([...row.querySelectorAll("button")].map((b) => b.textContent)).toEqual(["Change"]);
    await press(row.querySelector("button")!);
    expect(values().addresses).toBe("192.0.2.10/24");
    expect(document.activeElement).toBe(addresses());
  });

  test("the old list of cards leads to the cards", async () => {
    serve([card("eth0")], [line("", LINKS, { value: "- interface: eth0\n", from: own("", LINKS) })]);
    await mount();
    const row = box.querySelector("li.setting")!;
    await press(button("Change a network card", row));
    expect(item("eth0")).toBeDefined();
  });
});
