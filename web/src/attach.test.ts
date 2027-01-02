// Attach and detach of a fragment on the page Configuration (ginsys/bronzeward#1731, persistence-api.md §3.7): what
// stands, what each press says before it writes, what waits, and each refusal.

// @vitest-environment happy-dom
import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { type Change } from "./changes.ts";
import { WritesProvider } from "./forms.tsx";
import { ReadsProvider, type Reads } from "./list.tsx";
import { changed, withFragments } from "./profile-words.ts";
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
  readable: true, reason: null, notRead: [], compared: false, settings, refused: [], profiles: [], ...over,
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
      machine: BIRCH, release: null, readable: true, reason: null, ownText: "read", ownTextNotRead: false, refused: [], profiles: [], hostname: null,
      settings: [{ document: "", pointer: "/machine/time", value: "x", decidedBy: "place", from: side("time", "frv_t3", "all") }],
    },
    "/fragments": { items: HEADS },
    "/profiles": { items: [] },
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
    expect(buttons(lineOf("time"))).toEqual(["Attach version 4", "Detach"]);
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
    expect(buttons(lineOf("time").querySelector(".row")!)).toEqual(["Attach version 4", "Detach"]);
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
  test("has no place to stand at where only profiles bring it", async () => {
    serve([], fromProfile(machines, []));
    await mount();
    expect(lineOf("time").querySelector(".what")!.textContent).toBe("time · version 3 · library");
  });

  test("keeps its place where a machine outside the page has it by itself", async () => {
    serve([], fromProfile([BIRCH, CEDAR], [ALDER]));
    await mount();
    expect(lineOf("time").querySelector(".what")!.textContent).toBe("time · version 3 · library · stands at All machines");
  });

  test("is said only of the page's own machines", async () => {
    serve([], fromProfile([ALDER], [BIRCH, CEDAR]));
    await mount();
    expect(lineOf("time").textContent).not.toContain("Profile");
    expect(buttons(lineOf("time"))).toEqual(["Attach version 4", "Detach"]);
  });

  test("leaves the offer of another version to the server, whose refusal names it", async () => {
    serve([], fromProfile([CEDAR], [ALDER, BIRCH]));
    await mount();
    expect(lineOf("time").textContent).toContain("Profile worker-os brings it to some of them.");
    expect(buttons(lineOf("time"))).toEqual(["Attach version 4", "Detach"]);
    await press(button("Attach a fragment", section()));
    expect([...section().querySelectorAll("button.hit")].map((b) => b.textContent)).toContain("time · library · version 4");
    await press(button("Attach version 4", lineOf("time")));
    answers = [refusal("conflict", { rule: "comes-with-profile", profile: { id: "prf_1", name: "worker-os" } })];
    await press(button("Attach", section().querySelector(".press")!));
    expect(said()).toContain("Not changed: profile worker-os brings it.");
  });
});

describe("a newer version beside a waiting attach", () => {
  test("is offered on the line and in the search, and takes the waiting row's place", async () => {
    serve([change("chg_1", { itemRevision: "frv_t3", itemRevisionNumber: 3 })]);
    await mount();
    expect(lineOf("time").textContent).toContain("Newer: version 4");
    expect(buttons(lineOf("time"))).toEqual(["Attach version 4", "Detach"]);
    await press(button("Attach a fragment", section()));
    expect([...section().querySelectorAll("button.hit")].map((b) => b.textContent)).toContain("time · library · version 4");
    await press(button("Attach version 4", lineOf("time")));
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
    await press(button("Attach version 4", library));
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
    await press(button("Attach version 4", lineOf("time")));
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
    await press(button("Attach version 4", lineOf("time")));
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
    await press(button("Attach version 4", lineOf("time")));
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
    await press(button("Attach version 4", lineOf("time")));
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
    expect(buttons(lineOf("time"))).toEqual(["Attach version 4", "Detach"]);
  });

  test("a waiting detach offers no second detach, and an attach there takes its place", async () => {
    serve([change("chg_1", { act: "detach", itemRevision: undefined, itemRevisionNumber: undefined })]);
    await mount();
    expect(lineOf("time").textContent).toContain("A change waits: it goes from every worker.");
    expect(buttons(lineOf("time"))).toEqual(["Attach version 4"]);
    await press(button("Attach version 4", lineOf("time")));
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
    await press(button("Attach version 4", lineOf("time")));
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
    await press(button("Attach version 4", lineOf("time")));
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
    await press(button("Attach version 4", lineOf("time")));
    answers = [refusal("conflict", { rule: "comes-with-profile", profile: { id: "prf_1", name: "worker-os" } })];
    await press(button("Attach", section().querySelector(".press")!));
    expect(said()).toContain("Not changed: profile worker-os brings it. Attach a newer worker-os or detach it.");
  });
});

// Profiles on the page Configuration (ginsys/bronzeward#1731, persistence-api.md §3.1.2 and §3.7).

