// The page Changes of a cluster (ginsys/bronzeward#1731): the changes that wait, by place, and Undo with each answer the server
// gives it.

// @vitest-environment happy-dom
import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { type Change, changesId, changesPath } from "./changes.ts";
import { WritesProvider } from "./forms.tsx";
import { ReadsProvider, type Reads } from "./list.tsx";
import { Client } from "./request.ts";
import { view } from "./resources.tsx";
import { type Role, ShellContext } from "./shell.tsx";
import { when } from "./states.tsx";
import { until } from "./test-until.ts";
import { Writes } from "./write.ts";

const CL = "cl_aaaa";
const LIST = `/clusters/${CL}/changes`;
const MACHINES = `/machines?cluster=${CL}`;
const AT = "2026-12-20T09:12:00Z";
const SYNTHETIC = "SYNTH-VALUE-41c9";
const ANNA = `idn_${"a".repeat(26)}`;

// A member given as undefined is one the server leaves out.
const change = (id: string, over: Record<string, unknown> = {}): Change => ({
  id, place: "all", act: "set", document: "", pointer: "/machine/sysctls/a", value: "110", author: ANNA, at: AT, revision: 7, ...over,
}) as Change;

let served: Record<string, unknown>;
let asked: string[];
let sent: { method: string; path: string }[];
let answers: (Response | Error)[];
let writes: Writes;
let box: HTMLElement;
let root: Root;

const read = async (path: string) => {
  asked.push(path);
  if (path.startsWith("/principals?")) {
    const want = new URL(path, "http://x").searchParams.getAll("id");
    return { kind: "ok", data: { items: want.map((id) => ({ id, kind: "human", display: "Anna Example", subject: "s", issuer: "https://idp.example.test", service: null })) } };
  }
  const answer = served[path];
  if (typeof answer === "function") return (answer as () => unknown)();
  return path in served ? { kind: "ok", data: answer } : { kind: "refused", status: 404, problem: null };
};
const reads: Reads = {
  client: { read } as unknown as Reads["client"],
  settle: (res, set) => (set(res as never), false),
  undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: (res) => `FAILED ${"status" in res ? res.status : res.kind}`,
};

const json = (status: number, body: unknown, type = "application/json") => new Response(JSON.stringify(body), { status, headers: { "Content-Type": type, "Bronzeward-Epoch": "e1" } });
const refusal = (status: number, code: string, extra: Record<string, unknown> = {}) => json(status, { type: `urn:bronzeward:problem:${code}`, title: code, status, ...extra }, "application/problem+json");
const undone = () => new Response(null, { status: 204, headers: { "Bronzeward-Epoch": "e1" } });

const settle = async () => {
  for (let i = 0; i < 4; i++) await act(async () => void (await new Promise((r) => setTimeout(r, 10))));
};
const mount = async (roles: Role[] = ["viewer", "author"], revision = 58) => {
  await act(async () => void root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles, offline: false, revision } as never }, h(ReadsProvider, { value: reads }, view(LIST, "", () => {}))))));
  await settle();
};
const serve = (items: Change[], machines: object[] = []) => {
  served = {
    [`/clusters/${CL}`]: { id: CL, name: "orchard", endpoint: "https://192.0.2.10:6443", contract: "v1.14", talosClusterId: "tcid" },
    [LIST]: { items },
    [MACHINES]: { items: machines },
  };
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
    sent.push({ method: init?.method ?? "GET", path });
    const a = answers.length > 1 ? answers.shift()! : answers[0]!;
    if (a instanceof Error) throw a;
    return a.clone();
  });
  writes = new Writes(() => "p", async () => {});
  writes.client = new Client({ token: () => "SYNTH-token", fetch: fetchMock as unknown as typeof fetch });
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

