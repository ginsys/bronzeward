// COMP-01, COMP-02, REC-01 (conformance/cases/) and the shell's header, navigation and states: the
// fixture page against the server that trusts the fixture issuer, or a recovery start of its
// deployment, through the injector.
import { $, $$, browser, expect } from "@wdio/globals";
import { NOT_ACCEPTED, REVOKED } from "../../src/app.tsx";
import { PRE_ENTRY, RECOVERY_START } from "../../src/recovery.tsx";
import { deprecated, incompatible } from "../../src/shell.tsx";
import { EPOCH_CHANGED, TRANSPORT_FAILURE } from "../../src/request.ts";
import { CONTROL, FIXTURE_API, FIXTURE_PAGE } from "../auth.conf.ts";
import type { Faults } from "../injector.ts";
import { absent, answered, eventually, faults, fixtureSignIn as signInAt, mint, mirrored, newEpoch, overflows, references, release, seen, settled, storageEmpty, where } from "./helpers.ts";

// These cases are about the shell's reads and its states, counted on the machine list's two reads; the root shows the cluster
// list, which reads more, so they open at the machine list (console pages §2.1, ginsys/bronzeward#1408).
const fixtureSignIn = (human: string, flags: Record<string, string> = {}, f: Faults = {}) => signInAt(human, flags, f, "/machines");

const SERVER = /^Server .+, API revision \d+$/;
const testid = (id: string) => $(`[data-testid="${id}"]`);
const nav = (title: string) => $('nav[aria-label="Main"]').$(`a=${title}`);
// The browser's own connectivity events, as the shell listens for them.
const event = (name: "offline" | "online") => browser.execute((n: string) => void dispatchEvent(new Event(n)), name);
const reads = (n: number) => browser.waitUntil(async () => (await seen()).length === n, { timeout: 10_000, timeoutMsg: `the page did not make ${n} reads` });
// A page's lists and the header's identity are read at once, so they arrive in any order: the
// server's version first, then every other read as many times as expected.
const sorted = ([first, ...rest]: string[]) => [first, ...rest.sort()];
const ordered = async () => sorted(await seen());

// Loads the page without waiting for it to settle, so a state on the way can be read.
async function load(f: Faults) {
  expect((await fetch(`${CONTROL}/next?human=h-viewer`)).ok).toBe(true);
  await faults(f);
  await browser.url(`${FIXTURE_PAGE}/`);
}

// Shown as a status message, which assistive technology announces without moving focus: the message
// carries no role of its own, and the page's one status region holds its text. Looked up again on
// each try: one state's message replaces the one before it. A failure the shell keeps above a page
// shows beside the page's own statuses, so any element with the id may carry it. A server refusal
// is announced as an alert on its own element instead (ginsys/bronzeward#815).
async function announced(id: string, text: string | RegExp, role: "status" | "alert" = "status") {
  const match = (t: string) => (typeof text === "string" ? t === text : text.test(t));
  const shown = async () => {
    for (const el of await $$(`[data-testid="${id}"]`)) {
      if (match(await el.getText().catch(() => ""))) return el;
    }
    return undefined;
  };
  await browser.waitUntil(async () => (await shown()) !== undefined, { timeout: 20_000, timeoutMsg: `${id} did not show ${String(text)}` });
  if (role === "alert") {
    expect(await (await shown())?.getAttribute("role")).toBe("alert");
    return;
  }
  expect(await (await shown())?.getAttribute("role")).toBeNull();
  await browser.waitUntil(async () => (await mirrored()).some(match), { timeout: 10_000, timeoutMsg: `the status region did not mirror ${String(text)}` });
}