const pin = (fragment: string, revision: string, number: number, cluster: string | null = null) => ({ fragment, revision, number, cluster });
const NTP = pin("ntp", "frv_n1", 1);
const WEB = pin("web", "frv_w3", 3, CL);
const stands = (on: { id: string }[], over: object = {}) => ({ id: "prf_base", name: "base", revision: "prv_2", number: 2, cluster: null, fragments: [NTP, WEB], machines: on.map((m) => m.id), ...over });
const profileHead = (id: string, name: string, cluster: string | null, revision: string, revisionNumber: number) => ({ id, name, cluster, revision, revisionNumber });
const BASE = profileHead("prf_base", "base", null, "prv_3", 3);
const EXTRA = profileHead("prf_extra", "extra", CL, "prv_x1", 1);

// Puts the profiles into every answer, each with the answer's own machines, and the lists and versions that a press
// reads. Version 3 of base brings disks for ntp, and version 4 of web.
const profiled = (entries: ReturnType<typeof stands>[], heads = [BASE, EXTRA]) => {
  for (const [path, a] of Object.entries(served) as [string, { place?: string; machines?: { id: string }[]; machine?: { id: string }; profiles?: unknown }][]) {
    if (!path.startsWith(`${AT}?`)) continue;
    const here = a.machines?.map((m) => m.id) ?? [a.machine!.id];
    a.profiles = entries.map((e) => ({ ...e, machines: e.machines.filter((m) => here.includes(m)) })).filter((e) => e.machines.length > 0);
  }
  served["/profiles"] = { items: heads };
  served["/profile-revisions/prv_3"] = { id: "prv_3", number: 3, cluster: null, name: "base", fragments: ["frv_disks2", "frv_w4"] };
  served["/profile-revisions/prv_x1"] = { id: "prv_x1", number: 1, cluster: CL, name: "extra", fragments: ["frv_n1"] };
  served["/fragment-revisions/frv_disks2"] = rev("frv_disks2", "logs", null, 2);
  served["/fragment-revisions/frv_w4"] = rev("frv_w4", "web", CL, 4);
  served["/fragment-revisions/frv_n1"] = rev("frv_n1", "ntp", null, 1);
};

const profiles = () => box.querySelector<HTMLElement>("section.profiles")!;
const profileLine = (name: string) => [...profiles().querySelectorAll<HTMLElement>("li.profile")].find((li) => li.querySelector("b")!.textContent === name)!;
const pressed = () => profiles().querySelector(".press")!.textContent;
const confirm = (verb: string) => press(button(verb, profiles().querySelector(".press")!));
const row = (over: Record<string, unknown> = {}) => change("chg_p", { fragment: undefined, profile: "prf_base", itemName: "base", itemRevision: "prv_3", itemRevisionNumber: 3, ...over });
const open = async (query: string, waiting: Change[] = [], entries = [stands(machines)], roles?: Role[]) => {
  serve(waiting);
  profiled(entries);
  await mount(query, roles);
  await until(() => box.querySelector("section.profiles li.profile, section.profiles .none") !== null, box);
};

describe("the profiles that stand", () => {
  test("each says its version, whose it is, what it brings and on how many of the page's machines it stands", async () => {
    const five = [...machines, { id: "mch_4", name: "date", role: "worker" }, { id: "mch_5", name: "elm", role: "worker" }];
    serve([], { all: answer("all", [], { machines: five }) });
    profiled([stands([ALDER, BIRCH, CEDAR])]);
    await mount("place=all");
    await until(() => box.querySelector("section.profiles li.profile") !== null, box);
    expect(profileLine("base").querySelector(".what")!.textContent).toBe("base · version 2 · library · on 3 of 5 machines");
    expect(profileLine("base").textContent).toContain("Brings ntp version 1 (library), web version 3 (this cluster's).");
    expect(profileLine("base").textContent).toContain("Newer: version 3");
    expect(buttons(profileLine("base"))).toEqual(["Attach version 3", "Detach"]);
  });

  test("none says so and still offers one", async () => {
    await open("place=worker", [], []);
    expect(profiles().querySelector(".none")!.textContent).toBe("No profile stands here.");
    expect(button("Attach a profile", profiles())).toBeDefined();
  });

  test("a server that does not say them is said to, never that none stands", async () => {
    serve();
    for (const [path, a] of Object.entries(served)) if (path.startsWith(`${AT}?`)) delete (a as { profiles?: unknown }).profiles;
    await mount("place=worker");
    expect(profiles().textContent).toBe("Profiles hereThis server cannot say which profiles stand here.");
  });

  test("a person who only reads has no press", async () => {
    await open("place=all", [], [stands(machines)], ["viewer"]);
    expect(profileLine("base").textContent).toContain("version 2");
    expect(buttons(profiles())).toEqual([]);
  });
});

