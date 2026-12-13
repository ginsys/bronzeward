// The sign-in redirect that is due while an editor holds unsaved text (client contracts §9.3
// item 1, ginsys/bronzeward#1247): the page holds it, shows its own notice and sends nothing.

import { createElement as h } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, describe, expect, test, vi } from "vitest";
import { guardsUnload, renewalRedirect, SignInDueNotice, unsaved, WritesProvider } from "./forms.tsx";
import { afterNextInput } from "./page.ts";
import { Client, NOT_SENT } from "./request.ts";
import { Action, releasedByMove, ShellContext, SIGN_IN_DUE_GATE } from "./shell.tsx";
import { Write, Writes } from "./write.ts";

const PRINCIPAL = "https://idp.invalid SYNTH-sub-1";

async function openWrite(): Promise<Writes> {
  const writes = new Writes(() => PRINCIPAL, async () => {});
  writes.client = {
    currentEpoch: "e1",
    attempt: async (_m: string, path: string) => (path === "/identity" ? { status: 200, headers: new Headers({ "Bronzeward-Epoch": "e1" }), data: {} } : undefined),
  } as unknown as Client;
  await writes.submit(new Write({ method: "POST", path: "/clusters", body: { name: "lab" }, resource: "/clusters" }));
  return writes;
}

afterEach(() => {
  unsaved.clear();
  vi.unstubAllGlobals();
});

describe("the due redirect", () => {
  test("with unsaved text it is held, and nothing of a sign-in is begun", async () => {
    const hold = vi.fn();
    const go = vi.fn(async () => {});
    unsaved.add("the marks");
    await renewalRedirect(hold, go);
    expect(hold).toHaveBeenCalledTimes(1);
    expect(go).not.toHaveBeenCalled();
  });

  test("without unsaved text it goes as before", async () => {
    const hold = vi.fn();
    const go = vi.fn(async () => {});
    await renewalRedirect(hold, go);
    expect(go).toHaveBeenCalledTimes(1);
    expect(hold).not.toHaveBeenCalled();
  });

  test("while it is held the client sends nothing, a read, a write or a stream, and sends again once released", async () => {
    let paused = true;
    const sent: string[] = [];
    const client = new Client({
      paused: () => paused,
      fetch: (async (url: string) => (sent.push(url), new Response("{}", { status: 200 }))) as unknown as typeof fetch,
    });
    expect(await client.read("/server")).toEqual({ kind: "discarded" });
    expect(await client.attempt("POST", "/clusters", {}, "{}")).toBe(NOT_SENT);
    expect(await client.open("/operations/op_1/events", {}, new AbortController().signal)).toBe(NOT_SENT);
    expect(sent).toEqual([]);
    // Held, not ended: the sign-in's writes are not over.
    expect(client.writesEnded).toBe(false);
    paused = false;
    await client.read("/server");
    expect(sent).toHaveLength(1);
  });

  test("while it is held every action is disabled with the reason", () => {
    const out = renderToStaticMarkup(h(ShellContext, { value: { roles: ["author"], offline: false, due: true } }, h(Action, { label: "Save", needs: ["author"], scope: "anywhere" })));
    expect(out).toContain("disabled");
    expect(out).toContain(SIGN_IN_DUE_GATE);
  });

  test("opening another page releases it into the redirect once no unsaved text is left", () => {
    expect(releasedByMove(undefined, "a", 0)).toBe(false);
    expect(releasedByMove("a", "a", 0)).toBe(false);
    expect(releasedByMove("a", "b", 1)).toBe(false);
    expect(releasedByMove("a", "b", 0)).toBe(true);
  });
});

describe("the notice", () => {
  const html = (quiet: boolean) =>
    renderToStaticMarkup(h(WritesProvider, { value: new Writes(() => PRINCIPAL) }, h(SignInDueNotice, { due: { quiet, signIn: () => {} } }))).replace(/<!-- -->/g, "").replace(/&#x27;/g, "'");

  test("names every editor holding unsaved text, says it is lost, and offers [Sign in again]", () => {
    unsaved.add("fragment f of draft d");
    unsaved.add("the marks");
    const out = html(true);
    expect(out).toContain("Your sign-in has to be renewed. Sign in again to continue. Unsaved text in fragment f of draft d and the marks is lost when you do: copy it first. Until then this page sends nothing.");
    expect(out).toContain(">Sign in again</button>");
    expect(out).toContain('role="alert"');
  });

  test("with no unsaved text left it says nothing of any", () => {
    const out = html(false);
    expect(out).toContain("Your sign-in has to be renewed. Sign in again to continue.");
    expect(out).not.toContain("Unsaved text");
    expect(out).not.toContain("sends nothing");
  });
});

describe("the unload guard on a sign-in redirect", () => {
  test("the press exempts unsaved text for that one unload only", () => {
    const writes = new Writes(() => PRINCIPAL);
    unsaved.add("the marks");
    const asked = vi.fn();
    writes.redirecting = { pressed: true, asked };
    expect(guardsUnload(writes)).toBe(false);
    expect(asked).not.toHaveBeenCalled();
    expect(guardsUnload(writes)).toBe(true);
  });

  test("the press does not exempt an open write, and the redirect is told the guard asked", async () => {
    const writes = await openWrite();
    unsaved.add("the marks");
    const asked = vi.fn();
    writes.redirecting = { pressed: true, asked };
    expect(guardsUnload(writes)).toBe(true);
    expect(asked).toHaveBeenCalledTimes(1);
    // A later reload is not that redirect.
    expect(guardsUnload(writes)).toBe(true);
    expect(asked).toHaveBeenCalledTimes(1);
  });

  test("a redirect nobody pressed does not exempt unsaved text", () => {
    const writes = new Writes(() => PRINCIPAL);
    unsaved.add("the marks");
    const asked = vi.fn();
    writes.redirecting = { pressed: false, asked };
    expect(guardsUnload(writes)).toBe(true);
    expect(asked).toHaveBeenCalledTimes(1);
  });

  test("the next press or key on a page that stayed runs the removal once", () => {
    const page = new EventTarget();
    const stayed = vi.fn();
    afterNextInput(page, stayed);
    expect(stayed).not.toHaveBeenCalled();
    page.dispatchEvent(new Event("keydown"));
    page.dispatchEvent(new Event("pointerdown"));
    page.dispatchEvent(new Event("keydown"));
    expect(stayed).toHaveBeenCalledTimes(1);
  });

  test("a cancelled wait runs nothing", () => {
    const page = new EventTarget();
    const stayed = vi.fn();
    afterNextInput(page, stayed)();
    page.dispatchEvent(new Event("pointerdown"));
    expect(stayed).not.toHaveBeenCalled();
  });
});
