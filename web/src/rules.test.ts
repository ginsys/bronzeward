// @vitest-environment happy-dom
// The console's standing approval rule pages (ginsys/bronzeward#1318, operator experience §5.10, W12): a cluster's rule
// list, one rule's page with Revoke rule, and the links that lead to them. Writing a rule is a page of its own.

import { act, createElement as h, type ReactNode } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { ApprovedByRule } from "./approval.tsx";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider, viewOf } from "./list.tsx";
import { details, type Entry } from "./machine.tsx";
import { ClusterItem } from "./cluster-page.tsx";
import { Client } from "./request.ts";
import { view } from "./resources.tsx";
import { ruleListId } from "./rule-paths.ts";
import { RuleItem, RuleList } from "./rules.tsx";
import { ShellContext, type Role } from "./shell.tsx";
import { Writes } from "./write.ts";
import { NO_RULE, NO_RULE_MATCHES, REVOKE_RULE, RULE_ENDED, RULES_NOTE } from "./words.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const id = (prefix: string, c: string) => `${prefix}_${c.repeat(25)}a`;
const CL = id("cl", "c");
const M1 = id("mch", "m");
const M2 = id("mch", "n");
const PRF = id("prv", "p");
const FRG = id("frv", "f");
const BEN = id("idn", "b");
const ANNA = id("idn", "d");
const RUL = id("rul", "r");
const LIST = `/approval-rules?cluster=${CL}`;

const rule = (more: Record<string, unknown> = {}) => ({
  id: RUL, cluster: CL, operation: "apply-config", content: [PRF, FRG], allWorkers: false, machines: [M1, M2], expiresAt: "2026-12-07T00:12:00Z",
  reason: "NTP and labels, this week", author: BEN, role: "warden", epoch: "ep_synthetic", at: "2026-11-30T00:12:00Z", act: id("act", "t"), state: "active", end: null, ...more,
});
const ended = (cause: string, more: Record<string, unknown> = {}) => ({ cause, at: "2026-11-29T09:00:00Z", revokedBy: null, role: null, reason: null, act: null, grant: null, ...more });
const person = (pid: string, display: string) => ({ id: pid, kind: "human", display, subject: "s", issuer: "https://idp.example.test", service: null });

let root: Root;
let box: HTMLElement;
// What the page's reads answer, by path; a path not served is a 404.
let served: Record<string, unknown>;
let people: Record<string, unknown>;
let principalsUp: boolean;
let asked: string[];
let sent: { method: string; path: string; body: unknown }[];
let answers: Response[];
let writes: Writes;
let moved: string[];

// A read served with HOLD waits until `release` fails it.
const HOLD = Symbol("held");
let waiting: Map<string, () => void>;
const release = async (path: string) => {
  await act(async () => waiting.get(path)!());
  await settle();
};
const gone = { kind: "refused", status: 404, problem: null };
const read = async (path: string) => {
  asked.push(path);
  if (path.startsWith("/principals?")) {
    if (!principalsUp) return gone;
    // As the server answers: one entry for each identifier asked, "unknown" for one no row holds.
    const want = new URL(path, "http://x").searchParams.getAll("id");
    return { kind: "ok", data: { items: want.map((w) => people[w] ?? { id: w, kind: "unknown", display: null, subject: null, issuer: null, service: null }) } };
  }
  if (served[path] === HOLD) return new Promise((r) => waiting.set(path, () => r(gone)));
  return path in served ? { kind: "ok", data: served[path] } : gone;
};
const reads = (): Reads => ({
  client: { read } as unknown as Reads["client"],
  settle: (res, set) => (set(res as never), false),
  undropped: () => () => true, view: "v", again: 0, regained: 0, go: (to) => void moved.push(to), failure: (res) => `FAILED ${"status" in res ? res.status : res.kind}`,
});
const frame = (n: ReactNode, roles: Role[], r: Reads, mode: "normal" | "recovery" = "normal", recoveryMode = false) => h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles, offline: false, mode, recoveryMode } }, h(ReadsProvider, { value: r }, n)));
const settle = async () => {
  for (let i = 0; i < 4; i++) await act(async () => void (await new Promise((r) => setTimeout(r, 10))));
};
let held: Reads;
const WARDEN: Role[] = ["viewer", "author", "publisher", "warden"];
const mount = async (n: ReactNode, roles: Role[] = WARDEN, mode: "normal" | "recovery" = "normal", recoveryMode = false) => {
  held ??= reads();
  await act(async () => root.render(frame(n, roles, held, mode, recoveryMode)));
  await settle();
};
const list = (query = "") => mount(h(RuleList, { id: CL, query, go: (to: string) => void moved.push(to) }));
const item = (roles?: Role[]) => mount(h(RuleItem, { id: RUL }), roles);
const rows = () => [...box.querySelectorAll("table tbody tr")].map((tr) => [...tr.children].map((c) => c.textContent));
const heads = () => [...box.querySelectorAll("table thead th")].map((c) => c.textContent);
// A labelled value of the page's description lists.
const field = (label: string) => [...box.querySelectorAll("dt")].find((d) => d.textContent === label)?.nextElementSibling?.textContent;
const button = (label: string) => [...box.querySelectorAll("button")].find((b) => b.textContent === label);

