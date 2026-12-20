// @vitest-environment happy-dom
// The Write a rule page (ginsys/bronzeward#1318, operator experience §5.10 "Writing a rule", W12): what is chosen at
// first, what is offered, when the press is off and why, the sentence above it, and exactly what one press sends.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { Client } from "./request.ts";
import { view } from "./resources.tsx";
import { RuleNew } from "./rule-new.tsx";
import { ruleNewId } from "./rule-paths.ts";
import { ShellContext, type Role } from "./shell.tsx";
import type { StartMode } from "./recovery.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const id = (prefix: string, c: string) => `${prefix}_${c.repeat(25)}a`;
const CL = id("cl", "c");
const W1 = id("mch", "m"), W2 = id("mch", "n"), CP = id("mch", "o"), NEW = id("mch", "q");
const OLD = id("rel", "o"), REL = id("rel", "s"), OTHER = id("rel", "t");
const PRF = id("prv", "p"), NTP = id("frv", "f"), LAB = id("frv", "g"), SYS = id("frv", "h");
const A1 = id("asr", "a"), A2 = id("asr", "b"), A0 = id("asr", "d");
const DRF = id("drf", "e");
const BEN = id("idn", "b");
const RUL = id("rul", "r");

const machine = (mid: string, name: string, role: string | null) => ({ id: mid, cluster: CL, name, role, talosEndpoint: "192.0.2.9:50000", hardware: { talosNodeId: name, smbiosUuid: null }, platform: "metal" });
const source = (kind: string, revision: string, more: Record<string, unknown> = {}) => ({ kind, scope: "cluster", head: `${kind}-head`, revision, headRevision: 1, previous: null, adoptionRevision: null, ...more });
const release = (rid: string, publishedAt: string, assignments: string[], extra: unknown[] = []) => ({
  id: rid, cluster: CL, draft: DRF, draftRevision: 1, operation: "op", publishedBy: { principal: BEN, role: "publisher" }, publishedAt, renderer: {},
  machines: [W1, W2, CP].map((m) => ({ machine: m })),
  sources: [...assignments.map((a) => source("assignment", a)), source("profile", PRF, { scope: "library", adoptionRevision: 1 }), source("fragment", LAB), source("fragment", SYS), ...extra],
});
const revision = (rid: string, name: string, more: Record<string, unknown>) => ({ id: rid, name, cluster: CL, author: BEN, number: 1, createdAt: "2026-11-28T08:01:00Z", ...more });

let root: Root;
let box: HTMLElement;
let served: Record<string, unknown>;
let sent: { method: string; path: string; body: unknown }[];
let answers: Response[];
let writes: Writes;

const gone = { kind: "refused", status: 404, problem: null };
// A read served with HOLD never answers.
const HOLD = Symbol("held");
// What GET /principals answers for the publisher; undefined fails the read.
let publisher: Record<string, unknown> | undefined;
const read = async (path: string) => {
  if (path.startsWith("/principals?")) return publisher === undefined ? gone : { kind: "ok", data: { items: [publisher] } };
  if (served[path] === HOLD) return new Promise(() => {});
  return path in served ? { kind: "ok", data: served[path] } : gone;
};
// One client for each test: the page's store of bodies belongs to its client.
const pageReads = () => ({ client: { read }, settle: (res: unknown, set: (r: unknown) => void) => (set(res), false), undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: () => "FAILED" }) as unknown as Reads;
let reads: Reads;
const settle = async () => {
  for (let i = 0; i < 6; i++) await act(async () => void (await new Promise((r) => setTimeout(r, 5))));
};
const WARDEN: Role[] = ["viewer", "author", "publisher", "warden"];
const mount = async (roles: Role[] = WARDEN, mode: StartMode = "normal", revision?: number) => {
  await act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles, offline: false, mode, ...(revision === undefined ? {} : { revision }) } }, h(ReadsProvider, { value: reads }, h(RuleNew, { id: CL }))))));
  await settle();
};

const json = (status: number, body: unknown, type = "application/json") => new Response(JSON.stringify(body), { status, headers: { "Content-Type": type, "Bronzeward-Epoch": "e1" } });
const refusal = (status: number, code: string, extra: Record<string, unknown> = {}) => json(status, { type: `urn:bronzeward:problem:${code}`, title: code, status, ...extra }, "application/problem+json");
const written = () => json(201, { id: RUL, cluster: CL, expiresAt: "2026-12-07T00:12:00Z" });

