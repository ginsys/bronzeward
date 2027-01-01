import { describe, expect, test, vi } from "vitest";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createNames, namesOf } from "./principals.ts";
import { ADOPTED, advanced, advanceReads, countingSettle, at, attribution, details, EITHER, type Entry, FROZEN, HEALTH, keepW3, kept, keptW3, latestUnread, lostSince, MachineShown, nextTimeline, NO_KEEP, positionShown, type Observation, Observations, pacer, POLL_MS, polled, queued, readLater, readOlder, recovery, sentences, stepAdvance, type Timeline, TimelineRows, UNREAD, type W3Kept } from "./machine.tsx";
import { type ShellEvents, ShellReads } from "./shell.tsx";
import { type Load, type Reads, ReadsProvider, RESTARTED } from "./list.tsx";
import type { Machine } from "./machines.tsx";
import type { Position } from "./nextstep.tsx";
import type { ReadResult } from "./request.ts";

// Synthetic machine and observation reads, as the generated types describe them.
const machine = (over: Partial<Machine>): Machine => ({
  id: "mch_a", cluster: "cl_a", name: null, role: null, hardware: { smbiosUuid: null, talosNodeId: "node-a", serial: null }, platform: "metal", talosEndpoint: "10.5.0.2:50000",
  desired: "rel_new", applied: { release: "rel_new", source: "operation", importBase: null }, pendingConvergence: false, formOnly: false, contentEqual: false, shouldRunVersion: null, runsVersion: null, runsAsImported: false, runningTalos: null,
  observed: { observation: "obs_a", at: "2026-10-26T09:46:00Z", release: "rel_new" }, frozen: false, scopeState: "normal", openDrift: null, ...over,
});
const observation = (id: string, basis: number, at: string, unread: Observation["unread"] = {}): Observation => ({
  id, machine: "mch_a", basis, revision: basis + 1, purpose: "scheduled", publicationGeneration: null, plan: null, operation: null,
  endpoint: "10.5.0.2:50000", controller: "ctl_a", startedAt: at, at, access: null, smbiosUuid: null, talosNodeId: "node-a",
  talosClusterId: null, assignmentEvidence: null, runningVersion: null, resourceVersion: null, health: null, unread,
});
const T = at;
const READ = "2026-10-26T09:46:00Z";
const obsA = observation("obs_a", 4, READ);
const drift = { revision: 3, observation: "obs_k", lastObservation: "obs_a", lateLanding: null };
const opened = observation("obs_k", 2, "2026-10-26T09:41:00Z");
// The page's order when a read failed: the page header (title, identifier line, actions), the note's line and disclosure, the failure, then the
// Status panel that starts with the machine's cluster line (the console layout, ginsys/bronzeward#1263).
const STATUS_AFTER_FAILURE = /<h2>Machine 10\.5\.0\.2<\/h2>.*?<\/details>FAILED<div class="start"><span><button[^>]*>Edit what it gets<\/button>.*?<\/div>(?:<section class="panel" aria-label="Configuration it would receive">.*?<\/section>)?<section class="panel" aria-label="Machine status"><div class="panel-head"><h3>Status<\/h3><\/div><p><a href="\/clusters\/cl_a"/;

describe("journeys §2.4 status sentences, field by field", () => {
  test("observed = applied, by an operation", () => {
    expect(sentences(machine({}), [obsA])).toEqual([`The configuration read at ${T(READ)} is attributed to (name not read), which is the Applied release (by operation).`, HEALTH]);
  });

  test("applied by adoption, with desired = applied.release and without", () => {
    const adopted = { release: "rel_new", source: "adoption", importBase: null };
    expect(sentences(machine({ applied: adopted }), [obsA])).toEqual([expect.stringContaining("(by adoption)"), ADOPTED, EITHER, HEALTH]);
    expect(sentences(machine({ applied: adopted, desired: "rel_next" }), [obsA])).toEqual([
      expect.stringContaining("(by adoption)"), ADOPTED, "The selected release (name not read) carries this machine's applied configuration unchanged.", HEALTH,
    ]);
  });

  test("pendingConvergence, applied not null and applied null", () => {
    expect(sentences(machine({ desired: "rel_next", pendingConvergence: true }), [obsA])).toContain(
      "Release not applied yet: the configuration of the selected release (name not read) for this machine differs from what Bronzeward applied.");
    expect(sentences(machine({ applied: null, pendingConvergence: true, observed: null }), [])).toEqual([
      "No configuration read recorded.", "Not applied or adopted by Bronzeward.", "Release not applied yet: the selected release (name not read) has not been applied to this machine.", HEALTH,
    ]);
  });

  test("formOnly says the release differs in form only and what the first apply does", () => {
    const adopted = { release: "rel_new", source: "adoption", importBase: null };
    const out = sentences(machine({ applied: adopted, pendingConvergence: true, formOnly: true }), [obsA]);
    expect(out).toContain("Adopted. Same settings; the first apply replaces the node's own text.");
    expect(out.join(" ")).not.toContain("differs from what Bronzeward applied");
    // A release published since the adoption is not the adopted one, and the longer sentence still says what differs.
    expect(sentences(machine({ desired: "rel_next", applied: adopted, pendingConvergence: true, formOnly: true }), [obsA]))
      .toContain("Differs in form only (comments and encoding): the selected release (name not read) for this machine. The release has the same documents, keys and values as the configuration Bronzeward adopted from the machine. The first apply sends the release's text, without the comments of the adopted configuration.");
  });

  test("contentEqual says the release holds the same settings, written differently, and nothing needs applying", () => {
    const out = sentences(machine({ desired: "rel_next", contentEqual: true }), [obsA]);
    expect(out).toContain("The selected release (name not read) holds the same settings as the configuration Bronzeward applied and is written differently (quoting, say). Nothing needs applying.");
    expect(out.join(" ")).not.toContain("carries this machine's applied configuration unchanged");
    // With an open drift the row adds nothing, and a release not applied yet wins over it.
    expect(sentences(machine({ desired: "rel_next", contentEqual: true, openDrift: drift }), [obsA, opened]).join(" ")).not.toContain("same settings");
    expect(sentences(machine({ desired: "rel_next", contentEqual: true, pendingConvergence: true }), [obsA]).join(" ")).not.toContain("same settings");
  });

  test("openDrift is the only authority for drift, even when the read equals the selected release", () => {
    const m = machine({ desired: "rel_next", openDrift: drift, pendingConvergence: true, observed: { observation: "obs_a", at: READ, release: "rel_next" } });
    expect(sentences(m, [obsA, opened])).toEqual([
      `Changed on the machine since ${T(opened.at)}: a read differed from what Bronzeward last verified ((name not read)).`, "It equals the selected release; that does not close the drift.", HEALTH,
    ]);
    // observed = applied does not hide an open drift record.
    expect(sentences(machine({ openDrift: drift }), [obsA, opened])[0]).toMatch(/^Changed on the machine since/);
  });

  test("no open drift and a read matching neither", () => {
    expect(sentences(machine({ observed: { observation: "obs_a", at: READ, release: null } }), [obsA])[0]).toBe(
      `The configuration read at ${T(READ)} matched neither Applied nor Desired, and no drift is open; an operation may hold the machine. See the timeline.`);
  });

  test("no open drift and a read equal to the selected release, not the Applied one: an operation holds the machine", () => {
    const m = machine({ desired: "rel_next", pendingConvergence: true, observed: { observation: "obs_a", at: READ, release: "rel_next" } });
    expect(sentences(m, [obsA])[0]).toBe(`The configuration read at ${T(READ)} is attributed to the selected release (name not read).`);
  });

  test("a later read that could not read, named by its causes; an earlier one or a complete one is not", () => {
    const late = observation("obs_p", 5, "2026-10-26T09:51:00Z", { configDigest: { code: "unreachable", cause: "node unreachable" } });
    expect(sentences(machine({}), [obsA, late])).toContain(`The latest read at ${T(late.at)} could not read: configDigest (node unreachable).`);
    const early = observation("obs_e", 3, "2026-10-26T09:40:00Z", { configDigest: { cause: "node unreachable" } });
    expect(latestUnread(machine({}), [obsA, early])).toBeUndefined();
    expect(latestUnread(machine({}), [obsA, observation("obs_q", 6, READ)])).toBeUndefined();
  });

  test("a configuration that the server's library cannot load says what to do, not its code", () => {
    const late = observation("obs_p", 5, "2026-10-26T09:51:00Z", { configuration: { cause: "machine-config-undecodable" } });
    expect(sentences(machine({}), [obsA, late])).toContain(`The latest read at ${T(late.at)} could not read: configuration (the machine answered, but this server's Talos library cannot load its configuration; repair it with talosctl, or run a Bronzeward release whose Talos library loads it).`);
  });

  test("#423 C1: a read's time carries its date, so reads at the same time on different days differ", () => {
    expect(T("2026-10-26T09:46:00Z")).not.toBe(T("2026-10-25T09:46:00Z"));
    expect(T(READ)).toMatch(/^2026-10-2[5-7] \d\d:\d\d$/);
  });

  test("#423 C2: what a read could not read is named field by field, causes shared or not", () => {
    const both = observation("obs_p", 5, "2026-10-26T09:51:00Z", { configDigest: { cause: "none-bound" }, health: { cause: "none-bound" } });
    expect(sentences(machine({}), [obsA, both])).toContain(`The latest read at ${T(both.at)} could not read: configDigest (none-bound); health (none-bound).`);
  });

  test("#423 C3: a read observed names that the observations do not hold yet makes no older read the latest", () => {
    const late = observation("obs_p", 5, "2026-10-26T09:51:00Z", { configDigest: { cause: "node unreachable" } });
    const m = machine({ observed: { observation: "obs_z", at: "2026-10-26T09:56:00Z", release: "rel_new" } });
    expect(latestUnread(m, [obsA, late])).toBeUndefined();
    // Without an observed read every unread read is newer.
    expect(latestUnread(machine({ observed: null }), [late])).toBe(late);
  });

  test("#423 C5: the observed read's attribution, apart from the drift sentences", () => {
    expect(renderToStaticMarkup(attribution(null))).toBe("matches neither Applied nor Desired");
    // A release links to its view, by its title once read (static markup reads nothing, so the identifier stands in).
    const reads = { go: () => {}, client: { read: async () => ({ kind: "refused", status: 404, problem: null }) }, settle: () => false, undropped: () => () => true, view: "v", again: 0 } as unknown as Reads;
    expect(renderToStaticMarkup(createElement(ReadsProvider, { value: reads }, attribution("rel_new")))).toBe('attributed to <a href="/releases/rel_new">name unavailable</a>');
  });

  test("nothing applied, selected or read, and frozen: no time shown", () => {
    const s = sentences(machine({ applied: null, desired: null, observed: null, frozen: true }), []);
    expect(s).toEqual(["No configuration read recorded.", "Not applied or adopted by Bronzeward.", "No release selected.", FROZEN, HEALTH]);
    expect(s.join(" ")).not.toMatch(/\d\d:\d\d/);
  });

  test("never healthy: every combination ends with Health: not checked", () => {
    for (const m of [machine({}), machine({ openDrift: drift }), machine({ applied: null, observed: null })]) {
      const s = sentences(m, [obsA, opened]);
      expect(s.at(-1)).toBe(HEALTH);
      expect(s.join(" ")).not.toMatch(/healthy|converged|fresh/i);
    }
  });
});

