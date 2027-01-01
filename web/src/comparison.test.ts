// What each machine would get, on the page Changes (ginsys/bronzeward#1731, persistence-api.md §3.7 "The comparison").

// @vitest-environment happy-dom
import { readFileSync } from "node:fs";
import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { parse } from "yaml";
import type { Change } from "./changes.ts";
import { BLOCKED_WORDS, type Comparison, comparisonPath, DECIDED_BY_WORDS, REASON_WORDS } from "./comparison.ts";
import { WritesProvider } from "./forms.tsx";
import { ReadsProvider, type Reads } from "./list.tsx";
import { Client } from "./request.ts";
import { view } from "./resources.tsx";
import { ShellContext } from "./shell.tsx";
import { until } from "./test-until.ts";
import { Writes } from "./write.ts";

const CL = "cl_aaaa";
const LIST = `/clusters/${CL}/changes`;
const MACHINES = `/machines?cluster=${CL}`;
const SYNTHETIC = "SYNTH-VALUE-7d02";
const ANNA = `idn_${"a".repeat(26)}`;

const change = (id: string, over: Record<string, unknown> = {}): Change => ({
  id, place: "all", act: "set", document: "", pointer: "/machine/env/A", value: "150", author: ANNA, at: "2026-12-20T09:12:00Z", revision: 7, ...over,
}) as Change;
const mch = (id: string, name: string, role: string | null = "worker") => ({ id, name, role });

type Over = Record<string, unknown> & { changes?: unknown[] };
const answer = (id: string, over: Over = {}): Comparison => ({
  machine: { id, name: id.slice(4), role: "worker" },
  changes: [{ id: "chg_1", revision: 7, reaches: true }],
  release: { id: "rel_1", sameTexts: true },
  withheld: false, compared: true, settings: [], blocked: [], refused: [],
  ...over,
}) as unknown as Comparison;
const own = (value: string, over: object = {}) => ({ place: "machine", own: true, document: "", pointer: "/machine/env/A", value, ...over });
const fragment = (value: string, over: object = {}) => ({ place: "all", own: false, fragment: "platform", revision: "frv_1", document: "", pointer: "/machine/env/A", value, ...over });
const typed = (value: string, over: object = {}) => ({ place: "all", own: false, waiting: true, document: "", pointer: "/machine/env/A", value, ...over });
const is = (value: string, from: object, over: object = {}) => ({ value, decidedBy: "place", from, beats: [], same: [], sides: [], ...over });
const setting = (over: object) => ({ document: "", pointer: "/machine/env/A", changes: ["chg_1"], ...over });
const takes = setting({ stored: is("110", fragment("110")), would: is("150", typed("150"), { beats: [fragment("110")] }), changed: true });
const keeps = setting({ stored: is("60", own("60")), would: is("60", own("60"), { beats: [typed("150")] }), changed: false });

let served: Record<string, unknown>;
let asked: string[];
let answers: Response[];
let writes: Writes;
let client: Reads["client"];
let box: HTMLElement;
let root: Root;

const read = async (path: string) => {
  asked.push(path);
  if (path.startsWith("/principals?")) return { kind: "ok", data: { items: [] } };
  const a = served[path];
  if (typeof a === "function") return (a as () => unknown)();
  return path in served ? { kind: "ok", data: a } : { kind: "refused", status: 500, problem: null };
};
const reads: Omit<Reads, "client"> = {
  settle: (res, set) => (set(res as never), false),
  undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: (res) => `FAILED ${"status" in res ? res.status : res.kind}`,
};
const settle = async () => {
  for (let i = 0; i < 5; i++) await act(async () => void (await new Promise((r) => setTimeout(r, 10))));
};
const mount = async (revision = 62, again = 0) => {
  await act(async () => void root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles: ["viewer", "author"], offline: false, revision } as never }, h(ReadsProvider, { value: { ...reads, client, again } }, view(LIST, "", () => {}))))));
  await settle();
};
const serve = (items: Change[], machines: ReturnType<typeof mch>[], comparisons: Record<string, unknown> = {}) => {
  served = {
    [`/clusters/${CL}`]: { id: CL, name: "orchard", contract: "v1.14" },
    [LIST]: { items },
    [MACHINES]: { items: machines },
    ...Object.fromEntries(Object.entries(comparisons).map(([m, a]) => [comparisonPath(CL, m), a])),
  };
};

