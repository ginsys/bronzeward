// Attach and detach of a fragment on the page Configuration (ginsys/bronzeward#1731, persistence-api.md §3.7): what
// stands, what each press says before it writes, what waits, and each refusal.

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
const ANNA = `idn_${"a".repeat(26)}`;
const ALDER = { id: "mch_1", name: "alder", role: "controlplane" };
const BIRCH = { id: "mch_2", name: "birch", role: "worker" };
const CEDAR = { id: "mch_3", name: "cedar", role: "worker" };
const machines = [ALDER, BIRCH, CEDAR];

// time: the library's, version 4 is the newest. disks: the cluster's own, version 1.
const head = (id: string, name: string, cluster: string | null, revision: string | null, revisionNumber: number | null) => ({ id, name, cluster, layer: "cluster", revision, revisionNumber });
const rev = (id: string, name: string, cluster: string | null, number: number) => ({ id, name, cluster, number, layer: "cluster" });
const TIME = head("frg_time", "time", null, "frv_t4", 4);
const DISKS = head("frg_disks", "disks", CL, "frv_d1", 1);
const HEADS = [TIME, DISKS, head("frg_other", "timeless", "cl_other", "frv_x", 1), head("frg_gone", "timeout", null, null, null)];

const side = (fragment: string, revision: string, place: string, over: object = {}) => ({ place, own: false, fragment, revision, layer: "cluster", document: "", pointer: `/machine/${fragment}`, ...over });
const line = (from: ReturnType<typeof side>, on: typeof machines) => ({
  document: "", pointer: from.pointer, value: "x", decidedBy: "place", from, machines: on.map((m) => m.id), overriddenBy: [],
});
const answer = (place: string, settings: object[], over: object = {}) => ({
  place, machines: place === "all" ? machines : machines.filter((m) => m.role === place), withoutRole: [], ownTextNotRead: true,
  readable: true, reason: null, notRead: [], compared: false, settings, refused: [], ...over,
});
const change = (id: string, over: Record<string, unknown> = {}): Change => ({
  id, place: "worker", act: "attach", fragment: "frg_time", itemName: "time", itemRevision: "frv_t4", itemRevisionNumber: 4, author: ANNA, at: "2026-12-20T09:12:00Z", revision: 7, ...over,
}) as Change;

let served: Record<string, unknown>;
let sent: { method: string; path: string; body: unknown }[];
let answers: (Response | (() => Response | Promise<Response>))[];
let writes: Writes;
let box: HTMLElement;
let root: Root;

let asked: string[];
const read = async (path: string) => {
  asked.push(path);
  if(path.startsWith("/principals?")) {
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
const refusal = (code: string, extra: Record<string, unknown> = {}) => json(409, { type: `urn:bronzeward:problem:${code}`, title: code, status: 409, ...extra }, "application/problem+json");
const made = (over: Record<string, unknown>) => () => {
  served[LIST] = { items: [change("chg_new", over)] };
  return json(201, change("chg_new", over));
};

const settle = async () => {
  for (let i = 0; i < 4; i++) await act(async () => void (await new Promise((r) => setTimeout(r, 10))));
};
// time version 3 stands at all machines, disks at the workers; `waiting` are the changes that wait.
const serve = (waiting: Change[] = [], over: Partial<Record<"all" | "controlplane" | "worker", object>> = {}) => {
  const time = line(side("time", "frv_t3", "all"), machines);
  const disks = line(side("disks", "frv_d1", "role"), [BIRCH, CEDAR]);
  served = {
    [`/clusters/${CL}`]: { id: CL, name: "orchard", endpoint: "https://192.0.2.10:6443", contract: "v1.14", talosClusterId: "tcid" },
    [`${AT}?place=all`]: over.all ?? answer("all", [time]),
    [`${AT}?place=controlplane`]: over.controlplane ?? answer("controlplane", []),
    [`${AT}?place=worker`]: over.worker ?? answer("worker", [disks]),
    [`${AT}?machine=mch_2`]: {
      machine: BIRCH, release: null, readable: true, reason: null, ownText: "read", ownTextNotRead: false, refused: [], hostname: null,
      settings: [{ document: "", pointer: "/machine/time", value: "x", decidedBy: "place", from: side("time", "frv_t3", "all") }],
    },
    "/fragments": { items: HEADS },
    "/fragment-revisions/frv_t3": rev("frv_t3", "time", null, 3),
    "/fragment-revisions/frv_d1": rev("frv_d1", "disks", CL, 1),
    [LIST]: { items: waiting },
  };
};
const mount = async (query = "place=worker", roles: Role[] = ["viewer", "author"], revision = 65, from: Reads = reads) => {
  await act(async () => void root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles, offline: false, revision } as never }, h(ReadsProvider, { value: from }, view(AT, query, () => {}))))));
  await until(() => box.querySelector(".configuration") !== null, box);
  await settle();
  if (revision >= 65) await until(() => box.querySelector("section.fragments li") !== null || box.querySelector("section.fragments .none") !== null, box);
};

beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  [sent, answers, asked] = [[], [], []];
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
});

const text = () => box.textContent ?? "";
const section = () => box.querySelector<HTMLElement>("section.fragments")!;
const lines = () => [...section().querySelectorAll("li.fragment")].map((li) => li.querySelector(".what")!.textContent);
const lineOf = (name: string) => [...section().querySelectorAll<HTMLElement>("li.fragment")].find((li) => li.querySelector("b")!.textContent === name)!;
const button = (label: string, under: Element = box) => [...under.querySelectorAll("button")].find((b) => b.textContent === label);
const buttons = (under: Element) => [...under.querySelectorAll("button")].map((b) => b.textContent);
const said = () => section().querySelector(".press")!.textContent;
const press = async (b: HTMLButtonElement | undefined) => {
  expect(b, text()).toBeDefined();
  await act(async () => {
    b!.focus();
    b!.click();
  });
  await settle();
};
const type = async (value: string) => {
  const f = section().querySelector<HTMLInputElement>("input")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(Object.getPrototypeOf(f), "value")!.set!.call(f, value);
    f.dispatchEvent(new Event("input", { bubbles: true }));
  });
};

describe("what stands", () => {
  test("the page's own place first, then From other places, each with its version, whose it is and where", async () => {
    serve();
    await mount();
    expect(lines()).toEqual(["disks · version 1 · this cluster's", "time · version 3 · library · stands at All machines"]);
    expect([...section().querySelectorAll("h4")].map((h4) => h4.textContent)).toEqual(["From other places"]);
    expect(lineOf("time").textContent).toContain("Newer: version 4");
    expect(buttons(lineOf("time"))).toEqual(["Attach", "Detach"]);
    expect(buttons(lineOf("disks"))).toEqual(["Detach"]);
  });

  test("a fragment that some machines of the place have says on how many, with both presses", async () => {
    serve([], { worker: answer("worker", [line(side("disks", "frv_d1", "role"), [CEDAR])]) });
    await mount();
    expect(lineOf("disks").querySelector(".what")!.textContent).toBe("disks · version 1 · this cluster's · on 1 of 2 machines");
    expect(buttons(lineOf("disks"))).toEqual(["Attach", "Detach"]);
  });

  test("a profile's copy names the profile and has no press", async () => {
    serve([], { worker: answer("worker", [line(side("disks", "frv_d1", "role", { profile: "worker-os" }), [BIRCH, CEDAR])]) });
    await mount();
    expect(lineOf("disks").textContent).toContain("Profile worker-os brings it");
    expect(buttons(lineOf("disks"))).toEqual([]);
  });

  test("none says so, and still offers a new one", async () => {
    serve([], { all: answer("all", []), worker: answer("worker", []) });
    await mount();
    expect(section().querySelector(".none")!.textContent).toBe("No fragment gives a setting here.");
    expect(button("Attach a fragment", section())).toBeDefined();
  });

  test("a place that cannot be read lists what the server names, with Detach", async () => {
    const bad = { readable: false, reason: "not-settings", notRead: [{ fragments: [{ fragment: "disks", layer: "role", revision: "frv_d1" }], machines: ["mch_2", "mch_3"] }] };
    serve([], { all: answer("all", []), worker: answer("worker", [], bad) });
    await mount();
    expect(section().textContent).toContain("Other fragments cannot be listed now.");
    expect(buttons(lineOf("disks"))).toEqual(["Detach"]);
    expect(lineOf("disks").textContent).toContain("Whether a profile brings it cannot be read. Detach takes away only a copy attached by itself.");
  });

  test("an unreadable text of one machine names that machine and offers Detach alone", async () => {
    const bad = { readable: false, reason: "not-settings", notRead: [{ fragments: [{ fragment: "disks", layer: "override", revision: "frv_d1" }], machines: ["mch_3"] }] };
    serve([], { all: answer("all", []), worker: answer("worker", [], bad) });
    await mount();
    expect(lineOf("disks").textContent).toContain("on 1 of 2 machines · stands at cedar");
    expect(buttons(lineOf("disks"))).toEqual(["Detach"]);
  });

  test("a fragment's presses stand on its own line", async () => {
    serve();
    await mount();
    expect(buttons(lineOf("time").querySelector(".row")!)).toEqual(["Attach", "Detach"]);
  });

  test("a place's page says where the fragments of one machine are listed, a machine's page does not", async () => {
    const said = "A fragment that stands at one machine only is listed on that machine's page.";
    serve();
    await mount("place=worker");
    expect(section().textContent).toContain(said);
    await act(async () => root.unmount());
    root = createRoot(box);
    await mount("machine=mch_2");
    expect(section().textContent).not.toContain(said);
  });

  test("a person who may not write sees the list and no press", async () => {
    serve();
    await mount("place=worker", ["viewer"]);
    expect(lines()).toHaveLength(2);
    expect(buttons(section())).toEqual([]);
  });

  // A configuration answer is heavy on a large cluster: the section takes the page's own.
  test.each([
    ["place=all", ["place=all", "place=controlplane", "place=worker"]],
    ["place=worker", ["place=all", "place=controlplane", "place=worker"]],
    ["machine=mch_2", ["machine=mch_2", "place=all", "place=controlplane", "place=worker"]],
  ])("on %s no configuration answer is read twice", async (query, once) => {
    serve();
    await mount(query);
    expect(asked.filter((p) => p.startsWith(`${AT}?`)).sort()).toEqual(once.map((q) => `${AT}?${q}`));
  });

  test("an older server has no section", async () => {
    serve();
    await mount("place=worker", ["viewer", "author"], 64);
    expect(box.querySelector("section.fragments")).toBeNull();
  });
});

