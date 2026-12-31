// Adding a setting on the page Configuration (ginsys/bronzeward#1731): finding it by part of its name, the write, what waits
// without a line of its own, and that a typed value or name reaches nothing but the write.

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
import { until } from "./test-until.ts";
import { Writes } from "./write.ts";

const CL = "cl_aaaa";
const AT = `/clusters/${CL}/configuration`;
const LIST = `/clusters/${CL}/changes`;
const TYPED = "SYNTH-TYPED-41c9";
const NAMED = "synth.name_41c9";
const ANNA = `idn_${"a".repeat(26)}`;
const machines = [
  { id: "mch_1", name: "alder", role: "controlplane" },
  { id: "mch_2", name: "birch", role: "worker" },
];

const side = (pointer: string, over: object = {}) => ({ place: "all", own: false, fragment: "base", revision: "frv_base", document: "", pointer, ...over });
const line = (pointer: string, over: Record<string, unknown> = {}) => {
  const said = { document: "", pointer, value: "standard", decidedBy: "place", machines: ["mch_1", "mch_2"], overriddenBy: [], ...over } as Record<string, unknown>;
  return { from: side(pointer, { document: said["document"], value: said["value"] }), ...said };
};
const answer = (place: string, settings: object[]) => ({
  place, machines: place === "all" ? machines : machines.filter((m) => m.role === place), withoutRole: [], ownTextNotRead: true,
  readable: true, reason: null, notRead: [], compared: false, settings, refused: [],
});
const change = (id: string, over: Record<string, unknown> = {}): Change => ({
  id, place: "all", act: "set", document: "", pointer: "/machine/certSANs", value: "- a.example\n", author: ANNA, at: "2026-12-20T09:12:00Z", revision: 7, ...over,
}) as Change;

let served: Record<string, unknown>;
let sent: { method: string; path: string; body: unknown }[];
let asked: string[];
let answers: (Response | (() => Response))[];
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
  return path in served ? { kind: "ok", data: served[path] } : { kind: "refused", status: 404, problem: null };
};
const reads: Reads = {
  client: { read } as unknown as Reads["client"],
  settle: (res, set) => (set(res as never), false),
  undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: (res) => `FAILED ${"status" in res ? res.status : res.kind}`,
};

const json = (status: number, body: unknown, type = "application/json") => new Response(JSON.stringify(body), { status, headers: { "Content-Type": type, "Bronzeward-Epoch": "e1" } });
const refusal = (status: number, code: string, extra: Record<string, unknown> = {}) => json(status, { type: `urn:bronzeward:problem:${code}`, title: code, status, ...extra }, "application/problem+json");
const made = (over: Record<string, unknown>) => () => {
  served[LIST] = { items: [change("chg_new", over)] };
  return json(201, change("chg_new", over));
};

const settle = async () => {
  for (let i = 0; i < 4; i++) await act(async () => void (await new Promise((r) => setTimeout(r, 10))));
};
const serve = (settings: object[] = [], waiting: Change[] = [], contract = "v1.14") => {
  served = { [`/clusters/${CL}`]: { id: CL, name: "orchard", endpoint: "https://192.0.2.10:6443", contract, talosClusterId: "tcid" }, [`${AT}?place=all`]: answer("all", settings), [LIST]: { items: waiting } };
};
const mount = async (query = "place=all", roles: Role[] = ["viewer", "author"], by: Reads = reads) => {
  await act(async () => void root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles, offline: false, revision: 58 } as never }, h(ReadsProvider, { value: by }, view(AT, query, () => {}))))));
  await until(() => box.querySelector(".configuration") !== null, box);
  await settle();
};

beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  [sent, asked, answers, logged] = [[], [], [], []];
  for (const m of ["log", "info", "warn", "error", "debug"] as const) vi.spyOn(console, m).mockImplementation((...a) => void logged.push(a.join(" ")));
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  const fetchMock = vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
    const path = String(url).replace("/api/v1", "");
    if (path === "/identity") return json(200, { mode: "normal" });
    sent.push({ method: init?.method ?? "GET", path, body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined });
    const a = answers.length > 1 ? answers.shift()! : answers[0]!;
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
const button = (label: string, under: Element = box) => [...under.querySelectorAll("button")].find((b) => b.textContent === label);
const press = async (b: HTMLButtonElement) => {
  await act(async () => {
    b.focus();
    b.click();
  });
  await settle();
};
const labelled = (words: string) => [...box.querySelectorAll("label")].find((l) => l.textContent!.startsWith(words))!.querySelector<HTMLInputElement>("input, textarea, select")!;
const put = async (f: Element, value: string) => act(async () => {
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(f), "value")!.set!.call(f, value);
  f.dispatchEvent(new Event(f instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }));
});
const adding = () => box.querySelector<HTMLElement>("section.adding")!;
const hits = () => [...box.querySelectorAll("button.hit")];
const hit = (name: string) => hits().find((b) => b.querySelector(".hit-name")!.textContent === name) as HTMLButtonElement;
const find = async (typed: string) => {
  // The button stands only once the list of secret fields has loaded, which takes longer on a busy host.
  await until(() => button("Add a setting") !== undefined, box);
  await press(button("Add a setting")!);
  await until(() => box.querySelector("section.adding") !== null, box);
  await put(labelled("Find a setting"), typed);
};
const pick = async (typed: string, name: string) => {
  await find(typed);
  await press(hit(name));
};
const add = () => press(adding().querySelector<HTMLButtonElement>('button[type="submit"]')!);
const body = () => sent.at(-1)!.body;
const waitsHere = () => box.querySelector<HTMLElement>("section.waits-here");