describe("a press on a profile", () => {
  test("Attach of the newer version says what changes first, then the rule", async () => {
    await open("place=worker");
    await press(button("Attach version 3", profileLine("base")));
    expect(pressed()).toContain("Profile base version 3 (library) comes to every worker. Against version 2: logs comes, ntp goes, web changes to version 4. Every other version of base goes from these machines, wherever it stands now. Version 2 stays on 1 control plane. It waits; no machine gets it yet.");
    answers = [made({})];
    await confirm("Attach");
    expect(sent).toEqual([{ method: "POST", path: LIST, body: { place: "worker", act: "attach", profile: "prf_base", revision: "prv_3" } }]);
  });

  test("keeps the sentence about what something else brings only where something does", async () => {
    serve([], { all: answer("all", [line(side("ntp", "frv_n1", "all"), machines)]) });
    served["/fragment-revisions/frv_n1"] = rev("frv_n1", "ntp", null, 1);
    profiled([stands(machines)]);
    await mount("place=all");
    await until(() => box.querySelector("section.profiles li.profile") !== null, box);
    await press(button("Detach", profileLine("base")));
    expect(pressed()).toContain("Profile base (library) goes from every machine, with the fragments ntp and web. A fragment that something else brings stays. It waits; no machine gets it yet.");
  });

  test("Detach on a place names what goes with it and where it stays", async () => {
    await open("place=worker");
    await press(button("Detach", profileLine("base")));
    expect(pressed()).toContain("Profile base (library) goes from every worker, with the fragments ntp and web. It stays on 1 control plane. It waits; no machine gets it yet.");
    expect(sent).toEqual([]);
    answers = [made({ act: "detach" })];
    await confirm("Detach");
    expect(sent).toEqual([{ method: "POST", path: LIST, body: { place: "worker", act: "detach", profile: "prf_base" } }]);
  });

  test("Attach on a place of the version that some of its machines lack", async () => {
    await open("place=worker", [], [stands([BIRCH], { revision: "prv_3", number: 3 })]);
    expect(buttons(profileLine("base"))).toEqual(["Attach", "Detach"]);
    await press(button("Attach", profileLine("base")));
    expect(pressed()).toContain("Profile base version 3 (library) comes to every worker, with the fragments ntp and web. It waits; no machine gets it yet.");
  });

  test("on one machine one is found by name, attached and detached", async () => {
    await open("machine=mch_2");
    await press(button("Attach version 3", profileLine("base")));
    await until(() => pressed()!.includes("It waits"), box);
    expect(pressed()).toContain("Profile base version 3 (library) comes to birch. Against version 2: logs comes, ntp goes, web changes to version 4. Every other version of base goes from it, wherever it stands now. Only birch changes. It waits; no machine gets it yet.");
    await press(button("Cancel", profiles()));
    await press(button("Attach a profile", profiles()));
    await press(button("extra · this cluster's · version 1", profiles()));
    await until(() => pressed()!.includes("It waits"), box);
    expect(pressed()).toContain("Profile extra version 1 (this cluster's) comes to birch, with the fragment ntp. Only birch changes. It waits; no machine gets it yet.");
    answers = [made({ place: "machine", machine: "mch_2" })];
    await confirm("Attach");
    expect(sent[0]!.body).toEqual({ machine: "mch_2", act: "attach", profile: "prf_extra", revision: "prv_x1" });
    await press(button("Detach", profileLine("base")));
    expect(pressed()).toContain("Profile base (library) goes from birch, with the fragments ntp and web. Only birch changes.");
    await confirm("Detach");
    expect(sent[1]!.body).toEqual({ machine: "mch_2", act: "detach", profile: "prf_base" });
  });

  test("Attach of a newer version that some machines lack says all that comes, then what changes", async () => {
    await open("place=worker", [], [stands([BIRCH])]);
    await press(button("Attach version 3", profileLine("base")));
    expect(pressed()).toContain("Profile base version 3 (library) comes to every worker, with the fragments logs and web. Against version 2: logs comes, ntp goes, web changes to version 4.");
  });

  test("Attach over the other owner's profile of the name says which fragments go", async () => {
    await open("place=worker", [], [stands(machines, { id: "prf_own", cluster: CL, fragments: [NTP] })]);
    await press(button("Attach a profile", profiles()));
    await press(button("base · library · version 3", profiles()));
    await until(() => pressed()!.includes("It waits"), box);
    expect(pressed()).toContain("comes to every worker. Against this cluster's version 2: logs and web come, ntp goes. Every other version of base goes from these machines, wherever it stands now. This cluster's version 2 stays");
  });

  test("says that a fragment that a profile of this cluster brings was removed", async () => {
    serve();
    profiled([]);
    served["/fragments"] = { items: [TIME, head("frg_disks", "disks", CL, null, null)] };
    served["/profile-revisions/prv_x1"] = { id: "prv_x1", number: 1, cluster: CL, name: "extra", fragments: ["frv_d1"] };
    await mount("place=worker");
    await until(() => box.querySelector("section.profiles .none") !== null, box);
    await press(button("Attach a profile", profiles()));
    await press(button("extra · this cluster's · version 1", profiles()));
    await until(() => pressed()!.includes("Not possible"), box);
    expect(pressed()).toContain("Not possible now: extra brings disks, which this cluster no longer has. In the Library, save extra without disks first.");
    expect(button("Attach", profiles().querySelector(".press")!)!.disabled).toBe(true);
  });

  test("Detach names no fragment where an attach waits there, also with a server that does not say what is attached", async () => {
    await open("place=worker", [row({ id: "chg_x", profile: "prf_extra", itemName: "extra", itemRevision: "prv_x1", itemRevisionNumber: 1 })]);
    await press(button("Detach", profileLine("base")));
    expect(pressed()).toContain("with the fragments that only it brings.");
    expect(pressed()).toContain("A fragment that is also attached by itself, or that another profile brings, stays.");
  });

  test.each([
    ["with none waiting", []],
    ["while it waits at one of the two workers", [row({ id: "chg_x", place: "machine", machine: "mch_2", profile: "prf_extra", itemName: "extra", itemRevision: "prv_x1", itemRevisionNumber: 1 })]],
  ])("offers no Attach where a profile of this cluster brings an older version of its own fragment, %s", async (_, waits) => {
    await open("place=worker", waits, []);
    served["/profile-revisions/prv_x1"] = { id: "prv_x1", number: 1, cluster: CL, name: "extra", fragments: ["frv_d0"] };
    served["/fragment-revisions/frv_d0"] = rev("frv_d0", "disks", CL, 1);
    await press(button("Attach a profile", profiles()));
    await press(button("extra · this cluster's · version 1", profiles()));
    await until(() => pressed()!.includes("Not possible"), box);
    expect(pressed()).toContain("Not possible now: extra brings an older version of disks than this cluster has. In the Library, save extra with the newer version of disks first.");
    expect(button("Attach", profiles().querySelector(".press")!)!.disabled).toBe(true);
  });

  test("offers no Attach and says why where what a version brings cannot be read", async () => {
    await open("place=worker");
    delete served["/fragment-revisions/frv_w4"];
    await press(button("Attach version 3", profileLine("base")));
    expect(pressed()).not.toContain("It waits");
    expect(profiles().textContent).toContain("What this version brings could not be read.");
    expect(button("Attach", profiles().querySelector(".press")!)!.disabled).toBe(true);
  });

  test("lists of more than five are said by how many there are", () => {
    const many = (n: number, revision = "a") => Array.from({ length: n }, (_, i) => pin(`f${i}`, `${revision}${i}`, 1));
    expect(withFragments(many(5))).toBe("with the fragments f0, f1, f2, f3 and f4");
    expect(withFragments(many(6))).toBe("with 6 fragments");
    expect(withFragments([])).toBe("with no fragment");
    expect(changed([], many(6))).toBe("6 fragments come");
    expect(changed(many(6), [])).toBe("6 fragments go");
    expect(changed(many(6), many(6, "b"))).toBe("6 fragments change version");
    expect(changed(many(2), many(2, "b"))).toBe("f0 changes to version 1 and f1 to version 1");
    expect(changed([pin("web", "a", 1)], [pin("web", "b", 2, CL)])).toBe("web changes to this cluster's version 2");
    expect(changed(many(2), many(2))).toBe("");
  });
});

