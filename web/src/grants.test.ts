// @vitest-environment happy-dom
// The console's Grants pages (ginsys/bronzeward#1346, console pages §5.26): the list, one grant with Revoke grant, the
// form that grants a role, and who sees them.

import { act, createElement as h, type ReactNode } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { WritesProvider } from "./forms.tsx";
import { GrantItem, GrantList, GrantNew } from "./grants.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { Client } from "./request.ts";
import { view } from "./resources.tsx";
import { GROUPS, PAGES } from "./router.ts";
import { Handover } from "./handover.tsx";
import { HideCopy } from "./hidden.tsx";
import { CancelPlan } from "./plan.tsx";
import { Action, type Role, ShellContext, shellRoles, shownPage } from "./shell.tsx";
import { TalosAccessSign } from "./talosaccess.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const id = (prefix: string, c: string) => `${prefix}_${c.repeat(25)}a`;
const CL = id("cl", "c");
const CL2 = id("cl", "d");
const GRT = id("grt", "g");
const GRT2 = id("grt", "h");
const BEN = id("idn", "b");
const ANNA = id("idn", "d");
const IDENTIFIER = /(?<![a-z0-9])[a-z]{2,3}_[a-z2-7]{26}(?![a-z0-9])/i;
const ISSUER = "https://idp.example.test";

const grant = (more: Record<string, unknown> = {}) => ({
  id: GRT, principal: ANNA, role: "warden", installation: false, clusters: [CL, CL2], reason: "on call this week", grantedBy: BEN, grantedRole: "admin",
  epoch: "ep_synthetic", at: "2026-12-01T09:00:00Z", act: id("act", "t"), state: "active", end: null, ...more,
});
const END = { revokedBy: BEN, role: "admin", reason: "off call", act: id("act", "u"), epoch: "ep_synthetic", at: "2026-12-02T10:00:00Z" };
const person = (pid: string, display: string) => ({ id: pid, kind: "human", display, subject: "s", issuer: ISSUER, service: null });
const cluster = (cid: string, name: string) => ({ id: cid, name, endpoint: `https://${name}.example.test:6443`, contract: "v1.14", talosClusterId: "x" });

let root: Root;
let box: HTMLElement;
let served: Record<string, unknown>;
let asked: string[];
let sent: { method: string; path: string; body: unknown }[];
let answers: Response[];
let writes: Writes;
let held: Reads;

const gone = { kind: "refused", status: 404, problem: null };
const read = async (path: string) => {
  asked.push(path);
  if (path.startsWith("/principals?")) {
    const people: Record<string, unknown> = { [BEN]: person(BEN, "Ben Okafor"), [ANNA]: person(ANNA, "Anna Example") };
    return { kind: "ok", data: { items: new URL(path, "http://x").searchParams.getAll("id").map((w) => people[w]) } };
  }
  return path in served ? { kind: "ok", data: served[path] } : gone;
};
const reads = (): Reads => ({
  client: { read } as unknown as Reads["client"],
  settle: (res, set) => (set(res as never), false),
  undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: (res) => `FAILED ${"status" in res ? res.status : res.kind}`,
});
const settle = async () => {
  for (let i = 0; i < 4; i++) await act(async () => void (await new Promise((r) => setTimeout(r, 10))));
};
const ADMIN: Role[] = ["viewer", "author", "publisher", "warden", "admin"];
const mount = async (n: ReactNode, roles: Role[] = ADMIN) => {
  held ??= reads();
  await act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles, offline: false } }, h(ReadsProvider, { value: held }, n)))));
  await settle();
};
const list = (query = "") => mount(h(GrantList, { query, go: () => {} }));
const item = () => mount(h(GrantItem, { id: GRT }));
const create = () => mount(h(GrantNew));