describe("finding and adding a setting", () => {
  test("the button stands above the settings, so a long page needs no scrolling to find it", async () => {
    serve();
    await mount();
    await until(() => button("Add a setting") !== undefined, box);
    expect(button("Add a setting")!.compareDocumentPosition(box.querySelector("section.near")!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  test("the button stands above the changes that wait here too", async () => {
    serve([], [change("chg_1")]);
    await mount();
    await until(() => waitsHere() !== null && button("Add a setting") !== undefined, box);
    expect(button("Add a setting")!.compareDocumentPosition(waitsHere()!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  test("part of a name finds it, one press writes it, and it stands on the page with Undo", async () => {
    serve();
    await mount();
    await pick("certsan", "v1alpha1 · machine.certSANs");
    await until(() => document.activeElement === labelled("New value"), box);
    expect(button("Leave it out here", adding())).toBeUndefined();
    await put(labelled("New value"), "a.example");
    answers = [made({})];
    await add();
    expect(body()).toEqual({ place: "all", act: "set", pointer: "/machine/certSANs", value: expect.stringContaining("a.example") });
    expect(box.querySelector("section.adding")).toBeNull();
    const added = waitsHere()!.querySelector<HTMLElement>("li.setting")!;
    expect(added.textContent).toContain("certSANs");
    expect(added.querySelector(".waiting")!.textContent).toContain("Set to");
    expect(document.activeElement).toBe(added);
    expect(button("Undo", added)).toBeDefined();
    expect(button("Leave it out here", added)).toBeUndefined();
  });

  test("a setting under a name that the person types is found by no name of its own, and the name is escaped", async () => {
    serve();
    await mount();
    await pick("vm.max_map_count", "SysctlConfig · params");
    await put(labelled("Name"), "vm.max_map_count");
    await put(labelled("New value"), "262144");
    answers = [made({ document: "SysctlConfig", pointer: "/params/vm.max_map_count" })];
    await add();
    expect(body()).toMatchObject({ document: "SysctlConfig", pointer: "/params/vm.max_map_count" });
  });

  test("a name with / and ~ is escaped in the pointer", async () => {
    serve();
    await mount();
    await pick("labels", "KubeNodeConfig · labels");
    await put(labelled("Name"), "a/b~c");
    await put(labelled("New value"), "x");
    answers = [made({ document: "KubeNodeConfig", pointer: "/labels/a~1b~0c" })];
    await add();
    expect(body()).toMatchObject({ pointer: "/labels/a~1b~0c" });
  });

  test("a document that takes a name needs it, and says which settings its kind also needs", async () => {
    serve();
    await mount();
    await pick("httpprobe timeout", "HTTPProbeConfig · timeout");
    expect(adding().textContent).toContain("This kind of document also needs: url.");
    await put(labelled("New value"), "5s");
    answers = [made({ document: "HTTPProbeConfig/web", pointer: "/timeout" })];
    await add();
    expect(sent).toEqual([]);
    expect(adding().textContent).toContain("Type a document name.");
    await put(labelled("Document name"), "web");
    await add();
    expect(body()).toMatchObject({ document: "HTTPProbeConfig/web", pointer: "/timeout" });
  });

  test("a refusal stands at the field and the typed text stays", async () => {
    serve();
    await mount();
    await pick("certsan", "v1alpha1 · machine.certSANs");
    await put(labelled("New value"), TYPED);
    answers = [refusal(422, "validation-failed", { rule: "not-decodable", detail: "Talos does not take this." })];
    await add();
    expect(adding().textContent).toContain("Talos does not take this.");
    expect(labelled("New value").value).toBe(TYPED);
  });

  test.each<[string, string, string]>([
    ["machine token", "v1alpha1 · machine.token", "A password or key cannot be typed here yet."],
    ["volumeconfig encryption.keys", "VolumeConfig · encryption.keys", "This list holds a password or key, so it cannot be typed here yet."],
    ["linkconfig mtu", "LinkConfig · mtu", "A network card is changed on a machine's page, under Network cards."],
    ["machine.type", "v1alpha1 · machine.type", "A machine's role is not changed here."],
    ["kubeletconfig config", "KubeletConfig · config", "A block of settings cannot be typed here."],
    ["kubespanendpoints", "KubeSpanEndpoints · extraAnnouncedEndpoints", "A setting of this kind of document cannot be added here."],
  ])("searching %s, the setting says why it is not added", async (typed, name, why) => {
    serve();
    await mount();
    await pick(typed, name);
    expect(adding().textContent).toContain(why);
    expect(adding().querySelector("form")).toBeNull();
  });
});

describe("a setting that the page shows already", () => {
  test("Go to it opens its line", async () => {
    serve([line("/machine/certSANs", { value: "- a.example\n" })]);
    await mount();
    await pick("certsan", "v1alpha1 · machine.certSANs");
    expect(adding().textContent).toContain("It stands on this page.");
    expect(adding().querySelector("form")).toBeNull();
    await press(button("Go to it", adding())!);
    const li = box.querySelector("section.near li.setting")!;
    expect(li.querySelector("form")).not.toBeNull();
    await until(() => li.contains(document.activeElement), box);
  });

  test("a typed name that has a line is said before the press, and nothing is written", async () => {
    serve([line("/params/vm.a", { document: "SysctlConfig" })]);
    await mount();
    await pick("sysctl", "SysctlConfig · params");
    await put(labelled("Name"), "vm.a");
    expect(adding().textContent).toContain("It stands on this page.");
    await put(labelled("New value"), "1");
    answers = [made({})];
    await add();
    expect(sent).toEqual([]);
  });
});

describe("what waits without a line of its own", () => {
  test("somebody else's waiting setting stands above the settings with Undo, and can be changed where it waits", async () => {
    serve([], [change("chg_1")]);
    await mount();
    const li = waitsHere()!.querySelector("li.setting")!;
    expect(li.textContent).toContain("certSANs");
    expect(li.textContent).toContain("Anna Example");
    expect(button("Undo", li)).toBeDefined();
    // Change stands only once the list of secret fields has loaded.
    await until(() => button("Change", li) !== undefined, box);
    await press(button("Change", li)!);
    expect(li.querySelector("textarea")!.value).toBe("a.example");
    expect(button("Leave it out here", li)).toBeUndefined();
  });

  test("a role's page shows what waits at all machines, with Undo and no Change", async () => {
    serve([], [change("chg_1")]);
    served[`${AT}?place=worker`] = answer("worker", []);
    await mount("place=worker");
    const li = waitsHere()!.querySelector("li.setting")!;
    expect(li.textContent).toContain("Waits at All machines:");
    expect(button("Undo", li)).toBeDefined();
    expect(button("Change", li)).toBeUndefined();
  });

  test("Undo leaves the line with what was undone", async () => {
    serve([], [change("chg_1")]);
    await mount();
    answers = [() => {
      served[LIST] = { items: [] };
      return new Response(null, { status: 204, headers: { "Bronzeward-Epoch": "e1" } });
    }];
    await press(button("Undo")!);
    expect(waitsHere()!.querySelector('[data-testid="change-answer"]')!.textContent).not.toBe("");
  });
});

describe("a waiting change of a setting that cannot be typed here", () => {
  test.each<[string, Partial<Change>]>([
    ["a password or key", { document: "KubeNodeConfig", pointer: "/annotations/team", value: "a\n" }],
    ["a network card", { document: "LinkConfig/eth0", pointer: "/mtu", value: "1500\n" }],
  ])("%s has Undo and no Change", async (_, over) => {
    serve([], [change("chg_1", over)]);
    await mount();
    await until(() => button("Add a setting") !== undefined, box);
    const li = waitsHere()!.querySelector("li.setting")!;
    expect(button("Undo", li)).toBeDefined();
    expect(button("Change", li)).toBeUndefined();
  });
});

describe("where the cursor is after an Add that answers late", () => {
  const other = () => change("chg_1", { document: "SysctlConfig", pointer: "/params/vm.z", value: "1\n" });
  const sendOne = async () => {
    let answerNow!: () => void;
    serve([], [other()]);
    await mount();
    await until(() => button("Change", waitsHere() ?? box) !== undefined, box);
    await press(button("Change", waitsHere()!)!);
    await pick("certsan", "v1alpha1 · machine.certSANs");
    await put(adding().querySelector("textarea")!, "a.example");
    answers = [(() => new Promise<Response>((r) => (answerNow = () => {
      served[LIST] = { items: [other(), change("chg_new")] };
      r(json(201, change("chg_new")));
    }))) as unknown as () => Response];
    await add();
    return async () => {
      await act(async () => answerNow());
      await settle();
    };
  };
  const addedLine = () => [...waitsHere()!.querySelectorAll<HTMLElement>("li.setting")].find((l) => l.textContent!.includes("certSANs"))!;

  test("a person who types in another field stays in it", async () => {
    const answer = await sendOne();
    const field = waitsHere()!.querySelector<HTMLElement>("input, textarea")!;
    field.focus();
    await answer();
    expect(box.querySelector("section.adding")).toBeNull();
    expect(document.activeElement).toBe(field);
  });

  test("a person who has not moved goes to the line that was added", async () => {
    const answer = await sendOne();
    await answer();
    await until(() => document.activeElement === addedLine(), box);
  });
});

describe("Go to it where a wider place waits for the setting too", () => {
  const all = change("chg_1");
  const atWorkers = change("chg_2", { place: "worker" });
  const workers = async (waiting: Change[]) => {
    serve([], waiting);
    served[`${AT}?place=worker`] = answer("worker", []);
    await mount("place=worker");
    await pick("certsan", "v1alpha1 · machine.certSANs");
  };

  test("this place's own line is the one it opens", async () => {
    await workers([all, atWorkers]);
    await press(button("Go to it", adding())!);
    await until(() => waitsHere()!.querySelector("form") !== null, box);
    const li = waitsHere()!.querySelector("form")!.closest("li")!;
    expect(li.textContent).not.toContain("Waits at All machines:");
    expect(li.contains(document.activeElement)).toBe(true);
  });

  test("with a line of All machines only, the setting is offered for this place", async () => {
    await workers([all]);
    expect(button("Go to it", adding())).toBeUndefined();
    expect(adding().querySelector("form")).not.toBeNull();
  });
});

describe("the panel that wrote, and the name it wrote", () => {
  test("a late answer to an earlier panel leaves the one picked since", async () => {
    let answerNow!: (r: Response) => void;
    const waiting = change("chg_1", { document: "SysctlConfig", pointer: "/params/vm.z", value: "1\n" });
    serve([], [waiting]);
    await mount();
    await until(() => button("Change", waitsHere() ?? box) !== undefined, box);
    await press(button("Change", waitsHere()!)!);
    await put(waitsHere()!.querySelector("input, textarea")!, "2");
    await pick("certsan", "v1alpha1 · machine.certSANs");
    await put(adding().querySelector("textarea")!, "a.example");
    answers = [(() => new Promise<Response>((r) => (answerNow = r))) as unknown as () => Response];
    await add();
    // The page reads again, and Read again on the other panel closes every field, the one that is writing too.
    serve([line("/machine/sysctls/b")], [waiting]);
    await mount("place=all", ["viewer", "author"], { ...reads, again: 200 });
    await press(button("Read again", waitsHere()!)!);
    await put(labelled("Find a setting"), "sysctl");
    await press(hit("SysctlConfig · params"));
    await put(labelled("New value"), TYPED);
    await act(async () => answerNow(made({})()));
    await settle();
    expect(labelled("New value").value).toBe(TYPED);
  });

  test("a refusal of one name goes when another name is typed, and the value stays", async () => {
    serve();
    await mount();
    await pick("sysctl", "SysctlConfig · params");
    await put(labelled("Name"), "vm.a");
    await put(labelled("New value"), TYPED);
    answers = [refusal(422, "validation-failed", { rule: "not-decodable", detail: "Talos does not take this." })];
    await add();
    expect(adding().textContent).toContain("Talos does not take this.");
    await put(labelled("Name"), "vm.b");
    expect(adding().textContent).not.toContain("Talos does not take this.");
    expect(labelled("New value").value).toBe(TYPED);
  });

  test("the waiting change that a refusal named is no base of a write under another name", async () => {
    const other = { document: "SysctlConfig", pointer: "/params/vm.a", value: "1\n" };
    serve();
    await mount();
    await pick("sysctl", "SysctlConfig · params");
    await put(labelled("Name"), "vm.a");
    await put(labelled("New value"), "2");
    answers = [() => {
      served[LIST] = { items: [change("chg_1", other)] };
      return refusal(409, "conflict", { rule: "stale-base", change: "chg_1", revision: 7 });
    }];
    await add();
    await put(labelled("Name"), "vm.b");
    answers = [made({ document: "SysctlConfig", pointer: "/params/vm.b" })];
    await add();
    expect(body()).toMatchObject({ pointer: "/params/vm.b" });
    expect(body()).not.toHaveProperty("baseRevision");
  });

  test("Cancel forgets the words that were typed to find", async () => {
    serve();
    await mount();
    await find("vm.max_map_count");
    await press(button("Cancel", adding())!);
    await press(button("Add a setting")!);
    expect(labelled("Find a setting").value).toBe("");
  });

  test("Go to it for a line that went since the pick goes back to the list", async () => {
    let times = 100;
    serve([line("/machine/certSANs", { value: "- a.example\n" })]);
    await mount();
    await pick("certsan", "v1alpha1 · machine.certSANs");
    serve();
    await mount("place=all", ["viewer", "author"], { ...reads, again: ++times });
    await press(button("Go to it", adding())!);
    expect(box.querySelector("section.adding input[type=search]")).not.toBeNull();
  });
});

describe("what is typed to find, and what is typed under it", () => {
  test("words that find a setting under a typed name are not said to find nothing", async () => {
    serve();
    await mount();
    await find("sysctl");
    expect(text()).toContain("Part of its name, for example certSAN or sysctl.");
    expect(text()).not.toContain("Nothing is found by these words.");
    await put(labelled("Find a setting"), "vm.max_map_count");
    expect(text()).toContain("Nothing is found by these words.");
  });

  test("words that are no name of the picked setting stand in its name field, and leaving asks", async () => {
    serve();
    await mount();
    await pick(" vm.max_map_count ", "SysctlConfig · params");
    expect(labelled("Name").value).toBe("vm.max_map_count");
    expect(unsaved.size).toBe(1);
  });

  test("the cursor goes to the value once, and a later drawing does not pull it there", async () => {
    serve();
    await mount();
    await pick("certSANs", "v1alpha1 · machine.certSANs");
    const field = adding().querySelector<HTMLElement>("form input, form textarea")!;
    expect(document.activeElement).toBe(field);
    await act(async () => field.blur());
    await mount();
    expect(document.activeElement).toBe(document.body);
  });

  test("words that are its name do not", async () => {
    serve();
    await mount();
    await pick("sysctl", "SysctlConfig · params");
    expect(labelled("Name").value).toBe("");
    expect(unsaved.size).toBe(0);
  });
});

describe("a newer answer while something is typed", () => {
  const HELD = "The page read a newer answer and holds it back while you type. Read again shows it now: the open fields close, and what you typed in them is gone.";
  let times = 0;
  const reread = () => mount("place=all", ["viewer", "author"], { ...reads, again: ++times });

  test.each<[string, string]>([["Name", "vm.a"], ["New value", TYPED]])("with a typed %s under Add a setting it is held, and Read again closes the fields", async (label, value) => {
    serve();
    await mount();
    await pick("sysctl", "SysctlConfig · params");
    await put(labelled(label), value);
    serve([line("/machine/sysctls/b")]);
    await reread();
    expect(adding().textContent).toContain(HELD);
    expect(labelled(label).value).toBe(value);
    expect(box.querySelector("section.near li.setting")).toBeNull();
    await press(button("Read again", adding())!);
    expect(adding().querySelector("form")).toBeNull();
    expect(box.querySelector("section.near li.setting")).not.toBeNull();
    expect(unsaved.size).toBe(0);
  });

  test("a publication that names a setting with an open panel under Waits here leaves the panel and its text", async () => {
    serve([], [change("chg_1")]);
    await mount();
    await press(button("Change", waitsHere()!)!);
    await put(labelled("New value"), TYPED);
    serve([line("/machine/certSANs", { value: "- a.example\n" })], [change("chg_1")]);
    await reread();
    expect(waitsHere()!.querySelector("textarea")!.value).toBe(TYPED);
    expect(waitsHere()!.textContent).toContain(HELD);
  });

  test("an undone line still offers Change when the page is drawn again", async () => {
    serve([], [change("chg_1")]);
    await mount();
    answers = [() => {
      served[LIST] = { items: [] };
      return new Response(null, { status: 204, headers: { "Bronzeward-Epoch": "e1" } });
    }];
    await press(button("Undo")!);
    await reread();
    expect(button("Change", waitsHere()!)).toBeDefined();
  });
});

describe("who and where", () => {
  test("without the role author there is no button", async () => {
    serve();
    await mount("place=all", ["viewer"]);
    expect(button("Add a setting")).toBeUndefined();
  });

  test("a machine whose own settings the person may not read has no button", async () => {
    serve();
    served[`${AT}?machine=mch_2`] = {
      machine: machines[1], ownText: "keys", ownTextNotRead: false, readable: true, reason: null, at: [], compared: true, settings: [],
      twoForms: [], refused: [], release: null, hostname: null,
    };
    await mount("machine=mch_2");
    expect(button("Add a setting")).toBeUndefined();
  });

  test("a version without a list says so and draws no button", async () => {
    serve([], [], "v1.11");
    await mount();
    expect(text()).toContain("This page has no list of settings for Talos v1.11, so none can be added here.");
    expect(button("Add a setting")).toBeUndefined();
  });
});

test("a typed name and value are in no address, title, id, log or storage, and leaving asks first", async () => {
  serve();
  await mount();
  await pick("sysctl", "SysctlConfig · params");
  expect(unsaved.size).toBe(0);
  await put(labelled("Name"), NAMED);
  await put(labelled("New value"), TYPED);
  const asks = vi.fn((_: string) => false);
  vi.stubGlobal("confirm", asks);
  expect(leaving(writes, "/clusters")).toBe(false);
  vi.unstubAllGlobals();
  const elsewhere = () => [
    ...asked, ...logged, asks.mock.calls[0]![0], location.href, document.title,
    JSON.stringify(localStorage), JSON.stringify(sessionStorage),
    ...[...box.querySelectorAll("*")].flatMap((e) => [...e.attributes].filter((a) => a.name !== "value").map((a) => a.value)),
  ].join("\n");
  expect(elsewhere()).not.toContain(TYPED);
  expect(elsewhere()).not.toContain(NAMED);
});
