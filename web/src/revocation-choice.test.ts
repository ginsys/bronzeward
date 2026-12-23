// @vitest-environment happy-dom
// Choosing the identity to revoke by name (ginsys/bronzeward#1397, docs/design/console-pages.md §5.24): the Recovery page reads
// GET /identities, offers each identity by its name, states what the one press revokes with the fixed values first, and sends
// the chosen identifier, which the page never shows.

import { act, createElement as h } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, test, vi } from "vitest";
import { WritesProvider } from "./forms.tsx";
import { type Reads, ReadsProvider } from "./list.tsx";
import { Revocation } from "./recovery.tsx";
import { Client } from "./request.ts";
import { type Role, ShellContext } from "./shell.tsx";
import { Writes } from "./write.ts";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const idn = (c: string) => `idn_${c.repeat(25)}a`;
const ISS = "https://idp.example";
const ADMIN: Role[] = ["viewer", "author", "publisher", "warden", "admin"];
const ME = idn("m"), ADA = idn("b"), OTHER_ADA = idn("c"), GONE = idn("d"), ODD = idn("e"), CI = idn("f"), UNNAMED = idn("g");

const person = (id: string, subject: string, display: string | null, revoked = false) =>
  ({ id, kind: "human", issuer: ISS, subject, display, service: null, responsible: null, revoked });
const service = (id: string, name: string, responsible: string) =>
  ({ id, kind: "service", issuer: null, subject: null, display: null, service: name, responsible, revoked: false });

const identities = () => [
  person(ME, "s-me", "Mia"), person(ADA, "s-ada", "Ada"), person(OTHER_ADA, "s-ada2", "Ada"),
  person(GONE, "s-gone", "Gus", true), person(ODD, "s-é", "Odd"), person(UNNAMED, "s-none", null), service(CI, "ci", ADA),
];

let root: Root;
let box: HTMLElement;
let items: ReturnType<typeof identities>;
let asked: string[];
let sent: { method: string; path: string; body: unknown }[];
let writes: Writes;
let held: Reads;

const read = async (path: string) => {
  asked.push(path);
  return path.split("?")[0] === "/identities" ? { kind: "ok", data: { items } } : { kind: "refused", status: 404, problem: null };
};
const reads = (): Reads => ({
  client: { read } as unknown as Reads["client"],
  settle: (res, set) => (set(res as never), false),
  undropped: () => () => true, view: "v", again: 0, regained: 0, go: () => {}, failure: () => "FAILED",
});
const settle = async () => {
  for (let i = 0; i < 4; i++) await act(async () => void (await new Promise((r) => setTimeout(r, 10))));
};
const mount = async (roles: Role[] = ADMIN, revision = 50) => {
  await act(async () => root.render(h(WritesProvider, { value: writes }, h(ShellContext, { value: { roles, offline: false, principal: ME, revision } }, h(ReadsProvider, { value: held }, h(Revocation))))));
  await settle();
};

const select = () => box.querySelector("select");
const options = () => [...box.querySelectorAll("option")].filter((o) => o.value !== "");
const option = (text: string) => options().find((o) => o.textContent === text)!;
const line = () => box.querySelector('[data-testid="revocation-line"]');
const button = () => [...box.querySelectorAll("button")].find((b) => b.textContent === "Revoke identity")!;
const input = (label: string) => [...box.querySelectorAll("label")].find((l) => l.textContent!.startsWith(label))?.querySelector("input") ?? undefined;

// React reads a control's value from the node, so it is set through the node's own setter before the event.
const set = async (el: HTMLInputElement | HTMLSelectElement, value: string) => {
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el), "value")!.set!.call(el, value);
  await act(async () => void el.dispatchEvent(new Event(el.tagName === "SELECT" ? "change" : "input", { bubbles: true })));
};
const choose = async (id: string) => {
  await set(select()!, id);
  await set(input("Reason:")!, "left");
};
const press = async () => {
  await act(async () => button().click());
  await settle();
};

beforeEach(() => {
  box = document.createElement("div");
  document.body.append(box);
  root = createRoot(box);
  [asked, sent, items] = [[], [], identities()];
  held = reads();
  const fetchMock = vi.fn(async (url: RequestInfo | URL, init?: RequestInit) => {
    const path = String(url).replace("/api/v1", "");
    const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json", "Bronzeward-Epoch": "e1" } });
    if (path === "/identity") return json(200, { mode: "normal" });
    const body = JSON.parse(String(init!.body)) as { identity: string };
    sent.push({ method: init!.method!, path, body });
    // The revocation is in the list the next read answers.
    items = items.map((i) => (i.id === body.identity ? { ...i, revoked: true } : i));
    return json(201, { identity: body.identity, deniedSubjectsListed: true, note: "SYNTH note" });
  });
  writes = new Writes(() => "p", async () => {});
  writes.client = new Client({ token: () => "SYNTH-token", fetch: fetchMock as unknown as typeof fetch });
});
afterEach(async () => {
  await act(async () => root.unmount());
  box.remove();
});