// A client over a list of answers, recording each path read.
function client(answers: ReadResult<unknown>[]) {
  const paths: string[] = [];
  return { paths, read: <T,>(path: string) => (paths.push(path), Promise.resolve(answers.shift() as ReadResult<T>)) };
}
const page = (items: number[], next?: string, tail?: string): ReadResult<unknown> => ({
  kind: "ok", data: { items, ...(next === undefined ? {} : { next }), ...(tail === undefined ? {} : { tail }) },
});
const restart: ReadResult<unknown> = { kind: "restart", problem: { type: "urn:bronzeward:problem:cursor-invalid", title: "Cursor invalid", status: 400 } };
// A timeline read, newest first, with its cursors.
// A read no newer one has superseded.
const on = () => true;
const shown = (items: number[], older?: string, tail?: string, restarted = false): Timeline<number> => ({ items, older, tail, read: true, restarted });

describe("the timeline: newest page, Load older and the poll (client contracts §8.6 item 6)", () => {
  test("the first read is the newest page, in one request with order=newest, shown as answered", async () => {
    const c = client([page([5, 4, 3], "o3", "t5")]);
    expect(await readLater(c, "/t", UNREAD)).toEqual({ kind: "ok", data: shown([5, 4, 3], "o3", "t5") });
    expect(c.paths).toEqual(["/t?order=newest"]);
  });

  test("Load older appends the older page, read with order=newest from the page's next", async () => {
    const c = client([page([2, 1], "o1", "t6")]);
    // The answer's tail is the poll's to follow, not Load older's.
    expect(await readOlder(c, "/t", shown([5, 4, 3], "o3", "t5"), on)).toEqual({ kind: "ok", data: shown([5, 4, 3, 2, 1], "o1", "t5") });
    expect(c.paths).toEqual(["/t?order=newest&cursor=o3"]);
  });

  test("the end of the timeline: a page without next leaves nothing older, so Load older is not offered", async () => {
    const c = client([page([2, 1], undefined, "t5")]);
    const res = await readOlder(c, "/t", shown([5, 4, 3], "o3", "t5"), on);
    expect(res).toEqual({ kind: "ok", data: shown([5, 4, 3, 2, 1], undefined, "t5") });
    // Nothing is read once the start is shown, and a first page without next is the whole timeline.
    expect(await readOlder(c, "/t", shown([1]), on)).toEqual({ kind: "ok", data: shown([1]) });
    expect(c.paths).toEqual(["/t?order=newest&cursor=o3"]);
    expect(await readLater(client([page([1], undefined, "t1")]), "/t", UNREAD)).toEqual({ kind: "ok", data: shown([1], undefined, "t1") });
  });

  test("review C1: Load older before a new view's newest page answered reads nothing and replaces nothing shown", async () => {
    const c = client([page([1], undefined, "t1")]);
    const res = await readOlder(c, "/t", UNREAD, on);
    expect(res).toEqual({ kind: "discarded" });
    expect(c.paths).toEqual([]);
    expect(nextTimeline(UNREAD, res)).toBe(UNREAD);
  });

  test("the poll reads on from tail in oldest order, follows next, keeps the last page's tail and shows later entries first", async () => {
    const c = client([page([4, 5], "c5", "t5"), page([6], undefined, "t6"), page([], undefined, "t6")]);
    const first = await readLater(c, "/t", shown([3, 2], "o2", "t3"));
    expect(first).toEqual({ kind: "ok", data: shown([6, 5, 4, 3, 2], "o2", "t6") });
    expect(await readLater(c, "/t", (first as { data: Timeline<number> }).data)).toEqual(first);
    expect(c.paths).toEqual(["/t?cursor=t3", "/t?cursor=c5", "/t?cursor=t6"]);
  });

  test("no tail while the machine has none: the poll reads from the start", async () => {
    const c = client([page([1, 2], undefined, "t2")]);
    expect(await readLater(c, "/t", shown([]))).toEqual({ kind: "ok", data: shown([2, 1], undefined, "t2") });
    expect(c.paths).toEqual(["/t"]);
  });

  test("a refused cursor reads the newest page again, once, for the poll and for Load older", async () => {
    const c = client([restart, page([9], "o9", "t9"), restart, page([9], "o9", "t9")]);
    expect(await readLater(c, "/t", shown([1, 2], undefined, "old"))).toEqual({ kind: "ok", data: shown([9], "o9", "t9", true) });
    expect(await readOlder(c, "/t", shown([2], "old", "t2"), on)).toEqual({ kind: "ok", data: shown([9], "o9", "t9", true) });
    expect(c.paths).toEqual(["/t?cursor=old", "/t?order=newest", "/t?order=newest&cursor=old", "/t?order=newest"]);
    expect(await readLater(client([restart]), "/t", UNREAD)).toMatchObject({ kind: "refused", status: 400 });
    expect(await readLater(client([{ kind: "transport" }]), "/t", UNREAD)).toEqual({ kind: "transport" });
  });

  test("a restarted timeline says so (PAGE-02) through the reads after it; a first read does not", async () => {
    const c = client([restart, page([9], "o9", "t9"), page([10], undefined, "t10"), page([8], undefined, "t10")]);
    const res = await readLater(c, "/t", shown([1], undefined, "old"));
    expect(res).toMatchObject({ kind: "ok", data: { restarted: true } });
    const later = await readLater(c, "/t", (res as { data: Timeline<number> }).data);
    expect(later).toEqual({ kind: "ok", data: shown([10, 9], "o9", "t10", true) });
    expect(await readOlder(c, "/t", (later as { data: Timeline<number> }).data, on)).toEqual({ kind: "ok", data: shown([10, 9, 8], undefined, "t10", true) });
    expect(await readLater(client([page([1], undefined, "t1")]), "/t", UNREAD)).toMatchObject({ kind: "ok", data: { restarted: false } });
  });

  test("#424 item 1: the timeline and the observations each show the shared restart notice after a restart (PAGE-02), and not before", () => {
    const notice = (testid: string) => `<p data-testid="${testid}">${RESTARTED.replace(/'/g, "&#x27;")}</p>`;
    const rows = (restarted: boolean) => renderToStaticMarkup(createElement(TimelineRows, { tl: { ...UNREAD, read: true, restarted }, older: undefined, busy: false }));
    const observations = (restarted: boolean) => renderToStaticMarkup(createElement(Observations, { read: { items: [], next: undefined, restarted } }));
    expect(rows(true)).toContain(notice("timeline-restarted"));
    expect(observations(true)).toContain(notice("observations-restarted"));
    expect(rows(false)).not.toContain(RESTARTED.slice(0, 20));
    expect(observations(false)).not.toContain(RESTARTED.slice(0, 20));
  });

  test("#424 item 1: the observations' restart notice stays through the reads again after it, and goes with the view", () => {
    const flag = (o: { restarted: boolean }) => o.restarted;
    const ok = (restarted: boolean) => ({ kind: "ok" as const, data: { items: [], next: undefined, restarted } });
    const after = kept(kept(undefined, ok(true), "v", flag), ok(false), "v", flag);
    expect(after.restarted).toBe(true);
    expect(kept(after, ok(false), "w", flag).restarted).toBe(false);
    expect(kept(kept(undefined, ok(false), "v", flag), ok(false), "v", flag).restarted).toBe(false);
    // A view that changes only the query first shows the old view's answer: its flag stays behind.
    const old = ok(true);
    const moved = kept(kept(kept(undefined, old, "v", flag), old, "w", flag), ok(false), "w", flag);
    expect(moved.restarted).toBe(false);
  });

  test("#424: W3 shows a read again's failure above the data kept, and the observations' notice from what is kept", () => {
    const m = machine({ frozen: true });
    const read = { items: [obsA], next: undefined, restarted: false };
    const failed = { kind: "unavailable" as const, status: 503, problem: null };
    const reads = { go: () => {}, failure: () => "FAILED", client: {} } as unknown as Reads;
    const out = renderToStaticMarkup(createElement(ReadsProvider, { value: reads }, createElement(MachineShown, {
      id: "mch_a", m: failed, obs: { kind: "ok", data: read }, km: { view: "v", data: m, restarted: false }, ko: { view: "v", data: read, restarted: true },
      tl: { kind: "ok", data: { ...UNREAD, read: true } }, kt: { view: "v", data: { ...UNREAD, read: true }, restarted: false }, older: undefined, busy: false,
    })));
    expect(out).toMatch(STATUS_AFTER_FAILURE);
    expect(out).toContain(FROZEN);
    expect(out).toContain('data-testid="observations-restarted"');
  });

  test("#424 item 2: a read again that fails, its 503 retries spent too, keeps the last answer under it; a new path, view or a dropped read keeps nothing", () => {
    const shown = kept(undefined, { kind: "ok", data: machine({ frozen: true }) }, "v");
    const failed = kept<Machine>(shown, { kind: "unavailable", status: 503, problem: null }, "v");
    expect(failed.data).toEqual(machine({ frozen: true }));
    expect(kept<Machine>(failed, { kind: "refused", status: 404, problem: null }, "v").data).toEqual(machine({ frozen: true }));
    expect(kept<Machine>(failed, { kind: "ok", data: machine({}) }, "v").data).toEqual(machine({}));
    expect(kept<Machine>(failed, { kind: "unavailable", status: 503, problem: null }, "w").data).toBeUndefined();
    expect(kept<Machine>(failed, { kind: "loading" }, "v").data).toBeUndefined();
    expect(kept<Machine>(failed, { kind: "dropped", failed: { kind: "transport" } }, "v").data).toBeUndefined();
    // A view that changes only the query first shows the old view's answer; a failure then keeps none of it.
    const old = { kind: "ok" as const, data: machine({ frozen: true }) };
    expect(kept<Machine>(kept(kept(undefined, old, "v"), old, "w"), { kind: "unavailable", status: 503, problem: null }, "w").data).toBeUndefined();
  });

  test("#424: W3 keeps the machine under a failure and the observations' restart flag, each from its own read", () => {
    const list = (restarted: boolean) => ({ kind: "ok" as const, data: { items: [obsA], next: undefined, restarted } });
    const tl = { kind: "ok" as const, data: { ...UNREAD, read: true } };
    const first = keptW3(undefined, { kind: "ok", data: machine({ frozen: true }) }, list(true), tl, "v");
    const [km, ko] = keptW3(first, { kind: "unavailable", status: 503, problem: null }, list(false), tl, "v");
    expect(km.data).toEqual(machine({ frozen: true }));
    expect(ko.restarted).toBe(true);
  });

  // The counter's steps only: MachineItem's wiring of them is not rendered here (no DOM renderer).
  test("#424 item 2, the read-again counter: advances faster than one read again do not abandon it; one more read again follows when all its reads settle", () => {
    const k = "v\n0";
    const s = (settled: number, key = k) => ({ key, settled });
    const run = (events: Parameters<typeof stepAdvance>[1][], from = advanceReads(k)) => events.reduce(stepAdvance, from);
    // The first page's three reads (the machine, its observations and its position) settle; the first advance then reads again.
    const first = run([s(0), s(0), s(0), "advance"]);
    expect(first).toEqual({ key: k, n: 1, left: 3, dirty: false });
    // Three more advances while the read again is in flight: it stays the one in flight.
    const busy = run([s(0), s(0), s(0), "advance", "advance", "advance", "advance"]);
    expect(busy.n).toBe(1);
    // A late answer from an earlier read counts for nothing; the read again's own three complete it.
    const done = run([s(0), s(1), s(1)], busy);
    expect(done).toEqual({ key: k, n: 1, left: 1, dirty: true });
    expect(stepAdvance(done, s(1))).toEqual({ key: k, n: 2, left: 3, dirty: false });
    // With no advance meanwhile, it ends there.
    expect(run([s(0), s(0), s(0), "advance", s(1), s(1), s(1)])).toEqual({ key: k, n: 1, left: 0, dirty: false });
  });

  test("#424 item 2, the read-again counter: a new view or read again of the page counts only its own reads", () => {
    const k = "v\n0";
    const run = (events: Parameters<typeof stepAdvance>[1][], from = advanceReads(k)) => events.reduce(stepAdvance, from);
    // A read again in flight with one more marked, then the page reads again (a new key).
    const moved = run([{ key: k, settled: 0 }, { key: k, settled: 0 }, { key: k, settled: 0 }, "advance", "advance", { key: "v\n1" }]);
    expect(moved).toEqual({ key: "v\n1", n: 1, left: 3, dirty: false });
    // The earlier key's three reads still settle: they neither complete the new reads nor start another.
    const late = run([{ key: k, settled: 1 }, { key: k, settled: 1 }, { key: k, settled: 1 }], moved);
    expect(late).toBe(moved);
    // An advance while the new key's reads are in flight waits for them.
    const waiting = run(["advance", { key: "v\n1", settled: 1 }, { key: "v\n1", settled: 1 }], moved);
    expect(waiting).toEqual({ key: "v\n1", n: 1, left: 1, dirty: true });
    expect(stepAdvance(waiting, { key: "v\n1", settled: 1 })).toEqual({ key: "v\n1", n: 2, left: 3, dirty: false });
    // The same key again changes nothing.
    expect(stepAdvance(moved, { key: "v\n1" })).toBe(moved);
  });

  test("#424 item 2, the read-again counter: a read from an earlier visit to the same view settles on the page but counts for nothing", () => {
    // A, then B, then A again with no advance: the key and read again are A's first visit's.
    const k = "A\n0";
    let a = stepAdvance(stepAdvance(advanceReads(k), { key: "B\n0" }), { key: k });
    const outer: unknown[] = [];
    const settle = countingSettle((res) => outer.push(res) < 0, (e) => (a = stepAdvance(a, e)), k, a.n);
    const res = { kind: "ok", status: 200, data: {} } as unknown as Parameters<typeof settle>[0];
    // The first visit's three reads settle late: the page still takes all three, the count does not move.
    settle(res, () => {}, () => false, () => false);
    settle(res, () => {}, () => false, () => false);
    settle(res, () => {}, () => false, () => false);
    expect(outer).toHaveLength(3);
    expect(a).toEqual({ key: k, n: 0, left: 3, dirty: false });
    // The return visit's own three reads count.
    settle(res, () => {}, () => true, () => false);
    settle(res, () => {}, () => true, () => false);
    settle(res, () => {}, () => true, () => false);
    expect(a).toEqual({ key: k, n: 0, left: 0, dirty: false });
  });

  // G23: the timeline shows principals, and their names are read under the page's own settle. The page counts
  // exactly three reads (the machine, its observations, its position), so the names read must not be a fourth.
  test("the page counts three reads and not the names read of a principal its timeline shows", async () => {
    const k = "A\n0";
    let a = advanceReads(k);
    const outer: unknown[] = [];
    const settle = countingSettle((res) => outer.push(res) < 0, (e) => (a = stepAdvance(a, e)), k, a.n);
    const id = `idn_${"a".repeat(26)}`;
    const names = createNames(async () => ({ kind: "ok", data: { items: [{ id, kind: "human", issuer: "https://idp.example", subject: "ada", display: null, service: null }] } }));
    names.want("g", [id], (res) => void settle(res, () => {}, () => true, () => false));
    await names.idle();
    // The machine and its observations settled: one read is left. A names read answered meanwhile counts for none.
    const res = { kind: "ok", status: 200, data: {} } as unknown as Parameters<typeof settle>[0];
    settle(res, () => {}, () => true, () => false);
    settle(res, () => {}, () => true, () => false);
    expect(a).toEqual({ key: k, n: 0, left: 1, dirty: false });
    expect(outer).toHaveLength(2);
  });

  test("#424 item 1: the timeline's restart notice stays through a read again in the same view, and goes with the view", () => {
    const m = { kind: "ok" as const, data: machine({}) };
    const obs = { kind: "ok" as const, data: { items: [], next: undefined, restarted: false } };
    // A read again (back online, the operator's read again) reads the timeline from its newest page: no restart.
    const tl = (restarted: boolean) => ({ kind: "ok" as const, data: { ...UNREAD, read: true, restarted } });
    const after = keptW3(keptW3(undefined, m, obs, tl(true), "v"), m, obs, tl(false), "v");
    expect(after[2].restarted).toBe(true);
    const reads = { go: () => {}, failure: () => "FAILED", client: {} } as unknown as Reads;
    const out = renderToStaticMarkup(createElement(ReadsProvider, { value: reads }, createElement(MachineShown, {
      id: "mch_a", m, obs, km: after[0], ko: after[1], tl: tl(false), kt: after[2], older: undefined, busy: false,
    })));
    expect(out).toContain('data-testid="timeline-restarted"');
    expect(keptW3(after, m, obs, tl(false), "w")[2].restarted).toBe(false);
  });

  test("ginsys/bronzeward#857: the Applied release's import base links to its summary; a machine with none says none", () => {
    const ibr = "ibr_2xxaaaaaaaaaaaaaaaaaaaqa4m";
    const reads = { go: () => {}, failure: () => "FAILED", client: {} } as unknown as Reads;
    const shown = (m: Machine) => renderToStaticMarkup(createElement(ReadsProvider, { value: reads }, createElement(MachineShown, {
      id: "mch_a", m: { kind: "ok", data: m }, obs: { kind: "ok", data: { items: [obsA], next: undefined, restarted: false } },
      km: { view: "v", data: undefined, restarted: false }, ko: { view: "v", data: undefined, restarted: false },
      tl: { kind: "ok", data: { ...UNREAD, read: true } }, kt: { view: "v", data: { ...UNREAD, read: true }, restarted: false }, older: undefined, busy: false,
    })));
    expect(shown(machine({ applied: { release: "rel_new", source: "adoption", importBase: ibr } }))).toContain(
      `<dt>Import base</dt><dd data-testid="import-base"><a href="/import-base-revisions/${ibr}">Imported configuration</a></dd>`);
    expect(shown(machine({ applied: { release: "rel_new", source: "operation", importBase: null } }))).toContain('<dt>Import base</dt><dd data-testid="import-base">none</dd>');
    expect(shown(machine({ applied: null }))).toContain('<dt>Import base</dt><dd data-testid="import-base">none</dd>');
  });

  test("ginsys/bronzeward#879: the next-step line follows the position answer's own recovery mode, and a read without answer draws no line", () => {
    const reads = { go: () => {}, failure: () => "FAILED", client: {} } as unknown as Reads;
    const body = { machine: machine({ scopeState: "normal" }), ingestion: null, draft: null, plan: { id: "pln_1", state: "approved", operation: "adopt", release: "rel_new", approvalCurrent: true, createdAt: READ, expiresAt: READ }, operation: null, rolloutHeldBy: null, step: "awaiting-dispatch" } as unknown as Position;
    const line = (pos: Load<Position>) => {
      const { position, recovery } = positionShown(pos);
      return renderToStaticMarkup(createElement(ReadsProvider, { value: reads }, createElement(MachineShown, {
        id: "mch_a", m: { kind: "ok", data: machine({}) }, obs: { kind: "ok", data: { items: [obsA], next: undefined, restarted: false } },
        km: { view: "v", data: undefined, restarted: false }, ko: { view: "v", data: undefined, restarted: false },
        tl: { kind: "ok", data: { ...UNREAD, read: true } }, kt: { view: "v", data: { ...UNREAD, read: true }, restarted: false }, older: undefined, busy: false, position, recovery,
      })));
    };
    // The answer served in recovery mode holds a `normal` scope; one served outside it does not, whatever the shell's mode is now.
    expect(line({ kind: "ok", data: body, recoveryMode: true })).toContain("the server is in recovery mode");
    expect(line({ kind: "ok", data: body })).not.toContain("recovery mode");
    expect(line({ kind: "transport" })).not.toContain('data-testid="next-step"');
    expect(line({ kind: "loading" })).not.toContain('data-testid="next-step"');
  });

  test("#424: a machine read again that fails shows its failure even when the observations keep nothing", () => {
    const reads = { go: () => {}, failure: () => "FAILED", client: {} } as unknown as Reads;
    const out = renderToStaticMarkup(createElement(ReadsProvider, { value: reads }, createElement(MachineShown, {
      id: "mch_a", m: { kind: "refused", status: 404, problem: null }, obs: { kind: "dropped", failed: { kind: "transport" } },
      km: { view: "v", data: machine({}), restarted: false }, ko: { view: "v", data: undefined, restarted: false },
      tl: { kind: "ok", data: { ...UNREAD, read: true } }, kt: { view: "v", data: { ...UNREAD, read: true }, restarted: false }, older: undefined, busy: false,
    })));
    expect(out).toMatch(/<\/h2>.*?<\/details>FAILED<div class="alert"><svg[^>]*aria-hidden="true"[^>]*><path[^>]*><\/path><\/svg><p data-testid="restarted">/);
  });

  test("#443: an observations read again that fails shows its failure after the heading, and the observations kept still show", () => {
    const reads = { go: () => {}, failure: () => "FAILED", client: {} } as unknown as Reads;
    const read = { items: [obsA], next: undefined, restarted: false };
    const failed = { kind: "unavailable" as const, status: 503, problem: null };
    const shown = (m: Load<Machine>) => renderToStaticMarkup(createElement(ReadsProvider, { value: reads }, createElement(MachineShown, {
      id: "mch_a", m, obs: failed, km: { view: "v", data: machine({ frozen: true }), restarted: false }, ko: { view: "v", data: read, restarted: false },
      tl: { kind: "ok", data: { ...UNREAD, read: true } }, kt: { view: "v", data: { ...UNREAD, read: true }, restarted: false }, older: undefined, busy: false,
    })));
    const out = shown({ kind: "ok", data: machine({ frozen: true }) });
    expect(out).toMatch(STATUS_AFTER_FAILURE);
    expect(out).toContain('data-testid="observations"');
    expect(out).not.toContain('title="obs_a"');
    // Both reads failed, both kept: both failures, then the machine's rows and the observations.
    const both = shown(failed);
    expect(both).toMatch(new RegExp(STATUS_AFTER_FAILURE.source.replace("FAILED", "FAILEDFAILED")));
    expect(both).toContain(FROZEN);
    expect(both).toContain('data-testid="observations"');
  });

  describe("#443: a read without answer, settled by the shell with what W3 keeps", () => {
    const events: ShellEvents = { onUnauthenticated: vi.fn(), onRevoked: vi.fn(), onEpochChange: vi.fn(), onPreEntry: vi.fn(), setMode: vi.fn(), observe: vi.fn() };
    const shell = new ShellReads({ fetch: vi.fn() as unknown as typeof globalThis.fetch, sleep: async () => {} }, () => events);
    const okM = { kind: "ok" as const, data: machine({ frozen: true }) };
    const list = { kind: "ok" as const, data: { items: [obsA], next: undefined, restarted: false } };
    const failed = { kind: "unavailable" as const, status: 503, problem: null };
    const tl = { kind: "ok" as const, data: { ...UNREAD, read: true } };
    // Settles `res` for resource `i` as W3 does, and says whether it was kept under the banner.
    function settled(k: W3Kept, i: 0 | 1, res: ReadResult<unknown>, was: [boolean, boolean] = [false, false]) {
      const lost = { current: [...was] as [boolean, boolean] };
      const keep = keepW3({ current: k }, i, lost);
      const set = vi.fn();
      vi.mocked(events.observe).mockClear();
      keep.lost(shell.settle(res, set, undefined, () => true, keep.held));
      return { set, lost: lost.current, observed: vi.mocked(events.observe).mock.calls.map(([e]) => e) };
    }

    test("after a kept failure: the data stays under the banner, and the failure does not move", () => {
      // The machine's last read failed: its own result holds no data, but W3 keeps the answer before.
      const k = keptW3(keptW3(undefined, okM, list, tl, "v"), failed, list, tl, "v");
      expect(k[0].data).toEqual(machine({ frozen: true }));
      const r = settled(k, 0, { kind: "transport" });
      expect(r.set).not.toHaveBeenCalled();
      expect(r.observed).toEqual(["lost"]);
      expect(r.lost).toEqual([true, false]);
      // The observations, kept from their own answer, too.
      expect(settled(k, 1, { kind: "transport" }).lost).toEqual([false, true]);
    });

    test("the position read keeps nothing: a transport failure after an answer replaces it, so no earlier line stays drawn (§2.3)", () => {
      const set = vi.fn();
      vi.mocked(events.observe).mockClear();
      expect(NO_KEEP.held()).toBe(false);
      const lost = shell.settle({ kind: "transport" }, set, undefined, () => true, NO_KEEP.held);
      expect(lost).toBe(false);
      expect(set).toHaveBeenCalledWith({ kind: "transport" });
    });

    test("in a new view: nothing is kept until the new view first answers, so the read shows the disconnected state", () => {
      const k = keptW3(keptW3(undefined, okM, list, tl, "v"), okM, list, tl, "w");
      const r = settled(k, 0, { kind: "transport" });
      expect(r.set).toHaveBeenCalledWith({ kind: "transport" });
      expect(r.observed).toEqual([]);
      expect(r.lost).toEqual([false, false]);
      // Once the new view answers, its own answer is kept under the banner.
      const answered = keptW3(k, { kind: "ok", data: machine({}) }, list, tl, "w");
      expect(settled(answered, 0, { kind: "transport" }).lost).toEqual([true, false]);
    });

    test("an answer clears the lost mark; a banner ended by an answer reads again once, through the read-again counter", () => {
      const k = keptW3(undefined, okM, list, tl, "v");
      expect(settled(k, 0, okM, [true, true]).lost).toEqual([false, true]);
      expect(settled(k, 1, failed, [true, true]).lost).toEqual([true, false]);
      // A lost resource asks for one read again, and the marks clear, so the next banner end asks for none.
      const lost = { current: [true, false] as [boolean, boolean] };
      expect(lostSince(lost)).toBe(true);
      expect(lost.current).toEqual([false, false]);
      expect(lostSince(lost)).toBe(false);
      // The read again is the counter's: with one in flight it waits for all three reads, so the two never abandon each other.
      const s = (settled: number) => ({ key: "v\n0", settled });
      const inFlight = [s(0), s(0), s(0), "advance" as const].reduce(stepAdvance, advanceReads("v\n0"));
      const asked = stepAdvance(inFlight, "advance");
      expect(asked).toEqual({ key: "v\n0", n: 1, left: 3, dirty: true });
      expect([s(1), s(1), s(1)].reduce(stepAdvance, asked)).toEqual({ key: "v\n0", n: 2, left: 3, dirty: false });
    });

    test("a resource that keeps getting no answer is read again at most once per poll interval; a stop drops the wait it cleared", () => {
      let t = 0;
      const runs: number[] = [];
      const timers: { f: () => void; at: number }[] = [];
      const after = (f: () => void, ms: number) => (timers.push({ f, at: t + ms }), 0 as unknown as ReturnType<typeof setTimeout>);
      const [ask, started, stop] = pacer(() => runs.push(t), () => t, after);
      ask();
      started();
      expect(runs).toEqual([0]);
      // Each banner end the read again's own lost read causes asks again at once: it waits.
      t = 40;
      ask();
      ask();
      expect(runs).toEqual([0]);
      expect(timers).toEqual([{ f: expect.any(Function), at: POLL_MS }]);
      t = POLL_MS;
      timers.shift()!.f();
      started();
      expect(runs).toEqual([0, POLL_MS]);
      t = POLL_MS + 10;
      ask();
      stop();
      ask();
      expect(timers.map((x) => x.at)).toEqual([2 * POLL_MS, 2 * POLL_MS]);
      expect(runs).toEqual([0, POLL_MS]);
    });

    test("review #478: a read again held behind a slow read is paced from when it starts, not from when it was asked", () => {
      let t = 0;
      const runs: number[] = [];
      const timers: number[] = [];
      const after = (_f: () => void, ms: number) => (timers.push(t + ms), 0 as unknown as ReturnType<typeof setTimeout>);
      const [ask, started, stop] = pacer(() => runs.push(t), () => t, after);
      // Asked at 0, held by the counter behind a read that settles after POLL_MS: asks meanwhile add nothing.
      ask();
      t = POLL_MS + 1000;
      ask();
      expect(runs).toEqual([0]);
      expect(timers).toEqual([]);
      // It starts now; the next banner end, a moment later, waits a full interval from this start.
      started();
      t += 10;
      ask();
      expect(runs).toEqual([0]);
      expect(timers).toEqual([2 * POLL_MS + 1000]);
      // A start the pacer did not ask for, such as a timeline advance, moves nothing; a stop drops a held ask.
      stop();
      t = 3 * POLL_MS;
      started();
      ask();
      expect(runs).toEqual([0, 3 * POLL_MS]);
      t += 10;
      stop();
      ask();
      expect(runs).toEqual([0, 3 * POLL_MS, 3 * POLL_MS + 10]);
    });

    test("W3 reads again after each banner end that follows a lost read, also one held behind a slow read, paced from each start; a new view drops what waits", () => {
      let t = 0;
      const asks: number[] = [];
      const timers: number[] = [];
      const fire: (() => void)[] = [];
      const after = (f: () => void, ms: number) => (timers.push(t + ms), fire.push(f), 0 as unknown as ReturnType<typeof setTimeout>);
      const lost = { current: [false, false] as [boolean, boolean] };
      const [observe] = recovery(lost, () => asks.push(t), () => t, after);
      let [n, r] = [0, 0];
      observe("v", n, r);
      // 1: the machine found no answer; the banner end asks, and the read again starts at once.
      lost.current = [true, false];
      observe("v", n, ++r);
      observe("v", ++n, r);
      expect(asks).toEqual([0]);
      // 2: one second later the observations found no answer: the ask waits a full interval from that start.
      t = 1000;
      lost.current = [false, true];
      observe("v", n, ++r);
      expect(asks).toEqual([0]);
      expect(timers).toEqual([POLL_MS]);
      // 3: asked at POLL_MS, held behind a slow read; a banner end meanwhile adds nothing, and it starts later.
      t = POLL_MS;
      fire.shift()!();
      expect(asks).toEqual([0, POLL_MS]);
      t = 2 * POLL_MS;
      lost.current = [true, false];
      observe("v", n, ++r);
      expect([asks, timers]).toEqual([[0, POLL_MS], [POLL_MS]]);
      t = 2 * POLL_MS + 1000;
      observe("v", ++n, r);
      // 4: a moment after that start, the next lost read waits a full interval from it.
      t += 10;
      lost.current = [true, false];
      observe("v", n, ++r);
      expect([asks, timers]).toEqual([[0, POLL_MS], [POLL_MS, 3 * POLL_MS + 1000]]);
      // 5: a new view drops that wait and the marks: its banner ends ask nothing until a read of its own finds no answer.
      lost.current = [true, true];
      observe("w", n, r);
      expect(lost.current).toEqual([false, false]);
      observe("w", n, ++r);
      expect(timers).toHaveLength(2);
      lost.current = [true, false];
      observe("w", n, ++r);
      expect(timers).toEqual([POLL_MS, 3 * POLL_MS + 1000, 3 * POLL_MS + 1000]);
    });
  });

  test("#443 case 5: with no observations kept, W3 still shows the machine's own rows under the observations' failure", () => {
    const reads = { go: () => {}, failure: () => "FAILED", client: {} } as unknown as Reads;
    const shown = (m: Load<Machine>, km: Machine | undefined) => renderToStaticMarkup(createElement(ReadsProvider, { value: reads }, createElement(MachineShown, {
      id: "mch_a", m, obs: { kind: "unavailable", status: 503, problem: null },
      km: { view: "v", data: km, restarted: false }, ko: { view: "v", data: undefined, restarted: false },
      tl: { kind: "ok", data: { ...UNREAD, read: true } }, kt: { view: "v", data: { ...UNREAD, read: true }, restarted: false }, older: undefined, busy: false,
    })));
    const answered = shown({ kind: "ok", data: machine({ frozen: true }) }, undefined);
    expect(answered).toMatch(STATUS_AFTER_FAILURE);
    expect(answered).toContain('data-testid="sentences"');
    expect(answered).toContain(FROZEN);
    expect(answered).toContain("<dt>Desired</dt>");
    expect(answered).toContain("<h3>Timeline (newest first)</h3>");
    // Only the observations need the observations: no list, no empty list.
    expect(answered).not.toContain("<h3>Observations</h3>");
    expect(answered).not.toContain("No observation recorded.");
    // Both reads failed, the machine kept: both failures, then the kept machine's rows.
    expect(shown({ kind: "unavailable", status: 503, problem: null }, machine({ frozen: true }))).toMatch(new RegExp(`${STATUS_AFTER_FAILURE.source.replace("FAILED", "FAILEDFAILED")}[^]*data-testid="sentences"`));
  });

  test("review R1-F1: a restart that fails drops the timeline read before it and its refused cursor", async () => {
    const c = client([restart, { kind: "transport" }]);
    const from = shown([1, 2], undefined, "old");
    const res = await readLater(c, "/t", from);
    expect(res).toEqual({ kind: "dropped", failed: { kind: "transport" } });
    expect(c.paths).toEqual(["/t?cursor=old", "/t?order=newest"]);
    // The next poll reads the newest page again; an ordinary failure keeps the timeline it had.
    expect(nextTimeline(from, res)).toEqual(UNREAD);
    expect(nextTimeline(from, { kind: "transport" })).toBe(from);
  });

  test("review R1-F2: one restart per read: a cursor refused again is surfaced, not read again", async () => {
    const c = client([restart, restart, page([1], "c1")]);
    expect(await readLater(c, "/t", shown([1], undefined, "c1"))).toMatchObject({ kind: "dropped", failed: { kind: "refused", status: 400 } });
    expect(c.paths).toEqual(["/t?cursor=c1", "/t?order=newest"]);
  });

  test("review R1-F3: a traversal a newer read superseded sends no further page request, and still hands on the answer in flight", async () => {
    let going = true;
    const c = client([page([1], "c1"), page([2])]);
    const res = readLater(c, "/t", shown([], undefined, "t0"), () => going);
    going = false;
    expect(await res).toEqual({ kind: "discarded" });
    expect(c.paths).toEqual(["/t?cursor=t0"]);
    const revoked: ReadResult<unknown> = { kind: "revoked", problem: { type: "urn:bronzeward:problem:identity-revoked", title: "Identity revoked", status: 403 } };
    going = true;
    const refused = readLater(client([revoked]), "/t", shown([], undefined, "t0"), () => going);
    going = false;
    expect(await refused).toEqual(revoked);
  });

  test("review L1-F1: a superseded read whose cursor is refused does not read the newest page again", async () => {
    let going = true;
    // Each refused cursor is followed by the page a restart would read.
    const c = client([restart, restart, page([9], "o9", "t9"), page([9], "o9", "t9")]);
    const later = readLater(c, "/t", shown([1], "old", "old"), () => going);
    going = false;
    expect(await later).toEqual({ kind: "discarded" });
    going = true;
    const older = readOlder(c, "/t", shown([1], "old", "t1"), () => going);
    going = false;
    expect(await older).toEqual({ kind: "discarded" });
    expect(c.paths).toEqual(["/t?cursor=old", "/t?order=newest&cursor=old"]);
  });

  test("review L1-F2: a read queued behind another sends nothing once it is superseded or the shell dropped the reads", async () => {
    const c = client([page([9], "o9", "t9")]);
    expect(await readLater(c, "/t", UNREAD, () => false)).toEqual({ kind: "discarded" });
    expect(await readLater(c, "/t", shown([1], "o1", "t1"), () => false)).toEqual({ kind: "discarded" });
    expect(await readOlder(c, "/t", shown([1], "o1", "t1"), () => false)).toEqual({ kind: "discarded" });
    expect(c.paths).toEqual([]);
  });

  test("review R1-F4: a page opened hidden reads nothing until it is visible", async () => {
    vi.useFakeTimers();
    try {
      const page = { visibilityState: "hidden" as DocumentVisibilityState };
      let reads = 0;
      const stop = polled(() => Promise.resolve((reads++, true)), page);
      await vi.advanceTimersByTimeAsync(4 * POLL_MS);
      expect(reads).toBe(0);
      page.visibilityState = "visible";
      await vi.advanceTimersByTimeAsync(POLL_MS);
      expect(reads).toBe(1);
      stop();
    } finally {
      vi.useRealTimers();
    }
  });

  test("polled every 5 s, not while the page is hidden, resumed at the next check once visible, and stopped", async () => {
    vi.useFakeTimers();
    try {
      const page = { visibilityState: "visible" as DocumentVisibilityState };
      let reads = 0;
      const stop = polled(() => Promise.resolve((reads++, true)), page);
      await vi.advanceTimersByTimeAsync(0);
      expect(reads).toBe(1);
      await vi.advanceTimersByTimeAsync(POLL_MS - 1);
      expect(reads).toBe(1);
      await vi.advanceTimersByTimeAsync(1);
      expect(reads).toBe(2);
      page.visibilityState = "hidden";
      await vi.advanceTimersByTimeAsync(4 * POLL_MS);
      expect(reads).toBe(2);
      page.visibilityState = "visible";
      await vi.advanceTimersByTimeAsync(POLL_MS);
      expect(reads).toBe(3);
      stop();
      await vi.advanceTimersByTimeAsync(4 * POLL_MS);
      expect(reads).toBe(3);
      // An answer that ends the polling (a refusal) schedules no further read.
      let once = 0;
      polled(() => Promise.resolve((once++, false)), page);
      await vi.advanceTimersByTimeAsync(4 * POLL_MS);
      expect(once).toBe(1);
    } finally {
      vi.useRealTimers();
    }
  });

  test("#429: a poll queued behind a slow Load older sends nothing while the page is hidden, and polls again once it is visible", async () => {
    vi.useFakeTimers();
    try {
      const doc = { visibilityState: "visible" as DocumentVisibilityState };
      const c = client([page([1], "o1", "t1"), page([2])]);
      const settled: string[] = [];
      const step = queued<number>(on, on, (res) => settled.push(res.kind));
      const stop = polled((visible) => step((from) => readLater<number>(c, "/t", from, on), visible), doc);
      await vi.advanceTimersByTimeAsync(0);
      expect(c.paths).toEqual(["/t?order=newest"]);
      let answer = () => {};
      const slow = new Promise<void>((r) => (answer = r));
      void step(async (from) => (await slow, { kind: "ok", data: from }), on);
      // The poll falls due while the page is visible and waits behind Load older; the page hides first.
      await vi.advanceTimersByTimeAsync(POLL_MS);
      doc.visibilityState = "hidden";
      answer();
      await vi.advanceTimersByTimeAsync(4 * POLL_MS);
      expect(c.paths).toEqual(["/t?order=newest"]);
      expect(settled).toEqual(["ok", "ok"]);
      doc.visibilityState = "visible";
      await vi.advanceTimersByTimeAsync(POLL_MS);
      expect(c.paths).toEqual(["/t?order=newest", "/t?cursor=t1"]);
      stop();
    } finally {
      vi.useRealTimers();
    }
  });

  test("#424 item 2: a poll that brings entries not shown reads the machine again; the first read, an unchanged poll and a failure do not", async () => {
    const from = shown([1], undefined, "t1");
    const later = await readLater(client([page([2], undefined, "t2")]), "/t", from);
    expect(advanced(from, later)).toBe(true);
    expect(advanced(UNREAD, await readLater(client([page([1], undefined, "t1")]), "/t", UNREAD))).toBe(false);
    expect(advanced(from, await readLater(client([page([], undefined, "t1")]), "/t", from))).toBe(false);
    expect(advanced(from, { kind: "transport" })).toBe(false);
    // A restart's newest page with entries not shown counts too.
    expect(advanced(from, await readLater(client([restart, page([3], undefined, "t3")]), "/t", from))).toBe(true);
  });

  test("#424 item 2: a Load older that restarts, and the read after a dropped restart, count when they bring entries not shown", async () => {
    const moved: boolean[] = [];
    const step = queued<number>(on, on, (_res, m) => moved.push(m));
    const c = client([page([1], "o1", "t1"), restart, page([2, 1], "o1", "t2"), restart, { kind: "transport" }, page([3, 2, 1], "o1", "t3"), page([], undefined, "t3")]);
    await step((from) => readLater<number>(c, "/t", from), on);
    // Load older on a refused cursor reads the newest page again, with an entry not shown.
    await step((from) => readOlder<number>(c, "/t", from, on), on);
    // A poll's refused cursor, then a failure: dropped; the next poll reads the newest page from UNREAD.
    await step((from) => readLater<number>(c, "/t", from), on);
    await step((from) => readLater<number>(c, "/t", from), on);
    // Nothing new: no count.
    await step((from) => readLater<number>(c, "/t", from), on);
    expect(moved).toEqual([false, true, false, true, false]);
  });

  test("#424 item 2: a restart, or the read after a drop, that reads the same newest entry again as a new object does not count", async () => {
    type E = { revision: number };
    const ok = (revisions: number[], next?: string, tail?: string): ReadResult<unknown> => ({
      kind: "ok", data: { items: revisions.map((revision) => ({ revision })), ...(next === undefined ? {} : { next }), ...(tail === undefined ? {} : { tail }) },
    });
    const moved: boolean[] = [];
    const step = queued<E>(on, on, (_res, m) => moved.push(m));
    const c = client([ok([1], "o1", "t1"), restart, ok([1], "o1", "t1"), restart, { kind: "transport" }, ok([1], "o1", "t1"), restart, ok([2, 1], "o1", "t2")]);
    await step((from) => readLater<E>(c, "/t", from), on);
    // Load older on a refused cursor: the newest page again, its entry equal but built anew.
    await step((from) => readOlder<E>(c, "/t", from, on), on);
    // A poll's refused cursor, then a failure: dropped; the next poll reads the same newest entry.
    await step((from) => readLater<E>(c, "/t", from), on);
    await step((from) => readLater<E>(c, "/t", from), on);
    // A restart that does bring a newer entry counts.
    await step((from) => readOlder<E>(c, "/t", from, on), on);
    expect(moved).toEqual([false, false, false, false, true]);
  });

  // The Details cell, rendered under the reads context that a link reads (as the attribution case above does).
  // Its client answers the names read (G23) with the display name `Ada` for every identifier.
  const named = { read: async (path: string) => ({ kind: "ok", data: { items: new URL(path, "http://x").searchParams.getAll("id").map((id) => ({ id, kind: "human", issuer: "https://idp.example", subject: "ada", display: "Ada", service: null })) } }) };
  const detailsCell = (kind: string, entry: unknown, client: object = { read: async () => ({ kind: "transport" }) }) => {
    const reads = { go: () => {}, client, view: "v", again: 0 } as unknown as Reads;
    return renderToStaticMarkup(createElement(ReadsProvider, { value: reads }, details({ revision: 1, epoch: "ep", at: READ, kind, entry })));
  };
  const plainText = (html: string) => html.replace(/<[^>]*>/g, "").replaceAll("&quot;", '"');

  test("an entry's details: who, why and what it names, with no identifier", () => {
    expect(plainText(detailsCell("freeze", { principal: "h-author", role: "author", reason: "synthetic incident" }))).toBe('h-author author "synthetic incident"');
    expect(plainText(detailsCell("drift", { record: 3, change: "opened", observation: "obs_abcdefghijklmnopqrstuvwxyz" }))).toBe("opened");
    expect(detailsCell("unknown-kind", null)).toBe("");
    // A principal the names read has not named (yet) is a person or service not named.
    expect(detailsCell("freeze", { principal: "idn_abcdefghijklmnopqrstuvwxya", role: "author" })).toBe("a person or service not named author");
  });

  // ginsys/bronzeward#1399: a cause is a server sentence, so an identifier in it reads as its kind.
  test("an entry's cause that holds an identifier names its kind", () => {
    expect(plainText(detailsCell("refusal", { cause: "the machine mch_abcdefghijklmnopqrstuvwxya holds the name" }))).toBe("the machine a machine holds the name");
  });

  // G23: the principal an entry names shows its name once the names read answered, with the identifier as the title.
  test("an entry's details: a principal is named once the names read answered", async () => {
    const principal = "idn_abcdefghijklmnopqrstuvwxya";
    namesOf(named as never).want("v|0", [principal]);
    await namesOf(named as never).idle();
    expect(detailsCell("freeze", { principal, role: "author" }, named)).toBe("Ada author");
    expect(detailsCell("approval", { plan: "pln_abcdefghijklmnopqrstuvwxyz", principal }, named)).toContain(`Ada <a href="/plans/`);
  });

  // W3's links (ginsys/bronzeward#359): a plan or an operation an entry names opens its page; the text is the shortened id as before.
  test("an entry's details: a plan or an operation it names is a link, whatever the kind", () => {
    const op = "op_abcdefghijklmnopqrstuvwxyz";
    const plan = "pln_abcdefghijklmnopqrstuvwxyz";
    const opLink = `<a href="/operations/${op}">name unavailable</a>`;
    const planLink = `<a href="/plans/${plan}">name unavailable</a>`;
    const obs = "obs_abcdefghijklmnopqrstuvwxyz";
    expect(detailsCell("commitment", { operation: op, plan, approval: "apr_abcdefghijklmnopqrstuvwxyz", observation: obs }))
      .toBe(`${opLink} ${planLink}`);
    expect(detailsCell("operation-state", { operation: op, from: "committed", to: "unresolved" })).toBe(`committed unresolved ${opLink}`);
    expect(detailsCell("approval", { plan, approval: "apr_abcdefghijklmnopqrstuvwxyz", principal: "h-approver" })).toBe(`h-approver ${planLink}`);
    expect(detailsCell("approval-revocation", { plan, approval: "apr_abcdefghijklmnopqrstuvwxyz", reason: "synthetic" })).toBe(`&quot;synthetic&quot; ${planLink}`);
    expect(detailsCell("use-time-check", { plan, dependencies: {} })).toBe(planLink);
    expect(detailsCell("response", { operation: op, attempt: "att_abcdefghijklmnopqrstuvwxyz" })).toBe(opLink);
    // The attempt (internal/api/attempt.go) and the plan cancellation (internal/api/cancellations.go) entries name them too.
    expect(detailsCell("attempt", { attempt: "att_abcdefghijklmnopqrstuvwxyz", operation: op, number: 1, observation: obs })).toBe(opLink);
    expect(detailsCell("plan-cancellation", { plan, principal: "h-author", role: "author", reason: "synthetic" })).toBe(`h-author author &quot;synthetic&quot; ${planLink}`);
  });

  // ginsys/bronzeward#986 (client contracts A9 item 4): the stored entry is {previous, new, principal, role}
  // (internal/api/names.go), the old name null on a first naming. A name is shown only when it matches the grammar.
  test("a name-change entry shows the old then the new name, each only when it passes the name grammar", () => {
    expect(plainText(detailsCell("name-change", { previous: "web-1", new: "web-2", principal: "h-author", role: "operator" }))).toBe("web-1 web-2 h-author operator");
    expect(plainText(detailsCell("name-change", { previous: null, new: "web-2", principal: "h-author", role: "operator" }))).toBe("web-2 h-author operator");
    // A name failing the grammar is left out of the row, which still shows who and in which role.
    expect(plainText(detailsCell("name-change", { previous: "Web-1", new: "web\n2", principal: "h-author", role: "operator" }))).toBe("h-author operator");
    // Only this kind: an endpoint-change entry stores the same two keys and is not put through the name grammar.
    expect(plainText(detailsCell("endpoint-change", { previous: "10.5.0.2:50000", new: "10.5.0.3:50000", principal: "h-author", role: "operator" }))).toBe("h-author operator");
  });

  // §7.7: what the server did during recovery says so, and names the person whose entry it acted on.
  test("a scope state entry the server made says so, on that person's entry", () => {
    for (const who of ["releasedBy", "markedBy", "decidedBy", "exitedBy"]) {
      expect(plainText(detailsCell("scope-state", { from: "ready", to: "released", automatic: true, [who]: "h-recovery", role: "admin" })), who)
        .toBe("ready released by the server on the recovery entry of h-recovery");
    }
    expect(plainText(detailsCell("scope-state", { from: "ready", to: "released", releasedBy: "h-recovery" }))).toBe("ready released");
  });

  // A9 item 4: an unknown kind, or an entry of another shape, never breaks or drops the row.
  test("an unknown kind renders from the members it has and never throws", () => {
    expect(plainText(detailsCell("future-kind", { x: 1, new: "web-2", principal: "h-author" }))).toBe("h-author");
    expect(() => detailsCell("future-kind", "text")).not.toThrow();
    expect(() => detailsCell("future-kind", [1, 2])).not.toThrow();
    const row = renderToStaticMarkup(createElement(ReadsProvider, { value: { go: () => {}, client: {}, view: "v", again: 0 } as unknown as Reads }, createElement(TimelineRows, {
      tl: { ...UNREAD, read: true, items: [{ revision: 1, epoch: "ep", at: READ, kind: "future-kind", entry: "text" }], restarted: false, older: undefined } as never, older: undefined, busy: false,
    })));
    expect(row).toContain("<td>future-kind</td>");
  });

  // A9 and the issue's no-storage row: rendering a name reads the body already held, and writes nowhere.
  test("rendering a name touches no storage and logs nothing", () => {
    const setItem = vi.fn();
    vi.stubGlobal("localStorage", { setItem });
    vi.stubGlobal("sessionStorage", { setItem });
    const spies = [vi.spyOn(console, "log"), vi.spyOn(console, "info"), vi.spyOn(console, "warn"), vi.spyOn(console, "error"), setItem];
    detailsCell("name-change", { previous: "web-1", new: "Bad Name", principal: "h-author", role: "operator" });
    for (const s of spies) expect(s).not.toHaveBeenCalled();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });
});