const text = () => box.textContent ?? "";
const groups = () => [...box.querySelectorAll('th[scope="rowgroup"]')].map((c) => c.textContent);
// The rows of changes, without the row that heads each place.
const rows = () => [...box.querySelectorAll("tbody tr")].filter((tr) => tr.querySelector("td") !== null);
const cells = () => rows().map((tr) => [...tr.children].slice(0, 2).map((c) => c.textContent));
const undo = (i: number) => rows()[i]!.querySelector("button")!;
const note = () => box.querySelector('[data-testid="undo-answer"]')!.textContent;
const press = async (i: number) => {
  await act(async () => {
    undo(i).focus();
    undo(i).click();
  });
  await settle();
};

describe("the route", () => {
  test("a cluster's changes have their own path, beside the page Drafts and releases at /changes", () => {
    expect(changesPath(CL)).toBe(LIST);
    expect(changesId(LIST)).toBe(CL);
    for (const p of ["/changes", `${LIST}/x`, `/clusters/${CL}`]) expect(changesId(p), p).toBeUndefined();
    expect(view(LIST, "", () => {})).toBeDefined();
  });
});

describe("the list", () => {
  test("a card's row names the card and says what it sets, or that it is not shown", async () => {
    const card = (id: string, name: string, over: Record<string, unknown>) =>
      change(id, { place: "machine", machine: "mch_one", document: undefined, pointer: undefined, value: undefined, card: name, ...over });
    serve([
      card("chg_1", "eth0", { addresses: ["192.0.2.10/24", "2001:db8::10/64"], gateways: ["192.0.2.1"], dhcp: false }),
      card("chg_2", "eth1", { addresses: [], gateways: [], dhcp: true }),
      card("chg_3", "eth2", {}),
    ]);
    await mount();
    expect(cells()).toEqual([
      ["Network card eth0", "Set to 192.0.2.10/24, 2001:db8::10/64, gateway 192.0.2.1, DHCPv4 off"],
      ["Network card eth1", "Set to no fixed address, DHCPv4 on"],
      ["Network card eth2", "Set to a value not shown to you"],
    ]);
    expect(undo(0).getAttribute("aria-label")).toMatch(/^Undo Network card eth0, /);
  });

  test("a card's long list of addresses is shown, each by itself", async () => {
    const addresses = Array.from({ length: 20 }, (_, i) => `2001:db8::${i + 1}/64`);
    serve([change("chg_1", { place: "machine", machine: "mch_one", document: undefined, pointer: undefined, value: undefined, card: "eth0", addresses, gateways: [], dhcp: false })]);
    await mount();
    expect(cells().map((c) => c[1])).toEqual([`Set to ${addresses.join(", ")}, DHCPv4 off`]);
  });

  test("a row of each act says the setting by the Configuration page's words and what happens to it", async () => {
    serve([
      change("chg_1", { pointer: "/machine/kubelet/extraArgs/max-pods" }),
      change("chg_2", { act: "unset", value: undefined, document: "KubeNodeConfig", pointer: "/labels/tier" }),
      change("chg_3", { act: "leave-out", value: undefined, pointer: "/machine/sysctls/b" }),
      change("chg_4", { act: "attach", value: undefined, document: undefined, pointer: undefined, fragment: "frg_one" }),
      change("chg_5", { act: "detach", value: undefined, document: undefined, pointer: undefined, profile: "prf_one" }),
      change("chg_6", { act: "rename" as never, value: undefined, pointer: "/machine/sysctls/c" }),
    ]);
    await mount();
    expect(new Set(cells().map(([setting, what]) => `${setting} | ${what}`))).toEqual(new Set([
      "machine.kubelet extraArgs.max-pods | Set to 110",
      "KubeNodeConfig labels.tier | Removes this place's own setting",
      "machine.sysctls b | Left out here",
      "Fragment | Attaches it",
      "Profile | Detaches it",
      "machine.sysctls c | A change this page cannot describe",
    ]));
    expect(box.innerHTML).not.toMatch(/frg_one|prf_one|chg_/);
    expect(rows()[0]!.textContent).toContain("Anna Example");
    expect(rows()[0]!.textContent).toContain(when(AT));
  });

  test("a row of an attach or a detach names the fragment, its version and whose it is", async () => {
    const item = { value: undefined, document: undefined, pointer: undefined };
    serve([
      change("chg_1", { ...item, act: "attach", fragment: "frg_one", itemName: "time", itemRevision: "frv_t4", itemRevisionNumber: 4 }),
      change("chg_2", { ...item, place: "worker", act: "detach", fragment: "frg_two", itemName: "disks" }),
    ]);
    served["/fragments"] = { items: [{ id: "frg_one", name: "time", cluster: null }, { id: "frg_two", name: "disks", cluster: CL }] };
    await mount();
    expect(cells()).toEqual([["Fragment time", "Attaches version 4 (library)"], ["Fragment disks", "Detaches it (this cluster's)"]]);
    expect(undo(0).getAttribute("aria-label")).toBe('Undo the change "Attaches fragment time version 4 (library)", All machines');
  });

  test("a set without a value says it is not shown to you, and a value reaches no address and no storage", async () => {
    serve([change("chg_1", { value: undefined }), change("chg_2", { pointer: "/machine/sysctls/b", value: SYNTHETIC })]);
    await mount();
    expect(cells().map((c) => c[1])).toEqual(["Set to a value not shown to you", `Set to ${SYNTHETIC}`]);
    answers = [undone()];
    served[LIST] = { items: [] };
    await press(1);
    expect([...asked, ...sent.map((s) => s.path), location.href].join(" ")).not.toContain(SYNTHETIC);
    expect(JSON.stringify([localStorage, sessionStorage])).not.toContain(SYNTHETIC);
  });

  test("rows stand by place, wider first, then each machine by its name or address, and by setting within a place", async () => {
    serve([
      change("chg_1", { place: "machine", machine: "mch_2" }),
      change("chg_2", { place: "worker", pointer: "/machine/sysctls/b" }),
      change("chg_3", { place: "worker" }),
      change("chg_4"),
      change("chg_5", { place: "machine", machine: "mch_1" }),
      change("chg_6", { place: "controlplane" }),
    ], [{ id: "mch_1", name: "alder" }, { id: "mch_2", name: null, talosEndpoint: "192.0.2.12:50000" }]);
    await mount();
    expect(groups()).toEqual(["All machines", "Control planes", "Workers", "192.0.2.12", "alder"]);
    expect([...box.querySelectorAll('th[scope="rowgroup"] a')].map((a) => a.getAttribute("href"))).toEqual(["/machines/mch_2", "/machines/mch_1"]);
    expect(cells().map((c) => c[0])).toEqual(["machine.sysctls a", "machine.sysctls a", "machine.sysctls a", "machine.sysctls b", "machine.sysctls a", "machine.sysctls a"]);
    // The first part of a setting's name, the sheet's, stands apart from the second.
    expect(rows()[0]!.querySelector("th .muted")!.textContent).toBe("machine.sysctls");
  });

  test("numbers in names are ordered as numbers, for machines and for settings", async () => {
    serve([
      change("chg_1", { place: "machine", machine: "mch_10" }),
      change("chg_2", { place: "machine", machine: "mch_2", pointer: "/machine/sysctls/n10" }),
      change("chg_3", { place: "machine", machine: "mch_2", pointer: "/machine/sysctls/n2" }),
    ], [{ id: "mch_10", name: "w-10" }, { id: "mch_2", name: "w-2" }]);
    await mount();
    expect(groups()).toEqual(["w-2", "w-10"]);
    expect(cells().map((c) => c[0])).toEqual(["machine.sysctls n2", "machine.sysctls n10", "machine.sysctls a"]);
  });

  test("the page says what is not listed, that nothing is sent and that saving comes later", async () => {
    serve([change("chg_1")]);
    await mount();
    expect(box.querySelector("h2")!.textContent).toBe("Changes");
    expect(text()).toContain("Nothing is sent to a machine. Saving comes later.");
    expect(text()).toContain("What you change in a draft is not listed here.");
    expect([...box.querySelectorAll("a")].find((a) => a.textContent === "Open drafts of this cluster")!.getAttribute("href")).toBe(`/clusters/${CL}`);
  });

  test("an empty list says so and promises no button", async () => {
    serve([]);
    await mount();
    expect(text()).toContain("No change waits in this cluster.");
    expect(text()).not.toContain("comes later. See");
    expect(box.querySelector("tbody")).toBeNull();
    expect(box.querySelector("button")).toBeNull();
    expect(text()).toContain("See what each machine gets today: Configuration");
    expect([...box.querySelectorAll("a")].find((a) => a.textContent === "Configuration")!.getAttribute("href")).toBe(`/clusters/${CL}/configuration?place=all`);
  });

  test("every page of the list is read", async () => {
    serve([]);
    served[LIST] = { items: [change("chg_1")], next: "c1" };
    served[`${LIST}?cursor=c1`] = { items: [change("chg_2", { pointer: "/machine/sysctls/b" })] };
    await mount();
    expect(rows()).toHaveLength(2);
  });

  test("a change written again between two pages stands once, with what it says now", async () => {
    serve([]);
    served[LIST] = { items: [change("chg_1", { value: "1" })], next: "c1" };
    served[`${LIST}?cursor=c1`] = { items: [change("chg_1", { value: "2", revision: 8 })] };
    await mount();
    expect(cells().map((c) => c[1])).toEqual(["Set to 2"]);
  });

  test("a list read again from its start says so, also where nothing is left", async () => {
    serve([]);
    served[LIST] = { items: [change("chg_1")], next: "c1" };
    served[`${LIST}?cursor=c1`] = () => {
      served[LIST] = { items: [] };
      return { kind: "restart" };
    };
    await mount();
    expect(text()).toContain("it was read again from its start.");
    expect(text()).toContain("No change waits in this cluster.");
  });

  test("an empty list points to Configuration only on a server that has it", async () => {
    serve([]);
    await mount(["viewer"], 55);
    expect(text()).toContain("No change waits in this cluster.");
    expect([...box.querySelectorAll("a")].some((a) => a.textContent === "Configuration")).toBe(false);
  });

  test("a server below the revision of the list is named, and nothing is read", async () => {
    serve([]);
    await mount(["viewer"], 54);
    expect(text()).toContain("This server serves API revision 54; the list of changes needs revision 55 or later.");
    expect(asked.filter((p) => p.startsWith(LIST))).toEqual([]);
  });

  test("without the author role every Undo is off and the page says why once", async () => {
    serve([change("chg_1"), change("chg_2", { pointer: "/machine/sysctls/b" })]);
    await mount(["viewer"]);
    expect(rows().map((_, i) => undo(i).disabled)).toEqual([true, true]);
    expect(text().split("Needs author").length).toBe(2);
    expect(document.getElementById(undo(0).getAttribute("aria-describedby")!)!.textContent).toContain("Needs author");
  });
});