const text = () => box.textContent!;
const rows = () => [...box.querySelectorAll("table tbody tr")].map((tr) => [...tr.children].map((c) => c.textContent));
const field = (label: string) => [...box.querySelectorAll("dt")].find((d) => d.textContent === label)?.nextElementSibling?.textContent;
const input = (name: string, value?: string) => box.querySelector<HTMLInputElement>(`input[name="${name}"]${value === undefined ? "" : `[value="${value}"]`}`)!;
const type = async (el: HTMLInputElement | HTMLSelectElement, value: string) => {
  const proto = el instanceof HTMLSelectElement ? HTMLSelectElement.prototype : HTMLInputElement.prototype;
  await act(async () => {
    Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
    el.dispatchEvent(new Event(el instanceof HTMLSelectElement ? "change" : "input", { bubbles: true }));
  });
};
const press = async (el: HTMLElement) => {
  await act(async () => el.click());
  await settle();
};
const submit = async () => {
  await act(async () => void box.querySelector("form")!.dispatchEvent(new Event("submit", { bubbles: true, cancelable: true })));
  await settle();
};
const role = () => box.querySelector<HTMLSelectElement>('select[name="role"]')!;
const fill = async (r: Role, scope: "installation" | "clusters") => {
  await type(input("subject"), "anna");
  await type(role(), r);
  await press(input("scope", scope));
  if (scope === "clusters") await press(input("cluster", CL));
  await type(input("reason"), "on call");
};

const json = (status: number, body: unknown, ctype = "application/json") => new Response(JSON.stringify(body), { status, headers: { "Content-Type": ctype, "Bronzeward-Epoch": "e1" } });
const refusal = (status: number, code: string, extra: Record<string, unknown> = {}) => json(status, { type: `urn:bronzeward:problem:${code}`, title: code, status, ...extra }, "application/problem+json");

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  [asked, sent, answers] = [[], [], []];
  held = undefined as unknown as Reads;
  served = {
    "/identity": { kind: "human", issuer: ISSUER, subject: "ben", principal: BEN, roles: ADMIN, clusterRoles: [] },
    "/clusters": { items: [cluster(CL, "lab-a"), cluster(CL2, "lab-b")] },
    [`/clusters/${CL}`]: cluster(CL, "lab-a"),
    [`/clusters/${CL2}`]: cluster(CL2, "lab-b"),
    "/grants": { items: [grant(), grant({ id: GRT2, role: "viewer", installation: true, clusters: null, state: "revoked", end: END })] },
    [`/grants/${GRT}`]: grant(),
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

describe("who sees the Grants pages", () => {
  test("the page is in Records, between Audit and Recovery, and only an admin's navigation shows it", () => {
    expect(PAGES.map(([to]) => to as string)).toContain("/grants");
    expect(GROUPS.find(([label]) => label === "Records")![1]).toEqual(["/operations", "/dependencies", "/audit", "/deletions", "/grants", "/recovery"]);
    expect(shownPage("/grants", ADMIN, false)).toBe(true);
    for (const roles of [[], ["viewer"], ["viewer", "author", "publisher", "warden"]] as Role[][]) expect(shownPage("/grants", roles, true), roles.join()).toBe(false);
    expect(shownPage("/audit", ["viewer"], false)).toBe(true);
    expect(shownPage("/recovery", ["viewer"], false)).toBe(false);
    expect(shownPage("/recovery", ["viewer"], true)).toBe(true);
  });

  test("a direct visit without the role says so in words and reads nothing", async () => {
    for (const page of [h(GrantList, { query: "", go: () => {} }), h(GrantItem, { id: GRT }), h(GrantNew)]) {
      await mount(page, ["viewer", "author", "publisher", "warden"]);
      expect(text()).toContain("Grants need the admin role.");
      expect(box.querySelector("form")).toBeNull();
    }
    expect(asked).toEqual([]);
  });

  test("the three addresses open the pages", async () => {
    for (const [path, heading] of [["/grants", "Grants"], ["/grants/new", "Grant a role"], [`/grants/${GRT}`, "Grant of warden to Anna Example"]] as const) {
      await mount(view(path, "", () => {}));
      expect(box.querySelector("h2")?.textContent, path).toBe(heading);
    }
  });

  test("the roles of each cluster are kept apart from the installation's, and the roles held anywhere are listed", () => {
    const id = { roles: ["viewer"], clusterRoles: [{ cluster: CL, roles: ["viewer", "author"] }, { cluster: CL2, roles: ["viewer", "warden"] }] } as Parameters<typeof shellRoles>[0];
    expect(shellRoles(id).roles).toEqual(["viewer"]);
    expect([...shellRoles(id).held].sort()).toEqual(["author", "viewer", "warden"]);
    expect([...shellRoles(id).clusters]).toEqual([[CL, ["viewer", "author"]], [CL2, ["viewer", "warden"]]]);
  });

  test("a warden of one cluster presses warden controls there and not on another, and no read starts on the strength of that role (ginsys/bronzeward#1404)", async () => {
    const value = shellRoles({ roles: ["viewer"], clusterRoles: [{ cluster: CL2, roles: ["viewer", "warden"] }] } as Parameters<typeof shellRoles>[0]);
    held = reads();
    await act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { ...value, offline: false } }, h(ReadsProvider, { value: held },
      h(Action, { label: "Press there", needs: ["warden"], scope: { cluster: CL2 } }),
      h(Action, { label: "Press elsewhere", needs: ["warden"], scope: { cluster: CL } }),
      h(Action, { label: "Press installation", needs: ["warden"], scope: "installation" }),
      h(HideCopy, { id: id("ibr", "i"), machine: null, hidden: null }),
      h(TalosAccessSign, { cluster: CL2 }))))));
    await settle();
    expect([...box.querySelectorAll("button")].map((b) => [b.textContent, b.disabled])).toEqual([["Press there", false], ["Press elsewhere", true], ["Press installation", true], ["Hide this copy", false]]);
    expect(text()).toContain("Needs warden");
    expect(asked).toEqual([]);
  });
});

