// The Configuration page of a cluster as drawn (ginsys/bronzeward#1730): each state of a place, its reads, and that no
// secret reaches the page.

// @vitest-environment happy-dom
import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test } from "vitest";
import { ReadsProvider, type Reads } from "./list.tsx";
import { view } from "./resources.tsx";
import { ShellContext } from "./shell.tsx";
import { until } from "./test-until.ts";

const CL = "cl_aaaa";
const AT = `/clusters/${CL}/configuration`;
const PLANTED = "SYNTH-PLANTED-SECRET-7f3a";
const machines = [
  { id: "mch_1", name: "alder", role: "controlplane" },
  { id: "mch_2", name: "birch", role: "worker" },
  { id: "mch_3", name: "cedar", role: "worker" },
];
const side = (over: object = {}) => ({ place: "all", own: false, fragment: "base", revision: "frv_base", document: "", pointer: "/machine/sysctls/a", ...over });
const line = (pointer: string, over: Record<string, unknown> = {}) => ({
  document: "", pointer, value: "110", decidedBy: "place", from: side({ pointer }), machines: ["mch_1", "mch_2", "mch_3"], overriddenBy: [], ...over,
});
const answer = (place: string, settings: object[], over: object = {}) => ({
  place, machines: place === "all" ? machines : machines.filter((m) => m.role === place), withoutRole: [], ownTextNotRead: true,
  readable: true, reason: null, notRead: [], compared: false, settings, refused: [], ...over,
});

let served: Record<string, unknown>;
let asked: string[];
const reads: Reads = {
  client: {
    read: <T,>(path: string) => {
      asked.push(path);
      const data = served[path];
      return Promise.resolve((data === undefined ? { kind: "refused", status: 404, problem: null } : { kind: "ok", data }) as never) as Promise<T> as never;
    },
  },
  settle: (res, set, live) => ((res as { kind: string }).kind !== "discarded" && live() && set(res), false), undropped: () => () => true, view: "", again: 0, regained: 0, go: () => {}, failure: () => "the read failed",
};
const serve = (all: object, role?: object) => {
  served = { [`/clusters/${CL}`]: { id: CL, name: "orchard", endpoint: "https://192.0.2.10:6443", contract: "v1.14", talosClusterId: "tcid" }, [`${AT}?place=all`]: all };
  if (role !== undefined) served[`${AT}?place=worker`] = role;
};

let box: HTMLElement;
let root: Root;
beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  asked = [];
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
});
afterEach(() => {
  act(() => root.unmount());
  box.remove();
});
const text = () => box.textContent ?? "";
// Waits for one of the page's three ends: drawn, a failed read, or a server too old.
const mount = async (place = "all", revision = 56) => {
  await act(async () => void root.render(h(ReadsProvider, { value: reads }, h(ShellContext, { value: { roles: ["viewer"], offline: false, revision } as never }, view(AT, `place=${place}`, () => {})))));
  await until(() => box.querySelector(".configuration") !== null || text().includes("the read failed") || text().includes("needs revision"), box);
};
const near = () => box.querySelector("section.near")!;
const far = () => box.querySelector("details.far");
const rowOf = (name: string, under: Element = box) => [...under.querySelectorAll("li.setting")].find((li) => li.querySelector(".setting-name")?.textContent === name)!;
const places = () => [...box.querySelectorAll(".places > ul a")].map((a) => [a.textContent, a.getAttribute("href"), a.getAttribute("aria-current")]);