describe("Undo", () => {
  const two = [change("chg_1"), change("chg_2", { pointer: "/machine/sysctls/b", revision: 9 })];

  test("one press deletes the change seen, reads the list again, says so and moves to the next Undo", async () => {
    serve(two);
    await mount();
    expect(undo(0).getAttribute("aria-label")).toBe("Undo machine.sysctls a, All machines");
    answers = [undone()];
    served[LIST] = { items: [two[1]] };
    await press(0);
    expect(sent).toEqual([{ method: "DELETE", path: `${LIST}/chg_1?baseRevision=7` }]);
    expect(rows()).toHaveLength(1);
    expect(note()).toBe("Undone: machine.sysctls a, All machines.");
    await until(() => document.activeElement === undo(0), box);
  });

  test("the last change undone leaves the empty list, with the focus on the answer", async () => {
    serve([two[0]!]);
    await mount();
    answers = [undone()];
    served[LIST] = { items: [] };
    await press(0);
    expect(text()).toContain("No change waits in this cluster.");
    await until(() => document.activeElement === box.querySelector('[data-testid="undo-answer"]'), box);
  });

  test("a change that is gone is said to be gone", async () => {
    serve(two);
    await mount();
    answers = [refusal(404, "not-found", { detail: "no such change" })];
    served[LIST] = { items: [two[1]] };
    await press(0);
    expect(note()).toBe("Nothing was undone. This was gone already: machine.sysctls a, All machines.");
    expect(rows()).toHaveLength(1);
  });

  test("a change somebody changed is said to be changed where the list cannot be read again", async () => {
    serve(two);
    await mount();
    answers = [refusal(409, "conflict", { rule: "stale-base", change: "chg_1", revision: 12 })];
    delete served[LIST];
    await press(0);
    expect(note()).toBe("Nothing was undone: somebody changed machine.sysctls a, All machines.");
  });

  test("a change somebody changed names them and the time, from the list as read again", async () => {
    serve(two);
    await mount();
    answers = [refusal(409, "conflict", { rule: "stale-base", change: "chg_1", revision: 12 })];
    served[LIST] = { items: [change("chg_1", { revision: 12, at: "2026-12-21T10:00:00Z" }), two[1]] };
    await press(0);
    expect(note()).toBe(`Nothing was undone: Anna Example changed machine.sysctls a, All machines at ${when("2026-12-21T10:00:00Z")}.`);
    await until(() => document.activeElement === undo(0), box);
    answers = [undone()];
    await press(0);
    expect(sent.at(-1)!.path).toBe(`${LIST}/chg_1?baseRevision=12`);
  });

  test("a change that is gone in the read after that refusal is said to be gone", async () => {
    serve(two);
    await mount();
    answers = [refusal(409, "conflict", { rule: "stale-base", change: "chg_1", revision: 12 })];
    served[LIST] = { items: [two[1]] };
    await press(0);
    expect(note()).toBe("Nothing was undone. This was gone already: machine.sysctls a, All machines.");
  });

  test.each([
    ["undone", undone(), "Undone: machine.sysctls a, All machines."],
    ["gone", refusal(404, "not-found"), "Nothing was undone. This was gone already: machine.sysctls a, All machines."],
  ])("a change that is %s leaves the table although the list read again still holds it", async (_, answer, said) => {
    serve(two);
    await mount();
    answers = [answer];
    await press(0);
    expect(note()).toBe(said);
    expect(cells().map((c) => c[0])).toEqual(["machine.sysctls b"]);
    await until(() => document.activeElement === undo(0), box);
  });

  test("the focus stays on the page when the read after an Undo takes the focused row away too", async () => {
    serve(two);
    await mount();
    let answer!: (r: unknown) => void;
    served[LIST] = () => new Promise((r) => void (answer = r));
    answers = [undone()];
    await press(0);
    expect(document.activeElement).toBe(undo(0));
    await act(async () => answer({ kind: "ok", data: { items: [] } }));
    await settle();
    await until(() => document.activeElement === box.querySelector('[data-testid="undo-answer"]'), box);
  });

  test("an empty table is not said to be an empty list before the list is read again", async () => {
    serve([two[0]!]);
    await mount();
    answers = [undone()];
    await press(0);
    expect(text()).not.toContain("No change waits");
    expect(text()).toContain("The list has not been read again yet.");
  });

  test("an epoch that moved on is said as nothing undone, not as unknown", async () => {
    serve(two);
    await mount();
    answers = [refusal(412, "epoch-mismatch")];
    await press(0);
    expect(note()).toMatch(/^Not undone: /);
  });

  test("an unknown outcome stops pointing to its notice once the notice is dismissed", async () => {
    serve(two);
    await mount();
    answers = [new Error("cut")];
    await press(0);
    await act(async () => writes.dismiss(writes.notices[0]!));
    await settle();
    expect(note()).toBe("It is not known whether this was undone.");
  });

  test("another refusal is shown as every refusal is", async () => {
    serve(two);
    await mount();
    answers = [refusal(403, "forbidden", { detail: "the role is gone" })];
    await press(0);
    expect(note()).toContain("Not undone.");
  });

  test("an answer that did not arrive is not called undone, and the list is read again", async () => {
    serve(two);
    await mount();
    answers = [new Error("cut")];
    const before = asked.filter((p) => p === LIST).length;
    await press(0);
    expect(note()).toBe("It is not known whether this was undone. See the notice at the top of the page.");
    expect(undo(0).disabled).toBe(true);
    expect(asked.filter((p) => p === LIST).length).toBeGreaterThan(before);
  });
});