const json = (status: number, body: unknown, type = "application/json") => new Response(JSON.stringify(body), { status, headers: { "Content-Type": type, "Bronzeward-Epoch": "e1" } });
const refusal = (status: number, code: string, extra: Record<string, unknown> = {}) => json(status, { type: `urn:bronzeward:problem:${code}`, title: code, status, ...extra }, "application/problem+json");
const revoke = async (reason: string) => {
  const input = box.querySelector<HTMLInputElement>('input[name="reason"]')!;
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(input, reason);
  await act(async () => void box.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
  await settle();
};

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  [asked, sent, answers, moved] = [[], [], [], []];
  held = undefined as unknown as Reads;
  [waiting, principalsUp] = [new Map(), true];
  people ={ [BEN]: person(BEN, "Ben Okafor"), [ANNA]: person(ANNA, "Anna Example") };
  served = {
    [`/clusters/${CL}`]: { id: CL, name: "lab-a", endpoint: "https://lab-a.example.test:6443", contract: "v1.14", talosClusterId: "x" },
    [`/machines/${M1}`]: { id: M1, cluster: CL, name: "worker-1", talosEndpoint: "192.0.2.11:50000",hardware: { talosNodeId: "n1", smbiosUuid: null } },
    [`/machines/${M2}`]: { id: M2, cluster: CL, name: null, talosEndpoint: "192.0.2.12:50000",hardware: { talosNodeId: "n2", smbiosUuid: null } },
    [`/profile-revisions/${PRF}`]: { id: PRF, cluster: null, name: "worker-base", number: 3, fragments: [FRG], author: ANNA, createdAt: "2026-11-20T09:12:00Z" },
    [`/fragment-revisions/${FRG}`]: { id: FRG, cluster: CL, name: "ntp", number: 2, layer: "role", document: "synthetic: true", declarations: {}, author: BEN, createdAt: "2026-11-29T13:50:00Z" },
    [LIST]: { items: [rule()] },
    [`/approval-rules/${RUL}`]: rule(),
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

describe("the routes and the links to rules", () => {
  test("a cluster's rule list has its own path, and a rule its own page", () => {
    expect(ruleListId(`/clusters/${CL}/rules`)).toBe(CL);
    for (const p of [`/clusters/${CL}`, `/clusters/${M1}/rules`, `/clusters/${CL}/rules/x`, "/clusters/%E0/rules"]) expect(ruleListId(p), p).toBeUndefined();
    expect(viewOf(RUL)).toBe("rules");
    expect(view(`/clusters/${CL}/rules`, "", () => {})).toBeDefined();
    expect(view(`/rules/${RUL}`, "", () => {})).toBeDefined();
    expect(view("/rules", "", () => {})).toBeUndefined();
  });

  test("the cluster page links Standing approval rules and reads no rule for the link", async () => {
    await mount(h(ClusterItem, { id: CL }));
    const link = [...box.querySelectorAll("a")].find((a) => a.textContent === "Standing approval rules")!;
    expect(link.getAttribute("href")).toBe(`/clusters/${CL}/rules`);
    expect(asked.filter((p) => p.startsWith("/approval-rules"))).toEqual([]);
  });

  test('the word "rule" of an approval and of a timeline entry links the rule\'s page', () => {
    const out = renderToStaticMarkup(frame(h(ApprovedByRule, { rule: { id: RUL, author: BEN } }), [], reads()));
    expect(out).toMatch(new RegExp(`Approved by <a href="/rules/${RUL}"[^>]*>rule</a>`));
    const entry = { kind: "approval", entry: { rule: RUL, author: BEN } } as unknown as Entry;
    const line = renderToStaticMarkup(frame(details(entry), [], reads()));
    expect(line).toMatch(new RegExp(`approved by <a href="/rules/${RUL}"[^>]*>rule</a>`));
  });
});

describe("a cluster's rule list", () => {
  test("it says what a rule does, links back to the cluster and shows every column by name", async () => {
    await list();
    expect(box.querySelector("h2")!.textContent).toBe("Standing approval rules · cluster lab-a");
    expect(box.textContent).toContain(RULES_NOTE);
    expect(box.querySelector(`a[href="/clusters/${CL}"]`)).not.toBeNull();
    expect(heads()).toEqual(["State", "Plan kind", "Machines", "Approved content", "Author", "Expires", "Window", "End"]);
    const [row] = rows();
    expect(row![0]).toBe("Active");
    expect(row![1]).toBe("Apply without a reboot");
    expect(row![2]).toBe("worker-1, 192.0.2.12");
    expect(row![3]).toMatch(/profile worker-base revision 3, saved .*20 Nov.*fragment ntp revision 2, saved .*29 Nov/);
    expect(row![4]).toBe("Ben Okafor");
    expect(row![5]).toMatch(/7 Dec 2026/);
    expect(row![6]).toBe("none");
    expect(row![7]).toBe("none");
    expect(box.querySelector(`table a[href="/rules/${RUL}"]`)).not.toBeNull();
  });

  test("each state is shown with its end", async () => {
    const many = [
      rule({ id: id("rul", "e"), state: "expired", operation: "adopt", allWorkers: true, machines: null, expiresAt: "2026-11-20T17:30:00Z" }),
      rule({ id: id("rul", "f"), state: "revoked", end: ended("revocation", { revokedBy: ANNA, role: "warden", reason: "done with it" }) }),
      rule({ id: id("rul", "g"), state: "revoked", end: ended("author-role-lost") }),
      rule({ id: id("rul", "h"), state: "revoked" }),
      rule({ id: id("rul", "i"), state: "earlier-epoch" }),
    ];
    served[LIST] = { items: many };
    await list();
    const got = rows();
    expect(got.map((r) => r[0])).toEqual(["Expired", "Revoked", "Revoked", "Revoked", "Earlier epoch"]);
    expect(got[0]![1]).toBe("Adopt a machine");
    expect(got[0]![2]).toBe("every worker");
    expect(got[0]![7]).toMatch(/^expired .*20 Nov 2026/);
    expect(got[1]![7]).toMatch(/^by Anna Example \(warden\), .*29 Nov 2026.*: done with it$/);
    expect(got[2]![7]).toMatch(/^its author no longer holds warden, .*29 Nov 2026/);
    expect(got[3]![7]).toBe("its author's access was revoked or is denied");
    expect(got[4]![7]).toBe("ended by a recovery entry of an earlier version; write a new rule");
  });

  test("an end by a revoked grant is said in words", async () => {
    served[LIST] = { items: [rule({ state: "revoked", end: ended("author-grant-revoked") })] };
    await list();
    expect(rows()[0]![7]).toMatch(/^a grant to its author was revoked, .*29 Nov 2026/);
  });

  test("a rule's window is a column, with its zone, and none for a rule that sends at once", async () => {
    served[LIST] = { items: [rule({ window: { from: "22:00", until: "04:00", timeZone: "Europe/Brussels" } }), rule({ id: id("rul", "n") })] };
    await list();
    expect(rows().map((r) => r[6])).toEqual(["22:00-04:00 Europe/Brussels", "none"]);
  });

  test("a state, plan kind or end cause the client does not know is shown as received, never as Active", async () => {
    served[LIST] = { items: [rule({ state: "paused", operation: "reboot", end: ended("quota-gone") })] };
    await list();
    expect(rows()[0]![0]).toBe("paused");
    expect(rows()[0]![1]).toBe("reboot");
    expect(rows()[0]![7]).toMatch(/^quota-gone, .*29 Nov 2026/);
  });

  test("every page is read, in the server's order", async () => {
    served[LIST] = { items: [rule({ id: id("rul", "e"), reason: "one" })], next: "c2" };
    served[`${LIST}&cursor=c2`] = { items: [rule({ id: id("rul", "f"), state: "expired" })] };
    await list();
    expect(rows().map((r) => r[0])).toEqual(["Active", "Expired"]);
    expect(box.textContent).toContain("Showing 2 of 2.");
  });

  test("the state filter shows all by default, narrows the rows, and moves the page's query", async () => {
    served[LIST] = { items: [rule(), rule({ id: id("rul", "e"), state: "expired" })] };
    await list("?state=expired");
    expect(rows().map((r) => r[0])).toEqual(["Expired"]);
    expect(box.textContent).toContain("Showing 1 of 2.");
    const select = box.querySelector("select")!;
    expect([...select.options].map((o) => o.textContent)).toEqual(["all", "Active", "Expired", "Revoked", "Earlier epoch"]);
    await act(async () => {
      Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")!.set!.call(select, "");
      select.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(moved).toEqual([`/clusters/${CL}/rules`]);
    await list("?state=revoked");
    expect(box.textContent).toContain(NO_RULE_MATCHES);
  });

  test("a cluster with no rule says that every plan waits for a person", async () => {
    served[LIST] = { items: [] };
    await list();
    expect(box.textContent).toContain(NO_RULE);
    expect(box.querySelector("table")).toBeNull();
  });

  test("a name a read does not give is shown by its identifier, with the failure said", async () => {
    delete served[`/clusters/${CL}`];
    delete served[`/machines/${M1}`];
    delete served[`/fragment-revisions/${FRG}`];
    delete people[BEN];
    await list();
    expect(box.querySelector("h2")!.textContent).toContain("a cluster (name not read)");
    expect(rows()[0]![2]).toContain("name unavailable");
    expect(rows()[0]![3]).toContain("a revision (name not read)");
    expect(rows()[0]![4]).toBe("a person or service not named");
  });

  test("a failed names read, and a name that is not safe to show, are said too", async () => {
    principalsUp = false;
    await list();
    expect(rows()[0]![4]).toBe("a person or service not named");
    await act(async () => root.unmount());
    root = createRoot(box);
    [held, principalsUp] = [undefined as unknown as Reads, true];
    people[BEN] = person(BEN, "Ben‮Okafor");
    await list();
    expect(rows()[0]![4]).toBe("a person or service not named");
    expect(box.textContent).not.toContain("‮");
  });

  test("a machine's or revision's link that holds the focus keeps it when its read fails", async () => {
    served[`/machines/${M1}`] = HOLD;
    served[`/fragment-revisions/${FRG}`] = HOLD;
    await list();
    for (const href of [`/machines/${M1}`, `/fragment-revisions/${FRG}`]) {
      const link = box.querySelector<HTMLAnchorElement>(`table a[href="${href}"]`)!;
      link.focus();
      await release(href);
      expect(document.activeElement, href).toBe(link);
      expect(link.parentElement!.textContent, href).toContain(href.includes("/machines/") ? "name unavailable" : "(name not read)");
    }
  });

  test("the names of many authors are read in one request", async () => {
    const third = id("idn", "g");
    served[LIST] = { items: [rule(), rule({ id: id("rul", "e"), author: ANNA }), rule({ id: id("rul", "f"), author: third })] };
    served[`/profile-revisions/${PRF}`] = HOLD;
    await list();
    const names = asked.filter((p) => p.startsWith("/principals?"));
    expect(names).toHaveLength(1);
    for (const who of [BEN, ANNA, third]) expect(names[0]).toContain(who);
  });

  test("a list that was not read shows the failure, and a 404 says what was not found", async () => {
    delete served[LIST];
    await list();
    expect(box.textContent).toContain("FAILED 404");
    expect(box.textContent).toContain("No such cluster, or no such rule.");
    expect(box.querySelector("table")).toBeNull();
  });

  test("it offers Write a rule, in the header and where the list is empty, to a warden", async () => {
    served[LIST] = { items: [] };
    await list();
    const links = [...box.querySelectorAll("a")].filter((a) => a.textContent === "Write a rule");
    expect(links.map((a) => a.getAttribute("href"))).toEqual([`/clusters/${CL}/rules/new`, `/clusters/${CL}/rules/new`]);
  });

  test("without warden, and on a server started for recovery, Write a rule is disabled with the reason", async () => {
    await mount(h(RuleList, { id: CL, query: "", go: () => {} }), ["viewer"]);
    expect(button("Write a rule")!.disabled).toBe(true);
    expect(box.textContent).toContain("Needs warden");
    await mount(h(RuleList, { id: CL, query: "", go: () => {} }), WARDEN, "recovery");
    expect(button("Write a rule")!.disabled).toBe(true);
    expect(box.textContent).toContain("This server was started for recovery: no rule can be written until it is restarted normally.");
  });

  test("in recovery mode an active rule says it approves nothing, on the list and on its page", async () => {
    const note = "Approves nothing until recovery mode ends.";
    await list();
    expect(box.textContent).not.toContain(note);
    await item();
    expect(box.textContent).not.toContain(note);
    await mount(h(RuleList, { id: CL, query: "", go: () => {} }), WARDEN, "normal", true);
    expect(box.textContent).toContain(note);
    await mount(h(RuleItem, { id: RUL }), WARDEN, "normal", true);
    expect(box.textContent).toContain(note);
    expect(box.textContent).not.toContain("approves fitting plans until");
  });

  test("with no active rule, recovery mode adds no note", async () => {
    served[LIST] = { items: [rule({ id: id("rul", "e"), state: "expired" })] };
    served[`/approval-rules/${RUL}`] = rule({ state: "expired" });
    await mount(h(RuleList, { id: CL, query: "", go: () => {} }), WARDEN, "normal", true);
    expect(box.textContent).not.toContain("Approves nothing");
    await mount(h(RuleItem, { id: RUL }), WARDEN, "normal", true);
    expect(box.textContent).not.toContain("Approves nothing");
  });

  test("a server started for recovery keeps Revoke rule on", async () => {
    await mount(h(RuleItem, { id: RUL }), WARDEN, "recovery");
    expect(button("Revoke rule")!.disabled).toBe(false);
  });

  test("an ended or unknown state's badge differs from an active one", async () => {
    served[LIST] = { items: [rule(), rule({ id: id("rul", "e"), state: "expired" }), rule({ id: id("rul", "f"), state: "revoked" }), rule({ id: id("rul", "g"), state: "earlier-epoch" }), rule({ id: id("rul", "h"), state: "paused" })] };
    await list();
    expect([...box.querySelectorAll("table tbody .badge")].map((b) => b.className)).toEqual(["badge", "badge ended", "badge ended", "badge ended", "badge ended"]);
  });
});

describe("one rule's page", () => {
  test("every field is a labelled value, the content a table, and the identifiers secondary", async () => {
    await item();
    expect(box.querySelector("h2")!.textContent).toBe("Standing approval rule · cluster lab-a");
    expect(box.textContent).toMatch(/Active approves fitting plans until .*7 Dec 2026/);
    expect(field("State")).toBe("Active");
    expect(field("Cluster")).toBe("lab-a");
    expect(field("Plan kind")).toBe("Apply without a reboot");
    expect(field("Machines")).toBe("worker-1, 192.0.2.12");
    expect(field("Expires")).toMatch(/7 Dec 2026/);
    expect(field("Reason")).toBe("NTP and labels, this week");
    expect(field("Author")).toBe("Ben Okafor (warden)");
    expect(field("Written")).toMatch(/30 Nov 2026/);
    expect(field("Epoch")).toBeUndefined();
    expect(field("End")).toBe("none");
    expect(heads()).toEqual(["Kind", "Name", "Scope", "Saved"]);
    expect(rows()[0]!.slice(0, 3)).toEqual(["profile", "worker-base revision 3", "shared"]);
    expect(rows()[0]![3]).toMatch(/20 Nov 2026.* by Anna Example/);
    expect(rows()[1]!.slice(0, 3)).toEqual(["fragment", "ntp revision 2", "cluster's own"]);
    expect(box.querySelector("details.identifiers")).toBeNull();
    for (const i of [RUL, CL, M1, M2, PRF, FRG, id("act", "t")]) expect(box.textContent, i).not.toContain(i);
    expect([...box.querySelectorAll(`a[href="/clusters/${CL}/rules"]`)].filter((a) => a.closest("nav") === null).map((a) => a.textContent)).toEqual(["Rules of this cluster"]);
    expect(box.querySelector("pre")).toBeNull();
    expect(box.textContent).not.toContain("synthetic: true");
  });

  // ginsys/bronzeward#1528
  test("a rule's window is said once with its zone, and none says the plans are not held for a window", async () => {
    served[`/approval-rules/${RUL}`] = rule({ window: { from: "22:00", until: "04:00", timeZone: "Europe/Brussels" } });
    await item();
    expect(field("Window")).toBe("every day from 22:00 until 04:00 Europe/Brussels time (ending the next day)");
    await act(async () => root.unmount());
    root = createRoot(box);
    served[`/approval-rules/${RUL}`] = rule();
    await item();
    expect(field("Window")).toBe("none: the plans it approves are not held for a window");
  });

  test("a content revision whose name is not safe text reads `name not shown` with its number, never its identifier", async () => {
    served[`/fragment-revisions/${FRG}`] = { ...(served[`/fragment-revisions/${FRG}`] as object), name: "nt‮p" };
    await item();
    expect(rows()[1]!.slice(0, 3)).toEqual(["fragment", "(name not shown) revision 2", "cluster's own"]);
    expect(rows()[1]!.join(" ")).not.toContain("‮");
    expect(rows()[1]![1]).not.toMatch(/frv_/);
  });

  test("a content revision's link that holds the focus keeps it when its read fails", async () => {
    served[`/profile-revisions/${PRF}`] = HOLD;
    await item();
    const link = box.querySelector<HTMLAnchorElement>(`table a[href="/profile-revisions/${PRF}"]`)!;
    link.focus();
    await release(`/profile-revisions/${PRF}`);
    expect(document.activeElement).toBe(link);
    expect(rows()[0]![1]).toBe("a revision (name not read)");
  });

  test("a recorded revocation shows no identifier", async () => {
    const act2 = id("act", "u");
    served[`/approval-rules/${RUL}`] = rule({ state: "revoked", end: ended("revocation", { revokedBy: ANNA, role: "warden", reason: "done", act: act2 }) });
    await item();
    expect(box.querySelector("details.identifiers")).toBeNull();
    for (const i of [BEN, ANNA, act2]) expect(box.textContent, i).not.toContain(i);
  });

  test("a content revision that was not read says so in its row", async () => {
    delete served[`/profile-revisions/${PRF}`];
    await item();
    expect(rows()[0]).toEqual(["profile", "a revision (name not read)", "not read", "not read"]);
  });

  test("Revoke rule is offered while no end is recorded, whatever the state, under the sentence it records", async () => {
    served[`/approval-rules/${RUL}`] = rule({ state: "earlier-epoch" });
    await item();
    expect(box.textContent).toContain(REVOKE_RULE);
    const b = button("Revoke rule")!;
    expect(b.disabled).toBe(false);
    expect(b.getAttribute("data-variant")).toBe("danger");
  });

  test("with an end recorded, End says it and nothing is offered", async () => {
    served[`/approval-rules/${RUL}`] = rule({ state: "revoked", end: ended("author-role-lost") });
    await item();
    expect(field("End")).toMatch(/^its author no longer holds warden, /);
    expect(button("Revoke rule")).toBeUndefined();
    expect(box.querySelector("form")).toBeNull();
  });

  test("a person without warden sees Revoke rule disabled, with the reason", async () => {
    await item(["viewer"]);
    expect(button("Revoke rule")!.disabled).toBe(true);
    expect(box.textContent).toContain("Needs warden");
  });

  test("one press sends the reason alone, says what was recorded and reads the rule again", async () => {
    answers.push(json(201, { rule: RUL, revokedBy: ANNA, role: "warden", reason: "done", act: id("act", "u"), epoch: "e1", at: "2026-11-30T08:00:00Z" }));
    await item();
    served[`/approval-rules/${RUL}`] = rule({ state: "revoked", end: ended("revocation", { revokedBy: ANNA, role: "warden", reason: "done" }) });
    await revoke("done");
    expect(sent).toEqual([{ method: "POST", path: `/approval-rules/${RUL}/revocations`, body: { reason: "done" } }]);
    expect(box.querySelector('[data-testid="write-result"]')!.textContent).toContain("Revocation recorded by Anna Example (warden).");
    expect(field("End")).toMatch(/^by Anna Example \(warden\)/);
    expect(button("Revoke rule")).toBeUndefined();
  });

  test("a blank or over-long reason is not sent, and the form says why", async () => {
    await item();
    await revoke("  ");
    expect(box.querySelector('[data-testid="revoke-input"]')!.textContent).toBe("Give a reason.");
    await revoke("x".repeat(1025));
    expect(box.querySelector('[data-testid="revoke-input"]')!.textContent).toBe("The reason must be at most 1024 bytes.");
    expect(sent).toEqual([]);
  });

  test("a rule that already has an end says nothing changed, and is read again", async () => {
    answers.push(refusal(409, "conflict"));
    await item();
    served[`/approval-rules/${RUL}`] = rule({ state: "revoked", end: ended("author-role-lost") });
    await revoke("done");
    expect(box.querySelector('[data-testid="revoke-ended"]')!.textContent).toBe(RULE_ENDED);
    expect(field("End")).toMatch(/^its author no longer holds warden, /);
  });

  test("a 409 that names a request is the write layer's own, not an ended rule", async () => {
    answers.push(refusal(409, "conflict", { request: "req-1" }));
    await item();
    await revoke("done");
    expect(box.querySelector('[data-testid="revoke-ended"]')).toBeNull();
    expect(box.querySelector('[data-testid="write-result"]')!.textContent).toContain("Not saved");
  });

  test.each([
    [403, "forbidden", { roles: ["warden"] }, "Needs warden."],
    [403, "forbidden", { humanOnly: true }, "This action needs a person signed in"],
    [404, "not-found", {}, "No such cluster, or no such rule."],
    [422, "validation-failed", { detail: "reason is blank" }, "Not written."],
  ])("a %i %s refusal is said to the person", async (status, code, extra, said) => {
    answers.push(refusal(status, code, extra));
    await item();
    await revoke("done");
    expect(box.querySelector('[data-testid="revoke-answer"]')!.textContent).toContain(said);
  });

  test("a rule that was not found says so", async () => {
    delete served[`/approval-rules/${RUL}`];
    await item();
    expect(box.textContent).toContain("No such cluster, or no such rule.");
    expect(button("Revoke rule")).toBeUndefined();
  });
});