// time version 3 from the profile worker-os on `brought`, and by itself on the other machines.
const fromProfile = (brought: typeof machines, direct: typeof machines) => ({
  all: answer("all", [line(side("time", "frv_t3", "all", { profile: "worker-os" }), brought), line(side("time", "frv_t3", "all"), direct)]),
  worker: answer("worker", []),
});

describe("what a profile brings", () => {
  test("is said only of the page's own machines", async () => {
    serve([], fromProfile([ALDER], [BIRCH, CEDAR]));
    await mount();
    expect(lineOf("time").textContent).not.toContain("Profile");
    expect(buttons(lineOf("time"))).toEqual(["Attach", "Detach"]);
  });

  test("leaves the offer of another version to the server, whose refusal names it", async () => {
    serve([], fromProfile([CEDAR], [ALDER, BIRCH]));
    await mount();
    expect(lineOf("time").textContent).toContain("Profile worker-os brings it to some of them.");
    expect(buttons(lineOf("time"))).toEqual(["Attach", "Detach"]);
    await press(button("Attach a fragment", section()));
    expect([...section().querySelectorAll("button.hit")].map((b) => b.textContent)).toContain("time · library · version 4");
    await press(button("Attach", lineOf("time")));
    answers = [refusal("conflict", { rule: "comes-with-profile", profile: { id: "prf_1", name: "worker-os" } })];
    await press(button("Attach", section().querySelector(".press")!));
    expect(said()).toContain("Not changed: worker-os brings it.");
  });
});

describe("a newer version beside a waiting attach", () => {
  test("is offered on the line and in the search, and takes the waiting row's place", async () => {
    serve([change("chg_1", { itemRevision: "frv_t3", itemRevisionNumber: 3 })]);
    await mount();
    expect(lineOf("time").textContent).toContain("Newer: version 4");
    expect(buttons(lineOf("time"))).toEqual(["Attach", "Detach"]);
    await press(button("Attach a fragment", section()));
    expect([...section().querySelectorAll("button.hit")].map((b) => b.textContent)).toContain("time · library · version 4");
    await press(button("Attach", lineOf("time")));
    expect(said()).toContain("time version 4 (library) comes to every worker.");
    expect(said()).toContain("It takes the place of the change that waits.");
  });
});