const input = (name: string, value?: string) => box.querySelector<HTMLInputElement>(`input[name="${name}"]${value === undefined ? "" : `[value="${value}"]`}`)!;
const click = async (el: HTMLElement) => {
  await act(async () => el.click());
  await settle();
};
const type = async (el: HTMLInputElement, value: string) => {
  await act(async () => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await settle();
};
const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label)!;
const tickButtons = () => [...box.querySelectorAll("button")].map((b) => b.textContent!).filter((t) => t.startsWith("Tick all"));
const contentRows = () => [...box.querySelectorAll("table tbody tr")].map((tr) => [...tr.children].map((c) => c.textContent));
const ticks = () => [...box.querySelectorAll<HTMLInputElement>('input[name="content"]')];
const ticked = () => ticks().filter((t) => t.checked).map((t) => t.value);
const off = () => box.querySelector('[data-testid="rule-off"]')?.textContent;
const sentence = () => box.querySelector('[data-testid="rule-sentence"]')?.textContent;
const lines = () => [...box.querySelectorAll('[data-testid="rule-coverage"] li')].map((l) => l.textContent);
// Plan kind apply, workers one and two.
const chooseMachines = async () => {
  await click(input("operation", "apply-config"));
  await click(input("machines", "some"));
  await click(input("machine", W1));
  await click(input("machine", W2));
};
const press = async () => click(button("Write rule"));
const ready = async () => {
  await chooseMachines();
  await click(button("Tick all listed"));
  await type(input("reason"), "NTP and labels");
};

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  [sent, answers] = [[], []];
  reads = pageReads();
  publisher = { id: BEN, kind: "human", display: "Ben Okafor", subject: "s", issuer: "i", service: null };
  served = {
    [`/clusters/${CL}`]: { id: CL, name: "lab-a" },
    [`/machines?cluster=${CL}`]: { items: [machine(W1, "worker-1", "worker"), machine(W2, "worker-2", "worker"), machine(CP, "cp-1", "controlplane"), machine(NEW, "worker-9", "worker")] },
    "/releases": { items: [release(OLD, "2026-11-20T10:00:00Z", [A0]), { ...release(OTHER, "2026-11-30T10:00:00Z", []), cluster: id("cl", "z") }, release(REL, "2026-11-29T14:02:00Z", [A1, A2])] },
    [`/drafts/${DRF}`]: { id: DRF, title: "ntp servers" },
    [`/assignment-revisions/${A0}`]: { machine: W1, profiles: [], fragments: { override: ["labels"] } },
    [`/assignment-revisions/${A1}`]: { machine: W1, profiles: ["worker-base"], fragments: {} },
    [`/assignment-revisions/${A2}`]: { machine: W2, profiles: ["worker-base"], fragments: { override: ["labels"], role: ["sysctls"] } },
    [`/profile-revisions/${PRF}`]: revision(PRF, "worker-base", { cluster: null, fragments: [NTP] }),
    [`/fragment-revisions/${NTP}`]: revision(NTP, "ntp", { cluster: null, layer: "role" }),
    [`/fragment-revisions/${LAB}`]: revision(LAB, "labels", { layer: "override" }),
    [`/fragment-revisions/${SYS}`]: revision(SYS, "sysctls", { layer: "role" }),
  };
  const fetchMock = vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
    const path = String(url).replace("/api/v1", "");
    if (path === "/identity") return json(200, { mode: "normal" });
    sent.push({ method: init?.method ?? "GET", path, body: init?.body === undefined ? undefined : JSON.parse(String(init.body)) });
    return answers.shift()!;
  });
  writes = new Writes(() => "p", async () => {});
  writes.client = new Client({ token: () => "SYNTH-token", fetch: fetchMock as unknown as typeof fetch });
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

