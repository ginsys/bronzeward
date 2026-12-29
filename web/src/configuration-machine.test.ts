// The Configuration page of one machine as drawn (persistence-api.md §3.1.2, ginsys/bronzeward#1730): where each line stands,
// what is said where the answer holds less, and that no secret and nothing withheld reaches the page.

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
const MACHINE = "mch_2";
const PLANTED = "SYNTH-PLANTED-SECRET-7f3a";
const machines = [
  { id: "mch_1", name: "alder", role: "controlplane" },
  { id: MACHINE, name: "birch", role: "worker" },
];
const side = (place: string, over: Record<string, unknown> = {}) => ({
  place, own: false, fragment: `${place}-texts`, revision: `frv_${place}`, document: "", pointer: "/machine/sysctls/a", ...over,
});
const own = (over: Record<string, unknown> = {}) => ({ place: "machine", own: true, revision: "ibr_1", document: "", pointer: "/machine/sysctls/a", ...over });
const line = (pointer: string, over: Record<string, unknown> = {}) => ({
  document: "", pointer, value: "110", decidedBy: "place", from: side("all", { pointer }), ...over,
});
const answer = (settings: object[], over: Record<string, unknown> = {}) => ({
  machine: machines[1], ownText: "read", ownTextNotRead: false, readable: true, reason: null, at: [], compared: true,
  settings, twoForms: [], refused: [], release: null, hostname: null, ...over,
});
const places = { place: "all", machines, withoutRole: [], ownTextNotRead: true, readable: true, reason: null, notRead: [], compared: false, settings: [], refused: [] };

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
const mount = async (body: object | undefined, revision = 56, notRead: object[] = []) => {
  served = {
    [`/clusters/${CL}`]: { id: CL, name: "orchard", endpoint: "https://192.0.2.10:6443", contract: "v1.14", talosClusterId: "tcid" },
    [`${AT}?place=all`]: { ...places, notRead },
  };
  if (body !== undefined) served[`${AT}?machine=${MACHINE}`] = body;
  await act(async () => void root.render(h(ReadsProvider, { value: reads }, h(ShellContext, { value: { roles: ["viewer"], offline: false, revision } as never }, view(AT, `machine=${MACHINE}`, () => {})))));
  await until(() => box.querySelector(".configuration") !== null || text().includes("the read failed") || text().includes("needs revision"), box);
};
const near = () => box.querySelector("section.near");
const sections = () => [...box.querySelectorAll<HTMLDetailsElement>("details.far")];
const section = (title: string) => sections().find((d) => d.querySelector("summary b")!.textContent === title)!;
const rowOf = (name: string, under: Element = box) => [...under.querySelectorAll("li.setting")].find((li) => li.querySelector(".setting-name")?.textContent === name)!;