describe("what stays elsewhere", () => {
  test("an attach counts the other owner's fragment of the name too, a detach does not", async () => {
    serve([], { controlplane: answer("controlplane", [line(side("time", "frv_c1", "role"), [ALDER])]), all: answer("all", [line(side("time", "frv_t3", "all"), [BIRCH, CEDAR])]) });
    served["/fragment-revisions/frv_c1"] = rev("frv_c1", "time", CL, 1);
    await mount();
    const library = [...section().querySelectorAll<HTMLElement>("li.fragment")].find((li) => li.querySelector(".what")!.textContent!.includes("library"))!;
    await press(button("Attach", library));
    expect(said()).toContain("This cluster's version 1 stays on 1 control plane.");
    await press(button("Cancel", section()));
    await press(button("Detach", [...section().querySelectorAll<HTMLElement>("li.fragment")].find((li) => li.querySelector(".what")!.textContent!.includes("library"))!));
    expect(said()).not.toContain("1 control plane");
  });

  test("says nothing of a version that could not be read", async () => {
    serve([], { controlplane: answer("controlplane", [line(side("time", "frv_unread", "role"), [ALDER])]), all: answer("all", [line(side("time", "frv_t3", "all"), [BIRCH, CEDAR])]) });
    served["/fragment-revisions/frv_unread"] = undefined;
    delete served["/fragment-revisions/frv_unread"];
    await mount();
    await press(button("Attach", lineOf("time")));
    expect(said()).toContain("comes to every worker.");
    expect(said()).not.toMatch(/stays? on/);
  });
});

describe("a page that holds a newer answer back", () => {
  test("offers no press in the section until it is read again", async () => {
    serve();
    await mount("place=all");
    await press(button("Change", box.querySelector("section.near")!));
    const field = box.querySelector<HTMLInputElement | HTMLTextAreaElement>("section.near form input, section.near form textarea")!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(Object.getPrototypeOf(field), "value")!.set!.call(field, "typed");
      field.dispatchEvent(new Event("input", { bubbles: true }));
    });
    serve([], { all: answer("all", [line(side("time", "frv_t3", "all"), machines), line(side("more", "frv_d1", "all", { value: "x" }), machines)]) });
    await mount("place=all", ["viewer", "author"], 65, { ...reads, again: 1 });
    expect(text()).toContain("holds it back");
    const presses = () => [...section().querySelectorAll("button")];
    expect(presses().length).toBeGreaterThan(1);
    expect(presses().map((b) => b.disabled)).toEqual(presses().map(() => true));
    await press(button("Read again"));
    expect(presses().map((b) => b.disabled)).toEqual(presses().map(() => false));
  });
});

describe("a press that stands open while a newer answer comes", () => {
  test("stays open when the write of another line succeeds", async () => {
    serve();
    await mount();
    await press(button("Detach", lineOf("time")));
    let answer = () => {};
    answers = [() => new Promise<Response>((done) => (answer = () => done(made({ act: "detach" })())))];
    await press(button("Detach", section().querySelector(".press")!));
    await press(button("Detach", lineOf("disks")));
    expect(said()).toContain("disks (this cluster's) goes from every worker");
    await act(async () => answer());
    await settle();
    expect(sent).toHaveLength(1);
    expect(section().querySelector(".press")?.textContent).toContain("disks (this cluster's) goes from every worker");
  });

  test("holds its Undo off while the page holds the answer back", async () => {
    serve();
    await mount("place=all");
    await press(button("Attach", lineOf("time")));
    answers = [() => {
      served[LIST] = { items: [change("chg_9", { place: "all", itemRevisionNumber: 3 })] };
      return refusal("conflict", { rule: "overlaps", change: "chg_9" });
    }];
    await press(button("Attach", section().querySelector(".press")!));
    await press(button("Change", box.querySelector("section.near")!));
    const field = box.querySelector<HTMLInputElement | HTMLTextAreaElement>("section.near form input, section.near form textarea")!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(Object.getPrototypeOf(field), "value")!.set!.call(field, "typed");
      field.dispatchEvent(new Event("input", { bubbles: true }));
    });
    serve([change("chg_9", { place: "all", itemRevisionNumber: 3 })], { all: answer("all", [line(side("time", "frv_t3", "all"), machines), line(side("more", "frv_d1", "all", { value: "x" }), machines)]) });
    await mount("place=all", ["viewer", "author"], 65, { ...reads, again: 1 });
    expect(text()).toContain("holds it back");
    const inPress = (label: string) => button(label, section().querySelector(".press")!)!;
    expect(inPress("Undo that change").disabled).toBe(true);
    await press(button("Read again"));
    expect(inPress("Undo that change").disabled).toBe(false);
  });
});