// ginsys/bronzeward#986: the machine page's heading names the machine, the whole identifier its title.
describe("the machine heading (client contracts A9)", () => {
  const heading = (m: Machine) => renderToStaticMarkup(createElement(ReadsProvider, { value: { go: () => {}, failure: () => "FAILED", client: {}, view: "v", again: 0 } as unknown as Reads }, createElement(MachineShown, {
    id: "mch_a", m: { kind: "ok", data: m }, obs: { kind: "ok", data: { items: [], next: undefined, restarted: false } },
    km: { view: "v", data: m, restarted: false }, ko: { view: "v", data: undefined, restarted: false },
    tl: { kind: "ok", data: { ...UNREAD, read: true } }, kt: { view: "v", data: { ...UNREAD, read: true }, restarted: false }, older: undefined, busy: false,
  }))).match(/<h2>.*?<\/h2>/)?.[0];
  test("a named machine shows its name, a machine with none or a bad name its address, never its identifier", () => {
    expect(heading(machine({ name: "web-1" }))).toBe("<h2>Machine web-1</h2>");
    expect(heading(machine({ name: null }))).toBe("<h2>Machine 10.5.0.2</h2>");
    expect(heading(machine({ name: "Web-1" }))).toBe("<h2>Machine 10.5.0.2</h2>");
    // A server older than revision 10 serves no member at all.
    const old = machine({});
    delete (old as { name?: unknown }).name;
    expect(heading(old)).toBe("<h2>Machine 10.5.0.2</h2>");
  });
  test("a machine with no usable address is an unnamed machine, and the identifier is on the detail line", () => {
    expect(heading(machine({ name: null, talosEndpoint: "not an endpoint" }))).toBe("<h2>Unnamed machine</h2>");
    const page = renderToStaticMarkup(createElement(ReadsProvider, { value: { go: () => {}, failure: () => "FAILED", client: {}, view: "v", again: 0 } as unknown as Reads }, createElement(MachineShown, {
      id: "mch_a", m: { kind: "ok", data: machine({}) }, obs: { kind: "ok", data: { items: [], next: undefined, restarted: false } },
      km: { view: "v", data: machine({}), restarted: false }, ko: { view: "v", data: undefined, restarted: false },
      tl: { kind: "ok", data: { ...UNREAD, read: true } }, kt: { view: "v", data: { ...UNREAD, read: true }, restarted: false }, older: undefined, busy: false,
    })));
    expect(page).not.toContain("Identifier");
    expect(page).not.toContain("<small>");
    // No word stands before the fallback link: "Cluster This cluster" would read as a name.
    expect(page).toContain('<p><a href="/clusters/cl_a">This cluster</a>, 10.5.0.2:50000, Talos node ID node-a, metal.</p>');
  });
  // A machine's role stands beside its platform in a person's words, and no word stands there for a machine
  // that has none: one imported before the role was stored shows nothing, not a sentence about it (ginsys/bronzeward#1096).
  test.each([
    ["controlplane", "metal, control plane."],
    ["worker", "metal, worker."],
    [null, "metal."],
  ] as const)("a machine whose role is %s reads %s", (role, tail) => {
    const m = machine({ role });
    const page = renderToStaticMarkup(createElement(ReadsProvider, { value: { go: () => {}, failure: () => "FAILED", client: {}, view: "v", again: 0 } as unknown as Reads }, createElement(MachineShown, {
      id: "mch_a", m: { kind: "ok", data: m }, obs: { kind: "ok", data: { items: [], next: undefined, restarted: false } },
      km: { view: "v", data: m, restarted: false }, ko: { view: "v", data: undefined, restarted: false },
      tl: { kind: "ok", data: { ...UNREAD, read: true } }, kt: { view: "v", data: { ...UNREAD, read: true }, restarted: false }, older: undefined, busy: false,
    })));
    expect(page).toContain(`Talos node ID node-a, ${tail}</p>`);
  });
});