describe("the identity to revoke is chosen by name", () => {
  test("people and service identities apart, each by what tells it from another; no identifier is typed or shown", async () => {
    await mount();
    expect(input("Identity:")).toBeUndefined();
    const groups = [...box.querySelectorAll("optgroup")].map((g) => [g.label, [...g.querySelectorAll("option")].map((o) => [o.textContent, o.disabled])]);
    expect(groups).toEqual([
      ["People", [
        [`Ada, subject s-ada at ${ISS}`, false],
        [`Ada, subject s-ada2 at ${ISS}`, false],
        [`an operator with no name on record, subject s-none at ${ISS}`, false],
        [`Gus, subject s-gone at ${ISS} (already revoked)`, true],
        [`Mia, subject s-me at ${ISS} (you)`, false],
        [`Odd, subject s-é at ${ISS} (revoke on the command line)`, true],
      ]],
      ["Service identities", [[`"ci", responsible Ada, subject s-ada at ${ISS}`, false]]],
    ]);
    expect(box.textContent).toContain("bronzewardctl identity revoke");
    expect(box.textContent).toContain("reading alone gives a person no record");
    expect(box.textContent).not.toMatch(/idn_/);
    expect(button().disabled).toBe(true);
    expect(box.textContent).toContain("Choose the identity, or name the issuer and subject, and give a reason.");
  });

  test("the line names the chosen entry, and the press sends its identifier", async () => {
    await mount();
    await choose(OTHER_ADA);
    expect(line()!.textContent).toBe(`Revokes the person with subject s-ada2 at ${ISS}, shown as "Ada". A revocation is permanent.`);
    expect(line()!.querySelector("bdi")!.textContent).toBe("Ada");
    await press();
    expect(sent).toEqual([{ method: "POST", path: "/identity-revocations", body: { identity: OTHER_ADA, reason: "left" } }]);
    // The list is read again: the entry is now marked and cannot be pressed a second time.
    expect(option(`Ada, subject s-ada2 at ${ISS} (already revoked)`).disabled).toBe(true);
    expect(line()).toBeNull();
    expect(button().disabled).toBe(true);
  });

  test("a person with no name on record, and a service identity, read their fixed values", async () => {
    await mount();
    await choose(UNNAMED);
    expect(line()!.textContent).toBe(`Revokes the person with subject s-none at ${ISS}. A revocation is permanent.`);
    await choose(CI);
    expect(line()!.textContent).toBe(`Revokes the service identity "ci", responsible: the person with subject s-ada at ${ISS}, shown as "Ada". A revocation is permanent.`);
  });

  test("a service name cannot read as part of the responsible person", async () => {
    const and = ", responsible: the person with subject ";
    items = [person(ADA, `a${and}b`, null), person(OTHER_ADA, "b", null), service(CI, "s", ADA), service(ODD, `s${and}a`, OTHER_ADA)];
    await mount();
    await choose(CI);
    const first = line()!.textContent;
    await choose(ODD);
    expect(line()!.textContent).not.toBe(first);
    expect(new Set(options().map((o) => o.textContent)).size).toBe(4);
  });

  test("a display name that imitates another entry's text, or reorders it, cannot make the line name another", async () => {
    items = [person(ADA, "s-ada", "Ada"), person(ODD, "s-mallory", `Ada, subject s-ada at ${ISS}`), person(CI, "s-rtl", "evil\u202eadA\n")];
    await mount();
    await choose(ODD);
    expect(line()!.textContent).toBe(`Revokes the person with subject s-mallory at ${ISS}, shown as "Ada, subject s-ada at ${ISS}". A revocation is permanent.`);
    await choose(CI);
    expect(line()!.textContent).toBe(`Revokes the person with subject s-rtl at ${ISS}, shown as "evil\ufffdadA\ufffd". A revocation is permanent.`);
    expect(box.textContent).not.toMatch(/\u202e/);
    await press();
    expect(sent.map((s) => s.body)).toEqual([{ identity: CI, reason: "left" }]);
  });

  test("a display name cannot close its quotation or start a line of its own", async () => {
    items = [person(ODD, "s-mallory", 'x". A revocation is permanent.\u2028\u2029”«Revokes   another')];
    await mount();
    await choose(ODD);
    expect(line()!.querySelector("bdi")!.textContent).toBe("x'. A revocation is permanent.\ufffd\ufffd''Revokes another");
    expect(line()!.textContent!.match(/"/g)).toHaveLength(2);
    expect(box.textContent).not.toMatch(/[\u2028\u2029]/);
  });

  test("what names a target is shown whole, and spaces that tell two entries apart stay in the list", async () => {
    const long = "s".repeat(1000);
    items = [service(CI, `${long}a`, ADA), service(ODD, `${long}b`, ADA), person(ADA, "a b", "Ada"), person(OTHER_ADA, "a  b", "Ada")];
    await mount();
    const texts = options().map((o) => o.textContent!);
    expect(texts.filter((t) => t.startsWith(`"${long}a",`) || t.startsWith(`"${long}b",`))).toHaveLength(2);
    // A browser collapses ordinary spaces in an option, never a no-break space.
    expect(texts.filter((t) => t.startsWith("Ada, ")).map((t) => t.replace(/[\t\n\f\r ]+/g, " ")).sort()).toEqual([
      `Ada, subject a\u00a0b at ${ISS}`, `Ada, subject a\u00a0\u00a0b at ${ISS}`,
    ]);
    await choose(CI);
    expect(line()!.textContent).toContain(`the service identity "${long}a", responsible`);
    await choose(OTHER_ADA);
    expect(line()!.textContent).toContain(`subject a  b at ${ISS}`);
  });

  test("a server below API revision 50 and a person who is not an admin are asked for no list", async () => {
    await mount(ADMIN, 49);
    expect(select()).toBeNull();
    expect(input("Issuer:")).toBeDefined();
    expect(box.textContent).toContain("Name the issuer and subject, and give a reason.");
    await mount(["viewer"], 50);
    expect(select()).toBeNull();
    expect(asked.filter((p) => p.startsWith("/identities"))).toEqual([]);
  });

  test("issuer and subject typed beside a chosen identity keep the press off", async () => {
    await mount();
    await choose(ADA);
    await set(input("Issuer:")!, ISS);
    await set(input("Subject:")!, "s-x");
    expect(line()).toBeNull();
    expect(button().disabled).toBe(true);
  });
});