describe("the presses", () => {
  test("Detach on Workers of an all-machines fragment says what stays, writes only on the second press", async () => {
    serve();
    await mount();
    await press(button("Detach", lineOf("time")));
    expect(said()).toContain("time (library) goes from every worker, wherever it stands now. It stays on 1 control plane. A version that a profile brings stays. It waits; no machine gets it yet.");
    expect(sent).toEqual([]);
    answers = [made({ act: "detach", itemRevision: undefined, itemRevisionNumber: undefined })];
    await press(button("Detach", section().querySelector(".press")!));
    expect(sent).toEqual([{ method: "POST", path: LIST, body: { place: "worker", act: "detach", fragment: "frg_time" } }]);
    expect(section().querySelector(".press")).toBeNull();
  });

  test("Attach of the newer version on Workers says that the control planes stay", async () => {
    serve();
    await mount();
    await press(button("Attach", lineOf("time")));
    expect(said()).toContain("time version 4 (library) comes to every worker. Every other version of time goes from these machines, wherever it stands now. Version 3 stays on 1 control plane. It waits; no machine gets it yet.");
    answers = [made({})];
    await press(button("Attach", section().querySelector(".press")!));
    expect(sent).toEqual([{ method: "POST", path: LIST, body: { place: "worker", act: "attach", fragment: "frg_time", revision: "frv_t4" } }]);
  });

  test("on All machines Detach also names a machine's own", async () => {
    serve();
    await mount("place=all");
    await press(button("Detach", lineOf("time")));
    expect(said()).toContain("time (library) goes from every machine, wherever it stands now, also from a machine that has it for itself.");
  });

  test("on one machine only that machine changes", async () => {
    serve();
    await mount("machine=mch_2");
    await press(button("Detach", lineOf("time")));
    expect(said()).toContain("time (library) goes from birch, wherever it stands now. Only birch changes.");
    await press(button("Cancel", section()));
    await press(button("Attach", lineOf("time")));
    expect(said()).toContain("time version 4 (library) comes to birch. Every other version of time goes from it, wherever it stands now. Only birch changes.");
    answers = [made({ place: "machine", machine: "mch_2" })];
    await press(button("Attach", section().querySelector(".press")!));
    expect(sent[0]!.body).toEqual({ machine: "mch_2", act: "attach", fragment: "frg_time", revision: "frv_t4" });
  });
});

describe("the search", () => {
  test("finds by part of a name, the library's and the cluster's own, not another cluster's or one taken out", async () => {
    serve();
    await mount();
    await press(button("Attach a fragment", section()));
    const hits = () => [...section().querySelectorAll("button.hit")].map((b) => b.textContent);
    expect(hits()).toEqual(["disks · this cluster's · version 1", "time · library · version 4"]);
    await type("IM");
    expect(hits()).toEqual(["time · library · version 4"]);
    await press(section().querySelector<HTMLButtonElement>("button.hit")!);
    expect(said()).toContain("time version 4 (library) comes to every worker.");
    await press(button("Cancel", section()));
    await type("nothing-like-it");
    expect(section().textContent).toContain("No fragment has that name.");
  });

  test("a list that could not be read says so, never that there is no such fragment", async () => {
    serve();
    served["/fragments"] = { items: [TIME], next: "c1" };
    await mount("place=worker");
    expect(section().textContent).toContain("FAILED 404");
    expect(section().textContent).not.toContain("No fragment");
  });
});

