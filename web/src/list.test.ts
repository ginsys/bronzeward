import { createElement as h } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, test } from "vitest";
import { type Dropped, type Listed, type Load, More, type Reads, ReadsProvider, readPages, RESTARTED, settledRead, settleKept, settling, usePending } from "./list.tsx";
import type { ReadResult } from "./request.ts";
import { facts, type Machine, observed } from "./machines.tsx";

// A client over a list of answers, recording each path read.
function client(answers: ReadResult<unknown>[]) {
  const paths: string[] = [];
  return { paths, read: <T,>(path: string) => (paths.push(path), Promise.resolve(answers.shift() as ReadResult<T>)) };
}
const page = (items: number[], next?: string): ReadResult<unknown> => ({ kind: "ok", data: next === undefined ? { items } : { items, next } });
const restart: ReadResult<unknown> = { kind: "restart", problem: { type: "urn:bronzeward:problem:cursor-invalid", title: "Cursor invalid", status: 400 } };
const start: Listed<number> = { items: [], next: undefined, restarted: false };

describe("cursor pages", () => {
  test("PAGE-01: every item once, in order, the filter kept and the cursor added", async () => {
    const c = client([page([1, 2], "c1"), page([3, 4], "c2"), page([5])]);
    const res = await readPages(c, "/machines", "cluster=cl_a", start, Infinity);
    expect(res).toEqual({ kind: "ok", data: { items: [1, 2, 3, 4, 5], next: undefined, restarted: false } });
    expect(c.paths).toEqual(["/machines?cluster=cl_a", "/machines?cluster=cl_a&cursor=c1", "/machines?cluster=cl_a&cursor=c2"]);
  });

  test("one page on request, then the next from its cursor", async () => {
    const c = client([page([1], "c1"), page([2])]);
    const first = await readPages(c, "/clusters", "", start, 0);
    expect(first).toEqual({ kind: "ok", data: { items: [1], next: "c1", restarted: false } });
    expect(await readPages(c, "/clusters", "", (first as { data: Listed<number> }).data, 0)).toEqual({ kind: "ok", data: { items: [1, 2], next: undefined, restarted: false } });
    expect(c.paths).toEqual(["/clusters", "/clusters?cursor=c1"]);
  });

  test("a refused cursor drops what was read and restarts once from the first page", async () => {
    const c = client([restart, page([1, 2], "c9"), page([3])]);
    expect(await readPages(c, "/machines", "", { items: [7, 8], next: "old", restarted: false }, Infinity)).toEqual({ kind: "ok", data: { items: [1, 2, 3], next: undefined, restarted: true } });
    expect(c.paths).toEqual(["/machines?cursor=old", "/machines", "/machines?cursor=c9"]);
    // A first page refused that way is a refusal; a second restart is one too, after the list was
    // dropped (#420).
    expect(await readPages(client([restart]), "/machines", "", start, 0)).toMatchObject({ kind: "refused", status: 400 });
    expect(await readPages(client([restart, page([1], "c1"), restart]), "/machines", "", { items: [], next: "old", restarted: false }, Infinity)).toMatchObject({ kind: "dropped", failed: { kind: "refused", status: 400 } });
  });

  test("#420: a restart that fails drops the list read before the refused cursor, its rows and that cursor, and shows the restart notice", async () => {
    const c = client([restart, { kind: "transport" }]);
    const res = await readPages(c, "/machines", "", { items: [7, 8], next: "old", restarted: false }, 0);
    expect(res).toEqual({ kind: "dropped", failed: { kind: "transport" } });
    expect(c.paths).toEqual(["/machines?cursor=old", "/machines"]);
    // A discarded restart says nothing, so nothing is dropped.
    expect(await readPages(client([restart, { kind: "discarded" }]), "/machines", "", { items: [7], next: "old", restarted: false }, 0)).toEqual({ kind: "discarded" });
    // Settled, it holds no data, so a failure without answer is not kept under the offline banner,
    // and it is shown as dropped: the notice over the failure, no rows, no Show more.
    const put: (Load<Listed<number>> | Dropped)[] = [];
    const [r, set, held] = settling(res, (x) => put.push(x), () => true);
    expect([r, held()]).toEqual([{ kind: "transport" }, false]);
    set(r);
    expect(put).toEqual([res]);
    const Probe = () => usePending(put[0]!, "machines");
    const shown = renderToStaticMarkup(h(ReadsProvider, { value: { failure: () => "FAILED" } as unknown as Reads }, h(Probe)));
    expect(shown).toContain(`<p data-testid="restarted">${RESTARTED.replace(/'/g, "&#x27;")}</p>`);
    expect(shown).toMatch(/FAILED$/);
    expect(shown).not.toContain("Show more");
  });

  test("#420: a traversal a newer read superseded sends no further page request, and still hands on the answer in flight", async () => {
    let going = true;
    const c = client([page([1], "c1"), page([2], "c2"), page([3])]);
    const res = readPages(c, "/clusters", "", start, Infinity, () => going);
    going = false;
    expect(await res).toEqual({ kind: "discarded" });
    expect(c.paths).toEqual(["/clusters"]);
    // Nor does it restart after a refused cursor.
    const r = client([restart, page([1])]);
    expect(await readPages(r, "/machines", "", { items: [7], next: "old", restarted: false }, 0, () => false)).toEqual({ kind: "discarded" });
    expect(r.paths).toEqual(["/machines?cursor=old"]);
    // A revocation answering the request in flight still reaches the shell.
    const revoked: ReadResult<unknown> = { kind: "revoked", problem: { type: "urn:bronzeward:problem:identity-revoked", title: "Identity revoked", status: 403 } };
    expect(await readPages(client([revoked]), "/clusters", "", start, Infinity, () => false)).toEqual(revoked);
  });

  test("any other answer is the list's", async () => {
    expect(await readPages(client([page([1], "c1"), { kind: "transport" }]), "/machines", "", start, Infinity)).toEqual({ kind: "transport" });
    expect(await readPages(client([{ kind: "discarded" }]), "/machines", "", start, Infinity)).toEqual({ kind: "discarded" });
  });

  test("the count, the next page on request (disabled while one is read) and the restart notice", () => {
    expect(renderToStaticMarkup(h(More, { list: { items: [1, 2, 3, 4], next: undefined, restarted: false }, shown: 4, more: undefined, busy: false }))).toBe('<p data-testid="count">Showing 4 of 4. </p>');
    const more = renderToStaticMarkup(h(More, { list: { items: [1, 2], next: "c", restarted: true }, shown: 1, more: () => {}, busy: false }));
    expect(more).toContain(`<p data-testid="restarted">${RESTARTED.replace(/'/g, "&#x27;")}</p>`);
    expect(more).toContain('Showing 1; more pages to read. <button type="button">Show more</button>');
    const busy = renderToStaticMarkup(h(More, { list: { items: [1, 2], next: "c", restarted: false }, shown: 2, more: () => {}, busy: true }));
    expect(busy).toContain('<button type="button" disabled="">Show more</button>');
  });

  test("#443: a superseded read that settles late leaves the lost mark of the newer read; a live answer clears it", () => {
    // As the shell settles: a live read without answer keeps the data held, any other settles with nothing kept.
    const settle: Reads["settle"] = (res, _set, live, held) => res.kind === "transport" && live() && held();
    const marks: boolean[] = [];
    const lost = (l: boolean) => void marks.push(l);
    const held = () => true;
    settleKept(settle, lost, { kind: "transport" }, () => {}, () => true, held);
    settleKept(settle, lost, { kind: "ok", data: 1 }, () => {}, () => false, held);
    settleKept(settle, lost, { kind: "transport" }, () => {}, () => false, held);
    expect(marks).toEqual([true]);
    settleKept(settle, lost, { kind: "ok", data: 2 }, () => {}, () => true, held);
    expect(marks).toEqual([true, false]);
  });

  test("ginsys/bronzeward#517 H11: a view's own read settles through the shell, which takes a refusal and drops a read it invalidated", async () => {
    const seen: [ReadResult<unknown>, boolean, boolean][] = [];
    let valid = true;
    const reads = (res: ReadResult<unknown>): Pick<Reads, "client" | "settle" | "undropped"> => ({
      client: { read: <T,>() => Promise.resolve(res as ReadResult<T>) },
      settle: (r, set, live, held) => {
        seen.push([r, live(), held()]);
        if (live() && r.kind !== "unauthenticated") set(r as never);
        return false;
      },
      undropped: () => () => valid,
    });
    const revoked = { kind: "unauthenticated" } as unknown as ReadResult<unknown>;
    expect(await settledRead(reads(revoked), "/fragment-revisions/frv_1")).toBeUndefined();
    expect(seen[0]).toEqual([revoked, true, true]);
    expect(await settledRead(reads({ kind: "ok", data: 1 }), "/drafts/drf_1")).toEqual({ kind: "ok", data: 1 });
    valid = false;
    expect(await settledRead(reads({ kind: "ok", data: 2 }), "/drafts/drf_1")).toBeUndefined();
    expect(await settledRead(reads({ kind: "ok", data: 3 }), "/drafts/drf_1", () => false)).toBeUndefined();
    // A view with no data of its own says so: the read it asks the shell to settle holds nothing.
    valid = true;
    seen.length = 0;
    await settledRead(reads({ kind: "transport" } as ReadResult<unknown>), "/recovery", () => true, () => false);
    expect(seen[0]![2]).toBe(false);
  });
});