describe("the shell", () => {
  it("says in words who is signed in, shows the roles GET /identity serves and no epoch, and navigates by path [step quick-start-web.3] [step quick-start-web.6] [step sign-in-and-renewal.3]", async () => {
    expect(await fixtureSignIn("h-viewer")).toMatch(SERVER);
    const res = await fetch(`${FIXTURE_API}/api/v1/identity`, { headers: { Authorization: `Bearer ${mint("h-viewer")}` } });
    const served = (await res.json()) as { roles: string[] };
    // The fixture's provider publishes no userinfo endpoint, so the page has no name to show: a person, never the subject.
    expect(await testid("principal").getText()).toBe("Signed in as a person");
    expect(await testid("roles").getText()).toBe(`Roles: ${served.roles.join(", ")}`);
    await absent(() => testid("epoch").isExisting(), "the epoch in the header");
    expect(await $("footer").getText()).toMatch(/^Client .+\. Server .+, API revision \d+$/);
    expect(await nav("Machines").getAttribute("aria-current")).toBe("page");
    await nav("Plans").click();
    await expect($("main h2")).toHaveText("Plans");
    expect(await where()).toBe(`${FIXTURE_PAGE}/plans`);
    expect(await nav("Plans").getAttribute("aria-current")).toBe("page");
    await browser.execute(() => history.back());
    await expect($("main h2")).toHaveText("Machines");
    expect(await where()).toBe(`${FIXTURE_PAGE}/machines`);
    // The server's version first (§7 item 3), the header's identity on each page, the machine list
    // and its cluster filter once the identity is shown, and each page's own list. Reads sent
    // together arrive in any order.
    await reads(9);
    const s = await seen();
    expect(s.slice(0, 2)).toEqual(["/server", "/identity"]);
    expect(s.slice(2, 4).sort()).toEqual(["/clusters", "/machines"]);
    expect(s.slice(4).sort()).toEqual(["/clusters", "/identity", "/identity", "/machines", "/plans"]);
  });

  it("the navigation is grouped and static beside the page, and its icons are decorative (ginsys/bronzeward#973) [step quick-start-web.5]", async () => {
    // A desktop window, wider than the 68 rem below which the navigation stacks; put back afterwards.
    const size = await browser.getWindowSize();
    await browser.setWindowSize(1400, Math.max(size.height, 800));
    await fixtureSignIn("h-viewer");
    const shell = await browser.execute(() => {
      const pos = (s: string) => getComputedStyle(document.querySelector(s)!).position;
      const nav = document.querySelector('nav[aria-label="Main"]')!;
      const icons = [...document.querySelectorAll("svg")];
      return {
        // 2.4.11: nothing covers a focused element, so none of these scrolls apart from the page.
        position: [pos("header"), pos("nav"), pos("main"), pos("footer")],
        groups: [...nav.querySelectorAll(".group")].map((g) => g.textContent),
        links: [...nav.querySelectorAll("a")].map((a) => a.textContent),
        // Every icon is hidden from assistive technology, has no title and no style attribute.
        icons: icons.length,
        undecorated: icons.filter((s) => s.getAttribute("aria-hidden") !== "true" || s.querySelector("title") !== null || s.hasAttribute("style")).length,
        navBesideMain: nav.getBoundingClientRect().right <= document.querySelector("main")!.getBoundingClientRect().left + 1,
      };
    });
    await browser.setWindowSize(size.width, size.height);
    expect(shell.position).toEqual(["static", "static", "static", "static"]);
    // A viewer's navigation holds every group: Records keeps Operations, Dependencies and Audit, which only Grants and Recovery leave out.
    expect(shell.groups).toEqual(["Work", "Configuration", "Records"]);
    expect(shell.links.slice(0, 2)).toEqual(["Clusters", "Machines"]);
    expect(shell.icons).toBeGreaterThan(shell.links.length);
    expect(shell.undecorated).toBe(0);
    // The test's window is wider than the 68 rem where the navigation sits beside the page.
    expect(shell.navBesideMain).toBe(true);
  });

  it("a query-only move reads the identity again under the new view", async () => {
    await fixtureSignIn("h-viewer");
    await browser.execute(() => {
      history.pushState(null, "", "/machines?cluster=c1");
      dispatchEvent(new PopStateEvent("popstate"));
    });
    // Each move reads the identity, the machine list filtered by the query, and the cluster filter's
    // list: the client discards an answer read under the old view, so every page read starts again.
    await reads(7);
    await browser.execute(() => history.back());
    await reads(10);
    const s = await seen();
    expect(s.filter((p) => p === "/identity")).toHaveLength(3);
    expect(s.filter((p) => p === "/machines")).toHaveLength(3);
    expect(s.filter((p) => p === "/clusters")).toHaveLength(3);
  });

  it("COMP-01: a server below the client's minimum API revision is refused before any other read, both revisions named [step quick-start-web.6]", async () => {
    // Revision 24, the one just below the minimum: it serves the old role names. Only GET /server is read, so no page
    // exists that could send a write, the apply page's skipStandingRules included.
    expect(await fixtureSignIn("h-viewer", {}, { revision: 24 })).toBe(incompatible(24));
    await absent(() => testid("principal").isExisting(), "the principal after the refusal");
    await absent(() => $("nav").isExisting(), "the navigation after the refusal");
    expect(await testid("server").getText()).toMatch(/^Server .+, API revision 24$/);
    expect(await seen()).toEqual(["/server"]);
  });

  it("COMP-02: a Deprecation header is shown once per page load, naming the route", async () => {
    await fixtureSignIn("h-viewer", {}, { deprecate: "/identity" });
    await announced("deprecation", deprecated("/api/v1/identity"));
    await nav("Audit").click();
    await expect($("main h2")).toHaveText("Audit");
    // The Audit page reads GET /acts on every visit. It reads GET /principals (G23) only when an act is by someone other
    // than the signed-in person, so this case waits on the acts and counts the names read apart.
    await browser.waitUntil(async () => (await seen()).includes("/acts"), { timeout: 10_000, timeoutMsg: "the Audit page did not read the acts" });
    await nav("Fragments and profiles").click();
    await expect($("main h2")).toHaveText("Fragments and profiles");
    const pages = async () => (await seen()).filter((p) => p !== "/principals");
    await browser.waitUntil(async () => (await pages()).length === 10, { timeout: 10_000, timeoutMsg: "the page did not make 10 reads besides the names" });
    expect(sorted(await pages())).toEqual(sorted([
      "/server", "/identity", "/machines", "/clusters", "/acts", "/identity", "/fragments", "/profiles", "/assignments", "/identity",
    ]));
    expect((await seen()).filter((p) => p === "/principals").length).toBeLessThanOrEqual(1);
    expect(await $$('[data-testid="deprecation"]').length).toBe(1);
  });

  it("COMP-02: a Deprecation header on the answer that refuses the sign-in is still shown", async () => {
    expect(await fixtureSignIn("h-viewer", { defect: "expired" }, { deprecate: "/server" })).toBe(NOT_ACCEPTED);
    await announced("deprecation", deprecated("/api/v1/server"));
    expect(await $$('[data-testid="deprecation"]').length).toBe(1);
    // §7 item 5: the view the refused GET /server ended the shell with still names both versions.
    expect(await $("footer").getText()).toMatch(/^Client .+\. Server unknown$/);
  });

  it("a move to another page while the server's version is read reads it again under the new page", async () => {
    // GET /server is held until released. Back/Forward moves the view, so the client discards the
    // held answer; the shell reads it again under the new page before either answers.
    await load({ held: "/server" });
    await browser.waitUntil(async () => (await seen()).includes("/server"), { timeout: 10_000, timeoutMsg: "GET /server was not asked" });
    await announced("status", "Loading the server's version");
    await browser.execute(() => {
      history.pushState(null, "", "/plans");
      dispatchEvent(new PopStateEvent("popstate"));
    });
    await browser.waitUntil(async () => (await seen()).filter((p) => p === "/server").length === 2, { timeout: 10_000, timeoutMsg: "GET /server was not asked again" });
    await release();
    await expect($("main h2")).toHaveText("Plans", { wait: 20_000 });
    expect(await testid("server").getText()).toMatch(SERVER);
  });
});