describe("the page of one machine", () => {
  test("each line stands with the text that gives it: its own, then its role closed, then all machines closed", async () => {
    await mount(answer([
      line("/machine/sysctls/a", { value: "1", from: own(), beats: [side("role", { value: "2" })], same: [side("all", { value: "1" })] }),
      line("/machine/sysctls/b", { value: "3", from: side("role", { pointer: "/machine/sysctls/b" }) }),
      line("/machine/sysctls/c", { value: "4" }),
    ]));
    expect(box.querySelector("h2")!.textContent).toBe("Configuration of birch");
    expect(text()).toContain("worker, in cluster orchard.");
    expect(near()!.querySelector("h3")!.textContent).toBe("Only for birch");
    const a = rowOf("a", near()!);
    expect(a.querySelector(".from")!.textContent).toBe("its own settings; the same in all machines, fragment all-texts");
    expect(a.querySelector("s")!.textContent).toBe("2");
    expect(a.textContent).toContain("beats 2 of workers, fragment role-texts");
    expect(sections().map((d) => [d.querySelector("summary b")!.textContent, d.open])).toEqual([["From Workers", false], ["From All machines", false]]);
    expect(rowOf("b", section("From Workers"))).toBeDefined();
    expect(rowOf("c", section("From All machines"))).toBeDefined();
    expect(box.querySelector(".places a[aria-current='page']")!.textContent).toBe("birch");
    expect(box.querySelector(".places li.machine a")!.getAttribute("href")).toBe(`${AT}?machine=mch_1`);
    expect(asked.filter((p) => p.startsWith(AT))).toEqual([`${AT}?machine=${MACHINE}`, `${AT}?place=all`]);
  });

  test("a line that today's order or Talos decides is said above, on the line, and its section stands open", async () => {
    await mount(answer([
      line("/machine/sysctls/ordered", { decidedBy: "order" }),
      line("/machine/sysctls/joined", { value: "x", from: undefined, decidedBy: "together", sides: [side("role", { value: "y" })] }),
    ]));
    expect(text()).toContain("Decided by the order in which the texts are put together today, not by their place: v1alpha1 /machine/sysctls/ordered.");
    expect(text()).toContain("Put together by Talos, so no single text is named as the one that gives it: v1alpha1 /machine/sysctls/joined.");
    expect(sections().map((d) => d.open)).toEqual([true, true]);
    expect(rowOf("ordered").querySelector(".note")!.textContent).toBe("Decided by the order in which the texts are put together today, not by their place.");
    expect(rowOf("joined").querySelector(".value")!.textContent).toBe("x");
    expect(rowOf("joined").querySelector(".note")!.textContent).toBe("Put together by Talos, so no single text is named as the one that gives it.");
    expect(near()).toBeNull();
  });

  test("a short value keeps its runs of spaces, where it wins and where it is beaten", async () => {
    await mount(answer([line("/machine/sysctls/spaced", { value: "a  b", from: own({ value: "a  b" }), beats: [side("all", { value: "a b" })] })]));
    const row = rowOf("spaced");
    expect([row.querySelector(".value .exact")!.textContent, row.querySelector("s .exact")!.textContent]).toEqual(["a  b", "a b"]);
  });

  test("a removed setting, a value of several lines and a secret", async () => {
    const block = "|\n  first line\n  second line\n";
    await mount(answer([
      line("/machine/sysctls/gone", { value: undefined, deleted: true, from: own({ deleted: true }) }),
      line("/machine/sysctls/key", { value: PLANTED, secret: true, from: own({ value: PLANTED, secret: true }), beats: [side("all", { value: PLANTED, secret: true })] }),
      line("/machine/sysctls/long", { value: block, from: own({ value: block }) }),
    ]));
    expect(rowOf("gone").querySelector(".value")!.textContent).toBe("left out here");
    expect(rowOf("key").querySelector(".value")!.textContent).toBe("secret, kept in OpenBao");
    expect(rowOf("long").querySelector(".value pre")!.textContent).toBe(block);
    expect(box.innerHTML).not.toContain(PLANTED);
  });

  test("a caller who may not read its own settings: what the answer says and no hint of a winner", async () => {
    const at = { pointer: "/machine/sysctls/a" };
    await mount(answer([
      line("/machine/sysctls/a", { value: undefined, from: undefined, decidedBy: "withheld", sides: [own({ ...at, withheld: true }), side("all", { value: "7" })] }),
      line("/machine/sysctls/two", { value: undefined, from: undefined, decidedBy: "undecided", sides: [side("all", { value: "1" }), side("all", { fragment: "other", value: "2" })] }),
    ], { ownText: "keys", ownTextNotRead: true, readable: null, compared: false }));
    const a = rowOf("a", near()!);
    expect(a.querySelector(".value")!.textContent).toBe("not shown to you");
    expect([...a.querySelectorAll(".sides li")].map((li) => li.textContent)).toEqual(["its own settings", "all machines, fragment all-texts: 7"]);
    expect(a.querySelector("s")).toBeNull();
    expect(a.querySelector(".from")).toBeNull();
    expect(a.querySelector(".note")!.textContent).toBe("Texts that speak of it:");
    expect(section("From All machines").open).toBe(true);
    expect(rowOf("two").querySelector(".value")!.textContent).toBe("not decided here");
    expect(text()).toContain("You may not read this machine's own settings. Only those that the release with this machine's imported configuration shows are named below.");
    expect(text()).toContain("They can give more settings than are named below, and other values than the fragments give.");
    expect(text()).toContain("Not checked, since that needs its own settings: whether these texts give what the machine gets.");
  });

  test.each([
    ["hidden", "You may not read this machine's own settings: a warden hid them. None is named below."],
    ["not-shown", "You may not read this machine's own settings, and the release with this machine's imported configuration does not show which there are. None is named below."],
  ])("own settings %s: one sentence, and nothing names them", async (ownText, sentence) => {
    await mount(answer([line("/machine/sysctls/a")], { ownText, ownTextNotRead: true, readable: null }));
    expect(text()).toContain(sentence);
    expect(near()).toBeNull();
  });

  test.each([
    ["no-import-base", "no imported configuration is in use for it yet"],
    ["not-settings", "a text cannot be read as settings"],
    ["secret-not-text", "a text names a secret that is not plain text, so what it does is not known without its value"],
    ["not-composed", "its texts cannot be put together in this read"],
    ["differs", "read by place, its texts would give another configuration than today"],
  ])("a machine that cannot be read says why: %s", async (reason, words) => {
    await mount(answer([], { readable: false, reason, ownText: null, at: [{ document: "", pointer: "/machine/sysctls/a" }] }));
    expect(text()).toContain(`This machine cannot be read setting by setting: ${words}.`);
    expect(text()).toContain("This is about: v1alpha1 /machine/sysctls/a.");
    expect(text()).not.toContain("No setting is named.");
    expect(near()).toBeNull();
    expect(sections()).toEqual([]);
  });

  test("a machine that cannot be read names the texts the places answer names for it, and no other", async () => {
    const unread = (fragment: string, at: string) => ({ fragments: [{ fragment, revision: `frv_${fragment}`, layer: "override" }], machines: [at] });
    await mount(answer([], { readable: false, reason: "not-settings", ownText: null }), 56, [unread("legacy", MACHINE), unread("elsewhere", "mch_1")]);
    expect(text()).toContain("Not to be read: fragment legacy (layer override), at birch.");
    expect(text()).not.toContain("elsewhere");
  });

  test("where no setting is shown, nothing speaks of settings named below", async () => {
    await mount(answer([], { ownText: "not-shown", ownTextNotRead: true, readable: false, reason: "not-settings" }));
    expect(text()).toContain("None is named below.");
    expect(text()).not.toContain("They can give more settings than are named below");
  });

  test("two forms, what a publication refuses, a host name to be filled in, and the release", async () => {
    await mount(answer([], {
      twoForms: [{ old: "machine.sysctls", kind: "SysctlConfig", oldIn: [own()], newerIn: [side("role", { profile: "nodes" })] }],
      refused: [{ cause: "no-revision", fragment: "empty" }, { cause: "other-layer", fragment: "moved", layer: "override" }],
      hostname: "birch",
      release: { id: "rel_1", sameTexts: false },
    }));
    expect(text()).toContain("machine.sysctls stands in two forms: the old field, in its own settings, and the document SysctlConfig, in workers, fragment role-texts of profile nodes.");
    expect(text()).toContain("Not complete, and a publication would refuse it: fragment empty is selected and has no revision.");
    expect(text()).toContain("fragment moved does not stand in the layer that it is selected in, override.");
    expect(text()).toContain("These texts together give no host name. A release fills in the machine's name: birch.");
    expect(text()).toContain("No setting is named.");
    expect(box.querySelector("a[href='/releases/rel_1']")).not.toBeNull();
    expect(text()).toContain("What was last verified on the machine can differ from what is shown here.");
    expect(text()).not.toContain("rel_1");
  });

  test("the release with the same texts, none applied, and no role recorded", async () => {
    await mount(answer([], { release: { id: "rel_1", sameTexts: true } }));
    expect(text()).toContain("What was last verified on the machine was made from these texts.");
    act(() => root.unmount());
    root = createRoot(box);
    await mount(answer([line("/machine/sysctls/a", { from: side("role") })], { machine: { id: MACHINE, name: "birch", role: null } }));
    expect(text()).toContain("No release is applied to this machine yet.");
    expect(text()).toContain("no role recorded, in cluster orchard.");
    expect(section("From its role")).toBeDefined();
  });

  test("a server from before the places list still shows the machine; an older one is named in one sentence", async () => {
    await mount(answer([line("/machine/sysctls/a")]), 54);
    expect(rowOf("a")).toBeDefined();
    expect(box.querySelector(".places")).toBeNull();
    expect(asked.filter((p) => p.startsWith(AT))).toEqual([`${AT}?machine=${MACHINE}`]);
    act(() => root.unmount());
    root = createRoot(box);
    asked = [];
    await mount(answer([]), 53);
    expect(text()).toContain("This server serves API revision 53; reading a machine's configuration needs revision 54 or later.");
    expect(asked).toEqual([]);
  });

  test("a machine that is not read is the read's failure, not an empty one", async () => {
    await mount(undefined);
    expect(text()).toContain("the read failed");
    expect(text()).not.toContain("No setting is named.");
  });
});