// The clock the observed column is rendered at, pinned.
const NOW = Date.parse("2026-10-28T09:46:30Z");

// Synthetic machine reads, as the generated types describe them.
const machine = (over: Partial<Machine>): Machine => ({
  id: "mch_a", cluster: "cl_a", name: null, role: null, hardware: { smbiosUuid: null, talosNodeId: "node-a", serial: null }, platform: "metal", talosEndpoint: "10.5.0.2:50000",
  desired: "rel_new", applied: { release: "rel_new", source: "operation", importBase: null }, pendingConvergence: false, formOnly: false, contentEqual: false, shouldRunVersion: null, runsVersion: null, runsAsImported: false, runningTalos: null,
  observed: { observation: "obs_a", at: "2026-10-26T09:46:00Z", release: "rel_new" }, frozen: false, scopeState: "normal", openDrift: null, ...over,
});

describe("W2 state filter and the observed column", () => {
  test("each state from the list's fields", () => {
    expect(facts(machine({}))).toEqual(["Last read matched what was applied"]);
    expect(facts(machine({ pendingConvergence: true, desired: "rel_next" }))).toEqual(["Release not applied yet"]);
    expect(facts(machine({ openDrift: { revision: 1, observation: "obs_k", lastObservation: "obs_m", lateLanding: null }, frozen: true }))).toEqual(["Changed on the machine", "Frozen"]);
    expect(facts(machine({ desired: null, applied: null, observed: null }))).toEqual(["Not adopted yet"]);
  });

  test("openDrift is the only authority for drift: an observation equal to Desired with drift open is no match of Applied", () => {
    const m = machine({ desired: "rel_next", observed: { observation: "obs_b", at: "2026-10-26T09:46:00Z", release: "rel_next" }, openDrift: { revision: 2, observation: "obs_b", lastObservation: "obs_b", lateLanding: null } });
    expect(facts(m)).toEqual(["Changed on the machine"]);
    expect(observed(m, NOW)).toBe("= desired, 2 d ago");
    // A read that matched neither, without drift open, is not drift and not a match.
    expect(facts(machine({ observed: { observation: "obs_c", at: "2026-10-26T09:46:00Z", release: null } }))).toEqual([]);
  });

  test("observed names what the read matched, or none", () => {
    expect(observed(machine({}), NOW)).toBe("= applied, 2 d ago");
    const unmatched = { observation: "obs_c", at: "2026-10-26T09:46:00Z", release: null };
    expect(observed(machine({ observed: unmatched }), NOW)).toBe("differs from the release applied, 2 d ago");
    expect(observed(machine({ observed: unmatched, applied: null }), NOW)).toBe("differs from the release desired, 2 d ago");
    expect(observed(machine({ observed: unmatched, applied: null, desired: null }), NOW)).toBe("nothing to compare with, 2 d ago");
    expect(observed(machine({ observed: null }), NOW)).toBe("none");
  });

  test("observed shows the reading's age, so readings at the same time on different days differ", () => {
    const read = (at: string) => observed(machine({ observed: { observation: "obs_d", at, release: "rel_new" } }), NOW);
    expect(read("2026-10-28T09:46:00Z")).toBe("= applied, just now");
    expect(read("2026-10-28T09:44:00Z")).toBe("= applied, 2 min ago");
    expect(read("2026-10-28T06:40:00Z")).toBe("= applied, 3 h ago");
    expect(read("2026-10-21T09:46:00Z")).toBe("= applied, 7 d ago");
  });

  test("a reading ahead of the browser's clock never looks fresh, and an unparseable time has no age", () => {
    const read = (at: string) => observed(machine({ observed: { observation: "obs_e", at, release: "rel_new" } }), NOW);
    expect(read("2026-10-28T09:47:00Z")).toBe("= applied, just now");
    expect(read("2026-10-29T09:46:00Z")).toBe("= applied, ahead of this browser's clock");
    expect(read("")).toBe("= applied, age unknown");
    expect(read("not a time")).toBe("= applied, age unknown");
  });
});