describe("the state catalogue", () => {
  it("loading", async () => {
    await load({ hold: { path: "/identity", ms: 4000 } });
    await announced("status", "Loading your identity");
    expect(await settled(FIXTURE_PAGE)).toMatch(SERVER);
  });

  it("disconnected: no answer the page can read, the server's version unknown", async () => {
    expect(await fixtureSignIn("h-viewer", {}, { redirect: "/server" })).toBe(TRANSPORT_FAILURE);
    expect(await testid("status").getAttribute("role")).toBeNull();
    expect(await mirrored()).toContain(TRANSPORT_FAILURE);
    expect(await testid("server").getText()).toBe("Server unknown");
  });

  it("disconnected: a first identity read with no answer is shown as such, not as loading or offline", async () => {
    expect(await fixtureSignIn("h-viewer", {}, { redirect: "/identity" })).toBe(TRANSPORT_FAILURE);
    await absent(() => testid("offline").isExisting(), "the offline banner after a first identity read with no answer");
    expect(await testid("server").getText()).toMatch(SERVER);
  });

  it("error: the problem in words with its detail, and a closed reference block that holds Copy and, opened, the report", async () => {
    expect(await fixtureSignIn("h-viewer", {}, { missing: "/identity" })).toBe(NOT_FOUND);
    const reference = (await references()).join("\n");
    expect(reference).toContain("Copy");
    expect(reference).toContain("Code: not-found");
    expect(reference).toContain("Request: req-injected");
    // ginsys/bronzeward#1675: opened, the report's text takes the keyboard's focus and the page gets no wider.
    expect(await browser.execute(() => {
      const block = document.querySelector<HTMLDetailsElement>('[data-testid="request-ref"]')!;
      block.open = true;
      const text = block.querySelector("pre")!;
      text.focus();
      return document.activeElement === text && text.innerText.includes("Request: req-injected");
    })).toBe(true);
    expect(await overflows()).toBe(0);
    // A long report, such as a stored document, wraps and scrolls inside the block, and the page keeps its width. The
    // injector's problem is short, so the case fills the drawn text itself.
    expect(await browser.execute(() => {
      const text = document.querySelector('[data-testid="request-ref"] > pre')!;
      text.textContent = `${"x".repeat(4000)}\n${"line\n".repeat(400)}`;
      return [text.scrollHeight > text.clientHeight, text.scrollWidth > text.clientWidth];
    })).toEqual([true, false]);
    expect(await overflows()).toBe(0);
    expect(await testid("status").getAttribute("role")).toBe("alert");
    expect(await testid("server").getText()).toMatch(SERVER);
  });

  it("offline: the last data stays under the banner until a read answers again", async () => {
    await fixtureSignIn("h-viewer");
    // The operations list answers late, so its read cannot end the offline state first.
    await faults({ redirect: "/identity", hold: { path: "/operations", ms: 8000 } });
    await nav("Operations").click();
    await announced("offline", /^Offline since \d\d:\d\d\. Showing data read at \d\d:\d\d\. Actions are disabled\.$/);
    expect(await testid("principal").getText()).toBe("Signed in as a person");
    await faults({});
    await nav("Drafts and releases").click();
    await expect($("main h2")).toHaveText("Drafts and releases");
    // The held operations read of the first step can still answer late, so the banner is read again after it ended.
    await eventually(async () => !(await testid("offline").isExisting()), "the offline banner gone after the next page's read");
    await absent(() => testid("offline").isExisting(), "the offline banner after the next page's read");
    // Changes shows the drafts list's own status too, before the releases list's.
    await browser.waitUntil(async () => (await $$('main [data-testid="status"]').map((e) => e.getText())).includes("No releases published yet."),
      { timeout: 10_000, timeoutMsg: "Changes did not show its empty releases list" });
  });

  // ginsys/bronzeward#830 (design B25, B37): one role="status" region per page, whatever the number of
  // messages. Changes shows the drafts list's status and the releases list's.
  it("a page that shows two status messages has one status region, which holds both", async () => {
    await fixtureSignIn("h-viewer");
    await nav("Drafts and releases").click();
    await expect($("main h2")).toHaveText("Drafts and releases");
    // Both lists have answered: each shows its own empty text, and the region holds both.
    await browser.waitUntil(async () => {
      const held = await mirrored();
      return held.includes("No open draft.") && held.includes("No releases published yet.");
    }, { timeout: 10_000, timeoutMsg: "the status region did not mirror both empty lists" });
    expect((await $$('[role="status"]')).length).toBe(1);
    // A change to one message must not announce them all again.
    expect(await $('[role="status"]').getAttribute("aria-atomic")).toBe("false");
    for (const el of await $$('main [data-testid="status"]')) expect(await el.getAttribute("role")).toBeNull();
  });

  it("offline: a refusal the server answers ends the banner too, and is shown", async () => {
    await fixtureSignIn("h-viewer");
    // The operations list answers late, so its read cannot end the offline state first.
    await faults({ redirect: "/identity", hold: { path: "/operations", ms: 8000 } });
    await nav("Operations").click();
    await announced("offline", /^Offline since /);
    await faults({ missing: "/identity" });
    await nav("Drafts and releases").click();
    await announced("status", NOT_FOUND, "alert");
    await absent(() => testid("offline").isExisting(), "the offline banner after a refusal the server answered");
  });

  it("offline: after a refusal the shell kept above the page, a read without answer keeps the data under the banner", async () => {
    await fixtureSignIn("h-viewer");
    await faults({ missing: "/identity" });
    await nav("Drafts and releases").click();
    await announced("status", NOT_FOUND, "alert");
    // The page's two lists have answered, and the online event's reads of them are held: an answer
    // to either would end the banner before the case looks at it.
    await browser.waitUntil(async () => (await answered("/drafts", 1)) && (await answered("/releases", 1)), { timeout: 10_000, timeoutMsg: "the lists were not read" });
    await faults({ redirect: "/identity", held: ["/drafts", "/releases"] });
    await event("online");
    // The identity answered before, so the page and the identity stay and the banner says the rest.
    await announced("offline", /^Offline since /);
    expect(await testid("principal").getText()).toBe("Signed in as a person");
    await expect($("main h2")).toHaveText("Drafts and releases");
    await release();
  });

  it("offline: the browser's offline event holds the banner over answered reads until its online event, which reads again", async () => {
    await fixtureSignIn("h-viewer");
    await event("offline");
    await announced("offline", /^Offline since /);
    await faults({ missing: "/identity" });
    await nav("Drafts and releases").click();
    await announced("status", NOT_FOUND, "alert");
    expect(await testid("offline").isExisting()).toBe(true);
    await faults({});
    await event("online");
    await expect(testid("principal")).toHaveText("Signed in as a person");
    // The online event ends the banner at once and reads again: wait until every one of those reads has answered
    // (the third identity answer, the second of each list), so a banner a late answer would bring shows in the reads below.
    await browser.waitUntil(async () => (await answered("/identity", 3)) && (await answered("/drafts", 2)) && (await answered("/releases", 2)), {
      timeout: 10_000,
      timeoutMsg: "the online event's reads did not all answer",
    });
    await eventually(async () => !(await testid("offline").isExisting()), "the offline banner gone after the online event");
    await absent(() => testid("offline").isExisting(), "the offline banner after the online event");
    // The changes page reads its two lists each time it is shown, under the refused identity too.
    await reads(10);
    expect(await ordered()).toEqual(sorted(["/server", "/identity", "/machines", "/clusters", "/identity", "/drafts", "/releases", "/identity", "/drafts", "/releases"]));
  });

  it("offline: a read an online event superseded is ignored when it completes, and the newer answer shown", async () => {
    await fixtureSignIn("h-viewer");
    await faults({ missing: "/identity" });
    await event("online");
    await announced("status", NOT_FOUND, "alert");
    // The first online event read the machine list and its cluster filter again with the identity.
    // The refusal does not unmount the page, so this one reads the three again: 7 reads, then 3 more.
    await faults({ held: "/identity", missing: "/identity" });
    await event("online");
    await reads(10);
    await faults({});
    await event("online");
    // The newer read's data replaces the refusal while the older read is still held. The header
    // keeps its principal through the refusal, so the refusal's going is what shows the newer answer.
    await browser.waitUntil(async () => !(await $("main").getText()).includes("Not read"), { timeout: 10_000, timeoutMsg: "the newer answer did not replace the refusal" });
    await expect(testid("principal")).toHaveText("Signed in as a person");
    // The held read's refusal arrives after it and must not replace it.
    await release();
    await browser.waitUntil(() => answered("/identity", 4), { timeout: 10_000, timeoutMsg: "the held read's answer did not reach the page" });
    await browser.pause(500);
    expect(await testid("principal").getText()).toBe("Signed in as a person");
    // once: read after the held read's answer reached the page (waitUntil above) and a 500 ms pause; the machine list's own state may be shown, the refusal is not.
    expect(await $("main").getText()).not.toContain("Not read");
  });

  it("offline: identity-revoked on a superseded read still ends the page with the revocation", async () => {
    await fixtureSignIn("h-viewer");
    // On a path with no view, which reads only the identity: any other read that answers would end
    // the banner.
    await browser.execute(() => {
      history.pushState(null, "", "/no-view");
      dispatchEvent(new PopStateEvent("popstate"));
    });
    await reads(5);
    await faults({ held: "/identity", revoked: "/identity" });
    await event("online");
    await reads(6);
    await faults({ redirect: "/identity" });
    await event("online");
    await reads(7);
    // The newer read lost its answer; the old read's revocation, released after it, still ends the page.
    await announced("offline", /^Offline since /);
    await release();
    await expect(testid("status")).toHaveText(REVOKED, { wait: 10_000 });
    await absent(() => testid("principal").isExisting(), "the principal after the revocation");
    expect(await $("footer").getText()).toMatch(/^Client .+\. Server unknown$/);
  });
});