beforeEach(() => {
  (globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  [asked, answers] = [[], []];
  // One client for each test: the limit on requests is one for a client.
  client = { read } as unknown as Reads["client"];
  box =document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  const fetchMock = vi.fn(async (url: RequestInfo | URL) =>
    String(url).endsWith("/identity") ? new Response(`{"mode":"normal"}`, { headers: { "Content-Type": "application/json", "Bronzeward-Epoch": "e1" } }) : answers[0]!.clone());
  writes = new Writes(() => "p", async () => {});
  writes.client = new Client({ token: () => "SYNTH-token", fetch: fetchMock as unknown as typeof fetch });
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

const section = () => box.querySelector('section[aria-label="What each machine would get"]');
const words = () => section()?.textContent ?? "";
const entries = () => [...section()!.querySelectorAll("details.machine-gets")] as HTMLDetailsElement[];
const summaries = () => entries().map((d) => d.querySelector("summary")!.textContent);
const entry = (name: string) => entries().find((d) => d.querySelector("summary b")!.textContent === name)!;
const comparisons = () => asked.filter((p) => p.includes("/comparison?"));
const press = async (el: Element) => {
  await act(async () => void (el as HTMLElement).click());
  await settle();
};
const one = async (a: Comparison, items = [change("chg_1")]) => {
  serve(items, [mch("mch_w1", "w1")], { mch_w1: a });
  await mount();
  if (!entry("w1").open) await press(entry("w1").querySelector("summary")!);
  return entry("w1").textContent!;
};

const warning = (message: string) => ({ kind: "eviction-limits", message });

describe("warnings", () => {
  test("the server's sentence is shown, and the machine's line counts it", async () => {
    const t = await one(answer("mch_w1", { settings: [takes], warnings: [warning("A limit is off.")] }));
    expect(summaries()).toEqual(["w1 1 setting changes · 1 warning"]);
    expect(t).toContain("Warning: A limit is off.");
  });

  test("the warning about a machine's address is read whole", async () => {
    const said = "No card that leads out of the machine gets an address of its own from these settings. " +
      "Talos asks for one by itself only on cards that the settings do not name.";
    const t = await one(answer("mch_w1", { warnings: [{ kind: "no-address", message: said }] }));
    expect(t).toContain(`Warning: ${said}`);
  });

  test("a long sentence is shown whole, so that what to do stays", async () => {
    const t = await one(answer("mch_w1", { warnings: [warning(`Cards ${"eth0, ".repeat(300)}eth1. Take one away.`)] }));
    expect(t).toContain("eth1. Take one away.");
  });

  test("two are counted, also where no change reaches the machine", async () => {
    await one(answer("mch_w1", { changes: [{ id: "chg_1", revision: 7, reaches: false }], warnings: [warning("a."), warning("b.")] }));
    expect(summaries()).toEqual(["w1 No waiting change reaches it · 2 warnings"]);
  });

  test("a machine with a warning opens by itself", async () => {
    serve([change("chg_1")], [mch("mch_w1", "w1")], { mch_w1: answer("mch_w1", { warnings: [warning("a.")] }) });
    await mount();
    expect(entry("w1").open).toBe(true);
  });

  test("none, and nothing is said of them", async () => {
    const t = await one(answer("mch_w1", { warnings: [] }));
    expect(summaries()).toEqual(["w1 Nothing changes"]);
    expect(t).not.toContain("Warning");
  });
});

describe("one machine", () => {
  test("a setting that changes shows today's value and its source, the new one and what it beats", async () => {
    const t = await one(answer("mch_w1", { settings: [takes] }));
    expect(summaries()).toEqual(["w1 1 setting changes"]);
    expect(t).toContain("Today: 110");
    expect(t).toContain("all machines, fragment platform");
    expect(t).toContain("With the changes: 150");
    expect(t).toContain("a change that waits at All machines");
    expect(entry("w1").querySelector("s")!.textContent).toBe("110");
  });

  test("a change that a narrower setting wins over says the setting stays and that the machine keeps its own", async () => {
    const t = await one(answer("mch_w1", { settings: [keeps] }));
    expect(summaries()).toEqual(["w1 Nothing changes"]);
    expect(t).toContain("Stays: 60");
    expect(t).toContain("its own settings");
    expect(t).toContain("This machine keeps its own.");
    expect(entry("w1").querySelector("s")!.textContent).toBe("150");
    expect(t).not.toContain("With the changes:");
  });

  test("a setting that is left out reads so, and one that no text would give reads not set", async () => {
    const t = await one(answer("mch_w1", { settings: [
      setting({ stored: is("110", fragment("110")), would: { deleted: true, decidedBy: "place", from: typed("", { value: undefined, deleted: true }) }, changed: true }),
      setting({ pointer: "/machine/env/B", stored: is("x", own("x")), changed: true }),
    ] }));
    expect(t).toContain("With the changes: left out here");
    expect(t).toContain("With the changes: not set");
    expect(summaries()).toEqual(["w1 2 settings change"]);
  });

  // The server calls such a row unchanged: nothing, a delete and an empty list or block are the same to it, not to the
  // person who reads them. No value at a block says only that no text speaks at that place: its settings can be set.
  const leftOut = { deleted: true, decidedBy: "place" as const, from: typed("", { value: undefined, deleted: true }) };
  test.each([
    ["leaves out where no text speaks", { would: leftOut }, ["With the changes: left out here"], ["Today:"]],
    ["writes empty where no text speaks", { would: is("{}", typed("{}")) }, ["With the changes: {}"], ["Today:"]],
    ["no longer leaves out", { stored: leftOut }, ["Today: left out here", "With the changes: no longer left out"], []],
    ["no longer writes empty", { stored: is("{}", own("{}")) }, ["Today: {}", "With the changes: no longer written here"], []],
    ["leaves nothing on either side", {}, ["touches it."], ["Today:", "With the changes:"]],
  ])("a row that is unchanged to the server and %s says neither that it stays nor that it is not set", async (_, over, has, hasNot) => {
    const t = await one(answer("mch_w1", { settings: [setting({ ...over, changed: false })] }));
    for (const s of has) expect(t).toContain(s);
    for (const s of [...hasNot, "Stays:", "not set"]) expect(t).not.toContain(s);
  });

  test("an empty block that becomes an empty list is shown on both sides", async () => {
    const t = await one(answer("mch_w1", { settings: [setting({ stored: is("{}", own("{}")), would: is("[]", typed("[]")), changed: false })] }));
    expect(t).toContain("Today: {}");
    expect(t).toContain("With the changes: []");
    expect(t).not.toContain("Stays:");
  });

  test("the same value from another text is shown on both sides", async () => {
    const t = await one(answer("mch_w1", { settings: [setting({ stored: is("60", own("60")), would: is("60", fragment("60")), changed: false })] }));
    expect(t).toContain("Today: 60its own settings");
    expect(t).toContain("With the changes: 60all machines, fragment platform");
    expect(t).not.toContain("Stays:");
  });

  test("a refusal on a machine that no change reaches is told in its line and opens it", async () => {
    serve([change("chg_1", { place: "worker" })], [mch("mch_w1", "w1", "controlplane")], { mch_w1: answer("mch_w1", { machine: { id: "mch_w1", name: "w1", role: "controlplane" }, changes: [], refused: [{ cause: "no-revision", fragment: "gpu" }] }) });
    await mount();
    expect(summaries()).toEqual(["w1 No waiting change reaches it. Cannot be saved: a publication would refuse a fragment or profile"]);
    expect(entry("w1").open).toBe(true);
  });

  test.each([
    ["a fragment for this machine", { place: "machine" }],
    ["Workers", { place: "role", own: true }],
    ["a waiting change for this machine", { place: "machine", own: true, waiting: true }],
  ])("a value that %s gives is not called the machine's own", async (_, from) => {
    const t = await one(answer("mch_w1", { settings: [setting({ stored: is("60", { ...fragment("60"), ...from }), would: is("60", { ...fragment("60"), ...from }, { beats: [typed("150")] }), changed: false })] }));
    expect(t).toContain("Stays: 60");
    expect(t).not.toContain("This machine keeps its own.");
  });

  test("with the changes, texts that read otherwise are not said to differ from today", async () => {
    const t = await one(answer("mch_w1", { compared: false, reason: "differs", unreadable: "changes" }));
    expect(t).toContain("Not compared: with the waiting changes, the texts put together do not give the values they say");
    expect(t).not.toContain("than today");
  });

  test("texts too large to compare say what a person does about it", async () => {
    expect(await one(answer("mch_w1", { compared: false, reason: "too-large", unreadable: "changes" }))).toContain("the texts are too large to compare: undo some of the waiting changes");
  });

  test.each([
    [keeps, "w1 The changes that reach it change nothing. Its role is not recorded"],
    [takes, "w1 1 setting changes. Its role is not recorded"],
  ])("with no recorded role and a role's change waiting, the line says that the role is not recorded", async (s, line) => {
    await one(answer("mch_w1", { machine: { id: "mch_w1", name: "w1", role: null }, settings: [s], changes: [{ id: "chg_1", revision: 7, reaches: true }, { id: "chg_2", revision: 7, reaches: false }] }), [change("chg_1"), change("chg_2", { place: "worker" })]);
    expect(summaries()).toEqual([line]);
  });

  test.each([
    [{}, ""],
    [{ compared: false, reason: "no-import-base", unreadable: "stored" }, `. Not compared: ${REASON_WORDS["no-import-base"]}`],
  ])("a machine with no recorded role that nothing reaches says so, and why it is not compared: %j", async (over, more) => {
    await one(answer("mch_w1", { machine: { id: "mch_w1", name: "w1", role: null }, changes: [{ id: "chg_1", revision: 7, reaches: false }], ...over }), [change("chg_1", { place: "worker" })]);
    expect(summaries()).toEqual([`w1 No waiting change reaches it. Its role is not recorded${more}`]);
  });

  test("a change that was read twice between two pages does not make the answer outdated", async () => {
    await one(answer("mch_w1", { settings: [takes], changes: [{ id: "chg_1", revision: 8, reaches: true }] }), [change("chg_1"), change("chg_1", { revision: 8 })]);
    expect(summaries()).toEqual(["w1 1 setting changes"]);
  });

  test("only the settings that a change touches or changes are listed", async () => {
    const t = await one(answer("mch_w1", { settings: [takes, setting({ pointer: "/machine/env/UNTOUCHED", stored: is("1", own("1")), would: is("1", own("1")), changed: false, changes: [] })] }));
    expect(t).not.toContain("UNTOUCHED");
  });

  test.each([
    ["stored secret", setting({ stored: { secret: true, decidedBy: "place", from: own("", { value: undefined, secret: true }) }, would: is("150", typed("150")), changed: true })],
    ["new secret", setting({ stored: is("110", fragment("110")), would: { secret: true, decidedBy: "place" }, changed: true })],
  ])("a %s is said to be a secret and shows no value of its own", async (_, s) => {
    expect(await one(answer("mch_w1", { settings: [s] }))).toContain("secret, kept in OpenBao");
  });

  test.each(Object.keys(REASON_WORDS))("not compared for %s says why and never that nothing changes", async (reason) => {
    const t = await one(answer("mch_w1", { compared: false, reason, unreadable: "stored" }));
    expect(t).toContain(`Not compared: ${(REASON_WORDS as Record<string, string>)[reason]}`);
    expect(t).not.toContain("Nothing changes");
  });

  test("not compared on the side with the changes says so", async () => {
    expect(await one(answer("mch_w1", { compared: false, reason: "not-settings", unreadable: "changes" }))).toContain("Not compared: with the waiting changes, a text cannot be read as settings");
  });

  test("under today's order the settings and the changes are named, without a new value", async () => {
    const t = await one(answer("mch_w1", { compared: false, reason: "todays-order", settings: [setting({ stored: is("110", fragment("110"), { decidedBy: "order" }) })] }));
    expect(t).toContain("env A");
    expect(t).toContain("Today: 110");
    expect(t).toContain("Decided by the order in which the texts are put together today, not by their place.");
    expect(t).toContain("A change at All machines touches it.");
    expect(t).toContain("a setting that a change touches");
    expect(t).not.toContain("With the changes:");
  });

  const UNSHOWN = "Bronzeward cannot show what changes on this machine, because it cannot compare it with today. This is what the machine gets with the changes:";
  const unread = (settings: object[]) => one(answer("mch_w1", { compared: false, reason: "differs", unreadable: "stored", settings }));
  const untouched = (name: string) => setting({ pointer: `/machine/env/${name}`, changes: [], would: is("stays", fragment("stays")) });
  const folded = () => entry("w1").querySelector<HTMLDetailsElement>(".machine-said > details")!;

  test("where the stored texts cannot be read, what a change touches is listed and the rest of the result is folded", async () => {
    const t = await unread([untouched("FIRST"), setting({ would: is("150", typed("150")) }), untouched("LAST")]);
    expect(t).toContain(UNSHOWN);
    const open = entry("w1").querySelector(".machine-said > ul")!.textContent;
    expect(open).toContain("env A150");
    expect(open).not.toContain("env FIRST");
    expect(folded().open).toBe(false);
    expect(folded().querySelector("summary")!.textContent).toBe("The other 2 settings");
    expect(folded().textContent).toContain("env FIRSTstays");
    expect(folded().textContent).toContain("env LASTstays");
    expect(t).not.toContain("With the changes:");
    expect(t).not.toContain("Today");
  });

  test("a setting that a change touches and that the result holds no value for says so", async () => {
    await unread([untouched("FIRST"), setting({})]);
    expect(entry("w1").querySelector(".machine-said > ul")!.textContent).toContain("env ANothing is written here.");
  });

  test("a block with a setting inside it that the result holds says nothing of itself", async () => {
    await unread([setting({ pointer: "/machine/env" }), setting({ would: is("v", typed("v")) })]);
    const listed = entry("w1").querySelector(".machine-said > ul")!.textContent!;
    expect(listed).toContain("A change at All machines touches it.");
    expect(listed).not.toContain("Nothing is written here.");
  });

  test("where no change touches a setting of such a result, the fold alone stands", async () => {
    await unread([untouched("FIRST")]);
    expect(entry("w1").querySelector(".machine-said > ul")).toBeNull();
    expect(folded().querySelector("summary")!.textContent).toBe("The other setting");
  });

  test("a setting that today's order goes on deciding shows the value that stays and the typed one that does not win", async () => {
    const stored = is("110", fragment("110"), { decidedBy: "order" });
    const t = await one(answer("mch_w1", { settings: [setting({ stored, would: { ...stored, beats: [typed("150")] }, changed: false })] }));
    expect(t).toContain("Decided by the order in which the texts are put together today, not by their place.");
    expect(t).toContain("150");
    expect(t).not.toContain("Not compared");
  });

  test("a person who may not read the settings is told so and gets the names, no value", async () => {
    const t = await one(answer("mch_w1", { withheld: true, compared: undefined, settings: [setting({})] }));
    expect(summaries()).toEqual(["w1 Not compared for you"]);
    expect(t).toContain("env A");
    expect(t).toContain("A change at All machines touches it.");
    expect(t).not.toContain("Nothing changes");
  });

  test("a machine without a recorded role says what does not reach it", async () => {
    const t = await one(answer("mch_w1", { machine: { id: "mch_w1", name: "w1", role: null }, changes: [{ id: "chg_1", revision: 7, reaches: false }] }), [change("chg_1", { place: "worker" })]);
    expect(summaries()).toEqual(["w1 No waiting change reaches it. Its role is not recorded"]);
    expect(t).toContain("This machine's role is not recorded: changes at Control planes and Workers do not reach it.");
  });

  const unfit = { kind: "does-not-fit", message: "/machine/env/A: this change does not fit what the cluster holds now.", settings: [{ document: "", pointer: "/machine/env/A" }] };

  test("blocked by a change that is named says it once, with the setting and the place, and where to undo it", async () => {
    const t = await one(answer("mch_w1", { blocked: [{ ...unfit, change: "chg_1" }] }));
    expect(summaries()).toEqual(["w1 Cannot be saved: a change does not fit what the cluster holds now"]);
    expect(t).toContain("Cannot be saved: a change does not fit what the cluster holds now: machine.env A, All machines. Undo it in the list above.");
    expect(t).not.toContain("/machine/env/A");
    expect(t).not.toContain("At:");
  });

  test("where the server gives its own reason for a named change, the reason stands below the sentence", async () => {
    const message = "/machine/env/A: /machine/env holds a value or a list, so nothing stands inside it";
    const t = await one(answer("mch_w1", { blocked: [{ ...unfit, message, change: "chg_1" }] }));
    expect(t).toContain(`Undo it in the list above.${message}`);
    expect(t).not.toContain("At:");
  });

  test.each([
    ["no change is named", unfit, "a change does not fit what the cluster holds now"],
    ["the kind is another, though the change is named", { ...unfit, kind: "place", change: "chg_1" }, BLOCKED_WORDS.place],
  ])("blocked where %s keeps the server's message and the settings", async (_, blocked, why) => {
    const t = await one(answer("mch_w1", { blocked: [blocked] }));
    expect(t).toContain(`Cannot be saved: ${why}. /machine/env/A: this change does not fit`);
    expect(t).toContain("At: machine.env A.");
    expect(t).not.toContain("Undo it in the list above.");
  });

  test("a refused fragment is named", async () => {
    const t = await one(answer("mch_w1", { refused: [{ cause: "no-revision", fragment: "gpu" }] }));
    expect(summaries()).toEqual(["w1 Cannot be saved: a publication would refuse a fragment or profile"]);
    expect(t).toContain("fragment gpu is selected and has no revision");
  });

  test.each([
    [{ id: "rel_1", sameTexts: true }, "What was last verified on the machine was made from these texts."],
    [{ id: "rel_1", sameTexts: false }, "What was last verified on the machine can differ from what is shown here."],
    [null, "No release is applied to this machine yet."],
  ])("the release %j is said", async (release, said) => {
    expect(await one(answer("mch_w1", { release }))).toContain(said);
  });

  test("the section says what today means and what is not in it", async () => {
    await one(answer("mch_w1"));
    expect(words()).toContain("“Today” is what the published texts give. A machine can still run an older release. Changes made on the machine outside Bronzeward are not in this.");
  });

  test("no value reaches an address, a title, an identifier or the browser's storage", async () => {
    await one(answer("mch_w1", { settings: [setting({ stored: is(SYNTHETIC, own(SYNTHETIC)), would: is(SYNTHETIC, own(SYNTHETIC), { beats: [typed(SYNTHETIC)] }), changed: false })] }));
    const attributes = [...box.querySelectorAll("*")].flatMap((e) => [...e.attributes].map((a) => a.value));
    expect([...asked, ...attributes, location.href, JSON.stringify([localStorage, sessionStorage])].join(" ")).not.toContain(SYNTHETIC);
  });
});

describe("many machines", () => {
  const workers = [mch("mch_w2", "w2"), mch("mch_w10", "w10"), mch("mch_w1", "w1")];
  const same = (id: string) => answer(id, { settings: [keeps] });
  const news = (id: string) => answer(id, { settings: [takes] });

  test("every machine is asked, stands by name, and the first that a change does something to is open", async () => {
    serve([change("chg_1")], workers, { mch_w1: same("mch_w1"), mch_w2: news("mch_w2"), mch_w10: news("mch_w10") });
    await mount();
    expect(summaries()).toEqual(["w1 Nothing changes", "w2 1 setting changes", "w10 1 setting changes"]);
    expect(entries().map((d) => d.open)).toEqual([false, true, false]);
    expect(comparisons()).toHaveLength(3);
  });

  test("nothing opens before every machine above it is answered, and never after the person opened one", async () => {
    let give!: (r: unknown) => void;
    serve([change("chg_1")], workers, { mch_w2: news("mch_w2"), mch_w10: news("mch_w10") });
    served[comparisonPath(CL, "mch_w1")] = () => new Promise((r) => void (give = r));
    await mount();
    expect(summaries()[0]).toBe("w1 Reading...");
    expect(entries().map((d) => d.open)).toEqual([false, false, false]);
    await press(entry("w10").querySelector("summary")!);
    await act(async () => give({ kind: "ok", data: same("mch_w1") }));
    await settle();
    expect(entries().map((d) => d.open)).toEqual([false, false, true]);
  });

  const withheld = (id: string) => answer(id, { withheld: true, compared: undefined, settings: [setting({})] });

  test("a machine whose effect is not known does not open before one that a change does something to", async () => {
    serve([change("chg_1")], workers, { mch_w1: withheld("mch_w1"), mch_w2: news("mch_w2"), mch_w10: news("mch_w10") });
    await mount();
    expect(entries().map((d) => d.open)).toEqual([false, true, false]);
  });

  test("where no machine is known to change, the first that is not compared opens", async () => {
    serve([change("chg_1")], workers, { mch_w1: same("mch_w1"), mch_w2: withheld("mch_w2"), mch_w10: withheld("mch_w10") });
    await mount();
    expect(entries().map((d) => d.open)).toEqual([false, true, false]);
  });

  const faulted = (id: string) => answer(id, { settings: [keeps], refused: [{ cause: "no-revision", fragment: "gpu" }] });
  test.each([
    ["a changed setting stands below it", news("mch_w2"), [false, true, false]],
    ["no other machine has anything", same("mch_w2"), [true, false, false]],
  ])("a machine that only a publication would refuse opens only where %s is not so", async (_, second, open) => {
    serve([change("chg_1")], workers, { mch_w1: faulted("mch_w1"), mch_w2: second, mch_w10: same("mch_w10") });
    await mount();
    expect(entries().map((d) => d.open)).toEqual(open);
  });

  test("a machine opened again while it is read is read once more, and only the last answer is shown", async () => {
    serve([change("chg_1")], workers, { mch_w1: news("mch_w1"), mch_w2: news("mch_w2"), mch_w10: news("mch_w10") });
    await mount();
    const give: ((r: unknown) => void)[] = [];
    served[comparisonPath(CL, "mch_w2")] = () => new Promise((r) => void give.push(r));
    const toggle = () => press(entry("w2").querySelector("summary")!);
    await toggle();
    await toggle();
    await toggle();
    expect(give).toHaveLength(2);
    const says = (value: string) => ({ kind: "ok", data: answer("mch_w2", { settings: [setting({ stored: is("110", fragment("110")), would: is(value, typed(value)), changed: true })] }) });
    await act(async () => give[1]!(says("170")));
    await act(async () => give[0]!(says("160")));
    await settle();
    expect(entry("w2").textContent).toContain("With the changes: 170");
  });

  test("a machine is read again each time it is opened, the one that opened by itself not twice", async () => {
    serve([change("chg_1")], workers, { mch_w1: news("mch_w1"), mch_w2: news("mch_w2"), mch_w10: news("mch_w10") });
    await mount();
    expect(comparisons()).toHaveLength(3);
    const toggle = (name: string) => press(entry(name).querySelector("summary")!);
    await toggle("w2");
    expect(comparisons()).toHaveLength(4);
    await toggle("w1");
    served[comparisonPath(CL, "mch_w1")] = answer("mch_w1", { settings: [setting({ stored: is("110", fragment("110")), would: is("170", typed("170")), changed: true })] });
    await toggle("w1");
    expect(comparisons()).toHaveLength(5);
    expect(entry("w1").textContent).toContain("With the changes: 170");
  });

  test("changes for single machines ask those machines only and say that no other is shown", async () => {
    serve([change("chg_1", { place: "machine", machine: "mch_w2" })], workers, { mch_w2: news("mch_w2") });
    await mount();
    expect(comparisons()).toEqual([comparisonPath(CL, "mch_w2")]);
    expect(summaries()).toEqual(["w2 1 setting changes"]);
    expect(words()).toContain("Only the machines that a change above names are shown.");
    expect(words()).not.toContain("keep what");
  });

  test("a change at a role asks every machine, and one outside it says no change reaches it", async () => {
    serve([change("chg_1", { place: "controlplane" })], [mch("mch_w1", "w1")], { mch_w1: answer("mch_w1", { changes: [] }) });
    await mount();
    expect(summaries()).toEqual(["w1 No waiting change reaches it."]);
    expect(words()).not.toContain("Only the machines");
  });

  test("a request that fails says so beside the ones that answered", async () => {
    serve([change("chg_1")], workers, { mch_w2: news("mch_w2"), mch_w10: news("mch_w10") });
    await mount();
    expect(summaries()).toEqual(["w1 Could not be read.", "w2 1 setting changes", "w10 1 setting changes"]);
    expect(words()).not.toContain("Nothing changes");
    expect(entries().map((d) => d.open)).toEqual([false, true, false]);
  });
});

describe("when the list moves", () => {
  const two = [change("chg_1"), change("chg_2", { pointer: "/machine/env/B" })];
  const both = [{ id: "chg_1", revision: 7, reaches: true }, { id: "chg_2", revision: 7, reaches: true }];

  test("after an Undo the machines are read again and the open one stays open", async () => {
    serve(two, [mch("mch_w1", "w1")], { mch_w1: answer("mch_w1", { changes: both, settings: [takes] }) });
    await mount();
    expect(entry("w1").open).toBe(true);
    served[LIST] = { items: [two[1]] };
    served[comparisonPath(CL, "mch_w1")] = answer("mch_w1", { changes: [both[1]] });
    answers = [new Response(null, { status: 204, headers: { "Bronzeward-Epoch": "e1" } })];
    await press(box.querySelector("button[data-undo]")!);
    await until(() => summaries()[0] === "w1 Nothing changes", box);
    expect(entry("w1").open).toBe(true);
    expect(comparisons().length).toBeGreaterThanOrEqual(2);
  });

  test("after an Undo an answer of the list before is not shown while the new one is read", async () => {
    serve(two, [mch("mch_w1", "w1")], { mch_w1: answer("mch_w1", { changes: both, settings: [takes] }) });
    await mount();
    served[LIST] = { items: [two[1]] };
    served[comparisonPath(CL, "mch_w1")] = () => new Promise(() => {});
    answers = [new Response(null, { status: 204, headers: { "Bronzeward-Epoch": "e1" } })];
    await press(box.querySelector("button[data-undo]")!);
    await until(() => summaries()[0] === "w1 Reading...", box);
    expect(words()).not.toContain("With the changes:");
    expect(entry("w1").open).toBe(true);
  });

  test("when the page reads again, an answer of before is not shown while the new one is read", async () => {
    serve(two, [mch("mch_w1", "w1")], { mch_w1: answer("mch_w1", { changes: both, settings: [takes] }) });
    await mount();
    served[comparisonPath(CL, "mch_w1")] = () => new Promise(() => {});
    await mount(62, 1);
    expect(summaries()).toEqual(["w1 Reading..."]);
    expect(words()).not.toContain("With the changes:");
  });

  test.each([
    ["without an answer", { kind: "transport" }],
    ["for recovery mode", { kind: "refused", status: 409, problem: { type: "urn:bronzeward:problem:recovery-mode-active" } }],
  ])("an earlier read of a machine that ends %s does not reach the shell after a later one was asked", async (_, late) => {
    // The shell takes what a read says about the connection and the start mode only while the read is live.
    const taken: string[] = [];
    const spy = vi.spyOn(reads, "settle").mockImplementation(((res: { kind: string }, set: (r: unknown) => void, live: () => boolean) => {
      if (live()) (taken.push(res.kind), set(res));
      return false;
    }) as never);
    const wire: ((r: unknown) => void)[] = [];
    serve(two, [mch("mch_w1", "w1")]);
    served[comparisonPath(CL, "mch_w1")] = () => new Promise((r) => void wire.push(r));
    await mount();
    await press(entry("w1").querySelector("summary")!);
    await act(async () => wire[1]!({ kind: "ok", data: answer("mch_w1") }));
    await act(async () => wire[0]!(late));
    await settle();
    spy.mockRestore();
    expect(taken).toContain("ok");
    expect(taken).not.toContain(late.kind);
  });

  const moved = async () => {
    serve(two, [mch("mch_w1", "w1")], { mch_w1: answer("mch_w1", { changes: [] }) });
    await mount();
  };
  const readAgain = () => press([...box.querySelectorAll("button")].find((b) => b.textContent === "Read again")!);

  test("a machine added meanwhile, with a waiting change of its own, gets its line after Read again", async () => {
    await moved();
    const own = change("chg_3", { place: "machine", machine: "mch_w2" });
    served[LIST] = { items: [...two, own] };
    served[MACHINES] = { items: [mch("mch_w1", "w1"), mch("mch_w2", "w2")] };
    served[comparisonPath(CL, "mch_w2")] = answer("mch_w2", { changes: [...both, { id: "chg_3", revision: own.revision, reaches: true }] });
    await readAgain();
    expect(summaries().map((s) => s.split(" ")[0])).toEqual(["w1", "w2"]);
    expect(summaries()[1]).not.toContain("moved");
  });

  test("the table and the comparisons stay up when the machines cannot be read again", async () => {
    await moved();
    served[MACHINES] = () => ({ kind: "refused", status: 500, problem: null });
    await readAgain();
    expect(box.querySelectorAll("button[data-undo]")).toHaveLength(2);
    expect(summaries().map((s) => s.split(" ")[0])).toEqual(["w1"]);
    expect(box.textContent).toContain("FAILED 500");
  });

  test("a machine says when its answer came, also when it is opened later, and a new time once it is read again", async () => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(new Date("2026-12-20T12:00:00"));
    let first!: (r: unknown) => void;
    serve(two, [mch("mch_w1", "w1"), mch("mch_w2", "w2")], { mch_w2: answer("mch_w2", { changes: both, settings: [takes] }) });
    served[comparisonPath(CL, "mch_w1")] = () => new Promise((r) => (first = r));
    await mount();
    vi.setSystemTime(new Date("2026-12-20T12:02:00"));
    await act(async () => first({ kind: "ok", data: answer("mch_w1", { changes: both }) }));
    await settle();
    expect(entry("w2").open).toBe(true);
    expect(entry("w2").textContent).toContain("12:00");
    expect(entry("w2").textContent).not.toContain("12:02");
    await press(entry("w2").querySelector("summary")!);
    served[comparisonPath(CL, "mch_w2")] = answer("mch_w2", { changes: both, settings: [takes] });
    await press(entry("w2").querySelector("summary")!);
    vi.useRealTimers();
    expect(entry("w2").textContent).toContain("12:02");
    expect(entry("w2").textContent).not.toContain("12:00");
  });

  test("a machine that a person opened does not reach the shell once the page is gone", async () => {
    const taken: string[] = [];
    const spy = vi.spyOn(reads, "settle").mockImplementation(((res: { kind: string }, set: (r: unknown) => void, live: () => boolean) => {
      if (live()) (taken.push(res.kind), set(res));
      return false;
    }) as never);
    const wire: ((r: unknown) => void)[] = [];
    serve(two, [mch("mch_w1", "w1")]);
    served[comparisonPath(CL, "mch_w1")] = () => new Promise((r) => void wire.push(r));
    await mount();
    await press(entry("w1").querySelector("summary")!);
    await act(async () => root.unmount());
    await act(async () => wire[1]!({ kind: "transport" }));
    await settle();
    spy.mockRestore();
    expect(wire).toHaveLength(2);
    expect(taken).not.toContain("transport");
  });

  const refused = setting({ pointer: "/machine/env/B", stored: is("110", fragment("110")), would: { decidedBy: "undecided", sides: [] }, changed: true });
  const blocked = (over: object = {}) => [{ kind: "place", message: "SYNTH refused", settings: [{ document: "", pointer: "/machine/env/B" }], ...over }];

  test.each([
    ["alone", [refused], "w1 Cannot be saved: the rules of places do not allow it"],
    ["beside one that moves", [takes, refused], "w1 1 setting changes. Cannot be saved: the rules of places do not allow it"],
  ])("a setting that the place rules refuse, %s, is not counted as one that changes", async (_, settings, line) => {
    await one(answer("mch_w1", { settings, blocked: blocked() }));
    expect(summaries()).toEqual([line]);
    expect(words()).toContain("env B");
  });

  test("a refused setting whose refusal names no change says where the changes that touch it are", async () => {
    expect(await one(answer("mch_w1", { settings: [refused], blocked: blocked() }))).toContain("A change at All machines touches it.");
  });

  test("a refused setting whose refusal names the change says it once", async () => {
    const t = await one(answer("mch_w1", { settings: [refused], blocked: blocked({ change: "chg_1" }) }));
    expect(t).toContain("To undo it:");
    expect(t).not.toContain("touches it.");
  });

  test("the list reads four machines at a time, and a machine that a person opens is asked at once", async () => {
    const six = [1, 2, 3, 4, 5, 6].map((n) => mch(`mch_w${n}`, `w${n}`));
    serve(two, six);
    for (const m of six) served[comparisonPath(CL, m.id)] = () => new Promise(() => {});
    await mount();
    expect(comparisons()).toHaveLength(4);
    await press(entry("w5").querySelector("summary")!);
    expect(comparisons().at(-1)).toBe(comparisonPath(CL, "mch_w5"));
    expect(comparisons()).toHaveLength(5);
  });

  test.each([
    ["another person added",[...both, { id: "chg_3", revision: 1, reaches: true }]],
    ["another person rewrote", [both[0], { id: "chg_2", revision: 9, reaches: true }]],
    ["another person undid", [both[0]]],
  ])("an answer with a change %s shows no line and offers to read again", async (_, changes) => {
    serve(two, [mch("mch_w1", "w1")], { mch_w1: answer("mch_w1", { changes, settings: [takes] }) });
    await mount();
    expect(summaries()).toEqual(["w1 The changes that wait moved since this list was read."]);
    expect(words()).not.toContain("With the changes:");
    served[comparisonPath(CL, "mch_w1")] = answer("mch_w1", { changes: both, settings: [takes] });
    await press([...section()!.querySelectorAll("button")].find((b) => b.textContent === "Read again")!);
    await until(() => summaries()[0] === "w1 1 setting changes", box);
  });
});

describe("when there is nothing to ask", () => {
  test("no change waits: no section and no request", async () => {
    serve([], [mch("mch_w1", "w1")]);
    await mount();
    expect(section()).toBeNull();
    expect(comparisons()).toEqual([]);
  });

  test("a server below revision 62 is named and nothing is asked", async () => {
    serve([change("chg_1")], [mch("mch_w1", "w1")]);
    await mount(61);
    expect(box.textContent).toContain("This server serves API revision 61; comparing needs revision 62.");
    expect(comparisons()).toEqual([]);
  });
});

describe("the server's words", () => {
  type Schema = { enum?: string[]; type?: string; properties?: Record<string, Schema>; items?: Schema };
  const spec = parse(readFileSync(`${import.meta.dirname}/../../api/openapi.yaml`, "utf8")) as { components: { schemas: Record<string, Schema> } };
  const { Comparison: comparison, ComparisonValue: value } = spec.components.schemas;

  test.each([
    ["reason", comparison?.properties?.["reason"]?.enum, REASON_WORDS],
    ["kind", comparison?.properties?.["blocked"]?.items?.properties?.["kind"]?.enum, BLOCKED_WORDS],
    ["decidedBy", value?.properties?.["decidedBy"]?.enum, DECIDED_BY_WORDS],
  ] as const)("every %s of the description has its words", (_, values, has) => {
    expect(values?.length).toBeGreaterThan(1);
    expect([...values!].sort()).toEqual(Object.keys(has).sort());
  });
});