describe("an open hit", () => {
  test("has the only Cancel, and the search has its own again afterwards", async () => {
    serve();
    await mount();
    await press(button("Attach a fragment", section()));
    expect(buttons(section()).filter((b) => b === "Cancel")).toHaveLength(1);
    await press(section().querySelector<HTMLButtonElement>("button.hit")!);
    expect(buttons(section()).filter((b) => b === "Cancel")).toHaveLength(1);
    expect(buttons(section().querySelector(".press")!)).toContain("Cancel");
    await press(button("Cancel", section()));
    expect(section().querySelector(".press")).toBeNull();
    expect(buttons(section()).filter((b) => b === "Cancel")).toHaveLength(1);
  });
});

describe("what waits", () => {
  test("a waiting attach is said in the line and under Waits here, and offers no second attach", async () => {
    serve([change("chg_1")]);
    await mount();
    expect(lineOf("time").textContent).toContain("A change waits: version 4 comes to every worker.");
    expect(buttons(lineOf("time"))).toEqual(["Detach"]);
    const waits = box.querySelector("section.waits-here")!;
    expect(waits.textContent).toContain("Attaches fragment time version 4 (library)");
    answers = [new Response(null, { status: 204, headers: { "Bronzeward-Epoch": "e1" } })];
    served[LIST] = { items: [] };
    await press(button("Undo", waits));
    expect(sent).toEqual([{ method: "DELETE", path: `${LIST}/chg_1?baseRevision=7`, body: undefined }]);
    await until(() => text().includes("Undone:"), box);
    expect(buttons(lineOf("time"))).toEqual(["Attach", "Detach"]);
  });

  test("a waiting detach offers no second detach, and an attach there takes its place", async () => {
    serve([change("chg_1", { act: "detach", itemRevision: undefined, itemRevisionNumber: undefined })]);
    await mount();
    expect(lineOf("time").textContent).toContain("A change waits: it goes from every worker.");
    expect(buttons(lineOf("time"))).toEqual(["Attach"]);
    await press(button("Attach", lineOf("time")));
    expect(said()).toContain("It takes the place of the change that waits.");
    answers = [made({})];
    await press(button("Attach", section().querySelector(".press")!));
    expect(sent[0]!.body).toMatchObject({ baseRevision: 7 });
  });

  test("a row at a wider place stands under Waits here with that place", async () => {
    serve([change("chg_1", { place: "all", act: "detach", fragment: "frg_disks", itemName: "disks", itemRevisionNumber: undefined })]);
    await mount();
    expect(box.querySelector("section.waits-here")!.textContent).toContain("Waits at All machines: Detaches fragment disks (this cluster's)");
  });
});

describe("a refusal", () => {
  test("a change in the way is named, with its Undo", async () => {
    serve();
    await mount();
    await press(button("Attach", lineOf("time")));
    answers = [() => {
      served[LIST] = { items: [change("chg_9", { place: "all", itemRevisionNumber: 3 })] };
      return refusal("conflict", { rule: "overlaps", change: "chg_9" });
    }, new Response(null, { status: 204, headers: { "Bronzeward-Epoch": "e1" } })];
    await press(button("Attach", section().querySelector(".press")!));
    expect(said()).toContain("Not changed: a change that waits is in the way: Attaches fragment time version 3 (library), at All machines. Undo it first.");
    served[LIST] = { items: [] };
    await press(button("Undo that change", section().querySelector(".press")!));
    expect(sent.at(-1)).toMatchObject({ method: "DELETE", path: `${LIST}/chg_9?baseRevision=7` });
  });

  test("a machine's change in the way is named with that machine", async () => {
    serve();
    await mount();
    await press(button("Attach", lineOf("time")));
    answers = [() => {
      served[LIST] = { items: [change("chg_9", { place: "machine", machine: "mch_2", itemRevisionNumber: 3 })] };
      return refusal("conflict", { rule: "overlaps", change: "chg_9" });
    }];
    await press(button("Attach", section().querySelector(".press")!));
    expect(said()).toContain("Attaches fragment time version 3 (library), at birch. Undo it first.");
  });

  test("a version that a profile brings is refused in the contract's words", async () => {
    serve();
    await mount();
    await press(button("Attach", lineOf("time")));
    answers = [refusal("conflict", { rule: "comes-with-profile", profile: { id: "prf_1", name: "worker-os" } })];
    await press(button("Attach", section().querySelector(".press")!));
    expect(said()).toContain("Not changed: worker-os brings it. Attach a newer worker-os or detach it. Attaching and detaching a profile is not built yet.");
  });
});