describe("a profile that waits", () => {
  test("is said on its line and under Waits here, with Undo, and no second attach", async () => {
    await open("place=worker", [row()]);
    expect(profileLine("base").textContent).toContain("A change waits: version 3 comes to every worker.");
    expect(buttons(profileLine("base"))).toEqual(["Detach"]);
    const waits = box.querySelector("section.waits-here")!;
    await until(() => waits.textContent!.includes("(library)"), box);
    expect(waits.textContent).toContain("Attaches profile base version 3 (library)");
    answers = [new Response(null, { status: 204, headers: { "Bronzeward-Epoch": "e1" } })];
    served[LIST] = { items: [] };
    await press(button("Undo", waits));
    expect(sent).toEqual([{ method: "DELETE", path: `${LIST}/chg_p?baseRevision=7`, body: undefined }]);
    await until(() => text().includes("Undone:"), box);
    expect(buttons(profileLine("base"))).toEqual(["Attach version 3", "Detach"]);
  });

  test("that changed in between is read again before it is replaced", async () => {
    await open("place=worker", [row()]);
    await press(button("Detach", profileLine("base")));
    expect(pressed()).toContain("It takes the place of the change that waits.");
    answers = [() => {
      served[LIST] = { items: [row({ revision: 8 })] };
      return refusal("conflict", { rule: "stale-base", change: "chg_p", revision: 8 });
    }, made({ act: "detach" })];
    await confirm("Detach");
    expect(pressed()).toContain("changed this at");
    await confirm("Detach");
    expect(sent.map((s) => (s.body as { baseRevision?: number }).baseRevision)).toEqual([7, 8]);
  });
});