describe("the form as it opens", () => {
  test("it has its own path, and the cluster's name and the way back", async () => {
    expect(ruleNewId(`/clusters/${CL}/rules/new`)).toBe(CL);
    expect(ruleNewId(`/clusters/${CL}/rules`)).toBeUndefined();
    expect(view(`/clusters/${CL}/rules/new`, "", () => {})).toBeDefined();
    await mount();
    expect(box.querySelector("h2")!.textContent).toBe("Write a standing approval rule · cluster lab-a");
    expect(box.querySelector(`a[href="/clusters/${CL}/rules"]`)).not.toBeNull();
    expect(box.textContent).toContain("Choose what may be approved without you. Nothing is chosen at first except the release and the expiry.");
  });

  test("nothing is chosen but the cluster's newest release and 7 days", async () => {
    await mount();
    expect([...box.querySelectorAll<HTMLInputElement>('input[type="radio"], input[type="checkbox"]')].filter((i) => i.checked)).toEqual([]);
    expect(input("reason").value).toBe("");
    expect(input("days").value).toBe("7");
    const select = box.querySelector<HTMLSelectElement>('select[name="release"]')!;
    expect(select.value).toBe(REL);
    expect([...select.options].map((o) => o.value)).toEqual([REL, OLD]);
    expect(select.options[0]!.textContent).toMatch(/^published 29 Nov 2026.* by Ben Okafor, from draft "ntp servers" \(newest\)$/);
    expect(button("Write rule").disabled).toBe(true);
    expect(off()).toBe("To write the rule: choose a plan kind.");
    expect(sentence()).toBeUndefined();
  });

  test.each([
    ["a failed names read", () => (publisher = undefined), "name not read"],
    ["an identifier no row holds", () => (publisher = { id: BEN, kind: "unknown", display: null, subject: null, issuer: null, service: null }), "name not read"],
    ["a name that is not safe to show", () => (publisher = { ...publisher!, display: "Ben‮Okafor" }), "name not shown"],
  ])("a release's publisher after %s is a person or service not named, with that said", async (_, given, said) => {
    given();
    await mount();
    const text = box.querySelector<HTMLSelectElement>('select[name="release"]')!.options[0]!.textContent!;
    expect(text).toContain(`by a person or service not named (${said}), from draft`);
    expect(text).not.toContain("‮");
  });

  // ginsys/bronzeward#1399: "from draft" never runs into "a draft".
  test.each([
    ["is being read", () => (served[`/drafts/${DRF}`] = HOLD), "from a draft (newest)"],
    ["failed to read", () => delete served[`/drafts/${DRF}`], "from a draft (name not read) (newest)"],
  ])("a release whose draft %s is from a draft", async (_, given, end) => {
    given();
    await mount();
    expect(box.querySelector<HTMLSelectElement>('select[name="release"]')!.options[0]!.textContent!.endsWith(`, ${end}`)).toBe(true);
  });

  test.each([
    ["a failed read", () => delete served[`/clusters/${CL}`], "name not read"],
    ["a name that is not safe to show", () => (served[`/clusters/${CL}`] = { id: CL, name: "lab‮a" }), "name not shown"],
  ])("the cluster's name after %s is this cluster, with that said, in the heading and the sentence", async (_, given, said) => {
    given();
    await mount();
    await ready();
    const shown = `this cluster (${said})`;
    expect(box.querySelector("h2")!.textContent).toBe(`Write a standing approval rule · cluster ${shown}`);
    expect(sentence()).toContain(`made for worker-1 or worker-2 of ${shown}, by anyone`);
    expect(box.textContent).not.toContain("‮");
  });

  test("the workers offered are the machines whose role reads worker, by hostname, and what the role is", async () => {
    await mount();
    await click(input("machines", "some"));
    expect([...box.querySelectorAll('input[name="machine"]')].map((i) => i.parentElement!.textContent!.trim())).toEqual(["worker-1", "worker-2", "worker-9"]);
    expect(box.textContent).toContain("The role shown is that of each machine's newest import. The server judges it from the release when a plan is made. No rule fits a control plane machine's plan.");
  });
});