// A read refused 404 by the injector, in words, with the injector's detail.
const NOT_FOUND = "Not read. This does not exist on this server. Go back to the list and check that it is still there. The server says: injected.";
const literal = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
// The page before the entry is where the entry is made, so the refusal carries no "wait for an administrator".
const INJECTED_REFUSAL = "Not read. The server refuses this until a recovery is finished. The server says: injected.";

describe("recovery", () => {
  it("REC-01: a recovery start before its entry names the process's restriction; after it, the banner, the scopes and the epoch change", async () => {
    const started = await fetch(`${CONTROL}/disposable?start=recovery`, { method: "POST" });
    expect(started.status).toBe(200);
    const at = await started.text();
    // Before the entry: GET /server refused as every request but the entry, so nothing else is read.
    // The entry form (#364) has a heading, so the page settles on its footer.
    expect(await fixtureSignIn("h-viewer", {}, { upstream: at })).toBe("Server unknown");
    await announced("status", PRE_ENTRY);
    expect(await testid("status").getAttribute("role")).toBeNull();
    // §8.2: the refusal in words, its detail and its reference block (Copy and the report) stay shown under the restriction.
    expect(await testid("problem").getText()).toMatch(/^Not read\. .+\. The server says: .+\.$/);
    expect((await references()).join("\n")).toContain("Copy");
    expect((await references()).join("\n")).toContain("Request:");
    await absent(() => testid("principal").isExisting(), "the principal under the process's restriction");
    expect(await testid("server").getText()).toBe("Server unknown");
    expect(await seen()).toEqual(["/server"]);
    // The entry, as an admin would make it (synthetic values only).
    const now = new Date(Date.now() - 60_000).toISOString();
    const entry = await fetch(`${at}/api/v1/recovery/entries`, {
      method: "POST",
      headers: { Authorization: `Bearer ${mint("h-recovery")}`, "Content-Type": "application/json", "Idempotency-Key": `rec-01-${Date.now()}-entry` },
      body: JSON.stringify({ restored: [{ family: "database", backup: "synthetic-backup-rec-01", takenAt: now }], stoppedAt: now, reason: "REC-01 synthetic restore" }),
    });
    expect(entry.status).toBe(201);
    const { epoch } = (await entry.json()) as { epoch: string };
    // The banner's first read of GET /recovery finds no answer: the banner says what it knows, and
    // the read's own state is shown under it.
    await faults({ upstream: at, redirect: "/recovery" });
    await $("button=Read again").click();
    await expect($("main h2")).toHaveText("Machines");
    await announced("epoch-changed", `${EPOCH_CHANGED}.`);
    await announced("recovery", `Recovery mode. Drafts can be edited. ${RECOVERY_START}`);
    await announced("recovery-read", TRANSPORT_FAILURE);
    // The next page reads it again.
    await faults({ upstream: at });
    await nav("Drafts and releases").click();
    await eventually(async () => !(await testid("recovery-read").isExisting()), "the banner's read state gone after the next page's read");
    await absent(() => testid("recovery-read").isExisting(), "the banner's read state after the next page's read");
    await announced("recovery", new RegExp(`^Recovery mode since \\d\\d:\\d\\d\\. No machine scopes\\. Drafts can be edited\\. ${literal(RECOVERY_START)}$`));
    expect(await testid("server").getText()).toMatch(SERVER);
    // The process restarts for recovery again, under the same epoch: whichever of the page's next
    // reads meets its refusal first, nothing read before stays shown, the other read's late answer
    // included, and the page reads again on request.
    const since = new RegExp(`^Recovery mode since \\d\\d:\\d\\d\\.`);
    for (const [refused, late, page] of [["/recovery", "/identity", "Machines"], ["/identity", "/recovery", "Drafts and releases"]] as const) {
      await faults({ upstream: at, processRefused: [refused, "/server"], held: late });
      await nav(page).click();
      await announced("status", PRE_ENTRY);
      expect(await testid("problem").getText()).toBe(INJECTED_REFUSAL);
      await announced("recovery", `Recovery mode. Drafts can be edited. ${RECOVERY_START}`);
      await absent(() => testid("principal").isExisting(), "the principal while the late read is held");
      await release();
      await browser.pause(500);
      // once: read after the late read was released and a 500 ms pause.
      expect(await testid("principal").isExisting()).toBe(false);
      expect(await testid("recovery").getText()).toBe(`Recovery mode. Drafts can be edited. ${RECOVERY_START}`);
      await faults({ upstream: at });
      await $("button=Read again").click();
      await expect(testid("principal")).toHaveText("Signed in as a person");
      await announced("recovery", since);
    }
  });

  it("REC-01: an open page whose next read meets the process's refusal, under the same epoch, shows the state before the entry and reads again on request", async () => {
    await fixtureSignIn("h-viewer");
    // A restart for recovery keeps the epoch until the entry: the injected refusal carries none.
    await faults({ processRefused: ["/identity", "/server"] });
    await nav("Drafts and releases").click();
    await announced("status", PRE_ENTRY);
    expect(await testid("problem").getText()).toBe(INJECTED_REFUSAL);
    await absent(() => testid("principal").isExisting(), "the principal after the process's refusal");
    expect(await testid("server").getText()).toBe("Server unknown");
    // The changes page's own lists, its releases and its drafts, may arrive before or after the
    // identity.
    expect((await seen()).filter((p) => p !== "/releases" && p !== "/drafts").slice(-2)).toEqual(["/identity", "/server"]);
    await faults({});
    await $("button=Read again").click();
    await expect(testid("principal")).toHaveText("Signed in as a person");
    expect(await testid("server").getText()).toMatch(SERVER);
  });
});