describe("the list", () => {
  test("each grant with its state, role, person, scope, reason and date, by name, and a link to it", async () => {
    await list();
    expect([...box.querySelectorAll("table thead th")].map((c) => c.textContent)).toEqual(["State", "Role", "Person", "Scope", "Reason", "Granted"]);
    expect(rows().map((r) => r.slice(0, 5))).toEqual([
      ["Active", "warden", "Anna Example", "clusters lab-a, lab-b", "on call this week"],
      ["Revoked", "viewer", "Anna Example", "the whole installation", "on call this week"],
    ]);
    expect(rows()[0]![5]).toContain("1 Dec 2026");
    expect(box.querySelector(`a[href="/grants/${GRT}"]`)).not.toBeNull();
    expect(box.querySelector('a[href="/grants/new"]')?.textContent).toBe("Grant a role");
    expect(text()).not.toMatch(IDENTIFIER);
    expect(box.innerHTML.replace(/href="[^"]*"/g, "")).not.toMatch(IDENTIFIER);
  });

  test("the state filter, the count, and an empty list in words", async () => {
    await list("?state=revoked");
    expect(rows().map((r) => r[0])).toEqual(["Revoked"]);
    expect(text()).toContain("Showing 1 of 2.");
    await list("?state=earlier-epoch");
    expect(text()).toContain("No grant has this state.");
    served["/grants"] = { items: [] };
    held = undefined as unknown as Reads;
    await act(async () => root.unmount());
    root = createRoot(box);
    await list();
    expect(text()).toContain("No grant is stored.");
  });
});

describe("one grant", () => {
  test("its fields by name, and no epoch, act or identifier", async () => {
    await item();
    expect(field("State")).toBe("Active");
    expect(field("Person")).toBe("Anna Example");
    expect(field("Role")).toBe("warden");
    expect(field("Scope")).toBe("clusters lab-a, lab-b");
    expect(field("Reason")).toBe("on call this week");
    expect(field("Granted by")).toBe("Ben Okafor (admin)");
    expect(field("End")).toBe("none");
    expect(text()).not.toContain("ep_synthetic");
    expect(text()).not.toMatch(IDENTIFIER);
  });

  test("the server's own tool is named, and an ended grant says who ended it and why and offers nothing", async () => {
    served[`/grants/${GRT}`] = grant({ grantedRole: null, state: "revoked", end: END });
    await item();
    expect(field("Granted by")).toBe("Ben Okafor, with the server's grant-admin tool");
    expect(field("End")).toContain("by Ben Okafor (admin), ");
    expect(field("End")).toContain(": off call");
    expect(box.querySelector("form")).toBeNull();
  });

  test("a grant of an earlier epoch says what ended it", async () => {
    served[`/grants/${GRT}`] = grant({ state: "earlier-epoch" });
    await item();
    expect(field("State")).toBe("Earlier epoch: ended by a recovery entry of an earlier version");
  });

  test("only an active or a subject-revoked grant can be revoked", async () => {
    for (const [state, offered] of [["active", true], ["subject-revoked", true], ["earlier-epoch", false]] as const) {
      served[`/grants/${GRT}`] = grant({ state });
      held = undefined as unknown as Reads;
      await act(async () => root.unmount());
      root = createRoot(box);
      await item();
      expect(box.querySelector('form[aria-label="Revoke grant"]') !== null, state).toBe(offered);
    }
  });

  test("the form says what the revocation records: a warden or admin grant ends the person's standing rules", async () => {
    await item();
    expect(text()).toContain("This records the grant's end, by you. The roles another grant or a group mapping gives are not touched.");
    expect(text()).toContain("Revoking this warden grant also ends each standing approval rule this person wrote, unexpired and not yet ended, on clusters lab-a, lab-b, even where a group mapping or another grant still gives the role.");
    served[`/grants/${GRT}`] = grant({ role: "author" });
    held = undefined as unknown as Reads;
    await act(async () => root.unmount());
    root = createRoot(box);
    await item();
    expect(text()).not.toContain("standing approval rule");
  });

  test("one press sends the revocation with its reason", async () => {
    await item();
    await submit();
    expect(sent).toEqual([]);
    expect(box.querySelector('[data-testid="revoke-input"]')).not.toBeNull();
    answers.push(json(201, { grant: GRT, ...END }));
    await type(input("reason"), "off call");
    await submit();
    expect(sent).toEqual([{ method: "POST", path: `/grants/${GRT}/revocations`, body: { reason: "off call" } }]);
    expect(text()).toContain("Revocation recorded by Ben Okafor (admin).");
  });

  test("the receipt of a recorded revocation stays when the grant cannot be read after it", async () => {
    await item();
    answers.push(json(201, { grant: GRT, ...END }));
    await type(input("reason"), "off call");
    delete served[`/grants/${GRT}`];
    await submit();
    expect(text()).toContain("Revocation recorded by Ben Okafor (admin).");
    expect(text()).toContain("FAILED 404");
    // What the page read before the write is no longer true: no state, no details and nothing to revoke.
    expect(text()).not.toContain("Active");
    expect(field("State")).toBeUndefined();
    expect(box.querySelector("form")).toBeNull();
  });

  test("a grant that already ended is said in words and read again", async () => {
    await item();
    answers.push(refusal(409, "conflict"));
    await type(input("reason"), "off call");
    const before = asked.filter((p) => p === `/grants/${GRT}`).length;
    await submit();
    expect(text()).toContain("This grant gives nothing already; nothing more was recorded.");
    expect(asked.filter((p) => p === `/grants/${GRT}`).length).toBeGreaterThan(before);
  });
});

describe("granting a role", () => {
  test("the issuer is the signed-in person's to start with, and nothing else is chosen", async () => {
    await create();
    expect(input("issuer").value).toBe(ISSUER);
    expect(input("subject").value).toBe("");
    expect(role().value).toBe("");
    expect(box.querySelector('input[name="scope"]:checked')).toBeNull();
    expect(text()).toContain("Give the person, the role, the scope and a reason to see what will be recorded.");
  });

  test("on the whole installation: the sentence before the press, then exactly that request", async () => {
    await create();
    await fill("author", "installation");
    expect(box.querySelector('[data-testid="grant-sentence"]')!.textContent).toBe(`Grant author to the subject anna of the issuer ${ISSUER} on the whole installation.Reason: on call`);
    answers.push(json(201, grant({ role: "author", installation: true, clusters: null })));
    await submit();
    expect(sent).toEqual([{ method: "POST", path: "/grants", body: { subject: { issuer: ISSUER, subject: "anna" }, role: "author", installation: true, reason: "on call" } }]);
    expect(text()).toContain("Granted: Anna Example holds author on the whole installation.");
    expect(box.querySelector(`a[href="/grants/${GRT}"]`)).not.toBeNull();
  });

  test("on named clusters, chosen by name with their endpoints", async () => {
    await create();
    await type(input("subject"), "anna");
    await type(role(), "author");
    await press(input("scope", "clusters"));
    expect(text()).toContain("lab-a (https://lab-a.example.test:6443)");
    await press(input("cluster", CL));
    await type(input("reason"), "on call");
    // By the chosen row itself: names are not unique, and nothing more is read to say it.
    expect(box.querySelector('[data-testid="grant-sentence"]')!.textContent).toContain("on cluster lab-a (https://lab-a.example.test:6443).");
    expect(asked).not.toContain(`/clusters/${CL}`);
    answers.push(json(201, grant({ role: "author", clusters: [CL] })));
    await submit();
    expect(sent).toEqual([{ method: "POST", path: "/grants", body: { subject: { issuer: ISSUER, subject: "anna" }, role: "author", clusters: [CL], reason: "on call" } }]);
    expect(text()).toContain("Granted: Anna Example holds author on cluster lab-a.");
  });

  test("the sentence says the reason whole, as it is recorded", async () => {
    await create();
    await fill("viewer", "installation");
    const long = "a".repeat(1024);
    await type(input("reason"), long);
    expect(box.querySelector('[data-testid="grant-sentence"]')!.textContent).toContain(`Reason: ${long}`);
    // Spaces are sent as typed, so they are drawn as typed (app.css .exact).
    await type(input("reason"), "on  call");
    expect([...box.querySelectorAll('[data-testid="grant-sentence"] .exact')].map((e) => e.textContent)).toEqual(["anna", ISSUER, "on  call"]);
  });

  test("a control judged by more than one rule follows the roles held on its own cluster", async () => {
    const value = { ...shellRoles({ roles: ["viewer", "publisher"], clusterRoles: [{ cluster: CL2, roles: ["viewer", "publisher", "warden"] }] } as Parameters<typeof shellRoles>[0]), offline: false, principal: BEN };
    held = reads();
    const nothing = () => undefined;
    const drawn = (cluster: string) => act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value }, h(ReadsProvider, { value: held },
      h(CancelPlan, { id: id("pln", "p"), cluster, creator: ANNA, reread: nothing }),
      h(Handover, { draft: id("drf", "f"), cluster, machines: [id("mch", "m")], etag: nothing, seeChange: nothing, written: nothing }))))));
    await drawn(CL2);
    await settle();
    // The warden of the plan's cluster presses Cancel plan, so nothing beside it says they may not.
    expect(box.querySelector('[data-testid="cancel-own"]')).toBeNull();
    expect(text()).not.toContain("Needs the warden role");
    expect([...box.querySelectorAll("button")].map((b) => b.disabled)).toEqual([false, false]);
    // On another cluster the same person holds publisher only: Cancel plan is off, and the sentence says why.
    await drawn(CL);
    await settle();
    expect(box.querySelector('[data-testid="cancel-own"]')).not.toBeNull();
    expect(box.querySelector<HTMLButtonElement>('button[type="submit"]')?.disabled).toBe(true);
  });

  test("admin is granted on the whole installation only", async () => {
    await create();
    await press(input("scope", "clusters"));
    await type(role(), "admin");
    expect(input("scope", "clusters").disabled).toBe(true);
    expect(input("scope", "clusters").checked).toBe(false);
    expect(text()).toContain("admin is granted on the whole installation only.");
    expect(box.querySelector('input[name="cluster"]')).toBeNull();
  });

  test("what is missing is said, and nothing is sent", async () => {
    await create();
    const said = async (words: string) => {
      await submit();
      expect(box.querySelector('[data-testid="grant-input"]')!.textContent).toBe(words);
    };
    await said("Give the person's issuer and subject.");
    await type(input("subject"), " anna");
    await said("The subject holds a character that cannot be confirmed here. Only plain letters, digits and signs are accepted, with no space at the start or end.");
    await type(input("subject"), "anna");
    await said("Choose a role.");
    await type(role(), "author");
    await said("Choose a scope.");
    await press(input("scope", "clusters"));
    await said("Choose at least one cluster.");
    await press(input("cluster", CL));
    await submit();
    expect(box.querySelector('[data-testid="grant-input"]')!.textContent).toMatch(/reason/i);
    expect(sent).toEqual([]);
  });

  test("a revoked or denied person is refused in words", async () => {
    await create();
    await fill("viewer", "installation");
    answers.push(refusal(409, "conflict", { rule: "subject-revoked" }));
    await submit();
    expect(text()).toContain("This person's access is revoked or denied, so no grant was written.");
  });
});