describe("the content offered", () => {
  test("what the release composes for the chosen machines, each unticked, a profile's pins under it", async () => {
    await mount();
    await chooseMachines();
    const rows = contentRows();
    expect(rows.map((r) => r.slice(1, 4))).toEqual([
      ["profile", "worker-base revision 1", "shared"], ["fragment", "ntp revision 1 (pinned by worker-base)", "shared"],
      ["fragment", "sysctls revision 1", "cluster's own"], ["fragment", "labels revision 1", "cluster's own"],
    ]);
    expect(rows[0]![4]).toMatch(/28 Nov 2026.* by Ben Okafor/);
    expect(rows.map((r) => r[5])).toEqual(["worker-1, worker-2", "worker-1, worker-2", "worker-2", "worker-2"]);
    expect(ticked()).toEqual([]);
    expect(off()).toBe("To write the rule: tick at least one revision.");
  });

  test("a revision whose name is not safe text reads `name not shown` with its number, never its identifier", async () => {
    served[`/fragment-revisions/${NTP}`] = revision(NTP, "nt‮p", { cluster: null, layer: "role" });
    await mount();
    await chooseMachines();
    const row = contentRows()[1]!;
    expect(row[2]).toContain("(name not shown) revision 1");
    expect(row.join(" ")).not.toMatch(/frv_|nt‮p/);
  });

  test("a profile's tick leaves its pins unticked, and the lines say what is left", async () => {
    await mount();
    await chooseMachines();
    await click(ticks()[0]!);
    expect(ticked()).toEqual([PRF]);
    expect(lines()[0]).toMatch(/^worker-1: not ticked: fragment ntp revision 1 \(saved .*2026.*\)\.$/);
  });

  test("tick all that one machine composes, and tick all listed", async () => {
    await mount();
    await chooseMachines();
    expect(tickButtons()).toEqual(["Tick all that worker-1 composes", "Tick all that worker-2 composes", "Tick all listed"]);
    await click(button("Tick all that worker-1 composes"));
    expect(ticked()).toEqual([PRF, NTP]);
    expect(lines()[0]).toBe("worker-1: this release composes only ticked revisions.");
    expect(lines()[1]).toContain("worker-2: not ticked: ");
    await click(button("Tick all listed"));
    expect(ticked()).toEqual([PRF, NTP, SYS, LAB]);
  });

  test("every worker offers what the release composes for its machines that read worker", async () => {
    await mount();
    await click(input("operation", "adopt"));
    await click(input("machines", "all"));
    expect(tickButtons()).toEqual(["Tick all that worker-1 composes", "Tick all that worker-2 composes", "Tick all listed"]);
    expect(contentRows()).toHaveLength(4);
  });

  test("a chosen machine the release does not cover is said, and keeps no press off", async () => {
    await mount();
    await ready();
    await click(input("machine", NEW));
    expect(lines()).toContain("worker-9: this release does not cover it.");
    expect(button("Write rule").disabled).toBe(false);
  });

  test("another release offers its own content, and nothing hidden stays chosen", async () => {
    answers.push(written());
    await mount();
    await ready();
    const select = box.querySelector<HTMLSelectElement>('select[name="release"]')!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")!.set!.call(select, OLD);
      select.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await settle();
    expect(ticks().map((t) => t.value)).toEqual([LAB]);
    expect(sentence()).toContain("the revision chosen here");
    await press();
    expect((sent[0]!.body as { content: string[] }).content).toEqual([LAB]);
  });

  test("while a pinned fragment is being read it is not offered, and nothing is ticked in one press", async () => {
    served[`/fragment-revisions/${NTP}`] = HOLD;
    await mount();
    await chooseMachines();
    expect(ticks().map((t) => t.value)).not.toContain(NTP);
    expect([...box.querySelectorAll("button")].filter((b) => b.textContent!.startsWith("Tick all")).map((b) => b.disabled)).toEqual([true, true, true]);
    expect(off()).toBe("To write the rule: wait while what the release composes is read.");
  });

  test("a failed composition read is said, offers nothing for that machine and keeps the press off", async () => {
    delete served[`/fragment-revisions/${SYS}`];
    await mount();
    await chooseMachines();
    await click(button("Tick all listed"));
    await type(input("reason"), "x");
    expect(contentRows().map((r) => r[5])).toEqual(["worker-1", "worker-1"]);
    expect(lines()[1]).toBe(`worker-2: no content offered: /fragment-revisions/${SYS} was not read.`);
    expect(button("Write rule").disabled).toBe(true);
    expect(off()).toBe("To write the rule: what the release composes cannot be read for worker-2. Open the page again to read it again.");
  });

  test("more than 256 ticked revisions keeps the press off", async () => {
    const many = Array.from({ length: 256 }, (_, i) => `frv_${String(i).padStart(26, "x")}`);
    served[`/profile-revisions/${PRF}`] = revision(PRF, "worker-base", { cluster: null, fragments: many });
    for (const [i, f] of many.entries()) served[`/fragment-revisions/${f}`] = revision(f, `f${i}`, { layer: "role" });
    await mount();
    await click(input("operation", "apply-config"));
    await click(input("machines", "some"));
    await click(input("machine", W1));
    await click(button("Tick all listed"));
    await type(input("reason"), "x");
    expect(ticked()).toHaveLength(257);
    expect(off()).toBe("To write the rule: tick at most 256 revisions (257 are ticked).");
    await click(ticks()[1]!);
    expect(off()).toBeUndefined();
    expect(button("Write rule").disabled).toBe(false);
  }, 30_000);

  test("a cluster with no release offers no content and says why", async () => {
    served["/releases"] = { items: [] };
    await mount();
    await chooseMachines();
    expect(box.textContent).toContain("This cluster has no release to read content from.");
    expect(ticks()).toEqual([]);
    expect(button("Write rule").disabled).toBe(true);
  });
});