// Where the keyboard is: the body (focus lost), the page's own `main` (where a path change puts it), a control inside the page, or
// a control outside it, by its text.
const focusAt = () =>
  browser.execute(() => {
    const a = document.activeElement;
    if (a === null || a === document.body) return "the body";
    if (a.id === "main") return "main";
    return a.closest("main") !== null ? "a control of the page" : `outside the page: ${a.textContent}`;
  });

describe("focus after an epoch change (ginsys/bronzeward#1121)", () => {
  let at: string;
  // A new epoch supersedes the deployment it is committed in, so each case starts its own and the order cannot matter.
  beforeEach(async () => {
    const res = await fetch(`${CONTROL}/disposable?start=normal`, { method: "POST" });
    expect(res.status).toBe(200);
    at = await res.text();
  });

  // A new epoch is committed in the deployment, and the shell reads again as it does when the connection is back: its read meets
  // the new epoch, the page is replaced by the wait for the server, and then read again.
  async function epochChange() {
    await newEpoch();
    await announced("epoch-changed", `${EPOCH_CHANGED}.`);
    await expect($("main h2")).toHaveText("Machines");
  }

  it("FOC-01: focus on a control of the page goes to the page's main when the epoch changes, never to the body", async () => {
    await fixtureSignIn("h-viewer", {}, { upstream: at });
    for (let i = 0; i < 60 && (await focusAt()) !== "a control of the page"; i++) await browser.keys("Tab");
    expect(await focusAt()).toBe("a control of the page");
    await epochChange();
    expect(await focusAt()).toBe("main");
  });

  it("FOC-02: focus on a control outside the page stays there when the epoch changes", async () => {
    await fixtureSignIn("h-viewer", {}, { upstream: at });
    // The header's button is drawn through the reads; the navigation is not, so it would not keep its place.
    await browser.execute(() => document.querySelector<HTMLElement>("header button")?.focus());
    expect(await focusAt()).toBe("outside the page: Sign out");
    await epochChange();
    expect(await focusAt()).toBe("outside the page: Sign out");
  });
});

afterEach(storageEmpty);