describe("a refusal of a press on a profile", () => {
  test("a change in the way is named", async () => {
    await open("place=worker");
    await press(button("Detach", profileLine("base")));
    answers = [() => {
      served[LIST] = { items: [row({ place: "all", itemRevisionNumber: 2 })] };
      return refusal("conflict", { rule: "overlaps", change: "chg_p" });
    }];
    await confirm("Detach");
    expect(pressed()).toContain("Not changed: a change that waits is in the way: Attaches profile base version 2 (library), at All machines. Undo it first.");
  });

  test.each([
    ["revision-not-current", "this profile pins the fragment ntp at another revision; save the profile with the newer version first", "Not attached: base or one of its fragments has changed. Read the page again, then press again."],
    ["library-removed", "the library holds no revision of this name to adopt", "Not attached: the library no longer offers base."],
  ])("by the rule %s is said in the page's words", async (rule, detail, words) => {
    await open("place=worker");
    await press(button("Attach version 3", profileLine("base")));
    answers = [json(422,{ type: "urn:bronzeward:problem:validation-failed", title: "validation-failed", status: 422, rule, detail }, "application/problem+json")];
    await confirm("Attach");
    // The server's sentences stay out of the notice: the reference block follows the page's own words.
    expect(pressed()).toContain(`${words}Reference for a bug report`);
  });
});

describe("the way out where a profile brings a fragment", () => {
  const refuseTime = async (id: string) => {
    await press(button("Attach version 4", lineOf("time")));
    answers = [refusal("conflict", { rule: "comes-with-profile", profile: { id, name: "base" } })];
    await press(button("Attach", section().querySelector(".press")!));
  };

  test("leads to the line of the profile", async () => {
    await open("place=worker");
    await refuseTime("prf_base");
    expect(said()).toContain("Not changed: profile base brings it. Attach a newer base or detach it.");
    await press(button("Show profile base", section()));
    expect(document.activeElement).toBe(profileLine("base"));
  });

  test("leads to the change that waits, with its Undo, where the profile only waits", async () => {
    await open("place=worker", [row()], []);
    await refuseTime("prf_base");
    expect(said()).toContain("Not changed: profile base brings it. It waits to be attached at Workers. Undo that change first.");
    answers = [new Response(null, { status: 204, headers: { "Bronzeward-Epoch": "e1" } })];
    await press(button("Undo that change", section().querySelector(".press")!));
    expect(sent.at(-1)).toMatchObject({ method: "DELETE", path: `${LIST}/chg_p?baseRevision=7` });
  });

  test("undoes the change that waits for this machine, never another machine's", async () => {
    await open("machine=mch_2", [row({ id: "chg_o", place: "machine", machine: "mch_3" }), row({ place: "machine", machine: "mch_2" })], []);
    await refuseTime("prf_base");
    expect(said()).toContain("It waits to be attached at birch. Undo that change first.");
    answers = [new Response(null, { status: 204, headers: { "Bronzeward-Epoch": "e1" } })];
    await press(button("Undo that change", section().querySelector(".press")!));
    expect(sent.at(-1)).toMatchObject({ method: "DELETE", path: `${LIST}/chg_p?baseRevision=7` });
  });

  test("offers no Undo where the profile waits at more than one machine of the page", async () => {
    await open("place=worker", [row({ id: "chg_o", place: "machine", machine: "mch_2" }), row({ place: "machine", machine: "mch_3" })], []);
    await refuseTime("prf_base");
    expect(said()).toContain("Not changed: profile base brings it. It waits to be attached in more than one place. Undo it on the page Changes first.");
    expect(button("Undo that change", section())).toBeUndefined();
  });

  test("a waiting attach of the other owner's profile of the name frees the fragment", async () => {
    await open("place=worker", [row({ profile: "prf_own" })], [stands(machines, { fragments: [pin("time", "frv_t3", 3)] })]);
    expect(buttons(lineOf("time"))).toEqual(["Attach version 4", "Detach"]);
  });

  test("offers no Undo of a change that waits at another machine only", async () => {
    await open("machine=mch_2", [row({ id: "chg_o", place: "machine", machine: "mch_3" })], []);
    await refuseTime("prf_base");
    expect(said()).toContain("Not changed: profile base brings it.");
    expect(button("Undo that change", section())).toBeUndefined();
  });

  test.each([
    ["at All machines", { place: "all" }, ["Attach version 4", "Detach"]],
    ["at one of the two workers", { place: "machine", machine: "mch_2" }, ["Detach"]],
  ])("a profile's detach that waits %s", async (_, at, offered) => {
    await open("place=worker", [row({ ...at, act: "detach", itemRevision: undefined, itemRevisionNumber: undefined })], [stands(machines, { fragments: [pin("time", "frv_t3", 3)] })]);
    expect(buttons(lineOf("time"))).toEqual(offered);
  });

  test("a version that a profile holds otherwise is not offered on the fragment's line", async () => {
    await open("place=worker", [], [stands(machines, { fragments: [pin("time", "frv_t3", 3)] })]);
    expect(lineOf("time").textContent).toContain("Newer: version 4");
    expect(buttons(lineOf("time"))).toEqual(["Detach"]);
  });

  test("a waiting detach of a fragment says that a profile's copy stays", async () => {
    serve([change("chg_1", { act: "detach", itemRevision: undefined, itemRevisionNumber: undefined })], { worker: answer("worker", [line(side("time", "frv_t3", "all", { profile: "base" }), [BIRCH, CEDAR])]) });
    await mount();
    expect(lineOf("time").textContent).toContain("A change waits: it goes from every worker. A copy that a profile brings stays.");
  });
});