describe("the choices and the press", () => {
  test("each missing choice keeps the press off with its reason", async () => {
    await mount();
    await click(input("operation", "apply-config"));
    expect(off()).toBe("To write the rule: choose a machine.");
    await click(input("machines", "some"));
    expect(off()).toBe("To write the rule: choose a machine.");
    await chooseMachines();
    await click(button("Tick all listed"));
    for (const bad of ["0", "31", "1.5", ""]) {
      await type(input("days"), bad);
      expect(off(), bad).toBe("To write the rule: give 1 to 30 days.");
    }
    await type(input("days"), "30");
    expect(off()).toBe("To write the rule: write a reason.");
    await type(input("reason"), "x".repeat(1025));
    expect(off()).toBe("To write the rule: the reason must be at most 1024 bytes.");
    expect(sent).toEqual([]);
  });

  test("the sentence above the button is built from the choices, with the end as an estimate", async () => {
    await mount();
    await ready();
    expect(sentence()).toMatch(/^This records a standing approval rule written by you\. For 7 days from when it is recorded \(until about \d{1,2} \w{3} \d{4} \d\d:\d\d UTC\), a plan to apply without a reboot made for worker-1 or worker-2 of lab-a, /);
    expect(sentence()).toContain("among the 4 chosen here");
    expect(box.textContent).toMatch(/days \(1 to 30\) after it is recorded: about \d{1,2} \w{3} \d{4} \d\d:\d\d UTC/);
  });

  test("one press sends the chosen identifiers and a duration, nothing typed back, and then says when the rule ends", async () => {
    answers.push(written());
    await mount();
    await ready();
    await press();
    expect(sent).toEqual([{ method: "POST", path: "/approval-rules", body: { cluster: CL, operation: "apply-config", machines: [W1, W2], content: [PRF, NTP, SYS, LAB], expiresInSeconds: 604800, reason: "NTP and labels" } }]);
    const result = box.querySelector('[data-testid="write-result"]')!;
    expect(result.textContent).toMatch(/^Rule written\. It ends .*7 Dec 2026.*\. Read the rule\.$/);
    expect(result.querySelector("a")!.getAttribute("href")).toBe(`/rules/${RUL}`);
    expect(button("Write rule").disabled).toBe(true);
  });

  // ginsys/bronzeward#1528: a daily window, off unless ticked, for an apply-config rule only.
  test("a window is off by default and sends none", async () => {
    answers.push(written());
    await mount();
    await ready();
    expect(input("window-on").checked).toBe(false);
    expect(box.querySelector('input[name="window-from"]')).toBeNull();
    await press();
    expect(sent[0]!.body).not.toHaveProperty("window");
  });

  test("a ticked window needs two different times and a zone, says what it does, and is sent as typed", async () => {
    answers.push(written());
    await mount();
    await ready();
    await click(input("window-on"));
    expect(off()).toBe("To write the rule: give the time the window opens, such as 02:00.");
    await type(input("window-from"), "22:00");
    await type(input("window-until"), "22:00");
    expect(off()).toContain("opens and closes at the same time");
    await type(input("window-until"), "04:00");
    await type(input("window-zone"), "Europe/Brussels");
    expect(off()).toBeUndefined();
    expect(sentence()).toContain("only inside this window, every day from 22:00 until 04:00 Europe/Brussels time (ending the next day);");
    expect(box.textContent).toContain("A rule's window cannot be changed: revoke the rule and write another.");
    await press();
    expect(sent[0]!.body).toMatchObject({ operation: "apply-config", window: { from: "22:00", until: "04:00", timeZone: "Europe/Brussels" } });
  });

  test("a server below the window revision refuses a ticked window and sends nothing", async () => {
    await mount(WARDEN, "normal", 45);
    await ready();
    await click(input("window-on"));
    await type(input("window-from"), "22:00");
    await type(input("window-until"), "04:00");
    await type(input("window-zone"), "Europe/Brussels");
    expect(off()).toContain("API revision 45");
    await press();
    expect(sent).toHaveLength(0);
  });

  test("an adoption has no window to give, even after one was typed for an apply rule, and sends none", async () => {
    answers.push(written());
    await mount();
    await ready();
    await click(input("window-on"));
    await type(input("window-from"), "22:00");
    await type(input("window-until"), "04:00");
    await type(input("window-zone"), "Europe/Brussels");
    await click(input("operation", "adopt"));
    expect(box.querySelector('input[name="window-on"]')).toBeNull();
    expect(box.querySelector('input[name="window-from"]')).toBeNull();
    await press();
    expect(sent[0]!.body).toMatchObject({ operation: "adopt" });
    expect(sent[0]!.body).not.toHaveProperty("window");
  });

  test("every worker is sent as allWorkers, with no machine list", async () => {
    answers.push(written());
    await mount();
    await ready();
    await click(input("machines", "all"));
    await type(input("days"), "1");
    await press();
    expect(sent[0]!.body).toEqual({ cluster: CL, operation: "apply-config", allWorkers: true, content: [PRF, NTP, SYS, LAB], expiresInSeconds: 86400, reason: "NTP and labels" });
  });

  test("an unknown outcome holds the request for an exact repeat", async () => {
    const lost = () => json(503, { type: "urn:bronzeward:problem:internal-error", title: "x", status: 503 }, "application/problem+json");
    answers.push(json(500, { type: "urn:bronzeward:problem:internal-error", title: "x", status: 500 }, "application/problem+json"), lost(), lost(), lost());
    await mount();
    await ready();
    await press();
    expect(writes.open).toHaveLength(1);
    expect(writes.open[0]!.spec).toMatchObject({ method: "POST", path: "/approval-rules", resource: `/clusters/${CL}/rules` });
    await type(input("reason"), "changed");
    expect(writes.open[0]!.spec.body).toMatchObject({ reason: "NTP and labels" });
  });

  test("without warden the press is disabled with the reason", async () => {
    await mount(["viewer"]);
    await ready();
    expect(button("Write rule").disabled).toBe(true);
    expect(box.textContent).toContain("Needs warden");
  });

  test("a server started for recovery keeps the press off with its sentence", async () => {
    await mount(WARDEN, "recovery");
    await ready();
    expect(button("Write rule").disabled).toBe(true);
    expect(off()).toBe("This server was started for recovery: no rule can be written until it is restarted normally.");
  });

  test.each([
    [403, "forbidden", { roles: ["warden"] }, "Needs warden."],
    [403, "forbidden", { humanOnly: true }, "This action needs a person signed in"],
    [404, "not-found", {}, "No such cluster, or no such rule."],
    [422, "validation-failed", { detail: `machine ${W2} is not of the cluster` }, "Not written."],
  ])("a %i %s refusal is said to the person", async (status, code, extra, said) => {
    answers.push(refusal(status, code, extra));
    await mount();
    await ready();
    await press();
    expect(box.querySelector('[data-testid="rule-answer"]')!.textContent).toContain(said);
  });

  test("a 422 names what it refuses where the page knows its name", async () => {
    answers.push(refusal(422, "validation-failed", { detail: `machine ${W2} and revision ${SYS} are not of the cluster` }));
    await mount();
    await ready();
    await press();
    expect(box.querySelector('[data-testid="rule-refused-names"]')!.textContent).toBe("Named by the answer: worker-2, fragment sysctls revision 1.");
  });
});