describe("the page of all machines", () => {
  test("right after an import: the places, the machines, and that each gets what stands in its own settings", async () => {
    serve(answer("all", []));
    await mount();
    expect(box.querySelector("h2")!.textContent).toBe("Configuration of All machines");
    expect(places()).toEqual([["All machines3", `${AT}?place=all`, "page"], ["Control planes1", `${AT}?place=controlplane`, null], ["Workers2", `${AT}?place=worker`, null]]);
    expect([...box.querySelectorAll(".places li.machine")].map((li) => li.textContent)).toEqual(["alder", "birch", "cedar"]);
    expect(box.querySelector(".places li.machine a")!.getAttribute("href")).toBe(`${AT}?machine=mch_1`);
    expect(near().textContent).toContain("No fragment gives a setting here. What a machine gets stands in its own settings, or comes from a narrower place.");
    expect(text()).toContain("A machine's own settings are not read here, and can give another value.");
    expect(far()).toBeNull();
    expect(asked.filter((p) => p.startsWith(AT))).toEqual([`${AT}?place=all`]);
  });

  test("a value with its fragment, what it beats, and the machines that narrower places set otherwise", async () => {
    serve(answer("all", [
      line("/machine/sysctls/a", { overriddenBy: [{ ...side({ place: "role", fragment: "big", value: "200" }), machines: ["mch_2", "mch_3"] }] }),
      line("/machine/sysctls/b", { machines: ["mch_2"], beats: [side({ value: "9", fragment: "older", pointer: "/machine/sysctls/b" })] }),
    ]));
    await mount();
    const a = rowOf("a");
    expect(a.querySelector(".value")!.textContent).toBe("110");
    expect(a.querySelector(".from a")!.getAttribute("href")).toBe("/fragment-revisions/frv_base");
    expect(a.querySelector(".from")!.textContent).toBe("all machines, fragment base");
    expect(a.textContent).toContain("workers, fragment big says 200 for birch, cedar");
    const b = rowOf("b");
    expect(b.querySelector("s")!.textContent).toBe("9");
    expect(b.textContent).toContain("beats 9 of all machines, fragment older");
    expect(b.textContent).toContain("For birch.");
    expect(text()).not.toContain("No fragment gives a setting here");
  });

  test("a secret shows no value anywhere; a removed, an undecided and a long setting each say so", async () => {
    const block = `|\n  first line of the block\n  ${"x".repeat(200)}\n`;
    serve(answer("all", [
      line("/machine/sysctls/key", { value: PLANTED, secret: true, beats: [side({ value: PLANTED, secret: true })], overriddenBy: [{ ...side({ place: "role", value: PLANTED, secret: true }), machines: ["mch_2"] }] }),
      line("/machine/sysctls/gone", { value: undefined, deleted: true }),
      line("/machine/sysctls/two", { value: undefined, from: undefined, decidedBy: "undecided", sides: [side({ value: "1", pointer: "/machine/sysctls/two" }), side({ value: "2", fragment: "other", pointer: "/machine/sysctls/two" })] }),
      line("/machine/sysctls/long", { value: block }),
    ]));
    await mount();
    expect(rowOf("key").querySelector(".value")!.textContent).toBe("secret, kept in OpenBao");
    expect(box.innerHTML).not.toContain(PLANTED);
    expect(rowOf("gone").querySelector(".value")!.textContent).toBe("left out here");
    const two = rowOf("two");
    expect(two.querySelector(".value")!.textContent).toBe("not decided here");
    expect([...two.querySelectorAll(".sides li")].map((li) => li.textContent)).toEqual(["all machines, fragment base: 1", "all machines, fragment other: 2"]);
    const long = rowOf("long").querySelector(".value details")!;
    expect(long.querySelector("summary")!.textContent).toBe("first line of the block ...");
    expect(long.querySelector("pre")!.textContent).toBe(block);
  });

  test("a fragment that cannot be read is named with its machines, and so is what a publication would refuse", async () => {
    serve(answer("all", [], {
      readable: false, reason: "not-settings",
      notRead: [{ fragments: [{ fragment: "broken", layer: "base", revision: "frv_broken" }], machines: ["mch_2", "mch_3"] }],
      refused: [{ cause: "no-revision", fragment: "empty", machines: ["mch_1"] }],
    }));
    await mount();
    expect(text()).toContain("What stands here cannot be read setting by setting: a text cannot be read as settings.");
    expect(text()).toContain("Not to be read: fragment broken (layer base), at birch, cedar.");
    expect(text()).toContain("Not complete, and a publication would refuse it: fragment empty is selected and has no revision (alder).");
    expect(text()).not.toContain("No fragment gives a setting here.");
    expect(box.querySelector("section.near")).toBeNull();
  });

  test("machines stand in the order of their names, whatever order the answer has", async () => {
    const named = [["mch_1", "w-10"], ["mch_2", "w-2"], ["mch_3", "alder"]].map(([id, name]) => ({ id: id!, name: name!, role: "worker" }));
    serve(answer("all", [line("/machine/sysctls/a", { value: "1", machines: ["mch_1", "mch_2"], from: side({ fragment: "base", pointer: "/machine/sysctls/a" }) })], { machines: named }));
    await mount();
    expect([...box.querySelectorAll(".places li.machine")].map((li) => li.textContent)).toEqual(["alder", "w-2", "w-10"]);
    expect(rowOf("a").textContent).toContain("For w-2, w-10.");
    // Each name is one box, so that a line breaks between names and not at a name's dash.
    expect([...rowOf("a").querySelectorAll(".whole")].map((n) => n.textContent)).toEqual(["w-2", "w-10"]);
  });

  test("the search narrows the machines and says when none is left", async () => {
    serve(answer("all", []));
    await mount();
    const field = box.querySelector<HTMLInputElement>(".places input")!;
    const type = async (value: string) => act(async () => {
      Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(field, value);
      field.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await type("IR");
    expect([...box.querySelectorAll(".places li.machine")].map((li) => li.textContent)).toEqual(["birch"]);
    await type("zz");
    expect(box.querySelector(".places")!.textContent).toContain("No machine has that name.");
  });

  test("an older server is named in one sentence, and nothing is read or tabled", async () => {
    serve(answer("all", []));
    await mount("all", 55);
    expect(text()).toContain("This server serves API revision 55; reading a configuration by place needs revision 56 or later.");
    expect(asked).toEqual([]);
    expect(box.querySelector("section.near")).toBeNull();
  });
});

describe("the page of a role", () => {
  test("its own settings, then one closed section with what all machines give the rest", async () => {
    serve(
      answer("all", [line("/machine/sysctls/a", { overriddenBy: [{ ...side({ place: "role", fragment: "big", value: "200" }), machines: ["mch_2"] }] }), line("/machine/sysctls/c")]),
      answer("worker", [line("/machine/sysctls/a", { value: "200", machines: ["mch_2"], from: side({ place: "role", fragment: "big" }), beats: [side({ value: "110" })] })]),
    );
    await mount("worker");
    expect(box.querySelector("h2")!.textContent).toBe("Configuration of Workers");
    expect(near().querySelector("h3")!.textContent).toBe("Only for Workers");
    expect(rowOf("a", near()).textContent).toContain("For birch.");
    expect(rowOf("a", near()).querySelector(".from")!.textContent).toBe("workers, fragment big");
    const closed = far() as HTMLDetailsElement;
    expect(closed.open).toBe(false);
    expect(closed.querySelector("summary")!.textContent).toContain("From All machines");
    expect(rowOf("a", closed).textContent).toContain("For cedar.");
    expect(rowOf("c", closed).textContent).not.toContain("For ");
    expect(asked.filter((p) => p.startsWith(AT))).toEqual([`${AT}?place=all`, `${AT}?place=worker`]);
  });

  test("where all machines cannot be read for the other role's fragment, its own part stays", async () => {
    serve(
      answer("all", [], { readable: false, reason: "not-settings", notRead: [{ fragments: [{ fragment: "cp-broken", layer: "controlplane", revision: "frv_cp" }], machines: ["mch_1"] }] }),
      answer("worker", [line("/machine/sysctls/a", { machines: ["mch_2", "mch_3"], from: side({ place: "role" }) })]),
    );
    await mount("worker");
    expect(rowOf("a", near())).toBeDefined();
    // The closed section says so before it is opened.
    expect(far()!.querySelector("summary")!.textContent).toBe("From All machines cannot be read");
    expect(far()!.textContent).toContain("What all machines give cannot be read setting by setting: a text cannot be read as settings.");
    expect(far()!.textContent).toContain("Not to be read: fragment cp-broken (layer controlplane), at alder.");
    expect(far()!.querySelector("li.setting")).toBeNull();
  });

  test("where the role's own answer cannot be read, nothing is claimed about what comes from all machines", async () => {
    serve(answer("all", [line("/machine/sysctls/a")]), answer("worker", [], { readable: false, reason: "not-settings" }));
    await mount("worker");
    expect(text()).toContain("What stands here cannot be read setting by setting");
    expect(far()).toBeNull();
  });

  test("a pin that is not at its fragment's revision claims no newer one", async () => {
    serve(answer("all", [], { refused: [{ cause: "pin-moved", profile: "nodes", fragment: "base", machines: ["mch_1"] }] }));
    await mount();
    expect(text()).toContain("fragment base is not at the revision that profile nodes pins (alder).");
  });

  test("machines with no name are counted, never shown by identifier, and one with no role is left out by name", async () => {
    const loose = [{ id: "mch_4", name: null, role: null }, { id: "mch_5", name: "bad\nname", role: null }, { id: "mch_6", name: "larch", role: null }];
    serve(answer("all", [], { machines: [...machines, ...loose] }), answer("worker", [], { withoutRole: loose }));
    await mount("worker");
    expect(text()).toContain("Left out, since no role is recorded for them: larch, 2 unnamed machines.");
    const places = box.querySelector(".places")!;
    expect(places.textContent).toContain("No role recorded");
    expect([...places.querySelectorAll("li.machine")].map((li) => li.textContent)).toEqual(["alder", "birch", "cedar", "larch", "2 unnamed machines"]);
    // An identifier stands in the address of a named machine's link, never on the page, and an unnamed one gets no link.
    expect(text()).not.toContain("mch_");
    expect(box.innerHTML).not.toMatch(/mch_[45]/);
  });

  test("a control character in a value or a name never reaches the page as itself", async () => {
    serve(answer("all", [line("/machine/sysctls/a", { value: "1\u202e0", from: side({ fragment: "a\u202eb", pointer: "/machine/sysctls/a" }) })]));
    await mount();
    expect(box.innerHTML).not.toContain("\u202e");
    expect(rowOf("a").querySelector(".value")!.textContent).toBe("1\ufffd0");
    expect(rowOf("a").querySelector(".from")!.textContent).toBe("all machines, fragment (not shown)");
  });

  test("an answer that does not arrive is the read's failure, not an empty place", async () => {
    serve(answer("all", []));
    await mount("worker");
    expect(text()).toContain("the read failed");
    expect(box.querySelector("section.near")).toBeNull();
  });
});