// A server that says what is attached by itself: in every answer, each entry with the answer's own machines.
const attachedTo = (entries: { fragment: string; revision: string; machines: string[] }[]) => {
  for (const [path, a] of Object.entries(served) as [string, { machines?: { id: string }[]; machine?: { id: string }; attached?: unknown }][]) {
    if (!path.startsWith(`${AT}?`)) continue;
    const here = a.machines?.map((m) => m.id) ?? [a.machine!.id];
    a.attached = entries.map((e) => ({ ...e, machines: e.machines.filter((m) => here.includes(m)) })).filter((e) => e.machines.length > 0);
  }
};
const byItself = (fragment: string, revision: string, on: { id: string }[]) => ({ fragment, revision, machines: on.map((m) => m.id) });
const WAITS = "A profile that waits to be attached can keep more.";
const extra = (over: object = {}) => stands(machines, { id: "prf_extra", name: "extra", revision: "prv_x1", number: 1, cluster: CL, fragments: [NTP], ...over });
const extraRow = (over: Record<string, unknown> = {}) => row({ id: "chg_x", profile: "prf_extra", itemName: "extra", itemRevision: "prv_x1", itemRevisionNumber: 1, ...over });

describe("what stays when a profile goes", () => {
  // ntp is the library's at frv_n1, and the cluster has its own of the name at frv_own.
  const withNtp = () => void (served["/fragments"] = { items: [...HEADS, head("frg_ntp", "ntp", null, "frv_n1", 1), head("frg_own_ntp", "ntp", CL, "frv_own", 2)] });
  const cut = (over: Record<string, unknown> = {}) => change("chg_f", { act: "detach", fragment: "frg_ntp", itemName: "ntp", itemRevision: undefined, ...over });
  const comes = (over: Record<string, unknown> = {}) => change("chg_f", { fragment: "frg_ntp", itemName: "ntp", itemRevision: "frv_n1", ...over });
  const detach = async (query: string, attached: ReturnType<typeof byItself>[], waiting: Change[] = [], entries = [stands(machines)]) => {
    serve(waiting);
    profiled(entries);
    withNtp();
    attachedTo(attached);
    await mount(query);
    await until(() => box.querySelector("section.profiles li.profile") !== null, box);
    await press(button("Detach", profileLine("base")));
    return pressed()!;
  };

  test("leaves what stays at every machine out of what goes, and says that it is attached by itself", async () => {
    const said = await detach("place=all", [byItself("ntp", "frv_n1", machines)]);
    expect(said).toContain("goes from every machine, with the fragment web. ntp stays: it is also attached by itself. It waits; no machine gets it yet.");
  });

  test("says that another profile brings it where that alone keeps it", async () => {
    const said = await detach("place=all", [], [], [stands(machines), extra()]);
    expect(said).toContain("goes from every machine, with the fragment web. ntp stays: another profile brings it. It waits;");
  });

  test("names both causes where both keep it", async () => {
    const said = await detach("place=all", [byItself("ntp", "frv_n1", [BIRCH])], [], [stands(machines), extra({ machines: [ALDER.id, CEDAR.id] })]);
    expect(said).toContain("with the fragment web. ntp stays: it is also attached by itself or brought by another profile.");
  });

  test("says that the fragments stay where all of them do", async () => {
    const said = await detach("place=all", [byItself("ntp", "frv_n1", machines), byItself("web", "frv_w3", machines)]);
    expect(said).toContain("goes from every machine. Its fragments stay: ntp and web are also attached by themselves. It waits;");
  });

  test("names each cause where all stay and the causes differ", async () => {
    const said = await detach("place=all", [byItself("web", "frv_w3", machines)], [], [stands(machines), extra()]);
    expect(said).toContain("goes from every machine. Its fragments stay: another profile brings ntp, and web is also attached by itself.");
  });

  test("counts no profile that waits to be detached", async () => {
    const said = await detach("place=all", [], [extraRow({ place: "all", act: "detach", itemRevision: undefined })], [stands(machines), extra()]);
    expect(said).toContain("with the fragments ntp and web. It waits;");
  });

  test("says nothing where the profile alone brings them", async () => {
    const said = await detach("place=all", []);
    expect(said).toContain("with the fragments ntp and web. It waits;");
  });

  test("says on how many machines a fragment stays where it goes at others", async () => {
    const said = await detach("place=all", [byItself("ntp", "frv_n1", [BIRCH])]);
    expect(said).toContain("with the fragments ntp and web. ntp stays at 1 of 3 machines, where it is also attached by itself. It waits;");
  });

  test("says how many and both causes", async () => {
    const said = await detach("place=all", [byItself("ntp", "frv_n1", [BIRCH])], [], [stands(machines), extra({ machines: [CEDAR.id] })]);
    expect(said).toContain("ntp stays at 2 of 3 machines, where it is also attached by itself or brought by another profile.");
  });

  test("counts no copy of its own that waits to be detached", async () => {
    const said = await detach("place=worker", [byItself("ntp", "frv_n1", machines)], [cut()]);
    expect(said).not.toMatch(/ntp stays/);
  });

  test("counts a fragment that waits to be attached there", async () => {
    const said = await detach("place=worker", [], [comes()]);
    expect(said).toContain("with the fragment web. It stays on 1 control plane. ntp stays: it is also attached by itself.");
  });

  test("keeps nothing by another revision of the name, its own or another profile's", async () => {
    const said = await detach("place=all", [byItself("ntp", "frv_own", machines)], [], [stands(machines), extra({ fragments: [pin("ntp", "frv_n9", 9)] })]);
    expect(said).toContain("with the fragments ntp and web. It waits;");
  });

  test("counts no detach of the other owner's fragment of the name", async () => {
    const said = await detach("place=all", [byItself("ntp", "frv_n1", machines)], [cut({ place: "all", fragment: "frg_own_ntp" })]);
    expect(said).toContain("ntp stays: it is also attached by itself.");
  });

  test("counts no attach that waits which the server skips", async () => {
    // The cluster's own ntp has a newer version than the change that waits holds.
    const said = await detach("place=worker", [], [comes({ fragment: "frg_own_ntp" })]);
    expect(said).toContain("with the fragments ntp and web. It stays on 1 control plane. It waits;");
  });

  test("counts no copy that a waiting attach of another version takes away", async () => {
    const said = await detach("place=worker", [byItself("ntp", "frv_n1", machines)], [comes({ fragment: "frg_own_ntp", itemRevision: "frv_own" })]);
    expect(said).not.toMatch(/ntp stays/);
  });

  test("keeps a profile that a waiting attach of its name can no longer replace", async () => {
    // extra was saved again after the change that waits was written, so the server skips that change.
    serve([extraRow({ place: "all" })]);
    profiled([stands(machines), extra()], [BASE, profileHead("prf_extra", "extra", CL, "prv_x2", 2)]);
    withNtp();
    attachedTo([]);
    await mount("place=all");
    await until(() => box.querySelector("section.profiles li.profile") !== null, box);
    await press(button("Attach version 3", profileLine("base")));
    expect(pressed()).toContain("ntp stays: another profile brings it.");
  });

  test.each([
    ["keeps another profile that waits to be attached at the version it has", "prv_x1", /ntp stays: another profile brings it\./],
    ["keeps nothing of another profile that waits to be attached at another version", "prv_x0", /^(?!.*ntp stays)/],
  ])("%s", async (_, standing, words) => {
    serve([extraRow({ place: "all" })]);
    // The head is the version that waits; the profile stands at it or at an older one.
    profiled([stands(machines), extra({ revision: standing })]);
    withNtp();
    attachedTo([]);
    await mount("place=all");
    await until(() => box.querySelector("section.profiles li.profile") !== null, box);
    await press(button("Attach version 3", profileLine("base")));
    expect(pressed()).toMatch(words);
  });

  test.each([
    ["the version that another profile has is queued again at a wider place", "prv_x1"],
    // The server skips a queued version that pins a fragment that moved on, and the page reads no pins of a waiting row.
    ["a queued version of another profile may be skipped by the server", "prv_x0"],
  ])("names no fragment in a detach where %s", async (_, standing) => {
    const said = await detach("place=worker", [], [extraRow({ place: "all" })], [stands(machines), extra({ revision: standing })]);
    expect(said).toContain("goes from every worker, with the fragments that only it brings. It stays on 1 control plane. A fragment that is also attached by itself, or that another profile brings, stays. Changes shows what each machine would get. It waits;");
    expect(said).not.toMatch(/\bntp\b/);
  });

  test("says only that something else can keep a fragment where the fragments cannot be read", async () => {
    serve([cut({ place: "all", fragment: "frg_own_ntp" })]);
    profiled([stands(machines)]);
    delete served["/fragments"];
    attachedTo([byItself("ntp", "frv_n1", machines)]);
    await mount("place=all");
    await until(() => box.querySelector("section.profiles li.profile") !== null, box);
    await press(button("Detach", profileLine("base")));
    expect(pressed()).toContain("with the fragments ntp and web. A fragment that something else brings stays.");
  });

  test("says nothing stays where a waiting detach takes the profile too", async () => {
    const said = await detach("place=worker", [], [row({ place: "controlplane", act: "detach", itemRevision: undefined })]);
    expect(said).not.toContain("It stays on");
  });

  test("names no fragment as gone from the new version where it stays at every machine", async () => {
    serve();
    profiled([stands(machines)]);
    withNtp();
    attachedTo([byItself("ntp", "frv_n1", machines)]);
    await mount("place=worker");
    await until(() => box.querySelector("section.profiles li.profile") !== null, box);
    await press(button("Attach version 3", profileLine("base")));
    expect(pressed()).toContain("ntp stays: it is also attached by itself.");
    expect(pressed()).not.toMatch(/ntp goes|ntp and \w+ go\b/);
  });

  test("says it after what an attach of another version takes away", async () => {
    serve();
    profiled([stands(machines)]);
    attachedTo([byItself("ntp", "frv_n1", machines)]);
    await mount("place=worker");
    await until(() => box.querySelector("section.profiles li.profile") !== null, box);
    await press(button("Attach version 3", profileLine("base")));
    expect(pressed()).toContain(`wherever it stands now. Version 2 stays on 1 control plane. ntp stays: it is also attached by itself. It waits; no machine gets it yet.`);
  });
});

describe("a fragment attached by itself that a profile brings too", () => {
  // time version 3 from worker-os on `brought` and by itself on `direct`, whatever its line names.
  const both = async (brought: typeof machines, direct: typeof machines, waiting: Change[] = [], names = ["worker-os"]) => {
    // A line of a machine that gets it from a profile names the profile alone, attached by itself or not.
    serve(waiting, fromProfile(brought, direct.filter((m) => !brought.includes(m))));
    profiled(names.map((name) => stands(brought, { id: `prf_${name}`, name, fragments: [pin("time", "frv_t3", 3)] })));
    attachedTo([byItself("time", "frv_t3", direct)]);
    await mount();
  };

  test("has Detach, and says before the press that it stays where the profile brings it", async () => {
    await both(machines, machines);
    expect(lineOf("time").textContent).toContain("Profile worker-os brings it too.");
    await press(button("Detach", lineOf("time")));
    expect(said()).toContain("It stays on 1 control plane. Profile worker-os brings time too, so it stays where worker-os brings it. It waits; no machine gets it yet.");
  });

  test("stays where a profile brings it that waits to be attached at the version it has", async () => {
    await both(machines, machines, [row({ id: "chg_x", place: "all", profile: "prf_worker-os", itemName: "worker-os", itemRevision: "prv_2" })]);
    await press(button("Detach", lineOf("time")));
    expect(said()).toContain("Profile worker-os brings time too, so it stays where worker-os brings it.");
  });

  test("names two profiles that bring it", async () => {
    await both(machines, machines, [], ["base", "worker-os"]);
    await press(button("Detach", lineOf("time")));
    expect(said()).toContain("Profiles base and worker-os bring time too, so it stays where they bring it.");
  });

  test("says where the profile brings it to some of the machines only", async () => {
    await both([BIRCH], machines);
    expect(lineOf("time").textContent).toContain("Profile worker-os brings it to some of them.");
  });

  test("says nothing of a profile that waits to be detached", async () => {
    await both(machines, machines, [row({ id: "chg_x", place: "all", act: "detach", profile: "prf_worker-os", itemName: "worker-os", itemRevision: undefined })]);
    await press(button("Detach", lineOf("time")));
    expect(said()).not.toContain("brings time");
  });

  test("says nothing of a profile that brings another version of the name", async () => {
    serve();
    profiled([stands(machines, { id: "prf_worker-os", name: "worker-os", fragments: [pin("time", "frv_t9", 9)] })]);
    attachedTo([byItself("time", "frv_t3", machines)]);
    await mount();
    await press(button("Detach", lineOf("time")));
    expect(said()).not.toContain("brings time");
  });

  test("says no copy stays where a waiting detach takes the profile too", async () => {
    await both(machines, machines, [
      row({ id: "chg_x", place: "all", act: "detach", profile: "prf_worker-os", itemName: "worker-os", itemRevision: undefined }),
      change("chg_1", { act: "detach", itemRevision: undefined, itemRevisionNumber: undefined }),
    ]);
    expect(lineOf("time").textContent).toContain("A change waits: it goes from every worker.");
    expect(lineOf("time").textContent).not.toContain("copy");
  });

  test("says nothing stays where a waiting detach takes the fragment too", async () => {
    serve([change("chg_c", { act: "detach", place: "controlplane", itemRevision: undefined, itemRevisionNumber: undefined })]);
    profiled([]);
    attachedTo([byItself("time", "frv_t3", machines)]);
    await mount();
    await press(button("Detach", lineOf("time")));
    expect(said()).not.toContain("It stays on");
  });

  test("with a server that does not say what is attached, stands at every machine that has it", async () => {
    serve([], {
      all: answer("all", [line(side("time", "frv_t3", "role"), [BIRCH, CEDAR]), line(side("time", "frv_t3", "role", { profile: "worker-os" }), [ALDER])]),
      worker: answer("worker", []),
    });
    await mount("place=all");
    expect(lineOf("time").textContent).toContain("stands at Control planes and Workers");
  });

  test("offers no Detach of what a profile alone brings, and says nothing of a profile before another Detach", async () => {
    serve([], fromProfile(machines, []));
    profiled([]);
    attachedTo([byItself("disks", "frv_d1", [BIRCH, CEDAR])]);
    await mount();
    expect(buttons(lineOf("time"))).toEqual([]);
  });

  test("says nothing of a profile where none brings the fragment", async () => {
    serve();
    profiled([]);
    attachedTo([byItself("time", "frv_t3", machines), byItself("disks", "frv_d1", [BIRCH, CEDAR])]);
    await mount();
    await press(button("Detach", lineOf("time")));
    expect(said()).toContain("It stays on 1 control plane. It waits; no machine gets it yet.");
  });
});
